package resale

import (
	"context"
	"errors"
	"testing"
)

// fakeDraftPricingSummaryReader 是内存版生效价汇总读取端口，记录查询参数并支持故障注入。
type fakeDraftPricingSummaryReader struct {
	// baselines 是预置的草稿原价基线。
	baselines []DraftPriceBaseline
	// outcomes 是按最新在前预置的改价结果。
	outcomes []DraftRepriceOutcomeRow
	// baselineErr、outcomeErr 分别模拟基线与改价结果读取故障。
	baselineErr, outcomeErr error
	// baselineCalls、outcomeCalls 分别记录两个仓储方法的调用次数。
	baselineCalls, outcomeCalls int
	// gotUserID 记录最近一次查询的用户主键。
	gotUserID int64
	// gotLimit 记录近期改价结果查询实际收到的硬上限。
	gotLimit int
}

// ListDraftPriceBaselines 返回预置基线；userID 只记录用于归属断言，不在替身中二次过滤。
func (f *fakeDraftPricingSummaryReader) ListDraftPriceBaselines(_ context.Context, userID int64) ([]DraftPriceBaseline, error) {
	f.baselineCalls++
	f.gotUserID = userID
	if f.baselineErr != nil {
		return nil, f.baselineErr
	}
	return f.baselines, nil
}

// ListRecentDraftRepriceOutcomes 返回预置倒序改价结果，并记录用户与窗口上限供测试断言。
func (f *fakeDraftPricingSummaryReader) ListRecentDraftRepriceOutcomes(_ context.Context, userID int64, limit int) ([]DraftRepriceOutcomeRow, error) {
	f.outcomeCalls++
	f.gotUserID = userID
	f.gotLimit = limit
	if f.outcomeErr != nil {
		return nil, f.outcomeErr
	}
	return f.outcomes, nil
}

// TestNewDraftPricingSummaryServiceRejectsNilReader 验证缺少读取端口时构造失败。
func TestNewDraftPricingSummaryServiceRejectsNilReader(t *testing.T) {
	// service、err 保存构造结果与失败原因。
	service, err := NewDraftPricingSummaryService(nil)
	if err == nil || service != nil {
		t.Fatalf("nil 读取端口必须构造失败: service=%v err=%v", service, err)
	}
}

// TestDraftPricingSummaryPropagatesBaselineError 验证基线读取失败原样上抛且不再读取改价结果。
func TestDraftPricingSummaryPropagatesBaselineError(t *testing.T) {
	// readErr 是模拟的基线读取故障。
	readErr := errors.New("模拟草稿基线读取失败")
	// repo 是注入基线故障的读取替身。
	repo := &fakeDraftPricingSummaryReader{baselineErr: readErr}
	// service、err 保存汇总服务与构造失败原因。
	service, err := NewDraftPricingSummaryService(repo)
	if err != nil {
		t.Fatalf("NewDraftPricingSummaryService: %v", err)
	}
	// summaries、summaryErr 保存汇总结果与预期读取故障。
	summaries, summaryErr := service.ListDraftPricingSummaries(context.Background(), 7)
	if !errors.Is(summaryErr, readErr) || summaries != nil {
		t.Fatalf("基线故障必须原样上抛: summaries=%+v err=%v", summaries, summaryErr)
	}
	if repo.outcomeCalls != 0 {
		t.Fatalf("基线失败后不得继续读取改价结果: calls=%d", repo.outcomeCalls)
	}
}

// TestDraftPricingSummaryPropagatesOutcomeError 验证改价结果读取失败原样上抛。
func TestDraftPricingSummaryPropagatesOutcomeError(t *testing.T) {
	// readErr 是模拟的改价结果读取故障。
	readErr := errors.New("模拟改价结果读取失败")
	// repo 预置一条有效基线并注入结果读取故障。
	repo := &fakeDraftPricingSummaryReader{
		baselines: []DraftPriceBaseline{{DraftID: 1, PriceCents: 1000}}, outcomeErr: readErr,
	}
	// service、err 保存汇总服务与构造失败原因。
	service, err := NewDraftPricingSummaryService(repo)
	if err != nil {
		t.Fatalf("NewDraftPricingSummaryService: %v", err)
	}
	// summaries、summaryErr 保存汇总结果与预期读取故障。
	summaries, summaryErr := service.ListDraftPricingSummaries(context.Background(), 7)
	if !errors.Is(summaryErr, readErr) || summaries != nil {
		t.Fatalf("改价结果故障必须原样上抛: summaries=%+v err=%v", summaries, summaryErr)
	}
}

