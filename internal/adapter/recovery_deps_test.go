package adapter

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	recoveryapp "xianyu-go/internal/application/recovery"
)

// TestRecoveryCoordinatorScheduleManualStates 验证手动触发的 disabled、scheduled、running 与 cooldown 反馈。
func TestRecoveryCoordinatorScheduleManualStates(t *testing.T) {
	// disabledCoord 模拟关闭开关的协调器。
	disabledCoord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{Enabled: false},
	})
	// disabledStatus 记录未启用返回的状态。
	// disabledRetry 记录未启用返回的冷却秒数。
	disabledStatus, disabledRetry := disabledCoord.ScheduleManual("acc-1")
	if disabledCoord.IsEnabled() || disabledStatus != "disabled" || disabledRetry != 0 {
		t.Fatalf("未启用协调器反馈异常: enabled=%v status=%s retry=%d", disabledCoord.IsEnabled(), disabledStatus, disabledRetry)
	}

	// gate 阻塞首个手动扫描以便观察运行中合并状态。
	gate := make(chan struct{})
	// started 通知首个扫描已进入执行函数。
	started := make(chan struct{}, 1)
	// nowUnix 通过原子整数保护测试时钟读写，避免与后台恢复 goroutine 产生竞争。
	var nowUnix atomic.Int64
	nowUnix.Store(1000)
	// coord 构造启用且冷却为 30 秒的协调器。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:  true,
			Cooldown: 30 * time.Second,
		},
		Now: func() time.Time { return time.Unix(nowUnix.Load(), 0) },
		Lookup: func(string) (RecoveryAccountInstance, bool) {
			select {
			case started <- struct{}{}:
			default:
			}
			<-gate
			return nil, false
		},
	})
	// startErr 启动协调器生命周期。
	if startErr := coord.Start(context.Background()); startErr != nil {
		t.Fatalf("启动恢复协调器失败: %v", startErr)
	}
	defer func() {
		close(gate)
		_ = coord.CloseContext(context.Background())
	}()
	if !coord.IsEnabled() {
		t.Fatal("期望启动后的协调器 IsEnabled=true")
	}

	// firstStatus 验证首次触发返回 scheduled。
	firstStatus, firstRetry := coord.ScheduleManual("acc-1")
	if firstStatus != "scheduled" || firstRetry != 0 {
		t.Fatalf("期望首次触发为 scheduled，实际 status=%s retry=%d", firstStatus, firstRetry)
	}
	<-started

	// secondStatus 验证执行期间重复触发返回 running。
	secondStatus, _ := coord.ScheduleManual("acc-1")
	if secondStatus != "running" {
		t.Fatalf("期望执行中触发为 running，实际 %s", secondStatus)
	}
	// 放行首个任务并等待 slot 状态重置完成。
	gate <- struct{}{}
	// deadline 限制等待后台 goroutine 归位的最长时间。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		coord.mu.Lock()
		// stillRunning 读取当前槽位运行状态。
		stillRunning := coord.slots["acc-1"] != nil && coord.slots["acc-1"].running
		coord.mu.Unlock()
		if !stillRunning {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// 将模拟时钟推进到冷却窗口内（距完成时刻过去 10 秒）。
	nowUnix.Store(1010)
	// cooldownStatus 与 retryAfter 是冷却期再次手动触发时返回的状态与剩余等待秒数。
	cooldownStatus, retryAfter := coord.ScheduleManual("acc-1")
	if cooldownStatus != "cooldown" || retryAfter != 20 {
		t.Fatalf("期望冷却中返回 cooldown/20，实际 status=%s retry=%d", cooldownStatus, retryAfter)
	}
}

// TestRecoveryAdminStoreAdapterNilSafety 验证空仓储适配器安全返回 ErrUnavailable 而非 panic。
func TestRecoveryAdminStoreAdapterNilSafety(t *testing.T) {
	if NewRecoveryAdminStoreAdapter(nil) != nil {
		t.Fatal("期望 nil store 返回 nil 适配器")
	}
	// empty 构造零值适配器。
	empty := &RecoveryAdminStoreAdapter{}
	// ctx 是单测上下文。
	ctx := context.Background()
	// _, belongsErr 验证归属校验返回不可用错误。
	if _, belongsErr := empty.AccountBelongsToUser(ctx, 1, false, "acc-1"); !errors.Is(belongsErr, recoveryapp.ErrUnavailable) {
		t.Fatalf("期望 ErrUnavailable，实际 %v", belongsErr)
	}
	// _, _, overviewErr 验证概览查询返回不可用错误。
	if _, _, overviewErr := empty.ListOverviewForUser(ctx, 1, false, ""); !errors.Is(overviewErr, recoveryapp.ErrUnavailable) {
		t.Fatalf("期望 ErrUnavailable，实际 %v", overviewErr)
	}
	// _, listErr 验证明细查询返回不可用错误。
	if _, listErr := empty.ListLedgerEntriesForUser(ctx, 1, false, "", "", 10); !errors.Is(listErr, recoveryapp.ErrUnavailable) {
		t.Fatalf("期望 ErrUnavailable，实际 %v", listErr)
	}
	// _, resolveErr 验证人工核对返回不可用错误。
	if _, resolveErr := empty.ResolveLedgerEntryForUser(ctx, 1, false, 1, "sent", "manual_sent", 10); !errors.Is(resolveErr, recoveryapp.ErrUnavailable) {
		t.Fatalf("期望 ErrUnavailable，实际 %v", resolveErr)
	}
}

