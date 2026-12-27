package mtop

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// newMarketSearchTestClient 构造只访问本地替身服务的行情搜索客户端，并把端点临时指向该服务。
// 测试注入 HTTPClient 是允许的：TestProductionNeverInjectsHTTPClient 只扫描生产路径。
// 用例结束后通过 t.Cleanup 恢复官方端点，避免替身地址泄漏到其他用例。
func newMarketSearchTestClient(t *testing.T, server *httptest.Server) *ClientImpl {
	// original 是替换前的官方端点，清理回调负责恢复它。
	original := marketSearchEndpoint
	marketSearchEndpoint = server.URL
	t.Cleanup(func() { marketSearchEndpoint = original })
	// client 是带丢弃日志器的本地客户端，失败诊断不会进入测试输出。
	return &ClientImpl{HTTPClient: server.Client(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// startMarketSearchServer 启动原样返回固定正文的本地替身服务，并返回请求计数器与被测客户端。
func startMarketSearchServer(t *testing.T, body string) (*atomic.Int32, *ClientImpl) {
	// requests 统计平台请求次数，用于断言不翻页、不重试以及参数校验不发请求。
	requests := &atomic.Int32{}
	// server 是原样返回合成响应正文的本地服务。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(responseWriter, body)
	}))
	t.Cleanup(server.Close)
	// client 是端点指向本地服务的行情搜索客户端。
	return requests, newMarketSearchTestClient(t, server)
}

// TestSearchMarketItemsParsesPlatformRows 验证行情搜索的请求契约与多形态价格解析。
func TestMarketSearchParsesPlatformRows(t *testing.T) {
	// requests 统计本次调用实际发出的平台请求次数。
	var requests atomic.Int32
	// server 断言查询参数、来源页与载荷，并返回 PC 站搜索形状的合成响应。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		// query 是行情搜索的签名查询参数。
		query := request.URL.Query()
		if request.Method != http.MethodPost || query.Get("api") != "mtop.taobao.idlemtopsearch.pc.search" || query.Get("v") != "1.0" || query.Get("type") != "originaljson" || query.Get("sign") == "" {
			t.Errorf("请求方法或 MTOP API 不符: method=%s query=%s", request.Method, request.URL.RawQuery)
		}
		if request.Referer() != "https://www.goofish.com/" {
			t.Errorf("Referer=%q", request.Referer())
		}
		// parseErr 表示表单正文是否可以正常解析。
		if parseErr := request.ParseForm(); parseErr != nil {
			t.Errorf("解析行情搜索表单失败: %v", parseErr)
			return
		}
		// payload 是 data 表单字段解码后的搜索载荷。
		var payload map[string]any
		// decodeErr 表示 data 字段是否为合法 JSON 对象。
		if decodeErr := json.Unmarshal([]byte(request.Form.Get("data")), &payload); decodeErr != nil {
			t.Errorf("解析行情搜索正文失败: %v", decodeErr)
			return
		}
		// propValueStr 是本批次固定留空的价格筛选对象。
		propValueStr, _ := payload["propValueStr"].(map[string]any)
		if payload["keyword"] != "麦克风" || payload["pageNumber"] != float64(2) || payload["rowsPerPage"] != float64(30) || propValueStr["searchFilter"] != "" {
			t.Errorf("行情搜索正文=%v", payload)
		}
		_, _ = io.WriteString(responseWriter, `{"ret":["SUCCESS::调用成功"],"data":{"totalCount":128,"nextPage":true,"resultList":[`+
			`{"data":{"item":{"main":{"clickParam":{"args":{"item_id":"item-1","price":"199","wantNum":"12","userId":"seller-1"}},`+
			`"exContent":{"title":"全新麦克风","picUrl":"//img.example/a.png","condition":"全新","freight":"包邮"}}}}},`+
			`{"data":{"item":{"main":{"clickParam":{"args":{"item_id":"item-2","price":"199.50"}},"exContent":{"title":"二手麦克风","isFreeShipping":true}}}}},`+
			`{"data":{"item":{"main":{"clickParam":{"args":{"item_id":"item-3","price":"¥88.5"}},"exContent":{"title":"带符号麦克风","freight":"运费 12 元","categoryName":"手机数码"}}}}},`+
			`{"data":{"item":{"main":{"clickParam":{"args":{"item_id":"item-4","price":"12.345"}},"exContent":{"title":"三位小数"}}}}},`+
			`{"data":{"item":{"main":{"clickParam":{"args":{"item_id":"item-5","price":"面议"}},"exContent":{"title":"无价格"}}}}},`+
			`{"data":{"item":{"main":{"clickParam":{"args":{"price":"9.9"}},"exContent":{"title":"无商品标识"}}}}},`+
			`{"itemId":"item-6","title":"扁平麦克风","reservePrice":"66","absoluteMajorPicture":"https://img.example/b.png","wantCount":3,"soldCount":8,"sellerId":"seller-2"}`+
			`]}}`)
	}))
	defer server.Close()
	// client 是端点指向本地服务的行情搜索客户端。
	client := newMarketSearchTestClient(t, server)
	// page 和 err 保存第 2 页行情解析结果。
	page, err := client.SearchMarketItems(context.Background(), "unb=1; _m_h5_tk=token_1", "  麦克风  ", 2)
	if err != nil || page == nil {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	if requests.Load() != 1 {
		t.Fatalf("一次调用必须只发出一次平台请求，实际 %d 次", requests.Load())
	}
	if page.Page != 2 || !page.HasMore || page.TotalCount != 128 || len(page.Items) != 4 {
		t.Fatalf("page=%+v", page)
	}
	// first 是带点击参数、整数价格与包邮文本的第一条样本。
	first := page.Items[0]
	if first.ItemID != "item-1" || first.Title != "全新麦克风" || first.PriceCents != 19900 || first.Shipping != "包邮" || !first.FreeShipping ||
		first.ImageURL != "https://img.example/a.png" || first.DetailURL != "https://www.goofish.com/item?id=item-1" || first.SellerID != "seller-1" ||
		first.WantCount != 12 || first.ConditionText != "全新" {
		t.Fatalf("first=%+v", first)
	}
	// second 是两位小数价格与显式包邮标记的样本。
	if second := page.Items[1]; second.ItemID != "item-2" || second.PriceCents != 19950 || !second.FreeShipping {
		t.Fatalf("second=%+v", second)
	}
	// third 是带货币符号与一位小数、有运费文本与平台类目的样本。
	if third := page.Items[2]; third.ItemID != "item-3" || third.PriceCents != 8850 || third.Shipping != "运费 12 元" ||
		third.ShippingCents != 1200 || third.FreeShipping || third.Category != "手机数码" {
		t.Fatalf("third=%+v", third)
	}
	// firstShipping 是包邮样本的运费金额；包邮时运费金额必须为 0，而不是照搬文本。
	if first.ShippingCents != 0 || page.Items[1].ShippingCents != 0 {
		t.Fatalf("包邮样本运费金额必须为 0: first=%d second=%d", first.ShippingCents, page.Items[1].ShippingCents)
	}
	// flat 是扁平形状的样本，价格来自 reservePrice，详情页地址由商品标识构造。
	if flat := page.Items[3]; flat.ItemID != "item-6" || flat.Title != "扁平麦克风" || flat.PriceCents != 6600 || flat.WantCount != 3 || flat.SoldCount != 8 || flat.SellerID != "seller-2" || flat.DetailURL != "https://www.goofish.com/item?id=item-6" {
		t.Fatalf("flat=%+v", flat)
	}
}

