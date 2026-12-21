// @vitest-environment jsdom
import { act,renderHook,waitFor } from '@testing-library/react';
import { beforeEach,describe,expect,test,vi } from 'vitest';
import type { AIUsageReport } from './models';
import { getAIUsage } from './api';
import { useAIUsage } from './useAIUsage';

vi.mock('./api', /* usageApiMockFactory 提供用量 Hook 的确定性 API 替身。 */ () => ({
  getAIUsage: /* getAIUsageStub 是用量查询请求的可控替身。 */ vi.fn(),
}));

// getUsageMock 是用量查询请求的可控替身。
const getUsageMock = vi.mocked(getAIUsage);

// buildReport 构造一份指定日期窗口和调用次数的用量报告夹具。
const buildReport = (startDate: string, calls: number): AIUsageReport => ({
  items: [{ date: startDate, provider: 'openai', model: 'gpt', task_type: 'text', calls, failed_calls: 0, prompt_tokens: 100, completion_tokens: 50, total_tokens: 150, duration_ms: 20, cost: { prompt_micros: 200, completion_micros: 400, total_micros: 600 } }],
  totals: { calls, failed_calls: 0, prompt_tokens: 100, completion_tokens: 50, total_tokens: 150, duration_ms: 20 },
  total_cost: { prompt_micros: 200, completion_micros: 400, total_micros: 600 },
  start_date: startDate,
  end_date: startDate,
});

// deferred 创建一个可由测试手动决定成功或失败时机的 Promise。
const deferred = <T,>() => {
  // resolve、reject 是手动控制 Promise 结局的处理函数。
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  // promise 是被测请求等待的 Promise。
  const promise = new Promise<T>(/* executor 把 Promise 的结局交给测试手动控制。 */ (res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
};

describe('useAIUsage', /* 当前回调验证用量查询的成功、失败、取消和晚到响应隔离。 */ () => {
  beforeEach(/* 当前回调重置用量 API 替身。 */ () => {
    vi.clearAllMocks();
  });

  test('挂载时以默认窗口加载用量', /* 当前回调验证默认窗口查询并写入报告。 */ async () => {
    getUsageMock.mockResolvedValue(buildReport('2026-12-15', 3));
    // hook 是用量 Hook 的渲染结果。
    const hook = renderHook(() => useAIUsage());
    await waitFor(
      // reportAssertion 等待默认窗口报告写入状态。
      /* reportAssertion 轮询直到报告写入。 */ () => expect(hook.result.current.report?.totals.calls).toBe(3),
    );
    expect(getUsageMock).toHaveBeenCalledWith('', '', expect.anything());
    expect(hook.result.current.loading).toBe(false);
    expect(hook.result.current.error).toBe('');
  });

  test('失败时清空报告并暴露可读错误', /* 当前回调验证失败路径。 */ async () => {
    getUsageMock.mockRejectedValue(new Error('AI 用量日期范围无效'));
    // hook 是用量 Hook 的渲染结果。
    const hook = renderHook(() => useAIUsage());
    await waitFor(
      // errorAssertion 等待错误写入状态。
      /* errorAssertion 轮询直到错误写入。 */ () => expect(hook.result.current.error).toBe('AI 用量日期范围无效'),
    );
    expect(hook.result.current.report).toBeNull();
    expect(hook.result.current.loading).toBe(false);
  });

  test('切换日期范围会取消旧请求并丢弃晚到的旧响应', /* 当前回调验证代次隔离。 */ async () => {
    // first 是第一次查询的未决 Promise。
    const first = deferred<AIUsageReport>();
    // second 是第二次查询的未决 Promise。
    const second = deferred<AIUsageReport>();
    getUsageMock.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    // hook 是用量 Hook 的渲染结果。
    const hook = renderHook(() => useAIUsage());
    // firstSignal 是第一次查询的取消信号。
    const firstSignal = getUsageMock.mock.calls[0][2]?.signal;
    act(/* triggerRangeSwitch 在 React 批处理中触发日期范围切换。 */ () => {
      hook.result.current.reload('2026-12-01', '2026-12-07');
    });
    expect(firstSignal?.aborted).toBe(true);
    await act(/* settleSecondRequest 在 React 批处理中完成第二次查询。 */ async () => {
      second.resolve(buildReport('2026-12-01', 7));
      await Promise.resolve();
    });
    expect(hook.result.current.report?.start_date).toBe('2026-12-01');
    await act(/* settleStaleFirstRequest 在 React 批处理中让晚到的第一次查询完成。 */ async () => {
      first.resolve(buildReport('2026-12-15', 3));
      await Promise.resolve();
    });
    expect(hook.result.current.report?.start_date).toBe('2026-12-01');
    expect(hook.result.current.report?.totals.calls).toBe(7);
  });

  test('卸载时取消在途请求', /* 当前回调验证卸载清理。 */ async () => {
    // pending 是永不完成的查询 Promise。
    const pending = deferred<AIUsageReport>();
    getUsageMock.mockReturnValueOnce(pending.promise);
    // hook 是用量 Hook 的渲染结果。
    const hook = renderHook(() => useAIUsage());
    // signal 是挂载时查询的取消信号。
    const signal = getUsageMock.mock.calls[0][2]?.signal;
    hook.unmount();
    expect(signal?.aborted).toBe(true);
  });
});
