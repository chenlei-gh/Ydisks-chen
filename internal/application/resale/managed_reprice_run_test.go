package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// assertManagedNoPlatform 验证结果未进入平台阶段且没有审计、平台或通知副作用。
// t 是当前测试；fixture 提供调用计数；result 是本轮结果；err 是调用错误。
func assertManagedNoPlatform(t *testing.T, fixture *fakeManagedFixture, result ManagedRunResult, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("本地保守跳过必须返回 nil error: %v", err)
	}
	if result.Status != RepriceStatusSkipped || result.Attempted || result.CircuitTripped {
		t.Fatalf("本地跳过状态不符: %+v", result)
	}
	if fixture.repricer.calls != 0 || len(fixture.events.appended) != 0 || fixture.store.tripCalls != 0 {
		t.Fatalf("本地跳过不得进入平台、审计或熔断: repricer=%d events=%d trips=%d", fixture.repricer.calls, len(fixture.events.appended), fixture.store.tripCalls)
	}
	if fixture.notifier != nil && (fixture.notifier.appliedCalls != 0 || fixture.notifier.circuitCalls != 0) {
		t.Fatal("本地跳过不得发送平台结果通知")
	}
}

// TestManagedRunGlobalSwitchAndInitialReadErrors 验证全局关闭零副作用、初始读取错误透传与空候选正常结束。
func TestManagedRunGlobalSwitchAndInitialReadErrors(t *testing.T) {
	// disabledFixture 的全局开关为 false，不应继续读取策略列表。
	disabledFixture := newFakeManagedFixture(t, &fakeManagedNotifier{})
	disabledFixture.store.setting = "false"
	// disabledResult、disabledErr 保存全局关闭结果。
	// nilCtx 是刻意保持为 nil 的上下文变量，用于验证被测方法的空上下文兜底分支并避免字面量 nil 触发 SA1012。
	var nilCtx context.Context
	// disabledResult、disabledErr 保存空上下文下全局关闭场景的托管运行结果与错误。
	disabledResult, disabledErr := disabledFixture.service.RunManagedOnce(nilCtx, 7)
	assertManagedNoPlatform(t, disabledFixture, disabledResult, disabledErr)
	if disabledResult.ScannedPolicies != 0 || disabledResult.SkippedLocal != 0 || disabledResult.Reason != "全局托管开关未开启" || disabledFixture.store.listCalls != 0 {
		t.Fatalf("全局关闭结果或读取次数不符: %+v listCalls=%d", disabledResult, disabledFixture.store.listCalls)
	}
	// sentinel 是初始本地读取故障。
	sentinel := errors.New("初始本地读取失败")
	// settingFixture 验证全局设置读取失败直接返回零值结果。
	settingFixture := newFakeManagedFixture(t, nil)
	settingFixture.store.settingErr = sentinel
	// result、err 保存全局设置读取失败时的零值轮次结果与原始存储错误。
	if result, err := settingFixture.service.RunManagedOnce(context.Background(), 7); !errors.Is(err, sentinel) || result != (ManagedRunResult{}) {
		t.Fatalf("全局设置读取错误必须原样返回: result=%+v err=%v", result, err)
	}
	// listFixture 验证策略列表读取失败不进入平台。
	listFixture := newFakeManagedFixture(t, nil)
	listFixture.store.listErr = sentinel
	// err 是策略列表读取失败的原始错误，调用方必须能够按哨兵识别。
	if _, err := listFixture.service.RunManagedOnce(context.Background(), 7); !errors.Is(err, sentinel) || listFixture.repricer.calls != 0 {
		t.Fatalf("策略列表错误必须透传: %v", err)
	}
	// emptyFixture 验证没有启用策略时按正常 skipped 结束。
	emptyFixture := newFakeManagedFixture(t, nil)
	emptyFixture.store.views = []ManagedPolicyView{}
	// emptyResult、emptyErr 保存空候选结果。
	emptyResult, emptyErr := emptyFixture.service.RunManagedOnce(context.Background(), 7)
	assertManagedNoPlatform(t, emptyFixture, emptyResult, emptyErr)
	if emptyResult.Reason != "本轮无可执行候选（本地护栏均未通过）" || emptyResult.FinishedAt != fakeStaleNowUnix {
		t.Fatalf("空候选结束文案或时间不符: %+v", emptyResult)
	}
}

