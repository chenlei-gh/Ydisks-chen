package resale

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

// advProfitSamples 用零费用口径构造指定买入资金与净利序列，实际成交额等于买入资金加净利。
func advProfitSamples(category string, capitalCents int64, netCents ...int64) []SoldProfitSample {
	// samples 是同一品类的独立利润样本，卖出运费保持 0 以使用测试设置的兜底值。
	samples := make([]SoldProfitSample, 0, len(netCents))
	// netCentsValue 是当前样本的预估净利，单位分。
	for _, netCentsValue := range netCents {
		samples = append(samples, SoldProfitSample{Category: category, BuyPriceCents: capitalCents, AmountCents: capitalCents + netCentsValue})
	}
	return samples
}

// TestMVTInsufficientTurnoverBranches 验证无有效已售耗时与无正买入资金时均返回非 nil 空明细。
func TestMVTInsufficientTurnoverBranches(t *testing.T) {
	// noTurnoverInputs 覆盖空观测和全部右删失观测。
	noTurnoverInputs := [][]LiquidityRow{nil, {{Category: "手机", ElapsedSeconds: secondsPerDay, Censored: true}}}
	// kmRows 是当前无有效已售耗时的输入。
	for _, kmRows := range noTurnoverInputs {
		// result 不应进入任何在售信号计算。
		result := ComputeMVTSignals(fakeBriefNowUnix, kmRows, nil, []ListedCandidateRow{{PurchaseID: 1}}, CostSettings{})
		if result.Status != "insufficient_turnover" || result.TurnoverSampleCount != 0 || result.Items == nil || len(result.Items) != 0 || result.SwitchCostCents != 0 {
			t.Fatalf("无已售耗时应返回空明细: %+v", result)
		}
	}
	// validTurnover 提供一条一天持有的已售事件。
	validTurnover := []LiquidityRow{{Category: "手机", ElapsedSeconds: secondsPerDay}}
	// noCapital 仅有买入资金非正的样本。
	noCapital := []SoldProfitSample{{Category: "手机", AmountCents: 1000, BuyPriceCents: 0, BuyShippingCents: 0}}
	// noCapitalResult 保留耗时统计但不产生资金基准和信号。
	noCapitalResult := ComputeMVTSignals(fakeBriefNowUnix, validTurnover, noCapital, []ListedCandidateRow{{PurchaseID: 1}}, CostSettings{})
	if noCapitalResult.Status != "insufficient_turnover" || noCapitalResult.TurnoverSampleCount != 1 || noCapitalResult.AvgHoldSeconds != secondsPerDay || noCapitalResult.ProfitSampleCount != 0 || noCapitalResult.Items == nil || len(noCapitalResult.Items) != 0 {
		t.Fatalf("无正买入资金分支错误: %+v", noCapitalResult)
	}
}

// TestMVTMissingClearPriceKeepsKM 验证底价与期望价均无效时金额全零但 KM 概率仍保留。
func TestMVTMissingClearPriceKeepsKM(t *testing.T) {
	// kmRows 的一条一天已售事件使手机类目 7 日售出概率为 100%。
	kmRows := []LiquidityRow{{Category: "手机", ElapsedSeconds: secondsPerDay}}
	// profits 提供有效资金基准，确保缺失价格不是顶层样本不足。
	profits := advProfitSamples("手机", 10000, 1000)
	// listed 的底价与期望价均非正，无法估算出清回款。
	listed := []ListedCandidateRow{{PurchaseID: 9, Category: " 手机 ", ListedAtUnix: fakeBriefNowUnix - 2*secondsPerDay}}
	// result 是缺出清价场景信号。
	result := ComputeMVTSignals(fakeBriefNowUnix, kmRows, profits, listed, CostSettings{})
	if result.Status != "ready" || len(result.Items) != 1 {
		t.Fatalf("有效资金基准应进入 ready: %+v", result)
	}
	// item 是缺出清价候选项。
	item := result.Items[0]
	if item.Action != "hold" || item.KM7DaySellProbBps != 10000 || item.ClearPriceCents != 0 || item.ClearProceedsCents != 0 || item.ExpectedNetCents != 0 || item.ExpectedHold7dProfitCents != 0 || item.LiquidateReinvest7dGainCents != 0 || item.MarginalAdvantageCents != 0 {
		t.Fatalf("缺出清价必须金额全零并保留 KM: %+v", item)
	}
}

