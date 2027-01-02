// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import React from 'react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { LibraryImageIDPickerProps } from '../../../../shared/ui/imageSource';
import { listResaleListedItems } from '../api';
import { useResaleSourcing } from '../sourcingHooks';
import type { ResaleSourcingHookResult } from '../sourcingHooks';
import type { ResaleDropshipListing, ResaleSourcingOffer } from '../sourcingTypes';
import type { ResaleAccountOption, ResaleListedItem } from '../types';
import ResaleSourcing from './ResaleSourcing';

vi.mock('../sourcingHooks', /* 提供货源导入页 Hook 替身，页面测试只聚焦交互与校验。 */ () => ({
  useResaleSourcing: vi.fn(),
}));

vi.mock('../api', /* 提供绑定弹窗按需读取本地商品的接口替身。 */ () => ({
  listResaleListedItems: vi.fn(),
}));

// hookMock 是页面消费的 useResaleSourcing 可配置替身。
const hookMock = vi.mocked(useResaleSourcing);
// listedItemsMock 是绑定弹窗内部直接调用的本地商品读取替身。
const listedItemsMock = vi.mocked(listResaleListedItems);

// loadListedItemsStub 是模块级稳定的 loadListedItems 替身，避免弹窗 useEffect 因函数引用变化反复触发。
const loadListedItemsStub = vi.fn();
// createOfferStub 是创建货源动作的稳定替身。
const createOfferStub = vi.fn();
// setOfferStatusStub 是归档/恢复动作的稳定替身。
const setOfferStatusStub = vi.fn();
// bindListingStub 是绑定商品动作的稳定替身。
const bindListingStub = vi.fn();
// reloadStub 是手动刷新动作的稳定替身。
const reloadStub = vi.fn();
// clearErrorStub 是清空错误动作的稳定替身。
const clearErrorStub = vi.fn();

// accountSample 是绑定弹窗可选的虚构闲鱼账号。
const accountSample: ResaleAccountOption = { id: 'acc-demo', nickname: '测试店铺号', username: 'demo', enabled: true, hasCookie: true };

// localItemSample 是虚构脱敏的本地在售商品，供快捷带出验证。
const localItemSample: ResaleListedItem = {
  id: 1, cookieId: 'acc-demo', itemId: 'item-demo-9', title: '测试收纳盒（在售）', category: '收纳', price: '39.90',
  image: '', isMultiSpec: false, multiQuantityDelivery: false,
};

// listingSample 是一条已配置直发映射样本。
const listingSample: ResaleDropshipListing = {
  id: 4, offerId: 7, cookieId: 'acc-demo', itemId: 'item-demo', skuLabel: '白色', salePriceCents: 1990,
  costCents: 880, shippingCents: 500, enabled: true, createdAt: 1, updatedAt: 2,
};

/** makeOffer 构造一条可覆盖状态的货源样本。 */
const makeOffer = (overrides: Partial<ResaleSourcingOffer> = {}): ResaleSourcingOffer => ({
  id: 7, platform: '1688', sourceItemId: 'src-1001', title: '测试收纳盒', sourceUrl: 'https://detail.example.invalid/offer/1001.html',
  costCents: 880, shippingCents: 500, moq: 2, skus: ['白色', '黑色'], imageIds: ['101'], importMode: 'manual',
  riskFlags: ['brand_ip_review'], status: 'active', notes: '人工核对过', createdAt: 1700000000, updatedAt: 1700000100, ...overrides,
});

/** makeHookState 构造默认全部就绪的 Hook 返回对象。 */
const makeHookState = (overrides: Partial<ResaleSourcingHookResult> = {}): ResaleSourcingHookResult => ({
  providers: [{ platform: '1688', displayName: '1688 批发', manualEnabled: true, apiEnabled: false, statusNote: '官方 API 未接入，仅支持人工录入' }],
  offers: [makeOffer()],
  listings: [listingSample],
  accounts: [accountSample],
  listedItems: [],
  listedItemsCookieId: '',
  listedItemsLoading: false,
  platformFilter: '',
  offerStatusFilter: 'all',
  loading: false,
  saving: false,
  error: '',
  setPlatformFilter: vi.fn(),
  setOfferStatusFilter: vi.fn(),
  loadListedItems: loadListedItemsStub,
  createOffer: createOfferStub,
  setOfferStatus: setOfferStatusStub,
  bindListing: bindListingStub,
  reload: reloadStub,
  clearError: clearErrorStub,
  ...overrides,
});

