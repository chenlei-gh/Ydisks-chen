package adapter

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
)

// testResaleMarketRotatedMarker 是测试专用的凭证轮换标记，用来断言凭证值不会出现在任何错误信息里。
const testResaleMarketRotatedMarker = "rotated-credential-marker"

// fakeResaleMarketClient 只实现全站行情搜索能力，其余平台能力由嵌入接口占位。
type fakeResaleMarketClient struct {
	// mtop.Client 保留未涉及本切片的平台能力占位。
	mtop.Client
	// page 是模拟平台返回的单页结果；nil 表示平台没有给出结果指针。
	page *mtop.MarketSearchPage
	// err 是模拟平台返回的错误。
	err error
	// calls 记录平台搜索被调用的次数，用于断言一次用户操作最多一次平台请求。
	calls int
	// gotCookies 记录最近一次收到的扁平凭证，仅用于确认凭证确实被交给平台调用。
	gotCookies string
	// gotKeyword 记录最近一次收到的搜索关键词。
	gotKeyword string
	// gotPage 记录最近一次收到的页码。
	gotPage int
	// beforeReturn 在返回结果前执行一次，用于模拟并发流程改写凭证或本次会话轮换。
	beforeReturn func(ctx context.Context)
}

// SearchMarketItems 返回预设结果并记录调用次数。
// ctx 交给 beforeReturn，便于测试在平台调用期间改写 Cookie 会话或数据库凭证。
func (c *fakeResaleMarketClient) SearchMarketItems(ctx context.Context, cookiesStr, keyword string, page int) (*mtop.MarketSearchPage, error) {
	c.calls++
	c.gotCookies = cookiesStr
	c.gotKeyword = keyword
	c.gotPage = page
	if c.beforeReturn != nil {
		c.beforeReturn(ctx)
	}
	return c.page, c.err
}

// unsupportedResaleMarketClient 只实现平台基础接口，故意不提供全站行情搜索能力。
type unsupportedResaleMarketClient struct {
	// mtop.Client 保留全部平台基础能力占位。
	mtop.Client
}

// resaleMarketTestPage 返回一页字段齐全的平台行情结果。
// updatedCookies 是该页附带的扁平凭证轮换值；为空表示平台没有轮换凭证。
func resaleMarketTestPage(updatedCookies string) *mtop.MarketSearchPage {
	return &mtop.MarketSearchPage{
		Items: []mtop.MarketSearchItem{
			{
				ItemID: "item-1", Title: "二手显示器", PriceCents: 12000, Shipping: "运费 12 元", FreeShipping: false,
				ShippingCents: 1200, WantCount: 12, SoldCount: 3, ConditionText: "95 新", Category: "手机数码",
				SellerID: "seller-1", DetailURL: "https://example.test/item/1", ImageURL: "https://example.test/img/1.png",
			},
			{
				ItemID: "item-2", Title: "全新键盘", PriceCents: 9900, Shipping: "包邮", FreeShipping: true,
				ShippingCents: 0, WantCount: 5, SoldCount: 1, ConditionText: "全新", Category: "电脑配件",
				SellerID: "seller-2", DetailURL: "https://example.test/item/2", ImageURL: "https://example.test/img/2.png",
			},
		},
		// TotalCountProvided 明确为 true：平台确实给出了命中总数，因此 TotalCount=57 是真事实而不是「未提供」。
		Page: 1, HasMore: true, TotalCount: 57, TotalCountProvided: true, UpdatedCookies: updatedCookies,
	}
}

// newTestResaleMarketSearcher 构造注入了平台替身的行情搜索适配器。
// store 是测试数据库；client 是平台替身。
func newTestResaleMarketSearcher(store *db.Store, client MTOPClient) *ResaleMarketSearcher {
	return NewResaleMarketSearcher(store, func() MTOPClient { return client })
}

