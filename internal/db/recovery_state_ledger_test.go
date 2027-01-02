package db

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// ledgerTestSkip 是账本跳过登记测试统一使用的跳过原因。
const ledgerTestSkip = "reply_window_expired"

// ledgerRow 汇总一条账本行的来源、批次键、错误分类与状态，用于断言登记形态。
type ledgerRow struct {
	// source 是账本行来源（ws / backfill 等）。
	source string
	// batchKey 是账本行所属批次键。
	batchKey string
	// errorKind 是账本行最近一次状态原因分类。
	errorKind string
	// status 是账本行当前状态。
	status string
	// attemptCount 是账本行累计领取次数。
	attemptCount int
}

// readLedgerRow 读取指定账号下某消息键的账本行摘要；测试断言失败时直接终止用例。
func readLedgerRow(t *testing.T, store *Store, cookieID, messageKey string) ledgerRow {
	t.Helper()
	// row 接收查询结果。
	var row ledgerRow
	// scanErr 执行账本行摘要查询。
	scanErr := store.DB.QueryRowContext(context.Background(),
		`SELECT source, batch_key, error_kind, status, attempt_count FROM incoming_reply_ledger WHERE cookie_id = ? AND message_key = ?`,
		cookieID, messageKey).Scan(&row.source, &row.batchKey, &row.errorKind, &row.status, &row.attemptCount)
	if scanErr != nil {
		t.Fatalf("读取账本行 %s 失败: %v", messageKey, scanErr)
	}
	return row
}

// seedPendingLedgerRow 直接写入一条 pending 账本行，模拟实时链路已登记但尚未领取的消息。
func seedPendingLedgerRow(t *testing.T, store *Store, cookieID, chatID, messageKey string, nowUnix int64) {
	t.Helper()
	// _, err 执行 pending 行插入。
	_, err := store.DB.ExecContext(context.Background(),
		`INSERT INTO incoming_reply_ledger
			(cookie_id, chat_id, message_key, item_id, sender_id, message_sent_at_ms, source, status, batch_key, attempt_count, error_kind, created_at_unix, updated_at_unix)
			VALUES (?, ?, ?, '', '', 1000, 'ws', ?, '', 0, '', ?, ?)`,
		cookieID, chatID, messageKey, ReplyLedgerStatusPending, nowUnix, nowUnix)
	if err != nil {
		t.Fatalf("写入 pending 账本行 %s 失败: %v", messageKey, err)
	}
}

// claimSingleLedgerMessage 领取一条消息使其进入 processing 状态；领取失败时直接终止用例。
func claimSingleLedgerMessage(t *testing.T, store *Store, batchKey, messageKey string) {
	t.Helper()
	// ok、err 保存原子领取结果与错误。
	_, ok, err := store.Recovery.ClaimMessagesForReply(context.Background(), "acc-1", "chat-1", "item-1", "buyer-1", "ws", batchKey, []ReplyLedgerMessage{{MessageKey: messageKey, SentAtMs: 100}}, 100, 50)
	if err != nil || !ok {
		t.Fatalf("领取 %s 失败: ok=%v err=%v", messageKey, ok, err)
	}
}

// TestMarkMessagesSkippedInsertsNewRowAsBackfillTerminal 验证全新消息键被登记为来源 backfill、批次键带 recovery-stale 前缀的 skipped 终态。
func TestMarkMessagesSkippedInsertsNewRowAsBackfillTerminal(t *testing.T) {
	// store 是隔离的临时 SQLite 测试存储。
	store := newRecoveryTestStore(t)
	// ctx 是单测数据库调用上下文。
	ctx := context.Background()
	// nowUnix 是固定登记时刻（秒）。
	nowUnix := int64(1700000000)
	// marked、err 执行首次登记。
	marked, err := store.Recovery.MarkMessagesSkipped(ctx, "acc-1", []ReplyLedgerSkip{
		{ChatID: "chat-1", ItemID: "item-1", SenderID: "buyer-1", MessageKey: "stale-1", SentAtMs: 1699990000000},
	}, ledgerTestSkip, nowUnix)
	if err != nil {
		t.Fatalf("登记跳过失败: %v", err)
	}
	if marked != 1 {
		t.Fatalf("期望登记 1 行，实际 %d", marked)
	}
	// row 读取登记后的账本行形态。
	row := readLedgerRow(t, store, "acc-1", "stale-1")
	if row.status != ReplyLedgerStatusSkipped || row.source != "backfill" || row.errorKind != ledgerTestSkip {
		t.Fatalf("新行形态不符: %+v", row)
	}
	if row.batchKey != fmt.Sprintf("recovery-stale-%d", nowUnix) {
		t.Fatalf("批次键应带 recovery-stale 前缀与登记时刻，实际 %q", row.batchKey)
	}
	if row.attemptCount != 0 {
		t.Fatalf("跳过登记不得消耗领取次数，实际 attempt_count=%d", row.attemptCount)
	}
	// statuses 验证状态查询接口能识别为 skipped，供后续补偿扫描直接过滤。
	statuses, statusErr := store.Recovery.GetMessageStatuses(ctx, "acc-1", []string{"stale-1"})
	if statusErr != nil || statuses["stale-1"] != ReplyLedgerStatusSkipped {
		t.Fatalf("状态查询应为 skipped，实际 %+v err=%v", statuses, statusErr)
	}
}

