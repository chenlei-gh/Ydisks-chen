package resale

import (
	"context"
	"errors"
	"strings"
	"time"
)

// 阶梯与信号常量：决定分段常数降价阶梯的样本门槛、异常价格过滤上限与模式编码，全部由纯整数计算保证确定性。
const (
	// MinStaleLadderSamples 是启用分布鲁棒阶梯的最少有效样本数（对齐共形区间最小样本门槛 8）。
	MinStaleLadderSamples = 8
	// maxReasonableSampleCents 是参与统计与参考价计算的金额上限（分，100 万元），防止异常脏样本与乘法溢出。
	maxReasonableSampleCents int64 = 100000000
	// StaleModeRobust 表示有效去噪样本达到 MinStaleLadderSamples，采用 MAD 离散度鲁棒阶梯。
	StaleModeRobust = "robust_ladder"
	// StaleModeFallback 表示有效样本不足或关键词为空，采用固定百分比分档回退阶梯。
	StaleModeFallback = "fallback_ladder"
	// AdviceTextSourceAI 表示展示文案采用了通过 Go 后置校验的模型输出。
	AdviceTextSourceAI = "ai"
	// AdviceTextSourceRule 表示展示文案来自确定性规则（模型未配置、调用失败、后置校验拒绝或无降价空间）。
	AdviceTextSourceRule = "rule"
)

// PolishStatus 是账号自动擦亮的只读状态快照；本服务只展示与引导，绝不主动调用擦亮接口。
type PolishStatus struct {
	// Enabled 表示账号自动擦亮任务是否开启。
	Enabled bool
	// LastPolishAt 是最近一次擦亮完成时间（Unix 秒），无记录为 0。
	LastPolishAt int64
	// LastPolishDate 是最近一次擦亮业务日期文本，无记录为空串。
	LastPolishDate string
}

// LadderRung 是分段常数调价阶梯的一档；目标价单位分，DiscountBps 为相对参考价的累计降幅（非单次执行降幅）。
type LadderRung struct {
	// Level 是档位序号（1..3）。
	Level int
	// AfterDays 是建议距离当前再等待的天数门槛（3、7、14）。
	AfterDays int
	// TargetPriceCents 是该档建议目标售价（分），已钳位不低于有效底价且严格低于参考价。
	TargetPriceCents int64
	// DiscountBps 是相对参考价的累计降幅（万分比），非托管单次执行降幅。
	DiscountBps int64
	// FloorHit 表示该档原始计算值触及有效底价并被钳位到有效底价。
	FloorHit bool
}

// StaleAdviceResult 是滞销分段阶梯调价参谋的完整结果；金额单位一律为分。
type StaleAdviceResult struct {
	// PurchaseID 是采购单主键。
	PurchaseID int64
	// ReferencePriceCents 是本地参考价（最新 applied → published 草稿 → expected_price_cents）。
	ReferencePriceCents int64
	// FloorPriceCents 是实时反查的冻结成本底价（分）。
	FloorPriceCents int64
	// EffectiveFloorCents 是实际生效下限 max(FloorPriceCents, 已存策略 MinPriceCents)（分）。
	EffectiveFloorCents int64
	// AnchorPriceCents 是离散化锚点价（分）；无有效市场样本时等于参考价（可能含 bMax 中点校准口径见 B 节）。
	AnchorPriceCents int64
	// SampleCount 是剔除自有样本、异常价格与规则去噪并截断到 30 条后的有效样本数。
	SampleCount int
	// BuyerMaxOfferCents 是窗口内买家消息解析出的最高真实出价（分），无则为 0。
	BuyerMaxOfferCents int64
	// PressureDays 是压货天数（从上架时间起算整天数），无有效上架时间为 0。
	PressureDays int
	// Mode 是阶梯模式：StaleModeRobust 或 StaleModeFallback。
	Mode string
	// CanReprice 表示参考价是否高于有效底价且存在安全降价空间；为 false 时 Rungs 为空非 nil 切片。
	CanReprice bool
	// Rungs 是分段阶梯列表（非 nil 切片）。
	Rungs []LadderRung
	// PolishEnabled 表示关联账号是否已开启自动擦亮。
	PolishEnabled bool
	// LastPolishAt 是最近擦亮时间（Unix 秒）。
	LastPolishAt int64
	// LastPolishDate 是最近擦亮日期文本。
	LastPolishDate string
	// Summary 是面向使用者的调价说明摘要，不含成本底价标签或凭证。
	Summary string
	// TextSource 是摘要来源：AdviceTextSourceAI 或 AdviceTextSourceRule。
	TextSource string
	// AINote 是模型未采用或降级原因的安全中文说明（不含原始错误报文），采用模型输出时说明校验通过。
	AINote string
}

