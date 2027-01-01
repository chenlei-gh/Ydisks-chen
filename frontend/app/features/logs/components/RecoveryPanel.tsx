import React from 'react';
import { CheckCircle2, RefreshCw, RotateCcw, ShieldAlert, SkipForward } from 'lucide-react';
import { useRecoveryPanel } from '../recoveryHooks';
import {
  RECOVERY_LEDGER_STATUS_OPTIONS,
  buildRecoverySummaryMetrics,
  canResolveRecoveryEntry,
  formatRecoveryUnixMillis,
  formatRecoveryUnixSeconds,
  recoverySourceLabel,
  recoveryStatusBadgeClass,
  recoveryStatusLabel,
} from '../recoveryModels';
import type {
  RecoveryAccountOverview,
  RecoveryLedgerEntry,
  RecoveryLedgerStatusFilter,
  RecoveryResolveAction,
} from '../recoveryTypes';

/** RecoveryAccountRowProps 描述单个账号恢复进度行的渲染输入。 */
interface RecoveryAccountRowProps {
  /** account 是待展示的账号恢复进度模型。 */
  account: RecoveryAccountOverview;
  /** schedulerEnabled 表示服务端恢复调度器是否已启用。 */
  schedulerEnabled: boolean;
  /** triggering 表示当前账号是否正在提交手动扫描。 */
  triggering: boolean;
  /** onTrigger 用于触发该账号的手动恢复扫描。 */
  onTrigger: (/* targetAccountId 是待触发扫描的账号标识。 */ targetAccountId: string) => void;
}

/** RecoveryAccountRow 渲染单个账号的恢复进度与手动扫描操作。 */
const RecoveryAccountRow: React.FC<RecoveryAccountRowProps> = ({
  account,
  schedulerEnabled,
  triggering,
  onTrigger,
}) => {
  // displayName 优先展示账号备注名，为空时回退账号标识。
  const displayName = account.remark.trim() !== '' ? account.remark : account.accountId;
  return (
    <tr className="border-t border-slate-100 text-xs text-slate-700">
      <td className="px-4 py-3">
        <div className="font-bold text-slate-800">{displayName}</div>
        <div className="font-mono text-[11px] text-slate-400">{account.accountId}</div>
      </td>
      <td className="px-4 py-3 whitespace-nowrap font-mono text-slate-500">
        {formatRecoveryUnixSeconds(account.lastWsHealthyAtUnix)}
      </td>
      <td className="px-4 py-3 whitespace-nowrap font-mono text-slate-500">
        {formatRecoveryUnixSeconds(account.lastMessageReconciledAtUnix)}
      </td>
      <td className="px-4 py-3 whitespace-nowrap font-mono text-slate-500">
        {formatRecoveryUnixSeconds(account.lastOrderReconciledAtUnix)}
      </td>
      <td className="px-4 py-3">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className={`rounded px-1.5 py-0.5 font-bold ${recoveryStatusBadgeClass(account.lastRecoveryStatus)}`}>
            {recoveryStatusLabel(account.lastRecoveryStatus)}
          </span>
          {account.lastRecoveryAtUnix > 0 && (
            <span className="font-mono text-[11px] text-slate-400">
              {formatRecoveryUnixSeconds(account.lastRecoveryAtUnix)}
            </span>
          )}
        </div>
        {account.lastRecoveryReason && (
          <div className="mt-1 max-w-xs truncate text-[11px] text-slate-500" title={account.lastRecoveryReason}>
            {account.lastRecoveryReason}
          </div>
        )}
      </td>
      <td className="px-4 py-3 whitespace-nowrap">
        <span className={account.needsReviewCount > 0 ? 'font-bold text-amber-600' : 'text-slate-400'}>
          {account.needsReviewCount}
        </span>
        <span className="mx-1 text-slate-300">/</span>
        <span className={account.failedCount > 0 ? 'font-bold text-red-600' : 'text-slate-400'}>
          {account.failedCount}
        </span>
      </td>
      <td className="px-4 py-3 text-right whitespace-nowrap">
        <button
          type="button"
          disabled={!schedulerEnabled || triggering}
          onClick={/* triggerAccountScan 触发当前账号的手动恢复扫描。 */ () => onTrigger(account.accountId)}
          className="inline-flex items-center gap-1 rounded-lg bg-slate-100 px-3 py-1.5 font-bold text-slate-700 transition-colors hover:bg-slate-200 disabled:cursor-not-allowed disabled:opacity-50"
        >
          <RefreshCw className={`h-3.5 w-3.5 ${triggering ? 'animate-spin' : ''}`} />
          {triggering ? '触发中' : '手动扫描'}
        </button>
      </td>
    </tr>
  );
};

