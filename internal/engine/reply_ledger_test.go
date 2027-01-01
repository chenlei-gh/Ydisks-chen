package engine

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// ledgerTestDelivery 是可记录发送次数并在锁内执行复核回调的最小投递替身。
type ledgerTestDelivery struct {
	// sentTexts 保存每次实际发出的回复正文。
	sentTexts []string
	// sendErr 控制发送结果是否失败。
	sendErr error
	// uncertain 控制发送失败时是否标为不确定终态。
	uncertain bool
}

// SendReply 模拟普通消息投递。
func (d *ledgerTestDelivery) SendReply(ctx context.Context, message ReplyMessage) (ReplySendResult, error) {
	if d.sendErr != nil {
		return ReplySendResult{Uncertain: d.uncertain}, d.sendErr
	}
	d.sentTexts = append(d.sentTexts, message.Text)
	return ReplySendResult{TextSent: true}, nil
}

// SendVerifiedReply 先在假锁内执行复核回调，仅通过时才模拟外发。
func (d *ledgerTestDelivery) SendVerifiedReply(ctx context.Context, message ReplyMessage, verify func(context.Context) error) (ReplySendResult, error) {
	if verify != nil {
		// verifyErr 保存锁内复核结果。
		if verifyErr := verify(ctx); verifyErr != nil {
			return ReplySendResult{}, verifyErr
		}
	}
	return d.SendReply(ctx, message)
}

// ledgerTestAI 是固定返回回复文本的最小 AI 替身。
type ledgerTestAI struct {
	// text 是固定回复内容。
	text string
	// calls 记录调用次数。
	calls int
}

// Reply 返回预设文本并累加调用次数。
func (a *ledgerTestAI) Reply(ctx context.Context, m ChatMessage) (*ReplyResult, error) {
	a.calls++
	return &ReplyResult{Text: a.text, Source: aiReplySource}, nil
}

// openLedgerTestStore 打开带完整迁移的临时 SQLite 测试数据库并插入基础用户、账号与会话。
func openLedgerTestStore(t *testing.T, cookieID, chatID, itemID, accountRole, autoReplyMode string) *db.Store {
	t.Helper()
	// sqlDB、dialect、openErr 打开临时测试库。
	sqlDB, dialect, openErr := db.Open(context.Background(), filepath.Join(t.TempDir(), "engine_ledger.db"))
	if openErr != nil {
		t.Fatalf("打开测试库失败: %v", openErr)
	}
	// store 装配测试仓储集合。
	store := db.NewStore(sqlDB, dialect)
	t.Cleanup(func() { _ = sqlDB.Close() })
	// _, err 插入测试用户。
	if _, err := store.DB.Exec(`INSERT INTO users (id, username, email, password_hash) VALUES (1, 'tester', 'tester@example.com', 'hash')`); err != nil {
		t.Fatalf("插入测试用户失败: %v", err)
	}
	// _, err 插入测试账号。
	if _, err := store.DB.Exec(`INSERT INTO cookies (id, value, user_id) VALUES (?, 'unb=999;', 1)`, cookieID); err != nil {
		t.Fatalf("插入测试账号失败: %v", err)
	}
	// _, err 插入测试会话。
	if _, err := store.DB.Exec(`INSERT INTO chat_sessions (cookie_id, chat_id, buyer_id, item_id, account_role, auto_reply_mode, is_visible, user_hidden_at, last_message_at, updated_at)
		VALUES (?, ?, 'buyer-1', ?, ?, ?, 1, 0, ?, ?)`, cookieID, chatID, itemID, accountRole, autoReplyMode, time.Now().UnixMilli(), time.Now().Unix()); err != nil {
		t.Fatalf("插入测试会话失败: %v", err)
	}
	return store
}

