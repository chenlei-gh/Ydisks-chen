package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"xianyu-go/internal/auth"
	"xianyu-go/internal/db"
)

// resaleDirectRequest 构造供单个转卖 Handler 直接调用的请求，并按需补上认证会话与路径变量。
// 直接调用 Handler 时既没有认证中间件也没有路由匹配，这两样必须显式补齐；
// 走完整 Router 的用例已经覆盖了成功与契约路径，这里只用来触达各 Handler 内部的失败分支。
func resaleDirectRequest(method, target string, body io.Reader, params map[string]string, withSession bool) *http.Request {
	// request 是尚未注入会话与路径变量的本地 HTTP 请求。
	request := httptest.NewRequest(method, target, body)
	// requestContext 是逐层补齐会话与路径变量后的请求上下文。
	requestContext := request.Context()
	if withSession {
		requestContext = auth.WithSession(requestContext, &db.Session{UserID: 1, Username: "admin", IsAdmin: true})
	}
	if len(params) > 0 {
		// routeContext 保存路由匹配阶段本应写入的路径变量。
		routeContext := chi.NewRouteContext()
		// name、value 分别是当前路径变量的名称与取值。
		for name, value := range params {
			routeContext.URLParams.Add(name, value)
		}
		requestContext = context.WithValue(requestContext, chi.RouteCtxKey, routeContext)
	}
	return request.WithContext(requestContext)
}

