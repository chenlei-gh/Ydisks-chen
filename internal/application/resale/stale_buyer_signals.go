package resale

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// 买家强锚点出价正则：只接受明确货币符号、出价动作或预算语境，避免把年份、使用年限与砍价差额误当作出价。
var (
	// buyerCurrencyOfferPattern 提取「¥180」或「￥180.50」这类带货币符号的金额。
	buyerCurrencyOfferPattern = regexp.MustCompile(`[¥￥]\s*(\d+(?:\.\d{1,2})?)`)
	// buyerActionOfferPattern 提取「180元出」「180.5块带走」等带明确交易动作的金额。
	buyerActionOfferPattern = regexp.MustCompile(`(\d+(?:\.\d{1,2})?)\s*(?:元|块)\s*(?:出|收|带走|成交|自提|可以|行|能要|要不)`)
	// buyerBudgetOfferPattern 提取「出价180」「预算大概180元」等带预算或心理价语境的金额。
	buyerBudgetOfferPattern = regexp.MustCompile(`(?:出价|预算|心理价|最多|最高|给到|出到|收价)\s*(?:是|大概|在)?\s*[¥￥]?\s*(\d+(?:\.\d{1,2})?)`)
	// buyerRangeOfferPattern 提取「180元左右」「180块以内」等带明确价格边界语境的金额。
	buyerRangeOfferPattern = regexp.MustCompile(`(\d+(?:\.\d{1,2})?)\s*(?:元|块)\s*(?:左右|以内|以下)`)
	// buyerOfferPatterns 按固定顺序保存四类强锚点；同一消息命中多个候选时只取最大值。
	buyerOfferPatterns = []*regexp.Regexp{buyerCurrencyOfferPattern, buyerActionOfferPattern, buyerBudgetOfferPattern, buyerRangeOfferPattern}
	// summaryCurrencyPattern 提取模型摘要里带货币符号的金额，供价格白名单逐笔复核。
	summaryCurrencyPattern = regexp.MustCompile(`[¥￥]\s*(\d+(?:\.\d{1,2})?)`)
	// summaryYuanPattern 提取模型摘要里带「元」后缀的金额，供价格白名单逐笔复核。
	summaryYuanPattern = regexp.MustCompile(`(\d+(?:\.\d{1,2})?)\s*元`)
	// summaryMoneyPatterns 是摘要金额提取正则闭集，两种写法可重复命中同一金额但不影响集合判定。
	summaryMoneyPatterns = []*regexp.Regexp{summaryCurrencyPattern, summaryYuanPattern}
)

// cleanStaleSamples 清洗本地行情样本并返回有序价格切片。
// samples 是按存储顺序返回的原始样本；keyword 用于补全空关键词后的规则去噪；selfItemID 是必须剔除的自有商品标识。
// 返回值仅含前 30 条有效样本价格（分），保持原顺序且始终非 nil；排序由阶梯计算在内部副本上完成。
func cleanStaleSamples(samples []MarketSample, keyword, selfItemID string) []int64 {
	// prices 保存清洗后的有效样本价格，容量按业务上限预留。
	prices := make([]int64, 0, MaxMarketDenoiseSamples)
	// sample 是当前样本的值副本，补全关键词不会改写入参切片中的原始元素。
	for _, sample := range samples {
		if selfItemID != "" && sample.ItemID == selfItemID {
			continue
		}
		if sample.PriceCents <= 0 || sample.PriceCents > maxReasonableSampleCents {
			continue
		}
		if sample.Keyword == "" {
			sample.Keyword = keyword
		}
		// verdict 是确定性规则去噪结果，仅保留 Keep 为 true 的样本。
		verdict := ruleDenoiseSample(sample)
		if !verdict.Keep {
			continue
		}
		prices = append(prices, sample.PriceCents)
		if len(prices) == MaxMarketDenoiseSamples {
			break
		}
	}
	return prices
}

