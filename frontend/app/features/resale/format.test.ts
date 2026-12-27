import { describe, expect, test } from 'vitest';
import {
  draftToEditDraft,
  formatAskPrice,
  formatBasisPoints,
  formatConfidence,
  formatCostKeywordList,
  formatDraftLocation,
  formatDraftOriginalPrice,
  formatDraftPostage,
  formatDraftStatus,
  formatExpectedYuan,
  formatImageCount,
  formatInspectionResult,
  formatMarketPrice,
  formatMarketShipping,
  formatMarketStats,
  formatOptionalNote,
  formatOptionalYuan,
  formatOrderQuantity,
  formatOrderRawTime,
  formatOrderStatus,
  formatParsedFreeShipping,
  formatPressureAdviceText,
  formatPressureDays,
  formatPressureSuggestedPrice,
  formatProfitPerDay,
  formatProfitTruncation,
  formatRepricePlatformContact,
  formatRepriceStatus,
  formatResaleFloorCents,
  formatReturnKind,
  formatReturnResponsibility,
  formatReturnSaleTarget,
  formatSaleAmount,
  formatSaleReturned,
  formatScreeningLayerLabel,
  formatScreeningValue,
  formatSignedYuan,
  formatUnixSeconds,
  formatUnboxed,
  formatYuan,
  fromDateTimeLocal,
  parseCostKeywordList,
  parseResaleFloorYuanCents,
  purchaseToDraft,
  resaleFloorInputValue,
  saleCandidateBlockReason,
  settingsToDraft,
  toDateTimeLocal,
} from './format';
import type {
  ResaleCostSettings,
  ResaleDraft,
  ResaleMarketSample,
  ResaleMarketStats,
  ResalePressureAdvice,
  ResalePurchase,
  ResaleReturnKind,
  ResaleReturnResponsibility,
  ResaleSaleCandidate,
} from './types';

// purchase 是草稿转换测试使用的完整采购单 UI 模型；candidateId 为 0 表示手工建立或迁移前的历史行。
const purchase: ResalePurchase = {
  id: 1, candidateId: 0, sourceItemId: 'src-1', sourceUrl: 'https://example.invalid/item', title: 'iPad Pro', category: '平板电脑',
  conditionNote: '屏幕无划痕', accessories: '原装充电器', buyPrice: '100.00', buyShipping: '10.00',
  sellShipping: '0.00', targetProfit: '0.00', expectedPrice: '0.00', floorPrice: '144.33',
  status: 'listed', listedCookieId: 'cookie-1', listedItemId: 'item-1', boughtAt: 0, listedAt: 0, createdAt: 1, updatedAt: 2,
};

