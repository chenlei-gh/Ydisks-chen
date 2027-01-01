package adapter

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/browser"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/cookierefresh"
)

// fakeProactiveCookieLoader 为单测提供可控的账号 Cookie 与多域快照返回值。
type fakeProactiveCookieLoader struct {
	// creds 是返回给被测创建器的假 Cookie 数据。
	creds proactiveAccountCookies
	// err 是可选的模拟读取错误。
	err error
}

// loadAccountCookies 按预设结果返回测试凭据，不访问真实数据库。
func (f fakeProactiveCookieLoader) loadAccountCookies(_ context.Context, _ string) (proactiveAccountCookies, error) {
	return f.creds, f.err
}

// fakeProactiveBrowserOpener 模拟内置 Playwright 执行器并记录并发数和入参快照。
type fakeProactiveBrowserOpener struct {
	// chatID 是模拟返回的会话 ID。
	chatID string
	// err 是模拟返回的执行错误。
	err error
	// delay 模拟打开商品页与轮询耗时，用于验证串行互斥锁。
	delay time.Duration
	// lastReq 保存最近一次收到的破冰请求。
	lastReq browser.ProactiveSessionRequest
	// active 记录当前正在执行中的调用数。
	active atomic.Int32
	// maxActive 记录观察到的峰值并发数。
	maxActive atomic.Int32
	// calls 记录总调用次数。
	calls atomic.Int32
	// mu 保护 lastReq 字段。
	mu sync.Mutex
}

// CreateProactiveChatSession 模拟隔离上下文执行并检测是否发生并发重入。
func (f *fakeProactiveBrowserOpener) CreateProactiveChatSession(_ context.Context, req browser.ProactiveSessionRequest) (string, error) {
	f.calls.Add(1)
	// cur 是进入执行时的并发计数。
	cur := f.active.Add(1)
	defer f.active.Add(-1)
	for {
		// prev 是历史最大并发计数。
		prev := f.maxActive.Load()
		if cur <= prev || f.maxActive.CompareAndSwap(prev, cur) {
			break
		}
	}
	f.mu.Lock()
	f.lastReq = req
	f.mu.Unlock()
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	return f.chatID, f.err
}

// TestBrowserSessionCreatorQueueDeadline 验证排队超时不调用浏览器，也不释放其他请求占用的名额。
func TestBrowserSessionCreatorQueueDeadline(t *testing.T) {
	// opener 只统计是否进入浏览器。
	opener := &fakeProactiveBrowserOpener{}
	// creator 复用管理器日志，使用本地依赖。
	creator := &BrowserSessionCreator{cookies: fakeProactiveCookieLoader{}, opener: opener, logger: (&browser.Manager{}).ProactiveLogger()}
	// 模拟尚未退出的前一请求。
	creator.once.Do(func() { creator.slot = make(chan struct{}, 1) })
	creator.slot <- struct{}{}
	// ctx、cancel 确保测试不依赖等待时间。
	ctx, cancel := context.WithTimeout(context.Background(), -time.Second)
	defer cancel()
	// err 必须保留超时分类而非平台风控。
	_, err := creator.CreateSession(ctx, "fixture", "fixture", "")
	if !errors.Is(err, context.DeadlineExceeded) || len(creator.slot) != 1 || opener.calls.Load() != 0 {
		t.Fatal("排队取消未生效")
	}
}

// TestBrowserSessionCreatorSuccessAndStripSuffix 验证 Cookie 与快照透传、返回 chat_id 去除 @goofish 后缀。
func TestBrowserSessionCreatorSuccessAndStripSuffix(t *testing.T) {
	// snapshot 是含双域的测试 Cookie 快照。
	snapshot := []cookierefresh.BrowserCookie{
		{Name: "fake_g", Value: "v1", Domain: ".goofish.com", Path: "/"},
		{Name: "fake_t", Value: "v2", Domain: ".taobao.com", Path: "/"},
	}
	// opener 记录传入请求并返回带 @goofish 后缀的会话标识。
	opener := &fakeProactiveBrowserOpener{chatID: "987654321@Goofish"}
	// creator 是注入假依赖的内置浏览器会话创建器。
	creator := &BrowserSessionCreator{
		cookies: fakeProactiveCookieLoader{creds: proactiveAccountCookies{header: "fake_g=v1", snapshot: snapshot}},
		opener:  opener,
	}
	// chatID、err 执行一次主动会话创建。
	chatID, err := creator.CreateSession(context.Background(), "acc-1", "item-1", "seller-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if chatID != "987654321" {
		t.Fatalf("expected stripped chat_id 987654321, got %q", chatID)
	}
	opener.mu.Lock()
	// gotReq 是 opener 收到的请求参数副本。
	gotReq := opener.lastReq
	opener.mu.Unlock()
	if gotReq.ItemID != "item-1" || gotReq.SellerID != "seller-1" || gotReq.CookieHeader != "fake_g=v1" || len(gotReq.CookieSnapshot) != 2 {
		t.Fatalf("unexpected request passed to browser opener: item=%q seller=%q snapshotLen=%d", gotReq.ItemID, gotReq.SellerID, len(gotReq.CookieSnapshot))
	}
}

