/** BriefRunStatus 是简报运行的已知状态；未知服务端值在适配层保守归为 failed。 */
export type BriefRunStatus = 'running' | 'succeeded' | 'failed' | 'preview';

/** BriefTextSource 表示简报正文由 AI 还是确定性规则生成。 */
export type BriefTextSource = 'ai' | 'rule';

/** BriefTriggerSource 表示简报由定时、手动还是预览操作触发。 */
export type BriefTriggerSource = 'scheduled' | 'manual' | 'preview';

/** JSModelStatus 是 James-Stein 让幅收缩模型的可见状态。 */
export type JSModelStatus = 'locked' | 'ready' | 'insufficient_categories' | 'insufficient_category_samples';

/** MVTModelStatus 是边际价值止损模型的可见状态。 */
export type MVTModelStatus = 'locked' | 'ready' | 'insufficient_turnover';

/** MVTSignalAction 是单件商品的只读止损建议；空串表示模型未给出动作。 */
export type MVTSignalAction = 'liquidate' | 'hold' | '';

/** KellyModelStatus 是分数凯利模型整体的可见状态。 */
export type KellyModelStatus = 'locked' | 'ready' | 'insufficient_category_samples';

/** KellyCategoryStatus 是单个品类凯利观察的可见状态。 */
export type KellyCategoryStatus = 'ready' | 'insufficient_category_samples';

/** BOCPDStatus 是行情变点观察的已知状态。 */
export type BOCPDStatus = 'insufficient_batches' | 'normal' | 'alert';

/** DailyBriefSettings 是服务端确认的每日简报开关与东八区推送时间。 */
export interface DailyBriefSettings {
  /** enabled 表示是否启用每日定时简报。 */
  enabled: boolean;
  /** time 是东八区目标推送时间，格式为 HH:MM。 */
  time: string;
}

/** DailyBriefSettingsInput 是用户保存每日简报设置时提交的表单值。 */
export interface DailyBriefSettingsInput {
  /** enabled 是用户选择的每日定时简报开关。 */
  enabled: boolean;
  /** time 是用户填写的东八区推送时间，格式为 HH:MM。 */
  time: string;
}

/** BriefWindowMetrics 汇总一个半开统计窗口内的经营结果与 AI 用量。 */
export interface BriefWindowMetrics {
  /** saleCount 是窗口内成交且未标记退货的单数。 */
  saleCount: number;
  /** gross 是成交额扣除买入价及有效运费后的窗口毛利，单位为元字符串。 */
  gross: string;
  /** platformFee 是按安全费率夹取后计算的平台服务费合计，单位为元字符串。 */
  platformFee: string;
  /** expectedReturnLoss 是按预期退货损耗率计算的预估损耗，单位为元字符串。 */
  expectedReturnLoss: string;
  /** estimatedNet 是毛利扣除平台费与预估退货损耗后的净利，单位为元字符串。 */
  estimatedNet: string;
  /** windowReturnCount 是窗口内实际发生退货的记录行数。 */
  windowReturnCount: number;
  /** windowReturnLoss 是窗口内实际退货损失合计，单位为元字符串。 */
  windowReturnLoss: string;
  /** actualNet 是毛利扣除平台费与窗口实际退货损失后的净利，单位为元字符串。 */
  actualNet: string;
  /** returnedSaleCount 是窗口内成交且当前已标记退货的单数。 */
  returnedSaleCount: number;
  /** unknownCostSales 是窗口内缺少采购台账关联、成本未知的成交单数。 */
  unknownCostSales: number;
  /** resaleCalls 是窗口内转卖 AI 调用次数。 */
  resaleCalls: number;
  /** resaleFailedCalls 是窗口内转卖 AI 模型调用失败次数，不含预算拦截。 */
  resaleFailedCalls: number;
  /** resaleTotalTokens 是窗口内转卖 AI 的总 token 消耗。 */
  resaleTotalTokens: number;
  /** accountCalls 是窗口内账号级 AI 调用次数。 */
  accountCalls: number;
  /** accountFailedCalls 是窗口内账号级 AI 模型调用失败次数，不含预算拦截。 */
  accountFailedCalls: number;
  /** accountTotalTokens 是窗口内账号级 AI 的总 token 消耗。 */
  accountTotalTokens: number;
}

