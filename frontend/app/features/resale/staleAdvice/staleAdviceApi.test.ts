import { beforeEach, describe, expect, test, vi } from 'vitest';

// 客户端替身只拦截 contractClient 的 HTTP 方法，runContractRequest 使用真实实现以还原 ApiError 抛出链路。
const { getMock, postMock, putMock } = vi.hoisted(/* 适配器测试共用的三个 HTTP 方法替身。 */ () => ({ getMock: vi.fn(), postMock: vi.fn(), putMock: vi.fn() }));

import type * as ContractClientModule from '../../../../shared/api-contract/client';

vi.mock('../api', /* 用真实 runContractRequest 搭配替身 contractClient 模拟契约调用。 */ async (importOriginal /* importOriginal 是 Vitest 注入的原始模块加载函数。 */) => {
  // clientModule 是共享契约执行器真实模块，确保错误 envelope 转为真实 ApiError。
  const clientModule = await importOriginal<typeof ContractClientModule>();
  return {
    contractClient: { GET: getMock, PUT: putMock, POST: postMock },
    runContractRequest: clientModule.runContractRequest,
  };
});

import { ApiError } from '../../../../shared/http/client';
import {
  getManagedRepricePolicies,
  getManagedRepriceSettings,
  putManagedRepriceSettings,
  requestResaleCopyAdvice,
  requestResaleStaleAdvice,
  resetManagedRepriceCircuit,
  runManagedRepriceOnce,
  toManagedPolicy,
  toManagedRunResult,
  toStaleLadderAdvice,
  upsertManagedRepricePolicy,
} from './staleAdviceApi';
import type {
  ResaleManagedCircuitResponseTransport,
  ResaleManagedPolicyResponseTransport,
  ResaleManagedRunResponseTransport,
  ResaleStaleAdviceResponseTransport,
} from '../api';

/** okResult 把任意响应数据包装成 openapi-fetch 成功响应形态。 */
const okResult = (data: unknown) => ({ data, response: new Response(JSON.stringify(data), { status: 200 }) });

// circuitTransport 是字段齐全的账号熔断传输对象样本。
const circuitTransport: ResaleManagedCircuitResponseTransport = {
  cookie_id: 'acc-1', circuit_open: true, reason: '改价结果回读不一致', trigger_purchase_id: 12,
  tripped_at: 1767000000, reset_at: 0, updated_at: 1767000100,
};

// settingsTransport 是包含熔断列表的托管设置传输对象样本。
const settingsTransport = { enabled: true, circuits: [circuitTransport] };

// policyTransport 是字段齐全的单品托管白名单策略传输对象样本。
const policyTransport: ResaleManagedPolicyResponseTransport = {
  id: 5, purchase_id: 12, cookie_id: 'acc-1', item_id: 'item-9', title: '不锈钢保温杯',
  min_price: '120.00', current_price: '150.00', floor_price: '110.00', effective_floor: '120.00',
  max_single_drop_bps: 300, min_interval_days: 3, enabled: true, circuit_open: true,
  polish_enabled: true, last_polish_at: 1767000000, last_polish_date: '2026-12-30',
  created_at: 1766990000, updated_at: 1767000100,
};

// runTransport 是字段齐全的托管单轮执行传输对象样本。
const runTransport: ResaleManagedRunResponseTransport = {
  started_at: 1767000000, finished_at: 1767000005, attempted: true, scanned_policies: 3, skipped_local: 2,
  policy_id: 5, purchase_id: 12, cookie_id: 'acc-1', item_id: 'item-9', status: 'uncertain',
  target_price: '145.00', before_price: '150.00', after_price: '0.00', reason: '改价结果不确定，已熔断',
  circuit_tripped: true, notified: true,
};

// staleTransport 是包含三档阶梯的调价参谋传输对象样本。
const staleTransport: ResaleStaleAdviceResponseTransport = {
  purchase_id: 12, reference_price: '150.00', floor_price: '110.00', effective_floor: '115.00',
  anchor_price: '148.00', sample_count: 12, buyer_max_offer: '145.00', pressure_days: 10,
  mode: 'robust_ladder', can_reprice: true,
  rungs: [
    { level: 1, after_days: 3, target_price: '145.50', discount_bps: 300, floor_hit: false },
    { level: 2, after_days: 7, target_price: '138.00', discount_bps: 800, floor_hit: false },
    { level: 3, after_days: 14, target_price: '115.00', discount_bps: 2333, floor_hit: true },
  ],
  polish_enabled: false, last_polish_at: 0, last_polish_date: '',
  summary: '参考价 150.00 元，建议按三档阶梯小幅调价。', text_source: 'ai', ai_note: '',
};

