package db

import (
	"context"
	"database/sql"
	"errors"
)

// ResaleDraft 对应 resale_drafts，记录一件已验货实物待上架的草稿。
// 草稿本身不触发任何平台请求；发布复用既有单品发布能力。
// location_json 与 image_ids_json 以原始 JSON 文本保存，由 adapter 负责与应用模型互转；
// 本层不做任何 JSON 编解码，也不解释字段含义。
type ResaleDraft struct {
	// ID 是草稿主键，新建前为 0。
	ID int64
	// UserID 是草稿所属用户；上架是人工行为，因此按用户归属而不是按账号归属。
	UserID int64
	// PurchaseID 是草稿对应的采购单主键。
	PurchaseID int64
	// ListedCookieID 是执行上架的账号标识；发布前必须由使用者选定。
	ListedCookieID string
	// Title 是商品标题。
	Title string
	// Description 是商品描述。
	Description string
	// PriceCents 是售价，单位为分。
	PriceCents int64
	// OriginalPriceCents 是原价，单位为分；0 表示不展示原价。
	OriginalPriceCents int64
	// Quantity 是库存数量。
	Quantity int
	// PostageMode 是邮费模式，例如 free 或 fixed。
	PostageMode string
	// PostageCents 是邮费金额，单位为分。
	PostageCents int64
	// LocationJSON 是发货地八字段的 JSON 文本；为空串表示尚未填写。
	// 平台要求合法发货地才能发布实物商品，因此发布前必须由使用者定位选择后写入。
	LocationJSON string
	// CatID 是闲鱼类目主键。
	CatID string
	// CatName 是闲鱼类目名称。
	CatName string
	// ChannelCatID 是闲鱼频道类目主键。
	ChannelCatID string
	// TBCatID 是可选的淘宝类目主键。
	TBCatID string
	// ImageIDsJSON 是实拍图的图片库主键集合的 JSON 文本；为空串表示尚未选图。
	// 只接受图片库主键，不接受外链 URL，也不保存图片字节。
	ImageIDsJSON string
	// Status 是草稿状态，取值为 draft、published、delisted 或 uncertain；取值合法性由应用层校验。
	// delisted 只在平台确认下架成功后写入；平台结果不确定时写 uncertain 而不是 delisted，
	// 因为不确定状态下商品可能仍在架上，把它记成已下架会让使用者误以为压货已经结束。
	Status string
	// PublishedItemID 是发布成功后平台返回的商品标识；未发布时为空串。
	PublishedItemID string
	// PublishedItemURL 是发布成功后平台返回的商品详情地址；未发布时为空串。
	PublishedItemURL string
	// WriteDegradedReason 是写稿降级原因；空串表示未降级（AI 正常写稿）。
	// 非空时表示 AI 未配置或写稿失败，标题与描述来自调用方兜底而不是 AI 生成。
	// 内容来自外部错误，写入前必须裁剪长度且绝不含任何凭证；只用于前端回显，不参与任何自动化决策。
	// 编辑草稿时必须从已存在记录继承，否则一次普通编辑就会静默抹掉降级事实。
	WriteDegradedReason string
	// CreatedAtUnix 是记录创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
	// DelistedAtUnix 是平台确认下架完成的时间（Unix 秒）；0 表示从未下架，不等于 1970 年。
	// 只由下架成功路径写入：平台结果不确定时草稿进入 uncertain，本字段必须保持 0，
	// 让「已下架」这一事实只对应平台明确成功的那一次请求。
	DelistedAtUnix int64
}

// ResaleDrafts 是上架草稿的数据库访问入口。
type ResaleDrafts struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言，用于获取自增主键（PostgreSQL 走 RETURNING id）。
	Dialect Dialect
}

// resaleDraftColumns 是读取上架草稿时统一使用的列清单。
const resaleDraftColumns = `id,user_id,purchase_id,listed_cookie_id,title,description,price_cents,` +
	`original_price_cents,quantity,postage_mode,postage_cents,location_json,cat_id,cat_name,` +
	`channel_category_id,tb_category_id,image_ids_json,status,published_item_id,published_item_url,` +
	`write_degraded_reason,created_at_unix,updated_at_unix,delisted_at_unix`

