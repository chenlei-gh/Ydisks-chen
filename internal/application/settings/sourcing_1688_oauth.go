package settings

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// sourcing1688OAuthStateTTL 限制单次授权 state 的有效窗口，超时后必须重新生成授权链接。
	sourcing1688OAuthStateTTL = 10 * time.Minute
	// sourcing1688OAuthStateMaxEntries 限制内存 state 队列上限，防止无休止堆积。
	sourcing1688OAuthStateMaxEntries = 32
	// sourcing1688AutoRefreshLead 定义 AccessToken 过期前触发自动续期的提前量。
	sourcing1688AutoRefreshLead = 5 * time.Minute
	// sourcing1688OAuthStateBytes 是随机 state 的字节长度（编码后 32 字符 URL 安全串）。
	sourcing1688OAuthStateBytes = 24
)

// ErrSourcing1688OAuthUnavailable 表示当前运行时未装配 1688 官方 OAuth2 客户端。
var ErrSourcing1688OAuthUnavailable = errors.New("1688 OAuth 授权能力未启用")

// Sourcing1688OAuthToken 保存一次 OAuth2 换票或刷新成功后返回的敏感令牌与非敏感元数据。
// AccessToken 与 RefreshToken 严禁序列化回前端或写入任何日志与错误消息。
type Sourcing1688OAuthToken struct {
	// AccessToken 是用于调用 1688 OpenAPI 的访问令牌。
	AccessToken string
	// RefreshToken 是用于后续续期的长时刷新令牌；上游未返回时为空串。
	RefreshToken string
	// AccessTokenExpiresAt 是 AccessToken 预计过期时间（UTC）。
	AccessTokenExpiresAt time.Time
	// RefreshTokenExpiresAt 是 RefreshToken 过期时间（UTC）；上游未返回时为零值。
	RefreshTokenExpiresAt time.Time
	// MemberID 是授权返回的 1688 非敏感会员标识。
	MemberID string
}

// Sourcing1688OAuthClient 定义应用层执行 1688 官方 OAuth2 流程所需的最小端口。
type Sourcing1688OAuthClient interface {
	// BuildAuthorizeURL 构造不带 AppSecret 的 1688 官方授权页链接（供扫码或浏览器确认）。
	BuildAuthorizeURL(appKey, redirectURI, state string) (string, error)
	// NormalizeOAuthRedirectURI 校验并标准化 OAuth2 回调地址。
	NormalizeOAuthRedirectURI(raw string) (string, error)
	// ExtractAuthCode 从纯授权码或完整回调 URL 中提取一次性 code 与可选 state。
	ExtractAuthCode(rawInput string) (string, string, error)
	// ExchangeCode 使用授权码向官方网关换取访问令牌与刷新令牌。
	ExchangeCode(ctx context.Context, creds Sourcing1688Credentials, redirectURI, code string) (Sourcing1688OAuthToken, error)
	// RefreshToken 使用长时刷新令牌向官方网关续期访问令牌。
	RefreshToken(ctx context.Context, creds Sourcing1688Credentials, refreshToken string) (Sourcing1688OAuthToken, error)
}

// Sourcing1688OAuthStartResult 是生成官方授权链接后的脱敏返回结果。
type Sourcing1688OAuthStartResult struct {
	// AuthorizeURL 是 1688 官方授权页面地址（含 client_id、redirect_uri 和一次性 state）。
	AuthorizeURL string
	// RedirectURI 是本次授权实际绑定的标准回调地址。
	RedirectURI string
	// ExpiresAt 是本次一次性 state 的过期时间（RFC3339 UTC）。
	ExpiresAt string
}

// Sourcing1688OAuthCompleteInput 描述通过回调参数或粘贴授权码完成 OAuth2 换票的输入。
type Sourcing1688OAuthCompleteInput struct {
	// CodeOrURL 是纯授权码或包含 code 查询参数的完整回调链接。
	CodeOrURL string
	// RedirectURI 是可选的回调地址覆盖值；若命中已保存的 state 则优先采用 state 绑定值。
	RedirectURI string
	// State 是回调请求显式携带的一次性防 CSRF state。
	State string
	// RequireState 为 true 时必须校验非空且有效的一次性 state（用于 GET 回调端点）。
	RequireState bool
}

