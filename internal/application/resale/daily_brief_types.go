package resale

import (
	"context"
	"errors"
	"time"
)

// 每日经营简报设置键、运行状态、触发来源、正文来源与上限常量；与数据库列宽和通知幂等键约束保持一致。
const (
	// UserSettingDailyBriefEnabled 是用户级「每日简报」开关在 user_settings 中的键名。
	UserSettingDailyBriefEnabled = "resale_daily_brief_enabled"
	// UserSettingDailyBriefTime 是用户级每日简报目标发送时间（HH:MM，东八区）在 user_settings 中的键名。
	UserSettingDailyBriefTime = "resale_daily_brief_time"
	// DailyBriefDefaultTime 是未配置或历史时间串不合法时使用的默认目标时间。
	DailyBriefDefaultTime = "09:00"

	// BriefRunStatusRunning 表示简报已认领、正在生成正文或等待通知回写。
	BriefRunStatusRunning = "running"
	// BriefRunStatusSucceeded 表示简报正文已成功生成并落库；定时任务当日永不重跑。
	BriefRunStatusSucceeded = "succeeded"
	// BriefRunStatusFailed 表示简报在指标读取、JSON 序列化或落库阶段失败，可按租约间隔重试。
	BriefRunStatusFailed = "failed"

	// BriefTriggerScheduled 表示本轮由后台定时调度触发。
	BriefTriggerScheduled = "scheduled"
	// BriefTriggerManual 表示本轮由用户手动点击发送触发。
	BriefTriggerManual = "manual"
	// BriefTriggerPreview 表示本轮是只读预览（不写库、不发通知），仅出现在内存返回值中。
	BriefTriggerPreview = "preview"

	// BriefTextSourceAI 表示经营点评来自大模型且通过合规校验。
	BriefTextSourceAI = "ai"
	// BriefTextSourceRule 表示经营点评来自本地确定性规则模板或 AI 降级回退。
	BriefTextSourceRule = "rule"

	// DailyBriefScheduledRunKeyPrefix 是定时运行幂等键前缀，完整键为 daily:YYYY-MM-DD。
	DailyBriefScheduledRunKeyPrefix = "daily:"
	// DailyBriefManualRunKeyPrefix 是手动运行幂等键前缀，完整键为 manual: 加 32 位十六进制随机串。
	DailyBriefManualRunKeyPrefix = "manual:"
	// DailyBriefIdempotencyPrefix 是写入通知 outbox 的幂等键前缀，与 runKey 拼接后最长 51 字符。
	DailyBriefIdempotencyPrefix = "daily_brief:"

	// DailyBriefScheduledScanUserLimit 是单次定时扫描最多遍历的开启简报用户数。
	DailyBriefScheduledScanUserLimit = 50
	// DailyBriefMaxAttemptsPerDay 是同一用户同一 run_key 当日自动认领的最大尝试次数（含首次）。
	DailyBriefMaxAttemptsPerDay = 3
	// DailyBriefRetryIntervalSeconds 是失败重试或接管过期 running 租约的最小间隔秒数（600 秒）。
	DailyBriefRetryIntervalSeconds int64 = 600
	// DailyBriefRunsDefaultLimit 是历史运行列表缺省返回条数。
	DailyBriefRunsDefaultLimit = 20
	// DailyBriefRunsMaxLimit 是历史运行列表单次最大返回条数。
	DailyBriefRunsMaxLimit = 50
	// DailyBriefPressureItemLimit 是简报正文和指标中携带的压货明细最大条数。
	DailyBriefPressureItemLimit = 10
	// DailyBriefReconcileItemLimit 是简报正文和指标中携带的待核对明细最大条数。
	DailyBriefReconcileItemLimit = 10
	// DailyBriefCommentaryMaxRunes 是 AI 经营点评允许的最大 Unicode 字符数。
	DailyBriefCommentaryMaxRunes = 400
	// DailyBriefPromptSummaryMaxRunes 是传给模型的单条聚合摘要行允许的最大 Unicode 字符数。
	DailyBriefPromptSummaryMaxRunes = 200
	// DailyBriefTextAIMaxTokens 是调用模型生成经营点评时的 max_tokens 上限。
	DailyBriefTextAIMaxTokens = 800

	// DailyBriefSingleRunTimeout 是单个用户从生成到落库与通知回写的最长执行时间。
	DailyBriefSingleRunTimeout = 45 * time.Second
	// DailyBriefFailWriteTimeout 是原上下文取消后写失败状态所使用的独立短超时时间。
	DailyBriefFailWriteTimeout = 5 * time.Second

	// DailyBriefAIBudgetNote 是简报中固定披露的 AI 预算账本口径说明。
	DailyBriefAIBudgetNote = "AI 预算请求前拒绝与软拦截未单独落库，上述失败数为模型调用失败而非预算拦截；转卖 AI 已支持按用户设置熔断（默认四项上限为 0 不受限）"
	// DailyBriefFloorIntentNote 是简报中固定披露的意向计数口径说明（不输出买家清单）。
	DailyBriefFloorIntentNote = "系统未持久化触底价与高意向评分，不输出买家清单；下方计数仅为窗口内有非空意向标记的去重会话数，供参考"
)

