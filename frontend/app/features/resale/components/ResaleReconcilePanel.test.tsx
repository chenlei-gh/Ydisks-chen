// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import {
  fetchResaleReconcileCases,
  fetchResaleReconcileSettings,
  updateResaleReconcileCaseStatus,
  updateResaleReconcileSettings,
} from '../reconcileApi';
import { ResaleReconcilePanel } from './ResaleReconcilePanel';
import type { ResaleReconcileCase } from '../reconcileTypes';

vi.mock('../reconcileApi', () => ({
  fetchResaleDraftPricingSummaries: vi.fn(),
  fetchResaleReconcileCases: vi.fn(),
  fetchResaleReconcileSettings: vi.fn(),
  updateResaleReconcileCaseStatus: vi.fn(),
  updateResaleReconcileSettings: vi.fn(),
}));

// settingsMock 是开关读取替身。
const settingsMock = vi.mocked(fetchResaleReconcileSettings);
// saveSettingsMock 是开关写入替身。
const saveSettingsMock = vi.mocked(updateResaleReconcileSettings);
// casesMock 是待办列表读取替身。
const casesMock = vi.mocked(fetchResaleReconcileCases);
// updateCaseMock 是待办状态更新替身。
const updateCaseMock = vi.mocked(updateResaleReconcileCaseStatus);

// returnCase 是退款退货待核对样本。
const returnCase: ResaleReconcileCase = {
  id: 3, caseType: 'return_reconcile', orderId: 'ord-9', cookieId: 'cookie-1', itemId: 'item-1', purchaseId: 7, saleId: 41,
  orderStatus: 'refund_success', amount: '180.00', reason: '退款成功但未找到对应退货记录', status: 'pending', createdAt: 1700000000, updatedAt: 1700000100,
};

// saleReviewCase 是成交入账待核对样本。
const saleReviewCase: ResaleReconcileCase = { ...returnCase, id: 4, caseType: 'auto_sale_review', orderId: 'ord-10', reason: '订单金额与候选不一致' };

beforeEach(() => /* 每个用例前重置替身并给出默认成功实现。 */ {
  vi.resetAllMocks();
  settingsMock.mockResolvedValue(false);
  saveSettingsMock.mockResolvedValue(true);
  casesMock.mockResolvedValue([]);
  updateCaseMock.mockResolvedValue({ ...returnCase, status: 'resolved' });
});

afterEach(() => /* 每个用例后清理 DOM。 */ {
  cleanup();
});

