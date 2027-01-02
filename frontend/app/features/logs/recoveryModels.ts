import type {
  RecoveryLedgerEntry,
  RecoveryLedgerStatusFilter,
  RecoveryLedgerSummary,
  RecoveryTriggerResult,
  RecoveryTriggerStatus,
} from './recoveryTypes';

/** RecoveryStatusOption 是账本状态筛选下拉框的选项结构。 */
export interface RecoveryStatusOption {
  /** value 是传给服务端筛选接口的状态取值。 */
  value: RecoveryLedgerStatusFilter;
  /** label 是界面展示的中文说明。 */
  label: string;
}

/** RecoverySummaryMetric 是顶部统计指标卡的展示模型。 */
export interface RecoverySummaryMetric {
  /** key 是指标卡唯一标识。 */
  key: string;
  /** label 是指标名称。 */
  label: string;
  /** value 是当前聚合计数。 */
  value: number;
  /** toneClass 是数值文案配色类名。 */
  toneClass: string;
}

/** RECOVERY_LEDGER_STATUS_OPTIONS 是账本状态筛选下拉框的稳定选项顺序。 */
export const RECOVERY_LEDGER_STATUS_OPTIONS: ReadonlyArray<RecoveryStatusOption> = [
  { value: 'attention', label: '待处理/需核对' },
  { value: 'all', label: '全部状态' },
  { value: 'needs_review', label: '需人工核对' },
  { value: 'uncertain', label: '结果不确定' },
  { value: 'failed', label: '失败' },
  { value: 'pending', label: '等待处理' },
  { value: 'processing', label: '处理中' },
  { value: 'sending', label: '发送中' },
  { value: 'sent', label: '已发送' },
  { value: 'skipped', label: '已跳过' },
  { value: 'superseded', label: '已替代' },
];

/** RECOVERY_STATUS_LABELS 映射账本与恢复状态取值到中文展示文案。 */
const RECOVERY_STATUS_LABELS: Readonly<Record<string, string>> = {
  pending: '等待处理',
  processing: '处理中',
  sending: '发送中',
  sent: '已发送',
  skipped: '已跳过',
  superseded: '已替代',
  failed: '失败',
  uncertain: '结果不确定',
  needs_review: '需人工核对',
  ok: '正常',
  completed: '已完成',
  running: '扫描中',
  scheduled: '已排队',
  cooldown: '冷却中',
  disabled: '未启用',
  partial: '部分完成',
  error: '异常',
  skipped_cooldown: '冷却跳过',
};

/** RECOVERY_SOURCE_LABELS 映射账本入账来源到中文展示文案。 */
const RECOVERY_SOURCE_LABELS: Readonly<Record<string, string>> = {
  ws: '实时消息',
  ws_live: '实时消息',
  backfill: '重连补拉',
  reconnect_backfill: '重连补拉',
  reconcile: '补偿对账',
  recovery: '恢复扫描',
  manual: '人工处理',
};

/** RECOVERY_TERMINAL_STATUSES 是不允许再执行人工核对的终态集合。 */
const RECOVERY_TERMINAL_STATUSES: ReadonlySet<string> = new Set(['sent', 'skipped', 'superseded']);

/** RECOVERY_TRIGGER_STATUS_SET 用于把服务端触发状态归一化为已知枚举。 */
const RECOVERY_TRIGGER_STATUS_SET: ReadonlySet<string> = new Set<RecoveryTriggerStatus>([
  'scheduled',
  'running',
  'cooldown',
  'disabled',
]);

/** EMPTY_RECOVERY_SUMMARY 是概览加载前使用的零值账本汇总。 */
export const EMPTY_RECOVERY_SUMMARY: RecoveryLedgerSummary = {
  pending: 0,
  processing: 0,
  sending: 0,
  sent: 0,
  skipped: 0,
  superseded: 0,
  failed: 0,
  uncertain: 0,
  needsReview: 0,
  total: 0,
};

/** normalizeRecoveryTriggerStatus 把服务端触发结果状态归一化为页面支持的枚举值。 */
export const normalizeRecoveryTriggerStatus = (/* raw 是服务端返回的调度状态字符串。 */ raw: string): RecoveryTriggerStatus => {
  // normalized 是去除空白并统一小写后的状态文本。
  const normalized = raw.trim().toLowerCase();
  return RECOVERY_TRIGGER_STATUS_SET.has(normalized) ? (normalized as RecoveryTriggerStatus) : 'disabled';
};

/** recoveryStatusLabel 返回恢复或账本状态的中文标签；空值展示“暂无”。 */
export const recoveryStatusLabel = (/* status 是服务端返回的状态值。 */ status: string): string => {
  // normalized 是去除首尾空白后的状态键。
  const normalized = status.trim().toLowerCase();
  if (!normalized) return '暂无';
  return Object.prototype.hasOwnProperty.call(RECOVERY_STATUS_LABELS, normalized)
    ? RECOVERY_STATUS_LABELS[normalized]
    : status;
};

