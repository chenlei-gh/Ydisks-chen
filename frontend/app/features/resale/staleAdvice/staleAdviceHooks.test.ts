// @vitest-environment jsdom
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import {
  getManagedRepricePolicies,
  getManagedRepriceSettings,
  putManagedRepriceSettings,
  requestResaleCopyAdvice,
  requestResaleStaleAdvice,
  resetManagedRepriceCircuit,
  runManagedRepriceOnce,
  upsertManagedRepricePolicy,
} from './staleAdviceApi';
import { useCopyAdviceRequest, useManagedRepricePanel, useStaleAdviceRequest } from './staleAdviceHooks';
import type {
  StaleCopyAdvice,
  StaleLadderAdvice,
  StaleManagedPolicy,
  StaleManagedSettings,
} from './staleAdviceTypes';

vi.mock('./staleAdviceApi', () => ({
  getManagedRepricePolicies: vi.fn(),
  getManagedRepriceSettings: vi.fn(),
  putManagedRepriceSettings: vi.fn(),
  requestResaleCopyAdvice: vi.fn(),
  requestResaleStaleAdvice: vi.fn(),
  resetManagedRepriceCircuit: vi.fn(),
  runManagedRepriceOnce: vi.fn(),
  upsertManagedRepricePolicy: vi.fn(),
}));

// getSettingsMock 是读取托管设置 API 替身。
const getSettingsMock = vi.mocked(getManagedRepriceSettings);
// putSettingsMock 是写入托管开关 API 替身。
const putSettingsMock = vi.mocked(putManagedRepriceSettings);
// getPoliciesMock 是读取白名单 API 替身。
const getPoliciesMock = vi.mocked(getManagedRepricePolicies);
// upsertPolicyMock 是写入白名单 API 替身。
const upsertPolicyMock = vi.mocked(upsertManagedRepricePolicy);
// resetCircuitMock 是复位熔断 API 替身。
const resetCircuitMock = vi.mocked(resetManagedRepriceCircuit);
// runOnceMock 是执行一轮托管 API 替身。
const runOnceMock = vi.mocked(runManagedRepriceOnce);
// stalePostMock 是调价参谋 API 替身。
const stalePostMock = vi.mocked(requestResaleStaleAdvice);
// copyPostMock 是换题文案 API 替身。
const copyPostMock = vi.mocked(requestResaleCopyAdvice);

/** Deferred 是可由测试手动决定完成或拒绝时机的 Promise 控制句柄。 */
interface Deferred<T> {
  /** promise 是等待外部手动控制的延迟结果。 */
  promise: Promise<T>;
  /** resolve 用于以给定值完成该延迟结果。 */
  resolve: (value: T) => void;
}

/** createDeferred 创建可精确控制完成顺序的延迟 Promise，用于模拟旧请求晚到与卸载后响应。 */
const createDeferred = <T,>(): Deferred<T> => {
  // resolveFn 是延迟 Promise 的完成函数。
  let resolveFn: (value: T) => void = () => undefined;
  // promise 是暴露给被测函数的延迟 Promise。
  const promise = new Promise<T>(resolve => /* 捕获 resolve 句柄供测试稍后触发 */ { resolveFn = resolve; });
  return { promise, resolve: resolveFn };
};

// baseSettings 是默认关闭的托管设置样本。
const baseSettings: StaleManagedSettings = {
  enabled: false,
  circuits: [{
    cookieId: 'acc-1', circuitOpen: true, reason: '回读不一致', triggerPurchaseId: 12,
    trippedAt: 1700000000, resetAt: 0, updatedAt: 1700000000,
  }],
};

// basePolicy 是启用中的白名单策略样本。
const basePolicy: StaleManagedPolicy = {
  id: 5, purchaseId: 12, cookieId: 'acc-1', itemId: 'item-9', title: '保温杯',
  minPrice: '120.00', currentPrice: '150.00', floorPrice: '110.00', effectiveFloor: '120.00',
  maxSingleDropBps: 300, minIntervalDays: 3, enabled: true, circuitOpen: true,
  polishEnabled: false, lastPolishAt: 0, lastPolishDate: '', createdAt: 1699999000, updatedAt: 1700000000,
};

