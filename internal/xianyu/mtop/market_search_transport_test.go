package mtop

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
)

// newMarketSearchTransportClient 构造只走内存传输的行情搜索客户端，用于不经网络地验证传输与令牌恢复分支。
// 测试注入 HTTPClient 是允许的：TestProductionNeverInjectsHTTPClient 只扫描生产路径，显式注入的客户端也不会经过账号级节拍器。
func newMarketSearchTransportClient(transport http.RoundTripper) *ClientImpl {
	return &ClientImpl{
		HTTPClient: &http.Client{Transport: transport},
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

// TestMarketSearchPrefersContextCookieSession 验证上下文携带的扁平 Cookie 会话覆盖调用方传入的凭证。
// 同一业务请求内共享的会话才是权威凭证来源：调用方传入的旧凭证一旦被采用，签名与请求头就会与平台已轮换的令牌不一致。
func TestMarketSearchPrefersContextCookieSession(t *testing.T) {
	// cookieHeader 保存平台请求实际携带的 Cookie 头，用于确认会话凭证覆盖了入参凭证。
	var cookieHeader string
	// requests 统计平台请求次数。
	var requests atomic.Int32
	// client 是只走内存传输的行情搜索客户端。
	client := newMarketSearchTransportClient(roundTripFunc(func(request *http.Request) (*http.Response, error) {
		requests.Add(1)
		cookieHeader = request.Header.Get("cookie")
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ret":["SUCCESS::调用成功"],"data":{}}`)),
			Request:    request,
		}, nil
	}))
	// ctx 携带扁平 Cookie 会话；会话凭证必须覆盖调用方传入的凭证。
	ctx, _ := WithFlatCookieSession(context.Background(), "unb=1; _m_h5_tk=session_token")
	// page、err 保存搜索结果与失败原因。
	page, err := client.SearchMarketItems(ctx, "unb=999; _m_h5_tk=param_token", "耳机", 1)
	if err != nil || page == nil {
		t.Fatalf("会话凭证搜索必须成功: page=%+v err=%v", page, err)
	}
	if requests.Load() != 1 {
		t.Fatalf("一次搜索必须只对应一次平台请求: %d", requests.Load())
	}
	if !strings.Contains(cookieHeader, "session_token") || strings.Contains(cookieHeader, "param_token") {
		t.Fatalf("上下文会话凭证必须覆盖入参凭证: %q", cookieHeader)
	}
}

// TestMarketSearchStopsWhenRotatedTokenSleepCanceled 验证令牌轮换后的重试间隔被取消时立即返回取消错误。
// 取消必须优先于等待：使用者放弃搜索后继续占用账号时隙只会拖慢后续请求，也会让调用方以为搜索仍在进行。
func TestMarketSearchStopsWhenRotatedTokenSleepCanceled(t *testing.T) {
	// ctx 是可取消的搜索上下文；取消必须在响应返回前生效，重试间隔才会立即失败。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// requests 统计平台请求次数。
	var requests atomic.Int32
	// client 是只走内存传输的行情搜索客户端。
	client := newMarketSearchTransportClient(roundTripFunc(func(request *http.Request) (*http.Response, error) {
		requests.Add(1)
		// header 承载轮换后的签名令牌 Cookie，使客户端判定令牌已变化并进入重试间隔。
		header := make(http.Header)
		header.Add("Set-Cookie", "_m_h5_tk=fresh_2; Path=/")
		// cancel 在响应返回前取消上下文，重试间隔必须立即返回取消错误而不是等满一秒。
		cancel()
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     header,
			Body:       io.NopCloser(strings.NewReader(`{"ret":["FAIL_SYS_TOKEN_EXOIRED"],"data":{}}`)),
			Request:    request,
		}, nil
	}))
	// page、err 保存搜索结果与失败原因。
	page, err := client.SearchMarketItems(ctx, "unb=123; _m_h5_tk=token_1", "耳机", 1)
	if !errors.Is(err, context.Canceled) || page != nil {
		t.Fatalf("重试间隔被取消时必须返回取消错误: page=%+v err=%v", page, err)
	}
	if requests.Load() != 1 {
		t.Fatalf("取消后不得发起第二次平台请求: %d", requests.Load())
	}
}

