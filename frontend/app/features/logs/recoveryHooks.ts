import { useCallback, useEffect, useRef, useState } from 'react';
import {
  fetchRecoveryLedger,
  fetchRecoveryOverview,
  resolveRecoveryLedgerEntry,
  triggerAccountRecovery,
} from './api';
import { EMPTY_RECOVERY_SUMMARY, formatRecoveryTriggerMessage } from './recoveryModels';
import type {
  RecoveryAccountOverview,
  RecoveryLedgerEntry,
  RecoveryLedgerStatusFilter,
  RecoveryLedgerSummary,
  RecoveryResolveAction,
} from './recoveryTypes';

/** DEFAULT_RECOVERY_LEDGER_LIMIT 是账本列表默认单次读取条数上限。 */
export const DEFAULT_RECOVERY_LEDGER_LIMIT = 50;

/** UseRecoveryPanelOptions 是恢复与核对 Hook 的可选配置。 */
export interface UseRecoveryPanelOptions {
  /** enabled 表示当前面板是否激活；为假时不发起请求。 */
  enabled?: boolean;
  /** limit 是账本列表单次拉取上限。 */
  limit?: number;
}

/** UseRecoveryPanelResult 是恢复与核对 Hook 暴露给页面的状态与动作集合。 */
export interface UseRecoveryPanelResult {
  /** accounts 是当前用户可见账号的恢复进度列表。 */
  accounts: RecoveryAccountOverview[];
  /** summary 是可见账号账本状态统计。 */
  summary: RecoveryLedgerSummary;
  /** schedulerEnabled 表示服务端恢复调度器是否已启用。 */
  schedulerEnabled: boolean;
  /** entries 是当前筛选条件下的账本记录列表。 */
  entries: RecoveryLedgerEntry[];
  /** accountId 是当前账号筛选值；空字符串表示全部账号。 */
  accountId: string;
  /** statusFilter 是当前账本状态筛选值。 */
  statusFilter: RecoveryLedgerStatusFilter;
  /** loading 表示概览与账本列表是否正在加载。 */
  loading: boolean;
  /** error 是最近一次加载或操作失败原因；为空表示无错误。 */
  error: string;
  /** notice 是最近一次手动操作成功反馈文案。 */
  notice: string;
  /** triggeringAccountId 是当前正在触发手动扫描的账号标识。 */
  triggeringAccountId: string;
  /** resolvingEntryId 是当前正在执行人工核对的账本记录 ID。 */
  resolvingEntryId: number | null;
  /** setAccountId 更新账号筛选条件。 */
  setAccountId: (/* next 是新的账号筛选标识。 */ next: string) => void;
  /** setStatusFilter 更新账本状态筛选条件。 */
  setStatusFilter: (/* next 是新的状态筛选取值。 */ next: RecoveryLedgerStatusFilter) => void;
  /** reload 手动刷新概览与账本列表。 */
  reload: () => void;
  /** triggerScan 对指定账号发起一次手动恢复扫描。 */
  triggerScan: (/* targetAccountId 是待触发扫描的账号标识。 */ targetAccountId: string) => Promise<void>;
  /** resolveEntry 对指定账本记录提交人工核对动作并刷新列表。 */
  resolveEntry: (/* entryId 是目标账本记录主键。 */ entryId: number, /* action 是人工核对动作。 */ action: RecoveryResolveAction) => Promise<void>;
  /** clearFeedback 清空当前的错误与操作提示文案。 */
  clearFeedback: () => void;
}

/** isRecoveryAbortError 判断异常是否来自调用方主动取消。 */
const isRecoveryAbortError = (/* error 是捕获到的请求错误。 */ error: unknown): boolean => (
  error instanceof Error && (error.name === 'AbortError' || error.message === '请求已取消')
);

/** recoveryErrorMessage 把未知异常转换为可展示的中文错误文案。 */
const recoveryErrorMessage = (/* error 是捕获到的异常。 */ error: unknown, /* fallback 是默认兜底提示。 */ fallback: string): string => (
  error instanceof Error && error.message.trim() !== '' ? error.message : fallback
);

