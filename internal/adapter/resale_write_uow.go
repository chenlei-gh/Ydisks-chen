package adapter

import (
	"context"
	"errors"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// ResaleWriteUnitOfWork 把数据库转卖写入事务适配为应用层 ResaleUnitOfWork 端口。
//
// 本适配器是应用层与数据库事务之间的唯一边界：应用层只看到 ResaleWriter 窄接口，
// 拿不到 *sql.Tx，也拿不到新的裸 *sql.DB；事务对象只在回调存活期间有效，回调返回后不得继续持有或并发使用。
type ResaleWriteUnitOfWork struct {
	// store 提供转卖跨仓储写入的事务入口，不向应用层或传输层暴露。
	store *db.Store
}

// NewResaleWriteUnitOfWork 创建转卖写入事务适配器。
// store 缺失时仍会构造成功，由 WithTransaction 在入口拒绝，避免半构造对象被误用。
func NewResaleWriteUnitOfWork(store *db.Store) *ResaleWriteUnitOfWork {
	return &ResaleWriteUnitOfWork{store: store}
}

// WithTransaction 在单个数据库事务中执行 work，并负责提交或回滚；work 返回错误时全部写入原子回滚。
// 本方法必须把数据库事务包装成应用层窄写入接口再回调：应用层只依赖 ResaleWriter，不感知任何数据库类型。
func (unit *ResaleWriteUnitOfWork) WithTransaction(ctx context.Context, work func(resaleapp.ResaleWriter) error) error {
	if unit == nil || unit.store == nil || unit.store.ResaleWrites == nil {
		return errors.New("转卖写入 Unit of Work 未初始化")
	}
	if work == nil {
		return errors.New("转卖写入事务工作函数不能为空")
	}
	// workErr 保存事务内工作函数的失败原因；该错误会让此前所有写入原子回滚。
	return unit.store.ResaleWrites.WithTransaction(ctx, func(transaction *db.ResaleWriteTransaction) error {
		// writer 是把当前事务包装成应用层窄写入接口的适配器；它不暴露任何可执行任意 SQL 的能力。
		writer := resaleTransactionWriter{transaction: transaction}
		return work(writer)
	})
}

// resaleTransactionWriter 把一次数据库转卖写入事务适配为应用层 ResaleWriter。
// 该类型只在 WithTransaction 的回调内存活：回调返回后事务已提交或回滚，继续使用只会得到确定性错误。
type resaleTransactionWriter struct {
	// transaction 保存当前事务内的销售单、退货记录与采购单状态窄写入能力。
	transaction *db.ResaleWriteTransaction
}

// mapResaleWriteError 把事务内写入的数据库错误转换为应用层错误；其余错误原样返回。
// notFound 是当前写入方法语义对应的应用层不存在哨兵：
// 条件写入命中 0 行说明记录不存在或不属于该用户，必须按端口语义转成对应哨兵而不是静默成功。
// 唯一冲突只可能来自销售单的订单标识唯一索引，对应应用层「同一订单已登记过销售单」；
// 该映射不会把连接失败等基础设施错误误判成业务冲突。
// err 是数据库写入错误；notFound 是该方法对应的应用层不存在哨兵；返回值是应用层错误。
func mapResaleWriteError(err error, notFound error) error {
	if errors.Is(err, db.ErrNotFound) {
		return notFound
	}
	if errors.Is(err, db.ErrAlreadyExists) {
		return resaleapp.ErrSaleAlreadyExists
	}
	return err
}

// CreateSale 在当前事务中写入一条销售单并返回主键；同一订单重复登记返回应用层销售单已存在。
func (w resaleTransactionWriter) CreateSale(ctx context.Context, sale resaleapp.Sale) (int64, error) {
	// id、createErr 保存新销售单主键与写入失败原因；唯一冲突由订单标识唯一索引拦截后转成应用层冲突。
	id, createErr := w.transaction.CreateSale(ctx, resaleSaleRow(sale))
	if createErr != nil {
		return 0, mapResaleWriteError(createErr, resaleapp.ErrSaleNotFound)
	}
	return id, nil
}

// MarkSaleReturned 在当前事务中把指定销售单标记为已发生卖出退货。
// 条件写入带用户与采购单双重归属；记录不存在或不属于该用户时返回应用层销售单不存在。
func (w resaleTransactionWriter) MarkSaleReturned(ctx context.Context, userID, purchaseID, saleID int64, updatedAtUnix int64) error {
	// markErr 保存条件写入的失败原因；命中 0 行必须转成销售单不存在，不得静默成功。
	markErr := w.transaction.MarkSaleReturned(ctx, userID, purchaseID, saleID, updatedAtUnix)
	return mapResaleWriteError(markErr, resaleapp.ErrSaleNotFound)
}

// CreateReturn 在当前事务中写入一条退货记录并返回主键；字段校验与取值合法性由应用层在写入前完成。
func (w resaleTransactionWriter) CreateReturn(ctx context.Context, record resaleapp.Return) (int64, error) {
	// id、createErr 保存新退货记录主键与写入失败原因。
	id, createErr := w.transaction.CreateReturn(ctx, resaleReturnRow(record))
	if createErr != nil {
		return 0, createErr
	}
	return id, nil
}

// UpdatePurchaseStatus 在当前事务中只更新采购单状态与更新时间；记录不存在或不属于该用户时返回应用层采购单不存在。
func (w resaleTransactionWriter) UpdatePurchaseStatus(ctx context.Context, userID, purchaseID int64, status string, updatedAtUnix int64) error {
	// statusErr 保存条件写入的失败原因；命中 0 行必须转成采购单不存在，不得静默成功。
	statusErr := w.transaction.UpdatePurchaseStatus(ctx, userID, purchaseID, status, updatedAtUnix)
	return mapResaleWriteError(statusErr, resaleapp.ErrPurchaseNotFound)
}

// 编译期确认适配器与事务内写入器分别满足应用层事务端口与窄写入端口。
var (
	_ resaleapp.ResaleUnitOfWork = (*ResaleWriteUnitOfWork)(nil)
	_ resaleapp.ResaleWriter     = resaleTransactionWriter{}
)
