package adapter

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"xianyu-go/internal/account"
	"xianyu-go/internal/db"
)

// recoveryDomainState 维护单个补偿域（消息或订单）的待跑标记、重试预算、冷却时间与中断代次。
type recoveryDomainState struct {
	// dirty 表示该域存在待完成的补偿请求（冷却合并、断线中断或可重试临时失败）。
	dirty bool
	// retriesUsed 是当前连续临时只读故障已消耗的自动退避重试次数；重连不重置，仅在成功完成或人工重放后清零。
	retriesUsed int
	// nextAllowedAt 是该域允许下一次自动执行的最早时间；重复触发不得顺延既有到期时间。
	nextAllowedAt time.Time
	// interruptedAtGen 记录因断线或连接代次变化中断时的代次，新代次就绪后可跳过常规长冷却承接未完成任务。
	interruptedAtGen uint64
	// pausedReason 记录风控或登录失效暂停分类，非空时严禁自动定时重试。
	pausedReason string
}

// recoveryAccountSlot 保存单个账号的运行状态、双域独立状态与单一可取消延迟定时器。
type recoveryAccountSlot struct {
	// running 表示该账号当前是否已有恢复 goroutine 正在执行。
	running bool
	// lastCooldownAt 是最近一次正常收口或终止态的时间锚点，用于手动触发冷却提示。
	lastCooldownAt time.Time
	// lastReason 保存合并后的最近触发原因标签。
	lastReason string
	// messages 记录消息补偿域的独立调度状态。
	messages recoveryDomainState
	// orders 记录订单补偿域的独立调度状态。
	orders recoveryDomainState
	// timerScheduled 表示该账号当前是否已登记延迟补扫定时器。
	timerScheduled bool
	// timerDueAt 是当前已登记延迟定时器的预计触发时刻。
	timerDueAt time.Time
	// timerCancel 用于取消尚未触发的延迟补扫定时器。
	timerCancel context.CancelFunc
	// maxRunGen 记录本账号已观测到的最新连接代次，用于丢弃过期连接的回写结果。
	maxRunGen uint64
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
	// lifecycleCancel 用于 CloseContext 主动取消全部正在执行或延迟等待的恢复 goroutine。
	lifecycleCancel context.CancelFunc
	// started 标记协调器是否已完成启动。
	started bool
	// closed 标记协调器是否已进入关闭状态（关闭后拒绝新调度）。
	closed bool
	// slots 按账号 ID 隔离防重入、双域状态与冷却定时器。
	slots map[string]*recoveryAccountSlot
	// wg 等待全部后台恢复与定时器 goroutine 干净退出。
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

// Start 绑定进程生命周期上下文，使所有后续异步恢复任务及延迟定时器可被统一取消和等待。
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

// CloseContext 幂等取消所有在途恢复任务与延迟定时器，并在 ctx 时限内等待其退出。
func (c *RecoveryCoordinator) CloseContext(ctx context.Context) error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	c.closed = true
	// cancel 取出主取消函数并在锁外执行。
	cancel := c.lifecycleCancel
	// timerCancels 收集全部账号尚未触发的延迟定时器取消函数。
	timerCancels := make([]context.CancelFunc, 0, len(c.slots))
	// slot 是当前账号的恢复槽位。
	for _, slot := range c.slots {
		if slot.timerCancel != nil {
			timerCancels = append(timerCancels, slot.timerCancel)
			slot.timerCancel = nil
			slot.timerScheduled = false
			slot.timerDueAt = time.Time{}
		}
	}
	c.mu.Unlock()
	// timerCancel 逐一取消延迟定时器。
	for _, timerCancel := range timerCancels {
		timerCancel()
	}
	if cancel != nil {
		cancel()
	}
	// done 在全部恢复与定时器 goroutine 结束后关闭。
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

// Schedule 在账号 WS 注册就绪后异步安排一次恢复扫描；自带防重入、连接代次承接与冷却合并延迟补扫。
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
	// currentGen 在锁外读取当前在线实例的连接代次，避免锁序耦合。
	var currentGen uint64
	if c.deps.Lookup != nil {
		// inst 与 ok 接收锁外查到的在线账号实例及存在标记，避免在持锁期间读取实例状态。
		if inst, ok := c.deps.Lookup(normalizedID); ok && inst != nil {
			currentGen = connectionGenerationOf(inst)
		}
	}

	c.mu.Lock()
	if c.closed || !c.started || c.lifecycleCtx == nil || c.lifecycleCtx.Err() != nil {
		c.mu.Unlock()
		return false
	}
	// slot 获取或初始化该账号的恢复状态槽位。
	slot := c.getOrCreateSlotLocked(normalizedID)
	if currentGen > slot.maxRunGen {
		slot.maxRunGen = currentGen
	}
	// currentTime 记录本次调度判断时刻。
	currentTime := c.now()
	slot.lastReason = cleanReason
	if c.deps.Config.MessageEnabled {
		c.markDomainRequestedLocked(&slot.messages, currentTime, currentGen)
	}
	if c.deps.Config.OrderEnabled {
		c.markDomainRequestedLocked(&slot.orders, currentTime, currentGen)
	}
	if slot.running {
		c.mu.Unlock()
		return false
	}
	// runMsgs、runOrders 表示现在是否立刻可执行消息/订单域。
	// earliestDue 表示尚未到期但需合并补扫的最早时刻。
	runMsgs, runOrders, earliestDue := c.planNextRunLocked(slot, currentTime, currentGen)
	if runMsgs || runOrders {
		c.cancelTimerLocked(slot)
		slot.running = true
		// runCtx 是受进程生命周期控制的上下文。
		runCtx := c.lifecycleCtx
		c.wg.Add(1)
		c.mu.Unlock()
		go c.runLoop(runCtx, normalizedID, cleanReason, runMsgs, runOrders)
		return true
	}
	if !earliestDue.IsZero() {
		c.scheduleTimerLocked(c.lifecycleCtx, normalizedID, slot, earliestDue)
		c.mu.Unlock()
		c.logger.Debug("账号恢复扫描处于冷却或退避期，已合并至延迟补扫", "account", normalizedID, "reason", cleanReason)
		return false
	}
	c.mu.Unlock()
	return false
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

// ScheduleManual 按防重入和冷却规则触发单账号手动恢复扫描；撞冷却期时排队到冷却结束后补扫，并返回状态分类与冷却剩余秒数。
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
	slot := c.getOrCreateSlotLocked(normalizedID)
	if slot.running {
		if c.deps.Config.MessageEnabled {
			slot.messages.dirty = true
			slot.messages.pausedReason = ""
			slot.messages.retriesUsed = 0
		}
		if c.deps.Config.OrderEnabled {
			slot.orders.dirty = true
			slot.orders.pausedReason = ""
			slot.orders.retriesUsed = 0
		}
		slot.lastReason = "manual"
		c.mu.Unlock()
		return "running", 0
	}
	// currentTime 记录当前判断时刻。
	currentTime := c.now()
	if c.deps.Config.Cooldown > 0 && !slot.lastCooldownAt.IsZero() {
		// elapsed 是距上次收口已经过的时间。
		elapsed := currentTime.Sub(slot.lastCooldownAt)
		if elapsed < c.deps.Config.Cooldown {
			// remaining 是剩余冷却时长。
			remaining := c.deps.Config.Cooldown - elapsed
			// retryAfterSeconds 是向上取整后的剩余冷却秒数。
			retryAfterSeconds := int64((remaining + time.Second - 1) / time.Second)
			if retryAfterSeconds < 1 {
				retryAfterSeconds = 1
			}
			c.queueManualDuringCooldownLocked(normalizedID, slot, currentTime)
			c.mu.Unlock()
			c.logger.Debug("手动恢复扫描处于冷却期，已排队延迟补扫", "account", normalizedID, "retry_after_seconds", retryAfterSeconds)
			return "cooldown", retryAfterSeconds
		}
	}
	c.cancelTimerLocked(slot)
	// runMsgs 标记本轮手动触发是否包含消息补偿域。
	runMsgs := c.deps.Config.MessageEnabled
	// runOrders 标记本轮手动触发是否包含订单增量补偿域。
	runOrders := c.deps.Config.OrderEnabled
	if runMsgs {
		slot.messages.dirty = true
		slot.messages.pausedReason = ""
		slot.messages.retriesUsed = 0
		slot.messages.nextAllowedAt = time.Time{}
	}
	if runOrders {
		slot.orders.dirty = true
		slot.orders.pausedReason = ""
		slot.orders.retriesUsed = 0
		slot.orders.nextAllowedAt = time.Time{}
	}
	slot.running = true
	slot.lastReason = "manual"
	slot.lastCooldownAt = currentTime
	// runCtx 是受进程生命周期控制的上下文。
	runCtx := c.lifecycleCtx
	c.wg.Add(1)
	c.mu.Unlock()

	go c.runLoop(runCtx, normalizedID, "manual", runMsgs, runOrders)
	return "scheduled", 0
}

