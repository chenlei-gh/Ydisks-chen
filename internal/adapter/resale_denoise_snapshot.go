package adapter

import (
	"context"
	"errors"
	"time"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// ResaleDenoiseSnapshotWriter 把应用层去噪批次摘要追加端口适配到独立批次表仓储。
// 只追加摘要行（用户、关键词、样本计数、中位数与最新采样时间），绝不改写 resale_market_samples 行情样本表；
// 幂等由 DB 层 (user_id, keyword, latest_sampled_at_unix) 唯一键保证，重复批次静默忽略。
type ResaleDenoiseSnapshotWriter struct {
	// batches 是去噪批次摘要仓储；为 nil 时写入入口返回明确错误而不是空指针崩溃。
	batches *db.ResaleDenoiseBatches
}

// NewResaleDenoiseSnapshotWriter 创建去噪批次摘要写入适配器。
// store 是组合根构造的数据库入口；为 nil 时仍构造成功，由 AppendDenoiseSnapshot 入口拒绝。
func NewResaleDenoiseSnapshotWriter(store *db.Store) *ResaleDenoiseSnapshotWriter {
	if store == nil {
		return &ResaleDenoiseSnapshotWriter{}
	}
	return &ResaleDenoiseSnapshotWriter{batches: store.ResaleDenoiseBatches}
}

// AppendDenoiseSnapshot 将一次去噪批次的中位数摘要追加到独立批次表。
// ctx 控制写入生命周期；snapshot 是应用层去噪完成后的摘要，SampledAtUnix 映射为 DB 幂等键列 LatestSampledAtUnix，
// 写入时间取当前 Unix 秒。重复批次（同用户、关键词、最新采样时间）由唯一键静默忽略，返回 nil。
func (w *ResaleDenoiseSnapshotWriter) AppendDenoiseSnapshot(ctx context.Context, snapshot resaleapp.MarketDenoiseSnapshot) error {
	if w == nil || w.batches == nil {
		return errors.New("去噪批次摘要写入适配器未初始化")
	}
	// batch 是待落库的批次摘要行；不携带标题或样本明细，CreatedAtUnix 记录摘要写入时刻。
	batch := db.ResaleDenoiseBatch{
		UserID:              snapshot.UserID,
		Keyword:             snapshot.Keyword,
		SampleCount:         snapshot.SampleCount,
		KeptCount:           snapshot.KeptCount,
		MedianCents:         snapshot.MedianCents,
		LatestSampledAtUnix: snapshot.SampledAtUnix,
		Degraded:            snapshot.Degraded,
		CreatedAtUnix:       time.Now().Unix(),
	}
	// appendErr 保存幂等追加的失败原因；inserted 标记对调用方无意义（重复批次视为成功），刻意忽略。
	_, appendErr := w.batches.AppendBatch(ctx, batch)
	return appendErr
}

// 编译期确认适配器满足应用层去噪批次摘要追加端口。
var _ resaleapp.MarketDenoiseSnapshotSink = (*ResaleDenoiseSnapshotWriter)(nil)
