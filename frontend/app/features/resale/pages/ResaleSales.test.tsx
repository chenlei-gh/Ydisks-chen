// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import {
  addResaleReturn,
  listResalePurchases,
  listResaleReturns,
  listResaleSaleCandidates,
  listResaleSales,
  registerResaleSale,
} from '../api';
import { fetchResaleReconcileCases, fetchResaleReconcileSettings } from '../reconcileApi';
import type { ResalePurchase, ResaleReturn, ResaleSale, ResaleSaleCandidate } from '../types';
import { updateResaleReconcileCaseStatus } from '../reconcileApi';
import type { ResaleReconcileCase } from '../reconcileTypes';
import ResaleSales from './ResaleSales';

vi.mock('../api', /* resaleSalesApiMockFactory 提供成交与退货页面所需的全部接口替身。 */ () => ({
  addResaleReturn: vi.fn(),
  listResalePurchases: vi.fn(),
  listResaleReturns: vi.fn(),
  listResaleSaleCandidates: vi.fn(),
  listResaleSales: vi.fn(),
  registerResaleSale: vi.fn(),
}));

vi.mock('../reconcileApi', /* reconcileApiMockFactory 提供对账面板所需的开关、待办与状态更新替身。 */ () => ({
  fetchResaleDraftPricingSummaries: vi.fn(),
  fetchResaleReconcileCases: vi.fn(),
  fetchResaleReconcileSettings: vi.fn(),
  updateResaleReconcileCaseStatus: vi.fn(),
  updateResaleReconcileSettings: vi.fn(),
}));

// settingsMock 是自动对账开关读取替身。
const settingsMock = vi.mocked(fetchResaleReconcileSettings);
// reconcileCasesMock 是对账待办列表读取替身。
const reconcileCasesMock = vi.mocked(fetchResaleReconcileCases);
// updateCaseStatusMock 是对账待办结案替身。
const updateCaseStatusMock = vi.mocked(updateResaleReconcileCaseStatus);

// returnReconcileCase 是退款退货待核对样本，关联采购单 7 与销售单 41。
const returnReconcileCase: ResaleReconcileCase = {
  id: 3, caseType: 'return_reconcile', orderId: 'ord-3', cookieId: 'cookie-1', itemId: 'item-1', purchaseId: 7, saleId: 41,
  orderStatus: 'refund_success', amount: '180.00', reason: '退款成功但未找到对应退货记录', status: 'pending', createdAt: 1700000000, updatedAt: 1700000100,
};

// purchasesMock 是采购台账读取请求的可控替身；首屏只读它与销售单。
const purchasesMock = vi.mocked(listResalePurchases);
// candidatesMock 是候选订单读取请求的可控替身；只有切换采购单后才会被调用。
const candidatesMock = vi.mocked(listResaleSaleCandidates);
// salesMock 是销售单列表请求的可控替身。
const salesMock = vi.mocked(listResaleSales);
// returnsMock 是退货记录读取请求的可控替身；只有切换采购单后才会被调用。
const returnsMock = vi.mocked(listResaleReturns);
// registerSaleMock 是成交登记请求的可控替身。
const registerSaleMock = vi.mocked(registerResaleSale);
// addReturnMock 是退货登记请求的可控替身。
const addReturnMock = vi.mocked(addResaleReturn);

// listedPurchase 是已上架的采购单，是唯一能产生候选订单的状态；candidateId 为 0 表示手工建立。
const listedPurchase: ResalePurchase = {
  id: 7, candidateId: 0, sourceItemId: 'src-7', sourceUrl: 'https://example.invalid/item/7', title: 'iPad Pro 11 256G',
  category: '平板电脑', conditionNote: '几乎全新', accessories: '原装充电器',
  buyPrice: '1200.00', buyShipping: '0.00', sellShipping: '0.00', targetProfit: '0.00', expectedPrice: '1999.00', floorPrice: '1450.00',
  status: 'listed', listedCookieId: 'cookie-1', listedItemId: 'item-1', boughtAt: 0, listedAt: 1700000000, createdAt: 1, updatedAt: 2,
};

