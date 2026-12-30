package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// repriceFixture 保存一次受控改价契约测试所需的全部已落库事实与平台替身。
//
// 每个用例必须独立重建夹具：应用层频率闸门要求同一账号两次平台改价间隔不小于 120 秒，
// 复用同一个 Server 会让后续用例撞上 429，而不是它真正要验证的那个分支。
type repriceFixture struct {
	// srv 是当前用例独占的真实 Server。
	srv *Server
	// store 是当前用例的数据库仓储聚合入口，用于写入审计夹具与跨用户夹具。
	store *db.Store
	// handler 是完整 chi 路由树。
	handler http.Handler
	// session 是管理员会话。
	session *http.Cookie
	// purchaseID 是草稿对应的采购单主键。
	purchaseID int64
	// draftID 是已上架草稿主键。
	draftID int64
	// draftPath 是已上架草稿的改价路径。
	draftPath string
	// stub 是同时具备发布与改价能力的平台替身。
	stub *stubRepriceMTop
}

// stubRepriceMTop 是同时具备草稿发布与在售改价能力的平台替身。
//
// 内嵌既有发布替身是为了原样继承 BeforePublish 闸门与发布返回，不复制第二份发布逻辑；
// 改价能力刻意不加进 mtop.Client 接口，因此必须单独实现 EditItemPrice 才能通过适配器的按需类型断言，
// 否则适配器会把成功路径判成「当前平台客户端不支持在售商品改价」并对外返回 502。
type stubRepriceMTop struct {
	// stubPublishMTop 提供发布能力与 mtop.Client 的其余方法。
	*stubPublishMTop
	// editPrice 返回一次改价调用的结果；nil 结果配 nil 错误表示平台既没报错也没给结果。
	editPrice func(context.Context, string, string, int64) (*mtop.ItemEditPriceResult, error)
	// editPriceCalls 记录改价方法被调用的次数；一次用户操作必须恰好对应一次平台改价调用。
	editPriceCalls int
	// lastTargetCents 记录最近一次改价目标，单位为分，用于核对传输层与应用层的金额换算。
	lastTargetCents int64
}

// EditItemPrice 记录调用次数与目标价后返回改价替身结果。
// cookiesStr 只在适配器与平台之间流转，禁止写入日志、错误或断言消息。
func (s *stubRepriceMTop) EditItemPrice(ctx context.Context, cookiesStr, itemID string, newPriceCents int64) (*mtop.ItemEditPriceResult, error) {
	s.editPriceCalls++
	s.lastTargetCents = newPriceCents
	return s.editPrice(ctx, cookiesStr, itemID, newPriceCents)
}

// newStubRepriceMTop 构造默认成功的平台替身。
// 发布返回固定平台商品标识；改价返回写前快照 169.00 元且回读生效价等于目标价，因此默认路径必然记为 applied。
// 返回值是同时具备发布与改价能力的替身；调用方可通过覆写 editPrice 字段切换平台行为。
func newStubRepriceMTop() *stubRepriceMTop {
	return &stubRepriceMTop{
		stubPublishMTop: &stubPublishMTop{publish: func(context.Context, string, mtop.PublishItemRequest) (*mtop.PublishItemResult, error) {
			return &mtop.PublishItemResult{
				ItemID: "resale-item-1", ItemURL: "https://example.invalid/item/resale-item-1", Title: "二手显示器",
			}, nil
		}},
		editPrice: func(_ context.Context, _, _ string, newPriceCents int64) (*mtop.ItemEditPriceResult, error) {
			return &mtop.ItemEditPriceResult{BeforePriceCents: 16900, AppliedPriceCents: newPriceCents}, nil
		},
	}
}

// assertNoCredentialLeak 断言响应体不含任何账号凭证片段。
// body 是待检查的响应体文本；模板账号的 Cookie 值含这些片段，出现即代表凭证泄漏，直接失败。
func assertNoCredentialLeak(t *testing.T, body string) {
	t.Helper()
	// fragment 是当前检查的凭证片段。
	for _, fragment := range []string{"unb=", "_m_h5_tk", "tk1_1"} {
		if strings.Contains(body, fragment) {
			t.Fatalf("响应体不得包含账号凭证片段 %q: %s", fragment, body)
		}
	}
}

// decodeRepriceResponse 校验改价端点状态码并解码响应体。
// recorder 是改价端点的真实响应；wantStatus 是期望状态码；返回值是解码后的改价响应 DTO。
func decodeRepriceResponse(t *testing.T, recorder *httptest.ResponseRecorder, wantStatus int) resaleRepriceResponse {
	t.Helper()
	if recorder.Code != wantStatus {
		t.Fatalf("改价状态错误: status=%d want=%d body=%s", recorder.Code, wantStatus, recorder.Body.String())
	}
	// response 保存解码后的改价响应。
	var response resaleRepriceResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("解码改价响应失败: %v body=%s", err, recorder.Body.String())
	}
	return response
}

// decodeRepriceEvents 校验审计列表端点状态码并解码响应体。
// recorder 是审计列表端点的真实响应；wantStatus 是期望状态码；返回值是解码后的审计事件切片。
func decodeRepriceEvents(t *testing.T, recorder *httptest.ResponseRecorder, wantStatus int) []resaleRepriceEventResponse {
	t.Helper()
	if recorder.Code != wantStatus {
		t.Fatalf("审计列表状态错误: status=%d want=%d body=%s", recorder.Code, wantStatus, recorder.Body.String())
	}
	// events 保存解码后的审计事件切片。
	var events []resaleRepriceEventResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(recorder.Body.Bytes(), &events); err != nil {
		t.Fatalf("解码审计列表失败: %v body=%s", err, recorder.Body.String())
	}
	return events
}

// uploadRepriceImage 上传一张实拍图并返回图片库主键。
// handler 是完整路由树；session 是管理员会话；返回值是上传成功的图片主键，上传失败时直接终止用例。
func uploadRepriceImage(t *testing.T, handler http.Handler, session *http.Cookie) int64 {
	t.Helper()
	// uploadBody、uploadContentType 分别是 multipart 请求体与对应的内容类型。
	uploadBody, uploadContentType := libraryUploadBody(t, map[string][]byte{"shot.png": libraryPNG})
	// uploaded 保存图片上传响应。
	uploaded := libraryRequest(t, handler, session, http.MethodPost, "/api/v1/library/images", uploadContentType, uploadBody)
	// upload 保存上传响应体的反序列化结果。
	var upload libraryImageUploadResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(uploaded.Body.Bytes(), &upload); err != nil || uploaded.Code != http.StatusOK {
		t.Fatalf("上传实拍图 status=%d body=%s", uploaded.Code, uploaded.Body.String())
	}
	// imageID 是本次上传成功的实拍图主键；上传失败时保持 0，后续验货与发布门禁都会拒绝。
	var imageID int64
	// result 是当前遍历到的单文件上传结果。
	for _, result := range upload.Results {
		if result.Image != nil {
			imageID = result.Image.ID
		}
	}
	if imageID == 0 {
		t.Fatalf("上传实拍图必须返回图片库主键: %+v", upload)
	}
	return imageID
}

// createRepricePurchase 建一条待验货采购单并返回主键。
// handler 是完整路由树；session 是管理员会话；返回值是新建采购单主键。
// 成本参数全部为零费率，因此固定成本 10000+1000 分即底价 11000 分，夹具底价恒为 110.00 元。
func createRepricePurchase(t *testing.T, handler http.Handler, session *http.Cookie) int64 {
	t.Helper()
	// purchaseBody 是采购单创建请求体：买入价 100 元、买入运费 10 元，卖出运费与目标毛利都为零。
	purchaseBody := `{"source_item_id":"src-1","source_url":"https://example.invalid/item","title":"二手显示器","category":"数码",` +
		`"condition_note":"屏幕无划痕","accessories":"原装线材","buy_price":"100.00","buy_shipping":"10.00",` +
		`"sell_shipping":"0.00","target_profit":"0.00","expected_price":"169.00","status":"pending_inspect",` +
		`"listed_cookie_id":"","listed_item_id":"","bought_at":1700000000}`
	// created 保存采购单创建响应。
	created := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/purchases", []byte(purchaseBody))
	// purchase 保存新建采购单响应。
	var purchase resalePurchaseResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(created.Body.Bytes(), &purchase); err != nil || created.Code != http.StatusCreated || purchase.ID == 0 {
		t.Fatalf("创建采购单 status=%d body=%s", created.Code, created.Body.String())
	}
	if purchase.FloorPrice != "110.00" {
		t.Fatalf("夹具底价必须为 110.00 元: %+v", purchase)
	}
	return purchase.ID
}

