package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"xianyu-go/internal/xianyu/mtop"
)

// stubResaleMarketMTop 是行情搜索专用的平台客户端替身。
// 内嵌 mtop.Client 满足账号相关接口，本文件只实现行情搜索能力，
// 因此适配器的类型断言能通过而其余方法保持零值不被调用。
type stubResaleMarketMTop struct {
	// mtop.Client 提供账号相关方法的零值实现，本替身不需要它们。
	mtop.Client
	// page 是本次搜索固定返回的单页结果；nil 表示平台未返回结果。
	page *mtop.MarketSearchPage
	// err 是本次搜索固定返回的平台错误；非 nil 时优先于 page。
	err error
	// calls 记录 SearchMarketItems 被调用的次数，用于断言「一次用户操作只对应一次平台请求」。
	calls int
	// keyword 记录最近一次调用收到的关键词，用于断言协议层收到的就是规范化后的词。
	keyword string
	// pageNumber 记录最近一次调用收到的页码，用于断言服务端永不翻页。
	pageNumber int
}

// SearchMarketItems 返回预置的单页结果并记录调用参数。
// 参数 recording 与断言都在测试主协程读取，因此这里不加锁：本替身只被单次顺序请求使用。
func (s *stubResaleMarketMTop) SearchMarketItems(_ context.Context, _ string, keyword string, page int) (*mtop.MarketSearchPage, error) {
	// calls 累加调用次数；一个手动搜索端点请求必须只对应一次平台调用。
	s.calls++
	// keyword 保存本次收到的关键词原文。
	s.keyword = keyword
	// pageNumber 保存本次收到的页码。
	s.pageNumber = page
	if s.err != nil {
		return nil, s.err
	}
	return s.page, nil
}

// resaleMarketStubPage 构造一份字段齐全的平台单页行情结果。
// 价格单位为分，运费文本由协议层解析，包邮条目同时给出显式标记。
func resaleMarketStubPage() *mtop.MarketSearchPage {
	return &mtop.MarketSearchPage{
		Items: []mtop.MarketSearchItem{
			{
				ItemID: "item-1", Title: "某品牌 X1 耳机", PriceCents: 19900,
				Shipping: "包邮", FreeShipping: true, ShippingCents: 0,
				ImageURL: "https://img.example/item-1.png", DetailURL: "https://www.goofish.com/item-1",
				SellerID: "seller-1", WantCount: 12, SoldCount: 3, ConditionText: "95 新", Category: "手机数码",
			},
			{
				ItemID: "item-2", Title: "某品牌 X1 耳机 配件", PriceCents: 15000,
				Shipping: "运费 12 元", FreeShipping: false, ShippingCents: 1200,
				ImageURL: "https://img.example/item-2.png", DetailURL: "https://www.goofish.com/item-2",
				SellerID: "seller-2", WantCount: 0, SoldCount: 0, ConditionText: "全新", Category: "手机数码",
			},
		},
		Page: 1,
		// TotalCountProvided 明确为 true：平台确实给出了命中总数，因此 42 是真事实而不是「未提供」。
		HasMore:            true,
		TotalCount:         42,
		TotalCountProvided: true,
	}
}

