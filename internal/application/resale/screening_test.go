package resale

import (
	"math"
	"strings"
	"testing"
)

// screeningRulesSample 返回一组可通过全部四层筛选的默认规则：费率之和 800 bps、默认卖出运费 800 分、
// 默认目标毛利 2000 分、压货阈值 30 天，类目与关键词限制全部留空。
func screeningRulesSample() ScreeningRules {
	return ScreeningRules{
		CostSettings: CostSettings{
			PlatformFeeBps:           500,
			ReturnLossBps:            300,
			DefaultSellShippingCents: 800,
			DefaultTargetProfitCents: 2000,
		},
		MaxPressureDays: 30,
	}
}

// screeningCandidateSample 返回一条默认候选：全新成色、要价 5000 分、卖家不收运费。
func screeningCandidateSample() ScreeningCandidate {
	return ScreeningCandidate{
		Title:         "索尼 WH-1000XM4 头戴耳机",
		Description:   "自用闲置，箱说齐全",
		Category:      "数码",
		Brand:         "索尼",
		Model:         "WH-1000XM4",
		Condition:     "全新",
		Accessories:   "充电线、收纳盒",
		AskPriceCents: 5000,
	}
}

// screeningStatsSample 返回一组有行情的统计：样本 20 条、在售价中位数 20000 分。
func screeningStatsSample() MarketStats {
	return MarketStats{
		SampleCount:         20,
		MedianPriceCents:    20000,
		P25PriceCents:       18000,
		P75PriceCents:       22000,
		MinPriceCents:       15000,
		MaxPriceCents:       26000,
		FreeShippingRateBps: 7000,
	}
}

// screeningLiquiditySample 返回一组流动性参照：同类历史成交 10 笔、成交天数中位数 7 天。
func screeningLiquiditySample() LiquidityStats {
	return LiquidityStats{SoldCount: 10, MedianDaysToSell: 7}
}

// screeningCostBreakdown 按第三层固定项口径重建成本输入，用于把反解结果代回第一批正算公式。
// buyPriceCents、buyShippingCents、sellShippingCents、targetProfitCents 是四项金额，单位为分；
// platformFeeBps、returnLossBps 是两种费率，单位为万分比；返回值是正算公式的成本输入。
func screeningCostBreakdown(buyPriceCents, buyShippingCents, sellShippingCents, targetProfitCents int64, platformFeeBps, returnLossBps int) CostBreakdown {
	return CostBreakdown{
		BuyPriceCents:     buyPriceCents,
		BuyShippingCents:  buyShippingCents,
		SellShippingCents: sellShippingCents,
		TargetProfitCents: targetProfitCents,
		PlatformFeeBps:    platformFeeBps,
		ReturnLossBps:     returnLossBps,
	}
}

// findScreeningLayer 按层名取出一层留痕；layers 是四层留痕；name 是层名；
// 返回值依次是该层留痕与是否找到。
func findScreeningLayer(layers []LayerResult, name string) (LayerResult, bool) {
	// layer 是当前遍历的留痕。
	for _, layer := range layers {
		if layer.Layer == name {
			return layer, true
		}
	}
	return LayerResult{}, false
}

// containsScreeningWarning 判断警示列表里是否存在包含指定片段的条目；warnings 是待检查的警示；
// fragment 是必须出现的文本片段；返回值表示是否命中。
func containsScreeningWarning(warnings []string, fragment string) bool {
	// warning 是当前遍历的警示文本。
	for _, warning := range warnings {
		if strings.Contains(warning, fragment) {
			return true
		}
	}
	return false
}

// TestScreenBuysWhenAllLayersPass 验证四层全部通过时给出建议买，并留下完整的四层金额留痕。
func TestScreenBuysWhenAllLayersPass(t *testing.T) {
	// result 是默认场景的筛选结果：预期售价 20000 分，最高可出价 15600 分，毛利 12600 分，日均 1800 分。
	result := Screen(screeningCandidateSample(), screeningStatsSample(), screeningLiquiditySample(), screeningRulesSample())
	if result.Decision != DecisionBuy {
		t.Fatalf("决策=%s want %s，留痕=%+v", result.Decision, DecisionBuy, result.Layers)
	}
	if !result.Calibrated || result.ExpectedPriceCents != 20000 {
		t.Fatalf("预期售价=%d 校准=%v want 20000/true", result.ExpectedPriceCents, result.Calibrated)
	}
	if result.MaxBidCents != 15600 {
		t.Fatalf("最高可出价=%d want 15600", result.MaxBidCents)
	}
	if result.EstimatedProfitCents != 12600 {
		t.Fatalf("预估毛利=%d want 12600", result.EstimatedProfitCents)
	}
	if result.PressureDays != 7 || result.ProfitPerDayCents != 1800 {
		t.Fatalf("压货天数=%d 日均毛利=%d want 7/1800", result.PressureDays, result.ProfitPerDayCents)
	}
	if len(result.Layers) != 4 {
		t.Fatalf("留痕层数=%d want 4", len(result.Layers))
	}
	// layer 是当前遍历的留痕；四层必须全部通过。
	for _, layer := range result.Layers {
		if !layer.Passed {
			t.Fatalf("层 %s 未通过：%s", layer.Layer, layer.Reason)
		}
	}
	if result.Warnings == nil || len(result.Warnings) != 0 {
		t.Fatalf("全通过场景不应有警示，got %v", result.Warnings)
	}
}

// TestScreenHardFilterRejections 验证五类硬过滤各自命中时判为不买，并在留痕里写明原因。
func TestScreenHardFilterRejections(t *testing.T) {
	// cases 是「硬过滤类别、规则改动、候选改动、留痕必须包含的片段」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// mutateRules 改写默认规则以触发该类硬过滤。
		mutateRules func(*ScreeningRules)
		// mutateCandidate 改写默认候选以触发该类硬过滤。
		mutateCandidate func(*ScreeningCandidate)
		// wantReason 是硬过滤留痕理由必须包含的片段。
		wantReason string
	}{
		{
			name: "类目不在白名单",
			mutateRules: func(rules *ScreeningRules) {
				rules.AllowedCategories = []string{"家电", "服饰"}
			},
			mutateCandidate: func(candidate *ScreeningCandidate) {
				candidate.Category = "  数码  "
			},
			wantReason: "不在白名单",
		},
		{
			name: "要价超过单件买入上限",
			mutateRules: func(rules *ScreeningRules) {
				rules.MaxBuyPriceCents = 3000
			},
			wantReason: "超过单件买入上限",
		},
		{
			name: "命中品牌黑名单",
			mutateRules: func(rules *ScreeningRules) {
				rules.BannedBrandKeywords = []string{"sony", "索尼"}
			},
			wantReason: "命中品牌黑名单词",
		},
		{
			name: "命中需资质类目",
			mutateRules: func(rules *ScreeningRules) {
				rules.RequireQualified = []string{"医疗器械"}
			},
			mutateCandidate: func(candidate *ScreeningCandidate) {
				candidate.Title = "家用医疗器械 血压计"
			},
			wantReason: "命中需资质类目词",
		},
		{
			name: "命中虚拟或服务类",
			mutateRules: func(rules *ScreeningRules) {
				rules.VirtualKeywords = []string{"代练"}
			},
			mutateCandidate: func(candidate *ScreeningCandidate) {
				candidate.Description = "提供游戏代练服务"
			},
			wantReason: "命中虚拟或服务类词",
		},
	}
	// testCase 是当前遍历的硬过滤组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// rules、candidate 是本用例使用的规则与候选副本。
			rules, candidate := screeningRulesSample(), screeningCandidateSample()
			testCase.mutateRules(&rules)
			if testCase.mutateCandidate != nil {
				testCase.mutateCandidate(&candidate)
			}
			// result 是本用例的筛选结果。
			result := Screen(candidate, screeningStatsSample(), screeningLiquiditySample(), rules)
			if result.Decision != DecisionPass {
				t.Fatalf("决策=%s want %s", result.Decision, DecisionPass)
			}
			// hardLayer、found 是硬过滤层留痕与是否找到。
			hardLayer, found := findScreeningLayer(result.Layers, layerHardFilter)
			if !found || hardLayer.Passed {
				t.Fatalf("硬过滤层必须存在且不通过，got %+v found=%v", hardLayer, found)
			}
			if !strings.Contains(hardLayer.Reason, testCase.wantReason) {
				t.Fatalf("硬过滤理由=%q 未包含 %q", hardLayer.Reason, testCase.wantReason)
			}
		})
	}
}

