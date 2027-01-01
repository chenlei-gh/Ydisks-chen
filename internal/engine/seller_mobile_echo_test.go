package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"xianyu-go/internal/automation"
)

// TestExtractPlatformMessageCreatedAtMillis 验证平台创建时间字段按秒/毫秒归一化，非法输入返回零。
func TestExtractPlatformMessageCreatedAtMillis(t *testing.T) {
	// cases 覆盖毫秒、秒、字符串数字、非数字、缺失和 nil 信封。
	cases := []struct {
		// name 是当前用例名称。
		name string
		// envelope 是平台消息信封主体。
		envelope map[string]any
		// want 是期望的 Unix 毫秒值。
		want int64
	}{
		{name: "毫秒整数", envelope: map[string]any{"5": int64(1700000000000)}, want: 1700000000000},
		{name: "秒整数转毫秒", envelope: map[string]any{"5": int64(1700000000)}, want: 1700000000000},
		{name: "字符串毫秒", envelope: map[string]any{"5": "1700000000123"}, want: 1700000000123},
		{name: "非数字", envelope: map[string]any{"5": "abc"}, want: 0},
		{name: "零值", envelope: map[string]any{"5": "0"}, want: 0},
		{name: "缺失", envelope: map[string]any{}, want: 0},
		{name: "nil 信封", envelope: nil, want: 0},
	}
	// testCase 遍历每条平台时间戳归一化用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// got 是归一化后的 Unix 毫秒值。
			if got := extractPlatformMessageCreatedAtMillis(testCase.envelope); got != testCase.want {
				t.Fatalf("extractPlatformMessageCreatedAtMillis=%d want=%d", got, testCase.want)
			}
		})
	}
}

// TestClassifyOwnEchoHistoryReplayAndNonText 验证历史回显优先归为 history_replay，非文本和未注入回调归为 external。
func TestClassifyOwnEchoHistoryReplayAndNonText(t *testing.T) {
	// registry 是本测试注入的分类登记表，预先登记一条本进程文本。
	registry := newRecentSelfSentRegistry()
	registry.record("chat", OutgoingOriginAutomation, "本进程文本")
	// dispatcher 是只绑定分类回调的最小分发器。
	dispatcher := &messageDispatcher{classifySelfEcho: registry.classify}
	// old 是平台创建时间早于两分钟窗口的回显，即使命中登记表也必须判为历史回放。
	old := &OutgoingChatMessage{ChatID: "chat", MessageType: "text", Text: "本进程文本", PlatformCreatedAt: time.Now().Add(-ownEchoHistoryReplayWindow - time.Second).UnixMilli()}
	// got 是历史回显的分类结果，期望为 history_replay。
	if got := dispatcher.classifyOwnEcho(old); got != OutgoingOriginHistoryReplay {
		t.Fatalf("历史回显分类=%s，期望 history_replay", got)
	}
	// 历史回放判定不得消费登记表：紧随其后的实时回显仍应命中 automation。
	fresh := &OutgoingChatMessage{ChatID: "chat", MessageType: "text", Text: "本进程文本", PlatformCreatedAt: time.Now().UnixMilli()}
	// got 是实时回显的分类结果，期望仍命中 automation。
	if got := dispatcher.classifyOwnEcho(fresh); got != OutgoingOriginAutomation {
		t.Fatalf("实时回显分类=%s，期望 automation", got)
	}
	// image 类型没有本进程登记保证，必须归为 external。
	image := &OutgoingChatMessage{ChatID: "chat", MessageType: "image", Content: "https://img"}
	// got 是图片回显的分类结果，期望为 external。
	if got := dispatcher.classifyOwnEcho(image); got != OutgoingOriginExternal {
		t.Fatalf("图片回显分类=%s，期望 external", got)
	}
	// 未注入回调的分发器对任何文本都返回 external。
	bare := &messageDispatcher{}
	// got 是无回调分发器对文本回显的分类结果，期望为 external。
	if got := bare.classifyOwnEcho(&OutgoingChatMessage{ChatID: "chat", MessageType: "text", Text: "任意"}); got != OutgoingOriginExternal {
		t.Fatalf("无回调分类=%s，期望 external", got)
	}
	// got 是 nil 回显的分类结果，期望为 external。
	if got := bare.classifyOwnEcho(nil); got != OutgoingOriginExternal {
		t.Fatalf("nil 回显分类=%s，期望 external", got)
	}
}

// TestSendTextRegistersBeforePlatformWrite 验证本进程出站文本在 WebSocket 写入前已登记，
// 因此在发送调用内部同步触发的回显分类不会把自动化消息误判为卖家手机人工消息。
func TestSendTextRegistersBeforePlatformWrite(t *testing.T) {
	// conn 在 SendText 内部同步查询登记表，模拟平台回显先于发送返回到达的竞态。
	conn := &hookWSConn{fakeWSConn: &fakeWSConn{}}
	// account 是绑定该连接和自动化回显确认器的账号运行时。
	account := newOutgoingGapAccount(conn, &outgoingObserverHandler{})
	// originDuringSend 保存发送过程中登记表对同文的分类结果。
	originDuringSend := ""
	conn.onText = func(_ context.Context, text string) error {
		originDuringSend = account.outgoing.recentSelfSent.classify("chat-race", text)
		// requestID 是已登记等待器绑定的平台请求 mid，用于完成自动化回显确认。
		requestID := pendingRequestID(account.outgoing.echoTracker)
		account.outgoing.echoTracker.observePlatform(OutgoingChatMessage{ChatID: "chat-race", BuyerID: "buyer", MessageType: "text", Text: text, RequestID: requestID})
		return nil
	}
	// err 保存发送卡密正文时返回的错误。
	if err := account.SendText(WithOutgoingEchoConfirmation(context.Background()), "chat-race", "buyer", "卡密正文"); err != nil {
		t.Fatalf("SendText err=%v", err)
	}
	if originDuringSend != OutgoingOriginAutomation {
		t.Fatalf("发送过程中分类=%s，期望 automation（登记必须先于 WebSocket 写入）", originDuringSend)
	}
}

