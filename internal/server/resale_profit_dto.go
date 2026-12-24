package server

import (
	resaleapp "xianyu-go/internal/application/resale"
)

// resaleProfitTotalsResponse 是一组成交与退货的毛利汇总响应 DTO。
// 金额一律为元单位的两位小数字符串，且允许为负：亏损必须如实呈现，不得截断或取绝对值。
// return_loss 是按售价比例折算的退货损耗预期值，actual_loss 是已发生的实际损失；
// 两者并列呈现、不得叠加——叠加会把同一笔风险扣两次。
type resaleProfitTotalsResponse struct {
	// SaleCount 是参与统计的未退货成交笔数；已退货的成交不计入。
	SaleCount int `json:"sale_count"`
	// Gross 是毛利合计，单位为元：售价 − 买入价 − 买入运费 − 卖出运费。
	Gross string `json:"gross"`
	// PlatformFee 是平台服务费合计，单位为元，已向下取整。
	PlatformFee string `json:"platform_fee"`
	// ReturnLoss 是退货损耗预期值合计，单位为元，已向下取整。
	ReturnLoss string `json:"return_loss"`
	// EstimatedNet 是预估净利合计，单位为元：毛利 − 平台服务费 − 退货损耗。
	EstimatedNet string `json:"estimated_net"`
	// ActualLoss 是已发生的实际损失合计，单位为元，按采购单归属。
	ActualLoss string `json:"actual_loss"`
	// ActualNet 是实际净利合计，单位为元：毛利 − 平台服务费 − 实际损失。
	ActualNet string `json:"actual_net"`
}

// resaleProfitCategoryRowResponse 是按类目聚合的毛利行响应 DTO。
type resaleProfitCategoryRowResponse struct {
	// Category 是采购单类目文本；采购单读不到时为空串。
	Category string `json:"category"`
	// Totals 是该类目的毛利汇总。
	Totals resaleProfitTotalsResponse `json:"totals"`
}

// resaleProfitPurchaseRowResponse 是按批次（采购单）聚合的毛利行响应 DTO。
type resaleProfitPurchaseRowResponse struct {
	// PurchaseID 是采购单主键。
	PurchaseID int64 `json:"purchase_id"`
	// Title 是采购单标题；采购单读不到时为「未知批次」，其成交仍然计入，不得丢弃。
	Title string `json:"title"`
	// Category 是采购单类目文本；采购单读不到时为空串。
	Category string `json:"category"`
	// CostKnown 表示买入成本是否可读；为 false 时成本按 0 计入，毛利偏高，只用于提示。
	CostKnown bool `json:"cost_known"`
	// Totals 是该批次的毛利汇总。
	Totals resaleProfitTotalsResponse `json:"totals"`
}

// resaleProfitMonthRowResponse 是按成交月份聚合的毛利行响应 DTO。
// 时间维度只统计成交本身：退货损失归属采购单，按类目与批次呈现，不按成交月份分摊。
type resaleProfitMonthRowResponse struct {
	// Month 是成交月份，格式为 YYYY-MM（UTC）。
	Month string `json:"month"`
	// SaleCount 是该月的未退货成交笔数。
	SaleCount int `json:"sale_count"`
	// Gross 是该月的毛利合计，单位为元。
	Gross string `json:"gross"`
	// PlatformFee 是该月的平台服务费合计，单位为元。
	PlatformFee string `json:"platform_fee"`
	// ReturnLoss 是该月的退货损耗预期值合计，单位为元。
	ReturnLoss string `json:"return_loss"`
	// EstimatedNet 是该月的预估净利合计，单位为元。
	EstimatedNet string `json:"estimated_net"`
}

// resaleProfitSummaryResponse 是毛利看板的完整结论响应 DTO。
type resaleProfitSummaryResponse struct {
	// Totals 是全部成交与退货的汇总。
	Totals resaleProfitTotalsResponse `json:"totals"`
	// ByCategory 是按类目聚合的行，按实际净利降序。
	ByCategory []resaleProfitCategoryRowResponse `json:"by_category"`
	// ByPurchase 是按批次聚合的行，按实际净利降序。
	ByPurchase []resaleProfitPurchaseRowResponse `json:"by_purchase"`
	// ByMonth 是按成交月份聚合的行，按月份倒序。
	ByMonth []resaleProfitMonthRowResponse `json:"by_month"`
	// Truncated 表示明细读取可能已被硬上限截断；为 true 时看板不得被当作完整数据。
	Truncated bool `json:"truncated"`
	// Warnings 是可直接展示的中文警示；没有警示时为空数组。
	Warnings []string `json:"warnings"`
}

