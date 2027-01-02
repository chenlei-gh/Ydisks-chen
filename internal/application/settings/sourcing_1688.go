package settings

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	// Alibaba1688AppKeySetting 是 1688 开放平台 AppKey 的敏感系统设置键。
	Alibaba1688AppKeySetting = "alibaba1688.app_key"
	// Alibaba1688AppSecretSetting 是 1688 开放平台 AppSecret 的敏感系统设置键。
	Alibaba1688AppSecretSetting = "alibaba1688.app_secret"
	// Alibaba1688AccessTokenSetting 是 1688 开放平台 AccessToken 的敏感系统设置键。
	Alibaba1688AccessTokenSetting = "alibaba1688.access_token"
	// Alibaba1688RefreshTokenSetting 是 1688 开放平台 RefreshToken 的敏感系统设置键。
	Alibaba1688RefreshTokenSetting = "alibaba1688.refresh_token"
	// Alibaba1688GatewayURLSetting 是 1688 开放平台可选自定义网关地址设置键。
	Alibaba1688GatewayURLSetting = "alibaba1688.gateway_url"
	// Alibaba1688OAuthRedirectURISetting 是发起 1688 OAuth2 授权时使用的回调地址设置键。
	Alibaba1688OAuthRedirectURISetting = "alibaba1688.oauth_redirect_uri"
	// Alibaba1688AccessTokenExpiresAtSetting 是 AccessToken 过期时间键（RFC3339 UTC）。
	Alibaba1688AccessTokenExpiresAtSetting = "alibaba1688.access_token_expires_at"
	// Alibaba1688RefreshTokenExpiresAtSetting 是 RefreshToken 过期时间键（RFC3339 UTC）。
	Alibaba1688RefreshTokenExpiresAtSetting = "alibaba1688.refresh_token_expires_at"
	// Alibaba1688OAuthMemberIDSetting 是授权返回的 1688 非敏感会员标识键。
	Alibaba1688OAuthMemberIDSetting = "alibaba1688.oauth_member_id"
	// Alibaba1688LastTestStatusSetting 是最近一次只读连接测试结果状态键（ok/failed）。
	Alibaba1688LastTestStatusSetting = "alibaba1688.last_test_status"
	// Alibaba1688LastTestErrorKindSetting 是最近一次测试失败时的脱敏错误分类键。
	Alibaba1688LastTestErrorKindSetting = "alibaba1688.last_test_error_kind"
	// Alibaba1688LastTestMessageSetting 是最近一次测试结果的脱敏说明键。
	Alibaba1688LastTestMessageSetting = "alibaba1688.last_test_message"
	// Alibaba1688LastTestedAtSetting 是最近一次连接测试时间键（RFC3339 UTC）。
	Alibaba1688LastTestedAtSetting = "alibaba1688.last_tested_at"
	// DefaultAlibaba1688GatewayURL 是 1688 开放平台默认网关根地址。
	DefaultAlibaba1688GatewayURL = "https://gw.open.1688.com/openapi"
	// DefaultAlibaba1688OAuthRedirectURI 是无需公网回调域名的 1688 官方默认授权回跳地址。
	DefaultAlibaba1688OAuthRedirectURI = "https://auth.1688.com/auth/authCode.htm"
	// maxAlibaba1688ProductIDLength 限制连接测试输入的商品 ID 最大长度。
	maxAlibaba1688ProductIDLength = 32
	// maxAlibaba1688MessageLength 限制持久化的脱敏测试说明长度。
	maxAlibaba1688MessageLength = 240
)

// ErrInvalidSourcing1688Config 表示 1688 凭据、网关地址或测试商品 ID 校验未通过。
var ErrInvalidSourcing1688Config = errors.New("1688 配置参数无效")

// Sourcing1688Credentials 仅在单次测试调用作用域内传递已解密的 1688 凭据，不得序列化或写入日志。
type Sourcing1688Credentials struct {
	// AppKey 是开放平台应用标识。
	AppKey string
	// AppSecret 是用于请求签名的应用密钥。
	AppSecret string
	// AccessToken 是已获授权的只读访问令牌。
	AccessToken string
	// GatewayURL 是校验后的开放平台网关根地址。
	GatewayURL string
}

