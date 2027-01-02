package adapter

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	domainchat "xianyu-go/internal/chat"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
)

// fakeRecoveryStore 是恢复协调器单元测试的内存进度与消息仓储桩。
type fakeRecoveryStore struct {
	// mu 保护下列记录字段。
	mu sync.Mutex
	// healthyCount 记录健康时间戳推进次数。
	healthyCount int
	// msgReconciledCount 记录消息对账推进次数。
	msgReconciledCount int
	// orderReconciledCount 记录订单对账推进次数。
	orderReconciledCount int
	// lastStatus、lastReason 保存最近恢复结果。
	lastStatus string
	lastReason string
	// localSessions 是阶段一返回的本地候选会话。
	localSessions []db.PendingReplySessionCandidate
	// localMessages 按会话 ID 返回倒序消息列表。
	localMessages map[string][]db.ChatMessage
	// statuses 保存账本状态映射。
	statuses map[string]string
	// statusErr 注入 GetMessageStatuses 查询错误。
	statusErr error
	// state 模拟持久化恢复进度，供 GetState 返回并在推进方法中单调更新，用于重启与缺口估算测试。
	state db.AccountRecoveryState
	// stateErr 注入 GetState 读取错误。
	stateErr error
	// skippedKeys 记录被 MarkMessagesSkipped 登记的消息键及原因。
	skippedKeys []string
	// skipReasons 按消息键保存登记时的跳过原因。
	skipReasons map[string]string
	// skipErr 注入 MarkMessagesSkipped 写入错误。
	skipErr error
}

// GetState 返回模拟的持久化恢复进度或注入的错误。
func (f *fakeRecoveryStore) GetState(context.Context, string) (db.AccountRecoveryState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state, f.stateErr
}

// MarkMessagesSkipped 记录被登记为 skipped 的消息键，并同步写入账本状态映射以模拟幂等。
func (f *fakeRecoveryStore) MarkMessagesSkipped(_ context.Context, _ string, messages []db.ReplyLedgerSkip, reason string, _ int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.skipErr != nil {
		return 0, f.skipErr
	}
	if f.statuses == nil {
		f.statuses = make(map[string]string)
	}
	if f.skipReasons == nil {
		f.skipReasons = make(map[string]string)
	}
	// msg 是当前待登记的消息元数据。
	for _, msg := range messages {
		f.skippedKeys = append(f.skippedKeys, msg.MessageKey)
		f.skipReasons[msg.MessageKey] = reason
		f.statuses[msg.MessageKey] = db.ReplyLedgerStatusSkipped
	}
	return len(messages), nil
}

// RecordWSHealthy 记录健康时间推进，并单调更新模拟进度。
func (f *fakeRecoveryStore) RecordWSHealthy(_ context.Context, _ string, healthyAtUnix int64) error {
	f.mu.Lock()
	f.healthyCount++
	if healthyAtUnix > f.state.LastWSHealthyAtUnix {
		f.state.LastWSHealthyAtUnix = healthyAtUnix
	}
	f.mu.Unlock()
	return nil
}

// RecordMessageReconciled 记录消息对账推进，并单调更新模拟进度。
func (f *fakeRecoveryStore) RecordMessageReconciled(_ context.Context, _ string, reconciledAtUnix, _ int64) error {
	f.mu.Lock()
	f.msgReconciledCount++
	if reconciledAtUnix > f.state.LastMessageReconciledAtUnix {
		f.state.LastMessageReconciledAtUnix = reconciledAtUnix
	}
	f.mu.Unlock()
	return nil
}

// RecordOrderReconciled 记录订单对账推进。
func (f *fakeRecoveryStore) RecordOrderReconciled(context.Context, string, int64, string) error {
	f.mu.Lock()
	f.orderReconciledCount++
	f.mu.Unlock()
	return nil
}

// RecordRecoveryOutcome 记录恢复状态与原因分类。
func (f *fakeRecoveryStore) RecordRecoveryOutcome(_ context.Context, _, status, reason string, _ int64) error {
	f.mu.Lock()
	f.lastStatus = status
	f.lastReason = reason
	f.mu.Unlock()
	return nil
}

// ListRecentSellerAutoSessions 返回预设本地候选会话。
func (f *fakeRecoveryStore) ListRecentSellerAutoSessions(context.Context, string, int64, int) ([]db.PendingReplySessionCandidate, error) {
	return f.localSessions, nil
}

// ListRecentSessionMessages 返回预设会话倒序消息。
func (f *fakeRecoveryStore) ListRecentSessionMessages(_ context.Context, _, chatID string, _ int) ([]db.ChatMessage, error) {
	return f.localMessages[chatID], nil
}

// GetMessageStatuses 返回预设账本状态映射或注入的错误。
func (f *fakeRecoveryStore) GetMessageStatuses(_ context.Context, _ string, keys []string) (map[string]string, error) {
	if f.statusErr != nil {
		return nil, f.statusErr
	}
	// out 保存命中的消息键状态。
	out := make(map[string]string, len(keys))
	// key 是当前查询的消息键。
	for _, key := range keys {
		// status、ok 查找预设的消息账本状态。
		if status, ok := f.statuses[key]; ok {
			out[key] = status
		}
	}
	return out, nil
}

// fakeRecoveryRoleReader 是会话角色与接管模式查询桩。
type fakeRecoveryRoleReader struct {
	// roles 以 chatID 为键返回持久化角色。
	roles map[string]db.ChatSession
	// errByChat 按会话 ID 注入查询错误。
	errByChat map[string]error
}

// SessionRole 按会话返回角色快照或注入的查询错误。
func (f fakeRecoveryRoleReader) SessionRole(_ context.Context, cookieID, chatID, itemID string) (db.ChatSession, error) {
	// err、ok 查找预设的角色查询错误。
	if err, ok := f.errByChat[chatID]; ok {
		return db.ChatSession{}, err
	}
	// role、ok 查找预设的会话角色快照。
	if role, ok := f.roles[chatID]; ok {
		return role, nil
	}
	return db.ChatSession{CookieID: cookieID, ChatID: chatID, ItemID: itemID, AccountRole: "unknown", AutoReplyMode: "auto"}, nil
}

// fakeRecoveryHistoryRecorder 是历史消息落库测试桩。
type fakeRecoveryHistoryRecorder struct {
	// err 注入落库错误。
	err error
}

// RecordHistoryPage 返回预设的历史消息落库错误。
func (f fakeRecoveryHistoryRecorder) RecordHistoryPage(context.Context, string, string, string, db.ChatSession, map[string]any) (domainchat.HistoryPage, error) {
	return domainchat.HistoryPage{}, f.err
}

