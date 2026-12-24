package db

import (
	"context"
	"database/sql"
	"errors"
)

// ResaleSale 对应 resale_sales，记录一件已上架货物的每一次成交。
// 采购单与销售单是一对多：同一件货退货后重新上架可能再次成交，因此不把销售单压成采购单的一列。
// 金额列一律以「分」为单位的整数保存；本层不做任何算术，毛利口径只在应用层存在一处。
type ResaleSale struct {
	// ID 是销售单主键，新建前为 0。
	ID int64
	// UserID 是销售单所属用户；登记是人工行为，因此按用户归属而不是按账号归属。
	UserID int64
	// PurchaseID 是成交对应的采购单主键。
	PurchaseID int64
	// OrderID 是本地 orders 表中的订单标识；同一订单只能登记一条销售单，防止重复记账。
	OrderID string
	// CookieID 是成交账号标识，取自订单的账号列，用于与采购单的上架账号核对。
	CookieID string
	// ItemID 是成交商品标识，取自订单的商品列，用于与采购单的上架商品核对。
	ItemID string
	// AmountCents 是成交金额，单位为分；由调用方从订单金额原文解析后传入，本层不解析文本。
	AmountCents int64
	// Quantity 是订单数量原文，只作展示；不参与任何算术，毛利按整单金额计算。
	Quantity string
	// OrderStatus 是登记时的订单状态原文，取值合法性由应用层校验。
	OrderStatus string
	// Returned 表示该销售单是否已发生卖出退货；毛利统计只算未退货的成交。
	Returned bool
	// SoldAtUnix 是成交时间（Unix 秒），由调用方显式传入，不从订单时间文本自动解析。
	SoldAtUnix int64
	// CreatedAtUnix 是记录创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// ResaleSaleCandidate 是可登记为销售单的候选订单，只读本地 orders 表，不发起任何平台请求。
// 金额与时间都保留订单原文：金额解析在 adapter 完成（解析失败必须报错），时间解析在平台格式未实测前不做。
type ResaleSaleCandidate struct {
	// OrderID 是候选订单标识。
	OrderID string
	// CookieID 是订单所属账号标识。
	CookieID string
	// ItemID 是订单商品标识。
	ItemID string
	// Amount 是订单金额原文，可能带货币符号与千位分隔符，也可能为空串。
	Amount string
	// Quantity 是订单数量原文。
	Quantity string
	// OrderStatus 是订单状态原文，归一化由应用层完成。
	OrderStatus string
	// BuyerID 是买家标识，只作人工核对。
	BuyerID string
	// CreatedAt 是订单创建时间原文，只作展示；不用于推导成交时间。
	CreatedAt string
	// PaidAt 是订单付款时间原文，只作展示；不用于推导成交时间。
	PaidAt string
	// AlreadyRegistered 表示该订单是否已登记过销售单；已登记的候选必须在前端禁用。
	AlreadyRegistered bool
}

// ResaleSaleLiquidityRow 是一条「上架到售出」的耗时明细，用于按类目估算流动性。
// 明细读取设硬上限，中位数在应用层计算：MySQL 没有 percentile_cont，把中位数写进 SQL 会让三方言分叉。
// 本层只给秒差、不做除法：MySQL 的 `/` 对整数返回 DECIMAL，除法写进 SQL 会让扫描类型在三方言分叉；
// 秒到天的换算必须复用应用层唯一的向下取整口径，避免出现第二套取整逻辑。
type ResaleSaleLiquidityRow struct {
	// Category 是采购单类目文本；类目为空串的行由调用方决定是否纳入统计。
	Category string
	// ElapsedSeconds 是上架到售出的秒差，已在 SQL 内保证非负；0 表示当天成交或时间戳异常。
	ElapsedSeconds int64
}

// ResaleSales 是销售单的数据库访问入口。
type ResaleSales struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言，用于获取自增主键（PostgreSQL 走 RETURNING id）。
	Dialect Dialect
}

// resaleSaleColumns 是读取销售单时统一使用的列清单。
// 列顺序必须与 scanResaleSale 与 Create 的参数顺序完全一致，改动时三处同步。
const resaleSaleColumns = `id,user_id,purchase_id,order_id,cookie_id,item_id,amount_cents,quantity,` +
	`order_status,returned,sold_at_unix,created_at_unix,updated_at_unix`

