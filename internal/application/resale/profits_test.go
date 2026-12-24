package resale

import (
	"context"
	"errors"
	"testing"
	"time"
)

// profitFixture 聚合毛利服务测试所需的内存依赖。
type profitFixture struct {
	// service 是待测服务，now 已替换为确定性时钟。
	service *ProfitService
	// purchases 是内存采购单仓储。
	purchases *fakePurchaseRepository
	// sales 是内存销售单仓储。
	sales *fakeSaleRepository
	// returns 是内存退货仓储。
	returns *fakeReturnRepository
	// costs 是内存成本参数仓储。
	costs *fakeCostSettingsRepository
	// liquidity 是内存版已售耗时明细读取端口。
	liquidity *fakeLiquidityReader
}

// newProfitFixture 构造毛利夹具，并预置用户 1 的成本参数（费率 5% 与 3%，默认卖出运费 800 分，压货阈值 7 天）。
func newProfitFixture(t *testing.T) profitFixture {
	t.Helper()
	// purchases、sales、returns、costs 是四个内存仓储替身。
	purchases, sales, returns := newFakePurchaseRepository(), newFakeSaleRepository(), newFakeReturnRepository()
	// costs 保存成本参数；liquidity 是流动性明细读取端口。
	costs, liquidity := newFakeCostSettingsRepository(), newFakeLiquidityReader()
	costs.settings[1] = CostSettings{
		UserID: 1, PlatformFeeBps: 500, ReturnLossBps: 300,
		DefaultSellShippingCents: 800, DefaultTargetProfitCents: 2000, PressureDays: 7,
	}
	// service、err 保存 NewProfitService 的返回结果与失败原因。
	service, err := NewProfitService(purchases, sales, returns, costs, liquidity)
	if err != nil {
		t.Fatalf("NewProfitService: %v", err)
	}
	// now 固定为 fixedNowUnix，让压货天数可断言。
	service.now = func() int64 { return fixedNowUnix }
	return profitFixture{
		service: service, purchases: purchases, sales: sales,
		returns: returns, costs: costs, liquidity: liquidity,
	}
}

// monthUnix 返回指定 UTC 时刻的 Unix 秒，用于构造成交时间。
func monthUnix(year int, month time.Month, day, hour, minute int) int64 {
	return time.Date(year, month, day, hour, minute, 0, 0, time.UTC).Unix()
}

// findCategoryRow 按类目文本取出聚合行；找不到时终止当前测试。
func findCategoryRow(t *testing.T, rows []ProfitCategoryRow, category string) ProfitCategoryRow {
	t.Helper()
	// row 是当前遍历的类目聚合行。
	for _, row := range rows {
		if row.Category == category {
			return row
		}
	}
	t.Fatalf("类目聚合行缺失: category=%q rows=%+v", category, rows)
	return ProfitCategoryRow{}
}

// findPurchaseRow 按采购单主键取出批次聚合行；找不到时终止当前测试。
func findPurchaseRow(t *testing.T, rows []ProfitPurchaseRow, purchaseID int64) ProfitPurchaseRow {
	t.Helper()
	// row 是当前遍历的批次聚合行。
	for _, row := range rows {
		if row.PurchaseID == purchaseID {
			return row
		}
	}
	t.Fatalf("批次聚合行缺失: purchaseID=%d rows=%+v", purchaseID, rows)
	return ProfitPurchaseRow{}
}

// findMonthRow 按月份文本取出月度聚合行；找不到时终止当前测试。
func findMonthRow(t *testing.T, rows []ProfitMonthRow, month string) ProfitMonthRow {
	t.Helper()
	// row 是当前遍历的月度聚合行。
	for _, row := range rows {
		if row.Month == month {
			return row
		}
	}
	t.Fatalf("月度聚合行缺失: month=%q rows=%+v", month, rows)
	return ProfitMonthRow{}
}