/** recoverySourceLabel 返回账本记录来源的中文说明。 */
export const recoverySourceLabel = (/* source 是服务端返回的入账来源值。 */ source: string): string => {
  // normalized 是统一小写后的来源键。
  const normalized = source.trim().toLowerCase();
  if (!normalized) return '未知';
  return Object.prototype.hasOwnProperty.call(RECOVERY_SOURCE_LABELS, normalized)
    ? RECOVERY_SOURCE_LABELS[normalized]
    : source;
};

/** recoveryStatusBadgeClass 返回状态徽章的 Tailwind 配色类名。 */
export const recoveryStatusBadgeClass = (/* status 是服务端返回的状态值。 */ status: string): string => {
  // normalized 是统一小写后的状态键。
  const normalized = status.trim().toLowerCase();
  if (normalized === 'needs_review' || normalized === 'uncertain') return 'bg-amber-100 text-amber-700';
  if (normalized === 'failed' || normalized === 'error') return 'bg-red-100 text-red-700';
  if (normalized === 'sent' || normalized === 'ok' || normalized === 'completed') return 'bg-emerald-100 text-emerald-700';
  if (normalized === 'pending' || normalized === 'processing' || normalized === 'sending' || normalized === 'running' || normalized === 'scheduled') {
    return 'bg-sky-100 text-sky-700';
  }
  return 'bg-slate-100 text-slate-600';
};

/** formatRecoveryTimestamp把 Unix 秒时间戳格式化为本地日期时间；非正数或非法值返回“暂无”。 */
export const formatRecoveryUnixSeconds = (/* seconds 是服务端返回的 Unix 秒时间戳。 */ seconds: number): string => {
  if (!Number.isFinite(seconds) || seconds <= 0) return '暂无';
  // parsed 是转换后的本地时间对象。
  const parsed = new Date(seconds * 1000);
  if (Number.isNaN(parsed.getTime())) return '暂无';
  // pad 把单个时间片段补齐为两位数字。
  const pad = (/* value 是待补零的时间数值。 */ value: number): string => String(value).padStart(2, '0');
  return `${parsed.getFullYear()}-${pad(parsed.getMonth() + 1)}-${pad(parsed.getDate())} ${pad(parsed.getHours())}:${pad(parsed.getMinutes())}:${pad(parsed.getSeconds())}`;
};

/** formatRecoveryUnixMillis 把 Unix 毫秒时间戳格式化为本地日期时间。 */
export const formatRecoveryUnixMillis = (/* millis 是服务端返回的 Unix 毫秒时间戳。 */ millis: number): string => {
  if (!Number.isFinite(millis) || millis <= 0) return '暂无';
  return formatRecoveryUnixSeconds(Math.floor(millis / 1000));
};

/** canResolveRecoveryEntry 判断当前账本记录是否允许人工执行核对动作。 */
export const canResolveRecoveryEntry = (/* entry 是待判断的账本记录。 */ entry: Pick<RecoveryLedgerEntry, 'status'>): boolean => {
  // normalized 是统一小写后的当前状态。
  const normalized = entry.status.trim().toLowerCase();
  return !RECOVERY_TERMINAL_STATUSES.has(normalized);
};

/** buildRecoverySummaryMetrics 根据账本汇总生成顶部统计指标卡数据。 */
export const buildRecoverySummaryMetrics = (/* summary 是可见账号账本状态汇总。 */ summary: RecoveryLedgerSummary): RecoverySummaryMetric[] => [
  { key: 'needs_review', label: '需人工核对', value: summary.needsReview, toneClass: 'text-amber-600' },
  { key: 'uncertain', label: '结果不确定', value: summary.uncertain, toneClass: 'text-orange-600' },
  { key: 'failed', label: '发送失败', value: summary.failed, toneClass: 'text-red-600' },
  { key: 'pending', label: '等待处理', value: summary.pending + summary.processing + summary.sending, toneClass: 'text-sky-600' },
  { key: 'sent', label: '已完成发送', value: summary.sent, toneClass: 'text-emerald-600' },
  { key: 'total', label: '账本总数', value: summary.total, toneClass: 'text-slate-700' },
];

/** formatRecoveryTriggerMessage 将手动触发扫描的返回结果转为面向用户的中文提示。 */
export const formatRecoveryTriggerMessage = (/* result 是手动触发接口返回的归一化结果。 */ result: RecoveryTriggerResult): string => {
  if (result.status === 'scheduled') return `已为账号 ${result.accountId} 排队执行恢复扫描`;
  if (result.status === 'running') return `账号 ${result.accountId} 正在执行恢复扫描，请稍后刷新查看进度`;
  if (result.status === 'cooldown') {
    // waitText 是向上取整的冷却剩余秒数说明。
    const waitText = result.retryAfterSeconds > 0 ? `，约 ${result.retryAfterSeconds} 秒后自动补扫` : '，冷却结束后自动补扫';
    return `账号 ${result.accountId} 恢复扫描处于冷却中，已排队延迟补扫${waitText}`;
  }
  return '服务端未启用断线恢复调度器，暂无法触发手动扫描';
};
