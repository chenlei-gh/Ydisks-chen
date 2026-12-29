package readiness

import "context"

// AccountFact 描述单个账号的自检事实。
// 本结构刻意不携带 Cookie、Token、密码、加密元数据与任何渠道配置，只保留自检判定所需的非敏感布尔与计数。
type AccountFact struct {
	// CookieID 是账号稳定标识，仅用于展示与归属定位，不参与任何平台请求。
	CookieID string
	// Enabled 表示账号当前是否允许运行。
	Enabled bool
	// AutoConfirm 表示是否开启自动发货总开关（付款后自动发卡密或发货模板）。
	AutoConfirm bool
	// AutoConsign 表示自动发货后是否自动转已发货。
	AutoConsign bool
	// AutoBargain 表示砍价“待刀成”阶段是否自动调用免拼接口。
	AutoBargain bool
	// AutoRateEnabled 表示是否启用自动评价计划。
	AutoRateEnabled bool
	// AutoPolishEnabled 表示是否启用商品擦亮计划。
	AutoPolishEnabled bool
	// SchedulePresent 表示该账号是否存在 Cookie 续期计划记录；缺失记录本身即是一种不健康信号。
	SchedulePresent bool
	// ScheduleDisabled 表示续期计划是否已被停用。
	ScheduleDisabled bool
	// ConsecutiveFailures 是续期计划记录的连续失败次数。
	ConsecutiveFailures int
	// ExpireAtUnix 是续期计划记录的 Cookie 到期时间（Unix 秒）；零表示计划未给出到期时间。
	ExpireAtUnix int64
}

// AccountFactsPort 读取账号级自检事实。
// 实现方只能读取非敏感摘要、启用状态、续期计划与账号任务设置，严禁读取或返回 Cookie 明文与加密元数据。
type AccountFactsPort interface {
	// ListAccountFacts 返回指定用户名下全部账号的自检事实；没有任何账号时返回空切片而不是错误。
	ListAccountFacts(ctx context.Context, userID int64) ([]AccountFact, error)
}

// AIConfigFact 描述 AI 连接配置是否已配置。
// 本结构只承载是否结论，绝不返回 API 地址、模型名与 API 密钥明文。
type AIConfigFact struct {
	// TextEndpointConfigured 表示 AI 服务地址是否已配置。
	TextEndpointConfigured bool
	// TextModelConfigured 表示文本模型名称是否已配置。
	TextModelConfigured bool
	// TextKeyConfigured 表示 AI API 密钥是否已配置；只读取已配置标记，不读取密钥本身。
	TextKeyConfigured bool
	// VisionModelConfigured 表示视觉模型名称是否已配置；视觉模型没有独立连通性入口，因此快照只核查是否已配置。
	VisionModelConfigured bool
}

// AIConfigFactsPort 读取 AI 配置是否已配置；该端口零 token、零出站请求。
type AIConfigFactsPort interface {
	// AIConfigFacts 返回当前生效的 AI 配置是否结论；userID 无效时必须返回错误而不是回退到其它用户配置。
	AIConfigFacts(ctx context.Context, userID int64) (AIConfigFact, error)
}

// AIConnectivityPort 执行 AI 连通性深度检测；每次调用都会真实消耗 token，因此只能由显式动作触发。
type AIConnectivityPort interface {
	// PingText 发送一次最小对话验证文本模型可用性；失败时返回的错误文本不得包含上游原始报错与任何凭证。
	PingText(ctx context.Context, userID int64) error
	// PingVision 发送一次最小对话验证视觉模型可用性；失败时返回的错误文本不得包含上游原始报错与任何凭证。
	PingVision(ctx context.Context, userID int64) error
}

// AIBudgetFact 描述单个账号的 AI 预算护栏配置。
// 四个上限字段与既有账号级预算熔断口径一致：全部不大于零表示该账号不受限。
type AIBudgetFact struct {
	// CookieID 是护栏所属账号标识。
	CookieID string
	// MaxCallsPerChat 是单个会话允许的累计模型调用次数上限；不大于零表示不限制。
	MaxCallsPerChat int
	// MaxCallsPerMessage 是单条买家消息允许的累计模型调用次数上限；不大于零表示不限制。
	MaxCallsPerMessage int
	// MaxDurationMSPerChat 是单个会话允许的累计模型请求耗时上限（毫秒）；不大于零表示不限制。
	MaxDurationMSPerChat int64
	// MaxDurationMSPerMessage 是单条买家消息允许的累计模型请求耗时上限（毫秒）；不大于零表示不限制。
	MaxDurationMSPerMessage int64
}