// TestScreenHardFilterCollectsEveryReason 验证多个硬过滤条件同时命中时留痕合并全部原因，而不是只报第一条。
func TestScreenHardFilterCollectsEveryReason(t *testing.T) {
	// rules 同时启用类目白名单、金额上限与品牌黑名单。
	rules := screeningRulesSample()
	rules.AllowedCategories = []string{"家电"}
	rules.MaxBuyPriceCents = 1000
	rules.BannedBrandKeywords = []string{"索尼"}
	// result 是同时命中三类硬过滤的筛选结果。
	result := Screen(screeningCandidateSample(), screeningStatsSample(), screeningLiquiditySample(), rules)
	// hardLayer、found 是硬过滤层留痕与是否找到。
	hardLayer, found := findScreeningLayer(result.Layers, layerHardFilter)
	if !found {
		t.Fatal("硬过滤层必须存在")
	}
	// fragments 是留痕理由必须同时包含的三个片段。
	fragments := []string{"不在白名单", "超过单件买入上限", "命中品牌黑名单词"}
	// fragment 是当前检查的片段。
	for _, fragment := range fragments {
		if !strings.Contains(hardLayer.Reason, fragment) {
			t.Fatalf("硬过滤理由=%q 缺少 %q", hardLayer.Reason, fragment)
		}
	}
}

// TestScreenShortCircuitsLaterLayers 验证硬过滤命中后仍跑完四层留痕，后三层标记为被硬过滤短路。
func TestScreenShortCircuitsLaterLayers(t *testing.T) {
	// rules 启用品牌黑名单以触发硬过滤。
	rules := screeningRulesSample()
	rules.BannedBrandKeywords = []string{"索尼"}
	// result 是硬过滤命中的筛选结果。
	result := Screen(screeningCandidateSample(), screeningStatsSample(), screeningLiquiditySample(), rules)
	if result.Decision != DecisionPass {
		t.Fatalf("决策=%s want %s", result.Decision, DecisionPass)
	}
	// wantOrder 是留痕必须遵守的固定层序。
	wantOrder := []string{layerHardFilter, layerExpectedPrice, layerMaxBid, layerLiquidity}
	if len(result.Layers) != len(wantOrder) {
		t.Fatalf("留痕层数=%d want %d", len(result.Layers), len(wantOrder))
	}
	// index 是当前层在留痕中的下标。
	for index, wantName := range wantOrder {
		if result.Layers[index].Layer != wantName {
			t.Fatalf("第 %d 层=%s want %s", index, result.Layers[index].Layer, wantName)
		}
	}
	// laterLayers 是被短路的后三层。
	laterLayers := result.Layers[1:]
	// layer 是当前遍历的被短路层。
	for _, layer := range laterLayers {
		if layer.Passed {
			t.Fatalf("层 %s 被硬过滤短路后必须为不通过", layer.Layer)
		}
		if !strings.Contains(layer.Reason, "短路") || !strings.Contains(layer.Reason, "命中品牌黑名单词") {
			t.Fatalf("层 %s 理由=%q 未写明被硬过滤短路", layer.Layer, layer.Reason)
		}
	}
}

// TestScreenUnknownAskPriceDowngradesToWatch 验证要价未知只降级为观察并给出警示，而不是判为不买。
func TestScreenUnknownAskPriceDowngradesToWatch(t *testing.T) {
	// candidate 是把要价清零的候选副本。
	candidate := screeningCandidateSample()
	candidate.AskPriceCents = 0
	// result 是要价未知的筛选结果。
	result := Screen(candidate, screeningStatsSample(), screeningLiquiditySample(), screeningRulesSample())
	if result.Decision != DecisionWatch {
		t.Fatalf("决策=%s want %s", result.Decision, DecisionWatch)
	}
	if !containsScreeningWarning(result.Warnings, "要价未知") {
		t.Fatalf("警示=%v 缺少「要价未知」", result.Warnings)
	}
	// hardLayer、found 是硬过滤层留痕与是否找到；要价未知不能算硬过滤命中。
	hardLayer, found := findScreeningLayer(result.Layers, layerHardFilter)
	if !found || !hardLayer.Passed {
		t.Fatalf("要价未知不应命中硬过滤，got %+v found=%v", hardLayer, found)
	}
	// bidLayer、bidFound 是最高可出价层留痕与是否找到。
	bidLayer, bidFound := findScreeningLayer(result.Layers, layerMaxBid)
	if !bidFound || bidLayer.Passed || bidLayer.ValueCents != 15600 {
		t.Fatalf("要价未知时仍应算出最高可出价 15600，got %+v found=%v", bidLayer, bidFound)
	}
}

// TestConditionFactorTiers 验证成色系数各档位按完整词匹配，且顺序从新到旧。
func TestConditionFactorTiers(t *testing.T) {
	// cases 是「成色文本、期望系数、是否应识别出档位」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// condition 是成色文本。
		condition string
		// wantFactorBps 是期望系数，单位为万分比。
		wantFactorBps int
		// wantRecognized 表示是否应识别出档位。
		wantRecognized bool
	}{
		{name: "全新", condition: "全新", wantFactorBps: 10000, wantRecognized: true},
		{name: "未拆封", condition: "未拆封", wantFactorBps: 10000, wantRecognized: true},
		{name: "99新", condition: "99新", wantFactorBps: 10000, wantRecognized: true},
		{name: "100%", condition: "100%", wantFactorBps: 10000, wantRecognized: true},
		{name: "95新不被9成新误匹配", condition: "95新", wantFactorBps: 9200, wantRecognized: true},
		{name: "九五新", condition: "九五新", wantFactorBps: 9200, wantRecognized: true},
		{name: "9成新", condition: "9成新", wantFactorBps: 8500, wantRecognized: true},
		{name: "90%", condition: "90%", wantFactorBps: 8500, wantRecognized: true},
		{name: "8成新", condition: "8成新", wantFactorBps: 7500, wantRecognized: true},
		{name: "80%", condition: "80%", wantFactorBps: 7500, wantRecognized: true},
		{name: "有划痕", condition: "有划痕", wantFactorBps: 7500, wantRecognized: true},
		{name: "磨损", condition: "磨损", wantFactorBps: 7500, wantRecognized: true},
		{name: "大小写与空白不影响匹配", condition: "  全新  ", wantFactorBps: 10000, wantRecognized: true},
		{name: "同时含多档时取最新档", condition: "95新 有划痕", wantFactorBps: 9200, wantRecognized: true},
		{name: "空文本按默认系数", condition: "", wantFactorBps: 8000, wantRecognized: false},
		{name: "无法识别按默认系数", condition: "看不出来", wantFactorBps: 8000, wantRecognized: false},
	}
	// testCase 是当前遍历的成色组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// factorBps、recognized 是识别出的系数与是否识别成功。
			factorBps, recognized := matchConditionTier(testCase.condition)
			if factorBps != testCase.wantFactorBps || recognized != testCase.wantRecognized {
				t.Fatalf("系数=%d 识别=%v want %d/%v", factorBps, recognized, testCase.wantFactorBps, testCase.wantRecognized)
			}
			// onlyFactorBps 是只取系数、不关心是否识别成功时的对外接口返回值，单位为万分比。
			onlyFactorBps := conditionFactorBps(testCase.condition)
			if onlyFactorBps != testCase.wantFactorBps {
				t.Fatalf("conditionFactorBps=%d want %d", onlyFactorBps, testCase.wantFactorBps)
			}
		})
	}
}