describe('转卖台账展示格式化', /* 当前测试组验证金额、费率与时间的纯展示换算不引入业务重算。 */ () => {
  test('金额展示保留服务端字符串并补齐空值', /* 当前回调验证空串不会被渲染成裸货币符号。 */ () => {
    expect(formatYuan('144.33')).toBe('¥144.33');
    expect(formatYuan(' 12.00 ')).toBe('¥12.00');
    expect(formatYuan('')).toBe('¥0.00');
  });

  test('万分比转换为百分比文本', /* 当前回调验证费率展示换算。 */ () => {
    expect(formatBasisPoints(0)).toBe('0.00%');
    expect(formatBasisPoints(100)).toBe('1.00%');
    expect(formatBasisPoints(125)).toBe('1.25%');
  });

  test('可沿用默认的金额与未校准售价使用语义标签', /* 当前回调验证 0.00 与空串不会被误读为真实定价。 */ () => {
    expect(formatOptionalYuan('0.00')).toBe('沿用默认');
    expect(formatOptionalYuan('')).toBe('沿用默认');
    expect(formatOptionalYuan('12.00')).toBe('¥12.00');
    expect(formatExpectedYuan('0.00')).toBe('未校准');
    expect(formatExpectedYuan('')).toBe('未校准');
    expect(formatExpectedYuan('199.00')).toBe('¥199.00');
  });

  test('Unix 秒与 datetime-local 输入互转', /* 当前回调验证买入时间往返一致且非法值归零。 */ () => {
    // seconds 是本地时间 2026-01-02T03:04 对应的 Unix 秒。
    const seconds = Math.floor(new Date(2026, 0, 2, 3, 4).getTime() / 1000);
    expect(toDateTimeLocal(seconds)).toBe('2026-01-02T03:04');
    expect(fromDateTimeLocal('2026-01-02T03:04')).toBe(seconds);
    expect(toDateTimeLocal(0)).toBe('');
    expect(toDateTimeLocal(-1)).toBe('');
    expect(toDateTimeLocal(Number.NaN)).toBe('');
    expect(fromDateTimeLocal('')).toBe(0);
    expect(fromDateTimeLocal('   ')).toBe(0);
    expect(fromDateTimeLocal('not-a-date')).toBe(0);
  });

  test('采购单转草稿保留服务端原值', /* 当前回调验证草稿往返不丢字段且不改动金额。 */ () => {
    expect(purchaseToDraft(purchase)).toEqual({
      sourceItemId: 'src-1', sourceUrl: 'https://example.invalid/item', title: 'iPad Pro', category: '平板电脑',
      conditionNote: '屏幕无划痕', accessories: '原装充电器', buyPrice: '100.00', buyShipping: '10.00',
      sellShipping: '0.00', targetProfit: '0.00', expectedPrice: '0.00', status: 'listed',
      listedCookieId: 'cookie-1', listedItemId: 'item-1', boughtAt: 0,
    });
  });

  test('成本参数转草稿在未读取时回落零值', /* 当前回调验证空表单不会展示未定义字段。 */ () => {
    expect(settingsToDraft(null)).toEqual({
      platformFeeBps: 0, returnLossBps: 0, defaultSellShipping: '0.00', defaultTargetProfit: '0.00', pressureDays: 0,
      allowedCategories: [], bannedBrandKeywords: [], requireQualified: [], virtualKeywords: [], maxBuyPrice: '', minProfit: '',
    });
    // settings 是已保存过的成本参数；四张表非空且金额上限已设置，用来验证草稿完整透传。
    const settings: ResaleCostSettings = {
      platformFeeBps: 100, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00', pressureDays: 7,
      allowedCategories: ['平板电脑'], bannedBrandKeywords: ['苹果'], requireQualified: ['医疗器械'], virtualKeywords: ['充值卡'],
      maxBuyPrice: '500.00', minProfit: '20.00', updatedAt: 9,
    };
    expect(settingsToDraft(settings)).toEqual({
      platformFeeBps: 100, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00', pressureDays: 7,
      allowedCategories: ['平板电脑'], bannedBrandKeywords: ['苹果'], requireQualified: ['医疗器械'], virtualKeywords: ['充值卡'],
      maxBuyPrice: '500.00', minProfit: '20.00',
    });
  });

  test('成本参数转草稿复制关键词表且把不限制金额归一回空串', /* 当前回调验证草稿编辑不会污染服务端快照，且 0.00 不会变成无法再清空的输入值。 */ () => {
    // unlimited 是服务端把「不限制」持久化为 0 分后回传的成本参数。
    const unlimited: ResaleCostSettings = {
      platformFeeBps: 0, returnLossBps: 0, defaultSellShipping: '0.00', defaultTargetProfit: '0.00', pressureDays: 0,
      allowedCategories: ['手机'], bannedBrandKeywords: [], requireQualified: [], virtualKeywords: [],
      maxBuyPrice: '0.00', minProfit: '0.00', updatedAt: 1,
    };
    // draftFromSettings 是转换出的草稿，后续断言其关键词表是独立副本。
    const draftFromSettings = settingsToDraft(unlimited);
    expect(draftFromSettings.maxBuyPrice).toBe('');
    expect(draftFromSettings.minProfit).toBe('');
    expect(draftFromSettings.allowedCategories).toEqual(['手机']);
    expect(draftFromSettings.allowedCategories).not.toBe(unlimited.allowedCategories);
    expect(draftFromSettings.bannedBrandKeywords).not.toBe(unlimited.bannedBrandKeywords);
    expect(draftFromSettings.requireQualified).not.toBe(unlimited.requireQualified);
    expect(draftFromSettings.virtualKeywords).not.toBe(unlimited.virtualKeywords);
  });
});