// TestManagedRunLocalPrefilterFailures 验证本地身份、双重熔断、底价、共享配额、商品间隔与本地信号查询异常全部保守跳过。
func TestManagedRunLocalPrefilterFailures(t *testing.T) {
	// sentinel 是用于各本地查询的固定故障。
	sentinel := errors.New("本地护栏查询失败")
	// tests 每项只破坏一个预筛条件。
	tests := []struct {
		// name 是子测试名称。
		name string
		// prepare 在独立夹具上注入当前预筛失败。
		prepare func(*fakeManagedFixture)
	}{
		{name: "单品开关关闭", prepare: func(f *fakeManagedFixture) { f.store.views[0].Policy.Enabled = false }},
		{name: "采购单非在售", prepare: func(f *fakeManagedFixture) { f.store.views[0].PurchaseStatus = "sold" }},
		{name: "策略账号为空", prepare: func(f *fakeManagedFixture) { f.store.views[0].Policy.CookieID = "" }},
		{name: "策略商品为空", prepare: func(f *fakeManagedFixture) { f.store.views[0].Policy.ItemID = "" }},
		{name: "账号身份漂移", prepare: func(f *fakeManagedFixture) { f.store.views[0].ListedCookieID = "cookie-2" }},
		{name: "商品身份漂移", prepare: func(f *fakeManagedFixture) { f.store.views[0].ListedItemID = "item-2" }},
		{name: "持久熔断打开", prepare: func(f *fakeManagedFixture) {
			f.store.circuit = ManagedCircuit{CookieID: "cookie-1", CircuitOpen: true}
			f.store.circuitFound = true
		}},
		{name: "持久熔断查询失败", prepare: func(f *fakeManagedFixture) { f.store.circuitErr = sentinel }},
		{name: "进程内熔断打开", prepare: func(f *fakeManagedFixture) {
			f.service.localTrips.Store(managedLocalTripKey(7, "cookie-1"), fakeStaleNowUnix)
		}},
		{name: "冻结底价查询失败", prepare: func(f *fakeManagedFixture) { f.facts.floorErr = sentinel }},
		{name: "冻结底价非正", prepare: func(f *fakeManagedFixture) { f.facts.floorCents = 0 }},
		{name: "共享最小间隔拒绝", prepare: func(f *fakeManagedFixture) { f.events.lastAt = fakeStaleNowUnix - RepriceMinIntervalSeconds + 1 }},
		{name: "共享日配额拒绝", prepare: func(f *fakeManagedFixture) { f.events.contactCount = RepriceDailyCap }},
		{name: "最近联系查询失败", prepare: func(f *fakeManagedFixture) { f.events.lastErr = sentinel }},
		{name: "日配额查询失败", prepare: func(f *fakeManagedFixture) { f.events.countErr = sentinel }},
		{name: "参考价查询失败", prepare: func(f *fakeManagedFixture) { f.facts.referenceErr = sentinel }},
		{name: "参考价不高于底价", prepare: func(f *fakeManagedFixture) { f.facts.referenceCents = 6000 }},
		{name: "参考价异常大", prepare: func(f *fakeManagedFixture) { f.facts.referenceCents = maxReasonableSampleCents + 1 }},
		{name: "商品最小间隔拒绝", prepare: func(f *fakeManagedFixture) { f.facts.lastContactUnix = fakeStaleNowUnix - 3*86400 + 1 }},
		{name: "行情查询失败", prepare: func(f *fakeManagedFixture) { f.samples.listErr = sentinel }},
		{name: "买家消息查询失败", prepare: func(f *fakeManagedFixture) { f.facts.buyerMessagesErr = sentinel }},
	}
	// testCase 是当前本地预筛失败场景。
	for _, testCase := range tests {
		// t.Run 以护栏名称运行独立子测试。
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 默认只有一条候选，便于精确断言跳过计数。
			fixture := newFakeManagedFixture(t, &fakeManagedNotifier{})
			testCase.prepare(fixture)
			// result、err 保存本地预筛结果。
			result, err := fixture.service.RunManagedOnce(context.Background(), 7)
			assertManagedNoPlatform(t, fixture, result, err)
			if result.ScannedPolicies != 1 || result.SkippedLocal != 1 || result.PolicyID != 0 || result.Reason != "本轮无可执行候选（本地护栏均未通过）" {
				t.Fatalf("本地预筛跳过计数或选中字段不符: %+v", result)
			}
		})
	}
}

// TestManagedRunStopsAtFirstSelectedCandidate 验证预筛跳过只统计实际检查项，选中一个候选后不再遍历剩余策略。
func TestManagedRunStopsAtFirstSelectedCandidate(t *testing.T) {
	// fixture 配置一条无效、一条有效和一条不应被检查的候选。
	fixture := newFakeManagedFixture(t, nil)
	// skippedView 因采购状态非在售而在首项被跳过。
	skippedView := fakeManagedPolicyView()
	skippedView.Policy.ID = 20
	skippedView.PurchaseStatus = "sold"
	// selectedView 是第二项且应成为唯一平台候选。
	selectedView := fakeManagedPolicyView()
	selectedView.Policy.ID = 22
	// uncheckedView 位于选中项之后，不应贡献 SkippedLocal。
	uncheckedView := fakeManagedPolicyView()
	uncheckedView.Policy.ID = 23
	uncheckedView.PurchaseStatus = "sold"
	fixture.store.views = []ManagedPolicyView{skippedView, selectedView, uncheckedView}
	// result、err 保存第二项生效结果。
	result, err := fixture.service.RunManagedOnce(context.Background(), 7)
	if err != nil || result.Status != RepriceStatusApplied {
		t.Fatalf("第二候选应正常生效: result=%+v err=%v", result, err)
	}
	if result.ScannedPolicies != 3 || result.SkippedLocal != 1 || result.PolicyID != 22 || fixture.repricer.calls != 1 {
		t.Fatalf("选中即停语义不符: result=%+v calls=%d", result, fixture.repricer.calls)
	}
}

