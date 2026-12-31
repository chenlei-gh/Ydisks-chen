package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

// briefNewTestService 构造全部使用固定时钟与内存端口的简报服务，失败时立即终止当前测试。
func briefNewTestService(t *testing.T, store *fakeBriefStore, costs *fakeBriefCosts, textAI DailyBriefTextAI, notifier DailyBriefNotifier, runtimeStates RuntimeStatesFunc) *DailyBriefService {
	t.Helper()
	// service 是注入固定业务时刻后的服务；err 只表示测试依赖装配是否合法。
	service, err := NewDailyBriefService(store, costs, textAI, notifier, runtimeStates, func() int64 { return fakeBriefNowUnix })
	if err != nil {
		t.Fatalf("构造简报服务失败: %v", err)
	}
	return service
}

// briefAssertValidation 断言服务输入校验失败使用统一的 ValidationError 类型。
func briefAssertValidation(t *testing.T, err error) {
	t.Helper()
	// validationErr 接收错误链中的输入校验类型，避免仅依赖文案判断。
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("应返回 *ValidationError，实际为 %T: %v", err, err)
	}
}

// TestDailyBriefSettingsAndRunsValidation 验证脏时间回退、精确时间校验、归一写库与历史上限。
func TestDailyBriefSettingsAndRunsValidation(t *testing.T) {
	// store 预置一个非法持久化时间，读取时应保留开关并回退默认时间。
	store := newFakeBriefStore()
	store.settings[1] = DailyBriefSettings{Enabled: true, Time: "25:99"}
	// service 只依赖设置与历史端口，成本端口不参与本用例。
	service := briefNewTestService(t, store, &fakeBriefCosts{}, nil, nil, nil)
	// settings 是脏时间归一后的读取结果。
	settings, err := service.GetDailyBriefSettings(context.Background(), 1)
	if err != nil || !settings.Enabled || settings.Time != DailyBriefDefaultTime {
		t.Fatalf("非法库时间应回退默认: settings=%+v err=%v", settings, err)
	}
	// emptySettings 验证空设置同时回退为关闭与默认时间。
	emptySettings, err := service.GetDailyBriefSettings(context.Background(), 2)
	if err != nil || emptySettings.Enabled || emptySettings.Time != DailyBriefDefaultTime {
		t.Fatalf("空设置默认回退错误: settings=%+v err=%v", emptySettings, err)
	}
	_, err = service.GetDailyBriefSettings(context.Background(), 0)
	briefAssertValidation(t, err)
	// normalized 保存去除首尾空白后的合法设置。
	normalized, err := service.UpdateDailyBriefSettings(context.Background(), 1, DailyBriefSettings{Enabled: true, Time: " 08:05 "})
	if err != nil || normalized.Time != "08:05" || len(store.savedSettings) != 1 || store.savedSettings[0] != normalized {
		t.Fatalf("合法时间归一或写库错误: settings=%+v saved=%+v err=%v", normalized, store.savedSettings, err)
	}
	// invalidTimes 覆盖小时越界、非两位小时和分钟越界，全部不得写库。
	invalidTimes := []string{"24:00", "9:00", "12:60"}
	// invalidTime 是当前非法目标时间。
	for _, invalidTime := range invalidTimes {
		_, err = service.UpdateDailyBriefSettings(context.Background(), 1, DailyBriefSettings{Time: invalidTime})
		briefAssertValidation(t, err)
		if err.Error() != "简报时间须为 HH:MM 格式（00:00-23:59）" {
			t.Fatalf("时间校验文案错误: %s", err)
		}
	}
	if len(store.savedSettings) != 1 {
		t.Fatalf("非法时间不得写库: %d", len(store.savedSettings))
	}
	// runs 验证合法空历史仍返回非 nil 切片。
	runs, err := service.ListDailyBriefRuns(context.Background(), 1, DailyBriefRunsDefaultLimit)
	if err != nil || runs == nil || len(runs) != 0 {
		t.Fatalf("空历史应返回非 nil 空切片: runs=%#v err=%v", runs, err)
	}
	// invalidLimits 覆盖历史条数上下界之外的输入。
	invalidLimits := []int{0, DailyBriefRunsMaxLimit + 1}
	// invalidLimit 是当前非法历史条数。
	for _, invalidLimit := range invalidLimits {
		_, err = service.ListDailyBriefRuns(context.Background(), 1, invalidLimit)
		briefAssertValidation(t, err)
	}
	_, err = service.ListDailyBriefRuns(context.Background(), -1, 1)
	briefAssertValidation(t, err)
}

