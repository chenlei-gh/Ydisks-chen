package resale

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// dailyBriefTimePattern 只接受东八区每日调度所需的两位小时与两位分钟格式。
var dailyBriefTimePattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// DailyBriefService 负责每日经营简报的设置读写、手动预览/发送、定时认领与串行生成。
// 并发与生命周期所有权：
//   - 后台 goroutine 的 owner 为本实例；父 Context 来自生命周期协调器传给 Start 的 ctx，runCancel 派生自该 ctx。
//   - startMu 只保护 started、runCancel、doneCh 的读写，持有 startMu 期间绝不做 DB、网络或等待 I/O。
//   - 后台 goroutine 退出时执行 wg.Done 并关闭 doneCh；Close 通过 closeOnce 保证只取消一次，并等待 doneCh 或调用方 ctx 超时。
//   - running 是进程内单实例执行互斥（CAS 0->1），保证同一时刻至多 1 个预览、发送或定时单用户生成在跑。
type DailyBriefService struct {
	// store 是简报台账与本地只读指标聚合端口，必需非 nil。
	store DailyBriefStore
	// costs 是成本参数仓储，用于读取费率、默认运费、压货阈值与硬上限；必需非 nil。
	costs CostSettingsRepository
	// textAI 是可选的 AI 经营点评端口；为 nil 时自动使用确定性规则文案。
	textAI DailyBriefTextAI
	// notifier 是可选的通知投递端口；为 nil 时简报仍正常落库 succeeded 但 notified=false。
	notifier DailyBriefNotifier
	// runtimeStates 是可选的账号运行时状态读取函数；为 nil 时运行计数保持 0 并写明原因。
	runtimeStates RuntimeStatesFunc
	// clockFn 返回当前 Unix 秒，测试可注入固定时钟；未注入时回落 time.Now().Unix。
	clockFn func() int64
	// startMu 仅保护下方生命周期字段，锁顺序为先 startMu（瞬时字段读写）后无其它锁；绝不持锁做 I/O。
	startMu sync.Mutex
	// started 标记后台调度循环是否已经启动，保证重复 Start 幂等且只启动一个 goroutine。
	started bool
	// runCancel 用于取消后台调度 goroutine 的运行 Context；由 Start 创建、Close 或生命周期结束触发。
	runCancel context.CancelFunc
	// doneCh 在后台调度 goroutine 完全退出并收束时关闭，供 Close 等待。
	doneCh chan struct{}
	// closeOnce 确保 Close 的取消动作只执行一次，支持重复或并发调用 Close。
	closeOnce sync.Once
	// wg 跟踪本服务拥有的后台调度 goroutine，保证退出前完成回收。
	wg sync.WaitGroup
	// running 通过原子 CAS 防止同一实例内预览、手动发送与定时执行重叠运行。
	running atomic.Int32
}

// NewDailyBriefService 构造每日简报服务并校验必需依赖。
// store、costs 必须非 nil；clockFn 为 nil 时使用 time.Now().Unix；textAI、notifier、runtimeStates 允许 nil。
func NewDailyBriefService(store DailyBriefStore, costs CostSettingsRepository, textAI DailyBriefTextAI, notifier DailyBriefNotifier, runtimeStates RuntimeStatesFunc, clockFn func() int64) (*DailyBriefService, error) {
	if store == nil || costs == nil {
		return nil, errors.New("每日简报存储或成本参数端口未装配")
	}
	if clockFn == nil {
		clockFn = time.Now().Unix
	}
	return &DailyBriefService{
		store: store, costs: costs, textAI: textAI, notifier: notifier,
		runtimeStates: runtimeStates, clockFn: clockFn,
	}, nil
}

// GetDailyBriefSettings 读取指定用户的每日简报设置；库中时间格式不合法时回退默认时间 09:00 且不报错。
// ctx 控制查询取消；userID 必须大于 0，否则返回 *ValidationError；返回归一后的设置。
func (s *DailyBriefService) GetDailyBriefSettings(ctx context.Context, userID int64) (DailyBriefSettings, error) {
	if userID <= 0 {
		return DailyBriefSettings{}, invalid("用户身份无效")
	}
	// settings 保存仓储中的原始设置；err 保存读取用户设置时产生的存储错误。
	settings, err := s.store.GetDailyBriefSettings(ctx, userID)
	if err != nil {
		return DailyBriefSettings{}, err
	}
	if !dailyBriefTimePattern.MatchString(settings.Time) {
		settings.Time = DailyBriefDefaultTime
	}
	return settings, nil
}

