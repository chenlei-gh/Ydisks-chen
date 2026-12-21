package db

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// reopenSQLiteStore 关闭同一路径上的连接池并重新打开，模拟进程中断后的重启恢复。
// path 是临时 SQLite 文件；dialect 断言重启后仍解析为 SQLite；新连接池已跑过幂等迁移。
func reopenSQLiteStore(t *testing.T, ctx context.Context, path string, previous *Store) *Store {
	t.Helper()
	// closeErr 保存关闭旧连接池的错误；必须成功关闭才能释放文件锁并确认真实重开。
	if closeErr := previous.DB.Close(); closeErr != nil {
		t.Fatalf("关闭重启前的 SQLite 连接池失败: %v", closeErr)
	}
	// database、dialect、openErr 保存重启后重新打开同一数据库文件的结果。
	database, dialect, openErr := Open(ctx, path)
	if openErr != nil {
		t.Fatalf("重新打开 SQLite 文件失败: %v", openErr)
	}
	if dialect != DialectSQLite {
		t.Fatalf("重启后方言=%q，期望 sqlite", dialect)
	}
	return NewStore(database, dialect)
}

// TestSQLiteFileReopenAutomationRunRecovery 验证真实 SQLite 文件重开后自动化运行检查点、
// 加密发货凭证、租约代次 fencing 与恢复领取语义保持有效。
func TestSQLiteFileReopenAutomationRunRecovery(t *testing.T) {
	// 固定测试用持久化密钥，确保重启前后的发货凭证都能按同一条加密上下文读写。
	t.Setenv("XIANYU_DATA_KEY", "restart-recovery-automation-key")
	// ctx 为本测试全部数据库操作提供统一上下文。
	ctx := context.Background()
	// dbPath 是 t.TempDir 下真实落盘的 SQLite 文件路径。
	dbPath := filepath.Join(t.TempDir(), "restart-automation.db")
	// database、_, openErr 保存首次打开并迁移的数据库连接。
	database, _, openErr := Open(ctx, dbPath)
	if openErr != nil {
		t.Fatalf("首次打开 SQLite 文件失败: %v", openErr)
	}
	// store 是重启前持有运行检查点的仓储集合。
	store := NewStore(database, DialectSQLite)
	// userID、cookieID 保存测试账号所有者与账号标识。
	userID, cookieID := seedAccount(t, store)
	// ruleID、ruleErr 保存含一个发送动作的自动化规则主键。
	ruleID, ruleErr := store.Automation.Create(ctx, makeAutomationRule(cookieID, userID, "restart-item", "order_paid", true, 1,
		AutomationActionInput{ActionType: "send_text", MessageTemplate: "hi", Enabled: true, SortOrder: 1}))
	if ruleErr != nil {
		t.Fatalf("创建自动化规则失败: %v", ruleErr)
	}
	// runID、started、startErr 保存首次创建自动化运行的结果。
	runID, started, startErr := store.Automation.TryStartRun(ctx, AutomationRun{
		RuleID: ruleID, CookieID: cookieID, ItemID: "restart-item", OrderID: "restart-order",
		TriggerType: "order_paid", TriggerKey: "order_paid:restart-order", LeaseExpiresAt: time.Now().Add(time.Minute).Unix(),
	})
	if startErr != nil || !started {
		t.Fatalf("创建自动化运行失败: started=%v err=%v", started, startErr)
	}
	// actionStarted、actionStartErr 保存首个动作检查点的原子占用结果。
	actionStarted, actionStartErr := store.Automation.StartRunAction(ctx, runID, 1, 0, time.Now().Add(time.Minute).Unix())
	if actionStartErr != nil || !actionStarted {
		t.Fatalf("占用动作检查点失败: started=%v err=%v", actionStarted, actionStartErr)
	}
	// proof 是需要在真实重开后解密恢复的发货凭证快照。
	proof := AutomationDeliveryProof{
		TradeText: "RESTART-CARD-CONTENT",
		PicList:   []string{"https://example.invalid/restart.png"},
		Messages:  []AutomationDeliveryMessage{{Kind: "text", Content: "RESTART-CARD-CONTENT"}},
	}
	// advanceErr 保存动作成功后的检查点与加密凭证写入结果。
	advanceErr := store.Automation.AdvanceRunAction(ctx, AutomationRunActionAdvance{
		RunID: runID, Attempt: 1, Cursor: 0, SentDelta: 1, DeliveryProof: &proof,
	})
	if advanceErr != nil {
		t.Fatalf("写入动作检查点失败: %v", advanceErr)
	}
	// finishErr 保存运行以零发送失败收口的写入结果，为后续恢复领取保留触发条件。
	finishErr := store.Automation.FinishRun(ctx, runID, 1, "failed", 0, "模拟进程中断前的未发送失败")
	if finishErr != nil {
		t.Fatalf("写入失败终态失败: %v", finishErr)
	}
	// _, retryErr 把重试等待清零，模拟进程重启时重试延迟已经过去。
	if _, retryErr := store.DB.ExecContext(ctx, `UPDATE automation_runs SET next_retry_at=0 WHERE id=?`, runID); retryErr != nil {
		t.Fatalf("清零重试延迟失败: %v", retryErr)
	}
	// restarted 表示真实关闭并重新打开同一 SQLite 文件后的新仓储。
	restarted := reopenSQLiteStore(t, ctx, dbPath, store)
	defer restarted.DB.Close()
	// restored、getErr 保存重启后读取到的运行与解密凭证。
	restored, getErr := restarted.Automation.GetRun(ctx, runID)
	if getErr != nil {
		t.Fatalf("重启后读取运行失败: %v", getErr)
	}
	if restored.Status != "failed" || restored.ActionCursor != 1 || restored.SentCount != 0 || restored.AttemptCount != 1 {
		t.Fatalf("重启后运行检查点异常: %+v", restored)
	}
	if restored.DeliveryProof.TradeText != proof.TradeText || len(restored.DeliveryProof.Messages) != 1 {
		t.Fatalf("重启后发货凭证未正确恢复: %+v", restored.DeliveryProof)
	}
	// oldStart、oldStartErr 验证旧代次在新连接池中不能重新占用动作。
	oldStart, oldStartErr := restarted.Automation.StartRunAction(ctx, runID, 1, 1, time.Now().Add(time.Minute).Unix())
	if oldStartErr != nil || oldStart {
		t.Fatalf("重启后 old attempt 动作占用结果=%v err=%v，期望 false", oldStart, oldStartErr)
	}
	// claimed、claimErr 保存重启后按恢复队列领取运行的代次推进结果。
	claimed, claimErr := restarted.Automation.ClaimRecoveryRun(ctx, runID, time.Now().Add(time.Minute).Unix())
	if claimErr != nil || !claimed {
		t.Fatalf("重启后恢复领取失败: claimed=%v err=%v", claimed, claimErr)
	}
	// current、currentErr 保存恢复领取后的新代次快照。
	current, currentErr := restarted.Automation.GetRun(ctx, runID)
	if currentErr != nil || current.AttemptCount != 2 || current.Status != "running" {
		t.Fatalf("恢复领取后运行异常: run=%+v err=%v", current, currentErr)
	}
	// staleRenewErr 验证旧代次续租被拒绝，避免中断前的执行者复活。
	staleRenewErr := restarted.Automation.RenewRunLease(ctx, runID, restored.AttemptCount, time.Now().Add(time.Hour).Unix())
	if !errors.Is(staleRenewErr, ErrAutomationRunLeaseLost) {
		t.Fatalf("旧代次续租应返回失权: %v", staleRenewErr)
	}
	// newStart、newStartErr 验证恢复领取后的新代次可以重新占用动作。
	newStart, newStartErr := restarted.Automation.StartRunAction(ctx, runID, current.AttemptCount, 1, time.Now().Add(time.Minute).Unix())
	if newStartErr != nil || !newStart {
		t.Fatalf("新代次动作占用失败: started=%v err=%v", newStart, newStartErr)
	}
	// staleFinishErr 验证旧代次不能覆盖新代次写入终态。
	staleFinishErr := restarted.Automation.FinishRun(ctx, runID, restored.AttemptCount, "success", 1, "")
	if !errors.Is(staleFinishErr, ErrAutomationRunLeaseLost) {
		t.Fatalf("旧代次终态写入应失权: %v", staleFinishErr)
	}
}

