package adapter

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// capturingRecoveryNotifier 记录告警标题与正文，用于断言脱敏提示内容。
type capturingRecoveryNotifier struct {
	// mu 保护下列字段。
	mu sync.Mutex
	// titles、bodies 按调用顺序保存告警标题与正文。
	titles []string
	bodies []string
}

// NotifyAccountAlert 记录一次告警调用。
func (c *capturingRecoveryNotifier) NotifyAccountAlert(_, _ string, title, body string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.titles = append(c.titles, title)
	c.bodies = append(c.bodies, body)
}

// snapshot 返回告警标题与正文副本。
func (c *capturingRecoveryNotifier) snapshot() ([]string, []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.titles...), append([]string(nil), c.bodies...)
}

// buildHistoryMsg 构造一条闲鱼历史消息节点，senderID 决定是买家还是卖家消息。
func buildHistoryMsg(msgID, senderID string, sentAtMs int64) map[string]any {
	return map[string]any{
		"message": map[string]any{
			"messageId": msgID,
			"createAt":  sentAtMs,
			"extension": map[string]any{"senderUserId": senderID + "@goofish"},
			"content":   map[string]any{"custom": map[string]any{"data": encodeHistoryText("正文-" + msgID)}},
		},
	}
}

// newStaleRecoveryCoordinator 构造无静默等待、消息窗口 30 分钟、订单域关闭的协调器并启动。
func newStaleRecoveryCoordinator(t *testing.T, now time.Time, store *fakeRecoveryStore, acc RecoveryAccountInstance, notifier *capturingRecoveryNotifier, logger *slog.Logger) *RecoveryCoordinator {
	t.Helper()
	// coord 是待测协调器。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:        true,
			MessageEnabled: true,
			OrderEnabled:   false,
			MessageWindow:  30 * time.Minute,
			Cooldown:       0,
			SettleWait:     0,
		},
		Store:    store,
		Notifier: notifier,
		Logger:   logger,
		Now:      func() time.Time { return now },
		Lookup:   func(string) (RecoveryAccountInstance, bool) { return acc, true },
	})
	// startErr 是协调器启动错误；启动失败时后续调度无意义。
	startErr := coord.Start(context.Background())
	if startErr != nil {
		t.Fatalf("启动协调器失败: %v", startErr)
	}
	t.Cleanup(func() { _ = coord.CloseContext(context.Background()) })
	return coord
}

// TestRecoveryFourHourGapRemoteStaleNotReplied 验证 4 小时缺口下平台历史里的过期消息只登记账本并发脱敏提示，不提交回复。
func TestRecoveryFourHourGapRemoteStaleNotReplied(t *testing.T) {
	// now 是固定时钟。
	now := time.Unix(1700000000, 0)
	// store 预置 4 小时前的消息对账进度，模拟休眠唤醒后的缺口。
	store := &fakeRecoveryStore{state: db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-4 * time.Hour).Unix()}}
	// notifier 捕获脱敏提示。
	notifier := &capturingRecoveryNotifier{}
	// secret 是过期消息正文片段，不得出现在提示或日志中。
	secret := "正文-stale-old"
	// acc 平台历史包含 3 小时前的过期消息与 2 分钟前的新消息。
	acc := &fakeRecoveryAccount{
		ready: true,
		myID:  "seller-1",
		convBody: map[string]any{
			"userConvs": []any{
				buildTestConv("chat-gap", "buyer-9", "item-9", "buyer-9", "stale-old", now.Add(-3*time.Hour).UnixMilli()),
			},
		},
		historyByChat: map[string]map[string]any{
			"chat-gap": {
				"userMessageModels": []any{
					buildHistoryMsg("m-new", "buyer-9", now.Add(-2*time.Minute).UnixMilli()),
					buildHistoryMsg("stale-old", "buyer-9", now.Add(-3*time.Hour).UnixMilli()),
				},
			},
		},
	}
	// logBuf 捕获摘要日志。
	var logBuf bytes.Buffer
	// coord 构造并启动协调器。
	coord := newStaleRecoveryCoordinator(t, now, store, acc, notifier, slog.New(slog.NewTextHandler(&logBuf, nil)))
	if !coord.Schedule("acc-1", "wake") {
		t.Fatal("首次调度应当成功")
	}
	coord.wg.Wait()

	if len(acc.backfilled) != 1 || acc.backfilled[0].MessageID != "m-new" {
		t.Fatalf("过期消息不得提交回复，期望仅投递 m-new，实际 %+v", acc.backfilled)
	}
	if len(store.skippedKeys) != 1 || store.skippedKeys[0] != "stale-old" {
		t.Fatalf("期望仅登记 stale-old 为跳过，实际 %+v", store.skippedKeys)
	}
	if store.skipReasons["stale-old"] != recoveryStaleSkipReason {
		t.Fatalf("跳过原因应为 %q，实际 %q", recoveryStaleSkipReason, store.skipReasons["stale-old"])
	}
	if store.msgReconciledCount != 1 {
		t.Fatalf("过期消息登记完成后应推进对账进度，实际 %d", store.msgReconciledCount)
	}
	if store.lastStatus != db.RecoveryStatusPartial || store.lastReason != "stale_messages_need_review" {
		t.Fatalf("存在过期消息时不得误报成功，实际 status=%q reason=%q", store.lastStatus, store.lastReason)
	}
	// titles、bodies 读取捕获的告警。
	titles, bodies := notifier.snapshot()
	if len(titles) != 1 || len(bodies) != 1 {
		t.Fatalf("期望恰好发送 1 条人工检查提示，实际 %+v", titles)
	}
	// body 是提示正文。
	body := bodies[0]
	// forbidden 是不允许出现在脱敏提示中的会话、买家、商品、消息键与正文片段。
	for _, forbidden := range []string{"chat-gap", "buyer-9", "item-9", "stale-old", secret, "m-new"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("脱敏提示不得包含 %q: %s", forbidden, body)
		}
	}
	if !strings.Contains(body, "1 个会话") || !strings.Contains(body, "1 条") {
		t.Fatalf("提示应包含会话数与消息数: %s", body)
	}
	if len([]rune(body)) > maxRecoveryNoticeRunes+1 {
		t.Fatalf("提示应被截断到上限，实际长度 %d", len([]rune(body)))
	}
	// logs 是摘要日志文本。
	logs := logBuf.String()
	// forbidden 是不允许出现在日志中的会话、买家与正文片段。
	for _, forbidden := range []string{"chat-gap", "buyer-9", secret} {
		if strings.Contains(logs, forbidden) {
			t.Fatalf("日志不得包含敏感标识或正文 %q: %s", forbidden, logs)
		}
	}
	// key 是摘要日志中必须出现的域状态与统计字段。
	for _, key := range []string{"message_status=partial", "message_reason=stale_messages_need_review", "order_status=not_scheduled", "stale_messages=1", "stale_sessions=1"} {
		if !strings.Contains(logs, key) {
			t.Fatalf("日志缺少字段 %q: %s", key, logs)
		}
	}
}

