package server

import (
	resaleapp "xianyu-go/internal/application/resale"
)

// ResaleDailyBriefSettingsResponse 是每日简报开关与推送时间设置的响应 DTO。
// 字段名与 OpenAPI ResaleDailyBriefSettingsResponse 逐字一致，归属用户不序列化。
type ResaleDailyBriefSettingsResponse struct {
	// Enabled 表示是否开启每日定时简报。
	Enabled bool `json:"enabled"`
	// Time 是东八区目标推送时间，严格格式 HH:MM（00:00 至 23:59）。
	Time string `json:"time"`
}

// ResaleDailyBriefSettingsRequestDTO 是每日简报设置写入请求 DTO。
// Enabled 与 Time 均用指针承接：任一缺失在传输层直接 400，显式 false 仍是合法的关闭语义。
type ResaleDailyBriefSettingsRequestDTO struct {
	// Enabled 用指针区分「字段缺失」与「显式 false」；缺失返回 400。
	Enabled *bool `json:"enabled"`
	// Time 用指针区分缺失与空串；缺失返回 400，格式由传输层预检并交由应用层复核。
	Time *string `json:"time"`
}

// ResaleDailyBriefPreviewRequestDTO 是简报预览请求 DTO；空 body 与 {} 都合法，UseAI 缺省为 false。
type ResaleDailyBriefPreviewRequestDTO struct {
	// UseAI 表示是否尝试使用 AI 生成经营点评；false 时走确定性规则点评。
	UseAI bool `json:"use_ai"`
}

// ResaleDailyBriefEmptyRequestDTO 是手动发送简报的空对象守卫请求 DTO。
// 不声明任何字段：配合严格解码器，空 body 与 {} 之外的任何字段都被拒绝，
// 防止调用方夹带 user_id 等业务参数影响发送目标。
type ResaleDailyBriefEmptyRequestDTO struct{}

// ResaleBriefWindowMetricsResponse 是一个时间窗口内成交、退货损失与 AI 用量的响应 DTO。
// 金额字段全部为元字符串（两位小数），由应用层的分经 FormatCents 转换而来。
type ResaleBriefWindowMetricsResponse struct {
	// SaleCount 是窗口内成交且未标记退货的单数。
	SaleCount int64 `json:"sale_count"`
	// Gross 是窗口毛利（元字符串），允许为负。
	Gross string `json:"gross"`
	// PlatformFee 是平台服务费合计（元字符串）。
	PlatformFee string `json:"platform_fee"`
	// ExpectedReturnLoss 是按预期退货损耗率计算的预估损耗合计（元字符串）。
	ExpectedReturnLoss string `json:"expected_return_loss"`
	// EstimatedNet 是预估净利（元字符串）。
	EstimatedNet string `json:"estimated_net"`
	// WindowReturnCount 是窗口内实际发生退货的记录行数。
	WindowReturnCount int64 `json:"window_return_count"`
	// WindowReturnLoss 是窗口内实际发生的退货损失合计（元字符串）。
	WindowReturnLoss string `json:"window_return_loss"`
	// ActualNet 是实际净利（元字符串），不叠加预估退货损耗。
	ActualNet string `json:"actual_net"`
	// ReturnedSaleCount 是窗口内成交且当前已标记退货的单数。
	ReturnedSaleCount int64 `json:"returned_sale_count"`
	// UnknownCostSales 是窗口内成交但缺失采购台账关联的成本未知单数。
	UnknownCostSales int64 `json:"unknown_cost_sales"`
	// ResaleCalls 是窗口内转卖 AI 调用次数。
	ResaleCalls int64 `json:"resale_calls"`
	// ResaleFailedCalls 是窗口内转卖 AI 调用失败次数。
	ResaleFailedCalls int64 `json:"resale_failed_calls"`
	// ResaleTotalTokens 是窗口内转卖 AI 总 token 消耗。
	ResaleTotalTokens int64 `json:"resale_total_tokens"`
	// AccountCalls 是窗口内账号级 AI 调用次数。
	AccountCalls int64 `json:"account_calls"`
	// AccountFailedCalls 是窗口内账号级 AI 调用失败次数。
	AccountFailedCalls int64 `json:"account_failed_calls"`
	// AccountTotalTokens 是窗口内账号级 AI 总 token 消耗。
	AccountTotalTokens int64 `json:"account_total_tokens"`
}

// ResaleBriefPressureItemResponse 是一条压货超阈值采购单的只读提示响应 DTO。
// 系统绝不据此自动改价；金额字段为元字符串。
type ResaleBriefPressureItemResponse struct {
	// PurchaseID 是采购单主键，仅展示给本人，不进入 AI 提示词。
	PurchaseID int64 `json:"purchase_id"`
	// PressureDays 是已压货天数。
	PressureDays int64 `json:"pressure_days"`
	// ThresholdDays 是用户配置的压货天数阈值。
	ThresholdDays int64 `json:"threshold_days"`
	// OverDays 是超出阈值的天数。
	OverDays int64 `json:"over_days"`
	// Title 是截断到最多 80 字符的商品标题。
	Title string `json:"title"`
	// ExpectedPrice 是期望售价（元字符串）。
	ExpectedPrice string `json:"expected_price"`
	// FloorPrice 是成本保护底价（元字符串）。
	FloorPrice string `json:"floor_price"`
	// SuggestedPrice 是规则建议下探后的参考价（元字符串）。
	SuggestedPrice string `json:"suggested_price"`
	// ActualDrop 是相对期望价或底价计算的建议下探金额（元字符串）。
	ActualDrop string `json:"actual_drop"`
	// Reason 是规则生成的压货提示原因文本。
	Reason string `json:"reason"`
}

