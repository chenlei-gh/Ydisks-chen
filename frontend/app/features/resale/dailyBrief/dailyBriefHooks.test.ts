// @vitest-environment jsdom
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { ApiError } from '../../../../shared/http/client';
import {
  getAdvancedModelsSnapshot,
  getBocpdObservation,
  getDailyBriefSettings,
  listDailyBriefRuns,
  previewDailyBrief,
  putDailyBriefSettings,
  sendDailyBrief,
} from './dailyBriefApi';
import { useAdvancedModels, useDailyBrief } from './dailyBriefHooks';
import type {
  AdvancedModelsSnapshot,
  BOCPDResult,
  BriefWindowMetrics,
  DailyBriefMetrics,
  DailyBriefResult,
  DailyBriefRun,
  DailyBriefSettings,
} from './dailyBriefTypes';

vi.mock('./dailyBriefApi', /* 以 API 替身隔离网络，直接验证 Hook 的取消、代次与状态行为。 */ () => ({
  getAdvancedModelsSnapshot: vi.fn(),
  getBocpdObservation: vi.fn(),
  getDailyBriefSettings: vi.fn(),
  listDailyBriefRuns: vi.fn(),
  previewDailyBrief: vi.fn(),
  putDailyBriefSettings: vi.fn(),
  sendDailyBrief: vi.fn(),
}));

// getSettingsMock 是每日简报设置读取 API 替身。
const getSettingsMock = vi.mocked(getDailyBriefSettings);
// putSettingsMock 是每日简报设置保存 API 替身。
const putSettingsMock = vi.mocked(putDailyBriefSettings);
// listRunsMock 是简报运行历史读取 API 替身。
const listRunsMock = vi.mocked(listDailyBriefRuns);
// previewMock 是手动简报预览 API 替身。
const previewMock = vi.mocked(previewDailyBrief);
// sendMock 是手动简报发送 API 替身。
const sendMock = vi.mocked(sendDailyBrief);
// getSnapshotMock 是进阶模型快照读取 API 替身。
const getSnapshotMock = vi.mocked(getAdvancedModelsSnapshot);
// getBocpdMock 是 BOCPD 只读观察 API 替身。
const getBocpdMock = vi.mocked(getBocpdObservation);

/** Deferred 是测试手动控制完成或拒绝时机的 Promise 句柄。 */
interface Deferred<T> {
  /** promise 是交给被测 Hook 等待的延迟结果。 */
  promise: Promise<T>;
  /** resolve 用于按测试指定顺序完成延迟结果。 */
  resolve: (value: T) => void;
  /** reject 用于按测试指定顺序拒绝延迟结果。 */
  reject: (reason: unknown) => void;
}

/** createDeferred 创建可精确模拟旧请求晚到、操作挂起与卸载取消的延迟 Promise。 */
const createDeferred = <T,>(): Deferred<T> => {
  // resolveFn 保存延迟结果的完成函数，初始空实现会在 Promise 构造期间被替换。
  let resolveFn: (value: T) => void = () => undefined;
  // rejectFn 保存延迟结果的拒绝函数，初始空实现会在 Promise 构造期间被替换。
  let rejectFn: (reason: unknown) => void = () => undefined;
  // promise 是暴露给 API 替身的延迟 Promise。
  const promise = new Promise<T>(/* 捕获完成与拒绝句柄供测试控制响应顺序。 */ (/* resolve 是测试稍后触发的完成函数。 */ resolve, /* reject 是测试稍后触发的拒绝函数。 */ reject) => {
    resolveFn = resolve;
    rejectFn = reject;
  });
  return { promise, resolve: resolveFn, reject: rejectFn };
};

// baseSettings 是默认关闭且每日 09:00 推送的服务端设置样本。
const baseSettings: DailyBriefSettings = { enabled: false, time: '09:00' };

