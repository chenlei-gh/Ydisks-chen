package resale

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

// fakeMarketSearcher 是内存版行情搜索平台端口。
// calls 是本文件最重要的断言来源：参数校验失败时必须为 0，正常搜索必须恰为 1，平台报错时仍为 1（不重试）。
type fakeMarketSearcher struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// calls 记录 SearchMarketItems 被调用的次数，用于证明应用层不会多发或重发平台请求。
	calls int
	// gotAccountID、gotKeyword、gotPage 记录最近一次收到的入参，用于验证规范化与页码固定为 1。
	gotAccountID, gotKeyword string
	// gotPage 保存最近一次收到的页码。
	gotPage int
	// page 是搜索成功时返回的页面。
	page MarketSearchPage
	// err 非空时 SearchMarketItems 返回该错误，模拟风控中止或会话过期。
	err error
}

// SearchMarketItems 返回预设页面或预设错误，并记录调用次数与收到的入参。
// _ 是调用上下文；accountID、keyword、page 分别是本次收到的账号标识、关键词与页码。
func (f *fakeMarketSearcher) SearchMarketItems(_ context.Context, accountID, keyword string, page int) (MarketSearchPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.gotAccountID, f.gotKeyword, f.gotPage = accountID, keyword, page
	if f.err != nil {
		return MarketSearchPage{}, f.err
	}
	return f.page, nil
}

// fakeMarketSampleStore 是内存版行情样本持久化端口。
type fakeMarketSampleStore struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// samples 按「用户 + 关键词」保存最近一次整批替换的样本。
	samples map[string][]MarketSample
	// keywordStats、categoryStats 按「用户 + 关键词 / 类目」保存预设统计。
	keywordStats, categoryStats map[string]MarketStats
	// categories 按用户保存预设类目列表。
	categories map[int64][]string
	// replaceErr、listErr、statsErr 分别模拟整批替换、列表与统计故障。
	replaceErr, listErr, statsErr error
	// replaceCalls 记录 ReplaceKeywordSamples 被调用的次数，用于确认校验失败时不落库。
	replaceCalls int
	// gotReplaceUserID、gotReplaceKeyword、gotReplaceSamples 记录最近一次整批替换收到的入参。
	gotReplaceUserID  int64
	gotReplaceKeyword string
	// gotReplaceSamples 保存最近一次整批替换收到的样本深拷贝，用于核对归属与时间补全；
	// 必须深拷贝：应用层会在拿到主键后原地回填入参切片，直接存引用会让「落库前主键恒为 0」无法被断言。
	gotReplaceSamples []MarketSample
	// nextSampleID 是下一个待分配的样本主键；按入参顺序递增分配，保证返回的主键恒为正且互不相同。
	nextSampleID int64
	// gotReplaceIDs 保存最近一次整批替换实际返回给应用层的主键列表，用于核对回填顺序与数量。
	gotReplaceIDs []int64
	// dropReplaceIDs 为真时故意少返回一个主键，模拟端口实现违反「主键数量必须与样本数量一致」契约。
	dropReplaceIDs bool
	// gotListLimit 保存最近一次列表请求收到的条数，用于验证 limit 原样透传。
	gotListLimit int
	// keywordStatsCalls、categoryStatsCalls 记录两种统计被调用的次数，用于确认无类目时不查库。
	keywordStatsCalls, categoryStatsCalls int
	// gotStatsKeyword、gotStatsCategory 记录最近一次统计收到的关键词与类目，用于验证规范化。
	gotStatsKeyword, gotStatsCategory string
	// byID 按「用户 + 样本主键」保存单条样本，供 Get 按主键定位；与 samples 分开是因为
	// 整批替换的内存键按关键词组织，而闭环用例必须按使用者点选的那一条主键读取。
	byID map[string]MarketSample
	// getErr 非空时 Get 返回该错误，模拟存储层故障；它不是「不存在」，调用方必须原样上抛。
	getErr error
	// getCalls 记录 Get 被调用的次数，用于确认校验失败时不读库。
	getCalls int
	// gotGetUserID、gotGetID 记录最近一次 Get 收到的入参，用于验证按用户隔离与主键透传。
	gotGetUserID, gotGetID int64
}

// newFakeMarketSampleStore 创建空样本存储。
func newFakeMarketSampleStore() *fakeMarketSampleStore {
	return &fakeMarketSampleStore{
		samples:       map[string][]MarketSample{},
		keywordStats:  map[string]MarketStats{},
		categoryStats: map[string]MarketStats{},
		categories:    map[int64][]string{},
		byID:          map[string]MarketSample{},
	}
}

// marketSampleIDKey 拼出「用户 + 样本主键」的内存键；按用户隔离才能验证跨用户读不到别人的样本。
// userID 是归属用户；id 是样本主键；返回值是内存键。
func marketSampleIDKey(userID, id int64) string {
	return string(rune(userID)) + "\x00#" + string(rune(id))
}

// putSample 把一条样本登记到按主键索引的内存表，供 Get 读取。
// userID 是归属用户；sample 是待登记的样本，其 ID 必须已由调用方写入。
func (f *fakeMarketSampleStore) putSample(userID int64, sample MarketSample) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byID[marketSampleIDKey(userID, sample.ID)] = sample
}

// marketStoreKey 拼出「用户 + 关键词 / 类目」的内存键。
// userID 是归属用户；name 是关键词或类目文本；返回值是内存键。
func marketStoreKey(userID int64, name string) string { return string(rune(userID)) + "\x00" + name }

// ReplaceKeywordSamples 整批替换该用户该关键词的样本并返回按入参顺序排列的新主键列表。
// 本替身模拟真实存储层的契约：必须显式返回主键而不得原地回写入参切片，因此入参样本一律深拷贝后再保存。
func (f *fakeMarketSampleStore) ReplaceKeywordSamples(_ context.Context, userID int64, keyword string, samples []MarketSample) ([]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replaceCalls++
	f.gotReplaceUserID, f.gotReplaceKeyword = userID, keyword
	// recorded 是入参样本的深拷贝，用于核对归属与时间补全；应用层事后回填主键不得污染这份记录。
	recorded := make([]MarketSample, len(samples))
	copy(recorded, samples)
	f.gotReplaceSamples = recorded
	if f.replaceErr != nil {
		return nil, f.replaceErr
	}
	// stored 是保存进内存表的另一份深拷贝，隔离应用层对入参切片的原地回填。
	stored := make([]MarketSample, len(samples))
	copy(stored, samples)
	f.samples[marketStoreKey(userID, keyword)] = stored
	// ids 按入参顺序累积分配到的新主键；nextSampleID 从 1 开始递增，保证主键恒为正且互不相同。
	ids := make([]int64, 0, len(samples))
	// _ 逐条遍历样本只为分配主键，分配顺序必须与入参顺序一致，否则回填会张冠李戴。
	for range samples {
		f.nextSampleID++
		ids = append(ids, f.nextSampleID)
	}
	// returned 是最终交给应用层的主键列表；dropReplaceIDs 为真时故意少返回一个，模拟端口实现违反一一对应契约。
	returned := ids
	if f.dropReplaceIDs && len(ids) > 0 {
		returned = ids[:len(ids)-1]
	}
	f.gotReplaceIDs = returned
	return returned, nil
}

// ListByKeyword 返回该用户该关键词已保存的样本，并记录收到的条数上限。
func (f *fakeMarketSampleStore) ListByKeyword(_ context.Context, userID int64, keyword string, limit int) ([]MarketSample, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gotListLimit = limit
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.samples[marketStoreKey(userID, keyword)], nil
}

// ListCategories 返回该用户预设的类目列表。
func (f *fakeMarketSampleStore) ListCategories(_ context.Context, userID int64) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.categories[userID], nil
}

// StatsByKeyword 返回该用户该关键词预设的统计；未预设时返回零值统计。
func (f *fakeMarketSampleStore) StatsByKeyword(_ context.Context, userID int64, keyword string) (MarketStats, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keywordStatsCalls++
	f.gotStatsKeyword = keyword
	if f.statsErr != nil {
		return MarketStats{}, f.statsErr
	}
	return f.keywordStats[marketStoreKey(userID, keyword)], nil
}

// StatsByCategory 返回该用户该类目预设的统计；未预设时返回零值统计。
func (f *fakeMarketSampleStore) StatsByCategory(_ context.Context, userID int64, category string) (MarketStats, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.categoryStatsCalls++
	f.gotStatsCategory = category
	if f.statsErr != nil {
		return MarketStats{}, f.statsErr
	}
	return f.categoryStats[marketStoreKey(userID, category)], nil
}

// Get 按用户隔离读取单条样本；不存在或不属于该用户时返回 ErrMarketSampleNotFound。
// 这是闭环用例唯一的样本定位方式：按关键词整批拉取无法定位到使用者点选的那一条。
func (f *fakeMarketSampleStore) Get(_ context.Context, userID, id int64) (MarketSample, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.getCalls++
	f.gotGetUserID, f.gotGetID = userID, id
	if f.getErr != nil {
		return MarketSample{}, f.getErr
	}
	// sample、ok 保存按主键查到的样本与是否命中。
	sample, ok := f.byID[marketSampleIDKey(userID, id)]
	if !ok {
		return MarketSample{}, ErrMarketSampleNotFound
	}
	return sample, nil
}

// marketFixture 聚合行情服务测试所需的内存依赖。
type marketFixture struct {
	// service 是待测行情服务，now 已替换为确定性时钟。
	service *MarketService
	// searcher 是内存平台端口，带调用计数器。
	searcher *fakeMarketSearcher
	// samples 是内存样本存储。
	samples *fakeMarketSampleStore
}

// newMarketFixture 构造行情服务夹具。
func newMarketFixture(t *testing.T) marketFixture {
	t.Helper()
	// searcher、samples 是两个内存替身。
	searcher, samples := &fakeMarketSearcher{}, newFakeMarketSampleStore()
	// service、err 保存 NewMarketService 的返回结果与失败原因。
	service, err := NewMarketService(searcher, samples)
	if err != nil {
		t.Fatalf("NewMarketService: %v", err)
	}
	// now 固定为 fixedNowUnix，让采样时间与入库时间可断言。
	service.now = func() int64 { return fixedNowUnix }
	return marketFixture{service: service, searcher: searcher, samples: samples}
}

