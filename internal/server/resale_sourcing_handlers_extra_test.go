package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sourcingapp "xianyu-go/internal/application/sourcing"
)

// TestResaleSourcingOfferResponseNormalizesNilSlices 验证 nil 切片序列化为空数组而非 null。
func TestResaleSourcingOfferResponseNormalizesNilSlices(t *testing.T) {
	// resp 保存空切片字段的货源响应 DTO。
	resp := toResaleSourcingOfferResponse(sourcingapp.Offer{ID: 1})
	if resp.SKUs == nil || resp.ImageIDs == nil || resp.RiskFlags == nil {
		t.Fatalf("nil 切片必须归一化为非 nil 空切片: %+v", resp)
	}
	// encoded、marshalErr 保存序列化后的 JSON 文本与错误。
	encoded, marshalErr := json.Marshal(resp)
	if marshalErr != nil {
		t.Fatalf("JSON 序列化失败: %v", marshalErr)
	}
	// text 为 JSON 字符串，便于核对数组字段格式。
	text := string(encoded)
	// field 是当前检查的 JSON 数组字段片段。
	for _, field := range []string{`"skus":[]`, `"image_ids":[]`, `"risk_flags":[]`} {
		if !strings.Contains(text, field) {
			t.Fatalf("序列化结果缺少 %s: %s", field, text)
		}
	}
}

// TestResaleSourcingHandlersRejectInvalidQueryLimits 验证各列表与同步接口拒绝非法 limit 且不调用端口。
func TestResaleSourcingHandlersRejectInvalidQueryLimits(t *testing.T) {
	// sourcingStub 记录货源端口是否被误调用。
	sourcingStub := &resaleSourcingPortStub{}
	// dropshipStub 记录直发端口是否被误调用。
	dropshipStub := &resaleDropshipPortStub{}
	// server 装配两个测试端口。
	server := newResaleSourcingHandlerServer(sourcingStub, dropshipStub)
	// cases 保存四个带 limit 参数的 handler 入口。
	cases := []struct {
		// name 是子测试名称。
		name string
		// target 是带非法 limit 的请求地址。
		target string
		// method 是请求方法。
		method string
		// invoke 是直接调用对应 handler 的函数。
		invoke func(http.ResponseWriter, *http.Request)
	}{
		{
			name: "offers", target: "/api/v1/resale/sourcing/offers?limit=abc", method: http.MethodGet,
			invoke: func(w http.ResponseWriter, r *http.Request) { server.listResaleSourcingOffers(w, r) },
		},
		{
			name: "listings", target: "/api/v1/resale/dropship/listings?limit=0", method: http.MethodGet,
			invoke: func(w http.ResponseWriter, r *http.Request) { server.listResaleDropshipListings(w, r) },
		},
		{
			name: "tasks", target: "/api/v1/resale/dropship/tasks?limit=-3", method: http.MethodGet,
			invoke: func(w http.ResponseWriter, r *http.Request) { server.listResaleDropshipTasks(w, r) },
		},
		{
			name: "sync", target: "/api/v1/resale/dropship/sync?limit=xyz", method: http.MethodPost,
			invoke: func(w http.ResponseWriter, r *http.Request) { server.syncResaleDropshipTasks(w, r) },
		},
	}
	// tc 是当前遍历的子测试用例。
	for _, tc := range cases {
		// runCase 封装单个子测试闭包并在调用前复制循环变量。
		runCase := func(t *testing.T) {
			// rec 保存 HTTP 响应记录器。
			rec := httptest.NewRecorder()
			// req 保存带认证会话的请求。
			req := newResaleSourcingTestRequest(tc.method, tc.target, "", nil, true)
			tc.invoke(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("非法 limit 应返回 400，实际 %d: %s", rec.Code, rec.Body.String())
			}
			if sourcingStub.calls != 0 || dropshipStub.calls != 0 {
				t.Fatalf("非法参数不得触达应用端口: sourcing=%d dropship=%d", sourcingStub.calls, dropshipStub.calls)
			}
		}
		t.Run(tc.name, runCase)
	}
}