// TestRecoveryLocalAndHybridBatchesNeverReplyStale 验证本地快照与平台覆写混合场景下过期消息同样只登记不回复。
func TestRecoveryLocalAndHybridBatchesNeverReplyStale(t *testing.T) {
	// now 是固定时钟。
	now := time.Unix(1700000000, 0)
	// store 预置 4 小时缺口，本地 chat-local 有 1 条过期与 1 条可回复消息。
	store := &fakeRecoveryStore{
		state: db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-4 * time.Hour).Unix()},
		localSessions: []db.PendingReplySessionCandidate{
			{ChatID: "chat-local", ItemID: "item-l", LastMessageAt: now.Add(-2 * time.Minute).UnixMilli()},
		},
		localMessages: map[string][]db.ChatMessage{
			"chat-local": {
				{ChatID: "chat-local", MessageKey: "local-new", Direction: "incoming", SenderID: "buyer-l", SentAt: now.Add(-2 * time.Minute).UnixMilli()},
				{ChatID: "chat-local", MessageKey: "local-stale", Direction: "incoming", SenderID: "buyer-l", SentAt: now.Add(-2 * time.Hour).UnixMilli()},
			},
		},
	}
	// notifier 捕获脱敏提示。
	notifier := &capturingRecoveryNotifier{}
	// acc 平台会话列表为空，因此本地批次原样进入投递与登记阶段。
	acc := &fakeRecoveryAccount{ready: true, myID: "seller-1", convBody: map[string]any{"userConvs": []any{}}}
	// coord 构造并启动协调器。
	coord := newStaleRecoveryCoordinator(t, now, store, acc, notifier, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	if !coord.Schedule("acc-1", "wake") {
		t.Fatal("首次调度应当成功")
	}
	coord.wg.Wait()

	if len(acc.backfilled) != 1 || acc.backfilled[0].MessageID != "local-new" {
		t.Fatalf("本地过期消息不得提交回复，期望仅投递 local-new，实际 %+v", acc.backfilled)
	}
	if len(store.skippedKeys) != 1 || store.skippedKeys[0] != "local-stale" {
		t.Fatalf("期望仅登记 local-stale 为跳过，实际 %+v", store.skippedKeys)
	}
	if store.lastStatus != db.RecoveryStatusPartial {
		t.Fatalf("本地过期消息同样应以 partial 收口，实际 %q", store.lastStatus)
	}
}

