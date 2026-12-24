package resale

import (
	"context"
	"errors"
	"testing"
)

// TestLiquidityStatsByCategoryMatchesExactly 验证类目用归一后精确相等匹配，不做包含匹配：
// 模糊匹配会把「手机」与「手机壳」串成同一个中位数，给出自信但错误的周转预期。
func TestLiquidityStatsByCategoryMatchesExactly(t *testing.T) {
	// rows 是耗时明细：只有「数码」类目属于目标类目，「数码配件」不得被包含匹配吸进来。
	rows := []LiquidityRow{
		{Category: "数码", ElapsedSeconds: 86400},
		{Category: "数码", ElapsedSeconds: 172800},
		{Category: "数码配件", ElapsedSeconds: 1},
		{Category: "手机", ElapsedSeconds: 2},
	}
	// stats 是「数码」类目的流动性参照；只应纳入两条同类明细。
	stats := liquidityStatsByCategory(rows, "数码")
	if stats.SoldCount != 2 {
		t.Fatalf("包含匹配不得吸进相近类目: %+v", stats)
	}
	if stats.MedianDaysToSell != 1 {
		t.Fatalf("两条明细的中位数必须是 1 天: %+v", stats)
	}
}

// TestLiquidityStatsByCategoryNormalizesText 验证类目比较走 normalizeText：
// 首尾空白与大小写差异不得造成「同一个类目算不出统计」。
func TestLiquidityStatsByCategoryNormalizesText(t *testing.T) {
	// rows 是带空白与大小写差异的耗时明细。
	rows := []LiquidityRow{
		{Category: "  Digital  ", ElapsedSeconds: 86400},
		{Category: "digital", ElapsedSeconds: 172800},
	}
	// stats 是按归一后类目查到的流动性参照。
	stats := liquidityStatsByCategory(rows, " DIGITAL ")
	if stats.SoldCount != 2 || stats.MedianDaysToSell != 1 {
		t.Fatalf("归一后必须命中同一类目: %+v", stats)
	}
}

// TestLiquidityStatsByCategoryExcludesInvalidRows 验证三类不可信明细必须被排除：
// 空类目（无法证明归属）、秒差非正（时间戳异常，不是当天秒成交）、以及候选类目本身为空。
func TestLiquidityStatsByCategoryExcludesInvalidRows(t *testing.T) {
	// rows 是混合了可信任与不可信明细的耗时明细。
	rows := []LiquidityRow{
		{Category: "数码", ElapsedSeconds: 86400},
		{Category: "数码", ElapsedSeconds: 0},
		{Category: "数码", ElapsedSeconds: -100},
		{Category: "", ElapsedSeconds: 86400},
		{Category: "  ", ElapsedSeconds: 86400},
	}
	// stats 是「数码」类目的流动性参照；只有第一条可信任。
	stats := liquidityStatsByCategory(rows, "数码")
	if stats.SoldCount != 1 || stats.MedianDaysToSell != 1 {
		t.Fatalf("不可信明细必须被排除: %+v", stats)
	}
	// emptyStats 是候选类目为空串时的结果；空类目不纳入任何类目，必须返回零值。
	emptyStats := liquidityStatsByCategory(rows, "")
	if emptyStats != (LiquidityStats{}) {
		t.Fatalf("候选类目为空必须返回零值: %+v", emptyStats)
	}
	// blankStats 是候选类目只有空白时的结果；归一后为空，同样必须返回零值。
	blankStats := liquidityStatsByCategory(rows, "   ")
	if blankStats != (LiquidityStats{}) {
		t.Fatalf("候选类目为空白必须返回零值: %+v", blankStats)
	}
}