// TestReplyLedgerDedupesByMessageIDNotText 验证实时与补偿共用账本按消息 ID 幂等去重，且相同正文不同消息 ID 仍各回一次。
func TestReplyLedgerDedupesByMessageIDNotText(t *testing.T) {
	// store 打开临时数据库。
	store := openLedgerTestStore(t, "acc-1", "chat-1", "item-1", "seller", "auto")
	// delivery 与 ai 为受控替身。
	delivery := &ledgerTestDelivery{}
	// ai 返回固定回复文案用于验证按消息 ID 去重。
	ai := &ledgerTestAI{text: "好的，在的"}
	// svc 构造挂载了账本的 ReplyService。
	svc := NewReplyService("acc-1", store, delivery, nil, ai, nil)
	svc.replyLedger = store.Recovery
	svc.connReady = func() bool { return true }
	// nowMs 为基准毫秒时间。
	nowMs := time.Now().UnixMilli()
	// msg1 是实时推送收到的第一条买家消息。
	msg1 := ChatMessage{AccountID: "acc-1", ChatID: "chat-1", SenderUserID: "buyer-1", ItemID: "item-1", MessageID: "m-1", Text: "在吗", ObservedAt: nowMs}
	// err 验证首次实时消息正常回复。
	if err := svc.HandleWithSource(context.Background(), msg1, ReplySourceWS); err != nil {
		t.Fatalf("首次实时回复失败: %v", err)
	}
	// 相同消息 ID 走补偿入口必须被账本跳过。
	if err := svc.HandleWithSource(context.Background(), msg1, ReplySourceBackfill); err != nil {
		t.Fatalf("重复补偿调用应安全跳过: %v", err)
	}
	if len(delivery.sentTexts) != 1 || ai.calls != 1 {
		t.Fatalf("同消息 ID 不得重复回复: sent=%d ai=%d", len(delivery.sentTexts), ai.calls)
	}
	// msg2 正文完全相同但消息 ID 不同，必须允许再次回复。
	msg2 := ChatMessage{AccountID: "acc-1", ChatID: "chat-1", SenderUserID: "buyer-1", ItemID: "item-1", MessageID: "m-2", Text: "在吗", ObservedAt: nowMs + 1000}
	// err 验证同正文但新消息 ID 的补偿消息正常触发回复。
	if err := svc.HandleWithSource(context.Background(), msg2, ReplySourceBackfill); err != nil {
		t.Fatalf("同正文不同消息 ID 应正常回复: %v", err)
	}
	if len(delivery.sentTexts) != 2 || ai.calls != 2 {
		t.Fatalf("严禁仅按正文去重: sent=%d ai=%d", len(delivery.sentTexts), ai.calls)
	}
}

// TestReplyLedgerBlocksReplayOnUncertainOrSending 验证账本处于 sending/uncertain/needs_review 时拒绝自动重放。
func TestReplyLedgerBlocksReplayOnUncertainOrSending(t *testing.T) {
	// cases 覆盖三类不可自动重放的状态。
	cases := []string{db.ReplyLedgerStatusSending, db.ReplyLedgerStatusUncertain, db.ReplyLedgerStatusNeedsReview}
	// status 为当前测试状态。
	for _, status := range cases {
		t.Run(status, func(t *testing.T) {
			// store 打开临时数据库。
			store := openLedgerTestStore(t, "acc-2", "chat-2", "item-2", "seller", "auto")
			// nowUnix 为当前 Unix 秒时间。
			nowUnix := time.Now().Unix()
			// _, err 预置阻断态账本行。
			if _, err := store.DB.Exec(`INSERT INTO incoming_reply_ledger (cookie_id, chat_id, message_key, item_id, sender_id, message_sent_at_ms, source, status, batch_key, attempt_count, error_kind, created_at_unix, updated_at_unix)
				VALUES ('acc-2', 'chat-2', 'm-block', 'item-2', 'buyer-1', ?, 'ws', ?, 'b-1', 1, '', ?, ?)`, time.Now().UnixMilli(), status, nowUnix, nowUnix); err != nil {
				t.Fatalf("预置账本行失败: %v", err)
			}
			// delivery 与 ai 为受控替身。
			delivery := &ledgerTestDelivery{}
			// ai 返回占位文本以断言受阻场景不会真正调用发送。
			ai := &ledgerTestAI{text: "不应发出"}
			// svc 构造回复服务。
			svc := NewReplyService("acc-2", store, delivery, nil, ai, nil)
			svc.replyLedger = store.Recovery
			// msg 为同一消息。
			msg := ChatMessage{AccountID: "acc-2", ChatID: "chat-2", SenderUserID: "buyer-1", ItemID: "item-2", MessageID: "m-block", Text: "在吗", ObservedAt: time.Now().UnixMilli()}
			// err 验证被拦截的补偿消息静默跳过且不返回异常。
			if err := svc.HandleWithSource(context.Background(), msg, ReplySourceBackfill); err != nil {
				t.Fatalf("阻断态应安全跳过而非报错: %v", err)
			}
			if len(delivery.sentTexts) != 0 || ai.calls != 0 {
				t.Fatalf("状态 %s 严禁重放: sent=%d ai=%d", status, len(delivery.sentTexts), ai.calls)
			}
		})
	}
}

