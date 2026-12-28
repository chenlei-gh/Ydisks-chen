package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// ResalePurchase 对应 resale_purchases，记录使用者自己付款买入的每一件货。
// 金额列一律以「分」为单位的整数保存；本层不做任何算术，只原样读写。
type ResalePurchase struct {
	// ID 是采购单主键，新建前为 0。
	ID int64
	// UserID 是采购单所属用户；买入是人工行为，因此按用户归属而不是按账号归属。
	UserID int64
	// SourceItemID 是原卖家商品标识，闲鱼商品 ID 可能为空串表示无法获取。
	SourceItemID string
	// SourceURL 是原商品链接，仅作为人工核对依据，不参与任何自动化流程。
	SourceURL string
	// Title 是买入时记录的商品标题。
	Title string
	// Category 是类目文本，供后续按类目统计毛利使用。
	Category string
	// ConditionNote 是成色备注，例如「屏幕无划痕，电池健康度 87%」。
	ConditionNote string
	// Accessories 是配件清单文本，例如「原装充电器、包装盒」。
	Accessories string
	// BuyPriceCents 是买入价，单位为分，不含运费。
	BuyPriceCents int64
	// BuyShippingCents 是买入运费，单位为分。
	BuyShippingCents int64
	// SellShippingCents 是卖出运费，单位为分；0 表示沿用成本参数里的默认值。
	SellShippingCents int64
	// TargetProfitCents 是目标毛利，单位为分；0 表示沿用成本参数里的默认值。
	TargetProfitCents int64
	// ExpectedPriceCents 是预期售价，单位为分；0 表示尚未校准。
	ExpectedPriceCents int64
	// FloorPriceCents 是入库时按底价公式算好并冻结的最低售价，单位为分；议价不得跌破它。
	FloorPriceCents int64
	// Status 是采购单状态，取值见 resalePurchaseStatuses。
	Status string
	// ListedCookieID 是上架账号标识，未上架时为空串。
	ListedCookieID string
	// ListedItemID 是上架后的平台商品标识，未上架时为空串；AI 议价靠它反查底价。
	ListedItemID string
	// BoughtAtUnix 是买入时间（Unix 秒），0 表示未填写。
	BoughtAtUnix int64
	// ListedAtUnix 是实际成功上架的时间（Unix 秒），由上架草稿发布成功时回写；0 表示未上架或迁移前上架的历史行。
	// 压货天数必须从上架算起而不是从创建时间算起：本列是唯一权威起点，0 一律不计入压货。
	ListedAtUnix int64
	// CandidateID 是来源候选主键；0 表示无关联（手工建立或迁移前的历史行）。
	// 本列不接受请求传入：只能由「候选 → 采购」闭环写入，编辑采购单时必须从已存在记录继承，
	// 否则一次普通编辑就会静默丢掉筛选来源，第四批的复盘口径会失真。
	// 不建外键：0 不是合法外键值，而候选可被删除、采购单是已成交的财务事实，不得因删候选而级联受影响。
	CandidateID int64
	// CreatedAtUnix 是记录创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// ResaleCostSettings 对应 resale_cost_settings，每个用户一行。
// 比例列以「万分比」整数保存，避免浮点入库漂移。
type ResaleCostSettings struct {
	// UserID 是参数所属用户，同时是主键。
	UserID int64
	// PlatformFeeBps 是平台服务费率，单位为万分比（100 表示 1%）。
	PlatformFeeBps int
	// ReturnLossBps 是退货损耗率，单位为万分比（100 表示 1%）。
	ReturnLossBps int
	// DefaultSellShippingCents 是默认卖出运费，单位为分。
	DefaultSellShippingCents int64
	// DefaultTargetProfitCents 是默认目标毛利，单位为分。
	DefaultTargetProfitCents int64
	// PressureDays 是压货天数阈值，超过则给出降价建议；0 表示不提醒。
	// 该阈值只用于提示，本仓库没有任何自动改价能力，也不调用任何改价接口。
	PressureDays int
	// AllowedCategoriesJSON 是类目白名单的 JSON 数组文本；空串表示不限制。
	// 本层只原样读写文本，JSON 编解码与损坏报错在 adapter 层完成。
	AllowedCategoriesJSON string
	// BannedBrandKeywordsJSON 是品牌黑名单关键词的 JSON 数组文本；空串表示不限制。
	// 关键词按子串包含匹配，匹配语义由应用层 screening.go 负责。
	BannedBrandKeywordsJSON string
	// RequireQualifiedJSON 是「必须含资质词」的 JSON 数组文本；空串表示不限制。
	RequireQualifiedJSON string
	// VirtualKeywordsJSON 是虚拟商品关键词的 JSON 数组文本；空串表示不限制。
	// 命中即视为虚拟商品，与本仓库「转卖只做实物」的定位相反，必须能拦住。
	VirtualKeywordsJSON string
	// MaxBuyPriceCents 是买入价上限，单位为分；0 表示不限制。
	MaxBuyPriceCents int64
	// MinProfitCents 是最低毛利，单位为分；0 表示只用默认目标毛利，不额外抬高最高可出价。
	MinProfitCents int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// ResalePurchases 是采购台账的数据库访问入口。
type ResalePurchases struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言，用于获取自增主键。
	Dialect Dialect
}

// resalePurchaseColumns 是读取采购单时统一使用的列清单。
// 列顺序必须与 scanResalePurchase、Create 与 Update 的参数顺序完全一致，改动时四处同步。
const resalePurchaseColumns = `id,user_id,source_item_id,source_url,title,category,condition_note,accessories,` +
	`buy_price_cents,buy_shipping_cents,sell_shipping_cents,target_profit_cents,expected_price_cents,floor_price_cents,` +
	`status,listed_cookie_id,listed_item_id,bought_at_unix,listed_at_unix,candidate_id,created_at_unix,updated_at_unix`

// scanResalePurchase 把一行查询结果读入采购单模型。
func scanResalePurchase(scanner interface{ Scan(...any) error }) (ResalePurchase, error) {
	// purchase 保存当前扫描出的采购单。
	var purchase ResalePurchase
	// err 保存扫描错误。
	err := scanner.Scan(&purchase.ID, &purchase.UserID, &purchase.SourceItemID, &purchase.SourceURL, &purchase.Title,
		&purchase.Category, &purchase.ConditionNote, &purchase.Accessories,
		&purchase.BuyPriceCents, &purchase.BuyShippingCents, &purchase.SellShippingCents, &purchase.TargetProfitCents,
		&purchase.ExpectedPriceCents, &purchase.FloorPriceCents,
		&purchase.Status, &purchase.ListedCookieID, &purchase.ListedItemID,
		&purchase.BoughtAtUnix, &purchase.ListedAtUnix, &purchase.CandidateID, &purchase.CreatedAtUnix, &purchase.UpdatedAtUnix)
	return purchase, err
}

// List 返回用户名下的采购单；status 非空时只返回该状态，按买入时间倒序。
func (r *ResalePurchases) List(ctx context.Context, userID int64, status string) ([]ResalePurchase, error) {
	// query 是按状态可选过滤的列表查询；参数按追加顺序绑定。
	query := `SELECT ` + resalePurchaseColumns + ` FROM resale_purchases WHERE user_id=?`
	// args 保存按顺序绑定的查询参数。
	args := []any{userID}
	if status != "" {
		query += ` AND status=?`
		args = append(args, status)
	}
	query += ` ORDER BY bought_at_unix DESC, id DESC`
	// rows、err 保存列表查询结果。
	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// purchases 保存读取到的采购单。
	purchases := []ResalePurchase{}
	for rows.Next() {
		// purchase、scanErr 保存当前行及其扫描错误。
		purchase, scanErr := scanResalePurchase(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		purchases = append(purchases, purchase)
	}
	return purchases, rows.Err()
}

// Get 按用户隔离读取单条采购单；不存在或不属于该用户时返回 ErrNotFound。
func (r *ResalePurchases) Get(ctx context.Context, userID, id int64) (*ResalePurchase, error) {
	// purchase、err 保存查询结果。
	purchase, err := scanResalePurchase(r.DB.QueryRowContext(ctx,
		`SELECT `+resalePurchaseColumns+` FROM resale_purchases WHERE id=? AND user_id=?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &purchase, nil
}

// Create 写入新采购单并返回主键；写入前由调用方完成校验与底价冻结。
func (r *ResalePurchases) Create(ctx context.Context, purchase ResalePurchase) (int64, error) {
	// id、err 保存新记录主键及写入错误。
	id, err := insertReturningID(ctx, r.DB, r.Dialect,
		`INSERT INTO resale_purchases (user_id, source_item_id, source_url, title, category, condition_note, accessories,
		 buy_price_cents, buy_shipping_cents, sell_shipping_cents, target_profit_cents, expected_price_cents, floor_price_cents,
		 status, listed_cookie_id, listed_item_id, bought_at_unix, listed_at_unix, candidate_id, created_at_unix, updated_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		purchase.UserID, purchase.SourceItemID, purchase.SourceURL, purchase.Title, purchase.Category,
		purchase.ConditionNote, purchase.Accessories,
		purchase.BuyPriceCents, purchase.BuyShippingCents, purchase.SellShippingCents, purchase.TargetProfitCents,
		purchase.ExpectedPriceCents, purchase.FloorPriceCents,
		purchase.Status, purchase.ListedCookieID, purchase.ListedItemID,
		purchase.BoughtAtUnix, purchase.ListedAtUnix, purchase.CandidateID, purchase.CreatedAtUnix, purchase.UpdatedAtUnix)
	if err != nil {
		return 0, err
	}
	return id, nil
}

// Update 覆盖用户名下的采购单；记录不存在或不属于该用户时返回 ErrNotFound。
// listed_at_unix 与 candidate_id 由调用方传入而不是从库内继承：本方法只保证不丢调用方已持有的值，
// 两列的继承责任都在应用层（编辑采购单必须从已存在记录继承，否则会静默丢上架时间与筛选来源）。
func (r *ResalePurchases) Update(ctx context.Context, purchase ResalePurchase) error {
	// res、err 保存更新结果。
	res, err := r.DB.ExecContext(ctx,
		`UPDATE resale_purchases SET source_item_id=?, source_url=?, title=?, category=?, condition_note=?, accessories=?,
		 buy_price_cents=?, buy_shipping_cents=?, sell_shipping_cents=?, target_profit_cents=?, expected_price_cents=?, floor_price_cents=?,
		 status=?, listed_cookie_id=?, listed_item_id=?, bought_at_unix=?, listed_at_unix=?, candidate_id=?, updated_at_unix=?
		 WHERE id=? AND user_id=?`,
		purchase.SourceItemID, purchase.SourceURL, purchase.Title, purchase.Category, purchase.ConditionNote, purchase.Accessories,
		purchase.BuyPriceCents, purchase.BuyShippingCents, purchase.SellShippingCents, purchase.TargetProfitCents,
		purchase.ExpectedPriceCents, purchase.FloorPriceCents,
		purchase.Status, purchase.ListedCookieID, purchase.ListedItemID, purchase.BoughtAtUnix, purchase.ListedAtUnix, purchase.CandidateID,
		purchase.UpdatedAtUnix, purchase.ID, purchase.UserID)
	if err != nil {
		return err
	}
	// affected 保存受影响行数，用于识别不存在或不属于该用户的记录。
	if affected, _ := res.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

// Delete 删除用户名下的采购单；记录不存在或不属于该用户时返回 ErrNotFound。
func (r *ResalePurchases) Delete(ctx context.Context, userID, id int64) error {
	// res、err 保存删除结果。
	res, err := r.DB.ExecContext(ctx, `DELETE FROM resale_purchases WHERE id=? AND user_id=?`, id, userID)
	if err != nil {
		return err
	}
	// affected 保存受影响行数，用于识别不存在或不属于该用户的记录。
	if affected, _ := res.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

// FloorByListedItem 按上架账号与平台商品标识读取冻结底价，供 AI 议价守住成本下限。
// 未找到对应采购单时返回 ErrNotFound，调用方据此保持原有折扣边界行为不变。
// 只认仍可能成交的状态（resalePurchaseFloorStatuses）：同一件货可能先放弃再重新上架，
// 已售/已退回/已放弃的旧单不是当前在售商品的成本约束，若不排除，id 更大的旧单会静默覆盖在售底价，
// 让 AI 议价按过期成本让步。
func (r *ResalePurchases) FloorByListedItem(ctx context.Context, cookieID, itemID string) (int64, error) {
	// floorCents 保存查询到的冻结底价，单位为分。
	var floorCents int64
	// statusClause、statusArgs 是底价反查的状态过滤片段与对应绑定参数。
	statusClause, statusArgs := resalePurchaseFloorStatusClause()
	// queryArgs 按占位符出现顺序拼装：两个业务条件在前，状态列表在后。
	queryArgs := append([]any{cookieID, itemID}, statusArgs...)
	// err 保存查询错误。
	err := r.DB.QueryRowContext(ctx,
		`SELECT floor_price_cents FROM resale_purchases
		 WHERE listed_cookie_id=? AND listed_item_id=? AND `+statusClause+`
		 ORDER BY id DESC LIMIT 1`,
		queryArgs...).Scan(&floorCents)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return floorCents, nil
}

// resalePurchaseFloorStatuses 是底价反查认可的状态集合：只有仍可能成交的采购单才构成当前在售商品的成本下限。
// 排除 sold/returned/abandoned：这些行不再是当前挂牌商品的成本约束，不排除会让旧单静默覆盖在售底价。
var resalePurchaseFloorStatuses = []string{"pending_inspect", "inspected", "listed"}

// resalePurchaseFloorStatusClause 返回底价反查的「status IN (...)」片段与按顺序绑定的参数。
// 占位符个数由切片长度推导而不是写死：写死会在增删状态时造成占位符与参数个数不一致，
// 而参数个数不匹配在部分驱动下只报含糊的语法错，很难定位。
func resalePurchaseFloorStatusClause() (string, []any) {
	// placeholders 保存与状态个数一致的占位符片段。
	placeholders := make([]string, 0, len(resalePurchaseFloorStatuses))
	// args 保存按 resalePurchaseFloorStatuses 顺序展开的绑定参数。
	args := make([]any, 0, len(resalePurchaseFloorStatuses))
	// status 是当前展开的认可状态，按 resalePurchaseFloorStatuses 顺序绑定到占位符。
	for _, status := range resalePurchaseFloorStatuses {
		placeholders = append(placeholders, "?")
		args = append(args, status)
	}
	return `status IN (` + strings.Join(placeholders, ",") + `)`, args
}

// ExistsByListedItem 判断指定账号下的指定平台商品是否关联了任何转卖采购单，命中即视为实物订单。
// 这是发货单号门禁的实物判定依据：虚拟卡密订单不可能命中任何采购单，因此虚拟链路零变化。
// 与 FloorByListedItem 同样不带 user 过滤：自动化执行器只有账号标识可用，沿用同一口径。
// 只读存在性判断，不返回任何金额或归属信息，避免门禁读到不必要的业务数据。
func (r *ResalePurchases) ExistsByListedItem(ctx context.Context, cookieID, itemID string) (bool, error) {
	// marker 保存只用于判断存在的常量占位列。
	var marker int
	// err 保存查询错误。
	err := r.DB.QueryRowContext(ctx,
		`SELECT 1 FROM resale_purchases WHERE listed_cookie_id=? AND listed_item_id=? LIMIT 1`,
		cookieID, itemID).Scan(&marker)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// ListedPurchaseRef 是按上架商品反查到的采购单引用；只含重同步需要的稳定标识与可披露成色事实，不含任何成本或底价数值。
type ListedPurchaseRef struct {
	// ID 是采购单主键，用于关联最新验货记录。
	ID int64
	// UserID 是采购单归属用户，用于授权校验。
	UserID int64
	// ConditionNote 是采购单成色备注原文，属于可对买家披露的白名单事实。
	ConditionNote string
	// Status 是采购单当前状态，取值来自 resalePurchaseFloorStatuses 认可集合。
	Status string
}

// FindByListedItem 按用户、上架账号与平台商品标识反查仍可能成交的采购单，按主键倒序返回全部候选。
// 必须带 user 过滤：这是重同步的授权依据，与不带过滤的 ExistsByListedItem 口径不同。
// 必须返回候选列表而不是 LIMIT 1：多笔关联由应用层判定唯一性。
// 状态过滤复用 resalePurchaseFloorStatusClause，与底价反查共用同一套认可集合：
// 另写一份状态列表会让「仍可能成交」这条口径在底价与重同步之间分叉。
func (r *ResalePurchases) FindByListedItem(ctx context.Context, userID int64, cookieID, itemID string) ([]ListedPurchaseRef, error) {
	// trimmedCookieID、trimmedItemID 是去除首尾空白后的上架账号与平台商品标识；空白不算有效定位条件。
	trimmedCookieID, trimmedItemID := strings.TrimSpace(cookieID), strings.TrimSpace(itemID)
	if userID <= 0 || trimmedCookieID == "" || trimmedItemID == "" {
		return []ListedPurchaseRef{}, nil
	}
	// statusClause、statusArgs 是与底价反查共用的状态过滤片段与对应绑定参数。
	statusClause, statusArgs := resalePurchaseFloorStatusClause()
	// queryArgs 按占位符出现顺序拼装：用户、上架账号与商品标识在前，状态列表在后。
	queryArgs := append([]any{userID, trimmedCookieID, trimmedItemID}, statusArgs...)
	// rows、err 保存候选采购单查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT id, user_id, condition_note, status FROM resale_purchases
		 WHERE user_id=? AND listed_cookie_id=? AND listed_item_id=? AND `+statusClause+`
		 ORDER BY id DESC`, queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// refs 保存读取到的候选引用；初始化为空切片，让「没有候选」与「查询失败」在调用方一侧保持可区分。
	refs := []ListedPurchaseRef{}
	for rows.Next() {
		// ref 保存当前行扫描出的采购单引用。
		var ref ListedPurchaseRef
		// scanErr 保存该行的列类型或空值错误；任一行读不通都必须整批失败，避免把残缺候选集当成完整结果。
		if scanErr := rows.Scan(&ref.ID, &ref.UserID, &ref.ConditionNote, &ref.Status); scanErr != nil {
			return nil, scanErr
		}
		refs = append(refs, ref)
	}
	// rowsErr 保存遍历结束后的游标错误；中断的读取不能被当成「没有更多候选」。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return refs, nil
}

// ResaleCostSettingsStore 是成本参数的数据库访问入口。
type ResaleCostSettingsStore struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言，用于生成 UPSERT 子句。
	Dialect Dialect
}

// Get 读取用户成本参数；用户尚未保存过参数时返回 ErrNotFound，由应用层回落到零值默认。
// 四张关键词表用 COALESCE 归一化为空串：MySQL 迁移写的是 TEXT NULL（MySQL 不允许 TEXT 列带默认值），
// 而本层测试用整结构体相等比较，NULL 会让比较失败；空串与 NULL 在业务上都是「不限制」。
func (s *ResaleCostSettingsStore) Get(ctx context.Context, userID int64) (*ResaleCostSettings, error) {
	// settings 保存查询结果。
	var settings ResaleCostSettings
	// err 保存查询错误。
	err := s.DB.QueryRowContext(ctx,
		`SELECT user_id, platform_fee_bps, return_loss_bps, default_sell_shipping_cents, default_target_profit_cents, pressure_days,
		 COALESCE(allowed_categories_json,''), COALESCE(banned_brand_keywords_json,''),
		 COALESCE(require_qualified_json,''), COALESCE(virtual_keywords_json,''),
		 max_buy_price_cents, min_profit_cents, updated_at_unix
		 FROM resale_cost_settings WHERE user_id=?`, userID).Scan(
		&settings.UserID, &settings.PlatformFeeBps, &settings.ReturnLossBps,
		&settings.DefaultSellShippingCents, &settings.DefaultTargetProfitCents, &settings.PressureDays,
		&settings.AllowedCategoriesJSON, &settings.BannedBrandKeywordsJSON,
		&settings.RequireQualifiedJSON, &settings.VirtualKeywordsJSON,
		&settings.MaxBuyPriceCents, &settings.MinProfitCents, &settings.UpdatedAtUnix)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &settings, nil
}

// Upsert 按用户写入或覆盖成本参数；费率之和的合法性由应用层在调用前校验。
// 新增列必须同步四处：INSERT 列清单、VALUES 占位符、绑定参数与 dialectUpsert 的 EXCLUDED 映射；
// 漏掉任何一处都会静默丢字段（不报错但值不落库）。
func (s *ResaleCostSettingsStore) Upsert(ctx context.Context, settings ResaleCostSettings) error {
	// err 保存写入错误。
	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO resale_cost_settings
		 (user_id, platform_fee_bps, return_loss_bps, default_sell_shipping_cents, default_target_profit_cents, pressure_days,
		 allowed_categories_json, banned_brand_keywords_json, require_qualified_json, virtual_keywords_json,
		 max_buy_price_cents, min_profit_cents, updated_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`+dialectUpsert(s.Dialect, []string{"user_id"}, map[string]string{
			"platform_fee_bps":            "EXCLUDED.platform_fee_bps",
			"return_loss_bps":             "EXCLUDED.return_loss_bps",
			"default_sell_shipping_cents": "EXCLUDED.default_sell_shipping_cents",
			"default_target_profit_cents": "EXCLUDED.default_target_profit_cents",
			"pressure_days":               "EXCLUDED.pressure_days",
			"allowed_categories_json":     "EXCLUDED.allowed_categories_json",
			"banned_brand_keywords_json":  "EXCLUDED.banned_brand_keywords_json",
			"require_qualified_json":      "EXCLUDED.require_qualified_json",
			"virtual_keywords_json":       "EXCLUDED.virtual_keywords_json",
			"max_buy_price_cents":         "EXCLUDED.max_buy_price_cents",
			"min_profit_cents":            "EXCLUDED.min_profit_cents",
			"updated_at_unix":             "EXCLUDED.updated_at_unix",
		}),
		settings.UserID, settings.PlatformFeeBps, settings.ReturnLossBps,
		settings.DefaultSellShippingCents, settings.DefaultTargetProfitCents, settings.PressureDays,
		settings.AllowedCategoriesJSON, settings.BannedBrandKeywordsJSON,
		settings.RequireQualifiedJSON, settings.VirtualKeywordsJSON,
		settings.MaxBuyPriceCents, settings.MinProfitCents, settings.UpdatedAtUnix)
	return err
}
