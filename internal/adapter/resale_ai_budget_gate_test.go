package adapter

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"

	"xianyu-go/internal/db"
)

// fakeResaleBudgetStore 是预算仓储的并发安全内存假实现，记录调用次数并支持模拟额度扣减与上下文取消检查。
type fakeResaleBudgetStore struct {
	// mu 保护下方所有计数字段与配置字段，支持并发 race 测试。
	mu sync.Mutex
	// limits 非零 MaxCallsPerSession 时在 fake 内模拟会话级原子扣减。
	maxCallsPerSession int
	// reserveCalls、settleCalls 分别累计 Reserve 与 Settle 调用次数。
	reserveCalls int
	settleCalls  int
	// lastLimits 保存最近一次传入 Reserve 的上限结构，供断言解析结果。
	lastLimits db.ResaleAIBudgetLimits
	// lastSession、lastRequest 保存最近一次传入的作用域。
	lastSession db.ResaleAIBudgetScope
	lastRequest db.ResaleAIBudgetScope
	// lastGrantMS 与 lastActualMS 记录最近一次预留额度与结算实际耗时。
	lastGrantMS  int64
	lastActualMS int64
	// reserveErr、settleErr 是测试预设的仓储错误。
	reserveErr error
	settleErr  error
	// settleCtxCanceled 记录 Settle 被调用时传入的 ctx 是否已经取消，用于捕获 WithoutCancel 被移除的变异。
	settleCtxCanceled bool
	// usedCalls 模拟已消耗会话调用次数。
	usedCalls int
}

// Reserve 记录入参并模拟会话次数额度扣减。
func (f *fakeResaleBudgetStore) Reserve(_ context.Context, _ int64, sessionScope, requestScope db.ResaleAIBudgetScope, limits db.ResaleAIBudgetLimits) (*db.ResaleAIBudgetReservation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reserveCalls++
	f.lastLimits = limits
	f.lastSession = sessionScope
	f.lastRequest = requestScope
	if f.reserveErr != nil {
		return nil, f.reserveErr
	}
	// maxCalls 优先取入参 limits 的会话上限，其次回落到 fake 字段配置。
	maxCalls := limits.MaxCallsPerSession
	if maxCalls <= 0 {
		maxCalls = f.maxCallsPerSession
	}
	if maxCalls > 0 && f.usedCalls >= maxCalls {
		return nil, db.ErrResaleAIBudgetExceeded
	}
	if maxCalls > 0 {
		f.usedCalls++
	}
	// grantMS 取固定测试值 30000，与真实仓储默认单次预留上限一致。
	grantMS := int64(30000)
	f.lastGrantMS = grantMS
	return &db.ResaleAIBudgetReservation{Session: sessionScope, Request: requestScope, GrantMS: grantMS}, nil
}

// Settle 检查传入 ctx 的取消状态并累加结算次数。
func (f *fakeResaleBudgetStore) Settle(ctx context.Context, _ int64, _ db.ResaleAIBudgetReservation, actualMS int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ctx.Err() != nil {
		f.settleCtxCanceled = true
	}
	f.settleCalls++
	f.lastActualMS = actualMS
	return f.settleErr
}

// fakeResaleSettingsReader 是返回固定用户设置映射的内存假实现。
type fakeResaleSettingsReader struct {
	// values 是预置的用户设置键值；nil 视为空配置。
	values map[string]string
	// err 是预设的设置读取错误。
	err error
}

// ListUser 返回预置映射或预设错误。
func (f *fakeResaleSettingsReader) ListUser(_ context.Context, _ int64) (map[string]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.values, nil
}