/** RecoveryLedgerRowProps 描述单条恢复账本记录行的渲染输入。 */
interface RecoveryLedgerRowProps {
  /** entry 是待展示的脱敏账本记录。 */
  entry: RecoveryLedgerEntry;
  /** busy 表示当前记录是否正在提交人工核对动作。 */
  busy: boolean;
  /** onResolve 用于提交人工核对结论。 */
  onResolve: (/* entryId 是目标记录主键。 */ entryId: number, /* action 是人工核对动作。 */ action: RecoveryResolveAction) => void;
}

/** RecoveryLedgerRow 渲染单条恢复账本记录及其人工核对操作按钮。 */
const RecoveryLedgerRow: React.FC<RecoveryLedgerRowProps> = ({ entry, busy, onResolve }) => {
  // resolvable 表示该记录当前是否尚未进入终态、允许人工核对。
  const resolvable = canResolveRecoveryEntry(entry);
  return (
    <tr className="border-t border-slate-100 text-xs text-slate-700">
      <td className="px-4 py-3 whitespace-nowrap font-mono text-slate-500">#{entry.id}</td>
      <td className="px-4 py-3">
        <div className="font-mono text-slate-700">{entry.accountId}</div>
        <div className="font-mono text-[11px] text-slate-400">会话 {entry.chatId || '未知'}</div>
      </td>
      <td className="px-4 py-3">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className={`rounded px-1.5 py-0.5 font-bold ${recoveryStatusBadgeClass(entry.status)}`}>
            {recoveryStatusLabel(entry.status)}
          </span>
          <span className="rounded bg-slate-100 px-1.5 py-0.5 text-slate-600">
            {recoverySourceLabel(entry.source)}
          </span>
        </div>
        <div className="mt-1 font-mono text-[11px] text-slate-400">
          {formatRecoveryUnixMillis(entry.messageSentAtMs)} · 重试 {entry.attemptCount} 次
        </div>
      </td>
      <td className="px-4 py-3">
        <div className="font-mono text-[11px] text-slate-600">
          {entry.errorKind || '无异常分类'}
        </div>
        <div className="mt-1 max-w-xs truncate font-mono text-[11px] text-slate-400" title={entry.messageKey}>
          键 {entry.messageKey || '未知'}
        </div>
      </td>
      <td className="px-4 py-3 text-right whitespace-nowrap">
        {resolvable ? (
          <div className="inline-flex flex-wrap justify-end gap-1.5">
            <button
              type="button"
              disabled={busy}
              onClick={/* markSent 将当前记录人工标记为已发送。 */ () => onResolve(entry.id, 'mark_sent')}
              className="inline-flex items-center gap-1 rounded-lg bg-emerald-50 px-2.5 py-1 font-bold text-emerald-700 hover:bg-emerald-100 disabled:opacity-50"
            >
              <CheckCircle2 className="h-3.5 w-3.5" />
              标记已发
            </button>
            <button
              type="button"
              disabled={busy}
              onClick={/* markSkipped 将当前记录人工标记为跳过。 */ () => onResolve(entry.id, 'mark_skipped')}
              className="inline-flex items-center gap-1 rounded-lg bg-slate-100 px-2.5 py-1 font-bold text-slate-700 hover:bg-slate-200 disabled:opacity-50"
            >
              <SkipForward className="h-3.5 w-3.5" />
              跳过
            </button>
            <button
              type="button"
              disabled={busy}
              onClick={/* allowRetry 将当前记录重新置为待处理以允许恢复重试。 */ () => onResolve(entry.id, 'allow_retry')}
              className="inline-flex items-center gap-1 rounded-lg bg-sky-50 px-2.5 py-1 font-bold text-sky-700 hover:bg-sky-100 disabled:opacity-50"
            >
              <RotateCcw className="h-3.5 w-3.5" />
              允许重试
            </button>
          </div>
        ) : (
          <span className="text-[11px] text-slate-400">终态</span>
        )}
      </td>
    </tr>
  );
};

