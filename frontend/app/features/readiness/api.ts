// readiness 的 API 适配层；本文件是本 feature 唯一允许依赖共享契约客户端与传输 DTO 的位置，
// 页面、组件与 Hook 一律只消费同目录 types.ts 里的 UI 模型。
import { contractClient, runContractRequest } from '../../../shared/api-contract/client';
import type { AccountTransport } from '../../../shared/api-contract/accounts';
import type {
  ReadinessCheckItemTransport,
  ReadinessCheckRunRequestTransport,
  ReadinessCheckRunResponseTransport,
  ReadinessDraftDeliveryTemplateTransport,
  ReadinessDraftKeywordTransport,
  ReadinessDraftRequestTransport,
  ReadinessDraftResponseTransport,
  ReadinessSnapshotResponseTransport,
} from '../../../shared/api-contract/readiness';
import { ApiError, type RequestControlOptions } from '../../../shared/http/client';
import { objectFrom } from '../../../shared/http/contract';
import type {
  ReadinessAISettingsRow,
  ReadinessAccountOption,
  ReadinessCheckItem,
  ReadinessCheckRunResult,
  ReadinessDefaultReplyRow,
  ReadinessDraftDeliveryTemplate,
  ReadinessDraftKeyword,
  ReadinessDraftResult,
  ReadinessSnapshot,
} from './types';

// readinessStatusMessages 把本面板涉及的失败状态码映射为固定中文提示。
// 提示由前端固定给出，绝不回显上游原始报错文本、凭证、渠道配置或模型返回内容。
const readinessStatusMessages: Readonly<Record<number, string>> = {
  400: '请求参数无效，请检查勾选的检测项与输入内容后重试。',
  401: '登录状态已失效，请重新登录后再试。',
  403: '当前登录用户无权执行该操作。',
  404: '目标账号不存在或不属于当前登录用户，本次没有调用任何模型。',
  409: '当前账号的 AI 议价与固定规则改价配置冲突，请先在账号 AI 设置中调整。',
  500: '服务内部处理失败，请稍后重试。',
  502: 'AI 上游服务不可用，本次草拟未完成，请稍后重试。',
};

/**
 * toReadinessErrorMessage 把一次请求的失败原因转换为可直接展示的固定中文提示。
 * error 是本次请求抛出的未知失败原因；fallback 是状态码未登记时使用的兜底中文提示。
 * 返回值只可能是固定中文文案，因此调用方可以安全地直接展示，不需要再过滤上游原文。
 */
export const toReadinessErrorMessage = (error: unknown, fallback: string): string => {
  if (error instanceof ApiError) return readinessStatusMessages[error.status] ?? fallback;
  if (error instanceof Error && error.message.includes('取消')) return '请求已取消。';
  if (error instanceof Error && error.message.includes('超时')) return '请求超时，请稍后重试。';
  return fallback;
};

/**
 * isReadinessAbortError 判断失败原因是否来自调用方取消或请求超时。
 * Hook 用它让被取代的旧请求静默收口，避免过期请求把失败提示写进当前界面。
 */
export const isReadinessAbortError = (error: unknown): boolean =>
  error instanceof Error && (error.message.includes('取消') || error.message.includes('超时'));

/** toCheckItem 把单项自检结论的传输对象转换为 UI 模型；字段名换成页面语义，值不做任何重算。 */
export const toCheckItem = (dto: ReadinessCheckItemTransport): ReadinessCheckItem => ({
  key: dto.key,
  title: dto.title,
  group: dto.group,
  status: dto.status,
  blocking: dto.blocking,
  detail: dto.detail,
  actionKey: dto.action_key,
});

/** toSnapshot 把自检快照的传输对象转换为 UI 模型；时间保持 Unix 秒，由展示层负责格式化。 */
export const toSnapshot = (dto: ReadinessSnapshotResponseTransport): ReadinessSnapshot => ({
  generatedAt: dto.generated_at,
  ready: dto.ready,
  blockingCount: dto.blocking_count,
  warningCount: dto.warning_count,
  notRunCount: dto.not_run_count,
  checks: (Array.isArray(dto.checks) ? dto.checks : []).map(toCheckItem),
  categorySuggestions: Array.isArray(dto.category_suggestions) ? [...dto.category_suggestions] : [],
});

