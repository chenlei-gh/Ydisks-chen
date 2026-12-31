package resale

import (
	"context"
	"sync"
)

// fakeBriefNowUnix 是所有简报测试统一注入的固定 Unix 秒，避免真实时钟造成边界抖动。
const fakeBriefNowUnix int64 = 1780000000

// fakeBriefEvents 串行记录跨仓储与通知端口的关键事件，用于验证严格调用顺序。
type fakeBriefEvents struct {
	// mu 保护事件切片，支持并发互斥测试中的安全读取。
	mu sync.Mutex
	// values 按实际发生顺序保存受控事件名，不记录正文或错误原文。
	values []string
}

// add 追加一个受控事件名，name 仅用于标识调用阶段。
func (f *fakeBriefEvents) add(name string) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.values = append(f.values, name)
}

// snapshot 返回事件序列副本，避免测试断言与后续写入共享底层切片。
func (f *fakeBriefEvents) snapshot() []string {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.values...)
}

// fakeBriefReturnAggregate 是测试仓储中一个窗口的退货聚合返回值。
type fakeBriefReturnAggregate struct {
	// lossCents 是窗口实际退货损失，单位分。
	lossCents int64
	// lossRows 是窗口退货记录行数。
	lossRows int64
	// returnedSales 是窗口内当前已标记退货的成交数。
	returnedSales int64
}

// fakeBriefClaimResult 可覆盖一次定时认领的返回行、认领标志与错误。
type fakeBriefClaimResult struct {
	// run 是认领成功时返回的 running 行。
	run DailyBriefRun
	// claimed 表示是否实际取得认领。
	claimed bool
	// err 模拟认领接口错误。
	err error
}

// fakeBriefStore 是并发安全的内存简报仓储，默认返回空聚合和非 nil 明细。
type fakeBriefStore struct {
	// mu 保护所有可变调用计数、错误注入与配置字段。
	mu sync.Mutex
	// settings 按用户保存简报设置。
	settings map[int64]DailyBriefSettings
	// settingsErr 按用户注入设置读取错误。
	settingsErr map[int64]error
	// savedSettings 记录成功保存的设置参数。
	savedSettings []DailyBriefSettings
	// enabledUserIDs 是定时扫描返回的启用用户列表。
	enabledUserIDs []int64
	// enabledListErr 模拟启用用户列表读取失败。
	enabledListErr error
	// enabledListCalls 记录后台或手动扫描读取启用列表的次数。
	enabledListCalls int
	// scanSignal 在首次列表查询后关闭，用于确认启动即扫描。
	scanSignal chan struct{}
	// scanSignalOnce 防止多次扫描重复关闭通知 channel。
	scanSignalOnce sync.Once
	// events 是可选的跨端口事件记录器。
	events *fakeBriefEvents
	// salesByStart 按窗口起点保存销售聚合。
	salesByStart map[int64]BriefSalesAggregate
	// returnsByStart 按窗口起点保存退货聚合。
	returnsByStart map[int64]fakeBriefReturnAggregate
	// usageByStart 按窗口起点保存 AI 用量聚合。
	usageByStart map[int64]BriefAIUsageAggregate
	// salesErr 模拟指标读取错误。
	salesErr error
	// salesStarted 在首次销售聚合阻塞前关闭。
	salesStarted chan struct{}
	// salesRelease 由测试关闭以释放销售聚合阻塞。
	salesRelease chan struct{}
	// salesBlockOnce 保证只发送一次阻塞开始信号。
	salesBlockOnce sync.Once
	// pressureCount 与 pressureRows 是压货总数和候选明细。
	pressureCount int64
	pressureRows  []PressureCandidateRow
	// pressureCalls 记录压货候选查询次数。
	pressureCalls int
	// pressureThreshold 记录最近一次压货阈值。
	pressureThreshold int
	// reconcileCount 与 reconcileRows 是待核对总数和明细。
	reconcileCount int64
	reconcileRows  []BriefReconcileItem
	// needsReview 与 deadLetters 是自动化待人工和死信计数。
	needsReview, deadLetters int64
	// taggedCount 是意向会话聚合计数。
	taggedCount int64
	// accountTotal、accountEnabled、accountDisabled 是账号基础健康计数。
	accountTotal, accountEnabled, accountDisabled int64
	// enabledCookieIDs 是启用账号标识列表。
	enabledCookieIDs []string
	// runs 是历史运行查询返回值。
	runs []DailyBriefRun
	// createErr 模拟手动 running 行创建失败。
	createErr error
	// createdRuns 保存手动创建调用收到的草稿。
	createdRuns []DailyBriefRun
	// claimResult 非 nil 时覆盖定时认领默认成功行为。
	claimResult *fakeBriefClaimResult
	// claimCalls 记录定时认领调用次数。
	claimCalls int
	// lastRunKey 记录最近一次定时认领键。
	lastRunKey string
	// completeErr 模拟所有运行共用的完成状态落库失败。
	completeErr error
	// completeErrByRun 按运行主键注入完成状态落库失败，支持单用户失败后继续扫描。
	completeErrByRun map[int64]error
	// afterComplete 在完成落库调用后执行测试钩子，用于确定性触发整轮扫描取消。
	afterComplete func()
	// completeCalls 记录完成状态落库次数。
	completeCalls int
	// updateNotificationErr 模拟通知结果回写失败。
	updateNotificationErr error
	// failErr 模拟失败状态写入自身失败。
	failErr error
	// failKinds 记录 FailBriefRun 收到的受控错误分类。
	failKinds []string
	// failContextErrs 记录失败写入上下文在进入仓储时的 Err 值。
	failContextErrs []error
	// failDeadlines 记录每次失败写入上下文是否带 deadline。
	failDeadlines []bool
}

