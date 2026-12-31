import { beforeEach, describe, expect, test, vi } from 'vitest';

// 三个 HTTP 方法替身只拦截 contractClient，runContractRequest 保留真实取消与 ApiError 链路。
const { getMock, postMock, putMock } = vi.hoisted(/* 创建本批 API 测试共用的 GET、POST、PUT 替身。 */ () => ({
  getMock: vi.fn(), postMock: vi.fn(), putMock: vi.fn(),
}));

import type * as ContractClientModule from '../../../../shared/api-contract/client';

vi.mock('../api', /* 复用真实契约执行器并以方法替身验证每个 operation 的调用参数。 */ async (importOriginal /* importOriginal 是 Vitest 提供的原始模块加载函数。 */) => {
  // clientModule 提供真实 runContractRequest，不在本测试重复实现请求错误处理。
  const clientModule = await importOriginal<typeof ContractClientModule>();
  return {
    contractClient: { GET: getMock, PUT: putMock, POST: postMock },
    runContractRequest: clientModule.runContractRequest,
  };
});

import {
  getAdvancedModelsSnapshot,
  getBocpdObservation,
  getDailyBriefSettings,
  listDailyBriefRuns,
  previewDailyBrief,
  putDailyBriefSettings,
  sendDailyBrief,
} from './dailyBriefApi';
import type {
  ResaleAdvancedModelsSnapshotResponseTransport,
  ResaleBOCPDResponseTransport,
  ResaleBriefAccountHealthResponseTransport,
  ResaleBriefPressureItemResponseTransport,
  ResaleBriefReconcileItemResponseTransport,
  ResaleBriefWindowMetricsResponseTransport,
  ResaleDailyBriefMetricsResponseTransport,
  ResaleDailyBriefResultResponseTransport,
  ResaleDailyBriefRunResponseTransport,
  ResaleDailyBriefSettingsResponseTransport,
} from '../api';

/** okResult 把响应数据包装为 openapi-fetch 成功结果，并保留可用于状态判断的 Response。 */
const okResult = (data: unknown) => ({ data, response: new Response(JSON.stringify(data), { status: 200 }) });

// settingsTransport 是服务端每日简报开关与东八区推送时间样本。
const settingsTransport: ResaleDailyBriefSettingsResponseTransport = { enabled: true, time: '09:30' };

// windowTransport 是字段完整的半开窗口经营与 AI 用量指标，金额均为元字符串。
const windowTransport: ResaleBriefWindowMetricsResponseTransport = {
  sale_count: 3, gross: '300.00', platform_fee: '15.00', expected_return_loss: '10.00', estimated_net: '275.00',
  window_return_count: 1, window_return_loss: '20.00', actual_net: '265.00', returned_sale_count: 1, unknown_cost_sales: 0,
  resale_calls: 2, resale_failed_calls: 1, resale_total_tokens: 300, account_calls: 4, account_failed_calls: 1, account_total_tokens: 500,
};

// pressureTransport 是一条压货快照明细，用于验证全部金额与天数字段映射。
const pressureTransport: ResaleBriefPressureItemResponseTransport = {
  purchase_id: 42, pressure_days: 15, threshold_days: 10, over_days: 5, title: '保温杯',
  expected_price: '150.00', floor_price: '100.00', suggested_price: '130.00', actual_drop: '20.00', reason: '压货超过阈值',
};

// reconcileTransport 是一条对账待办快照，updated_at 使用 Unix 秒。
const reconcileTransport: ResaleBriefReconcileItemResponseTransport = {
  id: 8, case_type: 'refund_mismatch', order_id: 'order-8', amount: '20.00', reason: '退款金额不一致', updated_at: 1767148800,
};

// accountsTransport 是不含任何凭证的账号数量与运行时状态快照。
const accountsTransport: ResaleBriefAccountHealthResponseTransport = {
  account_total: 3, account_enabled: 2, account_disabled: 1, account_online: 1,
  account_auth_expired: 1, account_runtime_other: 0, runtime_available: true, runtime_note: '',
};