// TestScreenUnrecognizedConditionWarns 验证成色无法识别时按 80% 估算并给出警示。
func TestScreenUnrecognizedConditionWarns(t *testing.T) {
	// candidate 是成色文本无法识别的候选副本。
	candidate := screeningCandidateSample()
	candidate.Condition = "看不出来"
	// result 是成色无法识别的筛选结果；预期售价 = 20000 × 8000 ÷ 10000 = 16000 分。
	result := Screen(candidate, screeningStatsSample(), screeningLiquiditySample(), screeningRulesSample())
	if result.ExpectedPriceCents != 16000 {
		t.Fatalf("预期售价=%d want 16000", result.ExpectedPriceCents)
	}
	if !containsScreeningWarning(result.Warnings, "成色无法识别，按 80% 估算") {
		t.Fatalf("警示=%v 缺少成色无法识别提示", result.Warnings)
	}
}

// TestScreenExpectedPriceCalibration 验证有行情与无行情两条路径的校准标记与金额。
func TestScreenExpectedPriceCalibration(t *testing.T) {
	// cases 是「行情输入、期望是否校准、期望预期售价、留痕必须包含的片段」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// stats 是行情统计。
		stats MarketStats
		// wantCalibrated 是期望的校准标记。
		wantCalibrated bool
		// wantExpectedCents 是期望的预期售价，单位为分。
		wantExpectedCents int64
		// wantReason 是预期售价层留痕必须包含的片段。
		wantReason string
	}{
		{
			name: "有行情且整除", stats: MarketStats{SampleCount: 20, MedianPriceCents: 20000},
			wantCalibrated: true, wantExpectedCents: 20000, wantReason: "成色系数 100%",
		},
		{
			name: "有行情但结果需向下取整", stats: MarketStats{SampleCount: 3, MedianPriceCents: 19999},
			wantCalibrated: true, wantExpectedCents: 19999, wantReason: "成色系数 100%",
		},
		{
			name: "无样本", stats: MarketStats{SampleCount: 0, MedianPriceCents: 20000},
			wantCalibrated: false, wantExpectedCents: 0, wantReason: "无行情数据",
		},
		{
			name: "有样本但中位数为零", stats: MarketStats{SampleCount: 12, MedianPriceCents: 0},
			wantCalibrated: false, wantExpectedCents: 0, wantReason: "无行情数据",
		},
		{
			name: "有样本但中位数为负", stats: MarketStats{SampleCount: 12, MedianPriceCents: -5000},
			wantCalibrated: false, wantExpectedCents: 0, wantReason: "无行情数据",
		},
	}
	// testCase 是当前遍历的行情组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// result 是本用例的筛选结果。
			result := Screen(screeningCandidateSample(), testCase.stats, screeningLiquiditySample(), screeningRulesSample())
			if result.Calibrated != testCase.wantCalibrated || result.ExpectedPriceCents != testCase.wantExpectedCents {
				t.Fatalf("校准=%v 预期售价=%d want %v/%d", result.Calibrated, result.ExpectedPriceCents, testCase.wantCalibrated, testCase.wantExpectedCents)
			}
			// priceLayer、found 是预期售价层留痕与是否找到。
			priceLayer, found := findScreeningLayer(result.Layers, layerExpectedPrice)
			if !found || priceLayer.Passed != testCase.wantCalibrated || priceLayer.ValueCents != testCase.wantExpectedCents {
				t.Fatalf("预期售价层=%+v found=%v", priceLayer, found)
			}
			if !strings.Contains(priceLayer.Reason, testCase.wantReason) {
				t.Fatalf("预期售价层理由=%q 未包含 %q", priceLayer.Reason, testCase.wantReason)
			}
			if !testCase.wantCalibrated {
				if result.Decision != DecisionWatch {
					t.Fatalf("未校准必须降级为观察，got %s", result.Decision)
				}
				if !containsScreeningWarning(result.Warnings, "无行情数据，预期售价未校准") {
					t.Fatalf("警示=%v 缺少未校准提示", result.Warnings)
				}
			}
		})
	}
}

// TestScreenFloorsExpectedPrice 验证预期售价按「中位数 × 系数 ÷ 10000」向下取整，不四舍五入。
func TestScreenFloorsExpectedPrice(t *testing.T) {
	// candidate 是 95 新成色的候选副本；预期售价 = 19999 × 9200 ÷ 10000 = 18399.08 → 18399。
	candidate := screeningCandidateSample()
	candidate.Condition = "95新"
	// stats 是中位数 19999 分的行情。
	stats := screeningStatsSample()
	stats.MedianPriceCents = 19999
	// result 是本用例的筛选结果。
	result := Screen(candidate, stats, screeningLiquiditySample(), screeningRulesSample())
	if result.ExpectedPriceCents != 18399 {
		t.Fatalf("预期售价=%d want 18399（向下取整）", result.ExpectedPriceCents)
	}
}

// maxBidCase 描述一组反解不变量用例：预期售价、两种费率与三项固定项。
type maxBidCase struct {
	// name 是子测试名称。
	name string
	// expectedCents 是预期售价，单位为分。
	expectedCents int64
	// platformFeeBps 是平台服务费率，单位为万分比。
	platformFeeBps int
	// returnLossBps 是退货损耗率，单位为万分比。
	returnLossBps int
	// buyShippingCents 是买入运费，单位为分。
	buyShippingCents int64
	// sellShippingCents 是卖出运费，单位为分。
	sellShippingCents int64
	// targetProfitCents 是目标毛利，单位为分。
	targetProfitCents int64
	// wantMaxBidCents 是期望的最高可出价原始值，单位为分。
	wantMaxBidCents int64
}

