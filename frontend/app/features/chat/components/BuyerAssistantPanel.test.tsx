// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import type { BuyerAssistantEnvelopeTransport, BuyerAssistantTransport } from '../../../../shared/api-contract/chat';
import { requestBuyerAssistant, requestBuyerAssistantUpdate } from '../../../../shared/api-contract/chat';
import { BuyerAssistantPanel } from './BuyerAssistantPanel';

vi.mock('../../../../shared/api-contract/chat', /* contractModuleFactory 保留 transport 类型对应的运行时代码，只替换两个网络请求。 */ async () => {
  // actual 是 shared chat 的原始模块，本用例不需要执行真实 HTTP client。
  const actual = await vi.importActual<typeof import('../../../../shared/api-contract/chat')>('../../../../shared/api-contract/chat');
  return { ...actual, requestBuyerAssistant: vi.fn(), requestBuyerAssistantUpdate: vi.fn() };
});

// requestBuyerAssistantMock 提供面板初始读取的虚构 envelope。
const requestBuyerAssistantMock = vi.mocked(requestBuyerAssistant);
// requestBuyerAssistantUpdateMock 记录用户点击动作时 adapter 生成的原始 snake_case payload。
const requestBuyerAssistantUpdateMock = vi.mocked(requestBuyerAssistantUpdate);

/** 构造面板测试需要的采购助手传输 envelope，不访问任何真实账号或平台数据。 */
const buyerAssistantEnvelope = (
  /** configured 指定是否已显式保存采购助手。 */
  configured = false,
  /** assistantOverrides 是当前用例需要覆盖的 DTO 字段。 */
  assistantOverrides: Partial<BuyerAssistantTransport> = {},
): BuyerAssistantEnvelopeTransport => ({
  configured,
  assistant: {
    account_id: 'acc-1',
    chat_id: 'chat-1',
    item_id: 'item-1',
    peer_user_id: 'seller-9',
    status: configured ? 'active' : 'stopped',
    pause_reason: '',
    goal_prompt: '',
    focus_points: '',
    budget_cents: 0,
    allow_inquiry: true,
    allow_offer: false,
    max_rounds: 8,
    used_rounds: 0,
    min_interval_ms: 10000,
    expires_at_unix: 0,
    quoted_price_cents: 0,
    confirmed_facts: [],
    summary: '',
    last_reply_at_ms: 0,
    generation: 0,
    updated_at_unix: 0,
    ...assistantOverrides,
  },
});

/** 展开原生 details 面板，使其中的表单和动作按钮进入可访问性树。 */
const openBuyerAssistantPanel = (): void => {
  fireEvent.click(screen.getByText('AI 采购助手'));
};

describe('BuyerAssistantPanel', /* 当前测试组覆盖未配置提示、原因映射、预算保密和保存行为。 */ () => {
  afterEach(/* 当前收尾卸载面板并清空 DOM，避免不同原因与预算用例互相串场。 */ () => cleanup());

  beforeEach(/* 当前回调恢复未配置读取与默认保存成功响应。 */ () => {
    vi.clearAllMocks();
    requestBuyerAssistantMock.mockResolvedValue(buyerAssistantEnvelope());
    requestBuyerAssistantUpdateMock.mockResolvedValue(buyerAssistantEnvelope(true));
  });

  test('未配置时显示默认文案、预算保密提示和空预算输入', /* 当前回调验证空串代表不限预算。 */ async () => {
    render(<BuyerAssistantPanel accountId="acc-1" chatId="chat-1" />);
    openBuyerAssistantPanel();
    expect(await screen.findByText('尚未开启采购助手')).toBeTruthy();
    expect(screen.getByText('仅本地安全阀使用，绝不告知 AI 或卖家')).toBeTruthy();
    // budgetInput 是用户自己编辑元单位预算的输入框。
    const budgetInput = screen.getByLabelText('心理预算上限（元，选填）') as HTMLInputElement;
    expect(budgetInput.value).toBe('');
    expect(requestBuyerAssistantMock).toHaveBeenCalledWith('acc-1', 'chat-1', { signal: expect.any(AbortSignal) });
  });

  test.each([
    { reason: 'risk_blocked', label: '触发平台风控' },
    { reason: 'manual_takeover', label: '人工接管' },
  ])('暂停原因 $reason 显示中文 $label 而不显示原始代码', /* reasonCase 提供原因代码和预期中文。 */ async reasonCase => {
    requestBuyerAssistantMock.mockResolvedValue(buyerAssistantEnvelope(true, {
      status: 'paused',
      pause_reason: reasonCase.reason,
      used_rounds: 2,
    }));
    render(<BuyerAssistantPanel accountId="acc-1" chatId="chat-1" />);
    openBuyerAssistantPanel();
    expect(await screen.findByText(`暂停原因：${reasonCase.label}`)).toBeTruthy();
    expect(screen.getByText('已用轮次：2 / 8')).toBeTruthy();
    expect(document.body.textContent).not.toContain(reasonCase.reason);
  });

  test('保存并开启提交元转分 payload，目标字段独立且页面不出现裸分值', /* 当前回调输入 88 元并断言请求为 8800 分、页面文本不含 8800。 */ async () => {
    requestBuyerAssistantUpdateMock.mockResolvedValue(buyerAssistantEnvelope(true, {
      goal_prompt: '只讨论商品细节',
      budget_cents: 8800,
    }));
    render(<BuyerAssistantPanel accountId="acc-1" chatId="chat-1" />);
    openBuyerAssistantPanel();
    expect(await screen.findByText('尚未开启采购助手')).toBeTruthy();
    // goalInput 是跟进目标输入框，用于验证目标文本不会拼接预算。
    const goalInput = screen.getByLabelText('跟进目标');
    // budgetInput 是元单位心理预算输入框，用于验证服务端分值回填后仍只展示元。
    const budgetInput = screen.getByLabelText('心理预算上限（元，选填）') as HTMLInputElement;
    fireEvent.change(goalInput, { target: { value: '只讨论商品细节' } });
    fireEvent.change(budgetInput, { target: { value: '88' } });
    fireEvent.click(screen.getByRole('button', { name: '保存并开启' }));
    await waitFor(/* updateAssertion 等待保存请求进入 shared contract 边界。 */ () => expect(requestBuyerAssistantUpdateMock).toHaveBeenCalledTimes(1));
    // body 是 adapter 实际提交给后端的 snake_case 请求体。
    const body = requestBuyerAssistantUpdateMock.mock.calls[0][0];
    expect(body).toMatchObject({
      account_id: 'acc-1',
      chat_id: 'chat-1',
      action: 'save',
      goal_prompt: '只讨论商品细节',
      budget_cents: 8800,
    });
    expect(body.goal_prompt).not.toContain('88');
    await waitFor(/* canonicalDraftAssertion 等待服务端 8800 分被回填为用户可编辑的 88 元。 */ () => expect(budgetInput.value).toBe('88'));
    expect(document.body.textContent).not.toContain('8800');
  });

  test('保存失败通过 role=alert 展示服务端消息', /* 当前回调验证请求异常被 Hook 捕获并进入可见错误区域。 */ async () => {
    requestBuyerAssistantUpdateMock.mockRejectedValue(new Error('保存暂不可用'));
    render(<BuyerAssistantPanel accountId="acc-1" chatId="chat-1" />);
    openBuyerAssistantPanel();
    expect(await screen.findByText('尚未开启采购助手')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '保存并开启' }));
    expect((await screen.findByRole('alert')).textContent).toContain('保存暂不可用');
  });
});