// Sourcing1688ProductSnapshot 保存只读连接测试成功后返回的非敏感商品摘要。
type Sourcing1688ProductSnapshot struct {
	// ProductID 是已查询的 1688 纯数字商品 ID。
	ProductID string
	// Title 是商品标题摘要。
	Title string
	// PriceCents 是基准参考单价（单位：分）。
	PriceCents int64
	// SKUCount 是解析出的规格数量。
	SKUCount int
	// MOQ 是最小起批量。
	MOQ int64
	// FetchedAt 是本次上游查询时间（UTC）。
	FetchedAt time.Time
}

// Sourcing1688TestError 表示只读测试失败后的脱敏结构化错误。
type Sourcing1688TestError struct {
	// Kind 是稳定错误分类，例如 rate_limited、token_invalid、unauthorized、not_found。
	Kind string
	// Code 是上游返回的结构化错误码（不含敏感信息）。
	Code string
	// Message 是已脱敏的中文说明。
	Message string
	// ShouldAbort 表示是否应立即停止后续批量查询。
	ShouldAbort bool
}

// Error 返回仅包含分类、错误码与脱敏说明的文本。
func (e *Sourcing1688TestError) Error() string {
	if e == nil {
		return ""
	}
	if e.Code != "" {
		return fmt.Sprintf("1688 连接测试失败 [%s/%s]: %s", e.Kind, e.Code, e.Message)
	}
	return fmt.Sprintf("1688 连接测试失败 [%s]: %s", e.Kind, e.Message)
}

// Sourcing1688Tester 定义应用层执行一次 1688 只读商品详情探测所需的最小接口。
type Sourcing1688Tester interface {
	// TestProductDetail 使用给定凭据对单个商品 ID 发起只读查询验证。
	TestProductDetail(ctx context.Context, creds Sourcing1688Credentials, productID string) (Sourcing1688ProductSnapshot, error)
}

// Sourcing1688Status 是面向管理员页面的 1688 配置脱敏状态视图，绝不包含任何秘密值。
type Sourcing1688Status struct {
	// AppKeyConfigured 表示 AppKey 是否已在服务端加密保存。
	AppKeyConfigured bool
	// AppSecretConfigured 表示 AppSecret 是否已在服务端加密保存。
	AppSecretConfigured bool
	// AccessTokenConfigured 表示 AccessToken 是否已在服务端加密保存。
	AccessTokenConfigured bool
	// RefreshTokenConfigured 表示 RefreshToken 是否已在服务端加密保存（用于自动续期）。
	RefreshTokenConfigured bool
	// Configured 表示三项必需凭据是否均已配置。
	Configured bool
	// GatewayURL 是当前生效的网关根地址。
	GatewayURL string
	// OAuthRedirectURI 是当前配置的 OAuth2 回调地址。
	OAuthRedirectURI string
	// AccessTokenExpiresAt 是 AccessToken 预计过期时间（RFC3339 UTC）。
	AccessTokenExpiresAt string
	// RefreshTokenExpiresAt 是 RefreshToken 过期时间（RFC3339 UTC）。
	RefreshTokenExpiresAt string
	// OAuthMemberID 是授权返回的 1688 会员非敏感标识。
	OAuthMemberID string
	// LastTestStatus 是最近一次测试状态（ok、failed 或空串）。
	LastTestStatus string
	// LastTestErrorKind 是最近一次失败的脱敏错误分类。
	LastTestErrorKind string
	// LastTestMessage 是最近一次测试结果的脱敏说明。
	LastTestMessage string
	// LastTestedAt 是最近一次测试时间（RFC3339 UTC）。
	LastTestedAt string
}

