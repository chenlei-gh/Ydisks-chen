package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestReconcileObserveReturnTransitions 验证退款优先于自动成交，并覆盖关闭订单的原状态白名单。
func TestReconcileObserveReturnTransitions(t *testing.T) {
	// cases 是原状态、新状态与是否应创建退款待办的组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// from、to 是合并后的订单原状态与最新状态。
		from, to string
		// wantCase 表示是否应创建退款人工待办。
		wantCase bool
	}{
		{name: "处理中进入退款", from: "processing", to: "refunding", wantCase: true},
		{name: "待发货进入退款", from: "pending_ship", to: "refunding", wantCase: true},
		{name: "退款中重复迁移", from: "refunding", to: "refunding", wantCase: false},
		{name: "待发货关闭", from: "pending_ship", to: "cancelled", wantCase: true},
		{name: "已发货关闭", from: "shipped", to: "cancelled", wantCase: true},
		{name: "已完成关闭", from: "completed", to: "cancelled", wantCase: true},
		{name: "退款中关闭", from: "refunding", to: "cancelled", wantCase: true},
		{name: "处理中直接关闭", from: "processing", to: "cancelled", wantCase: false},
		{name: "新建单直接关闭", from: "", to: "cancelled", wantCase: false},
	}
	// testCase 是当前遍历的退款状态迁移组合。
	for _, testCase := range cases {
		// 子测试上下文 t 用于分别报告状态迁移结果。
		t.Run(testCase.name, func(t *testing.T) {
			// f 预置一笔已登记且未退货的销售单。
			f := newReconcileTestFixture(t)
			f.orders.saleErr = nil
			f.orders.sale = Sale{ID: 9, PurchaseID: 11, CookieID: "cookie-sale", ItemID: "item-sale", AmountCents: 1200}
			f.service.ObserveCommittedOrders(context.Background(), 1, []OrderStatusObservation{{OrderID: "order-1", FromStatus: testCase.from, ToStatus: testCase.to}})
			if testCase.wantCase {
				// saved 是唯一创建的退款待办。
				saved := f.cases.records[1]
				if len(f.cases.records) != 1 || saved.CaseType != ReconcileCaseTypeReturn || saved.SaleID != 9 || saved.PurchaseID != 11 {
					t.Fatalf("退款待办关联事实异常: records=%+v", f.cases.records)
				}
				if saved.CookieID != "cookie-sale" || saved.ItemID != "item-sale" || saved.AmountCents != 1200 || saved.OrderStatus != testCase.to {
					t.Fatalf("退款待办必须复制已登记销售单事实: %+v", saved)
				}
				if len(f.notifier.notifications) != 1 || f.notifier.notifications[0].Action != "核对退款退货" {
					t.Fatalf("首次退款待办必须发送固定动作通知: %+v", f.notifier.notifications)
				}
			} else if len(f.cases.records) != 0 || len(f.notifier.notifications) != 0 {
				t.Fatalf("不满足退款迁移时不得创建待办或通知: records=%+v notifications=%+v", f.cases.records, f.notifier.notifications)
			}
			if f.sales.calls != 0 || f.orders.getCandidateCalls != 0 {
				t.Fatalf("任何关闭状态都不得进入自动成交: sales=%d candidates=%d", f.sales.calls, f.orders.getCandidateCalls)
			}
		})
	}
}

// TestReconcileObserveReturnSkipsUnavailableOrReturnedSales 验证退款联动只处理可读且尚未退货的销售单。
func TestReconcileObserveReturnSkipsUnavailableOrReturnedSales(t *testing.T) {
	// transientErr 是模拟的本地销售单读取故障。
	transientErr := errors.New("模拟退款对账销售单读取失败")
	// cases 覆盖已退货、未登记与瞬时读取失败三种静默跳过路径。
	cases := []struct {
		// name 是子测试名称。
		name string
		// saleErr 是销售单读取端口的预置结果。
		saleErr error
		// returned 表示已登记销售单是否已经退货。
		returned bool
	}{
		{name: "已经退货", returned: true},
		{name: "尚未登记销售单", saleErr: ErrSaleNotFound},
		{name: "销售单读取故障", saleErr: transientErr},
	}
	// testCase 是当前遍历的退款跳过组合。
	for _, testCase := range cases {
		// 子测试上下文 t 用于分别报告跳过原因。
		t.Run(testCase.name, func(t *testing.T) {
			// f 是注入当前销售单事实的独立夹具。
			f := newReconcileTestFixture(t)
			f.orders.saleErr = testCase.saleErr
			f.orders.sale.Returned = testCase.returned
			f.service.ObserveCommittedOrders(context.Background(), 1, []OrderStatusObservation{{OrderID: "order-1", FromStatus: "processing", ToStatus: "refunding"}})
			if f.orders.getByOrderCalls != 1 || f.cases.pendingCalls != 0 || f.cases.createCalls != 0 || len(f.notifier.notifications) != 0 {
				t.Fatalf("不可退货销售单必须零待办副作用: orders=%d pending=%d create=%d notifications=%d", f.orders.getByOrderCalls, f.cases.pendingCalls, f.cases.createCalls, len(f.notifier.notifications))
			}
		})
	}
}

