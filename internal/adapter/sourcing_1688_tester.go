package adapter

import (
	"context"
	"errors"
	"net/http"

	"xianyu-go/internal/adapter/sourcing/alibaba1688"
	settingsapp "xianyu-go/internal/application/settings"
)

// Sourcing1688Tester 通过 1688 只读开放平台适配器执行单次商品详情探测。
// 生产环境保持 HTTPClient 为 nil，以确保 alibaba1688.NewClient 默认强制使用 netguard.PublicHTTPClient。
type Sourcing1688Tester struct {
	// httpClient 仅供离线 httptest 注入自定义传输层，生产装配不得传入。
	httpClient *http.Client
}

// NewSourcing1688Tester 构造生产默认的 1688 只读连接测试适配器。
func NewSourcing1688Tester() *Sourcing1688Tester {
	return &Sourcing1688Tester{}
}

// TestProductDetail 使用调用方提供的凭据对单个 1688 商品 ID 发起只读查询并返回脱敏摘要。
func (t *Sourcing1688Tester) TestProductDetail(ctx context.Context, creds settingsapp.Sourcing1688Credentials, productID string) (settingsapp.Sourcing1688ProductSnapshot, error) {
	// cfg 组装 1688 只读客户端配置；HTTPClient 为空时底层强制使用公网出站守卫。
	cfg := alibaba1688.Config{
		AppKey:      creds.AppKey,
		AppSecret:   creds.AppSecret,
		AccessToken: creds.AccessToken,
		GatewayURL:  creds.GatewayURL,
	}
	if t != nil && t.httpClient != nil {
		cfg.HTTPClient = t.httpClient
	}
	// client、newErr 保存构造的只读客户端及本地配置错误。
	client, newErr := alibaba1688.NewClient(cfg)
	if newErr != nil {
		return settingsapp.Sourcing1688ProductSnapshot{}, mapAlibaba1688Error(newErr)
	}
	// detail、callErr 保存上游只读查询详情与脱敏错误。
	detail, callErr := client.GetProductDetail(ctx, productID)
	if callErr != nil {
		return settingsapp.Sourcing1688ProductSnapshot{}, mapAlibaba1688Error(callErr)
	}
	return settingsapp.Sourcing1688ProductSnapshot{
		ProductID:  detail.SourceItemID,
		Title:      detail.Title,
		PriceCents: detail.PriceCents,
		SKUCount:   len(detail.SKUs),
		MOQ:        detail.MOQ,
		FetchedAt:  detail.FetchedAt,
	}, nil
}

// BuildAuthorizeURL 构造不带 AppSecret 的 1688 官方 OAuth2 授权页面地址。
func (t *Sourcing1688Tester) BuildAuthorizeURL(appKey, redirectURI, state string) (string, error) {
	// authURL、err 保存构造的官方授权页地址与脱敏错误。
	authURL, err := alibaba1688.BuildAuthorizeURL(appKey, redirectURI, state)
	if err != nil {
		return "", mapAlibaba1688Error(err)
	}
	return authURL, nil
}

// NormalizeOAuthRedirectURI 校验并标准化 1688 OAuth2 回调地址。
func (t *Sourcing1688Tester) NormalizeOAuthRedirectURI(raw string) (string, error) {
	// normalized、err 保存标准化后的回调地址与脱敏错误。
	normalized, err := alibaba1688.NormalizeOAuthRedirectURI(raw)
	if err != nil {
		return "", mapAlibaba1688Error(err)
	}
	return normalized, nil
}

// ExtractAuthCode 从纯授权码或完整回调 URL 中提取授权码与可选 state。
func (t *Sourcing1688Tester) ExtractAuthCode(rawInput string) (string, string, error) {
	// code、state、err 保存解析出的授权码、可选 state 与脱敏错误。
	code, state, err := alibaba1688.ExtractAuthCode(rawInput)
	if err != nil {
		return "", "", mapAlibaba1688Error(err)
	}
	return code, state, nil
}

// ExchangeCode 使用一次性授权码向 1688 官方网关换取访问令牌与刷新令牌。
func (t *Sourcing1688Tester) ExchangeCode(ctx context.Context, creds settingsapp.Sourcing1688Credentials, redirectURI, code string) (settingsapp.Sourcing1688OAuthToken, error) {
	// cfg 组装官方换票请求配置；生产环境 HTTPClient 为 nil 时默认走 netguard.PublicHTTPClient。
	cfg := alibaba1688.OAuthConfig{
		AppKey:     creds.AppKey,
		AppSecret:  creds.AppSecret,
		GatewayURL: creds.GatewayURL,
	}
	if t != nil && t.httpClient != nil {
		cfg.HTTPClient = t.httpClient
	}
	// token、err 保存上游返回的新令牌与脱敏错误。
	token, err := alibaba1688.ExchangeCode(ctx, cfg, redirectURI, code)
	if err != nil {
		return settingsapp.Sourcing1688OAuthToken{}, mapAlibaba1688Error(err)
	}
	return toSettingsOAuthToken(token), nil
}

// RefreshToken 使用长时刷新令牌向 1688 官方网关续期访问令牌。
func (t *Sourcing1688Tester) RefreshToken(ctx context.Context, creds settingsapp.Sourcing1688Credentials, refreshToken string) (settingsapp.Sourcing1688OAuthToken, error) {
	// cfg 组装官方续期请求配置；生产环境 HTTPClient 为 nil 时默认走 netguard.PublicHTTPClient。
	cfg := alibaba1688.OAuthConfig{
		AppKey:     creds.AppKey,
		AppSecret:  creds.AppSecret,
		GatewayURL: creds.GatewayURL,
	}
	if t != nil && t.httpClient != nil {
		cfg.HTTPClient = t.httpClient
	}
	// token、err 保存上游返回的新令牌与脱敏错误。
	token, err := alibaba1688.RefreshToken(ctx, cfg, refreshToken)
	if err != nil {
		return settingsapp.Sourcing1688OAuthToken{}, mapAlibaba1688Error(err)
	}
	return toSettingsOAuthToken(token), nil
}

// toSettingsOAuthToken 将适配器令牌结构转换为应用层令牌模型。
func toSettingsOAuthToken(token alibaba1688.OAuthToken) settingsapp.Sourcing1688OAuthToken {
	return settingsapp.Sourcing1688OAuthToken{
		AccessToken:           token.AccessToken,
		RefreshToken:          token.RefreshToken,
		AccessTokenExpiresAt:  token.AccessTokenExpiresAt,
		RefreshTokenExpiresAt: token.RefreshTokenExpiresAt,
		MemberID:              token.MemberID,
	}
}

// mapAlibaba1688Error 将适配器错误收敛为应用层脱敏结构化错误。
func mapAlibaba1688Error(err error) error {
	// apiErr 保存 1688 适配器返回的结构化脱敏错误。
	var apiErr *alibaba1688.APIError
	if errors.As(err, &apiErr) && apiErr != nil {
		return &settingsapp.Sourcing1688TestError{
			Kind:        apiErr.Kind,
			Code:        apiErr.Code,
			Message:     apiErr.Message,
			ShouldAbort: apiErr.ShouldAbortBatch(),
		}
	}
	return &settingsapp.Sourcing1688TestError{
		Kind:    alibaba1688.ErrKindUpstream,
		Message: "1688 只读连接测试失败",
	}
}
