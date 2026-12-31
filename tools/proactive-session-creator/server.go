package main

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
)

// safeItemIDPattern 限制商品 ID 仅允许常见平台标识符字符，防止异常参数拼接进页面 URL。
var safeItemIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Server 承载破冰小服务的 HTTP 路由、Bearer 鉴权与串行浏览器锁。
type Server struct {
	// apiKey 保存可选的服务端 Bearer 鉴权密钥；不会写入日志或响应体。
	apiKey string
	// profileConfigured 标记是否已通过环境变量提供 BROWSER_PROFILE_DIR。
	profileConfigured bool
	// creator 是实际执行打开商品页并点击聊一聊的实现。
	creator SessionCreator
	// opMu 串行化所有 POST /create-session 请求，防止并发操作同一持久化浏览器目录。
	opMu sync.Mutex
}

// createSessionRequest 定义 POST /create-session 的 JSON 请求参数。
type createSessionRequest struct {
	// AccountID 是发起主动开聊的执行账号标识。
	AccountID string `json:"account_id"`
	// ItemID 是目标闲鱼商品标识。
	ItemID string `json:"item_id"`
	// SellerID 是目标卖家平台标识。
	SellerID string `json:"seller_id"`
}

// createSessionResponse 定义成功返回 chat_id 的 JSON 响应。
type createSessionResponse struct {
	// ChatID 是去掉 @goofish 后缀后的会话标识。
	ChatID string `json:"chat_id"`
}

// errorResponse 定义标准化错误响应体，与主系统 HTTP SessionCreator 约定一致。
type errorResponse struct {
	// ErrorCode 是 auth_required、risk_required 或 unavailable。
	ErrorCode string `json:"error_code"`
	// Message 是不包含敏感信息的错误说明。
	Message string `json:"message"`
}

// healthResponse 定义 GET /health 的非敏感就绪摘要。
type healthResponse struct {
	// Status 固定返回 ok。
	Status string `json:"status"`
	// ProfileConfigured 表示是否已配置 BROWSER_PROFILE_DIR，不暴露本机绝对路径。
	ProfileConfigured bool `json:"profile_configured"`
	// AuthEnabled 表示是否已启用 Bearer API Key 校验。
	AuthEnabled bool `json:"auth_enabled"`
}

// newServer 构造破冰小服务 HTTP 处理器。
func newServer(cfg Config, creator SessionCreator) *Server {
	return &Server{
		apiKey:            strings.TrimSpace(cfg.APIKey),
		profileConfigured: strings.TrimSpace(cfg.BrowserProfileDir) != "",
		creator:           creator,
	}
}

// Handler 返回挂载了 /health 与 /create-session 路由的 HTTP 复用器。
func (s *Server) Handler() http.Handler {
	// mux 是仅包含两个本机接口的最小路由表。
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("POST /create-session", s.handleCreateSession)
	return mux
}

// handleHealth 返回本机破冰服务的存活与非敏感配置状态。
func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, healthResponse{
		Status:            "ok",
		ProfileConfigured: s.profileConfigured,
		AuthEnabled:       s.apiKey != "",
	})
}

