package adapter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
)

// testResaleRepriceRotatedMarker 是测试专用的凭证轮换标记，用来断言凭证值不会出现在任何错误信息里。
const testResaleRepriceRotatedMarker = "reprice-rotated-credential-marker"

// fakeResaleRepriceClient 只实现在售改价能力，其余平台能力由嵌入接口占位。
// 改价能力刻意不在 mtop.Client 接口内，因此本替身必须单独实现 EditItemPrice 才能通过适配器的类型断言。
type fakeResaleRepriceClient struct {
	// mtop.Client 保留未涉及本切片的平台能力占位。
	mtop.Client
	// result 是模拟平台返回的改价结果；nil 表示平台没有给出结果指针。
	result *mtop.ItemEditPriceResult
	// err 是模拟平台返回的错误。
	err error
	// calls 记录改价方法被调用的次数，用于断言一次用户操作最多一次平台改价调用。
	calls int
	// gotCookies 记录最近一次收到的扁平凭证，仅用于确认凭证确实被交给平台调用。
	gotCookies string
	// gotItemID 记录最近一次收到的平台商品标识，用于断言商品标识原样透传。
	gotItemID string
	// gotNewPriceCents 记录最近一次收到的改价目标价（单位：分），用于断言目标价原样透传。
	gotNewPriceCents int64
	// beforeReturn 在返回结果前执行一次，用于模拟并发流程改写凭证或本次会话轮换。
	beforeReturn func(ctx context.Context)
}

// EditItemPrice 返回预设结果并记录调用次数。
// ctx 交给 beforeReturn，便于测试在平台调用期间改写 Cookie 会话或数据库凭证；
// cookiesStr 只用于确认凭证被交给平台调用，禁止写入任何断言输出。
func (c *fakeResaleRepriceClient) EditItemPrice(ctx context.Context, cookiesStr, itemID string, newPriceCents int64) (*mtop.ItemEditPriceResult, error) {
	c.calls++
	c.gotCookies = cookiesStr
	c.gotItemID = itemID
	c.gotNewPriceCents = newPriceCents
	if c.beforeReturn != nil {
		c.beforeReturn(ctx)
	}
	return c.result, c.err
}

// unsupportedResaleRepriceClient 只实现平台基础接口，故意不提供在售改价能力。
type unsupportedResaleRepriceClient struct {
	// mtop.Client 保留全部平台基础能力占位；它不含改价方法，因此适配器的能力断言必然失败。
	mtop.Client
}

// newTestResaleRepricer 构造注入了平台替身的在售改价适配器。
// store 是测试数据库；client 是平台替身；返回值是待测适配器。
func newTestResaleRepricer(store *db.Store, client MTOPClient) *ResaleRepricer {
	return NewResaleRepricer(store, func() MTOPClient { return client })
}

// resaleRepriceTestInput 返回一份字段齐全的改价入参。
// cookieID 与 itemID 分别对应测试库中已存在的账号与一件假想的在售商品；返回值是改价入参。
func resaleRepriceTestInput(cookieID, itemID string) resaleapp.DraftRepriceInput {
	return resaleapp.DraftRepriceInput{UserID: 1, CookieID: cookieID, DraftID: 7, ItemID: itemID}
}

// readResaleRepriceCredential 读取测试库中的账号凭证视图，供凭证写回断言使用。
// t 是测试句柄；store 是测试数据库；cookieID 是账号标识；返回值是解密后的凭证视图。
func readResaleRepriceCredential(t *testing.T, store *db.Store, cookieID string) db.CookiePlatformRuntimeData {
	t.Helper()
	// data、readErr 保存凭证视图与读取失败原因。
	data, readErr := store.Cookies.GetCookiePlatformRuntimeData(context.Background(), cookieID)
	if readErr != nil {
		t.Fatalf("读取账号凭证: %v", readErr)
	}
	return data
}

// TestResaleRepricerIssuesSinglePlatformRequest 验证一次改价操作只对应一次平台改价调用，
// 且账号、商品标识与目标价原样透传，平台未轮换凭证时不得改写库内凭证。
func TestResaleRepricerIssuesSinglePlatformRequest(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// before 是请求前的凭证视图，用于确认没有发生任何写回。
	before := readResaleRepriceCredential(t, store, "cid")
	// client 是记录调用次数的平台替身；结果不带新凭证，因此适配器不得写回任何凭证。
	client := &fakeResaleRepriceClient{result: &mtop.ItemEditPriceResult{BeforePriceCents: 18000, AppliedPriceCents: 16200}}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricer(store, client)

	// result、repriceErr 保存适配器的改价结果与失败原因。
	result, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("cid", "item-1"), 16200)
	if repriceErr != nil {
		t.Fatalf("RepriceDraft: %v", repriceErr)
	}
	if client.calls != 1 {
		t.Fatalf("一次改价必须只对应一次平台改价调用，got %d", client.calls)
	}
	if client.gotItemID != "item-1" {
		t.Fatalf("平台商品标识必须原样透传，got %q", client.gotItemID)
	}
	if client.gotNewPriceCents != 16200 {
		t.Fatalf("改价目标价必须原样透传（单位：分），got %d", client.gotNewPriceCents)
	}
	if !strings.Contains(client.gotCookies, "unb=1") {
		t.Fatalf("平台调用必须收到账号凭证")
	}
	if result.BeforePriceCents != 18000 || result.AppliedPriceCents != 16200 {
		t.Fatalf("平台价格必须原样透传: before=%d applied=%d", result.BeforePriceCents, result.AppliedPriceCents)
	}
	if result.FloorPriceCents != 0 {
		t.Fatalf("底价由应用层本地闸门确认，端口返回值必须留 0，got %d", result.FloorPriceCents)
	}
	if result.Skipped {
		t.Fatalf("平台已执行改价时不得标记为被本地闸门拦下")
	}
	// after 是请求后的凭证视图；平台未轮换凭证时三个字段都必须与请求前完全一致。
	after := readResaleRepriceCredential(t, store, "cid")
	if after.Value != before.Value || after.MetadataJSON != before.MetadataJSON || after.LastRefreshAt != before.LastRefreshAt {
		t.Fatalf("平台未轮换凭证时不得改写库内凭证: before=%+v after=%+v", before, after)
	}
}

// TestResaleRepricerPassesThroughPlatformPrices 验证写前平台快照售价与生效售价原样透传。
//
// 这条断言防的是「BeforePriceCents 恒为 0」的致命回归：应用层靠写前售价核对本次确实是降价，
// 缺它会让每一次改价都被判成不确定并永久熔断。
func TestResaleRepricerPassesThroughPlatformPrices(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 返回平台实际给出的写前售价与生效售价；两者都不等于改价目标价的默认零值。
	client := &fakeResaleRepriceClient{result: &mtop.ItemEditPriceResult{BeforePriceCents: 19800, AppliedPriceCents: 19700}}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricer(store, client)

	// result、repriceErr 保存适配器的改价结果与失败原因。
	result, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("cid", "item-1"), 19700)
	if repriceErr != nil {
		t.Fatalf("RepriceDraft: %v", repriceErr)
	}
	if result.BeforePriceCents != 19800 {
		t.Fatalf("写前平台快照售价必须原样取自平台结果，got %d", result.BeforePriceCents)
	}
	if result.AppliedPriceCents != 19700 {
		t.Fatalf("生效售价必须原样取自平台结果，got %d", result.AppliedPriceCents)
	}
	if result.FloorPriceCents != 0 {
		t.Fatalf("底价字段必须留 0 交由应用层闸门确认，got %d", result.FloorPriceCents)
	}
	if client.calls != 1 {
		t.Fatalf("一次改价必须只对应一次平台改价调用，got %d", client.calls)
	}
}

