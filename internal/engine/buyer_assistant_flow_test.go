package engine

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// buyerErrorResponse 构造指定状态码的模型错误响应，body 为 JSON 错误原文，供重试与失败分类用例注入。
func buyerErrorResponse(status int, body string) *http.Response {
	// header 标记 JSON 内容类型，与真实模型服务错误响应一致。
	header := make(http.Header)
	header.Set("Content-Type", "application/json")
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body))}
}

// TestBuyerAssistantMaxRounds 验证轮次配额：发送成功后达到上限自动收口为 completed，入口发现配额已耗尽时直接收口且不调模型。
func TestBuyerAssistantMaxRounds(t *testing.T) {
	t.Run("发送后达到上限自动收口", func(t *testing.T) {
		// f 是本子用例的隔离夹具，轮次上限为 1。
		f := newBuyerAssistantFixture(t, 150000, false, 1, 0)
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// cfg 是首轮发送后的最新配置，应已收口为完成态。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusCompleted || cfg.PauseReason != "max_rounds_reached" {
			t.Fatalf("达到轮次上限应收口为 completed/max_rounds_reached: %+v", cfg)
		}
		if cfg.UsedRounds != 1 {
			t.Fatalf("已用轮次应为 1，实际 %d", cfg.UsedRounds)
		}
		// got 是平台确认发送的文本条数。
		if got := len(f.delivery.texts()); got != 1 {
			t.Fatalf("应恰好发送 1 条文本，实际 %d 条", got)
		}
		// notices 是全部通知快照，完成收口应发一条 completed 通知。
		notices := f.notifier.snapshot()
		if len(notices) != 1 || notices[0].kind != "completed" {
			t.Fatalf("应恰好发一条 completed 通知: %+v", notices)
		}
		// 终态后再次入站：不应再调模型或发送。
		f.runIncoming(t, f.incoming("msg-2", "还在吗"))
		// got 是底层模型 HTTP 请求的累计次数。
		if got := f.transport.callCount(); got != 1 {
			t.Fatalf("终态后不应再调模型，累计 %d 次", got)
		}
		// got 是平台确认发送的文本条数。
		if got := len(f.delivery.texts()); got != 1 {
			t.Fatalf("终态后不应再发送，累计 %d 条", got)
		}
	})
	t.Run("入口发现配额已耗尽直接收口", func(t *testing.T) {
		// f 是本子用例的隔离夹具，轮次上限为 1。
		f := newBuyerAssistantFixture(t, 150000, false, 1, 0)
		// 预先把已用轮次置满，模拟历史运行已消耗全部配额但状态仍 active。
		if _, execErr := f.store.DB.ExecContext(context.Background(),
			`UPDATE buyer_assistant_sessions SET used_rounds=1 WHERE cookie_id='buyer-acc' AND chat_id='chat-1'`); execErr != nil {
			t.Fatalf("预置已用轮次失败: %v", execErr)
		}
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// cfg 验证入口直接收口，不经过模型。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusCompleted || cfg.PauseReason != "max_rounds_reached" {
			t.Fatalf("入口配额耗尽应收口为 completed/max_rounds_reached: %+v", cfg)
		}
		// got 是底层模型 HTTP 请求的累计次数。
		if got := f.transport.callCount(); got != 0 {
			t.Fatalf("入口收口不应调模型，实际 %d 次", got)
		}
		// got 是平台确认发送的文本条数。
		if got := len(f.delivery.texts()); got != 0 {
			t.Fatalf("入口收口不应发送，实际 %d 条", got)
		}
	})
}