// TestPreviewDailyBriefIsReadOnly 验证预览只生成内存视图，不写台账、不通知且不增加尝试次数。
func TestPreviewDailyBriefIsReadOnly(t *testing.T) {
	// events 捕获任何意外完成或通知回写事件。
	events := &fakeBriefEvents{}
	// store 与 notifier 共享事件序列，便于发现预览副作用。
	store := newFakeBriefStore()
	store.events = events
	// notifier 记录预览是否误发通知。
	notifier := &fakeBriefNotifier{events: events, channels: 1}
	// ai 返回合法点评，用于检查预览正文来源。
	ai := &fakeBriefTextAI{text: "关注周转并复核成本。"}
	// service 是完整装配的预览服务。
	service := briefNewTestService(t, store, &fakeBriefCosts{}, ai, notifier, nil)
	// result 是不落库的预览结果。
	result, err := service.PreviewDailyBrief(context.Background(), 7, true)
	if err != nil {
		t.Fatalf("预览失败: %v", err)
	}
	if result.Run.ID != 0 || result.Run.RunKey != "preview" || result.Run.Status != "preview" || result.Run.AttemptCount != 0 {
		t.Fatalf("预览运行字段错误: %+v", result.Run)
	}
	if result.Run.TextSource != BriefTextSourceAI || result.Run.Title == "" || result.Run.Body == "" || result.Run.MetricsJSON == "" {
		t.Fatalf("预览正文或指标快照缺失: %+v", result.Run)
	}
	if result.Run.StartedAtUnix != fakeBriefNowUnix || result.Run.FinishedAtUnix != fakeBriefNowUnix || result.Run.CreatedAtUnix != fakeBriefNowUnix {
		t.Fatalf("预览时间未使用固定时钟: %+v", result.Run)
	}
	if len(store.createdRuns) != 0 || store.completeCalls != 0 || notifier.calls != 0 || len(events.snapshot()) != 0 {
		t.Fatalf("预览不得写库或通知: created=%d complete=%d notify=%d events=%v", len(store.createdRuns), store.completeCalls, notifier.calls, events.snapshot())
	}
}

// TestSendDailyBriefUsesIndependentRandomRunKeys 验证同日手动发送使用独立 128 位十六进制运行键。
func TestSendDailyBriefUsesIndependentRandomRunKeys(t *testing.T) {
	// store 保存两次手动创建草稿，便于比较运行键。
	store := newFakeBriefStore()
	// service 不装配 AI 与通知，聚焦运行键和台账生命周期。
	service := briefNewTestService(t, store, &fakeBriefCosts{}, nil, nil, nil)
	// first 与 second 是同用户连续两次手动发送结果。
	first, err := service.SendDailyBrief(context.Background(), 1)
	if err != nil {
		t.Fatalf("第一次手动发送失败: %v", err)
	}
	// second 与 err 是第二次手动发送的结果及可能的台账或执行错误。
	second, err := service.SendDailyBrief(context.Background(), 1)
	if err != nil {
		t.Fatalf("第二次手动发送失败: %v", err)
	}
	if first.Run.Status != BriefRunStatusSucceeded || second.Run.Status != BriefRunStatusSucceeded {
		t.Fatalf("手动发送应成功: first=%s second=%s", first.Run.Status, second.Run.Status)
	}
	if len(store.createdRuns) != 2 {
		t.Fatalf("每次手动发送均应创建 running 行: %d", len(store.createdRuns))
	}
	// firstKey 与 secondKey 是两次不可复用的通知幂等键。
	firstKey, secondKey := store.createdRuns[0].RunKey, store.createdRuns[1].RunKey
	if firstKey == secondKey || !strings.HasPrefix(firstKey, DailyBriefManualRunKeyPrefix) || !strings.HasPrefix(secondKey, DailyBriefManualRunKeyPrefix) {
		t.Fatalf("手动运行键应独立且带 manual 前缀: %q %q", firstKey, secondKey)
	}
	if len(firstKey) != len(DailyBriefManualRunKeyPrefix)+32 || len(secondKey) != len(DailyBriefManualRunKeyPrefix)+32 {
		t.Fatalf("手动运行键应包含 16 字节随机数的 hex: %q %q", firstKey, secondKey)
	}
	if store.createdRuns[0].AttemptCount != 1 || store.createdRuns[0].Status != BriefRunStatusRunning {
		t.Fatalf("创建草稿必须为首次 running: %+v", store.createdRuns[0])
	}
}

