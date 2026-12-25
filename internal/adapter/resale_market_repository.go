package adapter

import (
	"context"
	"errors"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// ResaleMarketRepository 把行情样本数据库仓储适配为应用层 MarketSampleStore 端口。
// 本适配器只做模型转换与装配校验，不含任何统计算术：中位数与分位数由 db 包用整数算术统一计算，
// 三种数据库因此给出完全一致的统计结果。
type ResaleMarketRepository struct {
	// store 提供行情样本表访问。
	store *db.Store
}

// NewResaleMarketRepository 创建行情样本适配器。
func NewResaleMarketRepository(store *db.Store) *ResaleMarketRepository {
	return &ResaleMarketRepository{store: store}
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
func (r *ResaleMarketRepository) validate() error {
	if r == nil || r.store == nil || r.store.ResaleMarket == nil {
		return errors.New("行情样本数据库适配器未初始化")
	}
	return nil
}

// resaleMarketSampleModel 把数据库行情样本转换为应用模型。
// 两个结构字段同名同义，因此逐字段直传：金额单位在两层都是分，转换过程不做任何算术。
func resaleMarketSampleModel(row db.ResaleMarketSample) resaleapp.MarketSample {
	return resaleapp.MarketSample{
		ID: row.ID, UserID: row.UserID, Keyword: row.Keyword, Category: row.Category, ItemID: row.ItemID,
		Title: row.Title, PriceCents: row.PriceCents, ShippingCents: row.ShippingCents, FreeShipping: row.FreeShipping,
		WantCount: row.WantCount, SoldCount: row.SoldCount, ConditionText: row.ConditionText,
		SellerID: row.SellerID, DetailURL: row.DetailURL, ImageURL: row.ImageURL,
		SampledAtUnix: row.SampledAtUnix, CreatedAtUnix: row.CreatedAtUnix,
	}
}

// resaleMarketSampleRow 把应用行情样本转换为数据库行。
// 归属用户与关键词由 db 层按入参强制覆盖，这里原样转换即可，避免在两层各写一遍归属规则。
func resaleMarketSampleRow(sample resaleapp.MarketSample) db.ResaleMarketSample {
	return db.ResaleMarketSample{
		ID: sample.ID, UserID: sample.UserID, Keyword: sample.Keyword, Category: sample.Category, ItemID: sample.ItemID,
		Title: sample.Title, PriceCents: sample.PriceCents, ShippingCents: sample.ShippingCents, FreeShipping: sample.FreeShipping,
		WantCount: sample.WantCount, SoldCount: sample.SoldCount, ConditionText: sample.ConditionText,
		SellerID: sample.SellerID, DetailURL: sample.DetailURL, ImageURL: sample.ImageURL,
		SampledAtUnix: sample.SampledAtUnix, CreatedAtUnix: sample.CreatedAtUnix,
	}
}

// resaleMarketStatsModel 把数据库行情统计转换为应用模型。
// 应用层四层筛选的第二层直接消费 MarketStats，零值统计表示「暂无行情」，转换过程不做任何判定。
func resaleMarketStatsModel(stats db.ResaleMarketStats) resaleapp.MarketStats {
	return resaleapp.MarketStats{
		SampleCount: stats.SampleCount, MedianPriceCents: stats.MedianPriceCents,
		P25PriceCents: stats.P25PriceCents, P75PriceCents: stats.P75PriceCents,
		MinPriceCents: stats.MinPriceCents, MaxPriceCents: stats.MaxPriceCents,
		FreeShippingRateBps: stats.FreeShippingRateBps,
	}
}

// ReplaceKeywordSamples 用本次搜索结果整批替换该用户该关键词的旧样本，返回新样本主键列表。
// 主键按入参顺序一一对应；替换语义保证每个关键词只保留最近一次搜索结果，避免反复手动搜索污染中位数。
// 本适配器不把主键写回入参切片：应用层自己按返回值回填，适配器不篡改调用方传入的数据。
func (r *ResaleMarketRepository) ReplaceKeywordSamples(ctx context.Context, userID int64, keyword string, samples []resaleapp.MarketSample) ([]int64, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows 保存转换后的数据库行。
	rows := make([]db.ResaleMarketSample, 0, len(samples))
	// sample 是当前待转换的行情样本。
	for _, sample := range samples {
		rows = append(rows, resaleMarketSampleRow(sample))
	}
	return r.store.ResaleMarket.ReplaceKeywordSamples(ctx, userID, keyword, rows)
}

// Get 按用户隔离读取单条行情样本；不存在或不属于该用户时返回应用层 ErrMarketSampleNotFound。
func (r *ResaleMarketRepository) Get(ctx context.Context, userID, id int64) (resaleapp.MarketSample, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.MarketSample{}, err
	}
	// row、queryErr 保存数据库查询结果与失败原因。
	row, queryErr := r.store.ResaleMarket.Get(ctx, userID, id)
	if errors.Is(queryErr, db.ErrNotFound) {
		return resaleapp.MarketSample{}, resaleapp.ErrMarketSampleNotFound
	}
	if queryErr != nil {
		return resaleapp.MarketSample{}, queryErr
	}
	return resaleMarketSampleModel(*row), nil
}

// ListByKeyword 按采样时间倒序返回该用户该关键词的行情样本；limit 的默认值与硬上限由 db 层收敛。
func (r *ResaleMarketRepository) ListByKeyword(ctx context.Context, userID int64, keyword string, limit int) ([]resaleapp.MarketSample, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、queryErr 保存数据库查询结果与失败原因。
	rows, queryErr := r.store.ResaleMarket.ListByKeyword(ctx, userID, keyword, limit)
	if queryErr != nil {
		return nil, queryErr
	}
	// samples 保存转换后的应用模型；初始化为空切片，让「没有样本」序列化为空数组而不是 null。
	samples := make([]resaleapp.MarketSample, 0, len(rows))
	// row 是当前待转换的数据库行情样本。
	for _, row := range rows {
		samples = append(samples, resaleMarketSampleModel(row))
	}
	return samples, nil
}

// ListCategories 返回该用户已有样本的去重类目列表，仅供前端筛选与人工查看分布。
func (r *ResaleMarketRepository) ListCategories(ctx context.Context, userID int64) ([]string, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	return r.store.ResaleMarket.ListCategories(ctx, userID)
}

// StatsByKeyword 聚合该用户该关键词的行情统计；没有样本时返回零值统计而不是错误，应用层据此走「未校准」路径。
func (r *ResaleMarketRepository) StatsByKeyword(ctx context.Context, userID int64, keyword string) (resaleapp.MarketStats, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.MarketStats{}, err
	}
	// stats、statsErr 保存数据库统计结果与失败原因。
	stats, statsErr := r.store.ResaleMarket.StatsByKeyword(ctx, userID, keyword)
	if statsErr != nil {
		return resaleapp.MarketStats{}, statsErr
	}
	return resaleMarketStatsModel(stats), nil
}

// StatsByCategory 聚合该用户该类目的行情统计，仅供人工查看同类目在售分布，不参与预期售价校准。
func (r *ResaleMarketRepository) StatsByCategory(ctx context.Context, userID int64, category string) (resaleapp.MarketStats, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.MarketStats{}, err
	}
	// stats、statsErr 保存数据库统计结果与失败原因。
	stats, statsErr := r.store.ResaleMarket.StatsByCategory(ctx, userID, category)
	if statsErr != nil {
		return resaleapp.MarketStats{}, statsErr
	}
	return resaleMarketStatsModel(stats), nil
}

// 编译期确认适配器满足应用层端口。
var _ resaleapp.MarketSampleStore = (*ResaleMarketRepository)(nil)
