package resale

import (
	"context"
	"sort"
)

// LiquidityRow 是一条「上架到售出」的耗时明细；单位是秒，不是天。
//
// 明细由 db 层提供且不做除法：本包是唯一把秒换算成天的地方，避免出现第二套取整口径。
type LiquidityRow struct {
	// Category 是采购单类目文本；空串表示无法归类，不纳入任何类目的统计。
	Category string
	// ElapsedSeconds 是上架到售出的秒差；小于等于 0 表示时间戳异常，不可信。
	ElapsedSeconds int64
}

// LiquidityReader 是按用户读取已售耗时明细的端口（消费者定义，最小）。
//
// 实现方只读本地事实，不发起任何平台请求，也不得解密或返回任何账号凭证。
type LiquidityReader interface {
	// ListLiquidityElapsedSeconds 返回该用户已售采购单的耗时明细；没有数据时返回空切片。
	ListLiquidityElapsedSeconds(ctx context.Context, userID int64) ([]LiquidityRow, error)
}

// LiquidityStatsReader 是按类目读取流动性参照的端口，由筛选服务按需消费。
//
// 端口定义在消费者侧：筛选服务只需要「某类目的成交笔数与天数中位数」，不关心明细来源与存储形态。
type LiquidityStatsReader interface {
	// LiquidityStatsByCategory 返回该类目的流动性参照；没有同类已售数据时返回零值，读取失败时返回错误。
	LiquidityStatsByCategory(ctx context.Context, userID int64, category string) (LiquidityStats, error)
}

// liquidityStatsByCategory 按类目从耗时明细算出流动性参照。
//
// 类目匹配用 normalizeText 精确相等而不做包含匹配：类目是 AI 与人工的自由归类，
// 模糊匹配会把「手机」与「手机壳」串成同一个中位数，给出自信但错误的周转预期。
// 类目为空串的明细不纳入任何类目：无法证明它属于候选的类目。
// 秒差小于等于 0 的明细必须排除：那是成交时间早于上架时间的时间戳异常，不是当天秒成交。
// 没有任何有效明细时返回零值 LiquidityStats，调用方据此走「流动性未知」路径，行为与无数据源时完全一致。
func liquidityStatsByCategory(rows []LiquidityRow, category string) LiquidityStats {
	// normalizedCategory 是候选类目的比较形式；候选类目为空时没有可匹配的类目。
	normalizedCategory := normalizeText(category)
	if normalizedCategory == "" {
		return LiquidityStats{}
	}
	// seconds 保存该类目下可信的耗时明细，单位为秒。
	seconds := make([]int64, 0, len(rows))
	// row 是当前遍历的耗时明细。
	for _, row := range rows {
		if row.ElapsedSeconds <= 0 || normalizeText(row.Category) != normalizedCategory {
			continue
		}
		seconds = append(seconds, row.ElapsedSeconds)
	}
	if len(seconds) == 0 {
		return LiquidityStats{}
	}
	// medianSeconds 是该类目耗时中位数，单位为秒；偶数个取两个中间值的均值并向下取整。
	medianSeconds := medianInt64(seconds)
	// medianDays 是换算后的天数；当天成交（不足一天）必须算作 1 天：
	// 第四层把「天数小于等于 0」判为未知，直接传 0 会把当天秒成交误报成流动性未知。
	medianDays := floorDivide(medianSeconds, secondsPerDay)
	if medianDays < 1 {
		medianDays = 1
	}
	return LiquidityStats{SoldCount: len(seconds), MedianDaysToSell: int(medianDays)}
}

// medianInt64 求整数序列的中位数；偶数个元素时取两个中间值的均值并向下取整。
// 输入必须非空且可原地排序：本函数只用于本包的耗时明细，不做空切片兜底。
func medianInt64(values []int64) int64 {
	// sorted 是按升序排列的副本，排序不改变调用方持有的原切片顺序。
	sorted := make([]int64, len(values))
	copy(sorted, values)
	sort.Slice(sorted, func(left, right int) bool { return sorted[left] < sorted[right] })
	// middle 是中位位置；奇数个元素时它就是中位数。
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	// 偶数个元素取两个中间值的均值；向下取整保持保守，与本包其它除法口径一致。
	return floorDivide(sorted[middle-1]+sorted[middle], 2)
}
