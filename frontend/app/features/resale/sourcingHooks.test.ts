// @vitest-environment jsdom
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { listResaleAccountOptions, listResaleListedItems } from './api';
import { useResaleDropship, useResaleSourcing } from './sourcingHooks';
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
  BindDropshipListingInput,
  CreateSourcingOfferInput,
  ResaleDropshipListing,
  ResaleDropshipTask,
  ResaleDropshipSyncResult,
  ResaleDropshipTaskDetail,
  ResaleSourcingOffer,
  ResaleSourcingProvider,
} from './sourcingTypes';
import type { ResaleAccountOption, ResaleListedItem } from './types';

vi.mock('./api', /* 提供账号摘要与本地商品只读接口替身，不访问真实后端。 */ () => ({
  listResaleAccountOptions: vi.fn(),
  listResaleListedItems: vi.fn(),
}));

vi.mock('./sourcingApi', /* 提供货源与直发全部适配器接口替身，验证 Hook 状态机与竞态保护。 */ () => ({
  bindSourcingOfferListing: vi.fn(),
  createSourcingOffer: vi.fn(),
  fetchDropshipListings: vi.fn(),
  fetchDropshipTaskDetail: vi.fn(),
  fetchDropshipTasks: vi.fn(),
  fetchSourcingOffers: vi.fn(),
  fetchSourcingProviders: vi.fn(),
  registerDropshipUpstreamOrder: vi.fn(),
  reviewDropshipTask: vi.fn(),
  syncDropshipTasksFromOrders: vi.fn(),
  updateSourcingOffer: vi.fn(),
}));

// accountsMock 是闲鱼账号摘要读取替身。
const accountsMock = vi.mocked(listResaleAccountOptions);
// listedItemsMock 是本地商品列表读取替身。
const listedItemsMock = vi.mocked(listResaleListedItems);
// providersMock 是平台能力读取替身。
const providersMock = vi.mocked(fetchSourcingProviders);
// offersMock 是货源列表读取替身。
const offersMock = vi.mocked(fetchSourcingOffers);
// createOfferMock 是货源创建写入替身。
const createOfferMock = vi.mocked(createSourcingOffer);
// updateOfferMock 是货源状态更新写入替身。
const updateOfferMock = vi.mocked(updateSourcingOffer);
// listingsMock 是直发映射列表读取替身。
const listingsMock = vi.mocked(fetchDropshipListings);
// bindListingMock 是直发商品绑定写入替身。
const bindListingMock = vi.mocked(bindSourcingOfferListing);
// tasksMock 是脱敏任务列表读取替身。
const tasksMock = vi.mocked(fetchDropshipTasks);
// taskDetailMock 是审计详情读取替身。
const taskDetailMock = vi.mocked(fetchDropshipTaskDetail);
// syncTasksMock 是本地订单同步替身。
const syncTasksMock = vi.mocked(syncDropshipTasksFromOrders);
// registerUpstreamMock 是上游采购单号登记替身。
const registerUpstreamMock = vi.mocked(registerDropshipUpstreamOrder);
// reviewTaskMock 是人工核查状态迁移替身。
const reviewTaskMock = vi.mocked(reviewDropshipTask);

/** Deferred 描述可由测试手动完成或拒绝的延迟 Promise 句柄。 */
interface Deferred<T> {
  /** promise 是等待手动完成的延迟结果。 */
  promise: Promise<T>;
  /** resolve 用给定值完成延迟结果。 */
  resolve: (value: T) => void;
  /** reject 用给定原因拒绝延迟结果。 */
  reject: (reason: unknown) => void;
}

/** createDeferred 创建可精确控制完成时序的 Promise，用于模拟慢响应与并发交错。 */
function createDeferred<T>(): Deferred<T> {
  // resolveFn 保存执行器注入的完成函数。
  let resolveFn: (value: T) => void = () => {};
  // rejectFn 保存执行器注入的拒绝函数。
  let rejectFn: (reason: unknown) => void = () => {};
  // promise 是交由测试控制时序的延迟结果。
  const promise = new Promise<T>((resolve, reject) => /* 捕获 Promise 完成与拒绝句柄。 */ {
    resolveFn = resolve;
    rejectFn = reject;
  });
  return { promise, resolve: resolveFn, reject: rejectFn };
}

/** neverResolve 返回永不完成的 Promise，用于隔离 Hook 本地状态更新与服务端重读覆盖。 */
const neverResolve = <T,>(): Promise<T> => new Promise<T>(() => {});

// providerSample 是 1688 仅人工导入的能力样本。
const providerSample: ResaleSourcingProvider = {
  platform: '1688', displayName: '1688 批发', manualEnabled: true, apiEnabled: false, statusNote: '官方 API 未接入',
};

// accountSample 是虚构脱敏的闲鱼账号摘要。
const accountSample: ResaleAccountOption = { id: 'acc-demo', nickname: '测试店铺号', username: 'demo', enabled: true, hasCookie: true };

// listedItemSample 是虚构脱敏的本地在售商品。
const listedItemSample: ResaleListedItem = {
  id: 1, cookieId: 'acc-demo', itemId: 'item-demo', title: '测试收纳盒', category: '收纳', price: '29.90',
  image: '', isMultiSpec: false, multiQuantityDelivery: false,
};

/** makeOffer 构造一条虚构货源样本。 */
const makeOffer = (overrides: Partial<ResaleSourcingOffer> = {}): ResaleSourcingOffer => ({
  id: 7, platform: '1688', sourceItemId: 'src-1001', title: '测试收纳盒', sourceUrl: 'https://detail.example.invalid/offer/1001.html',
  costCents: 880, shippingCents: 500, moq: 2, skus: ['白色', '黑色'], imageIds: ['101'], importMode: 'manual',
  riskFlags: [], status: 'active', notes: '', createdAt: 1700000000, updatedAt: 1700000100, ...overrides,
});

/** makeListing 构造一条虚构直发映射样本。 */
const makeListing = (overrides: Partial<ResaleDropshipListing> = {}): ResaleDropshipListing => ({
  id: 4, offerId: 7, cookieId: 'acc-demo', itemId: 'item-demo', skuLabel: '白色', salePriceCents: 1990,
  costCents: 880, shippingCents: 500, enabled: true, createdAt: 1, updatedAt: 2, ...overrides,
});

/** makeTask 构造一条只含脱敏收件字段的直发任务样本。 */
const makeTask = (overrides: Partial<ResaleDropshipTask> = {}): ResaleDropshipTask => ({
  id: 21, orderId: 'ord-demo-1', offerId: 7, listingId: 4, cookieId: 'acc-demo', itemId: 'item-demo',
  skuLabel: '白色', salePriceCents: 1990, costCents: 880, shippingCents: 500, estimatedProfitCents: 610,
  upstreamOrderId: '', status: 'pending_purchase', reviewReason: '', orderStatus: 'paid',
  receiverNameMasked: '张**', receiverPhoneMasked: '****1234', receiverRegion: '测试市', trackingNo: '', carrier: '',
  createdAt: 1700000000, updatedAt: 1700000000, ...overrides,
});

