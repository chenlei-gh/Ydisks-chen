package readiness

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// readinessTestUserID 是应用层测试统一使用的自检归属用户主键；它只用于归属定位，不对应任何真实账号。
const readinessTestUserID int64 = 7

// expectedCheckOrder 是十七项自检的固定展示顺序；顺序变化会直接改变前端面板排列，必须与 evaluate 保持一致。
var expectedCheckOrder = []string{
	CheckAccountPresent, CheckAccountEnabled, CheckCookieScheduleHealth,
	CheckAITextConfigured, CheckAITextConnectivity, CheckAIVisionConfigured, CheckAIVisionConnectivity,
	CheckAIBudgetGuardrail, CheckAIUsageRecent, CheckNotificationChannelConfigured, CheckNotificationChannelTest,
	CheckAutoDeliveryGate, CheckAutoConsignGate, CheckAutoBargainGate, CheckAutoMaintenanceGate,
	CheckReplyReadiness, CheckDeliveryTemplateConfigured,
}

// overflowCategoryCount 是超过品类预填上限的测试条目数；它比上限多五条，用于验证截断位置。
const overflowCategoryCount = maxCategorySuggestions + 5

// findCheck 在结论切片中按稳定标识查找检查项。
// checks 是固定顺序的结论切片；key 是稳定的检查项标识；返回值是命中的结论与是否命中。
func findCheck(checks []CheckItem, key string) (CheckItem, bool) {
	// item 是当前比对的检查项结论。
	for _, item := range checks {
		if item.Key == key {
			return item, true
		}
	}
	return CheckItem{}, false
}

// overflowCategories 构造一批超过预填上限的非空品类文本。
// 返回值是长度固定的品类文本切片，条目内容互不相同以便验证截断发生在第几条。
func overflowCategories() []string {
	// categories 保存构造出的品类文本。
	categories := make([]string, 0, overflowCategoryCount)
	// index 是当前构造的品类序号。
	for index := 0; index < overflowCategoryCount; index++ {
		categories = append(categories, fmt.Sprintf("品类%d", index))
	}
	return categories
}

// TestNewServiceRejectsMissingPorts 验证六个必需端口任一缺失时构造失败，不留下半可用对象。
func TestNewServiceRejectsMissingPorts(t *testing.T) {
	// fakes 是默认全部健康的测试替身集合。
	fakes := newReadinessFakes()
	// cases 是「缺失端口名称、装配函数」组合；aiConnectivity 与 drafter 只服务显式动作端点，允许为 nil，不在拒绝范围内。
	cases := []struct {
		// name 是子测试名称，对应被置空的必需端口。
		name string
		// build 用置空后的端口集合装配用例。
		build func() (*Service, error)
	}{
		{name: "账号事实端口缺失", build: func() (*Service, error) {
			return NewService(nil, fakes.aiConfig, fakes.aiConnectivity, fakes.budget, fakes.notifications, fakes.replies, fakes.draftContext, fakes.drafter)
		}},
		{name: "AI 配置端口缺失", build: func() (*Service, error) {
			return NewService(fakes.accounts, nil, fakes.aiConnectivity, fakes.budget, fakes.notifications, fakes.replies, fakes.draftContext, fakes.drafter)
		}},
		{name: "预算与用量端口缺失", build: func() (*Service, error) {
			return NewService(fakes.accounts, fakes.aiConfig, fakes.aiConnectivity, nil, fakes.notifications, fakes.replies, fakes.draftContext, fakes.drafter)
		}},
		{name: "通知渠道端口缺失", build: func() (*Service, error) {
			return NewService(fakes.accounts, fakes.aiConfig, fakes.aiConnectivity, fakes.budget, nil, fakes.replies, fakes.draftContext, fakes.drafter)
		}},
		{name: "话术现状端口缺失", build: func() (*Service, error) {
			return NewService(fakes.accounts, fakes.aiConfig, fakes.aiConnectivity, fakes.budget, fakes.notifications, nil, fakes.draftContext, fakes.drafter)
		}},
		{name: "草拟上下文端口缺失", build: func() (*Service, error) {
			return NewService(fakes.accounts, fakes.aiConfig, fakes.aiConnectivity, fakes.budget, fakes.notifications, fakes.replies, nil, fakes.drafter)
		}},
	}
	// testCase 是当前遍历的缺失端口组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// service、buildErr 保存装配结果与装配失败原因。
			service, buildErr := testCase.build()
			if !errors.Is(buildErr, ErrUnavailable) || service != nil {
				t.Fatalf("service=%v err=%v", service, buildErr)
			}
		})
	}
	// optionalService、optionalErr 保存两个可选端口都置空时的装配结果；此时快照仍可用，只有显式动作端点不可用。
	optionalService, optionalErr := NewService(fakes.accounts, fakes.aiConfig, nil, fakes.budget, fakes.notifications, fakes.replies, fakes.draftContext, nil)
	if optionalErr != nil || optionalService == nil {
		t.Fatalf("可选端口置空不应导致装配失败: service=%v err=%v", optionalService, optionalErr)
	}
}

