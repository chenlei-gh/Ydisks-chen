package readiness

import (
	"errors"
	"strings"
	"testing"
)

// healthyFactBundle 构造一个十七项全部通过的本地事实包；单个用例只覆盖自己关心的那一项事实。
// nowUnix 是判定基准时刻（Unix 秒）；返回值是默认全部健康的事实包。
func healthyFactBundle(nowUnix int64) factBundle {
	return factBundle{
		nowUnix: nowUnix,
		accounts: []AccountFact{{
			CookieID: "cid", Enabled: true, AutoConfirm: true, AutoConsign: true, AutoBargain: true,
			AutoRateEnabled: true, AutoPolishEnabled: true, SchedulePresent: true,
			ExpireAtUnix: nowUnix + cookieExpiringWindowSeconds + 3600,
		}},
		aiConfig: AIConfigFact{TextEndpointConfigured: true, TextModelConfigured: true, TextKeyConfigured: true, VisionModelConfigured: true},
		budgets:  []AIBudgetFact{{CookieID: "cid", MaxCallsPerChat: 10}},
		usage:    UsageFact{StartDate: "2026-01-01", EndDate: "2026-01-07", Calls: 10, FailedCalls: 0, TotalTokens: 100},
		channels: []ChannelFact{{ID: 1, Name: "邮件", Type: "email", Enabled: true}},
		reply:    ReplyFact{KeywordCount: 3, AccountsWithKeyword: 1, AccountsWithDefaultReply: 1, AccountsWithShopRules: 1},
		// templateCount 保持为二，表示该用户名下已配置两套发货模板。
		templateCount: 2,
		// categories 保持为一条本地聚合品类，只用于预填建议，不参与任何就绪判定。
		categories: []string{"数码配件"},
	}
}

// checksTestNowUnix 是检查项判定统一使用的基准时刻；它远早于默认账号的到期时间，保证默认事实包落在健康区间。
const checksTestNowUnix = int64(1700000000)

// assertCheckItem 断言一项结论的稳定标识、分组、状态、阻塞属性与动作键。
// item 是待断言的结论；key、group、status、actionKey 是期望的标识、分组、状态与动作键；blocking 是期望的阻塞属性。
func assertCheckItem(t *testing.T, item CheckItem, key, group, status, actionKey string, blocking bool) {
	t.Helper()
	if item.Key != key || item.Group != group || item.Status != status || item.ActionKey != actionKey || item.Blocking != blocking {
		t.Fatalf("结论=%+v want key=%s group=%s status=%s action=%s blocking=%v", item, key, group, status, actionKey, blocking)
	}
	if strings.TrimSpace(item.Title) == "" || strings.TrimSpace(item.Detail) == "" {
		t.Fatalf("结论标题与说明不得为空: %+v", item)
	}
}

// TestCheckItemSkeletonFillsEveryField 验证结论骨架把全部字段原样写入，不做隐式裁剪或默认值替换。
func TestCheckItemSkeletonFillsEveryField(t *testing.T) {
	// item 是用骨架构造出的结论；每个入参都取一个可区分的值，便于发现被覆盖的字段。
	item := checkItem(CheckAccountPresent, "已绑定闲鱼账号", GroupAccount, StatusFail, "说明文本", ActionAITextPing, true)
	if item.Key != CheckAccountPresent || item.Title != "已绑定闲鱼账号" || item.Group != GroupAccount {
		t.Fatalf("骨架标识字段被改写: %+v", item)
	}
	if item.Status != StatusFail || item.Detail != "说明文本" || item.ActionKey != ActionAITextPing || !item.Blocking {
		t.Fatalf("骨架结论字段被改写: %+v", item)
	}
}

// TestReadFailureDetailHidesPortError 验证端口读取失败说明只描述事实类别，不回显底层错误文本。
func TestReadFailureDetailHidesPortError(t *testing.T) {
	// detail 是账号事实读取失败时展示给使用者的中文说明。
	detail := readFailureDetail("账号事实")
	if detail != "读取账号事实失败，无法核查该项" {
		t.Fatalf("失败说明=%q", detail)
	}
	if strings.Contains(detail, errReadinessPortFailure.Error()) {
		t.Fatalf("失败说明不得回显端口原始报错: %s", detail)
	}
}

// TestEvaluateKeepsFixedOrderAndThreeNotRun 验证评估顺序固定为十七项，且耗 token 与有外部副作用的三项恒为 not_run。
func TestEvaluateKeepsFixedOrderAndThreeNotRun(t *testing.T) {
	// checks 是默认健康事实包评估出的结论切片。
	checks := evaluate(healthyFactBundle(checksTestNowUnix))
	if len(checks) != len(expectedCheckOrder) {
		t.Fatalf("结论数量=%d want=%d", len(checks), len(expectedCheckOrder))
	}
	// index、expectedKey 分别是当前比对的结论下标与期望标识。
	for index, expectedKey := range expectedCheckOrder {
		if checks[index].Key != expectedKey {
			t.Fatalf("第 %d 项标识=%s want=%s", index, checks[index].Key, expectedKey)
		}
	}
	assertCheckItem(t, checks[4], CheckAITextConnectivity, GroupAI, StatusNotRun, ActionAITextPing, true)
	assertCheckItem(t, checks[6], CheckAIVisionConnectivity, GroupAI, StatusNotRun, ActionAIVisionPing, false)
	assertCheckItem(t, checks[10], CheckNotificationChannelTest, GroupNotification, StatusNotRun, ActionNotificationChannelSendTest, false)
}

