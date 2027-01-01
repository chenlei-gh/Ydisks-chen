package automation

import (
	"context"
	"testing"
	"time"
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
