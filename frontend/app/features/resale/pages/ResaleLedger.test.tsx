// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import {
  createResalePurchase,
  deleteResalePurchase,
  getResaleCostSettings,
  listResalePurchases,
  saveResaleCostSettings,
  updateResalePurchase,
} from '../api';
import type { ResaleCostSettings, ResalePurchase } from '../types';
import ResaleLedger from './ResaleLedger';

vi.mock('../api', /* resaleApiMockFactory 提供采购台账页面所需的全部接口替身。 */ () => ({
  createResalePurchase: vi.fn(),
  deleteResalePurchase: vi.fn(),
  getResaleCostSettings: vi.fn(),
  listResalePurchases: vi.fn(),
  saveResaleCostSettings: vi.fn(),
  updateResalePurchase: vi.fn(),
}));

// listMock 是台账列表请求的可控替身。
const listMock = vi.mocked(listResalePurchases);
// createMock 是采购单创建请求的可控替身。
const createMock = vi.mocked(createResalePurchase);
// updateMock 是采购单覆盖请求的可控替身。
const updateMock = vi.mocked(updateResalePurchase);
// deleteMock 是采购单删除请求的可控替身。
const deleteMock = vi.mocked(deleteResalePurchase);
// getSettingsMock 是成本参数读取请求的可控替身。
const getSettingsMock = vi.mocked(getResaleCostSettings);
// saveSettingsMock 是成本参数保存请求的可控替身。
const saveSettingsMock = vi.mocked(saveResaleCostSettings);

// listedPurchase 是已上架且已校准预期售价的采购单，用于验证列表展示与编辑回填。
const listedPurchase: ResalePurchase = {
  id: 7, sourceItemId: 'src-7', sourceUrl: 'https://example.invalid/item/7', title: 'iPad Pro 11 寸 256G', category: '平板电脑',
  conditionNote: '屏幕无划痕', accessories: '原装充电器',
  buyPrice: '100.00', buyShipping: '10.00', sellShipping: '0.00', targetProfit: '0.00', expectedPrice: '169.00',
  floorPrice: '144.33', status: 'listed', listedCookieId: 'cookie-1', listedItemId: 'item-9', boughtAt: 1_700_000_000, listedAt: 1_700_000_100, createdAt: 1, updatedAt: 2,
};

// pendingPurchase 是沿用默认运费与毛利、尚未校准预期售价的采购单，用于验证沿用默认展示。
const pendingPurchase: ResalePurchase = {
  id: 8, sourceItemId: '', sourceUrl: '', title: 'Kindle Paperwhite', category: '',
  conditionNote: '', accessories: '',
  buyPrice: '200.00', buyShipping: '0.00', sellShipping: '0.00', targetProfit: '0.00', expectedPrice: '0.00',
  floorPrice: '240.00', status: 'pending_inspect', listedCookieId: '', listedItemId: '', boughtAt: 0, listedAt: 0, createdAt: 1, updatedAt: 2,
};

