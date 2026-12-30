// @vitest-environment jsdom
import { act, renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, test, vi } from 'vitest';
import {
  fetchResaleDraftPricingSummaries,
  fetchResaleReconcileCases,
  fetchResaleReconcileSettings,
  updateResaleReconcileCaseStatus,
  updateResaleReconcileSettings,
} from './reconcileApi';
import { useResaleDraftPricingSummaries, useResaleReconcileCases, useResaleReconcileSettings } from './reconcileHooks';
import type { ResaleDraftPricingSummary, ResaleReconcileCase } from './reconcileTypes';

vi.mock('./reconcileApi', () => ({
  fetchResaleDraftPricingSummaries: vi.fn(),
  fetchResaleReconcileCases: vi.fn(),
  fetchResaleReconcileSettings: vi.fn(),
  updateResaleReconcileCaseStatus: vi.fn(),
  updateResaleReconcileSettings: vi.fn(),
}));

// settingsMock 是开关读取替身。
const settingsMock = vi.mocked(fetchResaleReconcileSettings);
// saveSettingsMock 是开关写入替身。
const saveSettingsMock = vi.mocked(updateResaleReconcileSettings);
// casesMock 是待办列表读取替身。
const casesMock = vi.mocked(fetchResaleReconcileCases);
// updateCaseMock 是待办状态更新替身。
const updateCaseMock = vi.mocked(updateResaleReconcileCaseStatus);
// summariesMock 是生效价汇总读取替身。
const summariesMock = vi.mocked(fetchResaleDraftPricingSummaries);

/** Deferred 描述一个可由测试手动完成或拒绝的延迟 Promise 句柄。 */
interface Deferred<T> {
  /** promise 是等待外部手动完成的延迟结果。 */
  promise: Promise<T>;
  /** resolve 用于以给定值完成延迟结果。 */
  resolve: (value: T) => void;
  /** reject 用于以给定原因拒绝延迟结果。 */
  reject: (reason: unknown) => void;
}

/** createDeferred 创建一个可由测试精确控制完成时机的延迟 Promise，用于模拟迟到响应与并发交错。 */
const createDeferred = <T,>(): Deferred<T> => {
  // resolveFn 保存 Promise 的完成函数，等待执行器赋值后覆盖。
  let resolveFn: (value: T) => void = () => {};
  // rejectFn 保存 Promise 的拒绝函数，等待执行器赋值后覆盖。
  let rejectFn: (reason: unknown) => void = () => {};
  // promise 是等待测试手动控制时序的延迟结果。
  const promise = new Promise<T>((resolve, reject) => /* 捕获完成与拒绝函数以便测试后续手动触发 */ {
    resolveFn = resolve;
    rejectFn = reject;
  });
  return { promise, resolve: resolveFn, reject: rejectFn };
};

/** makeCase 构造一条待核对的对账待办样本，字段可被单个用例覆盖。 */
const makeCase = (overrides: Partial<ResaleReconcileCase> = {}): ResaleReconcileCase => ({
  id: 3, caseType: 'return_reconcile', orderId: 'ord-9', cookieId: 'cookie-1', itemId: 'item-1', purchaseId: 7, saleId: 41,
  orderStatus: 'refund_success', amount: '180.00', reason: '退款成功但未找到对应退货记录', status: 'pending', createdAt: 1700000000, updatedAt: 1700000100,
  ...overrides,
});

/** makeSummary 构造一条草稿生效价汇总样本。 */
const makeSummary = (draftId: number): ResaleDraftPricingSummary => ({ draftId, originalPrice: '1999.00', effectivePrice: '1899.00', repriceCount: 1, uncertainCount: 0 });

beforeEach(() => /* 每个用例前重置全部 mock 实现与调用记录 */ {
  vi.resetAllMocks();
});