// getOrCreateSlotLocked 在持锁前提下获取或新建账号槽位。
func (c *RecoveryCoordinator) getOrCreateSlotLocked(cookieID string) *recoveryAccountSlot {
	// slot 保存账号级恢复状态。
	slot, exists := c.slots[cookieID]
	if !exists {
		slot = &recoveryAccountSlot{}
		c.slots[cookieID] = slot
	}
	return slot
}

// markDomainRequestedLocked 在收到外部新触发事件时标记域待跑；冷却未过前不清除 pausedReason，也不重置 retriesUsed。
func (c *RecoveryCoordinator) markDomainRequestedLocked(d *recoveryDomainState, now time.Time, currentGen uint64) {
	if d.pausedReason != "" {
		// 处于风控或登录失效暂停期的域，在冷却期内拒绝自动恢复；冷却结束后才允许由新触发重新尝试一次。
		if !d.nextAllowedAt.IsZero() && now.Before(d.nextAllowedAt) {
			return
		}
		d.pausedReason = ""
	}
	d.dirty = true
	// 若上一轮是因断线中断，且新连接代次已就绪，允许新连接立即承接而不再等待长冷却（但不重置 retriesUsed）。
	if d.interruptedAtGen > 0 && currentGen > d.interruptedAtGen {
		d.nextAllowedAt = time.Time{}
	}
}

