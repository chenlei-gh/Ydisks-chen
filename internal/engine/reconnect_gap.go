package engine

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// 本文件实现普通网络拨号失败与连接 Token 失败的可取消分段等待，并提供覆盖拨号、Token、
// 在线收包与退避等待全过程的运行间隔异常采样诊断。全部逻辑只比对本地墙钟与单调时钟，
// 不发起任何平台或网络请求；诊断记录只包含阶段名称与时长差，不含 Cookie、Token 等凭证。

// reconnectGapWaitSegment 是分段等待每一段的最长单调时长。退避被拆成不超过该时长的片段，
// 使等待能在段边界及时响应墙钟到期（例如系统休眠唤醒后墙钟已越过截止时刻）与 Context 取消；
// 该值同时决定墙钟前跳后结束等待的最大延迟，原有退避曲线、总时长与失败计数均不受影响。
const reconnectGapWaitSegment = 20 * time.Second

// reconnectGapSampleInterval 是运行间隔异常采样器比对墙钟与单调时钟增量的周期。
// 采样器只在增量差超过阈值时输出一条诊断记录，正常周期不产生任何日志。
const reconnectGapSampleInterval = 15 * time.Second

// reconnectGapDriftThreshold 是判定运行间隔异常的墙钟与单调增量差阈值。
// 常见的 NTP 微调远小于该值，而系统休眠、唤醒或手动改表造成的跳变会明显超过它。
const reconnectGapDriftThreshold = time.Second

// gapMonoOrigin 是生产环境单调时钟读数的固定起点。time.Since 基于单调读数计算，
// 不受墙钟修改影响，用于在墙钟回拨时为分段等待提供单调上限。
var gapMonoOrigin = time.Now()

// gapStage 标识连接流程当前所处的阶段，仅用于本地诊断记录，不携带任何凭证。
type gapStage string

// 连接流程阶段常量，覆盖拨号、获取 Token、在线收包与退避等待。
const (
	// gapStageDial 表示正在建立 WebSocket 握手。
	gapStageDial gapStage = "dial"
	// gapStageToken 表示握手成功后正在获取连接 Token 并注册连接。
	gapStageToken gapStage = "token"
	// gapStageOnline 表示连接已注册，正在维持心跳与收包。
	gapStageOnline gapStage = "online"
	// gapStageWait 表示拨号或 Token 失败后正在退避等待下一次重连。
	gapStageWait gapStage = "wait"
)

// gapClock 抽象分段等待与采样诊断使用的两类时钟；生产环境使用 time 包，测试注入确定性读数。
type gapClock struct {
	// wall 返回当前墙钟时间，用于判断退避的墙钟截止时刻是否已经到达。
	wall func() time.Time
	// mono 返回单调时钟自固定起点的累计读数，用于在墙钟回拨时把等待限制在原始时长内。
	mono func() time.Duration
}

// productionGapClock 返回生产环境时钟：墙钟剥离单调读数后只按墙上时间比较，
// 单调读数基于进程固定起点计算，与墙钟修改互不影响。
func productionGapClock() gapClock {
	return gapClock{
		// wall 匿名函数返回剥离单调分量的当前墙钟，保证截止比较不受单调读数干扰。
		wall: func() time.Time { return time.Now().Round(0) },
		// mono 匿名函数返回自进程固定起点以来的单调时长，墙钟修改不会改变它。
		mono: func() time.Duration { return time.Since(gapMonoOrigin) },
	}
}

// reconnectGapMonitor 为单账号连接流程提供分段等待与运行间隔异常采样诊断。
// 它由 connectionCoordinator 拥有：分段等待在连接循环协程内同步执行，不创建 goroutine；
// 采样 goroutine 仅在 Run 期间由 start 启动并继承运行 Context，由 stop 幂等地取消并 Join。
// mu 保护 stage、采样基准与 goroutine 登记字段；持锁期间只做内存比对与赋值，日志在解锁后输出。
type reconnectGapMonitor struct {
	// clock 提供墙钟与单调读数；构造后固定不变。
	clock gapClock
	// logger 输出脱敏的异常诊断记录；不得写入 Cookie、Token 或密码。
	logger *slog.Logger
	// accountID 是诊断记录中关联账号用的非敏感稳定标识，不是 Cookie 值。
	accountID string
	// segment 是分段等待每段的最长单调时长；生产环境为 reconnectGapWaitSegment，测试可缩短。
	segment time.Duration
	// sampleInterval 是采样 goroutine 的触发周期；生产环境为 reconnectGapSampleInterval，测试可缩短。
	sampleInterval time.Duration
	// driftThreshold 是判定运行间隔异常的增量差阈值；生产环境为 reconnectGapDriftThreshold。
	driftThreshold time.Duration

	// mu 保护 stage、lastWall、lastMono、hasSample 与采样 goroutine 登记字段。
	mu sync.Mutex
	// stage 是连接流程当前阶段，由连接循环在阶段切换时写入。
	stage gapStage
	// lastWall 是上一次采样的墙钟读数，用于计算墙钟增量。
	lastWall time.Time
	// lastMono 是上一次采样的单调读数，用于计算单调增量。
	lastMono time.Duration
	// hasSample 表示是否已有采样基准；首次采样只建立基准，不判定异常。
	hasSample bool
	// cancel 取消当前活动采样 goroutine 的独立 Context；没有活动采样器时为 nil，仅供 stop 调用。
	cancel context.CancelFunc
	// done 在采样 goroutine 退出时由该 goroutine 关闭，供 stop Join；没有活动采样器时为 nil。
	done chan struct{}
}

