package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ResaleDropship 管理厂家直发待采购任务表及与 orders 的只读联查。
// 任务表不冗余保存收件人明文；读取列表或详情时按 order_id 联查 orders，由上层负责脱敏或审计。
type ResaleDropship struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言，用于统一插入主键返回方式。
	Dialect Dialect
}

// ResaleDropshipTask 对应 resale_dropship_tasks 表，记录一条直发待采购任务状态。
type ResaleDropshipTask struct {
	// ID 是任务主键，新建前为 0。
	ID int64
	// UserID 是任务所属用户主键；所有读写均按该字段隔离。
	UserID int64
	// OrderID 是关联的闲鱼平台订单号（全局唯一）。
	OrderID string
	// OfferID 是关联的货源记录主键。
	OfferID int64
	// ListingID 是命中入队时的直发映射主键。
	ListingID int64
	// CookieID 是订单归属的闲鱼卖家账号标识。
	CookieID string
	// ItemID 是闲鱼商品标识。
	ItemID string
	// SKULabel 是命中的规格标签快照。
	SKULabel string
	// SalePriceCents 是闲鱼成交价快照（单位：分）。
	SalePriceCents int64
	// CostCents 是货源进价快照（单位：分）。
	CostCents int64
	// ShippingCents 是上游运费快照（单位：分）。
	ShippingCents int64
	// EstimatedProfitCents 是预估毛利（售价 - 进价 - 运费，单位：分）。
	EstimatedProfitCents int64
	// UpstreamOrderID 是人工登记的上游采购单号。
	UpstreamOrderID string
	// Status 是直发任务状态（pending_purchase/upstream_ordered/upstream_shipped/shipped_on_xianyu/needs_review/cancelled）。
	Status string
	// ReviewReason 是转人工核查或取消的原因说明（不含收件人明文或凭据）。
	ReviewReason string
	// CreatedAtUnix 是任务创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是任务最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// ResaleDropshipTaskWithOrder 在任务记录基础上附带 orders 联查得到的只读订单与收件字段。
// 收件字段仅在应用层完成脱敏（列表）或归属校验与访问审计（详情）后方可对外返回。
type ResaleDropshipTaskWithOrder struct {
	// Task 是直发待采购任务本体。
	Task ResaleDropshipTask
	// OrderStatus 是 orders 表当前记录的订单状态。
	OrderStatus string
	// ReceiverName 是收件人姓名原文，禁止直接用于列表返回或日志输出。
	ReceiverName string
	// ReceiverPhone 是收件人手机号原文，禁止直接用于列表返回或日志输出。
	ReceiverPhone string
	// ReceiverAddr 是收件人详细地址原文，禁止直接用于列表返回或日志输出。
	ReceiverAddr string
	// ReceiverCity 是收件人所在城市，用于列表脱敏展示。
	ReceiverCity string
	// TrackingNo 是订单当前登记的快递单号。
	TrackingNo string
	// Carrier 是订单当前登记的快递公司。
	Carrier string
}

// resaleDropshipTaskColumns 是查询 resale_dropship_tasks 统一使用的列清单。
const resaleDropshipTaskColumns = `t.id,t.user_id,t.order_id,t.offer_id,t.listing_id,t.cookie_id,t.item_id,t.sku_label,` +
	`t.sale_price_cents,t.cost_cents,t.shipping_cents,t.estimated_profit_cents,t.upstream_order_id,t.status,` +
	`t.review_reason,t.created_at_unix,t.updated_at_unix`

// resaleDropshipTaskWithOrderSelect 是任务联查 orders 的统一列清单。
const resaleDropshipTaskWithOrderSelect = resaleDropshipTaskColumns +
	`,COALESCE(o.order_status,''),COALESCE(o.receiver_name,''),COALESCE(o.receiver_phone,''),` +
	`COALESCE(o.receiver_address,''),COALESCE(o.receiver_city,''),COALESCE(o.tracking_no,''),COALESCE(o.carrier,'')`

// scanResaleDropshipTaskWithOrder 把联查结果扫描为 ResaleDropshipTaskWithOrder。
// scanner 同时兼容 *sql.Row 与 *sql.Rows；返回组合结果与扫描错误。
func scanResaleDropshipTaskWithOrder(scanner interface{ Scan(...any) error }) (ResaleDropshipTaskWithOrder, error) {
	// out 保存扫描出的任务及订单字段。
	var out ResaleDropshipTaskWithOrder
	// err 保存扫描过程中遇到的错误。
	err := scanner.Scan(
		&out.Task.ID, &out.Task.UserID, &out.Task.OrderID, &out.Task.OfferID, &out.Task.ListingID,
		&out.Task.CookieID, &out.Task.ItemID, &out.Task.SKULabel, &out.Task.SalePriceCents,
		&out.Task.CostCents, &out.Task.ShippingCents, &out.Task.EstimatedProfitCents,
		&out.Task.UpstreamOrderID, &out.Task.Status, &out.Task.ReviewReason,
		&out.Task.CreatedAtUnix, &out.Task.UpdatedAtUnix,
		&out.OrderStatus, &out.ReceiverName, &out.ReceiverPhone, &out.ReceiverAddr,
		&out.ReceiverCity, &out.TrackingNo, &out.Carrier,
	)
	return out, err
}

// HasEnabledDropshipListing 判断 (cookie_id, item_id) 是否存在启用中的直发映射，供实物发货门禁拦截使用。
// ctx 控制查询生命周期，cookieID 与 itemID 定位闲鱼商品；返回命中结果与数据库错误。
func (r *ResaleDropship) HasEnabledDropshipListing(ctx context.Context, cookieID, itemID string) (bool, error) {
	// marker 保存 SELECT 1 命中标记。
	var marker int64
	// err 保存单行存在性查询错误。
	err := r.DB.QueryRowContext(ctx,
		`SELECT 1 FROM resale_dropship_listings WHERE cookie_id=? AND item_id=? AND enabled=1 LIMIT 1`,
		cookieID, itemID).Scan(&marker)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// CreateTaskIdempotent 按 order_id 幂等创建直发待采购任务；已存在时返回现有任务且 created=false，不覆盖已推进状态。
// ctx 控制数据库超时，task 为待插入的任务快照；返回落库或已有任务、是否新建及错误。
func (r *ResaleDropship) CreateTaskIdempotent(ctx context.Context, task ResaleDropshipTask) (*ResaleDropshipTask, bool, error) {
	// nowUnix 为默认时间戳基准。
	nowUnix := time.Now().Unix()
	if task.CreatedAtUnix <= 0 {
		task.CreatedAtUnix = nowUnix
	}
	if task.UpdatedAtUnix <= 0 {
		task.UpdatedAtUnix = nowUnix
	}
	if strings.TrimSpace(task.Status) == "" {
		task.Status = "pending_purchase"
	}
	// tx、beginErr 保存单次幂等写入的事务与开启错误。
	tx, beginErr := r.DB.BeginTx(ctx, nil)
	if beginErr != nil {
		return nil, false, beginErr
	}
	// committed 表示事务是否已提交或显式回滚。
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	// existing、existingErr 保存按 order_id 预检到的已有任务。
	existing, existingErr := scanResaleDropshipTaskWithOrder(tx.QueryRowContext(ctx,
		`SELECT `+resaleDropshipTaskWithOrderSelect+` FROM resale_dropship_tasks t
		 LEFT JOIN orders o ON o.order_id=t.order_id
		 WHERE t.order_id=?`, task.OrderID))
	if existingErr == nil {
		if existing.Task.UserID != task.UserID {
			return nil, false, ErrSourcingConflict
		}
		// commitErr 保存只读检查事务提交错误。
		if commitErr := tx.Commit(); commitErr != nil {
			return nil, false, commitErr
		}
		committed = true
		return &existing.Task, false, nil
	}
	if !errors.Is(existingErr, sql.ErrNoRows) {
		return nil, false, existingErr
	}
	// id、insertErr 保存新任务主键与插入错误。
	id, insertErr := insertReturningID(ctx, tx, r.Dialect,
		`INSERT INTO resale_dropship_tasks
		 (user_id, order_id, offer_id, listing_id, cookie_id, item_id, sku_label,
		  sale_price_cents, cost_cents, shipping_cents, estimated_profit_cents,
		  upstream_order_id, status, review_reason, created_at_unix, updated_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		task.UserID, task.OrderID, task.OfferID, task.ListingID, task.CookieID, task.ItemID, task.SKULabel,
		task.SalePriceCents, task.CostCents, task.ShippingCents, task.EstimatedProfitCents,
		task.UpstreamOrderID, task.Status, task.ReviewReason, task.CreatedAtUnix, task.UpdatedAtUnix)
	if insertErr != nil {
		_ = tx.Rollback()
		committed = true
		if isUniqueViolation(insertErr) {
			// replay、replayErr 保存并发冲突后回查到的任务。
			replay, replayErr := r.GetTaskWithOrder(ctx, task.UserID, 0, task.OrderID)
			if replayErr == nil {
				return &replay.Task, false, nil
			}
		}
		return nil, false, insertErr
	}
	// commitErr 保存新建任务事务提交错误。
	if commitErr := tx.Commit(); commitErr != nil {
		return nil, false, commitErr
	}
	committed = true
	task.ID = id
	return &task, true, nil
}

// GetTaskWithOrder 按用户隔离读取单个任务及其关联订单只读字段；taskID>0 时按主键查，否则按 orderID 查。
// 不存在或属于其他用户时返回 ErrNotFound。
func (r *ResaleDropship) GetTaskWithOrder(ctx context.Context, userID, taskID int64, orderID string) (*ResaleDropshipTaskWithOrder, error) {
	// query 与 args 分别保存查询语句与参数。
	var query string
	// args 是按状态或归属条件拼装出的 SQL 查询参数列表。
	var args []any
	if taskID > 0 {
		query = `SELECT ` + resaleDropshipTaskWithOrderSelect + ` FROM resale_dropship_tasks t
		         LEFT JOIN orders o ON o.order_id=t.order_id
		         WHERE t.id=? AND t.user_id=?`
		args = []any{taskID, userID}
	} else {
		query = `SELECT ` + resaleDropshipTaskWithOrderSelect + ` FROM resale_dropship_tasks t
		         LEFT JOIN orders o ON o.order_id=t.order_id
		         WHERE t.order_id=? AND t.user_id=?`
		args = []any{strings.TrimSpace(orderID), userID}
	}
	// row、err 保存联查结果与错误。
	row, err := scanResaleDropshipTaskWithOrder(r.DB.QueryRowContext(ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// ListTasksWithOrder 按用户列出直发待采购任务并附带只读订单字段，可选按状态过滤。
// ctx 控制查询超时，userID 为所属用户，status 为空表示不过滤，limit 为返回上限。
func (r *ResaleDropship) ListTasksWithOrder(ctx context.Context, userID int64, status string, limit int) ([]ResaleDropshipTaskWithOrder, error) {
	// query 保存拼接后的联查 SQL。
	query := `SELECT ` + resaleDropshipTaskWithOrderSelect + ` FROM resale_dropship_tasks t
	          LEFT JOIN orders o ON o.order_id=t.order_id
	          WHERE t.user_id=?`
	// args 保存对应的查询绑定参数。
	args := []any{userID}
	// trimmedStatus 是去除首尾空白并转小写后的任务状态筛选值。
	if trimmedStatus := strings.TrimSpace(status); trimmedStatus != "" {
		query += ` AND t.status=?`
		args = append(args, trimmedStatus)
	}
	query += ` ORDER BY t.updated_at_unix DESC, t.id DESC LIMIT ?`
	args = append(args, normalizeSourcingLimit(limit))
	// rows、err 保存游标与查询错误。
	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	// out 保存收集到的结果列表，保证非 nil。
	out := make([]ResaleDropshipTaskWithOrder, 0)
	for rows.Next() {
		// item、scanErr 保存单行扫描结果与错误。
		item, scanErr := scanResaleDropshipTaskWithOrder(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, item)
	}
	// err 是本次数据库查询或写入返回的错误。
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateTaskStatus 原子地按预期旧状态更新任务状态、上游采购单号与核查原因。
// 若任务不存在、跨用户或当前状态与 expectedStatus 不一致，则返回 ErrSourcingConflict 或 ErrNotFound。
func (r *ResaleDropship) UpdateTaskStatus(ctx context.Context, userID, taskID int64, expectedStatus, newStatus, upstreamOrderID, reviewReason string, updatedAtUnix int64) (*ResaleDropshipTaskWithOrder, error) {
	if updatedAtUnix <= 0 {
		updatedAtUnix = time.Now().Unix()
	}
	// result、err 保存条件更新结果与错误。
	result, err := r.DB.ExecContext(ctx,
		`UPDATE resale_dropship_tasks
		 SET status=?, upstream_order_id=?, review_reason=?, updated_at_unix=?
		 WHERE id=? AND user_id=? AND status=?`,
		newStatus, upstreamOrderID, reviewReason, updatedAtUnix, taskID, userID, expectedStatus)
	if err != nil {
		return nil, err
	}
	// affected、affErr 保存受影响行数与读取错误。
	affected, affErr := result.RowsAffected()
	if affErr != nil {
		return nil, affErr
	}
	if affected == 0 {
		// existing、getErr 用于区分不存在/跨用户与状态冲突。
		existing, getErr := r.GetTaskWithOrder(ctx, userID, taskID, "")
		if getErr != nil {
			return nil, getErr
		}
		if existing.Task.Status != expectedStatus {
			return nil, ErrSourcingConflict
		}
		return nil, ErrNotFound
	}
	return r.GetTaskWithOrder(ctx, userID, taskID, "")
}

// ListPendingShipOrdersForUser 查询指定用户下处于 pending_ship 且尚未建立直发任务的候选订单，
// 只返回匹配启用中直发映射的订单（零外部请求）。
func (r *ResaleDropship) ListPendingShipOrdersForUser(ctx context.Context, userID int64, limit int) ([]ResaleDropshipTask, error) {
	// query 通过 INNER JOIN 启用直发映射并排除已有任务的订单，一次性拿到待入队候选。
	query := `SELECT l.user_id, o.order_id, l.offer_id, l.id, o.cookie_id, o.item_id, l.sku_label,
	                 l.sale_price_cents, l.cost_cents, l.shipping_cents
	          FROM orders o
	          INNER JOIN resale_dropship_listings l
	                  ON l.cookie_id = o.cookie_id AND l.item_id = o.item_id AND l.enabled = 1
	          LEFT JOIN resale_dropship_tasks t
	                 ON t.order_id = o.order_id
	          WHERE l.user_id = ? AND o.order_status = 'pending_ship' AND t.id IS NULL
	          ORDER BY o.order_id ASC
	          LIMIT ?`
	// rows、err 保存游标与查询错误。
	rows, err := r.DB.QueryContext(ctx, query, userID, normalizeSourcingLimit(limit))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	// out 保存收集到的候选任务快照。
	out := make([]ResaleDropshipTask, 0)
	for rows.Next() {
		// item 保存单个待入队订单对应的直发快照。
		var item ResaleDropshipTask
		// scanErr 保存单行扫描错误。
		if scanErr := rows.Scan(&item.UserID, &item.OrderID, &item.OfferID, &item.ListingID,
			&item.CookieID, &item.ItemID, &item.SKULabel, &item.SalePriceCents,
			&item.CostCents, &item.ShippingCents); scanErr != nil {
			return nil, scanErr
		}
		item.EstimatedProfitCents = item.SalePriceCents - item.CostCents - item.ShippingCents
		item.Status = "pending_purchase"
		out = append(out, item)
	}
	// err 是本次数据库查询或写入返回的错误。
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
