package browser

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mxschmitt/playwright-go"

	"xianyu-go/internal/xianyu/cookierefresh"
)

const (
	// defaultProactiveSessionTimeout 是内置浏览器打开商品页并等待会话建立的默认总超时（40 秒）。
	defaultProactiveSessionTimeout = 40 * time.Second
	// proactivePollInterval 是点击「聊一聊」后轮询检查页面跳转、接口响应与风控弹窗的间隔。
	proactivePollInterval = 300 * time.Millisecond
	// proactiveClickTimeout 是查找并点击「聊一聊」按钮的上限超时。
	proactiveClickTimeout = 8 * time.Second
	// proactiveBrowserIdleTTL 是共享临时 Chromium 进程在无主动开聊请求后的闲置回收时间。
	proactiveBrowserIdleTTL = 3 * time.Minute
	// proactiveDOMCheckEveryRounds 控制确认轮询中跨进程 DOM 风控/登录弹窗检测的节流周期（轮数）。
	proactiveDOMCheckEveryRounds = 3
	// maxProactivePayloadBytes 限制单条监听到的聊天接口响应体解析字节数，避免大响应拖慢事件回调。
	maxProactivePayloadBytes = 256 * 1024
	// maxProactiveJSONDepth 限制递归搜索 JSON 中 chat_id 字段的最大深度。
	maxProactiveJSONDepth = 8
	// goofishItemURLTemplate 是闲鱼网页版商品详情页 URL 模板。
	goofishItemURLTemplate = "https://www.goofish.com/item?id=%s"
)

var (
	// ErrProactiveAuthExpired 表示打开商品页或点击聊一聊时检测到登录失效、登录弹窗或扫码页。
	ErrProactiveAuthExpired = errors.New("浏览器主动开聊检测到登录失效")
	// ErrProactiveRiskBlocked 表示打开商品页或点击聊一聊时检测到安全验证、人脸核验或风控拦截页。
	ErrProactiveRiskBlocked = errors.New("浏览器主动开聊检测到风控拦截")
	// proactiveChatIDPathRe 从聊天页 URL 路径或 hash 路由中提取会话标识。
	proactiveChatIDPathRe = regexp.MustCompile(`/(?:im|chat|session|conversation)/(?:detail/|chat/|index/)?([A-Za-z0-9_-]{6,})`)
	// proactiveSafeItemIDRe 限制商品 ID 仅允许常见标识符字符，避免异常字符拼接进 URL。
	proactiveSafeItemIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	// proactiveChatIDKeys 是 URL 查询参数或 JSON 响应中常见的会话 ID 字段名。
	proactiveChatIDKeys = []string{"sessionId", "session_id", "chatId", "chat_id", "conversationId", "conversation_id", "cid"}
)

// ProactiveSessionRequest 承载单次内置浏览器主动开聊的输入与凭据快照。
// 调用方与实现方均禁止将该结构中的 Cookie 字段写入日志或错误文本。
type ProactiveSessionRequest struct {
	// ItemID 是目标闲鱼商品标识。
	ItemID string
	// SellerID 是可选的目标卖家用户标识，用于 WebSocket 多会话帧精准匹配。
	SellerID string
	// CookieHeader 是数据库中该账号当前有效的扁平 Cookie 字符串。
	CookieHeader string
	// CookieSnapshot 是加密 metadata 中可选的权威浏览器 Cookie 快照（保留 .goofish.com/.taobao.com 等域）。
	CookieSnapshot []cookierefresh.BrowserCookie
	// Timeout 是本次破冰操作的超时预算；非正数时使用环境配置。
	Timeout time.Duration
}

