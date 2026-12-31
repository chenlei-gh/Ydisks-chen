package mtop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"xianyu-go/internal/xianyu/protocol"
)

// itemDetailTestCookies 是商品详情单测使用的最小签名凭证：unb 供节拍器取账号键与令牌刷新，_m_h5_tk 供本地签名。
const itemDetailTestCookies = "unb=123; _m_h5_tk=token_1;"

// itemDetailTestCookiesWithoutToken 是刻意缺少签名令牌的凭证，用于验证请求在本地被拦下且平台零请求。
const itemDetailTestCookiesWithoutToken = "unb=123;"

// itemDetailTestCookiesWithoutUnb 是既无签名令牌也无 unb 的凭证，用于让令牌刷新在本地失败而不触网。
const itemDetailTestCookiesWithoutUnb = "secret=1;"

// itemDetailTestItemID 是成功用例使用的商品标识；含空格与 & 以验证来源页与载荷的转义。
const itemDetailTestItemID = "item 1&2"

// itemDetailTestSuccessBody 是携带完整字段（多规格 SKU、好评率、售后）的合成详情响应。
// 主价与好评率刻意用浮点数，验证解析保留小数而不被整数截断；sellerId 用字符串验证大标识不被截断。
const itemDetailTestSuccessBody = `{"ret":["SUCCESS::调用成功"],"data":{` +
	`"itemDO":{"itemId":"item 1&2","title":"全新机械键盘","soldPrice":199.5,"quantity":5,"itemStatus":"0",` +
	`"desc":"九成新，功能正常","isMultiSpec":true,"skuList":[` +
	`{"skuId":"sku-1","properties":[{"name":"颜色","value":"黑色"},{"name":"轴体","value":"红轴"}],"soldPrice":"199.50","quantity":3},` +
	`{"skuId":"sku-2","specText":"颜色:白色;轴体:茶轴","soldPrice":"219","quantity":2}]},` +
	`"sellerDO":{"sellerId":"2208123456789","nick":"数码小铺","goodRate":98.5},` +
	`"afterSalesDO":{"text":"支持七天无理由退货"}}}`

