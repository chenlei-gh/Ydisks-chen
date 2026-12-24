package server

import (
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
)

// TestNewResaleProfitTotalsResponseFormatsNegativeNet 验证毛利汇总中的负净利按 FormatCents 输出带负号的两位小数。
//
// 亏损必须如实呈现：一旦传输层改用只接受非负的格式化或截断成 0，使用者会把亏损批次读成持平批次，
// 继续按同样的价格进货。预估净利与实际净利并列输出，两者不得叠加——叠加会把同一笔风险扣两次。
func TestNewResaleProfitTotalsResponseFormatsNegativeNet(t *testing.T) {
	// totals 是一组亏损汇总：毛利为负、实际损失大于 0，两者都要带负号输出。
	totals := resaleapp.ProfitTotals{
		SaleCount: 2, GrossCents: -2000, PlatformFeeCents: 180, ReturnLossCents: 360,
		EstimatedNetCents: -2540, ActualLossCents: 1500, ActualNetCents: -3680,
	}
	// response 是该汇总转换出的响应 DTO。
	response := newResaleProfitTotalsResponse(totals)
	if response.SaleCount != 2 {
		t.Fatalf("成交笔数必须原样保留: %d", response.SaleCount)
	}
	if response.Gross != "-20.00" || response.EstimatedNet != "-25.40" || response.ActualNet != "-36.80" {
		t.Fatalf("负金额必须输出带负号的两位小数: %+v", response)
	}
	if response.PlatformFee != "1.80" || response.ReturnLoss != "3.60" || response.ActualLoss != "15.00" {
		t.Fatalf("正金额必须按分转元并保留两位小数: %+v", response)
	}
}

// TestNewResaleProfitTotalsResponseZeroesEmptyTotals 验证零值汇总输出 "0.00" 而不是空串或 null。
//
// 空账期的看板必须显示 0.00：空串会让前端把「还没有成交」误当成未知字段而跳过渲染。
func TestNewResaleProfitTotalsResponseZeroesEmptyTotals(t *testing.T) {
	// response 是零值汇总转换出的响应 DTO。
	response := newResaleProfitTotalsResponse(resaleapp.ProfitTotals{})
	if response.SaleCount != 0 || response.Gross != "0.00" || response.PlatformFee != "0.00" ||
		response.ReturnLoss != "0.00" || response.EstimatedNet != "0.00" ||
		response.ActualLoss != "0.00" || response.ActualNet != "0.00" {
		t.Fatalf("零值汇总必须输出 0.00: %+v", response)
	}
}

// TestNewResaleProfitCategoryRowResponsesReturnsEmptyArray 验证 nil 与空切片输入都返回非 nil 的空数组。
//
// 三个聚合维度在「还没有成交」时都必须输出 []：输出 null 会让看板整块崩在 null 上。
func TestNewResaleProfitCategoryRowResponsesReturnsEmptyArray(t *testing.T) {
	// fromNil 是 nil 输入转换出的响应切片。
	fromNil := newResaleProfitCategoryRowResponses(nil)
	if fromNil == nil || len(fromNil) != 0 {
		t.Fatalf("nil 输入必须返回非 nil 空数组: %#v", fromNil)
	}
	// fromEmpty 是空切片输入转换出的响应切片。
	fromEmpty := newResaleProfitCategoryRowResponses([]resaleapp.ProfitCategoryRow{})
	if fromEmpty == nil || len(fromEmpty) != 0 {
		t.Fatalf("空切片输入必须返回非 nil 空数组: %#v", fromEmpty)
	}
}

// TestNewResaleProfitCategoryRowResponsesPreservesOrder 验证类目行按入参顺序转换并逐行换算汇总金额。
//
// 类目顺序由应用层按实际净利降序决定；转换层重排会让看板与核算口径对不上。
func TestNewResaleProfitCategoryRowResponsesPreservesOrder(t *testing.T) {
	// rows 是按净利降序排列的两条类目行；第二条净利为负以验证逐行换算。
	rows := []resaleapp.ProfitCategoryRow{
		{Category: "数码", Totals: resaleapp.ProfitTotals{SaleCount: 1, ActualNetCents: 7320}},
		{Category: "家电", Totals: resaleapp.ProfitTotals{SaleCount: 1, ActualNetCents: -1500}},
	}
	// responses 是转换出的响应切片。
	responses := newResaleProfitCategoryRowResponses(rows)
	if len(responses) != 2 || responses[0].Category != "数码" || responses[1].Category != "家电" {
		t.Fatalf("类目行必须按入参顺序转换: %+v", responses)
	}
	if responses[0].Totals.ActualNet != "73.20" || responses[1].Totals.ActualNet != "-15.00" {
		t.Fatalf("每行的汇总金额必须逐行换算: %q %q", responses[0].Totals.ActualNet, responses[1].Totals.ActualNet)
	}
}