// CreateProactiveChatSession 使用临时隔离的 BrowserContext 注入账号 Cookie，打开商品页并点击「聊一聊」提取 chat_id。
// 该方法纳入 Manager 生命周期管理，通过 proactiveMu 串行执行，并在退出时无条件释放页面、上下文和浏览器。
func (m *Manager) CreateProactiveChatSession(ctx context.Context, req ProactiveSessionRequest) (chatID string, err error) {
	if m == nil {
		return "", errors.New("浏览器管理器未初始化")
	}
	// itemID 是校验后的目标商品标识。
	itemID := strings.TrimSpace(req.ItemID)
	if !proactiveSafeItemIDRe.MatchString(itemID) {
		return "", errors.New("商品标识缺失或包含非法字符")
	}
	// cookies 是待注入临时上下文的非空浏览器 Cookie 切片。
	cookies := BuildProactiveCookies(req.CookieHeader, req.CookieSnapshot)
	if len(cookies) == 0 {
		return "", fmt.Errorf("%w: 账号缺少有效 Cookie", ErrProactiveAuthExpired)
	}
	// timeout 受上游请求的更短期限约束。
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = ProactiveTimeout()
	}
	// opCtx、cancel 将请求取消与操作超时统一收敛到单次生命周期。
	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// trace 只在当前请求协程推进，退出时保留最后工作阶段。
	trace := &proactiveTrace{logger: m.ProactiveLogger(), started: time.Now()}
	trace.enter(opCtx, "manager_wait")
	// 统一脱敏驱动错误，清理不改变最后工作阶段。
	defer func() { err = trace.finish(opCtx, err) }()
	// beginErr 在 Manager 已关闭或 Context 已取消时拒绝启动新浏览器任务。
	if beginErr := m.beginOperation(opCtx); beginErr != nil {
		return "", beginErr
	}
	defer m.endOperation()
	// 通过全局互斥锁串行化临时浏览器破冰操作，避免并发抢占本机 Chromium 资源。
	trace.enter(opCtx, "browser_lock")
	m.proactiveMu.Lock()
	defer m.proactiveMu.Unlock()
	// ctxErr 复核排队等锁期间调用方是否已取消或超时。
	if ctxErr := opCtx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	trace.enter(opCtx, "playwright_init")
	// initErr 复用主服务已初始化的 Playwright 实例；若尚未就绪则按需串行启动。
	if initErr := m.initContext(opCtx); initErr != nil {
		return "", initErr
	}
	trace.event(opCtx, "playwright_ready", "ok")
	return m.runIsolatedProactiveSession(opCtx, itemID, NormalizeGoofishID(req.SellerID), cookies, trace)
}

// BuildProactiveCookies 将权威 Cookie 快照或扁平 Cookie 字符串转换为待注入临时 BrowserContext 的 Playwright Cookie 列表。
// 存在非空快照时保留原始域（如 .goofish.com、.taobao.com）和属性；否则按扁平 Cookie 注入 .goofish.com。
func BuildProactiveCookies(cookieHeader string, snapshot []cookierefresh.BrowserCookie) []playwright.OptionalCookie {
	if len(snapshot) > 0 {
		// preserved 是经过归一化去重后的完整快照 Cookie。
		preserved := cookierefresh.NormalizeSnapshot(snapshot)
		// filtered 剔除空名条目后保留各原始域（含 .goofish.com 与 .taobao.com）。
		filtered := make([]playwright.OptionalCookie, 0, len(preserved))
		// item 是当前转换后的 Playwright Cookie 条目。
		for _, item := range snapshotToOptionalCookies(preserved) {
			if strings.TrimSpace(item.Name) == "" {
				continue
			}
			filtered = append(filtered, item)
		}
		if len(filtered) > 0 {
			return filtered
		}
	}
	return parseCookieStrToPlaywright(cookieHeader)
}

// runIsolatedProactiveSession 复用共享无头 Chromium 进程（闲置自动回收），但在隔离临时 BrowserContext 中完成商品页打开、风控检测与 chat_id 提取。
func (m *Manager) runIsolatedProactiveSession(ctx context.Context, itemID, sellerID string, cookies []playwright.OptionalCookie, trace *proactiveTrace) (string, error) {
	trace.enter(ctx, "chromium_launch")
	// b、gen、reused、launchErr 获取已连接的共享临时 Chromium 或启动新实例。
	b, gen, reused, launchErr := m.acquireProactiveBrowser(ctx)
	if launchErr != nil {
		return "", fmt.Errorf("启动临时浏览器失败: %w", launchErr)
	}
	if reused {
		trace.event(ctx, "chromium_reused", "ok")
	}
	// shouldDiscard 标记本次会话是否因上下文创建失败需要立即销毁浏览器进程。
	shouldDiscard := false
	// 退出时：上下文创建失败则立即销毁进程，否则重新调度闲置回收定时器。
	defer func() {
		if shouldDiscard {
			trace.cleanup(ctx, "browser_close", func() error { return m.discardProactiveBrowser(b, gen) })
			return
		}
		m.scheduleProactiveBrowserIdleCloseAfter(b, gen, proactiveBrowserIdleTTL)
	}()
	trace.enter(ctx, "context_create")
	// contextOpts 沿用当前进程实测的浏览器指纹、语言和时区，避免暴露额外异常特征。
	contextOpts := playwright.BrowserNewContextOptions{
		Viewport:   &playwright.Size{Width: 1440, Height: 900},
		Locale:     playwright.String(defaultLang),
		TimezoneId: playwright.String(defaultTZ),
	}
	// ua 保存当前进程实测并已去掉 HeadlessChrome 标记的浏览器 UA。
	if ua := m.headlessUserAgent(); ua != nil {
		contextOpts.UserAgent = ua
	}
	// bctx、ctxErr 创建与任何持久化目录和账号池隔离的临时上下文。
	bctx, ctxErr := b.NewContext(contextOpts)
	if ctxErr != nil {
		shouldDiscard = true
		return "", fmt.Errorf("创建临时浏览器上下文失败: %w", ctxErr)
	}
	// 临时上下文拥有所有弹窗，关闭结果独立记录。
	defer trace.cleanup(ctx, "context_close", func() error { return bctx.Close() })
	// routeErr 在临时上下文上中止音视频与字体等非必要静态资源以加快商品页加载；失败不阻断主流程。
	if routeErr := bctx.Route("**/*", abortProactiveNonEssentialResource); routeErr != nil {
		trace.logger.DebugContext(ctx, "主动开聊注册静态资源拦截失败", "stage", "context_create", "result", "ignored")
	}
	trace.enter(ctx, "credential_apply")
	// addErr 将数据库中的账号 Cookie 注入隔离上下文（不写任何日志）。
	if addErr := bctx.AddCookies(cookies); addErr != nil {
		return "", fmt.Errorf("注入账号 Cookie 失败: %w", addErr)
	}
	// state 保存事件回调与轮询主循环共享的新开页面、目标过滤条件和接口提取结果。
	state := newProactiveObserverStateForTarget(itemID, sellerID)
	bctx.OnPage(state.addPage)
	bctx.OnResponse(state.observeResponse)
	trace.enter(ctx, "page_create")
	// page、pageErr 打开临时商品详情标签页。
	page, pageErr := bctx.NewPage()
	if pageErr != nil {
		return "", fmt.Errorf("创建临时页面失败: %w", pageErr)
	}
	state.addPage(page)
	// 优先释放主页面，避免关闭期间继续操作。
	defer trace.cleanup(ctx, "page_close", func() error { return page.Close() })
	return driveProactiveItemPage(ctx, page, itemID, state, trace)
}