// Sourcing1688UpdateInput 描述管理员保存或清空 1688 凭据的请求。
type Sourcing1688UpdateInput struct {
	// AppKey 是待替换的新 AppKey；留空且 Clear 为 false 时保留原值。
	AppKey string
	// AppSecret 是待替换的新 AppSecret；留空且 Clear 为 false 时保留原值。
	AppSecret string
	// AccessToken 是待替换的新 AccessToken；留空且 Clear 为 false 时保留原值。
	AccessToken string
	// GatewayURL 是可选网关根地址；非空时校验并保存，清空操作会一并重置。
	GatewayURL string
	// Clear 为 true 时清除全部已保存的 1688 凭据与测试状态。
	Clear bool
	// TestProductID 是保存后可选的只读验证商品 ID。
	TestProductID string
	// TestAfterSave 为 true 且 TestProductID 非空时，保存成功后立即执行一次只读测试。
	TestAfterSave bool
}

// Sourcing1688UpdateResult 保存更新后的脱敏状态与可选的即时测试结果。
type Sourcing1688UpdateResult struct {
	// Status 是保存后的最新脱敏状态。
	Status Sourcing1688Status
	// TestResult 是保存后立即执行只读测试时的结果；未执行时为 nil。
	TestResult *Sourcing1688TestResult
}

// Sourcing1688TestInput 描述一次只读连接测试请求，非空字段仅在本次请求作用域覆盖已存凭据。
type Sourcing1688TestInput struct {
	// ProductID 是用于只读探测的 1688 纯数字商品 ID。
	ProductID string
	// AppKey 是可选的临时覆盖 AppKey。
	AppKey string
	// AppSecret 是可选的临时覆盖 AppSecret。
	AppSecret string
	// AccessToken 是可选的临时覆盖 AccessToken。
	AccessToken string
	// GatewayURL 是可选的临时覆盖网关地址。
	GatewayURL string
}

// Sourcing1688TestResult 是返回给前端的脱敏 1688 只读测试结果。
type Sourcing1688TestResult struct {
	// Success 表示本次只读商品查询是否成功。
	Success bool
	// ProductID 是查询的商品 ID。
	ProductID string
	// Title 是成功时返回的商品标题摘要。
	Title string
	// PriceCents 是成功时返回的基准价格（单位：分）。
	PriceCents int64
	// SKUCount 是成功时解析出的规格数。
	SKUCount int
	// MOQ 是成功时解析出的最小起批量。
	MOQ int64
	// FetchedAt 是查询完成时间（RFC3339 UTC）。
	FetchedAt string
	// ErrorKind 是失败时的脱敏错误分类。
	ErrorKind string
	// ErrorCode 是失败时的上游结构化错误码。
	ErrorCode string
	// ErrorMessage 是失败时的脱敏中文说明。
	ErrorMessage string
	// ShouldAbort 表示失败原因要求中止后续批量探测。
	ShouldAbort bool
}

// Sourcing1688Service 编排 1688 开放平台凭据的安全读取、加密保存、清空、OAuth2 授权续期与只读连接测试。
type Sourcing1688Service struct {
	// repository 提供系统设置读写、加密三态变更和审计落库。
	repository Repository
	// tester 提供单次只读商品详情探测能力。
	tester Sourcing1688Tester
	// oauth 提供 1688 官方 OAuth2 授权链接构造、换票与刷新能力（可选）。
	oauth Sourcing1688OAuthClient
	// now 提供可测试的 UTC 时间来源。
	now func() time.Time
	// oauthMu 保护内存中的一次性 OAuth2 state 映射并发访问。
	oauthMu sync.Mutex
	// oauthStates 保存未过期的一次性防 CSRF state 与归属管理员信息（不含凭据）。
	oauthStates map[string]sourcing1688OAuthState
}

// NewSourcing1688Service 构造 1688 凭据管理与连接测试应用服务。
func NewSourcing1688Service(repository Repository, tester Sourcing1688Tester) *Sourcing1688Service {
	return NewSourcing1688ServiceWithOAuth(repository, tester, nil)
}

// NewSourcing1688ServiceWithOAuth 构造支持官方 OAuth2 授权与续期的 1688 配置服务。
func NewSourcing1688ServiceWithOAuth(repository Repository, tester Sourcing1688Tester, oauth Sourcing1688OAuthClient) *Sourcing1688Service {
	return &Sourcing1688Service{
		repository:  repository,
		tester:      tester,
		oauth:       oauth,
		now:         time.Now,
		oauthStates: make(map[string]sourcing1688OAuthState),
	}
}

