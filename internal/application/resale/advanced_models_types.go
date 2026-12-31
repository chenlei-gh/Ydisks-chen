package resale

import "context"

// 进阶统计模型硬门槛、样本读取上限、凯利分数与 BOCPD 超参常量；全部模型均为本地只读观察。
const (
	// AdvancedModelMinUnreturnedSales 是解锁四个进阶模型观察所需的未退货成交笔数硬门槛。
	AdvancedModelMinUnreturnedSales = 30
	// AdvancedModelConcessionSampleLimit 是品类让幅收缩单次读取成交样本的最大行数。
	AdvancedModelConcessionSampleLimit = 20000
	// AdvancedModelProfitSampleLimit 是凯利与 MVT 基准收益率读取利润样本的最大行数。
	AdvancedModelProfitSampleLimit = 2000
	// AdvancedModelListedCandidateLimit 是 MVT 读取当前在售候选采购单的最大行数。
	AdvancedModelListedCandidateLimit = 50
	// AdvancedModelLiquidityBranchLimit 是既有 KM 仓储已售分支与右删失分支各自的行数上限（用于边界提示）。
	AdvancedModelLiquidityBranchLimit = 500
	// AdvancedModelMVTHorizonDays 是 MVT 再投资持有期 horizon 天数（7 天）。
	AdvancedModelMVTHorizonDays = 7
	// AdvancedModelMVTDefaultSwitchCostCents 是 MVT 切换/验货摩擦成本默认金额（300 分 = 3 元）。
	AdvancedModelMVTDefaultSwitchCostCents int64 = 300
	// AdvancedModelKellyFractionBps 是分数凯利比例（0.25，对应 2500 bps）。
	AdvancedModelKellyFractionBps = 2500
	// AdvancedModelKellyMaxFractionBps 是凯利仓位占硬上限的最大比例封顶（25%，对应 2500 bps）。
	AdvancedModelKellyMaxFractionBps = 2500

	// BOCPDMinBatches 是触发 BOCPD 变点判断所需的最少有效去噪批次数。
	BOCPDMinBatches = 15
	// BOCPDMaxWindowBatches 是 BOCPD 服务层单次读取的最近去噪批次最大条数。
	BOCPDMaxWindowBatches = 60
	// BOCPDDefaultMinDropBps 是 BOCPD 默认最小跌幅门限（1500 bps = 15%）。
	BOCPDDefaultMinDropBps = 1500
	// BOCPDMinAllowedDropBps 是 BOCPD 允许配置的最小跌幅门限（500 bps = 5%）。
	BOCPDMinAllowedDropBps = 500
	// BOCPDMaxAllowedDropBps 是 BOCPD 允许配置的最大跌幅门限（5000 bps = 50%）。
	BOCPDMaxAllowedDropBps = 5000
	// BOCPDChangeAlertProbBps 是 BOCPD 触发告警所需的最低变点概率（5000 bps = 50%）。
	BOCPDChangeAlertProbBps int64 = 5000
	// BOCPDReferenceBatchCount 是 BOCPD 参考中位数取最新一批之前最近多少批的批次数（14 批）。
	BOCPDReferenceBatchCount = 14
)

// advancedModelKellyMinVariance 是凯利单笔收益率方差下限（0.0025，对应标准差 5%），防止小样本低波动放大仓位。
const advancedModelKellyMinVariance = 0.0025