// TestResaleRepricerStopsOnPlatformFailure 验证平台失败后立即中止、不重试，且错误翻译顺序正确。
//
// 零请求与平台明确拒绝必须保持普通错误（价格未变，使用者修正后可再次尝试）；
// 其余全部失败必须包装不确定哨兵（应用层据此永久禁止自动重放）。
func TestResaleRepricerStopsOnPlatformFailure(t *testing.T) {
	// cases 是「名称、平台错误、是否必须置不确定」组合，覆盖平台改价的全部失败分类。
	cases := []struct {
		// name 是子测试名称。
		name string
		// platformErr 是该子测试注入的平台错误。
		platformErr error
		// wantUncertain 表示该错误是否必须被翻译成不确定哨兵。
		wantUncertain bool
	}{
		{
			name:          "可证明平台未收到请求",
			platformErr:   errors.Join(errors.New("商品改价请求未发出"), mtop.ErrItemEditNotSent),
			wantUncertain: false,
		},
		{
			name:          "平台明确拒绝",
			platformErr:   mtop.ErrItemEditRejected,
			wantUncertain: false,
		},
		{
			name:          "虚拟类目本地闸门拒绝",
			platformErr:   errors.Join(fmt.Errorf("%w: 类目关键词命中虚拟商品", mtop.ErrItemEditVirtualCategory), mtop.ErrItemEditNotSent),
			wantUncertain: false,
		},
		{
			name:          "多规格本地闸门拒绝",
			platformErr:   errors.Join(fmt.Errorf("%w: itemSkuList 非空", mtop.ErrItemEditMultiSKU), mtop.ErrItemEditNotSent),
			wantUncertain: false,
		},
		{
			name:          "非在售本地闸门拒绝",
			platformErr:   errors.Join(fmt.Errorf("%w: itemStatus=%q", mtop.ErrItemEditNotOnSale, "1"), mtop.ErrItemEditNotSent),
			wantUncertain: false,
		},
		{
			name:          "目标价不低于平台售价本地闸门拒绝",
			platformErr:   errors.Join(fmt.Errorf("%w: 平台快照售价=100 改价目标=100（单位：分）", mtop.ErrItemEditNotDecrease), mtop.ErrItemEditNotSent),
			wantUncertain: false,
		},
		{
			name: "风控验证",
			platformErr: &mtop.MTopResponseError{
				API: "商品改价接口", Kind: mtop.MTopErrorRiskVerification, Ret: []string{"FAIL_SYS_USER_VALIDATE"},
			},
			wantUncertain: true,
		},
		{
			name: "会话失效",
			platformErr: &mtop.MTopResponseError{
				API: "商品改价接口", Kind: mtop.MTopErrorSessionExpired, Ret: []string{"FAIL_SYS_SESSION_EXPIRED"},
			},
			wantUncertain: true,
		},
		{
			name: "平台系统错误",
			platformErr: &mtop.MTopResponseError{
				API: "商品改价接口", Kind: mtop.MTopErrorSystem, Ret: []string{"FAIL_SYS_ILLEGAL_ACCESS"},
			},
			wantUncertain: true,
		},
		{
			name:          "传输失败",
			platformErr:   errors.New("商品改价请求失败: connection reset"),
			wantUncertain: true,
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
			client := &fakeResaleRepriceClient{
				result: &mtop.ItemEditPriceResult{UpdatedCookies: "unb=1; _m_h5_tk=" + testResaleRepriceRotatedMarker},
				err:    testCase.platformErr,
			}
			// repricer 是待测适配器。
			repricer := newTestResaleRepricer(store, client)

			// result、repriceErr 保存适配器的改价结果与失败原因；失败时结果必须是零值，不给应用层任何价格事实。
			result, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("cid", "item-1"), 16200)
			if repriceErr == nil {
				t.Fatalf("平台失败必须返回错误")
			}
			if result != (resaleapp.DraftRepriceResult{}) {
				t.Fatalf("平台失败时不得返回任何价格事实: %+v", result)
			}
			if client.calls != 1 {
				t.Fatalf("平台失败后不得重试，平台改价调用次数 got %d", client.calls)
			}
			if strings.Contains(repriceErr.Error(), testResaleRepriceRotatedMarker) {
				t.Fatalf("错误信息不得包含凭证值: %v", repriceErr)
			}
			// gotUncertain 记录本次平台失败是否被翻译成应用层不确定哨兵，它决定该账号是否被永久禁止自动重放。
			gotUncertain := errors.Is(repriceErr, resaleapp.ErrRepriceUncertain)
			if gotUncertain != testCase.wantUncertain {
				t.Fatalf("错误翻译口径不符合预期: want uncertain=%v got %v err=%v", testCase.wantUncertain, gotUncertain, repriceErr)
			}
			// 平台原始错误必须始终保留在错误链里，供人工核对时定位原因；
			// 但平台错误文本不回显给使用者，由传输层改用固定文案。
			if !errors.Is(repriceErr, testCase.platformErr) {
				t.Fatalf("必须保留平台原始原因供人工核对: %v", repriceErr)
			}
		})
	}
}

// TestResaleRepricerTreatsMissingPlatformResultAsUncertain 验证平台既不报错也不给结果时按不确定处理。
//
// 这种形态无法证明价格是否已生效，也取不到写前平台快照售价，
// 当成成功会让涨价被记成降价，当成「价格未变」会让真实降价被漏记。
func TestResaleRepricerTreatsMissingPlatformResultAsUncertain(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 不返回结果对象也不返回错误，模拟平台实现违约。
	client := &fakeResaleRepriceClient{}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricer(store, client)

	// result、repriceErr 保存适配器的改价结果与失败原因。
	result, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("cid", "item-1"), 16200)
	if !errors.Is(repriceErr, resaleapp.ErrRepriceUncertain) {
		t.Fatalf("缺少平台结果必须按不确定处理: %v", repriceErr)
	}
	if !errors.Is(repriceErr, errResaleRepriceMissingResult) {
		t.Fatalf("必须保留缺少平台结果的具体原因: %v", repriceErr)
	}
	if result != (resaleapp.DraftRepriceResult{}) {
		t.Fatalf("无法核对时不得返回任何价格事实: %+v", result)
	}
	if client.calls != 1 {
		t.Fatalf("不得因结果缺失再发起平台调用，got %d", client.calls)
	}
}

// TestResaleRepricerRejectsUninitialized 验证未装配时拒绝，且不触碰数据库与平台。
func TestResaleRepricerRejectsUninitialized(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 是记录调用次数的平台替身。
	client := &fakeResaleRepriceClient{result: &mtop.ItemEditPriceResult{}}
	// cases 是「名称、适配器」组合，覆盖空指针、空 store、缺失凭证仓储与缺失客户端工厂四种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// repricer 是待测适配器实例。
		repricer *ResaleRepricer
	}{
		{name: "空指针适配器", repricer: nil},
		{name: "空 store", repricer: NewResaleRepricer(nil, func() MTOPClient { return client })},
		{name: "store 缺少凭证仓储", repricer: NewResaleRepricer(&db.Store{}, func() MTOPClient { return client })},
		{name: "缺少客户端工厂", repricer: NewResaleRepricer(&db.Store{Cookies: &db.Cookies{}}, nil)},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// repriceErr 保存调用结果与失败原因。
			_, repriceErr := testCase.repricer.RepriceDraft(ctx, resaleRepriceTestInput("cid", "item-1"), 16200)
			if repriceErr == nil {
				t.Fatalf("未装配必须拒绝")
			}
			if errors.Is(repriceErr, resaleapp.ErrRepriceUncertain) {
				t.Fatalf("未装配属于本地事实，不得包装不确定哨兵: %v", repriceErr)
			}
			if client.calls != 0 {
				t.Fatalf("未装配时不得发起平台调用，got %d", client.calls)
			}
		})
	}
}

// TestResaleRepricerRejectsInvalidInput 验证空账号标识、空商品标识、账号不存在与凭证不可用都在平台请求之前被拒绝。
//
// 这四类都是本地输入问题：平台什么都没收到，因此不得包装不确定哨兵——
// 否则缺少凭证的账号会被永久锁死，而平台侧其实什么都没发生。
func TestResaleRepricerRejectsInvalidInput(t *testing.T) {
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
	client := &fakeResaleRepriceClient{result: &mtop.ItemEditPriceResult{}}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricer(store, client)

	// cases 是「名称、入参、期望错误片段」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// input 是本次调用传入的改价入参。
		input resaleapp.DraftRepriceInput
		// wantFragment 是错误信息中必须出现的片段。
		wantFragment string
	}{
		{name: "空账号标识", input: resaleRepriceTestInput("  ", "item-1"), wantFragment: "缺少账号标识"},
		{name: "空商品标识", input: resaleRepriceTestInput("cid", "  "), wantFragment: "缺少平台商品标识"},
		{name: "账号不存在", input: resaleRepriceTestInput("missing-account", "item-1"), wantFragment: "账号不存在"},
		{name: "凭证不可用", input: resaleRepriceTestInput("blank", "item-1"), wantFragment: "凭证不可用"},
	}
	// testCase 是当前遍历的输入组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// repriceErr 保存调用结果与失败原因。
			_, repriceErr := repricer.RepriceDraft(ctx, testCase.input, 16200)
			if repriceErr == nil {
				t.Fatalf("非法输入必须拒绝")
			}
			if !strings.Contains(repriceErr.Error(), testCase.wantFragment) {
				t.Fatalf("错误信息必须说明原因: want %q got %v", testCase.wantFragment, repriceErr)
			}
			if errors.Is(repriceErr, resaleapp.ErrRepriceUncertain) {
				t.Fatalf("本地输入问题不得包装不确定哨兵: %v", repriceErr)
			}
			if client.calls != 0 {
				t.Fatalf("非法输入时不得发起平台调用，got %d", client.calls)
			}
		})
	}
}

