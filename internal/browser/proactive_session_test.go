package browser

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mxschmitt/playwright-go"

	"xianyu-go/internal/xianyu/cookierefresh"
)

// TestBuildProactiveCookiesPreservesSnapshotDomains 验证存在权威快照时保留 .goofish.com 与 .taobao.com 原域并剔除空名项。
func TestBuildProactiveCookiesPreservesSnapshotDomains(t *testing.T) {
	// snapshot 是模拟的多域浏览器 Cookie 快照，不包含真实凭据。
	snapshot := []cookierefresh.BrowserCookie{
		{Name: "fake_goofish_sid", Value: "val-g", Domain: ".goofish.com", Path: "/", Secure: true, HTTPOnly: true},
		{Name: "fake_taobao_token", Value: "val-t", Domain: ".taobao.com", Path: "/", Secure: true},
		{Name: "   ", Value: "ignored", Domain: ".goofish.com", Path: "/"},
	}
	// cookies 是待注入临时上下文的 Playwright Cookie 切片。
	cookies := BuildProactiveCookies("fallback=1", snapshot)
	if len(cookies) != 2 {
		t.Fatalf("expected 2 cookies from snapshot, got %d", len(cookies))
	}
	// seenDomains 记录输出 Cookie 覆盖的域，确认未丢失 .taobao.com。
	seenDomains := make(map[string]string, len(cookies))
	// item 是当前遍历的转换后 Cookie 条目。
	for _, item := range cookies {
		if item.Domain == nil {
			t.Fatalf("cookie %q missing domain", item.Name)
		}
		seenDomains[item.Name] = *item.Domain
	}
	if seenDomains["fake_goofish_sid"] != ".goofish.com" {
		t.Fatalf("unexpected goofish domain: %q", seenDomains["fake_goofish_sid"])
	}
	if seenDomains["fake_taobao_token"] != ".taobao.com" {
		t.Fatalf("unexpected taobao domain: %q", seenDomains["fake_taobao_token"])
	}
}

// TestBuildProactiveCookiesFallsBackToHeader 验证缺少快照时将扁平 Cookie 注入 .goofish.com 默认域。
func TestBuildProactiveCookiesFallsBackToHeader(t *testing.T) {
	// cookies 是由扁平 Cookie 文本解析得到的注入列表。
	cookies := BuildProactiveCookies("alpha=fake-a; beta=fake-b", nil)
	if len(cookies) != 2 {
		t.Fatalf("expected 2 cookies from header, got %d", len(cookies))
	}
	// item 是当前检查的扁平 Cookie 转换结果。
	for _, item := range cookies {
		if item.Domain == nil || *item.Domain != ".goofish.com" {
			t.Fatalf("expected default domain .goofish.com for %q, got %v", item.Name, item.Domain)
		}
	}
	// empty 验证空白扁平 Cookie 文本解析为空切片。
	if empty := BuildProactiveCookies("   ", nil); len(empty) != 0 {
		t.Fatalf("expected empty cookie slice for blank header, got %d", len(empty))
	}
}

// TestExtractChatIDFromURLAndNormalize 验证 query、路径、hash 路由提取与 @goofish 后缀归一化规则。
func TestExtractChatIDFromURLAndNormalize(t *testing.T) {
	// testCase 描述单组 URL 提取用例及其期望结果。
	type testCase struct {
		// name 是用例名称。
		name string
		// rawURL 是待解析的页面地址。
		rawURL string
		// want 是期望提取并归一化后的 chat_id。
		want string
	}
	// cases 覆盖常见查询参数、路径与 hash 路由形态。
	cases := []testCase{
		{name: "query sessionId with suffix", rawURL: "https://www.goofish.com/im?sessionId=987654321%40goofish", want: "987654321"},
		{name: "query chat_id uppercase suffix", rawURL: "https://www.goofish.com/im?chat_id=11223344@GooFish", want: "11223344"},
		{name: "query cid", rawURL: "https://www.goofish.com/chat?cid=abc123456", want: "abc123456"},
		{name: "path im chat", rawURL: "https://www.goofish.com/im/chat/55667788@goofish", want: "55667788"},
		{name: "path session detail", rawURL: "https://www.goofish.com/session/detail/66778899", want: "66778899"},
		{name: "hash query", rawURL: "https://www.goofish.com/#/chat?sessionId=44556677%40goofish", want: "44556677"},
		{name: "hash path", rawURL: "https://www.goofish.com/#/im/chat/77889900", want: "77889900"},
		{name: "ignore static index", rawURL: "https://www.goofish.com/im/index", want: ""},
		{name: "ignore short id", rawURL: "https://www.goofish.com/im?cid=12", want: ""},
		{name: "ignore item page", rawURL: "https://www.goofish.com/item?id=123456789", want: ""},
	}
	// tc 是当前执行的 URL 解析测试用例。
	for _, tc := range cases {
		// got 是实际提取结果。
		got := ExtractChatIDFromURL(tc.rawURL)
		if got != tc.want {
			t.Errorf("%s: ExtractChatIDFromURL(%q) = %q, want %q", tc.name, tc.rawURL, got, tc.want)
		}
	}
}

