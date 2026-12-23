import { describe, expect, test } from 'vitest';
import {
  formatAskPrice,
  formatBasisPoints,
  formatConfidence,
  formatExpectedYuan,
  formatMarketPrice,
  formatMarketShipping,
  formatMarketStats,
  formatOptionalYuan,
  formatParsedFreeShipping,
  formatPressureDays,
  formatProfitPerDay,
  formatScreeningLayerLabel,
  formatScreeningValue,
  formatSignedYuan,
  formatYuan,
  fromDateTimeLocal,
  purchaseToDraft,
  settingsToDraft,
  toDateTimeLocal,
} from './format';
import type { ResaleMarketSample, ResaleMarketStats, ResalePurchase } from './types';

// purchase 是草稿转换测试使用的完整采购单 UI 模型。
const purchase: ResalePurchase = {
  id: 1, sourceItemId: 'src-1', sourceUrl: 'https://example.invalid/item', title: 'iPad Pro', category: '平板电脑',
  conditionNote: '屏幕无划痕', accessories: '原装充电器', buyPrice: '100.00', buyShipping: '10.00',
  sellShipping: '0.00', targetProfit: '0.00', expectedPrice: '0.00', floorPrice: '144.33',
  status: 'listed', listedCookieId: 'cookie-1', listedItemId: 'item-1', boughtAt: 0, createdAt: 1, updatedAt: 2,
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
    expect(settingsToDraft(null)).toEqual({ platformFeeBps: 0, returnLossBps: 0, defaultSellShipping: '0.00', defaultTargetProfit: '0.00' });
    expect(settingsToDraft({ platformFeeBps: 100, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00', updatedAt: 9 })).toEqual({
      platformFeeBps: 100, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00',
    });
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
});
