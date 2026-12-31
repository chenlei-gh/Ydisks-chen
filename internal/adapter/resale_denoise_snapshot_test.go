package adapter

import (
	"context"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// TestResaleDenoiseSnapshotWriterIdempotentAppend 验证同一批次重复写入只落 1 行、新采样时间新增一行、
// SampledAtUnix→LatestSampledAtUnix 等字段映射正确，且绝不修改 resale_market_samples 行情样本表。
func TestResaleDenoiseSnapshotWriterIdempotentAppend(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 控制造数与写入的生命周期。
	ctx := context.Background()
	// userID 是去噪批次归属用户。
	userID := seedResaleAdapterUser(t, store, "brief-snapshot-user")
	// sampleRows 是两条价格有效的行情样本，用于前后对照证明 sink 不改写行情样本表。
	sampleRows := []db.ResaleMarketSample{
		{UserID: userID, Keyword: "相机", ItemID: "snap-item-1", Title: "样本一", PriceCents: 12000, SampledAtUnix: 4900},
		{UserID: userID, Keyword: "相机", ItemID: "snap-item-2", Title: "样本二", PriceCents: 13000, SampledAtUnix: 5000},
	}
	// replacedIDs、replaceErr 是替换后的样本主键集合与失败原因。
	replacedIDs, replaceErr := store.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "相机", sampleRows)
	if replaceErr != nil {
		t.Fatalf("造行情样本失败: %v", replaceErr)
	}
	if len(replacedIDs) != 2 {
		t.Fatalf("应落库 2 条行情样本，实际 %d", len(replacedIDs))
	}
	// statsBefore、beforeErr 是写入摘要前的行情样本统计与失败原因。
	statsBefore, beforeErr := store.ResaleMarket.StatsByKeyword(ctx, userID, "相机")
	if beforeErr != nil {
		t.Fatalf("查询写入前行情统计失败: %v", beforeErr)
	}
	if statsBefore.SampleCount != 2 {
		t.Fatalf("写入前有效价格样本应为 2 条，实际 %d", statsBefore.SampleCount)
	}
	// writer 是被测的去噪摘要写入适配器。
	writer := NewResaleDenoiseSnapshotWriter(store)
	// snapshot 是首个去噪批次摘要，标记为规则降级。
	snapshot := resaleapp.MarketDenoiseSnapshot{
		UserID: userID, Keyword: "相机", SampleCount: 10, KeptCount: 8, MedianCents: 12345, SampledAtUnix: 5000, Degraded: true,
	}
	// firstErr 是首次追加的失败原因。
	firstErr := writer.AppendDenoiseSnapshot(ctx, snapshot)
	if firstErr != nil {
		t.Fatalf("首次追加去噪摘要失败: %v", firstErr)
	}
	// repeatErr 是同批次重复追加的失败原因；唯一键命中必须静默成功。
	repeatErr := writer.AppendDenoiseSnapshot(ctx, snapshot)
	if repeatErr != nil {
		t.Fatalf("重复追加必须静默成功: %v", repeatErr)
	}
	// countAfterRepeat、repeatCountErr 是重复写入后的批次数与计数失败原因，必须仍为 1。
	countAfterRepeat, repeatCountErr := store.ResaleDenoiseBatches.CountBatches(ctx, userID, "相机")
	if repeatCountErr != nil {
		t.Fatalf("计数批次失败: %v", repeatCountErr)
	}
	if countAfterRepeat != 1 {
		t.Fatalf("同批次重复写入只应落 1 行，实际 %d", countAfterRepeat)
	}
	// newer 是采样时间不同的新批次，中位数与降级标记同步变化。
	newer := snapshot
	newer.SampledAtUnix = 6000
	newer.MedianCents = 23456
	newer.Degraded = false
	// newerErr 是新批次追加的失败原因。
	newerErr := writer.AppendDenoiseSnapshot(ctx, newer)
	if newerErr != nil {
		t.Fatalf("新采样时间批次追加失败: %v", newerErr)
	}
	// countAfterNewer、newerCountErr 是新批次写入后的批次数与计数失败原因，必须为 2。
	countAfterNewer, newerCountErr := store.ResaleDenoiseBatches.CountBatches(ctx, userID, "相机")
	if newerCountErr != nil {
		t.Fatalf("计数批次失败: %v", newerCountErr)
	}
	if countAfterNewer != 2 {
		t.Fatalf("新采样时间应新增一行共 2 行，实际 %d", countAfterNewer)
	}
	// rows、listErr 是新→旧顺序的批次摘要行与查询失败原因。
	rows, listErr := store.ResaleDenoiseBatches.ListRecentBatches(ctx, userID, "相机", 10)
	if listErr != nil {
		t.Fatalf("查询批次摘要失败: %v", listErr)
	}
	if len(rows) != 2 {
		t.Fatalf("应查询到 2 行批次摘要，实际 %d", len(rows))
	}
	// latest 是最新批次行，核对 SampledAtUnix→LatestSampledAtUnix 映射与新字段值。
	latest := rows[0]
	if latest.LatestSampledAtUnix != 6000 || latest.MedianCents != 23456 || latest.Degraded {
		t.Fatalf("最新批次字段映射错误: %+v", latest)
	}
	// original 是首批次行，核对全部摘要字段落库且重复写入未修改原行。
	original := rows[1]
	if original.LatestSampledAtUnix != 5000 || original.SampleCount != 10 || original.KeptCount != 8 || original.MedianCents != 12345 || !original.Degraded {
		t.Fatalf("首批次字段映射或被重复写入篡改: %+v", original)
	}
	if original.CreatedAtUnix <= 0 || latest.CreatedAtUnix <= 0 {
		t.Fatalf("批次写入时间必须为正 Unix 秒: original=%d latest=%d", original.CreatedAtUnix, latest.CreatedAtUnix)
	}
	// statsAfter、afterErr 是写入摘要后的行情样本统计与失败原因，必须与写入前完全一致。
	statsAfter, afterErr := store.ResaleMarket.StatsByKeyword(ctx, userID, "相机")
	if afterErr != nil {
		t.Fatalf("查询写入后行情统计失败: %v", afterErr)
	}
	if statsAfter.SampleCount != statsBefore.SampleCount {
		t.Fatalf("sink 不得修改行情样本表: 写入前 %d 写入后 %d", statsBefore.SampleCount, statsAfter.SampleCount)
	}
}

