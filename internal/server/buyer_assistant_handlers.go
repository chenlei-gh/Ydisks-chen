package server

import (
	"context"
	"errors"
	"net/http"
	"strings"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/auth"
)

// buyerAssistantDTO 是采购助手接口的具名响应对象；仅通过账号归属校验的本人可见 budget_cents。
type buyerAssistantDTO struct {
	// AccountID 是执行采购跟进的闲鱼账号标识。
	AccountID string `json:"account_id"`
	// ChatID 是目标会话标识。
	ChatID string `json:"chat_id"`
	// ItemID 是绑定的目标商品标识。
	ItemID string `json:"item_id"`
	// PeerUserID 是会话对端平台用户标识。
	PeerUserID string `json:"peer_user_id"`
	// Status 是生命周期状态：active、paused、completed 或 stopped。
	Status string `json:"status"`
	// PauseReason 是暂停或收口原因代码。
	PauseReason string `json:"pause_reason"`
	// GoalPrompt 是采购跟进目标文案。
	GoalPrompt string `json:"goal_prompt"`
	// FocusPoints 是重点关注事项文案。
	FocusPoints string `json:"focus_points"`
	// BudgetCents 是心理预算上限（分），仅本人可见。
	BudgetCents int64 `json:"budget_cents"`
	// AllowInquiry 表示是否允许主动询问细节。
	AllowInquiry bool `json:"allow_inquiry"`
	// AllowOffer 表示是否允许预算内主动出价。
	AllowOffer bool `json:"allow_offer"`
	// MaxRounds 是最大自动文字轮次。
	MaxRounds int `json:"max_rounds"`
	// UsedRounds 是已经成功发出的 AI 文字轮次。
	UsedRounds int `json:"used_rounds"`
	// MinIntervalMS 是两次 AI 回复的最小间隔毫秒数。
	MinIntervalMS int `json:"min_interval_ms"`
	// ExpiresAtUnix 是有效期截止 Unix 秒时间戳。
	ExpiresAtUnix int64 `json:"expires_at_unix"`
	// QuotedPriceCents 是最近确认的卖家报价（分）。
	QuotedPriceCents int64 `json:"quoted_price_cents"`
	// ConfirmedFacts 是已确认事实列表，保证非 nil。
	ConfirmedFacts []string `json:"confirmed_facts"`
	// Summary 是阶段摘要。
	Summary string `json:"summary"`
	// LastReplyAtMS 是最近一次成功发送的 Unix 毫秒时间。
	LastReplyAtMS int64 `json:"last_reply_at_ms"`
	// Generation 是配置代数。
	Generation int64 `json:"generation"`
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64 `json:"updated_at_unix"`
}

// buyerAssistantEnvelope 是采购助手查询和更新接口的统一成功响应。
type buyerAssistantEnvelope struct {
	// Configured 表示数据库是否已存在显式保存的配置。
	Configured bool `json:"configured"`
	// Assistant 保存配置详情或默认未开启模板。
	Assistant buyerAssistantDTO `json:"assistant"`
}

// buyerAssistantSaveRequest 是采购助手配置变更接口的具名请求体。
type buyerAssistantSaveRequest struct {
	// AccountID 是目标闲鱼账号标识。
	AccountID string `json:"account_id"`
	// ChatID 是目标会话标识。
	ChatID string `json:"chat_id"`
	// Action 是操作类型：save、pause、resume 或 handoff。
	Action string `json:"action"`
	// GoalPrompt 是采购目标文案。
	GoalPrompt string `json:"goal_prompt,omitempty"`
	// FocusPoints 是重点关注事项文案。
	FocusPoints string `json:"focus_points,omitempty"`
	// BudgetCents 是心理预算上限（分）。
	BudgetCents int64 `json:"budget_cents,omitempty"`
	// AllowInquiry 表示是否允许询问细节。
	AllowInquiry bool `json:"allow_inquiry,omitempty"`
	// AllowOffer 表示是否允许预算内出价。
	AllowOffer bool `json:"allow_offer,omitempty"`
	// MaxRounds 是最大自动文字轮次；零值采用默认 8 轮。
	MaxRounds int `json:"max_rounds,omitempty"`
	// MinIntervalMS 是最小回复间隔毫秒数；零值采用默认 10000。
	MinIntervalMS int `json:"min_interval_ms,omitempty"`
	// TTLHours 是有效期小时数；零值采用默认 24 小时。
	TTLHours int `json:"ttl_hours,omitempty"`
	// ResetProgress 为真时在保存时清空进度重新开始。
	ResetProgress bool `json:"reset_progress,omitempty"`
}

