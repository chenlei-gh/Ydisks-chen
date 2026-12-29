package readiness

import (
	"context"
	"errors"
)

// fakeAccountFacts 是账号事实端口的测试替身；它按预设返回事实或错误，并记录调用次数。
type fakeAccountFacts struct {
	// facts 是端口预设返回的账号事实切片。
	facts []AccountFact
	// err 是端口预设返回的错误。
	err error
	// calls 记录端口被调用的次数，用于断言快照只读取一次。
	calls int
}

// ListAccountFacts 返回预设的账号事实或错误，并累加调用次数。
func (f *fakeAccountFacts) ListAccountFacts(_ context.Context, _ int64) ([]AccountFact, error) {
	f.calls++
	return f.facts, f.err
}

// fakeAIConfigFacts 是 AI 配置事实端口的测试替身。
type fakeAIConfigFacts struct {
	// fact 是端口预设返回的配置结论。
	fact AIConfigFact
	// err 是端口预设返回的错误。
	err error
}

// AIConfigFacts 返回预设的配置结论或错误。
func (f *fakeAIConfigFacts) AIConfigFacts(_ context.Context, _ int64) (AIConfigFact, error) {
	return f.fact, f.err
}

// fakeAIConnectivity 是 AI 连通性端口的测试替身；它记录调用次数以断言快照永不触发深度检测。
type fakeAIConnectivity struct {
	// textErr 是文本模型深度检测预设返回的错误。
	textErr error
	// visionErr 是视觉模型深度检测预设返回的错误。
	visionErr error
	// textCalls 记录文本模型深度检测被调用的次数。
	textCalls int
	// visionCalls 记录视觉模型深度检测被调用的次数。
	visionCalls int
}

// PingText 返回预设的文本模型检测错误，并累加调用次数。
func (f *fakeAIConnectivity) PingText(_ context.Context, _ int64) error {
	f.textCalls++
	return f.textErr
}

// PingVision 返回预设的视觉模型检测错误，并累加调用次数。
func (f *fakeAIConnectivity) PingVision(_ context.Context, _ int64) error {
	f.visionCalls++
	return f.visionErr
}

// fakeBudgetFacts 是预算与用量端口的测试替身。
type fakeBudgetFacts struct {
	// budgets 是端口预设返回的护栏事实切片。
	budgets []AIBudgetFact
	// budgetsErr 是护栏读取预设返回的错误。
	budgetsErr error
	// usage 是端口预设返回的用量聚合。
	usage UsageFact
	// usageErr 是用量读取预设返回的错误。
	usageErr error
}

// ListBudgetGuardrails 返回预设的护栏事实或错误。
func (f *fakeBudgetFacts) ListBudgetGuardrails(_ context.Context, _ int64) ([]AIBudgetFact, error) {
	return f.budgets, f.budgetsErr
}

// RecentUsage 返回预设的用量聚合或错误。
func (f *fakeBudgetFacts) RecentUsage(_ context.Context, _ int64) (UsageFact, error) {
	return f.usage, f.usageErr
}

// fakeNotificationFacts 是通知渠道端口的测试替身；它记录发送次数以断言快照永不真实发通知。
type fakeNotificationFacts struct {
	// channels 是端口预设返回的渠道摘要切片。
	channels []ChannelFact
	// listErr 是渠道读取预设返回的错误。
	listErr error
	// sendErr 是测试发送预设返回的错误。
	sendErr error
	// sendCalls 记录测试发送被调用的次数。
	sendCalls int
}

// ListChannelSummaries 返回预设的渠道摘要或错误。
func (f *fakeNotificationFacts) ListChannelSummaries(_ context.Context, _ int64) ([]ChannelFact, error) {
	return f.channels, f.listErr
}

// SendTestNotification 返回预设的发送错误，并累加发送次数。
func (f *fakeNotificationFacts) SendTestNotification(_ context.Context, _ int64) error {
	f.sendCalls++
	return f.sendErr
}

// fakeReplyFacts 是话术现状端口的测试替身。
type fakeReplyFacts struct {
	// fact 是端口预设返回的话术现状计数。
	fact ReplyFact
	// factErr 是话术现状读取预设返回的错误。
	factErr error
	// templateCount 是端口预设返回的发货模板套数。
	templateCount int
	// templateErr 是发货模板读取预设返回的错误。
	templateErr error
	// categories 是端口预设返回的品类预填建议。
	categories []string
	// categoriesErr 是品类预填读取预设返回的错误。
	categoriesErr error
}

// ReplyFacts 返回预设的话术现状计数或错误。
func (f *fakeReplyFacts) ReplyFacts(_ context.Context, _ int64) (ReplyFact, error) {
	return f.fact, f.factErr
}

// DeliveryTemplateCount 返回预设的发货模板套数或错误。
func (f *fakeReplyFacts) DeliveryTemplateCount(_ context.Context, _ int64) (int, error) {
	return f.templateCount, f.templateErr
}

// CategorySuggestions 返回预设的品类预填建议或错误。
func (f *fakeReplyFacts) CategorySuggestions(_ context.Context, _ int64) ([]string, error) {
	return f.categories, f.categoriesErr
}

