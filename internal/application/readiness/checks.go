package readiness

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Cookie 续期计划健康判定使用的固定阈值；改动阈值会改变 warn 与 fail 的分界，必须同步前端文案。
const (
	// cookieExpiringWindowSeconds 是把续期计划视为「临近到期」的时间窗口（七天），单位秒。
	cookieExpiringWindowSeconds = int64(7 * 24 * 3600)
	// cookieFailureFailThreshold 是续期连续失败达到熔断判定的次数阈值；达到即视为续期链路已不可用。
	cookieFailureFailThreshold = 3
	// usageFailureRateWarnPercent 是近七日 AI 调用失败率触发隐患提示的百分比阈值。
	usageFailureRateWarnPercent = int64(20)
	// maxCategorySuggestions 是快照最多回传的主营品类预填条数，避免本地聚合结果过大撑爆响应。
	maxCategorySuggestions = 20
)

// factBundle 汇总一次自检读取所需的全部本地事实，以及每个端口各自的读取结果。
// 单个端口读取失败只影响依赖它的那几项检查：本结构把错误与事实一起带进评估阶段，
// 评估阶段据此把对应检查项写成 fail，而不是让整次快照失败。
type factBundle struct {
	// nowUnix 是本次快照的判定时刻（Unix 秒），Cookie 到期与用量窗口都以它为基准。
	nowUnix int64
	// accounts 是该用户名下全部账号的非敏感自检事实。
	accounts []AccountFact
	// accountsErr 是账号事实读取失败的原因；非 nil 时账号组与自动化组检查项一律写 fail。
	accountsErr error
	// aiConfig 是 AI 连接配置是否已配置的结论，不含地址、模型名与密钥明文。
	aiConfig AIConfigFact
	// aiConfigErr 是 AI 配置读取失败的原因。
	aiConfigErr error
	// budgets 是该用户名下全部账号的 AI 预算护栏配置。
	budgets []AIBudgetFact
	// budgetsErr 是预算护栏读取失败的原因。
	budgetsErr error
	// usage 是近七日账号级 AI 用量聚合。
	usage UsageFact
	// usageErr 是用量聚合读取失败的原因。
	usageErr error
	// channels 是该用户的非敏感通知渠道摘要，不含渠道配置与任何凭证。
	channels []ChannelFact
	// channelsErr 是通知渠道摘要读取失败的原因。
	channelsErr error
	// reply 是关键词、默认回复与店铺规则的配置现状计数。
	reply ReplyFact
	// replyErr 是话术现状读取失败的原因。
	replyErr error
	// templateCount 是该用户未删除的发货模板套数。
	templateCount int
	// templateErr 是发货模板读取失败的原因。
	templateErr error
	// categories 是本地聚合出的主营品类预填建议。
	categories []string
	// categoriesErr 是品类预填读取失败的原因；它只影响预填建议，不影响任何检查项结论。
	categoriesErr error
}

// loadFacts 依次读取全部本地事实端口；全程零平台请求、零 AI token、零外部副作用。
// ctx 绑定调用方取消信号；userID 是自检归属用户；返回值是带各自读取结果的事实包。
func (s *Service) loadFacts(ctx context.Context, userID int64) factBundle {
	// bundle 保存本次读取到的全部本地事实与各自的读取结果。
	bundle := factBundle{nowUnix: time.Now().Unix()}
	bundle.accounts, bundle.accountsErr = s.accounts.ListAccountFacts(ctx, userID)
	bundle.aiConfig, bundle.aiConfigErr = s.aiConfig.AIConfigFacts(ctx, userID)
	bundle.budgets, bundle.budgetsErr = s.budget.ListBudgetGuardrails(ctx, userID)
	bundle.usage, bundle.usageErr = s.budget.RecentUsage(ctx, userID)
	bundle.channels, bundle.channelsErr = s.notifications.ListChannelSummaries(ctx, userID)
	bundle.reply, bundle.replyErr = s.replies.ReplyFacts(ctx, userID)
	bundle.templateCount, bundle.templateErr = s.replies.DeliveryTemplateCount(ctx, userID)
	bundle.categories, bundle.categoriesErr = s.replies.CategorySuggestions(ctx, userID)
	return bundle
}

// hardError 从全部端口读取结果中识别权限拒绝；权限拒绝属于整次请求失败而不是单项检查失败。
// 返回值是非 nil 的权限错误，或 nil 表示没有任何端口报告权限问题。
func (b factBundle) hardError() error {
	// readErrors 是按固定顺序排列的全部端口读取结果，用于统一识别权限拒绝。
	readErrors := []error{b.accountsErr, b.aiConfigErr, b.budgetsErr, b.usageErr, b.channelsErr, b.replyErr, b.templateErr, b.categoriesErr}
	// readErr 是当前检查的端口读取结果。
	for _, readErr := range readErrors {
		if errors.Is(readErr, ErrForbidden) {
			return readErr
		}
	}
	return nil
}

