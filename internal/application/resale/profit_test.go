package resale

import (
	"strings"
	"testing"
)

// TestCalculateProfitKeepsGrossAndNetSeparated 验证毛利与净利分开呈现：
// 毛利只扣三项成本，平台服务费与退货损耗单独列出，亏损必须如实呈现为负数而不是被截断成 0。
func TestCalculateProfitKeepsGrossAndNetSeparated(t *testing.T) {
	// cases 是「输入、期望毛利、期望平台费、期望退货损耗、期望预估净利、期望实际净利」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// input 是本次核算的全部输入。
		input ProfitInput
		// wantGrossCents 是期望毛利，单位为分。
		wantGrossCents int64
		// wantPlatformFeeCents 是期望平台服务费，单位为分。
		wantPlatformFeeCents int64
		// wantReturnLossCents 是期望退货损耗预期值，单位为分。
		wantReturnLossCents int64
		// wantEstimatedNetCents 是期望预估净利，单位为分。
		wantEstimatedNetCents int64
		// wantActualLossCents 是期望实际损失合计，单位为分。
		wantActualLossCents int64
		// wantActualNetCents 是期望实际净利，单位为分。
		wantActualNetCents int64
	}{
		{
			name: "盈利且无退货",
			input: ProfitInput{
				SaleAmountCents: 20000, BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 800,
				PlatformFeeBps: 500, ReturnLossBps: 300,
			},
			wantGrossCents: 8700, wantPlatformFeeCents: 1000, wantReturnLossCents: 600,
			wantEstimatedNetCents: 7100, wantActualLossCents: 0, wantActualNetCents: 7700,
		},
		{
			name: "亏损必须为负",
			input: ProfitInput{
				SaleAmountCents: 10000, BuyPriceCents: 12000, BuyShippingCents: 500, SellShippingCents: 800,
				PlatformFeeBps: 500, ReturnLossBps: 300,
			},
			wantGrossCents: -3300, wantPlatformFeeCents: 500, wantReturnLossCents: 300,
			wantEstimatedNetCents: -4100, wantActualLossCents: 0, wantActualNetCents: -3800,
		},
		{
			name: "实际损失只进实际净利",
			input: ProfitInput{
				SaleAmountCents: 20000, BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 800,
				PlatformFeeBps: 500, ReturnLossBps: 300, ActualLossCents: 4000,
			},
			wantGrossCents: 8700, wantPlatformFeeCents: 1000, wantReturnLossCents: 600,
			wantEstimatedNetCents: 7100, wantActualLossCents: 4000, wantActualNetCents: 3700,
		},
		{
			name: "零费率零成本",
			input: ProfitInput{
				SaleAmountCents: 20000, BuyPriceCents: 0, BuyShippingCents: 0, SellShippingCents: 0,
			},
			wantGrossCents: 20000, wantPlatformFeeCents: 0, wantReturnLossCents: 0,
			wantEstimatedNetCents: 20000, wantActualLossCents: 0, wantActualNetCents: 20000,
		},
		{
			name: "实际损失大于毛利时实际净利为负",
			input: ProfitInput{
				SaleAmountCents: 20000, BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 800,
				PlatformFeeBps: 500, ReturnLossBps: 300, ActualLossCents: 20000,
			},
			wantGrossCents: 8700, wantPlatformFeeCents: 1000, wantReturnLossCents: 600,
			wantEstimatedNetCents: 7100, wantActualLossCents: 20000, wantActualNetCents: -12300,
		},
	}
	// testCase 是当前遍历的核算组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// result 是按本包唯一毛利口径算出的结论。
			result := CalculateProfit(testCase.input)
			if result.GrossCents != testCase.wantGrossCents ||
				result.PlatformFeeCents != testCase.wantPlatformFeeCents ||
				result.ReturnLossCents != testCase.wantReturnLossCents ||
				result.EstimatedNetCents != testCase.wantEstimatedNetCents ||
				result.ActualLossCents != testCase.wantActualLossCents ||
				result.ActualNetCents != testCase.wantActualNetCents {
				t.Fatalf("毛利核算异常: got=%+v want gross=%d fee=%d loss=%d estimated=%d actualLoss=%d actualNet=%d",
					result, testCase.wantGrossCents, testCase.wantPlatformFeeCents, testCase.wantReturnLossCents,
					testCase.wantEstimatedNetCents, testCase.wantActualLossCents, testCase.wantActualNetCents)
			}
		})
	}
}