/** resolveActionNotice 返回人工核对动作成功后的中文反馈。 */
const resolveActionNotice = (/* action 是已完成的人工核对动作。 */ action: RecoveryResolveAction): string => {
  if (action === 'mark_sent') return '已将该记录标记为已发送';
  if (action === 'mark_skipped') return '已跳过该记录，不再自动补发';
  return '已允许重新领取并等待恢复重试';
};

/** useRecoveryPanel 管理恢复概览、账本筛选、手动触发扫描与人工核对状态。 */
export const useRecoveryPanel = (/* options 是可选的启用开关与查询上限。 */ options: UseRecoveryPanelOptions = {}): UseRecoveryPanelResult => {
  // enabled 控制面板未打开时是否跳过网络请求。
  const enabled = options.enabled ?? true;
  // limit 是单次账本查询的最大条数。
  const limit = options.limit ?? DEFAULT_RECOVERY_LEDGER_LIMIT;
  // [accounts, setAccounts] 保存可见账号的恢复进度列表。
  const [accounts, setAccounts] = useState<RecoveryAccountOverview[]>([]);
  // [summary, setSummary] 保存账本各状态汇总计数。
  const [summary, setSummary] = useState<RecoveryLedgerSummary>(EMPTY_RECOVERY_SUMMARY);
  // [schedulerEnabled, setSchedulerEnabled] 保存服务端调度器启用状态。
  const [schedulerEnabled, setSchedulerEnabled] = useState(true);
  // [entries, setEntries] 保存当前筛选条件下的账本记录列表。
  const [entries, setEntries] = useState<RecoveryLedgerEntry[]>([]);
  // [accountId, setAccountIdState] 保存当前账号筛选标识。
  const [accountId, setAccountIdState] = useState('');
  // [statusFilter, setStatusFilterState] = 保存当前账本状态筛选值。
  const [statusFilter, setStatusFilterState] = useState<RecoveryLedgerStatusFilter>('attention');
  // [loading, setLoading] 保存数据加载状态。
  const [loading, setLoading] = useState(false);
  // [error, setError] 保存最近一次失败提示。
  const [error, setError] = useState('');
  // [notice, setNotice] 保存最近一次手动操作反馈。
  const [notice, setNotice] = useState('');
  // [triggeringAccountId, setTriggeringAccountId] 保存正在触发扫描的账号标识。
  const [triggeringAccountId, setTriggeringAccountId] = useState('');
  // [resolvingEntryId, setResolvingEntryId] 保存正在提交人工核对的记录 ID。
  const [resolvingEntryId, setResolvingEntryId] = useState<number | null>(null);
  // [reloadKey, setReloadKey] 用于触发主动刷新。
  const [reloadKey, setReloadKey] = useState(0);
  // sequenceRef 记录最新加载请求代次，丢弃过期响应。
  const sequenceRef = useRef(0);
  // mountedRef 标识 Hook 是否仍处于挂载状态，防止异步写操作回写已卸载组件。
  const mountedRef = useRef(true);

  useEffect(/* mountEffect 维护挂载标记并在卸载时置为 false。 */ () => {
    mountedRef.current = true;
    return /* mountCleanup 在组件卸载时标记已卸载。 */ () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(/* loadEffect 在激活或筛选变更时并行加载恢复概览与账本列表。 */ () => {
    if (!enabled) return;
    // sequence 是本轮加载请求的代次编号。
    const sequence = ++sequenceRef.current;
    // controller 用于在筛选变化或卸载时取消在途请求。
    const controller = new AbortController();
    // cancelled 表示本轮 effect 是否已进入清理阶段。
    let cancelled = false;
    // runLoad 并行拉取概览与账本列表并按代次守卫写入状态。
    const runLoad = async (): Promise<void> => {
      setLoading(true);
      try {
        // [overview, ledgerEntries] 是并行返回的概览数据与账本列表。
        const [overview, ledgerEntries] = await Promise.all([
          fetchRecoveryOverview(accountId, { signal: controller.signal }),
          fetchRecoveryLedger({ accountId, status: statusFilter, limit }, { signal: controller.signal }),
        ]);
        if (cancelled || sequenceRef.current !== sequence || controller.signal.aborted) return;
        setAccounts(overview.accounts);
        setSummary(overview.summary);
        setSchedulerEnabled(overview.schedulerEnabled);
        setEntries(ledgerEntries);
        setError('');
      } catch (requestError /* requestError 是加载概览或账本时捕获的异常。 */) {
        if (cancelled || sequenceRef.current !== sequence || isRecoveryAbortError(requestError)) return;
        setError(recoveryErrorMessage(requestError, '恢复与核对数据加载失败'));
      } finally {
        if (!cancelled && sequenceRef.current === sequence) setLoading(false);
      }
    };
    void runLoad();
    return /* loadCleanup 取消在途请求并复位加载态。 */ () => {
      cancelled = true;
      controller.abort();
      if (sequenceRef.current === sequence) setLoading(false);
    };
  }, [enabled, accountId, statusFilter, limit, reloadKey]);

  // setAccountId 更新账号筛选条件。
  const setAccountId = useCallback(/* next 是新的账号筛选标识。 */ (next: string) => {
    setAccountIdState(next);
  }, []);

  // setStatusFilter 更新账本状态筛选条件。
  const setStatusFilter = useCallback(/* next 是新的账本状态筛选值。 */ (next: RecoveryLedgerStatusFilter) => {
    setStatusFilterState(next);
  }, []);

  // reload 递增刷新版本号以重新并行拉取概览与账本列表。
  const reload = useCallback(/* 主动刷新无需参数。 */ () => {
    setReloadKey(/* previous 是变更前的刷新版本号。 */ previous => previous + 1);
  }, []);

  // clearFeedback 清空错误与成功反馈文本。
  const clearFeedback = useCallback(/* 清空反馈无需参数。 */ () => {
    setError('');
    setNotice('');
  }, []);

  // triggerScan 调用手动触发接口，并根据调度结果刷新展示。
  const triggerScan = useCallback(
    /* targetAccountId 是待触发扫描的账号标识。 */ async (targetAccountId: string): Promise<void> => {
      setTriggeringAccountId(targetAccountId);
      setError('');
      setNotice('');
      try {
        // result 是服务端返回的触发调度结果。
        const result = await triggerAccountRecovery(targetAccountId);
        if (!mountedRef.current) return;
        setNotice(formatRecoveryTriggerMessage(result));
        setReloadKey(/* previous 是变更前的刷新版本号。 */ previous => previous + 1);
      } catch (requestError /* requestError 是手动触发恢复扫描时捕获的异常。 */) {
        if (!mountedRef.current || isRecoveryAbortError(requestError)) return;
        setError(recoveryErrorMessage(requestError, '触发恢复扫描失败'));
      } finally {
        if (mountedRef.current) setTriggeringAccountId('');
      }
    },
    [],
  );

  // resolveEntry 提交人工核对结论，成功后刷新概览计数与账本列表。
  const resolveEntry = useCallback(
    /* entryId 是待核对账本记录主键。 */ async (entryId: number, /* action 是要执行的人工核对动作。 */ action: RecoveryResolveAction): Promise<void> => {
      setResolvingEntryId(entryId);
      setError('');
      setNotice('');
      try {
        await resolveRecoveryLedgerEntry(entryId, action);
        if (!mountedRef.current) return;
        setNotice(resolveActionNotice(action));
        setReloadKey(/* previous 是变更前的刷新版本号。 */ previous => previous + 1);
      } catch (requestError /* requestError 是人工核对提交失败时捕获的异常。 */) {
        if (!mountedRef.current || isRecoveryAbortError(requestError)) return;
        setError(recoveryErrorMessage(requestError, '人工核对提交失败'));
      } finally {
        if (mountedRef.current) setResolvingEntryId(null);
      }
    },
    [],
  );

  return {
    accounts,
    summary,
    schedulerEnabled,
    entries,
    accountId,
    statusFilter,
    loading,
    error,
    notice,
    triggeringAccountId,
    resolvingEntryId,
    setAccountId,
    setStatusFilter,
    reload,
    triggerScan,
    resolveEntry,
    clearFeedback,
  };
};
