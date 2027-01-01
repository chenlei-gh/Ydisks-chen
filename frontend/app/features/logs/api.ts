import { contractClient, runContractRequest } from '../../../shared/api-contract/client';
import { type RequestControlOptions } from '../../../shared/http/client';
import { normalizeRuntimeLogLevel, normalizeRuntimeLogSource } from './models';
import { normalizeRecoveryTriggerStatus } from './recoveryModels';
import type {
  RecoveryAccountOverview,
  RecoveryLedgerEntry,
  RecoveryLedgerQuery,
  RecoveryLedgerSummary,
  RecoveryOverview,
  RecoveryResolveAction,
  RecoveryTriggerResult,
} from './recoveryTypes';
import type { RuntimeLogPage, RuntimeLogQuery } from './types';

/** fetchRuntimeLogs 读取运行日志增量页，并把传输 DTO 归一化为页面模型。 */
export const fetchRuntimeLogs = async (
  query: RuntimeLogQuery,
  since: number,
  limit: number,
  options?: RequestControlOptions,
): Promise<RuntimeLogPage> => {
  // data 是契约客户端按生成类型返回的运行日志传输 DTO。
  const data = await runContractRequest(/* signal 是本次运行日志请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/logs/runtime', {
    params: {
      query: {
        since,
        limit,
        level: query.level === '' ? undefined : query.level,
        source: query.source === '' ? undefined : query.source,
        keyword: query.keyword.trim() === '' ? undefined : query.keyword.trim(),
      },
    },
    signal,
  }), options);
  return {
    entries: data.entries.map(/* entry 是服务端返回的一条运行日志传输 DTO。 */ entry => ({
      seq: entry.seq,
      time: entry.time,
      level: normalizeRuntimeLogLevel(entry.level),
      source: normalizeRuntimeLogSource(entry.source),
      message: entry.message,
      method: entry.method ?? '',
      path: entry.path ?? '',
      status: entry.status ?? 0,
      durationMs: entry.duration_ms ?? 0,
      requestId: entry.request_id ?? '',
      api: entry.api ?? '',
      category: entry.category ?? '',
      ret: entry.ret ?? '',
      error: entry.error ?? '',
      accountId: entry.account_id ?? '',
      itemId: entry.item_id ?? '',
      orderId: entry.order_id ?? '',
      chatId: entry.chat_id ?? '',
      caller: entry.caller ?? '',
      func: entry.func ?? '',
      route: entry.route ?? '',
      runId: entry.run_id ?? '',
      details: (entry.details ?? []).map(/* detail 是服务端返回的一条附加属性。 */ detail => ({ key: detail.key, value: detail.value })),
    })),
    nextCursor: data.next_cursor,
    oldestSeq: data.oldest_seq,
    dropped: data.dropped,
    capacity: data.capacity,
  };
};

/** mapAccountOverview 把服务端账号恢复进度 DTO 转换为页面模型。 */
const mapAccountOverview = (/* dto 是服务端返回的账号恢复概览 DTO。 */ dto: {
  /** account_id 是账号唯一标识。 */
  account_id: string;
  /** remark 是账号备注名。 */
  remark: string;
  /** last_ws_healthy_at_unix 是最近 WebSocket 健康 Unix 秒时间戳。 */
  last_ws_healthy_at_unix: number;
  /** last_message_reconciled_at_unix 是最近消息对账 Unix 秒时间戳。 */
  last_message_reconciled_at_unix: number;
  /** last_order_reconciled_at_unix 是最近订单对账 Unix 秒时间戳。 */
  last_order_reconciled_at_unix: number;
  /** last_recovery_at_unix 是最近恢复扫描 Unix 秒时间戳。 */
  last_recovery_at_unix: number;
  /** last_recovery_status 是最近恢复结果分类。 */
  last_recovery_status: string;
  /** last_recovery_reason 是脱敏后的最近恢复说明。 */
  last_recovery_reason: string;
  /** last_message_cursor 是最近消息分页游标。 */
  last_message_cursor: number;
  /** last_order_cursor 是最近订单分页游标。 */
  last_order_cursor: string;
  /** updated_at_unix 是进度最后更新 Unix 秒时间戳。 */
  updated_at_unix: number;
  /** needs_review_count 是待人工核对记录数。 */
  needs_review_count: number;
  /** failed_count 是失败记录数。 */
  failed_count: number;
}): RecoveryAccountOverview => ({
  accountId: dto.account_id,
  remark: dto.remark ?? '',
  lastWsHealthyAtUnix: dto.last_ws_healthy_at_unix ?? 0,
  lastMessageReconciledAtUnix: dto.last_message_reconciled_at_unix ?? 0,
  lastOrderReconciledAtUnix: dto.last_order_reconciled_at_unix ?? 0,
  lastRecoveryAtUnix: dto.last_recovery_at_unix ?? 0,
  lastRecoveryStatus: dto.last_recovery_status ?? '',
  lastRecoveryReason: dto.last_recovery_reason ?? '',
  lastMessageCursor: dto.last_message_cursor ?? 0,
  lastOrderCursor: dto.last_order_cursor ?? '',
  updatedAtUnix: dto.updated_at_unix ?? 0,
  needsReviewCount: dto.needs_review_count ?? 0,
  failedCount: dto.failed_count ?? 0,
});

