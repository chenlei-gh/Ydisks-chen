package db

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"

	"github.com/pressly/goose/v3"
)

// sampleResaleMarketSample 返回一条字段齐全的行情样本，便于逐字段核对读写一致性。
// keyword、sampledAtUnix 与 priceCents 由调用方指定，其余字段使用固定占位值。
func sampleResaleMarketSample(keyword string, sampledAtUnix, priceCents int64) ResaleMarketSample {
	return ResaleMarketSample{
		Keyword: keyword, Category: "数码", ItemID: "item-1", Title: "二手显示器",
		PriceCents: priceCents, ShippingCents: 800, FreeShipping: false,
		WantCount: 12, SoldCount: 3, ConditionText: "几乎全新",
		SellerID: "seller-1", DetailURL: "https://example.test/item/1", ImageURL: "https://example.test/item/1.jpg",
		SampledAtUnix: sampledAtUnix, CreatedAtUnix: 1700000100,
	}
}

// resaleMarketIndexExists 判断 SQLite 库中是否存在指定名称的索引。
func resaleMarketIndexExists(t *testing.T, db *sql.DB, indexName string) bool {
	t.Helper()
	// name 保存查询到的索引名；查询无行时表示索引不存在。
	var name string
	// err 保存索引查询错误；查不到索引不是测试失败，由调用方断言。
	err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name=?`, indexName).Scan(&name)
	if err != nil {
		return false
	}
	return name == indexName
}

// resaleMarketMigrationVersion 是行情样本迁移（00066）的编号；回滚与重升级都围绕该编号精确操作。
const resaleMarketMigrationVersion = 66

// TestResaleMarketMigrationUpDown 验证行情样本迁移可执行、可干净回滚并能重新升级到最新版本。
func TestResaleMarketMigrationUpDown(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// version、versionErr 保存当前迁移版本及读取错误；本测试只关心 00066 已应用，
	// 因此断言下限而不钉死等于，否则后续任何新增迁移都会让这条断言误报失败。
	version, versionErr := goose.GetDBVersion(s.DB)
	if versionErr != nil || version < resaleMarketMigrationVersion {
		t.Fatalf("迁移版本应不低于 %d: version=%d err=%v", resaleMarketMigrationVersion, version, versionErr)
	}

	// columns 是行情样本表必须落地的全部列名。
	columns := []string{
		"id", "user_id", "keyword", "category", "item_id", "title", "price_cents", "shipping_cents", "free_shipping",
		"want_count", "sold_count", "condition_text", "seller_id", "detail_url", "image_url", "sampled_at_unix", "created_at_unix",
	}
	// column 是当前待核对的列名。
	for _, column := range columns {
		if !columnExists(t, s.DB, "resale_market_samples", column) {
			t.Fatalf("列缺失: resale_market_samples.%s", column)
		}
	}
	// indexNames 是本迁移创建的两个索引名。
	indexNames := []string{"idx_resale_market_samples_keyword", "idx_resale_market_samples_category"}
	// indexName 是当前待核对的索引名。
	for _, indexName := range indexNames {
		if !resaleMarketIndexExists(t, s.DB, indexName) {
			t.Fatalf("索引缺失: %s", indexName)
		}
	}

	// dialectErr 保存 Goose 方言设置错误；回滚与重新升级都通过 Goose 直接操作迁移目录。
	if dialectErr := goose.SetDialect("sqlite3"); dialectErr != nil {
		t.Fatalf("set goose dialect: %v", dialectErr)
	}
	goose.SetBaseFS(migrationsFS)
	// downErr 保存回滚到 00066 之前一个版本的错误。
	if downErr := goose.DownTo(s.DB, "migrations/sqlite", resaleMarketMigrationVersion-1); downErr != nil {
		t.Fatalf("down 00066: %v", downErr)
	}
	if tableExists(t, s.DB, "resale_market_samples") {
		t.Fatal("回滚后行情样本表应被删除")
	}
	// indexName 是回滚后仍需确认已删除的索引名。
	for _, indexName := range indexNames {
		if resaleMarketIndexExists(t, s.DB, indexName) {
			t.Fatalf("回滚后索引应被删除: %s", indexName)
		}
	}

	// upErr 保存重新升级到 00066 的错误。
	if upErr := goose.UpTo(s.DB, "migrations/sqlite", resaleMarketMigrationVersion); upErr != nil {
		t.Fatalf("up 00066: %v", upErr)
	}
	if !tableExists(t, s.DB, "resale_market_samples") {
		t.Fatal("重新升级后行情样本表应存在")
	}
	// column 是重新升级后待核对的列名。
	for _, column := range columns {
		if !columnExists(t, s.DB, "resale_market_samples", column) {
			t.Fatalf("重新升级后列缺失: resale_market_samples.%s", column)
		}
	}
	// indexName 是重新升级后待核对的索引名。
	for _, indexName := range indexNames {
		if !resaleMarketIndexExists(t, s.DB, indexName) {
			t.Fatalf("重新升级后索引缺失: %s", indexName)
		}
	}
}

// TestResaleMarketReplaceKeywordSamplesReplacesWholeBatch 验证同一关键词的整批替换语义：
// 旧样本被本次搜索结果整体取代，替换返回按入参顺序排列的新样本主键，并按采样时间倒序读回新样本。
func TestResaleMarketReplaceKeywordSamplesReplacesWholeBatch(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是样本归属用户。
	userID := seedResaleUser(t, s, "market-replace")

	// first 是第一次搜索写入的三条样本。
	first := []ResaleMarketSample{
		sampleResaleMarketSample("显示器", 100, 10000),
		sampleResaleMarketSample("显示器", 200, 12000),
		sampleResaleMarketSample("显示器", 300, 14000),
	}
	// writtenFirst、firstErr 保存首次写入返回的新样本主键与失败原因。
	writtenFirst, firstErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "显示器", first)
	if firstErr != nil || len(writtenFirst) != 3 {
		t.Fatalf("首次写入: ids=%v err=%v", writtenFirst, firstErr)
	}

	// second 是第二次搜索的两条样本，采样时间比首次更晚；写入顺序故意与采样时间相反。
	second := []ResaleMarketSample{
		sampleResaleMarketSample("显示器", 500, 20000),
		sampleResaleMarketSample("显示器", 400, 18000),
	}
	// writtenSecond、secondErr 保存替换写入返回的新样本主键与失败原因。
	writtenSecond, secondErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "显示器", second)
	if secondErr != nil || len(writtenSecond) != 2 {
		t.Fatalf("替换写入: ids=%v err=%v", writtenSecond, secondErr)
	}

	// list、listErr 保存替换后按采样时间倒序的样本列表与失败原因。
	list, listErr := s.ResaleMarket.ListByKeyword(ctx, userID, "显示器", 0)
	if listErr != nil {
		t.Fatalf("ListByKeyword: %v", listErr)
	}
	if len(list) != 2 {
		t.Fatalf("替换后应只剩 2 条样本，got %d: %+v", len(list), list)
	}
	if list[0].PriceCents != 20000 || list[1].PriceCents != 18000 {
		t.Fatalf("应按采样时间倒序返回新样本: %+v", list)
	}
	// index、want 是当前核对的下标与期望样本（按倒序排列）。
	for index, want := range []ResaleMarketSample{second[0], second[1]} {
		// got 是当前读回的样本。
		got := list[index]
		if got.ID == 0 {
			t.Fatalf("第 %d 条读回样本缺少主键: %+v", index, got)
		}
		if got.UserID != userID || got.Keyword != "显示器" || got.Category != want.Category || got.ItemID != want.ItemID ||
			got.Title != want.Title || got.PriceCents != want.PriceCents || got.ShippingCents != want.ShippingCents ||
			got.FreeShipping != want.FreeShipping || got.WantCount != want.WantCount || got.SoldCount != want.SoldCount ||
			got.ConditionText != want.ConditionText || got.SellerID != want.SellerID || got.DetailURL != want.DetailURL ||
			got.ImageURL != want.ImageURL || got.SampledAtUnix != want.SampledAtUnix || got.CreatedAtUnix != want.CreatedAtUnix {
			t.Fatalf("第 %d 条读回值与写入值不一致:\n got=%+v\nwant=%+v", index, got, want)
		}
	}
}

// TestResaleMarketGetReadsSingleSample 验证按主键读取单条样本的逐字段往返。
// 「样本 → 选品池」闭环必须按主键定位用户在前端点选的那一条：搜索响应里的样本还没有主键，
// ListByKeyword 又只能按关键词整批拉取，两者都无法替代本方法。
func TestResaleMarketGetReadsSingleSample(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是样本归属用户。
	userID := seedResaleUser(t, s, "market-get")

	// want 是本次写入的样本；包邮标记故意为真以覆盖布尔列往返。
	want := sampleResaleMarketSample("耳机", 300, 19900)
	want.FreeShipping = true
	want.ShippingCents = 0
	// written、writeErr 保存写入返回的新样本主键与失败原因。
	written, writeErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "耳机", []ResaleMarketSample{want})
	if writeErr != nil || len(written) != 1 {
		t.Fatalf("写入样本: ids=%v err=%v", written, writeErr)
	}
	// listed、listErr 保存按关键词读回的样本列表与失败原因；主键只能从库里取。
	listed, listErr := s.ResaleMarket.ListByKeyword(ctx, userID, "耳机", 0)
	if listErr != nil || len(listed) != 1 || listed[0].ID <= 0 {
		t.Fatalf("落库样本必须带主键: %+v err=%v", listed, listErr)
	}

	// got、getErr 保存按主键读回的样本与失败原因。
	got, getErr := s.ResaleMarket.Get(ctx, userID, listed[0].ID)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	// expected 是写入值补上主键后的期望结果。
	expected := want
	expected.ID = listed[0].ID
	expected.UserID = userID
	expected.Keyword = "耳机"
	if *got != expected {
		t.Fatalf("读回值与写入值不一致:\n got=%+v\nwant=%+v", *got, expected)
	}
}

// TestResaleMarketGetRejectsMissingAndForeignSample 验证按主键读取的隔离性：不存在与跨用户都返回 ErrNotFound。
// 样本原文含卖家公开标识与详情链接，跨用户读取必须与不存在完全同形，不能泄露「该主键存在」这一事实。
func TestResaleMarketGetRejectsMissingAndForeignSample(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、otherID 是两条互不相干的归属用户。
	ownerID, otherID := seedResaleUser(t, s, "market-get-owner"), seedResaleUser(t, s, "market-get-other")
	// written、writeErr 保存归属用户写入返回的新样本主键与失败原因。
	written, writeErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, ownerID, "隔离关键词",
		[]ResaleMarketSample{sampleResaleMarketSample("隔离关键词", 100, 10000)})
	if writeErr != nil || len(written) != 1 {
		t.Fatalf("写入样本: ids=%v err=%v", written, writeErr)
	}
	// listed、listErr 保存归属用户的样本列表与失败原因。
	listed, listErr := s.ResaleMarket.ListByKeyword(ctx, ownerID, "隔离关键词", 0)
	if listErr != nil || len(listed) != 1 {
		t.Fatalf("读取样本列表: %+v err=%v", listed, listErr)
	}

	// missing、missingErr 保存不存在主键的读取结果与失败原因。
	if missing, missingErr := s.ResaleMarket.Get(ctx, ownerID, 404); !errors.Is(missingErr, ErrNotFound) || missing != nil {
		t.Fatalf("不存在主键必须返回 ErrNotFound: got=%+v err=%v", missing, missingErr)
	}
	// foreign、foreignErr 保存跨用户读取结果与失败原因；必须与不存在完全同形。
	if foreign, foreignErr := s.ResaleMarket.Get(ctx, otherID, listed[0].ID); !errors.Is(foreignErr, ErrNotFound) || foreign != nil {
		t.Fatalf("跨用户读取必须返回 ErrNotFound: got=%+v err=%v", foreign, foreignErr)
	}
}

// TestResaleMarketGetPropagatesErrorAfterClose 验证数据库关闭后按主键读取原样返回错误，不静默成功。
func TestResaleMarketGetPropagatesErrorAfterClose(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是样本归属用户。
	userID := seedResaleUser(t, s, "market-get-closed")
	// written、writeErr 保存关闭前写入返回的新样本主键与失败原因。
	written, writeErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "关闭关键词",
		[]ResaleMarketSample{sampleResaleMarketSample("关闭关键词", 100, 10000)})
	if writeErr != nil || len(written) != 1 {
		t.Fatalf("写入样本: ids=%v err=%v", written, writeErr)
	}
	// listed、listErr 保存关闭前的样本列表与失败原因。
	listed, listErr := s.ResaleMarket.ListByKeyword(ctx, userID, "关闭关键词", 0)
	if listErr != nil || len(listed) != 1 {
		t.Fatalf("读取样本列表: %+v err=%v", listed, listErr)
	}
	// 提前关闭数据库，使后续调用全部命中连接错误。
	cleanup()

	// got、getErr 保存关闭后的读取结果与失败原因；错误不能被误判成 ErrNotFound。
	if got, getErr := s.ResaleMarket.Get(ctx, userID, listed[0].ID); getErr == nil || got != nil || errors.Is(getErr, ErrNotFound) {
		t.Fatalf("关闭后 Get 应报错且不得伪装成未命中: got=%+v err=%v", got, getErr)
	}
}

// TestResaleMarketReplaceKeywordSamplesClearsOnEmptyResult 验证本次搜索没有结果时清空该关键词的历史样本并返回空主键列表。
func TestResaleMarketReplaceKeywordSamplesClearsOnEmptyResult(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是样本归属用户。
	userID := seedResaleUser(t, s, "market-empty")
	// written、writeErr 保存首次写入返回的新样本主键与失败原因。
	written, writeErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "耳机", []ResaleMarketSample{
		sampleResaleMarketSample("耳机", 100, 5000),
		sampleResaleMarketSample("耳机", 200, 6000),
	})
	if writeErr != nil || len(written) != 2 {
		t.Fatalf("首次写入: ids=%v err=%v", written, writeErr)
	}

	// cleared、clearErr 保存空结果替换返回的主键列表与失败原因；清空不写入任何样本。
	cleared, clearErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "耳机", nil)
	if clearErr != nil || len(cleared) != 0 {
		t.Fatalf("空结果替换: ids=%v err=%v", cleared, clearErr)
	}
	// list、listErr 保存替换后的样本列表与失败原因。
	list, listErr := s.ResaleMarket.ListByKeyword(ctx, userID, "耳机", 0)
	if listErr != nil || len(list) != 0 {
		t.Fatalf("空结果替换后应没有样本: %+v err=%v", list, listErr)
	}
}

// TestResaleMarketReplaceKeywordSamplesIsAtomic 验证替换中途失败时旧样本整体保留，不会留下半批数据。
// 本用例依赖 SQLite 与 PostgreSQL 的金额 CHECK 约束；MySQL 方言按 00065 惯例不写 CHECK，金额非负由应用层保证。
func TestResaleMarketReplaceKeywordSamplesIsAtomic(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是样本归属用户。
	userID := seedResaleUser(t, s, "market-atomic")
	// seeded、seedErr 保存替换前旧样本写入返回的主键与失败原因。
	seeded, seedErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "显示器", []ResaleMarketSample{
		sampleResaleMarketSample("显示器", 100, 10000),
		sampleResaleMarketSample("显示器", 200, 12000),
		sampleResaleMarketSample("显示器", 300, 14000),
	})
	if seedErr != nil || len(seeded) != 3 {
		t.Fatalf("写入旧样本: ids=%v err=%v", seeded, seedErr)
	}

	// invalid 是在售价为负数的非法样本，写入时会触发金额 CHECK 约束。
	invalid := sampleResaleMarketSample("显示器", 400, -1)
	// batch 是「一条合法 + 一条非法」的替换批次，非法样本位于中途，用于证明失败前已写入的行会被回滚。
	batch := []ResaleMarketSample{sampleResaleMarketSample("显示器", 500, 20000), invalid}
	// written、replaceErr 保存替换返回的主键列表与失败原因；整体回滚时不得返回任何主键。
	written, replaceErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "显示器", batch)
	if replaceErr == nil || written != nil {
		t.Fatalf("含非法样本的替换应失败: ids=%v err=%v", written, replaceErr)
	}

	// list、listErr 保存失败后按关键词读取的样本与失败原因。
	list, listErr := s.ResaleMarket.ListByKeyword(ctx, userID, "显示器", 0)
	if listErr != nil {
		t.Fatalf("ListByKeyword: %v", listErr)
	}
	if len(list) != 3 {
		t.Fatalf("失败后旧样本必须原样保留，got %d: %+v", len(list), list)
	}
	// sample 是当前遍历的残留样本；采样时间晚于旧样本即说明失败批次污染了历史结果。
	for _, sample := range list {
		if sample.SampledAtUnix > 300 {
			t.Fatalf("失败批次不应写入任何新样本: %+v", sample)
		}
	}
}

// TestResaleMarketStatsByKeyword 验证按关键词统计的中位数、分位数、极值与包邮占比口径。
// 期望值全部按整数算术手工推算：分位数用最近秩法，中位数偶数取中间两项的向下取整平均。
func TestResaleMarketStatsByKeyword(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是样本归属用户。
	userID := seedResaleUser(t, s, "market-stats")

	// cases 是「名称、关键词、在售价、包邮下标、期望统计」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// keyword 是本用例独占的搜索关键词，避免用例之间互相替换样本。
		keyword string
		// prices 是本用例写入的在售价（单位分），按写入顺序给出且故意不排序。
		prices []int64
		// freeIndexes 是本用例中标记为包邮的样本下标。
		freeIndexes []int
		// want 是按统计口径推算出的期望结果。
		want ResaleMarketStats
	}{
		{
			name: "奇数样本取正中间", keyword: "奇数", prices: []int64{30000, 10000, 20000}, freeIndexes: []int{1},
			want: ResaleMarketStats{SampleCount: 3, MedianPriceCents: 20000, P25PriceCents: 10000, P75PriceCents: 20000, MinPriceCents: 10000, MaxPriceCents: 30000, FreeShippingRateBps: 3333},
		},
		{
			name: "偶数样本取中间两项平均", keyword: "偶数", prices: []int64{40000, 10000, 30000, 20000}, freeIndexes: []int{0, 3},
			want: ResaleMarketStats{SampleCount: 4, MedianPriceCents: 25000, P25PriceCents: 10000, P75PriceCents: 30000, MinPriceCents: 10000, MaxPriceCents: 40000, FreeShippingRateBps: 5000},
		},
		{
			name: "偶数样本中位数向下取整", keyword: "取整", prices: []int64{10002, 10001},
			want: ResaleMarketStats{SampleCount: 2, MedianPriceCents: 10001, P25PriceCents: 10001, P75PriceCents: 10001, MinPriceCents: 10001, MaxPriceCents: 10002, FreeShippingRateBps: 0},
		},
		{
			name: "五个样本的最近秩分位", keyword: "五样本", prices: []int64{50000, 10000, 40000, 20000, 30000}, freeIndexes: []int{1, 2, 3},
			want: ResaleMarketStats{SampleCount: 5, MedianPriceCents: 30000, P25PriceCents: 20000, P75PriceCents: 40000, MinPriceCents: 10000, MaxPriceCents: 50000, FreeShippingRateBps: 6000},
		},
		{
			name: "单条样本各指标相同", keyword: "单条", prices: []int64{8888}, freeIndexes: []int{0},
			want: ResaleMarketStats{SampleCount: 1, MedianPriceCents: 8888, P25PriceCents: 8888, P75PriceCents: 8888, MinPriceCents: 8888, MaxPriceCents: 8888, FreeShippingRateBps: 10000},
		},
		{
			name: "零价脏数据不参与统计", keyword: "脏数据", prices: []int64{0, 50000, 0, 70000}, freeIndexes: []int{0},
			want: ResaleMarketStats{SampleCount: 2, MedianPriceCents: 60000, P25PriceCents: 50000, P75PriceCents: 50000, MinPriceCents: 50000, MaxPriceCents: 70000, FreeShippingRateBps: 0},
		},
		{
			name: "全部为零价脏数据", keyword: "全脏", prices: []int64{0, 0},
			want: ResaleMarketStats{},
		},
	}
	// testCase 是当前遍历的统计用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// samples 是按用例构造的待写入样本。
			samples := make([]ResaleMarketSample, 0, len(testCase.prices))
			// index、priceCents 是当前样本在用例中的下标与在售价。
			for index, priceCents := range testCase.prices {
				// sample 是当前构造的样本，采样时间随下标递增以便区分写入顺序。
				sample := sampleResaleMarketSample(testCase.keyword, int64(100+index), priceCents)
				sample.FreeShipping = slices.Contains(testCase.freeIndexes, index)
				samples = append(samples, sample)
			}
			// written、writeErr 保存写入返回的新样本主键与失败原因。
			written, writeErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, testCase.keyword, samples)
			if writeErr != nil || len(written) != len(testCase.prices) {
				t.Fatalf("写入样本: ids=%v err=%v", written, writeErr)
			}
			// got、statsErr 保存统计结果与失败原因。
			got, statsErr := s.ResaleMarket.StatsByKeyword(ctx, userID, testCase.keyword)
			if statsErr != nil {
				t.Fatalf("StatsByKeyword: %v", statsErr)
			}
			if got != testCase.want {
				t.Fatalf("统计结果不符:\n got=%+v\nwant=%+v", got, testCase.want)
			}
		})
	}
}

// TestResaleMarketStatsByCategory 验证按类目聚合只统计该类目的样本，且与关键词统计共用同一口径。
func TestResaleMarketStatsByCategory(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是样本归属用户。
	userID := seedResaleUser(t, s, "market-category")

	// phones 是类目为「手机」的两条样本。
	phones := []ResaleMarketSample{sampleResaleMarketSample("手机", 100, 10000), sampleResaleMarketSample("手机", 200, 30000)}
	// phones[0] 标记为包邮，用于核对包邮占比。
	phones[0].FreeShipping = true
	// writtenPhones、phonesErr 保存手机类目样本写入返回的主键与失败原因。
	writtenPhones, phonesErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "手机关键词", phones)
	if phonesErr != nil || len(writtenPhones) != 2 {
		t.Fatalf("写入手机样本: ids=%v err=%v", writtenPhones, phonesErr)
	}
	// tablets 是类目为「平板」的一条样本。
	tablets := []ResaleMarketSample{sampleResaleMarketSample("平板关键词", 300, 90000)}
	tablets[0].Category = "平板"
	// writtenTablets、tabletsErr 保存平板类目样本写入返回的主键与失败原因。
	writtenTablets, tabletsErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "平板关键词", tablets)
	if tabletsErr != nil || len(writtenTablets) != 1 {
		t.Fatalf("写入平板样本: ids=%v err=%v", writtenTablets, tabletsErr)
	}

	// want 是手机类目的期望统计：两条样本的中位数为 20000，包邮占比 5000。
	want := ResaleMarketStats{SampleCount: 2, MedianPriceCents: 20000, P25PriceCents: 10000, P75PriceCents: 10000, MinPriceCents: 10000, MaxPriceCents: 30000, FreeShippingRateBps: 5000}
	// got、statsErr 保存按类目统计的结果与失败原因。
	got, statsErr := s.ResaleMarket.StatsByCategory(ctx, userID, "数码")
	if statsErr != nil {
		t.Fatalf("StatsByCategory: %v", statsErr)
	}
	if got != want {
		t.Fatalf("类目统计结果不符:\n got=%+v\nwant=%+v", got, want)
	}
	// tabletStats、tabletErr 保存平板类目的统计结果与失败原因。
	tabletStats, tabletErr := s.ResaleMarket.StatsByCategory(ctx, userID, "平板")
	if tabletErr != nil || tabletStats.SampleCount != 1 || tabletStats.MedianPriceCents != 90000 {
		t.Fatalf("平板类目统计异常: %+v err=%v", tabletStats, tabletErr)
	}
}

// TestResaleMarketStatsWithoutSamplesReturnZero 验证没有可统计样本时返回零值统计与 nil 错误。
func TestResaleMarketStatsWithoutSamplesReturnZero(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是样本归属用户。
	userID := seedResaleUser(t, s, "market-nostats")
	// written、writeErr 保存一条样本写入返回的主键与失败原因，用于确认库中确实有数据。
	written, writeErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "有样本", []ResaleMarketSample{sampleResaleMarketSample("有样本", 100, 10000)})
	if writeErr != nil || len(written) != 1 {
		t.Fatalf("写入样本: ids=%v err=%v", written, writeErr)
	}

	// keywordStats、keywordErr 保存未知关键词的统计结果与错误；应为零值且无错误。
	keywordStats, keywordErr := s.ResaleMarket.StatsByKeyword(ctx, userID, "不存在的关键词")
	if keywordErr != nil || keywordStats != (ResaleMarketStats{}) {
		t.Fatalf("未知关键词应返回零值统计与 nil: %+v err=%v", keywordStats, keywordErr)
	}
	// categoryStats、categoryErr 保存未知类目的统计结果与错误；应为零值且无错误。
	categoryStats, categoryErr := s.ResaleMarket.StatsByCategory(ctx, userID, "不存在的类目")
	if categoryErr != nil || categoryStats != (ResaleMarketStats{}) {
		t.Fatalf("未知类目应返回零值统计与 nil: %+v err=%v", categoryStats, categoryErr)
	}
}

// TestResaleMarketIsolatesUsers 验证样本与统计按用户隔离：替换、列表、类目与统计都不能跨用户。
func TestResaleMarketIsolatesUsers(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、otherID 是两条互不相干的归属用户。
	ownerID, otherID := seedResaleUser(t, s, "market-owner"), seedResaleUser(t, s, "market-other")

	// ownerSamples 是归属用户写入的两条样本。
	ownerSamples := []ResaleMarketSample{sampleResaleMarketSample("显卡", 100, 10000), sampleResaleMarketSample("显卡", 200, 20000)}
	// ownerWritten、ownerErr 保存归属用户写入返回的主键与失败原因。
	ownerWritten, ownerErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, ownerID, "显卡", ownerSamples)
	if ownerErr != nil || len(ownerWritten) != 2 {
		t.Fatalf("归属用户写入: ids=%v err=%v", ownerWritten, ownerErr)
	}
	// foreign 是归属字段故意写成他人值的样本，仓储必须以入参的用户与关键词为准。
	foreign := sampleResaleMarketSample("别人的关键词", 300, 99999)
	foreign.UserID = ownerID
	// otherWritten、otherErr 保存另一用户写入返回的主键与失败原因。
	otherWritten, otherErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, otherID, "显卡", []ResaleMarketSample{foreign})
	if otherErr != nil || len(otherWritten) != 1 {
		t.Fatalf("另一用户写入: ids=%v err=%v", otherWritten, otherErr)
	}

	// ownerList、ownerListErr 保存归属用户的样本列表与失败原因；另一用户的替换不得删掉它。
	ownerList, ownerListErr := s.ResaleMarket.ListByKeyword(ctx, ownerID, "显卡", 0)
	if ownerListErr != nil || len(ownerList) != 2 {
		t.Fatalf("归属用户应仍有 2 条样本: %+v err=%v", ownerList, ownerListErr)
	}
	// otherList、otherListErr 保存另一用户的样本列表与失败原因。
	otherList, otherListErr := s.ResaleMarket.ListByKeyword(ctx, otherID, "显卡", 0)
	if otherListErr != nil || len(otherList) != 1 {
		t.Fatalf("另一用户应只有自己的 1 条样本: %+v err=%v", otherList, otherListErr)
	}
	if otherList[0].UserID != otherID || otherList[0].Keyword != "显卡" || otherList[0].PriceCents != 99999 {
		t.Fatalf("样本归属必须以入参为准: %+v", otherList[0])
	}

	// ownerStats、ownerStatsErr 保存归属用户的统计结果与失败原因。
	ownerStats, ownerStatsErr := s.ResaleMarket.StatsByKeyword(ctx, ownerID, "显卡")
	if ownerStatsErr != nil || ownerStats.SampleCount != 2 || ownerStats.MedianPriceCents != 15000 {
		t.Fatalf("归属用户统计异常: %+v err=%v", ownerStats, ownerStatsErr)
	}
	// otherStats、otherStatsErr 保存另一用户的统计结果与失败原因。
	otherStats, otherStatsErr := s.ResaleMarket.StatsByKeyword(ctx, otherID, "显卡")
	if otherStatsErr != nil || otherStats.SampleCount != 1 || otherStats.MedianPriceCents != 99999 {
		t.Fatalf("另一用户统计异常: %+v err=%v", otherStats, otherStatsErr)
	}
	// otherCategories、otherCategoriesErr 保存另一用户的类目列表与失败原因；不得看到归属用户的类目。
	otherCategories, otherCategoriesErr := s.ResaleMarket.ListCategories(ctx, otherID)
	if otherCategoriesErr != nil || !slices.Equal(otherCategories, []string{"数码"}) {
		t.Fatalf("另一用户类目列表异常: %v err=%v", otherCategories, otherCategoriesErr)
	}
}

// TestResaleMarketListCategoriesDedupesAndSorts 验证类目列表去重、排除空类目并按字节序排序。
func TestResaleMarketListCategoriesDedupesAndSorts(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是样本归属用户。
	userID := seedResaleUser(t, s, "market-categories")
	// emptyCategories、emptyErr 保存尚无样本时的类目列表与失败原因。
	emptyCategories, emptyErr := s.ResaleMarket.ListCategories(ctx, userID)
	if emptyErr != nil || len(emptyCategories) != 0 {
		t.Fatalf("尚无样本时类目列表应为空: %v err=%v", emptyCategories, emptyErr)
	}

	// samples 是类目故意重复、含空类目且顺序打乱的样本集合。
	samples := []ResaleMarketSample{
		sampleResaleMarketSample("混合关键词", 100, 10000),
		sampleResaleMarketSample("混合关键词", 200, 20000),
		sampleResaleMarketSample("混合关键词", 300, 30000),
		sampleResaleMarketSample("混合关键词", 400, 40000),
		sampleResaleMarketSample("混合关键词", 500, 50000),
	}
	// categories 是按写入顺序给出的类目文本；空串代表搜索结果给不出类目。
	categories := []string{"手机", "电脑", "手机", "", "apple"}
	// index 是当前样本的下标。
	for index := range samples {
		samples[index].Category = categories[index]
	}
	// written、writeErr 保存写入返回的新样本主键与失败原因。
	written, writeErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "混合关键词", samples)
	if writeErr != nil || len(written) != len(samples) {
		t.Fatalf("写入样本: ids=%v err=%v", written, writeErr)
	}

	// got、gotErr 保存类目列表与失败原因；期望按字节序升序且不含空类目。
	got, gotErr := s.ResaleMarket.ListCategories(ctx, userID)
	if gotErr != nil {
		t.Fatalf("ListCategories: %v", gotErr)
	}
	// want 是去重并按字节序排序后的期望类目列表。
	want := []string{"apple", "手机", "电脑"}
	if !slices.Equal(got, want) {
		t.Fatalf("类目列表不符:\n got=%v\nwant=%v", got, want)
	}
}

// TestResaleMarketListByKeywordAppliesLimitBounds 验证列表条数的默认值、硬上限与显式条数，并保持采样时间倒序。
func TestResaleMarketListByKeywordAppliesLimitBounds(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是样本归属用户。
	userID := seedResaleUser(t, s, "market-limit")

	// total 是本用例写入的样本总数，超过硬上限以便同时验证默认值与截断。
	total := resaleMarketSampleMaxLimit + 1
	// samples 是采样时间随下标递增的样本集合。
	samples := make([]ResaleMarketSample, 0, total)
	// index 是当前样本的下标。
	for index := 0; index < total; index++ {
		samples = append(samples, sampleResaleMarketSample("批量关键词", int64(index+1), int64(1000+index)))
	}
	// written、writeErr 保存写入返回的新样本主键与失败原因。
	written, writeErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "批量关键词", samples)
	if writeErr != nil || len(written) != total {
		t.Fatalf("写入批量样本: ids=%v err=%v", written, writeErr)
	}

	// cases 是「名称、请求条数、期望返回条数」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// limit 是调用方请求的返回条数。
		limit int
		// wantCount 是收敛后的期望返回条数。
		wantCount int
	}{
		{name: "未指定条数用默认值", limit: 0, wantCount: resaleMarketSampleDefaultLimit},
		{name: "负数条数用默认值", limit: -5, wantCount: resaleMarketSampleDefaultLimit},
		{name: "超过硬上限被截断", limit: resaleMarketSampleMaxLimit + 500, wantCount: resaleMarketSampleMaxLimit},
		{name: "显式条数生效", limit: 5, wantCount: 5},
	}
	// testCase 是当前遍历的条数用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// list、listErr 保存当前条数请求下的样本列表与失败原因。
			list, listErr := s.ResaleMarket.ListByKeyword(ctx, userID, "批量关键词", testCase.limit)
			if listErr != nil {
				t.Fatalf("ListByKeyword(limit=%d): %v", testCase.limit, listErr)
			}
			if len(list) != testCase.wantCount {
				t.Fatalf("limit=%d 应返回 %d 条，got %d", testCase.limit, testCase.wantCount, len(list))
			}
			// newest 是采样时间最新的样本，倒序返回时必须排在首位。
			newest := samples[total-1]
			if list[0].SampledAtUnix != newest.SampledAtUnix || list[0].PriceCents != newest.PriceCents {
				t.Fatalf("倒序返回异常，首条应为最新样本: %+v", list[0])
			}
		})
	}
}

// TestResaleMarketForeignKeyAndCascade 验证外键拒绝指向不存在用户的样本，并在删除用户时级联清理样本。
func TestResaleMarketForeignKeyAndCascade(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是样本归属用户。
	userID := seedResaleUser(t, s, "market-fk")
	// written、writeErr 保存指向不存在用户时返回的主键列表与失败原因；外键必须拒绝且不得返回任何主键。
	written, writeErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, 999999, "外键关键词", []ResaleMarketSample{sampleResaleMarketSample("外键关键词", 100, 10000)})
	if writeErr == nil || written != nil {
		t.Fatalf("外键应拒绝不存在的用户: ids=%v err=%v", written, writeErr)
	}
	// seeded、seedErr 保存合法用户写入返回的主键与失败原因。
	seeded, seedErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "外键关键词", []ResaleMarketSample{sampleResaleMarketSample("外键关键词", 100, 10000)})
	if seedErr != nil || len(seeded) != 1 {
		t.Fatalf("写入合法样本: ids=%v err=%v", seeded, seedErr)
	}

	// deleteErr 保存直接删除用户行的数据库错误，用于触发外键级联。
	if _, deleteErr := s.DB.ExecContext(ctx, `DELETE FROM users WHERE id=?`, userID); deleteErr != nil {
		t.Fatalf("删除用户: %v", deleteErr)
	}
	// remaining 保存级联后的残留样本行数。
	var remaining int
	// countErr 保存残留行数的查询错误。
	if countErr := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_market_samples WHERE user_id=?`, userID).Scan(&remaining); countErr != nil {
		t.Fatalf("统计残留行数: %v", countErr)
	}
	if remaining != 0 {
		t.Fatalf("删除用户后应级联清理样本，残留 %d 行", remaining)
	}
}

