package alibaba1688

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestBuildAuthorizeURLAndRedirectValidation 验证授权链接构造与回调地址安全边界。
func TestBuildAuthorizeURLAndRedirectValidation(t *testing.T) {
	// authURL、err 保存默认回调模式下的授权 URL。
	authURL, err := BuildAuthorizeURL("123456", "", "state-abc")
	if err != nil {
		t.Fatalf("生成默认授权 URL 失败: %v", err)
	}
	// parsed、parseErr 保存解析后的授权 URL。
	parsed, parseErr := url.Parse(authURL)
	if parseErr != nil {
		t.Fatalf("解析授权 URL 失败: %v", parseErr)
	}
	if parsed.Host != "auth.1688.com" || parsed.Path != "/oauth/authorize" {
		t.Fatalf("授权页地址异常: %s", authURL)
	}
	// query 保存查询参数集合。
	query := parsed.Query()
	if query.Get("client_id") != "123456" || query.Get("site") != "1688" || query.Get("redirect_uri") != DefaultClientRedirectURI || query.Get("state") != "state-abc" {
		t.Fatalf("授权查询参数异常: %v", query)
	}

	// 非 HTTPS 且非本机回环的回调地址必须拒绝。
	if _, badErr := NormalizeOAuthRedirectURI("http://example.com/callback"); badErr == nil {
		t.Fatal("期望拒绝明文公网 HTTP 回调地址")
	}
	// 本机回环与 OOB 模式允许通过。
	if _, okErr := NormalizeOAuthRedirectURI("http://127.0.0.1:59188/api/v1/settings/sourcing/1688/oauth/callback"); okErr != nil {
		t.Fatalf("期望允许本机回环回调地址: %v", okErr)
	}
	// oobErr 检查 OOB 模式回调地址是否被允许。
	if _, oobErr := NormalizeOAuthRedirectURI(OOBRedirectURI); oobErr != nil {
		t.Fatalf("期望允许 OOB 模式: %v", oobErr)
	}
}

// TestExtractAuthCode 验证从纯 code 或完整回调链接提取授权码与 state。
func TestExtractAuthCode(t *testing.T) {
	// code、state、err 保存从完整 URL 提取的结果。
	code, state, err := ExtractAuthCode("https://auth.1688.com/auth/authCode.htm?code=demo-code-1&state=st-9")
	if err != nil || code != "demo-code-1" || state != "st-9" {
		t.Fatalf("提取回调 URL 失败: code=%q state=%q err=%v", code, state, err)
	}
	// rawCode、rawState、rawErr 保存从纯授权码提取的结果。
	rawCode, rawState, rawErr := ExtractAuthCode("  demo-code-2  ")
	if rawErr != nil || rawCode != "demo-code-2" || rawState != "" {
		t.Fatalf("提取纯授权码失败: code=%q state=%q err=%v", rawCode, rawState, rawErr)
	}
	// urlErr 表示缺少 code 参数时的拒绝错误。
	if _, _, urlErr := ExtractAuthCode("https://auth.1688.com/auth/authCode.htm?state=only-state"); urlErr == nil {
		t.Fatal("期望拒绝缺少 code 参数的回调 URL")
	}
}

// TestExchangeAndRefreshToken 验证授权码换票、刷新令牌与错误脱敏。
func TestExchangeAndRefreshToken(t *testing.T) {
	// fixedNow 为固定测试时钟。
	fixedNow := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	// secretSentinel 用于验证任何错误都不会泄露 AppSecret。
	secretSentinel := "secret-do-not-leak"
	// seenForms 保存服务器收到的最近一次表单。
	var seenForms []url.Values

	// srv 模拟 1688 官方 getToken 端点。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/"+OAuthGetTokenPath+"/app-key-1" {
			t.Errorf("收到非预期请求: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected", http.StatusNotFound)
			return
		}
		_ = r.ParseForm()
		seenForms = append(seenForms, r.PostForm)
		w.Header().Set("Content-Type", "application/json")
		switch r.PostForm.Get("grant_type") {
		case "authorization_code":
			_, _ = w.Write([]byte(`{"access_token":"tok-1","refresh_token":"ref-1","expires_in":"36000","refresh_token_timeout":"20270701120000+0800","memberId":"b2b-100"}`))
		case "refresh_token":
			_, _ = w.Write([]byte(`{"access_token":"tok-2","refresh_token":"ref-2","expires_in":7200,"refresh_token_timeout":"2027-08-01T00:00:00Z"}`))
		default:
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"code expired ` + secretSentinel + `"}`))
		}
	}))
	defer srv.Close()

	// cfg 是指向离线测试网关的 OAuth 配置。
	cfg := OAuthConfig{
		AppKey:     "app-key-1",
		AppSecret:  secretSentinel,
		GatewayURL: srv.URL,
		HTTPClient: srv.Client(),
		Now:        func() time.Time { return fixedNow },
	}

	// exchanged、exErr 保存授权码换取结果。
	exchanged, exErr := ExchangeCode(context.Background(), cfg, DefaultClientRedirectURI, "code-xyz")
	if exErr != nil {
		t.Fatalf("授权码换票失败: %v", exErr)
	}
	if exchanged.AccessToken != "tok-1" || exchanged.RefreshToken != "ref-1" || exchanged.MemberID != "b2b-100" {
		t.Fatalf("换票字段异常: %+v", exchanged)
	}
	if !exchanged.AccessTokenExpiresAt.Equal(fixedNow.Add(10 * time.Hour)) {
		t.Fatalf("access_token 过期时间异常: %v", exchanged.AccessTokenExpiresAt)
	}
	if exchanged.RefreshTokenExpiresAt.IsZero() {
		t.Fatal("期望成功解析 refresh_token_timeout")
	}

	// refreshed、refErr 保存刷新令牌结果。
	refreshed, refErr := RefreshToken(context.Background(), cfg, "ref-1")
	if refErr != nil {
		t.Fatalf("刷新令牌失败: %v", refErr)
	}
	if refreshed.AccessToken != "tok-2" || refreshed.RefreshToken != "ref-2" {
		t.Fatalf("刷新字段异常: %+v", refreshed)
	}
	if !refreshed.AccessTokenExpiresAt.Equal(fixedNow.Add(2 * time.Hour)) {
		t.Fatalf("刷新后过期时间异常: %v", refreshed.AccessTokenExpiresAt)
	}
	if len(seenForms) != 2 || seenForms[0].Get("need_refresh_token") != "true" || seenForms[1].Get("refresh_token") != "ref-1" {
		t.Fatalf("提交表单参数异常: %+v", seenForms)
	}

	// 验证上游 invalid_grant 错误分类正确且不泄露敏感值。
	_, err := requestOAuthToken(context.Background(), cfg, url.Values{"grant_type": {"unknown"}})
	if err == nil {
		t.Fatal("期望 invalid_grant 返回错误")
	}
	// apiErr 是脱敏结构化错误。
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != ErrKindTokenInvalid {
		t.Fatalf("期望归类为 token_invalid，实际: %v", err)
	}
	if strings.Contains(apiErr.Message, secretSentinel) {
		t.Fatalf("脱敏错误泄露了 AppSecret: %q", apiErr.Message)
	}
}