// fakeRecoveryAccount 是模拟在线账号运行时实例的测试桩。
type fakeRecoveryAccount struct {
	// ready 控制 AutomationReady 返回值。
	ready bool
	// convBody、myID、convErr 控制 FetchChatConversations 返回值。
	convBody map[string]any
	myID     string
	convErr  error
	// historyByChat 控制每个会话的历史响应。
	historyByChat map[string]map[string]any
	// historyErrByChat 控制每个会话的历史错误。
	historyErrByChat map[string]error

	// mu 保护下列记录字段。
	mu sync.Mutex
	// historyCalls 记录 FetchChatHistory 调用的会话 ID 顺序。
	historyCalls []string
	// backfilled 记录提交到 HandleBackfillMessage 的消息。
	backfilled []engine.ChatMessage
}

// AutomationReady 返回模拟就绪状态。
func (f *fakeRecoveryAccount) AutomationReady() bool {
	return f.ready
}

// FetchChatConversations 返回模拟单页会话列表。
func (f *fakeRecoveryAccount) FetchChatConversations(context.Context, int64, int) (map[string]any, string, error) {
	return f.convBody, f.myID, f.convErr
}

// FetchChatHistory 记录会话 ID 并返回模拟历史。
func (f *fakeRecoveryAccount) FetchChatHistory(_ context.Context, chatID string, _ int64, _ int) (map[string]any, string, error) {
	f.mu.Lock()
	f.historyCalls = append(f.historyCalls, chatID)
	f.mu.Unlock()
	// err、ok 查找预设的历史拉取失败注入项。
	if err, ok := f.historyErrByChat[chatID]; ok {
		return nil, f.myID, err
	}
	return f.historyByChat[chatID], f.myID, nil
}

// HandleBackfillMessage 记录补偿投递的买家消息。
func (f *fakeRecoveryAccount) HandleBackfillMessage(_ context.Context, m engine.ChatMessage) (bool, error) {
	f.mu.Lock()
	f.backfilled = append(f.backfilled, m)
	f.mu.Unlock()
	return true, nil
}

// fakeRecoveryNotifier 捕获告警调用。
type fakeRecoveryNotifier struct {
	// count 记录告警次数。
	count atomic.Int32
}

// NotifyAccountAlert 累加告警次数。
func (f *fakeRecoveryNotifier) NotifyAccountAlert(string, string, string, string) {
	f.count.Add(1)
}

// encodeHistoryText 构造闲鱼历史接口使用的 base64 文本载荷。
func encodeHistoryText(text string) string {
	// raw 是序列化后的 JSON 字节。
	raw, _ := json.Marshal(map[string]any{"text": map[string]any{"text": text}})
	return base64.StdEncoding.EncodeToString(raw)
}

// TestRecoveryCoordinatorFiltersAndBackfillsChronologically 验证过滤规则、连续买家消息升序补投、订单唤醒和脱敏日志。
func TestRecoveryCoordinatorFiltersAndBackfillsChronologically(t *testing.T) {
	// now 固定测试时钟。
	now := time.Unix(1700000000, 0)
	// secretText 是严禁出现在日志中的敏感消息正文。
	secretText := "秘密消息正文-DO-NOT-LOG"
	// store 预置一条已终态消息和一条本地待补投连续买家消息。
	store := &fakeRecoveryStore{
		statuses: map[string]string{
			"msg-done": db.ReplyLedgerStatusSent,
		},
	}
	// roles 标记 manual 和 buyer 两类必须跳过的会话。
	roles := fakeRecoveryRoleReader{
		roles: map[string]db.ChatSession{
			"chat-manual": {AccountRole: "seller", AutoReplyMode: "manual"},
			"chat-buyer":  {AccountRole: "buyer", AutoReplyMode: "auto"},
		},
	}
	// acc 返回 5 条会话：仅 chat-target 满足补拉条件。
	acc := &fakeRecoveryAccount{
		ready: true,
		myID:  "seller-1",
		convBody: map[string]any{
			"userConvs": []any{
				buildTestConv("chat-manual", "buyer-1", "item-1", "buyer-1", "m1", now.Add(-2*time.Minute).UnixMilli()),
				buildTestConv("chat-buyer", "buyer-2", "item-2", "buyer-2", "m2", now.Add(-2*time.Minute).UnixMilli()),
				buildTestConv("chat-old", "buyer-3", "item-3", "buyer-3", "m3", now.Add(-45*time.Minute).UnixMilli()),
				buildTestConv("chat-out", "buyer-4", "item-4", "seller-1", "m4", now.Add(-2*time.Minute).UnixMilli()),
				buildTestConv("chat-done", "buyer-5", "item-5", "buyer-5", "msg-done", now.Add(-2*time.Minute).UnixMilli()),
				buildTestConv("chat-target", "buyer-6", "item-6", "buyer-6", "m-new", now.Add(-2*time.Minute).UnixMilli()),
			},
		},
		historyByChat: map[string]map[string]any{
			"chat-target": {
				"userMessageModels": []any{
					map[string]any{
						"message": map[string]any{
							"messageId": "m-new",
							"createAt":  now.Add(-2 * time.Minute).UnixMilli(),
							"extension": map[string]any{"senderUserId": "buyer-6@goofish"},
							"content":   map[string]any{"custom": map[string]any{"data": encodeHistoryText(secretText + "-2")}},
						},
					},
					map[string]any{
						"message": map[string]any{
							"messageId": "m-old",
							"createAt":  now.Add(-3 * time.Minute).UnixMilli(),
							"extension": map[string]any{"senderUserId": "buyer-6@goofish"},
							"content":   map[string]any{"custom": map[string]any{"data": encodeHistoryText(secretText + "-1")}},
						},
					},
					map[string]any{
						"message": map[string]any{
							"messageId": "m-seller",
							"createAt":  now.Add(-4 * time.Minute).UnixMilli(),
							"extension": map[string]any{"senderUserId": "seller-1@goofish"},
							"content":   map[string]any{"custom": map[string]any{"data": encodeHistoryText("在的")}},
						},
					},
				},
			},
		},
	}
	// logBuf 捕获结构化日志用于脱敏断言。
	var logBuf bytes.Buffer
	// logger 输出文本日志到缓冲。
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	// orderSynced、waked 记录单页订单同步和调度唤醒是否执行。
	var orderSynced, waked atomic.Bool
	// coord 构造无静默等待的协调器。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:        true,
			MessageEnabled: true,
			OrderEnabled:   true,
			MessageWindow:  30 * time.Minute,
			OrderWindow:    24 * time.Hour,
			Cooldown:       2 * time.Minute,
			SettleWait:     0,
		},
		Store:  store,
		Roles:  roles,
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
		SyncOrdersFirstPage: func(context.Context, string) error {
			orderSynced.Store(true)
			return nil
		},
		WakeAutomation: func() { waked.Store(true) },
		Logger:         logger,
		Now:            func() time.Time { return now },
	})
	// ctx 控制生命周期。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_ = coord.Start(ctx)
	if !coord.Schedule("acc-1", "test") {
		t.Fatal("首次调度应当成功")
	}
	// 冷却期内再次触发必须被拦截。
	if coord.Schedule("acc-1", "test-dup") {
		t.Fatal("冷却期内重复调度必须被跳过")
	}
	coord.wg.Wait()
	_ = coord.CloseContext(context.Background())

	if len(acc.historyCalls) != 1 || acc.historyCalls[0] != "chat-target" {
		t.Fatalf("期望仅拉取 chat-target 历史，实际调用 %+v", acc.historyCalls)
	}
	if len(acc.backfilled) != 2 || acc.backfilled[0].MessageID != "m-old" || acc.backfilled[1].MessageID != "m-new" {
		t.Fatalf("期望按时间升序补投 m-old -> m-new，实际 %+v", acc.backfilled)
	}
	if !orderSynced.Load() || !waked.Load() {
		t.Fatalf("期望单页订单同步并唤醒调度器: orderSynced=%v waked=%v", orderSynced.Load(), waked.Load())
	}
	if strings.Contains(logBuf.String(), secretText) {
		t.Fatalf("脱敏日志不得包含消息正文: %s", logBuf.String())
	}
}

