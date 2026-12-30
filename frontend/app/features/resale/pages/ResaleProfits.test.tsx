// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { listResalePressures, summarizeResaleProfits } from '../api';
import type {
  ResalePressure,
  ResalePressureAdvice,
  ResaleProfitMonthRow,
  ResaleProfitSummary,
  ResaleProfitTotals,
} from '../types';
import ResaleProfits from './ResaleProfits';

vi.mock('../api', /* resaleProfitsApiMockFactory 只提供毛利看板与压货提醒两个只读接口替身；页面不允许出现任何写接口。 */ () => ({
  listResalePressures: vi.fn(),
  summarizeResaleProfits: vi.fn(),
}));

vi.mock('../staleAdvice/ResaleStaleWorkspace', /* 隔离滞销参谋工作台测试替身，避免本页 ../api 部分 mock 缺导出或触发额外托管列表读取。 */ () => ({
  ResaleStaleWorkspace: (/* ResaleStaleWorkspace 是不渲染 DOM 的测试替身组件，保持毛利与压货页原断言只聚焦本页内容。 */ () => null),
}));

// profitsMock 是毛利看板读取请求的可控替身。
const profitsMock = vi.mocked(summarizeResaleProfits);
// pressuresMock 是压货提醒读取请求的可控替身。
const pressuresMock = vi.mocked(listResalePressures);

// summaryTotals 是总览口径的金额集合；毛利与净利为负，用于验证负号落在货币符号之前。
const summaryTotals: ResaleProfitTotals = {
  saleCount: 3, gross: '-15.00', platformFee: '1.80', returnLoss: '3.60',
  estimatedNet: '-20.40', actualLoss: '15.00', actualNet: '-31.80',
};

// categoryTotals 是「平板电脑」类目的金额集合。
const categoryTotals: ResaleProfitTotals = {
  saleCount: 2, gross: '-9.00', platformFee: '1.20', returnLoss: '2.40',
  estimatedNet: '-12.60', actualLoss: '10.00', actualNet: '-20.20',
};

// unknownCategoryTotals 是未记录类目行的金额集合；类目读不到时该行仍然必须计入毛利。
const unknownCategoryTotals: ResaleProfitTotals = {
  saleCount: 1, gross: '-6.00', platformFee: '0.60', returnLoss: '1.20',
  estimatedNet: '-7.80', actualLoss: '5.00', actualNet: '-11.60',
};

// unknownCostTotals 是买入成本不可读批次的金额集合；成本按 0 计入会让毛利偏高，必须显式提示。
const unknownCostTotals: ResaleProfitTotals = {
  saleCount: 1, gross: '75.00', platformFee: '1.80', returnLoss: '3.60',
  estimatedNet: '69.60', actualLoss: '0.00', actualNet: '73.20',
};

// monthRow 是按成交月份聚合的单行；该口径没有实际损失与实际净利，页面不得凭空补出这两项。
const monthRow: ResaleProfitMonthRow = {
  month: '2023-11', saleCount: 1, gross: '-4.00', platformFee: '0.50', returnLoss: '1.00', estimatedNet: '-5.50',
};

// richSummary 是含类目、批次、月份、截断标记与两条警示的完整看板。
const richSummary: ResaleProfitSummary = {
  totals: summaryTotals,
  byCategory: [
    { category: '平板电脑', totals: categoryTotals },
    { category: '', totals: unknownCategoryTotals },
  ],
  byPurchase: [
    { purchaseId: 7, title: 'iPad Pro 11 256G', category: '平板电脑', costKnown: false, totals: unknownCostTotals },
    { purchaseId: 8, title: '未知批次', category: '', costKnown: true, totals: unknownCategoryTotals },
  ],
  byMonth: [monthRow],
  truncated: true,
  warnings: ['有 1 条成交的买入成本不可读，已按 0 计入。', '明细读取已接近硬上限。'],
};