// TestComputeMaxBidIsMaximalInverse 验证反解出的 maxBid 是真正的最大可出价：
// 把 maxBid 代回第一批正算公式得到的最低售价不高于预期售价，而 maxBid+1 一定破底价。
func TestComputeMaxBidIsMaximalInverse(t *testing.T) {
	// cases 覆盖整除、非整除、零费率、高费率、小额预期售价、固定项大于预期售价与大额不溢出。
	cases := []maxBidCase{
		{name: "整除无余数", expectedCents: 20000, platformFeeBps: 500, returnLossBps: 300, sellShippingCents: 800, targetProfitCents: 2000, wantMaxBidCents: 15600},
		{name: "非整除需向下取整", expectedCents: 19999, platformFeeBps: 500, returnLossBps: 300, sellShippingCents: 800, targetProfitCents: 2000, wantMaxBidCents: 15599},
		{name: "零费率且无固定项", expectedCents: 10000, wantMaxBidCents: 10000},
		{name: "高费率", expectedCents: 50000, platformFeeBps: 4000, returnLossBps: 5000, buyShippingCents: 1000, sellShippingCents: 1500, targetProfitCents: 500, wantMaxBidCents: 2000},
		{name: "小额预期售价", expectedCents: 3, platformFeeBps: 100, returnLossBps: 100, wantMaxBidCents: 2},
		{name: "固定项大于预期售价", expectedCents: 1000, platformFeeBps: 500, returnLossBps: 300, buyShippingCents: 500, sellShippingCents: 800, targetProfitCents: 2000, wantMaxBidCents: -2380},
		{name: "预期售价为一分", expectedCents: 1, wantMaxBidCents: 1},
		{name: "预期售价为零且无固定项", expectedCents: 0, wantMaxBidCents: 0},
		{name: "预期售价为零但有固定项", expectedCents: 0, platformFeeBps: 500, returnLossBps: 300, sellShippingCents: 800, targetProfitCents: 2000, wantMaxBidCents: -2800},
		{name: "大额不溢出", expectedCents: 900_000_000_000, platformFeeBps: 500, returnLossBps: 300, sellShippingCents: 800, targetProfitCents: 2000, wantMaxBidCents: 827_999_997_200},
	}
	// testCase 是当前遍历的反解用例。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// candidate 是只带入买入运费的候选，其余字段不参与反解。
			candidate := ScreeningCandidate{AskShippingCents: testCase.buyShippingCents}
			// rules 是只带成本参数的筛选规则：费率与三项固定项来自用例表。
			rules := ScreeningRules{CostSettings: CostSettings{
				PlatformFeeBps:           testCase.platformFeeBps,
				ReturnLossBps:            testCase.returnLossBps,
				DefaultSellShippingCents: testCase.sellShippingCents,
				DefaultTargetProfitCents: testCase.targetProfitCents,
			}}
			// price 是已校准的预期售价结论，绕过第二层直接向反解提供预期售价。
			price := expectedPriceOutcome{expectedPriceCents: testCase.expectedCents, calibrated: true}
			// outcome 是第三层反解结论。
			outcome := computeMaxBid(candidate, rules, price)
			if outcome.maxBidCents != testCase.wantMaxBidCents {
				t.Fatalf("最高可出价=%d want %d", outcome.maxBidCents, testCase.wantMaxBidCents)
			}
			if outcome.infeasible != (outcome.maxBidCents <= 0) {
				t.Fatalf("不可行标记=%v 与最高可出价=%d 不一致", outcome.infeasible, outcome.maxBidCents)
			}
			// floorAtMax、errAtMax 是把 maxBid 作为买入价代回正算公式得到的最低售价与失败原因。
			floorAtMax, errAtMax := FloorPriceCents(screeningCostBreakdown(
				outcome.maxBidCents, testCase.buyShippingCents, testCase.sellShippingCents,
				testCase.targetProfitCents, testCase.platformFeeBps, testCase.returnLossBps))
			if errAtMax != nil {
				t.Fatalf("正算不应失败: %v", errAtMax)
			}
			if floorAtMax > testCase.expectedCents {
				t.Fatalf("按 maxBid=%d 买入时最低售价=%d 超过预期售价=%d，反解破底价", outcome.maxBidCents, floorAtMax, testCase.expectedCents)
			}
			// floorAbove、errAbove 是把 maxBid+1 作为买入价代回正算公式得到的最低售价与失败原因。
			floorAbove, errAbove := FloorPriceCents(screeningCostBreakdown(
				outcome.maxBidCents+1, testCase.buyShippingCents, testCase.sellShippingCents,
				testCase.targetProfitCents, testCase.platformFeeBps, testCase.returnLossBps))
			if errAbove != nil {
				t.Fatalf("正算不应失败: %v", errAbove)
			}
			if floorAbove <= testCase.expectedCents {
				t.Fatalf("按 maxBid+1=%d 买入时最低售价=%d 仍不高于预期售价=%d，maxBid 不是最大可出价", outcome.maxBidCents+1, floorAbove, testCase.expectedCents)
			}
		})
	}
}

// TestScreenMaxBidInvariantEndToEnd 验证经由 Screen 完整流程得到的最高可出价同样满足「不破底价且不能再加一分」。
func TestScreenMaxBidInvariantEndToEnd(t *testing.T) {
	// candidate、rules 是默认候选与默认规则。
	candidate, rules := screeningCandidateSample(), screeningRulesSample()
	// result 是默认场景的筛选结果。
	result := Screen(candidate, screeningStatsSample(), screeningLiquiditySample(), rules)
	// floorAtMax、errAtMax 是把结果里的最高可出价代回正算公式得到的最低售价与失败原因。
	floorAtMax, errAtMax := FloorPriceCents(screeningCostBreakdown(
		result.MaxBidCents, candidate.AskShippingCents, rules.CostSettings.DefaultSellShippingCents,
		rules.CostSettings.DefaultTargetProfitCents, rules.CostSettings.PlatformFeeBps, rules.CostSettings.ReturnLossBps))
	if errAtMax != nil {
		t.Fatalf("正算不应失败: %v", errAtMax)
	}
	if floorAtMax > result.ExpectedPriceCents {
		t.Fatalf("最高可出价=%d 时最低售价=%d 超过预期售价=%d", result.MaxBidCents, floorAtMax, result.ExpectedPriceCents)
	}
	// floorAbove、errAbove 是把最高可出价加一分后代回正算公式得到的最低售价与失败原因。
	floorAbove, errAbove := FloorPriceCents(screeningCostBreakdown(
		result.MaxBidCents+1, candidate.AskShippingCents, rules.CostSettings.DefaultSellShippingCents,
		rules.CostSettings.DefaultTargetProfitCents, rules.CostSettings.PlatformFeeBps, rules.CostSettings.ReturnLossBps))
	if errAbove != nil {
		t.Fatalf("正算不应失败: %v", errAbove)
	}
	if floorAbove <= result.ExpectedPriceCents {
		t.Fatalf("最高可出价+1=%d 时最低售价=%d 仍不高于预期售价=%d", result.MaxBidCents+1, floorAbove, result.ExpectedPriceCents)
	}
}

