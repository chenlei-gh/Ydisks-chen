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

// testResaleDelistRotatedMarker 是测试专用的凭证轮换标记，用来断言凭证值不会出现在任何错误信息里。
const testResaleDelistRotatedMarker = "delist-rotated-credential-marker"

// fakeResaleDraftDownShelfClient 只实现单件下架能力，其余平台能力由嵌入接口占位。
// 下架能力刻意不在 mtop.Client 接口内，因此本替身必须单独实现 DownShelfItem 才能通过适配器的类型断言。
type fakeResaleDraftDownShelfClient struct {
	// mtop.Client 保留未涉及本切片的平台能力占位。
	mtop.Client
	// result 是模拟平台返回的下架结果；nil 表示平台没有给出结果指针。
	result *mtop.ItemDownShelfResult
	// err 是模拟平台返回的错误。
	err error
	// calls 记录下架方法被调用的次数，用于断言一次用户操作最多一次平台请求。
	calls int
	// gotCookies 记录最近一次收到的扁平凭证，仅用于确认凭证确实被交给平台调用。
	gotCookies string
	// gotItemID 记录最近一次收到的平台商品标识。
	gotItemID string
	// beforeReturn 在返回结果前执行一次，用于模拟并发流程改写凭证或本次会话轮换。
	beforeReturn func(ctx context.Context)
}

// DownShelfItem 返回预设结果并记录调用次数。
// ctx 交给 beforeReturn，便于测试在平台调用期间改写 Cookie 会话或数据库凭证。
func (c *fakeResaleDraftDownShelfClient) DownShelfItem(ctx context.Context, cookiesStr, itemID string) (*mtop.ItemDownShelfResult, error) {
	c.calls++
	c.gotCookies = cookiesStr
	c.gotItemID = itemID
	if c.beforeReturn != nil {
		c.beforeReturn(ctx)
	}
	return c.result, c.err
}

// unsupportedResaleDraftDownShelfClient 只实现平台基础接口，故意不提供单件下架能力。
type unsupportedResaleDraftDownShelfClient struct {
	// mtop.Client 保留全部平台基础能力占位。
	mtop.Client
}

// newTestResaleDraftDelister 构造注入了平台替身的草稿下架适配器。
// store 是测试数据库；client 是平台替身。
func newTestResaleDraftDelister(store *db.Store, client MTOPClient) *ResaleDraftDelister {
	return NewResaleDraftDelister(store, func() MTOPClient { return client })
}

// resaleDraftDelistTestInput 返回一份字段齐全的下架入参。
// cookieID 与 itemID 分别对应测试库中已存在的账号与一件假想的在售商品。
func resaleDraftDelistTestInput(cookieID, itemID string) resaleapp.DraftDelistInput {
	return resaleapp.DraftDelistInput{UserID: 1, CookieID: cookieID, DraftID: 7, ItemID: itemID}
}

// TestResaleDraftDelisterIssuesSinglePlatformRequest 验证一次下架操作只对应一次平台请求，账号与商品标识原样透传。
func TestResaleDraftDelisterIssuesSinglePlatformRequest(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 是记录调用次数的平台替身；结果不带新凭证，因此适配器不得写回任何凭证。
	client := &fakeResaleDraftDownShelfClient{result: &mtop.ItemDownShelfResult{}}
	// delister 是待测适配器。
	delister := newTestResaleDraftDelister(store, client)

	// delistErr 保存适配器的失败原因。
	if delistErr := delister.DelistDraft(ctx, resaleDraftDelistTestInput("cid", "item-1")); delistErr != nil {
		t.Fatalf("DelistDraft: %v", delistErr)
	}
	if client.calls != 1 {
		t.Fatalf("一次下架必须只对应一次平台请求，got %d", client.calls)
	}
	if client.gotItemID != "item-1" {
		t.Fatalf("平台商品标识必须原样透传，got %q", client.gotItemID)
	}
	if !strings.Contains(client.gotCookies, "unb=1") {
		t.Fatalf("平台调用必须收到账号凭证")
	}
	// latest、latestErr 保存下架后的凭证视图，用于确认没有发生凭证写回。
	latest, latestErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
	if latestErr != nil {
		t.Fatalf("读取账号凭证: %v", latestErr)
	}
	if !strings.Contains(latest.Value, "_m_h5_tk=tk") {
		t.Fatalf("平台未轮换凭证时不得改写库内凭证")
	}
}

