import { contractClient, runContractRequest } from '../../../shared/api-contract/client';
import type { AccountTransport } from '../../../shared/api-contract/accounts';
import type {
  ResaleCandidateCreateRequestTransport,
  ResaleCandidateDecisionRequestTransport,
  ResaleCandidateTransport,
  ResaleCostSettingsRequestTransport,
  ResaleCostSettingsTransport,
  ResaleMarketSampleTransport,
  ResaleMarketSearchResultTransport,
  ResaleMarketStatsTransport,
  ResaleParsedCandidateTransport,
  ResalePurchaseRequestTransport,
  ResalePurchaseTransport,
  ResaleScreeningLayerTransport,
  ResaleScreeningResultTransport,
} from '../../../shared/api-contract/resale';
import type { RequestControlOptions } from '../../../shared/http/client';
import type {
  ResaleAccountOption,
  ResaleCandidate,
  ResaleCandidateDecision,
  ResaleCostSettings,
  ResaleCostSettingsDraft,
  ResaleMarketSample,
  ResaleMarketSearchResult,
  ResaleMarketStats,
  ResaleParsedCandidate,
  ResalePurchase,
  ResalePurchaseDraft,
  ResalePurchaseStatus,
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
  createdAt: dto.created_at,
  updatedAt: dto.updated_at,
});

/** toCostSettings 把成本参数传输对象转换为 UI 模型；费率保持万分比整数，由页面负责展示换算。 */
export const toCostSettings = (dto: ResaleCostSettingsTransport): ResaleCostSettings => ({
  platformFeeBps: dto.platform_fee_bps,
  returnLossBps: dto.return_loss_bps,
  defaultSellShipping: dto.default_sell_shipping,
  defaultTargetProfit: dto.default_target_profit,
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

/** toCandidate 把候选传输对象转换为 UI 模型；原文是唯一事实来源，解析结果只是辅助。 */
export const toCandidate = (dto: ResaleCandidateTransport): ResaleCandidate => ({
  id: dto.id,
  rawText: dto.raw_text,
  parsed: toParsedCandidate(dto.parsed),
  decision: toCandidateDecision(dto.decision),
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

/** listResaleAccountOptions 读取可用于行情搜索的账号摘要；只取非敏感字段，账号归属仍由服务端按会话校验。 */
export const listResaleAccountOptions = async (options?: RequestControlOptions): Promise<ResaleAccountOption[]> => {
  // response 是账号详情列表接口返回的裸数组。
  const response = await runContractRequest(/* signal 控制账号摘要读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/accounts/details', { signal }), options);
  return (Array.isArray(response) ? response : []).map(toAccountOption);
};
