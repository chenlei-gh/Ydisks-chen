package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/auth"
	"xianyu-go/internal/httpapi"
)

// startProactiveChatRequest 是主动开聊接口的具名 HTTP 请求体。
type startProactiveChatRequest struct {
	// AccountID 是执行主动开聊的本地账号标识。
	AccountID string `json:"account_id"`
	// ItemID 是目标闲鱼商品标识。
	ItemID string `json:"item_id"`
	// SellerID 是可选的目标卖家平台标识；为空时按需调用商品详情接口读取。
	SellerID string `json:"seller_id,omitempty"`
	// RequestKey 是调用方提供的幂等键，用于防止重复发送首条消息。
	RequestKey string `json:"request_key"`
	// Text 是首条问候或询价文本。
	Text string `json:"text"`
}

// startProactiveChatResponse 是主动开聊接口的具名非敏感 HTTP 响应体。
type startProactiveChatResponse struct {
	// ID 是持久化审计记录主键。
	ID int64 `json:"id"`
	// AccountID 是执行账号标识。
	AccountID string `json:"account_id"`
	// ItemID 是目标商品标识。
	ItemID string `json:"item_id"`
	// SellerID 是解析或传入的目标卖家标识。
	SellerID string `json:"seller_id"`
	// ChatID 是复用或新建的会话标识。
	ChatID string `json:"chat_id"`
	// RequestKey 是本次请求的幂等键。
	RequestKey string `json:"request_key"`
	// Status 是当前主动开聊状态。
	Status string `json:"status"`
	// Reused 表示是否复用了本地已有会话。
	Reused bool `json:"reused"`
	// IdempotentReplay 表示是否命中既有幂等记录且未再次发送。
	IdempotentReplay bool `json:"idempotent_replay"`
	// MessageKey 是本地外发消息幂等键；未创建消息时为空。
	MessageKey string `json:"message_key,omitempty"`
	// Message 是已创建的本地外发消息；幂等回放或未发信时为空。
	Message *chatMessageDTO `json:"message,omitempty"`
}

// proactiveChatPort 是主动开聊 handler 消费的可选聊天应用能力。
type proactiveChatPort interface {
	// ProactiveChatAvailable 报告主动开聊底座是否已装配。
	ProactiveChatAvailable() bool
	// StartProactiveChat 执行受频控、幂等与熔断保护的主动开聊。
	StartProactiveChat(context.Context, chatapp.StartProactiveChatInput) (chatapp.StartProactiveChatResult, error)
}

// startProactiveChat 处理 POST /api/v1/chat/proactive，向陌生卖家或已有会话发送首条消息。
func (s *Server) startProactiveChat(w http.ResponseWriter, r *http.Request) {
	// request 是解码后的具名主动开聊请求。
	var request startProactiveChatRequest
	// decodeErr 保存解码主动开聊 JSON 请求体的错误。
	if decodeErr := decodeJSON(r, &request); decodeErr != nil {
		writeErrCode(w, http.StatusBadRequest, "chat_proactive_invalid", "请求格式错误", "")
		return
	}
	// proactiveApp、supported 校验当前聊天应用是否装配了主动开聊扩展。
	proactiveApp, supported := s.chatApplication().(proactiveChatPort)
	if !supported || !proactiveApp.ProactiveChatAvailable() {
		writeErrCode(w, http.StatusServiceUnavailable, "chat_proactive_unavailable", "主动开聊服务未启用", "")
		return
	}
	// session 是认证中间件注入的当前管理用户会话。
	session := auth.SessionFromContext(r.Context())
	// result、err 调用应用层执行受控主动开聊。
	result, err := proactiveApp.StartProactiveChat(r.Context(), chatapp.StartProactiveChatInput{
		UserID:     session.UserID,
		AccountID:  request.AccountID,
		ItemID:     request.ItemID,
		SellerID:   request.SellerID,
		RequestKey: request.RequestKey,
		Text:       request.Text,
	})
	if err != nil {
		s.writeProactiveChatError(w, r, request.AccountID, result.Record.ChatID, err)
		return
	}
	// response 是非敏感的主动开聊响应体。
	response := startProactiveChatResponse{
		ID:               result.Record.ID,
		AccountID:        result.Record.AccountID,
		ItemID:           result.Record.ItemID,
		SellerID:         result.Record.SellerID,
		ChatID:           result.Record.ChatID,
		RequestKey:       result.Record.RequestKey,
		Status:           result.Record.Status,
		Reused:           result.Reused,
		IdempotentReplay: result.IdempotentReplay,
		MessageKey:       result.Record.MessageKey,
	}
	if result.Message != nil {
		// messageDTO 保存已创建的本地外发消息摘要。
		messageDTO := newChatMessageDTOFromApplication(result.Message)
		response.Message = &messageDTO
	}
	// statusCode 在幂等回放时返回 200，新建或复用发送成功时返回 201。
	statusCode := http.StatusCreated
	if result.IdempotentReplay {
		statusCode = http.StatusOK
	}
	writeJSON(w, statusCode, response)
}

