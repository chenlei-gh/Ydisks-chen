package db

import (
	"context"
	"testing"
)

// TestResaleDenoiseBatchesStoreAppendIdempotent 验证批次摘要按 (用户, 关键词, 最新采样时间) 幂等追加：
// 重复写入返回 false 且不改原行，不同采样时间/关键词/用户各自成行，计数精确。
func TestResaleDenoiseBatchesStoreAppendIdempotent(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid 是批次归属用户。
	uid := seedResaleUser(t, s, "denoise-owner")
	// otherUID 是用于验证用户隔离的另一用户。
	otherUID := seedResaleUser(t, s, "denoise-other")

	// first 是首条批次摘要，作为后续重复写入不得篡改的对照基准。
	first := ResaleDenoiseBatch{UserID: uid, Keyword: "iphone", SampleCount: 10, KeptCount: 8, MedianCents: 5000, LatestSampledAtUnix: 1_700_000_000, Degraded: false, CreatedAtUnix: 2000}
	// inserted、err 是首次追加的插入标记与失败原因。
	inserted, err := s.ResaleDenoiseBatches.AppendBatch(ctx, first)
	if err != nil {
		t.Fatalf("首次追加批次: %v", err)
	}
	if !inserted {
		t.Fatalf("首次追加应 inserted=true")
	}

	// dup 是同幂等键但统计字段全部不同的重复写入，用于证明命中冲突时原行保持不变。
	dup := ResaleDenoiseBatch{UserID: uid, Keyword: "iphone", SampleCount: 99, KeptCount: 1, MedianCents: 1, LatestSampledAtUnix: first.LatestSampledAtUnix, Degraded: true, CreatedAtUnix: 9999}
	// dupInserted、dupErr 是重复追加的插入标记与失败原因。
	dupInserted, dupErr := s.ResaleDenoiseBatches.AppendBatch(ctx, dup)
	if dupErr != nil {
		t.Fatalf("重复追加批次: %v", dupErr)
	}
	if dupInserted {
		t.Fatalf("同幂等键重复追加应 inserted=false")
	}
	// afterDup、afterDupErr 是重复写入后的批次列表，用于核对原行字段未被覆盖且行数不增。
	afterDup, afterDupErr := s.ResaleDenoiseBatches.ListRecentBatches(ctx, uid, "iphone", 10)
	if afterDupErr != nil {
		t.Fatalf("重复写入后读取批次: %v", afterDupErr)
	}
	if len(afterDup) != 1 {
		t.Fatalf("重复写入后行数应保持 1，实际 %d", len(afterDup))
	}
	// kept 是冲突忽略后仍保留在库中的原始行。
	kept := afterDup[0]
	if kept.MedianCents != 5000 || kept.SampleCount != 10 || kept.KeptCount != 8 || kept.Degraded || kept.CreatedAtUnix != 2000 {
		t.Fatalf("重复写入不得修改原行，实际 %+v", kept)
	}

	// newer 是同用户同关键词但最新采样时间不同的批次，应独立成行。
	newer := ResaleDenoiseBatch{UserID: uid, Keyword: "iphone", SampleCount: 12, KeptCount: 9, MedianCents: 5200, LatestSampledAtUnix: first.LatestSampledAtUnix + 3600, CreatedAtUnix: 2100}
	// newerInserted、newerErr 是新增采样时间批次的插入标记与失败原因。
	newerInserted, newerErr := s.ResaleDenoiseBatches.AppendBatch(ctx, newer)
	if newerErr != nil || !newerInserted {
		t.Fatalf("不同采样时间应各自成行: inserted=%v err=%v", newerInserted, newerErr)
	}

	// otherKeyword 是同用户不同关键词的批次，应独立成行。
	otherKeyword := ResaleDenoiseBatch{UserID: uid, Keyword: "ipad", SampleCount: 5, KeptCount: 4, MedianCents: 3000, LatestSampledAtUnix: first.LatestSampledAtUnix, CreatedAtUnix: 2200}
	// keywordInserted、keywordErr 是不同关键词批次的插入标记与失败原因。
	keywordInserted, keywordErr := s.ResaleDenoiseBatches.AppendBatch(ctx, otherKeyword)
	if keywordErr != nil || !keywordInserted {
		t.Fatalf("不同关键词应各自成行: inserted=%v err=%v", keywordInserted, keywordErr)
	}

	// otherUser 是另一用户同关键词同采样时间的批次，验证唯一键含用户维度。
	otherUser := ResaleDenoiseBatch{UserID: otherUID, Keyword: "iphone", SampleCount: 7, KeptCount: 6, MedianCents: 4000, LatestSampledAtUnix: first.LatestSampledAtUnix, CreatedAtUnix: 2300}
	// otherInserted、otherErr 是另一用户批次的插入标记与失败原因。
	otherInserted, otherErr := s.ResaleDenoiseBatches.AppendBatch(ctx, otherUser)
	if otherErr != nil || !otherInserted {
		t.Fatalf("不同用户应互不影响: inserted=%v err=%v", otherInserted, otherErr)
	}

	// count、countErr 是归属用户 iphone 关键词的精确批次数。
	count, countErr := s.ResaleDenoiseBatches.CountBatches(ctx, uid, "iphone")
	if countErr != nil {
		t.Fatalf("统计归属用户批次: %v", countErr)
	}
	if count != 2 {
		t.Fatalf("归属用户 iphone 批次数应为 2，实际 %d", count)
	}
	// otherCount、otherCountErr 是另一用户 iphone 关键词的精确批次数。
	otherCount, otherCountErr := s.ResaleDenoiseBatches.CountBatches(ctx, otherUID, "iphone")
	if otherCountErr != nil {
		t.Fatalf("统计另一用户批次: %v", otherCountErr)
	}
	if otherCount != 1 {
		t.Fatalf("另一用户 iphone 批次数应为 1，实际 %d", otherCount)
	}
}