/** mapLedgerSummary 把服务端账本汇总 DTO 转换为页面模型。 */
const mapLedgerSummary = (/* dto 是服务端返回的账本汇总 DTO。 */ dto: {
  /** pending 是等待领取数量。 */
  pending: number;
  /** processing 是处理中数量。 */
  processing: number;
  /** sending 是发送中数量。 */
  sending: number;
  /** sent 是已发送数量。 */
  sent: number;
  /** skipped 是已跳过数量。 */
  skipped: number;
  /** superseded 是已替代数量。 */
  superseded: number;
  /** failed 是失败数量。 */
  failed: number;
  /** uncertain 是结果不确定数量。 */
  uncertain: number;
  /** needs_review 是需人工核对数量。 */
  needs_review: number;
  /** total 是记录总数。 */
  total: number;
}): RecoveryLedgerSummary => ({
  pending: dto.pending ?? 0,
  processing: dto.processing ?? 0,
  sending: dto.sending ?? 0,
  sent: dto.sent ?? 0,
  skipped: dto.skipped ?? 0,
  superseded: dto.superseded ?? 0,
  failed: dto.failed ?? 0,
  uncertain: dto.uncertain ?? 0,
  needsReview: dto.needs_review ?? 0,
  total: dto.total ?? 0,
});

/** mapLedgerEntry 把服务端账本条目 DTO 转换为页面模型。 */
const mapLedgerEntry = (/* dto 是服务端返回的账本条目 DTO。 */ dto: {
  /** id 是账本记录自增主键。 */
  id: number;
  /** account_id 是所属账号标识。 */
  account_id: string;
  /** chat_id 是所属会话标识。 */
  chat_id: string;
  /** message_key 是消息幂等键。 */
  message_key: string;
  /** item_id 是关联商品标识。 */
  item_id: string;
  /** sender_id 是发送方用户标识。 */
  sender_id: string;
  /** message_sent_at_ms 是消息发送 Unix 毫秒时间戳。 */
  message_sent_at_ms: number;
  /** source 是入账来源。 */
  source: string;
  /** status 是当前状态。 */
  status: string;
  /** batch_key 是合并回复批次标识。 */
  batch_key: string;
  /** attempt_count 是累计尝试次数。 */
  attempt_count: number;
  /** error_kind 是脱敏错误分类或人工结论码。 */
  error_kind: string;
  /** created_at_unix 是创建 Unix 秒时间戳。 */
  created_at_unix: number;
  /** updated_at_unix 是更新 Unix 秒时间戳。 */
  updated_at_unix: number;
}): RecoveryLedgerEntry => ({
  id: dto.id,
  accountId: dto.account_id,
  chatId: dto.chat_id ?? '',
  messageKey: dto.message_key ?? '',
  itemId: dto.item_id ?? '',
  senderId: dto.sender_id ?? '',
  messageSentAtMs: dto.message_sent_at_ms ?? 0,
  source: dto.source ?? '',
  status: dto.status ?? '',
  batchKey: dto.batch_key ?? '',
  attemptCount: dto.attempt_count ?? 0,
  errorKind: dto.error_kind ?? '',
  createdAtUnix: dto.created_at_unix ?? 0,
  updatedAtUnix: dto.updated_at_unix ?? 0,
});

