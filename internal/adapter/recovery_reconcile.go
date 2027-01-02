package adapter

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	domainchat "xianyu-go/internal/chat"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
	"xianyu-go/internal/xianyu/mtop"
)

// recoveryRunStats 汇总单轮账号恢复的脱敏统计计数，绝不含消息正文、会话 ID 或凭证。
type recoveryRunStats struct {
	// checkedSessions 是本轮检查的本地与平台会话总数。
	checkedSessions int
	// historyFetched 是本轮实际调用 FetchChatHistory 的会话数。
	historyFetched int
	// submittedMessages 是本轮通过门禁并提交给 ReplyService 的买家消息条数（不代表已确认发送成功）。
	submittedMessages int
	// skippedReasons 按分类统计跳过原因。
	skippedReasons map[string]int
	// orderSynced 标记单页订单增量同步是否完成。
	orderSynced bool
	// errorKind 记录非空错误或部分完成原因分类。
	errorKind string
}

// addSkip 累加指定跳过原因的计数。
func (s *recoveryRunStats) addSkip(reason string) {
	if s.skippedReasons == nil {
		s.skippedReasons = make(map[string]int)
	}
	s.skippedReasons[reason]++
}

// formatSkippedReasons 将跳过原因计数格式化为稳定排序的文本（如 already_replied=2,buyer_session=1），避免结构化日志将 map 整体脱敏。
func (s *recoveryRunStats) formatSkippedReasons() string {
	if s == nil || len(s.skippedReasons) == 0 {
		return ""
	}
	// keys 保存按字典序排列的跳过原因分类，保证输出稳定可检索。
	keys := make([]string, 0, len(s.skippedReasons))
	// reason 是当前遍历到的跳过原因分类。
	for reason := range s.skippedReasons {
		keys = append(keys, reason)
	}
	sort.Strings(keys)
	// parts 保存逐项格式化后的 reason=count 片段。
	parts := make([]string, 0, len(keys))
	// key 是已排序的跳过原因分类。
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", key, s.skippedReasons[key]))
	}
	return strings.Join(parts, ",")
}

// localSessionSnapshot 保存阶段一采集的本地候选会话指纹与待回复批次（暂不投递回复）。
type localSessionSnapshot struct {
	// session 是本地卖家侧自动回复候选会话元数据。
	session db.PendingReplySessionCandidate
	// newestMsgKey 是本地最新一条非系统消息的键（不分方向）。
	newestMsgKey string
	// newestSentAtMs 是本地最新一条非系统消息的 Unix 毫秒时间戳（不分方向）。
	newestSentAtMs int64
	// pendingBatch 是本地扫描到的连续未回复买家消息（时间升序），须经平台摘要复核后再决定是否投递。
	pendingBatch []db.ChatMessage
}

// pendingDispatchItem 保存经过平台摘要与历史复核后待提交给 ReplyService 的会话消息批次。
type pendingDispatchItem struct {
	// itemID 是会话关联的商品标识。
	itemID string
	// messages 是按时间升序排列的待提交买家消息。
	messages []db.ChatMessage
}

// domainOutcome 描述单个补偿域在单轮执行后的收口结果。
type domainOutcome struct {
	// executed 表示本轮是否实际执行了该域。
	executed bool
	// status 是该域结果分类（ok / partial / risk_paused / auth_expired / failed）。
	status string
	// reason 是脱敏原因分类（如 conn_lost_during_history / history_limit_reached / order_first_page_failed）。
	reason string
	// interrupted 表示该域因断线、取消或连接代次变化而中途终止。
	interrupted bool
}

// combineDomainOutcomes 将本轮消息与订单域结果合并为单一脱敏状态与原因分类（确保 partial 不会被误记为 ok）。
func combineDomainOutcomes(msg, order domainOutcome) (string, string) {
	// status 保存按严重度合并后的最终恢复状态分类。
	status := ""
	// reason 保存对应最高严重度状态的脱敏原因标签。
	reason := ""
	// outcome 依次合并消息域与订单域，高严重度优先覆盖低严重度。
	for _, outcome := range []domainOutcome{msg, order} {
		if !outcome.executed {
			continue
		}
		if status == "" || recoverySeverity(outcome.status) > recoverySeverity(status) {
			status = outcome.status
			if outcome.reason != "" {
				reason = outcome.reason
			}
		}
	}
	if status == db.RecoveryStatusOK && reason == "" {
		reason = "completed"
	}
	return status, reason
}

