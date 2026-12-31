package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeCreator 是用于测试 HTTP 服务契约与并发串行锁的内存破冰夹具。
type fakeCreator struct {
	// chatID 是成功场景返回的模拟会话 ID。
	chatID string
	// err 是失败场景返回的模拟错误。
	err error
	// delay 模拟浏览器操作耗时，用于验证串行互斥锁。
	delay time.Duration
	// inFlight 记录当前同时进入 CreateSession 的调用数。
	inFlight atomic.Int32
	// maxInFlight 记录观察到的最大并发进入数。
	maxInFlight atomic.Int32
	// lastAccountID 记录最后一次收到的账号 ID。
	lastAccountID string
	// lastItemID 记录最后一次收到的商品 ID。
	lastItemID string
	// lastSellerID 记录最后一次收到的卖家 ID。
	lastSellerID string
	// mu 保护最后一次收到的参数字段。
	mu sync.Mutex
}

// CreateSession 记录并发度与参数，并按配置延迟返回预设结果。
func (f *fakeCreator) CreateSession(ctx context.Context, accountID, itemID, sellerID string) (string, error) {
	// current 是当前并发进入破冰器的数量。
	current := f.inFlight.Add(1)
	defer f.inFlight.Add(-1)
	for {
		// prev 是历史最大并发度快照。
		prev := f.maxInFlight.Load()
		if current <= prev || f.maxInFlight.CompareAndSwap(prev, current) {
			break
		}
	}
	f.mu.Lock()
	f.lastAccountID = accountID
	f.lastItemID = itemID
	f.lastSellerID = sellerID
	f.mu.Unlock()
	if f.delay > 0 {
		// waitErr 保存模拟耗时等待期间的上下文取消错误。
		if waitErr := waitWithContext(ctx, f.delay); waitErr != nil {
			return "", &CreatorError{Code: errorCodeUnavailable, Message: "测试等待取消"}
		}
	}
	if f.err != nil {
		return "", f.err
	}
	return f.chatID, nil
}

// TestLoadConfigFromEnvAndLoopbackValidation 验证环境变量默认值与仅允许回环监听地址的安全约束。
func TestLoadConfigFromEnvAndLoopbackValidation(t *testing.T) {
	t.Setenv(envListenAddr, "")
	t.Setenv(envAPIKey, "")
	t.Setenv(envBrowserProfileDir, "")
	t.Setenv(envHeadless, "")
	t.Setenv(envActionTimeoutSeconds, "")
	// cfg、err 保存默认环境变量配置加载结果。
	cfg, err := loadConfigFromEnv()
	if err != nil {
		t.Fatalf("默认配置不应失败: %v", err)
	}
	if cfg.ListenAddr != defaultListenAddr || !cfg.Headless || cfg.ActionTimeout != defaultActionTimeout {
		t.Fatalf("默认配置不符预期: %+v", cfg)
	}
	// badAddrs 列出必须被拒绝的非回环或非法监听地址。
	badAddrs := []string{"0.0.0.0:59191", ":59191", "192.168.1.5:59191", "example.com:59191", "127.0.0.1:0", "not-a-host"}
	// badAddr 是当前待校验的非法监听地址。
	for _, badAddr := range badAddrs {
		// validateErr 保存非法监听地址校验结果。
		if validateErr := validateLoopbackListenAddr(badAddr); validateErr == nil {
			t.Fatalf("非法监听地址 %q 应被拒绝", badAddr)
		}
	}
	// goodAddrs 列出允许的回环监听地址。
	goodAddrs := []string{"127.0.0.1:59191", "localhost:59191", "[::1]:59191"}
	// goodAddr 是当前待校验的合法监听地址。
	for _, goodAddr := range goodAddrs {
		// validateErr 保存合法回环地址校验结果。
		if validateErr := validateLoopbackListenAddr(goodAddr); validateErr != nil {
			t.Fatalf("合法回环地址 %q 不应失败: %v", goodAddr, validateErr)
		}
	}
}

