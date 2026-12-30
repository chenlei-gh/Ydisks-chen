import { TrendingDown } from 'lucide-react';
import React from 'react';
import { formatYuan } from '../format';
import type { ResaleDraft } from '../types';
import { RESALE_DRAFT_FIELD_INPUT_CLASS, RESALE_DRAFT_SECONDARY_ACTION_CLASS } from './resaleDraftRepriceFormat';

/** RESALE_REPRICE_PRICE_LABEL 是线上改价目标价输入框的专属标签，避免与草稿编辑器的发布售价混淆。 */
export const RESALE_REPRICE_PRICE_LABEL = '目标价（元）';

/**
 * RESALE_REPRICE_CONFIRM 是改价前的二次确认文案。
 * 改价会真实改变线上在售价格且无法由系统回滚，因此必须明确说明一次调用只发起一次平台请求，
 * 以及结果不确定时禁止自动重放、必须人工核对。
 */
export const RESALE_REPRICE_CONFIRM = '确定把这件已上架商品改价到目标价吗？本次会向平台发起恰好一次真实改价请求；结果不确定时不会自动重放，必须人工核对。';

/** RESALE_REPRICE_DIRECTION_HINT 说明本批只允许降价，最终方向由持有平台当前售价的服务端核对。 */
const RESALE_REPRICE_DIRECTION_HINT = '目标价必须低于平台当前售价，本批只做降价；页面读不到平台当前价，最终是否成立由服务端核对。';

/** ResaleRepricePanelProps 描述受控改价面板所需的草稿事实、目标价输入与提交回调。 */
export interface ResaleRepricePanelProps {
  /** item 是当前打开改价面板的已上架草稿；发布价仅作参考，不会被改价动作覆盖。 */
  item: ResaleDraft;
  /** price 是使用者正在输入的目标价元字符串，由父页面持有以便切换草稿时统一清空。 */
  price: string;
  /** repricing 表示一次平台改价是否在飞，用于禁用重复提交与关闭操作。 */
  repricing: boolean;
  /** onPriceChange 在目标价输入变化时回写父页面，输入本身不发起任何请求。 */
  onPriceChange: (/* price 是最新目标价元字符串。 */ price: string) => void;
  /** onSubmit 在点击提交时由父页面校验目标价并打开二次确认框，此阶段尚不发起平台请求。 */
  onSubmit: (/* item 是本次请求改价的已上架草稿。 */ item: ResaleDraft) => void;
  /** onClose 关闭面板并丢弃尚未提交的目标价，不影响已写入的审计。 */
  onClose: () => void;
}

/** ResaleRepricePanel 展示单件已上架草稿的受控降价入口；真实平台请求仍由父页面在二次确认后触发。 */
const ResaleRepricePanel: React.FC<ResaleRepricePanelProps> = ({ item, price, repricing, onPriceChange, onSubmit, onClose }) => (
  <section className="mt-4 rounded-2xl border border-amber-200 bg-amber-50/60 p-4 text-xs" aria-label={`改价 ${item.title}`}>
    <p className="font-bold text-amber-900">受控改价：草稿发布价 {formatYuan(item.price)} 只作参考，改价不会修改草稿</p>
    <p className="mt-2 text-slate-600">{RESALE_REPRICE_DIRECTION_HINT}</p>
    <div className="mt-3 space-y-2">
      <label htmlFor={`resale-reprice-price-${item.id}`} className="block font-bold text-gray-800">{RESALE_REPRICE_PRICE_LABEL}</label>
      <input id={`resale-reprice-price-${item.id}`} value={price} onChange={/* priceChange 更新目标价，输入本身不发起任何平台请求。 */ event => onPriceChange(event.target.value)} placeholder="例如：188.00" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
    </div>
    <div className="mt-3 flex gap-2">
      <button type="button" disabled={repricing} onClick={/* submitReprice 校验目标价并打开改价确认框。 */ () => onSubmit(item)} className="inline-flex items-center gap-1.5 rounded-lg bg-slate-950 px-3 py-2 font-bold text-white disabled:opacity-50"><TrendingDown className="h-3.5 w-3.5" />{repricing ? '正在改价…' : '提交改价'}</button>
      <button type="button" disabled={repricing} onClick={onClose} className={RESALE_DRAFT_SECONDARY_ACTION_CLASS}>取消改价</button>
    </div>
  </section>
);

export default ResaleRepricePanel;