describe('useResaleReconcileSettings', /* 套件验证开关读取、写入成功与失败回滚。 */ () => {
  test('挂载时读取开关并反映服务端值', /* 用例断言初始读取完成后 enabled 更新且 loading 结束。 */ async () => {
    settingsMock.mockResolvedValue(true);
    // rendered 是开关 Hook 的渲染结果。
    const rendered = renderHook(() => /* renderSettingsHook 渲染开关 Hook。 */ useResaleReconcileSettings());
    expect(rendered.result.current.loading).toBe(true);
    await waitFor(() => /* enabledAssertion 等待开关读取完成。 */ expect(rendered.result.current.enabled).toBe(true));
    expect(rendered.result.current.loading).toBe(false);
    expect(rendered.result.current.error).toBe('');
  });

  test('读取失败时写入可读错误并保持默认关闭', /* 用例断言失败不会误开开关。 */ async () => {
    settingsMock.mockRejectedValue(new Error('网络异常'));
    // rendered 是开关 Hook 的渲染结果。
    const rendered = renderHook(() => /* renderSettingsHook 渲染开关 Hook。 */ useResaleReconcileSettings());
    await waitFor(() => /* errorAssertion 等待错误写入。 */ expect(rendered.result.current.error).toBe('网络异常'));
    expect(rendered.result.current.enabled).toBe(false);
    expect(rendered.result.current.loading).toBe(false);
  });

  test('setEnabled 成功后更新开关且保存期间 saving 为 true', /* 用例断言写入状态与 saving 时序。 */ async () => {
    settingsMock.mockResolvedValue(false);
    // deferred 是写入请求的延迟句柄，用于观察 saving 中间态。
    const deferred = createDeferred<boolean>();
    saveSettingsMock.mockReturnValue(deferred.promise);
    // rendered 是开关 Hook 的渲染结果。
    const rendered = renderHook(() => /* renderSettingsHook 渲染开关 Hook。 */ useResaleReconcileSettings());
    await waitFor(() => /* loadAssertion 等待初始读取完成。 */ expect(rendered.result.current.loading).toBe(false));
    // pendingSave 是尚未完成的写入 Promise。
    let pendingSave: Promise<void> = Promise.resolve();
    act(() => /* 触发一次开关写入。 */ { pendingSave = rendered.result.current.setEnabled(true); });
    expect(rendered.result.current.saving).toBe(true);
    await act(async () => /* 完成写入并等待状态更新。 */ {
      deferred.resolve(true);
      await pendingSave;
    });
    expect(saveSettingsMock).toHaveBeenCalledWith(true, expect.anything());
    expect(rendered.result.current.enabled).toBe(true);
    expect(rendered.result.current.saving).toBe(false);
    expect(rendered.result.current.error).toBe('');
  });

  test('setEnabled 失败时保持原值、写入可读错误并结束 saving', /* 用例断言失败回滚语义。 */ async () => {
    settingsMock.mockResolvedValue(true);
    saveSettingsMock.mockRejectedValue(new Error('权限不足'));
    // rendered 是开关 Hook 的渲染结果。
    const rendered = renderHook(() => /* renderSettingsHook 渲染开关 Hook。 */ useResaleReconcileSettings());
    await waitFor(() => /* loadAssertion 等待初始读取完成。 */ expect(rendered.result.current.enabled).toBe(true));
    await act(async () => /* 触发一次失败写入并等待收尾。 */ {
      await rendered.result.current.setEnabled(false);
    });
    expect(rendered.result.current.enabled).toBe(true);
    expect(rendered.result.current.error).toBe('权限不足');
    expect(rendered.result.current.saving).toBe(false);
  });

  test('保存中再次调用 setEnabled 不会重复发起请求', /* 用例断言在飞守卫拦截连击。 */ async () => {
    settingsMock.mockResolvedValue(false);
    // deferred 是第一笔写入的延迟句柄。
    const deferred = createDeferred<boolean>();
    saveSettingsMock.mockReturnValue(deferred.promise);
    // rendered 是开关 Hook 的渲染结果。
    const rendered = renderHook(() => /* renderSettingsHook 渲染开关 Hook。 */ useResaleReconcileSettings());
    await waitFor(() => /* loadAssertion 等待初始读取完成。 */ expect(rendered.result.current.loading).toBe(false));
    // firstSave 是第一笔写入。
    let firstSave: Promise<void> = Promise.resolve();
    act(() => /* 触发第一笔写入。 */ { firstSave = rendered.result.current.setEnabled(true); });
    await act(async () => /* 在飞期间触发第二笔写入，应被守卫拦截。 */ {
      await rendered.result.current.setEnabled(false);
    });
    expect(saveSettingsMock).toHaveBeenCalledTimes(1);
    await act(async () => /* 完成第一笔写入。 */ {
      deferred.resolve(true);
      await firstSave;
    });
    expect(rendered.result.current.enabled).toBe(true);
  });

  test('卸载后迟到的开关响应不写入状态', /* 用例断言卸载后晚到响应不产生状态更新。 */ async () => {
    // deferred 是开关读取的延迟句柄。
    const deferred = createDeferred<boolean>();
    settingsMock.mockReturnValue(deferred.promise);
    // rendered 是开关 Hook 的渲染结果。
    const rendered = renderHook(() => /* renderSettingsHook 渲染开关 Hook。 */ useResaleReconcileSettings());
    rendered.unmount();
    await act(async () => /* 卸载后完成读取，不应有任何状态写入。 */ {
      deferred.resolve(true);
    });
    expect(rendered.result.current.enabled).toBe(false);
  });
});