// acquireProactiveBrowser 在持有 proactiveMu 的前提下复用已连接的共享临时 Chromium 进程，断开时重建。
func (m *Manager) acquireProactiveBrowser(ctx context.Context) (playwright.Browser, uint64, bool, error) {
	m.proactiveBrowserMu.Lock()
	if m.proactiveIdleTimer != nil {
		m.proactiveIdleTimer.Stop()
		m.proactiveIdleTimer = nil
	}
	// existing、gen 读取当前缓存实例与代数。
	existing, gen := m.proactiveBrowser, m.proactiveBrowserGen
	m.proactiveBrowserMu.Unlock()
	if existing != nil && existing.IsConnected() {
		return existing, gen, true, nil
	}
	if existing != nil {
		// 旧实例已断开连接，在锁外静默释放残余句柄。
		_ = existing.Close()
	}
	// launched、launchErr 启动新的共享无头 Chromium 进程。
	launched, launchErr := m.pw.Chromium.Launch(playwright.BrowserTypeLaunchOptions{
		Timeout:        playwright.Float(min(10000, proactiveRemainingMS(ctx))),
		Headless:       playwright.Bool(true),
		Args:           chromiumLaunchArgs(),
		ExecutablePath: chromiumExecutablePath(),
	})
	if launchErr != nil {
		m.proactiveBrowserMu.Lock()
		if m.proactiveBrowser == existing && m.proactiveBrowserGen == gen {
			m.proactiveBrowser = nil
		}
		m.proactiveBrowserMu.Unlock()
		return nil, 0, false, launchErr
	}
	m.proactiveBrowserMu.Lock()
	m.proactiveBrowserGen++
	// newGen 是本次新发布浏览器实例的唯一代数。
	newGen := m.proactiveBrowserGen
	m.proactiveBrowser = launched
	m.proactiveBrowserMu.Unlock()
	return launched, newGen, false, nil
}

// discardProactiveBrowser 仅当目标实例仍为当前代数时清空引用并在锁外关闭。
func (m *Manager) discardProactiveBrowser(target playwright.Browser, gen uint64) error {
	if m == nil || target == nil {
		return nil
	}
	m.proactiveBrowserMu.Lock()
	// matched 确认当前缓存未被替换为更新的浏览器实例。
	matched := m.proactiveBrowser == target && m.proactiveBrowserGen == gen
	if matched {
		if m.proactiveIdleTimer != nil {
			m.proactiveIdleTimer.Stop()
			m.proactiveIdleTimer = nil
		}
		m.proactiveBrowser = nil
	}
	m.proactiveBrowserMu.Unlock()
	if !matched {
		return nil
	}
	return target.Close()
}