// TestScreenAskPriceVersusMaxBid 验证卖家要价低于、等于、高于最高可出价三种情况的判定与警示。
func TestScreenAskPriceVersusMaxBid(t *testing.T) {
	// cases 是「要价、期望决策、期望该层是否通过、期望警示片段」组合；默认场景最高可出价为 15600 分。
	cases := []struct {
		// name 是子测试名称。
		name string
		// askPriceCents 是卖家要价，单位为分。
		askPriceCents int64
		// wantDecision 是期望的最终建议。
		wantDecision string
		// wantPassed 是期望的最高可出价层是否通过。
		wantPassed bool
		// wantWarning 是期望警示必须包含的片段；空串表示不检查警示。
		wantWarning string
	}{
		{name: "低于最高可出价", askPriceCents: 15599, wantDecision: DecisionBuy, wantPassed: true},
		{name: "等于最高可出价", askPriceCents: 15600, wantDecision: DecisionBuy, wantPassed: true},
		{name: "高于最高可出价一分", askPriceCents: 15601, wantDecision: DecisionWatch, wantPassed: false, wantWarning: "需还价至 156.00 元以内"},
		{name: "远高于最高可出价", askPriceCents: 20000, wantDecision: DecisionWatch, wantPassed: false, wantWarning: "卖家要价高于最高可出价"},
	}
	// testCase 是当前遍历的要价组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// candidate 是本用例使用的候选副本。
			candidate := screeningCandidateSample()
			candidate.AskPriceCents = testCase.askPriceCents
			// result 是本用例的筛选结果。
			result := Screen(candidate, screeningStatsSample(), screeningLiquiditySample(), screeningRulesSample())
			if result.Decision != testCase.wantDecision {
				t.Fatalf("决策=%s want %s", result.Decision, testCase.wantDecision)
			}
			// bidLayer、found 是最高可出价层留痕与是否找到。
			bidLayer, found := findScreeningLayer(result.Layers, layerMaxBid)
			if !found || bidLayer.Passed != testCase.wantPassed || bidLayer.ValueCents != 15600 {
				t.Fatalf("最高可出价层=%+v found=%v", bidLayer, found)
			}
			if testCase.wantWarning != "" && !containsScreeningWarning(result.Warnings, testCase.wantWarning) {
				t.Fatalf("警示=%v 缺少 %q", result.Warnings, testCase.wantWarning)
			}
		})
	}
}

// TestScreenFloorsNegativeProfitPerDay 验证亏损时日均毛利向下取整（-2400 ÷ 7 = -343），而不是向零截断成 -342。
func TestScreenFloorsNegativeProfitPerDay(t *testing.T) {
	// candidate 是要价 20000 分的候选副本，按 20000 分买入时预估毛利为 -2400 分。
	candidate := screeningCandidateSample()
	candidate.AskPriceCents = 20000
	// result 是本用例的筛选结果。
	result := Screen(candidate, screeningStatsSample(), screeningLiquiditySample(), screeningRulesSample())
	if result.EstimatedProfitCents != -2400 {
		t.Fatalf("预估毛利=%d want -2400", result.EstimatedProfitCents)
	}
	if result.ProfitPerDayCents != -343 {
		t.Fatalf("日均毛利=%d want -343（向下取整）", result.ProfitPerDayCents)
	}
}

// TestScreenInvalidCostRates 验证费率之和达到或超过 100%、费率为负时该层不通过并降级为观察。
func TestScreenInvalidCostRates(t *testing.T) {
	// cases 是会使命题无解或输入非法的费率组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// platformFeeBps 是平台服务费率，单位为万分比。
		platformFeeBps int
		// returnLossBps 是退货损耗率，单位为万分比。
		returnLossBps int
	}{
		{name: "费率之和恰好 100%", platformFeeBps: 6000, returnLossBps: 4000},
		{name: "费率之和超过 100%", platformFeeBps: 7000, returnLossBps: 4000},
		{name: "平台费率为负", platformFeeBps: -1, returnLossBps: 300},
		{name: "退货损耗率为负", platformFeeBps: 500, returnLossBps: -1},
	}
	// testCase 是当前遍历的非法费率组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// rules 是本用例使用的规则副本。
			rules := screeningRulesSample()
			rules.CostSettings.PlatformFeeBps = testCase.platformFeeBps
			rules.CostSettings.ReturnLossBps = testCase.returnLossBps
			// result 是本用例的筛选结果。
			result := Screen(screeningCandidateSample(), screeningStatsSample(), screeningLiquiditySample(), rules)
			if result.Decision != DecisionWatch {
				t.Fatalf("决策=%s want %s", result.Decision, DecisionWatch)
			}
			if !containsScreeningWarning(result.Warnings, "成本参数无效") {
				t.Fatalf("警示=%v 缺少「成本参数无效」", result.Warnings)
			}
			// bidLayer、found 是最高可出价层留痕与是否找到。
			bidLayer, found := findScreeningLayer(result.Layers, layerMaxBid)
			if !found || bidLayer.Passed || bidLayer.ValueCents != 0 {
				t.Fatalf("成本参数无效时该层必须不通过且不产出金额，got %+v found=%v", bidLayer, found)
			}
			if result.MaxBidCents != 0 || result.EstimatedProfitCents != 0 {
				t.Fatalf("成本参数无效时不得产出可出价与毛利，got 可出价=%d 毛利=%d", result.MaxBidCents, result.EstimatedProfitCents)
			}
		})
	}
}

// TestScreenLiquidityOutcomes 验证流动性层四种情形：正常、压货超阈值、无历史成交、成交天数未知。
func TestScreenLiquidityOutcomes(t *testing.T) {
	// cases 是「流动性输入、规则改动、期望决策、期望压货天数、期望日均毛利、期望警示片段」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// liquidity 是流动性参照。
		liquidity LiquidityStats
		// maxPressureDays 是压货天数阈值；0 表示不限制。
		maxPressureDays int
		// wantDecision 是期望的最终建议。
		wantDecision string
		// wantPressureDays 是期望的压货天数。
		wantPressureDays int
		// wantProfitPerDayCents 是期望的日均毛利，单位为分。
		wantProfitPerDayCents int64
		// wantWarning 是期望警示必须包含的片段。
		wantWarning string
	}{
		{name: "压货在阈值内", liquidity: LiquidityStats{SoldCount: 10, MedianDaysToSell: 7}, maxPressureDays: 30, wantDecision: DecisionBuy, wantPressureDays: 7, wantProfitPerDayCents: 1800},
		{name: "压货恰好等于阈值", liquidity: LiquidityStats{SoldCount: 10, MedianDaysToSell: 30}, maxPressureDays: 30, wantDecision: DecisionBuy, wantPressureDays: 30, wantProfitPerDayCents: 420},
		{name: "压货超过阈值", liquidity: LiquidityStats{SoldCount: 10, MedianDaysToSell: 31}, maxPressureDays: 30, wantDecision: DecisionWatch, wantPressureDays: 31, wantProfitPerDayCents: 406, wantWarning: "预估压货 31 天，超过阈值 30 天"},
		{name: "不限制压货天数", liquidity: LiquidityStats{SoldCount: 10, MedianDaysToSell: 365}, maxPressureDays: 0, wantDecision: DecisionBuy, wantPressureDays: 365, wantProfitPerDayCents: 34},
		{name: "无历史成交", liquidity: LiquidityStats{}, maxPressureDays: 30, wantDecision: DecisionWatch, wantPressureDays: 0, wantProfitPerDayCents: 0, wantWarning: "本账号无同类历史成交，流动性未知"},
		{name: "成交笔数为负", liquidity: LiquidityStats{SoldCount: -3, MedianDaysToSell: 7}, maxPressureDays: 30, wantDecision: DecisionWatch, wantPressureDays: 0, wantProfitPerDayCents: 0, wantWarning: "本账号无同类历史成交，流动性未知"},
		{name: "成交天数未知", liquidity: LiquidityStats{SoldCount: 10}, maxPressureDays: 30, wantDecision: DecisionWatch, wantPressureDays: 0, wantProfitPerDayCents: 0, wantWarning: "成交天数未知"},
	}
	// testCase 是当前遍历的流动性组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// rules 是本用例使用的规则副本。
			rules := screeningRulesSample()
			rules.MaxPressureDays = testCase.maxPressureDays
			// result 是本用例的筛选结果。
			result := Screen(screeningCandidateSample(), screeningStatsSample(), testCase.liquidity, rules)
			if result.Decision != testCase.wantDecision {
				t.Fatalf("决策=%s want %s", result.Decision, testCase.wantDecision)
			}
			if result.PressureDays != testCase.wantPressureDays || result.ProfitPerDayCents != testCase.wantProfitPerDayCents {
				t.Fatalf("压货天数=%d 日均毛利=%d want %d/%d", result.PressureDays, result.ProfitPerDayCents, testCase.wantPressureDays, testCase.wantProfitPerDayCents)
			}
			if testCase.wantWarning != "" && !containsScreeningWarning(result.Warnings, testCase.wantWarning) {
				t.Fatalf("警示=%v 缺少 %q", result.Warnings, testCase.wantWarning)
			}
		})
	}
}

