package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// TestResalePipelineHandlersContract 覆盖「行情样本 → 选品池 → 采购单」闭环两个端点的真实成功响应契约。
//
// 本测试全程零真实平台请求：行情样本由注入的平台替身落库，闭环两个端点只读写本地数据。
// 测试库没有配置 AI 密钥，因此候选必然走解析降级路径：解析结果全零，
// 采购单标题回落到候选原文截断——这正是「AI 不可用时闭环仍然可用」这一设计的事实。
func TestResalePipelineHandlersContract(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是完整路由树；session 是管理员会话。
	handler := srv.Router()
	// session 保存 loginHelper 的返回结果。
	session := loginHelper(t, handler)
	// stub 是本次测试注入的行情搜索替身。
	stub := &stubResaleMarketMTop{page: resaleMarketStubPage()}
	setTestMTop(srv, stub)
	// keywordQuery 是已做百分号编码的关键词查询串。
	keywordQuery := url.QueryEscape("某品牌 X1 耳机")

	// 先执行一次手动搜索，让样本真正落库：闭环端点按主键读库，没有落库样本就无法验证。
	// searched 保存 resaleRequest 的返回结果。
	if searched := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/market/searches",
		[]byte(`{"account_id":"acc1","keyword":"某品牌 X1 耳机"}`)); searched.Code != http.StatusOK {
		t.Fatalf("search market status=%d body=%s", searched.Code, searched.Body.String())
	}
	// listed 保存按关键词读回的样本列表。
	listed := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/market/samples?keyword="+keywordQuery, nil)
	// samples 保存解码后的样本列表。
	var samples []resaleMarketSampleResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(listed.Body.Bytes(), &samples); err != nil || listed.Code != http.StatusOK || len(samples) == 0 {
		t.Fatalf("list samples status=%d body=%s err=%v", listed.Code, listed.Body.String(), err)
	}
	// sampleID 是使用者点选的那一条样本主键；搜索响应里的样本还没有主键，必须从列表取。
	sampleID := samples[0].ID
	if sampleID == 0 {
		t.Fatalf("落库样本必须带主键: %+v", samples[0])
	}

	// 样本 → 候选：201 + 候选响应，原文必须包含样本标题，且闭环不得再发起任何平台请求。
	// callsBeforePromote 记录闭环调用之前的平台请求次数。
	callsBeforePromote := stub.calls
	// promoted 保存 resaleRequest 的返回结果。
	promoted := resaleRequest(t, handler, session, http.MethodPost,
		"/api/v1/resale/market/samples/"+itoa(sampleID)+"/candidates", nil)
	// candidate 保存新建候选响应。
	var candidate resaleCandidateResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(promoted.Body.Bytes(), &candidate); err != nil || promoted.Code != http.StatusCreated || candidate.ID == 0 {
		t.Fatalf("promote sample status=%d body=%s err=%v", promoted.Code, promoted.Body.String(), err)
	}
	if !strings.Contains(candidate.RawText, "标题："+samples[0].Title) {
		t.Fatalf("候选原文必须包含样本标题: %q", candidate.RawText)
	}
	// 未配置 AI 密钥时解析降级：候选仍然入库，结构化字段留待人工补齐。
	if len(candidate.Parsed.Notes) != 1 || !strings.HasPrefix(candidate.Parsed.Notes[0], "AI 解析失败：") {
		t.Fatalf("未配置 AI 密钥时必须降级保留原文并给出提示: %+v", candidate.Parsed)
	}
	if stub.calls != callsBeforePromote {
		t.Fatalf("闭环端点不得发起任何平台请求: before=%d after=%d", callsBeforePromote, stub.calls)
	}

	// 候选 → 采购：空请求体必须被当成「无覆盖」而不是格式错误，201 + 采购单响应。
	// purchased 保存 resaleRequest 的返回结果。
	purchased := resaleRequest(t, handler, session, http.MethodPost,
		"/api/v1/resale/candidates/"+itoa(candidate.ID)+"/purchases", nil)
	// purchase 保存新建采购单响应。
	var purchase resalePurchaseResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(purchased.Body.Bytes(), &purchase); err != nil || purchased.Code != http.StatusCreated || purchase.ID == 0 {
		t.Fatalf("create purchase from candidate status=%d body=%s err=%v", purchased.Code, purchased.Body.String(), err)
	}
	// 来源候选主键必须落库并回显；解析降级时标题回落到候选原文截断，不能为空。
	if purchase.CandidateID != candidate.ID {
		t.Fatalf("采购单必须记录来源候选: candidate_id=%d want=%d", purchase.CandidateID, candidate.ID)
	}
	if purchase.Title == "" || !strings.Contains(candidate.RawText, purchase.Title) {
		t.Fatalf("解析降级时标题必须回落到候选原文: title=%q raw=%q", purchase.Title, candidate.RawText)
	}
	// 新建的采购单不可能已经上架或已售出，状态必须是待验货。
	if purchase.Status != "pending_inspect" || purchase.ListedCookieID != "" || purchase.ListedItemID != "" || purchase.ListedAt != 0 {
		t.Fatalf("闭环建单不得伪造未发生的事实: %+v", purchase)
	}

	// 带覆盖值的请求体：显式改价必须生效，且不得覆盖状态与上架事实。
	// overridden 保存 resaleRequest 的返回结果。
	overridden := resaleRequest(t, handler, session, http.MethodPost,
		"/api/v1/resale/candidates/"+itoa(candidate.ID)+"/purchases",
		[]byte(`{"title":"谈后标题","buy_price":"88.00","status":"sold","listed_item_id":"item-9"}`))
	// overriddenPurchase 保存覆盖后的采购单响应。
	var overriddenPurchase resalePurchaseResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(overridden.Body.Bytes(), &overriddenPurchase); err != nil || overridden.Code != http.StatusCreated {
		t.Fatalf("override purchase status=%d body=%s err=%v", overridden.Code, overridden.Body.String(), err)
	}
	if overriddenPurchase.Title != "谈后标题" || overriddenPurchase.BuyPrice != "88.00" {
		t.Fatalf("可编辑字段覆盖必须生效: %+v", overriddenPurchase)
	}
	if overriddenPurchase.Status != "pending_inspect" || overriddenPurchase.ListedItemID != "" {
		t.Fatalf("状态与上架事实是服务端事实，不得被请求覆盖: %+v", overriddenPurchase)
	}

	// 采购单列表必须能看到闭环建出的记录，且来源候选主键随列表返回。
	// purchases 保存 resaleRequest 的返回结果。
	if purchases := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/purchases", nil); purchases.Code != http.StatusOK ||
		!strings.Contains(purchases.Body.String(), `"candidate_id":`+itoa(candidate.ID)) {
		t.Fatalf("list purchases status=%d body=%s", purchases.Code, purchases.Body.String())
	}
	if stub.calls != callsBeforePromote {
		t.Fatalf("闭环端点不得发起任何平台请求: before=%d after=%d", callsBeforePromote, stub.calls)
	}
}