// GetStatus 审计后返回 1688 凭据的脱敏配置状态与最近测试摘要，绝不返回明文秘密。
func (s *Sourcing1688Service) GetStatus(ctx context.Context, userID int64) (Sourcing1688Status, error) {
	// err 表示服务依赖缺失或用户身份无效。
	if err := s.validateUser(userID); err != nil {
		return Sourcing1688Status{}, err
	}
	// auditErr 表示读取审计写入失败，按 fail-closed 拒绝返回状态。
	if auditErr := s.audit(ctx, AuditRecord{
		UserID:   userID,
		Action:   "settings.read",
		Resource: "sourcing_1688",
		Keys:     sourcing1688SensitiveKeys(),
	}); auditErr != nil {
		return Sourcing1688Status{}, auditErr
	}
	return s.loadStatus(ctx)
}

// Save 校验并原子保存或清空 1688 凭据；保存后可按需执行一次只读连接测试。
func (s *Sourcing1688Service) Save(ctx context.Context, userID int64, input Sourcing1688UpdateInput) (Sourcing1688UpdateResult, error) {
	// err 表示服务依赖缺失或用户身份无效。
	if err := s.validateUser(userID); err != nil {
		return Sourcing1688UpdateResult{}, err
	}
	if input.Clear {
		return s.clearAll(ctx, userID)
	}
	// values、secrets、auditKeys 分别记录普通设置项、敏感三态变更和审计键名。
	values, secrets, auditKeys, buildErr := buildSourcing1688Changes(input)
	if buildErr != nil {
		return Sourcing1688UpdateResult{}, buildErr
	}
	if len(values) == 0 && len(secrets) == 0 {
		return Sourcing1688UpdateResult{}, fmt.Errorf("%w: 请至少输入一项需要更新的凭据或网关地址", ErrInvalidSourcing1688Config)
	}
	if len(auditKeys) > 0 {
		// auditErr 表示敏感写入审计失败，禁止继续落库。
		if auditErr := s.audit(ctx, AuditRecord{
			UserID:   userID,
			Action:   "settings.write",
			Resource: "sourcing_1688",
			Keys:     auditKeys,
		}); auditErr != nil {
			return Sourcing1688UpdateResult{}, auditErr
		}
	}
	// applyErr 表示原子持久化失败。
	if applyErr := s.repository.ApplySystemChanges(ctx, values, secrets); applyErr != nil {
		return Sourcing1688UpdateResult{}, applyErr
	}
	// testResult 保存保存后可选的即时探测结果。
	var testResult *Sourcing1688TestResult
	if input.TestAfterSave && strings.TrimSpace(input.TestProductID) != "" {
		// result、testErr 保存即时只读探测结果与配置类前置错误。
		result, testErr := s.TestConnection(ctx, userID, Sourcing1688TestInput{ProductID: input.TestProductID})
		if testErr != nil {
			return Sourcing1688UpdateResult{}, testErr
		}
		testResult = &result
	}
	// status、statusErr 保存更新后的最新脱敏状态。
	status, statusErr := s.loadStatus(ctx)
	if statusErr != nil {
		return Sourcing1688UpdateResult{}, statusErr
	}
	return Sourcing1688UpdateResult{Status: status, TestResult: testResult}, nil
}

