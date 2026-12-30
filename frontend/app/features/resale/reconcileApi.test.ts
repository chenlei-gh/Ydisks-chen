import { beforeEach, describe, expect, test, vi } from 'vitest';

// clientMock 是契约客户端 GET/PUT 方法的可控替身，记录每次调用的路径与参数。
const { getMock, putMock } = vi.hoisted(/* clientMockFactory 创建对账适配器共用的 GET 与 PUT 替身。 */ () => ({ getMock: vi.fn(), putMock: vi.fn() }));

vi.mock('./api', /* apiModuleFactory 提供适配器所需的契约客户端替身与请求执行器。 */ () => ({
  contractClient: { GET: getMock, PUT: putMock },
  // runContractRequest 复刻真实执行器的 signal 透传与错误 envelope 抛出语义，便于验证适配器透传参数。
  runContractRequest: async (
    // execute 是适配器传入的单次请求动作。
    execute: (signal: AbortSignal) => Promise<{ /** data 是成功响应体。 */ data?: unknown; /** error 是失败 envelope 载荷。 */ error?: unknown }>,
    // options 是调用方传入的取消控制选项。
    options?: { /** signal 是外部取消信号。 */ signal?: AbortSignal },
  ) => {
    // result 是单次请求动作返回的成功或失败封装。
    const result = await execute(options?.signal ?? new AbortController().signal);
    if (result.error !== undefined) throw new Error('上游失败');
    return result.data;
  },
}));

import {
  fetchResaleDraftPricingSummaries,
  fetchResaleReconcileCases,
  fetchResaleReconcileSettings,
  toDraftPricingSummary,
  toReconcileCase,
  updateResaleReconcileCaseStatus,
  updateResaleReconcileSettings,
} from './reconcileApi';
import type { ResaleReconcileCaseResponseTransport } from './api';

// caseTransport 是字段齐全的对账待办传输对象样本，金额为元字符串。
const caseTransport: ResaleReconcileCaseResponseTransport = {
  id: 3, case_type: 'return_reconcile', order_id: 'ord-9', cookie_id: 'cookie-1', item_id: 'item-1', purchase_id: 7, sale_id: 41,
  order_status: 'refund_success', amount: '180.00', reason: '退款成功但未找到对应退货记录', status: 'pending', created_at: 1700000000, updated_at: 1700000100,
};

// summaryTransport 是字段齐全的草稿生效价汇总传输对象样本。
const summaryTransport = { draft_id: 12, original_price: '1999.00', effective_price: '1899.00', reprice_count: 2, uncertain_count: 0 };

beforeEach(() => /* 每个用例前重置全部 mock 实现与调用记录 */ {
  vi.resetAllMocks();
});

describe('对账适配器', /* 套件验证五个适配器函数的路径、方法、参数与传输对象转换。 */ () => {
  test('读取开关只发一次 GET 并返回布尔值', /* 用例断言开关读取路径与返回形态。 */ async () => {
    getMock.mockResolvedValueOnce({ data: { enabled: true } });
    await expect(fetchResaleReconcileSettings()).resolves.toBe(true);
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/reconcile/settings', expect.objectContaining({ signal: expect.any(AbortSignal) }));
  });

  test('写入开关用 PUT 携带布尔请求体并返回最新值', /* 用例断言开关写入方法与请求体。 */ async () => {
    putMock.mockResolvedValueOnce({ data: { enabled: false } });
    // signal 是外部取消信号，用于验证透传。
    const signal = new AbortController().signal;
    await expect(updateResaleReconcileSettings(false, { signal })).resolves.toBe(false);
    expect(putMock).toHaveBeenCalledWith('/api/v1/resale/reconcile/settings', expect.objectContaining({ body: { enabled: false }, signal }));
  });

  test('读取待办列表默认筛选 pending 并把传输对象转换为 camelCase', /* 用例断言默认筛选值与字段转换。 */ async () => {
    getMock.mockResolvedValueOnce({ data: [caseTransport] });
    // result 是转换后的待办 UI 模型列表。
    const result = await fetchResaleReconcileCases();
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/reconcile/cases', expect.objectContaining({ params: { query: { status: 'pending' } } }));
    expect(result).toEqual([{
      id: 3, caseType: 'return_reconcile', orderId: 'ord-9', cookieId: 'cookie-1', itemId: 'item-1', purchaseId: 7, saleId: 41,
      orderStatus: 'refund_success', amount: '180.00', reason: '退款成功但未找到对应退货记录', status: 'pending', createdAt: 1700000000, updatedAt: 1700000100,
    }]);
  });

  test('读取待办列表支持显式筛选值且空数组原样返回空数组', /* 用例断言筛选透传与裸空数组。 */ async () => {
    getMock.mockResolvedValueOnce({ data: [] });
    await expect(fetchResaleReconcileCases('all')).resolves.toEqual([]);
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/reconcile/cases', expect.objectContaining({ params: { query: { status: 'all' } } }));
  });

  test('更新待办状态用 PUT 携带路径主键与状态请求体', /* 用例断言路径参数不靠字符串拼接而是走 params.path。 */ async () => {
    putMock.mockResolvedValueOnce({ data: { ...caseTransport, status: 'resolved' } });
    // result 是更新后的待办 UI 模型。
    const result = await updateResaleReconcileCaseStatus(3, 'resolved');
    expect(putMock).toHaveBeenCalledWith('/api/v1/resale/reconcile/cases/{case_id}/status', expect.objectContaining({
      params: { path: { case_id: 3 } }, body: { status: 'resolved' },
    }));
    expect(result.status).toBe('resolved');
  });

  test('读取生效价汇总返回裸数组并保持金额为元字符串', /* 用例断言金额不会被换算成整数分。 */ async () => {
    getMock.mockResolvedValueOnce({ data: [summaryTransport] });
    // result 是转换后的生效价汇总列表。
    const result = await fetchResaleDraftPricingSummaries();
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/drafts/pricing-summary', expect.anything());
    expect(result).toEqual([{ draftId: 12, originalPrice: '1999.00', effectivePrice: '1899.00', repriceCount: 2, uncertainCount: 0 }]);
  });

  test('未知状态与类别按保守取值收敛', /* 用例断言未知值不会被误标为已处理或退款退货。 */ () => {
    // unknownTransport 是故意绕过契约类型的载荷，模拟服务端返回未登记的状态与类别。
    const unknownTransport = { ...caseTransport, status: 'unknown', case_type: 'mystery' } as unknown as ResaleReconcileCaseResponseTransport;
    expect(toReconcileCase(unknownTransport)).toMatchObject({ status: 'pending', caseType: 'auto_sale_review' });
    expect(toReconcileCase({ ...caseTransport, status: 'dismissed' }).status).toBe('dismissed');
    expect(toDraftPricingSummary(summaryTransport).effectivePrice).toBe('1899.00');
  });
});
