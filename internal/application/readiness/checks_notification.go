package readiness

import "fmt"

// checkNotificationChannelConfigured 评估是否至少配置并启用了一个通知渠道。
// 判定只读取渠道的非敏感摘要（标识、名称、类型与启用状态），绝不读取渠道配置、收件地址与 SMTP 凭证。
// bundle 是已读取的本地事实包；返回值是「通知渠道已配置并启用」结论，没有可用渠道时只提示隐患不阻塞开卖。
func checkNotificationChannelConfigured(bundle factBundle) CheckItem {
	// title 是该项的固定中文名称，四种结论共用同一标题。
	title := "通知渠道已配置并启用"
	if bundle.channelsErr != nil {
		return checkItem(CheckNotificationChannelConfigured, title, GroupNotification, StatusFail, readFailureDetail("通知渠道摘要"), "", false)
	}
	if len(bundle.channels) == 0 {
		return checkItem(CheckNotificationChannelConfigured, title, GroupNotification, StatusWarn, "尚未配置任何通知渠道，账号异常与人工处理提醒无法送达", "", false)
	}
	// enabled 是参与通知投递的渠道数。
	enabled := 0
	// channel 是当前统计的渠道摘要。
	for _, channel := range bundle.channels {
		if channel.Enabled {
			enabled++
		}
	}
	if enabled == 0 {
		return checkItem(CheckNotificationChannelConfigured, title, GroupNotification, StatusWarn, fmt.Sprintf("已配置 %d 个通知渠道但全部处于停用状态", len(bundle.channels)), "", false)
	}
	return checkItem(CheckNotificationChannelConfigured, title, GroupNotification, StatusPass, fmt.Sprintf("已配置 %d 个通知渠道，其中 %d 个处于启用状态", len(bundle.channels), enabled), "", false)
}

// checkNotificationChannelTest 给出通知渠道真实可达性检查项的快照占位结论。
// 该项会真实发出一次通知，是本用例中唯一带外部副作用的检查，因此快照读取永远不代为执行，结论恒为 not_run。
// 返回值是带动作键的 not_run 结论，使用者点击深度检测后才会真实发送一条测试通知。
func checkNotificationChannelTest() CheckItem {
	return checkItem(CheckNotificationChannelTest, "通知渠道真实可达", GroupNotification, StatusNotRun, "该项会真实发送一条测试通知，快照不会代为执行；点击深度检测后才会真实发出", ActionNotificationChannelSendTest, false)
}