// TestEvaluateHealthyBundlePassesEveryRunnableCheck 验证默认健康事实包下，除三项 not_run 外其余十四项全部为 pass。
func TestEvaluateHealthyBundlePassesEveryRunnableCheck(t *testing.T) {
	// checks 是默认健康事实包评估出的结论切片。
	checks := evaluate(healthyFactBundle(checksTestNowUnix))
	// item 是当前核对的结论。
	for _, item := range checks {
		if item.Status == StatusNotRun {
			continue
		}
		if item.Status != StatusPass {
			t.Fatalf("健康事实包下检查项 %s 状态=%s want=%s", item.Key, item.Status, StatusPass)
		}
	}
}

// TestCheckAccountPresentBranches 验证「已绑定闲鱼账号」的读取失败、零账号与有账号三条分支。
func TestCheckAccountPresentBranches(t *testing.T) {
	// cases 是「名称、事实包、期望状态、期望说明」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// bundle 是待评估的事实包。
		bundle factBundle
		// wantStatus 是期望结论状态。
		wantStatus string
		// wantDetail 是期望的中文说明。
		wantDetail string
	}{
		{name: "读取失败", bundle: factBundle{accountsErr: errReadinessPortFailure}, wantStatus: StatusFail, wantDetail: readFailureDetail("账号事实")},
		{name: "零账号", bundle: factBundle{}, wantStatus: StatusFail, wantDetail: "当前用户尚未绑定任何闲鱼账号"},
		{name: "已有账号", bundle: factBundle{accounts: []AccountFact{{CookieID: "a"}, {CookieID: "b"}}}, wantStatus: StatusPass, wantDetail: "已绑定 2 个闲鱼账号"},
	}
	// testCase 是当前遍历的分支组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// item 是当前分支评估出的结论。
			item := checkAccountPresent(testCase.bundle)
			assertCheckItem(t, item, CheckAccountPresent, GroupAccount, testCase.wantStatus, "", true)
			if item.Detail != testCase.wantDetail {
				t.Fatalf("说明=%q want=%q", item.Detail, testCase.wantDetail)
			}
		})
	}
}

// TestCheckAccountEnabledBranches 验证「账号处于启用状态」的读取失败、零账号、全部停用与部分启用四条分支。
func TestCheckAccountEnabledBranches(t *testing.T) {
	// cases 是「名称、事实包、期望状态、期望说明」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// bundle 是待评估的事实包。
		bundle factBundle
		// wantStatus 是期望结论状态。
		wantStatus string
		// wantDetail 是期望的中文说明。
		wantDetail string
	}{
		{name: "读取失败", bundle: factBundle{accountsErr: errReadinessPortFailure}, wantStatus: StatusFail, wantDetail: readFailureDetail("账号事实")},
		{name: "零账号", bundle: factBundle{}, wantStatus: StatusFail, wantDetail: "没有可启用的闲鱼账号"},
		{
			name: "全部停用",
			bundle: factBundle{accounts: []AccountFact{
				{CookieID: "a", Enabled: false},
				{CookieID: "b", Enabled: false},
			}},
			wantStatus: StatusFail,
			wantDetail: "名下 2 个账号全部处于停用状态",
		},
		{
			name: "部分启用",
			bundle: factBundle{accounts: []AccountFact{
				{CookieID: "a", Enabled: true},
				{CookieID: "b", Enabled: false},
			}},
			wantStatus: StatusPass,
			wantDetail: "2 个账号中有 1 个处于启用状态",
		},
	}
	// testCase 是当前遍历的分支组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// item 是当前分支评估出的结论。
			item := checkAccountEnabled(testCase.bundle)
			assertCheckItem(t, item, CheckAccountEnabled, GroupAccount, testCase.wantStatus, "", true)
			if item.Detail != testCase.wantDetail {
				t.Fatalf("说明=%q want=%q", item.Detail, testCase.wantDetail)
			}
		})
	}
}