// UpdateDailyBriefSettings 校验并保存指定用户的每日简报开关与目标时间（东八区 HH:MM）。
// ctx 控制写入取消；userID 必须大于 0；settings.Time 去空白后须严格匹配 HH:MM，非法返回 *ValidationError 不改写。
func (s *DailyBriefService) UpdateDailyBriefSettings(ctx context.Context, userID int64, settings DailyBriefSettings) (DailyBriefSettings, error) {
	if userID <= 0 {
		return DailyBriefSettings{}, invalid("用户身份无效")
	}
	// normalizedTime 是去除首尾空白后待校验与持久化的目标时间。
	normalizedTime := strings.TrimSpace(settings.Time)
	if !dailyBriefTimePattern.MatchString(normalizedTime) {
		return DailyBriefSettings{}, invalid("简报时间须为 HH:MM 格式（00:00-23:59）")
	}
	// normalized 是开关保持原值、时间已归一的写库模型。
	normalized := DailyBriefSettings{Enabled: settings.Enabled, Time: normalizedTime}
	// err 保存设置写库失败原因，成功时不改写已归一返回值。
	if err := s.store.SaveDailyBriefSettings(ctx, userID, normalized); err != nil {
		return DailyBriefSettings{}, err
	}
	return normalized, nil
}

// ListDailyBriefRuns 返回指定用户最近 limit 条历史运行台账（不解析 metrics_json，切片恒非 nil）。
// ctx 控制查询取消；userID 必须大于 0，limit 须在 [1, 50] 内，否则返回 *ValidationError。
func (s *DailyBriefService) ListDailyBriefRuns(ctx context.Context, userID int64, limit int) ([]DailyBriefRun, error) {
	if userID <= 0 {
		return nil, invalid("用户身份无效")
	}
	if limit < 1 || limit > DailyBriefRunsMaxLimit {
		return nil, invalid("简报历史条数须在 1 到 50 之间")
	}
	// runs 保存按时间倒序读取的运行台账；err 保存历史查询错误。
	runs, err := s.store.ListBriefRuns(ctx, userID, limit)
	if err != nil {
		return nil, err
	}
	if runs == nil {
		runs = []DailyBriefRun{}
	}
	return runs, nil
}