// TestNewResaleProfitPurchaseRowResponsesReturnsEmptyArray 验证 nil 与空切片输入都返回非 nil 的空数组。
//
// 「该用户还没有批次」必须输出 []，否则批次表会被渲染成读取失败。
func TestNewResaleProfitPurchaseRowResponsesReturnsEmptyArray(t *testing.T) {
	// fromNil 是 nil 输入转换出的响应切片。
	fromNil := newResaleProfitPurchaseRowResponses(nil)
	if fromNil == nil || len(fromNil) != 0 {
		t.Fatalf("nil 输入必须返回非 nil 空数组: %#v", fromNil)
	}
	// fromEmpty 是空切片输入转换出的响应切片。
	fromEmpty := newResaleProfitPurchaseRowResponses([]resaleapp.ProfitPurchaseRow{})
	if fromEmpty == nil || len(fromEmpty) != 0 {
		t.Fatalf("空切片输入必须返回非 nil 空数组: %#v", fromEmpty)
	}
}

// TestNewResaleProfitPurchaseRowResponsesKeepsUnknownCostRow 验证成本不可读的批次行仍被完整转换且标记为成本未知。
//
// 采购单读不到时成交仍然必须计入毛利并标记 cost_known=false：丢弃这一行会让总账与明细对不上，
// 而隐藏标记会让使用者把「成本按 0 计入」的偏高毛利当成真实收益。
func TestNewResaleProfitPurchaseRowResponsesKeepsUnknownCostRow(t *testing.T) {
	// rows 是一条成本可读与一条成本不可读的批次行；后者标题由应用层填为「未知批次」。
	rows := []resaleapp.ProfitPurchaseRow{
		{PurchaseID: 3, Title: "二手显示器", Category: "数码", CostKnown: true,
			Totals: resaleapp.ProfitTotals{SaleCount: 1, GrossCents: 7500}},
		{PurchaseID: 9, Title: "未知批次", Category: "", CostKnown: false,
			Totals: resaleapp.ProfitTotals{SaleCount: 1, GrossCents: 18000}},
	}
	// responses 是转换出的响应切片。
	responses := newResaleProfitPurchaseRowResponses(rows)
	if len(responses) != 2 {
		t.Fatalf("两条批次行都必须被转换: %+v", responses)
	}
	if !responses[0].CostKnown || responses[0].PurchaseID != 3 || responses[0].Title != "二手显示器" {
		t.Fatalf("成本可读的批次行必须原样保留: %+v", responses[0])
	}
	if responses[1].CostKnown || responses[1].Title != "未知批次" || responses[1].Category != "" {
		t.Fatalf("成本不可读的批次行必须保留并标记为未知: %+v", responses[1])
	}
	if responses[0].Totals.Gross != "75.00" || responses[1].Totals.Gross != "180.00" {
		t.Fatalf("每行的毛利必须逐行换算: %q %q", responses[0].Totals.Gross, responses[1].Totals.Gross)
	}
}

// TestNewResaleProfitMonthRowResponsesReturnsEmptyArray 验证 nil 与空切片输入都返回非 nil 的空数组。
//
// 「该用户还没有成交月份」必须输出 []，否则月份趋势会被渲染成读取失败。
func TestNewResaleProfitMonthRowResponsesReturnsEmptyArray(t *testing.T) {
	// fromNil 是 nil 输入转换出的响应切片。
	fromNil := newResaleProfitMonthRowResponses(nil)
	if fromNil == nil || len(fromNil) != 0 {
		t.Fatalf("nil 输入必须返回非 nil 空数组: %#v", fromNil)
	}
	// fromEmpty 是空切片输入转换出的响应切片。
	fromEmpty := newResaleProfitMonthRowResponses([]resaleapp.ProfitMonthRow{})
	if fromEmpty == nil || len(fromEmpty) != 0 {
		t.Fatalf("空切片输入必须返回非 nil 空数组: %#v", fromEmpty)
	}
}

