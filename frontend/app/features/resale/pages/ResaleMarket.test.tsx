// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { listResaleAccountOptions, promoteSampleToCandidate, searchResaleMarket } from '../api';
import { denoiseResaleMarketSamples } from '../assistApi';
import type { ResaleMarketDenoise } from '../assistTypes';
import type { ResaleAccountOption, ResaleCandidate, ResaleMarketSample, ResaleMarketSearchResult } from '../types';
import ResaleMarket from './ResaleMarket';

vi.mock('../api', /* resaleMarketApiMockFactory 提供行情搜索页面所需的全部接口替身。 */ () => ({
  listResaleAccountOptions: vi.fn(),
  promoteSampleToCandidate: vi.fn(),
  searchResaleMarket: vi.fn(),
}));

vi.mock('../assistApi', /* assistApiMockFactory 提供第十二批行情去噪接口替身。 */ () => ({
  addResaleCandidateWithImages: vi.fn(),
  adviseResalePricing: vi.fn(),
  denoiseResaleMarketSamples: vi.fn(),
  prefillResaleInspectionVision: vi.fn(),
}));

// accountOptionsMock 是账号选项读取请求的可控替身。
const accountOptionsMock = vi.mocked(listResaleAccountOptions);
// searchMock 是手动行情搜索请求的可控替身。
const searchMock = vi.mocked(searchResaleMarket);
// promoteMock 是样本转候选请求的可控替身。
const promoteMock = vi.mocked(promoteSampleToCandidate);
// denoiseMock 是行情去噪校准请求的可控替身。
const denoiseMock = vi.mocked(denoiseResaleMarketSamples);

// usableAccount 是已启用且持有凭证的账号，可用于平台搜索。
const usableAccount: ResaleAccountOption = { id: 'cookie-1', nickname: '小明', username: 'xiaoming', enabled: true, hasCookie: true };
// unusableAccount 是没有凭证的账号，不应进入可选列表。
const unusableAccount: ResaleAccountOption = { id: 'cookie-2', nickname: '无凭证', username: 'nocookie', enabled: true, hasCookie: false };
// disabledAccount 是已停用的账号，不应进入可选列表。
const disabledAccount: ResaleAccountOption = { id: 'cookie-3', nickname: '已停用', username: 'disabled', enabled: false, hasCookie: true };

// sample 是搜索结果中的单个在售样本，价格与运费均有值。
const sample: ResaleMarketSample = {
  id: 4, keyword: 'iPad Pro', category: '平板电脑', itemId: 'item-1', title: 'iPad Pro 11 256G', price: '199.00',
  shipping: '12.00', freeShipping: false, wantCount: 3, soldCount: 1, conditionText: '几乎全新',
  sellerId: 'seller-1', detailUrl: 'https://example.invalid/item/1', imageUrl: '', sampledAt: 1, createdAt: 2,
};

// pricedSample 是平台未给价且运费未知的样本，用于验证零值不会被误读为免费或包邮。
const pricedSample: ResaleMarketSample = { ...sample, id: 5, itemId: 'item-2', title: '未给价商品', price: '0.00', shipping: '0.00', freeShipping: false };

// searchResult 是有样本、有统计的搜索结果。
const searchResult: ResaleMarketSearchResult = {
  keyword: 'iPad Pro',
  samples: [sample, pricedSample],
  stats: { sampleCount: 2, medianPrice: '199.00', p25Price: '150.00', p75Price: '250.00', minPrice: '100.00', maxPrice: '399.00', freeShippingRateBps: 6500 },
  totalCount: 120,
  // totalCountProvided 为 true 表示平台确实给出了命中总数，页面可以渲染「平台命中 120 条」。
  totalCountProvided: true,
  hasMore: true,
};

// unprovidedTotalResult 是平台没有给出命中总数但确实有样本的搜索结果。
// 它的 totalCount 为 0 只代表协议字段缺失，页面绝不能把它渲染成「平台命中 0 条」，
// 否则使用者会把「平台没说」误读成「市场确实没有在售商品」。
const unprovidedTotalResult: ResaleMarketSearchResult = { ...searchResult, totalCount: 0, totalCountProvided: false, hasMore: false };