// resaleSaleMaxLimit 是单次销售单列表查询允许返回的硬上限，防止一次拉取过多记录撑爆内存。
// 超出时直接截断为该上限而不是报错：看板只用于人工核对，最新的若干条足以支撑决策；
// 被截断的部分由应用层在响应里显式标记，不允许静默丢数据。
const resaleSaleMaxLimit = 500

// scanResaleSale 把一行查询结果读入销售单模型。
// scanner 同时兼容 *sql.Row 与 *sql.Rows，便于单条读取与列表遍历复用同一份列顺序。
func scanResaleSale(scanner interface{ Scan(...any) error }) (ResaleSale, error) {
	// sale 保存当前扫描出的销售单。
	var sale ResaleSale
	// returned 保存数据库里的 0/1 整型退货标记，读出后转成布尔。
	var returned int
	// err 保存扫描该行时遇到的列类型或空值错误。
	err := scanner.Scan(&sale.ID, &sale.UserID, &sale.PurchaseID, &sale.OrderID, &sale.CookieID, &sale.ItemID,
		&sale.AmountCents, &sale.Quantity, &sale.OrderStatus, &returned,
		&sale.SoldAtUnix, &sale.CreatedAtUnix, &sale.UpdatedAtUnix)
	sale.Returned = returned != 0
	return sale, err
}