// TestSnapshotRejectsInvalidUser 验证用户标识无效时快照直接拒绝，且不读取任何端口、不触发任何深度检测。
func TestSnapshotRejectsInvalidUser(t *testing.T) {
	// fakes 是默认全部健康的测试替身集合。
	fakes := newReadinessFakes()
	// service、buildErr 保存装配结果与装配失败原因。
	service, buildErr := newReadinessService(fakes)
	if buildErr != nil {
		t.Fatalf("装配自检用例失败: %v", buildErr)
	}
	// userIDs 是覆盖零与负数的无效用户标识。
	userIDs := []int64{0, -1}
	// userID 是当前验证的无效用户标识。
	for _, userID := range userIDs {
		// snapshot、snapshotErr 保存快照读取结果与失败原因。
		snapshot, snapshotErr := service.Snapshot(context.Background(), userID)
		if !errors.Is(snapshotErr, ErrInvalidRequest) || len(snapshot.Checks) != 0 {
			t.Fatalf("userID=%d snapshot=%+v err=%v", userID, snapshot, snapshotErr)
		}
	}
	if fakes.accounts.calls != 0 || fakes.aiConnectivity.textCalls != 0 || fakes.aiConnectivity.visionCalls != 0 || fakes.notifications.sendCalls != 0 {
		t.Fatalf("参数无效时不得读取端口或触发深度检测")
	}
}

// TestSnapshotRejectsUnassembledService 验证未装配或半装配的用例拒绝读取快照，不触碰任何端口。
func TestSnapshotRejectsUnassembledService(t *testing.T) {
	// fakes 是默认全部健康的测试替身集合。
	fakes := newReadinessFakes()
	// cases 是「名称、待测用例实例」组合，覆盖空指针、零值与缺少单个必需端口三种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// service 是待测用例实例。
		service *Service
	}{
		{name: "空指针用例", service: nil},
		{name: "零值用例", service: &Service{}},
		{name: "缺少话术端口", service: &Service{accounts: fakes.accounts, aiConfig: fakes.aiConfig, budget: fakes.budget, notifications: fakes.notifications}},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// snapshot、snapshotErr 保存快照读取结果与失败原因。
			snapshot, snapshotErr := testCase.service.Snapshot(context.Background(), readinessTestUserID)
			if !errors.Is(snapshotErr, ErrUnavailable) || len(snapshot.Checks) != 0 {
				t.Fatalf("snapshot=%+v err=%v", snapshot, snapshotErr)
			}
		})
	}
	if fakes.accounts.calls != 0 {
		t.Fatalf("未装配时不得读取任何端口")
	}
}

// TestSnapshotFailsWholeOnForbidden 验证任一端口报告权限拒绝时整次快照失败，而不是把权限问题写成单项失败。
func TestSnapshotFailsWholeOnForbidden(t *testing.T) {
	// cases 是「名称、把某个端口置为权限拒绝的装配函数」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// mutate 把对应端口的读取结果置为权限拒绝。
		mutate func(*readinessFakes)
	}{
		{name: "账号事实权限拒绝", mutate: func(fakes *readinessFakes) { fakes.accounts.err = ErrForbidden }},
		{name: "AI 配置权限拒绝", mutate: func(fakes *readinessFakes) { fakes.aiConfig.err = ErrForbidden }},
		{name: "预算护栏权限拒绝", mutate: func(fakes *readinessFakes) { fakes.budget.budgetsErr = ErrForbidden }},
		{name: "用量聚合权限拒绝", mutate: func(fakes *readinessFakes) { fakes.budget.usageErr = ErrForbidden }},
		{name: "通知渠道权限拒绝", mutate: func(fakes *readinessFakes) { fakes.notifications.listErr = ErrForbidden }},
		{name: "话术现状权限拒绝", mutate: func(fakes *readinessFakes) { fakes.replies.factErr = ErrForbidden }},
		{name: "发货模板权限拒绝", mutate: func(fakes *readinessFakes) { fakes.replies.templateErr = ErrForbidden }},
		{name: "品类预填权限拒绝", mutate: func(fakes *readinessFakes) { fakes.replies.categoriesErr = ErrForbidden }},
	}
	// testCase 是当前遍历的权限拒绝组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fakes 是当前组合专用的测试替身集合。
			fakes := newReadinessFakes()
			testCase.mutate(fakes)
			// service、buildErr 保存装配结果与装配失败原因。
			service, buildErr := newReadinessService(fakes)
			if buildErr != nil {
				t.Fatalf("装配自检用例失败: %v", buildErr)
			}
			// snapshot、snapshotErr 保存快照读取结果与失败原因。
			snapshot, snapshotErr := service.Snapshot(context.Background(), readinessTestUserID)
			if !errors.Is(snapshotErr, ErrForbidden) || len(snapshot.Checks) != 0 {
				t.Fatalf("snapshot=%+v err=%v", snapshot, snapshotErr)
			}
		})
	}
}

