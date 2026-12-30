package resale

import "context"

// LiquidityRow 是一条「上架到售出」的耗时明细；单位是秒，不是天。
//
// 明细由 db 层提供且不做除法：本包是唯一把秒换算成天的地方，避免出现第二套取整口径。
type LiquidityRow struct {
	// Category 是采购单类目文本；空串表示无法归类，不纳入任何类目的统计。
	Category string
	// ElapsedSeconds 是上架到售出或统计截止的秒差；小于等于 0 表示时间戳异常，不可信。
	ElapsedSeconds int64
	// Censored 为 false 表示实际售出事件，零值兼容既有字面量；为 true 表示统计截止仍未售出的右删失观测。
	Censored bool
}

// LiquidityReader 是按用户读取已售与右删失耗时明细的端口（消费者定义，最小）。
//
// 实现方只读本地事实，不发起任何平台请求，也不得解密或返回任何账号凭证。
type LiquidityReader interface {
	// ListLiquidityElapsedSeconds 返回该用户已售采购单的耗时明细；没有数据时返回空切片。
	ListLiquidityElapsedSeconds(ctx context.Context, userID int64) ([]LiquidityRow, error)
	// ListLiquidityObservations 返回该用户截至 nowUnix 的售出与右删失观测；实现方只物化耗时，不在本层计算生存率。
	ListLiquidityObservations(ctx context.Context, userID int64, nowUnix int64) ([]LiquidityRow, error)
}

// LiquidityStatsReader 是按类目读取流动性参照的端口，由筛选服务按需消费。
//
// 端口定义在消费者侧：筛选服务只需要「某类目的成交笔数与天数中位数」，不关心明细来源与存储形态。
type LiquidityStatsReader interface {
	// LiquidityStatsByCategory 返回该类目的流动性参照；没有同类已售数据时返回零值，读取失败时返回错误。
	LiquidityStatsByCategory(ctx context.Context, userID int64, category string) (LiquidityStats, error)
}
