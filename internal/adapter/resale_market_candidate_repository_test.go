package adapter

import (
	"context"
	"errors"
	"strings"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// adapterSampleMarketSample 返回一条字段齐全的应用层行情样本。
// userID 是样本归属用户；keyword 是触发本次搜索的关键词。
func adapterSampleMarketSample(userID int64, keyword string) resaleapp.MarketSample {
	return resaleapp.MarketSample{
		UserID: userID, Keyword: keyword, Category: "手机数码", ItemID: "item-1", Title: "二手显示器",
		PriceCents: 12000, ShippingCents: 500, FreeShipping: false, WantCount: 12, SoldCount: 3,
		ConditionText: "95 新", SellerID: "seller-1", DetailURL: "https://example.test/item/1",
		ImageURL: "https://example.test/img/1.png", SampledAtUnix: 1700000000, CreatedAtUnix: 1700000100,
	}
}

// adapterSampleCandidate 返回一条带解析结果的应用层候选。
// userID 是候选归属用户。
func adapterSampleCandidate(userID int64) resaleapp.Candidate {
	return resaleapp.Candidate{
		UserID: userID, RawText: "卖家原文：显示器 95 新，配件齐全",
		Parsed: resaleapp.ParsedCandidate{
			Category: "数码", Brand: "戴尔", Model: "U2419H", Condition: "95 新", Accessories: "原装线",
			FreeShipping: true, AskPriceCents: 60000, AskShippingCents: 0, SourceItemID: "src-1",
			SourceURL:  "https://example.test/item/1",
			Confidence: map[string]string{"brand": "high", "askPriceYuan": "medium"},
			Notes:      []string{"待人工核对：图文是否一致"},
		},
		CreatedAtUnix: 1700000100, UpdatedAtUnix: 1700000200,
	}
}

// TestResaleMarketRepositoryRejectsUninitializedStore 验证未装配时所有方法都拒绝，不触碰数据库。
func TestResaleMarketRepositoryRejectsUninitializedStore(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// cases 是「名称、仓储实例」组合，覆盖空指针、空 store 与缺失表入口三种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// repository 是待测仓储实例。
		repository *ResaleMarketRepository
	}{
		{name: "空指针仓储", repository: nil},
		{name: "空 store", repository: NewResaleMarketRepository(nil)},
		{name: "store 缺少表入口", repository: NewResaleMarketRepository(&db.Store{})},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// repository 是当前待测仓储。
			repository := testCase.repository
			// written、replaceErr 保存整批替换返回的主键列表与失败原因；未装配时必须拒绝且不得返回任何主键。
			if written, replaceErr := repository.ReplaceKeywordSamples(ctx, 1, "显示器", nil); replaceErr == nil || written != nil {
				t.Fatalf("ReplaceKeywordSamples 应拒绝，got %v err=%v", written, replaceErr)
			}
			// samples、listErr 保存列表结果与失败原因。
			if samples, listErr := repository.ListByKeyword(ctx, 1, "显示器", 0); listErr == nil || samples != nil {
				t.Fatalf("ListByKeyword 应拒绝，got %+v err=%v", samples, listErr)
			}
			// categories、categoryErr 保存类目列表与失败原因。
			if categories, categoryErr := repository.ListCategories(ctx, 1); categoryErr == nil || categories != nil {
				t.Fatalf("ListCategories 应拒绝，got %+v err=%v", categories, categoryErr)
			}
			// keywordStats、keywordErr 保存关键词统计与失败原因。
			if keywordStats, keywordErr := repository.StatsByKeyword(ctx, 1, "显示器"); keywordErr == nil || keywordStats.SampleCount != 0 {
				t.Fatalf("StatsByKeyword 应拒绝，got %+v err=%v", keywordStats, keywordErr)
			}
			// categoryStats、categoryStatsErr 保存类目统计与失败原因。
			if categoryStats, categoryStatsErr := repository.StatsByCategory(ctx, 1, "数码"); categoryStatsErr == nil || categoryStats.SampleCount != 0 {
				t.Fatalf("StatsByCategory 应拒绝，got %+v err=%v", categoryStats, categoryStatsErr)
			}
			// sample、getErr 保存单条读取结果与失败原因；未装配时必须拒绝且不得返回半构造样本。
			if sample, getErr := repository.Get(ctx, 1, 1); getErr == nil || sample.ID != 0 {
				t.Fatalf("Get 应拒绝，got %+v err=%v", sample, getErr)
			}
		})
	}
}

