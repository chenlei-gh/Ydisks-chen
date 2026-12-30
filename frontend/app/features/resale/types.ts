import type { LibraryImageIDPickerComponent } from '../../../shared/ui/imageSource';
import type { ResaleLocationPickerComponent } from '../../../shared/ui/resaleLocation';

/** ResalePurchaseStatus 是采购单在台账中的生命周期状态，取值与后端契约枚举逐值一致。 */
export type ResalePurchaseStatus = 'pending_inspect' | 'inspected' | 'listed' | 'sold' | 'returned' | 'abandoned';

/** ResalePurchase 是采购台账页面使用的服务端模型；金额保留服务端给出的元字符串，页面不重算。 */
export interface ResalePurchase {
  /** id 是采购单主键。 */
  id: number;
  /** sourceItemId 是原卖家商品标识，无法获取时为空串。 */
  sourceItemId: string;
  /** sourceUrl 是原商品链接，仅作为人工核对依据。 */
  sourceUrl: string;
  /** title 是买入时记录的商品标题。 */
  title: string;
  /** category 是类目文本。 */
  category: string;
  /** conditionNote 是成色备注。 */
  conditionNote: string;
  /** accessories 是配件清单。 */
  accessories: string;
  /** buyPrice 是买入价，单位为元，不含运费。 */
  buyPrice: string;
  /** buyShipping 是买入运费，单位为元。 */
  buyShipping: string;
  /** sellShipping 是本单卖出运费，单位为元；"0.00" 表示沿用成本参数默认值。 */
  sellShipping: string;
  /** targetProfit 是本单目标毛利，单位为元；"0.00" 表示沿用成本参数默认值。 */
  targetProfit: string;
  /** expectedPrice 是预期售价，单位为元；"0.00" 表示尚未校准。 */
  expectedPrice: string;
  /** floorPrice 是服务端按成本参数冻结的最低售价，单位为元；页面只展示，不重算。 */
  floorPrice: string;
  /** status 是采购单当前生命周期状态。 */
  status: ResalePurchaseStatus;
  /** listedCookieId 是上架账号标识，未上架时为空串。 */
  listedCookieId: string;
  /** listedItemId 是上架后的平台商品标识，AI 议价靠它反查底价。 */
  listedItemId: string;
  /** boughtAt 是买入时间（Unix 秒），0 表示未填写。 */
  boughtAt: number;
  /** listedAt 是实际成功上架时间（Unix 秒）；0 表示未上架或迁移前上架的历史行，调用方不能通过请求指定。 */
  listedAt: number;
  /** candidateId 是来源选品池候选主键；0 表示手工建立或迁移前的历史行。该字段由候选转采购闭环写入，草稿不提交它。 */
  candidateId: number;
  /** createdAt 是记录创建时间（Unix 秒）。 */
  createdAt: number;
  /** updatedAt 是最近更新时间（Unix 秒）。 */
  updatedAt: number;
}

/** ResalePurchaseDraft 是采购单编辑器提交的草稿；底价不在草稿中，由服务端冻结。 */
export interface ResalePurchaseDraft {
  /** sourceItemId 是原卖家商品标识，可留空。 */
  sourceItemId: string;
  /** sourceUrl 是原商品链接，仅作为人工核对依据。 */
  sourceUrl: string;
  /** title 是商品标题，必填。 */
  title: string;
  /** category 是类目文本。 */
  category: string;
  /** conditionNote 是成色备注。 */
  conditionNote: string;
  /** accessories 是配件清单。 */
  accessories: string;
  /** buyPrice 是买入价，单位为元，不含运费。 */
  buyPrice: string;
  /** buyShipping 是买入运费，单位为元。 */
  buyShipping: string;
  /** sellShipping 是本单卖出运费，单位为元；空串表示沿用成本参数默认值。 */
  sellShipping: string;
  /** targetProfit 是本单目标毛利，单位为元；空串表示沿用成本参数默认值。 */
  targetProfit: string;
  /** expectedPrice 是预期售价，单位为元；空串表示尚未校准。 */
  expectedPrice: string;
  /** status 是采购单状态；空串表示使用默认的待验货。 */
  status: ResalePurchaseStatus | '';
  /** listedCookieId 是上架账号标识，未上架时为空串。 */
  listedCookieId: string;
  /** listedItemId 是上架后的平台商品标识，未上架时为空串。 */
  listedItemId: string;
  /** boughtAt 是买入时间（Unix 秒），0 表示未填写。 */
  boughtAt: number;
}

/** ResaleCostSettings 是成本参数页面使用的服务端模型；费率单位为万分比，金额单位为元。 */
export interface ResaleCostSettings {
  /** platformFeeBps 是平台服务费率，单位为万分比（100 表示 1%）。 */
  platformFeeBps: number;
  /** returnLossBps 是退货损耗率，单位为万分比（100 表示 1%）。 */
  returnLossBps: number;
  /** defaultSellShipping 是默认卖出运费，单位为元。 */
  defaultSellShipping: string;
  /** defaultTargetProfit 是默认目标毛利，单位为元。 */
  defaultTargetProfit: string;
  /** pressureDays 是压货天数阈值，超过则给出降价建议；0 表示不提醒。 */
  pressureDays: number;
  /** allowedCategories 是四层筛选的类目白名单；空数组表示不限制，匹配语义为精确相等。 */
  allowedCategories: string[];
  /** bannedBrandKeywords 是品牌黑名单关键词；空数组表示不限制，匹配语义为子串包含。 */
  bannedBrandKeywords: string[];
  /** requireQualified 是需资质类目关键词；空数组表示不限制，命中即不买。 */
  requireQualified: string[];
  /** virtualKeywords 是虚拟与服务类关键词；空数组表示不限制，命中即不买。 */
  virtualKeywords: string[];
  /** maxBuyPrice 是单件买入金额上限，单位为元；"0.00" 表示不限制。 */
  maxBuyPrice: string;
  /** minProfit 是最低可接受毛利，单位为元；"0.00" 表示只用默认目标毛利。 */
  minProfit: string;
  /** updatedAt 是最近更新时间（Unix 秒）；从未保存过时为 0。 */
  updatedAt: number;
}

/** ResaleCostSettingsDraft 是成本参数表单提交的草稿；费率仍为万分比整数。 */
export interface ResaleCostSettingsDraft {
  /** platformFeeBps 是平台服务费率，单位为万分比（100 表示 1%）。 */
  platformFeeBps: number;
  /** returnLossBps 是退货损耗率，单位为万分比（100 表示 1%）。 */
  returnLossBps: number;
  /** defaultSellShipping 是默认卖出运费，单位为元。 */
  defaultSellShipping: string;
  /** defaultTargetProfit 是默认目标毛利，单位为元。 */
  defaultTargetProfit: string;
  /** pressureDays 是压货天数阈值，单位为天；0 表示关闭压货提醒。 */
  pressureDays: number;
  /** allowedCategories 是四层筛选的类目白名单；空数组表示不限制，匹配语义为精确相等。 */
  allowedCategories: string[];
  /** bannedBrandKeywords 是品牌黑名单关键词；空数组表示不限制，匹配语义为子串包含。 */
  bannedBrandKeywords: string[];
  /** requireQualified 是需资质类目关键词；空数组表示不限制，命中即不买。 */
  requireQualified: string[];
  /** virtualKeywords 是虚拟与服务类关键词；空数组表示不限制，命中即不买。 */
  virtualKeywords: string[];
  /** maxBuyPrice 是单件买入金额上限，单位为元；空串表示不限制。 */
  maxBuyPrice: string;
  /** minProfit 是最低可接受毛利，单位为元；空串表示只用默认目标毛利。 */
  minProfit: string;
}

/** RESALE_STATUS_LABELS 保存状态到中文标签的固定映射，供列表与筛选共用。 */
export const RESALE_STATUS_LABELS: Readonly<Record<ResalePurchaseStatus, string>> = {
  pending_inspect: '待验货',
  inspected: '已验货',
  listed: '已上架',
  sold: '已售出',
  returned: '已退回',
  abandoned: '已放弃',
};

/** RESALE_STATUS_OPTIONS 保存筛选下拉使用的状态顺序，与台账生命周期顺序一致。 */
export const RESALE_STATUS_OPTIONS: readonly ResalePurchaseStatus[] = ['pending_inspect', 'inspected', 'listed', 'sold', 'returned', 'abandoned'];

/** emptyResalePurchaseDraft 返回一份可直接编辑的新建采购单草稿。 */
export const emptyResalePurchaseDraft = (): ResalePurchaseDraft => ({
  sourceItemId: '',
  sourceUrl: '',
  title: '',
  category: '',
  conditionNote: '',
  accessories: '',
  buyPrice: '',
  buyShipping: '',
  sellShipping: '',
  targetProfit: '',
  expectedPrice: '',
  status: 'pending_inspect',
  listedCookieId: '',
  listedItemId: '',
  boughtAt: 0,
});

/** emptyResaleCostSettingsDraft 返回一份零值成本参数草稿，对应从未保存过的用户。 */
export const emptyResaleCostSettingsDraft = (): ResaleCostSettingsDraft => ({
  platformFeeBps: 0,
  returnLossBps: 0,
  defaultSellShipping: '0.00',
  defaultTargetProfit: '0.00',
  pressureDays: 0,
  allowedCategories: [],
  bannedBrandKeywords: [],
  requireQualified: [],
  virtualKeywords: [],
  maxBuyPrice: '',
  minProfit: '',
});

