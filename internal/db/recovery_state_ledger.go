package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// recoveryLedgerSkipChunkLimit 是单次账本跳过登记最多携带的消息键数量；调用方通常远低于该上限，此处仅防御性封顶。
const recoveryLedgerSkipChunkLimit = 100

// ReplyLedgerSkip 描述一条仅需在回复账本中登记为跳过状态的入站消息最小元数据，不含消息正文与凭证。
type ReplyLedgerSkip struct {
	// ChatID 是消息所属会话标识，账本新行必填。
	ChatID string
	// ItemID 是会话关联的商品标识，允许为空。
	ItemID string
	// SenderID 是消息发送方用户标识，允许为空。
	SenderID string
	// MessageKey 是平台稳定消息 ID，账本幂等键。
	MessageKey string
	// SentAtMs 是消息发送时间的 Unix 毫秒时间戳。
	SentAtMs int64
}

// MarkMessagesSkipped 将一组超过自动回复时效的补偿消息幂等登记为 skipped：
// 不存在的键插入新行；已处于 pending / failed 的键原地更新为 skipped；
// 其余状态（processing / sending / sent / skipped / superseded / uncertain / needs_review）一律不覆盖，
// 以免干扰实时链路正在处理或已有终态的消息。reason 写入 error_kind 列说明跳过原因。
// 返回实际登记（插入或更新）的行数；任一键在事务期间被其他执行者并发抢占时视为已处理而非错误，
// 且插入语句按方言使用冲突即忽略形式，保证 PostgreSQL 事务不会因 unique violation 进入 aborted 状态。
// 本方法只访问本地数据库，不触发任何平台请求。
func (r *RecoveryStore) MarkMessagesSkipped(ctx context.Context, cookieID string, messages []ReplyLedgerSkip, reason string, nowUnix int64) (int, error) {
	if r == nil || r.DB == nil {
		return 0, errors.New("恢复进度仓储未初始化")
	}
	// normalizedAccount 去除账号标识首尾空白。
	normalizedAccount := strings.TrimSpace(cookieID)
	if normalizedAccount == "" || len(messages) == 0 {
		return 0, nil
	}
	// safeReason 裁剪跳过原因，确保不超过 error_kind 列宽。
	safeReason := truncateRunes(strings.TrimSpace(reason), 60)
	// marked 累计所有分块实际登记的行数。
	marked := 0
	// start 是当前分块在输入切片中的起始下标。
	for start := 0; start < len(messages); start += recoveryLedgerSkipChunkLimit {
		// end 是当前分块的结束下标（不含）。
		end := start + recoveryLedgerSkipChunkLimit
		if end > len(messages) {
			end = len(messages)
		}
		// chunkMarked、chunkErr 保存当前分块的登记行数与错误。
		chunkMarked, chunkErr := r.markMessagesSkippedChunk(ctx, normalizedAccount, messages[start:end], safeReason, nowUnix)
		if chunkErr != nil {
			return marked, chunkErr
		}
		marked += chunkMarked
	}
	return marked, nil
}