// TestReconcileObserveAutoSaleStopsOnUnreadableOrUnmatchedFacts 验证自动成交在事实不足时不会登记或创建人工待办。
func TestReconcileObserveAutoSaleStopsOnUnreadableOrUnmatchedFacts(t *testing.T) {
	// cases 覆盖既有销售单、读取故障、脏连接键与零在售候选。
	cases := []struct {
		// name 是子测试名称。
		name string
		// arrange 在当前独立夹具上预置订单或在售读取结果；f 只允许修改测试替身字段。
		arrange func(f *reconcileTestFixture)
		// wantCandidateCalls、wantListedCalls 是候选订单与在售采购单端口的预期调用次数。
		wantCandidateCalls, wantListedCalls int
	}{
		{name: "已经登记销售单", arrange: func(f *reconcileTestFixture) { f.orders.saleErr = nil }},
		{name: "既有销售单读取故障", arrange: func(f *reconcileTestFixture) { f.orders.saleErr = errors.New("模拟销售单读取失败") }},
		{name: "候选订单读取故障", arrange: func(f *reconcileTestFixture) { f.orders.candidateErr = errors.New("模拟候选订单读取失败") }, wantCandidateCalls: 1},
		{name: "候选缺少账号标识", arrange: func(f *reconcileTestFixture) { f.orders.candidate.CookieID = "" }, wantCandidateCalls: 1},
		{name: "候选缺少商品标识", arrange: func(f *reconcileTestFixture) { f.orders.candidate.ItemID = "" }, wantCandidateCalls: 1},
		{name: "在售采购单读取故障", arrange: func(f *reconcileTestFixture) { f.listed.err = errors.New("模拟在售采购单读取失败") }, wantCandidateCalls: 1, wantListedCalls: 1},
		{name: "没有在售采购单", arrange: func(f *reconcileTestFixture) { f.listed.purchaseIDs = nil }, wantCandidateCalls: 1, wantListedCalls: 1},
	}
	// testCase 是当前遍历的自动成交静默跳过组合。
	for _, testCase := range cases {
		// 子测试上下文 t 用于分别报告事实缺失类型。
		t.Run(testCase.name, func(t *testing.T) {
			// f 是默认唯一在售且可自动成交的夹具，随后由当前用例注入缺陷。
			f := newReconcileTestFixture(t)
			testCase.arrange(&f)
			f.service.ObserveCommittedOrders(context.Background(), 1, reconcileAutoObservation())
			if f.orders.getCandidateCalls != testCase.wantCandidateCalls || f.listed.calls != testCase.wantListedCalls {
				t.Fatalf("读取端口调用次数异常: candidates=%d listed=%d", f.orders.getCandidateCalls, f.listed.calls)
			}
			if f.sales.calls != 0 || f.cases.pendingCalls != 0 || f.cases.createCalls != 0 || len(f.notifier.notifications) != 0 {
				t.Fatalf("事实不足时必须静默跳过: sales=%d pending=%d create=%d notifications=%d", f.sales.calls, f.cases.pendingCalls, f.cases.createCalls, len(f.notifier.notifications))
			}
		})
	}
}