// TestResaleRepricerRejectsUnsupportedClient 验证平台客户端不具备改价能力时明确报错，且不读取任何账号凭证。
func TestResaleRepricerRejectsUnsupportedClient(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// before 是请求前的凭证视图，用于确认能力检查失败时库内凭证一字未动。
	before := readResaleRepriceCredential(t, store, "cid")
	// repricer 是注入了不支持改价能力客户端的适配器。
	repricer := newTestResaleRepricer(store, &unsupportedResaleRepriceClient{})

	// repriceErr 保存调用结果与失败原因；账号不存在时若先读凭证会得到「账号不存在」，因此该断言同时证明能力检查在前。
	_, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("missing-account", "item-1"), 16200)
	if !errors.Is(repriceErr, errResaleRepriceUnsupported) {
		t.Fatalf("不支持改价能力必须返回明确错误，got %v", repriceErr)
	}
	if strings.Contains(repriceErr.Error(), "账号不存在") {
		t.Fatalf("能力检查必须先于凭证读取: %v", repriceErr)
	}
	if errors.Is(repriceErr, resaleapp.ErrRepriceUncertain) {
		t.Fatalf("平台能力缺失属于本地装配事实，不得包装不确定哨兵: %v", repriceErr)
	}
	// after 是调用后的凭证视图；能力检查失败时不得解密、更不得写回任何凭证。
	after := readResaleRepriceCredential(t, store, "cid")
	if after.Value != before.Value || after.MetadataJSON != before.MetadataJSON || after.LastRefreshAt != before.LastRefreshAt {
		t.Fatalf("能力检查失败时不得触碰库内凭证: before=%+v after=%+v", before, after)
	}
}

// TestResaleRepricerRejectsNilClient 验证客户端工厂返回空时拒绝，且不触碰数据库。
func TestResaleRepricerRejectsNilClient(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repricer 是客户端工厂返回空的适配器。
	repricer := NewResaleRepricer(store, func() MTOPClient { return nil })

	// repriceErr 保存调用结果与失败原因；账号不存在时若先读凭证会得到「账号不存在」，因此该断言同时证明空客户端检查在前。
	_, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("missing-account", "item-1"), 16200)
	if repriceErr == nil {
		t.Fatalf("客户端未装配必须拒绝")
	}
	if strings.Contains(repriceErr.Error(), "账号不存在") {
		t.Fatalf("空客户端检查必须先于凭证读取: %v", repriceErr)
	}
	if errors.Is(repriceErr, resaleapp.ErrRepriceUncertain) {
		t.Fatalf("客户端未装配属于本地装配事实，不得包装不确定哨兵: %v", repriceErr)
	}
}

// TestResaleRepricerSkipsWriteBackWhenCredentialChanged 验证平台调用期间凭证被并发更新时旧响应不得覆盖新凭证。
//
// 指纹变化只影响凭证写回：并发流程写入的新凭证必须原样保留，旧响应携带的轮换值必须被丢弃。
// 平台明确拒绝的结论也必须保持不变，写回失败不得把普通拒绝翻转成不确定。
func TestResaleRepricerSkipsWriteBackWhenCredentialChanged(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 在平台调用期间改写数据库凭证，模拟并发流程写入更新凭证，同时平台明确拒绝本次改价。
	client := &fakeResaleRepriceClient{
		result: &mtop.ItemEditPriceResult{UpdatedCookies: "unb=1; _m_h5_tk=" + testResaleRepriceRotatedMarker},
		err:    mtop.ErrItemEditRejected,
		beforeReturn: func(context.Context) {
			// concurrentErr 保存并发流程写入新凭证的失败原因。
			if concurrentErr := store.Cookies.UpdateRenewalCookie(ctx, "cid", "unb=9; _m_h5_tk=concurrent;", "", time.Now().Unix()); concurrentErr != nil {
				t.Fatalf("并发写入凭证: %v", concurrentErr)
			}
		},
	}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricer(store, client)

	// repriceErr 保存调用结果与失败原因；凭证指纹变化必须作为附加原因一并保留。
	_, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("cid", "item-1"), 16200)
	if !errors.Is(repriceErr, errChatCredentialChanged) {
		t.Fatalf("凭证指纹变化必须被报告为写回失败原因: %v", repriceErr)
	}
	if !errors.Is(repriceErr, mtop.ErrItemEditRejected) {
		t.Fatalf("凭证指纹变化不得吞掉平台明确拒绝: %v", repriceErr)
	}
	if errors.Is(repriceErr, resaleapp.ErrRepriceUncertain) {
		t.Fatalf("凭证指纹变化不得把明确拒绝翻转成不确定: %v", repriceErr)
	}
	if client.calls != 1 {
		t.Fatalf("凭证指纹变化后不得再发起平台调用，got %d", client.calls)
	}
	// latest 是并发写入后的凭证视图，用于确认旧响应没有覆盖新凭证。
	latest := readResaleRepriceCredential(t, store, "cid")
	if !strings.Contains(latest.Value, "_m_h5_tk=concurrent") {
		t.Fatalf("并发写入的新凭证不得被旧响应覆盖")
	}
	if strings.Contains(latest.Value, testResaleRepriceRotatedMarker) {
		t.Fatalf("旧响应携带的轮换凭证不得写回库内")
	}
}

// TestResaleRepricerPersistsSessionRotation 验证权威 Cookie 会话轮换被写回，且完整快照保留在 metadata 中。
func TestResaleRepricerPersistsSessionRotation(t *testing.T) {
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
		{Name: "_m_h5_tk", Value: testResaleRepriceRotatedMarker, Domain: ".goofish.com", Path: "/"},
	}
	// client 在平台调用期间把轮换后的完整快照写进本次请求的 Cookie 会话。
	client := &fakeResaleRepriceClient{
		result: &mtop.ItemEditPriceResult{BeforePriceCents: 19800, AppliedPriceCents: 19700},
		beforeReturn: func(requestContext context.Context) {
			// session 是本次请求的 Cookie 会话；未装配会话时说明适配器没有创建权威上下文。
			session := mtop.CookieSessionFromContext(requestContext)
			if session == nil {
				t.Fatalf("带完整快照的账号必须使用权威 Cookie 会话")
			}
			session.ReplaceSnapshot(rotatedSnapshot)
		},
	}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricer(store, client)

	// result、repriceErr 保存适配器的改价结果与失败原因；会话轮换写回失败不得翻转改价成功。
	result, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("cid", "item-1"), 19700)
	if repriceErr != nil {
		t.Fatalf("RepriceDraft: %v", repriceErr)
	}
	if result.BeforePriceCents != 19800 || result.AppliedPriceCents != 19700 {
		t.Fatalf("会话轮换不得影响价格透传: before=%d applied=%d", result.BeforePriceCents, result.AppliedPriceCents)
	}
	// latest 是写回后的凭证视图。
	latest := readResaleRepriceCredential(t, store, "cid")
	if !strings.Contains(latest.Value, "_m_h5_tk="+testResaleRepriceRotatedMarker) {
		t.Fatalf("轮换后的凭证必须写回")
	}
	// persisted、complete 保存写回后的完整快照及其权威性。
	persisted, complete := cookierefresh.SnapshotFromMetadataOK(latest.MetadataJSON)
	if !complete || len(persisted) != 2 {
		t.Fatalf("写回后必须保留完整快照: complete=%v snapshot=%+v", complete, persisted)
	}
}

