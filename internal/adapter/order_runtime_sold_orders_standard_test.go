package adapter

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
)

// standardSoldFallbackFake 同时实现卖家工作台和通用已售接口，用来观察个人号回退是否发出。
type standardSoldFallbackFake struct {
	*orderRuntimeMTopFake
	// merchantErr 是卖家工作台第 1 页预置错误。
	merchantErr error
	// standardPage 是通用已售接口第 1 页预置结果。
	standardPage *mtop.SoldOrdersPage
	// merchantCalls 记录卖家工作台请求次数。
	merchantCalls int
	// standardCalls 记录通用已售接口请求次数。
	standardCalls int
	// lastStandardPage 是最近一次通用接口页码。
	lastStandardPage int
	// lastStandardSize 是最近一次通用接口页大小。
	lastStandardSize int
	// lastMerchantSize 是最近一次卖家工作台页大小。
	lastMerchantSize int
}

// FetchSoldOrdersPage 记录卖家工作台分页参数并返回预置错误。
func (f *standardSoldFallbackFake) FetchSoldOrdersPage(_ context.Context, _ string, _, pageSize int) (*mtop.SoldOrdersPage, error) {
	f.merchantCalls++
	f.lastMerchantSize = pageSize
	return nil, f.merchantErr
}

// FetchStandardSoldOrdersPage 记录通用已售接口只应收到的第 1 页和页大小。
func (f *standardSoldFallbackFake) FetchStandardSoldOrdersPage(_ context.Context, _ string, pageNumber, pageSize int) (*mtop.SoldOrdersPage, error) {
	f.standardCalls++
	f.lastStandardPage = pageNumber
	f.lastStandardSize = pageSize
	return f.standardPage, nil
}

// TestOrderRuntimeFallsBackToStandardSoldOrdersOnce 验证第 1 页无权限时只读通用接口 10 条，并标成不完整快照。
func TestOrderRuntimeFallsBackToStandardSoldOrdersOnce(t *testing.T) {
	// permissionErr 是卖家工作台明确返回的无权限错误。
	permissionErr := &mtop.MTopResponseError{API: "订单列表接口", Kind: mtop.MTopErrorSystem, Ret: []string{"PERMISSION_EXCEPTION::无权限访问"}}
	// fake 的通用接口仍报告有下一页，运行时也不得继续请求。
	fake := &standardSoldFallbackFake{
		orderRuntimeMTopFake: &orderRuntimeMTopFake{},
		merchantErr:          permissionErr,
		standardPage:         &mtop.SoldOrdersPage{NextPage: true, Items: []mtop.SoldOrder{{OrderID: "recent", OrderStatus: "pending_ship"}}},
	}
	// runtime 使用同时实现两个订单接口的替身。
	runtime := NewOrderRuntime(nil, OrderRuntimeHooks{Client: func() mtop.Client { return fake }}, nil, nil)
	// result、err 保存个人号回退后的订单和快照标记。
	result, err := runtime.FetchSoldOrders(context.Background(), &orderapp.PlatformRuntimeData{Value: "unb=101"})
	if err != nil || !result.PartialSnapshot || len(result.Orders) != 1 || result.Orders[0].OrderID != "recent" {
		t.Fatalf("回退结果异常: result=%+v err=%v", result, err)
	}
	if fake.merchantCalls != 1 || fake.lastMerchantSize != 30 || fake.standardCalls != 1 || fake.lastStandardPage != 1 || fake.lastStandardSize != 10 {
		t.Fatalf("回退请求次数或页大小错误: merchant=%d/%d standard=%d page=%d size=%d", fake.merchantCalls, fake.lastMerchantSize, fake.standardCalls, fake.lastStandardPage, fake.lastStandardSize)
	}
}

// TestOrderRuntimeDoesNotFallBackOnRiskOrUnsupportedClient 验证风控和不支持回退的客户端都保留原错误。
func TestOrderRuntimeDoesNotFallBackOnRiskOrUnsupportedClient(t *testing.T) {
	// riskErr 是凭证风控，禁止改走通用已售接口。
	riskErr := &mtop.MTopResponseError{API: "订单列表接口", Kind: mtop.MTopErrorRiskVerification, Ret: []string{"FAIL_SYS_USER_VALIDATE::RGV587_ERROR"}}
	// riskFake 若被回退，标准接口计数会增加。
	riskFake := &standardSoldFallbackFake{orderRuntimeMTopFake: &orderRuntimeMTopFake{}, merchantErr: riskErr, standardPage: &mtop.SoldOrdersPage{}}
	// riskRuntime 使用可回退客户端，但风控必须在回退前停止。
	riskRuntime := NewOrderRuntime(nil, OrderRuntimeHooks{Client: func() mtop.Client { return riskFake }}, nil, nil)
	// _, riskResultErr 保存风控同步错误。
	_, riskResultErr := riskRuntime.FetchSoldOrders(context.Background(), &orderapp.PlatformRuntimeData{Value: "unb=101"})
	if riskResultErr == nil || !mtop.IsRiskVerificationErr(riskResultErr) || riskFake.standardCalls != 0 {
		t.Fatalf("风控不应回退: err=%v standard=%d", riskResultErr, riskFake.standardCalls)
	}

	// permissionErr 是没有回退能力的替身应原样返回的无权限错误。
	permissionErr := &mtop.MTopResponseError{API: "订单列表接口", Kind: mtop.MTopErrorSystem, Ret: []string{"PERMISSION_EXCEPTION::无权限访问"}}
	// plainFake 只实现卖家工作台接口。
	plainFake := &soldRuntimePageFake{orderRuntimeMTopFake: &orderRuntimeMTopFake{}, fetch: func(context.Context, string, int, int) (*mtop.SoldOrdersPage, error) {
		return nil, permissionErr
	}}
	// plainRuntime 使用不能回退的客户端。
	plainRuntime := NewOrderRuntime(nil, OrderRuntimeHooks{Client: func() mtop.Client { return plainFake }}, nil, nil)
	// _, plainErr 保存原样返回的卖家工作台错误。
	_, plainErr := plainRuntime.FetchSoldOrders(context.Background(), &orderapp.PlatformRuntimeData{Value: "unb=101"})
	if plainErr == nil || !strings.Contains(plainErr.Error(), "PERMISSION_EXCEPTION") {
		t.Fatalf("不支持回退时应保留原错误: %v", plainErr)
	}
}

