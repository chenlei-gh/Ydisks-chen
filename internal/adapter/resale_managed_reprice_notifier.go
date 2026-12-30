package adapter

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/notify"
)

// 托管降价通知的类别与级别。改价生效是业务告知，复用既有的自动化业务通知类别；
// 熔断是「自动化已停止且必须人工处理」，必须走独立的人工处理类别，让只订阅该类别的渠道也能收到。
const (
	// resaleManagedAppliedEventType 是托管改价生效告知使用的通知类别；它不是人工处理事项，不得占用人工处理类别。
	resaleManagedAppliedEventType = notify.EventAutomationOrderCreated
	// resaleManagedAppliedEventTitle 是托管改价生效通知的固定标题。
	resaleManagedAppliedEventTitle = "托管降价已生效"
	// resaleManagedCircuitAction 是托管熔断在人工处理通知里登记的处理环节名称。
	resaleManagedCircuitAction = "托管降价复核"
	// resaleManagedCircuitReason 是托管熔断的固定安全原因；notice.Reason 为空时使用它，保证通知永远说明为什么停止。
	resaleManagedCircuitReason = "托管降价连续未成功，已暂停该账号的自动改价"
)

// resaleManagedRepriceNotifier 把应用层托管降价通知端口适配到既有账号通知器。
//
// 通知是可降级旁路：通知器未接入时两个方法都返回 nil，绝不阻断托管改价主流程。
// 它不新增通知类别：改价生效复用既有自动化业务类别，熔断复用「需要人工处理」独立类别。
//
// 敏感边界：通知文案只含商品标识、采购单主键与以元计的价格，绝不包含 Cookie、凭证或平台原始错误文本。
type resaleManagedRepriceNotifier struct {
	// notifier 是组合根交付的既有通知器；入队失败只记录日志，不向调用方回传。
	notifier *notify.Notifier
}

// NewResaleManagedRepriceNotifier 创建托管降价通知适配器。
// n 是组合根交付的既有通知器，允许为 nil 表示当前部署未接入通知能力。
// 返回值是应用层端口；n 为 nil 时返回未装箱的 nil 接口，调用方必须用「接口 == nil」而不是「具体类型指针 == nil」判空。
func NewResaleManagedRepriceNotifier(n *notify.Notifier) resaleapp.ManagedRepriceNotifier {
	if n == nil {
		return nil
	}
	return &resaleManagedRepriceNotifier{notifier: n}
}

// NotifyManagedApplied 推送一次托管改价已生效告知。
// ctx 控制通知入队取消；notice 携带非敏感价格与标识事实。返回值恒为 nil：入队失败由通知器记录，不影响已生效的改价。
func (r *resaleManagedRepriceNotifier) NotifyManagedApplied(ctx context.Context, notice resaleapp.ManagedAppliedNotice) error {
	if r == nil || r.notifier == nil {
		return nil
	}
	r.notifier.NotifyEvent(ctx, notify.NotificationEvent{
		AccountID: notice.CookieID,
		Type:      resaleManagedAppliedEventType,
		Level:     "info",
		Title:     resaleManagedAppliedEventTitle,
		Outcome:   "成功",
		Body:      formatResaleManagedAppliedBody(notice),
		Fields: map[string]string{
			"商品ID":  notice.ItemID,
			"采购单ID": strconv.FormatInt(notice.PurchaseID, 10),
			"改前价":   resaleapp.FormatCents(notice.BeforePriceCents),
			"改后价":   resaleapp.FormatCents(notice.AfterPriceCents),
			"生效时间":  strconv.FormatInt(notice.AppliedAtUnix, 10),
		},
	})
	return nil
}

// NotifyManagedCircuit 推送托管账号熔断的「需要人工处理」告警。
// ctx 控制通知入队取消；notice 携带固定安全中文原因与触发采购单。返回值恒为 nil：熔断事实已持久化，通知失败不得改变它。
// 幂等键由触发时间与触发采购单派生，同一次熔断重复调用只保留一条通知；键中不含账号凭证与自由文本。
func (r *resaleManagedRepriceNotifier) NotifyManagedCircuit(ctx context.Context, notice resaleapp.ManagedCircuitNotice) error {
	if r == nil || r.notifier == nil {
		return nil
	}
	// reason 是最终写入通知的安全原因；notice.Reason 为空时回退固定文案。
	reason := strings.TrimSpace(notice.Reason)
	if reason == "" {
		reason = resaleManagedCircuitReason
	}
	// triggerPurchaseID 是触发熔断的采购单主键文本，写入人工处理通知的订单位，让使用者知道从哪一单开始核对。
	triggerPurchaseID := strconv.FormatInt(notice.TriggerPurchaseID, 10)
	r.notifier.NotifyManualIntervention(ctx, "order_created", notice.CookieID, triggerPurchaseID, "", "", resaleManagedCircuitAction, reason, "", formatResaleManagedCircuitKey(notice))
	return nil
}

// formatResaleManagedCircuitKey 生成托管熔断通知的幂等键。
// notice 是熔断事实；返回值由触发时间与触发采购单派生，保证同一次熔断只入队一次，且不含任何敏感信息。
func formatResaleManagedCircuitKey(notice resaleapp.ManagedCircuitNotice) string {
	return "managed-circuit-" + strconv.FormatInt(notice.TrippedAtUnix, 10) + "-" + strconv.FormatInt(notice.TriggerPurchaseID, 10)
}

// formatResaleManagedAppliedBody 格式化托管改价生效通知正文。
// notice 是改价事实；返回值是含商品标识、改前改后价格的中文正文，价格以元计，不含凭证。
func formatResaleManagedAppliedBody(notice resaleapp.ManagedAppliedNotice) string {
	return fmt.Sprintf("商品 %s 已按托管策略降价：%s → %s，请在托管面板核对。",
		notice.ItemID, resaleapp.FormatCents(notice.BeforePriceCents), resaleapp.FormatCents(notice.AfterPriceCents))
}

// 编译期确认适配器满足应用层托管降价通知端口。
var _ resaleapp.ManagedRepriceNotifier = (*resaleManagedRepriceNotifier)(nil)
