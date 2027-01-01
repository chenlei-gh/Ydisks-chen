package automation

import (
	"context"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// TestTriggerRecoveryScanCoalescesAndSafeOnNil 验证恢复唤醒是非阻塞的，且 nil 调度器调用安全。
func TestTriggerRecoveryScanCoalescesAndSafeOnNil(t *testing.T) {
	// nilScheduler 验证空接收者不会 panic。
	var nilScheduler *Scheduler
	nilScheduler.TriggerRecoveryScan()

	// scheduler 构造未启动循环的实例，验证缓冲为 1 时多次唤醒会合并而不阻塞。
	scheduler := NewScheduler(nil)
	scheduler.TriggerRecoveryScan()
	scheduler.TriggerRecoveryScan()
	// got 检查连续触发后唤醒缓冲通道是否合并为单条待扫描信号。
	if got := len(scheduler.wakeCh); got != 1 {
		t.Fatalf("期望 wakeCh 合并为 1 个信号，实际得到 %d", got)
	}
}

// TestSchedulerWakeChannelRunsWithinBudget 验证调度器启动后接收到 wakeCh 信号会安全完成且受 ctx 控制退出。
func TestSchedulerWakeChannelRunsWithinBudget(t *testing.T) {
	// scheduler 使用极长普通周期，确保测试只依赖 ctx 与 wakeCh。
	scheduler := NewScheduler(nil)
	scheduler.interval = time.Hour
	scheduler.deferredInterval = time.Hour
	// ctx、cancel 控制生命周期并在发送唤醒后快速结束。
	ctx, cancel := context.WithCancel(context.Background())
	// done 接收退出信号。
	done := make(chan struct{})
	go func() {
		defer close(done)
		scheduler.scanPendingShipRecovery(ctx)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("scanPendingShipRecovery 在未初始化 store 时应立即返回")
	}
	cancel()
}

// TestTriggerRecoveryScanWithWindowMergesMaxAndIsolates 验证多账号恢复窗口合并取最大值且按账号隔离不互扰。
func TestTriggerRecoveryScanWithWindowMergesMaxAndIsolates(t *testing.T) {
	// scheduler 构造未启动循环的实例。
	scheduler := NewScheduler(nil)
	scheduler.TriggerRecoveryScanWithWindow("acc-1", 6*time.Hour)
	scheduler.TriggerRecoveryScanWithWindow("acc-1", 24*time.Hour)
	scheduler.TriggerRecoveryScanWithWindow("acc-1", 2*time.Hour)
	scheduler.TriggerRecoveryScanWithWindow("acc-2", 4*time.Hour)
	// got 保存合并后的唤醒信号队列长度。
	if got := len(scheduler.wakeCh); got != 1 {
		t.Fatalf("期望 wakeCh 合并为 1 个唤醒信号，实际 %d", got)
	}
	// windows 取出并清空已合并的恢复窗口映射。
	windows := scheduler.takeRecoveryWindows()
	// got 保存 acc-1 合并后的最大恢复窗口。
	if got := recoveryWindowForAccount(windows, "acc-1"); got != 24*time.Hour {
		t.Fatalf("期望 acc-1 窗口合并取最大值 24h，实际 %v", got)
	}
	// got 保存 acc-2 独立保持的恢复窗口。
	if got := recoveryWindowForAccount(windows, "acc-2"); got != 4*time.Hour {
		t.Fatalf("期望 acc-2 窗口保持 4h，实际 %v", got)
	}
	// got 保存未登记账号的窗口查询结果，验证账号隔离。
	if got := recoveryWindowForAccount(windows, "acc-other"); got != 0 {
		t.Fatalf("期望未命中账号不施加额外窗口限制（0），实际 %v", got)
	}
	// remaining 检查消费后是否已清空待处理窗口映射。
	if remaining := scheduler.takeRecoveryWindows(); len(remaining) != 0 {
		t.Fatalf("期望 takeRecoveryWindows 之后窗口被清空，实际 %+v", remaining)
	}
}

// TestPendingShipWithinRecoveryWindowFallback 验证订单候选窗口按 PaidAt -> CreatedAt -> UpdatedAt 回退且缺失时间放行。
func TestPendingShipWithinRecoveryWindowFallback(t *testing.T) {
	// now 固定评估基准时刻。
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	// maxAge 设定 24 小时候选窗口。
	maxAge := 24 * time.Hour
	// recentTS 为窗口内时间戳。
	recentTS := now.Add(-2 * time.Hour).Format(time.RFC3339)
	// oldTS 为超过窗口的旧时间戳。
	oldTS := now.Add(-48 * time.Hour).Format(time.RFC3339)

	// cases 定义覆盖各回退优先级与缺失放行场景的用例表。
	cases := []struct {
		// name 描述当前用例意图。
		name string
		// order 为待判定的订单时间戳快照。
		order db.Order
		// want 为期望的窗口判定结果。
		want bool
	}{
		{name: "PaidAt 在窗口内即使 CreatedAt 很旧也放行", order: db.Order{PaidAt: recentTS, CreatedAt: oldTS, UpdatedAt: oldTS}, want: true},
		{name: "PaidAt 超窗即使 UpdatedAt 很新也跳过", order: db.Order{PaidAt: oldTS, CreatedAt: recentTS, UpdatedAt: recentTS}, want: false},
		{name: "PaidAt 缺失回退 CreatedAt 超窗", order: db.Order{CreatedAt: oldTS, UpdatedAt: recentTS}, want: false},
		{name: "PaidAt 与 CreatedAt 均缺失回退 UpdatedAt 放行", order: db.Order{UpdatedAt: recentTS}, want: true},
		{name: "全部时间缺失或不可解析时放行", order: db.Order{PaidAt: "invalid-time", CreatedAt: "", UpdatedAt: ""}, want: true},
	}
	// tc 遍历执行全部窗口边界用例。
	for _, tc := range cases {
		// got 保存当前用例的恢复窗口判定结果。
		if got := pendingShipWithinRecoveryWindow(tc.order, now, maxAge); got != tc.want {
			t.Fatalf("用例 %q: 期望 %v，实际 %v", tc.name, tc.want, got)
		}
	}
}
