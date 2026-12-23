package resale

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// 四层筛选的层名常量；留痕顺序固定为 hard_filter → expected_price → max_bid → liquidity。
const (
	// layerHardFilter 是第一层硬过滤的层名。
	layerHardFilter = "hard_filter"
	// layerExpectedPrice 是第二层预期售价估算的层名。
	layerExpectedPrice = "expected_price"
	// layerMaxBid 是第三层最高可出价反解的层名。
	layerMaxBid = "max_bid"
	// layerLiquidity 是第四层流动性评估的层名。
	layerLiquidity = "liquidity"
)

// 选品建议取值；前端按这三个字符串展示建议买、观察与不买。
const (
	// DecisionBuy 表示建议买入：四层全部通过。
	DecisionBuy = "buy"
	// DecisionWatch 表示观察：可还价、缺行情、要价未知或压货过久，需要人工判断。
	DecisionWatch = "watch"
	// DecisionPass 表示不买：命中硬过滤，或按预期售价无法覆盖成本。
	DecisionPass = "pass"
)

// defaultConditionFactorBps 是无法识别成色时采用的保守系数（80%），单位为万分比。
const defaultConditionFactorBps = 8000

// centsPerYuan 是一元对应的分数，用于「分」与「元」展示文本之间的整数换算。
const centsPerYuan = 100

// maxScreeningAmountCents 是本文件接受的单笔金额上限，单位为分。
// 取 int64 上限除以万分比基数，保证后续「金额 × 费率」放大不会溢出；
// 超出上限或为负的输入一律截断，避免畸形输入回绕成看似可出价的正数。
const maxScreeningAmountCents = int64(math.MaxInt64) / basisPointsPerUnit

// ScreeningCandidate 是待评估的候选商品；字段来自人工粘贴或 AI 结构化解析，本包只做算术与规则判断。
// 类型名带 Screening 前缀是为了与同包选品池记录模型 Candidate 区分；字段名与 ParsedCandidate 保持一致，
// 调用方可直接把 ParsedCandidate 的同名字段拷入，再补上标题与描述原文。
type ScreeningCandidate struct {
	// Title 是卖家标题原文，参与品牌、资质与虚拟类关键词匹配。
	Title string
	// Description 是卖家描述原文，只有虚拟与服务类关键词会扫描它。
	Description string
	// Category 是类目文本，参与白名单、资质与虚拟类关键词匹配。
	Category string
	// Brand 是品牌文本，参与品牌黑名单匹配。
	Brand string
	// Model 是型号文本；筛选不参与判定，仅作为留痕与后续结构化展示使用。
	Model string
	// Condition 是成色文本，如「全新」「95新」「有划痕」，决定预期售价系数。
	Condition string
	// Accessories 是配件清单；筛选不参与判定，仅作为留痕与后续验货使用。
	Accessories string
	// AskPriceCents 是卖家要价，单位为分；0 或负数表示要价未知。
	AskPriceCents int64
	// AskShippingCents 是卖家收取的运费，单位为分；0 表示包邮或未知。
	AskShippingCents int64
	// FreeShipping 表示卖家是否标注包邮；与运费字段冲突时按更保守的运费计入成本。
	FreeShipping bool
}

// MarketStats 是行情参照；由行情样本统计得出，本包不关心其来源。
type MarketStats struct {
	// SampleCount 是参与统计的样本数；0 表示无行情数据。
	SampleCount int
	// MedianPriceCents 是在售价中位数，单位为分；预期售价以它为基准。
	MedianPriceCents int64
	// P25PriceCents 是 25 分位价，单位为分；本函数不参与判定，仅供展示与后续分布判断。
	P25PriceCents int64
	// P75PriceCents 是 75 分位价，单位为分；本函数不参与判定，仅供展示与后续分布判断。
	P75PriceCents int64
	// MinPriceCents 是最低在售价，单位为分；本函数不参与判定，仅供展示。
	MinPriceCents int64
	// MaxPriceCents 是最高在售价，单位为分；本函数不参与判定，仅供展示。
	MaxPriceCents int64
	// FreeShippingRateBps 是包邮占比，单位为万分比；本函数不参与判定，仅供展示。
	FreeShippingRateBps int
}

// LiquidityStats 是本账号同类历史成交的流动性参照。
type LiquidityStats struct {
	// SoldCount 是同类历史成交笔数；0 表示无历史。
	SoldCount int
	// MedianDaysToSell 是成交天数中位数；0 表示未知。
	MedianDaysToSell int
}

