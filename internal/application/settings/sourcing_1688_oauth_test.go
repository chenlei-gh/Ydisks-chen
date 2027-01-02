package settings

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

// sourcing1688OAuthFake 是 1688 官方 OAuth2 客户端的内存测试替身。
type sourcing1688OAuthFake struct {
	// exchangeCalls 记录换票调用次数。
	exchangeCalls int
	// refreshCalls 记录刷新调用次数。
	refreshCalls int
	// lastRedirect 记录最近一次换票使用的回调地址。
	lastRedirect string
	// lastCode 记录最近一次换票使用的授权码。
	lastCode string
	// lastRefreshToken 记录最近一次刷新传入的刷新令牌。
	lastRefreshToken string
	// exchangeToken 是换票返回结果。
	exchangeToken Sourcing1688OAuthToken
	// exchangeErr 是换票模拟错误。
	exchangeErr error
	// refreshTokenResult 是刷新返回结果。
	refreshTokenResult Sourcing1688OAuthToken
	// refreshErr 是刷新模拟错误。
	refreshErr error
}

// BuildAuthorizeURL 构造包含测试参数的模拟 1688 官方授权链接。
func (f *sourcing1688OAuthFake) BuildAuthorizeURL(appKey, redirectURI, state string) (string, error) {
	// query 保存授权 URL 查询参数。
	query := url.Values{}
	query.Set("client_id", appKey)
	query.Set("site", "1688")
	query.Set("redirect_uri", redirectURI)
	query.Set("state", state)
	return "https://auth.1688.com/oauth/authorize?" + query.Encode(), nil
}

// NormalizeOAuthRedirectURI 校验并回退默认回调地址。
func (f *sourcing1688OAuthFake) NormalizeOAuthRedirectURI(raw string) (string, error) {
	// trimmed 保存去空白后的回调地址。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultAlibaba1688OAuthRedirectURI, nil
	}
	if strings.HasPrefix(trimmed, "http://127.0.0.1") || strings.HasPrefix(trimmed, "https://") || trimmed == "urn:ietf:wg:oauth:2.0:oob" {
		return trimmed, nil
	}
	return "", &Sourcing1688TestError{Kind: "config_error", Message: "回调地址不合法"}
}

// ExtractAuthCode 解析纯授权码或完整回调 URL。
func (f *sourcing1688OAuthFake) ExtractAuthCode(rawInput string) (string, string, error) {
	// trimmed 保存去空白后的输入文本。
	trimmed := strings.TrimSpace(rawInput)
	if trimmed == "" {
		return "", "", &Sourcing1688TestError{Kind: "config_error", Message: "授权码为空"}
	}
	if strings.HasPrefix(trimmed, "https://") || strings.HasPrefix(trimmed, "http://") {
		// parsed、err 保存 URL 解析结果。
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return "", "", &Sourcing1688TestError{Kind: "config_error", Message: "回调 URL 无效"}
		}
		// code 保存 URL 中的授权码。
		code := strings.TrimSpace(parsed.Query().Get("code"))
		if code == "" {
			return "", "", &Sourcing1688TestError{Kind: "config_error", Message: "缺少 code"}
		}
		return code, strings.TrimSpace(parsed.Query().Get("state")), nil
	}
	return trimmed, "", nil
}

// ExchangeCode 记录入参并返回预设令牌或错误。
func (f *sourcing1688OAuthFake) ExchangeCode(_ context.Context, _ Sourcing1688Credentials, redirectURI, code string) (Sourcing1688OAuthToken, error) {
	f.exchangeCalls++
	f.lastRedirect = redirectURI
	f.lastCode = code
	if f.exchangeErr != nil {
		return Sourcing1688OAuthToken{}, f.exchangeErr
	}
	return f.exchangeToken, nil
}

// RefreshToken 记录入参并返回预设续期令牌或错误。
func (f *sourcing1688OAuthFake) RefreshToken(_ context.Context, _ Sourcing1688Credentials, refreshToken string) (Sourcing1688OAuthToken, error) {
	f.refreshCalls++
	f.lastRefreshToken = refreshToken
	if f.refreshErr != nil {
		return Sourcing1688OAuthToken{}, f.refreshErr
	}
	return f.refreshTokenResult, nil
}

