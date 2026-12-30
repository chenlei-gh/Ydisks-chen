import { ClipboardList, Plus, Save, X } from 'lucide-react';
import React, { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import { PageHeader } from '../../../../shared/ui/PageHeader';
import StatusNotice, { type StatusNoticeState, type StatusNoticeTone } from '../../../../shared/ui/StatusNotice';
import {
  formatOptionalNote,
  formatOrderQuantity,
  formatOrderRawTime,
  formatOrderStatus,
  formatReturnKind,
  formatReturnResponsibility,
  formatReturnSaleTarget,
  formatSaleAmount,
  formatSaleReturned,
  formatUnixSeconds,
  formatYuan,
  fromDateTimeLocal,
  saleCandidateBlockReason,
  toDateTimeLocal,
} from '../format';
import { useResaleSales } from '../hooks';
import { ResaleReconcilePanel } from '../components/ResaleReconcilePanel';
import { updateResaleReconcileCaseStatus } from '../reconcileApi';
import type { ResaleReconcileCase } from '../reconcileTypes';
import {
  emptyResaleReturnDraft,
  emptyResaleSaleDraft,
  RESALE_NOTE_MAX_CHARS,
  RESALE_RETURN_KIND_LABELS,
  RESALE_RETURN_KIND_OPTIONS,
  RESALE_RETURN_RESPONSIBILITY_LABELS,
  RESALE_RETURN_RESPONSIBILITY_OPTIONS,
  type ResaleReturn,
  type ResaleReturnDraft,
  type ResaleReturnKind,
  type ResaleReturnResponsibility,
  type ResaleSale,
  type ResaleSaleCandidate,
  type ResaleSaleDraft,
} from '../types';

/**
 * SaleCandidateCard 展示单条可登记成交候选。
 * 金额不可解析或已登记的候选仍然完整展示、只禁用登记按钮：隐藏会让使用者以为订单丢了。
 */
const SaleCandidateCard: React.FC<{
  /** candidate 是当前展示的候选订单服务端模型。 */
  candidate: ResaleSaleCandidate;
  /** saving 表示登记请求是否正在进行，用于禁用按钮防止重复提交。 */
  saving: boolean;
  /** onRegister 在使用者点击登记时打开成交时间确认浮窗。 */
  onRegister: (candidate: ResaleSaleCandidate) => void;
}> = ({ candidate, saving, onRegister }) => {
  // blockReason 是该候选不能登记成交的原因；空串表示可以登记。
  const blockReason = saleCandidateBlockReason(candidate);
  // amountText 是成交金额的展示文本；金额不可解析时必须显式说明而不是展示零元。
  const amountText = formatSaleAmount(candidate);
  // amountRawText 是订单金额原文，只供人工核对；平台未给出金额时不得渲染成空行。
  const amountRawText = formatOptionalNote(candidate.amount, '平台未给出金额原文');

  return (
    <article className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <h3 className="font-black text-slate-900">订单 {candidate.orderId}</h3>
          <p className="mt-1 text-xs text-slate-500">{formatOrderStatus(candidate.orderStatus)}</p>
        </div>
        <span className="shrink-0 font-black text-slate-900">{amountText}</span>
      </div>
      <dl className="mt-4 grid grid-cols-2 gap-2 rounded-2xl bg-slate-50 p-3 text-xs md:grid-cols-4">
        <div><dt className="text-slate-500">数量</dt><dd className="mt-0.5 font-bold text-slate-700">{formatOrderQuantity(candidate.quantity)}</dd></div>
        <div><dt className="text-slate-500">买家</dt><dd className="mt-0.5 font-bold text-slate-700">{formatOptionalNote(candidate.buyerId, '平台未给出买家')}</dd></div>
        <div><dt className="text-slate-500">下单时间原文</dt><dd className="mt-0.5 font-bold text-slate-700">{formatOrderRawTime(candidate.createdAt)}</dd></div>
        <div><dt className="text-slate-500">付款时间原文</dt><dd className="mt-0.5 font-bold text-slate-700">{formatOrderRawTime(candidate.paidAt)}</dd></div>
      </dl>
      <p className="mt-3 text-xs text-slate-500">金额原文（仅供人工核对）：{amountRawText}</p>
      <p className="mt-1 text-xs text-slate-500">成交账号 {candidate.cookieId} · 成交商品 {candidate.itemId}</p>
      {blockReason !== '' && <p className="mt-2 text-xs font-bold text-amber-700">{blockReason}</p>}
      <div className="mt-4 flex justify-end">
        <button type="button" disabled={saving || blockReason !== ''} onClick={/* callback 打开该候选的成交登记浮窗。 */ () => onRegister(candidate)} className="inline-flex items-center gap-2 rounded-xl bg-slate-950 px-4 py-2 text-xs font-bold text-white transition-colors hover:bg-slate-800 disabled:cursor-not-allowed disabled:opacity-50"><ClipboardList className="h-3.5 w-3.5" />登记成交</button>
      </div>
    </article>
  );
};

/** SaleCard 展示单条已登记销售单；已退货的成交不计入毛利统计，因此必须一眼可辨。 */
const SaleCard: React.FC<{
  /** sale 是当前展示的销售单服务端模型。 */
  sale: ResaleSale;
}> = ({ sale }) => (
  <article className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm">
    <div className="flex items-start justify-between gap-4">
      <div className="min-w-0">
        <h3 className="font-black text-slate-900">销售单 #{sale.id}</h3>
        <p className="mt-1 text-xs text-slate-500">采购单 #{sale.purchaseId} · 订单 {sale.orderId}</p>
      </div>
      <span className={`shrink-0 rounded-full px-2.5 py-1 text-[11px] font-bold ${sale.returned ? 'bg-rose-50 text-rose-700' : 'bg-emerald-50 text-emerald-700'}`}>{formatSaleReturned(sale.returned)}</span>
    </div>
    <dl className="mt-4 grid grid-cols-2 gap-2 rounded-2xl bg-slate-50 p-3 text-xs md:grid-cols-4">
      <div><dt className="text-slate-500">成交金额</dt><dd className="mt-0.5 font-black text-slate-900">{formatYuan(sale.amount)}</dd></div>
      <div><dt className="text-slate-500">数量</dt><dd className="mt-0.5 font-bold text-slate-700">{formatOrderQuantity(sale.quantity)}</dd></div>
      <div><dt className="text-slate-500">登记时订单状态</dt><dd className="mt-0.5 font-bold text-slate-700">{formatOrderStatus(sale.orderStatus)}</dd></div>
      <div><dt className="text-slate-500">成交时间</dt><dd className="mt-0.5 font-bold text-slate-700">{formatUnixSeconds(sale.soldAt)}</dd></div>
    </dl>
  </article>
);

/** ReturnCard 展示单条退货对账记录；实际损失由使用者填写，系统只原样呈现，不与退货损耗叠加。 */
const ReturnCard: React.FC<{
  /** record 是当前展示的退货记录服务端模型。 */
  record: ResaleReturn;
}> = ({ record }) => (
  <article className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm">
    <div className="flex items-start justify-between gap-4">
      <div className="min-w-0">
        <h3 className="font-black text-slate-900">退货记录 #{record.id}</h3>
        <p className="mt-1 text-xs text-slate-500">{formatReturnKind(record.kind)} · {formatReturnSaleTarget(record.saleId)}</p>
      </div>
      <span className="shrink-0 rounded-full bg-slate-100 px-2.5 py-1 text-[11px] font-bold text-slate-700">责任方：{formatReturnResponsibility(record.responsibility)}</span>
    </div>
    <dl className="mt-4 grid grid-cols-2 gap-2 rounded-2xl bg-slate-50 p-3 text-xs md:grid-cols-3">
      <div><dt className="text-slate-500">退款金额</dt><dd className="mt-0.5 font-bold text-slate-700">{formatYuan(record.refund)}</dd></div>
      <div><dt className="text-slate-500">实际损失</dt><dd className="mt-0.5 font-bold text-slate-700">{formatYuan(record.actualLoss)}</dd></div>
      <div><dt className="text-slate-500">发生时间</dt><dd className="mt-0.5 font-bold text-slate-700">{formatUnixSeconds(record.occurredAt)}</dd></div>
    </dl>
    <p className="mt-3 text-xs leading-5 text-slate-600">说明：{formatOptionalNote(record.note, '未填写说明')}</p>
  </article>
);

/**
 * 成交登记与退货对账页面。
 * 全部端点只读本地订单表与转卖台账，不发起任何平台请求；成交金额、数量与订单状态都由服务端从本地订单事实读取，页面无法指定。
 */
const ResaleSales: React.FC = () => {
  // salesState 是采购单选择、候选订单、销售单、退货记录与竞态保护；首屏只读本地数据。
  const { purchases, purchaseId, candidates, sales, returns, loading, saving, error, loadPurchases, changePurchaseId, loadSales, registerSale, addReturn } = useResaleSales();
  // saleDraft 保存成交登记浮窗中的草稿；订单标识由被点击的候选锁定，成交时间 0 表示交给服务端按当前时间写入。
  const [saleDraft, setSaleDraft] = useState<ResaleSaleDraft>(emptyResaleSaleDraft);
  // saleEditorOpen 表示成交登记浮窗是否由使用者明确打开。
  const [saleEditorOpen, setSaleEditorOpen] = useState(false);
  // returnDraft 保存退货登记浮窗中的草稿；类型与责任方为空串表示尚未选择，提交前必须显式选定。
  const [returnDraft, setReturnDraft] = useState<ResaleReturnDraft>(emptyResaleReturnDraft);
  // returnEditorOpen 表示退货登记浮窗是否由使用者明确打开。
  const [returnEditorOpen, setReturnEditorOpen] = useState(false);
  // notice 保存当前页内提示的文案与色调；null 表示当前没有提示，属于瞬时界面状态，不与销售单或退货记录混存。
  const [notice, setNotice] = useState<StatusNoticeState | null>(null);
  // activeReconcileCaseId 是退货浮窗当前关联的对账待办主键；null 表示手工新增退货，保存后不触发对账结案。
  const [activeReconcileCaseId, setActiveReconcileCaseId] = useState<number | null>(null);
  // reconcileRefreshToken 每次递增都触发对账面板重新读取待办列表。
  const [reconcileRefreshToken, setReconcileRefreshToken] = useState(0);
  // reconcileNotice 是对账项结案失败时的页内提示；空串表示无提示。
  const [reconcileNotice, setReconcileNotice] = useState('');

  // showNotice 写入一条页内提示并替换上一条；同一时刻只保留最新一条，避免多条提示堆叠遮挡列表。
  const showNotice = (message: string, tone: StatusNoticeTone = 'info'): void => {
    setNotice({ message, tone });
  };

  // noticeNode 是页内提示节点；两个浮窗永不同时打开，因此只要任一浮窗打开就展示在浮窗内，否则展示在页面顶部。
  // 浮窗遮罩是 fixed 且层级很高，页内提示会被完全盖住，因此必须条件二选一，同一时刻只存在一个 role="status"。
  const noticeNode = <StatusNotice message={notice?.message ?? ''} tone={notice?.tone} onDismiss={/* dismissNotice 用户关闭当前提示。 */ () => setNotice(null)} />;
  // anyEditorOpen 表示当前是否有任一浮窗打开；用于决定提示节点的落点。
  const anyEditorOpen = saleEditorOpen || returnEditorOpen;

  // purchaseSales 是选定采购单名下的全部销售单；卖出退货只能指向其中尚未退货的一条。
  const purchaseSales = sales.filter(/* sale 是销售单列表中的单条记录。 */ sale => sale.purchaseId === purchaseId);
  // returnableSales 是选定采购单名下尚未退货的销售单；已退货的销售单不能重复登记退货。
  const returnableSales = purchaseSales.filter(/* sale 是选定采购单名下的单条销售单。 */ sale => !sale.returned);

  // 首屏并行读取本地采购台账与销售单；候选与退货记录由切换采购单触发，不在挂载时发起。
  useEffect(/* 首屏副作用并行加载采购台账与销售单，卸载后由 Hook 取消请求。 */ () => {
    void Promise.allSettled([loadPurchases(), loadSales()]);
  }, [loadPurchases, loadSales]);

  // changePurchase 切换采购单并触发一次受代次保护的候选与退货读取；该读取只读本地数据。
  const changePurchase = (event: /* event 是采购单下拉框的最新选择事件。 */ React.ChangeEvent<HTMLSelectElement>): void => {
    // nextID 是本次选择的采购单主键；空串表示清空选择。
    const nextID = event.target.value === '' ? null : Number(event.target.value);
    void changePurchaseId(nextID).catch(/* changeError 是切换采购单后的读取失败原因，Hook 已保存用户可见错误。 */ () => undefined);
  };

  // openSaleEditor 打开成交登记浮窗并锁定被登记的订单标识；成交时间留空表示由服务端按当前时间写入。
  const openSaleEditor = (candidate: /* candidate 是使用者点击登记的那条候选订单。 */ ResaleSaleCandidate): void => {
    setSaleDraft({ ...emptyResaleSaleDraft(), orderId: candidate.orderId });
    setSaleEditorOpen(true);
  };

  // closeSaleEditor 关闭成交登记浮窗并丢弃尚未提交的成交时间；浮窗内产生的提示随浮窗一起作废。
  const closeSaleEditor = (): void => {
    setSaleDraft(emptyResaleSaleDraft());
    setNotice(null);
    setSaleEditorOpen(false);
  };

  // updateSaleSoldAt 把 datetime-local 输入转换为 Unix 秒后写入草稿；0 表示交给服务端按当前时间写入。
  const updateSaleSoldAt = (event: /* event 是成交时间输入框的最新编辑事件。 */ React.ChangeEvent<HTMLInputElement>): void => {
    setSaleDraft(/* current 是更新前的销售单登记草稿。 */ current => ({ ...current, soldAt: fromDateTimeLocal(event.target.value) }));
  };

  // saveSale 提交成交登记；订单标识为空时在发起请求前拦截，避免产生必然被拒绝的请求。
  const saveSale = async (): Promise<void> => {
    if (saleDraft.orderId.trim() === '') {
      showNotice('请先选择要登记的成交订单', 'warning');
      return;
    }
    try {
      await registerSale(saleDraft);
      closeSaleEditor();
      showNotice('已登记销售单', 'success');
    } catch (/* saleError 是销售单登记失败原因，Hook 已保存用户可见错误。 */ saleError) {
      showNotice(`登记销售单失败：${(saleError as Error).message}`, 'warning');
    }
  };

  // openReturnEditor 打开退货登记浮窗；未选择采购单时不允许凭空写一条退货记录。手工新增时解除与对账待办的关联。
  const openReturnEditor = (): void => {
    if (purchaseId === null) {
      showNotice('请先选择要登记退货的采购单', 'warning');
      return;
    }
    setActiveReconcileCaseId(null);
    setReturnDraft(emptyResaleReturnDraft());
    setReturnEditorOpen(true);
  };

  // handlePrefillReturn 按对账待办预填退货：先切换到关联采购单（未知时跳过），再以 0 退款金额与关联销售单打开退货浮窗。
  const handlePrefillReturn = (item: ResaleReconcileCase): void => {
    if (item.purchaseId > 0) void changePurchaseId(item.purchaseId).catch(/* prefillError 是切换采购单失败原因，Hook 已保存用户可见错误。 */ () => undefined);
    setReconcileNotice('');
    setActiveReconcileCaseId(item.id);
    setReturnDraft({ ...emptyResaleReturnDraft(), saleId: item.saleId, kind: 'sell_return', refund: '0.00', actualLoss: '0.00', note: `关联订单 ${item.orderId} 退款对账` });
    setReturnEditorOpen(true);
  };

  // closeReturnEditor 关闭退货浮窗并丢弃尚未提交的表单修改；浮窗内产生的提示随浮窗一起作废。
  const closeReturnEditor = (): void => {
    setReturnDraft(emptyResaleReturnDraft());
    setNotice(null);
    setReturnEditorOpen(false);
  };

  // updateReturnKind 记录使用者显式选定的退货类型；买入退款没有销售单，因此同时把销售单主键归零。
  const updateReturnKind = (event: /* event 是退货类型下拉框的最新选择事件。 */ React.ChangeEvent<HTMLSelectElement>): void => {
    // nextKind 是本次选定的退货类型；空串表示撤销选择。
    const nextKind = event.target.value as ResaleReturnKind | '';
    setReturnDraft(/* current 是更新前的退货草稿。 */ current => ({ ...current, kind: nextKind, saleId: nextKind === 'buy_refund' ? 0 : current.saleId }));
  };

  // updateReturnResponsibility 记录使用者显式选定的责任方；空串表示撤销选择。
  const updateReturnResponsibility = (event: /* event 是责任方下拉框的最新选择事件。 */ React.ChangeEvent<HTMLSelectElement>): void => {
    setReturnDraft(/* current 是更新前的退货草稿。 */ current => ({ ...current, responsibility: event.target.value as ResaleReturnResponsibility | '' }));
  };

  // updateReturnSaleId 记录卖出退货指向的销售单主键；空串表示尚未选择，按 0 提交会被服务端拒绝。
  const updateReturnSaleId = (event: /* event 是销售单下拉框的最新选择事件。 */ React.ChangeEvent<HTMLSelectElement>): void => {
    // nextSaleID 是本次选定的销售单主键；空串表示尚未选择。
    const nextSaleID = event.target.value === '' ? 0 : Number(event.target.value);
    setReturnDraft(/* current 是更新前的退货草稿。 */ current => ({ ...current, saleId: nextSaleID }));
  };

  // updateReturnTextField 按字段名更新退货草稿中的单个文本字段。
  const updateReturnTextField = (field: /* field 是待更新的退货草稿文本字段名。 */ 'refund' | 'actualLoss' | 'note', value: /* value 是该字段的最新输入值。 */ string): void => {
    setReturnDraft(/* current 是更新前的退货草稿。 */ current => ({ ...current, [field]: value }));
  };

  // updateReturnOccurredAt 把 datetime-local 输入转换为 Unix 秒后写入草稿；0 表示交给服务端按当前时间写入。
  const updateReturnOccurredAt = (event: /* event 是发生时间输入框的最新编辑事件。 */ React.ChangeEvent<HTMLInputElement>): void => {
    setReturnDraft(/* current 是更新前的退货草稿。 */ current => ({ ...current, occurredAt: fromDateTimeLocal(event.target.value) }));
  };

  // saveReturn 校验草稿后追加一条退货对账记录；全部校验在发起请求前完成。
  const saveReturn = async (): Promise<void> => {
    if (returnDraft.kind === '') {
      showNotice('请先选择退货类型', 'warning');
      return;
    }
    if (returnDraft.responsibility === '') {
      showNotice('请先选择责任方', 'warning');
      return;
    }
    if (returnDraft.kind === 'sell_return' && returnDraft.saleId <= 0) {
      showNotice('卖出退货必须指定销售单', 'warning');
      return;
    }
    if (returnDraft.note.length > RESALE_NOTE_MAX_CHARS) {
      showNotice(`退货说明超过 ${RESALE_NOTE_MAX_CHARS} 字符上限，请删减后再提交`, 'warning');
      return;
    }
    try {
      await addReturn(returnDraft);
      closeReturnEditor();
      showNotice('已登记退货记录', 'success');
    } catch (/* returnError 是退货登记失败原因，Hook 已保存用户可见错误。 */ returnError) {
      showNotice(`登记退货失败：${(returnError as Error).message}`, 'warning');
      return;
    }
    // pendingCaseId 是本次退货关联的对账待办；手工新增退货时为 null，不触发结案。
    const pendingCaseId = activeReconcileCaseId;
    setActiveReconcileCaseId(null);
    setReconcileRefreshToken(/* advanceToken 把刷新令牌递增一次以触发对账面板重读。 */ (prev) => prev + 1);
    if (pendingCaseId === null) return;
    try {
      await updateResaleReconcileCaseStatus(pendingCaseId, 'resolved');
      setReconcileNotice('');
    } catch {
      // 结案失败不推翻已成功的退货登记，只提示使用者手动结案；绝不重复提交退货记录。
      setReconcileNotice('退货已登记，但对账项结案失败，请手动结案');
    }
  };

  return (
    <div className="min-w-0 space-y-8 animate-fade-in">
      {error && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{error}</div>}
      {!anyEditorOpen && noticeNode}
      {reconcileNotice !== '' && <div role="alert" className="rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-800">{reconcileNotice}</div>}
      <PageHeader title="成交与退货" description="把已上架采购单的本地订单登记为成交，并登记退货对账；金额与订单状态由服务端从本地订单事实读取，页面无法指定。">
        <div className="flex items-center gap-2 text-xs text-slate-500"><ClipboardList className="h-4 w-4 text-sky-500" />全部操作只读写本地数据，不发起平台请求</div>
      </PageHeader>

      <section className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm" aria-labelledby="resale-sale-purchase-title">
        <h2 id="resale-sale-purchase-title" className="font-black text-slate-900">选择要登记成交的采购单</h2>
        <p className="mt-1 text-xs text-slate-500">只有已上架的采购单才有可登记的候选订单；切换采购单只读取本地候选与退货记录。</p>
        <div className="mt-4 grid gap-4 md:grid-cols-3">
          <div className="space-y-2 md:col-span-2">
            <label htmlFor="resale-sale-purchase" className="block text-sm font-bold text-gray-800">采购单</label>
            <select id="resale-sale-purchase" value={purchaseId === null ? '' : String(purchaseId)} onChange={changePurchase} className="ios-input w-full rounded-xl px-4 py-3">
              <option value="">{loading && purchases.length === 0 ? '正在读取采购单…' : '请选择采购单'}</option>
              {purchases.map(/* purchase 是可选采购单列表中的单条记录。 */ purchase => <option key={purchase.id} value={String(purchase.id)}>{purchase.title}</option>)}
            </select>
          </div>
          <div className="flex items-end">
            <button type="button" onClick={openReturnEditor} className="inline-flex w-full items-center justify-center gap-2 rounded-xl bg-slate-950 px-5 py-3 text-sm font-bold text-white hover:bg-slate-800"><Plus className="h-4 w-4" />新增退货记录</button>
          </div>
        </div>
      </section>

      <ResaleReconcilePanel refreshToken={reconcileRefreshToken} onPrefillReturn={handlePrefillReturn} />

      <section className="space-y-4" aria-labelledby="resale-sale-candidate-title">
        <h2 id="resale-sale-candidate-title" className="font-black text-slate-900">可登记的候选订单</h2>
        <div className="grid gap-4 md:grid-cols-2">
          {candidates.map(/* candidate 是当前列表中的单条候选订单。 */ candidate => <SaleCandidateCard key={candidate.orderId} candidate={candidate} saving={saving} onRegister={openSaleEditor} />)}
          {!loading && purchaseId === null && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500 md:col-span-2">请先在上方选择要登记成交的采购单。</div>}
          {!loading && purchaseId !== null && candidates.length === 0 && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500 md:col-span-2">该采购单名下没有可登记的候选订单。</div>}
        </div>
      </section>

      <section className="space-y-4" aria-labelledby="resale-sale-list-title">
        <h2 id="resale-sale-list-title" className="font-black text-slate-900">已登记销售单</h2>
        <div className="grid gap-4 md:grid-cols-2">
          {sales.map(/* sale 是当前列表中的单条销售单。 */ sale => <SaleCard key={sale.id} sale={sale} />)}
          {!loading && sales.length === 0 && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500 md:col-span-2">还没有登记过任何销售单。</div>}
        </div>
      </section>

      <section className="space-y-4" aria-labelledby="resale-return-list-title">
        <h2 id="resale-return-list-title" className="font-black text-slate-900">退货对账记录</h2>
        <div className="grid gap-4 md:grid-cols-2">
          {returns.map(/* record 是当前列表中的单条退货记录。 */ record => <ReturnCard key={record.id} record={record} />)}
          {!loading && purchaseId === null && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500 md:col-span-2">请先在上方选择采购单。</div>}
          {!loading && purchaseId !== null && returns.length === 0 && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500 md:col-span-2">该采购单还没有退货对账记录。</div>}
        </div>
      </section>

      {saleEditorOpen && createPortal(
        <div className="modal-overlay" role="presentation">
          <div className="modal-container" style={{ maxWidth: '36rem' }} role="dialog" aria-modal="true" aria-labelledby="resale-sale-editor-title">
            <div className="modal-header flex items-start justify-between gap-4">
              <div>
                <p className="text-xs font-black uppercase tracking-[0.2em] text-sky-600">Resale sale editor</p>
                <h2 id="resale-sale-editor-title" className="mt-1 text-2xl font-black tracking-tight text-gray-950">登记成交</h2>
                <p className="mt-1 text-sm font-medium text-gray-500">成交金额、数量与订单状态由服务端从本地订单事实读取，页面无法指定。</p>
              </div>
              <button type="button" onClick={closeSaleEditor} className="flex h-10 w-10 flex-shrink-0 items-center justify-center rounded-2xl bg-gray-100 transition-colors hover:bg-gray-200" aria-label="关闭成交登记"><X className="h-5 w-5 text-gray-600" /></button>
            </div>

            <div className="modal-body space-y-5">
              {noticeNode}
              <div className="space-y-2">
                <p className="text-sm font-bold text-gray-800">订单标识</p>
                <p className="rounded-xl bg-slate-50 px-4 py-3 text-sm font-bold text-slate-700">{saleDraft.orderId}</p>
              </div>
              <div className="space-y-2">
                <label htmlFor="resale-sale-sold-at" className="block text-sm font-bold text-gray-800">成交时间（留空按当前时间）</label>
                <input id="resale-sale-sold-at" type="datetime-local" value={toDateTimeLocal(saleDraft.soldAt)} onChange={updateSaleSoldAt} className="ios-input w-full rounded-xl px-4 py-3" />
              </div>
            </div>

            <div className="modal-footer flex items-center justify-end gap-3">
              <button type="button" onClick={closeSaleEditor} className="rounded-xl bg-gray-100 px-5 py-2.5 text-sm font-bold text-gray-700 transition-colors hover:bg-gray-200">取消</button>
              <button type="button" disabled={saving} onClick={/* callback 提交成交登记草稿。 */ () => void saveSale()} className="inline-flex items-center gap-2 rounded-xl bg-sky-600 px-5 py-2.5 text-sm font-bold text-white transition-colors hover:bg-sky-700 disabled:opacity-50"><Save className="h-4 w-4" />提交销售单</button>
            </div>
          </div>
        </div>,
        document.body,
      )}

      {returnEditorOpen && createPortal(
        <div className="modal-overlay" role="presentation">
          <div className="modal-container" style={{ maxWidth: '48rem' }} role="dialog" aria-modal="true" aria-labelledby="resale-return-editor-title">
            <div className="modal-header flex items-start justify-between gap-4">
              <div>
                <p className="text-xs font-black uppercase tracking-[0.2em] text-sky-600">Resale return editor</p>
                <h2 id="resale-return-editor-title" className="mt-1 text-2xl font-black tracking-tight text-gray-950">新增退货记录</h2>
                <p className="mt-1 text-sm font-medium text-gray-500">退货是追加式事实记录，提交后无法修改或删除；实际损失由你填写，系统不按退款金额推算。</p>
              </div>
              <button type="button" onClick={closeReturnEditor} className="flex h-10 w-10 flex-shrink-0 items-center justify-center rounded-2xl bg-gray-100 transition-colors hover:bg-gray-200" aria-label="关闭退货登记"><X className="h-5 w-5 text-gray-600" /></button>
            </div>

            <div className="modal-body space-y-5">
              {noticeNode}
              <div className="grid gap-4 md:grid-cols-2">
                <div className="space-y-2">
                  <label htmlFor="resale-return-kind" className="block text-sm font-bold text-gray-800">退货类型</label>
                  <select id="resale-return-kind" value={returnDraft.kind} onChange={updateReturnKind} className="ios-input w-full rounded-xl px-4 py-3">
                    <option value="">请选择退货类型</option>
                    {RESALE_RETURN_KIND_OPTIONS.map(/* kind 是退货类型下拉中的单个可选项。 */ kind => <option key={kind} value={kind}>{RESALE_RETURN_KIND_LABELS[kind]}</option>)}
                  </select>
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-return-responsibility" className="block text-sm font-bold text-gray-800">责任方</label>
                  <select id="resale-return-responsibility" value={returnDraft.responsibility} onChange={updateReturnResponsibility} className="ios-input w-full rounded-xl px-4 py-3">
                    <option value="">请选择责任方</option>
                    {RESALE_RETURN_RESPONSIBILITY_OPTIONS.map(/* responsibility 是责任方下拉中的单个可选项。 */ responsibility => <option key={responsibility} value={responsibility}>{RESALE_RETURN_RESPONSIBILITY_LABELS[responsibility]}</option>)}
                  </select>
                </div>
                {returnDraft.kind === 'sell_return' && (
                  <div className="space-y-2 md:col-span-2">
                    <label htmlFor="resale-return-sale" className="block text-sm font-bold text-gray-800">退货指向的销售单</label>
                    <select id="resale-return-sale" value={returnDraft.saleId === 0 ? '' : String(returnDraft.saleId)} onChange={updateReturnSaleId} className="ios-input w-full rounded-xl px-4 py-3">
                      <option value="">请选择销售单</option>
                      {returnableSales.map(/* sale 是可选销售单列表中的单条记录。 */ sale => <option key={sale.id} value={String(sale.id)}>销售单 #{sale.id} · 订单 {sale.orderId} · {formatYuan(sale.amount)}</option>)}
                    </select>
                    {returnableSales.length === 0 && <p className="text-xs text-amber-700">该采购单名下没有尚未退货的销售单，无法登记卖出退货。</p>}
                  </div>
                )}
                <div className="space-y-2">
                  <label htmlFor="resale-return-refund" className="block text-sm font-bold text-gray-800">退款金额（元）</label>
                  <input id="resale-return-refund" value={returnDraft.refund} onChange={/* callback 更新退款金额输入。 */ event => updateReturnTextField('refund', event.target.value)} placeholder="留空按 0 处理" className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-return-actual-loss" className="block text-sm font-bold text-gray-800">实际损失（元）</label>
                  <input id="resale-return-actual-loss" value={returnDraft.actualLoss} onChange={/* callback 更新实际损失输入。 */ event => updateReturnTextField('actualLoss', event.target.value)} placeholder="由你按实际情况填写" className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2 md:col-span-2">
                  <label htmlFor="resale-return-occurred-at" className="block text-sm font-bold text-gray-800">发生时间（留空按当前时间）</label>
                  <input id="resale-return-occurred-at" type="datetime-local" value={toDateTimeLocal(returnDraft.occurredAt)} onChange={updateReturnOccurredAt} className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2 md:col-span-2">
                  <label htmlFor="resale-return-note" className="block text-sm font-bold text-gray-800">退货说明</label>
                  <textarea id="resale-return-note" value={returnDraft.note} onChange={/* callback 更新退货说明输入。 */ event => updateReturnTextField('note', event.target.value)} placeholder={`不超过 ${RESALE_NOTE_MAX_CHARS} 个字符`} className="ios-input min-h-24 w-full resize-y rounded-xl px-4 py-3" />
                </div>
              </div>
            </div>

            <div className="modal-footer flex items-center justify-end gap-3">
              <button type="button" onClick={closeReturnEditor} className="rounded-xl bg-gray-100 px-5 py-2.5 text-sm font-bold text-gray-700 transition-colors hover:bg-gray-200">取消</button>
              <button type="button" disabled={saving} onClick={/* callback 提交退货草稿。 */ () => void saveReturn()} className="inline-flex items-center gap-2 rounded-xl bg-sky-600 px-5 py-2.5 text-sm font-bold text-white transition-colors hover:bg-sky-700 disabled:opacity-50"><Save className="h-4 w-4" />提交退货记录</button>
            </div>
          </div>
        </div>,
        document.body,
      )}
    </div>
  );
};

export default ResaleSales;
