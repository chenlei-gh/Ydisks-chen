// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { listResaleAccountOptions, searchResaleMarket } from '../api';
import type { ResaleAccountOption, ResaleMarketSample, ResaleMarketSearchResult } from '../types';
import ResaleMarket from './ResaleMarket';

vi.mock('../api', /* resaleMarketApiMockFactory 提供行情搜索页面所需的全部接口替身。 */ () => ({
  listResaleAccountOptions: vi.fn(),
  searchResaleMarket: vi.fn(),
}));

// accountOptionsMock 是账号选项读取请求的可控替身。
const accountOptionsMock = vi.mocked(listResaleAccountOptions);
// searchMock 是手动行情搜索请求的可控替身。
const searchMock = vi.mocked(searchResaleMarket);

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
  hasMore: true,
};

// emptyResult 是没有任何在售商品的搜索结果，统计为零值。
const emptyResult: ResaleMarketSearchResult = {
  keyword: '不存在的关键词',
  samples: [],
  stats: { sampleCount: 0, medianPrice: '0.00', p25Price: '0.00', p75Price: '0.00', minPrice: '0.00', maxPrice: '0.00', freeShippingRateBps: 0 },
  totalCount: 0,
  hasMore: false,
};

// alertSpy 记录页面通过 alert 提示的用户可见校验与失败信息。
let alertSpy: ReturnType<typeof vi.spyOn>;

describe('ResaleMarket 页面组合行为', /* 当前测试组验证手动行情搜索的输入校验、结果展示与失败提示。 */ () => {
  beforeEach(/* 当前回调重置接口替身与浏览器提示拦截。 */ () => {
    accountOptionsMock.mockResolvedValue([usableAccount, unusableAccount, disabledAccount]);
    searchMock.mockResolvedValue(searchResult);
    alertSpy = vi.spyOn(window, 'alert').mockImplementation(/* alertStub 拦截页面提示，避免 jsdom 未实现弹窗报错。 */ () => undefined);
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
    expect(alertSpy).toHaveBeenCalledWith('请选择搜索账号');
    expect(searchMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('搜索账号'), { target: { value: 'cookie-1' } });
    fireEvent.click(screen.getByRole('button', { name: '搜索行情' }));
    expect(alertSpy).toHaveBeenCalledWith('请填写搜索关键词');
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
  });

  test('搜索失败时展示错误横幅并提示原因', /* 当前回调验证平台失败不会被静默吞掉。 */ async () => {
    searchMock.mockRejectedValueOnce(new Error('行情搜索失败，请稍后重试'));
    render(<ResaleMarket />);
    await waitFor(/* loadAssertion 等待账号选项读取完成。 */ () => expect(accountOptionsMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('搜索账号'), { target: { value: 'cookie-1' } });
    fireEvent.change(screen.getByLabelText('搜索关键词'), { target: { value: 'iPad Pro' } });
    fireEvent.click(screen.getByRole('button', { name: '搜索行情' }));

    await waitFor(/* errorAssertion 等待错误横幅出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('行情搜索失败，请稍后重试'));
    expect(alertSpy).toHaveBeenCalledWith('行情搜索失败：行情搜索失败，请稍后重试');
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
});
