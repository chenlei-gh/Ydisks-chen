package resale

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// fakeManagedCircuitState 是单次账号熔断查询应返回的记录、存在性与故障组合。
type fakeManagedCircuitState struct {
	// circuit 是本次查询的持久熔断记录。
	circuit ManagedCircuit
	// found 表示本次查询是否命中持久记录。
	found bool
	// err 是本次查询故障。
	err error
}

// fakeManagedStore 是可编排设置、策略与账号熔断行为的本地持久化替身，不访问数据库或平台。
type fakeManagedStore struct {
	// setting 是全局托管开关的默认文本。
	setting string
	// settingValues 非空时按读取顺序提供开关值，用于平台前关闭开关的复核场景。
	settingValues []string
	// settingErr 是设置读取的默认故障。
	settingErr error
	// settingErrs 非空时按读取顺序提供开关故障，用于首次预筛成功而平台前复核失败的场景。
	settingErrs []error
	// settingCalls 记录全局开关读取次数。
	settingCalls int
	// setValues 记录历次写入的严格开关文本。
	setValues []string
	// setErr 是设置写入故障。
	setErr error
	// views 是策略联表查询返回值。
	views []ManagedPolicyView
	// listErr 是策略列表读取故障。
	listErr error
	// listCalls 记录策略列表读取次数。
	listCalls int
	// listEnabledOnly 记录最近一次启用过滤条件。
	listEnabledOnly bool
	// listLimit 记录最近一次列表硬上限。
	listLimit int
	// getView 是单策略联表查询返回值。
	getView ManagedPolicyView
	// getErr 是单策略查询故障。
	getErr error
	// getCalls 记录单策略查询次数。
	getCalls int
	// upsertInput 捕获最近一次策略写入内容。
	upsertInput ManagedPolicy
	// upsertNow 捕获最近一次策略写入时间。
	upsertNow int64
	// upsertErr 是策略写入故障。
	upsertErr error
	// setEnabledCalls 记录单品开关更新次数。
	setEnabledCalls int
	// setEnabledValue 捕获最近一次单品开关值。
	setEnabledValue bool
	// setEnabledErr 是单品开关更新故障。
	setEnabledErr error
	// circuits 是账号熔断历史列表。
	circuits []ManagedCircuit
	// circuitsErr 是熔断历史读取故障。
	circuitsErr error
	// circuit 是当前账号持久熔断记录。
	circuit ManagedCircuit
	// circuitFound 表示当前账号是否存在持久熔断行。
	circuitFound bool
	// circuitErr 是账号熔断读取故障。
	circuitErr error
	// circuitStates 非空时按读取顺序提供熔断快照，用于预筛后复核时的状态漂移。
	circuitStates []fakeManagedCircuitState
	// circuitCalls 记录账号熔断读取次数。
	circuitCalls int
	// tripInput 捕获最近一次持久熔断写入。
	tripInput ManagedCircuit
	// tripCalls 记录持久熔断写入次数。
	tripCalls int
	// tripErr 非空时模拟熔断持久化失败且不更新持久记录。
	tripErr error
	// resetInputCookie 捕获人工复位使用的规范化账号标识。
	resetInputCookie string
	// resetNow 捕获人工复位时间。
	resetNow int64
	// resetCalls 记录人工复位次数。
	resetCalls int
	// resetErr 是人工复位故障。
	resetErr error
	// owned 是账号归属判定结果。
	owned bool
	// ownedErr 是账号归属查询故障。
	ownedErr error
	// ownedCalls 记录账号归属查询次数。
	ownedCalls int
}

// GetManagedSetting 返回按次序编排的全局开关文本；key 是应用层固定设置键，userID 限定归属。
func (f *fakeManagedStore) GetManagedSetting(_ context.Context, _ int64, _ string) (string, error) {
	f.settingCalls++
	// value 是本次读取应返回的开关文本。
	value := f.setting
	if len(f.settingValues) > 0 {
		// callIndex 将超出序列的读取收敛到末值。
		callIndex := min(f.settingCalls-1, len(f.settingValues)-1)
		value = f.settingValues[callIndex]
	}
	// err 是本次读取应返回的故障，按调用次序模拟平台前状态漂移。
	err := f.settingErr
	if len(f.settingErrs) > 0 {
		// callIndex 将超出故障序列的读取收敛到末值。
		callIndex := min(f.settingCalls-1, len(f.settingErrs)-1)
		err = f.settingErrs[callIndex]
	}
	return value, err
}

// SetManagedSetting 记录并应用全局开关；value 只能是 true 或 false 文本。
func (f *fakeManagedStore) SetManagedSetting(_ context.Context, _ int64, _, value string) error {
	f.setValues = append(f.setValues, value)
	if f.setErr == nil {
		f.setting = value
	}
	return f.setErr
}

// ListManagedPoliciesWithPurchase 返回策略副本并记录过滤条件；enabledOnly 与 limit 对应本地联表查询约束。
func (f *fakeManagedStore) ListManagedPoliciesWithPurchase(_ context.Context, _ int64, enabledOnly bool, limit int) ([]ManagedPolicyView, error) {
	f.listCalls++
	f.listEnabledOnly = enabledOnly
	f.listLimit = limit
	if f.listErr != nil {
		return nil, f.listErr
	}
	// views 是独立副本， enrich 原地更新时不会修改测试夹具。
	views := append([]ManagedPolicyView(nil), f.views...)
	return views, nil
}

