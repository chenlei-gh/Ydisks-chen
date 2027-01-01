package db

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
)

// newRecoveryTestStore 创建已执行全部 SQLite 迁移的隔离测试数据库。
func newRecoveryTestStore(t *testing.T) *Store {
	t.Helper()
	// dbPath 使用临时目录保证用例之间完全隔离。
	dbPath := filepath.Join(t.TempDir(), "recovery.db")
	// conn、dialect、err 打开并迁移测试 SQLite 文件。
	conn, dialect, err := Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return NewStore(conn, dialect)
}

// TestRecoveryStateMonotonicProgress 验证账号恢复进度时间戳只单调推进，不会被较旧时间回拨覆盖。
func TestRecoveryStateMonotonicProgress(t *testing.T) {
	// store 是隔离的临时 SQLite 测试存储。
	store := newRecoveryTestStore(t)
	// ctx 是单测数据库调用上下文。
	ctx := context.Background()
	// err 验证首次写入健康时间戳。
	if err := store.Recovery.RecordWSHealthy(ctx, "acc-1", 1000); err != nil {
		t.Fatalf("写入 WS 健康时间失败: %v", err)
	}
	// err 验证更早的时间戳不会回退健康进度。
	if err := store.Recovery.RecordWSHealthy(ctx, "acc-1", 800); err != nil {
		t.Fatalf("较旧健康时间写入不应报错: %v", err)
	}
	// err 验证首次写入消息对账游标与时间戳。
	if err := store.Recovery.RecordMessageReconciled(ctx, "acc-1", 1200, 42); err != nil {
		t.Fatalf("写入消息对账进度失败: %v", err)
	}
	// err 验证更早的消息对账时间戳不会覆盖已有进度。
	if err := store.Recovery.RecordMessageReconciled(ctx, "acc-1", 900, 10); err != nil {
		t.Fatalf("较旧消息对账时间写入不应报错: %v", err)
	}
	// err 验证订单增量对账进度写入。
	if err := store.Recovery.RecordOrderReconciled(ctx, "acc-1", 1500, "ord-10"); err != nil {
		t.Fatalf("写入订单对账进度失败: %v", err)
	}
	// err 验证脱敏恢复结论写入。
	if err := store.Recovery.RecordRecoveryOutcome(ctx, "acc-1", RecoveryStatusOK, "reconciled", 1600); err != nil {
		t.Fatalf("写入恢复结果失败: %v", err)
	}
	// state 保存读取到的最终恢复进度。
	state, err := store.Recovery.GetState(ctx, "acc-1")
	if err != nil {
		t.Fatalf("读取恢复进度失败: %v", err)
	}
	if state.LastWSHealthyAtUnix != 1000 || state.LastMessageReconciledAtUnix != 1200 || state.LastMessageCursor != 42 || state.LastOrderReconciledAtUnix != 1500 || state.LastRecoveryStatus != RecoveryStatusOK {
		t.Fatalf("恢复进度未保持单调推进: %+v", state)
	}
}

