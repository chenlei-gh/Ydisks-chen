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
});

/** ResaleMarketSample 是行情样本页面使用的服务端模型；金额保留服务端元字符串，卖家标识与详情链接只供人工核对。 */
export interface ResaleMarketSample {
  /** id 是样本主键；0 表示平台刚返回且尚未落库。 */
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
  /** totalCount 是平台给出的命中总数，仅用于展示。 */
  totalCount: number;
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

/** ResaleDraftStatus 是上架草稿状态；uncertain 表示远端结果不确定，永久禁止自动重放。 */
export type ResaleDraftStatus = 'draft' | 'published' | 'uncertain';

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
  /** status 是草稿状态；uncertain 永久禁止自动重放。 */
  status: ResaleDraftStatus;
  /** publishedItemId 是发布成功后平台返回的商品标识；未发布时为空串。 */
  publishedItemId: string;
  /** publishedItemUrl 是发布成功后平台返回的商品详情地址；未发布时为空串。 */
  publishedItemUrl: string;
  /** createdAt 是记录创建时间（Unix 秒）。 */
  createdAt: number;
  /** updatedAt 是最近更新时间（Unix 秒）。 */
  updatedAt: number;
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
  uncertain: '结果不确定',
};

/** RESALE_DRAFT_STATUS_OPTIONS 保存状态筛选下拉使用的状态顺序，与草稿生命周期顺序一致。 */
export const RESALE_DRAFT_STATUS_OPTIONS: readonly ResaleDraftStatus[] = ['draft', 'published', 'uncertain'];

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
