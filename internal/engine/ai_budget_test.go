package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// newAIBudgetStore 构造一个启用了 AI、配置了预算并指向模拟模型服务的测试环境。
// budgetColumns 和 budgetValues 以参数形式写入预算列，避免拼接不同预算组合的 SQL。
func newAIBudgetStore(t *testing.T, srvURL string, budgetColumns string, budgetValues []any) (*db.Store, func()) {
	t.Helper()
	// store、cleanup 是带 admin 与账号的测试数据库。
	store, cleanup := newAIStore(t)
	// ctx 是当前测试使用的上下文。
	ctx := context.Background()
	// placeholders 是与预算参数数量匹配的占位符序列。
	placeholders := ""
	// args 是插入语句的完整参数列表，前两项固定为账号与启用开关。
	args := []any{"cid", 1}
	// value 是当前追加到参数列表的预算值。
	for _, value := range budgetValues {
		placeholders += ",?"
		args = append(args, value)
	}
	store.DB.ExecContext(ctx, `INSERT INTO ai_reply_settings (cookie_id, ai_enabled, custom_prompts`+budgetColumns+`) VALUES (?,?,''`+placeholders+`)`, args...)
	store.Settings.Set(ctx, "ai_api_key", "sk-test")
	store.Settings.Set(ctx, "ai_api_url", srvURL)
	store.Settings.Set(ctx, "ai_model", "test-model")
	return store, cleanup
}

// budgetChatMsg 构造一条带消息标识的砍价消息；messageID 为空时专门用于验证回退作用域。
func budgetChatMsg(chatID, messageID, text string) ChatMessage {
	return ChatMessage{AccountID: "cid", ChatID: chatID, ItemID: "item1", MessageID: messageID, SenderUserID: "buyer", Text: text}
}

// budgetCounters 读取指定作用域的预算计数快照，缺失时返回零值。
func budgetCounters(t *testing.T, store *db.Store, scopes ...db.AIBudgetScope) map[db.AIBudgetScopeType]db.AIBudgetCounter {
	t.Helper()
	// counters、err 是预算计数查询结果及错误。
	counters, err := store.AIBudget.Counters(context.Background(), "cid", scopes)
	if err != nil {
		t.Fatalf("read budget counters: %v", err)
	}
	return counters
}

// TestAIBudgetPerChatCallLimitSkipsModelRequest 验证会话调用次数耗尽后不再发出模型请求，并静默降级。
func TestAIBudgetPerChatCallLimitSkipsModelRequest(t *testing.T) {
	// hits 统计模拟模型服务实际收到的请求数。
	var hits atomic.Int32
	// srv 是始终返回成功响应的模拟模型服务。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "可以优惠"}}}})
	}))
	t.Cleanup(srv.Close)
	// store、cleanup 是每会话最多 1 次调用的测试环境。
	store, cleanup := newAIBudgetStore(t, srv.URL, ", max_calls_per_chat", []any{1})
	defer cleanup()
	// ctx 是当前测试使用的上下文。
	ctx := context.Background()
	// replier 是被测 AI 回复器。
	replier := NewAIReplier("cid", store, nil)
	// res、err 是同一会话第一条消息的回复结果。
	res, err := replier.Reply(ctx, budgetChatMsg("chat1", "msg-1", "能便宜点吗"))
	if err != nil || res == nil {
		t.Fatalf("first reply within budget should succeed: res=%+v err=%v", res, err)
	}
	// res、err 是同一会话第二条消息的回复结果；预算耗尽应静默降级而非报错。
	res, err = replier.Reply(ctx, budgetChatMsg("chat1", "msg-2", "还能再便宜吗"))
	if err != nil || res != nil {
		t.Fatalf("exhausted chat budget must degrade silently: res=%+v err=%v", res, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("exhausted budget must not reach model, hits=%d", hits.Load())
	}
	// counters 是会话作用域的预算计数，应恰好为 1 次且已结算。
	counters := budgetCounters(t, store, db.AIBudgetScope{ScopeType: db.AIBudgetScopeChat, ScopeID: "chat1"})
	if counters[db.AIBudgetScopeChat].Calls != 1 || counters[db.AIBudgetScopeChat].ReservedMS != 0 {
		t.Fatalf("unexpected chat counters: %+v", counters[db.AIBudgetScopeChat])
	}
	// res、err 是另一会话的消息；会话预算彼此独立，应能正常回复。
	res, err = replier.Reply(ctx, budgetChatMsg("chat2", "msg-3", "能便宜点吗"))
	if err != nil || res == nil {
		t.Fatalf("other chat must have independent budget: res=%+v err=%v", res, err)
	}
}

