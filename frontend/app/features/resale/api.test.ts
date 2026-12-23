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
  addResaleCandidate,
  createResalePurchase,
  deleteResaleCandidate,
  deleteResalePurchase,
  getResaleCandidate,
  getResaleCostSettings,
  getResaleMarketCategoryStats,
  getResaleMarketKeywordStats,
  getResalePurchase,
  listResaleAccountOptions,
  listResaleCandidates,
  listResaleMarketCategories,
  listResaleMarketSamples,
  listResalePurchases,
  saveResaleCostSettings,
  screenResaleCandidate,
  searchResaleMarket,
  toAccountOption,
  toCandidate,
  toCostSettings,
  toMarketSample,
  toMarketSearchResult,
  toMarketStats,
  toParsedCandidate,
  toPurchase,
  toScreeningLayer,
  toScreeningResult,
  updateResaleCandidateDecision,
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

// marketSampleTransport 是行情样本转换测试使用的完整传输对象。
const marketSampleTransport = {
  id: 4, keyword: 'iPad Pro', category: '平板电脑', item_id: 'item-1', title: 'iPad Pro 11', price: '199.00',
  shipping: '12.00', free_shipping: false, want_count: 3, sold_count: 1, condition_text: '几乎全新',
  seller_id: 'seller-1', detail_url: 'https://example.invalid/item/1', image_url: 'https://example.invalid/a.png', sampled_at: 5, created_at: 6,
};

// marketStatsTransport 是行情统计转换测试使用的完整传输对象，包邮占比为万分比。
const marketStatsTransport = { sample_count: 30, median_price: '199.00', p25_price: '150.00', p75_price: '250.00', min_price: '100.00', max_price: '399.00', free_shipping_rate_bps: 6500 };

// parsedCandidateTransport 是候选解析结果转换测试使用的完整传输对象。
const parsedCandidateTransport = {
  category: '平板电脑', brand: 'Apple', model: 'iPad Pro 11', condition: '几乎全新', accessories: '原装充电器',
  free_shipping: true, ask_price: '120.00', ask_shipping: '0.00', source_item_id: 'src-9', source_url: 'https://example.invalid/item/9',
  confidence: { brand: 'high' }, notes: ['需人工核对成色'],
};

// candidateTransport 是候选转换测试使用的完整传输对象。
const candidateTransport = { id: 8, raw_text: 'iPad Pro 11 几乎全新 120 包邮', parsed: parsedCandidateTransport, decision: 'buy', created_at: 7, updated_at: 8 };

// screeningLayerTransport 是单层留痕转换测试使用的传输对象，金额为负表示无法覆盖成本。
const screeningLayerTransport = { layer: 'max_bid', passed: false, reason: '最高可出价无法覆盖成本', value: '-12.50' };

// screeningResultTransport 是四层筛选结论转换测试使用的传输对象。
const screeningResultTransport = {
  decision: 'pass', layers: [screeningLayerTransport], expected_price: '0.00', calibrated: false,
  max_bid: '0.00', estimated_profit: '-12.50', profit_per_day: '0.00', pressure_days: 0, warnings: ['预期售价未校准'],
};

// accountDetailTransport 是账号选项转换测试使用的完整契约响应；该契约不含任何凭证字段。
const accountDetailTransport = {
  id: 'cookie-1', has_cookie: true, enabled: true, auto_confirm: false, auto_consign: false, auto_bargain: false,
  remark: '', pause_duration: 0, paused_until: 0, paused: false, show_browser: false, username: 'xiaoming',
  nickname: '小明', avatar_url: '', login_method: 'qr', last_login_at: 1, profile_error: '',
  auto_rate_enabled: false, rate_content: '', auto_polish_enabled: false, polish_time: '',
  last_rate_scan_at: 0, last_polish_date: '', last_polish_at: 0,
};