// buyerAssistantPort 是采购助手 handler 消费的聊天应用扩展能力。
type buyerAssistantPort interface {
	// GetBuyerAssistant 读取当前用户可见会话的采购助手配置。
	GetBuyerAssistant(ctx context.Context, userID int64, accountID, chatID string) (chatapp.BuyerAssistantView, error)
	// UpdateBuyerAssistant 执行开启保存、暂停、恢复或人工接管动作。
	UpdateBuyerAssistant(ctx context.Context, input chatapp.BuyerAssistantSaveInput) (chatapp.BuyerAssistantView, error)
}

// getChatBuyerAssistant 处理 GET /api/v1/chat/buyer-assistant。
func (s *Server) getChatBuyerAssistant(w http.ResponseWriter, r *http.Request) {
	// assistantApp 和 supported 校验当前聊天应用是否支持采购助手扩展。
	assistantApp, supported := s.chatApplication().(buyerAssistantPort)
	if !supported {
		writeErrCode(w, http.StatusServiceUnavailable, "chat_buyer_assistant_unavailable", "采购助手服务未启用", "")
		return
	}
	// session 是认证中间件注入的当前登录会话。
	session := auth.SessionFromContext(r.Context())
	if session == nil {
		writeErrCode(w, http.StatusUnauthorized, "unauthorized", "未登录", "")
		return
	}
	// accountID、chatID 是查询参数中的目标账号与会话标识。
	accountID, chatID := strings.TrimSpace(r.URL.Query().Get("account_id")), strings.TrimSpace(r.URL.Query().Get("chat_id"))
	if accountID == "" || chatID == "" {
		writeErrCode(w, http.StatusBadRequest, "chat_buyer_assistant_invalid", "缺少 account_id 或 chat_id", "")
		return
	}
	// view 和 err 保存应用层查询结果。
	view, err := assistantApp.GetBuyerAssistant(r.Context(), session.UserID, accountID, chatID)
	if err != nil {
		writeBuyerAssistantError(w, err)
		return
	}
	// 预算属于用户私有的本地安全阀配置，禁止中间缓存。
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, newBuyerAssistantEnvelope(view))
}

// putChatBuyerAssistant 处理 PUT /api/v1/chat/buyer-assistant。
func (s *Server) putChatBuyerAssistant(w http.ResponseWriter, r *http.Request) {
	// assistantApp 和 supported 校验当前聊天应用是否支持采购助手扩展。
	assistantApp, supported := s.chatApplication().(buyerAssistantPort)
	if !supported {
		writeErrCode(w, http.StatusServiceUnavailable, "chat_buyer_assistant_unavailable", "采购助手服务未启用", "")
		return
	}
	// session 是认证中间件注入的当前登录会话。
	session := auth.SessionFromContext(r.Context())
	if session == nil {
		writeErrCode(w, http.StatusUnauthorized, "unauthorized", "未登录", "")
		return
	}
	// request 保存解码后的具名请求体。
	var request buyerAssistantSaveRequest
	// decodeErr 表示请求体不是合法 JSON 或超出解码限制，此时不进入应用层。
	if decodeErr := decodeJSON(r, &request); decodeErr != nil {
		writeErrCode(w, http.StatusBadRequest, "chat_buyer_assistant_invalid", "请求格式错误", "")
		return
	}
	// view 和 err 保存应用层动作执行结果。
	view, err := assistantApp.UpdateBuyerAssistant(r.Context(), chatapp.BuyerAssistantSaveInput{
		UserID: session.UserID, AccountID: request.AccountID, ChatID: request.ChatID, Action: request.Action,
		GoalPrompt: request.GoalPrompt, FocusPoints: request.FocusPoints, BudgetCents: request.BudgetCents,
		AllowInquiry: request.AllowInquiry, AllowOffer: request.AllowOffer, MaxRounds: request.MaxRounds,
		MinIntervalMS: request.MinIntervalMS, TTLHours: request.TTLHours, ResetProgress: request.ResetProgress,
	})
	if err != nil {
		writeBuyerAssistantError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, newBuyerAssistantEnvelope(view))
}

