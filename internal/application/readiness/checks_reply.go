package readiness

import "fmt"

// checkReplyReadiness 评估关键词、默认回复与店铺规则的配置现状。
// 判定只读取计数事实，不读取任何话术正文，因此响应不会把既有配置内容带出去。
// bundle 是已读取的本地事实包；返回值是「话术配置现状」结论，三类话术都为空时提示隐患。
func checkReplyReadiness(bundle factBundle) CheckItem {
	// title 是该项的固定中文名称，三种结论共用同一标题。
	title := "话术配置现状"
	if bundle.replyErr != nil {
		return checkItem(CheckReplyReadiness, title, GroupReply, StatusFail, readFailureDetail("话术配置现状"), "", false)
	}
	// reply 是关键词、默认回复与店铺规则的配置现状计数。
	reply := bundle.reply
	if reply.KeywordCount == 0 && reply.AccountsWithDefaultReply == 0 && reply.AccountsWithShopRules == 0 {
		return checkItem(CheckReplyReadiness, title, GroupReply, StatusWarn, "尚未配置任何关键词、默认回复与店铺规则，买家消息将完全依赖 AI 生成", "", false)
	}
	return checkItem(CheckReplyReadiness, title, GroupReply, StatusPass, fmt.Sprintf("已配置 %d 条关键词，%d 个账号有默认回复，%d 个账号有店铺规则", reply.KeywordCount, reply.AccountsWithDefaultReply, reply.AccountsWithShopRules), "", false)
}

// checkDeliveryTemplateConfigured 评估当前用户是否至少配置了一套发货模板。
// 发货模板是用户级归属而非账号级，因此这里统计的是该用户名下的模板套数而不是某个账号的模板数。
// bundle 是已读取的本地事实包；返回值是「发货模板已配置」结论，一套都没有时阻塞开卖。
func checkDeliveryTemplateConfigured(bundle factBundle) CheckItem {
	// title 是该项的固定中文名称，三种结论共用同一标题。
	title := "发货模板已配置"
	if bundle.templateErr != nil {
		return checkItem(CheckDeliveryTemplateConfigured, title, GroupReply, StatusFail, readFailureDetail("发货模板"), "", true)
	}
	if bundle.templateCount <= 0 {
		return checkItem(CheckDeliveryTemplateConfigured, title, GroupReply, StatusFail, "尚未配置任何发货模板，付款后无法自动交付", "", true)
	}
	return checkItem(CheckDeliveryTemplateConfigured, title, GroupReply, StatusPass, fmt.Sprintf("已配置 %d 套发货模板", bundle.templateCount), "", true)
}