// UpsertManagedPolicyRow 捕获策略写入并生成稳定主键与创建时间；nowUnix 是应用层注入时间。
func (f *fakeManagedStore) UpsertManagedPolicyRow(_ context.Context, policy ManagedPolicy, nowUnix int64) (ManagedPolicy, error) {
	f.upsertInput = policy
	f.upsertNow = nowUnix
	if f.upsertErr != nil {
		return ManagedPolicy{}, f.upsertErr
	}
	// saved 模拟数据库返回的真实主键与保留创建时间。
	saved := policy
	saved.ID = 21
	saved.CreatedAtUnix = fakeStaleNowUnix - 100
	saved.UpdatedAtUnix = nowUnix
	// viewMetadata 保留联表查询的标题、状态和参考价字段。
	viewMetadata := f.getView
	viewMetadata.Policy = saved
	if viewMetadata.Title == "" {
		viewMetadata.Title = "智能手机"
		viewMetadata.PurchaseStatus = "listed"
		viewMetadata.ListedCookieID = saved.CookieID
		viewMetadata.ListedItemID = saved.ItemID
		viewMetadata.FloorPriceCents = 6000
		viewMetadata.ReferencePriceCents = 10000
	}
	f.getView = viewMetadata
	return saved, nil
}

// GetManagedPolicyWithPurchase 返回当前单策略视图；purchaseID 是采购单主键，userID 限定归属。
func (f *fakeManagedStore) GetManagedPolicyWithPurchase(_ context.Context, _, _ int64) (ManagedPolicyView, error) {
	f.getCalls++
	return f.getView, f.getErr
}

// SetManagedPolicyEnabled 记录单品开关更新；enabled 是目标状态，nowUnix 是更新时间。
func (f *fakeManagedStore) SetManagedPolicyEnabled(_ context.Context, _, _ int64, enabled bool, _ int64) error {
	f.setEnabledCalls++
	f.setEnabledValue = enabled
	return f.setEnabledErr
}

// ListManagedCircuits 返回熔断历史副本；userID 限定归属。
func (f *fakeManagedStore) ListManagedCircuits(_ context.Context, _ int64) ([]ManagedCircuit, error) {
	if f.circuitsErr != nil {
		return nil, f.circuitsErr
	}
	// circuits 是独立副本，nil 输入保留 nil 以验证应用层非 nil 归一。
	circuits := append([]ManagedCircuit(nil), f.circuits...)
	return circuits, nil
}

// GetManagedCircuit 返回当前账号熔断快照；cookieID 是账号标识，userID 限定归属。
func (f *fakeManagedStore) GetManagedCircuit(_ context.Context, _ int64, _ string) (ManagedCircuit, bool, error) {
	f.circuitCalls++
	// circuit、found、err 是本次查询默认返回的持久熔断快照。
	circuit, found, err := f.circuit, f.circuitFound, f.circuitErr
	if len(f.circuitStates) > 0 {
		// callIndex 将超出序列的查询收敛到末值。
		callIndex := min(f.circuitCalls-1, len(f.circuitStates)-1)
		// state 是本次调用编排的独立熔断快照。
		state := f.circuitStates[callIndex]
		circuit, found, err = state.circuit, state.found, state.err
	}
	return circuit, found, err
}

// TripManagedCircuit 记录并在成功时持久化账号熔断；circuit 是本次触发事实。
func (f *fakeManagedStore) TripManagedCircuit(_ context.Context, circuit ManagedCircuit) (ManagedCircuit, error) {
	f.tripCalls++
	f.tripInput = circuit
	if f.tripErr != nil {
		return ManagedCircuit{}, f.tripErr
	}
	// tripped 模拟落库后的账号记录并保留历史主键语义。
	tripped := circuit
	tripped.ID = 31
	tripped.UpdatedAtUnix = circuit.TrippedAtUnix
	f.circuit = tripped
	f.circuitFound = true
	f.circuits = []ManagedCircuit{tripped}
	return tripped, nil
}

// ResetManagedCircuit 模拟人工复位并保留触发原因与时间；nowUnix 是复位时间。
func (f *fakeManagedStore) ResetManagedCircuit(_ context.Context, _ int64, cookieID string, nowUnix int64) (ManagedCircuit, error) {
	f.resetCalls++
	f.resetInputCookie = cookieID
	f.resetNow = nowUnix
	if f.resetErr != nil {
		return ManagedCircuit{}, f.resetErr
	}
	// reset 以已有熔断行为基础执行幂等复位。
	reset := f.circuit
	reset.CookieID = cookieID
	reset.CircuitOpen = false
	reset.ResetAtUnix = nowUnix
	reset.UpdatedAtUnix = nowUnix
	f.circuit = reset
	f.circuitFound = true
	return reset, nil
}

// CookieOwnedByUser 返回非敏感账号归属结果；cookieID 是账号标识，userID 限定归属。
func (f *fakeManagedStore) CookieOwnedByUser(_ context.Context, _ int64, _ string) (bool, error) {
	f.ownedCalls++
	return f.owned, f.ownedErr
}