// TestResaleAIBudgetGateBypassAndDefaults 验证未装配、零上限默认不受限时完全绕过 Reserve 与 Settle。
func TestResaleAIBudgetGateBypassAndDefaults(t *testing.T) {
	// nilSettle 验证 nil 闸门安全返回非 nil no-op 闭包。
	nilSettle, nilErr := (*ResaleAIBudgetGate)(nil).ReserveCall(context.Background(), 1, "", "")
	if nilErr != nil || nilSettle == nil {
		t.Fatalf("nil gate must return non-nil settle and nil err: hasSettle=%t err=%v", nilSettle != nil, nilErr)
	}
	nilSettle(100)

	// store 是内存预算假实现。
	store := &fakeResaleBudgetStore{}
	// gate 使用空配置映射（默认未配置四个键）。
	gate := newResaleAIBudgetGateWithPorts(store, &fakeResaleSettingsReader{values: map[string]string{}}, slog.Default())
	// userID 是当前循环遍历到的测试元素，用于逐一轮询不同输入场景。
	for _, userID := range []int64{0, -3} {
		// settle、err 是非正 userID 的短路返回。
		settle, err := gate.ReserveCall(context.Background(), userID, "s", "r")
		if err != nil || settle == nil {
			t.Fatalf("userID=%d should bypass with non-nil settle, got err=%v", userID, err)
		}
		settle(10)
	}
	// zeroGate 验证显式配置四项全 0 同样零 Reserve。
	zeroGate := newResaleAIBudgetGateWithPorts(store, &fakeResaleSettingsReader{values: map[string]string{
		resaleAISettingMaxCallsPerSession:      "0",
		resaleAISettingMaxCallsPerRequest:      "0",
		resaleAISettingMaxDurationMSPerSession: "0",
		resaleAISettingMaxDurationMSPerRequest: "0",
	}}, nil)
	// zeroSettle 与 zeroErr 分别保存 ReserveCall 返回的预算结算闭包与预留错误。
	zeroSettle, zeroErr := zeroGate.ReserveCall(context.Background(), 7, "s", "r")
	if zeroErr != nil || zeroSettle == nil {
		t.Fatalf("all-zero limits should bypass, got err=%v", zeroErr)
	}
	zeroSettle(50)
	if store.reserveCalls != 0 || store.settleCalls != 0 {
		t.Fatalf("unrestricted must not call Reserve/Settle: reserve=%d settle=%d", store.reserveCalls, store.settleCalls)
	}
}

// TestResaleAIBudgetGateInvalidValuesAndLimitsParsing 验证非法配置归 0 与合法上限正确传入仓储。
func TestResaleAIBudgetGateInvalidValuesAndLimitsParsing(t *testing.T) {
	// store、settings 构造混合了合法与非法值的配置。
	store := &fakeResaleBudgetStore{}
	// settings 保存包含多种非法预算配置值的测试读取器。
	settings := &fakeResaleSettingsReader{values: map[string]string{
		resaleAISettingMaxCallsPerSession:      "-1",
		resaleAISettingMaxCallsPerRequest:      "+5",
		resaleAISettingMaxDurationMSPerSession: "abc",
		resaleAISettingMaxDurationMSPerRequest: "9999999999999999999999",
	}}
	// gate 全部维度非法时应当整体视为 Unrestricted。
	gate := newResaleAIBudgetGateWithPorts(store, settings, nil)
	// err 与 settle 分别保存 ReserveCall 返回的预算结算闭包与预留错误。
	settle, err := gate.ReserveCall(context.Background(), 3, "s", "r")
	if err != nil || settle == nil || store.reserveCalls != 0 {
		t.Fatalf("all invalid limits should be unrestricted, reserveCalls=%d err=%v", store.reserveCalls, err)
	}

	// settings.values 改为仅耗时请求上限合法，验证非法次数维度归 0 而合法维度保留。
	settings.values = map[string]string{
		resaleAISettingMaxCallsPerSession:      "abc",
		resaleAISettingMaxCallsPerRequest:      " 8 ",
		resaleAISettingMaxDurationMSPerSession: "-10",
		resaleAISettingMaxDurationMSPerRequest: "45000",
	}
	// mixedSettle 与 mixedErr 分别保存混合合法/非法上限下 ReserveCall 返回的结算闭包与预留错误。
	mixedSettle, mixedErr := gate.ReserveCall(context.Background(), 3, "", "")
	if mixedErr != nil || mixedSettle == nil {
		t.Fatalf("mixed limits reserve failed: hasSettle=%t err=%v", mixedSettle != nil, mixedErr)
	}
	mixedSettle(100)
	if store.lastLimits.MaxCallsPerSession != 0 || store.lastLimits.MaxCallsPerRequest != 8 ||
		store.lastLimits.MaxDurationMSPerSession != 0 || store.lastLimits.MaxDurationMSPerRequest != 45000 {
		t.Fatalf("unexpected parsed limits: %+v", store.lastLimits)
	}
	if len(store.lastSession.ScopeID) != 32 || len(store.lastRequest.ScopeID) != 32 {
		t.Fatalf("empty scope IDs must be generated: session=%q request=%q", store.lastSession.ScopeID, store.lastRequest.ScopeID)
	}
}