// TestResaleMarketSearcherIssuesSinglePlatformRequest 验证一次用户操作只对应一次平台请求，参数原样透传，样本归属字段留零值。
func TestResaleMarketSearcherIssuesSinglePlatformRequest(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 是记录调用次数的平台替身。
	client := &fakeResaleMarketClient{page: resaleMarketTestPage("")}
	// searcher 是待测适配器。
	searcher := newTestResaleMarketSearcher(store, client)

	// page、err 保存应用层单页结果与失败原因。
	page, err := searcher.SearchMarketItems(ctx, "cid", "显示器", 1)
	if err != nil {
		t.Fatalf("SearchMarketItems: %v", err)
	}
	if client.calls != 1 {
		t.Fatalf("一次搜索必须只对应一次平台请求，got %d", client.calls)
	}
	if client.gotKeyword != "显示器" || client.gotPage != 1 {
		t.Fatalf("关键词与页码必须原样透传: keyword=%q page=%d", client.gotKeyword, client.gotPage)
	}
	if !strings.Contains(client.gotCookies, "unb=1") {
		t.Fatalf("平台调用必须收到账号凭证")
	}
	if page.Page != 1 || !page.HasMore || page.TotalCount != 57 || !page.TotalCountProvided {
		t.Fatalf("分页信息与「平台是否给出命中总数」必须原样透传: %+v", page)
	}
	if len(page.Samples) != 2 {
		t.Fatalf("样本条数必须与平台一致，got %d", len(page.Samples))
	}
	// first 是第一条样本，用于逐字段核对平台字段到应用模型的映射。
	first := page.Samples[0]
	if first.ItemID != "item-1" || first.Title != "二手显示器" || first.PriceCents != 12000 ||
		first.ShippingCents != 1200 || first.FreeShipping || first.WantCount != 12 || first.SoldCount != 3 ||
		first.ConditionText != "95 新" || first.Category != "手机数码" || first.SellerID != "seller-1" ||
		first.DetailURL != "https://example.test/item/1" || first.ImageURL != "https://example.test/img/1.png" {
		t.Fatalf("平台字段映射不完整: %+v", first)
	}
	if first.ID != 0 || first.UserID != 0 || first.Keyword != "" || first.SampledAtUnix != 0 || first.CreatedAtUnix != 0 {
		t.Fatalf("归属与时间必须由应用层补全，适配器不得写入: %+v", first)
	}
	// second 是第二条样本，用于确认包邮样本的运费为 0 且标记保留。
	second := page.Samples[1]
	if !second.FreeShipping || second.ShippingCents != 0 {
		t.Fatalf("包邮样本必须保留包邮标记且运费为 0: %+v", second)
	}
}

// TestResaleMarketSearcherStopsOnPlatformFailure 验证风控、会话失效与令牌重试耗尽都立即中止，不重试且凭证不进入错误信息。
func TestResaleMarketSearcherStopsOnPlatformFailure(t *testing.T) {
	// cases 是「名称、平台错误、是否风控」组合，覆盖三类必须立即中止的平台失败。
	cases := []struct {
		// name 是子测试名称。
		name string
		// platformErr 是该子测试注入的平台错误。
		platformErr error
		// wantRisk 表示该错误是否必须被识别为风控验证。
		wantRisk bool
	}{
		{
			name: "风控验证",
			platformErr: &mtop.MTopResponseError{
				API: "行情搜索接口", Kind: mtop.MTopErrorRiskVerification, Ret: []string{"FAIL_SYS_USER_VALIDATE"},
			},
			wantRisk: true,
		},
		{
			name: "登录会话失效",
			platformErr: &mtop.MTopResponseError{
				API: "行情搜索接口", Kind: mtop.MTopErrorSessionExpired, Ret: []string{"FAIL_SYS_SESSION_EXPIRED"},
			},
		},
		{
			name:        "令牌重试耗尽",
			platformErr: errors.New("行情搜索 token 重试失败: 重试次数已耗尽"),
		},
	}
	// testCase 是当前遍历的失败组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// store、cleanup 是当前子测试独占的测试数据库及其关闭函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// client 同时返回轮换后的凭证与平台错误，用于断言错误里不出现凭证值。
			client := &fakeResaleMarketClient{
				page: resaleMarketTestPage("unb=1; _m_h5_tk=" + testResaleMarketRotatedMarker),
				err:  testCase.platformErr,
			}
			// searcher 是待测适配器。
			searcher := newTestResaleMarketSearcher(store, client)

			// page、err 保存应用层结果与失败原因。
			page, err := searcher.SearchMarketItems(ctx, "cid", "显示器", 1)
			if err == nil {
				t.Fatalf("平台失败必须返回错误，got %+v", page)
			}
			if client.calls != 1 {
				t.Fatalf("平台失败后不得重试，平台请求次数 got %d", client.calls)
			}
			if len(page.Samples) != 0 {
				t.Fatalf("平台失败时不得返回样本: %+v", page)
			}
			if strings.Contains(err.Error(), testResaleMarketRotatedMarker) {
				t.Fatalf("错误信息不得包含凭证值: %v", err)
			}
			// gotRisk 保存适配器返回错误的风控判定结果，用来确认协议层分类没有被适配器抹平。
			gotRisk := mtop.IsRiskVerificationErr(err)
			if gotRisk != testCase.wantRisk {
				t.Fatalf("风控判定必须与平台分类一致: want %v got %v err=%v", testCase.wantRisk, gotRisk, err)
			}
		})
	}
}