// TestSnapshotReturnsFixedSeventeenChecks 验证快照恒返回固定顺序的十七项结论，且耗 token 与有外部副作用的项恒为 not_run。
func TestSnapshotReturnsFixedSeventeenChecks(t *testing.T) {
	// fakes 是默认全部健康的测试替身集合。
	fakes := newReadinessFakes()
	// service、buildErr 保存装配结果与装配失败原因。
	service, buildErr := newReadinessService(fakes)
	if buildErr != nil {
		t.Fatalf("装配自检用例失败: %v", buildErr)
	}
	// snapshot、snapshotErr 保存快照读取结果与失败原因。
	snapshot, snapshotErr := service.Snapshot(context.Background(), readinessTestUserID)
	if snapshotErr != nil {
		t.Fatalf("读取快照失败: %v", snapshotErr)
	}
	if len(snapshot.Checks) != len(expectedCheckOrder) {
		t.Fatalf("检查项数量=%d want=%d", len(snapshot.Checks), len(expectedCheckOrder))
	}
	// index、expectedKey 分别是当前比对的检查项下标与期望标识。
	for index, expectedKey := range expectedCheckOrder {
		if snapshot.Checks[index].Key != expectedKey {
			t.Fatalf("第 %d 项标识=%s want=%s", index, snapshot.Checks[index].Key, expectedKey)
		}
	}
	// notRunKeys 是快照里必须恒为 not_run 的三项：它们要么消耗 AI token，要么会真实发出通知。
	notRunKeys := []string{CheckAITextConnectivity, CheckAIVisionConnectivity, CheckNotificationChannelTest}
	// notRunKey 是当前验证的 not_run 检查项标识。
	for _, notRunKey := range notRunKeys {
		// item、found 保存命中的结论与是否命中。
		item, found := findCheck(snapshot.Checks, notRunKey)
		if !found || item.Status != StatusNotRun {
			t.Fatalf("检查项 %s 状态=%s want=%s", notRunKey, item.Status, StatusNotRun)
		}
	}
	if fakes.aiConnectivity.textCalls != 0 || fakes.aiConnectivity.visionCalls != 0 || fakes.notifications.sendCalls != 0 {
		t.Fatalf("读取快照不得消耗 AI token 或真实发送通知")
	}
	if snapshot.GeneratedAtUnix <= 0 {
		t.Fatalf("快照生成时间=%d 应为正数", snapshot.GeneratedAtUnix)
	}
}