// recoverySeverity 定义恢复状态的严重度排序，避免 ok 覆盖 partial/failed/risk_paused/auth_expired。
func recoverySeverity(status string) int {
	switch status {
	case db.RecoveryStatusOK:
		return 1
	case db.RecoveryStatusPartial:
		return 2
	case db.RecoveryStatusFailed:
		return 3
	case db.RecoveryStatusAuthExpired:
		return 4
	case db.RecoveryStatusRiskPaused:
		return 5
	default:
		return 0
	}
}

// reconcileMessages 按“收集本地候选（暂不回复） -> 拉取平台摘要与按需补拉历史 -> 合并复核后投递”三步完成消息补偿。
func (c *RecoveryCoordinator) reconcileMessages(ctx context.Context, cookieID string, inst RecoveryAccountInstance, runGen uint64, stats *recoveryRunStats) domainOutcome {
	// windowStartMs 是消息补偿时间窗起点（Unix 毫秒）。
	windowStartMs := c.now().Add(-c.deps.Config.MessageWindow).UnixMilli()
	// partial 标记本轮消息补偿是否因异常或上限而未完整覆盖。
	partial := false
	// partialReason 保存首个导致部分完成的脱敏原因分类。
	partialReason := ""

	// localSnapshots 仅采集本地候选会话指纹与待回复批次，不立即发送回复。
	localSnapshots, localErr := c.collectLocalSnapshots(ctx, cookieID, inst, runGen, windowStartMs, stats)
	if localErr {
		partial = true
		partialReason = "local_session_list_error"
	}
	if ctx.Err() != nil || !inst.AutomationReady() || c.isGenerationReplaced(cookieID, inst, runGen) {
		stats.addSkip("conn_lost_before_platform_scan")
		stats.errorKind = "conn_lost_before_platform_scan"
		return domainOutcome{executed: true, status: db.RecoveryStatusPartial, reason: "conn_lost_before_platform_scan", interrupted: true}
	}

	// body、myID、fetchErr 单页拉取最近活跃会话列表（固定 20 条，绝不翻页）。
	body, myID, fetchErr := inst.FetchChatConversations(ctx, 0, recoveryConversationPageLimit)
	if fetchErr != nil {
		// status 保存平台错误归类。
		status := c.classifyRecoveryError(fetchErr, "conversation_list_failed", stats)
		return domainOutcome{executed: true, status: status, reason: stats.errorKind}
	}
	if c.isGenerationReplaced(cookieID, inst, runGen) {
		stats.addSkip("stale_generation_after_conv_list")
		return domainOutcome{executed: true, status: db.RecoveryStatusPartial, reason: "conn_lost_after_conv_list", interrupted: true}
	}

	// pendingDispatch 初始装入本地待回复候选，后续由平台摘要与历史结果覆写或撤回。
	pendingDispatch := make(map[string]pendingDispatchItem, len(localSnapshots))
	// chatID、snap 初始化待复核队列。
	for chatID, snap := range localSnapshots {
		if len(snap.pendingBatch) > 0 {
			pendingDispatch[chatID] = pendingDispatchItem{
				itemID:   snap.session.ItemID,
				messages: snap.pendingBatch,
			}
		}
	}

	// summaries 是非敏感的可见会话摘要列表。
	summaries := domainchat.ParseConversationSummaries(myID, body)
	// normalizedMyID 统一当前账号 ID 格式以排除己方最后发言会话。
	normalizedMyID := normalizeRecoveryID(myID)
	// summary 是当前检查的平台会话摘要。
	for _, summary := range summaries {
		if ctx.Err() != nil || !inst.AutomationReady() || c.isGenerationReplaced(cookieID, inst, runGen) {
			stats.addSkip("conn_lost_during_history")
			stats.errorKind = "conn_lost_during_history"
			return domainOutcome{executed: true, status: db.RecoveryStatusPartial, reason: "conn_lost_during_history", interrupted: true}
		}
		stats.checkedSessions++
		// local、hasLocal 检查该会话是否存在阶段一采集的本地快照。
		local, hasLocal := localSnapshots[summary.ChatID]
		if hasLocal {
			// 若平台没有比本地更新的消息（比较时间戳与消息 ID），跳过平台历史拉取并保留本地待投递批次。
			if !platformSummaryHasNewerMessage(summary, local.newestMsgKey, local.newestSentAtMs) {
				stats.addSkip("already_checked_local")
				continue
			}
			// 若平台出现了更新的己方消息（例如卖家已在手机 App 回复），撤销过期本地待回复批次且不浪费历史请求。
			if summary.LastMessageSenderID == "" || (normalizedMyID != "" && summary.LastMessageSenderID == normalizedMyID) {
				// queued 确认该会话是否存在待撤回的本地待回复批次。
				if _, queued := pendingDispatch[summary.ChatID]; queued {
					delete(pendingDispatch, summary.ChatID)
					stats.addSkip("superseded_by_platform_outgoing")
				} else {
					stats.addSkip("last_message_outgoing")
				}
				continue
			}
		}
		if !c.shouldFetchConversationHistory(ctx, cookieID, normalizedMyID, summary, windowStartMs, stats) {
			continue
		}
		if stats.historyFetched >= recoveryMaxHistorySessions {
			stats.addSkip("history_limit_reached")
			partial = true
			if partialReason == "" {
				partialReason = "history_limit_reached"
			}
			continue
		}
		// histOutcome、histBatch、histRecordErr 拉取单会话历史并提取待提交买家消息。
		histOutcome, histBatch, histRecordErr := c.fetchAndCollectHistory(ctx, cookieID, myID, inst, summary, windowStartMs, stats)
		if histOutcome.status != db.RecoveryStatusOK {
			return histOutcome
		}
		if histRecordErr {
			partial = true
			if partialReason == "" {
				partialReason = "history_record_error"
			}
		}
		// 平台历史权威覆盖同会话的本地待投递批次（若平台已回复则清空旧本地批次）。
		if len(histBatch) == 0 {
			delete(pendingDispatch, summary.ChatID)
			continue
		}
		pendingDispatch[summary.ChatID] = pendingDispatchItem{
			itemID:   summary.ItemID,
			messages: histBatch,
		}
	}

	// 阶段三：合并复核完成后再统一提交给 ReplyService。
	// chatID、item 逐会话按时间升序投递。
	for chatID, item := range pendingDispatch {
		// msg 逐条投递当前会话的待补投买家消息。
		for _, msg := range item.messages {
			if ctx.Err() != nil || !inst.AutomationReady() || c.isGenerationReplaced(cookieID, inst, runGen) {
				stats.addSkip("conn_lost_during_dispatch")
				stats.errorKind = "conn_lost_during_dispatch"
				return domainOutcome{executed: true, status: db.RecoveryStatusPartial, reason: "conn_lost_during_dispatch", interrupted: true}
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
				partial = true
				if partialReason == "" {
					partialReason = "backfill_dispatch_error"
				}
				break
			}
			if submitted {
				stats.submittedMessages++
			}
		}
	}

	if partial {
		stats.errorKind = partialReason
		return domainOutcome{executed: true, status: db.RecoveryStatusPartial, reason: partialReason}
	}
	if c.deps.Store != nil && ctx.Err() == nil && !c.isGenerationReplaced(cookieID, inst, runGen) {
		_ = c.deps.Store.RecordMessageReconciled(ctx, cookieID, c.now().Unix(), 0)
	}
	return domainOutcome{executed: true, status: db.RecoveryStatusOK, reason: "completed"}
}

