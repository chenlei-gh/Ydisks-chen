package engine

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// TestBuyerAssistantSafetyValves 逐分支验证本地安全阀：拦截时不发送、暂停原因与通知分类正确，放行时正常发送。
func TestBuyerAssistantSafetyValves(t *testing.T) {
	// cases 枚举安全阀各分支；wantReason 为空表示期望放行发送。
	cases := []struct {
		// name 是子用例名称。
		name string
		// budgetCents 是本用例的心理预算分值。
		budgetCents int64
		// allowOffer 是本用例的出价授权开关。
		allowOffer bool
		// replyText 是模型拟发送的回复正文。
		replyText string
		// wantReason 是期望的拦截原因码，空串表示放行。
		wantReason string
	}{
		{name: "预算分值泄露", budgetCents: 150000, allowOffer: true, replyText: "最多 150000", wantReason: "budget_leak_blocked"},
		{name: "预算元金额泄露", budgetCents: 150000, allowOffer: true, replyText: "预算 1500 元", wantReason: "budget_leak_blocked"},
		{name: "手机号拦截", budgetCents: 150000, allowOffer: true, replyText: "电话 13800138000", wantReason: "contact_info_blocked"},
		{name: "微信号拦截", budgetCents: 150000, allowOffer: true, replyText: "加微信 abcdefg123", wantReason: "contact_info_blocked"},
		{name: "普通价格不误判联系方式", budgetCents: 150000, allowOffer: true, replyText: "1399元可以吗", wantReason: ""},
		{name: "下单付款承诺拦截", budgetCents: 150000, allowOffer: true, replyText: "我直接拍下付款", wantReason: "order_promise_blocked"},
		{name: "未授权出价拦截", budgetCents: 150000, allowOffer: false, replyText: "我出 1200", wantReason: "offer_disabled"},
		{name: "出价超预算拦截", budgetCents: 150000, allowOffer: true, replyText: "我出 1600", wantReason: "offer_over_budget"},
		{name: "预算内出价放行", budgetCents: 150000, allowOffer: true, replyText: "我出 1300", wantReason: ""},
	}
	// tc 是当前安全阀分支用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// f 是每个分支独享的隔离夹具，避免状态相互污染。
			f := newBuyerAssistantFixture(t, tc.budgetCents, tc.allowOffer, 8, 0)
			// decision 是注入的模型回复决策。
			decision := buyerAssistantDecision{Action: "reply", ReplyText: tc.replyText, Summary: "沟通中"}
			f.transport.respond = func(call int) (*http.Response, error) {
				return buyerModelResponse(buyerDecisionContent(t, decision)), nil
			}
			f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
			// got 是底层模型 HTTP 请求的累计次数。
			if got := f.transport.callCount(); got != 1 {
				t.Fatalf("模型应恰好调用 1 次，实际 %d 次", got)
			}
			// cfg 是决策后的最新配置。
			cfg := f.current(t)
			// records 是全部通知快照。
			records := f.notifier.snapshot()
			if tc.wantReason == "" {
				// sent 是放行后平台确认发送的文本。
				sent := f.delivery.texts()
				if len(sent) != 1 || sent[0] != tc.replyText {
					t.Fatalf("放行文本不符: %v", sent)
				}
				if cfg.Status != db.BuyerAssistantStatusActive || cfg.UsedRounds != 1 {
					t.Fatalf("放行后状态不符: %+v", cfg)
				}
				if len(records) != 0 {
					t.Fatalf("放行不应发通知，实际 %d 条", len(records))
				}
				return
			}
			// got 是平台确认发送的文本条数。
			if got := len(f.delivery.texts()); got != 0 {
				t.Fatalf("拦截后不应发送文本，实际 %d 条", got)
			}
			if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != tc.wantReason {
				t.Fatalf("拦截状态不符: status=%s reason=%s，期望 %s", cfg.Status, cfg.PauseReason, tc.wantReason)
			}
			if len(records) != 1 || records[0].kind != tc.wantReason {
				t.Fatalf("拦截通知不符: %+v，期望分类 %s", records, tc.wantReason)
			}
		})
	}
}