// TestRecoveryStaleBoundaryUsesReplyWindowExactly 验证恰好位于回复时效起点的消息仍可回复，早 1 毫秒的消息只登记。
func TestRecoveryStaleBoundaryUsesReplyWindowExactly(t *testing.T) {
	// now 是固定时钟。
	now := time.Unix(1700000000, 0)
	// replyStartMs 是自动回复时效起点。
	replyStartMs := now.Add(-30 * time.Minute).UnixMilli()
	// store 预置 4 小时缺口。
	store := &fakeRecoveryStore{state: db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-4 * time.Hour).Unix()}}
	// acc 平台历史包含恰好 1 条边界消息与 1 条早 1 毫秒的消息。
	acc := &fakeRecoveryAccount{
		ready: true,
		myID:  "seller-1",
		convBody: map[string]any{
			"userConvs": []any{
				buildTestConv("chat-b", "buyer-b", "item-b", "buyer-b", "m-edge", replyStartMs),
			},
		},
		historyByChat: map[string]map[string]any{
			"chat-b": {
				"userMessageModels": []any{
					buildHistoryMsg("m-edge", "buyer-b", replyStartMs),
					buildHistoryMsg("m-before", "buyer-b", replyStartMs-1),
				},
			},
		},
	}
	// coord 构造并启动协调器。
	coord := newStaleRecoveryCoordinator(t, now, store, acc, &capturingRecoveryNotifier{}, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	if !coord.Schedule("acc-1", "wake") {
		t.Fatal("首次调度应当成功")
	}
	coord.wg.Wait()

	if len(acc.backfilled) != 1 || acc.backfilled[0].MessageID != "m-edge" {
		t.Fatalf("恰好位于时效起点的消息应可回复，实际 %+v", acc.backfilled)
	}
	if len(store.skippedKeys) != 1 || store.skippedKeys[0] != "m-before" {
		t.Fatalf("早 1 毫秒的消息应只登记为跳过，实际 %+v", store.skippedKeys)
	}
}

// TestRecoveryStaleProgressSurvivesRestartAndSkipsLedgerTerminal 验证重启后复用同一进度，且已登记跳过的过期消息不再重复提示。
func TestRecoveryStaleProgressSurvivesRestartAndSkipsLedgerTerminal(t *testing.T) {
	// now 是固定时钟。
	now := time.Unix(1700000000, 0)
	// store 模拟跨重启共享的持久化进度与账本。
	store := &fakeRecoveryStore{state: db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-4 * time.Hour).Unix()}}
	// notifier 捕获两轮调用的提示。
	notifier := &capturingRecoveryNotifier{}
	// logger 丢弃日志。
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	// acc 平台历史包含 1 条过期消息。
	acc := &fakeRecoveryAccount{
		ready: true,
		myID:  "seller-1",
		convBody: map[string]any{
			"userConvs": []any{
				buildTestConv("chat-r", "buyer-r", "item-r", "buyer-r", "stale-r", now.Add(-3*time.Hour).UnixMilli()),
			},
		},
		historyByChat: map[string]map[string]any{
			"chat-r": {"userMessageModels": []any{buildHistoryMsg("stale-r", "buyer-r", now.Add(-3*time.Hour).UnixMilli())}},
		},
	}
	// first 是重启前的协调器。
	first := newStaleRecoveryCoordinator(t, now, store, acc, notifier, logger)
	if !first.Schedule("acc-1", "wake") {
		t.Fatal("重启前调度应当成功")
	}
	first.wg.Wait()
	if len(store.skippedKeys) != 1 {
		t.Fatalf("重启前应登记 1 条过期消息，实际 %+v", store.skippedKeys)
	}
	// progressed 是重启前推进后的对账进度，模拟挂起重启后重新读取到的检查点。
	progressed := store.state.LastMessageReconciledAtUnix
	if progressed != now.Unix() {
		t.Fatalf("重启前对账进度应推进到当前，实际 %d", progressed)
	}
	// later 是重启后的时钟，距上次进度仅 10 分钟，发现窗口应退回基础 30 分钟。
	later := now.Add(10 * time.Minute)
	// second 是重启后基于同一持久化进度的新协调器。
	second := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config:   RecoveryConfig{Enabled: true, MessageEnabled: true, MessageWindow: 30 * time.Minute, Cooldown: 0, SettleWait: 0},
		Store:    store,
		Notifier: notifier,
		Logger:   logger,
		Now:      func() time.Time { return later },
		Lookup:   func(string) (RecoveryAccountInstance, bool) { return acc, true },
	})
	_ = second.Start(context.Background())
	defer func() { _ = second.CloseContext(context.Background()) }()
	if !second.Schedule("acc-1", "restart") {
		t.Fatal("重启后调度应当成功")
	}
	second.wg.Wait()
	// titles、bodies 读取全部提示。
	titles, _ := notifier.snapshot()
	if len(titles) != 1 {
		t.Fatalf("已登记跳过的过期消息在重启后不得重复提示，实际共 %d 条", len(titles))
	}
	if store.lastStatus != db.RecoveryStatusOK {
		t.Fatalf("无新过期消息的重启轮应以 ok 收口，实际 %q reason=%q", store.lastStatus, store.lastReason)
	}
}