// TestSearchMarketItemsEmptyAndMissingArrays 验证空结果与商品数组字段缺失都是正常空页。
func TestMarketSearchEmptyAndMissingArrays(t *testing.T) {
	// cases 覆盖平台可能出现的空结果形状；全部必须返回空 Items 且 err 为 nil。
	cases := []struct {
		// name 是当前响应形状的名称。
		name string
		// body 是本地服务返回的合成响应正文。
		body string
	}{
		{name: "omitted arrays", body: `{"ret":["SUCCESS::调用成功"],"data":{}}`},
		{name: "null resultList", body: `{"ret":["SUCCESS::调用成功"],"data":{"resultList":null}}`},
		{name: "empty resultList", body: `{"ret":["SUCCESS::调用成功"],"data":{"resultList":[],"nextPage":false}}`},
		{name: "empty items", body: `{"ret":["SUCCESS::调用成功"],"data":{"items":[]}}`},
		{name: "cardList only", body: `{"ret":["SUCCESS::调用成功"],"data":{"cardList":[],"totalCount":0}}`},
		{name: "non object rows", body: `{"ret":["SUCCESS::调用成功"],"data":{"resultList":["x",1,null]}}`},
	}
	// testCase 是当前响应形状。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// requests 和 client 分别是请求计数器与被测客户端。
			requests, client := startMarketSearchServer(t, testCase.body)
			// page 和 err 保存本次空结果解析结果。
			page, err := client.SearchMarketItems(context.Background(), "_m_h5_tk=token_1", "麦克风", 1)
			if err != nil || page == nil || len(page.Items) != 0 || page.Page != 1 || page.HasMore || page.TotalCount != 0 {
				t.Fatalf("空结果必须成功: page=%+v err=%v", page, err)
			}
			if requests.Load() != 1 {
				t.Fatalf("空结果只应发出一次平台请求，实际 %d 次", requests.Load())
			}
		})
	}
}

