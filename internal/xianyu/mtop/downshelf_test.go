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

// downShelfTestCookies 是下架单测使用的最小签名凭证：unb 供节拍器取账号键，_m_h5_tk 供本地签名。
const downShelfTestCookies = "unb=123; _m_h5_tk=token_1;"

// downShelfTestCookiesWithoutToken 是刻意缺少签名令牌的凭证，用于验证请求在本地被拦下且平台零请求。
const downShelfTestCookiesWithoutToken = "unb=123;"

// downShelfTestItemID 是成功用例使用的商品标识；含空格与 & 以验证来源页与载荷的转义。
const downShelfTestItemID = "item 1&2"

// downShelfTestSuccessBody 是平台确认下架成功的响应信封。
const downShelfTestSuccessBody = `{"ret":["SUCCESS::调用成功"],"data":{"success":true}}`

// downShelfFailureCase 描述一种下架失败形态：名称、客户端、上下文、期望分类与期望底层错误。
type downShelfFailureCase struct {
	// name 是用例名称，用于失败信息。
	name string
	// client 是本次调用使用的客户端；其端点与传输由用例自行注入。
	client *ClientImpl
	// ctx 是本次调用使用的上下文。
	ctx context.Context
	// kind 是期望的 MTOP 失败分类；取空串时断言错误链里不存在任何 MTOP 响应错误。
	kind MTopErrorKind
	// wantErr 是期望通过 errors.Is 命中的底层错误；取 nil 时不对错误链做额外核对。
	wantErr error
}

