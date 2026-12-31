// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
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
  AdvancedModelsSnapshot,
  BOCPDResult,
  BriefWindowMetrics,
  DailyBriefMetrics,
  DailyBriefResult,
  DailyBriefRun,
  DailyBriefSettings,
} from './dailyBriefTypes';
import { AdvancedModelsPanel } from './components/AdvancedModelsPanel';
import { DailyBriefPanel } from './components/DailyBriefPanel';

vi.mock('./dailyBriefApi', /* Mock API 模块并运行真实 Hooks，覆盖 Panel 与用户操作集成。 */ () => ({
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

// baseSettings 是默认启用且每日 09:00 推送的服务端设置样本。
const baseSettings: DailyBriefSettings = { enabled: true, time: '09:00' };

// baseWindow 是字段完整的窗口经营指标，金额均为元字符串。
const baseWindow: BriefWindowMetrics = {
  saleCount: 2, gross: '200.00', platformFee: '10.00', expectedReturnLoss: '4.00', estimatedNet: '186.00',
  windowReturnCount: 0, windowReturnLoss: '0.00', actualNet: '190.00', returnedSaleCount: 0, unknownCostSales: 0,
  resaleCalls: 1, resaleFailedCalls: 0, resaleTotalTokens: 100, accountCalls: 0, accountFailedCalls: 0, accountTotalTokens: 0,
};

// baseMetrics 是预览和发送结果共用的完整结构化指标。
const baseMetrics: DailyBriefMetrics = {
  windowStart: 1767110400, windowEnd: 1767196800, sevenDayStart: 1766592000, sevenDayEnd: 1767196800,
  runDate: '2026-12-31', statDate: '2026-12-30', yesterday: baseWindow, last7Days: baseWindow,
  floorIntentAvailable: false, floorIntentNote: '意向计数仅供参考', taggedConversationCount: 2,
  pressureEnabled: true, pressureThresholdDays: 10, pressureCount: 0, pressureItems: [],
  reconcilePendingCount: 0, reconcileItems: [], automationNeedsReviewCount: 0, automationDeadLetterCount: 0,
  denoiseDegradedBatches7d: 0,
  accounts: {
    accountTotal: 1, accountEnabled: 1, accountDisabled: 0, accountOnline: 1,
    accountAuthExpired: 0, accountRuntimeOther: 0, runtimeAvailable: true, runtimeNote: '',
  },
  aiBudgetNote: '本次 AI 预算账本仅作只读展示',
};

/** makeRun 构造带指定标题的完整简报运行记录，时间字段均为 Unix 秒。 */
const makeRun = (/* title 是用于定位运行记录或结果卡片的用户可见标题。 */ title: string): DailyBriefRun => ({
  id: 1, runKey: `run:${title}`, runDate: '2026-12-31', triggerSource: 'manual', status: 'succeeded',
  windowStart: 1767110400, windowEnd: 1767196800, textSource: 'rule', title, body: `${title}正文`, aiNote: '',
  channelCount: 1, notified: true, errorKind: '', attemptCount: 1,
  startedAt: 1767196800, finishedAt: 1767196802, createdAt: 1767196800, updatedAt: 1767196802,
});

/** makeResult 构造完整预览或发送结果，可用 runOverrides 覆盖当前场景关注的运行字段。 */
const makeResult = (
  /* title 是用于定位结果卡片的用户可见标题。 */ title: string,
  /* runOverrides 是当前用例需要区分的正文、来源或通知受理字段。 */ runOverrides: Partial<DailyBriefRun> = {},
): DailyBriefResult => ({
  run: { ...makeRun(title), ...runOverrides },
  metrics: baseMetrics,
});

// readySnapshot 是达到 30 单门槛且三个模型均有一条明细的完整只读快照。
const readySnapshot: AdvancedModelsSnapshot = {
  unreturnedSales: 35, requiredSales: 30, gateReached: true, truncated: false, warnings: ['结果仅供人工观察'],
  jamesStein: {
    status: 'ready', reason: '样本可用', shrinkWeightBps: 6500, priorMeanConcessionBps: 260,
    items: [{
      category: '手机', sampleCount: 20, totalSales: 24, rawConcessionBps: 320, shrunkConcessionBps: 280,
      returnRateBps: 1250, medianDaysToSell: 9, sellProb30dBps: 6800, medianReached: true,
    }],
  },
  mvt: {
    status: 'ready', reason: '样本可用', shopDailyReturnBps: 180, avgHoldSeconds: 432000,
    turnoverSampleCount: 35, profitSampleCount: 35, switchCost: '20.00',
    items: [{
      purchaseId: 42, pressureDays: 18, km7dSellProbBps: 2100, title: '二手手机', category: '手机',
      clearPrice: '3900.00', clearProceeds: '3800.00', expectedNet: '4000.00', expectedHold7dProfit: '100.00',
      liquidateReinvest7dGain: '130.00', marginalAdvantage: '30.00', action: 'liquidate', reason: '边际收益为正',
    }],
  },
  kelly: {
    status: 'ready', reason: '样本可用', hardCapConfigured: true, hardCap: '5000.00',
    items: [{
      category: '手机', status: 'ready', sampleCount: 15, meanReturnBps: 1200, volatilityBps: 800,
      fractionKellyBps: 1500, hardCap: '5000.00', suggestedCap: '1200.00', reason: '仅作建议观察',
    }],
  },
};

// gateLockedSnapshot 故意保留 ready 模型值，以验证未达门槛时面板仍强制显示 locked。
const gateLockedSnapshot: AdvancedModelsSnapshot = {
  ...readySnapshot,
  unreturnedSales: 12,
  gateReached: false,
};

// baseBocpd 是双指标达标的完整 BOCPD 只读观察结果。
const baseBocpd: BOCPDResult = {
  keyword: '保温杯', minDropBps: 1500, totalBatches: 18, observedBatches: 18, windowBatchLimit: 60,
  requiredBatches: 15, status: 'alert', changeProbBps: 7650, referenceMedian: '100.00', latestMedian: '82.00',
  dropBps: 1800, alert: true, reason: '变点概率与跌幅双达标',
};

beforeEach(() => /* 重置全部 API 替身并提供最小成功响应，禁止测试访问真实网络。 */ {
  vi.resetAllMocks();
  getSettingsMock.mockResolvedValue(baseSettings);
  putSettingsMock.mockResolvedValue(baseSettings);
  listRunsMock.mockResolvedValue([]);
  previewMock.mockResolvedValue(makeResult('默认预览'));
  sendMock.mockResolvedValue(makeResult('默认发送'));
  getSnapshotMock.mockResolvedValue(gateLockedSnapshot);
  getBocpdMock.mockResolvedValue(baseBocpd);
});

afterEach(() => /* 每个用例后卸载面板并清理 jsdom 容器。 */ {
  cleanup();
});

describe('DailyBriefPanel', /* 验证固定口径、无危险按钮以及真实 Hook 驱动的预览和发送展示。 */ () => {
  test('展示固定快照、AI 预算与通知口径，空历史有明确提示且无危险操作按钮', /* 静态说明必须在任何服务端结果之外稳定展示。 */ async () => {
    render(<DailyBriefPanel />);
    await waitFor(() => /* 等待初始设置和历史请求完成并启用保存按钮。 */ {
      expect((screen.getByRole('button', { name: '保存设置' }) as HTMLButtonElement).disabled).toBe(false);
    });
    expect(screen.getByRole('heading', { name: '每日经营简报' })).not.toBeNull();
    expect(screen.getByText(/压货、对账与自动化待办均为生成时本地快照/)).not.toBeNull();
    expect(screen.getByText(/非触底高意向买家清单/)).not.toBeNull();
    expect(screen.getByText(/AI 预算请求前拒绝与软拦截未单独落库/)).not.toBeNull();
    expect(screen.getByText(/转卖 AI 预算熔断按用户设置生效/)).not.toBeNull();
    expect(screen.getByText(/不代表外部渠道实际送达/)).not.toBeNull();
    expect(screen.getByText('暂无简报运行记录')).not.toBeNull();
    expect(screen.queryByRole('button', { name: /一键改价|清空样本|压价/ })).toBeNull();
    expect(previewMock).not.toHaveBeenCalled();
    expect(sendMock).not.toHaveBeenCalled();
  });

  test('点击预览简报传递 AI 选项并展示返回标题、正文与说明', /* 使用真实 Hook 验证按钮到结果卡片的完整链路。 */ async () => {
    previewMock.mockResolvedValueOnce(makeResult('AI 预览标题', {
      body: 'AI 预览正文', textSource: 'ai', aiNote: 'AI 合规说明',
    }));
    render(<DailyBriefPanel />);
    await waitFor(() => /* 等待初始加载完成后再操作用户控件。 */ {
      expect((screen.getByRole('button', { name: '保存设置' }) as HTMLButtonElement).disabled).toBe(false);
    });
    fireEvent.click(screen.getByLabelText('预览时使用 AI 点评'));
    fireEvent.click(screen.getByRole('button', { name: '预览简报' }));
    expect(await screen.findByText('AI 预览标题')).not.toBeNull();
    expect(screen.getByText('AI 预览正文')).not.toBeNull();
    expect(screen.getByText('AI 点评')).not.toBeNull();
    expect(screen.getByText('AI 合规说明')).not.toBeNull();
    expect(screen.getByText('本次 AI 预算账本仅作只读展示')).not.toBeNull();
    expect(previewMock).toHaveBeenCalledWith(true, { signal: expect.any(AbortSignal) });
    expect(sendMock).not.toHaveBeenCalled();
  });

  test('立即发送展示最近发送结果并呈现刷新后的运行历史', /* 发送正文、受理渠道和历史记录均来自 API 样本。 */ async () => {
    listRunsMock.mockResolvedValueOnce([]).mockResolvedValueOnce([makeRun('发送后历史')]);
    sendMock.mockResolvedValueOnce(makeResult('发送结果标题', { body: '发送结果正文', channelCount: 2 }));
    render(<DailyBriefPanel />);
    expect(await screen.findByText('暂无简报运行记录')).not.toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '立即发送' }));
    expect(await screen.findByText('最近发送：发送结果标题')).not.toBeNull();
    expect(screen.getByText('发送结果正文')).not.toBeNull();
    expect(screen.getByText(/队列受理 2 个渠道/)).not.toBeNull();
    expect(await screen.findByText('2026-12-31 · 发送后历史')).not.toBeNull();
    expect(screen.getByText(/触发来源：manual · 正文来源：rule · 队列受理渠道：1 个/)).not.toBeNull();
    expect(listRunsMock).toHaveBeenCalledTimes(2);
  });
});

