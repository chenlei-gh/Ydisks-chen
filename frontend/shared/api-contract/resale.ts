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
/** ResalePurchaseFromCandidateRequestTransport 表示生成的候选转采购覆盖值请求；全部字段可选，留空时采用候选预填值。 */
export type ResalePurchaseFromCandidateRequestTransport = components['schemas']['ResalePurchaseFromCandidateRequest'];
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
/** ResaleRiskFlagTransport 表示生成的单条卖家原文红旗信号；红旗是请人工复核的提醒，不是真伪结论，excerpt 恒为 raw_text 的连续子串。 */
export type ResaleRiskFlagTransport = components['schemas']['ResaleRiskFlag'];
/** ResaleCandidateTransport 表示生成的选品池候选响应；原文是候选的唯一事实来源，duplicate_of 只在录入响应里非空。 */
export type ResaleCandidateTransport = components['schemas']['ResaleCandidate'];
/** ResaleCandidateCreateRequestTransport 表示生成的候选录入请求；结构化字段一律由服务端解析产出，image_ids 省略即纯文本录入。 */
export type ResaleCandidateCreateRequestTransport = components['schemas']['ResaleCandidateCreateRequest'];
/** ResaleCandidateDecisionRequestTransport 表示生成的候选结论请求；空串表示清空结论。 */
export type ResaleCandidateDecisionRequestTransport = components['schemas']['ResaleCandidateDecisionRequest'];
/** ResaleFloorRequestTransport 表示生成的回收底价录入请求；floor_cents 为 0 表示清空底价，负值由服务端拒绝。 */
export type ResaleFloorRequestTransport = components['schemas']['ResaleFloorRequest'];
/** ResaleScreeningLayerTransport 表示生成的单层筛选留痕响应；金额为元字符串，可为负。 */
export type ResaleScreeningLayerTransport = components['schemas']['ResaleScreeningLayer'];
/** ResaleScreeningResultTransport 表示生成的四层筛选完整结论响应；calibrated 为 false 时预期售价不可信。 */
export type ResaleScreeningResultTransport = components['schemas']['ResaleScreeningResult'];
/** ResaleCandidateScreenBatchRequestTransport 表示生成的批量筛选请求；candidate_ids 为空数组时合法且服务端返回空数组。 */
export type ResaleCandidateScreenBatchRequestTransport = components['schemas']['ResaleCandidateScreenBatchRequest'];
/** ResaleCandidateScreeningEntryTransport 表示生成的带候选主键的筛选结论；响应已按日均毛利重排，主键是对应回具体候选的唯一依据。 */
export type ResaleCandidateScreeningEntryTransport = components['schemas']['ResaleCandidateScreeningEntry'];
/** ResaleInspectionTransport 表示生成的验货记录响应；记录只能追加，门禁只读最新一条的结论。 */
export type ResaleInspectionTransport = components['schemas']['ResaleInspection'];
/** ResaleInspectionRequestTransport 表示生成的验货记录请求；结论取值只有通过与不通过，不做未知即通过兜底。 */
export type ResaleInspectionRequestTransport = components['schemas']['ResaleInspectionRequest'];
/** ResaleDraftLocationTransport 表示生成的草稿发货地响应；发布实物时行政区划与省市必须非空且经纬度不能同时为零。 */
export type ResaleDraftLocationTransport = components['schemas']['ResaleDraftLocation'];
/** ResaleDraftTransport 表示生成的上架草稿响应；delisted 为已下架，uncertain 状态永久禁止自动重放。 */
export type ResaleDraftTransport = components['schemas']['ResaleDraft'];
/** ResaleDraftDelistRequestTransport 表示生成的草稿下架请求；confirm 必须为 true 才会发起平台下架请求。 */
export type ResaleDraftDelistRequestTransport = components['schemas']['ResaleDraftDelistRequest'];
/** ResaleDraftRequestTransport 表示生成的上架草稿请求；类目三字段与上架账号必填，标题与描述可留空由写稿端口填充。 */
export type ResaleDraftRequestTransport = components['schemas']['ResaleDraftRequest'];
/** ResaleDraftCategoryTransport 表示生成的发布类目；频道类目与淘宝类目在生成类型里可选，草稿校验却要求频道类目必填。 */
export type ResaleDraftCategoryTransport = components['schemas']['PublishCategoryResponse'];
/** ResaleDraftCategoryRecommendationRequestTransport 表示生成的类目推荐请求；该端点是真实平台请求，只能由用户明确点击触发一次。 */
export type ResaleDraftCategoryRecommendationRequestTransport = components['schemas']['CategoryRecommendationRequest'];
/** ResaleDraftCategoryRecommendationResponseTransport 表示生成的类目推荐响应；success 为 false 时类目字段不可信，不得写入草稿。 */
export type ResaleDraftCategoryRecommendationResponseTransport = components['schemas']['CategoryRecommendationResponse'];
/** ResaleSaleCandidateTransport 表示生成的可登记成交候选响应；金额原文只供人工核对，amount_valid 为 false 时禁止登记。 */
export type ResaleSaleCandidateTransport = components['schemas']['ResaleSaleCandidate'];
/** ResaleSaleTransport 表示生成的销售单响应；同一订单只能对应一条销售单。 */
export type ResaleSaleTransport = components['schemas']['ResaleSale'];
/** ResaleSaleRequestTransport 表示生成的销售单登记请求；成交时间缺省时由服务端按当前时间写入。 */
export type ResaleSaleRequestTransport = components['schemas']['ResaleSaleRequest'];
/** ResaleReturnTransport 表示生成的退货记录响应；买入退款的销售单主键恒为 0。 */
export type ResaleReturnTransport = components['schemas']['ResaleReturn'];
/** ResaleReturnRequestTransport 表示生成的退货登记请求；两个金额都按元字符串提交，空串按 0 处理。 */
export type ResaleReturnRequestTransport = components['schemas']['ResaleReturnRequest'];
/** ResaleProfitTotalsTransport 表示生成的毛利汇总响应；金额可为负，退货损耗与实际损失并列呈现而不得叠加。 */
export type ResaleProfitTotalsTransport = components['schemas']['ResaleProfitTotals'];
/** ResaleProfitCategoryRowTransport 表示生成的按类目聚合行；类目读不到时为空串。 */
export type ResaleProfitCategoryRowTransport = components['schemas']['ResaleProfitCategoryRow'];
/** ResaleProfitPurchaseRowTransport 表示生成的按批次聚合行；cost_known 为 false 时成本按 0 计入、毛利偏高。 */
export type ResaleProfitPurchaseRowTransport = components['schemas']['ResaleProfitPurchaseRow'];
/** ResaleProfitMonthRowTransport 表示生成的按成交月份聚合行；月份为 UTC 的 YYYY-MM，不含实际损失。 */
export type ResaleProfitMonthRowTransport = components['schemas']['ResaleProfitMonthRow'];
/** ResaleProfitSummaryTransport 表示生成的毛利看板响应；truncated 为 true 时不得被当作完整数据。 */
export type ResaleProfitSummaryTransport = components['schemas']['ResaleProfitSummary'];
/** ResalePressureAdviceTransport 表示生成的压货降价建议响应；预期售价未校准时建议价与下探幅度都是 0.00。 */
export type ResalePressureAdviceTransport = components['schemas']['ResalePressureAdvice'];
/** ResalePressureTransport 表示生成的压货提醒响应；上架时间恒为正，仅提示而不触发任何改价。 */
export type ResalePressureTransport = components['schemas']['ResalePressure'];
/** ResaleRepriceRequestTransport 表示生成的受控改价请求；confirm 必须为 true 才会发起真实平台降价。 */
export type ResaleRepriceRequestTransport = components['schemas']['ResaleRepriceRequest'];
/** ResaleRepriceResponseTransport 表示生成的受控改价响应；skipped 为 true 时平台零请求，三个金额单位都是元。 */
export type ResaleRepriceResponseTransport = components['schemas']['ResaleRepriceResponse'];
/** ResaleRepriceEventTransport 表示生成的改价审计事件；uncertain 表示结果不确定，永久禁止自动重放。 */
export type ResaleRepriceEventTransport = components['schemas']['ResaleRepriceEvent'];
/** ResaleListedItemAdoptionRequestTransport 表示生成的老商品接入请求；confirm_physical_shipment 必须为 true 否则服务端返回 409。 */
export type ResaleListedItemAdoptionRequestTransport = components['schemas']['ResaleListedItemAdoptionRequest'];
/** ResaleListedItemAdoptionResponseTransport 表示生成的老商品接入响应；knowledge_sync_available 恒为 false，notices 必须原样展示。 */
export type ResaleListedItemAdoptionResponseTransport = components['schemas']['ResaleListedItemAdoptionResponse'];
/** ResaleListedItemRepriceResponseTransport 表示生成的老商品改价响应；skipped 为 true 时平台零请求，三个金额单位都是元。 */
export type ResaleListedItemRepriceResponseTransport = components['schemas']['ResaleListedItemRepriceResponse'];
/** ResaleVisionPrefillRequestTransport 表示生成的验货视觉预填请求；只接受图片库主键，至少一张，不接受外链 URL。 */
export type ResaleVisionPrefillRequestTransport = components['schemas']['ResaleVisionPrefillRequest'];
/** ResaleVisionPrefillResponseTransport 表示生成的验货预填建议响应；is_prefill_suggestion 恒为 true，置信度取值只有 high / medium / low。 */
export type ResaleVisionPrefillResponseTransport = components['schemas']['ResaleVisionPrefillResponse'];
/** ResaleShippingLabelOCRRequestTransport 表示生成的面单识别请求；只传图片库主键，不接收运单号或承运商。 */
export type ResaleShippingLabelOCRRequestTransport = components['schemas']['ResaleShippingLabelOCRRequest'];
/** ResaleShippingLabelOCRResponseTransport 表示生成的面单识别建议响应；is_suggestion 恒为 true，提交仍走既有订单更新端点。 */
export type ResaleShippingLabelOCRResponseTransport = components['schemas']['ResaleShippingLabelOCRResponse'];
/** ResaleMarketDenoiseRequestTransport 表示生成的行情去噪请求；limit 省略或非正时取单次硬上限，超出硬上限返回 400。 */
export type ResaleMarketDenoiseRequestTransport = components['schemas']['ResaleMarketDenoiseRequest'];
/** ResaleConformalPriceBandTransport 表示生成的单批保守经验分位区间；金额单位是分，只有 status 为 ok 时下界才可被采信。 */
export type ResaleConformalPriceBandTransport = components['schemas']['ResaleConformalPriceBand'];
/** ResaleDenoiseSampleResultTransport 表示生成的单条样本去噪结论；样本原样返回，reason 在保留时为空串。 */
export type ResaleDenoiseSampleResultTransport = components['schemas']['ResaleDenoiseSampleResult'];
/** ResaleMarketDenoiseResponseTransport 表示生成的行情去噪完整结论；零平台请求、不落库，degraded 为 true 时必须展示 notes。 */
export type ResaleMarketDenoiseResponseTransport = components['schemas']['ResaleMarketDenoiseResponse'];
/** ResalePricingAdviceResponseTransport 表示生成的三档定价建议响应；金额单位是分，任何一档都不低于 floor_cents。 */
export type ResalePricingAdviceResponseTransport = components['schemas']['ResalePricingAdviceResponse'];
/** ResaleReconcileSettingsResponseTransport 表示生成的自动成交对账开关响应；enabled 为 true 才表示开启。 */
export type ResaleReconcileSettingsResponseTransport = components['schemas']['ResaleReconcileSettingsResponse'];
/** ResaleReconcileSettingsRequestTransport 表示生成的自动成交对账开关写入请求；enabled 必填且只写设置不回溯历史。 */
export type ResaleReconcileSettingsRequestTransport = components['schemas']['ResaleReconcileSettingsRequest'];
/** ResaleReconcileCaseStatusRequestTransport 表示生成的对账待办状态更新请求；只允许 resolved 或 dismissed。 */
export type ResaleReconcileCaseStatusRequestTransport = components['schemas']['ResaleReconcileCaseStatusRequest'];
/** ResaleReconcileCaseResponseTransport 表示生成的对账待办响应；金额为元字符串，不含内部去重键。 */
export type ResaleReconcileCaseResponseTransport = components['schemas']['ResaleReconcileCaseResponse'];
/** ResaleDraftPricingSummaryResponseTransport 表示生成的草稿生效价汇总响应；金额单位为元字符串。 */
export type ResaleDraftPricingSummaryResponseTransport = components['schemas']['ResaleDraftPricingSummaryResponse'];
/** ResaleManagedCircuitResponseTransport 表示生成的账号托管熔断状态响应；circuit_open 为 true 时该账号托管暂停。 */
export type ResaleManagedCircuitResponseTransport = components['schemas']['ResaleManagedCircuitResponse'];
/** ResaleManagedRepriceSettingsResponseTransport 表示生成的托管全局设置响应；enabled 默认 false，circuits 为非 null 数组。 */
export type ResaleManagedRepriceSettingsResponseTransport = components['schemas']['ResaleManagedRepriceSettingsResponse'];
/** ResaleManagedRepriceSettingsRequestTransport 表示生成的托管全局开关请求；enabled 必须显式提供。 */
export type ResaleManagedRepriceSettingsRequestTransport = components['schemas']['ResaleManagedRepriceSettingsRequest'];
/** ResaleManagedPolicyResponseTransport 表示生成的单品托管白名单策略响应；金额均为元字符串。 */
export type ResaleManagedPolicyResponseTransport = components['schemas']['ResaleManagedPolicyResponse'];
/** ResaleManagedPolicyUpsertRequestTransport 表示生成的单品托管白名单写入请求；min_price 为元字符串，金额上下限由服务端校验。 */
export type ResaleManagedPolicyUpsertRequestTransport = components['schemas']['ResaleManagedPolicyUpsertRequest'];
/** ResaleManagedCircuitResetRequestTransport 表示生成的托管熔断人工复位请求；confirm 必须为 true。 */
export type ResaleManagedCircuitResetRequestTransport = components['schemas']['ResaleManagedCircuitResetRequest'];
/** ResaleManagedRunRequestTransport 表示生成的托管单轮执行请求；不接受业务参数，仅允许空对象。 */
export type ResaleManagedRunRequestTransport = components['schemas']['ResaleManagedRunRequest'];
/** ResaleManagedRunResponseTransport 表示生成的托管单轮执行结果；金额为元字符串，circuit_tripped 为 true 表示触发熔断。 */
export type ResaleManagedRunResponseTransport = components['schemas']['ResaleManagedRunResponse'];
/** ResaleStaleLadderRungResponseTransport 表示生成的单档调价阶梯响应；target_price 为元字符串且不低于有效底价。 */
export type ResaleStaleLadderRungResponseTransport = components['schemas']['ResaleStaleLadderRungResponse'];
/** ResaleStaleAdviceResponseTransport 表示生成的滞销调价参谋响应；金额为元字符串，rungs 为非 null 数组。 */
export type ResaleStaleAdviceResponseTransport = components['schemas']['ResaleStaleAdviceResponse'];
/** ResaleCopyAdviceResponseTransport 表示生成的换题文案建议响应；writeback_available 恒为 false，不提供平台写回。 */
export type ResaleCopyAdviceResponseTransport = components['schemas']['ResaleCopyAdviceResponse'];
/** ResaleDailyBriefSettingsResponseTransport 表示生成的每日简报开关与时间响应传输契约。 */
export type ResaleDailyBriefSettingsResponseTransport = components['schemas']['ResaleDailyBriefSettingsResponse'];
/** ResaleDailyBriefSettingsRequestTransport 表示生成的每日简报开关与时间写入请求传输契约。 */
export type ResaleDailyBriefSettingsRequestTransport = components['schemas']['ResaleDailyBriefSettingsRequest'];
/** ResaleDailyBriefPreviewRequestTransport 表示生成的每日简报预览可选 AI 开关请求传输契约。 */
export type ResaleDailyBriefPreviewRequestTransport = components['schemas']['ResaleDailyBriefPreviewRequest'];
/** ResaleDailyBriefEmptyRequestTransport 表示生成的每日简报手动发送空对象请求传输契约。 */
export type ResaleDailyBriefEmptyRequestTransport = components['schemas']['ResaleDailyBriefEmptyRequest'];
/** ResaleBriefWindowMetricsResponseTransport 表示生成的简报半开窗口经营与 AI 用量指标；金额为元字符串传输契约。 */
export type ResaleBriefWindowMetricsResponseTransport = components['schemas']['ResaleBriefWindowMetricsResponse'];
/** ResaleBriefPressureItemResponseTransport 表示生成的简报压货提示明细；金额字段为元字符串传输契约。 */
export type ResaleBriefPressureItemResponseTransport = components['schemas']['ResaleBriefPressureItemResponse'];
/** ResaleBriefReconcileItemResponseTransport 表示生成的简报待核对明细；amount 为元字符串传输契约。 */
export type ResaleBriefReconcileItemResponseTransport = components['schemas']['ResaleBriefReconcileItemResponse'];
/** ResaleBriefAccountHealthResponseTransport 表示生成的简报账号数量与运行时状态快照传输契约。 */
export type ResaleBriefAccountHealthResponseTransport = components['schemas']['ResaleBriefAccountHealthResponse'];
/** ResaleDailyBriefMetricsResponseTransport 表示生成的每日简报结构化指标汇总；嵌套金额均为元字符串传输契约。 */
export type ResaleDailyBriefMetricsResponseTransport = components['schemas']['ResaleDailyBriefMetricsResponse'];
/** ResaleDailyBriefRunResponseTransport 表示生成的每日简报运行台账响应；时间字段为 Unix 秒传输契约。 */
export type ResaleDailyBriefRunResponseTransport = components['schemas']['ResaleDailyBriefRunResponse'];
/** ResaleDailyBriefResultResponseTransport 表示生成的每日简报生成结果；含运行台账与结构化指标传输契约。 */
export type ResaleDailyBriefResultResponseTransport = components['schemas']['ResaleDailyBriefResultResponse'];
/** ResaleJSCategoryItemResponseTransport 表示生成的James-Stein 单类目收缩观察明细；比率均为 bps 整数传输契约。 */
export type ResaleJSCategoryItemResponseTransport = components['schemas']['ResaleJSCategoryItemResponse'];
/** ResaleJSModelResponseTransport 表示生成的经验贝叶斯让幅收缩模型结果传输契约。 */
export type ResaleJSModelResponseTransport = components['schemas']['ResaleJSModelResponse'];
/** ResaleMVTSignalItemResponseTransport 表示生成的边际价值止损单件信号；金额字段均为元字符串传输契约。 */
export type ResaleMVTSignalItemResponseTransport = components['schemas']['ResaleMVTSignalItemResponse'];
/** ResaleMVTModelResponseTransport 表示生成的边际价值止损模型结果；switch_cost 为元字符串传输契约。 */
export type ResaleMVTModelResponseTransport = components['schemas']['ResaleMVTModelResponse'];
/** ResaleKellyCategoryItemResponseTransport 表示生成的分数凯利单品类仓位观察；上限金额为元字符串传输契约。 */
export type ResaleKellyCategoryItemResponseTransport = components['schemas']['ResaleKellyCategoryItemResponse'];
/** ResaleKellyModelResponseTransport 表示生成的分数凯利模型汇总结果传输契约。 */
export type ResaleKellyModelResponseTransport = components['schemas']['ResaleKellyModelResponse'];
/** ResaleAdvancedModelsSnapshotResponseTransport 表示生成的四个进阶统计模型的只读快照响应传输契约。 */
export type ResaleAdvancedModelsSnapshotResponseTransport = components['schemas']['ResaleAdvancedModelsSnapshotResponse'];
/** ResaleBOCPDResponseTransport 表示生成的低频 BOCPD 变点观察结果；参考与最新中位数为元字符串传输契约。 */
export type ResaleBOCPDResponseTransport = components['schemas']['ResaleBOCPDResponse'];

