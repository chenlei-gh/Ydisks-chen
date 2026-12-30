package resale

import (
	"context"
	"errors"
	"testing"
)

// TestLiquiditySurvivalByCategoryMatchesExactly 验证类目用归一后精确相等匹配，不做包含匹配。
func TestLiquiditySurvivalByCategoryMatchesExactly(t *testing.T) {
	// rows 只有两条「数码」属于目标类目，「数码配件」不得被包含匹配吸进来。
	rows := []LiquidityRow{
		{Category: "数码", ElapsedSeconds: 86400},
		{Category: "数码", ElapsedSeconds: 172800},
		{Category: "数码配件", ElapsedSeconds: 1},
		{Category: "手机", ElapsedSeconds: 2},
	}
	// stats 是「数码」类目的生存估计；首个事件已让生存率降到 0.5，因此中位数为 1 天。
	stats := liquiditySurvivalByCategory(rows, "数码")
	if stats.SoldCount != 2 || stats.MedianDaysToSell != 1 || !stats.MedianReached {
		t.Fatalf("包含匹配不得吸进相近类目: %+v", stats)
	}
}

// TestLiquiditySurvivalByCategoryNormalizesText 验证类目比较会统一首尾空白与大小写。
func TestLiquiditySurvivalByCategoryNormalizesText(t *testing.T) {
	// rows 是带空白与大小写差异的两条售出事件。
	rows := []LiquidityRow{
		{Category: "  Digital  ", ElapsedSeconds: 86400},
		{Category: "digital", ElapsedSeconds: 172800},
	}
	// stats 是按归一后类目查到的生存估计。
	stats := liquiditySurvivalByCategory(rows, " DIGITAL ")
	if stats.SoldCount != 2 || stats.MedianDaysToSell != 1 || !stats.MedianReached {
		t.Fatalf("归一后必须命中同一类目: %+v", stats)
	}
}

// TestLiquiditySurvivalByCategoryExcludesInvalidRows 验证空类目、非正耗时与空查询类目均被排除。
func TestLiquiditySurvivalByCategoryExcludesInvalidRows(t *testing.T) {
	// rows 混合一条可信售出事件与多条不可信观测。
	rows := []LiquidityRow{
		{Category: "数码", ElapsedSeconds: 86400},
		{Category: "数码", ElapsedSeconds: 0},
		{Category: "数码", ElapsedSeconds: -100},
		{Category: "数码", ElapsedSeconds: -1, Censored: true},
		{Category: "", ElapsedSeconds: 86400},
		{Category: "  ", ElapsedSeconds: 86400},
	}
	// stats 只应纳入第一条可信售出事件。
	stats := liquiditySurvivalByCategory(rows, "数码")
	if stats.SoldCount != 1 || stats.CensoredCount != 0 || stats.MedianDaysToSell != 1 || !stats.MedianReached {
		t.Fatalf("不可信明细必须被排除: %+v", stats)
	}
	// emptyStats 是候选类目为空串时的零值结果。
	emptyStats := liquiditySurvivalByCategory(rows, "")
	if emptyStats != (LiquiditySurvivalStats{}) {
		t.Fatalf("候选类目为空必须返回零值: %+v", emptyStats)
	}
	// blankStats 是候选类目只有空白时的零值结果。
	blankStats := liquiditySurvivalByCategory(rows, "   ")
	if blankStats != (LiquiditySurvivalStats{}) {
		t.Fatalf("候选类目为空白必须返回零值: %+v", blankStats)
	}
}

// TestLiquiditySurvivalByCategoryReturnsZeroWithoutData 验证没有有效观测时返回零值。
func TestLiquiditySurvivalByCategoryReturnsZeroWithoutData(t *testing.T) {
	// cases 是三种无有效数据的输入组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// rows 是本次查询的观测明细。
		rows []LiquidityRow
		// category 是本次查询的类目。
		category string
	}{
		{name: "空明细", rows: nil, category: "数码"},
		{name: "空切片", rows: []LiquidityRow{}, category: "数码"},
		{name: "只有其他类目", rows: []LiquidityRow{{Category: "家电", ElapsedSeconds: 86400}}, category: "数码"},
	}
	// testCase 是当前遍历的无数据组合。
	for _, testCase := range cases {
		// 子测试上下文 t 用于分别报告每种无数据组合。
		t.Run(testCase.name, func(t *testing.T) {
			// stats 是本次查询的生存估计，必须是零值。
			stats := liquiditySurvivalByCategory(testCase.rows, testCase.category)
			if stats != (LiquiditySurvivalStats{}) {
				t.Fatalf("无有效明细必须返回零值: %+v", stats)
			}
		})
	}
}