// ResaleBriefReconcileItemResponse 是一条待人工核对的对账差异摘要响应 DTO。
type ResaleBriefReconcileItemResponse struct {
	// ID 是对账待办记录主键。
	ID int64 `json:"id"`
	// CaseType 是对账差异类型编码。
	CaseType string `json:"case_type"`
	// OrderID 是平台订单号，仅展示给本人，不进入 AI 提示词。
	OrderID string `json:"order_id"`
	// Amount 是对账涉及金额（元字符串）。
	Amount string `json:"amount"`
	// Reason 是截断到最多 120 字符的原因说明。
	Reason string `json:"reason"`
	// UpdatedAt 是记录最后更新时间（Unix 秒）。
	UpdatedAt int64 `json:"updated_at"`
}

// ResaleBriefAccountHealthResponse 是当前时点账号数量与运行时状态汇总响应 DTO。
// 绝不包含 Cookie 值或凭证内容。
type ResaleBriefAccountHealthResponse struct {
	// AccountTotal 是用户名下账号总数。
	AccountTotal int64 `json:"account_total"`
	// AccountEnabled 是用户名下启用的账号数。
	AccountEnabled int64 `json:"account_enabled"`
	// AccountDisabled 是用户名下禁用的账号数。
	AccountDisabled int64 `json:"account_disabled"`
	// AccountOnline 是启用账号中运行时状态为 online 的数量。
	AccountOnline int64 `json:"account_online"`
	// AccountAuthExpired 是启用账号中运行时状态为 auth_expired 的数量。
	AccountAuthExpired int64 `json:"account_auth_expired"`
	// AccountRuntimeOther 是启用账号中其余运行时状态的数量。
	AccountRuntimeOther int64 `json:"account_runtime_other"`
	// RuntimeAvailable 表示运行时状态端口是否成功返回了可用状态映射。
	RuntimeAvailable bool `json:"runtime_available"`
	// RuntimeNote 是运行时状态不可用时的中文说明；正常可用时为空串。
	RuntimeNote string `json:"runtime_note"`
}

// ResaleDailyBriefMetricsResponse 是整份简报结构化指标的响应 DTO。
// 时间字段按契约不带 _unix 后缀（window_start 等），值仍为 Unix 秒；嵌套对象使用值类型保证不序列化为 null。
type ResaleDailyBriefMetricsResponse struct {
	// WindowStart 是昨日窗口起点（含，Unix 秒）。
	WindowStart int64 `json:"window_start"`
	// WindowEnd 是昨日窗口终点（不含，Unix 秒）。
	WindowEnd int64 `json:"window_end"`
	// SevenDayStart 是近 7 日窗口起点（含，Unix 秒）。
	SevenDayStart int64 `json:"seven_day_start"`
	// SevenDayEnd 是近 7 日窗口终点（不含，Unix 秒）。
	SevenDayEnd int64 `json:"seven_day_end"`
	// RunDate 是东八区触发日期（YYYY-MM-DD）。
	RunDate string `json:"run_date"`
	// StatDate 是统计日即昨日日期（YYYY-MM-DD）。
	StatDate string `json:"stat_date"`
	// Yesterday 是昨日半开窗口的经营与 AI 用量指标。
	Yesterday ResaleBriefWindowMetricsResponse `json:"yesterday"`
	// Last7Days 是最近 7 个完整自然日窗口的经营与 AI 用量指标。
	Last7Days ResaleBriefWindowMetricsResponse `json:"last_7_days"`
	// FloorIntentAvailable 恒为 false：系统未持久化触底价与高意向评分。
	FloorIntentAvailable bool `json:"floor_intent_available"`
	// FloorIntentNote 是意向计数口径固定说明。
	FloorIntentNote string `json:"floor_intent_note"`
	// TaggedConversationCount 是昨日窗口内有非空意向标记的去重会话数。
	TaggedConversationCount int64 `json:"tagged_conversation_count"`
	// PressureEnabled 表示压货提醒已启用。
	PressureEnabled bool `json:"pressure_enabled"`
	// PressureThresholdDays 是生效的压货天数阈值，未启用为 0。
	PressureThresholdDays int64 `json:"pressure_threshold_days"`
	// PressureCount 是当前超阈值压货采购单精确总数。
	PressureCount int64 `json:"pressure_count"`
	// PressureItems 是压货明细前至多 10 条，恒为非 null 数组。
	PressureItems []ResaleBriefPressureItemResponse `json:"pressure_items"`
	// ReconcilePendingCount 是待人工核对的对账记录精确总数。
	ReconcilePendingCount int64 `json:"reconcile_pending_count"`
	// ReconcileItems 是待核对明细前至多 10 条，恒为非 null 数组。
	ReconcileItems []ResaleBriefReconcileItemResponse `json:"reconcile_items"`
	// AutomationNeedsReviewCount 是账号下需要人工处理的自动化运行数。
	AutomationNeedsReviewCount int64 `json:"automation_needs_review_count"`
	// AutomationDeadLetterCount 是账号下处于死信状态的自动化任务数。
	AutomationDeadLetterCount int64 `json:"automation_dead_letter_count"`
	// DenoiseDegradedBatches7d 是近 7 日窗口内去噪规则降级批次数。
	DenoiseDegradedBatches7d int64 `json:"denoise_degraded_batches_7d"`
	// Accounts 是账号数量与运行时状态快照。
	Accounts ResaleBriefAccountHealthResponse `json:"accounts"`
	// AIBudgetNote 是 AI 预算口径固定披露文本。
	AIBudgetNote string `json:"ai_budget_note"`
}