// TestResaleDraftDelisterStopsOnPlatformFailure 验证平台失败后立即中止、不重试，且错误翻译顺序正确。
//
// 零请求与平台明确拒绝必须保持普通错误（使用者修正后可再次点击）；
// 其余全部失败必须包装不确定哨兵（应用层据此永久禁止自动重放）。
func TestResaleDraftDelisterStopsOnPlatformFailure(t *testing.T) {
	// cases 是「名称、平台错误、是否必须置不确定」组合，覆盖四类必须立即中止的平台失败。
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
			platformErr:   errors.Join(errors.New("商品下架请求未发出"), mtop.ErrItemDownShelfNotSent),
			wantUncertain: false,
		},
		{
			name:          "平台明确拒绝",
			platformErr:   mtop.ErrItemDownShelfRejected,
			wantUncertain: false,
		},
		{
			name: "风控验证",
			platformErr: &mtop.MTopResponseError{
				API: "商品下架接口", Kind: mtop.MTopErrorRiskVerification, Ret: []string{"FAIL_SYS_USER_VALIDATE"},
			},
			wantUncertain: true,
		},
		{
			name:          "传输失败",
			platformErr:   errors.New("商品下架请求失败: connection reset"),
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
			client := &fakeResaleDraftDownShelfClient{
				result: &mtop.ItemDownShelfResult{UpdatedCookies: "unb=1; _m_h5_tk=" + testResaleDelistRotatedMarker},
				err:    testCase.platformErr,
			}
			// delister 是待测适配器。
			delister := newTestResaleDraftDelister(store, client)

			// delistErr 保存适配器的失败原因。
			delistErr := delister.DelistDraft(ctx, resaleDraftDelistTestInput("cid", "item-1"))
			if delistErr == nil {
				t.Fatalf("平台失败必须返回错误")
			}
			if client.calls != 1 {
				t.Fatalf("平台失败后不得重试，平台请求次数 got %d", client.calls)
			}
			if strings.Contains(delistErr.Error(), testResaleDelistRotatedMarker) {
				t.Fatalf("错误信息不得包含凭证值: %v", delistErr)
			}
			// gotUncertain 记录本次平台失败是否被翻译成应用层不确定哨兵，它决定草稿是否被永久禁止自动重放。
			gotUncertain := errors.Is(delistErr, resaleapp.ErrDraftDelistUncertain)
			if gotUncertain != testCase.wantUncertain {
				t.Fatalf("错误翻译口径不符合预期: want uncertain=%v got %v err=%v", testCase.wantUncertain, gotUncertain, delistErr)
			}
			// 不确定哨兵必须与平台原始错误同时保留在错误链里，供人工核对时定位原因；
			// 但平台错误文本不回显给使用者，由传输层改用固定文案。
			if testCase.wantUncertain && !errors.Is(delistErr, testCase.platformErr) {
				t.Fatalf("不确定错误必须保留平台原始原因供人工核对: %v", delistErr)
			}
		})
	}
}

// TestResaleDraftDelisterRejectsUninitialized 验证未装配时拒绝，且不触碰数据库与平台。
func TestResaleDraftDelisterRejectsUninitialized(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 是记录调用次数的平台替身。
	client := &fakeResaleDraftDownShelfClient{result: &mtop.ItemDownShelfResult{}}
	// cases 是「名称、适配器」组合，覆盖空指针、空 store、缺失凭证仓储与缺失客户端工厂四种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// delister 是待测适配器实例。
		delister *ResaleDraftDelister
	}{
		{name: "空指针适配器", delister: nil},
		{name: "空 store", delister: NewResaleDraftDelister(nil, func() MTOPClient { return client })},
		{name: "store 缺少凭证仓储", delister: NewResaleDraftDelister(&db.Store{}, func() MTOPClient { return client })},
		{name: "缺少客户端工厂", delister: NewResaleDraftDelister(&db.Store{Cookies: &db.Cookies{}}, nil)},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// delistErr 保存调用结果与失败原因。
			delistErr := testCase.delister.DelistDraft(ctx, resaleDraftDelistTestInput("cid", "item-1"))
			if delistErr == nil {
				t.Fatalf("未装配必须拒绝")
			}
			if client.calls != 0 {
				t.Fatalf("未装配时不得发起平台请求，got %d", client.calls)
			}
		})
	}
}