// TestAIBudgetPerMessageCallLimitBlocksRetry 验证消息调用次数上限为 1 时，重试请求会被预算阻止。
func TestAIBudgetPerMessageCallLimitBlocksRetry(t *testing.T) {
	// hits 统计模拟模型服务实际收到的请求数。
	var hits atomic.Int32
	// srv 第一次返回 503 以触发一次重试，之后返回成功。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			http.Error(w, "upstream error", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "可以优惠"}}}})
	}))
	t.Cleanup(srv.Close)
	// store、cleanup 是每条消息最多 1 次调用的测试环境。
	store, cleanup := newAIBudgetStore(t, srv.URL, ", max_calls_per_message", []any{1})
	defer cleanup()
	// ctx 是当前测试使用的上下文。
	ctx := context.Background()
	// replier 是被测 AI 回复器。
	replier := NewAIReplier("cid", store, nil)
	// res、err 是触发重试场景的回复结果；重试被预算阻止后应把首个 503 当作失败并返回错误。
	res, err := replier.Reply(ctx, budgetChatMsg("chat1", "msg-1", "能便宜点吗"))
	if err == nil || res != nil {
		t.Fatalf("blocked retry should surface upstream failure: res=%+v err=%v", res, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("retry must be blocked by budget, hits=%d", hits.Load())
	}
	// counters 是消息作用域的预算计数，首次尝试已消耗 1 次且已结算。
	counters := budgetCounters(t, store, db.AIBudgetScope{ScopeType: db.AIBudgetScopeMessage, ScopeID: "msg-1"})
	if counters[db.AIBudgetScopeMessage].Calls != 1 || counters[db.AIBudgetScopeMessage].ReservedMS != 0 {
		t.Fatalf("unexpected message counters: %+v", counters[db.AIBudgetScopeMessage])
	}
}

// TestAIBudgetDurationLimitExhaustedSkipsModelRequest 验证会话累计耗时耗尽后不再发出模型请求。
func TestAIBudgetDurationLimitExhaustedSkipsModelRequest(t *testing.T) {
	// hits 统计模拟模型服务实际收到的请求数。
	var hits atomic.Int32
	// srv 是成功响应并人为延迟 80 毫秒的模拟模型服务；延迟超过预算上限，首次请求即耗尽会话耗时。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(80 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "可以优惠"}}}})
	}))
	t.Cleanup(srv.Close)
	// store、cleanup 是每会话累计耗时上限 60 毫秒的测试环境。
	store, cleanup := newAIBudgetStore(t, srv.URL, ", max_duration_ms_per_chat", []any{60})
	defer cleanup()
	// ctx 是当前测试使用的上下文。
	ctx := context.Background()
	// replier 是被测 AI 回复器。
	replier := NewAIReplier("cid", store, nil)
	// res、err 是第一条消息的回复结果。
	res, err := replier.Reply(ctx, budgetChatMsg("chat1", "msg-1", "能便宜点吗"))
	if err != nil || res == nil {
		t.Fatalf("first reply within duration budget should succeed: res=%+v err=%v", res, err)
	}
	// res、err 是第二条消息的回复结果；剩余耗时不足 1 毫秒后应静默降级。
	res, err = replier.Reply(ctx, budgetChatMsg("chat1", "msg-2", "还能再便宜吗"))
	if err != nil || res != nil {
		t.Fatalf("exhausted duration budget must degrade silently: res=%+v err=%v", res, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("exhausted duration budget must not reach model, hits=%d", hits.Load())
	}
	// counters 是会话作用域的预算计数，结算后不得残留预留。
	counters := budgetCounters(t, store, db.AIBudgetScope{ScopeType: db.AIBudgetScopeChat, ScopeID: "chat1"})
	if counters[db.AIBudgetScopeChat].ReservedMS != 0 {
		t.Fatalf("settled reservation must be released: %+v", counters[db.AIBudgetScopeChat])
	}
	// usageRows 是用量账本记录数；预算拒绝的请求不应写入账本。
	usageRows, err := store.AIUsage.DailySummaryForUser(ctx, mustBudgetUserID(t, store), "2000-01-01", "2999-12-31")
	if err != nil || len(usageRows) != 1 || usageRows[0].Calls != 1 {
		t.Fatalf("budget-rejected attempt must not be recorded as usage: rows=%+v err=%v", usageRows, err)
	}
}