// emptyResult 是没有任何在售商品的搜索结果，统计为零值。
const emptyResult: ResaleMarketSearchResult = {
  keyword: '不存在的关键词',
  samples: [],
  stats: { sampleCount: 0, medianPrice: '0.00', p25Price: '0.00', p75Price: '0.00', minPrice: '0.00', maxPrice: '0.00', freeShippingRateBps: 0 },
  totalCount: 0,
  // totalCountProvided 为 true 表示平台确实说命中 0 条，与「平台未提供」是两种不同事实。
  totalCountProvided: true,
  hasMore: false,
};

// promotedCandidate 是样本转候选成功后服务端返回的候选；解析降级不属于失败，降级原因写在 notes 里。
// 回收底价两列是契约必填字段；样本转候选不录入底价，因此为 0 分与空来源。
const promotedCandidate: ResaleCandidate = {
  id: 12, rawText: 'iPad Pro 11 256G',
  parsed: {
    category: '平板电脑', brand: 'Apple', model: 'iPad Pro 11', condition: '几乎全新', accessories: '',
    freeShipping: false, askPrice: '199.00', askShipping: '12.00', sourceItemId: 'item-1', sourceUrl: 'https://example.invalid/item/1',
    confidence: {}, notes: [],
  },
  decision: '', resaleFloorCents: 0, resaleFloorSource: '', riskFlags: [], duplicateOf: [], createdAt: 3, updatedAt: 4,
};

// denoiseFixture 是规则降级且上下界拒答的去噪结论，用于验证面板不会把拒答金额渲染成零元区间。
const denoiseFixture: ResaleMarketDenoise = {
  keyword: 'iPad Pro',
  results: [
    { sample, keep: true, reason: '' },
    { sample: pricedSample, keep: false, reason: '配件类噪声' },
  ],
  keptCount: 1,
  droppedCount: 1,
  degraded: true,
  degradedReason: '视觉模型未配置，使用关键词规则',
  band: {
    status: 'insufficient',
    validSamples: 1,
    lowerCents: 0,
    upperCents: 0,
    medianCents: 0,
    relativeWidthBps: 0,
    reason: '有效样本少于 8 条',
  },
  notes: ['去噪结果仅供参考'],
};

// okDenoiseFixture 是可采信区间的去噪结论，用于验证 ok 状态才展示具体下界金额。
const okDenoiseFixture: ResaleMarketDenoise = {
  ...denoiseFixture,
  degraded: false,
  degradedReason: '',
  band: {
    status: 'ok',
    validSamples: 10,
    lowerCents: 180000,
    upperCents: 210000,
    medianCents: 195000,
    relativeWidthBps: 1500,
    reason: '',
  },
};

// alertSpy 在页面仍调用原生弹窗时直接抛错，让回归立刻失败；页面提示已全部改为页内 role="status"。
let alertSpy: ReturnType<typeof vi.spyOn>;

