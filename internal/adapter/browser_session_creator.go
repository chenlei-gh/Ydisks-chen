package adapter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/browser"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/cookierefresh"
)

const (
	// EnvProactiveBrowserCreatorEnabled 控制未配置外部 HTTP URL 时是否默认启用主服务内置 Playwright 破冰（默认 true）。
	EnvProactiveBrowserCreatorEnabled = "PROACTIVE_BROWSER_CREATOR_ENABLED"
)

var (
	// ErrBrowserSessionAuthExpired 表示内置浏览器破冰检测到账号登录失效；同时包装 ErrProactiveRiskBlocked 触发熔断。
	ErrBrowserSessionAuthExpired = errors.New("内置浏览器破冰检测到登录失效")
	// ErrBrowserSessionRiskBlocked 表示内置浏览器破冰检测到风控或验证拦截；同时包装 ErrProactiveRiskBlocked 触发熔断。
	ErrBrowserSessionRiskBlocked = errors.New("内置浏览器破冰检测到风控拦截")
	// ErrBrowserSessionUnavailable 表示内置浏览器破冰暂不可用、超时或未返回有效会话；不触发风控熔断。
	ErrBrowserSessionUnavailable = errors.New("内置浏览器破冰不可用")
)

// proactiveAccountCookies 是从数据库读取的账号临时凭据视图，严禁序列化或写入日志。
type proactiveAccountCookies struct {
	// header 是账号当前有效的扁平 Cookie 字符串。
	header string
	// snapshot 是可选的完整浏览器 Cookie 快照（保留 .goofish.com 与 .taobao.com 等域）。
	snapshot []cookierefresh.BrowserCookie
}

// proactiveAccountCookieLoader 定义按 accountID 加载当前有效 Cookie 的最小只读端口。
type proactiveAccountCookieLoader interface {
	// loadAccountCookies 返回指定账号用于临时隔离 BrowserContext 注入的 Cookie 数据。
	loadAccountCookies(ctx context.Context, accountID string) (proactiveAccountCookies, error)
}

// proactiveBrowserOpener 定义内置浏览器破冰最小执行端口，便于单元测试注入假实现。
type proactiveBrowserOpener interface {
	// CreateProactiveChatSession 在隔离临时上下文注入 Cookie 并打开商品页提取 chat_id。
	CreateProactiveChatSession(ctx context.Context, req browser.ProactiveSessionRequest) (string, error)
}

// storeAccountCookieLoader 从主系统数据库读取账号当前有效的扁平 Cookie 与加密 metadata 快照。
type storeAccountCookieLoader struct {
	// store 是主系统数据库访问集合。
	store *db.Store
}

// loadAccountCookies 读取账号 Cookie 及快照；不打印或透传任何明文 Cookie 内容。
func (l storeAccountCookieLoader) loadAccountCookies(ctx context.Context, accountID string) (proactiveAccountCookies, error) {
	if l.store == nil || l.store.Cookies == nil {
		return proactiveAccountCookies{}, ErrBrowserSessionUnavailable
	}
	// data、err 保存数据库窄查询返回的账号 Cookie 与 metadata。
	data, err := l.store.Cookies.GetCookiePlatformRuntimeData(ctx, accountID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return proactiveAccountCookies{}, fmt.Errorf("%w: 账号不存在或已移除", ErrBrowserSessionUnavailable)
		}
		return proactiveAccountCookies{}, fmt.Errorf("%w: 读取账号凭据失败", ErrBrowserSessionUnavailable)
	}
	// snapshot、hasSnapshot 从加密 metadata 解析完整浏览器 Cookie 快照（含多域 Cookie）。
	snapshot, hasSnapshot := cookierefresh.SnapshotFromMetadataOK(data.MetadataJSON)
	if !hasSnapshot {
		snapshot = nil
	}
	return proactiveAccountCookies{
		header:   data.Value,
		snapshot: snapshot,
	}, nil
}

// BrowserSessionCreator 通过主服务内置 Playwright 复用数据库已登录 Cookie 创建主动聊天会话。
type BrowserSessionCreator struct {
	// cookies 提供按账号读取当前有效 Cookie 的只读能力。
	cookies proactiveAccountCookieLoader
	// opener 提供隔离临时 BrowserContext 打开商品页并提取 chat_id 的能力。
	opener proactiveBrowserOpener
	// mu 串行化破冰请求，避免并发抢占本机 Chromium 资源。
	mu sync.Mutex
}