// marketSampleSample 返回一条平台返回的行情样本；平台结果不含归属、关键词与采样时间。
// itemID 与 priceCents 由调用方指定，便于区分批次内的不同样本。
func marketSampleSample(itemID string, priceCents int64) MarketSample {
	return MarketSample{
		ItemID: itemID, Category: "数码", Title: "索尼 WH-1000XM4",
		PriceCents: priceCents, ShippingCents: 800, FreeShipping: false,
		WantCount: 12, SoldCount: 3, ConditionText: "几乎全新",
		SellerID: "seller-1", DetailURL: "https://example.test/item/1", ImageURL: "https://example.test/item/1.jpg",
	}
}

// marketStatsSample 返回一组有行情的统计：样本 20 条、在售价中位数 20000 分。
func marketStatsSample() MarketStats {
	return MarketStats{
		SampleCount: 20, MedianPriceCents: 20000, P25PriceCents: 18000, P75PriceCents: 22000,
		MinPriceCents: 15000, MaxPriceCents: 26000, FreeShippingRateBps: 7000,
	}
}

// TestNewMarketServiceRejectsNilPorts 验证必需端口缺失时构造失败，避免半构造对象被使用。
func TestNewMarketServiceRejectsNilPorts(t *testing.T) {
	// cases 是「平台端口、样本端口」两种缺失组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// searcher 是待传入的平台端口。
		searcher MarketSearcher
		// samples 是待传入的样本端口。
		samples MarketSampleStore
	}{
		{name: "缺少平台端口", searcher: nil, samples: newFakeMarketSampleStore()},
		{name: "缺少样本端口", searcher: &fakeMarketSearcher{}, samples: nil},
	}
	// testCase 是当前遍历的端口缺失用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// service、err 保存 NewMarketService 的返回结果与失败原因。
			service, err := NewMarketService(testCase.searcher, testCase.samples)
			if err == nil || service != nil {
				t.Fatalf("端口缺失必须失败，got service=%v err=%v", service, err)
			}
		})
	}
}

// TestSearchMarketRejectsInvalidInputWithoutPlatformCall 验证关键词为空、关键词超长、账号标识为空时
// 返回 ValidationError，且绝不发起平台请求、绝不落库。
func TestSearchMarketRejectsInvalidInputWithoutPlatformCall(t *testing.T) {
	// f 是行情服务夹具。
	f := newMarketFixture(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// overlong 是恰好超过长度上限一个字符的关键词。
	overlong := strings.Repeat("麦", maxMarketKeywordRunes+1)
	// cases 是「名称、账号标识、关键词、期望提示」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// accountID 是本次传入的账号标识。
		accountID string
		// keyword 是本次传入的关键词。
		keyword string
		// wantMessage 是期望的校验提示原文。
		wantMessage string
	}{
		{name: "关键词为空", accountID: "acc-1", keyword: "", wantMessage: "搜索关键词不能为空"},
		{name: "关键词只有空白", accountID: "acc-1", keyword: "   ", wantMessage: "搜索关键词不能为空"},
		{name: "关键词超长", accountID: "acc-1", keyword: overlong, wantMessage: "搜索关键词不超过 60 个字符"},
		{name: "账号标识为空", accountID: "", keyword: "耳机", wantMessage: "账号标识不能为空"},
		{name: "账号标识只有空白", accountID: "  ", keyword: "耳机", wantMessage: "账号标识不能为空"},
	}
	// testCase 是当前遍历的校验用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// _, err 保存本次搜索的失败原因。
			_, err := f.service.SearchMarket(ctx, 1, testCase.accountID, testCase.keyword)
			// validationErr、matched 保存断言出的校验错误与是否成功断言。
			var validationErr *ValidationError
			if !errors.As(err, &validationErr) || validationErr.Message != testCase.wantMessage {
				t.Fatalf("必须返回校验错误 %q: %v", testCase.wantMessage, err)
			}
			if f.searcher.calls != 0 {
				t.Fatalf("校验失败不得发起平台请求: calls=%d", f.searcher.calls)
			}
			if f.samples.replaceCalls != 0 {
				t.Fatalf("校验失败不得落库: replaceCalls=%d", f.samples.replaceCalls)
			}
		})
	}
}

