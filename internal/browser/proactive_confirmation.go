package browser

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/mxschmitt/playwright-go"
)

// proactiveChatLabel 只允许明确的聊天操作，日志使用相同的固定文案。
const proactiveChatLabel = "聊一聊"

// proactiveChatButton 返回 page 上可见的精确文本定位器，多个匹配交给严格模式拒绝。
func proactiveChatButton(page playwright.Page) playwright.Locator {
	return page.GetByText(proactiveChatLabel, playwright.PageGetByTextOptions{Exact: playwright.Bool(true)}).Filter(playwright.LocatorFilterOptions{Visible: playwright.Bool(true)})
}

// countSocket 对本次页面报告的 ws 仅累计事件数，回调由浏览器上下文管理，不读取字节内容。
func (s *proactiveObserverState) countSocket(ws playwright.WebSocket) {
	s.connections.Add(1)
	// 接收事件忽略载荷，避免缓存消息或身份信息。
	ws.OnFrameReceived(func(_ []byte) { s.received.Add(1) })
	// 发送事件同样只计数。
	ws.OnFrameSent(func(_ []byte) { s.sent.Add(1) })
}

// proactivePageSummary 将 raw 限定为已知站点、静态路由与固定参数名，避免动态路径和键名携带身份。
func proactivePageSummary(raw string) string {
	// u、err 只用于内存解析，异常可能包含原始地址，不能输出。
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "unknown"
	}
	// host 不包含用户信息和端口，未知域不直接输出。
	host := strings.ToLower(u.Hostname())
	switch host {
	case "www.goofish.com", "goofish.com", "passport.goofish.com", "login.taobao.com":
	default:
		host = "other"
	}
	// path 仅保留首段已知路由，后续片段可能包含用户或会话标识。
	path, _, nested := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	switch path {
	case "", "im", "item", "chat", "login", "order", "buy", "confirm", "captcha", "punish":
	default:
		path = "other"
	}
	if nested {
		path += "/*"
	}
	// names 按固定顺序保留参数名，不访问参数值。
	var names []string
	// query 只在当前调用内判断键是否存在。
	query := u.Query()
	// key 来自固定诊断词表，避免拼接不可信字符串。
	for _, key := range []string{"id", "itemId", "item_id", "sellerId", "seller_id", "sid", "cid", "chatId", "chat_id", "sessionId", "conversationId", "spm", "from"} {
		if query.Has(key) {
			names = append(names, key)
		}
	}
	return host + "/" + path + " keys=[" + strings.Join(names, ",") + "]"
}

// logConfirmationTimeout 在 ctx 清理前记录 trace 耗时、主页面 main 与弹窗的脱敏快照。
func (s *proactiveObserverState) logConfirmationTimeout(ctx context.Context, trace *proactiveTrace, main playwright.Page) {
	// pages 只保留当前仍打开的页面摘要。
	var pages []string
	// page 在锁外读取，已关闭页面不计入当前页面数。
	for _, page := range s.snapshotPages(main) {
		if !page.IsClosed() {
			pages = append(pages, proactivePageSummary(page.URL()))
		}
	}
	trace.logger.InfoContext(ctx, "主动开聊确认超时", "stage", "session_confirmation", "result", "timeout", "elapsed_ms", time.Since(trace.started).Milliseconds(), "button", proactiveChatLabel, "page_count", len(pages), "pages", pages, "ws_connections", s.connections.Load(), "ws_received", s.received.Load(), "ws_sent", s.sent.Load())
}