// TestResaleRepricerPersistsFlatCookies 验证没有权威会话时平台返回的扁平凭证被写回，且不会伪造完整快照。
func TestResaleRepricerPersistsFlatCookies(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 返回附带扁平凭证轮换值的改价结果。
	client := &fakeResaleRepriceClient{
		result: &mtop.ItemEditPriceResult{
			UpdatedCookies:    "unb=1; _m_h5_tk=" + testResaleRepriceRotatedMarker,
			BeforePriceCents:  19800,
			AppliedPriceCents: 19700,
		},
	}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricer(store, client)

	// repriceErr 保存调用结果与失败原因。
	_, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("cid", "item-1"), 19700)
	if repriceErr != nil {
		t.Fatalf("RepriceDraft: %v", repriceErr)
	}
	// latest 是写回后的凭证视图。
	latest := readResaleRepriceCredential(t, store, "cid")
	if !strings.Contains(latest.Value, "_m_h5_tk="+testResaleRepriceRotatedMarker) {
		t.Fatalf("扁平凭证轮换必须写回")
	}
	// persisted、complete 保存写回后的快照及其权威性；平面兼容响应不得冒充完整 Cookie Jar。
	persisted, complete := cookierefresh.SnapshotFromMetadataOK(latest.MetadataJSON)
	if complete || persisted != nil {
		t.Fatalf("扁平凭证写回不得伪造完整快照: complete=%v snapshot=%+v", complete, persisted)
	}
}

// TestResaleRepricerKeepsSuccessWhenCredentialWriteFails 验证平台已确认改价时凭证写回失败不翻转改价结论。
//
// 平台是否已执行改价由平台调用结果唯一决定：本地写库失败若被翻译成改价失败，
// 使用者会误以为价格没改而再次点击，从而对同一件商品发出第二次真实降价。
func TestResaleRepricerKeepsSuccessWhenCredentialWriteFails(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 在平台调用期间把凭证改成与请求前不同的值，使 persist 的指纹复核必然失败。
	client := &fakeResaleRepriceClient{
		result: &mtop.ItemEditPriceResult{
			UpdatedCookies:    "unb=1; _m_h5_tk=" + testResaleRepriceRotatedMarker,
			BeforePriceCents:  19800,
			AppliedPriceCents: 19700,
		},
		beforeReturn: func(context.Context) {
			// concurrentErr 保存并发流程写入新凭证的失败原因。
			if concurrentErr := store.Cookies.UpdateRenewalCookie(ctx, "cid", "unb=9; _m_h5_tk=concurrent;", "", time.Now().Unix()); concurrentErr != nil {
				t.Fatalf("并发写入凭证: %v", concurrentErr)
			}
		},
	}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricer(store, client)

	// result、repriceErr 保存适配器的改价结果与失败原因；平台已确认改价成功时错误必须为 nil。
	result, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("cid", "item-1"), 19700)
	if repriceErr != nil {
		t.Fatalf("平台已确认改价时凭证写回失败不得翻转改价结论: %v", repriceErr)
	}
	if result.BeforePriceCents != 19800 || result.AppliedPriceCents != 19700 {
		t.Fatalf("价格事实必须原样返回: before=%d applied=%d", result.BeforePriceCents, result.AppliedPriceCents)
	}
	if client.calls != 1 {
		t.Fatalf("凭证写回失败后不得再发起平台调用，got %d", client.calls)
	}
}

// TestResaleRepricerKeepsPlatformClassificationWhenPersistFails 验证写回失败只附加、不翻转平台错误分类。
func TestResaleRepricerKeepsPlatformClassificationWhenPersistFails(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 同时返回平台明确拒绝与并发凭证变化，使平台错误与写回错误同时存在。
	client := &fakeResaleRepriceClient{
		err: mtop.ErrItemEditRejected,
		beforeReturn: func(context.Context) {
			// concurrentErr 保存并发流程写入新凭证的失败原因。
			if concurrentErr := store.Cookies.UpdateRenewalCookie(ctx, "cid", "unb=9; _m_h5_tk=concurrent;", "", time.Now().Unix()); concurrentErr != nil {
				t.Fatalf("并发写入凭证: %v", concurrentErr)
			}
		},
	}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricer(store, client)

	// repriceErr 保存调用结果与失败原因。
	_, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("cid", "item-1"), 16200)
	if !errors.Is(repriceErr, mtop.ErrItemEditRejected) {
		t.Fatalf("写回失败不得吞掉平台明确拒绝: %v", repriceErr)
	}
	if errors.Is(repriceErr, resaleapp.ErrRepriceUncertain) {
		t.Fatalf("平台明确拒绝不得被写回失败翻转成不确定: %v", repriceErr)
	}
	if !errors.Is(repriceErr, errChatCredentialChanged) {
		t.Fatalf("写回失败原因必须一并保留: %v", repriceErr)
	}
	if client.calls != 1 {
		t.Fatalf("不得因写回失败再发起平台调用，got %d", client.calls)
	}
}

// TestResaleRepricerRejectsWhenCredentialReadFails 验证读取账号凭证遇到非「记录不存在」的数据库故障时拒绝，且不发起平台调用。
//
// 账号存在但读取失败与账号不存在必须区分：前者是基础设施故障，账号本身没有问题，
// 使用者修正后仍可再次尝试，因此不得包装不确定哨兵。
func TestResaleRepricerRejectsWhenCredentialReadFails(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 是记录调用次数的平台替身。
	client := &fakeResaleRepriceClient{result: &mtop.ItemEditPriceResult{}}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricer(store, client)
	// closeErr 保存提前关闭数据库的失败原因；关闭后凭证读取必然失败但账号仍然存在。
	if closeErr := store.DB.Close(); closeErr != nil {
		t.Fatalf("关闭数据库: %v", closeErr)
	}

	// repriceErr 保存调用结果与失败原因。
	_, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("cid", "item-1"), 16200)
	if repriceErr == nil {
		t.Fatalf("凭证读取失败必须拒绝")
	}
	if !strings.Contains(repriceErr.Error(), "读取在售改价账号凭证失败") {
		t.Fatalf("错误信息必须说明是凭证读取失败: %v", repriceErr)
	}
	if errors.Is(repriceErr, resaleapp.ErrRepriceUncertain) {
		t.Fatalf("本地读取故障不得包装不确定哨兵: %v", repriceErr)
	}
	if client.calls != 0 {
		t.Fatalf("凭证读取失败时不得发起平台调用，got %d", client.calls)
	}
}

// TestResaleRepricerKeepsPlatformClassificationWhenRecheckFails 验证写回前的凭证复核失败只附加、不翻转平台错误分类。
//
// 复核失败同样不得把平台明确拒绝升级成不确定：平台是否已改价只由平台调用结果决定。
func TestResaleRepricerKeepsPlatformClassificationWhenRecheckFails(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 在平台调用期间关闭数据库，使写回前的凭证复核必然失败。
	client := &fakeResaleRepriceClient{
		err: mtop.ErrItemEditRejected,
		beforeReturn: func(context.Context) {
			// closeErr 保存并发关闭数据库的失败原因。
			if closeErr := store.DB.Close(); closeErr != nil {
				t.Fatalf("关闭数据库: %v", closeErr)
			}
		},
	}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricer(store, client)

	// repriceErr 保存调用结果与失败原因。
	_, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("cid", "item-1"), 16200)
	if !errors.Is(repriceErr, mtop.ErrItemEditRejected) {
		t.Fatalf("复核失败不得吞掉平台明确拒绝: %v", repriceErr)
	}
	if errors.Is(repriceErr, resaleapp.ErrRepriceUncertain) {
		t.Fatalf("复核失败不得把明确拒绝翻转成不确定: %v", repriceErr)
	}
	if !strings.Contains(repriceErr.Error(), "复核在售改价账号凭证失败") {
		t.Fatalf("复核失败原因必须一并保留: %v", repriceErr)
	}
	if client.calls != 1 {
		t.Fatalf("不得因复核失败再发起平台调用，got %d", client.calls)
	}
}