/** toCheckRunResult 把一次显式深度检测的传输对象转换为 UI 模型；单项失败保留在该项状态里。 */
export const toCheckRunResult = (dto: ReadinessCheckRunResponseTransport): ReadinessCheckRunResult => ({
  ranAt: dto.ran_at,
  checks: (Array.isArray(dto.checks) ? dto.checks : []).map(toCheckItem),
});

/** toDraftKeyword 把一条草拟关键词建议的传输对象转换为 UI 模型。 */
export const toDraftKeyword = (dto: ReadinessDraftKeywordTransport): ReadinessDraftKeyword => ({
  keyword: dto.keyword,
  reply: dto.reply,
});

/** toDraftDeliveryTemplate 把一套草拟发货模板的传输对象转换为 UI 模型；消息顺序保持模型给出的发送顺序。 */
export const toDraftDeliveryTemplate = (dto: ReadinessDraftDeliveryTemplateTransport): ReadinessDraftDeliveryTemplate => ({
  name: dto.name,
  messages: Array.isArray(dto.messages) ? [...dto.messages] : [],
});

/** toDraftResult 把草拟结果的传输对象转换为 UI 模型；既有配置事实与中文声明都原样保留，供页面强制确认与完整展示。 */
export const toDraftResult = (dto: ReadinessDraftResponseTransport): ReadinessDraftResult => ({
  category: dto.category,
  keywords: (Array.isArray(dto.keywords) ? dto.keywords : []).map(toDraftKeyword),
  defaultReply: dto.default_reply,
  existingDefaultReply: dto.existing_default_reply,
  deliveryTemplates: (Array.isArray(dto.delivery_templates) ? dto.delivery_templates : []).map(toDraftDeliveryTemplate),
  shopRules: dto.shop_rules,
  existingShopRules: dto.existing_shop_rules,
  notices: Array.isArray(dto.notices) ? [...dto.notices] : [],
});

/** toAccountOption 把非敏感账号传输对象转换为草拟账号下拉选项；只保留展示与可选性判断需要的字段，不引入任何凭证。 */
export const toAccountOption = (dto: AccountTransport): ReadinessAccountOption => ({
  id: dto.id,
  nickname: dto.nickname,
  username: dto.username,
  enabled: dto.enabled,
  hasCookie: dto.has_cookie,
});

/**
 * getReadinessSnapshot 读取开卖就绪自检的当前快照。
 * 该端点只读本地事实，零平台请求、零 AI token、零外部副作用；会耗 token 或有真实副作用的检查项恒为 not_run。
 * options 承载调用方的取消信号与超时；返回快照 UI 模型。
 */
export const getReadinessSnapshot = async (options?: RequestControlOptions): Promise<ReadinessSnapshot> => {
  // response 是快照接口返回的完整快照响应。
  const response = await runContractRequest(/* signal 控制快照读取的取消和超时。 */ signal => contractClient.GET('/api/v1/readiness/snapshot', { signal }), options);
  return toSnapshot(response);
};

/**
 * runReadinessChecks 用使用者勾选的动作键执行一次显式深度检测。
 * 只有本端点才会真正消耗 AI token 或产生外部副作用，因此调用方必须保证它由显式点击触发。
 * keys 是本次要执行的动作键；空集合在本地直接拦下且不发请求，因为服务端会返回 400 且不执行任何检查。
 */