// TestSearchMarketItemsDropsUnparsablePrices 验证价格无法解析的条目被丢弃，其余条目保留且整页不报错。
func TestMarketSearchDropsUnparsablePrices(t *testing.T) {
	// body 是五条价格文本各不相同的扁平商品数组。
	body := `{"ret":["SUCCESS::调用成功"],"data":{"items":[` +
		`{"itemId":"keep-1","title":"保留一","reservePrice":"0.99"},` +
		`{"itemId":"drop-1","title":"丢弃一","reservePrice":"价格面议"},` +
		`{"itemId":"drop-2","title":"丢弃二","reservePrice":"12.345"},` +
		`{"itemId":"drop-3","title":"丢弃三","reservePrice":""},` +
		`{"itemId":"keep-2","title":"保留二","reservePrice":"1,299"}` +
		`]}}`
	// requests 和 client 分别是请求计数器与被测客户端。
	requests, client := startMarketSearchServer(t, body)
	// page 和 err 保存丢弃不可解析价格条目后的结果。
	page, err := client.SearchMarketItems(context.Background(), "_m_h5_tk=token_1", "麦克风", 1)
	if err != nil || page == nil || len(page.Items) != 2 || requests.Load() != 1 {
		t.Fatalf("page=%+v err=%v requests=%d", page, err, requests.Load())
	}
	if page.Items[0].ItemID != "keep-1" || page.Items[0].PriceCents != 99 || page.Items[1].ItemID != "keep-2" || page.Items[1].PriceCents != 129900 {
		t.Fatalf("items=%+v", page.Items)
	}
}

// TestSearchMarketItemsRejectsInvalidArguments 验证非法参数在发出任何平台请求前被拒绝。
func TestMarketSearchRejectsInvalidArguments(t *testing.T) {
	// requests 和 client 分别是请求计数器与被测客户端。
	requests, client := startMarketSearchServer(t, `{"ret":["SUCCESS::调用成功"],"data":{}}`)
	// keywords 是非法关键词集合：空串、纯空白与超过上限的输入。
	keywords := []string{"", "   ", strings.Repeat("麦", MaxMarketSearchKeywordRunes+1)}
	// keyword 是当前非法关键词。
	for _, keyword := range keywords {
		// page 和 err 保存非法关键词的调用结果，必须是错误且没有页面。
		page, err := client.SearchMarketItems(context.Background(), "_m_h5_tk=token_1", keyword, 1)
		if err == nil || page != nil {
			t.Fatalf("非法关键词 %q 应被拒绝: page=%+v err=%v", keyword, page, err)
		}
	}
	if requests.Load() != 0 {
		t.Fatalf("参数校验失败不得发出平台请求，实际 %d 次", requests.Load())
	}
	// normalized 和 normalizedErr 保存页码小于 1 时归一化为第 1 页的结果。
	normalized, normalizedErr := client.SearchMarketItems(context.Background(), "_m_h5_tk=token_1", "麦克风", 0)
	if normalizedErr != nil || normalized == nil || normalized.Page != 1 || requests.Load() != 1 {
		t.Fatalf("page<1 应归一化为第 1 页且只请求一次: page=%+v err=%v requests=%d", normalized, normalizedErr, requests.Load())
	}
}

// TestSearchMarketItemsStopsOnRiskVerification 验证风控响应立即返回风控错误且只请求一次。
func TestMarketSearchStopsOnRiskVerification(t *testing.T) {
	// requests 和 client 分别是请求计数器与被测客户端。
	requests, client := startMarketSearchServer(t, `{"ret":["FAIL_SYS_USER_VALIDATE::RGV587_ERROR"]}`)
	// page 和 err 保存风控失败结果；成功页必须为空。
	page, err := client.SearchMarketItems(context.Background(), "_m_h5_tk=token_1", "麦克风", 1)
	if err == nil || !IsRiskVerificationErr(err) || page != nil {
		t.Fatalf("风控必须返回风控错误: page=%+v err=%v", page, err)
	}
	if requests.Load() != 1 {
		t.Fatalf("风控必须立即中止，实际请求 %d 次", requests.Load())
	}
}

// TestSearchMarketItemsStopsOnSessionExpired 验证登录会话失效立即返回且只请求一次。
func TestMarketSearchStopsOnSessionExpired(t *testing.T) {
	// requests 和 client 分别是请求计数器与被测客户端。
	requests, client := startMarketSearchServer(t, `{"ret":["FAIL_SYS_SESSION_EXPIRED::会话过期"]}`)
	// page 和 err 保存会话失效结果；成功页必须为空。
	page, err := client.SearchMarketItems(context.Background(), "_m_h5_tk=token_1", "麦克风", 1)
	if err == nil || !IsSessionExpiredErr(err) || page != nil {
		t.Fatalf("会话失效必须返回会话错误: page=%+v err=%v", page, err)
	}
	if requests.Load() != 1 {
		t.Fatalf("会话失效必须立即中止，实际请求 %d 次", requests.Load())
	}
}