// TestMVTMarginalZeroOneAndNegativeBoundaries 用独立算术构造边际差额 -1、0、1 分并验证动作闭集。
func TestMVTMarginalZeroOneAndNegativeBoundaries(t *testing.T) {
	// kmRows 的唯一已售事件持有 7 天，且空类目不向在售候选提供 KM 售出概率。
	kmRows := []LiquidityRow{{ElapsedSeconds: 7 * secondsPerDay}}
	// profits 的资金 10000 分、净利 10003 分，手算日收益率为 1429 bps。
	profits := advProfitSamples("", 10000, 10003)
	// listed 的再投资资金分别为 299、300、301 分，七日系数为 1.0003，扣 300 分后边际分别为 -1、0、1。
	listed := []ListedCandidateRow{
		{PurchaseID: 1, ExpectedPriceCents: 10000, BuyPriceCents: 299, ListedAtUnix: fakeBriefNowUnix - 10*secondsPerDay},
		{PurchaseID: 2, ExpectedPriceCents: 10000, BuyPriceCents: 300, ListedAtUnix: fakeBriefNowUnix + secondsPerDay},
		{PurchaseID: 3, Title: strings.Repeat("题", 100), ExpectedPriceCents: 10000, BuyPriceCents: 301, ListedAtUnix: fakeBriefNowUnix - 10*secondsPerDay},
	}
	// originalListed 与 originalProfits 用于验证两个入参切片均未被修改。
	originalListed, originalProfits := append([]ListedCandidateRow(nil), listed...), append([]SoldProfitSample(nil), profits...)
	// result 是三个精确边际边界的计算结果。
	result := ComputeMVTSignals(fakeBriefNowUnix, kmRows, profits, listed, CostSettings{})
	if result.Status != "ready" || result.ShopDailyReturnBps != 1429 || result.AvgHoldSeconds != 7*secondsPerDay || result.SwitchCostCents != 300 {
		t.Fatalf("MVT 全店基准手算错误: %+v", result)
	}
	if !reflect.DeepEqual(listed, originalListed) || !reflect.DeepEqual(profits, originalProfits) {
		t.Fatalf("MVT 纯函数不得修改入参")
	}
	if len(result.Items) != 3 {
		t.Fatalf("应输出三个边界候选: %+v", result.Items)
	}
	// wantMargins 与 wantActions 是独立手算的边际和动作序列。
	wantMargins, wantActions := []int64{-1, 0, 1}, []string{"hold", "hold", "liquidate"}
	// index 是当前候选下标。
	for index, item := range result.Items {
		if item.MarginalAdvantageCents != wantMargins[index] || item.Action != wantActions[index] {
			t.Fatalf("边际动作边界错误: index=%d item=%+v", index, item)
		}
		if item.ExpectedHold7dProfitCents != 0 {
			t.Fatalf("KM=0 时持有 7 日期望必须为 0: %+v", item)
		}
	}
	if result.Items[1].PressureDays != 0 {
		t.Fatalf("当前时间早于上架时间时压货天数必须为 0: %+v", result.Items[1])
	}
	if utf8.RuneCountInString(result.Items[2].Title) != 80 {
		t.Fatalf("MVT 标题应截断到 80 rune: %d", utf8.RuneCountInString(result.Items[2].Title))
	}
}

