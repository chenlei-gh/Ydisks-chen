package adapter

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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
}

// RecordWSHealthy 记录健康时间推进。
func (f *fakeRecoveryStore) RecordWSHealthy(context.Context, string, int64) error {
	f.mu.Lock()
	f.healthyCount++
	f.mu.Unlock()
	return nil
}

// RecordMessageReconciled 记录消息对账推进。
func (f *fakeRecoveryStore) RecordMessageReconciled(context.Context, string, int64, int64) error {
	f.mu.Lock()
	f.msgReconciledCount++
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