// TestRecoveryRunStatsFormatSkippedReasons 验证恢复统计的跳过原因输出为稳定排序的文本格式，避免结构化日志将 map 脱敏隐藏。
func TestRecoveryRunStatsFormatSkippedReasons(t *testing.T) {
	// nilStats 验证空指针不会触发 panic。
	var nilStats *recoveryRunStats
	// got 保存空指针调用的格式化结果。
	if got := nilStats.formatSkippedReasons(); got != "" {
		t.Fatalf("空统计应返回空串，实际 %q", got)
	}
	// stats 保存多类跳过原因统计。
	stats := &recoveryRunStats{}
	// got 保存空统计 map 的格式化结果。
	if got := stats.formatSkippedReasons(); got != "" {
		t.Fatalf("无跳过原因时应返回空串，实际 %q", got)
	}
	stats.addSkip("buyer_session")
	stats.addSkip("already_replied")
	stats.addSkip("already_replied")
	// want 是按原因字典序拼接的脱敏文本。
	want := "already_replied=2,buyer_session=1"
	// got 保存非空统计的格式化输出。
	if got := stats.formatSkippedReasons(); got != want {
		t.Fatalf("跳过原因格式化错误: got=%q want=%q", got, want)
	}
}

// TestRecoveryCoordinatorScheduleManualQueuesDuringCooldown 验证手动触发撞冷却期时返回 cooldown/剩余秒数，并排队在冷却结束后自动补扫。
func TestRecoveryCoordinatorScheduleManualQueuesDuringCooldown(t *testing.T) {
	// lookupCalls 统计恢复扫描被触发的次数。
	var lookupCalls atomic.Int64
	// baseTime 是测试使用的固定起始时刻。
	baseTime := time.Unix(2000, 0)
	// nowNanos 保存模拟时钟的纳秒时间戳，保证并发读取无数据竞争。
	var nowNanos atomic.Int64
	nowNanos.Store(baseTime.UnixNano())
	// coord 构造开启消息与订单补偿且冷却窗口极短的恢复协调器。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:        true,
			MessageEnabled: true,
			OrderEnabled:   true,
			Cooldown:       80 * time.Millisecond,
		},
		Now: func() time.Time { return time.Unix(0, nowNanos.Load()) },
		Lookup: func(string) (RecoveryAccountInstance, bool) {
			lookupCalls.Add(1)
			return nil, false
		},
	})
	// startErr 启动协调器生命周期。
	if startErr := coord.Start(context.Background()); startErr != nil {
		t.Fatalf("启动恢复协调器失败: %v", startErr)
	}
	defer func() {
		_ = coord.CloseContext(context.Background())
	}()

	// firstStatus 与 firstRetry 验证首次手动触发立即调度。
	firstStatus, firstRetry := coord.ScheduleManual("acc-cool")
	if firstStatus != "scheduled" || firstRetry != 0 {
		t.Fatalf("期望首次触发返回 scheduled/0，实际 status=%s retry=%d", firstStatus, firstRetry)
	}
	// firstDeadline 限制等待首次扫描完成的上限。
	firstDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(firstDeadline) {
		coord.mu.Lock()
		// slot 取出测试账号槽位状态。
		slot := coord.slots["acc-cool"]
		// stillRunning 判断首次扫描是否仍在运行。
		stillRunning := slot != nil && slot.running
		coord.mu.Unlock()
		if lookupCalls.Load() >= 1 && !stillRunning {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if lookupCalls.Load() != 1 {
		t.Fatalf("首次扫描应执行一次，实际 calls=%d", lookupCalls.Load())
	}

	// 将模拟时钟推进到冷却窗口内（剩 60ms）。
	nowNanos.Store(baseTime.Add(20 * time.Millisecond).UnixNano())
	// coolStatus 与 coolRetry 验证冷却期返回 cooldown 且向上取整为 1 秒。
	coolStatus, coolRetry := coord.ScheduleManual("acc-cool")
	if coolStatus != "cooldown" || coolRetry != 1 {
		t.Fatalf("期望冷却中返回 cooldown/1，实际 status=%s retry=%d", coolStatus, coolRetry)
	}
	coord.mu.Lock()
	// queuedSlot 读取冷却排队后的槽位状态。
	queuedSlot := coord.slots["acc-cool"]
	// timerScheduled 验证确实已登记延迟补扫定时器。
	timerScheduled := queuedSlot != nil && queuedSlot.timerScheduled
	// bothDirty 验证已启用双域均已标记待补扫。
	bothDirty := queuedSlot != nil && queuedSlot.messages.dirty && queuedSlot.orders.dirty
	coord.mu.Unlock()
	if !timerScheduled || !bothDirty {
		t.Fatalf("冷却期手动触发必须排队延迟补扫: timerScheduled=%v bothDirty=%v", timerScheduled, bothDirty)
	}

	// 推进模拟时钟超过冷却窗口，并等待延迟定时器自动唤醒执行第二次扫描。
	nowNanos.Store(baseTime.Add(100 * time.Millisecond).UnixNano())
	// secondDeadline 限制等待冷却补扫执行的上限。
	secondDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(secondDeadline) && lookupCalls.Load() < 2 {
		time.Sleep(10 * time.Millisecond)
	}
	if lookupCalls.Load() < 2 {
		t.Fatalf("冷却结束后应自动补扫一次，实际 calls=%d", lookupCalls.Load())
	}
}
