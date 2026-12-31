package resale

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// TestDailyBriefConcurrentRunsShareOneCAS 验证预览、手动发送与定时执行共用同一互斥占用。
func TestDailyBriefConcurrentRunsShareOneCAS(t *testing.T) {
	// store 在首次销售聚合处阻塞，确保一次预览稳定持有 running。
	store := newFakeBriefStore()
	store.salesStarted = make(chan struct{})
	store.salesRelease = make(chan struct{})
	store.enabledUserIDs = []int64{1}
	store.settings[1] = DailyBriefSettings{Enabled: true, Time: "00:00"}
	// service 的所有执行路径都使用同一个 running 原子标志。
	service := briefNewTestService(t, store, &fakeBriefCosts{}, nil, nil, nil)
	// previewDone 只传递首次预览的最终结果，避免在后台 goroutine 内调用 testing。
	previewDone := make(chan error, 1)
	go func() {
		// err 是被销售聚合阻塞的首次预览结果。
		_, err := service.PreviewDailyBrief(context.Background(), 1, false)
		previewDone <- err
	}()
	select {
	case <-store.salesStarted:
	case <-time.After(2 * time.Second):
		close(store.salesRelease)
		t.Fatal("首次预览未进入受控阻塞点")
	}
	// previewConflictErr 是占用期间的第二次预览结果，应立即冲突。
	_, previewConflictErr := service.PreviewDailyBrief(context.Background(), 1, false)
	// sendConflictErr 是占用期间的手动发送结果，应在创建台账前冲突。
	_, sendConflictErr := service.SendDailyBrief(context.Background(), 1)
	// scanSummary 与 scanErr 验证定时用户到点但 CAS 冲突时只计跳过且不认领。
	scanSummary, scanErr := service.RunScheduledScan(context.Background())
	close(store.salesRelease)
	// originalPreviewErr 是释放阻塞后的首次预览结果。
	originalPreviewErr := <-previewDone
	if !errors.Is(previewConflictErr, ErrDailyBriefRunInProgress) || !errors.Is(sendConflictErr, ErrDailyBriefRunInProgress) {
		t.Fatalf("预览与手动发送必须共享 CAS: preview=%v send=%v", previewConflictErr, sendConflictErr)
	}
	if scanErr != nil || scanSummary.ScannedUsers != 1 || scanSummary.SkippedRuns != 1 || scanSummary.ClaimedRuns != 0 || store.claimCalls != 0 {
		t.Fatalf("定时 CAS 冲突不得认领: summary=%+v claims=%d err=%v", scanSummary, store.claimCalls, scanErr)
	}
	if originalPreviewErr != nil {
		t.Fatalf("释放阻塞后首次预览应成功: %v", originalPreviewErr)
	}
	// err 验证互斥已经释放，后续预览可正常完成且不再阻塞。
	if _, err := service.PreviewDailyBrief(context.Background(), 1, false); err != nil {
		t.Fatalf("首次预览结束后 CAS 未释放: %v", err)
	}
}