// createRepriceDraft 建一条「采购 → 验货 → 草稿」链路并返回采购单与草稿主键。
// handler 是完整路由树；session 是管理员会话；listedCookieID 是草稿上的上架账号。
// 返回值依次是采购单主键与草稿主键。本函数刻意不执行上架：账号归属校验由改价 handler 自己完成，
// 未上架草稿足以覆盖只关心传输层前置校验的分支。
func createRepriceDraft(t *testing.T, handler http.Handler, session *http.Cookie, listedCookieID string) (int64, int64) {
	t.Helper()
	t.Setenv("XIANYU_UPLOAD_DIR", t.TempDir())
	// imageID 是本次上传成功的实拍图主键。
	imageID := uploadRepriceImage(t, handler, session)
	// purchaseID 是待验货采购单主键。
	purchaseID := createRepricePurchase(t, handler, session)
	// purchasePath 是目标采购单路径。
	purchasePath := "/api/v1/resale/purchases/" + itoa(purchaseID)
	// inspectionBody 是结论通过的验货请求体；只有 pass 允许生成与发布上架草稿。
	inspectionBody := `{"result":"pass","unboxed":true,"accessories":"原装线材","serial_no":"SN-1","flaw_note":"无",` +
		`"image_ids":[` + itoa(imageID) + `],"inspected_at":1700000100}`
	// added 保存验货记录创建响应。
	added := resaleRequest(t, handler, session, http.MethodPost, purchasePath+"/inspections", []byte(inspectionBody))
	if added.Code != http.StatusCreated {
		t.Fatalf("追加验货记录 status=%d body=%s", added.Code, added.Body.String())
	}
	// draftBody 是草稿创建请求体：类目三字段、发货地八字段与实拍图一次给齐，缺一项就永远发不出去。
	draftBody := `{"listed_cookie_id":"` + listedCookieID + `","title":"二手显示器","description":"屏幕无划痕，配件齐全",` +
		`"price":"169.00","original_price":"0.00","quantity":1,"postage_mode":"free","postage":"0.00",` +
		`"location":{"area":"西湖区","city":"杭州市","division_id":"330106","longitude":120.1551,"latitude":30.2741,` +
		`"poi_id":"poi-1","poi_name":"某小区","province":"浙江省"},` +
		`"cat_id":"5001","cat_name":"数码","channel_cat_id":"6001","tb_cat_id":"7001","image_ids":[` + itoa(imageID) + `]}`
	// draftCreated 保存草稿创建响应。
	draftCreated := resaleRequest(t, handler, session, http.MethodPost, purchasePath+"/drafts", []byte(draftBody))
	// draft 保存落库后的草稿。
	var draft resaleDraftResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(draftCreated.Body.Bytes(), &draft); err != nil || draftCreated.Code != http.StatusCreated || draft.ID == 0 {
		t.Fatalf("创建草稿 status=%d body=%s", draftCreated.Code, draftCreated.Body.String())
	}
	return purchaseID, draft.ID
}

// newRepriceFixture 构造一个已完成「采购 → 验货 → 草稿 → 上架」的改价夹具。
// 上架会把采购单置为已上架并写入上架账号与平台商品标识，因此底价反查、在售状态与商品标识三道闸门都成立。
// 返回值是本次用例独占的夹具；平台替身默认改价成功，生效价等于目标价。
func newRepriceFixture(t *testing.T) *repriceFixture {
	t.Helper()
	// srv、store、cleanup 分别是当前用例独占的真实 Server、数据库仓储聚合入口与资源释放函数。
	srv, store, cleanup := newTestServer(t)
	t.Cleanup(cleanup)
	// handler 是完整路由树。
	handler := srv.Router()
	// session 是管理员会话。
	session := loginHelper(t, handler)
	// purchaseID、draftID 分别是本次夹具的采购单主键与草稿主键。
	purchaseID, draftID := createRepriceDraft(t, handler, session, "acc1")
	// stub 是本次夹具使用的平台替身。
	stub := newStubRepriceMTop()
	setTestMTop(srv, stub)
	// draftPath 是目标草稿路径。
	draftPath := "/api/v1/resale/drafts/" + itoa(draftID)
	// published 保存草稿发布响应。
	published := resaleRequest(t, handler, session, http.MethodPost, draftPath+"/publish", nil)
	if published.Code != http.StatusOK {
		t.Fatalf("发布草稿 status=%d body=%s", published.Code, published.Body.String())
	}
	return &repriceFixture{
		srv: srv, store: store, handler: handler, session: session,
		purchaseID: purchaseID, draftID: draftID, draftPath: draftPath, stub: stub,
	}
}

// TestResaleRepriceHandlersContract 覆盖受控在售改价与改价审计两个端点的真实成功响应契约。
//
// 成功路径必须同时满足全部本地闸门与平台三项核对：草稿已上架、采购单已上架、冻结底价存在且不被跌破、
// 频率与熔断闸门放行，平台写前快照高于目标价且回读生效价等于目标价。
// 审计列表必须返回同一次改价的 applied 事件，且两个响应体都不得出现任何账号凭证。
func TestResaleRepriceHandlersContract(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// repriced 保存改价响应。
	repriced := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"150.00","confirm":true}`))
	// response 保存解码后的改价响应。
	response := decodeRepriceResponse(t, repriced, http.StatusOK)
	if response.DraftID != fixture.draftID || response.BeforePrice != "169.00" || response.AppliedPrice != "150.00" ||
		response.FloorPrice != "110.00" || response.Skipped || response.Reason == "" {
		t.Fatalf("改价成功响应不符合预期: %+v", response)
	}
	if fixture.stub.editPriceCalls != 1 || fixture.stub.lastTargetCents != 15000 {
		t.Fatalf("一次改价操作必须恰好对应一次平台改价调用: calls=%d target=%d", fixture.stub.editPriceCalls, fixture.stub.lastTargetCents)
	}
	// listed 保存审计列表响应。
	listed := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events", nil)
	// events 保存解码后的审计事件。
	events := decodeRepriceEvents(t, listed, http.StatusOK)
	if len(events) != 1 {
		t.Fatalf("审计列表必须恰好返回一条事件: %+v", events)
	}
	// event 是本次改价对应的唯一审计事件。
	event := events[0]
	if event.Status != "applied" || !event.PlatformContacted || event.BeforePrice != "169.00" ||
		event.AfterPrice != "150.00" || event.FloorPrice != "110.00" || event.CookieID != "acc1" ||
		event.ItemID != "resale-item-1" || event.PurchaseID != fixture.purchaseID || event.DraftID != fixture.draftID ||
		event.ID <= 0 || event.CreatedAt <= 0 {
		t.Fatalf("审计事件不符合预期: %+v", event)
	}
	assertNoCredentialLeak(t, repriced.Body.String())
	assertNoCredentialLeak(t, listed.Body.String())
}

// TestResaleRepriceRequiresExplicitConfirmation 验证缺少二次确认时返回 400、平台零请求且不留审计。
//
// 二次确认由传输层承载：应用层改价用例的签名不含确认参数，因此 handler 必须在任何应用层调用之前拦截。
// 这次拒绝不允许留下审计事件，也不允许发出任何平台请求——发出去再拒绝等于让使用者在不知情时改动平台价格。
func TestResaleRepriceRequiresExplicitConfirmation(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// falseConfirm 保存显式传 false 时的改价响应。
	falseConfirm := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"150.00","confirm":false}`))
	if falseConfirm.Code != http.StatusBadRequest || !strings.Contains(falseConfirm.Body.String(), "改价必须二次确认") {
		t.Fatalf("缺少二次确认必须返回 400: status=%d body=%s", falseConfirm.Code, falseConfirm.Body.String())
	}
	// absentConfirm 保存完全不带确认字段时的改价响应；缺字段与显式 false 必须同等拒绝。
	absentConfirm := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"150.00"}`))
	if absentConfirm.Code != http.StatusBadRequest {
		t.Fatalf("缺确认字段必须返回 400: status=%d body=%s", absentConfirm.Code, absentConfirm.Body.String())
	}
	if fixture.stub.editPriceCalls != 0 {
		t.Fatalf("缺少二次确认时不得发起平台改价请求: calls=%d", fixture.stub.editPriceCalls)
	}
	// listed 保存审计列表响应；传输层拒绝不进入应用层，因此不得留下任何审计事件。
	listed := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events", nil)
	if listed.Code != http.StatusOK || strings.TrimSpace(listed.Body.String()) != "[]" {
		t.Fatalf("空审计必须序列化为空数组而不是 null: status=%d body=%s", listed.Code, listed.Body.String())
	}
}

// TestResaleRepriceRejectsInvalidAmount 验证金额格式错误与非正金额都返回 400 且平台零请求。
//
// 格式错误由传输层解析拦截；非正金额必须进入应用层闸门才被拒绝，并留下一条零平台请求的 skipped 审计事件。
// 该事件的底价未被确认，因此响应里必须输出 "0.00" 而不是 "0"，否则前端会把未知成本下限显示成零元。
func TestResaleRepriceRejectsInvalidAmount(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// malformed 保存金额无法解析时的改价响应。
	malformed := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"abc","confirm":true}`))
	if malformed.Code != http.StatusBadRequest || !strings.Contains(malformed.Body.String(), "金额格式错误") {
		t.Fatalf("金额格式错误必须返回 400: status=%d body=%s", malformed.Code, malformed.Body.String())
	}
	// threeDecimals 保存三位小数金额的改价响应。
	threeDecimals := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"1.234","confirm":true}`))
	if threeDecimals.Code != http.StatusBadRequest {
		t.Fatalf("三位小数金额必须返回 400: status=%d body=%s", threeDecimals.Code, threeDecimals.Body.String())
	}
	// empty 保存金额为空串时的改价响应；空串解析为 0 分，由应用层正金额闸门拒绝。
	empty := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"","confirm":true}`))
	if empty.Code != http.StatusBadRequest {
		t.Fatalf("非正金额必须返回 400: status=%d body=%s", empty.Code, empty.Body.String())
	}
	if fixture.stub.editPriceCalls != 0 {
		t.Fatalf("金额非法时不得发起平台改价请求: calls=%d", fixture.stub.editPriceCalls)
	}
	// listed 保存审计列表响应；只有进入应用层的非正金额那一次会留下 skipped 事件。
	listed := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events", nil)
	// events 保存解码后的审计事件。
	events := decodeRepriceEvents(t, listed, http.StatusOK)
	if len(events) != 1 {
		t.Fatalf("只有应用层拒绝才写审计: %+v", events)
	}
	// event 是唯一那条被本地闸门拦下的审计事件。
	event := events[0]
	if event.Status != "skipped" || event.PlatformContacted || event.FloorPrice != "0.00" ||
		event.BeforePrice != "0.00" || event.AfterPrice != "0.00" {
		t.Fatalf("未确认底价必须输出 0.00 而不是 0: %+v", event)
	}
}

