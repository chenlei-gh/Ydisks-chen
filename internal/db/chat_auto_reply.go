package db

import (
	"context"
	"database/sql"
	"errors"
)

// IsAutoReplyAllowed 只读检查会话当前是否仍处于自动回复模式，不递增 reply_gate_version。
// 供 AI 回复在会话发送锁内做最终复核，避免复核本身产生写操作。
// cookieID、chatID 定位会话；无本地会话行时与 ClaimAutoReply 一致返回 true。
func (s *ChatStore) IsAutoReplyAllowed(ctx context.Context, cookieID, chatID string) (bool, error) {
	// mode 保存数据库中的自动回复模式。
	var mode string
	// err 保存查询结果；sql.ErrNoRows 表示尚未持久化的人工接管设置。
	err := s.DB.QueryRowContext(ctx, `SELECT auto_reply_mode FROM chat_sessions WHERE cookie_id=? AND chat_id=?`, cookieID, chatID).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return mode == "auto", nil
}
