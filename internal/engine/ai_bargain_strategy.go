// ai_bargain_strategy.go 是 FishBargain 三段式议价的第二段：确定性策略规划器。
//
// 它是纯 Go 整数分运算的纯函数，不调用模型、不访问网络、不读写数据库，因此第 1 单即生效，
// 且任何模型输出都不能绕过成本底价或授权超额折扣：模型只负责「想报多少」，
// 是否授权、授权到多少分，一律由本文件裁决。
//
// 底价数值只经 bargainPlanInput.FloorCents 进入本文件参与下界计算，
// 永远不写入任何提示词区域，也不写入 plan.Reason 等会被日志输出的诊断文本。
package engine

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"xianyu-go/internal/db"
)

// bargainCommitment 表示买家承诺强度，决定本轮允许触及的让价深度。
type bargainCommitment string

const (
	// commitmentNone 表示普通询价或口嗨砍价，买家没有给出任何成交承诺，保留最大缓冲。
	commitmentNone bargainCommitment = "none"
	// commitmentPromised 表示买家明确承诺即刻拍付，可解锁到接近底价的让幅。
	commitmentPromised bargainCommitment = "promised"
	// commitmentOrderedUnpaid 表示买家已拍下但未付款，允许触及成本底价。
	commitmentOrderedUnpaid bargainCommitment = "ordered_unpaid"
)

// bargainAction 表示规划器产出的议价动作。
type bargainAction string

const (
	// bargainActionAccept 表示接受买家出价并授权按该价格改价。
	bargainActionAccept bargainAction = "accept"
	// bargainActionCounter 表示反报价到 plan.TargetCents。
	bargainActionCounter bargainAction = "counter"
	// bargainActionDecline 表示礼貌拒绝对方的低价，本轮不授权任何价格。
	bargainActionDecline bargainAction = "decline"
	// bargainActionHold 表示维持底价不让价（无让价空间或已超过砍价轮次）。
	bargainActionHold bargainAction = "hold"
	// bargainActionEscalate 表示事实缺失或无授权能力，必须转人工处理。
	bargainActionEscalate bargainAction = "escalate"
)

// bargainConcessionCurve 是递减让步曲线的累积释放比例（百分比）。
// 索引 k 对应第 k+1 轮：几何衰减使边际让步逐轮收窄，避免第一轮就把全部让价空间打光。
// 释放比例作用于「承诺加权后的可谈区间」而不是全部让价空间：
// 若直接作用于全部让价空间，第 2 轮起本轮报价会跌破可接受下限，使可接受区间宽度归零，
// 无承诺买家从第 2 轮起只能被拒绝且看不到任何价格，让价曲线后半段永远不可达。
var bargainConcessionCurve = []int64{50, 75, 90, 100}

// bargainCommitmentReserve 是各承诺强度要求保留的让价空间比例（百分比）。
// 取值越大表示保留缓冲越多、本轮可接受下限越高；ordered_unpaid 允许触及成本底价。
var bargainCommitmentReserve = map[bargainCommitment]int64{
	commitmentNone:          30,
	commitmentPromised:      10,
	commitmentOrderedUnpaid: 0,
}

// bargainPlanInput 是规划器的全部输入，金额一律为整数分，调用方负责换算与事实校验。
type bargainPlanInput struct {
	// ListPriceCents 是商品当前标价（分）；非正数表示标价事实缺失。
	ListPriceCents int64
	// DiscountMinimumCents 是仅按账号折扣上限算出的最低价（分）；非正数表示折扣边界不可用。
	DiscountMinimumCents int64
	// FloorCents 是该上架商品关联采购单冻结的成本底价（分）；0 表示底价不生效。
	FloorCents int64
	// Round 是本轮议价轮次，从 1 开始计数。
	Round int
	// MaxRounds 是账号允许的最大砍价轮次；非正数表示不限制轮次。
	MaxRounds int
	// BuyerOfferCents 是买家本轮明确给出的最低成交价（分）；0 表示买家没有明确出价。
	BuyerOfferCents int64
	// Commitment 是买家承诺强度。
	Commitment bargainCommitment
	// AutoAdjustEnabled 表示账号是否开启自动改价；关闭时规划器无法授权任何价格。
	AutoAdjustEnabled bool
}

