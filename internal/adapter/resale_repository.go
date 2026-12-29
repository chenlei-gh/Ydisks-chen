package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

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
		BoughtAtUnix: row.BoughtAtUnix, ListedAtUnix: row.ListedAtUnix, CandidateID: row.CandidateID,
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
		BoughtAtUnix: purchase.BoughtAtUnix, ListedAtUnix: purchase.ListedAtUnix, CandidateID: purchase.CandidateID,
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

// encodeResaleKeywordTable 把一张筛选关键词表编码为持久化 JSON 文本。
// 空集合编码为空串而不是 "[]"：应用层空集合就是「不限制」，写空串让历史行与新行形状保持最小。
// label 是面向用户的表名，只用于拼装编码失败原因。
// keywords 是待编码的关键词集合；返回值是可入库的 JSON 文本与编码失败原因。
func encodeResaleKeywordTable(label string, keywords []string) (string, error) {
	if len(keywords) == 0 {
		return "", nil
	}
	// encoded、marshalErr 保存编码结果与编码失败原因。
	encoded, marshalErr := json.Marshal(keywords)
	if marshalErr != nil {
		return "", fmt.Errorf("编码%s失败: %w", label, marshalErr)
	}
	return string(encoded), nil
}

// decodeResaleKeywordTable 把持久化 JSON 文本还原为筛选关键词表。
// 空串表示不限制，直接返回空集合。
// 文本损坏时必须返回错误而不是回退空集合：空集合等于「不限制」，
// 回退会把使用者设好的护栏静默关掉，而使用者不会收到任何提示。错误信息不包含 JSON 正文。
// label 是面向用户的表名；raw 是库里的 JSON 文本；返回值是还原后的关键词集合与解码失败原因。
func decodeResaleKeywordTable(label, raw string) ([]string, error) {
	if raw == "" {
		return []string{}, nil
	}
	// keywords 保存解码出的关键词集合。
	var keywords []string
	// unmarshalErr 保存解码失败原因。
	if unmarshalErr := json.Unmarshal([]byte(raw), &keywords); unmarshalErr != nil {
		return nil, fmt.Errorf("%s已损坏，需重新保存筛选规则: %w", label, unmarshalErr)
	}
	if keywords == nil {
		return []string{}, nil
	}
	return keywords, nil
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

// FindByListedItem 按用户、上架账号与平台商品标识反查仍可能成交的采购单候选，按主键倒序返回全部候选。
// 反查必须带 user 过滤：这是知识库重同步的授权依据，与不带过滤的 FloorByListedItem、ExistsByListedItem 口径不同。
// 转换时只保留主键与成色备注：归属用户与状态在应用层不再需要，而买入价、底价与目标毛利从不进入查询结果，
// 因此本方法不可能把任何经营数值带到应用层。
func (r *ResaleRepository) FindByListedItem(ctx context.Context, userID int64, cookieID, itemID string) ([]resaleapp.ListedPurchase, error) {
	// err 保存 validate 调用的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// refs、queryErr 保存数据库候选引用与查询失败原因；查询失败原样上抛，不能伪装成「没有关联采购单」。
	refs, queryErr := r.store.ResalePurchases.FindByListedItem(ctx, userID, cookieID, itemID)
	if queryErr != nil {
		return nil, queryErr
	}
	// purchases 保存转换后的应用层候选；初始化为空切片，让「没有候选」与「查询失败」在调用方一侧保持可区分。
	purchases := make([]resaleapp.ListedPurchase, 0, len(refs))
	// ref 是当前待转换的数据库采购单引用。
	for _, ref := range refs {
		purchases = append(purchases, resaleapp.ListedPurchase{ID: ref.ID, ConditionNote: ref.ConditionNote})
	}
	return purchases, nil
}

// Get 读取用户成本参数；从未保存过时转换为应用层 ErrCostSettingsNotFound。
// 四张筛选关键词表在本方法解码：任一张损坏都必须报错，
// 否则四层筛选会静默退化成「不限制」，使用者设好的护栏等于被关掉。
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
	// allowedCategories、allowedErr 保存解码后的类目白名单与解码失败原因。
	allowedCategories, allowedErr := decodeResaleKeywordTable("类目白名单", row.AllowedCategoriesJSON)
	if allowedErr != nil {
		return resaleapp.CostSettings{}, allowedErr
	}
	// bannedBrands、bannedErr 保存解码后的品牌黑名单与解码失败原因。
	bannedBrands, bannedErr := decodeResaleKeywordTable("品牌黑名单", row.BannedBrandKeywordsJSON)
	if bannedErr != nil {
		return resaleapp.CostSettings{}, bannedErr
	}
	// requireQualified、qualifiedErr 保存解码后的需资质关键词与解码失败原因。
	requireQualified, qualifiedErr := decodeResaleKeywordTable("需资质关键词", row.RequireQualifiedJSON)
	if qualifiedErr != nil {
		return resaleapp.CostSettings{}, qualifiedErr
	}
	// virtualKeywords、virtualErr 保存解码后的虚拟商品关键词与解码失败原因。
	virtualKeywords, virtualErr := decodeResaleKeywordTable("虚拟商品关键词", row.VirtualKeywordsJSON)
	if virtualErr != nil {
		return resaleapp.CostSettings{}, virtualErr
	}
	return resaleapp.CostSettings{
		UserID: row.UserID, PlatformFeeBps: row.PlatformFeeBps, ReturnLossBps: row.ReturnLossBps,
		DefaultSellShippingCents: row.DefaultSellShippingCents, DefaultTargetProfitCents: row.DefaultTargetProfitCents,
		PressureDays:      row.PressureDays,
		AllowedCategories: allowedCategories, BannedBrandKeywords: bannedBrands,
		RequireQualified: requireQualified, VirtualKeywords: virtualKeywords,
		MaxBuyPriceCents: row.MaxBuyPriceCents, MinProfitCents: row.MinProfitCents,
		UpdatedAtUnix: row.UpdatedAtUnix,
	}, nil
}

