package notify

import (
	"context"
	"strings"
)

// NotifyAccountEventToOutbox 将指定账号事件强制写入持久化通知 outbox，并按业务幂等键去重。
// 即使 outbox worker 尚未启动也绝不回退为同步外部 HTTP 发送；idempotencyKey 为空时拒绝入队，避免无去重键的重复通知。
// 调用方必须保证事件标题、正文、Fields 和幂等键均不含预算、Cookie 或其他敏感凭据。
func (n *Notifier) NotifyAccountEventToOutbox(ctx context.Context, ev NotificationEvent, idempotencyKey string) {
	// normalizedKey 是去除首尾空白后的业务幂等键；空键不提供 outbox 幂等保证，因此直接跳过。
	normalizedKey := strings.TrimSpace(idempotencyKey)
	if n == nil || normalizedKey == "" {
		return
	}
	n.notifyEvent(ctx, ev, normalizedKey)
}