describe('useResaleReconcileCases', /* 套件验证待办列表读取、刷新令牌、状态更新与代次保护。 */ () => {
  test('挂载时读取 pending 列表，refreshToken 递增后重新读取', /* 用例断言刷新令牌驱动重读。 */ async () => {
    casesMock.mockResolvedValue([makeCase()]);
    // rendered 是待办列表 Hook 的渲染结果。
    const rendered = renderHook(({ token }: { token: number }) => /* renderCasesHook 按刷新令牌渲染待办 Hook。 */ useResaleReconcileCases(token), { initialProps: { token: 0 } });
    await waitFor(() => /* casesAssertion 等待待办列表读取完成。 */ expect(rendered.result.current.cases).toHaveLength(1));
    expect(casesMock).toHaveBeenCalledWith('pending', expect.anything());
    rendered.rerender({ token: 1 });
    await waitFor(() => /* reloadAssertion 等待刷新后的第二次读取。 */ expect(casesMock).toHaveBeenCalledTimes(2));
  });

  test('updateStatus 成功后从本地列表移除该项并返回 true', /* 用例断言成功移除语义。 */ async () => {
    casesMock.mockResolvedValue([makeCase({ id: 3 }), makeCase({ id: 4, caseType: 'auto_sale_review' })]);
    updateCaseMock.mockResolvedValue(makeCase({ id: 3, status: 'resolved' }));
    // rendered 是待办列表 Hook 的渲染结果。
    const rendered = renderHook(() => /* renderCasesHook 渲染待办 Hook。 */ useResaleReconcileCases(0));
    await waitFor(() => /* casesAssertion 等待待办列表读取完成。 */ expect(rendered.result.current.cases).toHaveLength(2));
    // ok 是状态更新的成败结果。
    let ok = false;
    await act(async () => /* 结案一条待办并等待本地列表更新。 */ {
      ok = await rendered.result.current.updateStatus(3, 'resolved');
    });
    expect(ok).toBe(true);
    expect(updateCaseMock).toHaveBeenCalledWith(3, 'resolved', expect.anything());
    expect(rendered.result.current.cases.map(/* item 是剩余待办。 */ item => item.id)).toEqual([4]);
    expect(rendered.result.current.processingId).toBeNull();
  });

  test('updateStatus 失败时保留该项、写入可读错误并返回 false', /* 用例断言失败不丢数据。 */ async () => {
    casesMock.mockResolvedValue([makeCase()]);
    updateCaseMock.mockRejectedValue(new Error('待办已被他人处理'));
    // rendered 是待办列表 Hook 的渲染结果。
    const rendered = renderHook(() => /* renderCasesHook 渲染待办 Hook。 */ useResaleReconcileCases(0));
    await waitFor(() => /* casesAssertion 等待待办列表读取完成。 */ expect(rendered.result.current.cases).toHaveLength(1));
    // ok 是状态更新的成败结果。
    let ok = true;
    await act(async () => /* 忽略一条待办失败并等待错误写入。 */ {
      ok = await rendered.result.current.updateStatus(3, 'dismissed');
    });
    expect(ok).toBe(false);
    expect(rendered.result.current.cases).toHaveLength(1);
    expect(rendered.result.current.error).toBe('待办已被他人处理');
    expect(rendered.result.current.processingId).toBeNull();
  });

  test('读取失败时写入可读错误并保持空列表', /* 用例断言列表读取失败可见。 */ async () => {
    casesMock.mockRejectedValue(new Error('待办读取失败'));
    // rendered 是待办列表 Hook 的渲染结果。
    const rendered = renderHook(() => /* renderCasesHook 渲染待办 Hook。 */ useResaleReconcileCases(0));
    await waitFor(() => /* errorAssertion 等待错误写入。 */ expect(rendered.result.current.error).toBe('待办读取失败'));
    expect(rendered.result.current.cases).toEqual([]);
    expect(rendered.result.current.loading).toBe(false);
  });

  test('旧请求晚到的响应不得覆盖新代次的数据', /* 用例断言代次保护拦截过期响应。 */ async () => {
    // slow 是第一笔慢请求的延迟句柄。
    const slow = createDeferred<ResaleReconcileCase[]>();
    // fast 是第二笔新请求的延迟句柄。
    const fast = createDeferred<ResaleReconcileCase[]>();
    casesMock.mockReturnValueOnce(slow.promise).mockReturnValueOnce(fast.promise);
    // rendered 是待办列表 Hook 的渲染结果。
    const rendered = renderHook(({ token }: { token: number }) => /* renderCasesHook 按刷新令牌渲染待办 Hook。 */ useResaleReconcileCases(token), { initialProps: { token: 0 } });
    rendered.rerender({ token: 1 });
    await act(async () => /* 先完成新请求，列表应反映新数据。 */ {
      fast.resolve([makeCase({ id: 99 })]);
    });
    expect(rendered.result.current.cases.map(/* item 是新代次待办。 */ item => item.id)).toEqual([99]);
    await act(async () => /* 再完成旧请求，不得覆盖新列表。 */ {
      slow.resolve([makeCase({ id: 1 })]);
    });
    expect(rendered.result.current.cases.map(/* item 是仍应为新代次的待办。 */ item => item.id)).toEqual([99]);
  });

  test('卸载后迟到的待办响应不写入状态', /* 用例断言卸载后晚到响应不产生状态更新。 */ async () => {
    // deferred 是待办读取的延迟句柄。
    const deferred = createDeferred<ResaleReconcileCase[]>();
    casesMock.mockReturnValue(deferred.promise);
    // rendered 是待办列表 Hook 的渲染结果。
    const rendered = renderHook(() => /* renderCasesHook 渲染待办 Hook。 */ useResaleReconcileCases(0));
    rendered.unmount();
    await act(async () => /* 卸载后完成读取，不应有任何状态写入。 */ {
      deferred.resolve([makeCase()]);
    });
    expect(rendered.result.current.cases).toEqual([]);
  });
});

