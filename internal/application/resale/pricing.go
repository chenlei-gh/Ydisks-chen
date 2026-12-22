package resale

import "errors"

// basisPointsPerUnit 是万分比换算基数：10000 个万分点等于 100%。
const basisPointsPerUnit = 10000

// ErrInvalidRates 表示平台服务费率与退货损耗率之和达到或超过 100%，底价方程无解。
var ErrInvalidRates = errors.New("平台服务费率与退货损耗率之和必须小于 100%")

// CostBreakdown 是一次底价计算用到的全部成本输入，单位一律为分；费率单位为万分比。
// 该结构只用于计算留痕，不直接持久化。
type CostBreakdown struct {
	// BuyPriceCents 是买入价，不含运费。
	BuyPriceCents int64
	// BuyShippingCents 是买入运费。
	BuyShippingCents int64
	// SellShippingCents 是卖出运费。
	SellShippingCents int64
	// TargetProfitCents 是目标毛利。
	TargetProfitCents int64
	// PlatformFeeBps 是平台服务费率，单位为万分比。
	PlatformFeeBps int
	// ReturnLossBps 是退货损耗率，单位为万分比。
	ReturnLossBps int
}

// fixedCostCents 返回与售价无关的固定成本合计，单位为分。
func (c CostBreakdown) fixedCostCents() int64 {
	return c.BuyPriceCents + c.BuyShippingCents + c.SellShippingCents + c.TargetProfitCents
}

// FloorPriceCents 按「固定成本 ÷ (1 − 平台费率 − 退货损耗率)」解出最低售价，单位为分，向上取整。
//
// 平台服务费与退货损耗都按售价比例收取，售价本身是未知数，因此底价必须解方程而不是把费率直接加到成本上：
//
//	售价 − 售价×平台费率 − 售价×退货损耗率 ≥ 固定成本
//	⟹ 售价 ≥ 固定成本 ÷ (1 − 平台费率 − 退货损耗率)
//
// 全程使用整数算术，向上取整保证实际成交价永远不会低于成本线。
// 费率之和达到或超过 100% 时方程无解，返回 ErrInvalidRates。
func FloorPriceCents(cost CostBreakdown) (int64, error) {
	// rateSumBps 是两种费率之和，单位为万分比。
	rateSumBps := cost.PlatformFeeBps + cost.ReturnLossBps
	if cost.PlatformFeeBps < 0 || cost.ReturnLossBps < 0 || rateSumBps >= basisPointsPerUnit {
		return 0, ErrInvalidRates
	}
	// fixed 是与售价无关的固定成本合计，单位为分。
	fixed := cost.fixedCostCents()
	if fixed <= 0 {
		return 0, nil
	}
	// denominatorBps 是售价中不被费率吃掉的万分比份额。
	denominatorBps := int64(basisPointsPerUnit - rateSumBps)
	// numerator 是把固定成本放大到万分比刻度后的被除数。
	numerator := fixed * basisPointsPerUnit
	// floor 是向上取整后的最低售价；加 denominator-1 是整数除法的上取整技巧。
	return (numerator + denominatorBps - 1) / denominatorBps, nil
}

// EffectiveFloorCents 在折扣最低价与成本底价之间取较大者，单位为分。
//
// discountFloorCents 是既有折扣规则（按比例与按金额两个上限中更严格者）算出的最低价；
// costFloorCents 是本包算出的成本底价，0 表示该商品没有关联采购单，此时只按折扣规则执行。
// 返回值是议价允许的最终下界。
func EffectiveFloorCents(discountFloorCents, costFloorCents int64) int64 {
	if costFloorCents > discountFloorCents {
		return costFloorCents
	}
	return discountFloorCents
}
