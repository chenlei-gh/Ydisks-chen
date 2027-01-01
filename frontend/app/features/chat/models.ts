// models 保存本 feature adapter 输出的 UI 模型；这些模型不直接代表 HTTP DTO。
/** 由当前 feature adapter 归一后的 AccountDetail UI 模型；不直接暴露 HTTP DTO。 */
export interface AccountDetail {
  /** 闲鱼账号稳定标识。 */
  id: string;
  /** 账号是否已配置平台凭证；摘要接口只返回状态，不返回 Cookie 明文。 */
  cookie_configured?: boolean;
  /** 账号是否允许运行。 */
  enabled: boolean;
  /** 是否自动确认订单。 */
  auto_confirm: boolean;
  /** 用户为账号设置的备注。 */
  remark?: string;
  /** 自动回复暂停时长，单位为分钟。 */
  pause_duration?: number;
  /** 暂停结束时间的 Unix 秒。 */
  paused_until?: number;
  /** 当前是否处于暂停状态。 */
  paused?: boolean;
  // 登录信息
  /** 用于密码登录的闲鱼用户名。 */
  username?: string;
  /** 是否已保存密码登录秘密；摘要接口只返回状态，不返回密码明文。 */
  login_password_configured?: boolean;
  /** 是否在密码登录时显示浏览器。 */
  show_browser?: boolean;
  // Frontend helpers
  /** 平台账号昵称。 */
  nickname?: string;
  /** 平台账号头像地址。 */
  avatar_url?: string;
  /** 资料刷新失败时的说明。 */
  profile_error?: string;
  /** 当前账号运行状态。 */
  runtime_state?: 'starting' | 'connecting' | 'online' | 'reconnecting' | 'auth_expired' | 'verification_required' | 'runtime_conflict' | 'error' | 'stopped' | 'disabled';
  /** 当前运行状态的用户可见说明。 */
  runtime_message?: string;
  /** 当前运行实例是否已连接。 */
  runtime_connected?: boolean;
  /** 运行状态快照的更新时间。 */
  runtime_updated_at?: string;
  // AI设置
  /** 是否启用账号 AI 回复。 */
  ai_enabled?: boolean;
  /** 允许的最大折扣比例。 */
  max_discount_percent?: number;
  /** 允许的最大折扣金额。 */
  max_discount_amount?: number;
  /** 允许的最大砍价轮次。 */
  max_bargain_rounds?: number;
  /** 账号自定义提示词。 */
  custom_prompts?: string;
	// 账号级计划任务
	/** 是否启用自动评价。 */
	auto_rate_enabled?: boolean;
	/** 自动评价使用的文案。 */
	rate_content?: string;
	/** 是否启用每日擦亮。 */
	auto_polish_enabled?: boolean;
	/** 每日擦亮执行时间。 */
	polish_time?: string;
	/** 最近一次自动评价扫描时间。 */
	last_rate_scan_at?: number;
	/** 最近一次擦亮日期。 */
	last_polish_date?: string;
	/** 最近一次擦亮时间。 */
	last_polish_at?: number;
}

/** 买家侧采购助手的服务端生命周期状态。 */
export type BuyerAssistantStatus = 'active' | 'paused' | 'completed' | 'stopped';

/** 采购助手支持的用户动作；save 会同时提交完整表单草稿。 */
export type BuyerAssistantAction = 'save' | 'pause' | 'resume' | 'handoff';

/** 买家侧采购助手的只读 UI 快照，字段已由 feature adapter 转为 camelCase。 */
export interface BuyerAssistantSettings {
  /** 数据库中是否已有用户显式保存的配置。 */
  configured: boolean;
  /** 当前自动跟进生命周期状态。 */
  status: BuyerAssistantStatus;
  /** 暂停或结束原因代码；空串表示没有需要展示的原因。 */
  pauseReason: string;
  /** 用户设置的采购跟进目标。 */
  goalPrompt: string;
  /** 用户设置的重点关注事项。 */
  focusPoints: string;
  /** 仅供本地安全阀使用的心理预算上限，单位为分，绝不直接渲染到面板。 */
  budgetCents: number;
  /** 是否允许 AI 主动询问商品细节。 */
  allowInquiry: boolean;
  /** 是否允许 AI 在心理预算内主动出价。 */
  allowOffer: boolean;
  /** 自动文字跟进允许的最大轮次。 */
  maxRounds: number;
  /** 已成功发送的 AI 文字跟进轮次。 */
  usedRounds: number;
  /** 两次 AI 回复之间的最小间隔，单位为毫秒。 */
  minIntervalMs: number;
  /** 配置有效期的截止 Unix 秒；零值表示未提供有效截止时间。 */
  expiresAtUnix: number;
  /** 最近识别到的卖家报价，单位为分。 */
  quotedPriceCents: number;
  /** 已确认的商品事实；适配器把缺省或 null 归一为空数组。 */
  confirmedFacts: string[];
  /** 当前采购跟进阶段的摘要。 */
  summary: string;
  /** 最近一次成功发送 AI 回复的 Unix 毫秒时间。 */
  lastReplyAtMs: number;
  /** 配置代数，用于识别服务端配置更新顺序。 */
  generation: number;
}