// TestSnapshotCountsAndReadiness 验证计数只按状态统计，阻塞判定只看 blocking 且 fail 的项。
func TestSnapshotCountsAndReadiness(t *testing.T) {
	// fakes 是默认全部健康的测试替身集合。
	fakes := newReadinessFakes()
	// service、buildErr 保存装配结果与装配失败原因。
	service, buildErr := newReadinessService(fakes)
	if buildErr != nil {
		t.Fatalf("装配自检用例失败: %v", buildErr)
	}
	// healthy、healthyErr 保存默认健康状态下的快照与读取结果。
	healthy, healthyErr := service.Snapshot(context.Background(), readinessTestUserID)
	if healthyErr != nil {
		t.Fatalf("读取快照失败: %v", healthyErr)
	}
	if !healthy.Ready || healthy.BlockingCount != 0 || healthy.WarningCount != 0 || healthy.NotRunCount != 3 {
		t.Fatalf("健康快照计数不符: ready=%v blocking=%d warn=%d notRun=%d", healthy.Ready, healthy.BlockingCount, healthy.WarningCount, healthy.NotRunCount)
	}
	// blockedFakes 是把发货模板清空的替身集合；该项 blocking 且 fail，必须让快照变为未就绪。
	blockedFakes := newReadinessFakes()
	blockedFakes.replies.templateCount = 0
	// blockedService、blockedBuildErr 保存阻塞场景的装配结果与装配失败原因。
	blockedService, blockedBuildErr := newReadinessService(blockedFakes)
	if blockedBuildErr != nil {
		t.Fatalf("装配自检用例失败: %v", blockedBuildErr)
	}
	// blocked、blockedErr 保存阻塞场景下的快照与读取结果。
	blocked, blockedErr := blockedService.Snapshot(context.Background(), readinessTestUserID)
	if blockedErr != nil {
		t.Fatalf("读取快照失败: %v", blockedErr)
	}
	if blocked.Ready || blocked.BlockingCount != 1 || blocked.NotRunCount != 3 {
		t.Fatalf("阻塞快照计数不符: ready=%v blocking=%d notRun=%d", blocked.Ready, blocked.BlockingCount, blocked.NotRunCount)
	}
	// warnedFakes 是把视觉模型置为未配置的替身集合；该项非 blocking 且 warn，不得计入阻塞数。
	warnedFakes := newReadinessFakes()
	warnedFakes.aiConfig.fact.VisionModelConfigured = false
	// warnedService、warnedBuildErr 保存隐患场景的装配结果与装配失败原因。
	warnedService, warnedBuildErr := newReadinessService(warnedFakes)
	if warnedBuildErr != nil {
		t.Fatalf("装配自检用例失败: %v", warnedBuildErr)
	}
	// warned、warnedErr 保存隐患场景下的快照与读取结果。
	warned, warnedErr := warnedService.Snapshot(context.Background(), readinessTestUserID)
	if warnedErr != nil {
		t.Fatalf("读取快照失败: %v", warnedErr)
	}
	if !warned.Ready || warned.WarningCount != 1 || warned.BlockingCount != 0 {
		t.Fatalf("隐患快照计数不符: ready=%v warn=%d blocking=%d", warned.Ready, warned.WarningCount, warned.BlockingCount)
	}
	// nonBlockingFailFakes 是把预算护栏读取置为普通失败的替身集合；该项非 blocking，失败也不得阻塞开卖。
	nonBlockingFailFakes := newReadinessFakes()
	nonBlockingFailFakes.budget.budgetsErr = errReadinessPortFailure
	// nonBlockingService、nonBlockingBuildErr 保存非阻塞失败场景的装配结果与装配失败原因。
	nonBlockingService, nonBlockingBuildErr := newReadinessService(nonBlockingFailFakes)
	if nonBlockingBuildErr != nil {
		t.Fatalf("装配自检用例失败: %v", nonBlockingBuildErr)
	}
	// nonBlocking、nonBlockingErr 保存非阻塞失败场景下的快照与读取结果。
	nonBlocking, nonBlockingErr := nonBlockingService.Snapshot(context.Background(), readinessTestUserID)
	if nonBlockingErr != nil {
		t.Fatalf("读取快照失败: %v", nonBlockingErr)
	}
	if !nonBlocking.Ready || nonBlocking.BlockingCount != 0 {
		t.Fatalf("非阻塞项失败不得阻塞开卖: ready=%v blocking=%d", nonBlocking.Ready, nonBlocking.BlockingCount)
	}
}

