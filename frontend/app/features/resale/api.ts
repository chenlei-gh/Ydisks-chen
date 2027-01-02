import { contractClient, runContractRequest } from '../../../shared/api-contract/client';
import type { AccountTransport } from '../../../shared/api-contract/accounts';
import type { ItemTransport } from '../../../shared/api-contract/items';
import type {
  ResaleCandidateCreateRequestTransport,
  ResaleCandidateDecisionRequestTransport,
  ResaleCandidateScreenBatchRequestTransport,
  ResaleCandidateScreeningEntryTransport,
  ResaleCandidateTransport,
  ResaleCostSettingsRequestTransport,
  ResaleCostSettingsTransport,
  ResaleDraftCategoryRecommendationRequestTransport,
  ResaleDraftCategoryRecommendationResponseTransport,
  ResaleDraftCategoryTransport,
  ResaleDraftDelistRequestTransport,
  ResaleDraftLocationTransport,
  ResaleDraftRequestTransport,
  ResaleDraftTransport,
  ResaleFloorRequestTransport,
  ResaleInspectionRequestTransport,
  ResaleInspectionTransport,
  ResaleListedItemAdoptionRequestTransport,
  ResaleListedItemAdoptionResponseTransport,
  ResaleListedItemRepriceResponseTransport,
  ResaleMarketSampleTransport,
  ResaleMarketSearchResultTransport,
  ResaleMarketStatsTransport,
  ResaleParsedCandidateTransport,
  ResaleProfitCategoryRowTransport,
  ResaleProfitMonthRowTransport,
  ResaleProfitPurchaseRowTransport,
  ResaleProfitSummaryTransport,
  ResaleProfitTotalsTransport,
  ResalePurchaseFromCandidateRequestTransport,
  ResalePurchaseRequestTransport,
  ResalePurchaseTransport,
  ResalePressureAdviceTransport,
  ResalePressureTransport,
  ResaleRepriceEventTransport,
  ResaleRepriceResponseTransport,
  ResaleReturnRequestTransport,
  ResaleReturnTransport,
  ResaleRiskFlagTransport,
  ResaleSaleCandidateTransport,
  ResaleSaleRequestTransport,
  ResaleSaleTransport,
  ResaleScreeningLayerTransport,
  ResaleScreeningResultTransport,
} from '../../../shared/api-contract/resale';
import { ApiError, type RequestControlOptions } from '../../../shared/http/client';

// 转发契约请求执行器与辅助链路传输类型，供同 feature 的 assistApi.ts 统一经本适配器出口访问，满足 architecturecheck 的 transport 边界。
export { contractClient, runContractRequest };
export type {
  ResaleManagedCircuitResponseTransport,
  ResaleManagedCircuitResetRequestTransport,
  ResaleManagedPolicyResponseTransport,
  ResaleManagedPolicyUpsertRequestTransport,
  ResaleManagedRepriceSettingsRequestTransport,
  ResaleManagedRepriceSettingsResponseTransport,
  ResaleManagedRunRequestTransport,
  ResaleManagedRunResponseTransport,
  ResaleStaleAdviceResponseTransport,
  ResaleStaleLadderRungResponseTransport,
  ResaleCopyAdviceResponseTransport,
  ResaleCandidateCreateRequestTransport,
  ResaleConformalPriceBandTransport,
  ResaleDenoiseSampleResultTransport,
  ResaleMarketDenoiseRequestTransport,
  ResaleMarketDenoiseResponseTransport,
  ResalePricingAdviceResponseTransport,
  ResaleDraftPricingSummaryResponseTransport,
  ResaleReconcileCaseResponseTransport,
  ResaleReconcileCaseStatusRequestTransport,
  ResaleReconcileSettingsRequestTransport,
  ResaleReconcileSettingsResponseTransport,
  ResaleVisionPrefillRequestTransport,
  ResaleVisionPrefillResponseTransport,
  ResaleDailyBriefSettingsResponseTransport,
  ResaleDailyBriefSettingsRequestTransport,
  ResaleDailyBriefPreviewRequestTransport,
  ResaleDailyBriefEmptyRequestTransport,
  ResaleBriefWindowMetricsResponseTransport,
  ResaleBriefPressureItemResponseTransport,
  ResaleBriefReconcileItemResponseTransport,
  ResaleBriefAccountHealthResponseTransport,
  ResaleDailyBriefMetricsResponseTransport,
  ResaleDailyBriefRunResponseTransport,
  ResaleDailyBriefResultResponseTransport,
  ResaleJSCategoryItemResponseTransport,
  ResaleJSModelResponseTransport,
  ResaleMVTSignalItemResponseTransport,
  ResaleMVTModelResponseTransport,
  ResaleKellyCategoryItemResponseTransport,
  ResaleKellyModelResponseTransport,
  ResaleAdvancedModelsSnapshotResponseTransport,
  ResaleBOCPDResponseTransport,
  ResaleSourcingProviderResponseTransport,
  ResaleSourcingOfferResponseTransport,
  ResaleSourcingOfferCreateRequestTransport,
  ResaleSourcingOfferUpdateRequestTransport,
  ResaleDropshipBindListingRequestTransport,
  ResaleDropshipListingResponseTransport,
  ResaleDropshipTaskResponseTransport,
  ResaleDropshipTaskDetailResponseTransport,
  ResaleDropshipSyncResponseTransport,
  ResaleDropshipUpstreamOrderRequestTransport,
  ResaleDropshipReviewRequestTransport,
} from '../../../shared/api-contract/resale';
import type {
  ResaleAccountOption,
  ResaleCandidate,
  ResaleCandidateDecision,
  ResaleCostSettings,
  ResaleCostSettingsDraft,
  ResaleDraft,
  ResaleDraftCategory,
  ResaleDraftDraft,
  ResaleDraftLocation,
  ResaleInspection,
  ResaleInspectionDraft,
  ResaleListedItem,
  ResaleListedItemAdoptionDraft,
  ResaleListedItemAdoptionResult,
  ResaleListedItemRepriceResult,
  ResaleMarketSample,
  ResaleMarketSearchResult,
  ResaleMarketStats,
  ResaleParsedCandidate,
  ResalePressure,
  ResalePressureAdvice,
  ResaleProfitCategoryRow,
  ResaleProfitMonthRow,
  ResaleProfitPurchaseRow,
  ResaleProfitSummary,
  ResaleProfitTotals,
  ResalePurchase,
  ResalePurchaseDraft,
  ResalePurchaseStatus,
  ResaleRepriceEvent,
  ResaleRepriceResult,
  ResaleReturn,
  ResaleReturnDraft,
  ResaleRiskFlag,
  ResaleSale,
  ResaleSaleCandidate,
  ResaleSaleDraft,
  ResaleScreeningEntry,
  ResaleScreeningLayer,
  ResaleScreeningResult,
} from './types';

/** toPurchase 把采购单传输对象转换为 UI 模型；金额保持服务端给出的元字符串，避免前端二次换算引入误差。 */
export const toPurchase = (dto: ResalePurchaseTransport): ResalePurchase => ({
  id: dto.id,
  sourceItemId: dto.source_item_id,
  sourceUrl: dto.source_url,
  title: dto.title,
  category: dto.category,
  conditionNote: dto.condition_note,
  accessories: dto.accessories,
  buyPrice: dto.buy_price,
  buyShipping: dto.buy_shipping,
  sellShipping: dto.sell_shipping,
  targetProfit: dto.target_profit,
  expectedPrice: dto.expected_price,
  floorPrice: dto.floor_price,
  status: dto.status,
  listedCookieId: dto.listed_cookie_id,
  listedItemId: dto.listed_item_id,
  boughtAt: dto.bought_at,
  listedAt: dto.listed_at,
  candidateId: dto.candidate_id,
  createdAt: dto.created_at,
  updatedAt: dto.updated_at,
});