// TestManagedRunFinalRecheckFailures 验证平台前五项复核任一失败都保留选中信息、零平台调用且不改挑下一候选。
func TestManagedRunFinalRecheckFailures(t *testing.T) {
	// sentinel 是复核阶段本地读取故障。
	sentinel := errors.New("平台前复核失败")
	// tests 覆盖开关、熔断、采购身份、最新底价和共享配额五类复核。
	tests := []struct {
		// name 是子测试名称。
		name string
		// prepare 让第一次预筛通过、第二次复核失败。
		prepare func(*fakeManagedFixture)
	}{
		{name: "全局开关复核关闭", prepare: func(f *fakeManagedFixture) { f.store.settingValues = []string{"true", "false"} }},
		{name: "全局开关复核错误", prepare: func(f *fakeManagedFixture) { f.store.settingErrs = []error{nil, sentinel} }},
		{name: "持久熔断复核打开", prepare: func(f *fakeManagedFixture) {
			f.store.circuitStates = []fakeManagedCircuitState{{found: false}, {circuit: ManagedCircuit{CircuitOpen: true}, found: true}}
		}},
		{name: "采购单复核读取失败", prepare: func(f *fakeManagedFixture) { f.facts.purchaseErrs = []error{sentinel} }},
		{name: "采购账号复核漂移", prepare: func(f *fakeManagedFixture) {
			// drifted 是平台前读取到的不同上架账号快照。
			drifted := f.facts.purchase
			drifted.ListedCookieID = "cookie-2"
			f.facts.purchaseValues = []Purchase{drifted}
		}},
		{name: "冻结底价复核错误", prepare: func(f *fakeManagedFixture) { f.facts.floorErrs = []error{nil, sentinel} }},
		{name: "最新底价超过目标", prepare: func(f *fakeManagedFixture) { f.facts.floorValues = []int64{6000, 9800} }},
		{name: "共享间隔复核拒绝", prepare: func(f *fakeManagedFixture) { f.events.lastValues = []int64{0, fakeStaleNowUnix} }},
		{name: "共享日配额复核拒绝", prepare: func(f *fakeManagedFixture) { f.events.countValues = []int{0, RepriceDailyCap} }},
	}
	// testCase 是当前最终复核失败场景。
	for _, testCase := range tests {
		// t.Run 以复核护栏名称运行独立子测试。
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 包含第二候选，用于验证复核失败后不继续挑选。
			fixture := newFakeManagedFixture(t, nil)
			// secondView 是绝不应进入本地预筛的第二候选。
			secondView := fakeManagedPolicyView()
			secondView.Policy.ID = 22
			fixture.store.views = []ManagedPolicyView{fixture.store.views[0], secondView}
			testCase.prepare(fixture)
			// result、err 保存复核失败结果。
			result, err := fixture.service.RunManagedOnce(context.Background(), 7)
			assertManagedNoPlatform(t, fixture, result, err)
			if result.ScannedPolicies != 2 || result.SkippedLocal != 1 || result.PolicyID != 21 || result.PurchaseID != 11 || result.TargetPriceCents != 9700 {
				t.Fatalf("复核失败不得清除选中事实或改挑候选: %+v", result)
			}
			if result.Reason != "平台改价前本地复核未通过，本轮保守结束（未发起平台写请求）" {
				t.Fatalf("复核失败原因不符: %q", result.Reason)
			}
		})
	}
}