/** makeStaleAdvice 构造指定采购单的调价参谋结果样本。 */
const makeStaleAdvice = (purchaseId: number, summary = `采购单 ${purchaseId} 建议`): StaleLadderAdvice => ({
  purchaseId, referencePrice: '150.00', floorPrice: '110.00', effectiveFloor: '110.00',
  anchorPrice: '148.00', sampleCount: 10, buyerMaxOffer: '0.00', pressureDays: 12,
  mode: 'robust_ladder', canReprice: true, rungs: [], polishEnabled: false,
  lastPolishAt: 0, lastPolishDate: '', summary, textSource: 'rule', aiNote: '',
});

/** makeCopyAdvice 构造指定采购单的换题文案结果样本。 */
const makeCopyAdvice = (purchaseId: number, title = `标题 ${purchaseId}`): StaleCopyAdvice => ({
  purchaseId, title, description: '描述', originalTitle: '原题', originalFlaw: '瑕疵',
  flawPreserved: true, textSource: 'rule', aiNote: '', writebackAvailable: false, buyerTopicCount: 2,
});

beforeEach(() => /* 重置全部替身并设置默认成功响应，避免未显式设置的请求挂起。 */ {
  vi.resetAllMocks();
  getSettingsMock.mockResolvedValue(baseSettings);
  getPoliciesMock.mockResolvedValue([basePolicy]);
  putSettingsMock.mockResolvedValue({ ...baseSettings, enabled: true });
  upsertPolicyMock.mockResolvedValue({ ...basePolicy, enabled: false });
  resetCircuitMock.mockResolvedValue({ ...baseSettings.circuits[0], circuitOpen: false });
  runOnceMock.mockResolvedValue({
    startedAt: 1, finishedAt: 2, attempted: false, scannedPolicies: 1, skippedLocal: 1,
    policyId: 0, purchaseId: 0, cookieId: '', itemId: '', status: 'skipped',
    targetPrice: '0.00', beforePrice: '0.00', afterPrice: '0.00', reason: '托管全局开关未开启',
    circuitTripped: false, notified: false,
  });
});

afterEach(() => /* 每个用例后卸载并清理 DOM 容器。 */ {
  cleanup();
});