// ResaleDailyBriefRunResponse 是一次简报运行的台账响应 DTO，与 OpenAPI 的 19 个 required 字段逐字一致。
// 时间字段按契约命名为 started_at 等而非 *_unix；UserID 与 MetricsJSON 属于内部字段，不对外暴露。
type ResaleDailyBriefRunResponse struct {
	// ID 是运行记录自增主键，预览未落库时为 0。
	ID int64 `json:"id"`
	// RunKey 是运行幂等键；预览固定为 "preview"。
	RunKey string `json:"run_key"`
	// RunDate 是触发日期（YYYY-MM-DD）。
	RunDate string `json:"run_date"`
	// TriggerSource 是触发来源：scheduled、manual 或 preview。
	TriggerSource string `json:"trigger_source"`
	// Status 是运行状态：running、succeeded、failed 或预览瞬时状态 preview。
	Status string `json:"status"`
	// WindowStart 是昨日窗口起点（含，Unix 秒）。
	WindowStart int64 `json:"window_start"`
	// WindowEnd 是昨日窗口终点（不含，Unix 秒）。
	WindowEnd int64 `json:"window_end"`
	// TextSource 是点评来源：ai 或 rule。
	TextSource string `json:"text_source"`
	// Title 是简报标题。
	Title string `json:"title"`
	// Body 是完整纯文本简报正文。
	Body string `json:"body"`
	// AINote 是 AI 降级或合规说明文本。
	AINote string `json:"ai_note"`
	// ChannelCount 是成功提交到通知队列的目标渠道数。
	ChannelCount int64 `json:"channel_count"`
	// Notified 表示是否至少有 1 个渠道成功入队。
	Notified bool `json:"notified"`
	// ErrorKind 是失败分类标签；非 failed 状态为空串。
	ErrorKind string `json:"error_kind"`
	// AttemptCount 是该运行键累计尝试次数，预览为 0。
	AttemptCount int64 `json:"attempt_count"`
	// StartedAt 是本轮开始时间（Unix 秒）。
	StartedAt int64 `json:"started_at"`
	// FinishedAt 是本轮完成时间（Unix 秒），未完成为 0。
	FinishedAt int64 `json:"finished_at"`
	// CreatedAt 是行创建时间（Unix 秒）。
	CreatedAt int64 `json:"created_at"`
	// UpdatedAt 是最后更新时间（Unix 秒）。
	UpdatedAt int64 `json:"updated_at"`
}

// ResaleDailyBriefResultResponse 是一次简报生成或预览的完整响应 DTO，嵌套运行台账与结构化指标。
type ResaleDailyBriefResultResponse struct {
	// Run 是本次运行台账记录。
	Run ResaleDailyBriefRunResponse `json:"run"`
	// Metrics 是本次生成的结构化指标。
	Metrics ResaleDailyBriefMetricsResponse `json:"metrics"`
}

// ResaleJSCategoryItemResponse 是一个类目的 James-Stein 让幅收缩与 KM 流动性观察响应 DTO。
type ResaleJSCategoryItemResponse struct {
	// Category 是品类名称（按字典序升序输出）。
	Category string `json:"category"`
	// SampleCount 是同时具备有效成交价与期望价的让幅观测条数。
	SampleCount int64 `json:"sample_count"`
	// TotalSales 是该品类全部成交样本行数（含退货与缺期望价行）。
	TotalSales int64 `json:"total_sales"`
	// RawConcessionBps 是原始平均让幅（万分比，可正可负）。
	RawConcessionBps int64 `json:"raw_concession_bps"`
	// ShrunkConcessionBps 是经验贝叶斯收缩后的让幅（万分比）。
	ShrunkConcessionBps int64 `json:"shrunk_concession_bps"`
	// ReturnRateBps 是该品类退货行占比（万分比）。
	ReturnRateBps int64 `json:"return_rate_bps"`
	// MedianDaysToSell 是该品类 KM 售出中位天数；未达到中位数时为 0。
	MedianDaysToSell int64 `json:"median_days_to_sell"`
	// SellProb30dBps 是该品类 30 日内累计售出概率（万分比），映射自应用层 SellProb30DaysBps。
	SellProb30dBps int64 `json:"sell_prob_30d_bps"`
	// MedianReached 表示 KM 生存曲线是否已降至 0.5 及以下。
	MedianReached bool `json:"median_reached"`
}