// TestDailyBriefCompletionPrecedesNotificationAndNeverRegresses 验证严格顺序以及通知各失败分支不改写成功状态。
func TestDailyBriefCompletionPrecedesNotificationAndNeverRegresses(t *testing.T) {
	// cases 覆盖正常投递、零渠道、通知失败和通知回写失败。
	cases := []struct {
		// name 是子测试名称。
		name string
		// channels 是通知端口返回的成功渠道数。
		channels int
		// notifyErr 是通知端口故障。
		notifyErr error
		// updateErr 是通知结果回写故障。
		updateErr error
		// wantNotified 是内存运行视图应有的通知标志。
		wantNotified bool
		// wantChannels 是内存运行视图应保留的渠道数。
		wantChannels int64
	}{
		{name: "正常投递", channels: 2, wantNotified: true, wantChannels: 2},
		{name: "零渠道", channels: 0, wantNotified: false, wantChannels: 0},
		{name: "通知失败", channels: 3, notifyErr: errors.New("notify-secret"), wantNotified: false, wantChannels: 0},
		{name: "通知回写失败", channels: 2, updateErr: errors.New("update-secret"), wantNotified: true, wantChannels: 2},
	}
	// testCase 是当前通知结果组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// events 记录 complete、notify、updateNotify 的真实先后顺序。
			events := &fakeBriefEvents{}
			// store 注入当前通知回写结果。
			store := newFakeBriefStore()
			store.events = events
			store.updateNotificationErr = testCase.updateErr
			// notifier 注入当前渠道数与通知故障。
			notifier := &fakeBriefNotifier{events: events, channels: testCase.channels, err: testCase.notifyErr}
			// service 是执行完整手动流程的服务。
			service := briefNewTestService(t, store, &fakeBriefCosts{}, nil, notifier, nil)
			// result 是通知结束后返回的成功内存视图。
			result, err := service.SendDailyBrief(context.Background(), 1)
			if err != nil {
				t.Fatalf("通知侧故障不得使简报失败: %v", err)
			}
			if result.Run.Status != BriefRunStatusSucceeded || result.Run.Notified != testCase.wantNotified || result.Run.ChannelCount != testCase.wantChannels {
				t.Fatalf("成功状态或通知内存视图错误: %+v", result.Run)
			}
			// gotEvents 必须严格为完成落库、通知、通知回写。
			gotEvents := events.snapshot()
			if len(gotEvents) != 3 || gotEvents[0] != "complete" || gotEvents[1] != "notify" || gotEvents[2] != "updateNotify" {
				t.Fatalf("完成与通知顺序错误: %v", gotEvents)
			}
			if len(store.failKinds) != 0 {
				t.Fatalf("通知故障不得写 failed: %v", store.failKinds)
			}
		})
	}
}