/** toCostSettings 把成本参数传输对象转换为 UI 模型；费率保持万分比整数，由页面负责展示换算。 */
export const toCostSettings = (dto: ResaleCostSettingsTransport): ResaleCostSettings => ({
  platformFeeBps: dto.platform_fee_bps,
  returnLossBps: dto.return_loss_bps,
  defaultSellShipping: dto.default_sell_shipping,
  defaultTargetProfit: dto.default_target_profit,
  pressureDays: dto.pressure_days,
  // 响应里的四张表保证是数组；防御性归一为空数组，避免非数组载荷让页面的关键词列表遍历失败。
  allowedCategories: Array.isArray(dto.allowed_categories) ? [...dto.allowed_categories] : [],
  bannedBrandKeywords: Array.isArray(dto.banned_brand_keywords) ? [...dto.banned_brand_keywords] : [],
  requireQualified: Array.isArray(dto.require_qualified) ? [...dto.require_qualified] : [],
  virtualKeywords: Array.isArray(dto.virtual_keywords) ? [...dto.virtual_keywords] : [],
  maxBuyPrice: dto.max_buy_price,
  minProfit: dto.min_profit,
  updatedAt: dto.updated_at,
});

/** toPurchaseRequest 把编辑草稿转换为契约请求体；空状态回落到待验货，底价字段因服务端冻结而不提交。 */
const toPurchaseRequest = (draft: ResalePurchaseDraft): ResalePurchaseRequestTransport => ({
  source_item_id: draft.sourceItemId,
  source_url: draft.sourceUrl,
  title: draft.title,
  category: draft.category,
  condition_note: draft.conditionNote,
  accessories: draft.accessories,
  buy_price: draft.buyPrice,
  buy_shipping: draft.buyShipping,
  sell_shipping: draft.sellShipping,
  target_profit: draft.targetProfit,
  expected_price: draft.expectedPrice,
  status: draft.status === '' ? 'pending_inspect' : draft.status,
  listed_cookie_id: draft.listedCookieId,
  listed_item_id: draft.listedItemId,
  bought_at: draft.boughtAt,
});

/** toCostSettingsRequest 把成本参数草稿转换为契约请求体；归属用户由会话决定，因此不提交用户标识。 */
const toCostSettingsRequest = (draft: ResaleCostSettingsDraft): ResaleCostSettingsRequestTransport => ({
  platform_fee_bps: draft.platformFeeBps,
  return_loss_bps: draft.returnLossBps,
  default_sell_shipping: draft.defaultSellShipping,
  default_target_profit: draft.defaultTargetProfit,
  pressure_days: draft.pressureDays,
  allowed_categories: [...draft.allowedCategories],
  banned_brand_keywords: [...draft.bannedBrandKeywords],
  require_qualified: [...draft.requireQualified],
  virtual_keywords: [...draft.virtualKeywords],
  max_buy_price: draft.maxBuyPrice,
  min_profit: draft.minProfit,
});