// TestSnapshotKeepsPerItemFailure 验证单个端口读取失败只写进依赖它的检查项，不把整次快照翻成错误。
func TestSnapshotKeepsPerItemFailure(t *testing.T) {
	// fakes 是把预算护栏读取置为普通失败的替身集合；权限拒绝以外的失败不得让整次请求失败。
	fakes := newReadinessFakes()
	fakes.budget.budgetsErr = errReadinessPortFailure
	// service、buildErr 保存装配结果与装配失败原因。
	service, buildErr := newReadinessService(fakes)
	if buildErr != nil {
		t.Fatalf("装配自检用例失败: %v", buildErr)
	}
	// snapshot、snapshotErr 保存快照读取结果与失败原因。
	snapshot, snapshotErr := service.Snapshot(context.Background(), readinessTestUserID)
	if snapshotErr != nil {
		t.Fatalf("单项读取失败不得让整次快照失败: %v", snapshotErr)
	}
	if len(snapshot.Checks) != len(expectedCheckOrder) {
		t.Fatalf("单项失败不得丢掉其它结论: got=%d want=%d", len(snapshot.Checks), len(expectedCheckOrder))
	}
	// failed、found 保存预算护栏结论与是否命中。
	failed, found := findCheck(snapshot.Checks, CheckAIBudgetGuardrail)
	if !found || failed.Status != StatusFail || failed.Detail != readFailureDetail("AI 预算护栏") {
		t.Fatalf("预算护栏结论=%+v", failed)
	}
	if strings.Contains(failed.Detail, errReadinessPortFailure.Error()) {
		t.Fatalf("结论不得回显端口原始报错: %s", failed.Detail)
	}
	// usage、usageFound 保存用量结论与是否命中；它读取的是独立端口，不应受护栏读取失败影响。
	usage, usageFound := findCheck(snapshot.Checks, CheckAIUsageRecent)
	if !usageFound || usage.Status != StatusPass {
		t.Fatalf("用量结论=%+v", usage)
	}
}

// TestSnapshotCategorySuggestions 验证主营品类预填建议的归一：读取失败或为空返回空切片，条目去空白、跳空并受上限约束。
func TestSnapshotCategorySuggestions(t *testing.T) {
	// overflow 是超过预填上限的原始品类文本；期望结果只保留前 maxCategorySuggestions 条。
	overflow := overflowCategories()
	// cases 是「名称、品类读取错误、原始品类切片、期望结果」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// categoriesErr 是品类预填读取预设的失败原因。
		categoriesErr error
		// categories 是端口返回的原始品类文本切片。
		categories []string
		// want 是归一后应得到的品类预填建议。
		want []string
	}{
		{name: "读取失败返回空切片", categoriesErr: errReadinessPortFailure, categories: []string{"数码配件"}, want: []string{}},
		{name: "无品类返回空切片", categories: nil, want: []string{}},
		{name: "去空白并跳过空串", categories: []string{"  数码配件  ", "", "   ", "女装"}, want: []string{"数码配件", "女装"}},
		{name: "超过上限被截断", categories: overflow, want: overflow[:maxCategorySuggestions]},
	}
	// testCase 是当前遍历的品类预填组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fakes 是当前组合专用的测试替身集合。
			fakes := newReadinessFakes()
			fakes.replies.categories = testCase.categories
			fakes.replies.categoriesErr = testCase.categoriesErr
			// service、buildErr 保存装配结果与装配失败原因。
			service, buildErr := newReadinessService(fakes)
			if buildErr != nil {
				t.Fatalf("装配自检用例失败: %v", buildErr)
			}
			// snapshot、snapshotErr 保存快照读取结果与失败原因。
			snapshot, snapshotErr := service.Snapshot(context.Background(), readinessTestUserID)
			if snapshotErr != nil {
				t.Fatalf("读取快照失败: %v", snapshotErr)
			}
			if snapshot.CategorySuggestions == nil {
				t.Fatal("品类预填建议必须是非 nil 切片，避免序列化为 null")
			}
			if len(snapshot.CategorySuggestions) != len(testCase.want) {
				t.Fatalf("预填条数=%d want=%d", len(snapshot.CategorySuggestions), len(testCase.want))
			}
			// index 是当前比对的预填条目下标。
			for index := range testCase.want {
				if snapshot.CategorySuggestions[index] != testCase.want[index] {
					t.Fatalf("第 %d 条=%q want=%q", index, snapshot.CategorySuggestions[index], testCase.want[index])
				}
			}
		})
	}
}