// TestRecoveryCoordinatorStopsOnRiskError 验证命中风控后立即中止历史拉取与订单同步并发送告警。
func TestRecoveryCoordinatorStopsOnRiskError(t *testing.T) {
	// now 固定测试时钟。
	now := time.Unix(1700000000, 0)
	// store 记录恢复状态。
	store := &fakeRecoveryStore{}
	// notifier 统计告警。
	notifier := &fakeRecoveryNotifier{}
	// acc 在会话列表接口直接返回风控错误。
	acc := &fakeRecoveryAccount{
		ready:   true,
		myID:    "seller-1",
		convErr: errors.New("RGV587_ERROR::哎哟喂,被挤爆啦"),
	}
	// orderCalled 确认遇风控后不再执行订单同步。
	var orderCalled atomic.Bool
	// coord 构造协调器。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:        true,
			MessageEnabled: true,
			OrderEnabled:   true,
			MessageWindow:  30 * time.Minute,
			Cooldown:       0,
			SettleWait:     0,
		},
		Store:  store,
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
		SyncOrdersFirstPage: func(context.Context, string) error {
			orderCalled.Store(true)
			return nil
		},
		Notifier: notifier,
		Now:      func() time.Time { return now },
	})
	_ = coord.Start(context.Background())
	coord.Schedule("acc-1", "risk_test")
	coord.wg.Wait()
	_ = coord.CloseContext(context.Background())

	if orderCalled.Load() {
		t.Fatal("消息补偿命中风控后不得继续调用订单同步")
	}
	if store.lastStatus != db.RecoveryStatusRiskPaused {
		t.Fatalf("期望写入 risk_paused 状态，实际 %q", store.lastStatus)
	}
	if notifier.count.Load() != 1 {
		t.Fatalf("期望发送 1 次告警，实际 %d", notifier.count.Load())
	}
}

// TestRecoveryCoordinatorErrorBranches 验证角色查询失败跳过、历史落库失败告警不阻断、账本查询失败兜底投递。
func TestRecoveryCoordinatorErrorBranches(t *testing.T) {
	// now 固定测试时钟。
	now := time.Unix(1700000000, 0)
	// store 注入账本查询错误以验证下游兜底分支。
	store := &fakeRecoveryStore{
		statusErr: errors.New("ledger read failed"),
	}
	// roles 对 chat-role-err 注入数据库读取错误。
	roles := fakeRecoveryRoleReader{
		errByChat: map[string]error{
			"chat-role-err": errors.New("role db failed"),
		},
	}
	// acc 提供两条会话：role 异常会话必须跳过，正常会话继续补拉并在历史写入与账本查询出错时继续投递。
	acc := &fakeRecoveryAccount{
		ready: true,
		myID:  "seller-1",
		convBody: map[string]any{
			"userConvs": []any{
				buildTestConv("chat-role-err", "buyer-1", "item-1", "buyer-1", "m1", now.Add(-2*time.Minute).UnixMilli()),
				buildTestConv("chat-ok", "buyer-2", "item-2", "buyer-2", "m2", now.Add(-2*time.Minute).UnixMilli()),
			},
		},
		historyByChat: map[string]map[string]any{
			"chat-ok": {
				"userMessageModels": []any{
					map[string]any{
						"message": map[string]any{
							"messageId": "m2",
							"createAt":  now.Add(-2 * time.Minute).UnixMilli(),
							"extension": map[string]any{"senderUserId": "buyer-2@goofish"},
							"content":   map[string]any{"custom": map[string]any{"data": encodeHistoryText("在吗")}},
						},
					},
				},
			},
		},
	}
	// logBuf 捕获告警与跳过统计日志。
	var logBuf bytes.Buffer
	// logger 输出文本日志到内存缓冲。
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	// coord 构造无静默等待并注入历史落库错误的协调器。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:        true,
			MessageEnabled: true,
			OrderEnabled:   false,
			MessageWindow:  30 * time.Minute,
			Cooldown:       0,
			SettleWait:     0,
		},
		Store:   store,
		Roles:   roles,
		History: fakeRecoveryHistoryRecorder{err: errors.New("history insert failed")},
		Lookup:  func(string) (RecoveryAccountInstance, bool) { return acc, true },
		Logger:  logger,
		Now:     func() time.Time { return now },
	})
	_ = coord.Start(context.Background())
	coord.Schedule("acc-1", "err_branch_test")
	coord.wg.Wait()
	_ = coord.CloseContext(context.Background())

	if len(acc.historyCalls) != 1 || acc.historyCalls[0] != "chat-ok" {
		t.Fatalf("期望 role 查询失败的会话被跳过且仅拉取 chat-ok，实际 %+v", acc.historyCalls)
	}
	if len(acc.backfilled) != 1 || acc.backfilled[0].MessageID != "m2" {
		t.Fatalf("期望历史落库与账本查询失败后仍继续兜底投递 m2，实际 %+v", acc.backfilled)
	}
	// logs 保存完整日志文本用于断言告警与 skip 分类。
	logs := logBuf.String()
	// key 为必须出现的错误分类标识。
	for _, key := range []string{"role_lookup_error", "history_record_error", "ledger_lookup_error"} {
		if !strings.Contains(logs, key) {
			t.Fatalf("日志缺少预期分类 %q: %s", key, logs)
		}
	}
}