// TestResalePipelineHandlersRejectInvalidInput 覆盖闭环两个端点的 400 与 404 失败分支。
func TestResalePipelineHandlersRejectInvalidInput(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是完整路由树；session 是管理员会话。
	handler := srv.Router()
	// session 保存 loginHelper 的返回结果。
	session := loginHelper(t, handler)
	// stub 是本次测试注入的行情搜索替身。
	stub := &stubResaleMarketMTop{page: resaleMarketStubPage()}
	setTestMTop(srv, stub)
	// callsBefore 记录失败用例之前的平台请求次数，失败分支一个平台请求都不许发。
	callsBefore := stub.calls

	// created 保存一条真实候选，供电后面的 400 分支使用。
	created := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/candidates",
		[]byte(`{"raw_text":"卖家标题：某品牌 X1 耳机 199 包邮"}`))
	// candidate 保存新建候选响应。
	var candidate resaleCandidateResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(created.Body.Bytes(), &candidate); err != nil || created.Code != http.StatusCreated {
		t.Fatalf("create candidate status=%d body=%s err=%v", created.Code, created.Body.String(), err)
	}

	// cases 是「方法、路径、请求体、期望状态码、期望文案片段」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// method 是 HTTP 方法。
		method string
		// path 是请求路径。
		path string
		// body 是请求体；nil 表示不发请求体。
		body []byte
		// wantStatus 是期望状态码。
		wantStatus int
		// wantBody 是期望响应体里出现的文案片段；空串表示不断言文案。
		wantBody string
	}{
		{name: "样本主键非法", method: http.MethodPost, path: "/api/v1/resale/market/samples/abc/candidates", wantStatus: http.StatusBadRequest, wantBody: "行情样本标识无效"},
		{name: "样本主键为零", method: http.MethodPost, path: "/api/v1/resale/market/samples/0/candidates", wantStatus: http.StatusBadRequest, wantBody: "行情样本标识无效"},
		{name: "样本不存在", method: http.MethodPost, path: "/api/v1/resale/market/samples/404/candidates", wantStatus: http.StatusNotFound, wantBody: "行情样本不存在"},
		{name: "候选主键非法", method: http.MethodPost, path: "/api/v1/resale/candidates/abc/purchases", wantStatus: http.StatusBadRequest, wantBody: "候选标识无效"},
		{name: "候选不存在", method: http.MethodPost, path: "/api/v1/resale/candidates/404/purchases", wantStatus: http.StatusNotFound, wantBody: "候选商品不存在"},
		{name: "候选转采购请求体损坏", method: http.MethodPost, path: "/api/v1/resale/candidates/" + itoa(candidate.ID) + "/purchases", body: []byte(`{bad`), wantStatus: http.StatusBadRequest, wantBody: "请求格式错误"},
		{name: "候选转采购金额格式错误", method: http.MethodPost, path: "/api/v1/resale/candidates/" + itoa(candidate.ID) + "/purchases", body: []byte(`{"buy_price":"abc"}`), wantStatus: http.StatusBadRequest, wantBody: "金额格式错误"},
	}
	// testCase 是当前遍历的失败分支。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// recorder 保存 resaleRequest 的返回结果。
			recorder := resaleRequest(t, handler, session, testCase.method, testCase.path, testCase.body)
			if recorder.Code != testCase.wantStatus {
				t.Fatalf("%s %s 状态码不符: status=%d want=%d body=%s",
					testCase.method, testCase.path, recorder.Code, testCase.wantStatus, recorder.Body.String())
			}
			if testCase.wantBody != "" && !strings.Contains(recorder.Body.String(), testCase.wantBody) {
				t.Fatalf("%s %s 文案不符: body=%s want=%q", testCase.method, testCase.path, recorder.Body.String(), testCase.wantBody)
			}
		})
	}
	if stub.calls != callsBefore {
		t.Fatalf("失败分支不得发起任何平台请求: before=%d after=%d", callsBefore, stub.calls)
	}
}

// TestResalePipelineEndpointsRequireAuth 确认闭环端点未登录时返回 401 且不泄露任何样本或候选。
// 样本原文可能包含卖家公开标识与详情链接，未认证请求一个字节都不许拿到。
func TestResalePipelineEndpointsRequireAuth(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是完整路由树；本用例故意不携带会话。
	handler := srv.Router()
	// cases 是需要鉴权的闭环端点；method 与 path 一起构成待验证的请求。
	cases := []struct {
		// method 是该端点的 HTTP 方法。
		method string
		// path 是该端点的路径。
		path string
	}{
		{http.MethodPost, "/api/v1/resale/market/samples/1/candidates"},
		{http.MethodPost, "/api/v1/resale/candidates/1/purchases"},
	}
	// current 是当前待验证的端点。
	for _, current := range cases {
		// request 是本次未登录请求。
		request := httptest.NewRequest(current.method, current.path, nil)
		// recorder 捕获响应。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s 未登录必须返回 401: status=%d body=%s", current.method, current.path, recorder.Code, recorder.Body.String())
		}
	}
}