// TestResaleMarketRepositoryRoundTripAndReplace 验证样本往返保真、整批替换语义与统计口径。
func TestResaleMarketRepositoryRoundTripAndReplace(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是待测适配器。
	repository := NewResaleMarketRepository(store)
	// userID 是样本归属用户。
	userID := seedResaleAdapterUser(t, store, "resale-market-adapter")

	// input 是首批写入的两条样本，价格与包邮标记各不相同以便统计可断言。
	input := []resaleapp.MarketSample{
		adapterSampleMarketSample(userID, "显示器"),
		func() resaleapp.MarketSample {
			// second 是第二条样本：包邮且价格更高。
			second := adapterSampleMarketSample(userID, "显示器")
			second.ItemID = "item-2"
			second.PriceCents = 18000
			second.ShippingCents = 0
			second.FreeShipping = true
			return second
		}(),
	}
	// written、replaceErr 保存首批写入返回的新样本主键与失败原因。
	written, replaceErr := repository.ReplaceKeywordSamples(ctx, userID, "显示器", input)
	if replaceErr != nil || len(written) != 2 {
		t.Fatalf("首批替换异常: ids=%v err=%v", written, replaceErr)
	}
	// 主键必须按入参顺序与样本一一对应：本层不把主键写回入参切片，调用方只能靠返回顺序对齐。
	if written[0] <= 0 || written[1] <= 0 || written[0] == written[1] {
		t.Fatalf("首批替换必须返回互不相同的正主键: ids=%v", written)
	}

	// samples、listErr 保存读回的样本列表与失败原因。
	samples, listErr := repository.ListByKeyword(ctx, userID, "显示器", 0)
	if listErr != nil || len(samples) != 2 {
		t.Fatalf("列表异常: %+v err=%v", samples, listErr)
	}
	// sample 是当前遍历到的读回样本；逐字段比对输入值（主键由存储层回填，不参与比对）。
	for _, sample := range samples {
		// want 是与当前样本同商品标识的输入值。
		var want resaleapp.MarketSample
		if sample.ItemID == "item-1" {
			want = input[0]
		} else {
			want = input[1]
		}
		want.ID = sample.ID
		if sample != want {
			t.Fatalf("样本往返转换丢失字段:\n got=%+v\nwant=%+v", sample, want)
		}
	}

	// stats、statsErr 保存按关键词聚合的统计与失败原因。
	stats, statsErr := repository.StatsByKeyword(ctx, userID, "显示器")
	if statsErr != nil {
		t.Fatalf("StatsByKeyword: %v", statsErr)
	}
	// 两条样本价格分别为 12000 与 18000：中位数取两项平均 15000，包邮占比 5000 万分比。
	if stats.SampleCount != 2 || stats.MedianPriceCents != 15000 || stats.MinPriceCents != 12000 ||
		stats.MaxPriceCents != 18000 || stats.FreeShippingRateBps != 5000 {
		t.Fatalf("关键词统计异常: %+v", stats)
	}
	// categoryStats、categoryStatsErr 保存按类目聚合的统计与失败原因。
	categoryStats, categoryStatsErr := repository.StatsByCategory(ctx, userID, "手机数码")
	if categoryStatsErr != nil || categoryStats != stats {
		t.Fatalf("类目统计应与关键词统计一致: %+v err=%v", categoryStats, categoryStatsErr)
	}
	// categories、categoryErr 保存去重类目列表与失败原因。
	categories, categoryErr := repository.ListCategories(ctx, userID)
	if categoryErr != nil || len(categories) != 1 || categories[0] != "手机数码" {
		t.Fatalf("类目列表异常: %+v err=%v", categories, categoryErr)
	}

	// replaced 是第二次搜索的单条结果；替换语义要求旧样本被整体清空而不是追加。
	replaced := []resaleapp.MarketSample{adapterSampleMarketSample(userID, "显示器")}
	// replacedWritten、replacedErr 保存二次写入返回的新样本主键与失败原因。
	replacedWritten, replacedErr := repository.ReplaceKeywordSamples(ctx, userID, "显示器", replaced)
	if replacedErr != nil || len(replacedWritten) != 1 || replacedWritten[0] <= 0 {
		t.Fatalf("二次替换异常: ids=%v err=%v", replacedWritten, replacedErr)
	}
	// after、afterErr 保存替换后的样本列表与失败原因。
	after, afterErr := repository.ListByKeyword(ctx, userID, "显示器", 0)
	if afterErr != nil || len(after) != 1 || after[0].ItemID != "item-1" {
		t.Fatalf("替换后应只剩一条样本: %+v err=%v", after, afterErr)
	}

	// cleared、clearedErr 保存空结果替换返回的主键列表与失败原因：空搜索必须清空历史样本且不返回主键。
	cleared, clearedErr := repository.ReplaceKeywordSamples(ctx, userID, "显示器", nil)
	if clearedErr != nil || len(cleared) != 0 {
		t.Fatalf("空结果替换异常: ids=%v err=%v", cleared, clearedErr)
	}
	// emptied、emptiedErr 保存清空后的样本列表与失败原因。
	emptied, emptiedErr := repository.ListByKeyword(ctx, userID, "显示器", 0)
	if emptiedErr != nil || emptied == nil || len(emptied) != 0 {
		t.Fatalf("清空后应返回空切片: %+v err=%v", emptied, emptiedErr)
	}
	// emptyStats、emptyStatsErr 保存清空后的统计；零值统计表示「暂无行情」而不是错误。
	emptyStats, emptyStatsErr := repository.StatsByKeyword(ctx, userID, "显示器")
	if emptyStatsErr != nil || emptyStats != (resaleapp.MarketStats{}) {
		t.Fatalf("清空后统计应为零值: %+v err=%v", emptyStats, emptyStatsErr)
	}
}

