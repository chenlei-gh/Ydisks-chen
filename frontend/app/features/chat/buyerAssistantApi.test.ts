import { beforeEach, describe, expect, test, vi } from 'vitest';

// getMock 与 putMock 记录共享契约层实际构造的 GET 和 PUT 请求。
const { getMock, putMock } = vi.hoisted(/* clientMocksFactory 创建独立的契约 HTTP 方法替身。 */ () => ({ getMock: vi.fn(), putMock: vi.fn() }));

vi.mock('../../../shared/api-contract/client', /* contractModuleFactory 让真实 shared chat 请求函数使用可控客户端。 */ () => ({
  contractClient: { GET: getMock, PUT: putMock },
  contractMultipartBody: /* multipartBodyMock 原样保留表单字节与 boundary。 */ <T>(/* form 是调用方准备提交的表单。 */ form: FormData) => form as unknown as T,
  runContractRequest: /* executeMock 执行 shared chat 构造的请求并只返回 data。 */ async (
    /* execute 是等待 AbortSignal 的契约请求动作。 */
    execute: (signal: AbortSignal) => Promise<{ /** data 是成功响应体。 */ data?: unknown }>,
    /* options 是外部取消与超时控制选项。 */
    options?: unknown,
  ) => {
    lastOptions.value = options;
    return (await execute(new AbortController().signal)).data;
  },
}));

// lastOptions 记录 feature adapter 传给 shared 请求运行时的控制选项。
const lastOptions: { /** value 是最近一次请求的选项。 */ value: unknown } = { value: undefined };

import type { BuyerAssistantEnvelopeTransport, BuyerAssistantTransport } from '../../../shared/api-contract/chat';
import {
  buyerAssistantBudgetCents,
  buyerAssistantDraftFromSettings,
  fetchBuyerAssistant,
  updateBuyerAssistant,
} from './api';
import type { BuyerAssistantDraft } from './models';

/** 构造完全虚构的采购助手 envelope，测试只覆盖传输字段而不访问真实平台。 */
const buyerAssistantEnvelope = (
  /** assistantOverrides 是当前用例需要覆盖的 DTO 字段。 */
  assistantOverrides: Partial<BuyerAssistantTransport> = {},
  /** configured 指定数据库是否已有显式配置。 */
  configured = true,
): BuyerAssistantEnvelopeTransport => ({
  configured,
  assistant: {
    account_id: 'acc-1',
    chat_id: 'chat-1',
    item_id: 'item-1',
    peer_user_id: 'seller-9',
    status: 'active',
    pause_reason: '',
    goal_prompt: '确认商品细节',
    focus_points: '维修记录',
    budget_cents: 1234,
    allow_inquiry: true,
    allow_offer: false,
    max_rounds: 8,
    used_rounds: 2,
    min_interval_ms: 5000,
    expires_at_unix: 2000,
    quoted_price_cents: 9900,
    confirmed_facts: ['配件齐全'],
    summary: '等待卖家补充照片',
    last_reply_at_ms: 1500,
    generation: 3,
    updated_at_unix: 1800,
    ...assistantOverrides,
  },
});