// TestDailyBriefFailureKindsUseDetachedDeadlineContext 验证失败写入脱离原取消并只记录闭集分类。
func TestDailyBriefFailureKindsUseDetachedDeadlineContext(t *testing.T) {
	// cases 覆盖指标取消、指标超时与完成落库普通存储故障。
	cases := []struct {
		// name 是子测试名称。
		name string
		// salesErr 是销售聚合返回的上下文故障。
		salesErr error
		// completeErr 是完成落库返回的普通故障。
		completeErr error
		// wantKind 是 FailBriefRun 应收到的受控分类。
		wantKind string
		// wantErr 是执行方应原样返回的错误哨兵。
		wantErr error
	}{
		{name: "指标取消", salesErr: context.Canceled, wantKind: "canceled", wantErr: context.Canceled},
		{name: "指标超时", salesErr: context.DeadlineExceeded, wantKind: "timeout", wantErr: context.DeadlineExceeded},
		{name: "完成落库失败", completeErr: errors.New("database-secret"), wantKind: "store_error", wantErr: errors.New("database-secret")},
	}
	// testCase 是当前失败阶段与分类组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// store 注入指标或完成阶段故障。
			store := newFakeBriefStore()
			store.salesErr = testCase.salesErr
			store.completeErr = testCase.completeErr
			// service 不装配通知，确保失败路径没有额外副作用。
			service := briefNewTestService(t, store, &fakeBriefCosts{}, nil, nil, nil)
			// ctx 在进入执行前已经取消，用于证明失败写入使用 WithoutCancel。
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			// run 是一条已持久化 running 行。
			run := DailyBriefRun{ID: 88, UserID: 1, Status: BriefRunStatusRunning}
			// err 是必须保留的原始执行错误。
			_, err := service.executeClaimedRun(ctx, run, true, true)
			if testCase.salesErr != nil {
				if !errors.Is(err, testCase.wantErr) {
					t.Fatalf("原始上下文错误未保留: %v", err)
				}
			} else if err == nil || err.Error() != testCase.wantErr.Error() {
				t.Fatalf("完成落库原始错误未保留: %v", err)
			}
			if len(store.failKinds) != 1 || store.failKinds[0] != testCase.wantKind {
				t.Fatalf("失败分类错误: %v", store.failKinds)
			}
			if len(store.failContextErrs) != 1 || store.failContextErrs[0] != nil || len(store.failDeadlines) != 1 || !store.failDeadlines[0] {
				t.Fatalf("失败写入上下文必须有效且有 deadline: errs=%v deadlines=%v", store.failContextErrs, store.failDeadlines)
			}
			if strings.Contains(store.failKinds[0], "secret") {
				t.Fatalf("失败分类不得包含底层错误正文: %s", store.failKinds[0])
			}
		})
	}
}

// TestBuildDailyBriefMetricsUsesActualLossOnce 验证窗口公式、AI 聚合和实际退货损失不重复扣减。
func TestBuildDailyBriefMetricsUsesActualLossOnce(t *testing.T) {
	// startY、endY、start7、end7 是固定时钟对应的两个窗口边界。
	startY, endY, start7, end7, _ := DailyBriefWindows(fakeBriefNowUnix)
	// store 按窗口起点预置销售、退货和 AI 用量。
	store := newFakeBriefStore()
	store.salesByStart = map[int64]BriefSalesAggregate{
		startY: {SaleCount: 3, GrossCents: 10000, PlatformFeeCents: 500, ExpectedReturnLossCents: 300, UnknownCostSales: 2},
		start7: {SaleCount: 20, GrossCents: 70000, PlatformFeeCents: 3500, ExpectedReturnLossCents: 2100, UnknownCostSales: 4},
	}
	store.returnsByStart = map[int64]fakeBriefReturnAggregate{
		startY: {lossCents: 200, lossRows: 4, returnedSales: 2},
		start7: {lossCents: 1400, lossRows: 8, returnedSales: 5},
	}
	store.usageByStart = map[int64]BriefAIUsageAggregate{
		startY: {ResaleCalls: 2, ResaleFailedCalls: 1, ResaleTotalTokens: 100, AccountCalls: 3, AccountFailedCalls: 1, AccountTotalTokens: 200, DenoiseDegradedBatches: 9},
		start7: {ResaleCalls: 20, ResaleFailedCalls: 2, ResaleTotalTokens: 1000, AccountCalls: 30, AccountFailedCalls: 3, AccountTotalTokens: 2000, DenoiseDegradedBatches: 99},
	}
	// service 使用未配置成本的默认零值参数。
	service := briefNewTestService(t, store, &fakeBriefCosts{}, nil, nil, nil)
	// metrics 是两个窗口的完整聚合结果。
	metrics, err := service.buildMetrics(context.Background(), 1, fakeBriefNowUnix)
	if err != nil {
		t.Fatalf("指标聚合失败: %v", err)
	}
	if metrics.WindowStartUnix != startY || metrics.WindowEndUnix != endY || metrics.SevenDayStartUnix != start7 || metrics.SevenDayEndUnix != end7 {
		t.Fatalf("窗口字段错误: %+v", metrics)
	}
	if metrics.Yesterday.EstimatedNetCents != 9200 || metrics.Yesterday.ActualNetCents != 9300 || metrics.Yesterday.WindowReturnLossCents != 200 {
		t.Fatalf("昨日净利公式错误: %+v", metrics.Yesterday)
	}
	if metrics.Last7Days.EstimatedNetCents != 64400 || metrics.Last7Days.ActualNetCents != 65100 || metrics.Last7Days.WindowReturnLossCents != 1400 {
		t.Fatalf("近 7 日净利公式错误: %+v", metrics.Last7Days)
	}
	if metrics.Yesterday.ResaleCalls != 2 || metrics.Last7Days.AccountTotalTokens != 2000 || metrics.DenoiseDegradedBatches7d != 9 {
		t.Fatalf("AI 用量或去噪降级窗口选择错误: %+v", metrics)
	}
	if metrics.Yesterday.UnknownCostSales != 2 || metrics.Yesterday.ReturnedSaleCount != 2 || metrics.Last7Days.ReturnedSaleCount != 5 {
		t.Fatalf("成本未知或退货标记计数错误: %+v", metrics)
	}
}

