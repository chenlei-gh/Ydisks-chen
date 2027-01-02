package server

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	settingsapp "xianyu-go/internal/application/settings"
)

// sourcing1688StatusResponse 是返回给管理员页面的 1688 配置脱敏状态 DTO，不含任何明文凭据。
type sourcing1688StatusResponse struct {
	// AppKeyConfigured 表示 AppKey 是否已在服务端加密保存。
	AppKeyConfigured bool `json:"app_key_configured"`
	// AppSecretConfigured 表示 AppSecret 是否已在服务端加密保存。
	AppSecretConfigured bool `json:"app_secret_configured"`
	// AccessTokenConfigured 表示 AccessToken 是否已在服务端加密保存。
	AccessTokenConfigured bool `json:"access_token_configured"`
	// RefreshTokenConfigured 表示 RefreshToken 是否已在服务端加密保存。
	RefreshTokenConfigured bool `json:"refresh_token_configured"`
	// Configured 表示三项必需凭据是否均已配置。
	Configured bool `json:"configured"`
	// GatewayURL 是当前生效的开放平台网关根地址。
	GatewayURL string `json:"gateway_url"`
	// OAuthRedirectURI 是当前生效的 OAuth2 回调地址。
	OAuthRedirectURI string `json:"oauth_redirect_uri"`
	// AccessTokenExpiresAt 是 AccessToken 预计过期时间（RFC3339 UTC）。
	AccessTokenExpiresAt string `json:"access_token_expires_at"`
	// RefreshTokenExpiresAt 是 RefreshToken 过期时间（RFC3339 UTC）。
	RefreshTokenExpiresAt string `json:"refresh_token_expires_at"`
	// OAuthMemberID 是授权返回的 1688 非敏感会员标识。
	OAuthMemberID string `json:"oauth_member_id"`
	// LastTestStatus 是最近一次只读连接测试状态（ok、failed 或空串）。
	LastTestStatus string `json:"last_test_status"`
	// LastTestErrorKind 是最近一次测试失败时的脱敏错误分类。
	LastTestErrorKind string `json:"last_test_error_kind"`
	// LastTestMessage 是最近一次测试结果的脱敏中文说明。
	LastTestMessage string `json:"last_test_message"`
	// LastTestedAt 是最近一次测试时间（RFC3339 UTC）。
	LastTestedAt string `json:"last_tested_at"`
}

// sourcing1688OAuthStartRequest 描述发起 1688 官方 OAuth2 授权的请求 DTO。
type sourcing1688OAuthStartRequest struct {
	// RedirectURI 是可选的回调地址；为空时沿用已保存值或官方默认免公网回调页。
	RedirectURI string `json:"redirect_uri"`
}

// sourcing1688OAuthStartResponse 返回可跳转或扫码打开的 1688 官方授权页面地址。
type sourcing1688OAuthStartResponse struct {
	// AuthorizeURL 是不含 AppSecret 的官方授权页链接。
	AuthorizeURL string `json:"authorize_url"`
	// RedirectURI 是本次授权绑定的一次性回调地址。
	RedirectURI string `json:"redirect_uri"`
	// ExpiresAt 是本次授权 state 的过期时间（RFC3339 UTC）。
	ExpiresAt string `json:"expires_at"`
}

// sourcing1688OAuthExchangeRequest 描述管理员粘贴授权码或回调链接完成换票的请求 DTO。
type sourcing1688OAuthExchangeRequest struct {
	// CodeOrURL 是纯授权码或包含 code 查询参数的完整回调 URL。
	CodeOrURL string `json:"code_or_url"`
	// RedirectURI 是可选回调地址覆盖值。
	RedirectURI string `json:"redirect_uri"`
}

// sourcing1688OAuthCompleteResponse 返回换票或续期成功后的脱敏状态与过期信息。
type sourcing1688OAuthCompleteResponse struct {
	// Status 是更新后的最新脱敏配置状态。
	Status sourcing1688StatusResponse `json:"status"`
	// AccessTokenExpiresAt 是新的 AccessToken 预计过期时间（RFC3339 UTC）。
	AccessTokenExpiresAt string `json:"access_token_expires_at"`
	// RefreshTokenExpiresAt 是保存的 RefreshToken 过期时间（RFC3339 UTC）。
	RefreshTokenExpiresAt string `json:"refresh_token_expires_at"`
	// OAuthMemberID 是授权返回的 1688 非敏感会员标识。
	OAuthMemberID string `json:"oauth_member_id"`
}