// Sourcing1688OAuthCompleteResult 描述 OAuth2 换票或续期成功后的脱敏状态摘要。
type Sourcing1688OAuthCompleteResult struct {
	// Status 是更新后的 1688 脱敏配置状态。
	Status Sourcing1688Status
	// AccessTokenExpiresAt 是本次返回的 AccessToken 过期时间（RFC3339 UTC）。
	AccessTokenExpiresAt string
	// RefreshTokenExpiresAt 是本次保存的 RefreshToken 过期时间（RFC3339 UTC）。
	RefreshTokenExpiresAt string
	// OAuthMemberID 是授权返回的非敏感 1688 会员标识。
	OAuthMemberID string
}

// sourcing1688OAuthState 保存内存中尚未消费的一次性 OAuth2 state 绑定记录。
type sourcing1688OAuthState struct {
	// UserID 是发起本次授权的管理员用户 ID。
	UserID int64
	// RedirectURI 是生成授权链接时绑定的回调地址。
	RedirectURI string
	// CreatedAt 是 state 生成时间（UTC），用于上限驱逐最旧记录。
	CreatedAt time.Time
	// ExpiresAt 是 state 失效时间（UTC）。
	ExpiresAt time.Time
}

// StartOAuth 校验已存 AppKey 并生成绑定一次性防 CSRF state 的 1688 官方授权链接。
func (s *Sourcing1688Service) StartOAuth(ctx context.Context, userID int64, rawRedirectURI string) (Sourcing1688OAuthStartResult, error) {
	// err 表示服务依赖缺失或用户身份无效。
	if err := s.validateUser(userID); err != nil {
		return Sourcing1688OAuthStartResult{}, err
	}
	if s.oauth == nil {
		return Sourcing1688OAuthStartResult{}, ErrSourcing1688OAuthUnavailable
	}
	// appKey、keyErr 经审计读取已保存的 AppKey，不得输出或写入日志。
	appKey, keyErr := s.repository.ReadSensitiveSystem(ctx, userID, Alibaba1688AppKeySetting, "settings.use", "sourcing_1688")
	if keyErr != nil {
		return Sourcing1688OAuthStartResult{}, keyErr
	}
	appKey = strings.TrimSpace(appKey)
	if appKey == "" {
		return Sourcing1688OAuthStartResult{}, fmt.Errorf("%w: 请先保存 AppKey 和 AppSecret 后再发起官方授权", ErrInvalidSourcing1688Config)
	}
	// redirectURI、redirectErr 确定并校验本次授权回调地址。
	redirectURI, redirectErr := s.resolveOAuthRedirectURI(ctx, rawRedirectURI)
	if redirectErr != nil {
		return Sourcing1688OAuthStartResult{}, redirectErr
	}
	// state、stateErr 生成密码学安全的一次性防 CSRF 状态码。
	state, stateErr := generateOAuthState()
	if stateErr != nil {
		return Sourcing1688OAuthStartResult{}, stateErr
	}
	// authorizeURL、urlErr 构造官方授权页链接（不含 AppSecret）。
	authorizeURL, urlErr := s.oauth.BuildAuthorizeURL(appKey, redirectURI, state)
	if urlErr != nil {
		return Sourcing1688OAuthStartResult{}, fmt.Errorf("%w: %s", ErrInvalidSourcing1688Config, safeOAuthErrorMessage(urlErr, "无法构造 1688 授权链接"))
	}
	// nowTime 保存本次 state 的签发时间（UTC）。
	nowTime := s.nowTime().UTC()
	// expiresAt 保存本次 state 的过期时间（UTC）。
	expiresAt := nowTime.Add(sourcing1688OAuthStateTTL)
	// saveErr 持久化当前选定的非敏感回调地址，便于后续粘贴纯 code 时沿用。
	if saveErr := s.repository.ApplySystemChanges(ctx, map[string]string{
		Alibaba1688OAuthRedirectURISetting: redirectURI,
	}, nil); saveErr != nil {
		return Sourcing1688OAuthStartResult{}, saveErr
	}
	s.storeOAuthState(state, sourcing1688OAuthState{
		UserID:      userID,
		RedirectURI: redirectURI,
		CreatedAt:   nowTime,
		ExpiresAt:   expiresAt,
	})
	return Sourcing1688OAuthStartResult{
		AuthorizeURL: authorizeURL,
		RedirectURI:  redirectURI,
		ExpiresAt:    expiresAt.Format(time.RFC3339),
	}, nil
}