// collectLocalSnapshots 采集本地卖家侧候选会话的最新消息指纹及未回复买家批次，不触发任何回复动作。
func (c *RecoveryCoordinator) collectLocalSnapshots(ctx context.Context, cookieID string, inst RecoveryAccountInstance, runGen uint64, windowStartMs int64, stats *recoveryRunStats) (map[string]localSessionSnapshot, bool) {
	// snapshots 保存会话 ID 到本地快照的映射。
	snapshots := make(map[string]localSessionSnapshot)
	if c.deps.Store == nil {
		return snapshots, false
	}
	// sessions 是窗口内卖家侧自动回复候选会话。
	sessions, listErr := c.deps.Store.ListRecentSellerAutoSessions(ctx, cookieID, windowStartMs, recoveryMaxLocalSessions)
	if listErr != nil {
		stats.addSkip("local_session_list_error")
		return snapshots, true
	}
	// session 是当前采集的本地候选会话。
	for _, session := range sessions {
		if ctx.Err() != nil || !inst.AutomationReady() || c.isGenerationReplaced(cookieID, inst, runGen) {
			break
		}
		stats.checkedSessions++
		// snap 记录该会话最新消息指纹。
		snap := localSessionSnapshot{session: session}
		// recent 是会话最近非系统消息（倒序）。
		recent, msgErr := c.deps.Store.ListRecentSessionMessages(ctx, cookieID, session.ChatID, recoveryHistoryPageLimit)
		if msgErr != nil {
			stats.addSkip("local_message_list_error")
			snapshots[session.ChatID] = snap
			continue
		}
		if len(recent) > 0 {
			snap.newestMsgKey = strings.TrimSpace(recent[0].MessageKey)
			snap.newestSentAtMs = recent[0].SentAt
			snap.pendingBatch = c.selectUnrepliedBuyerBatch(ctx, cookieID, recent, windowStartMs, stats)
		}
		snapshots[session.ChatID] = snap
	}
	return snapshots, false
}