describe('useResaleDraftPricingSummaries', /* 套件验证生效价汇总的整理与失败处理。 */ () => {
  test('成功后按草稿主键整理为汇总表', /* 用例断言数组到 Record 的转换。 */ async () => {
    summariesMock.mockResolvedValue([makeSummary(12), makeSummary(15)]);
    // rendered 是生效价汇总 Hook 的渲染结果。
    const rendered = renderHook(() => /* renderSummariesHook 渲染生效价汇总 Hook。 */ useResaleDraftPricingSummaries());
    await waitFor(() => /* summariesAssertion 等待汇总整理完成。 */ expect(Object.keys(rendered.result.current.summaries)).toHaveLength(2));
    expect(rendered.result.current.summaries[12]?.effectivePrice).toBe('1899.00');
    expect(rendered.result.current.summaries[15]?.draftId).toBe(15);
    expect(rendered.result.current.error).toBe('');
  });

  test('失败时汇总为空对象并写入可读错误', /* 用例断言失败不残留旧数据。 */ async () => {
    summariesMock.mockRejectedValue(new Error('生效价汇总读取失败'));
    // rendered 是生效价汇总 Hook 的渲染结果。
    const rendered = renderHook(() => /* renderSummariesHook 渲染生效价汇总 Hook。 */ useResaleDraftPricingSummaries());
    await waitFor(() => /* errorAssertion 等待错误写入。 */ expect(rendered.result.current.error).toBe('生效价汇总读取失败'));
    expect(rendered.result.current.summaries).toEqual({});
  });

  test('卸载后迟到的汇总响应不写入状态', /* 用例断言卸载后晚到响应不产生状态更新。 */ async () => {
    // deferred 是汇总读取的延迟句柄。
    const deferred = createDeferred<ResaleDraftPricingSummary[]>();
    summariesMock.mockReturnValue(deferred.promise);
    // rendered 是生效价汇总 Hook 的渲染结果。
    const rendered = renderHook(() => /* renderSummariesHook 渲染生效价汇总 Hook。 */ useResaleDraftPricingSummaries());
    rendered.unmount();
    await act(async () => /* 卸载后完成读取，不应有任何状态写入。 */ {
      deferred.resolve([makeSummary(12)]);
    });
    expect(rendered.result.current.summaries).toEqual({});
  });
});
