package adapter

import (
	"context"
	"errors"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// ResaleRepository 把采购台账与成本参数数据库仓储适配为应用层端口。
// 本适配器只做模型转换与不存在错误映射，不含任何价格算术。
type ResaleRepository struct {
	// store 提供采购台账与成本参数表访问。
	store *db.Store
}

// NewResaleRepository 创建转卖台账适配器。
func NewResaleRepository(store *db.Store) *ResaleRepository {
	return &ResaleRepository{store: store}
}

// validate 确认依赖已装配。
func (r *ResaleRepository) validate() error {
	if r == nil || r.store == nil || r.store.ResalePurchases == nil || r.store.ResaleCosts == nil {
		return errors.New("转卖台账数据库适配器未初始化")
	}
	return nil
}

// resalePurchaseModel 把数据库采购单转换为应用模型。
func resalePurchaseModel(row db.ResalePurchase) resaleapp.Purchase {
	return resaleapp.Purchase{
		ID: row.ID, UserID: row.UserID, SourceItemID: row.SourceItemID, SourceURL: row.SourceURL,
		Title: row.Title, Category: row.Category, ConditionNote: row.ConditionNote, Accessories: row.Accessories,
		BuyPriceCents: row.BuyPriceCents, BuyShippingCents: row.BuyShippingCents,
		SellShippingCents: row.SellShippingCents, TargetProfitCents: row.TargetProfitCents,
		ExpectedPriceCents: row.ExpectedPriceCents, FloorPriceCents: row.FloorPriceCents,
		Status: row.Status, ListedCookieID: row.ListedCookieID, ListedItemID: row.ListedItemID,
		BoughtAtUnix: row.BoughtAtUnix, ListedAtUnix: row.ListedAtUnix,
		CreatedAtUnix: row.CreatedAtUnix, UpdatedAtUnix: row.UpdatedAtUnix,
	}
}

// resalePurchaseRow 把应用采购单转换为数据库行。
func resalePurchaseRow(purchase resaleapp.Purchase) db.ResalePurchase {
	return db.ResalePurchase{
		ID: purchase.ID, UserID: purchase.UserID, SourceItemID: purchase.SourceItemID, SourceURL: purchase.SourceURL,
		Title: purchase.Title, Category: purchase.Category, ConditionNote: purchase.ConditionNote, Accessories: purchase.Accessories,
		BuyPriceCents: purchase.BuyPriceCents, BuyShippingCents: purchase.BuyShippingCents,
		SellShippingCents: purchase.SellShippingCents, TargetProfitCents: purchase.TargetProfitCents,
		ExpectedPriceCents: purchase.ExpectedPriceCents, FloorPriceCents: purchase.FloorPriceCents,
		Status: purchase.Status, ListedCookieID: purchase.ListedCookieID, ListedItemID: purchase.ListedItemID,
		BoughtAtUnix: purchase.BoughtAtUnix, ListedAtUnix: purchase.ListedAtUnix,
		CreatedAtUnix: purchase.CreatedAtUnix, UpdatedAtUnix: purchase.UpdatedAtUnix,
	}
}

// mapResalePurchaseError 把数据库不存在错误转换为应用层错误。
func mapResalePurchaseError(err error) error {
	if errors.Is(err, db.ErrNotFound) {
		return resaleapp.ErrPurchaseNotFound
	}
	return err
}

// List 返回用户名下的采购单。
func (r *ResaleRepository) List(ctx context.Context, userID int64, status string) ([]resaleapp.Purchase, error) {
	// err 保存 validate 调用的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、err 保存数据库采购单列表。
	rows, err := r.store.ResalePurchases.List(ctx, userID, status)
	if err != nil {
		return nil, err
	}
	// purchases 保存转换后的应用模型。
	purchases := make([]resaleapp.Purchase, 0, len(rows))
	// row 是当前数据库采购单。
	for _, row := range rows {
		purchases = append(purchases, resalePurchaseModel(row))
	}
	return purchases, nil
}

// Get 读取用户名下的单条采购单。
func (r *ResaleRepository) Get(ctx context.Context, userID, id int64) (resaleapp.Purchase, error) {
	// err 保存 validate 调用的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.Purchase{}, err
	}
	// row、err 保存数据库查询结果。
	row, err := r.store.ResalePurchases.Get(ctx, userID, id)
	if err != nil {
		return resaleapp.Purchase{}, mapResalePurchaseError(err)
	}
	return resalePurchaseModel(*row), nil
}