// newFakeBriefStore 创建默认空仓储，settings 显式初始化为空 map 便于按用户注入。
func newFakeBriefStore() *fakeBriefStore {
	return &fakeBriefStore{settings: map[int64]DailyBriefSettings{}, settingsErr: map[int64]error{}}
}

// GetDailyBriefSettings 返回指定用户的设置；未配置时返回零值以测试默认回退。
func (f *fakeBriefStore) GetDailyBriefSettings(_ context.Context, userID int64) (DailyBriefSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// err 是该用户的设置读取错误注入。
	err := f.settingsErr[userID]
	if err != nil {
		return DailyBriefSettings{}, err
	}
	return f.settings[userID], nil
}

// SaveDailyBriefSettings 记录归一后的设置写库参数。
func (f *fakeBriefStore) SaveDailyBriefSettings(_ context.Context, userID int64, settings DailyBriefSettings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settings[userID] = settings
	f.savedSettings = append(f.savedSettings, settings)
	return nil
}

// ClaimScheduledBriefRun 返回默认或显式配置的定时认领结果并记录运行键。
func (f *fakeBriefStore) ClaimScheduledBriefRun(_ context.Context, userID int64, runKey, runDate string, nowUnix int64) (DailyBriefRun, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.claimCalls++
	f.lastRunKey = runKey
	if f.claimResult != nil {
		return f.claimResult.run, f.claimResult.claimed, f.claimResult.err
	}
	// run 是默认成功认领的 running 行，主键由用户标识派生便于断言。
	run := DailyBriefRun{ID: userID + 1000, UserID: userID, RunKey: runKey, RunDate: runDate, TriggerSource: BriefTriggerScheduled, Status: BriefRunStatusRunning, AttemptCount: 1, StartedAtUnix: nowUnix}
	return run, true, nil
}

// CreateManualBriefRun 保存草稿并返回带主键的 running 行。
func (f *fakeBriefStore) CreateManualBriefRun(_ context.Context, run DailyBriefRun) (DailyBriefRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return DailyBriefRun{}, f.createErr
	}
	run.ID = int64(len(f.createdRuns) + 1)
	f.createdRuns = append(f.createdRuns, run)
	return run, nil
}

// CompleteBriefRun 记录 complete 事件并可注入完成落库错误。
func (f *fakeBriefStore) CompleteBriefRun(_ context.Context, runID int64, _, _, _, _, _ string, _, _, _, _, _ int64) error {
	f.mu.Lock()
	f.completeCalls++
	f.mu.Unlock()
	f.events.add("complete")
	if f.afterComplete != nil {
		f.afterComplete()
	}
	// err 优先使用当前运行主键的独立故障注入，未配置时回退到全局故障。
	err := f.completeErrByRun[runID]
	if err == nil {
		err = f.completeErr
	}
	return err
}

// UpdateBriefRunNotification 记录 updateNotify 事件并可注入通知回写错误。
func (f *fakeBriefStore) UpdateBriefRunNotification(_ context.Context, _ int64, _ int64, _ bool, _ int64) error {
	f.events.add("updateNotify")
	return f.updateNotificationErr
}

// FailBriefRun 捕获独立失败写入上下文的有效期限与受控错误分类。
func (f *fakeBriefStore) FailBriefRun(ctx context.Context, _ int64, errorKind string, _ int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failKinds = append(f.failKinds, errorKind)
	f.failContextErrs = append(f.failContextErrs, ctx.Err())
	// _, hasDeadline 只记录是否设置失败写入期限，不比较真实时钟。
	_, hasDeadline := ctx.Deadline()
	f.failDeadlines = append(f.failDeadlines, hasDeadline)
	return f.failErr
}