// newItemDetailTestClient 构造商品详情端点指向本地替身服务的客户端，并把端点临时指向该服务。
// 测试注入 HTTPClient 是允许的：TestProductionNeverInjectsHTTPClient 只扫描生产路径。
// 用例结束后通过 t.Cleanup 恢复官方端点，避免替身地址泄漏到其他用例。
func newItemDetailTestClient(t *testing.T, server *httptest.Server) *ClientImpl {
	// original 是替换前的官方端点，清理回调负责恢复它。
	original := itemDetailEndpoint
	itemDetailEndpoint = server.URL
	t.Cleanup(func() { itemDetailEndpoint = original })
	// client 是带丢弃日志器的本地客户端，失败诊断不会进入测试输出。
	return &ClientImpl{HTTPClient: server.Client(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// newItemDetailMemoryClient 构造只走内存传输的商品详情客户端，用于不经网络地验证传输、读取与取消分支。
// 端点使用固定占位地址并注册清理回调，请求不会离开进程。
func newItemDetailMemoryClient(t *testing.T, transport http.RoundTripper) *ClientImpl {
	// original 是替换前的官方端点，清理回调负责恢复它。
	original := itemDetailEndpoint
	itemDetailEndpoint = "https://itemdetail.invalid/h5/mtop.taobao.idle.pc.detail/1.0/"
	t.Cleanup(func() { itemDetailEndpoint = original })
	// client 是只走内存传输的商品详情客户端。
	return &ClientImpl{HTTPClient: &http.Client{Transport: transport}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// startItemDetailServer 启动原样返回固定正文的本地替身服务，并返回请求计数器与被测客户端。
func startItemDetailServer(t *testing.T, body string) (*atomic.Int32, *ClientImpl) {
	// requests 统计平台请求次数，用于断言不重试以及参数校验不发请求。
	requests := &atomic.Int32{}
	// server 是原样返回合成响应正文的本地服务。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(responseWriter, body)
	}))
	t.Cleanup(server.Close)
	// client 是端点指向本地服务的商品详情客户端。
	return requests, newItemDetailTestClient(t, server)
}

// TestItemDetailParsesFullFieldsAndRequestContract 验证成功路径只发一次平台请求，逐项核对请求契约，
// 并完整解析标题、主价与区间、多规格 SKU、库存、在售状态、卖家昵称/标识/好评率与售后说明。
func TestItemDetailParsesFullFieldsAndRequestContract(t *testing.T) {
	// requests 统计详情端点收到的请求次数，用于证明一次核验只对应一次平台请求。
	var requests atomic.Int32
	// gotMethod、gotCookieHeader、gotData、gotReferer、gotOrigin 保存服务端观察到的请求事实。
	var gotMethod, gotCookieHeader, gotData, gotReferer, gotOrigin string
	// gotQuery 保存服务端观察到的网关查询参数。
	var gotQuery url.Values
	// server 是断言请求契约并返回完整字段响应的本地替身服务。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		gotMethod = request.Method
		gotQuery = request.URL.Query()
		gotCookieHeader = request.Header.Get("Cookie")
		gotReferer = request.Referer()
		gotOrigin = request.Header.Get("Origin")
		// parseErr 表示表单正文能否解析；解析失败时后续签名核对没有意义。
		if parseErr := request.ParseForm(); parseErr != nil {
			t.Errorf("解析商品详情表单失败: %v", parseErr)
			return
		}
		gotData = request.PostForm.Get("data")
		_, _ = io.WriteString(responseWriter, itemDetailTestSuccessBody)
	}))
	defer server.Close()

	// client 是详情端点指向本地替身服务的客户端。
	client := newItemDetailTestClient(t, server)
	// result、err 分别是详情结果与失败原因。
	result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookies, itemDetailTestItemID)
	if err != nil {
		t.Fatalf("商品详情成功路径不应报错: %v", err)
	}
	if result == nil {
		t.Fatal("商品详情成功必须返回结果")
	}
	if requests.Load() != 1 {
		t.Fatalf("一次核验必须只对应一次平台请求: %d", requests.Load())
	}
	if gotMethod != http.MethodPost {
		t.Fatalf("商品详情必须是 POST: %q", gotMethod)
	}
	// expectedQuery 逐项列出商品详情请求必须携带的网关参数及其取值。
	expectedQuery := map[string]string{
		"jsv":           "2.7.2",
		"appKey":        protocol.SignAppKey,
		"v":             itemDetailVersion,
		"type":          "originaljson",
		"accountSite":   "xianyu",
		"dataType":      "json",
		"timeout":       "20000",
		"api":           itemDetailAPIName,
		"sessionOption": "AutoLoginOnly",
		"spm_cnt":       itemDetailSPMCnt,
	}
	// name、want 遍历期望的查询参数。
	for name, want := range expectedQuery {
		// got 是服务端实际收到的该参数取值。
		if got := gotQuery.Get(name); got != want {
			t.Errorf("查询参数 %s=%q，期望 %q", name, got, want)
		}
	}
	// 历史实测的 pc.detail 请求不携带 spm_pre 与 log_id，出现即说明照搬了其他端点的多余参数。
	if gotQuery.Get("spm_pre") != "" || gotQuery.Get("log_id") != "" {
		t.Fatalf("pc.detail 不得携带 spm_pre/log_id: %s", gotQuery.Encode())
	}
	if gotQuery.Get("t") == "" || gotQuery.Get("sign") == "" {
		t.Fatalf("时间戳与签名不能为空: t=%q sign=%q", gotQuery.Get("t"), gotQuery.Get("sign"))
	}
	// payload 是服务端实际收到的载荷；它必须能被平台解析成只含 itemId 的 JSON 对象。
	var payload map[string]any
	// decodeErr 表示载荷是否为合法 JSON。
	if decodeErr := json.Unmarshal([]byte(gotData), &payload); decodeErr != nil {
		t.Fatalf("请求载荷必须是合法 JSON: %v（载荷=%q）", decodeErr, gotData)
	}
	if len(payload) != 1 {
		t.Fatalf("请求载荷只能携带一个业务字段: %+v", payload)
	}
	// payloadItemID、isString 是平台从载荷中取到的商品标识及其是否为字符串；必须与传入原值逐字符相同。
	payloadItemID, isString := payload["itemId"].(string)
	if !isString || payloadItemID != itemDetailTestItemID {
		t.Fatalf("载荷商品标识=%+v，期望 %q", payload["itemId"], itemDetailTestItemID)
	}
	// expectedSign 是按服务端观察到的时间戳、签名令牌与实际载荷重新计算的签名；两者必须逐字节一致。
	expectedSign := protocol.GenerateSign(gotQuery.Get("t"), protocol.SignToken(gotCookieHeader), gotData)
	if gotQuery.Get("sign") != expectedSign {
		t.Fatalf("签名=%q，期望 %q", gotQuery.Get("sign"), expectedSign)
	}
	if gotReferer != "https://www.goofish.com/item?id=item+1%262" {
		t.Fatalf("Referer=%q，必须是商品详情页", gotReferer)
	}
	if gotOrigin != "https://www.goofish.com" {
		t.Fatalf("Origin=%q，必须与商品详情页同源", gotOrigin)
	}

	// 逐字段核对解析结果。
	if result.ItemID != itemDetailTestItemID || result.Title != "全新机械键盘" || result.Description != "九成新，功能正常" {
		t.Fatalf("基础字段=%+v", result)
	}
	if result.AfterSalesText != "支持七天无理由退货" {
		t.Fatalf("售后说明=%q", result.AfterSalesText)
	}
	if result.PriceText != "199.5" || result.PriceCents != 19950 {
		t.Fatalf("主价必须保留小数: text=%q cents=%d", result.PriceText, result.PriceCents)
	}
	if result.MinPriceCents != 19950 || result.MaxPriceCents != 21900 {
		t.Fatalf("价格区间必须取规格最低/最高价: min=%d max=%d", result.MinPriceCents, result.MaxPriceCents)
	}
	if !result.MultiSpec || len(result.SKUs) != 2 {
		t.Fatalf("多规格判定与 SKU 数量=%v/%d", result.MultiSpec, len(result.SKUs))
	}
	// firstSKU 是数组型规格属性的样本；第二规格是直接文本型样本。
	firstSKU := result.SKUs[0]
	if firstSKU.SKUID != "sku-1" || firstSKU.SpecText != "颜色:黑色;轴体:红轴" || firstSKU.PriceCents != 19950 || firstSKU.Quantity != 3 {
		t.Fatalf("firstSKU=%+v", firstSKU)
	}
	// secondSKU 是直接规格文本的样本。
	if secondSKU := result.SKUs[1]; secondSKU.SKUID != "sku-2" || secondSKU.SpecText != "颜色:白色;轴体:茶轴" || secondSKU.PriceCents != 21900 || secondSKU.Quantity != 2 {
		t.Fatalf("secondSKU=%+v", secondSKU)
	}
	if result.Quantity != 5 || result.ItemStatus != "0" || !result.OnSale {
		t.Fatalf("库存/状态/在售=%d/%q/%v", result.Quantity, result.ItemStatus, result.OnSale)
	}
	if result.SellerID != "2208123456789" || result.SellerNick != "数码小铺" || result.SellerGoodRate != "98.5" {
		t.Fatalf("卖家字段=%q/%q/%q", result.SellerID, result.SellerNick, result.SellerGoodRate)
	}
	if result.UpdatedCookies != itemDetailTestCookies {
		t.Fatalf("响应未下发 Set-Cookie 时凭证应保持原样: %q", result.UpdatedCookies)
	}
}