// TestLiquiditySurvivalByCategoryCountsSameDayAsOneDay 验证当天成交必须算作 1 天。
func TestLiquiditySurvivalByCategoryCountsSameDayAsOneDay(t *testing.T) {
	// cases 是三种不足一天的可信耗时。
	cases := []struct {
		// name 是子测试名称。
		name string
		// elapsedSeconds 是上架到售出的秒差。
		elapsedSeconds int64
	}{
		{name: "一秒", elapsedSeconds: 1},
		{name: "一小时", elapsedSeconds: 3600},
		{name: "差一秒满一天", elapsedSeconds: 86399},
	}
	// testCase 是当前遍历的当天成交情形。
	for _, testCase := range cases {
		// 子测试上下文 t 用于分别报告不同秒差。
		t.Run(testCase.name, func(t *testing.T) {
			// stats 是单个当天售出事件的生存估计。
			stats := liquiditySurvivalByCategory([]LiquidityRow{{Category: "数码", ElapsedSeconds: testCase.elapsedSeconds}}, "数码")
			if stats.SoldCount != 1 || stats.MedianDaysToSell != 1 || !stats.MedianReached {
				t.Fatalf("当天成交必须算作 1 天: %+v", stats)
			}
		})
	}
}

// TestLiquiditySurvivalByCategoryMedianUsesEventSeconds 验证中位数取首个生存率不超过一半的事件秒数。
func TestLiquiditySurvivalByCategoryMedianUsesEventSeconds(t *testing.T) {
	// rows 是三条乱序售出事件，中位数必须落在第 3 天的事件而不是取平均天数。
	rows := []LiquidityRow{
		{Category: "数码", ElapsedSeconds: 9 * secondsPerDay},
		{Category: "数码", ElapsedSeconds: 1 * secondsPerDay},
		{Category: "数码", ElapsedSeconds: 3 * secondsPerDay},
	}
	// stats 是本次查询的生存估计。
	stats := liquiditySurvivalByCategory(rows, "数码")
	if stats.SoldCount != 3 || stats.MedianDaysToSell != 3 || !stats.MedianReached {
		t.Fatalf("中位数必须取首个触及一半生存率的事件: %+v", stats)
	}
}

// TestProfitServiceLiquidityStatsByCategoryReadsRows 验证毛利服务只读取新版观测端口并上抛故障。
func TestProfitServiceLiquidityStatsByCategoryReadsRows(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// purchases、sales、returns 是毛利服务需要的三个内存台账仓储。
	purchases, sales, returns := newFakePurchaseRepository(), newFakeSaleRepository(), newFakeReturnRepository()
	// costs 保存成本参数；liquidity 是待注入观测明细的读取端口。
	costs, liquidity := newFakeCostSettingsRepository(), newFakeLiquidityReader()
	// service、err 保存毛利服务与构造失败原因。
	service, err := NewProfitService(purchases, sales, returns, costs, liquidity)
	if err != nil {
		t.Fatalf("NewProfitService: %v", err)
	}
	liquidity.observationRows = []LiquidityRow{
		{Category: "数码", ElapsedSeconds: 7 * secondsPerDay},
		{Category: "数码", ElapsedSeconds: 9 * secondsPerDay},
		{Category: "家电", ElapsedSeconds: 1},
	}

	// stats、statsErr 保存类目流动性参照与读取失败原因。
	stats, statsErr := service.LiquidityStatsByCategory(ctx, 1, "数码")
	if statsErr != nil {
		t.Fatalf("LiquidityStatsByCategory: %v", statsErr)
	}
	if stats.SoldCount != 2 || stats.MedianDaysToSell != 7 {
		t.Fatalf("KM 中位数必须取第 7 天的首个过半事件: %+v", stats)
	}
	if liquidity.observationCalls != 1 || liquidity.calls != 0 {
		t.Fatalf("必须只读取一次新版观测: observationCalls=%d calls=%d", liquidity.observationCalls, liquidity.calls)
	}
	// missingStats 是没有同类观测时的零值结果。
	missingStats, missingErr := service.LiquidityStatsByCategory(ctx, 1, "服饰")
	if missingErr != nil || missingStats != (LiquidityStats{}) {
		t.Fatalf("无同类数据必须返回零值: stats=%+v err=%v", missingStats, missingErr)
	}

	// readErr 是模拟的新版观测读取故障。
	readErr := errors.New("模拟流动性观测读取失败")
	liquidity.observationErr = readErr
	// failedErr 保存读取失败时上抛的错误。
	_, failedErr := service.LiquidityStatsByCategory(ctx, 1, "数码")
	if !errors.Is(failedErr, readErr) {
		t.Fatalf("读取失败必须原样报错，不得静默降级: %v", failedErr)
	}
}