// PreviewDailyBrief 只读生成一份简报预览：不写运行台账、不发通知、不递增尝试次数。
// ctx 控制本次预览生命周期；userID 必须大于 0；useAI 为 false 时 0 次模型调用；并发冲突返回 ErrDailyBriefRunInProgress。
func (s *DailyBriefService) PreviewDailyBrief(ctx context.Context, userID int64, useAI bool) (DailyBriefResult, error) {
	if userID <= 0 {
		return DailyBriefResult{}, invalid("用户身份无效")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if !s.running.CompareAndSwap(0, 1) {
		return DailyBriefResult{}, ErrDailyBriefRunInProgress
	}
	defer s.running.Store(0)
	// runCtx 限制整次预览最多执行 45 秒；cancel 在返回前释放计时器资源。
	runCtx, cancel := context.WithTimeout(ctx, DailyBriefSingleRunTimeout)
	defer cancel()
	// nowUnix 是本次预览统一使用的固定业务时刻，保证内存台账时间字段一致。
	nowUnix := s.clockFn()
	// metrics 是只读聚合出的完整简报指标；err 保存任一指标端口的读取错误。
	metrics, err := s.buildMetrics(runCtx, userID, nowUnix)
	if err != nil {
		return DailyBriefResult{}, err
	}
	// metricsJSON 是可审计的指标快照；err 保存结构序列化失败原因，预览只保存在内存结果中。
	metricsJSON, err := json.Marshal(metrics)
	if err != nil {
		return DailyBriefResult{}, err
	}
	// commentary、textSource、aiNote 分别是点评正文、正文来源与降级说明。
	commentary, textSource, aiNote := s.generateCommentary(runCtx, userID, metrics, useAI)
	// title、body 是按固定模板渲染的预览标题和正文。
	title, body := renderBriefBody(metrics, commentary)
	// run 是不落库的 preview 内存视图，所有时间与窗口字段均与本次指标一致。
	run := DailyBriefRun{
		UserID: userID, RunKey: BriefTriggerPreview, RunDate: metrics.RunDate,
		TriggerSource: BriefTriggerPreview, Status: BriefTriggerPreview,
		WindowStartUnix: metrics.WindowStartUnix, WindowEndUnix: metrics.WindowEndUnix,
		SevenDayStartUnix: metrics.SevenDayStartUnix, SevenDayEndUnix: metrics.SevenDayEndUnix,
		TextSource: textSource, Title: title, Body: body, MetricsJSON: string(metricsJSON), AINote: aiNote,
		StartedAtUnix: nowUnix, FinishedAtUnix: nowUnix, CreatedAtUnix: nowUnix, UpdatedAtUnix: nowUnix,
	}
	return DailyBriefResult{Run: run, Metrics: metrics}, nil
}

// SendDailyBrief 手动生成一份简报并写入台账、发送通知。
// ctx 控制本次执行生命周期；userID 必须大于 0；每次成功认领新建独立 manual 运行行；并发冲突返回 ErrDailyBriefRunInProgress。
func (s *DailyBriefService) SendDailyBrief(ctx context.Context, userID int64) (DailyBriefResult, error) {
	if userID <= 0 {
		return DailyBriefResult{}, invalid("用户身份无效")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if !s.running.CompareAndSwap(0, 1) {
		return DailyBriefResult{}, ErrDailyBriefRunInProgress
	}
	defer s.running.Store(0)
	// runCtx 限制手动生成与通知的总耗时；cancel 负责及时释放计时器。
	runCtx, cancel := context.WithTimeout(ctx, DailyBriefSingleRunTimeout)
	defer cancel()
	// randomBytes 提供手动运行键所需的 128 位不可预测随机量。
	randomBytes := make([]byte, 16)
	// err 保存系统随机源读取失败原因，此时不得创建运行台账。
	if _, err := rand.Read(randomBytes); err != nil {
		return DailyBriefResult{}, err
	}
	// nowUnix 是手动运行创建时刻；runDate 是该时刻对应的东八区触发日期。
	nowUnix := s.clockFn()
	// runDate 只用于台账日期展示，运行键使用随机值避免同日手动发送互相覆盖。
	_, _, _, _, runDate := DailyBriefWindows(nowUnix)
	// draft 是待插入的 running 行，随机运行键使每次手动发送都有独立通知幂等键。
	draft := DailyBriefRun{
		UserID: userID, RunKey: DailyBriefManualRunKeyPrefix + hex.EncodeToString(randomBytes), RunDate: runDate,
		TriggerSource: BriefTriggerManual, Status: BriefRunStatusRunning, TextSource: BriefTextSourceRule,
		MetricsJSON: "{}", AttemptCount: 1, StartedAtUnix: nowUnix, CreatedAtUnix: nowUnix, UpdatedAtUnix: nowUnix,
	}
	// run 是仓储补齐主键后的已认领运行；err 保存插入失败原因，创建失败直接返回且不留下孤儿状态。
	run, err := s.store.CreateManualBriefRun(runCtx, draft)
	if err != nil {
		return DailyBriefResult{}, err
	}
	return s.executeClaimedRun(runCtx, run, true, true)
}

// executeClaimedRun 按生成、完成落库、通知、通知回写的严格顺序执行一条 running 台账。
// ctx 控制单次执行；run 是已持久化认领行；useAI 控制是否尝试一次 AI；markRunningFailedOnError 控制步骤 1–4 失败时是否写 failed。
func (s *DailyBriefService) executeClaimedRun(ctx context.Context, run DailyBriefRun, useAI, markRunningFailedOnError bool) (DailyBriefResult, error) {
	// nowUnix 是本次生成的统一统计时刻。
	nowUnix := s.clockFn()
	// metrics 聚合所有本地经营与待办事实；指标读取错误按存储或上下文类别落失败态。
	metrics, err := s.buildMetrics(ctx, run.UserID, nowUnix)
	if err != nil {
		return DailyBriefResult{}, s.failClaimedRun(ctx, run, err, true, markRunningFailedOnError)
	}
	// metricsJSON 是完成行中持久化的结构化指标快照。
	metricsJSON, err := json.Marshal(metrics)
	if err != nil {
		return DailyBriefResult{}, s.failClaimedRun(ctx, run, err, false, markRunningFailedOnError)
	}
	// commentary、textSource、aiNote 记录点评内容及 AI 降级事实，AI 失败不会使整份简报失败。
	commentary, textSource, aiNote := s.generateCommentary(ctx, run.UserID, metrics, useAI)
	// title、body 是完成落库后才允许通知的不可变正文。
	title, body := renderBriefBody(metrics, commentary)
	// finishedAtUnix 同时作为完成时间与本阶段台账更新时间。
	finishedAtUnix := s.clockFn()
	// err 保存完成状态落库失败原因，成功前不得触发任何通知。
	if err := s.store.CompleteBriefRun(ctx, run.ID, title, body, textSource, aiNote, string(metricsJSON),
		metrics.WindowStartUnix, metrics.WindowEndUnix, metrics.SevenDayStartUnix, metrics.SevenDayEndUnix, finishedAtUnix); err != nil {
		return DailyBriefResult{}, s.failClaimedRun(ctx, run, err, true, markRunningFailedOnError)
	}
	// channelCount 是成功投递的通知渠道数；notified 仅在无错误且至少一个渠道成功时为真。
	channelCount, notified := 0, false
	if s.notifier != nil {
		// notifiedChannels、notifyErr 保存通知端口结果；通知错误只告警，绝不把已成功的简报改为失败。
		notifiedChannels, notifyErr := s.notifier.NotifyDailyBrief(ctx, run.UserID, title, body, run.RunKey)
		if notifyErr != nil {
			slog.Warn("每日简报通知投递失败", "user_id", run.UserID, "run_id", run.ID, "error_kind", "notify_error")
		} else if notifiedChannels > 0 {
			channelCount, notified = notifiedChannels, true
		}
	}
	// notificationUpdatedAt 是通知结果回写时间，与正文完成时间分开记录。
	notificationUpdatedAt := s.clockFn()
	// err 保存通知结果回写失败原因，该失败只告警且不改变简报成功状态。
	if err := s.store.UpdateBriefRunNotification(ctx, run.ID, int64(channelCount), notified, notificationUpdatedAt); err != nil {
		slog.Warn("每日简报通知结果回写失败", "user_id", run.UserID, "run_id", run.ID, "error_kind", "store_error")
	}
	// updatedRun 是返回调用方的最新内存视图；即使通知回写失败也保留本次已知通知结果。
	updatedRun := run
	updatedRun.Status = BriefRunStatusSucceeded
	updatedRun.Title, updatedRun.Body = title, body
	updatedRun.TextSource, updatedRun.AINote = textSource, aiNote
	updatedRun.MetricsJSON = string(metricsJSON)
	updatedRun.WindowStartUnix, updatedRun.WindowEndUnix = metrics.WindowStartUnix, metrics.WindowEndUnix
	updatedRun.SevenDayStartUnix, updatedRun.SevenDayEndUnix = metrics.SevenDayStartUnix, metrics.SevenDayEndUnix
	updatedRun.FinishedAtUnix, updatedRun.UpdatedAtUnix = finishedAtUnix, notificationUpdatedAt
	updatedRun.ChannelCount, updatedRun.Notified = int64(channelCount), notified
	updatedRun.ErrorKind = ""
	return DailyBriefResult{Run: updatedRun, Metrics: metrics}, nil
}

// failClaimedRun 使用脱离原取消的 5 秒上下文写失败态，并始终返回原始执行错误。
// ctx 是已失败执行上下文；run 是认领行；err 是原始错误；isStoreStep 区分存储与渲染错误；markRunningFailedOnError 决定是否落失败态。
func (s *DailyBriefService) failClaimedRun(ctx context.Context, run DailyBriefRun, err error, isStoreStep, markRunningFailedOnError bool) error {
	if !markRunningFailedOnError {
		return err
	}
	// kind 只允许写入受控闭集标签，不把底层错误正文写入数据库。
	kind := briefErrorKind(err, isStoreStep)
	// failCtx 不受原执行取消影响；failCancel 在失败态写入结束后立即释放 5 秒计时器。
	failCtx, failCancel := context.WithTimeout(context.WithoutCancel(ctx), DailyBriefFailWriteTimeout)
	defer failCancel()
	// failErr 保存独立失败态写入错误，仅记录受控标签且不覆盖原始执行错误。
	if failErr := s.store.FailBriefRun(failCtx, run.ID, kind, s.clockFn()); failErr != nil {
		slog.Warn("每日简报失败状态回写失败", "user_id", run.UserID, "run_id", run.ID, "error_kind", "store_error")
	}
	return err
}

// briefErrorKind 将执行结果映射为台账允许的闭集标签，优先保留上下文取消与超时语义。
// 参数 err 决定取消或超时类别；isStoreStep 区分指标读取、完成落库与渲染阶段；返回受控 error_kind。
func briefErrorKind(err error, isStoreStep bool) string {
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if isStoreStep {
		return "store_error"
	}
	return "render_error"
}

// generateCommentary 按 AI 开关、端口装配与合规校验决策树生成点评，任何 AI 失败均回退规则文案。
// ctx 控制至多一次模型调用；userID 为本地用户；metrics 提供聚合提示词；allowAI 表示是否允许使用 AI。
func (s *DailyBriefService) generateCommentary(ctx context.Context, userID int64, metrics DailyBriefMetrics, allowAI bool) (string, string, string) {
	if !allowAI {
		return buildRuleCommentary(metrics), BriefTextSourceRule, "预览未启用 AI 点评，使用规则说明"
	}
	if s.textAI == nil {
		return buildRuleCommentary(metrics), BriefTextSourceRule, "AI 点评端口未装配，已使用规则说明"
	}
	// text 是模型原始输出；err 只用于选择受控降级文案，不向用户或日志扩散其正文。
	text, err := s.textAI.GenerateBriefCommentary(ctx, userID, buildBriefCommentaryPrompt(metrics))
	if err != nil {
		return buildRuleCommentary(metrics), BriefTextSourceRule, "模型调用失败，已使用规则说明"
	}
	// trimmed 是去除首尾空白后的候选点评；空文本与超长文本均不得进入正文。
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || utf8.RuneCountInString(trimmed) > DailyBriefCommentaryMaxRunes {
		return buildRuleCommentary(metrics), BriefTextSourceRule, "AI 点评未通过合规校验，已改用规则说明"
	}
	// lowerText 统一英文大小写，确保外链与引流缩写的大小写变体也能被拦截。
	lowerText := strings.ToLower(trimmed)
	// forbiddenTerms 是点评中禁止出现的外链和私下引流标记。
	forbiddenTerms := []string{"http://", "https://", "www.", "微信", "vx", "qq"}
	// term 是当前检查的受禁子串。
	for _, term := range forbiddenTerms {
		if strings.Contains(lowerText, term) {
			return buildRuleCommentary(metrics), BriefTextSourceRule, "AI 点评未通过合规校验，已改用规则说明"
		}
	}
	return trimmed, BriefTextSourceAI, ""
}

// buildMetrics 串行读取本地聚合端口并组装完整简报指标，不做任何平台或 AI 扇出请求。
// ctx 控制全部读取；userID 限定数据归属；nowUnix 固定统计时刻；返回完整指标或首个读取错误。
func (s *DailyBriefService) buildMetrics(ctx context.Context, userID, nowUnix int64) (DailyBriefMetrics, error) {
	// startY、endY、start7、end7 是两个半开统计窗口边界；runDate 是东八区触发日期。
	startY, endY, start7, end7, runDate := DailyBriefWindows(nowUnix)
	// statDate 是昨日窗口起点对应的自然日，面向用户标识统计日。
	statDate := time.Unix(startY, 0).In(dailyBriefLocation).Format("2006-01-02")
	// settings 是费率、默认运费与压货阈值来源；err 保存成本参数读取错误。
	settings, err := s.costs.GetCostSettings(ctx, userID)
	if errors.Is(err, ErrCostSettingsNotFound) {
		settings = CostSettings{UserID: userID}
	} else if err != nil {
		return DailyBriefMetrics{}, err
	}
	// salesY 是昨日未退货成交聚合，默认运费与费率原样交由聚合端口统一口径处理。
	salesY, err := s.store.GetWindowSalesAggregate(ctx, userID, startY, endY, settings.DefaultSellShippingCents, settings.PlatformFeeBps, settings.ReturnLossBps)
	if err != nil {
		return DailyBriefMetrics{}, err
	}
	// lossY、lossRowsY、returnedY 分别是昨日实际退货损失、退货记录数与已退货成交标记数。
	lossY, lossRowsY, returnedY, err := s.store.GetWindowReturnAggregate(ctx, userID, startY, endY)
	if err != nil {
		return DailyBriefMetrics{}, err
	}
	// usageY 同时携带昨日 AI 用量和统一的近 7 日去噪降级批次数。
	usageY, err := s.store.GetAIUsageSummary(ctx, userID, startY, endY, start7)
	if err != nil {
		return DailyBriefMetrics{}, err
	}
	// sales7 是最近 7 个完整自然日的未退货成交聚合。
	sales7, err := s.store.GetWindowSalesAggregate(ctx, userID, start7, end7, settings.DefaultSellShippingCents, settings.PlatformFeeBps, settings.ReturnLossBps)
	if err != nil {
		return DailyBriefMetrics{}, err
	}
	// loss7、lossRows7、returned7 分别是近 7 日实际退货损失、退货记录数与已退货成交标记数。
	loss7, lossRows7, returned7, err := s.store.GetWindowReturnAggregate(ctx, userID, start7, end7)
	if err != nil {
		return DailyBriefMetrics{}, err
	}
	// usage7 只提供近 7 日 AI 用量，去噪降级数统一采用 usageY 的同窗口结果。
	usage7, err := s.store.GetAIUsageSummary(ctx, userID, start7, end7, start7)
	if err != nil {
		return DailyBriefMetrics{}, err
	}
	// taggedCount 是昨日窗口内带非空意向标记的去重会话数，不代表买家清单。
	taggedCount, err := s.store.CountTaggedConversations(ctx, userID, startY, endY)
	if err != nil {
		return DailyBriefMetrics{}, err
	}
	// metrics 先填窗口、经营、意向和固定口径字段，明细切片始终初始化为非 nil。
	metrics := DailyBriefMetrics{
		WindowStartUnix: startY, WindowEndUnix: endY, SevenDayStartUnix: start7, SevenDayEndUnix: end7,
		RunDate: runDate, StatDate: statDate,
		Yesterday:            briefComposeWindow(salesY, lossY, lossRowsY, returnedY, usageY),
		Last7Days:            briefComposeWindow(sales7, loss7, lossRows7, returned7, usage7),
		FloorIntentAvailable: false, FloorIntentNote: DailyBriefFloorIntentNote,
		TaggedConversationCount: taggedCount, PressureItems: []BriefPressureItem{}, ReconcileItems: []BriefReconcileItem{},
		DenoiseDegradedBatches7d: usageY.DenoiseDegradedBatches, AIBudgetNote: DailyBriefAIBudgetNote,
	}
	// thresholdDays 是成本设置中的压货阈值，非正值表示完全关闭候选查询。
	thresholdDays := settings.PressureDays
	if thresholdDays > 100000 {
		thresholdDays = 100000
	}
	if thresholdDays > 0 {
		metrics.PressureEnabled = true
		metrics.PressureThresholdDays = int64(thresholdDays)
		// pressureCount 是精确压货总数；candidates 是最多 10 条的候选明细。
		pressureCount, candidates, err := s.store.ListPressurePurchaseCandidates(ctx, userID, nowUnix, thresholdDays, DailyBriefPressureItemLimit)
		if err != nil {
			return DailyBriefMetrics{}, err
		}
		metrics.PressureCount = pressureCount
		// candidateLimit 防御性限制异常仓储返回的明细数量，保证应用层也不超过 10 条。
		candidateLimit := min(len(candidates), DailyBriefPressureItemLimit)
		// candidateIndex 是当前候选下标，仅遍历已物化切片，不产生额外查询。
		for candidateIndex := 0; candidateIndex < candidateLimit; candidateIndex++ {
			// candidate 是一条压货候选，金额单位均为分。
			candidate := candidates[candidateIndex]
			// advice 是复用统一压货规则得到的建议；ok 为 false 时该候选未真正超阈值。
			advice, ok := BuildPressureAdvice(nowUnix, candidate.ListedAtUnix, candidate.ExpectedPriceCents, candidate.FloorPriceCents, thresholdDays)
			if !ok {
				continue
			}
			metrics.PressureItems = append(metrics.PressureItems, BriefPressureItem{
				PurchaseID: candidate.PurchaseID, Title: clipVisionRunes(strings.TrimSpace(candidate.Title), 80),
				PressureDays: advice.PressureDays, ThresholdDays: advice.ThresholdDays, OverDays: advice.OverDays,
				ExpectedPriceCents: advice.ExpectedPriceCents, FloorPriceCents: advice.FloorPriceCents,
				SuggestedPriceCents: advice.SuggestedPriceCents, ActualDropCents: advice.ActualDropCents, Reason: advice.Reason,
			})
		}
	}
	// reconcileCount 是待核对总数；reconcileItems 是最多 10 条的核对明细。
	reconcileCount, reconcileItems, err := s.store.GetReconcileSummary(ctx, userID, DailyBriefReconcileItemLimit)
	if err != nil {
		return DailyBriefMetrics{}, err
	}
	metrics.ReconcilePendingCount = reconcileCount
	// reconcileLimit 防御性限制异常仓储返回的明细数量。
	reconcileLimit := min(len(reconcileItems), DailyBriefReconcileItemLimit)
	// reconcileIndex 是当前待核对明细下标。
	for reconcileIndex := 0; reconcileIndex < reconcileLimit; reconcileIndex++ {
		// item 保留原订单号供本人核对，只截断自由文本原因，避免长文本放大正文。
		item := reconcileItems[reconcileIndex]
		item.Reason = clipVisionRunes(item.Reason, 120)
		metrics.ReconcileItems = append(metrics.ReconcileItems, item)
	}
	// needsReview、deadLetters 分别是自动化待人工运行数与死信任务数。
	needsReview, deadLetters, err := s.store.CountAutomationIssues(ctx, userID)
	if err != nil {
		return DailyBriefMetrics{}, err
	}
	metrics.AutomationNeedsReviewCount, metrics.AutomationDeadLetterCount = needsReview, deadLetters
	// total、enabled、disabled 是账号非敏感基础计数；enabledCookieIDs 只含启用账号标识，不读取凭证内容。
	total, enabled, disabled, enabledCookieIDs, err := s.store.GetAccountHealthBase(ctx, userID)
	if err != nil {
		return DailyBriefMetrics{}, err
	}
	metrics.Accounts = BriefAccountHealth{AccountTotal: total, AccountEnabled: enabled, AccountDisabled: disabled}
	if s.runtimeStates == nil {
		metrics.Accounts.RuntimeNote = "账号运行时端口未装配，未读取实时在线状态"
		return metrics, nil
	}
	// states 是账号标识到运行时状态的快照；运行时读取失败只降级说明，不拖垮整份简报。
	states, runtimeErr := s.runtimeStates(ctx)
	if runtimeErr != nil {
		metrics.Accounts.RuntimeNote = "账号运行时状态读取失败，未计入在线与失效统计"
		return metrics, nil
	}
	metrics.Accounts.RuntimeAvailable = true
	// cookieID 是当前启用账号标识，仅用于在内存状态映射中查找状态。
	for _, cookieID := range enabledCookieIDs {
		switch states[cookieID] {
		case "online":
			metrics.Accounts.AccountOnline++
		case "auth_expired":
			metrics.Accounts.AccountAuthExpired++
		default:
			metrics.Accounts.AccountRuntimeOther++
		}
	}
	return metrics, nil
}

// briefComposeWindow 将销售、实际退货与 AI 用量聚合为一个窗口的 16 项冻结指标。
// sales 是未退货销售聚合；lossCents、lossRows、returnedSales 是实际退货口径；usage 是窗口 AI 用量。
func briefComposeWindow(sales BriefSalesAggregate, lossCents, lossRows, returnedSales int64, usage BriefAIUsageAggregate) BriefWindowMetrics {
	return BriefWindowMetrics{
		SaleCount: sales.SaleCount, GrossCents: sales.GrossCents, PlatformFeeCents: sales.PlatformFeeCents,
		ExpectedReturnLossCents: sales.ExpectedReturnLossCents,
		EstimatedNetCents:       sales.GrossCents - sales.PlatformFeeCents - sales.ExpectedReturnLossCents,
		WindowReturnCount:       lossRows, WindowReturnLossCents: lossCents,
		ActualNetCents:    sales.GrossCents - sales.PlatformFeeCents - lossCents,
		ReturnedSaleCount: returnedSales, UnknownCostSales: sales.UnknownCostSales,
		ResaleCalls: usage.ResaleCalls, ResaleFailedCalls: usage.ResaleFailedCalls, ResaleTotalTokens: usage.ResaleTotalTokens,
		AccountCalls: usage.AccountCalls, AccountFailedCalls: usage.AccountFailedCalls, AccountTotalTokens: usage.AccountTotalTokens,
	}
}