// TestResaleMarketHandlersContract 覆盖行情搜索与四个只读端点的真实成功响应契约。
// 平台请求通过注入的替身完成，全流程不触达真实平台；节流器也不会被触发，因为替身不走 HTTP。
func TestResaleMarketHandlersContract(t *testing.T) {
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
	// keywordQuery 是已做百分号编码的关键词查询串；关键词含空格，
	// 直接拼进 request-target 会让 httptest.NewRequest 把空格后的内容当成 HTTP 版本而 panic。
	keywordQuery := url.QueryEscape("某品牌 X1 耳机")
	// categoryQuery 是已做百分号编码的类目查询串。
	categoryQuery := url.QueryEscape("手机数码")

	// 手动搜索：一次请求只对应一次平台调用，页码固定为 1，样本整批落库。
	// searched 保存 resaleRequest 的返回结果。
	searched := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/market/searches",
		[]byte(`{"account_id":"acc1","keyword":"  某品牌 X1 耳机  "}`))
	// result 保存搜索结果响应。
	var result resaleMarketSearchResultResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(searched.Body.Bytes(), &result); err != nil || searched.Code != http.StatusOK {
		t.Fatalf("search market status=%d body=%s", searched.Code, searched.Body.String())
	}
	if stub.calls != 1 || stub.pageNumber != 1 || stub.keyword != "某品牌 X1 耳机" {
		t.Fatalf("一次搜索必须只对应一次平台请求且页码固定为 1: calls=%d page=%d keyword=%q", stub.calls, stub.pageNumber, stub.keyword)
	}
	if result.Keyword != "某品牌 X1 耳机" || len(result.Samples) != 2 || result.TotalCount != 42 || !result.HasMore ||
		!result.TotalCountProvided {
		t.Fatalf("搜索结果不符合预期: %+v", result)
	}
	if result.Samples[0].Price != "199.00" || result.Samples[0].Shipping != "0.00" || !result.Samples[0].FreeShipping {
		t.Fatalf("包邮样本金额或标记不符合预期: %+v", result.Samples[0])
	}
	if result.Samples[1].Shipping != "12.00" || result.Samples[1].FreeShipping {
		t.Fatalf("含运费样本解析不符合预期: %+v", result.Samples[1])
	}
	// 落库后重新聚合的统计必须与样本一致；两条样本的中位数为 (19900+15000)/2 = 17450 分。
	if result.Stats.SampleCount != 2 || result.Stats.MedianPrice != "174.50" || result.Stats.FreeShippingRateBps != 5000 {
		t.Fatalf("统计必须与落库样本一致: %+v", result.Stats)
	}

	// 只读端点：样本列表、类目列表、关键词统计、类目统计。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/market/samples?keyword="+keywordQuery, nil); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), "item-1") {
		t.Fatalf("list samples status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/market/categories", nil); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), "手机数码") {
		t.Fatalf("list categories status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/market/stats?keyword="+keywordQuery, nil); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"median_price":"174.50"`) {
		t.Fatalf("keyword stats status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/market/category-stats?category="+categoryQuery, nil); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"sample_count":2`) {
		t.Fatalf("category stats status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 没有任何样本的关键词必须返回零值统计而不是错误：前端据此显示「暂无行情」。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/market/stats?keyword="+url.QueryEscape("不存在的关键词"), nil); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"sample_count":0`) {
		t.Fatalf("empty keyword stats status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 没有任何样本时类目列表必须返回空数组而不是 null。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/market/samples?keyword="+url.QueryEscape("不存在的关键词"), nil); rec.Code != http.StatusOK ||
		strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("empty samples status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 校验失败不得发出任何平台请求：空关键词与空账号都必须在应用层之前被拦下。
	// beforeCalls 记录校验用例之前的平台调用次数，作为后续断言的基线。
	beforeCalls := stub.calls
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/market/searches",
		[]byte(`{"account_id":"acc1","keyword":"   "}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("空关键词 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 空账号标识在归属校验阶段就被拒绝：账号摘要服务把空标识视为无效请求，
	// 传输层只能按「账号不存在」返回 404，因此它绝不会进入应用层、更不会发出平台请求。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/market/searches",
		[]byte(`{"account_id":"","keyword":"耳机"}`)); rec.Code != http.StatusNotFound {
		t.Fatalf("空账号 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 越权账号必须在进入应用层之前被传输层拦截：别人账号的搜索绝不能发出平台请求。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/market/searches",
		[]byte(`{"account_id":"acc-not-owned","keyword":"耳机"}`)); rec.Code != http.StatusNotFound {
		t.Fatalf("越权账号 status=%d body=%s", rec.Code, rec.Body.String())
	}
	if stub.calls != beforeCalls {
		t.Fatalf("校验失败与越权不得发起平台请求: before=%d after=%d", beforeCalls, stub.calls)
	}

	// 平台失败必须返回 502 且不泄露平台原始报错：固定文案避免使用者误以为「重试几次就好」。
	// failing 是固定返回平台错误的替身。
	failing := &stubResaleMarketMTop{err: errResaleMarketStubPlatform}
	setTestMTop(srv, failing)
	// rec 保存 resaleRequest 的返回结果。
	rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/market/searches",
		[]byte(`{"account_id":"acc1","keyword":"耳机"}`))
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "RGV587") {
		t.Fatalf("平台失败必须返回 502 且不回显平台报错: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if failing.calls != 1 {
		t.Fatalf("平台失败后不得自动重试: calls=%d", failing.calls)
	}
}

// errResaleMarketStubPlatform 是替身固定返回的平台错误，文本刻意包含风控特征串，
// 用于确认该串不会出现在对外响应里。
var errResaleMarketStubPlatform = &resaleMarketStubError{}

// resaleMarketStubError 是替身使用的平台错误类型。
type resaleMarketStubError struct{}

// Error 返回带风控特征串的平台报错。
func (*resaleMarketStubError) Error() string {
	return "RGV587 风控拦截：本次请求被平台拒绝"
}

// TestResaleMarketReadEndpointsRequireAuth 确认行情只读端点与样本录入候选池端点未登录时返回 401 且不泄露任何样本。
func TestResaleMarketReadEndpointsRequireAuth(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是完整路由树；本用例故意不携带会话。
	handler := srv.Router()
	// cases 是需要鉴权的行情端点；method 与 path 一起构成待验证的请求。
	cases := []struct {
		// method 是该端点的 HTTP 方法。
		method string
		// path 是该端点的路径。
		path string
	}{
		{http.MethodGet, "/api/v1/resale/market/samples?keyword=耳机"},
		{http.MethodGet, "/api/v1/resale/market/categories"},
		{http.MethodGet, "/api/v1/resale/market/stats?keyword=耳机"},
		{http.MethodGet, "/api/v1/resale/market/category-stats?category=数码"},
		// 样本 → 候选池：即使不读请求体，未登录也必须先 401，不得落到 404 泄露「样本是否存在」。
		{http.MethodPost, "/api/v1/resale/market/samples/1/candidates"},
	}
	// current 是当前待验证的端点。
	for _, current := range cases {
		// request 是本次未登录请求。
		request := httptest.NewRequest(current.method, current.path, nil)
		// recorder 捕获响应。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s 未登录必须返回 401: status=%d body=%s",
				current.method, current.path, recorder.Code, recorder.Body.String())
		}
	}
}