// copyTransport 是字段齐全的换题文案建议传输对象样本。
const copyTransport = {
  purchase_id: 12, title: '九成新不锈钢保温杯 便携大容量', description: '通勤适用\n【瑕疵说明】杯底划痕',
  original_title: '保温杯 闲置出', original_flaw: '杯底划痕', flaw_preserved: true,
  text_source: 'rule', ai_note: 'AI 输出含未授权价格，已规则回退', writeback_available: false, buyer_topic_count: 3,
};

beforeEach(() => /* 每个用例前清空全部替身调用与实现。 */ {
  vi.resetAllMocks();
});

describe('滞销参谋与托管改价 API 适配器', /* 验证 8 个适配器的路径、方法、参数、snake_case 转换与错误透传。 */ () => {
  test('读取托管设置走 GET 并把 settings 与 circuits 转为 UI 模型', /* 断言 GET 路径与嵌套熔断转换。 */ async () => {
    getMock.mockResolvedValueOnce(okResult(settingsTransport));
    // result 是转换后的托管设置 UI 模型。
    const result = await getManagedRepriceSettings();
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/managed-reprice/settings', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(result.enabled).toBe(true);
    expect(result.circuits).toHaveLength(1);
    expect(result.circuits[0]).toEqual({
      cookieId: 'acc-1', circuitOpen: true, reason: '改价结果回读不一致', triggerPurchaseId: 12,
      trippedAt: 1767000000, resetAt: 0, updatedAt: 1767000100,
    });
  });

  test('写入托管开关用 PUT 携带 enabled 布尔体', /* 断言 PUT 请求体与返回值。 */ async () => {
    putMock.mockResolvedValueOnce(okResult({ enabled: false, circuits: [] }));
    // result 是服务端确认后的设置模型。
    const result = await putManagedRepriceSettings(false);
    expect(putMock).toHaveBeenCalledWith('/api/v1/resale/managed-reprice/settings', expect.objectContaining({ body: { enabled: false } }));
    expect(result).toEqual({ enabled: false, circuits: [] });
  });

  test('读取白名单策略返回裸数组并转换全部字段，非数组防御归空数组', /* 断言裸数组转换与非数组兜底。 */ async () => {
    getMock.mockResolvedValueOnce(okResult([policyTransport]));
    // result 是策略 UI 模型列表。
    const result = await getManagedRepricePolicies();
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/managed-reprice/policies', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(result).toEqual([{
      id: 5, purchaseId: 12, cookieId: 'acc-1', itemId: 'item-9', title: '不锈钢保温杯',
      minPrice: '120.00', currentPrice: '150.00', floorPrice: '110.00', effectiveFloor: '120.00',
      maxSingleDropBps: 300, minIntervalDays: 3, enabled: true, circuitOpen: true,
      polishEnabled: true, lastPolishAt: 1767000000, lastPolishDate: '2026-12-30',
      createdAt: 1766990000, updatedAt: 1767000100,
    }]);
    getMock.mockResolvedValueOnce(okResult([]));
    await expect(getManagedRepricePolicies()).resolves.toEqual([]);
  });

  test('upsert 策略把 UI 输入转 snake_case PUT 请求体并返回策略模型', /* 断言 snake_case 请求体字段与数值类型。 */ async () => {
    putMock.mockResolvedValueOnce(okResult(policyTransport));
    // result 是服务端保存后的策略模型。
    const result = await upsertManagedRepricePolicy({
      purchaseId: 12, minPrice: '120.00', maxSingleDropBps: 300, minIntervalDays: 3, enabled: true,
    });
    expect(putMock).toHaveBeenCalledWith('/api/v1/resale/managed-reprice/policies', expect.objectContaining({
      body: { purchase_id: 12, min_price: '120.00', max_single_drop_bps: 300, min_interval_days: 3, enabled: true },
    }));
    expect(result.purchaseId).toBe(12);
    expect(result.minPrice).toBe('120.00');
    expect(toManagedPolicy(policyTransport).maxSingleDropBps).toBe(300);
  });

  test('复位熔断走 POST 携带 cookie_id 路径参数与 confirm:true 请求体', /* 断言复位路径参数与固定确认体。 */ async () => {
    postMock.mockResolvedValueOnce(okResult({ ...circuitTransport, circuit_open: false, reset_at: 1767000200 }));
    // result 是复位后的熔断模型。
    const result = await resetManagedRepriceCircuit('acc-1');
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/managed-reprice/circuits/{cookie_id}/reset', expect.objectContaining({
      params: { path: { cookie_id: 'acc-1' } },
      body: { confirm: true },
    }));
    expect(result.circuitOpen).toBe(false);
    expect(result.resetAt).toBe(1767000200);
  });

  test('执行一轮托管检查走 POST 且无业务 body 参数并转换结果', /* 断言 run 请求不带业务参数与结果字段转换。 */ async () => {
    postMock.mockResolvedValueOnce(okResult(runTransport));
    // result 是托管单轮执行结果模型。
    const result = await runManagedRepriceOnce();
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/managed-reprice/run', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    // callArg 是传给 contractClient.POST 的第二个配置参数。
    const callArg = postMock.mock.calls[0][1] as Record<string, unknown>;
    expect('body' in callArg).toBe(false);
    expect(result.status).toBe('uncertain');
    expect(result.circuitTripped).toBe(true);
    expect(result.targetPrice).toBe('145.00');
    expect(toManagedRunResult({ ...runTransport, status: 'applied' }).status).toBe('applied');
  });

  test('调价参谋按 purchase_id 路径参数 POST 并转换三档阶梯与来源枚举', /* 断言调价参谋路径与转换模型。 */ async () => {
    postMock.mockResolvedValueOnce(okResult(staleTransport));
    // result 是调价参谋 UI 模型。
    const result = await requestResaleStaleAdvice(12);
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/purchases/{purchase_id}/stale-advice', expect.objectContaining({
      params: { path: { purchase_id: 12 } },
    }));
    expect(result).toMatchObject({ purchaseId: 12, mode: 'robust_ladder', canReprice: true, textSource: 'ai', polishEnabled: false, effectiveFloor: '115.00' });
    expect(result.rungs).toHaveLength(3);
    expect(result.rungs[2]).toEqual({ level: 3, afterDays: 14, targetPrice: '115.00', discountBps: 2333, floorHit: true });
    expect(toStaleLadderAdvice({ ...staleTransport, mode: 'fallback_ladder', text_source: 'rule' })).toMatchObject({ mode: 'fallback_ladder', textSource: 'rule' });
  });

  test('换题文案按 purchase_id 路径参数 POST 并转换写回与瑕疵字段', /* 断言换题文案路径与字段转换。 */ async () => {
    postMock.mockResolvedValueOnce(okResult(copyTransport));
    // result 是换题文案 UI 模型。
    const result = await requestResaleCopyAdvice(12);
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/purchases/{purchase_id}/copy-advice', expect.objectContaining({
      params: { path: { purchase_id: 12 } },
    }));
    expect(result).toEqual({
      purchaseId: 12, title: '九成新不锈钢保温杯 便携大容量', description: '通勤适用\n【瑕疵说明】杯底划痕',
      originalTitle: '保温杯 闲置出', originalFlaw: '杯底划痕', flawPreserved: true,
      textSource: 'rule', aiNote: 'AI 输出含未授权价格，已规则回退', writebackAvailable: false, buyerTopicCount: 3,
    });
  });

  test('HTTP 409 错误 envelope 透传真实 ApiError 且保留 status=409 供冲突判断', /* 断言 409 ApiError 实例、status 与 message 原样保留。 */ async () => {
    // conflictPayload 是服务端统一错误 envelope。
    const conflictPayload = { code: 'conflict', message: '托管改价正在执行，请稍后查看结果', request_id: 'req-9' };
    postMock.mockResolvedValueOnce({
      error: conflictPayload,
      response: new Response(JSON.stringify(conflictPayload), { status: 409 }),
    });
    // caught 保存调用拒绝时的原始异常对象。
    let caught: unknown;
    try {
      await runManagedRepriceOnce();
    } catch (error /* error 是捕获到的原始异常实例。 */) {
      caught = error;
    }
    expect(caught).toBeInstanceOf(ApiError);
    expect((caught as ApiError).status).toBe(409);
    expect((caught as ApiError).message).toBe('托管改价正在执行，请稍后查看结果');
  });

  test('非结构化异常原样抛出不被吞掉或改写', /* 断言普通 Error 与 reject 值 identity 不变。 */ async () => {
    // rawError 是底层网络层直接抛出的原始异常。
    const rawError = new Error('socket hang up');
    getMock.mockRejectedValueOnce(rawError);
    await expect(getManagedRepriceSettings()).rejects.toBe(rawError);
    postMock.mockRejectedValue(rawError);
    await expect(requestResaleStaleAdvice(12)).rejects.toBe(rawError);
    await expect(requestResaleCopyAdvice(12)).rejects.toBe(rawError);
  });
});