describe('ResaleMarket 页面组合行为', /* 当前测试组验证手动行情搜索的输入校验、结果展示、样本转候选与失败提示。 */ () => {
  beforeEach(/* 当前回调重置接口替身与浏览器提示拦截。 */ () => {
    accountOptionsMock.mockResolvedValue([usableAccount, unusableAccount, disabledAccount]);
    searchMock.mockResolvedValue(searchResult);
    promoteMock.mockResolvedValue(promotedCandidate);
    denoiseMock.mockResolvedValue(denoiseFixture);
    alertSpy = vi.spyOn(window, 'alert').mockImplementation(/* alertStub 禁止页面使用原生弹窗，任何回归都直接抛错。 */ () => { throw new Error('禁止使用原生弹窗'); });
  });

  afterEach(/* 当前回调清理页面 DOM、替身与提示拦截。 */ () => {
    cleanup();
    vi.restoreAllMocks();
    vi.resetAllMocks();
  });

  test('首屏只读取账号选项且不发起任何平台搜索', /* 当前回调验证平台请求只在用户明确点击时发起。 */ async () => {
    render(<ResaleMarket />);
    await waitFor(/* loadAssertion 等待账号选项读取完成。 */ () => expect(accountOptionsMock).toHaveBeenCalledTimes(1));

    expect(screen.getByText('行情搜索')).toBeTruthy();
    expect(searchMock).not.toHaveBeenCalled();
    // options 是账号下拉中的可选项文本；没有凭证或已停用的账号不应出现。
    const options = screen.getAllByRole('option').map(/* option 是下拉中的单个可选项。 */ option => option.textContent);
    expect(options).toContain('小明');
    expect(options).not.toContain('无凭证');
    expect(options).not.toContain('已停用');
    expect(screen.getByText('选择账号并填写关键词后点击「搜索行情」。')).toBeTruthy();
  });

  test('未选择账号或未填关键词时拦截搜索并提示用户', /* 当前回调验证必填校验在发起平台请求前完成。 */ async () => {
    render(<ResaleMarket />);
    await waitFor(/* loadAssertion 等待账号选项读取完成。 */ () => expect(accountOptionsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '搜索行情' }));
    expect(screen.getByRole('status').textContent).toContain('请选择搜索账号');
    expect(searchMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('搜索账号'), { target: { value: 'cookie-1' } });
    fireEvent.click(screen.getByRole('button', { name: '搜索行情' }));
    expect(screen.getByRole('status').textContent).toContain('请填写搜索关键词');
    expect(searchMock).not.toHaveBeenCalled();
  });

  test('输入本身不发起搜索，点击后按当前账号与关键词搜索一次', /* 当前回调验证搜索参数取自最新输入且只发一次请求。 */ async () => {
    render(<ResaleMarket />);
    await waitFor(/* loadAssertion 等待账号选项读取完成。 */ () => expect(accountOptionsMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('搜索账号'), { target: { value: 'cookie-1' } });
    fireEvent.change(screen.getByLabelText('搜索关键词'), { target: { value: 'iPad Pro' } });
    expect(searchMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '搜索行情' }));
    await waitFor(/* searchAssertion 等待搜索请求完成。 */ () => expect(searchMock).toHaveBeenCalledTimes(1));
    expect(searchMock).toHaveBeenCalledWith('cookie-1', 'iPad Pro', expect.anything());
  });

  test('搜索成功后展示样本、统计与未给价样本的语义标签', /* 当前回调验证零值不会被渲染成免费或包邮。 */ async () => {
    render(<ResaleMarket />);
    await waitFor(/* loadAssertion 等待账号选项读取完成。 */ () => expect(accountOptionsMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('搜索账号'), { target: { value: 'cookie-1' } });
    fireEvent.change(screen.getByLabelText('搜索关键词'), { target: { value: 'iPad Pro' } });
    fireEvent.click(screen.getByRole('button', { name: '搜索行情' }));
    await waitFor(/* searchAssertion 等待搜索请求完成。 */ () => expect(searchMock).toHaveBeenCalledTimes(1));

    expect(screen.getByText('iPad Pro 11 256G')).toBeTruthy();
    expect(screen.getByText('2 条样本')).toBeTruthy();
    // medianAndSamplePrices 是中位价与在售价两处展示的同值金额，验证两处都在而不误判为重复渲染。
    expect(screen.getAllByText('¥199.00')).toHaveLength(2);
    expect(screen.getByText('平台未给价')).toBeTruthy();
    expect(screen.getAllByText('运费未知')).toHaveLength(1);
    expect(screen.getByText('¥12.00')).toBeTruthy();
    expect(screen.getByText(/平台命中 120 条/)).toBeTruthy();
    expect(screen.getByText(/系统不会自动翻页/)).toBeTruthy();
  });

  test('零样本搜索结果展示空态与暂无行情而不是零元定价', /* 当前回调验证零值统计不会被当成可用的定价参照。 */ async () => {
    searchMock.mockResolvedValue(emptyResult);
    render(<ResaleMarket />);
    await waitFor(/* loadAssertion 等待账号选项读取完成。 */ () => expect(accountOptionsMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('搜索账号'), { target: { value: 'cookie-1' } });
    fireEvent.change(screen.getByLabelText('搜索关键词'), { target: { value: '不存在的关键词' } });
    fireEvent.click(screen.getByRole('button', { name: '搜索行情' }));
    await waitFor(/* searchAssertion 等待搜索请求完成。 */ () => expect(searchMock).toHaveBeenCalledTimes(1));

    expect(screen.getByText('本次搜索没有在售商品，换个关键词再试。')).toBeTruthy();
    expect(screen.getAllByText('暂无行情')).toHaveLength(5);
    // 平台确实给出了总量 0 时必须照实渲染，不得被「未提供」分支吃掉。
    expect(screen.getByText(/平台命中 0 条/)).toBeTruthy();
  });

  test('平台未给出命中总数时不得把字段缺失渲染成命中零条', /* 当前回调验证 totalCountProvided 为 false 时的 0 只代表平台未提供，不等于市场没有商品。 */ async () => {
    searchMock.mockResolvedValue(unprovidedTotalResult);
    render(<ResaleMarket />);
    await waitFor(/* loadAssertion 等待账号选项读取完成。 */ () => expect(accountOptionsMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('搜索账号'), { target: { value: 'cookie-1' } });
    fireEvent.change(screen.getByLabelText('搜索关键词'), { target: { value: 'iPad Pro' } });
    fireEvent.click(screen.getByRole('button', { name: '搜索行情' }));
    await waitFor(/* searchAssertion 等待搜索请求完成。 */ () => expect(searchMock).toHaveBeenCalledTimes(1));

    expect(screen.getByText(/平台未给出命中总数/)).toBeTruthy();
    // 最危险的误读是把字段缺失说成「命中 0 条」：有样本时这样展示会直接与样本列表自相矛盾。
    expect(screen.queryByText(/平台命中/)).toBeNull();
    expect(screen.getByText('iPad Pro 11 256G')).toBeTruthy();
  });

  test('搜索失败时展示错误横幅并提示原因', /* 当前回调验证平台失败不会被静默吞掉。 */ async () => {
    searchMock.mockRejectedValueOnce(new Error('行情搜索失败，请稍后重试'));
    render(<ResaleMarket />);
    await waitFor(/* loadAssertion 等待账号选项读取完成。 */ () => expect(accountOptionsMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('搜索账号'), { target: { value: 'cookie-1' } });
    fireEvent.change(screen.getByLabelText('搜索关键词'), { target: { value: 'iPad Pro' } });
    fireEvent.click(screen.getByRole('button', { name: '搜索行情' }));

    await waitFor(/* errorAssertion 等待错误横幅出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('行情搜索失败，请稍后重试'));
    expect(screen.getByRole('status').textContent).toContain('行情搜索失败：行情搜索失败，请稍后重试');
    expect(screen.getByText('选择账号并填写关键词后点击「搜索行情」。')).toBeTruthy();
  });

  test('账号选项读取失败时展示错误横幅并提示不可搜索', /* 当前回调验证首屏失败可被用户看到。 */ async () => {
    accountOptionsMock.mockRejectedValueOnce(new Error('账号读取失败'));
    render(<ResaleMarket />);

    await waitFor(/* errorAssertion 等待错误横幅出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('账号读取失败'));
    expect(screen.getByText('没有可用于搜索的账号：账号需要已启用并持有可用凭证。')).toBeTruthy();
  });

  test('搜索进行中时按钮禁用且文案变为正在搜索', /* 当前回调验证用户无法通过连点产生额外平台请求。 */ async () => {
    // resolveSearch 控制搜索请求的完成时机。
    let resolveSearch: (value: ResaleMarketSearchResult) => void = () => undefined;
    // pendingResult 是挂起中的搜索请求。
    const pendingResult = new Promise<ResaleMarketSearchResult>(/* promiseExecutor 把完成回调交给测试控制，用于制造在飞窗口。 */ resolve => { resolveSearch = resolve; });
    searchMock.mockReturnValueOnce(pendingResult);
    render(<ResaleMarket />);
    await waitFor(/* loadAssertion 等待账号选项读取完成。 */ () => expect(accountOptionsMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('搜索账号'), { target: { value: 'cookie-1' } });
    fireEvent.change(screen.getByLabelText('搜索关键词'), { target: { value: 'iPad Pro' } });
    fireEvent.click(screen.getByRole('button', { name: '搜索行情' }));

    // busyButton 是搜索在飞期间的按钮，用于断言连点已被禁用。
    const busyButton = screen.getByRole('button', { name: '正在搜索…' }) as HTMLButtonElement;
    expect(busyButton.disabled).toBe(true);
    await waitFor(/* settleAssertion 等待搜索请求落地。 */ async () => {
      resolveSearch(searchResult);
      await pendingResult;
    });
    await waitFor(/* idleAssertion 等待按钮恢复可点击。 */ () => expect((screen.getByRole('button', { name: '搜索行情' }) as HTMLButtonElement).disabled).toBe(false));
  });

  test('样本卡提供录入候选池入口且按服务端回填主键提交', /* 当前回调验证页面直接使用样本主键，不再自行推断主键。 */ async () => {
    render(<ResaleMarket />);
    await waitFor(/* loadAssertion 等待账号选项读取完成。 */ () => expect(accountOptionsMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('搜索账号'), { target: { value: 'cookie-1' } });
    fireEvent.change(screen.getByLabelText('搜索关键词'), { target: { value: 'iPad Pro' } });
    fireEvent.click(screen.getByRole('button', { name: '搜索行情' }));
    await waitFor(/* searchAssertion 等待搜索请求完成。 */ () => expect(searchMock).toHaveBeenCalledTimes(1));

    // promoteButtons 是每条样本各一个的录入入口。
    const promoteButtons = screen.getAllByRole('button', { name: '录入候选池' });
    expect(promoteButtons).toHaveLength(2);
    fireEvent.click(promoteButtons[0]);

    await waitFor(/* promoteAssertion 等待转候选请求完成。 */ () => expect(promoteMock).toHaveBeenCalledTimes(1));
    expect(promoteMock).toHaveBeenCalledWith(4, expect.anything());
    await waitFor(/* noticeAssertion 等待成功提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('已录入候选池：Apple iPad Pro 11（候选 #12）'));
    expect(alertSpy).not.toHaveBeenCalled();
  });

  test('录入候选池失败时在页内提示原因而不抛未捕获错误', /* 当前回调验证失败原因可被用户看到且不会冒泡为未捕获拒绝。 */ async () => {
    promoteMock.mockRejectedValueOnce(new Error('行情样本不存在'));
    render(<ResaleMarket />);
    await waitFor(/* loadAssertion 等待账号选项读取完成。 */ () => expect(accountOptionsMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('搜索账号'), { target: { value: 'cookie-1' } });
    fireEvent.change(screen.getByLabelText('搜索关键词'), { target: { value: 'iPad Pro' } });
    fireEvent.click(screen.getByRole('button', { name: '搜索行情' }));
    await waitFor(/* searchAssertion 等待搜索请求完成。 */ () => expect(searchMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getAllByRole('button', { name: '录入候选池' })[0]);
    await waitFor(/* noticeAssertion 等待失败提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('录入候选池失败：行情样本不存在'));
  });

  test('录入候选池在飞期间禁用入口且连点只发一次请求', /* 当前回调验证不会因为连点建出重复候选。 */ async () => {
    // resolvePromote 控制转候选请求的完成时机。
    let resolvePromote: (value: ResaleCandidate) => void = () => undefined;
    // pendingCandidate 是挂起中的转候选请求。
    const pendingCandidate = new Promise<ResaleCandidate>(/* promiseExecutor 把完成回调交给测试控制，用于制造在飞窗口。 */ resolve => { resolvePromote = resolve; });
    promoteMock.mockReturnValueOnce(pendingCandidate);
    render(<ResaleMarket />);
    await waitFor(/* loadAssertion 等待账号选项读取完成。 */ () => expect(accountOptionsMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('搜索账号'), { target: { value: 'cookie-1' } });
    fireEvent.change(screen.getByLabelText('搜索关键词'), { target: { value: 'iPad Pro' } });
    fireEvent.click(screen.getByRole('button', { name: '搜索行情' }));
    await waitFor(/* searchAssertion 等待搜索请求完成。 */ () => expect(searchMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getAllByRole('button', { name: '录入候选池' })[0]);
    // busyButtons 是转候选在飞期间的全部录入入口；进行中状态是页面级的，所有入口都应同时禁用。
    const busyButtons = screen.getAllByRole('button', { name: '录入中…' }) as HTMLButtonElement[];
    expect(busyButtons).toHaveLength(2);
    expect(busyButtons.every(/* button 是其中一个录入入口，用于核对是否已全部禁用。 */ button => button.disabled)).toBe(true);
    fireEvent.click(busyButtons[0]);
    expect(promoteMock).toHaveBeenCalledTimes(1);

    await waitFor(/* settleAssertion 等待转候选请求落地。 */ async () => {
      resolvePromote(promotedCandidate);
      await pendingCandidate;
    });
    await waitFor(/* idleAssertion 等待入口恢复可点击。 */ () => expect((screen.getAllByRole('button', { name: '录入候选池' })[0] as HTMLButtonElement).disabled).toBe(false));
  });

  test('去噪校准只在点击后查本地样本，非 ok 区间拒答且不触发平台搜索', /* 当前回调验证去噪与平台搜索完全解耦，且区间取值遵守 status 门禁。 */ async () => {
    render(<ResaleMarket />);
    await waitFor(/* loadAssertion 等待账号选项读取完成。 */ () => expect(accountOptionsMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('搜索关键词'), { target: { value: '  iPad Pro  ' } });
    expect(denoiseMock).not.toHaveBeenCalled();

    // panel 是行情去噪面板区块，用于限定去噪校准按钮与区间文案的查询范围。
    const panel = screen.getByLabelText('行情去噪与保守区间');
    fireEvent.click(within(panel).getByRole('button', { name: '去噪校准' }));
    await waitFor(/* denoiseAssertion 等待去噪结论渲染完成。 */ () => {
      expect(panel.textContent).toContain('保留 1 条，剔除 1 条');
    });
    expect(denoiseMock).toHaveBeenCalledWith('iPad Pro', 30, expect.anything());
    expect(searchMock).not.toHaveBeenCalled();
    expect(panel.textContent).toContain('已使用确定性规则降级（非模型判定）');
    expect(panel.textContent).toContain('原因：配件类噪声');
    expect(panel.textContent).toContain('拒答原因：有效样本少于 8 条');
    expect(panel.textContent).not.toContain('下界：');

    denoiseMock.mockResolvedValueOnce(okDenoiseFixture);
    fireEvent.click(within(panel).getByRole('button', { name: '去噪校准' }));
    await waitFor(/* bandAssertion 等待可采信区间下界渲染。 */ () => {
      expect(panel.textContent).toContain('下界：¥1800.00');
    });
    expect(panel.textContent).not.toContain('拒答原因：');
    expect(searchMock).not.toHaveBeenCalled();
  });

  test('去噪校准空关键词本地拦截，上游失败在面板内显示原因', /* 当前回调验证去噪本地校验与失败可见性且不影响搜索入口。 */ async () => {
    render(<ResaleMarket />);
    await waitFor(/* loadAssertion 等待账号选项读取完成。 */ () => expect(accountOptionsMock).toHaveBeenCalledTimes(1));

    // panel 是行情去噪面板区块，用于核对本地提示与上游失败原因都落在面板内。
    const panel = screen.getByLabelText('行情去噪与保守区间');
    fireEvent.click(within(panel).getByRole('button', { name: '去噪校准' }));
    expect(panel.textContent).toContain('请先填写要校准的搜索关键词');
    expect(denoiseMock).not.toHaveBeenCalled();

    denoiseMock.mockRejectedValueOnce(new Error('样本读取失败'));
    fireEvent.change(screen.getByLabelText('搜索关键词'), { target: { value: 'iPad Pro' } });
    fireEvent.click(within(panel).getByRole('button', { name: '去噪校准' }));
    await waitFor(/* errorAssertion 等待去噪失败原因出现在面板中。 */ () => {
      expect(panel.textContent).toContain('样本读取失败');
    });
    expect(searchMock).not.toHaveBeenCalled();
    expect(screen.queryByRole('alert')).toBeNull();
  });
});
