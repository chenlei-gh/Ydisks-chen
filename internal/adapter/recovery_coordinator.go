package adapter

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"xianyu-go/internal/account"
	domainchat "xianyu-go/internal/chat"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
	"xianyu-go/internal/xianyu/mtop"
)

// recoveryAccountSlot 保存单个账号的运行中标记、合并待跑标志与最近开始时间。
type recoveryAccountSlot struct {
	// running 表示该账号当前是否已有恢复 goroutine 正在执行。
	running bool
	// pending 表示执行期间是否又收到新的恢复触发请求，完成后会按冷却检查决定是否补跑。
	pending bool
	// lastStartedAt 是最近一次真正启动恢复流程的时间（仅在持有 mu 时读写）。
	lastStartedAt time.Time
	// lastReason 保存合并后的最近触发原因标签。
	lastReason string
}

// recoveryRunStats 汇总单轮账号恢复的脱敏统计计数，绝不含消息正文或凭证。
type recoveryRunStats struct {
	// checkedSessions 是本轮检查的本地与平台会话总数。
	checkedSessions int
	// historyFetched 是本轮实际调用 FetchChatHistory 的会话数。
	historyFetched int
	// backfilledMessages 是本轮成功触发或投递回复的买家消息条数。
	backfilledMessages int
	// skippedReasons 按分类统计跳过原因。
	skippedReasons map[string]int
	// orderSynced 标记单页订单增量同步是否完成。
	orderSynced bool
	// errorKind 记录非空错误分类（例如 risk_paused / auth_expired / message_error / order_error）。
	errorKind string
}

// addSkip 累加指定跳过原因的计数。
func (s *recoveryRunStats) addSkip(reason string) {
	if s.skippedReasons == nil {
		s.skippedReasons = make(map[string]int)
	}
	s.skippedReasons[reason]++
}

// RecoveryCoordinator 统一协调账号在 WS 就绪/重连/休眠唤醒后的消息与单页订单补偿。
type RecoveryCoordinator struct {
	// deps 保存构造期固定的只读依赖集合。
	deps RecoveryCoordinatorDependencies
	// logger 是脱敏结构化日志器。
	logger *slog.Logger
	// now 返回当前时间，便于测试替换。
	now func() time.Time

	// mu 保护 lifecycleCtx、lifecycleCancel、started、closed 与 slots；持锁期间严禁做 I/O 或等待。
	mu sync.Mutex
	// lifecycleCtx 是由 Start 绑定的进程级生命周期上下文。
	lifecycleCtx context.Context
	// lifecycleCancel 用于 CloseContext 主动取消全部正在执行的恢复 goroutine。
	lifecycleCancel context.CancelFunc
	// started 标记协调器是否已完成启动。
	started bool
	// closed 标记协调器是否已进入关闭状态（关闭后拒绝新调度）。
	closed bool
	// slots 按账号 ID 隔离防重入与冷却状态。
	slots map[string]*recoveryAccountSlot
	// wg 等待全部后台恢复 goroutine 干净退出。
	wg sync.WaitGroup
}

// NewRecoveryCoordinator 构造账号级恢复协调器；必需字段缺失时仍返回可用实例但安全空转。
func NewRecoveryCoordinator(deps RecoveryCoordinatorDependencies) *RecoveryCoordinator {
	// logger 确保日志器非空。
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	// nowFunc 确保时钟函数非空。
	nowFunc := deps.Now
	if nowFunc == nil {
		nowFunc = time.Now
	}
	return &RecoveryCoordinator{
		deps:   deps,
		logger: logger,
		now:    nowFunc,
		slots:  make(map[string]*recoveryAccountSlot),
	}
}

// NewAccountManagerRecoveryLookup 基于 *account.Manager 构造在线实例查找函数。
func NewAccountManagerRecoveryLookup(manager *account.Manager) RecoveryAccountLookup {
	if manager == nil {
		return nil
	}
	return func(cookieID string) (RecoveryAccountInstance, bool) {
		// inst、ok 是管理器返回的运行时实例及其存在性。
		inst, ok := manager.GetInstance(cookieID)
		if !ok || inst == nil {
			return nil, false
		}
		// recoveryInst、supported 确认实例实现了恢复所需的就绪检查、会话拉取和补偿入口。
		recoveryInst, supported := inst.(RecoveryAccountInstance)
		if !supported {
			return nil, false
		}
		return recoveryInst, true
	}
}