// sample 是行情展示格式化测试使用的样本模型，默认有价且不包邮。
const sample: ResaleMarketSample = {
  id: 1, keyword: 'iPad Pro', category: '平板电脑', itemId: 'item-1', title: 'iPad Pro 11', price: '199.00',
  shipping: '12.00', freeShipping: false, wantCount: 3, soldCount: 1, conditionText: '几乎全新',
  sellerId: 'seller-1', detailUrl: 'https://example.invalid/item/1', imageUrl: '', sampledAt: 1, createdAt: 2,
};

// stats 是有样本时行情统计展示使用的服务端模型。
const stats: ResaleMarketStats = {
  sampleCount: 30, medianPrice: '199.00', p25Price: '150.00', p75Price: '250.00',
  minPrice: '100.00', maxPrice: '399.00', freeShippingRateBps: 6500,
};

describe('行情与候选展示格式化', /* 当前测试组验证零值与未知值不会被渲染成真实定价或真实结论。 */ () => {
  test('平台未给价展示为未给价而不是免费', /* 当前回调验证 0.00 不会被误读为免费。 */ () => {
    expect(formatMarketPrice('199.00')).toBe('¥199.00');
    expect(formatMarketPrice('0.00')).toBe('平台未给价');
    expect(formatMarketPrice('')).toBe('平台未给价');
  });

  test('运费展示以包邮标记为准而不是以运费金额为准', /* 当前回调验证运费 0 不被当成包邮。 */ () => {
    expect(formatMarketShipping(sample)).toBe('¥12.00');
    expect(formatMarketShipping({ ...sample, freeShipping: true, shipping: '0.00' })).toBe('包邮');
    expect(formatMarketShipping({ ...sample, freeShipping: false, shipping: '0.00' })).toBe('运费未知');
    expect(formatMarketShipping({ ...sample, freeShipping: false, shipping: '' })).toBe('运费未知');
  });

  test('有样本时统计展示具体金额与包邮占比', /* 当前回调验证正常行情的展示换算。 */ () => {
    expect(formatMarketStats(stats)).toEqual({
      sampleCountText: '30 条样本', medianText: '¥199.00', rangeText: '¥100.00 ~ ¥399.00',
      quartilesText: '¥150.00 ~ ¥250.00', freeShippingText: '65.00%',
    });
  });

  test('零样本统计一律展示暂无行情', /* 当前回调验证零值统计不会被当成可用的定价参照。 */ () => {
    // emptyStats 是没有任何样本时的零值统计。
    const emptyStats: ResaleMarketStats = { sampleCount: 0, medianPrice: '0.00', p25Price: '0.00', p75Price: '0.00', minPrice: '0.00', maxPrice: '0.00', freeShippingRateBps: 0 };
    expect(formatMarketStats(emptyStats)).toEqual({
      sampleCountText: '暂无行情', medianText: '暂无行情', rangeText: '暂无行情', quartilesText: '暂无行情', freeShippingText: '暂无行情',
    });
  });

  test('候选要价与包邮结论的未知值不会被渲染成确定结论', /* 当前回调验证无法识别时给出人工核对提示。 */ () => {
    expect(formatAskPrice('120.00')).toBe('¥120.00');
    expect(formatAskPrice('0.00')).toBe('未能识别');
    expect(formatAskPrice('')).toBe('未能识别');
    expect(formatParsedFreeShipping(true)).toBe('卖家标注包邮');
    expect(formatParsedFreeShipping(false)).toBe('未标注包邮（需人工核对）');
  });

  test('置信映射转换为可读标签且未知键回落到原始标识', /* 当前回调验证标签缺失时不会渲染出空白。 */ () => {
    expect(formatConfidence({ brand: 'high', askPriceYuan: 'medium', unknownField: 'low', model: 'unexpected' })).toEqual([
      '品牌：高', '要价：中', 'unknownField：低', '型号：unexpected',
    ]);
    expect(formatConfidence({})).toEqual([]);
  });

  test('筛选层名与单层金额展示保留未知层与负值语义', /* 当前回调验证未知层不空白且负值带符号。 */ () => {
    expect(formatScreeningLayerLabel('hard_filter')).toBe('硬过滤');
    expect(formatScreeningLayerLabel('liquidity')).toBe('流动性');
    expect(formatScreeningLayerLabel('future_layer')).toBe('future_layer');
    expect(formatScreeningValue('120.00')).toBe('¥120.00');
    expect(formatScreeningValue('0.00')).toBe('¥0.00');
    expect(formatScreeningValue('')).toBe('未产出');
    expect(formatScreeningValue('-12.50')).toBe('-¥12.50');
    expect(formatSignedYuan('30.00')).toBe('¥30.00');
    expect(formatSignedYuan('-12.50')).toBe('-¥12.50');
    expect(formatSignedYuan('')).toBe('未产出');
  });

  test('流动性未知时不展示零天与零元日均', /* 当前回调验证未知流动性不会被当成零压货成本。 */ () => {
    expect(formatPressureDays(7)).toBe('7 天');
    expect(formatPressureDays(0)).toBe('流动性未知');
    expect(formatProfitPerDay('3.50', 7)).toBe('¥3.50/天');
    expect(formatProfitPerDay('0.00', 0)).toBe('无法估算');
  });

  test('未录入的回收底价展示为未录入而不是零元', /* 当前回调验证库里 0 分不会被读成零元底价。 */ () => {
    expect(formatResaleFloorCents(0)).toBe('未录入回收底价');
    expect(formatResaleFloorCents(-1)).toBe('未录入回收底价');
    expect(formatResaleFloorCents(1.5)).toBe('未录入回收底价');
    expect(formatResaleFloorCents(Number.NaN)).toBe('未录入回收底价');
    expect(resaleFloorInputValue(0)).toBe('');
    expect(resaleFloorInputValue(-1)).toBe('');
  });

  test('已录入的回收底价用整数运算换算且不出现浮点尾数', /* 当前回调验证分到元的展示不引入舍入误差。 */ () => {
    expect(formatResaleFloorCents(88000)).toBe('¥880.00');
    expect(formatResaleFloorCents(1)).toBe('¥0.01');
    expect(formatResaleFloorCents(1999)).toBe('¥19.99');
    expect(formatResaleFloorCents(100000)).toBe('¥1000.00');
    expect(resaleFloorInputValue(88000)).toBe('880.00');
    expect(resaleFloorInputValue(1)).toBe('0.01');
  });

  test('回收底价录入解析与服务端口径一致且拒绝负值', /* 当前回调验证非法输入在发起请求前被拦住。 */ () => {
    expect(parseResaleFloorYuanCents('')).toBe(0);
    expect(parseResaleFloorYuanCents('   ')).toBe(0);
    expect(parseResaleFloorYuanCents('880')).toBe(88000);
    expect(parseResaleFloorYuanCents(' 880.5 ')).toBe(88050);
    expect(parseResaleFloorYuanCents('¥880.05')).toBe(88005);
    expect(parseResaleFloorYuanCents('￥0.01')).toBe(1);
    expect(parseResaleFloorYuanCents('-12.34')).toBeNull();
    expect(parseResaleFloorYuanCents('+12.34')).toBeNull();
    expect(parseResaleFloorYuanCents('.5')).toBeNull();
    expect(parseResaleFloorYuanCents('12.345')).toBeNull();
    expect(parseResaleFloorYuanCents('12.3.4')).toBeNull();
    expect(parseResaleFloorYuanCents('abc')).toBeNull();
    expect(parseResaleFloorYuanCents('99999999999999999999')).toBeNull();
  });
});