// zeroTotals 是没有任何未退货成交时的金额集合；六个金额都是零元。
const zeroTotals: ResaleProfitTotals = {
  saleCount: 0, gross: '0.00', platformFee: '0.00', returnLoss: '0.00',
  estimatedNet: '0.00', actualLoss: '0.00', actualNet: '0.00',
};

// emptySummary 是三个聚合切片都为空的看板；截断为 false 且没有警示。
const emptySummary: ResaleProfitSummary = {
  totals: zeroTotals, byCategory: [], byPurchase: [], byMonth: [], truncated: false, warnings: [],
};

// staleTotals 是首屏旧看板的金额集合；六个金额互不相同，便于识别旧响应是否覆盖了最新看板。
const staleTotals: ResaleProfitTotals = {
  saleCount: 1, gross: '-11.00', platformFee: '0.11', returnLoss: '0.12',
  estimatedNet: '-11.13', actualLoss: '0.14', actualNet: '-11.15',
};

// freshTotals 是重新读取得到的最新看板金额集合；与旧看板完全错开，便于识别覆盖方向。
const freshTotals: ResaleProfitTotals = {
  saleCount: 2, gross: '-88.00', platformFee: '0.21', returnLoss: '0.22',
  estimatedNet: '-88.23', actualLoss: '0.24', actualNet: '-88.25',
};

// calibratedAdvice 是预期售价已校准的压货建议；建议价不得跌破冻结底价。
const calibratedAdvice: ResalePressureAdvice = {
  pressureDays: 20, thresholdDays: 7, overDays: 13,
  expectedPrice: '180.00', floorPrice: '145.00', suggestedPrice: '156.60', actualDrop: '23.40',
  reason: '已超出压货阈值。',
};

// uncalibratedAdvice 是预期售价未校准的压货建议；建议价与下探幅度都是 0.00，页面不得当成真实定价。
const uncalibratedAdvice: ResalePressureAdvice = {
  pressureDays: 30, thresholdDays: 7, overDays: 23,
  expectedPrice: '0.00', floorPrice: '145.00', suggestedPrice: '0.00', actualDrop: '0.00',
  reason: '预期售价未校准，无法给出下探建议。',
};

// calibratedPressure 是预期售价已校准的压货提醒。
const calibratedPressure: ResalePressure = {
  purchaseId: 7, title: 'iPad Pro 11 256G', category: '平板电脑',
  listedCookieId: 'cookie-1', listedItemId: 'item-1', listedAt: 1700000000, advice: calibratedAdvice,
};

// uncalibratedPressure 是预期售价未校准的压货提醒。
const uncalibratedPressure: ResalePressure = {
  purchaseId: 8, title: 'AirPods Pro 2', category: '',
  listedCookieId: 'cookie-2', listedItemId: 'item-2', listedAt: 1700000000, advice: uncalibratedAdvice,
};

// stalePressure 是旧压货响应；压货天数与最新响应不同，便于识别旧响应是否覆盖了最新提醒。
const stalePressure: ResalePressure = {
  ...calibratedPressure, purchaseId: 9, title: '旧压货批次', advice: { ...calibratedAdvice, pressureDays: 99 },
};

// freshPressure 是重新读取得到的最新压货响应。
const freshPressure: ResalePressure = {
  ...calibratedPressure, purchaseId: 10, title: '最新压货批次', advice: { ...calibratedAdvice, pressureDays: 21 },
};

/**
 * sectionByHeading 按区块标题文本反查所属 section 根节点。
 * 区块用 section + aria-labelledby 组织，直接按无障碍角色查询在部分实现下不稳定，因此按标题反查。
 */
const sectionByHeading = (name: string): HTMLElement => {
  // heading 是目标区块的标题节点；标题与区块一一对应。
  const heading = screen.getByRole('heading', { name });
  // section 是标题所属的区块根节点；找不到即页面结构回归。
  const section = heading.closest('section');
  if (section === null) throw new Error(`未找到标题「${name}」所属的 section 区块`);
  return section as HTMLElement;
};

