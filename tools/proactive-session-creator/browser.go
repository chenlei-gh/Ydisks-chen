package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/mxschmitt/playwright-go"
)

const (
	// errorCodeAuthRequired 表示检测到登录失效、登录跳转或登录弹窗。
	errorCodeAuthRequired = "auth_required"
	// errorCodeRiskRequired 表示检测到滑块验证、验证码或风控拦截页面。
	errorCodeRiskRequired = "risk_required"
	// errorCodeUnavailable 表示服务未就绪、参数非法或未能提取会话标识。
	errorCodeUnavailable = "unavailable"
	// itemPageURLTemplate 是闲鱼商品详情页地址模板。
	itemPageURLTemplate = "https://www.goofish.com/item?id=%s"
	// chatClickWaitTimeout 是点击「聊一聊」后等待跳转或弹窗的最大时长。
	chatClickWaitTimeout = 8 * time.Second
)

// chatIDPathPattern 从常见聊天页面 URL 路径中提取会话 ID。
var chatIDPathPattern = regexp.MustCompile(`/(?:im|chat|session)/(?:detail/|chat/)?([A-Za-z0-9_-]{6,})`)

// CreatorError 表示破冰浏览器执行返回的标准化安全错误，不包含 Cookie/Token 或页面敏感正文。
type CreatorError struct {
	// Code 是供主系统映射熔断语义的错误码（auth_required/risk_required/unavailable）。
	Code string
	// Message 是不包含敏感信息的简短说明。
	Message string
}

// Error 返回错误码与安全说明文本。
func (e *CreatorError) Error() string {
	if e == nil {
		return ""
	}
	return e.Code + ": " + e.Message
}

// SessionCreator 定义打开商品页并触发聊一聊以返回会话 ID 的最小抽象。
type SessionCreator interface {
	// CreateSession 在指定账号、商品和卖家上下文下返回归一化后的会话 ID（无 @goofish 后缀）。
	CreateSession(ctx context.Context, accountID, itemID, sellerID string) (string, error)
}

// PlaywrightCreator 通过持久化浏览器目录复用本机登录态执行破冰动作。
type PlaywrightCreator struct {
	// profileDir 是本机持久化 Chromium 用户数据目录绝对路径。
	profileDir string
	// headless 控制 Chromium 是否无头运行。
	headless bool
	// actionTimeout 是单次打开页面与点击聊一聊的超时上限。
	actionTimeout time.Duration
	// driverDir 是可选的本地 Playwright Go driver 目录。
	driverDir string
	// executablePath 是可选的本地 Chromium 可执行文件路径。
	executablePath string
}

// NewPlaywrightCreator 基于已校验的配置构造真实浏览器破冰实现。
func NewPlaywrightCreator(cfg Config) *PlaywrightCreator {
	// timeout 兜底防止零值导致无限等待。
	timeout := cfg.ActionTimeout
	if timeout <= 0 {
		timeout = defaultActionTimeout
	}
	return &PlaywrightCreator{
		profileDir:     cfg.BrowserProfileDir,
		headless:       cfg.Headless,
		actionTimeout:  timeout,
		driverDir:      cfg.PlaywrightDriverDir,
		executablePath: cfg.ChromiumExecutablePath,
	}
}