/** makeDetail 构造一条仅在详情弹窗生命周期持有的审计详情样本。 */
const makeDetail = (task: ResaleDropshipTask): ResaleDropshipTaskDetail => ({
  task, receiverName: '测试姓名', receiverPhone: '13800000000', receiverAddress: '测试路0号', receiverCity: '测试市',
});

// createInputSample 是已通过本地校验的创建货源入参样本。
const createInputSample: CreateSourcingOfferInput = {
  platform: '1688', sourceItemId: 'src-1001', title: '测试收纳盒', sourceUrl: 'https://detail.example.invalid/offer/1001.html',
  costCents: 880, shippingCents: 500, moq: 2, skus: ['白色'], imageIds: ['101'], importMode: 'manual', notes: '',
};

// bindInputSample 是绑定闲鱼商品入参样本。
const bindInputSample: BindDropshipListingInput = {
  cookieId: 'acc-demo', itemId: 'item-demo', skuLabel: '白色', salePriceCents: 1990, enabled: true,
};

/** setupSourcingDefaults 为货源 Hook 测试配置默认异步成功响应。 */
function setupSourcingDefaults(): void {
  providersMock.mockResolvedValue([providerSample]);
  accountsMock.mockResolvedValue([accountSample]);
  offersMock.mockResolvedValue([makeOffer()]);
  listingsMock.mockResolvedValue([makeListing()]);
  listedItemsMock.mockResolvedValue([listedItemSample]);
}

/** setupDropshipDefaults 为直发队列 Hook 测试配置默认异步成功响应。 */
function setupDropshipDefaults(): void {
  offersMock.mockResolvedValue([makeOffer()]);
  tasksMock.mockResolvedValue([makeTask()]);
}

beforeEach(/* 每个用例前重置全部替身的调用记录与实现。 */ () => {
  vi.resetAllMocks();
});

afterEach(/* 每个用例后卸载 Hook 并清理挂载节点，避免跨用例残留订阅。 */ () => {
  cleanup();
});