// TestBuyerAssistantMinIntervalThrottle 验证最小发送间隔：第二次入站必须真实等待节流窗口，且节流期间取消上下文能立即退出且不调模型。
func TestBuyerAssistantMinIntervalThrottle(t *testing.T) {
	t.Run("节流等待后正常发送", func(t *testing.T) {
		// f 是本子用例的隔离夹具，最小间隔 60 毫秒。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 60)
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// start 记录第二次入站开始前的时刻，用于断言节流确实等待。
		start := time.Now()
		f.runIncoming(t, f.incoming("msg-2", "电池健康度多少"))
		// elapsed 是第二次入站的实际耗时，节流窗口剩余约 60 毫秒，放宽到 50 毫秒避免时钟抖动。
		elapsed := time.Since(start)
		if elapsed < 50*time.Millisecond {
			t.Fatalf("第二次入站应等待节流窗口，实际仅耗时 %v", elapsed)
		}
		// got 是底层模型 HTTP 请求的累计次数。
		if got := f.transport.callCount(); got != 2 {
			t.Fatalf("两次入站应各调一次模型，实际 %d 次", got)
		}
		// got 是平台确认发送的文本条数。
		if got := len(f.delivery.texts()); got != 2 {
			t.Fatalf("两次入站应各发送一条，实际 %d 条", got)
		}
		// cfg 验证两轮均已计数。
		cfg := f.current(t)
		if cfg.UsedRounds != 2 || cfg.Status != db.BuyerAssistantStatusActive {
			t.Fatalf("两轮后应仍 active 且已用 2 轮: %+v", cfg)
		}
	})
	t.Run("节流期间取消上下文立即退出", func(t *testing.T) {
		// f 是本子用例的隔离夹具，最小间隔 5 秒，确保第二次入站必然停留在节流等待中。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 5000)
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// ctx2 与 cancel 控制第二次入站的生命周期，节流期间主动取消。
		ctx2, cancel := context.WithCancel(context.Background())
		defer cancel()
		// doneCh 接收第二次入站的返回值，带缓冲避免 goroutine 泄漏。
		doneCh := make(chan error, 1)
		go func() {
			doneCh <- f.assistant.HandleIncoming(ctx2, f.incoming("msg-2", "电池健康度多少"))
		}()
		// 等待 20 毫秒确保第二次入站已进入节流定时器，再取消。
		time.Sleep(20 * time.Millisecond)
		cancel()
		// handleErr 接收取消后的入站返回值，约定为 nil。
		var handleErr error
		select {
		case handleErr = <-doneCh:
			if handleErr != nil {
				t.Fatalf("取消后 HandleIncoming 应返回 nil，实际 %v", handleErr)
			}
		case <-time.After(time.Second):
			t.Fatal("取消后 HandleIncoming 未在 1 秒内返回")
		}
		// got 是底层模型 HTTP 请求的累计次数。
		if got := f.transport.callCount(); got != 1 {
			t.Fatalf("节流取消后不应调模型，累计 %d 次", got)
		}
		// got 是平台确认发送的文本条数。
		if got := len(f.delivery.texts()); got != 1 {
			t.Fatalf("节流取消后不应新增发送，累计 %d 条", got)
		}
	})
}

