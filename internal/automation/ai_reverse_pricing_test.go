package automation

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// reversePricingPacingProbeKey 是测试专用的上下文键类型，用来确认编排包裹的节流标记
// 一路穿过 openShipmentConsignSession 派生出的 MTOP 请求上下文并最终到达平台客户端。
// mtop 的 pacingContextKey 是私有类型，测试无法直接断言它，因此用自己的键做等价观测。
type reversePricingPacingProbeKey struct{}

// reversePricingPacingProbe 记录反向改价编排在真正联系平台前调用节流包裹函数的次数。
type reversePricingPacingProbe struct {
	// calls 保存节流包裹函数被调用的次数；跳过与无候选路径必须为零。
	calls int
}

// reversePricingMTopSpy 是反向改价专用的平台客户端替身，实现 mtop.Client 的全部方法。
// 本包已有的 fakeMTop 在改价入口丢弃上下文，无法证明后台节流标记生效，因此这里单独实现并捕获上下文。
type reversePricingMTopSpy struct {
	// adjustOk 是预置的平台业务成功标记。
	adjustOk bool
	// adjustRet 是预置的平台业务返回文本。
	adjustRet []string
	// adjustUpdated 是预置的扁平 Cookie 更新值；留空可避免触发本地凭证写回。
	adjustUpdated string
	// adjustErr 是预置的传输层错误；非空时请求结果不可确认。
	adjustErr error
	// adjustCalls 保存改价接口被调用的次数，是平台请求频率断言的唯一依据。
	adjustCalls int
	// adjustOrderIn 保存最后一次改价请求收到的订单标识。
	adjustOrderIn string
	// adjustCentsIn 保存最后一次改价请求收到的目标总价，单位为分。
	adjustCentsIn int64
	// adjustCookiesIn 保存最后一次改价请求收到的扁平 Cookie，仅用于确认凭证来自仓储。
	adjustCookiesIn string
	// adjustCtx 保存最后一次改价请求收到的上下文，用于断言后台节流标记确实随请求下发。
	adjustCtx context.Context
}

// 编译期保证替身满足平台客户端接口，签名漂移时在编译阶段就暴露而不是在运行期断言失败。
var _ mtop.Client = (*reversePricingMTopSpy)(nil)

// FetchUserProfile 在反向改价链路中不会被调用，返回零值即可。
func (s *reversePricingMTopSpy) FetchUserProfile(context.Context, string) (*mtop.UserProfileResult, error) {
	return nil, nil
}

// ConsignContext 在反向改价链路中不会被调用，返回零值即可。
func (s *reversePricingMTopSpy) ConsignContext(context.Context, string, string) (bool, []string, string, error) {
	return false, nil, "", nil
}

// AdjustOrderPriceContext 记录改价请求收到的订单、金额、凭证与上下文，并原样返回预置结果。
func (s *reversePricingMTopSpy) AdjustOrderPriceContext(ctx context.Context, cookiesStr, orderID string, priceCents int64) (bool, []string, string, error) {
	s.adjustCalls++
	s.adjustOrderIn = orderID
	s.adjustCentsIn = priceCents
	s.adjustCookiesIn = cookiesStr
	s.adjustCtx = ctx
	return s.adjustOk, s.adjustRet, s.adjustUpdated, s.adjustErr
}

// FetchItemsPage 在反向改价链路中不会被调用，返回零值即可。
func (s *reversePricingMTopSpy) FetchItemsPage(context.Context, string, int, int) (*mtop.ItemListResult, error) {
	return nil, nil
}

// FetchAllItems 在反向改价链路中不会被调用，返回零值即可。
func (s *reversePricingMTopSpy) FetchAllItems(context.Context, string, int, int) (*mtop.ItemListResult, error) {
	return nil, nil
}

// PublishItem 在反向改价链路中不会被调用，返回零值即可。
func (s *reversePricingMTopSpy) PublishItem(context.Context, string, mtop.PublishItemRequest) (*mtop.PublishItemResult, error) {
	return nil, nil
}

// RefreshTokenWithDeviceIDContext 在反向改价链路中不会被调用，返回零值即可。
func (s *reversePricingMTopSpy) RefreshTokenWithDeviceIDContext(context.Context, string, string) (*mtop.RefreshResult, error) {
	return nil, nil
}

// reversePricingNotificationProbe 同时实现自动化终态通知与无运行主键的人工处理通知两个可选接口。
// 只实现其中一个时，deliveryNotifier 会把人工处理通知降级为日志，导致告警断言失去意义。
type reversePricingNotificationProbe struct {
	// runCalls 保存自动化终态通知入口被调用的次数；反向改价链路不应产生该类通知。
	runCalls int
	// manualCalls 保存人工处理通知被推送的次数。
	manualCalls int
	// manualTriggerType 保存人工处理通知携带的触发类别。
	manualTriggerType string
	// manualAccountID 保存人工处理通知携带的账号标识。
	manualAccountID string
	// manualOrderID 保存人工处理通知携带的订单标识；候选歧义时必须为空串。
	manualOrderID string
	// manualItemID 保存人工处理通知携带的商品标识。
	manualItemID string
	// manualBuyerID 保存人工处理通知携带的买家标识。
	manualBuyerID string
	// manualAction 保存人工处理通知携带的环节名称。
	manualAction string
	// manualReason 保存人工处理通知携带的中文原因。
	manualReason string
	// manualChatID 保存人工处理通知携带的会话标识。
	manualChatID string
	// manualKey 保存人工处理通知携带的幂等键。
	manualKey string
}

// NotifyAutomationRun 记录自动化终态通知入口被调用的次数。
func (p *reversePricingNotificationProbe) NotifyAutomationRun(context.Context, int64, string, string, string, string, string, string) {
	p.runCalls++
}