// ErrDailyBriefRunInProgress 表示当前进程内已有简报正在生成（预览、发送或定时执行互斥），HTTP 映射为 409。
var ErrDailyBriefRunInProgress = errors.New("已有简报任务正在生成")

// RuntimeStatesFunc 读取当前进程内账号运行时状态映射（键为账号标识 cookieID，值为 online、auth_expired 等状态字符串）。
type RuntimeStatesFunc func(ctx context.Context) (map[string]string, error)

// DailyBriefSettings 是用户级每日简报开关与目标发送时间配置。
type DailyBriefSettings struct {
	// Enabled 表示是否开启每日定时简报。
	Enabled bool
	// Time 是东八区目标发送时间，严格格式 HH:MM（00:00-23:59）。
	Time string
}

// BriefWindowMetrics 是一个时间窗口内的成交、退货损失与 AI 用量汇总；金额单位一律为分。
type BriefWindowMetrics struct {
	// SaleCount 是窗口内成交且未标记退货的单数（含缺失采购关联的成交）。
	SaleCount int64
	// GrossCents 是窗口毛利合计（成交额减买入价、买入运费与有效卖出运费），允许为负。
	GrossCents int64
	// PlatformFeeCents 是按安全费率逐单夹取后计算的平台服务费合计，单位分。
	PlatformFeeCents int64
	// ExpectedReturnLossCents 是按预期退货损耗率计算的损耗合计，单位分。
	ExpectedReturnLossCents int64
	// EstimatedNetCents 是预估净利（毛利减平台费减预估退货损耗），单位分。
	EstimatedNetCents int64
	// WindowReturnCount 是窗口内发生的退货记录行数（按退货发生时间统计）。
	WindowReturnCount int64
	// WindowReturnLossCents 是窗口内实际发生的退货损失金额合计，单位分。
	WindowReturnLossCents int64
	// ActualNetCents 是实际净利（毛利减平台费减窗口实际退货损失，绝不叠加预估退货损耗），单位分。
	ActualNetCents int64
	// ReturnedSaleCount 是窗口内成交且当前已标记退货的单数。
	ReturnedSaleCount int64
	// UnknownCostSales 是窗口内成交但缺失采购台账关联的成本未知单数。
	UnknownCostSales int64
	// ResaleCalls 是窗口内转卖 AI 调用次数。
	ResaleCalls int64
	// ResaleFailedCalls 是窗口内转卖 AI 调用失败次数。
	ResaleFailedCalls int64
	// ResaleTotalTokens 是窗口内转卖 AI 总 token 消耗。
	ResaleTotalTokens int64
	// AccountCalls 是窗口内账号级 AI 调用次数。
	AccountCalls int64
	// AccountFailedCalls 是窗口内账号级 AI 调用失败次数。
	AccountFailedCalls int64
	// AccountTotalTokens 是窗口内账号级 AI 总 token 消耗。
	AccountTotalTokens int64
}