// TestResaleAIBudgetGateFailClosedAndExhausted 验证设置读取失败、仓储故障 fail-closed 与预算耗尽哨兵路径。
func TestResaleAIBudgetGateFailClosedAndExhausted(t *testing.T) {
	// errList、errReserve、errSettle 分别是测试注入的设置读取、预留与结算错误。
	errList := errors.New("settings unavailable")
	// errReserve 是测试预置注入仓储层或设置层的模拟错误，用于验证失败传播路径。
	errReserve := errors.New("db write failed")
	// errSettle 是测试预置注入仓储层或设置层的模拟错误，用于验证失败传播路径。
	errSettle := errors.New("settle failed")

	// store、gate 先测试 ListUser 失败时不调用 Reserve。
	store := &fakeResaleBudgetStore{}
	// gate 是注入测试假端口或真实 SQLite 仓储后构造的被测预算闸门。
	gate := newResaleAIBudgetGateWithPorts(store, &fakeResaleSettingsReader{err: errList}, nil)
	// settingsForLimit 保存仅开启会话调用次数上限的用户设置映射。
	settingsForLimit := map[string]string{resaleAISettingMaxCallsPerSession: "5"}
	gate.settings = &fakeResaleSettingsReader{values: settingsForLimit, err: errList}
	// err 分别保存 ReserveCall 返回的预算结算闭包与预留错误。
	if _, err := gate.ReserveCall(context.Background(), 1, "s", "r"); !errors.Is(err, errList) {
		t.Fatalf("expected fail-closed ListUser error, got %v", err)
	}
	if store.reserveCalls != 0 {
		t.Fatalf("Reserve must not be called when ListUser fails, got %d", store.reserveCalls)
	}

	// Reserve 普通错误必须原样返回且不触发结算。
	gate.settings = &fakeResaleSettingsReader{values: settingsForLimit}
	store.reserveErr = errReserve
	// err 分别保存 ReserveCall 返回的预算结算闭包与预留错误。
	if _, err := gate.ReserveCall(context.Background(), 1, "s", "r"); !errors.Is(err, errReserve) || errors.Is(err, ErrResaleAIBudgetExceeded) {
		t.Fatalf("expected non-budget reserve error, got %v", err)
	}
	if store.settleCalls != 0 {
		t.Fatalf("Settle must not be called after failed Reserve, got %d", store.settleCalls)
	}

	// Reserve 额度耗尽必须返回哨兵且 settle 为 nil。
	store.reserveErr = db.ErrResaleAIBudgetExceeded
	// err 与 settle 分别保存 ReserveCall 返回的预算结算闭包与预留错误。
	settle, err := gate.ReserveCall(context.Background(), 1, "s", "r")
	if !errors.Is(err, ErrResaleAIBudgetExceeded) || settle != nil {
		t.Fatalf("expected ErrResaleAIBudgetExceeded with nil settle: hasSettle=%t err=%v", settle != nil, err)
	}

	// 成功路径重复调用 settle 只结算一次，且结算错误只告警不改变调用方结果。
	store.reserveErr = nil
	store.settleErr = errSettle
	settle, err = gate.ReserveCall(context.Background(), 1, "s", "r")
	if err != nil {
		t.Fatalf("expected successful Reserve, got %v", err)
	}
	settle(45000)
	settle(100)
	if store.settleCalls != 1 || store.lastActualMS != 45000 {
		t.Fatalf("settle must run once with original actualMS: calls=%d actual=%d", store.settleCalls, store.lastActualMS)
	}
}

