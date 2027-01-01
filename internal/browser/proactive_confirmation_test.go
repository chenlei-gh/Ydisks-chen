package browser

import (
	"bytes"
	"context"
	"github.com/mxschmitt/playwright-go"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

// confirmationPage 模拟两种页面通知，不启动网络连接。
type confirmationPage struct {
	// Page 补齐不使用的驱动方法。
	playwright.Page
	// popup 保存子窗口通知入口。
	popup func(playwright.Page)
	// socket 保存连接通知入口。
	socket func(playwright.WebSocket)
	// subscriptions 检查重复页面通知是否重复订阅。
	subscriptions int
	// closed 标识页面已退出。
	closed bool
}

// OnPopup 保存模拟弹窗回调 fn。
func (p *confirmationPage) OnPopup(fn func(playwright.Page)) { p.popup = fn }

// OnWebSocket 记录连接回调 fn 及注册次数。
func (p *confirmationPage) OnWebSocket(fn func(playwright.WebSocket)) {
	p.socket = fn
	p.subscriptions++
}

// IsClosed 返回测试设定的页面关闭状态。
func (p *confirmationPage) IsClosed() bool { return p.closed }

// URL 返回在多个位置放置脱敏标记的虚构地址。
func (p *confirmationPage) URL() string {
	return "https://marker@www.goofish.com/im/marker?sid=marker&marker=marker#marker"
}

// confirmationSocket 同步模拟两个方向的载荷事件。
type confirmationSocket struct {
	// WebSocket 补齐不触发的接口方法。
	playwright.WebSocket
}

// OnFrameReceived 用虚构接收数据触发 fn。
func (confirmationSocket) OnFrameReceived(fn func([]byte)) { fn([]byte("frame-marker")) }

// OnFrameSent 用虚构发送数据触发 fn。
func (confirmationSocket) OnFrameSent(fn func([]byte)) { fn([]byte("frame-marker")) }

// TestProactiveConfirmationDiagnostics 检查弹窗去重、双向计数和日志边界。
func TestProactiveConfirmationDiagnostics(t *testing.T) {
	// state 只属于本次模拟操作。
	state := newProactiveObserverState()
	// main、popup 分别模拟主页面和由两个事件报告的新页面。
	main, popup := &confirmationPage{}, &confirmationPage{}
	state.addPage(main)
	main.popup(popup)
	state.addPage(popup)
	state.addPage(&confirmationPage{closed: true})
	main.socket(confirmationSocket{})
	popup.socket(confirmationSocket{})
	// buf 收集日志供检查，不在失败时回显。
	var buf bytes.Buffer
	// trace 使用独立日志器隔离并行测试。
	trace := &proactiveTrace{logger: slog.New(slog.NewTextHandler(&buf, nil)), started: time.Now()}
	state.logConfirmationTimeout(context.Background(), trace, main)
	if popup.subscriptions != 1 || strings.Contains(buf.String(), "marker") || state.chatID() != "" {
		t.Fatal("页面重复订阅、载荷影响结果或日志未脱敏")
	}
	// field 覆盖开放页面数量和两个方向的累计值。
	for _, field := range []string{"page_count=2", "ws_connections=2", "ws_received=2", "ws_sent=2", "www.goofish.com/im/* keys=[sid]", "聊一聊"} {
		if !strings.Contains(buf.String(), field) {
			t.Fatal("缺少诊断字段", field)
		}
	}
	if proactivePageSummary("about:blank") != "unknown" || proactivePageSummary("https://marker.invalid/marker") != "other/other keys=[]" {
		t.Fatal("未知地址不应原样记录")
	}
}

// TestProactiveConfirmationButton 在本地空白页面验证购买入口和隐藏元素不会被误点。
func TestProactiveConfirmationButton(t *testing.T) {
	if os.Getenv("RUN_BROWSER_INTEGRATION") != "1" {
		t.Skip("需启用本地 Chromium 集成测试")
	}
	// m 只管理本地测试驱动。
	m := NewManager(nil)
	defer m.Close()
	if m.init() != nil {
		t.Fatal("驱动初始化失败")
	}
	// b、err 启动无头实例，退出时一并释放页面。
	b, err := m.pw.Chromium.Launch(playwright.BrowserTypeLaunchOptions{Headless: playwright.Bool(true), Args: chromiumLaunchArgs(), ExecutablePath: chromiumExecutablePath()})
	if err != nil {
		t.Fatal("浏览器启动失败")
	}
	// 无论断言结果如何均同步关闭实例。
	defer func() { _ = b.Close() }()
	// page、err 为不加载外部资源的空页面及创建结果。
	page, err := b.NewPage()
	if err != nil {
		t.Fatal("页面创建失败")
	}
	// html 先放购买按钮，再放隐藏、部分匹配和唯一有效的聊天入口。
	html := `<button>我想要</button><span hidden>聊一聊</span><div>来聊一聊</div><div role="button" onclick="document.title='ok'"><span>聊一聊</span></div>`
	if page.SetContent(html) != nil || proactiveChatButton(page).Click(playwright.LocatorClickOptions{Timeout: playwright.Float(2000)}) != nil {
		t.Fatal("未匹配可见聊天入口")
	}
	// title、err 确认点击确实触发本地聊天入口。
	title, err := page.Title()
	if err != nil || title != "ok" {
		t.Fatal("点击了错误入口")
	}
	if page.SetContent("<button>我想要</button>") != nil {
		t.Fatal("测试页面更新失败")
	}
	// count、err 确认无聊天入口时不回退购买按钮。
	count, err := proactiveChatButton(page).Count()
	if err != nil || count != 0 {
		t.Fatal("误匹配购买按钮")
	}
}