// markMessagesSkippedChunk 在单个事务内登记一批消息键为 skipped；先条件更新可重试行，再为不存在的键插入新行。
func (r *RecoveryStore) markMessagesSkippedChunk(ctx context.Context, cookieID string, messages []ReplyLedgerSkip, reason string, nowUnix int64) (int, error) {
	// tx、txErr 开启事务以保障本分块登记的原子性。
	tx, txErr := r.DB.BeginTx(ctx, nil)
	if txErr != nil {
		return 0, fmt.Errorf("开启回复账本跳过登记事务失败: %w", txErr)
	}
	// committed 控制 defer 是否回滚未提交事务。
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	// updateSQL 仅把 pending / failed 行推进为 skipped，其余状态保持不动。
	updateSQL := r.rebind(`UPDATE incoming_reply_ledger
		SET status = ?, error_kind = ?, updated_at_unix = ?
		WHERE cookie_id = ? AND message_key = ? AND status IN (?, ?)`)
	// insertSQL 为尚无账本行的消息直接写入 skipped 终态；冲突即忽略子句由方言决定，绝不触发唯一键错误。
	insertSQL := r.rebind(r.insertSkipSQL())
	// marked 保存本分块实际登记的行数。
	marked := 0
	// seen 去重本批输入中重复出现的消息键。
	seen := make(map[string]struct{}, len(messages))
	// msg 是当前待登记的消息元数据。
	for _, msg := range messages {
		// key 去除空白后的消息幂等键。
		key := strings.TrimSpace(msg.MessageKey)
		if key == "" {
			continue
		}
		// duplicated 表示本批内已处理过相同消息键。
		if _, duplicated := seen[key]; duplicated {
			continue
		}
		seen[key] = struct{}{}
		// res、updateErr 尝试把可重试行更新为 skipped。
		res, updateErr := tx.ExecContext(ctx, updateSQL, ReplyLedgerStatusSkipped, reason, nowUnix, cookieID, key, ReplyLedgerStatusPending, ReplyLedgerStatusFailed)
		if updateErr != nil {
			return 0, fmt.Errorf("更新回复账本跳过状态失败: %w", updateErr)
		}
		// affected、affErr 保存条件更新命中的行数。
		affected, affErr := res.RowsAffected()
		if affErr != nil {
			return 0, fmt.Errorf("读取回复账本跳过更新行数失败: %w", affErr)
		}
		if affected > 0 {
			marked++
			continue
		}
		// chatID 是新行必填的会话标识；缺失时跳过该键而不中断整批。
		chatID := strings.TrimSpace(msg.ChatID)
		if chatID == "" {
			continue
		}
		// res、insertErr 为不存在的键插入 skipped 新行；冲突即忽略语句保证并发抢占不会报错，
		// 也不会像裸 INSERT 那样在 PostgreSQL 上触发 unique violation 并使整个事务进入 aborted 状态。
		res, insertErr := tx.ExecContext(ctx, insertSQL,
			cookieID, chatID, key, strings.TrimSpace(msg.ItemID), strings.TrimSpace(msg.SenderID), msg.SentAtMs,
			"backfill", ReplyLedgerStatusSkipped, fmt.Sprintf("recovery-stale-%d", nowUnix), reason, nowUnix, nowUnix,
		)
		if insertErr != nil {
			return 0, fmt.Errorf("插入回复账本跳过记录失败: %w", insertErr)
		}
		// inserted、insErr 保存实际插入行数；为 0 表示其他执行者已并发写入该键，视为已处理不计入登记数。
		inserted, insErr := res.RowsAffected()
		if insErr != nil {
			return 0, fmt.Errorf("读取回复账本跳过插入行数失败: %w", insErr)
		}
		if inserted == 0 {
			continue
		}
		marked++
	}
	// commitErr 提交事务。
	if commitErr := tx.Commit(); commitErr != nil {
		return 0, fmt.Errorf("提交回复账本跳过登记事务失败: %w", commitErr)
	}
	committed = true
	return marked, nil
}

// insertSkipSQL 返回三方言兼容的账本跳过行插入语句：SQLite / PostgreSQL 在 (cookie_id, message_key) 唯一索引上
// 使用 ON CONFLICT DO NOTHING，MySQL 使用 INSERT IGNORE。沿用预算计数器的方言工具，
// 目的是让并发抢占只表现为影响行数为 0，而不是抛出唯一键错误：PostgreSQL 中事务内任一语句报错都会使事务
// 进入 aborted 状态，后续同事务语句与 Commit 全部失败，进而导致同分块其余消息键无法登记。
func (r *RecoveryStore) insertSkipSQL() string {
	return DialectInsertIgnorePrefix(r.Dialect) + ` INTO incoming_reply_ledger
		(cookie_id, chat_id, message_key, item_id, sender_id, message_sent_at_ms, source, status, batch_key, attempt_count, error_kind, created_at_unix, updated_at_unix)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)` + DialectInsertIgnore(r.Dialect, []string{"cookie_id", "message_key"})
}