// shouldFetchConversationHistory 判断平台会话摘要是否满足拉取历史消息的条件（不含 localSeen 屏蔽）。
func (c *RecoveryCoordinator) shouldFetchConversationHistory(ctx context.Context, cookieID, myID string, summary domainchat.ConversationSummary, windowStartMs int64, stats *recoveryRunStats) bool {
	if summary.LastMessageAt < windowStartMs {
		stats.addSkip("outside_window")
		return false
	}
	if summary.LastMessageSenderID == "" || (myID != "" && summary.LastMessageSenderID == myID) {
		stats.addSkip("last_message_outgoing")
		return false
	}
	if summary.ItemID == "" {
		stats.addSkip("missing_item_id")
		return false
	}
	if c.deps.Roles != nil {
		// role、roleErr 检查本地已持久化的角色与人工接管标记，避免浪费平台请求。
		role, roleErr := c.deps.Roles.SessionRole(ctx, cookieID, summary.ChatID, summary.ItemID)
		if roleErr != nil {
			// 脱敏告警：不打印原始错误正文或会话标识，仅记录错误分类。
			c.logger.Warn("恢复扫描查询会话角色失败，跳过本轮平台拉取", "account", cookieID, "error_kind", "role_lookup_error")
			stats.addSkip("role_lookup_error")
			return false
		}
		if role.AccountRole == "buyer" {
			stats.addSkip("buyer_role_session")
			return false
		}
		if role.AutoReplyMode == "manual" {
			stats.addSkip("manual_takeover")
			return false
		}
	}
	if c.deps.Store != nil && summary.LastMessageID != "" {
		// statuses、err 检查最新消息是否已在账本中进入终态或处理中。
		statuses, err := c.deps.Store.GetMessageStatuses(ctx, cookieID, []string{summary.LastMessageID})
		if err == nil {
			// status、exists 读取摘要最新消息的回复账本状态。
			if status, exists := statuses[summary.LastMessageID]; exists && isTerminalOrActiveLedgerStatus(status) {
				stats.addSkip("already_in_ledger")
				return false
			}
		}
	}
	return true
}

