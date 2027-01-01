// @vitest-environment jsdom
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import { fetchBuyerAssistant, updateBuyerAssistant } from './api';
import type { BuyerAssistantSettings } from './models';
import { useBuyerAssistant } from './useBuyerAssistant';

vi.mock('./api', /* apiModuleFactory 保留草稿转换函数，只替换两个网络请求。 */ async () => {
  // actual 是未替换的 adapter 模块，包含默认草稿与服务端回填逻辑。
  const actual = await vi.importActual<typeof import('./api')>('./api');
  return { ...actual, fetchBuyerAssistant: vi.fn(), updateBuyerAssistant: vi.fn() };
});

// fetchBuyerAssistantMock 控制每次读取的完成顺序并记录 AbortSignal。
const fetchBuyerAssistantMock = vi.mocked(fetchBuyerAssistant);
// updateBuyerAssistantMock 控制动作提交结果并记录草稿与动作。
const updateBuyerAssistantMock = vi.mocked(updateBuyerAssistant);

/** 构造当前用例需要的采购助手 UI 快照，所有账号、会话与商品标识均为虚构值。 */
const buyerAssistantSettings = (
  /** overrides 是当前测试场景需要覆盖的服务端快照字段。 */
  overrides: Partial<BuyerAssistantSettings> = {},
): BuyerAssistantSettings => ({
  configured: true,
  status: 'active',
  pauseReason: '',
  goalPrompt: '确认商品细节',
  focusPoints: '维修记录',
  budgetCents: 1234,
  allowInquiry: true,
  allowOffer: false,
  maxRounds: 8,
  usedRounds: 2,
  minIntervalMs: 5000,
  expiresAtUnix: 0,
  quotedPriceCents: 9900,
  confirmedFacts: ['配件齐全'],
  summary: '等待卖家回复',
  lastReplyAtMs: 1500,
  generation: 1,
  ...overrides,
});

/** deferred 创建由测试显式完成的 Promise，用于模拟忽略取消信号的迟到响应。 */
const deferred = <T,>(): {
  /** promise 是交给被测 Hook 等待的可控请求。 */
  promise: Promise<T>;
  /** resolve 以指定快照完成请求。 */
  resolve: (value: T) => void;
} => {
  // resolvePromise 捕获 Promise 构造器提供的完成函数。
  let resolvePromise!: (value: T) => void;
  // promise 是测试稍后手动完成的异步结果。
  const promise = new Promise<T>(/* resolve 是 Promise 原生完成函数。 */ resolve => { resolvePromise = resolve; });
  return { promise, resolve: resolvePromise };
};

/** ChatProps 是会话切换用例需要重渲染的最小属性。 */
interface ChatProps {
  /** chatId 是当前渲染的虚构会话标识。 */
  chatId: string;
}

