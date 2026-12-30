package resale

import "testing"

// TestLiquiditySurvivalByCategoryComputesRightCensoredKM 验证右删失场景的生存率、中位数与概率手算结果。
func TestLiquiditySurvivalByCategoryComputesRightCensoredKM(t *testing.T) {
	// rows 按乱序给出四天观测：第 1、3、4 天售出，第 2 天右删失。
	rows := []LiquidityRow{
		{Category: "数码", ElapsedSeconds: 4 * secondsPerDay},
		{Category: "数码", ElapsedSeconds: 2 * secondsPerDay, Censored: true},
		{Category: "数码", ElapsedSeconds: secondsPerDay},
		{Category: "数码", ElapsedSeconds: 3 * secondsPerDay},
	}
	// stats 是手算序列 S(1)=3/4、S(3)=1/2、S(4)=0 对应的汇总。
	stats := liquiditySurvivalByCategory(rows, "数码")
	if stats.SoldCount != 3 || stats.CensoredCount != 1 {
		t.Fatalf("售出与删失计数异常: %+v", stats)
	}
	if !stats.MedianReached || stats.MedianDaysToSell != 3 {
		t.Fatalf("S(3)=0.5，因此中位数必须是 3 天: %+v", stats)
	}
	if stats.SellProb7DaysBps != 10000 || stats.SellProb14DaysBps != 10000 || stats.SellProb30DaysBps != 10000 {
		t.Fatalf("第 4 天最后一个风险观测售出后生存率为 0，三个窗口都应为 10000 基点: %+v", stats)
	}
	if rows[0].ElapsedSeconds != 4*secondsPerDay || rows[1].ElapsedSeconds != 2*secondsPerDay {
		t.Fatalf("KM 排序不得改写调用方观测顺序: %+v", rows)
	}
}

// TestLiquiditySurvivalByCategoryKeepsSameTimeCensoredInRiskSet 验证同刻删失在事件处理前仍属于风险集。
func TestLiquiditySurvivalByCategoryKeepsSameTimeCensoredInRiskSet(t *testing.T) {
	// rows 在第 1 天同时有一件售出与一件删失，第 2 天再售出一件。
	rows := []LiquidityRow{
		{Category: "数码", ElapsedSeconds: secondsPerDay},
		{Category: "数码", ElapsedSeconds: secondsPerDay, Censored: true},
		{Category: "数码", ElapsedSeconds: 2 * secondsPerDay},
	}
	// stats 的正确手算为 S(1)=2/3、S(2)=0；若先移除同刻删失会错误得到 S(1)=1/2。
	stats := liquiditySurvivalByCategory(rows, "数码")
	if stats.SoldCount != 2 || stats.CensoredCount != 1 || !stats.MedianReached || stats.MedianDaysToSell != 2 {
		t.Fatalf("同刻删失必须先计入风险集: %+v", stats)
	}
	if stats.SellProb7DaysBps != 10000 || stats.SellProb14DaysBps != 10000 || stats.SellProb30DaysBps != 10000 {
		t.Fatalf("第 2 天最后一个风险观测售出后，三个窗口都必须为 10000 基点: %+v", stats)
	}
}

// TestLiquiditySurvivalByCategoryHandlesOnlyCensoredRows 验证纯右删失不会伪造售出、中位数或概率。
func TestLiquiditySurvivalByCategoryHandlesOnlyCensoredRows(t *testing.T) {
	// rows 只有第 1 天与第 40 天两条右删失，没有任何售出事件。
	rows := []LiquidityRow{
		{Category: "数码", ElapsedSeconds: secondsPerDay, Censored: true},
		{Category: "数码", ElapsedSeconds: 40 * secondsPerDay, Censored: true},
	}
	// stats 应保持零售出、零概率且未达到中位数。
	stats := liquiditySurvivalByCategory(rows, "数码")
	if stats.SoldCount != 0 || stats.CensoredCount != 2 || stats.MedianReached || stats.MedianDaysToSell != 0 {
		t.Fatalf("纯删失不得产生售出或中位数: %+v", stats)
	}
	if stats.SellProb7DaysBps != 0 || stats.SellProb14DaysBps != 0 || stats.SellProb30DaysBps != 0 {
		t.Fatalf("没有售出事件时三个窗口概率都必须为零: %+v", stats)
	}
}

// TestLiquiditySurvivalByCategoryHonorsHorizonBoundaries 验证 7、14、30 天窗口恰含边界事件而排除边界后事件。
func TestLiquiditySurvivalByCategoryHonorsHorizonBoundaries(t *testing.T) {
	// rows 是六个独立售出事件，分别落在三个窗口边界、边界后一秒与 30 天之后。
	rows := []LiquidityRow{
		{Category: "数码", ElapsedSeconds: 7 * secondsPerDay},
		{Category: "数码", ElapsedSeconds: 7*secondsPerDay + 1},
		{Category: "数码", ElapsedSeconds: 14 * secondsPerDay},
		{Category: "数码", ElapsedSeconds: 14*secondsPerDay + 1},
		{Category: "数码", ElapsedSeconds: 30 * secondsPerDay},
		{Category: "数码", ElapsedSeconds: 30*secondsPerDay + 1},
	}
	// stats 的三个概率依次使用 S(7)=5/6、S(14)=1/2、S(30)=1/6。
	stats := liquiditySurvivalByCategory(rows, "数码")
	if stats.SellProb7DaysBps != 1667 || stats.SellProb14DaysBps != 5000 || stats.SellProb30DaysBps != 8333 {
		t.Fatalf("窗口边界事件选择异常: %+v", stats)
	}
	if !stats.MedianReached || stats.MedianDaysToSell != 14 {
		t.Fatalf("第三个事件在第 14 天使生存率降至一半: %+v", stats)
	}
}

// TestSellProbabilityBpsRoundsAndClamps 验证概率基点四舍五入与两端钳制。
func TestSellProbabilityBpsRoundsAndClamps(t *testing.T) {
	// cases 覆盖正常概率、循环小数与超出数学区间的防御性输入。
	cases := []struct {
		// name 是子测试名称。
		name string
		// survival 是待转换的累计生存率。
		survival float64
		// want 是期望的累计售出概率基点。
		want int
	}{
		{name: "零售出", survival: 1, want: 0},
		{name: "一半售出", survival: 0.5, want: 5000},
		{name: "三分之一售出", survival: 2.0 / 3.0, want: 3333},
		{name: "生存率异常偏高", survival: 1.1, want: 0},
		{name: "生存率异常偏低", survival: -0.1, want: 10000},
	}
	// testCase 是当前遍历的概率转换组合。
	for _, testCase := range cases {
		// 子测试上下文 t 用于分别报告不同生存率输入。
		t.Run(testCase.name, func(t *testing.T) {
			// got 是实际转换出的累计售出概率基点。
			got := sellProbabilityBps(testCase.survival)
			if got != testCase.want {
				t.Fatalf("概率基点异常: got=%d want=%d", got, testCase.want)
			}
		})
	}
}
