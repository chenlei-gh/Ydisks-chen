import {
AccountDetail,
BuyerAssistantAction,
BuyerAssistantDraft,
BuyerAssistantSettings,
ChatBuyerNote,
ChatItem,
ChatItemPage,
ChatMessage,
ChatQuickReply,
ChatSession,
OperationResponse,
ProactiveChatInput,
ProactiveChatResult,
ProactiveFailureState,
ProactiveRiskBlockResetResult
} from './models';
import { contractClient, contractMultipartBody, runContractRequest } from '../../../shared/api-contract/client';
import { requestBuyerAssistant, requestBuyerAssistantUpdate, type BuyerAssistantEnvelopeTransport, type BuyerAssistantSaveTransport } from '../../../shared/api-contract/chat';
import { type RequestControlOptions } from '../../../shared/http/client';
import { ApiError } from '../../../shared/http/client';
export type * from './models';
import type { ChatReadReceipt } from './types';

/** 采购助手更新目标；save 必须携带草稿，其余动作不提交配置字段。 */
export type BuyerAssistantUpdateInput = {
  /** accountId 是采购助手所属的闲鱼账号标识。 */
  accountId: string;
  /** chatId 是目标采购会话标识。 */
  chatId: string;
  /** action 为 save 时提交完整配置并开启跟进。 */
  action: 'save';
  /** draft 是等待服务端规范化并保存的表单草稿。 */
  draft: BuyerAssistantDraft;
} | {
  /** accountId 是采购助手所属的闲鱼账号标识。 */
  accountId: string;
  /** chatId 是目标采购会话标识。 */
  chatId: string;
  /** action 为暂停、恢复或人工接管时不修改既有配置。 */
  action: Exclude<BuyerAssistantAction, 'save'>;
};

/** 把采购助手 envelope 的 snake_case DTO 归一为 UI 快照，并兼容 confirmed_facts 的运行时 null 或缺省。 */
const toBuyerAssistantSettings = (
  /** envelope 是共享契约客户端返回的配置状态与采购助手快照。 */
  envelope: BuyerAssistantEnvelopeTransport,
): BuyerAssistantSettings => {
  // assistant 是服务端返回的采购助手 DTO，所有敏感预算字段仅保留在 UI 模型中供 adapter 换算。
  const assistant = envelope.assistant;
  return {
    configured: envelope.configured,
    status: assistant.status,
    pauseReason: assistant.pause_reason,
    goalPrompt: assistant.goal_prompt,
    focusPoints: assistant.focus_points,
    budgetCents: assistant.budget_cents,
    allowInquiry: assistant.allow_inquiry,
    allowOffer: assistant.allow_offer,
    maxRounds: assistant.max_rounds,
    usedRounds: assistant.used_rounds,
    minIntervalMs: assistant.min_interval_ms,
    expiresAtUnix: assistant.expires_at_unix,
    quotedPriceCents: assistant.quoted_price_cents,
    confirmedFacts: assistant.confirmed_facts ?? [],
    summary: assistant.summary,
    lastReplyAtMs: assistant.last_reply_at_ms,
    generation: assistant.generation,
  };
};

/** 创建尚未读取服务端配置时的本地草稿；空预算代表不限预算。 */
export const createDefaultBuyerAssistantDraft = (): BuyerAssistantDraft => ({
  goalPrompt: '',
  focusPoints: '',
  budgetYuan: '',
  allowInquiry: true,
  allowOffer: false,
  maxRounds: 8,
  minIntervalSeconds: 10,
  ttlHours: 24,
  resetProgress: false,
});