/** ResaleMarketSample 是行情样本页面使用的服务端模型；金额保留服务端元字符串，卖家标识与详情链接只供人工核对。 */
export interface ResaleMarketSample {
  /** id 是样本主键；服务端返回的样本必然已落库，因此恒为正数。 */
  id: number;
  /** keyword 是触发本次搜索的关键词；同一关键词只保留最近一次搜索结果。 */
  keyword: string;
  /** category 是平台类目文本；平台给不出时为空串。 */
  category: string;
  /** itemId 是平台商品标识；平台未返回时为空串。 */
  itemId: string;
  /** title 是商品标题；平台裁剪时允许为空。 */
  title: string;
  /** price 是在售价，单位为元；"0.00" 表示平台未给出价格，不得当成免费。 */
  price: string;
  /** shipping 是运费，单位为元；"0.00" 表示包邮或运费未知，是否包邮以 freeShipping 为准。 */
  shipping: string;
  /** freeShipping 表示平台是否标注包邮。 */
  freeShipping: boolean;
  /** wantCount 是「想要」人数，反映在售热度。 */
  wantCount: number;
  /** soldCount 是已售数量，反映该关键词下的成交活跃度。 */
  soldCount: number;
  /** conditionText 是平台成色文本，例如「全新」「几乎全新」。 */
  conditionText: string;
  /** sellerId 是卖家公开标识，仅供人工核对。 */
  sellerId: string;
  /** detailUrl 是商品详情页地址，仅供人工核对，不参与任何自动化流程。 */
  detailUrl: string;
  /** imageUrl 是商品主图地址。 */
  imageUrl: string;
  /** sampledAt 是采样时间（Unix 秒），由服务端写成本次搜索的发起时刻。 */
  sampledAt: number;
  /** createdAt 是样本入库时间（Unix 秒）。 */
  createdAt: number;
}

/** ResaleMarketStats 是行情统计页面使用的服务端模型；包邮占比单位为万分比。 */
export interface ResaleMarketStats {
  /** sampleCount 是参与统计的样本数；0 表示暂无行情，此时任何价格都不可用于定价。 */
  sampleCount: number;
  /** medianPrice 是在售价中位数，单位为元；预期售价以它为基准。 */
  medianPrice: string;
  /** p25Price 是 25 分位价，单位为元；仅供展示与分布判断。 */
  p25Price: string;
  /** p75Price 是 75 分位价，单位为元；仅供展示与分布判断。 */
  p75Price: string;
  /** minPrice 是最低在售价，单位为元。 */
  minPrice: string;
  /** maxPrice 是最高在售价，单位为元。 */
  maxPrice: string;
  /** freeShippingRateBps 是包邮样本占比，单位为万分比（10000 表示 100%）。 */
  freeShippingRateBps: number;
}

/** ResaleMarketSearchResult 是一次手动行情搜索的完整结果；hasMore 仅供展示，服务端永不自动翻页。 */
export interface ResaleMarketSearchResult {
  /** keyword 是规范化后的搜索关键词。 */
  keyword: string;
  /** samples 是本次搜索落库的在售商品；无结果时为空数组。 */
  samples: ResaleMarketSample[];
  /** stats 是落库后重新聚合的行情统计，保证与库内样本一致。 */
  stats: ResaleMarketStats;
  /** totalCount 是平台给出的命中总数，仅用于展示；平台未提供时为 0。 */
  totalCount: number;
  /**
   * totalCountProvided 表示平台是否真的给出了命中总数。
   * 为 false 时 totalCount 的 0 只代表「平台未提供」，展示层不得把它渲染成「平台命中 0 条」，
   * 否则用户会把协议字段缺失误读成市场确实没有在售商品。
   */
  totalCountProvided: boolean;
  /** hasMore 表示平台是否还有后续页，仅用于展示；前端不得据此自动翻页。 */
  hasMore: boolean;
}

/** ResaleParsedCandidate 是 AI 从整段原文拆出的结构化字段；不含任何真伪或真实成色结论。 */
export interface ResaleParsedCandidate {
  /** category 是类目文本，来自模型对原文的归类，不保证与平台类目一致。 */
  category: string;
  /** brand 是品牌文本；原文未提及时为空串。 */
  brand: string;
  /** model 是型号文本；原文未提及时为空串，此时筛选无法按关键词校准行情。 */
  model: string;
  /** condition 是成色原文摘录，只保留卖家措辞。 */
  condition: string;
  /** accessories 是配件清单原文摘录。 */
  accessories: string;
  /** freeShipping 表示卖家是否标注包邮；false 可能只是无法识别，必须人工核对。 */
  freeShipping: boolean;
  /** askPrice 是卖家要价，单位为元；"0.00" 表示无法识别，不代表免费。 */
  askPrice: string;
  /** askShipping 是卖家收取的运费，单位为元；包邮或无法识别时为 "0.00"。 */
  askShipping: string;
  /** sourceItemId 是文本中出现的商品标识；无法识别时为空串。 */
  sourceItemId: string;
  /** sourceUrl 是文本中出现的商品链接，仅供人工核对。 */
  sourceUrl: string;
  /** confidence 是解析字段名到置信标记的映射，取值 high / medium / low；尚未解析时为空对象。 */
  confidence: Record<string, string>;
  /** notes 是待人工核对提示，例如解析降级原因、字段缺失；尚未解析时为空数组。 */
  notes: string[];
}

/** ResaleCandidateDecision 是候选的筛选结论；空串表示尚未筛选或结论已被清空。 */
export type ResaleCandidateDecision = 'buy' | 'watch' | 'pass' | '';

/**
 * ResaleRiskFlag 是卖家原文命中的单条红旗信号。
 * 红旗是「请人工复核」的提醒，不是真伪结论也不是验货替代品；它由确定性规则产生，与 AI 解析成败无关。
 */
export interface ResaleRiskFlag {
  /** ruleId 是命中规则的稳定标识；前端据此做稳定文案与去重，增删规则时不得复用已废弃的取值。 */
  ruleId: string;
  /** name 是红旗类别的中文名称，例如「高运费陷阱」。 */
  name: string;
  /** excerpt 是命中的原文摘录（不超过 120 字符），恒为 rawText 的连续子串，原样来自原文、不改写、不由模型生成。 */
  excerpt: string;
}

/** ResaleCandidate 是选品池中的一条候选；原文是唯一事实来源，解析结果只是辅助。 */
export interface ResaleCandidate {
  /** id 是候选主键。 */
  id: number;
  /** rawText 是使用者粘贴的整段原文，是候选的唯一事实来源。 */
  rawText: string;
  /** parsed 是 AI 解析结果；解析降级时字段保持零值并在 notes 里标注。 */
  parsed: ResaleParsedCandidate;
  /** decision 是最新筛选结论；未筛选时为空串。 */
  decision: ResaleCandidateDecision;
  /** resaleFloorCents 是使用者人工录入的回收底价，单位为分；0 表示未录入，不等于零元，也不参与任何定价或筛选判定。 */
  resaleFloorCents: number;
  /** resaleFloorSource 是回收底价的来源说明（线下询价、经验值等）；空串表示未录入。 */
  resaleFloorSource: string;
  /** riskFlags 是卖家原文命中的红旗信号；无红旗时恒为空数组。红旗只提示人工复核，绝不构成真伪结论。 */
  riskFlags: ResaleRiskFlag[];
  /**
   * duplicateOf 是与本候选构成重复的既有候选主键。
   * 列表与单条响应恒为空数组，只有录入响应会填充；重复提示不落库、不阻断录入，仅强提醒使用者。
   */
  duplicateOf: number[];
  /** createdAt 是记录创建时间（Unix 秒）。 */
  createdAt: number;
  /** updatedAt 是最近更新时间（Unix 秒）。 */
  updatedAt: number;
}

/** ResaleScreeningLayer 是四层筛选中单层留痕；金额单位为元，可为负。 */
export interface ResaleScreeningLayer {
  /** layer 是层名：hard_filter / expected_price / max_bid / liquidity。 */
  layer: string;
  /** passed 表示该层是否通过。 */
  passed: boolean;
  /** reason 是可直接展示的中文判定理由。 */
  reason: string;
  /** value 是该层算出的关键金额，单位为元；"0.00" 表示该层未产出，负值表示连零元买入都无法覆盖成本。 */
  value: string;
}

/**
 * ResaleScreeningEntry 是带候选主键的筛选结论，用于批量筛选。
 * 批量响应已按日均毛利降序重排，主键是把结论对应回具体候选的唯一依据；不可比较的条目排在末尾。
 */
export interface ResaleScreeningEntry {
  /** candidateId 是该结论所属的候选主键。 */
  candidateId: number;
  /** result 是该候选的四层筛选完整结论；形状与单条筛选完全一致。 */
  result: ResaleScreeningResult;
}

/** ResaleScreeningResult 是单条候选四层筛选的完整结论；calibrated 为 false 时预期售价不可信。 */
export interface ResaleScreeningResult {
  /** decision 是最终建议，取值 buy / watch / pass。 */
  decision: ResaleCandidateDecision;
  /** layers 是四层留痕，顺序固定为硬过滤、预期售价、最高可出价、流动性。 */
  layers: ResaleScreeningLayer[];
  /** expectedPrice 是估出的预期售价，单位为元；未校准时为 "0.00"。 */
  expectedPrice: string;
  /** calibrated 表示预期售价是否有行情校准；false 时页面必须显式标记未校准。 */
  calibrated: boolean;
  /** maxBid 是最高可出价，单位为元；无法覆盖成本时为 "0.00"。 */
  maxBid: string;
  /** estimatedProfit 是预估毛利，单位为元，可为负。 */
  estimatedProfit: string;
  /** profitPerDay 是毛利除以压货天数，单位为元/天；压货天数未知时为 "0.00"。 */
  profitPerDay: string;
  /** pressureDays 是预估压货天数；未知时为 0。 */
  pressureDays: number;
  /** warnings 是可直接展示的中文警示；无警示时为空数组。 */
  warnings: string[];
}