// planNextRunLocked 在持锁前提下决定当前立即可执行的域集合，以及未到期但需要延迟补扫的最早时刻。
func (c *RecoveryCoordinator) planNextRunLocked(slot *recoveryAccountSlot, now time.Time, currentGen uint64) (bool, bool, time.Time) {
	// runMsgs、msgDue 分别为消息域是否立刻可跑及其到期时刻。
	runMsgs, msgDue := evalDomainSchedule(&slot.messages, c.deps.Config.MessageEnabled, now, currentGen)
	// runOrders、orderDue 分别为订单域是否立刻可跑及其到期时刻。
	runOrders, orderDue := evalDomainSchedule(&slot.orders, c.deps.Config.OrderEnabled, now, currentGen)
	// earliest 记录两个未到期域中更早的触发时刻。
	var earliest time.Time
	if !runMsgs && !msgDue.IsZero() {
		earliest = msgDue
	}
	if !runOrders && !orderDue.IsZero() && (earliest.IsZero() || orderDue.Before(earliest)) {
		earliest = orderDue
	}
	return runMsgs, runOrders, earliest
}

// evalDomainSchedule 判断单个域当前是否到期可执行；未到期时返回其计划补扫时间。
func evalDomainSchedule(d *recoveryDomainState, enabled bool, now time.Time, currentGen uint64) (bool, time.Time) {
	if !enabled || !d.dirty || d.pausedReason != "" {
		return false, time.Time{}
	}
	if d.interruptedAtGen > 0 && currentGen > d.interruptedAtGen {
		return true, time.Time{}
	}
	if d.nextAllowedAt.IsZero() || !now.Before(d.nextAllowedAt) {
		return true, time.Time{}
	}
	return false, d.nextAllowedAt
}

// cancelTimerLocked 取消账号当前已登记的延迟补扫定时器。
func (c *RecoveryCoordinator) cancelTimerLocked(slot *recoveryAccountSlot) {
	if slot.timerCancel != nil {
		slot.timerCancel()
		slot.timerCancel = nil
	}
	slot.timerScheduled = false
	slot.timerDueAt = time.Time{}
}