// TestResaleDenoiseBatchesStoreListRecent 验证最近批次按主键倒序返回、limit 截断与空结果非 nil 契约。
func TestResaleDenoiseBatchesStoreListRecent(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid 是归属用户。
	uid := seedResaleUser(t, s, "denoise-list-owner")

	// 依次追加三条批次，i 是序号，采样时间、写入时间与中位数随序号递增形成明确新旧顺序。
	for i := 0; i < 3; i++ {
		// batch 是第 i 条批次摘要。
		batch := ResaleDenoiseBatch{UserID: uid, Keyword: "iphone", SampleCount: int64(10 + i), KeptCount: int64(8 + i), MedianCents: int64(1000 + i), LatestSampledAtUnix: 1_700_000_000 + int64(i)*3600, CreatedAtUnix: 3000 + int64(i)}
		// inserted、err 是第 i 条批次的插入标记与失败原因。
		inserted, err := s.ResaleDenoiseBatches.AppendBatch(ctx, batch)
		if err != nil || !inserted {
			t.Fatalf("追加第 %d 条批次: inserted=%v err=%v", i, inserted, err)
		}
	}

	// rows、err 是全量最近批次，应按主键倒序（新→旧）。
	rows, err := s.ResaleDenoiseBatches.ListRecentBatches(ctx, uid, "iphone", 10)
	if err != nil {
		t.Fatalf("读取最近批次: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("应返回 3 条批次，实际 %d", len(rows))
	}
	if rows[0].ID <= rows[1].ID || rows[1].ID <= rows[2].ID {
		t.Fatalf("批次应按主键倒序: %d %d %d", rows[0].ID, rows[1].ID, rows[2].ID)
	}
	if rows[0].MedianCents != 1002 {
		t.Fatalf("最新批次中位数应为 1002，实际 %d", rows[0].MedianCents)
	}

	// limited、limitedErr 是 limit=1 的截断结果，只应含最新一条。
	limited, limitedErr := s.ResaleDenoiseBatches.ListRecentBatches(ctx, uid, "iphone", 1)
	if limitedErr != nil {
		t.Fatalf("limit=1 读取批次: %v", limitedErr)
	}
	if len(limited) != 1 || limited[0].ID != rows[0].ID {
		t.Fatalf("limit=1 应只返回最新一条，实际 %+v", limited)
	}

	// zeroLimit、zeroErr 是 limit<=0 的结果，必须是非 nil 空切片且不查库。
	zeroLimit, zeroErr := s.ResaleDenoiseBatches.ListRecentBatches(ctx, uid, "iphone", 0)
	if zeroErr != nil {
		t.Fatalf("limit=0 读取批次: %v", zeroErr)
	}
	if zeroLimit == nil || len(zeroLimit) != 0 {
		t.Fatalf("limit<=0 应返回非 nil 空切片，实际 %#v", zeroLimit)
	}

	// empty、emptyErr 是无记录关键词的结果，同样必须非 nil。
	empty, emptyErr := s.ResaleDenoiseBatches.ListRecentBatches(ctx, uid, "no-such-keyword", 10)
	if emptyErr != nil {
		t.Fatalf("空关键词读取批次: %v", emptyErr)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("空结果应为非 nil 空切片，实际 %#v", empty)
	}
}