describe('ResaleReconcilePanel', /* 套件验证对账面板的开关、徽标、高亮与操作按钮。 */ () => {
  test('渲染自动对账开关并按服务端值回显，切换时写入开关', /* 用例断言开关文案与 onChange 调用。 */ async () => {
    settingsMock.mockResolvedValue(false);
    render(<ResaleReconcilePanel refreshToken={0} onPrefillReturn={/* noopPrefill 空回调占位。 */ () => undefined} />);
    // toggle 是自动对账开关复选框，通过精确文案关联。
    const toggle = screen.getByLabelText('开启唯一匹配订单自动成交与退款对账（默认关闭）') as HTMLInputElement;
    await waitFor(() => /* enabledAssertion 等待开关读取完成并解除禁用。 */ expect(toggle.disabled).toBe(false));
    expect(toggle.checked).toBe(false);
    fireEvent.click(toggle);
    await waitFor(() => /* saveAssertion 等待开关写入请求发出。 */ expect(saveSettingsMock).toHaveBeenCalledWith(true, expect.anything()));
  });

  test('开关读取失败时显示页内错误提示', /* 用例断言失败可见。 */ async () => {
    settingsMock.mockRejectedValue(new Error('开关读取失败'));
    render(<ResaleReconcilePanel refreshToken={0} onPrefillReturn={/* noopPrefill 空回调占位。 */ () => undefined} />);
    await waitFor(() => /* errorAssertion 等待错误提示出现。 */ expect(screen.getByRole('alert').textContent).toContain('开关读取失败'));
  });

  test('空列表显示友好空态', /* 用例断言无待办时展示空态文案。 */ async () => {
    render(<ResaleReconcilePanel refreshToken={0} onPrefillReturn={/* noopPrefill 空回调占位。 */ () => undefined} />);
    await waitFor(() => /* emptyAssertion 等待空态出现。 */ expect(screen.getByText('暂无待核对的对账项')).toBeTruthy());
  });

  test('退款退货待核对显示琥珀色高亮与徽标并提供按单预填退货', /* 用例断言 return_reconcile 的视觉与入口。 */ async () => {
    casesMock.mockResolvedValue([returnCase]);
    // onPrefill 是按单预填回调替身。
    const onPrefill = vi.fn();
    render(<ResaleReconcilePanel refreshToken={0} onPrefillReturn={onPrefill} />);
    await waitFor(() => /* badgeAssertion 等待退款退货徽标出现。 */ expect(screen.getByText('退款退货待核对')).toBeTruthy());
    // card 是退款退货待办所在卡片。
    const card = screen.getByText('退款退货待核对').closest('article') as HTMLElement;
    expect(card.className).toContain('border-amber-300');
    expect(card.className).toContain('bg-amber-50');
    expect(within(card).getByText('¥180.00')).toBeTruthy();
    expect(within(card).getByText('订单 ord-9')).toBeTruthy();
    expect(within(card).getByText(/退款成功但未找到对应退货记录/)).toBeTruthy();
    fireEvent.click(within(card).getByRole('button', { name: '按此单预填退货' }));
    expect(onPrefill).toHaveBeenCalledWith(returnCase);
    expect(onPrefill).toHaveBeenCalledTimes(1);
  });

  test('成交入账待核对显示对应徽标且不提供按单预填退货', /* 用例断言 auto_sale_review 没有预填入口。 */ async () => {
    casesMock.mockResolvedValue([saleReviewCase]);
    render(<ResaleReconcilePanel refreshToken={0} onPrefillReturn={/* noopPrefill 空回调占位。 */ () => undefined} />);
    await waitFor(() => /* badgeAssertion 等待成交入账徽标出现。 */ expect(screen.getByText('成交入账待核对')).toBeTruthy());
    // card 是成交入账待办所在卡片。
    const card = screen.getByText('成交入账待核对').closest('article') as HTMLElement;
    expect(card.className).not.toContain('border-amber-300');
    expect(within(card).queryByRole('button', { name: '按此单预填退货' })).toBeNull();
    expect(within(card).getByText('订单 ord-10')).toBeTruthy();
  });

  test('结案与忽略分别以 resolved 与 dismissed 调用状态更新', /* 用例断言两个按钮对应的状态值。 */ async () => {
    casesMock.mockResolvedValue([returnCase, saleReviewCase]);
    render(<ResaleReconcilePanel refreshToken={0} onPrefillReturn={/* noopPrefill 空回调占位。 */ () => undefined} />);
    await waitFor(() => /* cardsAssertion 等待两类徽标各渲染一次。 */ expect(screen.getAllByText('退款退货待核对')).toHaveLength(1));
    expect(screen.getAllByText('成交入账待核对')).toHaveLength(1);
    // returnCard 与 saleCard 分别是两类待办所在卡片。
    const returnCard = screen.getByText('退款退货待核对').closest('article') as HTMLElement;
    fireEvent.click(within(returnCard).getByRole('button', { name: '结案' }));
    await waitFor(() => /* resolveAssertion 等待结案请求发出。 */ expect(updateCaseMock).toHaveBeenCalledWith(3, 'resolved', expect.anything()));
    await waitFor(() => /* removedAssertion 等待已结案项从列表移除。 */ expect(screen.queryByText('退款退货待核对')).toBeNull());
    // saleCard 是成交入账待办所在卡片。
    const saleCard = screen.getByText('成交入账待核对').closest('article') as HTMLElement;
    fireEvent.click(within(saleCard).getByRole('button', { name: '忽略' }));
    await waitFor(() => /* dismissAssertion 等待忽略请求发出。 */ expect(updateCaseMock).toHaveBeenCalledWith(4, 'dismissed', expect.anything()));
  });

  test('状态更新失败时保留该项并显示页内错误提示', /* 用例断言失败不丢数据且可见。 */ async () => {
    casesMock.mockResolvedValue([returnCase]);
    updateCaseMock.mockRejectedValue(new Error('结案失败'));
    render(<ResaleReconcilePanel refreshToken={0} onPrefillReturn={/* noopPrefill 空回调占位。 */ () => undefined} />);
    await waitFor(() => /* badgeAssertion 等待退款退货徽标出现。 */ expect(screen.getByText('退款退货待核对')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '结案' }));
    await waitFor(() => /* errorAssertion 等待错误提示出现。 */ expect(screen.getByRole('alert').textContent).toContain('结案失败'));
    expect(screen.getByText('退款退货待核对')).toBeTruthy();
  });

  test('处理中禁用全部操作按钮防止重复提交', /* 用例断言 processingId 期间按钮禁用。 */ async () => {
    casesMock.mockResolvedValue([returnCase]);
    // deferred 是状态更新的延迟句柄，用于观察处理中状态。
    let resolveUpdate: (value: ResaleReconcileCase) => void = () => {};
    updateCaseMock.mockReturnValue(new Promise<ResaleReconcileCase>((resolve) => /* 捕获完成函数以便测试稍后手动触发。 */ { resolveUpdate = resolve; }));
    render(<ResaleReconcilePanel refreshToken={0} onPrefillReturn={/* noopPrefill 空回调占位。 */ () => undefined} />);
    await waitFor(() => /* badgeAssertion 等待退款退货徽标出现。 */ expect(screen.getByText('退款退货待核对')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '结案' }));
    await waitFor(() => /* busyAssertion 等待按钮进入禁用态。 */ expect((screen.getByRole('button', { name: '忽略' }) as HTMLButtonElement).disabled).toBe(true));
    resolveUpdate({ ...returnCase, status: 'resolved' });
    await waitFor(() => /* removedAssertion 等待已结案项从列表移除。 */ expect(screen.queryByText('退款退货待核对')).toBeNull());
  });

  test('refreshToken 递增后重新读取待办列表', /* 用例断言刷新令牌驱动重读。 */ async () => {
    // rendered 是面板的渲染结果。
    const rendered = render(<ResaleReconcilePanel refreshToken={0} onPrefillReturn={/* noopPrefill 空回调占位。 */ () => undefined} />);
    await waitFor(() => /* loadAssertion 等待首次读取完成。 */ expect(casesMock).toHaveBeenCalledTimes(1));
    rendered.rerender(<ResaleReconcilePanel refreshToken={1} onPrefillReturn={/* noopPrefill 空回调占位。 */ () => undefined} />);
    await waitFor(() => /* reloadAssertion 等待第二次读取。 */ expect(casesMock).toHaveBeenCalledTimes(2));
  });
});