/** BriefPressureItem 是一条生成简报时的本地压货快照明细。 */
export interface BriefPressureItem {
  /** purchaseId 是采购单主键，仅向所属用户展示。 */
  purchaseId: number;
  /** pressureDays 是商品已压货天数。 */
  pressureDays: number;
  /** thresholdDays 是用户配置的压货提醒阈值天数。 */
  thresholdDays: number;
  /** overDays 是压货天数超出阈值的天数。 */
  overDays: number;
  /** title 是最多保留 80 个字符的商品标题。 */
  title: string;
  /** expectedPrice 是期望售价，单位为元字符串。 */
  expectedPrice: string;
  /** floorPrice 是成本保护底价，单位为元字符串。 */
  floorPrice: string;
  /** suggestedPrice 是规则建议下探后的参考价，单位为元字符串。 */
  suggestedPrice: string;
  /** actualDrop 是相对期望价或底价计算的建议下探金额，单位为元字符串。 */
  actualDrop: string;
  /** reason 是规则生成的压货提示原因。 */
  reason: string;
}

/** BriefReconcileItem 是一条生成简报时的本地对账待办快照。 */
export interface BriefReconcileItem {
  /** id 是对账待办记录主键。 */
  id: number;
  /** caseType 是对账差异类型编码。 */
  caseType: string;
  /** orderId 是平台订单号，仅向所属用户展示且不进入 AI 提示词。 */
  orderId: string;
  /** amount 是对账涉及金额，单位为元字符串。 */
  amount: string;
  /** reason 是最多保留 120 个字符的待核对原因。 */
  reason: string;
  /** updatedAt 是记录最后更新时间，单位为 Unix 秒。 */
  updatedAt: number;
}

/** BriefAccountHealth 是账号数量与运行时状态的只读快照。 */
export interface BriefAccountHealth {
  /** accountTotal 是当前用户名下账号总数。 */
  accountTotal: number;
  /** accountEnabled 是当前用户名下启用的账号数。 */
  accountEnabled: number;
  /** accountDisabled 是当前用户名下禁用的账号数。 */
  accountDisabled: number;
  /** accountOnline 是启用账号中运行时状态为 online 的数量。 */
  accountOnline: number;
  /** accountAuthExpired 是启用账号中凭证已过期的数量。 */
  accountAuthExpired: number;
  /** accountRuntimeOther 是启用账号中其余运行时状态的数量。 */
  accountRuntimeOther: number;
  /** runtimeAvailable 表示运行时状态端口是否返回了可用状态映射。 */
  runtimeAvailable: boolean;
  /** runtimeNote 是运行时状态不可用时的中文说明，正常时为空串。 */
  runtimeNote: string;
}