// TestMarketSearchFailsWhenTokenRefreshFails 验证官方令牌刷新失败时搜索显式报错且不产生额外平台请求。
// 凭证缺少 unb 时刷新在本地就失败：此时再发请求只会用已过期的签名去撞平台风控，必须立刻终止。
func TestMarketSearchFailsWhenTokenRefreshFails(t *testing.T) {
	// requests 统计平台请求次数；令牌刷新在本地失败，不应产生第二次请求。
	var requests atomic.Int32
	// client 是只走内存传输的行情搜索客户端。
	client := newMarketSearchTransportClient(roundTripFunc(func(request *http.Request) (*http.Response, error) {
		requests.Add(1)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ret":["FAIL_SYS_TOKEN_EXOIRED"],"data":{}}`)),
			Request:    request,
		}, nil
	}))
	// page、err 保存搜索结果与失败原因；凭证刻意缺少 unb，使官方令牌刷新在本地立即失败。
	page, err := client.SearchMarketItems(context.Background(), "_m_h5_tk=token_1", "耳机", 1)
	if err == nil || page != nil || !strings.Contains(err.Error(), "刷新行情搜索 token 失败") {
		t.Fatalf("令牌刷新失败必须显式报错: page=%+v err=%v", page, err)
	}
	if requests.Load() != 1 {
		t.Fatalf("令牌刷新本地失败时不得产生额外平台请求: %d", requests.Load())
	}
}

// TestMarketSearchStopsWhenRefreshedTokenSleepCanceled 验证令牌刷新成功后的重试间隔被取消时立即返回取消错误。
// 刷新成功不等于可以无视取消：等待期间使用者可能已经离开搜索页，继续等待只会白占账号时隙。
func TestMarketSearchStopsWhenRefreshedTokenSleepCanceled(t *testing.T) {
	// ctx 是可取消的搜索上下文；取消必须在令牌响应返回前生效。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// marketRequests 统计行情端点的请求次数。
	var marketRequests atomic.Int32
	// tokenRequests 统计令牌端点的请求次数。
	var tokenRequests atomic.Int32
	// client 是只走内存传输的行情搜索客户端。
	client := newMarketSearchTransportClient(roundTripFunc(func(request *http.Request) (*http.Response, error) {
		// header 保持为空：行情响应不得轮换签名令牌，客户端才会走官方令牌刷新。
		header := make(http.Header)
		if strings.Contains(request.URL.Path, "login.token") {
			tokenRequests.Add(1)
			// cancel 在令牌响应返回前取消上下文，刷新后的重试间隔必须立即失败。
			cancel()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     header,
				Body: io.NopCloser(strings.NewReader(
					`{"ret":["SUCCESS::调用成功"],"data":{"accessToken":"tk","accessTokenExpiredTime":123}}`)),
				Request: request,
			}, nil
		}
		marketRequests.Add(1)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     header,
			Body:       io.NopCloser(strings.NewReader(`{"ret":["FAIL_SYS_TOKEN_EXOIRED"],"data":{}}`)),
			Request:    request,
		}, nil
	}))
	// TokenURL 指向独立地址，使内存传输能够区分行情端点与令牌端点。
	client.TokenURL = "https://token.invalid/h5/mtop.taobao.idlemessage.pc.login.token/1.0/"
	// page、err 保存搜索结果与失败原因。
	page, err := client.SearchMarketItems(ctx, "unb=123; _m_h5_tk=token_1", "耳机", 1)
	if !errors.Is(err, context.Canceled) || page != nil {
		t.Fatalf("刷新后的重试间隔被取消时必须返回取消错误: page=%+v err=%v", page, err)
	}
	if marketRequests.Load() != 1 || tokenRequests.Load() != 1 {
		t.Fatalf("取消前只允许一次行情请求与一次令牌请求: market=%d token=%d", marketRequests.Load(), tokenRequests.Load())
	}
}