// resalePressureAdviceResponse 是单条采购单的压货提醒与降价建议响应 DTO；金额单位为元。
// 系统只提示：不调用任何改价接口，也不代替使用者决定是否下架。
type resalePressureAdviceResponse struct {
	// PressureDays 是已压货天数，从上架时间算起。
	PressureDays int `json:"pressure_days"`
	// ThresholdDays 是使用者设定的压货天数阈值。
	ThresholdDays int `json:"threshold_days"`
	// OverDays 是超出阈值的天数，恒为正。
	OverDays int `json:"over_days"`
	// ExpectedPrice 是预期售价，单位为元；"0.00" 表示尚未校准，此时建议价与下探幅度都是 "0.00"。
	ExpectedPrice string `json:"expected_price"`
	// FloorPrice 是冻结底价，单位为元；建议价不得跌破它。
	FloorPrice string `json:"floor_price"`
	// SuggestedPrice 是建议售价，单位为元；预期售价未校准时为 "0.00"。
	SuggestedPrice string `json:"suggested_price"`
	// ActualDrop 是实际建议下探幅度，单位为元，不小于 0；预期售价未校准时为 "0.00"。
	ActualDrop string `json:"actual_drop"`
	// Reason 是可直接展示的中文说明。
	Reason string `json:"reason"`
}

// resalePressureResponse 是一条压货提醒的响应 DTO。
// 上架时间恒为正：只有已上架且上架时间可知的采购单才会进入提醒列表。
type resalePressureResponse struct {
	// PurchaseID 是采购单主键。
	PurchaseID int64 `json:"purchase_id"`
	// Title 是采购单标题。
	Title string `json:"title"`
	// Category 是采购单类目文本。
	Category string `json:"category"`
	// ListedCookieID 是上架账号标识。
	ListedCookieID string `json:"listed_cookie_id"`
	// ListedItemID 是上架后的平台商品标识。
	ListedItemID string `json:"listed_item_id"`
	// ListedAt 是上架时间（Unix 秒），恒为正。
	ListedAt int64 `json:"listed_at"`
	// Advice 是压货天数与降价建议。
	Advice resalePressureAdviceResponse `json:"advice"`
}

// newResaleProfitTotalsResponse 把应用层毛利汇总转换为响应 DTO。
// 金额一律用 FormatCents：汇总值允许为负，centsDecimal 对负数会输出错误文本。
func newResaleProfitTotalsResponse(totals resaleapp.ProfitTotals) resaleProfitTotalsResponse {
	return resaleProfitTotalsResponse{
		SaleCount:    totals.SaleCount,
		Gross:        resaleapp.FormatCents(totals.GrossCents),
		PlatformFee:  resaleapp.FormatCents(totals.PlatformFeeCents),
		ReturnLoss:   resaleapp.FormatCents(totals.ReturnLossCents),
		EstimatedNet: resaleapp.FormatCents(totals.EstimatedNetCents),
		ActualLoss:   resaleapp.FormatCents(totals.ActualLossCents),
		ActualNet:    resaleapp.FormatCents(totals.ActualNetCents),
	}
}

// newResaleProfitCategoryRowResponses 把应用层类目行切片转换为响应 DTO 切片；空结果必须返回 [] 而不是 null。
func newResaleProfitCategoryRowResponses(rows []resaleapp.ProfitCategoryRow) []resaleProfitCategoryRowResponse {
	// out 预分配与入参等长的切片，保证空结果仍是非 nil 的空数组。
	out := make([]resaleProfitCategoryRowResponse, 0, len(rows))
	// row 是当前待转换的类目行。
	for _, row := range rows {
		out = append(out, resaleProfitCategoryRowResponse{
			Category: row.Category, Totals: newResaleProfitTotalsResponse(row.Totals),
		})
	}
	return out
}