// TestResaleRepriceDraftNotFound 验证草稿不存在时返回 404、平台零请求且不留审计。
func TestResaleRepriceDraftNotFound(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// missing 保存草稿不存在时的改价响应。
	missing := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost,
		"/api/v1/resale/drafts/999999/reprice", []byte(`{"price":"150.00","confirm":true}`))
	if missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), "上架草稿不存在") {
		t.Fatalf("草稿不存在必须返回 404: status=%d body=%s", missing.Code, missing.Body.String())
	}
	if fixture.stub.editPriceCalls != 0 {
		t.Fatalf("草稿不存在时不得发起平台改价请求: calls=%d", fixture.stub.editPriceCalls)
	}
	// listed 保存审计列表响应；传输层 404 不进入应用层，不得留下审计事件。
	listed := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events", nil)
	if strings.TrimSpace(listed.Body.String()) != "[]" {
		t.Fatalf("草稿不存在不得写审计: body=%s", listed.Body.String())
	}
}

// TestResaleRepriceForeignAccountForbidden 验证草稿上的上架账号不属于当前用户时返回 403 且平台零请求。
//
// 归属校验必须排在应用层调用之前：否则调用方可以拿别人的账号去给别人的在售商品改价。
// 该校验只读账号所有权元数据，不得解密任何凭证，因此响应体也不允许出现凭证片段。
func TestResaleRepriceForeignAccountForbidden(t *testing.T) {
	// srv、store、cleanup 分别是当前用例独占的真实 Server、数据库仓储聚合入口与资源释放函数。
	srv, store, cleanup := newTestServer(t)
	t.Cleanup(cleanup)
	// handler 是完整路由树。
	handler := srv.Router()
	// session 是管理员会话。
	session := loginHelper(t, handler)
	// ctx 是夹具写入使用的无取消上下文。
	ctx := context.Background()
	// created、createErr 保存第二个用户的创建结果与失败原因。
	created, createErr := store.Users.Create(ctx, "reprice-member", "reprice-member@example.com", "memberpw")
	if createErr != nil || !created {
		t.Fatalf("创建第二个用户失败: ok=%v err=%v", created, createErr)
	}
	// member、memberErr 保存第二个用户与读取失败原因。
	member, memberErr := store.Users.GetByUsername(ctx, "reprice-member")
	if memberErr != nil {
		t.Fatalf("读取第二个用户失败: %v", memberErr)
	}
	// saveErr 保存把账号归属给第二个用户的结果。
	if saveErr := store.Cookies.Save(ctx, "acc2", "unb=other", member.ID); saveErr != nil {
		t.Fatalf("创建他人账号失败: %v", saveErr)
	}
	// stub 是本次用例使用的平台替身；本用例不允许它收到任何改价调用。
	stub := newStubRepriceMTop()
	setTestMTop(srv, stub)
	// _、draftID 分别是不需要读取的采购单主键与上架账号属于他人的草稿主键。
	_, draftID := createRepriceDraft(t, handler, session, "acc2")
	// forbidden 保存越权改价响应。
	forbidden := resaleRequest(t, handler, session, http.MethodPost,
		"/api/v1/resale/drafts/"+itoa(draftID)+"/reprice", []byte(`{"price":"150.00","confirm":true}`))
	if forbidden.Code != http.StatusForbidden || !strings.Contains(forbidden.Body.String(), "无权限操作该账号") {
		t.Fatalf("越权账号必须返回 403: status=%d body=%s", forbidden.Code, forbidden.Body.String())
	}
	if stub.editPriceCalls != 0 {
		t.Fatalf("越权账号不得发起平台改价请求: calls=%d", stub.editPriceCalls)
	}
	assertNoCredentialLeak(t, forbidden.Body.String())
}

// TestResaleRepriceFloorGate 验证冻结底价是下限而不是禁区：低于底价拒绝且平台零请求，等于底价放行。
//
// 底价未知时降价等于用未知成本做亏损决策，因此底价闸门必须排在频率闸门之前；
// 等于底价必须放行，否则使用者在零毛利边界上永远无法成交。
func TestResaleRepriceFloorGate(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具，冻结底价为 110.00 元。
	fixture := newRepriceFixture(t)
	// breached 保存跌破底价时的改价响应。
	breached := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"109.99","confirm":true}`))
	if breached.Code != http.StatusConflict || !strings.Contains(breached.Body.String(), "改价目标跌破冻结底价") {
		t.Fatalf("跌破底价必须返回 409: status=%d body=%s", breached.Code, breached.Body.String())
	}
	if fixture.stub.editPriceCalls != 0 {
		t.Fatalf("跌破底价时不得发起平台改价请求: calls=%d", fixture.stub.editPriceCalls)
	}
	// exact 保存等于底价时的改价响应；被本地闸门拦下的尝试不联系平台，因此不消耗频率预算。
	exact := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"110.00","confirm":true}`))
	// response 保存解码后的改价响应。
	response := decodeRepriceResponse(t, exact, http.StatusOK)
	if response.AppliedPrice != "110.00" || response.FloorPrice != "110.00" || response.Skipped {
		t.Fatalf("等于底价必须放行: %+v", response)
	}
	if fixture.stub.editPriceCalls != 1 || fixture.stub.lastTargetCents != 11000 {
		t.Fatalf("等于底价必须恰好对应一次平台改价调用: calls=%d target=%d", fixture.stub.editPriceCalls, fixture.stub.lastTargetCents)
	}
}

// TestResaleRepriceRateLimited 验证同一账号两次平台改价间隔不足最小间隔时返回 429 且不再发起平台请求。
//
// 频率闸门是防风控的硬约束：被拦下的尝试不得联系平台，也不得把「已联系」写成事实。
func TestResaleRepriceRateLimited(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// first 保存第一次改价响应。
	first := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"150.00","confirm":true}`))
	if first.Code != http.StatusOK {
		t.Fatalf("第一次改价必须成功: status=%d body=%s", first.Code, first.Body.String())
	}
	// second 保存紧随其后的第二次改价响应。
	second := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"140.00","confirm":true}`))
	if second.Code != http.StatusTooManyRequests || !strings.Contains(second.Body.String(), "改价频率受限") {
		t.Fatalf("间隔不足必须返回 429: status=%d body=%s", second.Code, second.Body.String())
	}
	if fixture.stub.editPriceCalls != 1 {
		t.Fatalf("频率受限时不得再发起平台改价请求: calls=%d", fixture.stub.editPriceCalls)
	}
}

