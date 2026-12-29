import React, { useState } from 'react';
import { Play, RefreshCw } from 'lucide-react';
import { PageHeader } from '../../../../shared/ui/PageHeader';
import StatusNotice, { type StatusNoticeState, type StatusNoticeTone } from '../../../../shared/ui/StatusNotice';
import ReadinessCheckGroup from '../components/ReadinessCheckGroup';
import ReadinessDraftPanel from '../components/ReadinessDraftPanel';
import ReadinessSummary from '../components/ReadinessSummary';
import { useReadinessAccounts, useReadinessDrafts, useReadinessSnapshot } from '../hooks';
import { groupReadinessChecks, readinessActionKeys } from '../view';

// ReadinessPanel 是开卖就绪自检面板的路由级页面入口，默认导出供应用壳按路由懒加载。
// 页面只组合快照读取、显式深度检测与草拟写入三组状态；它自身不发起任何请求，也不持有任何服务端数据。
// 打开页面只读取只读快照：会消耗 AI token 或真实发出通知的动作只能由使用者点击按钮触发。
const ReadinessPanel: React.FC = () => {
  // snapshotState 汇总只读快照读取与显式深度检测的状态和动作；挂载时只有快照读取会发生。
  const snapshotState = useReadinessSnapshot();
  // accountsState 汇总草拟账号下拉需要的非敏感账号摘要读取状态和动作。
  const accountsState = useReadinessAccounts();
  // draftsState 汇总草拟、逐条勾选与既有写入端点编排的状态和动作。
  const draftsState = useReadinessDrafts();
  // selectedActionKeys 是使用者当前勾选待执行的动作键集合；它属于瞬时界面状态，勾选本身零请求、零 token、零外部副作用。
  const [selectedActionKeys, setSelectedActionKeys] = useState<string[]>([]);
  // notice 保存当前页内操作反馈的文案与色调；null 表示当前没有反馈，请求失败由快照域告警横幅单独承载。
  const [notice, setNotice] = useState<StatusNoticeState | null>(null);

  // snapshot 是页面当前持有的服务端快照，并叠加本次会话内已执行的深度检测结论；尚未读取成功时为 null。
  const snapshot = snapshotState.snapshot;
  // availableKeys 是当前快照里全部可显式触发的动作键；它由快照直接派生，不写入 state。
  const availableKeys = snapshot ? readinessActionKeys(snapshot.checks) : [];
  // groups 是按业务域聚合后的检查项展示单元；它由快照直接派生，保持接口给出的分组顺序。
  const groups = snapshot ? groupReadinessChecks(snapshot.checks) : [];
  // selectedAvailableCount 是当前仍然有效的勾选条数；快照重读后已消失的动作键不计入，避免计数与可见勾选框不一致。
  const selectedAvailableCount = selectedActionKeys.filter(/* key 是使用者已勾选的单个动作键。 */ key => availableKeys.includes(key)).length;

  // showNotice 写入一条页内操作反馈并替换上一条；同一时刻只保留最新一条，避免多条提示堆叠遮挡检查项列表。
  const showNotice = (message: string, tone: StatusNoticeTone): void => {
    setNotice({ message, tone });
  };

  // toggleActionKey 切换单个动作键的勾选状态；下一值依赖上一个值，因此使用函数式更新，勾选本身不发起任何请求。
  const toggleActionKey = (actionKey: string): void => {
    setSelectedActionKeys(/* previous 是当前的勾选集合。 */ previous => (previous.includes(actionKey)
      ? previous.filter(/* current 是当前保留的动作键。 */ current => current !== actionKey)
      : [...previous, actionKey]));
  };

  // runSelectedChecks 只提交当前快照里仍然存在的动作键，避免把过期快照里的动作键发给服务端。
  // 空集合由快照域状态与 API 适配层双重拦下且不发请求，因此这里不再重复本地提示。
  const runSelectedChecks = (): void => {
    // requestedKeys 是本次真正提交的动作键；快照重读后已消失的勾选会被丢弃。
    const requestedKeys = selectedActionKeys.filter(/* key 是使用者已勾选的单个动作键。 */ key => availableKeys.includes(key));
    void snapshotState.runChecks(requestedKeys).then(/* executed 是本次深度检测是否有结论落地。 */ executed => {
      if (executed) showNotice('深度检测已完成，结论已并入上方自检概览与各分组。', 'success');
    });
  };

  // reloadSnapshot 取消上一次读取并重新读取只读快照；该动作零平台请求、零 token、零外部副作用。
  const reloadSnapshot = (): void => {
    void snapshotState.loadSnapshot().catch(/* reloadError 是重新读取的失败原因；快照域已保存固定中文提示。 */ () => undefined);
  };

  return (
    <div className="min-w-0 space-y-8 animate-fade-in">
      {snapshotState.error && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{snapshotState.error}</div>}
      <StatusNotice message={notice?.message ?? ''} tone={notice?.tone} onDismiss={/* dismissNotice 使用者关闭当前操作反馈。 */ () => setNotice(null)} />
      <PageHeader title="开卖就绪" description="读取自检快照不重跑任何检查；会消耗 AI token 或真实发出通知的检查项必须由你显式点击深度检测。">
        <button type="button" disabled={snapshotState.loading} onClick={/* reloadAction 使用者显式重新读取只读快照。 */ () => reloadSnapshot()} className="inline-flex items-center gap-2 rounded-xl border border-slate-200 bg-white px-4 py-2.5 text-sm font-bold text-slate-700 transition-colors hover:bg-slate-50 disabled:opacity-50">
          <RefreshCw className="h-4 w-4" />{snapshotState.loading ? '正在读取快照…' : '重新读取快照'}
        </button>
      </PageHeader>

      {!snapshot && (
        <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500">
          {snapshotState.loading ? '正在读取自检快照…' : '尚未读取到自检快照，请点击「重新读取快照」。'}
        </div>
      )}
      {snapshot && <ReadinessSummary snapshot={snapshot} />}

      <section className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm" aria-labelledby="readiness-deep-check-heading">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 id="readiness-deep-check-heading" className="text-lg font-extrabold text-slate-900">深度检测</h2>
          <span className="text-xs font-medium text-slate-500">已勾选 {selectedAvailableCount} 项</span>
        </div>
        <p className="mt-1 text-xs text-slate-500">深度检测会真实调用一次 AI 或真实发送一条测试通知，因此只在你点击下方按钮时执行；勾选本身不产生任何请求。</p>
        <div className="mt-5 flex flex-wrap items-center justify-between gap-3">
          <p className="text-xs text-slate-500">未勾选任何项时点击会被本地拦下，不会向服务端提交空的动作键集合。</p>
          <button type="button" disabled={snapshotState.checking} onClick={/* runChecksAction 使用者显式执行一次深度检测。 */ () => runSelectedChecks()} className="inline-flex items-center gap-2 rounded-xl bg-slate-950 px-5 py-2.5 text-sm font-bold text-white transition-colors hover:bg-slate-800 disabled:opacity-50">
            <Play className="h-4 w-4" />{snapshotState.checking ? '正在检测…' : '执行深度检测'}
          </button>
        </div>
      </section>

      {groups.map(/* group 是按业务域聚合后的单个展示单元。 */ group => (
        <ReadinessCheckGroup key={group.group} group={group} selectedActionKeys={selectedActionKeys} onToggleActionKey={toggleActionKey} checking={snapshotState.checking} />
      ))}

      <ReadinessDraftPanel accounts={accountsState} categorySuggestions={snapshot?.categorySuggestions ?? []} drafts={draftsState} />
    </div>
  );
};

export default ReadinessPanel;