// TestMarkMessagesSkippedRespectsExistingStatuses 验证仅 pending / failed 被推进为 skipped，sent 与 processing 保持原状。
func TestMarkMessagesSkippedRespectsExistingStatuses(t *testing.T) {
	// store 是隔离的临时 SQLite 测试存储。
	store := newRecoveryTestStore(t)
	// ctx 是单测数据库调用上下文。
	ctx := context.Background()
	// nowUnix 是固定登记时刻（秒）。
	nowUnix := int64(1700000000)
	// 预置：m-failed 为明确失败可重试；m-sent 为已回复终态；m-proc 为实时链路正在处理。
	claimSingleLedgerMessage(t, store, "b-fail", "m-failed")
	// failErr 将 m-failed 所在批次标记为可重试失败。
	failErr := store.Recovery.MarkBatchStatus(ctx, "acc-1", "b-fail", ReplyLedgerStatusFailed, "offline", 101)
	if failErr != nil {
		t.Fatalf("标记 m-failed 为 failed 失败: %v", failErr)
	}
	claimSingleLedgerMessage(t, store, "b-sent", "m-sent")
	// sentErr 将 m-sent 所在批次标记为已回复终态。
	sentErr := store.Recovery.MarkBatchStatus(ctx, "acc-1", "b-sent", ReplyLedgerStatusSent, "", 101)
	if sentErr != nil {
		t.Fatalf("标记 m-sent 为 sent 失败: %v", sentErr)
	}
	claimSingleLedgerMessage(t, store, "b-proc", "m-proc")
	// 预置一条 pending 行，代表已登记但尚未被实时链路领取。
	seedPendingLedgerRow(t, store, "acc-1", "chat-1", "m-pending", 90)

	// marked、err 一次登记四种状态的消息键，期望仅 pending 与 failed 两行被推进。
	marked, err := store.Recovery.MarkMessagesSkipped(ctx, "acc-1", []ReplyLedgerSkip{
		{ChatID: "chat-1", MessageKey: "m-failed"},
		{ChatID: "chat-1", MessageKey: "m-sent"},
		{ChatID: "chat-1", MessageKey: "m-proc"},
		{ChatID: "chat-1", MessageKey: "m-pending"},
	}, ledgerTestSkip, nowUnix)
	if err != nil {
		t.Fatalf("登记跳过失败: %v", err)
	}
	if marked != 2 {
		t.Fatalf("期望仅推进 pending 与 failed 共 2 行，实际 %d", marked)
	}
	// failedRow 是明确失败行的登记结果：应被原地推进为 skipped，保留原 ws 来源与批次键。
	failedRow := readLedgerRow(t, store, "acc-1", "m-failed")
	if failedRow.status != ReplyLedgerStatusSkipped || failedRow.errorKind != ledgerTestSkip || failedRow.source != "ws" || failedRow.batchKey != "b-fail" {
		t.Fatalf("failed 行应原地推进为 skipped，实际 %+v", failedRow)
	}
	// pendingRow 是 pending 行的登记结果：应被原地推进为 skipped，errorKind 写入跳过原因。
	pendingRow := readLedgerRow(t, store, "acc-1", "m-pending")
	if pendingRow.status != ReplyLedgerStatusSkipped || pendingRow.errorKind != ledgerTestSkip {
		t.Fatalf("pending 行应原地推进为 skipped，实际 %+v", pendingRow)
	}
	// sentRow 是已回复终态行的登记结果：严禁被覆盖，errorKind 保持为空。
	sentRow := readLedgerRow(t, store, "acc-1", "m-sent")
	if sentRow.status != ReplyLedgerStatusSent || sentRow.errorKind != "" {
		t.Fatalf("sent 终态不得被覆盖，实际 %+v", sentRow)
	}
	// procRow 是实时链路处理中行的登记结果：严禁被覆盖，避免干扰正在处理的消息。
	procRow := readLedgerRow(t, store, "acc-1", "m-proc")
	if procRow.status != ReplyLedgerStatusProcessing || procRow.errorKind != "" {
		t.Fatalf("processing 不得被覆盖，实际 %+v", procRow)
	}
}