// TestBuyerAssistantWaitIdempotencyAndKeyRetention 验证 wait 只写记忆不发送、同键重投不再调模型，
// 且后续 pause/finish 不会把 last_inbound_key 回退为旧值。
func TestBuyerAssistantWaitIdempotencyAndKeyRetention(t *testing.T) {
	// f 使用默认 8 轮上限与零节流。
	f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
	// decision 是 wait 决策，携带新事实与卖家报价。
	decision := buyerAssistantDecision{Action: "wait", ConfirmedFacts: []string{"卖家说九成新"}, QuotedPriceCents: 139900, Summary: "等待卖家补充"}
	f.transport.respond = func(call int) (*http.Response, error) {
		return buyerModelResponse(buyerDecisionContent(t, decision)), nil
	}
	f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
	// cfg 是 wait 后的最新配置。
	cfg := f.current(t)
	if cfg.Status != db.BuyerAssistantStatusActive || cfg.UsedRounds != 0 {
		t.Fatalf("wait 不应发送或增加轮次: %+v", cfg)
	}
	// got 是平台确认发送的文本条数。
	if got := len(f.delivery.texts()); got != 0 {
		t.Fatalf("wait 不应发送文本，实际 %d 条", got)
	}
	if cfg.LastInboundKey != "msg-1" || cfg.QuotedPriceCents != 139900 {
		t.Fatalf("wait 记忆写入不符: %+v", cfg)
	}
	if !strings.Contains(cfg.ConfirmedFactsJSON, "卖家说九成新") {
		t.Fatalf("wait 事实未入库: %s", cfg.ConfirmedFactsJSON)
	}
	// 同一 MessageID 重投：幂等键已认领，模型次数不得增加。
	f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
	// got 是底层模型 HTTP 请求的累计次数。
	if got := f.transport.callCount(); got != 1 {
		t.Fatalf("同键重投不应再调模型，实际 %d 次", got)
	}
	// ctx 是后续状态写入共用的上下文。
	ctx := context.Background()
	// pauseChanged 与 pauseErr 是带摘要暂停的写入结果；lastInboundKey 传空应保留已认领键。
	pauseChanged, pauseErr := f.store.BuyerAssistant.PauseBuyerAssistantState(ctx, "buyer-acc", "chat-1", "manual_takeover", "人工接管", "", time.Now().Unix())
	if pauseErr != nil || !pauseChanged {
		t.Fatalf("暂停写入失败: changed=%v err=%v", pauseChanged, pauseErr)
	}
	cfg = f.current(t)
	if cfg.LastInboundKey != "msg-1" {
		t.Fatalf("pause 后 last_inbound_key 回退: %s", cfg.LastInboundKey)
	}
	// finishChanged 与 finishErr 是从 paused 收口到 completed 的写入结果。
	finishChanged, finishErr := f.store.BuyerAssistant.FinishBuyerAssistant(ctx, "buyer-acc", "chat-1", db.BuyerAssistantStatusCompleted, "ai_completed", "收尾", "", time.Now().Unix())
	if finishErr != nil || !finishChanged {
		t.Fatalf("终态写入失败: changed=%v err=%v", finishChanged, finishErr)
	}
	cfg = f.current(t)
	if cfg.Status != db.BuyerAssistantStatusCompleted || cfg.LastInboundKey != "msg-1" {
		t.Fatalf("finish 后状态或幂等键不符: %+v", cfg)
	}
}

// TestBuyerAssistantHandoffAndNeedsHuman 验证 handoff 动作与 needs_human 标记均不发送文本，只暂停并通知一次。
func TestBuyerAssistantHandoffAndNeedsHuman(t *testing.T) {
	t.Run("action为handoff", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		// decision 携带 reply_text，但 handoff 分支绝不允许发送。
		decision := buyerAssistantDecision{Action: "handoff", ReplyText: "不应发送的文本", Summary: "需要人工拍板"}
		f.transport.respond = func(call int) (*http.Response, error) {
			return buyerModelResponse(buyerDecisionContent(t, decision)), nil
		}
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// got 是平台确认发送的文本条数。
		if got := len(f.delivery.texts()); got != 0 {
			t.Fatalf("handoff 不应发送文本，实际 %d 条", got)
		}
		// cfg 是暂停后的最新配置。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "needs_human" {
			t.Fatalf("handoff 状态不符: %+v", cfg)
		}
		// records 是通知快照，应恰好一条 needs_human。
		records := f.notifier.snapshot()
		if len(records) != 1 || records[0].kind != "needs_human" {
			t.Fatalf("handoff 通知不符: %+v", records)
		}
		// 已暂停后不同 MessageID 入站被准入门拦截，不重复调模型或刷通知。
		f.runIncoming(t, f.incoming("msg-2", "再问问"))
		// got 是底层模型 HTTP 请求的累计次数。
		if got := f.transport.callCount(); got != 1 {
			t.Fatalf("暂停后不应再调模型，实际 %d 次", got)
		}
		// got 是已发出的通知条数。
		if got := len(f.notifier.snapshot()); got != 1 {
			t.Fatalf("暂停后不应重复通知，实际 %d 条", got)
		}
	})
	t.Run("needs_human标记", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		// decision 动作仍是 reply，但 needs_human 为真必须优先暂停。
		decision := buyerAssistantDecision{Action: "reply", ReplyText: "安全文本", NeedsHuman: true, Summary: "拿不准"}
		f.transport.respond = func(call int) (*http.Response, error) {
			return buyerModelResponse(buyerDecisionContent(t, decision)), nil
		}
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// got 是平台确认发送的文本条数。
		if got := len(f.delivery.texts()); got != 0 {
			t.Fatalf("needs_human 不应发送文本，实际 %d 条", got)
		}
		// cfg 是暂停后的最新配置。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "needs_human" {
			t.Fatalf("needs_human 状态不符: %+v", cfg)
		}
	})
}