// TestResaleMarketRepositoryPropagatesDatabaseErrors 验证数据库关闭后错误原样传播。
func TestResaleMarketRepositoryPropagatesDatabaseErrors(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是待测适配器。
	repository := NewResaleMarketRepository(store)
	// userID 是样本归属用户。
	userID := seedResaleAdapterUser(t, store, "resale-market-closed")
	// written、replaceErr 保存写入返回的新样本主键与失败原因。
	if written, replaceErr := repository.ReplaceKeywordSamples(ctx, userID, "显示器",
		[]resaleapp.MarketSample{adapterSampleMarketSample(userID, "显示器")}); replaceErr != nil || len(written) != 1 {
		t.Fatalf("ReplaceKeywordSamples: ids=%v err=%v", written, replaceErr)
	}
	// 提前关闭数据库，使后续调用全部命中连接错误。
	cleanup()

	// samples、listErr 保存列表结果与失败原因。
	if samples, listErr := repository.ListByKeyword(ctx, userID, "显示器", 0); listErr == nil || samples != nil {
		t.Fatalf("关闭后 ListByKeyword 应报错，got %+v err=%v", samples, listErr)
	}
	// categories、categoryErr 保存类目列表与失败原因。
	if categories, categoryErr := repository.ListCategories(ctx, userID); categoryErr == nil || categories != nil {
		t.Fatalf("关闭后 ListCategories 应报错，got %+v err=%v", categories, categoryErr)
	}
	// keywordStats、keywordErr 保存关键词统计与失败原因。
	if keywordStats, keywordErr := repository.StatsByKeyword(ctx, userID, "显示器"); keywordErr == nil || keywordStats.SampleCount != 0 {
		t.Fatalf("关闭后 StatsByKeyword 应报错，got %+v err=%v", keywordStats, keywordErr)
	}
	// categoryStats、categoryStatsErr 保存类目统计与失败原因。
	if categoryStats, categoryStatsErr := repository.StatsByCategory(ctx, userID, "手机数码"); categoryStatsErr == nil || categoryStats.SampleCount != 0 {
		t.Fatalf("关闭后 StatsByCategory 应报错，got %+v err=%v", categoryStats, categoryStatsErr)
	}
	// closedWritten、closedErr 保存关闭后的写入结果与失败原因；连接失败时不得返回任何主键。
	if closedWritten, closedErr := repository.ReplaceKeywordSamples(ctx, userID, "显示器",
		[]resaleapp.MarketSample{adapterSampleMarketSample(userID, "显示器")}); closedErr == nil || closedWritten != nil {
		t.Fatalf("关闭后 ReplaceKeywordSamples 应报错，got %v err=%v", closedWritten, closedErr)
	}
	// closedSample、closedGetErr 保存关闭后单条读取的结果与失败原因；
	// 连接错误必须原样传播，不得被误映射成「样本不存在」——那会让调用方按不存在去重新录入。
	if closedSample, closedGetErr := repository.Get(ctx, userID, 1); closedGetErr == nil || closedSample.ID != 0 ||
		errors.Is(closedGetErr, resaleapp.ErrMarketSampleNotFound) {
		t.Fatalf("关闭后 Get 应报连接错误而不是样本不存在，got %+v err=%v", closedSample, closedGetErr)
	}
}