// TestBuildDailyBriefMetricsPressureAndReconcileLimits 验证压货关闭、阈值截断、真实跳过条件与自由文本长度。
func TestBuildDailyBriefMetricsPressureAndReconcileLimits(t *testing.T) {
	t.Run("压货关闭零查询", func(t *testing.T) {
		// store 记录任何意外压货查询。
		store := newFakeBriefStore()
		// costs 的非正压货阈值表示功能关闭。
		costs := &fakeBriefCosts{settings: map[int64]CostSettings{1: {UserID: 1, PressureDays: 0}}}
		// service 是压货关闭场景服务。
		service := briefNewTestService(t, store, costs, nil, nil, nil)
		// metrics 应保留非 nil 空明细。
		metrics, err := service.buildMetrics(context.Background(), 1, fakeBriefNowUnix)
		if err != nil || metrics.PressureEnabled || metrics.PressureCount != 0 || metrics.PressureItems == nil || len(metrics.PressureItems) != 0 || store.pressureCalls != 0 {
			t.Fatalf("压货关闭分支错误: metrics=%+v calls=%d err=%v", metrics, store.pressureCalls, err)
		}
	})
	t.Run("阈值截断与无效候选跳过", func(t *testing.T) {
		// store 返回一条有效候选和两条真实 ok=false 候选。
		store := newFakeBriefStore()
		store.pressureCount = 12
		// pressureNowUnix 让十万天前的上架时间仍为正 Unix 秒，避免有效候选被误当成未上架历史行。
		pressureNowUnix := int64(100004) * secondsPerDay
		store.pressureRows = []PressureCandidateRow{
			{PurchaseID: 1, Title: strings.Repeat("长", 100), ListedAtUnix: pressureNowUnix - 100002*secondsPerDay, ExpectedPriceCents: 10000, FloorPriceCents: 8000},
			{PurchaseID: 2, ListedAtUnix: 0, ExpectedPriceCents: 10000, FloorPriceCents: 8000},
			{PurchaseID: 3, ListedAtUnix: pressureNowUnix - 100000*secondsPerDay, ExpectedPriceCents: 10000, FloorPriceCents: 8000},
		}
		// costs 的 100001 天必须截断到 100000 后再传给仓储。
		costs := &fakeBriefCosts{settings: map[int64]CostSettings{1: {UserID: 1, PressureDays: 100001}}}
		// service 是极端阈值场景服务。
		service := briefNewTestService(t, store, costs, nil, nil, nil)
		// metrics 只保留有效候选。
		metrics, err := service.buildMetrics(context.Background(), 1, pressureNowUnix)
		if err != nil {
			t.Fatalf("压货指标聚合失败: %v", err)
		}
		if !metrics.PressureEnabled || metrics.PressureThresholdDays != 100000 || store.pressureThreshold != 100000 || store.pressureCalls != 1 {
			t.Fatalf("压货阈值截断错误: metrics=%+v threshold=%d calls=%d", metrics, store.pressureThreshold, store.pressureCalls)
		}
		if metrics.PressureCount != 12 || len(metrics.PressureItems) != 1 || metrics.PressureItems[0].PurchaseID != 1 {
			t.Fatalf("ok=false 候选必须跳过: %+v", metrics.PressureItems)
		}
		if utf8.RuneCountInString(metrics.PressureItems[0].Title) != 80 {
			t.Fatalf("压货标题应截断为 80 rune: %d", utf8.RuneCountInString(metrics.PressureItems[0].Title))
		}
	})
	t.Run("对账原因截断且订单号不变", func(t *testing.T) {
		// store 注入超长自由文本原因与稳定订单号。
		store := newFakeBriefStore()
		store.reconcileRows = []BriefReconcileItem{{OrderID: "ORDER-KEEP", Reason: strings.Repeat("因", 130)}}
		// service 是对账截断场景服务。
		service := briefNewTestService(t, store, &fakeBriefCosts{}, nil, nil, nil)
		// metrics 是截断后的对账指标。
		metrics, err := service.buildMetrics(context.Background(), 1, fakeBriefNowUnix)
		if err != nil || len(metrics.ReconcileItems) != 1 {
			t.Fatalf("对账指标读取失败: items=%v err=%v", metrics.ReconcileItems, err)
		}
		if metrics.ReconcileItems[0].OrderID != "ORDER-KEEP" || utf8.RuneCountInString(metrics.ReconcileItems[0].Reason) != 120 {
			t.Fatalf("对账截断或订单号保留错误: %+v", metrics.ReconcileItems[0])
		}
	})
}

