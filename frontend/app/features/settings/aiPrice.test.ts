import { describe, expect, it } from 'vitest';
import { AI_PRICE_MICROS_PER_YUAN, aiPriceMicrosToYuan, yuanToAIPriceMicros } from './state';

/** 验证 AI 单价在元与微元之间的换算规则。 */
describe('AI 单价换算', /* 当前回调注册一组单价换算用例。 */ () => {
  /** 验证整数与小数单价都能正确换算为微元。 */
  it('把元单价换算为微元整数并四舍五入', /* 当前回调执行整数与小数单价的换算断言。 */ () => {
    expect(yuanToAIPriceMicros('2')).toBe(2 * AI_PRICE_MICROS_PER_YUAN);
    expect(yuanToAIPriceMicros('8.5')).toBe(8_500_000);
    expect(yuanToAIPriceMicros(' 0.123456 ')).toBe(123_456);
    expect(yuanToAIPriceMicros('0.0000004')).toBe(0);
  });

  /** 验证无效输入不会被当成有效单价。 */
  it('空值、非法值和负数一律按未配置处理', /* 当前回调执行无效输入归零的断言。 */ () => {
    expect(yuanToAIPriceMicros('')).toBe(0);
    expect(yuanToAIPriceMicros('   ')).toBe(0);
    expect(yuanToAIPriceMicros('abc')).toBe(0);
    expect(yuanToAIPriceMicros('-1')).toBe(0);
    expect(yuanToAIPriceMicros('Infinity')).toBe(0);
  });

  /** 验证微元值回显为元文本的规则。 */
  it('把微元整数还原为元字符串，未配置显示为空', /* 当前回调执行微元回显文本的断言。 */ () => {
    expect(aiPriceMicrosToYuan(2_000_000)).toBe('2');
    expect(aiPriceMicrosToYuan(8_500_000)).toBe('8.5');
    expect(aiPriceMicrosToYuan(0)).toBe('');
    expect(aiPriceMicrosToYuan(undefined)).toBe('');
    expect(aiPriceMicrosToYuan(-5)).toBe('');
  });

  /** 验证用户输入经保存再读取后显示不变。 */
  it('换算在两个方向上保持一致', /* 当前回调执行往返一致性的断言。 */ () => {
    // cases 是一组具有代表性的用户输入及其期望的回显文本；0 回显为空以提示尚未配置。
    const cases: Array<[string, string]> = [['2', '2'], ['8.5', '8.5'], ['0.1', '0.1'], ['12.345678', '12.345678'], ['0', '']];
    for (const /* entry 是当前进行往返校验的输入与期望回显。 */ [input, expected] of cases) {
      expect(aiPriceMicrosToYuan(yuanToAIPriceMicros(input))).toBe(expected);
    }
  });
});