// TestItemDetailToleratesMissingOptionalFields 验证平台省略可选字段时保持零值而不是报错，
// 覆盖空 data、仅最小 itemDO、无卖家对象与无 SKU 四种形态。
func TestItemDetailToleratesMissingOptionalFields(t *testing.T) {
	// cases 保存每种缺失形态的名称、响应正文与关键期望。
	cases := []struct {
		// name 是形态名称，用于失败信息。
		name string
		// body 是本地服务返回的合成响应正文。
		body string
		// wantTitle 是期望解析出的标题。
		wantTitle string
		// wantPriceCents 是期望的主价金额。
		wantPriceCents int64
		// wantSKUCount 是期望的规格数量。
		wantSKUCount int
		// wantSellerID 是期望的卖家标识。
		wantSellerID string
	}{
		{name: "空data", body: `{"ret":["SUCCESS::调用成功"],"data":{}}`, wantTitle: "", wantPriceCents: 0, wantSKUCount: 0, wantSellerID: ""},
		{name: "仅最小itemDO", body: `{"ret":["SUCCESS::调用成功"],"data":{"itemDO":{"title":"仅标题"}}}`, wantTitle: "仅标题", wantPriceCents: 0, wantSKUCount: 0, wantSellerID: ""},
		{name: "无卖家对象", body: `{"ret":["SUCCESS::调用成功"],"data":{"itemDO":{"title":"x","soldPrice":"10"}}}`, wantTitle: "x", wantPriceCents: 1000, wantSKUCount: 0, wantSellerID: ""},
		{name: "无SKU", body: `{"ret":["SUCCESS::调用成功"],"data":{"itemDO":{"title":"x","soldPrice":"10","quantity":2}}}`, wantTitle: "x", wantPriceCents: 1000, wantSKUCount: 0, wantSellerID: ""},
	}
	// current 遍历每种缺失形态。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// requests、client 是返回当前形态正文的本地服务请求计数与客户端。
			requests, client := startItemDetailServer(t, current.body)
			// result、err 分别是详情结果与失败原因。
			result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookies, "item-1")
			if err != nil || result == nil {
				t.Fatalf("可选字段缺失必须容错成功: result=%+v err=%v", result, err)
			}
			if requests.Load() != 1 {
				t.Fatalf("一次核验只发一次请求: %d", requests.Load())
			}
			if result.Title != current.wantTitle || result.PriceCents != current.wantPriceCents || len(result.SKUs) != current.wantSKUCount || result.SellerID != current.wantSellerID {
				t.Fatalf("解析=%+v，期望 title=%q cents=%d skus=%d seller=%q", result, current.wantTitle, current.wantPriceCents, current.wantSKUCount, current.wantSellerID)
			}
			// 平台未回传 itemId 时必须回落为请求标识；缺失在售事实时 OnSale 必须为 false（无法确认）。
			if result.ItemID != "item-1" || result.OnSale || result.MultiSpec {
				t.Fatalf("回落标识/在售/多规格=%q/%v/%v", result.ItemID, result.OnSale, result.MultiSpec)
			}
			// 无 SKU 时价格区间必须回落到主价。
			if result.MinPriceCents != current.wantPriceCents || result.MaxPriceCents != current.wantPriceCents {
				t.Fatalf("无规格价时区间必须等于主价: min=%d max=%d", result.MinPriceCents, result.MaxPriceCents)
			}
		})
	}
}