// TestManagedRunAppliedAuditInputAndNotifications 验证 A 类生效的唯一平台输入、完整审计和三种通知结果。
func TestManagedRunAppliedAuditInputAndNotifications(t *testing.T) {
	// tests 分别覆盖 notifier 为 nil、通知成功与通知失败。
	tests := []struct {
		// name 是子测试名称。
		name string
		// notifierNil 表示不装配通知端口。
		notifierNil bool
		// notifyErr 是通知端口返回故障。
		notifyErr error
		// wantNotified 是预期通知受理状态。
		wantNotified bool
	}{
		{name: "通知端口为空", notifierNil: true, wantNotified: false},
		{name: "通知成功", wantNotified: true},
		{name: "通知失败不影响生效", notifyErr: errors.New("通知渠道失败"), wantNotified: false},
	}
	// testCase 是当前生效通知场景。
	for _, testCase := range tests {
		// t.Run 以通知结果运行独立子测试。
		t.Run(testCase.name, func(t *testing.T) {
			// notifier 按场景返回成功或故障。
			notifier := &fakeManagedNotifier{appliedErr: testCase.notifyErr}
			// fixture 在 notifierNil 场景不装配通知端口。
			fixture := newFakeManagedFixture(t, notifier)
			if testCase.notifierNil {
				fixture = newFakeManagedFixture(t, nil)
			}
			// result、err 保存 A 类生效结果。
			result, err := fixture.service.RunManagedOnce(context.Background(), 7)
			if err != nil || result.Status != RepriceStatusApplied || !result.Attempted || result.TargetPriceCents != 9700 || result.BeforePriceCents != 10000 || result.AfterPriceCents != 9700 {
				t.Fatalf("生效结果三项核对不符: result=%+v err=%v", result, err)
			}
			if result.Notified != testCase.wantNotified || result.CircuitTripped || result.Reason != "托管改价已生效并经回读确认" {
				t.Fatalf("生效通知或安全原因不符: %+v", result)
			}
			if fixture.repricer.calls != 1 || len(fixture.repricer.inputs) != 1 || !reflectManagedInput(fixture.repricer.inputs[0]) || fixture.repricer.targets[0] != 9700 {
				t.Fatalf("平台输入必须唯一且带后台节流与托管来源: inputs=%+v targets=%v", fixture.repricer.inputs, fixture.repricer.targets)
			}
			if len(fixture.events.appended) != 1 {
				t.Fatalf("生效必须写一条审计: %+v", fixture.events.appended)
			}
			// event 是唯一生效审计。
			event := fixture.events.appended[0]
			if event.Status != RepriceStatusApplied || !event.PlatformContacted || event.BeforePriceCents != 10000 || event.AfterPriceCents != 9700 || event.FloorPriceCents != 6000 || event.Source != RepriceSourceManaged || event.PurchaseID != 11 || event.DraftID != 0 || event.CreatedAtUnix != fakeStaleNowUnix {
				t.Fatalf("生效审计字段不符: %+v", event)
			}
			// expectedCalls 是应发生的通知次数。
			expectedCalls := 1
			if testCase.notifierNil {
				expectedCalls = 0
			}
			if fixture.notifier != nil && fixture.notifier.appliedCalls != expectedCalls {
				t.Fatalf("生效通知次数不符: got=%d want=%d", fixture.notifier.appliedCalls, expectedCalls)
			}
			if fixture.store.tripCalls != 0 {
				t.Fatal("生效分支不得熔断账号")
			}
		})
	}
}

// reflectManagedInput 检查托管平台输入的全部安全字段。
// input 是捕获的平台入参；返回值仅在用户、身份、来源、后台节流和单次降幅都准确时为 true。
func reflectManagedInput(input DraftRepriceInput) bool {
	return input.UserID == 7 && input.CookieID == "cookie-1" && input.ItemID == "item-1" && input.DraftID == 0 &&
		input.Source == RepriceSourceManaged && input.BackgroundPacing && input.MaxSingleDropBps == 300
}

// TestManagedRunGateRejections 验证四闸门各自 rejected、前三类自动暂停、NotDecrease 不停用且均不熔断。
func TestManagedRunGateRejections(t *testing.T) {
	// tests 覆盖平台闸门闭集与单品暂停预期。
	tests := []struct {
		// kind 是平台本地闸门类型。
		kind RepriceLocalGateKind
		// wantPause 表示是否应自动暂停单品。
		wantPause bool
	}{
		{kind: RepriceGateVirtualCategory, wantPause: true},
		{kind: RepriceGateMultiSKU, wantPause: true},
		{kind: RepriceGateNotOnSale, wantPause: true},
		{kind: RepriceGateNotDecrease, wantPause: false},
	}
	// testCase 是当前平台闸门场景。
	for _, testCase := range tests {
		// t.Run 以闸门标签运行独立子测试。
		t.Run(testCase.kind.Label(), func(t *testing.T) {
			// fixture 的平台错误携带敏感 Detail，结果与审计只能使用固定 Kind 文案。
			fixture := newFakeManagedFixture(t, &fakeManagedNotifier{})
			fixture.repricer.err = &RepriceLocalGateError{Kind: testCase.kind, BeforePriceCents: 10000, Detail: "SECRET_PLATFORM_DETAIL"}
			// result、err 保存 B 类拒绝结果。
			result, err := fixture.service.RunManagedOnce(context.Background(), 7)
			if err != nil || result.Status != RepriceStatusRejected || !result.Attempted || result.BeforePriceCents != 10000 || result.AfterPriceCents != 0 || result.CircuitTripped {
				t.Fatalf("四闸门拒绝分类不符: result=%+v err=%v", result, err)
			}
			if !strings.HasPrefix(result.Reason, testCase.kind.Label()) || strings.Contains(result.Reason, "SECRET_PLATFORM_DETAIL") {
				t.Fatalf("拒绝原因只能使用固定 Kind 文案: %q", result.Reason)
			}
			if len(fixture.events.appended) != 1 || fixture.events.appended[0].Status != RepriceStatusRejected || !fixture.events.appended[0].PlatformContacted || fixture.events.appended[0].BeforePriceCents != 10000 || fixture.events.appended[0].AfterPriceCents != 0 {
				t.Fatalf("拒绝审计字段不符: %+v", fixture.events.appended)
			}
			// expectedPauseCalls 是前三类闸门的一次自动暂停调用。
			expectedPauseCalls := 0
			if testCase.wantPause {
				expectedPauseCalls = 1
				if !strings.Contains(result.Reason, "已自动暂停该单品托管") {
					t.Fatalf("前三类闸门必须注明自动暂停: %q", result.Reason)
				}
			}
			if fixture.store.setEnabledCalls != expectedPauseCalls || (testCase.wantPause && fixture.store.setEnabledValue) {
				t.Fatalf("单品暂停调用不符: calls=%d enabled=%v", fixture.store.setEnabledCalls, fixture.store.setEnabledValue)
			}
			if fixture.store.tripCalls != 0 || fixture.notifier.circuitCalls != 0 {
				t.Fatal("四闸门拒绝不得熔断账号或发送熔断通知")
			}
		})
	}
}