// newBuyerAssistantEnvelope 把应用层配置视图转换为具名 HTTP 响应 DTO。
func newBuyerAssistantEnvelope(view chatapp.BuyerAssistantView) buyerAssistantEnvelope {
	// cfg 是应用层返回的配置快照。
	cfg := view.Assistant
	// facts 保证序列化为 JSON 空数组而非 null。
	facts := cfg.ConfirmedFacts
	if facts == nil {
		facts = []string{}
	}
	// status 兜底为 paused，避免未初始化字符串违反 OpenAPI enum。
	status := cfg.Status
	if status == "" {
		status = "paused"
	}
	return buyerAssistantEnvelope{
		Configured: view.Configured,
		Assistant: buyerAssistantDTO{
			AccountID: cfg.AccountID, ChatID: cfg.ChatID, ItemID: cfg.ItemID, PeerUserID: cfg.PeerUserID,
			Status: status, PauseReason: cfg.PauseReason, GoalPrompt: cfg.GoalPrompt, FocusPoints: cfg.FocusPoints,
			BudgetCents: cfg.BudgetCents, AllowInquiry: cfg.AllowInquiry, AllowOffer: cfg.AllowOffer,
			MaxRounds: cfg.MaxRounds, UsedRounds: cfg.UsedRounds, MinIntervalMS: cfg.MinIntervalMS,
			ExpiresAtUnix: cfg.ExpiresAtUnix, QuotedPriceCents: cfg.QuotedPriceCents, ConfirmedFacts: facts,
			Summary: cfg.Summary, LastReplyAtMS: cfg.LastReplyAtMS, Generation: cfg.Generation, UpdatedAtUnix: cfg.UpdatedAtUnix,
		},
	}
}

// writeBuyerAssistantError 把采购助手应用层哨兵错误映射为统一 HTTP 错误响应，不泄露预算数值。
func writeBuyerAssistantError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, chatapp.ErrInvalidInput), errors.Is(err, chatapp.ErrSendInvalidInput), errors.Is(err, chatapp.ErrBuyerAssistantActionInvalid):
		writeErrCode(w, http.StatusBadRequest, "chat_buyer_assistant_invalid", "采购助手参数无效", "")
	case errors.Is(err, chatapp.ErrBuyerAssistantRoleInvalid):
		writeErrCode(w, http.StatusBadRequest, "chat_buyer_assistant_role_invalid", "仅买家角色的会话允许开启采购助手", "")
	case errors.Is(err, chatapp.ErrBuyerAssistantNotConfigured):
		writeErrCode(w, http.StatusBadRequest, "chat_buyer_assistant_not_configured", "该会话尚未配置采购助手", "")
	case errors.Is(err, chatapp.ErrSessionForbidden):
		writeErrCode(w, http.StatusForbidden, "chat_session_forbidden", "无权访问该聊天账号", "")
	case errors.Is(err, chatapp.ErrChatSessionNotFound):
		writeErrCode(w, http.StatusNotFound, "chat_session_not_found", "聊天会话不存在", "")
	case errors.Is(err, chatapp.ErrSessionUnavailable), errors.Is(err, chatapp.ErrUnavailable):
		writeErrCode(w, http.StatusServiceUnavailable, "chat_buyer_assistant_unavailable", "采购助手服务未启用", "")
	default:
		writeErrCode(w, http.StatusInternalServerError, "chat_buyer_assistant_failed", "采购助手操作失败", "")
	}
}