// TestMVTEvaluatesNegativeReturnAndDefaultShipping 验证负日收益参与再投资以及零卖出运费采用默认值。
func TestMVTEvaluatesNegativeReturnAndDefaultShipping(t *testing.T) {
	// kmRows 提供一天平均持有期。
	kmRows := []LiquidityRow{{ElapsedSeconds: secondsPerDay}}
	// negativeProfits 的资金 10000 分、净亏 5000 分，手算日收益率为 -5000 bps。
	negativeProfits := advProfitSamples("", 10000, -5000)
	// negativeListed 的再投资资金为 1000 分，七日再投资损失 3500 分，另扣 300 分切换成本。
	negativeListed := []ListedCandidateRow{{PurchaseID: 1, ExpectedPriceCents: 10000, BuyPriceCents: 1000, ListedAtUnix: fakeBriefNowUnix}}
	// negativeResult 验证负收益不会被钳为零。
	negativeResult := ComputeMVTSignals(fakeBriefNowUnix, kmRows, negativeProfits, negativeListed, CostSettings{})
	if negativeResult.ShopDailyReturnBps != -5000 || len(negativeResult.Items) != 1 || negativeResult.Items[0].LiquidateReinvest7dGainCents != -3800 || negativeResult.Items[0].MarginalAdvantageCents != -3800 || negativeResult.Items[0].Action != "hold" {
		t.Fatalf("负日收益参与再投资计算错误: %+v", negativeResult)
	}
	// settings 的默认卖出运费为 100 分。
	settings := CostSettings{DefaultSellShippingCents: 100}
	// shippingProfits 在零卖出运费下兜底 100 分，成交额扣除运费后的净利 900 分对应日收益 900 bps。
	shippingProfits := advProfitSamples("", 10000, 1000)
	// shippingListed 的卖出价和买入价均为 10000 分，默认运费使净回款为 -100 分。
	shippingListed := []ListedCandidateRow{{PurchaseID: 2, ExpectedPriceCents: 10000, BuyPriceCents: 10000, SellShippingCents: 0, ListedAtUnix: fakeBriefNowUnix}}
	// shippingResult 验证默认运费同时作用于利润基准和候选出清。
	shippingResult := ComputeMVTSignals(fakeBriefNowUnix, kmRows, shippingProfits, shippingListed, settings)
	if shippingResult.ShopDailyReturnBps != 900 || len(shippingResult.Items) != 1 || shippingResult.Items[0].ClearProceedsCents != -100 || shippingResult.Items[0].ExpectedNetCents != -100 {
		t.Fatalf("默认卖出运费兜底错误: %+v", shippingResult)
	}
}

// TestFractionalKellyCapsAtQuarter 验证 fFull=1.2 与 fFull=4 都精确封顶 2500 bps，并核对建议硬上限舍入。
func TestFractionalKellyCapsAtQuarter(t *testing.T) {
	// samplesA 的两笔收益率均为 0.003，varEff=0.0025，因而 fFull=1.2、0.25 倍分数凯利为 0.3 并封顶 0.25。
	samplesA := advProfitSamples("A", 10000, 30, 30)
	// samplesB 的两笔收益率均为 0.01，fFull=4，同样必须封顶 0.25。
	samplesB := advProfitSamples("B", 10000, 100, 100)
	// samples 合并两个品类，同时验证输出按类目字典序。
	samples := append(append([]SoldProfitSample{}, samplesA...), samplesB...)
	// original 是输入副本，纯函数不得改变样本顺序或字段。
	original := append([]SoldProfitSample(nil), samples...)
	// settings 配置 10000 分硬上限，25% 建议值应为 2500 分。
	settings := CostSettings{MaxBuyPriceCents: 10000}
	// result 是两个高正期望低波动品类的凯利观察。
	result := ComputeFractionalKelly(samples, settings)
	if !reflect.DeepEqual(samples, original) {
		t.Fatalf("凯利纯函数修改了入参")
	}
	if result.Status != "ready" || !result.HardCapConfigured || result.HardCapCents != 10000 || len(result.Items) != 2 {
		t.Fatalf("凯利顶层结果错误: %+v", result)
	}
	// item 分别对应 fFull=1.2 和 fFull=4 的品类。
	for _, item := range result.Items {
		if item.Status != "ready" || item.FractionKellyBps != AdvancedModelKellyMaxFractionBps {
			t.Fatalf("分数凯利必须精确等于封顶常量: category=%s item=%+v", item.Category, item)
		}
		if item.FractionKellyBps != 2500 {
			t.Fatalf("分数凯利必须精确封顶 2500 bps: category=%s item=%+v", item.Category, item)
		}
		if item.SuggestedCapCents != 2500 || item.SuggestedCapCents > settings.MaxBuyPriceCents {
			t.Fatalf("25%% 建议硬上限错误: %+v", item)
		}
		// expectedCap 是根据输出 bps 独立换算的建议金额，允许最多 1 分浮点舍入误差。
		expectedCap := float64(settings.MaxBuyPriceCents) * float64(item.FractionKellyBps) / 10000.0
		if math.Abs(float64(item.SuggestedCapCents)-expectedCap) > 1 {
			t.Fatalf("建议金额舍入误差超过 1 分: item=%+v expected=%f", item, expectedCap)
		}
	}
	if result.Items[0].MeanReturnBps != 30 || result.Items[1].MeanReturnBps != 100 || result.Items[0].VolatilityBps != 500 || result.Items[1].VolatilityBps != 500 {
		t.Fatalf("低波动收益率或方差下限错误: %+v", result.Items)
	}
}