describe('useResaleSourcing', /* 验证货源导入 Hook 的初始化、竞态保护、防连击与写入语义。 */ () => {
  test('挂载时并行加载平台能力、账号与当前筛选列表，按需读取本地商品', /* 断言初始化数据与本地商品按需加载行为。 */ async () => {
    setupSourcingDefaults();
    const rendered = renderHook(() => /* 渲染货源导入 Hook。 */ useResaleSourcing());

    await waitFor(() => /* 等待初始化加载全部完成。 */ expect(rendered.result.current.loading).toBe(false));
    expect(rendered.result.current.providers).toEqual([providerSample]);
    expect(rendered.result.current.accounts).toEqual([accountSample]);
    expect(rendered.result.current.offers).toHaveLength(1);
    expect(rendered.result.current.listings).toHaveLength(1);
    expect(listedItemsMock).not.toHaveBeenCalled();

    act(() => /* 触发按需读取指定账号本地商品。 */ { rendered.result.current.loadListedItems('  acc-demo  '); });
    await waitFor(() => /* 等待本地商品加载结束。 */ expect(rendered.result.current.listedItemsLoading).toBe(false));
    expect(listedItemsMock).toHaveBeenCalledWith('acc-demo', { signal: expect.any(AbortSignal) });
    expect(rendered.result.current.listedItems).toEqual([listedItemSample]);
    expect(rendered.result.current.listedItemsCookieId).toBe('acc-demo');

    act(() => /* 传入空白账号时清空已缓存本地商品。 */ { rendered.result.current.loadListedItems('   '); });
    expect(rendered.result.current.listedItems).toEqual([]);
    expect(rendered.result.current.listedItemsCookieId).toBe('');
  });

  test('筛选切换时 A 慢 B 快，旧筛选迟到响应不覆盖新筛选结果且旧请求被中止', /* 断言筛选代次与 AbortController 竞态保护。 */ async () => {
    setupSourcingDefaults();
    // slowFirst 是旧平台筛选延迟返回的货源列表句柄。
    const slowFirst = createDeferred<ResaleSourcingOffer[]>();
    // oldOffer 是旧平台筛选下才应出现的货源。
    const oldOffer = makeOffer({ id: 1, title: '旧平台货源' });
    // newOffer 是切换后的新平台筛选下应展示的货源。
    const newOffer = makeOffer({ id: 2, title: '新平台货源' });
    offersMock.mockReset();
    offersMock.mockImplementationOnce(() => /* 首笔列表读取交由测试手动放行。 */ slowFirst.promise).mockResolvedValueOnce([newOffer]);

    // rendered 是挂载后的货源 Hook 渲染句柄。
    const rendered = renderHook(() => /* 渲染货源导入 Hook 以测试筛选竞态。 */ useResaleSourcing());
    // firstSignal 是首次列表读取收到的外部取消信号。
    const firstSignal = offersMock.mock.calls[0][1]?.signal as AbortSignal;

    act(() => /* 切换到另一平台筛选以发起第二次读取。 */ { rendered.result.current.setPlatformFilter('pdd_wholesale'); });
    await waitFor(() => /* 等待新筛选结果写入。 */ expect(rendered.result.current.offers).toEqual([newOffer]));
    expect(firstSignal.aborted).toBe(true);
    expect(offersMock.mock.calls[1][0]).toMatchObject({ platform: 'pdd_wholesale' });

    await act(async () => /* 放行旧筛选迟到响应并刷新微任务队列。 */ {
      slowFirst.resolve([oldOffer]);
      await slowFirst.promise;
    });
    expect(rendered.result.current.offers).toEqual([newOffer]);
    expect(rendered.result.current.loading).toBe(false);
  });

  test('createOffer 成功触发列表重读，失败写入 error 且不刷新列表', /* 断言创建成败分支与 reloadNonce 刷新语义。 */ async () => {
    setupSourcingDefaults();
    createOfferMock.mockResolvedValueOnce(makeOffer({ id: 99 }));
    const rendered = renderHook(() => /* 渲染货源导入 Hook 以测试创建动作。 */ useResaleSourcing());
    await waitFor(() => /* 等待初始列表读取结束。 */ expect(rendered.result.current.loading).toBe(false));
    const initialListReads = offersMock.mock.calls.length;

    let createOk = false;
    await act(async () => /* 执行一次成功的货源创建。 */ {
      createOk = await rendered.result.current.createOffer(createInputSample);
    });
    expect(createOk).toBe(true);
    await waitFor(() => /* 等待创建后的列表重读完成。 */ expect(offersMock.mock.calls.length).toBe(initialListReads + 1));
    expect(rendered.result.current.saving).toBe(false);

    createOfferMock.mockRejectedValueOnce(new Error('货源进价或图片不合法'));
    let failedOk = true;
    await act(async () => /* 执行一次服务端拒绝的货源创建。 */ {
      failedOk = await rendered.result.current.createOffer(createInputSample);
    });
    expect(failedOk).toBe(false);
    expect(rendered.result.current.error).toBe('货源进价或图片不合法');
    expect(offersMock.mock.calls.length).toBe(initialListReads + 1);

    act(() => /* 清空页内错误横幅。 */ { rendered.result.current.clearError(); });
    expect(rendered.result.current.error).toBe('');
  });

  test('bindListing 成功触发映射列表重读，失败写 error 且不刷新列表', /* 断言绑定入参透传、成败刷新与失败错误路径。 */ async () => {
    setupSourcingDefaults();
    bindListingMock.mockResolvedValueOnce(makeListing({ id: 12, itemId: 'item-new' }));
    const rendered = renderHook(() => /* 渲染货源导入 Hook 以测试商品绑定动作。 */ useResaleSourcing());
    await waitFor(() => /* 等待初始映射列表就绪。 */ expect(rendered.result.current.loading).toBe(false));
    const initialReads = listingsMock.mock.calls.length;

    let ok = false;
    await act(async () => /* 提交一次成功绑定。 */ {
      ok = await rendered.result.current.bindListing(7, bindInputSample);
    });
    expect(ok).toBe(true);
    expect(bindListingMock).toHaveBeenCalledWith(7, bindInputSample, { signal: expect.any(AbortSignal) });
    await waitFor(() => /* 等待绑定后触发的映射重读。 */ expect(listingsMock.mock.calls.length).toBe(initialReads + 1));

    bindListingMock.mockRejectedValueOnce(new Error('已归档货源不能新建绑定'));
    let failOk = true;
    await act(async () => /* 提交一次被服务端拒绝的绑定。 */ {
      failOk = await rendered.result.current.bindListing(7, bindInputSample);
    });
    expect(failOk).toBe(false);
    expect(rendered.result.current.error).toBe('已归档货源不能新建绑定');
    expect(listingsMock.mock.calls.length).toBe(initialReads + 1);
  });

  test('setOfferStatus 原地更新列表对应项且不触发整表重读', /* 断言归档/恢复仅替换对应货源对象。 */ async () => {
    setupSourcingDefaults();
    offersMock.mockResolvedValue([makeOffer({ id: 7 }), makeOffer({ id: 8, title: '另一件货源' })]);
    updateOfferMock.mockResolvedValueOnce(makeOffer({ id: 7, status: 'archived' }));
    const rendered = renderHook(() => /* 渲染货源导入 Hook 以测试原地状态更新。 */ useResaleSourcing());
    await waitFor(() => /* 等待初始两条货源就绪。 */ expect(rendered.result.current.offers).toHaveLength(2));
    const readsBefore = offersMock.mock.calls.length;

    let changed = false;
    await act(async () => /* 归档第一条货源。 */ {
      changed = await rendered.result.current.setOfferStatus(7, 'archived');
    });
    expect(changed).toBe(true);
    expect(rendered.result.current.offers[0].status).toBe('archived');
    expect(rendered.result.current.offers[1].title).toBe('另一件货源');
    expect(offersMock.mock.calls.length).toBe(readsBefore);
  });

  test('写入在飞时拒绝重复写入（防连击），卸载时中止在飞读取信号', /* 断言共享写槽位互斥与卸载清理。 */ async () => {
    setupSourcingDefaults();
    // slowCreate 是用于占用写槽位的慢创建响应句柄。
    const slowCreate = createDeferred<ResaleSourcingOffer>();
    createOfferMock.mockReturnValueOnce(slowCreate.promise);
    const rendered = renderHook(() => /* 渲染货源导入 Hook 以测试防连击。 */ useResaleSourcing());
    await waitFor(() => /* 等待初始化读取结束。 */ expect(rendered.result.current.loading).toBe(false));

    // firstWrite 是占用写入槽位的首笔创建 Promise。
    let firstWrite: Promise<boolean> = Promise.resolve(false);
    act(() => /* 发起首笔慢创建但不立即完成。 */ {
      firstWrite = rendered.result.current.createOffer(createInputSample);
    });
    expect(rendered.result.current.saving).toBe(true);

    let duplicateCreate = true;
    let concurrentStatus = true;
    await act(async () => /* 在首笔写入未完成时并发发起创建与归档。 */ {
      duplicateCreate = await rendered.result.current.createOffer(createInputSample);
      concurrentStatus = await rendered.result.current.setOfferStatus(7, 'archived');
    });
    expect(duplicateCreate).toBe(false);
    expect(concurrentStatus).toBe(false);
    expect(createOfferMock).toHaveBeenCalledTimes(1);
    expect(updateOfferMock).not.toHaveBeenCalled();

    await act(async () => /* 完成首笔创建并验证写槽释放。 */ {
      slowCreate.resolve(makeOffer());
      await firstWrite;
    });
    expect(rendered.result.current.saving).toBe(false);

    offersMock.mockImplementationOnce((_filter, options) => /* 捕获卸载前最后一次列表读取信号。 */ new Promise((_resolve, reject) => {
      options?.signal?.addEventListener('abort', () => /* 信号中止时拒绝模拟迟到请求。 */ reject(new Error('请求已取消')), { once: true });
    }));
    act(() => /* 触发一次手动刷新以持有在飞请求。 */ { rendered.result.current.reload(); });
    // lastSignal 是卸载前最后一笔在飞列表读取的取消信号。
    const lastSignal = offersMock.mock.calls[offersMock.mock.calls.length - 1][1]?.signal as AbortSignal;
    rendered.unmount();
    expect(lastSignal.aborted).toBe(true);
  });
});