// CreateSession 打开商品详情页并点击「聊一聊」提取会话 ID；遇到登录弹窗或安全验证立即返回，不自动重试。
func (c *PlaywrightCreator) CreateSession(ctx context.Context, accountID, itemID, sellerID string) (string, error) {
	if c == nil || strings.TrimSpace(c.profileDir) == "" {
		return "", &CreatorError{Code: errorCodeUnavailable, Message: "未配置 BROWSER_PROFILE_DIR"}
	}
	// info、statErr 核验持久化浏览器目录必须已存在，避免无登录态空目录误跑。
	info, statErr := os.Stat(c.profileDir)
	if statErr != nil || !info.IsDir() {
		return "", &CreatorError{Code: errorCodeUnavailable, Message: "BROWSER_PROFILE_DIR 不存在或不是目录"}
	}
	// opCtx、cancel 为单次浏览器操作施加独立超时与请求取消联动。
	opCtx, cancel := context.WithTimeout(ctx, c.actionTimeout)
	defer cancel()
	if opCtx.Err() != nil {
		return "", &CreatorError{Code: errorCodeUnavailable, Message: "请求已取消"}
	}
	// _ = accountID、_ = sellerID 保留参数位供后续扩展多账号 profile 选择，当前仅复用单目录登录态。
	_ = accountID
	_ = sellerID
	// pw、runErr 启动本地 Playwright driver。
	pw, runErr := playwright.Run(buildPlaywrightRunOptions(c.driverDir))
	if runErr != nil {
		return "", &CreatorError{Code: errorCodeUnavailable, Message: "启动 Playwright 失败"}
	}
	defer func() {
		// stopErr 在退出时释放 driver 进程资源。
		_ = pw.Stop()
	}()
	// bctx、launchErr 打开复用已登录态的持久化浏览器上下文。
	bctx, launchErr := pw.Chromium.LaunchPersistentContext(c.profileDir, buildPersistentLaunchOptions(c))
	if launchErr != nil {
		return "", &CreatorError{Code: errorCodeUnavailable, Message: "启动持久化浏览器目录失败"}
	}
	defer func() {
		// closeErr 在返回前关闭持久化浏览器上下文以释放目录锁。
		_ = bctx.Close()
	}()
	// page、pageErr 创建单次破冰标签页。
	page, pageErr := bctx.NewPage()
	if pageErr != nil {
		return "", &CreatorError{Code: errorCodeUnavailable, Message: "创建浏览器标签页失败"}
	}
	return executeIcebreakerFlow(opCtx, bctx, page, itemID)
}

// buildPlaywrightRunOptions 构造 Playwright driver 启动选项，避免写入敏感环境变量。
func buildPlaywrightRunOptions(driverDir string) *playwright.RunOptions {
	// trimmed 是可选的本地 driver 目录路径。
	trimmed := strings.TrimSpace(driverDir)
	if trimmed == "" {
		return nil
	}
	return &playwright.RunOptions{DriverDirectory: trimmed}
}

// buildPersistentLaunchOptions 构造持久化浏览器启动选项，不注入或落盘任何账号凭据。
func buildPersistentLaunchOptions(c *PlaywrightCreator) playwright.BrowserTypeLaunchPersistentContextOptions {
	// options 保存持久化上下文最小启动参数。
	options := playwright.BrowserTypeLaunchPersistentContextOptions{
		Headless: playwright.Bool(c.headless),
		Timeout:  playwright.Float(float64(c.actionTimeout / time.Millisecond)),
		Viewport: &playwright.Size{Width: 1440, Height: 900},
		Locale:   playwright.String("zh-CN"),
	}
	if strings.TrimSpace(c.executablePath) != "" {
		options.ExecutablePath = playwright.String(c.executablePath)
	}
	return options
}

