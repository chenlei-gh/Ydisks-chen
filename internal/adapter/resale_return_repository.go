package adapter

import (
	"context"
	"errors"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// ResaleReturnRepository 把退货对账数据库仓储适配为应用层 ReturnRepository 端口。
// 本适配器只做模型转换与不存在错误映射，不提供更新与删除方法：
// 退货是追加式事实记录，覆盖或删除会让毛利核算读到被改写的历史。
type ResaleReturnRepository struct {
	// store 提供退货对账表访问，不向应用层或传输层暴露。
	store *db.Store
}

// NewResaleReturnRepository 创建退货对账适配器。
// store 缺失时仍会构造成功，由 validate 在每个方法入口拒绝，避免半构造对象被误用。
func NewResaleReturnRepository(store *db.Store) *ResaleReturnRepository {
	return &ResaleReturnRepository{store: store}
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
func (r *ResaleReturnRepository) validate() error {
	if r == nil || r.store == nil || r.store.ResaleReturns == nil {
		return errors.New("退货对账数据库适配器未初始化")
	}
	return nil
}

// resaleReturnModel 把数据库退货记录转换为应用退货模型。
// 金额单位保持为分：实际损失由使用者填写，本适配器原样透传，不重算也不覆盖。
// row 是数据库退货记录行；返回值是应用退货模型。
func resaleReturnModel(row db.ResaleReturn) resaleapp.Return {
	return resaleapp.Return{
		ID:              row.ID,
		UserID:          row.UserID,
		PurchaseID:      row.PurchaseID,
		SaleID:          row.SaleID,
		Kind:            row.Kind,
		Responsibility:  row.Responsibility,
		RefundCents:     row.RefundCents,
		ActualLossCents: row.ActualLossCents,
		Note:            row.Note,
		OccurredAtUnix:  row.OccurredAtUnix,
		CreatedAtUnix:   row.CreatedAtUnix,
	}
}

// resaleReturnRow 把应用退货记录转换为数据库行；取值合法性由应用层校验，本适配器原样透传。
// record 是应用退货记录；返回值是可直接入库的数据库退货记录行。
func resaleReturnRow(record resaleapp.Return) db.ResaleReturn {
	return db.ResaleReturn{
		ID:              record.ID,
		UserID:          record.UserID,
		PurchaseID:      record.PurchaseID,
		SaleID:          record.SaleID,
		Kind:            record.Kind,
		Responsibility:  record.Responsibility,
		RefundCents:     record.RefundCents,
		ActualLossCents: record.ActualLossCents,
		Note:            record.Note,
		OccurredAtUnix:  record.OccurredAtUnix,
		CreatedAtUnix:   record.CreatedAtUnix,
	}
}

// mapResaleReturnError 把数据库不存在错误转换为应用层退货记录不存在；其余错误原样返回。
// 连接失败等基础设施错误不能被误映射成「没有退货记录」，否则毛利看板会把读取故障当成零损失。
func mapResaleReturnError(err error) error {
	if errors.Is(err, db.ErrNotFound) {
		return resaleapp.ErrReturnNotFound
	}
	return err
}

// ListByPurchase 按发生时间倒序返回该采购单名下的全部退货记录；归属由 db 层按用户与采购单双重限制。
func (r *ResaleReturnRepository) ListByPurchase(ctx context.Context, userID, purchaseID int64) ([]resaleapp.Return, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、queryErr 保存数据库退货记录查询结果与失败原因。
	rows, queryErr := r.store.ResaleReturns.ListByPurchase(ctx, userID, purchaseID)
	if queryErr != nil {
		return nil, queryErr
	}
	// records 保存转换后的应用退货记录；初始化为空切片，让「没有退货」序列化为空数组而不是 null。
	records := make([]resaleapp.Return, 0, len(rows))
	// row 是当前待转换的数据库退货记录。
	for _, row := range rows {
		records = append(records, resaleReturnModel(row))
	}
	return records, nil
}

// ListByUser 按发生时间倒序返回该用户名下的全部退货记录，供毛利看板按采购单聚合实际损失。
// 本方法只出明细，聚合与算术全部在应用层完成，避免 SQL 与 Go 出现两套毛利口径。
func (r *ResaleReturnRepository) ListByUser(ctx context.Context, userID int64) ([]resaleapp.Return, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、queryErr 保存数据库退货记录查询结果与失败原因。
	rows, queryErr := r.store.ResaleReturns.ListByUser(ctx, userID)
	if queryErr != nil {
		return nil, queryErr
	}
	// records 保存转换后的应用退货记录；初始化为空切片，让「没有退货」序列化为空数组而不是 null。
	records := make([]resaleapp.Return, 0, len(rows))
	// row 是当前待转换的数据库退货记录。
	for _, row := range rows {
		records = append(records, resaleReturnModel(row))
	}
	return records, nil
}

// Get 读取用户名下的单条退货记录；不存在或不属于该用户时返回应用层退货记录不存在。
func (r *ResaleReturnRepository) Get(ctx context.Context, userID, id int64) (resaleapp.Return, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.Return{}, err
	}
	// row、queryErr 保存数据库退货记录与读取失败原因。
	row, queryErr := r.store.ResaleReturns.Get(ctx, userID, id)
	if queryErr != nil {
		return resaleapp.Return{}, mapResaleReturnError(queryErr)
	}
	return resaleReturnModel(*row), nil
}

// 编译期确认适配器满足应用层退货对账读取端口。
var _ resaleapp.ReturnRepository = (*ResaleReturnRepository)(nil)