// TestExtractChatIDFromPayload 验证嵌套 JSON 与数组响应中提取 chat_id 并过滤异常负载。
func TestExtractChatIDFromPayload(t *testing.T) {
	// nested 是包含深层 sessionId 与 @goofish 后缀的模拟接口响应。
	nested := []byte(`{"ret":["SUCCESS"],"data":{"result":{"sessionId":"1234567890@goofish"}}}`)
	// got 保存嵌套 JSON 提取结果。
	if got := ExtractChatIDFromPayload(nested); got != "1234567890" {
		t.Fatalf("expected 1234567890, got %q", got)
	}
	// listPayload 是会话标识出现在数组元素中的模拟响应。
	listPayload := []byte(`{"items":[{"ignored":true},{"chat_id":"24681357@GooFish"}]}`)
	// got 保存数组 JSON 提取结果。
	if got := ExtractChatIDFromPayload(listPayload); got != "24681357" {
		t.Fatalf("expected 24681357, got %q", got)
	}
	// got 保存非法 JSON 负载的解析结果。
	if got := ExtractChatIDFromPayload([]byte(`not-json`)); got != "" {
		t.Fatalf("expected empty for invalid json, got %q", got)
	}
	// oversized 模拟超出解析体积上限的响应体，确保直接丢弃。
	oversized := []byte(`{"chat_id":"` + strings.Repeat("a", maxProactivePayloadBytes+16) + `"}`)
	// got 保存超限负载被直接丢弃后的空结果。
	if got := ExtractChatIDFromPayload(oversized); got != "" {
		t.Fatalf("expected empty for oversized payload, got %q", got)
	}
}

// TestClassifyProactivePageURL 验证登录失效页、风控拦截页和正常页面的准确分类。
func TestClassifyProactivePageURL(t *testing.T) {
	// urlCase 描述单条页面 URL 分类用例。
	type urlCase struct {
		// name 是用例名称。
		name string
		// rawURL 是待判定地址。
		rawURL string
		// wantErr 是期望匹配的哨兵错误，nil 表示正常页面。
		wantErr error
	}
	// cases 覆盖风控拦截、登录跳转与正常商品/聊天页。
	cases := []urlCase{
		{name: "punish", rawURL: "https://www.goofish.com/_____tmd_____/punish?x5secdata=abc", wantErr: ErrProactiveRiskBlocked},
		{name: "captcha", rawURL: "https://sec.taobao.com/query.htm?captcha=1", wantErr: ErrProactiveRiskBlocked},
		{name: "baxia", rawURL: "https://www.goofish.com/baxia/check", wantErr: ErrProactiveRiskBlocked},
		{name: "face verify", rawURL: "https://verify.goofish.com/face/verify", wantErr: ErrProactiveRiskBlocked},
		{name: "login taobao", rawURL: "https://login.taobao.com/member/login.jhtml", wantErr: ErrProactiveAuthExpired},
		{name: "passport goofish", rawURL: "https://passport.goofish.com/mini_login.htm", wantErr: ErrProactiveAuthExpired},
		{name: "login path", rawURL: "https://www.goofish.com/login?redirect=/im", wantErr: ErrProactiveAuthExpired},
		{name: "normal item", rawURL: "https://www.goofish.com/item?id=123456789", wantErr: nil},
		{name: "normal im", rawURL: "https://www.goofish.com/im?sessionId=99887766", wantErr: nil},
	}
	// tc 是当前执行的分类测试用例。
	for _, tc := range cases {
		// err 是实际分类结果。
		err := ClassifyProactivePageURL(tc.rawURL)
		if tc.wantErr == nil {
			if err != nil {
				t.Errorf("%s: expected nil, got %v", tc.name, err)
			}
			continue
		}
		if !errors.Is(err, tc.wantErr) {
			t.Errorf("%s: expected %v, got %v", tc.name, tc.wantErr, err)
		}
	}
}