// TestResaleRepriceUncertainResult 验证平台生效价与目标价不一致时返回 409 并写入 uncertain 审计。
//
// uncertain 是永久状态：应用层据此禁止自动重放，使用者必须人工核对平台实际价格后才能恢复。
// 本用例同时断言不会因为结果不确定而再发第二次平台请求。
func TestResaleRepriceUncertainResult(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// 平台回读生效价与目标价不一致：无法证明平台按要求改价，只能标记不确定交人工核对。
	fixture.stub.editPrice = func(context.Context, string, string, int64) (*mtop.ItemEditPriceResult, error) {
		return &mtop.ItemEditPriceResult{BeforePriceCents: 16900, AppliedPriceCents: 14900}, nil
	}
	// uncertain 保存结果不确定时的改价响应。
	uncertain := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"150.00","confirm":true}`))
	if uncertain.Code != http.StatusConflict || !strings.Contains(uncertain.Body.String(), "改价结果不确定") {
		t.Fatalf("结果不确定必须返回 409: status=%d body=%s", uncertain.Code, uncertain.Body.String())
	}
	if fixture.stub.editPriceCalls != 1 {
		t.Fatalf("不确定结果不得自动重放: calls=%d", fixture.stub.editPriceCalls)
	}
	// listed 保存审计列表响应。
	listed := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events", nil)
	// events 保存解码后的审计事件。
	events := decodeRepriceEvents(t, listed, http.StatusOK)
	if len(events) != 1 || events[0].Status != "uncertain" || !events[0].PlatformContacted ||
		events[0].BeforePrice != "169.00" || events[0].AfterPrice != "149.00" {
		t.Fatalf("不确定结果必须如实写入审计: %+v", events)
	}
}

// TestResaleRepriceCircuitOpenAfterUncertain 验证该账号最近一次联系平台的结果不确定时熔断并返回 409。
//
// 熔断只看真正联系过平台的事件：skipped 事件不联系平台，绝不能用于复位熔断。
// 本用例直接把一条距今足够久的不确定事件写入审计，使频率闸门放行而熔断闸门拒绝，
// 从而证明熔断判定独立于频率判定，而不是被频率闸门掩盖。
func TestResaleRepriceCircuitOpenAfterUncertain(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// ctx 是夹具写入使用的无取消上下文。
	ctx := context.Background()
	// admin、adminErr 保存固定管理员用户与读取失败原因。
	admin, adminErr := fixture.store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatalf("读取管理员失败: %v", adminErr)
	}
	// _、appendErr 保存写入历史不确定事件的失败原因；时间取 200 秒前，使频率闸门放行而熔断闸门拒绝。
	_, appendErr := fixture.store.ResaleReprice.Append(ctx, db.ResaleRepriceEvent{
		UserID: admin.ID, PurchaseID: fixture.purchaseID, DraftID: fixture.draftID,
		CookieID: "acc1", ItemID: "resale-item-1", BeforePriceCents: 16900, AfterPriceCents: 0,
		FloorPriceCents: 11000, Status: "uncertain", PlatformContacted: true,
		Reason: "历史不确定结果", CreatedAtUnix: time.Now().Unix() - 200,
	})
	if appendErr != nil {
		t.Fatalf("写入历史不确定事件失败: %v", appendErr)
	}
	// circuit 保存熔断时的改价响应。
	circuit := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"150.00","confirm":true}`))
	if circuit.Code != http.StatusConflict || !strings.Contains(circuit.Body.String(), "改价已熔断") {
		t.Fatalf("熔断必须返回 409: status=%d body=%s", circuit.Code, circuit.Body.String())
	}
	if fixture.stub.editPriceCalls != 0 {
		t.Fatalf("熔断时不得发起平台改价请求: calls=%d", fixture.stub.editPriceCalls)
	}
}

// TestResaleRepriceAuditFailureStillSucceeds 验证平台已确认改价生效但审计写入失败时仍返回 200。
//
// 把「已生效」翻成错误状态码会让使用者以为价格没改而再点一次，从而对同一件商品发出第二次真实降价；
// 因此审计缺失只能以原因后缀告知需要补记，不得改变成功语义，也不得触发任何重放。
func TestResaleRepriceAuditFailureStillSucceeds(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// ctx 是写入触发器使用的无取消上下文。
	ctx := context.Background()
	// trigger 让审计表只读：SELECT 仍可用（本地闸门照常读取），INSERT 一律失败。
	trigger := `CREATE TRIGGER reprice_audit_disabled BEFORE INSERT ON resale_reprice_events
		BEGIN SELECT RAISE(ABORT, 'audit disabled for contract test'); END`
	// _、execErr 保存创建触发器的失败原因。
	if _, execErr := fixture.store.DB.ExecContext(ctx, trigger); execErr != nil {
		t.Fatalf("创建审计失败触发器失败: %v", execErr)
	}
	// applied 保存改价响应。
	applied := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"150.00","confirm":true}`))
	// response 保存解码后的改价响应。
	response := decodeRepriceResponse(t, applied, http.StatusOK)
	if response.AppliedPrice != "150.00" || !strings.Contains(response.Reason, resaleRepriceAuditMissingSuffix) {
		t.Fatalf("审计缺失必须仍返回成功并追加补记说明: %+v", response)
	}
	if fixture.stub.editPriceCalls != 1 {
		t.Fatalf("审计缺失不得触发重放: calls=%d", fixture.stub.editPriceCalls)
	}
}

// TestResaleRepricePlatformRejectedIsBadGateway 验证平台明确拒绝时返回 502 且不回显平台原始错误文本。
//
// 平台原始报错既可能包含账号相关内部标识，也可能让使用者误以为「重试几次就好」而反复触发风控，
// 因此传输层统一改用固定文案；是否需要人工核对由状态码与审计列表告知使用者。
func TestResaleRepricePlatformRejectedIsBadGateway(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// 平台在成功返回码下明确声明本次编辑未生效：价格未变，使用者修正条件后可以再次尝试。
	fixture.stub.editPrice = func(context.Context, string, string, int64) (*mtop.ItemEditPriceResult, error) {
		return nil, mtop.ErrItemEditRejected
	}
	// rejected 保存平台拒绝时的改价响应。
	rejected := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"150.00","confirm":true}`))
	if rejected.Code != http.StatusBadGateway || !strings.Contains(rejected.Body.String(), resaleRepriceFailureMessage) {
		t.Fatalf("平台拒绝必须返回 502 与固定文案: status=%d body=%s", rejected.Code, rejected.Body.String())
	}
	if strings.Contains(rejected.Body.String(), "平台明确拒绝改价请求") {
		t.Fatalf("不得回显平台原始错误文本: body=%s", rejected.Body.String())
	}
	assertNoCredentialLeak(t, rejected.Body.String())
	// listed 保存审计列表响应；平台拒绝必须记为 rejected 且联系过平台，宁可多计一次联系也不能少计。
	listed := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events", nil)
	// events 保存解码后的审计事件。
	events := decodeRepriceEvents(t, listed, http.StatusOK)
	if len(events) != 1 || events[0].Status != "rejected" || !events[0].PlatformContacted {
		t.Fatalf("平台拒绝必须记为 rejected: %+v", events)
	}
}