// TestResaleDraftDelisterRejectsInvalidInput 验证空账号标识、空商品标识、账号不存在与凭证不可用都在平台请求之前被拒绝。
//
// 这四类都是本地输入问题：平台什么都没收到，因此不得包装不确定哨兵——
// 否则缺少凭证的账号会被永久锁死，而平台侧其实什么都没发生。
func TestResaleDraftDelisterRejectsInvalidInput(t *testing.T) {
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
	client := &fakeResaleDraftDownShelfClient{result: &mtop.ItemDownShelfResult{}}
	// delister 是待测适配器。
	delister := newTestResaleDraftDelister(store, client)

	// cases 是「名称、入参、期望错误片段」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// input 是本次调用传入的下架入参。
		input resaleapp.DraftDelistInput
		// wantFragment 是错误信息中必须出现的片段。
		wantFragment string
	}{
		{name: "空账号标识", input: resaleDraftDelistTestInput("  ", "item-1"), wantFragment: "缺少账号标识"},
		{name: "空商品标识", input: resaleDraftDelistTestInput("cid", "  "), wantFragment: "缺少平台商品标识"},
		{name: "账号不存在", input: resaleDraftDelistTestInput("missing-account", "item-1"), wantFragment: "账号不存在"},
		{name: "凭证不可用", input: resaleDraftDelistTestInput("blank", "item-1"), wantFragment: "凭证不可用"},
	}
	// testCase 是当前遍历的输入组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// delistErr 保存调用结果与失败原因。
			delistErr := delister.DelistDraft(ctx, testCase.input)
			if delistErr == nil {
				t.Fatalf("非法输入必须拒绝")
			}
			if !strings.Contains(delistErr.Error(), testCase.wantFragment) {
				t.Fatalf("错误信息必须说明原因: want %q got %v", testCase.wantFragment, delistErr)
			}
			if errors.Is(delistErr, resaleapp.ErrDraftDelistUncertain) {
				t.Fatalf("本地输入问题不得包装不确定哨兵: %v", delistErr)
			}
			if client.calls != 0 {
				t.Fatalf("非法输入时不得发起平台请求，got %d", client.calls)
			}
		})
	}
}

// TestResaleDraftDelisterRejectsUnsupportedClient 验证平台客户端不具备下架能力时明确报错，且不读取任何账号凭证。
func TestResaleDraftDelisterRejectsUnsupportedClient(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// delister 是注入了不支持下架能力客户端的适配器。
	delister := newTestResaleDraftDelister(store, &unsupportedResaleDraftDownShelfClient{})

	// delistErr 保存调用结果与失败原因；账号不存在时若先读凭证会得到「账号不存在」，因此该断言同时证明能力检查在前。
	delistErr := delister.DelistDraft(ctx, resaleDraftDelistTestInput("missing-account", "item-1"))
	if !errors.Is(delistErr, errResaleDraftDelistUnsupported) {
		t.Fatalf("不支持下架能力必须返回明确错误，got %v", delistErr)
	}
	if strings.Contains(delistErr.Error(), "账号不存在") {
		t.Fatalf("能力检查必须先于凭证读取: %v", delistErr)
	}
}

