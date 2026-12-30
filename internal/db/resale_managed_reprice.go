package db

import (
	"context"
	"database/sql"
	"fmt"
)

// ResaleManagedPolicy 是转卖托管降价白名单策略的数据库行；金额单位一律为分。
type ResaleManagedPolicy struct {
	// ID 是策略主键，新建前为 0。
	ID int64
	// UserID 是策略归属用户，所有查询必须带该条件隔离。
	UserID int64
	// PurchaseID 是关联采购单主键；同一用户同一采购单最多一条策略。
	PurchaseID int64
	// CookieID 是托管执行账号标识；只能取自采购单当前上架账号。
	CookieID string
	// ItemID 是平台商品标识；只能取自采购单当前上架商品标识。
	ItemID string
	// MinPriceCents 是用户配置的单品最低托管价（分）；执行时仍与实时冻结底价取较大者。
	MinPriceCents int64
	// MaxSingleDropBps 是单次最大降幅（万分比，范围 1..500，硬上限 5%）。
	MaxSingleDropBps int64
	// MinIntervalDays 是同一商品两次托管改价的最小间隔天数（1..30）。
	MinIntervalDays int64
	// Enabled 是单品托管开关；重存策略不得绕过已熔断账号的熔断状态。
	Enabled bool
	// CreatedAtUnix 是首次创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// ResaleManagedPolicyView 是策略联表采购单与参考价、擦亮状态后的读模型；金额单位一律为分。
type ResaleManagedPolicyView struct {
	// Policy 是白名单策略本体字段。
	Policy ResaleManagedPolicy
	// Title 是采购单标题，用于面板识别；不写入日志或改价审计。
	Title string
	// PurchaseStatus 是采购单当前状态；托管只允许 listed。
	PurchaseStatus string
	// ListedCookieID 是采购单当前记录的上架账号标识，用于与策略快照核对防漂移。
	ListedCookieID string
	// ListedItemID 是采购单当前记录的平台商品标识，用于与策略快照核对防漂移。
	ListedItemID string
	// FloorPriceCents 是采购单当前记录的冻结成本底价（分）。
	FloorPriceCents int64
	// ExpectedPriceCents 是采购单预期售价（分），作为本地参考价末级回退。
	ExpectedPriceCents int64
	// ReferencePriceCents 是本地参考价（分）：最新 applied 生效价 → published 草稿价 → expected_price_cents，可能为 0。
	ReferencePriceCents int64
}

// ResaleManagedCircuit 是账号级持久熔断行；熔断只能由人工确认复位，重启不自动恢复。
type ResaleManagedCircuit struct {
	// ID 是熔断记录主键。
	ID int64
	// UserID 是归属用户。
	UserID int64
	// CookieID 是被熔断的账号标识（非凭证本身）。
	CookieID string
	// CircuitOpen 为 true 表示该账号托管处于熔断状态。
	CircuitOpen bool
	// Reason 是触发熔断的固定安全中文原因，不含凭证或平台原始错误。
	Reason string
	// TriggerPurchaseID 是触发熔断时的采购单主键；无则为 0。
	TriggerPurchaseID int64
	// TrippedAtUnix 是最近触发熔断的时间（Unix 秒）；人工复位后保留用于审计。
	TrippedAtUnix int64
	// ResetAtUnix 是最近人工复位时间（Unix 秒）；0 表示从未复位。
	ResetAtUnix int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// ResaleManagedReprice 是转卖托管降价策略、持久熔断与本地只读事实的数据库仓储。
type ResaleManagedReprice struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言，用于 upsert 与主键方言差异处理。
	Dialect Dialect
}

// resaleManagedPolicyColumns 是策略本体列清单；列顺序必须与 scanResaleManagedPolicy 的扫描顺序完全一致。
const resaleManagedPolicyColumns = `p.id,p.user_id,p.purchase_id,p.cookie_id,p.item_id,p.min_price_cents,` +
	`p.max_single_drop_bps,p.min_interval_days,p.enabled,p.created_at_unix,p.updated_at_unix`

// resaleManagedCircuitColumns 是熔断行列清单；列顺序必须与 scanResaleManagedCircuit 的扫描顺序完全一致。
const resaleManagedCircuitColumns = `id,user_id,cookie_id,circuit_open,reason,trigger_purchase_id,` +
	`tripped_at_unix,reset_at_unix,updated_at_unix`

// resaleManagedReferencePriceExpr 是视图参考价的相关子查询表达式，零 N+1：
// ① 该采购单最新 status='applied' 且 after_price_cents>0 的改价事件生效价；
// ② 该采购单最新 status='published' 且 price_cents>0、published_item_id 为空/NULL/等于当前商品的草稿价；
// ③ 采购单预期售价（非正时归 0）。别名 p 指策略表、rp 指联表采购单；排序与改价审计表口径一致（时间倒序、主键倒序）。
const resaleManagedReferencePriceExpr = `COALESCE(
	(SELECT e.after_price_cents FROM resale_reprice_events e
	  WHERE e.user_id=p.user_id AND e.purchase_id=p.purchase_id AND e.status='applied' AND e.after_price_cents>0
	  ORDER BY e.created_at_unix DESC, e.id DESC LIMIT 1),
	(SELECT d.price_cents FROM resale_drafts d
	  WHERE d.user_id=p.user_id AND d.purchase_id=p.purchase_id AND d.status='published' AND d.price_cents>0
	    AND (d.published_item_id='' OR d.published_item_id IS NULL OR d.published_item_id=p.item_id)
	  ORDER BY d.created_at_unix DESC, d.id DESC LIMIT 1),
	CASE WHEN rp.expected_price_cents>0 THEN rp.expected_price_cents ELSE 0 END)`

// resaleManagedPolicyViewSelect 是策略联表采购单的公共 SELECT 前缀；调用方在其后追加过滤、排序与 LIMIT。
// 采购单用 LEFT JOIN：策略行不因采购单缺失而被丢弃，缺失时采购事实归零值、参考价回退到 0。
const resaleManagedPolicyViewSelect = `SELECT ` + resaleManagedPolicyColumns + `,
	COALESCE(rp.title,''),COALESCE(rp.status,''),COALESCE(rp.listed_cookie_id,''),COALESCE(rp.listed_item_id,''),
	COALESCE(rp.floor_price_cents,0),COALESCE(rp.expected_price_cents,0),` + resaleManagedReferencePriceExpr + `
	FROM resale_managed_policies p
	LEFT JOIN resale_purchases rp ON rp.id=p.purchase_id AND rp.user_id=p.user_id
	WHERE p.user_id=?`

// resaleManagedPolicyDefaultLimit 是策略列表未指定有效条数时的默认上限，与单轮候选窗口口径一致。
const resaleManagedPolicyDefaultLimit = 200

// resaleManagedPolicyMaxLimit 是策略列表单次查询的硬上限，防止一次拉取过多策略撑爆内存。
const resaleManagedPolicyMaxLimit = 200

// resaleManagedCircuitMaxLimit 是熔断列表单次查询的硬上限；熔断按账号粒度，正常远小于该值。
const resaleManagedCircuitMaxLimit = 500

// resaleManagedBuyerMessageDefaultLimit 是买家消息未指定有效条数时的默认返回条数。
const resaleManagedBuyerMessageDefaultLimit = 30

// resaleManagedBuyerMessageMaxLimit 是买家消息单次查询的硬上限，超出部分截断不返回。
const resaleManagedBuyerMessageMaxLimit = 50

// scanResaleManagedPolicy 把一行策略本体读入模型；scanner 同时兼容 *sql.Row 与 *sql.Rows。
// enabled 按 Go bool 扫描：SQLite INTEGER 0/1、MySQL TINYINT(1) 与 PostgreSQL 原生 BOOLEAN 都由转换层归一为 bool。
// 返回值是扫描出的策略行与扫描错误（列类型或空值不匹配时错误非空）。
func scanResaleManagedPolicy(scanner interface{ Scan(...any) error }) (ResaleManagedPolicy, error) {
	// policy 保存当前扫描出的策略行。
	var policy ResaleManagedPolicy
	// err 保存该行字段扫描错误。
	err := scanner.Scan(&policy.ID, &policy.UserID, &policy.PurchaseID, &policy.CookieID, &policy.ItemID,
		&policy.MinPriceCents, &policy.MaxSingleDropBps, &policy.MinIntervalDays, &policy.Enabled,
		&policy.CreatedAtUnix, &policy.UpdatedAtUnix)
	return policy, err
}

// scanResaleManagedPolicyView 把一行策略联表结果读入视图模型；列顺序必须与 resaleManagedPolicyViewSelect 一致。
// scanner 同时兼容 *sql.Row 与 *sql.Rows；返回值是视图与扫描错误。
func scanResaleManagedPolicyView(scanner interface{ Scan(...any) error }) (ResaleManagedPolicyView, error) {
	// view 保存当前扫描出的策略联表视图。
	var view ResaleManagedPolicyView
	// err 保存该行字段扫描错误。
	err := scanner.Scan(&view.Policy.ID, &view.Policy.UserID, &view.Policy.PurchaseID, &view.Policy.CookieID,
		&view.Policy.ItemID, &view.Policy.MinPriceCents, &view.Policy.MaxSingleDropBps, &view.Policy.MinIntervalDays,
		&view.Policy.Enabled, &view.Policy.CreatedAtUnix, &view.Policy.UpdatedAtUnix,
		&view.Title, &view.PurchaseStatus, &view.ListedCookieID, &view.ListedItemID,
		&view.FloorPriceCents, &view.ExpectedPriceCents, &view.ReferencePriceCents)
	return view, err
}

// scanResaleManagedCircuit 把一行熔断记录读入模型；scanner 同时兼容 *sql.Row 与 *sql.Rows。
// circuit_open 按 Go bool 扫描以兼容三方言布尔列类型；返回值是熔断行与扫描错误。
func scanResaleManagedCircuit(scanner interface{ Scan(...any) error }) (ResaleManagedCircuit, error) {
	// circuit 保存当前扫描出的熔断行。
	var circuit ResaleManagedCircuit
	// err 保存该行字段扫描错误。
	err := scanner.Scan(&circuit.ID, &circuit.UserID, &circuit.CookieID, &circuit.CircuitOpen, &circuit.Reason,
		&circuit.TriggerPurchaseID, &circuit.TrippedAtUnix, &circuit.ResetAtUnix, &circuit.UpdatedAtUnix)
	return circuit, err
}

// ListPoliciesWithPurchase 联表读取用户白名单策略（按 id 升序）及采购单、本地参考价。
// ctx 是查询上下文；userID 限定归属；enabledOnly 为 true 时只返回 enabled 的策略；limit 收敛到 [1,200]（<=0 用默认 200，>200 截断到 200）。
// 返回值非 nil（无记录为 空切片）；查询失败返回数据库错误。
func (r *ResaleManagedReprice) ListPoliciesWithPurchase(ctx context.Context, userID int64, enabledOnly bool, limit int) ([]ResaleManagedPolicyView, error) {
	// boundedLimit 是收敛后的返回条数：未指定时用默认 200，超过硬上限时压到 200。
	boundedLimit := resaleManagedPolicyDefaultLimit
	if limit > 0 {
		boundedLimit = limit
	}
	if boundedLimit > resaleManagedPolicyMaxLimit {
		boundedLimit = resaleManagedPolicyMaxLimit
	}
	// query 在公共 SELECT 前缀上追加归属过滤、可选启用过滤与排序分页。
	query := resaleManagedPolicyViewSelect
	// args 与 query 占位符一一对应；enabled 绑定 Go bool 兼容 PostgreSQL 原生布尔。
	args := []any{userID}
	if enabledOnly {
		query += ` AND p.enabled=?`
		args = append(args, true)
	}
	query += ` ORDER BY p.id ASC LIMIT ?`
	args = append(args, boundedLimit)
	// rows、err 保存策略联表查询结果集与数据库错误。
	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// views 初始化为空切片，让「没有策略」序列化为空数组而不是 null。
	views := []ResaleManagedPolicyView{}
	for rows.Next() {
		// view、scanErr 保存当前行视图及其扫描错误。
		view, scanErr := scanResaleManagedPolicyView(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		views = append(views, view)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return views, nil
}

// GetPolicyWithPurchase 按用户与采购单读取单条策略联表视图。
// ctx 是查询上下文；userID 限定归属；purchaseID 是采购单主键。
// 返回值是策略视图；不存在时返回 ErrNotFound。
func (r *ResaleManagedReprice) GetPolicyWithPurchase(ctx context.Context, userID, purchaseID int64) (ResaleManagedPolicyView, error) {
	// row 是按用户与采购单定位的单条策略联表查询行。
	row := r.DB.QueryRowContext(ctx, resaleManagedPolicyViewSelect+` AND p.purchase_id=?`, userID, purchaseID)
	// view、err 保存扫描出的视图与扫描错误。
	view, err := scanResaleManagedPolicyView(row)
	if err == sql.ErrNoRows {
		return ResaleManagedPolicyView{}, ErrNotFound
	}
	if err != nil {
		return ResaleManagedPolicyView{}, err
	}
	return view, nil
}

// UpsertPolicy 按 (user_id, purchase_id) 唯一键写入或更新策略并返回落库后的完整行（含真实 ID 与保留的 CreatedAtUnix）。
// ctx 是写入上下文；policy 的 UserID/PurchaseID 必须非正校验之外由调用方保证有效，CreatedAtUnix 在已存在行更新时保留原值。
// 返回值是落库后的策略行；实现须先 UPDATE 看 RowsAffected，为 0 时再走 insertReturningID（唯一冲突时回退 UPDATE），兼容三方言。
func (r *ResaleManagedReprice) UpsertPolicy(ctx context.Context, policy ResaleManagedPolicy) (ResaleManagedPolicy, error) {
	// updateQuery 按唯一键更新策略可变字段；created_at_unix 不在更新列中，保证首次创建时间不被覆盖。
	updateQuery := `UPDATE resale_managed_policies
		SET cookie_id=?, item_id=?, min_price_cents=?, max_single_drop_bps=?, min_interval_days=?, enabled=?, updated_at_unix=?
		WHERE user_id=? AND purchase_id=?`
	// updateArgs 与 updateQuery 占位符一一对应；enabled 绑定 Go bool 以兼容 PostgreSQL 原生 BOOLEAN。
	updateArgs := []any{policy.CookieID, policy.ItemID, policy.MinPriceCents, policy.MaxSingleDropBps,
		policy.MinIntervalDays, policy.Enabled, policy.UpdatedAtUnix, policy.UserID, policy.PurchaseID}
	// updateRes、updateErr 保存首次更新的结果与数据库错误。
	updateRes, updateErr := r.DB.ExecContext(ctx, updateQuery, updateArgs...)
	if updateErr != nil {
		return ResaleManagedPolicy{}, fmt.Errorf("更新托管降价策略失败: %w", updateErr)
	}
	// affected、affectedErr 保存首次更新命中的行数；MySQL 启用 clientFoundRows 后未变化也计为命中。
	affected, affectedErr := updateRes.RowsAffected()
	if affectedErr != nil {
		return ResaleManagedPolicy{}, fmt.Errorf("读取托管降价策略更新行数失败: %w", affectedErr)
	}
	// insertErr 保存首次插入错误；非空时按并发唯一冲突或方言 RowsAffected 差异回退再 UPDATE。
	var insertErr error
	if affected == 0 {
		// 插入新策略行；created_at_unix 与 updated_at_unix 都取调用方给定值，主键由 insertReturningID 按方言取得。
		_, insertErr = insertReturningID(ctx, r.DB, r.Dialect,
			`INSERT INTO resale_managed_policies
			 (user_id, purchase_id, cookie_id, item_id, min_price_cents, max_single_drop_bps, min_interval_days,
			  enabled, created_at_unix, updated_at_unix)
			 VALUES (?,?,?,?,?,?,?,?,?,?)`,
			policy.UserID, policy.PurchaseID, policy.CookieID, policy.ItemID, policy.MinPriceCents,
			policy.MaxSingleDropBps, policy.MinIntervalDays, policy.Enabled, policy.CreatedAtUnix, policy.UpdatedAtUnix)
		if insertErr != nil {
			// retryErr 保存回退更新错误；回退仍失败才如实报错，避免把并发冲突误判为写入失败。
			if _, retryErr := r.DB.ExecContext(ctx, updateQuery, updateArgs...); retryErr != nil {
				return ResaleManagedPolicy{}, fmt.Errorf("写入托管降价策略失败: %w", insertErr)
			}
		}
	}
	// storedRow 按唯一键读回落库后的完整行，保证返回真实 ID 与保留的 CreatedAtUnix。
	storedRow := r.DB.QueryRowContext(ctx,
		`SELECT `+resaleManagedPolicyColumns+` FROM resale_managed_policies p WHERE p.user_id=? AND p.purchase_id=?`,
		policy.UserID, policy.PurchaseID)
	// stored、scanErr 保存读回的策略行与扫描错误。
	stored, scanErr := scanResaleManagedPolicy(storedRow)
	if scanErr == sql.ErrNoRows && insertErr != nil {
		return ResaleManagedPolicy{}, fmt.Errorf("写入托管降价策略失败: %w", insertErr)
	}
	if scanErr != nil {
		return ResaleManagedPolicy{}, scanErr
	}
	return stored, nil
}

// SetPolicyEnabled 单独更新某条策略的 enabled 状态（用于四闸门中虚拟/多规格/非在售自动停用单品托管）。
// ctx 是写入上下文；userID 限定归属；purchaseID 指定策略；enabled 是目标状态；nowUnix 是更新时间。
// 返回值是数据库写入错误。
func (r *ResaleManagedReprice) SetPolicyEnabled(ctx context.Context, userID, purchaseID int64, enabled bool, nowUnix int64) error {
	// res、err 保存开关更新结果与数据库错误；enabled 绑定 Go bool 兼容三方言布尔列。
	res, err := r.DB.ExecContext(ctx,
		`UPDATE resale_managed_policies SET enabled=?, updated_at_unix=? WHERE user_id=? AND purchase_id=?`,
		enabled, nowUnix, userID, purchaseID)
	if err != nil {
		return fmt.Errorf("更新托管单品开关失败: %w", err)
	}
	// affected、affectedErr 保存命中行数；无匹配策略时按仓储约定返回 ErrNotFound，供上层映射 404。
	affected, affectedErr := res.RowsAffected()
	if affectedErr != nil {
		return fmt.Errorf("读取托管单品开关更新行数失败: %w", affectedErr)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// ListCircuits 返回该用户全部熔断记录（含已复位历史行，供面板展示复位状态与审计原因），按 cookie_id 升序，最多 500 条。
// ctx 是查询上下文；userID 限定归属。返回值非 nil（空为 空切片）。
func (r *ResaleManagedReprice) ListCircuits(ctx context.Context, userID int64) ([]ResaleManagedCircuit, error) {
	// rows、err 保存按账号标识升序的熔断查询结果集与数据库错误。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT `+resaleManagedCircuitColumns+` FROM resale_managed_circuits
		 WHERE user_id=? ORDER BY cookie_id ASC LIMIT ?`, userID, resaleManagedCircuitMaxLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// circuits 初始化为空切片，让「没有熔断记录」序列化为空数组而不是 null。
	circuits := []ResaleManagedCircuit{}
	for rows.Next() {
		// circuit、scanErr 保存当前熔断行及其扫描错误。
		circuit, scanErr := scanResaleManagedCircuit(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		circuits = append(circuits, circuit)
	}
	// rowsErr 保存遍历结束后的游标错误。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return circuits, nil
}

// GetCircuit 读取指定用户与账号的熔断行。
// ctx 是查询上下文；userID 限定归属；cookieID 是账号标识。
// 返回值依次是熔断行、是否存在（无行时 found=false 且 err=nil）与查询错误。
func (r *ResaleManagedReprice) GetCircuit(ctx context.Context, userID int64, cookieID string) (circuit ResaleManagedCircuit, found bool, err error) {
	// row 是按用户与账号定位的单条熔断查询行。
	row := r.DB.QueryRowContext(ctx,
		`SELECT `+resaleManagedCircuitColumns+` FROM resale_managed_circuits WHERE user_id=? AND cookie_id=?`,
		userID, cookieID)
	// stored、scanErr 保存扫描出的熔断行与扫描错误。
	stored, scanErr := scanResaleManagedCircuit(row)
	if scanErr == sql.ErrNoRows {
		return ResaleManagedCircuit{}, false, nil
	}
	if scanErr != nil {
		return ResaleManagedCircuit{}, false, scanErr
	}
	return stored, true, nil
}

// TripCircuit 按 (user_id, cookie_id) 写入或更新熔断状态为 circuit_open=true，记录 reason、trigger_purchase_id、tripped_at_unix 与 updated_at_unix，并把 reset_at_unix 清 0。
// ctx 是写入上下文；circuit 携带本次熔断事实。
// 返回值是落库后的熔断行。
func (r *ResaleManagedReprice) TripCircuit(ctx context.Context, circuit ResaleManagedCircuit) (ResaleManagedCircuit, error) {
	// updatedAt 是本次熔断的更新时间；调用方未显式给出时回退到触发时间，避免落库为 0。
	updatedAt := circuit.UpdatedAtUnix
	if updatedAt <= 0 {
		updatedAt = circuit.TrippedAtUnix
	}
	// updateQuery 按唯一键把熔断置为打开并清空复位时间；reason 与 tripped_at_unix 覆盖为本次事实。
	updateQuery := `UPDATE resale_managed_circuits
		SET circuit_open=?, reason=?, trigger_purchase_id=?, tripped_at_unix=?, reset_at_unix=0, updated_at_unix=?
		WHERE user_id=? AND cookie_id=?`
	// updateArgs 与 updateQuery 占位符对应；circuit_open 绑定 Go bool true 兼容 PostgreSQL 原生 BOOLEAN。
	updateArgs := []any{true, circuit.Reason, circuit.TriggerPurchaseID, circuit.TrippedAtUnix, updatedAt,
		circuit.UserID, circuit.CookieID}
	// updateRes、updateErr 保存首次更新结果与数据库错误。
	updateRes, updateErr := r.DB.ExecContext(ctx, updateQuery, updateArgs...)
	if updateErr != nil {
		return ResaleManagedCircuit{}, fmt.Errorf("更新托管熔断状态失败: %w", updateErr)
	}
	// affected、affectedErr 保存首次更新命中行数。
	affected, affectedErr := updateRes.RowsAffected()
	if affectedErr != nil {
		return ResaleManagedCircuit{}, fmt.Errorf("读取托管熔断更新行数失败: %w", affectedErr)
	}
	// insertErr 保存首次插入错误；非空时按并发唯一冲突回退再 UPDATE。
	var insertErr error
	if affected == 0 {
		// 插入新熔断行；reset_at_unix 固定 0 表示本次熔断后尚未复位。
		_, insertErr = insertReturningID(ctx, r.DB, r.Dialect,
			`INSERT INTO resale_managed_circuits
			 (user_id, cookie_id, circuit_open, reason, trigger_purchase_id, tripped_at_unix, reset_at_unix, updated_at_unix)
			 VALUES (?,?,?,?,?,?,0,?)`,
			circuit.UserID, circuit.CookieID, true, circuit.Reason, circuit.TriggerPurchaseID, circuit.TrippedAtUnix, updatedAt)
		if insertErr != nil {
			// retryErr 保存回退更新错误；回退仍失败才如实报错。
			if _, retryErr := r.DB.ExecContext(ctx, updateQuery, updateArgs...); retryErr != nil {
				return ResaleManagedCircuit{}, fmt.Errorf("写入托管熔断状态失败: %w", insertErr)
			}
		}
	}
	// storedRow 按唯一键读回落库后的完整熔断行。
	storedRow := r.DB.QueryRowContext(ctx,
		`SELECT `+resaleManagedCircuitColumns+` FROM resale_managed_circuits WHERE user_id=? AND cookie_id=?`,
		circuit.UserID, circuit.CookieID)
	// stored、scanErr 保存读回的熔断行与扫描错误。
	stored, scanErr := scanResaleManagedCircuit(storedRow)
	if scanErr == sql.ErrNoRows && insertErr != nil {
		return ResaleManagedCircuit{}, fmt.Errorf("写入托管熔断状态失败: %w", insertErr)
	}
	if scanErr != nil {
		return ResaleManagedCircuit{}, scanErr
	}
	return stored, nil
}

// ResetCircuit 将指定用户与账号的熔断行 circuit_open 置 false、reset_at_unix 与 updated_at_unix 置 nowUnix，保留 reason 与 tripped_at_unix。
// ctx 是写入上下文；userID 限定归属；cookieID 指定账号；nowUnix 是复位时间。
// 返回值是复位后的熔断行；无该记录时返回 ErrNotFound（重复 reset 在已有行时幂等返回 found 行）。
func (r *ResaleManagedReprice) ResetCircuit(ctx context.Context, userID int64, cookieID string, nowUnix int64) (ResaleManagedCircuit, error) {
	// res、err 保存复位更新结果与数据库错误；只改 circuit_open/reset_at_unix/updated_at_unix，reason 与 tripped_at_unix 原样保留。
	res, err := r.DB.ExecContext(ctx,
		`UPDATE resale_managed_circuits SET circuit_open=?, reset_at_unix=?, updated_at_unix=? WHERE user_id=? AND cookie_id=?`,
		false, nowUnix, nowUnix, userID, cookieID)
	if err != nil {
		return ResaleManagedCircuit{}, fmt.Errorf("复位托管熔断失败: %w", err)
	}
	// affected、affectedErr 保存命中行数；从未熔断的账号无行可复位，返回 ErrNotFound。
	affected, affectedErr := res.RowsAffected()
	if affectedErr != nil {
		return ResaleManagedCircuit{}, fmt.Errorf("读取托管熔断复位行数失败: %w", affectedErr)
	}
	if affected == 0 {
		return ResaleManagedCircuit{}, ErrNotFound
	}
	// storedRow 读回复位后的完整行，供上层确认 reason 与 tripped_at_unix 已保留。
	storedRow := r.DB.QueryRowContext(ctx,
		`SELECT `+resaleManagedCircuitColumns+` FROM resale_managed_circuits WHERE user_id=? AND cookie_id=?`,
		userID, cookieID)
	// stored、scanErr 保存读回的熔断行与扫描错误。
	stored, scanErr := scanResaleManagedCircuit(storedRow)
	if scanErr != nil {
		return ResaleManagedCircuit{}, scanErr
	}
	return stored, nil
}

// CookieOwnedByUser 只查存在性判断账号是否属于指定用户（不读取或解密 Cookie 值）。
// ctx 是查询上下文；userID 是归属用户；cookieID 是账号标识。
// 返回值是该账号是否存在且归属该用户，以及查询错误。
func (r *ResaleManagedReprice) CookieOwnedByUser(ctx context.Context, userID int64, cookieID string) (bool, error) {
	// exists 用于接收存在性探针；SQL 只 SELECT 常量 1，绝不触碰 cookies.value 密文列。
	var exists int
	// err 保存存在性查询错误；无行表示账号不存在或不属该用户。
	err := r.DB.QueryRowContext(ctx, `SELECT 1 FROM cookies WHERE id=? AND user_id=?`, cookieID, userID).Scan(&exists)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// GetReferenceAndLastContact 按三级回退计算本地参考价并读取该商品最近平台联系时间。
// 参考价回退顺序：① 该 (user_id, cookie_id, item_id) 最新一条 status='applied' 且 after_price_cents>0 的改价事件 after_price_cents；
// ② 该 (user_id, purchase_id) 最新一条 status='published' 且 price_cents>0 草稿的 price_cents；③ expectedPriceCents（>0 时）。
// lastContactAtUnix 取该 (user_id, cookie_id, item_id) 且 platform_contacted=true（绑定布尔值 true）的最大 created_at_unix，无则 0。
// ctx 是查询上下文；各标识限定查询范围；expectedPriceCents 为末级回退预期售价。
// 返回值依次是参考价（分）、最近平台联系 Unix 秒与查询错误。
func (r *ResaleManagedReprice) GetReferenceAndLastContact(ctx context.Context, userID int64, cookieID, itemID string, purchaseID, expectedPriceCents int64) (refPriceCents int64, lastContactAtUnix int64, err error) {
	// expectedFallback 是末级回退预期售价；非正时归 0，避免把无效预期价当作参考价。
	expectedFallback := expectedPriceCents
	if expectedFallback <= 0 {
		expectedFallback = 0
	}
	// refRow 用单条 COALESCE 相关子查询完成三级回退，零 N+1；事件按账号+商品定位，草稿按采购单定位并排除指向其他商品的发布草稿。
	refRow := r.DB.QueryRowContext(ctx, `SELECT COALESCE(
		(SELECT e.after_price_cents FROM resale_reprice_events e
		  WHERE e.user_id=? AND e.cookie_id=? AND e.item_id=? AND e.status='applied' AND e.after_price_cents>0
		  ORDER BY e.created_at_unix DESC, e.id DESC LIMIT 1),
		(SELECT d.price_cents FROM resale_drafts d
		  WHERE d.user_id=? AND d.purchase_id=? AND d.status='published' AND d.price_cents>0
		    AND (d.published_item_id='' OR d.published_item_id IS NULL OR d.published_item_id=?)
		  ORDER BY d.created_at_unix DESC, d.id DESC LIMIT 1),
		?)`,
		userID, cookieID, itemID, userID, purchaseID, itemID, expectedFallback)
	// refErr 保存参考价查询错误。
	if refErr := refRow.Scan(&refPriceCents); refErr != nil {
		return 0, 0, refErr
	}
	// contactRow 只统计真正联系过平台的事件；platform_contacted 绑定 Go bool true 兼容 PostgreSQL 原生 BOOLEAN。
	contactRow := r.DB.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(created_at_unix),0) FROM resale_reprice_events
		 WHERE user_id=? AND cookie_id=? AND item_id=? AND platform_contacted=?`,
		userID, cookieID, itemID, true)
	// contactErr 保存最近联系时间查询错误。
	if contactErr := contactRow.Scan(&lastContactAtUnix); contactErr != nil {
		return 0, 0, contactErr
	}
	return refPriceCents, lastContactAtUnix, nil
}

// GetPolishStatus 只读查询账号自动擦亮状态与最近擦亮时间（LEFT JOIN account_task_settings，auto_polish_enabled 用 sql.NullInt64 扫描后判 !=0）。
// ctx 是查询上下文；userID 限定账号归属（SQL 内 JOIN cookies 过滤 c.user_id=userID）；cookieID 指定账号。
// 返回值依次为是否开启擦亮、最近擦亮 Unix 秒、最近擦亮日期字符串与查询错误；账号不存在或不属于该用户返回 ErrNotFound。
func (r *ResaleManagedReprice) GetPolishStatus(ctx context.Context, userID int64, cookieID string) (polishEnabled bool, lastPolishAt int64, lastPolishDate string, err error) {
	// row 以 cookies 为主表 LEFT JOIN 任务设置：无 cookies 行即账号不存在或不属该用户，无设置行时各列为 NULL。
	row := r.DB.QueryRowContext(ctx,
		`SELECT t.auto_polish_enabled, t.last_polish_at, t.last_polish_date
		 FROM cookies c LEFT JOIN account_task_settings t ON t.cookie_id=c.id
		 WHERE c.id=? AND c.user_id=?`, cookieID, userID)
	// enabledCol 用可空整数接收擦亮开关；auto_polish_enabled 是整数列，按 NullInt64 扫描后判非零。
	var enabledCol sql.NullInt64
	// atCol 用可空整数接收最近擦亮时间；无设置行时为 NULL，归 0。
	var atCol sql.NullInt64
	// dateCol 用可空字符串接收最近擦亮日期；无设置行时为 NULL，归空串。
	var dateCol sql.NullString
	// scanErr 保存该行扫描错误。
	if scanErr := row.Scan(&enabledCol, &atCol, &dateCol); scanErr != nil {
		if scanErr == sql.ErrNoRows {
			return false, 0, "", ErrNotFound
		}
		return false, 0, "", scanErr
	}
	// polishEnabled 仅在设置行存在且整数开关非零时为 true；无设置行按未开启处理。
	polishEnabled = enabledCol.Valid && enabledCol.Int64 != 0
	if atCol.Valid {
		lastPolishAt = atCol.Int64
	}
	if dateCol.Valid {
		lastPolishDate = dateCol.String
	}
	return polishEnabled, lastPolishAt, lastPolishDate, nil
}

// ListBuyerMessages 只读查询指定商品最近若干条买家消息文本（ai_conversations JOIN cookies 校验 c.user_id=userID，role='user'）。
// ctx 是查询上下文；userID 限定归属；cookieID 与 itemID 定位会话商品；limit 收敛到 [1,50]（<=0 取 30）。
// 返回值按 conv.id 倒序（新→旧）返回非空 content 文本列表（非 nil 切片）；绝不返回其他用户的消息。
func (r *ResaleManagedReprice) ListBuyerMessages(ctx context.Context, userID int64, cookieID, itemID string, limit int) ([]string, error) {
	// boundedLimit 是收敛后的返回条数：未指定时默认 30，超过硬上限时压到 50。
	boundedLimit := resaleManagedBuyerMessageDefaultLimit
	if limit > 0 {
		boundedLimit = limit
	}
	if boundedLimit > resaleManagedBuyerMessageMaxLimit {
		boundedLimit = resaleManagedBuyerMessageMaxLimit
	}
	// rows、err 保存买家消息查询结果集与错误；归属靠 JOIN cookies 校验，绝不读取或过滤 conv.user_id（那是平台买家标识）。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT conv.content FROM ai_conversations conv
		 JOIN cookies c ON c.id=conv.cookie_id AND c.user_id=?
		 WHERE conv.cookie_id=? AND conv.item_id=? AND conv.role='user' AND TRIM(conv.content) <> ''
		 ORDER BY conv.id DESC LIMIT ?`,
		userID, cookieID, itemID, boundedLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// messages 初始化为空切片，让「没有买家消息」序列化为空数组而不是 null。
	messages := []string{}
	for rows.Next() {
		// content 保存当前消息正文。
		var content string
		// scanErr 保存当前消息行的扫描错误。
		if scanErr := rows.Scan(&content); scanErr != nil {
			return nil, scanErr
		}
		messages = append(messages, content)
	}
	// rowsErr 保存遍历结束后的游标错误。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return messages, nil
}

// GetCopyFacts 只读查询换题可用的本地事实：item_info 的 item_title/item_description 与 item_ai_settings 的 synced_context。
// 先校验 cookies 中该 cookieID 属于 userID（不属于返回 ErrNotFound）；item_info 或 item_ai_settings 无行时对应字段留空串且不报错。
// 严禁 SELECT 或返回人工区 item_context（防经营/私有备注进入换题上下文）。
// ctx 是查询上下文；userID 限定归属；cookieID 与 itemID 定位商品。
// 返回值依次为当前商品标题、当前商品描述、系统同步可披露事实与查询错误。
func (r *ResaleManagedReprice) GetCopyFacts(ctx context.Context, userID int64, cookieID, itemID string) (title string, description string, syncedContext string, err error) {
	// owned、ownedErr 复用存在性探针校验账号归属；不属该用户或不存在时按 ErrNotFound 拒绝，绝不读取密文。
	owned, ownedErr := r.CookieOwnedByUser(ctx, userID, cookieID)
	if ownedErr != nil {
		return "", "", "", ownedErr
	}
	if !owned {
		return "", "", "", ErrNotFound
	}
	// infoRow 读取商品标题与描述；两列可 NULL，用 COALESCE 归一为空串，无行时保持空串不报错。
	infoRow := r.DB.QueryRowContext(ctx,
		`SELECT COALESCE(item_title,''), COALESCE(item_description,'') FROM item_info WHERE cookie_id=? AND item_id=?`,
		cookieID, itemID)
	// infoErr 保存商品信息扫描错误；无行不是异常，标题与描述留空串。
	if infoErr := infoRow.Scan(&title, &description); infoErr != nil && infoErr != sql.ErrNoRows {
		return "", "", "", infoErr
	}
	// aiRow 只读取系统同步区 synced_context，绝不 SELECT 人工私有区，防止私有备注进入换题上下文。
	aiRow := r.DB.QueryRowContext(ctx,
		`SELECT COALESCE(synced_context,'') FROM item_ai_settings WHERE cookie_id=? AND item_id=?`,
		cookieID, itemID)
	// aiErr 保存同步事实扫描错误；无行时 syncedContext 留空串。
	if aiErr := aiRow.Scan(&syncedContext); aiErr != nil && aiErr != sql.ErrNoRows {
		return "", "", "", aiErr
	}
	return title, description, syncedContext, nil
}