// seedSummaryFixture 向夹具预置一套覆盖全部聚合口径的成交与退货数据。
//
// 采购单 1、2、3 可读（数码、数码、家电），采购单 98、99 读不到；
// 销售单 5 已退货必须被排除；退货 3 挂在读不到的采购单 98 上。
func seedSummaryFixture(fixture profitFixture) {
	// purchase1 是显式指定卖出运费的数码采购单。
	fixture.purchases.purchases[1] = Purchase{
		ID: 1, UserID: 1, Title: "二手显示器", Category: "数码",
		BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 800, Status: "sold",
	}
	// purchase2 是卖出运费为 0、必须沿用默认值的数码采购单。
	fixture.purchases.purchases[2] = Purchase{
		ID: 2, UserID: 1, Title: "二手手机", Category: "数码",
		BuyPriceCents: 20000, Status: "sold",
	}
	// purchase3 是家电类目、卖出运费与默认不同的采购单。
	fixture.purchases.purchases[3] = Purchase{
		ID: 3, UserID: 1, Title: "电饭煲", Category: "家电",
		BuyPriceCents: 5000, SellShippingCents: 300, Status: "sold",
	}
	fixture.sales.sales[1] = Sale{ID: 1, UserID: 1, PurchaseID: 1, OrderID: "o1", AmountCents: 20000, SoldAtUnix: monthUnix(2024, time.January, 15, 12, 0)}
	fixture.sales.sales[2] = Sale{ID: 2, UserID: 1, PurchaseID: 2, OrderID: "o2", AmountCents: 30000, SoldAtUnix: monthUnix(2024, time.February, 10, 12, 0)}
	// sale3 的成交时间落在 UTC 一月最后一刻，用于验证月份按 UTC 而非本地时区归集。
	fixture.sales.sales[3] = Sale{ID: 3, UserID: 1, PurchaseID: 3, OrderID: "o3", AmountCents: 10000, SoldAtUnix: monthUnix(2024, time.January, 31, 23, 30)}
	// sale4 挂在读不到的采购单 99 上：成交必须保留，成本按 0 计入并另行警示。
	fixture.sales.sales[4] = Sale{ID: 4, UserID: 1, PurchaseID: 99, OrderID: "o4", AmountCents: 15000, SoldAtUnix: monthUnix(2024, time.March, 5, 12, 0)}
	// sale5 已退货：不代表正常毛利，必须被完整排除，其成交月份四月不得出现。
	fixture.sales.sales[5] = Sale{ID: 5, UserID: 1, PurchaseID: 1, OrderID: "o5", AmountCents: 25000, Returned: true, SoldAtUnix: monthUnix(2024, time.April, 1, 0, 0)}
	fixture.returns.returns[1] = Return{ID: 1, UserID: 1, PurchaseID: 1, SaleID: 1, Kind: "sell_return", ActualLossCents: 3000, OccurredAtUnix: 100}
	// return2 是买入退款：没有销售单，损失同样必须计入。
	fixture.returns.returns[2] = Return{ID: 2, UserID: 1, PurchaseID: 2, Kind: "buy_refund", ActualLossCents: 700, OccurredAtUnix: 200}
	// return3 挂在读不到的采购单 98 上：实际损失不得被丢弃。
	fixture.returns.returns[3] = Return{ID: 3, UserID: 1, PurchaseID: 98, Kind: "buy_refund", ActualLossCents: 200, OccurredAtUnix: 300}
}

