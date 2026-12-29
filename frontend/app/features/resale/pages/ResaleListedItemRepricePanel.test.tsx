// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { ApiError } from '../../../../shared/http/client';
import { listResaleDrafts, repriceResaleListedItem } from '../api';
import type { ResaleDraft, ResaleListedItemRepriceResult } from '../types';
import {
  RESALE_LISTED_ITEM_PANEL_CLOSE,
  RESALE_LISTED_ITEM_REPRICE_APPLIED,
  RESALE_LISTED_ITEM_REPRICE_APPLIED_PRICE,
  RESALE_LISTED_ITEM_REPRICE_BEFORE,
  RESALE_LISTED_ITEM_REPRICE_CHECKING,
  RESALE_LISTED_ITEM_REPRICE_CIRCUIT_OPEN,
  RESALE_LISTED_ITEM_REPRICE_CONFIRM_CANCEL,
  RESALE_LISTED_ITEM_REPRICE_CONFIRM_LABEL,
  RESALE_LISTED_ITEM_REPRICE_CONFIRM_TITLE,
  RESALE_LISTED_ITEM_REPRICE_FLOOR,
  RESALE_LISTED_ITEM_REPRICE_HAS_DRAFT,
  RESALE_LISTED_ITEM_REPRICE_NOT_APPLIED,
  RESALE_LISTED_ITEM_REPRICE_PANEL_TITLE,
  RESALE_LISTED_ITEM_REPRICE_PRICE_INVALID,
  RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL,
  RESALE_LISTED_ITEM_REPRICE_RATE_LIMITED,
  RESALE_LISTED_ITEM_REPRICE_SKIPPED,
  RESALE_LISTED_ITEM_REPRICE_SUBMIT,
  RESALE_LISTED_ITEM_REPRICE_TARGET_PREFIX,
  RESALE_REPRICE_SHARED_QUOTA_NOTE,
} from '../types';
import ResaleListedItemRepricePanel from './ResaleListedItemRepricePanel';

vi.mock('../api', /* apiMockFactory 提供转卖 Hook 在模块顶层引用的全部接口替身，避免未覆盖的名字在使用点抛错。 */ () => ({
  addResaleCandidate: vi.fn(),
  addResaleInspection: vi.fn(),
  addResaleReturn: vi.fn(),
  adoptResaleListedItem: vi.fn(),
  createPurchaseFromCandidate: vi.fn(),
  createResaleDraft: vi.fn(),
  createResalePurchase: vi.fn(),
  deleteResaleCandidate: vi.fn(),
  deleteResaleDraft: vi.fn(),
  deleteResalePurchase: vi.fn(),
  delistResaleDraft: vi.fn(),
  getLatestResaleInspection: vi.fn(),
  getResaleCostSettings: vi.fn(),
  listResaleAccountOptions: vi.fn(),
  listResaleCandidates: vi.fn(),
  listResaleDrafts: vi.fn(),
  listResaleInspections: vi.fn(),
  listResaleListedItems: vi.fn(),
  listResalePressures: vi.fn(),
  listResalePurchases: vi.fn(),
  listResaleRepriceEvents: vi.fn(),
  listResaleReturns: vi.fn(),
  listResaleSaleCandidates: vi.fn(),
  listResaleSales: vi.fn(),
  promoteSampleToCandidate: vi.fn(),
  publishResaleDraft: vi.fn(),
  recommendDraftCategory: vi.fn(),
  registerResaleSale: vi.fn(),
  repriceResaleDraft: vi.fn(),
  repriceResaleListedItem: vi.fn(),
  saveResaleCostSettings: vi.fn(),
  screenResaleCandidate: vi.fn(),
  screenResaleCandidatesBatch: vi.fn(),
  searchResaleMarket: vi.fn(),
  summarizeResaleProfits: vi.fn(),
  updateResaleCandidateDecision: vi.fn(),
  updateResaleCandidateResaleFloor: vi.fn(),
  updateResaleDraft: vi.fn(),
  updateResalePurchase: vi.fn(),
}));

