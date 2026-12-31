package engine

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
)

// newReversePricingTestLogger 构造丢弃输出的测试日志器，避免预期内告警干扰测试输出。
func newReversePricingTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// fakeAIReversePricer 记录旁路调用收到的上下文与任务，并可配置阻塞至上下文取消后返回。
type fakeAIReversePricer struct {
	// mu 保护 calls 与 tasks，允许多个测试 goroutine 安全读取。
	mu sync.Mutex
	// calls 统计 HandleAIReversePricing 被调用的次数。
	calls int
	// tasks 保存每次调用收到的任务快照。
	tasks []automation.Task
	// handled 是替身返回的接管标记。
	handled bool
	// err 是替身返回的错误。
	err error
	// waitCtx 为真时阻塞直到传入 ctx 被取消再返回，用于验证生命周期取消传播。
	waitCtx bool
	// started 在替身进入调用时关闭一次，供测试同步等待旁路已进入外部调用。
	started chan struct{}
	// startOnce 保证 started 只关闭一次。
	startOnce sync.Once
	// onCall 是进入替身时同步执行的钩子（例如核对报价已落库）。
	onCall func()
}

// HandleAIReversePricing 实现 AIReversePricer 接口，记录入参并按配置阻塞或返回。
func (f *fakeAIReversePricer) HandleAIReversePricing(ctx context.Context, task automation.Task) (bool, error) {
	f.mu.Lock()
	f.calls++
	f.tasks = append(f.tasks, task)
	f.mu.Unlock()
	if f.started != nil {
		f.startOnce.Do(func() { close(f.started) })
	}
	if f.onCall != nil {
		f.onCall()
	}
	if f.waitCtx {
		<-ctx.Done()
	}
	return f.handled, f.err
}

// snapshotCalls 返回替身累计收到的调用次数与任务副本。
func (f *fakeAIReversePricer) snapshotCalls() (int, []automation.Task) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// copied 是任务切片的独立副本，避免调用方读取时与后续写入共享底层数组。
	copied := append([]automation.Task(nil), f.tasks...)
	return f.calls, copied
}

// stubReplyDelivery 按固定结果返回回复发送确认，用于隔离聊天平台投递。
type stubReplyDelivery struct {
	// result 是 SendReply 固定返回的分段确认结果。
	result ReplySendResult
}

// SendReply 返回预设的投递确认结果，不发起任何网络请求。
func (s stubReplyDelivery) SendReply(context.Context, ReplyMessage) (ReplySendResult, error) {
	return s.result, nil
}

// TestTriggerAIReversePricingRejectsUnacceptedLifecycleTask 验证账号生命周期拒绝接纳新任务（accepted=false）时绝不启动旁路。
// 该用例直接锁定 `if !accepted` 守卫（变异测试 #4 目标），即使 Context 与 finish 均非 nil 也不得调用评估器或 finish。
func TestTriggerAIReversePricingRejectsUnacceptedLifecycleTask(t *testing.T) {
	// pricer 若被错误调用会记录调用次数。
	pricer := &fakeAIReversePricer{}
	// finishCalls 统计 finish 回调被执行的次数。
	var finishCalls atomic.Int32
	// r 构造一个 beginTask 返回非 nil Context/finish 但 accepted=false 的回复服务。
	r := &ReplyService{
		cookieID:      "cid",
		logger:        newReversePricingTestLogger(),
		reversePricer: pricer,
		beginTask: func() (context.Context, func(), bool) {
			return context.Background(), func() { finishCalls.Add(1) }, false
		},
	}
	r.triggerAIReversePricing(ChatMessage{ChatID: "chat-1", SenderUserID: "buyer-1", ItemID: "item-1"})
	// calls 是同步返回后替身的累计调用次数；旁路若误启动也会先增加计数或在短等待后暴露。
	time.Sleep(20 * time.Millisecond)
	// calls 是静默等待 20ms 后代理收到的调用次数，应为 0。
	calls, _ := pricer.snapshotCalls()
	if calls != 0 || finishCalls.Load() != 0 {
		t.Fatalf("accepted=false 时不得启动旁路: calls=%d finish=%d", calls, finishCalls.Load())
	}
}