// TestNewResaleProfitMonthRowResponsesKeepsMonthFacts 验证月份行的月份文本、笔数与金额如实转换。
//
// 月份行刻意不包含实际损失：退货损失归属采购单，按类目与批次呈现，不按成交月份分摊。
// 转换层一旦补出实际损失字段，看板会把同一笔损失在月份维度重复计一次。
func TestNewResaleProfitMonthRowResponsesKeepsMonthFacts(t *testing.T) {
	// rows 是按月份倒序排列的两条月份行。
	rows := []resaleapp.ProfitMonthRow{
		{Month: "2023-12", SaleCount: 2, GrossCents: 9000, PlatformFeeCents: 90, ReturnLossCents: 180, EstimatedNetCents: 8730},
		{Month: "2023-11", SaleCount: 1, GrossCents: 7500, PlatformFeeCents: 180, ReturnLossCents: 360, EstimatedNetCents: 6960},
	}
	// responses 是转换出的响应切片。
	responses := newResaleProfitMonthRowResponses(rows)
	if len(responses) != 2 || responses[0].Month != "2023-12" || responses[1].Month != "2023-11" {
		t.Fatalf("月份行必须按入参顺序转换: %+v", responses)
	}
	if responses[0].SaleCount != 2 || responses[0].Gross != "90.00" || responses[0].PlatformFee != "0.90" ||
		responses[0].ReturnLoss != "1.80" || responses[0].EstimatedNet != "87.30" {
		t.Fatalf("月份行的笔数与金额必须如实转换: %+v", responses[0])
	}
	if responses[1].Gross != "75.00" || responses[1].EstimatedNet != "69.60" {
		t.Fatalf("第二条月份行的金额必须逐行换算: %+v", responses[1])
	}
}

// TestNewResaleProfitSummaryResponseNormalizesNilCollections 验证零值毛利结论的三个聚合切片与警示都不是 null。
//
// 三个聚合维度与警示在 OpenAPI 里都是 array：一旦输出 null，看板会整块崩在 null 上，
// 使用者只会看到白屏，看不到「还没有成交」这个真实结论。
func TestNewResaleProfitSummaryResponseNormalizesNilCollections(t *testing.T) {
	// response 是零值毛利结论转换出的响应 DTO。
	response := newResaleProfitSummaryResponse(resaleapp.ProfitSummary{})
	if response.ByCategory == nil || len(response.ByCategory) != 0 {
		t.Fatalf("类目行必须是空数组而不是 null: %#v", response.ByCategory)
	}
	if response.ByPurchase == nil || len(response.ByPurchase) != 0 {
		t.Fatalf("批次行必须是空数组而不是 null: %#v", response.ByPurchase)
	}
	if response.ByMonth == nil || len(response.ByMonth) != 0 {
		t.Fatalf("月份行必须是空数组而不是 null: %#v", response.ByMonth)
	}
	if response.Warnings == nil || len(response.Warnings) != 0 {
		t.Fatalf("警示必须是空数组而不是 null: %#v", response.Warnings)
	}
	if response.Truncated {
		t.Fatalf("零值结论不得标记为已截断: %+v", response)
	}
	if response.Totals.ActualNet != "0.00" {
		t.Fatalf("零值结论的实际净利必须输出 0.00: %q", response.Totals.ActualNet)
	}
}