// TestItemDetailRejectsBlankItemIDWithoutRequest 验证商品标识为空或全空白时在本地拒绝：
// 平台零请求，错误包装 ErrItemDetailInvalidItemID，且不得被误判成风控或令牌过期。
func TestItemDetailRejectsBlankItemIDWithoutRequest(t *testing.T) {
	// requests、client 是本地服务请求计数与客户端；任何请求都会让用例失败。
	requests, client := startItemDetailServer(t, itemDetailTestSuccessBody)
	// itemIDs 遍历空串与全空白两种无效标识。
	for _, itemID := range []string{"", "   "} {
		// result、err 分别是详情结果与失败原因。
		result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookies, itemID)
		if result != nil || !errors.Is(err, ErrItemDetailInvalidItemID) {
			t.Fatalf("无效标识必须返回参数无效哨兵: itemID=%q result=%+v err=%v", itemID, result, err)
		}
		if IsMTopTokenExpiredErr(err) || IsRiskVerificationErr(err) {
			t.Fatalf("参数无效不得被误判成令牌过期或风控: %v", err)
		}
	}
	if requests.Load() != 0 {
		t.Fatalf("参数无效必须零平台请求: %d", requests.Load())
	}
}

// TestItemDetailRetriesAfterTokenRotation 验证签名令牌过期且响应下发新令牌时，凭轮换令牌重试成功：
// 两次详情请求、零次令牌端点访问。
func TestItemDetailRetriesAfterTokenRotation(t *testing.T) {
	// requests 统计详情端点收到的请求次数。
	var requests atomic.Int32
	// server 首轮返回令牌过期并下发轮换令牌，次轮返回成功。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		// current 是本轮请求序号。
		current := requests.Add(1)
		if current == 1 {
			http.SetCookie(responseWriter, &http.Cookie{Name: "_m_h5_tk", Value: "rotated_1"})
			_, _ = io.WriteString(responseWriter, `{"ret":["FAIL_SYS_TOKEN_EXPIRED::令牌过期"],"data":{}}`)
			return
		}
		_, _ = io.WriteString(responseWriter, itemDetailTestSuccessBody)
	}))
	defer server.Close()
	// client 是详情端点指向本地服务的客户端；令牌端点刻意指向不存在地址，任何访问都会让用例失败。
	client := newItemDetailTestClient(t, server)
	client.TokenURL = "https://token.invalid/h5/mtop.taobao.idlemessage.pc.login.token/1.0/"
	// result、err 分别是详情结果与失败原因。
	result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookies, "item-1")
	if err != nil || result == nil {
		t.Fatalf("令牌轮换后重试必须成功: result=%+v err=%v", result, err)
	}
	if requests.Load() != 2 {
		t.Fatalf("令牌轮换重试必须恰好两次详情请求: %d", requests.Load())
	}
	if !strings.Contains(result.UpdatedCookies, "rotated_1") {
		t.Fatalf("结果凭证必须包含轮换后的令牌: %q", result.UpdatedCookies)
	}
}

// TestItemDetailRefreshesTokenWhenNotRotated 验证令牌过期但响应未下发新令牌时主动刷新一次再重试成功：
// 两次详情请求、一次令牌端点访问。
func TestItemDetailRefreshesTokenWhenNotRotated(t *testing.T) {
	// detailRequests 统计详情端点收到的请求次数。
	var detailRequests atomic.Int32
	// detailServer 首轮返回令牌过期且不下发 Set-Cookie，次轮返回成功。
	detailServer := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		// current 是本轮详情请求序号。
		current := detailRequests.Add(1)
		if current == 1 {
			_, _ = io.WriteString(responseWriter, `{"ret":["FAIL_SYS_TOKEN_EXPIRED::令牌过期"],"data":{}}`)
			return
		}
		_, _ = io.WriteString(responseWriter, itemDetailTestSuccessBody)
	}))
	defer detailServer.Close()
	// tokenRequests 统计令牌端点收到的请求次数。
	var tokenRequests atomic.Int32
	// tokenServer 返回刷新成功信封并下发新签名令牌。
	tokenServer := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		tokenRequests.Add(1)
		http.SetCookie(responseWriter, &http.Cookie{Name: "_m_h5_tk", Value: "fresh_9"})
		_, _ = io.WriteString(responseWriter, `{"ret":["SUCCESS::调用成功"],"data":{"accessToken":"tk","accessTokenExpiredTime":123}}`)
	}))
	defer tokenServer.Close()
	// client 是详情端点指向本地服务、令牌端点指向刷新服务的客户端。
	client := newItemDetailTestClient(t, detailServer)
	client.TokenURL = tokenServer.URL
	// result、err 分别是详情结果与失败原因。
	result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookies, "item-1")
	if err != nil || result == nil {
		t.Fatalf("主动刷新后重试必须成功: result=%+v err=%v", result, err)
	}
	if detailRequests.Load() != 2 || tokenRequests.Load() != 1 {
		t.Fatalf("必须两次详情一次令牌刷新: detail=%d token=%d", detailRequests.Load(), tokenRequests.Load())
	}
	if !strings.Contains(result.UpdatedCookies, "fresh_9") {
		t.Fatalf("结果凭证必须包含刷新后的令牌: %q", result.UpdatedCookies)
	}
}