// TestTriggerAIReversePricingGuards 验证 nil 接收者、未装配依赖与不完整任务句柄均安全早退。
func TestTriggerAIReversePricingGuards(t *testing.T) {
	// nilReply 验证 nil 接收者安全返回不 panic。
	var nilReply *ReplyService
	nilReply.triggerAIReversePricing(ChatMessage{})
	// pricer 用于验证未满足前置条件时零调用。
	pricer := &fakeAIReversePricer{}
	// nilPricerReply 未装配 reversePricer。
	nilPricerReply := &ReplyService{beginTask: func() (context.Context, func(), bool) { return context.Background(), func() {}, true }}
	nilPricerReply.triggerAIReversePricing(ChatMessage{})
	// nilBeginReply 未装配 beginTask。
	nilBeginReply := &ReplyService{reversePricer: pricer}
	nilBeginReply.triggerAIReversePricing(ChatMessage{})
	// nilCtxReply 在 accepted=true 但 taskCtx 为 nil 时安全早退且不调用 finish。
	nilCtxFinishCalled := false
	// nilCtxReply 模拟 beginTask 返回 accepted=true 但 taskCtx 为 nil 的异常契约输入。
	nilCtxReply := &ReplyService{reversePricer: pricer, beginTask: func() (context.Context, func(), bool) {
		return nil, func() { nilCtxFinishCalled = true }, true
	}}
	nilCtxReply.triggerAIReversePricing(ChatMessage{})
	// nilFinishReply 在 accepted=true 但 finish 为 nil 时安全早退。
	nilFinishReply := &ReplyService{reversePricer: pricer, beginTask: func() (context.Context, func(), bool) {
		return context.Background(), nil, true
	}}
	nilFinishReply.triggerAIReversePricing(ChatMessage{})
	time.Sleep(20 * time.Millisecond)
	// calls 是全部防御分支结束后的替身调用总数，必须保持为 0。
	calls, _ := pricer.snapshotCalls()
	if calls != 0 || nilCtxFinishCalled {
		t.Fatalf("防御分支不得调用评估器或非法 finish: calls=%d nilCtxFinish=%v", calls, nilCtxFinishCalled)
	}
}

// TestTriggerAIReversePricingDispatchesExpectedTask 验证旁路任务字段映射正确、finish 恰好调用一次且评估错误不外抛。
func TestTriggerAIReversePricingDispatchesExpectedTask(t *testing.T) {
	// pricer 返回错误以验证错误只在旁路内部记日志、不影响调用方。
	pricer := &fakeAIReversePricer{handled: true, err: errors.New("模拟改价结果不确定"), started: make(chan struct{})}
	// finishCalls 统计 finish 回调次数。
	var finishCalls atomic.Int32
	// taskCtx 是模拟账号运行期派生的可取消上下文。
	taskCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// r 是装配了可执行 finish 的测试回复服务。
	r := &ReplyService{
		cookieID:      "cookie-9",
		logger:        newReversePricingTestLogger(),
		reversePricer: pricer,
		beginTask:     func() (context.Context, func(), bool) { return taskCtx, func() { finishCalls.Add(1) }, true },
	}
	// m 是触发报价回复的买家消息，提供会话、买家与商品三项标识。
	m := ChatMessage{ChatID: "chat-9", SenderUserID: "buyer-9", ItemID: "item-9"}
	r.triggerAIReversePricing(m)
	select {
	case <-pricer.started:
	case <-time.After(2 * time.Second):
		t.Fatal("旁路评估未在限定时间内启动")
	}
	// 给 defer finish 留出执行窗口，再核对计数与字段。
	deadline := time.Now().Add(2 * time.Second)
	for finishCalls.Load() != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	// calls、tasks 是副本中读出的实际调用次数与任务列表，用于逐字段核对契约。
	calls, tasks := pricer.snapshotCalls()
	if calls != 1 || finishCalls.Load() != 1 {
		t.Fatalf("旁路应恰好调用一次且 finish 一次: calls=%d finish=%d", calls, finishCalls.Load())
	}
	// got 是旁路实际构造的自动化任务。
	got := tasks[0]
	if got.Source != "ws" || got.AccountID != "cookie-9" || got.TriggerType != automation.TriggerAIQuoteSent ||
		got.ChatID != "chat-9" || got.BuyerID != "buyer-9" || got.ItemID != "item-9" || got.OrderID != "" || got.CookieStr != "" {
		t.Fatalf("旁路任务字段不符合契约: %+v", got)
	}
}

