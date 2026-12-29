import { TrendingDown, X } from 'lucide-react';
import React, { useEffect, useState } from 'react';
import ConfirmDialog from '../../../../shared/ui/ConfirmDialog';
import { parseResaleFloorYuanCents } from '../format';
import { useResaleListedItemReprice } from '../hooks';
import {
  RESALE_LISTED_ITEM_PANEL_CLOSE,
  RESALE_LISTED_ITEM_REPRICE_APPLIED,
  RESALE_LISTED_ITEM_REPRICE_APPLIED_PRICE,
  RESALE_LISTED_ITEM_REPRICE_BEFORE,
  RESALE_LISTED_ITEM_REPRICE_CHECKING,
  RESALE_LISTED_ITEM_REPRICE_CONFIRM,
  RESALE_LISTED_ITEM_REPRICE_CONFIRM_CANCEL,
  RESALE_LISTED_ITEM_REPRICE_CONFIRM_LABEL,
  RESALE_LISTED_ITEM_REPRICE_CONFIRM_TITLE,
  RESALE_LISTED_ITEM_REPRICE_FLOOR,
  RESALE_LISTED_ITEM_REPRICE_HAS_DRAFT,
  RESALE_LISTED_ITEM_REPRICE_NOT_APPLIED,
  RESALE_LISTED_ITEM_REPRICE_PANEL_TITLE,
  RESALE_LISTED_ITEM_REPRICE_PRICE_INVALID,
  RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL,
  RESALE_LISTED_ITEM_REPRICE_SKIPPED,
  RESALE_LISTED_ITEM_REPRICE_SUBMIT,
  RESALE_LISTED_ITEM_REPRICE_SUBMITTING,
  RESALE_LISTED_ITEM_REPRICE_TARGET_PREFIX,
  RESALE_REPRICE_SHARED_QUOTA_NOTE,
  type ResaleListedItemRepriceResult,
} from '../types';

/** ResaleListedItemRepricePanelProps 描述老商品改价面板从台账卡片接收的输入与回调。 */
export interface ResaleListedItemRepricePanelProps {
  /** purchaseId 是被改价的已上架采购单主键；面板一次只服务这一张采购单，不提供批量或列表改价。 */
  purchaseId: number;
  /** onClose 在使用者关闭面板时触发；面板内未提交的目标价随卸载一起作废。 */
  onClose: () => void;
}

/**
 * hasTrustedAmount 判断金额是否可用于展示。
 * 服务端对未取得可信平台快照与底价未确认都给出 "0.00"，此时渲染金额会被读成零元，因此该行一律不渲染。
 */
const hasTrustedAmount = (amount: /* amount 是服务端给出的元字符串金额。 */ string): boolean => amount.trim() !== '' && amount.trim() !== '0.00';

/**
 * repriceOutcomeText 把一次改价结论翻译成使用者可执行的中文结论文本。
 * skipped 为真时平台零请求，两个价格都不是新平台事实，因此只陈述「平台零请求」而不展示任何价格变动；
 * appliedPrice 为 "0.00" 时价格未生效，必须明说未生效而不是渲染成零元。
 */
const repriceOutcomeText = (outcome: /* outcome 是本次改价的直接结论。 */ ResaleListedItemRepriceResult): string => {
  if (outcome.skipped) return RESALE_LISTED_ITEM_REPRICE_SKIPPED;
  if (!hasTrustedAmount(outcome.appliedPrice)) return RESALE_LISTED_ITEM_REPRICE_NOT_APPLIED;
  return RESALE_LISTED_ITEM_REPRICE_APPLIED;
};

/**
 * 老商品受控改价面板；只服务一张已接入的采购单，一次点击恰好对应一次平台改价请求。
 * 面板先核对本地草稿表：该采购单已有上架草稿时必须改走草稿页，本面板不提供任何绕过入口。
 * 改价会真实改变线上在售价格且无法由系统回滚，因此必须经过确认框二次确认才发起请求。
 */
