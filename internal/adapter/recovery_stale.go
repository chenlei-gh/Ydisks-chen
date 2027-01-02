package adapter

import (
	"context"
	"fmt"
	"sort"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
)

// recoveryStaleSkipReason 是超过自动回复时效的补偿消息写入回复账本的跳过原因分类。
const recoveryStaleSkipReason = "reply_window_expired"

// recoveryCandidateBatch 保存一次连续买家消息筛选后的两类结果：仍在自动回复时效内可提交回复的消息，以及只入历史与人工检查提示的过期消息。
type recoveryCandidateBatch struct {
	// replyable 是发送时间不早于回复时效起点且账本未终态的消息（时间升序），允许提交回复。
	replyable []db.ChatMessage
	// stale 是落在发现窗口内但早于回复时效起点的消息（时间升序），绝不提交回复，只登记账本并提示人工检查。
	stale []db.ChatMessage
}

// splitUnrepliedBuyerBatch 从按最新在前的消息列表中提取发现窗口内尾部连续的未处理买家消息：
// 先按账本过滤掉已终态或处理中的键，再以回复时效起点 replyStartMs 为界拆分为可回复与过期两组，均按时间升序返回。
// newestFirst 必须按时间倒序；discoveryStartMs 是发现窗口起点，replyStartMs 是自动回复时效起点（不晚于发现起点）。
func (c *RecoveryCoordinator) splitUnrepliedBuyerBatch(ctx context.Context, cookieID string, newestFirst []db.ChatMessage, discoveryStartMs, replyStartMs int64, stats *recoveryRunStats) recoveryCandidateBatch {
	if len(newestFirst) == 0 {
		return recoveryCandidateBatch{}
	}
	if newestFirst[0].Direction != "incoming" {
		stats.addSkip("last_message_outgoing")
		return recoveryCandidateBatch{}
	}
	if newestFirst[0].SentAt < discoveryStartMs {
		stats.addSkip("outside_window")
		return recoveryCandidateBatch{}
	}
	// collected 反向收集尾部连续的发现窗口内买家消息。
	collected := make([]db.ChatMessage, 0, recoveryMaxBatchMessages)
	// keys 用于一次批量查询账本状态。
	keys := make([]string, 0, recoveryMaxBatchMessages)
	// msg 是当前检查的消息。
	for _, msg := range newestFirst {
		if msg.Direction != "incoming" || msg.SentAt < discoveryStartMs {
			break
		}
		if msg.MessageKey == "" {
			continue
		}
		collected = append(collected, msg)
		keys = append(keys, msg.MessageKey)
		if len(collected) >= recoveryMaxBatchMessages {
			break
		}
	}
	if len(collected) == 0 {
		return recoveryCandidateBatch{}
	}
	// statuses 保存账本中已有消息的处理状态。
	var statuses map[string]string
	if c.deps.Store != nil {
		// statusErr 保存批量查询账本状态失败时的错误；仅输出脱敏告警，交由下游账本幂等兜底。
		var statusErr error
		statuses, statusErr = c.deps.Store.GetMessageStatuses(ctx, cookieID, keys)
		if statusErr != nil {
			c.logger.Warn("恢复扫描查询回复账本状态失败，交由下游账本兜底", "account", cookieID, "error_kind", "ledger_lookup_error")
			stats.addSkip("ledger_lookup_error")
		}
	}
	// batch 保存按回复时效拆分后的结果，两组均按时间升序。
	batch := recoveryCandidateBatch{
		replyable: make([]db.ChatMessage, 0, len(collected)),
		stale:     make([]db.ChatMessage, 0, len(collected)),
	}
	// index 倒序遍历使结果恢复从旧到新。
	for index := len(collected) - 1; index >= 0; index-- {
		// candidate 是当前待检查消息。
		candidate := collected[index]
		if statuses != nil {
			// status、exists 读取候选消息的回复账本状态。
			if status, exists := statuses[candidate.MessageKey]; exists && isTerminalOrActiveLedgerStatus(status) {
				stats.addSkip("already_in_ledger")
				continue
			}
		}
		if candidate.SentAt < replyStartMs {
			batch.stale = append(batch.stale, candidate)
			continue
		}
		batch.replyable = append(batch.replyable, candidate)
	}
	return batch
}