// evaluate 按固定顺序评估全部十七项检查；顺序是前端展示顺序的一部分，不得调整。
// bundle 是已读取的本地事实包；返回值是长度固定为十七的结论切片。
func evaluate(bundle factBundle) []CheckItem {
	return []CheckItem{
		checkAccountPresent(bundle),
		checkAccountEnabled(bundle),
		checkCookieScheduleHealth(bundle),
		checkAITextConfigured(bundle),
		checkAITextConnectivity(),
		checkAIVisionConfigured(bundle),
		checkAIVisionConnectivity(),
		checkAIBudgetGuardrail(bundle),
		checkAIUsageRecent(bundle),
		checkNotificationChannelConfigured(bundle),
		checkNotificationChannelTest(),
		checkAutoDeliveryGate(bundle),
		checkAutoConsignGate(bundle),
		checkAutoBargainGate(bundle),
		checkAutoMaintenanceGate(bundle),
		checkReplyReadiness(bundle),
		checkDeliveryTemplateConfigured(bundle),
	}
}

// summarize 把十七项结论聚合成快照：计数只按状态统计，阻塞判定只看 blocking 且 fail 的项。
// bundle 提供生成时刻与品类预填；checks 是固定顺序的结论切片；返回值是完整快照。
func summarize(bundle factBundle, checks []CheckItem) Snapshot {
	// snapshot 是本次快照结果；计数在遍历结论时累加。
	snapshot := Snapshot{GeneratedAtUnix: bundle.nowUnix, Checks: checks, CategorySuggestions: categorySuggestions(bundle)}
	// item 是当前统计的检查项结论。
	for _, item := range checks {
		switch item.Status {
		case StatusWarn:
			snapshot.WarningCount++
		case StatusNotRun:
			snapshot.NotRunCount++
		case StatusFail:
			if item.Blocking {
				snapshot.BlockingCount++
			}
		}
	}
	snapshot.Ready = snapshot.BlockingCount == 0
	return snapshot
}

// categorySuggestions 归一主营品类预填建议：读取失败或为空时返回空切片，条目数受上限约束。
// 预填建议只是提示，候选类目来自 AI 归类，不保证与平台一致，因此不参与任何就绪判定。
func categorySuggestions(bundle factBundle) []string {
	if bundle.categoriesErr != nil || len(bundle.categories) == 0 {
		return []string{}
	}
	// suggestions 保存去除首尾空白、非空且不超过上限的品类预填建议。
	suggestions := make([]string, 0, len(bundle.categories))
	// category 是当前处理的本地聚合品类文本。
	for _, category := range bundle.categories {
		if len(suggestions) >= maxCategorySuggestions {
			break
		}
		// trimmed 是去除首尾空白后的品类文本。
		trimmed := strings.TrimSpace(category)
		if trimmed == "" {
			continue
		}
		suggestions = append(suggestions, trimmed)
	}
	return suggestions
}

// enabledAccounts 筛出允许运行的账号事实；停用账号不参与门禁开关与续期计划核查。
// bundle 是已读取的事实包；返回值是启用账号事实切片，账号读取失败时为空切片。
func enabledAccounts(bundle factBundle) []AccountFact {
	// enabled 保存筛选出的启用账号事实。
	enabled := make([]AccountFact, 0, len(bundle.accounts))
	// account 是当前筛选的账号事实。
	for _, account := range bundle.accounts {
		if account.Enabled {
			enabled = append(enabled, account)
		}
	}
	return enabled
}

// checkItem 构造一项检查结论骨架，调用方随后按事实覆盖状态与说明。
// key、title、group 是稳定标识与展示文本；status 是初始结论；detail 是初始中文说明；
// actionKey 是触发深度检测的动作键（无需显式动作时为空串）；blocking 表示该项失败是否阻塞开卖。
func checkItem(key, title, group, status, detail, actionKey string, blocking bool) CheckItem {
	return CheckItem{Key: key, Title: title, Group: group, Status: status, Detail: detail, ActionKey: actionKey, Blocking: blocking}
}

// cookieHealthTally 汇总启用账号的 Cookie 续期计划健康信号计数。
type cookieHealthTally struct {
	// missing 是完全没有续期计划记录的账号数；记录缺失本身是一种隐患但未必已经失效。
	missing int
	// expiring 是续期计划记录的到期时间落在未来七天内且尚未过期的账号数。
	expiring int
	// failing 是续期计划记录了连续失败但尚未达到熔断阈值的账号数。
	failing int
	// broken 是续期计划已停用、已过期或连续失败达到熔断阈值的账号数。
	broken int
}

// tallyCookieSchedule 把单个启用账号的续期计划事实累加进健康信号计数。
// account 是该账号的非敏感事实；nowUnix 是判定时刻；tally 是累加前的计数；返回值是累加后的计数。
func tallyCookieSchedule(account AccountFact, nowUnix int64, tally cookieHealthTally) cookieHealthTally {
	if !account.SchedulePresent {
		tally.missing++
		return tally
	}
	if account.ScheduleDisabled {
		tally.broken++
		return tally
	}
	if account.ConsecutiveFailures >= cookieFailureFailThreshold {
		tally.broken++
		return tally
	}
	if account.ExpireAtUnix > 0 && account.ExpireAtUnix <= nowUnix {
		tally.broken++
		return tally
	}
	if account.ExpireAtUnix > 0 && account.ExpireAtUnix <= nowUnix+cookieExpiringWindowSeconds {
		tally.expiring++
	}
	if account.ConsecutiveFailures > 0 {
		tally.failing++
	}
	return tally
}

// readFailureDetail 生成端口读取失败时的固定中文说明；它只描述「哪一类事实读不到」，不回显底层错误文本。
// subject 是不含凭证的事实类别名称；返回值是可直接展示的中文说明。
func readFailureDetail(subject string) string {
	return fmt.Sprintf("读取%s失败，无法核查该项", subject)
}