// TestItemDetailStopsAfterTokenRetryLimit 验证令牌恢复轮次耗尽后立即返回：
// 恰好等于上限次数的详情请求，保留令牌过期分类，且不访问令牌端点（每轮都已轮换）。
func TestItemDetailStopsAfterTokenRetryLimit(t *testing.T) {
	// requests 统计详情端点收到的请求次数，同时为每轮生成互不相同的轮换令牌。
	var requests atomic.Int32
	// server 每轮都返回令牌过期并下发新的签名令牌，使客户端判定令牌已变化而不去访问令牌端点。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		// current 是本轮请求序号，用于生成与上一轮不同的轮换令牌。
		current := requests.Add(1)
		http.SetCookie(responseWriter, &http.Cookie{Name: "_m_h5_tk", Value: "rotated_" + strconv.Itoa(int(current))})
		_, _ = io.WriteString(responseWriter, `{"ret":["FAIL_SYS_TOKEN_EXPIRED::令牌过期"],"data":{}}`)
	}))
	defer server.Close()
	// client 是详情端点指向本地服务的客户端；令牌端点刻意指向不存在地址，任何访问都会让用例失败。
	client := newItemDetailTestClient(t, server)
	client.TokenURL = "https://token.invalid/h5/mtop.taobao.idlemessage.pc.login.token/1.0/"
	// result、err 分别是详情结果与失败原因。
	result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookies, "item-1")
	if result != nil || err == nil {
		t.Fatalf("令牌恢复轮次耗尽必须报错: result=%+v err=%v", result, err)
	}
	if !IsMTopTokenExpiredErr(err) {
		t.Fatalf("耗尽错误必须保留令牌过期分类: %v", err)
	}
	if requests.Load() != int32(itemDetailMaxAttempts) {
		t.Fatalf("平台请求次数必须等于轮次上限: %d", requests.Load())
	}
}

// TestItemDetailStopsOnRiskVerification 验证风控立即返回且不重试：继续请求只会放大风控。
func TestItemDetailStopsOnRiskVerification(t *testing.T) {
	// requests、client 是返回风控 ret 的本地服务请求计数与客户端。
	requests, client := startItemDetailServer(t, `{"ret":["FAIL_SYS_USER_VALIDATE::RGV587"],"data":{}}`)
	// result、err 分别是详情结果与失败原因。
	result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookies, "item-1")
	if result != nil || !IsRiskVerificationErr(err) {
		t.Fatalf("风控必须立即返回可识别错误: result=%+v err=%v", result, err)
	}
	// kind、ok 是错误链中解析出的 MTOP 分类及其存在性。
	if kind, ok := MTopErrorKindOf(err); !ok || kind != MTopErrorRiskVerification {
		t.Fatalf("分类=%q ok=%v，期望风控", kind, ok)
	}
	if requests.Load() != 1 {
		t.Fatalf("风控不得重试: %d", requests.Load())
	}
}

// TestItemDetailStopsOnSessionExpiry 验证登录会话失效立即返回且不重试：必须转入账号级恢复而不是再发请求。
func TestItemDetailStopsOnSessionExpiry(t *testing.T) {
	// requests、client 是返回会话失效 ret 的本地服务请求计数与客户端。
	requests, client := startItemDetailServer(t, `{"ret":["FAIL_SYS_SESSION_EXPIRED::Session过期"],"data":{}}`)
	// result、err 分别是详情结果与失败原因。
	result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookies, "item-1")
	if result != nil || !IsSessionExpiredErr(err) {
		t.Fatalf("会话失效必须立即返回可识别错误: result=%+v err=%v", result, err)
	}
	// kind、ok 是错误链中解析出的 MTOP 分类及其存在性。
	if kind, ok := MTopErrorKindOf(err); !ok || kind != MTopErrorSessionExpired {
		t.Fatalf("分类=%q ok=%v，期望会话失效", kind, ok)
	}
	if requests.Load() != 1 {
		t.Fatalf("会话失效不得重试: %d", requests.Load())
	}
}

// TestItemDetailClassifiesUpstreamFailures 验证上游畸形与业务失败可区分且不重试：
// 非 JSON 与 ret 成功但 data 为 null 归解析类，FAIL_BIZ 归业务类，非 2xx 归 HTTP 类。
func TestItemDetailClassifiesUpstreamFailures(t *testing.T) {
	// cases 保存每种上游失败形态的名称、是否非 2xx、响应正文与期望分类。
	cases := []struct {
		// name 是形态名称，用于失败信息。
		name string
		// status 是本地服务返回的 HTTP 状态码。
		status int
		// body 是响应正文。
		body string
		// kind 是期望的 MTOP 失败分类。
		kind MTopErrorKind
	}{
		{name: "非JSON", status: http.StatusOK, body: `{invalid`, kind: MTopErrorDecode},
		{name: "ret成功但data为null", status: http.StatusOK, body: `{"ret":["SUCCESS::调用成功"],"data":null}`, kind: MTopErrorDecode},
		{name: "业务拒绝", status: http.StatusOK, body: `{"ret":["FAIL_BIZ_ITEM_NOT_FOUND::商品不存在"],"data":{}}`, kind: MTopErrorBusiness},
		{name: "HTTP状态异常", status: http.StatusInternalServerError, body: `{"ret":["FAIL_SYS_ILLEGAL_ACCESS::拒绝"],"data":{}}`, kind: MTopErrorHTTP},
	}
	// current 遍历每种上游失败形态。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// requests 统计详情端点收到的请求次数。
			var requests atomic.Int32
			// server 按当前形态返回状态码与正文。
			server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				responseWriter.WriteHeader(current.status)
				_, _ = io.WriteString(responseWriter, current.body)
			}))
			defer server.Close()
			// client 是详情端点指向本地服务的客户端。
			client := newItemDetailTestClient(t, server)
			// result、err 分别是详情结果与失败原因。
			result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookies, "item-1")
			if result != nil || err == nil {
				t.Fatalf("必须报错: result=%+v err=%v", result, err)
			}
			// kind、ok 是错误链中解析出的 MTOP 分类及其存在性。
			kind, ok := MTopErrorKindOf(err)
			if !ok || kind != current.kind {
				t.Fatalf("分类=%q ok=%v，期望 %q", kind, ok, current.kind)
			}
			if requests.Load() != 1 {
				t.Fatalf("上游失败不得重试: %d", requests.Load())
			}
		})
	}
}