/** ResaleAccountOption 是行情搜索账号下拉使用的非敏感账号摘要；不含任何凭证字段。 */
export interface ResaleAccountOption {
  /** id 是闲鱼账号标识，搜索请求按它指定执行账号。 */
  id: string;
  /** nickname 是账号昵称，用于下拉展示；平台未返回时为空串。 */
  nickname: string;
  /** username 是账号名，昵称为空时作为展示回退。 */
  username: string;
  /** enabled 表示账号当前是否启用；停用账号仍可展示但不应作为默认选择。 */
  enabled: boolean;
  /** hasCookie 表示账号是否已持有可用凭证；没有凭证的账号无法执行平台搜索。 */
  hasCookie: boolean;
}

/** RESALE_DECISION_LABELS 保存筛选结论到中文标签的固定映射，供候选列表与筛选结论共用。 */
export const RESALE_DECISION_LABELS: Readonly<Record<ResaleCandidateDecision, string>> = {
  buy: '建议买',
  watch: '观察',
  pass: '不买',
  '': '未筛选',
};

/** RESALE_DECISION_OPTIONS 保存结论选择器使用的可选结论顺序；空串表示清空结论。 */
export const RESALE_DECISION_OPTIONS: readonly ResaleCandidateDecision[] = ['buy', 'watch', 'pass', ''];

/** RESALE_SCREENING_LAYER_LABELS 保存四层筛选层名到中文标签的固定映射；未知层名由调用方回落到原始标识。 */
export const RESALE_SCREENING_LAYER_LABELS: Readonly<Record<string, string>> = {
  hard_filter: '硬过滤',
  expected_price: '预期售价',
  max_bid: '最高可出价',
  liquidity: '流动性',
};

/** RESALE_CONFIDENCE_FIELD_LABELS 保存解析字段名到中文标签的固定映射；键名与解析提示词约定的字段名一致。 */
export const RESALE_CONFIDENCE_FIELD_LABELS: Readonly<Record<string, string>> = {
  category: '类目',
  brand: '品牌',
  model: '型号',
  condition: '成色',
  accessories: '配件',
  freeShipping: '包邮',
  askPriceYuan: '要价',
  askShippingYuan: '运费',
  sourceItemID: '商品标识',
  sourceURL: '商品链接',
};

/** RESALE_CONFIDENCE_LEVEL_LABELS 保存置信标记到中文标签的固定映射；未知标记由调用方回落到原始取值。 */
export const RESALE_CONFIDENCE_LEVEL_LABELS: Readonly<Record<string, string>> = {
  high: '高',
  medium: '中',
  low: '低',
};

/** RESALE_RAW_TEXT_MAX_CHARS 是候选原文的字符上限，与服务端校验一致，用于在提交前给出可理解的提示。 */
export const RESALE_RAW_TEXT_MAX_CHARS = 20000;

/** RESALE_FLOOR_SOURCE_MAX_CHARS 是回收底价来源说明的字符上限，与服务端截断长度和 mysql 迁移的 VARCHAR(64) 保持一致。 */
export const RESALE_FLOOR_SOURCE_MAX_CHARS = 64;

/** ResaleInspectionResult 是验货结论；只有 pass 允许生成与发布上架草稿，不存在「未知即通过」的第三种取值。 */
export type ResaleInspectionResult = 'pass' | 'fail';

/** ResaleInspection 是验货记录页面使用的服务端模型；记录只能追加，门禁只读最新一条的结论。 */
export interface ResaleInspection {
  /** id 是验货记录主键。 */
  id: number;
  /** purchaseId 是被验货的采购单主键。 */
  purchaseId: number;
  /** result 是验货结论；只有 pass 允许生成与发布上架草稿。 */
  result: ResaleInspectionResult;
  /** unboxed 表示到货时是否已拆封；false 表示原封未拆。 */
  unboxed: boolean;
  /** accessories 是实际到货的配件清单文本。 */
  accessories: string;
  /** serialNo 是实物序列号文本，供售后与退货核对。 */
  serialNo: string;
  /** flawNote 是瑕疵说明文本；未发现瑕疵时为空串。 */
  flawNote: string;
  /** imageIds 是验货实拍图的图片库主键集合，按首次出现顺序去重；没有附图时为空数组。 */
  imageIds: number[];
  /** inspectedAt 是实际验货时间（Unix 秒）；0 表示由服务端按当前时间写入。 */
  inspectedAt: number;
  /** createdAt 是记录写入时间（Unix 秒）。 */
  createdAt: number;
}

/** ResaleInspectionDraft 是验货编辑器提交的草稿；结论为空串表示使用者尚未选择，提交前必须显式选定。 */
export interface ResaleInspectionDraft {
  /** result 是验货结论；空串表示尚未选择，转换请求时直接抛出，绝不静默写成任何结论。 */
  result: ResaleInspectionResult | '';
  /** unboxed 表示到货时是否已拆封。 */
  unboxed: boolean;
  /** accessories 是实际到货的配件清单文本。 */
  accessories: string;
  /** serialNo 是实物序列号文本。 */
  serialNo: string;
  /** flawNote 是瑕疵说明文本。 */
  flawNote: string;
  /** imageIds 是验货实拍图的图片库主键集合，第一张为主图。 */
  imageIds: number[];
  /** inspectedAt 是实际验货时间（Unix 秒）；0 表示交给服务端按当前时间写入。 */
  inspectedAt: number;
}

/** ResaleDraftStatus 是上架草稿状态；delisted 表示平台已确认下架完成，uncertain 表示远端结果不确定，永久禁止自动重放。 */
export type ResaleDraftStatus = 'draft' | 'published' | 'delisted' | 'uncertain';

/** ResaleDraftPostageMode 是草稿邮费模式；包邮时邮费金额必须为零，固定邮费时必须大于零。 */
export type ResaleDraftPostageMode = 'free' | 'fixed';

/** ResaleDraftLocation 是上架草稿使用的发货地；八个字段全部必填，未选择发货地时草稿整体为 null 而不是全空对象。 */
export interface ResaleDraftLocation {
  /** area 是发货地的区县名称。 */
  area: string;
  /** city 是发货地的城市名称。 */
  city: string;
  /** divisionId 是平台行政区划标识；发布实物时必须非空。 */
  divisionId: string;
  /** longitude 是发货地经度，合法范围为负 180 到 180。 */
  longitude: number;
  /** latitude 是发货地纬度，合法范围为负 90 到 90。 */
  latitude: number;
  /** poiId 是地图服务返回的兴趣点标识，可为空串。 */
  poiId: string;
  /** poiName 是地图服务返回的兴趣点名称，可为空串。 */
  poiName: string;
  /** province 是发货地的省份名称；发布实物时必须非空。 */
  province: string;
}

/** ResaleDraft 是上架草稿页面使用的服务端模型；金额保留服务端元字符串，页面不重算。 */
export interface ResaleDraft {
  /** id 是草稿主键。 */
  id: number;
  /** purchaseId 是草稿对应的采购单主键。 */
  purchaseId: number;
  /** listedCookieId 是执行上架的账号标识。 */
  listedCookieId: string;
  /** title 是商品标题。 */
  title: string;
  /** description 是商品描述。 */
  description: string;
  /** price 是售价，单位为元。 */
  price: string;
  /** originalPrice 是原价，单位为元；"0.00" 表示不展示原价。 */
  originalPrice: string;
  /** quantity 是库存数量；转卖是单件生意，固定为 1。 */
  quantity: number;
  /** postageMode 是邮费模式。 */
  postageMode: ResaleDraftPostageMode;
  /** postage 是邮费金额，单位为元；包邮时为 "0.00"。 */
  postage: string;
  /** location 是实物发布必需的发货地；null 表示使用者尚未选择，发布会被拒绝。 */
  location: ResaleDraftLocation | null;
  /** catId 是闲鱼类目主键。 */
  catId: string;
  /** catName 是闲鱼类目名称。 */
  catName: string;
  /** channelCatId 是闲鱼频道类目主键。 */
  channelCatId: string;
  /** tbCatId 是可选的淘宝类目主键；未填写时为空串。 */
  tbCatId: string;
  /** imageIds 是实拍图的图片库主键集合，按首次出现顺序去重；没有附图时为空数组。 */
  imageIds: number[];
  /** status 是草稿状态；delisted 表示平台已确认下架完成，uncertain 永久禁止自动重放。 */
  status: ResaleDraftStatus;
  /** publishedItemId 是发布成功后平台返回的商品标识；未发布时为空串。 */
  publishedItemId: string;
  /** publishedItemUrl 是发布成功后平台返回的商品详情地址；未发布时为空串。 */
  publishedItemUrl: string;
  /** writeDegradedReason 是写稿降级原因；空串表示 AI 正常写稿。非空时标题与描述来自确定性模板，页面必须提示人工审核后才可发布。 */
  writeDegradedReason: string;
  /** createdAt 是记录创建时间（Unix 秒）。 */
  createdAt: number;
  /** updatedAt 是最近更新时间（Unix 秒）。 */
  updatedAt: number;
  /** delistedAtUnix 是平台确认下架完成的时间（Unix 秒）；0 表示从未下架，页面必须渲染成未填写而不是 1970 年。 */
  delistedAtUnix: number;
}