// TestResaleDraftDelisterRejectsNilClient 验证客户端工厂返回空时拒绝，且不触碰数据库。
func TestResaleDraftDelisterRejectsNilClient(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// delister 是客户端工厂返回空的适配器。
	delister := NewResaleDraftDelister(store, func() MTOPClient { return nil })

	// delistErr 保存调用结果与失败原因；账号不存在时若先读凭证会得到「账号不存在」，因此该断言同时证明空客户端检查在前。
	delistErr := delister.DelistDraft(ctx, resaleDraftDelistTestInput("missing-account", "item-1"))
	if delistErr == nil {
		t.Fatalf("客户端未装配必须拒绝")
	}
	if strings.Contains(delistErr.Error(), "账号不存在") {
		t.Fatalf("空客户端检查必须先于凭证读取: %v", delistErr)
	}
}

// TestResaleDraftDelisterSkipsWriteBackWhenCredentialChanged 验证平台调用期间凭证被并发更新时旧响应不得覆盖新凭证。
//
// 平台已确认下架成功时适配器必须返回 nil：本地凭证写回被拒绝不构成下架失败，
// 把它翻译成失败会让使用者误以为商品仍在架上并再次点击，从而对同一件商品发出第二次平台请求。
// 指纹变化只影响凭证写回：并发流程写入的新凭证必须原样保留，旧响应携带的轮换值必须被丢弃。
func TestResaleDraftDelisterSkipsWriteBackWhenCredentialChanged(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 在平台调用期间改写数据库凭证，模拟并发流程写入更新凭证。
	client := &fakeResaleDraftDownShelfClient{
		result: &mtop.ItemDownShelfResult{UpdatedCookies: "unb=1; _m_h5_tk=" + testResaleDelistRotatedMarker},
		beforeReturn: func(context.Context) {
			// concurrentErr 保存并发流程写入新凭证的失败原因。
			if concurrentErr := store.Cookies.UpdateRenewalCookie(ctx, "cid", "unb=9; _m_h5_tk=concurrent;", "", time.Now().Unix()); concurrentErr != nil {
				t.Fatalf("并发写入凭证: %v", concurrentErr)
			}
		},
	}
	// delister 是待测适配器。
	delister := newTestResaleDraftDelister(store, client)

	// delistErr 保存调用结果；平台已确认下架时必须返回 nil，凭证写回被拒绝不得翻转下架结论。
	if delistErr := delister.DelistDraft(ctx, resaleDraftDelistTestInput("cid", "item-1")); delistErr != nil {
		t.Fatalf("平台已确认下架时凭证指纹变化不得翻转下架结论: %v", delistErr)
	}
	if client.calls != 1 {
		t.Fatalf("凭证指纹变化后不得再发起平台请求，got %d", client.calls)
	}
	// latest、latestErr 保存并发写入后的凭证视图，用于确认旧响应没有覆盖新凭证。
	latest, latestErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
	if latestErr != nil {
		t.Fatalf("读取账号凭证: %v", latestErr)
	}
	if !strings.Contains(latest.Value, "_m_h5_tk=concurrent") {
		t.Fatalf("并发写入的新凭证不得被旧响应覆盖")
	}
	if strings.Contains(latest.Value, testResaleDelistRotatedMarker) {
		t.Fatalf("旧响应携带的轮换凭证不得写回库内")
	}
}

// TestResaleDraftDelisterPersistsSessionRotation 验证权威 Cookie 会话轮换被写回，且完整快照保留在 metadata 中。
func TestResaleDraftDelisterPersistsSessionRotation(t *testing.T) {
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
		{Name: "_m_h5_tk", Value: testResaleDelistRotatedMarker, Domain: ".goofish.com", Path: "/"},
	}
	// client 在平台调用期间把轮换后的完整快照写进本次请求的 Cookie 会话。
	client := &fakeResaleDraftDownShelfClient{
		result: &mtop.ItemDownShelfResult{},
		beforeReturn: func(requestContext context.Context) {
			// session 是本次请求的 Cookie 会话；未装配会话时说明适配器没有创建权威上下文。
			session := mtop.CookieSessionFromContext(requestContext)
			if session == nil {
				t.Fatalf("带完整快照的账号必须使用权威 Cookie 会话")
			}
			session.ReplaceSnapshot(rotatedSnapshot)
		},
	}
	// delister 是待测适配器。
	delister := newTestResaleDraftDelister(store, client)

	// delistErr 保存调用结果与失败原因。
	if delistErr := delister.DelistDraft(ctx, resaleDraftDelistTestInput("cid", "item-1")); delistErr != nil {
		t.Fatalf("DelistDraft: %v", delistErr)
	}
	// latest、latestErr 保存写回后的凭证视图。
	latest, latestErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
	if latestErr != nil {
		t.Fatalf("读取账号凭证: %v", latestErr)
	}
	if !strings.Contains(latest.Value, "_m_h5_tk="+testResaleDelistRotatedMarker) {
		t.Fatalf("轮换后的凭证必须写回")
	}
	// persisted、complete 保存写回后的完整快照及其权威性。
	persisted, complete := cookierefresh.SnapshotFromMetadataOK(latest.MetadataJSON)
	if !complete || len(persisted) != 2 {
		t.Fatalf("写回后必须保留完整快照: complete=%v snapshot=%+v", complete, persisted)
	}
}