// newDownShelfLocalClient 构造下架端点指向本地替身服务的客户端；日志丢弃，失败诊断不会进入测试输出。
// 刻意不注入 Pacer：需要验证节流的用例会自行构造带节拍器的客户端。
func newDownShelfLocalClient(server *httptest.Server) *ClientImpl {
	// client 是只访问本地替身服务的下架客户端。
	return &ClientImpl{
		HTTPClient:       server.Client(),
		DownShelfItemURL: server.URL + "/downshelf",
		Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

// newDownShelfMemoryClient 构造只走内存传输的下架客户端，用于不经网络地验证传输、读取与取消分支。
func newDownShelfMemoryClient(transport http.RoundTripper) *ClientImpl {
	// client 是只走内存传输的下架客户端；端点使用固定占位地址，请求不会离开进程。
	return &ClientImpl{
		HTTPClient:       &http.Client{Transport: transport},
		DownShelfItemURL: "https://downshelf.invalid/h5/mtop.taobao.idle.item.downshelf/2.0/",
		Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

// TestDownShelfItemSendsSingleSignedRequestAndSucceeds 验证成功路径只发一次平台请求，并逐项核对下架请求契约。
func TestDownShelfItemSendsSingleSignedRequestAndSucceeds(t *testing.T) {
	// requests 统计下架端点收到的请求次数，用于证明一次用户操作只对应一次平台请求。
	var requests atomic.Int32
	// gotMethod、gotQuery、gotCookieHeader、gotData、gotReferer、gotOrigin 保存服务端观察到的请求事实。
	var gotMethod, gotCookieHeader, gotData, gotReferer, gotOrigin string
	// gotQuery 保存服务端观察到的网关查询参数。
	var gotQuery url.Values
	// server 是断言请求契约并返回成功信封的本地替身服务。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		gotMethod = request.Method
		gotQuery = request.URL.Query()
		gotCookieHeader = request.Header.Get("Cookie")
		gotReferer = request.Referer()
		gotOrigin = request.Header.Get("Origin")
		// parseErr 表示表单正文能否解析；解析失败时后续签名核对没有意义。
		if parseErr := request.ParseForm(); parseErr != nil {
			t.Errorf("解析下架表单失败: %v", parseErr)
			return
		}
		gotData = request.PostForm.Get("data")
		_, _ = io.WriteString(responseWriter, downShelfTestSuccessBody)
	}))
	defer server.Close()

	// client 是下架端点指向本地替身服务的客户端。
	client := newDownShelfLocalClient(server)
	// result、err 分别是下架结果与失败原因。
	result, err := client.DownShelfItem(context.Background(), downShelfTestCookies, downShelfTestItemID)
	if err != nil {
		t.Fatalf("下架成功路径不应报错: %v", err)
	}
	if result == nil {
		t.Fatal("下架成功必须返回结果")
	}
	if requests.Load() != 1 {
		t.Fatalf("一次下架必须只对应一次平台请求: %d", requests.Load())
	}
	if gotMethod != http.MethodPost {
		t.Fatalf("下架必须是 POST: %q", gotMethod)
	}
	// expectedQuery 逐项列出下架请求必须携带的网关参数及其取值。
	expectedQuery := map[string]string{
		"jsv":           "2.7.2",
		"appKey":        protocol.SignAppKey,
		"v":             itemDownShelfVersion,
		"type":          "originaljson",
		"accountSite":   "xianyu",
		"dataType":      "json",
		"timeout":       "20000",
		"api":           itemDownShelfAPIName,
		"sessionOption": "AutoLoginOnly",
		"spm_cnt":       itemDownShelfSPMCnt,
		"spm_pre":       itemDownShelfSPMPre,
		"log_id":        itemDownShelfLogID,
	}
	// name、want 遍历期望的查询参数。
	for name, want := range expectedQuery {
		// got 是服务端实际收到的该参数取值。
		if got := gotQuery.Get(name); got != want {
			t.Errorf("查询参数 %s=%q，期望 %q", name, got, want)
		}
	}
	if gotQuery.Get("t") == "" || gotQuery.Get("sign") == "" {
		t.Fatalf("时间戳与签名不能为空: t=%q sign=%q", gotQuery.Get("t"), gotQuery.Get("sign"))
	}
	// payload 是服务端实际收到的载荷；它必须能被平台解析成只含 itemId 的 JSON 对象，字符串拼接的载荷无法解析。
	var payload map[string]any
	// decodeErr 表示载荷是否为合法 JSON。
	if decodeErr := json.Unmarshal([]byte(gotData), &payload); decodeErr != nil {
		t.Fatalf("请求载荷必须是合法 JSON: %v（载荷=%q）", decodeErr, gotData)
	}
	if len(payload) != 1 {
		t.Fatalf("请求载荷只能携带一个业务字段: %+v", payload)
	}
	// payloadItemID 是平台从载荷中取到的商品标识；它必须与调用方传入的原值逐字符相同（含空格与 &）。
	payloadItemID, isString := payload["itemId"].(string)
	if !isString || payloadItemID != downShelfTestItemID {
		t.Fatalf("载荷商品标识=%+v，期望 %q", payload["itemId"], downShelfTestItemID)
	}
	// expectedSign 是按服务端观察到的时间戳、签名令牌与实际载荷重新计算的签名；两者必须逐字节一致，否则平台验签失败。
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
	if result.UpdatedCookies != downShelfTestCookies {
		t.Fatalf("响应未下发 Set-Cookie 时凭证应保持原样: %q", result.UpdatedCookies)
	}
}

// TestDownShelfItemRejectsBlankItemIDWithoutRequest 验证商品标识为空白时在本地拒绝：
// 平台零请求，错误带零请求标记，且不得被误判成平台拒绝或令牌过期。
func TestDownShelfItemRejectsBlankItemIDWithoutRequest(t *testing.T) {
	// requests 统计下架端点收到的请求次数。
	var requests atomic.Int32
	// server 是任何请求都不应到达的本地替身服务。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(responseWriter, downShelfTestSuccessBody)
	}))
	defer server.Close()
	// client 是下架端点指向本地替身服务的客户端。
	client := newDownShelfLocalClient(server)
	// blankItemIDs 覆盖空串、纯空格与制表符三种空白输入。
	blankItemIDs := []string{"", "   ", "\t"}
	// blankItemID 遍历每种空白输入。
	for _, blankItemID := range blankItemIDs {
		// result、err 分别是下架结果与失败原因。
		result, err := client.DownShelfItem(context.Background(), downShelfTestCookies, blankItemID)
		if result != nil || err == nil {
			t.Fatalf("空白商品标识必须被拒绝: itemID=%q result=%+v err=%v", blankItemID, result, err)
		}
		if !errors.Is(err, ErrItemDownShelfNotSent) {
			t.Fatalf("空白商品标识必须带零请求标记: itemID=%q err=%v", blankItemID, err)
		}
		if errors.Is(err, ErrItemDownShelfRejected) {
			t.Fatalf("本地输入问题不得被当成平台拒绝: itemID=%q err=%v", blankItemID, err)
		}
		if IsMTopTokenExpiredErr(err) {
			t.Fatalf("空白商品标识不得进入令牌恢复: itemID=%q err=%v", blankItemID, err)
		}
	}
	if requests.Load() != 0 {
		t.Fatalf("空白商品标识必须零平台请求: %d", requests.Load())
	}
}