// UpsertCostSettings 按用户写入或覆盖成本参数；四张筛选关键词表在本方法编码。
func (r *ResaleRepository) UpsertCostSettings(ctx context.Context, settings resaleapp.CostSettings) error {
	// err 保存 validate 调用的失败原因。
	if err := r.validate(); err != nil {
		return err
	}
	// allowedJSON、allowedErr 保存编码后的类目白名单与编码失败原因。
	allowedJSON, allowedErr := encodeResaleKeywordTable("类目白名单", settings.AllowedCategories)
	if allowedErr != nil {
		return allowedErr
	}
	// bannedJSON、bannedErr 保存编码后的品牌黑名单与编码失败原因。
	bannedJSON, bannedErr := encodeResaleKeywordTable("品牌黑名单", settings.BannedBrandKeywords)
	if bannedErr != nil {
		return bannedErr
	}
	// qualifiedJSON、qualifiedErr 保存编码后的需资质关键词与编码失败原因。
	qualifiedJSON, qualifiedErr := encodeResaleKeywordTable("需资质关键词", settings.RequireQualified)
	if qualifiedErr != nil {
		return qualifiedErr
	}
	// virtualJSON、virtualErr 保存编码后的虚拟商品关键词与编码失败原因。
	virtualJSON, virtualErr := encodeResaleKeywordTable("虚拟商品关键词", settings.VirtualKeywords)
	if virtualErr != nil {
		return virtualErr
	}
	return r.store.ResaleCosts.Upsert(ctx, db.ResaleCostSettings{
		UserID: settings.UserID, PlatformFeeBps: settings.PlatformFeeBps, ReturnLossBps: settings.ReturnLossBps,
		DefaultSellShippingCents: settings.DefaultSellShippingCents, DefaultTargetProfitCents: settings.DefaultTargetProfitCents,
		PressureDays:          settings.PressureDays,
		AllowedCategoriesJSON: allowedJSON, BannedBrandKeywordsJSON: bannedJSON,
		RequireQualifiedJSON: qualifiedJSON, VirtualKeywordsJSON: virtualJSON,
		MaxBuyPriceCents: settings.MaxBuyPriceCents, MinProfitCents: settings.MinProfitCents,
		UpdatedAtUnix: settings.UpdatedAtUnix,
	})
}

// GetListedItemFact 按账号与平台商品标识读取本地在售商品事实，供老商品接入做准入校验。
// ctx 是调用方上下文；cookieID、itemID 定位本地 item_info 里的商品；返回值是应用层窄事实与失败原因。
//
// 在售判定只有一条口径：数据库查询本身带 deleted_at IS NULL 过滤，因此软删（下架）商品一律落 ErrListedItemNotFound。
// 本方法绝不引入任何平台状态来源：接入必须零平台请求，读平台在售状态会把一次本地建单变成一次平台请求。
// 只带回标题、类目与多规格标记三项：商品价格、描述、详情与任何账号凭证都不越过端口边界，
// 接入因此不可能把平台原始快照或凭证带进采购台账。
func (r *ResaleRepository) GetListedItemFact(ctx context.Context, cookieID, itemID string) (resaleapp.ListedItemFact, error) {
	// err 保存 validate 调用的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.ListedItemFact{}, err
	}
	// itemsErr 保存商品表入口缺失的失败原因；既有 validate 只检查转卖两张表，
	// 不检查商品表，因此这里必须单独自检，否则未装配商品仓储时会退化成空指针崩溃。
	if r.store.Items == nil {
		return resaleapp.ListedItemFact{}, errors.New("转卖台账数据库适配器未初始化")
	}
	// row、queryErr 保存本地商品行与查询失败原因。
	row, queryErr := r.store.Items.GetByCookieItem(ctx, cookieID, itemID)
	if queryErr != nil {
		// 商品不存在与已软删在业务上是同一件事：都不能接入，统一收敛到应用层接入哨兵。
		if errors.Is(queryErr, db.ErrNotFound) {
			return resaleapp.ListedItemFact{}, resaleapp.ErrListedItemNotFound
		}
		return resaleapp.ListedItemFact{}, queryErr
	}
	return resaleapp.ListedItemFact{
		Title: row.ItemTitle, Category: row.ItemCategory, IsMultiSpec: row.IsMultiSpec,
	}, nil
}

// 编译期确认适配器满足应用层端口。
var (
	_ resaleapp.PurchaseRepository     = (*ResaleRepository)(nil)
	_ resaleapp.CostSettingsRepository = (*ResaleRepository)(nil)
	_ resaleapp.FloorReader            = (*ResaleRepository)(nil)
	_ resaleapp.ListedPurchaseFinder   = (*ResaleRepository)(nil)
	_ resaleapp.ListedItemCatalog      = (*ResaleRepository)(nil)
)
