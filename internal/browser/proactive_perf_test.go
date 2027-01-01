package browser

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mxschmitt/playwright-go"
)

// fakeProactiveBrowser 仅实现共享临时 Chromium 生命周期测试所需的最小方法。
type fakeProactiveBrowser struct {
	// Browser 嵌入接口用于满足 playwright.Browser 类型约束，仅覆盖连接状态与关闭计数。
	playwright.Browser
	// connected 控制 IsConnected 返回值。
	connected atomic.Bool
	// closeCount 记录 Close 被调用的次数。
	closeCount atomic.Int32
}

// IsConnected 返回假浏览器当前的模拟连接状态。
func (b *fakeProactiveBrowser) IsConnected() bool {
	return b.connected.Load()
}

// Close 累加关闭计数并把模拟连接状态置为断开。
func (b *fakeProactiveBrowser) Close(...playwright.BrowserCloseOptions) error {
	b.connected.Store(false)
	b.closeCount.Add(1)
	return nil
}

// fakeProactiveRequest 仅实现资源类型查询，供静态资源拦截测试使用。
type fakeProactiveRequest struct {
	// Request 嵌入接口用于满足 playwright.Request 类型约束。
	playwright.Request
	// resourceType 是模拟的请求资源类型。
	resourceType string
}

// ResourceType 返回测试设定的资源类型。
func (r *fakeProactiveRequest) ResourceType() string {
	return r.resourceType
}

// fakeProactiveRoute 仅记录 Abort 与 Continue 调用结果。
type fakeProactiveRoute struct {
	// Route 嵌入接口用于满足 playwright.Route 类型约束。
	playwright.Route
	// req 保存当前路由关联的假请求。
	req playwright.Request
	// aborted 记录是否调用了 Abort。
	aborted bool
	// continued 记录是否调用了 Continue。
	continued bool
}

// Request 返回路由关联的假请求。
func (r *fakeProactiveRoute) Request() playwright.Request {
	return r.req
}

// Abort 标记该路由请求被中止。
func (r *fakeProactiveRoute) Abort(...string) error {
	r.aborted = true
	return nil
}

// Continue 标记该路由请求被放行。
func (r *fakeProactiveRoute) Continue(...playwright.RouteContinueOptions) error {
	r.continued = true
	return nil
}

// TestProactiveObserverFoundChInstantWake 验证 setChatID 会即时唤醒确认轮询且重复写入幂等。
func TestProactiveObserverFoundChInstantWake(t *testing.T) {
	// state 是带即时唤醒通道的观察状态容器。
	state := newProactiveObserverStateForTarget("item-1", "seller-1")
	// ctx、cancel 限定测试等待上限为 2 秒。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// started 记录轮询启动时刻。
	started := time.Now()
	go func() {
		time.Sleep(25 * time.Millisecond)
		state.setChatID("cid-fast", "ws")
		// 重复调用不得 panic 或覆盖首次命中来源。
		state.setChatID("cid-second", "http")
	}()
	// chatID、source、err 保存轮询返回的命中结果。
	chatID, source, err := pollForProactiveChatIDWithSource(ctx, nil, state)
	if err != nil {
		t.Fatalf("轮询返回意外错误: %v", err)
	}
	if chatID != "cid-fast" || source != "ws" {
		t.Fatalf("命中结果不符: chatID=%q source=%q", chatID, source)
	}
	// elapsed 验证命中后无需等待完整的 300ms 轮询周期。
	elapsed := time.Since(started)
	if elapsed >= 200*time.Millisecond {
		t.Fatalf("foundCh 未能即时唤醒轮询: elapsed=%v", elapsed)
	}
}

// TestProactiveObserverChatIDPrecedesDOMCheck 验证已有内存命中结果时直接返回，不触发额外页面访问。
func TestProactiveObserverChatIDPrecedesDOMCheck(t *testing.T) {
	// state 预先写入来自 HTTP 的会话标识。
	state := newProactiveObserverState()
	state.setChatID("cid-ready", "http")
	// chatID、source、err 验证无需任何有效页面对象即可立即返回。
	chatID, source, err := pollForProactiveChatIDWithSource(context.Background(), nil, state)
	if err != nil {
		t.Fatalf("预命中场景返回错误: %v", err)
	}
	if chatID != "cid-ready" || source != "http" {
		t.Fatalf("预命中返回值异常: chatID=%q source=%q", chatID, source)
	}
}

// TestAbortProactiveNonEssentialResource 验证仅中止 media 与 font 资源，保留业务与风控相关资源。
func TestAbortProactiveNonEssentialResource(t *testing.T) {
	// cases 定义各资源类型与其期望的中止/放行行为。
	cases := []struct {
		// resType 是 Playwright 资源类型名称。
		resType string
		// wantAbort 表示是否期望调用 Abort。
		wantAbort bool
	}{
		{resType: "media", wantAbort: true},
		{resType: "font", wantAbort: true},
		{resType: "document", wantAbort: false},
		{resType: "script", wantAbort: false},
		{resType: "stylesheet", wantAbort: false},
		{resType: "image", wantAbort: false},
		{resType: "xhr", wantAbort: false},
		{resType: "fetch", wantAbort: false},
		{resType: "websocket", wantAbort: false},
	}
	// tc 是当前遍历的资源类型测试用例。
	for _, tc := range cases {
		// route 是当前用例的假路由对象。
		route := &fakeProactiveRoute{req: &fakeProactiveRequest{resourceType: tc.resType}}
		abortProactiveNonEssentialResource(route)
		if route.aborted != tc.wantAbort || route.continued == tc.wantAbort {
			t.Fatalf("资源类型 %q 策略不符: aborted=%v continued=%v", tc.resType, route.aborted, route.continued)
		}
	}
}