// TestResaleRepriceCapabilityNotWiredIsBadGateway 验证注入的平台客户端不具备改价能力时返回 502。
//
// 改价能力刻意不在 mtop.Client 接口内，由适配器按需类型断言；断言失败必须给出明确错误而不是静默成功，
// 否则使用者会以为价格已经降下来，实际商品仍按原价在售。能力断言排在读取凭证之前，
// 因此该分支不得解密任何账号 Cookie。
func TestResaleRepriceCapabilityNotWiredIsBadGateway(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// plainStub 是不实现改价能力的平台替身，只保留发布能力。
	plainStub := &stubPublishMTop{publish: func(context.Context, string, mtop.PublishItemRequest) (*mtop.PublishItemResult, error) {
		return &mtop.PublishItemResult{ItemID: "resale-item-1"}, nil
	}}
	setTestMTop(fixture.srv, plainStub)
	// unsupported 保存改价能力未接入时的改价响应。
	unsupported := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"150.00","confirm":true}`))
	if unsupported.Code != http.StatusBadGateway || !strings.Contains(unsupported.Body.String(), resaleRepriceFailureMessage) {
		t.Fatalf("改价能力未接入必须返回 502: status=%d body=%s", unsupported.Code, unsupported.Body.String())
	}
	assertNoCredentialLeak(t, unsupported.Body.String())
}

// TestResaleRepriceEventsListing 验证审计列表端点的条数收敛、非法参数、跨用户隔离与空结果形状。
//
// 审计含成交金额与账号标识，归属过滤必须在 SQL 内完成：跨用户泄漏等于泄漏经营数据。
// 空结果必须序列化为空数组而不是 null，否则前端会把「没有记录」与「读取失败」混为一谈。
// 超过硬上限必须截断而不是报错：静默丢数据会让使用者以为某次改价从未发生过。
func TestResaleRepriceEventsListing(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// ctx 是夹具写入使用的无取消上下文。
	ctx := context.Background()
	// admin、adminErr 保存固定管理员用户与读取失败原因。
	admin, adminErr := fixture.store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatalf("读取管理员失败: %v", adminErr)
	}
	// inserted 是本次批量写入的审计事件条数；必须超过硬上限 1000 才能观察到截断。
	const inserted = 1005
	// index 是当前写入事件的序号，同时用作时间戳以保持稳定倒序。
	for index := 0; index < inserted; index++ {
		// _、appendErr 保存单条审计事件的写入结果与失败原因。
		if _, appendErr := fixture.store.ResaleReprice.Append(ctx, db.ResaleRepriceEvent{
			UserID: admin.ID, PurchaseID: fixture.purchaseID, DraftID: fixture.draftID,
			CookieID: "acc1", ItemID: "resale-item-1", BeforePriceCents: 16900, AfterPriceCents: 15000,
			FloorPriceCents: 11000, Status: "applied", PlatformContacted: true,
			Reason: "批量夹具", CreatedAtUnix: 1700000000 + int64(index),
		}); appendErr != nil {
			t.Fatalf("写入审计夹具失败: %v", appendErr)
		}
	}
	// invalid 保存非法条数参数的审计列表响应。
	invalid := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events?limit=abc", nil)
	if invalid.Code != http.StatusBadRequest || !strings.Contains(invalid.Body.String(), "条数参数无效") {
		t.Fatalf("非法条数必须返回 400: status=%d body=%s", invalid.Code, invalid.Body.String())
	}
	// nonPositive 保存非正条数参数的审计列表响应。
	nonPositive := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events?limit=0", nil)
	if nonPositive.Code != http.StatusBadRequest {
		t.Fatalf("非正条数必须返回 400: status=%d body=%s", nonPositive.Code, nonPositive.Body.String())
	}
	// defaulted 保存缺省条数时的审计列表响应。
	defaulted := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events", nil)
	// defaultEvents 保存缺省条数时解码后的审计事件。
	defaultEvents := decodeRepriceEvents(t, defaulted, http.StatusOK)
	if len(defaultEvents) != 200 {
		t.Fatalf("缺省条数必须使用默认上限 200: got=%d", len(defaultEvents))
	}
	// clamped 保存条数超过硬上限时的审计列表响应。
	clamped := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events?limit=5000", nil)
	// clampedEvents 保存超过硬上限时解码后的审计事件。
	clampedEvents := decodeRepriceEvents(t, clamped, http.StatusOK)
	if len(clampedEvents) != 1000 {
		t.Fatalf("超过硬上限必须截断到 1000 而不是报错或静默丢数据: got=%d", len(clampedEvents))
	}
	// created、createErr 保存第二个用户的创建结果与失败原因。
	created, createErr := fixture.store.Users.Create(ctx, "reprice-events-member", "reprice-events-member@example.com", "memberpw")
	if createErr != nil || !created {
		t.Fatalf("创建第二个用户失败: ok=%v err=%v", created, createErr)
	}
	// memberSession 是第二个用户的会话。
	memberSession := loginAsHelper(t, fixture.handler, "reprice-events-member", "memberpw")
	// isolated 保存第二个用户的审计列表响应；他不得看到管理员名下的任何一条审计事件。
	isolated := resaleRequest(t, fixture.handler, memberSession, http.MethodGet, "/api/v1/resale/reprice-events", nil)
	if isolated.Code != http.StatusOK || strings.TrimSpace(isolated.Body.String()) != "[]" {
		t.Fatalf("跨用户必须完全隔离且空结果为空数组: status=%d body=%s", isolated.Code, isolated.Body.String())
	}
}

// TestResaleRepriceHandlerRejectsUnauthenticatedAndMalformedRequests 验证改价与审计列表两个端点在
// 认证、路径主键与请求体三道传输层前置校验上的拒绝行为。
//
// 直接调用 Handler 时认证中间件与路由匹配都不在链上，因此这两样必须显式补齐；
// 走完整 Router 的用例已经覆盖成功与契约路径，这里只用来触达各 Handler 内部的失败分支。
// 三道校验都必须在触碰应用层之前拦下：路径主键非法时应用层会拿着零值主键去查库，
// 请求体损坏时应用层会拿到零值 DTO，而零值 DTO 既没有确认也没有金额。
func TestResaleRepriceHandlerRejectsUnauthenticatedAndMalformedRequests(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()

	t.Run("改价匿名请求", func(t *testing.T) {
		// recorder 保存改价 Handler 的 HTTP 响应。
		recorder := httptest.NewRecorder()
		srv.repriceResaleDraft(recorder, resaleDirectRequest(http.MethodPost,
			"/api/v1/resale/drafts/1/reprice", strings.NewReader(`{"price":"150.00","confirm":true}`),
			map[string]string{"draft_id": "1"}, false))
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("缺少会话必须返回 401: status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("审计列表匿名请求", func(t *testing.T) {
		// recorder 保存审计列表 Handler 的 HTTP 响应。
		recorder := httptest.NewRecorder()
		srv.listResaleRepriceEvents(recorder, resaleDirectRequest(http.MethodGet,
			"/api/v1/resale/reprice-events", nil, nil, false))
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("缺少会话必须返回 401: status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("路径主键非数字", func(t *testing.T) {
		// recorder 保存改价 Handler 的 HTTP 响应。
		recorder := httptest.NewRecorder()
		srv.repriceResaleDraft(recorder, resaleDirectRequest(http.MethodPost,
			"/api/v1/resale/drafts/abc/reprice", strings.NewReader(`{"price":"150.00","confirm":true}`),
			map[string]string{"draft_id": "abc"}, true))
		if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "草稿标识无效") {
			t.Fatalf("路径主键非数字必须返回 400: status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("路径主键非正", func(t *testing.T) {
		// recorder 保存改价 Handler 的 HTTP 响应。
		recorder := httptest.NewRecorder()
		srv.repriceResaleDraft(recorder, resaleDirectRequest(http.MethodPost,
			"/api/v1/resale/drafts/0/reprice", strings.NewReader(`{"price":"150.00","confirm":true}`),
			map[string]string{"draft_id": "0"}, true))
		if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "草稿标识无效") {
			t.Fatalf("路径主键非正必须返回 400: status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("请求体损坏", func(t *testing.T) {
		// recorder 保存改价 Handler 的 HTTP 响应。
		recorder := httptest.NewRecorder()
		srv.repriceResaleDraft(recorder, resaleDirectRequest(http.MethodPost,
			"/api/v1/resale/drafts/1/reprice", strings.NewReader("{"),
			map[string]string{"draft_id": "1"}, true))
		if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "请求格式错误") {
			t.Fatalf("请求体损坏必须返回 400: status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})
}

// TestResaleRepriceRejectsLockedDraft 验证草稿不是已上架状态时返回 409 且平台零请求。
//
// 草稿被改回可编辑状态时，应用层状态闸门必须拒绝：此时既不能证明商品在售，
// 也不能按已上架事实发起改价。审计必须留下一条零平台请求的 skipped 事件，
// 让使用者能从审计里看出这次尝试发生过，而不是「什么都没发生」。
func TestResaleRepriceRejectsLockedDraft(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// ctx 是直连 SQL 改写草稿状态使用的无取消上下文。
	ctx := context.Background()
	// _、execErr 保存把草稿改回可编辑状态的执行结果与失败原因。
	if _, execErr := fixture.store.DB.ExecContext(ctx,
		`UPDATE resale_drafts SET status='draft' WHERE id=?`, fixture.draftID); execErr != nil {
		t.Fatalf("改写草稿状态失败: %v", execErr)
	}
	// locked 保存草稿已锁定时的改价响应。
	locked := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"150.00","confirm":true}`))
	if locked.Code != http.StatusConflict || !strings.Contains(locked.Body.String(), "草稿或采购单已锁定，不能改价") {
		t.Fatalf("草稿非已上架必须返回 409: status=%d body=%s", locked.Code, locked.Body.String())
	}
	if fixture.stub.editPriceCalls != 0 {
		t.Fatalf("草稿非已上架时不得发起平台改价请求: calls=%d", fixture.stub.editPriceCalls)
	}
	// listed 保存审计列表响应。
	listed := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events", nil)
	// events 保存解码后的审计事件。
	events := decodeRepriceEvents(t, listed, http.StatusOK)
	if len(events) != 1 || events[0].Status != "skipped" || events[0].PlatformContacted {
		t.Fatalf("被本地闸门拦下必须记一条零平台请求的 skipped 事件: %+v", events)
	}
	assertNoCredentialLeak(t, locked.Body.String())
}