// TestBuildDailyBriefMetricsAccountRuntimeDegradation 验证运行时未装配、读取失败和正常状态映射的降级与计数恒等式。
func TestBuildDailyBriefMetricsAccountRuntimeDegradation(t *testing.T) {
	// cases 覆盖 nil 端口、错误端口与含缺失键的正常状态快照。
	cases := []struct {
		// name 是子测试名称。
		name string
		// runtimeStates 是注入的运行时状态端口。
		runtimeStates RuntimeStatesFunc
		// available 是期望运行时可用标志。
		available bool
		// note 是不可用时的精确受控说明。
		note string
		// online、expired、other 是正常状态映射计数。
		online, expired, other int64
	}{
		{name: "未装配", available: false, note: "账号运行时端口未装配，未读取实时在线状态"},
		{name: "读取失败", runtimeStates: func(context.Context) (map[string]string, error) { return nil, errors.New("runtime-secret") }, available: false, note: "账号运行时状态读取失败，未计入在线与失效统计"},
		{name: "正常映射", runtimeStates: func(context.Context) (map[string]string, error) {
			return map[string]string{"a": "online", "b": "auth_expired", "c": "starting"}, nil
		}, available: true, online: 1, expired: 1, other: 2},
	}
	// testCase 是当前运行时可用性组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// store 提供四个启用账号，其中 d 故意不在运行时 map 中。
			store := newFakeBriefStore()
			store.accountTotal, store.accountEnabled, store.accountDisabled = 5, 4, 1
			store.enabledCookieIDs = []string{"a", "b", "c", "d"}
			// service 注入当前运行时分支。
			service := briefNewTestService(t, store, &fakeBriefCosts{}, nil, nil, testCase.runtimeStates)
			// metrics 是账号健康降级或映射结果。
			metrics, err := service.buildMetrics(context.Background(), 1, fakeBriefNowUnix)
			if err != nil {
				t.Fatalf("运行时读取失败不得拖垮简报: %v", err)
			}
			// accounts 是待断言的账号健康快照。
			accounts := metrics.Accounts
			if accounts.RuntimeAvailable != testCase.available || accounts.RuntimeNote != testCase.note || accounts.AccountOnline != testCase.online || accounts.AccountAuthExpired != testCase.expired || accounts.AccountRuntimeOther != testCase.other {
				t.Fatalf("账号运行时结果错误: %+v", accounts)
			}
			if accounts.AccountTotal != accounts.AccountEnabled+accounts.AccountDisabled {
				t.Fatalf("账号基础计数恒等式被破坏: %+v", accounts)
			}
			if accounts.RuntimeAvailable && accounts.AccountEnabled != accounts.AccountOnline+accounts.AccountAuthExpired+accounts.AccountRuntimeOther {
				t.Fatalf("启用账号运行时计数恒等式被破坏: %+v", accounts)
			}
		})
	}
}