// fakeManagedEvents 是共享配额查询与改价审计追加的可编排替身。
type fakeManagedEvents struct {
	// lastAt 是账号最近平台联系 Unix 秒。
	lastAt int64
	// lastValues 非空时按读取顺序提供最近联系时间，用于复核时漂移。
	lastValues []int64
	// lastErr 是最近联系查询故障。
	lastErr error
	// lastCalls 记录最近联系查询次数。
	lastCalls int
	// contactCount 是近二十四小时平台联系次数。
	contactCount int
	// countValues 非空时按读取顺序提供日配额计数。
	countValues []int
	// countErr 是日配额查询故障。
	countErr error
	// countCalls 记录日配额查询次数。
	countCalls int
	// appended 保存成功追加的审计事件。
	appended []RepriceEvent
	// appendErr 是审计追加故障。
	appendErr error
}

// AppendRepriceEvent 成功时保存带主键的审计事件；event 是一次托管平台结果事实。
func (f *fakeManagedEvents) AppendRepriceEvent(_ context.Context, event RepriceEvent) (RepriceEvent, error) {
	if f.appendErr != nil {
		return RepriceEvent{}, f.appendErr
	}
	// saved 模拟数据库分配审计主键但不改写业务时间与来源。
	saved := event
	saved.ID = int64(len(f.appended) + 1)
	f.appended = append(f.appended, saved)
	return saved, nil
}

// CountPlatformContactsSince 返回按次序编排的日配额计数；sinceUnix 是二十四小时窗口起点。
func (f *fakeManagedEvents) CountPlatformContactsSince(_ context.Context, _ string, _ int64) (int, error) {
	f.countCalls++
	// count 是本次查询应返回的联系次数。
	count := f.contactCount
	if len(f.countValues) > 0 {
		// callIndex 将超出序列的查询收敛到末值。
		callIndex := min(f.countCalls-1, len(f.countValues)-1)
		count = f.countValues[callIndex]
	}
	return count, f.countErr
}

// LastPlatformContactAt 返回按次序编排的最近平台联系时间；cookieID 是账号标识。
func (f *fakeManagedEvents) LastPlatformContactAt(_ context.Context, _ string) (int64, error) {
	f.lastCalls++
	// lastAt 是本次查询应返回的联系时间。
	lastAt := f.lastAt
	if len(f.lastValues) > 0 {
		// callIndex 将超出序列的查询收敛到末值。
		callIndex := min(f.lastCalls-1, len(f.lastValues)-1)
		lastAt = f.lastValues[callIndex]
	}
	return lastAt, f.lastErr
}

// ListRepriceEvents 返回审计副本；userID 限定归属，limit 是列表上限。
func (f *fakeManagedEvents) ListRepriceEvents(_ context.Context, _ int64, _ int) ([]RepriceEvent, error) {
	// events 是独立副本，避免调用方修改审计夹具。
	events := append([]RepriceEvent(nil), f.appended...)
	return events, nil
}

// fakeManagedRepricer 捕获唯一平台调用并返回预设结果，可选 barrier 用于并发重入测试。
type fakeManagedRepricer struct {
	// result 是预设平台改价结果。
	result DraftRepriceResult
	// err 是预设平台错误。
	err error
	// calls 记录平台端口调用次数。
	calls int
	// inputs 保存每次平台调用入参。
	inputs []DraftRepriceInput
	// targets 保存每次提交目标价（分）。
	targets []int64
	// entered 非空时在平台调用进入后关闭，供并发测试同步。
	entered chan struct{}
	// release 非空时阻塞平台返回，确保另一 goroutine 与在飞轮次重叠。
	release chan struct{}
}

// RepriceDraft 记录输入并按需等待释放；newPriceCents 是应用层计算目标价。
func (f *fakeManagedRepricer) RepriceDraft(ctx context.Context, input DraftRepriceInput, newPriceCents int64) (DraftRepriceResult, error) {
	f.calls++
	f.inputs = append(f.inputs, input)
	f.targets = append(f.targets, newPriceCents)
	if f.entered != nil {
		close(f.entered)
	}
	if f.release != nil {
		select {
		case <-f.release:
		case <-ctx.Done():
			return DraftRepriceResult{}, ctx.Err()
		}
	}
	return f.result, f.err
}

// fakeManagedNotifier 捕获改价生效与账号熔断通知，不连接外部通知渠道。
type fakeManagedNotifier struct {
	// appliedErr 是生效通知故障。
	appliedErr error
	// circuitErr 是熔断通知故障。
	circuitErr error
	// appliedCalls 记录生效通知次数。
	appliedCalls int
	// circuitCalls 记录熔断通知次数。
	circuitCalls int
	// appliedNotices 保存生效通知载荷。
	appliedNotices []ManagedAppliedNotice
	// circuitNotices 保存熔断通知载荷。
	circuitNotices []ManagedCircuitNotice
}

// NotifyManagedApplied 捕获已生效通知；notice 包含平台确认的改价前后价。
func (f *fakeManagedNotifier) NotifyManagedApplied(_ context.Context, notice ManagedAppliedNotice) error {
	f.appliedCalls++
	f.appliedNotices = append(f.appliedNotices, notice)
	return f.appliedErr
}

// NotifyManagedCircuit 捕获需要人工处理的熔断通知；notice 包含固定安全原因与幂等时间。
func (f *fakeManagedNotifier) NotifyManagedCircuit(_ context.Context, notice ManagedCircuitNotice) error {
	f.circuitCalls++
	f.circuitNotices = append(f.circuitNotices, notice)
	return f.circuitErr
}