// TestResaleMarketRepositoryGetIsolatesUsersAndMapsNotFound 验证按主键读取单条样本的完整契约：
// 归属用户逐字段读回写入值，不存在的主键与他人的样本都映射为应用层「样本不存在」，
// 既不泄漏别人的行情样本，也不把基础设施错误伪装成不存在。
func TestResaleMarketRepositoryGetIsolatesUsersAndMapsNotFound(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是待测适配器。
	repository := NewResaleMarketRepository(store)
	// ownerID 是样本归属用户。
	ownerID := seedResaleAdapterUser(t, store, "resale-market-get-owner")
	// otherID 是另一个用户的主键，用于验证跨用户隔离。
	otherID := seedResaleAdapterUser(t, store, "resale-market-get-other")

	// want 是写入的样本；主键由存储层回填，读回比对前必须从列表里取真实值补上。
	want := adapterSampleMarketSample(ownerID, "显示器")
	// written、replaceErr 保存写入返回的新样本主键与失败原因。
	written, replaceErr := repository.ReplaceKeywordSamples(ctx, ownerID, "显示器", []resaleapp.MarketSample{want})
	if replaceErr != nil || len(written) != 1 {
		t.Fatalf("写入样本失败: ids=%v err=%v", written, replaceErr)
	}
	// stored、listErr 保存按关键词列出的样本与失败原因；主键只能从这里取。
	stored, listErr := repository.ListByKeyword(ctx, ownerID, "显示器", 0)
	if listErr != nil || len(stored) != 1 {
		t.Fatalf("列出样本失败: %+v err=%v", stored, listErr)
	}
	want.ID = stored[0].ID

	// got、getErr 保存按主键读回的样本与失败原因。
	got, getErr := repository.Get(ctx, ownerID, want.ID)
	if getErr != nil {
		t.Fatalf("读取样本失败: err=%v", getErr)
	}
	if got != want {
		t.Fatalf("单条读取丢失字段:\n got=%+v\nwant=%+v", got, want)
	}

	// _, missingErr 保存读取不存在主键的失败原因。
	if _, missingErr := repository.Get(ctx, ownerID, want.ID+9999); !errors.Is(missingErr, resaleapp.ErrMarketSampleNotFound) {
		t.Fatalf("读取不存在样本必须是 ErrMarketSampleNotFound，got err=%v", missingErr)
	}
	// _, foreignErr 保存他人读取本用户样本的失败原因；必须是不存在而不是成功。
	if _, foreignErr := repository.Get(ctx, otherID, want.ID); !errors.Is(foreignErr, resaleapp.ErrMarketSampleNotFound) {
		t.Fatalf("他人读取必须是 ErrMarketSampleNotFound，got err=%v", foreignErr)
	}
}

// TestResaleMarketRepositoryModelConversions 验证模型转换函数逐字段保真。
func TestResaleMarketRepositoryModelConversions(t *testing.T) {
	// sample 是应用层行情样本。
	sample := adapterSampleMarketSample(7, "显示器")
	// row 是它的数据库行表示。
	row := resaleMarketSampleRow(sample)
	// back 是从数据库行转回的应用层样本。
	back := resaleMarketSampleModel(row)
	if back != sample {
		t.Fatalf("样本往返转换丢失字段:\n got=%+v\nwant=%+v", back, sample)
	}
	// stats 是数据库层统计。
	stats := db.ResaleMarketStats{
		SampleCount: 3, MedianPriceCents: 100, P25PriceCents: 80, P75PriceCents: 120,
		MinPriceCents: 60, MaxPriceCents: 150, FreeShippingRateBps: 3333,
	}
	// want 是等价的应用层统计。
	want := resaleapp.MarketStats{
		SampleCount: 3, MedianPriceCents: 100, P25PriceCents: 80, P75PriceCents: 120,
		MinPriceCents: 60, MaxPriceCents: 150, FreeShippingRateBps: 3333,
	}
	// got 是数据库统计转成应用模型后的结果。
	got := resaleMarketStatsModel(stats)
	if got != want {
		t.Fatalf("统计转换丢失字段:\n got=%+v\nwant=%+v", got, want)
	}
}

// TestResaleCandidateRepositoryRejectsUninitializedStore 验证未装配时所有方法都拒绝，不触碰数据库。
func TestResaleCandidateRepositoryRejectsUninitializedStore(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// cases 是「名称、仓储实例」组合，覆盖空指针、空 store 与缺失表入口三种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// repository 是待测仓储实例。
		repository *ResaleCandidateRepository
	}{
		{name: "空指针仓储", repository: nil},
		{name: "空 store", repository: NewResaleCandidateRepository(nil)},
		{name: "store 缺少表入口", repository: NewResaleCandidateRepository(&db.Store{})},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// repository 是当前待测仓储。
			repository := testCase.repository
			// candidates、listErr 保存列表结果与失败原因。
			if candidates, listErr := repository.List(ctx, 1); listErr == nil || candidates != nil {
				t.Fatalf("List 应拒绝，got %+v err=%v", candidates, listErr)
			}
			// candidate、getErr 保存读取结果与失败原因。
			if candidate, getErr := repository.Get(ctx, 1, 1); getErr == nil || candidate.ID != 0 {
				t.Fatalf("Get 应拒绝，got %+v err=%v", candidate, getErr)
			}
			// id、createErr 保存写入结果与失败原因。
			if id, createErr := repository.Create(ctx, adapterSampleCandidate(1)); createErr == nil || id != 0 {
				t.Fatalf("Create 应拒绝，got id=%d err=%v", id, createErr)
			}
			// updateErr 保存覆盖写入的失败原因。
			if updateErr := repository.Update(ctx, adapterSampleCandidate(1)); updateErr == nil {
				t.Fatal("Update 应拒绝")
			}
			// deleteErr 保存删除失败原因。
			if deleteErr := repository.Delete(ctx, 1, 1); deleteErr == nil {
				t.Fatal("Delete 应拒绝")
			}
			// floorErr 保存窄更新回收底价的失败原因；未装配时同样不得触碰数据库。
			if floorErr := repository.UpdateResaleFloor(ctx, 1, 1, 500, "来源", 1); floorErr == nil {
				t.Fatal("UpdateResaleFloor 应拒绝")
			}
		})
	}
}