// fetchAndCollectHistory 串行拉取单会话历史、可选幂等落库，并返回筛选后的连续未回复买家消息批次。
func (c *RecoveryCoordinator) fetchAndCollectHistory(ctx context.Context, cookieID, myID string, inst RecoveryAccountInstance, summary domainchat.ConversationSummary, windowStartMs int64, stats *recoveryRunStats) (domainOutcome, []db.ChatMessage, bool) {
	stats.historyFetched++
	// body、_, fetchErr 拉取单页历史消息（固定 20 条）。
	body, _, fetchErr := inst.FetchChatHistory(ctx, summary.ChatID, 0, recoveryHistoryPageLimit)
	if fetchErr != nil {
		// status 保存平台错误归类。
		status := c.classifyRecoveryError(fetchErr, "history_fetch_failed", stats)
		return domainOutcome{executed: true, status: status, reason: stats.errorKind}, nil, false
	}
	// recordFailed 记录可选的历史落库是否出错。
	recordFailed := false
	if c.deps.History != nil {
		// session 提供最小会话归属字段，避免历史落库污染既有角色标记。
		session := db.ChatSession{
			CookieID: cookieID,
			ChatID:   summary.ChatID,
			BuyerID:  summary.PeerID,
			ItemID:   summary.ItemID,
		}
		// recordErr 保存历史落库失败时的错误；仅输出脱敏错误分类告警。
		if _, recordErr := c.deps.History.RecordHistoryPage(ctx, cookieID, summary.ChatID, myID, session, body); recordErr != nil {
			c.logger.Warn("恢复扫描写入历史消息失败，继续执行回复补偿", "account", cookieID, "error_kind", "history_record_error")
			stats.addSkip("history_record_error")
			recordFailed = true
		}
	}
	// chronological 是按从旧到新排列的平台历史消息。
	chronological := domainchat.ExtractHistoryMessages(cookieID, summary.ChatID, myID, body)
	// reversed 将历史消息翻转为最新在前，便于复用同一连续未回复买家消息筛选函数。
	reversed := make([]db.ChatMessage, 0, len(chronological))
	// index 从末尾向前收集非系统消息。
	for index := len(chronological) - 1; index >= 0; index-- {
		if chronological[index].MessageType != "system" {
			reversed = append(reversed, chronological[index])
		}
	}
	// batch 保存最终筛选出的待补投买家消息（时间升序）。
	batch := c.selectUnrepliedBuyerBatch(ctx, cookieID, reversed, windowStartMs, stats)
	return domainOutcome{executed: true, status: db.RecoveryStatusOK}, batch, recordFailed
}

// selectUnrepliedBuyerBatch 从按最新在前的消息列表中提取窗口内尾部连续的未处理买家消息，并返回时间升序切片。
func (c *RecoveryCoordinator) selectUnrepliedBuyerBatch(ctx context.Context, cookieID string, newestFirst []db.ChatMessage, windowStartMs int64, stats *recoveryRunStats) []db.ChatMessage {
	if len(newestFirst) == 0 {
		return nil
	}
	if newestFirst[0].Direction != "incoming" {
		stats.addSkip("last_message_outgoing")
		return nil
	}
	if newestFirst[0].SentAt < windowStartMs {
		stats.addSkip("outside_window")
		return nil
	}
	// collected 反向收集尾部连续的窗口内买家消息。
	collected := make([]db.ChatMessage, 0, recoveryMaxBatchMessages)
	// keys 用于一次批量查询账本状态。
	keys := make([]string, 0, recoveryMaxBatchMessages)
	// msg 是当前检查的消息。
	for _, msg := range newestFirst {
		if msg.Direction != "incoming" || msg.SentAt < windowStartMs {
			break
		}
		if strings.TrimSpace(msg.MessageKey) == "" {
			continue
		}
		collected = append(collected, msg)
		keys = append(keys, msg.MessageKey)
		if len(collected) >= recoveryMaxBatchMessages {
			break
		}
	}
	if len(collected) == 0 {
		return nil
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
	// pending 保存过滤后的未终态消息（时间升序）。
	pending := make([]db.ChatMessage, 0, len(collected))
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
		pending = append(pending, candidate)
	}
	return pending
}