// TestResaleRepricerKeepsPlatformClassificationWhenSessionWriteFails 验证权威会话轮换写回失败只附加、不翻转平台错误分类。
//
// 写库被拒绝时轮换后的凭证不得丢失在错误信息里，同时平台明确拒绝的结论必须保持不变。
func TestResaleRepricerKeepsPlatformClassificationWhenSessionWriteFails(t *testing.T) {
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
	// triggerErr 保存安装「禁止更新凭证」触发器的失败原因；触发器只拦截写库，不影响复核用的读取。
	if _, triggerErr := store.DB.ExecContext(ctx, `CREATE TRIGGER block_resale_reprice_session_write BEFORE UPDATE ON cookies BEGIN SELECT RAISE(ABORT, 'blocked'); END`); triggerErr != nil {
		t.Fatalf("安装拦截触发器: %v", triggerErr)
	}
	// rotatedSnapshot 是平台响应后应成为权威状态的完整 Cookie Jar。
	rotatedSnapshot := []cookierefresh.BrowserCookie{
		{Name: "unb", Value: "1", Domain: ".goofish.com", Path: "/"},
		{Name: "_m_h5_tk", Value: testResaleRepriceRotatedMarker, Domain: ".goofish.com", Path: "/"},
	}
	// client 在平台调用期间轮换权威会话，同时返回平台明确拒绝。
	client := &fakeResaleRepriceClient{
		err: mtop.ErrItemEditRejected,
		beforeReturn: func(requestContext context.Context) {
			// session 是本次请求的 Cookie 会话。
			session := mtop.CookieSessionFromContext(requestContext)
			if session == nil {
				t.Fatalf("带完整快照的账号必须使用权威 Cookie 会话")
			}
			session.ReplaceSnapshot(rotatedSnapshot)
		},
	}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricer(store, client)

	// repriceErr 保存调用结果与失败原因。
	_, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("cid", "item-1"), 16200)
	if !errors.Is(repriceErr, mtop.ErrItemEditRejected) {
		t.Fatalf("会话写回失败不得吞掉平台明确拒绝: %v", repriceErr)
	}
	if errors.Is(repriceErr, resaleapp.ErrRepriceUncertain) {
		t.Fatalf("会话写回失败不得把明确拒绝翻转成不确定: %v", repriceErr)
	}
	if !strings.Contains(repriceErr.Error(), "保存在售改价响应 Cookie") {
		t.Fatalf("会话写回失败原因必须一并保留: %v", repriceErr)
	}
	if strings.Contains(repriceErr.Error(), testResaleRepriceRotatedMarker) {
		t.Fatalf("错误信息不得包含凭证值: %v", repriceErr)
	}
	if client.calls != 1 {
		t.Fatalf("不得因会话写回失败再发起平台调用，got %d", client.calls)
	}
}

// TestResaleRepricerSkipsWriteBackWhenSessionUnchanged 验证权威会话未发生轮换时完全不写回凭证。
//
// 带完整快照的账号在没有观察到权威更新时必须保持库内凭证原样：
// 多余的写回会把平面兼容值伪装成权威快照，或用旧值覆盖并发流程写入的新凭证。
func TestResaleRepricerSkipsWriteBackWhenSessionUnchanged(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// initialSnapshot 是请求前的完整 Cookie Jar。
	initialSnapshot := []cookierefresh.BrowserCookie{
		{Name: "unb", Value: "1", Domain: ".goofish.com", Path: "/"},
		{Name: "_m_h5_tk", Value: "tk", Domain: ".goofish.com", Path: "/"},
	}
	// seedErr 保存写入带完整快照账号的失败原因。
	if seedErr := store.Cookies.UpdateRenewalCookie(ctx, "cid", "unb=1;", cookierefresh.MetadataWithSnapshot("", initialSnapshot), time.Now().Unix()); seedErr != nil {
		t.Fatalf("写入带快照的账号凭证: %v", seedErr)
	}
	// before 是请求前的凭证视图，用于逐字段比对写回是否发生。
	before := readResaleRepriceCredential(t, store, "cid")
	// client 返回成功但不带任何轮换信号。
	client := &fakeResaleRepriceClient{result: &mtop.ItemEditPriceResult{BeforePriceCents: 19800, AppliedPriceCents: 19700}}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricer(store, client)

	// repriceErr 保存调用结果；平台成功且无凭证变化时必须返回 nil。
	_, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("cid", "item-1"), 19700)
	if repriceErr != nil {
		t.Fatalf("RepriceDraft: %v", repriceErr)
	}
	if client.calls != 1 {
		t.Fatalf("一次改价必须只对应一次平台改价调用，got %d", client.calls)
	}
	// after 是请求后的凭证视图，用于确认没有任何字段被改写。
	after := readResaleRepriceCredential(t, store, "cid")
	if after.Value != before.Value || after.MetadataJSON != before.MetadataJSON || after.LastRefreshAt != before.LastRefreshAt {
		t.Fatalf("未发生轮换时不得写回凭证: before=%+v after=%+v", before, after)
	}
}

// TestResaleRepricerKeepsPlatformClassificationWhenFlatWriteFails 验证平面凭证写回失败只附加、不翻转平台错误分类。
//
// 没有权威快照的账号只能走平面兼容写回；该路径失败时同样不得改变平台结论，
// 也不得把平面兼容值伪装成完整 Cookie Jar。
func TestResaleRepricerKeepsPlatformClassificationWhenFlatWriteFails(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// triggerErr 保存安装「禁止更新凭证」触发器的失败原因。
	if _, triggerErr := store.DB.ExecContext(ctx, `CREATE TRIGGER block_resale_reprice_flat_write BEFORE UPDATE ON cookies BEGIN SELECT RAISE(ABORT, 'blocked'); END`); triggerErr != nil {
		t.Fatalf("安装拦截触发器: %v", triggerErr)
	}
	// client 同时返回轮换后的平面凭证与平台明确拒绝。
	client := &fakeResaleRepriceClient{
		result: &mtop.ItemEditPriceResult{UpdatedCookies: "unb=1; _m_h5_tk=" + testResaleRepriceRotatedMarker},
		err:    mtop.ErrItemEditRejected,
	}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricer(store, client)

	// repriceErr 保存调用结果与失败原因。
	_, repriceErr := repricer.RepriceDraft(ctx, resaleRepriceTestInput("cid", "item-1"), 16200)
	if !errors.Is(repriceErr, mtop.ErrItemEditRejected) {
		t.Fatalf("平面写回失败不得吞掉平台明确拒绝: %v", repriceErr)
	}
	if errors.Is(repriceErr, resaleapp.ErrRepriceUncertain) {
		t.Fatalf("平面写回失败不得把明确拒绝翻转成不确定: %v", repriceErr)
	}
	if !strings.Contains(repriceErr.Error(), "保存在售改价响应 Cookie") {
		t.Fatalf("平面写回失败原因必须一并保留: %v", repriceErr)
	}
	if strings.Contains(repriceErr.Error(), testResaleRepriceRotatedMarker) {
		t.Fatalf("错误信息不得包含凭证值: %v", repriceErr)
	}
	if client.calls != 1 {
		t.Fatalf("不得因平面写回失败再发起平台调用，got %d", client.calls)
	}
}