describe('买家采购助手 API adapter', /* 当前测试组覆盖 transport 映射、单位换算和动作请求体。 */ () => {
  beforeEach(/* 当前回调清空请求记录并恢复空响应，避免用例之间泄漏调用历史。 */ () => {
    vi.clearAllMocks();
    lastOptions.value = undefined;
    getMock.mockResolvedValue({ data: buyerAssistantEnvelope() });
    putMock.mockResolvedValue({ data: buyerAssistantEnvelope() });
  });

  test('读取请求传递账号、会话和 signal，并把 snake_case 映射为 camelCase', /* 当前回调同时验证 null confirmed_facts 回退为空数组。 */ async () => {
    getMock.mockResolvedValue({ data: buyerAssistantEnvelope({ pause_reason: 'risk_blocked', confirmed_facts: null as unknown as string[] }) });
    // controller 提供需要原样进入共享请求控制选项的外部取消信号。
    const controller = new AbortController();
    // settings 是 feature adapter 归一化后的 UI 快照。
    const settings = await fetchBuyerAssistant('acc-1', 'chat-1', controller.signal);
    expect(getMock).toHaveBeenCalledWith('/api/v1/chat/buyer-assistant', {
      params: { query: { account_id: 'acc-1', chat_id: 'chat-1' } },
      signal: expect.any(AbortSignal),
    });
    expect(lastOptions.value).toEqual({ signal: controller.signal });
    expect(settings).toEqual({
      configured: true,
      status: 'active',
      pauseReason: 'risk_blocked',
      goalPrompt: '确认商品细节',
      focusPoints: '维修记录',
      budgetCents: 1234,
      allowInquiry: true,
      allowOffer: false,
      maxRounds: 8,
      usedRounds: 2,
      minIntervalMs: 5000,
      expiresAtUnix: 2000,
      quotedPriceCents: 9900,
      confirmedFacts: [],
      summary: '等待卖家补充照片',
      lastReplyAtMs: 1500,
      generation: 3,
    });
  });

  test('保存草稿把 12.34 元转为 1234 分、5 秒转为 5000 毫秒，其他动作不带配置', /* 当前回调验证动作透传与目标字段独立。 */ async () => {
    // draft 是用户输入的元、秒和小时单位表单。
    const draft: BuyerAssistantDraft = {
      goalPrompt: '独立跟进目标',
      focusPoints: '核对序列号',
      budgetYuan: '12.34',
      allowInquiry: true,
      allowOffer: true,
      maxRounds: 9,
      minIntervalSeconds: 5,
      ttlHours: 36,
      resetProgress: true,
    };
    // controller 为保存请求提供可断言的取消信号。
    const controller = new AbortController();
    await updateBuyerAssistant({ accountId: 'acc-1', chatId: 'chat-1', action: 'save', draft }, controller.signal);
    expect(putMock).toHaveBeenLastCalledWith('/api/v1/chat/buyer-assistant', {
      body: {
        account_id: 'acc-1',
        chat_id: 'chat-1',
        action: 'save',
        goal_prompt: '独立跟进目标',
        focus_points: '核对序列号',
        budget_cents: 1234,
        allow_inquiry: true,
        allow_offer: true,
        max_rounds: 9,
        min_interval_ms: 5000,
        ttl_hours: 36,
        reset_progress: true,
      },
      signal: expect.any(AbortSignal),
    });
    expect(lastOptions.value).toEqual({ signal: controller.signal });
    await updateBuyerAssistant({ accountId: 'acc-1', chatId: 'chat-1', action: 'pause' });
    expect(putMock).toHaveBeenLastCalledWith('/api/v1/chat/buyer-assistant', {
      body: { account_id: 'acc-1', chat_id: 'chat-1', action: 'pause' },
      signal: expect.any(AbortSignal),
    });
  });

  test('空预算、负数和非法文本按零处理，服务端快照按固定时间回填草稿', /* 当前回调覆盖预算解析边界和 resetProgress 复位。 */ () => {
    // invalidBudgetInputs 覆盖空白、负数、非数字与带非法尾部的输入。
    const invalidBudgetInputs = ['', '   ', '-2', 'not-a-number', '12abc'];
    expect(invalidBudgetInputs.map(buyerAssistantBudgetCents)).toEqual([0, 0, 0, 0, 0]);
    expect(buyerAssistantBudgetCents('88')).toBe(8800);
    // settings 是固定 expiresAtUnix 的服务端快照，便于确定剩余有效期。
    const settings = {
      ...buyerAssistantEnvelope().assistant,
      configured: true,
      status: 'active' as const,
      pauseReason: '',
      goalPrompt: '目标',
      focusPoints: '重点',
      budgetCents: 8800,
      allowInquiry: true,
      allowOffer: false,
      maxRounds: 8,
      usedRounds: 0,
      minIntervalMs: 5000,
      expiresAtUnix: 2000,
      quotedPriceCents: 0,
      confirmedFacts: [],
      summary: '',
      lastReplyAtMs: 0,
      generation: 1,
    };
    // draft 使用 1,000,000 毫秒作为当前时间，剩余不足一小时应向上取整为一小时。
    const draft = buyerAssistantDraftFromSettings(settings, 1_000_000);
    expect(draft).toEqual({
      goalPrompt: '目标',
      focusPoints: '重点',
      budgetYuan: '88',
      allowInquiry: true,
      allowOffer: false,
      maxRounds: 8,
      minIntervalSeconds: 5,
      ttlHours: 1,
      resetProgress: false,
    });
  });
});