// TestSendTextDiscardsRegistrationOnlyOnDefiniteFailure 验证确定未发送时登记被撤销，而写入不确定时登记保留以拦截迟到回显。
func TestSendTextDiscardsRegistrationOnlyOnDefiniteFailure(t *testing.T) {
	// failing 是返回确定未发送错误的连接替身。
	failing := &fakeWSConn{sendErr: automation.ErrMessageNotSent}
	// account 是绑定失败连接的账号运行时。
	account := newOutgoingGapAccount(failing, nil)
	// err 保存确定未发送时返回的错误，期望为 ErrMessageNotSent。
	if err := account.SendText(context.Background(), "chat-fail", "buyer", "未发出"); !errors.Is(err, automation.ErrMessageNotSent) {
		t.Fatalf("SendText err=%v，期望 ErrMessageNotSent", err)
	}
	// got 是确定未发送撤销登记后的分类结果，期望为 external。
	if got := account.outgoing.recentSelfSent.classify("chat-fail", "未发出"); got != OutgoingOriginExternal {
		t.Fatalf("确定未发送后仍命中登记=%s，期望 external", got)
	}
	// timeout 账号写入成功但永不回显，回显确认超时后登记必须保留：迟到回显仍需被判为本进程 automation。
	timeoutAccount := newOutgoingGapAccount(&fakeWSConn{}, nil)
	timeoutAccount.outgoing.echoWaitTimeout = 10 * time.Millisecond
	// err 保存回显确认超时返回的错误，期望为 errOutgoingEchoUnconfirmed。
	if err := timeoutAccount.SendText(WithOutgoingEchoConfirmation(context.Background()), "chat-timeout", "buyer", "卡密迟到"); !errors.Is(err, errOutgoingEchoUnconfirmed) {
		t.Fatalf("SendText err=%v，期望 errOutgoingEchoUnconfirmed", err)
	}
	// got 是回显超时后迟到回显的分类结果，期望保留为 automation。
	if got := timeoutAccount.outgoing.recentSelfSent.classify("chat-timeout", "卡密迟到"); got != OutgoingOriginAutomation {
		t.Fatalf("回显超时后迟到回显分类=%s，期望 automation（不得误判为卖家手机人工消息）", got)
	}
	// uncertain 是写入阶段返回非“确定未发送”错误的连接替身，同样属于结果不确定，登记必须保留。
	uncertain := newOutgoingGapAccount(&fakeWSConn{sendErr: errors.New("连接中断，结果未知")}, nil)
	_ = uncertain.SendText(context.Background(), "chat-uncertain", "buyer", "结果未知")
	// got 是写入不确定后迟到回显的分类结果，期望保留为 local。
	if got := uncertain.outgoing.recentSelfSent.classify("chat-uncertain", "结果未知"); got != OutgoingOriginLocal {
		t.Fatalf("写入不确定后分类=%s，期望保留的 local", got)
	}
}

// TestSendTextDirectObservationCarriesOrigin 验证直接旁路观察携带 DirectObservation 和正确来源。
func TestSendTextDirectObservationCarriesOrigin(t *testing.T) {
	// handler 记录直接旁路观察。
	handler := &outgoingObserverHandler{}
	// conn 在发送时同步完成回显确认。
	conn := &hookWSConn{fakeWSConn: &fakeWSConn{}}
	// account 是带观察器的账号运行时。
	account := newOutgoingGapAccount(conn, handler)
	conn.onText = func(_ context.Context, text string) error {
		account.outgoing.echoTracker.observePlatform(OutgoingChatMessage{ChatID: "chat-direct", BuyerID: "buyer", MessageType: "text", Text: text, RequestID: pendingRequestID(account.outgoing.echoTracker)})
		return nil
	}
	// err 保存自动化消息发送返回的错误。
	if err := account.SendText(WithOutgoingEchoConfirmation(context.Background()), "chat-direct", "buyer", "自动摘要"); err != nil {
		t.Fatalf("自动化 SendText err=%v", err)
	}
	if len(handler.messages) != 1 || !handler.messages[0].DirectObservation || handler.messages[0].Origin != OutgoingOriginAutomation {
		t.Fatalf("自动化直接旁路观察=%+v", handler.messages)
	}
	// err 保存 Web 人工消息发送返回的错误。
	if err := account.SendText(WithOutgoingMessageKey(context.Background(), "local-key"), "chat-direct-2", "buyer", "Web 人工"); err != nil {
		t.Fatalf("Web 人工 SendText err=%v", err)
	}
	// last 是最后一条观察，必须是 local 来源的直接旁路。
	last := handler.messages[len(handler.messages)-1]
	if !last.DirectObservation || last.Origin != OutgoingOriginLocal {
		t.Fatalf("Web 人工直接旁路观察=%+v", last)
	}
}
