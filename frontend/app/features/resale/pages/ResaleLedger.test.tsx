// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import {
  createResalePurchase,
  deleteResalePurchase,
  getResaleCostSettings,
  listResalePurchases,
  saveResaleCostSettings,
  updateResalePurchase,
} from '../api';
import { adviseResalePricing } from '../assistApi';
import type { ResalePricingAdvice } from '../assistTypes';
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

vi.mock('../assistApi', /* assistApiMockFactory 提供第十二批定价建议接口替身。 */ () => ({
  addResaleCandidateWithImages: vi.fn(),
  adviseResalePricing: vi.fn(),
  denoiseResaleMarketSamples: vi.fn(),
  prefillResaleInspectionVision: vi.fn(),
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
// advisePricingMock 是三档定价建议请求的可控替身。
const advisePricingMock = vi.mocked(adviseResalePricing);

// listedPurchase 是已上架且已校准预期售价的采购单，用于验证列表展示与编辑回填；candidateId 为 0 表示手工建立。
const listedPurchase: ResalePurchase = {
  id: 7, candidateId: 0, sourceItemId: 'src-7', sourceUrl: 'https://example.invalid/item/7', title: 'iPad Pro 11 寸 256G', category: '平板电脑',
  conditionNote: '屏幕无划痕', accessories: '原装充电器',
  buyPrice: '100.00', buyShipping: '10.00', sellShipping: '0.00', targetProfit: '0.00', expectedPrice: '169.00',
  floorPrice: '144.33', status: 'listed', listedCookieId: 'cookie-1', listedItemId: 'item-9', boughtAt: 1_700_000_000, listedAt: 1_700_000_100, createdAt: 1, updatedAt: 2,
};

// pendingPurchase 是沿用默认运费与毛利、尚未校准预期售价的采购单，用于验证沿用默认展示；candidateId 为 0 表示手工建立。
const pendingPurchase: ResalePurchase = {
  id: 8, candidateId: 0, sourceItemId: '', sourceUrl: '', title: 'Kindle Paperwhite', category: '',
  conditionNote: '', accessories: '',
  buyPrice: '200.00', buyShipping: '0.00', sellShipping: '0.00', targetProfit: '0.00', expectedPrice: '0.00',
  floorPrice: '240.00', status: 'pending_inspect', listedCookieId: '', listedItemId: '', boughtAt: 0, listedAt: 0, createdAt: 1, updatedAt: 2,
};

// savedSettings 是成本参数读取返回的服务端值，费率单位为万分比；四张筛选表与金额护栏均已设置。
const savedSettings: ResaleCostSettings = {
  platformFeeBps: 100, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00', pressureDays: 7,
  allowedCategories: ['平板电脑'], bannedBrandKeywords: ['苹果'], requireQualified: ['医疗器械'], virtualKeywords: ['充值卡'],
  maxBuyPrice: '500.00', minProfit: '20.00', updatedAt: 1_700_000_000,
};

// emptyPurchases 是空台账请求返回的稳定数据。
const emptyPurchases: ResalePurchase[] = [];

// advice7 是 7 号采购单的三档定价建议，行情区间不足时金额仍不低于冻结底价。
const advice7: ResalePricingAdvice = {
  purchaseId: 7,
  floorCents: 144330,
  listPriceCents: 159000,
  targetPriceCents: 150000,
  marketLowerCents: 0,
  marketUpperCents: 0,
  bandStatus: 'insufficient',
  notes: ['行情样本不足，仅按成本底价测算'],
};

// advice8 是 8 号采购单的三档定价建议，金额与 7 号明显不同以便验证按单隔离。
const advice8: ResalePricingAdvice = {
  purchaseId: 8,
  floorCents: 240000,
  listPriceCents: 260000,
  targetPriceCents: 255000,
  marketLowerCents: 230000,
  marketUpperCents: 280000,
  bandStatus: 'ok',
  notes: [],
};

// alertSpy 在页面仍调用原生弹窗时直接抛错，让回归立刻失败；页面提示已全部改为页内 role="status"。
let alertSpy: ReturnType<typeof vi.spyOn>;
// confirmSpy 在页面仍调用原生确认框时直接抛错，让回归立刻失败；删除确认已改为 role="alertdialog"。
let confirmSpy: ReturnType<typeof vi.spyOn>;

describe('ResaleLedger 页面组合行为', /* 当前测试组验证台账首屏、成本参数、筛选与编辑器流程。 */ () => {
  beforeEach(/* 当前回调重置接口替身与浏览器提示拦截。 */ () => {
    listMock.mockResolvedValue([listedPurchase, pendingPurchase]);
    getSettingsMock.mockResolvedValue(savedSettings);
    saveSettingsMock.mockResolvedValue(savedSettings);
    createMock.mockResolvedValue(listedPurchase);
    updateMock.mockResolvedValue(listedPurchase);
    deleteMock.mockResolvedValue();
    advisePricingMock.mockImplementation(/* adviseByPurchase 按采购单主键返回对应的三档建议。 */ async purchaseId => (purchaseId === 8 ? advice8 : advice7));
    alertSpy = vi.spyOn(window, 'alert').mockImplementation(/* alertStub 禁止页面使用原生弹窗，任何回归都直接抛错。 */ () => { throw new Error('禁止使用原生弹窗'); });
    confirmSpy = vi.spyOn(window, 'confirm').mockImplementation(/* confirmStub 禁止页面使用原生确认框，任何回归都直接抛错。 */ () => { throw new Error('禁止使用原生确认框'); });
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
    expect((screen.getByLabelText('单件买入上限（元）') as HTMLInputElement).value).toBe('500.00');
    expect((screen.getByLabelText('最低可接受毛利（元）') as HTMLInputElement).value).toBe('20.00');
    expect((screen.getByLabelText('类目白名单（每行或逗号分隔）') as HTMLTextAreaElement).value).toBe('平板电脑');
    expect((screen.getByLabelText('品牌黑名单关键词（每行或逗号分隔）') as HTMLTextAreaElement).value).toBe('苹果');
    expect((screen.getByLabelText('需资质类目关键词（每行或逗号分隔）') as HTMLTextAreaElement).value).toBe('医疗器械');
    expect((screen.getByLabelText('虚拟与服务关键词（每行或逗号分隔）') as HTMLTextAreaElement).value).toBe('充值卡');

    fireEvent.change(screen.getByLabelText('平台服务费率（万分比）'), { target: { value: '150' } });
    fireEvent.change(screen.getByLabelText('压货提醒阈值（天）'), { target: { value: '14' } });
    fireEvent.click(screen.getByRole('button', { name: '保存成本参数' }));

    await waitFor(/* saveAssertion 等待成本参数保存请求完成。 */ () => expect(saveSettingsMock).toHaveBeenCalledTimes(1));
    expect(saveSettingsMock.mock.calls[0][0]).toEqual({
      platformFeeBps: 150, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00', pressureDays: 14,
      allowedCategories: ['平板电脑'], bannedBrandKeywords: ['苹果'], requireQualified: ['医疗器械'], virtualKeywords: ['充值卡'],
      maxBuyPrice: '500.00', minProfit: '20.00',
    });
    await waitFor(/* closeAssertion 等待保存成功后收起面板。 */ () => expect(screen.queryByText('保存成本参数')).toBeNull());
  });

  test('未保存过成本参数时金额护栏展示空串而不是 0.00', /* 当前回调验证不限制的护栏不会被渲染成无法再清空的零元。 */ async () => {
    getSettingsMock.mockResolvedValue({ ...savedSettings, maxBuyPrice: '0.00', minProfit: '0.00', allowedCategories: [], bannedBrandKeywords: [], requireQualified: [], virtualKeywords: [] });
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待成本参数读取完成。 */ () => expect(getSettingsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '成本参数' }));
    expect((screen.getByLabelText('单件买入上限（元）') as HTMLInputElement).value).toBe('');
    expect((screen.getByLabelText('最低可接受毛利（元）') as HTMLInputElement).value).toBe('');
    expect((screen.getByLabelText('类目白名单（每行或逗号分隔）') as HTMLTextAreaElement).value).toBe('');

    fireEvent.click(screen.getByRole('button', { name: '保存成本参数' }));
    await waitFor(/* saveAssertion 等待成本参数保存请求完成。 */ () => expect(saveSettingsMock).toHaveBeenCalledTimes(1));
    expect(saveSettingsMock.mock.calls[0][0]).toMatchObject({ maxBuyPrice: '', minProfit: '', allowedCategories: [], bannedBrandKeywords: [], requireQualified: [], virtualKeywords: [] });
  });

  test('关键词表输入原文在提交时才解析且输入换行不会被归一化', /* 当前回调验证用户可以逐行输入而不被解析回写打断。 */ async () => {
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待成本参数读取完成。 */ () => expect(getSettingsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '成本参数' }));
    // categoryInput 是类目白名单输入框；输入过程中保留原文（包括换行与尾随逗号），不在按键时解析。
    const categoryInput = screen.getByLabelText('类目白名单（每行或逗号分隔）') as HTMLTextAreaElement;
    fireEvent.change(categoryInput, { target: { value: '平板电脑\n' } });
    expect(categoryInput.value).toBe('平板电脑\n');
    fireEvent.change(categoryInput, { target: { value: '平板电脑\n手机' } });
    expect(categoryInput.value).toBe('平板电脑\n手机');

    fireEvent.change(screen.getByLabelText('品牌黑名单关键词（每行或逗号分隔）'), { target: { value: '苹果, 华为， 苹果' } });
    fireEvent.click(screen.getByRole('button', { name: '保存成本参数' }));

    await waitFor(/* saveAssertion 等待成本参数保存请求完成。 */ () => expect(saveSettingsMock).toHaveBeenCalledTimes(1));
    expect(saveSettingsMock.mock.calls[0][0]).toMatchObject({ allowedCategories: ['平板电脑', '手机'], bannedBrandKeywords: ['苹果', '华为'] });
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

    await waitFor(/* noticeAssertion 等待保存失败提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('保存成本参数失败：平台服务费率与退货损耗率之和必须小于 100%'));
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

  test('标题为空时拦截保存并在编辑器浮窗内提示用户', /* 当前回调验证必填校验在发起请求前完成，且浮窗内触发的提示不会被遮罩盖住。 */ async () => {
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待首屏列表请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新建采购单' }));
    fireEvent.click(screen.getByRole('button', { name: '保存采购单' }));

    expect(screen.getByRole('status').textContent).toContain('请填写商品标题');
    // noticeInDialog 是提示节点所在的浮窗；提示必须渲染在浮窗内部，否则会被 fixed 遮罩盖住。
    const noticeInDialog = within(screen.getByRole('dialog')).getByRole('status');
    expect(noticeInDialog.textContent).toContain('请填写商品标题');
    expect(alertSpy).not.toHaveBeenCalled();
    expect(createMock).not.toHaveBeenCalled();
    expect(screen.getByRole('dialog')).toBeTruthy();
  });

  test('保存采购单失败时保留编辑器并提示原因', /* 当前回调验证服务端校验错误不会静默关闭编辑器。 */ async () => {
    createMock.mockRejectedValueOnce(new Error('买入价不能为空'));
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待首屏列表请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新建采购单' }));
    fireEvent.change(screen.getByLabelText('商品标题'), { target: { value: 'Kindle Paperwhite' } });
    fireEvent.click(screen.getByRole('button', { name: '保存采购单' }));

    await waitFor(/* noticeAssertion 等待保存失败提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('保存采购单失败：买入价不能为空'));
    // noticeInDialog 是提示节点所在的浮窗；服务端拒绝时提示必须仍在浮窗内可见。
    expect(within(screen.getByRole('dialog')).getByRole('status').textContent).toContain('保存采购单失败：买入价不能为空');
    expect(screen.getByRole('dialog')).toBeTruthy();
  });

  test('删除采购单需要确认框确认后才发起删除请求', /* 当前回调验证取消确认不会删除任何记录。 */ async () => {
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待首屏列表请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getAllByRole('button', { name: '删除' })[0]);
    // confirmDialog 是删除二次确认框；确认前不得发起任何删除请求。
    const confirmDialog = screen.getByRole('alertdialog');
    expect(confirmDialog.textContent).toContain('确定删除这条采购单吗？删除后无法恢复。');
    expect(deleteMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '取消' }));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(deleteMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getAllByRole('button', { name: '删除' })[0]);
    fireEvent.click(screen.getByRole('button', { name: '确认删除采购单' }));
    await waitFor(/* deleteAssertion 等待确认后的删除请求完成。 */ () => expect(deleteMock).toHaveBeenCalledWith(7, expect.anything()));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(confirmSpy).not.toHaveBeenCalled();
  });

  test('删除采购单失败时关闭确认框并提示原因', /* 当前回调验证确认框不会在请求失败后卡住页面。 */ async () => {
    deleteMock.mockRejectedValueOnce(new Error('采购单不存在'));
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待首屏列表请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getAllByRole('button', { name: '删除' })[0]);
    fireEvent.click(screen.getByRole('button', { name: '确认删除采购单' }));

    await waitFor(/* noticeAssertion 等待删除失败提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('删除采购单失败：采购单不存在'));
    expect(screen.queryByRole('alertdialog')).toBeNull();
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

  test('三档定价建议按采购单隔离展示，不会串卡或覆盖成本数据', /* 当前回调验证不同采购单的建议状态按主键隔离且不改变台账列表。 */ async () => {
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待台账与成本参数首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    // panel7 是 7 号采购单卡片内的三档定价建议面板，用于限定第一张卡的查询范围。
    const panel7 = screen.getByLabelText('三档定价建议 7');
    // panel8 是 8 号采购单卡片内的三档定价建议面板，用于限定第二张卡的查询范围。
    const panel8 = screen.getByLabelText('三档定价建议 8');
    fireEvent.click(within(panel7).getByRole('button', { name: '三档定价建议' }));
    await waitFor(/* advice7Assertion 等待 7 号建议渲染。 */ () => {
      expect(panel7.textContent).toContain('冻结底价：¥1443.30');
    });
    expect(panel7.textContent).toContain('挂牌价建议：¥1590.00');
    expect(panel7.textContent).toContain('心理成交价建议：¥1500.00');
    expect(panel7.textContent).not.toContain('¥2400.00');
    expect(panel8.textContent).not.toContain('冻结底价：¥1443.30');

    fireEvent.click(within(panel8).getByRole('button', { name: '三档定价建议' }));
    await waitFor(/* advice8Assertion 等待 8 号建议渲染。 */ () => {
      expect(panel8.textContent).toContain('冻结底价：¥2400.00');
    });
    expect(panel8.textContent).toContain('挂牌价建议：¥2600.00');
    expect(panel8.textContent).toContain('行情保守区间：¥2300.00 ~ ¥2800.00');
    expect(panel7.textContent).toContain('冻结底价：¥1443.30');
    expect(panel7.textContent).not.toContain('¥2400.00');
    expect(advisePricingMock.mock.calls.map(/* call 是一次定价建议调用参数列表。 */ call => call[0])).toEqual([7, 8]);
    expect(listMock).toHaveBeenCalledTimes(1);
  });

  test('默认隐藏已放弃采购单且本地开关切换不新增列表请求', /* 当前回调验证归档过滤不改变其他状态，也不会把可见性切换变成服务端查询。 */ async () => {
    // soldPurchase 是已成交采购单，任何归档开关状态下都必须保留。
    const soldPurchase: ResalePurchase = { ...listedPurchase, id: 71, title: '已成交采购单', status: 'sold' };
    // returnedPurchase 是已退货采购单，不属于默认隐藏的已放弃归档。
    const returnedPurchase: ResalePurchase = { ...listedPurchase, id: 72, title: '已退货采购单', status: 'returned' };
    // abandonedPurchase 是默认隐藏的已放弃采购单，用于验证开关的显示与再次隐藏。
    const abandonedPurchase: ResalePurchase = { ...listedPurchase, id: 73, title: '已放弃采购单标题', status: 'abandoned' };
    listMock.mockResolvedValue([soldPurchase, returnedPurchase, abandonedPurchase]);
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待三种状态的采购单完成首屏读取。 */ () => expect(screen.getByText('已成交采购单')).toBeTruthy());

    // abandonedVisibility 是已放弃采购单的本地可见性开关，初始必须未勾选。
    const abandonedVisibility = screen.getByLabelText('显示已放弃采购单') as HTMLInputElement;
    expect(abandonedVisibility.checked).toBe(false);
    expect(screen.getByText('已退货采购单')).toBeTruthy();
    expect(screen.queryByText('已放弃采购单标题')).toBeNull();
    expect(listMock).toHaveBeenCalledTimes(1);

    fireEvent.click(abandonedVisibility);
    expect(abandonedVisibility.checked).toBe(true);
    expect(screen.getByText('已放弃采购单标题')).toBeTruthy();
    expect(listMock).toHaveBeenCalledTimes(1);

    fireEvent.click(abandonedVisibility);
    expect(abandonedVisibility.checked).toBe(false);
    expect(screen.queryByText('已放弃采购单标题')).toBeNull();
    expect(screen.getByText('已成交采购单')).toBeTruthy();
    expect(screen.getByText('已退货采购单')).toBeTruthy();
    expect(listMock).toHaveBeenCalledTimes(1);
  });

  test('单张采购单定价建议失败只显示在该单面板内，不影响其他采购单', /* 当前回调验证错误状态按采购单主键隔离。 */ async () => {
    advisePricingMock
      .mockRejectedValueOnce(new Error('成本参数缺失'))
      .mockResolvedValueOnce(advice8);
    render(<ResaleLedger />);
    await waitFor(/* loadAssertion 等待台账与成本参数首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    // panel7 是先发起失败请求的采购单建议面板，用于核对错误只落在该面板内。
    const panel7 = screen.getByLabelText('三档定价建议 7');
    // panel8 是随后发起成功请求的采购单建议面板，用于核对它不受 7 号失败影响。
    const panel8 = screen.getByLabelText('三档定价建议 8');
    fireEvent.click(within(panel7).getByRole('button', { name: '三档定价建议' }));
    await waitFor(/* error7Assertion 等待 7 号失败原因出现。 */ () => {
      expect(panel7.textContent).toContain('成本参数缺失');
    });

    fireEvent.click(within(panel8).getByRole('button', { name: '三档定价建议' }));
    await waitFor(/* advice8Assertion 等待 8 号建议正常渲染。 */ () => {
      expect(panel8.textContent).toContain('挂牌价建议：¥2600.00');
    });
    expect(panel7.textContent).toContain('成本参数缺失');
    expect(panel8.textContent).not.toContain('成本参数缺失');
    expect(screen.queryByRole('alert')).toBeNull();
  });
});