/** ResaleDraftDraft 是上架草稿编辑器提交的草稿；状态与发布结果都是服务端事实，因此不在草稿中。 */
export interface ResaleDraftDraft {
  /** listedCookieId 是执行上架的账号标识，必填。 */
  listedCookieId: string;
  /** title 是商品标题；生成时可留空由写稿端口填充，编辑时必须显式非空。 */
  title: string;
  /** description 是商品描述；生成时可留空由写稿端口填充。 */
  description: string;
  /** price 是售价，单位为元，必须大于零。 */
  price: string;
  /** originalPrice 是原价，单位为元；空串表示不展示原价。 */
  originalPrice: string;
  /** quantity 是库存数量；转卖是单件生意，只能是 1。 */
  quantity: number;
  /** postageMode 是邮费模式。 */
  postageMode: ResaleDraftPostageMode;
  /** postage 是邮费金额，单位为元；包邮时必须为零。 */
  postage: string;
  /** location 是实物发布必需的发货地；null 表示尚未选择，请求体会整体省略该字段。 */
  location: ResaleDraftLocation | null;
  /** catId 是闲鱼类目主键，必填。 */
  catId: string;
  /** catName 是闲鱼类目名称，必填。 */
  catName: string;
  /** channelCatId 是闲鱼频道类目主键，必填；平台类目推荐可能给不出该值，此时页面必须阻断并要求手填。 */
  channelCatId: string;
  /** tbCatId 是可选的淘宝类目主键。 */
  tbCatId: string;
  /** imageIds 是实拍图的图片库主键集合，第一张为主图；发布实物前必须至少一张。 */
  imageIds: number[];
}

/** ResaleDraftCategory 是类目推荐端点返回的发布类目；频道类目在传输契约里可选，草稿校验却要求必填。 */
export interface ResaleDraftCategory {
  /** catId 是闲鱼类目主键。 */
  catId: string;
  /** catName 是闲鱼类目名称。 */
  catName: string;
  /** channelCatId 是闲鱼频道类目主键；缺失时归一为空串，页面必须提示使用者手填。 */
  channelCatId: string;
  /** tbCatId 是可选的淘宝类目主键；缺失时归一为空串。 */
  tbCatId: string;
}

/** ResaleCandidatesProps 描述选品池页面从应用壳接收的可选注入项。 */
export interface ResaleCandidatesProps {
  /** libraryImageIDPicker 是应用壳按需注入的多选图片库选择器；缺省时录入面板不显示选图入口，只能纯文本录入。 */
  libraryImageIDPicker?: LibraryImageIDPickerComponent;
}

/** ResaleInspectionsProps 描述验货页面从应用壳接收的可选注入项。 */
export interface ResaleInspectionsProps {
  /** libraryImageIDPicker 是应用壳按需注入的多选图片库选择器；缺省时验货页不显示选图入口。 */
  libraryImageIDPicker?: LibraryImageIDPickerComponent;
}

/** ResaleDraftsProps 描述上架草稿页面从应用壳接收的可选注入项。 */
export interface ResaleDraftsProps {
  /** libraryImageIDPicker 是应用壳按需注入的多选图片库选择器；缺省时草稿页不显示实拍图入口。 */
  libraryImageIDPicker?: LibraryImageIDPickerComponent;
  /** resaleLocationPicker 是应用壳按需注入的发货地选择器；缺省时草稿页不显示发货地入口。 */
  resaleLocationPicker?: ResaleLocationPickerComponent;
  /** focusPurchaseId 是从压货提醒跳转过来时需要定位的采购单主键；缺省或 0 表示没有跳转来源，页面不定位任何草稿。 */
  focusPurchaseId?: number;
  /** onRepriceTargetHandled 是页面消费完跳转目标后的回调；缺省时页面定位完直接忽略，不影响其他功能。 */
  onRepriceTargetHandled?: () => void;
}

/** ResaleProfitsProps 描述毛利与压货页面从应用壳接收的可选注入项。 */
export interface ResaleProfitsProps {
  /**
   * onOpenReprice 在使用者点击「去草稿页处理」时把该压货采购单主键交给应用壳，由应用壳跳转到上架草稿页定位对应草稿。
   * 缺省时页面不渲染任何跳转入口，页面本身永远只读、从不发起改价请求。
   */
  onOpenReprice?: (purchaseId: number) => void;
}

/** RESALE_INSPECTION_RESULT_LABELS 保存验货结论到中文标签的固定映射，供记录列表与编辑器共用。 */
export const RESALE_INSPECTION_RESULT_LABELS: Readonly<Record<ResaleInspectionResult, string>> = {
  pass: '通过',
  fail: '不通过',
};

/** RESALE_INSPECTION_RESULT_OPTIONS 保存结论选择器使用的可选结论顺序；不提供空串选项，避免出现「未选择即通过」。 */
export const RESALE_INSPECTION_RESULT_OPTIONS: readonly ResaleInspectionResult[] = ['pass', 'fail'];

/** RESALE_DRAFT_STATUS_LABELS 保存草稿状态到中文标签的固定映射；uncertain 必须显式提示不可自动重放。 */
export const RESALE_DRAFT_STATUS_LABELS: Readonly<Record<ResaleDraftStatus, string>> = {
  draft: '草稿',
  published: '已上架',
  delisted: '已下架',
  uncertain: '结果不确定',
};

/** RESALE_DRAFT_STATUS_OPTIONS 保存状态筛选下拉使用的状态顺序，与草稿生命周期顺序一致。 */
export const RESALE_DRAFT_STATUS_OPTIONS: readonly ResaleDraftStatus[] = ['draft', 'published', 'delisted', 'uncertain'];

/** RESALE_POSTAGE_MODE_LABELS 保存邮费模式到中文标签的固定映射。 */
export const RESALE_POSTAGE_MODE_LABELS: Readonly<Record<ResaleDraftPostageMode, string>> = {
  free: '包邮',
  fixed: '固定邮费',
};

/** RESALE_POSTAGE_MODE_OPTIONS 保存邮费模式选择器使用的可选顺序。 */
export const RESALE_POSTAGE_MODE_OPTIONS: readonly ResaleDraftPostageMode[] = ['free', 'fixed'];

/** RESALE_INSPECTION_IMAGE_MAX 是验货实拍图与草稿实拍图共用的张数上限，与服务端共用校验一致。 */
export const RESALE_INSPECTION_IMAGE_MAX = 20;

/** RESALE_NOTE_MAX_CHARS 是配件清单与瑕疵说明共用的字符上限，与服务端校验一致。 */
export const RESALE_NOTE_MAX_CHARS = 2000;

/** RESALE_SERIAL_NO_MAX_CHARS 是实物序列号的字符上限，与服务端校验一致。 */
export const RESALE_SERIAL_NO_MAX_CHARS = 128;

/** RESALE_DRAFT_TITLE_MAX_CHARS 是草稿标题的字符上限，与服务端校验一致。 */
export const RESALE_DRAFT_TITLE_MAX_CHARS = 255;

/** RESALE_DRAFT_DESCRIPTION_MAX_CHARS 是草稿描述的字符上限，与服务端校验一致。 */
export const RESALE_DRAFT_DESCRIPTION_MAX_CHARS = 5000;

/** RESALE_DRAFT_ID_MAX_CHARS 是上架账号标识与四个类目标识共用的字符上限，与服务端校验一致。 */
export const RESALE_DRAFT_ID_MAX_CHARS = 128;

/** emptyResaleInspectionDraft 返回一份尚未选择结论的验货草稿；结论为空串，页面必须要求使用者显式选定后才能提交。 */
export const emptyResaleInspectionDraft = (): ResaleInspectionDraft => ({
  result: '',
  unboxed: false,
  accessories: '',
  serialNo: '',
  flawNote: '',
  imageIds: [],
  inspectedAt: 0,
});

/** emptyResaleDraftDraft 返回一份可直接编辑的新建上架草稿；发货地为 null 表示尚未选择，库存按转卖单件生意固定为 1。 */
export const emptyResaleDraftDraft = (): ResaleDraftDraft => ({
  listedCookieId: '',
  title: '',
  description: '',
  price: '',
  originalPrice: '',
  quantity: 1,
  postageMode: 'free',
  postage: '0.00',
  location: null,
  catId: '',
  catName: '',
  channelCatId: '',
  tbCatId: '',
  imageIds: [],
});

/**
 * ResaleSaleCandidate 是可登记成交候选页面使用的服务端模型。
 * 候选来自本地订单表，金额原文只供人工核对；amountValid 为 false 时该候选禁止登记成交。
 */
export interface ResaleSaleCandidate {
  /** orderId 是候选订单标识；登记成交时按它关联本地订单事实。 */
  orderId: string;
  /** cookieId 是订单所属账号标识，用于与采购单的上架账号人工核对。 */
  cookieId: string;
  /** itemId 是订单商品标识，用于与采购单的上架商品人工核对。 */
  itemId: string;
  /** amount 是订单金额原文，可能带货币符号与千位分隔符，也可能为空串；只用于人工核对。 */
  amount: string;
  /** amountPrice 是换算后的成交金额，单位为元；amountValid 为 false 时恒为 "0.00"，不得当成免费成交。 */
  amountPrice: string;
  /** amountValid 表示金额是否可解析；为 false 时该候选必须禁用登记而不是隐藏。 */
  amountValid: boolean;
  /** quantity 是订单数量原文，只作展示，不参与任何算术。 */
  quantity: string;
  /** orderStatus 是归一后的订单状态文本；原文为空串时归一为 unknown。 */
  orderStatus: string;
  /** buyerId 是买家标识，只作人工核对。 */
  buyerId: string;
  /** createdAt 是订单创建时间原文；平台格式未实测，因此按字符串原样保留，页面不做时间换算。 */
  createdAt: string;
  /** paidAt 是订单付款时间原文；平台格式未实测，因此按字符串原样保留，页面不做时间换算。 */
  paidAt: string;
  /** alreadyRegistered 表示该订单是否已登记过销售单；页面据此禁用而不是隐藏。 */
  alreadyRegistered: boolean;
}