// ResaleJSModelResponse 是品类让幅 James-Stein 收缩整体结果响应 DTO。
type ResaleJSModelResponse struct {
	// Status 是状态闭集：locked、ready、insufficient_categories、insufficient_category_samples。
	Status string `json:"status"`
	// Reason 是状态说明。
	Reason string `json:"reason"`
	// ShrinkWeightBps 是组间正部收缩权重 c 的万分比（0..10000）。
	ShrinkWeightBps int64 `json:"shrink_weight_bps"`
	// PriorMeanConcessionBps 是精度加权先验均值的万分比。
	PriorMeanConcessionBps int64 `json:"prior_mean_concession_bps"`
	// Items 是各品类收缩明细，恒为非 null 数组。
	Items []ResaleJSCategoryItemResponse `json:"items"`
}

// ResaleMVTSignalItemResponse 是一件在售商品出清再投资与继续持有对比的响应 DTO；金额为元字符串。
type ResaleMVTSignalItemResponse struct {
	// PurchaseID 是采购单主键。
	PurchaseID int64 `json:"purchase_id"`
	// PressureDays 是已上架天数（非负整数）。
	PressureDays int64 `json:"pressure_days"`
	// KM7dSellProbBps 是 KM 估计的 7 日内售出概率（万分比），映射自应用层 KM7DaySellProbBps。
	KM7dSellProbBps int64 `json:"km_7d_sell_prob_bps"`
	// Title 是截断到最多 80 字符的商品标题。
	Title string `json:"title"`
	// Category 是商品类目。
	Category string `json:"category"`
	// ClearPrice 是用于出清估算的价格（元字符串）。
	ClearPrice string `json:"clear_price"`
	// ClearProceeds 是立即出清后的预估净回款（元字符串）。
	ClearProceeds string `json:"clear_proceeds"`
	// ExpectedNet 是按期望价卖出后的预估净利（元字符串）。
	ExpectedNet string `json:"expected_net"`
	// ExpectedHold7dProfit 是继续持有 7 日按 KM 概率折算的期望收益（元字符串）。
	ExpectedHold7dProfit string `json:"expected_hold_7d_profit"`
	// LiquidateReinvest7dGain 是立即出清并再投资 7 日的净收益（元字符串，已扣切换成本）。
	LiquidateReinvest7dGain string `json:"liquidate_reinvest_7d_gain"`
	// MarginalAdvantage 是出清再投资净收益减去继续持有期望收益的差值（元字符串）。
	MarginalAdvantage string `json:"marginal_advantage"`
	// Action 是建议动作：liquidate、hold 或空串（模型未 ready 时）。
	Action string `json:"action"`
	// Reason 是给出该动作的中文原因说明。
	Reason string `json:"reason"`
}

// ResaleMVTModelResponse 是 MVT 边际价值止损观察整体结果响应 DTO。
type ResaleMVTModelResponse struct {
	// Status 是状态闭集：locked、ready、insufficient_turnover。
	Status string `json:"status"`
	// Reason 是状态说明。
	Reason string `json:"reason"`
	// ShopDailyReturnBps 是全店资金周转基准日收益率（万分比，可为负）。
	ShopDailyReturnBps int64 `json:"shop_daily_return_bps"`
	// AvgHoldSeconds 是已售样本平均持有秒数。
	AvgHoldSeconds int64 `json:"avg_hold_seconds"`
	// TurnoverSampleCount 是纳入平均持有耗时统计的有效已售观测条数。
	TurnoverSampleCount int64 `json:"turnover_sample_count"`
	// ProfitSampleCount 是纳入全店资金收益率统计的有效正买入资金样本条数。
	ProfitSampleCount int64 `json:"profit_sample_count"`
	// SwitchCost 是本次计算使用的切换摩擦成本（元字符串），映射自应用层 SwitchCostCents。
	SwitchCost string `json:"switch_cost"`
	// Items 是逐件在售候选信号，恒为非 null 数组，仅 ready 时非空。
	Items []ResaleMVTSignalItemResponse `json:"items"`
}

// ResaleKellyCategoryItemResponse 是一个品类的分数凯利资金比例观察响应 DTO；金额为元字符串。
type ResaleKellyCategoryItemResponse struct {
	// Category 是品类名称（按字典序升序输出）。
	Category string `json:"category"`
	// Status 是品类状态闭集：ready 或 insufficient_category_samples。
	Status string `json:"status"`
	// SampleCount 是该品类有效资金占用样本条数。
	SampleCount int64 `json:"sample_count"`
	// MeanReturnBps 是单笔平均净收益率（万分比）。
	MeanReturnBps int64 `json:"mean_return_bps"`
	// VolatilityBps 是单笔净收益率标准差（万分比，含方差下限保护）。
	VolatilityBps int64 `json:"volatility_bps"`
	// FractionKellyBps 是 0.25 分数凯利比例（万分比，范围 0..2500）。
	FractionKellyBps int64 `json:"fraction_kelly_bps"`
	// HardCap 是用户配置的单笔硬上限（元字符串），映射自应用层 HardCapCents。
	HardCap string `json:"hard_cap"`
	// SuggestedCap 是凯利比例建议的单笔仓位金额（元字符串），映射自应用层 SuggestedCapCents。
	SuggestedCap string `json:"suggested_cap"`
	// Reason 是品类级中文说明。
	Reason string `json:"reason"`
}