// TestOrderRuntimeStandardFallbackChecksEndpointIdentity 验证两端点身份冲突时不发出通用已售请求。
func TestOrderRuntimeStandardFallbackChecksEndpointIdentity(t *testing.T) {
	// standardCalls 统计通用已售接口实际收到的 HTTP 请求。
	standardCalls := 0
	// merchant 固定返回卖家工作台无权限。
	merchant := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"ret":["PERMISSION_EXCEPTION::无权限访问"]}`)
	}))
	defer merchant.Close()
	// standard 记录是否在身份冲突后仍被调用，并返回一页仍有下一页的订单。
	standard := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		standardCalls++
		_, _ = io.WriteString(w, `{"ret":["SUCCESS::调用成功"],"data":{"nextPage":true,"items":[{"bizOrderId":"recent","orderStatus":"2"}]}}`)
	}))
	defer standard.Close()
	// merchantHost、standardHost 是两个本地端点的主机名，用于按路径区分 Cookie 作用域。
	merchantHost := mustTestHost(t, merchant.URL)
	// standardHost 是通用已售替身的主机名。
	standardHost := mustTestHost(t, standard.URL)
	// client 同时覆盖两个本地端点，日志丢弃合成失败。
	client := &mtop.ClientImpl{HTTPClient: merchant.Client(), SoldOrdersURL: merchant.URL + "/merchant", SoldOrdersStandardURL: standard.URL + "/standard", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	// runtime 使用真实客户端，身份检查走与请求相同的端点。
	runtime := NewOrderRuntime(nil, OrderRuntimeHooks{Client: func() mtop.Client { return client }}, nil, nil)

	t.Run("conflict skips standard request", func(t *testing.T) {
		standardCalls = 0
		// detail 的完整 Jar 让卖家工作台和通用接口看到不同 unb。
		detail := soldIdentityDetail(merchantHost, standardHost, "101", "202")
		// _, err 保存身份冲突错误，冲突发生前不得打通用接口。
		_, err := runtime.FetchSoldOrders(context.Background(), detail)
		if err == nil || !strings.Contains(err.Error(), "身份") || strings.Contains(err.Error(), "101") || strings.Contains(err.Error(), "202") || standardCalls != 0 {
			t.Fatalf("身份冲突应拒绝且不请求通用接口: err=%v calls=%d", err, standardCalls)
		}
	})
	t.Run("same identity keeps partial snapshot", func(t *testing.T) {
		standardCalls = 0
		// detail 的两个作用域使用同一个 unb。
		detail := soldIdentityDetail(merchantHost, standardHost, "101", "101")
		// result、err 保存回退成功后的不完整快照。
		result, err := runtime.FetchSoldOrders(context.Background(), detail)
		if err != nil || !result.PartialSnapshot || result.SellerID != "101" || len(result.Orders) != 1 || result.Orders[0].OrderID != "recent" || standardCalls != 1 {
			t.Fatalf("相同身份应只回退一页: result=%+v err=%v calls=%d", result, err, standardCalls)
		}
	})
}

// soldIdentityDetail 构造按路径区分卖家工作台和通用接口身份的账号视图。
func soldIdentityDetail(merchantHost, standardHost, merchantUID, standardUID string) *orderapp.PlatformRuntimeData {
	// snapshot 把签名令牌放在闲鱼文档域，把 unb 按请求路径分开，避免两个端点共用同一个身份。
	snapshot := []cookierefresh.BrowserCookie{
		{Name: "_m_h5_tk", Value: "fixture_1", Domain: ".goofish.com", Path: "/"},
		{Name: "unb", Value: merchantUID, Domain: merchantHost, Path: "/merchant"},
		{Name: "unb", Value: standardUID, Domain: standardHost, Path: "/standard"},
	}
	return &orderapp.PlatformRuntimeData{Value: "sid=fixture", MetadataJSON: cookierefresh.MetadataWithSnapshot("", snapshot)}
}

// mustTestHost 返回本地 HTTP 替身的主机名，解析失败时终止测试。
func mustTestHost(t *testing.T, rawURL string) string {
	t.Helper()
	// endpoint、err 保存解析后的测试地址和错误。
	endpoint, err := url.Parse(rawURL)
	if err != nil || endpoint.Hostname() == "" {
		t.Fatalf("测试地址无效: %s", rawURL)
	}
	return endpoint.Hostname()
}