// scheduleTimerLocked 为账号维持最多一个延迟补扫定时器，绝不因重复触发而不断推迟既有到期时间。
func (c *RecoveryCoordinator) scheduleTimerLocked(runCtx context.Context, cookieID string, slot *recoveryAccountSlot, dueAt time.Time) {
	if c.closed || runCtx == nil || runCtx.Err() != nil {
		return
	}
	// 已有定时器且触发时间不晚于本次目标时直接复用，确保风暴触发不会把补扫无限顺延。
	if slot.timerScheduled && !dueAt.Before(slot.timerDueAt) {
		return
	}
	if slot.timerCancel != nil {
		slot.timerCancel()
	}
	// wait 计算定时器等待时长。
	wait := dueAt.Sub(c.now())
	if wait < 0 {
		wait = 0
	}
	// timerCtx、timerCancel 绑定到生命周期上下文，保障 CloseContext 时立即退出。
	timerCtx, timerCancel := context.WithCancel(runCtx)
	slot.timerScheduled = true
	slot.timerDueAt = dueAt
	slot.timerCancel = timerCancel
	c.wg.Add(1)
	go c.runDelayedTimer(timerCtx, runCtx, cookieID, wait)
}

// runDelayedTimer 等待单一延迟补扫到期，若账号未在运行且仍有到期域则在同一 goroutine 内执行恢复循环。
func (c *RecoveryCoordinator) runDelayedTimer(timerCtx, runCtx context.Context, cookieID string, wait time.Duration) {
	// timer 提供可取消等待。
	timer := time.NewTimer(wait)
	select {
	case <-timerCtx.Done():
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		c.wg.Done()
		return
	case <-timer.C:
	}

	// currentGen 在锁外读取当前在线连接代次。
	var currentGen uint64
	if c.deps.Lookup != nil {
		// inst 与 ok 接收延迟定时器唤醒时查到的在线账号实例及存在标记。
		if inst, ok := c.deps.Lookup(cookieID); ok && inst != nil {
			currentGen = connectionGenerationOf(inst)
		}
	}

	c.mu.Lock()
	// slot 取出当前账号槽位。
	slot := c.slots[cookieID]
	if slot != nil && timerCtx.Err() == nil {
		slot.timerScheduled = false
		slot.timerCancel = nil
		slot.timerDueAt = time.Time{}
	}
	if c.closed || timerCtx.Err() != nil || runCtx.Err() != nil || slot == nil || slot.running {
		c.mu.Unlock()
		c.wg.Done()
		return
	}
	if currentGen > slot.maxRunGen {
		slot.maxRunGen = currentGen
	}
	// runMsgs、runOrders、earliestDue 重新评估当前已到期的域。
	runMsgs, runOrders, earliestDue := c.planNextRunLocked(slot, c.now(), currentGen)
	if !runMsgs && !runOrders {
		if !earliestDue.IsZero() {
			c.scheduleTimerLocked(runCtx, cookieID, slot, earliestDue)
		}
		c.mu.Unlock()
		c.wg.Done()
		return
	}
	slot.running = true
	// reason 沿用合并后的最近触发原因。
	reason := slot.lastReason
	if reason == "" {
		reason = "delayed_recovery"
	}
	c.mu.Unlock()
	// 复用本 goroutine 已持有的 wg 计数，直接进入 runLoop。
	c.runLoop(runCtx, cookieID, reason, runMsgs, runOrders)
}

// runLoop 串行执行账号恢复任务；单轮结束后如存在已到期的新任务则继续执行，否则挂接单一延迟定时器或释放槽位。
func (c *RecoveryCoordinator) runLoop(ctx context.Context, cookieID, initialReason string, runMsgs, runOrders bool) {
	defer c.wg.Done()
	// reason 跟踪当前执行轮次的触发原因。
	reason := initialReason
	for {
		c.runAccountOnce(ctx, cookieID, reason, runMsgs, runOrders)

		c.mu.Lock()
		// slot 取出当前账号槽位。
		slot := c.slots[cookieID]
		if c.closed || ctx.Err() != nil || slot == nil {
			if slot != nil {
				slot.running = false
			}
			c.mu.Unlock()
			return
		}
		// currentGen 读取协调器已观测到的最新连接代次，避免在收尾阶段重复调用 Lookup 阻塞或引入额外探测。
		currentGen := slot.maxRunGen
		// nextMsgs、nextOrders、earliestDue 决定下一轮是立刻接力执行还是登记延迟补扫。
		nextMsgs, nextOrders, earliestDue := c.planNextRunLocked(slot, c.now(), currentGen)
		if !nextMsgs && !nextOrders {
			slot.running = false
			if !earliestDue.IsZero() {
				c.scheduleTimerLocked(ctx, cookieID, slot, earliestDue)
			}
			c.mu.Unlock()
			return
		}
		runMsgs = nextMsgs
		runOrders = nextOrders
		reason = slot.lastReason
		if reason == "" {
			reason = "pending_recovery"
		}
		c.mu.Unlock()
	}
}