// TestSearchMarketItemsRetriesRotatedToken 验证仅在签名令牌轮换时重试，并吸收响应凭证。
func TestMarketSearchRetriesRotatedToken(t *testing.T) {
	// requests 统计首次令牌过期与第二次成功的请求次数。
	var requests atomic.Int32
	// server 首次返回令牌过期并下发新令牌，第二次核对新凭证后返回空页。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		// attempt 是当前请求从 1 开始的轮次。
		attempt := requests.Add(1)
		if attempt == 1 {
			http.SetCookie(responseWriter, &http.Cookie{Name: "_m_h5_tk", Value: "fresh_2", Path: "/"})
			http.SetCookie(responseWriter, &http.Cookie{Name: "_m_h5_tk_enc", Value: "fresh-enc", Path: "/"})
			_, _ = io.WriteString(responseWriter, `{"ret":["FAIL_SYS_TOKEN_EXOIRED::令牌过期"],"data":{}}`)
			return
		}
		if !strings.Contains(request.Header.Get("Cookie"), "_m_h5_tk=fresh_2") {
			t.Errorf("重试未携带新令牌: %q", request.Header.Get("Cookie"))
		}
		_, _ = io.WriteString(responseWriter, `{"ret":["SUCCESS::调用成功"],"data":{}}`)
	}))
	defer server.Close()
	// client 是端点指向本地服务的行情搜索客户端。
	client := newMarketSearchTestClient(t, server)
	// page 和 err 保存令牌恢复后的空结果。
	page, err := client.SearchMarketItems(context.Background(), "_m_h5_tk=old_1; _m_h5_tk_enc=old-enc", "麦克风", 1)
	if err != nil || page == nil || len(page.Items) != 0 || requests.Load() != 2 {
		t.Fatalf("page=%+v err=%v requests=%d", page, err, requests.Load())
	}
	if !strings.Contains(page.UpdatedCookies, "_m_h5_tk=fresh_2") {
		t.Fatalf("UpdatedCookies 未吸收新令牌: %q", page.UpdatedCookies)
	}
}

// TestSearchMarketItemsRejectsMalformedResponse 验证畸形 JSON 不会被伪装成空页。
func TestMarketSearchRejectsMalformedResponse(t *testing.T) {
	// requests 和 client 分别是请求计数器与被测客户端。
	requests, client := startMarketSearchServer(t, `{`)
	// page 和 err 保存畸形响应结果；必须失败且只请求一次。
	page, err := client.SearchMarketItems(context.Background(), "_m_h5_tk=token_1", "麦克风", 1)
	if err == nil || page != nil || requests.Load() != 1 {
		t.Fatalf("畸形响应必须失败: page=%+v err=%v requests=%d", page, err, requests.Load())
	}
}

// TestSearchMarketItemsHandlesCardListShape 验证 cardList 形状的商品数组同样被解析。
func TestMarketSearchHandlesCardListShape(t *testing.T) {
	// body 是 cardList 形状的合成响应，商品数据位于 cardData 下。
	body := `{"ret":["SUCCESS::调用成功"],"data":{"cardList":[{"cardData":{"itemId":"card-1","title":"卡片商品","price":"55.55","wantCount":"2","detailUrl":"https://www.goofish.com/item?id=card-1"}}],"hasMore":true,"totalCount":"3"}}`
	// requests 和 client 分别是请求计数器与被测客户端。
	requests, client := startMarketSearchServer(t, body)
	// page 和 err 保存 cardList 形状的解析结果。
	page, err := client.SearchMarketItems(context.Background(), "_m_h5_tk=token_1", "麦克风", 1)
	if err != nil || page == nil || len(page.Items) != 1 || requests.Load() != 1 {
		t.Fatalf("page=%+v err=%v requests=%d", page, err, requests.Load())
	}
	// item 是解析出的唯一卡片商品。
	item := page.Items[0]
	if item.ItemID != "card-1" || item.PriceCents != 5555 || item.WantCount != 2 || !page.HasMore || page.TotalCount != 3 {
		t.Fatalf("item=%+v page=%+v", item, page)
	}
}

// TestMarketSearchEndpointIsolation 验证测试替身只在子用例内替换端点，结束后恢复官方地址。
func TestMarketSearchEndpointIsolation(t *testing.T) {
	if marketSearchEndpoint != MarketSearchAPI {
		t.Fatalf("生产默认端点必须为官方地址: %q", marketSearchEndpoint)
	}
	t.Run("替身隔离", func(t *testing.T) {
		// server 是仅用于取得本地地址的替身服务。
		server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		defer server.Close()
		// client 是临时把端点指向本地服务的客户端。
		_ = newMarketSearchTestClient(t, server)
		if marketSearchEndpoint == MarketSearchAPI {
			t.Fatal("测试客户端应把端点替换为本地地址")
		}
	})
	if marketSearchEndpoint != MarketSearchAPI {
		t.Fatalf("子用例结束后必须恢复官方端点: %q", marketSearchEndpoint)
	}
}