// TestItemDetailMergesSetCookieIntoUpdatedCookies 验证响应 Set-Cookie 被合并回传 UpdatedCookies，
// 且新增普通 Cookie 与轮换令牌都保留在结果凭证中。
func TestItemDetailMergesSetCookieIntoUpdatedCookies(t *testing.T) {
	// server 返回成功信封并下发新的普通 Cookie 与轮换签名令牌。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		http.SetCookie(responseWriter, &http.Cookie{Name: "tracknick", Value: "merged_nick"})
		http.SetCookie(responseWriter, &http.Cookie{Name: "_m_h5_tk", Value: "merged_token_9"})
		_, _ = io.WriteString(responseWriter, `{"ret":["SUCCESS::调用成功"],"data":{"itemDO":{"title":"x"}}}`)
	}))
	defer server.Close()
	// client 是详情端点指向本地服务的客户端。
	client := newItemDetailTestClient(t, server)
	// result、err 分别是详情结果与失败原因。
	result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookies, "item-1")
	if err != nil || result == nil {
		t.Fatalf("成功路径不应报错: result=%+v err=%v", result, err)
	}
	if !strings.Contains(result.UpdatedCookies, "tracknick=merged_nick") || !strings.Contains(result.UpdatedCookies, "_m_h5_tk=merged_token_9") {
		t.Fatalf("UpdatedCookies 必须合并 Set-Cookie: %q", result.UpdatedCookies)
	}
	if !strings.Contains(result.UpdatedCookies, "unb=123") {
		t.Fatalf("UpdatedCookies 必须保留原有 unb: %q", result.UpdatedCookies)
	}
}

// TestItemDetailStopsWhenContextCanceled 验证上下文取消的两条路径：
// 预先取消时零平台请求，重试等待中取消时只发一次请求，均返回可判定的取消错误。
func TestItemDetailStopsWhenContextCanceled(t *testing.T) {
	t.Run("预先取消", func(t *testing.T) {
		// requests、client 是本地服务请求计数与客户端。
		requests, client := startItemDetailServer(t, itemDetailTestSuccessBody)
		// ctx、cancel 是已取消的上下文；请求在发出前即失败。
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		// result、err 分别是详情结果与失败原因。
		result, err := client.FetchItemDetail(ctx, itemDetailTestCookies, "item-1")
		if result != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("预先取消必须返回取消错误: result=%+v err=%v", result, err)
		}
		if requests.Load() != 0 {
			t.Fatalf("预先取消必须零平台请求: %d", requests.Load())
		}
	})
	t.Run("重试等待中取消", func(t *testing.T) {
		// ctx、cancel 是可取消的请求上下文；取消在响应返回前生效，重试间隔必须立即失败。
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		// requests 统计内存传输发出的请求次数。
		var requests atomic.Int32
		// client 是只走内存传输的客户端；响应下发新签名令牌后立即取消上下文。
		client := newItemDetailMemoryClient(t, roundTripFunc(func(request *http.Request) (*http.Response, error) {
			requests.Add(1)
			// header 承载轮换后的签名令牌 Cookie，使客户端判定令牌已变化并进入重试间隔。
			header := make(http.Header)
			header.Add("Set-Cookie", "_m_h5_tk=fresh_2; Path=/")
			// 取消必须发生在响应返回之前，重试间隔才会立即失败。
			cancel()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     header,
				Body:       io.NopCloser(strings.NewReader(`{"ret":["FAIL_SYS_TOKEN_EXPIRED::令牌过期"],"data":{}}`)),
				Request:    request,
			}, nil
		}))
		// result、err 分别是详情结果与失败原因。
		result, err := client.FetchItemDetail(ctx, itemDetailTestCookies, "item-1")
		if result != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("重试间隔被取消必须返回取消错误: result=%+v err=%v", result, err)
		}
		if requests.Load() != 1 {
			t.Fatalf("取消后不得发起第二次平台请求: %d", requests.Load())
		}
	})
}