// NotifyManualIntervention 记录无运行主键的人工处理通知的全部入参，供幂等键与订单号断言使用。
func (p *reversePricingNotificationProbe) NotifyManualIntervention(_ context.Context, triggerType, accountID, orderID, itemID, buyerID, action, reason, chatID, idempotencyKey string) {
	p.manualCalls++
	p.manualTriggerType = triggerType
	p.manualAccountID = accountID
	p.manualOrderID = orderID
	p.manualItemID = itemID
	p.manualBuyerID = buyerID
	p.manualAction = action
	p.manualReason = reason
	p.manualChatID = chatID
	p.manualKey = idempotencyKey
}

// installReversePricingPacingProbe 把编排使用的节流包裹函数换成记录型替身，并在用例结束后还原。
// t 是当前用例；返回值是记录型替身指针，调用方据此断言包裹次数与上下文标记。
// 还原是必须的：该变量是包级共享状态，泄漏会让同包后续用例读到被替换的实现。
func installReversePricingPacingProbe(t *testing.T) *reversePricingPacingProbe {
	t.Helper()
	// probe 保存本次用例的包裹次数。
	probe := &reversePricingPacingProbe{}
	// original 保存生产装配使用的原始节流包裹函数。
	original := reversePricingPacingContext
	reversePricingPacingContext = func(ctx context.Context) context.Context {
		probe.calls++
		return context.WithValue(ctx, reversePricingPacingProbeKey{}, true)
	}
	t.Cleanup(func() {
		reversePricingPacingContext = original
	})
	return probe
}

// setReversePricingSwitches 写入测试账号的三个 AI 开关。
// t 是当前用例；store 是测试库；aiEnabled 是 AI 议价开关；autoAdjust 是真实自动改价开关；reverse 是独立反向改价开关。
func setReversePricingSwitches(t *testing.T, store *db.Store, aiEnabled, autoAdjust, reverse bool) {
	t.Helper()
	// ctx 是开关写入使用的上下文。
	ctx := context.Background()
	// upsertErr 是开关写入错误；写不进去时后续断言没有对照物。
	upsertErr := store.AIReply.UpsertSettings(ctx, "cid", db.AIReplySettings{
		AIEnabled:              aiEnabled,
		AutoAdjustPriceEnabled: autoAdjust,
		ReversePriceEnabled:    reverse,
		AIMode:                 "bargain_only",
	})
	if upsertErr != nil {
		t.Fatalf("写入反向改价开关失败: %v", upsertErr)
	}
}

// seedReversePricingQuote 写入一条待领取的 AI 报价并返回其主键。
// t 是当前用例；store 是测试库；chatID、buyerID、itemID 是报价归属四维事实中的三项，账号固定为 cid；
// priceCents 是单件成交报价，单位为分。返回值是该报价的持久化主键。
func seedReversePricingQuote(t *testing.T, store *db.Store, chatID, buyerID, itemID string, priceCents int64) int64 {
	t.Helper()
	// ctx 是报价写入与主键读取共用的上下文。
	ctx := context.Background()
	// replaceErr 是报价写入错误。
	replaceErr := store.AIReply.ReplacePendingQuote(ctx, db.AIBargainQuote{
		CookieID:   "cid",
		ChatID:     chatID,
		BuyerID:    buyerID,
		ItemID:     itemID,
		PriceCents: priceCents,
	}, time.Now().Add(time.Hour).Unix())
	if replaceErr != nil {
		t.Fatalf("写入待领取报价失败: %v", replaceErr)
	}
	// quoteID 是刚写入的报价主键；它必须与夹具写入的那条报价一致。
	quoteID, quoteErr := store.AIReply.LatestPendingQuoteID(ctx, "cid", chatID, buyerID, itemID, time.Now().UTC().Unix())
	if quoteErr != nil || quoteID <= 0 {
		t.Fatalf("读取刚写入的报价主键失败: id=%d err=%v", quoteID, quoteErr)
	}
	return quoteID
}

// seedReversePricingOrder 写入一笔归属测试账号的订单夹具。
// t 是当前用例；store 是测试库；orderID 是订单标识；buyerID、itemID 定位买家与商品；
// status 是写入订单表的原始状态取值；quantity 是购买数量文本；createdAt 是订单创建时间文本。
func seedReversePricingOrder(t *testing.T, store *db.Store, orderID, buyerID, itemID, status, quantity, createdAt string) {
	t.Helper()
	// upsertErr 是订单写入错误。
	upsertErr := store.Orders.Upsert(context.Background(), orderID, db.OrderUpsertOpts{
		CookieID:    "cid",
		BuyerID:     buyerID,
		ItemID:      itemID,
		OrderStatus: status,
		Quantity:    quantity,
		CreatedAt:   createdAt,
	})
	if upsertErr != nil {
		t.Fatalf("写入订单夹具 %s 失败: %v", orderID, upsertErr)
	}
}

// reversePricingAuditRepo 返回与编排共用同一条连接池与方言的审计仓储，供用例预置或读取决策。
// store 是测试库；返回值是组合根挂在 Store 上的审计仓储实例，与生产编排读取的是同一个窄入口。
func reversePricingAuditRepo(store *db.Store) *db.AIReversePricingRuns {
	return store.AIReversePricing
}

// readReversePricingAudit 读取指定报价已经落库的终态决策审计。
// t 是当前用例；store 是测试库；quoteID 是报价主键。返回值是该报价的审计记录；没有记录时用例直接失败。
func readReversePricingAudit(t *testing.T, store *db.Store, quoteID int64) db.AIReversePricingRun {
	t.Helper()
	// run 保存读回的审计决策；scanErr 非空时说明查询本身失败。
	run, scanErr := reversePricingAuditRepo(store).FindByQuote(context.Background(), "cid", quoteID)
	if scanErr != nil {
		t.Fatalf("读取反向改价审计失败: %v", scanErr)
	}
	if run == nil {
		t.Fatalf("报价 %d 应当已经留下终态决策审计", quoteID)
	}
	return *run
}

