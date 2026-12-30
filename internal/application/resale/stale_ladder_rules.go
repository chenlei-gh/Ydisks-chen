package resale

import "fmt"

// allowedStalePrices 汇总摘要可引用的金额白名单。
// refPriceCents 是本地参考价（分）；rungs 是已输出阶梯；返回值按参考价在前、档位依次排列并去重，始终非 nil。
func allowedStalePrices(refPriceCents int64, rungs []LadderRung) []int64 {
	// allowed 是有序非 nil 白名单，容量为参考价加全部档位。
	allowed := make([]int64, 0, len(rungs)+1)
	// seen 记录已纳入的分值，避免连续触底档产生重复金额。
	seen := make(map[int64]struct{}, len(rungs)+1)
	allowed = append(allowed, refPriceCents)
	seen[refPriceCents] = struct{}{}
	// rung 是当前待纳入白名单的输出档位。
	for _, rung := range rungs {
		// duplicated 表示该目标价已由参考价或前序档位纳入。
		_, duplicated := seen[rung.TargetPriceCents]
		if duplicated {
			continue
		}
		allowed = append(allowed, rung.TargetPriceCents)
		seen[rung.TargetPriceCents] = struct{}{}
	}
	return allowed
}

// staleModeLabel 返回阶梯模式的安全中文名称。
// mode 是内部模式编码；返回值只用于确定性说明，未知值按回退模式处理。
func staleModeLabel(mode string) string {
	if mode == StaleModeRobust {
		return "鲁棒阶梯"
	}
	return "回退阶梯"
}

// buildRuleStaleSummary 生成不含白名单外金额的确定性摘要。
// mode 是阶梯模式；pressureDays 是压货整天数；sampleCount 是有效样本数；rungs 是已输出安全阶梯；
// buyerMaxOfferCents 是买家最高出价（分）；allowedCents 是该摘要允许写出的全部金额（分）。
// 返回值包含模式、压货与样本事实、首档目标价及合规的买家信号说明。
func buildRuleStaleSummary(mode string, pressureDays, sampleCount int, rungs []LadderRung, buyerMaxOfferCents int64, allowedCents []int64) string {
	// first 是首档建议，只有调用方确认阶梯非空后才进入本函数。
	first := rungs[0]
	// summary 是固定结构摘要，首档 FormatCents 金额必定来自白名单。
	summary := fmt.Sprintf("采用%s，已压货 %d 天，有效样本 %d 条；建议第 %d 天以 %s 元作为首档目标价。",
		staleModeLabel(mode), pressureDays, sampleCount, first.AfterDays, FormatCents(first.TargetPriceCents))
	if buyerMaxOfferCents <= 0 {
		return summary
	}
	// allowedBuyerOffer 表示买家最高价本身是否恰为参考价或输出目标价，只有此时才可写出具体金额。
	allowedBuyerOffer := false
	// cents 是当前比对的允许金额（分）。
	for _, cents := range allowedCents {
		if cents == buyerMaxOfferCents {
			allowedBuyerOffer = true
			break
		}
	}
	if allowedBuyerOffer {
		return summary + fmt.Sprintf("买家最高出价 %s 元已纳入锚点校准。", FormatCents(buyerMaxOfferCents))
	}
	return summary + "已参考近期买家出价信号校准，但具体出价不属于建议售价集合，故不展示该金额。"
}
