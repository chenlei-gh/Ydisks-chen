package resale

import (
	"context"
	"errors"
	"strings"
)

// 三档定价建议的固定取值。
// 挂牌价在心理成交价之上预留砍价缓冲；缓冲比例写死，改动必须同时改测试。
const (
	// pricingBargainBufferBps 是挂牌价相对心理成交价的砍价缓冲比例，单位为万分比。
	// 取 10%：二手交易常见议价幅度，挂牌价高于心理价才能在砍价后仍达到目标。
	pricingBargainBufferBps = 1000
	// pricingNotesCapacity 是定价建议说明的预留条数，避免追加说明时反复扩容。
	pricingNotesCapacity = 4
)

// PricingAdvice 是单张采购单的三档定价建议；金额单位一律为分。
//
// 边界说明：
//  1. 本建议只读采购单与成本参数，不改价、不落库、不发起任何平台请求。
//  2. 底价是冻结成本底线，任何一档建议都不得低于它；底价绝不进入任何 AI 提示词。
//  3. 使用者采纳与否由人工决定，本包没有任何自动改价能力。
type PricingAdvice struct {
	// PurchaseID 是建议对应的采购单主键。
	PurchaseID int64
	// FloorCents 是冻结成本底价，单位为分；三档建议的绝对下界。
	FloorCents int64
	// ListPriceCents 是挂牌价建议，单位为分：心理成交价加上砍价缓冲，且不低于底价。
	ListPriceCents int64
	// TargetPriceCents 是心理成交价建议，单位为分：预期售价与保守下界中较高者，且不低于底价。
	TargetPriceCents int64
	// MarketLowerCents 是行情保守下界，单位为分；没有可用行情或区间被拒答时为 0。
	MarketLowerCents int64
	// MarketUpperCents 是行情上界，单位为分；没有可用行情或区间被拒答时为 0。仅供展示，不参与保底。
	MarketUpperCents int64
	// BandStatus 是行情区间的确定性结论取值；非 ok 时 MarketLowerCents/MarketUpperCents 必为 0。
	BandStatus string
	// Notes 是需要展示给使用者的中文说明，包含行情不可用等降级提示。
	Notes []string
}

// PricingAdviceService 计算单张采购单的三档定价建议。
//
// 边界说明：
//  1. 零平台请求：只读采购单、成本参数与已落库行情样本，不调用任何搜索或平台写接口。
//  2. 不改价、不落库、不自动提交：返回值只是建议。
//  3. 底价取自采购单冻结值，缺失时按当前成本参数重算；两者都取不到时明确拒绝而不是给无底价建议。
type PricingAdviceService struct {
	// ledger 读取采购单与成本参数。
	ledger *Service
	// samples 读取已落库行情样本用于计算保守区间；nil 表示不参考行情。
	samples MarketSampleStore
}

// NewPricingAdviceService 构造三档定价建议服务。
// ledger 为 nil 时返回错误；samples 允许为 nil（表示不参考行情，只按成本给出建议）。
func NewPricingAdviceService(ledger *Service, samples MarketSampleStore) (*PricingAdviceService, error) {
	if ledger == nil {
		return nil, errors.New("定价建议依赖采购台账服务不能为空")
	}
	return &PricingAdviceService{ledger: ledger, samples: samples}, nil
}

// AdviceForPurchase 返回指定采购单的三档定价建议。
//
// 校验顺序固定：先校验采购单归属（不存在或不属于该用户返回 ErrPurchaseNotFound），
// 再读取成本参数并确定底价，最后可选地读取已落库行情样本计算保守区间。
//
// 采购单不存在时不读取任何行情样本，也不发起任何请求。
// 成本参数无效（费率之和达到或超过 100%）时返回 ValidationError，绝不给出无底价约束的建议。
func (s *PricingAdviceService) AdviceForPurchase(ctx context.Context, userID, purchaseID int64) (PricingAdvice, error) {
	if s == nil || s.ledger == nil {
		return PricingAdvice{}, errors.New("定价建议服务未初始化")
	}
	// purchase、purchaseErr 保存采购单与读取失败原因；读不到就不能给建议。
	purchase, purchaseErr := s.ledger.GetPurchase(ctx, userID, purchaseID)
	if purchaseErr != nil {
		return PricingAdvice{}, purchaseErr
	}
	// settings、settingsErr 保存成本参数与读取失败原因；读取失败必须报错而不是按零费率放行。
	settings, settingsErr := s.ledger.GetCostSettings(ctx, userID)
	if settingsErr != nil {
		return PricingAdvice{}, settingsErr
	}

	// floorCents、floorErr 保存生效底价与计算失败原因。
	floorCents, floorErr := resolveAdviceFloorCents(purchase, settings)
	if floorErr != nil {
		return PricingAdvice{}, floorErr
	}

	// advice 是待填充的建议；说明列表初始化为空切片，让「没有说明」序列化为空数组而不是 null。
	advice := PricingAdvice{
		PurchaseID: purchaseID,
		FloorCents: floorCents,
		BandStatus: ConformalStatusInsufficient,
		Notes:      make([]string, 0, pricingNotesCapacity),
	}

	// band 是可选的行情保守区间；没有行情仓储或关键词不可用时保持拒答状态。
	band := s.resolveMarketBand(ctx, userID, purchase)
	advice.BandStatus = band.Status
	if band.Status == ConformalStatusOK {
		advice.MarketLowerCents = band.LowerCents
		advice.MarketUpperCents = band.UpperCents
	} else {
		advice.Notes = append(advice.Notes, band.Reason)
	}

	// targetCents 是心理成交价：预期售价与保守下界中较高者，且绝不低于底价。
	targetCents := maxAmountCents(clampAmountCents(purchase.ExpectedPriceCents), advice.MarketLowerCents)
	targetCents = maxAmountCents(targetCents, floorCents)
	advice.TargetPriceCents = targetCents

	// listCents 是挂牌价：心理成交价加上砍价缓冲，且绝不低于底价。
	listCents := targetCents + scaleByBps(targetCents, pricingBargainBufferBps)
	advice.ListPriceCents = maxAmountCents(listCents, floorCents)
	return advice, nil
}