// writeProactiveChatError 将应用层主动开聊错误映射为统一 HTTP 错误包与状态码。
// 若会话已创建或已复用但后续步骤失败，在统一错误包的 details.chat_id 中返回会话标识以便续聊核对。
func (s *Server) writeProactiveChatError(w http.ResponseWriter, r *http.Request, accountID, chatID string, err error) {
	// writeError 根据是否存在已创建会话标识，决定使用带 details.chat_id 的统一错误包还是常规错误包。
	writeError := func(status int, code, message string) {
		// normalizedChatID 是去除首尾空白后的会话标识。
		normalizedChatID := strings.TrimSpace(chatID)
		// details 沿用错误包可选详情，保留首发失败后的会话标识。
		details := map[string]any{}
		if normalizedChatID != "" {
			details["chat_id"] = normalizedChatID
		}
		// block 只携带应用层脱敏原因及剩余秒数，不回显原始错误。
		var block *chatapp.ProactiveBlock
		if errors.As(err, &block) && block.Seconds > 0 {
			details["error_kind"] = block.Kind
			details["retry_after_seconds"] = block.Seconds
			w.Header().Set("Retry-After", strconv.FormatInt(block.Seconds, 10))
		}
		if len(details) > 0 {
			httpapi.WriteErrorDetails(w, status, code, message, "", details)
			return
		}
		writeErrCode(w, status, code, message, "")
	}
	switch {
	case errors.Is(err, chatapp.ErrProactiveInvalid), errors.Is(err, chatapp.ErrSendInvalidInput):
		writeError(http.StatusBadRequest, "chat_proactive_invalid", "主动开聊参数无效")
	case errors.Is(err, chatapp.ErrProactiveForbidden):
		writeError(http.StatusForbidden, "chat_session_forbidden", "无权操作该执行账号")
	case errors.Is(err, chatapp.ErrProactiveDuplicate):
		writeError(http.StatusConflict, "chat_proactive_duplicate", "同一商品与卖家已发起过主动开聊")
	case errors.Is(err, chatapp.ErrOffline):
		writeError(http.StatusConflict, "chat_account_offline", "账号当前离线，无法发送消息")
	case errors.Is(err, chatapp.ErrProactiveRateLimited):
		writeError(http.StatusTooManyRequests, "chat_proactive_rate_limited", "主动开聊触发冷却或配额上限，请稍后再试")
	case errors.Is(err, chatapp.ErrProactiveRiskBlocked):
		// 熔断只返回状态，不触发额外平台访问。
		writeError(http.StatusTooManyRequests, "chat_proactive_risk_blocked", "触发平台风控或会话失效，已暂停该账号主动开聊")
	case errors.Is(err, chatapp.ErrSessionCreatorUnavailable):
		writeError(http.StatusServiceUnavailable, "chat_session_creator_unavailable", "新建闲鱼会话能力尚未接入，且未找到可复用的已有会话")
	case errors.Is(err, chatapp.ErrProactiveUnavailable), errors.Is(err, chatapp.ErrUnavailable):
		writeError(http.StatusServiceUnavailable, "chat_proactive_unavailable", "主动开聊服务未启用")
	case errors.Is(err, chatapp.ErrProactiveSellerNotFound):
		writeError(http.StatusBadGateway, "chat_proactive_seller_not_found", "未能从商品详情获取卖家标识")
	case errors.Is(err, chatapp.ErrProactiveSellerLookup):
		writeError(http.StatusBadGateway, "chat_proactive_seller_lookup_failed", "读取商品详情卖家信息失败")
	case errors.Is(err, chatapp.ErrSendUncertain):
		writeError(http.StatusBadGateway, "chat_proactive_send_uncertain", "首条消息发送结果待确认，请先到闲鱼核对，避免重复发送")
	case errors.Is(err, chatapp.ErrStatusSave):
		writeError(http.StatusInternalServerError, "chat_proactive_status_save_failed", "消息已发送但本地状态保存失败")
	case errors.Is(err, chatapp.ErrProactiveSessionCreate):
		writeError(http.StatusBadGateway, "chat_proactive_session_create_failed", "创建闲鱼聊天会话失败")
	default:
		writeError(http.StatusBadGateway, "chat_proactive_send_failed", "发送主动开聊消息失败")
	}
}