const ResaleListedItemRepricePanel: React.FC<ResaleListedItemRepricePanelProps> = ({ purchaseId, onClose }) => {
  // repriceState 是草稿占用核对、改价提交与结论状态；核对零平台请求，改价一次调用对应一次平台请求。
  const { drafts, checkingDrafts, repricing, repriceError, result, loadDraftsForReprice, repriceListedItem } = useResaleListedItemReprice();
  // targetPrice 保存使用者输入的目标价原文；空串表示尚未填写，提交前会被本地拦下。
  const [targetPrice, setTargetPrice] = useState('');
  // localError 保存提交前的本地校验提示；它是瞬时界面状态，与 Hook 里的服务端错误分开。
  const [localError, setLocalError] = useState('');
  // confirmOpen 表示二次确认框是否打开；只有用户点了提交按钮才会打开，打开本身不发起任何请求。
  const [confirmOpen, setConfirmOpen] = useState(false);
  // draftsVerified 表示草稿占用核对已成功读到完整草稿表；它是异步生命周期事实，不可由 drafts 派生。
  // 核对失败时它恒为 false：此时面板必须撤回改价入口，否则等于在没核对的情况下放行一次真实平台改价。
  const [draftsVerified, setDraftsVerified] = useState(false);

  // 首屏核对当前采购单是否已被上架草稿占用；该读取只读本地草稿表，零平台请求，卸载后由 Hook 取消请求。
  // 切换目标采购单时必须重新核对并清空上一张单的目标价：给采购单 A 填的价格绝不能被提交给采购单 B。
  useEffect(/* 首屏副作用在面板挂载或目标采购单变化时重新核对草稿占用。 */ () => {
    // active 表示本次核对仍是当前有效的那一次；面板卸载或目标采购单变化后，过期核对的回调不得写入状态。
    let active = true;
    setDraftsVerified(false);
    setTargetPrice('');
    setLocalError('');
    setConfirmOpen(false);
    void loadDraftsForReprice()
      .then(/* verified 表示本次核对已读到完整草稿表；Hook 在取消时不抛错，因此该分支只代表读取成功。 */ () => {
        if (active) setDraftsVerified(true);
      })
      .catch(/* verificationFailure 是本次核对失败原因；Hook 已写入中文错误，面板只需撤回改价入口。 */ () => {
        if (active) setDraftsVerified(false);
      });
    return /* 当前清理函数让过期核对的回调失效。 */ () => {
      active = false;
    };
  }, [loadDraftsForReprice, purchaseId]);

  // occupiedByDraft 表示该采购单名下是否已有上架草稿；已有草稿时改价必须走草稿页，本面板不提供改价入口。
  const occupiedByDraft = drafts.some(/* draft 是当前用户的单条上架草稿。 */ draft => draft.purchaseId === purchaseId);

  // requestRepriceConfirm 校验目标价并打开二次确认框；空串、非正与格式非法都在本地拦下，绝不发起必然被拒的平台请求。
  const requestRepriceConfirm = (): void => {
    // priceCents 是把目标价原文解析出的分值；null 表示格式非法。
    const priceCents = parseResaleFloorYuanCents(targetPrice);
    if (targetPrice.trim() === '' || priceCents === null || priceCents <= 0) {
      setLocalError(RESALE_LISTED_ITEM_REPRICE_PRICE_INVALID);
      return;
    }
    setLocalError('');
    setConfirmOpen(true);
  };

  // confirmReprice 执行使用者已确认的改价；一次点击恰好对应一次平台改价请求，绝不重试、绝不重放。
  const confirmReprice = async (): Promise<void> => {
    setConfirmOpen(false);
    // submittedPrice 是本次已确认的目标价文本；确认框关闭后该值不再可用，因此先读出。
    const submittedPrice = targetPrice;
    try {
      // outcome 是本次改价的直接结论；null 表示在飞期间重复调用被忽略，此时不得覆盖任何提示。
      const outcome = await repriceListedItem(purchaseId, submittedPrice);
      if (outcome === null) return;
      setTargetPrice('');
    } catch (/* repriceFailure 是本次改价失败原因；429 与 409 已由 Hook 翻译成可区分的中文提示。 */ repriceFailure) {
      // 失败提示一律取 Hook 已改写的 repriceError：429 频率受限与 409 熔断必须保持一眼可区分，
      // 且绝不把本次抛出的原始报错直接展示给使用者。面板保持打开，失败原因需要使用者读到。
      void repriceFailure;
    }
  };

  // visibleError 是当前要展示给使用者的错误；本地校验提示优先，因为它描述的是用户刚做的动作。
  const visibleError = localError !== '' ? localError : repriceError;

  return (
    <section className="mt-4 rounded-2xl border border-amber-200 bg-amber-50/60 p-4 text-xs" aria-labelledby={`resale-listed-item-reprice-title-${purchaseId}`}>
      <div className="flex items-start justify-between gap-4">
        <h3 id={`resale-listed-item-reprice-title-${purchaseId}`} className="font-bold text-amber-900">{RESALE_LISTED_ITEM_REPRICE_PANEL_TITLE}（{RESALE_LISTED_ITEM_REPRICE_TARGET_PREFIX}{purchaseId}）</h3>
        <button type="button" onClick={onClose} className="inline-flex items-center gap-1.5 rounded-lg bg-white px-3 py-1.5 font-bold text-slate-700"><X className="h-3.5 w-3.5" />{RESALE_LISTED_ITEM_PANEL_CLOSE}</button>
      </div>

      <p className="mt-2 text-slate-600">{RESALE_REPRICE_SHARED_QUOTA_NOTE}</p>
      {checkingDrafts && <p className="mt-2 text-slate-500">{RESALE_LISTED_ITEM_REPRICE_CHECKING}</p>}
      {draftsVerified && occupiedByDraft && <p className="mt-2 font-bold text-amber-800">{RESALE_LISTED_ITEM_REPRICE_HAS_DRAFT}</p>}

      {draftsVerified && !occupiedByDraft && (
        <div className="mt-3 space-y-2">
          <label htmlFor={`resale-listed-item-reprice-price-${purchaseId}`} className="block font-bold text-gray-800">{RESALE_LISTED_ITEM_REPRICE_PRICE_LABEL}</label>
          <input
            id={`resale-listed-item-reprice-price-${purchaseId}`}
            value={targetPrice}
            onChange={/* priceChange 记录目标价输入原文，输入本身不发起任何平台请求。 */ event => setTargetPrice(event.target.value)}
            placeholder="例如：188.00"
            className="ios-input w-full rounded-xl px-4 py-3"
          />
          <div className="mt-3 flex gap-2">
            <button type="button" disabled={repricing} onClick={requestRepriceConfirm} className="inline-flex items-center gap-1.5 rounded-lg bg-slate-950 px-3 py-2 font-bold text-white disabled:opacity-50"><TrendingDown className="h-3.5 w-3.5" />{repricing ? RESALE_LISTED_ITEM_REPRICE_SUBMITTING : RESALE_LISTED_ITEM_REPRICE_SUBMIT}</button>
          </div>
        </div>
      )}

      {visibleError !== '' && <p className="mt-3 font-bold text-amber-700">{visibleError}</p>}

      {result !== null && (
        <div className="mt-3 space-y-1 text-slate-700">
          <p className="font-bold text-amber-900">{repriceOutcomeText(result)}</p>
          {!result.skipped && hasTrustedAmount(result.appliedPrice) && <p>{RESALE_LISTED_ITEM_REPRICE_APPLIED_PRICE}：{result.appliedPrice}</p>}
          {!result.skipped && hasTrustedAmount(result.beforePrice) && <p>{RESALE_LISTED_ITEM_REPRICE_BEFORE}：{result.beforePrice}</p>}
          {!result.skipped && hasTrustedAmount(result.floorPrice) && <p>{RESALE_LISTED_ITEM_REPRICE_FLOOR}：{result.floorPrice}</p>}
          <p className="text-slate-600">{result.reason}</p>
        </div>
      )}

      <ConfirmDialog
        open={confirmOpen}
        title={RESALE_LISTED_ITEM_REPRICE_CONFIRM_TITLE}
        message={RESALE_LISTED_ITEM_REPRICE_CONFIRM}
        confirmLabel={RESALE_LISTED_ITEM_REPRICE_CONFIRM_LABEL}
        cancelLabel={RESALE_LISTED_ITEM_REPRICE_CONFIRM_CANCEL}
        onConfirm={/* confirmAction 使用者确认后发起恰好一次改价请求。 */ () => void confirmReprice()}
        onCancel={/* cancelAction 使用者放弃本次改价，平台零请求且目标价保留供修正。 */ () => setConfirmOpen(false)}
      />
    </section>
  );
};

export default ResaleListedItemRepricePanel;
