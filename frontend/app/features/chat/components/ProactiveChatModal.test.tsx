// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { ApiError } from '../../../../shared/http/client';
import type { AccountDetail, ProactiveChatResult } from '../api';
import { ProactiveChatModal } from './ProactiveChatModal';

// apiMocks 集中保存被测组件依赖的主动开聊接口模拟函数。
const apiMocks = vi.hoisted(/* 当前工厂创建可重用的 API 模拟对象。 */ () => ({
  startProactiveChat: vi.fn(),
  resetProactiveRiskBlock: vi.fn(),
}));

vi.mock('../api', /* 当前工厂仅替换主动开聊请求方法，保留其余导出类型。 */ async () => {
  // actual 保存真实模块导出。
  const actual = await vi.importActual<typeof import('../api')>('../api');
  return {
    ...actual,
    startProactiveChat: apiMocks.startProactiveChat,
    resetProactiveRiskBlock: apiMocks.resetProactiveRiskBlock,
  };
});

// testAccounts 是所有用例共用的启用账号列表夹具。
const testAccounts: AccountDetail[] = [
  { id: 'acc-1', nickname: '测试账号一', enabled: true, auto_confirm: false },
  { id: 'acc-2', nickname: '测试账号二', enabled: true, auto_confirm: false },
];

afterEach(/* 当前回调清理每个用例的 DOM 与模拟调用记录。 */ () => {
  cleanup();
  vi.clearAllMocks();
});

