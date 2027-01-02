import { beforeEach, describe, expect, test, vi } from 'vitest';

// 契约客户端替身：每个 HTTP 方法记录调用参数。
const { getMock, postMock, putMock, deleteMock } = vi.hoisted(/* clientMocksFactory 创建四个 HTTP 方法替身。 */ () => ({ getMock: vi.fn(), postMock: vi.fn(), putMock: vi.fn(), deleteMock: vi.fn() }));

vi.mock('../../../shared/api-contract/client', /* contractModuleFactory 提供转卖台账 API 适配所需的契约依赖。 */ () => ({
  // contractClient 只暴露本适配器用到的方法。
  contractClient: { GET: getMock, POST: postMock, PUT: putMock, DELETE: deleteMock },
  // runContractRequest 执行适配器传入的请求回调并返回 data。
  runContractRequest: /* executeMock 直接执行请求回调。 */ async (/* execute 是适配器构造的请求动作。 */ execute: (signal: AbortSignal) => Promise<{ /** data 是成功响应体。 */ data?: unknown }>) => (await execute(new AbortController().signal)).data,
}));

import { ApiError } from '../../../shared/http/client';
import {
  addResaleCandidate,
  addResaleInspection,
  addResaleReturn,
  adoptResaleListedItem,
  createPurchaseFromCandidate,
  createResaleDraft,
  createResalePurchase,
  deleteResaleCandidate,
  deleteResaleDraft,
  deleteResalePurchase,
  delistResaleDraft,
  getLatestResaleInspection,
  getResaleCandidate,
  getResaleCostSettings,
  getResaleDraft,
  getResaleMarketCategoryStats,
  getResaleMarketKeywordStats,
  getResalePurchase,
  listResaleAccountOptions,
  listResaleCandidates,
  listResaleDrafts,
  listResaleInspections,
  listResaleListedItems,
  listResaleMarketCategories,
  listResaleMarketSamples,
  listResalePressures,
  listResalePurchases,
  listResaleRepriceEvents,
  listResaleReturns,
  listResaleSaleCandidates,
  listResaleSales,
  promoteSampleToCandidate,
  publishResaleDraft,
  recommendDraftCategory,
  registerResaleSale,
  repriceResaleDraft,
  repriceResaleListedItem,
  saveResaleCostSettings,
  screenResaleCandidate,
  screenResaleCandidatesBatch,
  searchResaleMarket,
  summarizeResaleProfits,
  toAccountOption,
  toCandidate,
  toCostSettings,
  toDraft,
  toDraftCategory,
  toDraftLocation,
  toInspection,
  toListedItem,
  toListedItemAdoptionResult,
  toListedItemRepriceResult,
  toMarketSample,
  toMarketSearchResult,
  toMarketStats,
  toParsedCandidate,
  toPressure,
  toPressureAdvice,
  toProfitCategoryRows,
  toProfitMonthRows,
  toProfitPurchaseRows,
  toProfitSummary,
  toProfitTotals,
  toPurchase,
  toRepriceEvent,
  toRepriceResult,
  toReturn,
  toSale,
  toSaleCandidate,
  toScreeningEntry,
  toScreeningLayer,
  toScreeningResult,
  updateResaleCandidateDecision,
  updateResaleCandidateResaleFloor,
  updateResaleDraft,
  updateResalePurchase,
} from './api';
import type { ResaleCostSettingsDraft, ResaleDraftDraft, ResaleInspectionDraft, ResaleListedItemAdoptionDraft, ResalePurchaseDraft, ResaleReturnDraft, ResaleSaleDraft } from './types';

// purchaseTransport 是转换测试使用的完整采购单传输对象，金额为服务端元字符串；candidate_id 为 0 表示手工建立。
const purchaseTransport = {
  id: 3, candidate_id: 0, source_item_id: 'src-1', source_url: 'https://example.invalid/item', title: 'iPad Pro', category: '平板电脑',
  condition_note: '屏幕无划痕', accessories: '原装充电器', buy_price: '100.00', buy_shipping: '10.00',
  sell_shipping: '0.00', target_profit: '30.00', expected_price: '0.00', floor_price: '144.33',
  status: 'pending_inspect' as const, listed_cookie_id: '', listed_item_id: '', bought_at: 0, listed_at: 0, created_at: 1, updated_at: 2,
};

// costSettingsTransport 是转换测试使用的成本参数传输对象，费率单位为万分比，压货阈值单位为天；四张表与金额护栏均已设置。
const costSettingsTransport = {
  platform_fee_bps: 100, return_loss_bps: 200, default_sell_shipping: '12.00', default_target_profit: '30.00', pressure_days: 0,
  allowed_categories: ['平板电脑'], banned_brand_keywords: ['苹果'], require_qualified: ['医疗器械'], virtual_keywords: ['充值卡'],
  max_buy_price: '500.00', min_profit: '20.00', updated_at: 9,
};

// draft 是创建与更新测试共用的最小合法采购单草稿。
const draft: ResalePurchaseDraft = {
  sourceItemId: 'src-1', sourceUrl: '', title: 'iPad Pro', category: '平板电脑', conditionNote: '', accessories: '',
  buyPrice: '100.00', buyShipping: '10.00', sellShipping: '', targetProfit: '', expectedPrice: '',
  status: 'pending_inspect', listedCookieId: '', listedItemId: '', boughtAt: 0,
};

// listedItemTransport 是一行本地在售商品传输对象；金额为服务端元字符串，ai_override 只存在于传输层、UI 模型不携带。
const listedItemTransport = {
  id: 41, cookie_id: 'cookie-1', item_id: 'item-9001', item_title: '保温杯', item_description: '304 不锈钢',
  item_category: '家居日用', item_price: '59.00', item_detail: '详情', item_image: 'https://example.invalid/a.png',
  is_multi_spec: false, multi_quantity_delivery: false, is_multi_qty_ship: false, postage_mode: '' as const, ai_override: 'inherit' as const,
};

// listedItemAdoptionDraft 是已勾选发货确认、底价留空的最小接入草稿；标题与类目留空由服务端用本地商品事实预填。
const listedItemAdoptionDraft: ResaleListedItemAdoptionDraft = {
  cookieId: 'cookie-1', itemId: 'item-9001', title: '', category: '', conditionNote: '', accessories: '',
  buyPrice: '', buyShipping: '', sellShipping: '', targetProfit: '', floorPrice: '', boughtAt: 0,
  confirmPhysicalShipment: true,
};

// listedItemAdoptionResponseTransport 是接入成功响应传输对象；知识同步恒不可用，notices 含下架后状态不自动变更的声明。
const listedItemAdoptionResponseTransport = {
  purchase: { ...purchaseTransport, status: 'listed' as const, listed_cookie_id: 'cookie-1', listed_item_id: 'item-9001' },
  knowledge_sync_available: false, sale_registration_available: true, shipment_gate_changed: true,
  notices: ['商品下架后采购单不会自动变更状态，请在台账手动置为已放弃。', '接入不发起任何平台请求。'],
};