// TestDraftPricingSummarySelectsLatestValidAppliedPrice 验证生效价、计数、脏数据过滤与升序输出。
func TestDraftPricingSummarySelectsLatestValidAppliedPrice(t *testing.T) {
	// repo 的改价结果按最新在前排列，覆盖不确定、非正价格、缺失基线与无关状态。
	repo := &fakeDraftPricingSummaryReader{
		baselines: []DraftPriceBaseline{
			{DraftID: 2, PriceCents: 2000},
			{DraftID: 1, PriceCents: 1000},
			{DraftID: 3, PriceCents: 3000},
			{DraftID: 4, PriceCents: 4000},
			{DraftID: 5, PriceCents: 5000},
		},
		outcomes: []DraftRepriceOutcomeRow{
			{DraftID: 2, Status: RepriceStatusUncertain, AfterPriceCents: 1900},
			{DraftID: 2, Status: RepriceStatusApplied, AfterPriceCents: 0},
			{DraftID: 2, Status: RepriceStatusApplied, AfterPriceCents: 1800},
			{DraftID: 2, Status: RepriceStatusApplied, AfterPriceCents: 1500},
			{DraftID: 1, Status: RepriceStatusUncertain, AfterPriceCents: 900},
			{DraftID: 3, Status: RepriceStatusApplied, AfterPriceCents: -1},
			{DraftID: 3, Status: RepriceStatusApplied, AfterPriceCents: 2500},
			{DraftID: 99, Status: RepriceStatusApplied, AfterPriceCents: 99},
			{DraftID: 4, Status: "rejected", AfterPriceCents: 3900},
		},
	}
	// service、err 保存汇总服务与构造失败原因。
	service, err := NewDraftPricingSummaryService(repo)
	if err != nil {
		t.Fatalf("NewDraftPricingSummaryService: %v", err)
	}
	// summaries、summaryErr 保存实际汇总与读取失败原因。
	summaries, summaryErr := service.ListDraftPricingSummaries(context.Background(), 7)
	if summaryErr != nil {
		t.Fatalf("ListDraftPricingSummaries: %v", summaryErr)
	}
	if len(summaries) != 3 || summaries[0].DraftID != 1 || summaries[1].DraftID != 2 || summaries[2].DraftID != 3 {
		t.Fatalf("只应输出有结果且存在基线的草稿，并按主键升序: %+v", summaries)
	}
	if summaries[0].OriginalPriceCents != 1000 || summaries[0].EffectivePriceCents != 1000 || summaries[0].RepriceCount != 0 || summaries[0].UncertainCount != 1 {
		t.Fatalf("只有 uncertain 的草稿必须回落原价: %+v", summaries[0])
	}
	if summaries[1].OriginalPriceCents != 2000 || summaries[1].EffectivePriceCents != 1800 || summaries[1].RepriceCount != 3 || summaries[1].UncertainCount != 1 {
		t.Fatalf("必须跳过更新的 uncertain 与非正 applied，选最新有效价: %+v", summaries[1])
	}
	if summaries[2].EffectivePriceCents != 2500 || summaries[2].RepriceCount != 2 || summaries[2].UncertainCount != 0 {
		t.Fatalf("负数脏 applied 只计数但不得成为生效价: %+v", summaries[2])
	}
	if repo.gotUserID != 7 || repo.gotLimit != 10000 || repo.baselineCalls != 1 || repo.outcomeCalls != 1 {
		t.Fatalf("查询用户、窗口或次数异常: %+v", repo)
	}
}

// TestDraftPricingSummaryReturnsNonNilEmptySlice 验证没有基线与结果时返回非 nil 空切片。
func TestDraftPricingSummaryReturnsNonNilEmptySlice(t *testing.T) {
	// service、err 保存使用空仓储构造的服务与失败原因。
	service, err := NewDraftPricingSummaryService(&fakeDraftPricingSummaryReader{})
	if err != nil {
		t.Fatalf("NewDraftPricingSummaryService: %v", err)
	}
	// summaries、summaryErr 保存空汇总与读取失败原因。
	summaries, summaryErr := service.ListDraftPricingSummaries(context.Background(), 1)
	if summaryErr != nil || summaries == nil || len(summaries) != 0 {
		t.Fatalf("空历史必须返回非 nil 空切片: summaries=%+v err=%v", summaries, summaryErr)
	}
}