// TestServerHealthAuthAndCreateSession 验证健康检查、Bearer 鉴权失败不误报 auth_required 与正常创建会话。
func TestServerHealthAuthAndCreateSession(t *testing.T) {
	// fake 是返回带 @goofish 后缀 chat_id 的内存夹具。
	fake := &fakeCreator{chatID: "cid-7788@GooFish"}
	// srv 是启用了 Bearer 鉴权的待测 HTTP 服务。
	srv := newServer(Config{APIKey: "local-secret-key", BrowserProfileDir: "/tmp/test-profile"}, fake)
	// handler 是挂载路由后的 HTTP 处理器。
	handler := srv.Handler()

	// healthRec 是 GET /health 的响应记录器。
	healthRec := httptest.NewRecorder()
	// healthReq 是健康检查请求。
	healthReq := httptest.NewRequest(http.MethodGet, "/health", nil)
	handler.ServeHTTP(healthRec, healthReq)
	if healthRec.Code != http.StatusOK {
		t.Fatalf("健康检查状态码错误: %d", healthRec.Code)
	}
	// healthBody 保存解析后的健康检查响应，确保不泄露绝对路径。
	var healthBody healthResponse
	// healthErr 保存健康检查响应 JSON 解码结果。
	if healthErr := json.Unmarshal(healthRec.Body.Bytes(), &healthBody); healthErr != nil {
		t.Fatalf("健康检查响应解析失败: %v", healthErr)
	}
	if healthBody.Status != "ok" || !healthBody.ProfileConfigured || !healthBody.AuthEnabled {
		t.Fatalf("健康检查响应不符预期: %+v", healthBody)
	}

	// unauthRec 是缺失 Bearer Key 的请求响应记录器。
	unauthRec := httptest.NewRecorder()
	// unauthReq 是未携带鉴权头的创建会话请求。
	unauthReq := httptest.NewRequest(http.MethodPost, "/create-session", bytes.NewBufferString(`{"account_id":"a","item_id":"123","seller_id":"s"}`))
	handler.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("未鉴权状态码错误: %d", unauthRec.Code)
	}
	// unauthErrBody 保存未鉴权错误体，验证不会误返回 auth_required 触发账号风控熔断。
	var unauthErrBody errorResponse
	// decodeUnauthErr 保存未鉴权 JSON 解析结果。
	if decodeUnauthErr := json.Unmarshal(unauthRec.Body.Bytes(), &unauthErrBody); decodeUnauthErr != nil {
		t.Fatalf("未鉴权响应解析失败: %v", decodeUnauthErr)
	}
	if unauthErrBody.ErrorCode != errorCodeUnavailable {
		t.Fatalf("服务自身鉴权失败应返回 unavailable: %+v", unauthErrBody)
	}

	// badItemRec 是非法 item_id 的响应记录器。
	badItemRec := httptest.NewRecorder()
	// badItemReq 尝试注入非法字符到商品 ID。
	badItemReq := httptest.NewRequest(http.MethodPost, "/create-session", bytes.NewBufferString(`{"account_id":"a","item_id":"123&x=1","seller_id":"s"}`))
	badItemReq.Header.Set("Authorization", "Bearer local-secret-key")
	handler.ServeHTTP(badItemRec, badItemReq)
	if badItemRec.Code != http.StatusBadRequest {
		t.Fatalf("非法 item_id 应返回 400: %d", badItemRec.Code)
	}

	// okRec 是合法请求响应记录器。
	okRec := httptest.NewRecorder()
	// okReq 是携带正确 Bearer Key 与 @goofish 卖家 ID 的请求。
	okReq := httptest.NewRequest(http.MethodPost, "/create-session", bytes.NewBufferString(`{"account_id":"acc-1","item_id":"987654","seller_id":"seller-1@goofish"}`))
	okReq.Header.Set("Authorization", "Bearer local-secret-key")
	handler.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("创建会话状态码错误: %d body=%s", okRec.Code, okRec.Body.String())
	}
	// okBody 保存成功响应 JSON。
	var okBody createSessionResponse
	// decodeOKErr 保存成功响应解析结果。
	if decodeOKErr := json.Unmarshal(okRec.Body.Bytes(), &okBody); decodeOKErr != nil {
		t.Fatalf("成功响应解析失败: %v", decodeOKErr)
	}
	if okBody.ChatID != "cid-7788" {
		t.Fatalf("返回 chat_id 未去掉 @goofish: %q", okBody.ChatID)
	}
	if fake.lastAccountID != "acc-1" || fake.lastItemID != "987654" || fake.lastSellerID != "seller-1" {
		t.Fatalf("传递给破冰器的参数错误: acc=%q item=%q seller=%q", fake.lastAccountID, fake.lastItemID, fake.lastSellerID)
	}
}