// dispatchRecoveryBatches 按会话 ID 与时间升序逐条提交可回复的补偿消息。
// replyWindow 是自动回复时效；每条消息在提交前都会用当时的最新时刻重新核对时效，
// 拆分时尚可回复但提交前已越过时效起点的消息不提交回复，而是转入该会话的过期集合交由 finalize 登记与提示。
// 返回 interrupted 为 true 表示因断线、取消或代次变化中途停止且原因已写入 partialReason；
// interrupted 为 false 且 partialReason 非空表示某会话提交出错但其余会话已继续处理（软性部分完成）。
func (c *RecoveryCoordinator) dispatchRecoveryBatches(ctx context.Context, cookieID string, inst RecoveryAccountInstance, runGen uint64, replyWindow time.Duration, pendingDispatch map[string]pendingDispatchItem, stats *recoveryRunStats) (bool, string) {
	// chatIDs 按会话 ID 排序，保证投递顺序确定且便于测试断言。
	chatIDs := make([]string, 0, len(pendingDispatch))
	// chatID 是当前收集的会话 ID。
	for chatID := range pendingDispatch {
		chatIDs = append(chatIDs, chatID)
	}
	sort.Strings(chatIDs)
	// partialReason 保存首个导致部分完成的脱敏原因分类。
	partialReason := ""
	// chatID 是当前投递的会话标识。
	for _, chatID := range chatIDs {
		// item 是该会话经过复核后的待投递条目；提交前转入的过期消息会写回到 pendingDispatch。
		item := pendingDispatch[chatID]
		// msg 是逐条投递的买家消息。
		for _, msg := range item.messages {
			if ctx.Err() != nil || !inst.AutomationReady() || c.isGenerationReplaced(cookieID, inst, runGen) {
				stats.addSkip("conn_lost_during_dispatch")
				stats.errorKind = "conn_lost_during_dispatch"
				pendingDispatch[chatID] = item
				return true, "conn_lost_during_dispatch"
			}
			// 提交前用最新时刻重算时效起点；拆分后耗时较长时，原本可回复的消息可能已越过时效，此时绝不提交回复。
			if msg.SentAt < c.now().Add(-replyWindow).UnixMilli() {
				item.stale = append(item.stale, msg)
				stats.addSkip("reply_window_expired_before_dispatch")
				continue
			}
			// submitted、err 经统一角色校验、账本与 AI 回复链路提交。
			submitted, err := inst.HandleBackfillMessage(ctx, engine.ChatMessage{
				AccountID:    cookieID,
				ChatID:       chatID,
				SenderUserID: msg.SenderID,
				SenderName:   msg.SenderName,
				Text:         msg.Content,
				MessageID:    msg.MessageKey,
				ItemID:       item.itemID,
				ObservedAt:   msg.SentAt,
			})
			if err != nil {
				stats.addSkip("backfill_dispatch_error")
				if partialReason == "" {
					partialReason = "backfill_dispatch_error"
				}
				break
			}
			if submitted {
				stats.submittedMessages++
			}
		}
		// 写回条目，使提交前转入过期集合的消息能被 finalize 统一登记与提示。
		pendingDispatch[chatID] = item
	}
	return false, partialReason
}