// TestSummarizeProfitsAggregatesEveryDimension 验证毛利看板三个维度的完整口径：
// 只统计未退货成交、退货实际损失按采购单归属并全部计入、月份按 UTC 归集、未知成本成交不得丢弃。
func TestSummarizeProfitsAggregatesEveryDimension(t *testing.T) {
	// fixture 是本次测试的毛利夹具。
	fixture := newProfitFixture(t)
	seedSummaryFixture(fixture)
	// summary、err 保存看板结论与失败原因。
	summary, err := fixture.service.SummarizeProfits(context.Background(), 1)
	if err != nil {
		t.Fatalf("SummarizeProfits: %v", err)
	}
	// wantTotals 是按本包唯一毛利口径推出的全量汇总。
	wantTotals := ProfitTotals{
		SaleCount: 4, GrossCents: 36800, PlatformFeeCents: 3750, ReturnLossCents: 2250,
		EstimatedNetCents: 30800, ActualLossCents: 3900, ActualNetCents: 29150,
	}
	if summary.Totals != wantTotals {
		t.Fatalf("全量汇总异常: got=%+v want=%+v", summary.Totals, wantTotals)
	}
	if summary.Truncated {
		t.Fatalf("明细远未达上限时不得标记截断: %+v", summary)
	}
	if len(summary.Warnings) != 1 || !containsWarning(summary.Warnings, "有 1 笔成交的采购单已不存在") {
		t.Fatalf("未知成本警示异常: %+v", summary.Warnings)
	}
	// wantCategory 是按类目推出的期望聚合；空串类目承接读不到采购单的成交与退货。
	wantCategory := map[string]ProfitTotals{
		"数码": {SaleCount: 2, GrossCents: 17900, PlatformFeeCents: 2500, ReturnLossCents: 1500, EstimatedNetCents: 13900, ActualLossCents: 3700, ActualNetCents: 11700},
		"家电": {SaleCount: 1, GrossCents: 4700, PlatformFeeCents: 500, ReturnLossCents: 300, EstimatedNetCents: 3900, ActualLossCents: 0, ActualNetCents: 4200},
		"":   {SaleCount: 1, GrossCents: 14200, PlatformFeeCents: 750, ReturnLossCents: 450, EstimatedNetCents: 13000, ActualLossCents: 200, ActualNetCents: 13250},
	}
	if len(summary.ByCategory) != len(wantCategory) {
		t.Fatalf("类目行数异常: got=%d want=%d rows=%+v", len(summary.ByCategory), len(wantCategory), summary.ByCategory)
	}
	// category、want 是当前遍历的期望类目与期望聚合。
	for category, want := range wantCategory {
		// got 是该类目的实际聚合行。
		got := findCategoryRow(t, summary.ByCategory, category)
		if got.Totals != want {
			t.Fatalf("类目聚合异常: category=%q got=%+v want=%+v", category, got.Totals, want)
		}
	}
	// wantPurchase 是按批次推出的期望聚合；采购单 98 只有退货没有成交，仍然必须出现。
	wantPurchase := map[int64]ProfitTotals{
		1:  {SaleCount: 1, GrossCents: 8700, PlatformFeeCents: 1000, ReturnLossCents: 600, EstimatedNetCents: 7100, ActualLossCents: 3000, ActualNetCents: 4700},
		2:  {SaleCount: 1, GrossCents: 9200, PlatformFeeCents: 1500, ReturnLossCents: 900, EstimatedNetCents: 6800, ActualLossCents: 700, ActualNetCents: 7000},
		3:  {SaleCount: 1, GrossCents: 4700, PlatformFeeCents: 500, ReturnLossCents: 300, EstimatedNetCents: 3900, ActualLossCents: 0, ActualNetCents: 4200},
		99: {SaleCount: 1, GrossCents: 14200, PlatformFeeCents: 750, ReturnLossCents: 450, EstimatedNetCents: 13000, ActualLossCents: 0, ActualNetCents: 13450},
		98: {SaleCount: 0, GrossCents: 0, PlatformFeeCents: 0, ReturnLossCents: 0, EstimatedNetCents: 0, ActualLossCents: 200, ActualNetCents: -200},
	}
	if len(summary.ByPurchase) != len(wantPurchase) {
		t.Fatalf("批次行数异常: got=%d want=%d rows=%+v", len(summary.ByPurchase), len(wantPurchase), summary.ByPurchase)
	}
	// purchaseID、want 是当前遍历的期望采购单主键与期望聚合。
	for purchaseID, want := range wantPurchase {
		// got 是该批次的实际聚合行。
		got := findPurchaseRow(t, summary.ByPurchase, purchaseID)
		if got.Totals != want {
			t.Fatalf("批次聚合异常: purchaseID=%d got=%+v want=%+v", purchaseID, got.Totals, want)
		}
	}
	// knownRow 是采购单可读的批次行；标题与类目必须来自采购单且成本已知。
	knownRow := findPurchaseRow(t, summary.ByPurchase, 1)
	if knownRow.Title != "二手显示器" || knownRow.Category != "数码" || !knownRow.CostKnown {
		t.Fatalf("可读采购单的批次行异常: %+v", knownRow)
	}
	// unknownRow 是采购单读不到的批次行；必须用占位名、空类目并标记成本未知。
	unknownRow := findPurchaseRow(t, summary.ByPurchase, 99)
	if unknownRow.Title != unknownPurchaseTitle || unknownRow.Category != "" || unknownRow.CostKnown {
		t.Fatalf("读不到采购单的批次行异常: %+v", unknownRow)
	}
	// wantMonth 是按成交月份推出的期望聚合；时间维度只统计成交，不含实际损失。
	wantMonth := map[string]ProfitMonthRow{
		"2024-01": {Month: "2024-01", SaleCount: 2, GrossCents: 13400, PlatformFeeCents: 1500, ReturnLossCents: 900, EstimatedNetCents: 11000},
		"2024-02": {Month: "2024-02", SaleCount: 1, GrossCents: 9200, PlatformFeeCents: 1500, ReturnLossCents: 900, EstimatedNetCents: 6800},
		"2024-03": {Month: "2024-03", SaleCount: 1, GrossCents: 14200, PlatformFeeCents: 750, ReturnLossCents: 450, EstimatedNetCents: 13000},
	}
	if len(summary.ByMonth) != len(wantMonth) {
		t.Fatalf("月度行数异常: got=%d want=%d rows=%+v", len(summary.ByMonth), len(wantMonth), summary.ByMonth)
	}
	// month、want 是当前遍历的期望月份与期望聚合。
	for month, want := range wantMonth {
		// got 是该月份的实际聚合行。
		got := findMonthRow(t, summary.ByMonth, month)
		if got != want {
			t.Fatalf("月度聚合异常: month=%q got=%+v want=%+v", month, got, want)
		}
	}
}

// TestSummarizeProfitsExcludesReturnedSales 验证已退货成交被完整排除：
// 退货成交不代表正常毛利，其成交月份不得出现，其金额不得进入任何维度的毛利。
func TestSummarizeProfitsExcludesReturnedSales(t *testing.T) {
	// fixture 是本次测试的毛利夹具。
	fixture := newProfitFixture(t)
	// purchase 是成本已知的采购单。
	fixture.purchases.purchases[1] = Purchase{
		ID: 1, UserID: 1, Title: "二手显示器", Category: "数码",
		BuyPriceCents: 10000, SellShippingCents: 800, Status: "sold",
	}
	fixture.sales.sales[1] = Sale{ID: 1, UserID: 1, PurchaseID: 1, OrderID: "o1", AmountCents: 20000, SoldAtUnix: monthUnix(2024, time.January, 15, 12, 0)}
	fixture.sales.sales[2] = Sale{ID: 2, UserID: 1, PurchaseID: 1, OrderID: "o2", AmountCents: 99000, Returned: true, SoldAtUnix: monthUnix(2024, time.February, 15, 12, 0)}
	// summary、err 保存看板结论与失败原因。
	summary, err := fixture.service.SummarizeProfits(context.Background(), 1)
	if err != nil {
		t.Fatalf("SummarizeProfits: %v", err)
	}
	if summary.Totals.SaleCount != 1 || summary.Totals.GrossCents != 9200 {
		t.Fatalf("已退货成交不得计入汇总: %+v", summary.Totals)
	}
	if len(summary.ByMonth) != 1 || summary.ByMonth[0].Month != "2024-01" {
		t.Fatalf("已退货成交的月份不得出现: %+v", summary.ByMonth)
	}
	if len(summary.ByPurchase) != 1 || summary.ByPurchase[0].Totals.SaleCount != 1 {
		t.Fatalf("批次维度不得计入已退货成交: %+v", summary.ByPurchase)
	}
}