// baseWindow 是字段完整的窗口经营指标，金额均为元字符串。
const baseWindow: BriefWindowMetrics = {
  saleCount: 1, gross: '100.00', platformFee: '5.00', expectedReturnLoss: '2.00', estimatedNet: '93.00',
  windowReturnCount: 0, windowReturnLoss: '0.00', actualNet: '95.00', returnedSaleCount: 0, unknownCostSales: 0,
  resaleCalls: 1, resaleFailedCalls: 0, resaleTotalTokens: 100, accountCalls: 0, accountFailedCalls: 0, accountTotalTokens: 0,
};

// baseMetrics 是字段完整的简报结构化指标，空数组用于聚焦 Hook 行为而非展示明细。
const baseMetrics: DailyBriefMetrics = {
  windowStart: 1767110400, windowEnd: 1767196800, sevenDayStart: 1766592000, sevenDayEnd: 1767196800,
  runDate: '2026-12-31', statDate: '2026-12-30', yesterday: baseWindow,
  last7Days: { ...baseWindow, saleCount: 7, gross: '700.00' }, floorIntentAvailable: false,
  floorIntentNote: '意向计数仅供参考', taggedConversationCount: 2, pressureEnabled: true,
  pressureThresholdDays: 10, pressureCount: 0, pressureItems: [], reconcilePendingCount: 0, reconcileItems: [],
  automationNeedsReviewCount: 0, automationDeadLetterCount: 0, denoiseDegradedBatches7d: 0,
  accounts: {
    accountTotal: 1, accountEnabled: 1, accountDisabled: 0, accountOnline: 1,
    accountAuthExpired: 0, accountRuntimeOther: 0, runtimeAvailable: true, runtimeNote: '',
  },
  aiBudgetNote: 'AI 预算请求前拒绝与软拦截未单独落库',
};

/** makeRun 构造带指定标题的完整简报运行记录，时间字段均为 Unix 秒。 */
const makeRun = (/* title 是用于区分不同响应的用户可见简报标题。 */ title: string): DailyBriefRun => ({
  id: 1, runKey: `run:${title}`, runDate: '2026-12-31', triggerSource: 'manual', status: 'succeeded',
  windowStart: 1767110400, windowEnd: 1767196800, textSource: 'rule', title, body: `${title}正文`, aiNote: '',
  channelCount: 1, notified: true, errorKind: '', attemptCount: 1,
  startedAt: 1767196800, finishedAt: 1767196802, createdAt: 1767196800, updatedAt: 1767196802,
});

/** makeResult 构造带指定标题的完整预览或发送结果，并复用相同结构化指标。 */
const makeResult = (/* title 是用于区分不同响应的用户可见简报标题。 */ title: string): DailyBriefResult => ({
  run: makeRun(title),
  metrics: baseMetrics,
});

// baseSnapshot 是未达 30 单门槛时三模型锁定的完整只读快照。
const baseSnapshot: AdvancedModelsSnapshot = {
  unreturnedSales: 12, requiredSales: 30, gateReached: false, truncated: false, warnings: [],
  jamesStein: { status: 'locked', reason: '样本不足', shrinkWeightBps: 0, priorMeanConcessionBps: 0, items: [] },
  mvt: {
    status: 'locked', reason: '样本不足', shopDailyReturnBps: 0, avgHoldSeconds: 0,
    turnoverSampleCount: 0, profitSampleCount: 0, switchCost: '0.00', items: [],
  },
  kelly: { status: 'locked', reason: '样本不足', hardCapConfigured: false, hardCap: '0.00', items: [] },
};

// baseBocpd 是双指标达标的完整 BOCPD 只读观察结果。
const baseBocpd: BOCPDResult = {
  keyword: '旧词', minDropBps: 1500, totalBatches: 18, observedBatches: 18, windowBatchLimit: 60,
  requiredBatches: 15, status: 'alert', changeProbBps: 7600, referenceMedian: '100.00', latestMedian: '82.00',
  dropBps: 1800, alert: true, reason: '变点概率与跌幅双达标',
};