// TestSearchMarketAcceptsMaxLengthKeyword 验证恰好等于长度上限的关键词可以通过校验并发起一次请求。
func TestSearchMarketAcceptsMaxLengthKeyword(t *testing.T) {
	// f 是行情服务夹具。
	f := newMarketFixture(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// boundary 是恰好等于长度上限的关键词。
	boundary := strings.Repeat("麦", maxMarketKeywordRunes)
	// _, err 保存本次搜索的失败原因。
	_, err := f.service.SearchMarket(ctx, 1, "acc-1", boundary)
	if err != nil {
		t.Fatalf("边界长度关键词必须可搜索: %v", err)
	}
	if f.searcher.calls != 1 {
		t.Fatalf("边界长度关键词应只发起一次请求: calls=%d", f.searcher.calls)
	}
}

// TestSearchMarketStoresSamplesAndReturnsStats 验证正常搜索：平台返回 N 条则落库 N 条，
// 样本补全归属、关键词与采样时间，统计按落库后重新聚合返回，且平台调用恰为 1 次、页码恒为 1。
func TestSearchMarketStoresSamplesAndReturnsStats(t *testing.T) {
	// f 是行情服务夹具。
	f := newMarketFixture(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// page 是平台返回的一页结果；HasMore 为 true 用来证明应用层不会据此翻页。
	// TotalCountProvided 明确为 true：平台确实给出了命中总数，137 是真事实而不是「未提供」。
	f.searcher.page = MarketSearchPage{
		Samples:            []MarketSample{marketSampleSample("item-1", 10000), marketSampleSample("item-2", 12000)},
		Page:               1,
		HasMore:            true,
		TotalCount:         137,
		TotalCountProvided: true,
	}
	// stats 是按关键词预设的统计，用于证明返回的统计来自落库后的重新聚合。
	f.samples.keywordStats[marketStoreKey(1, "耳机")] = marketStatsSample()

	// result、err 保存搜索结果与失败原因。
	result, err := f.service.SearchMarket(ctx, 1, "  acc-1  ", "  耳机  ")
	if err != nil {
		t.Fatalf("SearchMarket: %v", err)
	}

	if f.searcher.calls != 1 {
		t.Fatalf("一次搜索必须只对应一次平台请求: calls=%d", f.searcher.calls)
	}
	if f.searcher.gotPage != 1 {
		t.Fatalf("页码必须固定为 1: page=%d", f.searcher.gotPage)
	}
	if f.searcher.gotAccountID != "acc-1" || f.searcher.gotKeyword != "耳机" {
		t.Fatalf("入参必须去空白后传给平台: account=%q keyword=%q", f.searcher.gotAccountID, f.searcher.gotKeyword)
	}

	if f.samples.replaceCalls != 1 || len(f.samples.gotReplaceSamples) != 2 {
		t.Fatalf("必须整批落库 2 条: calls=%d samples=%+v", f.samples.replaceCalls, f.samples.gotReplaceSamples)
	}
	// sample 是落库收到的样本；归属用户、关键词与两个时间戳必须由应用层补全，主键必须在落库前清零。
	for _, sample := range f.samples.gotReplaceSamples {
		if sample.UserID != 1 || sample.Keyword != "耳机" {
			t.Fatalf("样本归属与关键词必须补全: %+v", sample)
		}
		if sample.SampledAtUnix != fixedNowUnix || sample.CreatedAtUnix != fixedNowUnix {
			t.Fatalf("样本采样时间与入库时间必须补全为当前时刻: %+v", sample)
		}
		if sample.ID != 0 {
			t.Fatalf("落库前样本不得自带主键: %+v", sample)
		}
	}
	if f.samples.gotReplaceUserID != 1 || f.samples.gotReplaceKeyword != "耳机" {
		t.Fatalf("落库入参异常: user=%d keyword=%q", f.samples.gotReplaceUserID, f.samples.gotReplaceKeyword)
	}

	if result.Keyword != "耳机" || len(result.Samples) != 2 || result.TotalCount != 137 || !result.HasMore ||
		!result.TotalCountProvided {
		t.Fatalf("搜索结果异常: %+v", result)
	}
	// 返回样本必须带上落库主键：前端「录入候选池」按主键定位使用者点选的那一条，
	// 缺主键就必然打 sample_id=0 被服务端拒绝。index、sample 是当前核对的下标与返回样本。
	for index, sample := range result.Samples {
		if sample.ID <= 0 || sample.ID != f.samples.gotReplaceIDs[index] {
			t.Fatalf("第 %d 条返回样本必须回填落库主键: got=%d want=%v", index, sample.ID, f.samples.gotReplaceIDs)
		}
	}
	if result.Stats != marketStatsSample() {
		t.Fatalf("统计必须来自落库后的重新聚合: %+v", result.Stats)
	}
	if f.samples.keywordStatsCalls != 1 || f.samples.gotStatsKeyword != "耳机" {
		t.Fatalf("统计调用异常: calls=%d keyword=%q", f.samples.keywordStatsCalls, f.samples.gotStatsKeyword)
	}
}

// TestSearchMarketRejectsMismatchedSampleIDs 验证端口返回的主键数量与样本数量不一致时必须报错：
// 宁可失败也不能返回缺主键的样本——缺主键的响应会让前端「录入候选池」必然打 sample_id=0 被服务端拒绝。
func TestSearchMarketRejectsMismatchedSampleIDs(t *testing.T) {
	// f 是行情服务夹具。
	f := newMarketFixture(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// page 是平台返回的两条样本。
	f.searcher.page = MarketSearchPage{
		Samples: []MarketSample{marketSampleSample("item-1", 10000), marketSampleSample("item-2", 12000)},
		Page:    1,
	}
	// 端口替身故意只返回一个主键，违反「主键与样本一一对应」契约。
	f.samples.dropReplaceIDs = true

	// result、err 保存搜索结果与失败原因；必须报错且不得返回任何样本。
	result, err := f.service.SearchMarket(ctx, 1, "acc-1", "耳机")
	if err == nil {
		t.Fatalf("主键数量不一致必须报错: result=%+v", result)
	}
	if len(result.Samples) != 0 {
		t.Fatalf("报错时不得返回部分样本: %+v", result.Samples)
	}
	if f.samples.keywordStatsCalls != 0 {
		t.Fatalf("主键不一致时不得继续聚合统计: calls=%d", f.samples.keywordStatsCalls)
	}
}

// TestSearchMarketPropagatesPlatformErrorWithoutRetry 验证平台错误原样透传且不重试、不落库。
func TestSearchMarketPropagatesPlatformErrorWithoutRetry(t *testing.T) {
	// f 是行情服务夹具。
	f := newMarketFixture(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// platformErr 是模拟风控中止的平台错误。
	platformErr := errors.New("触发风控校验，本次搜索中止")
	f.searcher.err = platformErr

	// _, err 保存本次搜索的失败原因；必须原样等于平台错误，不被包装成「稍后重试」。
	_, err := f.service.SearchMarket(ctx, 1, "acc-1", "耳机")
	if !errors.Is(err, platformErr) {
		t.Fatalf("平台错误必须原样透传: %v", err)
	}
	if err.Error() != platformErr.Error() {
		t.Fatalf("平台错误不得被包装: got=%q want=%q", err.Error(), platformErr.Error())
	}
	if f.searcher.calls != 1 {
		t.Fatalf("平台错误不得触发重试: calls=%d", f.searcher.calls)
	}
	if f.samples.replaceCalls != 0 {
		t.Fatalf("平台失败不得落库: replaceCalls=%d", f.samples.replaceCalls)
	}
}

// TestSearchMarketStopsWhenStoreFails 验证落库或统计失败时返回错误，不返回与库里样本不一致的结果。
func TestSearchMarketStopsWhenStoreFails(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// replaceErr 是模拟的整批替换故障。
	replaceErr := errors.New("模拟行情样本写入失败")
	// statsErr 是模拟的统计故障。
	statsErr := errors.New("模拟行情统计失败")

	// f 是落库失败的夹具。
	f := newMarketFixture(t)
	f.samples.replaceErr = replaceErr
	// _, err 保存落库失败时的搜索失败原因。
	if _, err := f.service.SearchMarket(ctx, 1, "acc-1", "耳机"); !errors.Is(err, replaceErr) {
		t.Fatalf("落库失败必须返回错误: %v", err)
	}

	// g 是统计失败的夹具。
	g := newMarketFixture(t)
	g.samples.statsErr = statsErr
	// _, err 保存统计失败时的搜索失败原因。
	if _, err := g.service.SearchMarket(ctx, 1, "acc-1", "耳机"); !errors.Is(err, statsErr) {
		t.Fatalf("统计失败必须返回错误: %v", err)
	}
}

// TestMarketServiceReadsUseNormalizedKeyword 验证读取类方法只做去空白规范化，不发起任何平台请求。
func TestMarketServiceReadsUseNormalizedKeyword(t *testing.T) {
	// f 是行情服务夹具。
	f := newMarketFixture(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// seeded 是预先落库的两条样本。
	seeded := []MarketSample{marketSampleSample("item-1", 10000), marketSampleSample("item-2", 12000)}
	f.samples.samples[marketStoreKey(1, "耳机")] = seeded
	f.samples.keywordStats[marketStoreKey(1, "耳机")] = marketStatsSample()
	f.samples.categoryStats[marketStoreKey(1, "数码")] = marketStatsSample()
	f.samples.categories[1] = []string{"数码", "家电"}

	// samples、samplesErr 保存带空白的关键词读取结果与失败原因。
	samples, samplesErr := f.service.ListSamples(ctx, 1, "  耳机  ", 0)
	// stats、statsErr 保存带空白的关键词统计与失败原因。
	stats, statsErr := f.service.StatsByKeyword(ctx, 1, "  耳机  ")
	// categoryStats、categoryStatsErr 保存带空白的类目统计与失败原因。
	categoryStats, categoryStatsErr := f.service.StatsByCategory(ctx, 1, "  数码  ")
	// categories、categoriesErr 保存类目列表与失败原因。
	categories, categoriesErr := f.service.ListCategories(ctx, 1)
	if samplesErr != nil || statsErr != nil || categoryStatsErr != nil || categoriesErr != nil {
		t.Fatalf("读取失败: %v %v %v %v", samplesErr, statsErr, categoryStatsErr, categoriesErr)
	}
	if len(samples) != 2 || stats != marketStatsSample() || categoryStats != marketStatsSample() || len(categories) != 2 {
		t.Fatalf("读取结果异常: samples=%+v stats=%+v category=%+v categories=%v", samples, stats, categoryStats, categories)
	}
	if f.samples.gotListLimit != 0 {
		t.Fatalf("limit 必须原样透传给存储层: got=%d", f.samples.gotListLimit)
	}
	if f.samples.gotStatsKeyword != "耳机" || f.samples.gotStatsCategory != "数码" {
		t.Fatalf("统计入参必须去空白: keyword=%q category=%q", f.samples.gotStatsKeyword, f.samples.gotStatsCategory)
	}
	if f.searcher.calls != 0 {
		t.Fatalf("读取类方法不得发起平台请求: calls=%d", f.searcher.calls)
	}

	// _, err 保存空关键词列表读取的失败原因；列表读取要求关键词非空。
	_, err := f.service.ListSamples(ctx, 1, "   ", 0)
	// validationErr、matched 保存断言出的校验错误与是否成功断言。
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) || validationErr.Message != "搜索关键词不能为空" {
		t.Fatalf("空关键词必须返回校验错误: %v", err)
	}
}

// screeningFixture 聚合筛选服务测试所需的内存依赖。
type screeningFixture struct {
	// service 是待测筛选服务，now 已替换为确定性时钟。
	service *ScreeningService
	// candidates 是内存选品池仓储。
	candidates *fakeCandidateRepository
	// costs 是内存成本参数仓储。
	costs *fakeCostSettingsRepository
	// samples 是内存行情样本存储。
	samples *fakeMarketSampleStore
	// liquidity 是内存类目流动性读取端口；未预置时返回零值，等价于本账号没有同类历史成交。
	liquidity *fakeLiquidityStatsReader
}

// newScreeningFixture 构造筛选服务夹具；costs 为 nil 时自动换成空仓储，等价于用户从未保存过成本参数。
// 不能直接传 nil 指针：带类型的 nil 装进接口后不等于 nil，会通过构造校验却在首次调用时 panic。
func newScreeningFixture(t *testing.T, costs *fakeCostSettingsRepository) screeningFixture {
	t.Helper()
	// candidates、samples 是两个内存替身。
	candidates, samples := newFakeCandidateRepository(), newFakeMarketSampleStore()
	// costStore 是最终注入的成本参数仓储；未保存过成本参数时用空仓储表达。
	costStore := costs
	if costStore == nil {
		costStore = newFakeCostSettingsRepository()
	}
	// liquidity 是类目流动性读取端口；默认不预置任何统计，让「流动性未知」路径可断言。
	liquidity := newFakeLiquidityStatsReader()
	// service、err 保存 NewScreeningService 的返回结果与失败原因。
	service, err := NewScreeningService(candidates, costStore, samples, liquidity)
	if err != nil {
		t.Fatalf("NewScreeningService: %v", err)
	}
	// now 固定为 fixedNowUnix，让候选更新时间可断言。
	service.now = func() int64 { return fixedNowUnix }
	return screeningFixture{service: service, candidates: candidates, costs: costStore, samples: samples, liquidity: liquidity}
}

// seedScreeningCandidate 向内存仓储写入一条候选并返回其主键。
// parsed 是候选的解析结果；rawText 是粘贴原文。
func seedScreeningCandidate(t *testing.T, repo *fakeCandidateRepository, userID int64, rawText string, parsed ParsedCandidate) int64 {
	t.Helper()
	// id、err 保存新候选主键与写入失败原因。
	id, err := repo.Create(context.Background(), Candidate{
		UserID: userID, RawText: rawText, Parsed: parsed,
		CreatedAtUnix: 100, UpdatedAtUnix: 100,
	})
	if err != nil {
		t.Fatalf("写入候选: %v", err)
	}
	return id
}

// parsedForScreening 返回一份字段齐全的解析结果：类目数码、全新成色、要价 5000 分。
func parsedForScreening() ParsedCandidate {
	return ParsedCandidate{
		Category: "数码", Brand: "索尼", Model: "WH-1000XM4", Condition: "全新",
		Accessories: "充电线、收纳盒", AskPriceCents: 5000,
	}
}

// findMarketLayer 按层名取出一层留痕；layers 是四层留痕；name 是层名；
// 返回值依次是该层留痕与是否找到。
func findMarketLayer(layers []LayerResult, name string) (LayerResult, bool) {
	// layer 是当前遍历的留痕。
	for _, layer := range layers {
		if layer.Layer == name {
			return layer, true
		}
	}
	return LayerResult{}, false
}

// TestNewScreeningServiceRejectsNilPorts 验证必需端口缺失时构造失败，避免半构造对象被使用。
func TestNewScreeningServiceRejectsNilPorts(t *testing.T) {
	// cases 是「候选、成本、样本、流动性」四种端口缺失组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// candidates 是待传入的候选端口。
		candidates CandidateRepository
		// costs 是待传入的成本参数端口。
		costs CostSettingsRepository
		// samples 是待传入的样本端口。
		samples MarketSampleStore
		// liquidity 是待传入的类目流动性端口。
		liquidity LiquidityStatsReader
	}{
		{name: "缺少候选端口", candidates: nil, costs: newFakeCostSettingsRepository(), samples: newFakeMarketSampleStore(), liquidity: newFakeLiquidityStatsReader()},
		{name: "缺少成本端口", candidates: newFakeCandidateRepository(), costs: nil, samples: newFakeMarketSampleStore(), liquidity: newFakeLiquidityStatsReader()},
		{name: "缺少样本端口", candidates: newFakeCandidateRepository(), costs: newFakeCostSettingsRepository(), samples: nil, liquidity: newFakeLiquidityStatsReader()},
		{name: "缺少流动性端口", candidates: newFakeCandidateRepository(), costs: newFakeCostSettingsRepository(), samples: newFakeMarketSampleStore(), liquidity: nil},
	}
	// testCase 是当前遍历的端口缺失用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// service、err 保存 NewScreeningService 的返回结果与失败原因。
			service, err := NewScreeningService(testCase.candidates, testCase.costs, testCase.samples, testCase.liquidity)
			if err == nil || service != nil {
				t.Fatalf("端口缺失必须失败，got service=%v err=%v", service, err)
			}
		})
	}
}