// TestDailyBriefStartAndCloseLifecycle 验证启动幂等、未启动关闭、并发关闭与已退出后的取消上下文关闭。
func TestDailyBriefStartAndCloseLifecycle(t *testing.T) {
	// unstartedStore 与 unstartedService 验证未 Start 直接 Close 以及 nil Start 上下文。
	unstartedStore := newFakeBriefStore()
	// unstartedService 尚未启动后台循环，用于验证空生命周期状态。
	unstartedService := briefNewTestService(t, unstartedStore, &fakeBriefCosts{}, nil, nil, nil)
	// err 是未启动服务执行关闭时的生命周期错误。
	if err := unstartedService.Close(context.Background()); err != nil {
		t.Fatalf("未 Start 的 Close 应返回 nil: %v", err)
	}
	// nilCtx 是显式空 Context 变量，用于验证 Start 对空指针上下文的防御拒绝而不触发静态检查 SA1012。
	var nilCtx context.Context
	// err 是 nil 上下文启动服务应返回的参数错误。
	if err := unstartedService.Start(nilCtx); err == nil {
		t.Fatal("Start 必须拒绝 nil 上下文")
	}
	// store 在首次启用列表查询后发送扫描信号，用于确认重复 Start 只启动一个后台循环。
	store := newFakeBriefStore()
	store.scanSignal = make(chan struct{})
	// service 是正常生命周期组件。
	service := briefNewTestService(t, store, &fakeBriefCosts{}, nil, nil, nil)
	// err 是首次启动后台扫描循环的生命周期错误。
	if err := service.Start(context.Background()); err != nil {
		t.Fatalf("首次 Start 失败: %v", err)
	}
	// err 是重复启动同一服务时应为 nil 的幂等结果。
	if err := service.Start(context.Background()); err != nil {
		t.Fatalf("重复 Start 应幂等返回 nil: %v", err)
	}
	select {
	case <-store.scanSignal:
	case <-time.After(2 * time.Second):
		t.Fatal("Start 后未执行启动即扫描")
	}
	// closeWG 等待所有并发 Close 调用发起并返回。
	var closeWG sync.WaitGroup
	// closeErrors 收集六个并发关闭结果，缓冲容量避免 goroutine 阻塞。
	closeErrors := make(chan error, 6)
	// closeIndex 是并发关闭调用序号，只用于启动固定数量的 goroutine。
	for closeIndex := 0; closeIndex < 6; closeIndex++ {
		closeWG.Add(1)
		go func() {
			defer closeWG.Done()
			closeErrors <- service.Close(context.Background())
		}()
	}
	closeWG.Wait()
	close(closeErrors)
	// closeErr 是任一并发关闭结果，全部必须幂等成功。
	for closeErr := range closeErrors {
		if closeErr != nil {
			t.Fatalf("并发 Close 应全部返回 nil: %v", closeErr)
		}
	}
	if store.enabledListCalls != 1 {
		t.Fatalf("重复 Start 与 Close 不得额外线程扫描: %d", store.enabledListCalls)
	}
	// canceledCtx 已取消，但后台 done 已关闭时 Close 必须优先观察到正常退出。
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	// err 是后台已经退出后使用取消上下文关闭服务的结果。
	if err := service.Close(canceledCtx); err != nil {
		t.Fatalf("后台已退出时取消上下文不应改变 Close 结果: %v", err)
	}
	// nilService 验证 nil 接收者的防御性关闭。
	var nilService *DailyBriefService
	// err 是 nil 接收者防御性关闭的结果。
	if err := nilService.Close(context.Background()); err != nil {
		t.Fatalf("nil 服务 Close 应返回 nil: %v", err)
	}
}

// TestDailyBriefScheduledScanCountsAndContinues 验证到点边界、跳过口径、单用户失败继续及计数恒等式。
func TestDailyBriefScheduledScanCountsAndContinues(t *testing.T) {
	// scanNow 固定在东八区 09:00，目标时间 09:00 必须视为刚好到点。
	scanNow := time.Date(2026, 5, 28, 9, 0, 0, 0, dailyBriefLocation)
	// store 包含成功、未到点、设置读取失败、未启用、生成失败和后续成功六类用户。
	store := newFakeBriefStore()
	store.enabledUserIDs = []int64{1, 2, 3, 4, 5, 6}
	store.settings[1] = DailyBriefSettings{Enabled: true, Time: "09:00"}
	store.settings[2] = DailyBriefSettings{Enabled: true, Time: "10:00"}
	store.settings[4] = DailyBriefSettings{Enabled: false, Time: "09:00"}
	store.settings[5] = DailyBriefSettings{Enabled: true, Time: "09:00"}
	store.settings[6] = DailyBriefSettings{Enabled: true, Time: "08:59"}
	store.settingsErr[3] = errors.New("settings-secret")
	store.completeErrByRun = map[int64]error{1005: errors.New("complete-secret")}
	// service 使用本用例独立固定时钟，不读取真实时间。
	service := briefNewTestService(t, store, &fakeBriefCosts{}, nil, nil, nil)
	service.clockFn = func() int64 { return scanNow.Unix() }
	// summary 是整轮串行扫描计数；err 应为 nil，因为单用户失败不会终止扫描。
	summary, err := service.RunScheduledScan(context.Background())
	if err != nil {
		t.Fatalf("单用户失败不得终止整轮扫描: %v", err)
	}
	if summary.ScannedUsers != 5 || summary.ClaimedRuns != 3 || summary.SucceededRuns != 2 || summary.FailedRuns != 1 || summary.SkippedRuns != 1 {
		t.Fatalf("调度计数错误: %+v", summary)
	}
	if summary.ClaimedRuns != summary.SucceededRuns+summary.FailedRuns {
		t.Fatalf("认领计数恒等式被破坏: %+v", summary)
	}
	if store.claimCalls != 3 || store.completeCalls != 3 {
		t.Fatalf("只有三个到点且启用用户应认领: claims=%d complete=%d", store.claimCalls, store.completeCalls)
	}
	if len(store.failKinds) != 1 || store.failKinds[0] != "store_error" {
		t.Fatalf("生成落库失败必须写受控失败分类: %v", store.failKinds)
	}
	// runDate 是从固定触发时刻独立计算的东八区日期。
	_, _, _, _, runDate := DailyBriefWindows(scanNow.Unix())
	if store.lastRunKey != DailyBriefScheduledRunKeyPrefix+runDate {
		t.Fatalf("定时运行键错误: got=%s want=%s", store.lastRunKey, DailyBriefScheduledRunKeyPrefix+runDate)
	}
}