// BriefPressureItem 是一条压货超阈值采购单的只读提示；金额单位为分，系统绝不据此自动改价。
type BriefPressureItem struct {
	// PurchaseID 是采购单主键，仅展示给用户本人，不进入 AI 提示词。
	PurchaseID int64
	// Title 是截断到最多 80 个字符的商品标题，仅展示给用户本人，不进入 AI 提示词。
	Title string
	// PressureDays 是已压货天数。
	PressureDays int
	// ThresholdDays 是用户配置的压货天数阈值。
	ThresholdDays int
	// OverDays 是超出阈值的天数。
	OverDays int
	// ExpectedPriceCents 是期望售价，单位分。
	ExpectedPriceCents int64
	// FloorPriceCents 是成本保护底价，单位分。
	FloorPriceCents int64
	// SuggestedPriceCents 是规则建议下探后的参考价，单位分。
	SuggestedPriceCents int64
	// ActualDropCents 是相对期望价或底价计算的建议下探金额，单位分。
	ActualDropCents int64
	// Reason 是规则生成的压货提示原因文本。
	Reason string
}

// BriefReconcileItem 是一条待人工核对的对账差异摘要。
type BriefReconcileItem struct {
	// ID 是对账记录主键。
	ID int64
	// CaseType 是对账差异类型编码。
	CaseType string
	// OrderID 是平台订单号，仅展示给用户本人，绝不进入 AI 提示词。
	OrderID string
	// AmountCents 是对账涉及金额，单位分。
	AmountCents int64
	// Reason 是截断到最多 120 个字符的原因说明，不进入 AI 提示词。
	Reason string
	// UpdatedAtUnix 是记录最后更新时间，Unix 秒。
	UpdatedAtUnix int64
}

// BriefAccountHealth 是当前时点账号数量与可选运行时状态汇总；绝不包含 Cookie 值或凭证内容。
type BriefAccountHealth struct {
	// AccountTotal 是用户名下账号总数。
	AccountTotal int64
	// AccountEnabled 是用户名下启用的账号数。
	AccountEnabled int64
	// AccountDisabled 是用户名下禁用的账号数；恒满足 AccountTotal = AccountEnabled + AccountDisabled。
	AccountDisabled int64
	// AccountOnline 是启用账号中运行时状态为 online 的数量。
	AccountOnline int64
	// AccountAuthExpired 是启用账号中运行时状态为 auth_expired 的数量。
	AccountAuthExpired int64
	// AccountRuntimeOther 是启用账号中其余运行时状态（含未在运行时映射中出现的账号）的数量。
	AccountRuntimeOther int64
	// RuntimeAvailable 表示运行时状态端口是否成功返回了可用状态映射。
	RuntimeAvailable bool
	// RuntimeNote 是运行时状态不可用或读取失败时的中文说明；正常可用时为空串。
	RuntimeNote string
}