// newResaleProfitPurchaseRowResponses 把应用层批次行切片转换为响应 DTO 切片；空结果必须返回 [] 而不是 null。
func newResaleProfitPurchaseRowResponses(rows []resaleapp.ProfitPurchaseRow) []resaleProfitPurchaseRowResponse {
	// out 预分配与入参等长的切片，保证空结果仍是非 nil 的空数组。
	out := make([]resaleProfitPurchaseRowResponse, 0, len(rows))
	// row 是当前待转换的批次行。
	for _, row := range rows {
		out = append(out, resaleProfitPurchaseRowResponse{
			PurchaseID: row.PurchaseID, Title: row.Title, Category: row.Category, CostKnown: row.CostKnown,
			Totals: newResaleProfitTotalsResponse(row.Totals),
		})
	}
	return out
}

// newResaleProfitMonthRowResponses 把应用层月份行切片转换为响应 DTO 切片；空结果必须返回 [] 而不是 null。
func newResaleProfitMonthRowResponses(rows []resaleapp.ProfitMonthRow) []resaleProfitMonthRowResponse {
	// out 预分配与入参等长的切片，保证空结果仍是非 nil 的空数组。
	out := make([]resaleProfitMonthRowResponse, 0, len(rows))
	// row 是当前待转换的月份行。
	for _, row := range rows {
		out = append(out, resaleProfitMonthRowResponse{
			Month: row.Month, SaleCount: row.SaleCount,
			Gross:        resaleapp.FormatCents(row.GrossCents),
			PlatformFee:  resaleapp.FormatCents(row.PlatformFeeCents),
			ReturnLoss:   resaleapp.FormatCents(row.ReturnLossCents),
			EstimatedNet: resaleapp.FormatCents(row.EstimatedNetCents),
		})
	}
	return out
}

// newResaleProfitSummaryResponse 把应用层毛利结论转换为响应 DTO。
// 三个聚合切片与警示文本都做 nil 归一化：前端按数组渲染，null 会让看板整块崩溃。
func newResaleProfitSummaryResponse(summary resaleapp.ProfitSummary) resaleProfitSummaryResponse {
	// warnings 保存非 nil 的警示文本集合；nil 输入归一化为空数组。
	warnings := summary.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	return resaleProfitSummaryResponse{
		Totals:     newResaleProfitTotalsResponse(summary.Totals),
		ByCategory: newResaleProfitCategoryRowResponses(summary.ByCategory),
		ByPurchase: newResaleProfitPurchaseRowResponses(summary.ByPurchase),
		ByMonth:    newResaleProfitMonthRowResponses(summary.ByMonth),
		Truncated:  summary.Truncated,
		Warnings:   warnings,
	}
}

// newResalePressureAdviceResponse 把应用层降价建议转换为响应 DTO。
// 金额一律用 FormatCents：预期售价与建议价来自用户录入与算术结果，可能为负，不假设非负。
func newResalePressureAdviceResponse(advice resaleapp.PressureAdvice) resalePressureAdviceResponse {
	return resalePressureAdviceResponse{
		PressureDays: advice.PressureDays, ThresholdDays: advice.ThresholdDays, OverDays: advice.OverDays,
		ExpectedPrice:  resaleapp.FormatCents(advice.ExpectedPriceCents),
		FloorPrice:     resaleapp.FormatCents(advice.FloorPriceCents),
		SuggestedPrice: resaleapp.FormatCents(advice.SuggestedPriceCents),
		ActualDrop:     resaleapp.FormatCents(advice.ActualDropCents),
		Reason:         advice.Reason,
	}
}

// newResalePressureResponse 把应用层压货提醒转换为响应 DTO。
func newResalePressureResponse(pressure resaleapp.PurchasePressure) resalePressureResponse {
	return resalePressureResponse{
		PurchaseID: pressure.PurchaseID, Title: pressure.Title, Category: pressure.Category,
		ListedCookieID: pressure.ListedCookieID, ListedItemID: pressure.ListedItemID,
		ListedAt: pressure.ListedAtUnix, Advice: newResalePressureAdviceResponse(pressure.Advice),
	}
}

// newResalePressureResponses 把应用层压货提醒切片转换为响应 DTO 切片；空结果必须返回 [] 而不是 null。
func newResalePressureResponses(pressures []resaleapp.PurchasePressure) []resalePressureResponse {
	// out 预分配与入参等长的切片，保证空结果仍是非 nil 的空数组。
	out := make([]resalePressureResponse, 0, len(pressures))
	// pressure 是当前待转换的压货提醒。
	for _, pressure := range pressures {
		out = append(out, newResalePressureResponse(pressure))
	}
	return out
}