// TestBuyerAssistantTerminalActions 验证 completed（带/不带文本）与 stop 的状态收口、通知分类及终态后的入站门。
func TestBuyerAssistantTerminalActions(t *testing.T) {
	t.Run("completed不带文本", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		// decision 是不带收尾文本的 completed。
		decision := buyerAssistantDecision{Action: "completed", Summary: "目标已达成"}
		f.transport.respond = func(call int) (*http.Response, error) {
			return buyerModelResponse(buyerDecisionContent(t, decision)), nil
		}
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// got 是平台确认发送的文本条数。
		if got := len(f.delivery.texts()); got != 0 {
			t.Fatalf("空文本 completed 不应发送，实际 %d 条", got)
		}
		// cfg 是收口后的最新配置。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusCompleted || cfg.PauseReason != "ai_completed" {
			t.Fatalf("completed 状态不符: %+v", cfg)
		}
		// records 应恰好一条 completed 通知。
		records := f.notifier.snapshot()
		if len(records) != 1 || records[0].kind != "completed" {
			t.Fatalf("completed 通知不符: %+v", records)
		}
		// 终态后不同 MessageID 入站不再调模型。
		f.runIncoming(t, f.incoming("msg-2", "再问问"))
		// got 是底层模型 HTTP 请求的累计次数。
		if got := f.transport.callCount(); got != 1 {
			t.Fatalf("终态后不应再调模型，实际 %d 次", got)
		}
	})
	t.Run("completed带安全文本", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		// decision 携带礼貌收尾文本，应先发送再收口。
		decision := buyerAssistantDecision{Action: "completed", ReplyText: "谢谢，那就这样", Summary: "目标已达成"}
		f.transport.respond = func(call int) (*http.Response, error) {
			return buyerModelResponse(buyerDecisionContent(t, decision)), nil
		}
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// sent 是先于终态写入发出的收尾文本。
		sent := f.delivery.texts()
		if len(sent) != 1 || sent[0] != "谢谢，那就这样" {
			t.Fatalf("收尾文本不符: %v", sent)
		}
		// cfg 是发送并收口后的最新配置。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusCompleted || cfg.PauseReason != "ai_completed" || cfg.UsedRounds != 1 {
			t.Fatalf("带文本 completed 状态不符: %+v", cfg)
		}
		// records 应恰好一条 completed 通知。
		records := f.notifier.snapshot()
		if len(records) != 1 || records[0].kind != "completed" {
			t.Fatalf("completed 通知不符: %+v", records)
		}
	})
	t.Run("stop终止", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		// decision 是 stop 终止决策。
		decision := buyerAssistantDecision{Action: "stop", Summary: "卖家拒绝沟通"}
		f.transport.respond = func(call int) (*http.Response, error) {
			return buyerModelResponse(buyerDecisionContent(t, decision)), nil
		}
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// got 是平台确认发送的文本条数。
		if got := len(f.delivery.texts()); got != 0 {
			t.Fatalf("stop 不应发送文本，实际 %d 条", got)
		}
		// cfg 是终止后的最新配置。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusStopped || cfg.PauseReason != "ai_stop" {
			t.Fatalf("stop 状态不符: %+v", cfg)
		}
		// records 应恰好一条 stopped 通知。
		records := f.notifier.snapshot()
		if len(records) != 1 || records[0].kind != "stopped" {
			t.Fatalf("stop 通知不符: %+v", records)
		}
		// 终态后不同 MessageID 入站不再调模型。
		f.runIncoming(t, f.incoming("msg-2", "再问问"))
		// got 是底层模型 HTTP 请求的累计次数。
		if got := f.transport.callCount(); got != 1 {
			t.Fatalf("终态后不应再调模型，实际 %d 次", got)
		}
	})
}

