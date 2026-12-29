package readiness

// 检查项状态取值；四个取值与 OpenAPI 契约 ReadinessCheckItem.status 的枚举一一对应，不得新增或改名。
const (
	// StatusPass 表示该项已核查且结论为通过。
	StatusPass = "pass"
	// StatusWarn 表示该项存在隐患但不阻塞开卖。
	StatusWarn = "warn"
	// StatusFail 表示该项结论为不通过；若同时 blocking 为真则阻塞开卖。
	StatusFail = "fail"
	// StatusNotRun 表示该项需要消耗 AI token 或会产生真实外部副作用，快照读取永远不会代为执行，只能由显式动作端点触发。
	StatusNotRun = "not_run"
)

// 检查项分组名称；分组只影响前端展示归类，不参与任何就绪判定。
const (
	// GroupAccount 是账号与 Cookie 健康分组。
	GroupAccount = "账号"
	// GroupAI 是 AI 模型配置与连通性分组。
	GroupAI = "AI"
	// GroupBudget 是 AI 预算护栏与用量分组。
	GroupBudget = "预算"
	// GroupNotification 是通知渠道分组。
	GroupNotification = "通知"
	// GroupAutomation 是自动化门禁开关分组。
	GroupAutomation = "自动化开关"
	// GroupReply 是店铺话术与发货模板分组。
	GroupReply = "话术"
)

// 十七项自检的稳定检查项标识；标识一旦发布不得改名，显式动作端点与前端展示都依赖它。
const (
	// CheckAccountPresent 检查当前用户是否至少绑定了一个闲鱼账号。
	CheckAccountPresent = "account_present"
	// CheckAccountEnabled 检查名下账号是否处于启用状态。
	CheckAccountEnabled = "account_enabled"
	// CheckCookieScheduleHealth 检查 Cookie 续期计划是否健康且未临近过期。
	CheckCookieScheduleHealth = "cookie_schedule_health"
	// CheckAITextConfigured 检查 AI 文本模型连接参数是否已配置。
	CheckAITextConfigured = "ai_text_configured"
	// CheckAITextConnectivity 检查 AI 文本模型是否真实可连通；该项消耗 token，只由显式动作触发。
	CheckAITextConnectivity = "ai_text_connectivity"
	// CheckAIVisionConfigured 检查 AI 视觉模型名称是否已配置；该项零 token。
	CheckAIVisionConfigured = "ai_vision_configured"
	// CheckAIVisionConnectivity 检查 AI 视觉模型是否真实可连通；该项消耗 token，只由显式动作触发。
	CheckAIVisionConnectivity = "ai_vision_connectivity"
	// CheckAIBudgetGuardrail 检查是否至少为一个账号配置了 AI 调用次数或耗时护栏。
	CheckAIBudgetGuardrail = "ai_budget_guardrail"
	// CheckAIUsageRecent 检查近七日账号级 AI 用量与失败率是否处于可接受范围。
	CheckAIUsageRecent = "ai_usage_7d"
	// CheckNotificationChannelConfigured 检查是否至少配置并启用了一个通知渠道。
	CheckNotificationChannelConfigured = "notification_channel_configured"
	// CheckNotificationChannelTest 检查通知渠道是否真实可达；该项会真实发出通知，只由显式动作触发。
	CheckNotificationChannelTest = "notification_channel_test"
	// CheckAutoDeliveryGate 检查自动发货总开关是否已开启。
	CheckAutoDeliveryGate = "auto_delivery_gate"
	// CheckAutoConsignGate 检查自动确认发货开关是否已开启。
	CheckAutoConsignGate = "auto_consign_gate"
	// CheckAutoBargainGate 检查砍价自动免拼开关是否已开启。
	CheckAutoBargainGate = "auto_bargain_gate"
	// CheckAutoMaintenanceGate 检查自动评价与商品擦亮开关是否已开启。
	CheckAutoMaintenanceGate = "auto_maintenance_gate"
	// CheckReplyReadiness 检查关键词、默认回复与店铺规则的配置现状。
	CheckReplyReadiness = "reply_readiness"
	// CheckDeliveryTemplateConfigured 检查当前用户是否至少配置了一套发货模板。
	CheckDeliveryTemplateConfigured = "delivery_template_configured"
)

// 显式深度检测的动作键；POST /api/v1/readiness/checks 的 keys 只接受这三个值，
// 任何其它取值（含非动作项的检查项标识）都按未知动作键处理并整体拒绝，且不执行任何检查。
const (
	// ActionAITextPing 触发一次 AI 文本模型连通性深度检测。
	ActionAITextPing = "ai_text_ping"
	// ActionAIVisionPing 触发一次 AI 视觉模型连通性深度检测。
	ActionAIVisionPing = "ai_vision_ping"
	// ActionNotificationChannelSendTest 触发一次通知渠道真实发送深度检测。
	ActionNotificationChannelSendTest = "notification_channel_send_test"
)

