package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/db"
)

// GetBuyerAssistant 读取指定会话的采购助手配置并转换为应用层模型；未配置时返回 ErrBuyerAssistantNotConfigured。
func (r chatRepository) GetBuyerAssistant(ctx context.Context, accountID, chatID string) (chatapp.BuyerAssistantConfig, error) {
	if r.store == nil || r.store.BuyerAssistant == nil {
		return chatapp.BuyerAssistantConfig{}, chatapp.ErrSessionUnavailable
	}
	// row 和 err 保存数据库持久化配置行与查询错误。
	row, err := r.store.BuyerAssistant.Get(ctx, strings.TrimSpace(accountID), strings.TrimSpace(chatID))
	if errors.Is(err, db.ErrNotFound) {
		return chatapp.BuyerAssistantConfig{}, chatapp.ErrBuyerAssistantNotConfigured
	}
	if err != nil {
		return chatapp.BuyerAssistantConfig{}, err
	}
	return buyerAssistantRowToConfig(row), nil
}

// SaveBuyerAssistantActive 持久化开启或更新后的采购助手配置并返回最新行。
func (r chatRepository) SaveBuyerAssistantActive(ctx context.Context, userID int64, cfg chatapp.BuyerAssistantConfig, resetProgress bool, ttlHours int) (chatapp.BuyerAssistantConfig, error) {
	if r.store == nil || r.store.BuyerAssistant == nil {
		return chatapp.BuyerAssistantConfig{}, chatapp.ErrSessionUnavailable
	}
	// saved 和 err 保存 UPSERT 后的数据库行及写入错误。
	saved, err := r.store.BuyerAssistant.SaveActive(ctx, db.BuyerAssistantSaveInput{
		UserID: userID, CookieID: strings.TrimSpace(cfg.AccountID), ChatID: strings.TrimSpace(cfg.ChatID),
		ItemID: strings.TrimSpace(cfg.ItemID), PeerUserID: strings.TrimSpace(cfg.PeerUserID),
		GoalPrompt: cfg.GoalPrompt, FocusPoints: cfg.FocusPoints, BudgetCents: cfg.BudgetCents,
		AllowInquiry: cfg.AllowInquiry, AllowOffer: cfg.AllowOffer, MaxRounds: cfg.MaxRounds,
		MinIntervalMS: cfg.MinIntervalMS, TTLHours: ttlHours, ResetProgress: resetProgress, NowUnix: time.Now().Unix(),
	})
	if err != nil {
		return chatapp.BuyerAssistantConfig{}, err
	}
	return buyerAssistantRowToConfig(saved), nil
}

// SetBuyerAssistantPaused 按指定原因暂停非终态采购助手配置；空原因由存储层按默认暂停处理。
func (r chatRepository) SetBuyerAssistantPaused(ctx context.Context, accountID, chatID, reason string) (bool, error) {
	if r.store == nil || r.store.BuyerAssistant == nil {
		return false, chatapp.ErrSessionUnavailable
	}
	// normalizedReason 保证传入非空暂停原因。
	normalizedReason := strings.TrimSpace(reason)
	if normalizedReason == "" {
		normalizedReason = "user_pause"
	}
	return r.store.BuyerAssistant.PauseBuyerAssistantState(ctx, accountID, chatID, normalizedReason, "", "", time.Now().Unix())
}

// ResumeBuyerAssistantConfig 恢复处于 paused 状态的配置；ttlHours 仅在原有效期已过期时用于顺延。
func (r chatRepository) ResumeBuyerAssistantConfig(ctx context.Context, accountID, chatID string, ttlHours int) (bool, error) {
	if r.store == nil || r.store.BuyerAssistant == nil {
		return false, chatapp.ErrSessionUnavailable
	}
	if ttlHours <= 0 {
		ttlHours = 24
	}
	return r.store.BuyerAssistant.ResumeBuyerAssistant(ctx, accountID, chatID, ttlHours, time.Now().Unix())
}

// PauseBuyerAssistantManual 在 Web 人工发送或切换人工模式时把非终态采购助手切为 manual_takeover。
func (r chatRepository) PauseBuyerAssistantManual(ctx context.Context, accountID, chatID string) error {
	if r.store == nil || r.store.BuyerAssistant == nil {
		return nil
	}
	// err 保存人工接管暂停写入失败原因；仅由调用方记录脱敏日志，不阻断人工发送。
	_, err := r.store.BuyerAssistant.PauseBuyerAssistantManual(ctx, accountID, chatID, "manual_takeover", time.Now().Unix())
	return err
}

// MarkProactiveBuyerSession 把主动开聊会话的 buyer/manual/proactive_outreach 角色事实持久化到 chat_sessions。
func (r chatRepository) MarkProactiveBuyerSession(ctx context.Context, session chatapp.Session) error {
	if r.store == nil || r.store.Chats == nil {
		return chatapp.ErrSessionUnavailable
	}
	return r.store.Chats.MarkProactiveBuyerSession(ctx, session.AccountID, session.ChatID, session.ItemID, session.BuyerUserID, session.SellerUserID, session.PeerUserID)
}

// buyerAssistantRowToConfig 把数据库行映射为应用层配置并还原非 nil 事实列表。
func buyerAssistantRowToConfig(row db.BuyerAssistantSession) chatapp.BuyerAssistantConfig {
	// facts 保存从 JSON 还原的已确认事实列表。
	facts := []string{}
	// trimmed 是去除首尾空白后的事实 JSON 文本；为空时保留空数组。
	if trimmed := strings.TrimSpace(row.ConfirmedFactsJSON); trimmed != "" {
		_ = json.Unmarshal([]byte(trimmed), &facts)
	}
	if facts == nil {
		facts = []string{}
	}
	return chatapp.BuyerAssistantConfig{
		AccountID: row.CookieID, ChatID: row.ChatID, ItemID: row.ItemID, PeerUserID: row.PeerUserID,
		Status: row.Status, PauseReason: row.PauseReason, GoalPrompt: row.GoalPrompt, FocusPoints: row.FocusPoints,
		BudgetCents: row.BudgetCents, AllowInquiry: row.AllowInquiry, AllowOffer: row.AllowOffer,
		MaxRounds: row.MaxRounds, UsedRounds: row.UsedRounds, MinIntervalMS: row.MinIntervalMS,
		ExpiresAtUnix: row.ExpiresAtUnix, QuotedPriceCents: row.QuotedPriceCents, ConfirmedFacts: facts,
		Summary: row.Summary, LastReplyAtMS: row.LastReplyAtMS, Generation: row.Generation, UpdatedAtUnix: row.UpdatedAtUnix,
	}
}