// ListBriefRuns 返回历史运行切片的非 nil 副本。
func (f *fakeBriefStore) ListBriefRuns(_ context.Context, _ int64, _ int) ([]DailyBriefRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.runs == nil {
		return []DailyBriefRun{}, nil
	}
	return append([]DailyBriefRun{}, f.runs...), nil
}

// ListDailyBriefEnabledUserIDs 返回启用用户副本并发送首次扫描完成信号。
func (f *fakeBriefStore) ListDailyBriefEnabledUserIDs(_ context.Context, _ int) ([]int64, error) {
	f.mu.Lock()
	f.enabledListCalls++
	f.mu.Unlock()
	if f.scanSignal != nil {
		f.scanSignalOnce.Do(func() {
			close(f.scanSignal)
		})
	}
	return append([]int64(nil), f.enabledUserIDs...), f.enabledListErr
}

// GetWindowSalesAggregate 支持窗口聚合、故障注入与可控阻塞，阻塞期间不持有仓储锁。
func (f *fakeBriefStore) GetWindowSalesAggregate(_ context.Context, _ int64, startUnix, _ int64, _ int64, _, _ int) (BriefSalesAggregate, error) {
	f.mu.Lock()
	// result 是按窗口起点配置的聚合，未配置时为零值。
	result := f.salesByStart[startUnix]
	f.mu.Unlock()
	if f.salesStarted != nil && f.salesRelease != nil {
		f.salesBlockOnce.Do(func() {
			close(f.salesStarted)
			<-f.salesRelease
		})
	}
	return result, f.salesErr
}

// GetWindowReturnAggregate 返回按窗口起点配置的退货聚合。
func (f *fakeBriefStore) GetWindowReturnAggregate(_ context.Context, _ int64, startUnix, _ int64) (int64, int64, int64, error) {
	// result 是该窗口的实际退货聚合。
	result := f.returnsByStart[startUnix]
	return result.lossCents, result.lossRows, result.returnedSales, nil
}

// ListPressurePurchaseCandidates 返回候选副本并记录阈值与调用次数。
func (f *fakeBriefStore) ListPressurePurchaseCandidates(_ context.Context, _ int64, _ int64, thresholdDays, _ int) (int64, []PressureCandidateRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pressureCalls++
	f.pressureThreshold = thresholdDays
	return f.pressureCount, append([]PressureCandidateRow(nil), f.pressureRows...), nil
}

// GetReconcileSummary 返回待核对总数与明细副本。
func (f *fakeBriefStore) GetReconcileSummary(_ context.Context, _ int64, _ int) (int64, []BriefReconcileItem, error) {
	return f.reconcileCount, append([]BriefReconcileItem(nil), f.reconcileRows...), nil
}

// CountAutomationIssues 返回待人工运行数与死信任务数。
func (f *fakeBriefStore) CountAutomationIssues(_ context.Context, _ int64) (int64, int64, error) {
	return f.needsReview, f.deadLetters, nil
}

// GetAIUsageSummary 返回按窗口起点配置的 AI 用量聚合。
func (f *fakeBriefStore) GetAIUsageSummary(_ context.Context, _ int64, startUnix, _, _ int64) (BriefAIUsageAggregate, error) {
	return f.usageByStart[startUnix], nil
}

// CountTaggedConversations 返回昨日窗口意向会话计数。
func (f *fakeBriefStore) CountTaggedConversations(_ context.Context, _ int64, _, _ int64) (int64, error) {
	return f.taggedCount, nil
}

// GetAccountHealthBase 返回非敏感账号计数与启用账号标识副本。
func (f *fakeBriefStore) GetAccountHealthBase(_ context.Context, _ int64) (int64, int64, int64, []string, error) {
	return f.accountTotal, f.accountEnabled, f.accountDisabled, append([]string(nil), f.enabledCookieIDs...), nil
}

// fakeBriefCosts 是内存成本参数仓储，未配置用户返回标准 not found 哨兵。
type fakeBriefCosts struct {
	// settings 按用户保存成本参数。
	settings map[int64]CostSettings
	// err 模拟成本读取失败。
	err error
}

// GetCostSettings 返回用户成本参数或标准未配置错误。
func (f *fakeBriefCosts) GetCostSettings(_ context.Context, userID int64) (CostSettings, error) {
	if f.err != nil {
		return CostSettings{}, f.err
	}
	// settings、ok 保存用户参数与是否已配置。
	settings, ok := f.settings[userID]
	if !ok {
		return CostSettings{}, ErrCostSettingsNotFound
	}
	return settings, nil
}

// UpsertCostSettings 满足成本仓储接口，测试服务不会调用该写方法。
func (f *fakeBriefCosts) UpsertCostSettings(_ context.Context, settings CostSettings) error {
	if f.settings == nil {
		f.settings = map[int64]CostSettings{}
	}
	f.settings[settings.UserID] = settings
	return nil
}