// ScreeningRules 是四层筛选的规则配置；金额单位为分，费率单位为万分比。
type ScreeningRules struct {
	// AllowedCategories 是类目白名单；空表示不限制。
	AllowedCategories []string
	// MaxBuyPriceCents 是单件买入金额上限，单位为分；0 表示不限制。
	MaxBuyPriceCents int64
	// BannedBrandKeywords 是品牌黑名单词，命中即不买。
	BannedBrandKeywords []string
	// RequireQualified 是需资质类目关键词，命中即不买。
	RequireQualified []string
	// VirtualKeywords 是虚拟与服务类关键词，命中即不买。
	VirtualKeywords []string
	// CostSettings 复用第一批的成本参数：平台费率、退货损耗、默认卖出运费与默认目标毛利。
	CostSettings CostSettings
	// MaxPressureDays 是压货天数阈值；超过则降级为观察，0 表示不限制。
	MaxPressureDays int
	// MinProfitCents 是最低可接受毛利，单位为分；0 表示只用默认目标毛利，非 0 时与默认目标毛利取较大者。
	MinProfitCents int64
}

// LayerResult 记录单层筛选的判定与理由，用于计算留痕。
type LayerResult struct {
	// Layer 是层名：hard_filter / expected_price / max_bid / liquidity。
	Layer string
	// Passed 表示该层是否通过。
	Passed bool
	// Reason 是可直接展示的中文判定理由。
	Reason string
	// ValueCents 是该层算出的关键金额（预期售价、最高可出价、日均毛利等），单位为分；0 表示该层未产出，
	// 负值表示按预期售价连零元买入都无法覆盖成本。
	ValueCents int64
}

// ScreeningResult 是四层筛选的完整结论与留痕。
type ScreeningResult struct {
	// Decision 是最终建议，取值为 DecisionBuy / DecisionWatch / DecisionPass。
	Decision string
	// Layers 是四层留痕，顺序固定为硬过滤、预期售价、最高可出价、流动性。
	Layers []LayerResult
	// ExpectedPriceCents 是估出的预期售价，单位为分；未校准时为 0。
	ExpectedPriceCents int64
	// Calibrated 表示预期售价是否有行情校准；false 时前端必须标记未校准。
	Calibrated bool
	// MaxBidCents 是最高可出价，单位为分；结果按 0 截断，无法覆盖成本时为 0，
	// 此时负值原始结果保留在 max_bid 层留痕的 ValueCents 中供排查。
	MaxBidCents int64
	// EstimatedProfitCents 是按最高可出价或卖家要价买入时的预估毛利，单位为分。
	EstimatedProfitCents int64
	// ProfitPerDayCents 是毛利 ÷ 压货天数，单位为分/天；压货天数未知时为 0。
	ProfitPerDayCents int64
	// PressureDays 是预估压货天数；未知时为 0。
	PressureDays int
	// Warnings 是可直接展示的中文警示（未校准、无历史成交、成色存疑等）。
	Warnings []string
}

// hardFilterOutcome 是第一层硬过滤的结论。
type hardFilterOutcome struct {
	// layer 是第一层留痕。
	layer LayerResult
	// rejected 表示命中任一硬性拒绝条件，最终必须判为不买。
	rejected bool
	// askUnknown 表示卖家要价未知，只能降级为观察。
	askUnknown bool
	// warnings 是该层产生的中文警示。
	warnings []string
}

// expectedPriceOutcome 是第二层预期售价估算的结论。
type expectedPriceOutcome struct {
	// layer 是第二层留痕。
	layer LayerResult
	// expectedPriceCents 是估出的预期售价，单位为分；未校准时为 0。
	expectedPriceCents int64
	// calibrated 表示预期售价是否由行情中位数校准。
	calibrated bool
	// warnings 是该层产生的中文警示。
	warnings []string
}

// maxBidOutcome 是第三层最高可出价反解的结论。
type maxBidOutcome struct {
	// layer 是第三层留痕。
	layer LayerResult
	// maxBidCents 是反解出的最高可出价原始值，单位为分；0 或负数表示零元买入也无法覆盖成本。
	maxBidCents int64
	// askAboveMaxBid 表示卖家要价高于最高可出价，应还价而不是直接放弃。
	askAboveMaxBid bool
	// costInvalid 表示成本参数无解（费率为负或费率之和达到 100%）。
	costInvalid bool
	// infeasible 表示按预期售价无法覆盖成本，属于硬性不可行。
	infeasible bool
	// estimatedProfitCents 是按实际买入价估算的净利，单位为分；无法估算时为 0。
	estimatedProfitCents int64
	// warnings 是该层产生的中文警示。
	warnings []string
}

// liquidityOutcome 是第四层流动性评估的结论。
type liquidityOutcome struct {
	// layer 是第四层留痕。
	layer LayerResult
	// pressureDays 是预估压货天数；未知时为 0。
	pressureDays int
	// profitPerDayCents 是毛利 ÷ 压货天数，单位为分/天；不可比较时为 0。
	profitPerDayCents int64
	// warnings 是该层产生的中文警示。
	warnings []string
}