// TestCheckCookieScheduleHealthBranches 验证「Cookie 续期计划健康」的五条聚合结论与读取失败分支。
func TestCheckCookieScheduleHealthBranches(t *testing.T) {
	// nowUnix 是判定基准时刻；所有到期时间都相对它构造。
	nowUnix := checksTestNowUnix
	// cases 是「名称、启用账号事实切片、期望状态、期望说明」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// accounts 是该用户名下的账号事实。
		accounts []AccountFact
		// wantStatus 是期望结论状态。
		wantStatus string
		// wantDetail 是期望的中文说明。
		wantDetail string
	}{
		{
			name:       "全部健康",
			accounts:   []AccountFact{{CookieID: "a", Enabled: true, SchedulePresent: true, ExpireAtUnix: nowUnix + cookieExpiringWindowSeconds + 1}},
			wantStatus: StatusPass,
			wantDetail: "1 个启用账号的 Cookie 续期计划均处于健康状态",
		},
		{
			name:       "缺少续期计划记录",
			accounts:   []AccountFact{{CookieID: "a", Enabled: true}},
			wantStatus: StatusWarn,
			wantDetail: "1 个账号没有 Cookie 续期计划记录，登录态过期后无法自动恢复",
		},
		{
			name: "临近到期且出现过失败",
			accounts: []AccountFact{
				{CookieID: "a", Enabled: true, SchedulePresent: true, ConsecutiveFailures: 1, ExpireAtUnix: nowUnix + cookieExpiringWindowSeconds},
			},
			wantStatus: StatusWarn,
			wantDetail: "1 个账号的 Cookie 将在七天内到期，1 个账号的续期出现过失败",
		},
		{
			name:       "续期链路已不可用",
			accounts:   []AccountFact{{CookieID: "a", Enabled: true, SchedulePresent: true, ScheduleDisabled: true}},
			wantStatus: StatusFail,
			wantDetail: "1 个账号的 Cookie 续期计划已停用、已过期或连续失败达到熔断阈值",
		},
		{
			name:       "没有启用账号",
			accounts:   []AccountFact{{CookieID: "a", Enabled: false}},
			wantStatus: StatusFail,
			wantDetail: "没有处于启用状态的账号，无法核查 Cookie 续期计划",
		},
	}
	// testCase 是当前遍历的分支组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// bundle 是只填账号事实与判定时刻的事实包；该项不依赖其它端口。
			bundle := factBundle{nowUnix: nowUnix, accounts: testCase.accounts}
			// item 是当前分支评估出的结论。
			item := checkCookieScheduleHealth(bundle)
			assertCheckItem(t, item, CheckCookieScheduleHealth, GroupAccount, testCase.wantStatus, "", true)
			if item.Detail != testCase.wantDetail {
				t.Fatalf("说明=%q want=%q", item.Detail, testCase.wantDetail)
			}
		})
	}
	// failed 是账号事实读取失败时的结论；端口失败只影响该项，不让整次快照失败。
	failed := checkCookieScheduleHealth(factBundle{accountsErr: errReadinessPortFailure})
	assertCheckItem(t, failed, CheckCookieScheduleHealth, GroupAccount, StatusFail, "", true)
	if failed.Detail != readFailureDetail("账号事实") {
		t.Fatalf("读取失败说明=%q", failed.Detail)
	}
}

// TestCheckCookieScheduleHealthPrefersBrokenOverWarn 验证损坏计数优先于缺失与临近到期计数。
func TestCheckCookieScheduleHealthPrefersBrokenOverWarn(t *testing.T) {
	// bundle 同时含一个损坏账号、一个缺记录账号与一个临近到期账号；结论必须按最严重的损坏上报。
	bundle := factBundle{nowUnix: checksTestNowUnix, accounts: []AccountFact{
		{CookieID: "a", Enabled: true},
		{CookieID: "b", Enabled: true, SchedulePresent: true, ConsecutiveFailures: 1, ExpireAtUnix: checksTestNowUnix + 1},
		{CookieID: "c", Enabled: true, SchedulePresent: true, ScheduleDisabled: true},
	}}
	// item 是评估出的结论。
	item := checkCookieScheduleHealth(bundle)
	if item.Status != StatusFail || !strings.Contains(item.Detail, "1 个账号的 Cookie 续期计划已停用") {
		t.Fatalf("损坏计数未优先: %+v", item)
	}
}

// TestCheckAITextConfiguredBranches 验证「AI 文本模型参数已配置」的三种缺失组合文案与读取失败分支。
func TestCheckAITextConfiguredBranches(t *testing.T) {
	// cases 是「名称、AI 配置事实、期望状态、期望说明」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// fact 是待评估的 AI 配置事实。
		fact AIConfigFact
		// wantStatus 是期望结论状态。
		wantStatus string
		// wantDetail 是期望的中文说明。
		wantDetail string
	}{
		{
			name:       "全部已配置",
			fact:       AIConfigFact{TextEndpointConfigured: true, TextModelConfigured: true, TextKeyConfigured: true},
			wantStatus: StatusPass,
			wantDetail: "AI 文本模型的服务地址、模型名称与访问密钥均已配置",
		},
		{
			name:       "三项全缺",
			fact:       AIConfigFact{},
			wantStatus: StatusFail,
			wantDetail: "AI 文本模型连接参数不完整，缺少：服务地址、模型名称、访问密钥",
		},
		{
			name:       "缺少访问密钥",
			fact:       AIConfigFact{TextEndpointConfigured: true, TextModelConfigured: true},
			wantStatus: StatusFail,
			wantDetail: "AI 文本模型连接参数不完整，缺少：访问密钥",
		},
		{
			name:       "缺少服务地址与模型名称",
			fact:       AIConfigFact{TextKeyConfigured: true},
			wantStatus: StatusFail,
			wantDetail: "AI 文本模型连接参数不完整，缺少：服务地址、模型名称",
		},
	}
	// testCase 是当前遍历的分支组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// item 是当前分支评估出的结论。
			item := checkAITextConfigured(factBundle{aiConfig: testCase.fact})
			assertCheckItem(t, item, CheckAITextConfigured, GroupAI, testCase.wantStatus, "", true)
			if item.Detail != testCase.wantDetail {
				t.Fatalf("说明=%q want=%q", item.Detail, testCase.wantDetail)
			}
		})
	}
	// failed 是 AI 配置读取失败时的结论。
	failed := checkAITextConfigured(factBundle{aiConfigErr: errReadinessPortFailure})
	assertCheckItem(t, failed, CheckAITextConfigured, GroupAI, StatusFail, "", true)
	if failed.Detail != readFailureDetail("AI 配置") {
		t.Fatalf("读取失败说明=%q", failed.Detail)
	}
}