// TestReconcileObserveAutoSaleCreatesReviewCases 验证歧义、数量金额异常与业务校验冲突都转人工核对。
func TestReconcileObserveAutoSaleCreatesReviewCases(t *testing.T) {
	// cases 是各类必须人工核对的自动成交冲突。
	cases := []struct {
		// name 是子测试名称。
		name string
		// arrange 在当前夹具上预置冲突；f 只允许修改测试替身字段。
		arrange func(f *reconcileTestFixture)
		// wantReason 是待办必须使用的固定中文原因。
		wantReason string
		// wantAmountCents 是供人工参考的订单金额，单位为分。
		wantAmountCents int64
		// wantRegisterCalls 是成交登记端口预期调用次数。
		wantRegisterCalls int
	}{
		{name: "多条在售采购单", arrange: func(f *reconcileTestFixture) { f.listed.purchaseIDs = []int64{11, 12} }, wantReason: "同账号同商品存在多条在售采购单，无法唯一匹配", wantAmountCents: 1000},
		{name: "订单数量非单件", arrange: func(f *reconcileTestFixture) { f.orders.candidate.Quantity = " 2 " }, wantReason: "订单数量非单件，需人工核对后登记", wantAmountCents: 1000},
		{name: "订单金额不可解析", arrange: func(f *reconcileTestFixture) { f.orders.candidate.AmountValid = false }, wantReason: "订单金额无法解析或不大于零，需人工核对", wantAmountCents: 0},
		{name: "订单金额为零", arrange: func(f *reconcileTestFixture) { f.orders.candidate.AmountCents = 0 }, wantReason: "订单金额无法解析或不大于零，需人工核对", wantAmountCents: 0},
		{name: "订单金额为负", arrange: func(f *reconcileTestFixture) { f.orders.candidate.AmountCents = -5 }, wantReason: "订单金额无法解析或不大于零，需人工核对", wantAmountCents: -5},
		{name: "登记输入校验失败", arrange: func(f *reconcileTestFixture) { f.sales.err = invalid("模拟登记输入非法") }, wantReason: "自动登记未通过业务校验，需人工核对", wantAmountCents: 1000, wantRegisterCalls: 1},
		{name: "订单未付款", arrange: func(f *reconcileTestFixture) { f.sales.err = ErrOrderNotPaid }, wantReason: "自动登记未通过业务校验，需人工核对", wantAmountCents: 1000, wantRegisterCalls: 1},
		{name: "采购单不存在", arrange: func(f *reconcileTestFixture) { f.sales.err = ErrPurchaseNotFound }, wantReason: "自动登记未通过业务校验，需人工核对", wantAmountCents: 1000, wantRegisterCalls: 1},
	}
	// testCase 是当前遍历的人工核对冲突组合。
	for _, testCase := range cases {
		// 子测试上下文 t 用于分别报告冲突原因。
		t.Run(testCase.name, func(t *testing.T) {
			// f 是注入当前冲突的独立夹具。
			f := newReconcileTestFixture(t)
			testCase.arrange(&f)
			f.service.ObserveCommittedOrders(context.Background(), 1, reconcileAutoObservation())
			if len(f.cases.records) != 1 || f.sales.calls != testCase.wantRegisterCalls {
				t.Fatalf("冲突必须只创建一条待办: records=%+v registerCalls=%d", f.cases.records, f.sales.calls)
			}
			// saved 是落库后的自动成交人工待办。
			saved := f.cases.records[1]
			if saved.CaseType != ReconcileCaseTypeAutoSale || saved.PurchaseID != 11 || saved.SaleID != 0 || saved.Reason != testCase.wantReason {
				t.Fatalf("人工待办类别、线索或原因异常: %+v", saved)
			}
			if saved.CookieID != "cookie-1" || saved.ItemID != "item-1" || saved.OrderStatus != "pending_ship" || saved.AmountCents != testCase.wantAmountCents {
				t.Fatalf("人工待办订单事实异常: %+v", saved)
			}
			if saved.Status != ReconcileCaseStatusPending || saved.ActiveKey != "1:auto_sale_review:order-1" || saved.CreatedAtUnix != reconcileTestNowUnix || saved.UpdatedAtUnix != reconcileTestNowUnix {
				t.Fatalf("人工待办生命周期字段异常: %+v", saved)
			}
			if f.listed.gotLimit != 2 || f.listed.gotCookieID != "cookie-1" || f.listed.gotItemID != "item-1" {
				t.Fatalf("在售查询必须固定上限并透传连接键: %+v", f.listed)
			}
			if len(f.notifier.notifications) != 1 {
				t.Fatalf("首次创建人工待办必须通知一次: %+v", f.notifier.notifications)
			}
			// notification 是唯一一条人工核对通知。
			notification := f.notifier.notifications[0]
			if notification.Action != "核对自动成交结果" || notification.IdempotencyKey != "resale-reconcile-case-1" || notification.Reason != saved.Reason {
				t.Fatalf("人工核对通知内容异常: %+v", notification)
			}
		})
	}
}