// draftsMock 是本地草稿表读取的可控替身；该读取零平台请求，只用于判断采购单是否已被草稿占用。
const draftsMock = vi.mocked(listResaleDrafts);
// repriceMock 是老商品改价请求的可控替身；一次调用恰好对应一次平台改价请求。
const repriceMock = vi.mocked(repriceResaleListedItem);
// closeSpy 记录使用者关闭面板的次数；改价失败时面板必须保持打开。
const closeSpy = vi.fn();

// TARGET_PURCHASE_ID 是本面板服务的已接入采购单主键；面板一次只服务这一张单，不提供批量或列表改价。
const TARGET_PURCHASE_ID = 3;
// OTHER_PURCHASE_ID 是另一张已接入采购单主键，用于验证切换目标时清空输入并重新核对。
const OTHER_PURCHASE_ID = 4;
// TARGET_PRICE 是合法目标价原文，单位为元。
const TARGET_PRICE = '152.10';

// otherPurchaseDraft 是与目标采购单无关的上架草稿；它的存在不会阻断老商品改价。
const otherPurchaseDraft: ResaleDraft = {
  id: 51, purchaseId: 9, listedCookieId: 'cookie-1', title: '无关草稿', description: '自用闲置',
  price: '199.00', originalPrice: '0.00', quantity: 1, postageMode: 'free', postage: '0.00', location: null,
  catId: 'cat-1', catName: '家居日用', channelCatId: 'channel-1', tbCatId: '', imageIds: [7],
  status: 'published', publishedItemId: 'item-7777', publishedItemUrl: '', writeDegradedReason: '', createdAt: 1, updatedAt: 2, delistedAtUnix: 0,
};

// occupyingDraft 是占用目标采购单的上架草稿；出现它时改价必须改走草稿页，本面板不提供任何绕过入口。
const occupyingDraft: ResaleDraft = { ...otherPurchaseDraft, id: 52, purchaseId: TARGET_PURCHASE_ID, title: '占用目标采购单的草稿' };

// appliedResult 是一次改价已生效的直接结论；三个金额都是服务端给出的元字符串，页面不重算。
const appliedResult: ResaleListedItemRepriceResult = {
  purchaseId: TARGET_PURCHASE_ID, beforePrice: '169.00', appliedPrice: '152.10', floorPrice: '110.00', skipped: false,
  reason: '已向平台发出恰好一次改价请求并取得成功回执',
};

// skippedResult 是被本地闸门拦下的结论；平台零请求，两个价格都不是新平台事实。
const skippedResult: ResaleListedItemRepriceResult = {
  purchaseId: TARGET_PURCHASE_ID, beforePrice: '0.00', appliedPrice: '0.00', floorPrice: '110.00', skipped: true,
  reason: '距上次平台改价不足最小间隔，未发起平台改价',
};

// notAppliedResult 是平台没有确认新生效价的结论；"0.00" 表示价格未生效，绝不等于零元。
const notAppliedResult: ResaleListedItemRepriceResult = {
  purchaseId: TARGET_PURCHASE_ID, beforePrice: '169.00', appliedPrice: '0.00', floorPrice: '110.00', skipped: false,
  reason: '平台回执未确认新生效价，禁止自动重放',
};

// mountPanel 挂载老商品改价面板并等待草稿占用核对完成；返回后即可开始用户交互。
const mountPanel = async (purchaseId: number = TARGET_PURCHASE_ID): Promise<void> => {
  render(<ResaleListedItemRepricePanel purchaseId={purchaseId} onClose={closeSpy} />);
  await waitFor(/* verifyAssertion 等待草稿占用核对读取完成。 */ () => expect(screen.getByLabelText(RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL)).toBeTruthy());
};