// TestTallyCookieScheduleBranches 验证 Cookie 续期计划健康信号的五条判定分支与阈值边界。
func TestTallyCookieScheduleBranches(t *testing.T) {
	// nowUnix 是判定基准时刻；到期窗口与过期判定都以它为基准。
	nowUnix := int64(1700000000)
	// cases 是「名称、账号事实、期望计数」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// account 是待判定的单个账号事实。
		account AccountFact
		// want 是累加后应得到的健康信号计数。
		want cookieHealthTally
	}{
		{name: "缺少续期计划记录", account: AccountFact{SchedulePresent: false}, want: cookieHealthTally{missing: 1}},
		{name: "续期计划已停用", account: AccountFact{SchedulePresent: true, ScheduleDisabled: true}, want: cookieHealthTally{broken: 1}},
		{name: "连续失败达到熔断阈值", account: AccountFact{SchedulePresent: true, ConsecutiveFailures: cookieFailureFailThreshold}, want: cookieHealthTally{broken: 1}},
		{name: "Cookie 已过期", account: AccountFact{SchedulePresent: true, ExpireAtUnix: nowUnix}, want: cookieHealthTally{broken: 1}},
		{name: "七天内到期且出现过失败", account: AccountFact{SchedulePresent: true, ConsecutiveFailures: 1, ExpireAtUnix: nowUnix + cookieExpiringWindowSeconds}, want: cookieHealthTally{expiring: 1, failing: 1}},
		{name: "健康且未临近到期", account: AccountFact{SchedulePresent: true, ExpireAtUnix: nowUnix + cookieExpiringWindowSeconds + 1}, want: cookieHealthTally{}},
		{name: "到期时间未知视为健康", account: AccountFact{SchedulePresent: true}, want: cookieHealthTally{}},
	}
	// testCase 是当前遍历的判定组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// got 是累加后的健康信号计数。
			got := tallyCookieSchedule(testCase.account, nowUnix, cookieHealthTally{})
			if got != testCase.want {
				t.Fatalf("计数=%+v want=%+v", got, testCase.want)
			}
		})
	}
}

// TestEnabledAccountsFiltersDisabled 验证停用账号不参与门禁开关与续期计划核查。
func TestEnabledAccountsFiltersDisabled(t *testing.T) {
	// bundle 是含两个启用账号与一个停用账号的事实包。
	bundle := factBundle{accounts: []AccountFact{
		{CookieID: "a", Enabled: true},
		{CookieID: "b", Enabled: false},
		{CookieID: "c", Enabled: true},
	}}
	// enabled 是筛选出的启用账号事实。
	enabled := enabledAccounts(bundle)
	if len(enabled) != 2 || enabled[0].CookieID != "a" || enabled[1].CookieID != "c" {
		t.Fatalf("启用账号筛选结果=%+v", enabled)
	}
	// empty 是没有任何账号的事实包；筛选结果必须是非 nil 空切片。
	empty := enabledAccounts(factBundle{})
	if empty == nil || len(empty) != 0 {
		t.Fatalf("无账号时筛选结果=%+v", empty)
	}
}

// TestRunChecksRejectsEmptyAndUnknownKeys 验证空动作键与未知动作键一律被拒，且不执行任何深度检测。
func TestRunChecksRejectsEmptyAndUnknownKeys(t *testing.T) {
	// fakes 是默认全部健康的测试替身集合。
	fakes := newReadinessFakes()
	// service、buildErr 保存装配结果与装配失败原因。
	service, buildErr := newReadinessService(fakes)
	if buildErr != nil {
		t.Fatalf("装配自检用例失败: %v", buildErr)
	}
	// emptyResult、emptyErr 保存空动作键的拒绝结果与失败原因。
	emptyResult, emptyErr := service.RunChecks(context.Background(), readinessTestUserID, nil)
	if !errors.Is(emptyErr, ErrInvalidRequest) || len(emptyResult.Checks) != 0 {
		t.Fatalf("空动作键必须被拒: result=%+v err=%v", emptyResult, emptyErr)
	}
	// unknownKeys 是覆盖空串、检查项标识、未知字符串与「合法键夹带未知键」的非法动作键集合；检查项标识不是动作键，必须同样被拒。
	unknownKeys := [][]string{
		{""},
		{CheckAccountPresent},
		{CheckAITextConnectivity},
		{"unknown_action"},
		{ActionAITextPing, "unknown_action"},
	}
	// keys 是当前验证的非法动作键切片。
	for _, keys := range unknownKeys {
		// result、runErr 保存拒绝结果与失败原因。
		result, runErr := service.RunChecks(context.Background(), readinessTestUserID, keys)
		if !errors.Is(runErr, ErrUnknownCheckKey) || len(result.Checks) != 0 {
			t.Fatalf("未知动作键 %v 必须被拒: result=%+v err=%v", keys, result, runErr)
		}
	}
	// invalidUserResult、invalidUserErr 保存无效用户标识的拒绝结果与失败原因。
	invalidUserResult, invalidUserErr := service.RunChecks(context.Background(), 0, []string{ActionAITextPing})
	if !errors.Is(invalidUserErr, ErrInvalidRequest) || len(invalidUserResult.Checks) != 0 {
		t.Fatalf("无效用户标识必须被拒: result=%+v err=%v", invalidUserResult, invalidUserErr)
	}
	if fakes.aiConnectivity.textCalls != 0 || fakes.aiConnectivity.visionCalls != 0 || fakes.notifications.sendCalls != 0 {
		t.Fatalf("校验失败时不得执行任何深度检测")
	}
}