// TestResaleMarketSearcherRejectsUninitialized 验证未装配时拒绝，且不触碰数据库与平台。
func TestResaleMarketSearcherRejectsUninitialized(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 是记录调用次数的平台替身。
	client := &fakeResaleMarketClient{page: resaleMarketTestPage("")}
	// cases 是「名称、适配器」组合，覆盖空指针、空 store、缺失凭证仓储与缺失客户端工厂四种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// searcher 是待测适配器实例。
		searcher *ResaleMarketSearcher
	}{
		{name: "空指针适配器", searcher: nil},
		{name: "空 store", searcher: NewResaleMarketSearcher(nil, func() MTOPClient { return client })},
		{name: "store 缺少凭证仓储", searcher: NewResaleMarketSearcher(&db.Store{}, func() MTOPClient { return client })},
		{name: "缺少客户端工厂", searcher: NewResaleMarketSearcher(&db.Store{Cookies: &db.Cookies{}}, nil)},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// page、err 保存调用结果与失败原因。
			page, err := testCase.searcher.SearchMarketItems(ctx, "cid", "显示器", 1)
			if err == nil {
				t.Fatalf("未装配必须拒绝，got %+v", page)
			}
			if client.calls != 0 {
				t.Fatalf("未装配时不得发起平台请求，got %d", client.calls)
			}
		})
	}
}

// TestResaleMarketSearcherRejectsInvalidInput 验证空账号标识、账号不存在与凭证不可用都在平台请求之前被拒绝。
func TestResaleMarketSearcherRejectsInvalidInput(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// admin 是测试库中已存在的用户，用于补一条凭证为空的账号。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatalf("读取管理员用户: %v", adminErr)
	}
	// saveErr 保存创建空凭证账号的失败原因。
	if saveErr := store.Cookies.Save(ctx, "blank", "unb=1;", admin.ID); saveErr != nil {
		t.Fatalf("创建测试账号: %v", saveErr)
	}
	// blankErr 保存把该账号凭证清空的失败原因；清空后账号存在但没有可用凭证。
	if blankErr := store.Cookies.UpdateRenewalCookie(ctx, "blank", "", "", time.Now().Unix()); blankErr != nil {
		t.Fatalf("清空账号凭证: %v", blankErr)
	}
	// client 是记录调用次数的平台替身。
	client := &fakeResaleMarketClient{page: resaleMarketTestPage("")}
	// searcher 是待测适配器。
	searcher := newTestResaleMarketSearcher(store, client)

	// cases 是「名称、账号标识、期望错误片段」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// accountID 是本次调用传入的账号标识。
		accountID string
		// wantFragment 是错误信息中必须出现的片段。
		wantFragment string
	}{
		{name: "空账号标识", accountID: "  ", wantFragment: "账号标识不能为空"},
		{name: "账号不存在", accountID: "missing-account", wantFragment: "账号不存在"},
		{name: "凭证不可用", accountID: "blank", wantFragment: "凭证不可用"},
	}
	// testCase 是当前遍历的输入组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// page、err 保存调用结果与失败原因。
			page, err := searcher.SearchMarketItems(ctx, testCase.accountID, "显示器", 1)
			if err == nil {
				t.Fatalf("非法输入必须拒绝，got %+v", page)
			}
			if !strings.Contains(err.Error(), testCase.wantFragment) {
				t.Fatalf("错误信息必须说明原因: want %q got %v", testCase.wantFragment, err)
			}
			if client.calls != 0 {
				t.Fatalf("非法输入时不得发起平台请求，got %d", client.calls)
			}
		})
	}
}

