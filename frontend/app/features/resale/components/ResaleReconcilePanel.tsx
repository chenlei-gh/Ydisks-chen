import React from 'react';
import { formatOrderStatus, formatOptionalNote, formatUnixSeconds, formatYuan } from '../format';
import { useResaleReconcileCases, useResaleReconcileSettings } from '../reconcileHooks';
import { reconcileCaseTypeLabel, type ResaleReconcileCase } from '../reconcileTypes';

/** ResaleReconcilePanelProps 描述对账面板需要的刷新令牌与按单预填回调。 */
export interface ResaleReconcilePanelProps {
  /** refreshToken 每次递增都触发重新读取待办列表；退货登记成功后由页面递增。 */
  refreshToken: number;
  /** onPrefillReturn 在使用者点击按单预填退货时回调该待办，由页面负责切换采购单并打开退货浮窗。 */
  onPrefillReturn: (item: ResaleReconcileCase) => void;
}

/**
 * ResaleReconcilePanel 展示自动对账开关与待人工核对列表。
 * 退款退货待核对使用琥珀色高亮并提供按单预填退货入口；每条待办可单独结案或忽略。
 * 面板只读本地数据，不发起任何平台请求。
 */
const ResaleReconcilePanel: React.FC<ResaleReconcilePanelProps> = ({ refreshToken, onPrefillReturn }) => {
  // settings 是自动对账开关状态与写入动作。
  const { enabled, loading: settingsLoading, saving: settingsSaving, error: settingsError, setEnabled } = useResaleReconcileSettings();
  // reconcile 是待核对列表、处理中主键、错误提示与状态更新动作。
  const { cases, loading: casesLoading, processingId, error: casesError, updateStatus } = useResaleReconcileCases(refreshToken);

  return (
    <section className="space-y-4" aria-labelledby="resale-reconcile-title">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 id="resale-reconcile-title" className="font-black text-slate-900">自动成交与退款对账</h2>
        <label htmlFor="resale-reconcile-enabled" className="flex cursor-pointer items-center gap-2 text-sm text-slate-700">
          <input
            id="resale-reconcile-enabled"
            type="checkbox"
            checked={enabled}
            disabled={settingsLoading || settingsSaving}
            onChange={/* event 读取复选框最新选中状态并写入开关。 */ event => void setEnabled(event.target.checked)}
            className="h-4 w-4 accent-sky-600"
          />
          <span>开启唯一匹配订单自动成交与退款对账（默认关闭）</span>
        </label>
      </div>
      <p className="text-xs text-slate-500">开启后系统只对唯一匹配的订单自动登记成交与退款；无法唯一匹配的订单进入下方待人工核对列表。</p>
      {settingsLoading && <p className="text-xs text-slate-500">正在读取自动对账开关…</p>}
      {settingsSaving && <p className="text-xs text-slate-500">正在保存自动对账开关…</p>}
      {settingsError !== '' && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{settingsError}</div>}

      <h3 className="font-bold text-slate-900">待人工核对</h3>
      {casesError !== '' && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{casesError}</div>}
      {casesLoading && cases.length === 0 && <p className="text-sm text-slate-500">正在读取待核对的对账项…</p>}
      {!casesLoading && cases.length === 0 && (
        <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500">暂无待核对的对账项</div>
      )}
      <div className="grid gap-4 md:grid-cols-2">
        {cases.map(/* item 是待核对列表中的单条对账待办。 */ item => {
          // isReturn 表示该待办属于退款退货，需要琥珀色高亮并提供按单预填退货入口。
          const isReturn = item.caseType === 'return_reconcile';
          // busy 表示该条待办正在结案或忽略中，用于禁用按钮防止重复提交。
          const busy = processingId === item.id || processingId !== null;
          return (
            <article key={item.id} className={`rounded-3xl border bg-white p-5 shadow-sm ${isReturn ? 'border-amber-300 bg-amber-50' : 'border-slate-200'}`}>
              <div className="flex items-start justify-between gap-4">
                <div className="min-w-0">
                  <h4 className="font-black text-slate-900">订单 {item.orderId}</h4>
                  <p className="mt-1 text-xs text-slate-500">创建于 {formatUnixSeconds(item.createdAt)} · 商品 {item.itemId}</p>
                </div>
                <span className={`shrink-0 rounded-full px-2.5 py-1 text-[11px] font-bold ${isReturn ? 'bg-amber-100 text-amber-800' : 'bg-sky-50 text-sky-700'}`}>{reconcileCaseTypeLabel(item.caseType)}</span>
              </div>
              <dl className="mt-4 grid grid-cols-2 gap-2 rounded-2xl bg-white/70 p-3 text-xs md:grid-cols-3">
                <div><dt className="text-slate-500">订单金额</dt><dd className="mt-0.5 font-black text-slate-900">{formatYuan(item.amount)}</dd></div>
                <div><dt className="text-slate-500">订单状态</dt><dd className="mt-0.5 font-bold text-slate-700">{formatOrderStatus(item.orderStatus)}</dd></div>
                <div><dt className="text-slate-500">关联采购单</dt><dd className="mt-0.5 font-bold text-slate-700">{item.purchaseId > 0 ? `#${item.purchaseId}` : '未知'}</dd></div>
              </dl>
              <p className="mt-3 text-xs leading-5 text-slate-600">核对原因：{formatOptionalNote(item.reason, '服务端未给出原因')}</p>
              <div className="mt-4 flex flex-wrap justify-end gap-2">
                {isReturn && (
                  <button type="button" disabled={busy} onClick={/* callback 把该待办交给页面按单预填退货。 */ () => onPrefillReturn(item)} className="inline-flex items-center gap-2 rounded-xl bg-amber-600 px-4 py-2 text-xs font-bold text-white transition-colors hover:bg-amber-700 disabled:cursor-not-allowed disabled:opacity-50">按此单预填退货</button>
                )}
                <button type="button" disabled={busy} onClick={/* callback 结案该待办。 */ () => void updateStatus(item.id, 'resolved')} className="rounded-xl bg-slate-950 px-4 py-2 text-xs font-bold text-white transition-colors hover:bg-slate-800 disabled:cursor-not-allowed disabled:opacity-50">结案</button>
                <button type="button" disabled={busy} onClick={/* callback 忽略该待办。 */ () => void updateStatus(item.id, 'dismissed')} className="rounded-xl bg-gray-100 px-4 py-2 text-xs font-bold text-gray-700 transition-colors hover:bg-gray-200 disabled:cursor-not-allowed disabled:opacity-50">忽略</button>
              </div>
            </article>
          );
        })}
      </div>
    </section>
  );
};

export { ResaleReconcilePanel };
export default ResaleReconcilePanel;