// TestScreenEstimatedProfitUsesActualAsk 验证预估毛利按实际买入价计算，要价未知时改用最高可出价。
func TestScreenEstimatedProfitUsesActualAsk(t *testing.T) {
	// rules、candidate 是默认规则与默认候选；预期售价 20000 分。
	rules, candidate := screeningRulesSample(), screeningCandidateSample()
	// knownAsk 是要价已知（5000 分）时的筛选结果，毛利 = 20000 − 5800 − 1000 − 600 = 12600。
	knownAsk := Screen(candidate, screeningStatsSample(), screeningLiquiditySample(), rules)
	if knownAsk.EstimatedProfitCents != 12600 {
		t.Fatalf("要价已知时毛利=%d want 12600", knownAsk.EstimatedProfitCents)
	}
	// unknownAskCandidate 是把要价清零的候选副本。
	unknownAskCandidate := candidate
	unknownAskCandidate.AskPriceCents = 0
	// unknownAsk 是要价未知时的筛选结果，毛利按最高可出价 15600 分计算 = 20000 − 16400 − 1000 − 600 = 2000。
	unknownAsk := Screen(unknownAskCandidate, screeningStatsSample(), screeningLiquiditySample(), rules)
	if unknownAsk.EstimatedProfitCents != 2000 {
		t.Fatalf("要价未知时毛利=%d want 2000", unknownAsk.EstimatedProfitCents)
	}
	// conflictCandidate 是同时标注包邮并给出运费的候选副本；运费按更保守的 1200 分计入成本。
	conflictCandidate := candidate
	conflictCandidate.FreeShipping = true
	conflictCandidate.AskShippingCents = 1200
	// conflict 是运费冲突时的筛选结果；固定项多 1200 分，最高可出价降为 14400 分。
	conflict := Screen(conflictCandidate, screeningStatsSample(), screeningLiquiditySample(), rules)
	if conflict.MaxBidCents != 14400 {
		t.Fatalf("运费冲突时最高可出价=%d want 14400", conflict.MaxBidCents)
	}
	if !containsScreeningWarning(conflict.Warnings, "卖家标注包邮但同时给出运费") {
		t.Fatalf("警示=%v 缺少运费冲突提示", conflict.Warnings)
	}
}

// TestScreenInfeasibleWhenFixedCostExceedsExpected 验证按预期售价无法覆盖成本时直接判为不买，且不产出可出价。
func TestScreenInfeasibleWhenFixedCostExceedsExpected(t *testing.T) {
	// stats 是中位数只有 1000 分的行情。
	stats := screeningStatsSample()
	stats.MedianPriceCents = 1000
	// result 是无法覆盖成本的筛选结果。
	result := Screen(screeningCandidateSample(), stats, screeningLiquiditySample(), screeningRulesSample())
	if result.Decision != DecisionPass {
		t.Fatalf("决策=%s want %s", result.Decision, DecisionPass)
	}
	if result.MaxBidCents != 0 {
		t.Fatalf("无法覆盖成本时最高可出价必须按 0 截断，got %d", result.MaxBidCents)
	}
	// bidLayer、found 是最高可出价层留痕与是否找到。
	bidLayer, found := findScreeningLayer(result.Layers, layerMaxBid)
	if !found || bidLayer.Passed {
		t.Fatalf("最高可出价层必须不通过，got %+v found=%v", bidLayer, found)
	}
	if !strings.Contains(bidLayer.Reason, "按预期售价无法覆盖成本") || bidLayer.ValueCents >= 0 {
		t.Fatalf("理由=%q 原始值=%d 不符合无法覆盖成本的语义", bidLayer.Reason, bidLayer.ValueCents)
	}
}

// TestScreenZeroAndMalformedInputsAreSafe 验证零值与畸形输入不 panic，且决策始终落在合法取值内。
func TestScreenZeroAndMalformedInputsAreSafe(t *testing.T) {
	// cases 是「名称、候选、行情、流动性、规则」五元组。
	cases := []struct {
		// name 是子测试名称。
		name string
		// candidate 是候选输入。
		candidate ScreeningCandidate
		// stats 是行情输入。
		stats MarketStats
		// liquidity 是流动性输入。
		liquidity LiquidityStats
		// rules 是规则输入。
		rules ScreeningRules
		// wantDecision 是期望的最终建议。
		wantDecision string
	}{
		{name: "全零值输入", wantDecision: DecisionWatch},
		{
			name: "负数金额与负数行情", candidate: ScreeningCandidate{AskPriceCents: -100, AskShippingCents: -50, Condition: "全新"},
			stats: MarketStats{SampleCount: 5, MedianPriceCents: -1}, liquidity: LiquidityStats{SoldCount: -1, MedianDaysToSell: -7},
			rules: screeningRulesSample(), wantDecision: DecisionWatch,
		},
		{
			name: "空白与空切片规则", candidate: screeningCandidateSample(),
			stats: screeningStatsSample(), liquidity: screeningLiquiditySample(),
			rules: ScreeningRules{
				AllowedCategories:   []string{"", "   "},
				BannedBrandKeywords: []string{"", "  "},
				RequireQualified:    nil,
				VirtualKeywords:     []string{""},
				CostSettings:        CostSettings{PlatformFeeBps: 500, ReturnLossBps: 300, DefaultSellShippingCents: 800, DefaultTargetProfitCents: 2000},
				MaxPressureDays:     30,
			},
			wantDecision: DecisionBuy,
		},
		{
			name: "超大要价不溢出", candidate: ScreeningCandidate{Title: "显卡", Category: "数码", Condition: "全新", AskPriceCents: math.MaxInt64},
			stats: MarketStats{SampleCount: math.MaxInt32, MedianPriceCents: math.MaxInt64}, liquidity: LiquidityStats{SoldCount: 1, MedianDaysToSell: math.MaxInt32},
			rules: screeningRulesSample(), wantDecision: DecisionWatch,
		},
		{
			name: "超大运费导致无法覆盖成本", candidate: ScreeningCandidate{Title: "显卡", Category: "数码", Condition: "全新", AskPriceCents: 100, AskShippingCents: math.MaxInt64},
			stats: MarketStats{SampleCount: math.MaxInt32, MedianPriceCents: math.MaxInt64}, liquidity: LiquidityStats{SoldCount: 1, MedianDaysToSell: 7},
			rules: screeningRulesSample(), wantDecision: DecisionPass,
		},
		{
			name: "空白关键词命中空标题不误判", candidate: ScreeningCandidate{Condition: "全新", AskPriceCents: 100},
			stats: screeningStatsSample(), liquidity: screeningLiquiditySample(),
			rules: func() ScreeningRules {
				// rules 是把品牌黑名单设成空白词的规则副本。
				rules := screeningRulesSample()
				rules.BannedBrandKeywords = []string{" "}
				return rules
			}(),
			wantDecision: DecisionBuy,
		},
	}
	// testCase 是当前遍历的畸形输入组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// result 是本用例的筛选结果；任何畸形输入都必须安全返回而不 panic。
			result := Screen(testCase.candidate, testCase.stats, testCase.liquidity, testCase.rules)
			if result.Decision != testCase.wantDecision {
				t.Fatalf("决策=%s want %s", result.Decision, testCase.wantDecision)
			}
			if len(result.Layers) != 4 {
				t.Fatalf("留痕层数=%d want 4", len(result.Layers))
			}
			if result.Warnings == nil {
				t.Fatal("警示列表必须非 nil，便于传输层直接序列化为数组")
			}
			if result.MaxBidCents < 0 || result.PressureDays < 0 || result.ExpectedPriceCents < 0 {
				t.Fatalf("最高可出价=%d 压货天数=%d 预期售价=%d 出现非法负值", result.MaxBidCents, result.PressureDays, result.ExpectedPriceCents)
			}
		})
	}
}

