import { describe, expect, test } from 'vitest';
import {
  formatBasisPoints,
  formatExpectedYuan,
  formatOptionalYuan,
  formatYuan,
  fromDateTimeLocal,
  purchaseToDraft,
  settingsToDraft,
  toDateTimeLocal,
} from './format';
import type { ResalePurchase } from './types';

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