// TestMarketPriceCents 覆盖价格文本解析的整数算术分支与拒绝分支。
func TestMarketSearchPriceCents(t *testing.T) {
	// cases 保存平台价格文本形态及其期望的分值；wantOK 为 false 表示必须判定为无法解析。
	cases := []struct {
		// name 是当前价格形态的名称。
		name string
		// raw 是平台返回的原始价格文本。
		raw string
		// wantCents 是期望的分值；wantOK 为 false 时忽略。
		wantCents int64
		// wantOK 表示该形态是否应解析成功。
		wantOK bool
	}{
		{name: "integer", raw: "199", wantCents: 19900, wantOK: true},
		{name: "two decimals", raw: "199.50", wantCents: 19950, wantOK: true},
		{name: "one decimal", raw: "199.5", wantCents: 19950, wantOK: true},
		{name: "cent decimal", raw: "0.99", wantCents: 99, wantOK: true},
		{name: "currency symbol", raw: "¥199", wantCents: 19900, wantOK: true},
		{name: "fullwidth symbol", raw: "￥88.5", wantCents: 8850, wantOK: true},
		{name: "yuan unit", raw: "12元", wantCents: 1200, wantOK: true},
		{name: "thousands separator", raw: "1,299", wantCents: 129900, wantOK: true},
		{name: "zero", raw: "0", wantCents: 0, wantOK: true},
		{name: "empty", raw: "", wantOK: false},
		{name: "text only", raw: "面议", wantOK: false},
		{name: "negative", raw: "-1", wantOK: false},
		{name: "three decimals", raw: "12.345", wantOK: false},
		{name: "trailing dot", raw: "12.", wantOK: false},
		{name: "leading dot", raw: ".5", wantOK: false},
		{name: "double dot", raw: "1.2.3", wantOK: false},
		{name: "letter", raw: "12a", wantOK: false},
		{name: "too long", raw: strings.Repeat("9", marketMaxPriceMajorDigits+1), wantOK: false},
	}
	// testCase 是当前价格形态。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// cents、ok 是实际解析出的分值与是否成功。
			cents, ok := marketPriceCents(testCase.raw)
			if ok != testCase.wantOK || (ok && cents != testCase.wantCents) {
				t.Fatalf("marketPriceCents(%q)=(%d,%v) want (%d,%v)", testCase.raw, cents, ok, testCase.wantCents, testCase.wantOK)
			}
		})
	}
}

// TestMarketShippingCents 覆盖运费文本解析的接受与拒绝分支。
// 关键约束：解析不出金额时必须返回 false，绝不能把缺失运费或非金额文案当成 0 元；
// 否则选品会把「运费未知」误算成「包邮」，直接低估买入成本并算出虚高毛利。
func TestMarketShippingCents(t *testing.T) {
	// cases 保存运费文本形态及其期望的分值；wantOK 为 false 表示必须判定为无法解析。
	cases := []struct {
		// name 是当前运费形态的名称。
		name string
		// raw 是平台返回的原始运费文本。
		raw string
		// wantCents 是期望的分值；wantOK 为 false 时忽略。
		wantCents int64
		// wantOK 表示该形态是否应解析成功。
		wantOK bool
	}{
		{name: "prefix integer", raw: "运费 12 元", wantCents: 1200, wantOK: true},
		{name: "prefix no space", raw: "运费12", wantCents: 1200, wantOK: true},
		{name: "prefix decimal", raw: "运费 12.50", wantCents: 1250, wantOK: true},
		{name: "postage prefix", raw: "邮费8元", wantCents: 800, wantOK: true},
		{name: "express prefix", raw: "快递费 15", wantCents: 1500, wantOK: true},
		{name: "bare amount", raw: "12", wantCents: 1200, wantOK: true},
		{name: "free shipping text", raw: "包邮", wantCents: 0, wantOK: true},
		{name: "free postage text", raw: "免运费", wantCents: 0, wantOK: true},
		{name: "empty", raw: "", wantOK: false},
		{name: "blank", raw: "   ", wantOK: false},
		{name: "weight text", raw: "首重1kg 12元", wantOK: false},
		{name: "text only", raw: "运费面议", wantOK: false},
		{name: "prefix only", raw: "运费", wantOK: false},
		{name: "negative", raw: "运费 -5", wantOK: false},
		{name: "three decimals", raw: "运费 12.345", wantOK: false},
		{name: "trailing text", raw: "运费 12 元起", wantOK: false},
		{name: "range", raw: "运费 10-20", wantOK: false},
	}
	// testCase 是当前运费形态。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// cents、ok 是实际解析出的分值与是否成功。
			cents, ok := marketShippingCents(testCase.raw)
			if ok != testCase.wantOK || (ok && cents != testCase.wantCents) {
				t.Fatalf("marketShippingCents(%q)=(%d,%v) want (%d,%v)", testCase.raw, cents, ok, testCase.wantCents, testCase.wantOK)
			}
		})
	}
}