// TestSourcing1688OAuthFlowAndStateEnforcement 验证授权链接、一次性 state 防 CSRF/重放以及原始 code 换票。
func TestSourcing1688OAuthFlowAndStateEnforcement(t *testing.T) {
	// fixedTime 是固定测试时间（UTC）。
	fixedTime := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	// repo 是内存仓储替身。
	repo := newSourcing1688RepoFake()
	repo.secrets[Alibaba1688AppKeySetting] = "test-app-key"
	repo.secrets[Alibaba1688AppSecretSetting] = "test-app-secret"
	// oauthFake 是模拟的 OAuth 客户端。
	oauthFake := &sourcing1688OAuthFake{
		exchangeToken: Sourcing1688OAuthToken{
			AccessToken:           "new-access-secret",
			RefreshToken:          "new-refresh-secret",
			AccessTokenExpiresAt:  fixedTime.Add(10 * time.Hour),
			RefreshTokenExpiresAt: fixedTime.Add(180 * 24 * time.Hour),
			MemberID:              "member-123",
		},
	}
	// svc 是被测服务实例。
	svc := NewSourcing1688ServiceWithOAuth(repo, &sourcing1688TesterFake{}, oauthFake)
	svc.now = func() time.Time { return fixedTime }

	// start、startErr 发起官方授权并提取 state。
	start, startErr := svc.StartOAuth(context.Background(), 7, "https://example.test/api/v1/settings/sourcing/1688/oauth/callback")
	if startErr != nil {
		t.Fatalf("StartOAuth 失败: %v", startErr)
	}
	// parsedURL、parseErr 解析生成的授权页 URL。
	parsedURL, parseErr := url.Parse(start.AuthorizeURL)
	if parseErr != nil {
		t.Fatalf("授权 URL 非法: %v", parseErr)
	}
	// state 是授权链接中绑定的一次性状态码。
	state := parsedURL.Query().Get("state")
	if state == "" {
		t.Fatalf("授权 URL 缺少 state")
	}

	// callback 模式必须携带 state。
	if _, err := svc.CompleteOAuth(context.Background(), 7, Sourcing1688OAuthCompleteInput{
		CodeOrURL:    "raw-code-no-state",
		RequireState: true,
	}); !errors.Is(err, ErrInvalidSourcing1688Config) {
		t.Fatalf("缺少 state 的回调应拒绝，实际: %v", err)
	}

	// 其他管理员不能消费他人的 state。
	if _, err := svc.CompleteOAuth(context.Background(), 99, Sourcing1688OAuthCompleteInput{
		CodeOrURL:    "code-other-user",
		State:        state,
		RequireState: true,
	}); !errors.Is(err, ErrInvalidSourcing1688Config) {
		t.Fatalf("跨用户消费 state 应拒绝，实际: %v", err)
	}

	// 重新发起并用完整回调 URL 完成换票。
	start2, err := svc.StartOAuth(context.Background(), 7, "")
	if err != nil {
		t.Fatalf("第二次 StartOAuth 失败: %v", err)
	}
	// parsed2、err 解析第二次生成的官方授权 URL。
	parsed2, err := url.Parse(start2.AuthorizeURL)
	if err != nil {
		t.Fatalf("解析第二次授权 URL 失败: %v", err)
	}
	// state2 是第二次生成的有效一次性状态码。
	state2 := parsed2.Query().Get("state")
	// callbackURL 模拟浏览器回跳后的完整 URL。
	callbackURL := "https://example.test/api/v1/settings/sourcing/1688/oauth/callback?code=auth-code-001&state=" + url.QueryEscape(state2)
	// done、completeErr 执行回调换票。
	done, completeErr := svc.CompleteOAuth(context.Background(), 7, Sourcing1688OAuthCompleteInput{
		CodeOrURL:    callbackURL,
		RequireState: true,
	})
	if completeErr != nil {
		t.Fatalf("CompleteOAuth 失败: %v", completeErr)
	}
	if !done.Status.AccessTokenConfigured || !done.Status.RefreshTokenConfigured {
		t.Fatalf("换票后应标记 AccessToken 与 RefreshToken 均已配置: %+v", done.Status)
	}
	if done.OAuthMemberID != "member-123" || oauthFake.lastCode != "auth-code-001" {
		t.Fatalf("换票结果不符合预期: done=%+v code=%s", done, oauthFake.lastCode)
	}
	if repo.secrets[Alibaba1688AccessTokenSetting] != "new-access-secret" || repo.secrets[Alibaba1688RefreshTokenSetting] != "new-refresh-secret" {
		t.Fatalf("令牌未按预期写入仓储")
	}

	// 重放同一 state 必须被拒绝。
	if _, replayErr := svc.CompleteOAuth(context.Background(), 7, Sourcing1688OAuthCompleteInput{
		CodeOrURL:    callbackURL,
		RequireState: true,
	}); !errors.Is(replayErr, ErrInvalidSourcing1688Config) {
		t.Fatalf("重放已消费 state 应拒绝，实际: %v", replayErr)
	}

	// 已登录管理员手动粘贴纯 code（无 state）应允许直接换票。
	if _, rawErr := svc.CompleteOAuth(context.Background(), 7, Sourcing1688OAuthCompleteInput{
		CodeOrURL:    "manual-raw-code",
		RequireState: false,
	}); rawErr != nil {
		t.Fatalf("粘贴纯 code 换票失败: %v", rawErr)
	}
	if oauthFake.lastCode != "manual-raw-code" {
		t.Fatalf("未传递手动 code: %s", oauthFake.lastCode)
	}
}

