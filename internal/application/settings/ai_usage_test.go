package settings

import (
	"context"
	"errors"
	"testing"
	"time"
)

// newAIUsageService 构造带预置用量和单价的设置应用服务，供用量用例测试复用。
func newAIUsageService(rows []AIUsageDaily, usageErr error, systemValues map[string]string) *Service {
	// repository 是预置用量与单价的内存 Port。
	repository := &settingsRepositoryFake{
		ownerID: 7, usageRows: rows, usageErr: usageErr, systemValues: systemValues,
	}
	return NewService(repository, &modelClientFake{})
}

// TestServiceAIUsageDefaultsToLastSevenDays 验证未指定日期时默认查询最近 7 天并返回窗口。
func TestServiceAIUsageDefaultsToLastSevenDays(t *testing.T) {
	// service 是只含一行用量、未配置单价的测试服务。
	service := newAIUsageService([]AIUsageDaily{{Date: "2026-12-20", Model: "m", TaskType: "text", Calls: 2, PromptTokens: 100}}, nil, nil)
	// report、err 是默认窗口下的用量报告及查询错误。
	report, err := service.AIUsage(context.Background(), 7, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if report.StartDate == "" || report.EndDate == "" {
		t.Fatalf("default range must be populated: %+v", report)
	}
	// start、startErr 是解析后的起始日期，用于验证默认窗口为 7 天（含今天）。
	start, startErr := time.Parse("2006-01-02", report.StartDate)
	if startErr != nil {
		t.Fatal(startErr)
	}
	// end 是解析后的结束日期。
	end, _ := time.Parse("2006-01-02", report.EndDate)
	if end.Sub(start) != 6*24*time.Hour {
		t.Fatalf("default range want 7 days inclusive, got %v", end.Sub(start))
	}
	if len(report.Items) != 1 || report.Totals.Calls != 2 || report.Totals.PromptTokens != 100 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if report.TotalCost.TotalMicros != 0 {
		t.Fatalf("zero price must produce zero cost, got %d", report.TotalCost.TotalMicros)
	}
}

// TestServiceAIUsageRejectsInvalidRange 验证非法日期、反向范围和过大跨度被拒绝。
func TestServiceAIUsageRejectsInvalidRange(t *testing.T) {
	// service 是未预置用量的测试服务。
	service := newAIUsageService(nil, nil, nil)
	// cases 覆盖各类非法日期范围输入。
	cases := []struct {
		// name 是当前非法范围场景名称。
		name string
		// startDate 是请求起始日期。
		startDate string
		// endDate 是请求结束日期。
		endDate string
	}{
		{name: "bad-start", startDate: "2026-13-01", endDate: "2026-13-02"},
		{name: "reversed", startDate: "2026-12-10", endDate: "2026-12-01"},
		{name: "too-wide", startDate: "2024-01-01", endDate: "2026-12-31"},
	}
	// testCase 是当前执行的非法范围场景。
	for _, testCase := range cases {
		// err 是非法日期范围场景下用量查询返回的错误，预期为 ErrInvalidAIUsageRange。
		if _, err := service.AIUsage(context.Background(), 7, testCase.startDate, testCase.endDate); !errors.Is(err, ErrInvalidAIUsageRange) {
			t.Errorf("%s: want ErrInvalidAIUsageRange, got %v", testCase.name, err)
		}
	}
}

// TestServiceAIUsageRejectsInvalidUserAndPropagatesRepositoryError 验证无效用户与仓储错误被正确返回。
func TestServiceAIUsageRejectsInvalidUserAndPropagatesRepositoryError(t *testing.T) {
	// usageErr 是仓储预置的查询失败原因。
	usageErr := errors.New("usage unavailable")
	// service 是仓储预置失败的测试服务。
	service := newAIUsageService(nil, usageErr, nil)
	// err 是无效用户 ID 0 调用用量查询返回的错误，预期为 ErrInvalidUser。
	if _, err := service.AIUsage(context.Background(), 0, "2026-12-01", "2026-12-02"); !errors.Is(err, ErrInvalidUser) {
		t.Fatalf("invalid user want ErrInvalidUser, got %v", err)
	}
	// err 是有效用户查询用量时由仓储层透传的错误，预期为预置的 usageErr。
	if _, err := service.AIUsage(context.Background(), 7, "2026-12-01", "2026-12-02"); !errors.Is(err, usageErr) {
		t.Fatalf("repository error must propagate, got %v", err)
	}
}

// TestEstimateAIUsageCostUsesIntegerMath 验证费用按整数向下取整且单价为 0 时结果为 0。
func TestEstimateAIUsageCostUsesIntegerMath(t *testing.T) {
	// cost 是 1,500,000 输入 + 500,000 输出 Token、单价 2,000/10,000 微元每百万的估算费用。
	cost := EstimateAIUsageCost(AIUsageDaily{PromptTokens: 1_500_000, CompletionTokens: 500_000}, 2_000, 10_000)
	if cost.PromptMicros != 3_000 || cost.CompletionMicros != 5_000 || cost.TotalMicros != 8_000 {
		t.Fatalf("unexpected cost: %+v", cost)
	}
	// truncated 是 1 Token 按 2,000 微元每百万换算后向下取整为 0 的费用。
	truncated := EstimateAIUsageCost(AIUsageDaily{PromptTokens: 1}, 2_000, 0)
	if truncated.PromptMicros != 0 || truncated.TotalMicros != 0 {
		t.Fatalf("sub-unit tokens must floor to zero: %+v", truncated)
	}
	// clamped 是超大 Token 数被封顶到 int64 上限的费用。
	clamped := EstimateAIUsageCost(AIUsageDaily{PromptTokens: int64(1 << 62)}, int64(1<<62), 0)
	if clamped.PromptMicros != int64(1<<63-1) || clamped.TotalMicros != int64(1<<63-1) {
		t.Fatalf("overflow must clamp to max int64: %+v", clamped)
	}
}

// TestServiceAIUsageAppliesConfiguredPrices 验证报告按系统单价为每条明细和汇总计算费用。
func TestServiceAIUsageAppliesConfiguredPrices(t *testing.T) {
	// service 预置两条用量和单价：输入 1,000、输出 2,000 微元每百万 Token。
	service := newAIUsageService([]AIUsageDaily{
		{Date: "2026-12-20", Provider: "api.example.com", Model: "m", TaskType: "text", Calls: 1, PromptTokens: 1_000_000, CompletionTokens: 500_000, TotalTokens: 1_500_000, DurationMS: 300},
		{Date: "2026-12-21", Provider: "api.example.com", Model: "m", TaskType: "vision", Calls: 1, FailedCalls: 1, PromptTokens: 2_000_000, TotalTokens: 2_000_000, DurationMS: 100},
	}, nil, map[string]string{AIPromptPriceKey: "1000", AICompletionPriceKey: "2000"})
	// report、err 是显式日期范围下的用量报告及查询错误。
	report, err := service.AIUsage(context.Background(), 7, "2026-12-20", "2026-12-21")
	if err != nil {
		t.Fatal(err)
	}
	if report.StartDate != "2026-12-20" || report.EndDate != "2026-12-21" {
		t.Fatalf("range must echo request: %s-%s", report.StartDate, report.EndDate)
	}
	if len(report.Items) != 2 || report.Items[0].Cost.TotalMicros != 2_000 || report.Items[1].Cost.TotalMicros != 2_000 {
		t.Fatalf("item costs want 2000 each: %+v", report.Items)
	}
	if report.Totals.Calls != 2 || report.Totals.FailedCalls != 1 || report.Totals.TotalTokens != 3_500_000 || report.Totals.DurationMS != 400 {
		t.Fatalf("unexpected totals: %+v", report.Totals)
	}
	if report.TotalCost.TotalMicros != 4_000 {
		t.Fatalf("total cost want 4000, got %d", report.TotalCost.TotalMicros)
	}
}

// TestServiceAIUsageRejectsInvalidPrice 验证单价为非法整数时用例返回错误而不是静默忽略。
func TestServiceAIUsageRejectsInvalidPrice(t *testing.T) {
	// service 预置非法单价 "-5"。
	service := newAIUsageService(nil, nil, map[string]string{AIPromptPriceKey: "-5"})
	// err 是输入单价为负数时用量查询返回的错误，预期解析失败而非 nil。
	if _, err := service.AIUsage(context.Background(), 7, "2026-12-01", "2026-12-02"); err == nil {
		t.Fatal("negative price must be rejected")
	}
	// textService 预置非数字单价。
	textService := newAIUsageService(nil, nil, map[string]string{AICompletionPriceKey: "abc"})
	// err 是输出单价为非数字时用量查询返回的错误，预期解析失败而非 nil。
	if _, err := textService.AIUsage(context.Background(), 7, "2026-12-01", "2026-12-02"); err == nil {
		t.Fatal("non-numeric price must be rejected")
	}
}