// fakeBriefTextAI 记录点评调用次数与提示词，返回预设文本或错误。
type fakeBriefTextAI struct {
	// mu 保护调用计数与提示词快照。
	mu sync.Mutex
	// text 是模型候选输出。
	text string
	// err 模拟模型调用失败，正文不得扩散到 AINote。
	err error
	// calls 记录模型端口实际调用次数。
	calls int
	// prompt 保存最近一次提示词供敏感信息断言。
	prompt BriefCommentaryPrompt
}

// GenerateBriefCommentary 返回预设点评并保存聚合提示词。
func (f *fakeBriefTextAI) GenerateBriefCommentary(_ context.Context, _ int64, prompt BriefCommentaryPrompt) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.prompt = prompt
	return f.text, f.err
}

// fakeBriefNotifier 记录通知事件并返回预设渠道数或错误。
type fakeBriefNotifier struct {
	// events 与仓储共享事件序列。
	events *fakeBriefEvents
	// channels 是成功通知渠道数。
	channels int
	// err 模拟通知端口失败。
	err error
	// calls 记录通知调用次数。
	calls int
}

// NotifyDailyBrief 记录 notify 事件并返回预设投递结果。
func (f *fakeBriefNotifier) NotifyDailyBrief(_ context.Context, _ int64, _, _, _ string) (int, error) {
	f.calls++
	f.events.add("notify")
	return f.channels, f.err
}

// fakeAdvStore 是进阶模型只读仓储，保存各明细窗口与调用计数。
type fakeAdvStore struct {
	// unreturnedSales 是 30 单门槛计数。
	unreturnedSales int64
	// countErr 模拟门槛计数读取失败。
	countErr error
	// kmRows 是 KM 流动性观测。
	kmRows []LiquidityRow
	// concessionRows 是品类让幅样本。
	concessionRows []CategorySaleSample
	// totalAllSales 是全部成交行数。
	totalAllSales int64
	// profitRows 是利润样本。
	profitRows []SoldProfitSample
	// listedRows 是在售候选。
	listedRows []ListedCandidateRow
	// totalListed 是全部在售候选数。
	totalListed int64
	// liquidityCalls、concessionCalls、profitCalls、listedCalls 分别记录四个明细接口调用次数。
	liquidityCalls, concessionCalls, profitCalls, listedCalls int
	// denoiseTotal 是去噪批次精确总数。
	denoiseTotal int64
	// denoiseRows 是旧到新的去噪批次窗口。
	denoiseRows []DenoiseBatchPoint
	// denoiseErr 模拟去噪序列读取错误。
	denoiseErr error
	// denoiseCalls 记录去噪查询次数。
	denoiseCalls int
	// lastKeyword 记录最近一次规范化关键词。
	lastKeyword string
}

// CountUnreturnedSales 返回未退货成交门槛计数。
func (f *fakeAdvStore) CountUnreturnedSales(_ context.Context, _ int64) (int64, error) {
	return f.unreturnedSales, f.countErr
}

// ListLiquidityObservations 返回 KM 观测副本并记录解锁后的明细读取。
func (f *fakeAdvStore) ListLiquidityObservations(_ context.Context, _ int64, _ int64) ([]LiquidityRow, error) {
	f.liquidityCalls++
	return append([]LiquidityRow(nil), f.kmRows...), nil
}

// ListCategoryConcessionSamples 返回让幅样本副本与全部成交总数。
func (f *fakeAdvStore) ListCategoryConcessionSamples(_ context.Context, _ int64, _ int) ([]CategorySaleSample, int64, error) {
	f.concessionCalls++
	return append([]CategorySaleSample(nil), f.concessionRows...), f.totalAllSales, nil
}

// ListSoldProfitSamples 返回利润样本副本。
func (f *fakeAdvStore) ListSoldProfitSamples(_ context.Context, _ int64, _ int) ([]SoldProfitSample, error) {
	f.profitCalls++
	return append([]SoldProfitSample(nil), f.profitRows...), nil
}

// ListListedCandidatesForMVT 返回在售候选副本与全部在售总数。
func (f *fakeAdvStore) ListListedCandidatesForMVT(_ context.Context, _ int64, _ int64, _ int) ([]ListedCandidateRow, int64, error) {
	f.listedCalls++
	return append([]ListedCandidateRow(nil), f.listedRows...), f.totalListed, nil
}

// GetDenoiseBatchSeries 返回去噪窗口副本并记录规范化关键词。
func (f *fakeAdvStore) GetDenoiseBatchSeries(_ context.Context, _ int64, keyword string) (int64, []DenoiseBatchPoint, error) {
	f.denoiseCalls++
	f.lastKeyword = keyword
	return f.denoiseTotal, append([]DenoiseBatchPoint(nil), f.denoiseRows...), f.denoiseErr
}