// TestBuyerAssistantVerifyBlocksConcurrentTakeover 是核心安全测试：模型请求阻塞期间发生人工接管（代数变更），
// 放行后发送锁内 verify 必须拦截，平台零发送，且暂停原因不被 ai_error 覆盖。
func TestBuyerAssistantVerifyBlocksConcurrentTakeover(t *testing.T) {
	// cases 枚举两种改写代数的落库方式。
	cases := []struct {
		// name 是子用例名称。
		name string
		// pause 在模型阻塞期间执行状态暂停，模拟已落库的人工接管。
		pause func(t *testing.T, f *buyerAssistantFixture)
		// wantReason 是期望保留的暂停原因。
		wantReason string
	}{
		{
			name: "PauseManual人工接管",
			pause: func(t *testing.T, f *buyerAssistantFixture) {
				// changed 与 err 是人工接管暂停的写入结果。
				changed, err := f.store.BuyerAssistant.PauseBuyerAssistantManual(context.Background(), "buyer-acc", "chat-1", "manual_takeover", time.Now().Unix())
				if err != nil || !changed {
					t.Fatalf("人工接管写入失败: changed=%v err=%v", changed, err)
				}
			},
			wantReason: "manual_takeover",
		},
		{
			name: "PauseState状态暂停",
			pause: func(t *testing.T, f *buyerAssistantFixture) {
				// changed 与 err 是状态暂停的写入结果，同样递增代数。
				changed, err := f.store.BuyerAssistant.PauseBuyerAssistantState(context.Background(), "buyer-acc", "chat-1", "send_uncertain", "结果不确定", "", time.Now().Unix())
				if err != nil || !changed {
					t.Fatalf("状态暂停写入失败: changed=%v err=%v", changed, err)
				}
			},
			wantReason: "send_uncertain",
		},
	}
	// tc 是当前并发接管用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// f 是本子用例的隔离夹具。
			f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
			// content 在测试主 goroutine 预先序列化，避免响应闭包内调用 t。
			content := buyerDecisionContent(t, buyerAssistantDecision{Action: "reply", ReplyText: "好的，想了解成色如何", Summary: "沟通中"})
			// startedCh 通知主 goroutine 模型请求已开始；带缓冲防止响应闭包阻塞。
			startedCh := make(chan struct{}, 1)
			// releaseCh 由主 goroutine 关闭后才放行模型响应。
			releaseCh := make(chan struct{})
			f.transport.respond = func(call int) (*http.Response, error) {
				startedCh <- struct{}{}
				<-releaseCh
				return buyerModelResponse(content), nil
			}
			// doneCh 收集入站处理返回值。
			doneCh := make(chan error, 1)
			// 入站处理放入独立 goroutine，使模型请求可被主 goroutine 阻塞观察。
			go func() {
				doneCh <- f.assistant.HandleIncoming(context.Background(), f.incoming("msg-1", "成色怎么样"))
			}()
			select {
			case <-startedCh:
			case <-time.After(5 * time.Second):
				t.Fatal("模型请求未在期限内开始")
			}
			tc.pause(t, f)
			close(releaseCh)
			// handleErr 保存入站处理返回值。
			var handleErr error
			select {
			case handleErr = <-doneCh:
			case <-time.After(5 * time.Second):
				t.Fatal("HandleIncoming 未在期限内返回")
			}
			if handleErr != nil {
				t.Fatalf("HandleIncoming 返回意外错误: %v", handleErr)
			}
			// got 是平台确认发送的文本条数。
			if got := len(f.delivery.texts()); got != 0 {
				t.Fatalf("verify 拦截后平台不应发送，实际 %d 条", got)
			}
			// got 是发送前锁内复核的累计次数。
			if got := f.delivery.verifyCount(); got != 1 {
				t.Fatalf("verify 应恰好执行 1 次，实际 %d 次", got)
			}
			// cfg 是最终配置：暂停原因必须保留人工接管分类，不被 ai_error 覆盖。
			cfg := f.current(t)
			if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != tc.wantReason {
				t.Fatalf("接管状态被覆盖: status=%s reason=%s，期望 %s", cfg.Status, cfg.PauseReason, tc.wantReason)
			}
			if cfg.Generation != f.cfg.Generation+1 {
				t.Fatalf("代数应恰好递增 1: 初始 %d 当前 %d", f.cfg.Generation, cfg.Generation)
			}
			// store 层暂停与 stale 丢弃均不发通知。
			if got := len(f.notifier.snapshot()); got != 0 {
				t.Fatalf("该路径不应发通知，实际 %d 条", got)
			}
		})
	}
}