// CompleteOAuth 解析授权码、按场景校验一次性 state、换取令牌并加密持久化。
func (s *Sourcing1688Service) CompleteOAuth(ctx context.Context, userID int64, input Sourcing1688OAuthCompleteInput) (Sourcing1688OAuthCompleteResult, error) {
	// err 表示服务依赖缺失或用户身份无效。
	if err := s.validateUser(userID); err != nil {
		return Sourcing1688OAuthCompleteResult{}, err
	}
	if s.oauth == nil {
		return Sourcing1688OAuthCompleteResult{}, ErrSourcing1688OAuthUnavailable
	}
	// code、stateFromURL、extractErr 从纯 code 或回调 URL 中提取授权码与可选 state。
	code, stateFromURL, extractErr := s.oauth.ExtractAuthCode(input.CodeOrURL)
	if extractErr != nil {
		return Sourcing1688OAuthCompleteResult{}, fmt.Errorf("%w: %s", ErrInvalidSourcing1688Config, safeOAuthErrorMessage(extractErr, "授权码或回调链接格式无效"))
	}
	// effectiveState 优先采用显式传入的 state，否则使用回调链接内解析的 state。
	effectiveState := strings.TrimSpace(input.State)
	if effectiveState == "" {
		effectiveState = strings.TrimSpace(stateFromURL)
	}
	// redirectURI 先记录请求覆盖值，若消费到 state 则优先使用发起授权时绑定的地址。
	redirectURI := strings.TrimSpace(input.RedirectURI)
	if input.RequireState && effectiveState == "" {
		return Sourcing1688OAuthCompleteResult{}, fmt.Errorf("%w: 缺少 OAuth state 参数，请重新发起授权", ErrInvalidSourcing1688Config)
	}
	if effectiveState != "" {
		// entry、ok 表示一次性 state 是否匹配当前管理员且未过期。
		entry, ok := s.consumeOAuthState(effectiveState, userID)
		if !ok {
			return Sourcing1688OAuthCompleteResult{}, fmt.Errorf("%w: 授权状态无效或已过期，请重新发起授权", ErrInvalidSourcing1688Config)
		}
		if entry.RedirectURI != "" {
			redirectURI = entry.RedirectURI
		}
	}
	// resolvedRedirect、redirectErr 校验并补齐最终用于换票的回调地址。
	resolvedRedirect, redirectErr := s.resolveOAuthRedirectURI(ctx, redirectURI)
	if redirectErr != nil {
		return Sourcing1688OAuthCompleteResult{}, redirectErr
	}
	// creds、credsErr 读取已保存的 AppKey、AppSecret 与网关地址。
	creds, credsErr := s.loadOAuthClientCredentials(ctx, userID)
	if credsErr != nil {
		return Sourcing1688OAuthCompleteResult{}, credsErr
	}
	// token、exchangeErr 执行官方换票请求（不记录 code 或任何令牌明文）。
	token, exchangeErr := s.oauth.ExchangeCode(ctx, creds, resolvedRedirect, code)
	if exchangeErr != nil {
		return Sourcing1688OAuthCompleteResult{}, exchangeErr
	}
	return s.persistOAuthToken(ctx, userID, token, resolvedRedirect, true)
}

// RefreshOAuth 使用已保存的长时 RefreshToken 手动续期 AccessToken 并更新持久化记录。
func (s *Sourcing1688Service) RefreshOAuth(ctx context.Context, userID int64) (Sourcing1688OAuthCompleteResult, error) {
	// err 表示服务依赖缺失或用户身份无效。
	if err := s.validateUser(userID); err != nil {
		return Sourcing1688OAuthCompleteResult{}, err
	}
	if s.oauth == nil {
		return Sourcing1688OAuthCompleteResult{}, ErrSourcing1688OAuthUnavailable
	}
	// creds、credsErr 读取已保存的 AppKey、AppSecret 与网关地址。
	creds, credsErr := s.loadOAuthClientCredentials(ctx, userID)
	if credsErr != nil {
		return Sourcing1688OAuthCompleteResult{}, credsErr
	}
	// token、refreshErr 读取 RefreshToken 并执行官方续期请求。
	token, refreshErr := s.refreshWithCreds(ctx, userID, creds)
	if refreshErr != nil {
		return Sourcing1688OAuthCompleteResult{}, refreshErr
	}
	return s.persistOAuthToken(ctx, userID, token, "", false)
}