// invalidBocpdInputs 覆盖空关键词、Unicode 超长、越界门限及非纯整数写法。
const invalidBocpdInputs = [
  { name: '空关键词', keyword: '   ', minDrop: '1500' },
  { name: '61 字关键词', keyword: '杯'.repeat(61), minDrop: '1500' },
  { name: '门限低于 500', keyword: '保温杯', minDrop: '499' },
  { name: '门限高于 5000', keyword: '保温杯', minDrop: '5001' },
  { name: '非数字门限', keyword: '保温杯', minDrop: 'abc' },
  { name: '小数门限', keyword: '保温杯', minDrop: '1500.5' },
  { name: '科学计数法门限', keyword: '保温杯', minDrop: '1e3' },
];

beforeEach(() => /* 重置 API 替身并提供 fulfilled 默认值，避免无关初始请求挂起。 */ {
  vi.resetAllMocks();
  getSettingsMock.mockResolvedValue(baseSettings);
  putSettingsMock.mockResolvedValue({ enabled: true, time: '10:15' });
  listRunsMock.mockResolvedValue([]);
  previewMock.mockResolvedValue(makeResult('默认预览'));
  sendMock.mockResolvedValue(makeResult('默认发送'));
  getSnapshotMock.mockResolvedValue(baseSnapshot);
  getBocpdMock.mockResolvedValue(baseBocpd);
});

afterEach(() => /* 每个用例后卸载 Hook 并清理 jsdom 容器。 */ {
  cleanup();
});

