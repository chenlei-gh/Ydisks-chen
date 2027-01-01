// @vitest-environment jsdom
import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, test, vi } from 'vitest';

// { getMock, postMock } 是契约客户端 GET 与 POST 方法的共享测试替身。
const { getMock, postMock } = vi.hoisted(/* createContractMocks 创建契约客户端请求方法替身。 */ () => ({
  getMock: vi.fn(),
  postMock: vi.fn(),
}));

// ContractMockResult 是测试契约请求回调返回的最小结果结构。
interface ContractMockResult {
  /** data 是解码后的成功响应载荷。 */
  data?: unknown;
}

vi.mock('../../../shared/api-contract/client', /* contractClientMockFactory 提供恢复与核对 API 适配器测试所需的契约替身。 */ () => ({
  contractClient: { GET: getMock, POST: postMock },
  runContractRequest: /* runContractRequestMock 执行传入的契约请求回调并直接返回 data。 */ async (
    /* execute 是 feature adapter 构造的请求动作。 */ execute: (signal: AbortSignal) => Promise<ContractMockResult>,
  ) => (await execute(new AbortController().signal)).data,
}));

import { contractClient } from '../../../shared/api-contract/client';
import {
  fetchRecoveryLedger,
  fetchRecoveryOverview,
  resolveRecoveryLedgerEntry,
  triggerAccountRecovery,
} from './api';
import { useRecoveryPanel } from './recoveryHooks';
import {
  buildRecoverySummaryMetrics,
  canResolveRecoveryEntry,
  formatRecoveryTriggerMessage,
  formatRecoveryUnixMillis,
  formatRecoveryUnixSeconds,
  normalizeRecoveryTriggerStatus,
  recoverySourceLabel,
  recoveryStatusBadgeClass,
  recoveryStatusLabel,
} from './recoveryModels';
import type { RecoveryLedgerSummary } from './recoveryTypes';

// recoveryGetMock 是带类型推断的 GET 替身引用。
const recoveryGetMock = vi.mocked(contractClient.GET);
// recoveryPostMock 是带类型推断的 POST 替身引用。
const recoveryPostMock = vi.mocked(contractClient.POST);

// DeferredPromise 描述测试中可手动resolve的延迟 Promise 控制句柄。
interface DeferredPromise<T> {
  /** promise 是返回给被测代码的异步对象。 */
  promise: Promise<T>;
  /** resolve 用于在指定时机完成该 Promise。 */
  resolve: (/* value 是待兑现的返回值。 */ value: T) => void;
}

/** createDeferred 创建一个可手动控制完成顺序的 Promise。 */
const createDeferred = <T,>(): DeferredPromise<T> => {
  // resolveFn 保存延迟兑现回调。
  let resolveFn!: (/* value 是待兑现的返回值。 */ value: T) => void;
  // promise 是暴露给外部等待的异步对象。
  const promise = new Promise<T>(/* executor 提取 resolveFn。 */ resolve => {
    resolveFn = resolve;
  });
  return { promise, resolve: resolveFn };
};

/** flushAsync 在测试中推进已解决的微任务与 React 状态更新。 */
const flushAsync = async (): Promise<void> => {
  await act(/* flushCallback 刷新当前微任务队列。 */ async () => {
    await Promise.resolve();
  });
};

// sampleOverviewDto 是服务端恢复概览接口的示例传输 DTO（不含任何真实账号或凭据）。
const sampleOverviewDto = {
  accounts: [
    {
      account_id: 'acc-demo-1',
      remark: '演示账号一',
      last_ws_healthy_at_unix: 1700000000,
      last_message_reconciled_at_unix: 1700000060,
      last_order_reconciled_at_unix: 1700000120,
      last_recovery_at_unix: 1700000180,
      last_recovery_status: 'completed',
      last_recovery_reason: 'ok',
      last_message_cursor: 42,
      last_order_cursor: 'ord-cursor-9',
      updated_at_unix: 1700000180,
      needs_review_count: 2,
      failed_count: 1,
    },
  ],
  summary: {
    pending: 1,
    processing: 2,
    sending: 0,
    sent: 10,
    skipped: 3,
    superseded: 1,
    failed: 1,
    uncertain: 1,
    needs_review: 2,
    total: 21,
  },
  scheduler_enabled: true,
};