// Screen 按四层顺序评估候选商品并给出建议与留痕。纯函数：不读数据库、不发网络请求、不依赖时钟，
// 不持有任何全局可变状态；任何输入（含零值、空切片与负数金额）都安全返回，不会 panic。
//
// candidate 是待评估的候选商品；stats 是行情统计；liquidity 是本账号同类历史成交；rules 是四层筛选规则。
// 返回值是四层留痕与最终建议：硬过滤命中或按预期售价无法覆盖成本判为不买；
// 缺行情校准、要价未知、要价高于最高可出价、成本参数无效、流动性不过关判为观察；其余判为建议买。
func Screen(candidate ScreeningCandidate, stats MarketStats, liquidity LiquidityStats, rules ScreeningRules) ScreeningResult {
	// hard 是第一层硬过滤结论。
	hard := hardFilter(candidate, rules)
	// price 是第二层预期售价估算结论。
	price := estimateExpectedPrice(candidate, stats)
	// bid 是第三层最高可出价反解结论，依赖第二层是否已校准。
	bid := computeMaxBid(candidate, rules, price)
	// flow 是第四层流动性结论，依赖第三层估出的毛利。
	flow := evaluateLiquidity(liquidity, rules, bid.estimatedProfitCents)
	// layers 是顺序固定的四层留痕。
	layers := []LayerResult{hard.layer, price.layer, bid.layer, flow.layer}
	if hard.rejected {
		// shortCircuitReason 是硬过滤给出的拒绝原因，写进后三层留痕说明它们为何不作为决策依据。
		shortCircuitReason := hard.layer.Reason
		layers[1] = markShortCircuited(layers[1], shortCircuitReason)
		layers[2] = markShortCircuited(layers[2], shortCircuitReason)
		layers[3] = markShortCircuited(layers[3], shortCircuitReason)
	}
	// warnings 汇总四层警示并保持产生顺序；始终非 nil，便于传输层直接序列化为数组。
	warnings := make([]string, 0, len(hard.warnings)+len(price.warnings)+len(bid.warnings)+len(flow.warnings))
	warnings = append(warnings, hard.warnings...)
	warnings = append(warnings, price.warnings...)
	warnings = append(warnings, bid.warnings...)
	warnings = append(warnings, flow.warnings...)
	return ScreeningResult{
		Decision:             decide(hard, price, bid, flow),
		Layers:               layers,
		ExpectedPriceCents:   price.expectedPriceCents,
		Calibrated:           price.calibrated,
		MaxBidCents:          clampAmountCents(bid.maxBidCents),
		EstimatedProfitCents: bid.estimatedProfitCents,
		ProfitPerDayCents:    flow.profitPerDayCents,
		PressureDays:         flow.pressureDays,
		Warnings:             warnings,
	}
}

// decide 汇总四层结论给出最终建议；判定顺序体现「硬性不可行优先于信息不足」：
// 硬过滤命中或按预期售价无法覆盖成本时直接不买（后者即使要价未知也不值得观察，因为任何出价都亏）；
// 成本参数无效、缺行情校准、要价未知、要价高于最高可出价与流动性不过关降级为观察；其余建议买。
func decide(hard hardFilterOutcome, price expectedPriceOutcome, bid maxBidOutcome, flow liquidityOutcome) string {
	switch {
	case hard.rejected:
		return DecisionPass
	case bid.costInvalid:
		return DecisionWatch
	case !price.calibrated:
		return DecisionWatch
	case bid.infeasible:
		return DecisionPass
	case hard.askUnknown:
		return DecisionWatch
	case bid.askAboveMaxBid:
		return DecisionWatch
	case !flow.layer.Passed:
		return DecisionWatch
	default:
		return DecisionBuy
	}
}

// markShortCircuited 把硬过滤之后的层留痕改写为「被硬过滤短路」：Passed 置 false 并在 Reason 写明短路原因，
// 同时保留该层已算出的金额（layer.ValueCents），让用户仍能看到完整计算留痕。
// layer 是待改写的层留痕；hardReason 是硬过滤给出的拒绝原因；返回值是改写后的留痕副本，不修改入参。
func markShortCircuited(layer LayerResult, hardReason string) LayerResult {
	// rewritten 是留痕副本；原留痕保留在调用方切片里不被修改。
	rewritten := layer
	rewritten.Passed = false
	rewritten.Reason = fmt.Sprintf("已被硬过滤短路，本层不作为决策依据（硬过滤：%s）；本层计算：%s", hardReason, layer.Reason)
	return rewritten
}