// TestResaleRepriceRepositoryRoundTripsEvents 验证改价审计仓储适配器的四个方法：
// 追加后主键回填、金额与标识逐字段一致、按账号统计联系次数、从未联系返回 0、按用户倒序列表与用户隔离。
func TestResaleRepriceRepositoryRoundTripsEvents(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是待测仓储适配器。
	repository := NewResaleRepriceRepository(store)
	// owner、ownerErr 保存审计归属用户与读取失败原因。
	owner, ownerErr := store.Users.GetByUsername(ctx, "admin")
	if ownerErr != nil {
		t.Fatalf("读取归属用户: %v", ownerErr)
	}
	// created、createErr 保存第二个用户的创建结果与失败原因；它用于验证审计列表按用户隔离。
	created, createErr := store.Users.Create(ctx, "reprice-other", "reprice-other@e.com", "pw")
	if createErr != nil || !created {
		t.Fatalf("创建第二个用户: created=%v err=%v", created, createErr)
	}
	// other、otherErr 保存第二个用户与读取失败原因。
	other, otherErr := store.Users.GetByUsername(ctx, "reprice-other")
	if otherErr != nil {
		t.Fatalf("读取第二个用户: %v", otherErr)
	}

	// applied 是联系过平台并生效的事件；金额单位为分，由应用层原样给出。
	applied := resaleapp.RepriceEvent{
		UserID: owner.ID, PurchaseID: 7, DraftID: 9, CookieID: "cid", ItemID: "item-1",
		BeforePriceCents: 19800, AfterPriceCents: 19700, FloorPriceCents: 14457,
		Status: resaleapp.RepriceStatusApplied, Source: resaleapp.RepriceSourceManual, PlatformContacted: true,
		Reason: "超过压货天数，按冻结底价保护下降价", CreatedAtUnix: 1700000100,
	}
	// stored、appendErr 保存写入后的副本与失败原因。
	stored, appendErr := repository.AppendRepriceEvent(ctx, applied)
	if appendErr != nil {
		t.Fatalf("追加改价审计事件: %v", appendErr)
	}
	if stored.ID <= 0 {
		t.Fatalf("追加后必须回填自增主键: %+v", stored)
	}
	// wantApplied 是补上主键后的期望副本；除主键外逐字段必须与写入值完全一致。
	wantApplied := applied
	wantApplied.ID = stored.ID
	if stored != wantApplied {
		t.Fatalf("金额与标识必须逐字段一致:\n got=%+v\nwant=%+v", stored, wantApplied)
	}

	// skipped 是被本地闸门拦下的事件；它零平台请求，因此不得计入联系统计。
	skipped := resaleapp.RepriceEvent{
		UserID: owner.ID, PurchaseID: 7, DraftID: 9, CookieID: "cid", ItemID: "item-1",
		BeforePriceCents: 0, AfterPriceCents: 0, FloorPriceCents: 14457,
		Status: resaleapp.RepriceStatusSkipped, PlatformContacted: false,
		Reason: "距上次平台改价不足最小间隔", CreatedAtUnix: 1700000200,
	}
	// _, skippedErr 保存被拦下事件的写入结果与失败原因。
	if _, skippedErr := repository.AppendRepriceEvent(ctx, skipped); skippedErr != nil {
		t.Fatalf("追加被拦下事件: %v", skippedErr)
	}
	// skipOnly 是只有被拦下事件的账号；它从未联系过平台。
	skipOnly := resaleapp.RepriceEvent{
		UserID: owner.ID, CookieID: "cid-skip", ItemID: "item-2",
		Status: resaleapp.RepriceStatusSkipped, PlatformContacted: false, CreatedAtUnix: 1700000250,
	}
	// _, skipOnlyErr 保存只含被拦下事件账号的写入结果与失败原因。
	if _, skipOnlyErr := repository.AppendRepriceEvent(ctx, skipOnly); skipOnlyErr != nil {
		t.Fatalf("追加只含被拦下事件的账号: %v", skipOnlyErr)
	}
	// foreign 是另一个用户名下的事件；它绝不能出现在归属用户的列表里。
	foreign := resaleapp.RepriceEvent{
		UserID: other.ID, CookieID: "cid-other", ItemID: "item-9",
		BeforePriceCents: 30000, AfterPriceCents: 29000, FloorPriceCents: 20000,
		Status: resaleapp.RepriceStatusApplied, PlatformContacted: true,
		Reason: "另一个用户的改价", CreatedAtUnix: 1700000300,
	}
	// _, foreignErr 保存另一个用户事件的写入结果与失败原因。
	if _, foreignErr := repository.AppendRepriceEvent(ctx, foreign); foreignErr != nil {
		t.Fatalf("追加另一个用户的事件: %v", foreignErr)
	}

	// total、countErr 保存 cid 账号全窗口内真正联系过平台的次数与失败原因。
	total, countErr := repository.CountPlatformContactsSince(ctx, "cid", 0)
	if countErr != nil {
		t.Fatalf("CountPlatformContactsSince: %v", countErr)
	}
	if total != 1 {
		t.Fatalf("被本地闸门拦下的事件不得计入联系次数，got %d", total)
	}
	// windowed、windowedErr 保存窗口起点晚于联系事件时的统计结果与失败原因。
	windowed, windowedErr := repository.CountPlatformContactsSince(ctx, "cid", 1700000101)
	if windowedErr != nil || windowed != 0 {
		t.Fatalf("窗口外不得计入联系次数: total=%d err=%v", windowed, windowedErr)
	}
	// lastContact、lastErr 保存 cid 账号最近一次联系时间与失败原因。
	lastContact, lastErr := repository.LastPlatformContactAt(ctx, "cid")
	if lastErr != nil {
		t.Fatalf("LastPlatformContactAt: %v", lastErr)
	}
	if lastContact != 1700000100 {
		t.Fatalf("必须返回真正联系平台的最大事件时间，got %d", lastContact)
	}
	// neverContacted、neverErr 保存从未联系过平台的账号最近联系时间与失败原因；0 表示没有联系事实。
	neverContacted, neverErr := repository.LastPlatformContactAt(ctx, "cid-never")
	if neverErr != nil || neverContacted != 0 {
		t.Fatalf("从未联系必须返回 0: last=%d err=%v", neverContacted, neverErr)
	}
	// skipOnlyLast、skipOnlyLastErr 保存只含被拦下事件账号的最近联系时间与失败原因。
	skipOnlyLast, skipOnlyLastErr := repository.LastPlatformContactAt(ctx, "cid-skip")
	if skipOnlyLastErr != nil || skipOnlyLast != 0 {
		t.Fatalf("被拦下事件不得充当联系事实: last=%d err=%v", skipOnlyLast, skipOnlyLastErr)
	}

	// listed、listErr 保存归属用户名下的事件列表与失败原因。
	listed, listErr := repository.ListRepriceEvents(ctx, owner.ID, 10)
	if listErr != nil {
		t.Fatalf("ListRepriceEvents: %v", listErr)
	}
	if len(listed) != 3 {
		t.Fatalf("归属用户名下应有三条事件: %+v", listed)
	}
	// 按事件时间倒序：最晚的在前。
	if listed[0].CreatedAtUnix != 1700000250 || listed[1].CreatedAtUnix != 1700000200 || listed[2].CreatedAtUnix != 1700000100 {
		t.Fatalf("必须按事件时间倒序: %+v", listed)
	}
	// event 是当前遍历的事件；任何一条都必须属于归属用户且不带另一个账号的标识。
	for _, event := range listed {
		if event.UserID != owner.ID || event.CookieID == "cid-other" {
			t.Fatalf("跨用户泄漏: %+v", event)
		}
	}
	// newest 是列表中最早写入的那条生效事件；它必须与追加返回的副本逐字段一致。
	if listed[2] != wantApplied {
		t.Fatalf("列表读回值必须与写入值一致:\n got=%+v\nwant=%+v", listed[2], wantApplied)
	}
	// otherListed、otherListedErr 保存另一个用户名下的事件与失败原因。
	otherListed, otherListedErr := repository.ListRepriceEvents(ctx, other.ID, 10)
	if otherListedErr != nil || len(otherListed) != 1 || otherListed[0].CookieID != "cid-other" {
		t.Fatalf("另一个用户名下应只有它自己的事件: %+v err=%v", otherListed, otherListedErr)
	}
	// empty、emptyErr 保存没有任何事件的用户列表与失败原因；必须为空切片而不是 nil。
	empty, emptyErr := repository.ListRepriceEvents(ctx, owner.ID+1000, 10)
	if emptyErr != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("无事件时必须返回空切片: %+v err=%v", empty, emptyErr)
	}
}

// TestResaleRepriceRepositoryRejectsUninitializedStore 验证未装配或空指针时四个方法都拒绝，不触碰数据库。
func TestResaleRepriceRepositoryRejectsUninitializedStore(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// cases 是「名称、仓储实例」组合，覆盖空指针、空 store 与缺失表入口三种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// repository 是待测仓储实例。
		repository *ResaleRepriceRepository
	}{
		{name: "空指针仓储", repository: nil},
		{name: "空 store", repository: NewResaleRepriceRepository(nil)},
		{name: "store 缺少表入口", repository: NewResaleRepriceRepository(&db.Store{})},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// _, appendErr 保存追加事件的失败原因。
			if _, appendErr := testCase.repository.AppendRepriceEvent(ctx, resaleapp.RepriceEvent{}); appendErr == nil {
				t.Fatalf("追加事件必须拒绝")
			}
			// _, countErr 保存联系次数统计的失败原因。
			if _, countErr := testCase.repository.CountPlatformContactsSince(ctx, "cid", 0); countErr == nil {
				t.Fatalf("统计联系次数必须拒绝")
			}
			// _, lastErr 保存最近联系时间读取的失败原因。
			if _, lastErr := testCase.repository.LastPlatformContactAt(ctx, "cid"); lastErr == nil {
				t.Fatalf("读取最近联系时间必须拒绝")
			}
			// _, listErr 保存事件列表读取的失败原因。
			if _, listErr := testCase.repository.ListRepriceEvents(ctx, 1, 10); listErr == nil {
				t.Fatalf("读取事件列表必须拒绝")
			}
		})
	}
}