// countReversePricingAudit 统计测试账号已经落库的反向改价决策条数。
// t 是当前用例；store 是测试库。返回值是审计表内归属 cid 的记录条数。
func countReversePricingAudit(t *testing.T, store *db.Store) int {
	t.Helper()
	// total 保存统计结果。
	var total int
	// scanErr 是统计查询错误。
	scanErr := store.DB.QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM ai_reverse_pricing_runs WHERE cookie_id='cid'`).Scan(&total)
	if scanErr != nil {
		t.Fatalf("统计反向改价审计条数失败: %v", scanErr)
	}
	return total
}

// reversePricingQuoteStatus 读取指定报价当前持久化的状态。
// t 是当前用例；store 是测试库；quoteID 是报价主键。返回值是报价状态文本。
func reversePricingQuoteStatus(t *testing.T, store *db.Store, quoteID int64) string {
	t.Helper()
	// status 保存报价当前状态。
	var status string
	// scanErr 是状态查询错误。
	scanErr := store.DB.QueryRowContext(context.Background(),
		`SELECT status FROM ai_bargain_quotes WHERE id=?`, quoteID).Scan(&status)
	if scanErr != nil {
		t.Fatalf("读取报价状态失败: %v", scanErr)
	}
	return status
}

// reversePricingTask 构造一条不含订单号的反向改价事件。
// 订单号刻意留空：反向改价的改价目标必须由「同一买家 + 同一商品」的未付款候选唯一性决定，
// 而不是由调用方事件携带，否则调用方就能绕过歧义判定直接指定改价订单。
// chatID、buyerID、itemID 是会话、买家与商品标识；返回值是事件事实。
func reversePricingTask(chatID, buyerID, itemID string) Task {
	return Task{AccountID: "cid", TriggerType: TriggerOrderCreated, ChatID: chatID, BuyerID: buyerID, ItemID: itemID}
}

// TestAIReversePricingDisabledByDefault 验证账号从未配置 AI 开关时反向改价完全不参与。
// 迁移把反向开关默认值落为关闭，未显式开启的账号不得接管任何事件，也不得产生审计与平台请求。
func TestAIReversePricingDisabledByDefault(t *testing.T) {
	// store、cleanup 保存反向改价测试数据库及关闭责任。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本次用例共用的上下文。
	ctx := context.Background()
	// spy 记录是否真的有改价请求触达平台。
	spy := &reversePricingMTopSpy{adjustOk: true}
	// probe 记录是否有人工处理通知被推送。
	probe := &reversePricingNotificationProbe{}
	// pacing 记录编排是否包裹了后台节流标记。
	pacing := installReversePricingPacingProbe(t)
	// center 是注入测试替身的自动化中心。
	center := NewWithDependencies(store, nil, nil, CenterDependencies{MTop: spy, Notifier: probe})
	seedReversePricingQuote(t, store, "chat-default", "buyer-default", "item-default", 990)
	seedReversePricingOrder(t, store, "order-default", "buyer-default", "item-default", "processing", "1", "2026-01-01 10:00:00")

	// handled、handleErr 是本次事件的处理结果与错误；账号没有 AI 配置行，两个开关都必须按关闭处理。
	handled, handleErr := center.HandleAIReversePricing(ctx, reversePricingTask("chat-default", "buyer-default", "item-default"))
	if handled || handleErr != nil {
		t.Fatalf("默认关闭时不得接管事件: handled=%v err=%v", handled, handleErr)
	}
	// auditTotal 是本次事件之后归属该账号的审计条数。
	auditTotal := countReversePricingAudit(t, store)
	if spy.adjustCalls != 0 || pacing.calls != 0 || probe.manualCalls != 0 || auditTotal != 0 {
		t.Fatalf("默认关闭时不得产生任何副作用: adjust=%d pacing=%d manual=%d audit=%d",
			spy.adjustCalls, pacing.calls, probe.manualCalls, auditTotal)
	}
}

// TestAIReversePricingRequiresBothSwitches 验证反向改价只在「反向开关与自动改价开关同时为真」时生效。
// 反向开关是独立能力开关，单独开启不得改任何订单价格；AI 议价开关刻意不参与判定，
// 否则商家没有开启 AI 议价时本能力将无法独立启用。
func TestAIReversePricingRequiresBothSwitches(t *testing.T) {
	// cases 覆盖两个改价开关的四种组合，外加一条「AI 议价关闭但两个改价开关全真」的独立组合。
	cases := []struct {
		// name 是子用例名称。
		name string
		// aiEnabled 是 AI 议价开关；它刻意不参与反向改价判定。
		aiEnabled bool
		// autoAdjust 是账号的真实自动改价开关。
		autoAdjust bool
		// reverse 是独立的反向改价开关。
		reverse bool
		// wantCalls 是该组合下允许触达平台的改价请求次数。
		wantCalls int
	}{
		{"两个改价开关均关闭", true, false, false, 0},
		{"仅反向开关开启", true, false, true, 0},
		{"仅自动改价开启", true, true, false, 0},
		{"两个改价开关全真", true, true, true, 1},
		{"AI 议价关闭但两个改价开关全真", false, true, true, 1},
	}
	// testCase 是当前待验证的开关组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// store、cleanup 保存该组合独立的测试数据库及关闭责任；独立库避免候选订单跨组合累积成歧义。
			store, cleanup := newAutomationTestStore(t)
			defer cleanup()
			// ctx 是该组合共用的上下文。
			ctx := context.Background()
			// spy 记录改价请求触达平台的次数。
			spy := &reversePricingMTopSpy{adjustOk: true, adjustRet: []string{"SUCCESS::调用成功"}}
			// probe 记录人工处理通知次数。
			probe := &reversePricingNotificationProbe{}
			// center 是注入测试替身的自动化中心。
			center := NewWithDependencies(store, nil, nil, CenterDependencies{MTop: spy, Notifier: probe})
			setReversePricingSwitches(t, store, testCase.aiEnabled, testCase.autoAdjust, testCase.reverse)
			seedReversePricingQuote(t, store, "chat-switch", "buyer-switch", "item-switch", 990)
			seedReversePricingOrder(t, store, "order-switch", "buyer-switch", "item-switch", "processing", "1", "2026-01-01 10:00:00")

			// handled、handleErr 是该组合下的处理结果与错误。
			handled, handleErr := center.HandleAIReversePricing(ctx, reversePricingTask("chat-switch", "buyer-switch", "item-switch"))
			if handleErr != nil {
				t.Fatalf("开关组合 %q 不应返回错误: %v", testCase.name, handleErr)
			}
			// handledWant 表示该组合是否应当被反向改价链路做出终态决策。
			handledWant := testCase.wantCalls > 0
			if handled != handledWant {
				t.Fatalf("开关组合 %q 接管结果错误: handled=%v want=%v", testCase.name, handled, handledWant)
			}
			if spy.adjustCalls != testCase.wantCalls {
				t.Fatalf("开关组合 %q 平台请求次数错误: calls=%d want=%d", testCase.name, spy.adjustCalls, testCase.wantCalls)
			}
		})
	}
}

// TestAIReversePricingRefusesAmbiguousCandidates 验证同一买家在同一商品下存在多笔未付款订单时不猜单。
// 猜单会把改价打到错误订单上，因此必须零平台请求、写入跳过审计并推送人工处理通知。
func TestAIReversePricingRefusesAmbiguousCandidates(t *testing.T) {
	// store、cleanup 保存歧义场景测试数据库及关闭责任。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本次用例共用的上下文。
	ctx := context.Background()
	// spy 记录是否有改价请求触达平台。
	spy := &reversePricingMTopSpy{adjustOk: true}
	// probe 记录人工处理通知的入参。
	probe := &reversePricingNotificationProbe{}
	// pacing 记录编排是否包裹了后台节流标记。
	pacing := installReversePricingPacingProbe(t)
	// center 是注入测试替身的自动化中心。
	center := NewWithDependencies(store, nil, nil, CenterDependencies{MTop: spy, Notifier: probe})
	setReversePricingSwitches(t, store, true, true, true)
	// quoteID 是本次聊天谈拢的可消费报价主键。
	quoteID := seedReversePricingQuote(t, store, "chat-ambiguous", "buyer-ambiguous", "item-ambiguous", 990)
	seedReversePricingOrder(t, store, "order-ambiguous-1", "buyer-ambiguous", "item-ambiguous", "processing", "1", "2026-01-01 10:00:00")
	seedReversePricingOrder(t, store, "order-ambiguous-2", "buyer-ambiguous", "item-ambiguous", "1", "1", "2026-01-01 11:00:00")

	// handled、handleErr 是本次事件的处理结果与错误；歧义是一次终态决策，因此必须接管且不报错。
	handled, handleErr := center.HandleAIReversePricing(ctx, reversePricingTask("chat-ambiguous", "buyer-ambiguous", "item-ambiguous"))
	if !handled || handleErr != nil {
		t.Fatalf("候选歧义必须接管且不报错: handled=%v err=%v", handled, handleErr)
	}
	if spy.adjustCalls != 0 || pacing.calls != 0 {
		t.Fatalf("候选歧义不得联系平台: adjust=%d pacing=%d", spy.adjustCalls, pacing.calls)
	}
	if probe.manualCalls != 1 {
		t.Fatalf("候选歧义必须推送一次人工处理通知: calls=%d", probe.manualCalls)
	}
	if probe.manualAction != reversePricingActionLabel {
		t.Fatalf("人工处理通知环节名称错误: %q", probe.manualAction)
	}
	if !strings.HasPrefix(probe.manualKey, "manual-intervention:reverse-pricing-ambiguous:") {
		t.Fatalf("候选歧义幂等键前缀错误: %q", probe.manualKey)
	}
	if probe.manualOrderID != "" {
		t.Fatalf("候选歧义不得声称已锁定订单: %q", probe.manualOrderID)
	}
	// run 是本次歧义决策落库的审计事实。
	run := readReversePricingAudit(t, store, quoteID)
	if run.Status != "skipped" || run.OrderID != "" || run.PriceCents != 0 {
		t.Fatalf("候选歧义审计错误: status=%q order=%q cents=%d", run.Status, run.OrderID, run.PriceCents)
	}
	if reversePricingQuoteStatus(t, store, quoteID) != "pending" {
		t.Fatalf("候选歧义不得收口报价，报价应保持待领取")
	}
}

// TestAIReversePricingSkipsWhenNoUnpaidCandidate 验证没有未付款候选订单时不执行、不写审计、不消费报价。
// 写审计会永久消耗该报价的唯一性，让它在订单稍后出现时再也无法被评估。
func TestAIReversePricingSkipsWhenNoUnpaidCandidate(t *testing.T) {
	// store、cleanup 保存无候选场景测试数据库及关闭责任。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本次用例共用的上下文。
	ctx := context.Background()
	// spy 记录是否有改价请求触达平台。
	spy := &reversePricingMTopSpy{adjustOk: true}
	// probe 记录人工处理通知次数。
	probe := &reversePricingNotificationProbe{}
	// pacing 记录编排是否包裹了后台节流标记。
	pacing := installReversePricingPacingProbe(t)
	// center 是注入测试替身的自动化中心。
	center := NewWithDependencies(store, nil, nil, CenterDependencies{MTop: spy, Notifier: probe})
	setReversePricingSwitches(t, store, true, true, true)
	// quoteID 是本次聊天谈拢的可消费报价主键。
	quoteID := seedReversePricingQuote(t, store, "chat-empty", "buyer-empty", "item-empty", 990)
	// 已付款订单不属于未付款候选，写入它是为了证明候选查询按状态集合过滤而不是按买家与商品全取。
	seedReversePricingOrder(t, store, "order-paid", "buyer-empty", "item-empty", "pending_ship", "1", "2026-01-01 10:00:00")

	// handled、handleErr 是本次事件的处理结果与错误；没有候选时反向改价完全不参与。
	handled, handleErr := center.HandleAIReversePricing(ctx, reversePricingTask("chat-empty", "buyer-empty", "item-empty"))
	if handled || handleErr != nil {
		t.Fatalf("没有未付款候选时不得接管事件: handled=%v err=%v", handled, handleErr)
	}
	if spy.adjustCalls != 0 || pacing.calls != 0 || probe.manualCalls != 0 {
		t.Fatalf("没有未付款候选时不得产生副作用: adjust=%d pacing=%d manual=%d",
			spy.adjustCalls, pacing.calls, probe.manualCalls)
	}
	if countReversePricingAudit(t, store) != 0 {
		t.Fatalf("没有未付款候选时不得写审计")
	}
	if reversePricingQuoteStatus(t, store, quoteID) != "pending" {
		t.Fatalf("没有未付款候选时报价必须保持待领取")
	}
}

// TestAIReversePricingStopsAtDailyLimit 验证滚动窗口内已用满日上限时本次不执行。
// 日上限按终态决策条数统计，被本地闸门拦下的决策同样占用额度；触达上限只写审计与日志，
// 不推送人工处理通知，避免可预期的频率保护淹没真正需要人工介入的告警。
func TestAIReversePricingStopsAtDailyLimit(t *testing.T) {
	// store、cleanup 保存日上限场景测试数据库及关闭责任。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本次用例共用的上下文。
	ctx := context.Background()
	// spy 记录是否有改价请求触达平台。
	spy := &reversePricingMTopSpy{adjustOk: true}
	// probe 记录人工处理通知次数。
	probe := &reversePricingNotificationProbe{}
	// pacing 记录编排是否包裹了后台节流标记。
	pacing := installReversePricingPacingProbe(t)
	// center 是注入测试替身的自动化中心。
	center := NewWithDependencies(store, nil, nil, CenterDependencies{MTop: spy, Notifier: probe})
	setReversePricingSwitches(t, store, true, true, true)
	// nowUnix 是本次用例使用的决策时间（Unix 秒），预置历史决策与窗口判定共用它。
	nowUnix := time.Now().UTC().Unix()
	// index 是当前预置的第几条历史决策；它们使用与测试报价不同的 quote_id，避免被幂等预检提前拦下。
	for index := 0; index < reversePricingDailyLimit; index++ {
		// seedErr 是历史决策写入错误。
		_, seedErr := reversePricingAuditRepo(store).Append(ctx, db.AIReversePricingRun{
			CookieID:      "cid",
			QuoteID:       int64(9001 + index),
			ChatID:        "chat-history",
			BuyerID:       "buyer-history",
			ItemID:        "item-history",
			OrderID:       "order-history",
			Status:        "adjusted",
			CreatedAtUnix: nowUnix,
		})
		if seedErr != nil {
			t.Fatalf("预置历史决策失败: %v", seedErr)
		}
	}
	// quoteID 是本次仍可消费的报价主键。
	quoteID := seedReversePricingQuote(t, store, "chat-limited", "buyer-limited", "item-limited", 990)
	seedReversePricingOrder(t, store, "order-limited", "buyer-limited", "item-limited", "processing", "1", "2026-01-01 10:00:00")

	// handled、handleErr 是本次事件的处理结果与错误；触达日上限是一次终态决策，因此必须接管且不报错。
	handled, handleErr := center.HandleAIReversePricing(ctx, reversePricingTask("chat-limited", "buyer-limited", "item-limited"))
	if !handled || handleErr != nil {
		t.Fatalf("触达日上限必须接管且不报错: handled=%v err=%v", handled, handleErr)
	}
	if spy.adjustCalls != 0 || pacing.calls != 0 {
		t.Fatalf("触达日上限不得联系平台: adjust=%d pacing=%d", spy.adjustCalls, pacing.calls)
	}
	if probe.manualCalls != 0 {
		t.Fatalf("触达日上限只写审计与日志，不得推送人工处理通知: calls=%d", probe.manualCalls)
	}
	// run 是触达日上限的跳过审计；它记录本来会被改价的那笔订单，便于人工核对。
	run := readReversePricingAudit(t, store, quoteID)
	if run.Status != "skipped" || run.OrderID != "order-limited" || run.PriceCents != 0 {
		t.Fatalf("触达日上限审计错误: status=%q order=%q cents=%d", run.Status, run.OrderID, run.PriceCents)
	}
	if countReversePricingAudit(t, store) != reversePricingDailyLimit+1 {
		t.Fatalf("日上限决策必须计入审计: total=%d", countReversePricingAudit(t, store))
	}
}

// TestAIReversePricingWrapsBackgroundPacingAndWritesAudit 验证成功路径在联系平台前包裹后台节流标记并写入审计。
// 自动化现有改价路径没有标记后台节流，反向改价必须自己包裹，否则会退回默认的 2 秒账号间隔。
func TestAIReversePricingWrapsBackgroundPacingAndWritesAudit(t *testing.T) {
	// store、cleanup 保存成功路径测试数据库及关闭责任。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本次用例共用的上下文。
	ctx := context.Background()
	// spy 明确确认订单改价成功，并捕获改价请求收到的上下文。
	spy := &reversePricingMTopSpy{adjustOk: true, adjustRet: []string{"SUCCESS::调用成功"}}
	// probe 记录人工处理通知次数；成功路径不得告警。
	probe := &reversePricingNotificationProbe{}
	// pacing 记录节流包裹函数被调用的次数。
	pacing := installReversePricingPacingProbe(t)
	// center 是注入测试替身的自动化中心。
	center := NewWithDependencies(store, nil, nil, CenterDependencies{MTop: spy, Notifier: probe})
	setReversePricingSwitches(t, store, true, true, true)
	// quoteID 是本次聊天谈拢的可消费报价主键。
	quoteID := seedReversePricingQuote(t, store, "chat-ok", "buyer-ok", "item-ok", 990)
	seedReversePricingOrder(t, store, "order-ok", "buyer-ok", "item-ok", "processing", "1", "2026-01-01 10:00:00")

	// handled、handleErr 是本次事件的处理结果与错误。
	handled, handleErr := center.HandleAIReversePricing(ctx, reversePricingTask("chat-ok", "buyer-ok", "item-ok"))
	if !handled || handleErr != nil {
		t.Fatalf("成功路径必须接管且不报错: handled=%v err=%v", handled, handleErr)
	}
	if spy.adjustCalls != 1 || spy.adjustOrderIn != "order-ok" || spy.adjustCentsIn != 990 {
		t.Fatalf("平台请求入参错误: calls=%d order=%q cents=%d", spy.adjustCalls, spy.adjustOrderIn, spy.adjustCentsIn)
	}
	if pacing.calls != 1 {
		t.Fatalf("联系平台前必须包裹一次后台节流: calls=%d", pacing.calls)
	}
	if spy.adjustCtx == nil || spy.adjustCtx.Value(reversePricingPacingProbeKey{}) != true {
		t.Fatalf("后台节流标记必须随改价请求上下文下发到平台客户端")
	}
	if probe.manualCalls != 0 || probe.runCalls != 0 {
		t.Fatalf("成功路径不得推送通知: manual=%d run=%d", probe.manualCalls, probe.runCalls)
	}
	// run 是成功决策落库的审计事实。
	run := readReversePricingAudit(t, store, quoteID)
	if run.Status != "adjusted" || run.OrderID != "order-ok" || run.PriceCents != 990 {
		t.Fatalf("成功审计错误: status=%q order=%q cents=%d", run.Status, run.OrderID, run.PriceCents)
	}
	if reversePricingQuoteStatus(t, store, quoteID) != "adjusted" {
		t.Fatalf("成功路径必须把报价收口为 adjusted")
	}
}

// TestAIReversePricingUncertainResultNeedsReviewWithoutReplay 验证结果不确定时收敛为人工核对且禁止自动重放。
// 未分类传输错误意味着请求可能已被平台执行，重放会造成价格状态无法判定。
func TestAIReversePricingUncertainResultNeedsReviewWithoutReplay(t *testing.T) {
	// store、cleanup 保存不确定结果场景测试数据库及关闭责任。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本次用例共用的上下文。
	ctx := context.Background()
	// spy 返回未分类的传输错误：请求可能已被平台执行，必须收敛为人工核对。
	spy := &reversePricingMTopSpy{adjustErr: errors.New("连接中断")}
	// probe 记录人工处理通知的入参。
	probe := &reversePricingNotificationProbe{}
	// center 是注入测试替身的自动化中心。
	center := NewWithDependencies(store, nil, nil, CenterDependencies{MTop: spy, Notifier: probe})
	setReversePricingSwitches(t, store, true, true, true)
	// quoteID 是本次聊天谈拢的可消费报价主键。
	quoteID := seedReversePricingQuote(t, store, "chat-uncertain", "buyer-uncertain", "item-uncertain", 990)
	seedReversePricingOrder(t, store, "order-uncertain", "buyer-uncertain", "item-uncertain", "processing", "1", "2026-01-01 10:00:00")
	// task 是本次事件的固定事实，第二次调用复用它验证不重放。
	task := reversePricingTask("chat-uncertain", "buyer-uncertain", "item-uncertain")

	// handled、handleErr 是首次事件的处理结果与错误；结果不确定必须上报而不是静默成功。
	handled, handleErr := center.HandleAIReversePricing(ctx, task)
	if !handled || handleErr == nil {
		t.Fatalf("结果不确定必须接管并上报: handled=%v err=%v", handled, handleErr)
	}
	if spy.adjustCalls != 1 {
		t.Fatalf("结果不确定不得重试: calls=%d", spy.adjustCalls)
	}
	if probe.manualCalls != 1 || !strings.HasPrefix(probe.manualKey, "manual-intervention:reverse-pricing-uncertain:") {
		t.Fatalf("结果不确定必须推送独立前缀的人工处理通知: calls=%d key=%q", probe.manualCalls, probe.manualKey)
	}
	if probe.manualOrderID != "order-uncertain" {
		t.Fatalf("结果不确定通知必须带上被改价订单: %q", probe.manualOrderID)
	}
	// run 是本次不确定决策落库的审计事实。
	run := readReversePricingAudit(t, store, quoteID)
	if run.Status != "needs_review" {
		t.Fatalf("结果不确定必须收敛为 needs_review: %q", run.Status)
	}
	if reversePricingQuoteStatus(t, store, quoteID) != "needs_review" {
		t.Fatalf("结果不确定必须把报价收口为 needs_review")
	}

	// replayed、replayErr 是重复事件的处理结果与错误；报价已离开待领取集合，必须完全不参与。
	replayed, replayErr := center.HandleAIReversePricing(ctx, task)
	if replayed || replayErr != nil || spy.adjustCalls != 1 {
		t.Fatalf("结果不确定后不得自动重放: handled=%v err=%v calls=%d", replayed, replayErr, spy.adjustCalls)
	}
}

// TestAIReversePricingRiskVerificationNeedsReview 验证平台要求安全验证时收敛为人工核对且不重试。
// 风控一旦触发短期内无法恢复，继续请求只会放大风控，因此必须只发一次请求就停下。
func TestAIReversePricingRiskVerificationNeedsReview(t *testing.T) {
	// store、cleanup 保存风控场景测试数据库及关闭责任。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本次用例共用的上下文。
	ctx := context.Background()
	// spy 返回结构化风控错误，平台要求用户完成安全验证。
	spy := &reversePricingMTopSpy{adjustErr: &mtop.RiskVerificationError{API: "订单改价接口", Ret: []string{"RGV587"}}}
	// probe 记录人工处理通知的入参。
	probe := &reversePricingNotificationProbe{}
	// center 是注入测试替身的自动化中心。
	center := NewWithDependencies(store, nil, nil, CenterDependencies{MTop: spy, Notifier: probe})
	setReversePricingSwitches(t, store, true, true, true)
	// quoteID 是本次聊天谈拢的可消费报价主键。
	quoteID := seedReversePricingQuote(t, store, "chat-risk", "buyer-risk", "item-risk", 990)
	seedReversePricingOrder(t, store, "order-risk", "buyer-risk", "item-risk", "processing", "1", "2026-01-01 10:00:00")

	// handled、handleErr 是本次事件的处理结果与错误。
	handled, handleErr := center.HandleAIReversePricing(ctx, reversePricingTask("chat-risk", "buyer-risk", "item-risk"))
	if !handled || handleErr == nil {
		t.Fatalf("风控必须接管并上报: handled=%v err=%v", handled, handleErr)
	}
	if spy.adjustCalls != 1 {
		t.Fatalf("风控不得重试: calls=%d", spy.adjustCalls)
	}
	if probe.manualCalls != 1 || !strings.HasPrefix(probe.manualKey, "manual-intervention:reverse-pricing-uncertain:") {
		t.Fatalf("风控必须推送独立前缀的人工处理通知: calls=%d key=%q", probe.manualCalls, probe.manualKey)
	}
	// run 是本次风控决策落库的审计事实。
	run := readReversePricingAudit(t, store, quoteID)
	if run.Status != "needs_review" {
		t.Fatalf("风控必须收敛为 needs_review: %q", run.Status)
	}
}

// TestAIReversePricingWritesAuditOnBusinessFailure 验证平台明确拒绝改价时写入 failed 审计且不重试。
// 平台已经明确未执行，因此既不属于结果不确定，也不应推送人工处理通知。
func TestAIReversePricingWritesAuditOnBusinessFailure(t *testing.T) {
	// store、cleanup 保存业务拒绝场景测试数据库及关闭责任。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本次用例共用的上下文。
	ctx := context.Background()
	// spy 返回平台明确拒绝改价的业务结果，不带传输错误。
	spy := &reversePricingMTopSpy{adjustOk: false, adjustRet: []string{"订单已关闭"}}
	// probe 记录人工处理通知次数。
	probe := &reversePricingNotificationProbe{}
	// center 是注入测试替身的自动化中心。
	center := NewWithDependencies(store, nil, nil, CenterDependencies{MTop: spy, Notifier: probe})
	setReversePricingSwitches(t, store, true, true, true)
	// quoteID 是本次聊天谈拢的可消费报价主键。
	quoteID := seedReversePricingQuote(t, store, "chat-biz", "buyer-biz", "item-biz", 990)
	seedReversePricingOrder(t, store, "order-biz", "buyer-biz", "item-biz", "processing", "1", "2026-01-01 10:00:00")

	// handled、handleErr 是本次事件的处理结果与错误；业务拒绝必须上报给调用方。
	handled, handleErr := center.HandleAIReversePricing(ctx, reversePricingTask("chat-biz", "buyer-biz", "item-biz"))
	if !handled || handleErr == nil {
		t.Fatalf("业务拒绝必须接管并上报: handled=%v err=%v", handled, handleErr)
	}
	if spy.adjustCalls != 1 {
		t.Fatalf("终态业务拒绝不得重试: calls=%d", spy.adjustCalls)
	}
	if probe.manualCalls != 0 {
		t.Fatalf("终态业务拒绝不属于人工核对，不得推送通知: calls=%d", probe.manualCalls)
	}
	// run 是本次业务拒绝落库的审计事实；price_cents 记录实际提交给平台的目标价，便于人工核对。
	run := readReversePricingAudit(t, store, quoteID)
	if run.Status != "failed" || run.OrderID != "order-biz" || run.PriceCents != 990 {
		t.Fatalf("业务拒绝审计错误: status=%q order=%q cents=%d", run.Status, run.OrderID, run.PriceCents)
	}
	if reversePricingQuoteStatus(t, store, quoteID) != "failed" {
		t.Fatalf("业务拒绝必须把报价收口为 failed")
	}
}

// TestAIReversePricingIgnoresAlreadyDecidedQuote 验证已经产生终态决策的报价在重复事件中直接停止。
// 幂等预检必须先于候选查询，否则反复到达的事件会不断尝试写审计并撞上唯一约束。
func TestAIReversePricingIgnoresAlreadyDecidedQuote(t *testing.T) {
	// store、cleanup 保存幂等场景测试数据库及关闭责任。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本次用例共用的上下文。
	ctx := context.Background()
	// spy 记录是否有改价请求触达平台。
	spy := &reversePricingMTopSpy{adjustOk: true}
	// probe 记录人工处理通知次数。
	probe := &reversePricingNotificationProbe{}
	// pacing 记录编排是否包裹了后台节流标记。
	pacing := installReversePricingPacingProbe(t)
	// center 是注入测试替身的自动化中心。
	center := NewWithDependencies(store, nil, nil, CenterDependencies{MTop: spy, Notifier: probe})
	setReversePricingSwitches(t, store, true, true, true)
	// quoteID 是本次聊天谈拢的可消费报价主键。
	quoteID := seedReversePricingQuote(t, store, "chat-decided", "buyer-decided", "item-decided", 990)
	seedReversePricingOrder(t, store, "order-decided", "buyer-decided", "item-decided", "processing", "1", "2026-01-01 10:00:00")
	// seedErr 是为该报价预置一条已决策审计的错误；报价本身保持待领取，用于证明幂等预检不依赖报价状态。
	_, seedErr := reversePricingAuditRepo(store).Append(ctx, db.AIReversePricingRun{
		CookieID:      "cid",
		QuoteID:       quoteID,
		ChatID:        "chat-decided",
		BuyerID:       "buyer-decided",
		ItemID:        "item-decided",
		Status:        "skipped",
		CreatedAtUnix: time.Now().UTC().Unix(),
	})
	if seedErr != nil {
		t.Fatalf("预置已决策审计失败: %v", seedErr)
	}

	// handled、handleErr 是本次事件的处理结果与错误；已有决策时反向改价完全不参与。
	handled, handleErr := center.HandleAIReversePricing(ctx, reversePricingTask("chat-decided", "buyer-decided", "item-decided"))
	if handled || handleErr != nil {
		t.Fatalf("已有终态决策时不得接管事件: handled=%v err=%v", handled, handleErr)
	}
	if spy.adjustCalls != 0 || pacing.calls != 0 || probe.manualCalls != 0 {
		t.Fatalf("已有终态决策时不得产生副作用: adjust=%d pacing=%d manual=%d",
			spy.adjustCalls, pacing.calls, probe.manualCalls)
	}
	if countReversePricingAudit(t, store) != 1 {
		t.Fatalf("已有终态决策时不得重复写审计")
	}
	if reversePricingQuoteStatus(t, store, quoteID) != "pending" {
		t.Fatalf("幂等预检不得修改报价状态")
	}
}

// TestAIReversePricingScalesPriceByOrderQuantity 验证报价单价按候选订单购买数量折算为目标总价。
// 平台改价接口接收的是订单总价，直接提交单件报价会让多件订单被改成一个件数的价格。
func TestAIReversePricingScalesPriceByOrderQuantity(t *testing.T) {
	// store、cleanup 保存数量折算场景测试数据库及关闭责任。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本次用例共用的上下文。
	ctx := context.Background()
	// spy 明确确认订单改价成功，并记录收到的目标总价。
	spy := &reversePricingMTopSpy{adjustOk: true, adjustRet: []string{"SUCCESS::调用成功"}}
	// probe 记录人工处理通知次数。
	probe := &reversePricingNotificationProbe{}
	// center 是注入测试替身的自动化中心。
	center := NewWithDependencies(store, nil, nil, CenterDependencies{MTop: spy, Notifier: probe})
	setReversePricingSwitches(t, store, true, true, true)
	// quoteID 是本次聊天谈拢的可消费报价主键，单件报价 9.90 元。
	quoteID := seedReversePricingQuote(t, store, "chat-qty", "buyer-qty", "item-qty", 990)
	seedReversePricingOrder(t, store, "order-qty", "buyer-qty", "item-qty", "processing", "2", "2026-01-01 10:00:00")

	// handled、handleErr 是本次事件的处理结果与错误。
	handled, handleErr := center.HandleAIReversePricing(ctx, reversePricingTask("chat-qty", "buyer-qty", "item-qty"))
	if !handled || handleErr != nil {
		t.Fatalf("数量折算路径必须接管且不报错: handled=%v err=%v", handled, handleErr)
	}
	if spy.adjustCalls != 1 || spy.adjustCentsIn != 1980 {
		t.Fatalf("目标总价必须按购买数量折算: calls=%d cents=%d", spy.adjustCalls, spy.adjustCentsIn)
	}
	// run 是本次决策落库的审计事实；price_cents 记录实际提交给平台的目标总价。
	run := readReversePricingAudit(t, store, quoteID)
	if run.PriceCents != 1980 {
		t.Fatalf("审计必须记录折算后的目标总价: cents=%d", run.PriceCents)
	}
}

// TestAIReversePricingRejectsAmountOverflow 验证折算后超出平台金额上限时零平台请求地明确失败。
// 金额越界属于确定未执行，不属于结果不确定，因此不得推送人工核对通知，也不得包裹节流标记。
func TestAIReversePricingRejectsAmountOverflow(t *testing.T) {
	// store、cleanup 保存金额越界场景测试数据库及关闭责任。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本次用例共用的上下文。
	ctx := context.Background()
	// spy 记录是否有改价请求触达平台。
	spy := &reversePricingMTopSpy{adjustOk: true}
	// probe 记录人工处理通知次数。
	probe := &reversePricingNotificationProbe{}
	// pacing 记录编排是否包裹了后台节流标记。
	pacing := installReversePricingPacingProbe(t)
	// center 是注入测试替身的自动化中心。
	center := NewWithDependencies(store, nil, nil, CenterDependencies{MTop: spy, Notifier: probe})
	setReversePricingSwitches(t, store, true, true, true)
	// quoteID 是本次聊天谈拢的可消费报价主键；单件报价恰为平台金额上限，两件折算后必然越界。
	quoteID := seedReversePricingQuote(t, store, "chat-overflow", "buyer-overflow", "item-overflow", reversePricingPlatformAmountLimitCents)
	seedReversePricingOrder(t, store, "order-overflow", "buyer-overflow", "item-overflow", "processing", "2", "2026-01-01 10:00:00")

	// handled、handleErr 是本次事件的处理结果与错误；越界必须按明确未执行上报。
	handled, handleErr := center.HandleAIReversePricing(ctx, reversePricingTask("chat-overflow", "buyer-overflow", "item-overflow"))
	if !handled || !errors.Is(handleErr, errActionNotPerformed) {
		t.Fatalf("金额越界必须按明确未执行上报: handled=%v err=%v", handled, handleErr)
	}
	if spy.adjustCalls != 0 || pacing.calls != 0 {
		t.Fatalf("金额越界不得联系平台: adjust=%d pacing=%d", spy.adjustCalls, pacing.calls)
	}
	if probe.manualCalls != 0 {
		t.Fatalf("金额越界不属于人工核对，不得推送通知: calls=%d", probe.manualCalls)
	}
	// run 是本次越界决策落库的审计事实；price_cents 为 0 表示没有向平台提交任何目标价。
	run := readReversePricingAudit(t, store, quoteID)
	if run.Status != "failed" || run.PriceCents != 0 {
		t.Fatalf("金额越界审计错误: status=%q cents=%d", run.Status, run.PriceCents)
	}
}