// hardFilter 执行第一层硬过滤：类目白名单、单件买入金额上限、品牌黑名单、需资质类目与虚拟服务类关键词。
// 任一条件命中即判为不买（rejected=true），并把全部命中原因合并进留痕，便于用户一次看到所有问题；
// 卖家要价未知不是硬性拒绝，只记录 askUnknown 供最终决策降级为观察。
// candidate 是待评估候选商品；rules 是筛选规则；返回值是该层留痕与判定标志。
func hardFilter(candidate ScreeningCandidate, rules ScreeningRules) hardFilterOutcome {
	// title、brand 是归一化后的标题与品牌文本，用于大小写与空白不敏感的比对。
	title, brand := normalizeText(candidate.Title), normalizeText(candidate.Brand)
	// category、description 是归一化后的类目与描述文本。
	category, description := normalizeText(candidate.Category), normalizeText(candidate.Description)
	// reasons 保存命中的全部硬性拒绝原因，按检查顺序排列。
	reasons := make([]string, 0, 5)
	// allowedCategories 是过滤掉空白项后的白名单；为空表示不限制类目。
	allowedCategories := normalizeKeywords(rules.AllowedCategories)
	if len(allowedCategories) > 0 && !containsExactText(allowedCategories, category) {
		reasons = append(reasons, fmt.Sprintf("类目「%s」不在白名单内", strings.TrimSpace(candidate.Category)))
	}
	if rules.MaxBuyPriceCents > 0 && candidate.AskPriceCents > rules.MaxBuyPriceCents {
		reasons = append(reasons, fmt.Sprintf("卖家要价 %s 元超过单件买入上限 %s 元", FormatCents(candidate.AskPriceCents), FormatCents(rules.MaxBuyPriceCents)))
	}
	// brandKeyword、brandHit 分别是命中的品牌黑名单词原文与是否命中。
	if brandKeyword, brandHit := firstMatchedKeyword([]string{title, brand}, rules.BannedBrandKeywords); brandHit {
		reasons = append(reasons, fmt.Sprintf("命中品牌黑名单词「%s」", brandKeyword))
	}
	// qualifiedKeyword、qualifiedHit 分别是命中的需资质类目词原文与是否命中。
	if qualifiedKeyword, qualifiedHit := firstMatchedKeyword([]string{title, category}, rules.RequireQualified); qualifiedHit {
		reasons = append(reasons, fmt.Sprintf("命中需资质类目词「%s」", qualifiedKeyword))
	}
	// virtualKeyword、virtualHit 分别是命中的虚拟或服务类词原文与是否命中。
	if virtualKeyword, virtualHit := firstMatchedKeyword([]string{title, category, description}, rules.VirtualKeywords); virtualHit {
		reasons = append(reasons, fmt.Sprintf("命中虚拟或服务类词「%s」", virtualKeyword))
	}
	// rejected 表示是否命中任一硬性拒绝条件。
	rejected := len(reasons) > 0
	// askUnknown 表示卖家要价未知；畸形负数同样按未知处理，避免被当成 0 元白送。
	askUnknown := candidate.AskPriceCents <= 0
	// warnings 是该层产生的中文警示。
	warnings := make([]string, 0, 1)
	if askUnknown {
		warnings = append(warnings, "要价未知")
	}
	// reason 是该层留痕理由：通过时给出通过说明，拒绝时合并全部命中原因。
	reason := "硬过滤全部通过"
	if rejected {
		reason = strings.Join(reasons, "；")
	}
	return hardFilterOutcome{
		// layer 是第一层留痕；该层不产出金额，ValueCents 固定为 0。
		layer:      LayerResult{Layer: layerHardFilter, Passed: !rejected, Reason: reason, ValueCents: 0},
		rejected:   rejected,
		askUnknown: askUnknown,
		warnings:   warnings,
	}
}

// estimateExpectedPrice 执行第二层预期售价估算：有行情时按「中位数 × 成色系数 ÷ 10000」向下取整估出预期售价，
// 无行情时不产出金额并标记未校准，供前端强制提示。
// candidate 提供成色文本；stats 是行情统计；返回值是该层留痕、预期售价与是否校准。
func estimateExpectedPrice(candidate ScreeningCandidate, stats MarketStats) expectedPriceOutcome {
	// factorBps、recognized 分别是成色系数（万分比）与是否识别出成色档位。
	factorBps, recognized := matchConditionTier(candidate.Condition)
	// warnings 是该层产生的中文警示。
	warnings := make([]string, 0, 2)
	if !recognized {
		warnings = append(warnings, "成色无法识别，按 80% 估算")
	}
	// medianCents 是截断后的行情中位数，单位为分。
	medianCents := clampAmountCents(stats.MedianPriceCents)
	// hasMarket 表示是否有可用行情：样本数为正且中位数为正。
	hasMarket := stats.SampleCount > 0 && medianCents > 0
	if !hasMarket {
		warnings = append(warnings, "无行情数据，预期售价未校准")
		return expectedPriceOutcome{
			// layer 是未校准留痕；该层不产出金额，ValueCents 固定为 0。
			layer:              LayerResult{Layer: layerExpectedPrice, Passed: false, Reason: "无行情数据，预期售价未校准", ValueCents: 0},
			expectedPriceCents: 0,
			calibrated:         false,
			warnings:           warnings,
		}
	}
	// expectedCents 是向下取整后的预期售价；向下取整是保守方向：宁可低估预期售价，也不要高估导致出价偏高。
	expectedCents := scaleByBps(medianCents, factorBps)
	return expectedPriceOutcome{
		// layer 是已校准留痕，ValueCents 记录本层算出的预期售价。
		layer: LayerResult{
			Layer:      layerExpectedPrice,
			Passed:     true,
			Reason:     fmt.Sprintf("按行情中位数 %s 元 × 成色系数 %d%% 估出预期售价 %s 元", FormatCents(medianCents), factorBps/100, FormatCents(expectedCents)),
			ValueCents: expectedCents,
		},
		expectedPriceCents: expectedCents,
		calibrated:         true,
		warnings:           warnings,
	}
}