// TestResaleSourcingListingsRejectInvalidOfferIDFilter 验证直发映射列表拒绝非正整数 offer_id。
func TestResaleSourcingListingsRejectInvalidOfferIDFilter(t *testing.T) {
	// sourcingStub 记录货源端口调用次数。
	sourcingStub := &resaleSourcingPortStub{}
	// server 只挂载货源端口。
	server := newResaleSourcingHandlerServer(sourcingStub, nil)
	// rawValues 保存多组非法 offer_id 文本。
	rawValues := []string{"abc", "0", "-7"}
	// raw 是当前遍历的 offer_id 查询值。
	for _, raw := range rawValues {
		// rec 保存当前请求的响应记录器。
		rec := httptest.NewRecorder()
		// req 保存带非法 offer_id 的请求。
		req := newResaleSourcingTestRequest(http.MethodGet, "/api/v1/resale/dropship/listings?offer_id="+raw, "", nil, true)
		server.listResaleDropshipListings(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("offer_id=%s 应返回 400，实际 %d", raw, rec.Code)
		}
	}
	if sourcingStub.calls != 0 {
		t.Fatalf("非法 offer_id 不应调用端口，实际调用 %d 次", sourcingStub.calls)
	}
}

// TestResaleSourcingPatchOfferOptionalFieldsAndErrors 覆盖局部更新可选字段分支、坏 JSON 与端口错误映射。
func TestResaleSourcingPatchOfferOptionalFieldsAndErrors(t *testing.T) {
	// offerParams 保存路径参数 offer_id=11。
	offerParams := map[string]string{"offer_id": "11"}
	// okStub 返回有效货源夹具。
	okStub := &resaleSourcingPortStub{offer: resaleSourcingOfferFixture()}
	// okServer 装配正常货源端口。
	okServer := newResaleSourcingHandlerServer(okStub, nil)

	// badJSONRec 保存非法 JSON 请求的响应。
	badJSONRec := httptest.NewRecorder()
	okServer.patchResaleSourcingOffer(badJSONRec,
		newResaleSourcingTestRequest(http.MethodPatch, "/api/v1/resale/sourcing/offers/11", `{"title":`, offerParams, true))
	if badJSONRec.Code != http.StatusBadRequest || okStub.calls != 0 {
		t.Fatalf("非法 JSON 应返回 400 且不调用端口: code=%d calls=%d", badJSONRec.Code, okStub.calls)
	}

	// bodies 覆盖仅 SKUs、仅 ImageIDs、两者同时提供及 null 四种可选字段形态。
	bodies := []string{
		`{"skus":["大号"]}`,
		`{"image_ids":["img-2"]}`,
		`{"skus":["中号"],"image_ids":["img-3"]}`,
		`{"skus":null,"image_ids":null}`,
	}
	// body 是当前遍历的请求体文本。
	for _, body := range bodies {
		// rec 保存当前局部更新响应。
		rec := httptest.NewRecorder()
		okServer.patchResaleSourcingOffer(rec,
			newResaleSourcingTestRequest(http.MethodPatch, "/api/v1/resale/sourcing/offers/11", body, offerParams, true))
		if rec.Code != http.StatusOK {
			t.Fatalf("合法局部更新 body=%s 应返回 200，实际 %d: %s", body, rec.Code, rec.Body.String())
		}
	}

	// boom 是非业务哨兵错误，预期映射为 HTTP 500。
	boom := errors.New("模拟底层不可用")
	// errStub 注入通用端口错误。
	errStub := &resaleSourcingPortStub{err: boom}
	// errServer 装配返回错误的端口。
	errServer := newResaleSourcingHandlerServer(errStub, nil)
	// errRec 保存端口故障时的更新响应。
	errRec := httptest.NewRecorder()
	errServer.patchResaleSourcingOffer(errRec,
		newResaleSourcingTestRequest(http.MethodPatch, "/api/v1/resale/sourcing/offers/11", `{"notes":"改备注"}`, offerParams, true))
	if errRec.Code != http.StatusInternalServerError {
		t.Fatalf("端口通用错误应返回 500，实际 %d", errRec.Code)
	}
}