// AdvancedModelsStore 是四个进阶模型只读观察所需的数据访问端口；全部查询本地 DB，0 MTOP、0 写入。
type AdvancedModelsStore interface {
	// CountUnreturnedSales 返回该用户未退货（returned=0）的成交总笔数。
	// ctx 控制查询生命周期；userID 必须为正数；返回未退货成交总笔数与查询错误。
	CountUnreturnedSales(ctx context.Context, userID int64) (int64, error)
	// ListLiquidityObservations 返回该用户已售（≤500）与右删失（≤500）KM 流动性观测。
	// ctx 控制查询生命周期；userID 必须为正数；nowUnix 为当前 Unix 秒；返回非 nil 观测切片与错误。
	ListLiquidityObservations(ctx context.Context, userID, nowUnix int64) ([]LiquidityRow, error)
	// ListCategoryConcessionSamples 返回最近 limit 条成交让幅样本及该用户全部成交行精确总数。
	// ctx 控制查询生命周期；userID 必须为正数；limit 为行数上限；依次返回非 nil 样本切片、全量成交行数与错误。
	ListCategoryConcessionSamples(ctx context.Context, userID int64, limit int) ([]CategorySaleSample, int64, error)
	// ListSoldProfitSamples 返回最近 limit 条未退货成交利润样本（非 nil 切片）。
	// ctx 控制查询生命周期；userID 必须为正数；limit 为行数上限；返回样本切片与查询错误。
	ListSoldProfitSamples(ctx context.Context, userID int64, limit int) ([]SoldProfitSample, error)
	// ListListedCandidatesForMVT 返回上架最早的 limit 条当前在售候选及当前符合 listed 条件的总数。
	// ctx 控制查询生命周期；userID 必须为正数；nowUnix 为当前 Unix 秒；limit 为行数上限；依次返回非 nil 候选切片、在售总数与错误。
	ListListedCandidatesForMVT(ctx context.Context, userID, nowUnix int64, limit int) ([]ListedCandidateRow, int64, error)
	// GetDenoiseBatchSeries 返回指定关键词的去噪批次精确总数及最近至多 60 批（旧→新顺序，非 nil 切片）。
	// ctx 控制查询生命周期；userID 为本地用户主键；keyword 为已规范化关键词；返回总批次数、按时间升序排列的批次点与错误。
	GetDenoiseBatchSeries(ctx context.Context, userID int64, keyword string) (int64, []DenoiseBatchPoint, error)
}

// CategorySaleSample 是 James-Stein 品类让幅收缩使用的单笔成交样本；金额单位分。
type CategorySaleSample struct {
	// Category 是关联采购单类目（TrimSpace 后为空则跳过该组）。
	Category string
	// AmountCents 是实际成交金额，单位分。
	AmountCents int64
	// ExpectedPriceCents 是期望售价，单位分。
	ExpectedPriceCents int64
	// Returned 表示该成交是否已标记退货；退货行计入 TotalSales 与退货率。
	Returned bool
}

// SoldProfitSample 是一笔未退货成交的资金占用与利润样本；金额单位分。
type SoldProfitSample struct {
	// Category 是关联采购单类目。
	Category string
	// AmountCents 是实际成交金额，单位分。
	AmountCents int64
	// BuyPriceCents 是买入单价，单位分。
	BuyPriceCents int64
	// BuyShippingCents 是买入运费，单位分。
	BuyShippingCents int64
	// SellShippingCents 是卖出运费，单位分；0 时回退到用户默认卖出运费。
	SellShippingCents int64
}

// ListedCandidateRow 是 MVT 观察的一条当前在售候选采购单；金额单位分。
type ListedCandidateRow struct {
	// PurchaseID 是采购单主键。
	PurchaseID int64
	// Title 是商品标题（输出截断到最多 80 个字符）。
	Title string
	// Category 是商品类目（用于匹配 KM 类目售出概率）。
	Category string
	// ListedAtUnix 是上架时间，Unix 秒。
	ListedAtUnix int64
	// ExpectedPriceCents 是期望售价，单位分。
	ExpectedPriceCents int64
	// FloorPriceCents 是成本保护底价，单位分。
	FloorPriceCents int64
	// BuyPriceCents 是买入单价，单位分。
	BuyPriceCents int64
	// BuyShippingCents 是买入运费，单位分。
	BuyShippingCents int64
	// SellShippingCents 是卖出运费，单位分；0 时回退到默认卖出运费。
	SellShippingCents int64
}

// DenoiseBatchPoint 是一个行情去噪批次摘要点；MedianCents 单位分，时间均为 Unix 秒。
type DenoiseBatchPoint struct {
	// MedianCents 是该批保留样本的价格中位数，单位分。
	MedianCents int64
	// LatestSampledAtUnix 是该批样本中最新的采样时间，Unix 秒。
	LatestSampledAtUnix int64
	// CreatedAtUnix 是该摘要批次的写入时间，Unix 秒。
	CreatedAtUnix int64
	// Degraded 表示该批去噪是否发生规则降级。
	Degraded bool
}