// TestSQLiteFileReopenDeferredTaskLease 验证真实 SQLite 文件重开后延迟任务的租约版本继续提供 fencing。
func TestSQLiteFileReopenDeferredTaskLease(t *testing.T) {
	// ctx 为本测试全部数据库操作提供统一上下文。
	ctx := context.Background()
	// dbPath 是 t.TempDir 下真实落盘的 SQLite 文件路径。
	dbPath := filepath.Join(t.TempDir(), "restart-deferred.db")
	// database、_, openErr 保存首次打开并迁移的数据库连接。
	database, _, openErr := Open(ctx, dbPath)
	if openErr != nil {
		t.Fatalf("首次打开 SQLite 文件失败: %v", openErr)
	}
	// store 是重启前写入延迟任务的仓储集合。
	store := NewStore(database, DialectSQLite)
	// userID、cookieID 保存测试账号所有者与账号标识。
	userID, cookieID := seedAccount(t, store)
	// deferErr 保存写入到期延迟任务的数据库结果。
	deferErr := store.Automation.DeferTask(ctx, DeferredAutomationTask{
		TaskKey: "restart-deferred-task", CookieID: cookieID, TriggerType: "order_paid",
		TaskJSON: `{"OrderID":"restart-deferred-order"}`, DueAt: 0,
	})
	if deferErr != nil {
		t.Fatalf("写入延迟任务失败: %v", deferErr)
	}
	// tasks、claimErr 保存首次领取到的延迟任务与错误。
	tasks, claimErr := store.Automation.ClaimDueDeferredTasks(ctx, 10)
	if claimErr != nil || len(tasks) != 1 || tasks[0].ClaimVersion != 1 {
		t.Fatalf("首次领取延迟任务异常: tasks=%+v err=%v", tasks, claimErr)
	}
	// _, expireErr 把旧任务租约置为过期，模拟进程中断后租约自然到期。
	if _, expireErr := store.DB.ExecContext(ctx, `UPDATE automation_pending_tasks SET lease_expires_at=0 WHERE task_key=?`, "restart-deferred-task"); expireErr != nil {
		t.Fatalf("设置延迟任务租约过期失败: %v", expireErr)
	}
	// restarted 表示真实关闭并重新打开同一 SQLite 文件后的新仓储。
	restarted := reopenSQLiteStore(t, ctx, dbPath, store)
	defer restarted.DB.Close()
	// recovered、recoveryErr 保存重启后按过期租约重新领取的结果。
	recovered, recoveryErr := restarted.Automation.ClaimDueDeferredTasks(ctx, 10)
	if recoveryErr != nil || len(recovered) != 1 || recovered[0].ClaimVersion != 2 {
		t.Fatalf("重启后重新领取延迟任务异常: tasks=%+v err=%v", recovered, recoveryErr)
	}
	// userCheckErr 验证重启前账号记录仍可读取，防止误判为空库。
	if _, userErr := restarted.Users.GetByID(ctx, userID); userErr != nil {
		t.Fatalf("重启后读取账号失败: %v", userErr)
	}
	// staleRenewErr 验证旧领取版本在重启后不能续租新租约。
	staleRenewErr := restarted.Automation.RenewDeferredTaskLease(ctx, recovered[0].ID, tasks[0].ClaimVersion, time.Now().Add(time.Hour).Unix())
	if !errors.Is(staleRenewErr, ErrDeferredTaskLeaseLost) {
		t.Fatalf("旧版本延迟任务续租应失权: %v", staleRenewErr)
	}
	// staleFinishErr 验证旧领取版本不能结束新版本持有的任务。
	staleFinishErr := restarted.Automation.FinishDeferredTask(ctx, recovered[0].ID, tasks[0].ClaimVersion, true, "")
	if !errors.Is(staleFinishErr, ErrDeferredTaskLeaseLost) {
		t.Fatalf("旧版本延迟任务结束应失权: %v", staleFinishErr)
	}
	// finishErr 保存当前领取版本原子删除已完成任务的数据库结果。
	finishErr := restarted.Automation.FinishDeferredTask(ctx, recovered[0].ID, recovered[0].ClaimVersion, true, "")
	if finishErr != nil {
		t.Fatalf("新版本延迟任务结束失败: %v", finishErr)
	}
	// remaining、remainingErr 确认任务完成后不再出现在可领取集合。
	remaining, remainingErr := restarted.Automation.ClaimDueDeferredTasks(ctx, 10)
	if remainingErr != nil || len(remaining) != 0 {
		t.Fatalf("完成任务不应再次领取: tasks=%+v err=%v", remaining, remainingErr)
	}
}

