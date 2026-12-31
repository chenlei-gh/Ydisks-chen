package automation

import (
	"context"
	"testing"
)

// TestAIReversePricingRejectsNonQuoteSentTriggers 验证即使双开关开启且报价、唯一未付款候选齐备，
// 非 TriggerAIQuoteSent 白名单事件（订单创建、已付款、待刀成、空触发器等）也一律不进入反向改价链路。
// 该用例直接锁定 `if task.TriggerType != TriggerAIQuoteSent` 守卫（变异测试 #3 目标）。
func TestAIReversePricingRejectsNonQuoteSentTriggers(t *testing.T) {
	// triggers 覆盖既有交易事件流触发器与异常空触发器，证明反向改价绝不与规则匹配/自动改价重复执行。
	triggers := []string{TriggerOrderCreated, TriggerOrderPaid, TriggerBargainPending, TriggerOrderCompleted, ""}
	// idx 是触发器切片下标；trigger 是当前待验证的非白名单触发器文本。
	for idx, trigger := range triggers {
		// name 为每个子用例提供可读名称且不泄露任何敏感数据。
		name := trigger
		if name == "" {
			name = "empty-trigger"
		}
		t.Run(name, func(t *testing.T) {
			// store、cleanup 为当前子用例提供隔离数据库，避免报价与审计跨子用例污染。
			store, cleanup := newAutomationTestStore(t)
			defer cleanup()
			// ctx 是当前子用例共用的根上下文。
			ctx := context.Background()
			// spy 若被调用会累计改价次数；非白名单触发下必须保持 0。
			spy := &reversePricingMTopSpy{adjustOk: true, adjustRet: []string{"SUCCESS::调用成功"}}
			// probe 记录人工处理通知次数，非白名单触发下必须为 0。
			probe := &reversePricingNotificationProbe{}
			// center 装配好 MTOP 与通知替身。
			center := NewWithDependencies(store, nil, nil, CenterDependencies{MTop: spy, Notifier: probe})
			// 同时打开两个改价开关，排除「因开关关闭而未触发」的假阳性。
			setReversePricingSwitches(t, store, true, true, true)
			// chatID、buyerID、itemID 是当前子用例独立的四维事实标识。
			chatID := "chat-nonquote-" + string(rune('a'+idx))
			// buyerID 是当前子用例独立的买家标识，避免跨子用例命中同一报价。
			buyerID := "buyer-nonquote-" + string(rune('a'+idx))
			// itemID 是当前子用例独立的商品标识。
			itemID := "item-nonquote-" + string(rune('a'+idx))
			// quoteID 是预置有效待领取报价的主键，用于核对非白名单事件不会消费它。
			quoteID := seedReversePricingQuote(t, store, chatID, buyerID, itemID, 990)
			seedReversePricingOrder(t, store, "order-nonquote-"+string(rune('a'+idx)), buyerID, itemID, "processing", "1", "2026-01-01 10:00:00")

			// task 构造非白名单触发事件。
			task := reversePricingTask(chatID, buyerID, itemID)
			task.TriggerType = trigger
			// handled、handleErr 是本次调用结果；非白名单必须返回 (false, nil)。
			handled, handleErr := center.HandleAIReversePricing(ctx, task)
			if handled || handleErr != nil {
				t.Fatalf("非白名单触发器 %q 必须忽略: handled=%v err=%v", trigger, handled, handleErr)
			}
			// run 是数据库中该报价的审计记录，必须不存在。
			run, findErr := store.AIReversePricing.FindByQuote(ctx, "cid", quoteID)
			if findErr != nil {
				t.Fatalf("查询审计失败: %v", findErr)
			}
			// quoteStatus 是该报价当前状态，必须仍为待领取且未被消费。
			quoteStatus := reversePricingQuoteStatus(t, store, quoteID)
			if run != nil || quoteStatus != "pending" || countReversePricingAudit(t, store) != 0 ||
				spy.adjustCalls != 0 || probe.manualCalls != 0 {
				t.Fatalf("非白名单触发产生副作用: run=%v status=%s adjust=%d manual=%d",
					run != nil, quoteStatus, spy.adjustCalls, probe.manualCalls)
			}
		})
	}
}

// TestAIReversePricingAcceptsTriggerConstantValue 锁定 TriggerAIQuoteSent 常量字符串值与既有触发器不冲突。
func TestAIReversePricingAcceptsTriggerConstantValue(t *testing.T) {
	if TriggerAIQuoteSent != "ai_quote_sent" {
		t.Fatalf("TriggerAIQuoteSent 常量值被改动: %q", TriggerAIQuoteSent)
	}
	// task 经白名单放行后，未开启双开关仍应零平台请求返回（证明白名单未拦截合法事件）。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// center 是未配置任何 AI 开关的默认自动化中心。
	center := NewWithDependencies(store, nil, nil, CenterDependencies{})
	// handled、err 在开关默认关闭下应为 (false, nil)，但不能因为白名单缺失短路而在开启开关后失效（后者由其它正向用例覆盖）。
	handled, err := center.HandleAIReversePricing(context.Background(), Task{
		AccountID: "cid", TriggerType: TriggerAIQuoteSent, ChatID: "c", BuyerID: "b", ItemID: "i",
	})
	if handled || err != nil {
		t.Fatalf("白名单事件在默认关闭开关下应返回 (false, nil): handled=%v err=%v", handled, err)
	}
}