// TestBrowserSessionCreatorRiskAndAuthMapping 验证空 Cookie、登录失效、风控页触发熔断，超时不可用不触发熔断。
func TestBrowserSessionCreatorRiskAndAuthMapping(t *testing.T) {
	// safeErr 验证未知浏览器错误只能返回固定分类，不能拼接底层地址。
	if safeErr := mapBrowserSessionError(errors.New("https://example.invalid/?private=redaction-marker")); safeErr != ErrBrowserSessionUnavailable {
		t.Fatal("未知浏览器错误未脱敏")
	}
	// emptyOpener 验证账号无有效 Cookie 时直接拦截而不启动浏览器。
	emptyOpener := &fakeProactiveBrowserOpener{}
	// emptyCreator 是注入空凭据的测试实例。
	emptyCreator := &BrowserSessionCreator{
		cookies: fakeProactiveCookieLoader{},
		opener:  emptyOpener,
	}
	// _, emptyErr 验证空 Cookie 映射为熔断 + 登录失效错误。
	if _, emptyErr := emptyCreator.CreateSession(context.Background(), "acc-1", "item-1", "seller-1"); !errors.Is(emptyErr, chatapp.ErrProactiveRiskBlocked) || !errors.Is(emptyErr, ErrBrowserSessionAuthExpired) {
		t.Fatalf("expected auth expired + risk blocked, got %v", emptyErr)
	}
	if emptyOpener.calls.Load() != 0 {
		t.Fatalf("browser opener must not run when cookies are empty")
	}
	// mappingCase 描述单组浏览器错误映射断言。
	type mappingCase struct {
		// name 是用例名称。
		name string
		// input 是浏览器执行器返回的错误。
		input error
		// wantRisk 表示是否必须包装 ErrProactiveRiskBlocked 以触发账号熔断。
		wantRisk bool
		// wantTarget 是期望匹配的适配器哨兵错误。
		wantTarget error
	}
	// cases 覆盖登录失效、风控拦截与普通超时错误。
	cases := []mappingCase{
		{name: "auth expired", input: browser.ErrProactiveAuthExpired, wantRisk: true, wantTarget: ErrBrowserSessionAuthExpired},
		{name: "risk blocked", input: browser.ErrProactiveRiskBlocked, wantRisk: true, wantTarget: ErrBrowserSessionRiskBlocked},
		{name: "timeout unavailable", input: context.DeadlineExceeded, wantRisk: false, wantTarget: ErrBrowserSessionUnavailable},
	}
	// tc 是当前验证的错误映射用例。
	for _, tc := range cases {
		// creator 注入返回指定错误的假执行器。
		creator := &BrowserSessionCreator{
			cookies: fakeProactiveCookieLoader{creds: proactiveAccountCookies{header: "fake=1"}},
			opener:  &fakeProactiveBrowserOpener{err: tc.input},
		}
		// _, err 触发错误映射。
		_, err := creator.CreateSession(context.Background(), "acc-1", "item-1", "seller-1")
		if !errors.Is(err, tc.wantTarget) {
			t.Errorf("%s: expected target %v, got %v", tc.name, tc.wantTarget, err)
		}
		if errors.Is(err, chatapp.ErrProactiveRiskBlocked) != tc.wantRisk {
			t.Errorf("%s: wantRisk=%v, got err=%v", tc.name, tc.wantRisk, err)
		}
	}
}

// TestBrowserSessionCreatorSerializesConcurrentCalls 验证并发请求受互斥锁串行保护，避免抢占浏览器资源。
func TestBrowserSessionCreatorSerializesConcurrentCalls(t *testing.T) {
	// opener 模拟短耗时操作以暴露任何并发重入。
	opener := &fakeProactiveBrowserOpener{chatID: "123456", delay: 25 * time.Millisecond}
	// creator 是被并发调用的内置创建器。
	creator := &BrowserSessionCreator{
		cookies: fakeProactiveCookieLoader{creds: proactiveAccountCookies{header: "fake=1"}},
		opener:  opener,
	}
	// wg 等待所有并发调用结束。
	var wg sync.WaitGroup
	// errCh 收集各协程可能产生的错误。
	errCh := make(chan error, 3)
	// i 是并发测试协程索引。
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// _, err 执行破冰请求。
			if _, err := creator.CreateSession(context.Background(), "acc-1", "item-1", "seller-1"); err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)
	// err 是任一协程返回的失败错误。
	for err := range errCh {
		t.Fatalf("unexpected concurrent error: %v", err)
	}
	if opener.maxActive.Load() != 1 {
		t.Fatalf("expected max concurrency 1, got %d", opener.maxActive.Load())
	}
	if opener.calls.Load() != 3 {
		t.Fatalf("expected 3 calls, got %d", opener.calls.Load())
	}
}