// sampleLedgerEntryDto 是服务端回复账本接口的示例传输 DTO。
const sampleLedgerEntryDto = {
  id: 101,
  account_id: 'acc-demo-1',
  chat_id: 'chat-demo-1',
  message_key: 'msg-key-1',
  item_id: 'item-demo-1',
  sender_id: 'buyer-demo-1',
  message_sent_at_ms: 1700000100000,
  source: 'backfill',
  status: 'needs_review',
  batch_key: 'batch-1',
  attempt_count: 3,
  error_kind: 'send_uncertain',
  created_at_unix: 1700000100,
  updated_at_unix: 1700000180,
};

describe('recoveryModels', /* recoveryModels 测试纯函数格式化与判定规则。 */ () => {
  test('状态、来源标签与徽章样式覆盖常见状态及兜底分支', /* 验证状态标签、来源映射与配色。 */ () => {
    expect(recoveryStatusLabel('')).toBe('暂无');
    expect(recoveryStatusLabel('needs_review')).toBe('需人工核对');
    expect(recoveryStatusLabel('custom_status')).toBe('custom_status');
    expect(recoverySourceLabel('')).toBe('未知');
    expect(recoverySourceLabel('backfill')).toBe('重连补拉');
    expect(recoverySourceLabel('other_src')).toBe('other_src');
    expect(recoveryStatusBadgeClass('needs_review')).toContain('amber');
    expect(recoveryStatusBadgeClass('failed')).toContain('red');
    expect(recoveryStatusBadgeClass('sent')).toContain('emerald');
    expect(recoveryStatusBadgeClass('pending')).toContain('sky');
    expect(recoveryStatusBadgeClass('skipped')).toContain('slate');
  });

  test('时间戳格式化与终态判定行为正确', /* 验证非法时间回退以及终态禁止核对。 */ () => {
    expect(formatRecoveryUnixSeconds(0)).toBe('暂无');
    expect(formatRecoveryUnixSeconds(-1)).toBe('暂无');
    expect(formatRecoveryUnixSeconds(1700000000)).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/);
    expect(formatRecoveryUnixMillis(0)).toBe('暂无');
    expect(formatRecoveryUnixMillis(1700000000000)).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/);
    expect(canResolveRecoveryEntry({ status: 'needs_review' })).toBe(true);
    expect(canResolveRecoveryEntry({ status: 'failed' })).toBe(true);
    expect(canResolveRecoveryEntry({ status: 'sent' })).toBe(false);
    expect(canResolveRecoveryEntry({ status: 'skipped' })).toBe(false);
    expect(canResolveRecoveryEntry({ status: 'superseded' })).toBe(false);
  });

  test('汇总卡片与触发反馈文案映射准确', /* 验证汇总卡合并计数及调度状态提示。 */ () => {
    // summary 是用于验证指标卡合并逻辑的汇总样例。
    const summary: RecoveryLedgerSummary = {
      pending: 1,
      processing: 2,
      sending: 3,
      sent: 4,
      skipped: 5,
      superseded: 6,
      failed: 7,
      uncertain: 8,
      needsReview: 9,
      total: 45,
    };
    // metrics 是纯函数生成的顶部指标卡列表。
    const metrics = buildRecoverySummaryMetrics(summary);
    expect(metrics.find(/* item 是待查找的等待处理指标卡。 */ item => item.key === 'pending')?.value).toBe(6);
    expect(metrics.find(/* item 是待查找的需核对指标卡。 */ item => item.key === 'needs_review')?.value).toBe(9);
    expect(normalizeRecoveryTriggerStatus('COOLDOWN')).toBe('cooldown');
    expect(normalizeRecoveryTriggerStatus('unknown')).toBe('disabled');
    expect(formatRecoveryTriggerMessage({ accountId: 'a1', status: 'scheduled', retryAfterSeconds: 0 })).toContain('已为账号 a1 排队');
    expect(formatRecoveryTriggerMessage({ accountId: 'a1', status: 'running', retryAfterSeconds: 0 })).toContain('正在执行');
    expect(formatRecoveryTriggerMessage({ accountId: 'a1', status: 'cooldown', retryAfterSeconds: 15 })).toContain('15 秒');
    expect(formatRecoveryTriggerMessage({ accountId: 'a1', status: 'disabled', retryAfterSeconds: 0 })).toContain('未启用');
  });
});