// TestLiquidityStatsByCategoryReturnsZeroWithoutData 验证没有任何有效明细时返回零值，
// 调用方据此走「流动性未知」路径，行为与完全没有数据源时完全一致。
func TestLiquidityStatsByCategoryReturnsZeroWithoutData(t *testing.T) {
	// cases 是「明细、类目」三种无有效数据的组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// rows 是本次查询的耗时明细。
		rows []LiquidityRow
		// category 是本次查询的类目。
		category string
	}{
		{name: "空明细", rows: nil, category: "数码"},
		{name: "空切片", rows: []LiquidityRow{}, category: "数码"},
		{name: "只有其他类目", rows: []LiquidityRow{{Category: "家电", ElapsedSeconds: 86400}}, category: "数码"},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// stats 是本次查询的流动性参照，必须是零值。
			stats := liquidityStatsByCategory(testCase.rows, testCase.category)
			if stats != (LiquidityStats{}) {
				t.Fatalf("无有效明细必须返回零值: %+v", stats)
			}
		})
	}
}

// TestLiquidityStatsByCategoryCountsSameDayAsOneDay 验证当天成交必须算作 1 天：
// 第四层把「天数小于等于 0」判为未知，直接传 0 会把当天秒成交误报成流动性未知。
func TestLiquidityStatsByCategoryCountsSameDayAsOneDay(t *testing.T) {
	// cases 是「秒差」三种不足一天的情形。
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
	// testCase 是当前遍历的情形。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// stats 是本次查询的流动性参照。
			stats := liquidityStatsByCategory([]LiquidityRow{{Category: "数码", ElapsedSeconds: testCase.elapsedSeconds}}, "数码")
			if stats.SoldCount != 1 || stats.MedianDaysToSell != 1 {
				t.Fatalf("当天成交必须算作 1 天: %+v", stats)
			}
		})
	}
}

// TestLiquidityStatsByCategoryMedianUsesSecondsBeforeDays 验证先对秒求中位数再换算成天：
// 先换算再求中位数会让「1 天 1 秒」与「1 天 23 小时」被压成同一个 1 天，中位数失真。
func TestLiquidityStatsByCategoryMedianUsesSecondsBeforeDays(t *testing.T) {
	// rows 是三条明细：秒差分别落在不同天，中位数必须是中间那条换算后的天数。
	rows := []LiquidityRow{
		{Category: "数码", ElapsedSeconds: 1 * secondsPerDay},
		{Category: "数码", ElapsedSeconds: 3 * secondsPerDay},
		{Category: "数码", ElapsedSeconds: 9 * secondsPerDay},
	}
	// stats 是本次查询的流动性参照；中位数是 3 天。
	stats := liquidityStatsByCategory(rows, "数码")
	if stats.SoldCount != 3 || stats.MedianDaysToSell != 3 {
		t.Fatalf("中位数必须先按秒求再换算: %+v", stats)
	}
}

// TestMedianInt64HandlesOddAndEvenCounts 验证中位数实现：奇数个取中间值，
// 偶数个取两个中间值的均值并向下取整，且排序不改变调用方持有的原切片顺序。
func TestMedianInt64HandlesOddAndEvenCounts(t *testing.T) {
	// cases 是「输入、期望中位数」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// values 是待求中位数的序列。
		values []int64
		// want 是期望中位数。
		want int64
	}{
		{name: "单个元素", values: []int64{7}, want: 7},
		{name: "奇数个已排序", values: []int64{1, 3, 5}, want: 3},
		{name: "奇数个未排序", values: []int64{5, 1, 3}, want: 3},
		{name: "偶数个整数均值", values: []int64{1, 2, 3, 4}, want: 2},
		{name: "偶数个均值向下取整", values: []int64{1, 2, 2, 4}, want: 2},
		{name: "偶数个均值小数被舍弃", values: []int64{1, 2, 4, 5}, want: 3},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// original 是调用方持有的原切片副本，用于验证排序不改动入参。
			original := make([]int64, len(testCase.values))
			copy(original, testCase.values)
			// got 是本次求出的中位数。
			got := medianInt64(testCase.values)
			if got != testCase.want {
				t.Fatalf("中位数异常: got=%d want=%d", got, testCase.want)
			}
			// index 是当前核对顺序的下标。
			for index := range original {
				if testCase.values[index] != original[index] {
					t.Fatalf("求中位数不得改写入参顺序: got=%v want=%v", testCase.values, original)
				}
			}
		})
	}
}