// TestResaleMarketSearcherRejectsUnsupportedClient 验证平台客户端不具备搜索能力时明确报错，且不读取任何账号凭证。
func TestResaleMarketSearcherRejectsUnsupportedClient(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// searcher 是注入了不支持搜索能力客户端的适配器。
	searcher := newTestResaleMarketSearcher(store, &unsupportedResaleMarketClient{})

	// page、err 保存调用结果与失败原因；账号不存在时若先读凭证会得到「账号不存在」，因此该断言同时证明能力检查在前。
	page, err := searcher.SearchMarketItems(ctx, "missing-account", "显示器", 1)
	if !errors.Is(err, errResaleMarketSearchUnsupported) {
		t.Fatalf("不支持搜索能力必须返回明确错误，got page=%+v err=%v", page, err)
	}
	if strings.Contains(err.Error(), "账号不存在") {
		t.Fatalf("能力检查必须先于凭证读取: %v", err)
	}
}

// TestResaleMarketSearcherRejectsNilClientAndNilPage 验证客户端工厂返回空与平台返回空结果指针都按失败处理。
func TestResaleMarketSearcherRejectsNilClientAndNilPage(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// nilClientSearcher 是客户端工厂返回空的适配器。
	nilClientSearcher := NewResaleMarketSearcher(store, func() MTOPClient { return nil })
	// page、nilClientErr 保存调用结果与失败原因。
	page, nilClientErr := nilClientSearcher.SearchMarketItems(ctx, "cid", "显示器", 1)
	if nilClientErr == nil {
		t.Fatalf("客户端未装配必须拒绝，got %+v", page)
	}

	// nilPageClient 是返回空结果指针且无错误的平台替身。
	nilPageClient := &fakeResaleMarketClient{}
	// nilPageSearcher 是注入了该替身的适配器。
	nilPageSearcher := newTestResaleMarketSearcher(store, nilPageClient)
	// emptyPage、nilPageErr 保存调用结果与失败原因。
	emptyPage, nilPageErr := nilPageSearcher.SearchMarketItems(ctx, "cid", "显示器", 1)
	if nilPageErr == nil {
		t.Fatalf("平台未给出结果必须按失败处理，got %+v", emptyPage)
	}
	if nilPageClient.calls != 1 {
		t.Fatalf("平台请求次数必须为 1，got %d", nilPageClient.calls)
	}
}

// TestResaleMarketSearcherRejectsChangedCredential 验证平台调用期间凭证被并发更新时拒绝写回，避免旧响应覆盖新凭证。
func TestResaleMarketSearcherRejectsChangedCredential(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 在平台调用期间改写数据库凭证，模拟并发流程写入更新凭证。
	client := &fakeResaleMarketClient{
		page: resaleMarketTestPage("unb=1; _m_h5_tk=" + testResaleMarketRotatedMarker),
		beforeReturn: func(context.Context) {
			// concurrentErr 保存并发流程写入新凭证的失败原因。
			if concurrentErr := store.Cookies.UpdateRenewalCookie(ctx, "cid", "unb=9; _m_h5_tk=concurrent;", "", time.Now().Unix()); concurrentErr != nil {
				t.Fatalf("并发写入凭证: %v", concurrentErr)
			}
		},
	}
	// searcher 是待测适配器。
	searcher := newTestResaleMarketSearcher(store, client)

	// page、err 保存调用结果与失败原因。
	page, err := searcher.SearchMarketItems(ctx, "cid", "显示器", 1)
	if !errors.Is(err, errChatCredentialChanged) {
		t.Fatalf("凭证指纹变化必须拒绝写回，got page=%+v err=%v", page, err)
	}
	if strings.Contains(err.Error(), testResaleMarketRotatedMarker) || strings.Contains(err.Error(), "concurrent") {
		t.Fatalf("错误信息不得包含凭证值: %v", err)
	}
	// latest、latestErr 保存并发写入后的凭证视图，用于确认旧响应没有覆盖新凭证。
	latest, latestErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
	if latestErr != nil {
		t.Fatalf("读取账号凭证: %v", latestErr)
	}
	if !strings.Contains(latest.Value, "_m_h5_tk=concurrent") {
		t.Fatalf("并发写入的新凭证不得被旧响应覆盖")
	}
}