// DailyBriefMetrics 是整份每日简报的全部结构化聚合指标；内部金额单位为分，HTTP 层转换为元字符串。
type DailyBriefMetrics struct {
	// WindowStartUnix 是昨日窗口起点（含），Unix 秒。
	WindowStartUnix int64
	// WindowEndUnix 是昨日窗口终点（不含），Unix 秒。
	WindowEndUnix int64
	// SevenDayStartUnix 是近 7 日窗口起点（含），Unix 秒。
	SevenDayStartUnix int64
	// SevenDayEndUnix 是近 7 日窗口终点（不含），Unix 秒。
	SevenDayEndUnix int64
	// RunDate 是东八区触发日期（YYYY-MM-DD）。
	RunDate string
	// StatDate 是统计日（昨日日期，YYYY-MM-DD）。
	StatDate string
	// Yesterday 是昨日半开窗口的经营与 AI 用量指标。
	Yesterday BriefWindowMetrics
	// Last7Days 是最近 7 个完整自然日窗口的经营与 AI 用量指标。
	Last7Days BriefWindowMetrics
	// FloorIntentAvailable 恒为 false：系统未持久化触底价与高意向评分。
	FloorIntentAvailable bool
	// FloorIntentNote 是意向计数口径固定说明。
	FloorIntentNote string
	// TaggedConversationCount 是昨日窗口内有非空意向标记的去重会话数（仅参考，非买家清单）。
	TaggedConversationCount int64
	// PressureEnabled 表示用户配置的压货阈值大于 0、压货提醒已启用。
	PressureEnabled bool
	// PressureThresholdDays 是生效的压货天数阈值（未启用为 0，超过 100000 截为 100000）。
	PressureThresholdDays int64
	// PressureCount 是当前超阈值压货采购单精确总数。
	PressureCount int64
	// PressureItems 是压货明细前至多 10 条（非 nil 切片）。
	PressureItems []BriefPressureItem
	// ReconcilePendingCount 是待人工核对的对账记录精确总数。
	ReconcilePendingCount int64
	// ReconcileItems 是待核对明细前至多 10 条（非 nil 切片）。
	ReconcileItems []BriefReconcileItem
	// AutomationNeedsReviewCount 是账号下需要人工处理的自动化运行数。
	AutomationNeedsReviewCount int64
	// AutomationDeadLetterCount 是账号下处于死信状态的自动化任务数。
	AutomationDeadLetterCount int64
	// DenoiseDegradedBatches7d 是近 7 日窗口内去噪规则降级批次数。
	DenoiseDegradedBatches7d int64
	// Accounts 是账号数量与运行时状态快照。
	Accounts BriefAccountHealth
	// AIBudgetNote 是 AI 预算口径固定披露文本。
	AIBudgetNote string
}

// DailyBriefRun 是一次简报运行的完整台账视图，与 resale_daily_brief_runs 的 23 列一一对应。
type DailyBriefRun struct {
	// ID 是自增主键；预览未落库时为 0。
	ID int64
	// UserID 是归属本地用户主键。
	UserID int64
	// WindowStartUnix 是昨日窗口起点，Unix 秒。
	WindowStartUnix int64
	// WindowEndUnix 是昨日窗口终点（不含），Unix 秒。
	WindowEndUnix int64
	// SevenDayStartUnix 是近 7 日窗口起点，Unix 秒。
	SevenDayStartUnix int64
	// SevenDayEndUnix 是近 7 日窗口终点（不含），Unix 秒。
	SevenDayEndUnix int64
	// ChannelCount 是成功入队通知的目标渠道数。
	ChannelCount int64
	// AttemptCount 是该运行键累计尝试次数；预览未执行认领时为 0。
	AttemptCount int64
	// StartedAtUnix 是本轮开始时间，Unix 秒。
	StartedAtUnix int64
	// FinishedAtUnix 是本轮完成时间，Unix 秒；未完成时为 0。
	FinishedAtUnix int64
	// CreatedAtUnix 是行创建时间，Unix 秒。
	CreatedAtUnix int64
	// UpdatedAtUnix 是最后更新时间，Unix 秒。
	UpdatedAtUnix int64
	// RunKey 是运行幂等键；预览固定为 "preview"。
	RunKey string
	// RunDate 是触发日期（YYYY-MM-DD）。
	RunDate string
	// TriggerSource 是触发来源：scheduled、manual 或 preview。
	TriggerSource string
	// Status 是运行状态：running、succeeded、failed 或预览瞬时状态 preview。
	Status string
	// TextSource 是点评来源：ai 或 rule。
	TextSource string
	// Title 是简报标题。
	Title string
	// Body 是完整纯文本简报正文。
	Body string
	// MetricsJSON 是落库的指标 JSON 序列化文本。
	MetricsJSON string
	// AINote 是 AI 降级或合规说明文本。
	AINote string
	// ErrorKind 是失败分类标签；非 failed 状态为空串。
	ErrorKind string
	// Notified 表示是否至少有 1 个渠道成功入队。
	Notified bool
}

