// @vitest-environment jsdom
import { act, renderHook, waitFor } from '@testing-library/react';
import React from 'react';
import { beforeEach, describe, expect, test, vi } from 'vitest';
import { ApiError } from '../../../shared/http/client';
import {
  appendKeywordReply,
  createReadinessDeliveryTemplate,
  createReadinessDraft,
  getReadinessSnapshot,
  isReadinessAbortError,
  listReadinessAccountOptions,
  runReadinessChecks,
  saveAccountDefaultReply,
  saveAccountShopRules,
  toReadinessErrorMessage,
} from './api';
import { useReadinessAccounts, useReadinessDrafts, useReadinessSnapshot } from './hooks';
import type {
  ReadinessAccountOption,
  ReadinessCheckItem,
  ReadinessCheckRunResult,
  ReadinessDraftResult,
  ReadinessSnapshot,
} from './types';

vi.mock('./api', /* readinessApiMockFactory 提供开卖就绪状态编排所需的全部接口替身。 */ () => ({
  appendKeywordReply: vi.fn(),
  createReadinessDeliveryTemplate: vi.fn(),
  createReadinessDraft: vi.fn(),
  getReadinessSnapshot: vi.fn(),
  isReadinessAbortError: vi.fn(),
  listReadinessAccountOptions: vi.fn(),
  runReadinessChecks: vi.fn(),
  saveAccountDefaultReply: vi.fn(),
  saveAccountShopRules: vi.fn(),
  toReadinessErrorMessage: vi.fn(),
}));

// getSnapshotMock 是只读快照读取的可控替身；它零平台请求、零 token、零外部副作用。
const getSnapshotMock = vi.mocked(getReadinessSnapshot);
// runChecksMock 是显式深度检测的可控替身；每次调用都真实消耗 token 并可能真发通知。
const runChecksMock = vi.mocked(runReadinessChecks);
// listAccountsMock 是账号摘要读取的可控替身。
const listAccountsMock = vi.mocked(listReadinessAccountOptions);
// createDraftMock 是 AI 草拟的可控替身；每次调用都真实消耗 token。
const createDraftMock = vi.mocked(createReadinessDraft);
// appendKeywordMock 是关键词追加的可控替身。
const appendKeywordMock = vi.mocked(appendKeywordReply);
// saveDefaultReplyMock 是默认回复整行覆盖的可控替身。
const saveDefaultReplyMock = vi.mocked(saveAccountDefaultReply);
// createTemplateMock 是发货模板创建的可控替身。
const createTemplateMock = vi.mocked(createReadinessDeliveryTemplate);
// saveShopRulesMock 是店铺规则整行覆盖的可控替身。
const saveShopRulesMock = vi.mocked(saveAccountShopRules);
// isAbortErrorMock 是取消与超时判定替身；这里保留真实语义，避免把普通失败误判成可静默收口。
const isAbortErrorMock = vi.mocked(isReadinessAbortError);
// toErrorMessageMock 是失败提示映射替身；这里保留真实语义，确保断言看到的是固定中文文案。
const toErrorMessageMock = vi.mocked(toReadinessErrorMessage);

/**
 * statusMessages 是本测试复刻的固定中文失败提示表；它与适配层的登记表保持一致，用于断言界面文案永不回显上游原文。
 */
const statusMessages: Readonly<Record<number, string>> = {
  400: '请求参数无效，请检查勾选的检测项与输入内容后重试。',
  401: '登录状态已失效，请重新登录后再试。',
  403: '当前登录用户无权执行该操作。',
  404: '目标账号不存在或不属于当前登录用户，本次没有调用任何模型。',
  409: '当前账号的 AI 议价与固定规则改价配置冲突，请先在账号 AI 设置中调整。',
  500: '服务内部处理失败，请稍后重试。',
  502: 'AI 上游服务不可用，本次草拟未完成，请稍后重试。',
};

// upstreamPayload 是模拟服务端统一错误信封；其中的 message 绝不能出现在用户可见文案里。
const upstreamPayload = { code: 'readiness_failed', message: 'upstream-secret-detail-do-not-show', request_id: 'req-1' };

/**
 * pendingResponse 返回一份由测试控制落地时机的挂起响应，用于制造迟到响应或卸载后的响应。
 * 第一个返回值是尚未落地的 Promise；第二个返回值是让它落地的完成回调。
 */
const pendingResponse = <T>(): [Promise<T>, (value: T) => void] => {
  // resolve 是测试用来让挂起响应落地的完成回调。
  let resolve: (value: T) => void = () => undefined;
  // promise 是尚未落地的响应，何时完成完全由测试决定。
  const promise = new Promise<T>(/* promiseExecutor 把完成回调交给测试控制，用于制造迟到响应。 */ currentResolve => { resolve = currentResolve; });
  return [promise, resolve];
};

// passItem 是已通过且无动作键的检查项。
const passItem: ReadinessCheckItem = { key: 'cookie', title: '账号凭证', group: '账号', status: 'pass', blocking: false, detail: '凭证有效。', actionKey: '' };

// textPingItem 是文本连通性动作项；快照里它恒为尚未检测。
const textPingItem: ReadinessCheckItem = { key: 'ai_text', title: 'AI 文本连通性', group: 'AI', status: 'not_run', blocking: false, detail: '需显式检测。', actionKey: 'ai_text_ping' };

// visionPingItem 是视觉连通性动作项；快照里它恒为尚未检测。
const visionPingItem: ReadinessCheckItem = { key: 'ai_vision', title: 'AI 视觉连通性', group: 'AI', status: 'not_run', blocking: false, detail: '需显式检测。', actionKey: 'ai_vision_ping' };

// notificationItem 是通知渠道动作项；执行它会真实发送一条测试通知。
const notificationItem: ReadinessCheckItem = { key: 'notify', title: '通知渠道', group: '通知', status: 'not_run', blocking: false, detail: '会真实发送一条通知。', actionKey: 'notification_channel_send_test' };

// blockingFailItem 是阻塞开卖且已失败的检查项。
const blockingFailItem: ReadinessCheckItem = { key: 'budget', title: '预算护栏', group: '预算', status: 'fail', blocking: true, detail: '预算未配置。', actionKey: '' };

// snapshot 是首屏读取返回的权威快照；三条动作项尚未检测，一条阻塞项已失败。
const snapshot: ReadinessSnapshot = {
  generatedAt: 1_700_000_000,
  ready: false,
  blockingCount: 1,
  warningCount: 0,
  notRunCount: 3,
  checks: [passItem, blockingFailItem, textPingItem, visionPingItem, notificationItem],
  categorySuggestions: ['数码配件', '手机壳'],
};

// staleSnapshot 是应当被代次保护丢弃的过期快照；它与权威快照的读数完全不同。
const staleSnapshot: ReadinessSnapshot = { ...snapshot, ready: true, blockingCount: 0, notRunCount: 0, checks: [passItem] };