// sourcing1688UpdateRequest 是管理员保存或清空 1688 凭据的请求 DTO。
type sourcing1688UpdateRequest struct {
	// AppKey 是待替换的新 AppKey；留空且 Clear 为 false 时保留原值。
	AppKey string `json:"app_key"`
	// AppSecret 是待替换的新 AppSecret；留空且 Clear 为 false 时保留原值。
	AppSecret string `json:"app_secret"`
	// AccessToken 是待替换的新 AccessToken；留空且 Clear 为 false 时保留原值。
	AccessToken string `json:"access_token"`
	// GatewayURL 是可选自定义网关地址。
	GatewayURL string `json:"gateway_url"`
	// Clear 为 true 时清空全部已保存凭据与测试状态。
	Clear bool `json:"clear"`
	// TestProductID 是保存后可选验证的 1688 纯数字商品 ID。
	TestProductID string `json:"test_product_id"`
	// TestAfterSave 为 true 且 TestProductID 非空时保存后立即执行一次只读验证。
	TestAfterSave bool `json:"test_after_save"`
}

// sourcing1688TestRequest 是管理员执行单次 1688 只读连接测试的请求 DTO。
type sourcing1688TestRequest struct {
	// ProductID 是用于只读探测的 1688 纯数字商品 ID。
	ProductID string `json:"product_id"`
	// AppKey 是可选的临时覆盖 AppKey。
	AppKey string `json:"app_key"`
	// AppSecret 是可选的临时覆盖 AppSecret。
	AppSecret string `json:"app_secret"`
	// AccessToken 是可选的临时覆盖 AccessToken。
	AccessToken string `json:"access_token"`
	// GatewayURL 是可选的临时覆盖网关地址。
	GatewayURL string `json:"gateway_url"`
}

// sourcing1688TestResponse 是 1688 只读连接测试的脱敏诊断响应 DTO。
type sourcing1688TestResponse struct {
	// Success 表示只读商品查询是否成功。
	Success bool `json:"success"`
	// ProductID 是探测的商品 ID。
	ProductID string `json:"product_id"`
	// Title 是成功时返回的商品标题摘要。
	Title string `json:"title"`
	// PriceCents 是成功时返回的基准单价（单位：分）。
	PriceCents int64 `json:"price_cents"`
	// SKUCount 是成功时识别出的规格数量。
	SKUCount int `json:"sku_count"`
	// MOQ 是成功时解析出的最小起批量。
	MOQ int64 `json:"moq"`
	// FetchedAt 是查询时间（RFC3339 UTC）。
	FetchedAt string `json:"fetched_at"`
	// ErrorKind 是失败时的脱敏错误分类。
	ErrorKind string `json:"error_kind"`
	// ErrorCode 是失败时的上游结构化错误码。
	ErrorCode string `json:"error_code"`
	// ErrorMessage 是失败时的脱敏中文说明。
	ErrorMessage string `json:"error_message"`
	// ShouldAbort 表示失败原因要求中止后续批量探测。
	ShouldAbort bool `json:"should_abort"`
}

// sourcing1688UpdateResponse 返回保存后的最新脱敏状态与可选即时测试结果。
type sourcing1688UpdateResponse struct {
	// Status 是保存后的最新脱敏配置状态。
	Status sourcing1688StatusResponse `json:"status"`
	// TestResult 是保存后立即执行只读测试时的结果；未执行时为 null。
	TestResult *sourcing1688TestResponse `json:"test_result"`
}

// getSourcing1688Settings 返回管理员可见的 1688 脱敏配置状态。
func (s *Server) getSourcing1688Settings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// svc 保存 1688 凭据管理应用端口。
	svc := s.sourcing1688SettingsApplication()
	if svc == nil {
		writeErr(w, http.StatusServiceUnavailable, "1688 配置服务未初始化")
		return
	}
	// sess 保存已通过管理员校验的当前会话。
	sess := authSess(r)
	if sess == nil {
		writeErr(w, http.StatusUnauthorized, "未授权访问")
		return
	}
	// status、err 保存脱敏状态及审计/读取错误。
	status, err := svc.GetStatus(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "查询 1688 配置状态失败")
		return
	}
	writeJSON(w, http.StatusOK, toSourcing1688StatusResponse(status))
}

