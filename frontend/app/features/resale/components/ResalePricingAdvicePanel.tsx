import type React from 'react';
import type { ResalePricingAdvicePanelProps } from '../assistTypes';
import { formatAssistCents } from './assistDisplay';

/** 三档定价建议面板只展示本地测算结果并转发用户请求，不修改采购单价格，也不暴露冻结底价给外部模型。 */
export const ResalePricingAdvicePanel: React.FC<ResalePricingAdvicePanelProps> = ({ purchaseId, advice, loading, error, onRequest }) => {
  // handleRequest 用当前卡片对应的采购单主键发起一次定价建议，避免串用其他卡片的主键。
  const handleRequest = (): void => {
    onRequest(purchaseId);
  };

  return (
    <section aria-label={`三档定价建议 ${purchaseId}`} className="mt-3 rounded-xl border border-indigo-100 bg-indigo-50 p-4 text-sm text-slate-700">
      <h3 className="font-bold text-slate-900">三档定价建议</h3>
      <p className="mt-1 text-xs text-slate-500">只读本地采购与已落库行情，零平台请求、不改价、底价不发送给模型；建议仅供人工参考</p>
      <button type="button" disabled={loading} onClick={handleRequest} className="mt-3 rounded-lg bg-indigo-700 px-4 py-2 text-sm font-bold text-white disabled:opacity-50">{loading ? '正在测算…' : '三档定价建议'}</button>
      {error !== '' && <p className="mt-2 text-xs text-red-700">{error}</p>}
      {advice !== null && (
        <div className="mt-4 space-y-2">
          <p>冻结底价：{formatAssistCents(advice.floorCents)}</p>
          <p>挂牌价建议：{formatAssistCents(advice.listPriceCents)}</p>
          <p>心理成交价建议：{formatAssistCents(advice.targetPriceCents)}</p>
          {advice.bandStatus === 'ok' ? (
            <p>行情保守区间：{formatAssistCents(advice.marketLowerCents)} ~ {formatAssistCents(advice.marketUpperCents)}</p>
          ) : (
            <p>暂无可用行情区间（详见下方说明）</p>
          )}
          <p className="text-xs font-bold text-indigo-800">三档建议均不低于冻结底价，仅供人工核对参考，不会自动改价</p>
          {advice.notes.length > 0 && (
            <ul aria-label="定价建议说明" className="list-inside list-disc text-xs text-slate-600">
              {advice.notes.map(/* note 是单条定价或行情限制说明；index 用于区分重复说明。 */ (note, index) => <li key={`${note}-${index}`}>{note}</li>)}
            </ul>
          )}
        </div>
      )}
    </section>
  );
};

export default ResalePricingAdvicePanel;