// TestResaleAIBudgetGateSettleSurvivesCanceledContext 验证取消请求上下文后结算依然正常执行（变异 #5 守护测试）。
func TestResaleAIBudgetGateSettleSurvivesCanceledContext(t *testing.T) {
	// store、gate 构造会话次数上限为 5 的预算闸门。
	store := &fakeResaleBudgetStore{}
	// gate 是注入测试假端口或真实 SQLite 仓储后构造的被测预算闸门。
	gate := newResaleAIBudgetGateWithPorts(store, &fakeResaleSettingsReader{values: map[string]string{
		resaleAISettingMaxCallsPerSession: "5",
	}}, nil)
	// ctx、cancel 模拟模型请求超时或客户端主动断开导致请求上下文取消。
	ctx, cancel := context.WithCancel(context.Background())
	// err 与 settle 分别保存 ReserveCall 返回的预算结算闭包与预留错误。
	settle, err := gate.ReserveCall(ctx, 9, "session-a", "request-a")
	if err != nil {
		t.Fatalf("reserve failed: %v", err)
	}
	cancel()
	settle(1500)
	if store.settleCtxCanceled {
		t.Fatal("settle context must not be canceled when request context is canceled")
	}
	if store.settleCalls != 1 {
		t.Fatalf("settle calls = %d, want 1", store.settleCalls)
	}
}

// TestResaleAIBudgetGateScopeIDNormalization 验证超长作用域标识收敛为不可逆哈希。
func TestResaleAIBudgetGateScopeIDNormalization(t *testing.T) {
	// store、gate 构造启用预算的闸门。
	store := &fakeResaleBudgetStore{}
	// gate 是注入测试假端口或真实 SQLite 仓储后构造的被测预算闸门。
	gate := newResaleAIBudgetGateWithPorts(store, &fakeResaleSettingsReader{values: map[string]string{
		resaleAISettingMaxCallsPerRequest: "3",
	}}, nil)
	// longID 是长度 200 的超长会话标识。
	longID := "session-prefix-"
	for len(longID) < 200 {
		longID += "0123456789"
	}
	// err 与 settle 分别保存 ReserveCall 返回的预算结算闭包与预留错误。
	settle, err := gate.ReserveCall(context.Background(), 4, longID, "req-1")
	if err != nil {
		t.Fatalf("reserve failed: %v", err)
	}
	settle(10)
	if len(store.lastSession.ScopeID) != 64 || store.lastSession.ScopeID == longID {
		t.Fatalf("long scope ID must be hashed to 64 hex chars, got len=%d", len(store.lastSession.ScopeID))
	}
	if store.lastRequest.ScopeID != "req-1" {
		t.Fatalf("short scope ID must be preserved, got %q", store.lastRequest.ScopeID)
	}
}

// TestResaleAIBudgetGateConcurrentSessionLimit 验证并发 20 个请求争抢会话上限 5 时恰好放行 5 个。
func TestResaleAIBudgetGateConcurrentSessionLimit(t *testing.T) {
	// store、gate 配置会话调用次数上限为 5。
	store := &fakeResaleBudgetStore{}
	// gate 是注入测试假端口或真实 SQLite 仓储后构造的被测预算闸门。
	gate := newResaleAIBudgetGateWithPorts(store, &fakeResaleSettingsReader{values: map[string]string{
		resaleAISettingMaxCallsPerSession: "5",
	}}, nil)
	// wg、granted、rejected 统计并发结果。
	var wg sync.WaitGroup
	// granted 与 rejected 用通道收集各 goroutine 结果，避免无锁写共享计数。
	granted := make(chan struct{}, 20)
	// rejected 保存 make 计算/调用得到的对应结果值与伴随状态。
	rejected := make(chan struct{}, 20)
	// index 保存 该表达式 计算/调用得到的对应结果值与伴随状态。
	for index := 0; index < 20; index++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// err 与 settle 分别保存 ReserveCall 返回的预算结算闭包与预留错误。
			settle, err := gate.ReserveCall(context.Background(), 11, "shared-session", resaleBudgetRequestScopeID())
			if errors.Is(err, ErrResaleAIBudgetExceeded) {
				rejected <- struct{}{}
				return
			}
			if err == nil {
				settle(10)
				granted <- struct{}{}
			}
		}()
	}
	wg.Wait()
	close(granted)
	close(rejected)
	if len(granted) != 5 || len(rejected) != 15 {
		t.Fatalf("concurrent grants=%d rejected=%d, want 5/15", len(granted), len(rejected))
	}
}