// listedItemRepriceResponseTransport 是老商品改价成功响应传输对象；主键是采购单而不是草稿。
const listedItemRepriceResponseTransport = {
  purchase_id: 3, before_price: '169.00', applied_price: '152.10', floor_price: '110.00', skipped: false, reason: '改价已生效',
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
      id: 3, candidateId: 0, sourceItemId: 'src-1', sourceUrl: 'https://example.invalid/item', title: 'iPad Pro', category: '平板电脑',
      conditionNote: '屏幕无划痕', accessories: '原装充电器', buyPrice: '100.00', buyShipping: '10.00',
      sellShipping: '0.00', targetProfit: '30.00', expectedPrice: '0.00', floorPrice: '144.33',
      status: 'pending_inspect', listedCookieId: '', listedItemId: '', boughtAt: 0, listedAt: 0, createdAt: 1, updatedAt: 2,
    });
  });

  test('成本参数传输对象转换为 UI 模型并保留万分比整数', /* 当前回调验证费率不被提前换算成百分比且四张筛选表与金额护栏不丢项。 */ () => {
    expect(toCostSettings(costSettingsTransport)).toEqual({
      platformFeeBps: 100, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00', pressureDays: 0,
      allowedCategories: ['平板电脑'], bannedBrandKeywords: ['苹果'], requireQualified: ['医疗器械'], virtualKeywords: ['充值卡'],
      maxBuyPrice: '500.00', minProfit: '20.00', updatedAt: 9,
    });
  });

  test('成本参数的四张筛选表在响应为非数组时归一为空数组', /* 当前回调验证异常载荷不会让页面的关键词列表遍历失败。 */ () => {
    // broken 是四张表被错误序列化成非数组的异常响应。
    const broken = {
      ...costSettingsTransport,
      allowed_categories: null as never, banned_brand_keywords: undefined as never,
      require_qualified: '平板电脑' as never, virtual_keywords: 0 as never,
    };
    // model 是归一化后的 UI 模型。
    const model = toCostSettings(broken);
    expect(model.allowedCategories).toEqual([]);
    expect(model.bannedBrandKeywords).toEqual([]);
    expect(model.requireQualified).toEqual([]);
    expect(model.virtualKeywords).toEqual([]);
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
    // savedDraft 是提交保存的完整成本参数草稿，四张表与金额护栏均已填写。
    const savedDraft: ResaleCostSettingsDraft = {
      platformFeeBps: 100, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00', pressureDays: 7,
      allowedCategories: ['平板电脑'], bannedBrandKeywords: ['苹果'], requireQualified: ['医疗器械'], virtualKeywords: ['充值卡'],
      maxBuyPrice: '500.00', minProfit: '20.00',
    };
    await saveResaleCostSettings(savedDraft);
    expect(putMock).toHaveBeenCalledWith('/api/v1/resale/cost-settings', expect.objectContaining({ body: {
      platform_fee_bps: 100, return_loss_bps: 200, default_sell_shipping: '12.00', default_target_profit: '30.00', pressure_days: 7,
      allowed_categories: ['平板电脑'], banned_brand_keywords: ['苹果'], require_qualified: ['医疗器械'], virtual_keywords: ['充值卡'],
      max_buy_price: '500.00', min_profit: '20.00',
    } }));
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

// candidateTransport 是候选转换测试使用的完整传输对象；回收底价两列与红旗、重复列表都是契约必填字段。
const candidateTransport = {
  id: 8, raw_text: 'iPad Pro 11 几乎全新 120 包邮', parsed: parsedCandidateTransport, decision: 'buy',
  resale_floor_cents: 0, resale_floor_source: '',
  risk_flags: [{ rule_id: 'high_shipping', name: '高运费陷阱', excerpt: '120 不包邮' }], duplicate_of: [3],
  created_at: 7, updated_at: 8,
};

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
    expect(toMarketSearchResult({ keyword: 'iPad Pro', samples: null as never, stats: marketStatsTransport, total_count: 0, total_count_provided: false, has_more: false }).samples).toEqual([]);
    expect(toMarketSearchResult({ keyword: 'iPad Pro', samples: [marketSampleTransport], stats: marketStatsTransport, total_count: 1, total_count_provided: true, has_more: true })).toEqual({
      keyword: 'iPad Pro', samples: [toMarketSample(marketSampleTransport)], stats: toMarketStats(marketStatsTransport), totalCount: 1, totalCountProvided: true, hasMore: true,
    });
  });

  test('搜索结果原样透传平台是否给出命中总数而不由 totalCount 推断', /* 当前回调验证平台未提供总量时的 0 不会被转换层补成「平台确实说命中 0 条」。 */ () => {
    expect(toMarketSearchResult({ keyword: 'iPad Pro', samples: [], stats: marketStatsTransport, total_count: 0, total_count_provided: false, has_more: false }).totalCountProvided).toBe(false);
    expect(toMarketSearchResult({ keyword: 'iPad Pro', samples: [], stats: marketStatsTransport, total_count: 0, total_count_provided: true, has_more: false }).totalCountProvided).toBe(true);
  });

  test('行情搜索提交账号与关键词请求体', /* 当前回调验证平台搜索只在用户明确触发时发起。 */ async () => {
    postMock.mockResolvedValue({ data: { keyword: 'iPad Pro', samples: [], stats: marketStatsTransport, total_count: 0, total_count_provided: false, has_more: false } });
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

  test('候选回收底价两列原样映射为 UI 字段', /* 当前回调验证响应字段名与 UI 字段名的映射不丢不换算。 */ () => {
    expect(toCandidate(candidateTransport)).toEqual({
      id: 8, rawText: 'iPad Pro 11 几乎全新 120 包邮', parsed: toParsedCandidate(parsedCandidateTransport), decision: 'buy',
      resaleFloorCents: 0, resaleFloorSource: '',
      riskFlags: [{ ruleId: 'high_shipping', name: '高运费陷阱', excerpt: '120 不包邮' }], duplicateOf: [3],
      createdAt: 7, updatedAt: 8,
    });
    // flooredCandidate 是已录入底价的传输对象；分值与来源说明必须原样带入，不做元分换算。
    const flooredCandidate = toCandidate({ ...candidateTransport, resale_floor_cents: 88000, resale_floor_source: '转转询价' });
    expect(flooredCandidate.resaleFloorCents).toBe(88000);
    expect(flooredCandidate.resaleFloorSource).toBe('转转询价');
    // defensiveCandidate 验证非数组的红旗与重复载荷会被防御性归一为空数组。
    const defensiveCandidate = toCandidate({ ...candidateTransport, risk_flags: null as never, duplicate_of: null as never });
    expect(defensiveCandidate.riskFlags).toEqual([]);
    expect(defensiveCandidate.duplicateOf).toEqual([]);
  });

  test('回收底价按候选主键提交分值与来源说明并返回读回的候选', /* 当前回调验证请求字段名与响应字段名不同但适配层各自映射正确。 */ async () => {
    putMock.mockResolvedValue({ data: { ...candidateTransport, resale_floor_cents: 66050, resale_floor_source: '线下询价' } });
    // floored 是底价写入后服务端读回的完整候选；响应字段名是 resale_floor_cents 而不是请求的 floor_cents。
    const floored = await updateResaleCandidateResaleFloor(8, 66050, '线下询价');
    expect(putMock).toHaveBeenCalledWith('/api/v1/resale/candidates/{candidate_id}/resale-floor', expect.objectContaining({ params: { path: { candidate_id: 8 } }, body: { floor_cents: 66050, source: '线下询价' } }));
    expect(floored.resaleFloorCents).toBe(66050);
    expect(floored.resaleFloorSource).toBe('线下询价');
  });

  test('清空回收底价时提交零分与空来源', /* 当前回调验证清空语义不依赖省略字段。 */ async () => {
    putMock.mockResolvedValue({ data: candidateTransport });
    await updateResaleCandidateResaleFloor(8, 0, '');
    expect(putMock).toHaveBeenCalledWith('/api/v1/resale/candidates/{candidate_id}/resale-floor', expect.objectContaining({ body: { floor_cents: 0, source: '' } }));
  });

  test('回收底价被服务端拒绝时 400 原样传播', /* 当前回调验证负值等校验失败不会被适配层吞成成功。 */ async () => {
    // validationFailure 是服务端对负底价返回的统一错误实例。
    const validationFailure = new ApiError(400, { code: 'validation_error', message: '回收底价不能为负' });
    putMock.mockRejectedValue(validationFailure);
    await expect(updateResaleCandidateResaleFloor(8, -1, '询价')).rejects.toBe(validationFailure);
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

  test('批量筛选提交主键列表并返回带主键的重排结论', /* 当前回调验证重排后仍能按主键对应回候选，且响应不是数组时归一为空列表。 */ async () => {
    // batchEntries 是服务端按日均毛利重排后的带主键结论；顺序与入参不同，适配层不得重排或去重。
    const batchEntries = [
      { candidate_id: 12, result: { ...screeningResultTransport, decision: 'buy', profit_per_day: '40.00', pressure_days: 8 } },
      { candidate_id: 8, result: screeningResultTransport },
    ];
    postMock.mockResolvedValue({ data: batchEntries });
    // entries 是批量筛选返回的 UI 模型列表。
    const entries = await screenResaleCandidatesBatch([8, 12]);
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/candidates/screen-batch', expect.objectContaining({ body: { candidate_ids: [8, 12] } }));
    expect(entries.map(/* entry 是单条带主键的筛选结论。 */ entry => entry.candidateId)).toEqual([12, 8]);
    expect(entries[0].result).toEqual(toScreeningResult(batchEntries[0].result));
    expect(entries[1].result).toEqual(toScreeningResult(batchEntries[1].result));
    expect(toScreeningEntry(batchEntries[0])).toEqual({ candidateId: 12, result: toScreeningResult(batchEntries[0].result) });
  });

  test('批量筛选在空主键列表与非数组响应时都不产生异常', /* 当前回调验证空批量合法且异常载荷不会让页面遍历失败。 */ async () => {
    postMock.mockResolvedValue({ data: [] });
    expect(await screenResaleCandidatesBatch([])).toEqual([]);
    expect(postMock).toHaveBeenLastCalledWith('/api/v1/resale/candidates/screen-batch', expect.objectContaining({ body: { candidate_ids: [] } }));
    postMock.mockResolvedValue({ data: null });
    expect(await screenResaleCandidatesBatch([8])).toEqual([]);
  });

  test('批量筛选只提交主键列表而不携带任何路径或查询参数', /* 当前回调验证该端点在生成契约里没有 path 与 query，适配层不得附多余键。 */ async () => {
    postMock.mockResolvedValue({ data: [] });
    await screenResaleCandidatesBatch([8, 9]);
    // batchArgs 是本次调用实际传给契约客户端的参数，用于证明只有 body 与 signal。
    const batchArgs = postMock.mock.calls[0][1];
    expect(batchArgs).not.toHaveProperty('params');
    expect(Object.keys(batchArgs)).toEqual(['body', 'signal']);
  });

  test('批量筛选的服务端拒绝原样传播', /* 当前回调验证超上限与候选不存在不会被适配层吞成空列表。 */ async () => {
    // tooManyFailure 是超过单批硬上限时服务端返回的统一错误实例。
    const tooManyFailure = new ApiError(400, { code: 'validation_error', message: '单批筛选最多 100 条候选' });
    postMock.mockRejectedValue(tooManyFailure);
    await expect(screenResaleCandidatesBatch([1, 2, 3])).rejects.toBe(tooManyFailure);
    // notFoundFailure 是任一候选不存在或不属于当前用户时服务端返回的统一错误实例。
    const notFoundFailure = new ApiError(404, { code: 'not_found', message: '候选商品不存在' });
    postMock.mockRejectedValue(notFoundFailure);
    await expect(screenResaleCandidatesBatch([404])).rejects.toMatchObject({ status: 404, code: 'not_found' });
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

  test('样本转候选按样本主键请求且绝不携带请求体', /* 当前回调验证无体端点不会被前端附加空对象而触发服务端解码失败。 */ async () => {
    // candidate 是样本转候选成功后返回的 UI 模型。
    const candidate = await promoteSampleToCandidate(4);
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/market/samples/{sample_id}/candidates', expect.objectContaining({ params: { path: { sample_id: 4 } } }));
    // promoteArgs 是本次调用实际传给契约客户端的参数，用于证明没有 body 键。
    const promoteArgs = postMock.mock.calls[0][1];
    expect(promoteArgs).not.toHaveProperty('body');
    expect(Object.keys(promoteArgs)).toEqual(['params', 'signal']);
    expect(candidate).toEqual(toCandidate(candidateTransport));
  });

  test('样本不存在时转候选的 404 原样传播', /* 当前回调验证样本归属校验失败不会被适配层吞成空候选。 */ async () => {
    // notFoundFailure 是样本不存在或不属于当前用户时服务端返回的统一错误实例。
    const notFoundFailure = new ApiError(404, { code: 'not_found', message: '行情样本不存在' });
    postMock.mockRejectedValue(notFoundFailure);
    await expect(promoteSampleToCandidate(404)).rejects.toBe(notFoundFailure);
    await expect(promoteSampleToCandidate(404)).rejects.toMatchObject({ status: 404, code: 'not_found' });
  });

  test('候选转采购在不给覆盖值时完全不发送请求体', /* 当前回调验证省略覆盖值不会退化成空对象请求体。 */ async () => {
    postMock.mockResolvedValue({ data: { ...purchaseTransport, candidate_id: 8 } });
    // purchase 是候选转采购成功后返回的 UI 模型，candidateId 必须来自服务端事实。
    const purchase = await createPurchaseFromCandidate(8);
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/candidates/{candidate_id}/purchases', expect.objectContaining({ params: { path: { candidate_id: 8 } } }));
    // purchaseArgs 是本次调用实际传给契约客户端的参数，用于证明没有 body 键。
    const purchaseArgs = postMock.mock.calls[0][1];
    expect(purchaseArgs).not.toHaveProperty('body');
    expect(Object.keys(purchaseArgs)).toEqual(['params', 'signal']);
    expect(purchase.candidateId).toBe(8);
  });

  test('候选转采购在给覆盖值时只提交可编辑字段', /* 当前回调验证服务端事实字段无法被前端伪造。 */ async () => {
    postMock.mockResolvedValue({ data: { ...purchaseTransport, candidate_id: 8 } });
    await createPurchaseFromCandidate(8, { title: '实际谈成的标题', buy_price: '95.00' });
    // overridesBody 是转采购请求实际提交的请求体，只允许八个可编辑字段里的子集。
    const overridesBody = postMock.mock.calls[0][1].body;
    expect(overridesBody).toEqual({ title: '实际谈成的标题', buy_price: '95.00' });
    expect(overridesBody).not.toHaveProperty('status');
    expect(overridesBody).not.toHaveProperty('candidate_id');
    expect(overridesBody).not.toHaveProperty('floor_price');
    expect(overridesBody).not.toHaveProperty('listed_item_id');
  });

  test('候选不存在时转采购的 404 原样传播', /* 当前回调验证候选归属校验失败不会被适配层吞成空采购单。 */ async () => {
    // notFoundFailure 是候选不存在或不属于当前用户时服务端返回的统一错误实例。
    const notFoundFailure = new ApiError(404, { code: 'not_found', message: '候选不存在' });
    postMock.mockRejectedValue(notFoundFailure);
    await expect(createPurchaseFromCandidate(404)).rejects.toBe(notFoundFailure);
  });
});

// inspectionTransport 是验货记录转换测试使用的完整传输对象；该契约不含任何金额字段。
const inspectionTransport = {
  id: 11, purchase_id: 3, result: 'pass' as const, unboxed: true, accessories: '原装充电器', serial_no: 'SN123456',
  flaw_note: '边框轻微磕痕', image_ids: [7, 9], inspected_at: 1700000000, created_at: 1700000100,
};

// draftLocationTransport 是草稿发货地转换测试使用的完整传输对象，八字段全部必填。
const draftLocationTransport = {
  area: '滨江区', city: '杭州市', division_id: '330108', longitude: 120.2, latitude: 30.2, poi_id: 'poi-1', poi_name: '某小区', province: '浙江省',
};

// draftTransport 是上架草稿转换测试使用的完整传输对象，金额为服务端元字符串。
const draftTransport = {
  id: 21, purchase_id: 3, listed_cookie_id: 'cookie-1', title: '二手显示器', description: '成色良好', price: '169.00',
  original_price: '199.00', quantity: 1, postage_mode: 'fixed' as const, postage: '12.00', location: draftLocationTransport,
  cat_id: '5001', cat_name: '数码', channel_cat_id: '6001', tb_cat_id: '7001', image_ids: [7, 9], status: 'draft' as const,
  published_item_id: '', published_item_url: '', write_degraded_reason: '', created_at: 1700000200, updated_at: 1700000300,
  delisted_at: 0,
};

// inspectionDraft 是追加验货测试使用的最小合法草稿，结论已显式选定。
const inspectionDraft: ResaleInspectionDraft = {
  result: 'pass', unboxed: true, accessories: '原装充电器', serialNo: 'SN123456', flawNote: '', imageIds: [7, 9], inspectedAt: 0,
};

// listingDraft 是生成与覆盖草稿测试使用的最小合法草稿；发货地为 null 表示使用者尚未选择。
const listingDraft: ResaleDraftDraft = {
  listedCookieId: 'cookie-1', title: '二手显示器', description: '成色良好', price: '169.00', originalPrice: '', quantity: 1,
  postageMode: 'free', postage: '0.00', location: null, catId: '5001', catName: '数码', channelCatId: '6001', tbCatId: '', imageIds: [7],
};

describe('验货门禁与上架草稿 API 适配器', /* 验货与草稿测试覆盖门禁读法、发货地 null 语义、请求体映射与平台类目推荐。 */ () => {
  beforeEach(/* 当前回调重置契约客户端替身并提供默认响应。 */ () => {
    vi.clearAllMocks();
    getMock.mockResolvedValue({ data: [] });
    postMock.mockResolvedValue({ data: draftTransport });
    putMock.mockResolvedValue({ data: draftTransport });
    deleteMock.mockResolvedValue({ data: { success: true } });
  });

  test('验货记录转换为 UI 模型并在图片不是数组时归一为空数组', /* 当前回调验证实拍图缺失不会让页面遍历失败。 */ () => {
    expect(toInspection(inspectionTransport)).toEqual({
      id: 11, purchaseId: 3, result: 'pass', unboxed: true, accessories: '原装充电器', serialNo: 'SN123456',
      flawNote: '边框轻微磕痕', imageIds: [7, 9], inspectedAt: 1700000000, createdAt: 1700000100,
    });
    expect(toInspection({ ...inspectionTransport, image_ids: null as never }).imageIds).toEqual([]);
  });

  test('验货列表按采购单主键请求并在非数组响应时归一为空列表', /* 当前回调验证空记录不会被渲染成错误。 */ async () => {
    getMock.mockResolvedValue({ data: [inspectionTransport] });
    expect(await listResaleInspections(3)).toEqual([toInspection(inspectionTransport)]);
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/purchases/{purchase_id}/inspections', expect.objectContaining({ params: { path: { purchase_id: 3 } } }));
    getMock.mockResolvedValue({ data: null });
    expect(await listResaleInspections(3)).toEqual([]);
  });

  test('最新验货记录在 404 时返回 null 而不是抛出', /* 当前回调验证「尚无记录或采购单不存在」都按没有可用通过结论处理。 */ async () => {
    getMock.mockResolvedValue({ data: inspectionTransport });
    expect((await getLatestResaleInspection(3))?.id).toBe(11);
    getMock.mockRejectedValue(new ApiError(404, { code: 'not_found', message: '该采购单尚无验货记录' }));
    expect(await getLatestResaleInspection(3)).toBeNull();
  });

  test('最新验货记录在非 404 失败时原样抛出', /* 当前回调验证服务端故障不会被误当成「尚未验货」而静默放行。 */ async () => {
    getMock.mockRejectedValue(new ApiError(500, { code: 'internal', message: '查询最新验货记录失败' }));
    await expect(getLatestResaleInspection(3)).rejects.toThrow('查询最新验货记录失败');
  });

  test('追加验货提交完整请求体且结论未选择时拒绝提交', /* 当前回调验证空结论绝不静默写成任何结论。 */ async () => {
    postMock.mockResolvedValue({ data: inspectionTransport });
    expect((await addResaleInspection(3, inspectionDraft)).result).toBe('pass');
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/purchases/{purchase_id}/inspections', expect.objectContaining({
      params: { path: { purchase_id: 3 } },
      body: { result: 'pass', unboxed: true, accessories: '原装充电器', serial_no: 'SN123456', flaw_note: '', image_ids: [7, 9], inspected_at: 0 },
    }));
    expect(postMock).toHaveBeenCalledTimes(1);
    await expect(addResaleInspection(3, { ...inspectionDraft, result: '' })).rejects.toThrow('请先选择验货结论');
    expect(postMock).toHaveBeenCalledTimes(1);
  });

  test('草稿发货地在响应为 null 或缺失时保留 null', /* 当前回调验证未选择发货地不会被伪造成全空发货地。 */ () => {
    expect(toDraftLocation(draftLocationTransport)).toEqual({
      area: '滨江区', city: '杭州市', divisionId: '330108', longitude: 120.2, latitude: 30.2, poiId: 'poi-1', poiName: '某小区', province: '浙江省',
    });
    expect(toDraftLocation(null)).toBeNull();
    expect(toDraftLocation(undefined)).toBeNull();
  });

  test('草稿转换为 UI 模型并保留金额字符串与 null 发货地', /* 当前回调验证金额不换算且发货地缺失语义不丢失。 */ () => {
    expect(toDraft(draftTransport)).toEqual({
      id: 21, purchaseId: 3, listedCookieId: 'cookie-1', title: '二手显示器', description: '成色良好', price: '169.00',
      originalPrice: '199.00', quantity: 1, postageMode: 'fixed', postage: '12.00',
      location: { area: '滨江区', city: '杭州市', divisionId: '330108', longitude: 120.2, latitude: 30.2, poiId: 'poi-1', poiName: '某小区', province: '浙江省' },
      catId: '5001', catName: '数码', channelCatId: '6001', tbCatId: '7001', imageIds: [7, 9], status: 'draft',
      publishedItemId: '', publishedItemUrl: '', writeDegradedReason: '', createdAt: 1700000200, updatedAt: 1700000300,
      delistedAtUnix: 0,
    });
    expect(toDraft({ ...draftTransport, location: null, image_ids: null as never })).toMatchObject({ location: null, imageIds: [] });
  });

  test('草稿转换透传下架时间且未下架时保留零值', /* 当前回调验证从未下架不会被伪造出一个 1970 年的时间。 */ () => {
    expect(toDraft(draftTransport).delistedAtUnix).toBe(0);
    expect(toDraft({ ...draftTransport, status: 'delisted' as const, delisted_at: 1700000400 }).delistedAtUnix).toBe(1700000400);
  });

  test('下架草稿按草稿主键提交 confirm 为 true 的请求体', /* 当前回调验证下架必须携带显式二次确认事实且只发一次请求。 */ async () => {
    postMock.mockResolvedValue({ data: { ...draftTransport, status: 'delisted' as const, delisted_at: 1700000400 } });
    // delisted 是下架成功后的草稿 UI 模型。
    const delisted = await delistResaleDraft(21);
    expect(delisted.status).toBe('delisted');
    expect(delisted.delistedAtUnix).toBe(1700000400);
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/drafts/{draft_id}/delist', expect.objectContaining({
      params: { path: { draft_id: 21 } },
      body: { confirm: true },
      signal: expect.any(AbortSignal),
    }));
    expect(postMock).toHaveBeenCalledTimes(1);
  });

  test('下架失败时原样抛出且不追加第二次请求', /* 当前回调验证结果不确定不会被适配器静默重放。 */ async () => {
    // delistFailure 是下架结果不确定的接口错误。
    const delistFailure = new ApiError(409, { code: 'conflict', message: '下架结果不确定，需人工核对' });
    postMock.mockRejectedValue(delistFailure);
    await expect(delistResaleDraft(21)).rejects.toBe(delistFailure);
    expect(postMock).toHaveBeenCalledTimes(1);
  });

  test('草稿转换透传写稿降级原因且不把它当可编辑字段', /* 当前回调验证降级原因是服务端事实，非空时必须原样带回页面提示人工审核。 */ () => {
    // degraded 是写稿降级为确定性模板的草稿传输对象，降级原因含服务端脱敏后的文本。
    const degraded = { ...draftTransport, write_degraded_reason: 'AI 写稿不可用：接口返回 503' };
    expect(toDraft(degraded).writeDegradedReason).toBe('AI 写稿不可用：接口返回 503');
  });

  test('草稿列表请求不携带任何参数并在非数组响应时归一为空列表', /* 当前回调验证该端点在生成契约里没有 path 与 query。 */ async () => {
    getMock.mockResolvedValue({ data: [draftTransport] });
    expect(await listResaleDrafts()).toEqual([toDraft(draftTransport)]);
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/drafts', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(getMock.mock.calls[0][1]).not.toHaveProperty('params');
    getMock.mockResolvedValue({ data: null });
    expect(await listResaleDrafts()).toEqual([]);
  });

  test('生成草稿在未选择发货地时整体省略该字段', /* 当前回调验证省略与全空发货地在服务端语义不同。 */ async () => {
    await createResaleDraft(3, listingDraft);
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/purchases/{purchase_id}/drafts', expect.objectContaining({ params: { path: { purchase_id: 3 } } }));
    // body 是生成草稿提交的实际请求体。
    const body = postMock.mock.calls[0][1].body;
    expect(body).not.toHaveProperty('location');
    expect(body).toMatchObject({ listed_cookie_id: 'cookie-1', title: '二手显示器', price: '169.00', quantity: 1, postage_mode: 'free', postage: '0.00', cat_id: '5001', cat_name: '数码', channel_cat_id: '6001', image_ids: [7] });
  });

  test('已选择发货地时提交完整八字段', /* 当前回调验证发货地不会被拆成可选字段而漏项。 */ async () => {
    await createResaleDraft(3, { ...listingDraft, location: toDraftLocation(draftLocationTransport) });
    expect(postMock.mock.calls[0][1].body.location).toEqual(draftLocationTransport);
  });

  test('覆盖草稿按主键提交并显式携带标题', /* 当前回调验证编辑端口没有写稿兜底，标题必须随请求提交。 */ async () => {
    await updateResaleDraft(21, listingDraft);
    expect(putMock).toHaveBeenCalledWith('/api/v1/resale/drafts/{draft_id}', expect.objectContaining({ params: { path: { draft_id: 21 } }, body: expect.objectContaining({ title: '二手显示器' }) }));
  });

  test('单条读取与删除按数字主键请求', /* 当前回调验证路径参数使用生成契约的数字类型。 */ async () => {
    getMock.mockResolvedValue({ data: draftTransport });
    expect((await getResaleDraft(21)).title).toBe('二手显示器');
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/drafts/{draft_id}', expect.objectContaining({ params: { path: { draft_id: 21 } } }));
    expect(await deleteResaleDraft(21)).toBeUndefined();
    expect(deleteMock).toHaveBeenCalledWith('/api/v1/resale/drafts/{draft_id}', expect.objectContaining({ params: { path: { draft_id: 21 } } }));
  });

  test('发布草稿不携带请求体', /* 当前回调验证发布内容只能来自已落库草稿，前端无法在发布时临时改价。 */ async () => {
    expect((await publishResaleDraft(21)).id).toBe(21);
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/drafts/{draft_id}/publish', expect.objectContaining({ params: { path: { draft_id: 21 } } }));
    expect(postMock.mock.calls[0][1]).not.toHaveProperty('body');
  });

  test('类目推荐在频道类目缺失时归一为空串', /* 当前回调验证草稿校验要求频道类目必填，页面必须能识别缺失并要求手填。 */ () => {
    expect(toDraftCategory({ cat_id: '5001', cat_name: '数码', channel_cat_id: '6001', tb_cat_id: '7001' })).toEqual({ catId: '5001', catName: '数码', channelCatId: '6001', tbCatId: '7001' });
    expect(toDraftCategory({ cat_id: '5001', cat_name: '数码' })).toEqual({ catId: '5001', catName: '数码', channelCatId: '', tbCatId: '' });
  });

  test('类目推荐提交账号与关键词且在 success 为 false 时返回 null', /* 当前回调验证失败响应不会把不可信类目写入草稿。 */ async () => {
    postMock.mockResolvedValue({ data: { success: true, category: { cat_id: '5001', cat_name: '数码', channel_cat_id: '6001' } } });
    expect(await recommendDraftCategory('cookie-1', '显示器')).toEqual({ catId: '5001', catName: '数码', channelCatId: '6001', tbCatId: '' });
    expect(postMock).toHaveBeenCalledWith('/api/v1/items/publish-categories/recommend', expect.objectContaining({ body: { cookie_id: 'cookie-1', keyword: '显示器' } }));
    postMock.mockResolvedValue({ data: { success: false, category: { cat_id: '', cat_name: '' } } });
    expect(await recommendDraftCategory('cookie-1', '显示器')).toBeNull();
  });
});