// TestItemDetailErrorDoesNotLeakCredentials 验证失败错误文本不含 Cookie/Token 明文：
// 用独特标记值断言凭证不会进入错误链文本。
func TestItemDetailErrorDoesNotLeakCredentials(t *testing.T) {
	// secretCookies 是带独特标记的凭证；任何标记出现在错误文本都说明泄露。
	secretCookies := "unb=123; _m_h5_tk=SECRETOKEN_1; secretcookie=LEAKMARK;"
	// requests、client 是返回非 JSON 正文的本地服务请求计数与客户端，用于触发解析类失败。
	requests, client := startItemDetailServer(t, `{invalid`)
	// result、err 分别是详情结果与失败原因。
	result, err := client.FetchItemDetail(context.Background(), secretCookies, "item-1")
	if result != nil || err == nil {
		t.Fatalf("必须报错: result=%+v err=%v", result, err)
	}
	if requests.Load() != 1 {
		t.Fatalf("解析失败不得重试: %d", requests.Load())
	}
	// message 是错误链的完整文本；不得包含任何凭证明文标记。
	message := err.Error()
	// marker 遍历必须不出现在错误文本中的凭证标记。
	for _, marker := range []string{"SECRETOKEN", "LEAKMARK", "unb=123", secretCookies} {
		if strings.Contains(message, marker) {
			t.Fatalf("错误文本泄露凭证标记 %q: %s", marker, message)
		}
	}
}

// TestItemDetailPacesRequestsPerAccount 验证详情出站请求经过账号级节拍器：
// 同一账号的第二次详情必须等待默认间隔，任何绕过节流的实现都不可接受。
func TestItemDetailPacesRequestsPerAccount(t *testing.T) {
	// requests 统计详情端点收到的请求次数。
	var requests atomic.Int32
	// server 对两次详情都返回成功信封。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(responseWriter, `{"ret":["SUCCESS::调用成功"],"data":{"itemDO":{"title":"x"}}}`)
	}))
	defer server.Close()
	// now 是固定时钟，slept 记录节拍器要求等待的时长。
	now, slept := time.Unix(1000, 0), []time.Duration{}
	// pacer 是确定性节拍器；回环地址不跳过限速，否则本用例无法证明节流生效。
	pacer := newTestPacer(&now, &slept)
	// original 是替换前的官方端点，清理回调负责恢复它。
	original := itemDetailEndpoint
	itemDetailEndpoint = server.URL
	t.Cleanup(func() { itemDetailEndpoint = original })
	// client 是同时注入本地 HTTP 客户端与确定性节拍器的详情客户端。
	client := &ClientImpl{
		HTTPClient: server.Client(),
		Pacer:      pacer,
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	// itemIDs 是两次详情的商品标识；用不同标识避免把业务幂等误当成节流效果。
	itemIDs := []string{"item-1", "item-2"}
	// itemID 遍历两次详情的商品标识。
	for _, itemID := range itemIDs {
		// result、err 分别是详情结果与失败原因。
		result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookies, itemID)
		if err != nil || result == nil {
			t.Fatalf("详情 %s 必须成功: result=%+v err=%v", itemID, result, err)
		}
	}
	if requests.Load() != 2 {
		t.Fatalf("两次详情必须对应两次平台请求: %d", requests.Load())
	}
	if len(slept) != 2 || slept[0] != 0 || slept[1] != DefaultPacerGap {
		t.Fatalf("同账号第二次详情必须等待默认间隔: slept=%v", slept)
	}
}

// TestItemDetailRefreshFailureWhenCredentialsIncomplete 验证令牌缺失且凭证不完整（无 unb）时，
// 主动刷新在本地失败并立即返回包装错误，全程零平台请求。
func TestItemDetailRefreshFailureWhenCredentialsIncomplete(t *testing.T) {
	// requests、client 是本地服务请求计数与客户端；任何请求都会让用例失败。
	requests, client := startItemDetailServer(t, itemDetailTestSuccessBody)
	// result、err 分别是详情结果与失败原因。
	result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookiesWithoutUnb, "item-1")
	if result != nil || err == nil {
		t.Fatalf("凭证不完整必须报错: result=%+v err=%v", result, err)
	}
	if !strings.Contains(err.Error(), "刷新失败") {
		t.Fatalf("错误必须说明令牌刷新失败: %v", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("本地拦下必须零平台请求: %d", requests.Load())
	}
}

// TestItemDetailOnceBlocksLocallyWhenSigningTokenMissing 验证单次请求在缺少签名令牌时本地拦下：
// 返回令牌过期分类供外层恢复，平台零请求，凭证原样回传。
func TestItemDetailOnceBlocksLocallyWhenSigningTokenMissing(t *testing.T) {
	// requests、client 是本地服务请求计数与客户端。
	requests, client := startItemDetailServer(t, itemDetailTestSuccessBody)
	// result、updatedCookies、err 分别是单次请求结果、回传凭证与失败原因。
	result, updatedCookies, err := client.fetchItemDetailOnce(context.Background(), itemDetailTestCookiesWithoutToken, "item-1")
	if result != nil || !IsMTopTokenExpiredErr(err) {
		t.Fatalf("缺少签名令牌必须返回令牌过期分类: result=%+v err=%v", result, err)
	}
	if updatedCookies != itemDetailTestCookiesWithoutToken {
		t.Fatalf("本地拦下必须原样回传凭证: %q", updatedCookies)
	}
	if requests.Load() != 0 {
		t.Fatalf("本地拦下必须零平台请求: %d", requests.Load())
	}
}