// computeMaxBid 执行第三层最高可出价反解：由底价公式反解「按底价公式算出的最低售价 ≤ 预期售价」的最大买入价。
//
// 正算（FloorPriceCents）是 ceil((B + 固定项) ÷ (1 − r − l))；反解得到 B ≤ E × (1 − r − l) − 固定项，
// 因此 maxBid = floor(E × (10000 − r − l) ÷ 10000) − 固定项。正算向上取整、反解向下取整，两者互为保守边界：
// maxBid 一定不破底价，maxBid + 1 一定破底价。
//
// candidate 提供卖家要价与买入运费；rules 提供费率、默认卖出运费与目标毛利；price 是第二层结论；
// 返回值是该层留痕、最高可出价原始值、预估毛利与判定标志。
//
// 检查顺序：先校验成本参数（配置错误与行情无关，缺行情时也必须暴露），再判断是否有校准过的预期售价可反解。
func computeMaxBid(candidate ScreeningCandidate, rules ScreeningRules, price expectedPriceOutcome) maxBidOutcome {
	// outcome 是本层结论，字段在下面按检查顺序逐项填充。
	outcome := maxBidOutcome{warnings: make([]string, 0, 3)}
	// platformFeeBps、returnLossBps 分别是平台服务费率与退货损耗率，单位为万分比。
	platformFeeBps, returnLossBps := rules.CostSettings.PlatformFeeBps, rules.CostSettings.ReturnLossBps
	// rateSumBps 是两种费率之和，单位为万分比。
	rateSumBps := platformFeeBps + returnLossBps
	// costInvalid 表示成本参数无解：费率为负或费率之和达到 100%，此时底价方程无解，必须拒绝出价。
	costInvalid := platformFeeBps < 0 || returnLossBps < 0 || rateSumBps >= basisPointsPerUnit
	if costInvalid {
		outcome.costInvalid = true
		outcome.warnings = append(outcome.warnings, "成本参数无效")
		outcome.layer = LayerResult{Layer: layerMaxBid, Passed: false, Reason: "成本参数无效：平台服务费率与退货损耗率之和必须小于 100%", ValueCents: 0}
		return outcome
	}
	if !price.calibrated {
		// layer 是未校准短路留痕；没有预期售价就无法反解，该层不产出金额。
		outcome.layer = LayerResult{Layer: layerMaxBid, Passed: false, Reason: "预期售价未校准，无法反解最高可出价", ValueCents: 0}
		return outcome
	}
	// buyShippingCents、freeShippingConflict 分别是计入成本的买入运费与「包邮标记与运费字段冲突」标记。
	buyShippingCents, freeShippingConflict := resolveBuyShipping(candidate)
	if freeShippingConflict {
		outcome.warnings = append(outcome.warnings, "卖家标注包邮但同时给出运费，按运费计入成本")
	}
	// sellShippingCents 是卖出运费，单位为分。
	sellShippingCents := clampAmountCents(rules.CostSettings.DefaultSellShippingCents)
	// targetProfitCents 是本单目标毛利，取默认目标毛利与最低可接受毛利中较大者，单位为分。
	targetProfitCents := maxAmountCents(clampAmountCents(rules.CostSettings.DefaultTargetProfitCents), clampAmountCents(rules.MinProfitCents))
	// fixedCents 是与售价无关的固定项合计：买入运费 + 卖出运费 + 目标毛利，单位为分。
	fixedCents := buyShippingCents + sellShippingCents + targetProfitCents
	// keepBps 是预期售价中不被费率吃掉的万分比份额。
	keepBps := basisPointsPerUnit - rateSumBps
	// rawMaxBidCents 是反解出的最高可出价原始值，可能为 0 或负数（表示零元买入也无法覆盖成本）。
	rawMaxBidCents := scaleByBps(price.expectedPriceCents, keepBps) - fixedCents
	// askCents 是截断后的卖家要价；非正数表示要价未知。
	askCents := clampAmountCents(candidate.AskPriceCents)
	// profitBuyCents 是估算毛利所用的买入价：要价已知用要价，未知时用最高可出价；两者都不可用时保持 0。
	profitBuyCents := askCents
	if profitBuyCents <= 0 {
		profitBuyCents = rawMaxBidCents
	}
	outcome.maxBidCents = rawMaxBidCents
	if profitBuyCents > 0 {
		outcome.estimatedProfitCents = estimateProfitCents(price.expectedPriceCents, profitBuyCents, buyShippingCents, sellShippingCents, platformFeeBps, returnLossBps)
	}
	if rawMaxBidCents <= 0 {
		outcome.infeasible = true
		outcome.layer = LayerResult{
			Layer:      layerMaxBid,
			Passed:     false,
			Reason:     fmt.Sprintf("按预期售价无法覆盖成本（预期售价 %s 元，固定项 %s 元）", FormatCents(price.expectedPriceCents), FormatCents(fixedCents)),
			ValueCents: rawMaxBidCents,
		}
		return outcome
	}
	if askCents <= 0 {
		outcome.layer = LayerResult{
			Layer:      layerMaxBid,
			Passed:     false,
			Reason:     fmt.Sprintf("最高可出价 %s 元，但卖家要价未知，无法判断是否需要还价", FormatCents(rawMaxBidCents)),
			ValueCents: rawMaxBidCents,
		}
		return outcome
	}
	if askCents > rawMaxBidCents {
		outcome.askAboveMaxBid = true
		outcome.warnings = append(outcome.warnings, fmt.Sprintf("卖家要价高于最高可出价，需还价至 %s 元以内", FormatCents(rawMaxBidCents)))
		outcome.layer = LayerResult{
			Layer:      layerMaxBid,
			Passed:     false,
			Reason:     fmt.Sprintf("卖家要价 %s 元高于最高可出价 %s 元，需还价至 %s 元以内", FormatCents(askCents), FormatCents(rawMaxBidCents), FormatCents(rawMaxBidCents)),
			ValueCents: rawMaxBidCents,
		}
		return outcome
	}
	outcome.layer = LayerResult{
		Layer:      layerMaxBid,
		Passed:     true,
		Reason:     fmt.Sprintf("卖家要价 %s 元不高于最高可出价 %s 元", FormatCents(askCents), FormatCents(rawMaxBidCents)),
		ValueCents: rawMaxBidCents,
	}
	return outcome
}