// TestCheckAIVisionConfiguredBranches 验证「AI 视觉模型已配置」的非阻塞属性与三条分支。
func TestCheckAIVisionConfiguredBranches(t *testing.T) {
	// configured 是视觉模型名称已配置时的结论；该项非阻塞。
	configured := checkAIVisionConfigured(factBundle{aiConfig: AIConfigFact{VisionModelConfigured: true}})
	assertCheckItem(t, configured, CheckAIVisionConfigured, GroupAI, StatusPass, "", false)
	if configured.Detail != "AI 视觉模型名称已配置" {
		t.Fatalf("说明=%q", configured.Detail)
	}
	// missing 是视觉模型名称未配置时的结论；只提示隐患不阻塞开卖。
	missing := checkAIVisionConfigured(factBundle{aiConfig: AIConfigFact{}})
	assertCheckItem(t, missing, CheckAIVisionConfigured, GroupAI, StatusWarn, "", false)
	if missing.Detail != "尚未配置 AI 视觉模型名称，图片类消息将无法走视觉识别" {
		t.Fatalf("说明=%q", missing.Detail)
	}
	// failed 是 AI 配置读取失败时的结论；失败同样不阻塞开卖。
	failed := checkAIVisionConfigured(factBundle{aiConfigErr: errReadinessPortFailure})
	assertCheckItem(t, failed, CheckAIVisionConfigured, GroupAI, StatusFail, "", false)
	if failed.Detail != readFailureDetail("AI 配置") {
		t.Fatalf("读取失败说明=%q", failed.Detail)
	}
}

// TestConnectivityAndChannelTestStayNotRun 验证两项连通性与通知渠道真实可达恒为 not_run 且带动作键。
func TestConnectivityAndChannelTestStayNotRun(t *testing.T) {
	// text 是 AI 文本模型连通性的快照占位结论；它消耗 token，因此必须由显式动作触发。
	text := checkAITextConnectivity()
	assertCheckItem(t, text, CheckAITextConnectivity, GroupAI, StatusNotRun, ActionAITextPing, true)
	if !strings.Contains(text.Detail, "消耗 AI token") {
		t.Fatalf("文本连通性说明必须交代 token 消耗: %q", text.Detail)
	}
	// vision 是 AI 视觉模型连通性的快照占位结论。
	vision := checkAIVisionConnectivity()
	assertCheckItem(t, vision, CheckAIVisionConnectivity, GroupAI, StatusNotRun, ActionAIVisionPing, false)
	if !strings.Contains(vision.Detail, "消耗 AI token") {
		t.Fatalf("视觉连通性说明必须交代 token 消耗: %q", vision.Detail)
	}
	// channel 是通知渠道真实可达的快照占位结论；它是本用例唯一带外部副作用的检查。
	channel := checkNotificationChannelTest()
	assertCheckItem(t, channel, CheckNotificationChannelTest, GroupNotification, StatusNotRun, ActionNotificationChannelSendTest, false)
	if !strings.Contains(channel.Detail, "真实发送") {
		t.Fatalf("通知渠道说明必须交代真实发送副作用: %q", channel.Detail)
	}
}

// TestCheckAIBudgetGuardrailBranches 验证「AI 预算护栏」的读取失败、零账号、全零上限与部分有上限四条分支。
func TestCheckAIBudgetGuardrailBranches(t *testing.T) {
	// cases 是「名称、护栏事实切片、期望状态、期望说明」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// budgets 是该用户名下全部账号的护栏事实。
		budgets []AIBudgetFact
		// wantStatus 是期望结论状态。
		wantStatus string
		// wantDetail 是期望的中文说明。
		wantDetail string
	}{
		{name: "零账号", budgets: nil, wantStatus: StatusWarn, wantDetail: "名下没有账号可供配置 AI 预算护栏"},
		{
			name:       "全部不受限",
			budgets:    []AIBudgetFact{{CookieID: "a"}, {CookieID: "b"}},
			wantStatus: StatusWarn,
			wantDetail: "2 个账号都没有配置 AI 调用次数或耗时上限，异常对话可能持续消耗额度",
		},
		{
			name: "部分账号有上限",
			budgets: []AIBudgetFact{
				{CookieID: "a"},
				{CookieID: "b", MaxDurationMSPerMessage: 5000},
			},
			wantStatus: StatusPass,
			wantDetail: "2 个账号中有 1 个已配置 AI 调用次数或耗时上限",
		},
		{
			name: "耗时上限同样算护栏",
			budgets: []AIBudgetFact{
				{CookieID: "a", MaxDurationMSPerChat: 1},
			},
			wantStatus: StatusPass,
			wantDetail: "1 个账号中有 1 个已配置 AI 调用次数或耗时上限",
		},
	}
	// testCase 是当前遍历的分支组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// item 是当前分支评估出的结论；该项非阻塞。
			item := checkAIBudgetGuardrail(factBundle{budgets: testCase.budgets})
			assertCheckItem(t, item, CheckAIBudgetGuardrail, GroupBudget, testCase.wantStatus, "", false)
			if item.Detail != testCase.wantDetail {
				t.Fatalf("说明=%q want=%q", item.Detail, testCase.wantDetail)
			}
		})
	}
	// failed 是护栏读取失败时的结论；失败同样不阻塞开卖。
	failed := checkAIBudgetGuardrail(factBundle{budgetsErr: errReadinessPortFailure})
	assertCheckItem(t, failed, CheckAIBudgetGuardrail, GroupBudget, StatusFail, "", false)
	if failed.Detail != readFailureDetail("AI 预算护栏") {
		t.Fatalf("读取失败说明=%q", failed.Detail)
	}
}