// TestRecoveryStaleIsolatedOnGenerationChangeAndMarkFailure 验证旧代次不登记过期消息，以及账本登记失败时不推进进度。
func TestRecoveryStaleIsolatedOnGenerationChangeAndMarkFailure(t *testing.T) {
	// now 是固定时钟。
	now := time.Unix(1700000000, 0)
	// acc 在历史拉取时把连接代次从 1 推进到 2，模拟运行期间被新连接接管。
	acc := &genAwareRecoveryAccount{
		fakeRecoveryAccount: &fakeRecoveryAccount{
			ready: true,
			myID:  "seller-1",
			convBody: map[string]any{
				"userConvs": []any{
					buildTestConv("chat-g", "buyer-g", "item-g", "buyer-g", "stale-g", now.Add(-3*time.Hour).UnixMilli()),
				},
			},
			historyByChat: map[string]map[string]any{
				"chat-g": {"userMessageModels": []any{buildHistoryMsg("stale-g", "buyer-g", now.Add(-3*time.Hour).UnixMilli())}},
			},
		},
	}
	acc.gen.Store(1)
	// bump 在历史拉取后切换代次并标记新连接尚未就绪，模拟旧连接被接管且新连接仍在握手。
	acc.onAfterHistory = func(string) {
		acc.gen.Store(2)
		acc.ready = false
	}
	// store 预置 4 小时缺口。
	store := &fakeRecoveryStore{state: db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-4 * time.Hour).Unix()}}
	// notifier 捕获提示。
	notifier := &capturingRecoveryNotifier{}
	// coord 构造并启动协调器；SettleWait 决定中断承接间距，设为短值以便新代次快速复核后退出。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config:   RecoveryConfig{Enabled: true, MessageEnabled: true, MessageWindow: 30 * time.Minute, Cooldown: 0, SettleWait: 20 * time.Millisecond},
		Store:    store,
		Notifier: notifier,
		Logger:   slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
		Now:      func() time.Time { return now },
		Lookup:   func(string) (RecoveryAccountInstance, bool) { return acc, true },
	})
	_ = coord.Start(context.Background())
	defer func() { _ = coord.CloseContext(context.Background()) }()
	if !coord.Schedule("acc-1", "gen") {
		t.Fatal("调度应当成功")
	}
	coord.wg.Wait()
	if len(store.skippedKeys) != 0 {
		t.Fatalf("旧代次不得登记过期消息，实际 %+v", store.skippedKeys)
	}
	if store.msgReconciledCount != 0 {
		t.Fatalf("旧代次不得推进对账进度，实际 %d", store.msgReconciledCount)
	}
	// titles 确认旧代次未发送提示。
	titles, _ := notifier.snapshot()
	if len(titles) != 0 {
		t.Fatalf("旧代次不得发送人工检查提示，实际 %d 条", len(titles))
	}

	// markStore 注入账本登记错误，验证登记失败时不推进进度。
	markStore := &fakeRecoveryStore{
		state:   db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-4 * time.Hour).Unix()},
		skipErr: errors.New("ledger write failed"),
	}
	// markAcc 平台历史包含 1 条过期消息。
	markAcc := &fakeRecoveryAccount{
		ready: true,
		myID:  "seller-1",
		convBody: map[string]any{
			"userConvs": []any{
				buildTestConv("chat-m", "buyer-m", "item-m", "buyer-m", "stale-m", now.Add(-3*time.Hour).UnixMilli()),
			},
		},
		historyByChat: map[string]map[string]any{
			"chat-m": {"userMessageModels": []any{buildHistoryMsg("stale-m", "buyer-m", now.Add(-3*time.Hour).UnixMilli())}},
		},
	}
	// markCoord 构造注入登记失败的协调器。
	markCoord := newStaleRecoveryCoordinator(t, now, markStore, markAcc, &capturingRecoveryNotifier{}, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	if !markCoord.Schedule("acc-2", "mark") {
		t.Fatal("调度应当成功")
	}
	markCoord.wg.Wait()
	if markStore.msgReconciledCount != 0 {
		t.Fatalf("账本登记失败时不得推进对账进度，实际 %d", markStore.msgReconciledCount)
	}
	if markStore.lastStatus != db.RecoveryStatusPartial || markStore.lastReason != "stale_ledger_mark_error" {
		t.Fatalf("登记失败应以 partial/stale_ledger_mark_error 收口，实际 status=%q reason=%q", markStore.lastStatus, markStore.lastReason)
	}
}