// tryAutoRefreshAccessToken 在令牌缺失或距过期不足提前量且存在 RefreshToken 时静默尝试一次自动续期。
// 任何失败均返回空串，由上层按原凭据继续或给出配置提示，绝不记录敏感信息。
func (s *Sourcing1688Service) tryAutoRefreshAccessToken(ctx context.Context, userID int64, creds *Sourcing1688Credentials) string {
	if s == nil || s.oauth == nil || s.repository == nil || creds == nil {
		return ""
	}
	// redacted、err 读取非敏感设置快照以判断是否存在 RefreshToken 和过期时间。
	redacted, err := s.repository.RedactedSystem(ctx)
	if err != nil {
		return ""
	}
	if redacted[Alibaba1688RefreshTokenSetting+"_configured"] != "true" {
		return ""
	}
	if !s.shouldAutoRefreshToken(creds.AccessToken, redacted[Alibaba1688AccessTokenExpiresAtSetting]) {
		return ""
	}
	// token、refreshErr 执行单次官方续期请求。
	token, refreshErr := s.refreshWithCreds(ctx, userID, *creds)
	if refreshErr != nil || strings.TrimSpace(token.AccessToken) == "" {
		return ""
	}
	// persistErr 记录自动续期后加密回写令牌的失败原因。
	if _, persistErr := s.persistOAuthToken(ctx, userID, token, "", false); persistErr != nil {
		return ""
	}
	return strings.TrimSpace(token.AccessToken)
}

// shouldAutoRefreshToken 判断当前访问令牌是否为空或已进入自动续期提前窗口。
func (s *Sourcing1688Service) shouldAutoRefreshToken(accessToken, expiresAtRaw string) bool {
	if strings.TrimSpace(accessToken) == "" {
		return true
	}
	// trimmed 保存去空白后的过期时间文本。
	trimmed := strings.TrimSpace(expiresAtRaw)
	if trimmed == "" {
		return false
	}
	// expiresAt、parseErr 按 RFC3339 解析 AccessToken 过期时间。
	expiresAt, parseErr := time.Parse(time.RFC3339, trimmed)
	if parseErr != nil {
		return false
	}
	return !s.nowTime().UTC().Before(expiresAt.UTC().Add(-sourcing1688AutoRefreshLead))
}

// refreshWithCreds 审计读取已存 RefreshToken 并调用官方刷新接口。
func (s *Sourcing1688Service) refreshWithCreds(ctx context.Context, userID int64, creds Sourcing1688Credentials) (Sourcing1688OAuthToken, error) {
	// refreshToken、readErr 经审计读取已保存的长时刷新令牌。
	refreshToken, readErr := s.repository.ReadSensitiveSystem(ctx, userID, Alibaba1688RefreshTokenSetting, "settings.use", "sourcing_1688")
	if readErr != nil {
		return Sourcing1688OAuthToken{}, readErr
	}
	refreshToken = strings.TrimSpace(refreshToken)
	if refreshToken == "" {
		return Sourcing1688OAuthToken{}, fmt.Errorf("%w: 尚未保存 RefreshToken，请先通过官方 OAuth 扫码授权", ErrInvalidSourcing1688Config)
	}
	return s.oauth.RefreshToken(ctx, creds, refreshToken)
}

// loadOAuthClientCredentials 审计读取换票与刷新所需的 AppKey、AppSecret 和网关地址。
func (s *Sourcing1688Service) loadOAuthClientCredentials(ctx context.Context, userID int64) (Sourcing1688Credentials, error) {
	// appKey、err 读取已保存的应用标识。
	appKey, err := s.repository.ReadSensitiveSystem(ctx, userID, Alibaba1688AppKeySetting, "settings.use", "sourcing_1688")
	if err != nil {
		return Sourcing1688Credentials{}, err
	}
	// appSecret 读取已保存的应用密钥。
	appSecret, err := s.repository.ReadSensitiveSystem(ctx, userID, Alibaba1688AppSecretSetting, "settings.use", "sourcing_1688")
	if err != nil {
		return Sourcing1688Credentials{}, err
	}
	// gatewayRaw 读取可选自定义网关地址。
	gatewayRaw, err := s.repository.GetSystem(ctx, Alibaba1688GatewayURLSetting)
	if err != nil {
		return Sourcing1688Credentials{}, err
	}
	// gatewayURL、gwErr 标准化网关地址。
	gatewayURL, gwErr := normalizeAlibaba1688GatewayURL(gatewayRaw)
	if gwErr != nil {
		return Sourcing1688Credentials{}, gwErr
	}
	appKey = strings.TrimSpace(appKey)
	appSecret = strings.TrimSpace(appSecret)
	if appKey == "" || appSecret == "" {
		return Sourcing1688Credentials{}, fmt.Errorf("%w: 请先保存完整的 AppKey 和 AppSecret", ErrInvalidSourcing1688Config)
	}
	return Sourcing1688Credentials{
		AppKey:     appKey,
		AppSecret:  appSecret,
		GatewayURL: gatewayURL,
	}, nil
}