describe('recoveryApi', /* recoveryApi 测试 4 个恢复契约接口的参数与 DTO 映射。 */ () => {
  beforeEach(/* 每个用例前清理契约替身调用历史。 */ () => {
    vi.clearAllMocks();
  });

  test('fetchRecoveryOverview 与 fetchRecoveryLedger 正确透传参数并转换模型', /* 验证 GET 接口参数与返回模型归一化。 */ async () => {
    recoveryGetMock
      .mockResolvedValueOnce({ data: sampleOverviewDto } as never)
      .mockResolvedValueOnce({ data: { entries: [sampleLedgerEntryDto] } } as never);

    // overview 是转换后的概览模型。
    const overview = await fetchRecoveryOverview('  acc-demo-1  ');
    expect(overview.schedulerEnabled).toBe(true);
    expect(overview.accounts[0].accountId).toBe('acc-demo-1');
    expect(overview.accounts[0].needsReviewCount).toBe(2);
    expect(overview.summary.needsReview).toBe(2);
    expect(recoveryGetMock).toHaveBeenNthCalledWith(1, '/api/v1/recovery/overview', expect.objectContaining({
      params: { query: { account_id: 'acc-demo-1' } },
    }));

    // entries 是转换后的账本条目列表。
    const entries = await fetchRecoveryLedger({ accountId: '   ', status: 'attention', limit: 30 });
    expect(entries).toHaveLength(1);
    expect(entries[0].id).toBe(101);
    expect(entries[0].messageKey).toBe('msg-key-1');
    expect(recoveryGetMock).toHaveBeenNthCalledWith(2, '/api/v1/recovery/ledger', expect.objectContaining({
      params: { query: { account_id: undefined, status: 'attention', limit: 30 } },
    }));
  });

  test('resolveRecoveryLedgerEntry 与 triggerAccountRecovery 正确调用 POST 契约', /* 验证人工核对与手动扫描接口。 */ async () => {
    recoveryPostMock
      .mockResolvedValueOnce({ data: { entry: { ...sampleLedgerEntryDto, status: 'sent', error_kind: 'manual_sent' } } } as never)
      .mockResolvedValueOnce({ data: { account_id: 'acc-demo-1', status: 'cooldown', retry_after_seconds: 25 } } as never);

    // updated 是人工核对后返回的记录。
    const updated = await resolveRecoveryLedgerEntry(101, 'mark_sent');
    expect(updated.status).toBe('sent');
    expect(updated.errorKind).toBe('manual_sent');
    expect(recoveryPostMock).toHaveBeenNthCalledWith(1, '/api/v1/recovery/ledger/{entry_id}/resolve', expect.objectContaining({
      params: { path: { entry_id: 101 } },
      body: { action: 'mark_sent' },
    }));

    // triggerResult 是手动扫描返回结果。
    const triggerResult = await triggerAccountRecovery('acc-demo-1');
    expect(triggerResult).toEqual({ accountId: 'acc-demo-1', status: 'cooldown', retryAfterSeconds: 25 });
    expect(recoveryPostMock).toHaveBeenNthCalledWith(2, '/api/v1/recovery/accounts/{account_id}/trigger', expect.objectContaining({
      params: { path: { account_id: 'acc-demo-1' } },
    }));
  });
});