// TestRecoveryManualAndBuyerSessionsNeverFlaggedStale 验证人工接管与买家侧会话不拉取历史、不登记过期消息也不提示。
func TestRecoveryManualAndBuyerSessionsNeverFlaggedStale(t *testing.T) {
	// now 是固定时钟。
	now := time.Unix(1700000000, 0)
	// store 预置 4 小时缺口。
	store := &fakeRecoveryStore{state: db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-4 * time.Hour).Unix()}}
	// roles 把两个人工会话与一个买家会话标记为必须跳过。
	roles := fakeRecoveryRoleReader{roles: map[string]db.ChatSession{
		"chat-manual": {AccountRole: "seller", AutoReplyMode: "manual"},
		"chat-buyer":  {AccountRole: "buyer", AutoReplyMode: "auto"},
	}}
	// acc 平台返回这三个 3 小时前活跃的会话。
	acc := &fakeRecoveryAccount{
		ready: true,
		myID:  "seller-1",
		convBody: map[string]any{
			"userConvs": []any{
				buildTestConv("chat-manual", "buyer-1", "item-1", "buyer-1", "stale-1", now.Add(-3*time.Hour).UnixMilli()),
				buildTestConv("chat-buyer", "buyer-2", "item-2", "buyer-2", "stale-2", now.Add(-3*time.Hour).UnixMilli()),
			},
		},
		historyByChat: map[string]map[string]any{
			"chat-manual": {"userMessageModels": []any{buildHistoryMsg("stale-1", "buyer-1", now.Add(-3*time.Hour).UnixMilli())}},
			"chat-buyer":  {"userMessageModels": []any{buildHistoryMsg("stale-2", "buyer-2", now.Add(-3*time.Hour).UnixMilli())}},
		},
	}
	// notifier 捕获提示。
	notifier := &capturingRecoveryNotifier{}
	// logBuf 捕获日志。
	var logBuf bytes.Buffer
	// coord 构造并启动协调器。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config:   RecoveryConfig{Enabled: true, MessageEnabled: true, MessageWindow: 30 * time.Minute, Cooldown: 0, SettleWait: 0},
		Store:    store,
		Roles:    roles,
		Notifier: notifier,
		Logger:   slog.New(slog.NewTextHandler(&logBuf, nil)),
		Now:      func() time.Time { return now },
		Lookup:   func(string) (RecoveryAccountInstance, bool) { return acc, true },
	})
	_ = coord.Start(context.Background())
	defer func() { _ = coord.CloseContext(context.Background()) }()
	if !coord.Schedule("acc-1", "roles") {
		t.Fatal("调度应当成功")
	}
	coord.wg.Wait()

	if len(acc.historyCalls) != 0 {
		t.Fatalf("人工接管与买家侧会话不得拉取历史，实际 %+v", acc.historyCalls)
	}
	if len(store.skippedKeys) != 0 {
		t.Fatalf("人工接管与买家侧会话不得登记过期消息，实际 %+v", store.skippedKeys)
	}
	// titles 确认没有发送提示。
	titles, _ := notifier.snapshot()
	if len(titles) != 0 {
		t.Fatalf("人工接管与买家侧会话不得触发人工检查提示，实际 %d 条", len(titles))
	}
	// logs 用于断言跳过分类。
	logs := logBuf.String()
	// key 是必须出现的会话角色跳过分类。
	for _, key := range []string{"manual_takeover", "buyer_role_session"} {
		if !strings.Contains(logs, key) {
			t.Fatalf("日志缺少跳过分类 %q: %s", key, logs)
		}
	}
	if store.lastStatus != db.RecoveryStatusOK {
		t.Fatalf("无过期消息时应以 ok 收口，实际 %q", store.lastStatus)
	}
}

// failingCheckpointStore 仅拒绝写入检查点，其他消息账本操作沿用内存仓储。
type failingCheckpointStore struct {
	// fakeRecoveryStore 提供已成功读取的本地状态。
	*fakeRecoveryStore
}

// RecordMessageReconciled 模拟消息扫描完成后持久化时间戳失败，不修改原进度。
func (f failingCheckpointStore) RecordMessageReconciled(context.Context, string, int64, int64) error {
	return errors.New("checkpoint unavailable")
}

// RecordOrderReconciled 模拟首屏入库后保存游标失败，区别于平台请求失败。
func (f failingCheckpointStore) RecordOrderReconciled(context.Context, string, int64, string) error {
	return errors.New("checkpoint unavailable")
}