// TestMarketSearchExplicitFreeShippingForcesZeroShipping 验证显式包邮标记优先于运费文本：
// 平台同时给出包邮标记与运费金额时，运费金额必须为 0，否则选品会重复计入买入运费。
func TestMarketSearchExplicitFreeShippingForcesZeroShipping(t *testing.T) {
	// sources 是显式包邮且带运费文本的候选来源序列。
	sources := []map[string]any{{"isFreeShipping": true, "freight": "运费 12 元"}}
	// shippingText 是平台给出的运费文本。
	shippingText := marketFirstString(sources, "freight")
	// freeShipping 是包邮判定。
	freeShipping := marketFreeShipping(sources, shippingText)
	if !freeShipping {
		t.Fatal("显式包邮标记必须判定为包邮")
	}
	// shippingCents 是按归一化规则算出的运费金额；包邮时不得照搬文本里的金额。
	shippingCents := int64(0)
	if !freeShipping {
		// parsedCents、parsedOK 是运费文本解析出的金额与是否解析成功。
		if parsedCents, parsedOK := marketShippingCents(shippingText); parsedOK {
			shippingCents = parsedCents
		}
	}
	if shippingCents != 0 {
		t.Fatalf("包邮样本运费金额必须为 0，实际 %d", shippingCents)
	}
}

// TestMarketCount 覆盖热度与总量字段的解析分支，含万单位、数值类型与非法输入。
func TestMarketSearchCount(t *testing.T) {
	// cases 保存平台热度字段形态及其期望人数；wantOK 为 false 表示必须判定为无法解析。
	cases := []struct {
		// name 是当前形态的名称。
		name string
		// value 是平台返回的原始值。
		value any
		// wantCount 是期望的人数；wantOK 为 false 时忽略。
		wantCount int
		// wantOK 表示该形态是否应解析成功。
		wantOK bool
	}{
		{name: "string digits", value: "12", wantCount: 12, wantOK: true},
		{name: "float64", value: float64(12), wantCount: 12, wantOK: true},
		{name: "int", value: 7, wantCount: 7, wantOK: true},
		{name: "json number", value: json.Number("9"), wantCount: 9, wantOK: true},
		{name: "wan unit", value: "1.2万", wantCount: 12000, wantOK: true},
		{name: "zero", value: "0", wantCount: 0, wantOK: true},
		{name: "empty", value: "", wantOK: false},
		{name: "marketing text", value: "99人想要", wantOK: false},
		{name: "negative", value: "-3", wantOK: false},
		{name: "nil", value: nil, wantOK: false},
		{name: "bool", value: true, wantOK: false},
	}
	// testCase 是当前形态。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// count、ok 是实际解析出的人数与是否成功。
			count, ok := marketCount(testCase.value)
			if ok != testCase.wantOK || (ok && count != testCase.wantCount) {
				t.Fatalf("marketCount(%#v)=(%d,%v) want (%d,%v)", testCase.value, count, ok, testCase.wantCount, testCase.wantOK)
			}
		})
	}
}

// TestMarketValueTextKeepsDecimals 验证数值转文本时保留小数位，避免价格被截断成整数。
func TestMarketSearchValueTextKeepsDecimals(t *testing.T) {
	// cases 保存平台原始值及其期望文本。
	cases := []struct {
		// name 是当前形态的名称。
		name string
		// value 是平台返回的原始值。
		value any
		// want 是期望的可解析文本。
		want string
	}{
		{name: "string", value: "199.50", want: "199.50"},
		{name: "float keeps decimal", value: 199.5, want: "199.5"},
		{name: "float integer", value: float64(199), want: "199"},
		{name: "json number", value: json.Number("88.5"), want: "88.5"},
		{name: "int", value: 12, want: "12"},
		{name: "int64", value: int64(13), want: "13"},
		{name: "bool unsupported", value: true, want: ""},
		{name: "nil unsupported", value: nil, want: ""},
	}
	// testCase 是当前形态。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// got 是实际转换出的文本。
			if got := marketValueText(testCase.value); got != testCase.want {
				t.Fatalf("marketValueText(%#v)=%q want %q", testCase.value, got, testCase.want)
			}
		})
	}
}