/** RecoveryPanelProps 描述恢复与核对面板的启用状态配置。 */
export interface RecoveryPanelProps {
  /** active 表示“恢复与核对”页签当前是否处于展示态。 */
  active: boolean;
}

/** RecoveryPanel 渲染断线恢复统计、账号进度表与待人工核对的回复账本。 */
export const RecoveryPanel: React.FC<RecoveryPanelProps> = ({ active }) => {
  // recovery 是恢复与核对 Hook 提供的状态与动作。
  const recovery = useRecoveryPanel({ enabled: active });
  // metrics 是由当前汇总数据推导出的顶部统计指标卡列表。
  const metrics = buildRecoverySummaryMetrics(recovery.summary);

  return (
    <div className="space-y-6">
      {!recovery.schedulerEnabled && (
        <div className="flex items-center gap-2 rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-800">
          <ShieldAlert className="h-4 w-4 shrink-0" />
          <span>当前服务端未启用自动恢复调度器，仅支持查看历史进度与执行人工账本核对。</span>
        </div>
      )}

      {recovery.notice && (
        <div className="flex items-center justify-between gap-3 rounded-xl border border-emerald-200 bg-emerald-50 px-4 py-3 text-sm text-emerald-700" role="status">
          <span>{recovery.notice}</span>
          <button
            type="button"
            onClick={/* dismissNotice 关闭当前成功提示。 */ () => recovery.clearFeedback()}
            className="text-xs font-bold underline"
          >
            关闭
          </button>
        </div>
      )}

      {recovery.error && (
        <div className="flex items-center justify-between gap-3 rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700" role="alert">
          <span>{recovery.error}</span>
          <button
            type="button"
            onClick={/* retryRecoveryLoad 重新拉取恢复概览与账本列表。 */ () => recovery.reload()}
            className="text-xs font-bold underline"
          >
            重试
          </button>
        </div>
      )}

      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
        {metrics.map(/* metric 是顶部统计区的一项计数指标。 */ metric => (
          <div key={metric.key} className="ios-card rounded-xl bg-white p-4">
            <div className="text-xs font-bold text-slate-500">{metric.label}</div>
            <div className={`mt-1 text-2xl font-bold tabular-nums ${metric.toneClass}`}>{metric.value}</div>
          </div>
        ))}
      </div>

      <section className="ios-card overflow-hidden rounded-xl bg-white">
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-100 px-4 py-3">
          <div>
            <h2 className="text-sm font-bold text-slate-800">账号恢复进度</h2>
            <p className="text-xs text-slate-500">展示最近 WebSocket 健康、消息/订单对账时间及待核对/失败计数（不展示凭据）</p>
          </div>
          <div className="flex items-center gap-2">
            {recovery.loading && <span className="text-xs font-bold text-slate-400" role="status">加载中</span>}
            <button
              type="button"
              onClick={/* refreshRecoveryData 手动刷新账号进度与账本列表。 */ () => recovery.reload()}
              className="inline-flex items-center gap-1.5 rounded-lg bg-slate-100 px-3 py-1.5 text-xs font-bold text-slate-700 hover:bg-slate-200"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              刷新
            </button>
          </div>
        </div>
        {recovery.accounts.length === 0 ? (
          <div className="px-4 py-10 text-center text-xs text-slate-400" role="status">
            当前没有可展示的账号恢复记录
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="min-w-full border-collapse text-left">
              <thead>
                <tr className="bg-slate-50 text-[11px] font-bold text-slate-500">
                  <th className="px-4 py-2.5">账号</th>
                  <th className="px-4 py-2.5">最近 WS 健康</th>
                  <th className="px-4 py-2.5">消息对账</th>
                  <th className="px-4 py-2.5">订单对账</th>
                  <th className="px-4 py-2.5">最近扫描</th>
                  <th className="px-4 py-2.5">待核对 / 失败</th>
                  <th className="px-4 py-2.5 text-right">操作</th>
                </tr>
              </thead>
              <tbody>
                {recovery.accounts.map(/* account 是当前可见账号列表中待渲染的一行。 */ account => (
                  <RecoveryAccountRow
                    key={account.accountId}
                    account={account}
                    schedulerEnabled={recovery.schedulerEnabled}
                    triggering={recovery.triggeringAccountId === account.accountId}
                    onTrigger={/* handleTrigger 将点击事件转交给 Hook 的触发方法。 */ targetId => { void recovery.triggerScan(targetId); }}
                  />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <section className="ios-card overflow-hidden rounded-xl bg-white">
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-100 px-4 py-3">
          <div>
            <h2 className="text-sm font-bold text-slate-800">回复账本核对</h2>
            <p className="text-xs text-slate-500">仅展示非敏感状态与幂等键元数据；不包含消息正文与任何凭据</p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <input
              type="search"
              value={recovery.accountId}
              onChange={/* changeAccountFilter 更新账本与概览的账号筛选条件。 */ event => recovery.setAccountId(event.target.value)}
              placeholder="按账号 ID 筛选"
              className="w-40 rounded-lg border border-gray-200 px-3 py-1.5 text-xs"
            />
            <select
              value={recovery.statusFilter}
              onChange={/* changeStatusFilter 更新账本状态筛选条件。 */ event => recovery.setStatusFilter(event.target.value as RecoveryLedgerStatusFilter)}
              className="rounded-lg border border-gray-200 px-3 py-1.5 text-xs"
            >
              {RECOVERY_LEDGER_STATUS_OPTIONS.map(/* option 是一个账本状态筛选项。 */ option => (
                <option key={option.value} value={option.value}>{option.label}</option>
              ))}
            </select>
          </div>
        </div>
        {recovery.entries.length === 0 ? (
          <div className="px-4 py-10 text-center text-xs text-slate-400" role="status">
            当前筛选条件下没有需要展示的回复账本记录
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="min-w-full border-collapse text-left">
              <thead>
                <tr className="bg-slate-50 text-[11px] font-bold text-slate-500">
                  <th className="px-4 py-2.5">编号</th>
                  <th className="px-4 py-2.5">账号 / 会话</th>
                  <th className="px-4 py-2.5">状态 / 来源</th>
                  <th className="px-4 py-2.5">异常分类 / 幂等键</th>
                  <th className="px-4 py-2.5 text-right">人工核对</th>
                </tr>
              </thead>
              <tbody>
                {recovery.entries.map(/* entry 是当前筛选下待渲染的一条账本记录。 */ entry => (
                  <RecoveryLedgerRow
                    key={entry.id}
                    entry={entry}
                    busy={recovery.resolvingEntryId === entry.id}
                    onResolve={/* handleResolve 将核对操作转交给 Hook 并忽略异步返回。 */ (entryId, action) => { void recovery.resolveEntry(entryId, action); }}
                  />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  );
};
