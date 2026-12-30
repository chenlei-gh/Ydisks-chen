package resale

import (
	"context"
	"errors"
	"sort"
)

// draftPricingOutcomeWindow 是单用户读取近期改价结果的固定窗口；单账号日改价上限为 10 次，正常历史量远低于该值。
const draftPricingOutcomeWindow = 10000

// DraftPricingSummaryReader 提供草稿原价基线与近期改价结果的本地读取能力。
type DraftPricingSummaryReader interface {
	// ListDraftPriceBaselines 返回该用户仍存在草稿的原发布价基线，金额单位为分。
	ListDraftPriceBaselines(ctx context.Context, userID int64) ([]DraftPriceBaseline, error)
	// ListRecentDraftRepriceOutcomes 按创建时间与主键倒序返回该用户近期改价结果，limit 限制最大读取条数。
	ListRecentDraftRepriceOutcomes(ctx context.Context, userID int64, limit int) ([]DraftRepriceOutcomeRow, error)
}

// DraftPricingSummaryService 汇总草稿当前生效价；仓储依赖构造后不变，方法可并发调用。
type DraftPricingSummaryService struct {
	// repo 读取草稿原价基线与近期改价结果，不直接暴露持久层模型。
	repo DraftPricingSummaryReader
}

// NewDraftPricingSummaryService 构造生效价汇总服务；repo 为空时返回中文构造错误。
func NewDraftPricingSummaryService(repo DraftPricingSummaryReader) (*DraftPricingSummaryService, error) {
	if repo == nil {
		return nil, errors.New("草稿生效价汇总服务读取端口不能为空")
	}
	return &DraftPricingSummaryService{repo: repo}, nil
}

// ListDraftPricingSummaries 按草稿汇总生效价与改价次数；只有存在有效基线且至少一条 applied 或 uncertain 的草稿才输出。
func (s *DraftPricingSummaryService) ListDraftPricingSummaries(ctx context.Context, userID int64) ([]DraftPricingSummary, error) {
	// baselines、err 保存草稿原价基线与读取失败原因；失败必须原样上抛。
	baselines, err := s.repo.ListDraftPriceBaselines(ctx, userID)
	if err != nil {
		return nil, err
	}
	// originalByDraft 以草稿主键索引原发布价，同时过滤已删除或越权的脏改价结果。
	originalByDraft := make(map[int64]int64, len(baselines))
	// baseline 是当前遍历的草稿原价基线。
	for _, baseline := range baselines {
		originalByDraft[baseline.DraftID] = baseline.PriceCents
	}
	// outcomes、err 保存固定窗口内的倒序改价结果与读取失败原因。
	outcomes, err := s.repo.ListRecentDraftRepriceOutcomes(ctx, userID, draftPricingOutcomeWindow)
	if err != nil {
		return nil, err
	}
	// summaries 按草稿保存聚合结果，遍历倒序历史时原地累加计数与生效价。
	summaries := make(map[int64]*DraftPricingSummary)
	// effectiveResolved 按草稿标记是否已选定最新一条有效 applied 生效价，防止旧记录覆盖新价格。
	effectiveResolved := make(map[int64]bool)
	// outcome 是当前按倒序遍历的改价结果，首次遇到的有效 applied 即最新生效价。
	for _, outcome := range outcomes {
		// originalPrice、hasBaseline 保存草稿原发布价与基线是否存在。
		originalPrice, hasBaseline := originalByDraft[outcome.DraftID]
		if !hasBaseline {
			continue
		}
		// summary、exists 保存该草稿的聚合指针与是否已初始化。
		summary, exists := summaries[outcome.DraftID]
		if !exists {
			summary = &DraftPricingSummary{
				DraftID: outcome.DraftID, OriginalPriceCents: originalPrice, EffectivePriceCents: originalPrice,
			}
			summaries[outcome.DraftID] = summary
		}
		switch outcome.Status {
		case RepriceStatusApplied:
			summary.RepriceCount++
			if !effectiveResolved[outcome.DraftID] && outcome.AfterPriceCents > 0 {
				summary.EffectivePriceCents = outcome.AfterPriceCents
				effectiveResolved[outcome.DraftID] = true
			}
		case RepriceStatusUncertain:
			summary.UncertainCount++
		}
	}
	// result 保存最终输出并初始化为非 nil 空切片，空历史也应序列化为空数组。
	result := make([]DraftPricingSummary, 0, len(summaries))
	// summary 是当前遍历的草稿聚合结果；没有任何已确认或不确定结果时不输出。
	for _, summary := range summaries {
		if summary.RepriceCount > 0 || summary.UncertainCount > 0 {
			result = append(result, *summary)
		}
	}
	// less 按草稿主键升序排序，保证输出与映射遍历顺序无关。
	sort.Slice(result, func(left, right int) bool { return result[left].DraftID < result[right].DraftID })
	return result, nil
}
