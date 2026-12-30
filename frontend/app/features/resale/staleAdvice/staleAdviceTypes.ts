/** StaleManagedCircuit 是账号维度的托管熔断 UI 模型；时间为 Unix 秒，0 表示未发生。 */
export interface StaleManagedCircuit {
  /** cookieId 是熔断所属的平台账号标识。 */
  cookieId: string;
  /** circuitOpen 为 true 表示该账号托管熔断仍处于打开状态，禁止自动改价。 */
  circuitOpen: boolean;
  /** reason 是最近一次熔断或复位的中文原因摘要。 */
  reason: string;
  /** triggerPurchaseId 是触发熔断的采购单主键；非采购单触发时为 0。 */
  triggerPurchaseId: number;
  /** trippedAt 是最近一次熔断时间（Unix 秒）；未熔断为 0。 */
  trippedAt: number;
  /** resetAt 是最近一次人工复位时间（Unix 秒）；未复位过为 0。 */
  resetAt: number;
  /** updatedAt 是熔断记录最近更新时间（Unix 秒）。 */
  updatedAt: number;
}

/** StaleManagedSettings 是托管改价全局设置与账号熔断列表的 UI 模型。 */
export interface StaleManagedSettings {
  /** enabled 是白名单托管改价全局开关；默认 false。 */
  enabled: boolean;
  /** circuits 是各账号持久熔断状态列表；服务端空列表归一为 []，绝不保留 null。 */
  circuits: StaleManagedCircuit[];
}

/** StaleManagedPolicy 是单品托管白名单策略 UI 模型；金额全部保持元字符串。 */
export interface StaleManagedPolicy {
  /** id 是托管白名单策略主键。 */
  id: number;
  /** purchaseId 是关联采购单主键。 */
  purchaseId: number;
  /** cookieId 是商品所属平台账号标识。 */
  cookieId: string;
  /** itemId 是平台在售商品标识。 */
  itemId: string;
  /** title 是采购单商品标题。 */
  title: string;
  /** minPrice 是单品设定的最低托管价（元字符串）。 */
  minPrice: string;
  /** currentPrice 是当前三级回退参考价（元字符串）。 */
  currentPrice: string;
  /** floorPrice 是采购单当前冻结成本底价（元字符串）。 */
  floorPrice: string;
  /** effectiveFloor 是有效底价 max(冻结成本底价, 单品最低托管价)（元字符串）。 */
  effectiveFloor: string;
  /** maxSingleDropBps 是单次最大降幅基点（100 表示 1%）。 */
  maxSingleDropBps: number;
  /** minIntervalDays 是同一商品两次托管改价的最小间隔天数。 */
  minIntervalDays: number;
  /** enabled 表示该单品是否启用托管白名单。 */
  enabled: boolean;
  /** circuitOpen 表示该商品所属账号当前是否处于托管熔断状态。 */
  circuitOpen: boolean;
  /** polishEnabled 表示所属账号是否开启自动擦亮（只读展示）。 */
  polishEnabled: boolean;
  /** lastPolishAt 是最近擦亮时间（Unix 秒）；从未擦亮为 0。 */
  lastPolishAt: number;
  /** lastPolishDate 是最近擦亮日期文本（YYYY-MM-DD）；无记录为空串。 */
  lastPolishDate: string;
  /** createdAt 是策略首次创建时间（Unix 秒）。 */
  createdAt: number;
  /** updatedAt 是策略最近更新时间（Unix 秒）。 */
  updatedAt: number;
}

/** StaleManagedPolicyInput 是新增或更新单品托管白名单的 UI 输入；由适配器转为 snake_case 请求体。 */
export interface StaleManagedPolicyInput {
  /** purchaseId 是目标采购单主键。 */
  purchaseId: number;
  /** minPrice 是单品最低托管价（元字符串）。 */
  minPrice: string;
  /** maxSingleDropBps 是单次最大降幅基点（1–500）。 */
  maxSingleDropBps: number;
  /** minIntervalDays 是最小改价间隔天数（1–30）。 */
  minIntervalDays: number;
  /** enabled 显式指定该单品是否启用托管。 */
  enabled: boolean;
}

/** StaleManagedRunStatus 是托管单轮执行的四类结果状态。 */
export type StaleManagedRunStatus = 'applied' | 'rejected' | 'uncertain' | 'skipped';