// TestAIBudgetPerMessageDurationLimitAppliesAcrossAttempts 验证消息级耗时上限同样限制同一消息的后续尝试。
func TestAIBudgetPerMessageDurationLimitAppliesAcrossAttempts(t *testing.T) {
	// hits 统计模拟模型服务实际收到的请求数。
	var hits atomic.Int32
	// srv 是成功响应并人为延迟 80 毫秒的模拟模型服务；延迟超过预算上限，首次请求即耗尽消息耗时。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(80 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "可以优惠"}}}})
	}))
	t.Cleanup(srv.Close)
	// store、cleanup 是每条消息累计耗时上限 60 毫秒的测试环境。
	store, cleanup := newAIBudgetStore(t, srv.URL, ", max_duration_ms_per_message", []any{60})
	defer cleanup()
	// ctx 是当前测试使用的上下文。
	ctx := context.Background()
	// replier 是被测 AI 回复器。
	replier := NewAIReplier("cid", store, nil)
	// res、err 是同一消息第一次处理的回复结果。
	res, err := replier.Reply(ctx, budgetChatMsg("chat1", "msg-1", "能便宜点吗"))
	if err != nil || res == nil {
		t.Fatalf("first reply within duration budget should succeed: res=%+v err=%v", res, err)
	}
	// res、err 是同一消息再次触发时的回复结果；消息耗时预算已耗尽，应静默降级。
	res, err = replier.Reply(ctx, budgetChatMsg("chat1", "msg-1", "能便宜点吗"))
	if err != nil || res != nil {
		t.Fatalf("exhausted message duration budget must degrade silently: res=%+v err=%v", res, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("exhausted message duration budget must not reach model, hits=%d", hits.Load())
	}
}

// mustBudgetUserID 返回测试账号所有者的用户标识，供用量账本查询使用。
func mustBudgetUserID(t *testing.T, store *db.Store) int64 {
	t.Helper()
	// owner、err 是测试管理员用户及查询错误。
	owner, err := store.Users.GetByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatalf("read admin user: %v", err)
	}
	return owner.ID
}