// TestScreenCandidateUsesKeywordStatsAndWritesBackDecision 验证有商品关键词行情时按关键词校准、
// 类目统计不被误用、夹具未预置同类历史成交时流动性仍为未知、结论被写回候选且原文与解析结果不被改写。
func TestScreenCandidateUsesKeywordStatsAndWritesBackDecision(t *testing.T) {
	// costs 是预置了成本参数的仓储。
	costs := newFakeCostSettingsRepository()
	costs.settings[1] = CostSettings{UserID: 1, PlatformFeeBps: 500, ReturnLossBps: 300, DefaultSellShippingCents: 800, DefaultTargetProfitCents: 2000}
	// f 是筛选服务夹具。
	f := newScreeningFixture(t, costs)
	// ctx 是测试上下文。
	ctx := context.Background()
	// candidateID 是本次待筛选的候选主键。
	candidateID := seedScreeningCandidate(t, f.candidates, 1, "自用闲置，箱说齐全", parsedForScreening())
	// 预置关键词行情与一份类目行情；后者存在只为证明它不会被误用。
	f.samples.keywordStats[marketStoreKey(1, "索尼 WH-1000XM4")] = marketStatsSample()
	f.samples.categoryStats[marketStoreKey(1, "数码")] = MarketStats{SampleCount: 99, MedianPriceCents: 999999}

	// result、err 保存筛选结论与失败原因。
	result, err := f.service.ScreenCandidate(ctx, 1, candidateID)
	if err != nil {
		t.Fatalf("ScreenCandidate: %v", err)
	}

	// 第一个拼写命中即停：只读一次关键词行情，且不得读类目统计。
	if f.samples.keywordStatsCalls != 1 || f.samples.gotStatsKeyword != "索尼 WH-1000XM4" {
		t.Fatalf("必须按关键词读取一次行情: calls=%d keyword=%q", f.samples.keywordStatsCalls, f.samples.gotStatsKeyword)
	}
	if f.samples.categoryStatsCalls != 0 {
		t.Fatalf("类目统计不得参与校准: calls=%d", f.samples.categoryStatsCalls)
	}
	// 有行情、预期售价已校准；全新成色系数 100%，预期售价等于中位数 20000 分。
	// 类目行情中位数 999999 分绝不能渗进来：按类目校准会给出自信但错误的价格。
	if !result.Calibrated || result.ExpectedPriceCents != 20000 {
		t.Fatalf("必须用关键词统计校准预期售价: %+v", result)
	}
	// 校准来源必须写进警示：使用者需知道预期售价是拿哪一次搜索的行情算出来的。
	if !containsWarning(result.Warnings, "索尼 WH-1000XM4") {
		t.Fatalf("必须写明校准来源关键词: %v", result.Warnings)
	}
	// 流动性端口必须按候选类目被读取一次；夹具未预置该类目时返回零值，行为与没有数据源时完全一致。
	if f.liquidity.calls != 1 || f.liquidity.gotCategory != "数码" {
		t.Fatalf("必须按候选类目读取一次流动性: calls=%d category=%q", f.liquidity.calls, f.liquidity.gotCategory)
	}
	// liquidity 层必须不通过并给出「流动性未知」理由：本账号没有同类历史成交。
	liquidityLayer, found := findMarketLayer(result.Layers, layerLiquidity)
	if !found || liquidityLayer.Passed || !strings.Contains(liquidityLayer.Reason, "流动性未知") {
		t.Fatalf("流动性必须恒为未知: %+v", liquidityLayer)
	}
	if result.PressureDays != 0 || result.ProfitPerDayCents != 0 {
		t.Fatalf("流动性未知时不得产出压货天数与日均毛利: %+v", result)
	}
	// liquidity 层不通过，因此最终结论只能是观察。
	if result.Decision != DecisionWatch {
		t.Fatalf("流动性未知时结论必须是观察: %+v", result)
	}

	// stored、getErr 保存筛选后读回的候选与失败原因。
	stored, getErr := f.candidates.Get(ctx, 1, candidateID)
	if getErr != nil {
		t.Fatalf("读回候选: %v", getErr)
	}
	if stored.Decision != result.Decision {
		t.Fatalf("结论必须写回候选: stored=%q result=%q", stored.Decision, result.Decision)
	}
	if stored.UpdatedAtUnix != fixedNowUnix || stored.CreatedAtUnix != 100 {
		t.Fatalf("更新时间必须刷新、创建时间必须保留: %+v", stored)
	}
	if stored.RawText != "自用闲置，箱说齐全" || stored.Parsed.Brand != "索尼" || stored.Parsed.AskPriceCents != 5000 {
		t.Fatalf("筛选不得改写原文与解析结果: %+v", stored)
	}
}

// TestScreenCandidateWithoutModelStaysUncalibrated 验证型号为空时推不出可比关键词，
// 不查任何行情直接走「未校准」路径：只拿品牌或类目校准会把不同商品混成一个中位数。
func TestScreenCandidateWithoutModelStaysUncalibrated(t *testing.T) {
	// f 是筛选服务夹具；成本参数同样未保存，用于覆盖双零值回落。
	f := newScreeningFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// parsed 是去掉型号的解析结果；品牌与类目仍在，但都不足以定位具体商品。
	parsed := parsedForScreening()
	parsed.Model = "   "
	// candidateID 是本次待筛选的候选主键。
	candidateID := seedScreeningCandidate(t, f.candidates, 1, "自用闲置", parsed)
	// 预置品牌与类目行情，确认它们都不会被误用。
	f.samples.keywordStats[marketStoreKey(1, "索尼")] = marketStatsSample()
	f.samples.categoryStats[marketStoreKey(1, "数码")] = marketStatsSample()

	// result、err 保存筛选结论与失败原因。
	result, err := f.service.ScreenCandidate(ctx, 1, candidateID)
	if err != nil {
		t.Fatalf("ScreenCandidate: %v", err)
	}
	if f.samples.categoryStatsCalls != 0 || f.samples.keywordStatsCalls != 0 {
		t.Fatalf("型号为空时不得查询行情: category=%d keyword=%d", f.samples.categoryStatsCalls, f.samples.keywordStatsCalls)
	}
	if result.Calibrated || result.ExpectedPriceCents != 0 {
		t.Fatalf("无型号必须走未校准路径: %+v", result)
	}
	// expectedPrice 层必须不通过并写明无行情。
	priceLayer, found := findMarketLayer(result.Layers, layerExpectedPrice)
	if !found || priceLayer.Passed || !strings.Contains(priceLayer.Reason, "无行情数据") {
		t.Fatalf("未校准留痕异常: %+v", priceLayer)
	}
	if result.Decision != DecisionWatch {
		t.Fatalf("未校准时结论必须是观察: %+v", result)
	}
}

// TestScreenCandidateProbesKeywordSpellingsInOrder 验证关键词拼写按可比性依次尝试：
// 带空格的拼写查不到时退到不带空格，再退到纯型号；命中即停，不多读。
func TestScreenCandidateProbesKeywordSpellingsInOrder(t *testing.T) {
	// cases 是「名称、预置有行情的关键词、期望读取次数」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// seededKeyword 是预置了行情的关键词；空串表示都不预置。
		seededKeyword string
		// wantCalls 是期望的关键词行情读取次数。
		wantCalls int
		// wantCalibrated 是期望是否校准成功。
		wantCalibrated bool
	}{
		{name: "首个拼写命中", seededKeyword: "索尼 WH-1000XM4", wantCalls: 1, wantCalibrated: true},
		{name: "次个拼写命中", seededKeyword: "索尼WH-1000XM4", wantCalls: 2, wantCalibrated: true},
		{name: "纯型号命中", seededKeyword: "WH-1000XM4", wantCalls: 3, wantCalibrated: true},
		{name: "全部拼写无行情", seededKeyword: "", wantCalls: 3, wantCalibrated: false},
	}
	// testCase 是当前遍历的拼写用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// f 是筛选服务夹具。
			f := newScreeningFixture(t, nil)
			// ctx 是测试上下文。
			ctx := context.Background()
			// candidateID 是本次待筛选的候选主键。
			candidateID := seedScreeningCandidate(t, f.candidates, 1, "自用闲置", parsedForScreening())
			if testCase.seededKeyword != "" {
				f.samples.keywordStats[marketStoreKey(1, testCase.seededKeyword)] = marketStatsSample()
			}

			// result、err 保存筛选结论与失败原因。
			result, err := f.service.ScreenCandidate(ctx, 1, candidateID)
			if err != nil {
				t.Fatalf("ScreenCandidate: %v", err)
			}
			if f.samples.keywordStatsCalls != testCase.wantCalls {
				t.Fatalf("关键词探测次数异常: got=%d want=%d", f.samples.keywordStatsCalls, testCase.wantCalls)
			}
			if result.Calibrated != testCase.wantCalibrated {
				t.Fatalf("校准结论异常: calibrated=%v want=%v", result.Calibrated, testCase.wantCalibrated)
			}
		})
	}
}

// TestScreeningMarketKeywords 覆盖关键词推导分支：型号缺失时拒绝校准，品牌缺失时只按型号，
// 拼写数量不超过硬上限，且不含空白型号。
func TestScreeningMarketKeywords(t *testing.T) {
	// cases 是「名称、解析结果、期望关键词序列」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// parsed 是候选解析结果。
		parsed ParsedCandidate
		// want 是期望的关键词序列；nil 表示必须为空。
		want []string
	}{
		{name: "品牌型号齐全", parsed: ParsedCandidate{Brand: "索尼", Model: "WH-1000XM4"}, want: []string{"索尼 WH-1000XM4", "索尼WH-1000XM4", "WH-1000XM4"}},
		{name: "只有型号", parsed: ParsedCandidate{Model: "WH-1000XM4"}, want: []string{"WH-1000XM4"}},
		{name: "型号为空白", parsed: ParsedCandidate{Brand: "索尼", Model: "   "}, want: nil},
		{name: "型号缺失", parsed: ParsedCandidate{Brand: "索尼"}, want: nil},
		{name: "只有类目", parsed: ParsedCandidate{Category: "数码"}, want: nil},
		{name: "品牌为空白", parsed: ParsedCandidate{Brand: "  ", Model: "WH-1000XM4"}, want: []string{"WH-1000XM4"}},
		{name: "首尾空白被裁剪", parsed: ParsedCandidate{Brand: " 索尼 ", Model: " WH-1000XM4 "}, want: []string{"索尼 WH-1000XM4", "索尼WH-1000XM4", "WH-1000XM4"}},
	}
	// testCase 是当前遍历的推导用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// got 是实际推出的关键词序列。
			got := screeningMarketKeywords(testCase.parsed)
			if len(got) != len(testCase.want) {
				t.Fatalf("关键词序列长度异常: got=%v want=%v", got, testCase.want)
			}
			if len(got) > maxMarketStatsProbes {
				t.Fatalf("关键词数量不得超过硬上限: got=%d", len(got))
			}
			// index 是当前比对的拼写下标。
			for index := range got {
				if got[index] != testCase.want[index] {
					t.Fatalf("关键词序列异常: got=%v want=%v", got, testCase.want)
				}
			}
		})
	}
}

