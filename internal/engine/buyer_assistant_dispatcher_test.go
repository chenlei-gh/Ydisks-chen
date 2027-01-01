package engine

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
)

// fakeDispatcherHandler 同时实现 Handler、会话角色仓储与本地商品归属端口，供分发器互斥测试注入确定结论。
// 所有调用均在 deliverAggregateRound 的同步路径内发生，无并发访问，不需要额外锁。
type fakeDispatcherHandler struct {
	// session 是 ChatSessionRole 返回的本地角色结论快照。
	session db.ChatSession
	// owned 是 ItemBelongsToAccount 返回的商品归属结论。
	owned bool
	// chatCalls 是 HandleChatMessage 被调用的累计次数。
	chatCalls int
}

// HandleChatMessage 记录聊天旁路调用次数并放行，模拟消息已成功落库。
func (h *fakeDispatcherHandler) HandleChatMessage(ctx context.Context, m ChatMessage) error {
	h.chatCalls++
	return nil
}

// HandleSystemEvent 空实现满足 Handler 接口，本测试不注入系统事件。
func (h *fakeDispatcherHandler) HandleSystemEvent(ctx context.Context, task automation.Task) error {
	return nil
}

// OnPasswordLoginRefresh 空实现满足 Handler 接口，恒不触发续期。
func (h *fakeDispatcherHandler) OnPasswordLoginRefresh(ctx context.Context, cookieID string) bool {
	return false
}

// OnAccountAlert 空实现满足 Handler 接口，不产生告警副作用。
func (h *fakeDispatcherHandler) OnAccountAlert(ctx context.Context, cookieID, level, title, body string) {
}

// ChatSessionRole 返回预置的角色结论，供 canAutoReply 判断买卖身份与人工接管模式。
func (h *fakeDispatcherHandler) ChatSessionRole(ctx context.Context, accountID, chatID, itemID string) (db.ChatSession, error) {
	return h.session, nil
}

// SaveChatSessionRole 空实现满足角色仓储接口；本测试的角色结论均已预置，不会走到写回分支。
func (h *fakeDispatcherHandler) SaveChatSessionRole(ctx context.Context, accountID, chatID, itemID, accountRole, buyerUserID, sellerUserID, roleSource string) error {
	return nil
}

// ItemBelongsToAccount 返回预置的本地商品归属结论。
func (h *fakeDispatcherHandler) ItemBelongsToAccount(ctx context.Context, accountID, itemID string) (bool, error) {
	return h.owned, nil
}

// fakeBuyerAssistantHandler 记录分发器交给买家采购助手的入站与回显调用次数。
type fakeBuyerAssistantHandler struct {
	// incomingCalls 是 HandleIncoming 被调用的累计次数。
	incomingCalls int
	// outgoingCalls 是 HandleExternalOutgoing 被调用的累计次数。
	outgoingCalls int
}

// HandleIncoming 记录一次入站转交并返回 nil，模拟采购助手正常接纳。
func (f *fakeBuyerAssistantHandler) HandleIncoming(ctx context.Context, m ChatMessage) error {
	f.incomingCalls++
	return nil
}

// HandleExternalOutgoing 记录一次自身回显观察。
func (f *fakeBuyerAssistantHandler) HandleExternalOutgoing(ctx context.Context, m OutgoingChatMessage) {
	f.outgoingCalls++
}

// fakeDispatcherAPIReplier 记录卖家回复链是否真正执行到 API 解析优先级；返回 nil 结果表示未命中规则。
type fakeDispatcherAPIReplier struct {
	// calls 是 Reply 被调用的累计次数。
	calls int
}

// Reply 记录调用并返回空结果，证明 reply.Handle 已被执行且不触发真实发送。
func (f *fakeDispatcherAPIReplier) Reply(ctx context.Context, m ChatMessage) (*ReplyResult, error) {
	f.calls++
	return nil, nil
}

// buyerDispatcherHarness 聚合分发器互斥测试的全部假依赖，便于子用例断言各链路调用次数。
type buyerDispatcherHarness struct {
	// dispatcher 是被测的消息分发器指针。
	dispatcher *messageDispatcher
	// handler 是注入的聊天旁路与角色仓储假处理器。
	handler *fakeDispatcherHandler
	// buyer 是记录转交次数的假采购助手入口。
	buyer *fakeBuyerAssistantHandler
	// api 是记录卖家回复链执行次数的假 API 回复器。
	api *fakeDispatcherAPIReplier
}

