package readiness

import "fmt"

// checkAIBudgetGuardrail 评估是否至少为一个账号配置了 AI 调用次数或耗时护栏。
// 判定只读取账号级护栏上限值，不读取提示词、回复正文与任何凭证，因此零 token、零出站请求。
// bundle 是已读取的本地事实包；返回值是「AI 预算护栏」结论，全部账号都不受限时只提示隐患不阻塞开卖。
func checkAIBudgetGuardrail(bundle factBundle) CheckItem {
	// title 是该项的固定中文名称，四种结论共用同一标题。
	title := "AI 预算护栏"
	if bundle.budgetsErr != nil {
		return checkItem(CheckAIBudgetGuardrail, title, GroupBudget, StatusFail, readFailureDetail("AI 预算护栏"), "", false)
	}
	if len(bundle.budgets) == 0 {
		return checkItem(CheckAIBudgetGuardrail, title, GroupBudget, StatusWarn, "名下没有账号可供配置 AI 预算护栏", "", false)
	}
	// guarded 是至少配置了一个非零上限的账号数；四个上限全部不大于零表示该账号不受限。
	guarded := 0
	// budget 是当前统计的账号护栏事实。
	for _, budget := range bundle.budgets {
		if budget.MaxCallsPerChat > 0 || budget.MaxCallsPerMessage > 0 || budget.MaxDurationMSPerChat > 0 || budget.MaxDurationMSPerMessage > 0 {
			guarded++
		}
	}
	if guarded == 0 {
		return checkItem(CheckAIBudgetGuardrail, title, GroupBudget, StatusWarn, fmt.Sprintf("%d 个账号都没有配置 AI 调用次数或耗时上限，异常对话可能持续消耗额度", len(bundle.budgets)), "", false)
	}
	return checkItem(CheckAIBudgetGuardrail, title, GroupBudget, StatusPass, fmt.Sprintf("%d 个账号中有 %d 个已配置 AI 调用次数或耗时上限", len(bundle.budgets), guarded), "", false)
}

// checkAIUsageRecent 评估近七日账号级 AI 用量的失败率是否处于可接受范围。
// 口径固定为既有账号级 ai_usage_records 的按日聚合；本项只展示聚合数字，不读取任何请求正文与凭证。
// bundle 是已读取的本地事实包；返回值是「近七日 AI 用量」结论，失败率达到阈值时只提示隐患不阻塞开卖。
func checkAIUsageRecent(bundle factBundle) CheckItem {
	// title 是该项的固定中文名称，四种结论共用同一标题。
	title := "近七日 AI 用量"
	if bundle.usageErr != nil {
		return checkItem(CheckAIUsageRecent, title, GroupBudget, StatusFail, readFailureDetail("AI 用量聚合"), "", false)
	}
	if bundle.usage.Calls <= 0 {
		return checkItem(CheckAIUsageRecent, title, GroupBudget, StatusPass, fmt.Sprintf("%s 至 %s 没有任何 AI 调用记录", bundle.usage.StartDate, bundle.usage.EndDate), "", false)
	}
	// failedPercent 是窗口内失败请求占全部请求的整数百分比；分母已在上面保证为正，不会出现除零。
	failedPercent := bundle.usage.FailedCalls * 100 / bundle.usage.Calls
	if failedPercent >= usageFailureRateWarnPercent {
		return checkItem(CheckAIUsageRecent, title, GroupBudget, StatusWarn, fmt.Sprintf("%s 至 %s 共 %d 次调用，失败 %d 次，失败率 %d%%，累计消耗 %d Token", bundle.usage.StartDate, bundle.usage.EndDate, bundle.usage.Calls, bundle.usage.FailedCalls, failedPercent, bundle.usage.TotalTokens), "", false)
	}
	return checkItem(CheckAIUsageRecent, title, GroupBudget, StatusPass, fmt.Sprintf("%s 至 %s 共 %d 次调用，失败 %d 次，失败率 %d%%，累计消耗 %d Token", bundle.usage.StartDate, bundle.usage.EndDate, bundle.usage.Calls, bundle.usage.FailedCalls, failedPercent, bundle.usage.TotalTokens), "", false)
}