// saveSourcing1688Settings 原子保存或清空 1688 凭据，并支持保存后立即发起一次只读验证。
func (s *Server) saveSourcing1688Settings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// svc 保存 1688 凭据管理应用端口。
	svc := s.sourcing1688SettingsApplication()
	if svc == nil {
		writeErr(w, http.StatusServiceUnavailable, "1688 配置服务未初始化")
		return
	}
	// sess 保存已通过管理员校验的当前会话。
	sess := authSess(r)
	if sess == nil {
		writeErr(w, http.StatusUnauthorized, "未授权访问")
		return
	}
	// req 保存保存或清空请求体。
	var req sourcing1688UpdateRequest
	// decodeErr 表示请求体无法解析为具名 DTO。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// result、err 保存应用层保存结果与校验/持久化错误。
	result, err := svc.Save(r.Context(), sess.UserID, settingsapp.Sourcing1688UpdateInput{
		AppKey:        req.AppKey,
		AppSecret:     req.AppSecret,
		AccessToken:   req.AccessToken,
		GatewayURL:    req.GatewayURL,
		Clear:         req.Clear,
		TestProductID: req.TestProductID,
		TestAfterSave: req.TestAfterSave,
	})
	if err != nil {
		if errors.Is(err, settingsapp.ErrInvalidSourcing1688Config) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, "保存 1688 配置失败")
		return
	}
	// resp 组装不含明文秘密的更新响应。
	resp := sourcing1688UpdateResponse{Status: toSourcing1688StatusResponse(result.Status)}
	if result.TestResult != nil {
		// testResp 保存即时测试的脱敏结果。
		testResp := toSourcing1688TestResponse(*result.TestResult)
		resp.TestResult = &testResp
	}
	writeJSON(w, http.StatusOK, resp)
}

// testSourcing1688Connection 执行一次只读 1688 商品详情探测并返回脱敏诊断结果。
func (s *Server) testSourcing1688Connection(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// svc 保存 1688 凭据管理应用端口。
	svc := s.sourcing1688SettingsApplication()
	if svc == nil {
		writeErr(w, http.StatusServiceUnavailable, "1688 配置服务未初始化")
		return
	}
	// sess 保存已通过管理员校验的当前会话。
	sess := authSess(r)
	if sess == nil {
		writeErr(w, http.StatusUnauthorized, "未授权访问")
		return
	}
	// req 保存连接测试请求参数。
	var req sourcing1688TestRequest
	// decodeErr 表示请求体无法解析为具名 DTO。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// result、err 保存单次只读探测结果与前置校验错误。
	result, err := svc.TestConnection(r.Context(), sess.UserID, settingsapp.Sourcing1688TestInput{
		ProductID:   req.ProductID,
		AppKey:      req.AppKey,
		AppSecret:   req.AppSecret,
		AccessToken: req.AccessToken,
		GatewayURL:  req.GatewayURL,
	})
	if err != nil {
		if errors.Is(err, settingsapp.ErrInvalidSourcing1688Config) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, "执行 1688 连接测试失败")
		return
	}
	writeJSON(w, http.StatusOK, toSourcing1688TestResponse(result))
}

// startSourcing1688OAuth 校验已存 AppKey 并生成绑定一次性防 CSRF state 的官方授权链接。
func (s *Server) startSourcing1688OAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// svc 保存 1688 凭据管理应用端口。
	svc := s.sourcing1688SettingsApplication()
	if svc == nil {
		writeErr(w, http.StatusServiceUnavailable, "1688 配置服务未初始化")
		return
	}
	// sess 保存已通过管理员校验的当前会话。
	sess := authSess(r)
	if sess == nil {
		writeErr(w, http.StatusUnauthorized, "未授权访问")
		return
	}
	// req 保存发起授权请求的可选回调地址。
	var req sourcing1688OAuthStartRequest
	// decodeErr 仅在请求体非空且无法解析时返回 400。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// result、err 保存生成的官方授权链接与错误。
	result, err := svc.StartOAuth(r.Context(), sess.UserID, req.RedirectURI)
	if err != nil {
		writeSourcing1688OAuthError(w, err, "生成 1688 授权链接失败")
		return
	}
	writeJSON(w, http.StatusOK, sourcing1688OAuthStartResponse{
		AuthorizeURL: result.AuthorizeURL,
		RedirectURI:  result.RedirectURI,
		ExpiresAt:    result.ExpiresAt,
	})
}