// TestResaleMarketPropagatesErrorsAfterClose 验证数据库关闭后各方法原样返回错误，不静默成功。
func TestResaleMarketPropagatesErrorsAfterClose(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是样本归属用户。
	userID := seedResaleUser(t, s, "market-closed")
	// written、writeErr 保存关闭前写入返回的新样本主键与失败原因。
	written, writeErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "关闭关键词", []ResaleMarketSample{sampleResaleMarketSample("关闭关键词", 100, 10000)})
	if writeErr != nil || len(written) != 1 {
		t.Fatalf("写入样本: ids=%v err=%v", written, writeErr)
	}
	// 提前关闭数据库，使后续调用全部命中连接错误。
	cleanup()

	// replaced、replaceErr 保存关闭后替换返回的主键列表与错误；连接失败时不得返回任何主键。
	if replaced, replaceErr := s.ResaleMarket.ReplaceKeywordSamples(ctx, userID, "关闭关键词", []ResaleMarketSample{sampleResaleMarketSample("关闭关键词", 200, 20000)}); replaceErr == nil || replaced != nil {
		t.Fatalf("关闭后替换应报错: ids=%v err=%v", replaced, replaceErr)
	}
	// list、listErr 保存关闭后的列表结果与失败原因。
	if list, listErr := s.ResaleMarket.ListByKeyword(ctx, userID, "关闭关键词", 0); listErr == nil || list != nil {
		t.Fatalf("关闭后列表应报错: %+v err=%v", list, listErr)
	}
	// categories、categoriesErr 保存关闭后的类目列表与失败原因。
	if categories, categoriesErr := s.ResaleMarket.ListCategories(ctx, userID); categoriesErr == nil || categories != nil {
		t.Fatalf("关闭后类目列表应报错: %v err=%v", categories, categoriesErr)
	}
	// keywordStats、keywordErr 保存关闭后的关键词统计与失败原因。
	if keywordStats, keywordErr := s.ResaleMarket.StatsByKeyword(ctx, userID, "关闭关键词"); keywordErr == nil || keywordStats != (ResaleMarketStats{}) {
		t.Fatalf("关闭后关键词统计应报错: %+v err=%v", keywordStats, keywordErr)
	}
	// categoryStats、categoryErr 保存关闭后的类目统计与失败原因。
	if categoryStats, categoryErr := s.ResaleMarket.StatsByCategory(ctx, userID, "数码"); categoryErr == nil || categoryStats != (ResaleMarketStats{}) {
		t.Fatalf("关闭后类目统计应报错: %+v err=%v", categoryStats, categoryErr)
	}
}