// reconcileOrders 执行单页订单增量同步，并在完成后按 OrderWindow 候选窗口非阻塞唤醒既有调度器。
func (c *RecoveryCoordinator) reconcileOrders(ctx context.Context, cookieID string, inst RecoveryAccountInstance, runGen uint64, stats *recoveryRunStats) domainOutcome {
	if c.deps.SyncOrdersFirstPage == nil {
		stats.addSkip("order_sync_unconfigured")
		return domainOutcome{executed: true, status: db.RecoveryStatusOK, reason: "order_sync_unconfigured"}
	}
	// syncErr 执行仅第 1 页的订单增量 upsert（绝不在入库前过滤老订单退款或取消状态）。
	if syncErr := c.deps.SyncOrdersFirstPage(ctx, cookieID); syncErr != nil {
		if ctx.Err() != nil || c.isGenerationReplaced(cookieID, inst, runGen) {
			stats.addSkip("conn_lost_during_order_sync")
			return domainOutcome{executed: true, status: db.RecoveryStatusPartial, reason: "conn_lost_during_order_sync", interrupted: true}
		}
		// status 保存订单同步错误归类。
		status := c.classifyRecoveryError(syncErr, "order_first_page_failed", stats)
		return domainOutcome{executed: true, status: status, reason: stats.errorKind}
	}
	stats.orderSynced = true
	if c.deps.Store != nil && ctx.Err() == nil && !c.isGenerationReplaced(cookieID, inst, runGen) {
		_ = c.deps.Store.RecordOrderReconciled(ctx, cookieID, c.now().Unix(), "page1")
	}
	if !c.isGenerationReplaced(cookieID, inst, runGen) {
		if c.deps.WakeAutomationForAccount != nil {
			c.deps.WakeAutomationForAccount(cookieID, c.deps.Config.OrderWindow)
		} else if c.deps.WakeAutomation != nil {
			c.deps.WakeAutomation()
		}
	}
	return domainOutcome{executed: true, status: db.RecoveryStatusOK, reason: "completed"}
}

// classifyRecoveryError 将底层错误归类为脱敏状态码，不保留可能携带凭据的原始报错正文。
func (c *RecoveryCoordinator) classifyRecoveryError(err error, fallback string, stats *recoveryRunStats) string {
	if err == nil {
		return db.RecoveryStatusOK
	}
	if mtop.IsRiskVerificationErr(err) {
		stats.errorKind = "risk_paused"
		return db.RecoveryStatusRiskPaused
	}
	if isRecoveryAuthExpiredErr(err) {
		stats.errorKind = "auth_expired"
		return db.RecoveryStatusAuthExpired
	}
	stats.errorKind = fallback
	return db.RecoveryStatusFailed
}

// notifyFailure 在非取消情况下通过既有账号告警通道上报脱敏恢复失败分类。
func (c *RecoveryCoordinator) notifyFailure(cookieID, title, errorKind string) {
	if c.deps.Notifier == nil || strings.TrimSpace(errorKind) == "" {
		return
	}
	c.deps.Notifier.NotifyAccountAlert(cookieID, engine.AlertLevelWarn, title, fmt.Sprintf("断线恢复补偿未完成，错误分类：%s", errorKind))
}

// queueManualDuringCooldownLocked 在持锁前提下把冷却期内的手动触发标记到已启用域并排队延迟补扫，同时保留既有更长退避。
func (c *RecoveryCoordinator) queueManualDuringCooldownLocked(cookieID string, slot *recoveryAccountSlot, currentTime time.Time) {
	// dueAt 是本轮冷却窗口结束时刻，排队补扫不得早于该时刻执行。
	dueAt := slot.lastCooldownAt.Add(c.deps.Config.Cooldown)
	if c.deps.Config.MessageEnabled {
		slot.messages.dirty = true
		slot.messages.pausedReason = ""
		slot.messages.retriesUsed = 0
		if slot.messages.nextAllowedAt.Before(dueAt) {
			slot.messages.nextAllowedAt = dueAt
		}
	}
	if c.deps.Config.OrderEnabled {
		slot.orders.dirty = true
		slot.orders.pausedReason = ""
		slot.orders.retriesUsed = 0
		if slot.orders.nextAllowedAt.Before(dueAt) {
			slot.orders.nextAllowedAt = dueAt
		}
	}
	slot.lastReason = "manual"
	// earliestDue 取已启用待补扫域中最早可执行的时刻（不早于 dueAt），保留既有更长退避。
	_, _, earliestDue := c.planNextRunLocked(slot, currentTime, slot.maxRunGen)
	if !earliestDue.IsZero() {
		c.scheduleTimerLocked(c.lifecycleCtx, cookieID, slot, earliestDue)
	}
}