describe('成本参数关键词表的文本解析与回填', /* 当前测试组验证分隔符、去空项、保序去重与往返。 */ () => {
  test('空白输入解析为空数组', /* 当前回调验证留空等价于不限制。 */ () => {
    expect(parseCostKeywordList('')).toEqual([]);
    expect(parseCostKeywordList('   \n  \n ')).toEqual([]);
  });

  test('换行与中英文逗号都是分隔符', /* 当前回调验证用户不必关心统一使用哪种分隔符。 */ () => {
    expect(parseCostKeywordList('平板电脑\n手机,耳机，相机')).toEqual(['平板电脑', '手机', '耳机', '相机']);
  });

  test('空项剔除且保序去重', /* 当前回调验证重复关键词不会让同一条规则被重复命中。 */ () => {
    expect(parseCostKeywordList('苹果,,苹果\n 华为 \n苹果')).toEqual(['苹果', '华为']);
  });

  test('关键词两端空白被去除但内部空格保留', /* 当前回调验证品牌词内部的空格不会被拆开。 */ () => {
    expect(parseCostKeywordList('  iPad Pro  \n Kindle Paperwhite ')).toEqual(['iPad Pro', 'Kindle Paperwhite']);
  });

  test('数组还原为逐行文本后解析回相同数组', /* 当前回调验证服务端值回填再提交不会丢失或改写关键词。 */ () => {
    // keywords 是服务端返回的关键词数组，含内部空格与多个条目。
    const keywords = ['平板电脑', 'iPad Pro', 'Kindle Paperwhite'];
    expect(parseCostKeywordList(formatCostKeywordList(keywords))).toEqual(keywords);
  });

  test('空数组还原为空串', /* 当前回调验证不限制的表不会渲染出多余分隔符。 */ () => {
    expect(formatCostKeywordList([])).toBe('');
  });
});