// TestResaleSourcingHandlersMapSentinelAndInternalErrors 覆盖所有写读接口的哨兵错误与内部错误信封。
func TestResaleSourcingHandlersMapSentinelAndInternalErrors(t *testing.T) {
	// offerParams 与 taskParams 分别保存货源和任务路径参数。
	offerParams := map[string]string{"offer_id": "11"}
	// taskParams 是直发任务路径参数映射。
	taskParams := map[string]string{"task_id": "31"}
	// createBody 是合法创建请求体。
	createBody := `{"platform":"1688","source_item_id":"offer-x","title":"测试品","source_url":"https://detail.1688.com/offer/x.html","image_ids":["img-1"]}`
	// bindBody 是合法映射绑定请求体。
	bindBody := `{"cookie_id":"acc-x","item_id":"item-x","sku_label":"默认","sale_price_cents":1000}`
	// upstreamBody 是合法上游单号登记请求体。
	upstreamBody := `{"upstream_order_id":"up-100"}`
	// reviewBody 是合法核查切换请求体。
	reviewBody := `{"status":"needs_review","reason":"缺货待确认"}`

	// cases 保存每个 handler 的端口错误调用样例。
	cases := []struct {
		// name 是子测试名称。
		name string
		// target 是请求地址。
		target string
		// method 是 HTTP 方法。
		method string
		// body 是请求体 JSON。
		body string
		// params 是 chi 路径参数。
		params map[string]string
		// useDropship 为 true 时使用直发端口替身。
		useDropship bool
		// invoke 调用具体 handler。
		invoke func(s *Server, w http.ResponseWriter, r *http.Request)
	}{
		{
			name: "list_offers", target: "/api/v1/resale/sourcing/offers", method: http.MethodGet,
			invoke: func(s *Server, w http.ResponseWriter, r *http.Request) { s.listResaleSourcingOffers(w, r) },
		},
		{
			name: "create_offer", target: "/api/v1/resale/sourcing/offers", method: http.MethodPost, body: createBody,
			invoke: func(s *Server, w http.ResponseWriter, r *http.Request) { s.createResaleSourcingOffer(w, r) },
		},
		{
			name: "patch_offer", target: "/api/v1/resale/sourcing/offers/11", method: http.MethodPatch, body: `{"notes":"n"}`, params: offerParams,
			invoke: func(s *Server, w http.ResponseWriter, r *http.Request) { s.patchResaleSourcingOffer(w, r) },
		},
		{
			name: "bind_listing", target: "/api/v1/resale/sourcing/offers/11/bind", method: http.MethodPost, body: bindBody, params: offerParams,
			invoke: func(s *Server, w http.ResponseWriter, r *http.Request) { s.bindResaleSourcingOfferListing(w, r) },
		},
		{
			name: "list_listings", target: "/api/v1/resale/dropship/listings", method: http.MethodGet,
			invoke: func(s *Server, w http.ResponseWriter, r *http.Request) { s.listResaleDropshipListings(w, r) },
		},
		{
			name: "list_tasks", target: "/api/v1/resale/dropship/tasks", method: http.MethodGet, useDropship: true,
			invoke: func(s *Server, w http.ResponseWriter, r *http.Request) { s.listResaleDropshipTasks(w, r) },
		},
		{
			name: "sync_tasks", target: "/api/v1/resale/dropship/sync", method: http.MethodPost, useDropship: true,
			invoke: func(s *Server, w http.ResponseWriter, r *http.Request) { s.syncResaleDropshipTasks(w, r) },
		},
		{
			name: "register_upstream", target: "/api/v1/resale/dropship/tasks/31/upstream", method: http.MethodPost, body: upstreamBody, params: taskParams, useDropship: true,
			invoke: func(s *Server, w http.ResponseWriter, r *http.Request) { s.registerResaleDropshipUpstreamOrder(w, r) },
		},
		{
			name: "review_task", target: "/api/v1/resale/dropship/tasks/31/review", method: http.MethodPost, body: reviewBody, params: taskParams, useDropship: true,
			invoke: func(s *Server, w http.ResponseWriter, r *http.Request) { s.reviewResaleDropshipTask(w, r) },
		},
	}

	// errCases 保存四类端口错误与期望 HTTP 状态码。
	errCases := []struct {
		// label 是错误分类名称。
		label string
		// err 是注入端口的错误值。
		err error
		// wantStatus 是期望返回的 HTTP 状态码。
		wantStatus int
	}{
		{label: "validation", err: sourcingapp.ErrValidation, wantStatus: http.StatusBadRequest},
		{label: "not_found", err: sourcingapp.ErrNotFound, wantStatus: http.StatusNotFound},
		{label: "conflict", err: sourcingapp.ErrConflict, wantStatus: http.StatusConflict},
		{label: "internal", err: errors.New("模拟未分类内部故障"), wantStatus: http.StatusInternalServerError},
	}

	// tc 是当前遍历的 handler 用例。
	for _, tc := range cases {
		// handlerCase 捕获当前 handler 配置。
		handlerCase := tc
		// runHandlerCase 对该 handler 依次验证四类端口错误映射。
		runHandlerCase := func(t *testing.T) {
			// ec 是当前遍历的错误分类。
			for _, ec := range errCases {
				// sourcingStub、dropshipStub 分别预置端口错误。
				sourcingStub := &resaleSourcingPortStub{err: ec.err}
				// dropshipStub 保存直发端口错误注入替身。
				dropshipStub := &resaleDropshipPortStub{err: ec.err}
				// server 装配带错误的端口。
				server := newResaleSourcingHandlerServer(sourcingStub, dropshipStub)
				// rec 保存响应记录器。
				rec := httptest.NewRecorder()
				// req 保存带认证会话的请求。
				req := newResaleSourcingTestRequest(handlerCase.method, handlerCase.target, handlerCase.body, handlerCase.params, true)
				handlerCase.invoke(server, rec, req)
				if rec.Code != ec.wantStatus {
					t.Fatalf("handler=%s err=%s 期望状态 %d，实际 %d: %s", handlerCase.name, ec.label, ec.wantStatus, rec.Code, rec.Body.String())
				}
			}
		}
		t.Run(handlerCase.name, runHandlerCase)
	}
}