// okCandidate 是金额可解析且尚未登记的候选，是唯一允许登记成交的候选。
const okCandidate: ResaleSaleCandidate = {
  orderId: 'ord-1', cookieId: 'cookie-1', itemId: 'item-1', amount: '¥180.00', amountPrice: '180.00', amountValid: true,
  quantity: '1', orderStatus: 'pending_ship', buyerId: 'buyer-1', createdAt: '2026-01-01 10:00', paidAt: '2026-01-01 10:05', alreadyRegistered: false,
};

// invalidAmountCandidate 是金额无法解析的候选；它必须仍然展示并禁用登记按钮。
const invalidAmountCandidate: ResaleSaleCandidate = {
  ...okCandidate, orderId: 'ord-2', amount: '面议', amountPrice: '0.00', amountValid: false,
};

// registeredCandidate 是已登记过销售单的候选；它必须仍然展示并禁用登记按钮。
const registeredCandidate: ResaleSaleCandidate = {
  ...okCandidate, orderId: 'ord-3', alreadyRegistered: true,
};

// sale 是尚未退货的销售单，可作为卖出退货的指向对象。
const sale: ResaleSale = {
  id: 41, purchaseId: 7, orderId: 'ord-3', cookieId: 'cookie-1', itemId: 'item-1', amount: '180.00',
  quantity: '1', orderStatus: 'pending_ship', returned: false, soldAt: 1700000200, createdAt: 1, updatedAt: 2,
};

// returnedSale 是已登记过退货的销售单，不能重复登记退货。
const returnedSale: ResaleSale = {
  ...sale, id: 42, orderId: 'ord-4', returned: true,
};

// returnRecord 是买入退款记录；买入退款不指向销售单，因此销售单主键恒为 0。
const returnRecord: ResaleReturn = {
  id: 51, purchaseId: 7, saleId: 0, kind: 'buy_refund', responsibility: 'seller', refund: '1200.00', actualLoss: '15.00',
  note: '卖家同意退款', occurredAt: 1700000300, createdAt: 1,
};

// alertSpy 在页面仍调用原生弹窗时直接抛错，让回归立刻失败；页面提示已全部改为页内 role="status"。
let alertSpy: ReturnType<typeof vi.spyOn>;