// ResaleKellyModelResponse 是分数凯利风控观察整体结果响应 DTO。
type ResaleKellyModelResponse struct {
	// Status 是整体状态闭集：locked、ready、insufficient_category_samples。
	Status string `json:"status"`
	// Reason 是整体状态说明。
	Reason string `json:"reason"`
	// HardCapConfigured 表示用户已配置正数的 max_buy_price_cents 硬上限。
	HardCapConfigured bool `json:"hard_cap_configured"`
	// HardCap 是用户配置的硬上限金额（元字符串），未配置为 "0.00"。
	HardCap string `json:"hard_cap"`
	// Items 是各品类凯利观察明细，恒为非 null 数组。
	Items []ResaleKellyCategoryItemResponse `json:"items"`
}

// ResaleAdvancedModelsSnapshotResponse 是 JS、MVT、凯利三模型只读观察快照的响应 DTO。
// 三个嵌套模型均为值类型：契约把三者列入 required，值类型保证它们不会序列化为 null。
type ResaleAdvancedModelsSnapshotResponse struct {
	// UnreturnedSales 是当前用户未退货成交总笔数。
	UnreturnedSales int64 `json:"unreturned_sales"`
	// RequiredSales 是解锁门槛笔数（固定 30）。
	RequiredSales int64 `json:"required_sales"`
	// GateReached 表示是否已达到 30 笔未退货成交门槛。
	GateReached bool `json:"gate_reached"`
	// Truncated 表示是否有任一明细样本命中单次读取上限而被截断。
	Truncated bool `json:"truncated"`
	// Warnings 是按固定顺序生成的口径提示，恒为非 null 数组。
	Warnings []string `json:"warnings"`
	// JamesStein 是经验贝叶斯让幅收缩结果。
	JamesStein ResaleJSModelResponse `json:"james_stein"`
	// MVT 是边际价值止损观察结果。
	MVT ResaleMVTModelResponse `json:"mvt"`
	// Kelly 是分数凯利资金风控观察结果。
	Kelly ResaleKellyModelResponse `json:"kelly"`
}

// ResaleBOCPDResponse 是低频贝叶斯在线变点观察的响应 DTO，共 13 个 required 字段。
type ResaleBOCPDResponse struct {
	// Keyword 是规范化后的行情关键词。
	Keyword string `json:"keyword"`
	// MinDropBps 是本次生效的最小跌幅门限（万分比）。
	MinDropBps int64 `json:"min_drop_bps"`
	// TotalBatches 是该关键词下已持久化的去噪批次精确总数。
	TotalBatches int64 `json:"total_batches"`
	// ObservedBatches 是通过中位数有效范围过滤后参与计算的批次数。
	ObservedBatches int64 `json:"observed_batches"`
	// WindowBatchLimit 是单次窗口读取的最大批次数上限（60）。
	WindowBatchLimit int64 `json:"window_batch_limit"`
	// RequiredBatches 是触发变点判断所需的最少有效批次数（15）。
	RequiredBatches int64 `json:"required_batches"`
	// Status 是状态闭集：insufficient_batches、normal、alert。
	Status string `json:"status"`
	// ChangeProbBps 是恰在最新观测发生变点的后验概率（万分比，0..10000）。
	ChangeProbBps int64 `json:"change_prob_bps"`
	// ReferenceMedian 是参考区间价格中位数（元字符串），映射自应用层 ReferenceMedianCents。
	ReferenceMedian string `json:"reference_median"`
	// LatestMedian 是最新一批有效价格中位数（元字符串），映射自应用层 LatestMedianCents。
	LatestMedian string `json:"latest_median"`
	// DropBps 是最新中位数相对参考中位数的跌幅（万分比，上涨时为负）。
	DropBps int64 `json:"drop_bps"`
	// Alert 表示是否同时满足变点概率门限与最小跌幅门限。
	Alert bool `json:"alert"`
	// Reason 是中文结论说明。
	Reason string `json:"reason"`
}

// toResaleDailyBriefSettingsResponse 把应用层设置转换为响应 DTO。
// in 是应用层设置；返回值直接可序列化，不含归属用户。
func toResaleDailyBriefSettingsResponse(in resaleapp.DailyBriefSettings) ResaleDailyBriefSettingsResponse {
	return ResaleDailyBriefSettingsResponse{Enabled: in.Enabled, Time: in.Time}
}

// toResaleBriefWindowMetricsResponse 把一个窗口的应用层指标转换为响应 DTO，金额由分转为元字符串。
// in 是应用层窗口指标；返回值中 6 个金额字段均经 FormatCents 格式化为两位小数元字符串。
func toResaleBriefWindowMetricsResponse(in resaleapp.BriefWindowMetrics) ResaleBriefWindowMetricsResponse {
	return ResaleBriefWindowMetricsResponse{
		SaleCount:          in.SaleCount,
		Gross:              resaleapp.FormatCents(in.GrossCents),
		PlatformFee:        resaleapp.FormatCents(in.PlatformFeeCents),
		ExpectedReturnLoss: resaleapp.FormatCents(in.ExpectedReturnLossCents),
		EstimatedNet:       resaleapp.FormatCents(in.EstimatedNetCents),
		WindowReturnCount:  in.WindowReturnCount,
		WindowReturnLoss:   resaleapp.FormatCents(in.WindowReturnLossCents),
		ActualNet:          resaleapp.FormatCents(in.ActualNetCents),
		ReturnedSaleCount:  in.ReturnedSaleCount,
		UnknownCostSales:   in.UnknownCostSales,
		ResaleCalls:        in.ResaleCalls,
		ResaleFailedCalls:  in.ResaleFailedCalls,
		ResaleTotalTokens:  in.ResaleTotalTokens,
		AccountCalls:       in.AccountCalls,
		AccountFailedCalls: in.AccountFailedCalls,
		AccountTotalTokens: in.AccountTotalTokens,
	}
}