describe('useBuyerAssistant', /* 当前测试组覆盖读取、上下文隔离、保存、失败与取消。 */ () => {
  afterEach(/* 当前收尾卸载仍未主动卸载的 Hook 并触发其请求取消 cleanup。 */ () => cleanup());

  beforeEach(/* 当前回调恢复成功读取与保存的默认响应。 */ () => {
    vi.clearAllMocks();
    fetchBuyerAssistantMock.mockResolvedValue(buyerAssistantSettings());
    updateBuyerAssistantMock.mockResolvedValue(buyerAssistantSettings());
  });

  test('加载成功分别更新服务端快照、草稿和 configured', /* 当前回调验证元与秒单位回填以及加载状态收口。 */ async () => {
    // hook 是固定账号会话的采购助手状态。
    const hook = renderHook(/* 当前工厂创建启用状态的采购助手 Hook。 */ () => useBuyerAssistant('acc-1', 'chat-1', true));
    await waitFor(/* loadedAssertion 等待服务端快照进入 Hook。 */ () => expect(hook.result.current.settings?.goalPrompt).toBe('确认商品细节'));
    expect(hook.result.current.configured).toBe(true);
    expect(hook.result.current.draft).toMatchObject({
      goalPrompt: '确认商品细节',
      focusPoints: '维修记录',
      budgetYuan: '12.34',
      minIntervalSeconds: 5,
      ttlHours: 24,
      resetProgress: false,
    });
    expect(hook.result.current.loading).toBe(false);
    expect(hook.result.current.error).toBeNull();
  });

  test('加载失败只写入 error，不产生未处理异常', /* 当前回调验证服务端快照保持空值。 */ async () => {
    fetchBuyerAssistantMock.mockRejectedValue(new Error('读取受限'));
    // hook 是读取失败场景的采购助手状态。
    const hook = renderHook(/* 当前工厂创建将读取失败的 Hook。 */ () => useBuyerAssistant('acc-1', 'chat-1', true));
    await waitFor(/* errorAssertion 等待可读错误提示。 */ () => expect(hook.result.current.error).toBe('读取受限'));
    expect(hook.result.current.settings).toBeNull();
    expect(hook.result.current.loading).toBe(false);
    expect(hook.result.current.configured).toBe(false);
  });

  test('切换会话取消旧读取、立即清空草稿并拒绝迟到旧响应', /* 当前回调让旧请求在新会话加载完成后才 resolve。 */ async () => {
    // staleRequest 是旧会话重新加载时尚未完成的慢请求。
    const staleRequest = deferred<BuyerAssistantSettings>();
    fetchBuyerAssistantMock
      .mockResolvedValueOnce(buyerAssistantSettings({ goalPrompt: '旧会话服务端目标' }))
      .mockReturnValueOnce(staleRequest.promise)
      .mockResolvedValueOnce(buyerAssistantSettings({ goalPrompt: '新会话目标', summary: '新会话摘要' }));
    // hook 是可以在两个虚构会话之间切换的采购助手状态。
    const hook = renderHook(
      /* props 提供当前会话标识。 */ (props: ChatProps) => useBuyerAssistant('acc-1', props.chatId, true),
      { initialProps: { chatId: 'chat-1' } },
    );
    await waitFor(/* oldLoadedAssertion 等待旧会话初次加载完成。 */ () => expect(hook.result.current.draft.goalPrompt).toBe('旧会话服务端目标'));
    act(/* editAction 写入尚未保存的旧会话本地草稿。 */ () => hook.result.current.updateDraft({ goalPrompt: '未保存旧草稿' }));
    act(/* reloadAction 启动旧会话的慢速重新读取。 */ () => hook.result.current.reload());
    await waitFor(/* staleStartedAssertion 确认旧会话慢请求已经发出。 */ () => expect(fetchBuyerAssistantMock).toHaveBeenCalledTimes(2));
    // staleSignal 是切会话时必须被中止的旧读取信号。
    const staleSignal = fetchBuyerAssistantMock.mock.calls[1]?.[2];
    act(/* switchAction 在旧读取未完成时切换到新会话。 */ () => hook.rerender({ chatId: 'chat-2' }));
    expect(staleSignal?.aborted).toBe(true);
    expect(hook.result.current.settings).toBeNull();
    expect(hook.result.current.draft.goalPrompt).toBe('');
    await waitFor(/* newLoadedAssertion 等待新会话数据完成加载。 */ () => expect(hook.result.current.settings?.goalPrompt).toBe('新会话目标'));
    await act(/* resolveStaleAction 让旧读取在新读取之后完成。 */ async () => {
      staleRequest.resolve(buyerAssistantSettings({ goalPrompt: '迟到旧响应' }));
      await staleRequest.promise;
    });
    expect(hook.result.current.settings?.goalPrompt).toBe('新会话目标');
    expect(hook.result.current.draft.goalPrompt).toBe('新会话目标');
  });

  test('保存成功用服务端规范值回填并复位 resetProgress', /* 当前回调验证 save 请求携带当前草稿且 saving 正确释放。 */ async () => {
    updateBuyerAssistantMock.mockResolvedValue(buyerAssistantSettings({ goalPrompt: '服务端规范目标', budgetCents: 8800, generation: 2 }));
    // hook 是保存成功场景的采购助手状态。
    const hook = renderHook(/* 当前工厂创建可保存的采购助手 Hook。 */ () => useBuyerAssistant('acc-1', 'chat-1', true));
    await waitFor(/* loadedAssertion 等待初次读取结束。 */ () => expect(hook.result.current.loading).toBe(false));
    act(/* editAction 设置本地目标、88 元预算和重置进度标记。 */ () => hook.result.current.updateDraft({ goalPrompt: '本地目标', budgetYuan: '88', resetProgress: true }));
    // succeeded 记录 submit 对调用方返回的成功布尔值。
    let succeeded = false;
    await act(/* saveAction 执行保存并等待服务端规范快照回填。 */ async () => { succeeded = await hook.result.current.submit('save'); });
    expect(succeeded).toBe(true);
    expect(updateBuyerAssistantMock).toHaveBeenCalledWith({
      accountId: 'acc-1',
      chatId: 'chat-1',
      action: 'save',
      draft: expect.objectContaining({ goalPrompt: '本地目标', budgetYuan: '88', resetProgress: true }),
    }, expect.any(AbortSignal));
    expect(hook.result.current.settings?.generation).toBe(2);
    expect(hook.result.current.draft).toMatchObject({ goalPrompt: '服务端规范目标', budgetYuan: '88', resetProgress: false });
    expect(hook.result.current.saving).toBe(false);
    expect(hook.result.current.error).toBeNull();
  });

  test('暂停失败设置 error 并返回 false', /* 当前回调验证失败不会清除既有服务端快照。 */ async () => {
    updateBuyerAssistantMock.mockRejectedValue(new Error('暂停失败'));
    // hook 是暂停失败场景的采购助手状态。
    const hook = renderHook(/* 当前工厂创建将暂停失败的 Hook。 */ () => useBuyerAssistant('acc-1', 'chat-1', true));
    await waitFor(/* loadedAssertion 等待可暂停的服务端快照。 */ () => expect(hook.result.current.settings?.status).toBe('active'));
    // succeeded 记录暂停动作必须返回的失败值。
    let succeeded = true;
    await act(/* pauseAction 执行暂停并等待失败被 Hook 捕获。 */ async () => { succeeded = await hook.result.current.submit('pause'); });
    expect(succeeded).toBe(false);
    expect(hook.result.current.error).toBe('暂停失败');
    expect(hook.result.current.settings?.status).toBe('active');
    expect(hook.result.current.saving).toBe(false);
  });

  test('savingRef 同步阻止重入，第二次动作立即返回 false', /* 当前回调验证 React 尚未重渲染时也只发出一次 PUT。 */ async () => {
    // updateRequest 控制第一个保存动作的完成时机。
    const updateRequest = deferred<BuyerAssistantSettings>();
    updateBuyerAssistantMock.mockReturnValue(updateRequest.promise);
    // hook 是动作重入测试的采购助手状态。
    const hook = renderHook(/* 当前工厂创建可提交动作的 Hook。 */ () => useBuyerAssistant('acc-1', 'chat-1', true));
    await waitFor(/* loadedAssertion 等待初次读取结束。 */ () => expect(hook.result.current.loading).toBe(false));
    // firstSubmit 记录首个被允许发出的保存动作结果。
    let firstSubmit!: Promise<boolean>;
    // secondSubmit 记录 savingRef 阻止的重入暂停动作结果。
    let secondSubmit!: Promise<boolean>;
    act(/* submitTwiceAction 在同一个同步事件中连续提交两个动作。 */ () => {
      firstSubmit = hook.result.current.submit('save');
      secondSubmit = hook.result.current.submit('pause');
    });
    expect(updateBuyerAssistantMock).toHaveBeenCalledTimes(1);
    await act(/* finishAction 完成唯一允许发出的请求。 */ async () => {
      updateRequest.resolve(buyerAssistantSettings({ generation: 2 }));
      expect(await firstSubmit).toBe(true);
      expect(await secondSubmit).toBe(false);
    });
  });

  test('卸载会取消在途读取，随后完成也不会更新已卸载状态', /* 当前回调验证 AbortSignal 并主动完成旧 Promise 避免悬挂。 */ async () => {
    // request 是组件卸载后才完成的读取。
    const request = deferred<BuyerAssistantSettings>();
    fetchBuyerAssistantMock.mockReturnValue(request.promise);
    // hook 是将在读取期间卸载的采购助手状态。
    const hook = renderHook(/* 当前工厂创建在途读取的 Hook。 */ () => useBuyerAssistant('acc-1', 'chat-1', true));
    await waitFor(/* requestAssertion 确认读取已经发出。 */ () => expect(fetchBuyerAssistantMock).toHaveBeenCalledTimes(1));
    // signal 是卸载时必须取消的读取信号。
    const signal = fetchBuyerAssistantMock.mock.calls[0]?.[2];
    hook.unmount();
    expect(signal?.aborted).toBe(true);
    await act(/* resolveAfterUnmountAction 在卸载后完成旧读取。 */ async () => {
      request.resolve(buyerAssistantSettings({ goalPrompt: '卸载后的迟到响应' }));
      await request.promise;
    });
  });

  test('disabled 上下文不读取也不允许提交', /* 当前回调覆盖 enabled=false 的请求门控。 */ async () => {
    // hook 是未启用采购助手的本地默认状态。
    const hook = renderHook(/* 当前工厂创建 disabled Hook。 */ () => useBuyerAssistant('acc-1', 'chat-1', false));
    expect(fetchBuyerAssistantMock).not.toHaveBeenCalled();
    expect(hook.result.current.loading).toBe(false);
    expect(hook.result.current.settings).toBeNull();
    expect(await hook.result.current.submit('save')).toBe(false);
    expect(updateBuyerAssistantMock).not.toHaveBeenCalled();
  });
});