// TestCheckAIUsageRecentBranches 验证「近七日 AI 用量」的无调用、失败率阈值边界与读取失败分支。
func TestCheckAIUsageRecentBranches(t *testing.T) {
	// cases 是「名称、用量聚合、期望状态、期望说明」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// usage 是待评估的近七日用量聚合。
		usage UsageFact
		// wantStatus 是期望结论状态。
		wantStatus string
		// wantDetail 是期望的中文说明。
		wantDetail string
	}{
		{
			name:       "零调用",
			usage:      UsageFact{StartDate: "2026-01-01", EndDate: "2026-01-07"},
			wantStatus: StatusPass,
			wantDetail: "2026-01-01 至 2026-01-07 没有任何 AI 调用记录",
		},
		{
			name:       "失败率恰好等于阈值",
			usage:      UsageFact{StartDate: "2026-01-01", EndDate: "2026-01-07", Calls: 100, FailedCalls: usageFailureRateWarnPercent, TotalTokens: 900},
			wantStatus: StatusWarn,
			wantDetail: "2026-01-01 至 2026-01-07 共 100 次调用，失败 20 次，失败率 20%，累计消耗 900 Token",
		},
		{
			name:       "失败率低于阈值",
			usage:      UsageFact{StartDate: "2026-01-01", EndDate: "2026-01-07", Calls: 100, FailedCalls: usageFailureRateWarnPercent - 1, TotalTokens: 900},
			wantStatus: StatusPass,
			wantDetail: "2026-01-01 至 2026-01-07 共 100 次调用，失败 19 次，失败率 19%，累计消耗 900 Token",
		},
		{
			name:       "失败率高于阈值",
			usage:      UsageFact{StartDate: "2026-01-01", EndDate: "2026-01-07", Calls: 4, FailedCalls: 3, TotalTokens: 30},
			wantStatus: StatusWarn,
			wantDetail: "2026-01-01 至 2026-01-07 共 4 次调用，失败 3 次，失败率 75%，累计消耗 30 Token",
		},
	}
	// testCase 是当前遍历的分支组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// item 是当前分支评估出的结论；该项非阻塞。
			item := checkAIUsageRecent(factBundle{usage: testCase.usage})
			assertCheckItem(t, item, CheckAIUsageRecent, GroupBudget, testCase.wantStatus, "", false)
			if item.Detail != testCase.wantDetail {
				t.Fatalf("说明=%q want=%q", item.Detail, testCase.wantDetail)
			}
		})
	}
	// failed 是用量聚合读取失败时的结论。
	failed := checkAIUsageRecent(factBundle{usageErr: errReadinessPortFailure})
	assertCheckItem(t, failed, CheckAIUsageRecent, GroupBudget, StatusFail, "", false)
	if failed.Detail != readFailureDetail("AI 用量聚合") {
		t.Fatalf("读取失败说明=%q", failed.Detail)
	}
}

// TestCheckNotificationChannelConfiguredBranches 验证「通知渠道已配置并启用」的零渠道、全部停用、有启用与读取失败分支。
func TestCheckNotificationChannelConfiguredBranches(t *testing.T) {
	// cases 是「名称、渠道摘要切片、期望状态、期望说明」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// channels 是该用户的非敏感渠道摘要。
		channels []ChannelFact
		// wantStatus 是期望结论状态。
		wantStatus string
		// wantDetail 是期望的中文说明。
		wantDetail string
	}{
		{name: "零渠道", channels: nil, wantStatus: StatusWarn, wantDetail: "尚未配置任何通知渠道，账号异常与人工处理提醒无法送达"},
		{
			name:       "全部停用",
			channels:   []ChannelFact{{ID: 1, Name: "邮件", Type: "email"}, {ID: 2, Name: "Webhook", Type: "webhook"}},
			wantStatus: StatusWarn,
			wantDetail: "已配置 2 个通知渠道但全部处于停用状态",
		},
		{
			name: "部分启用",
			channels: []ChannelFact{
				{ID: 1, Name: "邮件", Type: "email"},
				{ID: 2, Name: "Webhook", Type: "webhook", Enabled: true},
			},
			wantStatus: StatusPass,
			wantDetail: "已配置 2 个通知渠道，其中 1 个处于启用状态",
		},
	}
	// testCase 是当前遍历的分支组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// item 是当前分支评估出的结论；该项非阻塞。
			item := checkNotificationChannelConfigured(factBundle{channels: testCase.channels})
			assertCheckItem(t, item, CheckNotificationChannelConfigured, GroupNotification, testCase.wantStatus, "", false)
			if item.Detail != testCase.wantDetail {
				t.Fatalf("说明=%q want=%q", item.Detail, testCase.wantDetail)
			}
		})
	}
	// failed 是渠道摘要读取失败时的结论；读取失败不得让整次快照失败。
	failed := checkNotificationChannelConfigured(factBundle{channelsErr: errReadinessPortFailure})
	assertCheckItem(t, failed, CheckNotificationChannelConfigured, GroupNotification, StatusFail, "", false)
	if failed.Detail != readFailureDetail("通知渠道摘要") {
		t.Fatalf("读取失败说明=%q", failed.Detail)
	}
}