// toResaleBriefPressureItemsResponse 把压货明细切片转换为响应 DTO 切片。
// in 是应用层压货明细，允许为 nil；返回值恒为非 nil 切片，保证 JSON 输出 [] 而不是 null。
func toResaleBriefPressureItemsResponse(in []resaleapp.BriefPressureItem) []ResaleBriefPressureItemResponse {
	// out 按 admission 长度预分配；nil 输入时得到长度 0 的非 nil 切片。
	out := make([]ResaleBriefPressureItemResponse, 0, len(in))
	// item 是当前转换的应用层压货明细。
	for _, item := range in {
		out = append(out, ResaleBriefPressureItemResponse{
			PurchaseID:     item.PurchaseID,
			PressureDays:   int64(item.PressureDays),
			ThresholdDays:  int64(item.ThresholdDays),
			OverDays:       int64(item.OverDays),
			Title:          item.Title,
			ExpectedPrice:  resaleapp.FormatCents(item.ExpectedPriceCents),
			FloorPrice:     resaleapp.FormatCents(item.FloorPriceCents),
			SuggestedPrice: resaleapp.FormatCents(item.SuggestedPriceCents),
			ActualDrop:     resaleapp.FormatCents(item.ActualDropCents),
			Reason:         item.Reason,
		})
	}
	return out
}

// toResaleBriefReconcileItemsResponse 把待核对明细切片转换为响应 DTO 切片。
// in 是应用层待核对明细，允许为 nil；返回值恒为非 nil 切片。
func toResaleBriefReconcileItemsResponse(in []resaleapp.BriefReconcileItem) []ResaleBriefReconcileItemResponse {
	// out 按输入长度预分配；nil 输入时得到长度 0 的非 nil 切片。
	out := make([]ResaleBriefReconcileItemResponse, 0, len(in))
	// item 是当前转换的应用层待核对明细。
	for _, item := range in {
		out = append(out, ResaleBriefReconcileItemResponse{
			ID:        item.ID,
			CaseType:  item.CaseType,
			OrderID:   item.OrderID,
			Amount:    resaleapp.FormatCents(item.AmountCents),
			Reason:    item.Reason,
			UpdatedAt: item.UpdatedAtUnix,
		})
	}
	return out
}

// toResaleBriefAccountHealthResponse 把账号健康汇总转换为响应 DTO。
// in 是应用层账号健康快照；返回值只含计数与运行时说明，不含任何凭证。
func toResaleBriefAccountHealthResponse(in resaleapp.BriefAccountHealth) ResaleBriefAccountHealthResponse {
	return ResaleBriefAccountHealthResponse{
		AccountTotal:        in.AccountTotal,
		AccountEnabled:      in.AccountEnabled,
		AccountDisabled:     in.AccountDisabled,
		AccountOnline:       in.AccountOnline,
		AccountAuthExpired:  in.AccountAuthExpired,
		AccountRuntimeOther: in.AccountRuntimeOther,
		RuntimeAvailable:    in.RuntimeAvailable,
		RuntimeNote:         in.RuntimeNote,
	}
}

// toResaleDailyBriefMetricsResponse 把整份简报指标转换为响应 DTO，时间字段保持 Unix 秒但去掉 _unix 命名。
// in 是应用层简报指标；返回值中嵌套对象为值类型、明细切片恒非 nil。
func toResaleDailyBriefMetricsResponse(in resaleapp.DailyBriefMetrics) ResaleDailyBriefMetricsResponse {
	return ResaleDailyBriefMetricsResponse{
		WindowStart:                in.WindowStartUnix,
		WindowEnd:                  in.WindowEndUnix,
		SevenDayStart:              in.SevenDayStartUnix,
		SevenDayEnd:                in.SevenDayEndUnix,
		RunDate:                    in.RunDate,
		StatDate:                   in.StatDate,
		Yesterday:                  toResaleBriefWindowMetricsResponse(in.Yesterday),
		Last7Days:                  toResaleBriefWindowMetricsResponse(in.Last7Days),
		FloorIntentAvailable:       in.FloorIntentAvailable,
		FloorIntentNote:            in.FloorIntentNote,
		TaggedConversationCount:    in.TaggedConversationCount,
		PressureEnabled:            in.PressureEnabled,
		PressureThresholdDays:      in.PressureThresholdDays,
		PressureCount:              in.PressureCount,
		PressureItems:              toResaleBriefPressureItemsResponse(in.PressureItems),
		ReconcilePendingCount:      in.ReconcilePendingCount,
		ReconcileItems:             toResaleBriefReconcileItemsResponse(in.ReconcileItems),
		AutomationNeedsReviewCount: in.AutomationNeedsReviewCount,
		AutomationDeadLetterCount:  in.AutomationDeadLetterCount,
		DenoiseDegradedBatches7d:   in.DenoiseDegradedBatches7d,
		Accounts:                   toResaleBriefAccountHealthResponse(in.Accounts),
		AIBudgetNote:               in.AIBudgetNote,
	}
}