// TestResaleDependenciesRepriceFactoriesReturnNilForNilReceiver 验证两个改价工厂的 nil 接收者返回 nil，
// 且依赖齐备时能构造出可用实例。
func TestResaleDependenciesRepriceFactoriesReturnNilForNilReceiver(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// nilDependencies 是空指针依赖容器；两个工厂都必须返回 nil 而不是半构造对象。
	var nilDependencies *ResaleDependencies
	// repository 是空指针依赖容器调用仓储工厂的返回值；必须为 nil 而不是半构造仓储。
	if repository := nilDependencies.NewResaleRepriceRepository(); repository != nil {
		t.Fatalf("nil 接收者的仓储工厂必须返回 nil，got %+v", repository)
	}
	// repricer 是空指针依赖容器调用改价工厂的返回值；必须为 nil 而不是半构造适配器。
	if repricer := nilDependencies.NewResaleRepricer(func() MTOPClient { return nil }); repricer != nil {
		t.Fatalf("nil 接收者的改价工厂必须返回 nil，got %+v", repricer)
	}
	// dependencies、depsErr 保存装配完整的依赖容器与构造失败原因。
	dependencies, depsErr := NewResaleDependencies(store)
	if depsErr != nil {
		t.Fatalf("NewResaleDependencies: %v", depsErr)
	}
	// repository、repricer 分别是两个工厂构造出的实例；依赖齐备时都必须非 nil。
	if repository := dependencies.NewResaleRepriceRepository(); repository == nil {
		t.Fatalf("依赖齐备时仓储工厂必须构造出实例")
	}
	// repricer 是依赖齐备时改价工厂构造出的适配器实例；拿到可用客户端工厂就必须产出非 nil 实例。
	if repricer := dependencies.NewResaleRepricer(func() MTOPClient { return &fakeResaleRepriceClient{} }); repricer == nil {
		t.Fatalf("依赖齐备时改价工厂必须构造出实例")
	}
}

// TestMapResaleRepriceGateErrorTranslatesTypedGateErrors 验证四道快照闸门的类型化平台错误
// 被翻译成应用层本地闸门错误，并把写前平台快照售价与安全补充说明带过端口边界。
// 改前价是审计里唯一可信的价格事实：闸门拦下时写请求确认未发出，快照售价就是本次尝试之前的平台实际售价。
func TestMapResaleRepriceGateErrorTranslatesTypedGateErrors(t *testing.T) {
	// cases 覆盖四道快照闸门；wantKind 是期望的应用层闸门类型。
	cases := []struct {
		// name 是当前闸门的名称。
		name string
		// sentinel 是当前闸门的平台哨兵。
		sentinel error
		// wantKind 是期望的应用层闸门类型。
		wantKind resaleapp.RepriceLocalGateKind
	}{
		{name: "虚拟类目", sentinel: mtop.ErrItemEditVirtualCategory, wantKind: resaleapp.RepriceGateVirtualCategory},
		{name: "多规格", sentinel: mtop.ErrItemEditMultiSKU, wantKind: resaleapp.RepriceGateMultiSKU},
		{name: "非在售", sentinel: mtop.ErrItemEditNotOnSale, wantKind: resaleapp.RepriceGateNotOnSale},
		{name: "只降不涨", sentinel: mtop.ErrItemEditNotDecrease, wantKind: resaleapp.RepriceGateNotDecrease},
	}
	// testCase 是当前闸门形态。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// platformErr 是平台层返回的闸门错误：哨兵 + 类型化闸门事实 + 零请求标记。
			platformErr := errors.Join(
				fmt.Errorf("%w: 闸门诊断", testCase.sentinel),
				&mtop.ItemEditGateError{BeforePriceCents: 19800, Reason: "平台内部诊断文本", SafeDetail: "类目名命中虚拟或服务类关键词"},
				mtop.ErrItemEditNotSent,
			)
			// mapped 是翻译后的应用层错误。
			mapped := mapResaleRepriceError(platformErr)
			if !errors.Is(mapped, resaleapp.ErrRepriceLocalGate) {
				t.Fatalf("必须翻译成应用层本地闸门哨兵: %v", mapped)
			}
			if errors.Is(mapped, resaleapp.ErrRepriceUncertain) {
				t.Fatalf("本地闸门绝不允许置不确定：平台零写请求，使用者修正后可以再次尝试: %v", mapped)
			}
			// localGate 是应用层本地闸门事实。
			var localGate *resaleapp.RepriceLocalGateError
			if !errors.As(mapped, &localGate) {
				t.Fatalf("必须带应用层类型化闸门错误: %v", mapped)
			}
			if localGate.Kind != testCase.wantKind {
				t.Errorf("闸门类型应为 %q，实际=%q", testCase.wantKind, localGate.Kind)
			}
			if localGate.BeforePriceCents != 19800 {
				t.Errorf("改前价必须带过端口边界 19800（单位：分），实际=%d", localGate.BeforePriceCents)
			}
			if localGate.Detail != "类目名命中虚拟或服务类关键词" {
				t.Errorf("安全补充说明必须透传，实际=%q", localGate.Detail)
			}
			// 平台原始错误必须留在错误链上，供人工核对时定位原因。
			if !errors.Is(mapped, testCase.sentinel) || !errors.Is(mapped, mtop.ErrItemEditNotSent) {
				t.Errorf("必须保留平台原始错误链: %v", mapped)
			}
		})
	}
}

// TestMapResaleRepriceGateErrorToleratesUntypedErrors 验证平台错误只带哨兵、不带类型化闸门事实时
// 仍然按闸门分类，但改前价留 0 且不 panic、不改变分类。
// 历史调用方与既有回归用例注入的正是这种形态；把它当成提取失败崩溃会让闸门修复反过来破坏既有路径。
func TestMapResaleRepriceGateErrorToleratesUntypedErrors(t *testing.T) {
	// cases 覆盖四道快照闸门的非类型化形态。
	cases := []struct {
		// name 是当前闸门的名称。
		name string
		// sentinel 是当前闸门的平台哨兵。
		sentinel error
		// wantKind 是期望的应用层闸门类型。
		wantKind resaleapp.RepriceLocalGateKind
	}{
		{name: "虚拟类目", sentinel: mtop.ErrItemEditVirtualCategory, wantKind: resaleapp.RepriceGateVirtualCategory},
		{name: "多规格", sentinel: mtop.ErrItemEditMultiSKU, wantKind: resaleapp.RepriceGateMultiSKU},
		{name: "非在售", sentinel: mtop.ErrItemEditNotOnSale, wantKind: resaleapp.RepriceGateNotOnSale},
		{name: "只降不涨", sentinel: mtop.ErrItemEditNotDecrease, wantKind: resaleapp.RepriceGateNotDecrease},
	}
	// testCase 是当前闸门形态。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// platformErr 是只带哨兵与零请求标记的平台错误，刻意不含类型化闸门事实。
			platformErr := errors.Join(fmt.Errorf("%w: 闸门诊断", testCase.sentinel), mtop.ErrItemEditNotSent)
			// mapped 是翻译后的应用层错误。
			mapped := mapResaleRepriceError(platformErr)
			if !errors.Is(mapped, resaleapp.ErrRepriceLocalGate) {
				t.Fatalf("非类型化闸门错误仍必须按闸门分类: %v", mapped)
			}
			if errors.Is(mapped, resaleapp.ErrRepriceUncertain) {
				t.Fatalf("本地闸门绝不允许置不确定: %v", mapped)
			}
			// localGate 是应用层本地闸门事实。
			var localGate *resaleapp.RepriceLocalGateError
			if !errors.As(mapped, &localGate) {
				t.Fatalf("必须带应用层类型化闸门错误: %v", mapped)
			}
			if localGate.Kind != testCase.wantKind {
				t.Errorf("闸门类型应为 %q，实际=%q", testCase.wantKind, localGate.Kind)
			}
			// 提取不到平台快照售价时必须留 0 表示未取得，而不是编造一个价格。
			if localGate.BeforePriceCents != 0 {
				t.Errorf("提取不到快照售价时改前价必须留 0，实际=%d", localGate.BeforePriceCents)
			}
			if localGate.Detail != "" {
				t.Errorf("提取不到安全说明时必须留空串，实际=%q", localGate.Detail)
			}
			if !errors.Is(mapped, testCase.sentinel) {
				t.Errorf("必须保留平台原始错误链: %v", mapped)
			}
		})
	}
}