// TestCalculateProfitFloorsRateAmounts 验证费率项向下取整：宁可低估毛利，也不要高估。
// 向下取整只作用于费率项，毛利本身是减法结果，不得被取整改写。
func TestCalculateProfitFloorsRateAmounts(t *testing.T) {
	// result 是售价 1 分、平台费率 50% 的核算结论；0.5 分必须向下取整为 0 而不是进位成 1。
	result := CalculateProfit(ProfitInput{SaleAmountCents: 1, PlatformFeeBps: 5000, ReturnLossBps: 5000})
	if result.PlatformFeeCents != 0 || result.ReturnLossCents != 0 {
		t.Fatalf("费率项必须向下取整: %+v", result)
	}
	if result.GrossCents != 1 || result.EstimatedNetCents != 1 {
		t.Fatalf("毛利与预估净利不得被取整改写: %+v", result)
	}
}

// TestCalculateProfitReusesEstimateNetFormula 验证预估净利与四层筛选的 estimateProfitCents 完全同口径：
// 两个入口必须给出同一个数，否则筛选阶段和成交阶段会算出互相矛盾的毛利。
func TestCalculateProfitReusesEstimateNetFormula(t *testing.T) {
	// input 是本次核算的输入；费率与成本都取非零值，确保两条路径都要真正参与运算。
	input := ProfitInput{
		SaleAmountCents: 19999, BuyPriceCents: 12345, BuyShippingCents: 678, SellShippingCents: 901,
		PlatformFeeBps: 537, ReturnLossBps: 211,
	}
	// result 是本包毛利口径的结论。
	result := CalculateProfit(input)
	// expected 是四层筛选阶段的净利估算。
	expected := estimateProfitCents(input.SaleAmountCents, input.BuyPriceCents, input.BuyShippingCents,
		input.SellShippingCents, input.PlatformFeeBps, input.ReturnLossBps)
	if result.EstimatedNetCents != expected {
		t.Fatalf("预估净利必须与四层筛选同口径: got=%d want=%d", result.EstimatedNetCents, expected)
	}
}

// TestCalculateProfitNeverAddsReturnLossToActualLoss 验证退货损耗预期值与实际损失并列而不叠加：
// 两者都呈现给使用者，叠加会让同一笔风险被扣两次。
func TestCalculateProfitNeverAddsReturnLossToActualLoss(t *testing.T) {
	// result 是同时带退货损耗率与实际损失的结论。
	result := CalculateProfit(ProfitInput{
		SaleAmountCents: 20000, BuyPriceCents: 10000, PlatformFeeBps: 500, ReturnLossBps: 300, ActualLossCents: 3000,
	})
	if result.ActualNetCents != result.GrossCents-result.PlatformFeeCents-3000 {
		t.Fatalf("实际净利只能扣实际损失，不得再扣预期损耗: %+v", result)
	}
	if result.EstimatedNetCents != result.GrossCents-result.PlatformFeeCents-result.ReturnLossCents {
		t.Fatalf("预估净利只能扣预期损耗，不得再扣实际损失: %+v", result)
	}
}

// TestBuildPressureAdviceNeedsListedTime 验证压货天数必须从上架时间算起：
// 上架时间为 0（未上架或迁移前历史行）一律不提醒，绝不按创建时间顶替。
func TestBuildPressureAdviceNeedsListedTime(t *testing.T) {
	// now 是本次计算使用的当前时间。
	now := int64(1_800_000_000)
	// cases 是「上架时间、阈值」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// listedAtUnix 是上架时间；0 表示未上架或迁移前上架。
		listedAtUnix int64
		// thresholdDays 是压货天数阈值。
		thresholdDays int
	}{
		{name: "未上架", listedAtUnix: 0, thresholdDays: 30},
		{name: "负上架时间", listedAtUnix: -1, thresholdDays: 30},
		{name: "阈值为零", listedAtUnix: now - 60*secondsPerDay, thresholdDays: 0},
		{name: "阈值为负", listedAtUnix: now - 60*secondsPerDay, thresholdDays: -5},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// advice、needed 保存提醒结论与是否需要提醒。
			advice, needed := BuildPressureAdvice(now, testCase.listedAtUnix, 20000, 10000, testCase.thresholdDays)
			if needed || advice != (PressureAdvice{}) {
				t.Fatalf("不满足提醒条件时必须返回零值与 false: advice=%+v needed=%v", advice, needed)
			}
		})
	}
}