// TestSummarizeProfitsNeverAddsReturnLossToActualLoss 验证预期损耗与实际损失并列而不叠加：
// 退货损耗是按售价比例的预期值，实际损失是已发生事实，两者不得相加。
func TestSummarizeProfitsNeverAddsReturnLossToActualLoss(t *testing.T) {
	// fixture 是本次测试的毛利夹具。
	fixture := newProfitFixture(t)
	fixture.purchases.purchases[1] = Purchase{
		ID: 1, UserID: 1, Title: "二手显示器", Category: "数码",
		BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 800, Status: "sold",
	}
	fixture.sales.sales[1] = Sale{ID: 1, UserID: 1, PurchaseID: 1, OrderID: "o1", AmountCents: 20000, SoldAtUnix: 100}
	fixture.returns.returns[1] = Return{ID: 1, UserID: 1, PurchaseID: 1, SaleID: 1, Kind: "sell_return", ActualLossCents: 4000, OccurredAtUnix: 200}
	// summary、err 保存看板结论与失败原因。
	summary, err := fixture.service.SummarizeProfits(context.Background(), 1)
	if err != nil {
		t.Fatalf("SummarizeProfits: %v", err)
	}
	// totals 是全量汇总；退货损耗预期值 600 与实际损失 4000 必须分列。
	totals := summary.Totals
	if totals.ReturnLossCents != 600 || totals.ActualLossCents != 4000 {
		t.Fatalf("预期损耗与实际损失必须分列: %+v", totals)
	}
	if totals.ActualNetCents != totals.GrossCents-totals.PlatformFeeCents-totals.ActualLossCents {
		t.Fatalf("实际净利不得叠加预期损耗: %+v", totals)
	}
	if totals.EstimatedNetCents != totals.GrossCents-totals.PlatformFeeCents-totals.ReturnLossCents {
		t.Fatalf("预估净利不得叠加实际损失: %+v", totals)
	}
}

// TestSummarizeProfitsMonthsUseUTC 验证成交月份按 UTC 归集：
// 落在 UTC 月末最后一刻的成交必须归入 UTC 当月，不能按本地时区推到次月。
func TestSummarizeProfitsMonthsUseUTC(t *testing.T) {
	// fixture 是本次测试的毛利夹具。
	fixture := newProfitFixture(t)
	fixture.purchases.purchases[1] = Purchase{ID: 1, UserID: 1, Title: "批次", Category: "数码", Status: "sold"}
	// boundaryAt 是 UTC 一月最后一刻；东八区已是二月一日，月份归集必须仍按 UTC。
	boundaryAt := monthUnix(2024, time.January, 31, 23, 30)
	// monthStartAt 是 UTC 二月第一刻，作为对照。
	monthStartAt := monthUnix(2024, time.February, 1, 0, 30)
	fixture.sales.sales[1] = Sale{ID: 1, UserID: 1, PurchaseID: 1, OrderID: "o1", AmountCents: 100, SoldAtUnix: boundaryAt}
	fixture.sales.sales[2] = Sale{ID: 2, UserID: 1, PurchaseID: 1, OrderID: "o2", AmountCents: 100, SoldAtUnix: monthStartAt}
	// summary、err 保存看板结论与失败原因。
	summary, err := fixture.service.SummarizeProfits(context.Background(), 1)
	if err != nil {
		t.Fatalf("SummarizeProfits: %v", err)
	}
	if len(summary.ByMonth) != 2 {
		t.Fatalf("两个 UTC 月份必须各占一行: %+v", summary.ByMonth)
	}
	if summary.ByMonth[0].Month != "2024-02" || summary.ByMonth[1].Month != "2024-01" {
		t.Fatalf("月份必须按 UTC 归集且倒序: %+v", summary.ByMonth)
	}
	if summary.ByMonth[1].SaleCount != 1 {
		t.Fatalf("UTC 月末成交必须归入一月: %+v", summary.ByMonth[1])
	}
}

