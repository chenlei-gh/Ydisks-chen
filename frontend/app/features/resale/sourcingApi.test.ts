import { beforeEach, describe, expect, test, vi } from 'vitest';

// clientMocks 是契约客户端三个 HTTP 方法的共享替身，避免 hoisted 工厂引用未初始化绑定。
const clientMocks = vi.hoisted(/* 创建契约客户端 GET、POST、PATCH 替身。 */ () => ({
  getMock: vi.fn(),
  postMock: vi.fn(),
  patchMock: vi.fn(),
}));

/** MockContractResult 是契约客户端单次调用返回的数据或错误容器。 */
interface MockContractResult {
  /** data 是成功响应数据。 */
  data?: unknown;
  /** error 是失败响应对象。 */
  error?: unknown;
}

/** MockControlOptions 是契约客户端调用的可选控制参数。 */
interface MockControlOptions {
  /** signal 是可选的外部取消信号。 */
  signal?: AbortSignal;
}

/** PostCallArgs 是契约客户端 POST 调用的第二参数形状。 */
interface PostCallArgs {
  /** body 是 POST 请求体对象。 */
  body: Record<string, unknown>;
}

vi.mock('./api', /* 提供货源适配器使用的契约客户端与请求执行器替身。 */ () => ({
  contractClient: { GET: clientMocks.getMock, POST: clientMocks.postMock, PATCH: clientMocks.patchMock },
  runContractRequest: /* 模拟契约执行器透传外部 signal 并在 error 存在时抛出失败。 */ async (
    execute: (signal: AbortSignal) => Promise<MockContractResult>,
    options?: MockControlOptions,
  ) => {
    // result 是契约客户端单次调用的原始返回容器。
    const result = await execute(options?.signal ?? new AbortController().signal);
    if (result.error !== undefined) throw new Error('请求失败');
    return result.data;
  },
}));

import {
  bindSourcingOfferListing,
  createSourcingOffer,
  fetchDropshipListings,
  fetchDropshipTaskDetail,
  fetchDropshipTasks,
  fetchSourcingOffers,
  fetchSourcingProviders,
  registerDropshipUpstreamOrder,
  reviewDropshipTask,
  syncDropshipTasksFromOrders,
  updateSourcingOffer,
} from './sourcingApi';
import type {
  ResaleDropshipTaskResponseTransport,
  ResaleSourcingOfferResponseTransport,
} from './api';
import type { CreateSourcingOfferInput } from './sourcingTypes';

// offerDto 是字段齐全的货源响应样本，全部标识与链接均为虚构脱敏数据。
const offerDto: ResaleSourcingOfferResponseTransport = {
  id: 7, platform: '1688', source_item_id: 'src-1001', title: '测试收纳盒', source_url: 'https://detail.example.invalid/offer/1001.html',
  cost_cents: 880, shipping_cents: 500, moq: 2, skus: ['白色', '黑色'], image_ids: ['101'], import_mode: 'manual',
  risk_flags: [], status: 'active', notes: '', created_at: 1700000000, updated_at: 1700000100,
};

// taskDto 是脱敏列表任务传输样本，不包含任何真实收件信息。
const taskDto: ResaleDropshipTaskResponseTransport = {
  id: 21, order_id: 'ord-demo-1', offer_id: 7, listing_id: 4, cookie_id: 'acc-demo', item_id: 'item-demo',
  sku_label: '白色', sale_price_cents: 1990, cost_cents: 880, shipping_cents: 500, estimated_profit_cents: 610,
  upstream_order_id: '', status: 'pending_purchase', review_reason: '', order_status: 'paid',
  receiver_name_masked: '张**', receiver_phone_masked: '****1234', receiver_region: '测试市', tracking_no: '', carrier: '',
  created_at: 1700000000, updated_at: 1700000000,
};

beforeEach(/* 每个用例前清空替身调用记录与默认实现。 */ () => {
  vi.resetAllMocks();
});

