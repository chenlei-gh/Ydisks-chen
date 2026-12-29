package readiness

import "fmt"

// countEnabledGate 统计启用账号中有多少个打开了指定门禁开关。
// bundle 是已读取的本地事实包；pick 从单个账号事实中取出要统计的那个开关布尔值；
// 返回值是打开该开关的启用账号数，以及参与统计的启用账号总数。
func countEnabledGate(bundle factBundle, pick func(AccountFact) bool) (int, int) {
	// enabled 是参与统计的启用账号事实；停用账号不参与门禁开关核查。
	enabled := enabledAccounts(bundle)
	// opened 是打开了该门禁开关的启用账号数。
	opened := 0
	// account 是当前统计的启用账号事实。
	for _, account := range enabled {
		if pick(account) {
			opened++
		}
	}
	return opened, len(enabled)
}

// gateConclusion 把门禁开关的统计结果翻译成统一的检查结论。
// key、title 是稳定标识与中文名称；opened 是打开开关的启用账号数；total 是参与统计的启用账号总数；
// blocking 表示该项失败是否阻塞开卖；onDetail 与 offDetail 分别是打开与未打开时的中文说明；
// 返回值是该项的最终结论。
func gateConclusion(key, title string, opened, total int, blocking bool, onDetail, offDetail string) CheckItem {
	if total == 0 {
		return checkItem(key, title, GroupAutomation, StatusWarn, "没有处于启用状态的账号，无法核查该开关", "", blocking)
	}
	if opened == 0 {
		return checkItem(key, title, GroupAutomation, StatusWarn, offDetail, "", blocking)
	}
	if opened < total {
		return checkItem(key, title, GroupAutomation, StatusWarn, fmt.Sprintf("%s；另有 %d 个启用账号未开启", onDetail, total-opened), "", blocking)
	}
	return checkItem(key, title, GroupAutomation, StatusPass, onDetail, "", blocking)
}

// checkAutoDeliveryGate 评估自动发货总开关是否已开启。
// 该开关决定付款后是否自动发卡密或发货模板，关闭后买家付款不会得到任何自动交付。
// bundle 是已读取的本地事实包；返回值是「自动发货总开关」结论，全部启用账号都关闭时提示隐患。
func checkAutoDeliveryGate(bundle factBundle) CheckItem {
	// title 是该项的固定中文名称，三种结论共用同一标题。
	title := "自动发货总开关"
	if bundle.accountsErr != nil {
		return checkItem(CheckAutoDeliveryGate, title, GroupAutomation, StatusFail, readFailureDetail("账号事实"), "", false)
	}
	// opened、total 分别是打开自动发货总开关的启用账号数与启用账号总数。
	opened, total := countEnabledGate(bundle, func(account AccountFact) bool { return account.AutoConfirm })
	return gateConclusion(CheckAutoDeliveryGate, title, opened, total, false,
		fmt.Sprintf("%d 个启用账号已开启自动发货", opened),
		fmt.Sprintf("%d 个启用账号全部关闭了自动发货，买家付款后不会自动交付", total))
}

// checkAutoConsignGate 评估自动确认发货开关是否已开启。
// 该开关只在发卡或发货模板成功之后生效，关闭时订单会停在已发卡但未转已发货的状态。
// bundle 是已读取的本地事实包；返回值是「自动确认发货开关」结论，全部启用账号都关闭时提示隐患。
func checkAutoConsignGate(bundle factBundle) CheckItem {
	// title 是该项的固定中文名称，三种结论共用同一标题。
	title := "自动确认发货开关"
	if bundle.accountsErr != nil {
		return checkItem(CheckAutoConsignGate, title, GroupAutomation, StatusFail, readFailureDetail("账号事实"), "", false)
	}
	// opened、total 分别是打开自动确认发货开关的启用账号数与启用账号总数。
	opened, total := countEnabledGate(bundle, func(account AccountFact) bool { return account.AutoConsign })
	return gateConclusion(CheckAutoConsignGate, title, opened, total, false,
		fmt.Sprintf("%d 个启用账号已开启自动确认发货", opened),
		fmt.Sprintf("%d 个启用账号全部关闭了自动确认发货，发卡后订单不会自动转已发货", total))
}

// checkAutoBargainGate 评估砍价自动免拼开关是否已开启。
// 该开关只影响砍价订单的「待刀成」阶段，关闭时不会改变砍价订单后续的发卡与确认发货顺序。
// bundle 是已读取的本地事实包；返回值是「砍价自动免拼开关」结论，全部启用账号都关闭时提示隐患。
func checkAutoBargainGate(bundle factBundle) CheckItem {
	// title 是该项的固定中文名称，三种结论共用同一标题。
	title := "砍价自动免拼开关"
	if bundle.accountsErr != nil {
		return checkItem(CheckAutoBargainGate, title, GroupAutomation, StatusFail, readFailureDetail("账号事实"), "", false)
	}
	// opened、total 分别是打开砍价自动免拼开关的启用账号数与启用账号总数。
	opened, total := countEnabledGate(bundle, func(account AccountFact) bool { return account.AutoBargain })
	return gateConclusion(CheckAutoBargainGate, title, opened, total, false,
		fmt.Sprintf("%d 个启用账号已开启砍价自动免拼", opened),
		fmt.Sprintf("%d 个启用账号全部关闭了砍价自动免拼，砍价订单需要人工完成免拼", total))
}

// checkAutoMaintenanceGate 评估自动评价与商品擦亮开关是否已开启。
// 两个开关同属维护类计划任务，合并成一项核查可以避免面板出现两条几乎同义的提示。
// bundle 是已读取的本地事实包；返回值是「自动评价与擦亮开关」结论，两个计划都无人开启时提示隐患。
func checkAutoMaintenanceGate(bundle factBundle) CheckItem {
	// title 是该项的固定中文名称，四种结论共用同一标题。
	title := "自动评价与擦亮开关"
	if bundle.accountsErr != nil {
		return checkItem(CheckAutoMaintenanceGate, title, GroupAutomation, StatusFail, readFailureDetail("账号事实"), "", false)
	}
	// rateOpened、rateTotal 分别是打开自动评价计划的启用账号数与启用账号总数。
	rateOpened, rateTotal := countEnabledGate(bundle, func(account AccountFact) bool { return account.AutoRateEnabled })
	// polishOpened、polishTotal 分别是打开商品擦亮计划的启用账号数与启用账号总数。
	polishOpened, polishTotal := countEnabledGate(bundle, func(account AccountFact) bool { return account.AutoPolishEnabled })
	if rateTotal == 0 || polishTotal == 0 {
		return checkItem(CheckAutoMaintenanceGate, title, GroupAutomation, StatusWarn, "没有处于启用状态的账号，无法核查该开关", "", false)
	}
	if rateOpened == 0 && polishOpened == 0 {
		return checkItem(CheckAutoMaintenanceGate, title, GroupAutomation, StatusWarn, fmt.Sprintf("%d 个启用账号全部关闭了自动评价与商品擦亮", rateTotal), "", false)
	}
	return checkItem(CheckAutoMaintenanceGate, title, GroupAutomation, StatusPass, fmt.Sprintf("%d 个启用账号已开启自动评价，%d 个已开启商品擦亮", rateOpened, polishOpened), "", false)
}
