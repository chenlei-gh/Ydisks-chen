// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import type { ResalePricingAdvice } from '../assistTypes';
import { formatAssistCents, formatAssistConfidence } from './assistDisplay';
import { ResalePricingAdvicePanel } from './ResalePricingAdvicePanel';

// ADVICE 提供采购单 42 的可采信三档建议，所有金额均以整数分保存。
const ADVICE: ResalePricingAdvice = {
  purchaseId: 42,
  floorCents: 100000,
  listPriceCents: 130000,
  targetPriceCents: 120000,
  marketLowerCents: 110000,
  marketUpperCents: 140000,
  bandStatus: 'ok',
  notes: ['挂牌价已包含砍价缓冲', '行情区间仅供人工核对'],
};

afterEach(() => {
  /* 每个用例结束后卸载定价面板，隔离不同采购卡片的建议。 */
  cleanup();
});

test('展示格式化工具保持整数分换算并保守处理未知置信', () => {
  /* 当前用例验证共享工具的元分边界、负值、非有限值与置信回落。 */
  expect(formatAssistCents(123456)).toBe('¥1234.56');
  expect(formatAssistCents(88000)).toBe('¥880.00');
  expect(formatAssistCents(0)).toBe('¥0.00');
  expect(formatAssistCents(-50)).toBe('-¥0.50');
  expect(formatAssistCents(Number.NaN)).toBe('¥0.00');
  expect(formatAssistConfidence('high')).toBe('高');
  expect(formatAssistConfidence('medium')).toBe('中');
  expect(formatAssistConfidence(undefined)).toBe('低');
  expect(formatAssistConfidence('unexpected')).toBe('低');
});

test('点击建议按钮转发当前采购单主键', () => {
  /* 当前用例验证卡片操作不会错用其他采购单主键，动态区域名称也包含该主键。 */
  // onRequest 接收当前卡片对应的采购单主键。
  const onRequest = vi.fn();
  render(<ResalePricingAdvicePanel purchaseId={42} advice={null} loading={false} error="" onRequest={onRequest} />);
  expect(screen.getByRole('region', { name: '三档定价建议 42' })).not.toBeNull();
  fireEvent.click(screen.getByRole('button', { name: '三档定价建议' }));
  expect(onRequest).toHaveBeenCalledTimes(1);
  expect(onRequest).toHaveBeenCalledWith(42);
});

test('测算期间禁用按钮并展示上层错误', () => {
  /* 当前用例验证在飞状态、失败原因与状态角色约束。 */
  // onRequest 是测算期间不应再次触发的请求替身。
  const onRequest = vi.fn();
  render(<ResalePricingAdvicePanel purchaseId={42} advice={null} loading error="本地定价数据不完整" onRequest={onRequest} />);
  // loadingButton 是显示测算中文案的入口按钮。
  const loadingButton = screen.getByRole('button', { name: '正在测算…' }) as HTMLButtonElement;
  expect(loadingButton.disabled).toBe(true);
  expect(screen.getByText('本地定价数据不完整')).not.toBeNull();
  expect(screen.queryByRole('status')).toBeNull();
});

test('可采信建议展示三档金额、行情区间与全部说明', () => {
  /* 当前用例验证整数分金额转换和冻结底价保护声明完整呈现。 */
  // onRequest 是结果展示场景不需要再次触发的请求替身。
  const onRequest = vi.fn();
  render(<ResalePricingAdvicePanel purchaseId={42} advice={ADVICE} loading={false} error="" onRequest={onRequest} />);
  expect(screen.getByText('冻结底价：¥1000.00')).not.toBeNull();
  expect(screen.getByText('挂牌价建议：¥1300.00')).not.toBeNull();
  expect(screen.getByText('心理成交价建议：¥1200.00')).not.toBeNull();
  expect(screen.getByText('行情保守区间：¥1100.00 ~ ¥1400.00')).not.toBeNull();
  expect(screen.getByText('三档建议均不低于冻结底价，仅供人工核对参考，不会自动改价')).not.toBeNull();
  expect(screen.getByText('挂牌价已包含砍价缓冲')).not.toBeNull();
  expect(screen.getByText('行情区间仅供人工核对')).not.toBeNull();
});

test('行情不可用时隐藏上下界占位零值', () => {
  /* 当前用例验证非可采信状态展示降级说明，绝不把零值上下界渲染成零元价格。 */
  // onRequest 是拒答结果展示场景不需要再次触发的请求替身。
  const onRequest = vi.fn();
  // insufficientAdvice 保留非零底价与三档建议，只把行情区间改为样本不足。
  const insufficientAdvice: ResalePricingAdvice = {
    ...ADVICE,
    marketLowerCents: 0,
    marketUpperCents: 0,
    bandStatus: 'insufficient',
    notes: ['本地有效行情样本不足'],
  };
  render(<ResalePricingAdvicePanel purchaseId={42} advice={insufficientAdvice} loading={false} error="" onRequest={onRequest} />);
  expect(screen.getByText('暂无可用行情区间（详见下方说明）')).not.toBeNull();
  expect(screen.getByText('本地有效行情样本不足')).not.toBeNull();
  expect(screen.getByText('冻结底价：¥1000.00')).not.toBeNull();
  expect(screen.queryByText(/¥0\.00/)).toBeNull();
});