/** 用服务端规范值回填表单；有效期按当前时间向上取整，并限制在 UI 允许的 1 至 720 小时。 */
export const buyerAssistantDraftFromSettings = (
  /** settings 是服务端读取或更新后返回的采购助手快照。 */
  settings: BuyerAssistantSettings,
  /** nowMs 是计算剩余有效期所用的当前 Unix 毫秒时间，测试可注入固定值。 */
  nowMs = Date.now(),
): BuyerAssistantDraft => {
  // remainingHours 是服务端截止时间与当前时间之间向上取整的小时数，避免回填一个立即过期的零值。
  const remainingHours = Math.ceil((settings.expiresAtUnix * 1000 - nowMs) / 3_600_000);
  // ttlHours 在服务端未提供正数截止时间时使用 24 小时默认值，其余情况收敛到输入框边界。
  const ttlHours = settings.expiresAtUnix > 0 ? Math.min(720, Math.max(1, remainingHours)) : 24;
  return {
    goalPrompt: settings.goalPrompt,
    focusPoints: settings.focusPoints,
    budgetYuan: settings.budgetCents > 0 ? String(settings.budgetCents / 100) : '',
    allowInquiry: settings.allowInquiry,
    allowOffer: settings.allowOffer,
    maxRounds: settings.maxRounds,
    minIntervalSeconds: settings.minIntervalMs / 1000,
    ttlHours,
    resetProgress: false,
  };
};

/** 将预算元文本换算为整数分；空串、负数及含非法尾部的输入都按不限预算的零值处理。 */
export const buyerAssistantBudgetCents = (
  /** budgetYuan 是用户在预算输入框中填写的元单位文本。 */
  budgetYuan: string,
): number => {
  // normalizedYuan 去掉输入两端空白，避免纯空白被当成数字零以外的有效配置。
  const normalizedYuan = budgetYuan.trim();
  // parsedYuan 是用于最终元转分计算的数值，保留用户输入的小数精度。
  const parsedYuan = Number.parseFloat(normalizedYuan);
  if (normalizedYuan === '' || !Number.isFinite(parsedYuan) || parsedYuan < 0 || Number(normalizedYuan) !== parsedYuan) return 0;
  return Math.round(Number.parseFloat(normalizedYuan) * 100);
};

/** 读取指定买家会话的采购助手配置，并转换为不暴露生成 DTO 的 UI 快照。 */
export const fetchBuyerAssistant = async (
  /** accountId 是采购助手所属的闲鱼账号标识。 */
  accountId: string,
  /** chatId 是目标采购会话标识。 */
  chatId: string,
  /** signal 在会话切换或组件卸载时取消读取。 */
  signal?: AbortSignal,
): Promise<BuyerAssistantSettings> => {
  // response 是共享契约层返回的原始 envelope，snake_case 字段不会泄漏给组件。
  const response = await requestBuyerAssistant(accountId, chatId, { signal });
  return toBuyerAssistantSettings(response);
};

/** 执行保存、暂停、恢复或人工接管；仅 save 将元与秒单位草稿转换为后端请求字段。 */
export const updateBuyerAssistant = async (
  /** input 指定目标会话、动作以及 save 所需的完整表单草稿。 */
  input: BuyerAssistantUpdateInput,
  /** signal 在会话切换、重新加载或组件卸载时取消更新。 */
  signal?: AbortSignal,
): Promise<BuyerAssistantSettings> => {
  // body 是最终 PUT 请求体；非 save 分支只含身份与动作，避免意外改写采购配置。
  const body: BuyerAssistantSaveTransport = input.action === 'save' ? {
    account_id: input.accountId,
    chat_id: input.chatId,
    action: input.action,
    goal_prompt: input.draft.goalPrompt,
    focus_points: input.draft.focusPoints,
    budget_cents: buyerAssistantBudgetCents(input.draft.budgetYuan),
    allow_inquiry: input.draft.allowInquiry,
    allow_offer: input.draft.allowOffer,
    max_rounds: input.draft.maxRounds,
    min_interval_ms: Math.round(input.draft.minIntervalSeconds * 1000),
    ttl_hours: input.draft.ttlHours,
    reset_progress: input.draft.resetProgress,
  } : {
    account_id: input.accountId,
    chat_id: input.chatId,
    action: input.action,
  };
  // response 是服务端规范化后的采购助手 envelope，用于统一回填服务端快照与草稿。
  const response = await requestBuyerAssistantUpdate(body, { signal });
  return toBuyerAssistantSettings(response);
};