// executedTextPing 是文本连通性检测通过后的结论。
const executedTextPing: ReadinessCheckItem = { ...textPingItem, status: 'pass', detail: '连通正常。' };

// executedNotificationFail 是通知渠道检测失败后的结论；单项失败写进该项状态，不整体翻成失败。
const executedNotificationFail: ReadinessCheckItem = { ...notificationItem, status: 'fail', detail: '渠道不可用。' };

// runResult 是文本连通性检测的返回结果。
const runResult: ReadinessCheckRunResult = { ranAt: 1_700_000_100, checks: [executedTextPing] };

// usableAccount 是已启用且持有凭证的账号，可用于草拟。
const usableAccount: ReadinessAccountOption = { id: 'cookie-1', nickname: '小明', username: 'xiaoming', enabled: true, hasCookie: true };

// unusableAccount 是没有凭证的账号，不进入可选列表。
const unusableAccount: ReadinessAccountOption = { id: 'cookie-2', nickname: '无凭证', username: 'nocookie', enabled: true, hasCookie: false };

// draftResult 是四类建议齐备且两项既有配置均非空的草拟结果。
const draftResult: ReadinessDraftResult = {
  category: '数码配件',
  keywords: [
    { keyword: '包邮吗', reply: '本店满 99 元包邮。' },
    { keyword: '有货吗', reply: '现货当天发出。' },
  ],
  defaultReply: '您好，客服稍后回复。',
  existingDefaultReply: '旧的默认回复',
  deliveryTemplates: [
    { name: '默认发货', messages: ['第一句', '第二句'] },
    { name: '备用发货', messages: ['备用一'] },
  ],
  shopRules: '新的店铺规则',
  existingShopRules: '旧的店铺规则',
  notices: ['本次结果只是草拟建议。', '关键词只能追加。', '默认回复与店铺规则是整行覆盖。', '发货模板是用户级归属。'],
};

// draftResultWithoutExisting 是两项既有配置均为空的草拟结果；此时覆盖写入无需显式确认。
const draftResultWithoutExisting: ReadinessDraftResult = { ...draftResult, existingDefaultReply: '', existingShopRules: '' };

// staleDraft 是应当被账号切换丢弃的过期草拟结果；它属于另一个账号且品类不同。
const staleDraft: ReadinessDraftResult = { ...draftResult, category: '旧账号品类', existingDefaultReply: '', existingShopRules: '' };

// StrictModeWrapperProps 描述 StrictMode 测试包装器接收的 React 子节点。
interface StrictModeWrapperProps {
  /** children 保存测试 Hook 在 StrictMode 包装器中的 React 子节点。 */
  children: React.ReactNode;
}

// strictModeWrapper 用于复现应用入口的 StrictMode 开发期 effect 重挂载行为。
const strictModeWrapper = (props: StrictModeWrapperProps): React.ReactElement => React.createElement(React.StrictMode, null, props.children);

/**
 * prepareAccountMocks 为账号摘要读取补齐默认返回。
 * 三个 Hook 的首屏副作用互相独立，测试必须在挂载前给全部读取替身准备好返回值，否则未准备的替身会返回 undefined 并让挂载失败。
 */
const prepareAccountMocks = (): void => {
  listAccountsMock.mockResolvedValue([usableAccount, unusableAccount]);
};