// bargainPlan 是规划器的裁决结果。
type bargainPlan struct {
	// Action 是本轮议价动作。
	Action bargainAction
	// HardFloorCents 是本轮绝对不可跌破的下界（分），取折扣最低价与成本底价中较大者。
	HardFloorCents int64
	// TargetCents 是本轮授权执行的价格（分）；仅 accept 与 counter 非零，其余动作必须为 0。
	TargetCents int64
	// Reason 是不含任何金额的诊断原因，供日志与测试断言使用。
	Reason string
}

// concessionCents 按累积释放比例计算本轮应从标价向下让出的金额（分），向上取整保证不低估让幅。
// 向上取整保证结果永不超过 totalRoom：totalRoom 非正、比例非正或分母非正时返回 0。
// totalRoom 是标价到下界之间的可让价空间（分）；numerator 是累积释放比例分子；denominator 是比例分母且必须为正。
func concessionCents(totalRoom, numerator, denominator int64) int64 {
	if totalRoom <= 0 || numerator <= 0 || denominator <= 0 {
		return 0
	}
	// released 是按比例向上取整算出的让出金额（分）。
	released := (totalRoom*numerator + denominator - 1) / denominator
	if released > totalRoom {
		return totalRoom
	}
	return released
}

// scaleUpCents 按百分比向上取整计算 hardFloor + totalRoom × numerator / denominator。
// 向上取整保证结果永不跌破 hardFloor；totalRoom 非正时直接返回 hardFloor。
// hardFloor、totalRoom 是整数分基数；numerator、denominator 是比例分子与分母，denominator 必须为正。
func scaleUpCents(hardFloor, totalRoom, numerator, denominator int64) int64 {
	if totalRoom <= 0 || numerator <= 0 || denominator <= 0 {
		return hardFloor
	}
	return hardFloor + (totalRoom*numerator+denominator-1)/denominator
}

