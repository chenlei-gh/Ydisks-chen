package resale

import "fmt"

// secondsPerDay 是一天的秒数，用于把 Unix 秒差换算成压货天数与成交天数。
const secondsPerDay = int64(86400)

// pressureDropBpsPerDay 是压货每超出阈值一天的建议下探比例，单位为万分比（100 表示 1%）。
// 该比例只用于生成提示文案与建议价，系统不调用任何改价接口。
const pressureDropBpsPerDay = 100

// maxPressureOverDays 是计算下探幅度时参与相乘的超出天数上限。
// 封顶只用于防止 perDayCents × 超出天数 在极端时间戳（例如上架时间极早）下整数溢出回绕：
// 回绕会让建议价变成方向相反的天文数字，比直接给底价更危险。
// 建议价不低于冻结底价由底价约束保证（底价非负），不靠这个上限。
const maxPressureOverDays = 365

// ProfitInput 是一次毛利核算的全部输入；金额单位一律为分，费率单位为万分比。
// 本结构只承载事实，不做校验：金额是否可解析、订单是否已付款都由调用方在更外层判定。
type ProfitInput struct {
	// SaleAmountCents 是整单成交金额，单位为分；不按订单数量拆分。
	SaleAmountCents int64
	// BuyPriceCents 是买入价，不含运费。
	BuyPriceCents int64
	// BuyShippingCents 是买入运费。
	BuyShippingCents int64
	// SellShippingCents 是卖出运费。
	SellShippingCents int64
	// PlatformFeeBps 是平台服务费率，单位为万分比。
	PlatformFeeBps int
	// ReturnLossBps 是退货损耗率，单位为万分比；它是按售价比例的预期值，不是已发生损失。
	ReturnLossBps int
	// ActualLossCents 是该采购单全部退货记录的实际损失合计，单位为分；没有退货时为 0。
	ActualLossCents int64
}

// ProfitResult 是一次毛利核算的结果；金额单位一律为分，允许为负（亏损必须如实呈现）。
type ProfitResult struct {
	// GrossCents 是毛利：售价 − 买入价 − 买入运费 − 卖出运费。
	GrossCents int64
	// PlatformFeeCents 是按售价折算的平台服务费，已向下取整。
	PlatformFeeCents int64
	// ReturnLossCents 是按售价折算的退货损耗预期值，已向下取整。
	ReturnLossCents int64
	// EstimatedNetCents 是预估净利：毛利 − 平台服务费 − 退货损耗。
	EstimatedNetCents int64
	// ActualLossCents 是实际损失合计，与 ReturnLossCents 并列呈现，不得叠加。
	ActualLossCents int64
	// ActualNetCents 是实际净利：毛利 − 平台服务费 − 实际损失合计。
	ActualNetCents int64
}

// CalculateProfit 按本包唯一的毛利口径算出毛利、预估净利与实际净利。
//
// 费率项一律向下取整（保守：宁可低估毛利），与四层筛选的 estimateProfitCents 完全同口径——
// 预估净利直接复用 estimateProfitCents，避免出现第二套算术。
// 毛利与净利允许为负：亏损必须如实呈现，不得用只接受非负的截断处理结果值。
// 费率项只对售价计算，售价非负，截断安全。
func CalculateProfit(input ProfitInput) ProfitResult {
	// grossCents 是与费率无关的毛利，单位为分。
	grossCents := input.SaleAmountCents - input.BuyPriceCents - input.BuyShippingCents - input.SellShippingCents
	// platformFeeCents 是按售价折算的平台服务费，单位为分，已向下取整。
	platformFeeCents := scaleByBps(input.SaleAmountCents, input.PlatformFeeBps)
	// returnLossCents 是按售价折算的退货损耗预期值，单位为分，已向下取整；它是预期值而非已发生损失。
	returnLossCents := scaleByBps(input.SaleAmountCents, input.ReturnLossBps)
	// estimatedNetCents 复用四层筛选的净利口径，保证预估净利只有一处实现。
	estimatedNetCents := estimateProfitCents(input.SaleAmountCents, input.BuyPriceCents, input.BuyShippingCents,
		input.SellShippingCents, input.PlatformFeeBps, input.ReturnLossBps)
	return ProfitResult{
		GrossCents:        grossCents,
		PlatformFeeCents:  platformFeeCents,
		ReturnLossCents:   returnLossCents,
		EstimatedNetCents: estimatedNetCents,
		ActualLossCents:   input.ActualLossCents,
		ActualNetCents:    grossCents - platformFeeCents - input.ActualLossCents,
	}
}