// resolveAdviceFloorCents 返回该采购单生效的冻结成本底价，单位为分。
// purchase 是已确认归属的采购单；settings 是当前成本参数。
//
// 采购单已冻结底价（FloorPriceCents 为正）时直接采信，不再按当前参数重算：
// 底价一旦冻结就不能被后续改成本参数静默改写，否则历史采购单的保本线会漂移。
// 未冻结时按当前成本参数重算；费率无效时返回 ValidationError。
func resolveAdviceFloorCents(purchase Purchase, settings CostSettings) (int64, error) {
	if purchase.FloorPriceCents > 0 {
		return purchase.FloorPriceCents, nil
	}
	// sellShippingCents 是本单生效的卖出运费；单条为 0 时沿用默认值，与采购单写入时口径一致。
	sellShippingCents := purchase.SellShippingCents
	if sellShippingCents == 0 {
		sellShippingCents = settings.DefaultSellShippingCents
	}
	// targetProfitCents 是本单生效的目标毛利；单条为 0 时沿用默认值。
	targetProfitCents := purchase.TargetProfitCents
	if targetProfitCents == 0 {
		targetProfitCents = settings.DefaultTargetProfitCents
	}
	// floorCents、floorErr 保存重算出的底价与失败原因。
	floorCents, floorErr := FloorPriceCents(CostBreakdown{
		BuyPriceCents:     purchase.BuyPriceCents,
		BuyShippingCents:  purchase.BuyShippingCents,
		SellShippingCents: sellShippingCents,
		TargetProfitCents: targetProfitCents,
		PlatformFeeBps:    settings.PlatformFeeBps,
		ReturnLossBps:     settings.ReturnLossBps,
	})
	if floorErr != nil {
		return 0, invalid("成本参数无效：平台服务费率与退货损耗率之和必须小于 100%")
	}
	return floorCents, nil
}

// resolveMarketBand 读取该采购单标题对应的已落库行情样本并计算保守区间。
// userID 是采购单所属用户；purchase 是已确认归属的采购单。
//
// 零平台请求：只读已落库样本，绝不触发搜索。关键词取采购单标题的前段——
// 标题过长时截断能避免用整段标题去匹配一个从未搜索过的关键词。
// 没有行情仓储、标题为空或读取失败时返回拒答区间，调用方据此展示「无可用行情」而不是报错。
func (s *PricingAdviceService) resolveMarketBand(ctx context.Context, userID int64, purchase Purchase) ConformalPriceBand {
	if s.samples == nil {
		return ConformalPriceBand{Status: ConformalStatusInsufficient, Reason: "未接入行情样本，无法给出保守区间"}
	}
	// keyword 是用于读取已落库样本的关键词：采购单标题去空白后截断到行情关键词上限。
	keyword := clipVisionRunes(strings.TrimSpace(purchase.Title), maxMarketKeywordRunes)
	if keyword == "" {
		return ConformalPriceBand{Status: ConformalStatusInsufficient, Reason: "采购单标题为空，无法定位行情样本"}
	}
	// samples、listErr 保存已落库样本与读取失败原因；读取失败按无可用行情处理并说明原因。
	samples, listErr := s.samples.ListByKeyword(ctx, userID, keyword, MaxMarketDenoiseSamples)
	if listErr != nil {
		return ConformalPriceBand{Status: ConformalStatusInsufficient, Reason: "行情样本读取失败，无法给出保守区间"}
	}
	// prices 保存参与区间计算的在售价；只取价格为正的样本。
	prices := make([]int64, 0, len(samples))
	// sample 是当前遍历的已落库样本。
	for _, sample := range samples {
		prices = append(prices, sample.PriceCents)
	}
	return ComputeConformalPriceBand(prices)
}
