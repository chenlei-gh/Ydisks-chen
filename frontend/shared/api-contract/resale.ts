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
