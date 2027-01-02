// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { useResaleDropship } from '../sourcingHooks';
import type { ResaleDropshipHookResult } from '../sourcingHooks';
import type { ResaleDropshipTask, ResaleDropshipTaskDetail, ResaleSourcingOffer } from '../sourcingTypes';
import ResaleDropship from './ResaleDropship';

vi.mock('../sourcingHooks', /* 提供直发待采购页 Hook 替身，测试只聚焦页面交互与脱敏边界。 */ () => ({
  useResaleDropship: vi.fn(),
}));

// hookMock 是页面消费的 useResaleDropship 可配置替身。
const hookMock = vi.mocked(useResaleDropship);

// openDetailStub 是打开详情动作的稳定替身。
const openDetailStub = vi.fn();
// closeDetailStub 是关闭详情动作的稳定替身。
const closeDetailStub = vi.fn();
// setStatusFilterStub 是状态筛选动作的稳定替身。
const setStatusFilterStub = vi.fn();
// syncStub 是本地订单同步动作的稳定替身。
const syncStub = vi.fn();
// registerUpstreamStub 是上游单号登记动作的稳定替身。
const registerUpstreamStub = vi.fn();
// reviewTaskStub 是人工核查动作的稳定替身。
const reviewTaskStub = vi.fn();
// reloadStub 是手动刷新动作的稳定替身。
const reloadStub = vi.fn();
// clearErrorStub 是清空全局错误动作的稳定替身。
const clearErrorStub = vi.fn();

// offerSample 是用于提供上游人工跳转链接的货源样本。
const offerSample: ResaleSourcingOffer = {
  id: 7, platform: '1688', sourceItemId: 'src-1001', title: '测试收纳盒', sourceUrl: 'https://detail.example.invalid/offer/1001.html',
  costCents: 880, shippingCents: 500, moq: 2, skus: ['白色'], imageIds: ['101'], importMode: 'manual',
  riskFlags: [], status: 'active', notes: '', createdAt: 1, updatedAt: 2,
};

/** makeTask 构造一条只含脱敏收件字段的任务样本。 */
const makeTask = (overrides: Partial<ResaleDropshipTask> = {}): ResaleDropshipTask => ({
  id: 21, orderId: 'ord-demo-1', offerId: 7, listingId: 4, cookieId: 'acc-demo', itemId: 'item-demo',
  skuLabel: '白色', salePriceCents: 1990, costCents: 880, shippingCents: 500, estimatedProfitCents: 610,
  upstreamOrderId: '', status: 'pending_purchase', reviewReason: '', orderStatus: 'paid',
  receiverNameMasked: '张**', receiverPhoneMasked: '****1234', receiverRegion: '测试市', trackingNo: '', carrier: '',
  createdAt: 1700000000, updatedAt: 1700000000, ...overrides,
});

// detailSample 是点击「查看收件详情」后才允许出现的收件明文样本。
const detailSample: ResaleDropshipTaskDetail = {
  task: makeTask(), receiverName: '测试姓名', receiverPhone: '13800000000', receiverAddress: '测试路0号', receiverCity: '测试市',
};

/** makeHookState 构造默认就绪的直发队列 Hook 状态。 */
const makeHookState = (overrides: Partial<ResaleDropshipHookResult> = {}): ResaleDropshipHookResult => ({
  tasks: [makeTask()],
  offers: [offerSample],
  statusFilter: 'all',
  loading: false,
  syncing: false,
  processingId: null,
  detail: null,
  detailTaskId: null,
  detailLoading: false,
  detailError: '',
  error: '',
  lastSync: null,
  setStatusFilter: setStatusFilterStub,
  syncFromLocalOrders: syncStub,
  openDetail: openDetailStub,
  closeDetail: closeDetailStub,
  registerUpstream: registerUpstreamStub,
  reviewTask: reviewTaskStub,
  reload: reloadStub,
  clearError: clearErrorStub,
  ...overrides,
});