/** DailyBriefMetrics 是简报正文对应的结构化经营指标与固定口径说明。 */
export interface DailyBriefMetrics {
  /** windowStart 是昨日统计窗口起点（含），单位为 Unix 秒。 */
  windowStart: number;
  /** windowEnd 是昨日统计窗口终点（不含），单位为 Unix 秒。 */
  windowEnd: number;
  /** sevenDayStart 是近 7 日统计窗口起点（含），单位为 Unix 秒。 */
  sevenDayStart: number;
  /** sevenDayEnd 是近 7 日统计窗口终点（不含），单位为 Unix 秒。 */
  sevenDayEnd: number;
  /** runDate 是东八区触发日期，格式为 YYYY-MM-DD。 */
  runDate: string;
  /** statDate 是统计日即昨日日期，格式为 YYYY-MM-DD。 */
  statDate: string;
  /** yesterday 是昨日半开窗口的经营与 AI 用量指标。 */
  yesterday: BriefWindowMetrics;
  /** last7Days 是最近 7 个完整自然日窗口的经营与 AI 用量指标。 */
  last7Days: BriefWindowMetrics;
  /** floorIntentAvailable 恒为 false，表示系统未持久化触底价与高意向评分。 */
  floorIntentAvailable: boolean;
  /** floorIntentNote 是意向计数口径说明，不构成买家清单。 */
  floorIntentNote: string;
  /** taggedConversationCount 是窗口内有非空意向标记的去重会话计数。 */
  taggedConversationCount: number;
  /** pressureEnabled 表示压货提醒阈值是否已启用。 */
  pressureEnabled: boolean;
  /** pressureThresholdDays 是生效的压货天数阈值，未启用时为 0。 */
  pressureThresholdDays: number;
  /** pressureCount 是当前超阈值压货采购单的精确总数。 */
  pressureCount: number;
  /** pressureItems 是最多 10 条压货明细，异常非数组响应在适配层归为空数组。 */
  pressureItems: BriefPressureItem[];
  /** reconcilePendingCount 是待人工核对的对账记录精确总数。 */
  reconcilePendingCount: number;
  /** reconcileItems 是最多 10 条对账待办明细，异常非数组响应归为空数组。 */
  reconcileItems: BriefReconcileItem[];
  /** automationNeedsReviewCount 是需要人工处理的自动化运行数。 */
  automationNeedsReviewCount: number;
  /** automationDeadLetterCount 是处于死信状态的自动化任务数。 */
  automationDeadLetterCount: number;
  /** denoiseDegradedBatches7d 是近 7 日去噪规则降级批次数。 */
  denoiseDegradedBatches7d: number;
  /** accounts 是账号数量与运行时状态快照。 */
  accounts: BriefAccountHealth;
  /** aiBudgetNote 是 AI 预算账本与失败计数的固定口径披露。 */
  aiBudgetNote: string;
}

/** DailyBriefRun 是一条每日简报生成与通知队列受理记录。 */
export interface DailyBriefRun {
  /** id 是运行记录自增主键，预览未落库时为 0。 */
  id: number;
  /** runKey 是运行幂等键，预览固定为 preview。 */
  runKey: string;
  /** runDate 是东八区触发日期，格式为 YYYY-MM-DD。 */
  runDate: string;
  /** triggerSource 是定时、手动或预览触发来源。 */
  triggerSource: BriefTriggerSource;
  /** status 是运行状态，未知值保守归为 failed。 */
  status: BriefRunStatus;
  /** windowStart 是昨日统计窗口起点（含），单位为 Unix 秒。 */
  windowStart: number;
  /** windowEnd 是昨日统计窗口终点（不含），单位为 Unix 秒。 */
  windowEnd: number;
  /** textSource 表示正文由 AI 或规则生成。 */
  textSource: BriefTextSource;
  /** title 是简报标题。 */
  title: string;
  /** body 是完整纯文本简报正文。 */
  body: string;
  /** aiNote 是 AI 降级或合规说明，无异常时为空串。 */
  aiNote: string;
  /** channelCount 是成功提交通知队列受理的目标渠道数。 */
  channelCount: number;
  /** notified 表示是否至少有一个渠道成功提交通知队列。 */
  notified: boolean;
  /** errorKind 是失败分类标签，非 failed 状态通常为空串。 */
  errorKind: string;
  /** attemptCount 是该运行键累计尝试次数，预览为 0。 */
  attemptCount: number;
  /** startedAt 是本轮开始时间，单位为 Unix 秒。 */
  startedAt: number;
  /** finishedAt 是本轮完成时间，单位为 Unix 秒，未完成为 0。 */
  finishedAt: number;
  /** createdAt 是运行记录创建时间，单位为 Unix 秒。 */
  createdAt: number;
  /** updatedAt 是运行记录最后更新时间，单位为 Unix 秒。 */
  updatedAt: number;
}

/** DailyBriefResult 是一次预览或发送操作返回的运行记录及对应指标。 */
export interface DailyBriefResult {
  /** run 是本次生成与通知队列受理记录。 */
  run: DailyBriefRun;
  /** metrics 是本次生成使用的结构化指标。 */
  metrics: DailyBriefMetrics;
}