// metricsTransport 是包含两个时间窗口、压货、对账、账号健康和固定口径的完整指标样本。
const metricsTransport: ResaleDailyBriefMetricsResponseTransport = {
  window_start: 1767110400, window_end: 1767196800, seven_day_start: 1766592000, seven_day_end: 1767196800,
  run_date: '2026-12-31', stat_date: '2026-12-30', yesterday: windowTransport,
  last_7_days: { ...windowTransport, sale_count: 20, gross: '2000.00' },
  floor_intent_available: false, floor_intent_note: '意向计数仅供参考', tagged_conversation_count: 4,
  pressure_enabled: true, pressure_threshold_days: 10, pressure_count: 1, pressure_items: [pressureTransport],
  reconcile_pending_count: 1, reconcile_items: [reconcileTransport], automation_needs_review_count: 2,
  automation_dead_letter_count: 1, denoise_degraded_batches_7d: 3, accounts: accountsTransport,
  ai_budget_note: 'AI 预算请求前拒绝与软拦截未单独落库',
};

// runTransport 是字段完整的简报运行记录，时间字段均为 Unix 秒。
const runTransport: ResaleDailyBriefRunResponseTransport = {
  id: 7, run_key: 'daily:2026-12-31', run_date: '2026-12-31', trigger_source: 'scheduled', status: 'succeeded',
  window_start: 1767110400, window_end: 1767196800, text_source: 'ai', title: '每日简报', body: '昨日成交 3 单',
  ai_note: 'AI 已生成', channel_count: 2, notified: true, error_kind: '', attempt_count: 1,
  started_at: 1767196800, finished_at: 1767196802, created_at: 1767196800, updated_at: 1767196802,
};

// resultTransport 是预览或发送响应，保留 OpenAPI 的 run 与 metrics 两层嵌套。
const resultTransport: ResaleDailyBriefResultResponseTransport = {
  run: {
    ...runTransport, id: 0, run_key: 'preview', trigger_source: 'preview', status: 'preview', text_source: 'rule',
    ai_note: '', channel_count: 0, notified: false, attempt_count: 0,
  },
  metrics: metricsTransport,
};

// snapshotTransport 是三个进阶模型的完整只读快照，包含全部易错 snake_case 字段。
const snapshotTransport: ResaleAdvancedModelsSnapshotResponseTransport = {
  unreturned_sales: 35, required_sales: 30, gate_reached: true, truncated: false, warnings: ['只读观察'],
  james_stein: {
    status: 'ready', reason: '', shrink_weight_bps: 6500, prior_mean_concession_bps: 260,
    items: [{
      category: '手机', sample_count: 20, total_sales: 24, raw_concession_bps: 320, shrunk_concession_bps: 280,
      return_rate_bps: 1250, median_days_to_sell: 9, sell_prob_30d_bps: 6800, median_reached: true,
    }],
  },
  mvt: {
    status: 'ready', reason: '', shop_daily_return_bps: 180, avg_hold_seconds: 432000,
    turnover_sample_count: 35, profit_sample_count: 35, switch_cost: '20.00',
    items: [{
      purchase_id: 42, pressure_days: 18, km_7d_sell_prob_bps: 2100, title: '手机', category: '手机',
      clear_price: '3900.00', clear_proceeds: '3800.00', expected_net: '4000.00', expected_hold_7d_profit: '100.00',
      liquidate_reinvest_7d_gain: '130.00', marginal_advantage: '30.00', action: 'liquidate', reason: '边际收益为正',
    }],
  },
  kelly: {
    status: 'ready', reason: '', hard_cap_configured: true, hard_cap: '5000.00',
    items: [{
      category: '手机', status: 'ready', sample_count: 15, mean_return_bps: 1200, volatility_bps: 800,
      fraction_kelly_bps: 1500, hard_cap: '5000.00', suggested_cap: '1200.00', reason: '仅作建议观察',
    }],
  },
};

