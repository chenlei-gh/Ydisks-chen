package db

import (
	"context"
	"database/sql"
)

// ResaleDenoiseBatches 保存行情去噪中位数摘要批次；只追加幂等写入，绝不触碰 resale_market_samples。
type ResaleDenoiseBatches struct {
	// DB 是数据库连接池，由 Store 注入。
	DB *sql.DB
	// Dialect 是数据库方言，用于生成 INSERT IGNORE 前缀与冲突目标子句。
	Dialect Dialect
}

// ResaleDenoiseBatch 是一批行情去噪的中位数摘要；不保存商品标题或样本明细。
type ResaleDenoiseBatch struct {
	// ID 是自增主键。
	ID int64
	// UserID 是执行去噪的本地用户主键。
	UserID int64
	// Keyword 是规范化后的行情关键词。
	Keyword string
	// SampleCount 是该次去噪读取的总样本数。
	SampleCount int64
	// KeptCount 是该次去噪判定保留的样本数。
	KeptCount int64
	// MedianCents 是保留且价格有效样本的价格中位数，单位分。
	MedianCents int64
	// LatestSampledAtUnix 是参与去噪样本中最新的采样时间，Unix 秒；参与唯一幂等键。
	LatestSampledAtUnix int64
	// Degraded 表示本次去噪是否走了确定性规则降级。
	Degraded bool
	// CreatedAtUnix 是摘要写入时间，Unix 秒。
	CreatedAtUnix int64
}

// AppendBatch 以 (user_id, keyword, latest_sampled_at_unix) 为唯一键幂等追加一条批次摘要。
// 首次插入返回 inserted=true；命中既有行时返回 inserted=false, nil 且不修改原行。
func (r *ResaleDenoiseBatches) AppendBatch(ctx context.Context, batch ResaleDenoiseBatch) (bool, error) {
	// query 是按方言生成的冲突忽略插入；MySQL 用 INSERT IGNORE，PG/SQLite 用 ON CONFLICT DO NOTHING，唯一键命中时都不修改既有行。
	query := dialectInsertIgnorePrefix(r.Dialect) + ` INTO resale_market_denoise_batches (user_id, keyword, sample_count, kept_count, median_cents, latest_sampled_at_unix, degraded, created_at_unix) VALUES (?,?,?,?,?,?,?,?)` + dialectInsertIgnore(r.Dialect, []string{"user_id", "keyword", "latest_sampled_at_unix"})
	// res、err 是幂等插入结果；degraded 绑 Go bool 由驱动适配三方言布尔列。
	res, err := r.DB.ExecContext(ctx, query, batch.UserID, batch.Keyword, batch.SampleCount, batch.KeptCount, batch.MedianCents, batch.LatestSampledAtUnix, batch.Degraded, batch.CreatedAtUnix)
	if err != nil {
		return false, err
	}
	// affected、affectedErr 是实际插入行数；0 表示命中既有批次，返回 false 且不改动原行。
	affected, affectedErr := res.RowsAffected()
	if affectedErr != nil {
		return false, affectedErr
	}
	return affected == 1, nil
}

// CountBatches 返回该用户指定关键词的精确批次数。
func (r *ResaleDenoiseBatches) CountBatches(ctx context.Context, userID int64, keyword string) (int64, error) {
	// count 是该用户该关键词的批次总数。
	var count int64
	// err 是计数查询失败原因。
	err := r.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_market_denoise_batches WHERE user_id=? AND keyword=?`, userID, keyword).Scan(&count)
	if err != nil {
		return 0, err
	}
	return count, nil
}

// ListRecentBatches 按主键倒序（新→旧）返回最近 limit 条批次摘要；调用方按需反转为旧→新。
func (r *ResaleDenoiseBatches) ListRecentBatches(ctx context.Context, userID int64, keyword string, limit int) ([]ResaleDenoiseBatch, error) {
	if limit <= 0 {
		return []ResaleDenoiseBatch{}, nil
	}
	if limit > 1000 {
		limit = 1000
	}
	// rows、err 是按主键倒序的批次查询结果集。
	rows, err := r.DB.QueryContext(ctx, `SELECT id, user_id, keyword, sample_count, kept_count, median_cents, latest_sampled_at_unix, degraded, created_at_unix FROM resale_market_denoise_batches WHERE user_id=? AND keyword=? ORDER BY id DESC LIMIT ?`, userID, keyword, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// batches 初始化为非 nil 切片，保证无记录时上层序列化为空数组。
	batches := make([]ResaleDenoiseBatch, 0, limit)
	for rows.Next() {
		// batch 承接当前批次摘要行；degraded 直接扫入 bool 由驱动归一三方言布尔。
		var batch ResaleDenoiseBatch
		// scanErr 是当前行 9 列扫描失败原因。
		if scanErr := rows.Scan(&batch.ID, &batch.UserID, &batch.Keyword, &batch.SampleCount, &batch.KeptCount, &batch.MedianCents, &batch.LatestSampledAtUnix, &batch.Degraded, &batch.CreatedAtUnix); scanErr != nil {
			return nil, scanErr
		}
		batches = append(batches, batch)
	}
	// iterErr 是迭代过程中被延迟暴露的查询错误。
	if iterErr := rows.Err(); iterErr != nil {
		return nil, iterErr
	}
	return batches, nil
}