// draft 是草稿展示与编辑转换测试使用的完整服务端模型，发货地已选择；writeDegradedReason 为空串表示文案由 AI 生成。
const draft: ResaleDraft = {
  id: 21, purchaseId: 3, listedCookieId: 'cookie-1', title: '二手显示器', description: '成色良好', price: '169.00',
  originalPrice: '199.00', quantity: 1, postageMode: 'fixed', postage: '12.00',
  location: { area: '滨江区', city: '杭州市', divisionId: '330108', longitude: 120.2, latitude: 30.2, poiId: 'poi-1', poiName: '某小区', province: '浙江省' },
  catId: '5001', catName: '数码', channelCatId: '6001', tbCatId: '7001', imageIds: [7, 9], status: 'draft',
  publishedItemId: '', publishedItemUrl: '', writeDegradedReason: '', createdAt: 1700000200, updatedAt: 1700000300,
  delistedAtUnix: 0,
};

describe('验货与上架草稿展示格式化', /* 当前测试组验证门禁相关状态与发货地缺失不会被渲染成可发布的样子。 */ () => {
  test('验货结论与拆封事实使用固定中文标签且未知结论不空白', /* 当前回调验证服务端扩展取值不会渲染出空白。 */ () => {
    expect(formatInspectionResult('pass')).toBe('通过');
    expect(formatInspectionResult('fail')).toBe('不通过');
    expect(formatInspectionResult('unknown')).toBe('unknown');
    expect(formatUnboxed(true)).toBe('已拆封');
    expect(formatUnboxed(false)).toBe('原封未拆');
  });

  test('草稿状态标签区分已上架、已下架与结果不确定', /* 当前回调验证不确定状态不会被渲染成普通文字，已下架也不会被渲染成已上架。 */ () => {
    expect(formatDraftStatus('draft')).toBe('草稿');
    expect(formatDraftStatus('published')).toBe('已上架');
    expect(formatDraftStatus('delisted')).toBe('已下架');
    expect(formatDraftStatus('uncertain')).toBe('结果不确定');
    expect(formatDraftStatus('future')).toBe('future');
  });

  test('包邮模式不再展示金额而固定邮费展示金额', /* 当前回调验证包邮不会被误读为仍有运费。 */ () => {
    expect(formatDraftPostage('free', '0.00')).toBe('包邮');
    expect(formatDraftPostage('fixed', '12.00')).toBe('固定邮费 ¥12.00');
  });

  test('不展示原价的零值与空串不会被渲染成免费', /* 当前回调验证 0.00 原价不会被误读为免费。 */ () => {
    expect(formatDraftOriginalPrice('199.00')).toBe('¥199.00');
    expect(formatDraftOriginalPrice('0.00')).toBe('不展示原价');
    expect(formatDraftOriginalPrice('')).toBe('不展示原价');
  });

  test('未选择发货地时给出可操作提示而不是空白', /* 当前回调验证 null 不会被渲染成全空发货地。 */ () => {
    expect(formatDraftLocation(draft.location)).toBe('浙江省 杭州市 滨江区 某小区');
    expect(formatDraftLocation(null)).toBe('尚未选择发货地');
    expect(formatDraftLocation({ ...draft.location!, area: '', city: '', poiName: '' })).toBe('浙江省');
    expect(formatDraftLocation({ ...draft.location!, province: '', city: '', area: '', poiName: '' })).toBe('发货地信息不完整');
  });

  test('实拍图张数为零时明确提示发布前还缺实拍图', /* 当前回调验证零张不会被渲染成可发布状态。 */ () => {
    expect(formatImageCount(2)).toBe('2 张实拍图');
    expect(formatImageCount(0)).toBe('尚无实拍图');
  });

  test('Unix 秒展示为本地时间且零值与非法值不渲染成 1970 年', /* 当前回调验证未填写时间不会被误读为真实时间。 */ () => {
    // seconds 是本地时间 2026-01-02T03:04 对应的 Unix 秒。
    const seconds = Math.floor(new Date(2026, 0, 2, 3, 4).getTime() / 1000);
    expect(formatUnixSeconds(seconds)).toBe('2026-01-02 03:04');
    expect(formatUnixSeconds(0)).toBe('未填写');
    expect(formatUnixSeconds(Number.NaN)).toBe('未填写');
  });

  test('空白备注回落到调用方给定的兜底文案', /* 当前回调验证空白备注不会渲染成空行。 */ () => {
    expect(formatOptionalNote('边框轻微磕痕', '无')).toBe('边框轻微磕痕');
    expect(formatOptionalNote('   ', '无')).toBe('无');
    expect(formatOptionalNote('', '未发现瑕疵')).toBe('未发现瑕疵');
  });

  test('草稿转编辑草稿保留发货地与金额且不引入状态与发布结果', /* 当前回调验证编辑草稿不携带服务端事实字段。 */ () => {
    expect(draftToEditDraft(draft)).toEqual({
      listedCookieId: 'cookie-1', title: '二手显示器', description: '成色良好', price: '169.00', originalPrice: '199.00',
      quantity: 1, postageMode: 'fixed', postage: '12.00', location: draft.location,
      catId: '5001', catName: '数码', channelCatId: '6001', tbCatId: '7001', imageIds: [7, 9],
    });
    // editDraft 是转换后的编辑草稿，用于证明它不持有状态与发布结果字段。
    const editDraft = draftToEditDraft(draft);
    expect(editDraft).not.toHaveProperty('status');
    expect(editDraft).not.toHaveProperty('publishedItemId');
    expect(draftToEditDraft({ ...draft, location: null }).location).toBeNull();
  });
});