// TestStoreAccountCookieLoaderReadsSQLiteSnapshot 验证数据库加载器可读取扁平 Cookie 与多域快照。
func TestStoreAccountCookieLoaderReadsSQLiteSnapshot(t *testing.T) {
	// ctx 是本次 SQLite 测试上下文。
	ctx := context.Background()
	// database、dialect、openErr 打开并迁移临时 SQLite 数据库。
	database, dialect, openErr := db.Open(ctx, filepath.Join(t.TempDir(), "browser_creator.db"))
	if openErr != nil {
		t.Fatalf("open sqlite failed: %v", openErr)
	}
	defer database.Close()
	// store 是临时数据库仓储入口。
	store := db.NewStore(database, dialect)
	// _, userErr 先创建账号所属用户满足外键约束。
	if _, userErr := store.DB.ExecContext(ctx, `INSERT INTO users (id, username, email, password_hash) VALUES (?, ?, ?, ?)`, int64(1), "creator-owner", "creator-owner@example.invalid", "hash"); userErr != nil {
		t.Fatalf("create user failed: %v", userErr)
	}
	// metadata 使用权威快照格式编码双域 Cookie（不包含真实凭据）。
	metadata := cookierefresh.MetadataWithSnapshot("", []cookierefresh.BrowserCookie{
		{Name: "fake_g", Value: "val-g", Domain: ".goofish.com", Path: "/"},
		{Name: "fake_t", Value: "val-t", Domain: ".taobao.com", Path: "/"},
	})
	// _, insertErr 先插入测试账号记录，再验证完整加载链路。
	if _, insertErr := store.DB.ExecContext(ctx, `INSERT INTO cookies (id, user_id, value, metadata_json) VALUES (?, ?, ?, ?)`, "acc-sqlite", int64(1), "fake_g=val-g", metadata); insertErr != nil {
		t.Fatalf("insert cookie failed: %v", insertErr)
	}
	// loader 是真实绑定 SQLite 的加载器实例。
	loader := storeAccountCookieLoader{store: store}
	// creds、loadErr 从数据库读取账号 Cookie。
	creds, loadErr := loader.loadAccountCookies(ctx, "acc-sqlite")
	if loadErr != nil {
		t.Fatalf("load account cookies failed: %v", loadErr)
	}
	if creds.header != "fake_g=val-g" {
		t.Fatal("账号凭据读取结果不符合预期")
	}
	if len(creds.snapshot) != 2 {
		t.Fatalf("expected 2 snapshot cookies, got %d", len(creds.snapshot))
	}
	// 未找到账号应返回不可用错误而不触发风控熔断。
	if _, missingErr := loader.loadAccountCookies(ctx, "missing-account"); !errors.Is(missingErr, ErrBrowserSessionUnavailable) || errors.Is(missingErr, chatapp.ErrProactiveRiskBlocked) {
		t.Fatalf("expected unavailable without risk block for missing account, got %v", missingErr)
	}
}

// TestSelectProactiveSessionCreatorPriority 验证外部 URL 优先、内置默认开启与开关关闭行为。
func TestSelectProactiveSessionCreatorPriority(t *testing.T) {
	// store 是非空占位数据库依赖，不建立真实连接。
	store := &db.Store{}
	// bm 是非空占位浏览器管理器依赖，不启动真实浏览器。
	bm := &browser.Manager{}

	t.Setenv(EnvProactiveSessionCreatorURL, "")
	t.Setenv(EnvProactiveBrowserCreatorEnabled, "")
	// defaultCreator 应默认选中内置 Playwright 实现。
	defaultCreator := selectProactiveSessionCreator(store, bm)
	// ok 表示默认返回值是否为内置 BrowserSessionCreator。
	if _, ok := defaultCreator.(*BrowserSessionCreator); !ok {
		t.Fatalf("expected default *BrowserSessionCreator, got %T", defaultCreator)
	}

	t.Setenv(EnvProactiveBrowserCreatorEnabled, "false")
	// disabled 确认显式关闭内置开关后返回 nil。
	if disabled := selectProactiveSessionCreator(store, bm); disabled != nil {
		t.Fatalf("expected nil when browser creator disabled, got %T", disabled)
	}

	t.Setenv(EnvProactiveBrowserCreatorEnabled, "true")
	t.Setenv(EnvProactiveSessionCreatorURL, "http://127.0.0.1:59191")
	// externalCreator 显式配置合法回环外部 URL 时应优先返回 HTTP 实现。
	externalCreator := selectProactiveSessionCreator(store, bm)
	// ok 表示外部 URL 生效时是否优先选用 HTTPSessionCreator。
	if _, ok := externalCreator.(*HTTPSessionCreator); !ok {
		t.Fatalf("expected *HTTPSessionCreator when external URL configured, got %T", externalCreator)
	}

	t.Setenv(EnvProactiveSessionCreatorURL, "https://example.com/not-loopback")
	// invalidExternal 确认非法外部 URL 不会静默回退到内置实现。
	if invalidExternal := selectProactiveSessionCreator(store, bm); invalidExternal != nil {
		t.Fatalf("expected nil without fallback for invalid external URL, got %T", invalidExternal)
	}
}