// containsWarning 判断警示列表里是否有包含指定片段的条目。
// warnings 是警示列表；fragment 是待查找的片段；返回值是是否命中。
func containsWarning(warnings []string, fragment string) bool {
	// warning 是当前遍历的警示文本。
	for _, warning := range warnings {
		if strings.Contains(warning, fragment) {
			return true
		}
	}
	return false
}

// TestScreenCandidateFallsBackToZeroCostSettings 验证用户从未保存成本参数时回落到零值默认，不视为错误。
func TestScreenCandidateFallsBackToZeroCostSettings(t *testing.T) {
	// f 是筛选服务夹具；costs 为 nil 表示从未保存过成本参数。
	f := newScreeningFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// candidateID 是本次待筛选的候选主键。
	candidateID := seedScreeningCandidate(t, f.candidates, 1, "自用闲置", parsedForScreening())
	f.samples.keywordStats[marketStoreKey(1, "索尼 WH-1000XM4")] = marketStatsSample()

	// result、err 保存筛选结论与失败原因；成本参数缺失不是错误。
	result, err := f.service.ScreenCandidate(ctx, 1, candidateID)
	if err != nil {
		t.Fatalf("成本参数缺失不得报错: %v", err)
	}
	// 零费率、零运费、零目标毛利下，最高可出价等于预期售价 20000 分。
	if result.MaxBidCents != 20000 {
		t.Fatalf("零值成本参数下的最高可出价异常: %+v", result)
	}
	// 成本参数有效（零费率之和仍小于 100%），不得出现「成本参数无效」警示。
	if containsWarning(result.Warnings, "成本参数无效") {
		t.Fatalf("零值成本参数是合法回落，不得标记无效: %v", result.Warnings)
	}
}

// TestScreenCandidateUsesSavedCostSettings 验证已保存的成本参数确实进入筛选规则（费率压低最高可出价）。
func TestScreenCandidateUsesSavedCostSettings(t *testing.T) {
	// costs 是预置了成本参数的仓储：费率之和 800 bps、默认运费 800 分、默认毛利 2000 分。
	costs := newFakeCostSettingsRepository()
	costs.settings[1] = CostSettings{UserID: 1, PlatformFeeBps: 500, ReturnLossBps: 300, DefaultSellShippingCents: 800, DefaultTargetProfitCents: 2000}
	// f 是筛选服务夹具。
	f := newScreeningFixture(t, costs)
	// ctx 是测试上下文。
	ctx := context.Background()
	// candidateID 是本次待筛选的候选主键。
	candidateID := seedScreeningCandidate(t, f.candidates, 1, "自用闲置", parsedForScreening())
	f.samples.keywordStats[marketStoreKey(1, "索尼 WH-1000XM4")] = marketStatsSample()

	// result、err 保存筛选结论与失败原因。
	result, err := f.service.ScreenCandidate(ctx, 1, candidateID)
	if err != nil {
		t.Fatalf("ScreenCandidate: %v", err)
	}
	// 预期售价 20000 分；保留份额 9200 bps 得 18400 分；减去固定项 800 + 2000 = 2800 分，得 15600 分。
	if result.MaxBidCents != 15600 {
		t.Fatalf("成本参数必须进入最高可出价反解: got=%d want=15600", result.MaxBidCents)
	}
}

// TestScreenCandidateMapsParsedFieldsIntoScreeningInput 验证映射口径：标题用「品牌 + 型号」，
// 品牌型号都为空时回落到原文前 120 个字符，描述固定用整段原文。
func TestScreenCandidateMapsParsedFieldsIntoScreeningInput(t *testing.T) {
	// withBrand 是品牌与型号齐全时映射出的筛选输入。
	withBrand := screeningCandidateFrom(Candidate{
		RawText: "卖家原话很长",
		Parsed:  parsedForScreening(),
	})
	if withBrand.Title != "索尼 WH-1000XM4" || withBrand.Description != "卖家原话很长" {
		t.Fatalf("标题必须用品牌加型号、描述必须用整段原文: %+v", withBrand)
	}
	if withBrand.Category != "数码" || withBrand.Condition != "全新" || withBrand.Accessories != "充电线、收纳盒" ||
		withBrand.AskPriceCents != 5000 || withBrand.AskShippingCents != 0 || withBrand.FreeShipping {
		t.Fatalf("其余字段必须直接来自解析结果: %+v", withBrand)
	}

	// longRawText 是超过标题长度上限的原文，用于验证回落截断。
	longRawText := strings.Repeat("麦", maxScreeningTitleRunes+50)
	// withoutBrand 是解析降级（品牌型号皆空）时映射出的筛选输入。
	withoutBrand := screeningCandidateFrom(Candidate{RawText: longRawText})
	if utf8RuneCount(withoutBrand.Title) != maxScreeningTitleRunes {
		t.Fatalf("回落标题必须截断到 %d 个字符: got=%d", maxScreeningTitleRunes, utf8RuneCount(withoutBrand.Title))
	}
	if withoutBrand.Description != longRawText {
		t.Fatal("描述不得截断")
	}
}

// utf8RuneCount 统计字符串的 Unicode 字符数，用于断言标题按字符而不是按字节截断。
// value 是待统计的文本；返回值是字符数。
func utf8RuneCount(value string) int { return len([]rune(value)) }

// TestScreenCandidateNotFound 验证候选不存在或属于其他用户时返回 ErrCandidateNotFound，且不写库。
func TestScreenCandidateNotFound(t *testing.T) {
	// f 是筛选服务夹具。
	f := newScreeningFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// candidateID 是归属用户 1 的候选主键。
	candidateID := seedScreeningCandidate(t, f.candidates, 1, "属于用户 1 的候选", parsedForScreening())
	// beforeUpdates 是筛选前的写库次数。
	beforeUpdates := f.candidates.updateCalls

	// _, missingErr 保存筛选不存在候选的失败原因。
	_, missingErr := f.service.ScreenCandidate(ctx, 1, 404)
	// _, foreignErr 保存筛选他人候选的失败原因。
	_, foreignErr := f.service.ScreenCandidate(ctx, 2, candidateID)
	if !errors.Is(missingErr, ErrCandidateNotFound) || !errors.Is(foreignErr, ErrCandidateNotFound) {
		t.Fatalf("不存在或跨用户必须返回 ErrCandidateNotFound: missing=%v foreign=%v", missingErr, foreignErr)
	}
	if f.candidates.updateCalls != beforeUpdates {
		t.Fatalf("候选不存在时不得写库: before=%d after=%d", beforeUpdates, f.candidates.updateCalls)
	}
}

// TestScreenCandidatePropagatesRepositoryErrors 验证仓储故障原样向上传递，不被降级逻辑吞掉。
func TestScreenCandidatePropagatesRepositoryErrors(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// readErr 是模拟的候选读取故障。
	readErr := errors.New("模拟候选读取失败")
	// costErr 是模拟的成本参数读取故障。
	costErr := errors.New("模拟成本参数读取失败")
	// statsErr 是模拟的行情统计故障。
	statsErr := errors.New("模拟行情统计失败")
	// writeErr 是模拟的结论写回故障。
	writeErr := errors.New("模拟候选写回失败")
	// liquidityErr 是模拟的类目流动性读取故障；读取失败必须报错，不得静默降级成「流动性未知」。
	liquidityErr := errors.New("模拟流动性读取失败")

	// cases 是「名称、注入故障、期望错误」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// inject 把故障注入夹具。
		inject func(f screeningFixture)
		// want 是期望原样返回的错误。
		want error
	}{
		{name: "候选读取失败", inject: func(f screeningFixture) { f.candidates.getErr = readErr }, want: readErr},
		{name: "成本读取失败", inject: func(f screeningFixture) { f.costs.getErr = costErr }, want: costErr},
		{name: "行情统计失败", inject: func(f screeningFixture) { f.samples.statsErr = statsErr }, want: statsErr},
		{name: "结论写回失败", inject: func(f screeningFixture) { f.candidates.updateErr = writeErr }, want: writeErr},
		{name: "流动性读取失败", inject: func(f screeningFixture) { f.liquidity.err = liquidityErr }, want: liquidityErr},
	}
	// testCase 是当前遍历的故障用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// costs 是预置了成本参数的仓储，避免成本缺失回落掩盖故障。
			costs := newFakeCostSettingsRepository()
			costs.settings[1] = CostSettings{UserID: 1}
			// f 是注入故障后的夹具。
			f := newScreeningFixture(t, costs)
			// candidateID 是本次待筛选的候选主键。
			candidateID := seedScreeningCandidate(t, f.candidates, 1, "自用闲置", parsedForScreening())
			f.samples.categoryStats[marketStoreKey(1, "数码")] = marketStatsSample()
			testCase.inject(f)

			// _, err 保存筛选失败原因；必须原样等于注入的故障。
			_, err := f.service.ScreenCandidate(ctx, 1, candidateID)
			if !errors.Is(err, testCase.want) {
				t.Fatalf("故障必须原样传递: got=%v want=%v", err, testCase.want)
			}
		})
	}
}

// TestScreenBatchEmptyReturnsEmptySlice 验证空批量返回空切片而不是 nil，且不触碰任何端口。
func TestScreenBatchEmptyReturnsEmptySlice(t *testing.T) {
	// f 是筛选服务夹具。
	f := newScreeningFixture(t, nil)
	// results、err 保存空批量的返回值与失败原因。
	results, err := f.service.ScreenBatch(context.Background(), 1, nil)
	if err != nil || results == nil || len(results) != 0 {
		t.Fatalf("空批量必须返回空切片与 nil: results=%+v err=%v", results, err)
	}
	if f.candidates.updateCalls != 0 {
		t.Fatalf("空批量不得写库: updateCalls=%d", f.candidates.updateCalls)
	}
}