describe('useResaleDropship', /* 验证直发待采购 Hook 的详情脱敏边界、状态筛选、写入幂等与防连击。 */ () => {
  test('挂载只读取脱敏列表与货源，绝不自动调用审计详情接口', /* 断言详情接口零调用，只有显式 openDetail 才读取明文。 */ async () => {
    setupDropshipDefaults();
    taskDetailMock.mockResolvedValue(makeDetail(makeTask()));
    const rendered = renderHook(() => /* 渲染直发待采购 Hook。 */ useResaleDropship());

    await waitFor(() => /* 等待脱敏任务列表就绪。 */ expect(rendered.result.current.loading).toBe(false));
    expect(rendered.result.current.tasks).toHaveLength(1);
    expect(rendered.result.current.offers).toHaveLength(1);
    expect(rendered.result.current.detail).toBeNull();
    expect(rendered.result.current.detailTaskId).toBeNull();
    expect(taskDetailMock).not.toHaveBeenCalled();
    expect(JSON.stringify(rendered.result.current.tasks[0])).not.toContain('13800000000');
  });

  test('详情 A 慢 B 快只保留 B，且切换到 B 时中止 A 的请求信号', /* 断言详情代次与任务主键双重校验。 */ async () => {
    setupDropshipDefaults();
    // slowA 是任务 A 延迟返回的详情句柄。
    const slowA = createDeferred<ResaleDropshipTaskDetail>();
    // taskA 是先打开后切走的慢详情所属任务。
    const taskA = makeTask({ id: 21, orderId: 'ord-A' });
    // taskB 是后打开并应立即展示详情的目标任务。
    const taskB = makeTask({ id: 22, orderId: 'ord-B' });
    taskDetailMock.mockReset();
    taskDetailMock.mockImplementationOnce(() => /* 首笔详情读取交由测试手动放行。 */ slowA.promise).mockResolvedValueOnce(makeDetail(taskB));

    // rendered 是挂载后的直发 Hook 渲染句柄。
    const rendered = renderHook(() => /* 渲染直发待采购 Hook 以测试详情切换竞态。 */ useResaleDropship());
    await waitFor(() => /* 等待初始任务列表加载完成。 */ expect(rendered.result.current.loading).toBe(false));

    act(() => /* 先打开任务 A 的详情。 */ { rendered.result.current.openDetail(21); });
    expect(rendered.result.current.detailTaskId).toBe(21);
    expect(rendered.result.current.detailLoading).toBe(true);
    const signalA = taskDetailMock.mock.calls[0][1]?.signal as AbortSignal;

    act(() => /* 在 A 未返回时改开任务 B 的详情。 */ { rendered.result.current.openDetail(22); });
    expect(signalA.aborted).toBe(true);
    await waitFor(() => /* 等待 B 的详情写入。 */ expect(rendered.result.current.detail?.task.id).toBe(22));
    expect(rendered.result.current.detail?.receiverPhone).toBe('13800000000');
    expect(rendered.result.current.detailTaskId).toBe(22);

    await act(async () => /* 放行 A 的迟到响应并确认其被丢弃。 */ {
      slowA.resolve(makeDetail(taskA));
      await slowA.promise;
    });
    expect(rendered.result.current.detail?.task.id).toBe(22);
    expect(rendered.result.current.detailTaskId).toBe(22);
  });

  test('closeDetail 与切换状态筛选立即清空详情明文并中止在飞详情，旧筛选任务响应不覆盖新列表', /* 断言明文清理与筛选竞态保护。 */ async () => {
    setupDropshipDefaults();
    // slowDetail 是切换筛选前尚未返回的详情延迟句柄。
    const slowDetail = createDeferred<ResaleDropshipTaskDetail>();
    // slowOldTasks 是旧状态筛选下延迟返回的任务列表句柄。
    const slowOldTasks = createDeferred<ResaleDropshipTask[]>();
    taskDetailMock.mockReturnValueOnce(slowDetail.promise);
    tasksMock.mockReset();
    tasksMock.mockResolvedValueOnce([makeTask({ id: 21, status: 'pending_purchase' })])
      .mockImplementationOnce(() => /* 旧筛选列表读取交由测试手动放行。 */ slowOldTasks.promise)
      .mockResolvedValueOnce([makeTask({ id: 30, status: 'needs_review' })]);

    // rendered 是挂载后的直发 Hook 渲染句柄。
    const rendered = renderHook(() => /* 渲染直发待采购 Hook 以测试清理语义。 */ useResaleDropship());
    await waitFor(() => /* 等待初始 pending 任务就绪。 */ expect(rendered.result.current.tasks).toHaveLength(1));

    act(() => /* 打开一条详情使在飞请求挂起。 */ { rendered.result.current.openDetail(21); });
    // detailSignal 是切换筛选前那笔详情请求的取消信号。
    const detailSignal = taskDetailMock.mock.calls[0][1]?.signal as AbortSignal;

    act(() => /* 先在旧筛选下手动刷新一次，制造一笔旧筛选在飞列表请求。 */ { rendered.result.current.reload(); });
    act(() => /* 切换到「待人工核查」筛选，应立即关闭详情并触发新列表读取。 */ {
      rendered.result.current.setStatusFilter('needs_review');
    });
    expect(detailSignal.aborted).toBe(true);
    expect(rendered.result.current.detail).toBeNull();
    expect(rendered.result.current.detailTaskId).toBeNull();
    expect(rendered.result.current.detailError).toBe('');

    await waitFor(() => /* 等待新筛选列表返回。 */ expect(rendered.result.current.tasks[0]?.id).toBe(30));
    // oldListSignal 是旧筛选列表请求的取消信号，应已被新筛选中止。
    const oldListSignal = tasksMock.mock.calls[1][1]?.signal as AbortSignal;
    expect(oldListSignal.aborted).toBe(true);

    await act(async () => /* 放行旧筛选列表与旧详情的迟到响应。 */ {
      slowOldTasks.resolve([makeTask({ id: 99, status: 'pending_purchase' })]);
      slowDetail.resolve(makeDetail(makeTask({ id: 21 })));
      await Promise.all([slowOldTasks.promise, slowDetail.promise]);
    });
    expect(rendered.result.current.tasks).toEqual([makeTask({ id: 30, status: 'needs_review' })]);
    expect(rendered.result.current.detail).toBeNull();

    taskDetailMock.mockResolvedValueOnce(makeDetail(makeTask({ id: 30 })));
    act(() => /* 显式加载详情后再调用 closeDetail。 */ { rendered.result.current.openDetail(30); });
    await waitFor(() => /* 等待详情明文出现。 */ expect(rendered.result.current.detail).not.toBeNull());
    act(() => /* 手动关闭详情弹窗。 */ { rendered.result.current.closeDetail(); });
    expect(rendered.result.current.detail).toBeNull();
    expect(rendered.result.current.detailTaskId).toBeNull();
  });

  test('详情读取失败写入 detailError 且不写入列表 error，关闭后清空 detailError', /* 断言详情错误与全局列表错误隔离。 */ async () => {
    setupDropshipDefaults();
    taskDetailMock.mockRejectedValueOnce(new Error('无权查看该订单收件详情'));
    const rendered = renderHook(() => /* 渲染直发待采购 Hook 以测试详情错误隔离。 */ useResaleDropship());
    await waitFor(() => /* 等待列表加载完成。 */ expect(rendered.result.current.loading).toBe(false));

    act(() => /* 打开详情并触发服务端失败。 */ { rendered.result.current.openDetail(21); });
    await waitFor(() => /* 等待详情错误写入。 */ expect(rendered.result.current.detailError).toBe('无权查看该订单收件详情'));
    expect(rendered.result.current.error).toBe('');
    expect(rendered.result.current.detailLoading).toBe(false);
    expect(rendered.result.current.detail).toBeNull();

    act(() => /* 关闭详情清理 detailError。 */ { rendered.result.current.closeDetail(); });
    expect(rendered.result.current.detailError).toBe('');
    expect(rendered.result.current.detailTaskId).toBeNull();
  });

  test('registerUpstream 成功后按筛选移除已流转任务并关闭对应详情，409 失败时保留详情与输入', /* 断言登记成功/失败对列表与弹窗的不同影响。 */ async () => {
    setupDropshipDefaults();
    // target 是初始处于待采购状态的目标任务。
    const target = makeTask({ id: 21, status: 'pending_purchase' });
    // ordered 是登记上游单号后进入已下单状态的任务。
    const ordered = makeTask({ id: 21, status: 'upstream_ordered', upstreamOrderId: 'up-900' });
    tasksMock.mockReset();
    tasksMock.mockImplementation(() => /* 初始与后续列表重读保持挂起以观察本地合并结果。 */ neverResolve<ResaleDropshipTask[]>());
    tasksMock.mockResolvedValueOnce([target]);
    taskDetailMock.mockResolvedValueOnce(makeDetail(target));
    registerUpstreamMock.mockResolvedValueOnce(ordered);

    // rendered 是第一个直发 Hook 实例的渲染句柄。
    const rendered = renderHook(() => /* 渲染直发待采购 Hook 以测试登记流转。 */ useResaleDropship());
    await waitFor(() => /* 等待待采购列表加载完成。 */ expect(rendered.result.current.tasks).toHaveLength(1));
    act(() => /* 切换筛选为仅看待采购并打开该任务详情。 */ { rendered.result.current.setStatusFilter('pending_purchase'); });
    await waitFor(() => /* 等待状态筛选生效。 */ expect(rendered.result.current.statusFilter).toBe('pending_purchase'));

    act(() => /* 打开任务详情供登记时核对。 */ { rendered.result.current.openDetail(21); });
    await waitFor(() => /* 等待详情明文加载完成。 */ expect(rendered.result.current.detail).not.toBeNull());

    // 此时列表读取保持挂起，单独观察本地 mergeTaskByFilter 对现有列表的移除结果。
    let regOk = false;
    await act(async () => /* 提交上游单号登记。 */ {
      regOk = await rendered.result.current.registerUpstream(21, 'up-900', '已核对');
    });
    expect(regOk).toBe(true);
    expect(registerUpstreamMock).toHaveBeenCalledWith(21, 'up-900', '已核对', { signal: expect.any(AbortSignal) });
    expect(rendered.result.current.tasks).toEqual([]);
    expect(rendered.result.current.detail).toBeNull();
    expect(rendered.result.current.detailTaskId).toBeNull();
    expect(rendered.result.current.processingId).toBeNull();

    // 验证失败分支：重新挂载在 all 筛选下，登记返回 409 冲突时详情保留、error 写入。
    tasksMock.mockResolvedValue([makeTask({ id: 22, status: 'pending_purchase' })]);
    taskDetailMock.mockResolvedValueOnce(makeDetail(makeTask({ id: 22 })));
    registerUpstreamMock.mockRejectedValueOnce(new Error('任务状态已变更，请刷新后重试'));
    const second = renderHook(() => /* 渲染第二个直发 Hook 实例验证失败分支。 */ useResaleDropship());
    await waitFor(() => /* 等待第二个实例任务就绪。 */ expect(second.result.current.tasks.length).toBeGreaterThan(0));
    act(() => /* 打开任务 22 的详情。 */ { second.result.current.openDetail(22); });
    await waitFor(() => /* 等待详情就绪。 */ expect(second.result.current.detail).not.toBeNull());

    let failOk = true;
    await act(async () => /* 提交一次 409 冲突登记。 */ {
      failOk = await second.result.current.registerUpstream(22, 'up-conflict');
    });
    expect(failOk).toBe(false);
    expect(second.result.current.error).toBe('任务状态已变更，请刷新后重试');
    expect(second.result.current.detail?.task.id).toBe(22);
    expect(second.result.current.detailTaskId).toBe(22);
    expect(second.result.current.processingId).toBeNull();
  });

  test('reviewTask 按 all 筛选原地合并更新，写入在飞时拒绝并发登记、核查与同步', /* 断言状态合并、同步与登记/核查共享写槽位。 */ async () => {
    setupDropshipDefaults();
    // slowReview 是首笔慢核查返回的延迟句柄。
    const slowReview = createDeferred<ResaleDropshipTask>();
    reviewTaskMock.mockReturnValueOnce(slowReview.promise);
    reviewTaskMock.mockResolvedValueOnce(makeTask({ id: 21, status: 'needs_review', reviewReason: '上游缺货' }));
    tasksMock.mockReset();
    tasksMock.mockImplementation(() => /* 后续列表重读保持挂起以观察本地合并。 */ neverResolve<ResaleDropshipTask[]>());
    tasksMock.mockResolvedValueOnce([makeTask({ id: 21 })]);
    syncTasksMock.mockResolvedValue({ scannedCount: 10, createdCount: 2, skippedCount: 8 });

    // rendered 是挂载后的直发 Hook 渲染句柄。
    const rendered = renderHook(() => /* 渲染直发待采购 Hook 以测试核查与同步互斥。 */ useResaleDropship());
    await waitFor(() => /* 等待初始任务列表就绪。 */ expect(rendered.result.current.tasks).toHaveLength(1));

    // pendingReview 是首笔慢核查 Promise。
    let pendingReview: Promise<boolean> = Promise.resolve(false);
    act(() => /* 发起首笔慢核查并占用写槽位。 */ {
      pendingReview = rendered.result.current.reviewTask(21, 'needs_review', '上游缺货');
    });
    expect(rendered.result.current.processingId).toBe(21);

    // concurrentReg 记录在核查在飞时并发登记的返回值，预期被防连击拒绝。
    let concurrentReg = true;
    let concurrentReview = true;
    let concurrentSync: unknown = 'init';
    await act(async () => /* 在核查在飞时并发调用其他写入动作。 */ {
      concurrentReg = await rendered.result.current.registerUpstream(21, 'up-1');
      concurrentReview = await rendered.result.current.reviewTask(21, 'cancelled', '重复提交');
      concurrentSync = await rendered.result.current.syncFromLocalOrders();
    });
    expect(concurrentReg).toBe(false);
    expect(concurrentReview).toBe(false);
    expect(concurrentSync).toBeNull();
    expect(registerUpstreamMock).not.toHaveBeenCalled();
    expect(reviewTaskMock).toHaveBeenCalledTimes(1);
    expect(syncTasksMock).not.toHaveBeenCalled();

    await act(async () => /* 完成首笔核查并验证 all 筛选下原地更新。 */ {
      slowReview.resolve(makeTask({ id: 21, status: 'needs_review', reviewReason: '上游缺货' }));
      await pendingReview;
    });
    expect(rendered.result.current.tasks[0].status).toBe('needs_review');
    expect(rendered.result.current.tasks[0].reviewReason).toBe('上游缺货');
    expect(rendered.result.current.processingId).toBeNull();

    // 释放写槽后再次核查与同步均可正常执行。
    let secondReviewOk = false;
    await act(async () => /* 再次发起一次核查。 */ {
      secondReviewOk = await rendered.result.current.reviewTask(21, 'needs_review', '再次确认');
    });
    expect(secondReviewOk).toBe(true);
    expect(reviewTaskMock).toHaveBeenCalledTimes(2);

    let syncResult: unknown = null;
    await act(async () => /* 执行一次本地订单同步。 */ {
      syncResult = await rendered.result.current.syncFromLocalOrders();
    });
    expect(syncResult).toEqual({ scannedCount: 10, createdCount: 2, skippedCount: 8 });
    expect(rendered.result.current.lastSync).toEqual({ scannedCount: 10, createdCount: 2, skippedCount: 8 });
    expect(syncTasksMock).toHaveBeenCalledWith(100, { signal: expect.any(AbortSignal) });
  });

  test('本地同步失败写 error 返回 null，卸载中止在飞详情与列表请求', /* 断言同步失败路径与卸载信号清理。 */ async () => {
    setupDropshipDefaults();
    syncTasksMock.mockRejectedValueOnce(new Error('本地订单读取失败'));
    // slowDetail 是卸载前保持挂起的详情请求句柄。
    const slowDetail = createDeferred<ResaleDropshipTaskDetail>();
    taskDetailMock.mockReturnValueOnce(slowDetail.promise);

    const rendered = renderHook(() => /* 渲染直发待采购 Hook 以测试同步失败与卸载。 */ useResaleDropship());
    await waitFor(() => /* 等待初始列表加载完成。 */ expect(rendered.result.current.loading).toBe(false));

    let syncResult: unknown = 'pending';
    await act(async () => /* 执行失败的本地同步。 */ {
      syncResult = await rendered.result.current.syncFromLocalOrders();
    });
    expect(syncResult).toBeNull();
    expect(rendered.result.current.error).toBe('本地订单读取失败');
    expect(rendered.result.current.syncing).toBe(false);

    act(() => /* 打开一条详情并让其保持挂起。 */ { rendered.result.current.openDetail(21); });
    // listSignal 是初始任务列表读取的取消信号。
    const listSignal = tasksMock.mock.calls[0][1]?.signal as AbortSignal;
    // detailSignal 是卸载前在飞详情请求的取消信号。
    const detailSignal = taskDetailMock.mock.calls[0][1]?.signal as AbortSignal;
    rendered.unmount();
    expect(listSignal.aborted).toBe(true);
    expect(detailSignal.aborted).toBe(true);
  });
});