// TestConnection 使用请求覆盖值或已保存凭据执行一次只读 1688 商品查询验证。
// 该方法只把脱敏后的状态与说明写入系统设置，绝不回显或记录任何凭据值。
func (s *Sourcing1688Service) TestConnection(ctx context.Context, userID int64, input Sourcing1688TestInput) (Sourcing1688TestResult, error) {
	// err 表示服务依赖缺失或用户身份无效。
	if err := s.validateUser(userID); err != nil {
		return Sourcing1688TestResult{}, err
	}
	if s.tester == nil {
		return Sourcing1688TestResult{}, errors.New("1688 连接测试器未初始化")
	}
	// productID、idErr 保存校验后的纯数字商品 ID。
	productID, idErr := validateAlibaba1688ProductID(input.ProductID)
	if idErr != nil {
		return Sourcing1688TestResult{}, idErr
	}
	// creds、credsErr 保存经审计解析后的调用期凭据。
	creds, credsErr := s.resolveCredentials(ctx, userID, input)
	if credsErr != nil {
		return Sourcing1688TestResult{}, credsErr
	}
	// snapshot、testErr 保存单次上游只读查询结果与错误。
	snapshot, testErr := s.tester.TestProductDetail(ctx, creds, productID)
	// nowText 是本次测试时间戳（RFC3339 UTC）。
	nowText := s.nowTime().UTC().Format(time.RFC3339)
	if testErr != nil {
		// result 是映射后的脱敏失败诊断。
		result := toFailureTestResult(productID, nowText, testErr)
		_ = s.persistTestStatus(ctx, "failed", result.ErrorKind, result.ErrorMessage, nowText)
		return result, nil
	}
	// fetchedText 优先使用上游返回的采集时间。
	fetchedText := nowText
	if !snapshot.FetchedAt.IsZero() {
		fetchedText = snapshot.FetchedAt.UTC().Format(time.RFC3339)
	}
	// successMsg 是不含任何敏感信息的测试成功摘要。
	successMsg := fmt.Sprintf("只读查询成功：商品 %s，识别 %d 个规格", snapshot.ProductID, snapshot.SKUCount)
	_ = s.persistTestStatus(ctx, "ok", "", successMsg, nowText)
	return Sourcing1688TestResult{
		Success:    true,
		ProductID:  snapshot.ProductID,
		Title:      snapshot.Title,
		PriceCents: snapshot.PriceCents,
		SKUCount:   snapshot.SKUCount,
		MOQ:        snapshot.MOQ,
		FetchedAt:  fetchedText,
	}, nil
}

// clearAll 清除 1688 全部敏感凭据并重置网关与最近测试摘要。
func (s *Sourcing1688Service) clearAll(ctx context.Context, userID int64) (Sourcing1688UpdateResult, error) {
	// keys 保存本次清除涉及的敏感键名。
	keys := sourcing1688SensitiveKeys()
	// auditErr 表示清除敏感凭据的审计写入失败。
	if auditErr := s.audit(ctx, AuditRecord{
		UserID:   userID,
		Action:   "settings.write",
		Resource: "sourcing_1688",
		Keys:     keys,
	}); auditErr != nil {
		return Sourcing1688UpdateResult{}, auditErr
	}
	// secrets 将四项敏感凭据统一标记为 clear。
	secrets := map[string]SecretChange{
		Alibaba1688AppKeySetting:       {Action: "clear"},
		Alibaba1688AppSecretSetting:    {Action: "clear"},
		Alibaba1688AccessTokenSetting:  {Action: "clear"},
		Alibaba1688RefreshTokenSetting: {Action: "clear"},
	}
	// values 清空非敏感网关、OAuth 元数据及测试摘要字段。
	values := map[string]string{
		Alibaba1688GatewayURLSetting:            "",
		Alibaba1688OAuthRedirectURISetting:      "",
		Alibaba1688AccessTokenExpiresAtSetting:  "",
		Alibaba1688RefreshTokenExpiresAtSetting: "",
		Alibaba1688OAuthMemberIDSetting:         "",
		Alibaba1688LastTestStatusSetting:        "",
		Alibaba1688LastTestErrorKindSetting:     "",
		Alibaba1688LastTestMessageSetting:       "",
		Alibaba1688LastTestedAtSetting:          "",
	}
	s.clearOAuthStates()
	// applyErr 表示原子清空失败。
	if applyErr := s.repository.ApplySystemChanges(ctx, values, secrets); applyErr != nil {
		return Sourcing1688UpdateResult{}, applyErr
	}
	// status、statusErr 读取清空后的脱敏状态。
	status, statusErr := s.loadStatus(ctx)
	if statusErr != nil {
		return Sourcing1688UpdateResult{}, statusErr
	}
	return Sourcing1688UpdateResult{Status: status}, nil
}