// resetProactiveRiskBlockResponse 是管理员解除主动开聊风控熔断的具名响应体。
type resetProactiveRiskBlockResponse struct {
	// AccountID 是被解除熔断的执行账号标识。
	AccountID string `json:"account_id"`
	// ClearedCount 是本次从 blocked_risk 状态切换为已解除的记录数量。
	ClearedCount int64 `json:"cleared_count"`
}

// proactiveRiskBlockResetPort 是管理员手动解除主动开聊熔断的可选最小应用能力。
// proactiveRiskBlockResetPort 定义管理端解除指定账号主动开聊风控熔断的最小端口。
type proactiveRiskBlockResetPort interface {
	// ClearProactiveRiskBlock 清除指定账号的 blocked_risk 熔断记录并返回受影响条数。
	ClearProactiveRiskBlock(ctx context.Context, accountID string) (int64, error)
}

// proactiveRiskBlockResetAuditPort 定义可选的解除熔断操作数据库审计写入端口。
type proactiveRiskBlockResetAuditPort interface {
	// RecordProactiveRiskBlockResetAudit 追加一条不含凭据的操作审计记录。
	RecordProactiveRiskBlockResetAudit(ctx context.Context, operatorUserID int64, accountID string, clearedCount int64) error
}

// resetProactiveRiskBlock 处理 POST /api/v1/admin/chat/proactive/blocks/{account_id}/reset。
// 仅管理员可调用，只解除 blocked_risk 熔断状态而不影响正常外联记录，并同时写入脱敏日志与数据库操作审计。
func (s *Server) resetProactiveRiskBlock(w http.ResponseWriter, r *http.Request) {
	// accountID 是路径参数指定的目标执行账号标识。
	accountID := strings.TrimSpace(chi.URLParam(r, "account_id"))
	if accountID == "" {
		writeErrCode(w, http.StatusBadRequest, "chat_proactive_invalid", "执行账号标识不能为空", "")
		return
	}
	// resetApp、supported 校验当前聊天应用是否支持解除主动开聊熔断。
	resetApp, supported := s.chatApplication().(proactiveRiskBlockResetPort)
	if !supported {
		writeErrCode(w, http.StatusServiceUnavailable, "chat_proactive_unavailable", "主动开聊服务未启用", "")
		return
	}
	// clearedCount、err 执行熔断状态解除并返回受影响条数。
	clearedCount, err := resetApp.ClearProactiveRiskBlock(r.Context(), accountID)
	if err != nil {
		if errors.Is(err, chatapp.ErrProactiveInvalid) {
			writeErrCode(w, http.StatusBadRequest, "chat_proactive_invalid", "执行账号标识无效", "")
			return
		}
		if errors.Is(err, chatapp.ErrProactiveUnavailable) {
			writeErrCode(w, http.StatusServiceUnavailable, "chat_proactive_unavailable", "主动开聊服务未启用", "")
			return
		}
		writeErrCode(w, http.StatusInternalServerError, "chat_proactive_reset_failed", "解除主动开聊熔断失败", "")
		return
	}
	// session 是已通过管理员权限校验的操作者会话信息。
	session := auth.SessionFromContext(r.Context())
	// auditApp、hasAudit 优先将解除熔断操作落入数据库审计表；失败仅记录警告，不掩盖已生效的解除结果。
	if auditApp, hasAudit := s.chatApplication().(proactiveRiskBlockResetAuditPort); hasAudit {
		// auditErr 保存写入数据库操作审计失败时的错误。
		if auditErr := auditApp.RecordProactiveRiskBlockResetAudit(r.Context(), session.UserID, accountID, clearedCount); auditErr != nil {
			slog.WarnContext(r.Context(), "写入解除主动开聊熔断数据库审计失败",
				"operator_user_id", session.UserID,
				"account_id", accountID,
				"cleared_count", clearedCount,
				"err", auditErr,
			)
		}
	}
	// 审计日志仅记录操作者 ID、账号标识和解除条数，严禁记录任何凭据。
	slog.InfoContext(r.Context(), "管理员解除主动开聊熔断",
		"operator_user_id", session.UserID,
		"account_id", accountID,
		"cleared_count", clearedCount,
	)
	writeJSON(w, http.StatusOK, resetProactiveRiskBlockResponse{
		AccountID:    accountID,
		ClearedCount: clearedCount,
	})
}