// fakeDraftContext 是草拟上下文端口的测试替身；它记录归属校验次数以断言零模型调用。
type fakeDraftContext struct {
	// owned 是端口预设返回的账号归属结论。
	owned bool
	// ownedErr 是归属校验预设返回的错误。
	ownedErr error
	// defaultReply 是端口预设返回的既有默认回复正文。
	defaultReply string
	// defaultReplyErr 是既有默认回复读取预设返回的错误。
	defaultReplyErr error
	// shopRules 是端口预设返回的既有店铺规则正文。
	shopRules string
	// shopRulesErr 是既有店铺规则读取预设返回的错误。
	shopRulesErr error
	// ownedCalls 记录归属校验被调用的次数。
	ownedCalls int
}

// AccountOwned 返回预设的归属结论或错误，并累加校验次数。
func (f *fakeDraftContext) AccountOwned(_ context.Context, _ int64, _ string) (bool, error) {
	f.ownedCalls++
	return f.owned, f.ownedErr
}

// ExistingDefaultReply 返回预设的既有默认回复正文或错误。
func (f *fakeDraftContext) ExistingDefaultReply(_ context.Context, _ int64, _ string) (string, error) {
	return f.defaultReply, f.defaultReplyErr
}

// ExistingShopRules 返回预设的既有店铺规则正文或错误。
func (f *fakeDraftContext) ExistingShopRules(_ context.Context, _ int64, _ string) (string, error) {
	return f.shopRules, f.shopRulesErr
}

// fakeShopContentDrafter 是草拟端口的测试替身；它记录调用次数以断言账号不归属时零模型调用。
type fakeShopContentDrafter struct {
	// suggestion 是端口预设返回的原始建议。
	suggestion DraftSuggestion
	// err 是端口预设返回的错误。
	err error
	// calls 记录草拟被调用的次数。
	calls int
	// gotCategory 保存最近一次收到的品类文本，用于断言品类归一。
	gotCategory string
}

// DraftShopContent 返回预设的原始建议或错误，并累加调用次数。
func (f *fakeShopContentDrafter) DraftShopContent(_ context.Context, _ int64, category string) (DraftSuggestion, error) {
	f.calls++
	f.gotCategory = category
	return f.suggestion, f.err
}

// readinessFakes 汇总一次用例装配所需的全部测试替身。
type readinessFakes struct {
	// accounts 是账号事实端口替身。
	accounts *fakeAccountFacts
	// aiConfig 是 AI 配置事实端口替身。
	aiConfig *fakeAIConfigFacts
	// aiConnectivity 是 AI 连通性端口替身。
	aiConnectivity *fakeAIConnectivity
	// budget 是预算与用量端口替身。
	budget *fakeBudgetFacts
	// notifications 是通知渠道端口替身。
	notifications *fakeNotificationFacts
	// replies 是话术现状端口替身。
	replies *fakeReplyFacts
	// draftContext 是草拟上下文端口替身。
	draftContext *fakeDraftContext
	// drafter 是草拟端口替身。
	drafter *fakeShopContentDrafter
}

// newReadinessFakes 构造一组默认全部健康的测试替身；单个用例只需覆盖自己关心的那一项。
// 返回值是已装配好的替身集合。
func newReadinessFakes() *readinessFakes {
	return &readinessFakes{
		accounts: &fakeAccountFacts{facts: []AccountFact{{
			CookieID: "cid", Enabled: true, AutoConfirm: true, AutoConsign: true, AutoBargain: true,
			AutoRateEnabled: true, AutoPolishEnabled: true, SchedulePresent: true,
			ExpireAtUnix: 1 << 40,
		}}},
		aiConfig:       &fakeAIConfigFacts{fact: AIConfigFact{TextEndpointConfigured: true, TextModelConfigured: true, TextKeyConfigured: true, VisionModelConfigured: true}},
		aiConnectivity: &fakeAIConnectivity{},
		budget: &fakeBudgetFacts{
			budgets: []AIBudgetFact{{CookieID: "cid", MaxCallsPerChat: 10}},
			usage:   UsageFact{StartDate: "2026-01-01", EndDate: "2026-01-07", Calls: 10, FailedCalls: 0, TotalTokens: 100},
		},
		notifications: &fakeNotificationFacts{channels: []ChannelFact{{ID: 1, Name: "邮件", Type: "email", Enabled: true}}},
		replies: &fakeReplyFacts{
			fact:          ReplyFact{KeywordCount: 3, AccountsWithKeyword: 1, AccountsWithDefaultReply: 1, AccountsWithShopRules: 1},
			templateCount: 2,
			categories:    []string{"数码配件"},
		},
		draftContext: &fakeDraftContext{owned: true},
		drafter:      &fakeShopContentDrafter{},
	}
}

// newReadinessService 用一组测试替身装配自检用例。
// fakes 是替身集合；返回值是已装配的用例与装配失败原因。
func newReadinessService(fakes *readinessFakes) (*Service, error) {
	return NewService(
		fakes.accounts, fakes.aiConfig, fakes.aiConnectivity, fakes.budget,
		fakes.notifications, fakes.replies, fakes.draftContext, fakes.drafter,
	)
}

// errReadinessPortFailure 是端口读取失败的通用测试错误；它刻意不含任何凭证文本。
var errReadinessPortFailure = errors.New("测试端口读取失败")