// UsageFact 描述近七日账号级 AI 用量聚合。
// 口径固定为既有账号级 ai_usage_records 的按日聚合；不读取提示词、回复正文与任何凭证。
type UsageFact struct {
	// StartDate 是聚合窗口起始日期（YYYY-MM-DD）。
	StartDate string
	// EndDate 是聚合窗口结束日期（YYYY-MM-DD）。
	EndDate string
	// Calls 是窗口内模型请求总数。
	Calls int64
	// FailedCalls 是窗口内失败请求数。
	FailedCalls int64
	// TotalTokens 是窗口内输入输出 Token 合计。
	TotalTokens int64
}

// BudgetFactsPort 读取 AI 预算护栏与近七日用量；该端口零 token、零出站请求。
type BudgetFactsPort interface {
	// ListBudgetGuardrails 返回该用户名下全部账号的 AI 预算护栏配置；不含 API 密钥与模型名。
	ListBudgetGuardrails(ctx context.Context, userID int64) ([]AIBudgetFact, error)
	// RecentUsage 返回该用户近七日的账号级 AI 用量聚合；窗口由实现方固定为含今日的最近七天。
	RecentUsage(ctx context.Context, userID int64) (UsageFact, error)
}

// ChannelFact 描述一个通知渠道的非敏感摘要。
// 本结构刻意不携带渠道配置 JSON、SMTP 凭证与任何收件地址。
type ChannelFact struct {
	// ID 是渠道稳定标识。
	ID int64
	// Name 是用户可识别的渠道名称。
	Name string
	// Type 是渠道协议类型。
	Type string
	// Enabled 表示渠道是否参与通知投递。
	Enabled bool
}

// NotificationFactsPort 读取通知渠道摘要并执行显式测试发送。
type NotificationFactsPort interface {
	// ListChannelSummaries 返回该用户的非敏感渠道摘要；禁止返回渠道配置与任何凭证。
	ListChannelSummaries(ctx context.Context, userID int64) ([]ChannelFact, error)
	// SendTestNotification 向该用户首个可用渠道真实发送一条固定格式测试通知；该调用会产生真实外部副作用。
	SendTestNotification(ctx context.Context, userID int64) error
}

// ReplyFact 描述店铺话术的配置现状，只承载计数而不返回任何话术正文，避免把既有配置带进自检响应。
type ReplyFact struct {
	// KeywordCount 是该用户名下关键词规则总数。
	KeywordCount int
	// AccountsWithKeyword 是至少配置了一条关键词规则的账号数。
	AccountsWithKeyword int
	// AccountsWithDefaultReply 是至少配置了默认回复正文的账号数。
	AccountsWithDefaultReply int
	// AccountsWithShopRules 是至少配置了店铺规则的账号数。
	AccountsWithShopRules int
}

// ReplyFactsPort 读取店铺话术现状、发货模板数量与主营品类预填建议；该端口零 token、零出站请求。
type ReplyFactsPort interface {
	// ReplyFacts 返回该用户名下关键词、默认回复与店铺规则的配置现状计数。
	ReplyFacts(ctx context.Context, userID int64) (ReplyFact, error)
	// DeliveryTemplateCount 返回该用户未删除的发货模板数量；发货模板是用户级归属而非账号级。
	DeliveryTemplateCount(ctx context.Context, userID int64) (int, error)
	// CategorySuggestions 返回本地聚合出的主营品类预填建议；候选类目来自 AI 归类，只能作预填不得当作事实。
	CategorySuggestions(ctx context.Context, userID int64) ([]string, error)
}

// DraftContextPort 读取草拟所需的账号归属结论与既有配置正文。
type DraftContextPort interface {
	// AccountOwned 判断账号是否属于指定用户；只返回存在性结论，不读取或解密任何凭证。
	AccountOwned(ctx context.Context, userID int64, cookieID string) (bool, error)
	// ExistingDefaultReply 返回该账号当前已配置的默认回复正文；未配置时返回空串与 nil 错误。
	ExistingDefaultReply(ctx context.Context, userID int64, cookieID string) (string, error)
	// ExistingShopRules 返回该账号当前已配置的店铺规则正文；未配置时返回空串与 nil 错误。
	ExistingShopRules(ctx context.Context, userID int64, cookieID string) (string, error)
}

// ShopContentDrafterPort 调用一次模型生成四类店铺话术建议。
// 实现方必须只返回建议，绝不写入任何配置；错误文本不得包含上游原始报错与任何凭证。
type ShopContentDrafterPort interface {
	// DraftShopContent 按主营品类调用一次模型生成关键词、默认回复、发货模板与店铺规则建议。
	DraftShopContent(ctx context.Context, userID int64, category string) (DraftSuggestion, error)
}