// TestTriggerAIReversePricingCancelsAndJoinsOnAccountStop 验证账号停止取消 runtimeCtx 后旁路退出并由 waitContext 收束。
func TestTriggerAIReversePricingCancelsAndJoinsOnAccountStop(t *testing.T) {
	// pricer 阻塞在 ctx.Done，只有收到账号停止取消信号才会返回。
	pricer := &fakeAIReversePricer{waitCtx: true, started: make(chan struct{})}
	// lifecycle 模拟已 start 且允许接纳任务的账号生命周期。
	lifecycle := &accountLifecycle{}
	// runtimeCtx、cancelRuntime 是模拟账号 Run 创建的运行上下文及其取消器，用例结束时延迟取消。
	runtimeCtx, cancelRuntime := context.WithCancel(context.Background())
	defer cancelRuntime()
	if !lifecycle.start(runtimeCtx, cancelRuntime) {
		t.Fatal("生命周期 start 应成功")
	}
	// r 是绑定该账号生命周期 beginTask 的回复服务。
	r := &ReplyService{
		cookieID:      "cid-stop",
		logger:        newReversePricingTestLogger(),
		reversePricer: pricer,
		beginTask:     lifecycle.beginTask,
	}
	r.triggerAIReversePricing(ChatMessage{ChatID: "chat-stop", SenderUserID: "buyer-stop", ItemID: "item-stop"})
	select {
	case <-pricer.started:
	case <-time.After(2 * time.Second):
		t.Fatal("旁路未进入阻塞调用")
	}
	// 通过生命周期停止入口关闭 accepting 并取得取消函数，与 Account.StopContext 行为一致。
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer stopCancel()
	// stopFn、shouldStop、stopErr 是生命周期 stopContext 返回的取消函数、首次停止标记与错误。
	stopFn, shouldStop, stopErr := lifecycle.stopContext(stopCtx)
	if stopErr != nil || !shouldStop || stopFn == nil {
		t.Fatalf("stopContext 应首次成功: shouldStop=%v err=%v", shouldStop, stopErr)
	}
	stopFn()
	if !lifecycle.waitContext(stopCtx) {
		t.Fatal("取消账号运行上下文后 waitContext 未在超时内收束旁路任务")
	}
	// 停止完成后再次触发必须被 beginTask 拒绝。
	r.triggerAIReversePricing(ChatMessage{ChatID: "chat-stop-2"})
	// calls 是停止后累计调用次数，必须仍为 1。
	calls, _ := pricer.snapshotCalls()
	if calls != 1 {
		t.Fatalf("账号停止后不得再接纳旁路任务: calls=%d", calls)
	}
}