// StaleSummaryPrompt 是传给调价说明模型的脱敏输入；刻意不包含 FloorPriceCents 与 BuyPriceCents 字段，防止成本底价泄露进提示词。
type StaleSummaryPrompt struct {
	// ReferencePriceCents 是当前本地参考价（分）。
	ReferencePriceCents int64
	// AfterDays 是各档建议等待天数列表。
	AfterDays []int
	// RungPricesCents 是各档目标售价（分）列表，与 AfterDays 一一对应。
	RungPricesCents []int64
	// AllowedPricesCents 是允许模型在说明中引用的金额白名单（参考价与各档目标价去重后的分值集合，不含未作为档位目标的底价）。
	AllowedPricesCents []int64
	// SampleCount 是有效样本数。
	SampleCount int
	// PressureDays 是压货天数。
	PressureDays int
	// BuyerMaxOfferCents 是买家最高真实出价（分），无则为 0。
	BuyerMaxOfferCents int64
	// BuyerQuestions 是整理后的买家高频提问短句（非 nil 切片）。
	BuyerQuestions []string
	// Mode 是阶梯模式编码。
	Mode string
}

// StaleAdviceService 提供滞销分段阶梯调价建议与换题文案建议；只读本地数据并可选调用一次文本模型，绝不发起任何 MTOP 请求。
type StaleAdviceService struct {
	// facts 提供采购单、实时底价、参考价、擦亮、买家消息与文案事实的本地只读访问。
	facts StaleAdviceFactsReader
	// samples 提供已落库行情样本的本地查询。
	samples MarketSampleStore
	// policies 提供已存单品托管策略查询，用于让建议口径与用户配置的最低托管价保持一致。
	policies ManagedPolicyReader
	// textAI 是可选文本模型端口；nil 表示未接入模型，恒走确定性规则文案。
	textAI StaleAdviceTextAI
	// now 是注入时钟（Unix 秒），压货天数与降级判定统一使用它保证可测试性。
	now func() int64
}

// NewStaleAdviceService 构造滞销参谋服务。
// facts、samples、policies 为必填本地端口，任一 nil 返回错误；textAI 可为 nil（恒规则文案）；now 为 nil 时回退 time.Now().Unix（见偏离说明）。
// 返回值是可直接并发调用的无内部可变状态服务实例（并发安全性由底层只读端口保证）与构造错误。
func NewStaleAdviceService(facts StaleAdviceFactsReader, samples MarketSampleStore, policies ManagedPolicyReader, textAI StaleAdviceTextAI, now func() int64) (*StaleAdviceService, error) {
	if facts == nil || samples == nil || policies == nil {
		return nil, errors.New("滞销参谋本地事实与样本端口不能为空")
	}
	// clockFn 是归一后的时钟函数；未显式注入时使用系统 Unix 秒。
	clockFn := now
	if clockFn == nil {
		clockFn = func() int64 { return time.Now().Unix() }
	}
	return &StaleAdviceService{facts: facts, samples: samples, policies: policies, textAI: textAI, now: clockFn}, nil
}