// JSCategoryItem 是一个类目的 James-Stein 让幅收缩与 KM 流动性观察结果。
type JSCategoryItem struct {
	// Category 是品类名称（按字典序升序输出）。
	Category string
	// SampleCount 是同时具备有效成交价与期望价的让幅观测条数。
	SampleCount int
	// TotalSales 是该品类全部成交样本行数（含退货与缺期望价行）。
	TotalSales int64
	// RawConcessionBps 是原始平均让幅（万分比，可正可负）。
	RawConcessionBps int64
	// ShrunkConcessionBps 是经验贝叶斯收缩后的让幅（万分比）；K=1 时等于 RawConcessionBps。
	ShrunkConcessionBps int64
	// ReturnRateBps 是该品类退货行占比（万分比）。
	ReturnRateBps int64
	// MedianDaysToSell 是该品类 KM 售出中位天数；未达到中位数时为 0。
	MedianDaysToSell int64
	// MedianReached 表示 KM 生存曲线是否已降至 0.5 及以下。
	MedianReached bool
	// SellProb30DaysBps 是该品类 30 日内累计售出概率（万分比）。
	SellProb30DaysBps int64
}

// JSModelResult 是品类让幅 James-Stein 收缩整体结果。
type JSModelResult struct {
	// Status 是状态闭集：locked、ready、insufficient_categories、insufficient_category_samples。
	Status string
	// Reason 是状态说明（ready 时为空串或固定说明）。
	Reason string
	// ShrinkWeightBps 是组间正部收缩权重 c 的万分比（0..10000）。
	ShrinkWeightBps int64
	// PriorMeanConcessionBps 是精度加权先验均值 mu 的万分比。
	PriorMeanConcessionBps int64
	// Items 是各品类收缩明细（非 nil 切片）。
	Items []JSCategoryItem
}

// MVTSignalItem 是一件在售商品出清再投资与继续持有 7 日的边际收益对比；金额单位分。
type MVTSignalItem struct {
	// PurchaseID 是采购单主键。
	PurchaseID int64
	// Title 是截断到最多 80 字符的商品标题。
	Title string
	// Category 是商品类目。
	Category string
	// PressureDays 是已上架天数（非负整数）。
	PressureDays int
	// KM7DaySellProbBps 是 KM 估计的 7 日内售出概率（万分比）。
	KM7DaySellProbBps int64
	// ClearPriceCents 是用于出清估算的价格（底价优先，其次期望价），单位分。
	ClearPriceCents int64
	// ClearProceedsCents 是立即按出清价卖出后的预估净回款，单位分。
	ClearProceedsCents int64
	// ExpectedNetCents 是按期望价卖出后的预估净利，单位分。
	ExpectedNetCents int64
	// ExpectedHold7dProfitCents 是继续持有 7 日按 KM 售出概率折算的期望收益，单位分。
	ExpectedHold7dProfitCents int64
	// LiquidateReinvest7dGainCents 是立即出清并将回笼资金再投资 7 日的净收益（已扣切换成本），单位分。
	LiquidateReinvest7dGainCents int64
	// MarginalAdvantageCents 是出清再投资净收益减去继续持有期望收益的差值，单位分。
	MarginalAdvantageCents int64
	// Action 是建议动作闭集 liquidate 或 hold（模型未 ready 或不可算时可能为空或 hold）。
	Action string
	// Reason 是给出该动作的中文原因说明。
	Reason string
}

// MVTModelResult 是 MVT 边际价值止损观察整体结果。
type MVTModelResult struct {
	// Status 是状态闭集：locked、ready、insufficient_turnover。
	Status string
	// Reason 是状态说明。
	Reason string
	// ShopDailyReturnBps 是全店资金周转基准日收益率（万分比，可为负）。
	ShopDailyReturnBps int64
	// AvgHoldSeconds 是已售样本平均持有秒数。
	AvgHoldSeconds int64
	// TurnoverSampleCount 是纳入平均持有耗时统计的有效已售观测条数。
	TurnoverSampleCount int
	// ProfitSampleCount 是纳入全店资金收益率统计的有效正买入资金样本条数。
	ProfitSampleCount int
	// SwitchCostCents 是本次计算使用的切换摩擦成本，单位分；未解锁或基准不足时为 0。
	SwitchCostCents int64
	// Items 是逐件在售候选信号（非 nil 切片，仅 Status=ready 时非空）。
	Items []MVTSignalItem
}

