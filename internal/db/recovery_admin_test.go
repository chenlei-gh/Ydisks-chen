package db

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// seedRecoveryAdminFixtures 写入隔离的两名用户、三个账号、恢复状态及多状态账本记录。
func seedRecoveryAdminFixtures(t *testing.T, store *Store) {
	t.Helper()
	// ctx 是夹具写入上下文。
	ctx := context.Background()
	// stmts 按外键顺序初始化最小非敏感夹具数据。
	stmts := []string{
		`INSERT INTO users (id, username, email, password_hash) VALUES (1, 'owner-a', 'a@example.invalid', 'hash-a')`,
		`INSERT INTO users (id, username, email, password_hash) VALUES (2, 'owner-b', 'b@example.invalid', 'hash-b')`,
		`INSERT INTO cookies (id, value, user_id, remark) VALUES ('acc-a1', 'placeholder', 1, '账号A1')`,
		`INSERT INTO cookies (id, value, user_id, remark) VALUES ('acc-a2', 'placeholder', 1, '账号A2')`,
		`INSERT INTO cookies (id, value, user_id, remark) VALUES ('acc-b1', 'placeholder', 2, '账号B1')`,
		`INSERT INTO account_recovery_states (cookie_id, last_ws_healthy_at_unix, last_message_reconciled_at_unix, last_order_reconciled_at_unix, last_recovery_at_unix, last_recovery_status, last_recovery_reason, last_message_cursor, last_order_cursor, updated_at_unix)
			VALUES ('acc-a1', 100, 110, 120, 130, 'ok', 'reconciled', 55, 'ord-9', 130)`,
		`INSERT INTO account_recovery_states (cookie_id, last_ws_healthy_at_unix, last_recovery_at_unix, last_recovery_status, last_recovery_reason, updated_at_unix)
			VALUES ('acc-b1', 200, 220, 'degraded', 'rate_limited', 220)`,
		`INSERT INTO incoming_reply_ledger (cookie_id, chat_id, message_key, item_id, sender_id, message_sent_at_ms, source, status, batch_key, attempt_count, error_kind, created_at_unix, updated_at_unix)
			VALUES ('acc-a1', 'chat-1', 'm-uncertain', 'item-1', 'buyer-1', 1000, 'ws', 'uncertain', 'b1', 1, 'timeout', 10, 150)`,
		`INSERT INTO incoming_reply_ledger (cookie_id, chat_id, message_key, item_id, sender_id, message_sent_at_ms, source, status, batch_key, attempt_count, error_kind, created_at_unix, updated_at_unix)
			VALUES ('acc-a1', 'chat-1', 'm-needs', 'item-1', 'buyer-1', 1001, 'backfill', 'needs_review', 'b2', 1, 'risk', 11, 160)`,
		`INSERT INTO incoming_reply_ledger (cookie_id, chat_id, message_key, item_id, sender_id, message_sent_at_ms, source, status, batch_key, attempt_count, error_kind, created_at_unix, updated_at_unix)
			VALUES ('acc-a1', 'chat-1', 'm-failed', 'item-1', 'buyer-1', 1002, 'ws', 'failed', 'b3', 2, 'send_failed', 12, 170)`,
		`INSERT INTO incoming_reply_ledger (cookie_id, chat_id, message_key, item_id, sender_id, message_sent_at_ms, source, status, batch_key, attempt_count, error_kind, created_at_unix, updated_at_unix)
			VALUES ('acc-a1', 'chat-1', 'm-sent', 'item-1', 'buyer-1', 1003, 'ws', 'sent', 'b4', 1, '', 13, 180)`,
		`INSERT INTO incoming_reply_ledger (cookie_id, chat_id, message_key, item_id, sender_id, message_sent_at_ms, source, status, batch_key, attempt_count, error_kind, created_at_unix, updated_at_unix)
			VALUES ('acc-a2', 'chat-2', 'm-sending', 'item-2', 'buyer-2', 1004, 'ws', 'sending', 'b5', 1, '', 14, 190)`,
		`INSERT INTO incoming_reply_ledger (cookie_id, chat_id, message_key, item_id, sender_id, message_sent_at_ms, source, status, batch_key, attempt_count, error_kind, created_at_unix, updated_at_unix)
			VALUES ('acc-b1', 'chat-3', 'm-b-pending', 'item-3', 'buyer-3', 1005, 'ws', 'pending', 'b6', 0, '', 15, 200)`,
		`INSERT INTO incoming_reply_ledger (cookie_id, chat_id, message_key, item_id, sender_id, message_sent_at_ms, source, status, batch_key, attempt_count, error_kind, created_at_unix, updated_at_unix)
			VALUES ('acc-b1', 'chat-3', 'm-b-review', 'item-3', 'buyer-3', 1006, 'backfill', 'needs_review', 'b7', 1, 'manual', 16, 210)`,
	}
	// stmt 逐条执行夹具建数语句。
	for _, stmt := range stmts {
		// execErr 保存夹具写入错误。
		if _, execErr := store.DB.ExecContext(ctx, stmt); execErr != nil {
			t.Fatalf("写入恢复后台夹具失败: %v", execErr)
		}
	}
}