/** ResaleSourcingProviderResponseTransport 表示生成的货源平台能力描述传输契约。 */
export type ResaleSourcingProviderResponseTransport = components['schemas']['ResaleSourcingProviderResponse'];
/** ResaleSourcingOfferResponseTransport 表示生成的货源商品响应传输契约，金额单位均为分。 */
export type ResaleSourcingOfferResponseTransport = components['schemas']['ResaleSourcingOfferResponse'];
/** ResaleSourcingOfferCreateRequestTransport 表示生成的手动/半自动货源导入请求传输契约。 */
export type ResaleSourcingOfferCreateRequestTransport = components['schemas']['ResaleSourcingOfferCreateRequest'];
/** ResaleSourcingOfferUpdateRequestTransport 表示生成的货源局部更新请求传输契约。 */
export type ResaleSourcingOfferUpdateRequestTransport = components['schemas']['ResaleSourcingOfferUpdateRequest'];
/** ResaleDropshipBindListingRequestTransport 表示生成的货源绑定闲鱼商品直发映射请求传输契约。 */
export type ResaleDropshipBindListingRequestTransport = components['schemas']['ResaleDropshipBindListingRequest'];
/** ResaleDropshipListingResponseTransport 表示生成的直发商品映射响应传输契约。 */
export type ResaleDropshipListingResponseTransport = components['schemas']['ResaleDropshipListingResponse'];
/** ResaleDropshipTaskResponseTransport 表示生成的脱敏直发待采购任务传输契约，不含收件人明文。 */
export type ResaleDropshipTaskResponseTransport = components['schemas']['ResaleDropshipTaskResponse'];
/** ResaleDropshipTaskDetailResponseTransport 表示生成的单条直发任务审计详情传输契约。 */
export type ResaleDropshipTaskDetailResponseTransport = components['schemas']['ResaleDropshipTaskDetailResponse'];
/** ResaleDropshipSyncResponseTransport 表示生成的本地订单同步直发队列结果传输契约。 */
export type ResaleDropshipSyncResponseTransport = components['schemas']['ResaleDropshipSyncResponse'];
/** ResaleDropshipUpstreamOrderRequestTransport 表示生成的人工登记上游采购单号请求传输契约。 */
export type ResaleDropshipUpstreamOrderRequestTransport = components['schemas']['ResaleDropshipUpstreamOrderRequest'];
/** ResaleDropshipReviewRequestTransport 表示生成的人工核查、取消或恢复直发任务请求传输契约。 */
export type ResaleDropshipReviewRequestTransport = components['schemas']['ResaleDropshipReviewRequest'];
