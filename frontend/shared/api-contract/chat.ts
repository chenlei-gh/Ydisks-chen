// chat 只公开 OpenAPI 生成的聊天传输类型与请求；聊天状态模型属于 chat feature。
import { contractClient, runContractRequest, type ContractRequestOptions } from './client';
import type { components } from './generated/schema';

/** ChatMessageTransport 表示生成的单条聊天消息。 */
export type ChatMessageTransport = components['schemas']['ChatMessage'];
/** ChatSessionTransport 表示生成的聊天会话摘要。 */
export type ChatSessionTransport = components['schemas']['ChatSession'];
/** ChatWebSocketTransport 表示生成的 WebSocket 事件联合。 */
export type ChatWebSocketTransport = components['schemas']['ChatWebSocketEvent'];
/** BuyerAssistantTransport 是后端返回的买家侧采购助手 snake_case 传输模型。 */
export type BuyerAssistantTransport = components['schemas']['BuyerAssistantDTO'];
/** BuyerAssistantEnvelopeTransport 同时携带是否已显式配置与采购助手当前快照。 */
export type BuyerAssistantEnvelopeTransport = components['schemas']['BuyerAssistantEnvelope'];
/** BuyerAssistantSaveTransport 是保存、暂停、恢复和人工接管共用的传输请求体。 */
export type BuyerAssistantSaveTransport = components['schemas']['BuyerAssistantSaveRequest'];

/** 按账号与会话读取采购助手配置，外部取消信号由共享请求运行时统一接管。 */
export const requestBuyerAssistant = (
  /** accountId 是采购助手所属的闲鱼账号标识。 */
  accountId: string,
  /** chatId 是买家与卖家之间的平台会话标识。 */
  chatId: string,
  /** options 携带请求取消、超时和登录态控制选项。 */
  options?: ContractRequestOptions,
): Promise<BuyerAssistantEnvelopeTransport> => runContractRequest(
  /* signal 是共享请求运行时合并超时与外部取消后的信号。 */ signal => contractClient.GET('/api/v1/chat/buyer-assistant', {
    params: { query: { account_id: accountId, chat_id: chatId } },
    signal,
  }),
  options,
);

/** 提交采购助手动作；保存动作的配置字段由调用方在 transport 请求体中给出。 */
export const requestBuyerAssistantUpdate = (
  /** body 是账号、会话、动作及可选保存配置组成的 snake_case 请求体。 */
  body: BuyerAssistantSaveTransport,
  /** options 携带请求取消、超时和登录态控制选项。 */
  options?: ContractRequestOptions,
): Promise<BuyerAssistantEnvelopeTransport> => runContractRequest(
  /* signal 是共享请求运行时合并超时与外部取消后的信号。 */ signal => contractClient.PUT('/api/v1/chat/buyer-assistant', { body, signal }),
  options,
);
