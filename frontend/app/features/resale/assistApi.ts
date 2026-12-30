import type { RequestControlOptions } from '../../../shared/http/client';
import {
  contractClient,
  runContractRequest,
  toCandidate,
  toMarketSample,
  type ResaleCandidateCreateRequestTransport,
  type ResaleConformalPriceBandTransport,
  type ResaleDenoiseSampleResultTransport,
  type ResaleMarketDenoiseRequestTransport,
  type ResaleMarketDenoiseResponseTransport,
  type ResalePricingAdviceResponseTransport,
  type ResaleVisionPrefillRequestTransport,
  type ResaleVisionPrefillResponseTransport,
} from './api';
import {
  RESALE_MARKET_DENOISE_LIMIT,
  type ResaleAssistConfidence,
  type ResaleCandidateWithImages,
  type ResaleConformalBandStatus,
  type ResaleConformalPriceBand,
  type ResaleDenoiseSampleResult,
  type ResaleMarketDenoise,
  type ResalePricingAdvice,
  type ResaleVisionPrefill,
} from './assistTypes';

/** toBandStatus 把服务端区间状态收敛到受支持的四种取值；未知取值保守归为 insufficient，绝不误标为可采信。 */
const toBandStatus = (raw: string): ResaleConformalBandStatus => {
  if (raw === 'ok' || raw === 'low_confidence' || raw === 'all_noise') return raw;
  if (raw === 'insufficient') return 'insufficient';
  return 'insufficient';
};

/** normalizeAssistConfidence 镜像服务端 normalizeVisionConfidence：键名去空白，空键丢弃；值只保留 high/medium，其余归为 low。 */
const normalizeAssistConfidence = (raw: Record<string, string> | undefined): Record<string, ResaleAssistConfidence> => {
  // normalized 保存清洗后的字段置信标记；入参非对象或数组时保持空对象。
  const normalized: Record<string, ResaleAssistConfidence> = {};
  if (raw === null || typeof raw !== 'object' || Array.isArray(raw)) return normalized;
  for (const /* entry 是当前遍历到的键值对。 */ entry of Object.entries(raw)) {
    // key 是当前字段去除首尾空白后的键名。
    const key = entry[0].trim();
    // level 是当前字段的原始置信标记。
    const level = entry[1];
    if (key === '') continue;
    // value 是统一小写后的置信标记，用于大小写不敏感的 high/medium 判定。
    const value = String(level ?? '').trim().toLowerCase();
    if (value === 'high') normalized[key] = 'high';
    else if (value === 'medium') normalized[key] = 'medium';
    else normalized[key] = 'low';
  }
  return normalized;
};

/** toVisionPrefill 把视觉预填建议传输对象转换为 UI 模型；模型不含验货结论字段，isPrefillSuggestion 原样映射。 */
export const toVisionPrefill = (dto: ResaleVisionPrefillResponseTransport): ResaleVisionPrefill => ({
  appearance: dto.appearance,
  suspectedDefects: dto.suspected_defects,
  accessories: dto.accessories,
  serialNo: dto.serial_no,
  confidence: normalizeAssistConfidence(dto.confidence),
  notes: Array.isArray(dto.notes) ? [...dto.notes] : [],
  isPrefillSuggestion: Boolean(dto.is_prefill_suggestion),
});

/** toConformalBand 把保守区间传输对象转换为 UI 模型；金额保持整数分不换算，未知状态收敛为 insufficient。 */
export const toConformalBand = (dto: ResaleConformalPriceBandTransport): ResaleConformalPriceBand => ({
  status: toBandStatus(dto.status),
  validSamples: dto.valid_samples,
  lowerCents: dto.lower_cents,
  upperCents: dto.upper_cents,
  medianCents: dto.median_cents,
  relativeWidthBps: dto.relative_width_bps,
  reason: dto.reason,
});

/** toDenoiseSampleResult 把单条样本去噪结论转换为 UI 模型；样本复用既有行情样本转换器。 */
export const toDenoiseSampleResult = (dto: ResaleDenoiseSampleResultTransport): ResaleDenoiseSampleResult => ({
  sample: toMarketSample(dto.sample),
  keep: dto.keep,
  reason: dto.reason,
});

/** toMarketDenoise 把一次行情去噪结论转换为 UI 模型；结果与提示数组防御性复制，非数组归空数组。 */
export const toMarketDenoise = (dto: ResaleMarketDenoiseResponseTransport): ResaleMarketDenoise => ({
  keyword: dto.keyword,
  results: (Array.isArray(dto.results) ? dto.results : []).map(toDenoiseSampleResult),
  keptCount: dto.kept_count,
  droppedCount: dto.dropped_count,
  degraded: dto.degraded,
  degradedReason: dto.degraded_reason,
  band: toConformalBand(dto.band),
  notes: Array.isArray(dto.notes) ? [...dto.notes] : [],
});