// NewBrowserSessionCreator 构造绑定主数据库与浏览器管理器的内置主动开聊会话创建器。
func NewBrowserSessionCreator(store *db.Store, bm *browser.Manager) *BrowserSessionCreator {
	if store == nil || bm == nil {
		return nil
	}
	return &BrowserSessionCreator{
		cookies: storeAccountCookieLoader{store: store},
		opener:  bm,
	}
}

// proactiveBrowserCreatorEnabledFromEnv 判断内置 Playwright 破冰开关是否启用（默认开启）。
func proactiveBrowserCreatorEnabledFromEnv() bool {
	// raw 是环境变量原始文本，未设置时默认开启。
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(EnvProactiveBrowserCreatorEnabled)))
	switch raw {
	case "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

// CreateSession 加载目标账号 Cookie，在隔离临时 BrowserContext 内打开商品页并提取归一化 chat_id。
// 登录失效与风控拦截会同时包装 chatapp.ErrProactiveRiskBlocked 以触发账号级熔断；不自动重试。
func (c *BrowserSessionCreator) CreateSession(ctx context.Context, accountID, itemID, _ string) (string, error) {
	if c == nil || c.cookies == nil || c.opener == nil {
		return "", ErrBrowserSessionUnavailable
	}
	// trimmedAccountID 是去除首尾空白后的目标账号标识。
	trimmedAccountID := strings.TrimSpace(accountID)
	// trimmedItemID 是去除首尾空白后的目标商品标识。
	trimmedItemID := strings.TrimSpace(itemID)
	if trimmedAccountID == "" || trimmedItemID == "" {
		return "", fmt.Errorf("%w: 缺少账号或商品标识", ErrBrowserSessionUnavailable)
	}
	// 先加串行互斥锁再检查取消状态，避免并发创建多个临时 Chromium 实例。
	c.mu.Lock()
	defer c.mu.Unlock()
	// cancelErr 防止已取消或等待锁期间超时的请求继续启动浏览器。
	if cancelErr := ctx.Err(); cancelErr != nil {
		return "", fmt.Errorf("%w: %v", ErrBrowserSessionUnavailable, cancelErr)
	}
	// creds、loadErr 从主数据库加载账号当前有效 Cookie 与可选完整域快照。
	creds, loadErr := c.cookies.loadAccountCookies(ctx, trimmedAccountID)
	if loadErr != nil {
		return "", loadErr
	}
	if strings.TrimSpace(creds.header) == "" && len(creds.snapshot) == 0 {
		return "", fmt.Errorf("%w: %w: 账号缺少有效登录 Cookie", chatapp.ErrProactiveRiskBlocked, ErrBrowserSessionAuthExpired)
	}
	// rawChatID、openErr 调用内置 Playwright 在隔离上下文中创建会话并提取 chat_id。
	rawChatID, openErr := c.opener.CreateProactiveChatSession(ctx, browser.ProactiveSessionRequest{
		ItemID:         trimmedItemID,
		CookieHeader:   creds.header,
		CookieSnapshot: creds.snapshot,
	})
	if openErr != nil {
		return "", mapBrowserSessionError(openErr)
	}
	// chatID 是统一去掉 @goofish 后缀后的会话标识。
	chatID := normalizeProactiveAdapterGoofishID(rawChatID)
	if chatID == "" {
		return "", fmt.Errorf("%w: 浏览器未返回有效 chat_id", ErrBrowserSessionUnavailable)
	}
	return chatID, nil
}

// mapBrowserSessionError 将内置浏览器返回的登录失效、风控拦截与其他异常映射为标准应用层错误。
func mapBrowserSessionError(err error) error {
	if errors.Is(err, browser.ErrProactiveAuthExpired) {
		return fmt.Errorf("%w: %w", chatapp.ErrProactiveRiskBlocked, ErrBrowserSessionAuthExpired)
	}
	if errors.Is(err, browser.ErrProactiveRiskBlocked) {
		return fmt.Errorf("%w: %w", chatapp.ErrProactiveRiskBlocked, ErrBrowserSessionRiskBlocked)
	}
	return fmt.Errorf("%w: %v", ErrBrowserSessionUnavailable, err)
}