// TestResaleRepriceRejectsUncertainDraft 验证草稿远端状态不确定时返回 409 且平台零请求。
//
// 不确定状态下既不能证明商品在售也不能证明已不在售，再发一次请求只会把「不确定」变成「更不确定」，
// 因此本批永久拒绝改价。该拒绝与「本次改价可能已被平台执行」严格区分：审计必须是零平台请求的 skipped，
// 否则调用方会误判平台是否已被联系。
func TestResaleRepriceRejectsUncertainDraft(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// ctx 是直连 SQL 改写草稿状态使用的无取消上下文。
	ctx := context.Background()
	// _、execErr 保存把草稿改为不确定状态的执行结果与失败原因。
	if _, execErr := fixture.store.DB.ExecContext(ctx,
		`UPDATE resale_drafts SET status='uncertain' WHERE id=?`, fixture.draftID); execErr != nil {
		t.Fatalf("改写草稿状态失败: %v", execErr)
	}
	// uncertain 保存草稿远端状态不确定时的改价响应。
	uncertain := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"150.00","confirm":true}`))
	if uncertain.Code != http.StatusConflict || !strings.Contains(uncertain.Body.String(), "草稿远端状态不确定，不能改价，需人工核对") {
		t.Fatalf("草稿不确定必须返回 409: status=%d body=%s", uncertain.Code, uncertain.Body.String())
	}
	if fixture.stub.editPriceCalls != 0 {
		t.Fatalf("草稿不确定时不得发起平台改价请求: calls=%d", fixture.stub.editPriceCalls)
	}
	// listed 保存审计列表响应。
	listed := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events", nil)
	// events 保存解码后的审计事件。
	events := decodeRepriceEvents(t, listed, http.StatusOK)
	if len(events) != 1 || events[0].Status != "skipped" || events[0].PlatformContacted {
		t.Fatalf("草稿不确定的拒绝必须记为零平台请求的 skipped: %+v", events)
	}
	assertNoCredentialLeak(t, uncertain.Body.String())
}

// TestResaleRepriceRejectsMissingFloor 验证底价反查落空时返回 409 且平台零请求。
//
// 底价是成本下限的唯一权威来源：反查落空意味着不知道这件在售商品的成本，
// 此时降价等于用未知成本做亏损决策，因此必须在联系平台之前就拒绝。
// 审计里的底价必须输出 "0.00" 而不是 "0"：未确认的成本下限不能被展示成零元。
func TestResaleRepriceRejectsMissingFloor(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// ctx 是直连 SQL 改写采购单上架商品标识使用的无取消上下文。
	ctx := context.Background()
	// _、execErr 保存让底价反查落空的执行结果与失败原因。
	// 草稿上的平台商品标识保持不变，只把采购单的上架商品标识改成另一个值，
	// 使「账号 + 商品标识 + 仍可能成交的状态」这条反查条件不再命中任何行。
	if _, execErr := fixture.store.DB.ExecContext(ctx,
		`UPDATE resale_purchases SET listed_item_id='other-item' WHERE id=?`, fixture.purchaseID); execErr != nil {
		t.Fatalf("改写采购单上架商品标识失败: %v", execErr)
	}
	// noFloor 保存底价反查落空时的改价响应。
	noFloor := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"150.00","confirm":true}`))
	if noFloor.Code != http.StatusConflict || !strings.Contains(noFloor.Body.String(), "无关联采购单，无法确认成本下限，不能改价") {
		t.Fatalf("底价未知必须返回 409: status=%d body=%s", noFloor.Code, noFloor.Body.String())
	}
	if fixture.stub.editPriceCalls != 0 {
		t.Fatalf("底价未知时不得发起平台改价请求: calls=%d", fixture.stub.editPriceCalls)
	}
	// listed 保存审计列表响应。
	listed := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events", nil)
	// events 保存解码后的审计事件。
	events := decodeRepriceEvents(t, listed, http.StatusOK)
	if len(events) != 1 || events[0].Status != "skipped" || events[0].PlatformContacted ||
		events[0].FloorPrice != "0.00" {
		t.Fatalf("底价未知必须记为零平台请求的 skipped 且底价为 0.00: %+v", events)
	}
	assertNoCredentialLeak(t, noFloor.Body.String())
}

// TestResaleRepricePortViolationIsConflict 验证端口违约（平台快照售价不高于改价目标）时返回 409。
//
// 平台层本应在写请求发出之前就拦下这种情况（零写请求），走到应用层这一判定说明写请求已经发出，
// 平台可能已把价格改高。本批不做自动回滚，因此只能标记不确定交人工核对。
// 传输层必须优先展示「方向错误」而不是笼统的「结果不确定」：前者告诉使用者平台价格可能已被改高。
func TestResaleRepricePortViolationIsConflict(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// 端口违约替身：平台快照售价等于改价目标，写请求却已发出。
	fixture.stub.editPrice = func(context.Context, string, string, int64) (*mtop.ItemEditPriceResult, error) {
		return &mtop.ItemEditPriceResult{BeforePriceCents: 15000, AppliedPriceCents: 15000}, nil
	}
	// violated 保存端口违约时的改价响应。
	violated := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"150.00","confirm":true}`))
	if violated.Code != http.StatusConflict ||
		!strings.Contains(violated.Body.String(), "改价目标不低于平台当前售价，本批只做降价") {
		t.Fatalf("端口违约必须返回 409 且优先展示方向错误: status=%d body=%s", violated.Code, violated.Body.String())
	}
	if fixture.stub.editPriceCalls != 1 {
		t.Fatalf("端口违约发生在平台阶段，必须恰好对应一次平台改价调用: calls=%d", fixture.stub.editPriceCalls)
	}
	// listed 保存审计列表响应。
	listed := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events", nil)
	// events 保存解码后的审计事件。
	events := decodeRepriceEvents(t, listed, http.StatusOK)
	if len(events) != 1 || events[0].Status != "uncertain" || !events[0].PlatformContacted ||
		events[0].BeforePrice != "150.00" || events[0].AfterPrice != "150.00" {
		t.Fatalf("端口违约必须如实记为联系过平台的不确定结果: %+v", events)
	}
	assertNoCredentialLeak(t, violated.Body.String())
}

// repriceFallbackPort 只替换改价调用，其余转卖用例全部委托给真实端口。
//
// 应用层的每一条「平台未确认生效」路径要么带错误、要么生效价等于正目标价，
// 因此传输层那条「既没报错也没确认生效价」的兜底分支无法通过真实应用层触达；
// 这里用端口替身直接构造该输入，验证传输层自己的防御性收口不会谎报改价成功。
type repriceFallbackPort struct {
	// ResalePort 提供除改价调用之外的全部转卖用例。
	ResalePort
	// result 是改价调用返回的结果；零值表示既没报错也没确认生效价。
	result resaleapp.DraftRepriceResult
}

// RepriceDraft 返回预设结果且不报错误，用于触达传输层「既无错误又无生效价」的兜底分支。
// ctx、userID、draftID 与 newPriceCents 由 handler 原样传入，本替身不做任何判定，也不发起任何平台请求。
// 返回值是预设结果与 nil 错误。
func (p repriceFallbackPort) RepriceDraft(_ context.Context, _, _, _ int64) (resaleapp.DraftRepriceResult, error) {
	return p.result, nil
}

// AddCandidateWithImages 显式拒绝附图录入：本替身只替换改价调用，候选录入必须由真实端口承担。
//
// 项目治理要求 nil 嵌入的替身必须显式补实现：值接收者也不会靠方法提升获得该方法，
// 一旦被调用就说明被测路径越界，必须立刻失败而不是静默通过。
func (p repriceFallbackPort) AddCandidateWithImages(_ context.Context, _ int64, _ string, _ []int64) (resaleapp.CandidateWithDuplicates, error) {
	panic("repriceFallbackPort 不得被调用附图候选录入")
}

// TestResaleRepriceFallbackWhenNoAppliedPrice 验证改价既没报错也没确认生效价时兜底返回 502。
//
// 兜底按失败处理而不是成功：把「没确认生效」翻成成功会让使用者以为价格已经降下来，
// 从而对同一件商品再点一次并发出第二次真实降价。
func TestResaleRepriceFallbackWhenNoAppliedPrice(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// real 是当前 Server 的真实转卖端口；除改价调用外全部委托给它。
	real := fixture.srv.applications.resale
	fixture.srv.applications.resale = repriceFallbackPort{ResalePort: real}
	// fallback 保存既无错误也无生效价时的改价响应。
	fallback := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"150.00","confirm":true}`))
	if fallback.Code != http.StatusBadGateway || !strings.Contains(fallback.Body.String(), resaleRepriceFailureMessage) {
		t.Fatalf("未确认生效价必须兜底返回 502: status=%d body=%s", fallback.Code, fallback.Body.String())
	}
	if fixture.stub.editPriceCalls != 0 {
		t.Fatalf("兜底分支不得发起平台改价请求: calls=%d", fixture.stub.editPriceCalls)
	}
	assertNoCredentialLeak(t, fallback.Body.String())
}