// resolveOAuthRedirectURI 按“请求值 -> 已保存值 -> 默认免公网值”的优先级校验回调地址。
func (s *Sourcing1688Service) resolveOAuthRedirectURI(ctx context.Context, raw string) (string, error) {
	// candidate 保存去空白后的候选回调地址。
	candidate := strings.TrimSpace(raw)
	if candidate == "" {
		// stored、err 读取系统设置中保存的回调地址。
		stored, err := s.repository.GetSystem(ctx, Alibaba1688OAuthRedirectURISetting)
		if err != nil {
			return "", err
		}
		candidate = strings.TrimSpace(stored)
	}
	// normalized、normErr 委托适配器做协议与主机白名单校验。
	normalized, normErr := s.oauth.NormalizeOAuthRedirectURI(candidate)
	if normErr != nil {
		return "", fmt.Errorf("%w: %s", ErrInvalidSourcing1688Config, safeOAuthErrorMessage(normErr, "1688 OAuth 回调地址无效"))
	}
	return normalized, nil
}

// persistOAuthToken 审计后原子写入换票或刷新得到的新令牌与非敏感元数据。
func (s *Sourcing1688Service) persistOAuthToken(ctx context.Context, userID int64, token Sourcing1688OAuthToken, redirectURI string, updateRedirect bool) (Sourcing1688OAuthCompleteResult, error) {
	// accessToken 保存去空白后的访问令牌。
	accessToken := strings.TrimSpace(token.AccessToken)
	if accessToken == "" {
		return Sourcing1688OAuthCompleteResult{}, errors.New("1688 OAuth 未返回有效的 access_token")
	}
	// secrets 记录必须加密替换的令牌键。
	secrets := map[string]SecretChange{
		Alibaba1688AccessTokenSetting: {Action: "replace", Value: accessToken},
	}
	// auditKeys 记录写入审计的敏感键名。
	auditKeys := []string{Alibaba1688AccessTokenSetting}
	// refreshToken 仅在上游返回新值时覆盖旧 RefreshToken。
	if refreshToken := strings.TrimSpace(token.RefreshToken); refreshToken != "" {
		secrets[Alibaba1688RefreshTokenSetting] = SecretChange{Action: "replace", Value: refreshToken}
		auditKeys = append(auditKeys, Alibaba1688RefreshTokenSetting)
	}
	// values 记录非敏感过期时间、会员标识和可选回调地址。
	values := make(map[string]string)
	if updateRedirect && strings.TrimSpace(redirectURI) != "" {
		values[Alibaba1688OAuthRedirectURISetting] = strings.TrimSpace(redirectURI)
	}
	// accessExpires 保存格式化后的 AccessToken 过期时间。
	accessExpires := ""
	if !token.AccessTokenExpiresAt.IsZero() {
		accessExpires = token.AccessTokenExpiresAt.UTC().Format(time.RFC3339)
		values[Alibaba1688AccessTokenExpiresAtSetting] = accessExpires
	}
	// refreshExpires 保存格式化后的 RefreshToken 过期时间。
	refreshExpires := ""
	if !token.RefreshTokenExpiresAt.IsZero() {
		refreshExpires = token.RefreshTokenExpiresAt.UTC().Format(time.RFC3339)
		values[Alibaba1688RefreshTokenExpiresAtSetting] = refreshExpires
	}
	// memberID 保存去空白后的非敏感会员标识。
	memberID := strings.TrimSpace(token.MemberID)
	if memberID != "" {
		values[Alibaba1688OAuthMemberIDSetting] = memberID
	}
	// auditErr 按 fail-closed 要求先记录写入审计再落库。
	if auditErr := s.audit(ctx, AuditRecord{
		UserID:   userID,
		Action:   "settings.write",
		Resource: "sourcing_1688",
		Keys:     auditKeys,
	}); auditErr != nil {
		return Sourcing1688OAuthCompleteResult{}, auditErr
	}
	// applyErr 表示原子持久化失败。
	if applyErr := s.repository.ApplySystemChanges(ctx, values, secrets); applyErr != nil {
		return Sourcing1688OAuthCompleteResult{}, applyErr
	}
	// status、statusErr 加载更新后的脱敏状态视图。
	status, statusErr := s.loadStatus(ctx)
	if statusErr != nil {
		return Sourcing1688OAuthCompleteResult{}, statusErr
	}
	return Sourcing1688OAuthCompleteResult{
		Status:                status,
		AccessTokenExpiresAt:  accessExpires,
		RefreshTokenExpiresAt: refreshExpires,
		OAuthMemberID:         memberID,
	}, nil
}