/** fetchRecoveryOverview 获取恢复进度概览与可见账本统计。 */
export const fetchRecoveryOverview = async (
  /* accountId 是可选账号筛选标识；为空时返回全部可见账号。 */ accountId: string,
  /* options 是请求超时与取消控制配置。 */ options?: RequestControlOptions,
): Promise<RecoveryOverview> => {
  // trimmedAccountId 是去除首尾空白后的账号筛选参数。
  const trimmedAccountId = accountId.trim();
  // data 是契约客户端按生成类型返回的概览 DTO。
  const data = await runContractRequest(
    /* signal 是本次概览请求的取消信号。 */ signal => contractClient.GET('/api/v1/recovery/overview', {
      params: {
        query: {
          account_id: trimmedAccountId === '' ? undefined : trimmedAccountId,
        },
      },
      signal,
    }),
    options,
  );
  return {
    accounts: (data.accounts ?? []).map(mapAccountOverview),
    summary: mapLedgerSummary(data.summary),
    schedulerEnabled: Boolean(data.scheduler_enabled),
  };
};

/** fetchRecoveryLedger 获取符合筛选条件的回复账本记录列表。 */
export const fetchRecoveryLedger = async (
  /* query 是账号、状态与数量上限筛选条件。 */ query: RecoveryLedgerQuery,
  /* options 是请求超时与取消控制配置。 */ options?: RequestControlOptions,
): Promise<RecoveryLedgerEntry[]> => {
  // trimmedAccountId 是去除首尾空白后的账号筛选参数。
  const trimmedAccountId = query.accountId.trim();
  // data 是契约客户端按生成类型返回的账本列表 DTO。
  const data = await runContractRequest(
    /* signal 是本次账本列表请求的取消信号。 */ signal => contractClient.GET('/api/v1/recovery/ledger', {
      params: {
        query: {
          account_id: trimmedAccountId === '' ? undefined : trimmedAccountId,
          status: query.status,
          limit: query.limit,
        },
      },
      signal,
    }),
    options,
  );
  return (data.entries ?? []).map(mapLedgerEntry);
};

/** resolveRecoveryLedgerEntry 对指定账本记录执行人工核对动作并返回更新后的记录。 */
export const resolveRecoveryLedgerEntry = async (
  /* entryId 是目标账本记录主键。 */ entryId: number,
  /* action 是人工核对动作（mark_sent/mark_skipped/allow_retry）。 */ action: RecoveryResolveAction,
  /* options 是请求超时与取消控制配置。 */ options?: RequestControlOptions,
): Promise<RecoveryLedgerEntry> => {
  // data 是契约客户端返回的更新后单条账本响应。
  const data = await runContractRequest(
    /* signal 是本次人工核对请求的取消信号。 */ signal => contractClient.POST('/api/v1/recovery/ledger/{entry_id}/resolve', {
      params: {
        path: {
          entry_id: entryId,
        },
      },
      body: {
        action,
      },
      signal,
    }),
    options,
  );
  return mapLedgerEntry(data.entry);
};

/** triggerAccountRecovery 为指定账号手动发起一次断线恢复扫描。 */
export const triggerAccountRecovery = async (
  /* accountId 是要触发恢复扫描的目标账号标识。 */ accountId: string,
  /* options 是请求超时与取消控制配置。 */ options?: RequestControlOptions,
): Promise<RecoveryTriggerResult> => {
  // data 是契约客户端返回的触发结果 DTO。
  const data = await runContractRequest(
    /* signal 是本次手动触发请求的取消信号。 */ signal => contractClient.POST('/api/v1/recovery/accounts/{account_id}/trigger', {
      params: {
        path: {
          account_id: accountId,
        },
      },
      signal,
    }),
    options,
  );
  return {
    accountId: data.account_id,
    status: normalizeRecoveryTriggerStatus(data.status),
    retryAfterSeconds: data.retry_after_seconds ?? 0,
  };
};