// TestReplyLedgerVerifyBeforeSendGates 验证发送前四重复核会拦截新己方回复、新买家消息与连接断开。
func TestReplyLedgerVerifyBeforeSendGates(t *testing.T) {
	// baseMs 为测试基准毫秒时间。
	baseMs := time.Now().UnixMilli()
	t.Run("newer_outgoing_supersedes", func(t *testing.T) {
		// store 打开临时数据库。
		store := openLedgerTestStore(t, "acc-3", "chat-3", "item-3", "seller", "auto")
		// _, err 插入更新的己方回复。
		if _, err := store.DB.Exec(`INSERT INTO chat_messages (cookie_id, chat_id, message_key, direction, sender_id, message_type, content, status, sent_at, created_at)
			VALUES ('acc-3', 'chat-3', 'out-1', 'outgoing', '999', 'text', '我手动回复了', 'sent', ?, ?)`, baseMs+500, time.Now().Unix()); err != nil {
			t.Fatalf("插入己方消息失败: %v", err)
		}
		// delivery 与 ai 为受控替身。
		delivery := &ledgerTestDelivery{}
		// ai 返回测试回复用于验证被新消息取代的旧补偿会被跳过。
		ai := &ledgerTestAI{text: "AI回复"}
		// svc 构造回复服务。
		svc := NewReplyService("acc-3", store, delivery, nil, ai, nil)
		svc.replyLedger = store.Recovery
		svc.connReady = func() bool { return true }
		// msg 为更早的买家消息。
		msg := ChatMessage{AccountID: "acc-3", ChatID: "chat-3", SenderUserID: "buyer-1", ItemID: "item-3", MessageID: "in-1", Text: "能便宜吗", ObservedAt: baseMs}
		// err 验证存在更新的己方回复时静默跳过补偿。
		if err := svc.HandleWithSource(context.Background(), msg, ReplySourceBackfill); err != nil {
			t.Fatalf("被新己方回复替代应静默取消: %v", err)
		}
		if len(delivery.sentTexts) != 0 {
			t.Fatalf("已有更新己方回复时不得再发出 AI 回复")
		}
		// statuses 确认账本收口为 superseded。
		statuses, err := store.Recovery.GetMessageStatuses(context.Background(), "acc-3", []string{"in-1"})
		if err != nil || statuses["in-1"] != db.ReplyLedgerStatusSuperseded {
			t.Fatalf("账本状态应为 superseded: %+v err=%v", statuses, err)
		}
	})

	t.Run("conn_unavailable_aborts_backfill", func(t *testing.T) {
		// store 打开临时数据库。
		store := openLedgerTestStore(t, "acc-4", "chat-4", "item-4", "seller", "auto")
		// delivery 与 ai 为受控替身。
		delivery := &ledgerTestDelivery{}
		// ai 返回测试回复用于验证连接断开时的中止行为。
		ai := &ledgerTestAI{text: "AI回复"}
		// svc 构造连接已断开的回复服务。
		svc := NewReplyService("acc-4", store, delivery, nil, ai, nil)
		svc.replyLedger = store.Recovery
		svc.connReady = func() bool { return false }
		// msg 为补偿消息。
		msg := ChatMessage{AccountID: "acc-4", ChatID: "chat-4", SenderUserID: "buyer-1", ItemID: "item-4", MessageID: "in-2", Text: "在吗", ObservedAt: baseMs}
		// err 验证连接断开时返回错误留待下次重连补偿。
		if err := svc.HandleWithSource(context.Background(), msg, ReplySourceBackfill); err == nil {
			t.Fatalf("连接断开时补偿发送应返回错误留待下次重连")
		}
		if len(delivery.sentTexts) != 0 {
			t.Fatalf("连接断开时不得发出消息")
		}
		// statuses 确认账本收口为 failed（允许下次重连重试）。
		statuses, err := store.Recovery.GetMessageStatuses(context.Background(), "acc-4", []string{"in-2"})
		if err != nil || statuses["in-2"] != db.ReplyLedgerStatusFailed {
			t.Fatalf("账本状态应为 failed: %+v err=%v", statuses, err)
		}
	})
}

// TestHandleBackfillMessageSkipsBuyerSession 验证补偿入口复用 canAutoReply 并拒绝买家侧会话。
func TestHandleBackfillMessageSkipsBuyerSession(t *testing.T) {
	// store 打开临时数据库。
	store := openLedgerTestStore(t, "acc-5", "chat-5", "item-5", "buyer", "auto")
	// delivery 替身记录发送次数。
	delivery := &ledgerTestDelivery{}
	// acc 构造账号实例。
	acc := New(Config{CookieID: "acc-5", CookieStr: "unb=999;", Store: store, ReplyDelivery: delivery})
	acc.handler = &recordingHandler{}
	// handled、err 确认未满足卖家角色门禁时返回 handled=false 且无错误。
	handled, err := acc.HandleBackfillMessage(context.Background(), ChatMessage{ChatID: "chat-5", ItemID: "item-5", MessageID: "m-buyer", Text: "多少钱"})
	if err != nil || handled || len(delivery.sentTexts) != 0 {
		t.Fatalf("买家侧会话不得触发补偿回复: handled=%v err=%v sent=%d", handled, err, len(delivery.sentTexts))
	}
}