// TestManagedRunUncertainClassificationAndCircuit 验证所有非四闸门异常与成功核对不符都按 C 类审计、熔断、通知并立即结束。
func TestManagedRunUncertainClassificationAndCircuit(t *testing.T) {
	// tests 包含非本地闸门外部错误、不确定哨兵、风控、普通故障和各种不一致成功形态；裸 MTOP 哨兵在 adapter 层已验证不会包装为本地闸门错误。
	tests := []struct {
		// name 是子测试名称。
		name string
		// result 是平台端口返回值。
		result DraftRepriceResult
		// err 是平台端口错误。
		err error
	}{
		{name: "裸外部未发送错误", err: errors.New("item edit request not sent")},
		{name: "裸外部平台拒绝错误", err: errors.New("item edit rejected by platform")},
		{name: "不确定哨兵", err: ErrRepriceUncertain},
		{name: "风控错误", err: errors.New("RGV587_SECRET_RISK_RESPONSE")},
		{name: "普通平台错误", err: errors.New("SECRET_PLATFORM_FAILURE")},
		{name: "改前价等于目标", result: DraftRepriceResult{BeforePriceCents: 9700, AppliedPriceCents: 9700}},
		{name: "生效价不等于目标", result: DraftRepriceResult{BeforePriceCents: 10000, AppliedPriceCents: 9699}},
		{name: "改前价非正", result: DraftRepriceResult{BeforePriceCents: 0, AppliedPriceCents: 9700}},
		{name: "改前价低于目标", result: DraftRepriceResult{BeforePriceCents: 9600, AppliedPriceCents: 9700}},
		{name: "Skipped异常成功", result: DraftRepriceResult{BeforePriceCents: 10000, AppliedPriceCents: 9700, Skipped: true}},
	}
	// testCase 是当前 C 类异常场景。
	for _, testCase := range tests {
		// t.Run 以异常形态运行独立子测试。
		t.Run(testCase.name, func(t *testing.T) {
			// notifier 默认成功，验证首次熔断需要人工处理通知。
			notifier := &fakeManagedNotifier{}
			// fixture 含第二候选，用于确认 C 类立即终止。
			fixture := newFakeManagedFixture(t, notifier)
			// secondView 是绝不应在不确定后继续处理的候选。
			secondView := fakeManagedPolicyView()
			secondView.Policy.ID = 22
			fixture.store.views = []ManagedPolicyView{fixture.store.views[0], secondView}
			fixture.repricer.result = testCase.result
			fixture.repricer.err = testCase.err
			// result、err 保存不确定熔断结果。
			result, err := fixture.service.RunManagedOnce(context.Background(), 7)
			if err != nil || result.Status != RepriceStatusUncertain || !result.Attempted || !result.CircuitTripped || result.BeforePriceCents != 0 || result.AfterPriceCents != 0 {
				t.Fatalf("C 类必须保守熔断并返回 nil error: result=%+v err=%v", result, err)
			}
			if result.ScannedPolicies != 2 || result.SkippedLocal != 0 || !result.Notified || strings.Contains(result.Reason, "SECRET") || strings.Contains(result.Reason, "RGV587") {
				t.Fatalf("不确定结果不得泄漏外部错误且不得处理下一候选: %+v", result)
			}
			if fixture.repricer.calls != 1 || fixture.facts.floorCalls != 2 || fixture.store.tripCalls != 1 || notifier.circuitCalls != 1 {
				t.Fatalf("不确定必须立即结束且只熔断通知一次: repricer=%d floors=%d trips=%d notices=%d", fixture.repricer.calls, fixture.facts.floorCalls, fixture.store.tripCalls, notifier.circuitCalls)
			}
			if len(fixture.events.appended) != 1 {
				t.Fatalf("不确定必须写一条审计: %+v", fixture.events.appended)
			}
			// event 是不确定审计，可信改价前后价均必须为零。
			event := fixture.events.appended[0]
			if event.Status != RepriceStatusUncertain || !event.PlatformContacted || event.BeforePriceCents != 0 || event.AfterPriceCents != 0 || event.Source != RepriceSourceManaged || strings.Contains(event.Reason, "SECRET") {
				t.Fatalf("不确定审计字段或安全文案不符: %+v", event)
			}
			if !fixture.store.circuitFound || !fixture.store.circuit.CircuitOpen || fixture.store.tripInput.TriggerPurchaseID != 11 || notifier.circuitNotices[0].TrippedAtUnix != fakeStaleNowUnix {
				t.Fatalf("持久熔断或通知幂等时间不符: circuit=%+v trip=%+v notices=%+v", fixture.store.circuit, fixture.store.tripInput, notifier.circuitNotices)
			}
		})
	}
}