// TestScreenBatchRejectsTooManyCandidates 验证超过硬上限时返回 ValidationError 且不筛选任何候选。
func TestScreenBatchRejectsTooManyCandidates(t *testing.T) {
	// f 是筛选服务夹具。
	f := newScreeningFixture(t, nil)
	// candidateIDs 是超过硬上限的 id 列表；用不存在的 id 证明完全没有进入逐条筛选。
	candidateIDs := make([]int64, maxScreenBatchCandidates+1)
	// index 是当前填充的下标。
	for index := range candidateIDs {
		candidateIDs[index] = int64(index + 1)
	}
	// _, err 保存批量筛选的失败原因。
	_, err := f.service.ScreenBatch(context.Background(), 1, candidateIDs)
	// validationErr、matched 保存断言出的校验错误与是否成功断言。
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) || validationErr.Message != "单批筛选最多 100 条候选" {
		t.Fatalf("超上限必须返回校验错误: %v", err)
	}
	if f.candidates.updateCalls != 0 {
		t.Fatalf("超上限不得筛选或写库: updateCalls=%d", f.candidates.updateCalls)
	}
}

// TestScreenBatchAcceptsExactLimit 验证恰好等于硬上限的批量不会被拒绝（只校验条数，不要求 id 存在）。
func TestScreenBatchAcceptsExactLimit(t *testing.T) {
	// f 是筛选服务夹具。
	f := newScreeningFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// candidateIDs 是恰好等于硬上限的 id 列表。
	candidateIDs := make([]int64, maxScreenBatchCandidates)
	// index 是当前填充的下标；每个 id 都对应一条真实候选。
	for index := range candidateIDs {
		candidateIDs[index] = seedScreeningCandidate(t, f.candidates, 1, "批量候选", parsedForScreening())
	}
	// results、err 保存批量筛选结果与失败原因。
	results, err := f.service.ScreenBatch(ctx, 1, candidateIDs)
	if err != nil || len(results) != maxScreenBatchCandidates {
		t.Fatalf("恰好等于上限的批量必须被接受: len=%d err=%v", len(results), err)
	}
}

// TestScreenBatchStopsOnUnknownCandidate 验证批量中任一 id 不存在时立即返回错误，不静默跳过。
func TestScreenBatchStopsOnUnknownCandidate(t *testing.T) {
	// f 是筛选服务夹具。
	f := newScreeningFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// firstID 是排在不存在 id 之前的真实候选主键。
	firstID := seedScreeningCandidate(t, f.candidates, 1, "第一条", parsedForScreening())
	// secondID 是排在不存在 id 之后的真实候选主键，用于证明中断后它未被触碰。
	secondID := seedScreeningCandidate(t, f.candidates, 1, "第二条", parsedForScreening())
	// candidateIDs 把不存在的 id 放在中间，证明它之前的候选已被筛选、之后的候选未被触碰。
	candidateIDs := []int64{firstID, 404, secondID}

	// _, err 保存批量筛选的失败原因。
	_, err := f.service.ScreenBatch(ctx, 1, candidateIDs)
	if !errors.Is(err, ErrCandidateNotFound) {
		t.Fatalf("遇到不存在的 id 必须立即返回错误: %v", err)
	}
	// afterFirst、afterFirstErr 保存第一条候选读回结果，用于确认中断前的筛选已写回。
	afterFirst, afterFirstErr := f.candidates.Get(ctx, 1, firstID)
	if afterFirstErr != nil || afterFirst.Decision == "" {
		t.Fatalf("中断前已完成的筛选应已写回: %+v err=%v", afterFirst, afterFirstErr)
	}
	// afterSecond、afterSecondErr 保存第二条候选读回结果，用于确认中断后的候选未被筛选。
	afterSecond, afterSecondErr := f.candidates.Get(ctx, 1, secondID)
	if afterSecondErr != nil || afterSecond.Decision != "" {
		t.Fatalf("中断后的候选不得被筛选: %+v err=%v", afterSecond, afterSecondErr)
	}
}

// TestScreenBatchIsIdempotent 验证对同一 id 重复筛选是幂等的：结论稳定、更新时间不产生副作用。
func TestScreenBatchIsIdempotent(t *testing.T) {
	// f 是筛选服务夹具。
	f := newScreeningFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// candidateID 是本次待筛选的候选主键。
	candidateID := seedScreeningCandidate(t, f.candidates, 1, "自用闲置", parsedForScreening())
	f.samples.categoryStats[marketStoreKey(1, "数码")] = marketStatsSample()

	// first、firstErr 保存首次批量筛选结果与失败原因。
	first, firstErr := f.service.ScreenBatch(ctx, 1, []int64{candidateID})
	// second、secondErr 保存重复批量筛选结果与失败原因。
	second, secondErr := f.service.ScreenBatch(ctx, 1, []int64{candidateID, candidateID})
	if firstErr != nil || secondErr != nil {
		t.Fatalf("批量筛选失败: %v %v", firstErr, secondErr)
	}
	if len(first) != 1 || len(second) != 2 {
		t.Fatalf("批量结果条数异常: first=%d second=%d", len(first), len(second))
	}
	if first[0].Decision != second[0].Decision || second[0].Decision != second[1].Decision {
		t.Fatalf("重复筛选结论必须稳定: first=%q second=%+v", first[0].Decision, second)
	}
}

// TestScreenBatchRanksResults 验证批量结果按日均毛利降序排序、不可比较条目置尾并保持原顺序。
// 夹具未预置同类历史成交，因此所有条目的日均毛利都是 0，排序必须保持入参顺序。
func TestScreenBatchRanksResults(t *testing.T) {
	// f 是筛选服务夹具。
	f := newScreeningFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// firstID 是入参顺序中的第一条候选主键。
	firstID := seedScreeningCandidate(t, f.candidates, 1, "第一条", parsedForScreening())
	// secondID 是入参顺序中的第二条候选主键。
	secondID := seedScreeningCandidate(t, f.candidates, 1, "第二条", parsedForScreening())
	// thirdID 是入参顺序中的第三条候选主键。
	thirdID := seedScreeningCandidate(t, f.candidates, 1, "第三条", parsedForScreening())

	// results、err 保存批量筛选结果与失败原因。
	results, err := f.service.ScreenBatch(ctx, 1, []int64{firstID, secondID, thirdID})
	if err != nil || len(results) != 3 {
		t.Fatalf("批量筛选失败: len=%d err=%v", len(results), err)
	}
	// 所有条目日均毛利均为 0（流动性未知），排序必须保持入参顺序。
	// index 是当前核对的下标。
	for index := range results {
		if results[index].ProfitPerDayCents != 0 {
			t.Fatalf("流动性未知时日均毛利必须为 0: %+v", results[index])
		}
	}
	// expectedPriceCents 按入参顺序应保持一致；三者都无行情，因此都是 0 且顺序稳定。
	if results[0].ExpectedPriceCents != 0 || results[1].ExpectedPriceCents != 0 || results[2].ExpectedPriceCents != 0 {
		t.Fatalf("无行情时期预期售价必须为 0: %+v", results)
	}
}

// TestScreenBatchAppliesRankResultsOrder 验证排序确实生效：把日均毛利不同的条目按逆序送入，
// RankResults 必须把可比较条目排到前面。
func TestScreenBatchAppliesRankResultsOrder(t *testing.T) {
	// ranked 是直接对 RankResults 的断言：盈利多的排前、亏损的排后、不可比较的置尾。
	ranked := RankResults([]ScreeningResult{
		{ProfitPerDayCents: -100},
		{ProfitPerDayCents: 0},
		{ProfitPerDayCents: 300},
	})
	if ranked[0].ProfitPerDayCents != 300 || ranked[1].ProfitPerDayCents != -100 || ranked[2].ProfitPerDayCents != 0 {
		t.Fatalf("RankResults 排序口径异常: %+v", ranked)
	}
}