// DailyBriefResult 是一次简报生成或查询的返回值，包含运行台账与结构化指标。
type DailyBriefResult struct {
	// Run 是本次运行台账记录。
	Run DailyBriefRun
	// Metrics 是本次生成的结构化指标；历史运行查询接口不单独返回它。
	Metrics DailyBriefMetrics
}

// DailyBriefScanSummary 是单轮定时扫描的汇总计数，恒满足 ClaimedRuns == SucceededRuns + FailedRuns。
type DailyBriefScanSummary struct {
	// ScannedUsers 是本轮实际遍历的启用简报用户数（上限 50）。
	ScannedUsers int
	// ClaimedRuns 是本轮成功认领并开始执行的运行数。
	ClaimedRuns int
	// SucceededRuns 是本轮成功生成并落库的运行数。
	SucceededRuns int
	// FailedRuns 是本轮执行失败并写入失败状态（或写失败状态本身失败）的运行数。
	FailedRuns int
	// SkippedRuns 是已到点但因设置读取失败、CAS 冲突或未认领成功而跳过的用户数；未到点不计入。
	SkippedRuns int
}

// BriefSalesAggregate 是窗口未退货成交在 DB 层聚合出的原始结果；金额单位分。
type BriefSalesAggregate struct {
	// SaleCount 是窗口内未退货成交单数。
	SaleCount int64
	// GrossCents 是窗口毛利（成交额减买入、买入运费与有效卖出运费）。
	GrossCents int64
	// PlatformFeeCents 是平台服务费合计，单位分。
	PlatformFeeCents int64
	// ExpectedReturnLossCents 是预估退货损耗合计，单位分。
	ExpectedReturnLossCents int64
	// UnknownCostSales 是缺失采购关联的成本未知成交单数。
	UnknownCostSales int64
}

// BriefAIUsageAggregate 是窗口 AI 用量与近 7 日去噪降级批次聚合。
type BriefAIUsageAggregate struct {
	// ResaleCalls 是窗口内转卖 AI 调用次数。
	ResaleCalls int64
	// ResaleFailedCalls 是窗口内转卖 AI 失败次数。
	ResaleFailedCalls int64
	// ResaleTotalTokens 是窗口内转卖 AI 总 token 数。
	ResaleTotalTokens int64
	// AccountCalls 是窗口内账号 AI 调用次数。
	AccountCalls int64
	// AccountFailedCalls 是窗口内账号 AI 失败次数。
	AccountFailedCalls int64
	// AccountTotalTokens 是窗口内账号 AI 总 token 数。
	AccountTotalTokens int64
	// DenoiseDegradedBatches 是按 [sevenDayStartUnix, windowEndUnix) 统计的去噪降级批次数。
	DenoiseDegradedBatches int64
}

// PressureCandidateRow 是压货预筛从 DB 返回的候选采购单行；金额单位分。
type PressureCandidateRow struct {
	// PurchaseID 是采购单主键。
	PurchaseID int64
	// Title 是采购单商品标题。
	Title string
	// ListedAtUnix 是上架时间，Unix 秒。
	ListedAtUnix int64
	// ExpectedPriceCents 是期望出售价，单位分。
	ExpectedPriceCents int64
	// FloorPriceCents 是成本保护底价，单位分。
	FloorPriceCents int64
}

// BriefCommentaryPrompt 是传给 AI 点评端口的聚合摘要输入；严禁携带标题、单号、买家标识或凭证。
type BriefCommentaryPrompt struct {
	// StatDate 是统计日日期（YYYY-MM-DD）。
	StatDate string
	// SummaryLines 是仅含聚合计数与汇总元金额的摘要行，单条最多 200 字符。
	SummaryLines []string
}