// genAwareRecoveryAccount 扩展 fakeRecoveryAccount，提供连接代次与调用钩子以模拟断线交接和故障注入。
type genAwareRecoveryAccount struct {
	// fakeRecoveryAccount 复用基础模拟字段与记录。
	*fakeRecoveryAccount
	// gen 原子保存当前连接代次。
	gen atomic.Uint64
	// convCalls 记录会话列表拉取次数。
	convCalls atomic.Int32
	// onFetchConv 是可选的会话列表拦截钩子。
	onFetchConv func(ctx context.Context, call int32) (map[string]any, string, error)
	// onAfterHistory 是可选的历史拉取后置钩子，用于模拟运行期间连接代次变化。
	onAfterHistory func(chatID string)
}

// ConnectionGeneration 返回当前连接代次。
func (g *genAwareRecoveryAccount) ConnectionGeneration() uint64 {
	return g.gen.Load()
}

// FetchChatConversations 触发可选钩子后返回会话列表。
func (g *genAwareRecoveryAccount) FetchChatConversations(ctx context.Context, cursor int64, limit int) (map[string]any, string, error) {
	// call 记录本次调用序号。
	call := g.convCalls.Add(1)
	if g.onFetchConv != nil {
		return g.onFetchConv(ctx, call)
	}
	return g.fakeRecoveryAccount.FetchChatConversations(ctx, cursor, limit)
}

// FetchChatHistory 在返回历史后触发可选钩子，便于模拟拉取完成瞬间的连接代次切换。
func (g *genAwareRecoveryAccount) FetchChatHistory(ctx context.Context, chatID string, cursor int64, limit int) (map[string]any, string, error) {
	// body、myID、err 保存基础模拟返回的历史结果。
	body, myID, err := g.fakeRecoveryAccount.FetchChatHistory(ctx, chatID, cursor, limit)
	if g.onAfterHistory != nil {
		g.onAfterHistory(chatID)
	}
	return body, myID, err
}

// waitForCondition 在给定超时内轮询等待谓词成立。
func waitForCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	// deadline 是等待上限时刻。
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待超时: %s", desc)
}

// TestRecoveryCooldownCoalesces17ReconnectsWithoutExtendingDue 验证冷却期内 17 次重连合并为 1 次延迟补扫且不顺延原定到期时间。
func TestRecoveryCooldownCoalesces17ReconnectsWithoutExtendingDue(t *testing.T) {
	// acc 提供稳定在线账号实例。
	acc := &genAwareRecoveryAccount{
		fakeRecoveryAccount: &fakeRecoveryAccount{
			ready:    true,
			myID:     "seller-1",
			convBody: map[string]any{"userConvs": []any{}},
		},
	}
	acc.gen.Store(1)
	// coord 使用较短冷却（120ms）以便真实定时器迅速触发。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:        true,
			MessageEnabled: true,
			OrderEnabled:   false,
			MessageWindow:  30 * time.Minute,
			Cooldown:       120 * time.Millisecond,
			SettleWait:     0,
		},
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
	})
	_ = coord.Start(context.Background())
	defer func() { _ = coord.CloseContext(context.Background()) }()

	// 首次调度立即执行并进入冷却期。
	if !coord.Schedule("acc-1", "initial") {
		t.Fatal("首次调度应当立即运行")
	}
	waitForCondition(t, time.Second, "首次恢复完成", func() bool {
		return acc.convCalls.Load() == 1
	})
	waitForCondition(t, time.Second, "首个任务释放槽位", func() bool {
		coord.mu.Lock()
		defer coord.mu.Unlock()
		return !coord.slots["acc-1"].running
	})

	// 记录第 1 次冷却内触发登记的到期时间，后续 16 次重连严禁顺延。
	coord.Schedule("acc-1", "reconnect-1")
	coord.mu.Lock()
	// initialDue 保存首个延迟定时器的到期时刻。
	initialDue := coord.slots["acc-1"].timerDueAt
	coord.mu.Unlock()
	if initialDue.IsZero() {
		t.Fatal("冷却期内首次重连应登记延迟补扫定时器")
	}
	// i 模拟剩余 16 次连续抖动重连。
	for i := 2; i <= 17; i++ {
		acc.gen.Store(uint64(i))
		coord.Schedule("acc-1", fmt.Sprintf("reconnect-%d", i))
		time.Sleep(2 * time.Millisecond)
	}
	coord.mu.Lock()
	// afterDue 读取风暴重连后的定时器到期时刻。
	afterDue := coord.slots["acc-1"].timerDueAt
	coord.mu.Unlock()
	if !afterDue.Equal(initialDue) {
		t.Fatalf("风暴重连不得顺延原定到期时间: initial=%v after=%v", initialDue, afterDue)
	}

	// 到期后应当仅合并补扫 1 次（总计 2 次）。
	waitForCondition(t, time.Second, "冷却到期合并补扫完成", func() bool {
		return acc.convCalls.Load() == 2
	})
	time.Sleep(180 * time.Millisecond)
	// got 读取冷却合并补扫后的总会话列表调用次数。
	if got := acc.convCalls.Load(); got != 2 {
		t.Fatalf("期望 17 次重连仅合并补扫 1 次（总计 2 次），实际 %d", got)
	}
}

// TestRecoveryInterruptHandoffToNewGenerationAndRecordsPartial 验证运行中途断线不记 ok 且新代次就绪后立即承接。
func TestRecoveryInterruptHandoffToNewGenerationAndRecordsPartial(t *testing.T) {
	// store 记录恢复状态。
	store := &fakeRecoveryStore{}
	// inFetch 标记首轮调用已进入拉会话阶段。
	inFetch := make(chan struct{}, 1)
	// releaseFetch 放行首轮被代次替换的调用。
	releaseFetch := make(chan struct{})
	// acc 模拟首轮拉取期间发生新连接重连。
	acc := &genAwareRecoveryAccount{
		fakeRecoveryAccount: &fakeRecoveryAccount{ready: true, myID: "seller-1"},
	}
	acc.gen.Store(1)
	acc.onFetchConv = func(_ context.Context, call int32) (map[string]any, string, error) {
		if call == 1 {
			inFetch <- struct{}{}
			<-releaseFetch
			return map[string]any{"userConvs": []any{}}, "seller-1", nil
		}
		return map[string]any{"userConvs": []any{}}, "seller-1", nil
	}
	// coord 配置较长常规冷却，验证新代次承接会跳过长冷却。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:        true,
			MessageEnabled: true,
			OrderEnabled:   false,
			MessageWindow:  30 * time.Minute,
			Cooldown:       time.Minute,
			SettleWait:     0,
		},
		Store:  store,
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
	})
	_ = coord.Start(context.Background())
	defer func() { _ = coord.CloseContext(context.Background()) }()

	if !coord.Schedule("acc-1", "gen-1") {
		t.Fatal("首轮调度应启动")
	}
	<-inFetch
	// 模拟新连接（代次 2）上线并触发 Schedule。
	acc.gen.Store(2)
	coord.Schedule("acc-1", "gen-2")
	close(releaseFetch)

	// 旧代次被丢弃后新代次必须立即接管并完成第 2 次会话拉取。
	waitForCondition(t, time.Second, "新连接代次承接完成", func() bool {
		return acc.convCalls.Load() == 2
	})
	coord.wg.Wait()
	store.mu.Lock()
	// finalStatus 保存新连接代次收口写入的最终状态。
	finalStatus := store.lastStatus
	// msgCount 保存消息对账成功写入次数。
	msgCount := store.msgReconciledCount
	store.mu.Unlock()
	if finalStatus != db.RecoveryStatusOK || msgCount != 1 {
		t.Fatalf("期望仅新代次写入 1 次 ok，实际 status=%s msgCount=%d", finalStatus, msgCount)
	}
}

