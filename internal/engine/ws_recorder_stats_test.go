package engine

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// waitRecorderStats 在有限时间内轮询等待聚合快照满足 pred，避免异步 worker 异常时测试悬挂。
// t 是测试上下文；r 是被测记录器；pred 是快照达成条件；返回满足条件时的快照。
func waitRecorderStats(t *testing.T, r *wsRecorder, pred func(wsRecorderStats) bool) wsRecorderStats {
	t.Helper()
	// deadline 是等待异步计数达成的预算。
	deadline := time.Now().Add(5 * time.Second)
	for {
		// snapshot 是当前累计快照。
		snapshot := r.statsSnapshot()
		if pred(snapshot) {
			return snapshot
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待聚合统计超时: %+v", snapshot)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestWSRecorderStatsSuccessCounters 验证成功刷盘后的接收/写入计数、最近成功时间，以及重复 start 不产生第二个 worker。
func TestWSRecorderStatsSuccessCounters(t *testing.T) {
	// account、store、cleanup 提供带真实 SQLite 存储的测试账号生命周期。
	account, _, store, cleanup := newAccountForTest(t)
	defer cleanup()
	// ctx、cancel 控制 worker 的可回收生命周期。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// recorder 是被测记录器；默认摘要间隔不影响本用例。
	recorder := newWSRecorder(store, account.CookieID, slog.Default())
	recorder.start(ctx)
	recorder.start(ctx)
	// callback 模拟 WS 连接注入的非阻塞报文回调。
	callback := recorder.callback()
	// i 是为触发整批刷盘而填充的诊断帧序号。
	for i := 0; i < WSRecordBatchSize; i++ {
		callback("in", "raw", "{}", "json", "")
	}
	// snapshot 等待整批持久化完成后核对各计数与最近成功时间。
	snapshot := waitRecorderStats(t, recorder, func(s wsRecorderStats) bool { return s.Written >= WSRecordBatchSize })
	if snapshot.Received != WSRecordBatchSize || snapshot.Dropped != 0 || snapshot.Failed != 0 {
		t.Fatalf("成功路径计数异常: %+v", snapshot)
	}
	if snapshot.LastSuccess.IsZero() {
		t.Fatal("成功写入后应记录最近成功时间")
	}
	cancel()
	if !recorder.waitContext(context.Background()) {
		t.Fatal("取消后记录器应退出")
	}
}

// TestWSRecorderStatsDropAndDuplicateConnectionCallbacks 验证队列满丢弃计数，
// 以及两次连接（重连前后）取得的回调共享同一队列与计数器，每帧只计数一次、不重复入队。
func TestWSRecorderStatsDropAndDuplicateConnectionCallbacks(t *testing.T) {
	// recorder 是容量 1 且未启动 worker 的有界记录器，用于确定性驱动丢弃分支。
	recorder := &wsRecorder{cookieID: "account", logger: slog.Default(), queue: make(chan db.WSMessage, 1)}
	// first、second 模拟重连前后两次连接分别注入的回调。
	first, second := recorder.callback(), recorder.callback()
	first("in", "raw-1", "{}", "json", "")
	second("out", "raw-2", "{}", "json", "")
	first("in", "raw-3", "{}", "json", "")
	// snapshot 应显示接收 3 帧、丢弃 2 帧，且没有写入或失败。
	snapshot := recorder.statsSnapshot()
	if snapshot.Received != 3 || snapshot.Dropped != 2 || snapshot.Written != 0 || snapshot.Failed != 0 {
		t.Fatalf("丢弃计数异常: %+v", snapshot)
	}
	if len(recorder.queue) != 1 {
		t.Fatalf("队列应只保留首帧: len=%d", len(recorder.queue))
	}
	// message 验证首帧业务字段没有在回调边界丢失。
	message := <-recorder.queue
	if message.Direction != "in" || message.RawText != "raw-1" {
		t.Fatalf("首帧内容异常: %+v", message)
	}
	if !snapshot.LastSuccess.IsZero() {
		t.Fatal("未发生成功写入时最近成功时间应为零值")
	}
}

// TestWSRecorderStatsFailedWriteAndSanitization 验证持续写入失败时的失败计数、最近成功时间保持零值，
// 且失败告警与异常聚合摘要都不包含报文正文、凭证或解析错误标记。
func TestWSRecorderStatsFailedWriteAndSanitization(t *testing.T) {
	// account、store、cleanup 提供 ws_messages 表将被删除的测试账号。
	account, _, store, cleanup := newAccountForTest(t)
	defer cleanup()
	// ctx、cancel 控制 worker 生命周期。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// dropErr 保存删除诊断表的错误，用于构造持续写入失败。
	if _, dropErr := store.DB.ExecContext(ctx, `DROP TABLE ws_messages`); dropErr != nil {
		t.Fatal(dropErr)
	}
	// logs 收集全部日志输出，供脱敏断言。
	logs := &lockedBuffer{}
	// failing 是预置失败存储的被测记录器；摘要间隔缩小以便快速驱动聚合输出。
	failing := newWSRecorder(store, account.CookieID, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	failing.statsInterval = 5 * time.Millisecond
	failing.start(ctx)
	// callback 模拟携带敏感标记的 WS 帧；这些标记绝不允许出现在日志中。
	callback := failing.callback()
	// i 是为触发整批刷盘而填充的诊断帧序号。
	for i := 0; i < WSRecordBatchSize; i++ {
		callback("in", "SECRET-RAW-PAYLOAD", `{"token":"SECRET-TOKEN-VALUE"}`, "json", "SECRET-PARSE-ERROR")
	}
	waitLog(t, logs, "记录 WS 报文失败")
	// snapshot 等待失败计数达成；失败路径不得出现成功写入或最近成功时间。
	snapshot := waitRecorderStats(t, failing, func(s wsRecorderStats) bool { return s.Failed >= WSRecordBatchSize })
	if snapshot.Written != 0 || !snapshot.LastSuccess.IsZero() {
		t.Fatalf("失败路径不应有成功写入: %+v", snapshot)
	}
	waitLog(t, logs, "WS 报文记录异常聚合")
	// 部分批次先刷盘时首个摘要可能携带中间失败计数，等待累计 32 帧的聚合行出现再断言。
	waitLog(t, logs, "failed=32")
	if !logs.contains("last_success=never") {
		t.Fatal("异常聚合摘要应包含从未成功标记")
	}
	if logs.contains("SECRET-RAW-PAYLOAD") || logs.contains("SECRET-TOKEN-VALUE") || logs.contains("SECRET-PARSE-ERROR") {
		t.Fatal("日志不得包含报文正文、凭证或解析错误标记")
	}
	cancel()
	if !failing.waitContext(context.Background()) {
		t.Fatal("取消后记录器应退出")
	}
}

// TestWSRecorderStatsPeriodicSummary 验证正常路径下 worker 周期输出脱敏聚合摘要：
// 计数字段完整、账号标识使用 account 键、最近成功时间可读，且不包含报文内容。
func TestWSRecorderStatsPeriodicSummary(t *testing.T) {
	// account、store、cleanup 提供带真实 SQLite 存储的测试账号。
	account, _, store, cleanup := newAccountForTest(t)
	defer cleanup()
	// ctx、cancel 控制 worker 生命周期。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// logs 收集 Debug 级别日志。
	logs := &lockedBuffer{}
	// recorder 是被测记录器；摘要间隔缩小以便在首个刷盘周期后立即输出摘要。
	recorder := newWSRecorder(store, account.CookieID, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	recorder.statsInterval = 5 * time.Millisecond
	recorder.start(ctx)
	// callback 模拟携带敏感标记的 WS 帧。
	callback := recorder.callback()
	callback("in", "SECRET-RAW-PAYLOAD", `{"cookie":"SECRET-COOKIE-VALUE"}`, "json", "")
	callback("out", "raw-2", "{}", "json", "")
	// 先确认两帧已持久化，再等待聚合摘要，避免摘要与刷盘交错时读到中间写入计数。
	waitRecorderStats(t, recorder, func(s wsRecorderStats) bool { return s.Written >= 2 })
	waitLog(t, logs, "WS 报文记录聚合")
	if !logs.contains("received=2") || !logs.contains("written=2") || !logs.contains("dropped=0") || !logs.contains("failed=0") {
		t.Fatal("聚合摘要应包含完整累计计数")
	}
	if !logs.contains("account=" + account.CookieID) {
		t.Fatal("聚合摘要应按 account 键输出账号标识")
	}
	if !logs.contains("last_success=") || logs.contains("last_success=never") {
		t.Fatal("成功写入后摘要应输出可读的最近成功时间")
	}
	if logs.contains("SECRET-RAW-PAYLOAD") || logs.contains("SECRET-COOKIE-VALUE") {
		t.Fatal("聚合摘要不得包含报文正文或凭证标记")
	}
	cancel()
	if !recorder.waitContext(context.Background()) {
		t.Fatal("取消后记录器应退出")
	}
}

// TestWSRecorderStatsCancelFinalSummary 验证取消后 worker 退出前输出累计摘要、计数保持可读，
// 且无流量账号退出时同样输出零接收摘要。
func TestWSRecorderStatsCancelFinalSummary(t *testing.T) {
	// account、store、cleanup 提供带真实 SQLite 存储的测试账号。
	account, _, store, cleanup := newAccountForTest(t)
	defer cleanup()
	// ctx、cancel 控制被测 worker 的生命周期。
	ctx, cancel := context.WithCancel(context.Background())
	// logs 收集退出摘要。
	logs := &lockedBuffer{}
	// recorder 是被测记录器。
	recorder := newWSRecorder(store, account.CookieID, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	recorder.start(ctx)
	// callback 模拟两帧入队后立即停止账号。
	callback := recorder.callback()
	callback("in", "raw", "{}", "json", "")
	callback("in", "raw-2", "{}", "json", "")
	cancel()
	if !recorder.waitContext(context.Background()) {
		t.Fatal("取消后记录器应退出")
	}
	waitLog(t, logs, "WS 报文记录 worker 退出")
	// snapshot 是退出后的累计快照；接收计数必须保留，其余计数之和不得超过接收数。
	snapshot := recorder.statsSnapshot()
	if snapshot.Received != 2 {
		t.Fatalf("退出后接收计数应保留: %+v", snapshot)
	}
	if snapshot.Written+snapshot.Failed+snapshot.Dropped > snapshot.Received {
		t.Fatalf("退出后计数应保持一致: %+v", snapshot)
	}

	// idleLogs 收集无流量账号的退出摘要。
	idleLogs := &lockedBuffer{}
	// idleRecorder 验证无流量账号退出时仍输出零接收摘要。
	idleRecorder := newWSRecorder(store, account.CookieID, slog.New(slog.NewTextHandler(idleLogs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	// idleCtx、idleCancel 控制空转 worker 的生命周期。
	idleCtx, idleCancel := context.WithCancel(context.Background())
	idleRecorder.start(idleCtx)
	idleCancel()
	if !idleRecorder.waitContext(context.Background()) {
		t.Fatal("空转记录器取消后应退出")
	}
	waitLog(t, idleLogs, "WS 报文记录 worker 退出")
	if !idleLogs.contains("received=0") {
		t.Fatal("空转退出摘要应显示零接收")
	}
}

// TestWSRecorderStatsSnapshotBoundaries 验证零值与空接收者快照返回全零且不 panic。
func TestWSRecorderStatsSnapshotBoundaries(t *testing.T) {
	// nilRecorder 覆盖空接收者的容忍读取。
	var nilRecorder *wsRecorder
	// snapshot 是空接收者返回的快照，应为全零值。
	if snapshot := nilRecorder.statsSnapshot(); snapshot != (wsRecorderStats{}) {
		t.Fatalf("空接收者快照应为零值: %+v", snapshot)
	}
	// bare 是未写入任何计数的记录器。
	bare := &wsRecorder{}
	// snapshot 是零值记录器的快照，应全零且最近成功时间保持零值。
	if snapshot := bare.statsSnapshot(); snapshot != (wsRecorderStats{}) || !snapshot.LastSuccess.IsZero() {
		t.Fatalf("零值记录器快照应为零值: %+v", snapshot)
	}
}