// TestProfitServiceLiquiditySurvivalExcludesCensoredFromSales 验证删失不计入成交且未达到中位数时旧端口返回 0 天。
func TestProfitServiceLiquiditySurvivalExcludesCensoredFromSales(t *testing.T) {
	// liquidity 预置一次售出与两次右删失，首个事件后生存率仍为三分之二。
	liquidity := newFakeLiquidityReader()
	liquidity.observationRows = []LiquidityRow{
		{Category: "数码", ElapsedSeconds: secondsPerDay},
		{Category: "数码", ElapsedSeconds: 2 * secondsPerDay, Censored: true},
		{Category: "数码", ElapsedSeconds: 3 * secondsPerDay, Censored: true},
	}
	// service、err 保存毛利服务与构造失败原因。
	service, err := NewProfitService(newFakePurchaseRepository(), newFakeSaleRepository(), newFakeReturnRepository(), newFakeCostSettingsRepository(), liquidity)
	if err != nil {
		t.Fatalf("NewProfitService: %v", err)
	}
	// survival、survivalErr 保存完整生存估计与读取失败原因。
	survival, survivalErr := service.LiquiditySurvivalByCategory(context.Background(), 1, "数码")
	if survivalErr != nil {
		t.Fatalf("LiquiditySurvivalByCategory: %v", survivalErr)
	}
	if survival.SoldCount != 1 || survival.CensoredCount != 2 || survival.MedianReached || survival.MedianDaysToSell != 0 {
		t.Fatalf("右删失不得计入成交或伪造中位数: %+v", survival)
	}
	if survival.SellProb7DaysBps != 3333 || survival.SellProb14DaysBps != 3333 || survival.SellProb30DaysBps != 3333 {
		t.Fatalf("三分之一售出概率必须四舍五入为 3333 基点: %+v", survival)
	}
	// stats、statsErr 保存旧筛选端口结果与读取失败原因。
	stats, statsErr := service.LiquidityStatsByCategory(context.Background(), 1, "数码")
	if statsErr != nil || stats.SoldCount != 1 || stats.MedianDaysToSell != 0 {
		t.Fatalf("未达到中位数时旧端口必须返回 0 天: stats=%+v err=%v", stats, statsErr)
	}
}

// TestNewProfitServiceRejectsNilPorts 验证必需端口缺失时构造失败。
func TestNewProfitServiceRejectsNilPorts(t *testing.T) {
	// cases 是五个必需端口各自缺失的组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// purchases 是待传入的采购单端口。
		purchases PurchaseRepository
		// sales 是待传入的销售单端口。
		sales SaleRepository
		// returns 是待传入的退货端口。
		returns ReturnRepository
		// costs 是待传入的成本参数端口。
		costs CostSettingsRepository
		// liquidity 是待传入的流动性观测端口。
		liquidity LiquidityReader
	}{
		{name: "缺少采购单端口", purchases: nil, sales: newFakeSaleRepository(), returns: newFakeReturnRepository(), costs: newFakeCostSettingsRepository(), liquidity: newFakeLiquidityReader()},
		{name: "缺少销售单端口", purchases: newFakePurchaseRepository(), sales: nil, returns: newFakeReturnRepository(), costs: newFakeCostSettingsRepository(), liquidity: newFakeLiquidityReader()},
		{name: "缺少退货端口", purchases: newFakePurchaseRepository(), sales: newFakeSaleRepository(), returns: nil, costs: newFakeCostSettingsRepository(), liquidity: newFakeLiquidityReader()},
		{name: "缺少成本端口", purchases: newFakePurchaseRepository(), sales: newFakeSaleRepository(), returns: newFakeReturnRepository(), costs: nil, liquidity: newFakeLiquidityReader()},
		{name: "缺少流动性端口", purchases: newFakePurchaseRepository(), sales: newFakeSaleRepository(), returns: newFakeReturnRepository(), costs: newFakeCostSettingsRepository(), liquidity: nil},
	}
	// testCase 是当前遍历的端口缺失组合。
	for _, testCase := range cases {
		// 子测试上下文 t 用于分别报告缺失的端口。
		t.Run(testCase.name, func(t *testing.T) {
			// service、err 保存 NewProfitService 的返回结果与失败原因。
			service, err := NewProfitService(testCase.purchases, testCase.sales, testCase.returns, testCase.costs, testCase.liquidity)
			if err == nil || service != nil {
				t.Fatalf("端口缺失必须失败，got service=%v err=%v", service, err)
			}
		})
	}
}