describe('useManagedRepricePanel', /* 验证初始加载、卸载保护、开关回滚、策略/复位/单轮操作。 */ () => {
  test('初始并行加载 settings 与 policies 成功并更新 circuits', /* 断言两个读接口各调用一次且数据入状态。 */ async () => {
    // rendered 是托管面板 Hook 的渲染句柄。
    const rendered = renderHook(/* 挂载托管面板 Hook 触发初始并行读取。 */ () => useManagedRepricePanel());
    expect(rendered.result.current.loading).toBe(true);
    await waitFor(() => /* 等待初始并行读取完成 */ expect(rendered.result.current.loading).toBe(false));
    expect(getSettingsMock).toHaveBeenCalledTimes(1);
    expect(getPoliciesMock).toHaveBeenCalledTimes(1);
    expect(rendered.result.current.settingsEnabled).toBe(false);
    expect(rendered.result.current.circuits).toHaveLength(1);
    expect(rendered.result.current.policies).toEqual([basePolicy]);
    expect(rendered.result.current.error).toBe('');
  });

  test('初始读取失败时写入可读错误并保持默认关闭', /* 断言读取失败不崩溃且开关保持默认 false。 */ async () => {
    getPoliciesMock.mockRejectedValueOnce(new Error('白名单接口不可用'));
    // rendered 是托管面板 Hook 的渲染句柄。
    const rendered = renderHook(() => useManagedRepricePanel());
    await waitFor(() => /* 等待错误提示写入 */ expect(rendered.result.current.error).toBe('白名单接口不可用'));
    expect(rendered.result.current.loading).toBe(false);
    expect(rendered.result.current.settingsEnabled).toBe(false);
  });

  test('组件卸载后晚到的初始响应不触发 setState 或状态更新', /* 用控制台 error 监听确认无卸载后更新警告。 */ async () => {
    // deferredSettings 是延迟完成的设置请求。
    const deferredSettings = createDeferred<StaleManagedSettings>();
    // deferredPolicies 是延迟完成的白名单请求。
    const deferredPolicies = createDeferred<StaleManagedPolicy[]>();
    getSettingsMock.mockReturnValueOnce(deferredSettings.promise);
    getPoliciesMock.mockReturnValueOnce(deferredPolicies.promise);
    // errorSpy 监听 React 在卸载组件上 setState 时输出的告警。
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    // rendered 是托管面板 Hook 的渲染句柄。
    const rendered = renderHook(() => useManagedRepricePanel());
    rendered.unmount();
    await act(async () => /* 在卸载后手动完成两笔迟到响应 */ {
      deferredSettings.resolve({ ...baseSettings, enabled: true });
      deferredPolicies.resolve([basePolicy]);
      await Promise.all([deferredSettings.promise, deferredPolicies.promise]);
    });
    expect(errorSpy).not.toHaveBeenCalled();
    errorSpy.mockRestore();
  });

  test('toggleEnabled 乐观更新且 PUT 失败时回滚原值并显示错误提示', /* 断言失败回滚与错误文案。 */ async () => {
    putSettingsMock.mockRejectedValueOnce(new Error('权限不足'));
    // rendered 是托管面板 Hook 的渲染句柄。
    const rendered = renderHook(() => useManagedRepricePanel());
    await waitFor(() => /* 等待初始加载完成 */ expect(rendered.result.current.loading).toBe(false));
    expect(rendered.result.current.settingsEnabled).toBe(false);
    await act(async () => /* 执行开关开启并等待 PUT 拒绝 */ {
      await rendered.result.current.toggleEnabled(true);
    });
    expect(putSettingsMock).toHaveBeenCalledWith(true);
    expect(rendered.result.current.settingsEnabled).toBe(false);
    expect(rendered.result.current.error).toContain('权限不足');
    expect(rendered.result.current.error).toContain('已恢复原设置');
  });

  test('toggleEnabled 成功时采用服务端确认后的开关状态', /* 断言成功后开关变为 true。 */ async () => {
    // rendered 是托管面板 Hook 的渲染句柄。
    const rendered = renderHook(() => useManagedRepricePanel());
    await waitFor(() => /* 等待初始加载完成 */ expect(rendered.result.current.loading).toBe(false));
    await act(async () => /* 执行开关开启并等待成功 */ {
      await rendered.result.current.toggleEnabled(true);
    });
    expect(rendered.result.current.settingsEnabled).toBe(true);
    expect(rendered.result.current.error).toBe('');
  });

  test('upsertPolicy 成功后刷新白名单并写入提示，失败时写入错误提示', /* 覆盖 upsert 成功与失败两条路径。 */ async () => {
    // rendered 是托管面板 Hook 的渲染句柄。
    const rendered = renderHook(() => useManagedRepricePanel());
    await waitFor(() => /* 等待初始加载完成 */ expect(rendered.result.current.loading).toBe(false));
    // input 是待提交的白名单策略表单参数。
    const input = { purchaseId: 12, minPrice: '118.00', maxSingleDropBps: 200, minIntervalDays: 4, enabled: true };
    upsertPolicyMock.mockResolvedValueOnce({ ...basePolicy, minPrice: '118.00' });
    getPoliciesMock.mockResolvedValueOnce([{ ...basePolicy, minPrice: '118.00' }]);
    // ok 是 upsert 成功返回值。
    let ok = false;
    await act(async () => /* 提交一次 upsert */ { ok = await rendered.result.current.upsertPolicy(input); });
    expect(ok).toBe(true);
    expect(upsertPolicyMock).toHaveBeenCalledWith(input);
    expect(rendered.result.current.policies[0].minPrice).toBe('118.00');
    expect(rendered.result.current.notice).not.toBe('');

    upsertPolicyMock.mockRejectedValueOnce(new Error('min_price 低于成本底价'));
    // failed 是第二次 upsert 的失败返回值。
    let failed = true;
    await act(async () => /* 提交一次失败的 upsert */ { failed = await rendered.result.current.upsertPolicy(input); });
    expect(failed).toBe(false);
    expect(rendered.result.current.error).toBe('min_price 低于成本底价');
  });

  test('pausePolicy 沿用原 min_price/降幅/间隔提交 enabled:false', /* 断言暂停单品保留原参数。 */ async () => {
    // rendered 是托管面板 Hook 的渲染句柄。
    const rendered = renderHook(() => useManagedRepricePanel());
    await waitFor(() => /* 等待初始加载完成 */ expect(rendered.result.current.loading).toBe(false));
    await act(async () => /* 暂停单品 */ { await rendered.result.current.pausePolicy(basePolicy); });
    expect(upsertPolicyMock).toHaveBeenCalledWith({
      purchaseId: 12, minPrice: '120.00', maxSingleDropBps: 300, minIntervalDays: 3, enabled: false,
    });
  });

  test('resetCircuit 成功后刷新熔断列表并提示，失败时写入错误', /* 断言熔断复位成功与失败分支。 */ async () => {
    // rendered 是托管面板 Hook 的渲染句柄。
    const rendered = renderHook(() => useManagedRepricePanel());
    await waitFor(() => /* 等待初始加载完成 */ expect(rendered.result.current.loading).toBe(false));
    getSettingsMock.mockResolvedValueOnce({ ...baseSettings, circuits: [] });
    await act(async () => /* 确认复位 acc-1 */ { await rendered.result.current.resetCircuit('acc-1'); });
    expect(resetCircuitMock).toHaveBeenCalledWith('acc-1');
    expect(rendered.result.current.circuits).toEqual([]);
    expect(rendered.result.current.notice).toContain('已复位');

    resetCircuitMock.mockRejectedValueOnce(new Error('该账号暂无托管熔断记录'));
    // failed 是第二次复位失败返回值。
    let failed = true;
    await act(async () => /* 触发一次失败复位 */ { failed = await rendered.result.current.resetCircuit('acc-1'); });
    expect(failed).toBe(false);
    expect(rendered.result.current.error).toBe('该账号暂无托管熔断记录');
  });

  test('runOnce 返回 circuitTripped=true 时设置已熔断人工核对提示', /* 断言熔断结果提示文案。 */ async () => {
    runOnceMock.mockResolvedValueOnce({
      startedAt: 1, finishedAt: 2, attempted: true, scannedPolicies: 1, skippedLocal: 0,
      policyId: 5, purchaseId: 12, cookieId: 'acc-1', itemId: 'item-9', status: 'uncertain',
      targetPrice: '140.00', beforePrice: '150.00', afterPrice: '0.00', reason: '回读价格不一致',
      circuitTripped: true, notified: true,
    });
    // rendered 是托管面板 Hook 的渲染句柄。
    const rendered = renderHook(() => useManagedRepricePanel());
    await waitFor(() => /* 等待初始加载完成 */ expect(rendered.result.current.loading).toBe(false));
    await act(async () => /* 执行一轮托管 */ { await rendered.result.current.runOnce(); });
    expect(rendered.result.current.runResult?.circuitTripped).toBe(true);
    expect(rendered.result.current.notice).toContain('已熔断');
    expect(rendered.result.current.notice).toContain('人工核对');
  });

  test('runOnce 遇到 HTTP 409 冲突时设置正在执行中提示且不写普通错误', /* 断言 409 专用提示。 */ async () => {
    // conflictError 是模拟 runContractRequest 抛出的 409 错误形态。
    const conflictError = Object.assign(new Error('托管改价正在执行，请稍后查看结果'), { status: 409 });
    runOnceMock.mockRejectedValueOnce(conflictError);
    // rendered 是托管面板 Hook 的渲染句柄。
    const rendered = renderHook(() => useManagedRepricePanel());
    await waitFor(() => /* 等待初始加载完成 */ expect(rendered.result.current.loading).toBe(false));
    await act(async () => /* 触发并发托管冲突 */ { await rendered.result.current.runOnce(); });
    expect(rendered.result.current.notice).toContain('正在执行中');
    expect(rendered.result.current.error).toBe('');
    expect(rendered.result.current.runResult).toBeNull();
  });
});