// TestReplyLedgerAtomicClaimAndNoReplayOnUncertain 验证并发领取只有一个胜出，且 sending/uncertain 严禁重放。
func TestReplyLedgerAtomicClaimAndNoReplayOnUncertain(t *testing.T) {
	// store 是隔离的临时 SQLite 测试存储。
	store := newRecoveryTestStore(t)
	// ctx 是单测数据库调用上下文。
	ctx := context.Background()
	// msgs 是相同内容但不同消息 ID 的两条入站消息（按 ID 区分）。
	msgs := []ReplyLedgerMessage{
		{MessageKey: "msg-1", SentAtMs: 1000},
		{MessageKey: "msg-2", SentAtMs: 1001},
	}
	// wg 同步两个并发领取者。
	var wg sync.WaitGroup
	// mu 保护胜出计数。
	var mu sync.Mutex
	// winners 记录成功领取的并发方数量。
	winners := 0
	// i 构造两个并发协程。
	for i := 0; i < 2; i++ {
		wg.Add(1)
		// batchKey 为每个协程分配唯一批次号。
		batchKey := "batch-a"
		if i == 1 {
			batchKey = "batch-b"
		}
		go func(key string) {
			defer wg.Done()
			// _, ok, err 保存原子领取结果。
			_, ok, err := store.Recovery.ClaimMessagesForReply(ctx, "acc-1", "chat-1", "item-1", "buyer-1", "ws", key, msgs, 100, 50)
			if err != nil {
				t.Errorf("并发领取报错: %v", err)
				return
			}
			if ok {
				mu.Lock()
				winners++
				mu.Unlock()
			}
		}(batchKey)
	}
	wg.Wait()
	if winners != 1 {
		t.Fatalf("同一消息并发领取应仅 1 方胜出，实际 winners=%d", winners)
	}
	// 将其中一个未超时的批次推进为 sending，后续即使超过超时阈值也禁止重领。
	// statuses 查询实际胜出的批次状态。
	statuses, statusErr := store.Recovery.GetMessageStatuses(ctx, "acc-1", []string{"msg-1", "msg-2"})
	if statusErr != nil {
		t.Fatalf("查询状态失败: %v", statusErr)
	}
	if statuses["msg-1"] != ReplyLedgerStatusProcessing || statuses["msg-2"] != ReplyLedgerStatusProcessing {
		t.Fatalf("期望两条消息均为 processing，实际 %+v", statuses)
	}
	// winnerBatch 接收并发竞争胜出批次键。
	var winnerBatch string
	// scanErr 读取胜出批次键的查询错误。
	if scanErr := store.DB.QueryRowContext(ctx, `SELECT batch_key FROM incoming_reply_ledger WHERE cookie_id='acc-1' AND message_key='msg-1'`).Scan(&winnerBatch); scanErr != nil {
		t.Fatalf("读取 batch_key 失败: %v", scanErr)
	}
	// err 验证胜出批次推进到 sending 状态。
	if err := store.Recovery.MarkBatchSending(ctx, "acc-1", winnerBatch, 101); err != nil {
		t.Fatalf("标记 sending 失败: %v", err)
	}
	// 即使 staleProcessingBeforeUnix 非常大，sending 状态也严禁重放。
	if _, ok, err := store.Recovery.ClaimMessagesForReply(ctx, "acc-1", "chat-1", "item-1", "buyer-1", "backfill", "batch-c", msgs, 9999, 9999); err != nil || ok {
		t.Fatalf("sending 状态禁止重领，实际 ok=%v err=%v", ok, err)
	}
	// err 验证标记 uncertain 阻断后续自动重放。
	if err := store.Recovery.MarkBatchStatus(ctx, "acc-1", winnerBatch, ReplyLedgerStatusUncertain, "send_uncertain", 102); err != nil {
		t.Fatalf("标记 uncertain 失败: %v", err)
	}
	// ok、err 验证 uncertain 状态禁止重新领取。
	if _, ok, err := store.Recovery.ClaimMessagesForReply(ctx, "acc-1", "chat-1", "item-1", "buyer-1", "backfill", "batch-d", msgs, 9999, 9999); err != nil || ok {
		t.Fatalf("uncertain 状态禁止重领，实际 ok=%v err=%v", ok, err)
	}
}

// TestReplyLedgerAllowsStaleProcessingAndFailedRetry 验证超时 processing 与明确 failed 可被安全重领，sent 会被跳过。
func TestReplyLedgerAllowsStaleProcessingAndFailedRetry(t *testing.T) {
	// store 是隔离的临时 SQLite 测试存储。
	store := newRecoveryTestStore(t)
	// ctx 是单测数据库调用上下文。
	ctx := context.Background()
	// 领取并标记为明确未发送失败。
	if _, ok, err := store.Recovery.ClaimMessagesForReply(ctx, "acc-1", "chat-1", "item-1", "buyer-1", "ws", "b1", []ReplyLedgerMessage{{MessageKey: "m-fail", SentAtMs: 100}}, 100, 50); err != nil || !ok {
		t.Fatalf("首次领取失败: ok=%v err=%v", ok, err)
	}
	// err 验证将失败批次标记为可重试的 failed 状态。
	if err := store.Recovery.MarkBatchStatus(ctx, "acc-1", "b1", ReplyLedgerStatusFailed, "offline", 101); err != nil {
		t.Fatalf("标记 failed 失败: %v", err)
	}
	// 同正文不同 ID 场景：m-sent 标记已发送后，m-fail 可继续重试并只返回 m-fail。
	if _, ok, err := store.Recovery.ClaimMessagesForReply(ctx, "acc-1", "chat-1", "item-1", "buyer-1", "ws", "b2", []ReplyLedgerMessage{{MessageKey: "m-sent", SentAtMs: 99}}, 100, 50); err != nil || !ok {
		t.Fatalf("领取 m-sent 失败: ok=%v err=%v", ok, err)
	}
	// err 验证将已回复消息标记为 sent 终态。
	if err := store.Recovery.MarkBatchStatus(ctx, "acc-1", "b2", ReplyLedgerStatusSent, "", 101); err != nil {
		t.Fatalf("标记 sent 失败: %v", err)
	}
	// claimed、ok、err 应跳过 m-sent 只领取 m-fail。
	claimed, ok, err := store.Recovery.ClaimMessagesForReply(ctx, "acc-1", "chat-1", "item-1", "buyer-1", "backfill", "b3", []ReplyLedgerMessage{{MessageKey: "m-sent", SentAtMs: 99}, {MessageKey: "m-fail", SentAtMs: 100}}, 200, 150)
	if err != nil || !ok || len(claimed) != 1 || claimed[0] != "m-fail" {
		t.Fatalf("期望仅领取 m-fail，实际 claimed=%v ok=%v err=%v", claimed, ok, err)
	}
	// m-fail 当前停在 updated_at=200 的 processing，超过超时线 250 后允许崩溃恢复重领。
	claimedStale, staleOK, staleErr := store.Recovery.ClaimMessagesForReply(ctx, "acc-1", "chat-1", "item-1", "buyer-1", "backfill", "b4", []ReplyLedgerMessage{{MessageKey: "m-fail", SentAtMs: 100}}, 300, 250)
	if staleErr != nil || !staleOK || len(claimedStale) != 1 {
		t.Fatalf("超时 processing 应允许重领，实际 claimed=%v ok=%v err=%v", claimedStale, staleOK, staleErr)
	}
}

