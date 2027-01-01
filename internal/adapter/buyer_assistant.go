package adapter

import (
	"context"
	"strings"

	"xianyu-go/internal/engine"
	"xianyu-go/internal/notify"
)

// buyerAssistantNotifier 把引擎侧脱敏后的采购助手事件映射为统一通知事件并写入持久化 outbox。
type buyerAssistantNotifier struct {
	// notifier 是进程内共享的通知出口；为 nil 时不执行投递。
	notifier *notify.Notifier
}

// NewBuyerAssistantNotifier 构造买家侧采购助手的通知适配器；返回 engine.BuyerAssistantNotifier 供账号运行时注入。
func NewBuyerAssistantNotifier(n *notify.Notifier) engine.BuyerAssistantNotifier {
	return buyerAssistantNotifier{notifier: n}
}

// NotifyBuyerAssistant 按事件类别选择订阅类型与级别投递脱敏通知；正文与幂等键均来自已完成脱敏的引擎侧输入。
// 完成事件归入 delivery_result，其余暂停、风控或人工接管事件归入 manual_intervention_required（兼容回退到 delivery_result）。
func (a buyerAssistantNotifier) NotifyBuyerAssistant(ctx context.Context, accountID, kind, title, body, idempotencyKey string) {
	if a.notifier == nil {
		return
	}
	// eventType 是通知渠道订阅匹配的主事件类别。
	eventType := notify.EventManualInterventionRequired
	// level 是通知严重级别：完成 info、风控 critical、其余告警 warn（对应通知展示文案“警告”）。
	level := "warn"
	// fallbacks 保存兼容旧订阅配置的候选事件类别。
	var fallbacks []string
	if kind == "completed" {
		eventType = notify.EventDeliveryResult
		level = "info"
	} else {
		if kind == "risk_blocked" {
			level = "critical"
		}
		fallbacks = []string{notify.EventDeliveryResult}
	}
	a.notifier.NotifyAccountEventToOutbox(ctx, notify.NotificationEvent{
		AccountID:                 strings.TrimSpace(accountID),
		Type:                      eventType,
		Level:                     level,
		Title:                     title,
		Body:                      body,
		SubscriptionFallbackTypes: fallbacks,
	}, idempotencyKey)
}