// scheduleProactiveBrowserIdleCloseAfter 安排在 ttl 后尝试回收空闲的共享临时 Chromium 实例。
// 回调若未能抢占 proactiveMu，说明存在进行中的主动开聊，本轮放弃回收由活跃请求退出时重新调度。
func (m *Manager) scheduleProactiveBrowserIdleCloseAfter(target playwright.Browser, gen uint64, ttl time.Duration) {
	if m == nil || target == nil || ttl <= 0 {
		return
	}
	m.proactiveBrowserMu.Lock()
	if m.proactiveBrowser != target || m.proactiveBrowserGen != gen {
		m.proactiveBrowserMu.Unlock()
		return
	}
	if m.proactiveIdleTimer != nil {
		m.proactiveIdleTimer.Stop()
	}
	// timer 在空闲到期时安全回收同代数实例；不与 proactiveMu 形成锁环。
	m.proactiveIdleTimer = time.AfterFunc(ttl, func() {
		if !m.proactiveMu.TryLock() {
			return
		}
		defer m.proactiveMu.Unlock()
		_ = m.discardProactiveBrowser(target, gen)
	})
	m.proactiveBrowserMu.Unlock()
}

// closeProactiveBrowser 在 Manager 关闭阶段无条件停止闲置定时器并关闭共享临时 Chromium 进程。
func (m *Manager) closeProactiveBrowser() {
	if m == nil {
		return
	}
	m.proactiveBrowserMu.Lock()
	// timer、browser 取出待释放句柄后立即清空共享字段，确保锁外释放且操作幂等。
	timer, browser := m.proactiveIdleTimer, m.proactiveBrowser
	m.proactiveIdleTimer = nil
	m.proactiveBrowser = nil
	m.proactiveBrowserGen++
	m.proactiveBrowserMu.Unlock()
	if timer != nil {
		timer.Stop()
	}
	if browser != nil {
		_ = browser.Close()
	}
}

// abortProactiveNonEssentialResource 在临时主动开聊上下文中中止音视频和字体等非必要静态资源。
// 保留 document/script/stylesheet/image/xhr/fetch/websocket，确保页面布局、按钮可见性与风控检测不受影响。
func abortProactiveNonEssentialResource(route playwright.Route) {
	if route == nil {
		return
	}
	// req 是当前被拦截的子资源请求。
	req := route.Request()
	if req != nil {
		// resType 是 Playwright 分类的资源类型。
		resType := req.ResourceType()
		if resType == "media" || resType == "font" {
			_ = route.Abort()
			return
		}
	}
	_ = route.Continue()
}

// proactiveObserverState 使用互斥锁保护 Playwright 回调写入的标签页列表和聊天接口提取的 chat_id。
type proactiveObserverState struct {
	// mu 保护 pages、observedChatID、observedSource、目标过滤条件及 LWP 诊断映射。
	mu sync.Mutex
	// targetItemID 是本次主动开聊的目标商品标识，用于多会话 WS 帧精准筛选。
	targetItemID string
	// targetSellerID 是归一化后的目标卖家用户标识，用于多会话 WS 帧精准筛选。
	targetSellerID string
	// pages 保存点击「聊一聊」后新打开的聊天标签页。
	pages []playwright.Page
	// observedChatID 保存从聊天接口 JSON 响应或 WS 帧中提取到的首个归一化 chat_id。
	observedChatID string
	// observedSource 记录命中 chat_id 的脱敏来源分类（http / ws）。
	observedSource string
	// foundCh 在首次写入 observedChatID 时关闭，用于即时唤醒确认轮询，消除固定轮询尾延迟。
	foundCh chan struct{}
	// lwpPaths 按首次出现顺序保存脱敏后的唯一 LWP 路径，仅用于超时诊断。
	lwpPaths []string
	// lwpSet 用于对 lwpPaths 做 O(1) 去重。
	lwpSet map[string]struct{}
	// pendingMids 记录已发出但尚未收到回包的 mid -> 原始 LWP 路径映射（内存内有界保存）。
	pendingMids map[string]string
	// connections、received、sent 由本次上下文的事件回调原子累计，随上下文关闭停止，不保留帧。
	connections, received, sent atomic.Uint64
}

// newProactiveObserverState 构造空的回调观察状态容器。
func newProactiveObserverState() *proactiveObserverState {
	return &proactiveObserverState{
		foundCh: make(chan struct{}),
	}
}

// newProactiveObserverStateForTarget 构造绑定目标商品与卖家标识的观察状态容器。
func newProactiveObserverStateForTarget(itemID, sellerID string) *proactiveObserverState {
	return &proactiveObserverState{
		targetItemID:   strings.TrimSpace(itemID),
		targetSellerID: NormalizeGoofishID(sellerID),
		foundCh:        make(chan struct{}),
	}
}

