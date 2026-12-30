// @vitest-environment jsdom
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, expect, test } from 'vitest';
import { ResaleRiskFlagPanel } from './ResaleRiskFlagPanel';

afterEach(() => {
  /* 每个用例结束后卸载风险面板，避免提示文本残留到后续场景。 */
  cleanup();
});

test('红旗与重复提示均为空时不渲染任何内容', () => {
  /* 当前用例验证完全无风险信号时面板保持 DOM 为空。 */
  // container 是本次空面板渲染的根容器，用于核对没有产生任何子节点。
  const { container } = render(<ResaleRiskFlagPanel riskFlags={[]} duplicateOf={[]} />);
  expect(container.firstChild).toBeNull();
});

test('展示红旗名称、原文摘录与人工复核声明', () => {
  /* 当前用例验证红旗原文不被改写，且固定声明明确不是真伪结论。 */
  render(
    <ResaleRiskFlagPanel
      riskFlags={[{ ruleId: 'high-shipping', name: '高运费陷阱', excerpt: '到付运费 88 元' }]}
      duplicateOf={[]}
    />,
  );
  expect(screen.getByText('高运费陷阱')).not.toBeNull();
  expect(screen.getByText('「到付运费 88 元」')).not.toBeNull();
  expect(screen.getByText('以下红旗信号仅提示人工复核，不构成真伪结论')).not.toBeNull();
});

test('展示全部疑似重复候选主键且不阻断录入', () => {
  /* 当前用例验证多个重复主键按顺序拼接，并保留非阻断语义。 */
  render(<ResaleRiskFlagPanel riskFlags={[]} duplicateOf={[3, 5]} />);
  // duplicateText 是包含全部重复主键的醒目提醒元素。
  const duplicateText = screen.getByText(/疑似与候选/);
  expect(duplicateText.textContent).toContain('#3、#5');
  expect(duplicateText.textContent).toContain('不阻断录入');
});

test('红旗与疑似重复提示同时存在时全部渲染', () => {
  /* 当前用例验证两类风险信号互不覆盖，使用者能同时看到。 */
  render(
    <ResaleRiskFlagPanel
      riskFlags={[{ ruleId: 'locked-device', name: '锁机风险', excerpt: '有隐藏 ID 锁' }]}
      duplicateOf={[9]}
    />,
  );
  expect(screen.getByText('锁机风险')).not.toBeNull();
  expect(screen.getByText(/#9/)).not.toBeNull();
});