// planBargain 是确定性策略规划器：输入整数分事实，输出本轮动作与唯一授权价格。
// 不变量（由 TestPlanBargainNeverBreachesFloor 等守护）：
//  1. 任何非零 TargetCents 都满足 HardFloorCents <= TargetCents <= ListPriceCents；
//  2. decline、hold、escalate 三种动作的 TargetCents 恒为 0；
//  3. 标价或折扣边界事实缺失时只会产出 escalate，绝不猜测价格。
//
// 本轮报价在本轮承诺强度对应的可谈区间内按累积释放比例从标价向下让价，
// 可接受下限是该区间下端；因此只要还有轮次与可谈空间，本轮报价恒高于可接受下限，
// 买家总能看到一个具体价格，不会出现「被拒绝却不知道什么价格能成交」。
//
// in 是本轮议价的全部整数分事实；返回值是本轮裁决结果。
func planBargain(in bargainPlanInput) bargainPlan {
	// 事实缺失：标价或折扣边界不可用时不得猜测价格，一律转人工。
	if in.ListPriceCents <= 0 || in.DiscountMinimumCents <= 0 {
		return bargainPlan{Action: bargainActionEscalate, Reason: "价格事实缺失"}
	}
	// hardFloor 是本轮绝对不可跌破的下界，取折扣最低价与成本底价中较大者。
	hardFloor := in.DiscountMinimumCents
	if in.FloorCents > hardFloor {
		hardFloor = in.FloorCents
	}
	// listPrice 是把授权价格上界收敛到标价的结果，防止买家出价高于标价时被原样授权。
	listPrice := in.ListPriceCents
	// 无让价空间：底价已到或超过标价，任何让价都会亏损，只能维持底价。
	totalRoom := listPrice - hardFloor
	if totalRoom <= 0 {
		return bargainPlan{Action: bargainActionHold, HardFloorCents: hardFloor, Reason: "无让价空间"}
	}
	// 超过账号允许的砍价轮次：不再释放新的让幅。
	if in.MaxRounds > 0 && in.Round > in.MaxRounds {
		return bargainPlan{Action: bargainActionHold, HardFloorCents: hardFloor, Reason: "超过砍价轮次"}
	}
	// 未开启自动改价：规划器没有授权任何价格的能力，议价必须转人工，避免模型在无授权下口头报价。
	if !in.AutoAdjustEnabled {
		return bargainPlan{Action: bargainActionEscalate, HardFloorCents: hardFloor, Reason: "未开启自动改价"}
	}
	// curveIndex 是本轮在递减让步曲线上的索引；超过曲线长度时停在最后一档。
	curveIndex := in.Round - 1
	if curveIndex < 0 {
		curveIndex = 0
	}
	if curveIndex >= len(bargainConcessionCurve) {
		curveIndex = len(bargainConcessionCurve) - 1
	}
	// reservePercent 是当前承诺强度要求保留的让价空间比例；未登记的承诺一律按最保守档处理。
	reservePercent, known := bargainCommitmentReserve[in.Commitment]
	if !known {
		reservePercent = bargainCommitmentReserve[commitmentNone]
	}
	// acceptFloorCents 是本轮可接受下限（分）：承诺越强越接近成本底价；必须收敛到标价之内。
	acceptFloorCents := scaleUpCents(hardFloor, totalRoom, reservePercent, 100)
	if acceptFloorCents > listPrice {
		acceptFloorCents = listPrice
	}
	// zoneRoom 是本轮承诺强度下真正可谈的空间（分）：标价到可接受下限之间的距离。
	zoneRoom := listPrice - acceptFloorCents
	// askCents 是本轮我方报价（分）：在可谈区间内从标价向下释放累积让幅，随轮次递增而逼近可接受下限。
	askCents := listPrice - concessionCents(zoneRoom, bargainConcessionCurve[curveIndex], 100)
	if askCents > listPrice {
		askCents = listPrice
	}
	if askCents < acceptFloorCents {
		askCents = acceptFloorCents
	}
	// curveExhausted 表示本轮报价已降到可接受下限，让价曲线在本轮承诺强度下已无进一步让幅。
	curveExhausted := askCents <= acceptFloorCents
	// 买家没有明确出价：主动释放本轮让幅引导成交。
	if in.BuyerOfferCents <= 0 {
		return bargainPlan{Action: bargainActionCounter, HardFloorCents: hardFloor, TargetCents: askCents, Reason: "买家未出价"}
	}
	// offer 是把买家出价收敛到标价之内的结果；高于标价的出价按标价处理。
	offer := in.BuyerOfferCents
	if offer > listPrice {
		offer = listPrice
	}
	// 买家出价不低于本轮报价：直接接受买家出价，对卖家更有利。
	if offer >= askCents {
		return bargainPlan{Action: bargainActionAccept, HardFloorCents: hardFloor, TargetCents: offer, Reason: "买家出价达到本轮报价"}
	}
	// 买家出价落在可接受区但低于本轮报价：还价到本轮报价，不接受对方低价。
	if offer >= acceptFloorCents {
		return bargainPlan{Action: bargainActionCounter, HardFloorCents: hardFloor, TargetCents: askCents, Reason: "买家出价在可接受区"}
	}
	// 只要本轮仍有可让价空间就继续还价：拒绝且不给价格会让买家无从判断什么价格能成交，
	// 体验最差且反而促使流失；与承诺安全阀「改写而不放弃发送」是同一条原则。
	if !curveExhausted {
		return bargainPlan{Action: bargainActionCounter, HardFloorCents: hardFloor, TargetCents: askCents, Reason: "买家出价低于可接受下限但仍有让价空间"}
	}
	// 本轮报价已降到可接受下限且买家仍压在下方：礼貌拒绝，本轮不授权任何价格。
	return bargainPlan{Action: bargainActionDecline, HardFloorCents: hardFloor, Reason: "买家出价低于可接受下限"}
}