// addPage 对上下文和弹窗报告的同一页面 p 只订阅一次，注册回调时不持锁。
func (s *proactiveObserverState) addPage(p playwright.Page) {
	if s == nil || p == nil {
		return
	}
	s.mu.Lock()
	if slices.Contains(s.pages, p) {
		s.mu.Unlock()
		return
	}
	s.pages = append(s.pages, p)
	s.mu.Unlock()
	p.OnWebSocket(s.countSocket)
	p.OnPopup(s.addPage)
}

// snapshotPages 返回按新开优先排列的候选页面快照，包括主商品页。
func (s *proactiveObserverState) snapshotPages(mainPage playwright.Page) []playwright.Page {
	s.mu.Lock()
	// out 按新标签页优先的顺序收集全部待检页面。
	out := make([]playwright.Page, 0, len(s.pages)+1)
	// p 是已登记页面，主页面统一在末尾追加。
	for _, p := range s.pages {
		if p != mainPage {
			out = append(out, p)
		}
	}
	s.mu.Unlock()
	if mainPage != nil {
		out = append(out, mainPage)
	}
	return out
}

// chatID 返回已从聊天接口响应或 WS 帧中观察到的归一化 chat_id。
func (s *proactiveObserverState) chatID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.observedChatID
}

// chatIDWithSource 返回已观察到的归一化 chat_id 及脱敏命中来源（http / ws）。
func (s *proactiveObserverState) chatIDWithSource() (string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.observedChatID, s.observedSource
}

// setChatID 仅在尚未命中有效会话时原子写入 chatID 与脱敏来源 source，并关闭 foundCh 即时唤醒轮询。
func (s *proactiveObserverState) setChatID(chatID, source string) {
	if s == nil || chatID == "" {
		return
	}
	s.mu.Lock()
	if s.observedChatID == "" {
		s.observedChatID = chatID
		s.observedSource = source
		if s.foundCh != nil {
			close(s.foundCh)
		}
	}
	s.mu.Unlock()
}

// observeResponse 在不阻塞页面加载的前提下，从聊天接口 JSON 响应中提取真实 chat_id（绝不记录响应体）。
func (s *proactiveObserverState) observeResponse(resp playwright.Response) {
	if s == nil || resp == nil || s.chatID() != "" {
		return
	}
	// respURL 是当前响应地址；仅关注可能返回会话标识的聊天/IM 接口。
	if !isProactiveChatResponseURL(resp.URL()) {
		return
	}
	// contentType 排除图片、脚本、样式等非 JSON 静态资源。
	contentType := strings.ToLower(resp.Headers()["content-type"])
	if contentType != "" && !strings.Contains(contentType, "json") && !strings.Contains(contentType, "text/plain") {
		return
	}
	go func() {
		// 读取响应体前再次检查是否已通过 WS/URL 命中会话，避免无效 IO 与 JSON 解析。
		if s.chatID() != "" {
			return
		}
		// body、bodyErr 读取响应字节；忽略重定向或页面关闭导致的瞬时读取失败。
		body, bodyErr := resp.Body()
		if bodyErr != nil || len(body) == 0 || len(body) > maxProactivePayloadBytes {
			return
		}
		// extracted 是从 JSON 响应中提取并去掉 @goofish 后缀后的会话 ID。
		extracted := ExtractChatIDFromPayload(body)
		if extracted == "" {
			return
		}
		s.setChatID(extracted, "http")
	}()
}

