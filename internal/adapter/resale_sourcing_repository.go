package adapter

import (
	"context"
	"errors"
	"log/slog"

	sourcingapp "xianyu-go/internal/application/sourcing"
	"xianyu-go/internal/db"
)

// 编译期断言：确保适配器完整实现应用层定义的四个最小窄接口。
var (
	_ sourcingapp.SourcingRepository  = (*ResaleSourcingRepository)(nil)
	_ sourcingapp.DropshipRepository  = (*ResaleSourcingRepository)(nil)
	_ sourcingapp.AccountOwnerChecker = (*ResaleSourcingRepository)(nil)
	_ sourcingapp.DetailAccessAuditor = (*ResaleSourcingRepository)(nil)
)

// ResaleSourcingRepository 桥接多货源与厂家直发应用服务到底层 db.Store。
type ResaleSourcingRepository struct {
	// store 提供 ResaleSourcing、ResaleDropship 与 Cookies 仓储。
	store *db.Store
	// logger 用于写入不含收件人明文的详情查看审计日志。
	logger *slog.Logger
}

// NewResaleSourcingRepository 创建货源与直发适配器；d 或底层仓储为空时返回 nil。
func (d *ResaleDependencies) NewResaleSourcingRepository(logger *slog.Logger) *ResaleSourcingRepository {
	if d == nil || d.store == nil || d.store.ResaleSourcing == nil || d.store.ResaleDropship == nil {
		return nil
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &ResaleSourcingRepository{store: d.store, logger: logger}
}

// mapSourcingDBError 将数据库哨兵错误映射为应用层语义错误。
func mapSourcingDBError(err error) error {
	if errors.Is(err, db.ErrNotFound) {
		return sourcingapp.ErrNotFound
	}
	if errors.Is(err, db.ErrSourcingConflict) {
		return sourcingapp.ErrConflict
	}
	return err
}

// toAppOffer 把持久化货源模型转换为应用层货源视图。
func toAppOffer(row db.ResaleSourceOffer) sourcingapp.Offer {
	return sourcingapp.Offer{
		ID:            row.ID,
		UserID:        row.UserID,
		Platform:      row.Platform,
		SourceItemID:  row.SourceItemID,
		Title:         row.Title,
		SourceURL:     row.SourceURL,
		CostCents:     row.CostCents,
		ShippingCents: row.ShippingCents,
		MOQ:           row.MOQ,
		SKUs:          sourcingapp.DecodeStringListJSON(row.SKUJSON),
		ImageIDs:      sourcingapp.DecodeStringListJSON(row.ImageIDsJSON),
		ImportMode:    row.ImportMode,
		RiskFlags:     sourcingapp.DecodeStringListJSON(row.RiskFlagsJSON),
		Status:        row.Status,
		Notes:         row.Notes,
		CreatedAtUnix: row.CreatedAtUnix,
		UpdatedAtUnix: row.UpdatedAtUnix,
	}
}

// toDBOffer 把应用层货源视图转换为持久化模型。
func toDBOffer(offer sourcingapp.Offer) db.ResaleSourceOffer {
	return db.ResaleSourceOffer{
		ID:            offer.ID,
		UserID:        offer.UserID,
		Platform:      offer.Platform,
		SourceItemID:  offer.SourceItemID,
		Title:         offer.Title,
		SourceURL:     offer.SourceURL,
		CostCents:     offer.CostCents,
		ShippingCents: offer.ShippingCents,
		MOQ:           offer.MOQ,
		SKUJSON:       sourcingapp.EncodeStringListJSON(offer.SKUs),
		ImageIDsJSON:  sourcingapp.EncodeStringListJSON(offer.ImageIDs),
		ImportMode:    offer.ImportMode,
		RiskFlagsJSON: sourcingapp.EncodeStringListJSON(offer.RiskFlags),
		Status:        offer.Status,
		Notes:         offer.Notes,
		CreatedAtUnix: offer.CreatedAtUnix,
		UpdatedAtUnix: offer.UpdatedAtUnix,
	}
}

// toAppListing 把数据库直发映射转换为应用层模型。
func toAppListing(row db.ResaleDropshipListing) sourcingapp.DropshipListing {
	return sourcingapp.DropshipListing(row)
}

// toAppTask 把数据库直发任务转换为应用层模型。
func toAppTask(row db.ResaleDropshipTask) sourcingapp.DropshipTask {
	return sourcingapp.DropshipTask(row)
}

// toAppTaskWithOrder 把联查结果转换为应用层完整视图。
func toAppTaskWithOrder(row db.ResaleDropshipTaskWithOrder) sourcingapp.DropshipTaskWithOrder {
	return sourcingapp.DropshipTaskWithOrder{
		Task:          toAppTask(row.Task),
		OrderStatus:   row.OrderStatus,
		ReceiverName:  row.ReceiverName,
		ReceiverPhone: row.ReceiverPhone,
		ReceiverAddr:  row.ReceiverAddr,
		ReceiverCity:  row.ReceiverCity,
		TrackingNo:    row.TrackingNo,
		Carrier:       row.Carrier,
	}
}

// CreateOffer 新增货源商品。
func (r *ResaleSourcingRepository) CreateOffer(ctx context.Context, offer sourcingapp.Offer) (sourcingapp.Offer, error) {
	// saved、err 保存落库记录与错误。
	saved, err := r.store.ResaleSourcing.CreateOffer(ctx, toDBOffer(offer))
	if err != nil {
		return sourcingapp.Offer{}, mapSourcingDBError(err)
	}
	return toAppOffer(*saved), nil
}

// GetOffer 按用户隔离查询单条货源商品。
func (r *ResaleSourcingRepository) GetOffer(ctx context.Context, userID, offerID int64) (sourcingapp.Offer, error) {
	// row、err 保存查询结果与错误。
	row, err := r.store.ResaleSourcing.GetOffer(ctx, userID, offerID)
	if err != nil {
		return sourcingapp.Offer{}, mapSourcingDBError(err)
	}
	return toAppOffer(*row), nil
}

// ListOffers 按用户查询货源商品列表。
func (r *ResaleSourcingRepository) ListOffers(ctx context.Context, userID int64, platform, status string, limit int) ([]sourcingapp.Offer, error) {
	// rows、err 保存查询列表与错误。
	rows, err := r.store.ResaleSourcing.ListOffers(ctx, userID, platform, status, limit)
	if err != nil {
		return nil, mapSourcingDBError(err)
	}
	// out 保存转换后的非 nil 列表。
	out := make([]sourcingapp.Offer, 0, len(rows))
	// row 是当前遍历到的持久化记录行。
	for _, row := range rows {
		out = append(out, toAppOffer(row))
	}
	return out, nil
}

// UpdateOffer 按用户隔离更新货源商品。
func (r *ResaleSourcingRepository) UpdateOffer(ctx context.Context, offer sourcingapp.Offer) (sourcingapp.Offer, error) {
	// updated、err 保存更新结果与错误。
	updated, err := r.store.ResaleSourcing.UpdateOffer(ctx, toDBOffer(offer))
	if err != nil {
		return sourcingapp.Offer{}, mapSourcingDBError(err)
	}
	return toAppOffer(*updated), nil
}

// UpsertDropshipListing 幂等写入直发商品映射。
func (r *ResaleSourcingRepository) UpsertDropshipListing(ctx context.Context, listing sourcingapp.DropshipListing) (sourcingapp.DropshipListing, error) {
	// saved、err 保存写入结果与错误。
	saved, err := r.store.ResaleSourcing.UpsertDropshipListing(ctx, db.ResaleDropshipListing(listing))
	if err != nil {
		return sourcingapp.DropshipListing{}, mapSourcingDBError(err)
	}
	return toAppListing(*saved), nil
}

// ListDropshipListings 按用户列出直发商品映射。
func (r *ResaleSourcingRepository) ListDropshipListings(ctx context.Context, userID, offerID int64, limit int) ([]sourcingapp.DropshipListing, error) {
	// rows、err 保存查询列表与错误。
	rows, err := r.store.ResaleSourcing.ListDropshipListings(ctx, userID, offerID, limit)
	if err != nil {
		return nil, mapSourcingDBError(err)
	}
	// out 保存转换后的非 nil 列表。
	out := make([]sourcingapp.DropshipListing, 0, len(rows))
	// row 是当前遍历到的持久化记录行。
	for _, row := range rows {
		out = append(out, toAppListing(row))
	}
	return out, nil
}

// ListPendingShipOrdersForUser 查询符合入队条件的 pending_ship 订单候选。
func (r *ResaleSourcingRepository) ListPendingShipOrdersForUser(ctx context.Context, userID int64, limit int) ([]sourcingapp.DropshipTask, error) {
	// rows、err 保存候选订单列表与错误。
	rows, err := r.store.ResaleDropship.ListPendingShipOrdersForUser(ctx, userID, limit)
	if err != nil {
		return nil, mapSourcingDBError(err)
	}
	// out 保存转换后的候选任务切片。
	out := make([]sourcingapp.DropshipTask, 0, len(rows))
	// row 是当前遍历到的持久化记录行。
	for _, row := range rows {
		out = append(out, toAppTask(row))
	}
	return out, nil
}

// CreateTaskIdempotent 按 order_id 幂等新建直发待采购任务。
func (r *ResaleSourcingRepository) CreateTaskIdempotent(ctx context.Context, task sourcingapp.DropshipTask) (sourcingapp.DropshipTask, bool, error) {
	// saved、created、err 保存幂等插入结果。
	saved, created, err := r.store.ResaleDropship.CreateTaskIdempotent(ctx, db.ResaleDropshipTask(task))
	if err != nil {
		return sourcingapp.DropshipTask{}, false, mapSourcingDBError(err)
	}
	return toAppTask(*saved), created, nil
}

// ListTasksWithOrder 按用户列出直发任务及其关联订单只读字段。
func (r *ResaleSourcingRepository) ListTasksWithOrder(ctx context.Context, userID int64, status string, limit int) ([]sourcingapp.DropshipTaskWithOrder, error) {
	// rows、err 保存联查结果与错误。
	rows, err := r.store.ResaleDropship.ListTasksWithOrder(ctx, userID, status, limit)
	if err != nil {
		return nil, mapSourcingDBError(err)
	}
	// out 保存转换后的非 nil 切片。
	out := make([]sourcingapp.DropshipTaskWithOrder, 0, len(rows))
	// row 是当前遍历到的持久化记录行。
	for _, row := range rows {
		out = append(out, toAppTaskWithOrder(row))
	}
	return out, nil
}

// GetTaskWithOrder 按用户隔离读取单个直发任务及其关联订单只读字段。
func (r *ResaleSourcingRepository) GetTaskWithOrder(ctx context.Context, userID, taskID int64) (sourcingapp.DropshipTaskWithOrder, error) {
	// row、err 保存联查结果与错误。
	row, err := r.store.ResaleDropship.GetTaskWithOrder(ctx, userID, taskID, "")
	if err != nil {
		return sourcingapp.DropshipTaskWithOrder{}, mapSourcingDBError(err)
	}
	return toAppTaskWithOrder(*row), nil
}

// UpdateTaskStatus 按预期旧状态原子更新直发任务状态。
func (r *ResaleSourcingRepository) UpdateTaskStatus(ctx context.Context, userID, taskID int64, expectedStatus, newStatus, upstreamOrderID, reviewReason string, updatedAtUnix int64) (sourcingapp.DropshipTaskWithOrder, error) {
	// updated、err 保存条件更新结果与错误。
	updated, err := r.store.ResaleDropship.UpdateTaskStatus(ctx, userID, taskID, expectedStatus, newStatus, upstreamOrderID, reviewReason, updatedAtUnix)
	if err != nil {
		return sourcingapp.DropshipTaskWithOrder{}, mapSourcingDBError(err)
	}
	return toAppTaskWithOrder(*updated), nil
}

// OwnsAccount 以非敏感身份查询确认账号是否归属该用户，不读取或解密 Cookie。
func (r *ResaleSourcingRepository) OwnsAccount(ctx context.Context, userID int64, cookieID string) (bool, error) {
	if r == nil || r.store == nil || r.store.Cookies == nil {
		return false, nil
	}
	// ownerID、err 保存只读账号归属身份。
	ownerID, err := r.store.Cookies.GetOwnerID(ctx, cookieID)
	if errors.Is(err, db.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return ownerID == userID, nil
}

// RecordDropshipDetailView 记录不含收件人姓名、手机号和详细地址的详情查看审计日志。
func (r *ResaleSourcingRepository) RecordDropshipDetailView(_ context.Context, userID, taskID int64, orderID string) {
	if r == nil || r.logger == nil {
		return
	}
	r.logger.Info("审计: 查看直发任务收件详情",
		"user_id", userID,
		"task_id", taskID,
		"order_id", orderID,
	)
}