// Create 写入新采购单并返回主键。
func (r *ResaleRepository) Create(ctx context.Context, purchase resaleapp.Purchase) (int64, error) {
	// err 保存 validate 调用的失败原因。
	if err := r.validate(); err != nil {
		return 0, err
	}
	return r.store.ResalePurchases.Create(ctx, resalePurchaseRow(purchase))
}

// Update 覆盖采购单。
func (r *ResaleRepository) Update(ctx context.Context, purchase resaleapp.Purchase) error {
	// err 保存 validate 调用的失败原因。
	if err := r.validate(); err != nil {
		return err
	}
	return mapResalePurchaseError(r.store.ResalePurchases.Update(ctx, resalePurchaseRow(purchase)))
}

// Delete 删除采购单。
func (r *ResaleRepository) Delete(ctx context.Context, userID, id int64) error {
	// err 保存 validate 调用的失败原因。
	if err := r.validate(); err != nil {
		return err
	}
	return mapResalePurchaseError(r.store.ResalePurchases.Delete(ctx, userID, id))
}

// FloorByListedItem 返回指定上架商品的冻结底价；未找到关联采购单时返回应用层 ErrNoFloor。
func (r *ResaleRepository) FloorByListedItem(ctx context.Context, cookieID, itemID string) (int64, error) {
	// err 保存 validate 调用的失败原因。
	if err := r.validate(); err != nil {
		return 0, err
	}
	// floorCents、err 保存数据库查询结果。
	floorCents, err := r.store.ResalePurchases.FloorByListedItem(ctx, cookieID, itemID)
	if errors.Is(err, db.ErrNotFound) {
		return 0, resaleapp.ErrNoFloor
	}
	if err != nil {
		return 0, err
	}
	return floorCents, nil
}

// Get 读取用户成本参数；从未保存过时转换为应用层 ErrCostSettingsNotFound。
func (r *ResaleRepository) GetCostSettings(ctx context.Context, userID int64) (resaleapp.CostSettings, error) {
	// err 保存 validate 调用的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.CostSettings{}, err
	}
	// row、err 保存数据库查询结果。
	row, err := r.store.ResaleCosts.Get(ctx, userID)
	if errors.Is(err, db.ErrNotFound) {
		return resaleapp.CostSettings{}, resaleapp.ErrCostSettingsNotFound
	}
	if err != nil {
		return resaleapp.CostSettings{}, err
	}
	return resaleapp.CostSettings{
		UserID: row.UserID, PlatformFeeBps: row.PlatformFeeBps, ReturnLossBps: row.ReturnLossBps,
		DefaultSellShippingCents: row.DefaultSellShippingCents, DefaultTargetProfitCents: row.DefaultTargetProfitCents,
		PressureDays: row.PressureDays, UpdatedAtUnix: row.UpdatedAtUnix,
	}, nil
}

// UpsertCostSettings 按用户写入或覆盖成本参数。
func (r *ResaleRepository) UpsertCostSettings(ctx context.Context, settings resaleapp.CostSettings) error {
	// err 保存 validate 调用的失败原因。
	if err := r.validate(); err != nil {
		return err
	}
	return r.store.ResaleCosts.Upsert(ctx, db.ResaleCostSettings{
		UserID: settings.UserID, PlatformFeeBps: settings.PlatformFeeBps, ReturnLossBps: settings.ReturnLossBps,
		DefaultSellShippingCents: settings.DefaultSellShippingCents, DefaultTargetProfitCents: settings.DefaultTargetProfitCents,
		PressureDays: settings.PressureDays, UpdatedAtUnix: settings.UpdatedAtUnix,
	})
}

// 编译期确认适配器满足应用层端口。
var (
	_ resaleapp.PurchaseRepository     = (*ResaleRepository)(nil)
	_ resaleapp.CostSettingsRepository = (*ResaleRepository)(nil)
	_ resaleapp.FloorReader            = (*ResaleRepository)(nil)
)