// TestResaleCandidateRepositoryRoundTrip 验证候选与解析结果经适配器往返后逐字段一致。
func TestResaleCandidateRepositoryRoundTrip(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是待测适配器。
	repository := NewResaleCandidateRepository(store)
	// userID 是候选归属用户。
	userID := seedResaleAdapterUser(t, store, "resale-candidate-adapter")

	// input 是待写入的应用层候选。
	input := adapterSampleCandidate(userID)
	// id、createErr 保存写入结果与失败原因。
	id, createErr := repository.Create(ctx, input)
	if createErr != nil || id == 0 {
		t.Fatalf("Create: id=%d err=%v", id, createErr)
	}
	// want 是补上主键后的期望值。
	want := input
	want.ID = id
	// got、getErr 保存读回结果与失败原因。
	got, getErr := repository.Get(ctx, userID, id)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if !resaleCandidateEqual(got, want) {
		t.Fatalf("候选读回值与写入值不一致:\n got=%+v\nwant=%+v", got, want)
	}

	// update 只改结论与更新时间；原文与解析结果必须原样保留。
	update := want
	update.Decision = resaleapp.DecisionWatch
	update.UpdatedAtUnix = 1700000900
	// updateErr 保存覆盖写入的失败原因。
	if updateErr := repository.Update(ctx, update); updateErr != nil {
		t.Fatalf("Update: %v", updateErr)
	}
	// updated、updatedErr 保存更新后读回结果与失败原因。
	updated, updatedErr := repository.Get(ctx, userID, id)
	if updatedErr != nil || !resaleCandidateEqual(updated, update) {
		t.Fatalf("更新后读回值不一致:\n got=%+v\nwant=%+v err=%v", updated, update, updatedErr)
	}

	// list、listErr 保存列表结果与失败原因。
	list, listErr := repository.List(ctx, userID)
	if listErr != nil || len(list) != 1 || !resaleCandidateEqual(list[0], update) {
		t.Fatalf("List 结果异常: %+v err=%v", list, listErr)
	}
	// empty、emptyErr 保存其他用户的列表结果：按用户隔离，不应看到别人的候选。
	empty, emptyErr := repository.List(ctx, userID+1)
	if emptyErr != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("其他用户列表应为空切片: %+v err=%v", empty, emptyErr)
	}

	// deleteErr 保存删除失败原因。
	if deleteErr := repository.Delete(ctx, userID, id); deleteErr != nil {
		t.Fatalf("Delete: %v", deleteErr)
	}
	// deleted、deletedErr 保存删除后的读取结果；必须映射为应用层不存在错误。
	if deleted, deletedErr := repository.Get(ctx, userID, id); !errors.Is(deletedErr, resaleapp.ErrCandidateNotFound) || deleted.ID != 0 {
		t.Fatalf("删除后 Get 应映射为 ErrCandidateNotFound，got %+v err=%v", deleted, deletedErr)
	}
}

// TestResaleCandidateRepositoryMapsNotFoundErrors 验证不存在与跨用户访问都映射为应用层不存在错误。
func TestResaleCandidateRepositoryMapsNotFoundErrors(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是待测适配器。
	repository := NewResaleCandidateRepository(store)
	// userID 是候选归属用户。
	userID := seedResaleAdapterUser(t, store, "resale-candidate-missing")
	// otherUserID 是另一个用户，用于验证按用户隔离。
	otherUserID := seedResaleAdapterUser(t, store, "resale-candidate-other")
	// id、createErr 保存候选主键与写入错误。
	id, createErr := repository.Create(ctx, adapterSampleCandidate(userID))
	if createErr != nil {
		t.Fatalf("Create: %v", createErr)
	}

	// row、getErr 保存读取不存在主键的结果与失败原因。
	if row, getErr := repository.Get(ctx, userID, 9999); !errors.Is(getErr, resaleapp.ErrCandidateNotFound) || row.ID != 0 {
		t.Fatalf("Get 应映射为 ErrCandidateNotFound，got %+v err=%v", row, getErr)
	}
	// ghost 是指向不存在主键的更新内容。
	ghost := adapterSampleCandidate(userID)
	ghost.ID = 9999
	// updateErr 保存更新不存在主键的失败原因。
	if updateErr := repository.Update(ctx, ghost); !errors.Is(updateErr, resaleapp.ErrCandidateNotFound) {
		t.Fatalf("Update 应映射为 ErrCandidateNotFound，got err=%v", updateErr)
	}
	// deleteErr 保存删除不存在主键的失败原因。
	if deleteErr := repository.Delete(ctx, userID, 9999); !errors.Is(deleteErr, resaleapp.ErrCandidateNotFound) {
		t.Fatalf("Delete 应映射为 ErrCandidateNotFound，got err=%v", deleteErr)
	}
	// crossUser、crossUserErr 保存其他用户读取该候选的结果：按用户隔离必须表现为不存在。
	if crossUser, crossUserErr := repository.Get(ctx, otherUserID, id); !errors.Is(crossUserErr, resaleapp.ErrCandidateNotFound) || crossUser.ID != 0 {
		t.Fatalf("跨用户读取应映射为 ErrCandidateNotFound，got %+v err=%v", crossUser, crossUserErr)
	}
	// crossDeleteErr 保存其他用户删除该候选的失败原因。
	if crossDeleteErr := repository.Delete(ctx, otherUserID, id); !errors.Is(crossDeleteErr, resaleapp.ErrCandidateNotFound) {
		t.Fatalf("跨用户删除应映射为 ErrCandidateNotFound，got err=%v", crossDeleteErr)
	}
}

