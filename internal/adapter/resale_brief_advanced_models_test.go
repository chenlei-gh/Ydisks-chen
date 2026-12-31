package adapter

import (
	"context"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// TestResaleBriefRepositoryDenoiseBatchSeries 验证去噪批次序列的精确总数、新→旧反转为旧→新、
// 逐字段映射、用户隔离与空关键词非 nil 空切片。
func TestResaleBriefRepositoryDenoiseBatchSeries(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 控制造数与查询的生命周期。
	ctx := context.Background()
	// userID 是批次归属的主用户。
	userID := seedResaleAdapterUser(t, store, "brief-series-user")
	// otherUserID 是隔离对照用户，其同关键词批次不得混入主用户序列。
	otherUserID := seedResaleAdapterUser(t, store, "brief-series-other")
	// repo 是被测的简报仓储适配器。
	repo := NewResaleBriefRepository(store)
	// fixtures 是按采样时间升序排列的三个批次，中间一批标记为规则降级。
	fixtures := []db.ResaleDenoiseBatch{
		{UserID: userID, Keyword: "相机", SampleCount: 12, KeptCount: 9, MedianCents: 100, LatestSampledAtUnix: 1000, CreatedAtUnix: 9000},
		{UserID: userID, Keyword: "相机", SampleCount: 14, KeptCount: 10, MedianCents: 200, LatestSampledAtUnix: 2000, Degraded: true, CreatedAtUnix: 9001},
		{UserID: userID, Keyword: "相机", SampleCount: 16, KeptCount: 11, MedianCents: 300, LatestSampledAtUnix: 3000, CreatedAtUnix: 9002},
	}
	// batch 是当前待落库的批次摘要。
	for _, batch := range fixtures {
		// inserted、appendErr 是幂等追加的首次插入标记与失败原因。
		inserted, appendErr := store.ResaleDenoiseBatches.AppendBatch(ctx, batch)
		if appendErr != nil {
			t.Fatalf("追加去噪批次失败: %v", appendErr)
		}
		if !inserted {
			t.Fatalf("不同采样时间的批次必须首次插入: %+v", batch)
		}
	}
	// otherInserted、otherErr 是对照用户同关键词批次的首次插入标记与失败原因。
	otherInserted, otherErr := store.ResaleDenoiseBatches.AppendBatch(ctx, db.ResaleDenoiseBatch{
		UserID: otherUserID, Keyword: "相机", SampleCount: 5, KeptCount: 4, MedianCents: 999, LatestSampledAtUnix: 1500, CreatedAtUnix: 9100,
	})
	if otherErr != nil || !otherInserted {
		t.Fatalf("对照用户批次写入失败: inserted=%v err=%v", otherInserted, otherErr)
	}
	// total、points、seriesErr 是批次精确总数、旧→新序列与查询失败原因。
	total, points, seriesErr := repo.GetDenoiseBatchSeries(ctx, userID, "相机")
	if seriesErr != nil {
		t.Fatalf("查询去噪批次序列失败: %v", seriesErr)
	}
	if total != 3 {
		t.Fatalf("批次精确总数应为 3（不含对照用户），实际 %d", total)
	}
	if points == nil || len(points) != 3 {
		t.Fatalf("批次序列必须非 nil 且含 3 个点，实际 %#v", points)
	}
	// expected 是按旧→新顺序的逐点期望值，用于锁定反转顺序与全部字段映射。
	expected := []resaleapp.DenoiseBatchPoint{
		{MedianCents: 100, LatestSampledAtUnix: 1000, CreatedAtUnix: 9000, Degraded: false},
		{MedianCents: 200, LatestSampledAtUnix: 2000, CreatedAtUnix: 9001, Degraded: true},
		{MedianCents: 300, LatestSampledAtUnix: 3000, CreatedAtUnix: 9002, Degraded: false},
	}
	// idx 是当前逐点比对的序列下标。
	for idx := range points {
		if points[idx] != expected[idx] {
			t.Fatalf("第 %d 个批次点映射错误: got %+v want %+v", idx, points[idx], expected[idx])
		}
	}
	// emptyTotal、emptyPoints、emptyErr 是无数据关键词的总数、序列与失败原因。
	emptyTotal, emptyPoints, emptyErr := repo.GetDenoiseBatchSeries(ctx, userID, "无此关键词")
	if emptyErr != nil {
		t.Fatalf("空关键词查询失败: %v", emptyErr)
	}
	if emptyTotal != 0 || emptyPoints == nil || len(emptyPoints) != 0 {
		t.Fatalf("无数据时必须返回 0 与非 nil 空切片: total=%d points=%#v", emptyTotal, emptyPoints)
	}
}

// TestResaleBriefRepositoryDenoiseBatchSeriesWindowCap 验证超过 60 批时总数仍精确、
// 窗口只保留最近 60 批且反转为旧→新后首尾采样时间正确。
func TestResaleBriefRepositoryDenoiseBatchSeriesWindowCap(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 控制造数与查询的生命周期。
	ctx := context.Background()
	// userID 是批次归属用户。
	userID := seedResaleAdapterUser(t, store, "brief-cap-user")
	// repo 是被测的简报仓储适配器。
	repo := NewResaleBriefRepository(store)
	// i 是批次序号，采样时间与中位数随序号递增，模拟连续 65 次去噪。
	for i := int64(0); i < 65; i++ {
		// inserted、appendErr 是当前批次的首次插入标记与失败原因。
		inserted, appendErr := store.ResaleDenoiseBatches.AppendBatch(ctx, db.ResaleDenoiseBatch{
			UserID: userID, Keyword: "镜头", SampleCount: 6, KeptCount: 5,
			MedianCents: 100 + i, LatestSampledAtUnix: 1000 + i, CreatedAtUnix: 9000 + i,
		})
		if appendErr != nil || !inserted {
			t.Fatalf("第 %d 批写入失败: inserted=%v err=%v", i, inserted, appendErr)
		}
	}
	// total、points、seriesErr 是精确总数、窗口截断后的序列与失败原因。
	total, points, seriesErr := repo.GetDenoiseBatchSeries(ctx, userID, "镜头")
	if seriesErr != nil {
		t.Fatalf("查询去噪批次序列失败: %v", seriesErr)
	}
	if total != 65 {
		t.Fatalf("批次精确总数应为 65，实际 %d", total)
	}
	if len(points) != resaleapp.BOCPDMaxWindowBatches {
		t.Fatalf("窗口必须截断为最近 %d 批，实际 %d", resaleapp.BOCPDMaxWindowBatches, len(points))
	}
	if points[0].LatestSampledAtUnix != 1005 || points[0].MedianCents != 105 {
		t.Fatalf("窗口最旧点应为第 6 批（采样 1005、中位数 105），实际 %+v", points[0])
	}
	// last 是窗口内最新批次点，应为第 65 批。
	last := points[len(points)-1]
	if last.LatestSampledAtUnix != 1064 || last.MedianCents != 164 {
		t.Fatalf("窗口最新点应为第 65 批（采样 1064、中位数 164），实际 %+v", last)
	}
	// idx 是当前检查采样时间严格递增的下标。
	for idx := 1; idx < len(points); idx++ {
		if points[idx].LatestSampledAtUnix <= points[idx-1].LatestSampledAtUnix {
			t.Fatalf("窗口序列必须按采样时间严格升序: 下标 %d 处 %+v 不晚于 %+v", idx, points[idx-1], points[idx])
		}
	}
}

// TestResaleBriefRepositoryLiquidityObservations 验证已售段与右删失段的 KM 观测合并、
// 时长计算、类别映射、非 nil 保证与空用户空切片。
func TestResaleBriefRepositoryLiquidityObservations(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 控制造数与查询的生命周期。
	ctx := context.Background()
	// userID 是观测归属用户。
	userID := seedResaleAdapterUser(t, store, "brief-liquidity-user")
	// repo 是被测的简报仓储适配器。
	repo := NewResaleBriefRepository(store)
	// soldPurchaseID 是已售采购单：上架 1000、成交 1900，期望观测时长 900 秒且非右删失。
	soldPurchaseID := createBriefPurchase(t, store, db.ResalePurchase{
		UserID: userID, Title: "已售相机", Category: "数码", Status: "sold",
		BoughtAtUnix: 800, ListedAtUnix: 1000, CreatedAtUnix: 800, UpdatedAtUnix: 1900,
	})
	createBriefSale(t, store, db.ResaleSale{
		UserID: userID, PurchaseID: soldPurchaseID, OrderID: "liq-ord-1", CookieID: "cid", ItemID: "liq-item-1",
		AmountCents: 18000, Quantity: "1", OrderStatus: "已完成", SoldAtUnix: 1900, CreatedAtUnix: 1900, UpdatedAtUnix: 1900,
	})
	// listedPurchaseID 是仍在售采购单：上架 2000，观察时刻 5000 时右删失时长 3000 秒。
	listedPurchaseID := createBriefPurchase(t, store, db.ResalePurchase{
		UserID: userID, Title: "在售镜头", Category: "家电", Status: "listed",
		BoughtAtUnix: 1500, ListedAtUnix: 2000, CreatedAtUnix: 1500, UpdatedAtUnix: 2500,
	})
	// abandonedPurchaseID 是已放弃采购单：上架 3000、更新 4000，右删失时长按更新时间计算为 1000 秒。
	abandonedPurchaseID := createBriefPurchase(t, store, db.ResalePurchase{
		UserID: userID, Title: "下架图书", Category: "图书", Status: "abandoned",
		BoughtAtUnix: 2800, ListedAtUnix: 3000, CreatedAtUnix: 2800, UpdatedAtUnix: 4000,
	})
	if listedPurchaseID <= 0 || abandonedPurchaseID <= 0 {
		t.Fatalf("造数主键必须为正: listed=%d abandoned=%d", listedPurchaseID, abandonedPurchaseID)
	}
	// rows、listErr 是合并后的观测切片与查询失败原因。
	rows, listErr := repo.ListLiquidityObservations(ctx, userID, 5000)
	if listErr != nil {
		t.Fatalf("查询流动性观测失败: %v", listErr)
	}
	if rows == nil || len(rows) != 3 {
		t.Fatalf("观测切片必须非 nil 且含 3 条，实际 %#v", rows)
	}
	// seen 按观测值聚合出现次数，逐条核对期望观测恰好出现一次，不依赖两段的合并顺序。
	seen := map[resaleapp.LiquidityRow]int{}
	// row 是当前待聚合的观测行。
	for _, row := range rows {
		seen[row]++
	}
	// expected 是三条期望观测：已售 900 秒、在售右删失 3000 秒、放弃右删失 1000 秒。
	expected := []resaleapp.LiquidityRow{
		{Category: "数码", ElapsedSeconds: 900, Censored: false},
		{Category: "家电", ElapsedSeconds: 3000, Censored: true},
		{Category: "图书", ElapsedSeconds: 1000, Censored: true},
	}
	// want 是当前待核对的期望观测。
	for _, want := range expected {
		if seen[want] != 1 {
			t.Fatalf("观测 %+v 应恰好出现一次，实际 %d（全部观测: %#v）", want, seen[want], rows)
		}
	}
	// emptyRows、emptyErr 是无数据用户的观测切片与失败原因。
	emptyRows, emptyErr := repo.ListLiquidityObservations(ctx, userID+999, 5000)
	if emptyErr != nil {
		t.Fatalf("空用户查询失败: %v", emptyErr)
	}
	if emptyRows == nil || len(emptyRows) != 0 {
		t.Fatalf("空用户必须返回非 nil 空切片: %#v", emptyRows)
	}
}

// TestResaleBriefRepositoryCategoryConcessionSamples 验证让幅样本含退货行、按成交时间倒序取最近 limit 条、
// 总数为全部成交行精确数、limit 为 0 时返回非 nil 空切片但总数仍精确。
func TestResaleBriefRepositoryCategoryConcessionSamples(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 控制造数与查询的生命周期。
	ctx := context.Background()
	// userID 是样本归属用户。
	userID := seedResaleAdapterUser(t, store, "brief-concession-user")
	// repo 是被测的简报仓储适配器。
	repo := NewResaleBriefRepository(store)
	// digitalID 是期望价 200 元的数码采购单，配套一笔成交 180 元的未退货成交。
	digitalID := createBriefPurchase(t, store, db.ResalePurchase{
		UserID: userID, Title: "二手显示器", Category: "数码",
		BuyPriceCents: 10000, ExpectedPriceCents: 20000, Status: "sold",
		BoughtAtUnix: 900, ListedAtUnix: 1000, CreatedAtUnix: 900, UpdatedAtUnix: 2000,
	})
	createBriefSale(t, store, db.ResaleSale{
		UserID: userID, PurchaseID: digitalID, OrderID: "conc-1", CookieID: "cid", ItemID: "conc-item-1",
		AmountCents: 18000, Quantity: "1", OrderStatus: "已完成", SoldAtUnix: 2000, CreatedAtUnix: 2000, UpdatedAtUnix: 2000,
	})
	// applianceID 是期望价 160 元的家电采购单，配套一笔成交 150 元的已退货成交且成交时间更晚。
	applianceID := createBriefPurchase(t, store, db.ResalePurchase{
		UserID: userID, Title: "二手风扇", Category: "家电",
		BuyPriceCents: 8000, ExpectedPriceCents: 16000, Status: "sold",
		BoughtAtUnix: 1900, ListedAtUnix: 2000, CreatedAtUnix: 1900, UpdatedAtUnix: 3000,
	})
	createBriefSale(t, store, db.ResaleSale{
		UserID: userID, PurchaseID: applianceID, OrderID: "conc-2", CookieID: "cid", ItemID: "conc-item-2",
		AmountCents: 15000, Quantity: "1", OrderStatus: "已完成", Returned: true, SoldAtUnix: 3000, CreatedAtUnix: 3000, UpdatedAtUnix: 3000,
	})
	// samples、total、listErr 是最近 1 条让幅样本、全部成交精确总数与失败原因。
	samples, total, listErr := repo.ListCategoryConcessionSamples(ctx, userID, 1)
	if listErr != nil {
		t.Fatalf("查询让幅样本失败: %v", listErr)
	}
	if total != 2 {
		t.Fatalf("让幅样本总数应含退货行共 2 条，实际 %d", total)
	}
	if samples == nil || len(samples) != 1 {
		t.Fatalf("limit=1 必须返回非 nil 单条样本，实际 %#v", samples)
	}
	// newest 是最近成交样本，必须是成交时间更晚的已退货家电行。
	newest := samples[0]
	if newest.Category != "家电" || newest.AmountCents != 15000 || newest.ExpectedPriceCents != 16000 || !newest.Returned {
		t.Fatalf("最近样本字段映射错误: %+v", newest)
	}
	// allSamples、allTotal、allErr 是全量样本、总数与失败原因。
	allSamples, allTotal, allErr := repo.ListCategoryConcessionSamples(ctx, userID, 10)
	if allErr != nil {
		t.Fatalf("查询全量让幅样本失败: %v", allErr)
	}
	if allTotal != 2 || allSamples == nil || len(allSamples) != 2 {
		t.Fatalf("全量样本应为 2 条且非 nil: total=%d samples=%#v", allTotal, allSamples)
	}
	if allSamples[1] != (resaleapp.CategorySaleSample{Category: "数码", AmountCents: 18000, ExpectedPriceCents: 20000, Returned: false}) {
		t.Fatalf("次新样本必须是未退货数码行: %+v", allSamples[1])
	}
	// zeroSamples、zeroTotal、zeroErr 是 limit 为 0 时的空样本、总数与失败原因。
	zeroSamples, zeroTotal, zeroErr := repo.ListCategoryConcessionSamples(ctx, userID, 0)
	if zeroErr != nil {
		t.Fatalf("limit=0 查询失败: %v", zeroErr)
	}
	if zeroSamples == nil || len(zeroSamples) != 0 || zeroTotal != 2 {
		t.Fatalf("limit=0 必须返回非 nil 空切片且总数仍精确: total=%d samples=%#v", zeroTotal, zeroSamples)
	}
}

// TestResaleBriefRepositorySoldProfitSamples 验证利润样本只含未退货成交、成本字段逐项映射、
// limit 为 0 与空用户均返回非 nil 空切片。
func TestResaleBriefRepositorySoldProfitSamples(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 控制造数与查询的生命周期。
	ctx := context.Background()
	// userID 是样本归属用户。
	userID := seedResaleAdapterUser(t, store, "brief-profit-user")
	// repo 是被测的简报仓储适配器。
	repo := NewResaleBriefRepository(store)
	// purchaseID 是成本字段齐全的采购单，配套一笔未退货与一笔已退货成交。
	purchaseID := createBriefPurchase(t, store, db.ResalePurchase{
		UserID: userID, Title: "二手显示器", Category: "数码",
		BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 800, Status: "sold",
		BoughtAtUnix: 900, ListedAtUnix: 1000, CreatedAtUnix: 900, UpdatedAtUnix: 3000,
	})
	createBriefSale(t, store, db.ResaleSale{
		UserID: userID, PurchaseID: purchaseID, OrderID: "profit-1", CookieID: "cid", ItemID: "profit-item-1",
		AmountCents: 18000, Quantity: "1", OrderStatus: "已完成", SoldAtUnix: 2000, CreatedAtUnix: 2000, UpdatedAtUnix: 2000,
	})
	createBriefSale(t, store, db.ResaleSale{
		UserID: userID, PurchaseID: purchaseID, OrderID: "profit-2", CookieID: "cid", ItemID: "profit-item-2",
		AmountCents: 15000, Quantity: "1", OrderStatus: "已完成", Returned: true, SoldAtUnix: 3000, CreatedAtUnix: 3000, UpdatedAtUnix: 3000,
	})
	// samples、listErr 是未退货利润样本与查询失败原因。
	samples, listErr := repo.ListSoldProfitSamples(ctx, userID, 10)
	if listErr != nil {
		t.Fatalf("查询利润样本失败: %v", listErr)
	}
	if samples == nil || len(samples) != 1 {
		t.Fatalf("利润样本必须非 nil 且只含未退货成交 1 条，实际 %#v", samples)
	}
	if samples[0] != (resaleapp.SoldProfitSample{Category: "数码", AmountCents: 18000, BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 800}) {
		t.Fatalf("利润样本成本字段映射错误: %+v", samples[0])
	}
	// zeroSamples、zeroErr 是 limit 为 0 时的空切片与失败原因。
	zeroSamples, zeroErr := repo.ListSoldProfitSamples(ctx, userID, 0)
	if zeroErr != nil {
		t.Fatalf("limit=0 查询失败: %v", zeroErr)
	}
	if zeroSamples == nil || len(zeroSamples) != 0 {
		t.Fatalf("limit=0 必须返回非 nil 空切片: %#v", zeroSamples)
	}
	// emptySamples、emptyErr 是无数据用户的空切片与失败原因。
	emptySamples, emptyErr := repo.ListSoldProfitSamples(ctx, userID+999, 10)
	if emptyErr != nil {
		t.Fatalf("空用户查询失败: %v", emptyErr)
	}
	if emptySamples == nil || len(emptySamples) != 0 {
		t.Fatalf("空用户必须返回非 nil 空切片: %#v", emptySamples)
	}
}

// TestResaleBriefRepositoryListedCandidatesForMVT 验证在售候选只含 listed 且上架时间有效的采购单、
// 按上架时间升序、价格字段逐项映射、总数精确与 limit 为 0 的非 nil 空切片。
func TestResaleBriefRepositoryListedCandidatesForMVT(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 控制造数与查询的生命周期。
	ctx := context.Background()
	// userID 是候选归属用户。
	userID := seedResaleAdapterUser(t, store, "brief-mvt-user")
	// repo 是被测的简报仓储适配器。
	repo := NewResaleBriefRepository(store)
	// earlyID 是上架最早的在售候选，全部价格字段用于核对逐项映射。
	earlyID := createBriefPurchase(t, store, db.ResalePurchase{
		UserID: userID, Title: "早起在售", Category: "数码", Status: "listed",
		BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 800,
		ExpectedPriceCents: 18000, FloorPriceCents: 14000,
		BoughtAtUnix: 900, ListedAtUnix: 1000, CreatedAtUnix: 900, UpdatedAtUnix: 1000,
	})
	// lateID 是上架较晚的在售候选，用于核对升序排列。
	lateID := createBriefPurchase(t, store, db.ResalePurchase{
		UserID: userID, Title: "晚起在售", Category: "家电", Status: "listed",
		ExpectedPriceCents: 16000, ListedAtUnix: 2000, CreatedAtUnix: 1900, UpdatedAtUnix: 2000,
	})
	// soldID 是已售采购单，不得入选在售候选。
	soldID := createBriefPurchase(t, store, db.ResalePurchase{
		UserID: userID, Title: "已售", Category: "数码", Status: "sold",
		ListedAtUnix: 500, CreatedAtUnix: 400, UpdatedAtUnix: 600,
	})
	if lateID <= 0 || soldID <= 0 {
		t.Fatalf("造数主键必须为正: late=%d sold=%d", lateID, soldID)
	}
	// candidates、total、listErr 是在售候选、在售精确总数与失败原因；nowUnix 被实现忽略，传任意值。
	candidates, total, listErr := repo.ListListedCandidatesForMVT(ctx, userID, 9999999, 10)
	if listErr != nil {
		t.Fatalf("查询在售候选失败: %v", listErr)
	}
	if total != 2 {
		t.Fatalf("在售总数应为 2（不含已售），实际 %d", total)
	}
	if candidates == nil || len(candidates) != 2 {
		t.Fatalf("候选切片必须非 nil 且含 2 条，实际 %#v", candidates)
	}
	// first 是上架最早的候选，必须逐字段映射采购单价格与时间。
	first := candidates[0]
	if first != (resaleapp.ListedCandidateRow{
		PurchaseID: earlyID, Title: "早起在售", Category: "数码", ListedAtUnix: 1000,
		ExpectedPriceCents: 18000, FloorPriceCents: 14000, BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 800,
	}) {
		t.Fatalf("最早候选字段映射错误: %+v", first)
	}
	if candidates[1].PurchaseID != lateID {
		t.Fatalf("次早候选应为晚起在售单 %d，实际 %d", lateID, candidates[1].PurchaseID)
	}
	// zeroCandidates、zeroTotal、zeroErr 是 limit 为 0 时的空候选、总数与失败原因。
	zeroCandidates, zeroTotal, zeroErr := repo.ListListedCandidatesForMVT(ctx, userID, 9999999, 0)
	if zeroErr != nil {
		t.Fatalf("limit=0 查询失败: %v", zeroErr)
	}
	if zeroCandidates == nil || len(zeroCandidates) != 0 || zeroTotal != 2 {
		t.Fatalf("limit=0 必须返回非 nil 空切片且总数仍精确: total=%d candidates=%#v", zeroTotal, zeroCandidates)
	}
}