// TestMarketSearchItemSources 覆盖候选来源展开顺序、嵌套缺失与候选取值回退。
func TestMarketSearchItemSources(t *testing.T) {
	// entry 是 PC 站搜索形状的嵌套条目，点击参数优先于外层条目。
	entry := map[string]any{
		"itemId": "outer-id",
		"title":  "外层标题",
		"data": map[string]any{
			"item": map[string]any{
				"main": map[string]any{
					"clickParam": map[string]any{"args": map[string]any{"item_id": "nested-id", "price": "10"}},
					"exContent":  map[string]any{"title": "扩展标题"},
				},
			},
		},
	}
	// sources 是展开后的候选来源序列。
	sources := marketItemSources(entry)
	if len(sources) == 0 || marketFirstString(sources, "itemId", "item_id") != "nested-id" {
		t.Fatalf("点击参数应优先于外层条目: %v", sources)
	}
	if marketFirstString(sources, "title") != "扩展标题" {
		t.Fatalf("扩展内容标题应优先: %v", marketFirstString(sources, "title"))
	}
	// flat 是没有任何嵌套结构的扁平条目，只能使用自身字段。
	flat := marketItemSources(map[string]any{"itemId": "flat-id", "price": "20"})
	if marketFirstString(flat, "itemId", "item_id") != "flat-id" {
		t.Fatalf("扁平条目应回退到自身字段: %v", flat)
	}
	// cents、ok 是扁平条目的价格解析结果。
	if cents, ok := marketFirstPriceCents(flat); !ok || cents != 2000 {
		t.Fatalf("扁平价格解析=%d %v", cents, ok)
	}
	// empty 是空条目，候选来源为空且取值为空。
	empty := marketItemSources(map[string]any{})
	if len(empty) != 0 || marketFirstString(empty, "itemId") != "" || marketFirstInt(empty, "wantNum") != 0 {
		t.Fatalf("空条目应返回空来源: %v", empty)
	}
	// emptyCents、emptyPriceOK 是空条目的价格解析结果，必须判定为无法解析。
	if emptyCents, emptyPriceOK := marketFirstPriceCents(empty); emptyPriceOK || emptyCents != 0 {
		t.Fatalf("空条目不应解析出价格: %d %v", emptyCents, emptyPriceOK)
	}
	if marketNestedMap(nil, "item") != nil {
		t.Fatal("nil 父节点应返回 nil")
	}
}

// TestMarketFreeShippingAndPaging 覆盖包邮判定与分页标志、总量读取的候选字段回退。
func TestMarketSearchFreeShippingAndPaging(t *testing.T) {
	// explicit 是平台显式包邮标记优先于运费文本的条目。
	if !marketFreeShipping([]map[string]any{{"isFreeShipping": true, "freight": "运费 12 元"}}, "运费 12 元") {
		t.Fatal("显式包邮标记应判定为包邮")
	}
	// textOnly 是只有运费文本包含包邮的条目。
	if !marketFreeShipping([]map[string]any{{}}, "包邮") {
		t.Fatal("运费文本包含包邮应判定为包邮")
	}
	// missing 是运费缺失的条目，不得推断为包邮。
	if marketFreeShipping([]map[string]any{{}}, "") {
		t.Fatal("运费缺失不得推断为包邮")
	}
	// falseFlag 是显式不包邮且文本不含包邮的条目。
	if marketFreeShipping([]map[string]any{{"isFreeShipping": false}}, "运费 12 元") {
		t.Fatal("显式非包邮且文本不含包邮不应判定为包邮")
	}
	// pagingCases 覆盖分页标志与总量的候选字段。
	pagingCases := []struct {
		// name 是当前分页形状的名称。
		name string
		// data 是平台返回的 data 对象。
		data map[string]any
		// wantHasMore 是期望的分页标志。
		wantHasMore bool
		// wantTotal 是期望的总量。
		wantTotal int
	}{
		{name: "nextPage", data: map[string]any{"nextPage": true, "totalCount": 12}, wantHasMore: true, wantTotal: 12},
		{name: "hasMore string", data: map[string]any{"hasMore": "true", "total": "34"}, wantHasMore: true, wantTotal: 34},
		{name: "hasNextPage", data: map[string]any{"hasNextPage": 1, "totalNum": 5}, wantHasMore: true, wantTotal: 5},
		{name: "hasNext", data: map[string]any{"hasNext": "1", "resultCount": 7}, wantHasMore: true, wantTotal: 7},
		{name: "missing", data: map[string]any{}, wantHasMore: false, wantTotal: 0},
		{name: "unknown shapes", data: map[string]any{"nextPage": "maybe", "totalCount": "很多"}, wantHasMore: false, wantTotal: 0},
	}
	// testCase 是当前分页形状。
	for _, testCase := range pagingCases {
		t.Run(testCase.name, func(t *testing.T) {
			// hasMore、total 是实际读取到的分页标志与总量。
			hasMore, total := marketSearchHasMore(testCase.data), marketSearchTotalCount(testCase.data)
			if hasMore != testCase.wantHasMore || total != testCase.wantTotal {
				t.Fatalf("hasMore=%v total=%d want %v %d", hasMore, total, testCase.wantHasMore, testCase.wantTotal)
			}
		})
	}
}