// toResaleDailyBriefRunResponse 把一次运行台账转换为响应 DTO。
// in 是应用层运行记录；UserID 与 MetricsJSON 是内部字段，刻意不映射到传输层。
func toResaleDailyBriefRunResponse(in resaleapp.DailyBriefRun) ResaleDailyBriefRunResponse {
	return ResaleDailyBriefRunResponse{
		ID:            in.ID,
		RunKey:        in.RunKey,
		RunDate:       in.RunDate,
		TriggerSource: in.TriggerSource,
		Status:        in.Status,
		WindowStart:   in.WindowStartUnix,
		WindowEnd:     in.WindowEndUnix,
		TextSource:    in.TextSource,
		Title:         in.Title,
		Body:          in.Body,
		AINote:        in.AINote,
		ChannelCount:  in.ChannelCount,
		Notified:      in.Notified,
		ErrorKind:     in.ErrorKind,
		AttemptCount:  in.AttemptCount,
		StartedAt:     in.StartedAtUnix,
		FinishedAt:    in.FinishedAtUnix,
		CreatedAt:     in.CreatedAtUnix,
		UpdatedAt:     in.UpdatedAtUnix,
	}
}

// toResaleDailyBriefRunResponses 把运行记录切片转换为响应 DTO 切片。
// in 是应用层运行记录，允许为 nil；返回值恒为非 nil 切片，保证 JSON 输出 [] 而不是 null。
func toResaleDailyBriefRunResponses(in []resaleapp.DailyBriefRun) []ResaleDailyBriefRunResponse {
	// out 按输入长度预分配；nil 输入时得到长度 0 的非 nil 切片。
	out := make([]ResaleDailyBriefRunResponse, 0, len(in))
	// run 是当前转换的应用层运行记录。
	for _, run := range in {
		out = append(out, toResaleDailyBriefRunResponse(run))
	}
	return out
}

// toResaleDailyBriefResultResponse 把一次简报生成结果转换为响应 DTO，嵌套运行台账与结构化指标。
// in 是应用层生成结果；返回值即 preview 与 send 两个端点的 200 响应体。
func toResaleDailyBriefResultResponse(in resaleapp.DailyBriefResult) ResaleDailyBriefResultResponse {
	return ResaleDailyBriefResultResponse{
		Run:     toResaleDailyBriefRunResponse(in.Run),
		Metrics: toResaleDailyBriefMetricsResponse(in.Metrics),
	}
}

// toResaleJSCategoryItemsResponse 把 James-Stein 品类明细切片转换为响应 DTO 切片。
// in 是应用层品类明细，允许为 nil；返回值恒为非 nil 切片，应用层 int 类型的 SampleCount 转为 int64。
func toResaleJSCategoryItemsResponse(in []resaleapp.JSCategoryItem) []ResaleJSCategoryItemResponse {
	// out 按输入长度预分配；nil 输入时得到长度 0 的非 nil 切片。
	out := make([]ResaleJSCategoryItemResponse, 0, len(in))
	// item 是当前转换的应用层品类明细。
	for _, item := range in {
		out = append(out, ResaleJSCategoryItemResponse{
			Category:            item.Category,
			SampleCount:         int64(item.SampleCount),
			TotalSales:          item.TotalSales,
			RawConcessionBps:    item.RawConcessionBps,
			ShrunkConcessionBps: item.ShrunkConcessionBps,
			ReturnRateBps:       item.ReturnRateBps,
			MedianDaysToSell:    item.MedianDaysToSell,
			SellProb30dBps:      item.SellProb30DaysBps,
			MedianReached:       item.MedianReached,
		})
	}
	return out
}

// toResaleJSModelResponse 把 James-Stein 整体结果转换为响应 DTO。
// in 是应用层整体结果；返回值中 Items 恒为非 nil 切片。
func toResaleJSModelResponse(in resaleapp.JSModelResult) ResaleJSModelResponse {
	return ResaleJSModelResponse{
		Status:                 in.Status,
		Reason:                 in.Reason,
		ShrinkWeightBps:        in.ShrinkWeightBps,
		PriorMeanConcessionBps: in.PriorMeanConcessionBps,
		Items:                  toResaleJSCategoryItemsResponse(in.Items),
	}
}

// toResaleMVTSignalItemsResponse 把 MVT 逐件信号切片转换为响应 DTO 切片。
// in 是应用层信号明细，允许为 nil；返回值恒为非 nil 切片，6 个金额字段由分转为元字符串。
func toResaleMVTSignalItemsResponse(in []resaleapp.MVTSignalItem) []ResaleMVTSignalItemResponse {
	// out 按输入长度预分配；nil 输入时得到长度 0 的非 nil 切片。
	out := make([]ResaleMVTSignalItemResponse, 0, len(in))
	// item 是当前转换的应用层信号明细。
	for _, item := range in {
		out = append(out, ResaleMVTSignalItemResponse{
			PurchaseID:              item.PurchaseID,
			PressureDays:            int64(item.PressureDays),
			KM7dSellProbBps:         item.KM7DaySellProbBps,
			Title:                   item.Title,
			Category:                item.Category,
			ClearPrice:              resaleapp.FormatCents(item.ClearPriceCents),
			ClearProceeds:           resaleapp.FormatCents(item.ClearProceedsCents),
			ExpectedNet:             resaleapp.FormatCents(item.ExpectedNetCents),
			ExpectedHold7dProfit:    resaleapp.FormatCents(item.ExpectedHold7dProfitCents),
			LiquidateReinvest7dGain: resaleapp.FormatCents(item.LiquidateReinvest7dGainCents),
			MarginalAdvantage:       resaleapp.FormatCents(item.MarginalAdvantageCents),
			Action:                  item.Action,
			Reason:                  item.Reason,
		})
	}
	return out
}