/** ResaleSale 是销售单页面使用的服务端模型；金额保留服务端给出的元字符串，页面不重算。 */
export interface ResaleSale {
  /** id 是销售单主键。 */
  id: number;
  /** purchaseId 是成交对应的采购单主键。 */
  purchaseId: number;
  /** orderId 是本地订单表中的订单标识；同一订单只能登记一条销售单。 */
  orderId: string;
  /** cookieId 是成交账号标识，取自订单的账号列。 */
  cookieId: string;
  /** itemId 是成交商品标识，取自订单的商品列。 */
  itemId: string;
  /** amount 是整单成交金额，单位为元。 */
  amount: string;
  /** quantity 是订单数量原文，只作展示。 */
  quantity: string;
  /** orderStatus 是登记时的订单状态原文（已归一）。 */
  orderStatus: string;
  /** returned 表示该销售单是否已发生卖出退货；毛利口径只统计未退货的成交。 */
  returned: boolean;
  /** soldAt 是成交时间（Unix 秒）。 */
  soldAt: number;
  /** createdAt 是记录创建时间（Unix 秒）。 */
  createdAt: number;
  /** updatedAt 是最近更新时间（Unix 秒）。 */
  updatedAt: number;
}

/** ResaleSaleDraft 是销售单登记提交的草稿；只有订单标识与成交时间可写，其余字段都是服务端事实。 */
export interface ResaleSaleDraft {
  /** orderId 是要登记为成交的订单标识，必填且必须在本地订单表中存在。 */
  orderId: string;
  /** soldAt 是成交时间（Unix 秒）；0 表示由服务端按当前时间写入，负数会被拒绝。 */
  soldAt: number;
}

/** ResaleReturnKind 是退货类型；卖出退货必须指向一条销售单，买入退款不得指定销售单。 */
export type ResaleReturnKind = 'sell_return' | 'buy_refund';

/** ResaleReturnResponsibility 是退货责任方，只用于售后归因，不参与任何金额重算。 */
export type ResaleReturnResponsibility = 'seller' | 'buyer' | 'carrier' | 'platform';

/** ResaleReturn 是退货对账页面使用的服务端模型；实际损失由使用者填写，系统只原样呈现，不重算也不覆盖。 */
export interface ResaleReturn {
  /** id 是退货记录主键。 */
  id: number;
  /** purchaseId 是退货对应的采购单主键，也是本记录的归属键。 */
  purchaseId: number;
  /** saleId 是卖出退货指向的销售单主键；买入退款恒为 0。 */
  saleId: number;
  /** kind 是退货类型。 */
  kind: ResaleReturnKind;
  /** responsibility 是责任方。 */
  responsibility: ResaleReturnResponsibility;
  /** refund 是退款金额，单位为元；"0.00" 表示未填写或全额不退。 */
  refund: string;
  /** actualLoss 是使用者填写的实际损失，单位为元；系统只原样呈现，不与退货损耗叠加。 */
  actualLoss: string;
  /** note 是退货说明文本；为空串表示未填写。 */
  note: string;
  /** occurredAt 是退货实际发生时间（Unix 秒）。 */
  occurredAt: number;
  /** createdAt 是记录写入时间（Unix 秒）。 */
  createdAt: number;
}

/** ResaleReturnDraft 是退货登记提交的草稿；类型与责任方为空串表示尚未选择，转换请求时直接抛出，绝不静默取默认值。 */
export interface ResaleReturnDraft {
  /** saleId 是卖出退货指向的销售单主键；买入退款必须保持 0，卖出退货必须大于 0。 */
  saleId: number;
  /** kind 是退货类型；空串表示尚未选择。 */
  kind: ResaleReturnKind | '';
  /** responsibility 是责任方；空串表示尚未选择。 */
  responsibility: ResaleReturnResponsibility | '';
  /** refund 是退款金额，单位为元；空串按 0 处理，负数会被服务端拒绝。 */
  refund: string;
  /** actualLoss 是实际损失，单位为元；空串按 0 处理，负数会被服务端拒绝。 */
  actualLoss: string;
  /** note 是退货说明文本；空串表示未填写。 */
  note: string;
  /** occurredAt 是退货实际发生时间（Unix 秒）；0 表示由服务端按当前时间写入。 */
  occurredAt: number;
}

/** RESALE_RETURN_KIND_LABELS 保存退货类型到中文标签的固定映射。 */
export const RESALE_RETURN_KIND_LABELS: Readonly<Record<ResaleReturnKind, string>> = {
  sell_return: '卖出退货',
  buy_refund: '买入退款',
};

/** RESALE_RETURN_KIND_OPTIONS 保存退货类型选择器使用的可选顺序；不提供空串选项，避免出现「未选择即卖出退货」。 */
export const RESALE_RETURN_KIND_OPTIONS: readonly ResaleReturnKind[] = ['sell_return', 'buy_refund'];

/** RESALE_RETURN_RESPONSIBILITY_LABELS 保存责任方到中文标签的固定映射。 */
export const RESALE_RETURN_RESPONSIBILITY_LABELS: Readonly<Record<ResaleReturnResponsibility, string>> = {
  seller: '卖家',
  buyer: '买家',
  carrier: '承运方',
  platform: '平台',
};

/** RESALE_RETURN_RESPONSIBILITY_OPTIONS 保存责任方选择器使用的可选顺序；不提供空串选项，避免出现「未选择即某一方」。 */
export const RESALE_RETURN_RESPONSIBILITY_OPTIONS: readonly ResaleReturnResponsibility[] = ['seller', 'buyer', 'carrier', 'platform'];

/**
 * RESALE_ORDER_STATUS_LABELS 保存归一后订单状态到中文标签的固定映射。
 * 键名与后端归一结果一致；未知取值由调用方回落到原始标识，避免出现空白标签。
 */
export const RESALE_ORDER_STATUS_LABELS: Readonly<Record<string, string>> = {
  pending_ship: '待发货',
  shipped: '已发货',
  completed: '已完成',
  refunding: '退款中',
  processing: '处理中',
  cancelled: '已取消',
  unknown: '状态未知',
};

/** ResaleProfitTotals 是毛利汇总行使用的金额集合；六个金额单位都是元且可为负，页面必须按带符号金额展示。 */
export interface ResaleProfitTotals {
  /** saleCount 是参与统计的未退货成交笔数；已退货的成交不计入。 */
  saleCount: number;
  /** gross 是毛利合计，单位为元：售价减买入价减买入运费减卖出运费；可为负。 */
  gross: string;
  /** platformFee 是平台服务费合计，单位为元。 */
  platformFee: string;
  /** returnLoss 是按售价比例折算的退货损耗预期值合计，单位为元；与 actualLoss 并列呈现、不得叠加。 */
  returnLoss: string;
  /** estimatedNet 是预估净利合计，单位为元：毛利减平台服务费减退货损耗；可为负。 */
  estimatedNet: string;
  /** actualLoss 是已发生的实际损失合计，单位为元，按采购单归属。 */
  actualLoss: string;
  /** actualNet 是实际净利合计，单位为元：毛利减平台服务费减实际损失；可为负。 */
  actualNet: string;
}

/** ResaleProfitCategoryRow 是按类目聚合的毛利行；类目读不到时为空串。 */
export interface ResaleProfitCategoryRow {
  /** category 是采购单类目文本；采购单读不到时为空串。 */
  category: string;
  /** totals 是该类目的金额集合。 */
  totals: ResaleProfitTotals;
}

/** ResaleProfitPurchaseRow 是按批次聚合的毛利行；costKnown 为 false 时毛利偏高，只用于提示。 */
export interface ResaleProfitPurchaseRow {
  /** purchaseId 是采购单主键。 */
  purchaseId: number;
  /** title 是采购单标题；采购单读不到时为「未知批次」，其成交仍然计入、不得丢弃。 */
  title: string;
  /** category 是采购单类目文本；采购单读不到时为空串。 */
  category: string;
  /** costKnown 表示买入成本是否可读；为 false 时成本按 0 计入，毛利偏高。 */
  costKnown: boolean;
  /** totals 是该批次的金额集合。 */
  totals: ResaleProfitTotals;
}

/** ResaleProfitMonthRow 是按成交月份聚合的毛利行；该口径不含实际损失，因此没有 actualLoss 与 actualNet。 */
export interface ResaleProfitMonthRow {
  /** month 是成交月份，格式为 YYYY-MM（UTC）。 */
  month: string;
  /** saleCount 是该月的未退货成交笔数。 */
  saleCount: number;
  /** gross 是该月的毛利合计，单位为元；可为负。 */
  gross: string;
  /** platformFee 是该月的平台服务费合计，单位为元。 */
  platformFee: string;
  /** returnLoss 是该月的退货损耗预期值合计，单位为元。 */
  returnLoss: string;
  /** estimatedNet 是该月的预估净利合计，单位为元；可为负。 */
  estimatedNet: string;
}

/** ResaleProfitSummary 是毛利看板页面使用的服务端模型；truncated 为 true 时看板不得被当作完整数据。 */
export interface ResaleProfitSummary {
  /** totals 是全部未退货成交的金额集合。 */
  totals: ResaleProfitTotals;
  /** byCategory 是按类目聚合的行，按实际净利降序；无成交时为空数组。 */
  byCategory: ResaleProfitCategoryRow[];
  /** byPurchase 是按批次聚合的行，按实际净利降序；无成交时为空数组。 */
  byPurchase: ResaleProfitPurchaseRow[];
  /** byMonth 是按成交月份聚合的行，按月份倒序；无成交时为空数组。 */
  byMonth: ResaleProfitMonthRow[];
  /** truncated 表示明细读取可能已被硬上限截断；为 true 时页面必须显式提示数据不完整。 */
  truncated: boolean;
  /** warnings 是可直接展示的中文警示；无警示时为空数组。 */
  warnings: string[];
}