// candidate 是成交登记展示测试使用的候选模型：金额可解析且尚未登记成交。
const candidate: ResaleSaleCandidate = {
  orderId: 'order-1', cookieId: 'cookie-1', itemId: 'item-1', amount: '¥199.00', amountPrice: '199.00',
  amountValid: true, quantity: '2', orderStatus: 'pending_ship', buyerId: 'buyer-1',
  createdAt: '2026-01-02 03:04:05', paidAt: '2026-01-02 03:05:06', alreadyRegistered: false,
};

// advice 是压货提醒展示测试使用的降价建议：预期售价已校准，建议价仍高于冻结底价。
const advice: ResalePressureAdvice = {
  pressureDays: 30, thresholdDays: 7, overDays: 23, expectedPrice: '199.00', floorPrice: '144.33',
  suggestedPrice: '169.00', actualDrop: '30.00', reason: '已超出压货阈值，建议下调售价加快周转',
};

// returnKinds 是全部已知退货类型；卖出退货必须指向销售单，买入退款不得指定销售单。
const returnKinds: readonly ResaleReturnKind[] = ['sell_return', 'buy_refund'];

// responsibilities 是全部已知责任方；只用于售后归因，不参与任何金额重算。
const responsibilities: readonly ResaleReturnResponsibility[] = ['seller', 'buyer', 'carrier', 'platform'];

