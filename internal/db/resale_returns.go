package db

import (
	"context"
	"database/sql"
	"errors"
)

// ResaleReturn 对应 resale_returns，记录一件货上发生的退货对账事实。
// 卖出退货与买入退款都落到同一件货上，因此以 PurchaseID 为归属键，允许同一采购单多条记录。
// 金额列一律以「分」为单位的整数保存；本层不做任何算术，也不解释取值含义。
type ResaleReturn struct {
	// ID 是退货记录主键，新建前为 0。
	ID int64
	// UserID 是退货记录所属用户；退货对账是人工行为，因此按用户归属而不是按账号归属。
	UserID int64
	// PurchaseID 是退货对应的采购单主键，也是本表唯一的归属键。
	PurchaseID int64
	// SaleID 是卖出退货指向的销售单主键；0 表示买入退款（买入退款没有销售单）。
	// 本列在迁移中刻意不加外键：0 不是合法外键值，加外键会让买入退款无法落库。
	SaleID int64
	// Kind 是退货类型，取值为 sell_return 或 buy_refund；取值合法性由应用层校验，本层不解释也不拒绝陌生取值。
	Kind string
	// Responsibility 是责任方，取值为 seller / buyer / carrier / platform；取值合法性由应用层校验。
	Responsibility string
	// RefundCents 是退款金额，单位为分；0 表示未填写或全额不退。
	RefundCents int64
	// ActualLossCents 是使用者填写的实际损失，单位为分。
	// 本层原样读写：图片与文本判断不出货损，系统不得替使用者编造或覆盖损失额。
	ActualLossCents int64
	// Note 是退货说明文本；为空串表示未填写。
	Note string
	// OccurredAtUnix 是退货实际发生时间（Unix 秒），0 表示未填写。
	OccurredAtUnix int64
	// CreatedAtUnix 是记录写入时间（Unix 秒）。
	CreatedAtUnix int64
}

// ResaleReturns 是退货对账的数据库访问入口。
type ResaleReturns struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言，用于获取自增主键（PostgreSQL 走 RETURNING id）。
	Dialect Dialect
}

// resaleReturnColumns 是读取退货记录时统一使用的列清单。
// 列顺序必须与 scanResaleReturn 与 Create 的参数顺序完全一致，改动时三处同步。
const resaleReturnColumns = `id,user_id,purchase_id,sale_id,kind,responsibility,refund_cents,` +
	`actual_loss_cents,note,occurred_at_unix,created_at_unix`

// resaleReturnMaxLimit 是单次退货列表查询允许返回的硬上限，防止一次拉取过多记录撑爆内存。
// 超出时直接截断为该上限而不是报错：退货对账只用于人工核对，被截断的部分由应用层显式标记，不允许静默丢数据。
const resaleReturnMaxLimit = 500

// scanResaleReturn 把一行查询结果读入退货记录模型。
// scanner 同时兼容 *sql.Row 与 *sql.Rows，便于单条读取与列表遍历复用同一份列顺序。
func scanResaleReturn(scanner interface{ Scan(...any) error }) (ResaleReturn, error) {
	// record 保存当前扫描出的退货记录。
	var record ResaleReturn
	// err 保存扫描该行时遇到的列类型或空值错误。
	err := scanner.Scan(&record.ID, &record.UserID, &record.PurchaseID, &record.SaleID, &record.Kind,
		&record.Responsibility, &record.RefundCents, &record.ActualLossCents, &record.Note,
		&record.OccurredAtUnix, &record.CreatedAtUnix)
	return record, err
}

// ListByPurchase 按发生时间倒序返回该采购单名下的全部退货记录，同秒写入时按主键倒序保证稳定次序。
// 归属由 user_id 与 purchase_id 双重限制：采购单不属于该用户时返回空切片而不是别人的退货记录。
// 返回条数受 resaleReturnMaxLimit 硬上限约束，超出部分直接截断（不报错）。
func (r *ResaleReturns) ListByPurchase(ctx context.Context, userID, purchaseID int64) ([]ResaleReturn, error) {
	// rows、err 保存该采购单的退货记录查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT `+resaleReturnColumns+` FROM resale_returns
		 WHERE user_id=? AND purchase_id=? ORDER BY occurred_at_unix DESC, id DESC LIMIT ?`,
		userID, purchaseID, resaleReturnMaxLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// records 保存读取到的退货记录；初始化为空切片，让「没有退货」序列化为空数组而不是 null。
	records := []ResaleReturn{}
	for rows.Next() {
		// record、scanErr 保存当前行及其扫描错误。
		record, scanErr := scanResaleReturn(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		records = append(records, record)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return records, nil
}

// ListByUser 按发生时间倒序返回该用户名下的全部退货记录，同秒写入时按主键倒序。
// 毛利看板按采购单聚合实际损失时使用：本方法只出明细，聚合与算术全部在应用层完成，
// 避免 SQL 与 Go 出现两套毛利口径。返回条数受硬上限约束，超出部分直接截断（不报错）。
func (r *ResaleReturns) ListByUser(ctx context.Context, userID int64) ([]ResaleReturn, error) {
	// rows、err 保存该用户的退货记录查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT `+resaleReturnColumns+` FROM resale_returns
		 WHERE user_id=? ORDER BY occurred_at_unix DESC, id DESC LIMIT ?`,
		userID, resaleReturnMaxLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// records 保存读取到的退货记录；初始化为空切片，让「没有退货」序列化为空数组而不是 null。
	records := []ResaleReturn{}
	for rows.Next() {
		// record、scanErr 保存当前行及其扫描错误。
		record, scanErr := scanResaleReturn(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		records = append(records, record)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return records, nil
}

// Get 按用户隔离读取单条退货记录；不存在或不属于该用户时返回 ErrNotFound。
func (r *ResaleReturns) Get(ctx context.Context, userID, id int64) (*ResaleReturn, error) {
	// record、err 保存查询结果。
	record, err := scanResaleReturn(r.DB.QueryRowContext(ctx,
		`SELECT `+resaleReturnColumns+` FROM resale_returns WHERE id=? AND user_id=?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &record, nil
}

// Create 写入新退货记录并返回主键；字段校验与取值合法性由调用方在写入前完成。
// 本层不提供 Update 与 Delete：退货对账是事实记录，覆盖或删除会让毛利核算读到被改写的历史。
func (r *ResaleReturns) Create(ctx context.Context, record ResaleReturn) (int64, error) {
	return r.CreateTx(ctx, r.DB, record)
}

// CreateTx 在调用方给定的事务或连接池上写入新退货记录并返回主键。
// exec 只能是 *sql.DB 或 *sql.Tx：跨仓储写入必须由 ResaleWriteUnitOfWork 传入事务，
// 让「写退货记录 + 标记销售单 + 改采购单状态」在同一个事务里原子提交，失败时一起回滚。
func (r *ResaleReturns) CreateTx(ctx context.Context, exec DBTX, record ResaleReturn) (int64, error) {
	// id、err 保存新记录主键及写入错误。
	id, err := insertReturningID(ctx, exec, r.Dialect,
		`INSERT INTO resale_returns
		 (user_id, purchase_id, sale_id, kind, responsibility, refund_cents, actual_loss_cents, note,
		  occurred_at_unix, created_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?,?)`,
		record.UserID, record.PurchaseID, record.SaleID, record.Kind, record.Responsibility,
		record.RefundCents, record.ActualLossCents, record.Note,
		record.OccurredAtUnix, record.CreatedAtUnix)
	if err != nil {
		return 0, err
	}
	return id, nil
}