// TestRecoveryCheckpointFailure 验证两个域的进度写入失败均不可误报成功，已入库订单仍接受原调度器核对。
func TestRecoveryCheckpointFailure(t *testing.T) {
	// acc 提供空的成功会话页，避免引入真实平台依赖。
	acc := &fakeRecoveryAccount{ready: true, myID: "seller-test", convBody: map[string]any{"userConvs": []any{}}}
	// wakes 仅统计同步成功后触发的调度次数。
	wakes := 0
	// coord 直接调用同步方法，不启动后台调度。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{MessageWindow: 30 * time.Minute},
		Store:  failingCheckpointStore{&fakeRecoveryStore{}},
		// 模拟成功写入订单第一页。
		SyncOrdersFirstPage: func(context.Context, string) error { return nil },
		// 仅观察唤醒，不发起发货。
		WakeAutomation: func() { wakes++ },
	})
	// stats 区分平台同步结果与本地检查点结果。
	stats := &recoveryRunStats{skippedReasons: make(map[string]int)}
	// msg 和 order 分别保存消息、订单的状态及脱敏原因。
	msg := coord.reconcileMessages(context.Background(), "test", acc, 0, db.AccountRecoveryState{}, stats)
	// order 保留首屏抓取成功但进度落库失败的状态。
	order := coord.reconcileOrders(context.Background(), "test", acc, 0, stats)
	if msg.status != db.RecoveryStatusPartial || msg.reason != "message_checkpoint_failed" || order.status != db.RecoveryStatusPartial || order.reason != "order_checkpoint_failed" || !stats.orderSynced || wakes != 1 {
		t.Fatalf("检查点失败处理异常: msg=%+v order=%+v wakes=%d", msg, order, wakes)
	}
}

// TestRecoverySingleDomainFailureKeepsOtherDomainProgress 验证消息域失败时订单域独立完成，且日志域状态相互独立。
func TestRecoverySingleDomainFailureKeepsOtherDomainProgress(t *testing.T) {
	// store 记录双域进度。
	store := &fakeRecoveryStore{}
	// acc 在会话列表接口返回普通错误。
	acc := &fakeRecoveryAccount{ready: true, myID: "seller-1", convErr: errors.New("network down")}
	// orderSynced 记录订单域是否执行。
	var orderSynced bool
	// logBuf 捕获摘要日志。
	var logBuf bytes.Buffer
	// clockTicks 为单调时钟读取计数：每次读取推进 1 秒。固定时钟下 nextAllowedAt 恒晚于当前时刻，
	// 退避定时器到期后重评估仍判定未到期并反复重挂定时器（活锁）；生产环境时钟自然推进，不存在此问题。
	var clockTicks atomic.Int64
	// clockBase 是单调时钟的起始时刻。
	clockBase := time.Unix(1700000000, 0)
	// coord 构造双域启用的协调器，使用极短退避让有界重试快速耗尽。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{Enabled: true, MessageEnabled: true, OrderEnabled: true, MessageWindow: 30 * time.Minute, Cooldown: 0, SettleWait: 0, RetryBackoff: 5 * time.Millisecond},
		Store:  store,
		SyncOrdersFirstPage: func(context.Context, string) error {
			orderSynced = true
			return nil
		},
		Logger: slog.New(slog.NewTextHandler(&logBuf, nil)),
		Now:    func() time.Time { return clockBase.Add(time.Duration(clockTicks.Add(1)) * time.Second) },
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
	})
	_ = coord.Start(context.Background())
	defer func() { _ = coord.CloseContext(context.Background()) }()
	if !coord.Schedule("acc-1", "domains") {
		t.Fatal("调度应当成功")
	}
	coord.wg.Wait()

	if !orderSynced || store.orderReconciledCount != 1 {
		t.Fatalf("消息域失败不得阻断订单域，实际 orderSynced=%v reconciled=%d", orderSynced, store.orderReconciledCount)
	}
	if store.msgReconciledCount != 0 {
		t.Fatalf("消息域失败时不得推进消息对账进度，实际 %d", store.msgReconciledCount)
	}
	// logs 用于断言双域独立状态。
	logs := logBuf.String()
	// key 是摘要日志中必须出现的双域状态与原因字段。
	for _, key := range []string{"message_status=failed", "order_status=ok", "order_reason=order_page1_synced"} {
		if !strings.Contains(logs, key) {
			t.Fatalf("日志缺少字段 %q: %s", key, logs)
		}
	}
	if strings.Contains(logs, "order_reason=completed") {
		t.Fatalf("单页订单同步不得宣称全量完成: %s", logs)
	}
}

// TestRecoveryCancelledBeforePlatformScanLogsCancelled 验证取消发生在静默等待后、平台扫描前时域日志记为 cancelled。
func TestRecoveryCancelledBeforePlatformScanLogsCancelled(t *testing.T) {
	// now 是固定时钟。
	now := time.Unix(1700000000, 0)
	// store 记录进度。
	store := &fakeRecoveryStore{}
	// ctx 可在运行期间取消。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// acc 在会话列表接口阻塞直到上下文取消。
	acc := &genAwareRecoveryAccount{fakeRecoveryAccount: &fakeRecoveryAccount{ready: true, myID: "seller-1"}}
	acc.gen.Store(1)
	acc.onFetchConv = func(callCtx context.Context, _ int32) (map[string]any, string, error) {
		cancel()
		<-callCtx.Done()
		return nil, "", callCtx.Err()
	}
	// logBuf 捕获摘要日志。
	var logBuf bytes.Buffer
	// coord 构造并在调度后立即取消。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{Enabled: true, MessageEnabled: true, MessageWindow: 30 * time.Minute, Cooldown: 0, SettleWait: 0},
		Store:  store,
		Logger: slog.New(slog.NewTextHandler(&logBuf, nil)),
		Now:    func() time.Time { return now },
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
	})
	_ = coord.Start(ctx)
	defer func() { _ = coord.CloseContext(context.Background()) }()
	if !coord.Schedule("acc-1", "cancel") {
		t.Fatal("调度应当成功")
	}
	coord.wg.Wait()
	// logs 用于断言取消分类。
	logs := logBuf.String()
	if !strings.Contains(logs, "message_status=cancelled") {
		t.Fatalf("取消的运行应记为 cancelled: %s", logs)
	}
}