// TestGateConclusionBranches 验证门禁开关结论的四条分支：零启用账号、全部关闭、部分开启与全部开启。
func TestGateConclusionBranches(t *testing.T) {
	// cases 是「名称、打开数、启用账号总数、期望状态、期望说明」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// opened 是打开该门禁开关的启用账号数。
		opened int
		// total 是参与统计的启用账号总数。
		total int
		// wantStatus 是期望结论状态。
		wantStatus string
		// wantDetail 是期望的中文说明。
		wantDetail string
	}{
		{name: "零启用账号", opened: 0, total: 0, wantStatus: StatusWarn, wantDetail: "没有处于启用状态的账号，无法核查该开关"},
		{name: "全部关闭", opened: 0, total: 2, wantStatus: StatusWarn, wantDetail: "关闭说明"},
		{name: "部分开启", opened: 1, total: 3, wantStatus: StatusWarn, wantDetail: "开启说明；另有 2 个启用账号未开启"},
		{name: "全部开启", opened: 3, total: 3, wantStatus: StatusPass, wantDetail: "开启说明"},
	}
	// testCase 是当前遍历的分支组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// item 是当前分支评估出的结论。
			item := gateConclusion(CheckAutoDeliveryGate, "自动发货总开关", testCase.opened, testCase.total, false, "开启说明", "关闭说明")
			assertCheckItem(t, item, CheckAutoDeliveryGate, GroupAutomation, testCase.wantStatus, "", false)
			if item.Detail != testCase.wantDetail {
				t.Fatalf("说明=%q want=%q", item.Detail, testCase.wantDetail)
			}
		})
	}
}

// TestCountEnabledGateIgnoresDisabledAccounts 验证门禁开关统计只看启用账号，停用账号既不计入分子也不计入分母。
func TestCountEnabledGateIgnoresDisabledAccounts(t *testing.T) {
	// bundle 含两个启用账号（一个已开自动发货）与一个已开自动发货的停用账号。
	bundle := factBundle{accounts: []AccountFact{
		{CookieID: "a", Enabled: true, AutoConfirm: true},
		{CookieID: "b", Enabled: true},
		{CookieID: "c", Enabled: false, AutoConfirm: true},
	}}
	// opened、total 分别是打开开关的启用账号数与启用账号总数。
	opened, total := countEnabledGate(bundle, func(account AccountFact) bool { return account.AutoConfirm })
	if opened != 1 || total != 2 {
		t.Fatalf("门禁统计 opened=%d total=%d want 1/2", opened, total)
	}
	// emptyOpened、emptyTotal 是没有任何账号时的统计结果。
	emptyOpened, emptyTotal := countEnabledGate(factBundle{}, func(account AccountFact) bool { return account.AutoConfirm })
	if emptyOpened != 0 || emptyTotal != 0 {
		t.Fatalf("无账号时统计 opened=%d total=%d want 0/0", emptyOpened, emptyTotal)
	}
}

// TestAutoGateChecksReadFailureAndEnabled 验证三个门禁开关检查项在账号事实读取失败时写 fail、健康时写 pass。
func TestAutoGateChecksReadFailureAndEnabled(t *testing.T) {
	// failedBundle 是账号事实读取失败的事实包；三个门禁项都必须写 fail 且不阻塞开卖。
	failedBundle := factBundle{accountsErr: errReadinessPortFailure}
	// deliveryFailed 是自动发货总开关在读取失败时的结论。
	deliveryFailed := checkAutoDeliveryGate(failedBundle)
	// consignFailed 是自动确认发货开关在读取失败时的结论。
	consignFailed := checkAutoConsignGate(failedBundle)
	// bargainFailed 是砍价自动免拼开关在读取失败时的结论。
	bargainFailed := checkAutoBargainGate(failedBundle)
	assertCheckItem(t, deliveryFailed, CheckAutoDeliveryGate, GroupAutomation, StatusFail, "", false)
	assertCheckItem(t, consignFailed, CheckAutoConsignGate, GroupAutomation, StatusFail, "", false)
	assertCheckItem(t, bargainFailed, CheckAutoBargainGate, GroupAutomation, StatusFail, "", false)
	// healthyBundle 是三个开关全部开启的事实包。
	healthyBundle := healthyFactBundle(checksTestNowUnix)
	// delivery 是健康事实包下自动发货总开关的结论。
	delivery := checkAutoDeliveryGate(healthyBundle)
	// consign 是健康事实包下自动确认发货开关的结论。
	consign := checkAutoConsignGate(healthyBundle)
	// bargain 是健康事实包下砍价自动免拼开关的结论。
	bargain := checkAutoBargainGate(healthyBundle)
	assertCheckItem(t, delivery, CheckAutoDeliveryGate, GroupAutomation, StatusPass, "", false)
	assertCheckItem(t, consign, CheckAutoConsignGate, GroupAutomation, StatusPass, "", false)
	assertCheckItem(t, bargain, CheckAutoBargainGate, GroupAutomation, StatusPass, "", false)
	if delivery.Detail != "1 个启用账号已开启自动发货" {
		t.Fatalf("自动发货说明=%q", delivery.Detail)
	}
	if consign.Detail != "1 个启用账号已开启自动确认发货" {
		t.Fatalf("自动确认发货说明=%q", consign.Detail)
	}
	if bargain.Detail != "1 个启用账号已开启砍价自动免拼" {
		t.Fatalf("砍价免拼说明=%q", bargain.Detail)
	}
}