// TestHasNewerMessageAndRecentSellerAutoSessions 验证会话新消息检测与近期自动回复卖家会话过滤。
func TestHasNewerMessageAndRecentSellerAutoSessions(t *testing.T) {
	// store 是隔离的临时 SQLite 测试存储。
	store := newRecoveryTestStore(t)
	// ctx 是单测数据库调用上下文。
	ctx := context.Background()
	// 先准备测试用户与账号以满足 chat_sessions 的外键约束。
	for _, stmt := range []string{
		`INSERT INTO users (id,username,email,password_hash) VALUES (1,'u1','u1@example.com','hash')`,
		`INSERT INTO cookies (id,value,user_id) VALUES ('acc-1','placeholder',1)`,
		`INSERT INTO chat_sessions (cookie_id,chat_id,buyer_id,item_id,account_role,auto_reply_mode,is_visible,user_hidden_at,last_message_at,updated_at) VALUES ('acc-1','c-seller','b1','item-1','seller','auto',1,0,5000,5)`,
		`INSERT INTO chat_sessions (cookie_id,chat_id,buyer_id,item_id,account_role,auto_reply_mode,is_visible,user_hidden_at,last_message_at,updated_at) VALUES ('acc-1','c-buyer','s1','item-2','buyer','auto',1,0,5000,5)`,
		`INSERT INTO chat_sessions (cookie_id,chat_id,buyer_id,item_id,account_role,auto_reply_mode,is_visible,user_hidden_at,last_message_at,updated_at) VALUES ('acc-1','c-manual','b2','item-3','seller','manual',1,0,5000,5)`,
		`INSERT INTO chat_messages (cookie_id,chat_id,message_key,direction,sender_id,message_type,content,status,sent_at,created_at) VALUES ('acc-1','c-seller','k1','incoming','b1','text','hi','received',4000,4)`,
		`INSERT INTO chat_messages (cookie_id,chat_id,message_key,direction,sender_id,message_type,content,status,sent_at,created_at) VALUES ('acc-1','c-seller','k2','outgoing','acc-1','text','ok','sent',5000,5)`,
	} {
		// err 执行种子夹具 SQL 语句。
		if _, err := store.DB.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("准备夹具失败 (%s): %v", stmt, err)
		}
	}
	// sessions 应仅包含 c-seller。
	sessions, err := store.Recovery.ListRecentSellerAutoSessions(ctx, "acc-1", 4000, 10)
	if err != nil {
		t.Fatalf("查询近期卖家会话失败: %v", err)
	}
	if len(sessions) != 1 || sessions[0].ChatID != "c-seller" {
		t.Fatalf("期望仅返回 c-seller，实际 %+v", sessions)
	}
	// hasOut 检测 4000ms 后是否有更新的己方回复。
	hasOut, err := store.Recovery.HasNewerMessageInSession(ctx, "acc-1", "c-seller", "outgoing", 4000, []string{"k1"})
	if err != nil || !hasOut {
		t.Fatalf("期望检测到更新的 outgoing 回复，实际 hasOut=%v err=%v", hasOut, err)
	}
	// hasIn 检测 4000ms 后是否有更新的买家消息（应为 false）。
	hasIn, err := store.Recovery.HasNewerMessageInSession(ctx, "acc-1", "c-seller", "incoming", 4000, []string{"k1"})
	if err != nil || hasIn {
		t.Fatalf("不应检测到更新的 incoming 消息，实际 hasIn=%v err=%v", hasIn, err)
	}
}