// newReconnectGapMonitor 使用生产时钟构造诊断器。logger 用于输出脱敏诊断，
// 为空时退回默认日志器；accountID 只是非敏感的账号稳定标识。
func newReconnectGapMonitor(logger *slog.Logger, accountID string) *reconnectGapMonitor {
	return newReconnectGapMonitorWithClock(productionGapClock(), logger, accountID)
}

// newReconnectGapMonitorWithClock 使用指定时钟构造诊断器，供测试注入确定性的墙钟与单调读数。
// 分段上限、采样周期与阈值取生产默认值，测试可在构造后按需缩短。
func newReconnectGapMonitorWithClock(clock gapClock, logger *slog.Logger, accountID string) *reconnectGapMonitor {
	if logger == nil {
		logger = slog.Default()
	}
	return &reconnectGapMonitor{
		clock:          clock,
		logger:         logger,
		accountID:      accountID,
		segment:        reconnectGapWaitSegment,
		sampleInterval: reconnectGapSampleInterval,
		driftThreshold: reconnectGapDriftThreshold,
	}
}

// setStage 记录连接流程进入的新阶段。它会先以旧阶段执行一次采样，
// 使刚刚结束的间隔（例如在线期间的休眠）归因到正确阶段，再切换阶段并保留采样基准。
// 由连接循环协程调用；sample 内部的日志输出在解锁后进行，不阻塞其他阶段切换。
func (m *reconnectGapMonitor) setStage(stage gapStage) {
	m.sample()
	m.mu.Lock()
	m.stage = stage
	m.mu.Unlock()
}

// sample 比对自上次采样以来的墙钟增量与单调增量，仅在二者相差超过阈值时输出一条脱敏诊断记录。
// 记录内容限于阶段、墙钟增量、单调增量与二者之差，用于定位系统休眠、唤醒或改表导致的运行间隔异常。
// 可由连接循环与采样 goroutine 并发调用；增量计算与基准更新在 mu 内原子完成。
func (m *reconnectGapMonitor) sample() {
	// nowWall 是同一时刻的墙钟读数快照；剥离单调分量以保证按墙上时间比较。
	nowWall := m.clock.wall().Round(0)
	// nowMono 是与 nowWall 同时取得的单调读数快照，用于与墙钟增量对比。
	nowMono := m.clock.mono()
	m.mu.Lock()
	// stage 是本次间隔所属的连接阶段快照。
	stage := m.stage
	// wallDelta 是自上次采样以来的墙钟增量；无基准时保持为零。
	var wallDelta time.Duration
	// monoDelta 是自上次采样以来的单调增量；无基准时保持为零。
	var monoDelta time.Duration
	// anomalous 表示本次间隔的墙钟与单调增量之差是否超过阈值。
	anomalous := false
	if m.hasSample {
		wallDelta = nowWall.Sub(m.lastWall)
		monoDelta = nowMono - m.lastMono
		anomalous = gapAbsDuration(wallDelta-monoDelta) > m.driftThreshold
	}
	m.lastWall = nowWall
	m.lastMono = nowMono
	m.hasSample = true
	m.mu.Unlock()
	if anomalous {
		m.logger.Warn("账号连接运行间隔异常",
			"account", m.accountID,
			"stage", string(stage),
			"wall_ms", wallDelta.Milliseconds(),
			"mono_ms", monoDelta.Milliseconds(),
			"drift_ms", (wallDelta - monoDelta).Milliseconds())
	}
}