// TestDownShelfItemOnceBlocksLocallyWhenSigningTokenMissing 验证缺少签名令牌时单次请求在本地被拦下：
// 平台零请求，错误同时带零请求标记与令牌过期分类，凭证原样返回。
func TestDownShelfItemOnceBlocksLocallyWhenSigningTokenMissing(t *testing.T) {
	// requests 统计下架端点收到的请求次数。
	var requests atomic.Int32
	// server 是任何请求都不应到达的本地替身服务。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(responseWriter, downShelfTestSuccessBody)
	}))
	defer server.Close()
	// client 是下架端点指向本地替身服务的客户端。
	client := newDownShelfLocalClient(server)
	// result、updatedCookies、err 分别是单次请求的结果、吸收 Set-Cookie 后的凭证与失败原因。
	result, updatedCookies, err := client.downShelfItemOnce(context.Background(), downShelfTestCookiesWithoutToken, "item-1")
	if result != nil || err == nil {
		t.Fatalf("缺少签名令牌必须失败: result=%+v err=%v", result, err)
	}
	if !errors.Is(err, ErrItemDownShelfNotSent) {
		t.Fatalf("本地拦截必须带零请求标记: %v", err)
	}
	if !IsMTopTokenExpiredErr(err) {
		t.Fatalf("本地拦截必须同时给出令牌过期分类，供外层恢复重试: %v", err)
	}
	if updatedCookies != downShelfTestCookiesWithoutToken {
		t.Fatalf("本地拦截不得改动凭证: %q", updatedCookies)
	}
	if requests.Load() != 0 {
		t.Fatalf("本地拦截必须零平台请求: %d", requests.Load())
	}
}

// TestDownShelfItemKeepsNotSentMarkWhenEveryFailureIsLocal 验证每一轮都因缺少签名令牌在本地被拦下时，
// 令牌刷新失败后的最终错误仍带零请求标记：平台确实什么都没收到，草稿必须保持已上架并允许再次点击。
func TestDownShelfItemKeepsNotSentMarkWhenEveryFailureIsLocal(t *testing.T) {
	// downShelfRequests、tokenRequests 分别统计下架端点与令牌端点收到的请求次数。
	var downShelfRequests, tokenRequests atomic.Int32
	// server 同时充当令牌端点与下架端点替身；令牌端点返回不可恢复的会话失效。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		// isTokenEndpoint 表示当前请求是否打到令牌端点；两个端点必须严格区分。
		isTokenEndpoint := strings.Contains(request.URL.Path, "/token")
		if isTokenEndpoint {
			tokenRequests.Add(1)
			_, _ = io.WriteString(responseWriter, `{"ret":["FAIL_SYS_SESSION_EXPIRED::Session过期"]}`)
			return
		}
		downShelfRequests.Add(1)
		_, _ = io.WriteString(responseWriter, downShelfTestSuccessBody)
	}))
	defer server.Close()
	// client 是下架与令牌端点都指向本地替身服务的客户端。
	client := newDownShelfLocalClient(server)
	client.TokenURL = server.URL + "/token"
	// result、err 分别是下架结果与失败原因。
	result, err := client.DownShelfItem(context.Background(), downShelfTestCookiesWithoutToken, "item-1")
	if result != nil || err == nil {
		t.Fatalf("缺少签名令牌必须失败: result=%+v err=%v", result, err)
	}
	if !errors.Is(err, ErrItemDownShelfNotSent) {
		t.Fatalf("全部失败都是本地拦截时必须保留零请求标记: %v", err)
	}
	if downShelfRequests.Load() != 0 {
		t.Fatalf("缺少签名令牌时下架端点必须零请求: %d", downShelfRequests.Load())
	}
	if tokenRequests.Load() != 1 {
		t.Fatalf("只允许一次令牌刷新尝试: %d", tokenRequests.Load())
	}
}