// TestRecoveryStaleGenerationDoesNotOverwriteNewState 验证旧代次延迟返回不会覆写新代次数据库状态与槽位。
func TestRecoveryStaleGenerationDoesNotOverwriteNewState(t *testing.T) {
	// store 记录每次状态写入。
	store := &fakeRecoveryStore{}
	// acc 提供可切换代次的实例。
	acc := &genAwareRecoveryAccount{
		fakeRecoveryAccount: &fakeRecoveryAccount{ready: true, myID: "seller-1"},
	}
	acc.gen.Store(2)
	// coord 构造协调器。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:        true,
			MessageEnabled: true,
			OrderEnabled:   false,
			Cooldown:       time.Minute,
			SettleWait:     0,
		},
		Store:  store,
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
	})
	_ = coord.Start(context.Background())
	defer func() { _ = coord.CloseContext(context.Background()) }()

	coord.mu.Lock()
	// slot 预置最新代次 2 与已收口状态。
	slot := coord.getOrCreateSlotLocked("acc-1")
	slot.maxRunGen = 2
	slot.messages.dirty = false
	coord.mu.Unlock()

	// 模拟旧代次（runGen=1）延迟返回 partial 失败。
	coord.applyRunOutcome("acc-1", 1, true, domainOutcome{executed: true, status: db.RecoveryStatusPartial, reason: "conn_lost_during_history", interrupted: true}, domainOutcome{})
	if !coord.isStaleGeneration("acc-1", 1) {
		t.Fatal("代次 1 应当被判定为过期")
	}
	if coord.isStaleGeneration("acc-1", 2) {
		t.Fatal("代次 2 不得被判定为过期")
	}
	// 运行 runAccountOnce 若发现代次落后，不得写入健康时间戳或状态表。
	acc.gen.Store(1)
	coord.runAccountOnce(context.Background(), "acc-1", "stale-check", true, false)
	store.mu.Lock()
	// healthy 读取是否被旧代次误推进健康时间戳。
	healthy := store.healthyCount
	// lastStatus 读取是否被旧代次误覆写最终恢复状态。
	lastStatus := store.lastStatus
	store.mu.Unlock()
	if healthy != 0 || lastStatus != "" {
		t.Fatalf("旧代次不得写入健康时间或恢复状态: healthy=%d lastStatus=%q", healthy, lastStatus)
	}
}

// TestRecoveryIndependentDomainRetryOnlyRunsFailedOrders 验证消息成功订单临时失败时退避重试仅跑订单域。
func TestRecoveryIndependentDomainRetryOnlyRunsFailedOrders(t *testing.T) {
	// acc 提供稳定成功的消息会话列表。
	acc := &genAwareRecoveryAccount{
		fakeRecoveryAccount: &fakeRecoveryAccount{
			ready:    true,
			myID:     "seller-1",
			convBody: map[string]any{"userConvs": []any{}},
		},
	}
	// orderCalls 统计订单同步调用次数。
	var orderCalls atomic.Int32
	// coord 配置 30ms 快速退避与 5s 常规冷却。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:             true,
			MessageEnabled:      true,
			OrderEnabled:        true,
			MessageWindow:       30 * time.Minute,
			Cooldown:            5 * time.Second,
			SettleWait:          0,
			MaxTransientRetries: 2,
			RetryBackoff:        30 * time.Millisecond,
		},
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
		SyncOrdersFirstPage: func(context.Context, string) error {
			if orderCalls.Add(1) == 1 {
				return errors.New("temporary network timeout")
			}
			return nil
		},
	})
	_ = coord.Start(context.Background())
	defer func() { _ = coord.CloseContext(context.Background()) }()

	coord.Schedule("acc-1", "split-retry")
	waitForCondition(t, time.Second, "订单域独立退避重试成功", func() bool {
		return orderCalls.Load() == 2
	})
	// got 读取订单重试期间消息域的总调用次数。
	if got := acc.convCalls.Load(); got != 1 {
		t.Fatalf("期望消息域仅运行 1 次而不随订单重试，实际 %d", got)
	}
}

// TestRecoveryTransientRetriesBoundedAndReconnectPreservesCount 验证临时故障最多自动重试 2 次且重连不重置计数。
func TestRecoveryTransientRetriesBoundedAndReconnectPreservesCount(t *testing.T) {
	// acc 始终返回临时会话列表失败。
	acc := &genAwareRecoveryAccount{
		fakeRecoveryAccount: &fakeRecoveryAccount{
			ready:   true,
			myID:    "seller-1",
			convErr: errors.New("temporary ws timeout"),
		},
	}
	acc.gen.Store(1)
	// coord 配置极短退避和较长冷却以区分自动重试与重连上限。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:             true,
			MessageEnabled:      true,
			OrderEnabled:        false,
			Cooldown:            5 * time.Second,
			SettleWait:          0,
			MaxTransientRetries: 2,
			RetryBackoff:        20 * time.Millisecond,
		},
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
	})
	_ = coord.Start(context.Background())
	defer func() { _ = coord.CloseContext(context.Background()) }()

	coord.Schedule("acc-1", "initial")
	// 首次 + 最多 2 次自动退避重试 = 3 次。
	waitForCondition(t, time.Second, "完成首次加 2 次退避重试", func() bool {
		return acc.convCalls.Load() == 3
	})
	// 重连不得重置 retriesUsed 或立刻绕过冷却再试。
	acc.gen.Store(2)
	coord.Schedule("acc-1", "reconnect-after-exhausted")
	time.Sleep(150 * time.Millisecond)
	// got 读取重连后的累计会话列表尝试次数。
	if got := acc.convCalls.Load(); got != 3 {
		t.Fatalf("期望重连后不超出有界重试上限（共 3 次），实际 %d", got)
	}
}