// executeIcebreakerFlow 执行打开商品页、状态检测、点击「聊一聊」与提取会话 ID 的主流程。
func executeIcebreakerFlow(ctx context.Context, bctx playwright.BrowserContext, page playwright.Page, itemID string) (string, error) {
	// targetURL 是待打开的闲鱼商品详情页地址。
	targetURL := fmt.Sprintf(itemPageURLTemplate, url.QueryEscape(itemID))
	// timeoutMS 是单步等待超时毫秒数。
	timeoutMS := remainingTimeoutMS(ctx)
	// gotoErr 保存打开闲鱼商品详情页的导航错误。
	if _, gotoErr := page.Goto(targetURL, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateDomcontentloaded,
		Timeout:   playwright.Float(timeoutMS),
	}); gotoErr != nil {
		return "", &CreatorError{Code: errorCodeUnavailable, Message: "打开商品详情页失败"}
	}
	// preCheckCode、preCheckMsg 保存点击前检测到的登录或风控拦截状态。
	if preCheckCode, preCheckMsg := inspectPageAuthOrRisk(page); preCheckCode != "" {
		return "", &CreatorError{Code: preCheckCode, Message: preCheckMsg}
	}
	if ctx.Err() != nil {
		return "", &CreatorError{Code: errorCodeUnavailable, Message: "操作超时或已取消"}
	}
	// chatButton 定位商品页「聊一聊」或「我想要」入口。
	chatButton := page.Locator(`button:has-text("聊一聊"), a:has-text("聊一聊"), button:has-text("我想要"), a:has-text("我想要")`).First()
	// clickTimeout 是按钮点击超时，不超过剩余预算与单步上限。
	clickTimeout := remainingTimeoutMS(ctx)
	if clickTimeout > float64(chatClickWaitTimeout/time.Millisecond) {
		clickTimeout = float64(chatClickWaitTimeout / time.Millisecond)
	}
	// popupMu 保护新开标签页切片，避免 Playwright 回调与主流程并发读写触发数据竞争。
	var popupMu sync.Mutex
	// popupPages 记录点击后可能新开的聊天标签页。
	var popupPages []playwright.Page
	bctx.OnPage(func(p playwright.Page) {
		popupMu.Lock()
		popupPages = append(popupPages, p)
		popupMu.Unlock()
	})
	// clickErr 保存点击商品页「聊一聊」或「我想要」按钮时的交互错误。
	if clickErr := chatButton.Click(playwright.LocatorClickOptions{Timeout: playwright.Float(clickTimeout)}); clickErr != nil {
		// 点击失败后再复核一次是否被登录弹窗或安全验证遮挡。
		if afterCode, afterMsg := inspectPageAuthOrRisk(page); afterCode != "" {
			return "", &CreatorError{Code: afterCode, Message: afterMsg}
		}
		return "", &CreatorError{Code: errorCodeUnavailable, Message: "未找到或无法点击「聊一聊」入口"}
	}
	// 短暂等待 URL 跳转或新标签页打开，避免立即读到旧页面地址。
	if waitErr := waitWithContext(ctx, 1500*time.Millisecond); waitErr != nil {
		return "", &CreatorError{Code: errorCodeUnavailable, Message: "操作超时或已取消"}
	}
	popupMu.Lock()
	// candidatePages 按新开标签页优先检查聊天地址与风控弹窗。
	candidatePages := make([]playwright.Page, 0, len(popupPages)+1)
	candidatePages = append(candidatePages, popupPages...)
	popupMu.Unlock()
	candidatePages = append(candidatePages, page)
	// candidate 是当前检查的标签页。
	for _, candidate := range candidatePages {
		// checkCode、checkMsg 保存该标签页是否触发登录或风控。
		if checkCode, checkMsg := inspectPageAuthOrRisk(candidate); checkCode != "" {
			return "", &CreatorError{Code: checkCode, Message: checkMsg}
		}
		// chatID 是从聊天页 URL 中解析并归一化后的会话 ID。
		if chatID := extractChatIDFromURL(candidate.URL()); chatID != "" {
			return chatID, nil
		}
	}
	return "", &CreatorError{Code: errorCodeUnavailable, Message: "点击后未能从页面提取 chat_id"}
}