describe('useDailyBrief', /* 验证初始并行加载、设置保存、预览发送、取消与晚到响应隔离。 */ () => {
  test('初始并行读取设置和历史且绝不自动预览或发送', /* 设置挂起时历史仍已发起并独立回填。 */ async () => {
    // deferredSettings 是故意挂起的初始设置请求。
    const deferredSettings = createDeferred<DailyBriefSettings>();
    getSettingsMock.mockReturnValueOnce(deferredSettings.promise);
    listRunsMock.mockResolvedValueOnce([makeRun('初始历史')]);
    // rendered 是每日简报 Hook 的渲染句柄。
    const rendered = renderHook(/* 挂载 Hook 同时启动设置与历史读取。 */ () => useDailyBrief());
    expect(getSettingsMock).toHaveBeenCalledTimes(1);
    expect(listRunsMock).toHaveBeenCalledTimes(1);
    expect(previewMock).not.toHaveBeenCalled();
    expect(sendMock).not.toHaveBeenCalled();
    await waitFor(() => /* 等待历史在设置仍挂起时独立完成回填。 */ expect(rendered.result.current.runs).toHaveLength(1));
    expect(rendered.result.current.loading).toBe(true);
    await act(async () => /* 完成初始设置请求，使表单采用服务端值。 */ {
      deferredSettings.resolve({ enabled: true, time: '09:30' });
      await deferredSettings.promise;
    });
    await waitFor(() => /* 等待两项初始请求均落定。 */ expect(rendered.result.current.loading).toBe(false));
    expect(rendered.result.current.settings).toEqual({ enabled: true, time: '09:30' });
    expect(rendered.result.current.enabled).toBe(true);
    expect(rendered.result.current.timeInput).toBe('09:30');
  });

  test('初始历史失败不阻塞设置回填并展示安全错误', /* 验证两项初始请求的错误处理相互独立。 */ async () => {
    listRunsMock.mockRejectedValueOnce(new Error('历史读取不可用'));
    // rendered 是每日简报 Hook 的渲染句柄。
    const rendered = renderHook(() => useDailyBrief());
    await waitFor(() => /* 等待历史失败文案进入统一错误状态。 */ expect(rendered.result.current.error).toBe('历史读取不可用'));
    expect(rendered.result.current.enabled).toBe(false);
    expect(rendered.result.current.timeInput).toBe('09:00');
    expect(rendered.result.current.settings).toEqual(baseSettings);
    expect(rendered.result.current.loading).toBe(false);
  });

  test('卸载会 abort 初始设置与历史请求', /* 捕获两个初始请求的真实 AbortSignal 并验证取消。 */ () => {
    // deferredSettings 是保持挂起的设置响应。
    const deferredSettings = createDeferred<DailyBriefSettings>();
    // deferredRuns 是保持挂起的历史响应。
    const deferredRuns = createDeferred<DailyBriefRun[]>();
    // settingsSignal 保存设置请求收到的取消信号。
    let settingsSignal: AbortSignal | undefined;
    // runsSignal 保存历史请求收到的取消信号。
    let runsSignal: AbortSignal | undefined;
    getSettingsMock.mockImplementationOnce(/* 捕获初始设置信号并返回挂起响应。 */ (/* options 携带 Hook 创建的初始设置取消信号。 */ options) => {
      settingsSignal = options?.signal;
      return deferredSettings.promise;
    });
    listRunsMock.mockImplementationOnce((/* limit 缺省表示采用服务端默认历史条数。 */ limit, /* options 携带 Hook 创建的历史取消信号。 */ options) => {
      expect(limit).toBeUndefined();
      runsSignal = options?.signal;
      return deferredRuns.promise;
    });
    // rendered 是每日简报 Hook 的渲染句柄。
    const rendered = renderHook(/* 挂载每日简报 Hook 以登记两个初始请求信号。 */ () => useDailyBrief());
    expect(settingsSignal?.aborted).toBe(false);
    expect(runsSignal?.aborted).toBe(false);
    rendered.unmount();
    expect(settingsSignal?.aborted).toBe(true);
    expect(runsSignal?.aborted).toBe(true);
  });

  test('卸载会 abort 进行中的手动预览且晚到结果不写状态', /* 验证操作请求同样登记到统一取消集合。 */ async () => {
    // rendered 是每日简报 Hook 的渲染句柄。
    const rendered = renderHook(() => useDailyBrief());
    await waitFor(() => /* 等待初始加载完成后再触发预览。 */ expect(rendered.result.current.loading).toBe(false));
    // deferredPreview 是卸载前保持挂起的预览响应。
    const deferredPreview = createDeferred<DailyBriefResult>();
    // previewSignal 保存手动预览请求收到的取消信号。
    let previewSignal: AbortSignal | undefined;
    previewMock.mockImplementationOnce((/* useAI 是当前 AI 点评选择。 */ useAI, /* options 携带手动预览取消信号。 */ options) => {
      expect(useAI).toBe(false);
      previewSignal = options?.signal;
      return deferredPreview.promise;
    });
    // operation 保存预览动作 Promise，供卸载后完成并确认安全收尾。
    let operation: Promise<void> = Promise.resolve();
    act(() => /* 启动一次保持挂起的手动预览。 */ {
      operation = rendered.result.current.preview();
    });
    expect(previewSignal?.aborted).toBe(false);
    rendered.unmount();
    expect(previewSignal?.aborted).toBe(true);
    await act(async () => /* 卸载后完成旧预览，generation 与 mounted 守卫应丢弃结果。 */ {
      deferredPreview.resolve(makeResult('卸载后晚到'));
      await operation;
    });
  });

  test('连续预览时旧响应晚到不覆盖新结果', /* 第二次预览先成功，再完成第一次挂起响应。 */ async () => {
    // rendered 是每日简报 Hook 的渲染句柄。
    const rendered = renderHook(() => useDailyBrief());
    await waitFor(() => /* 等待初始加载完成。 */ expect(rendered.result.current.loading).toBe(false));
    // oldPreview 是第一次预览的延迟响应。
    const oldPreview = createDeferred<DailyBriefResult>();
    previewMock.mockReturnValueOnce(oldPreview.promise).mockResolvedValueOnce(makeResult('新预览'));
    // oldOperation 保存第一次预览动作 Promise。
    let oldOperation: Promise<void> = Promise.resolve();
    act(() => /* 发起第一次暂不完成的预览。 */ {
      oldOperation = rendered.result.current.preview();
    });
    await act(async () => /* 第二次预览会 abort 第一次并立即成功。 */ {
      await rendered.result.current.preview();
    });
    expect(rendered.result.current.previewResult?.run.title).toBe('新预览');
    await act(async () => /* 第一次响应晚到，不得回退当前预览。 */ {
      oldPreview.resolve(makeResult('旧预览'));
      await oldOperation;
    });
    expect(rendered.result.current.previewResult?.run.title).toBe('新预览');
    expect(rendered.result.current.previewing).toBe(false);
  });

  test('保存设置成功采用服务端确认值并清除错误', /* 验证 enabled、timeInput 与 settings 同步回填。 */ async () => {
    // rendered 是每日简报 Hook 的渲染句柄。
    const rendered = renderHook(() => useDailyBrief());
    await waitFor(() => /* 等待初始设置回填。 */ expect(rendered.result.current.loading).toBe(false));
    act(() => /* 用户修改开关和推送时间但尚未保存。 */ {
      rendered.result.current.setEnabled(true);
      rendered.result.current.setTimeInput('09:30');
    });
    await act(async () => /* 保存当前设置，服务端规范化时间为 10:15。 */ {
      await rendered.result.current.saveSettings();
    });
    expect(putSettingsMock).toHaveBeenCalledWith({ enabled: true, time: '09:30' }, { signal: expect.any(AbortSignal) });
    expect(rendered.result.current.settings).toEqual({ enabled: true, time: '10:15' });
    expect(rendered.result.current.enabled).toBe(true);
    expect(rendered.result.current.timeInput).toBe('10:15');
    expect(rendered.result.current.error).toBeNull();
    expect(rendered.result.current.saving).toBe(false);
  });

  test('保存设置 400 失败保留当前表单并展示服务端安全消息', /* 使用真实 ApiError 覆盖 HTTP 400 分支。 */ async () => {
    putSettingsMock.mockRejectedValueOnce(new ApiError(400, {
      code: 'invalid_argument', message: '推送时间格式无效', request_id: 'req-settings-400',
    }));
    // rendered 是每日简报 Hook 的渲染句柄。
    const rendered = renderHook(() => useDailyBrief());
    await waitFor(() => /* 等待初始设置回填。 */ expect(rendered.result.current.loading).toBe(false));
    act(() => /* 用户输入待保存的新开关与时间。 */ {
      rendered.result.current.setEnabled(true);
      rendered.result.current.setTimeInput('09:30');
    });
    await act(async () => /* 保存失败不应清空或回滚用户正在编辑的表单。 */ {
      await rendered.result.current.saveSettings();
    });
    expect(rendered.result.current.enabled).toBe(true);
    expect(rendered.result.current.timeInput).toBe('09:30');
    expect(rendered.result.current.settings).toEqual(baseSettings);
    expect(rendered.result.current.error).toBe('推送时间格式无效');
    expect(rendered.result.current.saving).toBe(false);
  });

  test('手动预览成功传递 AI 选项并展示结果', /* 验证 previewResult 与 previewing 的成功收尾。 */ async () => {
    previewMock.mockResolvedValueOnce(makeResult('AI 手动预览'));
    // rendered 是每日简报 Hook 的渲染句柄。
    const rendered = renderHook(() => useDailyBrief());
    await waitFor(() => /* 等待初始加载完成。 */ expect(rendered.result.current.loading).toBe(false));
    act(() => /* 用户勾选预览时使用 AI 点评。 */ rendered.result.current.setUseAI(true));
    await act(async () => /* 用户点击预览简报。 */ {
      await rendered.result.current.preview();
    });
    expect(previewMock).toHaveBeenCalledWith(true, { signal: expect.any(AbortSignal) });
    expect(rendered.result.current.previewResult?.run.title).toBe('AI 手动预览');
    expect(rendered.result.current.previewing).toBe(false);
    expect(rendered.result.current.error).toBeNull();
  });

  test('手动预览普通失败保留已有预览并展示错误', /* 第二次失败不得清空第一次成功内容。 */ async () => {
    previewMock.mockResolvedValueOnce(makeResult('保留的预览')).mockRejectedValueOnce(new Error('预览模型不可用'));
    // rendered 是每日简报 Hook 的渲染句柄。
    const rendered = renderHook(() => useDailyBrief());
    await waitFor(() => /* 等待初始加载完成。 */ expect(rendered.result.current.loading).toBe(false));
    await act(async () => /* 第一次预览成功。 */ {
      await rendered.result.current.preview();
    });
    await act(async () => /* 第二次预览普通失败。 */ {
      await rendered.result.current.preview();
    });
    expect(rendered.result.current.previewResult?.run.title).toBe('保留的预览');
    expect(rendered.result.current.error).toBe('预览模型不可用');
    expect(rendered.result.current.previewing).toBe(false);
  });

  test('发送成功更新 lastSent 并刷新一次运行历史', /* 第二次历史响应替换初始历史。 */ async () => {
    listRunsMock.mockResolvedValueOnce([makeRun('旧历史')]).mockResolvedValueOnce([makeRun('发送后历史')]);
    sendMock.mockResolvedValueOnce(makeResult('已发送简报'));
    // rendered 是每日简报 Hook 的渲染句柄。
    const rendered = renderHook(() => useDailyBrief());
    await waitFor(() => /* 等待初始历史回填。 */ expect(rendered.result.current.loading).toBe(false));
    await act(async () => /* 用户点击立即发送并等待历史刷新。 */ {
      await rendered.result.current.send();
    });
    expect(sendMock).toHaveBeenCalledWith({ signal: expect.any(AbortSignal) });
    expect(rendered.result.current.lastSent?.run.title).toBe('已发送简报');
    expect(rendered.result.current.runs[0].title).toBe('发送后历史');
    expect(listRunsMock).toHaveBeenCalledTimes(2);
    expect(rendered.result.current.sending).toBe(false);
    expect(rendered.result.current.error).toBeNull();
  });

  test('发送 409 显示固定冲突文案并刷新一次运行历史', /* 使用真实 ApiError(409) 覆盖结构化冲突判断。 */ async () => {
    listRunsMock.mockResolvedValueOnce([]).mockResolvedValueOnce([makeRun('冲突后历史')]);
    sendMock.mockRejectedValueOnce(new ApiError(409, {
      code: 'conflict', message: '服务端原始冲突信息', request_id: 'req-send-409',
    }));
    // rendered 是每日简报 Hook 的渲染句柄。
    const rendered = renderHook(() => useDailyBrief());
    await waitFor(() => /* 等待初始加载完成。 */ expect(rendered.result.current.loading).toBe(false));
    await act(async () => /* 发送遇到已有任务冲突，并等待一次历史刷新。 */ {
      await rendered.result.current.send();
    });
    expect(rendered.result.current.error).toBe('已有简报任务正在生成，请稍后再试');
    expect(rendered.result.current.runs[0].title).toBe('冲突后历史');
    expect(listRunsMock).toHaveBeenCalledTimes(2);
    expect(rendered.result.current.lastSent).toBeNull();
    expect(rendered.result.current.sending).toBe(false);
  });

  test('发送普通失败展示错误且不额外刷新历史', /* 非 409 失败不使用固定冲突文案。 */ async () => {
    sendMock.mockRejectedValueOnce(new Error('通知队列不可用'));
    // rendered 是每日简报 Hook 的渲染句柄。
    const rendered = renderHook(() => useDailyBrief());
    await waitFor(() => /* 等待初始加载完成。 */ expect(rendered.result.current.loading).toBe(false));
    await act(async () => /* 发送普通失败。 */ {
      await rendered.result.current.send();
    });
    expect(rendered.result.current.error).toBe('通知队列不可用');
    expect(listRunsMock).toHaveBeenCalledTimes(1);
    expect(rendered.result.current.lastSent).toBeNull();
    expect(rendered.result.current.sending).toBe(false);
  });
});