// TestResaleMarketSearcherPersistsSessionRotation 验证权威 Cookie 会话轮换被写回，且完整快照保留在 metadata 中。
func TestResaleMarketSearcherPersistsSessionRotation(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// initialSnapshot 是请求前的完整 Cookie Jar。
	initialSnapshot := []cookierefresh.BrowserCookie{{Name: "unb", Value: "1", Domain: ".goofish.com", Path: "/"}}
	// seedErr 保存写入带完整快照账号的失败原因。
	if seedErr := store.Cookies.UpdateRenewalCookie(ctx, "cid", "unb=1;", cookierefresh.MetadataWithSnapshot("", initialSnapshot), time.Now().Unix()); seedErr != nil {
		t.Fatalf("写入带快照的账号凭证: %v", seedErr)
	}
	// rotatedSnapshot 是平台响应后应成为权威状态的完整 Cookie Jar。
	rotatedSnapshot := []cookierefresh.BrowserCookie{
		{Name: "unb", Value: "1", Domain: ".goofish.com", Path: "/"},
		{Name: "_m_h5_tk", Value: testResaleMarketRotatedMarker, Domain: ".goofish.com", Path: "/"},
	}
	// client 在平台调用期间把轮换后的完整快照写进本次请求的 Cookie 会话。
	client := &fakeResaleMarketClient{
		page: resaleMarketTestPage(""),
		beforeReturn: func(requestContext context.Context) {
			// session 是本次请求的 Cookie 会话；未装配会话时说明适配器没有创建权威上下文。
			session := mtop.CookieSessionFromContext(requestContext)
			if session == nil {
				t.Fatalf("带完整快照的账号必须使用权威 Cookie 会话")
			}
			session.ReplaceSnapshot(rotatedSnapshot)
		},
	}
	// searcher 是待测适配器。
	searcher := newTestResaleMarketSearcher(store, client)

	// page、err 保存应用层结果与失败原因。
	page, err := searcher.SearchMarketItems(ctx, "cid", "显示器", 1)
	if err != nil {
		t.Fatalf("SearchMarketItems: %v", err)
	}
	if len(page.Samples) != 2 {
		t.Fatalf("会话轮换不得影响结果: %+v", page)
	}
	// latest、latestErr 保存写回后的凭证视图。
	latest, latestErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
	if latestErr != nil {
		t.Fatalf("读取账号凭证: %v", latestErr)
	}
	if !strings.Contains(latest.Value, "_m_h5_tk="+testResaleMarketRotatedMarker) {
		t.Fatalf("轮换后的凭证必须写回")
	}
	// persisted、complete 保存写回后的完整快照及其权威性。
	persisted, complete := cookierefresh.SnapshotFromMetadataOK(latest.MetadataJSON)
	if !complete || len(persisted) != 2 {
		t.Fatalf("写回后必须保留完整快照: complete=%v snapshot=%+v", complete, persisted)
	}
}

// TestResaleMarketSearcherPersistsFlatCookies 验证没有权威会话时平台返回的扁平凭证被写回，且不会伪造完整快照。
func TestResaleMarketSearcherPersistsFlatCookies(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 返回附带扁平凭证轮换值的单页结果。
	client := &fakeResaleMarketClient{page: resaleMarketTestPage("unb=1; _m_h5_tk=" + testResaleMarketRotatedMarker)}
	// searcher 是待测适配器。
	searcher := newTestResaleMarketSearcher(store, client)

	// page、err 保存应用层结果与失败原因。
	page, err := searcher.SearchMarketItems(ctx, "cid", "显示器", 1)
	if err != nil {
		t.Fatalf("SearchMarketItems: %v", err)
	}
	if len(page.Samples) != 2 {
		t.Fatalf("样本条数必须与平台一致: %+v", page)
	}
	// latest、latestErr 保存写回后的凭证视图。
	latest, latestErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
	if latestErr != nil {
		t.Fatalf("读取账号凭证: %v", latestErr)
	}
	if !strings.Contains(latest.Value, "_m_h5_tk="+testResaleMarketRotatedMarker) {
		t.Fatalf("扁平凭证轮换必须写回")
	}
	// snapshot、complete 保存写回后的快照及其权威性；扁平响应不得冒充完整 Cookie Jar。
	snapshot, complete := cookierefresh.SnapshotFromMetadataOK(latest.MetadataJSON)
	if complete || snapshot != nil {
		t.Fatalf("扁平响应不得写入完整快照: complete=%v snapshot=%+v", complete, snapshot)
	}
}

// 编译期确认平台替身同时满足平台基础接口与全站行情搜索能力。
var (
	_ mtop.Client              = (*fakeResaleMarketClient)(nil)
	_ mtop.MarketSearcher      = (*fakeResaleMarketClient)(nil)
	_ mtop.Client              = (*unsupportedResaleMarketClient)(nil)
	_ resaleapp.MarketSearcher = (*ResaleMarketSearcher)(nil)
)