// TestResaleHandlersRejectAnonymousRequests 验证转卖工作台全部 Handler 在缺少会话时返回 401 且不触碰应用层。
//
// 直接调用 Handler 时认证中间件不在链上，因此这条防线必须由每个 Handler 自己把住：
// 选品池原文可能包含卖家聊天记录等人工粘贴内容，行情样本来自真实账号的平台数据，
// 验货记录含实物序列号、上架草稿含售价与发货地，未认证请求一个字节都不许拿到，
// 更不允许触发任何一次平台请求（含草稿发布）。
func TestResaleHandlersRejectAnonymousRequests(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// cases 保存必须拒绝匿名请求的全部转卖 Handler。
	cases := []struct {
		// name 是当前 Handler 的名称。
		name string
		// hand 是待直接调用的 Handler。
		hand http.HandlerFunc
		// method 是构造请求使用的 HTTP 方法。
		method string
		// target 是构造请求使用的路径。
		target string
	}{
		{name: "create candidate", hand: srv.createResaleCandidate, method: http.MethodPost, target: "/api/v1/resale/candidates"},
		{name: "list candidates", hand: srv.listResaleCandidates, method: http.MethodGet, target: "/api/v1/resale/candidates"},
		{name: "get candidate", hand: srv.getResaleCandidate, method: http.MethodGet, target: "/api/v1/resale/candidates/1"},
		{name: "update decision", hand: srv.updateResaleCandidateDecision, method: http.MethodPut, target: "/api/v1/resale/candidates/1/decision"},
		{name: "delete candidate", hand: srv.deleteResaleCandidate, method: http.MethodDelete, target: "/api/v1/resale/candidates/1"},
		{name: "screen candidate", hand: srv.screenResaleCandidate, method: http.MethodPost, target: "/api/v1/resale/candidates/1/screen"},
		{name: "search market", hand: srv.searchResaleMarket, method: http.MethodPost, target: "/api/v1/resale/market/searches"},
		{name: "list samples", hand: srv.listResaleMarketSamples, method: http.MethodGet, target: "/api/v1/resale/market/samples?keyword=耳机"},
		{name: "list categories", hand: srv.listResaleMarketCategories, method: http.MethodGet, target: "/api/v1/resale/market/categories"},
		{name: "keyword stats", hand: srv.getResaleMarketKeywordStats, method: http.MethodGet, target: "/api/v1/resale/market/stats?keyword=耳机"},
		{name: "category stats", hand: srv.getResaleMarketCategoryStats, method: http.MethodGet, target: "/api/v1/resale/market/category-stats?category=数码"},
		{name: "list inspections", hand: srv.listResaleInspections, method: http.MethodGet, target: "/api/v1/resale/purchases/1/inspections"},
		{name: "latest inspection", hand: srv.getLatestResaleInspection, method: http.MethodGet, target: "/api/v1/resale/purchases/1/inspections/latest"},
		{name: "add inspection", hand: srv.addResaleInspection, method: http.MethodPost, target: "/api/v1/resale/purchases/1/inspections"},
		{name: "list drafts", hand: srv.listResaleDrafts, method: http.MethodGet, target: "/api/v1/resale/drafts"},
		{name: "create draft", hand: srv.createResaleDraft, method: http.MethodPost, target: "/api/v1/resale/purchases/1/drafts"},
		{name: "get draft", hand: srv.getResaleDraft, method: http.MethodGet, target: "/api/v1/resale/drafts/1"},
		{name: "update draft", hand: srv.updateResaleDraft, method: http.MethodPut, target: "/api/v1/resale/drafts/1"},
		{name: "delete draft", hand: srv.deleteResaleDraft, method: http.MethodDelete, target: "/api/v1/resale/drafts/1"},
		{name: "publish draft", hand: srv.publishResaleDraft, method: http.MethodPost, target: "/api/v1/resale/drafts/1/publish"},
		{name: "delist draft", hand: srv.delistResaleDraft, method: http.MethodPost, target: "/api/v1/resale/drafts/1/delist"},
		{name: "list sale candidates", hand: srv.listResaleSaleCandidates, method: http.MethodGet, target: "/api/v1/resale/purchases/1/sale-candidates"},
		{name: "register sale", hand: srv.registerResaleSale, method: http.MethodPost, target: "/api/v1/resale/purchases/1/sales"},
		{name: "list sales", hand: srv.listResaleSales, method: http.MethodGet, target: "/api/v1/resale/sales"},
		{name: "summarize profits", hand: srv.summarizeResaleProfits, method: http.MethodGet, target: "/api/v1/resale/profits/summary"},
		{name: "list pressures", hand: srv.listResalePressures, method: http.MethodGet, target: "/api/v1/resale/pressures"},
		{name: "list returns", hand: srv.listResaleReturns, method: http.MethodGet, target: "/api/v1/resale/purchases/1/returns"},
		{name: "add return", hand: srv.addResaleReturn, method: http.MethodPost, target: "/api/v1/resale/purchases/1/returns"},
	}
	// current 是当前待验证的 Handler。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// recorder 保存当前 Handler 的 HTTP 响应。
			recorder := httptest.NewRecorder()
			current.hand(recorder, resaleDirectRequest(current.method, current.target, nil, nil, false))
			if recorder.Code != http.StatusUnauthorized {
				t.Fatalf("缺少会话必须返回 401: status=%d body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

// TestResaleHandlersRejectInvalidPathAndBody 验证路径主键非法、请求体损坏与必填查询参数缺失时返回 400。
//
// 这三类失败都必须在触碰应用层之前被拦下：路径主键非法时应用层会拿着零值主键去查库，
// 请求体损坏时应用层会拿到零值 DTO，必填关键词缺失时一次注定无效的平台搜索会被发出去。
func TestResaleHandlersRejectInvalidPathAndBody(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// pathCases 保存路径主键非法时必须返回 400 的 Handler。
	pathCases := []struct {
		// name 是当前 Handler 的名称。
		name string
		// hand 是待直接调用的 Handler。
		hand http.HandlerFunc
		// method 是构造请求使用的 HTTP 方法。
		method string
		// target 是构造请求使用的路径。
		target string
		// param 是该 Handler 读取的路径变量名称。
		param string
		// value 是注入该路径变量的非法取值。
		value string
		// message 是该路径变量非法时对外返回的固定文案。
		message string
	}{
		{name: "update decision", hand: srv.updateResaleCandidateDecision, method: http.MethodPut,
			target: "/api/v1/resale/candidates/abc/decision", param: "candidate_id", value: "abc", message: "候选标识无效"},
		{name: "delete candidate", hand: srv.deleteResaleCandidate, method: http.MethodDelete,
			target: "/api/v1/resale/candidates/abc", param: "candidate_id", value: "abc", message: "候选标识无效"},
		{name: "screen candidate", hand: srv.screenResaleCandidate, method: http.MethodPost,
			target: "/api/v1/resale/candidates/abc/screen", param: "candidate_id", value: "abc", message: "候选标识无效"},
		{name: "list inspections", hand: srv.listResaleInspections, method: http.MethodGet,
			target: "/api/v1/resale/purchases/abc/inspections", param: "purchase_id", value: "abc", message: "采购单标识无效"},
		{name: "latest inspection", hand: srv.getLatestResaleInspection, method: http.MethodGet,
			target: "/api/v1/resale/purchases/abc/inspections/latest", param: "purchase_id", value: "abc", message: "采购单标识无效"},
		{name: "add inspection", hand: srv.addResaleInspection, method: http.MethodPost,
			target: "/api/v1/resale/purchases/abc/inspections", param: "purchase_id", value: "abc", message: "采购单标识无效"},
		{name: "create draft", hand: srv.createResaleDraft, method: http.MethodPost,
			target: "/api/v1/resale/purchases/abc/drafts", param: "purchase_id", value: "abc", message: "采购单标识无效"},
		{name: "get draft", hand: srv.getResaleDraft, method: http.MethodGet,
			target: "/api/v1/resale/drafts/abc", param: "draft_id", value: "abc", message: "草稿标识无效"},
		{name: "update draft", hand: srv.updateResaleDraft, method: http.MethodPut,
			target: "/api/v1/resale/drafts/abc", param: "draft_id", value: "abc", message: "草稿标识无效"},
		{name: "delete draft", hand: srv.deleteResaleDraft, method: http.MethodDelete,
			target: "/api/v1/resale/drafts/abc", param: "draft_id", value: "abc", message: "草稿标识无效"},
		{name: "publish draft", hand: srv.publishResaleDraft, method: http.MethodPost,
			target: "/api/v1/resale/drafts/abc/publish", param: "draft_id", value: "abc", message: "草稿标识无效"},
		{name: "delist draft", hand: srv.delistResaleDraft, method: http.MethodPost,
			target: "/api/v1/resale/drafts/abc/delist", param: "draft_id", value: "abc", message: "草稿标识无效"},
		// 主键为零同样非法：零值主键去查库只会得到「不存在」，但应用层会先拿到一个语义不明的零值，
		// 因此传输层必须在查库之前就把它拦成输入错误。
		{name: "list inspections zero id", hand: srv.listResaleInspections, method: http.MethodGet,
			target: "/api/v1/resale/purchases/0/inspections", param: "purchase_id", value: "0", message: "采购单标识无效"},
		{name: "get draft zero id", hand: srv.getResaleDraft, method: http.MethodGet,
			target: "/api/v1/resale/drafts/0", param: "draft_id", value: "0", message: "草稿标识无效"},
		{name: "delist draft zero id", hand: srv.delistResaleDraft, method: http.MethodPost,
			target: "/api/v1/resale/drafts/0/delist", param: "draft_id", value: "0", message: "草稿标识无效"},
		{name: "list sale candidates", hand: srv.listResaleSaleCandidates, method: http.MethodGet,
			target: "/api/v1/resale/purchases/abc/sale-candidates", param: "purchase_id", value: "abc", message: "采购单标识无效"},
		{name: "register sale", hand: srv.registerResaleSale, method: http.MethodPost,
			target: "/api/v1/resale/purchases/abc/sales", param: "purchase_id", value: "abc", message: "采购单标识无效"},
		{name: "list returns", hand: srv.listResaleReturns, method: http.MethodGet,
			target: "/api/v1/resale/purchases/abc/returns", param: "purchase_id", value: "abc", message: "采购单标识无效"},
		{name: "add return", hand: srv.addResaleReturn, method: http.MethodPost,
			target: "/api/v1/resale/purchases/abc/returns", param: "purchase_id", value: "abc", message: "采购单标识无效"},
	}
	// current 是当前待验证的路径主键用例。
	for _, current := range pathCases {
		t.Run(current.name, func(t *testing.T) {
			// recorder 保存当前 Handler 的 HTTP 响应。
			recorder := httptest.NewRecorder()
			// params 保存本次注入的路径变量；只注入目标变量，其余变量保持未设置。
			params := map[string]string{current.param: current.value}
			current.hand(recorder, resaleDirectRequest(current.method, current.target, nil, params, true))
			if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), current.message) {
				t.Fatalf("非法路径主键必须返回 400 且给出可展示文案: status=%d body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}

	// decisionRecorder 保存结论请求体损坏时的响应。
	decisionRecorder := httptest.NewRecorder()
	// decisionRequest 携带合法路径主键与损坏的请求体；候选无需存在，请求体校验先于应用层失败。
	decisionRequest := resaleDirectRequest(http.MethodPut, "/api/v1/resale/candidates/1/decision",
		strings.NewReader("{"), map[string]string{"candidate_id": "1"}, true)
	srv.updateResaleCandidateDecision(decisionRecorder, decisionRequest)
	if decisionRecorder.Code != http.StatusBadRequest || !strings.Contains(decisionRecorder.Body.String(), "请求格式错误") {
		t.Fatalf("损坏的结论请求体必须返回 400: status=%d body=%s", decisionRecorder.Code, decisionRecorder.Body.String())
	}

	// searchRecorder 保存行情搜索请求体损坏时的响应。
	searchRecorder := httptest.NewRecorder()
	// searchRequest 携带损坏的请求体；请求体校验先于账号归属校验，因此不需要任何账号存在。
	searchRequest := resaleDirectRequest(http.MethodPost, "/api/v1/resale/market/searches", strings.NewReader("{"), nil, true)
	srv.searchResaleMarket(searchRecorder, searchRequest)
	if searchRecorder.Code != http.StatusBadRequest || !strings.Contains(searchRecorder.Body.String(), "请求格式错误") {
		t.Fatalf("损坏的搜索请求体必须返回 400: status=%d body=%s", searchRecorder.Code, searchRecorder.Body.String())
	}

	// samplesRecorder 保存缺少必填关键词时的响应。
	samplesRecorder := httptest.NewRecorder()
	// samplesRequest 刻意不带 keyword 查询参数，应用层必须在发起任何平台请求之前拒绝。
	samplesRequest := resaleDirectRequest(http.MethodGet, "/api/v1/resale/market/samples", nil, nil, true)
	srv.listResaleMarketSamples(samplesRecorder, samplesRequest)
	if samplesRecorder.Code != http.StatusBadRequest || !strings.Contains(samplesRecorder.Body.String(), "搜索关键词不能为空") {
		t.Fatalf("缺少必填关键词必须返回 400: status=%d body=%s", samplesRecorder.Code, samplesRecorder.Body.String())
	}

	// bodyCases 保存请求体损坏时必须返回 400 的写入型 Handler。
	// 这些 Handler 都先解请求体再调应用层：损坏的请求体只会得到零值 DTO，
	// 若不拦下，零值验货结论与零值草稿会被当成「使用者提交的内容」交给应用层校验，
	// 错误文案会变成业务校验文案（标题必填、类目必填），使用者完全无法定位到真正的原因。
	bodyCases := []struct {
		// name 是当前 Handler 的名称。
		name string
		// hand 是待直接调用的 Handler。
		hand http.HandlerFunc
		// method 是构造请求使用的 HTTP 方法。
		method string
		// target 是构造请求使用的路径。
		target string
		// params 是本次注入的路径变量；主键必须合法，否则会先被路径校验拦成 400。
		params map[string]string
	}{
		{name: "add inspection", hand: srv.addResaleInspection, method: http.MethodPost,
			target: "/api/v1/resale/purchases/1/inspections", params: map[string]string{"purchase_id": "1"}},
		{name: "create draft", hand: srv.createResaleDraft, method: http.MethodPost,
			target: "/api/v1/resale/purchases/1/drafts", params: map[string]string{"purchase_id": "1"}},
		{name: "update draft", hand: srv.updateResaleDraft, method: http.MethodPut,
			target: "/api/v1/resale/drafts/1", params: map[string]string{"draft_id": "1"}},
		{name: "delist draft", hand: srv.delistResaleDraft, method: http.MethodPost,
			target: "/api/v1/resale/drafts/1/delist", params: map[string]string{"draft_id": "1"}},
		{name: "register sale", hand: srv.registerResaleSale, method: http.MethodPost,
			target: "/api/v1/resale/purchases/1/sales", params: map[string]string{"purchase_id": "1"}},
		{name: "add return", hand: srv.addResaleReturn, method: http.MethodPost,
			target: "/api/v1/resale/purchases/1/returns", params: map[string]string{"purchase_id": "1"}},
	}
	// current 是当前待验证的损坏请求体用例。
	for _, current := range bodyCases {
		t.Run(current.name, func(t *testing.T) {
			// recorder 保存当前 Handler 的 HTTP 响应。
			recorder := httptest.NewRecorder()
			current.hand(recorder, resaleDirectRequest(current.method, current.target, strings.NewReader("{"), current.params, true))
			if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "请求格式错误") {
				t.Fatalf("损坏的请求体必须返回 400: status=%d body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

// TestResaleHandlersCoverClosedDatabaseErrors 验证选品池、行情、验货与草稿只读端点在数据库不可用时返回 500。
//
// 这些端点只读本地数据，不存在「上游平台不可用」这一档，因此本地故障必须落到 500 而不是 502：
// 502 会让前端提示「稍后重试」，而数据库不可用时重试毫无意义，反而掩盖了真实故障。
// 验货与草稿端点尤其不能把读库失败误报成 404：上架门禁依赖「最新验货结论」，
// 一旦故障被报成「尚无验货记录」，使用者会以为是自己没验货而重新录入一条，掩盖了真实故障。
func TestResaleHandlersCoverClosedDatabaseErrors(t *testing.T) {
	// srv、store、cleanup 保存关闭数据库前后共用的测试服务器与资源释放函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// closeErr 保存关闭测试数据库连接的结果。
	if closeErr := store.DB.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	// cases 保存关闭数据库后必须返回 500 的只读 Handler。
	cases := []struct {
		// name 是当前 Handler 的名称。
		name string
		// hand 是待直接调用的 Handler。
		hand http.HandlerFunc
		// method 是构造请求使用的 HTTP 方法。
		method string
		// target 是构造请求使用的路径；行情样本端点必须带合法关键词，否则会在校验阶段先返回 400。
		target string
		// params 是本次注入的路径变量；主键型端点必须给合法正整数，否则会先被路径校验拦成 400。
		params map[string]string
		// message 是该端点失败时对外返回的固定文案。
		message string
	}{
		{name: "list candidates", hand: srv.listResaleCandidates, method: http.MethodGet,
			target: "/api/v1/resale/candidates", message: "查询候选失败"},
		{name: "list samples", hand: srv.listResaleMarketSamples, method: http.MethodGet,
			target: "/api/v1/resale/market/samples?keyword=耳机", message: "查询行情样本失败"},
		{name: "list categories", hand: srv.listResaleMarketCategories, method: http.MethodGet,
			target: "/api/v1/resale/market/categories", message: "查询行情类目失败"},
		{name: "keyword stats", hand: srv.getResaleMarketKeywordStats, method: http.MethodGet,
			target: "/api/v1/resale/market/stats?keyword=耳机", message: "查询行情统计失败"},
		{name: "category stats", hand: srv.getResaleMarketCategoryStats, method: http.MethodGet,
			target: "/api/v1/resale/market/category-stats?category=数码", message: "查询类目行情统计失败"},
		// 验货列表会先校验采购单归属，读库失败同样落 500：不能报成「采购单不存在」让使用者去重建采购单。
		{name: "list inspections", hand: srv.listResaleInspections, method: http.MethodGet,
			target: "/api/v1/resale/purchases/1/inspections", params: map[string]string{"purchase_id": "1"},
			message: "查询验货记录失败"},
		// 最新验货不校验采购单归属，直接读验货表；读库失败必须与「尚无验货记录」严格区分。
		{name: "latest inspection", hand: srv.getLatestResaleInspection, method: http.MethodGet,
			target: "/api/v1/resale/purchases/1/inspections/latest", params: map[string]string{"purchase_id": "1"},
			message: "查询最新验货记录失败"},
		{name: "list drafts", hand: srv.listResaleDrafts, method: http.MethodGet,
			target: "/api/v1/resale/drafts", message: "查询上架草稿失败"},
		{name: "get draft", hand: srv.getResaleDraft, method: http.MethodGet,
			target: "/api/v1/resale/drafts/1", params: map[string]string{"draft_id": "1"},
			message: "查询上架草稿失败"},
		// 成交候选会先校验采购单归属再读订单表；读库失败必须落 500，不能报成「采购单不存在」让使用者去重建采购单。
		{name: "list sale candidates", hand: srv.listResaleSaleCandidates, method: http.MethodGet,
			target: "/api/v1/resale/purchases/1/sale-candidates", params: map[string]string{"purchase_id": "1"},
			message: "查询成交候选失败"},
		{name: "list sales", hand: srv.listResaleSales, method: http.MethodGet,
			target: "/api/v1/resale/sales", message: "查询销售单失败"},
		// 毛利汇总与压货提醒是看板数据源：故障必须落 500，报成空看板会让使用者以为本期没有成交。
		{name: "summarize profits", hand: srv.summarizeResaleProfits, method: http.MethodGet,
			target: "/api/v1/resale/profits/summary", message: "查询毛利汇总失败"},
		{name: "list pressures", hand: srv.listResalePressures, method: http.MethodGet,
			target: "/api/v1/resale/pressures", message: "查询压货提醒失败"},
		{name: "list returns", hand: srv.listResaleReturns, method: http.MethodGet,
			target: "/api/v1/resale/purchases/1/returns", params: map[string]string{"purchase_id": "1"},
			message: "查询退货记录失败"},
	}
	// current 是当前待验证的只读端点。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// recorder 保存当前 Handler 的 HTTP 响应。
			recorder := httptest.NewRecorder()
			current.hand(recorder, resaleDirectRequest(current.method, current.target, nil, current.params, true))
			if recorder.Code != http.StatusInternalServerError || !strings.Contains(recorder.Body.String(), current.message) {
				t.Fatalf("数据库不可用必须返回 500 且文案固定: status=%d body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

// TestResaleCandidateListRejectsCorruptedParsedJSON 验证解析结果损坏时选品池列表整体报错而不是静默回退零值。
//
// 零值解析结果会让四层筛选在空字段上算出看似正常的结论，而候选原文才是唯一事实来源：
// 静默降级等于让使用者以为结论可信，因此损坏必须显式失败，且错误响应里不得回显原文。
func TestResaleCandidateListRejectsCorruptedParsedJSON(t *testing.T) {
	// srv、store、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 是写入损坏解析结果使用的无取消上下文。
	ctx := context.Background()
	// admin 是候选归属的固定管理员用户。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatalf("读取测试管理员失败: %v", adminErr)
	}
	// 测试会话固定使用主键 1 的用户，与候选归属必须一致，否则列表按用户过滤后读不到这条损坏记录。
	if admin.ID != 1 {
		t.Fatalf("测试会话假定管理员主键为 1: %d", admin.ID)
	}
	// candidateID、createErr 保存损坏记录的主键与写入失败原因。
	candidateID, createErr := store.ResaleCandidates.Create(ctx, db.ResaleCandidate{
		UserID: admin.ID, RawText: "卖家原文", ParsedJSON: "{", CreatedAtUnix: 1, UpdatedAtUnix: 1,
	})
	if createErr != nil || candidateID == 0 {
		t.Fatalf("写入损坏解析结果失败: id=%d err=%v", candidateID, createErr)
	}
	// recorder 保存列表 Handler 的 HTTP 响应。
	recorder := httptest.NewRecorder()
	srv.listResaleCandidates(recorder, resaleDirectRequest(http.MethodGet, "/api/v1/resale/candidates", nil, nil, true))
	if recorder.Code != http.StatusInternalServerError || !strings.Contains(recorder.Body.String(), "查询候选失败") {
		t.Fatalf("损坏的解析结果必须让列表整体失败: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "卖家原文") {
		t.Fatalf("错误响应不得回显候选原文: %s", recorder.Body.String())
	}
}