// buyerOfferSentenceRe 匹配买家明确给出成交价的句式：金额紧跟元或块。
var buyerOfferSentenceRe = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*(?:元|块)`)

// lowestBuyerOfferCents 从买家消息文本中提取本轮最低明确成交出价（整数分）。
// 含运费、邮费等服务金额上下文的句子不参与出价提取，避免把运费报价误当成商品成交价；
// 没有任何明确出价时返回 0，调用方据此按「买家未出价」处理。
// text 是聚合后的买家消息文本。
func lowestBuyerOfferCents(text string) int64 {
	// lowest 是已提取到的最低出价（分）；0 表示尚未提取到任何有效出价。
	lowest := int64(0)
	// sentence 是按句末标点切分出的一个待扫描句子；服务金额上下文按句判定。
	for _, sentence := range strings.FieldsFunc(text, func(r rune) bool {
		return strings.ContainsRune("。！？；\n", r)
	}) {
		if serviceAmountMessageRe.MatchString(sentence) {
			continue
		}
		// match 是当前句子中的一个金额匹配结果。
		for _, match := range buyerOfferSentenceRe.FindAllStringSubmatch(sentence, -1) {
			// yuan、err 是解析出的元金额与解析失败原因。
			yuan, err := strconv.ParseFloat(match[1], 64)
			if err != nil || yuan <= 0 {
				continue
			}
			// cents 是把元金额四舍五入为整数分后的出价。
			cents := int64(yuan*100 + 0.5)
			if cents <= 0 {
				continue
			}
			if lowest == 0 || cents < lowest {
				lowest = cents
			}
		}
	}
	return lowest
}

// bargainHoldReply、bargainDeclineReply、bargainEscalateReply 是规划器确定性动作的可见话术。
// 三者都不含任何承诺词、金额或凭证，必须通过 applyPromiseGuard 的全规则扫描；
// 该不变量由 TestBargainActionRepliesArePromiseSafe 守护。
const (
	// bargainHoldReply 用于无让价空间或超过轮次：维持底价，不承诺任何优惠。
	bargainHoldReply = "当前价格已经到底了，暂时无法再调整。"
	// bargainDeclineReply 用于买家出价低于可接受下限：拒绝对方低价，不承诺任何优惠。
	bargainDeclineReply = "这个价格我无法接受，抱歉。"
	// bargainEscalateReply 用于事实缺失或无授权能力：转人工确认，不承诺任何结果。
	bargainEscalateReply = "这个情况我需要确认后回复您。"
)

// bargainTargetReply 生成携带授权价格的安全话术。
// 该话术含价格类承诺词，只能与已授权的可执行报价同时使用（Promise Guard 的价格类规则在有报价时豁免）；
// 未授权任何价格时调用方必须改用无承诺词的确定性话术。
// targetCents 是规划器授权的价格（分）。
func bargainTargetReply(targetCents int64) string {
	return "可以优惠的最低价格是 " + formatCentsYuan(targetCents) + " 元，低于这个价格暂时无法成交。"
}

// formatCentsYuan 把整数分格式化为两位小数的元金额文本，不做任何四舍五入以外的算术。
// cents 是整数分金额。
func formatCentsYuan(cents int64) string {
	// yuan、fraction 分别是整元部分与不足一元的分部分。
	yuan, fraction := cents/100, cents%100
	if fraction < 0 {
		fraction = -fraction
	}
	// fractionText 是补齐两位小数的分部分文本。
	fractionText := strconv.FormatInt(fraction, 10)
	if len(fractionText) == 1 {
		fractionText = "0" + fractionText
	}
	return strconv.FormatInt(yuan, 10) + "." + fractionText
}

// bargainStrategySettingKey 是三段式议价全局开关的系统设置键。
// 开关存于系统设置而非账号配置，使本批无需新增迁移与接口契约；
// 取值严格为 "1" 时才视为开启，其余取值（含缺失）一律按关闭处理。
const bargainStrategySettingKey = "ai_bargain_strategy_enabled"

// bargainStrategyEnabled 读取三段式议价全局开关。
// 开关默认关闭：设置缺失、读取失败或取值不是 "1" 时一律按关闭处理，
// 使回复路径与接入三段式议价之前逐字节一致，不新增任何模型调用。
// ctx 是本次回复的取消边界；返回值表示本轮是否走「意图提取 → 规划器 → 话术」。
func (a *AIReplierImpl) bargainStrategyEnabled(ctx context.Context) bool {
	// raw 是开关的原始文本值；设置缺失时 SystemSettings.Get 返回空串与 nil 错误。
	raw, err := a.store.Settings.Get(ctx, bargainStrategySettingKey)
	if err != nil {
		a.logger.Warn("读取三段式议价开关失败，按关闭处理", "reason", err)
		return false
	}
	return strings.TrimSpace(raw) == "1"
}

// bargainOutcome 是规划器裁决后本轮实际对外的可见文字与可执行报价。
type bargainOutcome struct {
	// Text 是本轮发给买家的可见文字；已由规划器确定性产出，无需再做价格安全扫描。
	Text string
	// Quote 是本轮唯一授权执行的可执行报价；仅 accept 与 counter 非 nil，
	// 其余动作恒为 nil，保证未授权价格时绝不出现可执行报价。
	Quote *AIPriceQuoteProposal
}

// planBargainReply 用确定性规划器裁决本轮议价，产出可见文字与唯一授权价格。
//
// 它是后置硬校验：模型已按现有价格安全规则自由生成话术，本函数在生成之后裁决动作与可见价格，
// 目标价与底价都不写入任何提示词区域。规划器保证任何非零授权价格都落在「下界到标价」区间内，
// 因此调用方无需再叠加价格安全扫描。
//
// intent 是意图提取结果（出价与承诺强度）；itemPrice、discountMinimum 是元金额的标价与折扣最低价；
// floorCents 是整数分的成本底价，0 表示底价不生效；round 是本轮议价轮次；
// cfg 提供砍价轮次上限与自动改价开关。
func planBargainReply(intent buyerIntentResult, itemPrice, discountMinimum float64, floorCents int64, round int, cfg *db.AIReplySettings) bargainOutcome {
	// plan 是规划器基于整数分事实产出的本轮裁决。
	plan := planBargain(bargainPlanInput{
		ListPriceCents:       priceToCents(itemPrice),
		DiscountMinimumCents: priceToCents(discountMinimum),
		FloorCents:           floorCents,
		Round:                round,
		MaxRounds:            cfg.MaxBargainRounds,
		BuyerOfferCents:      intent.OfferCents,
		Commitment:           intent.Commitment,
		AutoAdjustEnabled:    cfg.AutoAdjustPriceEnabled,
	})
	// 默认分支覆盖 escalate 与任何未来新增的未登记动作，一律按转人工处理而不猜测价格。
	switch plan.Action {
	case bargainActionAccept, bargainActionCounter:
		return bargainOutcome{Text: bargainTargetReply(plan.TargetCents), Quote: &AIPriceQuoteProposal{PriceCents: plan.TargetCents}}
	case bargainActionDecline:
		return bargainOutcome{Text: bargainDeclineReply}
	case bargainActionHold:
		return bargainOutcome{Text: bargainHoldReply}
	default:
		return bargainOutcome{Text: bargainEscalateReply}
	}
}
