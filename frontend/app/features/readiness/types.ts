// readiness 类型层只保存页面与 Hook 使用的 UI 模型；传输 DTO 只允许出现在同目录的 api.ts 中。

/** ReadinessCheckStatus 是单项自检结论的四种状态；not_run 只说明该项尚未执行且必须由显式动作端点触发。 */
export type ReadinessCheckStatus = 'pass' | 'warn' | 'fail' | 'not_run';

/** ReadinessCheckItem 是页面展示的单项自检结论。 */
export interface ReadinessCheckItem {
  /** key 是稳定的检查项标识，供显式动作端点引用。 */
  key: string;
  /** title 是可直接展示的中文检查项名称。 */
  title: string;
  /** group 是中文分组名称，用于把检查项按业务域聚合展示。 */
  group: string;
  /** status 是当前结论状态；not_run 说明该项耗 token 或有真实外部副作用，快照读取不会代为执行。 */
  status: ReadinessCheckStatus;
  /** blocking 为真且 status 为 fail 时才阻塞开卖；warn 与 not_run 都不阻塞。 */
  blocking: boolean;
  /** detail 是可直接展示的中文结论说明；契约保证其中不含任何凭证与上游原始报错文本。 */
  detail: string;
  /** actionKey 是触发该项深度检测的动作键；空串说明该项无需显式动作，页面不提供检测入口。 */
  actionKey: string;
}

/** ReadinessSnapshot 是页面展示的自检快照；读取快照不重跑任何检查，零平台请求、零 token、零外部副作用。 */
export interface ReadinessSnapshot {
  /** generatedAt 是快照生成时间，单位为 Unix 秒。 */
  generatedAt: number;
  /** ready 说明是否已具备开卖条件；只要存在 blocking 且 status 为 fail 的项就为假。 */
  ready: boolean;
  /** blockingCount 是阻塞开卖的检查项条数。 */
  blockingCount: number;
  /** warningCount 是存在隐患但不阻塞的检查项条数。 */
  warningCount: number;
  /** notRunCount 是尚未执行且需显式触发的检查项条数。 */
  notRunCount: number;
  /** checks 是全部检查项结论，顺序与接口返回一致。 */
  checks: ReadinessCheckItem[];
  /** categorySuggestions 是本地聚合出的主营品类预填建议；只是预填，页面不得把它当作事实直接提交。 */
  categorySuggestions: string[];
}

/** ReadinessCheckRunResult 是一次显式深度检测的结果；单项失败写进该项状态，不把已得结果整体翻成失败。 */
export interface ReadinessCheckRunResult {
  /** ranAt 是本次执行时间，单位为 Unix 秒。 */
  ranAt: number;
  /** checks 是本次实际执行的检查项结论，不包含未请求的检查项。 */
  checks: ReadinessCheckItem[];
}

/** ReadinessDraftKeyword 是一条草拟的关键词回复建议。 */
export interface ReadinessDraftKeyword {
  /** keyword 是触发关键词文本。 */
  keyword: string;
  /** reply 是建议的回复内容。 */
  reply: string;
}

/** ReadinessDraftDeliveryTemplate 是一套草拟的发货模板建议。 */
export interface ReadinessDraftDeliveryTemplate {
  /** name 是模板名称。 */
  name: string;
  /** messages 是按顺序发送的消息正文。 */
  messages: string[];
}

/** ReadinessDraftResult 是 AI 草拟结果；只包含建议，不写入任何配置。 */
export interface ReadinessDraftResult {
  /** category 是本次草拟实际使用的主营品类。 */
  category: string;
  /** keywords 是草拟的关键词回复建议。 */
  keywords: ReadinessDraftKeyword[];
  /** defaultReply 是草拟的默认回复内容。 */
  defaultReply: string;
  /** existingDefaultReply 是当前已配置的默认回复；空串说明未配置，非空时页面必须展示并强制显式确认覆盖。 */
  existingDefaultReply: string;
  /** deliveryTemplates 是草拟的发货模板建议。 */
  deliveryTemplates: ReadinessDraftDeliveryTemplate[];
  /** shopRules 是草拟的店铺规则内容，对应账号 AI 回复设置里的自定义提示词。 */
  shopRules: string;
  /** existingShopRules 是当前已配置的店铺规则；空串说明未配置，非空时页面必须展示并强制显式确认覆盖。 */
  existingShopRules: string;
  /** notices 是必须全部展示给使用者的中文声明；页面不得因为结果看似成功而隐藏任何一条。 */
  notices: string[];
}