// TestCreateProactiveChatSessionGuards 验证空管理器、非法商品 ID、空 Cookie 与已取消上下文的前置拦截。
func TestCreateProactiveChatSessionGuards(t *testing.T) {
	// nilMgr 用于验证 nil 接收者保护。
	var nilMgr *Manager
	// err 保存空管理器拒绝执行时返回的错误。
	if _, err := nilMgr.CreateProactiveChatSession(context.Background(), ProactiveSessionRequest{ItemID: "12345"}); err == nil {
		t.Fatal("expected error for nil manager")
	}
	// manager 是未启动真实 Chromium 的占位管理器实例，用于校验前置参数与生命周期守卫。
	manager := &Manager{}
	// err 保存非法商品标识被拦截时返回的错误。
	if _, err := manager.CreateProactiveChatSession(context.Background(), ProactiveSessionRequest{ItemID: "../bad", CookieHeader: "a=b"}); err == nil {
		t.Fatal("expected error for invalid item id")
	}
	// emptyCookieErr 校验缺少有效 Cookie 时直接返回登录失效错误而不启动浏览器。
	if _, emptyCookieErr := manager.CreateProactiveChatSession(context.Background(), ProactiveSessionRequest{ItemID: "123456"}); !errors.Is(emptyCookieErr, ErrProactiveAuthExpired) {
		t.Fatalf("expected ErrProactiveAuthExpired, got %v", emptyCookieErr)
	}
	// canceledCtx、cancel 构造已取消上下文以验证退出清理与拒绝启动语义。
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	// err 保存已取消上下文被提前拦截时返回的错误。
	if _, err := manager.CreateProactiveChatSession(canceledCtx, ProactiveSessionRequest{
		ItemID:       "123456",
		CookieHeader: "fake=value",
		Timeout:      2 * time.Second,
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

// TestProactiveObserverStateConcurrentAccess 验证回调观察状态在并发读写下无数据竞争且新开标签页优先。
func TestProactiveObserverStateConcurrentAccess(t *testing.T) {
	// state 是被并发读写的回调观察容器。
	state := newProactiveObserverState()
	// wg 等待全部并发协程结束。
	var wg sync.WaitGroup
	// i 是并发测试协程编号。
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			state.addPage(nil)
			_ = state.snapshotPages(nil)
			state.mu.Lock()
			if state.observedChatID == "" {
				state.observedChatID = "88887777"
			}
			state.mu.Unlock()
			_ = state.chatID()
		}()
	}
	wg.Wait()
	// got 保存并发写入收敛后的观察结果。
	if got := state.chatID(); got != "88887777" {
		t.Fatalf("expected observed chat id 88887777, got %q", got)
	}
	// pages 验证空页被安全忽略且不会引入 nil 元素。
	pages := state.snapshotPages(playwright.Page(nil))
	if len(pages) != 0 {
		t.Fatalf("expected 0 pages, got %d", len(pages))
	}
}

// TestNormalizeGoofishID 验证标识符末尾 @goofish 后缀大小写不敏感移除且保留其他内容。
func TestNormalizeGoofishID(t *testing.T) {
	// got 保存带大小写后缀和空白的归一化结果。
	if got := NormalizeGoofishID(" 123456@Goofish "); got != "123456" {
		t.Fatalf("expected 123456, got %q", got)
	}
	// got 保存普通用户标识原样保留后的结果。
	if got := NormalizeGoofishID("user_abc"); got != "user_abc" {
		t.Fatalf("expected user_abc, got %q", got)
	}
}

// TestExtractProactiveChatIDFromHTTPPayloadTargetFiltering 验证 HTTP 响应按目标商品/卖家过滤，不误取列表首项。
func TestExtractProactiveChatIDFromHTTPPayloadTargetFiltering(t *testing.T) {
	// listPayload 模拟包含两条会话的列表响应，第一条为无关旧会话，第二条匹配目标商品和卖家。
	listPayload := []byte(`{"data":{"conversations":[{"cid":"11111111@goofish","itemId":"item-other","sellerId":"seller-other"},{"cid":"22222222@goofish","itemId":"item-target","sellerId":"seller-target@goofish"}]}}`)
	// matchedByBoth 保存同时匹配商品和卖家时的提取结果。
	if matchedByBoth := ExtractProactiveChatIDFromHTTPPayload(listPayload, "item-target", "seller-target"); matchedByBoth != "22222222" {
		t.Fatalf("期望按目标匹配 22222222，实际 %q", matchedByBoth)
	}
	// matchedByItem 保存仅匹配商品时的提取结果。
	if matchedByItem := ExtractProactiveChatIDFromHTTPPayload(listPayload, "item-target", ""); matchedByItem != "22222222" {
		t.Fatalf("期望按商品匹配 22222222，实际 %q", matchedByItem)
	}
	// unmatched 保存目标均未命中时的提取结果，严禁回退到首项 11111111。
	if unmatched := ExtractProactiveChatIDFromHTTPPayload(listPayload, "item-missing", "seller-missing"); unmatched != "" {
		t.Fatalf("目标未命中时必须返回空串，实际 %q", unmatched)
	}
	// noTarget 保存未指定目标时兼容旧提取语义的结果。
	if noTarget := ExtractProactiveChatIDFromHTTPPayload(listPayload, "", ""); noTarget == "" {
		t.Fatalf("未指定目标时应退化为通用提取")
	}
}

// TestBuildProactiveCookiesWithSourceFlag 验证快照与扁平 Cookie 回退标记准确，且 closeAndWait 可安全重复调用。
func TestBuildProactiveCookiesWithSourceFlag(t *testing.T) {
	// snapshotCookies、fromFlatSnap 验证有效快照不触发扁平回退标记。
	snapshotCookies, fromFlatSnap := buildProactiveCookiesWithSource("alpha=fake-a", []cookierefresh.BrowserCookie{
		{Name: "fake_sid", Value: "fake-v", Domain: ".goofish.com", Path: "/"},
	})
	if len(snapshotCookies) != 1 || fromFlatSnap {
		t.Fatalf("有效快照不应标记扁平回退: len=%d fromFlat=%v", len(snapshotCookies), fromFlatSnap)
	}
	// flatCookies、fromFlatHeader 验证缺失快照时明确标记扁平 Cookie 回退。
	flatCookies, fromFlatHeader := buildProactiveCookiesWithSource("alpha=fake-a", nil)
	if len(flatCookies) != 1 || !fromFlatHeader {
		t.Fatalf("缺失快照应标记扁平回退: len=%d fromFlat=%v", len(flatCookies), fromFlatHeader)
	}
	// state 验证 closeAndWait 对未启动协程的观察容器安全且幂等。
	state := newProactiveObserverStateForTarget("item-1", "seller-1")
	state.closeAndWait()
	state.closeAndWait()
}

// TestCreateProactiveChatSessionLogsFlatFallbackWithoutSecret 验证缺少快照时记录扁平 Cookie 回退日志且绝不泄露 Cookie 内容。
func TestCreateProactiveChatSessionLogsFlatFallbackWithoutSecret(t *testing.T) {
	// buf 捕获结构化脱敏日志输出。
	var buf bytes.Buffer
	// manager 注入自定义 logger，配合已取消 context 验证不启动浏览器也会写出回退提示。
	manager := &Manager{logger: slog.New(slog.NewTextHandler(&buf, nil))}
	// canceledCtx、cancel 构造已取消上下文，确保在写入回退日志后立即停止。
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	// secretCookie 是仅用于断言脱敏的假 Cookie 值。
	secretCookie := "secret-token-never-log"
	// err 保存已取消上下文触发的提前退出错误。
	if _, err := manager.CreateProactiveChatSession(canceledCtx, ProactiveSessionRequest{
		ItemID:       "123456",
		CookieHeader: "fake_name=" + secretCookie,
		Timeout:      2 * time.Second,
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	// logText 是完整日志输出。
	logText := buf.String()
	if !strings.Contains(logText, "扁平 Cookie 回退") {
		t.Fatalf("期望日志记录扁平 Cookie 回退，实际: %s", logText)
	}
	if strings.Contains(logText, secretCookie) || strings.Contains(logText, "fake_name") {
		t.Fatalf("日志泄露了 Cookie 名称或值: %s", logText)
	}
}