// TestRecoveryRiskAndAuthPauseBlockAutoReplayAcrossBothDomains 验证风控和登录失效暂停双域且 0 自动定时重放。
func TestRecoveryRiskAndAuthPauseBlockAutoReplayAcrossBothDomains(t *testing.T) {
	// cases 覆盖风控与登录失效两类不可自动重试的错误。
	cases := []struct {
		// name 描述当前场景。
		name string
		// err 为平台注入错误。
		err error
		// wantStatus 为期望落库状态。
		wantStatus string
	}{
		{name: "risk_paused", err: errors.New("RGV587_ERROR::risk"), wantStatus: db.RecoveryStatusRiskPaused},
		{name: "auth_expired", err: errors.New("FAIL_SYS_SESSION_EXPIRED::expired"), wantStatus: db.RecoveryStatusAuthExpired},
	}
	// tc 逐一校验零自动重放与双域同步暂停。
	for _, tc := range cases {
		// store 捕获状态写入。
		store := &fakeRecoveryStore{}
		// acc 注入目标错误。
		acc := &genAwareRecoveryAccount{
			fakeRecoveryAccount: &fakeRecoveryAccount{ready: true, myID: "seller-1", convErr: tc.err},
		}
		// orderCalls 确认订单域绝不被执行。
		var orderCalls atomic.Int32
		// coord 构造协调器。
		coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
			Config: RecoveryConfig{
				Enabled:             true,
				MessageEnabled:      true,
				OrderEnabled:        true,
				Cooldown:            200 * time.Millisecond,
				SettleWait:          0,
				MaxTransientRetries: 2,
				RetryBackoff:        10 * time.Millisecond,
			},
			Store:  store,
			Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
			SyncOrdersFirstPage: func(context.Context, string) error {
				orderCalls.Add(1)
				return nil
			},
		})
		_ = coord.Start(context.Background())
		coord.Schedule("acc-1", tc.name)
		coord.wg.Wait()
		// 冷却期内再次触发 Schedule 必须被阻断且不重放。
		coord.Schedule("acc-1", "retry-in-cooldown")
		time.Sleep(80 * time.Millisecond)
		_ = coord.CloseContext(context.Background())

		if acc.convCalls.Load() != 1 || orderCalls.Load() != 0 {
			t.Fatalf("%s: 期望消息调用 1 次且订单调用 0 次，实际 msg=%d order=%d", tc.name, acc.convCalls.Load(), orderCalls.Load())
		}
		if store.lastStatus != tc.wantStatus {
			t.Fatalf("%s: 期望状态 %q，实际 %q", tc.name, tc.wantStatus, store.lastStatus)
		}
	}
}

// TestRecoveryNotReadySkipsHealthyAndAvoidsPollingTimer 验证账号未就绪不更新健康时间且不挂轮询定时器。
func TestRecoveryNotReadySkipsHealthyAndAvoidsPollingTimer(t *testing.T) {
	// store 跟踪健康时间写入。
	store := &fakeRecoveryStore{}
	// acc 始终未就绪。
	acc := &fakeRecoveryAccount{ready: false, myID: "seller-1"}
	// coord 构造协调器。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:        true,
			MessageEnabled: true,
			OrderEnabled:   true,
			Cooldown:       time.Minute,
			SettleWait:     0,
		},
		Store:  store,
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
	})
	_ = coord.Start(context.Background())
	defer func() { _ = coord.CloseContext(context.Background()) }()

	coord.Schedule("acc-1", "not-ready")
	coord.wg.Wait()
	coord.mu.Lock()
	// slot 取出当前账号槽位快照。
	slot := coord.slots["acc-1"]
	// scheduled 标记是否意外挂起了延迟轮询定时器。
	scheduled := slot != nil && slot.timerScheduled
	coord.mu.Unlock()
	if store.healthyCount != 0 {
		t.Fatalf("账号未就绪时不得推进 RecordWSHealthy，实际 %d", store.healthyCount)
	}
	if scheduled {
		t.Fatal("账号未就绪时不得挂载周期性轮询定时器")
	}
}

// TestRecoveryFollowUpAndSameMillisecondDifferentIDNotMissed 验证同会话新追问及同毫秒不同 ID 都会拉取历史不漏补。
func TestRecoveryFollowUpAndSameMillisecondDifferentIDNotMissed(t *testing.T) {
	// now 固定当前测试基准时刻。
	now := time.Unix(1700000000, 0)
	// nowMs 为当前基准时刻对应的 Unix 毫秒时间戳。
	nowMs := now.UnixMilli()
	// store 预置两条本地已知会话：chat-follow 有旧消息，chat-same-ms 与平台同毫秒但 ID 不同。
	store := &fakeRecoveryStore{
		localSessions: []db.PendingReplySessionCandidate{
			{ChatID: "chat-follow", ItemID: "item-1"},
			{ChatID: "chat-same-ms", ItemID: "item-2"},
		},
		localMessages: map[string][]db.ChatMessage{
			"chat-follow":  {{MessageKey: "m-old", Direction: "outgoing", SentAt: nowMs - 60_000}},
			"chat-same-ms": {{MessageKey: "m-same-a", Direction: "outgoing", SentAt: nowMs - 5_000}},
		},
	}
	// acc 在平台上分别返回更新追问 m-follow 和同毫秒不同 ID 的 m-same-b。
	acc := &fakeRecoveryAccount{
		ready: true,
		myID:  "seller-1",
		convBody: map[string]any{
			"userConvs": []any{
				buildTestConv("chat-follow", "buyer-1", "item-1", "buyer-1", "m-follow", nowMs-1_000),
				buildTestConv("chat-same-ms", "buyer-2", "item-2", "buyer-2", "m-same-b", nowMs-5_000),
			},
		},
		historyByChat: map[string]map[string]any{
			"chat-follow": {
				"userMessageModels": []any{
					map[string]any{"message": map[string]any{"messageId": "m-follow", "createAt": nowMs - 1_000, "extension": map[string]any{"senderUserId": "buyer-1@goofish"}, "content": map[string]any{"custom": map[string]any{"data": encodeHistoryText("追问")}}}},
				},
			},
			"chat-same-ms": {
				"userMessageModels": []any{
					map[string]any{"message": map[string]any{"messageId": "m-same-b", "createAt": nowMs - 5_000, "extension": map[string]any{"senderUserId": "buyer-2@goofish"}, "content": map[string]any{"custom": map[string]any{"data": encodeHistoryText("同毫秒追问")}}}},
				},
			},
		},
	}
	// coord 构造协调器。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:        true,
			MessageEnabled: true,
			MessageWindow:  30 * time.Minute,
			Cooldown:       0,
			SettleWait:     0,
		},
		Store:  store,
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
		Now:    func() time.Time { return now },
	})
	_ = coord.Start(context.Background())
	coord.Schedule("acc-1", "followup")
	coord.wg.Wait()
	_ = coord.CloseContext(context.Background())

	if len(acc.historyCalls) != 2 {
		t.Fatalf("期望两条会话均补拉历史，实际 %+v", acc.historyCalls)
	}
	if len(acc.backfilled) != 2 {
		t.Fatalf("期望两条追问消息均补投，实际 %+v", acc.backfilled)
	}
}