// TestSummarizeProfitsSortsEveryDimension 验证三个维度的排序：
// 类目与批次按实际净利降序（同值按名称或主键升序），月份按时间倒序。
func TestSummarizeProfitsSortsEveryDimension(t *testing.T) {
	// fixture 是本次测试的毛利夹具。
	fixture := newProfitFixture(t)
	// 四个批次的类目各不相同：批次 1 与批次 2 净利相同，用于验证次级排序。
	fixture.purchases.purchases[1] = Purchase{ID: 1, UserID: 1, Title: "批次一", Category: "家电", Status: "sold"}
	fixture.purchases.purchases[2] = Purchase{ID: 2, UserID: 1, Title: "批次二", Category: "数码", Status: "sold"}
	fixture.purchases.purchases[3] = Purchase{ID: 3, UserID: 1, Title: "批次三", Category: "服饰", Status: "sold"}
	fixture.purchases.purchases[4] = Purchase{ID: 4, UserID: 1, Title: "批次四", Category: "玩具", Status: "sold"}
	// 批次 1 与批次 2 实际净利同为 1100；批次 3 为 625；批次 4 为负。
	fixture.sales.sales[1] = Sale{ID: 1, UserID: 1, PurchaseID: 1, OrderID: "o1", AmountCents: 2000, SoldAtUnix: monthUnix(2024, time.January, 5, 0, 0)}
	fixture.sales.sales[2] = Sale{ID: 2, UserID: 1, PurchaseID: 2, OrderID: "o2", AmountCents: 2000, SoldAtUnix: monthUnix(2024, time.March, 5, 0, 0)}
	fixture.sales.sales[3] = Sale{ID: 3, UserID: 1, PurchaseID: 3, OrderID: "o3", AmountCents: 1500, SoldAtUnix: monthUnix(2024, time.February, 5, 0, 0)}
	fixture.sales.sales[4] = Sale{ID: 4, UserID: 1, PurchaseID: 4, OrderID: "o4", AmountCents: 100, SoldAtUnix: monthUnix(2023, time.December, 5, 0, 0)}
	// summary、err 保存看板结论与失败原因。
	summary, err := fixture.service.SummarizeProfits(context.Background(), 1)
	if err != nil {
		t.Fatalf("SummarizeProfits: %v", err)
	}
	// wantCategories 是期望的类目次序：净利同为 1100 的两类按类目文本字节序升序（「家」U+5BB6 < 「数」U+6570），
	// 其后是净利 625 的服饰，最后是净利为负的玩具。
	wantCategories := []string{"家电", "数码", "服饰", "玩具"}
	if len(summary.ByCategory) != len(wantCategories) {
		t.Fatalf("类目行数异常: %+v", summary.ByCategory)
	}
	// index 是当前遍历的期望位置。
	for index := range wantCategories {
		if summary.ByCategory[index].Category != wantCategories[index] {
			t.Fatalf("类目排序异常: got=%+v want=%v", summary.ByCategory, wantCategories)
		}
	}
	// wantPurchases 是期望的批次次序：净利同为 1100 的两个批次按主键升序。
	wantPurchases := []int64{1, 2, 3, 4}
	if len(summary.ByPurchase) != len(wantPurchases) {
		t.Fatalf("批次行数异常: %+v", summary.ByPurchase)
	}
	// index 是当前遍历的期望位置。
	for index := range wantPurchases {
		if summary.ByPurchase[index].PurchaseID != wantPurchases[index] {
			t.Fatalf("批次排序异常: got=%+v want=%v", summary.ByPurchase, wantPurchases)
		}
	}
	// wantMonths 是期望的月份次序：按时间倒序。
	wantMonths := []string{"2024-03", "2024-02", "2024-01", "2023-12"}
	if len(summary.ByMonth) != len(wantMonths) {
		t.Fatalf("月度行数异常: %+v", summary.ByMonth)
	}
	// index 是当前遍历的期望位置。
	for index := range wantMonths {
		if summary.ByMonth[index].Month != wantMonths[index] {
			t.Fatalf("月份排序异常: got=%+v want=%v", summary.ByMonth, wantMonths)
		}
	}
}

// TestSummarizeProfitsTruncationBoundary 验证明细硬上限的截断判定：
// 条数达到上限即标记截断并给出警示，少一条即视为完整。
func TestSummarizeProfitsTruncationBoundary(t *testing.T) {
	// cases 是「销售单条数、退货条数、是否期望截断」四种边界组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// saleCount 是预置的销售单条数。
		saleCount int
		// returnCount 是预置的退货条数。
		returnCount int
		// wantTruncated 是期望的截断标记。
		wantTruncated bool
	}{
		{name: "销售单达到上限", saleCount: profitDetailHardLimit, returnCount: 0, wantTruncated: true},
		{name: "销售单少一条", saleCount: profitDetailHardLimit - 1, returnCount: 0, wantTruncated: false},
		{name: "退货达到上限", saleCount: 0, returnCount: profitDetailHardLimit, wantTruncated: true},
		{name: "退货少一条", saleCount: 0, returnCount: profitDetailHardLimit - 1, wantTruncated: false},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newProfitFixture(t)
			fixture.purchases.purchases[1] = Purchase{ID: 1, UserID: 1, Title: "批次", Category: "数码", Status: "sold"}
			// index 是当前填充的序号。
			for index := range testCase.saleCount {
				fixture.sales.sales[int64(index+1)] = Sale{
					ID: int64(index + 1), UserID: 1, PurchaseID: 1,
					OrderID: "order-" + FormatCents(int64(index)), AmountCents: 100, SoldAtUnix: int64(index + 1),
				}
			}
			// index 是当前填充的序号。
			for index := range testCase.returnCount {
				fixture.returns.returns[int64(index+1)] = Return{
					ID: int64(index + 1), UserID: 1, PurchaseID: 1,
					Kind: "buy_refund", ActualLossCents: 1, OccurredAtUnix: int64(index + 1),
				}
			}
			// summary、err 保存看板结论与失败原因。
			summary, err := fixture.service.SummarizeProfits(context.Background(), 1)
			if err != nil {
				t.Fatalf("SummarizeProfits: %v", err)
			}
			if summary.Truncated != testCase.wantTruncated {
				t.Fatalf("截断标记异常: got=%v want=%v", summary.Truncated, testCase.wantTruncated)
			}
			if testCase.wantTruncated && !containsWarning(summary.Warnings, "明细读取已达上限") {
				t.Fatalf("截断必须给出警示: %+v", summary.Warnings)
			}
			if !testCase.wantTruncated && containsWarning(summary.Warnings, "明细读取已达上限") {
				t.Fatalf("未截断不得给出截断警示: %+v", summary.Warnings)
			}
		})
	}
}