// TestBuyerAssistantExternalOutgoing 验证自身回显识别：AI 回显一次性消费不暂停，重复回显或非 AI 文本触发人工接管，
// 非 active 状态绝不改写为 manual_takeover。
func TestBuyerAssistantExternalOutgoing(t *testing.T) {
	t.Run("AI回显一次性消费", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// echo 是与已发 AI 文本完全一致的自身回显。
		echo := OutgoingChatMessage{AccountID: "buyer-acc", ChatID: "chat-1", Text: "好的，想了解成色如何", MessageType: "text"}
		f.assistant.HandleExternalOutgoing(context.Background(), echo)
		// cfg 验证首次回显被消费后仍 active。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusActive {
			t.Fatalf("AI 回显不应暂停: %+v", cfg)
		}
		// got 是已发出的通知条数。
		if got := len(f.notifier.snapshot()); got != 0 {
			t.Fatalf("AI 回显不应发通知，实际 %d 条", got)
		}
		// 同一条回显第二次到达：内存标记已被一次性消费，视为人工发送。
		f.assistant.HandleExternalOutgoing(context.Background(), echo)
		cfg = f.current(t)
		if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "manual_takeover" {
			t.Fatalf("重复回显应触发人工接管: %+v", cfg)
		}
		// records 应恰好一条 manual_takeover 通知。
		records := f.notifier.snapshot()
		if len(records) != 1 || records[0].kind != "manual_takeover" {
			t.Fatalf("人工接管通知不符: %+v", records)
		}
	})
	t.Run("非AI文本触发接管", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// manual 是与 AI 文本不同的新出站文本。
		manual := OutgoingChatMessage{AccountID: "buyer-acc", ChatID: "chat-1", Text: "人工补充说明", MessageType: "text"}
		f.assistant.HandleExternalOutgoing(context.Background(), manual)
		// cfg 验证非 AI 文本触发人工接管。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "manual_takeover" {
			t.Fatalf("非 AI 文本应触发人工接管: %+v", cfg)
		}
	})
	t.Run("非active状态不改写", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		// changed 与 pauseErr 预置 send_uncertain 暂停。
		changed, pauseErr := f.store.BuyerAssistant.PauseBuyerAssistantState(context.Background(), "buyer-acc", "chat-1", "send_uncertain", "结果不确定", "", time.Now().Unix())
		if pauseErr != nil || !changed {
			t.Fatalf("预置暂停失败: changed=%v err=%v", changed, pauseErr)
		}
		// manual 是暂停后到达的不同出站文本。
		manual := OutgoingChatMessage{AccountID: "buyer-acc", ChatID: "chat-1", Text: "人工消息", MessageType: "text"}
		f.assistant.HandleExternalOutgoing(context.Background(), manual)
		// cfg 验证 send_uncertain 不被改写为 manual_takeover。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "send_uncertain" {
			t.Fatalf("非 active 状态被改写: %+v", cfg)
		}
		// got 是已发出的通知条数。
		if got := len(f.notifier.snapshot()); got != 0 {
			t.Fatalf("非 active 回显不应发通知，实际 %d 条", got)
		}
	})
	t.Run("非文本类型触发接管", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// image 是非文本类型的自身回显，无法与 AI 文本匹配。
		image := OutgoingChatMessage{AccountID: "buyer-acc", ChatID: "chat-1", Text: "[图片]", MessageType: "image"}
		f.assistant.HandleExternalOutgoing(context.Background(), image)
		// cfg 验证非文本回显触发人工接管。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "manual_takeover" {
			t.Fatalf("非文本回显应触发人工接管: %+v", cfg)
		}
	})
}