// TestFractionalKellyNegativeMeanAndInsufficientSamples 验证负均值零仓位、单样本不压硬上限与无 ready 顶层状态。
func TestFractionalKellyNegativeMeanAndInsufficientSamples(t *testing.T) {
	// settings 配置 5000 分硬上限。
	settings := CostSettings{MaxBuyPriceCents: 5000}
	// negative 的两笔收益率均为 -0.003，方差下限仍为 0.0025，负仓位必须归零。
	negative := ComputeFractionalKelly(advProfitSamples("亏损", 10000, -30, -30), settings)
	if len(negative.Items) != 1 || negative.Items[0].FractionKellyBps != 0 || negative.Items[0].SuggestedCapCents != 0 || negative.Items[0].MeanReturnBps != -30 || negative.Items[0].VolatilityBps != 500 {
		t.Fatalf("负均值凯利分支错误: %+v", negative)
	}
	// insufficient 只有一个有效样本，建议值保持既有硬上限且不产生 ready 品类。
	insufficient := ComputeFractionalKelly(advProfitSamples("单品", 10000, 30), settings)
	if insufficient.Status != "insufficient_category_samples" || insufficient.Items == nil || len(insufficient.Items) != 1 {
		t.Fatalf("无 ready 品类时顶层状态错误: %+v", insufficient)
	}
	if insufficient.Items[0].Status != "insufficient_category_samples" || insufficient.Items[0].SuggestedCapCents != 5000 || insufficient.Items[0].FractionKellyBps != 0 {
		t.Fatalf("单样本不得压低硬上限: %+v", insufficient.Items[0])
	}
	// skipped 包含空类目和非正买入资金行，全部跳过后 Items 仍须非 nil。
	skipped := ComputeFractionalKelly([]SoldProfitSample{{Category: " ", BuyPriceCents: 10000, AmountCents: 10030}, {Category: "有效", BuyPriceCents: 0, AmountCents: 100}}, settings)
	if skipped.Status != "insufficient_category_samples" || skipped.Items == nil || len(skipped.Items) != 0 {
		t.Fatalf("空类目与非正资金必须跳过: %+v", skipped)
	}
}

// TestFractionalKellyWithoutHardCap 验证未配置硬上限时仍展示比例但不建议金额并给出固定提示。
func TestFractionalKellyWithoutHardCap(t *testing.T) {
	// result 使用两笔相同正收益样本，但未配置 max_buy_price_cents。
	result := ComputeFractionalKelly(advProfitSamples("手机", 10000, 30, 30), CostSettings{})
	if result.HardCapConfigured || result.HardCapCents != 0 || result.Status != "ready" || len(result.Items) != 1 {
		t.Fatalf("未配置硬上限的顶层字段错误: %+v", result)
	}
	if result.Items[0].SuggestedCapCents != 0 || result.Items[0].FractionKellyBps != 2500 || !strings.Contains(result.Items[0].Reason, "未配置单笔硬上限 max_buy_price_cents") {
		t.Fatalf("未配置硬上限时不得建议金额: %+v", result.Items[0])
	}
}