// TestResaleCandidateRepositoryPropagatesDatabaseErrors 验证数据库关闭后错误原样传播，不被映射成「不存在」。
func TestResaleCandidateRepositoryPropagatesDatabaseErrors(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是待测适配器。
	repository := NewResaleCandidateRepository(store)
	// userID 是候选归属用户。
	userID := seedResaleAdapterUser(t, store, "resale-candidate-closed")
	// id、createErr 保存候选主键与写入错误。
	id, createErr := repository.Create(ctx, adapterSampleCandidate(userID))
	if createErr != nil {
		t.Fatalf("Create: %v", createErr)
	}
	// 提前关闭数据库，使后续调用全部命中连接错误。
	cleanup()

	// candidates、listErr 保存列表结果与失败原因。
	if candidates, listErr := repository.List(ctx, userID); listErr == nil || candidates != nil {
		t.Fatalf("关闭后 List 应报错，got %+v err=%v", candidates, listErr)
	}
	// candidate、getErr 保存读取结果与失败原因。
	if candidate, getErr := repository.Get(ctx, userID, id); getErr == nil || candidate.ID != 0 {
		t.Fatalf("关闭后 Get 应报错，got %+v err=%v", candidate, getErr)
	}
	// newID、createErr 保存写入结果与失败原因。
	if newID, createErr := repository.Create(ctx, adapterSampleCandidate(userID)); createErr == nil || newID != 0 {
		t.Fatalf("关闭后 Create 应报错，got id=%d err=%v", newID, createErr)
	}
	// update 是更新内容。
	update := adapterSampleCandidate(userID)
	update.ID = id
	// updateErr 保存更新失败原因；连接错误不得被误映射成「不存在」。
	if updateErr := repository.Update(ctx, update); updateErr == nil || errors.Is(updateErr, resaleapp.ErrCandidateNotFound) {
		t.Fatalf("关闭后 Update 应传播原始错误，got err=%v", updateErr)
	}
	// deleteErr 保存删除失败原因。
	if deleteErr := repository.Delete(ctx, userID, id); deleteErr == nil || errors.Is(deleteErr, resaleapp.ErrCandidateNotFound) {
		t.Fatalf("关闭后 Delete 应传播原始错误，got err=%v", deleteErr)
	}
	// floorErr 保存窄更新回收底价的失败原因；连接错误不得被误映射成「不存在」。
	if floorErr := repository.UpdateResaleFloor(ctx, userID, id, 500, "来源", 1); floorErr == nil || errors.Is(floorErr, resaleapp.ErrCandidateNotFound) {
		t.Fatalf("关闭后 UpdateResaleFloor 应传播原始错误，got err=%v", floorErr)
	}
}