// evaluateLiquidity 执行第四层流动性评估：无同类历史成交或成交天数未知时无法估算压货与日均毛利，
// 该层不通过并降级为观察；压货天数超过阈值时同样不通过。
// liquidity 是本账号同类历史成交；rules 提供压货天数阈值；estimatedProfitCents 是第三层估出的毛利；
// 返回值是该层留痕、压货天数与日均毛利。
func evaluateLiquidity(liquidity LiquidityStats, rules ScreeningRules, estimatedProfitCents int64) liquidityOutcome {
	// outcome 是本层结论。
	outcome := liquidityOutcome{warnings: make([]string, 0, 1)}
	if liquidity.SoldCount <= 0 {
		outcome.warnings = append(outcome.warnings, "本账号无同类历史成交，流动性未知")
		outcome.layer = LayerResult{Layer: layerLiquidity, Passed: false, Reason: "本账号无同类历史成交，流动性未知", ValueCents: 0}
		return outcome
	}
	// pressureDays 是成交天数中位数；非正数表示未知。
	pressureDays := liquidity.MedianDaysToSell
	if pressureDays <= 0 {
		outcome.warnings = append(outcome.warnings, "成交天数未知，无法估算压货天数")
		outcome.layer = LayerResult{Layer: layerLiquidity, Passed: false, Reason: "成交天数中位数未知，无法估算压货天数与日均毛利", ValueCents: 0}
		return outcome
	}
	outcome.pressureDays = pressureDays
	// profitPerDayCents 是日均毛利，向下取整；向下取整是保守方向：宁可低估资金效率，也不要高估。
	outcome.profitPerDayCents = floorDivide(estimatedProfitCents, int64(pressureDays))
	if rules.MaxPressureDays > 0 && pressureDays > rules.MaxPressureDays {
		outcome.warnings = append(outcome.warnings, fmt.Sprintf("预估压货 %d 天，超过阈值 %d 天", pressureDays, rules.MaxPressureDays))
		outcome.layer = LayerResult{
			Layer:      layerLiquidity,
			Passed:     false,
			Reason:     fmt.Sprintf("预估压货 %d 天，超过阈值 %d 天", pressureDays, rules.MaxPressureDays),
			ValueCents: outcome.profitPerDayCents,
		}
		return outcome
	}
	outcome.layer = LayerResult{
		Layer:      layerLiquidity,
		Passed:     true,
		Reason:     fmt.Sprintf("预估压货 %d 天，日均毛利 %s 元", pressureDays, FormatCents(outcome.profitPerDayCents)),
		ValueCents: outcome.profitPerDayCents,
	}
	return outcome
}

// resolveBuyShipping 返回计入成本的买入运费与「包邮标记与运费字段冲突」标记，单位为分。
// 冲突时按更保守的运费计入：运费抬高固定项会压低最高可出价，宁可少出价，也不要按包邮高估可出价。
// candidate 提供卖家运费与包邮标记；返回值依次是买入运费与是否冲突。
func resolveBuyShipping(candidate ScreeningCandidate) (int64, bool) {
	// shippingCents 是截断后的卖家运费，单位为分。
	shippingCents := clampAmountCents(candidate.AskShippingCents)
	// conflict 表示卖家同时标注包邮并给出正运费。
	conflict := candidate.FreeShipping && shippingCents > 0
	return shippingCents, conflict
}