describe('成交登记展示格式化', /* 当前测试组验证候选金额与登记拦截原因不会被渲染成零元或空白。 */ () => {
  test('归一订单状态转换为中文标签且未知取值回落原值', /* 当前回调验证服务端新增状态不会渲染出空白标签。 */ () => {
    expect(formatOrderStatus('pending_ship')).toBe('待发货');
    expect(formatOrderStatus('shipped')).toBe('已发货');
    expect(formatOrderStatus('completed')).toBe('已完成');
    expect(formatOrderStatus('refunding')).toBe('退款中');
    expect(formatOrderStatus('processing')).toBe('处理中');
    expect(formatOrderStatus('cancelled')).toBe('已取消');
    expect(formatOrderStatus('unknown')).toBe('状态未知');
    expect(formatOrderStatus('weird_status')).toBe('weird_status');
  });

  test('金额不可解析时显式说明而不是展示零元', /* 当前回调验证零元不会被误读为免费成交而让毛利变成假账。 */ () => {
    expect(formatSaleAmount(candidate)).toBe('¥199.00');
    expect(formatSaleAmount({ ...candidate, amountPrice: ' 199.00 ' })).toBe('¥199.00');
    expect(formatSaleAmount({ ...candidate, amountValid: false, amountPrice: '0.00' })).toBe('金额无法解析');
  });

  test('登记拦截原因在两个原因同时成立时优先提示已登记', /* 当前回调验证毛利已入账的事实优先于金额问题。 */ () => {
    expect(saleCandidateBlockReason(candidate)).toBe('');
    expect(saleCandidateBlockReason({ ...candidate, amountValid: false, amountPrice: '0.00' })).toBe('订单金额无法解析，不能登记成交');
    expect(saleCandidateBlockReason({ ...candidate, alreadyRegistered: true })).toBe('该订单已登记过销售单');
    expect(saleCandidateBlockReason({ ...candidate, alreadyRegistered: true, amountValid: false, amountPrice: '0.00' })).toBe('该订单已登记过销售单');
  });

  test('数量与时间原文缺失时给出平台未给出的提示', /* 当前回调验证空白原文不会被渲染成空行，也不会被猜成 0 件或 1970 年。 */ () => {
    expect(formatOrderQuantity('2')).toBe('2');
    expect(formatOrderQuantity(' 2 件 ')).toBe('2 件');
    expect(formatOrderQuantity('')).toBe('平台未给出数量');
    expect(formatOrderQuantity('   ')).toBe('平台未给出数量');
    expect(formatOrderRawTime('2026-01-02 03:04:05')).toBe('2026-01-02 03:04:05');
    expect(formatOrderRawTime('2026/01/02 03时04分')).toBe('2026/01/02 03时04分');
    expect(formatOrderRawTime('')).toBe('平台未给出时间');
    expect(formatOrderRawTime('   ')).toBe('平台未给出时间');
  });
});

describe('退货对账展示格式化', /* 当前测试组验证退货类型、责任方与销售单指向的未知取值不会渲染成空白。 */ () => {
  test('退货类型与责任方转换为中文标签且未知取值回落原值', /* 当前回调验证服务端扩展取值仍然可辨识。 */ () => {
    expect(returnKinds.map(/* kind 是待转换的单个退货类型。 */ kind => formatReturnKind(kind))).toEqual(['卖出退货', '买入退款']);
    expect(responsibilities.map(/* party 是待转换的单个责任方。 */ party => formatReturnResponsibility(party))).toEqual(['卖家', '买家', '承运方', '平台']);
    expect(formatReturnKind('x')).toBe('x');
    expect(formatReturnResponsibility('x')).toBe('x');
  });

  test('退货指向的销售单与销售单退货事实使用固定文案', /* 当前回调验证买入退款不会被渲染成销售单 #0。 */ () => {
    expect(formatReturnSaleTarget(12)).toBe('销售单 #12');
    expect(formatReturnSaleTarget(0)).toBe('不指向销售单');
    expect(formatReturnSaleTarget(-1)).toBe('不指向销售单');
    expect(formatSaleReturned(true)).toBe('已退货');
    expect(formatSaleReturned(false)).toBe('未退货');
  });
});

describe('毛利核算展示格式化', /* 当前测试组验证负毛利带符号且截断警示不会被省略。 */ () => {
  test('负毛利把负号放在货币符号之前', /* 当前回调验证亏损不会被读成收益。 */ () => {
    expect(formatSignedYuan('-15.00')).toBe('-¥15.00');
    expect(formatSignedYuan(' -15.00 ')).toBe('-¥15.00');
    expect(formatSignedYuan('15.00')).toBe('¥15.00');
    expect(formatSignedYuan('0.00')).toBe('¥0.00');
    expect(formatSignedYuan('')).toBe('未产出');
  });

  test('明细被硬上限截断时必须给出不完整警示', /* 当前回调验证看板不会被当成全量统计。 */ () => {
    expect(formatProfitTruncation(true)).toBe('明细读取已达硬上限，看板数据不完整，不能当作全量统计。');
    expect(formatProfitTruncation(false)).toBe('');
  });
});