// sortedStalePrices 拷贝并升序排序样本价格。
// prices 是清洗后的原始价格顺序；返回值是独立排序副本，避免改变调用方切片语义。
func sortedStalePrices(prices []int64) []int64 {
	// ordered 是独立的排序副本，长度与有效样本数一致。
	ordered := append([]int64(nil), prices...)
	sort.Slice(ordered, func(left, right int) bool { return ordered[left] < ordered[right] })
	return ordered
}

// staleMedian 计算已排序整数序列的中位数。
// values 是升序价格或绝对偏差；返回值使用偶数长度防溢出写法，空序列返回 0。
func staleMedian(values []int64) int64 {
	// count 是参与中位数计算的元素条数。
	count := len(values)
	if count == 0 {
		return 0
	}
	if count%2 == 1 {
		return values[count/2]
	}
	// lower、upper 是偶数序列中间两个值，差值折半避免两数直接相加溢出。
	lower, upper := values[count/2-1], values[count/2]
	return lower + (upper-lower)/2
}

// computeLadderRungs 计算滞销建议的鲁棒或回退阶梯。
// refPriceCents 是本地参考价（分）；effectiveFloorCents 是不可突破的有效底价（分）；
// prices 是已清洗样本价格（分）；bMax 是买家最高可靠出价（分）。
// 返回值依次为模式编码、买家校准后的锚点价与非 nil 安全阶梯，全程不使用浮点或 AI。
func computeLadderRungs(refPriceCents, effectiveFloorCents int64, prices []int64, bMax int64) (mode string, anchor int64, rungs []LadderRung) {
	// rungs 初始即为非 nil 空切片，保证无降价空间与全部防御跳过时契约一致。
	rungs = make([]LadderRung, 0, 3)
	// ordered 是样本价格排序副本。
	ordered := sortedStalePrices(prices)
	// sampleCount 是有效样本数，决定采用分布鲁棒还是固定比例回退。
	sampleCount := len(ordered)
	mode = StaleModeFallback
	if sampleCount >= MinStaleLadderSamples {
		mode = StaleModeRobust
	}
	// medianCents、sigmaCents 分别是样本中位数与鲁棒离散度，无样本时都保持 0。
	medianCents, sigmaCents := int64(0), int64(0)
	if sampleCount > 0 {
		medianCents = staleMedian(ordered)
		// deviations 保存各样本相对中位数的绝对偏差，用于计算 MAD。
		deviations := make([]int64, sampleCount)
		// index、value 是当前样本的位置与价格，用于生成一一对应的绝对偏差。
		for index, value := range ordered {
			// deviation 是样本与中位数的绝对差值，样本范围受限因此不会溢出。
			deviation := value - medianCents
			if deviation < 0 {
				deviation = -deviation
			}
			deviations[index] = deviation
		}
		sort.Slice(deviations, func(left, right int) bool { return deviations[left] < deviations[right] })
		// madCents 是中位绝对偏差（分）。
		madCents := staleMedian(deviations)
		// madSigmaCents 是 MAD 经正态一致系数换算后的离散度（分）。
		madSigmaCents := (14826 * madCents) / 10000
		sigmaCents = medianCents / 100
		if sigmaCents < 100 {
			sigmaCents = 100
		}
		if madSigmaCents > sigmaCents {
			sigmaCents = madSigmaCents
		}
	}
	anchor = refPriceCents
	if sampleCount > 0 {
		anchor = medianCents
	}
	if bMax > 0 && bMax < anchor {
		anchor = anchor + (bMax-anchor)/2
	}
	if refPriceCents <= effectiveFloorCents || refPriceCents <= 0 {
		return mode, anchor, rungs
	}
	// baseCents 是鲁棒公式的离散起点；低锚点时结合 sigma 限制下探，避免一次建议过度降价。
	baseCents := refPriceCents
	if mode == StaleModeRobust && anchor < refPriceCents {
		// lowAnchorCents 是离散度允许的下探下界，默认仅比参考价低 1 分以防乘法下溢。
		lowAnchorCents := refPriceCents - 1
		if sigmaCents <= (refPriceCents-1)/3 {
			lowAnchorCents = refPriceCents - 3*sigmaCents
		}
		baseCents = lowAnchorCents
		if anchor > baseCents {
			baseCents = anchor
		}
	}
	// minStepCents 是任意档位相对参考价的最小降幅，靠近底价时调整为剩余空间。
	minStepCents := (refPriceCents * 50) / 10000
	if minStepCents < 1 {
		minStepCents = 1
	}
	if refPriceCents-minStepCents < effectiveFloorCents {
		minStepCents = refPriceCents - effectiveFloorCents
	}
	// afterDays 是三档建议等待天数。
	afterDays := [...]int{3, 7, 14}
	// sigmaBps 是鲁棒模式各档离散度扣减系数（万分比）。
	sigmaBps := [...]int64{6000, 13000, 21000}
	// driftBps 是鲁棒模式各档时间漂移扣减系数（万分比）。
	driftBps := [...]int64{50, 150, 350}
	// fallbackBps 是样本不足时各档固定参考价扣减系数（万分比）。
	fallbackBps := [...]int64{200, 450, 750}
	// previousCents 是上一档实际输出价格，初值为参考价减 1 分以保证严格低于参考价。
	previousCents := refPriceCents - 1
	// rungIndex 是当前公式档位下标，输出 Level 固定保留原档位序号 rungIndex+1。
	for rungIndex := 0; rungIndex < len(afterDays); rungIndex++ {
		// rawCents 是尚未统一钳位的原始档位价格（分）。
		rawCents := refPriceCents - (refPriceCents*fallbackBps[rungIndex])/10000
		if mode == StaleModeRobust {
			rawCents = baseCents - (sigmaCents*sigmaBps[rungIndex])/10000 - (refPriceCents*driftBps[rungIndex])/10000
		}
		// targetCents 是当前档经最小步长、有效底价和单调性约束后的候选价格。
		targetCents := rawCents
		if targetCents > refPriceCents-minStepCents {
			targetCents = refPriceCents - minStepCents
		}
		// floorHit 记录原始候选是否触及底价，单调性钳位不回写该事实。
		floorHit := targetCents < effectiveFloorCents
		if floorHit {
			targetCents = effectiveFloorCents
		}
		if rungIndex > 0 && targetCents > previousCents {
			targetCents = previousCents
		}
		if targetCents >= refPriceCents || targetCents < effectiveFloorCents || targetCents <= 0 {
			continue
		}
		rungs = append(rungs, LadderRung{
			Level: rungIndex + 1, AfterDays: afterDays[rungIndex], TargetPriceCents: targetCents,
			DiscountBps: ((refPriceCents - targetCents) * 10000) / refPriceCents, FloorHit: floorHit,
		})
		previousCents = targetCents
	}
	return mode, anchor, rungs
}