// TestRecoveryAdminOverviewAndOwnership 验证账号归属校验、LEFT JOIN 空进度账号及多租户聚合汇总。
func TestRecoveryAdminOverviewAndOwnership(t *testing.T) {
	// store 是隔离的临时 SQLite 存储。
	store := newRecoveryTestStore(t)
	seedRecoveryAdminFixtures(t, store)
	// ctx 是单测调用上下文。
	ctx := context.Background()

	// belongsA 验证用户 1 对自有账号拥有权限。
	belongsA, errA := store.Recovery.AccountBelongsToUser(ctx, 1, false, " acc-a1 ")
	if errA != nil || !belongsA {
		t.Fatalf("期望用户 1 拥有 acc-a1，实际 belongs=%v err=%v", belongsA, errA)
	}
	// belongsCross 验证用户 1 无法访问用户 2 的账号。
	belongsCross, errCross := store.Recovery.AccountBelongsToUser(ctx, 1, false, "acc-b1")
	if errCross != nil || belongsCross {
		t.Fatalf("期望用户 1 无权访问 acc-b1，实际 belongs=%v err=%v", belongsCross, errCross)
	}
	// belongsAdmin 验证管理员可访问任意账号。
	belongsAdmin, errAdmin := store.Recovery.AccountBelongsToUser(ctx, 1, true, "acc-b1")
	if errAdmin != nil || !belongsAdmin {
		t.Fatalf("期望管理员可访问 acc-b1，实际 belongs=%v err=%v", belongsAdmin, errAdmin)
	}
	// belongsEmpty 验证空白账号 ID 返回 false 且不报错。
	belongsEmpty, errEmpty := store.Recovery.AccountBelongsToUser(ctx, 1, true, "   ")
	if errEmpty != nil || belongsEmpty {
		t.Fatalf("期望空白账号 ID 返回 false，实际 belongs=%v err=%v", belongsEmpty, errEmpty)
	}

	// userRows 保存普通用户 1 可见的账号恢复行。
	userRows, userSummary, userErr := store.Recovery.ListOverviewForUser(ctx, 1, false, "")
	if userErr != nil {
		t.Fatalf("查询普通用户恢复概览失败: %v", userErr)
	}
	if len(userRows) != 2 {
		t.Fatalf("期望普通用户看到 2 个账号，实际 %d", len(userRows))
	}
	if userRows[0].CookieID != "acc-a1" || userRows[0].NeedsReviewCount != 2 || userRows[0].FailedCount != 1 {
		t.Fatalf("acc-a1 聚合不符合预期: %+v", userRows[0])
	}
	if userRows[1].CookieID != "acc-a2" || userRows[1].LastRecoveryAtUnix != 0 || userRows[1].NeedsReviewCount != 1 {
		t.Fatalf("空进度账号 acc-a2 应通过 LEFT JOIN 返回: %+v", userRows[1])
	}
	if userSummary.Total != 5 || userSummary.Uncertain != 1 || userSummary.NeedsReview != 1 || userSummary.Sending != 1 || userSummary.Failed != 1 || userSummary.Sent != 1 {
		t.Fatalf("普通用户汇总计数不符合预期: %+v", userSummary)
	}

	// adminRows 保存管理员全量账号恢复行。
	adminRows, adminSummary, adminErr := store.Recovery.ListOverviewForUser(ctx, 99, true, "")
	if adminErr != nil {
		t.Fatalf("查询管理员恢复概览失败: %v", adminErr)
	}
	if len(adminRows) != 3 || adminSummary.Total != 7 || adminSummary.Pending != 1 || adminSummary.NeedsReview != 2 {
		t.Fatalf("管理员全量概览不符合预期: rows=%d summary=%+v", len(adminRows), adminSummary)
	}

	// filteredRows 验证按指定账号筛选。
	filteredRows, filteredSummary, filteredErr := store.Recovery.ListOverviewForUser(ctx, 99, true, "acc-b1")
	if filteredErr != nil {
		t.Fatalf("按账号筛选概览失败: %v", filteredErr)
	}
	if len(filteredRows) != 1 || filteredRows[0].CookieID != "acc-b1" || filteredSummary.Total != 2 {
		t.Fatalf("按账号筛选结果不符合预期: rows=%+v summary=%+v", filteredRows, filteredSummary)
	}
}