// TestCheckAutoMaintenanceGateBranches 验证「自动评价与擦亮开关」的读取失败、零启用账号、全关与有开启分支。
func TestCheckAutoMaintenanceGateBranches(t *testing.T) {
	// failed 是账号事实读取失败时的结论；该项非阻塞。
	failed := checkAutoMaintenanceGate(factBundle{accountsErr: errReadinessPortFailure})
	assertCheckItem(t, failed, CheckAutoMaintenanceGate, GroupAutomation, StatusFail, "", false)
	if failed.Detail != readFailureDetail("账号事实") {
		t.Fatalf("读取失败说明=%q", failed.Detail)
	}
	// noneEnabled 是没有任何启用账号时的结论；两个计划都没有可核查对象。
	noneEnabled := checkAutoMaintenanceGate(factBundle{accounts: []AccountFact{{CookieID: "a"}}})
	assertCheckItem(t, noneEnabled, CheckAutoMaintenanceGate, GroupAutomation, StatusWarn, "", false)
	if noneEnabled.Detail != "没有处于启用状态的账号，无法核查该开关" {
		t.Fatalf("零启用账号说明=%q", noneEnabled.Detail)
	}
	// allClosed 是两个计划都无人开启时的结论。
	allClosed := checkAutoMaintenanceGate(factBundle{accounts: []AccountFact{
		{CookieID: "a", Enabled: true},
		{CookieID: "b", Enabled: true},
	}})
	assertCheckItem(t, allClosed, CheckAutoMaintenanceGate, GroupAutomation, StatusWarn, "", false)
	if allClosed.Detail != "2 个启用账号全部关闭了自动评价与商品擦亮" {
		t.Fatalf("全关说明=%q", allClosed.Detail)
	}
	// partiallyOpened 是只有一个计划开启时的结论；两个计划合并成一项核查。
	partiallyOpened := checkAutoMaintenanceGate(factBundle{accounts: []AccountFact{
		{CookieID: "a", Enabled: true, AutoPolishEnabled: true},
		{CookieID: "b", Enabled: true},
	}})
	assertCheckItem(t, partiallyOpened, CheckAutoMaintenanceGate, GroupAutomation, StatusPass, "", false)
	if partiallyOpened.Detail != "0 个启用账号已开启自动评价，1 个已开启商品擦亮" {
		t.Fatalf("部分开启说明=%q", partiallyOpened.Detail)
	}
}

// TestCheckReplyReadinessBranches 验证「话术配置现状」的三类全空、有配置与读取失败分支。
func TestCheckReplyReadinessBranches(t *testing.T) {
	// empty 是关键词、默认回复与店铺规则全部为空时的结论；它只提示隐患不阻塞开卖。
	empty := checkReplyReadiness(factBundle{})
	assertCheckItem(t, empty, CheckReplyReadiness, GroupReply, StatusWarn, "", false)
	if empty.Detail != "尚未配置任何关键词、默认回复与店铺规则，买家消息将完全依赖 AI 生成" {
		t.Fatalf("全空说明=%q", empty.Detail)
	}
	// configured 是三类话术都有配置时的结论。
	configured := checkReplyReadiness(factBundle{reply: ReplyFact{KeywordCount: 5, AccountsWithDefaultReply: 2, AccountsWithShopRules: 1}})
	assertCheckItem(t, configured, CheckReplyReadiness, GroupReply, StatusPass, "", false)
	if configured.Detail != "已配置 5 条关键词，2 个账号有默认回复，1 个账号有店铺规则" {
		t.Fatalf("有配置说明=%q", configured.Detail)
	}
	// keywordOnly 是只配置了关键词时的结论；任意一类非空即不算全空。
	keywordOnly := checkReplyReadiness(factBundle{reply: ReplyFact{KeywordCount: 1}})
	assertCheckItem(t, keywordOnly, CheckReplyReadiness, GroupReply, StatusPass, "", false)
	// rulesOnly 是只配置了店铺规则时的结论。
	rulesOnly := checkReplyReadiness(factBundle{reply: ReplyFact{AccountsWithShopRules: 1}})
	assertCheckItem(t, rulesOnly, CheckReplyReadiness, GroupReply, StatusPass, "", false)
	// failed 是话术现状读取失败时的结论。
	failed := checkReplyReadiness(factBundle{replyErr: errReadinessPortFailure})
	assertCheckItem(t, failed, CheckReplyReadiness, GroupReply, StatusFail, "", false)
	if failed.Detail != readFailureDetail("话术配置现状") {
		t.Fatalf("读取失败说明=%q", failed.Detail)
	}
}