// TestDownShelfItemDropsNotSentMarkAfterRequestWasSent 验证一旦某轮请求已经发到平台，
// 后续令牌刷新失败不得再带零请求标记：调用方必须按「无法证明是否已执行」处理并禁止自动重放。
func TestDownShelfItemDropsNotSentMarkAfterRequestWasSent(t *testing.T) {
	// downShelfRequests、tokenRequests 分别统计下架端点与令牌端点收到的请求次数。
	var downShelfRequests, tokenRequests atomic.Int32
	// server 的下架端点返回令牌过期且不下发新令牌，令牌端点返回不可恢复的会话失效。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		// isTokenEndpoint 表示当前请求是否打到令牌端点。
		isTokenEndpoint := strings.Contains(request.URL.Path, "/token")
		if isTokenEndpoint {
			tokenRequests.Add(1)
			_, _ = io.WriteString(responseWriter, `{"ret":["FAIL_SYS_SESSION_EXPIRED::Session过期"]}`)
			return
		}
		downShelfRequests.Add(1)
		_, _ = io.WriteString(responseWriter, `{"ret":["FAIL_SYS_TOKEN_EXPIRED::令牌过期"],"data":{}}`)
	}))
	defer server.Close()
	// client 是下架与令牌端点都指向本地替身服务的客户端。
	client := newDownShelfLocalClient(server)
	client.TokenURL = server.URL + "/token"
	// result、err 分别是下架结果与失败原因。
	result, err := client.DownShelfItem(context.Background(), downShelfTestCookies, "item-1")
	if result != nil || err == nil {
		t.Fatalf("令牌刷新失败必须报错: result=%+v err=%v", result, err)
	}
	if errors.Is(err, ErrItemDownShelfNotSent) {
		t.Fatalf("请求已发出后不得再带零请求标记: %v", err)
	}
	if downShelfRequests.Load() != 1 || tokenRequests.Load() != 1 {
		t.Fatalf("只允许一次下架请求与一次令牌刷新: downshelf=%d token=%d", downShelfRequests.Load(), tokenRequests.Load())
	}
}

// TestDownShelfItemStopsAfterTokenRetryLimit 验证签名令牌恢复轮次耗尽后立即返回、不定时重放；
// 请求已经发出过，因此最终错误不得带零请求标记。
func TestDownShelfItemStopsAfterTokenRetryLimit(t *testing.T) {
	// requests 统计下架端点收到的请求次数，同时为每轮生成互不相同的轮换令牌。
	var requests atomic.Int32
	// server 每轮都返回令牌过期并下发新的签名令牌，使客户端判定令牌已变化而不去访问令牌端点。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		// current 是本轮请求序号，用于生成与上一轮不同的轮换令牌。
		current := requests.Add(1)
		http.SetCookie(responseWriter, &http.Cookie{Name: "_m_h5_tk", Value: "rotated_" + strconv.Itoa(int(current))})
		_, _ = io.WriteString(responseWriter, `{"ret":["FAIL_SYS_TOKEN_EXPIRED::令牌过期"],"data":{}}`)
	}))
	defer server.Close()
	// client 是下架端点指向本地替身服务的客户端；令牌端点刻意指向不存在的地址，任何访问都会让用例失败。
	client := newDownShelfLocalClient(server)
	client.TokenURL = "https://token.invalid/h5/mtop.taobao.idlemessage.pc.login.token/1.0/"
	// result、err 分别是下架结果与失败原因。
	result, err := client.DownShelfItem(context.Background(), downShelfTestCookies, "item-1")
	if result != nil || err == nil {
		t.Fatalf("令牌恢复轮次耗尽必须报错: result=%+v err=%v", result, err)
	}
	if errors.Is(err, ErrItemDownShelfNotSent) {
		t.Fatalf("请求已发出后不得再带零请求标记: %v", err)
	}
	if !IsMTopTokenExpiredErr(err) {
		t.Fatalf("耗尽错误必须保留令牌过期分类: %v", err)
	}
	if requests.Load() != int32(itemDownShelfMaxAttempts) {
		t.Fatalf("平台请求次数必须等于轮次上限: %d", requests.Load())
	}
}