// KellyCategoryItem 是一个品类的分数凯利资金比例与建议硬上限观察；金额单位分。
type KellyCategoryItem struct {
	// Category 是品类名称（按字典序升序输出）。
	Category string
	// Status 是品类状态闭集：ready 或 insufficient_category_samples。
	Status string
	// SampleCount 是该品类有效资金占用样本条数。
	SampleCount int
	// MeanReturnBps 是单笔平均净收益率（万分比）。
	MeanReturnBps int64
	// VolatilityBps 是单笔净收益率标准差（万分比，使用 varEff 下限保护后计算）。
	VolatilityBps int64
	// FractionKellyBps 是 0.25 分数凯利比例（万分比，范围 0..2500）。
	FractionKellyBps int64
	// HardCapCents 是用户配置的单笔硬上限 max_buy_price_cents，单位分；未配置为 0。
	HardCapCents int64
	// SuggestedCapCents 是凯利比例建议的单笔仓位金额，单位分；未配置硬上限为 0，样本不足时不压低硬上限。
	SuggestedCapCents int64
	// Reason 是品类级中文说明。
	Reason string
}

// KellyModelResult 是分数凯利风控观察整体结果。
type KellyModelResult struct {
	// Status 是整体状态闭集：locked、ready、insufficient_category_samples。
	Status string
	// Reason 是整体状态说明。
	Reason string
	// HardCapConfigured 表示用户已配置正数的 max_buy_price_cents 硬上限。
	HardCapConfigured bool
	// HardCapCents 是用户配置的硬上限金额，单位分；未配置为 0。
	HardCapCents int64
	// Items 是各品类凯利观察明细（非 nil 切片）。
	Items []KellyCategoryItem
}

// BOCPDResult 是低频在线高斯 BOCPD 变点与跌幅双门限观察结果；金额单位分。
type BOCPDResult struct {
	// Keyword 是规范化后的行情关键词。
	Keyword string
	// MinDropBps 是本次生效的最小跌幅门限（万分比）。
	MinDropBps int
	// TotalBatches 是该用户该关键词下已持久化的去噪批次精确总数。
	TotalBatches int64
	// ObservedBatches 是通过中位数有效范围过滤后参与计算的批次数。
	ObservedBatches int
	// WindowBatchLimit 是单次窗口读取的最大批次数上限（60）。
	WindowBatchLimit int
	// RequiredBatches 是触发变点判断所需的最少有效批次数（15）。
	RequiredBatches int
	// Status 是状态闭集：insufficient_batches、normal、alert。
	Status string
	// ChangeProbBps 是恰在最新观测发生变点的后验概率（万分比，0..10000）。
	ChangeProbBps int64
	// ReferenceMedianCents 是参考区间（最新一批之前最近至多 14 批）中位数，单位分。
	ReferenceMedianCents int64
	// LatestMedianCents 是最新一批有效中位数，单位分。
	LatestMedianCents int64
	// DropBps 是最新中位数相对参考中位数的跌幅（万分比，上涨时为负）。
	DropBps int64
	// Alert 表示是否同时满足变点概率门限与最小跌幅门限。
	Alert bool
	// Reason 是中文结论说明。
	Reason string
}

// AdvancedModelsSnapshot 是 30 单硬门槛下四个模型中前三个（JS、MVT、凯利）的只读快照。
type AdvancedModelsSnapshot struct {
	// UnreturnedSales 是当前用户未退货成交总笔数。
	UnreturnedSales int64
	// RequiredSales 是解锁门槛笔数（固定 30）。
	RequiredSales int64
	// GateReached 表示是否已达到 30 笔未退货成交门槛。
	GateReached bool
	// Truncated 表示是否有任一明细样本命中单次读取上限而被截断。
	Truncated bool
	// Warnings 是按固定顺序生成的口径提示（非 nil 切片，末尾恒含只读声明）。
	Warnings []string
	// JamesStein 是经验贝叶斯让幅收缩结果。
	JamesStein JSModelResult
	// MVT 是边际价值止损观察结果。
	MVT MVTModelResult
	// Kelly 是分数凯利资金风控观察结果。
	Kelly KellyModelResult
}