// TestResaleRepriceRejectsMissingPurchase 验证草稿对应的采购单不可读时返回 404 且平台零请求。
//
// 草稿本身存在且处于已上架状态，但它指向的采购单不再属于当前用户时，
// 既无法确认这件在售商品的成本事实，也无法确认它仍对应一件可改价的商品，因此必须在联系平台之前拒绝。
// 该拒绝必须与「草稿不存在」严格区分：两者都落 404，但文案不同，
// 报成「草稿不存在」会让使用者去重建草稿，而实际该修的是采购台账归属。
func TestResaleRepriceRejectsMissingPurchase(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// ctx 是夹具写入与直连 SQL 改写使用的无取消上下文。
	ctx := context.Background()
	// created、createErr 保存第二个用户的创建结果与失败原因。
	created, createErr := fixture.store.Users.Create(ctx, "reprice-missing-purchase", "reprice-missing-purchase@example.com", "memberpw")
	if createErr != nil || !created {
		t.Fatalf("创建第二个用户失败: ok=%v err=%v", created, createErr)
	}
	// member、memberErr 保存第二个用户与读取失败原因。
	member, memberErr := fixture.store.Users.GetByUsername(ctx, "reprice-missing-purchase")
	if memberErr != nil {
		t.Fatalf("读取第二个用户失败: %v", memberErr)
	}
	// _、execErr 保存把采购单改给另一个用户的执行结果与失败原因。
	// 草稿仍属于当前用户且保持已上架状态，只有采购单的归属被改走，
	// 因此应用层在「读取草稿对应采购单」这一步就拒绝，压根到不了底价反查与平台阶段。
	if _, execErr := fixture.store.DB.ExecContext(ctx,
		`UPDATE resale_purchases SET user_id=? WHERE id=?`, member.ID, fixture.purchaseID); execErr != nil {
		t.Fatalf("改写采购单归属失败: %v", execErr)
	}
	// missing 保存采购单不可读时的改价响应。
	missing := resaleRequest(t, fixture.handler, fixture.session, http.MethodPost, fixture.draftPath+"/reprice",
		[]byte(`{"price":"150.00","confirm":true}`))
	if missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), "采购单不存在") {
		t.Fatalf("采购单不可读必须返回 404 且文案为采购单不存在: status=%d body=%s", missing.Code, missing.Body.String())
	}
	if strings.Contains(missing.Body.String(), "上架草稿不存在") {
		t.Fatalf("不得把采购单不可读误报成草稿不存在: body=%s", missing.Body.String())
	}
	if fixture.stub.editPriceCalls != 0 {
		t.Fatalf("采购单不可读时不得发起平台改价请求: calls=%d", fixture.stub.editPriceCalls)
	}
	// listed 保存审计列表响应。
	listed := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events", nil)
	// events 保存解码后的审计事件。
	events := decodeRepriceEvents(t, listed, http.StatusOK)
	if len(events) != 1 || events[0].Status != "skipped" || events[0].PlatformContacted {
		t.Fatalf("采购单不可读必须记为零平台请求的 skipped: %+v", events)
	}
	assertNoCredentialLeak(t, missing.Body.String())
}

