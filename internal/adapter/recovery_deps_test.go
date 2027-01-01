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