// storeOAuthState 在并发锁保护下清理过期条目、控制上限并写入新的一次性 state。
func (s *Sourcing1688Service) storeOAuthState(state string, entry sourcing1688OAuthState) {
	s.oauthMu.Lock()
	defer s.oauthMu.Unlock()
	if s.oauthStates == nil {
		s.oauthStates = make(map[string]sourcing1688OAuthState)
	}
	// nowTime 保存当前 UTC 时间用于清理过期记录。
	nowTime := s.nowTime().UTC()
	// key、existing 用于遍历并移除已过期的 state。
	for key, existing := range s.oauthStates {
		if !existing.ExpiresAt.After(nowTime) {
			delete(s.oauthStates, key)
		}
	}
	for len(s.oauthStates) >= sourcing1688OAuthStateMaxEntries {
		// oldestKey 记录当前最早创建、待驱逐的 state 键。
		oldestKey := ""
		// oldestTime 记录 oldestKey 对应的创建时间。
		var oldestTime time.Time
		// key、existing 用于查找最早创建的条目。
		for key, existing := range s.oauthStates {
			if oldestKey == "" || existing.CreatedAt.Before(oldestTime) {
				oldestKey = key
				oldestTime = existing.CreatedAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(s.oauthStates, oldestKey)
	}
	s.oauthStates[state] = entry
}

// consumeOAuthState 校验并一次性移除指定 state，仅允许发起授权的同一管理员消费且必须未过期。
func (s *Sourcing1688Service) consumeOAuthState(state string, userID int64) (sourcing1688OAuthState, bool) {
	s.oauthMu.Lock()
	defer s.oauthMu.Unlock()
	// entry、exists 读取并检查 state 是否存在。
	entry, exists := s.oauthStates[state]
	if !exists {
		return sourcing1688OAuthState{}, false
	}
	// 无论是否过期或归属匹配，均立即删除以保证严格一次性语义。
	delete(s.oauthStates, state)
	if !entry.ExpiresAt.After(s.nowTime().UTC()) {
		return sourcing1688OAuthState{}, false
	}
	if entry.UserID != userID {
		return sourcing1688OAuthState{}, false
	}
	return entry, true
}

// clearOAuthStates 在管理员清空 1688 凭据时同步撤销内存中的全部未消费 state。
func (s *Sourcing1688Service) clearOAuthStates() {
	s.oauthMu.Lock()
	defer s.oauthMu.Unlock()
	s.oauthStates = make(map[string]sourcing1688OAuthState)
}

// generateOAuthState 使用加密随机源生成 URL 安全的一次性防 CSRF state。
func generateOAuthState() (string, error) {
	// raw 存放随机熵字节。
	raw := make([]byte, sourcing1688OAuthStateBytes)
	// err 表示系统随机源不可用。
	if _, err := rand.Read(raw); err != nil {
		return "", errors.New("生成 OAuth state 失败")
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// safeOAuthErrorMessage 仅提取结构化脱敏错误说明，避免向客户端回显未知底层文本。
func safeOAuthErrorMessage(err error, fallback string) string {
	// structured 保存已脱敏的结构化错误。
	var structured *Sourcing1688TestError
	if errors.As(err, &structured) && structured != nil && strings.TrimSpace(structured.Message) != "" {
		return structured.Message
	}
	return fallback
}
