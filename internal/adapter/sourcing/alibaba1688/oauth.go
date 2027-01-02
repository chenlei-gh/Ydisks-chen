package alibaba1688

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"xianyu-go/internal/netguard"
)

const (
	// DefaultAuthorizeURL 是 1688 官方开放平台 OAuth2 授权页面地址（用户在此扫码或确认授权）。
	DefaultAuthorizeURL = "https://auth.1688.com/oauth/authorize"
	// DefaultClientRedirectURI 是无需公网 HTTPS 回调域名的 1688 官方默认回调页，回跳 URL 查询参数携带 code。
	DefaultClientRedirectURI = "https://auth.1688.com/auth/authCode.htm"
	// OOBRedirectURI 是 1688 客户端授权文档支持的无跳转授权码展示模式。
	OOBRedirectURI = "urn:ietf:wg:oauth:2.0:oob"
	// OAuthGetTokenPath 是 1688 官方换取与刷新 access_token 的固定接口路径（不含 AppKey 尾段）。
	OAuthGetTokenPath = "http/1/system.oauth2/getToken"
	// DefaultAccessTokenTTLSeconds 是上游未返回 expires_in 时的 1688 access_token 默认有效期（10 小时）。
	DefaultAccessTokenTTLSeconds = 36000
	// alibabaTimeoutLayout 是 1688 返回 refresh_token_timeout 使用的标准时间格式。
	alibabaTimeoutLayout = "20060102150405-0700"
)

// OAuthConfig 描述 1688 官方 OAuth2 换取或刷新令牌所需的调用期配置。
type OAuthConfig struct {
	// AppKey 是开放平台应用标识。
	AppKey string
	// AppSecret 是开放平台应用密钥，绝不得写入日志或错误消息。
	AppSecret string
	// GatewayURL 是开放平台网关根地址；为空时使用 DefaultGatewayURL。
	GatewayURL string
	// Timeout 是单次 OAuth 请求超时；小于等于 0 时使用 DefaultTimeout。
	Timeout time.Duration
	// HTTPClient 是可选测试客户端；为空时默认使用 netguard.PublicHTTPClient。
	HTTPClient *http.Client
	// Now 是可选时间来源，便于确定性计算过期时间。
	Now func() time.Time
}

// OAuthToken 保存一次 OAuth2 换取或刷新成功后的令牌与非敏感过期元数据。
// AccessToken 与 RefreshToken 均为高敏感秘密，调用方须立即加密存库且严禁记录明文。
type OAuthToken struct {
	// AccessToken 是用于调用 1688 OpenAPI 的访问令牌（通常 10 小时有效）。
	AccessToken string
	// RefreshToken 是用于续期 AccessToken 的长时令牌；未返回时为空串。
	RefreshToken string
	// AccessTokenExpiresAt 是 AccessToken 预计过期时间（UTC）。
	AccessTokenExpiresAt time.Time
	// RefreshTokenExpiresAt 是 RefreshToken 过期时间（UTC）；上游未返回时为零值。
	RefreshTokenExpiresAt time.Time
	// MemberID 是授权对应的 1688 会员非敏感标识。
	MemberID string
}

// rawOAuthTokenResponse 映射 1688 getToken 接口返回的 JSON 结构。
type rawOAuthTokenResponse struct {
	// AccessToken 是访问令牌。
	AccessToken string `json:"access_token"`
	// RefreshToken 是长时刷新令牌。
	RefreshToken string `json:"refresh_token"`
	// ExpiresIn 是 access_token 有效秒数（上游可能是字符串或数字）。
	ExpiresIn json.RawMessage `json:"expires_in"`
	// RefreshTokenTimeout 是 refresh_token 过期时间文本。
	RefreshTokenTimeout string `json:"refresh_token_timeout"`
	// MemberID 是会员标识。
	MemberID string `json:"memberId"`
	// Error 是 OAuth 标准错误码字段。
	Error string `json:"error"`
	// ErrorCode 是开放平台网关错误码字段。
	ErrorCode json.RawMessage `json:"error_code"`
	// ErrorDescription 是 OAuth 错误描述字段（仅用于分类，不原文返回以防泄漏）。
	ErrorDescription string `json:"error_description"`
	// ErrorMessage 是网关错误描述字段（仅用于分类，不原文返回以防泄漏）。
	ErrorMessage string `json:"error_message"`
}