/** ResalePressureAdvice 是压货降价建议；预期售价未校准时建议价与下探幅度都是 "0.00"，页面不得当成真实定价。 */
export interface ResalePressureAdvice {
  /** pressureDays 是已压货天数，从上架时间算起。 */
  pressureDays: number;
  /** thresholdDays 是使用者设定的压货天数阈值。 */
  thresholdDays: number;
  /** overDays 是超出阈值的天数，恒为正。 */
  overDays: number;
  /** expectedPrice 是预期售价，单位为元；"0.00" 表示尚未校准。 */
  expectedPrice: string;
  /** floorPrice 是冻结底价，单位为元；建议价不得跌破它。 */
  floorPrice: string;
  /** suggestedPrice 是建议售价，单位为元；预期售价未校准时为 "0.00"。 */
  suggestedPrice: string;
  /** actualDrop 是实际建议下探幅度，单位为元，不小于 0；预期售价未校准时为 "0.00"。 */
  actualDrop: string;
  /** reason 是可直接展示的中文说明。 */
  reason: string;
}

/** ResalePressure 是压货提醒页面使用的服务端模型；提醒只提示，不触发任何改价。 */
export interface ResalePressure {
  /** purchaseId 是采购单主键。 */
  purchaseId: number;
  /** title 是采购单标题。 */
  title: string;
  /** category 是采购单类目文本。 */
  category: string;
  /** listedCookieId 是上架账号标识。 */
  listedCookieId: string;
  /** listedItemId 是上架后的平台商品标识。 */
  listedItemId: string;
  /** listedAt 是上架时间（Unix 秒），恒为正。 */
  listedAt: number;
  /** advice 是该采购单的降价建议。 */
  advice: ResalePressureAdvice;
}

/** ResaleRepriceStatus 是改价审计事件的状态；uncertain 表示结果不确定，永久禁止自动重放。 */
export type ResaleRepriceStatus = 'applied' | 'rejected' | 'uncertain' | 'skipped';

/**
 * ResaleRepriceResult 是一次受控改价的直接结论；金额单位都是元字符串，页面不重算。
 * skipped 为 true 时平台零请求，因此 appliedPrice 与 beforePrice 都不是新平台事实。
 */
export interface ResaleRepriceResult {
  /** draftId 是被改价的草稿主键。 */
  draftId: number;
  /** beforePrice 是改价前平台实际售价，单位为元；"0.00" 表示未取得可信平台快照，不等于零元。 */
  beforePrice: string;
  /** appliedPrice 是改价后平台实际生效售价，单位为元；"0.00" 表示价格未生效，不等于零元。 */
  appliedPrice: string;
  /** floorPrice 是当时生效的冻结底价，单位为元；底价未确认时为 "0.00"。 */
  floorPrice: string;
  /** skipped 表示本次是否被本地闸门拦下；为 true 时平台零请求。 */
  skipped: boolean;
  /** reason 是可直接展示的中文原因摘要；不含任何凭证与平台原始错误文本。 */
  reason: string;
}

/** ResaleRepriceEvent 是改价审计事件；追加式事实记录，不存在更新或删除语义。 */
export interface ResaleRepriceEvent {
  /** id 是审计事件主键。 */
  id: number;
  /** purchaseId 是关联采购单主键；前置事实未确认时为 0。 */
  purchaseId: number;
  /**
   * draftId 是关联草稿主键；0 表示本次改价来自老商品（无草稿）路径。
   * 两种来源共用同一套频率配额与熔断状态（按账号聚合），因此审计列表必须按该值区分来源展示，避免使用者误以为各有独立配额。
   */
  draftId: number;
  /** cookieId 是执行改价的账号标识；前置事实未确认时为空串。 */
  cookieId: string;
  /** itemId 是平台商品标识；前置事实未确认时为空串。 */
  itemId: string;
  /** beforePrice 是改价前平台实际售价，单位为元；"0.00" 表示未取得可信快照。 */
  beforePrice: string;
  /** afterPrice 是改价目标价，单位为元；价格未生效时为 "0.00"。 */
  afterPrice: string;
  /** floorPrice 是当时生效的冻结底价，单位为元；底价未确认时为 "0.00"。 */
  floorPrice: string;
  /** status 是本次尝试的结果；uncertain 必须显式提示不可自动重放。 */
  status: ResaleRepriceStatus;
  /** platformContacted 表示本次尝试是否联系过平台（含读取快照）；应用层本地闸门拦下时为 false。 */
  platformContacted: boolean;
  /** source 是改价来源：manual 手动改价，managed 托管改价。 */
  source: 'manual' | 'managed';
  /** reason 是可直接展示的中文原因摘要；不含任何凭证与商品标题正文。 */
  reason: string;
  /** createdAt 是事件时间（Unix 秒）。 */
  createdAt: number;
}

/**
 * RESALE_REPRICE_STATUS_LABELS 保存改价审计状态到中文标签的固定映射；未知取值由调用方回落到原始标识。
 * rejected 必须用中性文案：服务端该状态同时覆盖「平台明确拒绝」与「读到快照后被平台侧本地闸门拦下（零写请求）」，
 * 写成「平台拒绝」会与审计原因里的「平台零写请求，价格未变」自相矛盾。
 */
export const RESALE_REPRICE_STATUS_LABELS: Readonly<Record<ResaleRepriceStatus, string>> = {
  applied: '已生效',
  rejected: '未生效（已拒绝）',
  uncertain: '结果不确定',
  skipped: '本地闸门拦下',
};

/** RESALE_REPRICE_EVENTS_DEFAULT_LIMIT 是读取改价审计列表的默认条数；服务端会把更大的值压到 1000。 */
export const RESALE_REPRICE_EVENTS_DEFAULT_LIMIT = 50;

/**
 * ResaleListedItem 是老商品接入可选的一行本地在售商品。
 * 该模型只承载展示与提交所需字段：商品标识、归属账号、标题、类目、平台售价与多规格提示标记。
 * 不含任何凭证、Cookie 或平台原始错误文本；接口本身只读本地 item_info 事实，零平台请求。
 */
export interface ResaleListedItem {
  /** id 是本地商品记录主键，仅用于列表渲染的稳定键，不参与接入请求。 */
  id: number;
  /** cookieId 是商品归属的账号标识；接入请求按它定位本地在售商品，必须属于当前登录用户。 */
  cookieId: string;
  /** itemId 是平台商品标识；本地不存在或已软删时服务端返回 409。 */
  itemId: string;
  /** title 是本地同步下来的商品标题；接入请求留空时服务端用它预填采购单标题。 */
  title: string;
  /** category 是本地同步下来的类目文本；接入请求留空时服务端用它预填采购单类目。 */
  category: string;
  /** price 是本地同步下来的平台售价，单位为元字符串；只供使用者核对，不参与任何定价计算。 */
  price: string;
  /** image 是商品主图地址；为空串时页面不渲染图片而不是渲染破图。 */
  image: string;
  /** isMultiSpec 表示该商品是否为多规格；多规格一律由服务端 409 拒绝，页面只做提示性禁用而不隐藏条目。 */
  isMultiSpec: boolean;
  /** multiQuantityDelivery 表示该商品是否走多数量发货；与多规格同属服务端判定事实，页面不据此猜测可否接入。 */
  multiQuantityDelivery: boolean;
}

/**
 * ResaleListedItemAdoptionDraft 是老商品接入表单提交的草稿。
 * 确认标记必须由使用者显式勾选，页面绝不默认勾选：缺失或为假时服务端一律 409 且不写入任何数据。
 */
export interface ResaleListedItemAdoptionDraft {
  /** cookieId 是商品归属的账号标识，必填。 */
  cookieId: string;
  /** itemId 是平台商品标识，必填。 */
  itemId: string;
  /** title 是采购单标题；留空时服务端用本地商品标题预填。 */
  title: string;
  /** category 是类目文本；留空时服务端用本地商品类目预填。 */
  category: string;
  /** conditionNote 是成色备注；老商品通常未知，留空即可。 */
  conditionNote: string;
  /** accessories 是配件清单；老商品通常未知，留空即可。 */
  accessories: string;
  /** buyPrice 是买入价，单位为元字符串；空串按 0 处理。 */
  buyPrice: string;
  /** buyShipping 是买入运费，单位为元字符串；空串按 0 处理。 */
  buyShipping: string;
  /** sellShipping 是卖出运费，单位为元字符串；空串或 0.00 表示沿用成本参数默认值。 */
  sellShipping: string;
  /** targetProfit 是目标毛利，单位为元字符串；空串或 0.00 表示沿用成本参数默认值。 */
  targetProfit: string;
  /**
   * floorPrice 是人工显式指定的冻结底价，单位为元字符串。
   * 留空表示按成本公式推导；一旦填写则必须为正，零或负一律由服务端返回 400，页面必须在提交前拦下非正值。
   */
  floorPrice: string;
  /** boughtAt 是买入时间（Unix 秒）；老商品买入时间通常未知，0 表示未知。 */
  boughtAt: number;
  /**
   * confirmPhysicalShipment 表示使用者已确认「接入后该商品的所有订单都需要登记快递单号才能自动确认发货」。
   * 该字段是接入的硬门禁：必须由使用者显式勾选，页面不得默认勾选、不得折叠、不得跳过。
   */
  confirmPhysicalShipment: boolean;
}

/**
 * ResaleListedItemAdoptionResult 是一次老商品接入的直接结论。
 * 三个能力标记与 notices 必须原样展示：不得因为「看起来都是成功」而隐藏知识同步不可用与下架后状态不自动变更这两个事实。
 */