// TestRecoveryDiscoveryCappedSendsRealNotice 验证断线缺口超过 12 小时时窗口被截断，必须发送真实的脱敏提示并以 partial 收口，
// 同时因窗口内范围已扫描完毕而推进对账进度，避免下一轮仍被同一缺口截断。
func TestRecoveryDiscoveryCappedSendsRealNotice(t *testing.T) {
	// now 是固定时钟。
	now := time.Unix(1700000000, 0)
	// store 预置 20 小时缺口，远超 12 小时发现上限。
	store := &fakeRecoveryStore{state: db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-20 * time.Hour).Unix()}}
	// notifier 捕获截断提示。
	notifier := &capturingRecoveryNotifier{}
	// acc 平台会话列表为空，仅验证截断提示与收口状态。
	acc := &fakeRecoveryAccount{ready: true, myID: "seller-1", convBody: map[string]any{"userConvs": []any{}}}
	// logBuf 捕获摘要日志。
	var logBuf bytes.Buffer
	// coord 构造并启动协调器。
	coord := newStaleRecoveryCoordinator(t, now, store, acc, notifier, slog.New(slog.NewTextHandler(&logBuf, nil)))
	if !coord.Schedule("acc-1", "capped") {
		t.Fatal("调度应当成功")
	}
	coord.wg.Wait()
	// titles、bodies 读取捕获的提示。
	titles, bodies := notifier.snapshot()
	if len(titles) != 1 || !strings.Contains(titles[0], "超长断线") {
		t.Fatalf("截断时必须发送真实提示，实际 %+v", titles)
	}
	if !strings.Contains(bodies[0], "12 小时") || !strings.Contains(bodies[0], "未被扫描") {
		t.Fatalf("截断提示应说明回溯范围与未覆盖事实，实际 %q", bodies[0])
	}
	if store.lastStatus != db.RecoveryStatusPartial || store.lastReason != "discovery_window_capped" {
		t.Fatalf("截断时不得误报全成功，实际 status=%q reason=%q", store.lastStatus, store.lastReason)
	}
	if store.msgReconciledCount != 1 {
		t.Fatalf("窗口内范围已扫描完毕应推进进度，实际 %d", store.msgReconciledCount)
	}
	// logs 是摘要日志文本。
	logs := logBuf.String()
	// key 是截断场景必须出现的日志字段。
	for _, key := range []string{"message_status=partial", "message_reason=discovery_window_capped", "discovery_window_capped"} {
		if !strings.Contains(logs, key) {
			t.Fatalf("日志缺少字段 %q: %s", key, logs)
		}
	}
}