// loadStatus 从脱敏系统设置快照组装 1688 状态视图。
func (s *Sourcing1688Service) loadStatus(ctx context.Context) (Sourcing1688Status, error) {
	// redacted、err 保存脱敏设置映射及读取错误。
	redacted, err := s.repository.RedactedSystem(ctx)
	if err != nil {
		return Sourcing1688Status{}, err
	}
	// appKeyConfigured 表示 AppKey 是否已在服务端加密保存。
	appKeyConfigured := redacted[Alibaba1688AppKeySetting+"_configured"] == "true"
	// appSecretConfigured 表示 AppSecret 是否已在服务端加密保存。
	appSecretConfigured := redacted[Alibaba1688AppSecretSetting+"_configured"] == "true"
	// accessTokenConfigured 表示 AccessToken 是否已在服务端加密保存。
	accessTokenConfigured := redacted[Alibaba1688AccessTokenSetting+"_configured"] == "true"
	// refreshTokenConfigured 表示 RefreshToken 是否已在服务端加密保存。
	refreshTokenConfigured := redacted[Alibaba1688RefreshTokenSetting+"_configured"] == "true"
	// gatewayURL 保存生效的网关地址，缺省回退默认官方地址。
	gatewayURL := strings.TrimSpace(redacted[Alibaba1688GatewayURLSetting])
	if gatewayURL == "" {
		gatewayURL = DefaultAlibaba1688GatewayURL
	}
	// redirectURI 保存当前配置的 OAuth2 回调地址，缺省回退官方默认免公网地址。
	redirectURI := strings.TrimSpace(redacted[Alibaba1688OAuthRedirectURISetting])
	if redirectURI == "" {
		redirectURI = DefaultAlibaba1688OAuthRedirectURI
	}
	return Sourcing1688Status{
		AppKeyConfigured:       appKeyConfigured,
		AppSecretConfigured:    appSecretConfigured,
		AccessTokenConfigured:  accessTokenConfigured,
		RefreshTokenConfigured: refreshTokenConfigured,
		Configured:             appKeyConfigured && appSecretConfigured && accessTokenConfigured,
		GatewayURL:             gatewayURL,
		OAuthRedirectURI:       redirectURI,
		AccessTokenExpiresAt:   strings.TrimSpace(redacted[Alibaba1688AccessTokenExpiresAtSetting]),
		RefreshTokenExpiresAt:  strings.TrimSpace(redacted[Alibaba1688RefreshTokenExpiresAtSetting]),
		OAuthMemberID:          strings.TrimSpace(redacted[Alibaba1688OAuthMemberIDSetting]),
		LastTestStatus:         strings.TrimSpace(redacted[Alibaba1688LastTestStatusSetting]),
		LastTestErrorKind:      strings.TrimSpace(redacted[Alibaba1688LastTestErrorKindSetting]),
		LastTestMessage:        strings.TrimSpace(redacted[Alibaba1688LastTestMessageSetting]),
		LastTestedAt:           strings.TrimSpace(redacted[Alibaba1688LastTestedAtSetting]),
	}, nil
}