describe('ResaleProfits 页面组合行为', /* 当前测试组验证毛利看板与压货提醒的首屏并行读取、带符号金额、聚合口径、截断警示与只读约束。 */ () => {
  beforeEach(/* 当前回调重置两个只读接口替身的默认返回值。 */ () => {
    profitsMock.mockResolvedValue(richSummary);
    pressuresMock.mockResolvedValue([calibratedPressure, uncalibratedPressure]);
  });

  afterEach(/* 当前回调清理页面 DOM 与替身实现，避免用例之间互相污染。 */ () => {
    cleanup();
    vi.restoreAllMocks();
    vi.resetAllMocks();
  });

  test('首屏并行读取毛利看板与压货提醒各一次', /* 当前回调验证挂载不会串行等待也不会重复读取。 */ async () => {
    render(<ResaleProfits />);
    await waitFor(/* profitsAssertion 等待毛利看板首屏请求完成。 */ () => expect(profitsMock).toHaveBeenCalledTimes(1));
    await waitFor(/* pressuresAssertion 等待压货提醒首屏请求完成。 */ () => expect(pressuresMock).toHaveBeenCalledTimes(1));

    expect(profitsMock).toHaveBeenCalledWith({ signal: expect.anything() });
    expect(pressuresMock).toHaveBeenCalledWith({ signal: expect.anything() });
    expect(screen.getByRole('heading', { name: '毛利与压货' })).toBeTruthy();
  });

  test('总览六个金额按带符号展示且负号落在货币符号之前', /* 当前回调验证负毛利不会被读成收益。 */ async () => {
    render(<ResaleProfits />);
    await waitFor(/* totalsAssertion 等待总览金额渲染。 */ () => expect(screen.getByText('3 笔')).toBeTruthy());

    // overview 是总览区块；六个金额都在这一个口径内断言，避免与聚合行混淆。
    const overview = within(sectionByHeading('全部未退货成交'));
    expect(overview.getByText('毛利')).toBeTruthy();
    expect(overview.getByText('-¥15.00')).toBeTruthy();
    expect(overview.getByText('平台服务费')).toBeTruthy();
    expect(overview.getByText('¥1.80')).toBeTruthy();
    expect(overview.getByText('退货损耗（预期）')).toBeTruthy();
    expect(overview.getByText('¥3.60')).toBeTruthy();
    expect(overview.getByText('预估净利')).toBeTruthy();
    expect(overview.getByText('-¥20.40')).toBeTruthy();
    expect(overview.getByText('实际损失')).toBeTruthy();
    expect(overview.getByText('¥15.00')).toBeTruthy();
    expect(overview.getByText('实际净利')).toBeTruthy();
    expect(overview.getByText('-¥31.80')).toBeTruthy();
  });

  test('成本不可读的批次显式提示毛利偏高', /* 当前回调验证成本按 0 计入时使用者不会被虚高毛利误导。 */ async () => {
    render(<ResaleProfits />);
    await waitFor(/* badgeAssertion 等待批次行渲染。 */ () => expect(screen.getByText('成本按 0 计入，毛利偏高')).toBeTruthy());

    // purchaseSection 是按采购批次聚合的区块。
    const purchaseSection = within(sectionByHeading('按采购批次'));
    expect(purchaseSection.getByText('采购单 #7 · iPad Pro 11 256G')).toBeTruthy();
    expect(purchaseSection.getByText('采购单 #8 · 未知批次')).toBeTruthy();
    expect(purchaseSection.getAllByText('成本按 0 计入，毛利偏高')).toHaveLength(1);
  });

  test('类目读不到时显示未记录类目而不是空白标题', /* 当前回调验证类目缺失不会渲染成空标题。 */ async () => {
    render(<ResaleProfits />);
    // 类目文本同时出现在类目区块与批次区块，因此等待与断言都限定在类目区块内。
    await waitFor(/* categoryAssertion 等待类目行渲染。 */ () => expect(within(sectionByHeading('按类目')).getByText('平板电脑')).toBeTruthy());

    // categorySection 是按类目聚合的区块。
    const categorySection = within(sectionByHeading('按类目'));
    expect(categorySection.getByText('平板电脑')).toBeTruthy();
    expect(categorySection.getAllByText('未记录类目')).toHaveLength(1);
    expect(categorySection.getByText('-¥6.00')).toBeTruthy();
  });

  test('月份口径不渲染实际损失与实际净利', /* 当前回调验证月份聚合不会凭空补出该口径不存在的金额。 */ async () => {
    render(<ResaleProfits />);
    await waitFor(/* monthAssertion 等待月份行渲染。 */ () => expect(screen.getByText('2023-11')).toBeTruthy());

    // monthSection 是按成交月份聚合的区块。
    const monthSection = within(sectionByHeading('按成交月份'));
    expect(monthSection.getByText('1 笔')).toBeTruthy();
    expect(monthSection.getByText('-¥4.00')).toBeTruthy();
    expect(monthSection.getByText('¥0.50')).toBeTruthy();
    expect(monthSection.getByText('¥1.00')).toBeTruthy();
    expect(monthSection.getByText('-¥5.50')).toBeTruthy();
    expect(monthSection.getByText('预估净利')).toBeTruthy();
    expect(monthSection.queryByText('实际损失')).toBeNull();
    expect(monthSection.queryByText('实际净利')).toBeNull();
  });

  test('明细被硬上限截断时显式提示看板不完整', /* 当前回调验证截断看板不会被当作全量统计。 */ async () => {
    render(<ResaleProfits />);
    await waitFor(/* truncationAssertion 等待截断警示渲染。 */ () => expect(screen.getByText('明细读取已达硬上限，看板数据不完整，不能当作全量统计。')).toBeTruthy());

    expect(screen.getByText('明细读取已达硬上限，看板数据不完整，不能当作全量统计。').getAttribute('role')).toBe('alert');
  });

  test('服务端警示逐条展示为可访问提示', /* 当前回调验证警示不会被合并成一条或被吞掉。 */ async () => {
    render(<ResaleProfits />);
    await waitFor(/* warningAssertion 等待全部警示渲染。 */ () => expect(screen.getAllByRole('alert')).toHaveLength(3));

    // alerts 是页面上全部可访问提示：一条截断提示加两条服务端警示。
    const alerts = screen.getAllByRole('alert').map(/* alertText 把提示节点转换为文本，便于逐条核对。 */ node => node.textContent ?? '');
    expect(alerts).toContain('有 1 条成交的买入成本不可读，已按 0 计入。');
    expect(alerts).toContain('明细读取已接近硬上限。');
  });

  test('压货卡片按建议文案与建议价渲染，未校准时不给建议价', /* 当前回调验证零值建议价不会被当成真实定价。 */ async () => {
    render(<ResaleProfits />);
    await waitFor(/* pressureAssertion 等待压货卡片渲染。 */ () => expect(screen.getByText('压货 20 天')).toBeTruthy());

    // pressureSection 是压货提醒区块。
    const pressureSection = within(sectionByHeading('压货提醒'));
    expect(pressureSection.getByText('压货 20 天')).toBeTruthy();
    expect(pressureSection.getByText('压货 30 天')).toBeTruthy();
    expect(pressureSection.getByText('¥156.60')).toBeTruthy();
    expect(pressureSection.getByText('无法给出建议价')).toBeTruthy();
    expect(pressureSection.getByText('已压货 20 天，超出阈值 13 天；建议降到 ¥156.60，下调 ¥23.40，不得跌破冻结底价 ¥145.00。')).toBeTruthy();
    expect(pressureSection.getByText('预期售价未校准，无法给出下探建议。（冻结底价 ¥145.00）')).toBeTruthy();
  });

  test('压货提醒只提示不提供任何改价入口', /* 当前回调验证页面不会绕过人工判断直接动线上价格。 */ async () => {
    render(<ResaleProfits />);
    await waitFor(/* pressureAssertion 等待压货卡片渲染。 */ () => expect(screen.getByText('压货 20 天')).toBeTruthy());

    // buttons 是页面上全部按钮；只读页面只允许出现重新读取一个按钮。
    const buttons = screen.getAllByRole('button');
    expect(buttons).toHaveLength(1);
    expect(buttons[0].textContent).toBe('重新读取');
    expect(screen.queryByRole('button', { name: /改价|降价|调价|修改价格/ })).toBeNull();
    expect(screen.queryByRole('textbox')).toBeNull();
    expect(screen.queryByRole('combobox')).toBeNull();
    expect(screen.queryByRole('spinbutton')).toBeNull();
    // 每条压货提醒都必须独立声明不改价，因此按提醒条数断言命中次数。
    expect(screen.getAllByText('建议仅供参考，本页不会自动改价；改价需由你在上架草稿页显式确认后执行。')).toHaveLength(2);
  });

  test('应用壳注入跳转回调时每条压货多一个跳转入口且仍然没有本页改价控件', /* 当前回调验证跳转只是导航而不是在本页直接改线上价格。 */ async () => {
    // openRepriceSpy 记录页面回传给应用壳的采购单主键。
    const openRepriceSpy = vi.fn();
    render(<ResaleProfits onOpenReprice={openRepriceSpy} />);
    await waitFor(/* pressureAssertion 等待压货卡片渲染。 */ () => expect(screen.getByText('压货 20 天')).toBeTruthy());

    // jumpButtons 是全部跳转入口；条数必须等于压货提醒条数，且名称不得命中改价类正则。
    const jumpButtons = screen.getAllByRole('button', { name: '去草稿页处理' });
    expect(jumpButtons).toHaveLength(2);
    expect(screen.queryByRole('button', { name: /改价|降价|调价|修改价格/ })).toBeNull();
    expect(screen.queryByRole('textbox')).toBeNull();
    expect(screen.queryByRole('combobox')).toBeNull();
    expect(screen.queryByRole('spinbutton')).toBeNull();
    // alerts 仍然只有截断提示与两条服务端警示；跳转入口不得引入新的可访问提示。
    expect(screen.getAllByRole('alert')).toHaveLength(3);

    fireEvent.click(jumpButtons[0]);
    expect(openRepriceSpy).toHaveBeenCalledTimes(1);
    expect(openRepriceSpy).toHaveBeenCalledWith(7);

    fireEvent.click(jumpButtons[1]);
    expect(openRepriceSpy).toHaveBeenCalledTimes(2);
    expect(openRepriceSpy).toHaveBeenLastCalledWith(8);
  });

  test('压货列表为空时展示提醒关闭提示', /* 当前回调验证阈值为 0 或没有超阈值采购单时不会被当成读取失败。 */ async () => {
    pressuresMock.mockResolvedValue([]);
    render(<ResaleProfits />);

    await waitFor(/* emptyAssertion 等待压货空态出现。 */ () => expect(screen.getByText('压货阈值为 0 或没有超阈值采购单。')).toBeTruthy());
  });

  test('三个聚合切片为空时展示各自空态且不出现截断与警示', /* 当前回调验证空看板不会被渲染成加载失败或残缺数据。 */ async () => {
    profitsMock.mockResolvedValue(emptySummary);
    pressuresMock.mockResolvedValue([]);
    render(<ResaleProfits />);

    await waitFor(/* categoryEmptyAssertion 等待类目空态出现。 */ () => expect(screen.getByText('还没有按类目可聚合的成交。')).toBeTruthy());
    expect(screen.getByText('还没有按批次可聚合的成交。')).toBeTruthy();
    expect(screen.getByText('还没有按月份可聚合的成交。')).toBeTruthy();
    expect(screen.getByText('压货阈值为 0 或没有超阈值采购单。')).toBeTruthy();
    expect(screen.queryAllByRole('alert')).toHaveLength(0);
  });

  test('重新读取并行重读毛利看板与压货提醒', /* 当前回调验证手动刷新不会只刷新其中一个接口。 */ async () => {
    render(<ResaleProfits />);
    await waitFor(/* firstLoadAssertion 等待首屏读取完成。 */ () => expect(profitsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '重新读取' }));
    await waitFor(/* secondProfitsAssertion 等待毛利看板第二次读取完成。 */ () => expect(profitsMock).toHaveBeenCalledTimes(2));
    await waitFor(/* secondPressuresAssertion 等待压货提醒第二次读取完成。 */ () => expect(pressuresMock).toHaveBeenCalledTimes(2));
  });

  test('毛利看板读取失败时展示错误横幅而不是静默空白', /* 当前回调验证首屏失败可被使用者看到。 */ async () => {
    profitsMock.mockRejectedValueOnce(new Error('看板读取失败'));
    render(<ResaleProfits />);

    await waitFor(/* errorAssertion 等待错误横幅出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('看板读取失败'));
  });

  test('旧看板响应晚于新响应到达时不覆盖最新看板', /* 当前回调验证重新读取取消旧请求后迟到的旧响应不会回写。 */ async () => {
    // resolveFirst 是首屏看板读取的兑现函数；它会在最新看板写入之后才被调用。
    let resolveFirst: (value: ResaleProfitSummary) => void = () => undefined;
    // firstPromise 是首屏看板读取的承诺；请求被取消后它仍然会兑现，用来模拟迟到响应。
    const firstPromise = new Promise<ResaleProfitSummary>(/* promiseExecutor 把兑现函数交给测试手动控制。 */ resolve => {
      resolveFirst = resolve;
    });
    // staleSummary 是首屏旧看板；它只有总览金额，三个聚合切片为空。
    const staleSummary: ResaleProfitSummary = {
      totals: staleTotals, byCategory: [], byPurchase: [], byMonth: [], truncated: false, warnings: [],
    };
    // freshSummary 是重新读取得到的最新看板；它同样只有总览金额。
    const freshSummary: ResaleProfitSummary = {
      totals: freshTotals, byCategory: [], byPurchase: [], byMonth: [], truncated: false, warnings: [],
    };
    profitsMock.mockReturnValueOnce(firstPromise).mockResolvedValueOnce(freshSummary);
    render(<ResaleProfits />);
    await waitFor(/* firstCallAssertion 等待首屏请求发出。 */ () => expect(profitsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '重新读取' }));
    await waitFor(/* freshAssertion 等待最新看板写入。 */ () => expect(screen.getByText('-¥88.00')).toBeTruthy());

    await act(/* flushStale 兑现首屏旧响应并等待其被丢弃。 */ async () => {
      resolveFirst(staleSummary);
      await firstPromise;
      await Promise.resolve();
    });

    expect(screen.queryByText('-¥11.00')).toBeNull();
    expect(screen.getByText('-¥88.00')).toBeTruthy();
  });

  test('旧压货响应晚于新响应到达时不覆盖最新提醒', /* 当前回调验证两个读取各有独立代次，互不牵连。 */ async () => {
    // resolveFirst 是首屏压货读取的兑现函数；它会在最新提醒写入之后才被调用。
    let resolveFirst: (value: ResalePressure[]) => void = () => undefined;
    // firstPromise 是首屏压货读取的承诺；请求被取消后它仍然会兑现，用来模拟迟到响应。
    const firstPromise = new Promise<ResalePressure[]>(/* promiseExecutor 把兑现函数交给测试手动控制。 */ resolve => {
      resolveFirst = resolve;
    });
    pressuresMock.mockReturnValueOnce(firstPromise).mockResolvedValueOnce([freshPressure]);
    render(<ResaleProfits />);
    await waitFor(/* firstCallAssertion 等待首屏请求发出。 */ () => expect(pressuresMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '重新读取' }));
    await waitFor(/* freshAssertion 等待最新提醒写入。 */ () => expect(screen.getByText('压货 21 天')).toBeTruthy());

    await act(/* flushStale 兑现首屏旧响应并等待其被丢弃。 */ async () => {
      resolveFirst([stalePressure]);
      await firstPromise;
      await Promise.resolve();
    });

    expect(screen.queryByText('压货 99 天')).toBeNull();
    expect(screen.getByText('压货 21 天')).toBeTruthy();
  });
});
