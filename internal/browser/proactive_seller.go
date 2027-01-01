package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/mxschmitt/playwright-go"
)

var (
	// ErrProactiveOrderPage 表示点击「聊一聊」后跳转到了下单或确认购买页，必须立即中止并禁止空等。
	ErrProactiveOrderPage = errors.New("浏览器主动开聊意外进入下单页面")
	// proactiveSellerIDValueRe 限定提取的卖家平台 ID 仅为合法数字串。
	proactiveSellerIDValueRe = regexp.MustCompile(`^[0-9]{5,24}$`)
	// proactiveItemSellerIDKeys 是商品页响应或 URL 参数中常见的卖家用户标识字段名。
	proactiveItemSellerIDKeys = []string{"sellerId", "seller_id", "sellerUserId", "seller_user_id", "userId"}
	// proactiveSellerIDPatternRe 在内嵌脚本或 HTML 中兜底匹配带字段名的卖家数字 ID。
	proactiveSellerIDPatternRe = regexp.MustCompile(`"(?:sellerId|seller_id|sellerUserId|seller_user_id)"\s*:\s*"?([0-9]{5,24})"?`)
)

// isProactiveOrderPageURL 判断地址是否已进入下单、购买或确认订单路由，避免把非聊天页误判为等待超时。
func isProactiveOrderPageURL(rawURL string) bool {
	// parsed、err 仅在内存内解析地址路径，不输出原始 URL。
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	// path 是小写归一化后的路由路径。
	path := strings.ToLower(parsed.Path)
	// fragment 是小写归一化后的 hash 路由片段。
	fragment := strings.ToLower(parsed.Fragment)
	// checkTargets 覆盖标准路径与单页 hash 路由。
	for _, target := range []string{path, fragment} {
		if strings.Contains(target, "/create-order") ||
			strings.Contains(target, "/order/create") ||
			strings.Contains(target, "/order/confirm") ||
			strings.Contains(target, "/confirm-order") ||
			strings.Contains(target, "/buy/") ||
			target == "/buy" ||
			target == "/order" ||
			target == "/confirm" {
			return true
		}
	}
	return false
}

// ExtractSellerIDFromURL 从商品页或个人页 URL 查询参数中提取并校验卖家数字 ID。
func ExtractSellerIDFromURL(rawURL string) string {
	// parsed、err 保存 URL 解析结果。
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	// query 是 URL 查询参数映射。
	query := parsed.Query()
	// key 是待匹配的常见卖家参数名。
	for _, key := range proactiveItemSellerIDKeys {
		// candidate 是归一化后的候选卖家标识。
		if candidate := NormalizeGoofishID(query.Get(key)); proactiveSellerIDValueRe.MatchString(candidate) {
			return candidate
		}
	}
	return ""
}

// ExtractSellerIDFromJSON 在受限深度内从商品详情响应 JSON 中提取卖家数字 ID。
func ExtractSellerIDFromJSON(raw []byte) string {
	if len(raw) == 0 || len(raw) > maxProactivePayloadBytes {
		return ""
	}
	// decoded 保存 JSON 反序列化结果。
	var decoded any
	// err 接收 JSON 解析失败原因。
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return ""
	}
	return findSellerIDInJSON(decoded, 0)
}

// findSellerIDInJSON 递归查找已知卖家 ID 字段，命中合法数字串即返回。
func findSellerIDInJSON(node any, depth int) string {
	if depth > maxProactiveJSONDepth || node == nil {
		return ""
	}
	// typed 区分对象与数组分支。
	switch typed := node.(type) {
	case map[string]any:
		// key 是当前检查的卖家字段名。
		for _, key := range proactiveItemSellerIDKeys {
			// val、exists 读取当前对象上的候选值。
			val, exists := typed[key]
			if !exists || val == nil {
				continue
			}
			// candidate 统一处理字符串和数字形式 ID。
			candidate := normalizeSellerIDValue(val)
			if candidate != "" {
				return candidate
			}
		}
		// child 是当前对象的子值。
		for _, child := range typed {
			// found 是子树命中的合法卖家 ID。
			if found := findSellerIDInJSON(child, depth+1); found != "" {
				return found
			}
		}
	case []any:
		// elem 是当前数组元素。
		for _, elem := range typed {
			// found 是元素命中的合法卖家 ID。
			if found := findSellerIDInJSON(elem, depth+1); found != "" {
				return found
			}
		}
	}
	return ""
}