// TestDownShelfItemReturnsRejectionWithoutRetry 验证平台明确拒绝（data.success=false）时立即返回裸哨兵：
// 不重试、不带零请求标记、也不带任何 MTOP 分类，商品仍在售，允许使用者修正条件后再次点击。
func TestDownShelfItemReturnsRejectionWithoutRetry(t *testing.T) {
	// requests 统计下架端点收到的请求次数。
	var requests atomic.Int32
	// server 返回成功信封但业务明确拒绝。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(responseWriter, `{"ret":["SUCCESS::调用成功"],"data":{"success":false}}`)
	}))
	defer server.Close()
	// client 是下架端点指向本地替身服务的客户端。
	client := newDownShelfLocalClient(server)
	// result、err 分别是下架结果与失败原因。
	result, err := client.DownShelfItem(context.Background(), downShelfTestCookies, "item-1")
	if result != nil || !errors.Is(err, ErrItemDownShelfRejected) {
		t.Fatalf("平台明确拒绝必须返回拒绝哨兵: result=%+v err=%v", result, err)
	}
	if err != ErrItemDownShelfRejected {
		t.Fatalf("拒绝错误必须是裸哨兵，不得附加平台分类: %v", err)
	}
	if errors.Is(err, ErrItemDownShelfNotSent) {
		t.Fatalf("平台已收到请求，不得带零请求标记: %v", err)
	}
	// kind、ok 是错误链中解析出的 MTOP 分类及其存在性；裸哨兵必须两者皆空。
	if kind, ok := MTopErrorKindOf(err); ok {
		t.Fatalf("裸哨兵不得带 MTOP 分类: kind=%q", kind)
	}
	if requests.Load() != 1 {
		t.Fatalf("平台拒绝不得重试: %d", requests.Load())
	}
}

// TestDownShelfItemTreatsMissingSuccessFieldAsUncertain 验证平台未给出布尔型 data.success 时按不确定处理：
// 既不是零请求也不是明确拒绝，调用方必须把草稿标记为不确定并永久禁止自动重放。
func TestDownShelfItemTreatsMissingSuccessFieldAsUncertain(t *testing.T) {
	// bodies 覆盖字段缺失与字段为 null 两种无法判定结果的形态。
	bodies := map[string]string{
		"字段缺失":    `{"ret":["SUCCESS::调用成功"],"data":{}}`,
		"字段为null": `{"ret":["SUCCESS::调用成功"],"data":{"success":null}}`,
	}
	// name、body 遍历每种无法判定结果的响应形态。
	for name, body := range bodies {
		// requests 统计下架端点收到的请求次数。
		var requests atomic.Int32
		// server 原样返回当前形态的响应正文。
		server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			_, _ = io.WriteString(responseWriter, body)
		}))
		// client 是下架端点指向本地替身服务的客户端。
		client := newDownShelfLocalClient(server)
		// result、err 分别是下架结果与失败原因。
		result, err := client.DownShelfItem(context.Background(), downShelfTestCookies, "item-1")
		server.Close()
		if result != nil || err == nil {
			t.Fatalf("%s：无法判定结果时必须报错: result=%+v err=%v", name, result, err)
		}
		if errors.Is(err, ErrItemDownShelfNotSent) || errors.Is(err, ErrItemDownShelfRejected) {
			t.Fatalf("%s：无法判定结果时既不是零请求也不是明确拒绝: %v", name, err)
		}
		// responseErr 保存错误链中的 MTOP 响应错误，用于核对分类。
		var responseErr *MTopResponseError
		if !errors.As(err, &responseErr) {
			t.Fatalf("%s：必须给出 MTOP 响应错误: %v", name, err)
		}
		if responseErr.Kind != MTopErrorSystem {
			t.Fatalf("%s：分类=%q，期望 %q", name, responseErr.Kind, MTopErrorSystem)
		}
		if requests.Load() != 1 {
			t.Fatalf("%s：不得重试: %d", name, requests.Load())
		}
	}
}

