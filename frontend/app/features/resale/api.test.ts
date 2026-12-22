import { beforeEach, describe, expect, test, vi } from 'vitest';

// 契约客户端替身：每个 HTTP 方法记录调用参数。
const { getMock, postMock, putMock, deleteMock } = vi.hoisted(/* clientMocksFactory 创建四个 HTTP 方法替身。 */ () => ({ getMock: vi.fn(), postMock: vi.fn(), putMock: vi.fn(), deleteMock: vi.fn() }));

vi.mock('../../../shared/api-contract/client', /* contractModuleFactory 提供转卖台账 API 适配所需的契约依赖。 */ () => ({
  // contractClient 只暴露本适配器用到的方法。
  contractClient: { GET: getMock, POST: postMock, PUT: putMock, DELETE: deleteMock },
  // runContractRequest 执行适配器传入的请求回调并返回 data。
  runContractRequest: /* executeMock 直接执行请求回调。 */ async (/* execute 是适配器构造的请求动作。 */ execute: (signal: AbortSignal) => Promise<{ /** data 是成功响应体。 */ data?: unknown }>) => (await execute(new AbortController().signal)).data,
}));

import {
  createResalePurchase,
  deleteResalePurchase,
  getResaleCostSettings,
  getResalePurchase,
  listResalePurchases,
  saveResaleCostSettings,
  toCostSettings,
  toPurchase,
  updateResalePurchase,
} from './api';
import type { ResalePurchaseDraft } from './types';

// purchaseTransport 是转换测试使用的完整采购单传输对象，金额为服务端元字符串。
const purchaseTransport = {
  id: 3, source_item_id: 'src-1', source_url: 'https://example.invalid/item', title: 'iPad Pro', category: '平板电脑',
  condition_note: '屏幕无划痕', accessories: '原装充电器', buy_price: '100.00', buy_shipping: '10.00',
  sell_shipping: '0.00', target_profit: '30.00', expected_price: '0.00', floor_price: '144.33',
  status: 'pending_inspect' as const, listed_cookie_id: '', listed_item_id: '', bought_at: 0, created_at: 1, updated_at: 2,
};

// costSettingsTransport 是转换测试使用的成本参数传输对象，费率单位为万分比。
const costSettingsTransport = { platform_fee_bps: 100, return_loss_bps: 200, default_sell_shipping: '12.00', default_target_profit: '30.00', updated_at: 9 };

// draft 是创建与更新测试共用的最小合法采购单草稿。
const draft: ResalePurchaseDraft = {
  sourceItemId: 'src-1', sourceUrl: '', title: 'iPad Pro', category: '平板电脑', conditionNote: '', accessories: '',
  buyPrice: '100.00', buyShipping: '10.00', sellShipping: '', targetProfit: '', expectedPrice: '',
  status: 'pending_inspect', listedCookieId: '', listedItemId: '', boughtAt: 0,
};