// Start 绑定进程生命周期上下文，使所有后续异步恢复任务可被统一取消和等待。
func (c *RecoveryCoordinator) Start(ctx context.Context) error {
	if c == nil || ctx == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.started {
		return nil
	}
	// childCtx、childCancel 派生可由 CloseContext 独立取消的子上下文。
	childCtx, childCancel := context.WithCancel(ctx)
	c.lifecycleCtx = childCtx
	c.lifecycleCancel = childCancel
	c.started = true
	return nil
}

// CloseContext 幂等取消所有在途恢复任务，并在 ctx 时限内等待其退出。
func (c *RecoveryCoordinator) CloseContext(ctx context.Context) error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	c.closed = true
	// cancel 取出取消函数并在锁外执行。
	cancel := c.lifecycleCancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	// done 在全部恢复 goroutine 结束后关闭。
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.wg.Wait()
	}()
	if ctx == nil {
		<-done
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Schedule 在账号 WS 注册就绪后异步安排一次恢复扫描；自带防重入、风暴合并与冷却保护。
func (c *RecoveryCoordinator) Schedule(cookieID, reason string) bool {
	if c == nil || !c.deps.Config.Enabled {
		return false
	}
	// normalizedID 去除账号标识首尾空白。
	normalizedID := strings.TrimSpace(cookieID)
	if normalizedID == "" {
		return false
	}
	// cleanReason 统一空原因标签。
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		cleanReason = "transport_ready"
	}

	c.mu.Lock()
	if c.closed || !c.started || c.lifecycleCtx == nil || c.lifecycleCtx.Err() != nil {
		c.mu.Unlock()
		return false
	}
	// slot 保存账号级并发与冷却状态。
	slot, exists := c.slots[normalizedID]
	if !exists {
		slot = &recoveryAccountSlot{}
		c.slots[normalizedID] = slot
	}
	if slot.running {
		slot.pending = true
		slot.lastReason = cleanReason
		c.mu.Unlock()
		return false
	}
	// currentTime 记录当前判断时刻。
	currentTime := c.now()
	if c.deps.Config.Cooldown > 0 && !slot.lastStartedAt.IsZero() && currentTime.Sub(slot.lastStartedAt) < c.deps.Config.Cooldown {
		c.mu.Unlock()
		c.logger.Debug("账号恢复扫描处于冷却期，跳过本次触发", "account", normalizedID, "reason", cleanReason)
		return false
	}
	slot.running = true
	slot.pending = false
	slot.lastStartedAt = currentTime
	slot.lastReason = cleanReason
	// runCtx 是受进程生命周期控制的上下文。
	runCtx := c.lifecycleCtx
	c.wg.Add(1)
	c.mu.Unlock()

	go c.runLoop(runCtx, normalizedID, cleanReason)
	return true
}

