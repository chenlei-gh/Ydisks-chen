import React from 'react';
import type { ReadinessSnapshot } from '../types';
import { formatReadinessTimestamp } from '../view';

/** ReadinessSummaryProps 描述概览卡片接收的只读快照。 */
interface ReadinessSummaryProps {
  /** snapshot 是页面当前持有的服务端快照；它只被展示，组件不改写任何字段。 */
  snapshot: ReadinessSnapshot;
}

// ReadinessSummary 渲染自检概览：就绪结论、三项计数与快照生成时刻，全部直接来自服务端事实，不做本地重算。
const ReadinessSummary: React.FC<ReadinessSummaryProps> = ({ snapshot }) => (
  <section className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm" aria-labelledby="readiness-summary-heading">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <h2 id="readiness-summary-heading" className="text-lg font-extrabold text-slate-900">自检概览</h2>
      <span className="text-xs font-medium text-slate-500">快照生成于 {formatReadinessTimestamp(snapshot.generatedAt)}</span>
    </div>
    <div className="mt-4 grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4">
      <div className="rounded-2xl border border-slate-100 bg-slate-50 p-4">
        <p className="text-xs font-bold text-slate-500">是否具备开卖条件</p>
        <p className="mt-1 text-2xl font-extrabold text-slate-900">{snapshot.ready ? '已就绪' : '尚未就绪'}</p>
        <p className="mt-1 text-xs text-slate-500">{snapshot.ready ? '当前没有阻塞开卖的检查项' : '当前存在阻塞开卖的检查项'}</p>
      </div>
      <div className="rounded-2xl border border-slate-100 bg-slate-50 p-4">
        <p className="text-xs font-bold text-slate-500">阻塞开卖</p>
        <p className="mt-1 text-2xl font-extrabold text-slate-900">{snapshot.blockingCount}</p>
        <p className="mt-1 text-xs text-slate-500">失败即阻塞开卖的检查项条数</p>
      </div>
      <div className="rounded-2xl border border-slate-100 bg-slate-50 p-4">
        <p className="text-xs font-bold text-slate-500">存在隐患</p>
        <p className="mt-1 text-2xl font-extrabold text-slate-900">{snapshot.warningCount}</p>
        <p className="mt-1 text-xs text-slate-500">不阻塞开卖但建议处理的检查项条数</p>
      </div>
      <div className="rounded-2xl border border-slate-100 bg-slate-50 p-4">
        <p className="text-xs font-bold text-slate-500">尚未检测</p>
        <p className="mt-1 text-2xl font-extrabold text-slate-900">{snapshot.notRunCount}</p>
        <p className="mt-1 text-xs text-slate-500">必须由你显式点击深度检测才会执行的检查项条数</p>
      </div>
    </div>
  </section>
);

export default ReadinessSummary;