// fakeProactiveSellerBrowserOpener 在基础破冰执行器上补充商品页卖家解析能力。
type fakeProactiveSellerBrowserOpener struct {
	// fakeProactiveBrowserOpener 提供常规会话创建模拟能力。
	fakeProactiveBrowserOpener
	// sellerID 是预设解析得到的卖家标识。
	sellerID string
	// sellerErr 是预设的解析错误。
	sellerErr error
	// sellerCalls 统计卖家解析调用次数。
	sellerCalls atomic.Int32
}

// ExtractProactiveSellerID 记录调用并返回预设卖家标识或错误。
func (f *fakeProactiveSellerBrowserOpener) ExtractProactiveSellerID(_ context.Context, req browser.ProactiveSessionRequest) (string, error) {
	f.sellerCalls.Add(1)
	f.lastReq = req
	if f.sellerErr != nil {
		return "", f.sellerErr
	}
	return f.sellerID, nil
}

// TestBrowserSessionCreatorReadSellerIDFromItemPage 验证浏览器回退读取卖家 ID 的归一化、能力缺失与风控映射。
func TestBrowserSessionCreatorReadSellerIDFromItemPage(t *testing.T) {
	// unsupportedCreator 注入不含卖家解析接口的 opener。
	unsupportedCreator := &BrowserSessionCreator{
		cookies: fakeProactiveCookieLoader{creds: proactiveAccountCookies{header: "fake=1"}},
		opener:  &fakeProactiveBrowserOpener{},
	}
	// err 接收不支持卖家页面解析时返回的不可用错误。
	if _, err := unsupportedCreator.ReadSellerIDFromItemPage(context.Background(), "acc-1", "item-1"); !errors.Is(err, ErrBrowserSessionUnavailable) {
		t.Fatalf("不支持页面卖家解析时应返回 ErrBrowserSessionUnavailable，实际: %v", err)
	}

	// opener 模拟成功返回带 @goofish 后缀的卖家 ID。
	opener := &fakeProactiveSellerBrowserOpener{sellerID: "123456789@goofish"}
	// creator 是装配完整解析能力的创建器。
	creator := &BrowserSessionCreator{
		cookies: fakeProactiveCookieLoader{creds: proactiveAccountCookies{header: "fake=1"}},
		opener:  opener,
	}
	// sellerID、err 验证成功归一化结果。
	sellerID, err := creator.ReadSellerIDFromItemPage(context.Background(), "acc-1", "item-1")
	if err != nil || sellerID != "123456789" || opener.sellerCalls.Load() != 1 || opener.lastReq.ItemID != "item-1" {
		t.Fatalf("ReadSellerIDFromItemPage 结果异常: sellerID=%q err=%v calls=%d", sellerID, err, opener.sellerCalls.Load())
	}

	// riskOpener 模拟打开商品页命中安全验证风控。
	riskOpener := &fakeProactiveSellerBrowserOpener{sellerErr: browser.ErrProactiveRiskBlocked}
	// riskCreator 验证风控错误透传并包装为熔断错误。
	riskCreator := &BrowserSessionCreator{
		cookies: fakeProactiveCookieLoader{creds: proactiveAccountCookies{header: "fake=1"}},
		opener:  riskOpener,
	}
	// riskErr 接收浏览器打开商品页命中安全验证后包装的熔断错误。
	if _, riskErr := riskCreator.ReadSellerIDFromItemPage(context.Background(), "acc-1", "item-1"); !errors.Is(riskErr, chatapp.ErrProactiveRiskBlocked) {
		t.Fatalf("回退命中风控应包装 ErrProactiveRiskBlocked，实际: %v", riskErr)
	}
}