/** 采购助手可编辑表单草稿；预算使用元、最小间隔使用秒以便用户输入。 */
export interface BuyerAssistantDraft {
  /** 用户正在编辑的采购跟进目标。 */
  goalPrompt: string;
  /** 用户正在编辑的重点关注事项。 */
  focusPoints: string;
  /** 心理预算的元单位输入文本；空串代表不限预算，保存时换算为分。 */
  budgetYuan: string;
  /** 是否允许 AI 主动询问商品细节。 */
  allowInquiry: boolean;
  /** 是否允许 AI 在心理预算内主动出价。 */
  allowOffer: boolean;
  /** 自动文字跟进允许的最大轮次。 */
  maxRounds: number;
  /** 两次 AI 回复之间的最小间隔，UI 使用秒，保存时精确换算为毫秒。 */
  minIntervalSeconds: number;
  /** 本次保存生效的有效期小时数。 */
  ttlHours: number;
  /** 是否在本次 save 中清空既有跟进进度；服务端回填后始终复位为 false。 */
  resetProgress: boolean;
}

/** 由当前 feature adapter 归一后的 ChatSession UI 模型；不直接暴露 HTTP DTO。 */
export interface ChatSession {
	/** 账号稳定标识。 */
	account_id: string;
	/** 会话稳定标识。 */
	chat_id: string;
	/** 当前账号之外的会话对端平台标识。 */
	peer_user_id: string;
	/** 会话对端昵称。 */
	peer_name: string;
	/** 会话对端头像地址。 */
	peer_avatar_url?: string;
	/** 当前账号在角色商品中的身份；旧会话尚未识别时为 unknown。 */
	account_role?: 'seller' | 'buyer' | 'unknown';
	/** 当前会话的自动回复模式；manual 表示人工接管。 */
	auto_reply_mode?: 'auto' | 'manual';
	/** 已确认的买家平台标识。 */
	buyer_user_id?: string;
	/** 已确认的卖家平台标识。 */
	seller_user_id?: string;
	/** 角色结论绑定的商品标识。 */
	role_item_id?: string;
	/** 角色结论的非敏感证据来源。 */
	role_source?: string;
	/** 会话关联商品标识。 */
	item_id?: string;
	/** 会话关联商品标题。 */
	item_title?: string;
	/** 会话关联商品主图的公开地址。 */
	item_image_url?: string;
	/** 最近一条消息内容。 */
	last_message: string;
	/** 最近一条消息的 Unix 秒时间戳。 */
	last_message_at: number;
	/** 未读消息数量。 */
	unread_count: number;
}

/** 由当前 feature adapter 归一后的 ChatMessage UI 模型；不直接暴露 HTTP DTO。 */
export interface ChatMessage {
	/** 消息数据库主键。 */
	id: number;
	/** 消息所属账号标识。 */
	account_id: string;
	/** 消息所属会话标识。 */
	chat_id: string;
	/** 平台消息去重键。 */
	message_key: string;
	/** 消息方向。 */
	direction: 'incoming' | 'outgoing';
	/** 发送者平台标识。 */
	sender_id: string;
	/** 发送者名称。 */
	sender_name: string;
	/** 消息类型；item 表示规范 JSON 商品卡片，system 表示平台通知或交易卡片。 */
	message_type: 'text' | 'image' | 'video' | 'audio' | 'item' | 'system';
	/** 消息正文或媒体地址。 */
	content: string;
	/** 语音消息的秒级时长；非语音或平台未提供时省略。 */
	media_duration?: number;
	/** 消息发送状态。 */
	status: 'received' | 'sending' | 'sent' | 'failed' | 'uncertain';
	/** 平台已读状态；旧消息可能没有该字段。 */
	read_status?: number;
	/** 平台确认已读的 Unix 秒时间戳；未确认时省略。 */
	read_at?: number;
	/** 消息发送时间的 Unix 秒。 */
	sent_at: number;
}