// TestResaleCandidateRepositoryUpdateResaleFloor 用真实 SQLite 经适配器验证回收底价的唯一写入路径：
// 窄更新能写入并读回、整结构 Update 在适配器层也写不到这两列、跨用户与不存在一律映射为应用层不存在错误。
// db 层测试直连表、应用层测试用内存替身，两者都覆盖不到适配器这一层，因此本测试是本批不可替代的证据。
func TestResaleCandidateRepositoryUpdateResaleFloor(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是待测适配器。
	repository := NewResaleCandidateRepository(store)
	// userID 是候选归属用户。
	userID := seedResaleAdapterUser(t, store, "resale-candidate-floor")
	// otherUserID 是另一个用户，用于验证按用户隔离。
	otherUserID := seedResaleAdapterUser(t, store, "resale-candidate-floor-other")
	// id、createErr 保存候选主键与写入错误。
	id, createErr := repository.Create(ctx, adapterSampleCandidate(userID))
	if createErr != nil || id == 0 {
		t.Fatalf("Create: id=%d err=%v", id, createErr)
	}

	// floorErr 保存窄更新录入回收底价的失败原因。
	if floorErr := repository.UpdateResaleFloor(ctx, userID, id, 8800, "爱回收参考价", 1700000300); floorErr != nil {
		t.Fatalf("UpdateResaleFloor: %v", floorErr)
	}
	// got、gotErr 保存录入后读回的候选与失败原因。
	got, gotErr := repository.Get(ctx, userID, id)
	if gotErr != nil {
		t.Fatalf("录入后 Get: %v", gotErr)
	}
	if got.ResaleFloorCents != 8800 || got.ResaleFloorSource != "爱回收参考价" || got.UpdatedAtUnix != 1700000300 {
		t.Fatalf("回收底价未原样落库: %+v", got)
	}

	// stale 是模拟应用层三条整结构覆盖写回路径的更新内容：它带着与库内不一致的底价值，
	// 适配器与 db 层的 Update 都不允许写这两列，否则已录入的底价会被静默清零且不报错。
	stale := adapterSampleCandidate(userID)
	stale.ID = id
	stale.Decision = resaleapp.DecisionWatch
	stale.ResaleFloorCents = 1
	stale.ResaleFloorSource = "不应被写入"
	stale.UpdatedAtUnix = 1700000400
	// updateErr 保存整结构覆盖写回的失败原因。
	if updateErr := repository.Update(ctx, stale); updateErr != nil {
		t.Fatalf("Update: %v", updateErr)
	}
	// afterUpdate、afterUpdateErr 保存覆盖写回后读回的候选与失败原因。
	afterUpdate, afterUpdateErr := repository.Get(ctx, userID, id)
	if afterUpdateErr != nil {
		t.Fatalf("覆盖写回后 Get: %v", afterUpdateErr)
	}
	if afterUpdate.ResaleFloorCents != 8800 || afterUpdate.ResaleFloorSource != "爱回收参考价" {
		t.Fatalf("整结构覆盖写回不得清空或改写回收底价: %+v", afterUpdate)
	}
	// 同时确认 Update 自身该写的字段确实生效，避免测试因为 Update 完全失效而假通过。
	if afterUpdate.Decision != resaleapp.DecisionWatch || afterUpdate.UpdatedAtUnix != 1700000400 {
		t.Fatalf("Update 自身写入未生效: %+v", afterUpdate)
	}

	// clearErr 保存清空底价的失败原因。
	if clearErr := repository.UpdateResaleFloor(ctx, userID, id, 0, "", 1700000500); clearErr != nil {
		t.Fatalf("清空回收底价: %v", clearErr)
	}
	// cleared、clearedErr 保存清空后读回的候选与失败原因。
	cleared, clearedErr := repository.Get(ctx, userID, id)
	if clearedErr != nil || cleared.ResaleFloorCents != 0 || cleared.ResaleFloorSource != "" {
		t.Fatalf("清空后两列必须归零: got=%+v err=%v", cleared, clearedErr)
	}

	// crossErr 保存跨用户窄更新的失败原因；必须映射为应用层不存在错误，不泄漏候选是否存在。
	crossErr := repository.UpdateResaleFloor(ctx, otherUserID, id, 500, "来源", 1700000600)
	if !errors.Is(crossErr, resaleapp.ErrCandidateNotFound) {
		t.Fatalf("跨用户窄更新应映射为 ErrCandidateNotFound，got err=%v", crossErr)
	}
	// missingErr 保存更新不存在主键的失败原因；必须与跨用户同为不存在错误，两者不区分。
	missingErr := repository.UpdateResaleFloor(ctx, userID, 9999, 500, "来源", 1700000600)
	if !errors.Is(missingErr, resaleapp.ErrCandidateNotFound) {
		t.Fatalf("更新不存在候选应映射为 ErrCandidateNotFound，got err=%v", missingErr)
	}
}