// normalizeSellerIDValue 将 JSON 字符串或数字值规范化为合法卖家数字 ID，否则返回空串。
func normalizeSellerIDValue(raw any) string {
	// candidate 按值类型转换为字符串后做归一化与正则校验。
	var candidate string
	// v 是断言后的原始 JSON 标量值。
	switch v := raw.(type) {
	case string:
		candidate = NormalizeGoofishID(v)
	case json.Number:
		candidate = strings.TrimSpace(v.String())
	case float64:
		if v <= 0 {
			return ""
		}
		candidate = fmt.Sprintf("%.0f", v)
	default:
		return ""
	}
	if !proactiveSellerIDValueRe.MatchString(candidate) {
		return ""
	}
	return candidate
}

// ExtractSellerIDFromHTML 从商品页内嵌脚本或主页链接文本中兜底提取卖家数字 ID。
func ExtractSellerIDFromHTML(htmlText string) string {
	if len(htmlText) == 0 {
		return ""
	}
	// match 是字段名匹配到的第一处合法卖家 ID。
	if match := proactiveSellerIDPatternRe.FindStringSubmatch(htmlText); len(match) >= 2 {
		return match[1]
	}
	return ""
}

// ExtractProactiveSellerID 在详情接口遇短暂限流时，复用隔离临时 BrowserContext 打开商品页并提取卖家 ID。
// 该方法不点击「聊一聊」、不发起下单，也不写入 Cookie、Token 或页面原文到日志。
func (m *Manager) ExtractProactiveSellerID(ctx context.Context, req ProactiveSessionRequest) (sellerID string, err error) {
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
	// timeout 受上游请求与默认配置预算的较短值约束。
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = ProactiveTimeout()
	}
	// opCtx、cancel 统一收敛单次卖家解析生命周期。
	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// trace 记录脱敏阶段日志。
	trace := &proactiveTrace{logger: m.ProactiveLogger(), started: time.Now()}
	trace.enter(opCtx, "seller_lookup_manager_wait")
	defer func() { err = trace.finish(opCtx, err) }()
	// beginErr 接收获取浏览器管理器操作槽位失败的错误。
	if beginErr := m.beginOperation(opCtx); beginErr != nil {
		return "", beginErr
	}
	defer m.endOperation()
	trace.enter(opCtx, "seller_lookup_lock")
	m.proactiveMu.Lock()
	defer m.proactiveMu.Unlock()
	// ctxErr 在加锁等待结束后确认操作预算尚未耗尽或取消。
	if ctxErr := opCtx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	trace.enter(opCtx, "seller_lookup_playwright_init")
	// initErr 接收 Playwright 运行时初始化失败的错误。
	if initErr := m.initContext(opCtx); initErr != nil {
		return "", initErr
	}
	return m.runIsolatedSellerLookup(opCtx, itemID, cookies, trace)
}