// typeTargetPrice 填写目标价原文；输入本身不发起任何平台请求。
const typeTargetPrice = (price: string): void => {
  fireEvent.change(screen.getByLabelText(RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL), { target: { value: price } });
};

// openConfirmDialog 点击提交按钮打开二次确认框；打开本身不得发起任何平台请求。
const openConfirmDialog = (): void => {
  fireEvent.click(screen.getByRole('button', { name: RESALE_LISTED_ITEM_REPRICE_SUBMIT }));
};

// confirmReprice 点击确认框里的确认按钮；这是唯一会发起平台改价请求的用户动作。
const confirmReprice = (): void => {
  fireEvent.click(screen.getByRole('button', { name: RESALE_LISTED_ITEM_REPRICE_CONFIRM_LABEL }));
};

describe('ResaleListedItemRepricePanel 老商品改价行为', /* 当前测试组验证草稿占用核对、二次确认、零请求闸门、价格未生效与失败提示可区分。 */ () => {
  beforeEach(/* 当前回调重置全部替身与回调计数，再装上默认的成功实现。 */ () => {
    vi.resetAllMocks();
    draftsMock.mockResolvedValue([otherPurchaseDraft]);
    repriceMock.mockResolvedValue(appliedResult);
  });

  afterEach(/* 当前回调卸载面板 DOM，避免上一条用例的节点影响下一条查询。 */ () => {
    cleanup();
  });

  test('核对完成且无草稿占用时展示改价入口与共用配额说明', /* 当前回调验证核对是改价入口的前置条件。 */ async () => {
    await mountPanel();

    expect(draftsMock).toHaveBeenCalledTimes(1);
    expect(screen.getByText(RESALE_REPRICE_SHARED_QUOTA_NOTE)).toBeTruthy();
    expect(screen.getByText(`${RESALE_LISTED_ITEM_REPRICE_PANEL_TITLE}（${RESALE_LISTED_ITEM_REPRICE_TARGET_PREFIX}${TARGET_PURCHASE_ID}）`)).toBeTruthy();
    expect(screen.getByLabelText(RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL)).toBeTruthy();
    expect(repriceMock).not.toHaveBeenCalled();
  });

  test('核对进行中展示核对提示且不提供改价入口', /* 当前回调验证未核对完成时不得放行真实平台改价。 */ async () => {
    // settleVerification 控制本次核对的完成时机，用于制造核对中状态。
    let settleVerification: (value: ResaleDraft[]) => void = () => undefined;
    // pendingVerification 是挂起中的草稿核对，用于验证核对中文案。
    const pendingVerification = new Promise<ResaleDraft[]>(/* executor 把完成回调交给测试控制。 */ resolve => { settleVerification = resolve; });
    draftsMock.mockReturnValueOnce(pendingVerification);

    render(<ResaleListedItemRepricePanel purchaseId={TARGET_PURCHASE_ID} onClose={closeSpy} />);

    expect(screen.getByText(RESALE_LISTED_ITEM_REPRICE_CHECKING)).toBeTruthy();
    expect(screen.queryByLabelText(RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL)).toBeNull();
    expect(screen.queryByRole('button', { name: RESALE_LISTED_ITEM_REPRICE_SUBMIT })).toBeNull();
    expect(repriceMock).not.toHaveBeenCalled();

    // 本次核对在 act 内结算，避免结算后的状态更新落在 act 之外而产生告警。
    await act(/* settleScope 在 act 内完成核对并等待挂起承诺结束。 */ async () => {
      settleVerification([]);
      await pendingVerification;
    });
    // settledAssertion 等待核对结算后改价入口出现；改价入口只能在核对成功后才渲染。
    await waitFor(/* settledAssertion 等待核对结算后改价入口出现。 */ () => expect(screen.getByLabelText(RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL)).toBeTruthy());
    expect(screen.queryByText(RESALE_LISTED_ITEM_REPRICE_CHECKING)).toBeNull();
    expect(repriceMock).not.toHaveBeenCalled();
  });

  test('采购单已有上架草稿时阻断改价且不提供任何绕过入口', /* 当前回调验证同一商品不得走两条语义不同的改价路径。 */ async () => {
    draftsMock.mockResolvedValue([occupyingDraft]);

    render(<ResaleListedItemRepricePanel purchaseId={TARGET_PURCHASE_ID} onClose={closeSpy} />);
    await waitFor(/* blockedAssertion 等待阻断文案出现。 */ () => expect(screen.getByText(RESALE_LISTED_ITEM_REPRICE_HAS_DRAFT)).toBeTruthy());

    expect(screen.queryByLabelText(RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL)).toBeNull();
    expect(screen.queryByRole('button', { name: RESALE_LISTED_ITEM_REPRICE_SUBMIT })).toBeNull();
    expect(repriceMock).not.toHaveBeenCalled();
  });

  test('核对失败时撤回改价入口且零平台请求', /* 当前回调验证没核对就放行等于在未知占用状态下发起真实改价。 */ async () => {
    draftsMock.mockRejectedValueOnce(new Error('草稿列表读取失败'));

    render(<ResaleListedItemRepricePanel purchaseId={TARGET_PURCHASE_ID} onClose={closeSpy} />);
    await waitFor(/* errorAssertion 等待核对失败文案出现。 */ () => expect(screen.getByText('草稿列表读取失败')).toBeTruthy());

    expect(screen.queryByLabelText(RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL)).toBeNull();
    expect(screen.queryByRole('button', { name: RESALE_LISTED_ITEM_REPRICE_SUBMIT })).toBeNull();
    expect(repriceMock).not.toHaveBeenCalled();
  });

  test('目标价为空或非正时本地拦下且不开确认框', /* 当前回调验证必然被服务端拒绝的请求不会发出。 */ async () => {
    await mountPanel();

    openConfirmDialog();
    expect(screen.getByText(RESALE_LISTED_ITEM_REPRICE_PRICE_INVALID)).toBeTruthy();

    typeTargetPrice('0.00');
    openConfirmDialog();
    expect(screen.getByText(RESALE_LISTED_ITEM_REPRICE_PRICE_INVALID)).toBeTruthy();

    typeTargetPrice('-5.00');
    openConfirmDialog();
    expect(screen.getByText(RESALE_LISTED_ITEM_REPRICE_PRICE_INVALID)).toBeTruthy();

    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(repriceMock).not.toHaveBeenCalled();
  });

  test('合法目标价打开确认框但此刻零请求', /* 当前回调验证二次确认不可隐式触发。 */ async () => {
    await mountPanel();
    typeTargetPrice(TARGET_PRICE);

    openConfirmDialog();

    expect(screen.getByRole('alertdialog')).toBeTruthy();
    expect(screen.getByText(RESALE_LISTED_ITEM_REPRICE_CONFIRM_TITLE)).toBeTruthy();
    expect(repriceMock).not.toHaveBeenCalled();
  });

  test('放弃本次改价时零请求且目标价保留', /* 当前回调验证取消是纯界面动作，且输入不丢失以便修正。 */ async () => {
    await mountPanel();
    typeTargetPrice(TARGET_PRICE);
    openConfirmDialog();

    fireEvent.click(screen.getByRole('button', { name: RESALE_LISTED_ITEM_REPRICE_CONFIRM_CANCEL }));

    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect((screen.getByLabelText(RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL) as HTMLInputElement).value).toBe(TARGET_PRICE);
    expect(repriceMock).not.toHaveBeenCalled();
  });

  test('二次确认后恰好发起一次改价并展示生效价', /* 当前回调验证一次点击恰好对应一次平台改价请求。 */ async () => {
    await mountPanel();
    typeTargetPrice(TARGET_PRICE);
    openConfirmDialog();

    confirmReprice();

    await waitFor(/* appliedAssertion 等待改价结论出现。 */ () => expect(screen.getByText(RESALE_LISTED_ITEM_REPRICE_APPLIED)).toBeTruthy());
    expect(repriceMock).toHaveBeenCalledTimes(1);
    expect(repriceMock).toHaveBeenCalledWith(TARGET_PURCHASE_ID, TARGET_PRICE, true, expect.anything());
    expect(screen.getByText(`${RESALE_LISTED_ITEM_REPRICE_APPLIED_PRICE}：152.10`)).toBeTruthy();
    expect(screen.getByText(`${RESALE_LISTED_ITEM_REPRICE_BEFORE}：169.00`)).toBeTruthy();
    expect(screen.getByText(`${RESALE_LISTED_ITEM_REPRICE_FLOOR}：110.00`)).toBeTruthy();
    expect(screen.getByText(appliedResult.reason)).toBeTruthy();
    // 成功提交后目标价必须清空，避免同一价格被误再提交一次。
    expect((screen.getByLabelText(RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL) as HTMLInputElement).value).toBe('');
  });

  test('被本地闸门拦下时明确告知平台零请求且不展示价格行', /* 当前回调验证 skipped 绝不能被读成价格已经变动。 */ async () => {
    repriceMock.mockResolvedValueOnce(skippedResult);
    await mountPanel();
    typeTargetPrice(TARGET_PRICE);
    openConfirmDialog();

    confirmReprice();

    await waitFor(/* skippedAssertion 等待闸门结论出现。 */ () => expect(screen.getByText(RESALE_LISTED_ITEM_REPRICE_SKIPPED)).toBeTruthy());
    expect(screen.getByText(RESALE_LISTED_ITEM_REPRICE_SKIPPED).textContent).toContain('平台零请求');
    expect(screen.queryByText(new RegExp(RESALE_LISTED_ITEM_REPRICE_FLOOR, 'u'))).toBeNull();
    expect(screen.queryByText(new RegExp(RESALE_LISTED_ITEM_REPRICE_APPLIED_PRICE, 'u'))).toBeNull();
    expect(screen.queryByText(new RegExp(RESALE_LISTED_ITEM_REPRICE_BEFORE, 'u'))).toBeNull();
    expect(screen.getByText(skippedResult.reason)).toBeTruthy();
  });

  test('生效价为 0.00 时说明价格未生效且绝不渲染成零元', /* 当前回调验证 "0.00" 不等于零元，渲染成零元会让使用者误以为商品已免费。 */ async () => {
    repriceMock.mockResolvedValueOnce(notAppliedResult);
    await mountPanel();
    typeTargetPrice(TARGET_PRICE);
    openConfirmDialog();

    confirmReprice();

    await waitFor(/* notAppliedAssertion 等待价格未生效说明出现。 */ () => expect(screen.getByText(RESALE_LISTED_ITEM_REPRICE_NOT_APPLIED)).toBeTruthy());
    expect(screen.queryByText(new RegExp(RESALE_LISTED_ITEM_REPRICE_APPLIED_PRICE, 'u'))).toBeNull();
    // 改前价与冻结底价都是可信金额，因此这两行照常渲染；只有生效价一行因为 "0.00" 而不渲染。
    expect(screen.getByText(`${RESALE_LISTED_ITEM_REPRICE_BEFORE}：169.00`)).toBeTruthy();
    expect(screen.getByText(`${RESALE_LISTED_ITEM_REPRICE_FLOOR}：110.00`)).toBeTruthy();
    expect(screen.queryByText('¥0.00')).toBeNull();
    expect(screen.queryByText('0.00')).toBeNull();
    expect(screen.getByText(notAppliedResult.reason)).toBeTruthy();
  });

  test('频率受限与熔断给出可区分的中文提示且不透出上游报错', /* 当前回调验证 429 与 409 必须一眼可区分，且原始报错不外泄。 */ async () => {
    // rateLimitedFailure 是频率配额用尽时服务端返回的 429；message 刻意带上内部细节以证明它不会外泄。
    const rateLimitedFailure = new ApiError(429, { code: 'reprice_rate_limited', message: 'INTERNAL: quota bucket exhausted' });
    repriceMock.mockRejectedValueOnce(rateLimitedFailure);
    await mountPanel();
    typeTargetPrice(TARGET_PRICE);
    openConfirmDialog();
    confirmReprice();

    await waitFor(/* rateLimitedAssertion 等待频率受限提示出现。 */ () => expect(screen.getByText(RESALE_LISTED_ITEM_REPRICE_RATE_LIMITED)).toBeTruthy());
    expect(screen.queryByText(/INTERNAL/u)).toBeNull();
    expect(closeSpy).not.toHaveBeenCalled();

    // circuitOpenFailure 是熔断或结果不确定时服务端返回的 409；禁止自动重放。
    const circuitOpenFailure = new ApiError(409, { code: 'reprice_circuit_open', message: 'INTERNAL: circuit open' });
    repriceMock.mockRejectedValueOnce(circuitOpenFailure);
    typeTargetPrice(TARGET_PRICE);
    openConfirmDialog();
    confirmReprice();

    await waitFor(/* circuitAssertion 等待熔断提示出现。 */ () => expect(screen.getByText(RESALE_LISTED_ITEM_REPRICE_CIRCUIT_OPEN)).toBeTruthy());
    expect(screen.queryByText(RESALE_LISTED_ITEM_REPRICE_RATE_LIMITED)).toBeNull();
    expect(screen.queryByText(/INTERNAL/u)).toBeNull();
    expect(repriceMock).toHaveBeenCalledTimes(2);
  });

  test('切换目标采购单时清空目标价、关闭确认框并重新核对', /* 当前回调验证给采购单 A 填的价格绝不能被提交给采购单 B。 */ async () => {
    // panel 是已挂载的面板渲染结果；rerender 用于切换目标采购单主键。
    const panel = render(<ResaleListedItemRepricePanel purchaseId={TARGET_PURCHASE_ID} onClose={closeSpy} />);
    await waitFor(/* verifyAssertion 等待首次核对完成。 */ () => expect(screen.getByLabelText(RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL)).toBeTruthy());
    typeTargetPrice(TARGET_PRICE);
    openConfirmDialog();
    expect(screen.getByRole('alertdialog')).toBeTruthy();

    panel.rerender(<ResaleListedItemRepricePanel purchaseId={OTHER_PURCHASE_ID} onClose={closeSpy} />);

    expect(screen.queryByRole('alertdialog')).toBeNull();
    await waitFor(/* reverifyAssertion 等待切换目标后重新核对。 */ () => expect(draftsMock).toHaveBeenCalledTimes(2));
    await waitFor(/* clearedAssertion 等待改价入口按新目标重新可用。 */ () => expect(screen.getByLabelText(RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL)).toBeTruthy());
    expect((screen.getByLabelText(RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL) as HTMLInputElement).value).toBe('');
    expect(screen.getByText(`${RESALE_LISTED_ITEM_REPRICE_PANEL_TITLE}（${RESALE_LISTED_ITEM_REPRICE_TARGET_PREFIX}${OTHER_PURCHASE_ID}）`)).toBeTruthy();
    expect(repriceMock).not.toHaveBeenCalled();
  });

  test('点击关闭按钮回调关闭面板且不发起任何请求', /* 当前回调验证关闭本身是纯界面动作。 */ async () => {
    await mountPanel();

    fireEvent.click(screen.getByRole('button', { name: RESALE_LISTED_ITEM_PANEL_CLOSE }));

    expect(closeSpy).toHaveBeenCalledTimes(1);
    expect(repriceMock).not.toHaveBeenCalled();
  });
});