describe('ResaleSales 页面组合行为', /* 当前测试组验证成交与退货页面的首屏读取、采购单切换、候选禁用规则与两套登记校验。 */ () => {
  beforeEach(/* 当前回调重置接口替身与浏览器提示拦截。 */ () => {
    purchasesMock.mockResolvedValue([listedPurchase]);
    candidatesMock.mockResolvedValue([okCandidate, invalidAmountCandidate, registeredCandidate]);
    salesMock.mockResolvedValue([sale, returnedSale]);
    returnsMock.mockResolvedValue([returnRecord]);
    registerSaleMock.mockResolvedValue(sale);
    addReturnMock.mockResolvedValue(returnRecord);
    settingsMock.mockResolvedValue(false);
    reconcileCasesMock.mockResolvedValue([]);
    updateCaseStatusMock.mockResolvedValue({ ...returnReconcileCase, status: 'resolved' });
    alertSpy = vi.spyOn(window, 'alert').mockImplementation(/* alertStub 禁止页面使用原生弹窗，任何回归都直接抛错。 */ () => { throw new Error('禁止使用原生弹窗'); });
  });

  afterEach(/* 当前回调清理页面 DOM、替身与提示拦截。 */ () => {
    cleanup();
    vi.restoreAllMocks();
    vi.resetAllMocks();
  });

  test('首屏只读取采购台账与销售单，不读取候选与退货', /* 当前回调验证挂载不会产生依赖未选采购单的读取。 */ async () => {
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await waitFor(/* salesAssertion 等待销售单首屏请求完成。 */ () => expect(salesMock).toHaveBeenCalledTimes(1));

    expect(candidatesMock).not.toHaveBeenCalled();
    expect(returnsMock).not.toHaveBeenCalled();
    expect(screen.getByText('成交与退货')).toBeTruthy();
    await waitFor(/* emptyAssertion 等待未选采购单的空态出现。 */ () => expect(screen.getByText('请先在上方选择要登记成交的采购单。')).toBeTruthy());
  });

  test('切换采购单按新主键各读取一次候选与退货', /* 当前回调验证两个读取同时发起且只发一次。 */ async () => {
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* candidatesAssertion 等待候选订单读取完成。 */ () => expect(candidatesMock).toHaveBeenCalledTimes(1));
    await waitFor(/* returnsAssertion 等待退货记录读取完成。 */ () => expect(returnsMock).toHaveBeenCalledTimes(1));
    expect(candidatesMock).toHaveBeenCalledWith(7, expect.anything());
    expect(returnsMock).toHaveBeenCalledWith(7, expect.anything());
  });

  test('金额无法解析的候选保留展示但登记按钮被禁用', /* 当前回调验证隐藏候选会让使用者以为订单丢了，因此必须禁用而不是隐藏。 */ async () => {
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* cardAssertion 等待候选卡片渲染。 */ () => expect(screen.getByText('订单 ord-2')).toBeTruthy());

    // reasonText 是该候选被禁用的可见原因；它证明卡片没有被隐藏。
    const reasonText = screen.getByText('订单金额无法解析，不能登记成交');
    // invalidCard 是金额不可解析候选所在的卡片容器。
    const invalidCard = reasonText.closest('article');
    expect(invalidCard).not.toBeNull();
    // invalidButton 是该卡片内仍然可见的登记按钮。
    const invalidButton = within(invalidCard as HTMLElement).getByRole('button', { name: '登记成交' });
    expect((invalidButton as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText('金额无法解析')).toBeTruthy();

    fireEvent.click(invalidButton);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(registerSaleMock).not.toHaveBeenCalled();
  });

  test('已登记过的候选保留展示但登记按钮被禁用', /* 当前回调验证已入账的订单不会被重复登记。 */ async () => {
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* cardAssertion 等待候选卡片渲染。 */ () => expect(screen.getByText('订单 ord-3')).toBeTruthy());

    // reasonText 是该候选被禁用的可见原因。
    const reasonText = screen.getByText('该订单已登记过销售单');
    // registeredCard 是已登记候选所在的卡片容器。
    const registeredCard = reasonText.closest('article');
    expect(registeredCard).not.toBeNull();
    // registeredButton 是该卡片内仍然可见的登记按钮。
    const registeredButton = within(registeredCard as HTMLElement).getByRole('button', { name: '登记成交' });
    expect((registeredButton as HTMLButtonElement).disabled).toBe(true);

    fireEvent.click(registeredButton);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(registerSaleMock).not.toHaveBeenCalled();
  });

  test('可登记候选打开浮窗并只提交订单标识与成交时间', /* 当前回调验证成交金额、数量与状态无法由页面指定。 */ async () => {
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* cardAssertion 等待候选卡片渲染。 */ () => expect(screen.getByText('订单 ord-1')).toBeTruthy());

    // okCard 是可登记候选所在的卡片容器。
    const okCard = screen.getByText('订单 ord-1').closest('article');
    // okButton 是该卡片内可用的登记按钮。
    const okButton = within(okCard as HTMLElement).getByRole('button', { name: '登记成交' });
    expect((okButton as HTMLButtonElement).disabled).toBe(false);
    fireEvent.click(okButton);

    // dialog 是成交登记浮窗。
    const dialog = screen.getByRole('dialog');
    expect(within(dialog).getByText('ord-1')).toBeTruthy();
    fireEvent.click(within(dialog).getByRole('button', { name: '提交销售单' }));

    await waitFor(/* registerAssertion 等待成交登记请求完成。 */ () => expect(registerSaleMock).toHaveBeenCalledTimes(1));
    expect(registerSaleMock).toHaveBeenCalledWith(7, { orderId: 'ord-1', soldAt: 0 }, expect.anything());
    await waitFor(/* closedAssertion 等待浮窗收起。 */ () => expect(screen.queryByRole('dialog')).toBeNull());
    // successNotice 是登记成功后的页内提示；浮窗已关闭，提示必须回到页面顶部。
    expect(screen.getByRole('status').textContent).toContain('已登记销售单');
  });

  test('未选择采购单时拦截新增退货并提示用户', /* 当前回调验证凭空写一条退货记录在发起请求前被拦住。 */ async () => {
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增退货记录' }));
    expect(screen.getByRole('status').textContent).toContain('请先选择要登记退货的采购单');
    expect(alertSpy).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(addReturnMock).not.toHaveBeenCalled();
  });

  test('卖出退货未指定销售单时被拦截并提示用户', /* 当前回调验证卖出退货必须指向一条具体销售单。 */ async () => {
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* returnsAssertion 等待退货记录读取完成。 */ () => expect(returnsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增退货记录' }));
    // dialog 是退货登记浮窗。
    const dialog = screen.getByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText('退货类型'), { target: { value: 'sell_return' } });
    fireEvent.change(within(dialog).getByLabelText('责任方'), { target: { value: 'buyer' } });
    fireEvent.click(within(dialog).getByRole('button', { name: '提交退货记录' }));

    expect(within(dialog).getByRole('status').textContent).toContain('卖出退货必须指定销售单');
    expect(alertSpy).not.toHaveBeenCalled();
    expect(addReturnMock).not.toHaveBeenCalled();
  });

  test('买入退款隐藏销售单下拉且提交时销售单主键恒为零', /* 当前回调验证买入退款没有销售单可指向，页面不得提供该入口。 */ async () => {
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* returnsAssertion 等待退货记录读取完成。 */ () => expect(returnsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增退货记录' }));
    // dialog 是退货登记浮窗。
    const dialog = screen.getByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText('退货类型'), { target: { value: 'sell_return' } });
    expect(within(dialog).getByLabelText('退货指向的销售单')).toBeTruthy();

    fireEvent.change(within(dialog).getByLabelText('退货类型'), { target: { value: 'buy_refund' } });
    expect(within(dialog).queryByLabelText('退货指向的销售单')).toBeNull();

    fireEvent.change(within(dialog).getByLabelText('责任方'), { target: { value: 'seller' } });
    fireEvent.change(within(dialog).getByLabelText('退款金额（元）'), { target: { value: '1200.00' } });
    fireEvent.change(within(dialog).getByLabelText('实际损失（元）'), { target: { value: '15.00' } });
    fireEvent.click(within(dialog).getByRole('button', { name: '提交退货记录' }));

    await waitFor(/* addAssertion 等待退货登记请求完成。 */ () => expect(addReturnMock).toHaveBeenCalledTimes(1));
    expect(addReturnMock).toHaveBeenCalledWith(7, expect.objectContaining({ saleId: 0, kind: 'buy_refund', responsibility: 'seller' }), expect.anything());
    // successNotice 是登记成功后的页内提示；浮窗已关闭，提示必须回到页面顶部。
    expect(screen.getByRole('status').textContent).toContain('已登记退货记录');
  });

  test('未选择退货类型与责任方时依次拦截并提示用户', /* 当前回调验证空串绝不静默写成任何一种取值。 */ async () => {
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* returnsAssertion 等待退货记录读取完成。 */ () => expect(returnsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增退货记录' }));
    // dialog 是退货登记浮窗。
    const dialog = screen.getByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: '提交退货记录' }));
    expect(within(dialog).getByRole('status').textContent).toContain('请先选择退货类型');

    fireEvent.change(within(dialog).getByLabelText('退货类型'), { target: { value: 'buy_refund' } });
    fireEvent.click(within(dialog).getByRole('button', { name: '提交退货记录' }));
    expect(within(dialog).getByRole('status').textContent).toContain('请先选择责任方');
    expect(alertSpy).not.toHaveBeenCalled();
    expect(addReturnMock).not.toHaveBeenCalled();
  });

  test('退货说明超长时拦截提交并提示用户', /* 当前回调验证字符上限校验在发起请求前完成。 */ async () => {
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* returnsAssertion 等待退货记录读取完成。 */ () => expect(returnsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增退货记录' }));
    // dialog 是退货登记浮窗。
    const dialog = screen.getByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText('退货类型'), { target: { value: 'buy_refund' } });
    fireEvent.change(within(dialog).getByLabelText('责任方'), { target: { value: 'seller' } });
    fireEvent.change(within(dialog).getByLabelText('退货说明'), { target: { value: 'a'.repeat(2001) } });
    fireEvent.click(within(dialog).getByRole('button', { name: '提交退货记录' }));

    expect(within(dialog).getByRole('status').textContent).toContain('退货说明超过 2000 字符上限，请删减后再提交');
    expect(alertSpy).not.toHaveBeenCalled();
    expect(addReturnMock).not.toHaveBeenCalled();
  });

  test('卖出退货下拉只列出该采购单尚未退货的销售单', /* 当前回调验证已退货的销售单不能被重复登记退货。 */ async () => {
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* returnsAssertion 等待退货记录读取完成。 */ () => expect(returnsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增退货记录' }));
    // dialog 是退货登记浮窗。
    const dialog = screen.getByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText('退货类型'), { target: { value: 'sell_return' } });

    // saleOptions 是销售单下拉中的可选项文本。
    const saleOptions = within(within(dialog).getByLabelText('退货指向的销售单')).getAllByRole('option').map(/* option 是下拉中的单个可选项。 */ option => option.textContent);
    expect(saleOptions).toContain('销售单 #41 · 订单 ord-3 · ¥180.00');
    expect(saleOptions.some(/* option 是下拉中的单个可选项。 */ option => option?.includes('销售单 #42'))).toBe(false);
  });

  test('登记成交成功后刷新候选、退货与销售单三份列表', /* 当前回调验证变更后的唯一刷新覆盖三份受影响列表。 */ async () => {
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* candidatesAssertion 等待候选订单读取完成。 */ () => expect(candidatesMock).toHaveBeenCalledTimes(1));

    // okCard 是可登记候选所在的卡片容器。
    const okCard = screen.getByText('订单 ord-1').closest('article');
    fireEvent.click(within(okCard as HTMLElement).getByRole('button', { name: '登记成交' }));
    // dialog 是成交登记浮窗。
    const dialog = screen.getByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: '提交销售单' }));

    await waitFor(/* refreshAssertion 等待变更后的三份刷新完成。 */ () => expect(candidatesMock).toHaveBeenCalledTimes(2));
    expect(returnsMock).toHaveBeenCalledTimes(2);
    expect(salesMock).toHaveBeenCalledTimes(2);
  });

  test('登记成交失败时保留浮窗内容并提示原因', /* 当前回调验证服务端拒绝不会静默丢弃用户输入。 */ async () => {
    registerSaleMock.mockRejectedValueOnce(new Error('订单不属于该采购单的上架账号与商品'));
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* candidatesAssertion 等待候选订单读取完成。 */ () => expect(candidatesMock).toHaveBeenCalledTimes(1));

    // okCard 是可登记候选所在的卡片容器。
    const okCard = screen.getByText('订单 ord-1').closest('article');
    fireEvent.click(within(okCard as HTMLElement).getByRole('button', { name: '登记成交' }));
    // dialog 是成交登记浮窗。
    const dialog = screen.getByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: '提交销售单' }));

    await waitFor(/* noticeAssertion 等待登记失败提示出现在浮窗内。 */ () => expect(within(dialog).getByRole('status').textContent).toContain('登记销售单失败：订单不属于该采购单的上架账号与商品'));
    expect(alertSpy).not.toHaveBeenCalled();
    expect(screen.getByRole('dialog')).toBeTruthy();
    expect(candidatesMock).toHaveBeenCalledTimes(1);
  });

  test('取消浮窗后丢弃输入且不发起任何登记请求', /* 当前回调验证取消不会产生副作用且下次打开是空白草稿。 */ async () => {
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* returnsAssertion 等待退货记录读取完成。 */ () => expect(returnsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增退货记录' }));
    // dialog 是退货登记浮窗。
    const dialog = screen.getByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText('退货说明'), { target: { value: '买家拒收' } });
    fireEvent.click(within(dialog).getByRole('button', { name: '取消' }));
    expect(screen.queryByRole('dialog')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '新增退货记录' }));
    // reopenedDialog 是重新打开的退货登记浮窗。
    const reopenedDialog = screen.getByRole('dialog');
    expect((within(reopenedDialog).getByLabelText('退货说明') as HTMLTextAreaElement).value).toBe('');
    expect(addReturnMock).not.toHaveBeenCalled();
  });

  test('销售单与退货记录按已退货状态和退货类型渲染', /* 当前回调验证空值回落到兜底文案而不是渲染成空白。 */ async () => {
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* returnsAssertion 等待退货记录读取完成。 */ () => expect(returnsMock).toHaveBeenCalledTimes(1));

    expect(screen.getByText('销售单 #41')).toBeTruthy();
    expect(screen.getByText('销售单 #42')).toBeTruthy();
    expect(screen.getAllByText('未退货')).toHaveLength(1);
    expect(screen.getAllByText('已退货')).toHaveLength(1);
    expect(screen.getByText('退货记录 #51')).toBeTruthy();
    expect(screen.getByText('买入退款 · 不指向销售单')).toBeTruthy();
    expect(screen.getByText('责任方：卖家')).toBeTruthy();
    expect(screen.getByText('说明：卖家同意退款')).toBeTruthy();
  });

  test('候选卡片在平台未给出数量、时间与买家时回落到兜底文案', /* 当前回调验证订单原文缺失不会被渲染成零值或空行。 */ async () => {
    candidatesMock.mockResolvedValue([{ ...okCandidate, quantity: '', createdAt: '', paidAt: '', buyerId: '', amount: '' }]);
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* cardAssertion 等待候选卡片渲染。 */ () => expect(screen.getByText('订单 ord-1')).toBeTruthy());

    expect(screen.getByText('平台未给出数量')).toBeTruthy();
    expect(screen.getAllByText('平台未给出时间')).toHaveLength(2);
    expect(screen.getByText('平台未给出买家')).toBeTruthy();
    expect(screen.getByText('金额原文（仅供人工核对）：平台未给出金额原文')).toBeTruthy();
  });

  test('选定采购单但没有候选与退货时展示各自空态', /* 当前回调验证空列表不会被当成加载失败。 */ async () => {
    candidatesMock.mockResolvedValue([]);
    returnsMock.mockResolvedValue([]);
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* emptyAssertion 等待候选空态出现。 */ () => expect(screen.getByText('该采购单名下没有可登记的候选订单。')).toBeTruthy());
    expect(screen.getByText('该采购单还没有退货对账记录。')).toBeTruthy();
  });

  test('采购台账读取失败时展示错误横幅而不是静默空白', /* 当前回调验证首屏失败可被用户看到。 */ async () => {
    purchasesMock.mockRejectedValueOnce(new Error('台账读取失败'));
    render(<ResaleSales />);

    await waitFor(/* errorAssertion 等待错误横幅出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('台账读取失败'));
  });

  test('对账项按单预填退货后保存只登记一次并以 resolved 结案', /* 当前回调验证预填、登记与结案的完整链路。 */ async () => {
    reconcileCasesMock.mockResolvedValue([returnReconcileCase]);
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await waitFor(/* reconcileAssertion 等待对账待办渲染。 */ () => expect(screen.getByText('退款退货待核对')).toBeTruthy());

    fireEvent.click(screen.getByRole('button', { name: '按此单预填退货' }));
    await waitFor(/* dialogAssertion 等待退货浮窗打开。 */ () => expect(screen.getByRole('dialog')).toBeTruthy());
    // dialog 是预填后的退货登记浮窗。
    const dialog = screen.getByRole('dialog');
    expect(candidatesMock).toHaveBeenCalledWith(7, expect.anything());
    expect((within(dialog).getByLabelText('退款金额（元）') as HTMLInputElement).value).toBe('0.00');
    expect((within(dialog).getByLabelText('退货说明') as HTMLTextAreaElement).value).toContain('ord-3');
    expect((within(dialog).getByLabelText('退货类型') as HTMLSelectElement).value).toBe('sell_return');
    expect((within(dialog).getByLabelText('退货指向的销售单') as HTMLSelectElement).value).toBe('41');

    fireEvent.change(within(dialog).getByLabelText('责任方'), { target: { value: 'buyer' } });
    fireEvent.click(within(dialog).getByRole('button', { name: '提交退货记录' }));

    await waitFor(/* settleAssertion 等待退货登记与对账结案完成。 */ () => expect(updateCaseStatusMock).toHaveBeenCalledWith(3, 'resolved'));
    expect(addReturnMock).toHaveBeenCalledTimes(1);
    expect(addReturnMock).toHaveBeenCalledWith(7, expect.objectContaining({ saleId: 41, kind: 'sell_return', refund: '0.00', note: '关联订单 ord-3 退款对账' }), expect.anything());
    await waitFor(/* closedAssertion 等待浮窗收起。 */ () => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(/* refreshAssertion 等待对账面板刷新。 */ () => expect(reconcileCasesMock).toHaveBeenCalledTimes(2));
    expect(screen.queryByText('退货已登记，但对账项结案失败，请手动结案')).toBeNull();
  });

  test('结案失败时提示手动结案、浮窗保持关闭且不重复登记退货', /* 当前回调验证结案失败不推翻已成功的退货登记。 */ async () => {
    reconcileCasesMock.mockResolvedValue([returnReconcileCase]);
    updateCaseStatusMock.mockRejectedValue(new Error('结案失败'));
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await waitFor(/* reconcileAssertion 等待对账待办渲染。 */ () => expect(screen.getByText('退款退货待核对')).toBeTruthy());

    fireEvent.click(screen.getByRole('button', { name: '按此单预填退货' }));
    // dialog 是预填后的退货登记浮窗。
    const dialog = await screen.findByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText('责任方'), { target: { value: 'buyer' } });
    fireEvent.click(within(dialog).getByRole('button', { name: '提交退货记录' }));

    await waitFor(/* failAssertion 等待结案失败提示出现。 */ () => expect(screen.getByText('退货已登记，但对账项结案失败，请手动结案')).toBeTruthy());
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(addReturnMock).toHaveBeenCalledTimes(1);
    expect(updateCaseStatusMock).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('status').textContent).toContain('已登记退货记录');
  });

  test('手工新增退货并保存时不调用对账结案', /* 当前回调验证手工登记与对账待办解除关联。 */ async () => {
    reconcileCasesMock.mockResolvedValue([returnReconcileCase]);
    render(<ResaleSales />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await waitFor(/* reconcileAssertion 等待对账待办渲染。 */ () => expect(screen.getByText('退款退货待核对')).toBeTruthy());

    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* returnsAssertion 等待退货记录读取完成。 */ () => expect(returnsMock).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: '新增退货记录' }));
    // dialog 是手工打开的退货登记浮窗。
    const dialog = screen.getByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText('退货类型'), { target: { value: 'sell_return' } });
    fireEvent.change(within(dialog).getByLabelText('责任方'), { target: { value: 'buyer' } });
    fireEvent.change(within(dialog).getByLabelText('退货指向的销售单'), { target: { value: '41' } });
    fireEvent.click(within(dialog).getByRole('button', { name: '提交退货记录' }));

    await waitFor(/* addAssertion 等待退货登记完成。 */ () => expect(addReturnMock).toHaveBeenCalledTimes(1));
    await waitFor(/* closedAssertion 等待浮窗收起。 */ () => expect(screen.queryByRole('dialog')).toBeNull());
    expect(updateCaseStatusMock).not.toHaveBeenCalled();
    expect(screen.getByRole('status').textContent).toContain('已登记退货记录');
  });
});
