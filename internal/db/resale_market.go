package db

import (
	"context"
	"database/sql"
	"errors"
	"slices"
)

// ResaleMarketSample 对应 resale_market_samples，记录一次全站行情搜索落地的一条在售商品。
// 金额列一律以「分」为单位的整数保存；本层不做任何算术，只原样读写。
type ResaleMarketSample struct {
	// ID 是样本主键，新建前为 0；落库主键由 ReplaceKeywordSamples 的返回值给出，不在本结构里回填。
	ID int64
	// UserID 是样本所属用户；搜索是人工行为，因此按用户归属而不是按账号归属。
	UserID int64
	// Keyword 是触发本次搜索的关键词，同一用户同一关键词只保留最近一次搜索结果。
	Keyword string
	// Category 是类目文本；搜索结果可能给不出类目，此时为空串，留待人工或 AI 补齐。
	Category string
	// ItemID 是平台商品标识，平台未返回时为空串。
	ItemID string
	// Title 是商品标题。
	Title string
	// PriceCents 是在售价，单位为分；0 表示平台未给出价格，统计时会排除。
	PriceCents int64
	// ShippingCents 是运费，单位为分；与 FreeShipping 同时为 0 表示包邮。
	ShippingCents int64
	// FreeShipping 表示是否包邮，由平台运费字段与包邮标记共同决定。
	FreeShipping bool
	// WantCount 是「想要」人数，反映在售商品的热度。
	WantCount int
	// SoldCount 是已售数量，反映该关键词下的成交活跃度。
	SoldCount int
	// ConditionText 是平台成色文本，例如「全新」「几乎全新」。
	ConditionText string
	// SellerID 是卖家公开标识，仅用于人工核对，不含任何卖家隐私或凭证。
	SellerID string
	// DetailURL 是商品详情页地址，仅作为人工核对依据，不参与任何自动化流程。
	DetailURL string
	// ImageURL 是商品主图地址。
	ImageURL string
	// SampledAtUnix 是采样时间（Unix 秒），0 表示平台未给出时间。
	SampledAtUnix int64
	// CreatedAtUnix 是样本入库时间（Unix 秒）。
	CreatedAtUnix int64
}

// ResaleMarketStats 是按关键词或类目聚合出的行情统计，供预期售价校准使用。
// 没有可参与统计的样本时返回零值，调用方据此判定「暂无行情」而不是错误。
type ResaleMarketStats struct {
	// SampleCount 是参与统计的样本条数，只计入在售价为正数的样本。
	SampleCount int
	// MedianPriceCents 是在售价中位数，单位为分。
	MedianPriceCents int64
	// P25PriceCents 是 25 分位在售价，单位为分。
	P25PriceCents int64
	// P75PriceCents 是 75 分位在售价，单位为分。
	P75PriceCents int64
	// MinPriceCents 是最低在售价，单位为分。
	MinPriceCents int64
	// MaxPriceCents 是最高在售价，单位为分。
	MaxPriceCents int64
	// FreeShippingRateBps 是包邮样本占比，单位为万分比（10000 表示 100%）。
	FreeShippingRateBps int
}

// ResaleMarketSamples 是行情样本的数据库访问入口。
type ResaleMarketSamples struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言，保留给后续需要方言分支的查询使用。
	Dialect Dialect
}

// resaleMarketSampleColumns 是读取行情样本时统一使用的列清单。
const resaleMarketSampleColumns = `id,user_id,keyword,category,item_id,title,price_cents,shipping_cents,free_shipping,` +
	`want_count,sold_count,condition_text,seller_id,detail_url,image_url,sampled_at_unix,created_at_unix`

// resaleMarketSampleDefaultLimit 是调用方未给出有效条数时返回的样本条数。
const resaleMarketSampleDefaultLimit = 200

// resaleMarketSampleMaxLimit 是单次列表查询允许返回的硬上限，防止一次拉取过多样本。
const resaleMarketSampleMaxLimit = 1000