// TestNewResaleProfitSummaryResponseKeepsWarningsAndTruncated 验证警示文案、截断标记与聚合内容原样转换。
//
// 截断标记为 true 时看板不得被当作完整数据；警示文案是可直接展示的中文，转换层不得改写或去重。
func TestNewResaleProfitSummaryResponseKeepsWarningsAndTruncated(t *testing.T) {
	// summary 是带两条警示、截断标记与三个聚合维度的毛利结论。
	summary := resaleapp.ProfitSummary{
		Totals:     resaleapp.ProfitTotals{SaleCount: 1, ActualNetCents: 7320},
		ByCategory: []resaleapp.ProfitCategoryRow{{Category: "数码"}},
		ByPurchase: []resaleapp.ProfitPurchaseRow{{PurchaseID: 3, Title: "二手显示器", CostKnown: true}},
		ByMonth:    []resaleapp.ProfitMonthRow{{Month: "2023-11", SaleCount: 1}},
		Truncated:  true,
		Warnings:   []string{"成交明细读取已达上限，汇总可能不完整", "有 1 笔成交的成本不可读，毛利偏高"},
	}
	// response 是该结论转换出的响应 DTO。
	response := newResaleProfitSummaryResponse(summary)
	if !response.Truncated {
		t.Fatalf("截断标记必须如实转换: %+v", response)
	}
	if len(response.Warnings) != 2 || response.Warnings[0] != "成交明细读取已达上限，汇总可能不完整" ||
		response.Warnings[1] != "有 1 笔成交的成本不可读，毛利偏高" {
		t.Fatalf("警示文案必须按原顺序原样保留: %#v", response.Warnings)
	}
	if response.Totals.ActualNet != "73.20" || len(response.ByCategory) != 1 || response.ByCategory[0].Category != "数码" ||
		len(response.ByPurchase) != 1 || response.ByPurchase[0].PurchaseID != 3 ||
		len(response.ByMonth) != 1 || response.ByMonth[0].Month != "2023-11" {
		t.Fatalf("汇总与三个聚合维度必须原样转换: %+v", response)
	}
}

// TestNewResalePressureAdviceResponseKeepsAdvice 验证压货提醒的天数、两个价格事实、建议价与说明如实转换。
//
// 提醒只提示、不改价：系统不调用任何改价接口，也不代替使用者决定是否下架，
// 因此转换层不得把建议价改写成任何「已生效」的价格语义，只能如实呈现建议与说明。
func TestNewResalePressureAdviceResponseKeepsAdvice(t *testing.T) {
	// advice 是一条压货 20 天、超阈值 13 天的降价建议。
	advice := resaleapp.PressureAdvice{
		PressureDays: 20, ThresholdDays: 7, OverDays: 13,
		ExpectedPriceCents: 18000, FloorPriceCents: 10825,
		SuggestedPriceCents: 15660, ActualDropCents: 2340,
		Reason: "已压货 20 天，超出阈值 13 天，建议下探 23.40 元",
	}
	// response 是该建议转换出的响应 DTO。
	response := newResalePressureAdviceResponse(advice)
	if response.PressureDays != 20 || response.ThresholdDays != 7 || response.OverDays != 13 {
		t.Fatalf("压货天数、阈值与超出天数必须原样保留: %+v", response)
	}
	if response.ExpectedPrice != "180.00" || response.FloorPrice != "108.25" ||
		response.SuggestedPrice != "156.60" || response.ActualDrop != "23.40" {
		t.Fatalf("四个金额必须按分转元并保留两位小数: %+v", response)
	}
	if response.Reason != "已压货 20 天，超出阈值 13 天，建议下探 23.40 元" {
		t.Fatalf("说明文案必须原样保留: %q", response.Reason)
	}
}

// TestNewResalePressureAdviceResponseFormatsUncalibratedAdvice 验证预期售价未校准时四个金额输出 0.00。
//
// 预期售价为 0 时建议价与下探幅度都必须是 0.00 并在说明里讲清「未校准」：
// 把 0 当成「免费送」或用底价顶替建议价，都会让使用者照着错误的价格改价。
func TestNewResalePressureAdviceResponseFormatsUncalibratedAdvice(t *testing.T) {
	// advice 是预期售价尚未校准的建议；建议价与下探幅度由应用层保证为 0。
	advice := resaleapp.PressureAdvice{
		PressureDays: 20, ThresholdDays: 7, OverDays: 13,
		ExpectedPriceCents: 0, FloorPriceCents: 10825,
		SuggestedPriceCents: 0, ActualDropCents: 0,
		Reason: "预期售价尚未校准，无法给出降价建议",
	}
	// response 是该建议转换出的响应 DTO。
	response := newResalePressureAdviceResponse(advice)
	if response.ExpectedPrice != "0.00" || response.SuggestedPrice != "0.00" || response.ActualDrop != "0.00" {
		t.Fatalf("未校准时预期售价、建议价与下探幅度必须都是 0.00: %+v", response)
	}
	if response.FloorPrice != "108.25" {
		t.Fatalf("冻结底价是已知事实，不得因为未校准而被清零: %q", response.FloorPrice)
	}
	if response.Reason != "预期售价尚未校准，无法给出降价建议" {
		t.Fatalf("未校准说明必须原样保留: %q", response.Reason)
	}
}