// driveProactiveItemPage 打开商品页、拦截登录或风控状态、点击「聊一聊」并轮询等待真实 chat_id。
func driveProactiveItemPage(ctx context.Context, page playwright.Page, itemID string, state *proactiveObserverState, trace *proactiveTrace) (string, error) {
	trace.enter(ctx, "page_loading")
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	// targetURL 是待打开的闲鱼商品详情页地址。
	targetURL := fmt.Sprintf(goofishItemURLTemplate, url.QueryEscape(itemID))
	// gotoErr 保存导航到商品详情页的错误。
	if _, gotoErr := page.Goto(targetURL, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateDomcontentloaded,
		Timeout:   playwright.Float(min(12000, proactiveRemainingMS(ctx))),
	}); gotoErr != nil {
		return "", fmt.Errorf("打开商品详情页失败: %w", gotoErr)
	}
	// preErr 在点击前检查是否已重定向或弹出登录框、安全验证页。
	trace.enter(ctx, "pre_click_check")
	// preErr 优先终止已要求验证的页面。
	if preErr := inspectProactivePage(page); preErr != nil {
		return "", preErr
	}
	trace.enter(ctx, "button_lookup")
	// chatButton 不回退到可能触发购买的入口。
	chatButton := proactiveChatButton(page)
	// clickTimeoutMS 是按钮点击超时，不超过剩余预算与单步上限。
	clickTimeoutMS := proactiveRemainingMS(ctx)
	// maxClickMS 是单次按钮查找点击的最大毫秒数。
	maxClickMS := float64(proactiveClickTimeout / time.Millisecond)
	if clickTimeoutMS > maxClickMS {
		clickTimeoutMS = maxClickMS
	}
	// clickErr 保存点击入口按钮时的失败原因；失败后复核是否被登录或风控弹窗遮挡。
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	trace.enter(ctx, "click")
	// clickErr 由外层统一分类，不能回显驱动跟踪信息。
	if clickErr := chatButton.Click(playwright.LocatorClickOptions{Timeout: playwright.Float(clickTimeoutMS)}); clickErr != nil {
		// afterClickErr 优先返回登录失效或风控拦截语义，以便主服务触发账号熔断。
		if afterClickErr := inspectProactivePage(page); afterClickErr != nil {
			return "", afterClickErr
		}
		return "", fmt.Errorf("未找到或无法点击「聊一聊」入口: %w", clickErr)
	}
	trace.enter(ctx, "session_confirmation")
	// waitCtx、cancel 将轮询限制在剩余预算与二十秒中较短者。
	waitCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// chatID、source、waitErr 保持原有确认结果，成功记录命中来源，超时输出脱敏快照。
	chatID, source, waitErr := pollForProactiveChatIDWithSource(waitCtx, page, state)
	if waitErr == nil && source != "" {
		// deadline 用于记录剩余预算，不记录会话标识或目标信息。
		deadline, _ := ctx.Deadline()
		trace.logger.InfoContext(ctx, "主动开聊已提取会话", "stage", "session_confirmation", "result", "ok", "source", source, "elapsed_ms", time.Since(trace.started).Milliseconds(), "remaining_ms", max(0, time.Until(deadline).Milliseconds()), "ws_connections", state.connections.Load(), "ws_received", state.received.Load(), "ws_sent", state.sent.Load(), "ws_lwp_paths", strings.Join(state.lwpPathsSnapshot(), ","))
	}
	if errors.Is(waitErr, context.DeadlineExceeded) {
		state.logConfirmationTimeout(ctx, trace, page)
	}
	return chatID, waitErr
}

// pollForProactiveChatIDWithSource 在总超时预算内轮询页面地址、HTTP 与 WS 观察结果并返回脱敏命中来源。
// 优先返回内存观察结果并通过 foundCh 即时唤醒；URL 分类每轮执行，跨进程 DOM 弹窗检测按周期与页面变化节流。
func pollForProactiveChatIDWithSource(ctx context.Context, mainPage playwright.Page, state *proactiveObserverState) (string, string, error) {
	// ticker 控制兜底轮询频率，避免忙等待占用 CPU。
	ticker := time.NewTicker(proactivePollInterval)
	defer ticker.Stop()
	// foundCh 为 nil 时永不触发，兼容零值观察状态容器。
	var foundCh <-chan struct{}
	if state != nil {
		foundCh = state.foundCh
	}
	// round 记录当前轮询序号。
	round := 0
	// lastPageCount 记录上轮页面数，新标签页出现时立即触发一次 DOM 检查。
	lastPageCount := -1
	for {
		// apiChatID、source 优先读取内存里的 HTTP/WS 命中结果，避免命中后仍做无效跨进程 IPC。
		if apiChatID, source := state.chatIDWithSource(); apiChatID != "" {
			return apiChatID, source, nil
		}
		// pages 是本轮需要检查的候选页面（新标签页优先）。
		pages := state.snapshotPages(mainPage)
		// checkDOM 仅在首轮、页面数变化或每隔数轮时做跨进程 IsVisible 查询。
		checkDOM := round%proactiveDOMCheckEveryRounds == 0 || len(pages) != lastPageCount
		lastPageCount = len(pages)
		// candidate 是当前检查的标签页。
		for _, candidate := range pages {
			// pageURL 只读一次页面地址，避免在同一轮重复 IPC。
			pageURL := candidate.URL()
			// urlErr 快速按地址特征判定登录页或风控页（无 DOM IPC 开销）。
			if urlErr := ClassifyProactivePageURL(pageURL); urlErr != nil {
				return "", "", urlErr
			}
			if isProactiveOrderPageURL(pageURL) {
				return "", "", ErrProactiveOrderPage
			}
			// urlChatID 是从页面地址查询参数、路径或 hash 路由提取出的会话 ID。
			if urlChatID := ExtractChatIDFromURL(pageURL); urlChatID != "" {
				return urlChatID, "url", nil
			}
			if checkDOM {
				// checkErr 一旦命中登录框、扫码、人脸验证或风控拦截立即中止，不自动重试。
				if checkErr := inspectProactivePageDOM(candidate); checkErr != nil {
					return "", "", checkErr
				}
			}
		}
		// 复核本轮页面检查期间异步到达的 HTTP/WS 命中结果。
		if apiChatID, source := state.chatIDWithSource(); apiChatID != "" {
			return apiChatID, source, nil
		}
		round++
		select {
		case <-ctx.Done():
			return "", "", fmt.Errorf("等待闲鱼会话建立超时: %w", ctx.Err())
		case <-foundCh:
			// foundCh 关闭后立即回到循环顶部返回已提取的 chat_id 与来源。
		case <-ticker.C:
		}
	}
}