// runIsolatedSellerLookup 打开目标商品页，结合响应体、链接与页面脚本安全提取卖家数字 ID。
func (m *Manager) runIsolatedSellerLookup(ctx context.Context, itemID string, cookies []playwright.OptionalCookie, trace *proactiveTrace) (string, error) {
	trace.enter(ctx, "seller_lookup_chromium_launch")
	// b、gen、_, launchErr 复用共享无头 Chromium 进程。
	b, gen, _, launchErr := m.acquireProactiveBrowser(ctx)
	if launchErr != nil {
		return "", fmt.Errorf("启动临时浏览器失败: %w", launchErr)
	}
	// shouldDiscard 标记异常时是否直接销毁共享浏览器进程。
	shouldDiscard := false
	defer func() {
		if shouldDiscard {
			trace.cleanup(ctx, "browser_close", func() error { return m.discardProactiveBrowser(b, gen) })
			return
		}
		m.scheduleProactiveBrowserIdleCloseAfter(b, gen, proactiveBrowserIdleTTL)
	}()
	// contextOpts 沿用当前进程实测指纹参数。
	contextOpts := playwright.BrowserNewContextOptions{
		Viewport:   &playwright.Size{Width: 1440, Height: 900},
		Locale:     playwright.String(defaultLang),
		TimezoneId: playwright.String(defaultTZ),
	}
	// ua 是当前进程探测到的无头浏览器 User-Agent 指针。
	if ua := m.headlessUserAgent(); ua != nil {
		contextOpts.UserAgent = ua
	}
	// bctx、ctxErr 创建隔离临时上下文。
	bctx, ctxErr := b.NewContext(contextOpts)
	if ctxErr != nil {
		shouldDiscard = true
		return "", fmt.Errorf("创建临时浏览器上下文失败: %w", ctxErr)
	}
	defer trace.cleanup(ctx, "context_close", func() error { return bctx.Close() })
	// routeErr 接收注册非关键静态资源拦截规则时的可选错误。
	if routeErr := bctx.Route("**/*", abortProactiveNonEssentialResource); routeErr != nil {
		trace.logger.DebugContext(ctx, "浏览器解析卖家注册静态资源拦截失败", "stage", "seller_lookup_context", "result", "ignored")
	}
	// addErr 接收向临时上下文注入账号 Cookie 时的错误。
	if addErr := bctx.AddCookies(cookies); addErr != nil {
		return "", fmt.Errorf("注入账号 Cookie 失败: %w", addErr)
	}
	// foundSellerCh 在响应回调首次命中合法卖家 ID 时即时通知主流程。
	foundSellerCh := make(chan string, 1)
	bctx.OnResponse(func(resp playwright.Response) {
		if resp == nil {
			return
		}
		// lowerURL 用于仅解析可能含商品详情数据的接口响应。
		lowerURL := strings.ToLower(resp.URL())
		if !strings.Contains(lowerURL, "goofish.com") && !strings.Contains(lowerURL, "taobao.com") {
			return
		}
		if !strings.Contains(lowerURL, "detail") && !strings.Contains(lowerURL, "item") {
			return
		}
		// body、bodyErr 读取有界响应体。
		body, bodyErr := resp.Body()
		if bodyErr != nil || len(body) == 0 || len(body) > maxProactivePayloadBytes {
			return
		}
		// candidate 是从响应 JSON 中提取的合法卖家 ID。
		if candidate := ExtractSellerIDFromJSON(body); candidate != "" {
			select {
			case foundSellerCh <- candidate:
			default:
			}
		}
	})
	// page、pageErr 创建临时商品页。
	page, pageErr := bctx.NewPage()
	if pageErr != nil {
		return "", fmt.Errorf("创建临时页面失败: %w", pageErr)
	}
	defer trace.cleanup(ctx, "page_close", func() error { return page.Close() })
	trace.enter(ctx, "seller_lookup_goto")
	// targetURL 是待打开的商品详情页地址。
	targetURL := fmt.Sprintf(goofishItemURLTemplate, url.QueryEscape(itemID))
	// gotoErr 接收导航到目标商品详情页失败的错误。
	if _, gotoErr := page.Goto(targetURL, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateDomcontentloaded,
		Timeout:   playwright.Float(min(12000, proactiveRemainingMS(ctx))),
	}); gotoErr != nil {
		return "", fmt.Errorf("打开商品详情页失败: %w", gotoErr)
	}
	// checkErr 接收页面加载后风控或登录失效检查的结果。
	if checkErr := inspectProactivePage(page); checkErr != nil {
		return "", checkErr
	}
	select {
	// found 是异步响应监听器先期提取出的卖家 ID。
	case found := <-foundSellerCh:
		return found, nil
	default:
	}
	// 等待短暂窗口让异步详情接口回包落定，同时兜底检查页面脚本与卖家链接。
	// timer 控制最大等待时长（不超过剩余预算）。
	timer := time.NewTimer(min(4*time.Second, time.Duration(proactiveRemainingMS(ctx))*time.Millisecond))
	defer timer.Stop()
	select {
	// found 是在等待窗口内从响应体提取出的卖家 ID。
	case found := <-foundSellerCh:
		return found, nil
	case <-timer.C:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	// checkErr 接收等待窗口结束后的风控或登录失效检查结果。
	if checkErr := inspectProactivePage(page); checkErr != nil {
		return "", checkErr
	}
	// html、htmlErr 从商品页 HTML 结构兜底提取卖家 ID。
	if html, htmlErr := page.Content(); htmlErr == nil {
		// candidate 是从商品页 HTML 中匹配到的卖家 ID。
		if candidate := ExtractSellerIDFromHTML(html); candidate != "" {
			return candidate, nil
		}
	}
	// hrefRaw、evalErr 从页面卖家主页链接兜底提取 userId 参数。
	if hrefRaw, evalErr := page.Evaluate(`() => { const a = document.querySelector('a[href*="userId="], a[href*="sellerId="]'); return a ? a.href : ''; }`); evalErr == nil {
		// href 和 ok 分别保存主页链接字符串及类型断言结果。
		if href, ok := hrefRaw.(string); ok {
			// candidate 是从卖家主页链接查询参数中提取的卖家 ID。
			if candidate := ExtractSellerIDFromURL(href); candidate != "" {
				return candidate, nil
			}
		}
	}
	return "", errors.New("未能在商品页解析到卖家 ID")
}