// estimateProfitCents 按实际买入价估算净利：预期售价 −（买入价 + 买入运费 + 卖出运费）− 平台服务费 − 退货损耗。
// 两个费率项分别向下取整（保守：宁可低估毛利，也不要高估）。
// expectedCents 是预期售价，buyPriceCents、buyShippingCents、sellShippingCents 是三项成本，单位均为分；
// platformFeeBps、returnLossBps 是两种费率，单位为万分比；返回值是净利估算，单位为分。
func estimateProfitCents(expectedCents, buyPriceCents, buyShippingCents, sellShippingCents int64, platformFeeBps, returnLossBps int) int64 {
	// platformFeeCents、returnLossCents 分别是按预期售价折算的平台服务费与退货损耗，单位为分，均已向下取整。
	platformFeeCents, returnLossCents := scaleByBps(expectedCents, platformFeeBps), scaleByBps(expectedCents, returnLossBps)
	// costCents 是与售价无关的三项成本合计，单位为分。
	costCents := buyPriceCents + buyShippingCents + sellShippingCents
	return expectedCents - costCents - platformFeeCents - returnLossCents
}

// matchConditionTier 按成色文本识别系数档位，返回系数（万分比）与是否识别成功。
// 匹配顺序必须从最「新」到最「旧」，且只用完整词匹配：
// 「95新」包含「5新」而「9成新」包含「9成」，按单字匹配会把 95 新误判成 9 成新。
// condition 是成色文本；返回值依次是系数（万分比）与是否识别出档位。
func matchConditionTier(condition string) (int, bool) {
	// normalized 是归一化后的成色文本，只用于比较。
	normalized := normalizeText(condition)
	// tiers 是按从新到旧排列的档位表，靠前的档位优先命中。
	tiers := []struct {
		// factorBps 是该档位的预期售价系数，单位为万分比。
		factorBps int
		// keywords 是该档位的完整词集合，任意一个命中即算该档位。
		keywords []string
	}{
		{factorBps: 10000, keywords: []string{"全新", "未拆封", "99新", "100%"}},
		{factorBps: 9200, keywords: []string{"95新", "九五新"}},
		{factorBps: 8500, keywords: []string{"9成新", "90%"}},
		{factorBps: 7500, keywords: []string{"8成新", "80%", "有划痕", "磨损"}},
	}
	// tier 是当前遍历的档位。
	for _, tier := range tiers {
		// keyword 是当前档位里的一个完整词。
		for _, keyword := range tier.keywords {
			if strings.Contains(normalized, keyword) {
				return tier.factorBps, true
			}
		}
	}
	return defaultConditionFactorBps, false
}

// conditionFactorBps 返回成色对应的预期售价系数，单位为万分比；无法识别时返回默认 8000（80%）。
// condition 是成色文本；返回值是系数，单位为万分比。
func conditionFactorBps(condition string) int {
	// factorBps 是识别出的系数；是否识别成功由调用方按需通过 matchConditionTier 获取。
	factorBps, _ := matchConditionTier(condition)
	return factorBps
}

// normalizeText 去除首尾空白并转小写，供大小写与空白不敏感的关键词、白名单与成色匹配使用。
// text 是原始文本；返回值只用于比较，不用于展示。
func normalizeText(text string) string {
	return strings.ToLower(strings.TrimSpace(text))
}

// normalizeKeywords 过滤空白关键词并归一化为去空白小写形式；空白词不能参与匹配，
// 否则会把空标题或空类目误判为命中黑名单。
// keywords 是原始关键词集合；返回值是有效关键词集合，顺序与输入一致。
func normalizeKeywords(keywords []string) []string {
	// normalized 保存有效关键词，容量按输入长度预留。
	normalized := make([]string, 0, len(keywords))
	// keyword 是当前遍历的原始关键词。
	for _, keyword := range keywords {
		// trimmed 是归一化后的关键词。
		trimmed := normalizeText(keyword)
		if trimmed == "" {
			continue
		}
		normalized = append(normalized, trimmed)
	}
	return normalized
}

// containsExactText 判断归一化文本集合中是否存在与目标完全相等的项，用于类目白名单的精确匹配。
// texts 是已归一化的候选文本；target 是已归一化的目标文本；返回值表示是否命中。
func containsExactText(texts []string, target string) bool {
	// text 是当前遍历的候选文本。
	for _, text := range texts {
		if text == target {
			return true
		}
	}
	return false
}

// firstMatchedKeyword 返回首个命中的关键词原文（仅去除首尾空白）与是否命中；文本与关键词都先归一化再比较，
// 空白关键词被忽略，避免把空标题或空类目误判为命中。
// texts 是已归一化的待比对文本；keywords 是原始关键词集合；返回值依次是命中的关键词原文与是否命中。
func firstMatchedKeyword(texts []string, keywords []string) (string, bool) {
	// keyword 是当前遍历的原始关键词。
	for _, keyword := range keywords {
		// normalized 是归一化后的关键词；display 是用于展示的原文，只去除首尾空白。
		normalized, display := normalizeText(keyword), strings.TrimSpace(keyword)
		if normalized == "" {
			continue
		}
		// text 是当前参与比对的文本。
		for _, text := range texts {
			if strings.Contains(text, normalized) {
				return display, true
			}
		}
	}
	return "", false
}