/** 由 chat feature adapter 归一化的个人会话商品快照。 */
export interface ChatItem {
	/** 闲鱼商品稳定标识。 */
	item_id: string;
	/** 商品标题。 */
	title: string;
	/** 商品主图的 HTTP(S) 地址。 */
	image_url: string;
	/** 不含货币符号的平台价格文本。 */
	price: string;
	/** 只用于选择列表的可选商品摘要。 */
	description?: string;
}

/** 聊天商品分页的 feature UI 模型。 */
export interface ChatItemPage {
	/** 当前页商品。 */
	items: ChatItem[];
	/** 从 1 开始的当前页码。 */
	page: number;
	/** 是否还有下一页。 */
	has_more: boolean;
}

/** 由当前 feature adapter 归一后的账号级快捷回复 UI 模型；不直接暴露 HTTP DTO。 */
export interface ChatQuickReply {
  /** 快捷回复稳定标识，用于 React 列表和删除请求。 */
  id: number;
  /** 快捷回复所属的闲鱼账号标识。 */
  account_id: string;
  /** 用户点击发送时提交到当前会话的文本模板；图片快捷回复为空串。 */
  content: string;
  /** 图片快捷回复引用的图片库图片主键；0 表示文字快捷回复。 */
  library_image_id: number;
  /** 快捷回复创建的 Unix 秒时间戳。 */
  created_at: number;
}

/** 由当前 feature adapter 归一后的买家备注 UI 模型；备注按账号与买家 ID 隔离。 */
export interface ChatBuyerNote {
  /** 备注所属的闲鱼账号标识。 */
  account_id: string;
  /** 备注所属的稳定平台买家标识。 */
  buyer_id: string;
  /** 完整备注正文；空字符串表示尚未填写。 */
  content: string;
  /** 最近保存的 Unix 秒时间戳；空备注保持零值。 */
  updated_at: number;
}

/** 简单资源创建接口的数值主键响应。 */
/** 由当前 feature adapter 归一后的 MutationIDResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface MutationIDResponse {
  /** 资源创建是否完成。 */
  success: boolean;
  /** 新资源数值主键。 */
  id: number;
}

/** 简单变更接口的统一成功响应。 */
/** 由当前 feature adapter 归一后的 OperationResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface OperationResponse {
  /** 操作是否完成。 */
  success: boolean;
  /** 可选的操作说明。 */
  message?: string;
  /** 操作完成后是否需要重新登录。 */
  requires_relogin?: boolean;
}

/** 主动开聊表单提交参数。 */
export interface ProactiveChatInput {
  /** 执行主动开聊的闲鱼账号标识。 */
  account_id: string;
  /** 目标闲鱼商品标识。 */
  item_id: string;
  /** 可选的目标卖家平台标识；留空时由服务端按需读取。 */
  seller_id?: string;
  /** 调用方幂等键，用于防止重复发送首条消息。 */
  request_key: string;
  /** 首条问候或询价文本。 */
  text: string;
}

/** 主动开聊成功或幂等回放后的 UI 结果模型。 */
export interface ProactiveChatResult {
  /** 持久化审计记录主键。 */
  id: number;
  /** 执行账号标识。 */
  account_id: string;
  /** 目标商品标识。 */
  item_id: string;
  /** 目标卖家标识。 */
  seller_id: string;
  /** 复用或新建的会话标识。 */
  chat_id: string;
  /** 本次请求的幂等键。 */
  request_key: string;
  /** 服务端外联记录状态。 */
  status: string;
  /** 是否复用了本地已有会话。 */
  reused: boolean;
  /** 是否命中既有幂等记录且未再次发信。 */
  idempotent_replay: boolean;
  /** 本地外发消息幂等键；未创建消息时为空。 */
  message_key?: string;
}

/** 管理员解除主动开聊风控熔断的结果模型。 */
export interface ProactiveRiskBlockResetResult {
  /** 被解除熔断的执行账号标识。 */
  account_id: string;
  /** 本次从 blocked_risk 切换为已解除的记录条数。 */
  cleared_count: number;
}

/** 主动开聊请求失败后展示给用户的结构化诊断信息。 */
export interface ProactiveFailureState {
  /** 可展示的错误说明。 */
  message: string;
  /** 服务端统一错误码（非 ApiError 时为空）。 */
  code: string;
  /** 会话已建立但后续失败时附带的会话标识。 */
  chatID: string;
  /** 限流或熔断时的剩余冷却秒数；无时为 0。 */
  retryAfterSeconds: number;
  /** 服务端脱敏后的阻断细分原因。 */
  errorKind: string;
  /** 当前错误为风控熔断且允许管理员发起解除。 */
  canResetBlock: boolean;
}