// TestResaleDraftDelisterPersistsFlatCookies 验证没有权威会话时平台返回的扁平凭证被写回，且不会伪造完整快照。
func TestResaleDraftDelisterPersistsFlatCookies(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 返回附带扁平凭证轮换值的下架结果。
	client := &fakeResaleDraftDownShelfClient{
		result: &mtop.ItemDownShelfResult{UpdatedCookies: "unb=1; _m_h5_tk=" + testResaleDelistRotatedMarker},
	}
	// delister 是待测适配器。
	delister := newTestResaleDraftDelister(store, client)

	// delistErr 保存调用结果与失败原因。
	if delistErr := delister.DelistDraft(ctx, resaleDraftDelistTestInput("cid", "item-1")); delistErr != nil {
		t.Fatalf("DelistDraft: %v", delistErr)
	}
	// latest、latestErr 保存写回后的凭证视图。
	latest, latestErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
	if latestErr != nil {
		t.Fatalf("读取账号凭证: %v", latestErr)
	}
	if !strings.Contains(latest.Value, "_m_h5_tk="+testResaleDelistRotatedMarker) {
		t.Fatalf("扁平凭证轮换必须写回")
	}
	// persisted、complete 保存写回后的快照及其权威性；平面兼容响应不得冒充完整 Cookie Jar。
	persisted, complete := cookierefresh.SnapshotFromMetadataOK(latest.MetadataJSON)
	if complete || persisted != nil {
		t.Fatalf("扁平凭证写回不得伪造完整快照: complete=%v snapshot=%+v", complete, persisted)
	}
}

// TestResaleDraftDelisterKeepsSuccessWhenCredentialWriteFails 验证平台已确认下架时凭证写回失败不翻转下架结论。
//
// 平台是否已执行下架由平台调用结果唯一决定：本地写库失败若被翻译成下架失败，
// 使用者会误以为商品还在架上并再次点击，从而对同一件商品发出第二次平台请求。
func TestResaleDraftDelisterKeepsSuccessWhenCredentialWriteFails(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 在平台调用期间把凭证改成与请求前不同的值，使 persist 的指纹复核必然失败。
	client := &fakeResaleDraftDownShelfClient{
		result: &mtop.ItemDownShelfResult{UpdatedCookies: "unb=1; _m_h5_tk=" + testResaleDelistRotatedMarker},
		beforeReturn: func(context.Context) {
			// concurrentErr 保存并发流程写入新凭证的失败原因。
			if concurrentErr := store.Cookies.UpdateRenewalCookie(ctx, "cid", "unb=9; _m_h5_tk=concurrent;", "", time.Now().Unix()); concurrentErr != nil {
				t.Fatalf("并发写入凭证: %v", concurrentErr)
			}
		},
	}
	// delister 是待测适配器。
	delister := newTestResaleDraftDelister(store, client)

	// delistErr 保存调用结果与失败原因；平台已确认下架成功时必须返回 nil。
	delistErr := delister.DelistDraft(ctx, resaleDraftDelistTestInput("cid", "item-1"))
	if delistErr != nil {
		t.Fatalf("平台已确认下架时凭证写回失败不得翻转下架结论: %v", delistErr)
	}
	if client.calls != 1 {
		t.Fatalf("凭证写回失败后不得再发起平台请求，got %d", client.calls)
	}
}

