// resale 只公开 OpenAPI 生成的转卖台账传输类型；UI 模型属于 resale feature。
import type { components } from './generated/schema';

/** ResalePurchaseTransport 表示生成的采购单响应。 */
export type ResalePurchaseTransport = components['schemas']['ResalePurchase'];
/** ResalePurchaseRequestTransport 表示生成的采购单请求，底价由服务端冻结因此不含底价字段。 */
export type ResalePurchaseRequestTransport = components['schemas']['ResalePurchaseRequest'];
/** ResaleCostSettingsTransport 表示生成的成本参数响应，费率单位为万分比。 */
export type ResaleCostSettingsTransport = components['schemas']['ResaleCostSettings'];
/** ResaleCostSettingsRequestTransport 表示生成的成本参数请求。 */
export type ResaleCostSettingsRequestTransport = components['schemas']['ResaleCostSettingsRequest'];
/** ResaleMarketSampleTransport 表示生成的行情样本响应；金额为元字符串，卖家标识与详情链接只供人工核对。 */
export type ResaleMarketSampleTransport = components['schemas']['ResaleMarketSample'];
/** ResaleMarketStatsTransport 表示生成的行情统计响应；包邮占比单位为万分比。 */
export type ResaleMarketStatsTransport = components['schemas']['ResaleMarketStats'];
/** ResaleMarketSearchResultTransport 表示生成的一次手动行情搜索结果响应；has_more 仅供展示，服务端永不自动翻页。 */
export type ResaleMarketSearchResultTransport = components['schemas']['ResaleMarketSearchResult'];
/** ResaleMarketSearchRequestTransport 表示生成的行情搜索请求；账号必须属于当前登录用户。 */
export type ResaleMarketSearchRequestTransport = components['schemas']['ResaleMarketSearchRequest'];
/** ResaleParsedCandidateTransport 表示生成的候选解析结果响应；不含任何真伪或真实成色结论。 */
export type ResaleParsedCandidateTransport = components['schemas']['ResaleParsedCandidate'];
/** ResaleCandidateTransport 表示生成的选品池候选响应；原文是候选的唯一事实来源。 */
export type ResaleCandidateTransport = components['schemas']['ResaleCandidate'];
/** ResaleCandidateCreateRequestTransport 表示生成的候选录入请求；结构化字段一律由服务端解析产出，调用方不得直接指定。 */
export type ResaleCandidateCreateRequestTransport = components['schemas']['ResaleCandidateCreateRequest'];
/** ResaleCandidateDecisionRequestTransport 表示生成的候选结论请求；空串表示清空结论。 */
export type ResaleCandidateDecisionRequestTransport = components['schemas']['ResaleCandidateDecisionRequest'];
/** ResaleScreeningLayerTransport 表示生成的单层筛选留痕响应；金额为元字符串，可为负。 */
export type ResaleScreeningLayerTransport = components['schemas']['ResaleScreeningLayer'];
/** ResaleScreeningResultTransport 表示生成的四层筛选完整结论响应；calibrated 为 false 时预期售价不可信。 */
export type ResaleScreeningResultTransport = components['schemas']['ResaleScreeningResult'];
/** ResaleInspectionTransport 表示生成的验货记录响应；记录只能追加，门禁只读最新一条的结论。 */
export type ResaleInspectionTransport = components['schemas']['ResaleInspection'];
/** ResaleInspectionRequestTransport 表示生成的验货记录请求；结论取值只有通过与不通过，不做未知即通过兜底。 */
export type ResaleInspectionRequestTransport = components['schemas']['ResaleInspectionRequest'];
/** ResaleDraftLocationTransport 表示生成的草稿发货地响应；发布实物时行政区划与省市必须非空且经纬度不能同时为零。 */
export type ResaleDraftLocationTransport = components['schemas']['ResaleDraftLocation'];
/** ResaleDraftTransport 表示生成的上架草稿响应；uncertain 状态永久禁止自动重放。 */
export type ResaleDraftTransport = components['schemas']['ResaleDraft'];
/** ResaleDraftRequestTransport 表示生成的上架草稿请求；类目三字段与上架账号必填，标题与描述可留空由写稿端口填充。 */
export type ResaleDraftRequestTransport = components['schemas']['ResaleDraftRequest'];
/** ResaleDraftCategoryTransport 表示生成的发布类目；频道类目与淘宝类目在生成类型里可选，草稿校验却要求频道类目必填。 */
export type ResaleDraftCategoryTransport = components['schemas']['PublishCategoryResponse'];
/** ResaleDraftCategoryRecommendationRequestTransport 表示生成的类目推荐请求；该端点是真实平台请求，只能由用户明确点击触发一次。 */
export type ResaleDraftCategoryRecommendationRequestTransport = components['schemas']['CategoryRecommendationRequest'];
/** ResaleDraftCategoryRecommendationResponseTransport 表示生成的类目推荐响应；success 为 false 时类目字段不可信，不得写入草稿。 */
export type ResaleDraftCategoryRecommendationResponseTransport = components['schemas']['CategoryRecommendationResponse'];