// TestResaleParsedCandidateCodec 验证解析结果的持久化编解码语义：零值编码为空串、损坏文本必须报错。
func TestResaleParsedCandidateCodec(t *testing.T) {
	// empty、emptyErr 保存零值解析结果的编码结果；零值必须编码为空串而不是空对象。
	empty, emptyErr := encodeResaleParsedCandidate(resaleapp.ParsedCandidate{})
	if emptyErr != nil || empty != "" {
		t.Fatalf("零值解析结果应编码为空串，got %q err=%v", empty, emptyErr)
	}
	// decodedEmpty、decodedEmptyErr 保存空串还原结果。
	decodedEmpty, decodedEmptyErr := decodeResaleParsedCandidate("")
	if decodedEmptyErr != nil || !resaleParsedEqual(decodedEmpty, resaleapp.ParsedCandidate{}) {
		t.Fatalf("空串应还原为零值模型，got %+v err=%v", decodedEmpty, decodedEmptyErr)
	}

	// parsed 是含全部字段的解析结果。
	parsed := adapterSampleCandidate(7).Parsed
	// encoded、encodeErr 保存编码结果与失败原因。
	encoded, encodeErr := encodeResaleParsedCandidate(parsed)
	if encodeErr != nil || encoded == "" {
		t.Fatalf("编码失败: %q err=%v", encoded, encodeErr)
	}
	// decoded、decodeErr 保存还原结果与失败原因。
	decoded, decodeErr := decodeResaleParsedCandidate(encoded)
	if decodeErr != nil || !resaleParsedEqual(decoded, parsed) {
		t.Fatalf("解析结果往返不一致:\n got=%+v\nwant=%+v err=%v", decoded, parsed, decodeErr)
	}

	// broken、brokenErr 保存损坏文本的还原结果；必须报错而不是回退零值。
	broken, brokenErr := decodeResaleParsedCandidate("{不是合法 JSON")
	if brokenErr == nil {
		t.Fatalf("损坏文本应报错，got %+v", broken)
	}
	if !resaleParsedEqual(broken, resaleapp.ParsedCandidate{}) {
		t.Fatalf("损坏文本失败时必须返回零值模型，got %+v", broken)
	}
	// 错误信息不得把卖家原文带出来，避免外部文本进入日志。
	if strings.Contains(brokenErr.Error(), "不是合法 JSON") {
		t.Fatalf("错误信息不应包含 JSON 正文: %v", brokenErr)
	}
}

// TestResaleCandidateRepositoryRejectsCorruptedParsedJSON 验证库中解析结果损坏时读取报错而不是静默降级。
func TestResaleCandidateRepositoryRejectsCorruptedParsedJSON(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是待测适配器。
	repository := NewResaleCandidateRepository(store)
	// userID 是候选归属用户。
	userID := seedResaleAdapterUser(t, store, "resale-candidate-corrupt")
	// id、createErr 保存候选主键与写入错误。
	id, createErr := repository.Create(ctx, adapterSampleCandidate(userID))
	if createErr != nil {
		t.Fatalf("Create: %v", createErr)
	}
	// corrupt 是模拟历史记录损坏的数据库行：解析结果文本被写成非法 JSON。
	corrupt := db.ResaleCandidate{ID: id, UserID: userID, RawText: "原文", ParsedJSON: "{损坏", UpdatedAtUnix: 1}
	// corruptErr 保存改写持久化文本的失败原因；应用层只能通过适配器读回，必须能识别出损坏。
	if corruptErr := store.ResaleCandidates.Update(ctx, corrupt); corruptErr != nil {
		t.Fatalf("改写持久化文本: %v", corruptErr)
	}

	// candidate、getErr 保存读取结果与失败原因。
	if candidate, getErr := repository.Get(ctx, userID, id); getErr == nil || candidate.ID != 0 {
		t.Fatalf("损坏记录读取应报错，got %+v err=%v", candidate, getErr)
	}
	// candidates、listErr 保存列表结果与失败原因。
	if candidates, listErr := repository.List(ctx, userID); listErr == nil || candidates != nil {
		t.Fatalf("损坏记录列表应报错，got %+v err=%v", candidates, listErr)
	}
}

// resaleCandidateEqual 逐字段比较两条候选；解析结果含映射与切片，不能直接用 == 比较。
// 回收底价两列也必须参与比较：本批新增列若漏比较，往返断言会恒真而失去价值。
// got、want 是待比较的两条候选；返回值表示两者是否完全一致。
func resaleCandidateEqual(got, want resaleapp.Candidate) bool {
	return got.ID == want.ID && got.UserID == want.UserID && got.RawText == want.RawText &&
		got.Decision == want.Decision && got.CreatedAtUnix == want.CreatedAtUnix &&
		got.UpdatedAtUnix == want.UpdatedAtUnix &&
		got.ResaleFloorCents == want.ResaleFloorCents && got.ResaleFloorSource == want.ResaleFloorSource &&
		resaleParsedEqual(got.Parsed, want.Parsed)
}

// resaleParsedEqual 逐字段比较两个解析结果模型。
// got、want 是待比较的两个解析结果；返回值表示两者是否完全一致。
func resaleParsedEqual(got, want resaleapp.ParsedCandidate) bool {
	if got.Category != want.Category || got.Brand != want.Brand || got.Model != want.Model ||
		got.Condition != want.Condition || got.Accessories != want.Accessories ||
		got.FreeShipping != want.FreeShipping || got.AskPriceCents != want.AskPriceCents ||
		got.AskShippingCents != want.AskShippingCents || got.SourceItemID != want.SourceItemID ||
		got.SourceURL != want.SourceURL || len(got.Confidence) != len(want.Confidence) || len(got.Notes) != len(want.Notes) {
		return false
	}
	// key、value 是当前遍历到的置信标记与取值。
	for key, value := range want.Confidence {
		if got.Confidence[key] != value {
			return false
		}
	}
	// index 是当前比对的提示下标。
	for index := range want.Notes {
		if got.Notes[index] != want.Notes[index] {
			return false
		}
	}
	return true
}