// BuildAuthorizeURL 构造 1688 官方 OAuth2 授权跳转链接（不含 AppSecret）。
func BuildAuthorizeURL(appKey, redirectURI, state string) (string, error) {
	// cleanKey 保存去空白后的开放平台 AppKey。
	cleanKey := strings.TrimSpace(appKey)
	if cleanKey == "" {
		return "", &APIError{Kind: ErrKindConfig, Message: "缺少 AppKey，无法生成 1688 授权链接"}
	}
	// cleanRedirect、redirectErr 保存校验后的回调地址。
	cleanRedirect, redirectErr := NormalizeOAuthRedirectURI(redirectURI)
	if redirectErr != nil {
		return "", redirectErr
	}
	// query 保存授权页查询参数。
	query := url.Values{}
	query.Set("client_id", cleanKey)
	query.Set("site", DefaultWebSite)
	query.Set("redirect_uri", cleanRedirect)
	// cleanState 保存可选的防 CSRF 状态码。
	if cleanState := strings.TrimSpace(state); cleanState != "" {
		query.Set("state", cleanState)
	}
	return DefaultAuthorizeURL + "?" + query.Encode(), nil
}

// NormalizeOAuthRedirectURI 校验 1688 OAuth 回调地址。
// 空值回退官方默认免公网回调页；自定义地址仅允许 https、本机回环 http 或标准 OOB URN。
func NormalizeOAuthRedirectURI(raw string) (string, error) {
	// trimmed 保存去空白后的候选回调地址。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultClientRedirectURI, nil
	}
	if trimmed == OOBRedirectURI {
		return trimmed, nil
	}
	// parsed、err 保存 URL 解析结果。
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return "", &APIError{Kind: ErrKindConfig, Message: "1688 OAuth 回调地址格式无效"}
	}
	if parsed.User != nil || parsed.Fragment != "" {
		return "", &APIError{Kind: ErrKindConfig, Message: "1688 OAuth 回调地址不得包含凭据或片段"}
	}
	// scheme 保存小写协议名。
	scheme := strings.ToLower(parsed.Scheme)
	// host 保存不含端口的主机名。
	host := strings.ToLower(parsed.Hostname())
	if scheme == "https" {
		return parsed.String(), nil
	}
	if scheme == "http" && (host == "127.0.0.1" || host == "localhost") {
		return parsed.String(), nil
	}
	return "", &APIError{Kind: ErrKindConfig, Message: "1688 OAuth 回调地址仅支持 HTTPS、本机回环地址或官方默认地址"}
}

// ExtractAuthCode 从纯授权码或完整回调 URL 中提取一次性 code 与可选 state。
func ExtractAuthCode(rawInput string) (string, string, error) {
	// trimmed 保存去空白后的用户输入。
	trimmed := strings.TrimSpace(rawInput)
	if trimmed == "" {
		return "", "", &APIError{Kind: ErrKindConfig, Message: "请粘贴 1688 授权码或完整回调链接"}
	}
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		// parsed、err 保存回调链接解析结果。
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return "", "", &APIError{Kind: ErrKindConfig, Message: "回调链接格式无效"}
		}
		// query 保存链接查询参数。
		query := parsed.Query()
		// code 保存 URL 中携带的授权码。
		code := strings.TrimSpace(query.Get("code"))
		if code == "" {
			return "", "", &APIError{Kind: ErrKindConfig, Message: "回调链接中未包含 code 参数"}
		}
		return code, strings.TrimSpace(query.Get("state")), nil
	}
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return "", "", &APIError{Kind: ErrKindConfig, Message: "授权码格式无效"}
	}
	return trimmed, "", nil
}