// TestServerSerializesConcurrentRequests 验证并发请求被互斥锁严格串行化，不会同时操作同一浏览器目录。
func TestServerSerializesConcurrentRequests(t *testing.T) {
	// fake 注入短暂延迟以放大并发竞争检测窗口。
	fake := &fakeCreator{chatID: "cid-serial", delay: 30 * time.Millisecond}
	// srv 是待测破冰 HTTP 服务。
	srv := newServer(Config{}, fake)
	// handler 是挂载路由后的 HTTP 处理器。
	handler := srv.Handler()
	// wg 等待全部并发请求完成。
	var wg sync.WaitGroup
	// idx 是并发请求序号。
	for idx := 0; idx < 4; idx++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// rec 是当前请求响应记录器。
			rec := httptest.NewRecorder()
			// req 是当前并发创建会话请求。
			req := httptest.NewRequest(http.MethodPost, "/create-session", bytes.NewBufferString(`{"account_id":"a","item_id":"100","seller_id":"s"}`))
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("并发请求失败: %d %s", rec.Code, rec.Body.String())
			}
		}()
	}
	wg.Wait()
	// got 记录测试期间观察到的最大并发进入数。
	if got := fake.maxInFlight.Load(); got != 1 {
		t.Fatalf("串行锁失效，观察到最大并发=%d", got)
	}
}

// TestServerErrorCodeMapping 验证 auth_required/risk_required/未知错误的标准响应映射。
func TestServerErrorCodeMapping(t *testing.T) {
	// cases 列出待验证的错误映射场景。
	cases := []struct {
		// name 是场景名称。
		name string
		// creatorErr 是破冰器返回的错误。
		creatorErr error
		// wantStatus 是期望 HTTP 状态码。
		wantStatus int
		// wantCode 是期望 JSON error_code。
		wantCode string
	}{
		{name: "登录失效", creatorErr: &CreatorError{Code: errorCodeAuthRequired, Message: "需要登录"}, wantStatus: http.StatusUnauthorized, wantCode: errorCodeAuthRequired},
		{name: "安全验证", creatorErr: &CreatorError{Code: errorCodeRiskRequired, Message: "触发滑块"}, wantStatus: http.StatusForbidden, wantCode: errorCodeRiskRequired},
		{name: "未知内部错误", creatorErr: errors.New("boom"), wantStatus: http.StatusServiceUnavailable, wantCode: errorCodeUnavailable},
	}
	// tc 是当前错误映射用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// srv 注入返回预设错误的夹具。
			srv := newServer(Config{}, &fakeCreator{err: tc.creatorErr})
			// rec 是响应记录器。
			rec := httptest.NewRecorder()
			// req 是合法创建会话请求。
			req := httptest.NewRequest(http.MethodPost, "/create-session", bytes.NewBufferString(`{"account_id":"a","item_id":"100","seller_id":"s"}`))
			srv.Handler().ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("状态码错误: got=%d want=%d", rec.Code, tc.wantStatus)
			}
			// body 保存解析后的错误响应体。
			var body errorResponse
			// decodeErr 保存 JSON 解码结果。
			if decodeErr := json.Unmarshal(rec.Body.Bytes(), &body); decodeErr != nil {
				t.Fatalf("响应解析失败: %v", decodeErr)
			}
			if body.ErrorCode != tc.wantCode {
				t.Fatalf("error_code 错误: got=%q want=%q", body.ErrorCode, tc.wantCode)
			}
		})
	}
}

// TestExtractChatIDAndClassifyURL 验证会话 ID URL 解析、@goofish 去后缀与登录/风控地址识别。
func TestExtractChatIDAndClassifyURL(t *testing.T) {
	// urlCases 列出待提取会话 ID 的 URL 样例。
	urlCases := []struct {
		// raw 是原始聊天页 URL。
		raw string
		// want 是期望提取出的归一化会话 ID。
		want string
	}{
		{"https://www.goofish.com/im?sessionId=abc12345@goofish", "abc12345"},
		{"https://www.goofish.com/im?cid=99887766@GOOFISH", "99887766"},
		{"https://www.goofish.com/im/chat/sess_001@goofish", "sess_001"},
		{"https://www.goofish.com/item?id=12345", ""},
	}
	// uc 是当前 URL 提取用例。
	for _, uc := range urlCases {
		// got 保存 URL 解析并归一化后的会话 ID。
		if got := extractChatIDFromURL(uc.raw); got != uc.want {
			t.Fatalf("extractChatIDFromURL(%q)=%q want %q", uc.raw, got, uc.want)
		}
	}
	// got 保存登录页 URL 的分类结果。
	if got := classifyRiskOrAuthURL("https://login.taobao.com/member/login.jhtml"); got != errorCodeAuthRequired {
		t.Fatalf("登录页识别错误: %q", got)
	}
	// got 保存风控拦截页 URL 的分类结果。
	if got := classifyRiskOrAuthURL("https://h5api.m.goofish.com/h5/deny/punish"); got != errorCodeRiskRequired {
		t.Fatalf("风控页识别错误: %q", got)
	}
	// got 保存正常商品页 URL 的分类结果。
	if got := classifyRiskOrAuthURL("https://www.goofish.com/item?id=1"); got != "" {
		t.Fatalf("正常商品页不应误判: %q", got)
	}
}