/** ReadinessAccountOption 是草拟账号下拉使用的非敏感账号摘要。 */
export interface ReadinessAccountOption {
  /** id 是账号标识，草拟请求按它定位账号级配置。 */
  id: string;
  /** nickname 是账号昵称，用于下拉展示。 */
  nickname: string;
  /** username 是账号登录名，昵称为空时作为展示兜底。 */
  username: string;
  /** enabled 说明账号是否处于启用状态。 */
  enabled: boolean;
  /** hasCookie 说明账号是否持有有效凭证；没有凭证的账号不进入可选列表。 */
  hasCookie: boolean;
}

/** ReadinessCheckGroupView 是按分组聚合后的检查项展示单元。 */
export interface ReadinessCheckGroupView {
  /** group 是中文分组名称。 */
  group: string;
  /** items 是该分组下的检查项结论，保持接口返回顺序。 */
  items: ReadinessCheckItem[];
}

/** ReadinessTally 是按契约规则从检查项列表统计出的四项就绪读数；规则与服务端 summarize 完全一致。 */
export interface ReadinessTally {
  /** ready 说明是否已具备开卖条件；只要存在 blocking 且 status 为 fail 的项就为假。 */
  ready: boolean;
  /** blockingCount 是 blocking 且 status 为 fail 的检查项条数。 */
  blockingCount: number;
  /** warningCount 是 status 为 warn 的检查项条数。 */
  warningCount: number;
  /** notRunCount 是 status 为 not_run 的检查项条数。 */
  notRunCount: number;
}

/** ReadinessDefaultReplyRow 是默认回复写入前必须读回的整行事实；写入是整行覆盖，缺字段会静默冲掉同行其它配置。 */
export interface ReadinessDefaultReplyRow {
  /** enabled 说明当前账号是否已启用默认回复；写入时必须原样回填，不能因为本次只改正文而改变它。 */
  enabled: boolean;
  /** replyContent 是当前已保存的默认回复正文，仅用于展示对比，写入时由草拟内容整体替换。 */
  replyContent: string;
  /** replyImageUrl 是当前已保存的图片回复地址；与图片库主键互斥，引用图片库时必须清空它。 */
  replyImageUrl: string;
  /** replyLibraryImageId 是当前引用的图片库图片主键；0 表示未使用图片库。 */
  replyLibraryImageId: number;
  /** replyOnce 说明同一聊天是否只发送一次默认回复；写入时必须原样回填。 */
  replyOnce: boolean;
}