// saleCandidateTransport 是可登记成交候选转换测试使用的完整传输对象；金额原文与时间原文按平台格式原样保留，amount_valid 为 false 时该候选禁止登记。
const saleCandidateTransport = {
  order_id: 'ord-1', cookie_id: 'cookie-1', item_id: 'item-1', amount: '¥1,299.00', amount_price: '1299.00', amount_valid: true,
  quantity: '1', order_status: 'pending_ship', buyer_id: 'buyer-1', created_at: '2026-01-02 10:00:00', paid_at: '2026-01-02 10:05:00', already_registered: false,
};

// saleTransport 是销售单转换测试使用的完整传输对象；金额为服务端元字符串，returned 标记该成交是否已发生卖出退货。
const saleTransport = {
  id: 31, purchase_id: 3, order_id: 'ord-1', cookie_id: 'cookie-1', item_id: 'item-1', amount: '1299.00',
  quantity: '1', order_status: 'pending_ship', returned: false, sold_at: 1700000400, created_at: 1700000500, updated_at: 1700000600,
};

// returnTransport 是退货对账转换测试使用的完整传输对象；actual_loss 是使用者填写的服务端事实，转换层只原样搬运而不重算。
const returnTransport = {
  id: 41, purchase_id: 3, sale_id: 31, kind: 'sell_return' as const, responsibility: 'buyer' as const,
  refund: '1299.00', actual_loss: '85.50', note: '买家以成色不符要求退货', occurred_at: 1700000700, created_at: 1700000800,
};