// TestResaleDenoiseSnapshotWriterUninitialized 验证未装配数据库的写入器与 nil 接收者都返回明确错误而不是 panic，
// 且构造器在未装配时仍返回非 nil 指针。
func TestResaleDenoiseSnapshotWriterUninitialized(t *testing.T) {
	// ctx 控制写入调用的生命周期。
	ctx := context.Background()
	// empty 是未装配数据库的写入器，构造器必须仍返回非 nil 指针。
	empty := NewResaleDenoiseSnapshotWriter(nil)
	if empty == nil {
		t.Fatalf("未装配数据库时构造器仍必须返回非 nil 写入器")
	}
	// snapshot 是用于触发写入入口的最小摘要。
	snapshot := resaleapp.MarketDenoiseSnapshot{UserID: 1, Keyword: "相机", SampledAtUnix: 1000}
	// emptyErr 是未装配写入器的写入失败原因，必须非 nil。
	emptyErr := empty.AppendDenoiseSnapshot(ctx, snapshot)
	if emptyErr == nil {
		t.Fatalf("未装配写入器必须返回明确错误")
	}
	// nilReceiver 模拟组合根传入 typed-nil 的极端形态。
	var nilReceiver *ResaleDenoiseSnapshotWriter
	// nilErr 是 nil 接收者的写入失败原因，必须非 nil。
	nilErr := nilReceiver.AppendDenoiseSnapshot(ctx, snapshot)
	if nilErr == nil {
		t.Fatalf("nil 接收者必须返回明确错误")
	}
}