describe('货源与直发适配器', /* 验证 12 个适配器的 HTTP 方法、路径、参数、请求体与字段转换。 */ () => {
  test('fetchSourcingProviders 读取平台能力裸数组并转换字段', /* 断言 GET 路径与能力字段 camelCase 转换。 */ async () => {
    clientMocks.getMock.mockResolvedValueOnce({ data: [{ platform: '1688', display_name: '1688 批发', manual_enabled: true, api_enabled: false, status_note: '仅人工' }] });
    // providers 是转换后的平台能力列表。
    const providers = await fetchSourcingProviders();
    expect(clientMocks.getMock).toHaveBeenCalledWith('/api/v1/resale/sourcing/providers', { signal: expect.any(AbortSignal) });
    expect(providers).toEqual([{ platform: '1688', displayName: '1688 批发', manualEnabled: true, apiEnabled: false, statusNote: '仅人工' }]);
  });

  test('fetchSourcingOffers 透传非空筛选并省略 all 与空串', /* 断言货源列表查询参数精简且 signal 透传。 */ async () => {
    clientMocks.getMock.mockResolvedValue({ data: [offerDto] });
    // signal 是调用方外部取消信号。
    const signal = new AbortController().signal;
    // result 是转换后的货源列表。
    const result = await fetchSourcingOffers({ platform: '1688', status: 'active' }, { signal });
    expect(clientMocks.getMock).toHaveBeenNthCalledWith(1, '/api/v1/resale/sourcing/offers', { params: { query: { platform: '1688', status: 'active' } }, signal });
    expect(result[0]).toMatchObject({ id: 7, sourceItemId: 'src-1001', costCents: 880, imageIds: ['101'] });

    await fetchSourcingOffers({ platform: '', status: 'all' });
    expect(clientMocks.getMock).toHaveBeenNthCalledWith(2, '/api/v1/resale/sourcing/offers', expect.objectContaining({ params: { query: {} } }));
  });

  test('createSourcingOffer 不写入服务端维护的 risk_flags 与 status', /* 断言创建请求体只含允许提交的字段。 */ async () => {
    clientMocks.postMock.mockResolvedValueOnce({ data: offerDto });
    // input 是调用方提交的创建入参，额外键用于验证白名单拷贝。
    const input: CreateSourcingOfferInput = {
      platform: '1688', sourceItemId: 'src-1001', title: '测试收纳盒', sourceUrl: 'https://detail.example.invalid/offer/1001.html',
      costCents: 880, shippingCents: 500, moq: 2, skus: ['白色'], imageIds: ['101'], importMode: 'manual', notes: '核对规格',
    };
    await createSourcingOffer(input);
    // callArgs 是 POST 替身收到的路径与参数。
    const [, callArgs] = clientMocks.postMock.mock.calls[0] as unknown as [string, PostCallArgs];
    expect(clientMocks.postMock.mock.calls[0][0]).toBe('/api/v1/resale/sourcing/offers');
    expect(callArgs.body).toEqual({
      platform: '1688', source_item_id: 'src-1001', title: '测试收纳盒', source_url: 'https://detail.example.invalid/offer/1001.html',
      cost_cents: 880, shipping_cents: 500, moq: 2, skus: ['白色'], image_ids: ['101'], import_mode: 'manual', notes: '核对规格',
    });
    expect('risk_flags' in callArgs.body).toBe(false);
    expect('status' in callArgs.body).toBe(false);
  });

  test('updateSourcingOffer 只提交显式给出的修改键', /* 断言 PATCH 路径主键与部分更新请求体。 */ async () => {
    clientMocks.patchMock.mockResolvedValueOnce({ data: { ...offerDto, status: 'archived' } });
    // updated 是归档后的 UI 模型。
    const updated = await updateSourcingOffer(7, { status: 'archived' });
    expect(clientMocks.patchMock).toHaveBeenCalledWith('/api/v1/resale/sourcing/offers/{offer_id}', expect.objectContaining({
      params: { path: { offer_id: 7 } }, body: { status: 'archived' },
    }));
    expect(updated.status).toBe('archived');
  });

  test('fetchDropshipListings 与 bindSourcingOfferListing 按需携带筛选和可选覆盖值', /* 断言映射查询与绑定请求体字段省略规则。 */ async () => {
    // listingDto 是映射响应样本。
    const listingDto = {
      id: 4, offer_id: 7, cookie_id: 'acc-demo', item_id: 'item-demo', sku_label: '', sale_price_cents: 1990,
      cost_cents: 880, shipping_cents: 500, enabled: true, created_at: 1, updated_at: 2,
    };
    clientMocks.getMock.mockResolvedValueOnce({ data: [listingDto] });
    clientMocks.postMock.mockResolvedValueOnce({ data: listingDto });
    await fetchDropshipListings(7);
    expect(clientMocks.getMock).toHaveBeenCalledWith('/api/v1/resale/dropship/listings', expect.objectContaining({ params: { query: { offer_id: 7 } } }));

    await bindSourcingOfferListing(7, { cookieId: 'acc-demo', itemId: 'item-demo', skuLabel: '', salePriceCents: 1990, enabled: true });
    // bindArgs 是绑定请求参数。
    const bindArgs = clientMocks.postMock.mock.calls[0][1] as unknown as PostCallArgs;
    expect(clientMocks.postMock.mock.calls[0][0]).toBe('/api/v1/resale/sourcing/offers/{offer_id}/bind-listing');
    expect('cost_cents' in bindArgs.body).toBe(false);
    expect('shipping_cents' in bindArgs.body).toBe(false);
    expect(bindArgs.body.sale_price_cents).toBe(1990);

    clientMocks.postMock.mockResolvedValueOnce({ data: listingDto });
    await bindSourcingOfferListing(7, { cookieId: 'acc-demo', itemId: 'item-demo', skuLabel: '', salePriceCents: 1990, costCents: 900, shippingCents: 0, enabled: false });
    expect(clientMocks.postMock.mock.calls[1][1]).toEqual(expect.objectContaining({
      body: expect.objectContaining({ cost_cents: 900, shipping_cents: 0, enabled: false }),
    }));
  });

  test('fetchDropshipTasks 不泄露异常夹带的收件明文键', /* 断言列表映射逐字段白名单转换并支持状态筛选。 */ async () => {
    // tainted 模拟异常服务端在列表响应里夹带明文键的情况。
    const tainted = {
      ...taskDto,
      receiver_name: '测试明文',
      receiver_phone: '13800000000',
      receiver_address: '测试路0号',
    } as unknown as ResaleDropshipTaskResponseTransport;
    clientMocks.getMock.mockResolvedValueOnce({ data: [tainted] });
    // tasks 是适配器返回的脱敏任务列表。
    const tasks = await fetchDropshipTasks('pending_purchase');
    expect(clientMocks.getMock).toHaveBeenCalledWith('/api/v1/resale/dropship/tasks', expect.objectContaining({ params: { query: { status: 'pending_purchase' } } }));
    expect(tasks).toHaveLength(1);
    expect('receiverName' in tasks[0]).toBe(false);
    expect('receiverPhone' in tasks[0]).toBe(false);
    expect('receiverAddress' in tasks[0]).toBe(false);
    expect(JSON.stringify(tasks)).not.toContain('13800000000');
    expect(JSON.stringify(tasks)).not.toContain('测试路0号');
  });

  test('syncDropshipTasksFromOrders 不传 body 并透传 limit', /* 断言本地同步请求无请求体且转换计数结果。 */ async () => {
    clientMocks.postMock.mockResolvedValueOnce({ data: { scanned_count: 12, created_count: 3, skipped_count: 9 } });
    // result 是本地同步计数。
    const result = await syncDropshipTasksFromOrders(50);
    expect(clientMocks.postMock).toHaveBeenCalledTimes(1);
    // syncArgs 是同步调用第二参数。
    const syncArgs = clientMocks.postMock.mock.calls[0][1] as Record<string, unknown>;
    expect(clientMocks.postMock.mock.calls[0][0]).toBe('/api/v1/resale/dropship/tasks/sync');
    expect('body' in syncArgs).toBe(false);
    expect(syncArgs.params).toEqual({ query: { limit: 50 } });
    expect(result).toEqual({ scannedCount: 12, createdCount: 3, skippedCount: 9 });
  });

  test('fetchDropshipTaskDetail 显式按主键读取审计详情并映射明文', /* 断言详情路径参数与详情模型字段。 */ async () => {
    clientMocks.getMock.mockResolvedValueOnce({
      data: {
        ...taskDto, receiver_name_masked: '', receiver_phone_masked: '',
        receiver_name: '测试姓名', receiver_phone: '13800000000', receiver_address: '测试路0号', receiver_city: '测试市',
      },
    });
    // detail 是详情模型。
    const detail = await fetchDropshipTaskDetail(21);
    expect(clientMocks.getMock).toHaveBeenCalledWith('/api/v1/resale/dropship/tasks/{task_id}', expect.objectContaining({ params: { path: { task_id: 21 } } }));
    expect(detail).toMatchObject({ receiverName: '测试姓名', receiverPhone: '13800000000', receiverAddress: '测试路0号', receiverCity: '测试市' });
  });

  test('registerDropshipUpstreamOrder 与 reviewDropshipTask 提交去空白后的字段', /* 断言登记与核查路径、请求体及 signal 透传。 */ async () => {
    clientMocks.postMock.mockResolvedValue({ data: taskDto });
    // signal 是外部取消信号。
    const signal = new AbortController().signal;
    await registerDropshipUpstreamOrder(21, '  up-900  ', '  已核对  ', { signal });
    expect(clientMocks.postMock).toHaveBeenNthCalledWith(1, '/api/v1/resale/dropship/tasks/{task_id}/upstream-order', {
      params: { path: { task_id: 21 } }, body: { upstream_order_id: 'up-900', note: '已核对' }, signal,
    });

    await reviewDropshipTask(21, 'needs_review', '  上游缺货  ', { signal });
    expect(clientMocks.postMock).toHaveBeenNthCalledWith(2, '/api/v1/resale/dropship/tasks/{task_id}/review', {
      params: { path: { task_id: 21 } }, body: { status: 'needs_review', reason: '上游缺货' }, signal,
    });
  });

  test('列表接口在非数组响应与缺省筛选下返回空数组且不拼多余参数', /* 断言防御性非数组归一与可选查询省略。 */ async () => {
    clientMocks.getMock.mockResolvedValue({ data: undefined });
    expect(await fetchSourcingProviders()).toEqual([]);
    expect(await fetchSourcingOffers()).toEqual([]);
    expect(await fetchDropshipListings(undefined)).toEqual([]);
    expect(await fetchDropshipListings(0)).toEqual([]);
    expect(await fetchDropshipTasks('all')).toEqual([]);
    expect(clientMocks.getMock).toHaveBeenNthCalledWith(2, '/api/v1/resale/sourcing/offers', expect.objectContaining({ params: { query: {} } }));
    expect(clientMocks.getMock).toHaveBeenNthCalledWith(3, '/api/v1/resale/dropship/listings', expect.objectContaining({ params: { query: {} } }));
    expect(clientMocks.getMock).toHaveBeenNthCalledWith(4, '/api/v1/resale/dropship/listings', expect.objectContaining({ params: { query: {} } }));
    expect(clientMocks.getMock).toHaveBeenNthCalledWith(5, '/api/v1/resale/dropship/tasks', expect.objectContaining({ params: { query: {} } }));
  });

  test('updateSourcingOffer 与 registerDropshipUpstreamOrder 省略空备注', /* 断言 notes 单独修改与空备注省略。 */ async () => {
    clientMocks.patchMock.mockResolvedValueOnce({ data: { ...offerDto, notes: '仅改备注' } });
    await updateSourcingOffer(7, { notes: '仅改备注' });
    expect(clientMocks.patchMock).toHaveBeenCalledWith('/api/v1/resale/sourcing/offers/{offer_id}', expect.objectContaining({
      body: { notes: '仅改备注' },
    }));

    clientMocks.postMock.mockResolvedValue({ data: taskDto });
    await registerDropshipUpstreamOrder(21, 'up-77', '   ');
    await registerDropshipUpstreamOrder(21, 'up-78');
    expect(clientMocks.postMock).toHaveBeenNthCalledWith(1, '/api/v1/resale/dropship/tasks/{task_id}/upstream-order', expect.objectContaining({
      body: { upstream_order_id: 'up-77' },
    }));
    expect(clientMocks.postMock).toHaveBeenNthCalledWith(2, '/api/v1/resale/dropship/tasks/{task_id}/upstream-order', expect.objectContaining({
      body: { upstream_order_id: 'up-78' },
    }));
  });
});