// TestMarketSearchTotalCountProvided 验证「平台是否真的给出了命中总数」的判据与总量解析严格同源。
// 两个函数必须共用同一份候选字段列表与同一个解析器：判据只要有一处不一致，
// 就会出现「provided=true 但 count=0」或「provided=false 但 count 有值」这种自相矛盾的状态，
// 让展示层把协议字段缺失误读成「平台命中 0 条」。
func TestMarketSearchTotalCountProvided(t *testing.T) {
	// cases 覆盖平台可能出现的总量字段形态；wantProvided 是期望的「平台是否给出总量」。
	cases := []struct {
		// name 是当前形态的名称。
		name string
		// data 是平台返回的 data 对象。
		data map[string]any
		// wantProvided 是期望的「平台是否真的给出了总量」。
		wantProvided bool
		// wantTotal 是期望解析出的总量。
		wantTotal int
	}{
		{name: "整数零", data: map[string]any{"totalCount": 0}, wantProvided: true, wantTotal: 0},
		{name: "字符串零", data: map[string]any{"totalCount": "0"}, wantProvided: true, wantTotal: 0},
		{name: "整数有值", data: map[string]any{"totalCount": 128}, wantProvided: true, wantTotal: 128},
		{name: "total 字段", data: map[string]any{"total": "34"}, wantProvided: true, wantTotal: 34},
		{name: "totalNum 字段", data: map[string]any{"totalNum": 5}, wantProvided: true, wantTotal: 5},
		{name: "resultCount 字段", data: map[string]any{"resultCount": 7}, wantProvided: true, wantTotal: 7},
		{name: "万单位", data: map[string]any{"totalCount": "1.2万"}, wantProvided: true, wantTotal: 12000},
		{name: "字段全部缺失", data: map[string]any{}, wantProvided: false, wantTotal: 0},
		{name: "无法解析", data: map[string]any{"totalCount": "很多"}, wantProvided: false, wantTotal: 0},
		{name: "负数不可解析", data: map[string]any{"totalCount": -3}, wantProvided: false, wantTotal: 0},
		{name: "空串不可解析", data: map[string]any{"totalCount": ""}, wantProvided: false, wantTotal: 0},
		{name: "null 不可解析", data: map[string]any{"totalCount": nil}, wantProvided: false, wantTotal: 0},
		{name: "首个候选不可解析但后续可解析", data: map[string]any{"totalCount": "很多", "total": 9}, wantProvided: true, wantTotal: 9},
	}
	// testCase 是当前形态。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// provided、total 是实际判定的「是否给出总量」与解析出的总量。
			provided, total := marketSearchTotalCountProvided(testCase.data), marketSearchTotalCount(testCase.data)
			if provided != testCase.wantProvided || total != testCase.wantTotal {
				t.Fatalf("provided=%v total=%d want %v %d", provided, total, testCase.wantProvided, testCase.wantTotal)
			}
			// 同源铁律：provided 为 true 时必须真的解析出了非负整数，
			// provided 为 false 时总量必须恰好是 0（否则展示层会把「未提供」渲染成「命中 0 条」）。
			if provided && total < 0 {
				t.Fatalf("provided 为 true 时总量必须非负，实际=%d", total)
			}
			if !provided && total != 0 {
				t.Fatalf("provided 为 false 时总量必须为 0，实际=%d", total)
			}
		})
	}
}

// TestMarketSearchPageCarriesTotalCountProvided 验证搜索结果页把「平台是否给出总量」随页带出。
// 缺失该字段会让适配器与应用层只能读到 totalCount=0，从而把协议字段缺失误判成平台确实说命中 0 条。
func TestMarketSearchPageCarriesTotalCountProvided(t *testing.T) {
	// cases 覆盖平台给出总量与未给出总量两种形态。
	cases := []struct {
		// name 是当前形态的名称。
		name string
		// body 是本地服务返回的合成响应正文。
		body string
		// wantProvided 是期望的「平台是否真的给出了总量」。
		wantProvided bool
		// wantTotal 是期望解析出的总量。
		wantTotal int
	}{
		{name: "平台给出零", body: `{"ret":["SUCCESS::调用成功"],"data":{"cardList":[],"totalCount":0}}`, wantProvided: true, wantTotal: 0},
		{name: "平台给出有值", body: `{"ret":["SUCCESS::调用成功"],"data":{"resultList":[],"totalCount":128}}`, wantProvided: true, wantTotal: 128},
		{name: "平台未提供", body: `{"ret":["SUCCESS::调用成功"],"data":{"resultList":[]}}`, wantProvided: false, wantTotal: 0},
		{name: "平台给了无法解析的值", body: `{"ret":["SUCCESS::调用成功"],"data":{"resultList":[],"totalCount":"很多"}}`, wantProvided: false, wantTotal: 0},
	}
	// testCase 是当前形态。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// requests 和 client 分别是请求计数器与被测客户端。
			requests, client := startMarketSearchServer(t, testCase.body)
			// page、err 保存本次搜索的解析结果与失败原因。
			page, err := client.SearchMarketItems(context.Background(), "_m_h5_tk=token_1", "麦克风", 1)
			if err != nil || page == nil {
				t.Fatalf("搜索必须成功: page=%+v err=%v", page, err)
			}
			if page.TotalCountProvided != testCase.wantProvided || page.TotalCount != testCase.wantTotal {
				t.Fatalf("provided=%v total=%d want %v %d", page.TotalCountProvided, page.TotalCount, testCase.wantProvided, testCase.wantTotal)
			}
			if requests.Load() != 1 {
				t.Fatalf("一次搜索必须只发出一次平台请求，实际=%d", requests.Load())
			}
		})
	}
}