// TestAIBudgetZeroLimitsKeepLegacyBehavior 验证预算为 0 时同一会话和消息可连续调用，保持旧行为。
func TestAIBudgetZeroLimitsKeepLegacyBehavior(t *testing.T) {
	// hits 统计模拟模型服务实际收到的请求数。
	var hits atomic.Int32
	// srv 是始终返回成功响应的模拟模型服务。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "可以优惠"}}}})
	}))
	t.Cleanup(srv.Close)
	// store、cleanup 是未配置任何预算的测试环境。
	store, cleanup := newAIBudgetStore(t, srv.URL, "", nil)
	defer cleanup()
	// ctx 是当前测试使用的上下文。
	ctx := context.Background()
	// replier 是被测 AI 回复器。
	replier := NewAIReplier("cid", store, nil)
	// i 是连续调用的序号。
	for i := 0; i < 3; i++ {
		// res、err 是第 i 次调用的回复结果。
		res, err := replier.Reply(ctx, budgetChatMsg("chat1", "msg-1", "能便宜点吗"))
		if err != nil || res == nil {
			t.Fatalf("unlimited reply %d should succeed: res=%+v err=%v", i, res, err)
		}
	}
	if hits.Load() != 3 {
		t.Fatalf("unlimited budget must reach model every time, hits=%d", hits.Load())
	}
	// counters 是预算计数；未配置预算时不应创建任何计数器行。
	counters := budgetCounters(t, store, db.AIBudgetScope{ScopeType: db.AIBudgetScopeChat, ScopeID: "chat1"})
	// exists 表示会话作用域的预算计数器行是否已写入；未配置预算时该行不应存在。
	if _, exists := counters[db.AIBudgetScopeChat]; exists {
		t.Fatalf("unlimited budget must not create counters: %+v", counters)
	}
}