// TestNewResalePressureResponseKeepsListedFacts 验证压货提醒的上架连接键与上架时间如实转换。
//
// 上架连接键是使用者回到平台核对「压的是哪一条商品」的唯一线索；上架时间恒为正，
// 只有已上架且上架时间可知的采购单才会进入提醒列表。
func TestNewResalePressureResponseKeepsListedFacts(t *testing.T) {
	// pressure 是一条带完整上架事实的压货提醒。
	pressure := resaleapp.PurchasePressure{
		PurchaseID: 3, Title: "二手显示器", Category: "数码",
		ListedCookieID: "acc1", ListedItemID: "item-y", ListedAtUnix: 1700000000,
		Advice: resaleapp.PressureAdvice{PressureDays: 20, ThresholdDays: 7, OverDays: 13, SuggestedPriceCents: 15660},
	}
	// response 是该提醒转换出的响应 DTO。
	response := newResalePressureResponse(pressure)
	if response.PurchaseID != 3 || response.Title != "二手显示器" || response.Category != "数码" {
		t.Fatalf("采购单主键、标题与类目必须原样保留: %+v", response)
	}
	if response.ListedCookieID != "acc1" || response.ListedItemID != "item-y" || response.ListedAt != 1700000000 {
		t.Fatalf("上架连接键与上架时间必须原样保留: %+v", response)
	}
	if response.Advice.SuggestedPrice != "156.60" || response.Advice.PressureDays != 20 {
		t.Fatalf("内嵌建议必须完整转换: %+v", response.Advice)
	}
}

// TestNewResalePressureResponsesReturnsEmptyArray 验证 nil 与空切片输入都返回非 nil 的空数组。
//
// 提醒关闭（阈值为 0）或没有压货批次时必须输出 []：输出 null 会让使用者以为读取失败而去刷新页面。
func TestNewResalePressureResponsesReturnsEmptyArray(t *testing.T) {
	// fromNil 是 nil 输入转换出的响应切片。
	fromNil := newResalePressureResponses(nil)
	if fromNil == nil || len(fromNil) != 0 {
		t.Fatalf("nil 输入必须返回非 nil 空数组: %#v", fromNil)
	}
	// fromEmpty 是空切片输入转换出的响应切片。
	fromEmpty := newResalePressureResponses([]resaleapp.PurchasePressure{})
	if fromEmpty == nil || len(fromEmpty) != 0 {
		t.Fatalf("空切片输入必须返回非 nil 空数组: %#v", fromEmpty)
	}
}

// TestNewResalePressureResponsesPreservesOrder 验证多条压货提醒按入参顺序转换并逐条换算建议价。
//
// 顺序由应用层按压货天数降序决定；转换层重排会让使用者先看到压得最久的批次以外的东西。
func TestNewResalePressureResponsesPreservesOrder(t *testing.T) {
	// pressures 是按压货天数降序排列的两条提醒。
	pressures := []resaleapp.PurchasePressure{
		{PurchaseID: 9, Title: "二手显卡", Advice: resaleapp.PressureAdvice{PressureDays: 20, SuggestedPriceCents: 15660}},
		{PurchaseID: 3, Title: "二手显示器", Advice: resaleapp.PressureAdvice{PressureDays: 8, SuggestedPriceCents: 16200}},
	}
	// responses 是转换出的响应切片。
	responses := newResalePressureResponses(pressures)
	if len(responses) != 2 || responses[0].PurchaseID != 9 || responses[1].PurchaseID != 3 {
		t.Fatalf("压货提醒必须按入参顺序转换: %+v", responses)
	}
	if responses[0].Advice.SuggestedPrice != "156.60" || responses[1].Advice.SuggestedPrice != "162.00" {
		t.Fatalf("每条提醒的建议价必须逐条换算: %q %q",
			responses[0].Advice.SuggestedPrice, responses[1].Advice.SuggestedPrice)
	}
}