// TestReconcileObserveAutoSaleRegisterOutcomes 验证成功、幂等成功与瞬时故障均不创建人工待办。
func TestReconcileObserveAutoSaleRegisterOutcomes(t *testing.T) {
	// cases 是成功、并发已登记与瞬时错误三种登记结果。
	cases := []struct {
		// name 是子测试名称。
		name string
		// registerErr 是成交登记端口预置错误，nil 表示成功。
		registerErr error
	}{
		{name: "登记成功"},
		{name: "并发登记已存在", registerErr: ErrSaleAlreadyExists},
		{name: "瞬时登记故障", registerErr: errors.New("模拟成交登记瞬时失败")},
	}
	// testCase 是当前遍历的登记结果。
	for _, testCase := range cases {
		// 子测试上下文 t 用于分别报告登记结果。
		t.Run(testCase.name, func(t *testing.T) {
			// f 是注入当前登记结果的独立夹具。
			f := newReconcileTestFixture(t)
			f.sales.err = testCase.registerErr
			f.service.ObserveCommittedOrders(context.Background(), 1, reconcileAutoObservation())
			if f.sales.calls != 1 || len(f.sales.purchaseIDs) != 1 || f.sales.purchaseIDs[0] != 11 {
				t.Fatalf("唯一在售采购单必须只登记一次: %+v", f.sales)
			}
			if len(f.sales.inputs) != 1 || f.sales.inputs[0].OrderID != "order-1" || f.sales.inputs[0].SoldAtUnix != 0 {
				t.Fatalf("登记输入只能携带订单标识与零成交时间: %+v", f.sales.inputs)
			}
			if len(f.cases.records) != 0 || len(f.notifier.notifications) != 0 {
				t.Fatalf("成功、幂等成功与瞬时故障都不得转人工: records=%+v notifications=%+v", f.cases.records, f.notifier.notifications)
			}
		})
	}
}

// TestReconcileObserveAutoSaleAcceptsPaidStatuses 验证三个已付款状态都会进入同一唯一匹配登记路径。
func TestReconcileObserveAutoSaleAcceptsPaidStatuses(t *testing.T) {
	// statuses 是允许自动成交的闭集。
	statuses := []string{"pending_ship", "shipped", "completed"}
	// status 是当前遍历的订单最新状态。
	for _, status := range statuses {
		// 子测试上下文 t 用于分别报告订单状态。
		t.Run(status, func(t *testing.T) {
			// f 是默认唯一在售的自动成交夹具。
			f := newReconcileTestFixture(t)
			f.service.ObserveCommittedOrders(context.Background(), 1, []OrderStatusObservation{{OrderID: "order-1", FromStatus: "", ToStatus: status}})
			if f.sales.calls != 1 || len(f.cases.records) != 0 {
				t.Fatalf("已付款状态必须自动登记成功: status=%q sales=%d records=%+v", status, f.sales.calls, f.cases.records)
			}
		})
	}
	if reconcileAutoSaleStatus("processing") || reconcileAutoSaleStatus("cancelled") || reconcileAutoSaleStatus("") {
		t.Fatal("未付款、关闭与空状态不得进入自动成交")
	}
}