// TestSQLiteFileReopenPublishRecovery 验证真实 SQLite 文件重开后批量发布的远端检查点与
// 单商品发布状态机都保持隔离语义，旧 worker token 与旧状态迁移继续被拒绝。
func TestSQLiteFileReopenPublishRecovery(t *testing.T) {
	// ctx 为本测试全部数据库操作提供统一上下文。
	ctx := context.Background()
	// dbPath 是 t.TempDir 下真实落盘的 SQLite 文件路径。
	dbPath := filepath.Join(t.TempDir(), "restart-publish.db")
	// database、_, openErr 保存首次打开并迁移的数据库连接。
	database, _, openErr := Open(ctx, dbPath)
	if openErr != nil {
		t.Fatalf("首次打开 SQLite 文件失败: %v", openErr)
	}
	// store 是重启前持有发布检查点的仓储集合。
	store := NewStore(database, DialectSQLite)
	// userID、_ 保存测试账号所有者与账号标识。
	userID, _ := seedAccount(t, store)
	// batch 是待模拟中断的批量发布任务。
	batch := makePublishBatch(userID, "restart-batch")
	// rows 分别模拟远端结果未知、已保存远端商品 ID 和未进入远端的三种明细。
	rows := []ItemPublishBatchRow{
		{RowNo: 1, CookieID: "acc1", Title: "远端结果未知", Price: "10", Status: "pending"},
		{RowNo: 2, CookieID: "acc1", Title: "已有商品ID", Price: "20", Status: "pending"},
		{RowNo: 3, CookieID: "acc1", Title: "尚未调用远端", Price: "30", Status: "pending"},
	}
	// createErr 保存批次与明细初始化错误。
	if createErr := store.PublishBatches.Create(ctx, batch, rows); createErr != nil {
		t.Fatalf("创建批量发布任务失败: %v", createErr)
	}
	// oldToken 标识重启前持有批次租约的旧 worker。
	oldToken := "restart-old-worker"
	// claimed、claimErr 保存旧 worker 的批次领取结果。
	claimed, claimErr := store.PublishBatches.ClaimBatch(ctx, batch.ID, oldToken, time.Now().Add(-time.Minute).Unix())
	if claimErr != nil || !claimed {
		t.Fatalf("旧 worker 领取批次失败: claimed=%v err=%v", claimed, claimErr)
	}
	// stored、rowsErr 保存旧 worker 领取后的批次明细快照。
	stored, rowsErr := store.PublishBatches.Rows(ctx, batch.ID)
	if rowsErr != nil || len(stored) != 3 {
		t.Fatalf("读取批次明细失败: rows=%+v err=%v", stored, rowsErr)
	}
	// row 表示旧 worker 逐条领取的批次明细。
	for _, row := range stored {
		// ok、rowClaimErr 保存旧 worker 领取当前明细的结果。
		ok, rowClaimErr := store.PublishBatches.ClaimRow(ctx, row.ID, oldToken)
		if rowClaimErr != nil || !ok {
			t.Fatalf("旧 worker 领取明细 %d 失败: claimed=%v err=%v", row.ID, ok, rowClaimErr)
		}
	}
	// started、startedErr 保存远端调用前落盘的开始检查点结果。
	started, startedErr := store.PublishBatches.MarkClaimedRemoteStarted(ctx, stored[0].ID, oldToken)
	if startedErr != nil || !started {
		t.Fatalf("写入远端开始检查点失败: started=%v err=%v", started, startedErr)
	}
	// saved、savedErr 保存远端商品 ID 检查点的写入结果。
	saved, savedErr := store.PublishBatches.SaveClaimedRemoteResult(ctx, stored[1].ID, oldToken,
		"restart-item-2", "https://www.goofish.com/item?id=restart-item-2", `{"itemId":"restart-item-2"}`)
	if savedErr != nil || !saved {
		t.Fatalf("保存远端结果检查点失败: saved=%v err=%v", saved, savedErr)
	}
	// operation 是重启前已进入 started 状态的单商品发布操作。
	operation := SinglePublishOperation{
		OperationID: "restart-single-publish", UserID: userID, CookieID: "acc1",
		RequestFingerprint: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		State:              "prepared",
	}
	// createOpErr 保存单商品发布操作创建错误。
	if createOpErr := store.SinglePublishOperations.CreatePrepared(ctx, operation); createOpErr != nil {
		t.Fatalf("创建单商品发布操作失败: %v", createOpErr)
	}
	// startOpErr 保存 prepared -> started 的迁移结果。
	if startOpErr := store.SinglePublishOperations.MarkStarted(ctx, operation.UserID, operation.OperationID); startOpErr != nil {
		t.Fatalf("推进单商品发布 started 失败: %v", startOpErr)
	}
	// restarted 表示真实关闭并重新打开同一 SQLite 文件后的新仓储。
	restarted := reopenSQLiteStore(t, ctx, dbPath, store)
	defer restarted.DB.Close()
	// newToken 标识重启后接管批次的 worker。
	newToken := "restart-new-worker"
	// takeover、takeoverErr 保存重启后新 worker 的批次接管结果。
	takeover, takeoverErr := restarted.PublishBatches.ClaimBatch(ctx, batch.ID, newToken, time.Now().Add(time.Minute).Unix())
	if takeoverErr != nil || !takeover {
		t.Fatalf("重启后新 worker 接管批次失败: claimed=%v err=%v", takeover, takeoverErr)
	}
	// recovered、recoveredErr 保存接管后的批次明细状态。
	recovered, recoveredErr := restarted.PublishBatches.Rows(ctx, batch.ID)
	if recoveredErr != nil || len(recovered) != 3 {
		t.Fatalf("读取接管后的批次明细失败: rows=%+v err=%v", recovered, recoveredErr)
	}
	if recovered[0].Status != "failed" || recovered[0].FailureKind != "uncertain_remote" {
		t.Fatalf("远端结果未知行未被隔离: %+v", recovered[0])
	}
	if recovered[1].Status != "pending" || recovered[1].FailureKind != "interrupted" || recovered[1].ItemID != "restart-item-2" {
		t.Fatalf("已保存商品ID行未保留恢复检查点: %+v", recovered[1])
	}
	if recovered[2].Status != "pending" || recovered[2].FailureKind != "interrupted" || recovered[2].ItemID != "" {
		t.Fatalf("未进入远端行恢复状态异常: %+v", recovered[2])
	}
	// staleReserve、staleReserveErr 验证旧 token 在重启后不能继续占用发布时隙。
	staleReserve, staleReserveErr := restarted.PublishBatches.ReservePublishSlot(ctx, batch.ID, oldToken, 0, time.Now().UnixMilli())
	if staleReserveErr != nil || staleReserve {
		t.Fatalf("旧 token 不应占用发布时隙: reserved=%v err=%v", staleReserve, staleReserveErr)
	}
	// restartedOp、restartedOpErr 保存重启后读取到的单商品发布操作快照。
	restartedOp, restartedOpErr := restarted.SinglePublishOperations.GetForUser(ctx, operation.UserID, operation.OperationID)
	if restartedOpErr != nil || restartedOp.State != "started" {
		t.Fatalf("重启后单商品发布状态异常: op=%+v err=%v", restartedOp, restartedOpErr)
	}
	// duplicateStartErr 验证重启后重复的 prepared -> started 迁移被拒绝。
	duplicateStartErr := restarted.SinglePublishOperations.MarkStarted(ctx, operation.UserID, operation.OperationID)
	if !errors.Is(duplicateStartErr, ErrSinglePublishOperationChanged) {
		t.Fatalf("重启后重复 started 迁移应拒绝: %v", duplicateStartErr)
	}
	// unknownErr 保存把未知远端结果隔离到 unknown 的迁移结果。
	if unknownErr := restarted.SinglePublishOperations.MarkUnknown(ctx, operation.UserID, operation.OperationID, "进程中断后远端结果待人工核对"); unknownErr != nil {
		t.Fatalf("重启后隔离未知发布结果失败: %v", unknownErr)
	}
	// duplicateCreateErr 验证同一 operation ID 在重启后仍受唯一约束保护。
	duplicateCreateErr := restarted.SinglePublishOperations.CreatePrepared(ctx, operation)
	if duplicateCreateErr == nil {
		t.Fatal("重启后同一 operation ID 不应再次创建")
	}
	// restarted 再次关闭并重开，确认 unknown 隔离状态跨多次重启仍然有效。
	restarted = reopenSQLiteStore(t, ctx, dbPath, restarted)
	defer restarted.DB.Close()
	// unknownOp、unknownOpErr 保存再次重开后的未知操作最新快照。
	unknownOp, unknownOpErr := restarted.SinglePublishOperations.GetForUser(ctx, operation.UserID, operation.OperationID)
	if unknownOpErr != nil || unknownOp.State != "unknown" {
		t.Fatalf("多次重开后未知隔离状态丢失: op=%+v err=%v", unknownOp, unknownOpErr)
	}
	// reopenUnknownErr 验证 unknown 状态不能重新打开 started 闸门。
	reopenUnknownErr := restarted.SinglePublishOperations.MarkStarted(ctx, operation.UserID, operation.OperationID)
	if !errors.Is(reopenUnknownErr, ErrSinglePublishOperationChanged) {
		t.Fatalf("unknown 状态不应重新开始: %v", reopenUnknownErr)
	}
}