// runAccountOnce 执行单轮恢复（静默等待 -> 就绪与代次校验 -> 消息三步对账 -> 单页订单增量 -> 状态收口）。
func (c *RecoveryCoordinator) runAccountOnce(ctx context.Context, cookieID, reason string, runMsgs, runOrders bool) {
	// startTime 用于统计总耗时。
	startTime := c.now()
	// stats 保存本轮脱敏统计。
	stats := &recoveryRunStats{skippedReasons: make(map[string]int)}
	// runGen 记录本轮启动时的连接代次，用于隔离旧连接回写。
	var runGen uint64
	// msgOutcome、orderOutcome 分别记录消息与订单补偿域的执行结果；必须在 defer 之前声明以便摘要日志引用。
	var msgOutcome, orderOutcome domainOutcome
	// defer 统一输出脱敏摘要日志，绝不记录 Cookie/Token/消息正文/会话 ID。
	defer func() {
		// elapsedMs 是本轮总耗时（毫秒）。
		elapsedMs := c.now().Sub(startTime).Milliseconds()
		// cancelled 表示本轮收口时上下文已被取消，用于区分用户取消与代次接管两类中断。
		cancelled := ctx.Err() != nil
		c.logger.Info("账号断线恢复补偿完成",
			"account", cookieID,
			"reason", reason,
			"generation", runGen,
			"duration_ms", elapsedMs,
			"checked_sessions", stats.checkedSessions,
			"history_fetched", stats.historyFetched,
			"submitted_messages", stats.submittedMessages,
			"stale_messages", stats.staleMessages,
			"stale_sessions", stats.staleSessions,
			"order_synced", stats.orderSynced,
			"message_status", recoveryDomainLogStatus(c.deps.Config.MessageEnabled, runMsgs, msgOutcome, cancelled),
			"message_reason", msgOutcome.reason,
			"order_status", recoveryDomainLogStatus(c.deps.Config.OrderEnabled, runOrders, orderOutcome, cancelled),
			"order_reason", orderOutcome.reason,
			"error_kind", stats.errorKind,
			"skipped", stats.formatSkippedReasons(),
		)
	}()

	if !c.waitSettle(ctx) {
		stats.addSkip("cancelled_during_settle")
		return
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
		msgOutcome = domainOutcome{executed: runMsgs, status: db.RecoveryStatusPartial, reason: "account_not_ready", interrupted: true}
		orderOutcome = domainOutcome{executed: runOrders, status: db.RecoveryStatusPartial, reason: "account_not_ready", interrupted: true}
		c.applyRunOutcome(cookieID, 0, false, msgOutcome, orderOutcome)
		return
	}
	runGen = connectionGenerationOf(inst)
	if c.isStaleGeneration(cookieID, runGen) {
		stats.addSkip("stale_generation")
		return
	}
	// checkpoint 必须在推进 WS 健康时间之前读取，否则缺口回退锚点会被本轮刷新为“现在”而丢失真实断线时长。
	checkpoint := c.loadRecoveryCheckpoint(ctx, cookieID)
	// 仅在 Lookup 与 AutomationReady 校验全部通过后才推进 WS 健康时间。
	if c.deps.Store != nil {
		_ = c.deps.Store.RecordWSHealthy(ctx, cookieID, c.now().Unix())
	}

	if runMsgs && c.deps.Config.MessageEnabled {
		msgOutcome = c.reconcileMessages(ctx, cookieID, inst, runGen, checkpoint, stats)
		if msgOutcome.status != db.RecoveryStatusOK && msgOutcome.status != db.RecoveryStatusPartial && ctx.Err() == nil && !c.isGenerationReplaced(cookieID, inst, runGen) {
			c.notifyFailure(cookieID, "恢复消息补偿异常", msgOutcome.reason)
		}
	}
	// 若消息域命中风控或登录失效，本轮立刻中止订单请求以避免放大风控。
	if runOrders && c.deps.Config.OrderEnabled && ctx.Err() == nil &&
		msgOutcome.status != db.RecoveryStatusRiskPaused &&
		msgOutcome.status != db.RecoveryStatusAuthExpired &&
		!c.isGenerationReplaced(cookieID, inst, runGen) {
		orderOutcome = c.reconcileOrders(ctx, cookieID, inst, runGen, stats)
		if orderOutcome.status != db.RecoveryStatusOK && orderOutcome.status != db.RecoveryStatusPartial && ctx.Err() == nil && !c.isGenerationReplaced(cookieID, inst, runGen) {
			c.notifyFailure(cookieID, "恢复订单补偿异常", orderOutcome.reason)
		}
	}

	// 若运行期间已有更新的连接代次接管，忽略旧代次对数据库状态与槽位的覆盖写入。
	staleAfterRun := c.isGenerationReplaced(cookieID, inst, runGen)
	c.applyRunOutcome(cookieID, runGen, staleAfterRun, msgOutcome, orderOutcome)

	if !staleAfterRun && c.deps.Store != nil && ctx.Err() == nil {
		// outcomeStatus、outcomeReason 综合两个已执行域的结果分类写入恢复进度表。
		outcomeStatus, outcomeReason := combineDomainOutcomes(msgOutcome, orderOutcome)
		if outcomeStatus != "" {
			_ = c.deps.Store.RecordRecoveryOutcome(ctx, cookieID, outcomeStatus, outcomeReason, c.now().Unix())
		}
	}
}