describe('手动建议请求 Hook 生命周期与竞态', /* 验证绝不自动 POST、切换采购单丢弃旧响应与卸载保护。 */ () => {
  test('调价参谋与换题 Hook 挂载后不自动发任何 POST', /* render 后不调用时 POST 调用数为 0。 */ async () => {
    // staleRendered 是调价参谋 Hook 的渲染句柄。
    const staleRendered = renderHook(() => useStaleAdviceRequest());
    // copyRendered 是换题 Hook 的渲染句柄。
    const copyRendered = renderHook(() => useCopyAdviceRequest());
    await act(async () => /* 等待若干微任务确认没有异步自动请求 */ { await Promise.resolve(); });
    expect(staleRendered.result.current.staleAdvice).toBeNull();
    expect(copyRendered.result.current.copyAdvice).toBeNull();
    expect(stalePostMock).not.toHaveBeenCalled();
    expect(copyPostMock).not.toHaveBeenCalled();
  });

  test('只有手动调用才请求调价参谋，切换 purchaseId 后旧响应晚到不覆盖新结果', /* 用延迟 Promise 验证代次与采购单双重校验。 */ async () => {
    // firstDeferred 是采购单 1 的慢响应。
    const firstDeferred = createDeferred<StaleLadderAdvice>();
    // secondDeferred 是采购单 2 的先完成响应。
    const secondDeferred = createDeferred<StaleLadderAdvice>();
    stalePostMock.mockImplementationOnce(/* 返回采购单 1 的延迟 Promise。 */ () => firstDeferred.promise);
    stalePostMock.mockImplementationOnce(/* 返回采购单 2 的延迟 Promise。 */ () => secondDeferred.promise);
    // rendered 是调价参谋 Hook 的渲染句柄。
    const rendered = renderHook(/* 挂载调价参谋 Hook，验证未手动触发前不发请求。 */ () => useStaleAdviceRequest());
    expect(stalePostMock).not.toHaveBeenCalled();

    // firstCall 是第一笔请求 Promise。
    let firstCall: Promise<StaleLadderAdvice | null> = Promise.resolve(null);
    // secondCall 是第二笔请求 Promise。
    let secondCall: Promise<StaleLadderAdvice | null> = Promise.resolve(null);
    act(() => /* 先发起采购单 1 再发起采购单 2 */ {
      firstCall = rendered.result.current.requestStaleAdvice(1);
      secondCall = rendered.result.current.requestStaleAdvice(2);
    });
    expect(stalePostMock).toHaveBeenCalledTimes(2);

    await act(async () => /* 先让采购单 2 返回 */ {
      secondDeferred.resolve(makeStaleAdvice(2));
      await secondCall;
    });
    expect(rendered.result.current.staleAdvice?.purchaseId).toBe(2);

    await act(async () => /* 再让采购单 1 晚到，应被丢弃 */ {
      firstDeferred.resolve(makeStaleAdvice(1, '旧采购单迟到结果'));
      await firstCall;
    });
    expect(rendered.result.current.staleAdvice?.purchaseId).toBe(2);
    expect(rendered.result.current.staleAdvice?.summary).not.toContain('迟到');
    expect(rendered.result.current.staleLoading).toBe(false);
  });

  test('resetStaleAdvice 清空结果并使在飞旧响应失效；requestCopyAdvice 同理', /* 覆盖 reset、resetForPurchase 与换题竞态。 */ async () => {
    stalePostMock.mockResolvedValueOnce(makeStaleAdvice(7));
    // staleRendered 是调价参谋 Hook 的渲染句柄。
    const staleRendered = renderHook(() => useStaleAdviceRequest());
    await act(async () => /* 生成采购单 7 的调价建议 */ { await staleRendered.result.current.requestStaleAdvice(7); });
    expect(staleRendered.result.current.staleAdvice?.purchaseId).toBe(7);
    act(() => /* 调用 resetForPurchase 清空旧结果 */ { staleRendered.result.current.resetForPurchase(8); });
    expect(staleRendered.result.current.staleAdvice).toBeNull();

    // copyFirst 是换题第一笔慢响应。
    const copyFirst = createDeferred<StaleCopyAdvice>();
    copyPostMock.mockImplementationOnce(/* 返回第一笔换题延迟 Promise。 */ () => copyFirst.promise);
    copyPostMock.mockResolvedValueOnce(makeCopyAdvice(9));
    // copyRendered 是换题 Hook 的渲染句柄。
    const copyRendered = renderHook(() => /* 挂载换题文案 Hook。 */ useCopyAdviceRequest());
    expect(copyPostMock).not.toHaveBeenCalled();
    // oldCopyCall 是第一笔换题请求 Promise。
    let oldCopyCall: Promise<StaleCopyAdvice | null> = Promise.resolve(null);
    await act(async () => /* 第一笔换题未完成时切到采购单 9 并完成 */ {
      oldCopyCall = copyRendered.result.current.requestCopyAdvice(7);
      await copyRendered.result.current.requestCopyAdvice(9);
    });
    await act(async () => /* 旧换题响应迟到 */ {
      copyFirst.resolve(makeCopyAdvice(7, '迟到标题'));
      await oldCopyCall;
    });
    expect(copyRendered.result.current.copyAdvice?.purchaseId).toBe(9);
    expect(copyRendered.result.current.copyAdvice?.title).toBe('标题 9');

    act(() => /* 调用 resetCopyAdvice 清空 */ { copyRendered.result.current.resetCopyAdvice(); });
    expect(copyRendered.result.current.copyAdvice).toBeNull();
  });

  test('建议请求失败写入可读错误，卸载后迟到响应不写状态', /* 覆盖 catch 分支与卸载分支。 */ async () => {
    stalePostMock.mockRejectedValueOnce(new Error('仅已上架采购单可使用'));
    // errorRendered 是触发失败的 Hook 渲染句柄。
    const errorRendered = renderHook(() => useStaleAdviceRequest());
    await act(async () => /* 手动触发失败请求 */ { await errorRendered.result.current.requestStaleAdvice(12); });
    expect(errorRendered.result.current.staleError).toBe('仅已上架采购单可使用');
    expect(errorRendered.result.current.staleLoading).toBe(false);

    copyPostMock.mockRejectedValueOnce(new Error('模型服务异常'));
    // copyErrorRendered 是触发换题失败的 Hook 渲染句柄。
    const copyErrorRendered = renderHook(() => useCopyAdviceRequest());
    await act(async () => /* 手动触发换题失败请求 */ { await copyErrorRendered.result.current.requestCopyAdvice(12); });
    expect(copyErrorRendered.result.current.copyError).toBe('模型服务异常');

    // deferred 是卸载后才完成的换题响应。
    const deferred = createDeferred<StaleCopyAdvice>();
    copyPostMock.mockReturnValueOnce(deferred.promise);
    // errorSpy 监听卸载后 setState 告警。
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    // unmountedRendered 是即将卸载的 Hook 渲染句柄。
    const unmountedRendered = renderHook(() => useCopyAdviceRequest());
    // inflight 是卸载前发出的在飞请求。
    let inflight: Promise<StaleCopyAdvice | null> = Promise.resolve(null);
    act(() => /* 发起在飞请求后立即卸载 */ { inflight = unmountedRendered.result.current.requestCopyAdvice(3); });
    unmountedRendered.unmount();
    await act(async () => /* 卸载后完成迟到响应 */ {
      deferred.resolve(makeCopyAdvice(3));
      await inflight;
    });
    expect(errorSpy).not.toHaveBeenCalled();
    errorSpy.mockRestore();
  });
});