// TestSourcing1688OAuthRefreshRotationAndAutoRefresh 验证手动续期轮换与过期前静默自动续期。
func TestSourcing1688OAuthRefreshRotationAndAutoRefresh(t *testing.T) {
	// fixedTime 是固定当前时间（UTC）。
	fixedTime := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	// repo 是内存仓储替身。
	repo := newSourcing1688RepoFake()
	repo.secrets[Alibaba1688AppKeySetting] = "k-1"
	repo.secrets[Alibaba1688AppSecretSetting] = "s-1"
	repo.secrets[Alibaba1688AccessTokenSetting] = "old-access"
	repo.secrets[Alibaba1688RefreshTokenSetting] = "old-refresh"
	repo.values[Alibaba1688AccessTokenExpiresAtSetting] = fixedTime.Add(3 * time.Minute).Format(time.RFC3339)

	// testerFake 记录只读探测实际拿到的令牌。
	testerFake := &sourcing1688TesterFake{
		snapshot: Sourcing1688ProductSnapshot{
			ProductID: "123456",
			Title:     "测试货源",
			SKUCount:  2,
			FetchedAt: fixedTime,
		},
	}
	// oauthFake 模拟返回新 AccessToken 与新 RefreshToken。
	oauthFake := &sourcing1688OAuthFake{
		refreshTokenResult: Sourcing1688OAuthToken{
			AccessToken:          "fresh-access",
			RefreshToken:         "rotated-refresh",
			AccessTokenExpiresAt: fixedTime.Add(10 * time.Hour),
		},
	}
	// svc 是被测服务实例。
	svc := NewSourcing1688ServiceWithOAuth(repo, testerFake, oauthFake)
	svc.now = func() time.Time { return fixedTime }

	// 距过期不足 5 分钟，TestConnection 应先自动续期并使用新令牌请求。
	res, err := svc.TestConnection(context.Background(), 5, Sourcing1688TestInput{ProductID: "123456"})
	if err != nil || !res.Success {
		t.Fatalf("自动续期后的连接测试失败: res=%+v err=%v", res, err)
	}
	if oauthFake.refreshCalls != 1 || oauthFake.lastRefreshToken != "old-refresh" {
		t.Fatalf("自动续期未按预期触发: calls=%d", oauthFake.refreshCalls)
	}
	if testerFake.lastCreds.AccessToken != "fresh-access" {
		t.Fatalf("连接测试未使用续期后的新令牌: %s", testerFake.lastCreds.AccessToken)
	}
	if repo.secrets[Alibaba1688RefreshTokenSetting] != "rotated-refresh" {
		t.Fatalf("未覆盖轮换后的新 RefreshToken")
	}

	// 新令牌尚有 10 小时有效期，再次 TestConnection 不应重复触发续期。
	if _, err := svc.TestConnection(context.Background(), 5, Sourcing1688TestInput{ProductID: "123456"}); err != nil {
		t.Fatalf("第二次连接测试失败: %v", err)
	}
	if oauthFake.refreshCalls != 1 {
		t.Fatalf("令牌充足时不应触发自动续期，实际 calls=%d", oauthFake.refreshCalls)
	}

	// 手动续期且上游未返回新 RefreshToken 时，必须保留已有 RefreshToken。
	oauthFake.refreshTokenResult = Sourcing1688OAuthToken{
		AccessToken:          "manual-access",
		RefreshToken:         "",
		AccessTokenExpiresAt: fixedTime.Add(10 * time.Hour),
	}
	// err 记录手动续期接口返回的错误。
	if _, err := svc.RefreshOAuth(context.Background(), 5); err != nil {
		t.Fatalf("手动续期失败: %v", err)
	}
	if repo.secrets[Alibaba1688AccessTokenSetting] != "manual-access" {
		t.Fatalf("手动续期未保存新 AccessToken")
	}
	if repo.secrets[Alibaba1688RefreshTokenSetting] != "rotated-refresh" {
		t.Fatalf("上游未返回新 RefreshToken 时不应清空旧值")
	}

	// 清空凭据必须一并清除 RefreshToken 与 OAuth 元数据及待消费 state。
	if _, err := svc.StartOAuth(context.Background(), 5, ""); err != nil {
		t.Fatalf("清空前发起 StartOAuth 失败: %v", err)
	}
	// err 记录清空全部凭据与待消费 state 时的错误。
	if _, err := svc.Save(context.Background(), 5, Sourcing1688UpdateInput{Clear: true}); err != nil {
		t.Fatalf("清空凭据失败: %v", err)
	}
	if repo.secrets[Alibaba1688RefreshTokenSetting] != "" {
		t.Fatalf("清空后 RefreshToken 仍残留")
	}
	if len(svc.oauthStates) != 0 {
		t.Fatalf("清空后内存 OAuth state 仍残留")
	}
}