// TestMapResaleRepriceErrorKeepsNonGateClassifications 验证非闸门失败不被误报成平台侧本地闸门。
// 裸零请求标记同时覆盖参数无效、签名令牌始终缺失与载荷构造失败，
// 把它们报成「商品条件不成立」会让凭证不可用与服务端缺陷伪装成使用者可以修正的问题。
func TestMapResaleRepriceErrorKeepsNonGateClassifications(t *testing.T) {
	// cases 覆盖非闸门失败形态；wantUncertain 表示是否必须置不确定。
	cases := []struct {
		// name 是当前失败形态的名称。
		name string
		// platformErr 是该形态注入的平台错误。
		platformErr error
		// wantUncertain 表示该错误是否必须被翻译成不确定哨兵。
		wantUncertain bool
	}{
		{name: "裸零请求标记", platformErr: errors.Join(errors.New("商品改价请求未发出"), mtop.ErrItemEditNotSent)},
		{name: "签名令牌始终缺失", platformErr: errors.Join(errors.New("缺少签名令牌"), mtop.ErrItemEditNotSent)},
		{name: "平台明确拒绝", platformErr: mtop.ErrItemEditRejected},
		{name: "传输失败", platformErr: errors.New("connection reset"), wantUncertain: true},
		{
			name: "风控验证",
			platformErr: &mtop.MTopResponseError{
				API: "商品改价接口", Kind: mtop.MTopErrorRiskVerification, Ret: []string{"FAIL_SYS_USER_VALIDATE"},
			},
			wantUncertain: true,
		},
	}
	// testCase 是当前失败形态。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// mapped 是翻译后的应用层错误。
			mapped := mapResaleRepriceError(testCase.platformErr)
			if errors.Is(mapped, resaleapp.ErrRepriceLocalGate) {
				t.Fatalf("非闸门失败绝不允许翻译成本地闸门: %v", mapped)
			}
			// localGate 是可能存在的应用层本地闸门事实；非闸门失败必须提取不到。
			var localGate *resaleapp.RepriceLocalGateError
			if errors.As(mapped, &localGate) {
				t.Fatalf("非闸门失败不得带类型化闸门错误: %+v", localGate)
			}
			// gotUncertain 记录本次失败是否被翻译成不确定哨兵。
			gotUncertain := errors.Is(mapped, resaleapp.ErrRepriceUncertain)
			if gotUncertain != testCase.wantUncertain {
				t.Fatalf("错误翻译口径不符合预期: want uncertain=%v got %v err=%v", testCase.wantUncertain, gotUncertain, mapped)
			}
			if !errors.Is(mapped, testCase.platformErr) {
				t.Fatalf("必须保留平台原始错误链: %v", mapped)
			}
		})
	}
}

// TestResaleRepriceGateKindFollowsPlatformOrder 验证多道闸门同时命中时报告的平台层实际拒绝那一道。
// 判定顺序必须与平台层 EditItemPrice 的闸门顺序一致：顺序不一致会让使用者看到与平台层不同的拒绝原因。
func TestResaleRepriceGateKindFollowsPlatformOrder(t *testing.T) {
	// cases 覆盖多道闸门同时命中的组合；wantKind 是按平台层顺序应报告的类型。
	cases := []struct {
		// name 是当前组合的名称。
		name string
		// sentinels 是同时命中的平台哨兵，顺序刻意打乱以验证映射不依赖注入顺序。
		sentinels []error
		// wantKind 是按平台层闸门顺序应报告的类型。
		wantKind resaleapp.RepriceLocalGateKind
	}{
		{
			name:      "虚拟类目优先于多规格",
			sentinels: []error{mtop.ErrItemEditMultiSKU, mtop.ErrItemEditVirtualCategory},
			wantKind:  resaleapp.RepriceGateVirtualCategory,
		},
		{
			name:      "多规格优先于非在售",
			sentinels: []error{mtop.ErrItemEditNotOnSale, mtop.ErrItemEditMultiSKU},
			wantKind:  resaleapp.RepriceGateMultiSKU,
		},
		{
			name:      "非在售优先于只降不涨",
			sentinels: []error{mtop.ErrItemEditNotDecrease, mtop.ErrItemEditNotOnSale},
			wantKind:  resaleapp.RepriceGateNotOnSale,
		},
		{
			name:      "四道全部命中时报告虚拟类目",
			sentinels: []error{mtop.ErrItemEditNotDecrease, mtop.ErrItemEditNotOnSale, mtop.ErrItemEditMultiSKU, mtop.ErrItemEditVirtualCategory},
			wantKind:  resaleapp.RepriceGateVirtualCategory,
		},
	}
	// testCase 是当前组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// joined 是把全部哨兵与零请求标记合并后的平台错误。
			joined := []error{mtop.ErrItemEditNotSent}
			joined = append(joined, testCase.sentinels...)
			// platformErr 是合并后的平台错误。
			platformErr := errors.Join(joined...)
			// kind、matched 是按平台层顺序判定的闸门类型与是否命中。
			kind, matched := resaleRepriceGateKind(platformErr)
			if !matched || kind != testCase.wantKind {
				t.Fatalf("闸门类型应为 %q，实际=%q matched=%v", testCase.wantKind, kind, matched)
			}
		})
	}
}

// TestResaleRepriceGateErrorDoesNotLeakPlatformValues 验证应用层闸门错误不回显平台字段原值。
// 平台层 Reason 允许含平台内部状态文本供诊断，但它绝不能经应用层闸门错误传到传输层并被回显给使用者。
func TestResaleRepriceGateErrorDoesNotLeakPlatformValues(t *testing.T) {
	// platformRaw 是平台返回的内部状态原值。
	const platformRaw = "PLATFORM_INTERNAL_STATUS_7"
	// platformErr 是非在售闸门错误：Reason 带平台原值，SafeDetail 为空。
	platformErr := errors.Join(
		fmt.Errorf("%w: itemStatus=%q", mtop.ErrItemEditNotOnSale, platformRaw),
		&mtop.ItemEditGateError{BeforePriceCents: 19800, Reason: "itemStatus=\"" + platformRaw + "\"", SafeDetail: ""},
		mtop.ErrItemEditNotSent,
	)
	// mapped 是翻译后的应用层错误。
	mapped := mapResaleRepriceError(platformErr)
	// localGate 是应用层本地闸门事实。
	var localGate *resaleapp.RepriceLocalGateError
	if !errors.As(mapped, &localGate) {
		t.Fatalf("必须带应用层类型化闸门错误: %v", mapped)
	}
	// 使用者可见文本只由闸门类型闭集与安全补充说明构成，不得含平台字段原值。
	if strings.Contains(localGate.Error(), platformRaw) {
		t.Fatalf("应用层闸门错误文本不得含平台字段原值: %q", localGate.Error())
	}
	if localGate.Detail != "" {
		t.Errorf("非在售闸门的安全补充说明必须为空，实际=%q", localGate.Detail)
	}
	// 平台原值仍必须留在平台原始错误链上，供人工核对时定位原因。
	if !strings.Contains(mapped.Error(), platformRaw) {
		t.Errorf("平台原始错误链必须保留平台原值供诊断: %v", mapped)
	}
}

// TestResaleRepriceGateErrorDoesNotLeakPlatformReason 验证平台层诊断文本不经应用层闸门错误外泄。
// 平台层 Reason 允许含平台内部状态文本供诊断，传输层按类型渲染固定文案时取的是 localGate.Error()，
// 因此 Reason 绝不能被应用层错误文本带上；平台原值仍必须留在平台原始错误链上供人工核对。
func TestResaleRepriceGateErrorDoesNotLeakPlatformReason(t *testing.T) {
	// platformRaw 是平台返回的内部状态原值，只允许出现在平台原始错误链上。
	const platformRaw = "PLATFORM_INTERNAL_STATUS_7"
	// platformErr 是虚拟类目闸门错误，Reason 刻意带上平台原值以验证它不会被应用层错误文本带出。
	platformErr := errors.Join(
		fmt.Errorf("%w: 类目关键词命中虚拟商品", mtop.ErrItemEditVirtualCategory),
		&mtop.ItemEditGateError{
			BeforePriceCents: 19800,
			Reason:           "诊断: itemStatus=\"" + platformRaw + "\"",
			SafeDetail:       "类目名命中虚拟或服务类关键词",
		},
		mtop.ErrItemEditNotSent,
	)
	// mapped 是翻译后的应用层错误。
	mapped := mapResaleRepriceError(platformErr)
	// localGate 是应用层本地闸门事实；传输层回显的就是它的 Error()。
	var localGate *resaleapp.RepriceLocalGateError
	if !errors.As(mapped, &localGate) {
		t.Fatalf("必须带应用层类型化闸门错误: %v", mapped)
	}
	if strings.Contains(localGate.Error(), platformRaw) {
		t.Fatalf("应用层闸门错误文本不得含平台诊断原值: %q", localGate.Error())
	}
	if localGate.Detail != "类目名命中虚拟或服务类关键词" {
		t.Errorf("安全补充说明必须透传，实际=%q", localGate.Detail)
	}
	// 平台原值仍必须留在平台原始错误链上，供人工核对时定位原因。
	if !strings.Contains(mapped.Error(), platformRaw) {
		t.Errorf("平台原始错误链必须保留平台原值供诊断: %v", mapped)
	}
}