// resaleDraftMaxLimit 是单次列表查询允许返回的硬上限，防止一次拉取过多草稿撑爆内存。
// 超出时直接截断为该上限而不是报错：草稿列表只用于人工审核，最新的若干条足以支撑决策；
// 被截断的部分仍可通过单条 Get 按 id 读取。
const resaleDraftMaxLimit = 500

// scanResaleDraft 把一行查询结果读入上架草稿模型。
// scanner 同时兼容 *sql.Row 与 *sql.Rows，便于单条读取与列表遍历复用同一份列顺序。
func scanResaleDraft(scanner interface{ Scan(...any) error }) (ResaleDraft, error) {
	// draft 保存当前扫描出的草稿记录。
	var draft ResaleDraft
	// err 保存扫描该行时遇到的列类型或空值错误。
	err := scanner.Scan(&draft.ID, &draft.UserID, &draft.PurchaseID, &draft.ListedCookieID, &draft.Title,
		&draft.Description, &draft.PriceCents, &draft.OriginalPriceCents, &draft.Quantity,
		&draft.PostageMode, &draft.PostageCents, &draft.LocationJSON, &draft.CatID, &draft.CatName,
		&draft.ChannelCatID, &draft.TBCatID, &draft.ImageIDsJSON, &draft.Status,
		&draft.PublishedItemID, &draft.PublishedItemURL, &draft.WriteDegradedReason,
		&draft.CreatedAtUnix, &draft.UpdatedAtUnix, &draft.DelistedAtUnix)
	return draft, err
}

// List 按创建时间倒序返回该用户的草稿，同秒写入时按主键倒序保证稳定次序。
// 返回条数受 resaleDraftMaxLimit 硬上限约束，超出部分直接截断（不报错）。
func (r *ResaleDrafts) List(ctx context.Context, userID int64) ([]ResaleDraft, error) {
	// rows、err 保存按创建时间倒序的草稿查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT `+resaleDraftColumns+` FROM resale_drafts
		 WHERE user_id=? ORDER BY created_at_unix DESC, id DESC LIMIT ?`,
		userID, resaleDraftMaxLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// drafts 保存读取到的草稿记录；初始化为空切片，让「没有草稿」序列化为空数组而不是 null。
	drafts := []ResaleDraft{}
	for rows.Next() {
		// draft、scanErr 保存当前行及其扫描错误。
		draft, scanErr := scanResaleDraft(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		drafts = append(drafts, draft)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return drafts, nil
}

// Get 按用户隔离读取单条草稿；不存在或不属于该用户时返回 ErrNotFound。
func (r *ResaleDrafts) Get(ctx context.Context, userID, id int64) (*ResaleDraft, error) {
	// draft、err 保存查询结果。
	draft, err := scanResaleDraft(r.DB.QueryRowContext(ctx,
		`SELECT `+resaleDraftColumns+` FROM resale_drafts WHERE id=? AND user_id=?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &draft, nil
}