// TestManagedRunUncertainWithoutNotifier 验证未装配通知端口时 C 类仍完整审计与熔断且 Notified=false。
func TestManagedRunUncertainWithoutNotifier(t *testing.T) {
	// fixture 不配置通知端口，平台返回普通错误。
	fixture := newFakeManagedFixture(t, nil)
	fixture.repricer.err = errors.New("平台错误")
	// result、err 保存无通知的不确定结果。
	result, err := fixture.service.RunManagedOnce(context.Background(), 7)
	if err != nil || result.Status != RepriceStatusUncertain || result.Notified || !result.CircuitTripped || fixture.store.tripCalls != 1 {
		t.Fatalf("无通知端口不得削弱熔断: result=%+v err=%v trips=%d", result, err, fixture.store.tripCalls)
	}
}

// TestManagedRunTripFailureLocalFallbackAndReset 验证熔断落库失败时 localTrips fail-closed、后续拦截及人工复位恢复。
func TestManagedRunTripFailureLocalFallbackAndReset(t *testing.T) {
	// notifier 返回故障，用于验证 Notified=false 不掩盖进程内熔断。
	notifier := &fakeManagedNotifier{circuitErr: errors.New("通知失败")}
	// fixture 的首次持久熔断写库失败。
	fixture := newFakeManagedFixture(t, notifier)
	fixture.store.tripErr = errors.New("熔断数据库不可用")
	fixture.repricer.err = errors.New("平台结果未知")
	// first、firstErr 保存进程内兜底结果。
	first, firstErr := fixture.service.RunManagedOnce(context.Background(), 7)
	if firstErr != nil || first.Status != RepriceStatusUncertain || !first.CircuitTripped || first.Notified || !strings.Contains(first.Reason, "进程内熔断") {
		t.Fatalf("熔断写库失败必须进程内兜底且返回 200 语义: result=%+v err=%v", first, firstErr)
	}
	// exists 表示持久熔断写库失败后进程内兜底标记是否存在。
	if _, exists := fixture.service.localTrips.Load(managedLocalTripKey(7, "cookie-1")); !exists {
		t.Fatal("熔断写库失败必须写 localTrips")
	}
	// 清除平台与熔断故障后，同实例第二轮仍必须被 localTrips 拦截。
	fixture.store.tripErr = nil
	fixture.repricer.err = nil
	// second、secondErr 保存本地兜底拦截结果。
	second, secondErr := fixture.service.RunManagedOnce(context.Background(), 7)
	assertManagedNoPlatformAfterFirstCall(t, fixture, second, secondErr)
	// 人工复位同时清除本地标记，第三轮才允许再次进入平台。
	if _, err := fixture.service.ResetManagedCircuit(context.Background(), 7, "cookie-1"); err != nil {
		t.Fatalf("人工复位本地兜底失败: %v", err)
	}
	// third、thirdErr 保存复位后的生效结果。
	third, thirdErr := fixture.service.RunManagedOnce(context.Background(), 7)
	if thirdErr != nil || third.Status != RepriceStatusApplied || fixture.repricer.calls != 2 {
		t.Fatalf("人工复位后应恢复执行: result=%+v err=%v calls=%d", third, thirdErr, fixture.repricer.calls)
	}
}

// assertManagedNoPlatformAfterFirstCall 验证已有一次平台调用后，新一轮被本地熔断拦截且计数不再增长。
// t 是当前测试；fixture 提供历史计数；result 是新一轮结果；err 是调用错误。
func assertManagedNoPlatformAfterFirstCall(t *testing.T, fixture *fakeManagedFixture, result ManagedRunResult, err error) {
	t.Helper()
	if err != nil || result.Status != RepriceStatusSkipped || result.Attempted || result.SkippedLocal != 1 {
		t.Fatalf("localTrips 必须保守拦截后续轮次: result=%+v err=%v", result, err)
	}
	if fixture.repricer.calls != 1 || len(fixture.events.appended) != 1 {
		t.Fatalf("后续轮次不得再次进入平台或写审计: calls=%d events=%d", fixture.repricer.calls, len(fixture.events.appended))
	}
}