describe('ProactiveChatModal', /* 当前测试组验证主动开聊弹窗的提交、错误恢复、管理员解除熔断与取消防竞态。 */ () => {
  test('填写合法参数后提交成功并跳转至目标会话', /* 当前测试验证成功路径和默认参数提交。 */ async () => {
    // result 是服务端成功返回的主动开聊响应。
    const result: ProactiveChatResult = {
      id: 1,
      account_id: 'acc-1',
      item_id: 'item-100',
      seller_id: 'seller-200',
      chat_id: 'cid-300',
      request_key: 'req-custom-1',
      status: 'sent',
      reused: false,
      idempotent_replay: false,
    };
    apiMocks.startProactiveChat.mockResolvedValueOnce(result);
    // onOpenChat 记录跳转到目标会话的调用。
    const onOpenChat = vi.fn();
    // onClose 记录弹窗关闭调用。
    const onClose = vi.fn();

    render(
      <ProactiveChatModal
        open
        accounts={testAccounts}
        defaultAccountID="acc-1"
        onClose={onClose}
        onOpenChat={onOpenChat}
      />,
    );

    fireEvent.change(screen.getByLabelText(/商品 ID/), { target: { value: 'item-100' } });
    fireEvent.change(screen.getByLabelText(/卖家 ID/), { target: { value: 'seller-200' } });
    fireEvent.change(screen.getByLabelText(/幂等键/), { target: { value: 'req-custom-1' } });
    fireEvent.change(screen.getByLabelText(/首条消息/), { target: { value: '您好，请问还在吗？' } });
    fireEvent.click(screen.getByRole('button', { name: '发送并打开会话' }));

    await waitFor(/* 等待主动开聊成功回调被触发。 */ () => expect(onOpenChat).toHaveBeenCalledWith('acc-1', 'cid-300'));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(apiMocks.startProactiveChat).toHaveBeenCalledWith(
      {
        account_id: 'acc-1',
        item_id: 'item-100',
        seller_id: 'seller-200',
        request_key: 'req-custom-1',
        text: '您好，请问还在吗？',
      },
      expect.objectContaining({ signal: expect.any(AbortSignal) }),
    );
  });

  test('首发失败但已创建会话时展示直达按钮并支持打开该会话', /* 当前测试验证 details.chat_id 续聊入口。 */ async () => {
    apiMocks.startProactiveChat.mockRejectedValueOnce(new ApiError(502, {
      code: 'chat_proactive_send_failed',
      message: '发送主动开聊消息失败',
      details: { chat_id: 'cid-created-9' },
    }));
    // onOpenChat 记录直达会话调用。
    const onOpenChat = vi.fn();
    // onClose 记录弹窗关闭调用。
    const onClose = vi.fn();

    render(
      <ProactiveChatModal
        open
        accounts={testAccounts}
        defaultAccountID="acc-1"
        onClose={onClose}
        onOpenChat={onOpenChat}
      />,
    );

    fireEvent.change(screen.getByLabelText(/商品 ID/), { target: { value: 'item-9' } });
    fireEvent.change(screen.getByLabelText(/首条消息/), { target: { value: '在吗' } });
    fireEvent.click(screen.getByRole('button', { name: '发送并打开会话' }));

    // jumpButton 是失败详情中的会话直达按钮。
    const jumpButton = await screen.findByRole('button', { name: '打开已创建会话（cid-created-9）' });
    fireEvent.click(jumpButton);
    expect(onOpenChat).toHaveBeenCalledWith('acc-1', 'cid-created-9');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  test('风控熔断 429 展示冷却时间且仅管理员可见并可执行解除熔断', /* 当前测试验证权限控制与解除反馈。 */ async () => {
    apiMocks.startProactiveChat.mockRejectedValueOnce(new ApiError(429, {
      code: 'chat_proactive_risk_blocked',
      message: '触发平台风控或会话失效，已暂停该账号主动开聊',
      details: { retry_after_seconds: 3600, error_kind: 'risk_verification' },
    }));
    // nonAdminView 渲染普通用户视角。
    const nonAdminView = render(
      <ProactiveChatModal
        open
        accounts={testAccounts}
        defaultAccountID="acc-1"
        isAdmin={false}
        onClose={vi.fn()}
        onOpenChat={vi.fn()}
      />,
    );
    fireEvent.change(screen.getByLabelText(/商品 ID/), { target: { value: 'item-risk' } });
    fireEvent.change(screen.getByLabelText(/首条消息/), { target: { value: '你好' } });
    fireEvent.click(screen.getByRole('button', { name: '发送并打开会话' }));
    await screen.findByText(/剩余冷却：3600 秒/);
    expect(screen.queryByRole('button', { name: '解除该账号熔断' })).toBeNull();
    nonAdminView.unmount();

    apiMocks.startProactiveChat.mockRejectedValueOnce(new ApiError(429, {
      code: 'chat_proactive_risk_blocked',
      message: '触发平台风控或会话失效，已暂停该账号主动开聊',
      details: { retry_after_seconds: 3600, error_kind: 'risk_verification' },
    }));
    apiMocks.resetProactiveRiskBlock.mockResolvedValueOnce({ account_id: 'acc-1', cleared_count: 1 });
    render(
      <ProactiveChatModal
        open
        accounts={testAccounts}
        defaultAccountID="acc-1"
        isAdmin
        onClose={vi.fn()}
        onOpenChat={vi.fn()}
      />,
    );
    fireEvent.change(screen.getByLabelText(/商品 ID/), { target: { value: 'item-risk' } });
    fireEvent.change(screen.getByLabelText(/首条消息/), { target: { value: '你好' } });
    fireEvent.click(screen.getByRole('button', { name: '发送并打开会话' }));
    // resetButton 是仅管理员可见的解除熔断按钮。
    const resetButton = await screen.findByRole('button', { name: '解除该账号熔断' });
    fireEvent.click(resetButton);
    await screen.findByText(/已解除账号 acc-1 的风控熔断（清除 1 条记录）/);
    expect(apiMocks.resetProactiveRiskBlock).toHaveBeenCalledWith(
      'acc-1',
      expect.objectContaining({ signal: expect.any(AbortSignal) }),
    );
  });

  test('切换账号时取消在途请求并忽略过期响应', /* 当前测试验证防竞态取消语义。 */ async () => {
    // resolveStale 保存过期请求的手工 resolve 句柄。
    let resolveStale: ((value: ProactiveChatResult) => void) | undefined;
    // capturedSignal 保存首次请求传入的 AbortSignal。
    let capturedSignal: AbortSignal | undefined;
    apiMocks.startProactiveChat.mockImplementationOnce(/* 模拟慢响应并记录取消信号。 */ (_input: unknown, options?: { /** signal 是透传给模拟接口的请求取消信号。 */ signal?: AbortSignal }) => {
      capturedSignal = options?.signal;
      return new Promise<ProactiveChatResult>(/* 延迟完成请求以模拟切换账号竞态。 */ resolve => {
        resolveStale = resolve;
      });
    });
    // onOpenChat 断言过期响应不会触发旧账号跳转。
    const onOpenChat = vi.fn();

    render(
      <ProactiveChatModal
        open
        accounts={testAccounts}
        defaultAccountID="acc-1"
        onClose={vi.fn()}
        onOpenChat={onOpenChat}
      />,
    );

    fireEvent.change(screen.getByLabelText(/商品 ID/), { target: { value: 'item-slow' } });
    fireEvent.change(screen.getByLabelText(/首条消息/), { target: { value: '您好' } });
    fireEvent.click(screen.getByRole('button', { name: '发送并打开会话' }));

    await waitFor(/* 等待请求启动并拿到 AbortSignal。 */ () => expect(capturedSignal).toBeDefined());
    fireEvent.change(screen.getByLabelText(/执行账号/), { target: { value: 'acc-2' } });
    expect(capturedSignal?.aborted).toBe(true);

    resolveStale?.({
      id: 2,
      account_id: 'acc-1',
      item_id: 'item-slow',
      seller_id: 'seller-slow',
      chat_id: 'cid-stale',
      request_key: 'req-stale',
      status: 'sent',
      reused: false,
      idempotent_replay: false,
    });
    await Promise.resolve();
    expect(onOpenChat).not.toHaveBeenCalled();
  });
});