// savedSettings 是成本参数读取返回的服务端值，费率单位为万分比。
const savedSettings: ResaleCostSettings = { platformFeeBps: 100, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00', pressureDays: 7, updatedAt: 1_700_000_000 };

// emptyPurchases 是空台账请求返回的稳定数据。
const emptyPurchases: ResalePurchase[] = [];

// alertSpy 记录页面通过 alert 提示的用户可见校验与失败信息。
let alertSpy: ReturnType<typeof vi.spyOn>;

describe('ResaleLedger 页面组合行为', /* 当前测试组验证台账首屏、成本参数、筛选与编辑器流程。 */ () => {
  beforeEach(/* 当前回调重置接口替身与浏览器提示拦截。 */ () => {
    listMock.mockResolvedValue([listedPurchase, pendingPurchase]);
    getSettingsMock.mockResolvedValue(savedSettings);
    saveSettingsMock.mockResolvedValue(savedSettings);
    createMock.mockResolvedValue(listedPurchase);
    updateMock.mockResolvedValue(listedPurchase);
    deleteMock.mockResolvedValue();
    alertSpy = vi.spyOn(window, 'alert').mockImplementation(/* alertStub 拦截页面提示，避免 jsdom 未实现弹窗报错。 */ () => undefined);
    vi.spyOn(window, 'confirm').mockReturnValue(true);
  });

  afterEach(/* 当前回调清理页面 DOM、替身与提示拦截。 */ () => {
    cleanup();
    vi.restoreAllMocks();
    vi.clearAllMocks();
  });

  test('首屏加载成功后展示服务端冻结底价与采购明细', /* 当前回调验证页面只展示底价而不重算。 */ async () => {
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待台账与成本参数首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    expect(screen.getByText('采购台账')).toBeTruthy();
    expect(getSettingsMock).toHaveBeenCalledTimes(1);
    expect(screen.getByText('iPad Pro 11 寸 256G')).toBeTruthy();
    // frozenPriceLabels 是每条采购单卡片都展示的底价标签，两条记录应各出现一次。
    expect(screen.getAllByText('最低售价（服务端冻结）')).toHaveLength(2);
    expect(screen.getByText('¥144.33')).toBeTruthy();
    expect(screen.getByText('¥169.00')).toBeTruthy();
    expect(screen.getByText('已上架商品：item-9（账号 cookie-1）')).toBeTruthy();
    expect(screen.queryByText('还没有采购记录，先新建一条吧。')).toBeNull();
  });

  test('沿用默认的运费与毛利展示为沿用默认而不是 ¥0.00', /* 当前回调验证可选金额不会被误读成真实定价。 */ async () => {
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待首屏列表请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    expect(screen.getByText('未校准')).toBeTruthy();
    expect(screen.getAllByText('沿用默认').length).toBeGreaterThan(0);
  });

  test('展开成本参数面板后展示服务端已保存值并可保存修改', /* 当前回调验证面板默认收起且保存后收起。 */ async () => {
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待成本参数读取完成。 */ () => expect(getSettingsMock).toHaveBeenCalledTimes(1));

    expect(screen.queryByText('保存成本参数')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '成本参数' }));

    expect(screen.getByText('保存成本参数')).toBeTruthy();
    expect((screen.getByLabelText('平台服务费率（万分比）') as HTMLInputElement).value).toBe('100');
    expect((screen.getByLabelText('退货损耗率（万分比）') as HTMLInputElement).value).toBe('200');
    expect((screen.getByLabelText('默认卖出运费（元）') as HTMLInputElement).value).toBe('12.00');
    expect((screen.getByLabelText('默认目标毛利（元）') as HTMLInputElement).value).toBe('30.00');
    expect((screen.getByLabelText('压货提醒阈值（天）') as HTMLInputElement).value).toBe('7');

    fireEvent.change(screen.getByLabelText('平台服务费率（万分比）'), { target: { value: '150' } });
    fireEvent.change(screen.getByLabelText('压货提醒阈值（天）'), { target: { value: '14' } });
    fireEvent.click(screen.getByRole('button', { name: '保存成本参数' }));

    await waitFor(/* saveAssertion 等待成本参数保存请求完成。 */ () => expect(saveSettingsMock).toHaveBeenCalledTimes(1));
    expect(saveSettingsMock.mock.calls[0][0]).toEqual({ platformFeeBps: 150, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00', pressureDays: 14 });
    await waitFor(/* closeAssertion 等待保存成功后收起面板。 */ () => expect(screen.queryByText('保存成本参数')).toBeNull());
  });

  test('压货提醒阈值为 0 时展示关闭说明', /* 当前回调验证零阈值不会被误读为当天就提醒。 */ async () => {
    getSettingsMock.mockResolvedValue({ ...savedSettings, pressureDays: 0 });
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待成本参数读取完成。 */ () => expect(getSettingsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '成本参数' }));
    expect((screen.getByLabelText('压货提醒阈值（天）') as HTMLInputElement).value).toBe('0');
    expect(screen.getByText('0 表示关闭压货提醒。')).toBeTruthy();
  });

  test('成本参数保存失败时保留面板并提示原因', /* 当前回调验证服务端校验错误不会静默关闭表单。 */ async () => {
    saveSettingsMock.mockRejectedValueOnce(new Error('平台服务费率与退货损耗率之和必须小于 100%'));
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待成本参数读取完成。 */ () => expect(getSettingsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '成本参数' }));
    fireEvent.click(screen.getByRole('button', { name: '保存成本参数' }));

    await waitFor(/* alertAssertion 等待保存失败提示出现。 */ () => expect(alertSpy).toHaveBeenCalledWith('保存成本参数失败：平台服务费率与退货损耗率之和必须小于 100%'));
    expect(screen.getByText('保存成本参数')).toBeTruthy();
  });

  test('切换状态筛选会把新状态下推服务端而不是本地过滤', /* 当前回调验证筛选不是对已有列表做过滤。 */ async () => {
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待首屏列表请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '已售出' }));
    await waitFor(/* filterAssertion 等待筛选触发新的列表请求。 */ () => expect(listMock).toHaveBeenCalledTimes(2));
    expect(listMock).toHaveBeenLastCalledWith('sold', expect.anything());
  });

  test('点击新建采购单打开空白编辑器并可取消', /* 当前回调验证空白草稿不会被条件渲染误判为关闭。 */ async () => {
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待首屏列表请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    expect(screen.queryByRole('dialog')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '新建采购单' }));

    expect(screen.getByRole('dialog')).toBeTruthy();
    // editorHeading 是编辑器标题，与同名的“新建采购单”按钮区分开。
    expect(screen.getByRole('heading', { name: '新建采购单' })).toBeTruthy();
    expect((screen.getByLabelText('商品标题') as HTMLInputElement).value).toBe('');
    expect((screen.getByLabelText('状态') as HTMLSelectElement).value).toBe('pending_inspect');

    fireEvent.click(screen.getByRole('button', { name: '取消' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(createMock).not.toHaveBeenCalled();
  });

  test('点击编辑回填现有采购单并保存为覆盖请求', /* 当前回调验证编辑走更新接口且提交服务端冻结之外的草稿。 */ async () => {
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待首屏列表请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getAllByRole('button', { name: '编辑' })[0]);
    expect(screen.getByText('编辑采购单')).toBeTruthy();
    expect((screen.getByLabelText('商品标题') as HTMLInputElement).value).toBe('iPad Pro 11 寸 256G');
    expect((screen.getByLabelText('上架商品标识') as HTMLInputElement).value).toBe('item-9');

    fireEvent.change(screen.getByLabelText('买入价（元，不含运费）'), { target: { value: '120.00' } });
    fireEvent.click(screen.getByRole('button', { name: '保存采购单' }));

    await waitFor(/* saveAssertion 等待采购单覆盖请求完成。 */ () => expect(updateMock).toHaveBeenCalledTimes(1));
    expect(updateMock.mock.calls[0][0]).toBe(7);
    expect(updateMock.mock.calls[0][1]).toMatchObject({ title: 'iPad Pro 11 寸 256G', buyPrice: '120.00', status: 'listed' });
    await waitFor(/* closeAssertion 等待保存成功后关闭编辑器。 */ () => expect(screen.queryByRole('dialog')).toBeNull());
  });

  test('标题为空时拦截保存并提示用户', /* 当前回调验证必填校验在发起请求前完成。 */ async () => {
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待首屏列表请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新建采购单' }));
    fireEvent.click(screen.getByRole('button', { name: '保存采购单' }));

    expect(alertSpy).toHaveBeenCalledWith('请填写商品标题');
    expect(createMock).not.toHaveBeenCalled();
    expect(screen.getByRole('dialog')).toBeTruthy();
  });

  test('删除采购单需要确认后才发起删除请求', /* 当前回调验证取消确认不会删除任何记录。 */ async () => {
    // confirmSpy 拦截删除确认框，用于断言取消时不会发起删除请求。
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValueOnce(false);
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待首屏列表请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getAllByRole('button', { name: '删除' })[0]);
    expect(confirmSpy).toHaveBeenCalledWith('确定删除这条采购单吗？删除后无法恢复。');
    expect(deleteMock).not.toHaveBeenCalled();

    vi.spyOn(window, 'confirm').mockReturnValueOnce(true);
    fireEvent.click(screen.getAllByRole('button', { name: '删除' })[0]);
    await waitFor(/* deleteAssertion 等待确认后的删除请求完成。 */ () => expect(deleteMock).toHaveBeenCalledWith(7, expect.anything()));
  });

  test('台账为空时展示空态占位而不是空白页面', /* 当前回调验证空列表不会被当成加载失败。 */ async () => {
    listMock.mockResolvedValue(emptyPurchases);
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待首屏列表请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    await waitFor(/* emptyAssertion 等待空态占位出现。 */ () => expect(screen.getByText('还没有采购记录，先新建一条吧。')).toBeTruthy());
    expect(screen.queryByRole('alert')).toBeNull();
  });

  test('台账加载失败时展示错误横幅而不是静默空白', /* 当前回调验证首屏失败可被用户看到。 */ async () => {
    listMock.mockRejectedValueOnce(new Error('网络错误'));
    render(<ResaleLedger />);

    await waitFor(/* errorAssertion 等待错误横幅出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('网络错误'));
    expect(screen.getByText('还没有采购记录，先新建一条吧。')).toBeTruthy();
  });

  test('成本参数加载失败时展示错误横幅', /* 当前回调验证成本参数失败不会被台账成功掩盖。 */ async () => {
    getSettingsMock.mockRejectedValueOnce(new Error('成本参数读取失败'));
    render(<ResaleLedger />);

    await waitFor(/* errorAssertion 等待成本参数错误横幅出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('成本参数读取失败'));
  });
});