export interface ResaleListedItemAdoptionResult {
  /** purchase 是本次接入新建的采购单，状态为已上架，底价由服务端冻结。 */
  purchase: ResalePurchase;
  /** knowledgeSyncAvailable 表示知识同步是否可用；老商品没有上架草稿，服务端恒为 false，页面必须明确说明不可用而不是假装支持。 */
  knowledgeSyncAvailable: boolean;
  /** saleRegistrationAvailable 表示销售登记是否可用；只要求采购单处于已上架状态，因此服务端给出 true。 */
  saleRegistrationAvailable: boolean;
  /** shipmentGateChanged 表示发货单号门禁行为是否已因本次接入而变更；接入后该商品所有订单都需登记快递单号才能自动确认发货。 */
  shipmentGateChanged: boolean;
  /** notices 是必须展示给使用者的全部中文声明，含「商品下架后采购单不会自动变更状态，请在台账手动置为已放弃」；页面必须逐条完整展示。 */
  notices: string[];
}

/**
 * ResaleListedItemRepriceResult 是一次老商品受控改价的直接结论；金额单位都是元字符串，页面不重算。
 * 与草稿改价结论的差别只有主键语义：老商品没有上架草稿，因此这里给的是采购单主键而不是草稿主键。
 */
export interface ResaleListedItemRepriceResult {
  /** purchaseId 是被改价的采购单主键。 */
  purchaseId: number;
  /** beforePrice 是改价前平台实际售价，单位为元；"0.00" 表示未取得可信平台快照，不等于零元。 */
  beforePrice: string;
  /** appliedPrice 是改价后平台实际生效售价，单位为元；"0.00" 表示价格未生效，不得渲染成零元。 */
  appliedPrice: string;
  /** floorPrice 是当时生效的冻结底价，单位为元；底价未确认时为 "0.00"。 */
  floorPrice: string;
  /** skipped 表示本次是否被本地闸门拦下；为 true 时平台零请求，两个价格都不是新平台事实。 */
  skipped: boolean;
  /** reason 是可直接展示的中文原因摘要；不含任何凭证与平台原始错误文本。 */
  reason: string;
}

/**
 * RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_CONFIRM 是接入前不可跳过的确认文案。
 * 该文案必须常驻展示、不得折叠、不得默认勾选：接入会改变该商品全部订单的发货门禁行为，
 * 使用者必须在勾选前完整读到后果，否则等于让服务端 409 充当唯一的提醒。
 */
export const RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_CONFIRM = '我已确认：接入后该商品的所有订单都需要登记快递单号才能自动确认发货。';

/**
 * RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_HINT 说明为什么必须勾选确认。
 * 缺失或为假的确认一律被服务端以 409 拒绝且不写入任何数据，因此页面必须解释清楚而不是只给一个复选框。
 */
export const RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_HINT = '接入会让该商品的全部订单被发货单号门禁判定为实物订单；未勾选上述确认时服务端一律拒绝，不写入任何数据。';

/**
 * RESALE_LISTED_ITEM_ADOPTION_FLOOR_HINT 说明底价留空的语义。
 * 人工指定的底价必须为正：零或负一律被服务端以 400 拒绝，因此页面必须同时说明「留空自动推导」与「填写必须为正」。
 */
export const RESALE_LISTED_ITEM_ADOPTION_FLOOR_HINT = '底价留空则按成本公式自动推导；人工填写时必须为正，零或负会被服务端拒绝。';

/**
 * RESALE_LISTED_ITEM_ADOPTION_KNOWLEDGE_UNAVAILABLE 说明知识同步对老商品不可用。
 * 服务端该标记恒为 false，页面必须明说不可用，不得提供任何知识同步入口，也不得让使用者以为稍后可用。
 */
export const RESALE_LISTED_ITEM_ADOPTION_KNOWLEDGE_UNAVAILABLE = '知识同步不可用：老商品没有上架草稿，本工作台不支持为它同步知识库内容。';

/** RESALE_LISTED_ITEM_ADOPTION_SALE_REGISTRATION 说明销售登记可用；该能力只要求采购单处于已上架状态。 */
export const RESALE_LISTED_ITEM_ADOPTION_SALE_REGISTRATION = '销售登记可用：接入后可在成交登记页为该商品登记成交。';

/** RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_GATE_CHANGED 说明发货门禁行为已变更；该事实必须在接入成功后显式复述一次。 */
export const RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_GATE_CHANGED = '发货单号门禁已变更：该商品的所有订单现在都需要登记快递单号才能自动确认发货。';

/**
 * RESALE_LISTED_ITEM_ADOPTION_CONFLICT 是接入被拒时的固定中文文案。
 * 已接入过、多规格、疑似虚拟类目、商品不存在或已软删一律落到 409，服务端只给固定文案、不透出仓储与 SQL 细节，
 * 因此页面一律展示本条固定文案，绝不把上游原始报错直接弹给使用者。
 */
export const RESALE_LISTED_ITEM_ADOPTION_CONFLICT = '接入被拒绝：该商品已接入过、是多规格、疑似虚拟类目，或本地已不存在。商品状态未发生任何变化。';

/**
 * RESALE_LISTED_ITEM_REPRICE_CONFIRM 是老商品改价前的二次确认文案。
 * 改价会真实改变线上在售价格且无法由系统回滚，因此必须由使用者在确认框里显式确认，不得隐式触发。
 */
export const RESALE_LISTED_ITEM_REPRICE_CONFIRM = '确定把这件已接入的老商品改价到目标价吗？本次会向平台发起恰好一次真实改价请求；结果不确定时不会自动重放，必须人工核对。';

/**
 * RESALE_LISTED_ITEM_REPRICE_RATE_LIMITED 是频率受限（429）的固定中文提示。
 * 与熔断（409）必须可区分：频率受限表示配额暂时用尽、稍后可能恢复，熔断表示已被闸门拦下或结果不确定、必须人工核对。
 */
export const RESALE_LISTED_ITEM_REPRICE_RATE_LIMITED = '改价频率受限：本次尝试没有生效，老商品改价与草稿改价共用同一套频率配额，请等待配额恢复后再试。';

/**
 * RESALE_LISTED_ITEM_REPRICE_CIRCUIT_OPEN 是熔断（409）的固定中文提示。
 * 熔断不可自动恢复，页面必须明确禁止重放并引导人工核对，而不是让使用者反复点击。
 */
export const RESALE_LISTED_ITEM_REPRICE_CIRCUIT_OPEN = '改价被熔断拦下或结果不确定：禁止自动重放，请先查看改价审计并人工核对平台当前售价。';

/**
 * RESALE_LISTED_ITEM_REPRICE_SKIPPED 是本次被本地闸门拦下时的固定中文提示。
 * 闸门拦下意味着平台零请求，因此页面必须明确说出「平台零请求」，避免使用者误以为价格已经变动。
 */
export const RESALE_LISTED_ITEM_REPRICE_SKIPPED = '本次改价被本地闸门拦下，平台零请求，价格未变动。';

/**
 * RESALE_LISTED_ITEM_REPRICE_NOT_APPLIED 是生效价为 "0.00" 时的固定中文提示。
 * "0.00" 表示价格未生效，绝不等于零元：渲染成零元会让使用者误以为商品已免费或已被改成零元。
 */
export const RESALE_LISTED_ITEM_REPRICE_NOT_APPLIED = '价格未生效：平台没有确认新的生效价，请人工核对平台当前售价。';

/**
 * RESALE_REPRICE_SHARED_QUOTA_NOTE 说明两种改价来源共用配额。
 * 老商品改价与草稿改价共用同一套频率配额与熔断状态（按账号聚合），页面必须写明这一点，
 * 否则使用者会误以为两处各有独立配额而反复尝试，反而更快耗尽同一份配额。
 */
export const RESALE_REPRICE_SHARED_QUOTA_NOTE = '老商品改价与草稿改价共用同一套频率配额与熔断状态（按账号聚合），任意一侧的尝试都会消耗同一份配额。';

/** RESALE_REPRICE_SOURCE_LISTED_ITEM 是审计行来自老商品（无草稿）路径时的来源标签；draft_id 为 0 即代表该来源。 */
export const RESALE_REPRICE_SOURCE_LISTED_ITEM = '老商品改价（无草稿）';

/**
 * RESALE_LISTED_ITEM_ADOPTION_ENTRY 是台账页打开老商品接入面板的入口按钮文案。
 * 刻意不与「新建采购单」「编辑」「删除」同名：既有测试按可访问名称索引按钮，新增入口必须用全新名称。
 */
export const RESALE_LISTED_ITEM_ADOPTION_ENTRY = '接入老商品';

/**
 * RESALE_LISTED_ITEM_REPRICE_ENTRY 是已上架采购单卡片上打开老商品改价面板的入口按钮文案。
 * 与草稿页的「改价」刻意不同名：两处改价走不同端点，名称相同会让使用者与测试无法区分。
 */
export const RESALE_LISTED_ITEM_REPRICE_ENTRY = '老商品改价';

/** RESALE_LISTED_ITEM_PANEL_CLOSE 是关闭两个老商品面板的按钮文案；面板内未提交的输入随卸载一起作废。 */
export const RESALE_LISTED_ITEM_PANEL_CLOSE = '关闭老商品面板';

/** RESALE_LISTED_ITEM_ADOPTION_PANEL_TITLE 是接入面板标题，同时用作面板容器的可访问名称。 */
export const RESALE_LISTED_ITEM_ADOPTION_PANEL_TITLE = '接入老商品到转卖工作台';

/** RESALE_LISTED_ITEM_ADOPTION_SELECT_LABEL 是商品选择下拉的标签文本。 */
export const RESALE_LISTED_ITEM_ADOPTION_SELECT_LABEL = '选择一件已在售的商品';

