package readiness

import "fmt"

// checkAccountPresent 评估当前用户是否至少绑定了一个闲鱼账号。
// bundle 是已读取的本地事实包；返回值是「已绑定闲鱼账号」结论，账号事实读取失败时该项写 fail 而不是让整次快照失败。
func checkAccountPresent(bundle factBundle) CheckItem {
	// title 是该项的固定中文名称，三种结论共用同一标题。
	title := "已绑定闲鱼账号"
	if bundle.accountsErr != nil {
		return checkItem(CheckAccountPresent, title, GroupAccount, StatusFail, readFailureDetail("账号事实"), "", true)
	}
	if len(bundle.accounts) == 0 {
		return checkItem(CheckAccountPresent, title, GroupAccount, StatusFail, "当前用户尚未绑定任何闲鱼账号", "", true)
	}
	return checkItem(CheckAccountPresent, title, GroupAccount, StatusPass, fmt.Sprintf("已绑定 %d 个闲鱼账号", len(bundle.accounts)), "", true)
}

// checkAccountEnabled 评估名下是否至少有一个账号处于启用状态。
// bundle 是已读取的本地事实包；返回值是「账号处于启用状态」结论，全部停用时阻塞开卖。
func checkAccountEnabled(bundle factBundle) CheckItem {
	// title 是该项的固定中文名称，三种结论共用同一标题。
	title := "账号处于启用状态"
	if bundle.accountsErr != nil {
		return checkItem(CheckAccountEnabled, title, GroupAccount, StatusFail, readFailureDetail("账号事实"), "", true)
	}
	if len(bundle.accounts) == 0 {
		return checkItem(CheckAccountEnabled, title, GroupAccount, StatusFail, "没有可启用的闲鱼账号", "", true)
	}
	// enabled 是允许运行的账号事实切片；停用账号不参与后续任何核查。
	enabled := enabledAccounts(bundle)
	if len(enabled) == 0 {
		return checkItem(CheckAccountEnabled, title, GroupAccount, StatusFail, fmt.Sprintf("名下 %d 个账号全部处于停用状态", len(bundle.accounts)), "", true)
	}
	return checkItem(CheckAccountEnabled, title, GroupAccount, StatusPass, fmt.Sprintf("%d 个账号中有 %d 个处于启用状态", len(bundle.accounts), len(enabled)), "", true)
}

// checkCookieScheduleHealth 评估启用账号的 Cookie 续期计划是否健康。
// 判定只读取续期计划记录的非敏感字段，不读取任何 Cookie 明文与加密元数据。
// bundle 是已读取的本地事实包；返回值是「Cookie 续期计划健康」结论，续期链路已不可用时阻塞开卖。
func checkCookieScheduleHealth(bundle factBundle) CheckItem {
	// title 是该项的固定中文名称，四种结论共用同一标题。
	title := "Cookie 续期计划健康"
	if bundle.accountsErr != nil {
		return checkItem(CheckCookieScheduleHealth, title, GroupAccount, StatusFail, readFailureDetail("账号事实"), "", true)
	}
	// enabled 是参与续期计划核查的启用账号事实。
	enabled := enabledAccounts(bundle)
	if len(enabled) == 0 {
		return checkItem(CheckCookieScheduleHealth, title, GroupAccount, StatusFail, "没有处于启用状态的账号，无法核查 Cookie 续期计划", "", true)
	}
	// tally 是启用账号续期计划健康信号的累加计数。
	tally := cookieHealthTally{}
	// account 是当前累加的启用账号事实。
	for _, account := range enabled {
		tally = tallyCookieSchedule(account, bundle.nowUnix, tally)
	}
	if tally.broken > 0 {
		return checkItem(CheckCookieScheduleHealth, title, GroupAccount, StatusFail, fmt.Sprintf("%d 个账号的 Cookie 续期计划已停用、已过期或连续失败达到熔断阈值", tally.broken), "", true)
	}
	if tally.missing > 0 {
		return checkItem(CheckCookieScheduleHealth, title, GroupAccount, StatusWarn, fmt.Sprintf("%d 个账号没有 Cookie 续期计划记录，登录态过期后无法自动恢复", tally.missing), "", true)
	}
	if tally.expiring > 0 || tally.failing > 0 {
		return checkItem(CheckCookieScheduleHealth, title, GroupAccount, StatusWarn, fmt.Sprintf("%d 个账号的 Cookie 将在七天内到期，%d 个账号的续期出现过失败", tally.expiring, tally.failing), "", true)
	}
	return checkItem(CheckCookieScheduleHealth, title, GroupAccount, StatusPass, fmt.Sprintf("%d 个启用账号的 Cookie 续期计划均处于健康状态", len(enabled)), "", true)
}