// TestBuyerAssistantAIRetryAndErrors 验证模型错误处理：可重试错误恰好尝试上限次数，配置缺失零网络调用，失败分类映射正确暂停原因。
func TestBuyerAssistantAIRetryAndErrors(t *testing.T) {
	t.Run("首次500第二次200恰好两次底层请求", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		f.transport.respond = func(call int) (*http.Response, error) {
			if call == 1 {
				return buyerErrorResponse(http.StatusInternalServerError, `{"error":{"message":"temporary","type":"server_error"}}`), nil
			}
			return buyerModelResponse(buyerDecisionContent(t, buyerAssistantDecision{
				Action: "reply", ReplyText: "好的，想了解成色如何", Summary: "沟通中",
			})), nil
		}
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// got 是底层模型 HTTP 请求的累计次数。
		if got := f.transport.callCount(); got != 2 {
			t.Fatalf("首次 500 后应恰好重试一次，底层共 %d 次", got)
		}
		// texts 验证重试成功后正常发送。
		texts := f.delivery.texts()
		if len(texts) != 1 || texts[0] != "好的，想了解成色如何" {
			t.Fatalf("重试成功后应发送一条正确文本: %v", texts)
		}
		// cfg 验证重试成功不暂停。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusActive || cfg.UsedRounds != 1 {
			t.Fatalf("重试成功应保持 active 且计数 1: %+v", cfg)
		}
	})
	t.Run("持续500达到最大尝试次数后暂停ai_error", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		f.transport.respond = func(call int) (*http.Response, error) {
			return buyerErrorResponse(http.StatusInternalServerError, `{"error":{"message":"down","type":"server_error"}}`), nil
		}
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// got 是底层模型 HTTP 请求的累计次数。
		if got := f.transport.callCount(); got != buyerAssistantAIMaxAttempts {
			t.Fatalf("持续 500 应恰好尝试 %d 次，实际 %d 次", buyerAssistantAIMaxAttempts, got)
		}
		// cfg 验证两次均失败后暂停为 ai_error。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "ai_error" {
			t.Fatalf("持续失败应暂停 ai_error: %+v", cfg)
		}
		// got 是平台确认发送的文本条数。
		if got := len(f.delivery.texts()); got != 0 {
			t.Fatalf("模型失败不应发送，实际 %d 条", got)
		}
		// notices 验证失败暂停发一条 ai_error 通知。
		notices := f.notifier.snapshot()
		if len(notices) != 1 || notices[0].kind != "ai_error" {
			t.Fatalf("应恰好发一条 ai_error 通知: %+v", notices)
		}
	})
	t.Run("返回200但内容非法JSON重试后暂停ai_error", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		f.transport.respond = func(call int) (*http.Response, error) {
			return buyerModelResponse("这不是合法的决策 JSON"), nil
		}
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// got 是底层模型 HTTP 请求的累计次数。
		if got := f.transport.callCount(); got != buyerAssistantAIMaxAttempts {
			t.Fatalf("解析失败应重试到上限 %d 次，实际 %d 次", buyerAssistantAIMaxAttempts, got)
		}
		// cfg 验证解析失败归类 ai_error。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "ai_error" {
			t.Fatalf("非法 JSON 应暂停 ai_error: %+v", cfg)
		}
		// got 是平台确认发送的文本条数。
		if got := len(f.delivery.texts()); got != 0 {
			t.Fatalf("解析失败不应发送，实际 %d 条", got)
		}
	})
	t.Run("空APIKey暂停ai_config_missing且零网络调用", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		// 清空全局 API Key，模拟从未配置模型服务。
		if setErr := f.store.Settings.Set(context.Background(), "ai_api_key", ""); setErr != nil {
			t.Fatalf("清空 API Key 失败: %v", setErr)
		}
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// cfg 验证配置缺失分类。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "ai_config_missing" {
			t.Fatalf("空 Key 应暂停 ai_config_missing: %+v", cfg)
		}
		// got 是底层模型 HTTP 请求的累计次数。
		if got := f.transport.callCount(); got != 0 {
			t.Fatalf("配置缺失不应发出任何模型请求，实际 %d 次", got)
		}
		// got 是平台确认发送的文本条数。
		if got := len(f.delivery.texts()); got != 0 {
			t.Fatalf("配置缺失不应发送，实际 %d 条", got)
		}
	})
}

// TestBuyerAssistantBudgetExhausted 验证账号级 AI 预算：会话调用配额耗尽后预留阶段即拒绝，零新增网络调用并暂停 ai_budget。
func TestBuyerAssistantBudgetExhausted(t *testing.T) {
	// f 是本用例的隔离夹具。
	f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
	// 种入账号级预算配置：单会话累计最多 1 次模型调用，其余上限保持 0（不限制）。
	if _, execErr := f.store.DB.ExecContext(context.Background(),
		`INSERT INTO ai_reply_settings (cookie_id, ai_enabled, custom_prompts, max_calls_per_chat) VALUES ('buyer-acc', 1, '', 1)`); execErr != nil {
		t.Fatalf("种入预算配置失败: %v", execErr)
	}
	f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
	// got 是底层模型 HTTP 请求的累计次数。
	if got := f.transport.callCount(); got != 1 {
		t.Fatalf("首次入站应恰好调用一次模型，实际 %d 次", got)
	}
	// cfg 验证首轮成功。
	cfg := f.current(t)
	if cfg.Status != db.BuyerAssistantStatusActive || cfg.UsedRounds != 1 {
		t.Fatalf("首轮应成功发送: %+v", cfg)
	}
	// 第二条不同幂等键的入站：会话配额已被首次调用持久占满，预留阶段必须拒绝。
	f.runIncoming(t, f.incoming("msg-2", "电池健康度多少"))
	cfg = f.current(t)
	if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "ai_budget" {
		t.Fatalf("预算耗尽应暂停 ai_budget: %+v", cfg)
	}
	// got 是底层模型 HTTP 请求的累计次数。
	if got := f.transport.callCount(); got != 1 {
		t.Fatalf("预算拒绝不应发出新增网络请求，累计仍应为 1，实际 %d 次", got)
	}
	// got 是平台确认发送的文本条数。
	if got := len(f.delivery.texts()); got != 1 {
		t.Fatalf("预算拒绝不应新增发送，累计 %d 条", got)
	}
	// notices 验证预算暂停发一条 ai_budget 通知。
	notices := f.notifier.snapshot()
	if len(notices) != 1 || notices[0].kind != "ai_budget" {
		t.Fatalf("应恰好发一条 ai_budget 通知: %+v", notices)
	}
}