// DailyBriefTextAI 是简报经营点评的大模型文本生成端口；调用方每次生成最多调用一次。
type DailyBriefTextAI interface {
	// GenerateBriefCommentary 根据聚合摘要生成简短中文点评。
	// ctx 携带外层 45 秒超时与取消信号；userID 必须为正数；prompt 只含聚合指标摘要；返回纯文本点评或错误。
	GenerateBriefCommentary(ctx context.Context, userID int64, prompt BriefCommentaryPrompt) (string, error)
}

// DailyBriefNotifier 是简报正文写入通知 outbox 的端口。
type DailyBriefNotifier interface {
	// NotifyDailyBrief 把已落库简报投递给该用户启用的通知渠道。
	// runKey 用于构造幂等键（daily_brief:<runKey>），重复提交不得重复入队；返回入队目标渠道数。
	NotifyDailyBrief(ctx context.Context, userID int64, title, body, runKey string) (int, error)
}

// DailyBriefStore 是每日简报应用服务依赖的持久化与本地只读聚合端口（由 adapter 实现，内部委托 internal/db）。
type DailyBriefStore interface {
	// GetDailyBriefSettings 读取用户简报设置；无记录返回默认 {Enabled:false, Time:"09:00"}，脏时间回退 "09:00"。
	// ctx 控制查询生命周期；userID 必须为正数；返回当前生效的设置。
	GetDailyBriefSettings(ctx context.Context, userID int64) (DailyBriefSettings, error)
	// SaveDailyBriefSettings 覆盖写入用户简报开关与时间两个键。
	// ctx 控制查询生命周期；userID 必须为正数；settings 为已通过格式校验的设置。
	SaveDailyBriefSettings(ctx context.Context, userID int64, settings DailyBriefSettings) error
	// ClaimScheduledBriefRun 原子认领指定用户与 runKey 的定时运行。
	// userID 为归属用户；runKey、runDate 标识本次定时批次；nowUnix 为当前时间；返回台账行与是否认领成功。
	ClaimScheduledBriefRun(ctx context.Context, userID int64, runKey, runDate string, nowUnix int64) (DailyBriefRun, bool, error)
	// CreateManualBriefRun 插入一条手动触发的 running 运行行并返回带主键记录。
	// run 是待插入的运行参数；返回落库后的完整行。
	CreateManualBriefRun(ctx context.Context, run DailyBriefRun) (DailyBriefRun, error)
	// CompleteBriefRun 把 running 行更新为 succeeded 并写入正文与指标 JSON；影响行数不为 1 时返回错误。
	// runID 为台账主键；title、body、textSource、aiNote、metricsJSON 为正文产物；其余为窗口边界与完成 Unix 秒。
	CompleteBriefRun(ctx context.Context, runID int64, title, body, textSource, aiNote, metricsJSON string, windowStartUnix, windowEndUnix, sevenDayStartUnix, sevenDayEndUnix, finishedAtUnix int64) error
	// UpdateBriefRunNotification 回写通知入队渠道数与是否已通知标记。
	// runID 为台账主键；channelCount 为入队渠道数；notified 表示是否至少一个渠道成功；updatedAtUnix 为更新时间。
	UpdateBriefRunNotification(ctx context.Context, runID int64, channelCount int64, notified bool, updatedAtUnix int64) error
	// FailBriefRun 仅把仍为 running 的行置为 failed 并记录受控 errorKind。
	// runID 为台账主键；errorKind 是 store_error/timeout/canceled/render_error 等闭集标签；finishedAtUnix 为完成 Unix 秒。
	FailBriefRun(ctx context.Context, runID int64, errorKind string, finishedAtUnix int64) error
	// ListBriefRuns 按主键倒序返回该用户最近 limit 条运行记录（非 nil 切片）。
	// ctx 控制查询生命周期；userID 必须为正数；limit 须在 [1, 50]。
	ListBriefRuns(ctx context.Context, userID int64, limit int) ([]DailyBriefRun, error)
	// ListDailyBriefEnabledUserIDs 返回开启每日简报的用户主键列表，最多 limit 个（硬上限 50，非 nil 切片）。
	// ctx 控制查询生命周期；limit 为期望返回条数。
	ListDailyBriefEnabledUserIDs(ctx context.Context, limit int) ([]int64, error)
	// GetWindowSalesAggregate 统计 [startUnix, endUnix) 未退货成交毛利与扣费聚合。
	// userID 为归属用户；startUnix、endUnix 为半开窗口 Unix 秒；defaultSellShippingCents 为默认卖出运费分；platformFeeBps、returnLossBps 为费率万分比。
	GetWindowSalesAggregate(ctx context.Context, userID, startUnix, endUnix, defaultSellShippingCents int64, platformFeeBps, returnLossBps int) (BriefSalesAggregate, error)
	// GetWindowReturnAggregate 返回窗口内实际退货损失金额、退货行数及窗口成交且已标记退货的单数。
	// ctx 控制查询生命周期；userID 为归属用户；startUnix、endUnix 为半开窗口 Unix 秒；依次返回三项计数与错误。
	GetWindowReturnAggregate(ctx context.Context, userID, startUnix, endUnix int64) (lossCents, lossRows, returnedSaleCount int64, err error)
	// ListPressurePurchaseCandidates 返回在售时长严格超过 thresholdDays 整天的在售单总数与前 limit 条候选。
	// ctx 控制查询生命周期；userID 为归属用户；nowUnix 为当前 Unix 秒；thresholdDays 为天数阈值；limit 为明细上限；返回精确总数、非 nil 切片与错误。
	ListPressurePurchaseCandidates(ctx context.Context, userID, nowUnix int64, thresholdDays, limit int) (int64, []PressureCandidateRow, error)
	// GetReconcileSummary 返回待核对（status='pending'）对账精确总数与前 limit 条明细（非 nil 切片）。
	// ctx 控制查询生命周期；userID 为归属用户；limit 为明细条数上限；依次返回精确总数、明细与错误。
	GetReconcileSummary(ctx context.Context, userID int64, limit int) (int64, []BriefReconcileItem, error)
	// CountAutomationIssues 返回该用户名下 needs_review 运行数与 dead_letter 任务数。
	// ctx 控制查询生命周期；userID 为归属用户；依次返回待人工运行数、死信任务数与错误。
	CountAutomationIssues(ctx context.Context, userID int64) (int64, int64, error)
	// GetAIUsageSummary 统计窗口 AI 用量与 [sevenDayStartUnix, windowEndUnix) 去噪降级批次数。
	// ctx 控制查询生命周期；userID 为归属用户；windowStartUnix、windowEndUnix 为 AI 用量窗口；sevenDayStartUnix 为去噪批次窗口起点；返回聚合与错误。
	GetAIUsageSummary(ctx context.Context, userID, windowStartUnix, windowEndUnix, sevenDayStartUnix int64) (BriefAIUsageAggregate, error)
	// CountTaggedConversations 统计窗口内有非空 intent 的去重会话数（只按 cookies.user_id 归属）。
	// ctx 控制查询生命周期；userID 为本地归属用户；startUnix、endUnix 为半开窗口 Unix 秒；返回去重会话数与错误。
	CountTaggedConversations(ctx context.Context, userID, startUnix, endUnix int64) (int64, error)
	// GetAccountHealthBase 返回账号总数、启用数、禁用数与升序排列的启用账号标识列表（非 nil 切片，不含凭证）。
	// ctx 控制查询生命周期；userID 为归属用户；依次返回总数、启用数、禁用数、启用账号 ID 列表与错误。
	GetAccountHealthBase(ctx context.Context, userID int64) (total, enabled, disabled int64, enabledCookieIDs []string, err error)
}
