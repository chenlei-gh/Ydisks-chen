package adapter

import (
	"context"
	"strconv"
	"strings"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
	"xianyu-go/internal/notify"
)

// managedAppliedNoticeFixture 是一条托管改价生效事实：180 元降到 162 元。
func managedAppliedNoticeFixture() resaleapp.ManagedAppliedNotice {
	return resaleapp.ManagedAppliedNotice{
		UserID:           7,
		PurchaseID:       31,
		CookieID:         "cid",
		ItemID:           "item-9",
		BeforePriceCents: 18000,
		AfterPriceCents:  16200,
		AppliedAtUnix:    1700000000,
	}
}

// managedCircuitNoticeFixture 是一条托管熔断事实。
func managedCircuitNoticeFixture() resaleapp.ManagedCircuitNotice {
	return resaleapp.ManagedCircuitNotice{
		UserID:            7,
		CookieID:          "cid",
		Reason:            "连续 3 次预检失败",
		TriggerPurchaseID: 31,
		TrippedAtUnix:     1700000123,
	}
}

// TestNewResaleManagedRepriceNotifierNilReturnsUnboxedNil 验证通知器为 nil 时构造器返回未装箱的 nil 接口。
// 若返回装箱的空指针，应用层的「接口 == nil」判空会失效，导致对空指针调用方法。
func TestNewResaleManagedRepriceNotifierNilReturnsUnboxedNil(t *testing.T) {
	// notifier 是传入 nil 通知器得到的端口。
	notifier := NewResaleManagedRepriceNotifier(nil)
	if notifier != nil {
		t.Fatalf("nil 通知器必须返回未装箱的 nil 接口，got %#v", notifier)
	}
	if NewResaleManagedRepriceNotifier(nil) != nil {
		t.Fatalf("构造器直接比较也必须为 nil")
	}
}

// TestResaleManagedRepriceNotifierDegradesWhenMissing 验证空指针适配器与内部通知器缺失时两个方法都安全返回 nil。
// 通知是可降级旁路，绝不能阻断托管改价与熔断事实的持久化。
func TestResaleManagedRepriceNotifierDegradesWhenMissing(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// nilAdapter 是空指针适配器，调用必须安全返回 nil。
	var nilAdapter *resaleManagedRepriceNotifier
	// appliedErr 是空指针适配器发送生效告知的错误，必须为 nil。
	if appliedErr := nilAdapter.NotifyManagedApplied(ctx, managedAppliedNoticeFixture()); appliedErr != nil {
		t.Fatalf("空指针适配器发送生效告知应返回 nil，got %v", appliedErr)
	}
	// circuitErr 是空指针适配器发送熔断告警的错误，必须为 nil。
	if circuitErr := nilAdapter.NotifyManagedCircuit(ctx, managedCircuitNoticeFixture()); circuitErr != nil {
		t.Fatalf("空指针适配器发送熔断告警应返回 nil，got %v", circuitErr)
	}
	// emptyAdapter 是内部通知器缺失的适配器。
	emptyAdapter := &resaleManagedRepriceNotifier{}
	// emptyAppliedErr 是内部通知器缺失时发送生效告知的错误，必须为 nil。
	if emptyAppliedErr := emptyAdapter.NotifyManagedApplied(ctx, managedAppliedNoticeFixture()); emptyAppliedErr != nil {
		t.Fatalf("内部通知器缺失应返回 nil，got %v", emptyAppliedErr)
	}
	// emptyCircuitErr 是内部通知器缺失时发送熔断告警的错误，必须为 nil。
	if emptyCircuitErr := emptyAdapter.NotifyManagedCircuit(ctx, managedCircuitNoticeFixture()); emptyCircuitErr != nil {
		t.Fatalf("内部通知器缺失应返回 nil，got %v", emptyCircuitErr)
	}
}

// startManagedNotifyWorker 启动替身通知器的 outbox worker 并在测试结束时回收。
// 生产形态下 worker 始终运行，业务通知只写 outbox 不做同步网络发送；未启动时 NotifyEvent 会退化为同步直发，
// 那不是本适配器的生产路径，所以需要显式启动 worker 才能验证入队事实。
// t 是当前测试；notifier 是接入替身仓储的通知器；返回值是用于在测试结束时关闭 worker 的函数。
func startManagedNotifyWorker(t *testing.T, notifier *notify.Notifier) {
	t.Helper()
	// ctx、cancel 控制 worker 生命周期。
	ctx, cancel := context.WithCancel(context.Background())
	notifier.Start(ctx)
	t.Cleanup(func() {
		cancel()
		notifier.Wait()
	})
}