// resolveCredentials 按“单次覆盖值优先，未提供时审计读取已存值”的规则组装连接测试凭据。
func (s *Sourcing1688Service) resolveCredentials(ctx context.Context, userID int64, input Sourcing1688TestInput) (Sourcing1688Credentials, error) {
	// appKey、err 解析 AppKey 并完成审计。
	appKey, err := s.resolveSecretField(ctx, userID, Alibaba1688AppKeySetting, input.AppKey)
	if err != nil {
		return Sourcing1688Credentials{}, err
	}
	// appSecret 解析 AppSecret 并完成审计。
	appSecret, err := s.resolveSecretField(ctx, userID, Alibaba1688AppSecretSetting, input.AppSecret)
	if err != nil {
		return Sourcing1688Credentials{}, err
	}
	// accessToken 解析 AccessToken 并完成审计。
	accessToken, err := s.resolveSecretField(ctx, userID, Alibaba1688AccessTokenSetting, input.AccessToken)
	if err != nil {
		return Sourcing1688Credentials{}, err
	}
	// gatewayRaw 保存待校验的网关地址。
	gatewayRaw := strings.TrimSpace(input.GatewayURL)
	if gatewayRaw == "" {
		// lookupErr 表示读取已存网关地址失败。
		var lookupErr error
		gatewayRaw, lookupErr = s.repository.GetSystem(ctx, Alibaba1688GatewayURLSetting)
		if lookupErr != nil {
			return Sourcing1688Credentials{}, lookupErr
		}
	}
	// gatewayURL、gatewayErr 保存校验后的网关根地址。
	gatewayURL, gatewayErr := normalizeAlibaba1688GatewayURL(gatewayRaw)
	if gatewayErr != nil {
		return Sourcing1688Credentials{}, gatewayErr
	}
	if appKey == "" || appSecret == "" {
		return Sourcing1688Credentials{}, fmt.Errorf("%w: 请先配置完整的 AppKey 和 AppSecret", ErrInvalidSourcing1688Config)
	}
	// creds 汇总当前解析得到的调用期凭据。
	creds := Sourcing1688Credentials{
		AppKey:      appKey,
		AppSecret:   appSecret,
		AccessToken: accessToken,
		GatewayURL:  gatewayURL,
	}
	// 未传入临时 AccessToken 覆盖值时，若已存令牌缺失或即将过期且存在 RefreshToken，自动执行一次续期。
	if strings.TrimSpace(input.AccessToken) == "" {
		// refreshedToken 是本次自动续期得到的新访问令牌（未触发或失败时为空）。
		if refreshedToken := s.tryAutoRefreshAccessToken(ctx, userID, &creds); refreshedToken != "" {
			creds.AccessToken = refreshedToken
		}
	}
	if creds.AccessToken == "" {
		return Sourcing1688Credentials{}, fmt.Errorf("%w: 请先配置完整的 AppKey、AppSecret 和 AccessToken（或通过官方 OAuth 扫码授权获取）", ErrInvalidSourcing1688Config)
	}
	return creds, nil
}

// resolveSecretField 在传入临时值时记录使用审计，未传入时走仓储 fail-closed 审计读取。
func (s *Sourcing1688Service) resolveSecretField(ctx context.Context, userID int64, key, override string) (string, error) {
	// trimmed 保存去空白后的临时覆盖值。
	trimmed := strings.TrimSpace(override)
	if trimmed != "" {
		// auditErr 表示临时凭据使用审计失败。
		if auditErr := s.audit(ctx, AuditRecord{
			UserID:   userID,
			Action:   "settings.use",
			Resource: "sourcing_1688",
			Keys:     []string{key},
		}); auditErr != nil {
			return "", auditErr
		}
		return trimmed, nil
	}
	return s.repository.ReadSensitiveSystem(ctx, userID, key, "settings.use", "sourcing_1688")
}

// persistTestStatus 保存最近一次只读连接测试的非敏感状态摘要。
func (s *Sourcing1688Service) persistTestStatus(ctx context.Context, status, errorKind, message, testedAt string) error {
	// cleanMessage 截断过长说明，避免异常上游文本占满设置表。
	cleanMessage := truncateRunes(strings.TrimSpace(message), maxAlibaba1688MessageLength)
	return s.repository.ApplySystemChanges(ctx, map[string]string{
		Alibaba1688LastTestStatusSetting:    strings.TrimSpace(status),
		Alibaba1688LastTestErrorKindSetting: strings.TrimSpace(errorKind),
		Alibaba1688LastTestMessageSetting:   cleanMessage,
		Alibaba1688LastTestedAtSetting:      strings.TrimSpace(testedAt),
	}, nil)
}

// validateUser 确认仓储已装配且调用方身份有效。
func (s *Sourcing1688Service) validateUser(userID int64) error {
	if s == nil || s.repository == nil {
		return errors.New("1688 设置仓储未初始化")
	}
	if userID <= 0 {
		return ErrInvalidUser
	}
	return nil
}

// audit 写入不包含凭据明文的安全审计记录。
func (s *Sourcing1688Service) audit(ctx context.Context, record AuditRecord) error {
	if record.Outcome == "" {
		record.Outcome = "accepted"
	}
	return s.repository.AddAudit(ctx, record)
}

// nowTime 返回服务当前时间来源。
func (s *Sourcing1688Service) nowTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