/** StaleManagedRunResult 是一轮托管检查的执行结果 UI 模型。 */
export interface StaleManagedRunResult {
  /** startedAt 是本轮托管检查开始时间（Unix 秒）。 */
  startedAt: number;
  /** finishedAt 是本轮托管检查结束时间（Unix 秒）。 */
  finishedAt: number;
  /** attempted 表示本轮是否真正进入平台改价链路。 */
  attempted: boolean;
  /** scannedPolicies 是本轮预筛检查过的启用白名单策略数量。 */
  scannedPolicies: number;
  /** skippedLocal 是本轮因本地闸门跳过的启用策略数量。 */
  skippedLocal: number;
  /** policyId 是本轮处理或最后尝试的策略主键；未选中为 0。 */
  policyId: number;
  /** purchaseId 是本轮处理或最后尝试的采购单主键；未选中为 0。 */
  purchaseId: number;
  /** cookieId 是本轮处理商品的账号标识；未选中为空串。 */
  cookieId: string;
  /** itemId 是本轮处理商品的平台标识；未选中为空串。 */
  itemId: string;
  /** status 是本轮结果状态：applied 生效、rejected 拒绝、uncertain 不确定已熔断、skipped 本地跳过。 */
  status: StaleManagedRunStatus;
  /** targetPrice 是本轮计算或计划执行的目标价（元字符串）。 */
  targetPrice: string;
  /** beforePrice 是平台确认改价前售价（元字符串）。 */
  beforePrice: string;
  /** afterPrice 是平台确认改价后售价（元字符串）。 */
  afterPrice: string;
  /** reason 是本轮中文原因摘要。 */
  reason: string;
  /** circuitTripped 为 true 表示本轮触发了账号托管熔断。 */
  circuitTripped: boolean;
  /** notified 表示本轮是否已向通知端口提交发送请求。 */
  notified: boolean;
}

/** StaleLadderRung 是调价阶梯中单档建议的 UI 模型。 */
export interface StaleLadderRung {
  /** level 是阶梯档位序号（1 起）。 */
  level: number;
  /** afterDays 是相对当前压货天数建议等待的天数。 */
  afterDays: number;
  /** targetPrice 是本档建议目标价（元字符串）。 */
  targetPrice: string;
  /** discountBps 是相对参考价的目标累计降幅基点。 */
  discountBps: number;
  /** floorHit 为 true 表示本档已触底有效底价。 */
  floorHit: boolean;
}

/** StaleLadderAdvice 是滞销调价参谋结果的 UI 模型；仅由手动点击生成，绝不触发平台改价或擦亮。 */
export interface StaleLadderAdvice {
  /** purchaseId 是采购单主键。 */
  purchaseId: number;
  /** referencePrice 是参考价（元字符串）。 */
  referencePrice: string;
  /** floorPrice 是冻结成本底价（元字符串）。 */
  floorPrice: string;
  /** effectiveFloor 是有效底价（元字符串）。 */
  effectiveFloor: string;
  /** anchorPrice 是经买家出价软校准后的起算锚点价（元字符串）。 */
  anchorPrice: string;
  /** sampleCount 是去噪后参与阶梯计算的有效行情样本数。 */
  sampleCount: number;
  /** buyerMaxOffer 是本地买家消息提取的最高明确出价（元字符串），"0.00" 表示未识别。 */
  buyerMaxOffer: string;
  /** pressureDays 是当前已压货天数。 */
  pressureDays: number;
  /** mode 是阶梯模式：robust_ladder 鲁棒分位阶梯，fallback_ladder 冷启动回退阶梯。 */
  mode: 'robust_ladder' | 'fallback_ladder';
  /** canReprice 为 false 表示参考价不高于有效底价，当前没有可降价空间。 */
  canReprice: boolean;
  /** rungs 是建议阶梯档位列表，非 null 数组。 */
  rungs: StaleLadderRung[];
  /** polishEnabled 表示所属账号是否开启自动擦亮（只读）。 */
  polishEnabled: boolean;
  /** lastPolishAt 是最近擦亮时间（Unix 秒）；从未擦亮为 0。 */
  lastPolishAt: number;
  /** lastPolishDate 是最近擦亮日期文本；无记录为空串。 */
  lastPolishDate: string;
  /** summary 是可直接展示的调价建议说明。 */
  summary: string;
  /** textSource 是建议说明文本来源：ai 模型生成，rule 本地规则。 */
  textSource: 'ai' | 'rule';
  /** aiNote 是 AI 降级或边界说明；无特殊说明为空串。 */
  aiNote: string;
}

/** StaleCopyAdvice 是换题文案建议 UI 模型；只供人工复制，不提供任何平台写回入口。 */
export interface StaleCopyAdvice {
  /** purchaseId 是采购单主键。 */
  purchaseId: number;
  /** title 是建议标题，供人工复制。 */
  title: string;
  /** description 是建议描述正文，逐字保留原瑕疵说明。 */
  description: string;
  /** originalTitle 是商品当前上架原标题。 */
  originalTitle: string;
  /** originalFlaw 是必须原样保留的瑕疵事实文本。 */
  originalFlaw: string;
  /** flawPreserved 表示建议描述是否完整保留了原瑕疵说明。 */
  flawPreserved: boolean;
  /** textSource 是整卡文本来源：ai 模型生成，rule 本地规则回退。 */
  textSource: 'ai' | 'rule';
  /** aiNote 是 AI 降级说明；无降级为空串。 */
  aiNote: string;
  /** writebackAvailable 表示平台标题/描述写回是否开放；恒为 false。 */
  writebackAvailable: boolean;
  /** buyerTopicCount 是汇总进入提示词的买家高频提问主题条数。 */
  buyerTopicCount: number;
}