// bocpdTransport 是变点观察完整响应，参考与最新中位数均为元字符串。
const bocpdTransport: ResaleBOCPDResponseTransport = {
  keyword: '手机', min_drop_bps: 1500, total_batches: 18, observed_batches: 18, window_batch_limit: 60,
  required_batches: 15, status: 'alert', change_prob_bps: 7600, reference_median: '4000.00', latest_median: '3280.00',
  drop_bps: 1800, alert: true, reason: '变点概率与跌幅双达标',
};

beforeEach(() => /* 每个用例前清空 HTTP 替身调用与实现。 */ {
  vi.resetAllMocks();
});

describe('dailyBrief API 适配器', /* 验证七个 operation 的传输参数、显式字段映射与运行时数组防御。 */ () => {
  test('读取设置走 GET 并透传取消信号', /* 断言设置路径、signal 与 camelCase 返回值。 */ async () => {
    getMock.mockResolvedValueOnce(okResult(settingsTransport));
    // controller 是调用方持有的外部取消控制器。
    const controller = new AbortController();
    // result 是适配后的每日简报设置。
    const result = await getDailyBriefSettings({ signal: controller.signal });
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/daily-brief/settings', { signal: expect.any(AbortSignal) });
    expect(result).toEqual({ enabled: true, time: '09:30' });
  });

  test('保存设置走 PUT 并仅提交 enabled 与 time', /* 断言请求体不使用额外 UI 字段。 */ async () => {
    putMock.mockResolvedValueOnce(okResult({ enabled: false, time: '08:45' }));
    // controller 是保存设置请求的调用方取消控制器。
    const controller = new AbortController();
    // result 是服务端确认后的设置。
    const result = await putDailyBriefSettings({ enabled: false, time: '08:45' }, { signal: controller.signal });
    expect(putMock).toHaveBeenCalledWith('/api/v1/resale/daily-brief/settings', {
      body: { enabled: false, time: '08:45' }, signal: expect.any(AbortSignal),
    });
    expect(result).toEqual({ enabled: false, time: '08:45' });
  });

  test('运行记录缺省 limit 时不带 query，并完整映射时间与来源字段', /* 断言裸数组和全部运行字段转换。 */ async () => {
    getMock.mockResolvedValueOnce(okResult([runTransport]));
    // controller 是历史读取请求的调用方取消控制器。
    const controller = new AbortController();
    // result 是 camelCase 运行历史。
    const result = await listDailyBriefRuns(undefined, { signal: controller.signal });
    // requestOptions 是实际传给 contractClient.GET 的配置。
    const requestOptions = getMock.mock.calls[0][1] as Record<string, unknown>;
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/daily-brief/runs', { signal: expect.any(AbortSignal) });
    expect('params' in requestOptions).toBe(false);
    expect(result).toEqual([{
      id: 7, runKey: 'daily:2026-12-31', runDate: '2026-12-31', triggerSource: 'scheduled', status: 'succeeded',
      windowStart: 1767110400, windowEnd: 1767196800, textSource: 'ai', title: '每日简报', body: '昨日成交 3 单',
      aiNote: 'AI 已生成', channelCount: 2, notified: true, errorKind: '', attemptCount: 1,
      startedAt: 1767196800, finishedAt: 1767196802, createdAt: 1767196800, updatedAt: 1767196802,
    }]);
  });

  test('运行记录显式 limit 传入 query，null 裸数组防御为空数组', /* 断言 limit=15 与异常 null 响应不泄漏到 UI。 */ async () => {
    getMock.mockResolvedValueOnce(okResult(null));
    // result 是后端异常 null 响应经防御后的空历史。
    const result = await listDailyBriefRuns(15);
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/daily-brief/runs', {
      params: { query: { limit: 15 } }, signal: expect.any(AbortSignal),
    });
    expect(result).toEqual([]);
  });

  test('预览分别提交 use_ai true 与 false，并保留 run/metrics 嵌套映射', /* 验证预览请求体、嵌套指标与特殊数字字段。 */ async () => {
    postMock.mockResolvedValue(okResult(resultTransport));
    // aiResult 是启用 AI 点评的预览结果。
    const aiResult = await previewDailyBrief(true);
    // ruleResult 是关闭 AI 点评的预览结果。
    const ruleResult = await previewDailyBrief(false);
    expect(postMock).toHaveBeenNthCalledWith(1, '/api/v1/resale/daily-brief/preview', {
      body: { use_ai: true }, signal: expect.any(AbortSignal),
    });
    expect(postMock).toHaveBeenNthCalledWith(2, '/api/v1/resale/daily-brief/preview', {
      body: { use_ai: false }, signal: expect.any(AbortSignal),
    });
    expect(aiResult.run).toMatchObject({ id: 0, runKey: 'preview', triggerSource: 'preview', status: 'preview', textSource: 'rule' });
    expect(aiResult.metrics).toMatchObject({
      last7Days: { saleCount: 20, gross: '2000.00' }, denoiseDegradedBatches7d: 3,
      pressureItems: [{ purchaseId: 42, expectedPrice: '150.00' }],
      reconcileItems: [{ id: 8, orderId: 'order-8', updatedAt: 1767148800 }],
      accounts: { accountTotal: 3, runtimeAvailable: true },
    });
    expect(ruleResult.metrics.yesterday).toMatchObject({ estimatedNet: '275.00', resaleFailedCalls: 1 });
  });

  test('预览响应中的 null 压货与对账数组防御为空数组', /* 验证嵌套数组防御而不只验证顶层数组。 */ async () => {
    postMock.mockResolvedValueOnce(okResult({
      ...resultTransport,
      metrics: { ...metricsTransport, pressure_items: null, reconcile_items: null },
    }));
    // result 是包含异常 null 数组的预览响应。
    const result = await previewDailyBrief(false);
    expect(result.metrics.pressureItems).toEqual([]);
    expect(result.metrics.reconcileItems).toEqual([]);
  });

  test('手动发送固定提交空对象并返回发送结果', /* 断言 send 不夹带预览或其他写操作参数。 */ async () => {
    postMock.mockResolvedValueOnce(okResult(resultTransport));
    // controller 是手动发送请求的调用方取消控制器。
    const controller = new AbortController();
    // result 是手动发送返回的运行与指标。
    const result = await sendDailyBrief({ signal: controller.signal });
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/daily-brief/send', { body: {}, signal: expect.any(AbortSignal) });
    expect(result.run.runKey).toBe('preview');
    expect(result.metrics.aiBudgetNote).toContain('未单独落库');
  });

  test('进阶快照精确映射 sell_prob、km、switches 与凯利上下限字段', /* 验证三个模型的全部关键字段和嵌套数组。 */ async () => {
    getMock.mockResolvedValueOnce(okResult(snapshotTransport));
    // controller 是进阶模型快照请求的调用方取消控制器。
    const controller = new AbortController();
    // result 是 camelCase 进阶模型快照。
    const result = await getAdvancedModelsSnapshot({ signal: controller.signal });
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/advanced-models/snapshot', { signal: expect.any(AbortSignal) });
    expect(result).toMatchObject({
      unreturnedSales: 35, requiredSales: 30, gateReached: true, truncated: false, warnings: ['只读观察'],
      jamesStein: {
        status: 'ready', shrinkWeightBps: 6500, priorMeanConcessionBps: 260,
        items: [{
          category: '手机', sampleCount: 20, totalSales: 24, rawConcessionBps: 320, shrunkConcessionBps: 280,
          returnRateBps: 1250, medianDaysToSell: 9, sellProb30dBps: 6800, medianReached: true,
        }],
      },
      mvt: {
        status: 'ready', shopDailyReturnBps: 180, avgHoldSeconds: 432000, turnoverSampleCount: 35,
        profitSampleCount: 35, switchCost: '20.00',
        items: [{
          purchaseId: 42, pressureDays: 18, km7dSellProbBps: 2100, clearPrice: '3900.00', clearProceeds: '3800.00',
          expectedNet: '4000.00', expectedHold7dProfit: '100.00', liquidateReinvest7dGain: '130.00',
          marginalAdvantage: '30.00', action: 'liquidate', reason: '边际收益为正',
        }],
      },
      kelly: {
        status: 'ready', hardCapConfigured: true, hardCap: '5000.00',
        items: [{
          category: '手机', status: 'ready', sampleCount: 15, meanReturnBps: 1200, volatilityBps: 800,
          fractionKellyBps: 1500, hardCap: '5000.00', suggestedCap: '1200.00', reason: '仅作建议观察',
        }],
      },
    });
  });

  test('进阶快照中的 null warnings 与三个 items 均防御为空数组', /* 验证每个服务端数组字段独立防御。 */ async () => {
    getMock.mockResolvedValueOnce(okResult({
      ...snapshotTransport,
      warnings: null,
      james_stein: { ...snapshotTransport.james_stein, items: null },
      mvt: { ...snapshotTransport.mvt, items: null },
      kelly: { ...snapshotTransport.kelly, items: null },
    }));
    // result 是全部数组异常为 null 的快照响应。
    const result = await getAdvancedModelsSnapshot();
    expect(result.warnings).toEqual([]);
    expect(result.jamesStein.items).toEqual([]);
    expect(result.mvt.items).toEqual([]);
    expect(result.kelly.items).toEqual([]);
  });

  test('未知模型状态保守回退，不向 UI 暴露未识别枚举', /* 验证状态收敛与 MVT 未知动作空串兜底。 */ async () => {
    getMock.mockResolvedValueOnce(okResult({
      ...snapshotTransport,
      james_stein: { ...snapshotTransport.james_stein, status: 'future-js' },
      mvt: {
        ...snapshotTransport.mvt, status: 'future-mvt',
        items: [{ ...snapshotTransport.mvt.items[0], action: 'future-action' }],
      },
      kelly: {
        ...snapshotTransport.kelly, status: 'future-kelly',
        items: [{ ...snapshotTransport.kelly.items[0], status: 'future-category' }],
      },
    }));
    // result 是包含未来枚举值的快照响应。
    const result = await getAdvancedModelsSnapshot();
    expect(result.jamesStein.status).toBe('locked');
    expect(result.mvt.status).toBe('locked');
    expect(result.mvt.items[0].action).toBe('');
    expect(result.kelly.status).toBe('locked');
    expect(result.kelly.items[0].status).toBe('insufficient_category_samples');
  });

  test('BOCPD 查询使用 snake_case query 并精确映射中位数与跌幅字段', /* 验证 keyword、min_drop_bps、reference/latest 与 alert。 */ async () => {
    getMock.mockResolvedValueOnce(okResult(bocpdTransport));
    // controller 是 BOCPD 查询的调用方取消控制器。
    const controller = new AbortController();
    // result 是 camelCase 变点观察结果。
    const result = await getBocpdObservation('手机', 1500, { signal: controller.signal });
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/advanced-models/bocpd', {
      params: { query: { keyword: '手机', min_drop_bps: 1500 } }, signal: expect.any(AbortSignal),
    });
    expect(result).toEqual({
      keyword: '手机', minDropBps: 1500, totalBatches: 18, observedBatches: 18, windowBatchLimit: 60,
      requiredBatches: 15, status: 'alert', changeProbBps: 7600, referenceMedian: '4000.00', latestMedian: '3280.00',
      dropBps: 1800, alert: true, reason: '变点概率与跌幅双达标',
    });
  });

  test('未知运行状态、触发来源与 BOCPD 状态采用保守兜底', /* 验证运行记录与变点状态的非成功兜底分支。 */ async () => {
    getMock.mockResolvedValueOnce(okResult([{ ...runTransport, status: 'future-run', trigger_source: 'future-trigger', text_source: 'future-text' }]));
    // runs 是包含未知枚举的运行历史响应。
    const runs = await listDailyBriefRuns();
    expect(runs[0]).toMatchObject({ status: 'failed', triggerSource: 'manual', textSource: 'rule' });
    getMock.mockResolvedValueOnce(okResult({ ...bocpdTransport, status: 'future-bocpd' }));
    // result 是包含未知状态的 BOCPD 响应。
    const result = await getBocpdObservation('手机', 1500);
    expect(result.status).toBe('insufficient_batches');
  });
});