// TestDownShelfItemStopsOnRiskVerificationAndSessionExpiry 验证风控与会话失效立即返回且不重试：
// 这两类失败都不能靠再发一次请求解决，继续请求只会放大风控并占压账号时隙。
func TestDownShelfItemStopsOnRiskVerificationAndSessionExpiry(t *testing.T) {
	// cases 保存必须立即停止的失败形态：名称、响应正文与期望分类。
	cases := []struct {
		// name 是子形态名称，用于失败信息。
		name string
		// body 是平台响应正文。
		body string
		// kind 是期望的 MTOP 失败分类。
		kind MTopErrorKind
	}{
		{name: "风控", body: `{"ret":["FAIL_SYS_USER_VALIDATE::RGV587"],"data":{}}`, kind: MTopErrorRiskVerification},
		{name: "会话失效", body: `{"ret":["FAIL_SYS_SESSION_EXPIRED::Session过期"],"data":{}}`, kind: MTopErrorSessionExpired},
	}
	// current 遍历每个必须立即停止的失败形态。
	for _, current := range cases {
		// requests 统计下架端点收到的请求次数。
		var requests atomic.Int32
		// server 原样返回当前形态的响应正文。
		server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			_, _ = io.WriteString(responseWriter, current.body)
		}))
		// client 是下架端点指向本地替身服务的客户端。
		client := newDownShelfLocalClient(server)
		// result、err 分别是下架结果与失败原因。
		result, err := client.DownShelfItem(context.Background(), downShelfTestCookies, "item-1")
		server.Close()
		if result != nil || err == nil {
			t.Fatalf("%s：必须报错: result=%+v err=%v", current.name, result, err)
		}
		// kind、ok 是错误链中解析出的 MTOP 分类及其存在性。
		kind, ok := MTopErrorKindOf(err)
		if !ok || kind != current.kind {
			t.Fatalf("%s：分类=%q ok=%v，期望 %q", current.name, kind, ok, current.kind)
		}
		if errors.Is(err, ErrItemDownShelfNotSent) {
			t.Fatalf("%s：请求已发出，不得带零请求标记: %v", current.name, err)
		}
		if current.kind == MTopErrorRiskVerification && !IsRiskVerificationErr(err) {
			t.Fatalf("%s：必须可被风控判定识别: %v", current.name, err)
		}
		if current.kind == MTopErrorSessionExpired && !IsSessionExpiredErr(err) {
			t.Fatalf("%s：必须可被会话失效判定识别: %v", current.name, err)
		}
		if requests.Load() != 1 {
			t.Fatalf("%s：不得重试: %d", current.name, requests.Load())
		}
	}
}

