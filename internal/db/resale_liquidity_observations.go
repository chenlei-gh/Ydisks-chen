package db

import "context"

// ResaleSaleLiquidityObservation 是一条「上架到成交」的耗时观测，用于按类目估算流动性。
// 与 ResaleSaleLiquidityRow 的区别是 Censored：右删失观测表示货物在观测时点仍未成交，
// 真实耗时只会更长，直接丢掉它们会让中位数系统性偏乐观。
type ResaleSaleLiquidityObservation struct {
	// Category 是采购单类目文本；类目为空串的行由调用方决定是否纳入统计。
	Category string
	// ElapsedSeconds 是上架到事件点的秒差；已售行为上架到成交，右删失行为上架到观测时点或放弃时点。
	ElapsedSeconds int64
	// Censored 为 true 表示该观测是右删失的：货物尚未成交，ElapsedSeconds 只是耗时的下界。
	Censored bool
}

// ListLiquidityObservations 返回该用户的流动性耗时观测：已售未退货的真实成交加上仍挂在架上或已放弃的右删失观测。
//
// nowUnix 是右删失观测的观测时点（Unix 秒），由调用方按注入时钟传入，本层不读系统时间。
// 已售口径与 ListLiquidityElapsedSeconds 完全一致：只纳入未退货的成交且上架时间非 0。
// 右删失口径只纳入 listed 与 abandoned 两种仍需要计入「未成交」的状态，上架时间缺失的历史行一律排除。
// 两条查询各自受 resaleSaleMaxLimit 硬上限约束，返回合并后的非 nil 切片。
func (s *ResaleSales) ListLiquidityObservations(ctx context.Context, userID, nowUnix int64) ([]ResaleSaleLiquidityObservation, error) {
	// observations 保存合并后的观测；初始化为空切片，让「没有可用观测」序列化为空数组而不是 null。
	observations := []ResaleSaleLiquidityObservation{}
	// sold、soldErr 保存已售未退货的真实成交观测与查询错误。
	sold, soldErr := s.listSoldLiquidityObservations(ctx, userID)
	if soldErr != nil {
		return nil, soldErr
	}
	observations = append(observations, sold...)
	// censored、censoredErr 保存右删失观测与查询错误。
	censored, censoredErr := s.listCensoredLiquidityObservations(ctx, userID, nowUnix)
	if censoredErr != nil {
		return nil, censoredErr
	}
	observations = append(observations, censored...)
	return observations, nil
}

// listSoldLiquidityObservations 读取已售未退货的真实成交观测，全部标记为非删失。
// ctx 控制查询取消；userID 决定归属；上架时间缺失的行不纳入，耗时不可信。
func (s *ResaleSales) listSoldLiquidityObservations(ctx context.Context, userID int64) ([]ResaleSaleLiquidityObservation, error) {
	// rows、err 保存已售耗时查询结果与数据库错误。
	rows, err := s.DB.QueryContext(ctx,
		`SELECT COALESCE(p.category,''),
		        CASE WHEN s.sold_at_unix > p.listed_at_unix
		             THEN s.sold_at_unix - p.listed_at_unix
		             ELSE 0 END
		   FROM resale_sales s
		   JOIN resale_purchases p ON p.id=s.purchase_id AND p.user_id=s.user_id
		  WHERE s.user_id=? AND s.returned=0 AND p.listed_at_unix > 0
		  ORDER BY s.sold_at_unix DESC, s.id DESC
		  LIMIT ?`,
		userID, resaleSaleMaxLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// observations 保存读取到的真实成交观测；初始化为空切片，让「没有已售数据」也返回非 nil。
	observations := []ResaleSaleLiquidityObservation{}
	for rows.Next() {
		// observation 保存当前行扫描出的观测；真实成交不是删失观测。
		var observation ResaleSaleLiquidityObservation
		// scanErr 保存扫描该行时遇到的列类型错误。
		scanErr := rows.Scan(&observation.Category, &observation.ElapsedSeconds)
		if scanErr != nil {
			return nil, scanErr
		}
		observation.Censored = false
		observations = append(observations, observation)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	rowsErr := rows.Err()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return observations, nil
}

// listCensoredLiquidityObservations 读取仍挂在架上或已放弃的右删失观测，全部标记为删失。
// nowUnix 是观测时点：listed 行的耗时取「观测时点减上架时间」，abandoned 行取「最后更新时间减上架时间」。
// ctx 控制查询取消；userID 决定归属；上架时间缺失的行不纳入，耗时不可信。
func (s *ResaleSales) listCensoredLiquidityObservations(ctx context.Context, userID, nowUnix int64) ([]ResaleSaleLiquidityObservation, error) {
	// rows、err 保存右删失查询结果与数据库错误。
	rows, err := s.DB.QueryContext(ctx,
		`SELECT COALESCE(p.category,''),
		        CASE WHEN p.status='listed' THEN (? - p.listed_at_unix) ELSE (p.updated_at_unix - p.listed_at_unix) END
		   FROM resale_purchases p
		  WHERE p.user_id=? AND p.listed_at_unix > 0 AND p.status IN ('listed','abandoned')
		  ORDER BY p.updated_at_unix DESC, p.id DESC
		  LIMIT ?`,
		nowUnix, userID, resaleSaleMaxLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// observations 保存读取到的右删失观测；初始化为空切片，让「没有在架或已放弃货物」也返回非 nil。
	observations := []ResaleSaleLiquidityObservation{}
	for rows.Next() {
		// observation 保存当前行扫描出的观测；未成交的耗时只是下界，必须标记为删失。
		var observation ResaleSaleLiquidityObservation
		// scanErr 保存扫描该行时遇到的列类型错误。
		scanErr := rows.Scan(&observation.Category, &observation.ElapsedSeconds)
		if scanErr != nil {
			return nil, scanErr
		}
		observation.Censored = true
		observations = append(observations, observation)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	rowsErr := rows.Err()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return observations, nil
}