describe('useRecoveryPanel', /* useRecoveryPanel 测试并行加载、并发过期响应保护与手动操作刷新。 */ () => {
  beforeEach(/* 每个 Hook 用例前重置所有替身实现与调用记录。 */ () => {
    vi.resetAllMocks();
  });

  test('未激活时不发起任何请求', /* 验证页签未切换到恢复与核对时保持静默。 */ async () => {
    renderHook(/* renderInactive 渲染未激活态的 Hook。 */ () => useRecoveryPanel({ enabled: false }));
    await flushAsync();
    expect(recoveryGetMock).not.toHaveBeenCalled();
    expect(recoveryPostMock).not.toHaveBeenCalled();
  });

  test('并发切换筛选时丢弃过期响应，避免旧数据覆盖新结果', /* 验证快速切换状态筛选时的代次守卫。 */ async () => {
    // firstOverview 是首次筛选的延迟概览响应。
    const firstOverview = createDeferred<{ /** data 是延迟返回的概览 DTO。 */ data: typeof sampleOverviewDto }>();
    // firstLedger 是首次筛选的延迟账本响应。
    const firstLedger = createDeferred<{ /** data 是延迟返回的账本 DTO。 */ data: { /** entries 是账本条目。 */ entries: typeof sampleLedgerEntryDto[] } }>();
    // secondOverview 是第二次筛选的概览响应。
    const secondOverview = createDeferred<{ /** data 是新筛选返回的概览 DTO。 */ data: typeof sampleOverviewDto }>();
    // secondLedger 是第二次筛选的账本响应。
    const secondLedger = createDeferred<{ /** data 是新筛选返回的账本 DTO。 */ data: { /** entries 是新筛选账本条目。 */ entries: typeof sampleLedgerEntryDto[] } }>();

    recoveryGetMock
      .mockReturnValueOnce(firstOverview.promise as never)
      .mockReturnValueOnce(firstLedger.promise as never)
      .mockReturnValueOnce(secondOverview.promise as never)
      .mockReturnValueOnce(secondLedger.promise as never);

    // hookResult 指向被测 Hook 的返回句柄。
    const { result } = renderHook(/* renderActive 渲染激活态的 Hook。 */ () => useRecoveryPanel({ enabled: true }));

    act(/* switchFilter 快速切换状态筛选触发第二批请求。 */ () => {
      result.current.setStatusFilter('failed');
    });

    await act(/* resolveSecond 先完成第二批新请求。 */ async () => {
      secondOverview.resolve({ data: { ...sampleOverviewDto, summary: { ...sampleOverviewDto.summary, failed: 9 } } });
      secondLedger.resolve({ data: { entries: [{ ...sampleLedgerEntryDto, id: 202, status: 'failed' }] } });
      await Promise.resolve();
    });
    await flushAsync();

    expect(result.current.entries[0]?.id).toBe(202);
    expect(result.current.summary.failed).toBe(9);

    await act(/* resolveFirst 再返回已经过期的第一批请求。 */ async () => {
      firstOverview.resolve({ data: { ...sampleOverviewDto, summary: { ...sampleOverviewDto.summary, failed: 1 } } });
      firstLedger.resolve({ data: { entries: [{ ...sampleLedgerEntryDto, id: 101, status: 'needs_review' }] } });
      await Promise.resolve();
    });
    await flushAsync();

    expect(result.current.entries[0]?.id).toBe(202);
    expect(result.current.summary.failed).toBe(9);
  });

  test('触发扫描与人工核对成功后显示提示并刷新数据，失败时展示错误', /* 验证 triggerScan 与 resolveEntry 的成功和失败分支。 */ async () => {
    recoveryGetMock.mockImplementation(/* defaultGetImpl 对 GET 请求返回示例概览与账本。 */ async (url: string) => {
      if (url === '/api/v1/recovery/overview') return { data: sampleOverviewDto } as never;
      return { data: { entries: [sampleLedgerEntryDto] } } as never;
    });
    recoveryPostMock
      .mockResolvedValueOnce({ data: { account_id: 'acc-demo-1', status: 'scheduled', retry_after_seconds: 0 } } as never)
      .mockResolvedValueOnce({ data: { entry: { ...sampleLedgerEntryDto, status: 'skipped' } } } as never)
      .mockRejectedValueOnce(new Error('记录状态已变更'));

    // hookRef 保存被测 Hook 返回值。
    const { result } = renderHook(/* renderPanelHook 挂载恢复面板 Hook。 */ () => useRecoveryPanel({ enabled: true }));
    await flushAsync();
    // initialGetCount 记录初始加载发出的 GET 次数。
    const initialGetCount = recoveryGetMock.mock.calls.length;

    await act(/* runTrigger 触发单账号手动扫描。 */ async () => {
      await result.current.triggerScan('acc-demo-1');
    });
    await flushAsync();
    expect(result.current.notice).toContain('已为账号 acc-demo-1 排队');
    expect(recoveryGetMock.mock.calls.length).toBeGreaterThan(initialGetCount);

    await act(/* runResolve 提交人工核对跳过动作。 */ async () => {
      await result.current.resolveEntry(101, 'mark_skipped');
    });
    await flushAsync();
    expect(result.current.notice).toContain('已跳过该记录');

    await act(/* runFailedResolve 验证人工核对失败错误展示。 */ async () => {
      await result.current.resolveEntry(101, 'allow_retry');
    });
    expect(result.current.error).toBe('记录状态已变更');
  });
});