// IsEnabled 返回恢复协调器当前是否已启用且未关闭。
func (c *RecoveryCoordinator) IsEnabled() bool {
	if c == nil || !c.deps.Config.Enabled {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.closed && c.started && c.lifecycleCtx != nil && c.lifecycleCtx.Err() == nil
}

// ScheduleManual 按防重入和冷却规则触发单账号手动恢复扫描，返回状态分类与冷却剩余秒数。
func (c *RecoveryCoordinator) ScheduleManual(cookieID string) (string, int64) {
	if c == nil || !c.deps.Config.Enabled {
		return "disabled", 0
	}
	// normalizedID 去除账号标识首尾空白。
	normalizedID := strings.TrimSpace(cookieID)
	if normalizedID == "" {
		return "disabled", 0
	}
	c.mu.Lock()
	if c.closed || !c.started || c.lifecycleCtx == nil || c.lifecycleCtx.Err() != nil {
		c.mu.Unlock()
		return "disabled", 0
	}
	// slot 保存账号级并发与冷却状态。
	slot, exists := c.slots[normalizedID]
	if !exists {
		slot = &recoveryAccountSlot{}
		c.slots[normalizedID] = slot
	}
	if slot.running {
		slot.pending = true
		slot.lastReason = "manual"
		c.mu.Unlock()
		return "running", 0
	}
	// currentTime 记录当前判断时刻。
	currentTime := c.now()
	if c.deps.Config.Cooldown > 0 && !slot.lastStartedAt.IsZero() {
		// elapsed 是距上次启动已经过的时间。
		elapsed := currentTime.Sub(slot.lastStartedAt)
		if elapsed < c.deps.Config.Cooldown {
			// remaining 是剩余冷却时长（向上取整为秒）。
			remaining := c.deps.Config.Cooldown - elapsed
			// retryAfterSeconds 是返回给接口的剩余秒数。
			retryAfterSeconds := int64((remaining + time.Second - 1) / time.Second)
			if retryAfterSeconds < 1 {
				retryAfterSeconds = 1
			}
			c.mu.Unlock()
			c.logger.Debug("手动恢复扫描处于冷却期，跳过本次触发", "account", normalizedID, "retry_after_seconds", retryAfterSeconds)
			return "cooldown", retryAfterSeconds
		}
	}
	slot.running = true
	slot.pending = false
	slot.lastStartedAt = currentTime
	slot.lastReason = "manual"
	// runCtx 是受进程生命周期控制的上下文。
	runCtx := c.lifecycleCtx
	c.wg.Add(1)
	c.mu.Unlock()

	go c.runLoop(runCtx, normalizedID, "manual")
	return "scheduled", 0
}

// runLoop 在单个账号上执行恢复任务，并在完成后按 pending 标记和冷却窗口决定是否合并补跑一次。
func (c *RecoveryCoordinator) runLoop(ctx context.Context, cookieID, initialReason string) {
	defer c.wg.Done()
	// reason 跟踪当前执行轮次的触发原因。
	reason := initialReason
	for {
		c.runAccountOnce(ctx, cookieID, reason)

		c.mu.Lock()
		// slot 取出当前账号状态。
		slot := c.slots[cookieID]
		if c.closed || ctx.Err() != nil || slot == nil || !slot.pending {
			if slot != nil {
				slot.running = false
				slot.pending = false
			}
			c.mu.Unlock()
			return
		}
		// currentTime 检查是否已满足冷却间隔。
		currentTime := c.now()
		if c.deps.Config.Cooldown > 0 && !slot.lastStartedAt.IsZero() && currentTime.Sub(slot.lastStartedAt) < c.deps.Config.Cooldown {
			slot.pending = false
			slot.running = false
			c.mu.Unlock()
			return
		}
		slot.pending = false
		slot.lastStartedAt = currentTime
		reason = slot.lastReason
		c.mu.Unlock()
	}
}

// runAccountOnce 执行单轮完整的“静默等待 -> 本地补扫 -> 平台单页会话补拉 -> 单页订单增量同步 -> 调度唤醒”。
func (c *RecoveryCoordinator) runAccountOnce(ctx context.Context, cookieID, reason string) {
	// startTime 用于统计总耗时。
	startTime := c.now()
	// stats 保存本轮脱敏统计。
	stats := &recoveryRunStats{skippedReasons: make(map[string]int)}
	// defer 统一输出脱敏摘要日志，绝不记录 Cookie/Token/消息正文。
	defer func() {
		// elapsedMs 是本轮总耗时（毫秒）。
		elapsedMs := c.now().Sub(startTime).Milliseconds()
		c.logger.Info("账号断线恢复补偿完成",
			"account", cookieID,
			"reason", reason,
			"duration_ms", elapsedMs,
			"checked_sessions", stats.checkedSessions,
			"history_fetched", stats.historyFetched,
			"backfilled_messages", stats.backfilledMessages,
			"order_synced", stats.orderSynced,
			"error_kind", stats.errorKind,
			"skipped", stats.skippedReasons,
		)
	}()

	if !c.waitSettle(ctx) {
		stats.addSkip("cancelled_during_settle")
		return
	}
	if c.deps.Store != nil {
		_ = c.deps.Store.RecordWSHealthy(ctx, cookieID, c.now().Unix())
	}
	// inst 保存查找到的在线账号实例。
	var inst RecoveryAccountInstance
	// ok 标记该账号是否在线且实现了恢复接口。
	var ok bool
	if c.deps.Lookup != nil {
		inst, ok = c.deps.Lookup(cookieID)
	}
	if !ok || inst == nil || !inst.AutomationReady() {
		stats.addSkip("account_not_ready")
		return
	}

	// outcomeStatus、outcomeReason 记录最终写入恢复进度表的分类结论。
	outcomeStatus, outcomeReason := db.RecoveryStatusOK, "completed"
	if c.deps.Config.MessageEnabled {
		// msgStatus、msgErr 执行本地与平台单页消息补偿。
		msgStatus, msgErr := c.reconcileMessages(ctx, cookieID, inst, stats)
		if msgErr != nil && ctx.Err() == nil {
			outcomeStatus = msgStatus
			outcomeReason = stats.errorKind
			c.notifyFailure(cookieID, "恢复消息补偿异常", stats.errorKind)
		}
	}
	if c.deps.Config.OrderEnabled && ctx.Err() == nil && outcomeStatus != db.RecoveryStatusRiskPaused && outcomeStatus != db.RecoveryStatusAuthExpired {
		// orderStatus、orderErr 执行单页订单增量同步并唤醒自动化调度器。
		orderStatus, orderErr := c.reconcileOrders(ctx, cookieID, stats)
		if orderErr != nil && ctx.Err() == nil {
			if outcomeStatus == db.RecoveryStatusOK {
				outcomeStatus = orderStatus
				outcomeReason = stats.errorKind
			}
			c.notifyFailure(cookieID, "恢复订单补偿异常", stats.errorKind)
		}
	}
	if c.deps.Store != nil && ctx.Err() == nil {
		_ = c.deps.Store.RecordRecoveryOutcome(ctx, cookieID, outcomeStatus, outcomeReason, c.now().Unix())
	}
}

// waitSettle 等待 WS 刚上线后的实时推流静默期；期间被取消则返回 false。
func (c *RecoveryCoordinator) waitSettle(ctx context.Context) bool {
	if c.deps.Config.SettleWait <= 0 {
		return ctx.Err() == nil
	}
	// timer 用于可取消的等待。
	timer := time.NewTimer(c.deps.Config.SettleWait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// reconcileMessages 先扫描本地已入库未回复会话，再单页拉取平台最近活跃会话并按需串行补拉历史消息。
func (c *RecoveryCoordinator) reconcileMessages(ctx context.Context, cookieID string, inst RecoveryAccountInstance, stats *recoveryRunStats) (string, error) {
	// windowStartMs 是消息补偿时间窗起点（Unix 毫秒）。
	windowStartMs := c.now().Add(-c.deps.Config.MessageWindow).UnixMilli()
	// localSeen 记录阶段一已处理过的会话 ID，避免阶段二重复拉历史。
	localSeen := c.reconcileLocalMessages(ctx, cookieID, inst, windowStartMs, stats)
	if ctx.Err() != nil {
		return db.RecoveryStatusPartial, ctx.Err()
	}
	if !inst.AutomationReady() {
		stats.addSkip("conn_lost_before_platform_scan")
		return db.RecoveryStatusPartial, nil
	}

	// body、myID、fetchErr 单页拉取最近活跃会话列表（固定 20 条，绝不翻页）。
	body, myID, fetchErr := inst.FetchChatConversations(ctx, 0, recoveryConversationPageLimit)
	if fetchErr != nil {
		return c.classifyRecoveryError(fetchErr, "conversation_list_failed", stats), fetchErr
	}
	// summaries 是非敏感的可见会话摘要列表。
	summaries := domainchat.ParseConversationSummaries(myID, body)
	// normalizedMyID 统一当前账号 ID 格式以排除己方最后发言会话。
	normalizedMyID := normalizeRecoveryID(myID)
	// summary 是当前检查的平台会话摘要。
	for _, summary := range summaries {
		if ctx.Err() != nil {
			return db.RecoveryStatusPartial, ctx.Err()
		}
		if stats.historyFetched >= recoveryMaxHistorySessions {
			stats.addSkip("history_limit_reached")
			break
		}
		stats.checkedSessions++
		if !c.shouldFetchConversationHistory(ctx, cookieID, normalizedMyID, summary, localSeen, windowStartMs, stats) {
			continue
		}
		if !inst.AutomationReady() {
			stats.addSkip("conn_lost_during_history")
			return db.RecoveryStatusPartial, nil
		}
		// status、histErr 拉取单会话历史并尝试投递连续未回复买家消息。
		status, histErr := c.fetchAndBackfillHistory(ctx, cookieID, myID, inst, summary, windowStartMs, stats)
		if histErr != nil {
			return status, histErr
		}
	}
	if c.deps.Store != nil && ctx.Err() == nil {
		_ = c.deps.Store.RecordMessageReconciled(ctx, cookieID, c.now().Unix(), 0)
	}
	return db.RecoveryStatusOK, nil
}

// reconcileLocalMessages 扫描本地已入库但尚未触发回复（或崩溃遗漏）的买家消息并投递。
func (c *RecoveryCoordinator) reconcileLocalMessages(ctx context.Context, cookieID string, inst RecoveryAccountInstance, windowStartMs int64, stats *recoveryRunStats) map[string]struct{} {
	// handled 记录本阶段已检查且无需重复拉取平台的会话集合。
	handled := make(map[string]struct{})
	if c.deps.Store == nil {
		return handled
	}
	// sessions 是窗口内卖家侧自动回复候选会话。
	sessions, listErr := c.deps.Store.ListRecentSellerAutoSessions(ctx, cookieID, windowStartMs, recoveryMaxLocalSessions)
	if listErr != nil {
		stats.addSkip("local_session_list_error")
		return handled
	}
	// session 是当前扫描到的本地候选会话。
	for _, session := range sessions {
		if ctx.Err() != nil || !inst.AutomationReady() {
			break
		}
		stats.checkedSessions++
		handled[session.ChatID] = struct{}{}
		// recent 是会话最近非系统消息（倒序）。
		recent, msgErr := c.deps.Store.ListRecentSessionMessages(ctx, cookieID, session.ChatID, recoveryHistoryPageLimit)
		if msgErr != nil || len(recent) == 0 {
			continue
		}
		// batch 是按时间升序排列的连续未回复买家消息。
		batch := c.selectUnrepliedBuyerBatch(ctx, cookieID, recent, windowStartMs, stats)
		if len(batch) == 0 {
			continue
		}
		// msg 是待补投的买家消息。
		for _, msg := range batch {
			// replied、err 经统一角色校验、账本与 AI 回复链路执行。
			replied, err := inst.HandleBackfillMessage(ctx, engine.ChatMessage{
				AccountID:    cookieID,
				ChatID:       session.ChatID,
				SenderUserID: msg.SenderID,
				SenderName:   msg.SenderName,
				Text:         msg.Content,
				MessageID:    msg.MessageKey,
				ItemID:       session.ItemID,
				ObservedAt:   msg.SentAt,
			})
			if err != nil {
				stats.addSkip("local_backfill_error")
				break
			}
			if replied {
				stats.backfilledMessages++
			}
		}
	}
	return handled
}

// shouldFetchConversationHistory 判断平台会话摘要是否值得发起 FetchChatHistory 请求。
func (c *RecoveryCoordinator) shouldFetchConversationHistory(ctx context.Context, cookieID, myID string, summary domainchat.ConversationSummary, localSeen map[string]struct{}, windowStartMs int64, stats *recoveryRunStats) bool {
	// already 表示该会话已在本地候选扫描阶段检查过。
	if _, already := localSeen[summary.ChatID]; already {
		stats.addSkip("already_checked_local")
		return false
	}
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
			// 仅在数据库查询异常时 fail-closed 跳过（会话不存在会返回 unknown 且 err 为 nil），避免在接管状态未知时浪费平台请求。
			c.logger.Warn("恢复扫描查询会话角色失败，跳过本轮平台拉取", "account", cookieID, "chat_id", summary.ChatID, "err", roleErr)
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

// fetchAndBackfillHistory 串行拉取单会话历史、可选落库并投递连续未回复买家消息。
func (c *RecoveryCoordinator) fetchAndBackfillHistory(ctx context.Context, cookieID, myID string, inst RecoveryAccountInstance, summary domainchat.ConversationSummary, windowStartMs int64, stats *recoveryRunStats) (string, error) {
	stats.historyFetched++
	// body、_, fetchErr 拉取单页历史消息（固定 20 条）。
	body, _, fetchErr := inst.FetchChatHistory(ctx, summary.ChatID, 0, recoveryHistoryPageLimit)
	if fetchErr != nil {
		return c.classifyRecoveryError(fetchErr, "history_fetch_failed", stats), fetchErr
	}
	if c.deps.History != nil {
		// session 提供最小会话归属字段，避免历史落库污染既有角色标记。
		session := db.ChatSession{
			CookieID: cookieID,
			ChatID:   summary.ChatID,
			BuyerID:  summary.PeerID,
			ItemID:   summary.ItemID,
		}
		// recordErr 保存历史落库失败时的错误；仅告警并记录跳过统计，继续交给统一回复链路处理。
		if _, recordErr := c.deps.History.RecordHistoryPage(ctx, cookieID, summary.ChatID, myID, session, body); recordErr != nil {
			c.logger.Warn("恢复扫描写入历史消息失败，继续执行回复补偿", "account", cookieID, "chat_id", summary.ChatID, "err", recordErr)
			stats.addSkip("history_record_error")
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
	// msg 是待补投的买家消息。
	for _, msg := range batch {
		// replied、err 经统一回复链路投递。
		replied, err := inst.HandleBackfillMessage(ctx, engine.ChatMessage{
			AccountID:    cookieID,
			ChatID:       summary.ChatID,
			SenderUserID: msg.SenderID,
			SenderName:   msg.SenderName,
			Text:         msg.Content,
			MessageID:    msg.MessageKey,
			ItemID:       summary.ItemID,
			ObservedAt:   msg.SentAt,
		})
		if err != nil {
			stats.addSkip("history_backfill_error")
			break
		}
		if replied {
			stats.backfilledMessages++
		}
	}
	return db.RecoveryStatusOK, nil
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
		// statusErr 保存批量查询账本状态失败时的错误；仅告警，继续交给下游 HandleBackfillMessage 账本幂等兜底。
		var statusErr error
		statuses, statusErr = c.deps.Store.GetMessageStatuses(ctx, cookieID, keys)
		if statusErr != nil {
			c.logger.Warn("恢复扫描查询回复账本状态失败，交由下游账本兜底", "account", cookieID, "err", statusErr)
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

// reconcileOrders 执行单页订单增量同步，并在完成后非阻塞唤醒既有调度器。
func (c *RecoveryCoordinator) reconcileOrders(ctx context.Context, cookieID string, stats *recoveryRunStats) (string, error) {
	if c.deps.SyncOrdersFirstPage == nil {
		stats.addSkip("order_sync_unconfigured")
		return db.RecoveryStatusOK, nil
	}
	// syncErr 执行仅第 1 页的订单增量 upsert。
	if syncErr := c.deps.SyncOrdersFirstPage(ctx, cookieID); syncErr != nil {
		return c.classifyRecoveryError(syncErr, "order_first_page_failed", stats), syncErr
	}
	stats.orderSynced = true
	if c.deps.Store != nil && ctx.Err() == nil {
		_ = c.deps.Store.RecordOrderReconciled(ctx, cookieID, c.now().Unix(), "page1")
	}
	if c.deps.WakeAutomation != nil {
		c.deps.WakeAutomation()
	}
	return db.RecoveryStatusOK, nil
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