beforeEach(/* 每个用例前重置替身并恢复默认实现。 */ () => {
  vi.resetAllMocks();
  openDetailStub.mockImplementation(/* 默认打开详情动作测试由调用方显式控制 hookState。 */ () => {});
  closeDetailStub.mockImplementation(/* 默认关闭详情动作测试由调用方显式更新 hookState。 */ () => {});
  syncStub.mockResolvedValue({ scannedCount: 12, createdCount: 3, skippedCount: 9 });
  registerUpstreamStub.mockResolvedValue(true);
  reviewTaskStub.mockResolvedValue(true);
});

afterEach(/* 每个用例后卸载 DOM。 */ () => {
  cleanup();
});

describe('ResaleDropship 页面', /* 验证直发待采购页脱敏渲染、详情明文生命周期与人工登记/核查弹窗。 */ () => {
  test('列表仅渲染脱敏收件信息与人工跳转链接，不泄露任何收件明文', /* 断言脱敏红线和上游人工下单入口。 */ () => {
    // taintedTask 模拟异常夹带明文键的任务对象，验证页面只读取脱敏字段。
    const taintedTask = {
      ...makeTask({ trackingNo: 'SF00000001', carrier: '测试快递' }),
      receiverName: '测试姓名',
      receiverPhone: '13800000000',
      receiverAddress: '测试路0号',
    } as unknown as ResaleDropshipTask;
    hookMock.mockReturnValue(makeHookState({ tasks: [taintedTask] }));
    render(<ResaleDropship />);

    expect(screen.getByText(/张\*\* · \*\*\*\*1234 · 测试市/)).toBeTruthy();
    expect(screen.getByText('本地已记录物流：测试快递 SF00000001')).toBeTruthy();
    expect(screen.getByText('去上游下单（人工）').closest('a')?.getAttribute('href')).toBe(offerSample.sourceUrl);
    expect(screen.queryByText('测试姓名')).toBeNull();
    expect(screen.queryByText('13800000000')).toBeNull();
    expect(screen.queryByText('测试路0号')).toBeNull();
    expect(document.body.textContent).not.toContain('13800000000');
    expect(document.body.textContent).not.toContain('测试路0号');
  });

  test('不同状态卡片显示对应允许动作；终态不显示登记或核查按钮', /* 断言按钮可见性与状态机一致。 */ () => {
    hookMock.mockReturnValue(makeHookState({
      tasks: [
        makeTask({ id: 1, status: 'pending_purchase' }),
        makeTask({ id: 2, status: 'upstream_shipped' }),
        makeTask({ id: 3, status: 'cancelled' }),
        makeTask({ id: 4, status: 'shipped_on_xianyu' }),
      ],
    }));
    render(<ResaleDropship />);

    expect(screen.getAllByRole('button', { name: '查看收件详情' })).toHaveLength(4);
    expect(screen.getAllByRole('button', { name: '登记上游单号' })).toHaveLength(1);
    expect(screen.getAllByRole('button', { name: '核查 / 取消 / 恢复' })).toHaveLength(2);
    expect(screen.getAllByText('上游已发货（预留）', { selector: 'span' }).length).toBeGreaterThan(0);
    expect(screen.getAllByText('闲鱼已发货（预留）', { selector: 'span' }).length).toBeGreaterThan(0);
  });

  test('收件详情必须显式点击查看、展示审计提示，点击关闭并清除后不再保留明文', /* 断言详情弹窗显式打开与关闭销毁明文。 */ () => {
    // currentState 模拟 Hook 当前返回的状态，由测试在打开与关闭详情时同步替换。
    let currentState = makeHookState();
    hookMock.mockImplementation(() => /* 返回测试当前控制的 Hook 状态。 */ currentState);
    // rendered 是直发页面渲染句柄，用于在 Hook 状态变化后重渲染。
    const rendered = render(<ResaleDropship />);

    expect(openDetailStub).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog', { name: '收件详情' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '查看收件详情' }));
    expect(openDetailStub).toHaveBeenCalledWith(21);
    expect(screen.queryByText('测试姓名')).toBeNull();

    closeDetailStub.mockImplementationOnce(/* 模拟 Hook closeDetail 清空详情状态。 */ () => {
      currentState = makeHookState({ detail: null, detailTaskId: null });
    });
    currentState = makeHookState({ detail: detailSample, detailTaskId: 21 });
    rendered.rerender(<ResaleDropship />);

    // dialog 是已加载明文的收件详情弹窗。
    const dialog = screen.getByRole('dialog', { name: '收件详情' });
    expect(within(dialog).getByText(/本次查看已记录安全审计/)).toBeTruthy();
    expect(within(dialog).getByText('测试姓名')).toBeTruthy();
    expect(within(dialog).getByText('13800000000')).toBeTruthy();
    expect(within(dialog).getByText('测试路0号')).toBeTruthy();

    fireEvent.click(within(dialog).getByRole('button', { name: '关闭并清除' }));
    expect(closeDetailStub).toHaveBeenCalledTimes(1);
    rendered.rerender(<ResaleDropship />);
    expect(screen.queryByText('测试姓名')).toBeNull();
    expect(screen.queryByText('13800000000')).toBeNull();
    expect(screen.queryByText('测试路0号')).toBeNull();
  });

  test('详情弹窗显示加载中或详情读取失败提示，详情错误渲染在弹窗内 role=alert', /* 断言详情中间态与失败态展示。 */ () => {
    hookMock.mockReturnValue(makeHookState({ detailTaskId: 21, detailLoading: true }));
    // rendered 是详情加载态页面渲染句柄。
    const rendered = render(<ResaleDropship />);
    expect(screen.getByText('正在读取收件详情…')).toBeTruthy();

    hookMock.mockReturnValue(makeHookState({ detailTaskId: 21, detailError: '读取收件详情超时' }));
    rendered.rerender(<ResaleDropship />);
    // dialog 是展示详情读取失败的收件详情弹窗。
    const dialog = screen.getByRole('dialog', { name: '收件详情' });
    expect(within(dialog).getByRole('alert').textContent).toBe('读取收件详情超时');
  });

  test('登记上游单号弹窗拦截空单号，409/服务端失败时保留输入并在弹窗内展示错误，成功后关闭并显示成功提示', /* 断言登记状态机与失败保留输入。 */ async () => {
    // currentState 模拟登记过程中 Hook 返回的状态与全局错误。
    let currentState = makeHookState();
    hookMock.mockImplementation(() => /* 返回测试当前控制的 Hook 状态。 */ currentState);
    // rendered 是直发页面渲染句柄，用于模拟 Hook 状态更新。
    const rendered = render(<ResaleDropship />);

    fireEvent.click(screen.getByRole('button', { name: '登记上游单号' }));
    // dialog 指向登记上游采购单号弹窗；重渲染后保持同一 DOM 节点。
    let dialog = screen.getByRole('dialog', { name: '登记上游采购单号' });
    expect(within(dialog).getByText(/仅作人工台账记录，不会向上游平台发起下单/)).toBeTruthy();

    fireEvent.click(within(dialog).getByRole('button', { name: '确认登记' }));
    expect(within(dialog).getByRole('alert').textContent).toBe('请填写上游采购单号');
    expect(registerUpstreamStub).not.toHaveBeenCalled();

    fireEvent.change(within(dialog).getByLabelText('上游采购单号'), { target: { value: '  up-9001  ' } });
    fireEvent.change(within(dialog).getByLabelText('登记备注'), { target: { value: '  已核对 SKU  ' } });
    registerUpstreamStub.mockResolvedValueOnce(false);
    currentState = makeHookState({ error: '任务状态已变更（409）' });
    rendered.rerender(<ResaleDropship />);
    fireEvent.click(within(dialog).getByRole('button', { name: '确认登记' }));

    await waitFor(() => /* 等待登记替身被调用。 */ expect(registerUpstreamStub).toHaveBeenCalledTimes(1));
    expect(registerUpstreamStub).toHaveBeenCalledWith(21, 'up-9001', '已核对 SKU');
    dialog = screen.getByRole('dialog', { name: '登记上游采购单号' });
    expect(within(dialog).getByRole('alert').textContent).toBe('任务状态已变更（409）');
    expect((within(dialog).getByLabelText('上游采购单号') as HTMLInputElement).value).toBe('  up-9001  ');
    expect(screen.queryByText('任务状态已变更（409）', { selector: 'div' })).toBeNull();

    // 恢复 Hook 错误后成功提交，验证弹窗关闭和全局成功提示。
    registerUpstreamStub.mockResolvedValueOnce(true);
    currentState = makeHookState({ error: '' });
    rendered.rerender(<ResaleDropship />);
    fireEvent.click(within(dialog).getByRole('button', { name: '确认登记' }));
    await waitFor(() => /* 等待成功后弹窗关闭。 */ expect(screen.queryByRole('dialog', { name: '登记上游采购单号' })).toBeNull());
    expect((await screen.findByRole('status')).textContent).toContain('已登记上游采购单号');
  });

  test('核查弹窗按合法目标渲染选项、强制填写原因，失败保留原因输入，恢复待采购成功展示对应动作名', /* 断言核查状态机与原因必填。 */ async () => {
    // currentState 模拟待人工核查任务的 Hook 状态及后续写入错误变化。
    let currentState = makeHookState({
      tasks: [makeTask({ id: 5, status: 'needs_review', reviewReason: '买家申请退款' })],
    });
    hookMock.mockImplementation(() => /* 返回测试当前控制的 Hook 状态。 */ currentState);
    // rendered 是直发页面渲染句柄，用于模拟核查写入的状态变化。
    const rendered = render(<ResaleDropship />);

    fireEvent.click(screen.getByRole('button', { name: '核查 / 取消 / 恢复' }));
    // dialog 是「核查任务」弹窗容器。
    const dialog = screen.getByRole('dialog', { name: '核查任务' });
    // select 是核查目标状态下拉框。
    const select = within(dialog).getByLabelText('核查目标操作') as HTMLSelectElement;
    expect(Array.from(select.options).map(option => /* 提取下拉选项的中文显示文案。 */ option.textContent)).toEqual(['恢复待采购', '取消任务']);

    fireEvent.click(within(dialog).getByRole('button', { name: '确认提交' }));
    expect(within(dialog).getByRole('alert').textContent).toBe('请填写操作原因');
    expect(reviewTaskStub).not.toHaveBeenCalled();

    reviewTaskStub.mockResolvedValueOnce(false);
    currentState = { ...currentState, error: '并发状态冲突，请刷新' };
    rendered.rerender(<ResaleDropship />);
    fireEvent.change(within(dialog).getByLabelText('操作原因'), { target: { value: '  买家已撤销退款  ' } });
    fireEvent.click(within(dialog).getByRole('button', { name: '确认提交' }));
    await waitFor(() => /* 等待核查替身调用完成。 */ expect(reviewTaskStub).toHaveBeenCalledTimes(1));
    expect(reviewTaskStub).toHaveBeenCalledWith(5, 'pending_purchase', '买家已撤销退款');
    expect(within(dialog).getByRole('alert').textContent).toBe('并发状态冲突，请刷新');
    expect((within(dialog).getByLabelText('操作原因') as HTMLTextAreaElement).value).toBe('  买家已撤销退款  ');

    reviewTaskStub.mockResolvedValueOnce(true);
    currentState = { ...currentState, error: '' };
    rendered.rerender(<ResaleDropship />);
    fireEvent.click(within(dialog).getByRole('button', { name: '确认提交' }));
    await waitFor(() => /* 等待核查成功后弹窗关闭。 */ expect(screen.queryByRole('dialog', { name: '核查任务' })).toBeNull());
    expect((await screen.findByRole('status')).textContent).toContain('任务已执行「恢复待采购」。');
  });

  test('本地订单同步展示扫描/新建/跳过计数；切换状态筛选调用 setStatusFilter', /* 断言同步反馈与筛选事件。 */ async () => {
    hookMock.mockReturnValue(makeHookState({ tasks: [] }));
    render(<ResaleDropship />);
    expect(screen.getByText(/暂无匹配的直发任务/)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: '从本地订单同步' }));
    expect((await screen.findByRole('status')).textContent).toContain('扫描 12 单，新建入队 3 单，跳过 9 单');
    expect(syncStub).toHaveBeenCalledTimes(1);

    fireEvent.change(screen.getByLabelText('任务状态筛选'), { target: { value: 'needs_review' } });
    expect(setStatusFilterStub).toHaveBeenCalledWith('needs_review');
  });
});