// fakeManagedFixture 聚合托管服务及全部可观测端口替身。
type fakeManagedFixture struct {
	// service 是被测托管服务。
	service *ManagedRepriceService
	// store 是设置、策略与熔断持久化替身。
	store *fakeManagedStore
	// facts 是本地商品事实替身。
	facts *fakeStaleFacts
	// samples 是本地行情替身。
	samples *fakeStaleSamples
	// repricer 是平台改价替身。
	repricer *fakeManagedRepricer
	// events 是审计与共享配额替身。
	events *fakeManagedEvents
	// notifier 是可选通知替身。
	notifier *fakeManagedNotifier
}

// fakeManagedPolicyView 返回一条身份一致、启用且可执行的默认策略联表视图。
func fakeManagedPolicyView() ManagedPolicyView {
	return ManagedPolicyView{
		Policy: ManagedPolicy{ID: 21, UserID: 7, PurchaseID: 11, CookieID: "cookie-1", ItemID: "item-1", MinPriceCents: 6000, MaxSingleDropBps: 300, MinIntervalDays: 3, Enabled: true},
		Title:  "智能手机", PurchaseStatus: "listed", ListedCookieID: "cookie-1", ListedItemID: "item-1",
		FloorPriceCents: 6000, ExpectedPriceCents: 10000, ReferencePriceCents: 10000,
	}
}

// newFakeManagedFixture 创建全局开启、单候选、配额充足且平台默认按 9700 分生效的托管夹具；notifier 可为 nil。
func newFakeManagedFixture(t *testing.T, notifier *fakeManagedNotifier) *fakeManagedFixture {
	t.Helper()
	// view 是全部本地护栏默认通过的候选。
	view := fakeManagedPolicyView()
	// store 默认无持久熔断且账号归属合法。
	store := &fakeManagedStore{setting: "true", views: []ManagedPolicyView{view}, getView: view, owned: true}
	// facts 与滞销测试共用合法在售身份和本地价格事实。
	facts := &fakeStaleFacts{
		purchase:   Purchase{ID: 11, UserID: 7, Title: "智能手机", Category: "手机", Status: "listed", ListedCookieID: "cookie-1", ListedItemID: "item-1", ExpectedPriceCents: 10000},
		floorCents: 6000, referenceCents: 10000,
	}
	// samples 默认零样本，首档回退价为 9800 分。
	samples := &fakeStaleSamples{}
	// repricer 默认返回严格降价且生效价等于默认目标 9700 分。
	repricer := &fakeManagedRepricer{result: DraftRepriceResult{BeforePriceCents: 10000, AppliedPriceCents: 9700}}
	// events 默认最近联系为零且日配额为空。
	events := &fakeManagedEvents{}
	// notifierPort 避免 nil 具体指针被转换为非 nil 接口。
	var notifierPort ManagedRepriceNotifier
	if notifier != nil {
		notifierPort = notifier
	}
	// service 使用固定时钟，所有间隔与审计时间均可重复。
	service, err := NewManagedRepriceService(store, facts, samples, repricer, events, notifierPort, func() int64 { return fakeStaleNowUnix })
	if err != nil {
		t.Fatalf("构造托管测试服务失败: %v", err)
	}
	return &fakeManagedFixture{service: service, store: store, facts: facts, samples: samples, repricer: repricer, events: events, notifier: notifier}
}

// TestManagedSettingsStrictSwitchAndErrors 验证全局开关严格等于 true、写入文本与查询错误透传。
func TestManagedSettingsStrictSwitchAndErrors(t *testing.T) {
	// tests 覆盖空值、严格真值与其它看似可真的文本。
	tests := []struct {
		// value 是持久设置原始文本。
		value string
		// want 是期望启用状态。
		want bool
	}{
		{value: "", want: false}, {value: "true", want: true}, {value: "TRUE", want: false},
		{value: "1", want: false}, {value: " true", want: false},
	}
	// testCase 是当前开关文本场景。
	for _, testCase := range tests {
		// fixture 使用独立存储，避免前次设置影响当前断言。
		fixture := newFakeManagedFixture(t, nil)
		fixture.store.setting = testCase.value
		// settings、err 保存设置聚合视图。
		// nilCtx 是刻意保持为 nil 的上下文变量，用于验证被测方法的空上下文兜底分支并避免字面量 nil 触发 SA1012。
		var nilCtx context.Context
		// settings、err 保存空上下文下全局设置读取的结果与错误。
		settings, err := fixture.service.GetManagedSettings(nilCtx, 7)
		if err != nil || settings.Enabled != testCase.want || settings.Circuits == nil {
			t.Fatalf("严格开关或 circuits 非 nil 契约不符: value=%q settings=%+v err=%v", testCase.value, settings, err)
		}
	}
	// fixture 验证写入 true 与 false 均不触碰熔断表。
	fixture := newFakeManagedFixture(t, nil)
	// err 是开启全局托管的返回错误，合法开关写入必须成功。
	if _, err := fixture.service.SetManagedEnabled(context.Background(), 7, true); err != nil {
		t.Fatalf("开启全局托管失败: %v", err)
	}
	// settings 是关闭后重新读取的设置视图。
	settings, err := fixture.service.SetManagedEnabled(context.Background(), 7, false)
	if err != nil || settings.Enabled || !reflect.DeepEqual(fixture.store.setValues, []string{"true", "false"}) {
		t.Fatalf("开关写入或回读不符: settings=%+v values=%v err=%v", settings, fixture.store.setValues, err)
	}
	if fixture.store.tripCalls != 0 || fixture.store.resetCalls != 0 {
		t.Fatal("切换全局开关不得写入熔断表")
	}
	// sentinel 是本地设置存储故障。
	sentinel := errors.New("设置存储失败")
	fixture.store.setErr = sentinel
	// err 是全局开关写入失败的原始存储错误，必须原样透传。
	if _, err := fixture.service.SetManagedEnabled(context.Background(), 7, true); !errors.Is(err, sentinel) {
		t.Fatalf("设置写入错误必须透传: %v", err)
	}
	fixture.store.setErr = nil
	fixture.store.settingErr = sentinel
	// err 是全局设置读取失败的原始存储错误，必须原样透传。
	if _, err := fixture.service.GetManagedSettings(context.Background(), 7); !errors.Is(err, sentinel) {
		t.Fatalf("设置读取错误必须透传: %v", err)
	}
	fixture.store.settingErr = nil
	fixture.store.circuitsErr = sentinel
	// err 是熔断列表读取失败的原始存储错误，必须原样透传。
	if _, err := fixture.service.GetManagedSettings(context.Background(), 7); !errors.Is(err, sentinel) {
		t.Fatalf("熔断列表错误必须透传: %v", err)
	}
}