describe('AdvancedModelsPanel', /* 验证只读声明、门槛锁定、三模型金额比率与手动 BOCPD 展示。 */ () => {
  test('未达 30 单时展示进度、三模型锁定和全部只读口径且无危险按钮', /* 初始绝不自动触发 BOCPD 查询。 */ async () => {
    render(<AdvancedModelsPanel />);
    expect(await screen.findByText(/未退货成交 12 \/ 30 笔/)).not.toBeNull();
    expect(screen.getByText(/满 30 笔未退货成交后解锁，当前三模型保持锁定/)).not.toBeNull();
    expect(screen.getAllByText(/状态：locked/)).toHaveLength(3);
    expect(screen.getByText(/不修改过滤或让价阶梯、不改价、不下架、不清空行情样本/)).not.toBeNull();
    expect(screen.getByText(/分数凯利上限 25%，仅作建议观察，不改动硬上限设置/)).not.toBeNull();
    expect(screen.getByText(/至少积累 15 批去噪行情快照才进入变点判断/)).not.toBeNull();
    expect(screen.getByText(/系统绝不自动清空样本/)).not.toBeNull();
    expect(screen.queryByRole('button', { name: /一键改价|清空样本|压价/ })).toBeNull();
    expect(getBocpdMock).not.toHaveBeenCalled();
  });

  test('达门槛后展示三模型明细，点击查询变点展示百分比和元字符串', /* 运行真实 Hook 验证表单到 BOCPD 结果区块。 */ async () => {
    getSnapshotMock.mockResolvedValueOnce(readySnapshot);
    render(<AdvancedModelsPanel />);
    expect(await screen.findByText(/未退货成交 35 \/ 30 笔/)).not.toBeNull();
    expect(screen.getByText(/30 日售出概率 68.00%/)).not.toBeNull();
    expect(screen.getByText(/切换摩擦成本 20.00 元/)).not.toBeNull();
    expect(screen.getByText(/7 日售出概率 21.00%/)).not.toBeNull();
    expect(screen.getByText(/出清净回款 3800.00 元/)).not.toBeNull();
    expect(screen.getByText(/分数凯利 15.00%/)).not.toBeNull();
    expect(screen.getByText(/建议仓位上限 1200.00 元 · 当前硬上限 5000.00 元/)).not.toBeNull();
    expect((screen.getByLabelText(/跌幅门限/) as HTMLInputElement).value).toBe('1500');
    fireEvent.change(screen.getByLabelText('行情关键词'), { target: { value: '保温杯' } });
    fireEvent.click(screen.getByRole('button', { name: '查询变点' }));
    expect(await screen.findByText(/当前跌幅 18.00% · 变点概率 76.50% · 门限 15.00%/)).not.toBeNull();
    expect(screen.getByText('参考中位数 100.00 元 · 最新中位数 82.00 元')).not.toBeNull();
    expect(screen.getByText('变点概率与跌幅双达标')).not.toBeNull();
    expect(getBocpdMock).toHaveBeenCalledWith('保温杯', 1500, { signal: expect.any(AbortSignal) });
  });
});
