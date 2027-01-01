package engine

import (
	"context"
	"strings"
)

// HandleBackfillMessage 通过统一角色校验与持久化账本回复入口处理一条补偿消息（单条或已聚合连续买家消息）。
// 返回 handled=true 表示通过了卖家角色与自动回复门禁并已交由 ReplyService 处理；
// 买家侧会话、人工接管会话或未装配回复服务时返回 (false, nil)。
func (a *Account) HandleBackfillMessage(ctx context.Context, m ChatMessage) (bool, error) {
	if a == nil || a.reply == nil {
		return false, nil
	}
	if strings.TrimSpace(m.ChatID) == "" || strings.TrimSpace(m.MessageID) == "" {
		return false, nil
	}
	// 统一绑定当前运行账号身份与最新凭证快照，确保 canAutoReply 按当前账号执行核验。
	m.AccountID = a.CookieID
	m.CookieStr = a.currentCookieStr()
	if !a.canAutoReply(ctx, m) {
		return false, nil
	}
	return true, a.reply.HandleWithSource(ctx, m, ReplySourceBackfill)
}