// TestBuildPressureAdviceSkipsWithinThreshold 验证未超过阈值时不提醒，恰好等于阈值也不提醒。
func TestBuildPressureAdviceSkipsWithinThreshold(t *testing.T) {
	// now 是本次计算使用的当前时间。
	now := int64(1_800_000_000)
	// cases 是「已压货天数」两种未超阈值的情形。
	cases := []struct {
		// name 是子测试名称。
		name string
		// pressureDays 是已压货天数。
		pressureDays int64
	}{
		{name: "未到阈值", pressureDays: 10},
		{name: "恰好等于阈值", pressureDays: 30},
	}
	// testCase 是当前遍历的情形。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// advice、needed 保存提醒结论与是否需要提醒。
			advice, needed := BuildPressureAdvice(now, now-testCase.pressureDays*secondsPerDay, 20000, 10000, 30)
			if needed || advice != (PressureAdvice{}) {
				t.Fatalf("未超阈值不得提醒: advice=%+v needed=%v", advice, needed)
			}
		})
	}
}

// TestBuildPressureAdviceDropsOnePercentPerOverDay 验证建议价按每超一天下探预期售价的 1%，
// 且下探幅度先受冻结底价约束、再受「不得高于预期售价」约束。
func TestBuildPressureAdviceDropsOnePercentPerOverDay(t *testing.T) {
	// now 是本次计算使用的当前时间。
	now := int64(1_800_000_000)
	// listedAtUnix 是 40 天前的上架时间；阈值为 30 天，超出 10 天。
	listedAtUnix := now - 40*secondsPerDay
	// cases 是「预期售价、冻结底价、期望建议价、期望下探幅度」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// expectedPriceCents 是预期售价，单位为分。
		expectedPriceCents int64
		// floorPriceCents 是冻结底价，单位为分。
		floorPriceCents int64
		// wantSuggestedCents 是期望建议售价，单位为分。
		wantSuggestedCents int64
		// wantDropCents 是期望实际下探幅度，单位为分。
		wantDropCents int64
	}{
		{name: "底价低于下探结果", expectedPriceCents: 20000, floorPriceCents: 10000, wantSuggestedCents: 18000, wantDropCents: 2000},
		{name: "底价托住建议价", expectedPriceCents: 20000, floorPriceCents: 19000, wantSuggestedCents: 19000, wantDropCents: 1000},
		{name: "底价高于预期售价时不下探", expectedPriceCents: 20000, floorPriceCents: 25000, wantSuggestedCents: 20000, wantDropCents: 0},
		{name: "零底价按全额下探", expectedPriceCents: 20000, floorPriceCents: 0, wantSuggestedCents: 18000, wantDropCents: 2000},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// advice、needed 保存提醒结论与是否需要提醒。
			advice, needed := BuildPressureAdvice(now, listedAtUnix, testCase.expectedPriceCents, testCase.floorPriceCents, 30)
			if !needed {
				t.Fatalf("超出阈值必须提醒: %+v", advice)
			}
			if advice.PressureDays != 40 || advice.ThresholdDays != 30 || advice.OverDays != 10 {
				t.Fatalf("天数留痕异常: %+v", advice)
			}
			if advice.SuggestedPriceCents != testCase.wantSuggestedCents || advice.ActualDropCents != testCase.wantDropCents {
				t.Fatalf("建议价异常: got suggested=%d drop=%d want suggested=%d drop=%d",
					advice.SuggestedPriceCents, advice.ActualDropCents, testCase.wantSuggestedCents, testCase.wantDropCents)
			}
			if advice.SuggestedPriceCents > advice.ExpectedPriceCents {
				t.Fatalf("建议价不得高于预期售价（否则建议变成涨价）: %+v", advice)
			}
			if advice.SuggestedPriceCents < advice.FloorPriceCents && testCase.wantSuggestedCents >= testCase.floorPriceCents {
				t.Fatalf("建议价不得跌破冻结底价: %+v", advice)
			}
			if !strings.Contains(advice.Reason, "已压货 40 天") || !strings.Contains(advice.Reason, "超过阈值 30 天") {
				t.Fatalf("说明文案必须写明天数与阈值: %q", advice.Reason)
			}
		})
	}
}