describe('行情搜索与选品池 API 适配器', /* 行情与候选测试覆盖 DTO 转换、查询参数、归一化与请求体。 */ () => {
  beforeEach(/* 当前回调重置契约客户端替身并提供默认响应。 */ () => {
    vi.clearAllMocks();
    getMock.mockResolvedValue({ data: [] });
    postMock.mockResolvedValue({ data: candidateTransport });
    putMock.mockResolvedValue({ data: { success: true } });
    deleteMock.mockResolvedValue({ data: { success: true } });
  });

  test('行情样本与统计转换为 UI 模型并保留服务端金额字符串', /* 当前回调验证金额不换算且包邮占比保持万分比。 */ () => {
    expect(toMarketSample(marketSampleTransport)).toEqual({
      id: 4, keyword: 'iPad Pro', category: '平板电脑', itemId: 'item-1', title: 'iPad Pro 11', price: '199.00',
      shipping: '12.00', freeShipping: false, wantCount: 3, soldCount: 1, conditionText: '几乎全新',
      sellerId: 'seller-1', detailUrl: 'https://example.invalid/item/1', imageUrl: 'https://example.invalid/a.png', sampledAt: 5, createdAt: 6,
    });
    expect(toMarketStats(marketStatsTransport)).toEqual({
      sampleCount: 30, medianPrice: '199.00', p25Price: '150.00', p75Price: '250.00',
      minPrice: '100.00', maxPrice: '399.00', freeShippingRateBps: 6500,
    });
  });

  test('搜索结果在样本为非数组时归一为空列表', /* 当前回调验证异常载荷不会让页面遍历失败。 */ () => {
    expect(toMarketSearchResult({ keyword: 'iPad Pro', samples: null as never, stats: marketStatsTransport, total_count: 0, has_more: false }).samples).toEqual([]);
    expect(toMarketSearchResult({ keyword: 'iPad Pro', samples: [marketSampleTransport], stats: marketStatsTransport, total_count: 1, has_more: true })).toEqual({
      keyword: 'iPad Pro', samples: [toMarketSample(marketSampleTransport)], stats: toMarketStats(marketStatsTransport), totalCount: 1, hasMore: true,
    });
  });

  test('行情搜索提交账号与关键词请求体', /* 当前回调验证平台搜索只在用户明确触发时发起。 */ async () => {
    postMock.mockResolvedValue({ data: { keyword: 'iPad Pro', samples: [], stats: marketStatsTransport, total_count: 0, has_more: false } });
    await searchResaleMarket('cookie-1', 'iPad Pro');
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/market/searches', expect.objectContaining({ body: { account_id: 'cookie-1', keyword: 'iPad Pro' } }));
  });

  test('样本列表在缺省 limit 时不携带该查询参数', /* 当前回调验证可选上限不会被填成非法值。 */ async () => {
    await listResaleMarketSamples('iPad Pro', undefined);
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/market/samples', expect.objectContaining({ params: { query: { keyword: 'iPad Pro' } } }));
    await listResaleMarketSamples('iPad Pro', 50);
    expect(getMock).toHaveBeenLastCalledWith('/api/v1/resale/market/samples', expect.objectContaining({ params: { query: { keyword: 'iPad Pro', limit: 50 } } }));
  });

  test('样本与类目列表在非数组响应时归一为空列表', /* 当前回调验证空结果不会被渲染成错误。 */ async () => {
    getMock.mockResolvedValue({ data: null });
    expect(await listResaleMarketSamples('iPad Pro', undefined)).toEqual([]);
    expect(await listResaleMarketCategories()).toEqual([]);
    expect(await listResaleCandidates()).toEqual([]);
    expect(await listResaleAccountOptions()).toEqual([]);
  });

  test('统计端点按关键词与类目分别下推查询参数', /* 当前回调验证两个统计端点不会互相串用查询键。 */ async () => {
    getMock.mockResolvedValue({ data: marketStatsTransport });
    expect((await getResaleMarketKeywordStats('iPad Pro')).sampleCount).toBe(30);
    expect(getMock).toHaveBeenLastCalledWith('/api/v1/resale/market/stats', expect.objectContaining({ params: { query: { keyword: 'iPad Pro' } } }));
    expect((await getResaleMarketCategoryStats('平板电脑')).freeShippingRateBps).toBe(6500);
    expect(getMock).toHaveBeenLastCalledWith('/api/v1/resale/market/category-stats', expect.objectContaining({ params: { query: { category: '平板电脑' } } }));
  });

  test('候选解析结果在置信与提示缺失时归一为空对象与空数组', /* 当前回调验证降级解析不会让页面读取未定义字段。 */ () => {
    expect(toParsedCandidate(parsedCandidateTransport)).toEqual({
      category: '平板电脑', brand: 'Apple', model: 'iPad Pro 11', condition: '几乎全新', accessories: '原装充电器',
      freeShipping: true, askPrice: '120.00', askShipping: '0.00', sourceItemId: 'src-9', sourceUrl: 'https://example.invalid/item/9',
      confidence: { brand: 'high' }, notes: ['需人工核对成色'],
    });
    expect(toParsedCandidate({ ...parsedCandidateTransport, confidence: undefined as never, notes: null as never })).toMatchObject({ confidence: {}, notes: [] });
  });

  test('候选结论中的未知取值收敛为未筛选', /* 当前回调验证服务端扩展取值不会渲染出无法对应的结论。 */ () => {
    expect(toCandidate(candidateTransport).decision).toBe('buy');
    expect(toCandidate({ ...candidateTransport, decision: 'unknown' }).decision).toBe('');
    expect(toCandidate({ ...candidateTransport, decision: '' }).decision).toBe('');
  });

  test('候选录入只提交原文而不提交结构化字段', /* 当前回调验证结构化字段只能由服务端解析产出。 */ async () => {
    await addResaleCandidate('iPad Pro 11 几乎全新 120 包邮');
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/candidates', expect.objectContaining({ body: { raw_text: 'iPad Pro 11 几乎全新 120 包邮' } }));
    expect(postMock.mock.calls[0][1].body).not.toHaveProperty('parsed');
    expect(postMock.mock.calls[0][1].body).not.toHaveProperty('decision');
  });

  test('候选单条读取、结论与删除都按数字主键请求', /* 当前回调验证路径参数使用生成契约的数字类型。 */ async () => {
    getMock.mockResolvedValue({ data: candidateTransport });
    expect((await getResaleCandidate(8)).rawText).toBe('iPad Pro 11 几乎全新 120 包邮');
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/candidates/{candidate_id}', expect.objectContaining({ params: { path: { candidate_id: 8 } } }));

    await updateResaleCandidateDecision(8, 'watch');
    expect(putMock).toHaveBeenCalledWith('/api/v1/resale/candidates/{candidate_id}/decision', expect.objectContaining({ params: { path: { candidate_id: 8 } }, body: { decision: 'watch' } }));

    await deleteResaleCandidate(8);
    expect(deleteMock).toHaveBeenCalledWith('/api/v1/resale/candidates/{candidate_id}', expect.objectContaining({ params: { path: { candidate_id: 8 } } }));
  });

  test('筛选请求不携带请求体', /* 当前回调验证无体端点不会被前端附加空对象。 */ async () => {
    postMock.mockResolvedValue({ data: screeningResultTransport });
    await screenResaleCandidate(8);
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/candidates/{candidate_id}/screen', expect.objectContaining({ params: { path: { candidate_id: 8 } } }));
    expect(postMock.mock.calls[0][1]).not.toHaveProperty('body');
  });

  test('筛选结论在留痕与警示为非数组时归一为空数组并保留负值', /* 当前回调验证负毛利与缺失留痕都不会让页面崩溃。 */ () => {
    expect(toScreeningLayer(screeningLayerTransport)).toEqual({ layer: 'max_bid', passed: false, reason: '最高可出价无法覆盖成本', value: '-12.50' });
    expect(toScreeningResult(screeningResultTransport)).toEqual({
      decision: 'pass', layers: [toScreeningLayer(screeningLayerTransport)], expectedPrice: '0.00', calibrated: false,
      maxBid: '0.00', estimatedProfit: '-12.50', profitPerDay: '0.00', pressureDays: 0, warnings: ['预期售价未校准'],
    });
    expect(toScreeningResult({ ...screeningResultTransport, layers: null as never, warnings: null as never })).toMatchObject({ layers: [], warnings: [] });
  });

  test('账号选项只保留展示与可选性判断需要的非敏感字段', /* 当前回调验证契约响应本身不含凭证且适配器只取展示字段。 */ async () => {
    getMock.mockResolvedValue({ data: [accountDetailTransport] });
    // options 是转换后的账号选项列表。
    const options = await listResaleAccountOptions();
    expect(options).toEqual([{ id: 'cookie-1', nickname: '小明', username: 'xiaoming', enabled: true, hasCookie: true }]);
    // optionKeys 是 UI 账号选项实际持有的字段名集合，用于证明未引入契约之外的凭证字段。
    const optionKeys = Object.keys(options[0]).sort();
    expect(optionKeys).toEqual(['enabled', 'hasCookie', 'id', 'nickname', 'username']);
    // disabledOption 是停用且无凭证账号的转换结果，用于验证下拉可选性判断字段。
    const disabledOption = toAccountOption({ ...accountDetailTransport, id: 'cookie-2', nickname: '', username: 'other', enabled: false, has_cookie: false });
    expect(disabledOption).toEqual({ id: 'cookie-2', nickname: '', username: 'other', enabled: false, hasCookie: false });
  });
});