// applyRunOutcome 将单轮双域执行结果原子写回槽位状态，处理冷却锚点、有界退避重试与风控暂停。
func (c *RecoveryCoordinator) applyRunOutcome(cookieID string, runGen uint64, stale bool, msg, order domainOutcome) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// slot 取出当前账号槽位。
	slot := c.slots[cookieID]
	if slot == nil {
		return
	}
	// now 记录收口时刻。
	now := c.now()
	if stale {
		// 旧代次结果不覆写新代次的冷却或重试状态；仅在存在未完成域时保持 dirty 以便新代次接管。
		if msg.executed && (msg.interrupted || msg.status != db.RecoveryStatusOK) {
			slot.messages.dirty = true
		}
		if order.executed && (order.interrupted || order.status != db.RecoveryStatusOK) {
			slot.orders.dirty = true
		}
		return
	}
	// maxRetries 为确定临时只读故障允许的最大自动退避重试次数。
	maxRetries := c.deps.Config.MaxTransientRetries
	if maxRetries <= 0 {
		maxRetries = defaultRecoveryMaxTransientRetries
	}
	// pauseStatus 检测任一域是否命中账号级风控或登录失效，一旦命中同时暂停消息与订单双域以防放大风控。
	pauseStatus := ""
	if msg.status == db.RecoveryStatusRiskPaused || order.status == db.RecoveryStatusRiskPaused {
		pauseStatus = db.RecoveryStatusRiskPaused
	} else if msg.status == db.RecoveryStatusAuthExpired || order.status == db.RecoveryStatusAuthExpired {
		pauseStatus = db.RecoveryStatusAuthExpired
	}
	if pauseStatus != "" {
		// pauseOutcome 构造统一的双域暂停收口结果以同步清空两个域的待跑标记。
		pauseOutcome := domainOutcome{executed: true, status: pauseStatus, reason: pauseStatus}
		c.applySingleDomainOutcomeLocked(&slot.messages, pauseOutcome, now, runGen, maxRetries)
		c.applySingleDomainOutcomeLocked(&slot.orders, pauseOutcome, now, runGen, maxRetries)
		slot.lastCooldownAt = now
		return
	}
	// anchorCooldown 仅在存在非中断的明确收口（ok / risk / auth / 终态）时推进手动冷却锚点。
	anchorCooldown := false
	if msg.executed {
		if c.applySingleDomainOutcomeLocked(&slot.messages, msg, now, runGen, maxRetries) {
			anchorCooldown = true
		}
	}
	if order.executed {
		if c.applySingleDomainOutcomeLocked(&slot.orders, order, now, runGen, maxRetries) {
			anchorCooldown = true
		}
	}
	if anchorCooldown {
		slot.lastCooldownAt = now
	}
}