/** 聊天账号选择器读取非敏感账号摘要。 */
export const getAccountDetails = async (options?: RequestControlOptions): Promise<AccountDetail[]> => {
  // response 是账号摘要 transport DTO 集合，转换后只向聊天 UI 暴露非敏感字段。
  const response = await runContractRequest(/* signal 是本次聊天账号摘要请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/accounts/details', { signal }), options);
  return response.map(/* item 是当前待转换的账号摘要 DTO。 */ item => ({
    id: item.id,
    enabled: item.enabled,
    auto_confirm: item.auto_confirm,
    remark: item.remark,
    pause_duration: item.pause_duration,
    paused_until: item.paused_until,
    paused: item.paused,
    username: item.username,
    show_browser: item.show_browser,
    nickname: item.nickname,
    avatar_url: item.avatar_url,
    profile_error: item.profile_error,
  }));
};

/** 聊天运行提示读取账号连接状态索引。 */
export const getAccountRuntimeStatuses = async (options?: RequestControlOptions): Promise<Record<string, { /** 当前连接状态。 */ state: NonNullable<AccountDetail['runtime_state']>; /** 状态说明。 */ message?: string; /** 是否已连接。 */ connected: boolean; /** 连续失败次数。 */ failures: number; /** 最近更新时间。 */ updated_at: string }>> =>
  runContractRequest(/* signal 是本次聊天运行状态请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/accounts/runtime-status', { signal }), options);
export interface ChatSessionPage { /** sessions 表示聊天会话列表。 */ sessions: ChatSession[]; /** has_more 表示任一分页来源仍有更多数据。 */ has_more: boolean; /** next_cursor 表示下一平台页游标。 */ next_cursor?: number; /** next_stored_cursor 表示下一本地缓存页游标。 */ next_stored_cursor?: string; /** platform_has_more 表示平台联系人是否仍有下一页；旧响应缺失时回退 has_more。 */ platform_has_more?: boolean; /** stored_has_more 表示本地缓存联系人是否仍有下一页；旧响应缺失时回退 has_more。 */ stored_has_more?: boolean }