// TestResaleDraftDelisterKeepsPlatformClassificationWhenPersistFails 验证写回失败只附加、不翻转平台错误分类。
func TestResaleDraftDelisterKeepsPlatformClassificationWhenPersistFails(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 同时返回平台明确拒绝与并发凭证变化，使平台错误与写回错误同时存在。
	client := &fakeResaleDraftDownShelfClient{
		err: mtop.ErrItemDownShelfRejected,
		beforeReturn: func(context.Context) {
			// concurrentErr 保存并发流程写入新凭证的失败原因。
			if concurrentErr := store.Cookies.UpdateRenewalCookie(ctx, "cid", "unb=9; _m_h5_tk=concurrent;", "", time.Now().Unix()); concurrentErr != nil {
				t.Fatalf("并发写入凭证: %v", concurrentErr)
			}
		},
	}
	// delister 是待测适配器。
	delister := newTestResaleDraftDelister(store, client)

	// delistErr 保存调用结果与失败原因。
	delistErr := delister.DelistDraft(ctx, resaleDraftDelistTestInput("cid", "item-1"))
	if !errors.Is(delistErr, mtop.ErrItemDownShelfRejected) {
		t.Fatalf("写回失败不得吞掉平台明确拒绝: %v", delistErr)
	}
	if errors.Is(delistErr, resaleapp.ErrDraftDelistUncertain) {
		t.Fatalf("平台明确拒绝不得被写回失败翻转成不确定: %v", delistErr)
	}
	if !errors.Is(delistErr, errChatCredentialChanged) {
		t.Fatalf("写回失败原因必须一并保留: %v", delistErr)
	}
	if client.calls != 1 {
		t.Fatalf("不得因写回失败再发起平台请求，got %d", client.calls)
	}
}

// TestResaleDraftDelisterRejectsWhenCredentialReadFails 验证读取账号凭证遇到非「记录不存在」的数据库故障时拒绝，且不发起平台请求。
//
// 账号存在但读取失败与账号不存在必须区分：前者是基础设施故障，账号本身没有问题，
// 使用者修正后仍可再次点击，因此不得包装不确定哨兵。
func TestResaleDraftDelisterRejectsWhenCredentialReadFails(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 是记录调用次数的平台替身。
	client := &fakeResaleDraftDownShelfClient{result: &mtop.ItemDownShelfResult{}}
	// delister 是待测适配器。
	delister := newTestResaleDraftDelister(store, client)
	// closeErr 保存提前关闭数据库的失败原因；关闭后凭证读取必然失败但账号仍然存在。
	if closeErr := store.DB.Close(); closeErr != nil {
		t.Fatalf("关闭数据库: %v", closeErr)
	}

	// delistErr 保存调用结果与失败原因。
	delistErr := delister.DelistDraft(ctx, resaleDraftDelistTestInput("cid", "item-1"))
	if delistErr == nil {
		t.Fatalf("凭证读取失败必须拒绝")
	}
	if !strings.Contains(delistErr.Error(), "读取上架草稿下架账号凭证失败") {
		t.Fatalf("错误信息必须说明是凭证读取失败: %v", delistErr)
	}
	if errors.Is(delistErr, resaleapp.ErrDraftDelistUncertain) {
		t.Fatalf("本地读取故障不得包装不确定哨兵: %v", delistErr)
	}
	if client.calls != 0 {
		t.Fatalf("凭证读取失败时不得发起平台请求，got %d", client.calls)
	}
}