// TestDailyBriefScheduledScanSkipsUnclaimedRuns 验证未认领与认领故障都计跳过且不进入执行。
func TestDailyBriefScheduledScanSkipsUnclaimedRuns(t *testing.T) {
	// cases 覆盖仓储明确返回未认领和认领接口故障两种情形。
	cases := []struct {
		// name 是子测试名称。
		name string
		// claimErr 是认领接口故障。
		claimErr error
	}{
		{name: "当日无需执行"},
		{name: "认领读取失败", claimErr: errors.New("claim-secret")},
	}
	// testCase 是当前未认领场景。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// store 配置一个已到点用户和指定认领结果。
			store := newFakeBriefStore()
			store.enabledUserIDs = []int64{1}
			store.settings[1] = DailyBriefSettings{Enabled: true, Time: "00:00"}
			store.claimResult = &fakeBriefClaimResult{claimed: false, err: testCase.claimErr}
			// service 是未认领场景服务。
			service := briefNewTestService(t, store, &fakeBriefCosts{}, nil, nil, nil)
			// summary 是未认领扫描结果；接口故障被隔离为单用户跳过。
			summary, err := service.RunScheduledScan(context.Background())
			if err != nil || summary.ScannedUsers != 1 || summary.SkippedRuns != 1 || summary.ClaimedRuns != 0 || store.completeCalls != 0 {
				t.Fatalf("未认领不得执行: summary=%+v complete=%d err=%v", summary, store.completeCalls, err)
			}
		})
	}
}

// TestDailyBriefScheduledScanStopsOnContextCancellation 验证整轮取消立即返回部分计数且不继续下一用户。
func TestDailyBriefScheduledScanStopsOnContextCancellation(t *testing.T) {
	// scanCtx 由首次完成落库后的测试钩子取消，取消时序完全确定。
	scanCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// store 配置两个到点用户，但第二个不得在取消后被处理。
	store := newFakeBriefStore()
	store.enabledUserIDs = []int64{1, 2}
	store.settings[1] = DailyBriefSettings{Enabled: true, Time: "00:00"}
	store.settings[2] = DailyBriefSettings{Enabled: true, Time: "00:00"}
	store.afterComplete = cancel
	// service 是中途取消场景服务。
	service := briefNewTestService(t, store, &fakeBriefCosts{}, nil, nil, nil)
	// summary 保留第一位用户的部分结果；err 必须可识别为 context.Canceled。
	summary, err := service.RunScheduledScan(scanCtx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("整轮取消必须返回 ctx.Err: %v", err)
	}
	if summary.ScannedUsers != 1 || summary.ClaimedRuns != 1 || summary.FailedRuns != 1 || summary.SucceededRuns != 0 || store.claimCalls != 1 {
		t.Fatalf("取消后的部分汇总错误: summary=%+v claims=%d", summary, store.claimCalls)
	}
	if summary.ClaimedRuns != summary.SucceededRuns+summary.FailedRuns {
		t.Fatalf("取消时仍需满足认领计数恒等式: %+v", summary)
	}
}

// TestDailyBriefScheduledScanListError 验证启用用户列表失败直接返回空汇总和原始错误。
func TestDailyBriefScheduledScanListError(t *testing.T) {
	// listErr 是启用列表读取故障哨兵。
	listErr := errors.New("enabled-list-secret")
	// store 只注入列表错误，不应进入任何用户设置或认领调用。
	store := newFakeBriefStore()
	store.enabledListErr = listErr
	// service 是列表失败场景服务。
	service := briefNewTestService(t, store, &fakeBriefCosts{}, nil, nil, nil)
	// summary 在列表读取失败时必须保持全零。
	summary, err := service.RunScheduledScan(context.Background())
	if !errors.Is(err, listErr) || summary != (DailyBriefScanSummary{}) || store.claimCalls != 0 {
		t.Fatalf("列表错误处理错误: summary=%+v claims=%d err=%v", summary, store.claimCalls, err)
	}
}