// TestSummarizeProfitsWithoutAnyData 验证没有任何明细时的空看板形态：
// 三个维度与警示都必须是空切片而不是 nil，汇总必须是零值且不报错。
func TestSummarizeProfitsWithoutAnyData(t *testing.T) {
	// fixture 是本次测试的毛利夹具；未预置任何采购单、销售单与退货。
	fixture := newProfitFixture(t)
	// summary、err 保存看板结论与失败原因。
	summary, err := fixture.service.SummarizeProfits(context.Background(), 1)
	if err != nil {
		t.Fatalf("SummarizeProfits: %v", err)
	}
	if summary.Totals != (ProfitTotals{}) {
		t.Fatalf("无明细时汇总必须是零值: %+v", summary.Totals)
	}
	if summary.ByCategory == nil || len(summary.ByCategory) != 0 ||
		summary.ByPurchase == nil || len(summary.ByPurchase) != 0 ||
		summary.ByMonth == nil || len(summary.ByMonth) != 0 ||
		summary.Warnings == nil || len(summary.Warnings) != 0 {
		t.Fatalf("无明细时各维度必须是空切片而不是 nil: %+v", summary)
	}
	if summary.Truncated {
		t.Fatalf("无明细时不得标记截断: %+v", summary)
	}
}

// TestSummarizeProfitsFallsBackToZeroCostSettings 验证从未保存过成本参数时回落到零值默认：
// 缺失成本参数不是错误，看板必须按零费率出数而不是拒绝。
func TestSummarizeProfitsFallsBackToZeroCostSettings(t *testing.T) {
	// fixture 是本次测试的毛利夹具；成本参数仓储为空，模拟用户从未保存过。
	fixture := newProfitFixture(t)
	delete(fixture.costs.settings, 1)
	fixture.purchases.purchases[1] = Purchase{ID: 1, UserID: 1, Title: "批次", Category: "数码", BuyPriceCents: 10000, SellShippingCents: 800, Status: "sold"}
	fixture.sales.sales[1] = Sale{ID: 1, UserID: 1, PurchaseID: 1, OrderID: "o1", AmountCents: 20000, SoldAtUnix: 100}
	// summary、err 保存看板结论与失败原因。
	summary, err := fixture.service.SummarizeProfits(context.Background(), 1)
	if err != nil {
		t.Fatalf("从未保存过成本参数不得报错: %v", err)
	}
	if summary.Totals.PlatformFeeCents != 0 || summary.Totals.ReturnLossCents != 0 || summary.Totals.GrossCents != 9200 {
		t.Fatalf("零费率下的汇总异常: %+v", summary.Totals)
	}
}

// TestSummarizeProfitsPropagatesReadErrors 验证四处明细读取失败都原样返回：
// 任何一处读不到都不能静默出数，否则看板会给出看似完整的错误结论。
func TestSummarizeProfitsPropagatesReadErrors(t *testing.T) {
	// readErr 是模拟的明细读取故障。
	readErr := errors.New("模拟明细读取失败")
	// cases 是「名称、故障注入函数」四种读取故障组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// inject 把故障注入对应仓储。
		inject func(fixture profitFixture)
	}{
		{name: "成本参数读取失败", inject: func(fixture profitFixture) { fixture.costs.getErr = readErr }},
		{name: "采购单读取失败", inject: func(fixture profitFixture) { fixture.purchases.listErr = readErr }},
		{name: "销售单读取失败", inject: func(fixture profitFixture) { fixture.sales.listErr = readErr }},
		{name: "退货读取失败", inject: func(fixture profitFixture) { fixture.returns.listErr = readErr }},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newProfitFixture(t)
			seedSummaryFixture(fixture)
			testCase.inject(fixture)
			// _, err 保存看板的失败原因。
			_, err := fixture.service.SummarizeProfits(context.Background(), 1)
			if !errors.Is(err, readErr) {
				t.Fatalf("读取故障必须原样返回: want=%v got=%v", readErr, err)
			}
		})
	}
}