// TestResaleDraftDelisterKeepsPlatformClassificationWhenRecheckFails 验证写回前的凭证复核失败只附加、不翻转平台错误分类。
//
// 复核失败同样不得把平台明确拒绝升级成不确定：平台是否已下架只由平台调用结果决定。
func TestResaleDraftDelisterKeepsPlatformClassificationWhenRecheckFails(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// client 在平台调用期间关闭数据库，使写回前的凭证复核必然失败。
	client := &fakeResaleDraftDownShelfClient{
		err: mtop.ErrItemDownShelfRejected,
		beforeReturn: func(context.Context) {
			// closeErr 保存并发关闭数据库的失败原因。
			if closeErr := store.DB.Close(); closeErr != nil {
				t.Fatalf("关闭数据库: %v", closeErr)
			}
		},
	}
	// delister 是待测适配器。
	delister := newTestResaleDraftDelister(store, client)

	// delistErr 保存调用结果与失败原因。
	delistErr := delister.DelistDraft(ctx, resaleDraftDelistTestInput("cid", "item-1"))
	if !errors.Is(delistErr, mtop.ErrItemDownShelfRejected) {
		t.Fatalf("复核失败不得吞掉平台明确拒绝: %v", delistErr)
	}
	if errors.Is(delistErr, resaleapp.ErrDraftDelistUncertain) {
		t.Fatalf("复核失败不得把明确拒绝翻转成不确定: %v", delistErr)
	}
	if !strings.Contains(delistErr.Error(), "复核上架草稿下架账号凭证失败") {
		t.Fatalf("复核失败原因必须一并保留: %v", delistErr)
	}
	if client.calls != 1 {
		t.Fatalf("不得因复核失败再发起平台请求，got %d", client.calls)
	}
}

// TestResaleDraftDelisterKeepsPlatformClassificationWhenSessionWriteFails 验证权威会话轮换写回失败只附加、不翻转平台错误分类。
//
// 写库被拒绝时轮换后的凭证不得丢失在错误信息里，同时平台明确拒绝的结论必须保持不变。
func TestResaleDraftDelisterKeepsPlatformClassificationWhenSessionWriteFails(t *testing.T) {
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
	if _, triggerErr := store.DB.ExecContext(ctx, `CREATE TRIGGER block_resale_delist_session_write BEFORE UPDATE ON cookies BEGIN SELECT RAISE(ABORT, 'blocked'); END`); triggerErr != nil {
		t.Fatalf("安装拦截触发器: %v", triggerErr)
	}
	// rotatedSnapshot 是平台响应后应成为权威状态的完整 Cookie Jar。
	rotatedSnapshot := []cookierefresh.BrowserCookie{
		{Name: "unb", Value: "1", Domain: ".goofish.com", Path: "/"},
		{Name: "_m_h5_tk", Value: testResaleDelistRotatedMarker, Domain: ".goofish.com", Path: "/"},
	}
	// client 在平台调用期间轮换权威会话，同时返回平台明确拒绝。
	client := &fakeResaleDraftDownShelfClient{
		err: mtop.ErrItemDownShelfRejected,
		beforeReturn: func(requestContext context.Context) {
			// session 是本次请求的 Cookie 会话。
			session := mtop.CookieSessionFromContext(requestContext)
			if session == nil {
				t.Fatalf("带完整快照的账号必须使用权威 Cookie 会话")
			}
			session.ReplaceSnapshot(rotatedSnapshot)
		},
	}
	// delister 是待测适配器。
	delister := newTestResaleDraftDelister(store, client)

	// delistErr 保存调用结果与失败原因。
	delistErr := delister.DelistDraft(ctx, resaleDraftDelistTestInput("cid", "item-1"))
	if !errors.Is(delistErr, mtop.ErrItemDownShelfRejected) {
		t.Fatalf("会话写回失败不得吞掉平台明确拒绝: %v", delistErr)
	}
	if errors.Is(delistErr, resaleapp.ErrDraftDelistUncertain) {
		t.Fatalf("会话写回失败不得把明确拒绝翻转成不确定: %v", delistErr)
	}
	if !strings.Contains(delistErr.Error(), "保存上架草稿下架响应 Cookie") {
		t.Fatalf("会话写回失败原因必须一并保留: %v", delistErr)
	}
	if strings.Contains(delistErr.Error(), testResaleDelistRotatedMarker) {
		t.Fatalf("错误信息不得包含凭证值: %v", delistErr)
	}
	if client.calls != 1 {
		t.Fatalf("不得因会话写回失败再发起平台请求，got %d", client.calls)
	}
}