// Create 写入新草稿并返回主键；字段校验与 JSON 编码由调用方在写入前完成。
func (r *ResaleDrafts) Create(ctx context.Context, draft ResaleDraft) (int64, error) {
	// id、err 保存新记录主键及写入错误。
	id, err := insertReturningID(ctx, r.DB, r.Dialect,
		`INSERT INTO resale_drafts
		 (user_id, purchase_id, listed_cookie_id, title, description, price_cents, original_price_cents, quantity,
		  postage_mode, postage_cents, location_json, cat_id, cat_name, channel_category_id, tb_category_id,
		  image_ids_json, status, published_item_id, published_item_url, write_degraded_reason, created_at_unix, updated_at_unix,
		  delisted_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		draft.UserID, draft.PurchaseID, draft.ListedCookieID, draft.Title, draft.Description,
		draft.PriceCents, draft.OriginalPriceCents, draft.Quantity,
		draft.PostageMode, draft.PostageCents, draft.LocationJSON, draft.CatID, draft.CatName,
		draft.ChannelCatID, draft.TBCatID, draft.ImageIDsJSON, draft.Status,
		draft.PublishedItemID, draft.PublishedItemURL, draft.WriteDegradedReason,
		draft.CreatedAtUnix, draft.UpdatedAtUnix, draft.DelistedAtUnix)
	if err != nil {
		return 0, err
	}
	return id, nil
}

// Update 覆盖用户名下的草稿内容；记录不存在或不属于该用户时返回 ErrNotFound。
// 只覆盖业务字段、状态与 updated_at_unix：创建时间与归属用户是不可变事实，
// 允许改写它们会让历史草稿可被伪造归属。
// write_degraded_reason 与 delisted_at_unix 由调用方传入而不是从库内继承：这两项都是不可再生的历史事实，
// 继承责任在应用层——编辑草稿必须从已存在记录继承，否则一次普通编辑就会静默抹掉降级原因或下架时间。
func (r *ResaleDrafts) Update(ctx context.Context, draft ResaleDraft) error {
	// res、err 保存更新结果。
	res, err := r.DB.ExecContext(ctx,
		`UPDATE resale_drafts SET purchase_id=?, listed_cookie_id=?, title=?, description=?, price_cents=?,
		 original_price_cents=?, quantity=?, postage_mode=?, postage_cents=?, location_json=?, cat_id=?, cat_name=?,
		 channel_category_id=?, tb_category_id=?, image_ids_json=?, status=?, published_item_id=?, published_item_url=?,
		 write_degraded_reason=?, delisted_at_unix=?, updated_at_unix=?
		 WHERE id=? AND user_id=?`,
		draft.PurchaseID, draft.ListedCookieID, draft.Title, draft.Description, draft.PriceCents,
		draft.OriginalPriceCents, draft.Quantity, draft.PostageMode, draft.PostageCents, draft.LocationJSON,
		draft.CatID, draft.CatName, draft.ChannelCatID, draft.TBCatID, draft.ImageIDsJSON, draft.Status,
		draft.PublishedItemID, draft.PublishedItemURL, draft.WriteDegradedReason,
		draft.DelistedAtUnix, draft.UpdatedAtUnix, draft.ID, draft.UserID)
	if err != nil {
		return err
	}
	// affected 保存受影响行数，用于识别不存在或不属于该用户的记录。
	if affected, _ := res.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

// FindPublishedByItem 按用户、上架账号与平台商品标识反查已上架草稿。
// 只认 status='published'：草稿态与 uncertain 态都不代表平台上架事实成立，重同步不得据此写入知识库，
// 否则一条从未上架成功的草稿会把邮费与发货地写成在售商品的公开事实。
// 无匹配时返回本包既有的 ErrNotFound，不新增哨兵，让「该商品没有已上架草稿」在两层之间只有一种表达。
func (r *ResaleDrafts) FindPublishedByItem(ctx context.Context, userID int64, cookieID, itemID string) (*ResaleDraft, error) {
	// draft、err 保存按主键倒序取第一条已上架草稿的扫描结果与扫描错误。
	draft, err := scanResaleDraft(r.DB.QueryRowContext(ctx,
		`SELECT `+resaleDraftColumns+` FROM resale_drafts
		 WHERE user_id=? AND listed_cookie_id=? AND published_item_id=? AND status='published'
		 ORDER BY id DESC LIMIT 1`, userID, cookieID, itemID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &draft, nil
}

// Delete 删除用户名下的草稿；记录不存在或不属于该用户时返回 ErrNotFound。
func (r *ResaleDrafts) Delete(ctx context.Context, userID, id int64) error {
	// res、err 保存删除结果。
	res, err := r.DB.ExecContext(ctx, `DELETE FROM resale_drafts WHERE id=? AND user_id=?`, id, userID)
	if err != nil {
		return err
	}
	// affected 保存受影响行数，用于识别不存在或不属于该用户的记录。
	if affected, _ := res.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}