// TestAIBudgetEmptyMessageIDStillEnforcesLimit 验证平台缺失消息标识时使用哈希回退作用域，仍受预算约束。
func TestAIBudgetEmptyMessageIDStillEnforcesLimit(t *testing.T) {
	// hits 统计模拟模型服务实际收到的请求数。
	var hits atomic.Int32
	// srv 是始终返回成功响应的模拟模型服务。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "可以优惠"}}}})
	}))
	t.Cleanup(srv.Close)
	// store、cleanup 是每条消息最多 1 次调用的测试环境。
	store, cleanup := newAIBudgetStore(t, srv.URL, ", max_calls_per_message", []any{1})
	defer cleanup()
	// ctx 是当前测试使用的上下文。
	ctx := context.Background()
	// replier 是被测 AI 回复器。
	replier := NewAIReplier("cid", store, nil)
	// res、err 是缺少消息标识的首次回复结果。
	res, err := replier.Reply(ctx, budgetChatMsg("chat1", "", "能便宜点吗"))
	if err != nil || res == nil {
		t.Fatalf("first reply without message id should succeed: res=%+v err=%v", res, err)
	}
	// res、err 是相同文本再次到达时的回复结果；回退作用域已耗尽，应静默降级。
	res, err = replier.Reply(ctx, budgetChatMsg("chat1", "", "能便宜点吗"))
	if err != nil || res != nil {
		t.Fatalf("fallback scope must enforce budget: res=%+v err=%v", res, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("fallback scope must block model request, hits=%d", hits.Load())
	}
	// res、err 是不同文本的消息；回退作用域按文本区分，应可正常回复。文本必须是砍价话术，否则默认仅砍价模式不会调用模型。
	res, err = replier.Reply(ctx, budgetChatMsg("chat1", "", "最低多少钱卖"))
	if err != nil || res == nil {
		t.Fatalf("different text must get independent fallback scope: res=%+v err=%v", res, err)
	}
	// rows 保存全部预算计数器行，用于验证数据库未保存消息原文。
	rows, err := store.DB.QueryContext(ctx, `SELECT scope_id FROM ai_budget_counters WHERE cookie_id='cid' AND scope_type='message'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	// scopeID 是当前遍历到的消息作用域标识。
	var scopeID string
	for rows.Next() {
		// err 是把当前行的 scope_id 扫描进 scopeID 的错误；扫描失败说明计数器行结构与查询预期不符。
		if err := rows.Scan(&scopeID); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(scopeID, "fallback:") || strings.Contains(scopeID, "能便宜点吗") {
			t.Fatalf("fallback scope must be hashed without plaintext: %q", scopeID)
		}
	}
}

// TestAIBudgetConcurrentRepliesNeverExceedHardLimit 验证并发回复不会突破会话调用次数硬上限。
func TestAIBudgetConcurrentRepliesNeverExceedHardLimit(t *testing.T) {
	// hits 统计模拟模型服务实际收到的请求数。
	var hits atomic.Int32
	// srv 是成功响应并人为延迟 30 毫秒的模拟模型服务。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(30 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "可以优惠"}}}})
	}))
	t.Cleanup(srv.Close)
	// store、cleanup 是每会话最多 3 次调用的测试环境。
	store, cleanup := newAIBudgetStore(t, srv.URL, ", max_calls_per_chat", []any{3})
	defer cleanup()
	// ctx 是当前测试使用的上下文。
	ctx := context.Background()
	// replier 是被测 AI 回复器。
	replier := NewAIReplier("cid", store, nil)
	// succeeded、degraded 分别统计成功回复与静默降级的并发结果数。
	var succeeded, degraded atomic.Int32
	// done 是并发回复完成信号通道，容量等于并发数。
	done := make(chan struct{}, 12)
	// i 是并发回复的序号。
	for i := 0; i < 12; i++ {
		go func() { // 该 goroutine 模拟一条并发到达的买家消息。
			defer func() { done <- struct{}{} }()
			// res、err 是并发回复的结果。
			res, err := replier.Reply(ctx, budgetChatMsg("chat1", "msg-"+time.Now().Format("150405.000000000"), "能便宜点吗"))
			if err != nil {
				t.Errorf("concurrent reply: %v", err)
				return
			}
			if res == nil {
				degraded.Add(1)
				return
			}
			succeeded.Add(1)
		}()
	}
	// i 是等待完成的并发回复序号。
	for i := 0; i < 12; i++ {
		<-done
	}
	if succeeded.Load() != 3 || degraded.Load() != 9 {
		t.Fatalf("concurrent budget want succeeded=3 degraded=9, got succeeded=%d degraded=%d", succeeded.Load(), degraded.Load())
	}
	if hits.Load() != 3 {
		t.Fatalf("model must receive exactly 3 requests, hits=%d", hits.Load())
	}
}

// TestAIBudgetTransportWithoutHookKeepsRetryBehavior 验证没有预算钩子时 transport 行为与旧实现一致。
func TestAIBudgetTransportWithoutHookKeepsRetryBehavior(t *testing.T) {
	// hits 统计底层 transport 收到的请求数。
	var hits atomic.Int32
	// transport 是首次失败、第二次成功的底层 RoundTripper。
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		if hits.Load() == 1 {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody, Header: http.Header{}}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Header: http.Header{}}, nil
	})
	// response、err 是不带预算钩子的重试传输结果。
	response, err := (&aiRetryTransport{base: transport}).RoundTrip(newAIRequest(context.Background()))
	if err != nil || response == nil || response.StatusCode != http.StatusOK {
		t.Fatalf("legacy retry must still work: response=%+v err=%v", response, err)
	}
	if hits.Load() != 2 {
		t.Fatalf("legacy retry must attempt twice, hits=%d", hits.Load())
	}
}

// TestAIBudgetSettlingBodySettlesOnceOnEOFAndClose 验证响应体 EOF 与 Close 只结算一次。
func TestAIBudgetSettlesOnceOnEOFAndClose(t *testing.T) {
	// settleCalls 统计结算函数被调用的次数。
	var settleCalls atomic.Int32
	// settle 是记录调用次数的结算函数。
	settle := func(int64) { settleCalls.Add(1) }
	// body 是包装了结算函数的响应体。
	body := &aiBudgetSettlingBody{rc: io.NopCloser(strings.NewReader("ok")), settle: settle, startedAt: time.Now()}
	// buf 是读取响应体使用的缓冲区。
	var buf [8]byte
	// err 是首次读取响应体的错误；读到数据或正常 EOF 均可接受，其他错误说明读取路径异常。
	if _, err := body.Read(buf[:]); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	// err 是内容读尽后再次读取响应体的错误；此时应稳定返回 EOF，而非其他异常。
	if _, err := body.Read(buf[:]); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	// err 是关闭响应体的错误；关闭失败会中断验证 Close 与 EOF 只结算一次的路径。
	if err := body.Close(); err != nil {
		t.Fatal(err)
	}
	if settleCalls.Load() != 1 {
		t.Fatalf("settle must be called exactly once, got %d", settleCalls.Load())
	}
}

// captureWarnHandler 收集到达的日志记录，供断言结算失败告警的内容与敏感信息边界。
type captureWarnHandler struct {
	// records 保存已捕获的日志记录；slog按顺序串行调用，测试内无并发写入。
	records []slog.Record
}

// Enabled 对所有级别返回 true，确保待断言的 Warn 日志不会被提前过滤。
func (h *captureWarnHandler) Enabled(context.Context, slog.Level) bool { return true }

// Handle 把日志记录追加到捕获列表。
func (h *captureWarnHandler) Handle(_ context.Context, r slog.Record) error {
	h.records = append(h.records, r)
	return nil
}

// WithAttrs 返回自身；测试不关心派生属性，保留原始记录即可。
func (h *captureWarnHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

// WithGroup 返回自身；测试不关心属性分组。
func (h *captureWarnHandler) WithGroup(string) slog.Handler { return h }

// TestAIBudgetSettleFailureLogsWarningWithoutSecrets 验证预算结算失败时引擎记录一条不含敏感信息的告警，且不会 panic。
// 结算失败本身已在 db 层验证为 fail-closed；这里只覆盖引擎对失败的处置方式。
func TestAIBudgetSettleFailureLogsWarningWithoutSecrets(t *testing.T) {
	// srv 是不会被实际请求的模拟模型服务，仅用于构造完整的账号 AI 配置。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(srv.Close)
	// store、cleanup 是带耗时预算的测试环境。
	store, cleanup := newAIBudgetStore(t, srv.URL, ", max_duration_ms_per_chat", []any{60_000})
	defer cleanup()
	// ctx 是当前测试使用的上下文。
	ctx := context.Background()
	// cfg 是账号的完整 AI 设置，用于构造预算钩子。
	cfg, err := store.AIReply.Get(ctx, "cid")
	if err != nil {
		t.Fatal(err)
	}
	// handler 捕获引擎日志，以便断言告警内容。
	handler := &captureWarnHandler{}
	// hook 是被测的预算钩子，使用捕获型日志器。
	hook := newAIBudgetHook(store, slog.New(handler), "cid", cfg, budgetChatMsg("chat1", "msg-1", "能便宜点吗"))
	if hook == nil {
		t.Fatal("budget hook must be built when limits are set")
	}
	// settle 是成功预留后得到的结算函数；预留本身必须在数据库可用时完成。
	settle, err := hook.BeforeAttempt(ctx)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	// 关闭数据库连接池，使随后的结算必然失败且不会挂起。
	if err := store.DB.Close(); err != nil {
		t.Fatal(err)
	}
	// 结算失败不得 panic；失败原因由告警体现。
	settle(100)
	if len(handler.records) != 1 {
		t.Fatalf("settle failure must log exactly one warning, got %d", len(handler.records))
	}
	// record 是捕获到的唯一日志记录。
	record := handler.records[0]
	if record.Level != slog.LevelWarn {
		t.Fatalf("settle failure must be logged at Warn, got %v", record.Level)
	}
	// attrMap 收集日志属性，用于核对账号字段存在且不含密钥。
	attrMap := map[string]string{}
	record.Attrs(func(a slog.Attr) bool {
		attrMap[a.Key] = a.Value.String()
		return true
	})
	if attrMap["account"] != "cid" {
		t.Fatalf("warning must identify the account, attrs=%v", attrMap)
	}
	if attrMap["error"] == "" {
		t.Fatal("warning must carry the settle error")
	}
	// 日志中绝不能出现账号的 AI API Key；它已由 newAIBudgetStore 写入系统设置。
	for _, value := range attrMap {
		if strings.Contains(value, "sk-test") {
			t.Fatalf("warning must not leak the AI API key: %q", value)
		}
	}
}

// roundTripFunc 把函数适配为 http.RoundTripper，供 transport 测试使用。
type roundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip 执行底层函数。
func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