// inspectProactivePage 检测页面 URL 和可见拦截元素，遇到登录失效或风控验证立即返回对应哨兵错误。
func inspectProactivePage(page playwright.Page) error {
	if page == nil {
		return nil
	}
	// urlErr 快速按地址特征判定登录页或风控页。
	if urlErr := ClassifyProactivePageURL(page.URL()); urlErr != nil {
		return urlErr
	}
	return inspectProactivePageDOM(page)
}

// inspectProactivePageDOM 仅检测页面中可见的安全验证、人脸核验或登录弹窗元素。
func inspectProactivePageDOM(page playwright.Page) error {
	if page == nil {
		return nil
	}
	// riskVisible 判断是否出现滑块、安全验证或人脸核验弹窗。
	riskVisible, riskErr := page.Locator(`#nc_1_n1z, .baxia-dialog, iframe[src*="punish"], iframe[src*="captcha"], text=安全验证, text=人脸验证, text=滑动验证`).First().IsVisible()
	if riskErr == nil && riskVisible {
		return fmt.Errorf("%w: 页面出现安全验证或人脸核验弹窗", ErrProactiveRiskBlocked)
	}
	// authVisible 判断是否出现登录框、二维码登录容器或登录引导弹窗。
	authVisible, authErr := page.Locator(`.login-dialog, iframe[src*="login.taobao"], iframe[src*="passport.goofish"], text=扫码登录, text=密码登录`).First().IsVisible()
	if authErr == nil && authVisible {
		return fmt.Errorf("%w: 页面出现登录框或扫码登录弹窗", ErrProactiveAuthExpired)
	}
	return nil
}

// ClassifyProactivePageURL 根据 URL 域名与路径特征识别登录失效或风控拦截页，不包含敏感参数。
func ClassifyProactivePageURL(rawURL string) error {
	// lower 是小写归一化后的待检测地址。
	lower := strings.ToLower(strings.TrimSpace(rawURL))
	if lower == "" {
		return nil
	}
	if strings.Contains(lower, "punish") || strings.Contains(lower, "captcha") || strings.Contains(lower, "sec.taobao.com") || strings.Contains(lower, "/deny") || strings.Contains(lower, "baxia") || (strings.Contains(lower, "face") && strings.Contains(lower, "verify")) {
		return fmt.Errorf("%w: 跳转风控拦截页", ErrProactiveRiskBlocked)
	}
	if strings.Contains(lower, "login.taobao.com") || strings.Contains(lower, "passport.goofish.com") || strings.Contains(lower, "/login") || strings.Contains(lower, "havana") {
		return fmt.Errorf("%w: 跳转登录页面", ErrProactiveAuthExpired)
	}
	return nil
}

// isProactiveChatResponseURL 过滤可能携带会话 ID 的聊天/IM 相关接口 URL。
func isProactiveChatResponseURL(rawURL string) bool {
	// lower 是小写归一化后的接口响应地址。
	lower := strings.ToLower(strings.TrimSpace(rawURL))
	if lower == "" {
		return false
	}
	return strings.Contains(lower, "goofish.com") &&
		(strings.Contains(lower, "chat") || strings.Contains(lower, "session") || strings.Contains(lower, "conversation") || strings.Contains(lower, "messagesend") || strings.Contains(lower, "/im"))
}

// ExtractChatIDFromURL 从聊天页 URL 查询参数、路径或 hash 路由提取并归一化 chat_id（去除 @goofish）。
func ExtractChatIDFromURL(rawURL string) string {
	// parsed、err 保存 URL 解析结果。
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	// query 是普通查询参数映射。
	query := parsed.Query()
	// key 是待匹配的常见会话参数名。
	for _, key := range proactiveChatIDKeys {
		// val 是当前参数对应的候选会话标识。
		if val := NormalizeGoofishID(query.Get(key)); isValidExtractedChatID(val) {
			return val
		}
	}
	// pathMatch 保存路径正则匹配结果。
	if pathMatch := proactiveChatIDPathRe.FindStringSubmatch(parsed.Path); len(pathMatch) >= 2 {
		// candidate 是从路径中提取并归一化后的会话 ID。
		if candidate := NormalizeGoofishID(pathMatch[1]); isValidExtractedChatID(candidate) {
			return candidate
		}
	}
	if parsed.Fragment != "" {
		// fragmentChatID 兼容 hash 路由（例如 #/chat?sessionId=xxx 或 #/im/chat/xxx）。
		if fragmentChatID := extractChatIDFromFragment(parsed.Fragment); fragmentChatID != "" {
			return fragmentChatID
		}
	}
	return ""
}