// handleCreateSession 校验 Bearer Key 和请求参数后，加锁串行执行浏览器破冰。
func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		// 服务自身 API Key 不匹配时返回 unavailable，避免主系统误判为闲鱼账号需要重新登录并触发 24h 熔断。
		writeJSON(w, http.StatusUnauthorized, errorResponse{
			ErrorCode: errorCodeUnavailable,
			Message:   "破冰服务 Bearer 鉴权失败",
		})
		return
	}
	if s.creator == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{
			ErrorCode: errorCodeUnavailable,
			Message:   "浏览器破冰器未初始化",
		})
		return
	}
	// req、parseErr 保存请求体解析与参数校验结果。
	req, parseErr := parseCreateSessionRequest(r)
	if parseErr != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{
			ErrorCode: errorCodeUnavailable,
			Message:   parseErr.Error(),
		})
		return
	}
	// 使用全局互斥锁确保同一持久化浏览器用户数据目录严格串行执行。
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if r.Context().Err() != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{
			ErrorCode: errorCodeUnavailable,
			Message:   "请求在排队期间已取消",
		})
		return
	}
	// chatID、createErr 保存浏览器破冰执行结果。
	chatID, createErr := s.creator.CreateSession(r.Context(), req.AccountID, req.ItemID, req.SellerID)
	if createErr != nil {
		// code、message 是映射后的标准化错误码与安全说明。
		code, message := creatorErrorFromErr(createErr)
		writeJSON(w, statusCodeForError(code), errorResponse{
			ErrorCode: code,
			Message:   message,
		})
		return
	}
	// normalizedChatID 是统一去除 @goofish 后缀后的会话 ID。
	normalizedChatID := normalizeGoofishID(chatID)
	if normalizedChatID == "" {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{
			ErrorCode: errorCodeUnavailable,
			Message:   "浏览器未返回有效的 chat_id",
		})
		return
	}
	writeJSON(w, http.StatusOK, createSessionResponse{ChatID: normalizedChatID})
}

// authorize 使用恒定时间比较校验可选的 Authorization: Bearer <API_KEY> 请求头。
func (s *Server) authorize(r *http.Request) bool {
	if s.apiKey == "" {
		return true
	}
	// rawHeader 是客户端传入的 Authorization 请求头原文。
	rawHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	// prefix 是要求的 Bearer 前缀。
	const prefix = "Bearer "
	if len(rawHeader) <= len(prefix) || !strings.EqualFold(rawHeader[:len(prefix)], prefix) {
		return false
	}
	// token 是提取并去除首尾空白的密钥文本。
	token := strings.TrimSpace(rawHeader[len(prefix):])
	return subtle.ConstantTimeCompare([]byte(token), []byte(s.apiKey)) == 1
}

// parseCreateSessionRequest 读取受大小限制的 JSON 请求体并校验 item_id 安全性。
func parseCreateSessionRequest(r *http.Request) (createSessionRequest, error) {
	// rawBody、readErr 保存受限大小的请求体字节。
	rawBody, readErr := io.ReadAll(io.LimitReader(r.Body, maxRequestBodyBytes))
	if readErr != nil {
		return createSessionRequest{}, &CreatorError{Code: errorCodeUnavailable, Message: "读取请求体失败"}
	}
	// req 保存解码后的请求字段。
	var req createSessionRequest
	// decodeErr 保存 JSON 解析错误。
	if decodeErr := json.Unmarshal(rawBody, &req); decodeErr != nil {
		return createSessionRequest{}, &CreatorError{Code: errorCodeUnavailable, Message: "请求 JSON 格式无效"}
	}
	req.AccountID = strings.TrimSpace(req.AccountID)
	req.ItemID = strings.TrimSpace(req.ItemID)
	req.SellerID = normalizeGoofishID(req.SellerID)
	if req.ItemID == "" || !safeItemIDPattern.MatchString(req.ItemID) {
		return createSessionRequest{}, &CreatorError{Code: errorCodeUnavailable, Message: "item_id 缺失或包含非法字符"}
	}
	return req, nil
}

// statusCodeForError 将标准化错误码映射到对应 HTTP 状态码。
func statusCodeForError(code string) int {
	switch code {
	case errorCodeAuthRequired:
		return http.StatusUnauthorized
	case errorCodeRiskRequired:
		return http.StatusForbidden
	default:
		return http.StatusServiceUnavailable
	}
}

// writeJSON 输出 UTF-8 JSON 响应并禁止浏览器或代理缓存敏感控制结果。
func writeJSON(w http.ResponseWriter, statusCode int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(statusCode)
	// _ = json.NewEncoder(w).Encode(body) 忽略客户端提前断连导致的写入错误。
	_ = json.NewEncoder(w).Encode(body)
}