/** JSCategoryItem 是单个品类的经验贝叶斯让幅收缩观察。 */
export interface JSCategoryItem {
  /** category 是品类名称。 */
  category: string;
  /** sampleCount 是同时具备有效成交价与期望价的让幅观测条数。 */
  sampleCount: number;
  /** totalSales 是该品类全部成交样本行数。 */
  totalSales: number;
  /** rawConcessionBps 是原始平均让幅，单位为万分比，可为负。 */
  rawConcessionBps: number;
  /** shrunkConcessionBps 是经验贝叶斯收缩后的让幅，单位为万分比。 */
  shrunkConcessionBps: number;
  /** returnRateBps 是该品类退货行占比，单位为万分比。 */
  returnRateBps: number;
  /** medianDaysToSell 是 KM 售出中位天数，未达到中位数时为 0。 */
  medianDaysToSell: number;
  /** sellProb30dBps 是该品类 30 日内累计售出概率，单位为万分比。 */
  sellProb30dBps: number;
  /** medianReached 表示 KM 生存曲线是否已降至 0.5 及以下。 */
  medianReached: boolean;
}

/** JSModel 是经验贝叶斯让幅收缩模型的只读结果。 */
export interface JSModel {
  /** status 是模型状态，未知值保守归为 locked。 */
  status: JSModelStatus;
  /** reason 是模型状态的中文说明。 */
  reason: string;
  /** shrinkWeightBps 是组间正部收缩权重，单位为万分比。 */
  shrinkWeightBps: number;
  /** priorMeanConcessionBps 是精度加权先验平均让幅，单位为万分比。 */
  priorMeanConcessionBps: number;
  /** items 是各品类收缩明细，异常非数组响应归为空数组。 */
  items: JSCategoryItem[];
}

/** MVTSignalItem 是单件在售商品的边际价值止损观察信号。 */
export interface MVTSignalItem {
  /** purchaseId 是采购单主键。 */
  purchaseId: number;
  /** pressureDays 是商品已上架天数。 */
  pressureDays: number;
  /** km7dSellProbBps 是 KM 估计的 7 日内售出概率，单位为万分比。 */
  km7dSellProbBps: number;
  /** title 是最多保留 80 个字符的商品标题。 */
  title: string;
  /** category 是商品类目。 */
  category: string;
  /** clearPrice 是用于出清估算的价格，单位为元字符串。 */
  clearPrice: string;
  /** clearProceeds 是立即按出清价卖出后的预估净回款，单位为元字符串。 */
  clearProceeds: string;
  /** expectedNet 是按期望价卖出后的预估净利，单位为元字符串。 */
  expectedNet: string;
  /** expectedHold7dProfit 是继续持有 7 日的期望收益，单位为元字符串。 */
  expectedHold7dProfit: string;
  /** liquidateReinvest7dGain 是立即出清并再投资 7 日的净收益，单位为元字符串。 */
  liquidateReinvest7dGain: string;
  /** marginalAdvantage 是出清再投资相对继续持有的边际收益差，单位为元字符串。 */
  marginalAdvantage: string;
  /** action 是只读建议动作，未给出时为空串。 */
  action: MVTSignalAction;
  /** reason 是建议动作的中文原因说明。 */
  reason: string;
}

/** MVTModel 是边际价值止损模型的只读汇总结果。 */
export interface MVTModel {
  /** status 是模型状态，未知值保守归为 locked。 */
  status: MVTModelStatus;
  /** reason 是模型状态的中文说明。 */
  reason: string;
  /** shopDailyReturnBps 是全店资金周转基准日收益率，单位为万分比，可为负。 */
  shopDailyReturnBps: number;
  /** avgHoldSeconds 是已售样本平均持有时间，单位为秒。 */
  avgHoldSeconds: number;
  /** turnoverSampleCount 是纳入平均持有耗时统计的有效样本条数。 */
  turnoverSampleCount: number;
  /** profitSampleCount 是纳入全店资金收益率统计的有效样本条数。 */
  profitSampleCount: number;
  /** switchCost 是本次计算使用的切换摩擦成本，单位为元字符串。 */
  switchCost: string;
  /** items 是逐件在售候选信号，异常非数组响应归为空数组。 */
  items: MVTSignalItem[];
}