// parseDecimalYuanCents 把正则捕获的十进制元字符串纯整数转换为分。
// raw 是仅含数字与最多两位小数的金额文本；返回值依次为分值与解析是否成功，不使用浮点运算。
func parseDecimalYuanCents(raw string) (int64, bool) {
	// parts 按小数点拆分整元与小数部分，正则保证最多两段。
	parts := strings.Split(raw, ".")
	if len(parts) == 0 || len(parts) > 2 || parts[0] == "" {
		return 0, false
	}
	// fraction 是不足一元的两位分文本，无小数时补 00，一位小数时右侧补 0。
	fraction := "00"
	if len(parts) == 2 {
		fraction = parts[1]
		if len(fraction) == 1 {
			fraction += "0"
		}
	}
	if len(fraction) != 2 {
		return 0, false
	}
	// cents 是整元文本与两位分文本拼接后的纯整数，ParseInt 同时防御超大金额溢出。
	cents, err := strconv.ParseInt(parts[0]+fraction, 10, 64)
	if err != nil {
		return 0, false
	}
	return cents, true
}

// extractBuyerMaxOffer 从买家消息中提取全局最高可靠出价。
// messages 是最近的买家文本；返回值单位为分，无强锚点或金额超出 10 万元上限时按无可靠信号返回 0。
func extractBuyerMaxOffer(messages []string) int64 {
	// maxOfferCents 是跨消息累计的最高有效出价（分）。
	maxOfferCents := int64(0)
	// message 是当前参与四类强锚点匹配的买家消息。
	for _, message := range messages {
		// messageMaxCents 是单条消息中的最大候选，防止同一消息里的低额数字稀释较高报价。
		messageMaxCents := int64(0)
		// pattern 是当前使用的强锚点正则。
		for _, pattern := range buyerOfferPatterns {
			// matches 是该正则在一个消息里的全部非重叠命中及捕获组。
			matches := pattern.FindAllStringSubmatch(message, -1)
			// match 是单次命中，索引 1 为金额捕获组。
			for _, match := range matches {
				if len(match) < 2 {
					continue
				}
				// cents、ok 保存候选金额的分值与纯整数解析结果。
				cents, ok := parseDecimalYuanCents(match[1])
				if ok && cents > 0 && cents <= 10000000 && cents > messageMaxCents {
					messageMaxCents = cents
				}
			}
		}
		if messageMaxCents > maxOfferCents {
			maxOfferCents = messageMaxCents
		}
	}
	return maxOfferCents
}

