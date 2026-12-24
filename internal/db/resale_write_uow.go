package db

import (
	"context"
	"database/sql"
	"errors"
)

// ResaleWriteUnitOfWork 负责销售单、退货记录与采购单状态跨仓储写入的事务边界。
// 它只在 db 层持有 *sql.DB；应用层与基础设施适配器只能通过业务写入方法参与事务，
// 拿不到 *sql.Tx，也拿不到新的裸 *sql.DB。
type ResaleWriteUnitOfWork struct {
	// database 保存创建转卖写入事务的底层连接池，不向 db 包外暴露。
	database *sql.DB
	// sales 保存当前事务可调用的销售单仓储。
	sales *ResaleSales
	// returns 保存当前事务可调用的退货记录仓储。
	returns *ResaleReturns
	// purchases 保存当前事务可调用的采购单仓储。
	purchases *ResalePurchases
}

// ResaleWriteTransaction 表示一次转卖写入事务内允许的窄操作集合。
// transaction 只在 UnitOfWork 回调存活期间有效，回调返回后不得继续持有或并发使用。
type ResaleWriteTransaction struct {
	// transaction 保存实际 SQL 事务；仅由 db 包中的窄写入方法使用。
	transaction *sql.Tx
	// sales 保存销售单写入仓储。
	sales *ResaleSales
	// returns 保存退货记录写入仓储。
	returns *ResaleReturns
	// purchases 保存采购单写入仓储。
	purchases *ResalePurchases
}

// newResaleWriteUnitOfWork 使用同一数据库连接池和三个窄仓储构造转卖写入事务实现。
// database、sales、returns 或 purchases 缺失时仍返回对象，由 WithTransaction 返回明确初始化错误。
func newResaleWriteUnitOfWork(database *sql.DB, sales *ResaleSales, returns *ResaleReturns, purchases *ResalePurchases) *ResaleWriteUnitOfWork {
	return &ResaleWriteUnitOfWork{database: database, sales: sales, returns: returns, purchases: purchases}
}

// WithTransaction 在单个数据库事务中执行 work，并根据其返回值提交或回滚。
// ctx 决定建事务和所有 SQL 操作的取消；work 返回错误、提交失败或依赖未初始化时调用方会收到错误。
func (unit *ResaleWriteUnitOfWork) WithTransaction(ctx context.Context, work func(*ResaleWriteTransaction) error) error {
	if unit == nil || unit.database == nil || unit.sales == nil || unit.returns == nil || unit.purchases == nil {
		return errors.New("转卖写入事务未初始化")
	}
	if work == nil {
		return errors.New("转卖写入事务工作函数不能为空")
	}
	// transaction、beginErr 保存开始 SQL 事务的结果；事务对象不会离开本函数的回调作用域。
	transaction, beginErr := unit.database.BeginTx(ctx, nil)
	if beginErr != nil {
		return beginErr
	}
	// committed 表示提交已完成，defer 仅在失败路径回滚事务。
	committed := false
	defer func() {
		if !committed {
			_ = transaction.Rollback()
		}
	}()
	// writeTransaction 保存本次回调可用的窄销售单/退货/采购单写入能力。
	writeTransaction := &ResaleWriteTransaction{
		transaction: transaction,
		sales:       unit.sales,
		returns:     unit.returns,
		purchases:   unit.purchases,
	}
	// workErr 保存应用写入回调的错误；该错误会使此前所有写入原子回滚。
	if workErr := work(writeTransaction); workErr != nil {
		return workErr
	}
	// commitErr 保存提交数据库事务时的错误；提交失败后 defer 会尽力回滚。
	if commitErr := transaction.Commit(); commitErr != nil {
		return commitErr
	}
	committed = true
	return nil
}

// CreateSale 在当前事务中写入一条销售单并返回主键。
// ctx 用于取消 SQL；同一订单重复登记返回 ErrAlreadyExists，事务随之回滚，不留半条记录。
func (transaction *ResaleWriteTransaction) CreateSale(ctx context.Context, sale ResaleSale) (int64, error) {
	if transaction == nil || transaction.transaction == nil || transaction.sales == nil {
		return 0, errors.New("转卖写入事务未初始化")
	}
	return transaction.sales.CreateTx(ctx, transaction.transaction, sale)
}

// MarkSaleReturned 在当前事务中把指定销售单标记为已发生卖出退货。
// 条件写入带 user_id 与 purchase_id 双重归属；记录不存在或不属于该用户时返回 ErrNotFound，不得静默成功。
// 只更新 returned 与 updated_at_unix 两列：成交金额与成交时间是历史事实，退货不得改写。
func (transaction *ResaleWriteTransaction) MarkSaleReturned(ctx context.Context, userID, purchaseID, saleID int64, updatedAtUnix int64) error {
	if transaction == nil || transaction.transaction == nil || transaction.sales == nil {
		return errors.New("转卖写入事务未初始化")
	}
	// result、err 保存条件更新结果。
	result, err := transaction.transaction.ExecContext(ctx,
		`UPDATE resale_sales SET returned=1, updated_at_unix=?
		 WHERE id=? AND user_id=? AND purchase_id=?`,
		updatedAtUnix, saleID, userID, purchaseID)
	if err != nil {
		return err
	}
	// affected 保存匹配守卫条件的行数；MySQL 连接已启用 clientFoundRows，三种方言均按匹配行计数。
	if affected, affectedErr := result.RowsAffected(); affectedErr != nil {
		return affectedErr
	} else if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// CreateReturn 在当前事务中写入一条退货记录并返回主键。
// ctx 用于取消 SQL；字段校验与取值合法性由调用方在写入前完成。
func (transaction *ResaleWriteTransaction) CreateReturn(ctx context.Context, record ResaleReturn) (int64, error) {
	if transaction == nil || transaction.transaction == nil || transaction.returns == nil {
		return 0, errors.New("转卖写入事务未初始化")
	}
	return transaction.returns.CreateTx(ctx, transaction.transaction, record)
}

// UpdatePurchaseStatus 在当前事务中只更新采购单状态与更新时间。
// 条件写入带 user_id 归属；记录不存在或不属于该用户时返回 ErrNotFound，不得静默成功。
// 刻意不使用全字段 Update：全字段写入会重算并覆盖冻结底价，也容易丢上架时间，
// 状态流转只需要改状态，不允许顺带改写任何金额或时间事实。
func (transaction *ResaleWriteTransaction) UpdatePurchaseStatus(ctx context.Context, userID, purchaseID int64, status string, updatedAtUnix int64) error {
	if transaction == nil || transaction.transaction == nil || transaction.purchases == nil {
		return errors.New("转卖写入事务未初始化")
	}
	// result、err 保存条件更新结果。
	result, err := transaction.transaction.ExecContext(ctx,
		`UPDATE resale_purchases SET status=?, updated_at_unix=? WHERE id=? AND user_id=?`,
		status, updatedAtUnix, purchaseID, userID)
	if err != nil {
		return err
	}
	// affected 保存匹配守卫条件的行数；MySQL 连接已启用 clientFoundRows，三种方言均按匹配行计数。
	if affected, affectedErr := result.RowsAffected(); affectedErr != nil {
		return affectedErr
	} else if affected == 0 {
		return ErrNotFound
	}
	return nil
}