// FakePickerProps 使用真实选择器 props 类型保证接口一致。
type FakePickerProps = LibraryImageIDPickerProps;

/** FakeImagePicker 是仅用于测试的轻量图片选择器，确认按钮回传虚构图片主键 [101]。 */
const FakeImagePicker: React.FC<FakePickerProps> = ({ open, onClose, onSelect }) => {
  if (!open) return null;
  return (
    <div role="dialog" aria-label="假图片选择器">
      <button type="button" onClick={/* 确认选择两张虚构图片主键。 */ () => onSelect([101, 102])}>确认假选图</button>
      <button type="button" onClick={/* 关闭假图片选择器。 */ onClose}>关闭假选图</button>
    </div>
  );
};

/** renderPage 用当前 hookState 渲染页面并返回渲染工具。 */
const renderPage = (state: ResaleSourcingHookResult = makeHookState()) => {
  hookMock.mockReturnValue(state);
  return render(/* 渲染货源导入页面。 */ <ResaleSourcing libraryImageIDPicker={FakeImagePicker} />);
};

/** fillValidBaseForm 填写除图片外全部合法的货源表单字段。 */
const fillValidBaseForm = (): void => {
  fireEvent.change(screen.getByLabelText('上游商品 ID'), { target: { value: 'src-2002' } });
  fireEvent.change(screen.getByLabelText('货源标题'), { target: { value: '新款桌面置物架' } });
  fireEvent.change(screen.getByLabelText('上游商品链接'), { target: { value: 'https://detail.example.invalid/offer/2002.html' } });
  fireEvent.change(screen.getByLabelText('单件进价（元）'), { target: { value: '12.50' } });
  fireEvent.change(screen.getByLabelText('运费（元）'), { target: { value: '3' } });
  fireEvent.change(screen.getByLabelText('最小起批量'), { target: { value: '2' } });
  fireEvent.change(screen.getByLabelText('规格（逗号或换行分隔）'), { target: { value: '白色，黑色、白色' } });
  fireEvent.change(screen.getByLabelText('录入方式'), { target: { value: 'semi_auto' } });
  fireEvent.change(screen.getByLabelText(/^备注/), { target: { value: '  已核对  ' } });
};

beforeEach(/* 每个用例前重置全部函数替身并配置默认成功返回值。 */ () => {
  vi.resetAllMocks();
  createOfferStub.mockResolvedValue(true);
  setOfferStatusStub.mockResolvedValue(true);
  bindListingStub.mockResolvedValue(true);
  listedItemsMock.mockResolvedValue([localItemSample]);
});

afterEach(/* 每个用例后卸载 DOM。 */ () => {
  cleanup();
});