// CheckItem 是一项开卖就绪自检结论。
// Detail 只允许承载固定中文结论，不得包含任何凭证、渠道配置与上游原始报错文本。
type CheckItem struct {
	// Key 是稳定的检查项标识，供前端展示与结果比对使用。
	Key string
	// Title 是可直接展示的中文检查项名称。
	Title string
	// Group 是中文分组名称。
	Group string
	// Status 是检查结论，取值为 pass、warn、fail 或 not_run。
	Status string
	// Detail 是不含凭证与上游原始报错的中文结论说明。
	Detail string
	// ActionKey 是触发该项深度检测的动作键；无需显式动作时为空串。
	ActionKey string
	// Blocking 为真且 Status 为 fail 时阻塞开卖；warn 与 not_run 永不阻塞。
	Blocking bool
}

// Snapshot 是开卖就绪自检的当前快照；读取快照不重跑任何检查，零平台请求、零 AI token、零外部副作用。
type Snapshot struct {
	// GeneratedAtUnix 是快照生成时间的 Unix 秒。
	GeneratedAtUnix int64
	// Ready 表示是否已具备开卖条件；只要存在 blocking 且 status 为 fail 的项就为假。
	Ready bool
	// BlockingCount 是阻塞开卖的检查项数量，即 blocking 且 status 为 fail 的项数。
	BlockingCount int
	// WarningCount 是 status 为 warn 的检查项数量。
	WarningCount int
	// NotRunCount 是 status 为 not_run 的检查项数量。
	NotRunCount int
	// Checks 是按固定顺序排列的十七项结论；调用方不得假设它非空而跳过长度判断。
	Checks []CheckItem
	// CategorySuggestions 是从本地草稿、采购单与候选聚合出的主营品类预填建议；只是预填，不得当作事实。
	// 候选类目由模型归类得到，不保证与平台类目一致，因此排在草稿与采购单之后。
	CategorySuggestions []string
}

// RunResult 是一次显式深度检测的结果；单项失败写进该项 Status，不把已跑出的结果整体翻成错误状态。
type RunResult struct {
	// RanAtUnix 是本次执行时间的 Unix 秒。
	RanAtUnix int64
	// Checks 是本次实际执行的检查项结论，顺序与请求去重后的动作键顺序一致。
	Checks []CheckItem
}

// DraftKeyword 是一条草拟的关键词回复建议。
type DraftKeyword struct {
	// Keyword 是触发关键词。
	Keyword string
	// Reply 是建议回复内容。
	Reply string
}

// DraftDeliveryTemplate 是一套草拟的发货模板建议。
type DraftDeliveryTemplate struct {
	// Name 是模板名称。
	Name string
	// Messages 是按顺序发送的消息内容。
	Messages []string
}

// Draft 是按主营品类草拟出的四类店铺话术建议。
// 本模型只承载建议，绝不写入任何配置：写入必须由使用者逐条勾选后调用既有写入端点完成。
type Draft struct {
	// Category 是本次草拟使用的主营品类，由使用者输入。
	Category string
	// Keywords 是草拟的关键词回复建议。
	Keywords []DraftKeyword
	// DefaultReply 是草拟的默认回复内容。
	DefaultReply string
	// ExistingDefaultReply 是当前已配置的默认回复；未配置时为空串。默认回复写入是覆盖语义，非空时前端必须强制显式确认。
	ExistingDefaultReply string
	// DeliveryTemplates 是草拟的发货模板建议。
	DeliveryTemplates []DraftDeliveryTemplate
	// ShopRules 是草拟的店铺规则内容，对应 AI 回复设置里的自定义提示词。
	ShopRules string
	// ExistingShopRules 是当前已配置的店铺规则；未配置时为空串。店铺规则写入是整行覆盖，会冲掉同行其它字段，非空时前端必须强制显式确认。
	ExistingShopRules string
	// Notices 是必须展示给使用者的中文声明。
	Notices []string
}

// DraftSuggestion 是草拟端口一次模型调用产出的原始建议，不含任何既有配置事实。
// 既有配置由应用层单独读取后合并进 Draft，避免模型端口越权读取或改写配置。
type DraftSuggestion struct {
	// Keywords 是模型给出的关键词回复建议。
	Keywords []DraftKeyword
	// DefaultReply 是模型给出的默认回复建议。
	DefaultReply string
	// DeliveryTemplates 是模型给出的发货模板建议。
	DeliveryTemplates []DraftDeliveryTemplate
	// ShopRules 是模型给出的店铺规则建议。
	ShopRules string
}
