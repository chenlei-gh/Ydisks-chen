package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestOrderLogisticsFieldsSurvivePartialUpdates 验证订单物流两列在部分更新中不会被静默清空。
//
// 这是决策 K 的真实 HTTP 回归：修复前应用层无条件给快递单号与承运商取地址，任何未携带这两个字段的更新
// （只改金额、只改状态）都会把已填单号清空；而自动化确认发货门禁依赖单号存在，
// 静默清空等于把实物订单悄悄变成「无单号」并被门禁拦下转人工。
// 因此必须走完整路由：传输层 DTO、应用层补丁、数据库列三处任何一处退化成无条件写入都会让本用例变红。
func TestOrderLogisticsFieldsSurvivePartialUpdates(t *testing.T) {
	// srv、store、cleanup 分别是测试 HTTP 服务、数据库聚合与资源释放函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 是写入订单夹具与读取断言共用的无取消上下文。
	ctx := context.Background()
	// orderID 是本用例独占的订单标识，避免与其它订单夹具互相干扰。
	orderID := "order-logistics-v1"
	// insertErr 保存订单夹具写入失败的原因；夹具只带平台同步出的最小字段，物流两列取数据库默认空串。
	_, insertErr := store.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, item_id, buyer_id, order_status, cookie_id) VALUES (?,?,?,?,?)`,
		orderID, "item-v1", "buyer-v1", "pending_ship", "acc1")
	if insertErr != nil {
		t.Fatalf("写入订单夹具失败: %v", insertErr)
	}
	// handler 是当前测试使用的完整路由树。
	handler := srv.Router()
	// session 是管理员登录后得到的认证会话；订单归属的 acc1 账号属于该管理员。
	session := loginHelper(t, handler)
	// path 是本用例全部请求共用的订单资源路径。
	path := "/api/v1/orders/" + orderID

	// updateOrder 以登录会话执行一次订单更新并校验 200 成功契约，返回响应记录器。
	// body 是本次更新携带的 JSON 请求体；调用方据此区分「未携带物流字段」与「显式传空串」。
	updateOrder := func(body string) *httptest.ResponseRecorder {
		// request 是本次订单更新请求。
		request := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(session)
		// recorder 保存真实 handler 的完整响应。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		assertOpenAPISuccessResponse(t, request, recorder)
		return recorder
	}

	// 第一步：显式写入快递单号与承运商，证明两列确实能经 HTTP 入口落库。
	updateOrder(`{"tracking_no":"SF1234567890","carrier":"顺丰"}`)
	// written 是写入后从数据库读回的订单，用于确认两列已落库。
	written, writtenErr := store.Orders.Get(ctx, orderID)
	if writtenErr != nil || written == nil {
		t.Fatalf("读取写入后的订单失败: order=%+v err=%v", written, writtenErr)
	}
	if written.TrackingNo != "SF1234567890" || written.Carrier != "顺丰" {
		t.Fatalf("显式传入的物流字段必须写入: tracking_no=%q carrier=%q", written.TrackingNo, written.Carrier)
	}

	// 第二步：只改金额、完全不携带物流字段，两列必须原样保留。
	updateOrder(`{"amount":"13.00"}`)
	// kept 是部分更新后从数据库读回的订单。
	kept, keptErr := store.Orders.Get(ctx, orderID)
	if keptErr != nil || kept == nil {
		t.Fatalf("读取部分更新后的订单失败: order=%+v err=%v", kept, keptErr)
	}
	if kept.TrackingNo != "SF1234567890" || kept.Carrier != "顺丰" {
		t.Fatalf("未携带物流字段的更新不得清空已填单号: tracking_no=%q carrier=%q", kept.TrackingNo, kept.Carrier)
	}
	if kept.Amount != "13.00" {
		t.Fatalf("金额补丁必须仍然生效: amount=%q", kept.Amount)
	}

	// 详情响应必须输出物流两列，否则前端无法展示已填单号，人工核对就失去依据。
	// detailRequest 是读取订单详情的请求。
	detailRequest := httptest.NewRequest(http.MethodGet, path, nil)
	detailRequest.AddCookie(session)
	// detailRecorder 保存订单详情响应。
	detailRecorder := httptest.NewRecorder()
	handler.ServeHTTP(detailRecorder, detailRequest)
	assertOpenAPISuccessResponse(t, detailRequest, detailRecorder)
	if !strings.Contains(detailRecorder.Body.String(), `"tracking_no":"SF1234567890"`) ||
		!strings.Contains(detailRecorder.Body.String(), `"carrier":"顺丰"`) {
		t.Fatalf("订单详情必须输出物流两列: %s", detailRecorder.Body.String())
	}

	// 列表响应同样必须输出物流两列：列表是使用者核对待发货订单的主要入口。
	// listRequest 是读取订单列表的请求。
	listRequest := httptest.NewRequest(http.MethodGet, "/api/v1/orders?page=1&page_size=20", nil)
	listRequest.AddCookie(session)
	// listRecorder 保存订单列表响应。
	listRecorder := httptest.NewRecorder()
	handler.ServeHTTP(listRecorder, listRequest)
	assertOpenAPISuccessResponse(t, listRequest, listRecorder)
	if !strings.Contains(listRecorder.Body.String(), `"tracking_no":"SF1234567890"`) ||
		!strings.Contains(listRecorder.Body.String(), `"carrier":"顺丰"`) {
		t.Fatalf("订单列表必须输出物流两列: %s", listRecorder.Body.String())
	}

	// 第三步：显式传空串，两列必须被清空；显式清空是使用者意图，不能被当成「未提供」而忽略。
	updateOrder(`{"tracking_no":"","carrier":""}`)
	// cleared 是显式清空后从数据库读回的订单。
	cleared, clearedErr := store.Orders.Get(ctx, orderID)
	if clearedErr != nil || cleared == nil {
		t.Fatalf("读取显式清空后的订单失败: order=%+v err=%v", cleared, clearedErr)
	}
	if cleared.TrackingNo != "" || cleared.Carrier != "" {
		t.Fatalf("显式传空串必须清空物流两列: tracking_no=%q carrier=%q", cleared.TrackingNo, cleared.Carrier)
	}
}

// TestOrderLogisticsFieldsRejectOverlongInput 验证超长物流字段在进入事务前被拒绝且不改动既有单号。
//
// 单号与承运商按 Unicode 字符计数（上限 64），与 MySQL 侧列宽对齐；
// 拒绝必须发生在写库之前，否则一条超长输入会把订单更新事务整体回滚，连同本次其它合法字段一起丢失。
func TestOrderLogisticsFieldsRejectOverlongInput(t *testing.T) {
	// srv、store、cleanup 分别是测试 HTTP 服务、数据库聚合与资源释放函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 是写入订单夹具与读取断言共用的无取消上下文。
	ctx := context.Background()
	// orderID 是本用例独占的订单标识。
	orderID := "order-logistics-overlong"
	// insertErr 保存订单夹具写入失败的原因。
	_, insertErr := store.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, item_id, buyer_id, order_status, cookie_id) VALUES (?,?,?,?,?)`,
		orderID, "item-v1", "buyer-v1", "pending_ship", "acc1")
	if insertErr != nil {
		t.Fatalf("写入订单夹具失败: %v", insertErr)
	}
	// handler 是当前测试使用的完整路由树。
	handler := srv.Router()
	// session 是管理员登录后得到的认证会话。
	session := loginHelper(t, handler)
	// path 是本用例共用的订单资源路径。
	path := "/api/v1/orders/" + orderID

	// 先写入一条合法单号，作为「被拒绝的更新不得破坏既有数据」的对照基线。
	// seedRequest 是写入基线单号的请求。
	seedRequest := httptest.NewRequest(http.MethodPut, path, strings.NewReader(`{"tracking_no":"SF999","carrier":"京东"}`))
	seedRequest.Header.Set("Content-Type", "application/json")
	seedRequest.AddCookie(session)
	// seedRecorder 保存基线写入的响应。
	seedRecorder := httptest.NewRecorder()
	handler.ServeHTTP(seedRecorder, seedRequest)
	assertOpenAPISuccessResponse(t, seedRequest, seedRecorder)

	// overlong 是超过 64 个字符的快递单号；用多字节字符验证按字符而非字节计数。
	overlong := strings.Repeat("运", 65)
	// request 是携带超长单号的订单更新请求。
	request := httptest.NewRequest(http.MethodPut, path, strings.NewReader(`{"tracking_no":"`+overlong+`"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(session)
	// recorder 保存真实 handler 的完整响应。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("超长单号必须返回 400: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	// untouched 是被拒绝后从数据库读回的订单，用于确认既有数据未被改动。
	untouched, untouchedErr := store.Orders.Get(ctx, orderID)
	if untouchedErr != nil || untouched == nil {
		t.Fatalf("读取被拒绝后的订单失败: order=%+v err=%v", untouched, untouchedErr)
	}
	if untouched.TrackingNo != "SF999" || untouched.Carrier != "京东" {
		t.Fatalf("被拒绝的更新不得改动既有物流字段: tracking_no=%q carrier=%q", untouched.TrackingNo, untouched.Carrier)
	}
}