// TestManagedRunPersistentCircuitSurvivesRestartPolicyAndSwitch 验证持久熔断跨服务实例、重存策略和开关切换均不自动恢复，只能人工复位。
func TestManagedRunPersistentCircuitSurvivesRestartPolicyAndSwitch(t *testing.T) {
	// fixture 首次进入 C 类并成功持久熔断。
	fixture := newFakeManagedFixture(t, nil)
	fixture.repricer.err = errors.New("需要人工核对")
	// err 是首次 C 类调用的返回错误，同时持久熔断记录必须已经打开。
	if _, err := fixture.service.RunManagedOnce(context.Background(), 7); err != nil || !fixture.store.circuit.CircuitOpen {
		t.Fatalf("首次持久熔断失败: err=%v circuit=%+v", err, fixture.store.circuit)
	}
	// restarted 与旧实例共享持久存储，模拟进程重启后没有 localTrips 的新服务。
	restarted, err := NewManagedRepriceService(fixture.store, fixture.facts, fixture.samples, fixture.repricer, fixture.events, nil, func() int64 { return fakeStaleNowUnix })
	if err != nil {
		t.Fatalf("构造重启服务失败: %v", err)
	}
	// result、err 保存持久熔断拦截结果。
	result, err := restarted.RunManagedOnce(context.Background(), 7)
	if err != nil || result.Status != RepriceStatusSkipped || fixture.repricer.calls != 1 {
		t.Fatalf("重启不得自动恢复持久熔断: result=%+v err=%v calls=%d", result, err, fixture.repricer.calls)
	}
	// input 是重存策略的合法参数，保存成功也不能复位熔断。
	input := ManagedPolicyUpsertInput{PurchaseID: 11, MinPriceCents: 6000, MaxSingleDropBps: 300, MinIntervalDays: 3, Enabled: true}
	// err 是熔断期间重存合法策略的错误，重存本身必须成功。
	if _, err := restarted.UpsertManagedPolicy(context.Background(), 7, input); err != nil {
		t.Fatalf("熔断期间重存策略失败: %v", err)
	}
	// err 是关闭全局托管开关的错误，关闭操作不得隐式复位熔断。
	if _, err := restarted.SetManagedEnabled(context.Background(), 7, false); err != nil {
		t.Fatalf("关闭全局开关失败: %v", err)
	}
	// err 是重新开启全局托管开关的错误，重开操作同样不得复位熔断。
	if _, err := restarted.SetManagedEnabled(context.Background(), 7, true); err != nil {
		t.Fatalf("重开全局开关失败: %v", err)
	}
	if fixture.store.resetCalls != 0 {
		t.Fatal("重存策略和切换全局开关不得隐式复位熔断")
	}
	// blockedResult、blockedErr 保存自动操作后仍被拦截的结果。
	blockedResult, blockedErr := restarted.RunManagedOnce(context.Background(), 7)
	if blockedErr != nil || blockedResult.Status != RepriceStatusSkipped || fixture.repricer.calls != 1 {
		t.Fatalf("自动操作不得恢复执行: result=%+v err=%v calls=%d", blockedResult, blockedErr, fixture.repricer.calls)
	}
	// 清除平台故障并人工复位后才允许执行。
	fixture.repricer.err = nil
	// err 是人工清除持久与进程内熔断的错误，成功复位后才允许恢复执行。
	if _, err := restarted.ResetManagedCircuit(context.Background(), 7, "cookie-1"); err != nil {
		t.Fatalf("人工复位失败: %v", err)
	}
	// recoveredResult、recoveredErr 保存复位后的生效结果。
	recoveredResult, recoveredErr := restarted.RunManagedOnce(context.Background(), 7)
	if recoveredErr != nil || recoveredResult.Status != RepriceStatusApplied || fixture.repricer.calls != 2 {
		t.Fatalf("人工复位后必须恢复执行: result=%+v err=%v calls=%d", recoveredResult, recoveredErr, fixture.repricer.calls)
	}
}