// TestRecoveryPlatformNewerOutgoingSupersedesLocalPendingBatch 验证平台出现更新己方回复时撤回旧本地待回复批次。
func TestRecoveryPlatformNewerOutgoingSupersedesLocalPendingBatch(t *testing.T) {
	// now 固定测试时钟。
	now := time.Unix(1700000000, 0)
	// nowMs 保存测试时钟对应的毫秒时间戳。
	nowMs := now.UnixMilli()
	// store 预置一条本地尚未回复的买家消息。
	store := &fakeRecoveryStore{
		localSessions: []db.PendingReplySessionCandidate{{ChatID: "chat-app-replied", ItemID: "item-1"}},
		localMessages: map[string][]db.ChatMessage{
			"chat-app-replied": {{MessageKey: "m-buyer-old", Direction: "incoming", SentAt: nowMs - 60_000, Content: "在吗"}},
		},
	}
	// acc 在平台上显示卖家已在手机端发出更新消息。
	acc := &fakeRecoveryAccount{
		ready: true,
		myID:  "seller-1",
		convBody: map[string]any{
			"userConvs": []any{
				buildTestConv("chat-app-replied", "buyer-1", "item-1", "seller-1", "m-seller-app", nowMs-10_000),
			},
		},
	}
	// logBuf 记录跳过原因。
	var logBuf bytes.Buffer
	// coord 构造协调器。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:        true,
			MessageEnabled: true,
			MessageWindow:  30 * time.Minute,
			SettleWait:     0,
		},
		Store:  store,
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
		Logger: slog.New(slog.NewTextHandler(&logBuf, nil)),
		Now:    func() time.Time { return now },
	})
	_ = coord.Start(context.Background())
	coord.Schedule("acc-1", "superseded")
	coord.wg.Wait()
	_ = coord.CloseContext(context.Background())

	if len(acc.backfilled) != 0 {
		t.Fatalf("平台已有更新己方回复时不得抢先投递旧本地批次，实际 %+v", acc.backfilled)
	}
	if len(acc.historyCalls) != 0 {
		t.Fatalf("期望直接撤回旧本地批次而不浪费历史请求，实际 %+v", acc.historyCalls)
	}
	if !strings.Contains(logBuf.String(), "superseded_by_platform_outgoing") {
		t.Fatalf("日志应记录 superseded_by_platform_outgoing: %s", logBuf.String())
	}
}

// TestRecoveryConvListFailureDoesNotDispatchUnverifiedLocalBatch 验证平台摘要失败时不抢先投递未核实的本地批次。
func TestRecoveryConvListFailureDoesNotDispatchUnverifiedLocalBatch(t *testing.T) {
	// now 固定测试时钟。
	now := time.Unix(1700000000, 0)
	// nowMs 保存测试时钟对应的毫秒时间戳。
	nowMs := now.UnixMilli()
	// store 预置一条本地待回复消息。
	store := &fakeRecoveryStore{
		localSessions: []db.PendingReplySessionCandidate{{ChatID: "chat-local", ItemID: "item-1"}},
		localMessages: map[string][]db.ChatMessage{
			"chat-local": {{MessageKey: "m-local", Direction: "incoming", SentAt: nowMs - 30_000, Content: "有人吗"}},
		},
	}
	// acc 的会话列表接口直接报错。
	acc := &genAwareRecoveryAccount{
		fakeRecoveryAccount: &fakeRecoveryAccount{
			ready:   true,
			myID:    "seller-1",
			convErr: errors.New("conv list failed"),
		},
	}
	// coord 构造协调器。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:             true,
			MessageEnabled:      true,
			MessageWindow:       30 * time.Minute,
			SettleWait:          0,
			MaxTransientRetries: 0,
			Cooldown:            time.Minute,
		},
		Store:  store,
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
		Now:    func() time.Time { return now },
	})
	_ = coord.Start(context.Background())
	coord.Schedule("acc-1", "conv-fail")
	waitForCondition(t, time.Second, "会话列表失败调用完成", func() bool {
		return acc.convCalls.Load() == 1
	})
	// 立即关闭以取消协调器挂起的默认退避定时器，避免固定测试时钟重挂定时器。
	_ = coord.CloseContext(context.Background())

	if len(acc.backfilled) != 0 {
		t.Fatalf("平台摘要失败时不得抢先投递未经核实的本地批次，实际 %+v", acc.backfilled)
	}
}

// TestRecoveryHistoryLimitCountsOnlyFetchedSessionsAndMarksPartial 验证历史上限仅计入实际补拉的会话并在超限时标 partial。
func TestRecoveryHistoryLimitCountsOnlyFetchedSessionsAndMarksPartial(t *testing.T) {
	// now 固定测试时钟。
	now := time.Unix(1700000000, 0)
	// nowMs 保存测试时钟对应的毫秒时间戳。
	nowMs := now.UnixMilli()
	// store 记录最终恢复状态。
	store := &fakeRecoveryStore{}
	// convs 前 2 条是己方发言（不应占额度），后 6 条是待拉取买家会话（第 6 条应触顶标 partial）。
	convs := []any{
		buildTestConv("chat-skip-1", "b0", "item-0", "seller-1", "ms1", nowMs-1_000),
		buildTestConv("chat-skip-2", "b0", "item-0", "seller-1", "ms2", nowMs-1_000),
		buildTestConv("chat-1", "b1", "item-1", "b1", "m1", nowMs-1_000),
		buildTestConv("chat-2", "b2", "item-2", "b2", "m2", nowMs-1_000),
		buildTestConv("chat-3", "b3", "item-3", "b3", "m3", nowMs-1_000),
		buildTestConv("chat-4", "b4", "item-4", "b4", "m4", nowMs-1_000),
		buildTestConv("chat-5", "b5", "item-5", "b5", "m5", nowMs-1_000),
		buildTestConv("chat-6", "b6", "item-6", "b6", "m6", nowMs-1_000),
	}
	// acc 准备空历史响应。
	acc := &fakeRecoveryAccount{
		ready:         true,
		myID:          "seller-1",
		convBody:      map[string]any{"userConvs": convs},
		historyByChat: map[string]map[string]any{},
	}
	// coord 构造协调器。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:        true,
			MessageEnabled: true,
			MessageWindow:  30 * time.Minute,
			SettleWait:     0,
			Cooldown:       time.Minute,
		},
		Store:  store,
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
		Now:    func() time.Time { return now },
	})
	_ = coord.Start(context.Background())
	coord.Schedule("acc-1", "hist-limit")
	coord.wg.Wait()
	_ = coord.CloseContext(context.Background())

	if len(acc.historyCalls) != recoveryMaxHistorySessions {
		t.Fatalf("期望恰好拉取 %d 个实际需要补拉的会话，实际 %d", recoveryMaxHistorySessions, len(acc.historyCalls))
	}
	if store.lastStatus != db.RecoveryStatusPartial || store.lastReason != "history_limit_reached" {
		t.Fatalf("期望触达历史上限时写入 partial/history_limit_reached，实际 %s/%s", store.lastStatus, store.lastReason)
	}
}