// collectBuyerQuestions 整理买家提问供两种建议共用。
// messages 是按新到旧排列的买家消息；返回值最多 20 条、单条至多 80 字符、总计至多 1200 字符且始终非 nil。
func collectBuyerQuestions(messages []string) []string {
	// questions 保存清理后的提问短句，容量按 20 条上限预留。
	questions := make([]string, 0, 20)
	// usedRunes 是已纳入提问的累计字符数，追加下一条前必须检查预算。
	usedRunes := 0
	// messageLimit 是参与整理的原始消息硬上限，空消息也不会触发向后补足。
	messageLimit := len(messages)
	if messageLimit > 20 {
		messageLimit = 20
	}
	// message 是当前买家原文，只读取切片中的前 20 条。
	for _, message := range messages[:messageLimit] {
		// item 是去空白并截断后的单条提问，空文本不占用条数与预算。
		item := clipVisionRunes(strings.TrimSpace(message), 80)
		if item == "" {
			continue
		}
		// itemRunes 是当前提问实际占用的 Unicode 字符数。
		itemRunes := utf8.RuneCountInString(item)
		if usedRunes+itemRunes > 1200 {
			break
		}
		questions = append(questions, item)
		usedRunes += itemRunes
	}
	return questions
}

// summaryPricesAllowed 校验模型摘要的格式与全部金额白名单。
// summary 是模型原始摘要；allowedCents 是允许出现的参考价与档位目标价（分）。
// 返回值仅在非空、至多 600 字符、金额集合非空且每笔金额都属于白名单时为 true。
func summaryPricesAllowed(summary string, allowedCents []int64) bool {
	// normalized 是去除首尾空白后的摘要，校验与最终采用使用同一文本。
	normalized := strings.TrimSpace(summary)
	if normalized == "" || utf8.RuneCountInString(normalized) > 600 {
		return false
	}
	// allowed 是白名单分值集合，把逐项线性比较降为常数时间查询。
	allowed := make(map[int64]struct{}, len(allowedCents))
	// cents 是允许模型引用的单个分值。
	for _, cents := range allowedCents {
		allowed[cents] = struct{}{}
	}
	// foundMoney 表示是否至少提取到一笔可解析金额，无金额文本必须回退。
	foundMoney := false
	// pattern 是当前用于提取货币符号或元后缀金额的正则。
	for _, pattern := range summaryMoneyPatterns {
		// matches 是摘要里该正则的全部金额命中。
		matches := pattern.FindAllStringSubmatch(normalized, -1)
		// match 是单次金额命中，索引 1 为待转换的十进制元文本。
		for _, match := range matches {
			if len(match) < 2 {
				continue
			}
			// cents、ok 保存摘要金额的分值与解析结果，无法解析时不视为白名单金额。
			cents, ok := parseDecimalYuanCents(match[1])
			if !ok {
				return false
			}
			foundMoney = true
			// exists 表示该金额是否属于参考价与输出目标价组成的白名单。
			_, exists := allowed[cents]
			if !exists {
				return false
			}
		}
	}
	return foundMoney
}