// TestManagedListPoliciesEnrichmentAndErrors 验证列表上限、有效底价、熔断与擦亮补齐及账号消失的容忍分支。
func TestManagedListPoliciesEnrichmentAndErrors(t *testing.T) {
	// fixture 提供一条策略，持久熔断打开且擦亮状态完整。
	fixture := newFakeManagedFixture(t, nil)
	fixture.store.circuit = ManagedCircuit{CookieID: "cookie-1", CircuitOpen: true}
	fixture.store.circuitFound = true
	fixture.facts.polish = PolishStatus{Enabled: true, LastPolishAt: 1234, LastPolishDate: "2026-12-30"}
	// views、err 保存补齐后的策略列表。
	// nilCtx 是刻意保持为 nil 的上下文变量，用于验证被测方法的空上下文兜底分支并避免字面量 nil 触发 SA1012。
	var nilCtx context.Context
	// views、err 保存空上下文下策略列表读取的视图切片与错误。
	views, err := fixture.service.ListManagedPolicies(nilCtx, 7)
	if err != nil || len(views) != 1 {
		t.Fatalf("策略列表读取失败: views=%+v err=%v", views, err)
	}
	if fixture.store.listEnabledOnly || fixture.store.listLimit != 200 || !views[0].CircuitOpen || !views[0].PolishEnabled || views[0].EffectiveFloorCents != 6000 {
		t.Fatalf("策略补齐或列表参数不符: views=%+v enabledOnly=%v limit=%d", views, fixture.store.listEnabledOnly, fixture.store.listLimit)
	}
	// 用户最低托管价高于冻结底价时有效底价必须取较大值。
	fixture.store.views[0].Policy.MinPriceCents = 7000
	// raisedViews 是有效底价抬高后的列表。
	raisedViews, err := fixture.service.ListManagedPolicies(context.Background(), 7)
	if err != nil || raisedViews[0].EffectiveFloorCents != 7000 {
		t.Fatalf("有效底价未取较大值: views=%+v err=%v", raisedViews, err)
	}
	// 账号在联表后消失时所有擦亮字段必须归零且不报错。
	fixture.store.views[0].PolishEnabled = true
	fixture.store.views[0].LastPolishAt = 999
	fixture.store.views[0].LastPolishDate = "旧值"
	fixture.facts.polishErr = ErrManagedCookieNotFound
	// missingViews 是账号消失后的容忍结果。
	missingViews, err := fixture.service.ListManagedPolicies(context.Background(), 7)
	if err != nil || missingViews[0].PolishEnabled || missingViews[0].LastPolishAt != 0 || missingViews[0].LastPolishDate != "" {
		t.Fatalf("账号消失时擦亮字段必须保持零值: views=%+v err=%v", missingViews, err)
	}
	// 空账号跳过熔断和擦亮查询，空列表输出仍须非 nil。
	emptyCookieView := fakeManagedPolicyView()
	emptyCookieView.Policy.CookieID = ""
	fixture.store.views = []ManagedPolicyView{emptyCookieView}
	// beforeCircuitCalls 用于确认空账号没有新增熔断查询。
	beforeCircuitCalls := fixture.store.circuitCalls
	// err 是空账号策略列表的返回错误，空账号不得触发额外熔断查询。
	if _, err := fixture.service.ListManagedPolicies(context.Background(), 7); err != nil || fixture.store.circuitCalls != beforeCircuitCalls {
		t.Fatalf("空账号不得查询熔断或擦亮: calls=%d err=%v", fixture.store.circuitCalls, err)
	}
	fixture.store.views = nil
	// emptyViews 验证 nil 存储结果被归一为非 nil 空切片。
	emptyViews, err := fixture.service.ListManagedPolicies(context.Background(), 7)
	if err != nil || emptyViews == nil {
		t.Fatalf("空策略列表必须非 nil: views=%#v err=%v", emptyViews, err)
	}
	// sentinel 验证不可容忍的查询故障原样透传。
	sentinel := errors.New("联表查询失败")
	fixture.store.listErr = sentinel
	// err 是策略联表列表读取失败的原始错误，必须原样透传。
	if _, err := fixture.service.ListManagedPolicies(context.Background(), 7); !errors.Is(err, sentinel) {
		t.Fatalf("列表错误必须透传: %v", err)
	}
	// 恢复一条正常策略，分别验证熔断与擦亮补齐中的不可容忍错误。
	fixture.store.listErr = nil
	fixture.store.views = []ManagedPolicyView{fakeManagedPolicyView()}
	fixture.store.circuitErr = sentinel
	// err 是列表补齐熔断状态失败的原始错误，必须原样透传。
	if _, err := fixture.service.ListManagedPolicies(context.Background(), 7); !errors.Is(err, sentinel) {
		t.Fatalf("熔断补齐错误必须透传: %v", err)
	}
	fixture.store.circuitErr = nil
	fixture.facts.polishErr = sentinel
	// err 是非账号缺失的擦亮状态查询错误，不能按账号消失容忍。
	if _, err := fixture.service.ListManagedPolicies(context.Background(), 7); !errors.Is(err, sentinel) {
		t.Fatalf("非账号缺失的擦亮查询错误必须透传: %v", err)
	}
}