// getChatSessionPage 分页读取聊天会话。
export const getChatSessionPage = async (accountId: string, cursor?: number, options?: RequestControlOptions, refresh = false, storedCursor?: string): Promise<ChatSessionPage> => {
	// result 接口响应结果，用于当前 API 处理流程。
	const response = await runContractRequest(
    /* signal 是本次聊天会话分页请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/chat/sessions', {
      params: { query: { account_id: accountId, cursor, stored_cursor: storedCursor, refresh: refresh ? 1 : undefined } },
      signal,
    }),
		{ timeoutMs: refresh ? 60_000 : options?.timeoutMs, signal: options?.signal },
	);
	return response;
};

// getChatSessions 读取聊天会话列表。
export const getChatSessions = async (accountId: string, options?: RequestControlOptions): Promise<ChatSession[]> =>
	(await getChatSessionPage(accountId, undefined, options)).sessions;


/** 切换指定会话的自动回复/人工接管模式。 */
export const updateChatSessionReplyMode = async (
  accountId: string,
  chatId: string,
  mode: 'auto' | 'manual',
  options?: RequestControlOptions,
): Promise<OperationResponse> =>
  runContractRequest(
    /* signal 是本次会话模式切换请求的超时与取消控制信号。 */ signal => contractClient.PUT('/api/v1/chat/sessions/reply-mode', {
      body: { account_id: accountId, chat_id: chatId, mode },
      signal,
    }),
    options,
  );

/** 在本机隐藏指定会话并物理清空其展示消息。 */
export const deleteChatSession = async (accountId: string, chatId: string, options?: RequestControlOptions): Promise<OperationResponse> =>
  runContractRequest(/* signal 是本次会话删除请求的超时与取消控制信号。 */ signal => contractClient.DELETE('/api/v1/chat/sessions', {
    params: { query: { account_id: accountId, chat_id: chatId } },
    signal,
  }), options);

/** 判断未知值是否满足聊天消息展示模型的全部必填字段。 */
const isChatMessage = (value: unknown): value is ChatMessage => {
  if (!value || typeof value !== 'object') return false;
  // candidate 保存待验证的未知错误详情字段。
  const candidate = value as Record<string, unknown>;
  return typeof candidate.id === 'number' && typeof candidate.account_id === 'string' && typeof candidate.chat_id === 'string'
    && typeof candidate.message_key === 'string' && (candidate.direction === 'incoming' || candidate.direction === 'outgoing')
    && typeof candidate.sender_id === 'string' && typeof candidate.sender_name === 'string'
    && ['text', 'image', 'video', 'audio', 'item', 'system'].includes(String(candidate.message_type))
    && typeof candidate.content === 'string' && ['received', 'sending', 'sent', 'failed', 'uncertain'].includes(String(candidate.status))
    && typeof candidate.sent_at === 'number';
};

/** 从结果待确认错误中提取不可自动重试的外发消息。 */
export const uncertainOutgoingMessageFromError = (error: unknown): ChatMessage | undefined => {
	if (!(error instanceof ApiError) || !['chat_send_uncertain', 'chat_image_send_uncertain', 'chat_item_card_send_uncertain'].includes(error.code)) return undefined;
	// outgoingMessage 保存后端错误详情中的待确认消息 DTO。
	const outgoingMessage = error.details?.outgoing_message;
	if (!isChatMessage(outgoingMessage)) return undefined;
	return { ...outgoingMessage, status: 'uncertain' };
};

/** 从“远端已发送但状态收口失败”错误中提取不可重试的外发消息。 */
export const confirmedOutgoingMessageFromError = (error: unknown): ChatMessage | undefined => {
	if (!(error instanceof ApiError) || error.code !== 'chat_send_status_save_failed') return undefined;
  // outgoingMessage 保存后端统一错误详情中的 snake_case 消息 DTO。
  const outgoingMessage = error.details?.outgoing_message;
  if (!isChatMessage(outgoingMessage)) return undefined;
  return { ...outgoingMessage, status: 'sent' };
};

export interface ChatMessagePage {
	/** messages 表示聊天消息列表。 */ messages: ChatMessage[];
	/** has_more 表示是否存在更多数据。 */ has_more: boolean;
	/** next_cursor 表示下一页游标。 */ next_cursor?: number;
	/** session 表示会话。 */ session?: ChatSession;
}

// getChatMessagePage 分页读取聊天消息。
export const getChatMessagePage = async (accountId: string, chatId: string, cursor?: number, beforeId?: number, options?: RequestControlOptions): Promise<ChatMessagePage> => {
	// result 接口响应结果，用于当前 API 处理流程。
	const response = await runContractRequest(/* signal 是本次聊天消息分页请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/chat/messages', {
		params: { query: { account_id: accountId, chat_id: chatId, cursor, before_id: beforeId } },
		signal,
	}), options);
	return response;
};

// getChatMessages 读取聊天消息列表。
export const getChatMessages = async (accountId: string, chatId: string, beforeId?: number, options?: RequestControlOptions): Promise<ChatMessage[]> =>
	(await getChatMessagePage(accountId, chatId, undefined, beforeId, options)).messages;

/** 查询当前账号可复用的人工快捷回复。 */
export const getChatQuickReplies = async (accountId: string, options?: RequestControlOptions): Promise<ChatQuickReply[]> => {
  // response 保存契约客户端返回的快捷回复列表 DTO，随后转换为 feature UI 模型。
  const response = await runContractRequest(/* signal 是本次账号快捷回复查询的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/chat/quick-replies', {
    params: { query: { account_id: accountId } },
    signal,
  }), options);
  return response.quick_replies.map(/* reply 是当前待转换的快捷回复 DTO。 */ reply => ({
    id: reply.id,
    account_id: reply.account_id,
    content: reply.content,
    library_image_id: reply.library_image_id ?? 0,
    created_at: reply.created_at,
  }));
};

/** 为当前账号新增人工快捷回复。 */
export const createChatQuickReply = async (accountId: string, content: string, options?: RequestControlOptions): Promise<ChatQuickReply> => {
  // response 保存创建接口返回的快捷回复 DTO，转换后不向组件暴露生成类型。
  const response = await runContractRequest(/* signal 是本次新增快捷回复请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/chat/quick-replies', {
    body: { account_id: accountId, content },
    signal,
  }), options);
  return { id: response.id, account_id: response.account_id, content: response.content, library_image_id: response.library_image_id ?? 0, created_at: response.created_at };
};

/** 为当前账号新增图片快捷回复；图片来自当前用户图片库，发送时由服务端读取字节。 */
export const createChatImageQuickReply = async (accountId: string, libraryImageId: number, options?: RequestControlOptions): Promise<ChatQuickReply> => {
  // response 保存创建接口返回的快捷回复 DTO，转换后不向组件暴露生成类型。
  const response = await runContractRequest(/* signal 是本次新增图片快捷回复请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/chat/quick-replies', {
    body: { account_id: accountId, library_image_id: libraryImageId },
    signal,
  }), options);
  return { id: response.id, account_id: response.account_id, content: response.content, library_image_id: response.library_image_id ?? 0, created_at: response.created_at };
};

/** 删除当前账号下指定的人工快捷回复。 */
export const deleteChatQuickReply = async (accountId: string, quickReplyId: number, options?: RequestControlOptions): Promise<OperationResponse> =>
  runContractRequest(/* signal 是本次删除快捷回复请求的超时与取消控制信号。 */ signal => contractClient.DELETE('/api/v1/chat/quick-replies/{quick_reply_id}', {
    params: { path: { quick_reply_id: quickReplyId }, query: { account_id: accountId } },
    signal,
  }), options);

/** 查询当前账号下指定买家的完整备注；未填写时仍返回空内容。 */
export const getChatBuyerNote = async (accountId: string, buyerId: string, options?: RequestControlOptions): Promise<ChatBuyerNote> => {
  // response 保存契约客户端返回的买家备注 DTO，转换后由聊天 feature 管理。
  const response = await runContractRequest(/* signal 是本次买家备注查询的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/chat/buyer-notes/{buyer_id}', {
    params: { path: { buyer_id: buyerId }, query: { account_id: accountId } },
    signal,
  }), options);
  return { account_id: response.account_id, buyer_id: response.buyer_id, content: response.content, updated_at: response.updated_at };
};

/** 保存当前账号下指定买家的完整备注；空内容会清除已有备注。 */
export const saveChatBuyerNote = async (accountId: string, buyerId: string, content: string, options?: RequestControlOptions): Promise<ChatBuyerNote> => {
  // response 保存保存接口返回的最终买家备注 DTO。
  const response = await runContractRequest(/* signal 是本次买家备注保存请求的超时与取消控制信号。 */ signal => contractClient.PUT('/api/v1/chat/buyer-notes/{buyer_id}', {
    params: { path: { buyer_id: buyerId } },
    body: { account_id: accountId, content },
    signal,
  }), options);
  return { account_id: response.account_id, buyer_id: response.buyer_id, content: response.content, updated_at: response.updated_at };
};

// sendChatMessage 发送聊天文本消息。
export const sendChatMessage = async (input: {
  /** account_id 表示账号标识。 */ account_id: string; /** chat_id 表示聊天标识。 */ chat_id: string; /** peer_user_id 表示会话对端标识。 */ peer_user_id: string; /** peer_name 表示会话对端名称。 */ peer_name?: string;
  /** item_id 表示商品标识。 */ item_id?: string; /** item_title 表示商品标题。 */ item_title?: string; /** text 表示文本。 */ text: string;
}, options?: RequestControlOptions): Promise<{/** message 表示消息数据。 */ message: ChatMessage}> =>
  runContractRequest(/* signal 是本次聊天文本发送请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/chat/messages', { body: input, signal }), options);

// sendChatImage 发送聊天图片消息。
export const sendChatImage = async (input: {
  /** account_id 表示账号标识。 */ account_id: string; /** chat_id 表示聊天标识。 */ chat_id: string; /** peer_user_id 表示会话对端标识。 */ peer_user_id: string; /** peer_name 表示会话对端名称。 */ peer_name?: string;
  /** peer_avatar_url 表示会话对端头像地址。 */ peer_avatar_url?: string; /** item_id 表示商品标识。 */ item_id?: string; /** item_title 表示商品标题。 */ item_title?: string; /** image 表示图片数据。 */ image: File;
}, options?: RequestControlOptions): Promise<{/** message 表示消息数据。 */ message: ChatMessage}> => {
	// form 保存聊天图片的原生 multipart 请求体，浏览器负责生成正确的 boundary。
	const form = new FormData();
	form.set('account_id', input.account_id);
	form.set('chat_id', input.chat_id);
	form.set('peer_user_id', input.peer_user_id);
	form.set('image', input.image);
	// optionalFields 保存可空展示字段；仅提交非空值，防止 FormData 将 undefined 字符串化后污染聊天元数据。
	const optionalFields = [
		['peer_name', input.peer_name],
		['peer_avatar_url', input.peer_avatar_url],
		['item_id', input.item_id],
		['item_title', input.item_title],
	] as const;
	for (const /* fieldName 和 fieldValue 分别表示可选表单字段名称及其当前用户可见元数据。 */ [fieldName, fieldValue] of optionalFields) {
		if (fieldValue) form.set(fieldName, fieldValue);
	}
	return runContractRequest(/* signal 是本次聊天图片发送请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/chat/images', {
		// body 保持原生 FormData；共享契约层仅提供运行时类型适配，不定义业务传输 DTO。
		body: contractMultipartBody(form),
    signal,
  }), { timeoutMs: 120_000, ...options });
};

// sendChatLibraryImage 发送当前用户图片库中的图片；字节由服务端读取并复用手动上传相同的上传与宽高链路。
export const sendChatLibraryImage = async (input: {
  /** account_id 表示账号标识。 */ account_id: string; /** chat_id 表示聊天标识。 */ chat_id: string; /** peer_user_id 表示会话对端标识。 */ peer_user_id: string; /** library_image_id 表示图片库图片主键。 */ library_image_id: number;
  /** peer_name 表示会话对端名称。 */ peer_name?: string; /** peer_avatar_url 表示会话对端头像地址。 */ peer_avatar_url?: string; /** item_id 表示商品标识。 */ item_id?: string; /** item_title 表示商品标题。 */ item_title?: string;
}, options?: RequestControlOptions): Promise<{/** message 表示消息数据。 */ message: ChatMessage}> =>
	runContractRequest(/* signal 是本次图库图片发送请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/chat/library-images', { body: input, signal }), { timeoutMs: 120_000, ...options });

/** 查询当前个人会话中对方或当前账号的在售商品。 */
export const getChatItems = async (accountId: string, chatId: string, role: 'peer' | 'self', query: string, page: number, options?: RequestControlOptions): Promise<ChatItemPage> => {
	// response 是 OpenAPI 契约客户端返回的商品分页 DTO。
	const response = await runContractRequest(/* signal 是本次商品查询的超时与取消信号。 */ signal => contractClient.GET('/api/v1/chat/items', {
		params: { query: { account_id: accountId, chat_id: chatId, role, query: query || undefined, page } },
		signal,
	}), options);
	return {
		items: response.items.map(/* item 是当前待转换的商品 transport DTO。 */ item => ({ item_id: item.item_id, title: item.title, image_url: item.image_url, price: item.price, description: item.description })),
		page: response.page,
		has_more: response.has_more,
	};
};

/** 将列表中选定的商品快照发送到当前个人会话。 */
export const sendChatItemCard = async (accountId: string, chatId: string, item: ChatItem, options?: RequestControlOptions): Promise<{ /** message 是本地状态机返回的出站商品消息。 */ message: ChatMessage }> =>
	runContractRequest(/* signal 是本次商品卡片发送的超时与取消信号。 */ signal => contractClient.POST('/api/v1/chat/item-cards', {
		body: { account_id: accountId, chat_id: chatId, item: { item_id: item.item_id, title: item.title, image_url: item.image_url, price: item.price } },
		signal,
	}), options);

/** 向平台确认指定会话中的入站消息已读。 */
export const markChatRead = async (accountId: string, chatId: string, messageIDs: ChatReadReceipt[], options?: RequestControlOptions): Promise<OperationResponse> =>
	runContractRequest(/* signal 是本次聊天已读上报请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/chat/read', {
    body: { account_id: accountId, chat_id: chatId, message_ids: messageIDs.map(/* receipt 是当前待序列化的平台已读回执。 */ receipt => ({ messageId: receipt.messageId, sessionId: receipt.sessionId, cid: receipt.cid, conversationType: receipt.conversationType })) },
    signal,
  }), options);

/** 发起受频控、幂等与熔断保护的主动开聊首条消息请求。 */
export const startProactiveChat = async (
  /** input 是用户填写的主动开聊参数。 */
  input: ProactiveChatInput,
  /** options 是可选的超时与取消控制项。 */
  options?: RequestControlOptions,
): Promise<ProactiveChatResult> => {
  // sellerID 仅在非空时提交，留空时由服务端按需读取或回退解析。
  const sellerID = input.seller_id?.trim() || undefined;
  // response 是契约客户端返回的主动开聊响应 DTO。
  const response = await runContractRequest(
    /* signal 是本次主动开聊请求的取消控制信号。 */ signal => contractClient.POST('/api/v1/chat/proactive', {
      body: {
        account_id: input.account_id.trim(),
        item_id: input.item_id.trim(),
        ...(sellerID ? { seller_id: sellerID } : {}),
        request_key: input.request_key.trim(),
        text: input.text.trim(),
      },
      signal,
    }),
    { timeoutMs: 65_000, ...options },
  );
  return {
    id: response.id,
    account_id: response.account_id,
    item_id: response.item_id,
    seller_id: response.seller_id,
    chat_id: response.chat_id,
    request_key: response.request_key,
    status: response.status,
    reused: response.reused,
    idempotent_replay: response.idempotent_replay,
    message_key: response.message_key,
  };
};

/** 管理员手动解除指定账号的主动开聊风控熔断状态。 */
export const resetProactiveRiskBlock = async (
  /** accountId 是需要解除熔断的执行账号标识。 */
  accountId: string,
  /** options 是可选的超时与取消控制项。 */
  options?: RequestControlOptions,
): Promise<ProactiveRiskBlockResetResult> => {
  // response 是契约客户端返回的解除熔断统计 DTO。
  const response = await runContractRequest(
    /* signal 是本次解除熔断请求的取消控制信号。 */ signal => contractClient.POST('/api/v1/admin/chat/proactive/blocks/{account_id}/reset', {
      params: { path: { account_id: accountId.trim() } },
      signal,
    }),
    options,
  );
  return {
    account_id: response.account_id,
    cleared_count: response.cleared_count,
  };
};

/** 将主动开聊请求异常解析为脱敏的用户可读提示与恢复动作信息，避免视图层直接依赖共享 HTTP 异常类。 */
export const parseProactiveError = (
  /** error 是捕获到的请求异常。 */
  error: unknown,
  /** isAdmin 表示当前用户是否具备解除熔断权限。 */
  isAdmin: boolean,
): ProactiveFailureState => {
  if (error instanceof ApiError) {
    // details 保存统一错误包的可选详情对象。
    const details = error.details;
    // chatID 提取建会成功但发信失败时返回的会话标识。
    const chatID = typeof details?.chat_id === 'string' ? details.chat_id.trim() : '';
    // rawRetry 读取剩余冷却秒数。
    const rawRetry = details?.retry_after_seconds;
    // retryAfterSeconds 仅接受正整数秒数。
    const retryAfterSeconds = typeof rawRetry === 'number' && Number.isFinite(rawRetry) && rawRetry > 0
      ? Math.ceil(rawRetry)
      : 0;
    // errorKind 提取细分阻断类型。
    const errorKind = typeof details?.error_kind === 'string' ? details.error_kind.trim() : '';
    return {
      message: error.message || '主动开聊失败，请稍后重试',
      code: error.code,
      chatID,
      retryAfterSeconds,
      errorKind,
      canResetBlock: isAdmin && error.code === 'chat_proactive_risk_blocked',
    };
  }
  return {
    message: error instanceof Error ? error.message : '主动开聊失败，请稍后重试',
    code: '',
    chatID: '',
    retryAfterSeconds: 0,
    errorKind: '',
    canResetBlock: false,
  };
};