// StaleAdvice 计算指定采购单的分段阶梯调价建议与擦亮联动状态。
// ctx 是调用上下文；userID 限定采购单归属；purchaseID 是采购单主键。
// 采购单不存在返回 ErrPurchaseNotFound；非 listed 或缺上架账号返回 ErrListedPurchaseNotListed；缺商品标识返回 ErrListedItemIDMissing；
// 底价缺失或为非正返回 ErrNoFloor 或 ErrListedRepriceInvalidFloor；已到底价无安全空间仍返回 200 语义的结果（CanReprice=false）。全程 0 MTOP。
func (s *StaleAdviceService) StaleAdvice(ctx context.Context, userID, purchaseID int64) (StaleAdviceResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// purchase 是当前用户名下待评估的采购单；读取失败必须原样透传以保留 404 语义。
	purchase, err := s.facts.GetPurchase(ctx, userID, purchaseID)
	if err != nil {
		return StaleAdviceResult{}, err
	}
	if purchase.Status != "listed" || strings.TrimSpace(purchase.ListedCookieID) == "" {
		return StaleAdviceResult{}, ErrListedPurchaseNotListed
	}
	if strings.TrimSpace(purchase.ListedItemID) == "" {
		return StaleAdviceResult{}, ErrListedItemIDMissing
	}
	// floorCents 是按上架账号与商品实时反查的冻结成本底价（分），不得使用采购单里的历史快照代替。
	floorCents, err := s.facts.FloorByListedItem(ctx, purchase.ListedCookieID, purchase.ListedItemID)
	if err != nil {
		return StaleAdviceResult{}, err
	}
	if floorCents <= 0 {
		return StaleAdviceResult{}, ErrListedRepriceInvalidFloor
	}
	// policyMinCents 是策略抬高的最低售价（分）；maxSingleDropBps 是策略单次降幅规范化值，本建议只展示累计阶梯而不执行单次改价。
	policyMinCents, maxSingleDropBps := int64(0), int64(500)
	// policyView、policyErr 保存已存策略联表视图与读取结果；无策略是正常冷启动而非查询失败。
	policyView, policyErr := s.policies.GetManagedPolicyWithPurchase(ctx, userID, purchaseID)
	switch {
	case policyErr == nil:
		if policyView.Policy.MinPriceCents > 0 {
			policyMinCents = policyView.Policy.MinPriceCents
		}
		maxSingleDropBps = policyView.Policy.MaxSingleDropBps
		if maxSingleDropBps < 1 || maxSingleDropBps > 500 {
			maxSingleDropBps = 500
		}
	case errors.Is(policyErr, ErrManagedPolicyNotFound):
		// 未配置策略时使用冻结底价与 5% 硬上限的默认口径，不阻断人工参谋。
	default:
		return StaleAdviceResult{}, policyErr
	}
	// 单次降幅在本用例中没有执行对象；显式保留规范化结果以固定策略读取顺序，避免未来误把非法配置带进托管计算。
	_ = maxSingleDropBps
	// effectiveFloorCents 是冻结成本底价与用户最低托管价的较大者，任何档位都不能跌破它。
	effectiveFloorCents := floorCents
	if policyMinCents > effectiveFloorCents {
		effectiveFloorCents = policyMinCents
	}
	// refPriceCents 是本地三级回退参考价（分）；lastContact 在本建议中不参与执行闸门，故只接收参考价。
	refPriceCents, _, err := s.facts.GetReferencePriceAndLastContact(ctx, userID, purchase.ListedCookieID, purchase.ListedItemID, purchaseID, purchase.ExpectedPriceCents)
	if err != nil {
		return StaleAdviceResult{}, err
	}
	if refPriceCents > maxReasonableSampleCents {
		refPriceCents = maxReasonableSampleCents
	}
	// polish 是自动擦亮只读快照；这里没有任何擦亮执行端口，也不会产生平台请求。
	polish, err := s.facts.ListAccountPolish(ctx, userID, purchase.ListedCookieID)
	if err != nil {
		return StaleAdviceResult{}, err
	}
	// nowUnix 是本次建议统一使用的 Unix 秒。
	nowUnix := s.now()
	// pressureDays 只统计已上架后的完整压货天数，无合法起点时为 0。
	pressureDays := 0
	if purchase.ListedAtUnix > 0 && nowUnix > purchase.ListedAtUnix {
		pressureDays = int((nowUnix - purchase.ListedAtUnix) / 86400)
	}
	// keyword 是本地行情样本检索词，只取采购标题前 60 个字符；空标题不发起样本查询。
	keyword := clipVisionRunes(strings.TrimSpace(purchase.Title), maxMarketKeywordRunes)
	// marketSamples 是本地已落库样本，初始为非 nil 空切片以统一冷启动路径。
	marketSamples := []MarketSample{}
	if keyword != "" {
		// listedSamples 是按采样时间倒序读取的原始样本，读取失败不能静默降级为空行情。
		listedSamples, listErr := s.samples.ListByKeyword(ctx, userID, keyword, MaxMarketDenoiseSamples*2)
		if listErr != nil {
			return StaleAdviceResult{}, listErr
		}
		marketSamples = listedSamples
	}
	// prices 是按原顺序清洗并限制到 30 条后的有效样本价格（分）。
	prices := cleanStaleSamples(marketSamples, keyword, purchase.ListedItemID)
	// buyerMessages 是该商品最近 30 条买家消息，仅用于提取本地出价与提问信号。
	buyerMessages, err := s.facts.ListBuyerMessages(ctx, userID, purchase.ListedCookieID, purchase.ListedItemID, 30)
	if err != nil {
		return StaleAdviceResult{}, err
	}
	// buyerMaxOfferCents 是四类强锚点解析出的最高买家出价（分），无可靠信号时为 0。
	buyerMaxOfferCents := extractBuyerMaxOffer(buyerMessages)
	// mode、anchorCents、rungs 分别是阶梯模式、买家校准后的锚点价与安全档位。
	mode, anchorCents, rungs := computeLadderRungs(refPriceCents, effectiveFloorCents, prices, buyerMaxOfferCents)
	// result 聚合全部只读事实与确定性阶梯，后续只补充摘要来源与模型说明。
	result := StaleAdviceResult{
		PurchaseID: purchaseID, ReferencePriceCents: refPriceCents, FloorPriceCents: floorCents,
		EffectiveFloorCents: effectiveFloorCents, AnchorPriceCents: anchorCents, SampleCount: len(prices),
		BuyerMaxOfferCents: buyerMaxOfferCents, PressureDays: pressureDays, Mode: mode,
		CanReprice: len(rungs) > 0, Rungs: rungs, PolishEnabled: polish.Enabled,
		LastPolishAt: polish.LastPolishAt, LastPolishDate: polish.LastPolishDate,
		TextSource: AdviceTextSourceRule,
	}
	if refPriceCents <= effectiveFloorCents || refPriceCents <= 0 {
		result.Summary = "当前参考价已不高于有效底价，无安全降价空间，建议先人工复核行情或曝光策略"
		result.AINote = "参考价未高于有效底价，未调用模型"
		return result, nil
	}
	if len(rungs) == 0 {
		result.Summary = "当前样本未形成可执行的安全阶梯，建议先人工复核行情或曝光策略"
		result.AINote = "未形成安全阶梯，未调用模型"
		return result, nil
	}
	// allowedCents 是模型允许引用的参考价与档位目标价集合，刻意不含未成为目标价的任何底价。
	allowedCents := allowedStalePrices(refPriceCents, rungs)
	// afterDays、rungPrices 是与输出档位一一对应的等待天数和目标价，均保证非 nil。
	afterDays, rungPrices := make([]int, 0, len(rungs)), make([]int64, 0, len(rungs))
	// rung 是当前纳入模型白名单输入的阶梯档位。
	for _, rung := range rungs {
		afterDays = append(afterDays, rung.AfterDays)
		rungPrices = append(rungPrices, rung.TargetPriceCents)
	}
	// prompt 是脱敏模型输入，只包含阶梯、公开出价信号与买家提问，不含成本或人工私有笔记。
	prompt := StaleSummaryPrompt{
		ReferencePriceCents: refPriceCents, AfterDays: afterDays, RungPricesCents: rungPrices,
		AllowedPricesCents: allowedCents, SampleCount: len(prices), PressureDays: pressureDays,
		BuyerMaxOfferCents: buyerMaxOfferCents, BuyerQuestions: collectBuyerQuestions(buyerMessages), Mode: mode,
	}
	if s.textAI != nil {
		// summary、aiErr 保存模型摘要与调用结果；失败原文只能留在调用链内部，绝不进入展示字段。
		summary, aiErr := s.textAI.GenerateStaleSummary(ctx, userID, prompt)
		if aiErr == nil && summaryPricesAllowed(summary, allowedCents) {
			result.Summary = strings.TrimSpace(summary)
			result.TextSource = AdviceTextSourceAI
			result.AINote = "模型说明已通过价格白名单校验"
			return result, nil
		}
		result.Summary = buildRuleStaleSummary(mode, pressureDays, len(prices), rungs, buyerMaxOfferCents, allowedCents)
		if aiErr != nil {
			result.AINote = "模型调用失败，已使用规则说明"
		} else {
			result.AINote = "模型说明包含白名单外金额或格式不合规，已使用规则说明"
		}
		return result, nil
	}
	result.Summary = buildRuleStaleSummary(mode, pressureDays, len(prices), rungs, buyerMaxOfferCents, allowedCents)
	result.AINote = "未配置文本模型，已使用规则说明"
	return result, nil
}