// extractChatIDFromFragment 从 URL fragment/hash 路由中提取 chat_id。
func extractChatIDFromFragment(fragment string) string {
	// fragPath、fragQuery 保存 hash 路由拆分后的路径和查询参数部分。
	fragPath, fragQuery, hasQuery := strings.Cut(fragment, "?")
	if hasQuery {
		// values、err 保存 hash 查询参数解析结果。
		if values, err := url.ParseQuery(fragQuery); err == nil {
			// key 是待匹配的常见会话参数名。
			for _, key := range proactiveChatIDKeys {
				// val 是从 hash 查询参数中提取并归一化后的会话 ID。
				if val := NormalizeGoofishID(values.Get(key)); isValidExtractedChatID(val) {
					return val
				}
			}
		}
	}
	// match 保存 hash 路径正则匹配结果。
	if match := proactiveChatIDPathRe.FindStringSubmatch(fragPath); len(match) >= 2 {
		// candidate 是从 hash 路径提取并归一化后的会话 ID。
		if candidate := NormalizeGoofishID(match[1]); isValidExtractedChatID(candidate) {
			return candidate
		}
	}
	return ""
}

// ExtractChatIDFromPayload 从聊天接口 JSON 响应中递归提取首个有效 chat_id，统一去掉 @goofish 后缀。
func ExtractChatIDFromPayload(raw []byte) string {
	if len(raw) == 0 || len(raw) > maxProactivePayloadBytes {
		return ""
	}
	// root 保存泛型 JSON 解码后的对象或数组（保留数字字面量精度）。
	var root any
	// err 保存 JSON 解码结果；非 JSON 响应直接忽略。
	if err := decodeJSONWithNumber(raw, &root); err != nil {
		return ""
	}
	return findChatIDInJSON(root, 0)
}

// findChatIDInJSON 在受限深度内递归查找常见会话 ID 字段。
func findChatIDInJSON(node any, depth int) string {
	if depth > maxProactiveJSONDepth || node == nil {
		return ""
	}
	// typed 是当前 JSON 节点按对象或数组断言后的具体类型。
	switch typed := node.(type) {
	case map[string]any:
		// direct 保存当前对象直接命中的归一化会话 ID。
		if direct := directChatIDFromMap(typed); direct != "" {
			return direct
		}
		// child 是当前 JSON 对象的子值。
		for _, child := range typed {
			// found 是子树中命中的会话 ID。
			if found := findChatIDInJSON(child, depth+1); found != "" {
				return found
			}
		}
	case []any:
		// item 是当前 JSON 数组元素。
		for _, item := range typed {
			// found 是数组元素中命中的会话 ID。
			if found := findChatIDInJSON(item, depth+1); found != "" {
				return found
			}
		}
	}
	return ""
}

// NormalizeGoofishID 去除平台会话或用户标识末尾的 @goofish 后缀（大小写不敏感）。
func NormalizeGoofishID(raw string) string {
	// trimmed 是去除首尾空白后的原始标识。
	trimmed := strings.TrimSpace(raw)
	// lower 是用于大小写不敏感后缀比较的小写副本。
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, "@goofish") {
		return strings.TrimSpace(trimmed[:len(trimmed)-len("@goofish")])
	}
	return trimmed
}

// isValidExtractedChatID 排除空值、过短占位字符串和明显非 ID 的路径片段。
func isValidExtractedChatID(value string) bool {
	if len(value) < 4 || len(value) > 128 {
		return false
	}
	// lower 用于拦截常见静态路由关键词。
	lower := strings.ToLower(value)
	if lower == "index" || lower == "detail" || lower == "login" || lower == "null" || lower == "undefined" {
		return false
	}
	return !strings.ContainsAny(value, " /?#")
}

// proactiveRemainingMS 计算距离上下文截止时间的剩余毫秒数。
func proactiveRemainingMS(ctx context.Context) float64 {
	// deadline、ok 保存当前操作的超时截止时间。
	deadline, ok := ctx.Deadline()
	if !ok {
		return float64(defaultProactiveSessionTimeout / time.Millisecond)
	}
	// remaining 是剩余可用时长。
	remaining := time.Until(deadline)
	// Playwright 将零解释成禁用超时，最后不足一毫秒也必须有界。
	return float64(max(1, remaining.Milliseconds()))
}