// clampAmountCents 把金额截断到 [0, maxScreeningAmountCents]，单位为分。
// 负数按 0 处理（畸形输入不能被当成负成本），超大金额按上限处理（避免后续乘以万分比时溢出回绕）。
// amountCents 是原始金额，单位为分；返回值是截断后的金额。
func clampAmountCents(amountCents int64) int64 {
	// clamped 是待截断的金额副本。
	clamped := amountCents
	if clamped < 0 {
		return 0
	}
	if clamped > maxScreeningAmountCents {
		return maxScreeningAmountCents
	}
	return clamped
}

// maxAmountCents 返回两个金额中的较大者，用于在默认目标毛利与最低可接受毛利之间取更严格的要求。
// left、right 是待比较的两个金额，单位均为分；返回值是较大者。
func maxAmountCents(left, right int64) int64 {
	if left >= right {
		return left
	}
	return right
}

// floorDivide 做向下取整除法；除数非正时返回 0，避免除零 panic（本文件所有除法都经过它）。
// Go 的整数除法向零截断，负毛利（亏损）时向零截断会高估日均毛利，因此显式向下取整保持保守。
// dividend 是被除数；divisor 是除数，必须为正才有意义；返回值是向下取整后的商。
func floorDivide(dividend, divisor int64) int64 {
	if divisor <= 0 {
		return 0
	}
	// quotient、remainder 分别是向零截断的商与余数。
	quotient, remainder := dividend/divisor, dividend%divisor
	if remainder != 0 && dividend < 0 {
		quotient--
	}
	return quotient
}

// scaleByBps 按万分比缩放金额并向下取整；金额与费率都先截断到安全范围，
// 因此任何输入都不会溢出，也不会回绕成方向相反的结果。
// amountCents 是金额，单位为分；bps 是费率，单位为万分比；返回值是缩放后的金额，单位为分。
func scaleByBps(amountCents int64, bps int) int64 {
	// safeBps 把费率限制在 [0, 10000]：负费率或超过 100% 的输入没有业务含义。
	safeBps := bps
	if safeBps < 0 {
		safeBps = 0
	}
	if safeBps > basisPointsPerUnit {
		safeBps = basisPointsPerUnit
	}
	return floorDivide(clampAmountCents(amountCents)*int64(safeBps), basisPointsPerUnit)
}

// RankResults 按「毛利 ÷ 压货天数」降序排列筛选结果；不可比较的条目（ProfitPerDayCents 为 0）排在末尾并保持原顺序。
// results 是待排序的结果切片；返回值是新切片，排序只作用于副本，不修改调用方传入的切片，nil 输入返回空切片。
func RankResults(results []ScreeningResult) []ScreeningResult {
	// ranked 是输入的浅拷贝，避免纯函数改写调用方数据。
	ranked := make([]ScreeningResult, len(results))
	copy(ranked, results)
	// less 是稳定排序比较器：可比较条目按日均毛利降序，不可比较条目一律排在其后并保持原相对顺序。
	sort.SliceStable(ranked, func(left, right int) bool {
		// leftValue、rightValue 分别是左右条目的日均毛利；0 表示不可比较（无历史成交或压货天数未知）。
		leftValue, rightValue := ranked[left].ProfitPerDayCents, ranked[right].ProfitPerDayCents
		// leftComparable、rightComparable 分别表示左右条目是否可比较。
		leftComparable, rightComparable := leftValue != 0, rightValue != 0
		if leftComparable != rightComparable {
			return leftComparable
		}
		if !leftComparable {
			return false
		}
		return leftValue > rightValue
	})
	return ranked
}

// FormatCents 把分转换为「元」的展示文本，保留两位小数，全程整数算术，负数带负号。
// cents 是金额，单位为分；返回值是不带「元」后缀的数字文本（如 5 分返回 "0.05"），由调用方自行拼接单位。
func FormatCents(cents int64) string {
	// magnitude 是金额绝对值，用无符号保存以便正确处理 math.MinInt64（其绝对值超出 int64 正数范围）。
	magnitude := uint64(cents)
	// negative 表示金额是否为负数。
	negative := cents < 0
	if negative {
		magnitude = -magnitude
	}
	// yuan 是整数元部分；fen 是不足一元的分部分，展示时固定补足两位。
	yuan, fen := magnitude/centsPerYuan, magnitude%centsPerYuan
	// sign 是负号文本；正数与零不带符号。
	sign := ""
	if negative {
		sign = "-"
	}
	return fmt.Sprintf("%s%d.%02d", sign, yuan, fen)
}