// buildSourcing1688Changes 将局部更新输入拆分为普通设置与敏感三态变更命令。
func buildSourcing1688Changes(input Sourcing1688UpdateInput) (map[string]string, map[string]SecretChange, []string, error) {
	// values 保存非敏感设置变更。
	values := make(map[string]string)
	// secrets 保存敏感凭据的 replace 命令。
	secrets := make(map[string]SecretChange)
	// auditKeys 保存需要写入审计记录的敏感键名。
	auditKeys := make([]string, 0, 3)

	// addSecret 将非空敏感输入加入 replace 命令。
	addSecret := func(key, raw string) {
		// trimmed 保存去空白后的新秘密值。
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		secrets[key] = SecretChange{Action: "replace", Value: trimmed}
		auditKeys = append(auditKeys, key)
	}
	addSecret(Alibaba1688AppKeySetting, input.AppKey)
	addSecret(Alibaba1688AppSecretSetting, input.AppSecret)
	addSecret(Alibaba1688AccessTokenSetting, input.AccessToken)

	if strings.TrimSpace(input.GatewayURL) != "" {
		// normalized、err 保存校验后的自定义网关地址。
		normalized, err := normalizeAlibaba1688GatewayURL(input.GatewayURL)
		if err != nil {
			return nil, nil, nil, err
		}
		values[Alibaba1688GatewayURLSetting] = normalized
	}
	return values, secrets, auditKeys, nil
}

// sourcing1688SensitiveKeys 返回 1688 全部敏感设置键名列表。
func sourcing1688SensitiveKeys() []string {
	return []string{
		Alibaba1688AppKeySetting,
		Alibaba1688AppSecretSetting,
		Alibaba1688AccessTokenSetting,
		Alibaba1688RefreshTokenSetting,
	}
}

// normalizeAlibaba1688GatewayURL 校验网关地址协议与结构，拒绝内嵌凭据、查询参数和片段。
func normalizeAlibaba1688GatewayURL(raw string) (string, error) {
	// trimmed 保存去空白后的候选地址。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultAlibaba1688GatewayURL, nil
	}
	// parsed、err 保存 URL 解析结果。
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return "", fmt.Errorf("%w: 网关地址格式无效", ErrInvalidSourcing1688Config)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("%w: 网关地址仅支持 http 或 https", ErrInvalidSourcing1688Config)
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("%w: 网关地址不得包含用户凭据、查询参数或片段", ErrInvalidSourcing1688Config)
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

// validateAlibaba1688ProductID 校验只读测试商品 ID 为长度受限的纯数字字符串。
func validateAlibaba1688ProductID(raw string) (string, error) {
	// clean 保存去空白后的商品 ID。
	clean := strings.TrimSpace(raw)
	if clean == "" || len(clean) > maxAlibaba1688ProductIDLength {
		return "", fmt.Errorf("%w: 测试商品 ID 为空或长度超限", ErrInvalidSourcing1688Config)
	}
	// ch 表示当前校验的字符。
	for _, ch := range clean {
		if !unicode.IsDigit(ch) {
			return "", fmt.Errorf("%w: 测试商品 ID 必须为纯数字", ErrInvalidSourcing1688Config)
		}
	}
	return clean, nil
}

// toFailureTestResult 将测试错误映射为不含凭据的稳定诊断结构。
func toFailureTestResult(productID, testedAt string, err error) Sourcing1688TestResult {
	// structured 保存适配器返回的结构化脱敏错误。
	var structured *Sourcing1688TestError
	if errors.As(err, &structured) && structured != nil {
		return Sourcing1688TestResult{
			Success:      false,
			ProductID:    productID,
			FetchedAt:    testedAt,
			ErrorKind:    structured.Kind,
			ErrorCode:    structured.Code,
			ErrorMessage: structured.Message,
			ShouldAbort:  structured.ShouldAbort,
		}
	}
	return Sourcing1688TestResult{
		Success:      false,
		ProductID:    productID,
		FetchedAt:    testedAt,
		ErrorKind:    "upstream_error",
		ErrorMessage: "1688 只读连接测试失败",
		ShouldAbort:  false,
	}
}

// truncateRunes 按 Unicode 字符上限截断说明文本。
func truncateRunes(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	// runes 保存原始字符切片。
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit])
}
