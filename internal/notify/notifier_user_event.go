package notify

import (
	"context"
	"errors"
	"strings"
	"time"

	"xianyu-go/internal/db"
)

// NotifyUserEventToOutbox 按本地用户聚合启用绑定中的启用渠道，按事件订阅过滤并按渠道去重后写入 outbox。
// 返回值为本次提交到 outbox 的入选渠道数（已受理语义，重复幂等键由存储层唯一约束去重，不等于新增行数）。
func (n *Notifier) NotifyUserEventToOutbox(ctx context.Context, userID int64, ev NotificationEvent, idempotencyKey string) (int, error) {
	// 幂等键必须非空白，确保简报等重试场景依赖 (channel_id, idempotency_key) 唯一约束去重。
	if strings.TrimSpace(idempotencyKey) == "" {
		return 0, errors.New("用户级通知幂等键不能为空")
	}
	if n == nil || n.repository == nil {
		return 0, errors.New("通知仓储未初始化")
	}
	if userID <= 0 {
		return 0, errors.New("用户级通知 userID 必须为正整数")
	}
	if ctx == nil {
		return 0, errors.New("用户级通知缺少生命周期 Context")
	}
	// channelReader 断言仓储是否支持按本地用户读取启用渠道，不支持时拒绝降级到账号级查询。
	channelReader, ok := n.repository.(userChannelsRepository)
	if !ok {
		return 0, errors.New("通知仓储不支持按用户查询渠道")
	}
	// channels、queryErr 是该用户名下所有启用绑定对应的启用渠道行（含同一渠道多行）。
	channels, queryErr := channelReader.UserChannels(ctx, userID)
	if queryErr != nil {
		return 0, queryErr
	}
	if ev.Time.IsZero() {
		ev.Time = time.Now()
	}
	// 用户级通知不绑定单个闲鱼账号，也不允许来源类别回退订阅绕过独立订阅开关。
	ev.AccountID = ""
	ev.SubscriptionFallbackTypes = nil

	// selected 保存已确认订阅允许的渠道（每个渠道 ID 至多一行）。
	selected := make([]db.NotificationChannel, 0, len(channels))
	// seenSelected 只记录已经成功入选的渠道 ID；未允许或解析失败的行不标记，继续看同渠道下一行。
	seenSelected := map[int64]bool{}
	// ch 是当前待判定订阅关系的渠道行。
	for _, ch := range channels {
		if seenSelected[ch.ID] {
			continue
		}
		// allowed、allowErr 是当前绑定行事件订阅配置对该事件类别的判定结果。
		allowed, allowErr := eventAllowedWithFallbacks(ch.EventTypes, ev.Type, nil)
		if allowErr != nil {
			// 只记录渠道 ID 与事件类别，不输出可能包含配置片段的解析错误原文。
			n.logger.Warn("用户级通知事件订阅配置无效，继续检查同渠道下一绑定", "channel_id", ch.ID, "event_type", ev.Type)
			continue
		}
		if !allowed {
			continue
		}
		seenSelected[ch.ID] = true
		selected = append(selected, ch)
	}
	if len(selected) == 0 {
		return 0, nil
	}
	// messages 保存每个入选渠道共享同一业务幂等键的 outbox 输入。
	messages := buildOutboxMessages(selected, ev, idempotencyKey)
	// enqueueErr 保存 outbox 批量入队失败时的错误。
	if enqueueErr := n.repository.EnqueueOutbox(ctx, messages); enqueueErr != nil {
		return 0, enqueueErr
	}
	return len(messages), nil
}