// TestMarkMessagesSkippedIsIdempotentAndSkipsInvalidInput 验证重复登记返回 0、空输入返回 0、空会话与空消息键被忽略、同批重复键只计一次。
func TestMarkMessagesSkippedIsIdempotentAndSkipsInvalidInput(t *testing.T) {
	// store 是隔离的临时 SQLite 测试存储。
	store := newRecoveryTestStore(t)
	// ctx 是单测数据库调用上下文。
	ctx := context.Background()
	// nowUnix 是固定登记时刻（秒）。
	nowUnix := int64(1700000000)
	// inputs 是首次登记输入：包含一条合法键、一条同批重复键、一条空会话键与一条空消息键。
	inputs := []ReplyLedgerSkip{
		{ChatID: "chat-1", MessageKey: "dup-1", SentAtMs: 1000},
		{ChatID: "chat-1", MessageKey: "dup-1", SentAtMs: 1000},
		{ChatID: "", MessageKey: "no-chat", SentAtMs: 1000},
		{ChatID: "chat-1", MessageKey: "   ", SentAtMs: 1000},
	}
	// marked、err 执行首次登记，期望只有 dup-1 计入。
	marked, err := store.Recovery.MarkMessagesSkipped(ctx, "acc-1", inputs, ledgerTestSkip, nowUnix)
	if err != nil {
		t.Fatalf("首次登记失败: %v", err)
	}
	if marked != 1 {
		t.Fatalf("期望仅登记去重后的 1 行，实际 %d", marked)
	}
	// statuses、statusErr 回查空会话键：不得产生账本行，但也不得中断整批。
	statuses, statusErr := store.Recovery.GetMessageStatuses(ctx, "acc-1", []string{"no-chat"})
	if statusErr != nil || len(statuses) != 0 {
		t.Fatalf("空会话键不得写入账本，实际 %+v err=%v", statuses, statusErr)
	}
	// markedAgain、errAgain 再次登记同一键：行已是 skipped，不满足 pending / failed 条件，且冲突即忽略插入影响 0 行，应返回 0。
	markedAgain, errAgain := store.Recovery.MarkMessagesSkipped(ctx, "acc-1", []ReplyLedgerSkip{{ChatID: "chat-1", MessageKey: "dup-1"}}, ledgerTestSkip, nowUnix+10)
	if errAgain != nil || markedAgain != 0 {
		t.Fatalf("重复登记应幂等返回 0，实际 marked=%d err=%v", markedAgain, errAgain)
	}
	// emptyMarked、emptyErr 验证空输入直接返回 0。
	emptyMarked, emptyErr := store.Recovery.MarkMessagesSkipped(ctx, "acc-1", nil, ledgerTestSkip, nowUnix)
	if emptyErr != nil || emptyMarked != 0 {
		t.Fatalf("空输入应返回 0，实际 marked=%d err=%v", emptyMarked, emptyErr)
	}
	// blankMarked、blankErr 验证空账号标识直接返回 0。
	blankMarked, blankErr := store.Recovery.MarkMessagesSkipped(ctx, "   ", []ReplyLedgerSkip{{ChatID: "chat-1", MessageKey: "x"}}, ledgerTestSkip, nowUnix)
	if blankErr != nil || blankMarked != 0 {
		t.Fatalf("空账号标识应返回 0，实际 marked=%d err=%v", blankMarked, blankErr)
	}
}

