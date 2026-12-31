package adapter

import (
	"context"
	"time"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/notify"
)

// ResaleDailyBriefNotifier 把应用层每日简报通知端口适配到用户级通知 outbox。
// 简报是用户级事件：不绑定单个闲鱼账号，按该用户启用绑定中的启用渠道投递，
// 幂等键固定为 daily_brief:<runKey>，重复提交由存储层 (channel_id, idempotency_key) 唯一约束去重。
type ResaleDailyBriefNotifier struct {
	// notifier 是底层通知发送器；为 nil 时本适配器静默跳过投递（返回 0, nil），对应未装配通知的降级形态。
	notifier *notify.Notifier
}

// NewResaleDailyBriefNotifier 创建每日简报通知适配器。
// n 是组合根构造的通知发送器，允许为 nil；即使 n 为 nil 也返回非 nil 适配器指针，
// 避免组合根把 typed-nil 传入应用层端口，投递时由方法入口静默跳过。
func NewResaleDailyBriefNotifier(n *notify.Notifier) *ResaleDailyBriefNotifier {
	return &ResaleDailyBriefNotifier{notifier: n}
}

// NotifyDailyBrief 把已落库简报投递给该用户启用的通知渠道。
// ctx 控制查询生命周期；userID 是简报归属用户；title、body 是简报标题与正文；runKey 用于构造幂等键。
// 返回值是本次入选渠道数（已受理语义，重复幂等键不重复入队但返回值不变）与失败原因；
// 接收者或底层发送器未装配时返回 (0, nil)，表示通知能力缺失但不阻断简报落库。
func (n *ResaleDailyBriefNotifier) NotifyDailyBrief(ctx context.Context, userID int64, title, body, runKey string) (int, error) {
	if n == nil || n.notifier == nil {
		return 0, nil
	}
	// event 是简报通知事件；用户级事件不携带账号 ID，Level 固定 info，Outcome 留空表示无成败语义。
	event := notify.NotificationEvent{
		Type:    notify.EventResaleDailyBrief,
		Level:   "info",
		Outcome: "",
		Title:   title,
		Body:    body,
		Time:    time.Now(),
	}
	return n.notifier.NotifyUserEventToOutbox(ctx, userID, event, resaleapp.DailyBriefIdempotencyPrefix+runKey)
}

// 编译期确认适配器满足应用层每日简报通知端口。
var _ resaleapp.DailyBriefNotifier = (*ResaleDailyBriefNotifier)(nil)