// TestSQLiteFileReopenChatManualHandoff 验证真实 SQLite 文件重开后会话人工接管模式与门禁版本仍然有效。
func TestSQLiteFileReopenChatManualHandoff(t *testing.T) {
	// ctx 为本测试全部数据库操作提供统一上下文。
	ctx := context.Background()
	// dbPath 是 t.TempDir 下真实落盘的 SQLite 文件路径。
	dbPath := filepath.Join(t.TempDir(), "restart-chat.db")
	// database、_, openErr 保存首次打开并迁移的数据库连接。
	database, _, openErr := Open(ctx, dbPath)
	if openErr != nil {
		t.Fatalf("首次打开 SQLite 文件失败: %v", openErr)
	}
	// store 是重启前设置人工接管的仓储集合。
	store := NewStore(database, DialectSQLite)
	// userID、cookieID 保存测试账号所有者与账号标识。
	userID, cookieID := seedAccount(t, store)
	// session 是待验证人工接管持久化的聊天会话。
	session := ChatSession{CookieID: cookieID, ChatID: "restart-chat", BuyerID: "restart-peer"}
	// upsertErr 保存会话写入错误。
	if upsertErr := store.Chats.UpsertSession(ctx, session); upsertErr != nil {
		t.Fatalf("写入会话失败: %v", upsertErr)
	}
	// manualErr 保存开启人工接管的模式切换结果。
	if manualErr := store.Chats.SetAutoReplyMode(ctx, userID, cookieID, session.ChatID, "manual"); manualErr != nil {
		t.Fatalf("开启人工接管失败: %v", manualErr)
	}
	// restarted 表示真实关闭并重新打开同一 SQLite 文件后的新仓储。
	restarted := reopenSQLiteStore(t, ctx, dbPath, store)
	defer restarted.DB.Close()
	// stored、findErr 保存重启后读取到的会话摘要。
	stored, findErr := restarted.Chats.FindSession(ctx, userID, cookieID, session.ChatID)
	if findErr != nil || stored.AutoReplyMode != "manual" {
		t.Fatalf("重启后人工接管模式丢失: session=%+v err=%v", stored, findErr)
	}
	// claimed、claimErr 验证人工接管模式在重启后继续拒绝自动回复 claim。
	claimed, claimErr := restarted.Chats.ClaimAutoReply(ctx, cookieID, session.ChatID)
	if claimErr != nil || claimed {
		t.Fatalf("重启后人工接管应拒绝自动回复: claimed=%v err=%v", claimed, claimErr)
	}
	// restoreErr 保存恢复自动回复模式的写入结果。
	if restoreErr := restarted.Chats.SetAutoReplyMode(ctx, userID, cookieID, session.ChatID, "auto"); restoreErr != nil {
		t.Fatalf("恢复自动回复模式失败: %v", restoreErr)
	}
	// autoClaimed、autoClaimErr 验证恢复 auto 后自动回复 claim 重新可用。
	autoClaimed, autoClaimErr := restarted.Chats.ClaimAutoReply(ctx, cookieID, session.ChatID)
	if autoClaimErr != nil || !autoClaimed {
		t.Fatalf("重启后恢复自动模式 claim 失败: claimed=%v err=%v", autoClaimed, autoClaimErr)
	}
}