// TestItemDetailClassifiesTransportAndReadFailures 验证传输失败、响应读取失败与端点非法都返回可判定结果，
// 且不会伪装成参数无效或风控。
func TestItemDetailClassifiesTransportAndReadFailures(t *testing.T) {
	// transportErr 是模拟连接被重置的传输错误。
	transportErr := errors.New("连接被重置")
	// readErr 是模拟响应正文读取中断的错误。
	readErr := errors.New("响应正文读取中断")
	t.Run("传输失败", func(t *testing.T) {
		// client 是只走内存传输且传输必然失败的客户端。
		client := newItemDetailMemoryClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, transportErr
		}))
		// result、err 分别是详情结果与失败原因。
		result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookies, "item-1")
		if result != nil || !errors.Is(err, transportErr) {
			t.Fatalf("传输失败必须保留底层错误: result=%+v err=%v", result, err)
		}
		if errors.Is(err, ErrItemDetailInvalidItemID) {
			t.Fatalf("传输失败不得伪装成参数无效: %v", err)
		}
	})
	t.Run("读取响应失败", func(t *testing.T) {
		// client 是响应正文每次读取都失败的客户端。
		client := newItemDetailMemoryClient(t, roundTripFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(iotest.ErrReader(readErr)),
				Request:    request,
			}, nil
		}))
		// result、err 分别是详情结果与失败原因。
		result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookies, "item-1")
		if result != nil || !errors.Is(err, readErr) {
			t.Fatalf("读取失败必须保留底层错误: result=%+v err=%v", result, err)
		}
		// kind、ok 是错误链中解析出的 MTOP 分类及其存在性；读取失败必须归解析类。
		if kind, ok := MTopErrorKindOf(err); !ok || kind != MTopErrorDecode {
			t.Fatalf("读取失败分类=%q ok=%v，期望解析类", kind, ok)
		}
	})
	t.Run("端点非法", func(t *testing.T) {
		// requests 统计平台请求次数；端点无法解析时必须一个请求都不发。
		var requests atomic.Int32
		// client 是只走内存传输的客户端。
		client := newItemDetailMemoryClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
			requests.Add(1)
			return nil, errors.New("端点无法解析时不应发出请求")
		}))
		// 在助手设置占位端点之后覆盖为非法地址；助手的清理回调仍会在用例结束时恢复官方端点。
		itemDetailEndpoint = "://invalid-endpoint"
		// result、err 分别是详情结果与失败原因。
		result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookies, "item-1")
		if result != nil || err == nil {
			t.Fatalf("端点非法必须报错: result=%+v err=%v", result, err)
		}
		if requests.Load() != 0 {
			t.Fatalf("端点非法必须零平台请求: %d", requests.Load())
		}
	})
}

// TestItemDetailEndpointIsolation 验证测试替身只在用例内替换端点，结束后恢复官方地址。
func TestItemDetailEndpointIsolation(t *testing.T) {
	if itemDetailEndpoint != ItemDetailAPI {
		t.Fatalf("生产默认端点必须为官方地址: %q", itemDetailEndpoint)
	}
	t.Run("替身替换与恢复", func(t *testing.T) {
		// server 是本地替身服务。
		server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		defer server.Close()
		// client 是临时把端点指向本地服务的客户端。
		_ = newItemDetailTestClient(t, server)
		if itemDetailEndpoint == ItemDetailAPI {
			t.Fatal("测试客户端应把端点替换为本地地址")
		}
	})
	if itemDetailEndpoint != ItemDetailAPI {
		t.Fatalf("用例结束后必须恢复官方端点: %q", itemDetailEndpoint)
	}
}

// TestItemDetailFallsBackToOfficialEndpoint 验证端点变量为空时回落到官方地址。
func TestItemDetailFallsBackToOfficialEndpoint(t *testing.T) {
	// original 是替换前的官方端点，清理回调负责恢复它。
	original := itemDetailEndpoint
	itemDetailEndpoint = ""
	t.Cleanup(func() { itemDetailEndpoint = original })
	// host 保存平台请求实际发往的主机名。
	var host string
	// transport 是记录请求主机并返回成功信封的内存传输。
	transport := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		host = request.URL.Host
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ret":["SUCCESS::调用成功"],"data":{"itemDO":{"title":"x"}}}`)),
			Request:    request,
		}, nil
	})
	// client 是只走内存传输的详情客户端；刻意不经 newItemDetailMemoryClient，避免占位端点覆盖空值。
	client := &ClientImpl{HTTPClient: &http.Client{Transport: transport}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	// result、err 分别是详情结果与失败原因。
	result, err := client.FetchItemDetail(context.Background(), itemDetailTestCookies, "item-1")
	if err != nil || result == nil {
		t.Fatalf("回落官方端点必须成功: result=%+v err=%v", result, err)
	}
	if host != "h5api.m.goofish.com" {
		t.Fatalf("端点为空必须回落官方主机: %q", host)
	}
}