// applySingleDomainOutcomeLocked 更新单个域的待跑、重试预算、暂停标记与下次允许时间；返回是否应推进手动冷却锚点。
func (c *RecoveryCoordinator) applySingleDomainOutcomeLocked(d *recoveryDomainState, outcome domainOutcome, now time.Time, runGen uint64, maxRetries int) bool {
	if outcome.status == db.RecoveryStatusOK {
		d.dirty = false
		d.retriesUsed = 0
		d.pausedReason = ""
		d.interruptedAtGen = 0
		d.nextAllowedAt = now.Add(c.deps.Config.Cooldown)
		return true
	}
	if outcome.status == db.RecoveryStatusRiskPaused || outcome.status == db.RecoveryStatusAuthExpired {
		// 风控或登录失效严禁自动定时重放；清空 dirty 并在冷却期内拒绝重复探测。
		d.dirty = false
		d.retriesUsed = 0
		d.pausedReason = outcome.status
		d.interruptedAtGen = 0
		d.nextAllowedAt = now.Add(c.deps.Config.Cooldown)
		return true
	}
	if outcome.reason == "account_not_ready" {
		// 账号尚未在线或未就绪时不挂轮询定时器，交由后续 OnTransportReady 或人工触发重新唤醒。
		d.dirty = false
		d.interruptedAtGen = 0
		d.nextAllowedAt = time.Time{}
		return false
	}
	if outcome.interrupted {
		// 纯断线中断保留 retriesUsed 不重置，等待新连接代次承接（不锁死在长冷却里）。
		d.dirty = true
		d.interruptedAtGen = runGen
		// 短暂等待避免瞬时抖动紧循环；若新代次已就绪会在下次评估时直接放行。
		d.nextAllowedAt = now.Add(c.interruptRetryGap())
		return false
	}
	if isTransientRecoveryError(outcome.reason) {
		d.retriesUsed++
		d.interruptedAtGen = 0
		if d.retriesUsed <= maxRetries {
			d.dirty = true
			d.nextAllowedAt = now.Add(recoveryRetryBackoff(c.deps.Config.RetryBackoff, d.retriesUsed))
			return false
		}
		// 超过有界重试上限后停止自动补扫，转入常规冷却等待后续新事件或人工触发。
		d.dirty = false
		d.nextAllowedAt = now.Add(c.deps.Config.Cooldown)
		return true
	}
	// 非断线、非临时故障的 partial（例如达到历史扫描上限）尊重常规冷却，不立即再打平台接口。
	d.dirty = false
	d.interruptedAtGen = 0
	d.nextAllowedAt = now.Add(c.deps.Config.Cooldown)
	return true
}

// interruptRetryGap 返回断线中断后的最小重连承接间距。
func (c *RecoveryCoordinator) interruptRetryGap() time.Duration {
	if c.deps.Config.SettleWait > 0 && c.deps.Config.SettleWait < 5*time.Second {
		return c.deps.Config.SettleWait
	}
	if c.deps.Config.Cooldown > 0 && c.deps.Config.Cooldown < 5*time.Second {
		return c.deps.Config.Cooldown
	}
	return 2 * time.Second
}

// isStaleGeneration 判断给定连接代次是否已落后于协调器观测到的最新代次。
func (c *RecoveryCoordinator) isStaleGeneration(cookieID string, runGen uint64) bool {
	if runGen == 0 {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// slot 取出当前账号槽位。
	slot := c.slots[cookieID]
	return slot != nil && slot.maxRunGen > runGen
}

// isGenerationReplaced 判断实例当前连接代次是否已不同于本轮起始代次（或槽位已观测到更新代次）。
func (c *RecoveryCoordinator) isGenerationReplaced(cookieID string, inst RecoveryAccountInstance, runGen uint64) bool {
	if runGen == 0 {
		return false
	}
	// currentGen 读取当前活跃连接的最新代次，用于检测运行期间是否已被新连接替代。
	if currentGen := connectionGenerationOf(inst); currentGen != 0 && currentGen != runGen {
		return true
	}
	return c.isStaleGeneration(cookieID, runGen)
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