// ExchangeCode 使用一次性授权码向 1688 官方网关换取 access_token 与 refresh_token（无需 _aop_signature）。
func ExchangeCode(ctx context.Context, cfg OAuthConfig, redirectURI, code string) (OAuthToken, error) {
	// cleanCode 保存去空白后的授权码。
	cleanCode := strings.TrimSpace(code)
	if cleanCode == "" {
		return OAuthToken{}, &APIError{Kind: ErrKindConfig, Message: "授权码不能为空"}
	}
	// cleanRedirect、redirectErr 保存校验后的回调地址。
	cleanRedirect, redirectErr := NormalizeOAuthRedirectURI(redirectURI)
	if redirectErr != nil {
		return OAuthToken{}, redirectErr
	}
	// form 构造授权码换令牌表单参数。
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("need_refresh_token", "true")
	form.Set("redirect_uri", cleanRedirect)
	form.Set("code", cleanCode)
	return requestOAuthToken(ctx, cfg, form)
}

// RefreshToken 使用长时 refresh_token 向 1688 官方网关续期 access_token（无需 _aop_signature）。
func RefreshToken(ctx context.Context, cfg OAuthConfig, refreshToken string) (OAuthToken, error) {
	// cleanRefresh 保存去空白后的长时刷新令牌。
	cleanRefresh := strings.TrimSpace(refreshToken)
	if cleanRefresh == "" {
		return OAuthToken{}, &APIError{Kind: ErrKindConfig, Message: "缺少 RefreshToken，请重新扫码授权"}
	}
	// form 构造续期令牌表单参数。
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", cleanRefresh)
	return requestOAuthToken(ctx, cfg, form)
}