// TestMedianInt64FloorsNegativeAverage 验证偶数个负数均值向下取整：
// 向下取整是保守方向，向零截断会高估结果。
func TestMedianInt64FloorsNegativeAverage(t *testing.T) {
	// got 是两个负数的均值；-3 向下取整必须是 -4 而不是 -3。
	got := medianInt64([]int64{-2, -5})
	if got != -4 {
		t.Fatalf("负数均值必须向下取整: got=%d want=-4", got)
	}
}

// TestProfitServiceLiquidityStatsByCategoryReadsRows 验证毛利服务实现的类目流动性端口：
// 必须按用户读取明细、按类目聚合，且读取失败时原样报错而不是静默降级为「流动性未知」。
func TestProfitServiceLiquidityStatsByCategoryReadsRows(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// purchases、sales、returns、costs 是毛利服务需要的四个内存仓储。
	purchases, sales, returns := newFakePurchaseRepository(), newFakeSaleRepository(), newFakeReturnRepository()
	// costs 保存成本参数；liquidity 是待注入类目成交明细的流动性读取端口。
	costs, liquidity := newFakeCostSettingsRepository(), newFakeLiquidityReader()
	// service、err 保存毛利服务与构造失败原因。
	service, err := NewProfitService(purchases, sales, returns, costs, liquidity)
	if err != nil {
		t.Fatalf("NewProfitService: %v", err)
	}
	liquidity.rows[1] = []LiquidityRow{
		{Category: "数码", ElapsedSeconds: 7 * secondsPerDay},
		{Category: "数码", ElapsedSeconds: 9 * secondsPerDay},
		{Category: "家电", ElapsedSeconds: 1},
	}

	// stats、statsErr 保存类目流动性参照与读取失败原因。
	stats, statsErr := service.LiquidityStatsByCategory(ctx, 1, "数码")
	if statsErr != nil {
		t.Fatalf("LiquidityStatsByCategory: %v", statsErr)
	}
	if stats.SoldCount != 2 || stats.MedianDaysToSell != 8 {
		t.Fatalf("类目流动性聚合异常: %+v", stats)
	}
	if liquidity.calls != 1 {
		t.Fatalf("必须读取一次明细: calls=%d", liquidity.calls)
	}
	// missingStats 是没有同类已售数据时的结果，必须是零值而不是错误。
	missingStats, missingErr := service.LiquidityStatsByCategory(ctx, 1, "服饰")
	if missingErr != nil || missingStats != (LiquidityStats{}) {
		t.Fatalf("无同类数据必须返回零值: stats=%+v err=%v", missingStats, missingErr)
	}

	// readErr 是模拟的明细读取故障；静默降级会让使用者以为没有历史成交。
	readErr := errors.New("模拟流动性明细读取失败")
	liquidity.err = readErr
	// _, failedErr 保存读取失败时的错误。
	_, failedErr := service.LiquidityStatsByCategory(ctx, 1, "数码")
	if !errors.Is(failedErr, readErr) {
		t.Fatalf("读取失败必须原样报错，不得静默降级: %v", failedErr)
	}
}

// TestNewProfitServiceRejectsNilPorts 验证必需端口缺失时构造失败，避免半构造对象被使用。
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
		// liquidity 是待传入的流动性明细端口。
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
		t.Run(testCase.name, func(t *testing.T) {
			// service、err 保存 NewProfitService 的返回结果与失败原因。
			service, err := NewProfitService(testCase.purchases, testCase.sales, testCase.returns, testCase.costs, testCase.liquidity)
			if err == nil || service != nil {
				t.Fatalf("端口缺失必须失败，got service=%v err=%v", service, err)
			}
		})
	}
}