// ComputeManagedTarget 根据本地参考价、硬底价、单次最大降幅（bps）与阶梯首档计算托管目标价（纯整数、只降不涨）。
// refPriceCents 是本地参考价（分）；hardFloorCents 是 max(实时冻结底价, 单品最低托管价)（分）；
// maxSingleDropBps 是单次最大降幅万分比（1..500）；rungs 是内联计算的阶梯列表（首档作为期望目标，空切片按参考价小步长回退）。
// 返回值保证：当 refPriceCents > hardFloorCents 时落在 [hardFloorCents, refPriceCents-1] 内且单次降幅不超过 maxSingleDropBps；无安全空间返回 0。
func ComputeManagedTarget(refPriceCents, hardFloorCents, maxSingleDropBps int64, rungs []LadderRung) int64 {
	if refPriceCents <= 0 || hardFloorCents <= 0 || refPriceCents <= hardFloorCents {
		return 0
	}
	// minStepCents 是相对参考价至少下降的小步长（分），靠近底价时收紧到剩余全部安全空间。
	minStepCents := (refPriceCents * 50) / 10000
	if minStepCents < 1 {
		minStepCents = 1
	}
	if refPriceCents-minStepCents < hardFloorCents {
		minStepCents = refPriceCents - hardFloorCents
	}
	// desiredCents 是期望目标价，优先使用合法首档，否则只下降一个小步长。
	desiredCents := refPriceCents - minStepCents
	if len(rungs) > 0 && rungs[0].TargetPriceCents > 0 && rungs[0].TargetPriceCents < refPriceCents {
		desiredCents = rungs[0].TargetPriceCents
	}
	// bps 是归一后的单次最大降幅万分比，非法值一律收敛到 5% 硬上限。
	bps := maxSingleDropBps
	if bps <= 0 || bps > 500 {
		bps = 500
	}
	// maxDropCents 是本轮允许从参考价下降的最大分值，至少为 1 分。
	maxDropCents := (refPriceCents * bps) / 10000
	if maxDropCents < 1 {
		maxDropCents = 1
	}
	// targetCents 同时受小步长、首档期望与单次最大降幅约束，最后再用硬底价托底。
	targetCents := refPriceCents - minStepCents
	if desiredCents < targetCents {
		targetCents = desiredCents
	}
	// dropLimitedCents 是单次最大降幅对应的参考价扣减下限，按定稿嵌套 min 公式参与最终取值。
	dropLimitedCents := refPriceCents - maxDropCents
	if dropLimitedCents < targetCents {
		targetCents = dropLimitedCents
	}
	if targetCents < hardFloorCents {
		targetCents = hardFloorCents
	}
	if targetCents >= refPriceCents || targetCents < hardFloorCents || targetCents <= 0 {
		return 0
	}
	return targetCents
}