// TestProactiveBrowserLifecycleReuseAndIdleClose 验证共享浏览器代数防误关、忙碌跳过回收、空闲回收与幂等关闭。
func TestProactiveBrowserLifecycleReuseAndIdleClose(t *testing.T) {
	// manager 是仅用于验证内存态生命周期与锁协作的管理器实例。
	manager := NewManager(nil)
	// first 是第一代已连接的模拟浏览器进程。
	first := &fakeProactiveBrowser{}
	first.connected.Store(true)
	// second 是第二代已连接的模拟浏览器进程。
	second := &fakeProactiveBrowser{}
	second.connected.Store(true)

	manager.proactiveBrowserMu.Lock()
	manager.proactiveBrowser = first
	manager.proactiveBrowserGen = 1
	manager.proactiveBrowserMu.Unlock()

	// 持有 proactiveMu 模拟活跃会话期间，空闲定时器到期应跳过回收。
	manager.proactiveMu.Lock()
	manager.scheduleProactiveBrowserIdleCloseAfter(first, 1, 20*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	if first.closeCount.Load() != 0 {
		manager.proactiveMu.Unlock()
		t.Fatalf("活跃会话期间误关闭了共享浏览器: closeCount=%d", first.closeCount.Load())
	}
	manager.proactiveMu.Unlock()

	// 旧代数销毁请求不得关闭已替换的新实例。
	manager.proactiveBrowserMu.Lock()
	manager.proactiveBrowser = second
	manager.proactiveBrowserGen = 2
	manager.proactiveBrowserMu.Unlock()
	// err 检查旧代数销毁操作不应返回错误。
	if err := manager.discardProactiveBrowser(first, 1); err != nil {
		t.Fatalf("discard 旧代数返回错误: %v", err)
	}
	if second.closeCount.Load() != 0 {
		t.Fatalf("旧代数误关闭了新浏览器实例: closeCount=%d", second.closeCount.Load())
	}

	// 空闲且无活跃会话时，定时器到期应关闭当前代数实例。
	manager.scheduleProactiveBrowserIdleCloseAfter(second, 2, 20*time.Millisecond)
	// deadline 是等待异步空闲回收完成的上限时间。
	deadline := time.Now().Add(time.Second)
	for second.closeCount.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if second.closeCount.Load() != 1 {
		t.Fatalf("空闲回收未关闭浏览器实例: closeCount=%d", second.closeCount.Load())
	}

	// closeProactiveBrowser 重复调用必须幂等且不重复关闭已回收实例。
	manager.closeProactiveBrowser()
	manager.closeProactiveBrowser()
	if second.closeCount.Load() != 1 {
		t.Fatalf("closeProactiveBrowser 重复关闭了实例: closeCount=%d", second.closeCount.Load())
	}

	// 未断开实例在 acquireProactiveBrowser 中应直接命中复用，不触发启动。
	third := &fakeProactiveBrowser{}
	third.connected.Store(true)
	manager.proactiveBrowserMu.Lock()
	manager.proactiveBrowser = third
	manager.proactiveBrowserGen = 3
	manager.proactiveBrowserMu.Unlock()
	// got、gotGen、reused、err 保存复用获取结果。
	got, gotGen, reused, err := manager.acquireProactiveBrowser(context.Background())
	if err != nil || !reused || got != third || gotGen != 3 {
		t.Fatalf("未复用已连接的共享浏览器: err=%v reused=%v gen=%d", err, reused, gotGen)
	}
	manager.closeProactiveBrowser()
	if third.closeCount.Load() != 1 {
		t.Fatalf("Manager 关闭未回收复用浏览器: closeCount=%d", third.closeCount.Load())
	}
}

// TestExtractProactiveChatIDFromFrameInfoReuse 验证复用已解码帧结构提取的结果与原入口完全一致。
func TestExtractProactiveChatIDFromFrameInfoReuse(t *testing.T) {
	// raw 是模拟的创建单聊成功回包帧。
	raw := []byte(`{"code":200,"headers":{"mid":"m-1"},"body":{"cid":"987654321012345678@goofish"}}`)
	// info、ok 执行一次顶层 JSON 解码。
	info, ok := parseProactiveWSFrame(raw)
	if !ok {
		t.Fatal("parseProactiveWSFrame 应成功解析测试帧")
	}
	// reusedResult 是复用帧结构提取出的会话 ID。
	reusedResult := extractProactiveChatIDFromFrameInfo(info, "/r/SingleChatConversation/create", "item-1", "seller-1", false)
	// directResult 是原入口提取出的会话 ID。
	directResult := ExtractProactiveChatIDFromWSFrame(raw, "/r/SingleChatConversation/create", "item-1", "seller-1", false)
	if reusedResult != "987654321012345678" || reusedResult != directResult {
		t.Fatalf("复用解码结果不一致: reused=%q direct=%q", reusedResult, directResult)
	}
}