// TestResaleAIBudgetGateWithSQLiteStore 验证真实 SQLite 设置读取、预算扣减结算与计数器写行行为。
func TestResaleAIBudgetGateWithSQLiteStore(t *testing.T) {
	// database、dialect、openErr 打开带完整迁移的临时 SQLite 数据库。
	database, dialect, openErr := db.Open(context.Background(), filepath.Join(t.TempDir(), "budget-gate.db"))
	if openErr != nil {
		t.Fatalf("open sqlite: %v", openErr)
	}
	defer database.Close()
	// store 保存 db.NewStore 计算/调用得到的对应结果值与伴随状态。
	store := db.NewStore(database, dialect)
	// owner 是满足外键约束的测试用户。
	if _, err := store.Users.Create(context.Background(), "budget-gate-owner", "budget-gate@example.test", "pw"); err != nil {
		t.Fatalf("create user: %v", err)
	}
	// admin、userErr 读取刚创建的用户主键。
	admin, userErr := store.Users.GetByUsername(context.Background(), "budget-gate-owner")
	if userErr != nil || admin == nil {
		t.Fatalf("load user: %v", userErr)
	}
	// unlimitedGate 默认不受限时不得在预算计数表落行。
	unlimitedGate := NewResaleAIBudgetGate(store, nil)
	// err 与 settle 分别保存 ReserveCall 返回的预算结算闭包与预留错误。
	settle, err := unlimitedGate.ReserveCall(context.Background(), admin.ID, "s-unlimited", "r-unlimited")
	if err != nil {
		t.Fatalf("unrestricted reserve: %v", err)
	}
	settle(100)
	// rows 统计当前预算计数器总行数。
	var rows int
	// err 保存查询或扫描数据库计数时的错误。
	if err := database.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM resale_ai_budget_counters`).Scan(&rows); err != nil {
		t.Fatalf("count counters: %v", err)
	}
	if rows != 0 {
		t.Fatalf("unrestricted user must create 0 budget counter rows, got %d", rows)
	}

	// 配置会话上限 2、请求上限 5，前两次成功并结算，第三次返回预算耗尽哨兵。
	if err := store.UserSettings.SetForUser(context.Background(), admin.ID, resaleAISettingMaxCallsPerSession, "2"); err != nil {
		t.Fatalf("set session limit: %v", err)
	}
	// counters 查询会话计数器确认结算释放预留。
	for attempt := 1; attempt <= 3; attempt++ {
		// reserveErr 与 callSettle 分别保存 ReserveCall 返回的预算结算闭包与预留错误。
		callSettle, reserveErr := unlimitedGate.ReserveCall(context.Background(), admin.ID, "session-fixed", resaleBudgetRequestScopeID())
		if attempt <= 2 {
			if reserveErr != nil || callSettle == nil {
				t.Fatalf("attempt %d expected success, got %v", attempt, reserveErr)
			}
			callSettle(1200)
			continue
		}
		if !errors.Is(reserveErr, ErrResaleAIBudgetExceeded) {
			t.Fatalf("attempt 3 expected ErrResaleAIBudgetExceeded, got %v", reserveErr)
		}
	}
	// counter、counterErr 读取会话作用域计数快照，确认两次结算后 duration_ms=2400 且 reserved_ms=0。
	counters, counterErr := store.ResaleAIBudget.Counters(context.Background(), admin.ID, []db.ResaleAIBudgetScope{
		{ScopeType: db.ResaleAIBudgetScopeSession, ScopeID: "session-fixed"},
	})
	if counterErr != nil {
		t.Fatalf("read counters: %v", counterErr)
	}
	// sessionCounter 是该会话作用域计数器。
	sessionCounter := counters[db.ResaleAIBudgetScopeSession]
	if sessionCounter.Calls != 2 || sessionCounter.DurationMS != 2400 || sessionCounter.ReservedMS != 0 {
		t.Fatalf("unexpected settled counter: %+v", sessionCounter)
	}
}