// profitTotalsTransport 是毛利金额集合转换测试使用的传输对象；六个金额单位都是元且可为负，负号与两位小数必须原样透传。
const profitTotalsTransport = {
  sale_count: 2, gross: '-12.50', platform_fee: '13.00', return_loss: '26.00', estimated_net: '-51.50', actual_loss: '85.50', actual_net: '-111.00',
};

// profitMonthRowTransport 是按成交月份聚合的单个传输行；月份口径不含实际损失，因此没有 actual_loss 与 actual_net。
const profitMonthRowTransport = { month: '2026-01', sale_count: 2, gross: '-12.50', platform_fee: '13.00', return_loss: '26.00', estimated_net: '-51.50' };

// profitSummaryTransport 是毛利看板转换测试使用的完整传输对象；truncated 为 true 时看板不得被当作完整数据。
const profitSummaryTransport = {
  totals: profitTotalsTransport,
  by_category: [{ category: '平板电脑', totals: profitTotalsTransport }],
  by_purchase: [{ purchase_id: 3, title: 'iPad Pro', category: '平板电脑', cost_known: false, totals: profitTotalsTransport }],
  by_month: [profitMonthRowTransport],
  truncated: true,
  warnings: ['明细读取已被硬上限截断'],
};

// pressureAdviceTransport 是压货降价建议转换测试使用的传输对象；预期售价未校准时建议价与下探幅度都是 0.00，页面不得当成真实定价。
const pressureAdviceTransport = {
  pressure_days: 45, threshold_days: 30, over_days: 15, expected_price: '0.00', floor_price: '144.33',
  suggested_price: '0.00', actual_drop: '0.00', reason: '预期售价尚未校准，暂不建议改价',
};