// newBuyerDispatcherHarness 构造隔离分发器：真实临时 Store 支撑 ReplyService，生命周期登记恒接纳，
// session 与 owned 决定 canAutoReply 的本地事实结论。
func newBuyerDispatcherHarness(t *testing.T, session db.ChatSession, owned bool) *buyerDispatcherHarness {
	t.Helper()
	// store 与 cleanup 是 ReplyService 所需的临时数据库及其关闭函数。
	store, cleanup := newAIStore(t)
	t.Cleanup(cleanup)
	// logger 把分发日志丢弃，避免污染测试输出。
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// handler 预置角色结论与商品归属。
	handler := &fakeDispatcherHandler{session: session, owned: owned}
	// buyer 记录采购助手转交次数。
	buyer := &fakeBuyerAssistantHandler{}
	// api 记录卖家回复链执行次数。
	api := &fakeDispatcherAPIReplier{}
	// reply 是真实卖家回复服务；delivery 与 ai 为空时未命中规则不会发送。
	reply := NewReplyService("buyer-acc", store, nil, api, nil, logger)
	// d 是组装完成的分发器值，取地址供同包直接调用未导出投递方法。
	d := newMessageDispatcher(messageDispatcherConfig{
		CookieID:      "buyer-acc",
		CurrentCookie: func() string { return "unb=10001" },
		CurrentHandler: func() Handler {
			return handler
		},
		Reply:          reply,
		BuyerAssistant: buyer,
		Logger:         logger,
		BeginTask: func() (context.Context, func(), bool) {
			return context.Background(), func() {}, true
		},
	})
	return &buyerDispatcherHarness{dispatcher: &d, handler: handler, buyer: buyer, api: api}
}

// TestBuyerAssistantDispatcherExclusivity 验证分发器双身份互斥：允许卖家自动回复时只走 reply.Handle，
// 禁止自动回复（buyer 角色或人工接管）时才把消息转交买家采购助手，两条链路绝不同时执行。
func TestBuyerAssistantDispatcherExclusivity(t *testing.T) {
	t.Run("卖家自动回复放行只走回复链", func(t *testing.T) {
		// h 是本子用例的分发器夹具：seller 角色、自动模式、商品归属成立且卖家即自身 unb。
		h := newBuyerDispatcherHarness(t, db.ChatSession{
			AccountRole: "seller", SellerUserID: "10001", AutoReplyMode: "auto",
		}, true)
		// msg 是携带本地商品标识的入站聚合消息。
		msg := ChatMessage{
			AccountID: "buyer-acc", CookieStr: "unb=10001", ChatID: "chat-1",
			SenderUserID: "seller-9", Text: "你好，还在吗", MessageID: "msg-1", ItemID: "item-1",
		}
		// delivered 是本轮投递结果，生命周期接纳后应为 true。
		delivered := h.dispatcher.deliverAggregateRound("chat-1", msg)
		if !delivered {
			t.Fatal("生命周期接纳后投递应返回 true")
		}
		if h.handler.chatCalls != 1 {
			t.Fatalf("聊天旁路应恰好执行一次，实际 %d 次", h.handler.chatCalls)
		}
		if h.api.calls != 1 {
			t.Fatalf("卖家回复链应恰好执行一次，实际 %d 次", h.api.calls)
		}
		if h.buyer.incomingCalls != 0 {
			t.Fatalf("自动回复放行时不应转交采购助手，实际 %d 次", h.buyer.incomingCalls)
		}
	})
	t.Run("buyer角色禁止自动回复转交采购助手", func(t *testing.T) {
		// h 是本子用例的分发器夹具：buyer 角色具有最高优先级，直接禁止卖家自动回复。
		h := newBuyerDispatcherHarness(t, db.ChatSession{
			AccountRole: "buyer", SellerUserID: "seller-9", AutoReplyMode: "auto",
		}, true)
		// msg 是携带本地商品标识的入站聚合消息。
		msg := ChatMessage{
			AccountID: "buyer-acc", CookieStr: "unb=10001", ChatID: "chat-1",
			SenderUserID: "seller-9", Text: "成色怎么样", MessageID: "msg-1", ItemID: "item-1",
		}
		// delivered 是本轮投递结果。
		delivered := h.dispatcher.deliverAggregateRound("chat-1", msg)
		if !delivered {
			t.Fatal("生命周期接纳后投递应返回 true")
		}
		if h.handler.chatCalls != 1 {
			t.Fatalf("聊天旁路应恰好执行一次，实际 %d 次", h.handler.chatCalls)
		}
		if h.api.calls != 0 {
			t.Fatalf("buyer 角色不应执行卖家回复链，实际 %d 次", h.api.calls)
		}
		if h.buyer.incomingCalls != 1 {
			t.Fatalf("buyer 角色应恰好转交采购助手一次，实际 %d 次", h.buyer.incomingCalls)
		}
	})
	t.Run("人工接管模式禁止自动回复转交采购助手", func(t *testing.T) {
		// h 是本子用例的分发器夹具：即使是 seller 角色，manual 模式也禁止自动回复。
		h := newBuyerDispatcherHarness(t, db.ChatSession{
			AccountRole: "seller", SellerUserID: "10001", AutoReplyMode: "manual",
		}, true)
		// msg 是携带本地商品标识的入站聚合消息。
		msg := ChatMessage{
			AccountID: "buyer-acc", CookieStr: "unb=10001", ChatID: "chat-1",
			SenderUserID: "seller-9", Text: "成色怎么样", MessageID: "msg-1", ItemID: "item-1",
		}
		// delivered 是本轮投递结果。
		delivered := h.dispatcher.deliverAggregateRound("chat-1", msg)
		if !delivered {
			t.Fatal("生命周期接纳后投递应返回 true")
		}
		if h.api.calls != 0 {
			t.Fatalf("manual 模式不应执行卖家回复链，实际 %d 次", h.api.calls)
		}
		if h.buyer.incomingCalls != 1 {
			t.Fatalf("manual 模式应恰好转交采购助手一次，实际 %d 次", h.buyer.incomingCalls)
		}
	})
}