// TestManagedRunAuditAndPauseWriteFailuresTripSafe 验证三类审计追加失败与单品暂停失败都保底熔断并返回原始错误。
func TestManagedRunAuditAndPauseWriteFailuresTripSafe(t *testing.T) {
	// tests 覆盖 applied、rejected、uncertain 的审计失败以及 rejected 的暂停写失败。
	tests := []struct {
		// name 是子测试名称。
		name string
		// prepare 配置平台结果和本地写失败。
		prepare func(*fakeManagedFixture, error)
		// wantTrips 是预期持久熔断尝试次数。
		wantTrips int
	}{
		{name: "生效审计失败", prepare: func(f *fakeManagedFixture, sentinel error) { f.events.appendErr = sentinel }, wantTrips: 1},
		{name: "拒绝审计失败", prepare: func(f *fakeManagedFixture, sentinel error) {
			f.repricer.err = &RepriceLocalGateError{Kind: RepriceGateVirtualCategory, BeforePriceCents: 10000}
			f.events.appendErr = sentinel
		}, wantTrips: 1},
		{name: "不确定审计失败", prepare: func(f *fakeManagedFixture, sentinel error) {
			f.repricer.err = errors.New("平台未知")
			f.events.appendErr = sentinel
		}, wantTrips: 1},
		{name: "单品暂停失败", prepare: func(f *fakeManagedFixture, sentinel error) {
			f.repricer.err = &RepriceLocalGateError{Kind: RepriceGateNotOnSale, BeforePriceCents: 10000}
			f.store.setEnabledErr = sentinel
		}, wantTrips: 1},
	}
	// testCase 是本次灾难性本地写失败场景。
	for _, testCase := range tests {
		// t.Run 以写失败位置运行独立子测试。
		t.Run(testCase.name, func(t *testing.T) {
			// sentinel 是必须原样返回的首个本地写错误。
			sentinel := errors.New("本地关键写入失败")
			// fixture 默认成功审计，prepare 注入指定失败。
			fixture := newFakeManagedFixture(t, &fakeManagedNotifier{})
			testCase.prepare(fixture, sentinel)
			// err 是保底熔断后仍须返回的原始错误。
			_, err := fixture.service.RunManagedOnce(context.Background(), 7)
			if !errors.Is(err, sentinel) {
				t.Fatalf("关键写失败必须原样返回: %v", err)
			}
			if fixture.store.tripCalls != testCase.wantTrips {
				t.Fatalf("关键写失败必须尝试保底熔断: trips=%d", fixture.store.tripCalls)
			}
			// exists 表示关键写失败后进程内保底熔断标记是否存在。
			if _, exists := fixture.service.localTrips.Load(managedLocalTripKey(7, "cookie-1")); !exists {
				t.Fatal("关键写失败必须无条件写 localTrips 兜底")
			}
			if fixture.notifier.appliedCalls != 0 || fixture.notifier.circuitCalls != 0 {
				t.Fatal("关键写失败按定稿直接返回，不得补发成功或首次熔断通知")
			}
		})
	}
}

// fakeManagedRunOutcome 是并发测试通过通道传递的单轮结果与错误。
type fakeManagedRunOutcome struct {
	// result 是首轮托管结果。
	result ManagedRunResult
	// err 是首轮调用错误。
	err error
}

// TestManagedRunConcurrentReentryCAS 验证 CAS 屏障下并发重入只有一个进入平台，另一个稳定返回 ErrManagedRunInProgress。
func TestManagedRunConcurrentReentryCAS(t *testing.T) {
	// fixture 的平台调用在 barrier 中等待，确保两次运行真实重叠。
	fixture := newFakeManagedFixture(t, nil)
	fixture.repricer.entered = make(chan struct{})
	fixture.repricer.release = make(chan struct{})
	// firstOutcome 传递首轮结果，避免并发读写结果变量。
	firstOutcome := make(chan fakeManagedRunOutcome, 1)
	// 首轮在独立 goroutine 中阻塞于平台端口。
	go func() {
		// result、err 是首轮完整返回值，通过通道转移所有权。
		result, err := fixture.service.RunManagedOnce(context.Background(), 7)
		firstOutcome <- fakeManagedRunOutcome{result: result, err: err}
	}()
	// 等待首轮确实进入平台，超时说明测试同步或前置护栏异常。
	select {
	case <-fixture.repricer.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("首轮未及时进入平台 barrier")
	}
	// secondResult、secondErr 是首轮在飞时的并发重入结果。
	secondResult, secondErr := fixture.service.RunManagedOnce(context.Background(), 7)
	if !errors.Is(secondErr, ErrManagedRunInProgress) || secondResult != (ManagedRunResult{}) {
		t.Fatalf("并发重入必须返回零值结果与 409 哨兵: result=%+v err=%v", secondResult, secondErr)
	}
	// 释放首轮平台调用并等待完整结果。
	close(fixture.repricer.release)
	// outcome 是首轮通过通道返回的所有权结果。
	var outcome fakeManagedRunOutcome
	select {
	case outcome = <-firstOutcome:
	case <-time.After(5 * time.Second):
		t.Fatal("首轮释放后未及时返回")
	}
	if outcome.err != nil || outcome.result.Status != RepriceStatusApplied || fixture.repricer.calls != 1 {
		t.Fatalf("并发场景只能有一个平台调用: result=%+v err=%v calls=%d", outcome.result, outcome.err, fixture.repricer.calls)
	}
	// running 标志必须复位，后续轮次可再次执行而非永久卡在 409。
	fixture.repricer.entered = nil
	fixture.repricer.release = nil
	// thirdResult、thirdErr 验证首轮结束后 CAS 状态恢复。
	thirdResult, thirdErr := fixture.service.RunManagedOnce(context.Background(), 7)
	if thirdErr != nil || thirdResult.Status != RepriceStatusApplied || fixture.repricer.calls != 2 {
		t.Fatalf("首轮结束后 running 必须复位: result=%+v err=%v calls=%d", thirdResult, thirdErr, fixture.repricer.calls)
	}
}