/** ReadinessAISettingsRow 是店铺规则写入前必须读回的账号 AI 回复设置整行事实；店铺规则写入是整行覆盖。 */
export interface ReadinessAISettingsRow {
  /** aiEnabled 是账号 AI 自动回复开关。 */
  aiEnabled: boolean;
  /** autoAdjustPriceEnabled 是把 AI 有效报价自动应用到待付款订单的开关；它必须与 aiEnabled 同时为真。 */
  autoAdjustPriceEnabled: boolean;
  /** reversePriceEnabled 是先拍后砍的反向自动改订单价开关；写入时必须显式回填，否则会被静默关闭。 */
  reversePriceEnabled: boolean;
  /** maxDiscountPercent 是允许自动接受的最大折扣百分比，取值范围 0 到 100。 */
  maxDiscountPercent: number;
  /** maxDiscountAmount 是允许自动让价的最大金额，单位为元。 */
  maxDiscountAmount: number;
  /** maxBargainRounds 是自动砍价允许的最大轮次。 */
  maxBargainRounds: number;
  /** maxCompletionTokens 是账号级最大输出 Token 数；0 表示不设置应用层上限。 */
  maxCompletionTokens: number;
  /** customPrompts 是当前已保存的自定义提示词，也就是店铺规则；写入时由草拟内容整体替换。 */
  customPrompts: string;
  /** aiMode 是 AI 工作模式；bargain_only 只议价，full_service 提供完整客服。 */
  aiMode: 'bargain_only' | 'full_service';
  /** salesStrategy 是账号对话策略；写入店铺规则时必须原样回填，避免整行覆盖把 smart_sales 静默重置为 standard。 */
  salesStrategy: 'standard' | 'smart_sales';
  /** maxCallsPerChat 是单会话允许的模型调用次数上限；0 表示不限制。 */
  maxCallsPerChat: number;
  /** maxCallsPerMessage 是单条买家消息允许的模型调用次数上限；0 表示不限制。 */
  maxCallsPerMessage: number;
  /** maxDurationMsPerChat 是单会话允许的累计模型耗时上限，单位为毫秒；0 表示不限制。 */
  maxDurationMsPerChat: number;
  /** maxDurationMsPerMessage 是单条买家消息允许的累计模型耗时上限，单位为毫秒；0 表示不限制。 */
  maxDurationMsPerMessage: number;
}

/** ReadinessWriteKind 标识一次写入动作的目标类别。 */
export type ReadinessWriteKind = 'keyword' | 'default_reply' | 'delivery_template' | 'shop_rules';

/** ReadinessWriteOutcome 记录一次写入动作的最终结果，供页面逐条展示。 */
export interface ReadinessWriteOutcome {
  /** kind 是本次写入的目标类别。 */
  kind: ReadinessWriteKind;
  /** index 是同类建议中的序号；关键词与发货模板按序号定位，默认回复与店铺规则固定为 0。 */
  index: number;
  /** label 是可直接展示的中文条目名称。 */
  label: string;
  /** succeeded 说明本次写入是否成功。 */
  succeeded: boolean;
  /** message 是可直接展示的中文结果说明；失败时是固定中文文案，不含上游原始报错。 */
  message: string;
}

/** ReadinessDraftSelection 保存使用者当前勾选的待写入条目；任何条目都不得默认勾选。 */
export interface ReadinessDraftSelection {
  /** keywordIndexes 是已勾选的关键词建议序号集合。 */
  keywordIndexes: number[];
  /** defaultReply 说明是否勾选写入草拟的默认回复。 */
  defaultReply: boolean;
  /** deliveryTemplateIndexes 是已勾选的发货模板建议序号集合。 */
  deliveryTemplateIndexes: number[];
  /** shopRules 说明是否勾选写入草拟的店铺规则。 */
  shopRules: boolean;
}

/** ReadinessOverwriteConfirmation 保存两项覆盖写入的显式确认状态；确认框不得默认勾选。 */
export interface ReadinessOverwriteConfirmation {
  /** defaultReply 说明使用者是否已确认覆盖当前默认回复。 */
  defaultReply: boolean;
  /** shopRules 说明使用者是否已确认覆盖当前店铺规则。 */
  shopRules: boolean;
}

/** emptyReadinessSelection 返回全未勾选的初始选择状态，保证草拟结果到达后不会有任何条目被默认选中。 */
export const emptyReadinessSelection = (): ReadinessDraftSelection => ({
  keywordIndexes: [],
  defaultReply: false,
  deliveryTemplateIndexes: [],
  shopRules: false,
});

/** emptyReadinessOverwriteConfirmation 返回全未确认的初始覆盖确认状态，覆盖写入必须由使用者显式勾选。 */
export const emptyReadinessOverwriteConfirmation = (): ReadinessOverwriteConfirmation => ({
  defaultReply: false,
  shopRules: false,
});