// scanResaleMarketSample 把一行查询结果读入行情样本模型。
// 包邮列按 bool 扫描：SQLite 与 MySQL 的整数 0/1、PostgreSQL 的原生布尔都由驱动统一转换。
func scanResaleMarketSample(scanner interface{ Scan(...any) error }) (ResaleMarketSample, error) {
	// sample 保存当前扫描出的行情样本。
	var sample ResaleMarketSample
	// err 保存扫描该行时遇到的列类型或空值错误。
	err := scanner.Scan(&sample.ID, &sample.UserID, &sample.Keyword, &sample.Category, &sample.ItemID, &sample.Title,
		&sample.PriceCents, &sample.ShippingCents, &sample.FreeShipping,
		&sample.WantCount, &sample.SoldCount, &sample.ConditionText, &sample.SellerID,
		&sample.DetailURL, &sample.ImageURL, &sample.SampledAtUnix, &sample.CreatedAtUnix)
	return sample, err
}

// ReplaceKeywordSamples 用本次搜索结果整批替换该用户该关键词的旧样本，返回新样本主键列表。
//
// 返回值按入参顺序一一对应：ids[i] 是 samples[i] 落库后的主键，调用方据此把搜索响应里的样本
// 与库内行对齐（「样本 → 候选池」闭环必须按主键定位使用者点选的那一条）。
// 必须显式返回而不能在 db 层原地回填 samples：原地改调用方切片是跨包隐式副作用，
// 调用方一旦复用该切片做别的事就会读到被篡改的值。
//
// 同一关键词反复手动搜索会产生重复样本污染中位数，替换语义保证每个关键词只保留最近一次搜索结果。
// 删除旧样本与写入新样本在同一个事务里完成：任一条写入失败时旧样本必须原样保留，此时返回 nil 主键列表。
// samples 为空表示本次搜索没有结果，此时会清空该关键词的历史样本并返回空列表。
// 每条样本的归属用户与关键词一律以入参为准，忽略样本自带的 UserID 与 Keyword，避免夹带跨用户数据。
func (r *ResaleMarketSamples) ReplaceKeywordSamples(ctx context.Context, userID int64, keyword string, samples []ResaleMarketSample) ([]int64, error) {
	// tx、beginErr 保存本次替换事务及开启错误；替换必须原子完成，不能留下半批样本。
	tx, beginErr := r.DB.BeginTx(ctx, nil)
	if beginErr != nil {
		return nil, beginErr
	}
	defer tx.Rollback()
	// deleteErr 保存清理该用户该关键词旧样本的错误。
	if _, deleteErr := tx.ExecContext(ctx, `DELETE FROM resale_market_samples WHERE user_id=? AND keyword=?`, userID, keyword); deleteErr != nil {
		return nil, deleteErr
	}
	// ids 按入参顺序累积已成功写入的样本主键，提交成功后作为返回值交给调用方。
	ids := make([]int64, 0, len(samples))
	// sample 是当前待写入的一条样本；逐条执行可避免各数据库对多行 VALUES 参数数量的差异。
	for _, sample := range samples {
		// id、insertErr 保存单条样本写入后取得的主键与写入错误；平台金额或约束不满足时必须整体回滚。
		id, insertErr := insertReturningID(ctx, tx, r.Dialect,
			`INSERT INTO resale_market_samples
			 (user_id, keyword, category, item_id, title, price_cents, shipping_cents, free_shipping,
			  want_count, sold_count, condition_text, seller_id, detail_url, image_url, sampled_at_unix, created_at_unix)
			 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			userID, keyword, sample.Category, sample.ItemID, sample.Title,
			sample.PriceCents, sample.ShippingCents, sample.FreeShipping,
			sample.WantCount, sample.SoldCount, sample.ConditionText, sample.SellerID,
			sample.DetailURL, sample.ImageURL, sample.SampledAtUnix, sample.CreatedAtUnix)
		if insertErr != nil {
			return nil, insertErr
		}
		ids = append(ids, id)
	}
	// commitErr 保存提交错误；提交失败时旧样本保持原样，调用方必须按失败处理。
	if commitErr := tx.Commit(); commitErr != nil {
		return nil, commitErr
	}
	return ids, nil
}

// Get 按用户隔离读取单条行情样本；不存在或不属于该用户时返回 ErrNotFound。
// 供「样本 → 候选池」闭环使用：闭环需要按主键取一条已落库样本，
// 而 ListByKeyword 只能按关键词整批拉取，无法定位到用户在前端点选的那一条。
func (r *ResaleMarketSamples) Get(ctx context.Context, userID, id int64) (*ResaleMarketSample, error) {
	// sample、err 保存查询结果。
	sample, err := scanResaleMarketSample(r.DB.QueryRowContext(ctx,
		`SELECT `+resaleMarketSampleColumns+` FROM resale_market_samples WHERE id=? AND user_id=?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sample, nil
}

// ListByKeyword 按采样时间倒序返回该用户该关键词的行情样本。
// limit 小于等于 0 时使用默认条数，超过硬上限时截断，避免一次拉取过多样本。
func (r *ResaleMarketSamples) ListByKeyword(ctx context.Context, userID int64, keyword string, limit int) ([]ResaleMarketSample, error) {
	// boundedLimit 是收敛后的返回条数：未指定时用默认值，过大时压到硬上限。
	boundedLimit := resaleMarketSampleDefaultLimit
	if limit > 0 {
		boundedLimit = limit
	}
	if boundedLimit > resaleMarketSampleMaxLimit {
		boundedLimit = resaleMarketSampleMaxLimit
	}
	// rows、err 保存按采样时间倒序的样本查询结果与数据库错误；id 作为同秒采样的稳定次序。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT `+resaleMarketSampleColumns+` FROM resale_market_samples
		 WHERE user_id=? AND keyword=? ORDER BY sampled_at_unix DESC, id DESC LIMIT ?`,
		userID, keyword, boundedLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// samples 保存读取到的行情样本。
	samples := []ResaleMarketSample{}
	for rows.Next() {
		// sample、scanErr 保存当前行及其扫描错误。
		sample, scanErr := scanResaleMarketSample(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		samples = append(samples, sample)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return samples, nil
}

// ListCategories 返回该用户已有样本的去重类目列表，按字节序升序排列，供前端筛选与选品参考。
// 空类目不是有效筛选项，因此不返回；没有任何样本时返回空切片而不是 nil 错误。
// 排序放在 Go 内存里完成，避开三种数据库默认排序规则不同导致的类目顺序漂移。
func (r *ResaleMarketSamples) ListCategories(ctx context.Context, userID int64) ([]string, error) {
	// rows、err 保存去重类目查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx, `SELECT DISTINCT category FROM resale_market_samples WHERE user_id=?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// categories 保存去重后的非空类目。
	categories := []string{}
	for rows.Next() {
		// category 保存当前行的类目文本。
		var category string
		// scanErr 保存当前行的扫描错误。
		if scanErr := rows.Scan(&category); scanErr != nil {
			return nil, scanErr
		}
		// 搜索结果可能给不出类目文本，这类样本无法用于类目筛选，直接跳过。
		if category == "" {
			continue
		}
		categories = append(categories, category)
	}
	// rowsErr 保存遍历结束后的游标错误。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	slices.Sort(categories)
	return categories, nil
}

// StatsByKeyword 聚合该用户该关键词的行情统计，用于校准预期售价。
// 没有任何可参与统计的样本时返回零值统计与 nil 错误，调用方据此展示「暂无行情」。
func (r *ResaleMarketSamples) StatsByKeyword(ctx context.Context, userID int64, keyword string) (ResaleMarketStats, error) {
	return r.statsFor(ctx,
		`SELECT price_cents, free_shipping FROM resale_market_samples WHERE user_id=? AND keyword=? AND price_cents>0`,
		userID, keyword)
}

// StatsByCategory 聚合该用户该类目的行情统计，用于跨关键词观察同类目在售分布。
// 没有任何可参与统计的样本时返回零值统计与 nil 错误。
func (r *ResaleMarketSamples) StatsByCategory(ctx context.Context, userID int64, category string) (ResaleMarketStats, error) {
	return r.statsFor(ctx,
		`SELECT price_cents, free_shipping FROM resale_market_samples WHERE user_id=? AND category=? AND price_cents>0`,
		userID, category)
}

// statsFor 按给定过滤条件读取参与统计的样本并在 Go 内存里聚合。
// 中位数与分位数在 Go 里用整数算术计算：三种数据库的百分位函数实现与取整方式各不相同，
// 读出样本后统一计算才能保证 SQLite、MySQL 与 PostgreSQL 给出完全一致的统计结果。
// query 必须已经过滤掉在售价非正数的样本；每个关键词只保留最近一次搜索结果，样本量有界。
func (r *ResaleMarketSamples) statsFor(ctx context.Context, query string, args ...any) (ResaleMarketStats, error) {
	// rows、err 保存统计查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return ResaleMarketStats{}, err
	}
	defer rows.Close()
	// prices 保存参与统计的在售价（单位分），聚合前会升序排序。
	prices := make([]int64, 0, 16)
	// freeShippingCount 保存参与统计样本中包邮的条数。
	freeShippingCount := 0
	for rows.Next() {
		// priceCents、freeShipping 保存当前样本的在售价与包邮标记。
		var (
			priceCents   int64
			freeShipping bool
		)
		// scanErr 保存当前行的扫描错误。
		if scanErr := rows.Scan(&priceCents, &freeShipping); scanErr != nil {
			return ResaleMarketStats{}, scanErr
		}
		prices = append(prices, priceCents)
		if freeShipping {
			freeShippingCount++
		}
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整统计。
	if rowsErr := rows.Err(); rowsErr != nil {
		return ResaleMarketStats{}, rowsErr
	}
	return buildResaleMarketStats(prices, freeShippingCount), nil
}

// buildResaleMarketStats 用整数算术把参与统计的在售价聚合成行情统计。
// prices 只应包含在售价为正数的样本，函数内部会原地升序排序，调用方不得再复用该切片顺序。
// 没有样本时返回零值统计；全部指标都用整数除法向下取整，不引入浮点误差。
func buildResaleMarketStats(prices []int64, freeShippingCount int) ResaleMarketStats {
	// count 是参与统计的样本条数；为 0 时调用方应理解为「暂无行情」。
	count := len(prices)
	if count == 0 {
		return ResaleMarketStats{}
	}
	slices.Sort(prices)
	// medianCents 是中位数：奇数个取正中间，偶数个取中间两项的向下取整平均。
	medianCents := prices[count/2]
	if count%2 == 0 {
		medianCents = (prices[count/2-1] + prices[count/2]) / 2
	}
	// p25Index 是最近秩法取到的 25 分位下标；保持整数算术，不做线性插值以避免跨方言浮点差异。
	p25Index := (count - 1) * 25 / 100
	// p75Index 是最近秩法取到的 75 分位下标；同样向下取整到已有样本位置，不外推不存在的报价。
	p75Index := (count - 1) * 75 / 100
	return ResaleMarketStats{
		SampleCount:         count,
		MedianPriceCents:    medianCents,
		P25PriceCents:       prices[p25Index],
		P75PriceCents:       prices[p75Index],
		MinPriceCents:       prices[0],
		MaxPriceCents:       prices[count-1],
		FreeShippingRateBps: freeShippingCount * 10000 / count,
	}
}