describe('ResaleSourcing 页面', /* 验证货源导入页表单校验、图片库约束、归档绑定门禁与绑定弹窗流程。 */ () => {
  test('展示仅人工导入能力说明、风险标记徽标与直发映射毛利，服务端错误显示在 role=alert', /* 断言页面能力边界与只读映射渲染。 */ () => {
    renderPage(makeHookState({ error: '读取货源列表失败' }));
    expect(screen.getAllByText('仅人工导入').length).toBeGreaterThan(0);
    expect(screen.getByText('官方 API 未接入，仅支持人工录入')).toBeTruthy();
    expect(screen.getByText('品牌/IP 待复核')).toBeTruthy();
    expect(screen.getByRole('alert').textContent).toContain('读取货源列表失败');

    // 映射预估毛利 = 19.90 - 8.80 - 5.00 = 6.10。
    expect(screen.getByText('¥6.10')).toBeTruthy();
    expect(screen.getByText(/进价 ¥8\.80 \+ 运费 ¥5\.00/)).toBeTruthy();
  });

  test('本地校验按顺序拦截空标题、危险链接、非法金额、非法起批量与未选图片，均不调用 createOffer', /* 断言前端零非法请求。 */ async () => {
    renderPage();

    fireEvent.click(screen.getByRole('button', { name: '导入货源' }));
    expect((await screen.findByRole('status')).textContent).toContain('请填写上游商品 ID 和货源标题');

    fireEvent.change(screen.getByLabelText('上游商品 ID'), { target: { value: 'src-2002' } });
    fireEvent.change(screen.getByLabelText('货源标题'), { target: { value: '新款桌面置物架' } });
    fireEvent.change(screen.getByLabelText('上游商品链接'), { target: { value: 'javascript:alert(1)' } });
    fireEvent.click(screen.getByRole('button', { name: '导入货源' }));
    expect((await screen.findByRole('status')).textContent).toContain('上游商品链接必须是有效的 http 或 https 地址');

    fireEvent.change(screen.getByLabelText('上游商品链接'), { target: { value: 'https://detail.example.invalid/offer/2002.html' } });
    fireEvent.change(screen.getByLabelText('单件进价（元）'), { target: { value: '-5' } });
    fireEvent.click(screen.getByRole('button', { name: '导入货源' }));
    expect((await screen.findByRole('status')).textContent).toContain('进价和运费必须是非负数字');

    fireEvent.change(screen.getByLabelText('单件进价（元）'), { target: { value: '12.50' } });
    fireEvent.change(screen.getByLabelText('最小起批量'), { target: { value: '0' } });
    fireEvent.click(screen.getByRole('button', { name: '导入货源' }));
    expect((await screen.findByRole('status')).textContent).toContain('最小起批量必须是大于等于 1 的整数');

    fireEvent.change(screen.getByLabelText('最小起批量'), { target: { value: '2' } });
    fireEvent.click(screen.getByRole('button', { name: '导入货源' }));
    expect((await screen.findByRole('status')).textContent).toContain('必须至少从本地图片库选择一张商品图片');
    expect(createOfferStub).not.toHaveBeenCalled();
  });

  test('选择图片库图片后按分转换金额、去重规格提交，成功后清空表单并显示成功提示', /* 断言提交负载与成功反馈。 */ async () => {
    renderPage();
    fillValidBaseForm();

    fireEvent.click(screen.getByRole('button', { name: /选择图片库图片/ }));
    fireEvent.click(screen.getByRole('button', { name: '确认假选图' }));
    expect(screen.getByText('选择图片库图片（已选 2 张）')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: '导入货源' }));
    await waitFor(() => /* 等待创建入参提交完成。 */ expect(createOfferStub).toHaveBeenCalledTimes(1));
    expect(createOfferStub).toHaveBeenCalledWith({
      platform: '1688', sourceItemId: 'src-2002', title: '新款桌面置物架',
      sourceUrl: 'https://detail.example.invalid/offer/2002.html',
      costCents: 1250, shippingCents: 300, moq: 2, skus: ['白色', '黑色'], imageIds: ['101', '102'],
      importMode: 'semi_auto', notes: '已核对',
    });
    expect((await screen.findByRole('status')).textContent).toContain('货源导入成功，风险标记由服务端自动检测。');
    expect((screen.getByLabelText('上游商品 ID') as HTMLInputElement).value).toBe('');
    expect(screen.getByText('选择图片库图片（已选 0 张）')).toBeTruthy();
  });

  test('创建失败时保留已填写输入且不显示成功提示', /* 断言失败分支表单不被清空。 */ async () => {
    createOfferStub.mockResolvedValueOnce(false);
    renderPage(makeHookState({ error: '进价低于最低限制' }));
    fillValidBaseForm();
    fireEvent.click(screen.getByRole('button', { name: /选择图片库图片/ }));
    fireEvent.click(screen.getByRole('button', { name: '确认假选图' }));
    fireEvent.click(screen.getByRole('button', { name: '导入货源' }));

    await waitFor(() => /* 等待 createOffer 被调用完成。 */ expect(createOfferStub).toHaveBeenCalledTimes(1));
    expect((screen.getByLabelText('上游商品 ID') as HTMLInputElement).value).toBe('src-2002');
    expect(screen.queryByText('货源导入成功，风险标记由服务端自动检测。')).toBeNull();
  });

  test('归档与恢复触发状态变更；已归档货源禁用绑定按钮并提示原因', /* 断言归档货源不能绑定。 */ async () => {
    // activeState 同时包含一条启用中与一条已归档货源，用于对比按钮禁用状态。
    const activeState = makeHookState({ offers: [makeOffer({ id: 7, status: 'active' }), makeOffer({ id: 8, status: 'archived', title: '旧款收纳盒' })] });
    renderPage(activeState);

    // bindButtons 收集两张货源卡片的「绑定商品」按钮。
    const bindButtons = screen.getAllByRole('button', { name: '绑定商品' }) as HTMLButtonElement[];
    expect(bindButtons).toHaveLength(2);
    expect(bindButtons[0].disabled).toBe(false);
    expect(bindButtons[1].disabled).toBe(true);
    expect(bindButtons[1].title).toBe('已归档货源不能绑定');

    // archiveButtons 分别是第一张卡片的「归档」和第二张卡片的「恢复」按钮。
    const archiveButtons = screen.getAllByRole('button', { name: /^(归档|恢复)$/ });
    fireEvent.click(archiveButtons[0]);
    await waitFor(() => /* 等待归档动作调用。 */ expect(setOfferStatusStub).toHaveBeenCalledWith(7, 'archived'));
    expect((await screen.findByRole('status')).textContent).toContain('货源已归档，不再允许新建直发绑定。');

    fireEvent.click(archiveButtons[1]);
    await waitFor(() => /* 等待恢复动作调用。 */ expect(setOfferStatusStub).toHaveBeenCalledWith(8, 'active'));
  });

  test('绑定弹窗按需读取本地商品、校验必填与售价，成功提交后关闭弹窗', /* 断言绑定流程的本地校验、快捷带出与提交入参。 */ async () => {
    renderPage();
    fireEvent.click(screen.getAllByRole('button', { name: '绑定商品' })[0]);

    // dialog 是打开后的「绑定闲鱼商品」弹窗容器。
    const dialog = screen.getByRole('dialog', { name: '绑定闲鱼商品' });
    expect(loadListedItemsStub).toHaveBeenCalledWith('');

    fireEvent.click(within(dialog).getByRole('button', { name: '确认绑定' }));
    expect(within(dialog).getByText('请选择闲鱼账号并填写闲鱼商品 ID')).toBeTruthy();
    expect(bindListingStub).not.toHaveBeenCalled();

    fireEvent.change(within(dialog).getByLabelText('闲鱼账号'), { target: { value: 'acc-demo' } });
    await waitFor(() => /* 等待本地商品读取替身被调用。 */ expect(listedItemsMock).toHaveBeenCalledWith('acc-demo', expect.objectContaining({ signal: expect.any(AbortSignal) })));

    const quickSelect = within(dialog).getByLabelText('本地商品（可选快捷带出）');
    await waitFor(() => /* 等待本地商品选项渲染完成。 */ expect(within(quickSelect).getAllByRole('option').length).toBe(2));
    fireEvent.change(quickSelect, { target: { value: 'item-demo-9' } });
    expect((within(dialog).getByLabelText('闲鱼商品 ID') as HTMLInputElement).value).toBe('item-demo-9');
    expect((within(dialog).getByLabelText('闲鱼售价（元）') as HTMLInputElement).value).toBe('39.90');

    fireEvent.change(within(dialog).getByLabelText('闲鱼售价（元）'), { target: { value: '-1' } });
    fireEvent.click(within(dialog).getByRole('button', { name: '确认绑定' }));
    expect(within(dialog).getByText('请填写有效的闲鱼售价（非负、最多两位小数）')).toBeTruthy();

    fireEvent.change(within(dialog).getByLabelText('闲鱼售价（元）'), { target: { value: '29.90' } });
    fireEvent.change(within(dialog).getByLabelText('进价快照覆盖（留空继承货源）'), { target: { value: '' } });
    fireEvent.click(within(dialog).getByRole('button', { name: '确认绑定' }));

    await waitFor(() => /* 等待绑定成功并关闭弹窗。 */ expect(screen.queryByRole('dialog', { name: '绑定闲鱼商品' })).toBeNull());
    expect(bindListingStub).toHaveBeenCalledWith(7, {
      cookieId: 'acc-demo', itemId: 'item-demo-9', skuLabel: '白色', salePriceCents: 2990,
      costCents: undefined, shippingCents: 500, enabled: true,
    });
    expect((await screen.findByRole('status')).textContent).toContain('直发商品映射已保存。');
  });

  test('平台与状态筛选变更、手动刷新调用对应 Hook 回调', /* 断言筛选栏与刷新按钮事件绑定。 */ () => {
    // setPlatformFilter 是平台筛选回调替身。
    const setPlatformFilter = vi.fn();
    // setOfferStatusFilter 是货源状态筛选回调替身。
    const setOfferStatusFilter = vi.fn();
    renderPage(makeHookState({ setPlatformFilter, setOfferStatusFilter }));

    fireEvent.change(screen.getByLabelText('平台筛选'), { target: { value: '1688' } });
    expect(setPlatformFilter).toHaveBeenCalledWith('1688');
    fireEvent.change(screen.getByLabelText('货源状态筛选'), { target: { value: 'archived' } });
    expect(setOfferStatusFilter).toHaveBeenCalledWith('archived');
    fireEvent.click(screen.getByRole('button', { name: /刷新/ }));
    expect(reloadStub).toHaveBeenCalledTimes(1);
  });
});