// exchangeSourcing1688OAuth 接收管理员粘贴的授权码或完整回调链接并完成令牌换取与加密落库。
func (s *Server) exchangeSourcing1688OAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// svc 保存 1688 凭据管理应用端口。
	svc := s.sourcing1688SettingsApplication()
	if svc == nil {
		writeErr(w, http.StatusServiceUnavailable, "1688 配置服务未初始化")
		return
	}
	// sess 保存已通过管理员校验的当前会话。
	sess := authSess(r)
	if sess == nil {
		writeErr(w, http.StatusUnauthorized, "未授权访问")
		return
	}
	// req 保存换票请求参数。
	var req sourcing1688OAuthExchangeRequest
	// decodeErr 表示请求体不是合法 JSON DTO。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// result、err 保存换票结果与脱敏错误。
	result, err := svc.CompleteOAuth(r.Context(), sess.UserID, settingsapp.Sourcing1688OAuthCompleteInput{
		CodeOrURL:    req.CodeOrURL,
		RedirectURI:  req.RedirectURI,
		RequireState: false,
	})
	if err != nil {
		writeSourcing1688OAuthError(w, err, "1688 授权码换取令牌失败")
		return
	}
	writeJSON(w, http.StatusOK, toSourcing1688OAuthCompleteResponse(result))
}

// refreshSourcing1688OAuth 使用已保存的长时 RefreshToken 立即续期访问令牌。
func (s *Server) refreshSourcing1688OAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// svc 保存 1688 凭据管理应用端口。
	svc := s.sourcing1688SettingsApplication()
	if svc == nil {
		writeErr(w, http.StatusServiceUnavailable, "1688 配置服务未初始化")
		return
	}
	// sess 保存已通过管理员校验的当前会话。
	sess := authSess(r)
	if sess == nil {
		writeErr(w, http.StatusUnauthorized, "未授权访问")
		return
	}
	// result、err 保存续期结果与脱敏错误。
	result, err := svc.RefreshOAuth(r.Context(), sess.UserID)
	if err != nil {
		writeSourcing1688OAuthError(w, err, "1688 令牌续期失败")
		return
	}
	writeJSON(w, http.StatusOK, toSourcing1688OAuthCompleteResponse(result))
}

// sourcing1688OAuthCallback 处理 1688 官方回调并强制校验一次性 state，成功后跳转回设置页且不回显任何令牌。
func (s *Server) sourcing1688OAuthCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// svc 保存 1688 凭据管理应用端口。
	svc := s.sourcing1688SettingsApplication()
	if svc == nil {
		http.Redirect(w, r, "/app/settings?oauth1688=failed&reason=unavailable", http.StatusFound)
		return
	}
	// sess 保存已通过管理员校验的当前会话。
	sess := authSess(r)
	if sess == nil {
		http.Redirect(w, r, "/app/settings?oauth1688=failed&reason=unauthorized", http.StatusFound)
		return
	}
	// query 保存回调 URL 的查询参数。
	query := r.URL.Query()
	// errParam 表示官方回调直接返回的错误标记。
	if strings.TrimSpace(query.Get("error")) != "" {
		http.Redirect(w, r, "/app/settings?oauth1688=failed&reason=denied", http.StatusFound)
		return
	}
	// code 读取官方回调带回的一次性授权码。
	code := strings.TrimSpace(query.Get("code"))
	// state 读取用于防 CSRF 校验的一次性状态码。
	state := strings.TrimSpace(query.Get("state"))
	if code == "" || state == "" {
		http.Redirect(w, r, "/app/settings?oauth1688=failed&reason=invalid_callback", http.StatusFound)
		return
	}
	// err 保存换票与落库结果错误。
	if _, err := svc.CompleteOAuth(r.Context(), sess.UserID, settingsapp.Sourcing1688OAuthCompleteInput{
		CodeOrURL:    code,
		State:        state,
		RequireState: true,
	}); err != nil {
		// reason 是不含凭据或原始错误细节的安全跳转原因码。
		reason := classifySourcing1688OAuthRedirectReason(err)
		http.Redirect(w, r, "/app/settings?oauth1688=failed&reason="+url.QueryEscape(reason), http.StatusFound)
		return
	}
	http.Redirect(w, r, "/app/settings?oauth1688=ok", http.StatusFound)
}