// TestDownShelfItemStopsWhenRetryWaitIsCanceled 验证重试间隔被上下文取消时立即返回取消错误：
// 请求已经发出过，因此不得带零请求标记，调用方仍需按不确定处理。
func TestDownShelfItemStopsWhenRetryWaitIsCanceled(t *testing.T) {
	// ctx 是可取消的请求上下文；取消在响应返回前生效，重试间隔必须立即失败而不是等满一秒。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// requests 统计下架端点收到的请求次数。
	var requests atomic.Int32
	// client 是只走内存传输的下架客户端；响应下发新签名令牌后立即取消上下文。
	client := newDownShelfMemoryClient(roundTripFunc(func(request *http.Request) (*http.Response, error) {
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
	// result、err 分别是下架结果与失败原因。
	result, err := client.DownShelfItem(ctx, downShelfTestCookies, "item-1")
	if result != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("重试间隔被取消必须返回取消错误: result=%+v err=%v", result, err)
	}
	if errors.Is(err, ErrItemDownShelfNotSent) {
		t.Fatalf("请求已发出后不得带零请求标记: %v", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("取消后不得发起第二次平台请求: %d", requests.Load())
	}
}

// TestDownShelfItemPacesRequestsPerAccount 验证下架出站请求经过账号级节拍器：
// 同一账号的第二次下架必须等待默认间隔，任何绕过节流的下架实现都不可接受。
func TestDownShelfItemPacesRequestsPerAccount(t *testing.T) {
	// requests 统计下架端点收到的请求次数。
	var requests atomic.Int32
	// server 对两次下架都返回成功信封。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(responseWriter, downShelfTestSuccessBody)
	}))
	defer server.Close()
	// now 是固定时钟，slept 记录节拍器要求等待的时长。
	now, slept := time.Unix(1000, 0), []time.Duration{}
	// pacer 是确定性节拍器；回环地址不跳过限速，否则本用例无法证明节流生效。
	pacer := newTestPacer(&now, &slept)
	// client 是同时注入本地 HTTP 客户端与确定性节拍器的下架客户端。
	client := &ClientImpl{
		HTTPClient:       server.Client(),
		DownShelfItemURL: server.URL + "/downshelf",
		Pacer:            pacer,
		Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	// itemIDs 是两次下架的商品标识；用不同标识避免把业务幂等误当成节流效果。
	itemIDs := []string{"item-1", "item-2"}
	// itemID 遍历两次下架的商品标识。
	for _, itemID := range itemIDs {
		// result、err 分别是下架结果与失败原因。
		result, err := client.DownShelfItem(context.Background(), downShelfTestCookies, itemID)
		if err != nil || result == nil {
			t.Fatalf("下架 %s 必须成功: result=%+v err=%v", itemID, result, err)
		}
	}
	if requests.Load() != 2 {
		t.Fatalf("两次下架必须对应两次平台请求: %d", requests.Load())
	}
	if len(slept) != 2 || slept[0] != 0 || slept[1] != DefaultPacerGap {
		t.Fatalf("同账号第二次下架必须等待默认间隔: slept=%v", slept)
	}
}

// TestDownShelfItemClassifiesTransportAndResponseFailures 验证传输失败、响应读取失败、JSON 解析失败、
// HTTP 状态异常、端点非法与上下文取消都返回可判定结果，且不会伪装成零请求或平台明确拒绝。
func TestDownShelfItemClassifiesTransportAndResponseFailures(t *testing.T) {
	// transportErr 是模拟连接被重置的传输错误。
	transportErr := errors.New("连接被重置")
	// readErr 是模拟响应正文读取中断的错误。
	readErr := errors.New("响应正文读取中断")
	// httpServer 是返回 HTTP 500 与平台拒绝码的本地替身服务。
	httpServer := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		responseWriter.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(responseWriter, `{"ret":["FAIL_SYS_ILLEGAL_ACCESS::拒绝"],"data":{}}`)
	}))
	defer httpServer.Close()
	// malformedServer 是返回损坏 JSON 的本地替身服务。
	malformedServer := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(responseWriter, `{invalid`)
	}))
	defer malformedServer.Close()
	// malformedEndpointClient 是下架端点配置为非法地址的客户端；请求在构造阶段即失败，平台零请求。
	malformedEndpointClient := &ClientImpl{
		HTTPClient:       httpServer.Client(),
		DownShelfItemURL: "://invalid-endpoint",
		Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	// cancelledCtx 是已取消的上下文；请求在发出前即失败。
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	// cases 保存每种失败形态的客户端、上下文、期望分类与期望底层错误。
	cases := []downShelfFailureCase{
		{
			name: "传输失败",
			client: newDownShelfMemoryClient(roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, transportErr
			})),
			ctx:     context.Background(),
			kind:    "",
			wantErr: transportErr,
		},
		{
			name: "读取响应失败",
			client: newDownShelfMemoryClient(roundTripFunc(func(request *http.Request) (*http.Response, error) {
				// body 是每次读取都失败的响应正文；读取失败必须归类为解析类失败而不是业务拒绝。
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(iotest.ErrReader(readErr)),
					Request:    request,
				}, nil
			})),
			ctx:     context.Background(),
			kind:    MTopErrorDecode,
			wantErr: readErr,
		},
		{name: "JSON 解析失败", client: newDownShelfLocalClient(malformedServer), ctx: context.Background(), kind: MTopErrorDecode},
		{name: "HTTP 状态异常", client: newDownShelfLocalClient(httpServer), ctx: context.Background(), kind: MTopErrorHTTP},
		{name: "端点非法", client: malformedEndpointClient, ctx: context.Background(), kind: ""},
		{name: "上下文已取消", client: newDownShelfLocalClient(httpServer), ctx: cancelledCtx, kind: "", wantErr: context.Canceled},
	}
	// current 遍历每种失败形态。
	for _, current := range cases {
		// result、err 分别是下架结果与失败原因。
		result, err := current.client.DownShelfItem(current.ctx, downShelfTestCookies, "item-1")
		if result != nil || err == nil {
			t.Fatalf("%s：必须报错: result=%+v err=%v", current.name, result, err)
		}
		if errors.Is(err, ErrItemDownShelfNotSent) || errors.Is(err, ErrItemDownShelfRejected) {
			t.Fatalf("%s：不得伪装成零请求或平台明确拒绝: %v", current.name, err)
		}
		if current.wantErr != nil && !errors.Is(err, current.wantErr) {
			t.Fatalf("%s：错误链必须保留底层原因: err=%v want=%v", current.name, err, current.wantErr)
		}
		// kind、ok 是错误链中解析出的 MTOP 分类及其存在性。
		kind, ok := MTopErrorKindOf(err)
		if current.kind == "" {
			if ok {
				t.Fatalf("%s：不应带 MTOP 分类: kind=%q", current.name, kind)
			}
			continue
		}
		if !ok || kind != current.kind {
			t.Fatalf("%s：分类=%q ok=%v，期望 %q", current.name, kind, ok, current.kind)
		}
	}
}