// TestResaleRepriceEventsReadFailureIsInternalError 验证审计列表在数据库不可用时返回 500。
//
// 审计列表只读本地数据，不存在「上游平台不可用」这一档，因此本地故障必须落到 500 而不是 502：
// 502 会让前端提示「稍后重试」，而数据库不可用时重试毫无意义，反而掩盖了真实故障。
// 该端点同样不得把读库失败误报成空列表：空列表会让使用者以为某次改价从未发生过。
func TestResaleRepriceEventsReadFailureIsInternalError(t *testing.T) {
	// srv、store、cleanup 保存关闭数据库前后共用的测试服务器与资源释放函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// closeErr 保存关闭测试数据库连接的结果。
	if closeErr := store.DB.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	// recorder 保存审计列表 Handler 的 HTTP 响应。
	recorder := httptest.NewRecorder()
	srv.listResaleRepriceEvents(recorder, resaleDirectRequest(http.MethodGet, "/api/v1/resale/reprice-events", nil, nil, true))
	if recorder.Code != http.StatusInternalServerError || !strings.Contains(recorder.Body.String(), "查询改价审计失败") {
		t.Fatalf("审计列表读库失败必须返回 500 且文案固定: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

// repriceGateLeakMarker 是注入平台诊断文本的平台字段原值标记。
// 它只出现在平台错误链与 ItemEditGateError.Reason 里，绝不允许出现在任何 HTTP 响应体或审计文本中：
// 一旦出现就意味着传输层把平台内部字段原样回显给了使用者。
const repriceGateLeakMarker = "PLATFORM_INTERNAL_STATUS_7"

// repricePlatformGateCase 描述一道平台侧本地闸门在传输层应呈现的响应事实。
type repricePlatformGateCase struct {
	// name 是当前闸门的子用例名称。
	name string
	// sentinel 是平台层该道闸门的哨兵错误；适配器按它判定应用层闸门类型。
	sentinel error
	// wantLabel 是使用者可见的固定中文闸门说明，必须来自应用层闭集而不是平台文本。
	wantLabel string
	// safeDetail 是平台层固定安全补充说明；空串表示该闸门没有补充说明。
	safeDetail string
	// wantBeforePrice 是审计里应如实记录的改价前平台实际售价，单位为元。
	wantBeforePrice string
}

// repriceGateRequest 以管理员会话发起一次改价请求并同时返回请求与响应记录器。
// t 是当前测试；fixture 是本次用例独占的夹具；body 是改价请求体。
// 返回值依次是本次 HTTP 请求与其真实响应记录器。
// 本函数刻意不做 2xx 契约校验：它只用于非 2xx 分支，状态码与契约由调用方自己断言。
func repriceGateRequest(t *testing.T, fixture *repriceFixture, body string) (*http.Request, *httptest.ResponseRecorder) {
	t.Helper()
	// request 是本次改价 HTTP 请求。
	request := httptest.NewRequest(http.MethodPost, fixture.draftPath+"/reprice", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(fixture.session)
	// recorder 捕获本次改价响应。
	recorder := httptest.NewRecorder()
	fixture.handler.ServeHTTP(recorder, request)
	return request, recorder
}

// TestResaleRepricePlatformLocalGateIsConflict 验证平台侧四道快照闸门拦下改价时返回 409 与具体拦截原因。
//
// 这四道闸门意味着平台快照已读到、写请求确认未发出、价格未变，属于「商品条件不成立」而不是「上游结果不可用」。
// 落 502 会让使用者以为重试就能成功，因此必须落 409 并透出具体是哪一道闸门。
// 响应体只允许出现应用层闭集说明与平台层固定安全文本：平台字段原值（含诊断文本）绝不允许回显。
// 审计必须如实记录改价前平台实际售价，且生效价保持 0.00 —— 写请求未发出，价格确实没有生效。
func TestResaleRepricePlatformLocalGateIsConflict(t *testing.T) {
	// cases 覆盖四道快照闸门；每道都必须独立重建夹具，避免撞上 120 秒频率间隔。
	cases := []repricePlatformGateCase{
		{
			name: "虚拟类目", sentinel: mtop.ErrItemEditVirtualCategory, wantLabel: "无法确认为实物类目",
			safeDetail: "类目名命中虚拟或服务类关键词", wantBeforePrice: "198.00",
		},
		{
			name: "多规格", sentinel: mtop.ErrItemEditMultiSKU, wantLabel: "多规格商品不支持在售改价",
			safeDetail: "", wantBeforePrice: "198.00",
		},
		{
			name: "非在售", sentinel: mtop.ErrItemEditNotOnSale, wantLabel: "商品当前不是在售状态",
			safeDetail: "", wantBeforePrice: "198.00",
		},
		{
			name: "只降不涨", sentinel: mtop.ErrItemEditNotDecrease, wantLabel: "平台当前售价不高于改价目标，本批只做降价",
			safeDetail: "", wantBeforePrice: "198.00",
		},
	}
	// testCase 是当前闸门形态。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本次子用例独占的已上架改价夹具。
			fixture := newRepriceFixture(t)
			// platformErr 是平台层闸门拒绝错误：哨兵 + 类型化闸门事实 + 零写请求标记。
			// 诊断文本与 Reason 刻意带平台字段原值标记，用来证明传输层只渲染闭集文案而不回显错误链。
			platformErr := errors.Join(
				fmt.Errorf("%w: 平台诊断 itemStatus=%q", testCase.sentinel, repriceGateLeakMarker),
				&mtop.ItemEditGateError{
					BeforePriceCents: 19800,
					Reason:           "itemStatus=\"" + repriceGateLeakMarker + "\"",
					SafeDetail:       testCase.safeDetail,
				},
				mtop.ErrItemEditNotSent,
			)
			fixture.stub.editPrice = func(context.Context, string, string, int64) (*mtop.ItemEditPriceResult, error) {
				return nil, platformErr
			}
			// request、blocked 分别是本次改价请求与其真实响应。
			request, blocked := repriceGateRequest(t, fixture, `{"price":"150.00","confirm":true}`)
			// body 是本次 409 响应体文本。
			body := blocked.Body.String()
			if blocked.Code != http.StatusConflict {
				t.Fatalf("平台侧本地闸门必须返回 409: status=%d body=%s", blocked.Code, body)
			}
			if !strings.Contains(body, "平台侧本地闸门拦下改价（平台零写请求，价格未变）") || !strings.Contains(body, testCase.wantLabel) {
				t.Fatalf("必须透出具体拦截原因与闭集闸门说明: body=%s", body)
			}
			if strings.Contains(body, repriceGateLeakMarker) {
				t.Fatalf("不得回显平台字段原值: body=%s", body)
			}
			if strings.Contains(body, resaleRepriceFailureMessage) {
				t.Fatalf("本地闸门不得退化成通用失败文案: body=%s", body)
			}
			assertNoCredentialLeak(t, body)
			assertOpenAPIResponse(t, request, blocked)
			if fixture.stub.editPriceCalls != 1 {
				t.Fatalf("闸门拒绝发生在平台阶段，必须恰好对应一次平台改价调用: calls=%d", fixture.stub.editPriceCalls)
			}
			// listed 保存审计列表响应。
			listed := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events", nil)
			// events 保存解码后的审计事件。
			events := decodeRepriceEvents(t, listed, http.StatusOK)
			if len(events) != 1 {
				t.Fatalf("闸门拒绝必须恰好留下一条审计: %+v", events)
			}
			// event 是本次闸门拒绝对应的唯一审计事件。
			event := events[0]
			if event.Status != "rejected" || !event.PlatformContacted || event.BeforePrice != testCase.wantBeforePrice ||
				event.AfterPrice != "0.00" || event.FloorPrice != "110.00" {
				t.Fatalf("闸门拒绝必须如实记录改前平台售价且生效价保持 0.00: %+v", event)
			}
			if strings.Contains(event.Reason, repriceGateLeakMarker) {
				t.Fatalf("审计原因不得含平台字段原值: reason=%s", event.Reason)
			}
			assertNoCredentialLeak(t, listed.Body.String())
		})
	}
}

// TestResaleRepriceBareNotSentStaysBadGateway 验证只有零写请求标记、不带闸门哨兵的错误仍落 502。
//
// 参数无效、签名令牌始终缺失与载荷构造失败都是零写请求，但它们不是「商品条件不成立」：
// 令牌缺失是凭证不可用，载荷构造失败是服务端缺陷。报成「本地闸门拦下」会误导使用者去改商品，
// 因此这类错误必须保持 502 与固定文案，审计里的两个价格都留 0.00。
func TestResaleRepriceBareNotSentStaysBadGateway(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// 平台返回参数无效形态的零写请求错误：它既不属于四道闸门，也不是平台明确拒绝。
	fixture.stub.editPrice = func(context.Context, string, string, int64) (*mtop.ItemEditPriceResult, error) {
		return nil, fmt.Errorf("%w: 目标售价必须是不小于 1 的整数（单位：分）", mtop.ErrItemEditNotSent)
	}
	// request、notSent 分别是本次改价请求与其真实响应。
	request, notSent := repriceGateRequest(t, fixture, `{"price":"150.00","confirm":true}`)
	if notSent.Code != http.StatusBadGateway || !strings.Contains(notSent.Body.String(), resaleRepriceFailureMessage) {
		t.Fatalf("裸零写请求错误必须保持 502 与固定文案: status=%d body=%s", notSent.Code, notSent.Body.String())
	}
	if strings.Contains(notSent.Body.String(), "平台侧本地闸门拦下改价") {
		t.Fatalf("凭证不可用与服务端缺陷不得误报成平台侧本地闸门: body=%s", notSent.Body.String())
	}
	assertNoCredentialLeak(t, notSent.Body.String())
	assertOpenAPIResponse(t, request, notSent)
	// listed 保存审计列表响应。
	listed := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events", nil)
	// events 保存解码后的审计事件。
	events := decodeRepriceEvents(t, listed, http.StatusOK)
	if len(events) != 1 || events[0].Status != "rejected" || !events[0].PlatformContacted ||
		events[0].BeforePrice != "0.00" || events[0].AfterPrice != "0.00" {
		t.Fatalf("无平台快照时两个价格都必须留 0.00: %+v", events)
	}
}

// TestResaleRepriceUntypedGateErrorIsConflictWithoutPrice 验证平台闸门错误只带哨兵、不带类型化闸门事实时
// 仍然落 409 并透出闸门说明，但审计里的改前平台售价保持 0.00。
//
// 历史调用方与既有回归用例注入的正是这种形态；适配器提取不到平台快照售价时必须留 0 表示未取得，
// 而不是把它当成零元或因此改变错误分类。
func TestResaleRepriceUntypedGateErrorIsConflictWithoutPrice(t *testing.T) {
	// fixture 是本次用例独占的已上架改价夹具。
	fixture := newRepriceFixture(t)
	// 平台只返回哨兵与零写请求标记，刻意不带类型化闸门事实。
	fixture.stub.editPrice = func(context.Context, string, string, int64) (*mtop.ItemEditPriceResult, error) {
		return nil, errors.Join(
			fmt.Errorf("%w: 平台诊断 itemStatus=%q", mtop.ErrItemEditNotOnSale, repriceGateLeakMarker),
			mtop.ErrItemEditNotSent,
		)
	}
	// request、blocked 分别是本次改价请求与其真实响应。
	request, blocked := repriceGateRequest(t, fixture, `{"price":"150.00","confirm":true}`)
	// body 是本次 409 响应体文本。
	body := blocked.Body.String()
	if blocked.Code != http.StatusConflict || !strings.Contains(body, "商品当前不是在售状态") {
		t.Fatalf("非类型化闸门错误仍必须落 409 并透出闸门说明: status=%d body=%s", blocked.Code, body)
	}
	if strings.Contains(body, repriceGateLeakMarker) {
		t.Fatalf("不得回显平台字段原值: body=%s", body)
	}
	assertNoCredentialLeak(t, body)
	assertOpenAPIResponse(t, request, blocked)
	// listed 保存审计列表响应。
	listed := resaleRequest(t, fixture.handler, fixture.session, http.MethodGet, "/api/v1/resale/reprice-events", nil)
	// events 保存解码后的审计事件。
	events := decodeRepriceEvents(t, listed, http.StatusOK)
	if len(events) != 1 || events[0].Status != "rejected" || !events[0].PlatformContacted ||
		events[0].BeforePrice != "0.00" || events[0].AfterPrice != "0.00" {
		t.Fatalf("提取不到平台快照时改前价必须留 0.00 表示未取得: %+v", events)
	}
}
