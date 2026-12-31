package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	chatapp "xianyu-go/internal/application/chat"
)

// TestNewHTTPSessionCreatorFromEnvAndValidation 验证环境变量开关与仅允许回环地址的安全约束。
func TestNewHTTPSessionCreatorFromEnvAndValidation(t *testing.T) {
	t.Setenv(EnvProactiveSessionCreatorURL, "")
	t.Setenv(EnvProactiveSessionCreatorAPIKey, "")
	// emptyCreator、emptyErr 保存未配置地址时的默认构造结果。
	emptyCreator, emptyErr := NewHTTPSessionCreatorFromEnv()
	if emptyErr != nil || emptyCreator != nil {
		t.Fatalf("未配置 URL 应保持 nil: creator=%v err=%v", emptyCreator, emptyErr)
	}
	// invalidURLs 列出所有必须拒绝的非回环、伪装域名或非法协议地址。
	invalidURLs := []string{
		"ftp://127.0.0.1:59191",
		"http://example.com:59191",
		"http://127.0.0.1.evil.com:59191",
		"http://0.0.0.0:59191",
		"http://user:pass@127.0.0.1:59191",
		"http://127.0.0.1:59191?x=1",
		"http://127.0.0.1:59191#frag",
		"http://192.168.1.10:59191",
	}
	// rawURL 是当前待校验的非法地址用例。
	for _, rawURL := range invalidURLs {
		// creator、err 保存非法地址校验结果。
		creator, err := NewHTTPSessionCreator(HTTPSessionCreatorConfig{BaseURL: rawURL})
		if creator != nil || !errors.Is(err, ErrSessionCreatorInvalidConfig) {
			t.Fatalf("非法地址 %q 应被拒绝: creator=%v err=%v", rawURL, creator, err)
		}
	}
	// validURLs 列出所有合法回环地址形式。
	validURLs := []string{
		"http://127.0.0.1:59191",
		"http://127.0.0.1:59191/",
		"http://localhost:59191/prefix/",
		"http://[::1]:59191",
	}
	// validURL 是当前待校验的合法地址用例。
	for _, validURL := range validURLs {
		// creator、err 保存合法回环地址构造结果。
		creator, err := NewHTTPSessionCreator(HTTPSessionCreatorConfig{BaseURL: validURL})
		if err != nil || creator == nil {
			t.Fatalf("合法回环地址 %q 不应失败: creator=%v err=%v", validURL, creator, err)
		}
		if !strings.HasSuffix(creator.endpoint, "/create-session") || strings.Contains(creator.endpoint, "//create-session") {
			t.Fatalf("endpoint 拼接异常: %q", creator.endpoint)
		}
	}
}

// TestHTTPSessionCreatorSuccessAndBearer 验证成功请求路径、Bearer 请求头与 @goofish 后缀归一化。
func TestHTTPSessionCreatorSuccessAndBearer(t *testing.T) {
	// gotAuth 记录服务端收到的 Authorization 请求头。
	var gotAuth string
	// gotPath 记录服务端收到的请求路径。
	var gotPath string
	// gotMethod 记录服务端收到的 HTTP 方法。
	var gotMethod string
	// gotBody 记录服务端解析出的请求参数。
	var gotBody sessionCreatorRequest
	// server 是本机 httptest 模拟破冰服务。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		gotMethod = r.Method
		// decodeErr 保存请求 JSON 解码结果。
		if decodeErr := json.NewDecoder(r.Body).Decode(&gotBody); decodeErr != nil {
			t.Errorf("请求体解码失败: %v", decodeErr)
		}
		w.Header().Set("Content-Type", "application/json")
		// encodeErr 保存模拟成功响应写入结果。
		if encodeErr := json.NewEncoder(w).Encode(map[string]string{"chat_id": "  cid-9001@GooFish  "}); encodeErr != nil {
			t.Errorf("响应写入失败: %v", encodeErr)
		}
	}))
	defer server.Close()

	t.Setenv(EnvProactiveSessionCreatorURL, server.URL)
	t.Setenv(EnvProactiveSessionCreatorAPIKey, "test-local-secret")
	// creator、createErr 保存通过环境变量构建的会话创建器。
	creator, createErr := NewHTTPSessionCreatorFromEnv()
	if createErr != nil || creator == nil {
		t.Fatalf("构建会话创建器失败: creator=%v err=%v", creator, createErr)
	}
	// chatID、err 保存创建会话调用返回值。
	chatID, err := creator.CreateSession(context.Background(), "acc-1", "item-2", "seller-3@goofish")
	if err != nil {
		t.Fatalf("CreateSession 返回意外错误: %v", err)
	}
	if chatID != "cid-9001" {
		t.Fatalf("chat_id 未去 @goofish 后缀: %q", chatID)
	}
	if gotMethod != http.MethodPost || gotPath != "/create-session" {
		t.Fatalf("请求方法或路径错误: %s %s", gotMethod, gotPath)
	}
	if gotAuth != "Bearer test-local-secret" {
		t.Fatalf("Authorization 头错误: %q", gotAuth)
	}
	if gotBody.AccountID != "acc-1" || gotBody.ItemID != "item-2" || gotBody.SellerID != "seller-3" {
		t.Fatalf("请求体参数错误: %+v", gotBody)
	}
}