describe('useReadinessSnapshot', /* 当前测试组验证只读快照读取、显式深度检测、取消、过期响应与卸载保护。 */ () => {
  beforeEach(/* 当前回调彻底重置全部接口替身，避免 once 队列跨用例残留。 */ () => {
    vi.resetAllMocks();
    isAbortErrorMock.mockImplementation(/* abortPredicate 复刻真实的取消与超时判定语义。 */ error => error instanceof Error && (error.message.includes('取消') || error.message.includes('超时')));
    toErrorMessageMock.mockImplementation(/* messageMapper 复刻真实的固定中文提示映射语义。 */ (error, fallback) => {
      if (error instanceof ApiError) return statusMessages[error.status] ?? fallback;
      if (error instanceof Error && error.message.includes('取消')) return '请求已取消。';
      if (error instanceof Error && error.message.includes('超时')) return '请求超时，请稍后重试。';
      return fallback;
    });
    getSnapshotMock.mockResolvedValue(snapshot);
    runChecksMock.mockResolvedValue(runResult);
    prepareAccountMocks();
    createDraftMock.mockResolvedValue(draftResult);
    appendKeywordMock.mockResolvedValue();
    saveDefaultReplyMock.mockResolvedValue();
    createTemplateMock.mockResolvedValue();
    saveShopRulesMock.mockResolvedValue();
  });

  test('挂载只读取快照，绝不自动执行深度检测', /* 当前回调验证耗 token 且可能真发通知的动作只能由显式点击触发。 */ async () => {
    // hook 保存快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
    await waitFor(/* loadAssertion 等待首屏快照读取完成。 */ () => expect(hook.result.current.loading).toBe(false));
    expect(getSnapshotMock).toHaveBeenCalledTimes(1);
    expect(runChecksMock).not.toHaveBeenCalled();
    expect(createDraftMock).not.toHaveBeenCalled();
    expect(hook.result.current.snapshot).toEqual(snapshot);
    expect(hook.result.current.error).toBe('');
    expect(hook.result.current.checking).toBe(false);
    hook.unmount();
  });

  test('快照读取失败时给出固定中文提示且不透传上游原文', /* 当前回调验证用户永远看不到服务端内部信息。 */ async () => {
    getSnapshotMock.mockRejectedValueOnce(new ApiError(500, upstreamPayload));
    // hook 保存快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
    await waitFor(/* loadAssertion 等待失败提示写入状态。 */ () => expect(hook.result.current.error).not.toBe(''));
    expect(hook.result.current.error).toBe('服务内部处理失败，请稍后重试。');
    expect(hook.result.current.error).not.toContain('upstream-secret-detail-do-not-show');
    expect(hook.result.current.snapshot).toBeNull();
    hook.unmount();
  });

  test('快照读取失败时各状态码都得到可展示的中文提示', /* 当前回调验证任务要求的全部失败状态码都有界面文案。 */ async () => {
    for (const status /* status 是当前待校验的失败状态码。 */ of [400, 401, 403, 404, 500, 502]) {
      vi.resetAllMocks();
      isAbortErrorMock.mockImplementation(/* abortPredicate 复刻真实的取消与超时判定语义。 */ error => error instanceof Error && (error.message.includes('取消') || error.message.includes('超时')));
      toErrorMessageMock.mockImplementation(/* messageMapper 复刻真实的固定中文提示映射语义。 */ (error, fallback) => {
        if (error instanceof ApiError) return statusMessages[error.status] ?? fallback;
        if (error instanceof Error && error.message.includes('取消')) return '请求已取消。';
        if (error instanceof Error && error.message.includes('超时')) return '请求超时，请稍后重试。';
        return fallback;
      });
      getSnapshotMock.mockRejectedValueOnce(new ApiError(status, upstreamPayload));
      prepareAccountMocks();
      // hook 保存快照域 Hook 的当前测试状态。
      const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
      await waitFor(/* loadAssertion 等待失败提示写入状态。 */ () => expect(hook.result.current.error).not.toBe(''));
      expect(hook.result.current.error).toBe(statusMessages[status]);
      hook.unmount();
    }
  });

  test('取消信号被交给快照读取', /* 当前回调验证卸载与新请求都能真正取消在途读取。 */ async () => {
    // hook 保存快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
    await waitFor(/* loadAssertion 等待首屏快照读取完成。 */ () => expect(hook.result.current.loading).toBe(false));
    // options 是首屏读取收到的控制参数。
    const options = getSnapshotMock.mock.calls[0][0];
    expect(options?.signal).toBeInstanceOf(AbortSignal);
    expect(options?.signal?.aborted).toBe(false);
    hook.unmount();
    expect(options?.signal?.aborted).toBe(true);
  });

  test('卸载后的迟到响应不会写入界面状态', /* 当前回调验证卸载保护。 */ async () => {
    // [pending, resolvePending] 是首屏读取留下的挂起响应及其完成回调。
    const [pending, resolvePending] = pendingResponse<ReadinessSnapshot>();
    getSnapshotMock.mockReturnValueOnce(pending);
    // hook 保存快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
    hook.unmount();
    await act(/* settleAction 让卸载后的响应落地。 */ async () => {
      resolvePending(snapshot);
      await pending.catch(/* pendingError 是被卸载保护丢弃的读取失败。 */ () => undefined);
    });
    expect(getSnapshotMock).toHaveBeenCalledTimes(1);
  });

  test('重新读取快照后迟到的旧响应不会覆盖最新快照', /* 当前回调验证代次保护。 */ async () => {
    // [stale, resolveStale] 是第一次读取留下的挂起响应及其完成回调。
    const [stale, resolveStale] = pendingResponse<ReadinessSnapshot>();
    getSnapshotMock.mockReturnValueOnce(stale).mockResolvedValueOnce(snapshot);
    // hook 保存快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
    // pendingLoad 是尚未完成的首次读取。
    const pendingLoad = hook.result.current.loadSnapshot();
    await act(/* reloadAction 发起第二次读取并让它先完成。 */ async () => {
      await hook.result.current.loadSnapshot();
    });
    await act(/* settleAction 让过期的首次响应落地。 */ async () => {
      resolveStale(staleSnapshot);
      await pendingLoad.catch(/* pendingError 是被代次保护丢弃的首次读取失败。 */ () => undefined);
    });
    expect(hook.result.current.snapshot).toEqual(snapshot);
    expect(hook.result.current.snapshot?.notRunCount).toBe(3);
    hook.unmount();
  });

  test('重新读取会取消上一次在途读取', /* 当前回调验证重复点击不会让两个读取同时占着连接。 */ async () => {
    // [first, resolveFirst] 是第一次读取留下的挂起响应及其完成回调。
    const [first, resolveFirst] = pendingResponse<ReadinessSnapshot>();
    getSnapshotMock.mockReturnValueOnce(first).mockResolvedValueOnce(snapshot);
    // hook 保存快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
    // pendingLoad 是尚未完成的首次读取。
    const pendingLoad = hook.result.current.loadSnapshot();
    // firstOptions 是首次读取收到的控制参数。
    const firstOptions = getSnapshotMock.mock.calls[0][0];
    await act(/* reloadAction 发起第二次读取并让它完成。 */ async () => {
      await hook.result.current.loadSnapshot();
    });
    expect(firstOptions?.signal?.aborted).toBe(true);
    await act(/* settleAction 让已被取消的首次响应落地。 */ async () => {
      resolveFirst(staleSnapshot);
      await pendingLoad.catch(/* pendingError 是被取消的首次读取失败。 */ () => undefined);
    });
    expect(hook.result.current.snapshot).toEqual(snapshot);
    hook.unmount();
  });

  test('空动作键集合在本地拦下且不发请求', /* 当前回调验证服务端必然返回 400 的情况不会真的打到服务端。 */ async () => {
    // hook 保存快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
    await waitFor(/* loadAssertion 等待首屏快照读取完成。 */ () => expect(hook.result.current.loading).toBe(false));
    // executed 记录本次深度检测是否真的有结论落地；初值刻意取真，用来证明本地拦截会把它翻成假。
    let executed = true;
    await act(/* runAction 提交空动作键集合。 */ async () => {
      executed = await hook.result.current.runChecks([]);
    });
    expect(executed).toBe(false);
    expect(runChecksMock).not.toHaveBeenCalled();
    expect(hook.result.current.error).toBe('请先勾选至少一项深度检测。');
    hook.unmount();
  });

  test('全是空白动作键时同样在本地拦下且不发请求', /* 当前回调验证空白输入不会被当成有效动作键提交。 */ async () => {
    // hook 保存快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
    await waitFor(/* loadAssertion 等待首屏快照读取完成。 */ () => expect(hook.result.current.loading).toBe(false));
    // executed 记录本次深度检测是否真的有结论落地；初值刻意取真，用来证明空白输入被拦下时它不会保持为真。
    let executed = true;
    await act(/* runAction 提交全空白动作键集合。 */ async () => {
      executed = await hook.result.current.runChecks(['  ', '']);
    });
    expect(executed).toBe(false);
    expect(runChecksMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('深度检测只提交去重后的动作键', /* 当前回调验证同一动作不会被重复提交给服务端。 */ async () => {
    // hook 保存快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
    await waitFor(/* loadAssertion 等待首屏快照读取完成。 */ () => expect(hook.result.current.loading).toBe(false));
    await act(/* runAction 执行一次深度检测。 */ async () => {
      await hook.result.current.runChecks([' ai_text_ping ', 'ai_text_ping']);
    });
    expect(runChecksMock).toHaveBeenCalledWith(['ai_text_ping'], expect.objectContaining({ signal: expect.any(AbortSignal) }));
    hook.unmount();
  });

  test('深度检测结论并入本地快照并重新统计读数', /* 当前回调验证服务端不持久化结论，因此界面必须本地合并。 */ async () => {
    // hook 保存快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
    await waitFor(/* loadAssertion 等待首屏快照读取完成。 */ () => expect(hook.result.current.loading).toBe(false));
    // executed 记录本次深度检测是否真的有结论落地；初值刻意取假，用来证明成功路径会把它翻成真。
    let executed = false;
    await act(/* runAction 执行一次深度检测。 */ async () => {
      executed = await hook.result.current.runChecks(['ai_text_ping']);
    });
    expect(executed).toBe(true);
    // merged 是合并后的快照。
    const merged = hook.result.current.snapshot;
    expect(merged?.checks.find(/* item 是合并后的单项结论。 */ item => item.key === 'ai_text')?.status).toBe('pass');
    expect(merged?.notRunCount).toBe(2);
    expect(merged?.blockingCount).toBe(1);
    expect(merged?.ready).toBe(false);
    expect(hook.result.current.checking).toBe(false);
    hook.unmount();
  });

  test('深度检测后不重新读取快照', /* 当前回调验证重读会把刚跑出的结论冲回尚未检测。 */ async () => {
    // hook 保存快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
    await waitFor(/* loadAssertion 等待首屏快照读取完成。 */ () => expect(hook.result.current.loading).toBe(false));
    await act(/* runAction 执行一次深度检测。 */ async () => {
      await hook.result.current.runChecks(['ai_text_ping']);
    });
    expect(getSnapshotMock).toHaveBeenCalledTimes(1);
    hook.unmount();
  });

  test('单项失败写进该项状态而不把整次检测翻成失败', /* 当前回调验证已得结果不会整体丢失。 */ async () => {
    runChecksMock.mockResolvedValueOnce({ ranAt: 2, checks: [executedNotificationFail] });
    // hook 保存快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
    await waitFor(/* loadAssertion 等待首屏快照读取完成。 */ () => expect(hook.result.current.loading).toBe(false));
    // executed 记录本次深度检测是否真的有结论落地；单项失败仍算落地，因此初值取假以区分整次请求失败。
    let executed = false;
    await act(/* runAction 执行通知渠道检测。 */ async () => {
      executed = await hook.result.current.runChecks(['notification_channel_send_test']);
    });
    expect(executed).toBe(true);
    expect(hook.result.current.error).toBe('');
    expect(hook.result.current.snapshot?.checks.find(/* item 是合并后的单项结论。 */ item => item.key === 'notify')?.status).toBe('fail');
    hook.unmount();
  });

  test('深度检测失败时保留旧快照并给出固定中文提示', /* 当前回调验证失败不会让已读取的快照消失。 */ async () => {
    runChecksMock.mockRejectedValueOnce(new ApiError(400, upstreamPayload));
    // hook 保存快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
    await waitFor(/* loadAssertion 等待首屏快照读取完成。 */ () => expect(hook.result.current.loading).toBe(false));
    // executed 记录本次深度检测是否真的有结论落地；初值刻意取真，用来证明整次请求失败时它会被翻成假。
    let executed = true;
    await act(/* runAction 执行一次会失败的深度检测。 */ async () => {
      executed = await hook.result.current.runChecks(['ai_text_ping']);
    });
    expect(executed).toBe(false);
    expect(hook.result.current.error).toBe('请求参数无效，请检查勾选的检测项与输入内容后重试。');
    expect(hook.result.current.snapshot).toEqual(snapshot);
    expect(hook.result.current.checking).toBe(false);
    hook.unmount();
  });

  test('深度检测被取消时静默收口且不写失败提示', /* 当前回调验证被取代的旧检测不会污染当前界面。 */ async () => {
    runChecksMock.mockRejectedValueOnce(new Error('请求已取消'));
    // hook 保存快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
    await waitFor(/* loadAssertion 等待首屏快照读取完成。 */ () => expect(hook.result.current.loading).toBe(false));
    // executed 记录本次深度检测是否真的有结论落地；初值刻意取真，用来证明被取消的请求不会留下任何结论。
    let executed = true;
    await act(/* runAction 执行一次被取消的深度检测。 */ async () => {
      executed = await hook.result.current.runChecks(['ai_text_ping']);
    });
    expect(executed).toBe(false);
    expect(hook.result.current.error).toBe('');
    hook.unmount();
  });

  test('在飞期间重复点击不会发出第二个深度检测请求', /* 当前回调验证每次检测都真实消耗 token 并可能真发通知，重复点击必须被拦下。 */ async () => {
    // [pending, resolvePending] 是本次深度检测留下的挂起响应及其完成回调。
    const [pending, resolvePending] = pendingResponse<ReadinessCheckRunResult>();
    runChecksMock.mockReturnValueOnce(pending);
    // hook 保存快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建快照域 Hook 测试实例。 */ () => useReadinessSnapshot());
    await waitFor(/* loadAssertion 等待首屏快照读取完成。 */ () => expect(hook.result.current.loading).toBe(false));
    // firstRun 是第一次深度检测，它尚未落地。
    const firstRun = hook.result.current.runChecks(['ai_text_ping']);
    await waitFor(/* checkingAssertion 等待在飞标记生效。 */ () => expect(hook.result.current.checking).toBe(true));
    // secondExecuted 记录第二次点击是否真的发出请求；初值刻意取真，用来证明在飞门闩会把它翻成假。
    let secondExecuted = true;
    await act(/* secondRunAction 在第一次检测未完成时再次点击。 */ async () => {
      secondExecuted = await hook.result.current.runChecks(['ai_vision_ping']);
    });
    expect(secondExecuted).toBe(false);
    expect(runChecksMock).toHaveBeenCalledTimes(1);
    await act(/* settleAction 让第一次检测落地。 */ async () => {
      resolvePending(runResult);
      await firstRun.catch(/* pendingError 是被取消的检测失败。 */ () => undefined);
    });
    expect(hook.result.current.checking).toBe(false);
    expect(hook.result.current.snapshot?.checks.find(/* item 是合并后的单项结论。 */ item => item.key === 'ai_text')?.status).toBe('pass');
    hook.unmount();
  });

  test('StrictMode 重挂载后仍能写入快照状态', /* 当前回调验证模拟卸载不会永久阻断最新快照响应。 */ async () => {
    // hook 保存 StrictMode 下快照域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建 StrictMode 快照域 Hook 测试实例。 */ () => useReadinessSnapshot(), { wrapper: strictModeWrapper });
    await act(/* loadAction 执行一次快照读取并等待 StrictMode 重挂载后的状态更新。 */ async () => {
      await hook.result.current.loadSnapshot();
    });
    expect(hook.result.current.loading).toBe(false);
    expect(hook.result.current.snapshot).toEqual(snapshot);
    hook.unmount();
  });
});

describe('useReadinessAccounts', /* 当前测试组验证草拟账号摘要读取的失败、取消、过期响应与卸载保护。 */ () => {
  beforeEach(/* 当前回调彻底重置全部接口替身，避免 once 队列跨用例残留。 */ () => {
    vi.resetAllMocks();
    isAbortErrorMock.mockImplementation(/* abortPredicate 复刻真实的取消与超时判定语义。 */ error => error instanceof Error && (error.message.includes('取消') || error.message.includes('超时')));
    toErrorMessageMock.mockImplementation(/* messageMapper 复刻真实的固定中文提示映射语义。 */ (error, fallback) => {
      if (error instanceof ApiError) return statusMessages[error.status] ?? fallback;
      if (error instanceof Error && error.message.includes('取消')) return '请求已取消。';
      if (error instanceof Error && error.message.includes('超时')) return '请求超时，请稍后重试。';
      return fallback;
    });
    listAccountsMock.mockResolvedValue([usableAccount, unusableAccount]);
    getSnapshotMock.mockResolvedValue(snapshot);
    runChecksMock.mockResolvedValue(runResult);
    createDraftMock.mockResolvedValue(draftResult);
    appendKeywordMock.mockResolvedValue();
    saveDefaultReplyMock.mockResolvedValue();
    createTemplateMock.mockResolvedValue();
    saveShopRulesMock.mockResolvedValue();
  });

  test('挂载只读取账号摘要且不读取任何凭证', /* 当前回调验证账号下拉只消费非敏感摘要。 */ async () => {
    // hook 保存账号域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建账号域 Hook 测试实例。 */ () => useReadinessAccounts());
    await waitFor(/* loadAssertion 等待首屏账号摘要读取完成。 */ () => expect(hook.result.current.loadingAccounts).toBe(false));
    expect(listAccountsMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.accounts).toEqual([usableAccount, unusableAccount]);
    expect(hook.result.current.accountsError).toBe('');
    hook.unmount();
  });

  test('账号摘要读取失败时给出固定中文提示', /* 当前回调验证失败文案不包含上游原文。 */ async () => {
    listAccountsMock.mockRejectedValueOnce(new ApiError(403, upstreamPayload));
    // hook 保存账号域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建账号域 Hook 测试实例。 */ () => useReadinessAccounts());
    await waitFor(/* loadAssertion 等待失败提示写入状态。 */ () => expect(hook.result.current.accountsError).not.toBe(''));
    expect(hook.result.current.accountsError).toBe('当前登录用户无权执行该操作。');
    expect(hook.result.current.accounts).toEqual([]);
    hook.unmount();
  });

  test('重新读取后迟到的旧响应不会覆盖最新账号摘要', /* 当前回调验证代次保护。 */ async () => {
    // [stale, resolveStale] 是第一次读取留下的挂起响应及其完成回调。
    const [stale, resolveStale] = pendingResponse<ReadinessAccountOption[]>();
    // 首屏副作用会先发起一次读取，测试随后再显式发起两次重新读取；三次返回值都必须显式登记，
    // 否则最后一次会回落到 beforeEach 的两账号默认值，断言就分不清「代次保护生效」与「恰好读到默认值」。
    listAccountsMock.mockReturnValueOnce(stale).mockResolvedValueOnce([usableAccount]).mockResolvedValueOnce([usableAccount]);
    // hook 保存账号域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建账号域 Hook 测试实例。 */ () => useReadinessAccounts());
    // pendingLoad 是尚未完成的首次读取。
    const pendingLoad = hook.result.current.loadAccounts();
    await act(/* reloadAction 发起第二次读取并让它先完成。 */ async () => {
      await hook.result.current.loadAccounts();
    });
    await act(/* settleAction 让过期的首次响应落地。 */ async () => {
      resolveStale([unusableAccount]);
      await pendingLoad.catch(/* pendingError 是被代次保护丢弃的首次读取失败。 */ () => undefined);
    });
    expect(hook.result.current.accounts).toEqual([usableAccount]);
    hook.unmount();
  });

  test('卸载时取消在途账号摘要读取', /* 当前回调验证卸载保护。 */ async () => {
    // hook 保存账号域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建账号域 Hook 测试实例。 */ () => useReadinessAccounts());
    await waitFor(/* loadAssertion 等待首屏账号摘要读取完成。 */ () => expect(hook.result.current.loadingAccounts).toBe(false));
    // options 是首屏读取收到的控制参数。
    const options = listAccountsMock.mock.calls[0][0];
    hook.unmount();
    expect(options?.signal?.aborted).toBe(true);
  });
});

describe('useReadinessDrafts', /* 当前测试组验证草拟触发、逐条勾选、覆盖确认、既有端点写入与账号切换。 */ () => {
  beforeEach(/* 当前回调彻底重置全部接口替身，避免 once 队列跨用例残留。 */ () => {
    vi.resetAllMocks();
    isAbortErrorMock.mockImplementation(/* abortPredicate 复刻真实的取消与超时判定语义。 */ error => error instanceof Error && (error.message.includes('取消') || error.message.includes('超时')));
    toErrorMessageMock.mockImplementation(/* messageMapper 复刻真实的固定中文提示映射语义。 */ (error, fallback) => {
      if (error instanceof ApiError) return statusMessages[error.status] ?? fallback;
      if (error instanceof Error && error.message.includes('取消')) return '请求已取消。';
      if (error instanceof Error && error.message.includes('超时')) return '请求超时，请稍后重试。';
      return fallback;
    });
    createDraftMock.mockResolvedValue(draftResult);
    appendKeywordMock.mockResolvedValue();
    saveDefaultReplyMock.mockResolvedValue();
    createTemplateMock.mockResolvedValue();
    saveShopRulesMock.mockResolvedValue();
    getSnapshotMock.mockResolvedValue(snapshot);
    runChecksMock.mockResolvedValue(runResult);
    prepareAccountMocks();
  });

  test('挂载绝不自动发起草拟', /* 当前回调验证草拟会真实消耗 token，只能由显式点击触发。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    await act(/* settleAction 等待挂载副作用队列清空。 */ async () => { await Promise.resolve(); });
    expect(createDraftMock).not.toHaveBeenCalled();
    expect(hook.result.current.draft).toBeNull();
    expect(hook.result.current.drafting).toBe(false);
    hook.unmount();
  });

  test('输入账号与品类本身不发起草拟', /* 当前回调验证表单输入零请求。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 依次写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    expect(createDraftMock).not.toHaveBeenCalled();
    expect(hook.result.current.accountId).toBe('cookie-1');
    expect(hook.result.current.category).toBe('数码配件');
    hook.unmount();
  });

  test('未选择账号时本地拦下且不发请求', /* 当前回调验证前端不会用占位账号去触发真实模型调用。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 只写入主营品类。 */ () => {
      hook.result.current.changeCategory('数码配件');
    });
    // created 记录本次草拟是否真的发起；初值刻意取真，用来证明缺少账号时本地拦截会把它翻成假。
    let created = true;
    await act(/* draftAction 在未选择账号时尝试草拟。 */ async () => {
      created = await hook.result.current.createDraft();
    });
    expect(created).toBe(false);
    expect(createDraftMock).not.toHaveBeenCalled();
    expect(hook.result.current.draftError).toBe('请先选择草拟使用的账号。');
    hook.unmount();
  });

  test('未填写主营品类时本地拦下且不发请求', /* 当前回调验证聚合预填不会被当作事实直接提交。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 只写入账号。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
    });
    // created 记录本次草拟是否真的发起；初值刻意取真，用来证明缺少主营品类时本地拦截会把它翻成假。
    let created = true;
    await act(/* draftAction 在未填写品类时尝试草拟。 */ async () => {
      created = await hook.result.current.createDraft();
    });
    expect(created).toBe(false);
    expect(createDraftMock).not.toHaveBeenCalled();
    expect(hook.result.current.draftError).toBe('请先填写主营品类。');
    hook.unmount();
  });

  test('显式点击后按当前账号与品类发起一次草拟', /* 当前回调验证请求参数取自最新输入且只发一次。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId(' cookie-1 ');
      hook.result.current.changeCategory(' 数码配件 ');
    });
    // created 记录本次草拟是否真的发起；初值刻意取假，用来证明显式点击会把它翻成真。
    let created = false;
    await act(/* draftAction 发起一次草拟。 */ async () => {
      created = await hook.result.current.createDraft();
    });
    expect(created).toBe(true);
    expect(createDraftMock).toHaveBeenCalledTimes(1);
    expect(createDraftMock).toHaveBeenCalledWith('cookie-1', '数码配件', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(hook.result.current.draft).toEqual(draftResult);
    expect(hook.result.current.draftError).toBe('');
    expect(hook.result.current.drafting).toBe(false);
    hook.unmount();
  });

  test('草拟结果到达后没有任何条目被默认勾选也没有任何覆盖被默认确认', /* 当前回调验证写入必须由使用者逐条勾选。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    expect(hook.result.current.selection).toEqual({ keywordIndexes: [], defaultReply: false, deliveryTemplateIndexes: [], shopRules: false });
    expect(hook.result.current.confirmation).toEqual({ defaultReply: false, shopRules: false });
    hook.unmount();
  });

  test('草拟失败时给出固定中文提示且不产生任何建议', /* 当前回调验证界面不会回显上游原文。 */ async () => {
    createDraftMock.mockRejectedValueOnce(new ApiError(502, upstreamPayload));
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    // created 记录本次草拟是否真的发起；初值刻意取真，用来证明上游失败时它会被翻成假。
    let created = true;
    await act(/* draftAction 发起一次会失败的草拟。 */ async () => {
      created = await hook.result.current.createDraft();
    });
    expect(created).toBe(false);
    expect(hook.result.current.draftError).toBe('AI 上游服务不可用，本次草拟未完成，请稍后重试。');
    expect(hook.result.current.draftError).not.toContain('upstream-secret-detail-do-not-show');
    expect(hook.result.current.draft).toBeNull();
    hook.unmount();
  });

  test('账号不存在时给出零模型调用的中文提示', /* 当前回调验证 404 语义被如实告知使用者。 */ async () => {
    createDraftMock.mockRejectedValueOnce(new ApiError(404, upstreamPayload));
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-9');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次会失败的草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    expect(hook.result.current.draftError).toBe('目标账号不存在或不属于当前登录用户，本次没有调用任何模型。');
    hook.unmount();
  });

  test('在飞期间重复点击不会发出第二个草拟请求', /* 当前回调验证每次草拟都真实消耗 token。 */ async () => {
    // [pending, resolvePending] 是本次草拟留下的挂起响应及其完成回调。
    const [pending, resolvePending] = pendingResponse<ReadinessDraftResult>();
    createDraftMock.mockReturnValueOnce(pending);
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    // firstDraft 是第一次草拟，它尚未落地。
    const firstDraft = hook.result.current.createDraft();
    await waitFor(/* draftingAssertion 等待在飞标记生效。 */ () => expect(hook.result.current.drafting).toBe(true));
    // secondCreated 记录第二次点击是否真的发出草拟请求；初值刻意取真，用来证明在飞门闩会把它翻成假。
    let secondCreated = true;
    await act(/* secondDraftAction 在第一次草拟未完成时再次点击。 */ async () => {
      secondCreated = await hook.result.current.createDraft();
    });
    expect(secondCreated).toBe(false);
    expect(createDraftMock).toHaveBeenCalledTimes(1);
    await act(/* settleAction 让第一次草拟落地。 */ async () => {
      resolvePending(draftResult);
      await firstDraft.catch(/* pendingError 是被取消的草拟失败。 */ () => undefined);
    });
    expect(hook.result.current.drafting).toBe(false);
    expect(hook.result.current.draft).toEqual(draftResult);
    hook.unmount();
  });

  test('切换账号会丢弃该账号下已失效的草拟结果、勾选、确认与写入结果', /* 当前回调验证旧账号的建议不会写入新账号。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    act(/* selectAction 勾选一条关键词并确认覆盖。 */ () => {
      hook.result.current.toggleKeyword(0);
      hook.result.current.setDefaultReplyConfirmation(true);
    });
    expect(hook.result.current.draft).not.toBeNull();
    act(/* switchAction 切换到另一个账号。 */ () => {
      hook.result.current.changeAccountId('cookie-2');
    });
    expect(hook.result.current.accountId).toBe('cookie-2');
    expect(hook.result.current.draft).toBeNull();
    expect(hook.result.current.selection).toEqual({ keywordIndexes: [], defaultReply: false, deliveryTemplateIndexes: [], shopRules: false });
    expect(hook.result.current.confirmation).toEqual({ defaultReply: false, shopRules: false });
    expect(hook.result.current.outcomes).toEqual([]);
    expect(hook.result.current.draftError).toBe('');
    hook.unmount();
  });

  test('切换账号后迟到的旧账号草拟响应不会落地', /* 当前回调验证代次保护覆盖账号切换。 */ async () => {
    // [stale, resolveStale] 是旧账号草拟留下的挂起响应及其完成回调。
    const [stale, resolveStale] = pendingResponse<ReadinessDraftResult>();
    createDraftMock.mockReturnValueOnce(stale);
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入旧账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    // pendingDraft 是尚未完成的旧账号草拟。
    const pendingDraft = hook.result.current.createDraft();
    act(/* switchAction 在草拟未完成时切换账号。 */ () => {
      hook.result.current.changeAccountId('cookie-2');
    });
    await act(/* settleAction 让旧账号的草拟响应落地。 */ async () => {
      resolveStale(staleDraft);
      await pendingDraft.catch(/* pendingError 是被代次保护丢弃的草拟失败。 */ () => undefined);
    });
    expect(hook.result.current.accountId).toBe('cookie-2');
    expect(hook.result.current.draft).toBeNull();
    expect(hook.result.current.drafting).toBe(false);
    hook.unmount();
  });

  test('切换账号会取消在途草拟请求', /* 当前回调验证旧账号的在途请求不会继续占用连接。 */ async () => {
    // [pending, resolvePending] 是本次草拟留下的挂起响应及其完成回调。
    const [pending, resolvePending] = pendingResponse<ReadinessDraftResult>();
    createDraftMock.mockReturnValueOnce(pending);
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    // pendingDraft 是尚未完成的草拟。
    const pendingDraft = hook.result.current.createDraft();
    // options 是本次草拟收到的控制参数。
    const options = createDraftMock.mock.calls[0][2];
    act(/* switchAction 在草拟未完成时切换账号。 */ () => {
      hook.result.current.changeAccountId('cookie-2');
    });
    expect(options?.signal?.aborted).toBe(true);
    await act(/* settleAction 让已被取消的草拟响应落地。 */ async () => {
      resolvePending(staleDraft);
      await pendingDraft.catch(/* pendingError 是被取消的草拟失败。 */ () => undefined);
    });
    expect(hook.result.current.draft).toBeNull();
    hook.unmount();
  });

  test('尚未草拟时点击写入在本地拦下且不发任何请求', /* 当前回调验证没有建议时不会写出任何配置。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    await act(/* applyAction 在尚未草拟时尝试写入。 */ async () => {
      await hook.result.current.applySelection();
    });
    expect(hook.result.current.draftError).toBe('请先执行一次草拟。');
    expect(appendKeywordMock).not.toHaveBeenCalled();
    expect(saveDefaultReplyMock).not.toHaveBeenCalled();
    expect(createTemplateMock).not.toHaveBeenCalled();
    expect(saveShopRulesMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('未勾选任何条目时写入在本地拦下且不发任何请求', /* 当前回调验证写入必须由使用者显式勾选。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    await act(/* applyAction 在未勾选任何条目时尝试写入。 */ async () => {
      await hook.result.current.applySelection();
    });
    expect(hook.result.current.draftError).toBe('请先勾选至少一条要写入的建议。');
    expect(appendKeywordMock).not.toHaveBeenCalled();
    expect(saveDefaultReplyMock).not.toHaveBeenCalled();
    expect(createTemplateMock).not.toHaveBeenCalled();
    expect(saveShopRulesMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('当前默认回复非空且未显式确认时写入在本地拦下', /* 当前回调验证覆盖语义必须由使用者显式确认。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    act(/* selectAction 只勾选默认回复。 */ () => {
      hook.result.current.toggleDefaultReply();
    });
    await act(/* applyAction 在未确认覆盖时尝试写入。 */ async () => {
      await hook.result.current.applySelection();
    });
    expect(hook.result.current.draftError).toBe('默认回复是整行覆盖，当前已配置内容非空，请先显式确认覆盖。');
    expect(saveDefaultReplyMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('当前店铺规则非空且未显式确认时写入在本地拦下', /* 当前回调验证覆盖语义必须由使用者显式确认。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    act(/* selectAction 只勾选店铺规则。 */ () => {
      hook.result.current.toggleShopRules();
    });
    await act(/* applyAction 在未确认覆盖时尝试写入。 */ async () => {
      await hook.result.current.applySelection();
    });
    expect(hook.result.current.draftError).toBe('店铺规则是整行覆盖，当前已配置内容非空，请先显式确认覆盖。');
    expect(saveShopRulesMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('当前配置为空时覆盖写入无需显式确认', /* 当前回调验证确认只在既有内容非空时才是必需的。 */ async () => {
    createDraftMock.mockResolvedValueOnce(draftResultWithoutExisting);
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    act(/* selectAction 勾选默认回复与店铺规则。 */ () => {
      hook.result.current.toggleDefaultReply();
      hook.result.current.toggleShopRules();
    });
    await act(/* applyAction 写入已勾选建议。 */ async () => {
      await hook.result.current.applySelection();
    });
    expect(saveDefaultReplyMock).toHaveBeenCalledTimes(1);
    expect(saveShopRulesMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.draftError).toBe('');
    hook.unmount();
  });

  test('显式确认后覆盖写入才会发出', /* 当前回调验证确认状态只由使用者改变。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    act(/* selectAction 勾选默认回复并显式确认覆盖。 */ () => {
      hook.result.current.toggleDefaultReply();
      hook.result.current.setDefaultReplyConfirmation(true);
    });
    await act(/* applyAction 写入已勾选建议。 */ async () => {
      await hook.result.current.applySelection();
    });
    expect(saveDefaultReplyMock).toHaveBeenCalledWith('cookie-1', '您好，客服稍后回复。', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(hook.result.current.draftError).toBe('');
    hook.unmount();
  });

  test('关键词只按序号升序追加且绝不使用全量覆盖端点', /* 当前回调验证追加顺序与展示顺序一致。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    act(/* selectAction 先勾选第二条再勾选第一条。 */ () => {
      hook.result.current.toggleKeyword(1);
      hook.result.current.toggleKeyword(0);
    });
    await act(/* applyAction 写入已勾选建议。 */ async () => {
      await hook.result.current.applySelection();
    });
    expect(appendKeywordMock).toHaveBeenCalledTimes(2);
    expect(appendKeywordMock.mock.calls[0][1]).toBe('包邮吗');
    expect(appendKeywordMock.mock.calls[1][1]).toBe('有货吗');
    expect(saveDefaultReplyMock).not.toHaveBeenCalled();
    expect(createTemplateMock).not.toHaveBeenCalled();
    expect(saveShopRulesMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('再次点击同一条关键词会取消勾选', /* 当前回调验证勾选切换是幂等可逆的。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    act(/* toggleAction 勾选后再取消同一条关键词。 */ () => {
      hook.result.current.toggleKeyword(0);
      hook.result.current.toggleKeyword(0);
    });
    expect(hook.result.current.selection.keywordIndexes).toEqual([]);
    hook.unmount();
  });

  test('越界的关键词与发货模板序号被安全跳过', /* 当前回调验证异常勾选不会让写入崩溃。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    act(/* selectAction 勾选一个不存在的序号。 */ () => {
      hook.result.current.toggleKeyword(99);
      hook.result.current.toggleDeliveryTemplate(99);
    });
    await act(/* applyAction 写入已勾选建议。 */ async () => {
      await hook.result.current.applySelection();
    });
    expect(appendKeywordMock).not.toHaveBeenCalled();
    expect(createTemplateMock).not.toHaveBeenCalled();
    expect(hook.result.current.outcomes).toEqual([]);
    expect(hook.result.current.writing).toBe(false);
    hook.unmount();
  });

  test('四类建议同时勾选时按关键词、默认回复、发货模板、店铺规则顺序写入并逐条记录结果', /* 当前回调验证写入顺序与逐条结果展示。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    act(/* selectAction 勾选全部四类建议并确认两项覆盖。 */ () => {
      hook.result.current.toggleKeyword(0);
      hook.result.current.toggleDefaultReply();
      hook.result.current.toggleDeliveryTemplate(1);
      hook.result.current.toggleShopRules();
      hook.result.current.setDefaultReplyConfirmation(true);
      hook.result.current.setShopRulesConfirmation(true);
    });
    await act(/* applyAction 写入已勾选建议。 */ async () => {
      await hook.result.current.applySelection();
    });
    expect(appendKeywordMock).toHaveBeenCalledTimes(1);
    expect(saveDefaultReplyMock).toHaveBeenCalledTimes(1);
    expect(createTemplateMock).toHaveBeenCalledTimes(1);
    expect(createTemplateMock.mock.calls[0][0]).toEqual({ name: '备用发货', messages: ['备用一'] });
    expect(saveShopRulesMock).toHaveBeenCalledTimes(1);
    expect(saveShopRulesMock.mock.calls[0][1]).toBe('新的店铺规则');
    expect(hook.result.current.outcomes.map(/* outcome 是单条写入结果。 */ outcome => outcome.kind)).toEqual(['keyword', 'default_reply', 'delivery_template', 'shop_rules']);
    expect(hook.result.current.outcomes.every(/* outcome 是单条写入结果。 */ outcome => outcome.succeeded)).toBe(true);
    expect(hook.result.current.writing).toBe(false);
    hook.unmount();
  });

  test('单条写入失败不影响其它条目继续写入', /* 当前回调验证一次失败不会让已得结果整体丢失。 */ async () => {
    appendKeywordMock.mockRejectedValueOnce(new ApiError(500, upstreamPayload));
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    act(/* selectAction 勾选两条关键词。 */ () => {
      hook.result.current.toggleKeyword(0);
      hook.result.current.toggleKeyword(1);
    });
    await act(/* applyAction 写入已勾选建议。 */ async () => {
      await hook.result.current.applySelection();
    });
    expect(appendKeywordMock).toHaveBeenCalledTimes(2);
    expect(hook.result.current.outcomes[0].succeeded).toBe(false);
    expect(hook.result.current.outcomes[0].message).toBe('服务内部处理失败，请稍后重试。');
    expect(hook.result.current.outcomes[0].message).not.toContain('upstream-secret-detail-do-not-show');
    expect(hook.result.current.outcomes[1].succeeded).toBe(true);
    hook.unmount();
  });

  test('写入期间重复点击不会发出第二轮写入', /* 当前回调验证写入会修改真实配置，重复点击必须被拦下。 */ async () => {
    // [pending, resolvePending] 是第一条关键词追加留下的挂起响应及其完成回调。
    const [pending, resolvePending] = pendingResponse<void>();
    appendKeywordMock.mockReturnValueOnce(pending);
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    act(/* selectAction 勾选一条关键词。 */ () => {
      hook.result.current.toggleKeyword(0);
    });
    // firstApply 是第一轮写入，它尚未落地。
    const firstApply = hook.result.current.applySelection();
    await waitFor(/* writingAssertion 等待在飞标记生效。 */ () => expect(hook.result.current.writing).toBe(true));
    await act(/* secondApplyAction 在第一轮写入未完成时再次点击。 */ async () => {
      await hook.result.current.applySelection();
    });
    expect(appendKeywordMock).toHaveBeenCalledTimes(1);
    await act(/* settleAction 让第一轮写入落地。 */ async () => {
      resolvePending();
      await firstApply.catch(/* pendingError 是被取消的写入失败。 */ () => undefined);
    });
    expect(hook.result.current.writing).toBe(false);
    expect(hook.result.current.outcomes).toHaveLength(1);
    hook.unmount();
  });

  test('写入期间切换账号会让本轮写入结果整体作废', /* 当前回调验证旧账号的写入结果不会显示在新账号界面。 */ async () => {
    // [pending, resolvePending] 是第一条关键词追加留下的挂起响应及其完成回调。
    const [pending, resolvePending] = pendingResponse<void>();
    appendKeywordMock.mockReturnValueOnce(pending);
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    act(/* selectAction 勾选一条关键词。 */ () => {
      hook.result.current.toggleKeyword(0);
    });
    // pendingApply 是尚未完成的第一轮写入。
    const pendingApply = hook.result.current.applySelection();
    act(/* switchAction 在写入未完成时切换账号。 */ () => {
      hook.result.current.changeAccountId('cookie-2');
    });
    await act(/* settleAction 让旧账号的写入落地。 */ async () => {
      resolvePending();
      await pendingApply.catch(/* pendingError 是被代次保护丢弃的写入失败。 */ () => undefined);
    });
    expect(hook.result.current.accountId).toBe('cookie-2');
    expect(hook.result.current.outcomes).toEqual([]);
    expect(hook.result.current.draft).toBeNull();
    expect(hook.result.current.writing).toBe(false);
    hook.unmount();
  });

  test('清除结果会清空上一次写入的逐条结果', /* 当前回调验证使用者可以手动收起结果区。 */ async () => {
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    await act(/* draftAction 发起一次草拟。 */ async () => {
      await hook.result.current.createDraft();
    });
    act(/* selectAction 勾选一条关键词。 */ () => {
      hook.result.current.toggleKeyword(0);
    });
    await act(/* applyAction 写入已勾选建议。 */ async () => {
      await hook.result.current.applySelection();
    });
    expect(hook.result.current.outcomes).toHaveLength(1);
    act(/* clearAction 清除写入结果。 */ () => {
      hook.result.current.clearOutcomes();
    });
    expect(hook.result.current.outcomes).toEqual([]);
    hook.unmount();
  });

  test('卸载时取消在途草拟请求', /* 当前回调验证卸载保护。 */ async () => {
    // [pending, resolvePending] 是本次草拟留下的挂起响应及其完成回调。
    const [pending, resolvePending] = pendingResponse<ReadinessDraftResult>();
    createDraftMock.mockReturnValueOnce(pending);
    // hook 保存草拟域 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建草拟域 Hook 测试实例。 */ () => useReadinessDrafts());
    act(/* inputAction 写入账号与主营品类。 */ () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeCategory('数码配件');
    });
    // pendingDraft 是尚未完成的草拟。
    const pendingDraft = hook.result.current.createDraft();
    // options 是本次草拟收到的控制参数。
    const options = createDraftMock.mock.calls[0][2];
    hook.unmount();
    expect(options?.signal?.aborted).toBe(true);
    await act(/* settleAction 让卸载后的草拟响应落地。 */ async () => {
      resolvePending(draftResult);
      await pendingDraft.catch(/* pendingError 是被卸载保护丢弃的草拟失败。 */ () => undefined);
    });
    expect(createDraftMock).toHaveBeenCalledTimes(1);
  });
});