// TestMarketSearchReportsTokenRetryExhausted 验证令牌恢复轮次耗尽时显式报错且请求次数不超过上限。
// 轮次上限是防风控的硬约束：无限重试等于用同一账号反复撞签名校验，因此耗尽后必须停下并把最后一次平台返回码带出去。
func TestMarketSearchReportsTokenRetryExhausted(t *testing.T) {
	// requests 统计平台请求次数，同时为每次响应生成互不相同的轮换令牌。
	var requests atomic.Int32
	// client 是只走内存传输的行情搜索客户端。
	client := newMarketSearchTransportClient(roundTripFunc(func(request *http.Request) (*http.Response, error) {
		// current 是本次响应轮换出的令牌序号，保证每次轮换都真的改变了签名输入。
		current := requests.Add(1)
		// header 承载本轮轮换后的签名令牌 Cookie。
		header := make(http.Header)
		header.Add("Set-Cookie", "_m_h5_tk=token_"+strconv.Itoa(int(current)+1)+"; Path=/")
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     header,
			Body:       io.NopCloser(strings.NewReader(`{"ret":["FAIL_SYS_TOKEN_EXOIRED"],"data":{}}`)),
			Request:    request,
		}, nil
	}))
	// page、err 保存搜索结果与失败原因。
	page, err := client.SearchMarketItems(context.Background(), "unb=123; _m_h5_tk=token_1", "耳机", 1)
	if err == nil || page != nil || !strings.Contains(err.Error(), "重试次数已耗尽") {
		t.Fatalf("令牌恢复轮次耗尽必须显式报错: page=%+v err=%v", page, err)
	}
	if requests.Load() != marketSearchMaxAttempts {
		t.Fatalf("平台请求次数必须等于轮次上限: %d", requests.Load())
	}
}

// TestMarketSearchFallsBackToOfficialEndpoint 验证端点配置为空时回落到官方地址。
// 空配置必须等于「使用生产端点」而不是「不发起请求」，否则部署时漏配端点会静默变成搜索永远失败。
func TestMarketSearchFallsBackToOfficialEndpoint(t *testing.T) {
	// original 是替换前的官方端点，清理回调负责恢复它，避免替身地址泄漏到其他用例。
	original := marketSearchEndpoint
	marketSearchEndpoint = ""
	t.Cleanup(func() { marketSearchEndpoint = original })
	// host 保存平台请求实际发往的主机名。
	var host string
	// client 是只走内存传输的行情搜索客户端。
	client := newMarketSearchTransportClient(roundTripFunc(func(request *http.Request) (*http.Response, error) {
		host = request.URL.Host
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ret":["SUCCESS::调用成功"],"data":{}}`)),
			Request:    request,
		}, nil
	}))
	// page、err 保存搜索结果与失败原因。
	page, err := client.SearchMarketItems(context.Background(), "unb=123; _m_h5_tk=token_1", "耳机", 1)
	if err != nil || page == nil {
		t.Fatalf("空端点必须回落到官方地址并成功: page=%+v err=%v", page, err)
	}
	if host != "h5api.m.goofish.com" {
		t.Fatalf("空端点必须回落到官方主机: %q", host)
	}
}

// TestMarketSearchRejectsMalformedEndpoint 验证端点无法解析为 URL 时直接失败且不发出任何平台请求。
// 端点配置错误属于部署故障：先构造请求再失败，等于把一个注定无效的地址交给传输层去重试。
func TestMarketSearchRejectsMalformedEndpoint(t *testing.T) {
	// original 是替换前的官方端点，清理回调负责恢复它。
	original := marketSearchEndpoint
	marketSearchEndpoint = "://"
	t.Cleanup(func() { marketSearchEndpoint = original })
	// requests 统计平台请求次数；端点无法解析时必须一个请求都不发。
	var requests atomic.Int32
	// client 是只走内存传输的行情搜索客户端。
	client := newMarketSearchTransportClient(roundTripFunc(func(*http.Request) (*http.Response, error) {
		requests.Add(1)
		return nil, errors.New("端点无法解析时不应发出请求")
	}))
	// page、err 保存搜索结果与失败原因。
	page, err := client.SearchMarketItems(context.Background(), "unb=123; _m_h5_tk=token_1", "耳机", 1)
	if err == nil || page != nil {
		t.Fatalf("无法解析的端点必须直接失败: page=%+v err=%v", page, err)
	}
	if requests.Load() != 0 {
		t.Fatalf("端点无法解析时不得发出任何平台请求: %d", requests.Load())
	}
}

// TestMarketSearchReportsTransportFailure 验证传输层失败时底层错误沿错误链保留。
// 调用方需要据此区分「网络没通」与「平台拒绝」：把底层错误吞掉会让网络故障被误判成平台风控。
func TestMarketSearchReportsTransportFailure(t *testing.T) {
	// failure 是传输层固定返回的失败原因；它必须沿错误链保留，供调用方判定网络故障。
	failure := errors.New("模拟传输失败")
	// client 是只走内存传输的行情搜索客户端。
	client := newMarketSearchTransportClient(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, failure
	}))
	// page、err 保存搜索结果与失败原因。
	page, err := client.SearchMarketItems(context.Background(), "unb=123; _m_h5_tk=token_1", "耳机", 1)
	if !errors.Is(err, failure) || page != nil {
		t.Fatalf("传输失败必须保留底层错误链: page=%+v err=%v", page, err)
	}
}