// TestResaleDraftDelisterSkipsWriteBackWhenSessionUnchanged 验证权威会话未发生轮换时完全不写回凭证。
//
// 带完整快照的账号在没有观察到权威更新时必须保持库内凭证原样：
// 多余的写回会把平面兼容值伪装成权威快照，或用旧值覆盖并发流程写入的新凭证。
func TestResaleDraftDelisterSkipsWriteBackWhenSessionUnchanged(t *testing.T) {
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
	before, beforeErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
	if beforeErr != nil {
		t.Fatalf("读取请求前凭证: %v", beforeErr)
	}
	// client 返回成功但不带任何轮换信号。
	client := &fakeResaleDraftDownShelfClient{result: &mtop.ItemDownShelfResult{}}
	// delister 是待测适配器。
	delister := newTestResaleDraftDelister(store, client)

	// delistErr 保存调用结果；平台成功且无凭证变化时必须返回 nil。
	if delistErr := delister.DelistDraft(ctx, resaleDraftDelistTestInput("cid", "item-1")); delistErr != nil {
		t.Fatalf("DelistDraft: %v", delistErr)
	}
	if client.calls != 1 {
		t.Fatalf("一次下架必须只对应一次平台请求，got %d", client.calls)
	}
	// after 是请求后的凭证视图，用于确认没有任何字段被改写。
	after, afterErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
	if afterErr != nil {
		t.Fatalf("读取请求后凭证: %v", afterErr)
	}
	if after.Value != before.Value || after.MetadataJSON != before.MetadataJSON || after.LastRefreshAt != before.LastRefreshAt {
		t.Fatalf("未发生轮换时不得写回凭证: before=%+v after=%+v", before, after)
	}
}

// TestResaleDraftDelisterKeepsPlatformClassificationWhenFlatWriteFails 验证平面凭证写回失败只附加、不翻转平台错误分类。
//
// 没有权威快照的账号只能走平面兼容写回；该路径失败时同样不得改变平台结论，
// 也不得把平面兼容值伪装成完整 Cookie Jar。
func TestResaleDraftDelisterKeepsPlatformClassificationWhenFlatWriteFails(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// triggerErr 保存安装「禁止更新凭证」触发器的失败原因。
	if _, triggerErr := store.DB.ExecContext(ctx, `CREATE TRIGGER block_resale_delist_flat_write BEFORE UPDATE ON cookies BEGIN SELECT RAISE(ABORT, 'blocked'); END`); triggerErr != nil {
		t.Fatalf("安装拦截触发器: %v", triggerErr)
	}
	// client 同时返回轮换后的平面凭证与平台明确拒绝。
	client := &fakeResaleDraftDownShelfClient{
		result: &mtop.ItemDownShelfResult{UpdatedCookies: "unb=1; _m_h5_tk=" + testResaleDelistRotatedMarker},
		err:    mtop.ErrItemDownShelfRejected,
	}
	// delister 是待测适配器。
	delister := newTestResaleDraftDelister(store, client)

	// delistErr 保存调用结果与失败原因。
	delistErr := delister.DelistDraft(ctx, resaleDraftDelistTestInput("cid", "item-1"))
	if !errors.Is(delistErr, mtop.ErrItemDownShelfRejected) {
		t.Fatalf("平面写回失败不得吞掉平台明确拒绝: %v", delistErr)
	}
	if errors.Is(delistErr, resaleapp.ErrDraftDelistUncertain) {
		t.Fatalf("平面写回失败不得把明确拒绝翻转成不确定: %v", delistErr)
	}
	if !strings.Contains(delistErr.Error(), "保存上架草稿下架响应 Cookie") {
		t.Fatalf("平面写回失败原因必须一并保留: %v", delistErr)
	}
	if strings.Contains(delistErr.Error(), testResaleDelistRotatedMarker) {
		t.Fatalf("错误信息不得包含凭证值: %v", delistErr)
	}
	if client.calls != 1 {
		t.Fatalf("不得因平面写回失败再发起平台请求，got %d", client.calls)
	}
}