// List 按成交时间倒序返回该用户的销售单，同秒写入时按主键倒序保证稳定次序。
// 返回条数受 resaleSaleMaxLimit 硬上限约束，超出部分直接截断（不报错）。
func (r *ResaleSales) List(ctx context.Context, userID int64) ([]ResaleSale, error) {
	// rows、err 保存按成交时间倒序的销售单查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT `+resaleSaleColumns+` FROM resale_sales
		 WHERE user_id=? ORDER BY sold_at_unix DESC, id DESC LIMIT ?`,
		userID, resaleSaleMaxLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// sales 保存读取到的销售单；初始化为空切片，让「没有销售单」序列化为空数组而不是 null。
	sales := []ResaleSale{}
	for rows.Next() {
		// sale、scanErr 保存当前行及其扫描错误。
		sale, scanErr := scanResaleSale(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		sales = append(sales, sale)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return sales, nil
}

// ListByPurchase 按成交时间倒序返回该采购单名下的全部销售单，同秒写入时按主键倒序。
// 归属由 user_id 与 purchase_id 双重限制：采购单不属于该用户时返回空切片而不是别人的销售单。
func (r *ResaleSales) ListByPurchase(ctx context.Context, userID, purchaseID int64) ([]ResaleSale, error) {
	// rows、err 保存该采购单的销售单查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT `+resaleSaleColumns+` FROM resale_sales
		 WHERE user_id=? AND purchase_id=? ORDER BY sold_at_unix DESC, id DESC LIMIT ?`,
		userID, purchaseID, resaleSaleMaxLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// sales 保存读取到的销售单；初始化为空切片，让「没有销售单」序列化为空数组而不是 null。
	sales := []ResaleSale{}
	for rows.Next() {
		// sale、scanErr 保存当前行及其扫描错误。
		sale, scanErr := scanResaleSale(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		sales = append(sales, sale)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return sales, nil
}

// Get 按用户隔离读取单条销售单；不存在或不属于该用户时返回 ErrNotFound。
func (r *ResaleSales) Get(ctx context.Context, userID, id int64) (*ResaleSale, error) {
	// sale、err 保存查询结果。
	sale, err := scanResaleSale(r.DB.QueryRowContext(ctx,
		`SELECT `+resaleSaleColumns+` FROM resale_sales WHERE id=? AND user_id=?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sale, nil
}

// GetByOrderID 按用户与订单标识读取销售单；该用户尚未登记该订单时返回 ErrNotFound。
// 归属必须在 SQL 内限制：跨用户读取别人的销售单会泄漏成交金额。
// 跨用户重复登记同一订单仍由 uk_resale_sales_order 唯一索引拦截（Create 返回 ErrAlreadyExists）。
func (r *ResaleSales) GetByOrderID(ctx context.Context, userID int64, orderID string) (*ResaleSale, error) {
	// sale、err 保存查询结果。
	sale, err := scanResaleSale(r.DB.QueryRowContext(ctx,
		`SELECT `+resaleSaleColumns+` FROM resale_sales WHERE order_id=? AND user_id=?`, orderID, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sale, nil
}

// Create 写入新销售单并返回主键；order_id 唯一冲突时返回 ErrAlreadyExists，由调用方转成 409。
// 字段校验、金额解析与订单状态白名单都由调用方在写入前完成，本层不解释业务取值。
func (r *ResaleSales) Create(ctx context.Context, sale ResaleSale) (int64, error) {
	return r.CreateTx(ctx, r.DB, sale)
}

// CreateTx 在调用方给定的事务或连接池上写入新销售单并返回主键。
// exec 只能是 *sql.DB 或 *sql.Tx：跨仓储写入必须由 ResaleWriteUnitOfWork 传入事务，
// 让「写销售单 + 改采购单状态」在同一个事务里原子提交，失败时一起回滚。
// order_id 唯一冲突仍返回 ErrAlreadyExists；事务内冲突会让整个事务回滚，不留半条记录。
func (r *ResaleSales) CreateTx(ctx context.Context, exec DBTX, sale ResaleSale) (int64, error) {
	// id、err 保存新记录主键及写入错误。
	id, err := insertReturningID(ctx, exec, r.Dialect,
		`INSERT INTO resale_sales
		 (user_id, purchase_id, order_id, cookie_id, item_id, amount_cents, quantity, order_status, returned,
		  sold_at_unix, created_at_unix, updated_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		sale.UserID, sale.PurchaseID, sale.OrderID, sale.CookieID, sale.ItemID, sale.AmountCents, sale.Quantity,
		sale.OrderStatus, boolToInt(sale.Returned), sale.SoldAtUnix, sale.CreatedAtUnix, sale.UpdatedAtUnix)
	if err != nil {
		// 同一订单重复登记是唯一索引冲突，属于调用方可识别的业务状态而不是数据库故障。
		if isUniqueViolation(err) {
			return 0, ErrAlreadyExists
		}
		return 0, err
	}
	return id, nil
}

// ListCandidates 按上架账号与上架商品读取该采购单可登记的候选订单。
//
// 归属在 SQL 内限制：join cookies 并带 c.user_id 与 o.deleted_at IS NULL，
// 不做「先查归属再读订单」的两步查询，避免两次查询之间归属变化造成越权读取。
// 本方法只读订单事实与账号归属，不读取也不解密任何账号凭证。
// 已登记过销售单的订单仍然返回，由 AlreadyRegistered 标记，前端据此禁用而不是隐藏（隐藏会让使用者以为订单丢了）。
func (r *ResaleSales) ListCandidates(ctx context.Context, userID int64, cookieID, itemID string) ([]ResaleSaleCandidate, error) {
	// rows、err 保存候选订单查询结果与数据库错误。
	// created_at 是时间戳列，不能与文本字面量做 COALESCE（PostgreSQL 会因类型不匹配报错），
	// 因此该列按可空扫描；其余文本列在 SQL 内归一为空串。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT o.order_id, COALESCE(o.cookie_id,''), COALESCE(o.item_id,''), COALESCE(o.amount,''),
		        COALESCE(o.quantity,''), COALESCE(o.order_status,''), COALESCE(o.buyer_id,''),
		        o.created_at, COALESCE(o.paid_at,''),
		        CASE WHEN EXISTS(SELECT 1 FROM resale_sales s WHERE s.order_id=o.order_id) THEN 1 ELSE 0 END
		   FROM orders o
		   JOIN cookies c ON c.id=o.cookie_id
		  WHERE c.user_id=? AND o.deleted_at IS NULL AND o.cookie_id=? AND o.item_id=?
		  ORDER BY o.created_at DESC, o.order_id DESC
		  LIMIT ?`,
		userID, cookieID, itemID, resaleSaleMaxLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// candidates 保存读取到的候选订单；初始化为空切片，让「没有候选」序列化为空数组而不是 null。
	candidates := []ResaleSaleCandidate{}
	for rows.Next() {
		// candidate 保存当前行扫描出的候选订单。
		var candidate ResaleSaleCandidate
		// createdAt 保存可空的订单创建时间原文；驱动对时间戳列可能返回时间类型，因此按可空文本扫描。
		var createdAt sql.NullString
		// alreadyRegistered 保存该订单是否已登记过销售单的 0/1 标记；用 CASE 归一为整数，避免三方言布尔类型分叉。
		var alreadyRegistered int
		// scanErr 保存扫描该行时遇到的列类型错误。
		if scanErr := rows.Scan(&candidate.OrderID, &candidate.CookieID, &candidate.ItemID, &candidate.Amount,
			&candidate.Quantity, &candidate.OrderStatus, &candidate.BuyerID, &createdAt, &candidate.PaidAt,
			&alreadyRegistered); scanErr != nil {
			return nil, scanErr
		}
		candidate.CreatedAt = createdAt.String
		candidate.AlreadyRegistered = alreadyRegistered != 0
		candidates = append(candidates, candidate)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return candidates, nil
}

// GetCandidateOrder 读取单条订单事实，用于登记销售单前核对订单存在、归属与连接键。
//
// 归属在 SQL 内限制：join cookies 并带 c.user_id 与 o.deleted_at IS NULL，
// 订单不存在、已逻辑删除或不属于该用户时一律返回 ErrNotFound，不做「先查归属再读订单」的两步查询。
// 本方法只读订单事实与账号归属，不读取也不解密任何账号凭证。
func (r *ResaleSales) GetCandidateOrder(ctx context.Context, userID int64, orderID string) (*ResaleSaleCandidate, error) {
	// candidate 保存查询到的订单事实。
	var candidate ResaleSaleCandidate
	// createdAt 保存可空的订单创建时间原文；驱动对时间戳列可能返回时间类型，因此按可空文本扫描。
	var createdAt sql.NullString
	// err 保存查询错误。
	err := r.DB.QueryRowContext(ctx,
		`SELECT o.order_id, COALESCE(o.cookie_id,''), COALESCE(o.item_id,''), COALESCE(o.amount,''),
		        COALESCE(o.quantity,''), COALESCE(o.order_status,''), COALESCE(o.buyer_id,''),
		        o.created_at, COALESCE(o.paid_at,'')
		   FROM orders o
		   JOIN cookies c ON c.id=o.cookie_id
		  WHERE c.user_id=? AND o.deleted_at IS NULL AND o.order_id=?`,
		userID, orderID).Scan(&candidate.OrderID, &candidate.CookieID, &candidate.ItemID, &candidate.Amount,
		&candidate.Quantity, &candidate.OrderStatus, &candidate.BuyerID, &createdAt, &candidate.PaidAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	candidate.CreatedAt = createdAt.String
	return &candidate, nil
}

// ListLiquidityElapsedSeconds 返回该用户已售采购单的「上架到售出」耗时明细，供应用层按类目算中位数。
//
// 方法名写明返回单位是秒：本层刻意不做秒到天的除法（MySQL 的 `/` 对整数返回 DECIMAL，
// 会让扫描类型在三方言分叉），天数换算必须复用应用层唯一的向下取整口径。
// 只纳入 listed_at_unix 非 0 的行：上架时间缺失的历史行天数不可信，纳入会让中位数失真。
// 只纳入未退货的成交：退货的成交不代表正常周转。
// 明细读取设硬上限，中位数在应用层计算，避免三方言在中位数实现上分叉。
func (r *ResaleSales) ListLiquidityElapsedSeconds(ctx context.Context, userID int64) ([]ResaleSaleLiquidityRow, error) {
	// rows、err 保存耗时明细查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx,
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
	// liquidityRows 保存读取到的耗时明细；初始化为空切片，让「没有已售数据」序列化为空数组而不是 null。
	liquidityRows := []ResaleSaleLiquidityRow{}
	for rows.Next() {
		// liquidityRow 保存当前行扫描出的耗时明细。
		var liquidityRow ResaleSaleLiquidityRow
		// scanErr 保存扫描该行时遇到的列类型错误。
		if scanErr := rows.Scan(&liquidityRow.Category, &liquidityRow.ElapsedSeconds); scanErr != nil {
			return nil, scanErr
		}
		liquidityRows = append(liquidityRows, liquidityRow)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return liquidityRows, nil
}