export const runReadinessChecks = async (keys: string[], options?: RequestControlOptions): Promise<ReadinessCheckRunResult> => {
  // requestedKeys 是去除空白与重复后的动作键集合；顺序保持使用者勾选顺序。
  const requestedKeys = [...new Set(keys.map(/* key 是使用者勾选的单个动作键。 */ key => key.trim()).filter(/* key 是已去除空白的动作键。 */ key => key.length > 0))];
  if (requestedKeys.length === 0) throw new Error('请先勾选至少一项深度检测。');
  // request 是显式深度检测请求体；只提交动作键，不提交检查项标识。
  const request: ReadinessCheckRunRequestTransport = { keys: requestedKeys };
  // response 是本次实际执行的检查项结论；单项失败写进该项状态，不整体翻成失败。
  const response = await runContractRequest(/* signal 控制深度检测的取消和超时。 */ signal => contractClient.POST('/api/v1/readiness/checks', { body: request, signal }), options);
  return toCheckRunResult(response);
};

/**
 * createReadinessDraft 按主营品类调用一次 AI 草拟四类店铺话术建议。
 * 本端点只返回建议、不写入任何配置；账号不属于当前登录用户时服务端返回 404 且零模型调用。
 * cookieId 定位账号级配置归属；category 必须由使用者输入，本地聚合建议只能作预填。
 */
export const createReadinessDraft = async (cookieId: string, category: string, options?: RequestControlOptions): Promise<ReadinessDraftResult> => {
  // normalizedCookieID 是去除首尾空白后的账号标识。
  const normalizedCookieID = cookieId.trim();
  // normalizedCategory 是去除首尾空白后的主营品类文本。
  const normalizedCategory = category.trim();
  if (!normalizedCookieID) throw new Error('请先选择草拟使用的账号。');
  if (!normalizedCategory) throw new Error('请先填写主营品类。');
  // request 是草拟请求体；两个字段都由使用者给出，前端不填任何占位值。
  const request: ReadinessDraftRequestTransport = { cookie_id: normalizedCookieID, category: normalizedCategory };
  // response 是草拟结果；其中的既有配置事实用于页面强制显式确认覆盖。
  const response = await runContractRequest(/* signal 控制草拟请求的取消和超时。 */ signal => contractClient.POST('/api/v1/readiness/drafts', { body: request, signal }), options);
  return toDraftResult(response);
};

/** listReadinessAccountOptions 读取草拟账号下拉使用的非敏感账号摘要；账号归属仍由服务端按会话校验。 */
export const listReadinessAccountOptions = async (options?: RequestControlOptions): Promise<ReadinessAccountOption[]> => {
  // response 是账号详情列表接口返回的裸数组。
  const response = await runContractRequest(/* signal 控制账号摘要读取的取消和超时。 */ signal => contractClient.GET('/api/v1/accounts/details', { signal }), options);
  return (Array.isArray(response) ? response : []).map(toAccountOption);
};

/**
 * appendKeywordReply 向指定账号追加一条关键词回复规则。
 * 请求体刻意只提交单项字段且绝不包含批量键：服务端一旦读到批量键就会走事务全量覆盖，
 * 会把该账号已有的全部关键词规则删掉重建，因此这里只能追加。
 * cookieId 是账号标识；keyword 是触发关键词；reply 是文字回复正文。
 */
export const appendKeywordReply = async (cookieId: string, keyword: string, reply: string, options?: RequestControlOptions): Promise<void> => {
  // trigger 是去除首尾空白后的触发关键词。
  const trigger = keyword.trim();
  // replyText 是去除首尾空白后的文字回复正文。
  const replyText = reply.trim();
  if (!trigger) throw new Error('关键词不能为空。');
  if (!replyText) throw new Error('关键词回复内容不能为空。');
  // payload 是单项追加请求体；关联商品集合留空表示账号级回复，匹配模式固定为包含匹配。
  const payload = {
    keyword: trigger,
    expressions: [trigger],
    match_type: 'contains',
    reply: replyText,
    item_id: '',
    item_ids: [],
    type: 'text',
    image_url: '',
  };
  await runContractRequest(/* signal 控制关键词追加请求的取消和超时。 */ signal => contractClient.POST('/api/v1/reply-rules/{cid}/items', { params: { path: { cid: cookieId } }, body: payload as never, signal }), options);
};

