package adapter

import (
	"context"
	"errors"

	resaleapp "xianyu-go/internal/application/resale"
)

// CountUnreturnedSales 返回该用户未退货成交总笔数；委托台账仓储的同名计数方法。
func (r *ResaleBriefRepository) CountUnreturnedSales(ctx context.Context, userID int64) (int64, error) {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return 0, briefErr
	}
	return brief.CountUnreturnedSales(ctx, userID)
}

// ListLiquidityObservations 返回该用户已售与右删失的 KM 流动性观测；
// 复用既有销售单仓储的映射实现（含装配校验与非 nil 保证），不在本适配器重复映射逻辑。
func (r *ResaleBriefRepository) ListLiquidityObservations(ctx context.Context, userID, nowUnix int64) ([]resaleapp.LiquidityRow, error) {
	// validateErr 保存装配校验的失败原因。
	if validateErr := r.validate(); validateErr != nil {
		return nil, validateErr
	}
	// observations、listErr 保存销售单仓储映射后的观测切片与查询失败原因。
	observations, listErr := NewResaleSaleRepository(r.store).ListLiquidityObservations(ctx, userID, nowUnix)
	if listErr != nil {
		return nil, listErr
	}
	if observations == nil {
		return make([]resaleapp.LiquidityRow, 0), nil
	}
	return observations, nil
}

// ListCategoryConcessionSamples 返回最近 limit 条成交让幅样本及全部成交行精确总数；映射样本行并保证切片非 nil。
func (r *ResaleBriefRepository) ListCategoryConcessionSamples(ctx context.Context, userID int64, limit int) ([]resaleapp.CategorySaleSample, int64, error) {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return nil, 0, briefErr
	}
	// rows、total、listErr 保存数据库样本行、全量成交行数与查询失败原因。
	rows, total, listErr := brief.ListCategoryConcessionSamples(ctx, userID, limit)
	if listErr != nil {
		return nil, 0, listErr
	}
	// samples 是映射后的应用层让幅样本；初始化为空切片保证无数据时非 nil。
	samples := make([]resaleapp.CategorySaleSample, 0, len(rows))
	// row 是当前待映射的数据库成交样本行。
	for _, row := range rows {
		samples = append(samples, resaleapp.CategorySaleSample{
			Category:           row.Category,
			AmountCents:        row.AmountCents,
			ExpectedPriceCents: row.ExpectedPriceCents,
			Returned:           row.Returned,
		})
	}
	return samples, total, nil
}

// ListSoldProfitSamples 返回最近 limit 条未退货成交利润样本；映射样本行并保证切片非 nil。
func (r *ResaleBriefRepository) ListSoldProfitSamples(ctx context.Context, userID int64, limit int) ([]resaleapp.SoldProfitSample, error) {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return nil, briefErr
	}
	// rows、listErr 保存数据库利润样本行与查询失败原因。
	rows, listErr := brief.ListSoldProfitSamples(ctx, userID, limit)
	if listErr != nil {
		return nil, listErr
	}
	// samples 是映射后的应用层利润样本；初始化为空切片保证无数据时非 nil。
	samples := make([]resaleapp.SoldProfitSample, 0, len(rows))
	// row 是当前待映射的数据库利润样本行。
	for _, row := range rows {
		samples = append(samples, resaleapp.SoldProfitSample{
			Category:          row.Category,
			AmountCents:       row.AmountCents,
			BuyPriceCents:     row.BuyPriceCents,
			BuyShippingCents:  row.BuyShippingCents,
			SellShippingCents: row.SellShippingCents,
		})
	}
	return samples, nil
}

// ListListedCandidatesForMVT 返回上架最早的 limit 条当前在售候选及在售总数；映射候选行并保证切片非 nil。
func (r *ResaleBriefRepository) ListListedCandidatesForMVT(ctx context.Context, userID, nowUnix int64, limit int) ([]resaleapp.ListedCandidateRow, int64, error) {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return nil, 0, briefErr
	}
	// rows、total、listErr 保存数据库候选行、在售总数与查询失败原因。
	rows, total, listErr := brief.ListListedCandidatesForMVT(ctx, userID, nowUnix, limit)
	if listErr != nil {
		return nil, 0, listErr
	}
	// candidates 是映射后的应用层在售候选；初始化为空切片保证无数据时非 nil。
	candidates := make([]resaleapp.ListedCandidateRow, 0, len(rows))
	// row 是当前待映射的数据库在售候选行。
	for _, row := range rows {
		candidates = append(candidates, resaleapp.ListedCandidateRow{
			PurchaseID:         row.PurchaseID,
			Title:              row.Title,
			Category:           row.Category,
			ListedAtUnix:       row.ListedAtUnix,
			ExpectedPriceCents: row.ExpectedPriceCents,
			FloorPriceCents:    row.FloorPriceCents,
			BuyPriceCents:      row.BuyPriceCents,
			BuyShippingCents:   row.BuyShippingCents,
			SellShippingCents:  row.SellShippingCents,
		})
	}
	return candidates, total, nil
}

// GetDenoiseBatchSeries 返回指定关键词的去噪批次精确总数及最近至多 60 批（旧→新顺序）。
// DB 层按主键倒序返回新→旧，本方法在 Go 内反转为时间升序，供 BOCPD 按时间顺序消费；空结果返回非 nil 空切片。
func (r *ResaleBriefRepository) GetDenoiseBatchSeries(ctx context.Context, userID int64, keyword string) (int64, []resaleapp.DenoiseBatchPoint, error) {
	// validateErr 保存装配校验的失败原因。
	if validateErr := r.validate(); validateErr != nil {
		return 0, nil, validateErr
	}
	if r.store.ResaleDenoiseBatches == nil {
		return 0, nil, errors.New("行情去噪批次仓储未初始化")
	}
	// total、countErr 保存该关键词批次精确总数与计数失败原因。
	total, countErr := r.store.ResaleDenoiseBatches.CountBatches(ctx, userID, keyword)
	if countErr != nil {
		return 0, nil, countErr
	}
	// rows、listErr 保存最近至多 60 批（新→旧）与查询失败原因。
	rows, listErr := r.store.ResaleDenoiseBatches.ListRecentBatches(ctx, userID, keyword, resaleapp.BOCPDMaxWindowBatches)
	if listErr != nil {
		return 0, nil, listErr
	}
	// points 是反转为旧→新后的应用层批次点；初始化为空切片保证无数据时非 nil。
	points := make([]resaleapp.DenoiseBatchPoint, 0, len(rows))
	// idx 从最新一批向最旧一批遍历，把新→旧的数据库顺序反转为应用层要求的时间升序。
	for idx := len(rows) - 1; idx >= 0; idx-- {
		// row 是当前待映射的数据库批次摘要行。
		row := rows[idx]
		points = append(points, resaleapp.DenoiseBatchPoint{
			MedianCents:         row.MedianCents,
			LatestSampledAtUnix: row.LatestSampledAtUnix,
			CreatedAtUnix:       row.CreatedAtUnix,
			Degraded:            row.Degraded,
		})
	}
	return total, points, nil
}

// 编译期确认适配器满足应用层进阶模型只读数据端口。
var _ resaleapp.AdvancedModelsStore = (*ResaleBriefRepository)(nil)
