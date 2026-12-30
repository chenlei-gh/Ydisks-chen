package resale

import (
	"math"
	"sort"
)

// medianSurvivalTolerance 是生存率触及 0.5 的浮点容差，避免手算应为中位数的时刻因舍入误差被漏掉。
const medianSurvivalTolerance = 1e-12

// LiquiditySurvivalStats 是按 Kaplan-Meier 口径汇总的类目流动性；右删失不计入成交笔数。
type LiquiditySurvivalStats struct {
	// SoldCount 是有效观测中的实际售出事件数。
	SoldCount int
	// CensoredCount 是统计截止时仍未售出的右删失观测数。
	CensoredCount int
	// MedianDaysToSell 是生存率首次不超过 0.5 的事件天数；未达到中位数时为 0。
	MedianDaysToSell int
	// MedianReached 表示是否观测到生存率首次不超过 0.5 的售出事件。
	MedianReached bool
	// SellProb7DaysBps 是上架后 7 日内累计售出概率，单位为基点，取值范围为 0 到 10000。
	SellProb7DaysBps int
	// SellProb14DaysBps 是上架后 14 日内累计售出概率，单位为基点，取值范围为 0 到 10000。
	SellProb14DaysBps int
	// SellProb30DaysBps 是上架后 30 日内累计售出概率，单位为基点，取值范围为 0 到 10000。
	SellProb30DaysBps int
}

// liquiditySurvivalByCategory 用含右删失的 Kaplan-Meier 估计计算指定类目的售出概率与中位天数。
// 同一时刻的删失仍计入该事件风险集，并在事件处理后一并移除；空类目与非正耗时均不参与统计。
func liquiditySurvivalByCategory(rows []LiquidityRow, category string) LiquiditySurvivalStats {
	// normalizedCategory 是类目归一后的精确匹配键，避免相近类目被错误合并。
	normalizedCategory := normalizeText(category)
	if normalizedCategory == "" {
		return LiquiditySurvivalStats{}
	}
	// observations 保存目标类目的可信观测副本，排序不会改写调用方切片。
	observations := make([]LiquidityRow, 0, len(rows))
	// row 是当前筛选的售出或右删失观测。
	for _, row := range rows {
		if row.ElapsedSeconds > 0 && normalizeText(row.Category) == normalizedCategory {
			observations = append(observations, row)
		}
	}
	if len(observations) == 0 {
		return LiquiditySurvivalStats{}
	}
	// less 按耗时升序排列观测，同刻事件与删失随后按一个时间点共同处理。
	sort.Slice(observations, func(left, right int) bool {
		return observations[left].ElapsedSeconds < observations[right].ElapsedSeconds
	})
	// survival 是当前累计未售出概率；三个 horizonSurvival 分别保存不超过 7、14、30 天的最后事件生存率。
	survival, survival7, survival14, survival30 := 1.0, 1.0, 1.0, 1.0
	// soldCount、censoredTotal 分别累计实际售出事件与右删失观测。
	soldCount, censoredTotal := 0, 0
	// medianDays、medianReached 保存首次触及中位数的事件天数及是否已触及。
	medianDays, medianReached := 0, false
	// remaining 是当前尚未处理的风险集大小，包含同刻删失观测。
	remaining := len(observations)
	// start 是当前同刻观测组的起始下标。
	for start := 0; start < len(observations); {
		// elapsedSeconds 是当前时间点的耗时秒数。
		elapsedSeconds := observations[start].ElapsedSeconds
		// end 是当前同刻观测组的排他结束下标。
		end := start
		// events、censored 分别是该时刻的售出事件数与右删失数。
		events, censored := 0, 0
		for end < len(observations) && observations[end].ElapsedSeconds == elapsedSeconds {
			if observations[end].Censored {
				censored++
			} else {
				events++
			}
			end++
		}
		censoredTotal += censored
		if events > 0 {
			survival *= float64(remaining-events) / float64(remaining)
			soldCount += events
			if !medianReached && survival <= 0.5+medianSurvivalTolerance {
				// medianDays 使用事件实际秒数向下换算；不足一天按一天，避免把当天成交误报为未知。
				medianDays = int(floorDivide(elapsedSeconds, secondsPerDay))
				if medianDays < 1 {
					medianDays = 1
				}
				medianReached = true
			}
			if elapsedSeconds <= 7*secondsPerDay {
				survival7 = survival
			}
			if elapsedSeconds <= 14*secondsPerDay {
				survival14 = survival
			}
			if elapsedSeconds <= 30*secondsPerDay {
				survival30 = survival
			}
		}
		remaining -= events + censored
		start = end
	}
	return LiquiditySurvivalStats{
		SoldCount: soldCount, CensoredCount: censoredTotal,
		MedianDaysToSell: medianDays, MedianReached: medianReached,
		SellProb7DaysBps: sellProbabilityBps(survival7), SellProb14DaysBps: sellProbabilityBps(survival14),
		SellProb30DaysBps: sellProbabilityBps(survival30),
	}
}

// sellProbabilityBps 把累计生存率转换为累计售出概率基点，并把浮点或异常输入钳制到 0 至 10000。
func sellProbabilityBps(survival float64) int {
	// probabilityBps 是四舍五入后的累计售出概率基点，正负越界均由内置 min、max 收口。
	probabilityBps := int(math.Round((1 - survival) * basisPointsPerUnit))
	return min(basisPointsPerUnit, max(0, probabilityBps))
}