/**
 * readAccountDefaultReply 读取指定账号当前已保存的默认回复整行事实。
 * 默认回复写入是整行覆盖，因此写入前必须先读回当前行，只替换正文后整行提交，
 * 否则会静默冲掉启用开关、单次回复开关与已配置的图片回复。
 */
export const readAccountDefaultReply = async (cookieId: string, options?: RequestControlOptions): Promise<ReadinessDefaultReplyRow> => {
  // response 是默认回复读取接口的原始响应，可能被历史包裹层包住。
  const response = await runContractRequest(/* signal 控制默认回复读取的取消和超时。 */ signal => contractClient.GET('/api/v1/default-replies/{cid}', { params: { path: { cid: cookieId } }, signal }), options) as unknown;
  // raw 是兼容直接对象与包裹对象后的默认回复行；账号未配置时服务端返回全零值。
  const raw = objectFrom<Record<string, unknown>>(response, ['data', 'result']) ?? {};
  return {
    enabled: raw.enabled === true,
    replyContent: typeof raw.reply_content === 'string' ? raw.reply_content : '',
    replyImageUrl: typeof raw.reply_image_url === 'string' ? raw.reply_image_url : '',
    replyLibraryImageId: typeof raw.reply_library_image_id === 'number' ? raw.reply_library_image_id : 0,
    replyOnce: raw.reply_once === true,
  };
};

/**
 * saveAccountDefaultReply 把草拟的默认回复写入指定账号。
 * 写入前先读回当前整行，只替换回复正文，其余字段按当前值显式提交，避免覆盖语义冲掉同行其它配置。
 * cookieId 是账号标识；replyContent 是使用者已确认写入的默认回复正文。
 */
export const saveAccountDefaultReply = async (cookieId: string, replyContent: string, options?: RequestControlOptions): Promise<void> => {
  // current 是该账号当前已保存的默认回复整行，作为整行覆盖的基底。
  const current = await readAccountDefaultReply(cookieId, options);
  // payload 是整行提交体；图片地址与图片库主键互斥，引用图片库时必须清空图片地址。
  const payload = {
    enabled: current.enabled,
    reply_content: replyContent,
    reply_image_url: current.replyLibraryImageId > 0 ? '' : current.replyImageUrl,
    reply_library_image_id: current.replyLibraryImageId,
    reply_once: current.replyOnce,
  };
  await runContractRequest(/* signal 控制默认回复写入的取消和超时。 */ signal => contractClient.PUT('/api/v1/default-replies/{cid}', { params: { path: { cid: cookieId } }, body: payload as never, signal }), options);
};

/**
 * createReadinessDeliveryTemplate 把一套草拟发货模板写入当前登录用户名下。
 * 发货模板是用户级归属而不是账号级归属，因此它不会只属于本次草拟所选账号，页面必须如实告知使用者。
 * template 是使用者已勾选的那套模板建议。
 */
export const createReadinessDeliveryTemplate = async (template: ReadinessDraftDeliveryTemplate, options?: RequestControlOptions): Promise<void> => {
  // payload 是发货模板创建请求体；消息按模型给出的顺序逐条提交，模板名称无唯一约束因此允许与已有模板重名。
  const payload = {
    name: template.name,
    enabled: true,
    messages: template.messages.map(/* content 是按顺序发送的单条消息正文。 */ content => ({ content })),
  };
  await runContractRequest(/* signal 控制发货模板创建请求的取消和超时。 */ signal => contractClient.POST('/api/v1/delivery-templates', { body: payload as never, signal }), options);
};

/**
 * readAccountAISettings 读取指定账号当前已保存的 AI 回复设置整行事实。
 * 店铺规则写入是整行覆盖，会冲掉同行的折扣上限、预算护栏与工作模式，
 * 因此写入前必须先读回当前整行，只替换自定义提示词后整行提交。
 */
