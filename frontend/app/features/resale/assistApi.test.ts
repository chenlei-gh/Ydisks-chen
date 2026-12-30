import { beforeEach, describe, expect, test, vi } from 'vitest';

// postMock 是契约客户端 POST 方法的可控替身，记录每次调用的路径与参数。
const { postMock } = vi.hoisted(/* clientMockFactory 创建候选辅助链路共用的 POST 替身。 */ () => ({ postMock: vi.fn() }));

vi.mock('../../../shared/api-contract/client', /* contractModuleFactory 提供适配器所需的契约客户端替身与请求执行器。 */ () => ({
  // contractClient 只暴露辅助适配器用到的 POST 方法。
  contractClient: { POST: postMock },
  // runContractRequest 复刻真实执行器的 signal 透传、错误 envelope 抛出与取消语义，便于验证适配器透传参数。
  runContractRequest: async (
    // execute 是适配器传入的单次请求动作。
    execute: (signal: AbortSignal) => Promise<{ /** data 是成功响应体。 */ data?: unknown; /** error 是失败 envelope 载荷。 */ error?: unknown }>,
    // options 是调用方传入的取消与超时控制选项。
    options?: { /** signal 是外部取消信号。 */ signal?: AbortSignal },
  ) => {
    // controller 是未传外部信号时的内部取消控制器。
    const controller = new AbortController();
    // signal 是本次请求实际使用的取消信号。
    const signal = options?.signal ?? controller.signal;
    // result 是单次请求动作返回的成功或失败封装。
    const result = await execute(signal);
    if (signal.aborted) throw new Error('请求已取消');
    if (result.error !== undefined) throw new Error('上游失败');
    return result.data;
  },
}));

import {
  addResaleCandidateWithImages,
  adviseResalePricing,
  denoiseResaleMarketSamples,
  prefillResaleInspectionVision,
  toConformalBand,
  toDenoiseSampleResult,
  toMarketDenoise,
  toPricingAdvice,
  toVisionPrefill,
} from './assistApi';
import type {
  ResaleConformalPriceBandTransport,
  ResaleDenoiseSampleResultTransport,
  ResaleMarketDenoiseResponseTransport,
  ResalePricingAdviceResponseTransport,
  ResaleVisionPrefillResponseTransport,
} from '../../../shared/api-contract/resale';

// marketSampleTransport 是行情样本测试载荷，字段与 ResaleMarketSample 契约一致。
const marketSampleTransport = {
  id: 4, keyword: 'iPad Pro', category: '平板电脑', item_id: 'item-1', title: 'iPad Pro 11', price: '199.00',
  shipping: '0.00', free_shipping: true, want_count: 3, sold_count: 1, condition_text: '几乎全新',
  seller_id: 'seller-1', detail_url: 'https://example.invalid/item/1', image_url: '', sampled_at: 5, created_at: 6,
};

// candidateTransport 是候选录入响应测试载荷，附带一条重复主键与一条红旗。
const candidateTransport = {
  id: 8, raw_text: 'iPad Pro 11 1200 包邮',
  parsed: {
    category: '平板电脑', brand: 'Apple', model: 'iPad Pro 11', condition: '几乎全新', accessories: '',
    free_shipping: true, ask_price: '1200.00', ask_shipping: '0.00', source_item_id: '', source_url: '',
    confidence: {}, notes: [],
  },
  decision: '', resale_floor_cents: 0, resale_floor_source: '',
  risk_flags: [{ rule_id: 'high_shipping', name: '高运费陷阱', excerpt: '不包邮' }], duplicate_of: [3],
  created_at: 1, updated_at: 2,
};

// visionDto 是视觉预填响应的基础传输对象。
const visionDto: ResaleVisionPrefillResponseTransport = {
  appearance: '边框轻微划痕', suspected_defects: '屏幕角落亮点待确认', accessories: '充电器', serial_no: 'C02ABC',
  confidence: { appearance: 'high' }, notes: ['需人工核对'], is_prefill_suggestion: true,
};

// bandDto 是保守区间的基础传输对象。
const bandDto: ResaleConformalPriceBandTransport = {
  status: 'ok', valid_samples: 10, lower_cents: 123456, upper_cents: 150000, median_cents: 135000, relative_width_bps: 2000, reason: '',
};

// denoiseItemDto 是单条去噪结论的基础传输对象。
const denoiseItemDto: ResaleDenoiseSampleResultTransport = { sample: marketSampleTransport, keep: false, reason: '配件' };

