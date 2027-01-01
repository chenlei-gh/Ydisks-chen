/** RecoveryLedgerStatusFilter 是账本列表接口支持的筛选取值。 */
export type RecoveryLedgerStatusFilter =
  | 'attention'
  | 'all'
  | 'pending'
  | 'processing'
  | 'sending'
  | 'sent'
  | 'skipped'
  | 'superseded'
  | 'failed'
  | 'uncertain'
  | 'needs_review';

/** RecoveryResolveAction 是人工核对单条账本记录时允许提交的动作。 */
export type RecoveryResolveAction = 'mark_sent' | 'mark_skipped' | 'allow_retry';

/** RecoveryTriggerStatus 是手动触发单账号恢复扫描后的调度结果分类。 */
export type RecoveryTriggerStatus = 'scheduled' | 'running' | 'cooldown' | 'disabled';

/** RecoveryAccountOverview 是单账号恢复进度与异常账本计数的页面模型。 */
export interface RecoveryAccountOverview {
  /** accountId 是账号唯一标识。 */
  accountId: string;
  /** remark 是账号备注名；为空时展示账号标识。 */
  remark: string;
  /** lastWsHealthyAtUnix 是最近一次确认 WebSocket 健康的 Unix 秒时间戳。 */
  lastWsHealthyAtUnix: number;
  /** lastMessageReconciledAtUnix 是最近一次消息补偿完成对账的 Unix 秒时间戳。 */
  lastMessageReconciledAtUnix: number;
  /** lastOrderReconciledAtUnix 是最近一次订单增量补偿完成对账的 Unix 秒时间戳。 */
  lastOrderReconciledAtUnix: number;
  /** lastRecoveryAtUnix 是最近一次执行恢复扫描的 Unix 秒时间戳。 */
  lastRecoveryAtUnix: number;
  /** lastRecoveryStatus 是最近恢复结果分类。 */
  lastRecoveryStatus: string;
  /** lastRecoveryReason 是脱敏后的最近恢复说明。 */
  lastRecoveryReason: string;
  /** lastMessageCursor 是最近消息分页游标。 */
  lastMessageCursor: number;
  /** lastOrderCursor 是最近订单分页游标。 */
  lastOrderCursor: string;
  /** updatedAtUnix 是进度记录最后更新的 Unix 秒时间戳。 */
  updatedAtUnix: number;
  /** needsReviewCount 是该账号待人工核对记录数。 */
  needsReviewCount: number;
  /** failedCount 是该账号失败记录数。 */
  failedCount: number;
}

/** RecoveryLedgerSummary 是可见账号恢复账本按状态聚合的统计数据。 */
export interface RecoveryLedgerSummary {
  /** pending 是等待领取的记录数。 */
  pending: number;
  /** processing 是处理中的记录数。 */
  processing: number;
  /** sending 是发送中的记录数。 */
  sending: number;
  /** sent 是已发送完成的记录数。 */
  sent: number;
  /** skipped 是已跳过的记录数。 */
  skipped: number;
  /** superseded 是被后续消息替代的记录数。 */
  superseded: number;
  /** failed 是失败记录数。 */
  failed: number;
  /** uncertain 是结果不确定记录数。 */
  uncertain: number;
  /** needsReview 是需人工核对记录数。 */
  needsReview: number;
  /** total 是可见账本记录总数。 */
  total: number;
}

/** RecoveryOverview 是恢复与核对面板顶部概览接口的页面模型。 */
export interface RecoveryOverview {
  /** accounts 是当前用户可见的账号恢复进度列表。 */
  accounts: RecoveryAccountOverview[];
  /** summary 是可见账本的状态汇总计数。 */
  summary: RecoveryLedgerSummary;
  /** schedulerEnabled 表示服务端恢复调度器当前是否已启用。 */
  schedulerEnabled: boolean;
}

/** RecoveryLedgerEntry 是单条非敏感回复账本记录的页面模型。 */
export interface RecoveryLedgerEntry {
  /** id 是账本记录自增主键。 */
  id: number;
  /** accountId 是所属账号标识。 */
  accountId: string;
  /** chatId 是所属会话标识。 */
  chatId: string;
  /** messageKey 是消息幂等键。 */
  messageKey: string;
  /** itemId 是关联商品标识。 */
  itemId: string;
  /** senderId 是发送方用户标识。 */
  senderId: string;
  /** messageSentAtMs 是消息发送时间的 Unix 毫秒时间戳。 */
  messageSentAtMs: number;
  /** source 是记录入账来源。 */
  source: string;
  /** status 是当前处理状态。 */
  status: string;
  /** batchKey 是连续消息合并回复批次标识。 */
  batchKey: string;
  /** attemptCount 是累计领取尝试次数。 */
  attemptCount: number;
  /** errorKind 是脱敏错误分类或人工结论码。 */
  errorKind: string;
  /** createdAtUnix 是记录创建的 Unix 秒时间戳。 */
  createdAtUnix: number;
  /** updatedAtUnix 是记录最后更新的 Unix 秒时间戳。 */
  updatedAtUnix: number;
}

/** RecoveryTriggerResult 是手动触发账号恢复扫描的页面结果模型。 */
export interface RecoveryTriggerResult {
  /** accountId 是目标账号标识。 */
  accountId: string;
  /** status 是调度结果分类。 */
  status: RecoveryTriggerStatus;
  /** retryAfterSeconds 是处于冷却时建议等待的秒数。 */
  retryAfterSeconds: number;
}

/** RecoveryLedgerQuery 是账本列表查询的筛选条件。 */
export interface RecoveryLedgerQuery {
  /** accountId 是可选账号标识筛选条件。 */
  accountId: string;
  /** status 是状态筛选条件。 */
  status: RecoveryLedgerStatusFilter;
  /** limit 是单次拉取的最大条数。 */
  limit: number;
}