// TestResaleDropshipWriteHandlersRejectMalformedJSON 覆盖登记上游单号与核查接口的非法 JSON 分支。
func TestResaleDropshipWriteHandlersRejectMalformedJSON(t *testing.T) {
	// dropshipStub 记录端口是否被调用。
	dropshipStub := &resaleDropshipPortStub{}
	// server 装配直发端口替身。
	server := newResaleSourcingHandlerServer(nil, dropshipStub)
	// params 是任务路径参数。
	params := map[string]string{"task_id": "31"}

	// upstreamRec 保存上游单号接口收到坏 JSON 的响应。
	upstreamRec := httptest.NewRecorder()
	server.registerResaleDropshipUpstreamOrder(upstreamRec,
		newResaleSourcingTestRequest(http.MethodPost, "/api/v1/resale/dropship/tasks/31/upstream", `{"upstream_order_id":`, params, true))
	if upstreamRec.Code != http.StatusBadRequest {
		t.Fatalf("上游单号坏 JSON 应返回 400，实际 %d", upstreamRec.Code)
	}

	// reviewRec 保存核查接口收到坏 JSON 的响应。
	reviewRec := httptest.NewRecorder()
	server.reviewResaleDropshipTask(reviewRec,
		newResaleSourcingTestRequest(http.MethodPost, "/api/v1/resale/dropship/tasks/31/review", `{"status":`, params, true))
	if reviewRec.Code != http.StatusBadRequest {
		t.Fatalf("核查接口坏 JSON 应返回 400，实际 %d", reviewRec.Code)
	}
	if dropshipStub.calls != 0 {
		t.Fatalf("坏 JSON 不应调用直发端口，实际调用 %d 次", dropshipStub.calls)
	}
}