// TestRunChecksDeduplicatesPreservingOrder 验证重复动作键只执行一次，且结论顺序与首次出现顺序一致。
func TestRunChecksDeduplicatesPreservingOrder(t *testing.T) {
	// fakes 是默认全部健康的测试替身集合。
	fakes := newReadinessFakes()
	// service、buildErr 保存装配结果与装配失败原因。
	service, buildErr := newReadinessService(fakes)
	if buildErr != nil {
		t.Fatalf("装配自检用例失败: %v", buildErr)
	}
	// keys 是含重复项的动作键切片；视觉检测出现两次，文本检测夹在中间。
	keys := []string{ActionAIVisionPing, ActionAITextPing, ActionAIVisionPing}
	// result、runErr 保存执行结果与失败原因。
	result, runErr := service.RunChecks(context.Background(), readinessTestUserID, keys)
	if runErr != nil {
		t.Fatalf("执行深度检测失败: %v", runErr)
	}
	if len(result.Checks) != 2 || result.Checks[0].Key != CheckAIVisionConnectivity || result.Checks[1].Key != CheckAITextConnectivity {
		t.Fatalf("去重后结论顺序不符: %+v", result.Checks)
	}
	if fakes.aiConnectivity.visionCalls != 1 || fakes.aiConnectivity.textCalls != 1 {
		t.Fatalf("重复动作键不得重复执行: vision=%d text=%d", fakes.aiConnectivity.visionCalls, fakes.aiConnectivity.textCalls)
	}
	if result.RanAtUnix <= 0 {
		t.Fatalf("执行时间戳=%d 应为正数", result.RanAtUnix)
	}
}

// TestRunChecksKeepsPerItemFailure 验证单项深度检测失败只写进该项结论，已跑出的其它结果必须保留。
func TestRunChecksKeepsPerItemFailure(t *testing.T) {
	// fakes 是把文本模型检测置为普通失败、把通知发送置为权限拒绝的替身集合。
	fakes := newReadinessFakes()
	fakes.aiConnectivity.textErr = errReadinessPortFailure
	fakes.notifications.sendErr = ErrForbidden
	// service、buildErr 保存装配结果与装配失败原因。
	service, buildErr := newReadinessService(fakes)
	if buildErr != nil {
		t.Fatalf("装配自检用例失败: %v", buildErr)
	}
	// keys 是按文本、视觉、通知顺序排列的动作键。
	keys := []string{ActionAITextPing, ActionAIVisionPing, ActionNotificationChannelSendTest}
	// result、runErr 保存执行结果与失败原因。
	result, runErr := service.RunChecks(context.Background(), readinessTestUserID, keys)
	if runErr != nil {
		t.Fatalf("单项失败不得让整次执行失败: %v", runErr)
	}
	if len(result.Checks) != 3 {
		t.Fatalf("结论数量=%d want=3", len(result.Checks))
	}
	// textItem、visionItem、notifyItem 分别是三个动作键对应的结论。
	textItem, visionItem, notifyItem := result.Checks[0], result.Checks[1], result.Checks[2]
	if textItem.Status != StatusFail || textItem.Detail != "深度检测未通过，请检查该项对应的服务配置后重试" {
		t.Fatalf("文本检测结论=%+v", textItem)
	}
	if strings.Contains(textItem.Detail, errReadinessPortFailure.Error()) {
		t.Fatalf("结论不得回显上游原始报错: %s", textItem.Detail)
	}
	if visionItem.Status != StatusPass {
		t.Fatalf("视觉检测结论=%+v", visionItem)
	}
	if notifyItem.Status != StatusFail || notifyItem.Detail != "当前用户无权执行该深度检测" {
		t.Fatalf("通知检测结论=%+v", notifyItem)
	}
}