// denoiseDto 是行情去噪响应的基础传输对象。
const denoiseDto: ResaleMarketDenoiseResponseTransport = {
  keyword: 'iPad Pro', results: [denoiseItemDto], kept_count: 0, dropped_count: 1,
  degraded: true, degraded_reason: '模型未配置', band: bandDto, notes: ['已降级'],
};

// pricingDto 是三档定价建议的基础传输对象。
const pricingDto: ResalePricingAdviceResponseTransport = {
  purchase_id: 21, floor_cents: 100000, list_price_cents: 130000, target_price_cents: 120000,
  market_lower_cents: 115000, market_upper_cents: 140000, band_status: 'ok', notes: ['仅供参考'],
};

describe('转卖辅助 API 适配器', /* 测试组验证五个 DTO 转换器与四个端点适配器的字段映射、归一化、路径和请求体。 */ () => {
  beforeEach(/* 测试前重置 POST 替身并给出默认成功响应。 */ () => {
    vi.clearAllMocks();
    postMock.mockResolvedValue({ data: visionDto, response: new Response(null, { status: 200 }) });
  });

  test('视觉预填转换映射四个字段并收敛未知置信度', /* 测试回调验证 confidence 非 high/medium 一律归 low 且空键丢弃。 */ () => {
    expect(toVisionPrefill(visionDto)).toEqual({
      appearance: '边框轻微划痕', suspectedDefects: '屏幕角落亮点待确认', accessories: '充电器', serialNo: 'C02ABC',
      confidence: { appearance: 'high' }, notes: ['需人工核对'], isPrefillSuggestion: true,
    });
    // messyConfidence 覆盖大小写、首尾空白、空键、未知级别与非 high/medium 回落分支。
    const messyConfidence = toVisionPrefill({
      ...visionDto,
      confidence: { ' serialNo ': ' MEDIUM ', appearance: 'HIGH', accessories: 'urgent', suspectedDefects: '', '   ': 'high', other: undefined as unknown as string },
      notes: null as unknown as string[],
    });
    expect(messyConfidence.confidence).toEqual({ serialNo: 'medium', appearance: 'high', accessories: 'low', suspectedDefects: 'low', other: 'low' });
    expect(messyConfidence.notes).toEqual([]);
    // 非对象载荷走防御分支归空对象。
    expect(toVisionPrefill({ ...visionDto, confidence: null as unknown as Record<string, string> }).confidence).toEqual({});
  });

  test('保守区间转换保留整数分并对未知状态保守拒答', /* 测试回调验证 status 四种合法取值与未知回落。 */ () => {
    expect(toConformalBand(bandDto)).toEqual({
      status: 'ok', validSamples: 10, lowerCents: 123456, upperCents: 150000, medianCents: 135000, relativeWidthBps: 2000, reason: '',
    });
    expect(toConformalBand({ ...bandDto, status: 'insufficient' }).status).toBe('insufficient');
    expect(toConformalBand({ ...bandDto, status: 'low_confidence' }).status).toBe('low_confidence');
    expect(toConformalBand({ ...bandDto, status: 'all_noise' }).status).toBe('all_noise');
    expect(toConformalBand({ ...bandDto, status: 'future_status' as never }).status).toBe('insufficient');
  });

  test('去噪转换复用样本转换并防御非数组字段', /* 测试回调验证单条去噪结果和整体结果的非数组分支。 */ () => {
    expect(toDenoiseSampleResult(denoiseItemDto).sample.id).toBe(4);
    expect(toMarketDenoise(denoiseDto)).toEqual({
      keyword: 'iPad Pro',
      results: [{ sample: expect.objectContaining({ id: 4, price: '199.00' }), keep: false, reason: '配件' }],
      keptCount: 0, droppedCount: 1, degraded: true, degradedReason: '模型未配置',
      band: toConformalBand(bandDto), notes: ['已降级'],
    });
    // 异常响应中 results 与 notes 非数组时必须归空数组。
    const defensive = toMarketDenoise({ ...denoiseDto, results: null as unknown as ResaleMarketDenoiseResponseTransport['results'], notes: undefined as unknown as string[] });
    expect(defensive.results).toEqual([]);
    expect(defensive.notes).toEqual([]);
  });

  test('三档定价转换保持分值与未知区间状态收敛', /* 测试回调验证金额不做元换算且 notes 非数组归空。 */ () => {
    expect(toPricingAdvice(pricingDto)).toEqual({
      purchaseId: 21, floorCents: 100000, listPriceCents: 130000, targetPriceCents: 120000,
      marketLowerCents: 115000, marketUpperCents: 140000, bandStatus: 'ok', notes: ['仅供参考'],
    });
    // 未知 band_status 与缺失 notes 的防御分支。
    const unknownBand = toPricingAdvice({ ...pricingDto, band_status: 'weird' as never, notes: null as unknown as string[] });
    expect(unknownBand.bandStatus).toBe('insufficient');
    expect(unknownBand.notes).toEqual([]);
  });

  test('prefillResaleInspectionVision 提交路径参数与图片主键数组', /* 测试回调验证请求体只含 image_ids 且透传外部 signal。 */ async () => {
    // controller 是本次调用传入的外部取消控制器。
    const controller = new AbortController();
    // result 是视觉预填适配器返回的 UI 模型。
    const result = await prefillResaleInspectionVision(21, [11, 12], { signal: controller.signal });
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/purchases/{purchase_id}/inspections/prefill-vision', expect.objectContaining({
      params: { path: { purchase_id: 21 } },
      body: { image_ids: [11, 12] },
      signal: controller.signal,
    }));
    expect(result.serialNo).toBe('C02ABC');
  });

  test('denoiseResaleMarketSamples 显式正 limit 携带上限、非正省略', /* 测试回调验证默认 limit 与非正 limit 两种请求体形态。 */ async () => {
    postMock.mockResolvedValue({ data: denoiseDto, response: new Response(null, { status: 200 }) });
    expect((await denoiseResaleMarketSamples('iPad Pro')).keyword).toBe('iPad Pro');
    expect(postMock).toHaveBeenLastCalledWith('/api/v1/resale/market/samples/denoise', expect.objectContaining({ body: { keyword: 'iPad Pro', limit: 30 } }));
    await denoiseResaleMarketSamples('iPad Pro', 12);
    expect(postMock).toHaveBeenLastCalledWith('/api/v1/resale/market/samples/denoise', expect.objectContaining({ body: { keyword: 'iPad Pro', limit: 12 } }));
    await denoiseResaleMarketSamples('iPad Pro', 0);
    expect(postMock).toHaveBeenLastCalledWith('/api/v1/resale/market/samples/denoise', expect.objectContaining({ body: { keyword: 'iPad Pro' } }));
    await denoiseResaleMarketSamples('iPad Pro', -1);
    expect(postMock).toHaveBeenLastCalledWith('/api/v1/resale/market/samples/denoise', expect.objectContaining({ body: { keyword: 'iPad Pro' } }));
  });

  test('adviseResalePricing 只传路径参数且绝不携带请求体', /* 测试回调验证请求配置对象里没有 body 键。 */ async () => {
    postMock.mockResolvedValue({ data: pricingDto, response: new Response(null, { status: 200 }) });
    // advice 是三档定价适配器返回的 UI 模型。
    const advice = await adviseResalePricing(21);
    expect(advice.floorCents).toBe(100000);
    // config 是最后一次调用的请求配置对象，用于精确断言无 body 键。
    const config = postMock.mock.calls[0][1] as Record<string, unknown>;
    expect(postMock.mock.calls[0][0]).toBe('/api/v1/resale/purchases/{purchase_id}/pricing-advice');
    expect(config).not.toHaveProperty('body');
    expect(config).toMatchObject({ params: { path: { purchase_id: 21 } } });
  });

  test('addResaleCandidateWithImages 附图携带 image_ids、纯文本省略并返回重复列表', /* 测试回调验证两种请求体与 duplicateOf 返回值。 */ async () => {
    postMock.mockResolvedValue({ data: candidateTransport, response: new Response(null, { status: 201 }) });
    // withImages 是带图录入成功后的结果与重复提示。
    const withImages = await addResaleCandidateWithImages('原文', [5, 6]);
    expect(postMock).toHaveBeenLastCalledWith('/api/v1/resale/candidates', expect.objectContaining({ body: { raw_text: '原文', image_ids: [5, 6] } }));
    expect(withImages.duplicateOf).toEqual([3]);
    expect(withImages.candidate.riskFlags).toHaveLength(1);

    await addResaleCandidateWithImages('纯文本', []);
    expect(postMock).toHaveBeenLastCalledWith('/api/v1/resale/candidates', expect.objectContaining({ body: { raw_text: '纯文本' } }));
    // config 是纯文本调用的配置对象，必须不含 image_ids。
    const config = (postMock.mock.calls.at(-1) as [string, { /** body 是传给契约客户端的请求体。 */ body: Record<string, unknown> }])[1];
    expect(config.body).not.toHaveProperty('image_ids');
  });
});