// pressureTransport 是压货提醒转换测试使用的完整传输对象；上架时间恒为正，提醒只提示而不携带任何可执行改价动作。
const pressureTransport = {
  purchase_id: 3, title: 'iPad Pro', category: '平板电脑', listed_cookie_id: 'cookie-1', listed_item_id: 'item-1',
  listed_at: 1700000000, advice: pressureAdviceTransport,
};

// repriceResponseTransport 是受控改价响应转换测试使用的完整传输对象；skipped 为 false 表示平台真的收到了改价请求。
const repriceResponseTransport = {
  draft_id: 23, before_price: '169.00', applied_price: '152.10', floor_price: '110.00', skipped: false, reason: '改价已生效',
};

// repriceEventTransport 是改价审计事件转换测试使用的完整传输对象；platform_contacted 为 false 表示本地闸门拦下、平台零请求。
const repriceEventTransport = {
  id: 51, purchase_id: 3, draft_id: 23, cookie_id: 'cookie-1', item_id: 'item-9001',
  before_price: '169.00', after_price: '152.10', floor_price: '110.00',
  status: 'applied' as const, platform_contacted: true, reason: '改价已生效', source: 'manual' as const, created_at: 1700000900,
};

// saleDraft 是成交登记测试使用的最小合法草稿；只有订单标识与成交时间可写，成交金额与订单状态一律由服务端从本地订单事实读取。
const saleDraft: ResaleSaleDraft = { orderId: 'ord-1', soldAt: 1700000400 };

// returnDraft 是退货登记测试使用的最小合法草稿；类型与责任方必须由使用者显式选定，未选择时转换请求会直接抛出。
const returnDraft: ResaleReturnDraft = {
  saleId: 31, kind: 'sell_return', responsibility: 'buyer', refund: '1299.00', actualLoss: '85.50', note: '买家以成色不符要求退货', occurredAt: 1700000700,
};

// readFixturesByPath 保存只读端点路径字面量到默认成功载荷的映射；列表端点的载荷是裸数组，看板端点的载荷是单个对象。
const readFixturesByPath: Record<string, unknown> = {
  '/api/v1/resale/purchases/{purchase_id}/sale-candidates': [saleCandidateTransport],
  '/api/v1/resale/sales': [saleTransport],
  '/api/v1/resale/purchases/{purchase_id}/returns': [returnTransport],
  '/api/v1/resale/profits/summary': profitSummaryTransport,
  '/api/v1/resale/pressures': [pressureTransport],
  '/api/v1/resale/reprice-events': [repriceEventTransport],
};

// writeFixturesByPath 保存写入端点路径字面量到落库后完整记录的映射；写入端点一律返回单条记录而不是列表。
const writeFixturesByPath: Record<string, unknown> = {
  '/api/v1/resale/purchases/{purchase_id}/sales': saleTransport,
  '/api/v1/resale/purchases/{purchase_id}/returns': returnTransport,
  '/api/v1/resale/drafts/{draft_id}/reprice': repriceResponseTransport,
};