// finalizeStaleMessages 把本轮所有过期买家消息幂等登记为回复账本 skipped，并发送一条脱敏的人工检查提示。
// staleByChat 以会话 ID 为键，条目中的 itemID 用于账本新行关联商品，stale 为该会话的过期消息。
// 登记失败时返回 false 并记录 stale_ledger_mark_error，调用方不得推进对账进度，以便下一轮重新发现。
// 提示正文只含会话数、消息数与时间范围，绝不含会话 ID、买家 ID、商品 ID 或消息正文。
func (c *RecoveryCoordinator) finalizeStaleMessages(ctx context.Context, cookieID string, runGen uint64, inst RecoveryAccountInstance, staleByChat map[string]pendingDispatchItem, stats *recoveryRunStats) bool {
	if len(staleByChat) == 0 {
		return true
	}
	// skips 汇总待登记的消息键元数据；msgCount 与时间范围用于脱敏提示。
	skips := make([]db.ReplyLedgerSkip, 0, len(staleByChat))
	// msgCount 是过期消息总数。
	msgCount := 0
	// earliest、latest 是过期消息的最早与最晚发送时间（Unix 毫秒），零值表示尚未初始化。
	var earliest, latest int64
	// chatID、item 是按会话分组的过期条目。
	for chatID, item := range staleByChat {
		// msg 是当前会话的过期消息。
		for _, msg := range item.stale {
			skips = append(skips, db.ReplyLedgerSkip{
				ChatID:     chatID,
				ItemID:     item.itemID,
				SenderID:   msg.SenderID,
				MessageKey: msg.MessageKey,
				SentAtMs:   msg.SentAt,
			})
			msgCount++
			if earliest == 0 || msg.SentAt < earliest {
				earliest = msg.SentAt
			}
			if msg.SentAt > latest {
				latest = msg.SentAt
			}
		}
	}
	if c.deps.Store != nil {
		// _, markErr 登记账本；失败时不推进进度以便下一轮重试。
		if _, markErr := c.deps.Store.MarkMessagesSkipped(ctx, cookieID, skips, recoveryStaleSkipReason, c.now().Unix()); markErr != nil {
			if ctx.Err() == nil {
				c.logger.Warn("恢复扫描登记过期消息跳过状态失败", "account", cookieID, "error_kind", "stale_ledger_mark_error")
			}
			stats.addSkip("stale_ledger_mark_error")
			return false
		}
	}
	stats.staleMessages = msgCount
	stats.staleSessions = len(staleByChat)
	stats.addSkip(recoveryStaleSkipReason)
	c.notifyStaleMessages(ctx, cookieID, runGen, inst, len(staleByChat), msgCount, earliest, latest)
	return true
}

// notifyStaleMessages 发送一条脱敏的人工检查提示；连接已断开、已取消或代次变化时静默跳过，避免旧任务干扰新连接。
func (c *RecoveryCoordinator) notifyStaleMessages(ctx context.Context, cookieID string, runGen uint64, inst RecoveryAccountInstance, sessions, messages int, earliestMs, latestMs int64) {
	if c.deps.Notifier == nil || ctx.Err() != nil || inst == nil || !inst.AutomationReady() || c.isGenerationReplaced(cookieID, inst, runGen) {
		return
	}
	// earliest、latest 是格式化到分钟的时间范围文本。
	earliest, latest := c.formatRecoveryNoticeTime(earliestMs), c.formatRecoveryNoticeTime(latestMs)
	// body 只包含计数与时间范围，不含任何会话、买家、商品标识或消息正文。
	body := fmt.Sprintf("断线恢复发现 %d 个会话共 %d 条超过自动回复时效的买家消息未自动回复，已仅记录到历史，请人工检查。时间范围：%s 至 %s", sessions, messages, earliest, latest)
	c.deps.Notifier.NotifyAccountAlert(cookieID, engine.AlertLevelWarn, "恢复发现待人工检查的历史消息", truncateRecoveryNotice(body))
}

// formatRecoveryNoticeTime 把 Unix 毫秒时间戳格式化为脱敏提示使用的本地分钟级文本；非正数视为未知并返回占位符。
func (c *RecoveryCoordinator) formatRecoveryNoticeTime(tsMs int64) string {
	if tsMs <= 0 {
		return "-"
	}
	return time.UnixMilli(tsMs).Format(recoveryNoticeTimeLayout)
}
