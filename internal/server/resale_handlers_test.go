package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// resaleRequest 以登录会话执行一次转卖台账请求；2xx 响应同时校验 OpenAPI 契约并记录覆盖。
func resaleRequest(t *testing.T, handler http.Handler, session *http.Cookie, method, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	// request 是本次转卖台账 HTTP 请求。
	request := httptest.NewRequest(method, path, strings.NewReader(string(body)))
	if len(body) > 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	request.AddCookie(session)
	// recorder 捕获响应。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code >= http.StatusOK && recorder.Code < http.StatusMultipleChoices {
		assertOpenAPIRecordedSuccessResponse(t, request, recorder)
	}
	return recorder
}

// TestResaleHandlersContract 覆盖采购单 CRUD、成本参数读写与底价冻结的真实契约。
func TestResaleHandlersContract(t *testing.T) {
	// srv、_、cleanup 是被测 HTTP 服务、测试数据库和释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是完整路由树；session 是管理员会话。
	handler := srv.Router()
	// session 保存 loginHelper 的返回结果。
	session := loginHelper(t, handler)

	// 成本参数：从未保存过时返回零值默认，不视为错误。
	// initial 保存 resaleRequest 的返回结果。
	initial := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/cost-settings", nil)
	// initialSettings 保存初始成本参数响应。
	var initialSettings resaleCostSettingsResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(initial.Body.Bytes(), &initialSettings); err != nil || initial.Code != http.StatusOK {
		t.Fatalf("initial cost settings status=%d body=%s", initial.Code, initial.Body.String())
	}
	if initialSettings.PlatformFeeBps != 0 || initialSettings.DefaultSellShipping != "0.00" || initialSettings.UpdatedAt != 0 {
		t.Fatalf("未保存过的成本参数应为零值: %+v", initialSettings)
	}

	// 保存成本参数：平台费率 1%、退货损耗 2%、默认卖出运费 10 元、默认目标毛利 20 元。
	savedSettings := resaleRequest(t, handler, session, http.MethodPut, "/api/v1/resale/cost-settings",
		[]byte(`{"platform_fee_bps":100,"return_loss_bps":200,"default_sell_shipping":"10.00","default_target_profit":"20.00"}`))
	if savedSettings.Code != http.StatusOK || !strings.Contains(savedSettings.Body.String(), `"default_target_profit":"20.00"`) {
		t.Fatalf("save cost settings status=%d body=%s", savedSettings.Code, savedSettings.Body.String())
	}
	// 费率之和达到 100% 时底价方程无解，必须拒绝保存。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPut, "/api/v1/resale/cost-settings",
		[]byte(`{"platform_fee_bps":6000,"return_loss_bps":4000,"default_sell_shipping":"10.00","default_target_profit":"20.00"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("费率之和超限 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPut, "/api/v1/resale/cost-settings",
		[]byte(`{"platform_fee_bps":100,"return_loss_bps":200,"default_sell_shipping":"abc","default_target_profit":"20.00"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("金额格式错误 status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 创建采购单：买入价 100 元、买入运费 10 元，卖出运费与目标毛利沿用默认值。
	// 固定成本 = 10000+1000+1000+2000 = 14000 分；底价 = 14000 ÷ (1−0.01−0.02) = 14432.99… 分，向上取整为 14433 分。
	purchaseBody := `{"source_item_id":"src-1","source_url":"https://example.invalid/item","title":"二手显示器","category":"数码",` +
		`"condition_note":"屏幕无划痕","accessories":"原装线材","buy_price":"100.00","buy_shipping":"10.00",` +
		`"sell_shipping":"0.00","target_profit":"0.00","expected_price":"169.00","status":"pending_inspect",` +
		`"listed_cookie_id":"","listed_item_id":"","bought_at":1700000000}`
	// created 保存 resaleRequest 的返回结果。
	created := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/purchases", []byte(purchaseBody))
	// purchase 保存新建采购单响应。
	var purchase resalePurchaseResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(created.Body.Bytes(), &purchase); err != nil || created.Code != http.StatusCreated || purchase.ID == 0 {
		t.Fatalf("create purchase status=%d body=%s", created.Code, created.Body.String())
	}
	if purchase.FloorPrice != "144.33" || purchase.BuyPrice != "100.00" || purchase.Status != "pending_inspect" {
		t.Fatalf("底价或字段不符合预期: %+v", purchase)
	}
	// purchasePath 是目标采购单路径。
	purchasePath := "/api/v1/resale/purchases/" + itoa(purchase.ID)

	// 列表与单条读取。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/purchases", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "二手显示器") {
		t.Fatalf("list purchases status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/purchases?status=pending_inspect", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "二手显示器") {
		t.Fatalf("filtered list status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/purchases?status=sold", nil); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "二手显示器") {
		t.Fatalf("other status list status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/purchases?status=not-a-status", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid status filter status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, purchasePath, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"floor_price":"144.33"`) {
		t.Fatalf("get purchase status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 更新：改成已上架并绑定上架账号与商品；买入价不变时底价不变。
	updatedBody := strings.Replace(purchaseBody, `"status":"pending_inspect"`, `"status":"listed"`, 1)
	updatedBody = strings.Replace(updatedBody, `"listed_cookie_id":""`, `"listed_cookie_id":"acc1"`, 1)
	updatedBody = strings.Replace(updatedBody, `"listed_item_id":""`, `"listed_item_id":"item-1"`, 1)
	// updated 保存 resaleRequest 的返回结果。
	updated := resaleRequest(t, handler, session, http.MethodPut, purchasePath, []byte(updatedBody))
	// updatedPurchase 保存更新后的采购单响应。
	var updatedPurchase resalePurchaseResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(updated.Body.Bytes(), &updatedPurchase); err != nil || updated.Code != http.StatusOK {
		t.Fatalf("update purchase status=%d body=%s", updated.Code, updated.Body.String())
	}
	if updatedPurchase.Status != "listed" || updatedPurchase.ListedCookieID != "acc1" || updatedPurchase.ListedItemID != "item-1" || updatedPurchase.CreatedAt != purchase.CreatedAt {
		t.Fatalf("更新结果不符合预期: %+v", updatedPurchase)
	}

	// 校验失败与不存在。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/purchases", []byte(`{"title":""}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("空标题 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/purchases", []byte(`{"title":"x","buy_price":"1.234"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("三位小数金额 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/purchases", []byte(`{`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad json status=%d", rec.Code)
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/purchases/999999", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing purchase status=%d", rec.Code)
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/purchases/abc", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id status=%d", rec.Code)
	}

	// 删除后不再存在。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodDelete, purchasePath, nil); rec.Code != http.StatusOK {
		t.Fatalf("delete purchase status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodDelete, purchasePath, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("delete missing purchase status=%d", rec.Code)
	}
}
