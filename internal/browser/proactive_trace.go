package browser

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"time"

	"github.com/mxschmitt/playwright-go"
)

// ProactiveTimeout 返回主动开聊的秒级配置预算，预留服务端写响应与释放资源的时间。
func ProactiveTimeout() time.Duration {
	// seconds、err 限制环境配置在服务端两分钟写超时以内。
	seconds, err := strconv.Atoi(os.Getenv("PROACTIVE_BROWSER_TIMEOUT_SECONDS"))
	if err != nil || seconds < 1 || seconds > 90 {
		return defaultProactiveSessionTimeout
	}
	return time.Duration(seconds) * time.Second
}

// ProactiveLogger 复用管理器日志出口，兼容未构造日志器的本地测试。
func (m *Manager) ProactiveLogger() *slog.Logger {
	if m != nil && m.logger != nil {
		return m.logger
	}
	return slog.Default()
}

// proactiveTrace 由单次调用同步持有，不跨页面回调共享可变阶段。
type proactiveTrace struct {
	// logger 只接收固定分类和时间，不接收页面内容。
	logger *slog.Logger
	// started 为本次操作累计耗时的起点。
	started time.Time
	// stage 记录最后进入的工作阶段，不受清理结果覆盖。
	stage string
}

// event 按 ctx 截止时间记录固定阶段 stage 和结果 result，剩余毫秒不会为负。
func (t *proactiveTrace) event(ctx context.Context, stage, result string) {
	// deadline 对应本次操作或其更短的父请求预算。
	deadline, _ := ctx.Deadline()
	t.logger.InfoContext(ctx, "主动开聊", "stage", stage, "elapsed_ms", time.Since(t.started).Milliseconds(), "remaining_ms", max(0, time.Until(deadline).Milliseconds()), "result", result)
}

// enter 仅由操作协程传入固定阶段名 stage，ctx 用于计算剩余时间。
func (t *proactiveTrace) enter(ctx context.Context, stage string) {
	t.stage = stage
	t.event(ctx, stage, "start")
}

// finish 将操作 err 收敛成安全分类并记录 ctx 下的最后工作阶段，不暴露驱动异常。
func (t *proactiveTrace) finish(ctx context.Context, err error) error {
	// result 是允许写入日志的有限结果集。
	result := "ok"
	switch {
	case err == nil:
	case errors.Is(err, ErrProactiveAuthExpired):
		result, err = "auth_required", ErrProactiveAuthExpired
	case errors.Is(err, ErrProactiveRiskBlocked):
		result, err = "risk_required", ErrProactiveRiskBlocked
	case errors.Is(err, context.Canceled):
		result, err = "canceled", context.Canceled
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, playwright.ErrTimeout):
		result, err = "timeout", fmt.Errorf("主动开聊阶段 %s 超时: %w", t.stage, context.DeadlineExceeded)
	default:
		result, err = "unavailable", fmt.Errorf("主动开聊阶段 %s 不可用", t.stage)
	}
	t.event(ctx, t.stage, result)
	return err
}

// cleanup 在 ctx 到期后仍执行同步 closeResource，以独立阶段 stage 记录释放结果。
func (t *proactiveTrace) cleanup(ctx context.Context, stage string, closeResource func() error) {
	t.event(ctx, stage, "start")
	if closeResource() != nil {
		t.event(ctx, stage, "failed")
		return
	}
	t.event(ctx, stage, "ok")
}