// TestAccountNewInjectsReversePricerIntoReplyService 验证 engine.Config 的 AIReversePricer 仅在装配完整回复服务时注入。
func TestAccountNewInjectsReversePricerIntoReplyService(t *testing.T) {
	// store、cleanup 是隔离 SQLite 测试库。
	store, cleanup := newReplyStore(t)
	defer cleanup()
	// pricer 是带落库可见性回调的反向改价替身。
	pricer := &fakeAIReversePricer{}
	// withReply 同时装配 ReplyDelivery 与 AIReversePricer，应把旁路依赖和生命周期 beginTask 写入 ReplyService。
	withReply := New(Config{CookieID: "cid", Store: store, ReplyDelivery: stubReplyDelivery{}, AIReversePricer: pricer, Logger: newReversePricingTestLogger()})
	if withReply.reply == nil || withReply.reply.reversePricer != pricer || withReply.reply.beginTask == nil {
		t.Fatal("Account.New 未正确注入反向改价端口或 beginTask")
	}
	// withoutDelivery 未装配 ReplyDelivery 时 reply 为 nil，不启用自动回复也不挂旁路。
	withoutDelivery := New(Config{CookieID: "cid", Store: store, AIReversePricer: pricer, Logger: newReversePricingTestLogger()})
	if withoutDelivery.reply != nil {
		t.Fatal("未装配 ReplyDelivery 时不得构造 ReplyService")
	}
	// nilPricer 表示未提供旁路端口的兼容配置。
	nilPricer := New(Config{CookieID: "cid", Store: store, ReplyDelivery: stubReplyDelivery{}, Logger: newReversePricingTestLogger()})
	if nilPricer.reply == nil || nilPricer.reply.reversePricer != nil {
		t.Fatal("未配置 AIReversePricer 时 ReplyService.reversePricer 应为 nil")
	}
}