// TestRankResultsStableOrdering 验证按日均毛利降序排序、相同值保持原顺序、不可比较条目置尾且不改动入参。
func TestRankResultsStableOrdering(t *testing.T) {
	// input 是待排序的筛选结果：前三条可比较（1800、420、420 分/天），后两条不可比较（日均毛利为 0）。
	input := []ScreeningResult{
		{Decision: DecisionBuy, ProfitPerDayCents: 420, ExpectedPriceCents: 100},
		{Decision: DecisionBuy, ProfitPerDayCents: 1800, ExpectedPriceCents: 200},
		{Decision: DecisionBuy, ProfitPerDayCents: 0, ExpectedPriceCents: 300},
		{Decision: DecisionBuy, ProfitPerDayCents: 420, ExpectedPriceCents: 400},
		{Decision: DecisionWatch, ProfitPerDayCents: 0, ExpectedPriceCents: 500},
	}
	// ranked 是排序结果副本。
	ranked := RankResults(input)
	// wantOrder 是期望的预期售价顺序：1800 在前，两个 420 保持原相对顺序，不可比较项按原顺序置尾。
	wantOrder := []int64{200, 100, 400, 300, 500}
	if len(ranked) != len(wantOrder) {
		t.Fatalf("排序结果长度=%d want %d", len(ranked), len(wantOrder))
	}
	// index 是当前下标；wantPrice 是该下标期望的预期售价。
	for index, wantPrice := range wantOrder {
		if ranked[index].ExpectedPriceCents != wantPrice {
			t.Fatalf("第 %d 位预期售价=%d want %d", index, ranked[index].ExpectedPriceCents, wantPrice)
		}
	}
	// inputFirst、inputSecond 是入参前两位，排序不得改写入参。
	if input[0].ExpectedPriceCents != 100 || input[1].ExpectedPriceCents != 200 {
		t.Fatalf("排序改写了入参切片：%+v", input)
	}
	// empty 是 nil 输入的排序结果，必须是空切片而不是 nil。
	empty := RankResults(nil)
	if empty == nil || len(empty) != 0 {
		t.Fatalf("nil 输入应返回空切片，got %v", empty)
	}
}

// TestRankResultsKeepsNegativeProfitComparable 验证亏损条目可比较且按日均毛利降序排在盈利条目之后。
func TestRankResultsKeepsNegativeProfitComparable(t *testing.T) {
	// input 是两条可比较结果：一条盈利 500 分/天，一条亏损 -343 分/天。
	input := []ScreeningResult{
		{Decision: DecisionWatch, ProfitPerDayCents: -343, ExpectedPriceCents: 100},
		{Decision: DecisionBuy, ProfitPerDayCents: 500, ExpectedPriceCents: 200},
		{Decision: DecisionWatch, ProfitPerDayCents: 0, ExpectedPriceCents: 300},
	}
	// ranked 是排序结果副本。
	ranked := RankResults(input)
	// wantOrder 是期望顺序：盈利在前、亏损居中、不可比较置尾。
	wantOrder := []int64{200, 100, 300}
	// index 是当前下标；wantPrice 是该下标期望的预期售价。
	for index, wantPrice := range wantOrder {
		if ranked[index].ExpectedPriceCents != wantPrice {
			t.Fatalf("第 %d 位预期售价=%d want %d", index, ranked[index].ExpectedPriceCents, wantPrice)
		}
	}
}

// TestFormatCents 验证「分」到「元」展示文本的整数换算，含零、个位数分、负数与大额边界。
func TestFormatCents(t *testing.T) {
	// cases 是「金额（分）、期望文本」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// cents 是金额，单位为分。
		cents int64
		// want 是期望的展示文本。
		want string
	}{
		{name: "零", cents: 0, want: "0.00"},
		{name: "个位数分", cents: 5, want: "0.05"},
		{name: "不足一角", cents: 99, want: "0.99"},
		{name: "恰好一元", cents: 100, want: "1.00"},
		{name: "一角", cents: 10, want: "0.10"},
		{name: "分位补零", cents: 101, want: "1.01"},
		{name: "正数大额", cents: 123456789, want: "1234567.89"},
		{name: "负数个位数分", cents: -5, want: "-0.05"},
		{name: "负数大额", cents: -123456789, want: "-1234567.89"},
		{name: "int64 最小值", cents: math.MinInt64, want: "-92233720368547758.08"},
		{name: "int64 最大值", cents: math.MaxInt64, want: "92233720368547758.07"},
	}
	// testCase 是当前遍历的金额组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// got 是本用例金额的实际展示文本。
			got := FormatCents(testCase.cents)
			if got != testCase.want {
				t.Fatalf("FormatCents(%d)=%q want %q", testCase.cents, got, testCase.want)
			}
		})
	}
}