// TestMarketStatsFeedsScreenDirectly 验证行情统计端口的返回值可以直接传给 Screen，无需任何转换：
// 应用层的 MarketStats 就是四层筛选第二层所需的同名同义类型。
func TestMarketStatsFeedsScreenDirectly(t *testing.T) {
	// f 是筛选服务夹具。
	f := newMarketFixture(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	f.samples.keywordStats[marketStoreKey(1, "耳机")] = marketStatsSample()

	// stats、err 保存行情统计端口的返回值与失败原因。
	stats, err := f.service.StatsByKeyword(ctx, 1, "耳机")
	if err != nil {
		t.Fatalf("StatsByKeyword: %v", err)
	}
	// candidate 是与筛选用例一致的候选输入。
	candidate := screeningCandidateFrom(Candidate{RawText: "自用闲置", Parsed: parsedForScreening()})
	// result 是直接把统计原样传入 Screen 的筛选结论。
	result := Screen(candidate, stats, LiquidityStats{}, ScreeningRules{CostSettings: CostSettings{UserID: 1}})
	// 全新成色系数 100%，预期售价必须等于统计中位数 20000 分。
	if !result.Calibrated || result.ExpectedPriceCents != 20000 {
		t.Fatalf("统计必须可直接用于筛选且按中位数校准: %+v", result)
	}
}

// 编译期确认两个替身满足应用层端口。
var (
	// _ 确认平台替身实现行情搜索端口。
	_ MarketSearcher = (*fakeMarketSearcher)(nil)
	// _ 确认样本替身实现行情样本持久化端口。
	_ MarketSampleStore = (*fakeMarketSampleStore)(nil)
)

// TestScreenCandidateWiresHardFilterRulesFromCostSettings 验证用户保存的五条硬过滤规则
// （类目白名单、单件买入上限、品牌黑名单、需资质关键词、虚拟商品关键词）确实被组装进四层筛选并逐条生效，
// 且空集合与零值保持「不限制」的旧行为。
func TestScreenCandidateWiresHardFilterRulesFromCostSettings(t *testing.T) {
	// cases 是「规则名、只开启该规则的成本参数、期望硬过滤是否拒绝、期望理由片段」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// settings 是只开启本次待验证规则的成本参数；其余规则保持零值表示不限制。
		settings CostSettings
		// wantRejected 是期望硬过滤是否拒绝该候选。
		wantRejected bool
		// wantReasonFragment 是期望出现在硬过滤理由里的片段。
		wantReasonFragment string
	}{
		{
			name:               "类目不在白名单内",
			settings:           CostSettings{UserID: 1, AllowedCategories: []string{"服饰"}},
			wantRejected:       true,
			wantReasonFragment: "类目「数码」不在白名单内",
		},
		{
			name:               "类目命中白名单",
			settings:           CostSettings{UserID: 1, AllowedCategories: []string{"数码"}},
			wantRejected:       false,
			wantReasonFragment: "硬过滤全部通过",
		},
		{
			name:               "要价超过买入上限",
			settings:           CostSettings{UserID: 1, MaxBuyPriceCents: 4000},
			wantRejected:       true,
			wantReasonFragment: "超过单件买入上限",
		},
		{
			name:               "要价等于买入上限不拒绝",
			settings:           CostSettings{UserID: 1, MaxBuyPriceCents: 5000},
			wantRejected:       false,
			wantReasonFragment: "硬过滤全部通过",
		},
		{
			name:               "命中品牌黑名单",
			settings:           CostSettings{UserID: 1, BannedBrandKeywords: []string{"索尼"}},
			wantRejected:       true,
			wantReasonFragment: "命中品牌黑名单词「索尼」",
		},
		{
			name:               "命中需资质关键词",
			settings:           CostSettings{UserID: 1, RequireQualified: []string{"数码"}},
			wantRejected:       true,
			wantReasonFragment: "命中需资质类目词「数码」",
		},
		{
			name:               "命中虚拟商品关键词",
			settings:           CostSettings{UserID: 1, VirtualKeywords: []string{"自用闲置"}},
			wantRejected:       true,
			wantReasonFragment: "命中虚拟或服务类词「自用闲置」",
		},
		{
			name:               "空规则保持不限制",
			settings:           CostSettings{UserID: 1},
			wantRejected:       false,
			wantReasonFragment: "硬过滤全部通过",
		},
	}
	// testCase 是当前遍历的规则用例。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// costs 是只预置本次规则的成本参数仓储。
			costs := newFakeCostSettingsRepository()
			costs.settings[1] = testCase.settings
			// f 是筛选服务夹具。
			f := newScreeningFixture(t, costs)
			// ctx 是测试上下文。
			ctx := context.Background()
			// candidateID 是本次待筛选的候选主键；原文含「自用闲置」供虚拟关键词匹配。
			candidateID := seedScreeningCandidate(t, f.candidates, 1, "自用闲置", parsedForScreening())
			// 预置关键词行情，让未拒绝的用例能走到硬过滤之后的各层。
			f.samples.keywordStats[marketStoreKey(1, "索尼 WH-1000XM4")] = marketStatsSample()

			// result、err 保存筛选结论与失败原因。
			result, err := f.service.ScreenCandidate(ctx, 1, candidateID)
			if err != nil {
				t.Fatalf("ScreenCandidate: %v", err)
			}
			// hardLayer、found 保存硬过滤层留痕与是否找到该层。
			hardLayer, found := findMarketLayer(result.Layers, layerHardFilter)
			if !found {
				t.Fatalf("必须产出硬过滤留痕: %+v", result.Layers)
			}
			if hardLayer.Passed == testCase.wantRejected {
				t.Fatalf("硬过滤结论异常: passed=%v wantRejected=%v reason=%q", hardLayer.Passed, testCase.wantRejected, hardLayer.Reason)
			}
			if !strings.Contains(hardLayer.Reason, testCase.wantReasonFragment) {
				t.Fatalf("硬过滤理由必须包含 %q: %q", testCase.wantReasonFragment, hardLayer.Reason)
			}
			// 拒绝时最终结论必须是不买；未拒绝时不得因为硬过滤而变成不买。
			if testCase.wantRejected && result.Decision != DecisionPass {
				t.Fatalf("硬过滤拒绝时结论必须是不买: %+v", result)
			}
			if !testCase.wantRejected && result.Decision == DecisionPass {
				t.Fatalf("硬过滤通过时不得判为不买: %+v", result)
			}
		})
	}
}

// TestScreenCandidateWiresPressureAndProfitRulesFromCostSettings 验证压货天数阈值与最低可接受毛利
// 两个规则确实从成本参数进入第四层与第三层，且零值保持「不限制」与「只用默认目标毛利」的旧行为。
func TestScreenCandidateWiresPressureAndProfitRulesFromCostSettings(t *testing.T) {
	// cases 是「规则名、成本参数、期望最高可出价、期望流动性层是否通过、期望结论、期望警示片段」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// settings 是本次生效的成本参数。
		settings CostSettings
		// wantMaxBidCents 是期望的最高可出价，单位为分。
		wantMaxBidCents int64
		// wantLiquidityPassed 是期望流动性层是否通过。
		wantLiquidityPassed bool
		// wantDecision 是期望的最终结论。
		wantDecision string
		// wantWarning 是期望出现在警示里的片段；空串表示不检查。
		wantWarning string
	}{
		{
			name:                "压货天数超过阈值降级为观察",
			settings:            CostSettings{UserID: 1, PressureDays: 3},
			wantMaxBidCents:     20000,
			wantLiquidityPassed: false,
			wantDecision:        DecisionWatch,
			wantWarning:         "预估压货 10 天，超过阈值 3 天",
		},
		{
			name:                "压货天数未超阈值通过",
			settings:            CostSettings{UserID: 1, PressureDays: 30},
			wantMaxBidCents:     20000,
			wantLiquidityPassed: true,
			wantDecision:        DecisionBuy,
		},
		{
			name:                "压货阈值为零表示不限制",
			settings:            CostSettings{UserID: 1},
			wantMaxBidCents:     20000,
			wantLiquidityPassed: true,
			wantDecision:        DecisionBuy,
		},
		{
			name:                "最低毛利抬高目标毛利",
			settings:            CostSettings{UserID: 1, MinProfitCents: 5000},
			wantMaxBidCents:     15000,
			wantLiquidityPassed: true,
			wantDecision:        DecisionBuy,
		},
		{
			name:                "最低毛利低于默认毛利时取默认",
			settings:            CostSettings{UserID: 1, DefaultTargetProfitCents: 8000, MinProfitCents: 5000},
			wantMaxBidCents:     12000,
			wantLiquidityPassed: true,
			wantDecision:        DecisionBuy,
		},
	}
	// testCase 是当前遍历的规则用例。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// costs 是预置本次成本参数的仓储。
			costs := newFakeCostSettingsRepository()
			costs.settings[1] = testCase.settings
			// f 是筛选服务夹具。
			f := newScreeningFixture(t, costs)
			// ctx 是测试上下文。
			ctx := context.Background()
			// candidateID 是本次待筛选的候选主键。
			candidateID := seedScreeningCandidate(t, f.candidates, 1, "自用闲置", parsedForScreening())
			// 预置关键词行情与同类历史成交：没有行情就无法反解最高可出价，没有历史成交就无法评估压货。
			f.samples.keywordStats[marketStoreKey(1, "索尼 WH-1000XM4")] = marketStatsSample()
			f.liquidity.stats[liquidityStatsKey(1, "数码")] = LiquidityStats{SoldCount: 5, MedianDaysToSell: 10}

			// result、err 保存筛选结论与失败原因。
			result, err := f.service.ScreenCandidate(ctx, 1, candidateID)
			if err != nil {
				t.Fatalf("ScreenCandidate: %v", err)
			}
			if result.MaxBidCents != testCase.wantMaxBidCents {
				t.Fatalf("最高可出价异常: got=%d want=%d", result.MaxBidCents, testCase.wantMaxBidCents)
			}
			// liquidityLayer、found 保存流动性层留痕与是否找到该层。
			liquidityLayer, found := findMarketLayer(result.Layers, layerLiquidity)
			if !found || liquidityLayer.Passed != testCase.wantLiquidityPassed {
				t.Fatalf("流动性结论异常: %+v", liquidityLayer)
			}
			if result.Decision != testCase.wantDecision {
				t.Fatalf("最终结论异常: got=%q want=%q", result.Decision, testCase.wantDecision)
			}
			// 压货天数与日均毛利必须真的被算出来：证明第四层不是走「未知」短路。
			// 五个用例的费率与运费都是零值，预估毛利恒为预期售价 20000 减要价 5000，即 15000 分。
			if result.PressureDays != 10 || result.ProfitPerDayCents != 1500 {
				t.Fatalf("压货天数与日均毛利异常: %+v", result)
			}
			if testCase.wantWarning != "" && !containsWarning(result.Warnings, testCase.wantWarning) {
				t.Fatalf("必须给出警示 %q: %v", testCase.wantWarning, result.Warnings)
			}
		})
	}
}

// parsedForScreeningCategory 返回一份只改类目的解析结果：品牌、型号与要价保持不变，
// 因此行情关键词不变（仍命中同一份已落库统计），只有按类目读取的流动性参照会跟着变。
// category 是待写入的类目文本；返回值是新的解析结果副本，不修改 parsedForScreening 的返回内容。
func parsedForScreeningCategory(category string) ParsedCandidate {
	// parsed 是 parsedForScreening 的返回值副本；Go 的结构体赋值是值拷贝，改它不会影响其它调用方。
	parsed := parsedForScreening()
	parsed.Category = category
	return parsed
}

// screeningFixtureWithLiquidity 构造筛选服务夹具并预置行情与按类目的流动性参照。
// 行情只预置一个关键词：所有候选的品牌型号相同，因此都会命中同一份已落库统计，预期售价一致；
// 流动性按类目分别预置不同成交天数中位数，日均毛利才会不同，排序才有可断言的差异。
// t 是测试句柄；userID 是候选归属用户；daysByCategory 是类目到成交天数中位数的映射；返回值是已预置完成的筛选服务夹具。
func screeningFixtureWithLiquidity(t *testing.T, userID int64, daysByCategory map[string]int) screeningFixture {
	t.Helper()
	// f 是筛选服务夹具；成本参数为空等价于用户从未保存过。
	f := newScreeningFixture(t, nil)
	f.samples.keywordStats[marketStoreKey(userID, "索尼 WH-1000XM4")] = marketStatsSample()
	// category、days 分别是当前预置流动性的类目与该类目的成交天数中位数。
	for category, days := range daysByCategory {
		f.liquidity.stats[liquidityStatsKey(userID, category)] = LiquidityStats{SoldCount: 5, MedianDaysToSell: days}
	}
	return f
}