// PressureAdvice 是单条采购单的压货提醒与降价建议。
// 系统只提示：不调用任何改价接口，也不代替使用者决定是否下架。
type PressureAdvice struct {
	// PressureDays 是已压货天数，从上架时间算起。
	PressureDays int
	// ThresholdDays 是使用者设定的压货天数阈值。
	ThresholdDays int
	// OverDays 是超出阈值的天数，恒为正。
	OverDays int
	// ExpectedPriceCents 是预期售价，单位为分；0 表示尚未校准。
	ExpectedPriceCents int64
	// FloorPriceCents 是冻结底价，单位为分；建议价不得跌破它。
	FloorPriceCents int64
	// SuggestedPriceCents 是建议售价，单位为分；预期售价未校准时为 0。
	SuggestedPriceCents int64
	// ActualDropCents 是实际建议下探幅度，单位为分，不小于 0；预期售价未校准时为 0。
	ActualDropCents int64
	// Reason 是可直接展示的中文说明。
	Reason string
}

// BuildPressureAdvice 按上架时间、当前时间与阈值算出压货提醒；不需要提醒时第二个返回值是 false。
//
// 压货天数从上架时间算起：listedAtUnix 为 0 表示未上架或迁移前上架的历史行，
// 这类行一律不计入压货，绝不按创建时间顶替（创建时间会把「买入后压了很久才上架」误报成压货）。
// 阈值为 0 表示使用者关闭提醒，同样不产出建议。
// 建议价先扣下探幅度再受冻结底价约束，且永远不超过预期售价：冻结底价高于预期售价时无法下探，
// 此时建议价保持预期售价、下探幅度为 0，而不是把建议变成涨价。
func BuildPressureAdvice(nowUnix, listedAtUnix, expectedPriceCents, floorPriceCents int64, thresholdDays int) (PressureAdvice, bool) {
	if thresholdDays <= 0 || listedAtUnix <= 0 {
		return PressureAdvice{}, false
	}
	// base 是提醒的固定部分：天数与两个价格事实。
	base := PressureAdvice{
		ThresholdDays:      thresholdDays,
		ExpectedPriceCents: expectedPriceCents,
		FloorPriceCents:    floorPriceCents,
	}
	// pressureDays 是已压货天数，向下取整；当前时间早于上架时间时为负数，不会触发提醒。
	pressureDays := floorDivide(nowUnix-listedAtUnix, secondsPerDay)
	base.PressureDays = int(pressureDays)
	// overDays 是超出阈值的天数；未超出时不需要提醒。
	overDays := pressureDays - int64(thresholdDays)
	if overDays <= 0 {
		return PressureAdvice{}, false
	}
	base.OverDays = int(overDays)
	if expectedPriceCents <= 0 {
		base.Reason = fmt.Sprintf("已压货 %d 天，超过阈值 %d 天；预期售价未校准，无法给出下探建议，冻结底价 %s 元",
			base.PressureDays, thresholdDays, FormatCents(floorPriceCents))
		return base, true
	}
	// cappedOverDays 是参与相乘的超出天数；封顶只防溢出回绕，不改变「超过 100 天即触底」的结论。
	cappedOverDays := overDays
	if cappedOverDays > maxPressureOverDays {
		cappedOverDays = maxPressureOverDays
	}
	// perDayCents 是每天的建议下探金额，单位为分，已向下取整。
	perDayCents := scaleByBps(expectedPriceCents, pressureDropBpsPerDay)
	// dropCents 是按超出天数累计的建议下探金额，单位为分；先缩放再乘天数可避免中间值溢出。
	dropCents := perDayCents * cappedOverDays
	// suggestedCents 是建议售价，先扣下探幅度，再受冻结底价约束。
	suggestedCents := expectedPriceCents - dropCents
	if suggestedCents < floorPriceCents {
		suggestedCents = floorPriceCents
	}
	// 冻结底价高于预期售价时无法下探：建议价不得超过预期售价，否则建议会变成涨价。
	if suggestedCents > expectedPriceCents {
		suggestedCents = expectedPriceCents
	}
	base.SuggestedPriceCents = suggestedCents
	base.ActualDropCents = expectedPriceCents - suggestedCents
	base.Reason = fmt.Sprintf("已压货 %d 天，超过阈值 %d 天；建议从 %s 元下探 %s 元至 %s 元，不低于冻结底价 %s 元",
		base.PressureDays, thresholdDays, FormatCents(expectedPriceCents),
		FormatCents(base.ActualDropCents), FormatCents(suggestedCents), FormatCents(floorPriceCents))
	return base, true
}