// TestCheckDeliveryTemplateConfiguredBranches 验证「发货模板已配置」的零套阻塞失败、有套通过与读取失败分支。
func TestCheckDeliveryTemplateConfiguredBranches(t *testing.T) {
	// none 是零套模板时的结论；该项 blocking，零套必然阻塞开卖。
	none := checkDeliveryTemplateConfigured(factBundle{})
	assertCheckItem(t, none, CheckDeliveryTemplateConfigured, GroupReply, StatusFail, "", true)
	if none.Detail != "尚未配置任何发货模板，付款后无法自动交付" {
		t.Fatalf("零套说明=%q", none.Detail)
	}
	// negative 是端口返回负数套数时的结论；不大于零一律按零套处理。
	negative := checkDeliveryTemplateConfigured(factBundle{templateCount: -1})
	assertCheckItem(t, negative, CheckDeliveryTemplateConfigured, GroupReply, StatusFail, "", true)
	// configured 是有套模板时的结论。
	configured := checkDeliveryTemplateConfigured(factBundle{templateCount: 3})
	assertCheckItem(t, configured, CheckDeliveryTemplateConfigured, GroupReply, StatusPass, "", true)
	if configured.Detail != "已配置 3 套发货模板" {
		t.Fatalf("有套说明=%q", configured.Detail)
	}
	// failed 是发货模板读取失败时的结论；读取失败同样阻塞开卖。
	failed := checkDeliveryTemplateConfigured(factBundle{templateErr: errReadinessPortFailure})
	assertCheckItem(t, failed, CheckDeliveryTemplateConfigured, GroupReply, StatusFail, "", true)
	if failed.Detail != readFailureDetail("发货模板") {
		t.Fatalf("读取失败说明=%q", failed.Detail)
	}
}

// TestSummarizeCountsOnlyStatusAndBlocking 验证快照计数只按状态统计，阻塞判定只看 blocking 且 fail 的项。
func TestSummarizeCountsOnlyStatusAndBlocking(t *testing.T) {
	// checks 是人工构造的结论切片，覆盖四种状态与阻塞与非阻塞的组合。
	checks := []CheckItem{
		checkItem("a", "甲", GroupAccount, StatusPass, "通过", "", true),
		checkItem("b", "乙", GroupAI, StatusFail, "阻塞失败", "", true),
		checkItem("c", "丙", GroupAI, StatusFail, "非阻塞失败", "", false),
		checkItem("d", "丁", GroupBudget, StatusWarn, "隐患", "", true),
		checkItem("e", "戊", GroupNotification, StatusNotRun, "未执行", ActionAITextPing, true),
	}
	// snapshot 是聚合出的快照。
	snapshot := summarize(factBundle{nowUnix: checksTestNowUnix}, checks)
	if snapshot.BlockingCount != 1 || snapshot.WarningCount != 1 || snapshot.NotRunCount != 1 {
		t.Fatalf("计数不符: blocking=%d warn=%d notRun=%d", snapshot.BlockingCount, snapshot.WarningCount, snapshot.NotRunCount)
	}
	if snapshot.Ready {
		t.Fatal("存在 blocking 且 fail 的项时快照不得判定为就绪")
	}
	if snapshot.GeneratedAtUnix != checksTestNowUnix {
		t.Fatalf("生成时间=%d want=%d", snapshot.GeneratedAtUnix, checksTestNowUnix)
	}
	if len(snapshot.Checks) != len(checks) {
		t.Fatalf("聚合不得丢结论: got=%d want=%d", len(snapshot.Checks), len(checks))
	}
}

// TestFactBundleHardErrorOnlyOnForbidden 验证只有权限拒绝会让整次快照失败，普通端口失败只影响单项。
func TestFactBundleHardErrorOnlyOnForbidden(t *testing.T) {
	// clean 是不含任何读取失败的事实包。
	clean := factBundle{}
	if clean.hardError() != nil {
		t.Fatal("没有任何读取失败时不得报告权限拒绝")
	}
	// ordinary 是含普通读取失败的事实包。
	ordinary := factBundle{accountsErr: errReadinessPortFailure, usageErr: errReadinessPortFailure}
	if ordinary.hardError() != nil {
		t.Fatal("普通端口失败不得被当成权限拒绝")
	}
	// denied 是含权限拒绝的事实包；权限拒绝位于最后一个端口位置，用于验证全部端口都被检查。
	denied := factBundle{categoriesErr: ErrForbidden}
	if !errors.Is(denied.hardError(), ErrForbidden) {
		t.Fatal("任一端口报告权限拒绝时必须整次失败")
	}
}
