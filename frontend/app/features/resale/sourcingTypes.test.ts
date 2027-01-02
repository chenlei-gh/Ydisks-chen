import { describe, expect, test } from 'vitest';
import {
  canRegisterUpstreamOrder,
  dropshipTaskStatusLabel,
  formatCents,
  isValidHttpUrl,
  parseSkusInput,
  parseYuanToCents,
  reviewTargetsForStatus,
  sourcingPlatformLabel,
  sourcingRiskFlagLabel,
} from './sourcingTypes';

describe('货源与直发领域纯函数', /* 验证金额换算、输入解析、链接校验与状态机约束。 */ () => {
  test('formatCents 按整数商余格式化正负金额与非有限值', /* 断言分转元无浮点误差且负号位置正确。 */ () => {
    expect(formatCents(0)).toBe('0.00');
    expect(formatCents(5)).toBe('0.05');
    expect(formatCents(12345)).toBe('123.45');
    expect(formatCents(-12345)).toBe('-123.45');
    expect(formatCents(Number.NaN)).toBe('0.00');
  });

  test('parseYuanToCents 只接受非负整数或最多两位小数', /* 断言合法金额换算为分且非法输入返回 null。 */ () => {
    expect(parseYuanToCents('88')).toBe(8800);
    expect(parseYuanToCents(' 88.5 ')).toBe(8850);
    expect(parseYuanToCents('88.55')).toBe(8855);
    expect(parseYuanToCents('')).toBeNull();
    expect(parseYuanToCents('1.234')).toBeNull();
    expect(parseYuanToCents('-1')).toBeNull();
    expect(parseYuanToCents('abc')).toBeNull();
  });

  test('parseSkusInput 支持中英文逗号顿号换行并去空去重保序', /* 断言规格文本解析稳定且不保留空白项。 */ () => {
    expect(parseSkusInput(' 白色，黑色\n大号、白色, 中号, , ')).toEqual(['白色', '黑色', '大号', '中号']);
    expect(parseSkusInput('')).toEqual([]);
  });

  test('isValidHttpUrl 只放行带主机的 http(s) 地址', /* 断言危险协议与空串被拒绝。 */ () => {
    expect(isValidHttpUrl('https://detail.example.invalid/offer/100.html')).toBe(true);
    expect(isValidHttpUrl('http://detail.example.invalid/')).toBe(true);
    expect(isValidHttpUrl('')).toBe(false);
    expect(isValidHttpUrl('javascript:alert(1)')).toBe(false);
    expect(isValidHttpUrl('ftp://example.invalid/a')).toBe(false);
    expect(isValidHttpUrl('http://')).toBe(false);
    expect(parseYuanToCents('999999999999999999999999')).toBeNull();
  });

  test('reviewTargetsForStatus 与 canRegisterUpstreamOrder 镜像后端状态机', /* 断言各状态合法迁移目标与登记权限。 */ () => {
    expect(reviewTargetsForStatus('pending_purchase')).toEqual(['needs_review', 'cancelled']);
    expect(reviewTargetsForStatus('upstream_ordered')).toEqual(['needs_review', 'cancelled']);
    expect(reviewTargetsForStatus('upstream_shipped')).toEqual(['needs_review']);
    expect(reviewTargetsForStatus('needs_review')).toEqual(['pending_purchase', 'cancelled']);
    expect(reviewTargetsForStatus('cancelled')).toEqual([]);
    expect(reviewTargetsForStatus('shipped_on_xianyu')).toEqual([]);
    expect(reviewTargetsForStatus('unknown_status')).toEqual([]);

    expect(canRegisterUpstreamOrder('pending_purchase')).toBe(true);
    expect(canRegisterUpstreamOrder('upstream_ordered')).toBe(false);
    expect(canRegisterUpstreamOrder('upstream_shipped')).toBe(false);
    expect(canRegisterUpstreamOrder('needs_review')).toBe(false);
    expect(canRegisterUpstreamOrder('cancelled')).toBe(false);
  });

  test('标签查询函数对未知键回落到原文', /* 断言未知平台、风险码与状态原样展示。 */ () => {
    expect(sourcingPlatformLabel('1688')).toBe('1688 批发');
    expect(sourcingPlatformLabel('custom_platform')).toBe('custom_platform');
    expect(sourcingRiskFlagLabel('brand_ip_review')).toBe('品牌/IP 待复核');
    expect(sourcingRiskFlagLabel('other_flag')).toBe('other_flag');
    expect(dropshipTaskStatusLabel('pending_purchase')).toBe('待人工采购');
    expect(dropshipTaskStatusLabel('custom_status')).toBe('custom_status');
  });
});