// TestManagedUpsertWriteAndReadErrors 验证策略写入与写后联表回读失败均原样返回且不触碰熔断表。
func TestManagedUpsertWriteAndReadErrors(t *testing.T) {
	// sentinel 是必须保留给 transport 统一映射的本地存储错误。
	sentinel := errors.New("策略持久化读取失败")
	// input 是除被测端口外全部合法的策略参数。
	input := ManagedPolicyUpsertInput{PurchaseID: 11, MinPriceCents: 6000, MaxSingleDropBps: 300, MinIntervalDays: 3, Enabled: true}
	// writeFixture 在 UpsertManagedPolicyRow 注入失败，不能继续写后回读。
	writeFixture := newFakeManagedFixture(t, nil)
	writeFixture.store.upsertErr = sentinel
	// err 是策略持久化写入失败的原始错误，失败后不得继续联表回读。
	if _, err := writeFixture.service.UpsertManagedPolicy(context.Background(), 7, input); !errors.Is(err, sentinel) || writeFixture.store.getCalls != 0 {
		t.Fatalf("策略写入错误必须透传且停止回读: err=%v getCalls=%d", err, writeFixture.store.getCalls)
	}
	// readFixture 在写入成功后模拟联表读取失败，调用方不得收到伪造成功视图。
	readFixture := newFakeManagedFixture(t, nil)
	readFixture.store.getErr = sentinel
	// err 是策略写入成功后联表回读失败的原始错误，不得伪造成功视图。
	if _, err := readFixture.service.UpsertManagedPolicy(context.Background(), 7, input); !errors.Is(err, sentinel) || readFixture.store.getCalls != 1 {
		t.Fatalf("写后回读错误必须透传: err=%v getCalls=%d", err, readFixture.store.getCalls)
	}
	if writeFixture.store.tripCalls != 0 || writeFixture.store.resetCalls != 0 || readFixture.store.tripCalls != 0 || readFixture.store.resetCalls != 0 {
		t.Fatal("策略读写错误不得写入或复位熔断")
	}
}

// TestManagedUpsertValidationAndSentinels 验证参数校验顺序、边界与采购和底价哨兵。
func TestManagedUpsertValidationAndSentinels(t *testing.T) {
	// tests 覆盖全部数值边界与最小价低于冻结底价。
	tests := []struct {
		// name 是子测试名称。
		name string
		// input 是待校验策略参数。
		input ManagedPolicyUpsertInput
		// message 是必须返回的固定校验文案。
		message string
	}{
		{name: "采购单主键非正", input: ManagedPolicyUpsertInput{}, message: "采购单主键必须为正整数"},
		{name: "最低价非正", input: ManagedPolicyUpsertInput{PurchaseID: 11}, message: "单品最低托管价必须大于 0"},
		{name: "bps为零", input: ManagedPolicyUpsertInput{PurchaseID: 11, MinPriceCents: 6000}, message: "单次最大降幅必须在 1 到 500 之间"},
		{name: "bps超过五百", input: ManagedPolicyUpsertInput{PurchaseID: 11, MinPriceCents: 6000, MaxSingleDropBps: 501}, message: "单次最大降幅必须在 1 到 500 之间"},
		{name: "间隔为零", input: ManagedPolicyUpsertInput{PurchaseID: 11, MinPriceCents: 6000, MaxSingleDropBps: 300}, message: "最小改价间隔天数必须在 1 到 30 之间"},
		{name: "间隔超过三十", input: ManagedPolicyUpsertInput{PurchaseID: 11, MinPriceCents: 6000, MaxSingleDropBps: 300, MinIntervalDays: 31}, message: "最小改价间隔天数必须在 1 到 30 之间"},
		{name: "最低价低于底价", input: ManagedPolicyUpsertInput{PurchaseID: 11, MinPriceCents: 5999, MaxSingleDropBps: 300, MinIntervalDays: 3}, message: "单品最低托管价不能低于冻结成本底价"},
	}
	// testCase 是当前非法参数场景。
	for _, testCase := range tests {
		// t.Run 以校验规则运行独立子测试。
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 默认底价 6000 分。
			fixture := newFakeManagedFixture(t, nil)
			// err 是必须为 ValidationError 的校验结果。
			_, err := fixture.service.UpsertManagedPolicy(context.Background(), 7, testCase.input)
			// validation 是从错误链提取的稳定校验类型。
			var validation *ValidationError
			if !errors.As(err, &validation) || validation.Message != testCase.message {
				t.Fatalf("参数校验错误不符: got=%v want=%q", err, testCase.message)
			}
			if fixture.store.tripCalls != 0 || fixture.store.resetCalls != 0 {
				t.Fatal("非法策略不得触碰熔断表")
			}
		})
	}
	// sentinelTests 覆盖采购身份与冻结底价的透传语义。
	sentinelTests := []struct {
		// name 是子测试名称。
		name string
		// prepare 注入当前事实故障。
		prepare func(*fakeManagedFixture)
		// want 是必须返回的错误哨兵。
		want error
	}{
		{name: "采购单不存在", prepare: func(f *fakeManagedFixture) { f.facts.purchaseErr = ErrPurchaseNotFound }, want: ErrPurchaseNotFound},
		{name: "采购单非在售", prepare: func(f *fakeManagedFixture) { f.facts.purchase.Status = "sold" }, want: ErrListedPurchaseNotListed},
		{name: "上架账号为空", prepare: func(f *fakeManagedFixture) { f.facts.purchase.ListedCookieID = " " }, want: ErrListedPurchaseNotListed},
		{name: "商品标识为空", prepare: func(f *fakeManagedFixture) { f.facts.purchase.ListedItemID = " " }, want: ErrListedItemIDMissing},
		{name: "底价不存在", prepare: func(f *fakeManagedFixture) { f.facts.floorErr = ErrNoFloor }, want: ErrNoFloor},
		{name: "底价非正", prepare: func(f *fakeManagedFixture) { f.facts.floorCents = 0 }, want: ErrListedRepriceInvalidFloor},
	}
	// testCase 是当前事实哨兵场景。
	for _, testCase := range sentinelTests {
		// t.Run 以事实错误运行独立子测试。
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本场景独占夹具。
			fixture := newFakeManagedFixture(t, nil)
			testCase.prepare(fixture)
			// input 其它数值全部合法，确保命中目标事实分支。
			input := ManagedPolicyUpsertInput{PurchaseID: 11, MinPriceCents: 6000, MaxSingleDropBps: 300, MinIntervalDays: 3, Enabled: true}
			// err 是当前采购、上架或底价事实场景返回的哨兵错误。
			_, err := fixture.service.UpsertManagedPolicy(context.Background(), 7, input)
			if !errors.Is(err, testCase.want) {
				t.Fatalf("事实错误不符: got=%v want=%v", err, testCase.want)
			}
		})
	}
}