// TestBuildPressureAdviceUncalibratedGivesNoPrice 验证预期售价未校准时仍要提醒压货，
// 但不得给出建议价：没有预期售价就没有下探基准，编一个价格比不给更危险。
func TestBuildPressureAdviceUncalibratedGivesNoPrice(t *testing.T) {
	// now 是本次计算使用的当前时间。
	now := int64(1_800_000_000)
	// advice、needed 保存提醒结论与是否需要提醒。
	advice, needed := BuildPressureAdvice(now, now-40*secondsPerDay, 0, 10000, 30)
	if !needed {
		t.Fatal("未校准也必须提醒压货天数")
	}
	if advice.SuggestedPriceCents != 0 || advice.ActualDropCents != 0 {
		t.Fatalf("未校准不得给出建议价与下探幅度: %+v", advice)
	}
	if advice.PressureDays != 40 || advice.OverDays != 10 || advice.FloorPriceCents != 10000 {
		t.Fatalf("未校准时天数与底价事实必须保留: %+v", advice)
	}
	if !strings.Contains(advice.Reason, "未校准") {
		t.Fatalf("说明文案必须写明未校准: %q", advice.Reason)
	}
}

// TestBuildPressureAdviceCapsOverDays 验证超出天数参与相乘时有上限封顶：
// 封顶的作用是防止 perDayCents × 超出天数 在极端时间戳下整数溢出回绕，
// 而不是防止建议价变负（建议价不低于冻结底价由底价约束保证）。
func TestBuildPressureAdviceCapsOverDays(t *testing.T) {
	// now 是本次计算使用的当前时间。
	now := int64(1_800_000_000)
	// overDays 是超出阈值的天数，取远超封顶值的情形。
	overDays := maxPressureOverDays + 100
	// listedAtUnix 是「阈值 + 超出天数」之前的上架时间。
	listedAtUnix := now - (30+int64(overDays))*secondsPerDay
	// advice、needed 保存提醒结论与是否需要提醒。
	advice, needed := BuildPressureAdvice(now, listedAtUnix, 20000, 0, 30)
	if !needed {
		t.Fatal("极端压货必须提醒")
	}
	// wantDropCents 是按封顶天数算出的下探幅度：每天 200 分，乘以封顶天数后封顶在预期售价。
	wantDropCents := int64(200) * int64(maxPressureOverDays)
	if wantDropCents > 20000 {
		wantDropCents = 20000
	}
	if advice.ActualDropCents != wantDropCents {
		t.Fatalf("下探幅度必须按封顶天数计算: got=%d want=%d", advice.ActualDropCents, wantDropCents)
	}
	// 零底价下建议价允许为负：防止变负是冻结底价的责任，不是封顶天数的责任。
	if advice.SuggestedPriceCents != 20000-wantDropCents {
		t.Fatalf("建议价必须等于预期售价减下探幅度: %+v", advice)
	}
}

