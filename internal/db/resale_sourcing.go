package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ErrSourcingConflict 表示货源唯一键冲突、跨用户归属冲突或直发任务状态与预期不一致。
var ErrSourcingConflict = errors.New("货源或直发记录冲突")

// ResaleSourcing 管理多货源商品记录与闲鱼直发商品映射表。
// 本仓储只负责本地持久化与用户归属隔离，不发起任何外部平台请求。
type ResaleSourcing struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言，用于统一自增主键返回方式。
	Dialect Dialect
}

// ResaleSourceOffer 对应 resale_source_offers 表，记录一条手动或半自动录入的货源商品。
// 不包含平台爬虫原文、账号密码或任何授权密钥。
type ResaleSourceOffer struct {
	// ID 是货源记录主键，新建前为 0。
	ID int64
	// UserID 是货源所属用户主键；所有读写均按该字段隔离。
	UserID int64
	// Platform 是货源平台枚举（1688、pdd_wholesale、yiwugo）。
	Platform string
	// SourceItemID 是上游平台商品标识或去重键。
	SourceItemID string
	// Title 是货源商品标题。
	Title string
	// SourceURL 是上游商品链接（仅允许 http/https）。
	SourceURL string
	// CostCents 是货源进货单价（单位：分）。
	CostCents int64
	// ShippingCents 是货源默认运费（单位：分）。
	ShippingCents int64
	// MOQ 是最小起批量。
	MOQ int64
	// SKUJSON 是规格选项列表的 JSON 数组文本。
	SKUJSON string
	// ImageIDsJSON 是本地图片库图片标识数组的 JSON 文本。
	ImageIDsJSON string
	// ImportMode 是录入模式（manual 或 semi_auto）。
	ImportMode string
	// RiskFlagsJSON 是敏感词/品牌词风险标记数组的 JSON 文本。
	RiskFlagsJSON string
	// Status 是货源状态（active 或 archived）。
	Status string
	// Notes 是人工备注说明。
	Notes string
	// CreatedAtUnix 是记录创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是记录最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// ResaleDropshipListing 对应 resale_dropship_listings 表，记录货源与闲鱼在售商品的直发映射。
// 启用中的映射会同时驱动已付款待发货订单入队与虚拟发货门禁拦截。
type ResaleDropshipListing struct {
	// ID 是直发映射主键，新建前为 0。
	ID int64
	// UserID 是映射所属用户主键；读写均按该字段隔离。
	UserID int64
	// OfferID 是关联的 resale_source_offers 主键。
	OfferID int64
	// CookieID 是闲鱼卖家账号标识。
	CookieID string
	// ItemID 是闲鱼商品标识。
	ItemID string
	// SKULabel 是绑定的上游规格标签。
	SKULabel string
	// SalePriceCents 是闲鱼售价快照（单位：分）。
	SalePriceCents int64
	// CostCents 是进货单价快照（单位：分）。
	CostCents int64
	// ShippingCents 是上游运费快照（单位：分）。
	ShippingCents int64
	// Enabled 表示该直发映射是否启用；停用后不再入队也不再参与新直发绑定。
	Enabled bool
	// CreatedAtUnix 是映射创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是映射最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// resaleSourceOfferColumns 是查询 resale_source_offers 统一使用的列清单。
const resaleSourceOfferColumns = `id,user_id,platform,source_item_id,title,source_url,cost_cents,shipping_cents,moq,` +
	`sku_json,image_ids_json,import_mode,risk_flags_json,status,notes,created_at_unix,updated_at_unix`

// resaleDropshipListingColumns 是查询 resale_dropship_listings 统一使用的列清单。
const resaleDropshipListingColumns = `id,user_id,offer_id,cookie_id,item_id,sku_label,sale_price_cents,cost_cents,` +
	`shipping_cents,enabled,created_at_unix,updated_at_unix`

// resaleSourcingDefaultLimit 是货源与直发映射列表未指定上限时的默认返回条数。
const resaleSourcingDefaultLimit = 100

// resaleSourcingMaxLimit 是货源与直发映射单次列表查询允许的硬上限。
const resaleSourcingMaxLimit = 200

// normalizeSourcingLimit 把调用方传入的条数限制规范到 [1, resaleSourcingMaxLimit] 区间。
// limit 为调用方请求的条数上限，返回实际应用于 SQL 的安全条数。
func normalizeSourcingLimit(limit int) int {
	if limit <= 0 {
		return resaleSourcingDefaultLimit
	}
	if limit > resaleSourcingMaxLimit {
		return resaleSourcingMaxLimit
	}
	return limit
}

// scanResaleSourceOffer 把单行结果扫描为 ResaleSourceOffer。
// scanner 同时支持 *sql.Row 与 *sql.Rows；返回填充后的货源模型与扫描错误。
func scanResaleSourceOffer(scanner interface{ Scan(...any) error }) (ResaleSourceOffer, error) {
	// offer 保存当前行解析出的货源记录。
	var offer ResaleSourceOffer
	// err 保存列类型或扫描过程产生的错误。
	err := scanner.Scan(&offer.ID, &offer.UserID, &offer.Platform, &offer.SourceItemID, &offer.Title,
		&offer.SourceURL, &offer.CostCents, &offer.ShippingCents, &offer.MOQ, &offer.SKUJSON,
		&offer.ImageIDsJSON, &offer.ImportMode, &offer.RiskFlagsJSON, &offer.Status, &offer.Notes,
		&offer.CreatedAtUnix, &offer.UpdatedAtUnix)
	return offer, err
}

// scanResaleDropshipListing 把单行结果扫描为 ResaleDropshipListing。
// scanner 同时支持 *sql.Row 与 *sql.Rows；返回填充后的直发映射模型与扫描错误。
func scanResaleDropshipListing(scanner interface{ Scan(...any) error }) (ResaleDropshipListing, error) {
	// listing 保存当前行解析出的直发映射。
	var listing ResaleDropshipListing
	// enabledInt 保存数据库整型的启用标记（1 为启用，0 为停用）。
	var enabledInt int64
	// err 保存列类型或扫描过程产生的错误。
	err := scanner.Scan(&listing.ID, &listing.UserID, &listing.OfferID, &listing.CookieID, &listing.ItemID,
		&listing.SKULabel, &listing.SalePriceCents, &listing.CostCents, &listing.ShippingCents,
		&enabledInt, &listing.CreatedAtUnix, &listing.UpdatedAtUnix)
	listing.Enabled = enabledInt != 0
	return listing, err
}

// CreateOffer 新增一条货源商品记录；同用户同平台同上游商品标识冲突时返回 ErrSourcingConflict。
// ctx 控制数据库超时，offer 为待写入货源；返回落库后的记录与错误。
func (r *ResaleSourcing) CreateOffer(ctx context.Context, offer ResaleSourceOffer) (*ResaleSourceOffer, error) {
	// nowUnix 为写入时间戳基准；缺省时取当前 Unix 秒。
	nowUnix := time.Now().Unix()
	if offer.CreatedAtUnix <= 0 {
		offer.CreatedAtUnix = nowUnix
	}
	if offer.UpdatedAtUnix <= 0 {
		offer.UpdatedAtUnix = nowUnix
	}
	if strings.TrimSpace(offer.ImportMode) == "" {
		offer.ImportMode = "manual"
	}
	if strings.TrimSpace(offer.Status) == "" {
		offer.Status = "active"
	}
	if offer.MOQ <= 0 {
		offer.MOQ = 1
	}
	if offer.SKUJSON == "" {
		offer.SKUJSON = "[]"
	}
	if offer.ImageIDsJSON == "" {
		offer.ImageIDsJSON = "[]"
	}
	if offer.RiskFlagsJSON == "" {
		offer.RiskFlagsJSON = "[]"
	}
	// tx、beginErr 保存新建货源的写入事务与开启错误。
	tx, beginErr := r.DB.BeginTx(ctx, nil)
	if beginErr != nil {
		return nil, beginErr
	}
	// committed 标记事务是否已结束，防止成功提交后 defer 误回滚。
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	// id、insertErr 保存自增主键与插入错误。
	id, insertErr := insertReturningID(ctx, tx, r.Dialect,
		`INSERT INTO resale_source_offers
		 (user_id, platform, source_item_id, title, source_url, cost_cents, shipping_cents, moq,
		  sku_json, image_ids_json, import_mode, risk_flags_json, status, notes, created_at_unix, updated_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		offer.UserID, offer.Platform, offer.SourceItemID, offer.Title, offer.SourceURL, offer.CostCents,
		offer.ShippingCents, offer.MOQ, offer.SKUJSON, offer.ImageIDsJSON, offer.ImportMode,
		offer.RiskFlagsJSON, offer.Status, offer.Notes, offer.CreatedAtUnix, offer.UpdatedAtUnix)
	if insertErr != nil {
		if isUniqueViolation(insertErr) {
			return nil, ErrSourcingConflict
		}
		return nil, insertErr
	}
	// commitErr 保存提交事务时的错误。
	if commitErr := tx.Commit(); commitErr != nil {
		return nil, commitErr
	}
	committed = true
	offer.ID = id
	return &offer, nil
}

// GetOffer 按用户隔离读取单条货源商品；不存在或跨用户访问时返回 ErrNotFound。
// ctx 控制查询生命周期，userID 为所属用户，id 为货源主键；返回记录指针与错误。
func (r *ResaleSourcing) GetOffer(ctx context.Context, userID, id int64) (*ResaleSourceOffer, error) {
	// offer、err 保存查询结果与读取错误。
	offer, err := scanResaleSourceOffer(r.DB.QueryRowContext(ctx,
		`SELECT `+resaleSourceOfferColumns+` FROM resale_source_offers WHERE id=? AND user_id=?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &offer, nil
}

// ListOffers 按用户列出货源商品，可选按平台与状态过滤。
// ctx 控制查询生命周期，userID 为所属用户，platform/status 为空串表示不过滤，limit 为返回上限。
func (r *ResaleSourcing) ListOffers(ctx context.Context, userID int64, platform, status string, limit int) ([]ResaleSourceOffer, error) {
	// query 保存按过滤条件拼接的 SQL 语句。
	query := `SELECT ` + resaleSourceOfferColumns + ` FROM resale_source_offers WHERE user_id=?`
	// args 保存对应的 SQL 占位符绑定参数。
	args := []any{userID}
	// trimmedPlatform 是去除首尾空白并转小写后的货源平台筛选值。
	if trimmedPlatform := strings.TrimSpace(platform); trimmedPlatform != "" {
		query += ` AND platform=?`
		args = append(args, trimmedPlatform)
	}
	// trimmedStatus 是去除首尾空白并转小写后的任务状态筛选值。
	if trimmedStatus := strings.TrimSpace(status); trimmedStatus != "" {
		query += ` AND status=?`
		args = append(args, trimmedStatus)
	}
	query += ` ORDER BY updated_at_unix DESC, id DESC LIMIT ?`
	args = append(args, normalizeSourcingLimit(limit))
	// rows、err 保存游标与查询错误。
	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	// out 保存收集到的货源列表，保证非 nil。
	out := make([]ResaleSourceOffer, 0)
	for rows.Next() {
		// item、scanErr 保存单行解析结果与扫描错误。
		item, scanErr := scanResaleSourceOffer(rows)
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

// UpdateOffer 按用户隔离更新货源商品记录；未命中行时返回 ErrNotFound。
// ctx 控制数据库超时，offer 必须带有 ID 与 UserID；返回更新后的记录与错误。
func (r *ResaleSourcing) UpdateOffer(ctx context.Context, offer ResaleSourceOffer) (*ResaleSourceOffer, error) {
	if offer.UpdatedAtUnix <= 0 {
		offer.UpdatedAtUnix = time.Now().Unix()
	}
	// result、err 保存更新执行结果与错误。
	result, err := r.DB.ExecContext(ctx,
		`UPDATE resale_source_offers
		 SET title=?, source_url=?, cost_cents=?, shipping_cents=?, moq=?, sku_json=?,
		     image_ids_json=?, risk_flags_json=?, status=?, notes=?, updated_at_unix=?
		 WHERE id=? AND user_id=?`,
		offer.Title, offer.SourceURL, offer.CostCents, offer.ShippingCents, offer.MOQ,
		offer.SKUJSON, offer.ImageIDsJSON, offer.RiskFlagsJSON, offer.Status, offer.Notes,
		offer.UpdatedAtUnix, offer.ID, offer.UserID)
	if err != nil {
		return nil, err
	}
	// affected、affErr 保存受影响行数与获取错误。
	affected, affErr := result.RowsAffected()
	if affErr != nil {
		return nil, affErr
	}
	if affected == 0 {
		return nil, ErrNotFound
	}
	return r.GetOffer(ctx, offer.UserID, offer.ID)
}

// UpsertDropshipListing 幂等绑定或更新某闲鱼商品的直发映射；禁止跨用户覆盖既有映射。
// ctx 控制数据库超时，listing 为待写入映射；返回落库记录与错误。
func (r *ResaleSourcing) UpsertDropshipListing(ctx context.Context, listing ResaleDropshipListing) (*ResaleDropshipListing, error) {
	// nowUnix 为写入时间戳基准；缺省时取当前 Unix 秒。
	nowUnix := time.Now().Unix()
	if listing.CreatedAtUnix <= 0 {
		listing.CreatedAtUnix = nowUnix
	}
	if listing.UpdatedAtUnix <= 0 {
		listing.UpdatedAtUnix = nowUnix
	}
	// enabledInt 保存转换后的数据库整型布尔值。
	enabledInt := int64(0)
	if listing.Enabled {
		enabledInt = 1
	}
	// tx、beginErr 保存事务句柄与开启错误。
	tx, beginErr := r.DB.BeginTx(ctx, nil)
	if beginErr != nil {
		return nil, beginErr
	}
	// committed 标识事务是否已提交或显式回滚。
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	// existing、existingErr 保存按 (cookie_id, item_id) 查询到的既有映射。
	existing, existingErr := scanResaleDropshipListing(tx.QueryRowContext(ctx,
		`SELECT `+resaleDropshipListingColumns+` FROM resale_dropship_listings WHERE cookie_id=? AND item_id=?`,
		listing.CookieID, listing.ItemID))
	if existingErr != nil && !errors.Is(existingErr, sql.ErrNoRows) {
		return nil, existingErr
	}
	if existingErr == nil {
		if existing.UserID != listing.UserID {
			return nil, ErrSourcingConflict
		}
		// _, updateErr 保存更新既有直发映射时的错误。
		if _, updateErr := tx.ExecContext(ctx,
			`UPDATE resale_dropship_listings
			 SET offer_id=?, sku_label=?, sale_price_cents=?, cost_cents=?, shipping_cents=?, enabled=?, updated_at_unix=?
			 WHERE id=? AND user_id=?`,
			listing.OfferID, listing.SKULabel, listing.SalePriceCents, listing.CostCents,
			listing.ShippingCents, enabledInt, listing.UpdatedAtUnix, existing.ID, listing.UserID); updateErr != nil {
			return nil, updateErr
		}
		// commitErr 保存更新事务提交错误。
		if commitErr := tx.Commit(); commitErr != nil {
			return nil, commitErr
		}
		committed = true
		existing.OfferID = listing.OfferID
		existing.SKULabel = listing.SKULabel
		existing.SalePriceCents = listing.SalePriceCents
		existing.CostCents = listing.CostCents
		existing.ShippingCents = listing.ShippingCents
		existing.Enabled = listing.Enabled
		existing.UpdatedAtUnix = listing.UpdatedAtUnix
		return &existing, nil
	}
	// id、insertErr 保存新建映射主键与插入错误。
	id, insertErr := insertReturningID(ctx, tx, r.Dialect,
		`INSERT INTO resale_dropship_listings
		 (user_id, offer_id, cookie_id, item_id, sku_label, sale_price_cents, cost_cents, shipping_cents, enabled, created_at_unix, updated_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		listing.UserID, listing.OfferID, listing.CookieID, listing.ItemID, listing.SKULabel,
		listing.SalePriceCents, listing.CostCents, listing.ShippingCents, enabledInt,
		listing.CreatedAtUnix, listing.UpdatedAtUnix)
	if insertErr != nil {
		if isUniqueViolation(insertErr) {
			return nil, ErrSourcingConflict
		}
		return nil, insertErr
	}
	// commitErr 保存新建事务提交错误。
	if commitErr := tx.Commit(); commitErr != nil {
		return nil, commitErr
	}
	committed = true
	listing.ID = id
	return &listing, nil
}

// GetEnabledDropshipListing 按 (cookie_id, item_id) 查询启用中的直发映射，供订单入队与门禁判断使用。
// 不存在或已停用时返回 ErrNotFound。
func (r *ResaleSourcing) GetEnabledDropshipListing(ctx context.Context, cookieID, itemID string) (*ResaleDropshipListing, error) {
	// listing、err 保存查询到的直发映射与错误。
	listing, err := scanResaleDropshipListing(r.DB.QueryRowContext(ctx,
		`SELECT `+resaleDropshipListingColumns+` FROM resale_dropship_listings
		 WHERE cookie_id=? AND item_id=? AND enabled=1`, cookieID, itemID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &listing, nil
}

// ListDropshipListings 按用户列出直发商品映射，可选按货源 ID 过滤。
// ctx 控制查询超时，userID 为所属用户，offerID 大于 0 时只返回该货源的映射，limit 为条数上限。
func (r *ResaleSourcing) ListDropshipListings(ctx context.Context, userID, offerID int64, limit int) ([]ResaleDropshipListing, error) {
	// query 保存按过滤条件拼接的 SQL。
	query := `SELECT ` + resaleDropshipListingColumns + ` FROM resale_dropship_listings WHERE user_id=?`
	// args 保存对应的查询绑定参数。
	args := []any{userID}
	if offerID > 0 {
		query += ` AND offer_id=?`
		args = append(args, offerID)
	}
	query += ` ORDER BY updated_at_unix DESC, id DESC LIMIT ?`
	args = append(args, normalizeSourcingLimit(limit))
	// rows、err 保存结果集游标与查询错误。
	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	// out 保存直发映射列表，保证非 nil。
	out := make([]ResaleDropshipListing, 0)
	for rows.Next() {
		// item、scanErr 保存单行扫描结果与错误。
		item, scanErr := scanResaleDropshipListing(rows)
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