// TestManagedUpsertValidBoundsAndCircuitPreservation 验证 bps 与天数边界可保存、写后联表回读且重存策略绝不复位熔断。
func TestManagedUpsertValidBoundsAndCircuitPreservation(t *testing.T) {
	// tests 覆盖 1/500 bps 与 1/30 天的组合边界，最低价等于冻结底价。
	tests := []struct {
		// bps 是单次最大降幅边界。
		bps int64
		// days 是商品最小间隔边界。
		days int64
	}{
		{bps: 1, days: 1}, {bps: 500, days: 30},
	}
	// testCase 是当前合法边界组合。
	for _, testCase := range tests {
		// fixture 的持久熔断已打开，重存策略不得隐式恢复。
		fixture := newFakeManagedFixture(t, nil)
		fixture.store.circuit = ManagedCircuit{CookieID: "cookie-1", CircuitOpen: true}
		fixture.store.circuitFound = true
		fixture.facts.polish = PolishStatus{Enabled: true, LastPolishAt: 88, LastPolishDate: "2026-12-30"}
		// input 使用等于冻结底价的用户最低价。
		input := ManagedPolicyUpsertInput{PurchaseID: 11, MinPriceCents: 6000, MaxSingleDropBps: testCase.bps, MinIntervalDays: testCase.days, Enabled: true}
		// view、err 保存写后联表与 enrich 结果。
		// nilCtx 是刻意保持为 nil 的上下文变量，用于验证被测方法的空上下文兜底分支并避免字面量 nil 触发 SA1012。
		var nilCtx context.Context
		// view、err 保存空上下文下策略保存补齐后的视图与错误。
		view, err := fixture.service.UpsertManagedPolicy(nilCtx, 7, input)
		if err != nil {
			t.Fatalf("合法策略边界保存失败: %+v err=%v", input, err)
		}
		if fixture.store.upsertNow != fakeStaleNowUnix || fixture.store.getCalls != 1 || !view.CircuitOpen || !view.PolishEnabled || view.EffectiveFloorCents != 6000 {
			t.Fatalf("写后回读或熔断擦亮状态不符: view=%+v now=%d getCalls=%d", view, fixture.store.upsertNow, fixture.store.getCalls)
		}
		if view.Policy.CookieID != "cookie-1" || view.Policy.ItemID != "item-1" || view.Policy.MaxSingleDropBps != testCase.bps || view.Policy.MinIntervalDays != testCase.days {
			t.Fatalf("策略身份或边界值未保存: %+v", view.Policy)
		}
		if fixture.store.tripCalls != 0 || fixture.store.resetCalls != 0 {
			t.Fatal("重存策略不得写入或复位熔断")
		}
	}
}

