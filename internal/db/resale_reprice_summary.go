package db

import "context"

// ResaleDraftPriceBaseline 是一条草稿当前的生效售价，用于和改价结果对照。
type ResaleDraftPriceBaseline struct {
	// DraftID 是上架草稿主键。
	DraftID int64
	// PriceCents 是草稿当前生效售价，单位为分。
	PriceCents int64
}

// ListDraftPriceBaselines 返回该用户全部草稿当前的生效售价，供应用层核对改价是否真的生效。
//
// ctx 控制查询取消；userID 决定归属，草稿售价属于经营数据，必须在 SQL 内按用户隔离。
// 返回条数受 resaleDraftPriceBaselineMaxLimit 硬上限约束；没有草稿时返回空切片而不是 nil。
func (r *ResaleRepriceEvents) ListDraftPriceBaselines(ctx context.Context, userID int64) ([]ResaleDraftPriceBaseline, error) {
	// rows、err 保存草稿售价查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT id, price_cents FROM resale_drafts WHERE user_id=? LIMIT ?`,
		userID, resaleDraftPriceBaselineMaxLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// baselines 保存读取到的草稿售价；初始化为空切片，让「没有草稿」序列化为空数组而不是 null。
	baselines := []ResaleDraftPriceBaseline{}
	for rows.Next() {
		// baseline 保存当前行扫描出的草稿售价。
		var baseline ResaleDraftPriceBaseline
		// scanErr 保存扫描该行时遇到的列类型错误。
		scanErr := rows.Scan(&baseline.DraftID, &baseline.PriceCents)
		if scanErr != nil {
			return nil, scanErr
		}
		baselines = append(baselines, baseline)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	rowsErr := rows.Err()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return baselines, nil
}

// ResaleDraftRepriceOutcome 是一条真正作用于草稿的改价尝试结果。
type ResaleDraftRepriceOutcome struct {
	// DraftID 是本次改价关联的上架草稿主键；0 表示没有关联草稿，不会出现在本结果里。
	DraftID int64
	// Status 是本次尝试的状态，只会出现 applied 与 uncertain；被闸门拦下或被平台拒绝的不算结果。
	Status string
	// AfterPriceCents 是改价目标价，单位为分；0 表示未取得可信目标价，不等于零元。
	AfterPriceCents int64
}

// resaleDraftPriceBaselineMaxLimit 是单次草稿售价查询允许返回的硬上限，防止一次拉取过多记录撑爆内存。
// 超出时直接截断为该上限而不是报错；草稿量级由人工审核节奏决定，500 条足以覆盖一个工作台。
const resaleDraftPriceBaselineMaxLimit = 500

// resaleDraftRepriceOutcomeDefaultLimit 是调用方未给出有效条数时返回的改价结果条数。
// 汇总只在应用层做统计，不需要逐条人工核对，因此默认值远大于单条审计列表的默认上限。
const resaleDraftRepriceOutcomeDefaultLimit = 10000

// resaleDraftRepriceOutcomeMaxLimit 是单次改价结果查询允许返回的硬上限，防止一次拉取过多记录撑爆内存。
// 超出时直接截断为该上限而不是报错；被截断的部分由应用层在响应里显式标记，不允许静默丢数据。
const resaleDraftRepriceOutcomeMaxLimit = 10000

// ListRecentDraftRepriceOutcomes 按时间倒序返回该用户真正作用于草稿的改价结果。
//
// ctx 控制查询取消；userID 决定归属；limit 小于等于 0 时用默认上限，超过硬上限时截断到硬上限。
// 只纳入 applied 与 uncertain：前者是平台已确认生效的改价，后者是结果不确定、必须人工核对的改价；
// rejected 与 skipped 没有改变任何草稿售价，纳入会让「已生效售价」统计失真。
// draft_id 大于 0 是硬过滤：没有关联草稿的事件无法与任何草稿售价对照。
// 没有结果时返回空切片而不是 nil。
func (r *ResaleRepriceEvents) ListRecentDraftRepriceOutcomes(ctx context.Context, userID int64, limit int) ([]ResaleDraftRepriceOutcome, error) {
	// boundedLimit 是收敛后的返回条数：未指定时用默认值，过大时压到硬上限。
	boundedLimit := resaleDraftRepriceOutcomeDefaultLimit
	if limit > 0 {
		boundedLimit = limit
	}
	if boundedLimit > resaleDraftRepriceOutcomeMaxLimit {
		boundedLimit = resaleDraftRepriceOutcomeMaxLimit
	}
	// rows、err 保存改价结果查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT draft_id, status, after_price_cents FROM resale_reprice_events
		 WHERE user_id=? AND draft_id > 0 AND status IN ('applied','uncertain')
		 ORDER BY created_at_unix DESC, id DESC LIMIT ?`,
		userID, boundedLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// outcomes 保存读取到的改价结果；初始化为空切片，让「没有生效改价」序列化为空数组而不是 null。
	outcomes := []ResaleDraftRepriceOutcome{}
	for rows.Next() {
		// outcome 保存当前行扫描出的改价结果。
		var outcome ResaleDraftRepriceOutcome
		// scanErr 保存扫描该行时遇到的列类型错误。
		scanErr := rows.Scan(&outcome.DraftID, &outcome.Status, &outcome.AfterPriceCents)
		if scanErr != nil {
			return nil, scanErr
		}
		outcomes = append(outcomes, outcome)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	rowsErr := rows.Err()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return outcomes, nil
}