// TestProfitInputForSellShippingFallback 验证单笔毛利输入的组装口径：
// 卖出运费为 0 时沿用成本参数默认值，其余字段一律原样传递。
func TestProfitInputForSellShippingFallback(t *testing.T) {
	// settings 是本次组装使用的成本参数。
	settings := CostSettings{UserID: 1, PlatformFeeBps: 500, ReturnLossBps: 300, DefaultSellShippingCents: 800}
	// cases 是「名称、采购单、期望卖出运费」两种组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// purchase 是本次组装使用的采购单。
		purchase Purchase
		// wantSellShippingCents 是期望的卖出运费，单位为分。
		wantSellShippingCents int64
	}{
		{name: "卖出运费为 0 沿用默认", purchase: Purchase{BuyPriceCents: 10000, BuyShippingCents: 500}, wantSellShippingCents: 800},
		{name: "卖出运费显式值优先", purchase: Purchase{BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 300}, wantSellShippingCents: 300},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// input 是组装出的单笔毛利输入。
			input := profitInputFor(Sale{AmountCents: 20000}, testCase.purchase, settings)
			// want 是按口径推出的期望输入。
			want := ProfitInput{
				SaleAmountCents: 20000, BuyPriceCents: 10000, BuyShippingCents: 500,
				SellShippingCents: testCase.wantSellShippingCents, PlatformFeeBps: 500, ReturnLossBps: 300,
			}
			if input != want {
				t.Fatalf("单笔毛利输入异常: got=%+v want=%+v", input, want)
			}
		})
	}
}

// TestListPressuresOnlyListsOverdueListedPurchases 验证压货提醒的筛选口径：
// 只列已上架且上架时间非 0 且超过阈值的采购单，并按压货天数降序、同天数主键倒序。
func TestListPressuresOnlyListsOverdueListedPurchases(t *testing.T) {
	// fixture 是本次测试的毛利夹具；阈值 7 天。
	fixture := newProfitFixture(t)
	// overdue 是压货 10 天的采购单。
	overdue := listedPurchase(1)
	overdue.ExpectedPriceCents, overdue.FloorPriceCents = 20000, 14457
	overdue.ListedAtUnix = fixedNowUnix - 10*secondsPerDay
	fixture.purchases.purchases[1] = overdue
	// longest 是压货 20 天的采购单，必须排在最前。
	longest := listedPurchase(2)
	longest.ExpectedPriceCents, longest.FloorPriceCents = 30000, 20000
	longest.ListedAtUnix = fixedNowUnix - 20*secondsPerDay
	fixture.purchases.purchases[2] = longest
	// sameDays 是与采购单 1 压货天数相同的采购单；同天数按主键倒序排在采购单 1 之后。
	sameDays := listedPurchase(3)
	sameDays.ExpectedPriceCents, sameDays.FloorPriceCents = 20000, 14457
	sameDays.ListedAtUnix = fixedNowUnix - 10*secondsPerDay
	fixture.purchases.purchases[3] = sameDays
	// withinThreshold 是压货 7 天、恰好等于阈值不得提醒的采购单。
	withinThreshold := listedPurchase(4)
	withinThreshold.ListedAtUnix = fixedNowUnix - 7*secondsPerDay
	fixture.purchases.purchases[4] = withinThreshold
	// sold 是已售出的采购单，不得提醒。
	sold := listedPurchase(5)
	sold.Status, sold.ListedAtUnix = "sold", fixedNowUnix-30*secondsPerDay
	fixture.purchases.purchases[5] = sold
	// missingListedAt 是上架时间为 0 的历史行，不得按创建时间顶替。
	missingListedAt := listedPurchase(6)
	missingListedAt.ListedAtUnix = 0
	fixture.purchases.purchases[6] = missingListedAt
	// futureListed 是上架时间晚于当前时间的时钟回拨行，不得提醒。
	futureListed := listedPurchase(7)
	futureListed.ListedAtUnix = fixedNowUnix + secondsPerDay
	fixture.purchases.purchases[7] = futureListed
	// uncalibrated 是预期售价未校准的压货采购单：必须提醒但不给建议价。
	uncalibrated := listedPurchase(8)
	uncalibrated.ExpectedPriceCents, uncalibrated.FloorPriceCents = 0, 14457
	uncalibrated.ListedAtUnix = fixedNowUnix - 9*secondsPerDay
	fixture.purchases.purchases[8] = uncalibrated
	// pressures、err 保存压货提醒与失败原因。
	pressures, err := fixture.service.ListPressures(context.Background(), 1)
	if err != nil {
		t.Fatalf("ListPressures: %v", err)
	}
	// wantOrder 是期望的提醒次序：压货天数降序，同天数主键倒序。
	wantOrder := []int64{2, 3, 1, 8}
	if len(pressures) != len(wantOrder) {
		t.Fatalf("提醒条数异常: got=%d want=%d rows=%+v", len(pressures), len(wantOrder), pressures)
	}
	// index 是当前遍历的期望位置。
	for index := range wantOrder {
		if pressures[index].PurchaseID != wantOrder[index] {
			t.Fatalf("提醒排序异常: got=%+v want=%v", pressures, wantOrder)
		}
	}
	// first 是压货最久的提醒；建议价按每超一天下探 1% 并受冻结底价约束。
	first := pressures[0]
	// wantFirstAdvice 是按 20 天压货、超出 13 天推出的期望建议。
	wantFirstAdvice := PressureAdvice{
		PressureDays: 20, ThresholdDays: 7, OverDays: 13,
		ExpectedPriceCents: 30000, FloorPriceCents: 20000,
		SuggestedPriceCents: 26100, ActualDropCents: 3900,
		Reason: first.Advice.Reason,
	}
	if first.Advice != wantFirstAdvice {
		t.Fatalf("压货建议异常: got=%+v want=%+v", first.Advice, wantFirstAdvice)
	}
	if first.Title != longest.Title || first.Category != longest.Category ||
		first.ListedCookieID != longest.ListedCookieID || first.ListedItemID != longest.ListedItemID ||
		first.ListedAtUnix != longest.ListedAtUnix {
		t.Fatalf("提醒必须携带采购单的上架事实: %+v", first)
	}
	// uncalibratedRow 是未校准的提醒；必须提醒但建议价为 0。
	uncalibratedRow := pressures[len(pressures)-1]
	if uncalibratedRow.PurchaseID != 8 || uncalibratedRow.Advice.SuggestedPriceCents != 0 || uncalibratedRow.Advice.ActualDropCents != 0 {
		t.Fatalf("未校准的采购单必须提醒但不给建议价: %+v", uncalibratedRow)
	}
}