// TestManagedResetCircuitValidationAndLocalRecovery 验证人工复位的归属、哨兵、规范化账号与 localTrips 清除。
func TestManagedResetCircuitValidationAndLocalRecovery(t *testing.T) {
	// fixture 在进程内放置数据库失败兜底熔断标记。
	fixture := newFakeManagedFixture(t, nil)
	fixture.service.localTrips.Store(managedLocalTripKey(7, "cookie-1"), fakeStaleNowUnix)
	// invalidIDs 覆盖纯空白与超过 128 字符的账号标识。
	invalidIDs := []string{"  \t", strings.Repeat("账", 129)}
	// cookieID 是当前非法账号标识。
	for _, cookieID := range invalidIDs {
		// err 必须是输入校验错误且不得查询归属。
		_, err := fixture.service.ResetManagedCircuit(context.Background(), 7, cookieID)
		// validation 是稳定 400 语义类型。
		var validation *ValidationError
		if !errors.As(err, &validation) {
			t.Fatalf("非法账号标识必须返回 ValidationError: %v", err)
		}
	}
	if fixture.store.ownedCalls != 0 {
		t.Fatal("非法账号标识不得查询账号归属")
	}
	fixture.store.owned = false
	// err 是账号不属于当前用户时返回的账号不存在哨兵。
	if _, err := fixture.service.ResetManagedCircuit(context.Background(), 7, "missing"); !errors.Is(err, ErrManagedCookieNotFound) {
		t.Fatalf("账号不存在必须返回 404 哨兵: %v", err)
	}
	fixture.store.owned = true
	// sentinel 是归属与普通复位存储故障。
	sentinel := errors.New("归属查询失败")
	fixture.store.ownedErr = sentinel
	// err 是账号归属查询失败的原始存储错误，必须原样透传。
	if _, err := fixture.service.ResetManagedCircuit(context.Background(), 7, "cookie-1"); !errors.Is(err, sentinel) {
		t.Fatalf("归属查询错误必须透传: %v", err)
	}
	fixture.store.ownedErr = nil
	fixture.store.resetErr = ErrManagedCircuitNotFound
	// err 是没有持久熔断记录时返回的复位记录不存在哨兵。
	if _, err := fixture.service.ResetManagedCircuit(context.Background(), 7, "cookie-1"); !errors.Is(err, ErrManagedCircuitNotFound) {
		t.Fatalf("无熔断记录必须透传 404 哨兵: %v", err)
	}
	// 复位失败后本地标记仍存在，只有成功人工复位才能清除。
	if _, exists := fixture.service.localTrips.Load(managedLocalTripKey(7, "cookie-1")); !exists {
		t.Fatal("复位失败不得清除进程内熔断")
	}
	fixture.store.resetErr = nil
	fixture.store.circuit = ManagedCircuit{CookieID: "cookie-1", CircuitOpen: true, Reason: "保留原因", TrippedAtUnix: 123}
	// circuit、err 保存成功复位记录。
	circuit, err := fixture.service.ResetManagedCircuit(context.Background(), 7, "  cookie-1  ")
	if err != nil || circuit.CircuitOpen || circuit.ResetAtUnix != fakeStaleNowUnix || circuit.TrippedAtUnix != 123 {
		t.Fatalf("人工复位结果不符: circuit=%+v err=%v", circuit, err)
	}
	if fixture.store.resetInputCookie != "cookie-1" || fixture.store.resetNow != fakeStaleNowUnix {
		t.Fatalf("账号规范化或复位时间不符: cookie=%q now=%d", fixture.store.resetInputCookie, fixture.store.resetNow)
	}
	// exists 表示成功人工复位后进程内熔断标记是否仍然残留。
	if _, exists := fixture.service.localTrips.Load(managedLocalTripKey(7, "cookie-1")); exists {
		t.Fatal("成功人工复位必须清除 localTrips")
	}
}

// TestNewManagedRepriceServiceValidation 验证五个必需端口拒绝 nil、通知可选与默认时钟回退。
func TestNewManagedRepriceServiceValidation(t *testing.T) {
	// fixture 提供全部合法依赖。
	fixture := newFakeManagedFixture(t, nil)
	// constructorCalls 逐项缺失一个必需端口，确保构造器 fail-fast。
	constructorCalls := []func() (*ManagedRepriceService, error){
		func() (*ManagedRepriceService, error) {
			return NewManagedRepriceService(nil, fixture.facts, fixture.samples, fixture.repricer, fixture.events, nil, nil)
		},
		func() (*ManagedRepriceService, error) {
			return NewManagedRepriceService(fixture.store, nil, fixture.samples, fixture.repricer, fixture.events, nil, nil)
		},
		func() (*ManagedRepriceService, error) {
			return NewManagedRepriceService(fixture.store, fixture.facts, nil, fixture.repricer, fixture.events, nil, nil)
		},
		func() (*ManagedRepriceService, error) {
			return NewManagedRepriceService(fixture.store, fixture.facts, fixture.samples, nil, fixture.events, nil, nil)
		},
		func() (*ManagedRepriceService, error) {
			return NewManagedRepriceService(fixture.store, fixture.facts, fixture.samples, fixture.repricer, nil, nil, nil)
		},
	}
	// constructorCall 是当前缺失依赖的构造调用。
	for _, constructorCall := range constructorCalls {
		// service、err 分别表示不得成功构造的服务与应有错误。
		service, err := constructorCall()
		if err == nil || service != nil {
			t.Fatalf("必需端口为 nil 必须拒绝: service=%v err=%v", service, err)
		}
	}
	// service、err 验证 nil 通知和 nil 时钟可以安全构造。
	service, err := NewManagedRepriceService(fixture.store, fixture.facts, fixture.samples, fixture.repricer, fixture.events, nil, nil)
	if err != nil || service == nil || service.now == nil || service.now() <= 0 {
		t.Fatalf("可选通知或默认时钟回退不符: service=%v err=%v", service, err)
	}
}