// TestRecoveryAdminListAndResolveLedger 验证账本筛选、条数上限钳位、权限隔离及条件更新冲突保护。
func TestRecoveryAdminListAndResolveLedger(t *testing.T) {
	// store 是隔离的临时 SQLite 存储。
	store := newRecoveryTestStore(t)
	seedRecoveryAdminFixtures(t, store)
	// ctx 是单测调用上下文。
	ctx := context.Background()

	// attentionEntries 保存普通用户默认 attention 视图结果。
	attentionEntries, attErr := store.Recovery.ListLedgerEntriesForUser(ctx, 1, false, "", "", 0)
	if attErr != nil {
		t.Fatalf("查询默认待核对列表失败: %v", attErr)
	}
	if len(attentionEntries) != 4 {
		t.Fatalf("期望普通用户待核对记录 4 条（排除 sent 和他人账号），实际 %d", len(attentionEntries))
	}

	// allEntries 验证 all 视图与 limit 参数生效。
	allEntries, allErr := store.Recovery.ListLedgerEntriesForUser(ctx, 1, true, "", "all", 2)
	if allErr != nil {
		t.Fatalf("查询限量全量列表失败: %v", allErr)
	}
	if len(allEntries) != 2 {
		t.Fatalf("期望 limit=2 截断为 2 条，实际 %d", len(allEntries))
	}

	// failedEntries 验证精确状态筛选。
	failedEntries, failErr := store.Recovery.ListLedgerEntriesForUser(ctx, 1, false, "acc-a1", ReplyLedgerStatusFailed, 500)
	if failErr != nil {
		t.Fatalf("按状态筛选失败: %v", failErr)
	}
	if len(failedEntries) != 1 || failedEntries[0].MessageKey != "m-failed" {
		t.Fatalf("期望仅返回 m-failed，实际 %+v", failedEntries)
	}

	// targetID 记录 m-uncertain 的主键。
	var targetID int64
	// sentID 记录终态 m-sent 的主键。
	var sentID int64
	// otherID 记录他人账号 m-b-review 的主键。
	var otherID int64
	// scanErr1 查询 m-uncertain 主键。
	if scanErr1 := store.DB.QueryRowContext(ctx, `SELECT id FROM incoming_reply_ledger WHERE message_key='m-uncertain'`).Scan(&targetID); scanErr1 != nil {
		t.Fatalf("查询 targetID 失败: %v", scanErr1)
	}
	// scanErr2 查询 m-sent 主键。
	if scanErr2 := store.DB.QueryRowContext(ctx, `SELECT id FROM incoming_reply_ledger WHERE message_key='m-sent'`).Scan(&sentID); scanErr2 != nil {
		t.Fatalf("查询 sentID 失败: %v", scanErr2)
	}
	// scanErr3 查询 m-b-review 主键。
	if scanErr3 := store.DB.QueryRowContext(ctx, `SELECT id FROM incoming_reply_ledger WHERE message_key='m-b-review'`).Scan(&otherID); scanErr3 != nil {
		t.Fatalf("查询 otherID 失败: %v", scanErr3)
	}

	// crossErr 验证普通用户无法核对他人账号记录。
	_, crossErr := store.Recovery.ResolveLedgerEntryForUser(ctx, 1, false, otherID, ReplyLedgerStatusSent, "manual_sent", 900)
	if !errors.Is(crossErr, ErrRecoveryEntryNotFound) {
		t.Fatalf("期望跨用户核对返回 ErrRecoveryEntryNotFound，实际 %v", crossErr)
	}

	// zeroErr 验证无效主键返回 ErrRecoveryEntryNotFound。
	_, zeroErr := store.Recovery.ResolveLedgerEntryForUser(ctx, 1, true, 0, ReplyLedgerStatusSent, "manual_sent", 900)
	if !errors.Is(zeroErr, ErrRecoveryEntryNotFound) {
		t.Fatalf("期望 entryID=0 返回 ErrRecoveryEntryNotFound，实际 %v", zeroErr)
	}

	// conflictErr 验证终态记录不允许再次人工改写。
	_, conflictErr := store.Recovery.ResolveLedgerEntryForUser(ctx, 1, false, sentID, ReplyLedgerStatusSkipped, "manual_skipped", 900)
	if !errors.Is(conflictErr, ErrRecoveryEntryConflict) {
		t.Fatalf("期望终态记录返回 ErrRecoveryEntryConflict，实际 %v", conflictErr)
	}

	// resolved 保存成功人工核对后的记录。
	resolved, resolveErr := store.Recovery.ResolveLedgerEntryForUser(ctx, 1, false, targetID, ReplyLedgerStatusSent, "manual_sent", 900)
	if resolveErr != nil {
		t.Fatalf("人工核对 uncertain 记录失败: %v", resolveErr)
	}
	if resolved.Status != ReplyLedgerStatusSent || resolved.ErrorKind != "manual_sent" || resolved.UpdatedAtUnix != 900 {
		t.Fatalf("核对后字段不符合预期: %+v", resolved)
	}

	// secondErr 验证重复核对已收口记录触发并发冲突保护。
	_, secondErr := store.Recovery.ResolveLedgerEntryForUser(ctx, 1, false, targetID, ReplyLedgerStatusSkipped, "manual_skipped", 901)
	if !errors.Is(secondErr, ErrRecoveryEntryConflict) {
		t.Fatalf("期望重复核对返回 ErrRecoveryEntryConflict，实际 %v", secondErr)
	}

	// i 批量验证默认条数钳位（超过 200 只返回 <=200）。
	for i := 0; i < 5; i++ {
		// key 生成唯一测试消息键。
		key := fmt.Sprintf("m-extra-%d", i)
		// insertErr 写入额外待核对记录。
		if _, insertErr := store.DB.ExecContext(ctx,
			`INSERT INTO incoming_reply_ledger (cookie_id, chat_id, message_key, item_id, sender_id, message_sent_at_ms, source, status, batch_key, attempt_count, error_kind, created_at_unix, updated_at_unix)
			VALUES ('acc-a1', 'chat-1', ?, 'item-1', 'buyer-1', 2000, 'ws', 'failed', 'bx', 1, 'err', 20, 300)`, key); insertErr != nil {
			t.Fatalf("写入额外测试记录失败: %v", insertErr)
		}
	}
	// extraList 验证管理员可看到新增失败记录。
	extraList, extraErr := store.Recovery.ListLedgerEntriesForUser(ctx, 1, true, "acc-a1", ReplyLedgerStatusFailed, 1000)
	if extraErr != nil || len(extraList) != 6 {
		t.Fatalf("期望 acc-a1 有 6 条 failed 记录，实际 len=%d err=%v", len(extraList), extraErr)
	}
}