// TestBuyerAssistantSendOutcomeClassification 验证平台投递结果分类：风控拒绝、结果不确定、明确失败与已发送但报错各自映射正确暂停原因。
func TestBuyerAssistantSendOutcomeClassification(t *testing.T) {
	t.Run("风控拒绝暂停risk_blocked", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		f.delivery.setOutcome(ReplySendResult{}, ErrReplyRiskBlocked)
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// cfg 验证风控分类。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "risk_blocked" {
			t.Fatalf("风控拒绝应暂停 risk_blocked: %+v", cfg)
		}
		// got 是平台确认发送的文本条数。
		if got := len(f.delivery.texts()); got != 0 {
			t.Fatalf("风控拒绝不应记录已发文本，实际 %d 条", got)
		}
		// notices 验证风控通知分类。
		notices := f.notifier.snapshot()
		if len(notices) != 1 || notices[0].kind != "risk_blocked" {
			t.Fatalf("应恰好发一条 risk_blocked 通知: %+v", notices)
		}
	})
	t.Run("结果不确定暂停send_uncertain且回显不改写", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		f.delivery.setOutcome(ReplySendResult{Uncertain: true}, nil)
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// cfg 验证不确定分类。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "send_uncertain" {
			t.Fatalf("不确定结果应暂停 send_uncertain: %+v", cfg)
		}
		// manual 是暂停后到达的不同出站文本，绝不应把 send_uncertain 改写为 manual_takeover。
		manual := OutgoingChatMessage{AccountID: "buyer-acc", ChatID: "chat-1", Text: "人工核对消息", MessageType: "text"}
		f.assistant.HandleExternalOutgoing(context.Background(), manual)
		cfg = f.current(t)
		if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "send_uncertain" {
			t.Fatalf("send_uncertain 不应被回显改写: %+v", cfg)
		}
		// got 是已发出的通知条数。
		if got := len(f.notifier.snapshot()); got != 1 {
			t.Fatalf("不确定暂停后不应新增通知，累计 %d 条", got)
		}
	})
	t.Run("明确发送失败暂停send_failed", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		f.delivery.setOutcome(ReplySendResult{}, errors.New("连接中断"))
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// cfg 验证明确失败分类。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "send_failed" {
			t.Fatalf("明确失败应暂停 send_failed: %+v", cfg)
		}
		// got 是平台确认发送的文本条数。
		if got := len(f.delivery.texts()); got != 0 {
			t.Fatalf("明确失败不应记录已发文本，实际 %d 条", got)
		}
	})
	t.Run("已发送但报错暂停send_uncertain", func(t *testing.T) {
		// f 是本子用例的隔离夹具。
		f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
		f.delivery.setOutcome(ReplySendResult{TextSent: true}, errors.New("发送后连接异常"))
		f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
		// cfg 验证平台动作可能已发生时按不确定处理。
		cfg := f.current(t)
		if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "send_uncertain" {
			t.Fatalf("已发送但报错应暂停 send_uncertain: %+v", cfg)
		}
	})
}