// TestHTTPSessionCreatorErrorMapping 验证 auth_required/risk_required 触发熔断且 unavailable/异常响应不触发熔断。
func TestHTTPSessionCreatorErrorMapping(t *testing.T) {
	// cases 覆盖各类错误码、坏 JSON、空 chat_id 与 HTTP 错误。
	cases := []struct {
		// name 是子用例名称。
		name string
		// status 是模拟响应 HTTP 状态码。
		status int
		// body 是模拟响应原始文本。
		body string
		// wantSentinel 是期望匹配的哨兵错误。
		wantSentinel error
		// wantRiskBlocked 表示是否必须同时匹配 ErrProactiveRiskBlocked。
		wantRiskBlocked bool
	}{
		{name: "需要登录触发熔断", status: http.StatusUnauthorized, body: `{"error_code":"auth_required","message":"检测到登录弹窗"}`, wantSentinel: ErrSessionCreatorAuthRequired, wantRiskBlocked: true},
		{name: "安全验证触发熔断", status: http.StatusForbidden, body: `{"error_code":"risk_required","message":"检测到滑块验证"}`, wantSentinel: ErrSessionCreatorRiskRequired, wantRiskBlocked: true},
		{name: "服务不可用不熔断", status: http.StatusServiceUnavailable, body: `{"error_code":"unavailable","message":"浏览器繁忙"}`, wantSentinel: ErrSessionCreatorUnavailable, wantRiskBlocked: false},
		{name: "200空chat_id不熔断", status: http.StatusOK, body: `{"chat_id":"@goofish"}`, wantSentinel: ErrSessionCreatorUnavailable, wantRiskBlocked: false},
		{name: "200坏JSON不熔断", status: http.StatusOK, body: `{bad`, wantSentinel: ErrSessionCreatorUnavailable, wantRiskBlocked: false},
		{name: "500无结构化错误不熔断", status: http.StatusInternalServerError, body: `internal error`, wantSentinel: ErrSessionCreatorUnavailable, wantRiskBlocked: false},
	}
	// tc 是当前错误映射测试场景。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// server 返回固定状态码与文本响应。
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				// writeErr 保存模拟响应体写入结果。
				if _, writeErr := w.Write([]byte(tc.body)); writeErr != nil {
					t.Errorf("写入响应失败: %v", writeErr)
				}
			}))
			defer server.Close()
			// creator、initErr 保存针对测试服务的创建器。
			creator, initErr := NewHTTPSessionCreator(HTTPSessionCreatorConfig{BaseURL: server.URL})
			if initErr != nil {
				t.Fatalf("构造创建器失败: %v", initErr)
			}
			// chatID、err 保存实际调用结果。
			chatID, err := creator.CreateSession(context.Background(), "acc-1", "item-1", "seller-1")
			if chatID != "" || !errors.Is(err, tc.wantSentinel) {
				t.Fatalf("返回值不符预期: chatID=%q err=%v want=%v", chatID, err, tc.wantSentinel)
			}
			if errors.Is(err, chatapp.ErrProactiveRiskBlocked) != tc.wantRiskBlocked {
				t.Fatalf("熔断判定不符预期: err=%v wantRiskBlocked=%v", err, tc.wantRiskBlocked)
			}
		})
	}
}

// TestHTTPSessionCreatorTimeout 验证超时场景返回不可用错误且不误触发风控熔断。
func TestHTTPSessionCreatorTimeout(t *testing.T) {
	// server 故意延迟超过客户端超时时间。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(150 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	// creator、initErr 保存配置了短超时的创建器。
	creator, initErr := NewHTTPSessionCreator(HTTPSessionCreatorConfig{
		BaseURL:    server.URL,
		HTTPClient: &http.Client{Timeout: 30 * time.Millisecond},
	})
	if initErr != nil {
		t.Fatalf("构造创建器失败: %v", initErr)
	}
	// chatID、err 保存超时调用结果。
	chatID, err := creator.CreateSession(context.Background(), "acc-1", "item-1", "seller-1")
	if chatID != "" || !errors.Is(err, ErrSessionCreatorUnavailable) || errors.Is(err, chatapp.ErrProactiveRiskBlocked) {
		t.Fatalf("超时应返回不可用且不熔断: chatID=%q err=%v", chatID, err)
	}
}