// requestOAuthToken 统一执行 1688 getToken POST 请求并返回脱敏错误或解析后的令牌。
func requestOAuthToken(ctx context.Context, cfg OAuthConfig, form url.Values) (OAuthToken, error) {
	// appKey 保存去空白后的应用标识。
	appKey := strings.TrimSpace(cfg.AppKey)
	// appSecret 保存去空白后的应用密钥。
	appSecret := strings.TrimSpace(cfg.AppSecret)
	if appKey == "" || appSecret == "" {
		return OAuthToken{}, &APIError{Kind: ErrKindConfig, Message: "请先配置 AppKey 和 AppSecret"}
	}
	// gatewayBase、gwErr 保存校验后的网关根地址。
	gatewayBase, gwErr := normalizeGatewayURL(cfg.GatewayURL)
	if gwErr != nil {
		return OAuthToken{}, gwErr
	}
	// timeout 限制单次换票或续期请求耗时。
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	// httpClient 默认强制走 netguard.PublicHTTPClient，仅测试允许注入。
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = netguard.PublicHTTPClient(timeout)
	}
	// nowFn 提供 UTC 当前时间来源。
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	form.Set("client_id", appKey)
	form.Set("client_secret", appSecret)

	// endpoint 是官方 getToken 请求地址。
	endpoint := gatewayBase + "/" + OAuthGetTokenPath + "/" + appKey
	// req、reqErr 保存 HTTP POST 请求对象与构造错误。
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if reqErr != nil {
		return OAuthToken{}, &APIError{Kind: ErrKindConfig, Message: "构造 1688 OAuth 请求失败"}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	req.Header.Set("Accept", "application/json")

	// resp、doErr 保存上游响应与传输错误；不包装原始 doErr 防止凭据泄漏。
	resp, doErr := httpClient.Do(req)
	if doErr != nil {
		return OAuthToken{}, classifyNetworkError(ctx, doErr)
	}
	defer resp.Body.Close()

	// body、readErr 保存受限大小的响应体。
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if readErr != nil {
		return OAuthToken{}, &APIError{Kind: ErrKindNetwork, StatusCode: resp.StatusCode, Message: "读取 1688 OAuth 响应失败"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return OAuthToken{}, classifyHTTPError(resp.StatusCode, body)
	}
	return parseOAuthTokenResponse(body, nowFn().UTC())
}

// parseOAuthTokenResponse 解析 getToken 响应体，将上游错误转换为不含敏感信息的分类错误。
func parseOAuthTokenResponse(body []byte, now time.Time) (OAuthToken, error) {
	// raw 保存反序列化后的响应结构。
	var raw rawOAuthTokenResponse
	// err 表示响应体不是合法 JSON。
	if err := json.Unmarshal(body, &raw); err != nil {
		return OAuthToken{}, &APIError{Kind: ErrKindContractMismatch, Message: "1688 OAuth 响应格式异常"}
	}
	// accessToken 保存去空白后的新访问令牌。
	accessToken := strings.TrimSpace(raw.AccessToken)
	if accessToken == "" {
		// errCode 保存非敏感结构化错误码。
		errCode := strings.TrimSpace(raw.Error)
		if errCode == "" {
			errCode = trimRawScalar(raw.ErrorCode)
		}
		// lowerDesc 仅用于本地分类，不原样输出。
		lowerDesc := strings.ToLower(errCode + " " + raw.ErrorDescription + " " + raw.ErrorMessage)
		if strings.Contains(lowerDesc, "invalid_grant") || strings.Contains(lowerDesc, "code") || strings.Contains(lowerDesc, "expired") || strings.Contains(lowerDesc, "token") {
			return OAuthToken{}, &APIError{Kind: ErrKindTokenInvalid, Code: sanitizeErrorCode(errCode), Message: "授权码或刷新令牌无效/已过期，请重新扫码授权"}
		}
		if strings.Contains(lowerDesc, "invalid_client") || strings.Contains(lowerDesc, "secret") || strings.Contains(lowerDesc, "unauthorized") {
			return OAuthToken{}, &APIError{Kind: ErrKindUnauthorized, Code: sanitizeErrorCode(errCode), Message: "AppKey 或 AppSecret 校验失败，请检查开放平台应用配置"}
		}
		return OAuthToken{}, &APIError{Kind: ErrKindUpstream, Code: sanitizeErrorCode(errCode), Message: "1688 未返回有效的 access_token"}
	}
	// expiresSeconds 保存解析后的 access_token 有效期秒数。
	expiresSeconds := parseExpiresInSeconds(raw.ExpiresIn)
	// refreshTimeout 保存解析后的 refresh_token 过期时间（如有）。
	refreshTimeout := parseAlibabaTimeout(raw.RefreshTokenTimeout)
	return OAuthToken{
		AccessToken:           accessToken,
		RefreshToken:          strings.TrimSpace(raw.RefreshToken),
		AccessTokenExpiresAt:  now.Add(time.Duration(expiresSeconds) * time.Second).UTC(),
		RefreshTokenExpiresAt: refreshTimeout,
		MemberID:              strings.TrimSpace(raw.MemberID),
	}, nil
}

// parseExpiresInSeconds 兼容 JSON 字符串和数字形式的 expires_in。
func parseExpiresInSeconds(raw json.RawMessage) int64 {
	// text 保存去除空白和引号后的秒数文本。
	text := trimRawScalar(raw)
	if text == "" {
		return DefaultAccessTokenTTLSeconds
	}
	// seconds、err 保存整数解析结果。
	seconds, err := strconv.ParseInt(text, 10, 64)
	if err != nil || seconds <= 0 {
		return DefaultAccessTokenTTLSeconds
	}
	return seconds
}

// parseAlibabaTimeout 兼容解析 1688 时间戳（20060102150405-0700）与 RFC3339。
func parseAlibabaTimeout(raw string) time.Time {
	// trimmed 保存去空白后的时间字符串。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}
	}
	// parsed、err 保存按 1688 专有格式解析的结果。
	if parsed, err := time.Parse(alibabaTimeoutLayout, trimmed); err == nil {
		return parsed.UTC()
	}
	// rfcParsed、rfcErr 保存按 RFC3339 回退解析的结果。
	if rfcParsed, rfcErr := time.Parse(time.RFC3339, trimmed); rfcErr == nil {
		return rfcParsed.UTC()
	}
	return time.Time{}
}

// trimRawScalar 将 JSON 字符串或数字标量转换为去引号后的安全文本。
func trimRawScalar(raw json.RawMessage) string {
	// text 保存去空白后的原始 JSON 片段。
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return ""
	}
	return strings.Trim(text, "\"")
}