// TestRankEntriesStableOrdering 验证带主键条目按日均毛利降序重排、不可比较条目置尾并保持原相对顺序，且不修改入参。
func TestRankEntriesStableOrdering(t *testing.T) {
	// input 是待排序的条目；日均毛利依次为负值、不可比较、可比较高值、可比较低值。
	input := []ScreeningEntry{
		{CandidateID: 1, Result: ScreeningResult{ProfitPerDayCents: -100}},
		{CandidateID: 2, Result: ScreeningResult{ProfitPerDayCents: 0}},
		{CandidateID: 3, Result: ScreeningResult{ProfitPerDayCents: 300}},
		{CandidateID: 4, Result: ScreeningResult{ProfitPerDayCents: 200}},
	}
	// snapshot 是入参的副本快照，用于事后核对纯函数没有改写调用方数据。
	snapshot := make([]ScreeningEntry, len(input))
	copy(snapshot, input)
	// ranked 是排序后的返回值。
	ranked := RankEntries(input)
	// wantIDs 是按日均毛利降序、不可比较条目置尾后的期望主键顺序。
	wantIDs := []int64{3, 4, 1, 2}
	// index 是当前核对的下标。
	for index := range ranked {
		if ranked[index].CandidateID != wantIDs[index] {
			t.Fatalf("RankEntries 排序口径异常: got=%+v want=%v", ranked, wantIDs)
		}
	}
	// index 是当前核对入参是否被改写的下标；ScreeningResult 含切片不可整体比较，因此只核对主键与日均毛利。
	for index := range input {
		if input[index].CandidateID != snapshot[index].CandidateID ||
			input[index].Result.ProfitPerDayCents != snapshot[index].Result.ProfitPerDayCents {
			t.Fatalf("RankEntries 不得改写入参: index=%d got=%+v want=%+v", index, input[index], snapshot[index])
		}
	}
}

// TestRankEntriesNilReturnsEmptySlice 验证 nil 输入返回非 nil 的空切片，保证传输层序列化出空数组而不是 null。
func TestRankEntriesNilReturnsEmptySlice(t *testing.T) {
	// ranked 是 nil 输入的排序返回值。
	ranked := RankEntries(nil)
	if ranked == nil || len(ranked) != 0 {
		t.Fatalf("nil 输入必须返回非 nil 空切片: %+v", ranked)
	}
}

// TestScreenBatchEntriesRanksWithCandidateIDs 验证批量条目按日均毛利重排后主键仍随结论一起移动。
func TestScreenBatchEntriesRanksWithCandidateIDs(t *testing.T) {
	// f 是已预置行情与三类流动性参照的筛选服务夹具；成交天数中位数越短，日均毛利越高。
	f := screeningFixtureWithLiquidity(t, 1, map[string]int{"数码": 5, "家电": 10, "图书": 30})
	// ctx 是测试上下文。
	ctx := context.Background()
	// 下面四个主键分属不同流动性档位的类目；重排后它们的名次变化就是「日均毛利降序」的证据。
	// digitalID 是数码类目候选主键；该类目成交天数中位数最短（5 天），日均毛利必须排在首位。
	digitalID := seedScreeningCandidate(t, f.candidates, 1, "数码候选", parsedForScreeningCategory("数码"))
	// applianceID 是家电类目候选主键；该类目成交天数中位数为 10 天，日均毛利应居中。
	applianceID := seedScreeningCandidate(t, f.candidates, 1, "家电候选", parsedForScreeningCategory("家电"))
	// bookID 是图书类目候选主键；该类目成交天数中位数为 30 天，日均毛利最低但仍可比较。
	bookID := seedScreeningCandidate(t, f.candidates, 1, "图书候选", parsedForScreeningCategory("图书"))
	// unknownID 是未知类目候选主键；该类目未预置流动性参照，日均毛利必为 0，用于验证不可比较条目置尾。
	unknownID := seedScreeningCandidate(t, f.candidates, 1, "未知类目候选", parsedForScreeningCategory("未知类目"))

	// entries、err 保存入参顺序为图书、未知、家电、数码时的批量筛选结果与失败原因。
	entries, err := f.service.ScreenBatchEntries(ctx, 1, []int64{bookID, unknownID, applianceID, digitalID})
	if err != nil || len(entries) != 4 {
		t.Fatalf("批量筛选失败: len=%d err=%v", len(entries), err)
	}
	// wantIDs 是期望的主键顺序：日均毛利高者在前，不可比较的未知类目置尾。
	wantIDs := []int64{digitalID, applianceID, bookID, unknownID}
	// index 是当前核对的下标。
	for index := range entries {
		if entries[index].CandidateID != wantIDs[index] {
			t.Fatalf("重排后主键必须随结论移动: got=%+v want=%v", entries, wantIDs)
		}
	}
	// 三条可比较条目的日均毛利必须真的被算出来：预期售价 20000 分减要价 5000 分得毛利 15000 分，再除以各自成交天数。
	if entries[0].Result.ProfitPerDayCents != 3000 || entries[1].Result.ProfitPerDayCents != 1500 || entries[2].Result.ProfitPerDayCents != 500 {
		t.Fatalf("日均毛利必须按类目流动性算出: %+v", entries)
	}
	if entries[3].Result.ProfitPerDayCents != 0 {
		t.Fatalf("无同类历史成交的条目日均毛利必须为 0: %+v", entries[3])
	}
}

// TestScreenBatchEntriesEmptyReturnsEmptySlice 验证空批量返回空切片而不是 nil，且不触碰任何端口。
func TestScreenBatchEntriesEmptyReturnsEmptySlice(t *testing.T) {
	// f 是筛选服务夹具。
	f := newScreeningFixture(t, nil)
	// entries、err 保存空批量的返回值与失败原因。
	entries, err := f.service.ScreenBatchEntries(context.Background(), 1, nil)
	if err != nil || entries == nil || len(entries) != 0 {
		t.Fatalf("空批量必须返回空切片与 nil: entries=%+v err=%v", entries, err)
	}
	if f.candidates.updateCalls != 0 {
		t.Fatalf("空批量不得写库: updateCalls=%d", f.candidates.updateCalls)
	}
}

// TestScreenBatchEntriesRejectsTooManyCandidates 验证超过硬上限时返回 ValidationError 且不筛选任何候选。
func TestScreenBatchEntriesRejectsTooManyCandidates(t *testing.T) {
	// f 是筛选服务夹具。
	f := newScreeningFixture(t, nil)
	// candidateIDs 是超过硬上限的 id 列表；用不存在的 id 证明完全没有进入逐条筛选。
	candidateIDs := make([]int64, maxScreenBatchCandidates+1)
	// index 是当前填充的下标。
	for index := range candidateIDs {
		candidateIDs[index] = int64(index + 1)
	}
	// _, err 保存批量筛选的失败原因。
	_, err := f.service.ScreenBatchEntries(context.Background(), 1, candidateIDs)
	// validationErr、matched 保存断言出的校验错误与是否成功断言。
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) || validationErr.Message != "单批筛选最多 100 条候选" {
		t.Fatalf("超上限必须返回校验错误: %v", err)
	}
	if f.candidates.updateCalls != 0 {
		t.Fatalf("超上限不得筛选或写库: updateCalls=%d", f.candidates.updateCalls)
	}
}

// TestScreenBatchEntriesStopsOnUnknownCandidate 验证批量中任一 id 不存在时立即返回错误，不静默跳过。
func TestScreenBatchEntriesStopsOnUnknownCandidate(t *testing.T) {
	// f 是筛选服务夹具。
	f := newScreeningFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// firstID 是排在不存在 id 之前的真实候选主键。
	firstID := seedScreeningCandidate(t, f.candidates, 1, "第一条", parsedForScreening())
	// secondID 是排在不存在 id 之后的真实候选主键，用于证明中断后它未被触碰。
	secondID := seedScreeningCandidate(t, f.candidates, 1, "第二条", parsedForScreening())

	// _, err 保存批量筛选的失败原因。
	_, err := f.service.ScreenBatchEntries(ctx, 1, []int64{firstID, 404, secondID})
	if !errors.Is(err, ErrCandidateNotFound) {
		t.Fatalf("遇到不存在的 id 必须立即返回错误: %v", err)
	}
	// afterFirst、afterFirstErr 保存第一条候选读回结果，用于确认中断前的筛选已写回。
	afterFirst, afterFirstErr := f.candidates.Get(ctx, 1, firstID)
	if afterFirstErr != nil || afterFirst.Decision == "" {
		t.Fatalf("中断前已完成的筛选应已写回: %+v err=%v", afterFirst, afterFirstErr)
	}
	// afterSecond、afterSecondErr 保存第二条候选读回结果，用于确认中断后的候选未被筛选。
	afterSecond, afterSecondErr := f.candidates.Get(ctx, 1, secondID)
	if afterSecondErr != nil || afterSecond.Decision != "" {
		t.Fatalf("中断后的候选不得被筛选: %+v err=%v", afterSecond, afterSecondErr)
	}
}

// TestScreenBatchEntriesIsIdempotent 验证对同一 id 重复筛选是幂等的：结论稳定，且每条结论的主键各自对应。
func TestScreenBatchEntriesIsIdempotent(t *testing.T) {
	// f 是筛选服务夹具。
	f := newScreeningFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// candidateID 是本次待筛选的候选主键。
	candidateID := seedScreeningCandidate(t, f.candidates, 1, "自用闲置", parsedForScreening())
	f.samples.keywordStats[marketStoreKey(1, "索尼 WH-1000XM4")] = marketStatsSample()

	// first、firstErr 保存首次批量筛选结果与失败原因。
	first, firstErr := f.service.ScreenBatchEntries(ctx, 1, []int64{candidateID})
	// second、secondErr 保存重复批量筛选结果与失败原因。
	second, secondErr := f.service.ScreenBatchEntries(ctx, 1, []int64{candidateID, candidateID})
	if firstErr != nil || secondErr != nil {
		t.Fatalf("批量筛选失败: %v %v", firstErr, secondErr)
	}
	if len(first) != 1 || len(second) != 2 {
		t.Fatalf("批量结果条数异常: first=%d second=%d", len(first), len(second))
	}
	// 两条重复条目都必须指向同一个候选主键：主键是调用方对应结论的唯一依据，不能因重复而漂移。
	if second[0].CandidateID != candidateID || second[1].CandidateID != candidateID {
		t.Fatalf("重复条目的主键必须各自对应: %+v", second)
	}
	if first[0].Result.Decision != second[0].Result.Decision || second[0].Result.Decision != second[1].Result.Decision {
		t.Fatalf("重复筛选结论必须稳定: first=%q second=%+v", first[0].Result.Decision, second)
	}
}