// writeSourcing1688OAuthError 将 OAuth 用例错误映射为统一错误包且绝不回显令牌或授权码。
func writeSourcing1688OAuthError(w http.ResponseWriter, err error, fallback string) {
	if errors.Is(err, settingsapp.ErrSourcing1688OAuthUnavailable) {
		writeErr(w, http.StatusServiceUnavailable, "1688 OAuth 授权能力未启用")
		return
	}
	if errors.Is(err, settingsapp.ErrInvalidSourcing1688Config) {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// structured 保存适配器收敛后的脱敏结构化错误。
	var structured *settingsapp.Sourcing1688TestError
	if errors.As(err, &structured) && structured != nil {
		switch structured.Kind {
		case "config_error", "token_invalid", "unauthorized":
			writeErr(w, http.StatusBadRequest, structured.Message)
		case "rate_limited":
			writeErr(w, http.StatusTooManyRequests, structured.Message)
		default:
			writeErr(w, http.StatusBadGateway, structured.Message)
		}
		return
	}
	writeErr(w, http.StatusInternalServerError, fallback)
}

// classifySourcing1688OAuthRedirectReason 将回调错误收敛为固定的 URL 安全原因码。
func classifySourcing1688OAuthRedirectReason(err error) string {
	if errors.Is(err, settingsapp.ErrSourcing1688OAuthUnavailable) {
		return "unavailable"
	}
	if errors.Is(err, settingsapp.ErrInvalidSourcing1688Config) {
		return "invalid_state"
	}
	// structured 保存脱敏结构化错误分类。
	var structured *settingsapp.Sourcing1688TestError
	if errors.As(err, &structured) && structured != nil {
		switch structured.Kind {
		case "token_invalid":
			return "token_invalid"
		case "unauthorized":
			return "unauthorized"
		case "rate_limited":
			return "rate_limited"
		}
	}
	return "exchange_failed"
}

// toSourcing1688StatusResponse 将应用层状态投影为 HTTP 响应 DTO。
func toSourcing1688StatusResponse(status settingsapp.Sourcing1688Status) sourcing1688StatusResponse {
	return sourcing1688StatusResponse{
		AppKeyConfigured:       status.AppKeyConfigured,
		AppSecretConfigured:    status.AppSecretConfigured,
		AccessTokenConfigured:  status.AccessTokenConfigured,
		RefreshTokenConfigured: status.RefreshTokenConfigured,
		Configured:             status.Configured,
		GatewayURL:             status.GatewayURL,
		OAuthRedirectURI:       status.OAuthRedirectURI,
		AccessTokenExpiresAt:   status.AccessTokenExpiresAt,
		RefreshTokenExpiresAt:  status.RefreshTokenExpiresAt,
		OAuthMemberID:          status.OAuthMemberID,
		LastTestStatus:         status.LastTestStatus,
		LastTestErrorKind:      status.LastTestErrorKind,
		LastTestMessage:        status.LastTestMessage,
		LastTestedAt:           status.LastTestedAt,
	}
}

// toSourcing1688OAuthCompleteResponse 将 OAuth 换票或续期结果投影为 HTTP 响应 DTO。
func toSourcing1688OAuthCompleteResponse(result settingsapp.Sourcing1688OAuthCompleteResult) sourcing1688OAuthCompleteResponse {
	return sourcing1688OAuthCompleteResponse{
		Status:                toSourcing1688StatusResponse(result.Status),
		AccessTokenExpiresAt:  result.AccessTokenExpiresAt,
		RefreshTokenExpiresAt: result.RefreshTokenExpiresAt,
		OAuthMemberID:         result.OAuthMemberID,
	}
}

// toSourcing1688TestResponse 将应用层只读测试结果投影为 HTTP 响应 DTO。
func toSourcing1688TestResponse(result settingsapp.Sourcing1688TestResult) sourcing1688TestResponse {
	return sourcing1688TestResponse{
		Success:      result.Success,
		ProductID:    result.ProductID,
		Title:        result.Title,
		PriceCents:   result.PriceCents,
		SKUCount:     result.SKUCount,
		MOQ:          result.MOQ,
		FetchedAt:    result.FetchedAt,
		ErrorKind:    result.ErrorKind,
		ErrorCode:    result.ErrorCode,
		ErrorMessage: result.ErrorMessage,
		ShouldAbort:  result.ShouldAbort,
	}
}