// start 启动运行间隔采样 goroutine；ctx 是账号运行 Context，采样器继承它并在取消后退出。
// 返回 false 表示 ctx 为空或已有采样器尚未被 stop Join，此时不会创建新的 goroutine。
// 同一账号在外层 ctx 取消后可再次 Run：上一轮 Run 已在 waitForOwnedWorkers 中 Join 旧采样器，
// 因此本轮可以安全地启动新采样器而不会泄漏。
func (m *reconnectGapMonitor) start(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.done != nil {
		return false
	}
	// samplerCtx、cancel 是采样 goroutine 独有的可取消上下文；stop 通过 cancel 请求退出。
	samplerCtx, cancel := context.WithCancel(ctx)
	// done 是本轮采样 goroutine 专用的退出信号；作为参数传入，确保它只关闭自己的通道，
	// 不受后续轮次 start 覆盖登记字段的影响。
	done := make(chan struct{})
	m.cancel = cancel
	m.done = done
	go m.sampleLoop(samplerCtx, done)
	return true
}

// sampleLoop 是采样 goroutine 的主体：按 sampleInterval 周期调用 sample，直到 ctx 取消后退出。
// 退出时关闭 done 供 stop Join；done 只由本 goroutine 关闭。
func (m *reconnectGapMonitor) sampleLoop(ctx context.Context, done chan struct{}) {
	defer close(done)
	// interval 是实际使用的采样周期；非法的非正值回退到生产默认值，避免 NewTicker panic。
	interval := m.sampleInterval
	if interval <= 0 {
		interval = reconnectGapSampleInterval
	}
	// ticker 按采样周期触发比对；函数返回前必须停止以释放运行时资源。
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.sample()
		}
	}
}

// stop 取消当前活动的采样 goroutine 并在 ctx 预算内等待其退出；重复调用是幂等的。
// 返回 true 表示采样器已退出或当前没有活动采样器；false 表示等待超时，调用方应记录告警。
// 对没有活动采样器的实例调用 stop 是空操作，不会妨碍同一账号后续再次 Run 时启动新采样器。
func (m *reconnectGapMonitor) stop(ctx context.Context) bool {
	m.mu.Lock()
	// done 是采样 goroutine 的退出信号；cancel 是请求其退出的取消函数。二者在锁内取出，Join 在锁外进行。
	done, cancel := m.done, m.cancel
	// 取消后把登记清空：既允许下一轮 Run 重新启动，也让重复 stop 变成空操作。
	m.done, m.cancel = nil, nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done == nil {
		return true
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// wait 执行一次可取消的分段退避等待；d 是原始退避时长，同时也是等待的单调上限。
// 等待在以下条件最先满足时结束并返回 nil：墙钟到达起始时刻加 d（系统休眠或改表使墙钟前跳时及时结束），
// 或单调时钟自起点累计满 d（墙钟回拨时不延长等待）；ctx 取消时返回其错误。
// 调用方必须处于连接循环协程且不得并发复用同一等待；本方法不发起任何外部 I/O。
func (m *reconnectGapMonitor) wait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	// startWall 是等待起点的墙钟读数。
	startWall := m.clock.wall().Round(0)
	// deadline 是墙钟截止时刻；墙钟到达或越过它时等待立即结束。
	deadline := startWall.Add(d)
	// startMono 是等待起点的单调读数，用于计算已等待的单调时长。
	startMono := m.clock.mono()
	// segLimit 是每段实际等待的上限；非法的非正值回退到生产默认值，避免空转循环。
	segLimit := m.segment
	if segLimit <= 0 {
		segLimit = reconnectGapWaitSegment
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// elapsed 是自起点以来的单调增量；墙钟回拨时它是唯一可靠的进度依据。
		elapsed := m.clock.mono() - startMono
		// 墙钟已到达或越过截止时刻，或单调时长已满：不再等待剩余片段，立即结束。
		// 墙钟到期分支立即补一次采样，使休眠唤醒等间隔异常即时归因到当前等待阶段，而不必等到下一次采样周期。
		if !m.clock.wall().Round(0).Before(deadline) {
			m.sample()
			return nil
		}
		if elapsed >= d {
			return nil
		}
		// remaining 是按单调时钟计算的剩余时长。
		remaining := d - elapsed
		// segment 是本段实际等待时长，不超过 segLimit。
		segment := min(remaining, segLimit)
		// sleepErr 是本段等待被取消的原因；非空时必须原样返回给调用方终止当前运行循环。
		if sleepErr := sleepCtx(ctx, segment); sleepErr != nil {
			return sleepErr
		}
	}
}

// gapAbsDuration 返回 d 的绝对值，用于把墙钟与单调增量的有符号差转化为漂移幅度。
func gapAbsDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
