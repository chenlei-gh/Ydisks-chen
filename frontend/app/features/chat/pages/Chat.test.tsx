// @vitest-environment jsdom
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import type { AccountDetail, ChatSession } from '../models';
import type { UseChatResult } from '../hooks';
import { useChat } from '../hooks';
import { BuyerAssistantPanel } from '../components/BuyerAssistantPanel';
import Chat from './Chat';

vi.mock('../hooks', /* chatHookFactory 用确定性会话状态替代真实聊天运行时。 */ () => ({ useChat: vi.fn() }));
vi.mock('../components/BuyerAssistantPanel', /* buyerPanelFactory 用轻量标记记录采购助手接收的账号与会话。 */ () => ({
  BuyerAssistantPanel: vi.fn(/* props 是 Chat 传给采购助手面板的目标会话身份。 */ (props: { /** accountId 是虚构账号标识。 */ accountId: string; /** chatId 是虚构会话标识。 */ chatId: string }) => (
    <div data-testid="buyer-assistant-panel" data-account-id={props.accountId} data-chat-id={props.chatId} />
  )),
}));
vi.mock('../components/ChatMetadataFeature', /* metadataFactory 屏蔽与角色门控无关的快捷回复和备注 UI。 */ () => ({ default: /* 当前替身不渲染元数据面板。 */ () => null }));
vi.mock('../components/ConversationListItem', /* conversationFactory 屏蔽会话行交互。 */ () => ({ ConversationListItem: /* 当前替身不渲染会话行。 */ () => null }));
vi.mock('../components/DeleteConversationDialog', /* deleteDialogFactory 屏蔽删除确认框。 */ () => ({ DeleteConversationDialog: /* 当前替身不渲染删除确认框。 */ () => null }));
vi.mock('../components/ChatItemPickerDialog', /* itemPickerFactory 屏蔽商品选择弹窗。 */ () => ({ ChatItemPickerDialog: /* 当前替身不渲染商品选择弹窗。 */ () => null }));
vi.mock('../components/ItemMessageCard', /* itemMessageFactory 屏蔽商品消息卡片。 */ () => ({ ItemMessageCard: /* 当前替身不渲染商品卡片。 */ () => null }));
vi.mock('../components/AudioMessage', /* audioMessageFactory 屏蔽语音消息解码。 */ () => ({ AudioMessage: /* 当前替身不渲染语音消息。 */ () => null }));
vi.mock('../components/BrowserNotificationToggle', /* notificationFactory 屏蔽浏览器通知权限入口。 */ () => ({ default: /* 当前替身不渲染通知开关。 */ () => null }));
vi.mock('yet-another-react-lightbox', /* lightboxFactory 屏蔽图片灯箱及其运行时。 */ () => ({ default: /* 当前替身不渲染图片灯箱。 */ () => null }));

// useChatMock 为每个角色用例提供独立的 selectedSession。
const useChatMock = vi.mocked(useChat);
// buyerAssistantPanelMock 记录 Chat 是否实际渲染了采购助手面板。
const buyerAssistantPanelMock = vi.mocked(BuyerAssistantPanel);

/** 构造 Chat 渲染所需的最小 Hook 状态；未触及的动作均为安全 vi.fn 替身。 */
const chatStateForSession = (
  /** session 是当前需要验证角色的买家或卖家会话。 */
  session: ChatSession,
): UseChatResult => {
  // account 是当前虚构在线账号，只包含渲染所需的非敏感摘要。
  const account: AccountDetail = { id: 'acc-1', enabled: true, auto_confirm: false, runtime_state: 'online', nickname: '测试账号' };
  return {
    accounts: [account],
    activeAccountID: 'acc-1',
    activeChatID: session.chat_id,
    activeAccount: account,
    selectedSession: session,
    filteredSessions: [session],
    messages: [],
    search: '',
    unreadOnly: false,
    draft: '',
    loading: false,
    messagesLoading: false,
    olderLoading: false,
    hasOlder: false,
    contactsLoading: false,
    hasMoreContacts: false,
    emojiOpen: false,
    sending: false,
    error: '',
    sendNotice: '',
    liveState: 'online',
    pendingImage: null,
    scrollRef: { current: null },
    imageInputRef: { current: null },
    setActiveAccountID: vi.fn(),
    setActiveChatID: vi.fn(),
    setSearch: vi.fn(),
    setUnreadOnly: vi.fn(),
    setDraft: vi.fn(),
    setEmojiOpen: vi.fn(),
    reloadSessions: vi.fn().mockResolvedValue([session]),
    loadMoreContacts: vi.fn(),
    loadOlderMessages: vi.fn(),
    handleMessageScroll: vi.fn(),
    handleSend: vi.fn(),
    handleQuickReply: vi.fn(),
    handleQuickReplyImage: vi.fn(),
    handleLibraryImage: vi.fn(),
    handleImage: vi.fn(),
    handlePastedImages: vi.fn(),
    confirmSendImage: vi.fn(),
    closeImagePreview: vi.fn(),
    retrySend: vi.fn(),
    retryAvailable: false,
    deletingChatID: '',
    deleteError: '',
    deleteConversation: vi.fn(),
    clearDeleteError: vi.fn(),
    acceptOutgoingMessage: vi.fn(),
    unreadForAccount: vi.fn(() => 0),
    emojiURL: vi.fn(() => ''),
    xianyuEmojis: [],
    renderXianyuText: vi.fn(/* text 是当前需要原样展示的聊天文本。 */ (text: string) => text),
    formatClock: vi.fn(() => ''),
    messageTime: vi.fn(() => ''),
  } as unknown as UseChatResult;
};

/** 构造具有指定账号角色的虚构会话。 */
const sessionForRole = (
  /** accountRole 是当前用例需要验证的会话角色。 */
  accountRole: ChatSession['account_role'],
): ChatSession => ({
  account_id: 'acc-1',
  chat_id: 'chat-1',
  peer_user_id: 'seller-9',
  peer_name: '虚构对端',
  account_role: accountRole,
  last_message: '',
  last_message_at: 0,
  unread_count: 0,
});

describe('Chat 采购助手入口', /* 当前测试组只验证账号角色对采购助手面板的渲染门控。 */ () => {
  afterEach(/* 当前收尾卸载聊天页，确保 seller 用例不会读到 buyer 用例遗留的面板。 */ () => cleanup());

  beforeEach(/* 当前回调清空 Hook 与面板调用历史。 */ () => {
    vi.clearAllMocks();
  });

  test.each([
    { accountRole: 'buyer' as const, shouldRender: true },
    { accountRole: 'seller' as const, shouldRender: false },
  ])('account_role=$accountRole 时采购助手渲染结果为 $shouldRender', /* roleCase 指定当前会话角色和是否应渲染面板。 */ roleCase => {
    useChatMock.mockReturnValue(chatStateForSession(sessionForRole(roleCase.accountRole)));
    render(<Chat />);
    // panel 是 buyer 角色应出现的轻量面板标记，seller 角色应为 null。
    const panel = screen.queryByTestId('buyer-assistant-panel');
    expect(Boolean(panel)).toBe(roleCase.shouldRender);
    if (roleCase.shouldRender) {
      expect(panel?.getAttribute('data-account-id')).toBe('acc-1');
      expect(panel?.getAttribute('data-chat-id')).toBe('chat-1');
      expect(buyerAssistantPanelMock.mock.calls[0]?.[0]).toMatchObject({ accountId: 'acc-1', chatId: 'chat-1' });
    } else {
      expect(buyerAssistantPanelMock).not.toHaveBeenCalled();
    }
  });
});