// TestListPressuresWithoutThreshold 验证阈值为 0 或负数时关闭提醒：
// 必须返回不报错的空列表而不是 nil，使用者关闭提醒后不应收到任何提示。
func TestListPressuresWithoutThreshold(t *testing.T) {
	// cases 是「阈值」两种关闭提醒的取值。
	cases := []int{0, -1}
	// threshold 是当前遍历的压货阈值。
	for _, threshold := range cases {
		// fixture 是本次测试的毛利夹具。
		fixture := newProfitFixture(t)
		// settings 是把压货阈值替换为当前取值后的成本参数。
		settings := fixture.costs.settings[1]
		settings.PressureDays = threshold
		fixture.costs.settings[1] = settings
		// overdue 是压货 30 天的采购单；阈值关闭后不得提醒。
		overdue := listedPurchase(1)
		overdue.ExpectedPriceCents, overdue.FloorPriceCents, overdue.ListedAtUnix = 20000, 14457, fixedNowUnix-30*secondsPerDay
		fixture.purchases.purchases[1] = overdue
		// pressures、err 保存压货提醒与失败原因。
		pressures, err := fixture.service.ListPressures(context.Background(), 1)
		if err != nil || pressures == nil || len(pressures) != 0 {
			t.Fatalf("阈值关闭时必须返回不报错的空列表: threshold=%d rows=%+v err=%v", threshold, pressures, err)
		}
	}
}

// TestListPressuresPropagatesReadErrors 验证成本参数与采购单读取失败都原样返回：
// 读不到阈值或上架时间就给出提醒会误导使用者，必须报错。
func TestListPressuresPropagatesReadErrors(t *testing.T) {
	// readErr 是模拟的明细读取故障。
	readErr := errors.New("模拟明细读取失败")
	// cases 是「名称、故障注入函数」两种读取故障组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// inject 把故障注入对应仓储。
		inject func(fixture profitFixture)
	}{
		{name: "成本参数读取失败", inject: func(fixture profitFixture) { fixture.costs.getErr = readErr }},
		{name: "采购单读取失败", inject: func(fixture profitFixture) { fixture.purchases.listErr = readErr }},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newProfitFixture(t)
			testCase.inject(fixture)
			// _, err 保存压货提醒的失败原因。
			_, err := fixture.service.ListPressures(context.Background(), 1)
			if !errors.Is(err, readErr) {
				t.Fatalf("读取故障必须原样返回: want=%v got=%v", readErr, err)
			}
		})
	}
}

// TestListPressuresIsolatesUsers 验证压货提醒按用户隔离：
// 别人的采购单不得出现在提醒里，否则会暴露别人的成本与上架信息。
func TestListPressuresIsolatesUsers(t *testing.T) {
	// fixture 是本次测试的毛利夹具。
	fixture := newProfitFixture(t)
	// own 是用户 1 的压货采购单。
	own := listedPurchase(1)
	own.ExpectedPriceCents, own.FloorPriceCents, own.ListedAtUnix = 20000, 14457, fixedNowUnix-10*secondsPerDay
	fixture.purchases.purchases[1] = own
	// foreign 是用户 2 的压货采购单。
	foreign := listedPurchase(2)
	foreign.UserID = 2
	foreign.ExpectedPriceCents, foreign.FloorPriceCents, foreign.ListedAtUnix = 20000, 14457, fixedNowUnix-10*secondsPerDay
	fixture.purchases.purchases[2] = foreign
	// otherSettings 是用户 2 的成本参数；阈值也设为 7 天，否则提醒会被阈值关闭而无法验证隔离。
	otherSettings := fixture.costs.settings[1]
	otherSettings.UserID = 2
	fixture.costs.settings[2] = otherSettings
	// pressures、err 保存用户 1 的压货提醒与失败原因。
	pressures, err := fixture.service.ListPressures(context.Background(), 1)
	if err != nil {
		t.Fatalf("ListPressures: %v", err)
	}
	if len(pressures) != 1 || pressures[0].PurchaseID != 1 {
		t.Fatalf("压货提醒必须按用户隔离: %+v", pressures)
	}
	// otherPressures、otherErr 保存用户 2 的压货提醒与失败原因。
	otherPressures, otherErr := fixture.service.ListPressures(context.Background(), 2)
	if otherErr != nil || len(otherPressures) != 1 || otherPressures[0].PurchaseID != 2 {
		t.Fatalf("用户 2 必须只看到自己的提醒: %+v err=%v", otherPressures, otherErr)
	}
}