/** KellyCategoryItem 是单个品类的分数凯利仓位观察。 */
export interface KellyCategoryItem {
  /** category 是品类名称。 */
  category: string;
  /** status 是品类凯利状态，未知值保守归为样本不足。 */
  status: KellyCategoryStatus;
  /** sampleCount 是该品类有效资金占用样本条数。 */
  sampleCount: number;
  /** meanReturnBps 是单笔平均净收益率，单位为万分比。 */
  meanReturnBps: number;
  /** volatilityBps 是单笔净收益率标准差，单位为万分比。 */
  volatilityBps: number;
  /** fractionKellyBps 是 0.25 分数凯利比例，范围为 0 至 2500 万分比。 */
  fractionKellyBps: number;
  /** hardCap 是用户配置的单笔硬上限，单位为元字符串。 */
  hardCap: string;
  /** suggestedCap 是分数凯利建议的单笔仓位上限，单位为元字符串。 */
  suggestedCap: string;
  /** reason 是品类级中文说明。 */
  reason: string;
}

/** KellyModel 是分数凯利资金风控模型的只读汇总结果。 */
export interface KellyModel {
  /** status 是模型整体状态，未知值保守归为 locked。 */
  status: KellyModelStatus;
  /** reason 是模型整体状态说明。 */
  reason: string;
  /** hardCapConfigured 表示用户是否配置了正数单笔硬上限。 */
  hardCapConfigured: boolean;
  /** hardCap 是用户配置的单笔硬上限，单位为元字符串。 */
  hardCap: string;
  /** items 是各品类凯利观察明细，异常非数组响应归为空数组。 */
  items: KellyCategoryItem[];
}

/** AdvancedModelsSnapshot 是进阶统计模型的只读观察快照。 */
export interface AdvancedModelsSnapshot {
  /** unreturnedSales 是当前用户未退货成交总笔数。 */
  unreturnedSales: number;
  /** requiredSales 是模型解锁所需未退货成交笔数，固定为 30。 */
  requiredSales: number;
  /** gateReached 表示是否已达到 30 笔未退货成交门槛。 */
  gateReached: boolean;
  /** truncated 表示是否有任一明细样本达到单次读取上限。 */
  truncated: boolean;
  /** warnings 是按固定顺序生成的口径提示，异常非数组响应归为空数组。 */
  warnings: string[];
  /** jamesStein 是经验贝叶斯让幅收缩结果。 */
  jamesStein: JSModel;
  /** mvt 是边际价值止损观察结果。 */
  mvt: MVTModel;
  /** kelly 是分数凯利资金风控观察结果。 */
  kelly: KellyModel;
}

/** BOCPDResult 是一次低频行情变点只读观察结果。 */
export interface BOCPDResult {
  /** keyword 是规范化后的行情关键词。 */
  keyword: string;
  /** minDropBps 是本次生效的最小跌幅门限，单位为万分比。 */
  minDropBps: number;
  /** totalBatches 是该关键词下已持久化的去噪批次精确总数。 */
  totalBatches: number;
  /** observedBatches 是通过有效范围过滤后参与计算的批次数。 */
  observedBatches: number;
  /** windowBatchLimit 是单次窗口读取的最大批次数，固定为 60。 */
  windowBatchLimit: number;
  /** requiredBatches 是进入变点判断所需的最少有效批次数，固定为 15。 */
  requiredBatches: number;
  /** status 是变点观察状态，未知值保守归为批次不足。 */
  status: BOCPDStatus;
  /** changeProbBps 是最新观测发生变点的后验概率，单位为万分比。 */
  changeProbBps: number;
  /** referenceMedian 是最近至多 14 批参考区间的价格中位数，单位为元字符串。 */
  referenceMedian: string;
  /** latestMedian 是最新一批有效价格中位数，单位为元字符串。 */
  latestMedian: string;
  /** dropBps 是最新中位数相对参考中位数的跌幅，单位为万分比，上涨时为负。 */
  dropBps: number;
  /** alert 表示变点概率与最小跌幅门限是否同时达标。 */
  alert: boolean;
  /** reason 是只读观察结论的中文说明。 */
  reason: string;
}