// toResaleMVTModelResponse 把 MVT 整体结果转换为响应 DTO。
// in 是应用层整体结果；SwitchCostCents 转为元字符串 switch_cost，两个 int 计数转为 int64。
func toResaleMVTModelResponse(in resaleapp.MVTModelResult) ResaleMVTModelResponse {
	return ResaleMVTModelResponse{
		Status:              in.Status,
		Reason:              in.Reason,
		ShopDailyReturnBps:  in.ShopDailyReturnBps,
		AvgHoldSeconds:      in.AvgHoldSeconds,
		TurnoverSampleCount: int64(in.TurnoverSampleCount),
		ProfitSampleCount:   int64(in.ProfitSampleCount),
		SwitchCost:          resaleapp.FormatCents(in.SwitchCostCents),
		Items:               toResaleMVTSignalItemsResponse(in.Items),
	}
}

// toResaleKellyCategoryItemsResponse 把凯利品类明细切片转换为响应 DTO 切片。
// in 是应用层品类明细，允许为 nil；返回值恒为非 nil 切片，HardCapCents 与 SuggestedCapCents 转为元字符串。
func toResaleKellyCategoryItemsResponse(in []resaleapp.KellyCategoryItem) []ResaleKellyCategoryItemResponse {
	// out 按输入长度预分配；nil 输入时得到长度 0 的非 nil 切片。
	out := make([]ResaleKellyCategoryItemResponse, 0, len(in))
	// item 是当前转换的应用层品类明细。
	for _, item := range in {
		out = append(out, ResaleKellyCategoryItemResponse{
			Category:         item.Category,
			Status:           item.Status,
			SampleCount:      int64(item.SampleCount),
			MeanReturnBps:    item.MeanReturnBps,
			VolatilityBps:    item.VolatilityBps,
			FractionKellyBps: item.FractionKellyBps,
			HardCap:          resaleapp.FormatCents(item.HardCapCents),
			SuggestedCap:     resaleapp.FormatCents(item.SuggestedCapCents),
			Reason:           item.Reason,
		})
	}
	return out
}

// toResaleKellyModelResponse 把凯利整体结果转换为响应 DTO。
// in 是应用层整体结果；HardCapCents 转为元字符串 hard_cap，Items 恒为非 nil 切片。
func toResaleKellyModelResponse(in resaleapp.KellyModelResult) ResaleKellyModelResponse {
	return ResaleKellyModelResponse{
		Status:            in.Status,
		Reason:            in.Reason,
		HardCapConfigured: in.HardCapConfigured,
		HardCap:           resaleapp.FormatCents(in.HardCapCents),
		Items:             toResaleKellyCategoryItemsResponse(in.Items),
	}
}

// toResaleAdvancedModelsSnapshotResponse 把三模型只读快照转换为响应 DTO。
// in 是应用层快照；Warnings 对 nil 输入返回空切片，三个嵌套模型均为值类型。
func toResaleAdvancedModelsSnapshotResponse(in resaleapp.AdvancedModelsSnapshot) ResaleAdvancedModelsSnapshotResponse {
	// warnings 恒为非 nil 字符串切片，保证 JSON 输出 [] 而不是 null。
	warnings := make([]string, 0, len(in.Warnings))
	warnings = append(warnings, in.Warnings...)
	return ResaleAdvancedModelsSnapshotResponse{
		UnreturnedSales: in.UnreturnedSales,
		RequiredSales:   in.RequiredSales,
		GateReached:     in.GateReached,
		Truncated:       in.Truncated,
		Warnings:        warnings,
		JamesStein:      toResaleJSModelResponse(in.JamesStein),
		MVT:             toResaleMVTModelResponse(in.MVT),
		Kelly:           toResaleKellyModelResponse(in.Kelly),
	}
}

// toResaleBOCPDResponse 把 BOCPD 观察结果转换为响应 DTO，共 13 个字段。
// in 是应用层观察结果；两个中位数由分转为元字符串，int 类型的计数与门限转为 int64。
func toResaleBOCPDResponse(in resaleapp.BOCPDResult) ResaleBOCPDResponse {
	return ResaleBOCPDResponse{
		Keyword:          in.Keyword,
		MinDropBps:       int64(in.MinDropBps),
		TotalBatches:     in.TotalBatches,
		ObservedBatches:  int64(in.ObservedBatches),
		WindowBatchLimit: int64(in.WindowBatchLimit),
		RequiredBatches:  int64(in.RequiredBatches),
		Status:           in.Status,
		ChangeProbBps:    in.ChangeProbBps,
		ReferenceMedian:  resaleapp.FormatCents(in.ReferenceMedianCents),
		LatestMedian:     resaleapp.FormatCents(in.LatestMedianCents),
		DropBps:          in.DropBps,
		Alert:            in.Alert,
		Reason:           in.Reason,
	}
}