describe('转卖台账 API 适配器', /* 台账 API 测试覆盖 DTO 转换、筛选参数与请求映射。 */ () => {
  beforeEach(/* 当前回调重置所有契约客户端替身。 */ () => {
    vi.clearAllMocks();
    getMock.mockResolvedValue({ data: [] });
    postMock.mockResolvedValue({ data: purchaseTransport });
    putMock.mockResolvedValue({ data: purchaseTransport });
    deleteMock.mockResolvedValue({ data: { success: true } });
  });

  test('采购单传输对象转换为 UI 模型并保留服务端金额字符串', /* 当前回调验证字段改名与金额不换算。 */ () => {
    // model 是转换后的 UI 模型。
    const model = toPurchase(purchaseTransport);
    expect(model).toEqual({
      id: 3, sourceItemId: 'src-1', sourceUrl: 'https://example.invalid/item', title: 'iPad Pro', category: '平板电脑',
      conditionNote: '屏幕无划痕', accessories: '原装充电器', buyPrice: '100.00', buyShipping: '10.00',
      sellShipping: '0.00', targetProfit: '30.00', expectedPrice: '0.00', floorPrice: '144.33',
      status: 'pending_inspect', listedCookieId: '', listedItemId: '', boughtAt: 0, createdAt: 1, updatedAt: 2,
    });
  });

  test('成本参数传输对象转换为 UI 模型并保留万分比整数', /* 当前回调验证费率不被提前换算成百分比。 */ () => {
    expect(toCostSettings(costSettingsTransport)).toEqual({ platformFeeBps: 100, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00', updatedAt: 9 });
  });

  test('列表请求在无筛选时不带查询参数', /* 当前回调验证全部状态不产生 status 查询。 */ async () => {
    await listResalePurchases('');
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/purchases', expect.not.objectContaining({ params: expect.anything() }));
  });

  test('列表请求在有筛选时携带状态查询参数', /* 当前回调验证筛选下推到服务端而不是本地过滤。 */ async () => {
    await listResalePurchases('listed');
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/purchases', expect.objectContaining({ params: { query: { status: 'listed' } } }));
  });

  test('列表响应为非数组时归一化为空列表', /* 当前回调验证异常载荷不会让页面崩溃。 */ async () => {
    getMock.mockResolvedValue({ data: null });
    expect(await listResalePurchases('')).toEqual([]);
  });

  test('单条查询按数字主键请求并返回 UI 模型', /* 当前回调验证路径参数使用生成契约的数字类型。 */ async () => {
    getMock.mockResolvedValue({ data: purchaseTransport });
    // model 是单条查询返回的 UI 模型。
    const model = await getResalePurchase(3);
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/purchases/{purchase_id}', expect.objectContaining({ params: { path: { purchase_id: 3 } } }));
    expect(model.floorPrice).toBe('144.33');
  });

  test('创建与更新都提交不含底价的契约请求体', /* 当前回调验证底价字段不会被前端伪造。 */ async () => {
    await createResalePurchase(draft);
    // createdBody 是创建请求实际提交的请求体。
    const createdBody = postMock.mock.calls[0][1].body;
    expect(createdBody).not.toHaveProperty('floor_price');
    expect(createdBody.status).toBe('pending_inspect');
    expect(createdBody.buy_price).toBe('100.00');
    await updateResalePurchase(3, draft);
    expect(putMock).toHaveBeenCalledWith('/api/v1/resale/purchases/{purchase_id}', expect.objectContaining({ params: { path: { purchase_id: 3 } } }));
    expect(putMock.mock.calls[0][1].body).not.toHaveProperty('floor_price');
  });

  test('空状态草稿提交时回落到待验货', /* 当前回调验证服务端默认值不被空串覆盖。 */ async () => {
    await createResalePurchase({ ...draft, status: '' });
    expect(postMock.mock.calls[0][1].body.status).toBe('pending_inspect');
  });

  test('删除采购单按主键发起删除请求', /* 当前回调验证删除路径与主键映射。 */ async () => {
    await deleteResalePurchase(5);
    expect(deleteMock).toHaveBeenCalledWith('/api/v1/resale/purchases/{purchase_id}', expect.objectContaining({ params: { path: { purchase_id: 5 } } }));
  });

  test('成本参数读取与保存使用版本化端点', /* 当前回调验证成本参数端点与请求体字段。 */ async () => {
    getMock.mockResolvedValue({ data: costSettingsTransport });
    // settings 是读取返回的 UI 模型。
    const settings = await getResaleCostSettings();
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/cost-settings', expect.anything());
    expect(settings.platformFeeBps).toBe(100);

    putMock.mockResolvedValue({ data: costSettingsTransport });
    await saveResaleCostSettings({ platformFeeBps: 100, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00' });
    expect(putMock).toHaveBeenCalledWith('/api/v1/resale/cost-settings', expect.objectContaining({ body: { platform_fee_bps: 100, return_loss_bps: 200, default_sell_shipping: '12.00', default_target_profit: '30.00' } }));
  });
});