// TestRunChecksRejectsUnassembledPorts 验证深度检测端口未装配时显式动作端点不可用，且不执行任何检测。
func TestRunChecksRejectsUnassembledPorts(t *testing.T) {
	// fakes 是默认全部健康的测试替身集合。
	fakes := newReadinessFakes()
	// cases 是「名称、待测用例实例」组合，覆盖空指针、零值与缺少单个深度检测端口三种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// service 是待测用例实例。
		service *Service
	}{
		{name: "空指针用例", service: nil},
		{name: "零值用例", service: &Service{}},
		{name: "缺少 AI 连通性端口", service: &Service{notifications: fakes.notifications}},
		{name: "缺少通知渠道端口", service: &Service{aiConnectivity: fakes.aiConnectivity}},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// result、runErr 保存执行结果与失败原因。
			result, runErr := testCase.service.RunChecks(context.Background(), readinessTestUserID, []string{ActionAITextPing})
			if !errors.Is(runErr, ErrUnavailable) || len(result.Checks) != 0 {
				t.Fatalf("result=%+v err=%v", result, runErr)
			}
		})
	}
	if fakes.aiConnectivity.textCalls != 0 || fakes.notifications.sendCalls != 0 {
		t.Fatalf("未装配时不得执行任何深度检测")
	}
}

// TestRunActionCoversEveryActionIdentity 验证三个已登记动作键与未登记动作键各自返回稳定的检查项属性。
func TestRunActionCoversEveryActionIdentity(t *testing.T) {
	// fakes 是默认全部健康的测试替身集合。
	fakes := newReadinessFakes()
	// service、buildErr 保存装配结果与装配失败原因。
	service, buildErr := newReadinessService(fakes)
	if buildErr != nil {
		t.Fatalf("装配自检用例失败: %v", buildErr)
	}
	// unregisteredAction 是不属于三个已登记动作键的测试用标识。
	unregisteredAction := "unknown_action"
	// cases 是「名称、动作键、期望检查项标识、期望分组、期望阻塞属性」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// action 是待执行的动作键。
		action string
		// wantKey 是期望的检查项稳定标识。
		wantKey string
		// wantGroup 是期望的分组名称。
		wantGroup string
		// wantBlocking 是期望的阻塞属性。
		wantBlocking bool
	}{
		{name: "文本模型深度检测", action: ActionAITextPing, wantKey: CheckAITextConnectivity, wantGroup: GroupAI, wantBlocking: true},
		{name: "视觉模型深度检测", action: ActionAIVisionPing, wantKey: CheckAIVisionConnectivity, wantGroup: GroupAI, wantBlocking: false},
		{name: "通知渠道测试发送", action: ActionNotificationChannelSendTest, wantKey: CheckNotificationChannelTest, wantGroup: GroupNotification, wantBlocking: false},
		{name: "未登记动作键", action: unregisteredAction, wantKey: "unknown", wantGroup: GroupAI, wantBlocking: false},
	}
	// testCase 是当前遍历的动作键组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// item 是本次动作对应的检查项结论。
			item := service.runAction(context.Background(), readinessTestUserID, testCase.action)
			if item.Key != testCase.wantKey || item.Group != testCase.wantGroup || item.Blocking != testCase.wantBlocking {
				t.Fatalf("结论=%+v", item)
			}
			if testCase.action != unregisteredAction && item.ActionKey != testCase.action {
				t.Fatalf("已登记动作键必须回填动作键: %+v", item)
			}
			if testCase.action == unregisteredAction && (item.Status != StatusFail || item.ActionKey != "") {
				t.Fatalf("未登记动作键必须为 fail 且不带动作键: %+v", item)
			}
		})
	}
	if fakes.aiConnectivity.textCalls != 1 || fakes.aiConnectivity.visionCalls != 1 || fakes.notifications.sendCalls != 1 {
		t.Fatalf("三个已登记动作键必须各执行一次")
	}
}

// TestIsKnownActionKey 验证动作键白名单只接受三个已登记值，检查项标识一律不算动作键。
func TestIsKnownActionKey(t *testing.T) {
	// registered 是三个已登记动作键。
	registered := []string{ActionAITextPing, ActionAIVisionPing, ActionNotificationChannelSendTest}
	// key 是当前验证的已登记动作键。
	for _, key := range registered {
		if !isKnownActionKey(key) {
			t.Fatalf("动作键 %s 必须被接受", key)
		}
	}
	// rejected 是必须被拒绝的字符串：空串、未知动作键与全部检查项标识。
	rejected := append([]string{"", "ai_text", "unknown_action"}, expectedCheckOrder...)
	// key 是当前验证的非法字符串。
	for _, key := range rejected {
		if isKnownActionKey(key) {
			t.Fatalf("字符串 %q 不得被当作动作键", key)
		}
	}
}