// TestReconcileEnsurePendingCaseDeduplicatesAndContainsFailures 验证待办去重及仓储、通知故障均只局部跳过。
func TestReconcileEnsurePendingCaseDeduplicatesAndContainsFailures(t *testing.T) {
	// cases 覆盖已有未结案、去重查询故障、创建故障、并发冲突与通知故障。
	cases := []struct {
		// name 是子测试名称。
		name string
		// arrange 在当前夹具上预置待办仓储或通知行为；f 只允许修改测试替身字段。
		arrange func(f *reconcileTestFixture)
		// wantCreateCalls、wantNotifications 是创建与通知端口预期调用次数。
		wantCreateCalls, wantNotifications int
	}{
		{name: "已有未结案待办", arrange: func(f *reconcileTestFixture) { f.cases.pendingFound = true }, wantCreateCalls: 0, wantNotifications: 0},
		{name: "未结案查询故障", arrange: func(f *reconcileTestFixture) { f.cases.pendingErr = errors.New("模拟待办去重查询失败") }, wantCreateCalls: 0, wantNotifications: 0},
		{name: "创建待办故障", arrange: func(f *reconcileTestFixture) { f.cases.createErr = errors.New("模拟待办创建失败") }, wantCreateCalls: 1, wantNotifications: 0},
		{name: "并发创建冲突", arrange: func(f *reconcileTestFixture) { f.cases.createDuplicate = true }, wantCreateCalls: 1, wantNotifications: 0},
		{name: "通知故障不影响待办", arrange: func(f *reconcileTestFixture) { f.notifier.err = errors.New("模拟对账通知失败") }, wantCreateCalls: 1, wantNotifications: 1},
	}
	// testCase 是当前遍历的待办去重或故障组合。
	for _, testCase := range cases {
		// 子测试上下文 t 用于分别报告待办处理路径。
		t.Run(testCase.name, func(t *testing.T) {
			// f 通过两条在售采购单稳定触发自动成交人工待办。
			f := newReconcileTestFixture(t)
			f.listed.purchaseIDs = []int64{11, 12}
			testCase.arrange(&f)
			f.service.ObserveCommittedOrders(context.Background(), 1, reconcileAutoObservation())
			if f.cases.pendingCalls != 1 || f.cases.createCalls != testCase.wantCreateCalls || len(f.notifier.notifications) != testCase.wantNotifications {
				t.Fatalf("待办去重或故障收口异常: pending=%d create=%d notifications=%d", f.cases.pendingCalls, f.cases.createCalls, len(f.notifier.notifications))
			}
		})
	}
}

// TestReconcileEnsurePendingCaseSkipsRepeatedNotification 验证同一未结案订单重复观测只创建并通知一次。
func TestReconcileEnsurePendingCaseSkipsRepeatedNotification(t *testing.T) {
	// f 通过在售歧义创建一条自动成交人工待办。
	f := newReconcileTestFixture(t)
	f.listed.purchaseIDs = []int64{11, 12}
	f.service.ObserveCommittedOrders(context.Background(), 1, reconcileAutoObservation())
	// f.cases.pendingFound 模拟第二次观测时真实仓储已经能按 activeKey 找到首条待办。
	f.cases.pendingFound = true
	f.cases.pendingCase = f.cases.records[1]
	f.service.ObserveCommittedOrders(context.Background(), 1, reconcileAutoObservation())
	if f.cases.createCalls != 1 || len(f.cases.records) != 1 || len(f.notifier.notifications) != 1 || f.cases.pendingCalls != 2 {
		t.Fatalf("重复观测不得重复创建或通知: create=%d records=%d notifications=%d pending=%d", f.cases.createCalls, len(f.cases.records), len(f.notifier.notifications), f.cases.pendingCalls)
	}
}

// TestReconcileEnsurePendingCaseClipsMultibyteReason 验证超长中文原因按字符而非字节截断，且通知使用同一摘要。
func TestReconcileEnsurePendingCaseClipsMultibyteReason(t *testing.T) {
	// f 是默认对账夹具。
	f := newReconcileTestFixture(t)
	// longReason 是三百个中文汉字组成的超长人工核对原因。
	longReason := strings.Repeat("核", 300)
	f.service.ensurePendingCase(context.Background(), ReconcileCase{UserID: 1, CaseType: ReconcileCaseTypeAutoSale, OrderID: "order-long", Reason: longReason}, "核对自动成交结果")
	// saved 是实际保存的待办。
	saved := f.cases.records[1]
	if len([]rune(saved.Reason)) != maxReconcileReasonRunes || saved.Reason != strings.Repeat("核", maxReconcileReasonRunes) {
		t.Fatalf("超长中文原因必须完整截断到 255 个字符: runes=%d", len([]rune(saved.Reason)))
	}
	if len(f.notifier.notifications) != 1 || f.notifier.notifications[0].Reason != saved.Reason {
		t.Fatalf("通知必须使用与持久化一致的截断原因: %+v", f.notifier.notifications)
	}
}