export const readAccountAISettings = async (cookieId: string, options?: RequestControlOptions): Promise<ReadinessAISettingsRow> => {
  // response 是账号 AI 设置读取接口的原始响应，可能被历史包裹层包住。
  const response = await runContractRequest(/* signal 控制账号 AI 设置读取的取消和超时。 */ signal => contractClient.GET('/api/v1/settings/ai-reply/{cookie_id}', { params: { path: { cookie_id: cookieId } }, signal }), options) as unknown;
  // raw 是兼容直接对象与包裹对象后的设置行；账号从未保存过配置时服务端返回默认值。
  const raw = objectFrom<Record<string, unknown>>(response, ['data', 'result']) ?? {};
  return {
    aiEnabled: raw.ai_enabled === true,
    autoAdjustPriceEnabled: raw.auto_adjust_price_enabled === true,
    reversePriceEnabled: raw.reverse_price_enabled === true,
    maxDiscountPercent: typeof raw.max_discount_percent === 'number' ? raw.max_discount_percent : 10,
    maxDiscountAmount: typeof raw.max_discount_amount === 'number' ? raw.max_discount_amount : 100,
    maxBargainRounds: typeof raw.max_bargain_rounds === 'number' ? raw.max_bargain_rounds : 3,
    maxCompletionTokens: typeof raw.max_completion_tokens === 'number' ? raw.max_completion_tokens : 0,
    customPrompts: typeof raw.custom_prompts === 'string' ? raw.custom_prompts : '',
    aiMode: raw.ai_mode === 'full_service' ? 'full_service' : 'bargain_only',
    salesStrategy: raw.sales_strategy === 'smart_sales' ? 'smart_sales' : 'standard',
    maxCallsPerChat: typeof raw.max_calls_per_chat === 'number' ? raw.max_calls_per_chat : 0,
    maxCallsPerMessage: typeof raw.max_calls_per_message === 'number' ? raw.max_calls_per_message : 0,
    maxDurationMsPerChat: typeof raw.max_duration_ms_per_chat === 'number' ? raw.max_duration_ms_per_chat : 0,
    maxDurationMsPerMessage: typeof raw.max_duration_ms_per_message === 'number' ? raw.max_duration_ms_per_message : 0,
  };
};

/**
 * saveAccountShopRules 把草拟的店铺规则写入指定账号的自定义提示词。
 * 写入前先读回当前整行，只替换自定义提示词，其余字段按当前值显式提交；
 * 省略可选字段会被服务端解释为沿用旧值，显式提交当前值可避免旧响应把已开启的开关静默关闭。
 * cookieId 是账号标识；shopRules 是使用者已确认覆盖的店铺规则正文。
 */
export const saveAccountShopRules = async (cookieId: string, shopRules: string, options?: RequestControlOptions): Promise<void> => {
  // current 是该账号当前已保存的 AI 回复设置整行，作为整行覆盖的基底。
  const current = await readAccountAISettings(cookieId, options);
  // payload 是整行提交体；十四个字段全部显式给出，不依赖服务端的省略保留语义。
  const payload = {
    ai_enabled: current.aiEnabled,
    auto_adjust_price_enabled: current.autoAdjustPriceEnabled,
    reverse_price_enabled: current.reversePriceEnabled,
    max_discount_percent: current.maxDiscountPercent,
    max_discount_amount: current.maxDiscountAmount,
    max_bargain_rounds: current.maxBargainRounds,
    max_completion_tokens: current.maxCompletionTokens,
    custom_prompts: shopRules,
    ai_mode: current.aiMode,
    sales_strategy: current.salesStrategy,
    max_calls_per_chat: current.maxCallsPerChat,
    max_calls_per_message: current.maxCallsPerMessage,
    max_duration_ms_per_chat: current.maxDurationMsPerChat,
    max_duration_ms_per_message: current.maxDurationMsPerMessage,
  };
  await runContractRequest(/* signal 控制店铺规则写入的取消和超时。 */ signal => contractClient.PUT('/api/v1/settings/ai-reply/{cookie_id}', { params: { path: { cookie_id: cookieId } }, body: payload as never, signal }), options);
};