// TestBuyerAssistantExpiryDuringModelCall 验证模型调用期间配置过期：发送前复核走 stale 分支静默丢弃，
// 不改写数据库状态；下一条入站在入口复核时才暂停为 expired。这是生产代码的实际行为边界。
func TestBuyerAssistantExpiryDuringModelCall(t *testing.T) {
	// f 是本用例的隔离夹具。
	f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
	f.transport.respond = func(call int) (*http.Response, error) {
		// 模型返回前把有效期改成过去，模拟决策期间跟进过期。
		if _, execErr := f.store.DB.ExecContext(context.Background(),
			`UPDATE buyer_assistant_sessions SET expires_at_unix=? WHERE cookie_id='buyer-acc' AND chat_id='chat-1'`,
			time.Now().Unix()-10); execErr != nil {
			t.Errorf("改写有效期失败: %v", execErr)
		}
		return buyerModelResponse(buyerDecisionContent(t, buyerAssistantDecision{
			Action: "reply", ReplyText: "不应发出的文本", Summary: "沟通中",
		})), nil
	}
	f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
	// got 是底层模型 HTTP 请求的累计次数。
	if got := f.transport.callCount(); got != 1 {
		t.Fatalf("应恰好调用一次模型，实际 %d 次", got)
	}
	// got 是发送前锁内复核的累计次数。
	if got := f.delivery.verifyCount(); got != 1 {
		t.Fatalf("发送前应执行一次锁内复核，实际 %d 次", got)
	}
	// got 是平台确认发送的文本条数。
	if got := len(f.delivery.texts()); got != 0 {
		t.Fatalf("过期复核失败不应发送，实际 %d 条", got)
	}
	// cfg 验证 stale 分支静默丢弃：状态仍 active，入站键已认领。
	cfg := f.current(t)
	if cfg.Status != db.BuyerAssistantStatusActive {
		t.Fatalf("发送前过期应静默丢弃而非暂停: %+v", cfg)
	}
	if cfg.LastInboundKey != "msg-1" {
		t.Fatalf("入站键应已认领为 msg-1: %+v", cfg)
	}
	// got 是已发出的通知条数。
	if got := len(f.notifier.snapshot()); got != 0 {
		t.Fatalf("静默丢弃不应发通知，实际 %d 条", got)
	}
	// 下一条入站在入口复核有效期，此时才暂停为 expired 且不再调模型。
	f.runIncoming(t, f.incoming("msg-2", "还在吗"))
	cfg = f.current(t)
	if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "expired" {
		t.Fatalf("入口复核过期应暂停 expired: %+v", cfg)
	}
	// got 是底层模型 HTTP 请求的累计次数。
	if got := f.transport.callCount(); got != 1 {
		t.Fatalf("过期后不应再调模型，累计 %d 次", got)
	}
}

// TestBuyerAssistantPeerMissing 验证对端身份缺失：会话与配置的对端候选全空、入站发送者等于自身 unb 时暂停 peer_missing，绝不发送。
func TestBuyerAssistantPeerMissing(t *testing.T) {
	// f 是本用例的隔离夹具。
	f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
	// 清空会话历史对端列与卖家列，以及配置中的对端标识。
	if _, execErr := f.store.DB.ExecContext(context.Background(),
		`UPDATE chat_sessions SET buyer_id='', seller_user_id='' WHERE cookie_id='buyer-acc' AND chat_id='chat-1'`); execErr != nil {
		t.Fatalf("清空会话对端失败: %v", execErr)
	}
	// execErr 保存本次数据库改写结果。
	if _, execErr := f.store.DB.ExecContext(context.Background(),
		`UPDATE buyer_assistant_sessions SET peer_user_id='' WHERE cookie_id='buyer-acc' AND chat_id='chat-1'`); execErr != nil {
		t.Fatalf("清空配置对端失败: %v", execErr)
	}
	// m 的发送者等于自身 unb=10001，会被自身排除规则过滤，最终无法解析出对端。
	m := f.incoming("msg-1", "成色怎么样")
	m.SenderUserID = "10001"
	f.runIncoming(t, m)
	// cfg 验证对端缺失分类。
	cfg := f.current(t)
	if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "peer_missing" {
		t.Fatalf("对端缺失应暂停 peer_missing: %+v", cfg)
	}
	// got 是底层模型 HTTP 请求的累计次数。
	if got := f.transport.callCount(); got != 0 {
		t.Fatalf("对端缺失不应调模型，实际 %d 次", got)
	}
	// got 是平台确认发送的文本条数。
	if got := len(f.delivery.texts()); got != 0 {
		t.Fatalf("对端缺失不应发送，实际 %d 条", got)
	}
	// notices 验证对端缺失通知分类。
	notices := f.notifier.snapshot()
	if len(notices) != 1 || notices[0].kind != "peer_missing" {
		t.Fatalf("应恰好发一条 peer_missing 通知: %+v", notices)
	}
}