describe('useAdvancedModels', /* 验证快照只读加载、BOCPD 本地校验、取消与晚到响应隔离。 */ () => {
  test('初始只读取一次快照且绝不自动查询 BOCPD', /* 快照成功后仍不发生任何变点请求。 */ async () => {
    // rendered 是进阶模型 Hook 的渲染句柄。
    const rendered = renderHook(() => useAdvancedModels());
    await waitFor(() => /* 等待初始快照完成。 */ expect(rendered.result.current.snapshotLoading).toBe(false));
    expect(getSnapshotMock).toHaveBeenCalledTimes(1);
    expect(getBocpdMock).not.toHaveBeenCalled();
    expect(rendered.result.current.snapshot).toEqual(baseSnapshot);
    expect(rendered.result.current.bocpdKeyword).toBe('');
    expect(rendered.result.current.minDropBpsInput).toBe('1500');
  });

  test('快照读取失败展示错误并结束加载', /* 快照失败不触发 BOCPD 补偿请求。 */ async () => {
    getSnapshotMock.mockRejectedValueOnce(new Error('模型快照不可用'));
    // rendered 是进阶模型 Hook 的渲染句柄。
    const rendered = renderHook(() => useAdvancedModels());
    await waitFor(() => /* 等待快照错误进入独立状态。 */ expect(rendered.result.current.snapshotError).toBe('模型快照不可用'));
    expect(rendered.result.current.snapshotLoading).toBe(false);
    expect(rendered.result.current.snapshot).toBeNull();
    expect(getBocpdMock).not.toHaveBeenCalled();
  });

  test('卸载会 abort 初始快照请求', /* 捕获快照请求的真实取消信号。 */ () => {
    // deferredSnapshot 是保持挂起的快照响应。
    const deferredSnapshot = createDeferred<AdvancedModelsSnapshot>();
    // snapshotSignal 保存快照请求收到的取消信号。
    let snapshotSignal: AbortSignal | undefined;
    getSnapshotMock.mockImplementationOnce((/* options 携带初始快照取消信号。 */ options) => {
      snapshotSignal = options?.signal;
      return deferredSnapshot.promise;
    });
    // rendered 是进阶模型 Hook 的渲染句柄。
    const rendered = renderHook(/* 挂载进阶模型 Hook 以登记初始快照请求信号。 */ () => useAdvancedModels());
    expect(snapshotSignal?.aborted).toBe(false);
    rendered.unmount();
    expect(snapshotSignal?.aborted).toBe(true);
  });

  test.each(invalidBocpdInputs)('非法 BOCPD 输入：$name 本地拦截且零请求', /* 本地校验失败时只写中文错误。 */ async (/* input 是一组非法关键词或跌幅门限。 */ input) => {
    // rendered 是进阶模型 Hook 的渲染句柄。
    const rendered = renderHook(() => useAdvancedModels());
    await waitFor(() => /* 等待初始快照完成，避免与查询状态混淆。 */ expect(rendered.result.current.snapshotLoading).toBe(false));
    act(() => /* 用户输入当前非法组合。 */ {
      rendered.result.current.setBocpdKeyword(input.keyword);
      rendered.result.current.setMinDropBpsInput(input.minDrop);
    });
    await act(async () => /* 点击查询变点，输入非法时应在发请求前返回。 */ {
      await rendered.result.current.runBocpdQuery();
    });
    expect(rendered.result.current.bocpdError).toBe('关键词须为 1 到 60 个字符，跌幅门限须为 500 到 5000 的整数');
    expect(getBocpdMock).not.toHaveBeenCalled();
    expect(rendered.result.current.bocpdLoading).toBe(false);
  });

  test('关键词变化 abort 旧 BOCPD，旧响应晚到不覆盖新关键词结果', /* 旧请求挂起后切换关键词并完成新查询。 */ async () => {
    // rendered 是进阶模型 Hook 的渲染句柄。
    const rendered = renderHook(() => useAdvancedModels());
    await waitFor(() => /* 等待初始快照完成。 */ expect(rendered.result.current.snapshotLoading).toBe(false));
    // oldQuery 是旧关键词的延迟 BOCPD 响应。
    const oldQuery = createDeferred<BOCPDResult>();
    // oldSignal 保存旧关键词请求收到的取消信号。
    let oldSignal: AbortSignal | undefined;
    getBocpdMock.mockImplementationOnce(/* 捕获旧关键词查询信号并返回挂起响应。 */ (/* keyword 是旧行情关键词。 */ keyword, /* minDropBps 是旧查询跌幅门限。 */ minDropBps, /* options 携带旧 BOCPD 取消信号。 */ options) => {
      expect(keyword).toBe('旧词');
      expect(minDropBps).toBe(1500);
      oldSignal = options?.signal;
      return oldQuery.promise;
    }).mockResolvedValueOnce({ ...baseBocpd, keyword: '新词', reason: '新词结果' });
    act(() => /* 用户输入旧关键词。 */ rendered.result.current.setBocpdKeyword('旧词'));
    // oldOperation 保存旧关键词查询动作 Promise。
    let oldOperation: Promise<void> = Promise.resolve();
    act(() => /* 发起保持挂起的旧关键词查询。 */ {
      oldOperation = rendered.result.current.runBocpdQuery();
    });
    expect(oldSignal?.aborted).toBe(false);
    act(() => /* 关键词改为新词，应立即取消旧请求并清空旧结果。 */ rendered.result.current.setBocpdKeyword('新词'));
    expect(oldSignal?.aborted).toBe(true);
    expect(rendered.result.current.bocpdResult).toBeNull();
    await act(async () => /* 新关键词查询成功并展示新结果。 */ {
      await rendered.result.current.runBocpdQuery();
    });
    expect(rendered.result.current.bocpdResult?.keyword).toBe('新词');
    await act(async () => /* 旧请求随后完成，不得覆盖新关键词结果。 */ {
      oldQuery.resolve({ ...baseBocpd, keyword: '旧词', reason: '旧词晚到' });
      await oldOperation;
    });
    expect(rendered.result.current.bocpdResult?.keyword).toBe('新词');
    expect(rendered.result.current.bocpdResult?.reason).toBe('新词结果');
    expect(rendered.result.current.bocpdLoading).toBe(false);
  });

  test('合法查询去除关键词空白并提交默认 1500 门限', /* 验证用户点击后的真实参数与结果回填。 */ async () => {
    getBocpdMock.mockResolvedValueOnce({ ...baseBocpd, keyword: '保温杯' });
    // rendered 是进阶模型 Hook 的渲染句柄。
    const rendered = renderHook(() => useAdvancedModels());
    await waitFor(() => /* 等待初始快照完成。 */ expect(rendered.result.current.snapshotLoading).toBe(false));
    act(() => /* 用户输入首尾带空白的行情关键词，门限保持默认 1500。 */ rendered.result.current.setBocpdKeyword(' 保温杯 '));
    await act(async () => /* 用户点击查询变点。 */ {
      await rendered.result.current.runBocpdQuery();
    });
    expect(getBocpdMock).toHaveBeenCalledWith('保温杯', 1500, { signal: expect.any(AbortSignal) });
    expect(rendered.result.current.bocpdResult?.keyword).toBe('保温杯');
    expect(rendered.result.current.bocpdError).toBeNull();
    expect(rendered.result.current.bocpdLoading).toBe(false);
  });

  test('BOCPD 普通失败展示独立错误且保留已有结果', /* 第二次查询失败不清空第一次成功内容。 */ async () => {
    getBocpdMock.mockResolvedValueOnce(baseBocpd).mockRejectedValueOnce(new Error('变点服务不可用'));
    // rendered 是进阶模型 Hook 的渲染句柄。
    const rendered = renderHook(() => useAdvancedModels());
    await waitFor(() => /* 等待初始快照完成。 */ expect(rendered.result.current.snapshotLoading).toBe(false));
    act(() => /* 用户输入合法关键词。 */ rendered.result.current.setBocpdKeyword('旧词'));
    await act(async () => /* 第一次合法查询成功。 */ {
      await rendered.result.current.runBocpdQuery();
    });
    await act(async () => /* 第二次相同关键词查询普通失败。 */ {
      await rendered.result.current.runBocpdQuery();
    });
    expect(rendered.result.current.bocpdResult).toEqual(baseBocpd);
    expect(rendered.result.current.bocpdError).toBe('变点服务不可用');
    expect(rendered.result.current.bocpdLoading).toBe(false);
  });
});
