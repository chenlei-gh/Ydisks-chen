package db

import (
	"context"
	"strings"
	"time"
)

// MarkProactiveBuyerSession 把主动开聊目标会话持久化标记为买家角色、人工接管模式与 proactive_outreach 角色来源。
// ctx 控制数据库写入生命周期；cookieID、chatID 定位会话；itemID、buyerUserID、sellerUserID 为商品与双方非敏感平台标识。
// 对刚通过 SessionCreator 创建、本地尚无行的会话，先以 INSERT IGNORE 建立角色壳行再更新，避免 UPDATE 命中 0 行导致角色丢失。
// peerUserID 为目标卖家对端标识，同步写入历史对端列 buyer_id；该方法不覆盖已有会话标题、未读数或消息摘要。
func (s *ChatStore) MarkProactiveBuyerSession(ctx context.Context, cookieID, chatID, itemID, buyerUserID, sellerUserID, peerUserID string) error {
	if s == nil || s.DB == nil {
		return ErrNotFound
	}
	// accountID、normalizedChatID 是去除首尾空白后的定位标识；为空时拒绝写入。
	accountID, normalizedChatID := strings.TrimSpace(cookieID), strings.TrimSpace(chatID)
	if accountID == "" || normalizedChatID == "" {
		return ErrNotFound
	}
	// normalizedItem 是去除首尾空白后的目标商品标识，作为角色绑定商品持久化。
	normalizedItem := strings.TrimSpace(itemID)
	// buyerUser 是己方买家平台标识，仅非空时写入会话买家列。
	buyerUser := strings.TrimSpace(buyerUserID)
	// sellerUser 是目标卖家平台标识，仅非空时写入会话卖家列。
	sellerUser := strings.TrimSpace(sellerUserID)
	// peerUser 是历史对端列 buyer_id 使用的卖家标识，缺省时回退 sellerUser。
	peerUser := strings.TrimSpace(peerUserID)
	if peerUser == "" {
		peerUser = sellerUser
	}
	// now 是本次角色标记的 Unix 秒时间戳。
	now := time.Now().UTC().Unix()
	// insertQuery 使用方言兼容的忽略冲突 INSERT 建行，外键要求调用方账号已存在于 cookies 表（主动开聊账号必已存在）。
	insertQuery := dialectInsertIgnorePrefix(s.Dialect) + ` INTO chat_sessions
		(cookie_id,chat_id,buyer_id,item_id,account_role,buyer_user_id,seller_user_id,role_item_id,role_source,auto_reply_mode,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)` + dialectInsertIgnore(s.Dialect, []string{"cookie_id", "chat_id"})
	// err 保存会话壳行幂等插入的数据库错误；外键或约束失败时立即返回，不继续更新角色。
	if _, err := s.DB.ExecContext(ctx, insertQuery,
		accountID, normalizedChatID, peerUser, normalizedItem, "buyer", buyerUser, sellerUser, normalizedItem,
		"proactive_outreach", "manual", now, now); err != nil {
		return err
	}
	// 固定写入 buyer/manual/proactive_outreach 三元事实，使后续入站同步 UpsertSession/SaveMessage 的 CASE 分支保留该角色。
	_, err := s.DB.ExecContext(ctx, `UPDATE chat_sessions SET
		account_role='buyer', auto_reply_mode='manual',
		buyer_id=CASE WHEN ?<>'' THEN ? ELSE buyer_id END,
		buyer_user_id=CASE WHEN ?<>'' THEN ? ELSE buyer_user_id END,
		seller_user_id=CASE WHEN ?<>'' THEN ? ELSE seller_user_id END,
		role_item_id=CASE WHEN ?<>'' THEN ? ELSE role_item_id END,
		role_source='proactive_outreach', updated_at=?
		WHERE cookie_id=? AND chat_id=?`,
		peerUser, peerUser,
		buyerUser, buyerUser,
		sellerUser, sellerUser,
		normalizedItem, normalizedItem,
		now, accountID, normalizedChatID)
	return err
}