// inspectPageAuthOrRisk 立即检测当前页面 URL 或可见拦截弹窗是否为登录失效或安全验证。
func inspectPageAuthOrRisk(page playwright.Page) (code, message string) {
	if page == nil {
		return "", ""
	}
	// urlCode 按当前页面 URL 特征快速识别登录页或风控页。
	if urlCode := classifyRiskOrAuthURL(page.URL()); urlCode != "" {
		if urlCode == errorCodeAuthRequired {
			return errorCodeAuthRequired, "检测到登录页面跳转"
		}
		return errorCodeRiskRequired, "检测到安全验证页面跳转"
	}
	// riskVisible 判断页面是否出现常见滑块或安全验证容器。
	riskVisible, riskErr := page.Locator(`#nc_1_n1z, .baxia-dialog, iframe[src*="punish"], iframe[src*="captcha"]`).First().IsVisible()
	if riskErr == nil && riskVisible {
		return errorCodeRiskRequired, "检测到安全验证弹窗"
	}
	// authVisible 判断页面是否出现常见登录弹窗或扫码登录容器。
	authVisible, authErr := page.Locator(`.login-dialog, iframe[src*="login.taobao"], iframe[src*="passport.goofish"]`).First().IsVisible()
	if authErr == nil && authVisible {
		return errorCodeAuthRequired, "检测到登录弹窗"
	}
	return "", ""
}

// classifyRiskOrAuthURL 根据 URL 路径和域名特征识别登录页或安全验证页，不含页面内容或参数值。
func classifyRiskOrAuthURL(rawURL string) string {
	// lower 是小写化后的待分类 URL。
	lower := strings.ToLower(strings.TrimSpace(rawURL))
	if lower == "" {
		return ""
	}
	if strings.Contains(lower, "punish") || strings.Contains(lower, "captcha") || strings.Contains(lower, "sec.taobao.com") || strings.Contains(lower, "/deny") {
		return errorCodeRiskRequired
	}
	if strings.Contains(lower, "login.taobao.com") || strings.Contains(lower, "passport.goofish.com") || strings.Contains(lower, "/login") {
		return errorCodeAuthRequired
	}
	return ""
}

// extractChatIDFromURL 从聊天页面 URL 的查询参数或路径中提取并归一化会话 ID。
func extractChatIDFromURL(rawURL string) string {
	// parsed、err 保存 URL 解析结果。
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	// query 是 URL 查询参数表。
	query := parsed.Query()
	// key 是闲鱼网页聊天页常见的会话 ID 参数名列表。
	for _, key := range []string{"sessionId", "session_id", "chatId", "chat_id", "cid"} {
		// val 是当前参数对应的候选会话标识。
		if val := normalizeGoofishID(query.Get(key)); val != "" {
			return val
		}
	}
	// matches 保存路径正则捕获结果。
	matches := chatIDPathPattern.FindStringSubmatch(parsed.Path)
	if len(matches) >= 2 {
		return normalizeGoofishID(matches[1])
	}
	return ""
}

// normalizeGoofishID 去除平台会话或用户标识末尾的 @goofish 后缀（大小写不敏感）。
func normalizeGoofishID(raw string) string {
	// trimmed 是去除首尾空白后的原始标识。
	trimmed := strings.TrimSpace(raw)
	// lower 是用于大小写不敏感后缀比较的小写副本。
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, "@goofish") {
		return strings.TrimSpace(trimmed[:len(trimmed)-len("@goofish")])
	}
	return trimmed
}

// remainingTimeoutMS 计算距离 ctx 截止时间还剩多少毫秒；无截止时间时返回默认操作超时。
func remainingTimeoutMS(ctx context.Context) float64 {
	// deadline、ok 保存上下文截止时间。
	deadline, ok := ctx.Deadline()
	if !ok {
		return float64(defaultActionTimeout / time.Millisecond)
	}
	// remaining 是剩余等待时长。
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return 100
	}
	return float64(remaining / time.Millisecond)
}

// waitWithContext 等待固定短时长或提前响应上下文取消。
func waitWithContext(ctx context.Context, d time.Duration) error {
	// timer 是可停止的等待定时器，避免 goroutine 泄漏。
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// creatorErrorFromErr 把任意错误归类为标准化 CreatorError，避免内部堆栈泄露到 HTTP 响应。
func creatorErrorFromErr(err error) (code, message string) {
	// typed 是已分类的破冰错误指针。
	var typed *CreatorError
	if errors.As(err, &typed) && typed != nil {
		return typed.Code, typed.Message
	}
	return errorCodeUnavailable, "本机破冰服务执行失败"
}