// TestReplyHandleWithDeliveryTriggersReversePricingAfterQuoteSaved 覆盖报价发送并落库后触发的全部分支。
func TestReplyHandleWithDeliveryTriggersReversePricingAfterQuoteSaved(t *testing.T) {
	// store、cleanup 提供真实 SQLite 仓储，确保 ReplacePendingQuote 是真实数据库写入。
	store, cleanup := newReplyStore(t)
	defer cleanup()
	// ctx 是本用例所有数据库操作共用的上下文。
	ctx := context.Background()
	// quoteVisibleAtCall 记录旁路回调内查询报价表的落库可见性，跨 goroutine 原子读写。
	var quoteVisibleAtCall atomic.Bool
	// pricer 会在被调用时同步查询报价表，验证触发发生在 ReplacePendingQuote 之后。
	pricer := &fakeAIReversePricer{handled: false, onCall: func() {
		// id、err 查询刚落库的待领取报价主键。
		id, err := store.AIReply.LatestPendingQuoteID(ctx, "cid", "chat-q", "buyer1", "item-q", time.Now().UTC().Unix())
		if err == nil && id > 0 {
			quoteVisibleAtCall.Store(true)
		}
	}}
	// finishedCount 统计旁路 goroutine 执行 defer finish 的次数，只有回调与评估全部返回后才会递增。
	var finishedCount atomic.Int32
	// r 构造挂载了旁路端口的回复服务；beginTask 直接给非取消上下文并同步回收。
	r := NewReplyService("cid", store, stubReplyDelivery{result: ReplySendResult{TextSent: true}}, nil, nil, newReversePricingTestLogger())
	r.reversePricer = pricer
	r.beginTask = func() (context.Context, func(), bool) { return ctx, func() { finishedCount.Add(1) }, true }

	// m 是带完整四维事实的买家咨询消息。
	m := ChatMessage{AccountID: "cid", ChatID: "chat-q", SenderUserID: "buyer1", ItemID: "item-q", Text: "便宜点"}
	// okRes 是合法 AI 报价回复；文案避免触发承诺安全阀。
	okRes := &ReplyResult{Text: "可以按 99 元给你", Source: aiReplySource, AutoPriceQuote: &AIPriceQuoteProposal{PriceCents: 9900}}
	// err 是合法 AI 报价回复投递的返回错误，应为 nil。
	if err := r.handleWithDelivery(ctx, m, okRes, db.DefaultReplyRecord{}); err != nil {
		t.Fatalf("AI 报价回复投递应成功: %v", err)
	}
	waitReversePricingFinished(t, &finishedCount, 1)
	if !quoteVisibleAtCall.Load() {
		t.Fatal("反向改价触发时报价必须已经落库")
	}

	// 负例 1：非 AI 来源（如关键词回复）即使带报价也不触发反向改价。
	nonAI := &ReplyResult{Text: "固定话术 99 元", Source: "关键词", AutoPriceQuote: &AIPriceQuoteProposal{PriceCents: 9900}}
	// err 是非 AI 来源回复投递的返回错误，应为 nil。
	if err := r.handleWithDelivery(ctx, m, nonAI, db.DefaultReplyRecord{}); err != nil {
		t.Fatalf("非 AI 回复投递失败: %v", err)
	}
	// 负例 2：没有可执行报价（sendQuote == nil）时不触发。
	noQuote := &ReplyResult{Text: "暂时没有优惠", Source: aiReplySource}
	// err 是无报价 AI 回复投递的返回错误，应为 nil。
	if err := r.handleWithDelivery(ctx, m, noQuote, db.DefaultReplyRecord{}); err != nil {
		t.Fatalf("无报价 AI 回复投递失败: %v", err)
	}
	// 负例 3：缺少会话标识时已有守卫拦截，不触发。
	noChat := m
	noChat.ChatID = ""
	// err 是缺会话标识报价回复投递的返回错误，应为 nil。
	if err := r.handleWithDelivery(ctx, noChat, okRes, db.DefaultReplyRecord{}); err != nil {
		t.Fatalf("缺会话标识回复投递失败: %v", err)
	}
	// 负例 4：平台未确认文字发送成功（TextSent=false）时不落报价也不触发。
	r.delivery = stubReplyDelivery{result: ReplySendResult{TextSent: false}}
	// err 是平台未确认发送成功时投递的返回错误；不采用延迟成功路径故应为 nil。
	if err := r.handleWithDelivery(ctx, m, okRes, db.DefaultReplyRecord{}); err != nil {
		t.Fatalf("TextSent=false 投递不应报错: %v", err)
	}
	// 确认上述 4 个负例均未增加旁路调用次数。
	time.Sleep(30 * time.Millisecond)
	// callsAfterNegatives 是 4 个负例后的旁路累计调用次数。
	callsAfterNegatives, _ := pricer.snapshotCalls()
	if callsAfterNegatives != 1 {
		t.Fatalf("非触发分支不得调用旁路: calls=%d want=1", callsAfterNegatives)
	}

	// 负例 5：ReplacePendingQuote 失败（删除报价表使其写入失败）时直接返回错误，绝不触发反向改价。
	r.delivery = stubReplyDelivery{result: ReplySendResult{TextSent: true}}
	// err 是删除 ai_bargain_quotes 表以模拟报价落库失败的执行错误。
	if _, err := store.DB.ExecContext(ctx, `DROP TABLE ai_bargain_quotes`); err != nil {
		t.Fatalf("删除报价表失败: %v", err)
	}
	// err 是报价表不存在时投递报价回复应返回的错误，必须非 nil。
	if err := r.handleWithDelivery(ctx, m, okRes, db.DefaultReplyRecord{}); err == nil {
		t.Fatal("报价落库失败必须返回错误")
	}
	time.Sleep(30 * time.Millisecond)
	// finalCalls 是报价落库失败用例后的旁路调用次数。
	finalCalls, _ := pricer.snapshotCalls()
	if finalCalls != 1 {
		t.Fatalf("报价落库失败时不得触发反向改价: calls=%d", finalCalls)
	}
}

// waitReversePricingFinished 在限定时间内等待旁路 goroutine 的 finish 收尾次数达到期望值，确保回调已执行完毕。
func waitReversePricingFinished(t *testing.T, finished *atomic.Int32, want int32) {
	t.Helper()
	// deadline 是最长等待截止时间，防止异步断言死等。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		// done 是当前已完成收尾的旁路数量，用于判断是否满足同步条件。
		done := finished.Load()
		if done >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待旁路收尾超时: got=%d want=%d", finished.Load(), want)
}