// TestResaleManagedRepriceNotifierAppliedEnqueuesBusinessEvent 验证改价生效告知以业务类别入队，正文含商品标识与元价格、不含凭证。
func TestResaleManagedRepriceNotifierAppliedEnqueuesBusinessEvent(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是预置订阅业务类别的通知仓储替身。
	repository := &adapterReconcileNotifyRepository{
		channels: []db.NotificationChannel{{ID: 9, Name: "测试渠道", Type: "webhook", Config: "{}", EventTypes: `["automation_order_created"]`, UserID: 7}},
	}
	// workerNotifier 是接入替身仓储并启动 outbox worker 的底层通知器。
	workerNotifier := notify.NewWithRepository("cid", repository, adapterReconcileQuietLogger())
	startManagedNotifyWorker(t, workerNotifier)
	// notifier 是接入该底层通知器的适配器。
	notifier := NewResaleManagedRepriceNotifier(workerNotifier)

	// appliedErr 是发送生效告知的错误，必须为 nil。
	if appliedErr := notifier.NotifyManagedApplied(ctx, managedAppliedNoticeFixture()); appliedErr != nil {
		t.Fatalf("发送生效告知应返回 nil，got %v", appliedErr)
	}
	if len(repository.enqueued) != 1 {
		t.Fatalf("必须恰好入队一条，got %d", len(repository.enqueued))
	}
	// message 是唯一入队记录。
	message := repository.enqueued[0]
	if message.EventType != resaleManagedAppliedEventType || message.ChannelID != 9 {
		t.Fatalf("生效告知必须使用业务类别并投递到订阅渠道，got %+v", message)
	}
	if message.EventType == notify.EventManualInterventionRequired {
		t.Fatalf("改价生效不是人工处理事项，不得占用人工处理类别")
	}
	// body 是格式化正文，用于核对价格与标识。
	body := formatResaleManagedAppliedBody(managedAppliedNoticeFixture())
	// want 是当前遍历的必含片段。
	for _, want := range []string{"item-9", resaleapp.FormatCents(18000), resaleapp.FormatCents(16200)} {
		if !strings.Contains(body, want) {
			t.Fatalf("正文必须包含 %q，got %q", want, body)
		}
	}
	if !strings.Contains(message.Body, "162") {
		t.Fatalf("入队正文必须含改后价格，got %q", message.Body)
	}
}

// TestResaleManagedRepriceNotifierCircuitUsesManualIntervention 验证熔断告警走「需要人工处理」独立类别，
// 幂等键由触发时间与采购单派生且稳定，正文含采购单、固定原因与复位指引，不含凭证。
func TestResaleManagedRepriceNotifierCircuitUsesManualIntervention(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是预置只订阅人工处理类别的通知仓储替身。
	repository := &adapterReconcileNotifyRepository{
		channels: []db.NotificationChannel{{ID: 9, Name: "测试渠道", Type: "webhook", Config: "{}", EventTypes: `["manual_intervention_required"]`, UserID: 7}},
	}
	// notifier 是接入替身仓储的适配器。
	notifier := NewResaleManagedRepriceNotifier(notify.NewWithRepository("cid", repository, adapterReconcileQuietLogger()))

	// circuitErr 是发送熔断告警的错误，必须为 nil。
	if circuitErr := notifier.NotifyManagedCircuit(ctx, managedCircuitNoticeFixture()); circuitErr != nil {
		t.Fatalf("发送熔断告警应返回 nil，got %v", circuitErr)
	}
	if len(repository.enqueued) != 1 {
		t.Fatalf("必须恰好入队一条，got %d", len(repository.enqueued))
	}
	// message 是唯一入队记录。
	message := repository.enqueued[0]
	if message.EventType != notify.EventManualInterventionRequired {
		t.Fatalf("熔断必须使用人工处理独立类别，got %q", message.EventType)
	}
	// wantKey 是由触发时间与采购单派生的期望幂等键。
	wantKey := "managed-circuit-1700000123-31"
	if message.IdempotencyKey != wantKey {
		t.Fatalf("幂等键不符: got %q want %q", message.IdempotencyKey, wantKey)
	}
	// want 是当前遍历的必含片段。
	for _, want := range []string{"31", resaleManagedCircuitAction, "连续 3 次预检失败"} {
		if !strings.Contains(message.Body, want) {
			t.Fatalf("正文必须包含 %q，got %q", want, message.Body)
		}
	}
	if strings.Contains(message.Body+message.IdempotencyKey, "unb=") {
		t.Fatalf("通知不得包含凭证")
	}
}