/** RESALE_LISTED_ITEM_ADOPTION_SELECT_PLACEHOLDER 是商品选择下拉的占位选项；提交时未选择会被本地拦下。 */
export const RESALE_LISTED_ITEM_ADOPTION_SELECT_PLACEHOLDER = '请选择已在售商品';

/** RESALE_LISTED_ITEM_ADOPTION_SELECT_REQUIRED 是未选择商品时的本地校验提示；此时不得发起任何请求。 */
export const RESALE_LISTED_ITEM_ADOPTION_SELECT_REQUIRED = '请先选择一件已在售的商品。';

/** RESALE_LISTED_ITEM_ADOPTION_LOADING 是在售商品读取进行中的提示；该读取零平台请求。 */
export const RESALE_LISTED_ITEM_ADOPTION_LOADING = '正在读取本地在售商品…';

/** RESALE_LISTED_ITEM_ADOPTION_EMPTY 是本地没有任何在售商品时的空态文案。 */
export const RESALE_LISTED_ITEM_ADOPTION_EMPTY = '没有可选的已在售商品，先同步商品列表再接入。';

/**
 * RESALE_LISTED_ITEM_ADOPTION_MULTI_SPEC_HINT 说明多规格条目为什么在下拉里被禁用。
 * 多规格一律由服务端 409 拒绝，页面只做提示性禁用而不得隐藏条目，否则使用者无从判断商品为何不可选。
 */
export const RESALE_LISTED_ITEM_ADOPTION_MULTI_SPEC_HINT = '多规格商品无法接入：服务端一律拒绝，条目保留但不可选。';

/**
 * RESALE_LISTED_ITEM_ADOPTION_MULTI_SPEC_OPTION_SUFFIX 是下拉里多规格条目的行内后缀。
 * 行内后缀必须短到不淹没商品标题：完整原因由下方独立段落承担，行内只标出「不可接入」以免使用者误选。
 */
export const RESALE_LISTED_ITEM_ADOPTION_MULTI_SPEC_OPTION_SUFFIX = '（多规格，不可接入）';

/** RESALE_LISTED_ITEM_ADOPTION_FLOOR_LABEL 是冻结底价输入框的标签文本。 */
export const RESALE_LISTED_ITEM_ADOPTION_FLOOR_LABEL = '冻结底价（元，留空自动推导）';

/**
 * RESALE_LISTED_ITEM_ADOPTION_FLOOR_INVALID 是人工底价非正或格式非法时的本地校验提示。
 * 服务端对零与负一律返回 400，因此页面必须在提交前拦下，避免发出必然被拒的请求。
 */
export const RESALE_LISTED_ITEM_ADOPTION_FLOOR_INVALID = '底价必须为正且最多两位小数；留空则按成本公式自动推导。';

/** RESALE_LISTED_ITEM_ADOPTION_SUBMIT 是接入提交按钮文案；提交前必须已勾选发货确认。 */
export const RESALE_LISTED_ITEM_ADOPTION_SUBMIT = '确认接入';

/** RESALE_LISTED_ITEM_ADOPTION_SUBMITTING 是接入请求进行中的按钮文案。 */
export const RESALE_LISTED_ITEM_ADOPTION_SUBMITTING = '正在接入…';

/** RESALE_LISTED_ITEM_ADOPTION_DONE 是接入成功后结论区的标题；能力标记与 notices 必须紧随其后逐条展示。 */
export const RESALE_LISTED_ITEM_ADOPTION_DONE = '接入已完成，采购单已建立：';

/** RESALE_LISTED_ITEM_ADOPTION_SALE_REGISTRATION_UNAVAILABLE 是销售登记不可用时的说明；该分支由响应标记驱动，页面不得预设它恒为真。 */
export const RESALE_LISTED_ITEM_ADOPTION_SALE_REGISTRATION_UNAVAILABLE = '销售登记不可用：该采购单未处于已上架状态，暂不能登记成交。';

/** RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_GATE_UNCHANGED 是发货门禁未变更时的说明；该分支由响应标记驱动，页面不得预设它恒为真。 */
export const RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_GATE_UNCHANGED = '发货单号门禁未变更：该商品订单的自动确认发货行为与接入前一致。';

/** RESALE_LISTED_ITEM_REPRICE_PANEL_TITLE 是老商品改价面板标题，同时用作面板容器的可访问名称。 */
export const RESALE_LISTED_ITEM_REPRICE_PANEL_TITLE = '老商品受控改价';

/** RESALE_LISTED_ITEM_REPRICE_CHECKING 是草稿占用核对进行中的提示；该读取零平台请求，只读本地草稿表。 */
export const RESALE_LISTED_ITEM_REPRICE_CHECKING = '正在核对该采购单是否已有上架草稿…';

/**
 * RESALE_LISTED_ITEM_REPRICE_HAS_DRAFT 是该采购单已有上架草稿时的阻断文案。
 * 已有草稿的改价必须走草稿页；本页刻意不提供任何绕过入口，避免对同一商品走两条语义不同的改价路径。
 */
export const RESALE_LISTED_ITEM_REPRICE_HAS_DRAFT = '该采购单已有上架草稿，请到「上架草稿」页改价；老商品改价只用于没有草稿的已接入商品。';

/** RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL 是目标价输入框的标签文本；与草稿页的「目标价（元）」刻意不同名。 */
export const RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL = '老商品目标价（元）';

/** RESALE_LISTED_ITEM_REPRICE_PRICE_INVALID 是目标价为空、非正或格式非法时的本地校验提示；此时不得发起任何平台请求。 */
export const RESALE_LISTED_ITEM_REPRICE_PRICE_INVALID = '目标价必须大于零且最多两位小数。';

/** RESALE_LISTED_ITEM_REPRICE_SUBMIT 是打开改价二次确认框的按钮文案；它本身不发起任何请求。 */
export const RESALE_LISTED_ITEM_REPRICE_SUBMIT = '提交老商品改价';

/** RESALE_LISTED_ITEM_REPRICE_SUBMITTING 是改价请求进行中的按钮文案。 */
export const RESALE_LISTED_ITEM_REPRICE_SUBMITTING = '正在改价…';

/** RESALE_LISTED_ITEM_REPRICE_CONFIRM_TITLE 是改价二次确认框的标题。 */
export const RESALE_LISTED_ITEM_REPRICE_CONFIRM_TITLE = '确认老商品改价';

/** RESALE_LISTED_ITEM_REPRICE_CONFIRM_LABEL 是改价二次确认框的确认按钮文案；与页面上的提交按钮刻意不同名。 */
export const RESALE_LISTED_ITEM_REPRICE_CONFIRM_LABEL = '确认并发起一次改价';

/** RESALE_LISTED_ITEM_REPRICE_CONFIRM_CANCEL 是改价二次确认框的取消按钮文案；取消后平台零请求。 */
export const RESALE_LISTED_ITEM_REPRICE_CONFIRM_CANCEL = '放弃本次改价';

/** RESALE_LISTED_ITEM_REPRICE_APPLIED 是改价已生效时的结论标题。 */
export const RESALE_LISTED_ITEM_REPRICE_APPLIED = '改价已生效：';

/** RESALE_LISTED_ITEM_REPRICE_BEFORE 是改价前平台实际售价的标签；金额为 "0.00" 时该行不渲染，避免被读成零元。 */
export const RESALE_LISTED_ITEM_REPRICE_BEFORE = '改前平台售价';

/** RESALE_LISTED_ITEM_REPRICE_APPLIED_PRICE 是改价后平台实际生效售价的标签；金额为 "0.00" 时改渲染价格未生效说明。 */
export const RESALE_LISTED_ITEM_REPRICE_APPLIED_PRICE = '生效平台售价';

/** RESALE_LISTED_ITEM_REPRICE_FLOOR 是当时生效的冻结底价的标签；金额为 "0.00" 时该行不渲染，避免被读成零元。 */
export const RESALE_LISTED_ITEM_REPRICE_FLOOR = '冻结底价';

/**
 * RESALE_LISTED_ITEM_ADOPTION_KNOWLEDGE_AVAILABLE 是响应标记知识同步可用时的说明。
 * 老商品路径该标记恒为 false，本分支只为原样展示响应标记而存在；文案必须写明本页不提供任何知识同步入口，
 * 否则使用者会以为在这里可以同步知识库内容，等于用一句「可用」假装支持了服务端没有实现的能力。
 */
export const RESALE_LISTED_ITEM_ADOPTION_KNOWLEDGE_AVAILABLE = '服务端标记知识同步可用；本页不提供任何知识同步入口。';

/**
 * RESALE_LISTED_ITEM_REPRICE_TARGET_PREFIX 是改价面板标识目标采购单的前缀。
 * 面板只渲染主键而不渲染商品标题：同一张采购单的标题已在台账卡片上出现过，重复渲染会让按标题定位的断言命中两个节点。
 */
export const RESALE_LISTED_ITEM_REPRICE_TARGET_PREFIX = '采购单 #';

/** emptyResaleSaleDraft 返回一份空白销售单登记草稿；订单标识必填，成交时间 0 表示交给服务端按当前时间写入。 */
export const emptyResaleSaleDraft = (): ResaleSaleDraft => ({
  orderId: '',
  soldAt: 0,
});

/** emptyResaleReturnDraft 返回一份尚未选择类型与责任方的退货草稿；页面必须要求使用者显式选定后才能提交。 */
export const emptyResaleReturnDraft = (): ResaleReturnDraft => ({
  saleId: 0,
  kind: '',
  responsibility: '',
  refund: '',
  actualLoss: '',
  note: '',
  occurredAt: 0,
});
