import React from 'react';
import { formatRepricePlatformContact, formatRepriceStatus, formatUnixSeconds, formatYuan } from '../format';
import { RESALE_REPRICE_SHARED_QUOTA_NOTE, RESALE_REPRICE_SOURCE_LISTED_ITEM, type ResaleRepriceEvent } from '../types';
import { RESALE_DRAFT_CARD_CLASS } from './resaleDraftRepriceFormat';

/** ResaleRepriceAuditProps 描述只读改价审计列表的事件、读取状态与独立错误文案。 */
export interface ResaleRepriceAuditProps {
  /** repriceEvents 是服务端按时间倒序返回的追加式改价尝试记录，组件不修改或删除其中任何一行。 */
  repriceEvents: ResaleRepriceEvent[];
  /** repriceLoading 表示审计读取是否在飞，用于展示等待文案并抑制空态闪烁。 */
  repriceLoading: boolean;
  /** repriceError 是审计读取的用户可见失败原因；空串表示最近一次读取没有失败。 */
  repriceError: string;
}

/**
 * formatRepriceAuditPrice 按审计结论解释 afterPrice，避免把目标价或未确认回读价误写成平台生效价。
 * 只有 applied 能称为生效价；uncertain 的非零值只能称为未确认回读价，其余状态一律明确为价格未变。
 */
const formatRepriceAuditPrice = (/* event 是当前需要解释价格语义的改价审计记录。 */ event: ResaleRepriceEvent): string => {
  if (event.status === 'applied') return `生效价 ${formatYuan(event.afterPrice)}`;
  if (event.status === 'uncertain' && event.afterPrice !== '0.00') return `未确认回读价 ${formatYuan(event.afterPrice)}`;
  return '价格未变';
};

/** ResaleRepriceAudit 展示追加式改价事实、平台联系事实与价格语义，不提供任何修改、删除或重放入口。 */
const ResaleRepriceAudit: React.FC<ResaleRepriceAuditProps> = ({ repriceEvents, repriceLoading, repriceError }) => (
  <section className={RESALE_DRAFT_CARD_CLASS} aria-labelledby="resale-reprice-audit-title">
    <h2 id="resale-reprice-audit-title" className="font-black text-slate-900">改价审计</h2>
    <p className="mt-1 text-xs text-slate-500">每一次改价尝试（含被本地闸门拦下）都会追加一行；审计是只读事实记录，不提供修改或删除入口。</p>
    <p className="mt-1 text-xs text-slate-500">{RESALE_REPRICE_SHARED_QUOTA_NOTE}</p>
    {repriceError !== '' && <p className="mt-3 text-xs font-bold text-amber-700">改价审计读取失败：{repriceError}</p>}
    {repriceLoading && <p className="mt-3 text-xs text-slate-500">正在读取改价审计…</p>}
    {!repriceLoading && repriceEvents.length === 0 && !repriceError && <p className="mt-3 text-sm text-slate-500">还没有改价尝试。</p>}
    {repriceEvents.length > 0 && (
      <ol className="mt-4 space-y-2 text-xs">
        {repriceEvents.map(/* event 是当前审计列表中的单条改价尝试记录。 */ event => (
          <li key={event.id} className="rounded-2xl bg-slate-50 p-3">
            <p className="font-bold text-slate-900">{formatRepriceStatus(event.status)} · {formatRepricePlatformContact(event.platformContacted)} · {formatUnixSeconds(event.createdAt)}{event.source === 'managed' && <span className="ml-1 rounded bg-amber-100 px-1.5 py-0.5 font-bold text-amber-800">托管</span>}</p>
            <p className="mt-1 text-slate-600">采购单 #{event.purchaseId} · {event.draftId === 0 ? RESALE_REPRICE_SOURCE_LISTED_ITEM : `草稿 #${event.draftId}`} · 账号 {event.cookieId || '未确认'} · 商品 {event.itemId || '未确认'}</p>
            <p className="mt-1 text-slate-600">改前 {formatYuan(event.beforePrice)} → {formatRepriceAuditPrice(event)} · 冻结底价 {formatYuan(event.floorPrice)}</p>
            <p className="mt-1 text-slate-600">{event.reason}</p>
          </li>
        ))}
      </ol>
    )}
  </section>
);

export default ResaleRepriceAudit;
