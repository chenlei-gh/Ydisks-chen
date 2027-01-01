package browser

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/mxschmitt/playwright-go"
)

// TestProactiveTrace 验证驱动异常脱敏、最后阶段、资源释放及超时配置，不访问外部页面。
func TestProactiveTrace(t *testing.T) {
	// raw、want 分别是环境输入和预期有效预算秒数。
	for raw, want := range map[string]int{"": 40, "0": 40, "91": 40, "12": 12} {
		t.Setenv("PROACTIVE_BROWSER_TIMEOUT_SECONDS", raw)
		if ProactiveTimeout() != time.Duration(want)*time.Second {
			t.Fatal("预算解析错误")
		}
	}
	// ctx、cancel 模拟资源清理时已超出预算。
	ctx, cancel := context.WithTimeout(context.Background(), -time.Second)
	defer cancel()
	if proactiveRemainingMS(ctx) != 1 || proactiveRemainingMS(context.Background()) != 40000 {
		t.Fatal("驱动超时必须大于零")
	}
	// buf 只在本测试内接收结构化日志。
	var buf bytes.Buffer
	// trace 使用本地日志器验证清理不会覆盖工作阶段。
	trace := proactiveTrace{logger: slog.New(slog.NewTextHandler(&buf, nil)), started: time.Now()}
	trace.enter(ctx, "page_loading")
	// marker 模拟不可对外展示的驱动异常。
	marker := errors.New("?private=redaction-marker Cookie Token")
	// closed 统计已取消情况下实际执行的清理次数。
	closed := 0
	// 模拟页面关闭失败，后续清理仍须执行。
	trace.cleanup(ctx, "page_close", func() error { closed++; return marker })
	// 模拟进程正常退出。
	trace.cleanup(ctx, "browser_close", func() error { closed++; return nil })
	// timeout 应保留超时语义而不暴露内部异常。
	timeout := trace.finish(ctx, errors.Join(marker, playwright.ErrTimeout))
	if closed != 2 || !errors.Is(timeout, context.DeadlineExceeded) || !strings.Contains(timeout.Error(), "page_loading") || strings.Contains(timeout.Error(), "private") {
		t.Fatal("超时阶段或清理错误")
	}
	// cause 逐项验证允许向上层保留的分类。
	for _, cause := range []error{context.Canceled, ErrProactiveRiskBlocked, ErrProactiveAuthExpired, nil} {
		if trace.finish(ctx, cause) != cause {
			t.Fatal("分类被改变")
		}
	}
	if strings.Contains(trace.finish(ctx, marker).Error(), "private") {
		t.Fatal("异常未脱敏")
	}
	// forbidden 是任何日志都不得包含的模拟敏感字段。
	for _, forbidden := range []string{"Cookie", "Token", "?private", "redaction-marker"} {
		if strings.Contains(buf.String(), forbidden) {
			t.Fatal("日志未脱敏")
		}
	}
	if !strings.Contains(buf.String(), "stage=page_loading") || !strings.Contains(buf.String(), "result=timeout") || !strings.Contains(buf.String(), "remaining_ms=0") {
		t.Fatal("缺少超时诊断")
	}
}