/** toPricingAdvice 把三档定价建议传输对象转换为 UI 模型；全部金额保持整数分，bandStatus 未知时收敛为 insufficient。 */
export const toPricingAdvice = (dto: ResalePricingAdviceResponseTransport): ResalePricingAdvice => ({
  purchaseId: dto.purchase_id,
  floorCents: dto.floor_cents,
  listPriceCents: dto.list_price_cents,
  targetPriceCents: dto.target_price_cents,
  marketLowerCents: dto.market_lower_cents,
  marketUpperCents: dto.market_upper_cents,
  bandStatus: toBandStatus(dto.band_status),
  notes: Array.isArray(dto.notes) ? [...dto.notes] : [],
});

/** prefillResaleInspectionVision 请求一次验货视觉预填；一次用户点击最多触发一次模型请求，取消由 options.signal 控制。 */
export const prefillResaleInspectionVision = async (
  purchaseId: number,
  imageIDs: number[],
  options?: RequestControlOptions,
): Promise<ResaleVisionPrefill> => {
  // request 是视觉预填请求体；只提交图片库主键副本，不接受外链地址。
  const request: ResaleVisionPrefillRequestTransport = { image_ids: [...imageIDs] };
  // response 是服务端返回的视觉预填建议传输对象。
  const response = await runContractRequest(
    /* signal 控制本次视觉预填请求的取消与超时。 */ signal => contractClient.POST('/api/v1/resale/purchases/{purchase_id}/inspections/prefill-vision', {
      params: { path: { purchase_id: purchaseId } },
      body: request,
      signal,
    }),
    options,
  );
  return toVisionPrefill(response);
};

/** denoiseResaleMarketSamples 按关键词读取本地已落库样本做一次去噪；limit 非正时省略该字段交由服务端取硬上限。 */
export const denoiseResaleMarketSamples = async (
  keyword: string,
  limit: number = RESALE_MARKET_DENOISE_LIMIT,
  options?: RequestControlOptions,
): Promise<ResaleMarketDenoise> => {
  // request 是去噪请求体；limit 为正整数时显式携带，非正时省略以使用服务端硬上限。
  const request: ResaleMarketDenoiseRequestTransport = limit > 0 ? { keyword, limit } : { keyword };
  // response 是服务端返回的去噪完整结论传输对象。
  const response = await runContractRequest(
    /* signal 控制本次行情去噪请求的取消与超时。 */ signal => contractClient.POST('/api/v1/resale/market/samples/denoise', { body: request, signal }),
    options,
  );
  return toMarketDenoise(response);
};

/** adviseResalePricing 请求单张采购单的三档定价建议；契约无请求体，绝不传 body 字段，底价也不随请求上送。 */
export const adviseResalePricing = async (
  purchaseId: number,
  options?: RequestControlOptions,
): Promise<ResalePricingAdvice> => {
  // response 是服务端返回的三档定价建议传输对象。
  const response = await runContractRequest(
    /* signal 控制本次三档定价建议请求的取消与超时。 */ signal => contractClient.POST('/api/v1/resale/purchases/{purchase_id}/pricing-advice', {
      params: { path: { purchase_id: purchaseId } },
      signal,
    }),
    options,
  );
  return toPricingAdvice(response);
};

/** addResaleCandidateWithImages 录入带实拍图的候选；纯文本时省略 image_ids，成功后返回候选与疑似重复主键列表。 */
export const addResaleCandidateWithImages = async (
  rawText: string,
  imageIDs: number[],
  options?: RequestControlOptions,
): Promise<ResaleCandidateWithImages> => {
  // request 是候选创建请求体；附图时复制图片主键数组，纯文本录入时不携带 image_ids 字段。
  const request: ResaleCandidateCreateRequestTransport = imageIDs.length > 0
    ? { raw_text: rawText, image_ids: [...imageIDs] }
    : { raw_text: rawText };
  // response 是创建成功的候选传输对象；重复主键仅在本响应里可能非空。
  const response = await runContractRequest(
    /* signal 控制本次候选带图录入请求的取消与超时。 */ signal => contractClient.POST('/api/v1/resale/candidates', { body: request, signal }),
    options,
  );
  // candidate 是已转换的候选 UI 模型；duplicateOf 复用其已做非数组防御的列表。
  const candidate = toCandidate(response);
  return { candidate, duplicateOf: [...candidate.duplicateOf] };
};