// TestMarkMessagesSkippedRejectsUninitializedStore 验证未初始化仓储返回明确错误而非静默成功。
func TestMarkMessagesSkippedRejectsUninitializedStore(t *testing.T) {
	// zeroMarked、zeroErr 对零值仓储执行登记，期望返回错误。
	zeroMarked, zeroErr := (&RecoveryStore{}).MarkMessagesSkipped(context.Background(), "acc-1", []ReplyLedgerSkip{{ChatID: "chat-1", MessageKey: "k"}}, ledgerTestSkip, 1)
	if zeroErr == nil || zeroMarked != 0 {
		t.Fatalf("未初始化仓储应返回错误且登记 0 行，实际 marked=%d err=%v", zeroMarked, zeroErr)
	}
	// nilStore 是 nil 接收者，用于验证方法对 nil 安全。
	var nilStore *RecoveryStore
	// nilMarked、nilErr 对 nil 接收者执行登记，期望同样返回错误。
	nilMarked, nilErr := nilStore.MarkMessagesSkipped(context.Background(), "acc-1", []ReplyLedgerSkip{{ChatID: "chat-1", MessageKey: "k"}}, ledgerTestSkip, 1)
	if nilErr == nil || nilMarked != 0 {
		t.Fatalf("nil 仓储应返回错误且登记 0 行，实际 marked=%d err=%v", nilMarked, nilErr)
	}
}

// TestMarkMessagesSkippedChunksLargeBatchAndTruncatesReason 验证超过单分块上限的大批输入被完整登记，且超长原因被裁剪到列宽。
func TestMarkMessagesSkippedChunksLargeBatchAndTruncatesReason(t *testing.T) {
	// store 是隔离的临时 SQLite 测试存储。
	store := newRecoveryTestStore(t)
	// ctx 是单测数据库调用上下文。
	ctx := context.Background()
	// nowUnix 是固定登记时刻（秒）。
	nowUnix := int64(1700000000)
	// total 取 250 条，跨越 100 条分块上限三块，验证分块循环不丢行。
	total := 250
	// inputs 构造 250 条唯一键。
	inputs := make([]ReplyLedgerSkip, 0, total)
	// i 是当前构造的下标。
	for i := 0; i < total; i++ {
		inputs = append(inputs, ReplyLedgerSkip{ChatID: "chat-1", MessageKey: fmt.Sprintf("bulk-%03d", i), SentAtMs: int64(1000 + i)})
	}
	// longReason 是远超 60 字符列宽的跳过原因。
	longReason := strings.Repeat("r", 80)
	// marked、err 执行大批登记。
	marked, err := store.Recovery.MarkMessagesSkipped(ctx, "acc-1", inputs, longReason, nowUnix)
	if err != nil {
		t.Fatalf("大批登记失败: %v", err)
	}
	if marked != total {
		t.Fatalf("期望登记 %d 行，实际 %d", total, marked)
	}
	// keys 构造全部消息键用于状态回查。
	keys := make([]string, 0, total)
	// j 是当前构造的下标。
	for j := 0; j < total; j++ {
		keys = append(keys, fmt.Sprintf("bulk-%03d", j))
	}
	// statuses、statusErr 回查全部键。
	statuses, statusErr := store.Recovery.GetMessageStatuses(ctx, "acc-1", keys)
	if statusErr != nil {
		t.Fatalf("回查状态失败: %v", statusErr)
	}
	if len(statuses) != total {
		t.Fatalf("期望回查到 %d 行，实际 %d", total, len(statuses))
	}
	// key、status 逐一确认均为 skipped。
	for key, status := range statuses {
		if status != ReplyLedgerStatusSkipped {
			t.Fatalf("键 %s 应为 skipped，实际 %q", key, status)
		}
	}
	// edgeKey 分别取首行与末行，二者来自不同分块，验证 errorKind 均被裁剪到 60 字符。
	for _, edgeKey := range []string{"bulk-000", "bulk-249"} {
		// row 是当前边界分块的账本行。
		row := readLedgerRow(t, store, "acc-1", edgeKey)
		if len(row.errorKind) != 60 {
			t.Fatalf("键 %s 的跳过原因应裁剪为 60 字符，实际长度 %d", edgeKey, len(row.errorKind))
		}
	}
}