describe('压货提醒展示格式化', /* 当前测试组验证未校准的零值建议价不会被呈现为可执行的降价动作。 */ () => {
  test('三种零值建议价都展示为无法给出建议价', /* 当前回调验证空串、零值与带空白的零值都不被当成真实定价。 */ () => {
    expect(formatPressureSuggestedPrice(advice)).toBe('¥169.00');
    expect(formatPressureSuggestedPrice({ ...advice, suggestedPrice: ' 169.00 ' })).toBe('¥169.00');
    expect(formatPressureSuggestedPrice({ ...advice, suggestedPrice: '' })).toBe('无法给出建议价');
    expect(formatPressureSuggestedPrice({ ...advice, suggestedPrice: '0.00' })).toBe('无法给出建议价');
    expect(formatPressureSuggestedPrice({ ...advice, suggestedPrice: '  0.00  ' })).toBe('无法给出建议价');
  });

  test('已校准建议拼接压货天数、下调幅度与冻结底价', /* 当前回调验证建议文本包含全部可人工核对的数字。 */ () => {
    expect(formatPressureAdviceText(advice)).toBe('已压货 30 天，超出阈值 23 天；建议降到 ¥169.00，下调 ¥30.00，不得跌破冻结底价 ¥144.33。');
  });

  test('未校准建议只给原因与冻结底价而不给降价动作', /* 当前回调验证零值建议价不会出现在可执行句式里。 */ () => {
    // uncalibrated 是预期售价尚未校准的建议：建议价与下探幅度都是零值，页面不得据此改价。
    const uncalibrated: ResalePressureAdvice = { ...advice, expectedPrice: '0.00', suggestedPrice: '0.00', actualDrop: '0.00', reason: '预期售价尚未校准，暂不给出降价建议' };
    expect(formatPressureAdviceText(uncalibrated)).toBe('预期售价尚未校准，暂不给出降价建议（冻结底价 ¥144.33）');
    expect(formatPressureAdviceText({ ...uncalibrated, suggestedPrice: '' })).toBe('预期售价尚未校准，暂不给出降价建议（冻结底价 ¥144.33）');
    expect(formatPressureAdviceText({ ...uncalibrated, suggestedPrice: '  0.00  ' })).toBe('预期售价尚未校准，暂不给出降价建议（冻结底价 ¥144.33）');
  });
});

describe('受控改价展示格式化', /* 当前测试组验证改价审计状态与平台联系事实不会渲染成空白或被误读。 */ () => {
  test('四种改价审计状态转换为中文标签且未知取值回落原值', /* 当前回调验证不确定状态可辨识，不会被渲染成空标签。 */ () => {
    expect(formatRepriceStatus('applied')).toBe('已生效');
    // rejected 必须保持中性：它同时覆盖平台明确拒绝与平台侧本地闸门拦下（零写请求），不能写成「平台拒绝」。
    expect(formatRepriceStatus('rejected')).toBe('未生效（已拒绝）');
    expect(formatRepriceStatus('uncertain')).toBe('结果不确定');
    expect(formatRepriceStatus('skipped')).toBe('本地闸门拦下');
    expect(formatRepriceStatus('weird_status')).toBe('weird_status');
    expect(formatRepriceStatus('')).toBe('');
  });

  test('平台联系事实区分联系过平台与本地闸门拦下', /* 当前回调验证零平台请求不会被误读为价格已变动，且联系事实不会被夸大成已发出改价写请求。 */ () => {
    // true 只表示联系过平台（含读取快照），不得渲染成「已向平台发出改价请求」，否则会与零写请求的审计原因矛盾。
    expect(formatRepricePlatformContact(true)).toBe('已联系平台');
    expect(formatRepricePlatformContact(false)).toBe('平台零请求');
  });
});