// TestResaleManagedRepriceNotifierCircuitIdempotentPerTrip 验证同一次熔断重复调用得到同一幂等键，不同触发时间得到不同键。
func TestResaleManagedRepriceNotifierCircuitIdempotentPerTrip(t *testing.T) {
	// notice 是熔断事实。
	notice := managedCircuitNoticeFixture()
	// first、second 是同一事实两次生成的幂等键，必须相同。
	first, second := formatResaleManagedCircuitKey(notice), formatResaleManagedCircuitKey(notice)
	if first != second {
		t.Fatalf("同一熔断必须得到稳定幂等键: %q vs %q", first, second)
	}
	// another 是触发时间不同的另一次熔断，幂等键必须不同。
	another := notice
	another.TrippedAtUnix++
	if formatResaleManagedCircuitKey(another) == first {
		t.Fatalf("不同触发时间的熔断必须得到不同幂等键")
	}
	if !strings.HasPrefix(first, "managed-circuit-"+strconv.FormatInt(notice.TrippedAtUnix, 10)+"-") {
		t.Fatalf("幂等键必须由触发时间与前缀构成，got %q", first)
	}
}

// TestResaleManagedRepriceNotifierCircuitFallsBackReason 验证熔断原因为空时回退固定安全文案，通知永远说明为什么停止。
func TestResaleManagedRepriceNotifierCircuitFallsBackReason(t *testing.T) {
	// repository 是通知仓储替身。
	repository := &adapterReconcileNotifyRepository{
		channels: []db.NotificationChannel{{ID: 9, Name: "测试渠道", Type: "webhook", Config: "{}", EventTypes: `["manual_intervention_required"]`, UserID: 7}},
	}
	// notifier 是接入替身仓储的适配器。
	notifier := NewResaleManagedRepriceNotifier(notify.NewWithRepository("cid", repository, adapterReconcileQuietLogger()))
	// notice 是原因为空的熔断事实。
	notice := managedCircuitNoticeFixture()
	notice.Reason = "   "

	// circuitErr 是发送熔断告警的错误，必须为 nil。
	if circuitErr := notifier.NotifyManagedCircuit(context.Background(), notice); circuitErr != nil {
		t.Fatalf("发送熔断告警应返回 nil，got %v", circuitErr)
	}
	if len(repository.enqueued) != 1 {
		t.Fatalf("必须恰好入队一条，got %d", len(repository.enqueued))
	}
	if !strings.Contains(repository.enqueued[0].Body, resaleManagedCircuitReason) {
		t.Fatalf("原因为空时必须回退固定文案，got %q", repository.enqueued[0].Body)
	}
}

// TestResaleManagedRepriceNotifierNoChannelsIsSafe 验证接入真实通知器但没有绑定渠道时安全返回，不 panic。
func TestResaleManagedRepriceNotifierNoChannelsIsSafe(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// notifier 是接入真实通知器但没有绑定渠道的适配器。
	notifier := NewResaleManagedRepriceNotifier(notify.New("cid", store, nil))

	// appliedErr、circuitErr 分别是两类通知的发送结果，无渠道时都必须为 nil。
	if appliedErr := notifier.NotifyManagedApplied(context.Background(), managedAppliedNoticeFixture()); appliedErr != nil {
		t.Fatalf("无渠道时生效告知应返回 nil，got %v", appliedErr)
	}
	// circuitErr 是无渠道时发送熔断告警的错误，必须为 nil。
	if circuitErr := notifier.NotifyManagedCircuit(context.Background(), managedCircuitNoticeFixture()); circuitErr != nil {
		t.Fatalf("无渠道时熔断告警应返回 nil，got %v", circuitErr)
	}
}