// TestBuildPressureAdviceFloorStopsDownwardDrift 验证非零冻结底价会把建议价托在底价上：
// 无论压货多久，建议价都不会跌破底价，下探幅度也随之收敛到底价与预期售价之差。
func TestBuildPressureAdviceFloorStopsDownwardDrift(t *testing.T) {
	// now 是本次计算使用的当前时间。
	now := int64(1_800_000_000)
	// listedAtUnix 是远超封顶天数的上架时间。
	listedAtUnix := now - (30+maxPressureOverDays+100)*secondsPerDay
	// advice、needed 保存提醒结论与是否需要提醒。
	advice, needed := BuildPressureAdvice(now, listedAtUnix, 20000, 12000, 30)
	if !needed {
		t.Fatal("极端压货必须提醒")
	}
	if advice.SuggestedPriceCents != 12000 || advice.ActualDropCents != 8000 {
		t.Fatalf("建议价必须被冻结底价托住: %+v", advice)
	}
	if advice.SuggestedPriceCents < advice.FloorPriceCents {
		t.Fatalf("建议价不得跌破冻结底价: %+v", advice)
	}
}

// TestBuildPressureAdviceSurvivesExtremeTimestamps 验证极端上架时间不会让下探幅度整数溢出回绕：
// 封顶天数就是为此而设，回绕会让建议价变成方向相反的天文数字。
func TestBuildPressureAdviceSurvivesExtremeTimestamps(t *testing.T) {
	// now 是本次计算使用的当前时间。
	now := int64(1_800_000_000)
	// listedAtUnix 是一个极早但仍为正的上架时间，超出天数远超封顶值。
	listedAtUnix := int64(1)
	// advice、needed 保存提醒结论与是否需要提醒。
	advice, needed := BuildPressureAdvice(now, listedAtUnix, 20000, 12000, 30)
	if !needed {
		t.Fatal("极早上架必须提醒")
	}
	if advice.ActualDropCents < 0 || advice.SuggestedPriceCents > advice.ExpectedPriceCents {
		t.Fatalf("封顶必须防止溢出回绕: %+v", advice)
	}
	if advice.SuggestedPriceCents < advice.FloorPriceCents {
		t.Fatalf("建议价不得跌破冻结底价: %+v", advice)
	}
}

// TestBuildPressureAdviceFloorsPressureDays 验证压货天数向下取整：
// 不足一天的零头不得算作一整天，否则刚上架就会误报压货。
func TestBuildPressureAdviceFloorsPressureDays(t *testing.T) {
	// now 是本次计算使用的当前时间。
	now := int64(1_800_000_000)
	// listedAtUnix 是 30 天零 23 小时前的上架时间；压货天数必须仍是 30，超过天数必须是 0（不提醒）。
	listedAtUnix := now - 30*secondsPerDay - 23*3600
	// advice、needed 保存提醒结论与是否需要提醒。
	advice, needed := BuildPressureAdvice(now, listedAtUnix, 20000, 10000, 30)
	if needed {
		t.Fatalf("不足一天的零头不得计入压货天数: %+v", advice)
	}
	// listedAtUnixAfter 是 31 天零 1 秒前的上架时间；压货天数必须是 31，超出 1 天。
	listedAtUnixAfter := now - 31*secondsPerDay - 1
	// afterAdvice、afterNeeded 保存跨过阈值后的提醒结论。
	afterAdvice, afterNeeded := BuildPressureAdvice(now, listedAtUnixAfter, 20000, 10000, 30)
	if !afterNeeded || afterAdvice.PressureDays != 31 || afterAdvice.OverDays != 1 {
		t.Fatalf("跨过阈值必须提醒且天数向下取整: advice=%+v needed=%v", afterAdvice, afterNeeded)
	}
}

// TestBuildPressureAdviceNeverSuggestsWhenClockRunsBackwards 验证当前时间早于上架时间时不提醒：
// 时钟回拨或上架时间被写错都不能产出负压货天数的建议。
func TestBuildPressureAdviceNeverSuggestsWhenClockRunsBackwards(t *testing.T) {
	// now 是本次计算使用的当前时间。
	now := int64(1_800_000_000)
	// advice、needed 保存提醒结论与是否需要提醒；上架时间被故意设在当前时间之后。
	advice, needed := BuildPressureAdvice(now, now+10*secondsPerDay, 20000, 10000, 30)
	if needed || advice != (PressureAdvice{}) {
		t.Fatalf("当前时间早于上架时间时不得提醒: advice=%+v needed=%v", advice, needed)
	}
}