// TestRecoveryStaleRecheckedBeforeDispatch 验证拆分时仍在时效内、但提交前已越过时效起点的消息不提交回复，而是转入过期集合登记并提示。
func TestRecoveryStaleRecheckedBeforeDispatch(t *testing.T) {
	// now 是拆分阶段的固定时钟。
	now := time.Unix(1700000000, 0)
	// jumped 是提交阶段推进后的时钟，比 now 晚 2 小时，使拆分时可回复的消息在提交前已过期。
	jumped := now.Add(2 * time.Hour)
	// jump 非零时协调器时钟切换到 jumped，由历史拉取后置钩子触发。
	var jump atomic.Int64
	// store 预置 4 小时缺口。
	store := &fakeRecoveryStore{state: db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-4 * time.Hour).Unix()}}
	// notifier 捕获过期提示。
	notifier := &capturingRecoveryNotifier{}
	// acc 平台历史包含 1 条拆分时仅在 5 分钟前、提交时已越过 30 分钟时效的消息。
	acc := &genAwareRecoveryAccount{fakeRecoveryAccount: &fakeRecoveryAccount{
		ready: true,
		myID:  "seller-1",
		convBody: map[string]any{
			"userConvs": []any{
				buildTestConv("chat-j", "buyer-j", "item-j", "buyer-j", "m-j", now.Add(-5*time.Minute).UnixMilli()),
			},
		},
		historyByChat: map[string]map[string]any{
			"chat-j": {"userMessageModels": []any{buildHistoryMsg("m-j", "buyer-j", now.Add(-5*time.Minute).UnixMilli())}},
		},
	}}
	acc.onAfterHistory = func(string) { jump.Store(1) }
	// coord 使用可切换时钟：历史拉取后时钟跳到 jumped。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config:   RecoveryConfig{Enabled: true, MessageEnabled: true, MessageWindow: 30 * time.Minute, Cooldown: 0, SettleWait: 0},
		Store:    store,
		Notifier: notifier,
		Logger:   slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
		Now: func() time.Time {
			if jump.Load() != 0 {
				return jumped
			}
			return now
		},
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
	})
	// startErr 用于区分协调器启动失败与模拟时间推进后投递时效判断失败。
	if startErr := coord.Start(context.Background()); startErr != nil {
		t.Fatalf("启动协调器失败: %v", startErr)
	}
	t.Cleanup(func() { _ = coord.CloseContext(context.Background()) })
	if !coord.Schedule("acc-1", "recheck") {
		t.Fatal("调度应当成功")
	}
	coord.wg.Wait()
	if len(acc.backfilled) != 0 {
		t.Fatalf("提交前已越过时效的消息不得提交回复，实际 %+v", acc.backfilled)
	}
	if len(store.skippedKeys) != 1 || store.skippedKeys[0] != "m-j" {
		t.Fatalf("提交前过期的消息应转入过期集合登记，实际 %+v", store.skippedKeys)
	}
	if store.skipReasons["m-j"] != recoveryStaleSkipReason {
		t.Fatalf("提交前过期的登记原因应为 %q，实际 %q", recoveryStaleSkipReason, store.skipReasons["m-j"])
	}
	// titles 确认过期消息仍触发人工检查提示。
	titles, _ := notifier.snapshot()
	if len(titles) != 1 {
		t.Fatalf("提交前过期的消息应触发人工检查提示，实际 %d 条", len(titles))
	}
	if store.lastStatus != db.RecoveryStatusPartial || store.lastReason != "stale_messages_need_review" {
		t.Fatalf("提交前过期应以 partial/stale_messages_need_review 收口，实际 status=%q reason=%q", store.lastStatus, store.lastReason)
	}
}

// TestRecoveryOldMessagesNeverDisplaceNewerReplies 验证单会话尾部混有多条过期消息与一条新消息时，新消息仍被回复，过期消息不挤占投递。
func TestRecoveryOldMessagesNeverDisplaceNewerReplies(t *testing.T) {
	// now 是固定时钟。
	now := time.Unix(1700000000, 0)
	// store 预置 4 小时缺口。
	store := &fakeRecoveryStore{state: db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-4 * time.Hour).Unix()}}
	// acc 平台历史按最新在前排列：1 条新消息在顶部，其后是 4 条过期消息，合计恰达单批 5 条上限。
	acc := &fakeRecoveryAccount{
		ready: true,
		myID:  "seller-1",
		convBody: map[string]any{
			"userConvs": []any{
				buildTestConv("chat-p", "buyer-p", "item-p", "buyer-p", "m-p-new", now.Add(-1*time.Minute).UnixMilli()),
			},
		},
		historyByChat: map[string]map[string]any{
			"chat-p": {"userMessageModels": []any{
				buildHistoryMsg("m-p-new", "buyer-p", now.Add(-1*time.Minute).UnixMilli()),
				buildHistoryMsg("m-p-s1", "buyer-p", now.Add(-2*time.Hour).UnixMilli()),
				buildHistoryMsg("m-p-s2", "buyer-p", now.Add(-2*time.Hour-time.Minute).UnixMilli()),
				buildHistoryMsg("m-p-s3", "buyer-p", now.Add(-2*time.Hour-2*time.Minute).UnixMilli()),
				buildHistoryMsg("m-p-s4", "buyer-p", now.Add(-2*time.Hour-3*time.Minute).UnixMilli()),
			}},
		},
	}
	// coord 构造并启动协调器。
	coord := newStaleRecoveryCoordinator(t, now, store, acc, &capturingRecoveryNotifier{}, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	if !coord.Schedule("acc-1", "priority") {
		t.Fatal("调度应当成功")
	}
	coord.wg.Wait()
	if len(acc.backfilled) != 1 || acc.backfilled[0].MessageID != "m-p-new" {
		t.Fatalf("过期消息不得挤占新消息的回复，期望仅投递 m-p-new，实际 %+v", acc.backfilled)
	}
	if len(store.skippedKeys) != 4 {
		t.Fatalf("期望登记 4 条过期消息，实际 %+v", store.skippedKeys)
	}
	// key 是逐条核对登记原因的过期消息键。
	for _, key := range []string{"m-p-s1", "m-p-s2", "m-p-s3", "m-p-s4"} {
		if store.skipReasons[key] != recoveryStaleSkipReason {
			t.Fatalf("过期消息 %s 应登记为跳过，实际 %q", key, store.skipReasons[key])
		}
	}
}
