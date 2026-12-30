package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ResaleReconcileCases 是转卖人工对账待办的数据库访问入口。
// 待办只由本地已提交的订单状态变化产生，本层不发起任何平台请求。
type ResaleReconcileCases struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言，用于获取自增主键（PostgreSQL 走 RETURNING id）。
	Dialect Dialect
}

// ResaleReconcileCase 对应 resale_reconcile_cases，记录一条需要人工核对的自动成交或退款退货异常。
// 待办只保存标识、金额（分）与中文原因摘要，绝不保存 Cookie、Token 或任何平台凭证。
type ResaleReconcileCase struct {
	// ID 是待办主键，新建前为 0。
	ID int64
	// UserID 是待办所属用户；查询与结案一律按该字段隔离，跨用户访问返回 ErrNotFound。
	UserID int64
	// CaseType 是待办类别，取值由应用层校验，本层不解释也不拒绝陌生取值。
	CaseType string
	// OrderID 是触发待办的订单标识。
	OrderID string
	// CookieID 是订单所属账号标识，只存标识本身；未确认时为空串。
	CookieID string
	// ItemID 是订单商品标识，只存标识本身；未确认时为空串。
	ItemID string
	// PurchaseID 是关联采购单主键；尚无对应本地单据时为 0。
	PurchaseID int64
	// SaleID 是关联销售单主键；尚无对应本地单据时为 0。
	SaleID int64
	// OrderStatus 是触发待办时的订单状态原文，保留原文供人工核对。
	OrderStatus string
	// AmountCents 是涉及金额，单位为分；0 表示未取得可信金额，不等于零元。
	AmountCents int64
	// Reason 是中文原因摘要，禁止含任何凭证或商品正文；空串表示调用方未给出原因。
	Reason string
	// Status 是待办状态，取值为 pending / resolved / dismissed；取值合法性由应用层校验。
	Status string
	// ActiveKey 是未结案唯一键，pending 时非空、结案后置 NULL 读回空串。
	// 同一订单同一类别最多一条 pending 待办，因此重复触发返回已有记录而不是新建。
	ActiveKey string
	// CreatedAtUnix 是记录创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// resaleReconcileCaseColumns 是读取对账待办时统一使用的列清单。
// 列顺序必须与 scanResaleReconcileCase 的扫描顺序完全一致，改动时两处同步。
const resaleReconcileCaseColumns = `id,user_id,case_type,order_id,cookie_id,item_id,purchase_id,sale_id,` +
	`order_status,amount_cents,reason,status,COALESCE(active_key,''),created_at_unix,updated_at_unix`

// resaleReconcileCaseDefaultLimit 是调用方未给出有效条数时返回的待办条数。
// 面板只用于人工核对，最新的若干条足以支撑决策。
const resaleReconcileCaseDefaultLimit = 200

// resaleReconcileCaseMaxLimit 是单次列表查询允许返回的硬上限，防止一次拉取过多记录撑爆内存。
// 超出时直接截断为该上限而不是报错；被截断的部分可按 id 单条读取。
const resaleReconcileCaseMaxLimit = 200

// scanResaleReconcileCase 把一行查询结果读入对账待办模型。
// scanner 同时兼容 *sql.Row 与 *sql.Rows，便于单条读取与列表遍历复用同一份列顺序。
// active_key 在 SQL 内已 COALESCE 成空串，因此结案后的行读回空串而不是扫描失败。
func scanResaleReconcileCase(scanner interface{ Scan(...any) error }) (ResaleReconcileCase, error) {
	// reconcileCase 保存当前扫描出的对账待办。
	var reconcileCase ResaleReconcileCase
	// err 保存扫描该行时遇到的列类型或空值错误。
	err := scanner.Scan(&reconcileCase.ID, &reconcileCase.UserID, &reconcileCase.CaseType, &reconcileCase.OrderID,
		&reconcileCase.CookieID, &reconcileCase.ItemID, &reconcileCase.PurchaseID, &reconcileCase.SaleID,
		&reconcileCase.OrderStatus, &reconcileCase.AmountCents, &reconcileCase.Reason, &reconcileCase.Status,
		&reconcileCase.ActiveKey, &reconcileCase.CreatedAtUnix, &reconcileCase.UpdatedAtUnix)
	return reconcileCase, err
}

// Get 按用户隔离读取单条对账待办；不存在或不属于该用户时返回 ErrNotFound。
// 归属必须在 SQL 内过滤：待办含成交金额与账号标识，跨用户读取等于泄漏经营数据。
func (r *ResaleReconcileCases) Get(ctx context.Context, userID, id int64) (*ResaleReconcileCase, error) {
	// reconcileCase、err 保存查询结果与扫描错误。
	reconcileCase, err := scanResaleReconcileCase(r.DB.QueryRowContext(ctx,
		`SELECT `+resaleReconcileCaseColumns+` FROM resale_reconcile_cases WHERE id=? AND user_id=?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &reconcileCase, nil
}

// GetPendingByActiveKey 按未结案唯一键读取该用户的 pending 待办；不存在时返回 ErrNotFound。
// 调用方用它判断是否已经为同一订单同一类别建过待办，避免重复触发。
func (r *ResaleReconcileCases) GetPendingByActiveKey(ctx context.Context, userID int64, activeKey string) (*ResaleReconcileCase, error) {
	// reconcileCase、err 保存查询结果与扫描错误。
	reconcileCase, err := scanResaleReconcileCase(r.DB.QueryRowContext(ctx,
		`SELECT `+resaleReconcileCaseColumns+` FROM resale_reconcile_cases
		 WHERE user_id=? AND active_key=? AND status='pending'`, userID, activeKey))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &reconcileCase, nil
}

// Create 幂等地创建一条对账待办：同一未结案唯一键已有 pending 记录时返回已有记录且 created 为 false。
//
// c 是待写入的待办；c.ActiveKey 非空时启用去重，为空时每次都新建（调用方明确放弃去重）。
// 返回值依次是落库后的待办、是否由本次调用新建以及错误。
//
// 并发场景下唯一索引可能先于前置查询落库：INSERT 报错后回查一次，命中则视为已存在并返回已有记录，
// 查不到才把原始 INSERT 错误交给调用方。本方法不解析驱动错误串，三方言因此共用同一条路径。
func (r *ResaleReconcileCases) Create(ctx context.Context, c ResaleReconcileCase) (*ResaleReconcileCase, bool, error) {
	// nowUnix 是本条待办的时间戳基准；调用方未给出有效时间时取当前时间。
	nowUnix := time.Now().Unix()
	if c.CreatedAtUnix <= 0 {
		c.CreatedAtUnix = nowUnix
	}
	if c.UpdatedAtUnix <= 0 {
		c.UpdatedAtUnix = nowUnix
	}
	if c.Status == "" {
		c.Status = "pending"
	}
	// activeKey 是未结案唯一键的绑定值；空串必须写成 NULL，才能让三方言唯一索引放行多个无键待办。
	activeKey := sql.NullString{String: c.ActiveKey, Valid: c.ActiveKey != ""}
	// tx、beginErr 保存单条待办的写入事务与开启错误。
	tx, beginErr := r.DB.BeginTx(ctx, nil)
	if beginErr != nil {
		return nil, false, beginErr
	}
	// committed 表示事务已经结束（提交或显式回滚），defer 仅在仍持有事务时兜底回滚。
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if c.ActiveKey != "" {
		// existing、existingErr 保存同键 pending 记录的查询结果；命中即视为已存在，不再写入。
		existing, existingErr := scanResaleReconcileCase(tx.QueryRowContext(ctx,
			`SELECT `+resaleReconcileCaseColumns+` FROM resale_reconcile_cases
			 WHERE user_id=? AND active_key=? AND status='pending'`, c.UserID, c.ActiveKey))
		if existingErr == nil {
			// commitErr 保存只读事务的提交错误；提交失败时不能把未确认的已有记录当成结果返回。
			if commitErr := tx.Commit(); commitErr != nil {
				return nil, false, commitErr
			}
			committed = true
			return &existing, false, nil
		}
		if !errors.Is(existingErr, sql.ErrNoRows) {
			return nil, false, existingErr
		}
	}
	// id、insertErr 保存新待办主键与写入错误；唯一冲突必须回查而不是直接判失败。
	id, insertErr := insertReturningID(ctx, tx, r.Dialect,
		`INSERT INTO resale_reconcile_cases
		 (user_id, case_type, order_id, cookie_id, item_id, purchase_id, sale_id, order_status, amount_cents,
		  reason, status, active_key, created_at_unix, updated_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		c.UserID, c.CaseType, c.OrderID, c.CookieID, c.ItemID, c.PurchaseID, c.SaleID, c.OrderStatus, c.AmountCents,
		c.Reason, c.Status, activeKey, c.CreatedAtUnix, c.UpdatedAtUnix)
	if insertErr != nil {
		// 显式结束本次写入事务：回查必须在新连接上执行，不能让未结束的事务继续占住写锁。
		_ = tx.Rollback()
		committed = true
		if c.ActiveKey == "" {
			return nil, false, insertErr
		}
		// existing、existingErr 保存按唯一键回查的结果；查到即视为并发写入者已创建，返回其记录。
		existing, existingErr := r.GetPendingByActiveKey(ctx, c.UserID, c.ActiveKey)
		if existingErr == nil {
			return existing, false, nil
		}
		return nil, false, insertErr
	}
	// commitErr 保存写入事务的提交错误；提交失败时待办并未落库，不得当作新建成功。
	if commitErr := tx.Commit(); commitErr != nil {
		return nil, false, commitErr
	}
	committed = true
	// stored、getErr 保存按主键回读的待办；回读失败说明刚落库的行无法确认，必须报错。
	stored, getErr := r.Get(ctx, c.UserID, id)
	if getErr != nil {
		return nil, false, getErr
	}
	return stored, true, nil
}

// List 按用户隔离返回对账待办，最近更新的排在前面。
//
// status 为 "all" 时不过滤状态；其余取值精确匹配状态，空串按 "pending" 处理（面板默认只看未结案）。
// limit 小于等于 0 时用默认上限，超过硬上限时截断到硬上限；没有待办时返回空切片而不是 nil。
func (r *ResaleReconcileCases) List(ctx context.Context, userID int64, status string, limit int) ([]ResaleReconcileCase, error) {
	// boundedLimit 是收敛后的返回条数：未指定时用默认值，过大时压到硬上限。
	boundedLimit := resaleReconcileCaseDefaultLimit
	if limit > 0 {
		boundedLimit = limit
	}
	if boundedLimit > resaleReconcileCaseMaxLimit {
		boundedLimit = resaleReconcileCaseMaxLimit
	}
	// query 保存按需拼装的列表 SQL；status 过滤只在非 all 时追加。
	query := `SELECT ` + resaleReconcileCaseColumns + ` FROM resale_reconcile_cases WHERE user_id=?`
	// args 保存与 query 占位符一一对应的绑定参数，首个参数恒为归属用户。
	args := []any{userID}
	if status != "all" {
		if status == "" {
			status = "pending"
		}
		query += ` AND status=?`
		args = append(args, status)
	}
	query += ` ORDER BY updated_at_unix DESC, id DESC LIMIT ?`
	args = append(args, boundedLimit)
	// rows、err 保存列表查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// cases 保存读取到的待办；初始化为空切片，让「没有待办」序列化为空数组而不是 null。
	cases := []ResaleReconcileCase{}
	for rows.Next() {
		// reconcileCase、scanErr 保存当前行及其扫描错误。
		reconcileCase, scanErr := scanResaleReconcileCase(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		cases = append(cases, reconcileCase)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	rowsErr := rows.Err()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return cases, nil
}

// UpdateStatus 结案一条对账待办并释放其未结案唯一键。
//
// status 是结案后的状态（resolved / dismissed）；nowUnix 是结案时间（Unix 秒）。
// 结案必须同时把 active_key 置 NULL：唯一索引只约束非空键，置空后同一订单同一类别可以再次新建待办。
// 记录不存在或不属于该用户时返回 ErrNotFound；成功后返回重新读取的最新行。
func (r *ResaleReconcileCases) UpdateStatus(ctx context.Context, userID, id int64, status string, nowUnix int64) (*ResaleReconcileCase, error) {
	// result、err 保存结案更新结果与数据库错误。
	result, err := r.DB.ExecContext(ctx,
		`UPDATE resale_reconcile_cases SET status=?, active_key=NULL, updated_at_unix=? WHERE id=? AND user_id=?`,
		status, nowUnix, id, userID)
	if err != nil {
		return nil, err
	}
	// affected 保存受影响行数，用于识别不存在或不属于该用户的待办。
	if affected, _ := result.RowsAffected(); affected == 0 {
		return nil, ErrNotFound
	}
	return r.Get(ctx, userID, id)
}

// ListListedPurchaseIDs 按用户、上架账号与上架商品读取仍处于 listed 状态的采购单主键。
//
// ctx 控制查询取消；userID、cookieID、itemID 三者必须同时命中才返回，避免把别的用户的在售商品算进来。
// limit 小于等于 0 时默认 2 条，超过 10 条时截断为 10；调用方只用它判断「同商品是否已有多条在售采购单」，
// 因此刻意保持极小的返回规模，不做全量扫描。返回非 nil 切片，没有命中时为空切片。
func (r *ResalePurchases) ListListedPurchaseIDs(ctx context.Context, userID int64, cookieID, itemID string, limit int) ([]int64, error) {
	// boundedLimit 是收敛后的返回条数：未指定时用默认 2 条，过大时压到 10 条。
	boundedLimit := 2
	if limit > 0 {
		boundedLimit = limit
	}
	if boundedLimit > 10 {
		boundedLimit = 10
	}
	// rows、err 保存按主键升序的查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT id FROM resale_purchases
		 WHERE user_id=? AND listed_cookie_id=? AND listed_item_id=? AND status='listed'
		 ORDER BY id ASC LIMIT ?`,
		userID, cookieID, itemID, boundedLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// ids 保存读取到的采购单主键；初始化为空切片，让「没有在售采购单」也返回非 nil。
	ids := []int64{}
	for rows.Next() {
		// id 保存当前行读出的采购单主键。
		var id int64
		// scanErr 保存扫描该行主键时的错误；扫描失败必须中止，不能跳过该行继续统计。
		scanErr := rows.Scan(&id)
		if scanErr != nil {
			return nil, scanErr
		}
		ids = append(ids, id)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	rowsErr := rows.Err()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return ids, nil
}