// TestMarketSearchReportsBodyReadFailure 验证读取响应体失败时按解码错误分类并保留底层错误链。
// 读取中断既不是平台拒绝也不是令牌问题：分类错会让上层误入令牌刷新分支，白白多发一次平台请求。
func TestMarketSearchReportsBodyReadFailure(t *testing.T) {
	// failure 是响应体读取固定返回的失败原因；它必须沿错误链保留，供调用方判定读取故障。
	failure := errors.New("模拟读取响应失败")
	// client 是只走内存传输的行情搜索客户端。
	client := newMarketSearchTransportClient(roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(iotest.ErrReader(failure)),
			Request:    request,
		}, nil
	}))
	// page、err 保存搜索结果与失败原因。
	page, err := client.SearchMarketItems(context.Background(), "unb=123; _m_h5_tk=token_1", "耳机", 1)
	if !errors.Is(err, failure) || page != nil {
		t.Fatalf("读取响应失败必须保留底层错误链: page=%+v err=%v", page, err)
	}
	// kind、ok 保存错误链中解析出的 MTOP 失败分类及其存在性。
	kind, ok := MTopErrorKindOf(err)
	if !ok || kind != MTopErrorDecode {
		t.Fatalf("读取响应失败必须归类为解码错误: kind=%q ok=%v err=%v", kind, ok, err)
	}
}

// TestMarketSearchClassifiesHTTPStatusFailure 验证平台返回非 2xx 时按 HTTP 错误分类且不重试。
// 非 2xx 属于平台侧异常，重试只会放大请求频率；分类必须与令牌过期严格区分，否则会误入令牌刷新分支。
func TestMarketSearchClassifiesHTTPStatusFailure(t *testing.T) {
	// requests 统计平台请求次数；HTTP 状态异常不得触发令牌重试。
	var requests atomic.Int32
	// client 是只走内存传输的行情搜索客户端。
	client := newMarketSearchTransportClient(roundTripFunc(func(request *http.Request) (*http.Response, error) {
		requests.Add(1)
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ret":[],"data":{}}`)),
			Request:    request,
		}, nil
	}))
	// page、err 保存搜索结果与失败原因。
	page, err := client.SearchMarketItems(context.Background(), "unb=123; _m_h5_tk=token_1", "耳机", 1)
	if err == nil || page != nil {
		t.Fatalf("HTTP 状态异常必须失败: page=%+v err=%v", page, err)
	}
	// kind、ok 保存错误链中解析出的 MTOP 失败分类及其存在性。
	kind, ok := MTopErrorKindOf(err)
	if !ok || kind != MTopErrorHTTP {
		t.Fatalf("非 2xx 响应必须归类为 HTTP 错误: kind=%q ok=%v err=%v", kind, ok, err)
	}
	if requests.Load() != 1 {
		t.Fatalf("HTTP 状态异常不得重试: %d", requests.Load())
	}
}

// TestMarketSearchCountRejectsOversizedValues 验证超出 int32 的热度值被判定为无法解析。
// 超过 int32 的热度不可能是真实数据，放进去会溢出成负数并污染统计展示。
func TestMarketSearchCountRejectsOversizedValues(t *testing.T) {
	// cases 保存待验证的热度文本形态；wantOK 为 false 表示必须判定为无法解析。
	cases := []struct {
		// name 是当前形态的名称。
		name string
		// raw 是平台返回的原始热度文本。
		raw string
		// wantOK 表示该形态是否应解析成功。
		wantOK bool
	}{
		{name: "超出 int32 的纯数字", raw: "99999999999", wantOK: false},
		{name: "超出 int32 的万单位", raw: "3000000万", wantOK: false},
		{name: "恰好等于 int32 上限", raw: "2147483647", wantOK: true},
	}
	// current 是当前待验证的热度形态。
	for _, current := range cases {
		// count、ok 保存解析出的热度与是否可解析。
		count, ok := marketCount(current.raw)
		if ok != current.wantOK {
			t.Fatalf("%s 解析结果不符: count=%d ok=%v want=%v", current.name, count, ok, current.wantOK)
		}
	}
}