// TestMarkMessagesSkippedInsertSQLIsDialectSafe 锁定三方言插入语句的冲突即忽略形态：
// SQLite / PostgreSQL 必须带 (cookie_id, message_key) 的 ON CONFLICT DO NOTHING，MySQL 必须使用 INSERT IGNORE；
// 任一方言都不得退化为裸 INSERT，否则 PostgreSQL 并发抢占时会触发 unique violation 使整个事务 aborted。
func TestMarkMessagesSkippedInsertSQLIsDialectSafe(t *testing.T) {
	// cases 列出三种方言下必须出现与禁止出现的 SQL 片段。
	cases := []struct {
		// dialect 是当前方言。
		dialect Dialect
		// want 是必须包含的冲突即忽略片段。
		want string
		// forbidden 是禁止出现的片段。
		forbidden string
	}{
		{DialectSQLite, "ON CONFLICT (cookie_id, message_key) DO NOTHING", "INSERT IGNORE"},
		{DialectPostgres, "ON CONFLICT (cookie_id, message_key) DO NOTHING", "INSERT IGNORE"},
		{DialectMySQL, "INSERT IGNORE INTO incoming_reply_ledger", "ON CONFLICT"},
	}
	// tc 是当前验证的方言用例。
	for _, tc := range cases {
		// got 是该方言下生成的跳过行插入语句。
		got := (&RecoveryStore{Dialect: tc.dialect}).insertSkipSQL()
		if !strings.Contains(got, tc.want) {
			t.Fatalf("方言 %s 跳过行插入语句缺少 %q: %s", tc.dialect, tc.want, got)
		}
		if strings.Contains(strings.ToUpper(got), strings.ToUpper(tc.forbidden)) {
			t.Fatalf("方言 %s 跳过行插入语句不得包含 %q: %s", tc.dialect, tc.forbidden, got)
		}
		if !strings.Contains(got, "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)") {
			t.Fatalf("方言 %s 占位符数量必须与列数一致: %s", tc.dialect, got)
		}
	}
}

// TestMarkMessagesSkippedConcurrentDuplicateDoesNotAbortTransaction 验证同一分块内若某键已被其他执行者写入，
// 冲突即忽略插入只影响 0 行而不报错，同分块其余键照常登记并成功提交，模拟 PostgreSQL 下不再因 unique violation 中止事务。
func TestMarkMessagesSkippedConcurrentDuplicateDoesNotAbortTransaction(t *testing.T) {
	// store 是隔离的临时 SQLite 测试存储。
	store := newRecoveryTestStore(t)
	// ctx 是单测数据库调用上下文。
	ctx := context.Background()
	// nowUnix 是固定登记时刻（秒）。
	nowUnix := int64(1700000000)
	// firstMarked、firstErr 由“其他执行者”先登记 dup-key，制造并发抢占前置条件。
	firstMarked, firstErr := store.Recovery.MarkMessagesSkipped(ctx, "acc-1", []ReplyLedgerSkip{{ChatID: "chat-1", MessageKey: "dup-key"}}, "other_executor", nowUnix-1)
	if firstErr != nil || firstMarked != 1 {
		t.Fatalf("前置登记失败: marked=%d err=%v", firstMarked, firstErr)
	}
	// secondMarked、secondErr 在同一分块内同时登记已被抢占的 dup-key 与全新键 fresh-key。
	secondMarked, secondErr := store.Recovery.MarkMessagesSkipped(ctx, "acc-1", []ReplyLedgerSkip{
		{ChatID: "chat-1", MessageKey: "dup-key"},
		{ChatID: "chat-1", MessageKey: "fresh-key"},
	}, ledgerTestSkip, nowUnix)
	if secondErr != nil {
		t.Fatalf("并发抢占不得导致事务失败: %v", secondErr)
	}
	if secondMarked != 1 {
		t.Fatalf("期望仅登记未被抢占的 1 行，实际 %d", secondMarked)
	}
	// dupRow 是被抢占键的账本行：必须保留首个执行者写入的来源与原因，未被覆盖。
	dupRow := readLedgerRow(t, store, "acc-1", "dup-key")
	if dupRow.errorKind != "other_executor" {
		t.Fatalf("并发抢占键不得被覆盖，实际 %+v", dupRow)
	}
	// freshRow 是同分块内其余键的账本行：必须正常登记，证明事务未被中止。
	freshRow := readLedgerRow(t, store, "acc-1", "fresh-key")
	if freshRow.status != ReplyLedgerStatusSkipped || freshRow.errorKind != ledgerTestSkip {
		t.Fatalf("同分块其余键应正常登记，实际 %+v", freshRow)
	}
}