describe('成交登记、退货对账与毛利核算 API 适配器', /* 第四批测试覆盖成交候选与销售单、退货对账、毛利三个聚合切片与压货提醒的转换、端点与失败传播。 */ () => {
  beforeEach(/* 当前回调重置全部替身（含一次性返回值队列）并按端点装载销售单、退货与毛利夹具。 */ () => {
    vi.resetAllMocks();
    getMock.mockImplementation(/* path 是适配器传给契约客户端的端点路径字面量。 */ (path: string) => Promise.resolve({ data: readFixturesByPath[path] ?? [] }));
    postMock.mockImplementation(/* path 是适配器传给契约客户端的端点路径字面量。 */ (path: string) => Promise.resolve({ data: writeFixturesByPath[path] ?? saleTransport }));
  });

  test('成交候选传输对象转换为 UI 模型并原样保留金额与时间原文', /* 当前回调验证平台原文不被解析或换算，且金额不可解析的候选仍完整返回供页面禁用。 */ () => {
    expect(toSaleCandidate(saleCandidateTransport)).toEqual({
      orderId: 'ord-1', cookieId: 'cookie-1', itemId: 'item-1', amount: '¥1,299.00', amountPrice: '1299.00', amountValid: true,
      quantity: '1', orderStatus: 'pending_ship', buyerId: 'buyer-1', createdAt: '2026-01-02 10:00:00', paidAt: '2026-01-02 10:05:00', alreadyRegistered: false,
    });
    expect(toSaleCandidate({ ...saleCandidateTransport, amount: '', amount_price: '0.00', amount_valid: false, already_registered: true })).toMatchObject({
      amount: '', amountPrice: '0.00', amountValid: false, alreadyRegistered: true,
    });
  });

  test('销售单传输对象转换为 UI 模型并保留服务端金额字符串', /* 当前回调验证金额不重算且退货标记随成交一起透出。 */ () => {
    expect(toSale(saleTransport)).toEqual({
      id: 31, purchaseId: 3, orderId: 'ord-1', cookieId: 'cookie-1', itemId: 'item-1', amount: '1299.00',
      quantity: '1', orderStatus: 'pending_ship', returned: false, soldAt: 1700000400, createdAt: 1700000500, updatedAt: 1700000600,
    });
    expect(toSale({ ...saleTransport, returned: true }).returned).toBe(true);
  });

  test('退货记录传输对象转换为 UI 模型并保留使用者填写的实际损失', /* 当前回调验证实际损失不被退货损耗覆盖，且买入退款不携带销售单。 */ () => {
    expect(toReturn(returnTransport)).toEqual({
      id: 41, purchaseId: 3, saleId: 31, kind: 'sell_return', responsibility: 'buyer', refund: '1299.00',
      actualLoss: '85.50', note: '买家以成色不符要求退货', occurredAt: 1700000700, createdAt: 1700000800,
    });
    expect(toReturn({ ...returnTransport, kind: 'buy_refund', sale_id: 0 })).toMatchObject({ kind: 'buy_refund', saleId: 0, actualLoss: '85.50' });
  });

  test('毛利金额集合六个金额原样透传且负值不被截断', /* 当前回调验证负毛利与负净利按带符号元字符串送达页面。 */ () => {
    expect(toProfitTotals(profitTotalsTransport)).toEqual({
      saleCount: 2, gross: '-12.50', platformFee: '13.00', returnLoss: '26.00', estimatedNet: '-51.50', actualLoss: '85.50', actualNet: '-111.00',
    });
    expect(toProfitTotals({ ...profitTotalsTransport, gross: '-0.05', estimated_net: '-0.05', actual_net: '-0.05' })).toMatchObject({
      gross: '-0.05', estimatedNet: '-0.05', actualNet: '-0.05',
    });
  });

  test('按类目聚合行在响应非数组时归一为空列表', /* 当前回调验证异常载荷不会让看板遍历失败。 */ () => {
    expect(toProfitCategoryRows([{ category: '平板电脑', totals: profitTotalsTransport }])).toEqual([{ category: '平板电脑', totals: toProfitTotals(profitTotalsTransport) }]);
    expect(toProfitCategoryRows(null)).toEqual([]);
    expect(toProfitCategoryRows(undefined)).toEqual([]);
    expect(toProfitCategoryRows({ category: '平板电脑', totals: profitTotalsTransport } as never)).toEqual([]);
  });

  test('按批次聚合行保留成本不可读标记并在响应非数组时归一为空列表', /* 当前回调验证成本缺失只提示而不丢弃该批次成交。 */ () => {
    expect(toProfitPurchaseRows(profitSummaryTransport.by_purchase)).toEqual([{
      purchaseId: 3, title: 'iPad Pro', category: '平板电脑', costKnown: false, totals: toProfitTotals(profitTotalsTransport),
    }]);
    expect(toProfitPurchaseRows([{ purchase_id: 9, title: '未知批次', category: '', cost_known: true, totals: profitTotalsTransport }])).toEqual([{
      purchaseId: 9, title: '未知批次', category: '', costKnown: true, totals: toProfitTotals(profitTotalsTransport),
    }]);
    expect(toProfitPurchaseRows(null)).toEqual([]);
    expect(toProfitPurchaseRows(undefined)).toEqual([]);
    expect(toProfitPurchaseRows('2026-01' as never)).toEqual([]);
  });

  test('按成交月份聚合行不含实际损失与实际净利', /* 当前回调验证月份口径不会泄漏采购单归属的实际损失。 */ () => {
    // rows 是按成交月份聚合后的 UI 行集合。
    const rows = toProfitMonthRows([profitMonthRowTransport]);
    expect(rows).toEqual([{ month: '2026-01', saleCount: 2, gross: '-12.50', platformFee: '13.00', returnLoss: '26.00', estimatedNet: '-51.50' }]);
    expect(Object.keys(rows[0]).sort()).toEqual(['estimatedNet', 'gross', 'month', 'platformFee', 'returnLoss', 'saleCount']);
    expect(rows[0]).not.toHaveProperty('actualLoss');
    expect(rows[0]).not.toHaveProperty('actualNet');
    expect(toProfitMonthRows([{ ...profitMonthRowTransport, actual_loss: '85.50', actual_net: '-111.00' } as never])[0]).not.toHaveProperty('actualLoss');
    expect(toProfitMonthRows(null)).toEqual([]);
    expect(toProfitMonthRows(undefined)).toEqual([]);
    expect(toProfitMonthRows('2026-01' as never)).toEqual([]);
  });

  test('毛利看板在聚合切片与警示非数组时归一为空数组', /* 当前回调验证截断标记与警示文本语义不丢失，且警示数组不与响应共享引用。 */ () => {
    // summary 是完整看板转换后的 UI 模型。
    const summary = toProfitSummary(profitSummaryTransport);
    expect(summary).toEqual({
      totals: toProfitTotals(profitTotalsTransport),
      byCategory: [{ category: '平板电脑', totals: toProfitTotals(profitTotalsTransport) }],
      byPurchase: [{ purchaseId: 3, title: 'iPad Pro', category: '平板电脑', costKnown: false, totals: toProfitTotals(profitTotalsTransport) }],
      byMonth: [{ month: '2026-01', saleCount: 2, gross: '-12.50', platformFee: '13.00', returnLoss: '26.00', estimatedNet: '-51.50' }],
      truncated: true,
      warnings: ['明细读取已被硬上限截断'],
    });
    expect(summary.warnings).not.toBe(profitSummaryTransport.warnings);
    expect(toProfitSummary({ ...profitSummaryTransport, by_category: null as never, by_purchase: undefined as never, by_month: {} as never, warnings: null as never })).toMatchObject({
      byCategory: [], byPurchase: [], byMonth: [], warnings: [], truncated: true,
    });
  });

  test('压货降价建议与压货提醒转换为 UI 模型且未校准时建议价保持零值', /* 当前回调验证未校准建议不会被页面当成真实定价。 */ () => {
    expect(toPressureAdvice(pressureAdviceTransport)).toEqual({
      pressureDays: 45, thresholdDays: 30, overDays: 15, expectedPrice: '0.00', floorPrice: '144.33',
      suggestedPrice: '0.00', actualDrop: '0.00', reason: '预期售价尚未校准，暂不建议改价',
    });
    expect(toPressureAdvice({ ...pressureAdviceTransport, expected_price: '169.00', suggested_price: '152.10', actual_drop: '16.90' })).toMatchObject({
      expectedPrice: '169.00', suggestedPrice: '152.10', actualDrop: '16.90',
    });
    expect(toPressure(pressureTransport)).toEqual({
      purchaseId: 3, title: 'iPad Pro', category: '平板电脑', listedCookieId: 'cookie-1', listedItemId: 'item-1',
      listedAt: 1700000000, advice: toPressureAdvice(pressureAdviceTransport),
    });
  });

  test('默认夹具按端点路径给出成交、退货与毛利的成功载荷', /* 当前回调验证夹具表与端点路径字面量一一对应，不存在错配。 */ async () => {
    expect(await listResaleSaleCandidates(3)).toEqual([toSaleCandidate(saleCandidateTransport)]);
    expect(await listResaleSales()).toEqual([toSale(saleTransport)]);
    expect(await listResaleReturns(3)).toEqual([toReturn(returnTransport)]);
    expect(await summarizeResaleProfits()).toEqual(toProfitSummary(profitSummaryTransport));
    expect(await listResalePressures()).toEqual([toPressure(pressureTransport)]);
    expect(await registerResaleSale(3, saleDraft)).toEqual(toSale(saleTransport));
    expect(await addResaleReturn(3, returnDraft)).toEqual(toReturn(returnTransport));
    expect(getMock.mock.calls.map(/* call 是一次契约客户端调用。 */ call => call[0])).toEqual([
      '/api/v1/resale/purchases/{purchase_id}/sale-candidates',
      '/api/v1/resale/sales',
      '/api/v1/resale/purchases/{purchase_id}/returns',
      '/api/v1/resale/profits/summary',
      '/api/v1/resale/pressures',
    ]);
    expect(postMock.mock.calls.map(/* call 是一次契约客户端调用。 */ call => call[0])).toEqual([
      '/api/v1/resale/purchases/{purchase_id}/sales',
      '/api/v1/resale/purchases/{purchase_id}/returns',
    ]);
  });

  test('候选订单列表按采购单主键请求并在非数组响应时归一为空列表', /* 当前回调验证该端点只读本地订单表且不产生任何写入调用。 */ async () => {
    getMock.mockResolvedValue({ data: [saleCandidateTransport] });
    expect(await listResaleSaleCandidates(3)).toEqual([toSaleCandidate(saleCandidateTransport)]);
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/purchases/{purchase_id}/sale-candidates', expect.objectContaining({ params: { path: { purchase_id: 3 } } }));
    expect(postMock).not.toHaveBeenCalled();
    getMock.mockResolvedValue({ data: null });
    expect(await listResaleSaleCandidates(3)).toEqual([]);
  });

  test('成交登记只提交订单标识与成交时间', /* 当前回调验证金额、数量与订单状态不会被前端伪造而绕过订单核对。 */ async () => {
    expect(await registerResaleSale(3, saleDraft)).toEqual(toSale(saleTransport));
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/purchases/{purchase_id}/sales', expect.objectContaining({ params: { path: { purchase_id: 3 } } }));
    // body 是成交登记实际提交的请求体。
    const body = postMock.mock.calls[0][1].body;
    expect(body).toEqual({ order_id: 'ord-1', sold_at: 1700000400 });
    expect(Object.keys(body).sort()).toEqual(['order_id', 'sold_at']);
    expect(body).not.toHaveProperty('amount');
    expect(body).not.toHaveProperty('quantity');
    expect(body).not.toHaveProperty('order_status');
    expect(getMock).not.toHaveBeenCalled();
  });

  test('销售单列表不携带任何参数并在非数组响应时归一为空列表', /* 当前回调验证该端点在生成契约里没有 path 与 query。 */ async () => {
    getMock.mockResolvedValue({ data: [saleTransport] });
    expect(await listResaleSales()).toEqual([toSale(saleTransport)]);
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/sales', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(getMock.mock.calls[0][1]).not.toHaveProperty('params');
    expect(Object.keys(getMock.mock.calls[0][1])).toEqual(['signal']);
    getMock.mockResolvedValue({ data: null });
    expect(await listResaleSales()).toEqual([]);
  });

  test('退货列表按采购单主键请求并在非数组响应时归一为空列表', /* 当前回调验证归属键下推到服务端而不是本地过滤。 */ async () => {
    getMock.mockResolvedValue({ data: [returnTransport] });
    expect(await listResaleReturns(3)).toEqual([toReturn(returnTransport)]);
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/purchases/{purchase_id}/returns', expect.objectContaining({ params: { path: { purchase_id: 3 } } }));
    getMock.mockResolvedValue({ data: null });
    expect(await listResaleReturns(3)).toEqual([]);
  });

  test('退货登记提交完整请求体且类型或责任方未选择时拒绝提交', /* 当前回调验证未选择时绝不静默写成任何一种取值，也不会发出请求。 */ async () => {
    postMock.mockResolvedValue({ data: returnTransport });
    expect(await addResaleReturn(3, returnDraft)).toEqual(toReturn(returnTransport));
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/purchases/{purchase_id}/returns', expect.objectContaining({
      params: { path: { purchase_id: 3 } },
      body: { sale_id: 31, kind: 'sell_return', responsibility: 'buyer', refund: '1299.00', actual_loss: '85.50', note: '买家以成色不符要求退货', occurred_at: 1700000700 },
    }));
    expect(postMock).toHaveBeenCalledTimes(1);
    await expect(addResaleReturn(3, { ...returnDraft, kind: '' })).rejects.toThrow('请先选择退货类型');
    await expect(addResaleReturn(3, { ...returnDraft, responsibility: '' })).rejects.toThrow('请先选择责任方');
    expect(postMock).toHaveBeenCalledTimes(1);
  });

  test('毛利看板读取不携带任何参数并返回归一后的看板模型', /* 当前回调验证看板只读本地数据且不夹带筛选条件。 */ async () => {
    getMock.mockResolvedValue({ data: profitSummaryTransport });
    expect(await summarizeResaleProfits()).toEqual(toProfitSummary(profitSummaryTransport));
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/profits/summary', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(getMock.mock.calls[0][1]).not.toHaveProperty('params');
    expect(Object.keys(getMock.mock.calls[0][1])).toEqual(['signal']);
  });

  test('压货提醒列表不携带任何参数并在非数组响应时归一为空列表', /* 当前回调验证没有成本参数时服务端空列表不会被渲染成错误。 */ async () => {
    getMock.mockResolvedValue({ data: [pressureTransport] });
    expect(await listResalePressures()).toEqual([toPressure(pressureTransport)]);
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/pressures', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(getMock.mock.calls[0][1]).not.toHaveProperty('params');
    expect(Object.keys(getMock.mock.calls[0][1])).toEqual(['signal']);
    getMock.mockResolvedValue({ data: null });
    expect(await listResalePressures()).toEqual([]);
  });

  test('候选订单读取与成交登记的失败原样传播', /* 当前回调验证未上架与金额不可解析等服务端拒绝不会被适配层吞掉。 */ async () => {
    // notListedFailure 是采购单尚未上架时服务端返回的统一错误实例。
    const notListedFailure = new ApiError(400, { code: 'purchase_not_listed', message: '采购单尚未上架' });
    getMock.mockRejectedValue(notListedFailure);
    await expect(listResaleSaleCandidates(3)).rejects.toBe(notListedFailure);
    await expect(listResaleSaleCandidates(3)).rejects.toMatchObject({ status: 400, code: 'purchase_not_listed' });
    postMock.mockRejectedValue(new ApiError(400, { code: 'invalid_amount', message: '订单金额无法解析' }));
    await expect(registerResaleSale(3, saleDraft)).rejects.toBeInstanceOf(ApiError);
    await expect(registerResaleSale(3, saleDraft)).rejects.toThrow('订单金额无法解析');
  });

  test('退货读取与退货登记的失败原样传播', /* 当前回调验证采购单不存在与销售单归属不符不会被静默当成成功。 */ async () => {
    getMock.mockRejectedValue(new ApiError(404, { code: 'not_found', message: '采购单不存在' }));
    await expect(listResaleReturns(3)).rejects.toBeInstanceOf(ApiError);
    await expect(listResaleReturns(3)).rejects.toThrow('采购单不存在');
    postMock.mockRejectedValue(new ApiError(400, { code: 'sale_not_owned', message: '销售单不属于该采购单' }));
    await expect(addResaleReturn(3, returnDraft)).rejects.toThrow('销售单不属于该采购单');
  });

  test('销售单列表、毛利看板与压货提醒的服务端故障原样传播', /* 当前回调验证服务端故障不会被误当成空台账而静默放行。 */ async () => {
    // serverFailure 是三个只读端点共用的服务端故障实例。
    const serverFailure = new ApiError(500, { code: 'internal', message: '查询转卖台账失败' });
    getMock.mockRejectedValue(serverFailure);
    await expect(listResaleSales()).rejects.toBe(serverFailure);
    await expect(summarizeResaleProfits()).rejects.toBe(serverFailure);
    await expect(listResalePressures()).rejects.toBe(serverFailure);
  });

  test('改价响应与审计事件转换为 UI 模型并保留服务端金额字符串', /* 当前回调验证金额不换算且审计状态与平台联系标记原样透出。 */ () => {
    expect(toRepriceResult(repriceResponseTransport)).toEqual({
      draftId: 23, beforePrice: '169.00', appliedPrice: '152.10', floorPrice: '110.00', skipped: false, reason: '改价已生效',
    });
    expect(toRepriceResult({ ...repriceResponseTransport, applied_price: '0.00', skipped: true, reason: '距上次改价不足 120 秒' })).toMatchObject({
      appliedPrice: '0.00', skipped: true, reason: '距上次改价不足 120 秒',
    });
    expect(toRepriceEvent(repriceEventTransport)).toEqual({
      id: 51, purchaseId: 3, draftId: 23, cookieId: 'cookie-1', itemId: 'item-9001',
      beforePrice: '169.00', afterPrice: '152.10', floorPrice: '110.00',
      status: 'applied', platformContacted: true, source: 'manual', reason: '改价已生效', createdAt: 1700000900,
    });
    expect(toRepriceEvent({ ...repriceEventTransport, status: 'uncertain', platform_contacted: true, reason: '平台未明确返回生效价格' })).toMatchObject({
      status: 'uncertain', platformContacted: true,
    });
  });

  test('改价请求按草稿主键提交目标价与二次确认标记', /* 当前回调验证确认标记不会被适配层默认为 true，且不携带任何查询参数。 */ async () => {
    expect(await repriceResaleDraft(23, '152.10', true)).toEqual(toRepriceResult(repriceResponseTransport));
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/drafts/{draft_id}/reprice', expect.objectContaining({
      params: { path: { draft_id: 23 } },
      body: { price: '152.10', confirm: true },
    }));
    // repriceArgs 是本次调用实际传给契约客户端的参数，用于证明没有 query 键。
    const repriceArgs = postMock.mock.calls[0][1];
    expect(Object.keys(repriceArgs.params)).toEqual(['path']);
    await repriceResaleDraft(23, '152.10', false);
    expect(postMock.mock.calls[1][1].body).toEqual({ price: '152.10', confirm: false });
  });

  test('改价审计列表按条数下推查询参数并在非数组响应时归一为空列表', /* 当前回调验证条数上限下推到服务端而不是本地截断。 */ async () => {
    expect(await listResaleRepriceEvents(50)).toEqual([toRepriceEvent(repriceEventTransport)]);
    expect(getMock).toHaveBeenCalledWith('/api/v1/resale/reprice-events', expect.objectContaining({ params: { query: { limit: 50 } } }));
    expect(getMock.mock.calls[0][1]).not.toHaveProperty('body');
    getMock.mockResolvedValue({ data: null });
    expect(await listResaleRepriceEvents(50)).toEqual([]);
  });

  test('改价与审计读取的服务端拒绝原样传播', /* 当前回调验证底价跌破、频率闸门与结果不确定不会被适配层吞成成功。 */ async () => {
    // floorBreachFailure 是目标价跌破冻结底价时服务端返回的统一错误实例。
    const floorBreachFailure = new ApiError(409, { code: 'reprice_floor_breach', message: '目标价低于冻结底价' });
    postMock.mockRejectedValue(floorBreachFailure);
    await expect(repriceResaleDraft(23, '90.00', true)).rejects.toBe(floorBreachFailure);
    await expect(repriceResaleDraft(23, '90.00', true)).rejects.toMatchObject({ status: 409, code: 'reprice_floor_breach' });
    // unconfirmedFailure 是未二次确认时服务端返回的统一错误实例。
    const unconfirmedFailure = new ApiError(400, { code: 'validation_error', message: '改价必须二次确认' });
    postMock.mockRejectedValue(unconfirmedFailure);
    await expect(repriceResaleDraft(23, '152.10', false)).rejects.toBe(unconfirmedFailure);
    // invalidLimitFailure 是条数参数非法时服务端返回的统一错误实例。
    const invalidLimitFailure = new ApiError(400, { code: 'validation_error', message: '条数参数无效' });
    getMock.mockRejectedValue(invalidLimitFailure);
    await expect(listResaleRepriceEvents(0)).rejects.toBe(invalidLimitFailure);
  });

  test('在售商品行转换为 UI 模型且不携带凭证与 AI 覆盖标记', /* 当前回调验证接入选择只拿到展示与提交所需字段。 */ () => {
    expect(toListedItem(listedItemTransport)).toEqual({
      id: 41, cookieId: 'cookie-1', itemId: 'item-9001', title: '保温杯', category: '家居日用',
      price: '59.00', image: 'https://example.invalid/a.png', isMultiSpec: false, multiQuantityDelivery: false,
    });
  });

  test('在售商品读取按账号下推查询参数并在非数组响应时归一为空列表', /* 当前回调验证接口本身不提供状态筛选，页面不得自造筛选参数。 */ async () => {
    getMock.mockResolvedValue({ data: [listedItemTransport] });
    expect(await listResaleListedItems('cookie-1')).toEqual([toListedItem(listedItemTransport)]);
    expect(getMock).toHaveBeenCalledWith('/api/v1/items', expect.objectContaining({ params: { query: { cookie_id: 'cookie-1' } } }));
    await listResaleListedItems(undefined);
    // omittedArgs 是省略账号时实际传给契约客户端的参数；cookie_id 键必须存在但值为 undefined，由服务端按全部账号处理。
    const omittedArgs = getMock.mock.calls[1][1];
    expect(Object.keys(omittedArgs.params)).toEqual(['query']);
    expect(omittedArgs.params.query).toEqual({ cookie_id: undefined });
    getMock.mockResolvedValue({ data: null });
    expect(await listResaleListedItems('cookie-1')).toEqual([]);
  });

  test('接入请求逐字提交发货确认标记并在底价留空时省略该键', /* 当前回调验证适配层绝不代为置真确认标记，且留空不得被改写成 0.00。 */ async () => {
    postMock.mockResolvedValue({ data: listedItemAdoptionResponseTransport });
    await adoptResaleListedItem(listedItemAdoptionDraft);
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/listed-items/adoptions', expect.objectContaining({ body: expect.objectContaining({ confirm_physical_shipment: true }) }));
    // adoptionBody 是本次调用实际提交的请求体；底价键必须完全不存在，而不是空串或 0.00。
    const adoptionBody = postMock.mock.calls[0][1].body;
    expect(adoptionBody).not.toHaveProperty('floor_price');
    expect(adoptionBody).toMatchObject({ cookie_id: 'cookie-1', item_id: 'item-9001', title: '', category: '', bought_at: 0 });

    await adoptResaleListedItem({ ...listedItemAdoptionDraft, floorPrice: '15.00', confirmPhysicalShipment: false });
    // secondBody 是显式给出底价并关闭发货确认标记时实际提交的请求体；底价必须逐字提交，确认标记不得被适配层改回 true。
    const secondBody = postMock.mock.calls[1][1].body;
    expect(secondBody).toMatchObject({ floor_price: '15.00', confirm_physical_shipment: false });
  });

  test('接入响应逐条保留全部 notices 与三个能力标记', /* 当前回调验证适配层不得因为看起来都是成功而过滤或合并声明。 */ () => {
    // model 是正常响应经适配层转换后的界面模型；notices 与三个能力标记必须逐条保留。
    const model = toListedItemAdoptionResult(listedItemAdoptionResponseTransport);
    expect(model.notices).toEqual(['商品下架后采购单不会自动变更状态，请在台账手动置为已放弃。', '接入不发起任何平台请求。']);
    expect(model).toMatchObject({ knowledgeSyncAvailable: false, saleRegistrationAvailable: true, shipmentGateChanged: true });
    expect(model.purchase).toEqual(toPurchase(listedItemAdoptionResponseTransport.purchase));
    // degradedNotices 是 notices 不是数组时的归一结果；此时不得让页面遍历失败。
    const degradedNotices = toListedItemAdoptionResult({ ...listedItemAdoptionResponseTransport, notices: undefined as unknown as string[] });
    expect(degradedNotices.notices).toEqual([]);
  });

  test('老商品改价按采购单主键提交目标价与二次确认标记', /* 当前回调验证确认标记不会被适配层默认为 true，且路径参数不带任何 query。 */ async () => {
    postMock.mockResolvedValue({ data: listedItemRepriceResponseTransport });
    expect(await repriceResaleListedItem(3, '152.10', true)).toEqual(toListedItemRepriceResult(listedItemRepriceResponseTransport));
    expect(postMock).toHaveBeenCalledWith('/api/v1/resale/purchases/{purchase_id}/reprice', expect.objectContaining({
      params: { path: { purchase_id: 3 } },
      body: { price: '152.10', confirm: true },
    }));
    // repriceArgs 是本次调用实际传给契约客户端的参数，用于证明没有 query 键。
    const repriceArgs = postMock.mock.calls[0][1];
    expect(Object.keys(repriceArgs.params)).toEqual(['path']);
    await repriceResaleListedItem(3, '152.10', false);
    expect(postMock.mock.calls[1][1].body).toEqual({ price: '152.10', confirm: false });
  });

  test('老商品改价响应保留服务端金额字符串与零请求标记', /* 当前回调验证金额不换算，且未生效与被拦下两种结论都不会被适配层抹平。 */ () => {
    expect(toListedItemRepriceResult(listedItemRepriceResponseTransport)).toEqual({
      purchaseId: 3, beforePrice: '169.00', appliedPrice: '152.10', floorPrice: '110.00', skipped: false, reason: '改价已生效',
    });
    expect(toListedItemRepriceResult({ ...listedItemRepriceResponseTransport, applied_price: '0.00', skipped: true, reason: '距上次改价不足 120 秒' })).toMatchObject({
      appliedPrice: '0.00', skipped: true, reason: '距上次改价不足 120 秒',
    });
  });

  test('接入与老商品改价的服务端拒绝原样传播', /* 当前回调验证未确认发货门禁、已接入、频率受限与熔断都不会被适配层吞成成功。 */ async () => {
    // unconfirmedShipmentFailure 是未勾选发货确认时服务端返回的统一错误实例。
    const unconfirmedShipmentFailure = new ApiError(409, { code: 'shipment_confirmation_required', message: '必须确认接入后的发货单号门禁' });
    postMock.mockRejectedValue(unconfirmedShipmentFailure);
    await expect(adoptResaleListedItem({ ...listedItemAdoptionDraft, confirmPhysicalShipment: false })).rejects.toBe(unconfirmedShipmentFailure);
    await expect(adoptResaleListedItem(listedItemAdoptionDraft)).rejects.toMatchObject({ status: 409, code: 'shipment_confirmation_required' });
    // rateLimitedFailure 是改价频率受限时服务端返回的统一错误实例。
    const rateLimitedFailure = new ApiError(429, { code: 'reprice_rate_limited', message: '改价频率受限' });
    postMock.mockRejectedValue(rateLimitedFailure);
    await expect(repriceResaleListedItem(3, '152.10', true)).rejects.toMatchObject({ status: 429, code: 'reprice_rate_limited' });
    // circuitOpenFailure 是改价被熔断或结果不确定时服务端返回的统一错误实例。
    const circuitOpenFailure = new ApiError(409, { code: 'reprice_circuit_open', message: '改价被熔断拦下' });
    postMock.mockRejectedValue(circuitOpenFailure);
    await expect(repriceResaleListedItem(3, '152.10', true)).rejects.toBe(circuitOpenFailure);
    // invalidFloorFailure 是人工底价非正时服务端返回的统一错误实例。
    const invalidFloorFailure = new ApiError(400, { code: 'validation_error', message: '底价必须为正' });
    postMock.mockRejectedValue(invalidFloorFailure);
    await expect(adoptResaleListedItem({ ...listedItemAdoptionDraft, floorPrice: '0.00' })).rejects.toBe(invalidFloorFailure);
  });
});