// TestRecoveryLogsRedactRawErrorChatIDAndSecrets 验证脱敏日志不含原始报错正文、chat_id 或疑似凭据文本。
func TestRecoveryLogsRedactRawErrorChatIDAndSecrets(t *testing.T) {
	// now 固定时钟。
	now := time.Unix(1700000000, 0)
	// secretErr 模拟包含疑似凭据信息的原始错误文本。
	secretErr := "raw-token=SECRET_XYZ_123 cookie=cna=FAKE"
	// secretChatID 模拟不得出现在脱敏日志中的真实会话标识。
	secretChatID := "secret-chat-998877"
	// roles 对敏感会话注入包含密钥的报错。
	roles := fakeRecoveryRoleReader{
		errByChat: map[string]error{secretChatID: errors.New(secretErr)},
	}
	// store 注入账本查询错误。
	store := &fakeRecoveryStore{statusErr: errors.New(secretErr)}
	// acc 提供两条会话：一条触发角色报错，一条触发历史写入报错。
	acc := &fakeRecoveryAccount{
		ready: true,
		myID:  "seller-1",
		convBody: map[string]any{
			"userConvs": []any{
				buildTestConv(secretChatID, "buyer-1", "item-1", "buyer-1", "m1", now.Add(-time.Minute).UnixMilli()),
				buildTestConv("other-secret-chat-1122", "buyer-2", "item-2", "buyer-2", "m2", now.Add(-time.Minute).UnixMilli()),
			},
		},
		historyByChat: map[string]map[string]any{
			"other-secret-chat-1122": {"userMessageModels": []any{}},
		},
	}
	// logBuf 捕获所有告警与汇总日志。
	var logBuf bytes.Buffer
	// coord 构造协调器。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:        true,
			MessageEnabled: true,
			MessageWindow:  30 * time.Minute,
			SettleWait:     0,
		},
		Store:   store,
		Roles:   roles,
		History: fakeRecoveryHistoryRecorder{err: errors.New(secretErr)},
		Lookup:  func(string) (RecoveryAccountInstance, bool) { return acc, true },
		Logger:  slog.New(slog.NewTextHandler(&logBuf, nil)),
		Now:     func() time.Time { return now },
	})
	_ = coord.Start(context.Background())
	coord.Schedule("acc-1", "redact")
	coord.wg.Wait()
	_ = coord.CloseContext(context.Background())

	// logs 为完整日志输出。
	logs := logBuf.String()
	// forbidden 列出严禁出现在日志中的敏感片段。
	for _, forbidden := range []string{secretErr, "SECRET_XYZ_123", secretChatID, "other-secret-chat-1122"} {
		if strings.Contains(logs, forbidden) {
			t.Fatalf("日志泄露敏感内容 %q: %s", forbidden, logs)
		}
	}
}

// TestRecoveryCloseContextCancelsTimerAndMultiAccountRace 验证多账号并发调度与 CloseContext 取消延迟定时器无竞争泄漏。
func TestRecoveryCloseContextCancelsTimerAndMultiAccountRace(t *testing.T) {
	// acc 提供稳定响应实例。
	acc := &genAwareRecoveryAccount{
		fakeRecoveryAccount: &fakeRecoveryAccount{
			ready:    true,
			myID:     "seller-1",
			convBody: map[string]any{"userConvs": []any{}},
		},
	}
	// coord 配置较长冷却，确保关闭前存在多个挂起定时器。
	coord := NewRecoveryCoordinator(RecoveryCoordinatorDependencies{
		Config: RecoveryConfig{
			Enabled:        true,
			MessageEnabled: true,
			OrderEnabled:   false,
			Cooldown:       10 * time.Second,
			SettleWait:     0,
		},
		Lookup: func(string) (RecoveryAccountInstance, bool) { return acc, true },
	})
	_ = coord.Start(context.Background())

	// wg 等待并发调度 goroutine 结束。
	var wg sync.WaitGroup
	// idx 并发模拟 6 个账号反复重连调度。
	for idx := 0; idx < 6; idx++ {
		wg.Add(1)
		// accountID 隔离不同测试账号。
		accountID := fmt.Sprintf("acc-%d", idx)
		go func() {
			defer wg.Done()
			// n 表示当前测试账号连续触发重连调度的序号。
			for n := 0; n < 5; n++ {
				coord.Schedule(accountID, "race")
				time.Sleep(time.Millisecond)
			}
		}()
	}
	wg.Wait()
	// closeCtx 设置 1 秒硬超时确认 CloseContext 不会阻塞在挂起的 10 秒定时器上。
	closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	// err 检查 CloseContext 是否在超时前及时取消挂起定时器并完成退出。
	if err := coord.CloseContext(closeCtx); err != nil {
		t.Fatalf("CloseContext 应立即取消全部延迟定时器并退出，实际返回 %v", err)
	}
}

// buildTestConv 构造单条符合 listNewestPagination 结构的测试会话条目。
func buildTestConv(cid, peerID, itemID, lastSenderID, lastMsgID string, lastAtMs int64) map[string]any {
	return map[string]any{
		"singleChatUserConversation": map[string]any{
			"visible":    int64(1),
			"modifyTime": lastAtMs,
			"singleChatConversation": map[string]any{
				"cid":        cid + "@goofish",
				"pairFirst":  "seller-1@goofish",
				"pairSecond": peerID + "@goofish",
				"extension":  map[string]any{"itemId": itemID},
			},
			"lastMessage": map[string]any{
				"message": map[string]any{
					"messageId": lastMsgID,
					"createAt":  lastAtMs,
					"extension": map[string]any{"senderUserId": lastSenderID + "@goofish"},
				},
			},
		},
	}
}