describe('货源与直发 Hook 失败回退与合并边界', /* 覆盖各读写失败的兜底文案、取消静默与非列表项合并保护。 */ () => {
  test('平台能力与账号初始化失败写入错误，空消息时回落兜底文案', /* 断言初始化静态数据读取失败的错误展示与兜底。 */ async () => {
    setupSourcingDefaults();
    providersMock.mockRejectedValueOnce(new Error('平台列表读取失败'));
    offersMock.mockReturnValueOnce(neverResolve<ResaleSourcingOffer[]>());
    listingsMock.mockReturnValueOnce(neverResolve<ResaleDropshipListing[]>());
    // firstRendered 是首轮初始化读取失败的渲染句柄。
    const firstRendered = renderHook(() => /* 渲染首个货源 Hook 实例。 */ useResaleSourcing());
    await waitFor(() => /* 等待初始化错误写入。 */ expect(firstRendered.result.current.error).toBe('平台列表读取失败'));
    firstRendered.unmount();

    accountsMock.mockRejectedValueOnce(new Error(''));
    offersMock.mockReturnValueOnce(neverResolve<ResaleSourcingOffer[]>());
    listingsMock.mockReturnValueOnce(neverResolve<ResaleDropshipListing[]>());
    // secondRendered 是账号摘要返回空错误消息时的渲染句柄。
    const secondRendered = renderHook(() => /* 渲染第二个货源 Hook 实例验证兜底文案。 */ useResaleSourcing());
    await waitFor(() => /* 等待兜底错误文案写入。 */ expect(secondRendered.result.current.error).toBe('读取货源平台或账号列表失败'));
  });

  test('货源或映射列表读取失败写入错误与兜底文案', /* 断言列表失败保留已有列表并展示可读原因。 */ async () => {
    setupSourcingDefaults();
    offersMock.mockRejectedValueOnce(new Error('货源列表服务不可用'));
    // firstRendered 是货源接口显式报错的渲染句柄。
    const firstRendered = renderHook(() => /* 渲染首个货源 Hook 实例。 */ useResaleSourcing());
    await waitFor(() => /* 等待列表错误写入。 */ expect(firstRendered.result.current.error).toBe('货源列表服务不可用'));
    expect(firstRendered.result.current.loading).toBe(false);
    firstRendered.unmount();

    listingsMock.mockRejectedValueOnce('非 Error 异常');
    // secondRendered 是映射接口抛出非 Error 值的渲染句柄。
    const secondRendered = renderHook(() => /* 渲染第二个货源 Hook 实例验证非 Error 兜底。 */ useResaleSourcing());
    await waitFor(() => /* 等待列表兜底文案写入。 */ expect(secondRendered.result.current.error).toBe('读取货源或直发映射列表失败'));
    expect(secondRendered.result.current.loading).toBe(false);
  });

  test('本地商品读取失败写入错误与兜底文案，取消错误保持静默', /* 断言按需商品读取的失败与取消分支。 */ async () => {
    setupSourcingDefaults();
    listedItemsMock.mockRejectedValueOnce(new Error('本地商品读取失败'));
    listedItemsMock.mockRejectedValueOnce(new Error('请求已取消'));
    listedItemsMock.mockRejectedValueOnce(new Error(''));
    // rendered 是挂载后的货源 Hook 渲染句柄。
    const rendered = renderHook(() => /* 渲染货源 Hook 以测试本地商品失败分支。 */ useResaleSourcing());
    await waitFor(() => /* 等待初始列表完全写入。 */ expect(rendered.result.current.offers).toHaveLength(1));
    await waitFor(() => /* 等待初始列表加载标记结束。 */ expect(rendered.result.current.loading).toBe(false));

    act(() => /* 触发第一次失败的本地商品读取。 */ { rendered.result.current.loadListedItems('acc-demo'); });
    await waitFor(() => /* 等待第一次错误写入。 */ expect(rendered.result.current.error).toBe('本地商品读取失败'));
    expect(rendered.result.current.listedItems).toEqual([]);
    expect(rendered.result.current.listedItemsLoading).toBe(false);

    act(() => /* 触发第二次被取消的本地商品读取。 */ { rendered.result.current.loadListedItems('acc-demo'); });
    await act(async () => /* 等待拒绝回调执行完毕以验证取消静默。 */ {
      await new Promise<void>(resolve => /* resolve 是定时结束时唤醒等待的回调。 */ { setTimeout(resolve, 10); });
    });
    expect(listedItemsMock).toHaveBeenCalledTimes(2);
    expect(rendered.result.current.error).toBe('本地商品读取失败');

    act(() => /* 触发第三次空消息失败的本地商品读取。 */ { rendered.result.current.loadListedItems('acc-demo'); });
    await waitFor(() => /* 等待本地商品兜底文案写入。 */ expect(rendered.result.current.error).toBe('读取本地商品列表失败'));
  });

  test('货源创建、状态更新与商品绑定失败分别写入对应兜底文案', /* 断言三类货源写入的空消息失败兜底。 */ async () => {
    setupSourcingDefaults();
    createOfferMock.mockRejectedValueOnce(new Error(''));
    updateOfferMock.mockRejectedValueOnce('状态异常');
    bindListingMock.mockRejectedValueOnce(new Error(''));
    // rendered 是挂载后的货源 Hook 渲染句柄。
    const rendered = renderHook(() => /* 渲染货源 Hook 以测试写入兜底文案。 */ useResaleSourcing());
    await waitFor(() => /* 等待初始列表就绪。 */ expect(rendered.result.current.loading).toBe(false));

    // createOk 记录空消息创建失败的返回值。
    let createOk = true;
    await act(async () => /* 执行一次失败创建。 */ { createOk = await rendered.result.current.createOffer(createInputSample); });
    expect(createOk).toBe(false);
    expect(rendered.result.current.error).toBe('创建货源失败');

    // statusOk 记录非 Error 状态更新失败的返回值。
    let statusOk = true;
    await act(async () => /* 执行一次失败状态更新。 */ { statusOk = await rendered.result.current.setOfferStatus(7, 'archived'); });
    expect(statusOk).toBe(false);
    expect(rendered.result.current.error).toBe('更新货源状态失败');

    // bindOk 记录空消息绑定失败的返回值。
    let bindOk = true;
    await act(async () => /* 执行一次失败绑定。 */ { bindOk = await rendered.result.current.bindListing(7, bindInputSample); });
    expect(bindOk).toBe(false);
    expect(rendered.result.current.error).toBe('绑定直发商品失败');
    expect(rendered.result.current.saving).toBe(false);
  });

  test('直发货源关联失败不阻塞任务列表，任务列表失败支持兜底文案与手动清除重读', /* 断言直发读取降级、兜底与 clearError/reload。 */ async () => {
    setupDropshipDefaults();
    offersMock.mockRejectedValueOnce(new Error('货源关联失败'));
    tasksMock.mockRejectedValueOnce(new Error('直发任务读取失败'));
    tasksMock.mockRejectedValueOnce(new Error(''));
    // rendered 是挂载后的直发 Hook 渲染句柄。
    const rendered = renderHook(() => /* 渲染直发 Hook 以测试读取降级与重读。 */ useResaleDropship());
    await waitFor(() => /* 等待任务列表首轮失败写入。 */ expect(rendered.result.current.error).toBe('直发任务读取失败'));
    expect(rendered.result.current.loading).toBe(false);
    await waitFor(() => /* 等待货源关联降级完成。 */ expect(offersMock).toHaveBeenCalledTimes(1));
    expect(rendered.result.current.offers).toEqual([]);

    act(() => /* 清除当前错误横幅。 */ { rendered.result.current.clearError(); });
    expect(rendered.result.current.error).toBe('');

    act(() => /* 触发第二次读取以命中空消息兜底。 */ { rendered.result.current.reload(); });
    await waitFor(() => /* 等待任务列表兜底文案写入。 */ expect(rendered.result.current.error).toBe('读取直发任务列表失败'));
    expect(rendered.result.current.loading).toBe(false);
  });

  test('详情读取失败与空消息兜底写入 detailError，登记与核查失败使用各自兜底', /* 断言详情弹窗错误与任务写入兜底文案。 */ async () => {
    setupDropshipDefaults();
    taskDetailMock.mockRejectedValueOnce(new Error('详情不存在'));
    taskDetailMock.mockRejectedValueOnce(new Error(''));
    registerUpstreamMock.mockRejectedValueOnce(new Error(''));
    reviewTaskMock.mockRejectedValueOnce(new Error(''));
    syncTasksMock.mockRejectedValueOnce(new Error(''));
    // rendered 是挂载后的直发 Hook 渲染句柄。
    const rendered = renderHook(() => /* 渲染直发 Hook 以测试详情与写入兜底。 */ useResaleDropship());
    await waitFor(() => /* 等待初始任务列表就绪。 */ expect(rendered.result.current.loading).toBe(false));

    act(() => /* 请求第一条失败详情。 */ { rendered.result.current.openDetail(21); });
    await waitFor(() => /* 等待详情显式错误写入。 */ expect(rendered.result.current.detailError).toBe('详情不存在'));
    expect(rendered.result.current.detailLoading).toBe(false);

    act(() => /* 重新请求同一任务命中空消息兜底。 */ { rendered.result.current.openDetail(21); });
    await waitFor(() => /* 等待详情兜底文案写入。 */ expect(rendered.result.current.detailError).toBe('读取收件详情失败'));
    expect(rendered.result.current.detailLoading).toBe(false);

    // regOk 记录空消息登记失败的返回值。
    let regOk = true;
    await act(async () => /* 执行一次空消息登记失败。 */ { regOk = await rendered.result.current.registerUpstream(21, 'up-x'); });
    expect(regOk).toBe(false);
    expect(rendered.result.current.error).toBe('登记上游采购单号失败');

    // reviewOk 记录空消息核查失败的返回值。
    let reviewOk = true;
    await act(async () => /* 执行一次空消息核查失败。 */ { reviewOk = await rendered.result.current.reviewTask(21, 'needs_review', '缺货'); });
    expect(reviewOk).toBe(false);
    expect(rendered.result.current.error).toBe('更新任务核查状态失败');

    // syncResult 记录空消息同步失败的返回值。
    let syncResult: unknown = 'init';
    await act(async () => /* 执行一次空消息同步失败。 */ { syncResult = await rendered.result.current.syncFromLocalOrders(); });
    expect(syncResult).toBeNull();
    expect(rendered.result.current.error).toBe('从本地订单同步直发任务失败');
  });

  test('all 筛选下合并原列表不存在的任务时保持原列表不变', /* 断言 mergeTaskByFilter 的 !exists 保护分支。 */ async () => {
    setupDropshipDefaults();
    tasksMock.mockResolvedValueOnce([makeTask({ id: 21 })]);
    // rendered 是挂载后的直发 Hook 渲染句柄。
    const rendered = renderHook(() => /* 渲染直发 Hook 以测试非列表项合并。 */ useResaleDropship());
    await waitFor(() => /* 等待初始列表就绪。 */ expect(rendered.result.current.tasks).toHaveLength(1));

    tasksMock.mockReset();
    tasksMock.mockImplementation(() => /* 写入后的列表重读保持挂起以单独观察本地合并。 */ neverResolve<ResaleDropshipTask[]>());
    registerUpstreamMock.mockResolvedValueOnce(makeTask({ id: 99, status: 'upstream_ordered', upstreamOrderId: 'up-99' }));

    // regOk 记录对未展示任务的登记返回值。
    let regOk = false;
    await act(async () => /* 提交一条不在当前列表中的任务登记结果。 */ {
      regOk = await rendered.result.current.registerUpstream(99, 'up-99');
    });
    expect(regOk).toBe(true);
    expect(rendered.result.current.tasks.map(/* item 是当前任务条目，用于核对主键未变。 */ item => item.id)).toEqual([21]);
  });

  test('货源侧取消异常静默处理，写入在飞时卸载不写入状态', /* 覆盖 isCancelledError 为 true 与卸载后 finally 分支。 */ async () => {
    setupSourcingDefaults();
    providersMock.mockRejectedValueOnce(new Error('请求已取消'));
    offersMock.mockRejectedValueOnce(new Error('请求已取消'));
    listedItemsMock.mockRejectedValueOnce(new Error('请求已取消'));
    createOfferMock.mockRejectedValueOnce(new Error('请求已取消'));
    // slowCreate 是第二笔创建的手动放行句柄。
    const slowCreate = createDeferred<ResaleSourcingOffer>();
    createOfferMock.mockReturnValueOnce(slowCreate.promise);
    // rendered 是挂载后的货源 Hook 渲染句柄。
    const rendered = renderHook(() => /* 渲染货源 Hook 以验证取消静默逻辑。 */ useResaleSourcing());
    await act(async () => /* 等待取消拒绝与初始列表流程落定。 */ { await new Promise<void>(resolve => /* resolve 是定时结束回调。 */ { setTimeout(resolve, 10); }); });
    expect(rendered.result.current.error).toBe('');

    act(() => /* 发起一笔以取消错误拒绝的本地商品读取。 */ { rendered.result.current.loadListedItems('acc-demo'); });
    await act(async () => /* 等待本地商品取消回调执行完毕。 */ { await new Promise<void>(resolve => /* resolve 是定时结束回调。 */ { setTimeout(resolve, 10); }); });
    expect(rendered.result.current.error).toBe('');

    // cancelledCreateOk 记录被取消的创建返回值。
    let cancelledCreateOk = true;
    await act(async () => /* 执行一笔以取消错误拒绝的创建。 */ { cancelledCreateOk = await rendered.result.current.createOffer(createInputSample); });
    expect(cancelledCreateOk).toBe(false);
    expect(rendered.result.current.error).toBe('');

    // pendingSlowCreate 保存在飞慢创建的 Promise，用于卸载后再放行。
    let pendingSlowCreate: Promise<boolean> = Promise.resolve(false);
    act(() => /* 发起第二笔挂起的慢创建。 */ { pendingSlowCreate = rendered.result.current.createOffer(createInputSample); });
    expect(rendered.result.current.saving).toBe(true);
    rendered.unmount();
    await act(async () => /* 卸载后放行慢创建以触发 finally 的未挂载检查。 */ {
      slowCreate.resolve(makeOffer({ id: 123 }));
      await pendingSlowCreate;
    });
  });

  test('直发侧取消异常静默处理，同步与核查在飞时卸载不回写状态', /* 覆盖直发 Hook 取消分支与卸载后 finally 分支。 */ async () => {
    setupDropshipDefaults();
    offersMock.mockRejectedValueOnce(new Error('请求已取消'));
    tasksMock.mockRejectedValueOnce(new Error('请求已取消'));
    taskDetailMock.mockRejectedValueOnce(new Error('请求已取消'));
    syncTasksMock.mockRejectedValueOnce(new Error('请求已取消'));
    registerUpstreamMock.mockRejectedValueOnce(new Error('请求已取消'));
    reviewTaskMock.mockRejectedValueOnce(new Error('请求已取消'));
    // rendered 是挂载后的直发 Hook 渲染句柄。
    const rendered = renderHook(() => /* 渲染直发 Hook 以验证取消静默逻辑。 */ useResaleDropship());
    await act(async () => /* 等待列表与货源取消回调落定。 */ { await new Promise<void>(resolve => /* resolve 是定时结束回调。 */ { setTimeout(resolve, 10); }); });
    expect(rendered.result.current.error).toBe('');
    expect(rendered.result.current.offers).toEqual([]);
    expect(rendered.result.current.loading).toBe(false);

    act(() => /* 发起一笔被取消的详情读取。 */ { rendered.result.current.openDetail(21); });
    await act(async () => /* 等待详情取消回调执行完毕。 */ { await new Promise<void>(resolve => /* resolve 是定时结束回调。 */ { setTimeout(resolve, 10); }); });
    expect(rendered.result.current.detailError).toBe('');

    // cancelledSync 记录被取消的本地同步返回值。
    let cancelledSync: unknown = 'init';
    await act(async () => /* 执行一笔被取消的同步。 */ { cancelledSync = await rendered.result.current.syncFromLocalOrders(); });
    expect(cancelledSync).toBeNull();
    expect(rendered.result.current.error).toBe('');

    // cancelledReg 与 cancelledReview 分别记录取消的登记与核查返回值。
    let cancelledReg = true;
    let cancelledReview = true;
    await act(async () => /* 分别执行被取消的登记与核查。 */ {
      cancelledReg = await rendered.result.current.registerUpstream(21, 'up-cancel');
      cancelledReview = await rendered.result.current.reviewTask(21, 'cancelled', '取消');
    });
    expect(cancelledReg).toBe(false);
    expect(cancelledReview).toBe(false);
    expect(rendered.result.current.error).toBe('');
    rendered.unmount();

    // second 是独立的第二个挂载实例，用于验证同步与核查在飞卸载分支。
    setupDropshipDefaults();
    // slowSync 是第二实例的慢同步句柄。
    const slowSync = createDeferred<ResaleDropshipSyncResult>();
    syncTasksMock.mockReturnValueOnce(slowSync.promise);
    // slowReview 是第三实例的慢核查句柄。
    const slowReview = createDeferred<ResaleDropshipTask>();
    reviewTaskMock.mockReturnValueOnce(slowReview.promise);
    const second = renderHook(() => /* 渲染第二个直发 Hook 实例测试同步在飞卸载。 */ useResaleDropship());
    await waitFor(() => /* 等待第二实例初始列表就绪。 */ expect(second.result.current.loading).toBe(false));
    // syncPending 保存在飞同步 Promise。
    let syncPending: Promise<unknown> = Promise.resolve(null);
    act(() => /* 发起慢同步使写入槽占用。 */ { syncPending = second.result.current.syncFromLocalOrders(); });
    second.unmount();
    await act(async () => /* 卸载后完成同步以覆盖 finally 的 mountedRef 为 false 分支。 */ {
      slowSync.resolve({ scannedCount: 1, createdCount: 0, skippedCount: 1 });
      await syncPending;
    });

    const third = renderHook(() => /* 渲染第三个直发 Hook 实例测试核查在飞卸载。 */ useResaleDropship());
    await waitFor(() => /* 等待第三实例初始列表就绪。 */ expect(third.result.current.loading).toBe(false));
    // reviewPending 保存在飞核查 Promise。
    let reviewPending: Promise<boolean> = Promise.resolve(false);
    act(() => /* 发起慢核查使写入槽占用。 */ { reviewPending = third.result.current.reviewTask(21, 'needs_review', '缺货'); });
    third.unmount();
    await act(async () => /* 卸载后完成核查以覆盖 runTaskWrite finally 的 mountedRef 为 false 分支。 */ {
      slowReview.resolve(makeTask({ id: 21, status: 'needs_review' }));
      await reviewPending;
    });
  });
});