// TestScreenDegenerateTinyMedian 验证中位数极小导致预期售价向下取整为 0 时，筛选仍安全返回不买且不 panic。
func TestScreenDegenerateTinyMedian(t *testing.T) {
	// candidate 是 8 成新的候选副本；预期售价 = 1 × 7500 ÷ 10000 = 0.75 → 0 分。
	candidate := screeningCandidateSample()
	candidate.Condition = "8成新"
	// stats 是中位数只有 1 分的行情。
	stats := screeningStatsSample()
	stats.MedianPriceCents = 1
	// result 是本用例的筛选结果；预期售价为 0 时任何出价都无法覆盖成本。
	result := Screen(candidate, stats, screeningLiquiditySample(), screeningRulesSample())
	if result.ExpectedPriceCents != 0 || !result.Calibrated {
		t.Fatalf("预期售价=%d 校准=%v want 0/true", result.ExpectedPriceCents, result.Calibrated)
	}
	if result.Decision != DecisionPass || result.MaxBidCents != 0 {
		t.Fatalf("决策=%s 最高可出价=%d want %s/0", result.Decision, result.MaxBidCents, DecisionPass)
	}
}

// TestScreenMaxBidRoundsDownNotUp 验证反解结果向下取整：预期售价 19999 分时最高可出价 15599 分，
// 而不是向上取整成 15600 分（后者会让底价超过预期售价 1 分）。
func TestScreenMaxBidRoundsDownNotUp(t *testing.T) {
	// stats 是中位数 19999 分的行情。
	stats := screeningStatsSample()
	stats.MedianPriceCents = 19999
	// result 是本用例的筛选结果。
	result := Screen(screeningCandidateSample(), stats, screeningLiquiditySample(), screeningRulesSample())
	if result.MaxBidCents != 15599 {
		t.Fatalf("最高可出价=%d want 15599（向下取整）", result.MaxBidCents)
	}
	// floorAtMax 是把最高可出价代回正算公式得到的最低售价。
	floorAtMax, errAtMax := FloorPriceCents(screeningCostBreakdown(
		result.MaxBidCents, 0, screeningRulesSample().CostSettings.DefaultSellShippingCents,
		screeningRulesSample().CostSettings.DefaultTargetProfitCents,
		screeningRulesSample().CostSettings.PlatformFeeBps, screeningRulesSample().CostSettings.ReturnLossBps))
	if errAtMax != nil {
		t.Fatalf("正算不应失败: %v", errAtMax)
	}
	if floorAtMax > result.ExpectedPriceCents {
		t.Fatalf("最低售价=%d 超过预期售价=%d", floorAtMax, result.ExpectedPriceCents)
	}
}

// TestScreenHardFilterCategoryIsCaseAndSpaceInsensitive 验证类目白名单比较前去除首尾空白且大小写不敏感。
func TestScreenHardFilterCategoryIsCaseAndSpaceInsensitive(t *testing.T) {
	// rules 是白名单写成大写带空白的规则副本。
	rules := screeningRulesSample()
	rules.AllowedCategories = []string{"  DIGITAL  "}
	// candidate 是类目写成小写带空白的候选副本。
	candidate := screeningCandidateSample()
	candidate.Category = "  digital  "
	// result 是本用例的筛选结果；白名单应命中而不是拒绝。
	result := Screen(candidate, screeningStatsSample(), screeningLiquiditySample(), rules)
	if result.Decision != DecisionBuy {
		t.Fatalf("决策=%s want %s，留痕=%+v", result.Decision, DecisionBuy, result.Layers)
	}
	// emptyCategory 是类目为空串的候选副本；白名单非空时必须拒绝。
	emptyCategory := candidate
	emptyCategory.Category = ""
	// emptyResult 是类目为空的筛选结果。
	emptyResult := Screen(emptyCategory, screeningStatsSample(), screeningLiquiditySample(), rules)
	if emptyResult.Decision != DecisionPass {
		t.Fatalf("空类目在白名单非空时必须不买，got %s", emptyResult.Decision)
	}
}

// TestScreeningNumericHelpers 验证三个数值辅助函数的边界：固定项取较大者、向下取整除法与费率越界保护。
func TestScreeningNumericHelpers(t *testing.T) {
	// cases 是「左侧、右侧、期望」组合，覆盖左侧更大、右侧更大与相等。
	cases := []struct {
		// name 是子测试名称。
		name string
		// left 是左侧金额，单位为分。
		left int64
		// right 是右侧金额，单位为分。
		right int64
		// want 是期望的较大者，单位为分。
		want int64
	}{
		{name: "左侧更大", left: 2000, right: 1500, want: 2000},
		{name: "右侧更大", left: 1500, right: 2000, want: 2000},
		{name: "两者相等", left: 2000, right: 2000, want: 2000},
	}
	// testCase 是当前遍历的金额组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// larger 是本用例两个金额中的较大者，单位为分。
			larger := maxAmountCents(testCase.left, testCase.right)
			if larger != testCase.want {
				t.Fatalf("maxAmountCents(%d,%d)=%d want %d", testCase.left, testCase.right, larger, testCase.want)
			}
		})
	}
	// divideCases 是「被除数、除数、期望商」组合，覆盖正负余数、整除与除数非正。
	divideCases := []struct {
		// name 是子测试名称。
		name string
		// dividend 是被除数。
		dividend int64
		// divisor 是除数。
		divisor int64
		// want 是期望的商。
		want int64
	}{
		{name: "正数整除", dividend: 1800, divisor: 7, want: 257},
		{name: "正数有余数向下取整", dividend: 1801, divisor: 7, want: 257},
		{name: "负数整除", dividend: -1400, divisor: 7, want: -200},
		{name: "负数有余数向下取整", dividend: -2400, divisor: 7, want: -343},
		{name: "除数为零返回零", dividend: 1800, divisor: 0, want: 0},
		{name: "除数为负返回零", dividend: 1800, divisor: -7, want: 0},
	}
	// divideCase 是当前遍历的除法组合。
	for _, divideCase := range divideCases {
		// divideCase 保存当前子测试独占的用例副本。
		divideCase := divideCase
		t.Run(divideCase.name, func(t *testing.T) {
			// quotient 是本用例向下取整后的商。
			quotient := floorDivide(divideCase.dividend, divideCase.divisor)
			if quotient != divideCase.want {
				t.Fatalf("floorDivide(%d,%d)=%d want %d", divideCase.dividend, divideCase.divisor, quotient, divideCase.want)
			}
		})
	}
	// scaleCases 是「金额、费率、期望」组合，覆盖负费率、超过 100% 的费率与费率上限。
	scaleCases := []struct {
		// name 是子测试名称。
		name string
		// amountCents 是金额，单位为分。
		amountCents int64
		// bps 是费率，单位为万分比。
		bps int
		// want 是期望的缩放结果，单位为分。
		want int64
	}{
		{name: "正常费率", amountCents: 20000, bps: 9200, want: 18400},
		{name: "负费率按零处理", amountCents: 20000, bps: -500, want: 0},
		{name: "超过百分之百按上限处理", amountCents: 20000, bps: 20000, want: 20000},
		{name: "负金额按零处理", amountCents: -20000, bps: 9200, want: 0},
	}
	// scaleCase 是当前遍历的缩放组合。
	for _, scaleCase := range scaleCases {
		// scaleCase 保存当前子测试独占的用例副本。
		scaleCase := scaleCase
		t.Run(scaleCase.name, func(t *testing.T) {
			// scaled 是本用例按万分比缩放并向下取整后的金额，单位为分。
			scaled := scaleByBps(scaleCase.amountCents, scaleCase.bps)
			if scaled != scaleCase.want {
				t.Fatalf("scaleByBps(%d,%d)=%d want %d", scaleCase.amountCents, scaleCase.bps, scaled, scaleCase.want)
			}
		})
	}
}
