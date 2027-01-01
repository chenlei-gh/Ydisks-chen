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

// countSocket 对本次页面报告的 ws 仅累计事件数，并在不记录载荷的前提下解析会话 ID 与安全 LWP 路径。
func (s *proactiveObserverState) countSocket(ws playwright.WebSocket) {
	s.connections.Add(1)
	// 接收事件按目标商品/卖家及关联请求路径提取会话 ID，忽略原始载荷。
	ws.OnFrameReceived(func(payload []byte) {
		s.received.Add(1)
		s.observeWSFrame(payload, false)
	})
	// 发送事件记录安全 LWP 路径与 mid 关联，并仅在明确匹配目标时采纳会话 ID。
	ws.OnFrameSent(func(payload []byte) {
		s.sent.Add(1)
		s.observeWSFrame(payload, true)
	})
}

// observeWSFrame 在不保留或打印原始帧内容的前提下，提取脱敏 LWP 路径、请求关联与匹配的 chat_id。
func (s *proactiveObserverState) observeWSFrame(payload []byte, isSent bool) {
	if s == nil || len(payload) == 0 {
		return
	}
	// info、ok 解析顶层 JSON 帧元数据；非 JSON 帧直接跳过。
	info, ok := parseProactiveWSFrame(payload)
	if !ok {
		return
	}
	// effectiveLWP 保存帧自身或按 mid 关联出的原始 LWP 路径（仅内存匹配，不写入日志）。
	effectiveLWP := info.lwp
	// safePath 保存脱敏后的诊断路径（仅用于日志输出）。
	safePath := sanitizeProactiveLWPPath(info.lwp)
	s.mu.Lock()
	if safePath != "" {
		s.recordLWPPathLocked(safePath)
	}
	if isSent && info.mid != "" && info.lwp != "" {
		if s.pendingMids == nil {
			s.pendingMids = make(map[string]string)
		}
		if len(s.pendingMids) < maxProactivePendingMids {
			s.pendingMids[info.mid] = info.lwp
		}
	} else if !isSent && effectiveLWP == "" && info.mid != "" && len(s.pendingMids) > 0 {
		// mapped、found 查找当前回包 mid 对应的出站请求 LWP 路径。
		if mapped, found := s.pendingMids[info.mid]; found {
			effectiveLWP = mapped
			delete(s.pendingMids, info.mid)
		}
	}
	// alreadyFound 避免已提取成功后继续做多余递归扫描。
	alreadyFound := s.observedChatID != ""
	// itemTarget 与 sellerTarget 读取本次会话的目标匹配条件快照。
	itemTarget, sellerTarget := s.targetItemID, s.targetSellerID
	s.mu.Unlock()
	if alreadyFound {
		return
	}
	// extracted 复用首次解析出的帧结构 info 提取并去除 @goofish 后缀后的会话 ID，避免双次 JSON 解码。
	extracted := extractProactiveChatIDFromFrameInfo(info, effectiveLWP, itemTarget, sellerTarget, isSent)
	if extracted == "" {
		return
	}
	s.setChatID(extracted, "ws")
}

// recordLWPPathLocked 在持锁前提下登记唯一的脱敏 LWP 路径。
func (s *proactiveObserverState) recordLWPPathLocked(safePath string) {
	if len(s.lwpPaths) >= maxProactiveLWPPaths {
		return
	}
	if s.lwpSet == nil {
		s.lwpSet = make(map[string]struct{})
	}
	// exists 判断该脱敏路径是否已登记过。
	if _, exists := s.lwpSet[safePath]; exists {
		return
	}
	s.lwpSet[safePath] = struct{}{}
	s.lwpPaths = append(s.lwpPaths, safePath)
}

// lwpPathsSnapshot 返回已观察到的脱敏 LWP 路径快照副本。
func (s *proactiveObserverState) lwpPathsSnapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.lwpPaths) == 0 {
		return nil
	}
	// out 保存独立切片，避免在锁外共享底层数组。
	out := make([]string, len(s.lwpPaths))
	copy(out, s.lwpPaths)
	return out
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
	// 以逗号拼接为 string，避免 internal/logging.redactAnyAttr 将 []string 整体替换为 <redacted>。
	trace.logger.InfoContext(ctx, "主动开聊确认超时", "stage", "session_confirmation", "result", "timeout", "elapsed_ms", time.Since(trace.started).Milliseconds(), "button", proactiveChatLabel, "page_count", len(pages), "pages", strings.Join(pages, ","), "ws_connections", s.connections.Load(), "ws_received", s.received.Load(), "ws_sent", s.sent.Load(), "ws_lwp_paths", strings.Join(s.lwpPathsSnapshot(), ","))
}