/** listResalePurchases 读取当前用户的采购台账；status 为空时返回全部状态。 */
export const listResalePurchases = async (status: ResalePurchaseStatus | '', options?: RequestControlOptions): Promise<ResalePurchase[]> => {
  // response 是采购单列表接口返回的裸数组。
  const response = await runContractRequest(/* signal 控制台账列表请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/purchases', {
    ...(status ? { params: { query: { status } } } : {}),
    signal,
  }), options);
  return (Array.isArray(response) ? response : []).map(toPurchase);
};

/** getResalePurchase 读取单条采购单，用于刷新后核对服务端冻结的底价。 */
export const getResalePurchase = async (id: number, options?: RequestControlOptions): Promise<ResalePurchase> => {
  // response 是单条采购单传输对象。
  const response = await runContractRequest(/* signal 控制单条台账请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/purchases/{purchase_id}', { params: { path: { purchase_id: id } }, signal }), options);
  return toPurchase(response);
};

/** createResalePurchase 创建采购单并返回服务端冻结底价后的完整记录。 */
export const createResalePurchase = async (draft: ResalePurchaseDraft, options?: RequestControlOptions): Promise<ResalePurchase> => {
  // response 是创建成功后的采购单传输对象。
  const response = await runContractRequest(/* signal 控制采购单创建请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/purchases', { body: toPurchaseRequest(draft), signal }), options);
  return toPurchase(response);
};

/** updateResalePurchase 覆盖采购单；服务端按当前成本参数重算并重新冻结底价。 */
export const updateResalePurchase = async (id: number, draft: ResalePurchaseDraft, options?: RequestControlOptions): Promise<ResalePurchase> => {
  // response 是覆盖保存后的采购单传输对象。
  const response = await runContractRequest(/* signal 控制采购单保存请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/resale/purchases/{purchase_id}', { params: { path: { purchase_id: id } }, body: toPurchaseRequest(draft), signal }), options);
  return toPurchase(response);
};

/** deleteResalePurchase 删除一条采购单；服务端不存在时返回 404。 */
export const deleteResalePurchase = async (id: number, options?: RequestControlOptions): Promise<void> => {
  await runContractRequest(/* signal 控制采购单删除请求的取消和超时。 */ signal => contractClient.DELETE('/api/v1/resale/purchases/{purchase_id}', { params: { path: { purchase_id: id } }, signal }), options);
};

/** getResaleCostSettings 读取当前用户的成本参数；从未保存过时返回零值默认。 */
export const getResaleCostSettings = async (options?: RequestControlOptions): Promise<ResaleCostSettings> => {
  // response 是成本参数传输对象。
  const response = await runContractRequest(/* signal 控制成本参数读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/cost-settings', { signal }), options);
  return toCostSettings(response);
};

/** saveResaleCostSettings 保存成本参数；费率之和达到 100% 时服务端拒绝并返回可展示的校验错误。 */
export const saveResaleCostSettings = async (draft: ResaleCostSettingsDraft, options?: RequestControlOptions): Promise<ResaleCostSettings> => {
  // response 是保存后的成本参数传输对象。
  const response = await runContractRequest(/* signal 控制成本参数保存请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/resale/cost-settings', { body: toCostSettingsRequest(draft), signal }), options);
  return toCostSettings(response);
};

/** toMarketSample 把行情样本传输对象转换为 UI 模型；金额保持服务端元字符串，卖家标识与详情链接原样保留供人工核对。 */
export const toMarketSample = (dto: ResaleMarketSampleTransport): ResaleMarketSample => ({
  id: dto.id,
  keyword: dto.keyword,
  category: dto.category,
  itemId: dto.item_id,
  title: dto.title,
  price: dto.price,
  shipping: dto.shipping,
  freeShipping: dto.free_shipping,
  wantCount: dto.want_count,
  soldCount: dto.sold_count,
  conditionText: dto.condition_text,
  sellerId: dto.seller_id,
  detailUrl: dto.detail_url,
  imageUrl: dto.image_url,
  sampledAt: dto.sampled_at,
  createdAt: dto.created_at,
});

/** toMarketStats 把行情统计传输对象转换为 UI 模型；包邮占比保持万分比整数，由页面负责展示换算。 */
export const toMarketStats = (dto: ResaleMarketStatsTransport): ResaleMarketStats => ({
  sampleCount: dto.sample_count,
  medianPrice: dto.median_price,
  p25Price: dto.p25_price,
  p75Price: dto.p75_price,
  minPrice: dto.min_price,
  maxPrice: dto.max_price,
  freeShippingRateBps: dto.free_shipping_rate_bps,
});

/** toMarketSearchResult 把一次搜索结果传输对象转换为 UI 模型；samples 为非数组时归一为空列表，避免页面遍历失败。 */
export const toMarketSearchResult = (dto: ResaleMarketSearchResultTransport): ResaleMarketSearchResult => ({
  keyword: dto.keyword,
  samples: (Array.isArray(dto.samples) ? dto.samples : []).map(toMarketSample),
  stats: toMarketStats(dto.stats),
  totalCount: dto.total_count,
  // totalCountProvided 原样透传平台的「是否给出总量」事实：不得由 totalCount 推断，
  // 否则平台未提供时的 0 会被展示层误读成「平台命中 0 条」。
  totalCountProvided: dto.total_count_provided,
  hasMore: dto.has_more,
});

/** toParsedCandidate 把候选解析结果传输对象转换为 UI 模型；置信映射与待核对提示在服务端为空时归一为空对象与空数组。 */
export const toParsedCandidate = (dto: ResaleParsedCandidateTransport): ResaleParsedCandidate => ({
  category: dto.category,
  brand: dto.brand,
  model: dto.model,
  condition: dto.condition,
  accessories: dto.accessories,
  freeShipping: dto.free_shipping,
  askPrice: dto.ask_price,
  askShipping: dto.ask_shipping,
  sourceItemId: dto.source_item_id,
  sourceUrl: dto.source_url,
  confidence: { ...(dto.confidence ?? {}) },
  notes: Array.isArray(dto.notes) ? [...dto.notes] : [],
});

/** toCandidateDecision 把服务端结论字符串收敛为 UI 允许的取值；未知取值按未筛选处理，避免页面展示无法对应的结论。 */
const toCandidateDecision = (value: string): ResaleCandidateDecision => (value === 'buy' || value === 'watch' || value === 'pass' ? value : '');

/**
 * toRiskFlag 把单条红旗信号传输对象转换为 UI 模型。
 * 摘录原样透传不做任何截断或改写：它是原文的连续子串，改动会让使用者在原文里找不到对应片段。
 */
export const toRiskFlag = (dto: ResaleRiskFlagTransport): ResaleRiskFlag => ({
  ruleId: dto.rule_id,
  name: dto.name,
  excerpt: dto.excerpt,
});

/**
 * toCandidate 把候选传输对象转换为 UI 模型；原文是唯一事实来源，解析结果只是辅助。
 * 红旗与重复提示都归一为非 nil 数组：列表与单条响应的 duplicate_of 恒为空数组，录入响应才会填充。
 */
export const toCandidate = (dto: ResaleCandidateTransport): ResaleCandidate => ({
  id: dto.id,
  rawText: dto.raw_text,
  parsed: toParsedCandidate(dto.parsed),
  decision: toCandidateDecision(dto.decision),
  resaleFloorCents: dto.resale_floor_cents,
  resaleFloorSource: dto.resale_floor_source,
  riskFlags: (Array.isArray(dto.risk_flags) ? dto.risk_flags : []).map(toRiskFlag),
  duplicateOf: Array.isArray(dto.duplicate_of) ? [...dto.duplicate_of] : [],
  createdAt: dto.created_at,
  updatedAt: dto.updated_at,
});

/** toScreeningLayer 把单层留痕传输对象转换为 UI 模型；金额可为负，页面必须按带符号金额展示。 */
export const toScreeningLayer = (dto: ResaleScreeningLayerTransport): ResaleScreeningLayer => ({
  layer: dto.layer,
  passed: dto.passed,
  reason: dto.reason,
  value: dto.value,
});

/** toScreeningResult 把筛选结论传输对象转换为 UI 模型；留痕与警示在服务端为空时归一为空数组。 */
export const toScreeningResult = (dto: ResaleScreeningResultTransport): ResaleScreeningResult => ({
  decision: toCandidateDecision(dto.decision),
  layers: (Array.isArray(dto.layers) ? dto.layers : []).map(toScreeningLayer),
  expectedPrice: dto.expected_price,
  calibrated: dto.calibrated,
  maxBid: dto.max_bid,
  estimatedProfit: dto.estimated_profit,
  profitPerDay: dto.profit_per_day,
  pressureDays: dto.pressure_days,
  warnings: Array.isArray(dto.warnings) ? [...dto.warnings] : [],
});

/**
 * toScreeningEntry 把带候选主键的筛选结论传输对象转换为 UI 模型。
 * 结论本体复用单条筛选的转换，不做任何重算；候选主键是对应回具体候选的唯一依据。
 */
export const toScreeningEntry = (dto: ResaleCandidateScreeningEntryTransport): ResaleScreeningEntry => ({
  candidateId: dto.candidate_id,
  result: toScreeningResult(dto.result),
});

/** toAccountOption 把非敏感账号传输对象转换为行情搜索下拉选项；只保留展示与可选性判断需要的字段，不引入任何凭证。 */
export const toAccountOption = (dto: AccountTransport): ResaleAccountOption => ({
  id: dto.id,
  nickname: dto.nickname,
  username: dto.username,
  enabled: dto.enabled,
  hasCookie: dto.has_cookie,
});

/** searchResaleMarket 用指定账号执行一次手动行情搜索并落库；服务端固定只取第 1 页，永不自动翻页。 */
export const searchResaleMarket = async (accountId: string, keyword: string, options?: RequestControlOptions): Promise<ResaleMarketSearchResult> => {
  // response 是一次手动行情搜索返回的完整结果。
  const response = await runContractRequest(/* signal 控制行情搜索请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/market/searches', { body: { account_id: accountId, keyword }, signal }), options);
  return toMarketSearchResult(response);
};

/** listResaleMarketSamples 读取已落库的行情样本；该端点只读本地数据，不发起任何平台请求。 */
export const listResaleMarketSamples = async (keyword: string, limit: number | undefined, options?: RequestControlOptions): Promise<ResaleMarketSample[]> => {
  // response 是已落库行情样本的裸数组。
  const response = await runContractRequest(/* signal 控制行情样本读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/market/samples', {
    params: { query: limit === undefined ? { keyword } : { keyword, limit } },
    signal,
  }), options);
  return (Array.isArray(response) ? response : []).map(toMarketSample);
};

/** listResaleMarketCategories 读取已有样本的去重类目，只供人工查看分布，不参与任何定价。 */
export const listResaleMarketCategories = async (options?: RequestControlOptions): Promise<string[]> => {
  // response 是去重类目列表的裸数组。
  const response = await runContractRequest(/* signal 控制行情类目读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/market/categories', { signal }), options);
  return Array.isArray(response) ? response : [];
};

/** getResaleMarketKeywordStats 读取关键词行情统计；没有样本时服务端返回零值统计，页面必须识别为暂无行情。 */
export const getResaleMarketKeywordStats = async (keyword: string, options?: RequestControlOptions): Promise<ResaleMarketStats> => {
  // response 是关键词行情统计传输对象。
  const response = await runContractRequest(/* signal 控制关键词统计读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/market/stats', { params: { query: { keyword } }, signal }), options);
  return toMarketStats(response);
};

/** getResaleMarketCategoryStats 读取类目行情统计，仅供人工查看分布；预期售价校准一律按关键词，不读类目。 */
export const getResaleMarketCategoryStats = async (category: string, options?: RequestControlOptions): Promise<ResaleMarketStats> => {
  // response 是类目行情统计传输对象。
  const response = await runContractRequest(/* signal 控制类目统计读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/market/category-stats', { params: { query: { category } }, signal }), options);
  return toMarketStats(response);
};

/** promoteSampleToCandidate 把一条已落库行情样本录入选品池；该端点不接受请求体，全程零平台请求。 */
export const promoteSampleToCandidate = async (sampleId: number, options?: RequestControlOptions): Promise<ResaleCandidate> => {
  // response 是录入成功后的候选传输对象；解析降级不是错误，降级原因写在候选 notes 里。
  const response = await runContractRequest(/* signal 控制样本转候选请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/market/samples/{sample_id}/candidates', { params: { path: { sample_id: sampleId } }, signal }), options);
  return toCandidate(response);
};

/** createPurchaseFromCandidate 由一条候选的解析结果预填并创建采购单；overrides 省略时完全不发送请求体，全部采用候选预填值。 */
export const createPurchaseFromCandidate = async (candidateId: number, overrides?: ResalePurchaseFromCandidateRequestTransport, options?: RequestControlOptions): Promise<ResalePurchase> => {
  // response 是创建成功后的采购单传输对象；底价由服务端按当前成本参数冻结，调用方无法指定。
  const response = await runContractRequest(/* signal 控制候选转采购请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/candidates/{candidate_id}/purchases', {
    params: { path: { candidate_id: candidateId } },
    // 省略覆盖值时必须连 body 键一起省略：空对象会被序列化成无意义请求体，且服务端只容忍完全无体或合法覆盖值。
    ...(overrides === undefined ? {} : { body: overrides }),
    signal,
  }), options);
  return toPurchase(response);
};

/** addResaleCandidate 录入候选并由服务端解析原文；解析失败是降级而不是错误，返回的候选在 notes 里标注原因。 */
export const addResaleCandidate = async (rawText: string, options?: RequestControlOptions): Promise<ResaleCandidate> => {
  // request 是录入请求体；结构化字段一律由服务端解析产出，调用方不得指定。
  const request: ResaleCandidateCreateRequestTransport = { raw_text: rawText };
  // response 是录入成功后的候选传输对象。
  const response = await runContractRequest(/* signal 控制候选录入请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/candidates', { body: request, signal }), options);
  return toCandidate(response);
};

/** listResaleCandidates 读取当前用户的选品池候选。 */
export const listResaleCandidates = async (options?: RequestControlOptions): Promise<ResaleCandidate[]> => {
  // response 是候选列表接口返回的裸数组。
  const response = await runContractRequest(/* signal 控制候选列表请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/candidates', { signal }), options);
  return (Array.isArray(response) ? response : []).map(toCandidate);
};

/** getResaleCandidate 读取单条候选，用于刷新后核对服务端写回的结论。 */
export const getResaleCandidate = async (id: number, options?: RequestControlOptions): Promise<ResaleCandidate> => {
  // response 是单条候选传输对象。
  const response = await runContractRequest(/* signal 控制单条候选读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/candidates/{candidate_id}', { params: { path: { candidate_id: id } }, signal }), options);
  return toCandidate(response);
};

/** updateResaleCandidateDecision 记录候选的筛选结论；空串表示清空结论。 */
export const updateResaleCandidateDecision = async (id: number, decision: ResaleCandidateDecision, options?: RequestControlOptions): Promise<void> => {
  // request 是结论请求体；结论取值由服务端校验，非法值返回 400。
  const request: ResaleCandidateDecisionRequestTransport = { decision };
  await runContractRequest(/* signal 控制结论保存请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/resale/candidates/{candidate_id}/decision', { params: { path: { candidate_id: id } }, body: request, signal }), options);
};

/** updateResaleCandidateResaleFloor 记录候选的人工回收底价并返回服务端读回的完整候选；floorCents 为 0 表示清空底价。 */
export const updateResaleCandidateResaleFloor = async (id: number, floorCents: number, source: string, options?: RequestControlOptions): Promise<ResaleCandidate> => {
  // request 是回收底价请求体；金额以分为单位的整数提交，负值由服务端拒绝，来源说明超长由服务端截断。
  const request: ResaleFloorRequestTransport = { floor_cents: floorCents, source };
  // response 是底价写入后服务端读回的完整候选传输对象；响应字段名与请求不同（resale_floor_cents / resale_floor_source）。
  const response = await runContractRequest(/* signal 控制回收底价保存请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/resale/candidates/{candidate_id}/resale-floor', { params: { path: { candidate_id: id } }, body: request, signal }), options);
  return toCandidate(response);
};

/** deleteResaleCandidate 删除单条候选；服务端不存在或不属于当前用户时返回 404。 */
export const deleteResaleCandidate = async (id: number, options?: RequestControlOptions): Promise<void> => {
  await runContractRequest(/* signal 控制候选删除请求的取消和超时。 */ signal => contractClient.DELETE('/api/v1/resale/candidates/{candidate_id}', { params: { path: { candidate_id: id } }, signal }), options);
};

/** screenResaleCandidate 对单条候选执行四层筛选并写回结论；全程本地计算，不发起任何平台请求。 */
export const screenResaleCandidate = async (id: number, options?: RequestControlOptions): Promise<ResaleScreeningResult> => {
  // response 是四层筛选完整结论传输对象；该端点没有请求体。
  const response = await runContractRequest(/* signal 控制候选筛选请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/candidates/{candidate_id}/screen', { params: { path: { candidate_id: id } }, signal }), options);
  return toScreeningResult(response);
};

/**
 * screenResaleCandidatesBatch 对一批候选执行四层筛选并返回按日均毛利重排的带主键结论；全程本地计算，不发起任何平台请求。
 * 响应已按日均毛利降序重排且不可比较条目置尾，因此调用方必须按 candidateId 对应回候选，不得假设顺序与入参一致。
 * 空数组合法且返回空列表；超过服务端单批硬上限返回 400，任一候选不存在立即返回 404。
 */
export const screenResaleCandidatesBatch = async (candidateIds: number[], options?: RequestControlOptions): Promise<ResaleScreeningEntry[]> => {
  // request 是批量筛选请求；主键列表原样提交，筛选顺序由服务端决定。
  const request: ResaleCandidateScreenBatchRequestTransport = { candidate_ids: candidateIds };
  // response 是带候选主键的筛选结论列表接口返回的裸数组。
  const response = await runContractRequest(/* signal 控制候选批量筛选请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/candidates/screen-batch', { body: request, signal }), options);
  return (Array.isArray(response) ? response : []).map(toScreeningEntry);
};

/** listResaleAccountOptions 读取可用于行情搜索的账号摘要；只取非敏感字段，账号归属仍由服务端按会话校验。 */
export const listResaleAccountOptions = async (options?: RequestControlOptions): Promise<ResaleAccountOption[]> => {
  // response 是账号详情列表接口返回的裸数组。
  const response = await runContractRequest(/* signal 控制账号摘要读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/accounts/details', { signal }), options);
  return (Array.isArray(response) ? response : []).map(toAccountOption);
};

/** toInspection 把验货记录传输对象转换为 UI 模型；实拍图在响应不是数组时归一为空数组，避免页面遍历失败。 */
export const toInspection = (dto: ResaleInspectionTransport): ResaleInspection => ({
  id: dto.id,
  purchaseId: dto.purchase_id,
  result: dto.result,
  unboxed: dto.unboxed,
  accessories: dto.accessories,
  serialNo: dto.serial_no,
  flawNote: dto.flaw_note,
  imageIds: Array.isArray(dto.image_ids) ? [...dto.image_ids] : [],
  inspectedAt: dto.inspected_at,
  createdAt: dto.created_at,
});

/** toInspectionRequest 把验货草稿转换为契约请求体；结论尚未选择时直接抛出，绝不静默写成任何结论。 */
const toInspectionRequest = (draft: ResaleInspectionDraft): ResaleInspectionRequestTransport => {
  if (draft.result === '') throw new Error('请先选择验货结论');
  return {
    result: draft.result,
    unboxed: draft.unboxed,
    accessories: draft.accessories,
    serial_no: draft.serialNo,
    flaw_note: draft.flawNote,
    image_ids: [...draft.imageIds],
    inspected_at: draft.inspectedAt,
  };
};

/** toDraftLocation 把草稿发货地传输对象转换为 UI 模型；响应未携带发货地时返回 null，表示使用者尚未选择。 */
export const toDraftLocation = (dto: ResaleDraftLocationTransport | null | undefined): ResaleDraftLocation | null => {
  if (dto === null || dto === undefined) return null;
  return {
    area: dto.area,
    city: dto.city,
    divisionId: dto.division_id,
    longitude: dto.longitude,
    latitude: dto.latitude,
    poiId: dto.poi_id,
    poiName: dto.poi_name,
    province: dto.province,
  };
};

/** toDraftLocationRequest 把 UI 发货地转换为契约请求体；八字段全部必填，因此只接受使用者已经选定的发货地。 */
const toDraftLocationRequest = (location: ResaleDraftLocation): ResaleDraftLocationTransport => ({
  area: location.area,
  city: location.city,
  division_id: location.divisionId,
  longitude: location.longitude,
  latitude: location.latitude,
  poi_id: location.poiId,
  poi_name: location.poiName,
  province: location.province,
});

/** toDraft 把上架草稿传输对象转换为 UI 模型；发货地为 null 时保留 null，页面必须据此提示尚未选择发货地。 */
export const toDraft = (dto: ResaleDraftTransport): ResaleDraft => ({
  id: dto.id,
  purchaseId: dto.purchase_id,
  listedCookieId: dto.listed_cookie_id,
  title: dto.title,
  description: dto.description,
  price: dto.price,
  originalPrice: dto.original_price,
  quantity: dto.quantity,
  postageMode: dto.postage_mode,
  postage: dto.postage,
  location: toDraftLocation(dto.location),
  catId: dto.cat_id,
  catName: dto.cat_name,
  channelCatId: dto.channel_cat_id,
  tbCatId: dto.tb_cat_id,
  imageIds: Array.isArray(dto.image_ids) ? [...dto.image_ids] : [],
  status: dto.status,
  publishedItemId: dto.published_item_id,
  publishedItemUrl: dto.published_item_url,
  writeDegradedReason: dto.write_degraded_reason,
  createdAt: dto.created_at,
  updatedAt: dto.updated_at,
  delistedAtUnix: dto.delisted_at,
});

/** toDraftRequest 把上架草稿编辑草稿转换为契约请求体；尚未选择发货地时整体省略该字段，省略与全空发货地在服务端语义不同。 */
const toDraftRequest = (draft: ResaleDraftDraft): ResaleDraftRequestTransport => ({
  listed_cookie_id: draft.listedCookieId,
  title: draft.title,
  description: draft.description,
  price: draft.price,
  original_price: draft.originalPrice,
  quantity: draft.quantity,
  postage_mode: draft.postageMode,
  postage: draft.postage,
  ...(draft.location === null ? {} : { location: toDraftLocationRequest(draft.location) }),
  cat_id: draft.catId,
  cat_name: draft.catName,
  channel_cat_id: draft.channelCatId,
  tb_cat_id: draft.tbCatId,
  image_ids: [...draft.imageIds],
});

/** toDraftCategory 把发布类目传输对象转换为 UI 模型；频道类目与淘宝类目缺失时归一为空串，草稿校验却要求频道类目必填。 */
export const toDraftCategory = (dto: ResaleDraftCategoryTransport): ResaleDraftCategory => ({
  catId: dto.cat_id,
  catName: dto.cat_name,
  channelCatId: dto.channel_cat_id ?? '',
  tbCatId: dto.tb_cat_id ?? '',
});

/** listResaleInspections 读取指定采购单名下的全部验货记录，按写入顺序排列；该端点只读本地数据，采购单不存在时返回 404。 */
export const listResaleInspections = async (purchaseId: number, options?: RequestControlOptions): Promise<ResaleInspection[]> => {
  // response 是验货记录列表接口返回的裸数组。
  const response = await runContractRequest(/* signal 控制验货记录列表请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/purchases/{purchase_id}/inspections', { params: { path: { purchase_id: purchaseId } }, signal }), options);
  return (Array.isArray(response) ? response : []).map(toInspection);
};

/**
 * getLatestResaleInspection 读取指定采购单最新一条验货记录，也就是上架门禁唯一依据的那一条。
 * 服务端的 404 同时覆盖「采购单不存在」与「尚无验货记录」两种情况，两者都表示没有可用的通过结论，因此统一返回 null；
 * 调用方不得把 null 当成已通过。需要区分两者时请改用 listResaleInspections（采购单不存在会抛 404，尚无记录返回空数组）。
 */
export const getLatestResaleInspection = async (purchaseId: number, options?: RequestControlOptions): Promise<ResaleInspection | null> => {
  try {
    // response 是最新一条验货记录传输对象。
    const response = await runContractRequest(/* signal 控制最新验货记录读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/purchases/{purchase_id}/inspections/latest', { params: { path: { purchase_id: purchaseId } }, signal }), options);
    return toInspection(response);
  } catch (/* latestError 是本次最新验货记录读取失败原因。 */ latestError) {
    if (latestError instanceof ApiError && latestError.status === 404) return null;
    throw latestError;
  }
};

/** addResaleInspection 追加一条验货记录并返回落库后的完整记录；验货是追加式事实记录，不存在更新或删除语义。 */
export const addResaleInspection = async (purchaseId: number, draft: ResaleInspectionDraft, options?: RequestControlOptions): Promise<ResaleInspection> => {
  // response 是追加成功后的验货记录传输对象。
  const response = await runContractRequest(/* signal 控制验货记录追加请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/purchases/{purchase_id}/inspections', { params: { path: { purchase_id: purchaseId } }, body: toInspectionRequest(draft), signal }), options);
  return toInspection(response);
};

/** listResaleDrafts 读取当前用户的全部上架草稿，按创建时间倒序排列；该端点不接受任何查询参数。 */
export const listResaleDrafts = async (options?: RequestControlOptions): Promise<ResaleDraft[]> => {
  // response 是上架草稿列表接口返回的裸数组。
  const response = await runContractRequest(/* signal 控制草稿列表请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/drafts', { signal }), options);
  return (Array.isArray(response) ? response : []).map(toDraft);
};

/** createResaleDraft 为已通过验货的采购单生成上架草稿；最新验货结论非通过时服务端返回 409 且不写入任何数据。 */
export const createResaleDraft = async (purchaseId: number, draft: ResaleDraftDraft, options?: RequestControlOptions): Promise<ResaleDraft> => {
  // response 是生成成功后的上架草稿传输对象。
  const response = await runContractRequest(/* signal 控制草稿生成请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/purchases/{purchase_id}/drafts', { params: { path: { purchase_id: purchaseId } }, body: toDraftRequest(draft), signal }), options);
  return toDraft(response);
};

/** getResaleDraft 读取单条上架草稿，用于刷新后核对服务端写回的发布结果与状态。 */
export const getResaleDraft = async (id: number, options?: RequestControlOptions): Promise<ResaleDraft> => {
  // response 是单条上架草稿传输对象。
  const response = await runContractRequest(/* signal 控制单条草稿读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/drafts/{draft_id}', { params: { path: { draft_id: id } }, signal }), options);
  return toDraft(response);
};

/** updateResaleDraft 覆盖一条可编辑草稿；草稿已上架或结果不确定时服务端返回 409，且必须显式携带非空标题。 */
export const updateResaleDraft = async (id: number, draft: ResaleDraftDraft, options?: RequestControlOptions): Promise<ResaleDraft> => {
  // response 是覆盖保存后的上架草稿传输对象。
  const response = await runContractRequest(/* signal 控制草稿保存请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/resale/drafts/{draft_id}', { params: { path: { draft_id: id } }, body: toDraftRequest(draft), signal }), options);
  return toDraft(response);
};

/** deleteResaleDraft 删除一条可编辑草稿；草稿已上架或结果不确定时服务端返回 409。 */
export const deleteResaleDraft = async (id: number, options?: RequestControlOptions): Promise<void> => {
  await runContractRequest(/* signal 控制草稿删除请求的取消和超时。 */ signal => contractClient.DELETE('/api/v1/resale/drafts/{draft_id}', { params: { path: { draft_id: id } }, signal }), options);
};

/** publishResaleDraft 发布一条已通过验货的草稿；该端点没有请求体，发布内容全部来自已落库的草稿，调用方不得在发布时临时改价。 */
export const publishResaleDraft = async (id: number, options?: RequestControlOptions): Promise<ResaleDraft> => {
  // response 是发布成功后的上架草稿传输对象；状态为不确定时服务端返回 409 且永久禁止自动重放。
  const response = await runContractRequest(/* signal 控制草稿发布请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/drafts/{draft_id}/publish', { params: { path: { draft_id: id } }, signal }), options);
  return toDraft(response);
};

/**
 * delistResaleDraft 下架一条已上架草稿对应的平台商品。
 * 该端点恰好对应一次平台下架请求，因此只允许在用户二次确认后调用一次：confirm 恒为 true，
 * 页面不得为了重试而重复调用；结果不确定时服务端返回 409 且永久禁止重放，必须人工核对。
 */
export const delistResaleDraft = async (id: number, options?: RequestControlOptions): Promise<ResaleDraft> => {
  // body 是下架确认请求体；confirm 恒为 true，表示调用方已经过用户显式二次确认。
  const body: ResaleDraftDelistRequestTransport = { confirm: true };
  // response 是下架成功后的上架草稿传输对象；状态为不确定时服务端返回 409 且永久禁止自动重放。
  const response = await runContractRequest(/* signal 控制草稿下架请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/drafts/{draft_id}/delist', { params: { path: { draft_id: id } }, body, signal }), options);
  return toDraft(response);
};

/**
 * recommendDraftCategory 用上架账号与关键词向平台请求一次类目推荐。
 * 该端点是真实平台请求：只能在用户明确点击时调用一次，禁止自动触发、循环或翻页；遇到风控错误必须立即停止后续调用。
 * success 为 false 时类目字段不可信，返回 null，调用方不得把任何类目值写入草稿。
 */
export const recommendDraftCategory = async (cookieId: string, keyword: string, options?: RequestControlOptions): Promise<ResaleDraftCategory | null> => {
  // request 是类目推荐请求体；账号必须属于当前登录用户。
  const request: ResaleDraftCategoryRecommendationRequestTransport = { cookie_id: cookieId, keyword };
  // response 是类目推荐响应；success 为 false 时 category 字段不可信。
  const response: ResaleDraftCategoryRecommendationResponseTransport = await runContractRequest(/* signal 控制类目推荐请求的取消和超时。 */ signal => contractClient.POST('/api/v1/items/publish-categories/recommend', { body: request, signal }), options);
  return response.success ? toDraftCategory(response.category) : null;
};

/**
 * toSaleCandidate 把可登记成交候选传输对象转换为 UI 模型。
 * 金额原文与时间原文一律按字符串原样保留：平台格式未实测，传输层不做任何解析，页面也不得换算。
 */
export const toSaleCandidate = (dto: ResaleSaleCandidateTransport): ResaleSaleCandidate => ({
  orderId: dto.order_id,
  cookieId: dto.cookie_id,
  itemId: dto.item_id,
  amount: dto.amount,
  amountPrice: dto.amount_price,
  amountValid: dto.amount_valid,
  quantity: dto.quantity,
  orderStatus: dto.order_status,
  buyerId: dto.buyer_id,
  createdAt: dto.created_at,
  paidAt: dto.paid_at,
  alreadyRegistered: dto.already_registered,
});

/** toSale 把销售单传输对象转换为 UI 模型；金额保持服务端元字符串，页面不重算毛利。 */
export const toSale = (dto: ResaleSaleTransport): ResaleSale => ({
  id: dto.id,
  purchaseId: dto.purchase_id,
  orderId: dto.order_id,
  cookieId: dto.cookie_id,
  itemId: dto.item_id,
  amount: dto.amount,
  quantity: dto.quantity,
  orderStatus: dto.order_status,
  returned: dto.returned,
  soldAt: dto.sold_at,
  createdAt: dto.created_at,
  updatedAt: dto.updated_at,
});

/**
 * toSaleRequest 把销售单登记草稿转换为契约请求体。
 * 只提交订单标识与成交时间：成交金额、数量、订单状态与连接键全部由服务端从本地订单事实读取，
 * 提交它们会让登记绕过订单核对、把毛利写成假账。
 */
const toSaleRequest = (draft: ResaleSaleDraft): ResaleSaleRequestTransport => ({
  order_id: draft.orderId,
  sold_at: draft.soldAt,
});

/** toReturn 把退货记录传输对象转换为 UI 模型；实际损失是使用者填写的服务端事实，页面只展示不重算。 */
export const toReturn = (dto: ResaleReturnTransport): ResaleReturn => ({
  id: dto.id,
  purchaseId: dto.purchase_id,
  saleId: dto.sale_id,
  kind: dto.kind,
  responsibility: dto.responsibility,
  refund: dto.refund,
  actualLoss: dto.actual_loss,
  note: dto.note,
  occurredAt: dto.occurred_at,
  createdAt: dto.created_at,
});

/**
 * toReturnRequest 把退货草稿转换为契约请求体。
 * 类型与责任方尚未选择时直接抛出，绝不静默写成任何一种取值；金额与说明按草稿原值提交，由服务端统一校验。
 */
const toReturnRequest = (draft: ResaleReturnDraft): ResaleReturnRequestTransport => {
  if (draft.kind === '') throw new Error('请先选择退货类型');
  if (draft.responsibility === '') throw new Error('请先选择责任方');
  return {
    sale_id: draft.saleId,
    kind: draft.kind,
    responsibility: draft.responsibility,
    refund: draft.refund,
    actual_loss: draft.actualLoss,
    note: draft.note,
    occurred_at: draft.occurredAt,
  };
};

/** toProfitTotals 把毛利金额集合传输对象转换为 UI 模型；六个金额都可能为负，页面必须按带符号金额展示。 */
export const toProfitTotals = (dto: ResaleProfitTotalsTransport): ResaleProfitTotals => ({
  saleCount: dto.sale_count,
  gross: dto.gross,
  platformFee: dto.platform_fee,
  returnLoss: dto.return_loss,
  estimatedNet: dto.estimated_net,
  actualLoss: dto.actual_loss,
  actualNet: dto.actual_net,
});

/** toProfitCategoryRows 把按类目聚合的传输对象切片转换为 UI 模型；响应不是数组时归一为空列表，避免页面遍历失败。 */
export const toProfitCategoryRows = (dtos: ResaleProfitCategoryRowTransport[] | null | undefined): ResaleProfitCategoryRow[] =>
  (Array.isArray(dtos) ? dtos : []).map(/* dto 是按类目聚合的单个传输行。 */ dto => ({ category: dto.category, totals: toProfitTotals(dto.totals) }));

/** toProfitPurchaseRows 把按批次聚合的传输对象切片转换为 UI 模型；响应不是数组时归一为空列表，避免页面遍历失败。 */
export const toProfitPurchaseRows = (dtos: ResaleProfitPurchaseRowTransport[] | null | undefined): ResaleProfitPurchaseRow[] =>
  (Array.isArray(dtos) ? dtos : []).map(/* dto 是按批次聚合的单个传输行。 */ dto => ({
    purchaseId: dto.purchase_id,
    title: dto.title,
    category: dto.category,
    costKnown: dto.cost_known,
    totals: toProfitTotals(dto.totals),
  }));

/** toProfitMonthRows 把按成交月份聚合的传输对象切片转换为 UI 模型；该口径没有实际损失字段，响应不是数组时归一为空列表。 */
export const toProfitMonthRows = (dtos: ResaleProfitMonthRowTransport[] | null | undefined): ResaleProfitMonthRow[] =>
  (Array.isArray(dtos) ? dtos : []).map(/* dto 是按成交月份聚合的单个传输行。 */ dto => ({
    month: dto.month,
    saleCount: dto.sale_count,
    gross: dto.gross,
    platformFee: dto.platform_fee,
    returnLoss: dto.return_loss,
    estimatedNet: dto.estimated_net,
  }));

/** toProfitSummary 把毛利看板传输对象转换为 UI 模型；三个聚合切片与警示在服务端为空时一律归一为空数组。 */
export const toProfitSummary = (dto: ResaleProfitSummaryTransport): ResaleProfitSummary => ({
  totals: toProfitTotals(dto.totals),
  byCategory: toProfitCategoryRows(dto.by_category),
  byPurchase: toProfitPurchaseRows(dto.by_purchase),
  byMonth: toProfitMonthRows(dto.by_month),
  truncated: dto.truncated,
  warnings: Array.isArray(dto.warnings) ? [...dto.warnings] : [],
});

/** toPressureAdvice 把压货降价建议传输对象转换为 UI 模型；预期售价未校准时建议价与下探幅度都是零值，页面不得当成真实定价。 */
export const toPressureAdvice = (dto: ResalePressureAdviceTransport): ResalePressureAdvice => ({
  pressureDays: dto.pressure_days,
  thresholdDays: dto.threshold_days,
  overDays: dto.over_days,
  expectedPrice: dto.expected_price,
  floorPrice: dto.floor_price,
  suggestedPrice: dto.suggested_price,
  actualDrop: dto.actual_drop,
  reason: dto.reason,
});

/** toPressure 把压货提醒传输对象转换为 UI 模型；提醒只用于提示，不携带任何可执行的改价动作。 */
export const toPressure = (dto: ResalePressureTransport): ResalePressure => ({
  purchaseId: dto.purchase_id,
  title: dto.title,
  category: dto.category,
  listedCookieId: dto.listed_cookie_id,
  listedItemId: dto.listed_item_id,
  listedAt: dto.listed_at,
  advice: toPressureAdvice(dto.advice),
});

/**
 * listResaleSaleCandidates 读取指定采购单可登记为成交的候选订单；该端点只读本地订单表，不发起任何平台请求。
 * 采购单尚未上架时服务端返回 400（不是空列表），因此调用方必须先确认采购单已上架。
 */
export const listResaleSaleCandidates = async (purchaseId: number, options?: RequestControlOptions): Promise<ResaleSaleCandidate[]> => {
  // response 是候选订单列表接口返回的裸数组。
  const response = await runContractRequest(/* signal 控制候选订单读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/purchases/{purchase_id}/sale-candidates', { params: { path: { purchase_id: purchaseId } }, signal }), options);
  return (Array.isArray(response) ? response : []).map(toSaleCandidate);
};

/**
 * registerResaleSale 核对本地订单事实后登记一条销售单并返回落库后的完整记录。
 * 该端点只写本地台账，不发起任何平台请求；金额不可解析、订单不属于该采购单的上架账号与商品时服务端返回 400。
 */
export const registerResaleSale = async (purchaseId: number, draft: ResaleSaleDraft, options?: RequestControlOptions): Promise<ResaleSale> => {
  // response 是登记成功后的销售单传输对象。
  const response = await runContractRequest(/* signal 控制销售单登记请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/purchases/{purchase_id}/sales', { params: { path: { purchase_id: purchaseId } }, body: toSaleRequest(draft), signal }), options);
  return toSale(response);
};

/** listResaleSales 读取当前用户的全部销售单，按成交时间倒序；该端点只读本地数据，不接受任何查询参数。 */
export const listResaleSales = async (options?: RequestControlOptions): Promise<ResaleSale[]> => {
  // response 是销售单列表接口返回的裸数组。
  const response = await runContractRequest(/* signal 控制销售单列表请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/sales', { signal }), options);
  return (Array.isArray(response) ? response : []).map(toSale);
};

/** listResaleReturns 读取指定采购单名下的全部退货对账记录；该端点只读本地数据，采购单不存在时返回 404。 */
export const listResaleReturns = async (purchaseId: number, options?: RequestControlOptions): Promise<ResaleReturn[]> => {
  // response 是退货记录列表接口返回的裸数组。
  const response = await runContractRequest(/* signal 控制退货记录读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/purchases/{purchase_id}/returns', { params: { path: { purchase_id: purchaseId } }, signal }), options);
  return (Array.isArray(response) ? response : []).map(toReturn);
};

/**
 * addResaleReturn 追加一条退货对账记录并返回落库后的完整记录；退货是追加式事实记录，不存在更新或删除语义。
 * 卖出退货必须指向该采购单名下一条尚未退货的销售单；买入退款不得指定销售单，且要求采购单已售出。
 */
export const addResaleReturn = async (purchaseId: number, draft: ResaleReturnDraft, options?: RequestControlOptions): Promise<ResaleReturn> => {
  // response 是追加成功后的退货记录传输对象。
  const response = await runContractRequest(/* signal 控制退货登记请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/purchases/{purchase_id}/returns', { params: { path: { purchase_id: purchaseId } }, body: toReturnRequest(draft), signal }), options);
  return toReturn(response);
};

/** summarizeResaleProfits 读取按类目、批次与成交月份聚合的毛利看板；该端点只读本地数据，不发起任何平台请求。 */
export const summarizeResaleProfits = async (options?: RequestControlOptions): Promise<ResaleProfitSummary> => {
  // response 是毛利看板传输对象。
  const response = await runContractRequest(/* signal 控制毛利看板读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/profits/summary', { signal }), options);
  return toProfitSummary(response);
};

/**
 * listResalePressures 读取已上架未售且超过压货阈值的采购单与降价建议；该端点只读本地数据，不发起任何平台请求。
 * 压货提醒只提示：调用方不得据此自动改价，使用者也没有成本参数时返回空列表。
 */
export const listResalePressures = async (options?: RequestControlOptions): Promise<ResalePressure[]> => {
  // response 是压货提醒列表接口返回的裸数组。
  const response = await runContractRequest(/* signal 控制压货提醒读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/pressures', { signal }), options);
  return (Array.isArray(response) ? response : []).map(toPressure);
};

/**
 * toRepriceResult 把一次受控改价的响应传输对象转换为 UI 模型；金额保持服务端给出的元字符串，页面不重算。
 * skipped 为 true 时平台零请求，因此 beforePrice 与 appliedPrice 都不是新平台事实，页面不得据此展示价格变动。
 */
export const toRepriceResult = (dto: ResaleRepriceResponseTransport): ResaleRepriceResult => ({
  draftId: dto.draft_id,
  beforePrice: dto.before_price,
  appliedPrice: dto.applied_price,
  floorPrice: dto.floor_price,
  skipped: dto.skipped,
  reason: dto.reason,
});

/**
 * toRepriceEvent 把改价审计事件传输对象转换为 UI 模型；status 原样保留服务端给出的枚举值。
 * 审计是追加式事实记录，页面只展示，不提供任何修改或删除入口。
 */
export const toRepriceEvent = (dto: ResaleRepriceEventTransport): ResaleRepriceEvent => ({
  id: dto.id,
  purchaseId: dto.purchase_id,
  draftId: dto.draft_id,
  cookieId: dto.cookie_id,
  itemId: dto.item_id,
  beforePrice: dto.before_price,
  afterPrice: dto.after_price,
  floorPrice: dto.floor_price,
  status: dto.status,
  platformContacted: dto.platform_contacted,
  source: dto.source,
  reason: dto.reason,
  createdAt: dto.created_at,
});

/**
 * repriceResaleDraft 对一件已上架商品执行一次受控降价；confirm 必须为 true 才会发起真实平台请求。
 * 服务端对未二次确认、金额格式错误、跌破冻结底价、非降价、频率闸门与结果不确定分别返回 400 / 409 / 429；
 * 改价结果不确定时永久禁止自动重放，调用方不得重试。
 */
export const repriceResaleDraft = async (draftId: number, price: string, confirm: boolean, options?: RequestControlOptions): Promise<ResaleRepriceResult> => {
  // response 是受控改价响应传输对象；price 是元字符串，由服务端解析为分。
  const response = await runContractRequest(/* signal 控制草稿改价请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/drafts/{draft_id}/reprice', { params: { path: { draft_id: draftId } }, body: { price, confirm }, signal }), options);
  return toRepriceResult(response);
};

/**
 * listResaleRepriceEvents 读取当前用户的改价审计事件，按时间倒序；该端点只读本地数据，不发起任何平台请求。
 * limit 非正或非法时服务端返回 400，超过 1000 时服务端压到 1000；审计列表不保证包含全部历史事件。
 */
export const listResaleRepriceEvents = async (limit: number, options?: RequestControlOptions): Promise<ResaleRepriceEvent[]> => {
  // response 是改价审计事件列表接口返回的裸数组。
  const response = await runContractRequest(/* signal 控制改价审计读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/reprice-events', { params: { query: { limit } }, signal }), options);
  return (Array.isArray(response) ? response : []).map(toRepriceEvent);
};

/**
 * toListedItem 把一行本地在售商品传输对象转换为 UI 模型。
 * 只保留展示与接入提交所需字段，不携带任何凭证；金额保留服务端给出的元字符串，页面不重算。
 */
export const toListedItem = (dto: ItemTransport): ResaleListedItem => ({
  id: dto.id,
  cookieId: dto.cookie_id,
  itemId: dto.item_id,
  title: dto.item_title,
  category: dto.item_category,
  price: dto.item_price,
  image: dto.item_image,
  isMultiSpec: dto.is_multi_spec,
  multiQuantityDelivery: dto.multi_quantity_delivery,
});

/**
 * listResaleListedItems 读取当前用户的本地在售商品，供老商品接入选择。
 * 该端点只读本地 item_info 事实，零平台请求；接口不提供状态筛选参数，在售与软删一律由服务端判定。
 * cookieId 省略时返回当前用户全部账号的商品；传入时服务端会校验归属，不属于当前用户一律 403。
 */
export const listResaleListedItems = async (cookieId: string | undefined, options?: RequestControlOptions): Promise<ResaleListedItem[]> => {
  // response 是商品列表接口返回的裸数组；非数组载荷归一为空数组，避免页面遍历失败。
  const response = await runContractRequest(/* signal 控制在售商品读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/items', {
    params: { query: { cookie_id: cookieId } },
    signal,
  }), options);
  return (Array.isArray(response) ? response : []).map(toListedItem);
};

/**
 * toListedItemAdoptionRequest 把接入草稿转换为契约请求体。
 * confirm_physical_shipment 逐字提交使用者是否勾选，适配器绝不代为置真：缺失或为假时服务端一律 409 且不写入任何数据。
 * 底价留空时连同键一起省略，让服务端按成本公式推导；一旦填写则原样提交，由服务端拒绝零与负。
 */
const toListedItemAdoptionRequest = (draft: ResaleListedItemAdoptionDraft): ResaleListedItemAdoptionRequestTransport => ({
  cookie_id: draft.cookieId,
  item_id: draft.itemId,
  title: draft.title,
  category: draft.category,
  condition_note: draft.conditionNote,
  accessories: draft.accessories,
  buy_price: draft.buyPrice,
  buy_shipping: draft.buyShipping,
  sell_shipping: draft.sellShipping,
  target_profit: draft.targetProfit,
  ...(draft.floorPrice.trim() === '' ? {} : { floor_price: draft.floorPrice }),
  bought_at: draft.boughtAt,
  confirm_physical_shipment: draft.confirmPhysicalShipment,
});

/**
 * toListedItemAdoptionResult 把接入响应传输对象转换为 UI 模型。
 * 三个能力标记与 notices 全部原样保留：页面必须完整展示知识同步不可用与下架后状态不自动变更这两个事实，
 * 因此适配器不做任何「看起来都是成功」的过滤或合并。
 */
export const toListedItemAdoptionResult = (dto: ResaleListedItemAdoptionResponseTransport): ResaleListedItemAdoptionResult => ({
  purchase: toPurchase(dto.purchase),
  knowledgeSyncAvailable: dto.knowledge_sync_available,
  saleRegistrationAvailable: dto.sale_registration_available,
  shipmentGateChanged: dto.shipment_gate_changed,
  // notices 在响应不是数组时归一为空数组，避免页面遍历失败；数组内容逐条保留，不去重也不合并。
  notices: Array.isArray(dto.notices) ? [...dto.notices] : [],
});

/**
 * adoptResaleListedItem 把一件已在售的老商品接入转卖工作台，为它建立一张已上架采购单。
 * 该端点零平台请求，只读本地 item_info 事实；接入后该商品的所有订单都需登记快递单号才能自动确认发货。
 * confirmPhysicalShipment 为假时服务端一律 409 且不写入任何数据，适配器不得代为置真。
 */
export const adoptResaleListedItem = async (draft: ResaleListedItemAdoptionDraft, options?: RequestControlOptions): Promise<ResaleListedItemAdoptionResult> => {
  // response 是接入结果传输对象；notices 与三个能力标记必须原样展示给使用者。
  const response = await runContractRequest(/* signal 控制老商品接入请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/listed-items/adoptions', { body: toListedItemAdoptionRequest(draft), signal }), options);
  return toListedItemAdoptionResult(response);
};

/**
 * toListedItemRepriceResult 把一次老商品改价的响应传输对象转换为 UI 模型；金额保持服务端给出的元字符串，页面不重算。
 * skipped 为 true 时平台零请求，因此 beforePrice 与 appliedPrice 都不是新平台事实，页面不得据此展示价格变动。
 */
export const toListedItemRepriceResult = (dto: ResaleListedItemRepriceResponseTransport): ResaleListedItemRepriceResult => ({
  purchaseId: dto.purchase_id,
  beforePrice: dto.before_price,
  appliedPrice: dto.applied_price,
  floorPrice: dto.floor_price,
  skipped: dto.skipped,
  reason: dto.reason,
});

/**
 * repriceResaleListedItem 对一件已接入的老商品执行一次受控降价；confirm 必须为 true 才会发起真实平台请求。
 * 老商品没有上架草稿，因此走采购单改价端点而不是草稿改价端点；闸门顺序与草稿改价同语义且不可调整。
 * 与草稿改价共用同一套频率配额与熔断状态（按账号聚合）；429 表示频率受限，409 表示熔断或结果不确定且永久禁止自动重放。
 * 服务端刻意不提供批量改价，本函数一次调用只对应一件商品，调用方不得用循环扇出。
 */
export const repriceResaleListedItem = async (purchaseId: number, price: string, confirm: boolean, options?: RequestControlOptions): Promise<ResaleListedItemRepriceResult> => {
  // response 是老商品改价响应传输对象；price 是元字符串，由服务端解析为分。
  const response = await runContractRequest(/* signal 控制老商品改价请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/purchases/{purchase_id}/reprice', { params: { path: { purchase_id: purchaseId } }, body: { price, confirm }, signal }), options);
  return toListedItemRepriceResult(response);
};
