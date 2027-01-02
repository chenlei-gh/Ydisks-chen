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
	// staleMessages 是本轮发现并登记为跳过的过期买家消息总数（受单会话批量上限约束，是下界）。
	staleMessages int
	// staleSessions 是本轮包含过期买家消息的会话数。
	staleSessions int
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
	// stale 是本地扫描到但已超过自动回复时效的买家消息（时间升序），只登记账本与人工检查提示，绝不投递。
	stale []db.ChatMessage
}

// pendingDispatchItem 保存经过平台摘要与历史复核后待提交给 ReplyService 的会话消息批次，以及只登记不投递的过期消息。
type pendingDispatchItem struct {
	// itemID 是会话关联的商品标识。
	itemID string
	// messages 是按时间升序排列的待提交买家消息（仍在自动回复时效内）。
	messages []db.ChatMessage
	// stale 是按时间升序排列的过期买家消息，只登记账本与人工检查提示。
	stale []db.ChatMessage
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
// 消息发现回溯窗口由 checkpoint 估算的断线缺口动态扩大（上限 12h，自动回复时效配置更大时以配置为准）；自动回复时效仍固定为 MessageWindow，
// 落在发现窗口内但早于时效起点的旧消息只入历史与脱敏人工检查提示，绝不提交回复；提交前会再次核对时效。
// 发现窗口被上限截断时发送脱敏提示并以 partial 收口，但窗口内范围已扫描完毕，因此仍推进对账进度。
func (c *RecoveryCoordinator) reconcileMessages(ctx context.Context, cookieID string, inst RecoveryAccountInstance, runGen uint64, checkpoint db.AccountRecoveryState, stats *recoveryRunStats) domainOutcome {
	// now 是本轮统一的窗口计算基准时刻。
	now := c.now()
	// discoveryWindow 是按缺口估算的消息发现回溯窗口，不小于自动回复时效窗口；capped 表示真实缺口已超出该窗口。
	discoveryWindow, capped := recoveryDiscoveryWindow(c.deps.Config.MessageWindow, checkpoint, now)
	// discoveryStartMs 是消息发现窗口起点（Unix 毫秒），决定哪些会话与消息会被扫描。
	discoveryStartMs := now.Add(-discoveryWindow).UnixMilli()
	// replyStartMs 是自动回复时效起点（Unix 毫秒），早于它的消息只登记不回复。
	replyStartMs := now.Add(-c.deps.Config.MessageWindow).UnixMilli()
	// partial 标记本轮消息补偿是否因异常或上限而未完整覆盖。
	partial := false
	// partialReason 保存首个导致部分完成的脱敏原因分类。
	partialReason := ""
	if capped {
		// 发现窗口被截断时更早的消息本轮不会被扫描，必须发出脱敏提示并以 partial 收口，不得误报全成功。
		c.notifyDiscoveryCapped(ctx, cookieID, runGen, inst, discoveryWindow)
		stats.addSkip("discovery_window_capped")
	}

	// localSnapshots 仅采集本地候选会话指纹与待回复批次，不立即发送回复。
	localSnapshots, localErr := c.collectLocalSnapshots(ctx, cookieID, inst, runGen, discoveryStartMs, replyStartMs, stats)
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
	// chatID、snap 初始化待复核队列；只要存在可回复或过期消息就保留本地条目。
	for chatID, snap := range localSnapshots {
		if len(snap.pendingBatch) > 0 || len(snap.stale) > 0 {
			pendingDispatch[chatID] = pendingDispatchItem{
				itemID:   snap.session.ItemID,
				messages: snap.pendingBatch,
				stale:    snap.stale,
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
		if !c.shouldFetchConversationHistory(ctx, cookieID, normalizedMyID, summary, discoveryStartMs, stats) {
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
		// histOutcome、histItem、histRecordErr 拉取单会话历史并提取待提交买家消息与过期消息。
		histOutcome, histItem, histRecordErr := c.fetchAndCollectHistory(ctx, cookieID, myID, inst, summary, discoveryStartMs, replyStartMs, stats)
		if histOutcome.status != db.RecoveryStatusOK {
			return histOutcome
		}
		if histRecordErr {
			partial = true
			if partialReason == "" {
				partialReason = "history_record_error"
			}
		}
		// 平台历史权威覆盖同会话的本地待投递批次；可回复与过期均为空时才撤销该会话条目。
		if len(histItem.messages) == 0 && len(histItem.stale) == 0 {
			delete(pendingDispatch, summary.ChatID)
			continue
		}
		histItem.itemID = summary.ItemID
		pendingDispatch[summary.ChatID] = histItem
	}

	// 阶段三：合并复核完成后再统一提交给 ReplyService；过期消息不进入投递，提交前会再次核对自动回复时效。
	if interrupted, abortReason := c.dispatchRecoveryBatches(ctx, cookieID, inst, runGen, c.deps.Config.MessageWindow, pendingDispatch, stats); interrupted {
		return domainOutcome{executed: true, status: db.RecoveryStatusPartial, reason: abortReason, interrupted: true}
	} else if abortReason != "" {
		partial = true
		if partialReason == "" {
			partialReason = abortReason
		}
	}
	// 投递结束后再次确认连接、取消与代次仍有效，避免已作废的旧任务登记过期消息或推进进度。
	if ctx.Err() != nil || !inst.AutomationReady() || c.isGenerationReplaced(cookieID, inst, runGen) {
		stats.addSkip("conn_lost_after_dispatch")
		stats.errorKind = "conn_lost_after_dispatch"
		return domainOutcome{executed: true, status: db.RecoveryStatusPartial, reason: "conn_lost_after_dispatch", interrupted: true}
	}

	// staleByChat 汇总本轮所有会话的过期消息，供统一登记与脱敏提示。
	staleByChat := make(map[string]pendingDispatchItem)
	// chatID、item 遍历复核后的条目，仅保留含过期消息的会话。
	for chatID, item := range pendingDispatch {
		if len(item.stale) > 0 {
			staleByChat[chatID] = item
		}
	}
	if !c.finalizeStaleMessages(ctx, cookieID, runGen, inst, staleByChat, stats) {
		return domainOutcome{executed: true, status: db.RecoveryStatusPartial, reason: "stale_ledger_mark_error"}
	}
	if partial {
		stats.errorKind = partialReason
		return domainOutcome{executed: true, status: db.RecoveryStatusPartial, reason: partialReason}
	}
	if c.deps.Store != nil && ctx.Err() == nil && !c.isGenerationReplaced(cookieID, inst, runGen) {
		// saveErr 反映扫描起点的持久化结果；扫描期间可能挂起，不能用结束时间覆盖未核对的消息。
		saveErr := c.deps.Store.RecordMessageReconciled(ctx, cookieID, now.Unix(), 0)
		if saveErr != nil {
			stats.errorKind = "message_checkpoint_failed"
			return domainOutcome{executed: true, status: db.RecoveryStatusPartial, reason: stats.errorKind}
		}
	}
	// 存在过期消息时本轮范围已扫描完毕但未全部自动回复，必须以 partial 收口，不得误报全成功。
	if len(staleByChat) > 0 {
		stats.errorKind = "stale_messages_need_review"
		return domainOutcome{executed: true, status: db.RecoveryStatusPartial, reason: "stale_messages_need_review"}
	}
	// 发现窗口被截断时同样已扫描完窗口内范围并推进了进度，但更早的消息未覆盖，必须以 partial 收口。
	if capped {
		stats.errorKind = "discovery_window_capped"
		return domainOutcome{executed: true, status: db.RecoveryStatusPartial, reason: "discovery_window_capped"}
	}
	return domainOutcome{executed: true, status: db.RecoveryStatusOK, reason: "completed"}
}

// collectLocalSnapshots 采集本地卖家侧候选会话的最新消息指纹及未回复买家批次，不触发任何回复动作。
// discoveryStartMs 决定哪些会话会被列出；replyStartMs 用于把连续买家消息拆分为可回复与过期两组。
func (c *RecoveryCoordinator) collectLocalSnapshots(ctx context.Context, cookieID string, inst RecoveryAccountInstance, runGen uint64, discoveryStartMs, replyStartMs int64, stats *recoveryRunStats) (map[string]localSessionSnapshot, bool) {
	// snapshots 保存会话 ID 到本地快照的映射。
	snapshots := make(map[string]localSessionSnapshot)
	if c.deps.Store == nil {
		return snapshots, false
	}
	// sessions 是窗口内卖家侧自动回复候选会话。
	sessions, listErr := c.deps.Store.ListRecentSellerAutoSessions(ctx, cookieID, discoveryStartMs, recoveryMaxLocalSessions)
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
			// batch 是按回复时效拆分后的本地连续买家消息。
			batch := c.splitUnrepliedBuyerBatch(ctx, cookieID, recent, discoveryStartMs, replyStartMs, stats)
			snap.pendingBatch = batch.replyable
			snap.stale = batch.stale
		}
		snapshots[session.ChatID] = snap
	}
	return snapshots, false
}

// shouldFetchConversationHistory 判断平台会话摘要是否满足拉取历史消息的条件（不含 localSeen 屏蔽）；discoveryStartMs 是发现窗口起点。
func (c *RecoveryCoordinator) shouldFetchConversationHistory(ctx context.Context, cookieID, myID string, summary domainchat.ConversationSummary, discoveryStartMs int64, stats *recoveryRunStats) bool {
	if summary.LastMessageAt < discoveryStartMs {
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

// fetchAndCollectHistory 串行拉取单会话历史、可选幂等落库，并返回按回复时效拆分后的待提交买家消息与过期消息。
func (c *RecoveryCoordinator) fetchAndCollectHistory(ctx context.Context, cookieID, myID string, inst RecoveryAccountInstance, summary domainchat.ConversationSummary, discoveryStartMs, replyStartMs int64, stats *recoveryRunStats) (domainOutcome, pendingDispatchItem, bool) {
	stats.historyFetched++
	// body、_, fetchErr 拉取单页历史消息（固定 20 条）。
	body, _, fetchErr := inst.FetchChatHistory(ctx, summary.ChatID, 0, recoveryHistoryPageLimit)
	if fetchErr != nil {
		// status 保存平台错误归类。
		status := c.classifyRecoveryError(fetchErr, "history_fetch_failed", stats)
		return domainOutcome{executed: true, status: status, reason: stats.errorKind}, pendingDispatchItem{}, false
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
	// batch 保存最终筛选出的待补投买家消息与过期消息。
	batch := c.splitUnrepliedBuyerBatch(ctx, cookieID, reversed, discoveryStartMs, replyStartMs, stats)
	return domainOutcome{executed: true, status: db.RecoveryStatusOK}, pendingDispatchItem{messages: batch.replyable, stale: batch.stale}, recordFailed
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
	// saveErr 只反映首屏检查点是否持久化，不阻止调度器核对已成功入库的订单。
	var saveErr error
	if c.deps.Store != nil && ctx.Err() == nil && !c.isGenerationReplaced(cookieID, inst, runGen) {
		saveErr = c.deps.Store.RecordOrderReconciled(ctx, cookieID, c.now().Unix(), "page1")
	}
	if ctx.Err() == nil && !c.isGenerationReplaced(cookieID, inst, runGen) {
		if c.deps.WakeAutomationForAccount != nil {
			c.deps.WakeAutomationForAccount(cookieID, c.deps.Config.OrderWindow)
		} else if c.deps.WakeAutomation != nil {
			c.deps.WakeAutomation()
		}
	}
	if saveErr != nil {
		stats.errorKind = "order_checkpoint_failed"
		return domainOutcome{executed: true, status: db.RecoveryStatusPartial, reason: stats.errorKind}
	}
	// reason 明确标识仅同步了第 1 页，不得让摘要日志误以为完成了全量订单同步。
	return domainOutcome{executed: true, status: db.RecoveryStatusOK, reason: "order_page1_synced"}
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