// proactiveRiskBlockAuditItemResponse 表示单条管理员解除主动开聊风控熔断审计记录的响应字段。
type proactiveRiskBlockAuditItemResponse struct {
	// ID 是审计记录主键。
	ID int64 `json:"id"`
	// OperatorUserID 是执行解除操作的管理员用户 ID。
	OperatorUserID int64 `json:"operator_user_id"`
	// AccountID 是被解除熔断的执行账号标识。
	AccountID string `json:"account_id"`
	// ClearedCount 是本次实际解除的 blocked_risk 记录条数。
	ClearedCount int64 `json:"cleared_count"`
	// CreatedAtUnix 是审计写入的 Unix 秒时间戳。
	CreatedAtUnix int64 `json:"created_at_unix"`
}

// listProactiveRiskBlockAuditsResponse 是管理员查询解除主动开聊熔断审计列表的具名响应体。
type listProactiveRiskBlockAuditsResponse struct {
	// AccountID 是本次查询的目标执行账号标识。
	AccountID string `json:"account_id"`
	// Items 是按时间倒序排列的非敏感审计记录列表（无记录时序列化为空数组）。
	Items []proactiveRiskBlockAuditItemResponse `json:"items"`
}

// proactiveRiskBlockAuditListPort 定义管理端按账号查询解除主动开聊熔断审计记录的可选最小端口。
type proactiveRiskBlockAuditListPort interface {
	// ListProactiveRiskBlockResetAudits 按时间倒序读取指定账号最近的解除熔断操作审计记录。
	ListProactiveRiskBlockResetAudits(ctx context.Context, accountID string, limit int) ([]chatapp.ProactiveRiskBlockAuditRecord, error)
}

// listProactiveRiskBlockAudits 处理 GET /api/v1/admin/chat/proactive/blocks/{account_id}/audits。
// 仅管理员可调用，返回指定账号最近的主动开聊熔断解除审计记录，不包含任何凭据或业务消息内容。
func (s *Server) listProactiveRiskBlockAudits(w http.ResponseWriter, r *http.Request) {
	// accountID 是路径参数指定的目标执行账号标识。
	accountID := strings.TrimSpace(chi.URLParam(r, "account_id"))
	if accountID == "" {
		writeErrCode(w, http.StatusBadRequest, "chat_proactive_invalid", "执行账号标识不能为空", "")
		return
	}
	// limit 默认 50；显式传入时必须为 1-200 的整数。
	limit := 50
	// rawLimit 是查询参数 limit 的原始文本。
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		// parsedLimit、parseErr 解析 limit 整数值。
		parsedLimit, parseErr := strconv.Atoi(rawLimit)
		if parseErr != nil || parsedLimit < 1 || parsedLimit > 200 {
			writeErrCode(w, http.StatusBadRequest, "chat_proactive_invalid", "limit 参数必须为 1-200 的整数", "")
			return
		}
		limit = parsedLimit
	}
	// auditApp、supported 校验当前聊天应用是否支持查询解除熔断操作审计。
	auditApp, supported := s.chatApplication().(proactiveRiskBlockAuditListPort)
	if !supported {
		writeErrCode(w, http.StatusServiceUnavailable, "chat_proactive_unavailable", "主动开聊服务未启用", "")
		return
	}
	// rows、err 读取指定账号最近的解除熔断审计记录。
	rows, err := auditApp.ListProactiveRiskBlockResetAudits(r.Context(), accountID, limit)
	if err != nil {
		if errors.Is(err, chatapp.ErrProactiveInvalid) {
			writeErrCode(w, http.StatusBadRequest, "chat_proactive_invalid", "执行账号标识无效", "")
			return
		}
		if errors.Is(err, chatapp.ErrProactiveUnavailable) {
			writeErrCode(w, http.StatusServiceUnavailable, "chat_proactive_unavailable", "主动开聊服务未启用", "")
			return
		}
		writeErrCode(w, http.StatusInternalServerError, "chat_proactive_audit_query_failed", "查询解除主动开聊熔断审计失败", "")
		return
	}
	// items 确保空结果序列化为 JSON 数组 [] 而非 null。
	items := make([]proactiveRiskBlockAuditItemResponse, 0, len(rows))
	// row 是单条非敏感审计记录。
	for _, row := range rows {
		items = append(items, proactiveRiskBlockAuditItemResponse{
			ID:             row.ID,
			OperatorUserID: row.OperatorUserID,
			AccountID:      row.AccountID,
			ClearedCount:   row.ClearedCount,
			CreatedAtUnix:  row.CreatedAtUnix,
		})
	}
	writeJSON(w, http.StatusOK, listProactiveRiskBlockAuditsResponse{
		AccountID: accountID,
		Items:     items,
	})
}
