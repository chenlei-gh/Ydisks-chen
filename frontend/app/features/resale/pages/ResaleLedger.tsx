import { Calculator, Edit3, HandCoins, Package, Plus, Receipt, Save, Trash2, X } from 'lucide-react';
import React, { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import ConfirmDialog from '../../../../shared/ui/ConfirmDialog';
import { PageHeader } from '../../../../shared/ui/PageHeader';
import StatusNotice, { type StatusNoticeState, type StatusNoticeTone } from '../../../../shared/ui/StatusNotice';
import { useResalePricingAdvice } from '../assistHooks';
import ResalePricingAdvicePanel from '../components/ResalePricingAdvicePanel';
import { useResaleCostSettings, useResaleLedger } from '../hooks';
import {
  formatBasisPoints,
  formatCostKeywordList,
  formatExpectedYuan,
  formatOptionalYuan,
  formatYuan,
  fromDateTimeLocal,
  parseCostKeywordList,
  purchaseToDraft,
  settingsToDraft,
  toDateTimeLocal,
} from '../format';
import {
  emptyResalePurchaseDraft,
  RESALE_LISTED_ITEM_ADOPTION_ENTRY,
  RESALE_LISTED_ITEM_REPRICE_ENTRY,
  RESALE_STATUS_LABELS,
  RESALE_STATUS_OPTIONS,
  type ResaleCostSettingsDraft,
  type ResalePurchase,
  type ResalePurchaseDraft,
  type ResalePurchaseStatus,
} from '../types';
import ResaleListedItemAdoptionPanel from './ResaleListedItemAdoptionPanel';
import ResaleListedItemRepricePanel from './ResaleListedItemRepricePanel';

/** RESALE_STATUS_BADGES 保存状态到徽标配色的固定映射，让台账列表一眼区分待处理与已结案。 */
const RESALE_STATUS_BADGES: Readonly<Record<ResalePurchaseStatus, string>> = {
  pending_inspect: 'bg-amber-50 text-amber-700',
  inspected: 'bg-sky-50 text-sky-700',
  listed: 'bg-indigo-50 text-indigo-700',
  sold: 'bg-emerald-50 text-emerald-700',
  returned: 'bg-rose-50 text-rose-700',
  abandoned: 'bg-slate-100 text-slate-500',
};

/** ResaleCostListField 是成本参数里四张关键词表对应的草稿字段名。 */
type ResaleCostListField = 'allowedCategories' | 'bannedBrandKeywords' | 'requireQualified' | 'virtualKeywords';

/** ResaleCostMoneyField 是成本参数里两个金额护栏对应的草稿字段名。 */
type ResaleCostMoneyField = 'maxBuyPrice' | 'minProfit';

/** RESALE_COST_LIST_FIELDS 固定四张关键词表的字段顺序，供初始化与提交时逐项遍历。 */
const RESALE_COST_LIST_FIELDS: readonly ResaleCostListField[] = ['allowedCategories', 'bannedBrandKeywords', 'requireQualified', 'virtualKeywords'];

/** emptyCostListText 返回四张关键词表均为空串的输入框原文，对应从未保存过的用户。 */
const emptyCostListText = (): Record<ResaleCostListField, string> => ({ allowedCategories: '', bannedBrandKeywords: '', requireQualified: '', virtualKeywords: '' });

/** 采购台账与成本参数页面；底价由服务端冻结，页面只展示，不参与重算。 */
const ResaleLedger: React.FC = () => {
  // ledger 是采购台账的列表、筛选与变更状态；costSettings 是成本参数的读取与保存状态。
  const { purchases, statusFilter, loading, saving, error: ledgerError, changeStatusFilter, loadPurchases, savePurchase: persistPurchase, removePurchase: deletePurchase } = useResaleLedger();
  const { settings, loading: settingsLoading, saving: settingsSaving, error: settingsError, loadSettings, persistSettings } = useResaleCostSettings();
  // draft 保存采购单编辑弹窗中的草稿。
  const [draft, setDraft] = useState<ResalePurchaseDraft>(emptyResalePurchaseDraft);
  // editingID 保存正在编辑的采购单主键，空值表示新建。
  const [editingID, setEditingID] = useState<number | null>(null);
  // editorOpen 表示采购单编辑器是否由用户明确打开，避免空白草稿被条件渲染误判为关闭。
  const [editorOpen, setEditorOpen] = useState(false);
  // costDraft 保存成本参数表单的草稿，与服务端已保存值分离，避免未保存修改被列表刷新覆盖。
  const [costDraft, setCostDraft] = useState<ResaleCostSettingsDraft>(settingsToDraft(null));
  // costEditorOpen 表示成本参数面板是否由用户展开。
  const [costEditorOpen, setCostEditorOpen] = useState(false);
  // costListText 保存四张关键词表输入框的原文，与草稿里的已解析数组分开保存。
  // 两者不能合并：输入过程中的换行与尾随逗号尚不是有效关键词，若每次按键都解析再反向格式化，
  // 用户刚敲下的换行会被立即归一化掉，导致无法输入第二个关键词。原文只在提交时解析。
  const [costListText, setCostListText] = useState<Record<ResaleCostListField, string>>(emptyCostListText);
  // notice 保存当前页内提示的文案与色调；null 表示当前没有提示，属于瞬时界面状态，不与台账或成本参数混存。
  const [notice, setNotice] = useState<StatusNoticeState | null>(null);
  // pendingRemovalId 保存等待二次确认的采购单主键；null 表示当前没有待确认的删除。
  const [pendingRemovalId, setPendingRemovalId] = useState<number | null>(null);
  // adoptionOpen 表示老商品接入面板是否由使用者明确打开；面板只在点击入口后挂载，关闭即卸载并丢弃未提交输入。
  const [adoptionOpen, setAdoptionOpen] = useState(false);
  // repricePurchaseId 保存当前打开老商品改价面板的那张采购单主键；null 表示没有任何改价面板被打开。
  // 同一时刻最多一张：服务端刻意不提供批量改价，页面也不得用循环把多张单扇出成多次平台请求。
  const [repricePurchaseId, setRepricePurchaseId] = useState<number | null>(null);
  // showAbandoned 表示是否在已有服务端筛选结果中额外展示已放弃采购单；默认隐藏以减少已结案记录干扰。
  const [showAbandoned, setShowAbandoned] = useState(false);
  // adviceState 按采购单隔离保存三档定价建议与请求状态；只由用户点击触发，绝不自动改价。
  const adviceState = useResalePricingAdvice();

  // handleAdopted 在接入成功后重新读取台账，让新建的已上架采购单出现在列表里。
  // 面板必须保持打开：接入结论里的三个能力标记与全部 notices 只有被使用者读到才算送达，
  // 关闭面板等于把唯一一条关于发货门禁变更与下架后状态不自动变更的提示藏起来。
  const handleAdopted = (): void => {
    void loadPurchases().catch(/* reloadError 是接入后刷新台账失败原因，Hook 已保存用户可见错误。 */ () => undefined);
  };

  // showNotice 写入一条页内提示并替换上一条；同一时刻只保留最新一条，避免多条提示堆叠遮挡台账列表。
  const showNotice = (message: string, tone: StatusNoticeTone = 'info'): void => {
    setNotice({ message, tone });
  };

  // 首屏加载由 Hook 提供请求生命周期；页面只负责触发并吞掉已由 Hook 展示的错误。
  useEffect(/* 首屏副作用在页面挂载时加载台账与成本参数，卸载后由 Hook 取消请求。 */ () => {
    void loadPurchases().catch(/* loadError 是首屏台账加载失败原因，Hook 已保存用户可见错误。 */ () => undefined);
    void loadSettings().catch(/* settingsError 是首屏成本参数加载失败原因，Hook 已保存用户可见错误。 */ () => undefined);
  }, [loadPurchases, loadSettings]);

  // 服务端成本参数到达后同步到表单草稿；未展开面板时也会同步，保证展开即展示最新已保存值。
  useEffect(/* 成本参数同步副作用在服务端值变化时重置表单草稿与关键词输入框原文。 */ () => {
    // next 是由服务端成本参数转换出的表单草稿；四张关键词表已是新数组，草稿就地编辑不会污染服务端快照。
    const next = settingsToDraft(settings);
    setCostDraft(next);
    // nextText 是四张关键词表对应的输入框原文；服务端值到达时一并重置，否则用户会看到上一次输入的残留。
    const nextText = emptyCostListText();
    for (const field /* field 是四张关键词表中的单个字段名。 */ of RESALE_COST_LIST_FIELDS) {
      nextText[field] = formatCostKeywordList(next[field]);
    }
    setCostListText(nextText);
  }, [settings]);

  // openNewPurchase 打开空白采购单编辑器。
  const openNewPurchase = (): void => {
    setEditingID(null);
    setDraft(emptyResalePurchaseDraft());
    setEditorOpen(true);
  };

  // openPurchase 打开现有采购单的可编辑副本。
  const openPurchase = (purchase: ResalePurchase): void => {
    setEditingID(purchase.id);
    setDraft(purchaseToDraft(purchase));
    setEditorOpen(true);
  };

  // closeEditor 关闭采购单浮窗并丢弃尚未保存的表单修改；编辑器内产生的提示随编辑器一起作废，避免关闭后仍在页面顶部显示过期的失败原因。
  const closeEditor = (): void => {
    setEditingID(null);
    setDraft(emptyResalePurchaseDraft());
    setNotice(null);
    setEditorOpen(false);
  };

  // updateDraftField 按字段名更新采购单草稿中的单个字符串字段。
  const updateDraftField = (field: /* field 是待更新的采购单草稿字段名。 */ keyof ResalePurchaseDraft, value: /* value 是该字段的最新输入值。 */ string): void => {
    setDraft(/* current 是更新前的采购单草稿。 */ current => ({ ...current, [field]: value }));
  };

  // updateDraftStatus 更新采购单状态选择。
  const updateDraftStatus = (event: /* event 是状态下拉框的最新选择事件。 */ React.ChangeEvent<HTMLSelectElement>): void => {
    setDraft(/* current 是更新前的采购单草稿。 */ current => ({ ...current, status: event.target.value as ResalePurchaseStatus | '' }));
  };

  // updateDraftBoughtAt 把 datetime-local 输入转换为 Unix 秒后写入草稿。
  const updateDraftBoughtAt = (event: /* event 是买入时间输入框的最新编辑事件。 */ React.ChangeEvent<HTMLInputElement>): void => {
    setDraft(/* current 是更新前的采购单草稿。 */ current => ({ ...current, boughtAt: fromDateTimeLocal(event.target.value) }));
  };

  // updateCostTextField 按字段名更新成本参数草稿中的单个字符串字段。
  const updateCostTextField = (field: /* field 是待更新的成本参数文本字段名。 */ 'defaultSellShipping' | 'defaultTargetProfit', value: /* value 是该字段的最新输入值。 */ string): void => {
    setCostDraft(/* current 是更新前的成本参数草稿。 */ current => ({ ...current, [field]: value }));
  };

  // updateCostMoneyField 更新金额护栏；用户可以清空输入框表示不限制，因此不把空串改写成 0.00。
  const updateCostMoneyField = (field: /* field 是待更新的金额护栏字段名。 */ ResaleCostMoneyField, value: /* value 是该字段的最新输入值。 */ string): void => {
    setCostDraft(/* current 是更新前的成本参数草稿。 */ current => ({ ...current, [field]: value }));
  };

  // updateCostListText 只记录用户输入的原文，不在输入过程中解析；解析推迟到提交时统一完成。
  const updateCostListText = (field: /* field 是待更新的关键词表字段名。 */ ResaleCostListField, text: /* text 是该输入框的最新原文。 */ string): void => {
    setCostListText(/* current 是更新前的四张关键词表原文。 */ current => ({ ...current, [field]: text }));
  };

  // updateCostRateField 按字段名更新成本参数草稿中的费率字段，非数字输入按 0 处理由服务端校验拦截。
  const updateCostRateField = (field: /* field 是待更新的成本参数费率字段名。 */ 'platformFeeBps' | 'returnLossBps', value: /* value 是该字段的最新输入值。 */ string): void => {
    // parsed 是解析后的万分比整数；空串或非法输入回落为 0。
    const parsed = Number.parseInt(value, 10);
    setCostDraft(/* current 是更新前的成本参数草稿。 */ current => ({ ...current, [field]: Number.isNaN(parsed) ? 0 : parsed }));
  };

  // updateCostPressureDays 更新压货天数阈值；负数与非法输入回落为 0 即关闭压货提醒，避免出现无意义的负天数。
  const updateCostPressureDays = (value: /* value 是压货天数输入框的最新输入值。 */ string): void => {
    // parsed 是解析后的压货天数整数；空串或非法输入回落为 0。
    const parsed = Number.parseInt(value, 10);
    setCostDraft(/* current 是更新前的成本参数草稿。 */ current => ({ ...current, pressureDays: Number.isNaN(parsed) || parsed < 0 ? 0 : parsed }));
  };

  // savePurchase 校验并保存采购单草稿。
  const savePurchase = async (): Promise<void> => {
    if (!draft.title.trim()) {
      showNotice('请填写商品标题', 'warning');
      return;
    }
    try {
      await persistPurchase(editingID, draft);
      closeEditor();
    } catch (/* saveError 是采购单保存失败原因，Hook 已保存用户可见错误。 */ saveError) {
      showNotice(`保存采购单失败：${(saveError as Error).message}`, 'warning');
    }
  };

  // requestPurchaseRemoval 只记录待确认的主键；真正的删除必须等用户在确认框里再次确认。
  const requestPurchaseRemoval = (id: number): void => {
    setPendingRemovalId(id);
  };

  // confirmPurchaseRemoval 执行用户已确认的删除；删除后无论成败都关闭确认框，避免重复提交。
  const confirmPurchaseRemoval = async (): Promise<void> => {
    // targetId 是本次已确认删除的采购单主键；确认框关闭后该值不再可用，因此先读出。
    const targetId = pendingRemovalId;
    setPendingRemovalId(null);
    if (targetId === null) return;
    try {
      await deletePurchase(targetId);
    } catch (/* removeError 是采购单删除失败原因，Hook 已保存用户可见错误。 */ removeError) {
      showNotice(`删除采购单失败：${(removeError as Error).message}`, 'warning');
    }
  };

  // saveCostSettings 保存成本参数表单；服务端拒绝时保留表单内容供用户修正。
  const saveCostSettings = async (): Promise<void> => {
    // submitted 是提交给服务端的成本参数草稿；四张关键词表在这里才由输入框原文解析成数组。
    const submitted: ResaleCostSettingsDraft = { ...costDraft };
    for (const field /* field 是四张关键词表中的单个字段名。 */ of RESALE_COST_LIST_FIELDS) {
      submitted[field] = parseCostKeywordList(costListText[field]);
    }
    try {
      await persistSettings(submitted);
      setCostEditorOpen(false);
    } catch (/* costSaveError 是成本参数保存失败原因，Hook 已保存用户可见错误。 */ costSaveError) {
      showNotice(`保存成本参数失败：${(costSaveError as Error).message}`, 'warning');
    }
  };

  // requestPricingAdvice 为指定采购单请求一次三档定价建议；失败原因写入该采购单的面板错误位。
  const requestPricingAdvice = (targetPurchaseId: number): void => {
    void adviceState.request(targetPurchaseId);
  };

  // changeFilter 切换状态筛选并重新加载台账。
  const changeFilter = (status: /* status 是用户选择的状态筛选值，空串表示全部。 */ ResalePurchaseStatus | ''): void => {
    void changeStatusFilter(status).catch(/* filterError 是筛选刷新失败原因，Hook 已保存用户可见错误。 */ () => undefined);
  };

  // noticeNode 是页内提示节点；编辑器关闭时展示在页面顶部，打开时展示在编辑器浮窗内。
  // 浮窗遮罩是 fixed 且层级很高，页内提示会被完全盖住，因此必须按编辑器开关条件二选一，同一时刻只存在一个 role="status"。
  const noticeNode = <StatusNotice message={notice?.message ?? ''} tone={notice?.tone} onDismiss={/* dismissNotice 用户关闭当前提示。 */ () => setNotice(null)} />;

  return (
    <div className="min-w-0 space-y-8 animate-fade-in">
      {(ledgerError || settingsError) && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{ledgerError || settingsError}</div>}
      {!editorOpen && noticeNode}
      <PageHeader title="采购台账" description="记录每一笔买入成本，由系统冻结最低售价，避免议价跌破成本。">
        <div className="flex flex-wrap gap-2">
          <button type="button" onClick={/* callback 展开或收起成本参数面板。 */ () => setCostEditorOpen(/* open 是成本参数面板当前的展开状态。 */ open => !open)} className="inline-flex items-center gap-2 rounded-xl bg-slate-100 px-4 py-3 text-sm font-bold text-slate-700 hover:bg-slate-200"><Calculator className="h-4 w-4" />成本参数</button>
          <button type="button" onClick={/* callback 打开老商品接入面板；打开本身不发起任何请求。 */ () => setAdoptionOpen(true)} className="inline-flex items-center gap-2 rounded-xl bg-slate-100 px-4 py-3 text-sm font-bold text-slate-700 hover:bg-slate-200">{RESALE_LISTED_ITEM_ADOPTION_ENTRY}</button>
          <button type="button" onClick={openNewPurchase} className="inline-flex items-center gap-2 rounded-xl bg-slate-950 px-4 py-3 text-sm font-bold text-white hover:bg-slate-800"><Plus className="h-4 w-4" />新建采购单</button>
        </div>
      </PageHeader>

      {adoptionOpen && (
        <ResaleListedItemAdoptionPanel onClose={/* closeAdoption 关闭接入面板并丢弃未提交的输入。 */ () => setAdoptionOpen(false)} onAdopted={handleAdopted} />
      )}

      {costEditorOpen && (
        <section className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm" aria-labelledby="resale-cost-settings-title">
          <div className="flex items-start justify-between gap-4">
            <div>
              <h2 id="resale-cost-settings-title" className="font-black text-slate-900">成本参数</h2>
              <p className="mt-1 text-xs text-slate-500">最低售价 =（买入价 + 买入运费 + 卖出运费 + 目标毛利）÷（1 − 平台费率 − 退货损耗率），结果向上取整到分。费率之和必须小于 100%。</p>
            </div>
            <HandCoins className="h-5 w-5 text-sky-500" />
          </div>
          <div className="mt-4 grid gap-4 md:grid-cols-2 lg:grid-cols-4">
            <div className="space-y-2">
              <label htmlFor="resale-platform-fee" className="block text-sm font-bold text-gray-800">平台服务费率（万分比）</label>
              <input id="resale-platform-fee" type="number" min={0} value={costDraft.platformFeeBps} onChange={/* callback 更新平台服务费率。 */ event => updateCostRateField('platformFeeBps', event.target.value)} className="ios-input w-full rounded-xl px-4 py-3" />
              <p className="text-xs text-slate-500">当前 {formatBasisPoints(costDraft.platformFeeBps)}；100 表示 1%</p>
            </div>
            <div className="space-y-2">
              <label htmlFor="resale-return-loss" className="block text-sm font-bold text-gray-800">退货损耗率（万分比）</label>
              <input id="resale-return-loss" type="number" min={0} value={costDraft.returnLossBps} onChange={/* callback 更新退货损耗率。 */ event => updateCostRateField('returnLossBps', event.target.value)} className="ios-input w-full rounded-xl px-4 py-3" />
              <p className="text-xs text-slate-500">当前 {formatBasisPoints(costDraft.returnLossBps)}；100 表示 1%</p>
            </div>
            <div className="space-y-2">
              <label htmlFor="resale-default-sell-shipping" className="block text-sm font-bold text-gray-800">默认卖出运费（元）</label>
              <input id="resale-default-sell-shipping" value={costDraft.defaultSellShipping} onChange={/* callback 更新默认卖出运费。 */ event => updateCostTextField('defaultSellShipping', event.target.value)} placeholder="例如：12.00" className="ios-input w-full rounded-xl px-4 py-3" />
            </div>
            <div className="space-y-2">
              <label htmlFor="resale-default-target-profit" className="block text-sm font-bold text-gray-800">默认目标毛利（元）</label>
              <input id="resale-default-target-profit" value={costDraft.defaultTargetProfit} onChange={/* callback 更新默认目标毛利。 */ event => updateCostTextField('defaultTargetProfit', event.target.value)} placeholder="例如：30.00" className="ios-input w-full rounded-xl px-4 py-3" />
            </div>
            <div className="space-y-2">
              <label htmlFor="resale-pressure-days" className="block text-sm font-bold text-gray-800">压货提醒阈值（天）</label>
              <input id="resale-pressure-days" type="number" min={0} value={costDraft.pressureDays} onChange={/* callback 更新压货提醒阈值。 */ event => updateCostPressureDays(event.target.value)} className="ios-input w-full rounded-xl px-4 py-3" />
              <p className="text-xs text-slate-500">{costDraft.pressureDays > 0 ? `上架超过 ${costDraft.pressureDays} 天给出降价建议；仅提醒，不自动改价。` : '0 表示关闭压货提醒。'}</p>
            </div>
            <div className="space-y-2">
              <label htmlFor="resale-max-buy-price" className="block text-sm font-bold text-gray-800">单件买入上限（元）</label>
              <input id="resale-max-buy-price" value={costDraft.maxBuyPrice} onChange={/* callback 更新单件买入上限。 */ event => updateCostMoneyField('maxBuyPrice', event.target.value)} placeholder="留空表示不限制" className="ios-input w-full rounded-xl px-4 py-3" />
              <p className="text-xs text-slate-500">要价高于该上限的候选不进选品池；等于上限不拒绝。</p>
            </div>
            <div className="space-y-2">
              <label htmlFor="resale-min-profit" className="block text-sm font-bold text-gray-800">最低可接受毛利（元）</label>
              <input id="resale-min-profit" value={costDraft.minProfit} onChange={/* callback 更新最低可接受毛利。 */ event => updateCostMoneyField('minProfit', event.target.value)} placeholder="留空表示只用默认目标毛利" className="ios-input w-full rounded-xl px-4 py-3" />
              <p className="text-xs text-slate-500">只影响最高可出价，不影响预估毛利与日均毛利。</p>
            </div>
            <div className="space-y-2">
              <label htmlFor="resale-allowed-categories" className="block text-sm font-bold text-gray-800">类目白名单（每行或逗号分隔）</label>
              <textarea id="resale-allowed-categories" value={costListText.allowedCategories} onChange={/* callback 记录类目白名单输入原文。 */ event => updateCostListText('allowedCategories', event.target.value)} placeholder="留空表示不限制；按类目文本精确相等匹配" className="ios-input min-h-24 w-full resize-y rounded-xl px-4 py-3" />
            </div>
            <div className="space-y-2">
              <label htmlFor="resale-banned-brand-keywords" className="block text-sm font-bold text-gray-800">品牌黑名单关键词（每行或逗号分隔）</label>
              <textarea id="resale-banned-brand-keywords" value={costListText.bannedBrandKeywords} onChange={/* callback 记录品牌黑名单输入原文。 */ event => updateCostListText('bannedBrandKeywords', event.target.value)} placeholder="留空表示不限制；按子串包含匹配" className="ios-input min-h-24 w-full resize-y rounded-xl px-4 py-3" />
            </div>
            <div className="space-y-2">
              <label htmlFor="resale-require-qualified" className="block text-sm font-bold text-gray-800">需资质类目关键词（每行或逗号分隔）</label>
              <textarea id="resale-require-qualified" value={costListText.requireQualified} onChange={/* callback 记录需资质类目关键词输入原文。 */ event => updateCostListText('requireQualified', event.target.value)} placeholder="留空表示不限制；命中即不买" className="ios-input min-h-24 w-full resize-y rounded-xl px-4 py-3" />
            </div>
            <div className="space-y-2">
              <label htmlFor="resale-virtual-keywords" className="block text-sm font-bold text-gray-800">虚拟与服务关键词（每行或逗号分隔）</label>
              <textarea id="resale-virtual-keywords" value={costListText.virtualKeywords} onChange={/* callback 记录虚拟与服务关键词输入原文。 */ event => updateCostListText('virtualKeywords', event.target.value)} placeholder="留空表示不限制；命中即不买" className="ios-input min-h-24 w-full resize-y rounded-xl px-4 py-3" />
            </div>
          </div>
          <div className="mt-5 flex items-center justify-between gap-3">
            <p className="text-xs text-slate-500">{settingsLoading ? '正在读取成本参数…' : settings && settings.updatedAt > 0 ? `最近保存：${new Date(settings.updatedAt * 1000).toLocaleString()}` : '尚未保存过成本参数，当前按零费率计算底价。'}</p>
            <button type="button" disabled={settingsSaving} onClick={/* callback 保存成本参数表单。 */ () => void saveCostSettings()} className="inline-flex items-center gap-2 rounded-xl bg-sky-600 px-5 py-2.5 text-sm font-bold text-white transition-colors hover:bg-sky-700 disabled:opacity-50"><Save className="h-4 w-4" />保存成本参数</button>
          </div>
        </section>
      )}

      <div className="flex flex-wrap items-center gap-2">
        <button type="button" onClick={/* callback 切换到全部状态。 */ () => changeFilter('')} className={`rounded-full px-3 py-1.5 text-xs font-bold ${statusFilter === '' ? 'bg-slate-950 text-white' : 'bg-slate-100 text-slate-600'}`}>全部</button>
        {RESALE_STATUS_OPTIONS.map(/* status 是筛选条中的单个状态选项。 */ status => (
          <button key={status} type="button" onClick={/* callback 切换到当前状态筛选。 */ () => changeFilter(status)} className={`rounded-full px-3 py-1.5 text-xs font-bold ${statusFilter === status ? 'bg-slate-950 text-white' : 'bg-slate-100 text-slate-600'}`}>{RESALE_STATUS_LABELS[status]}</button>
        ))}
        <input id="resale-ledger-show-abandoned" type="checkbox" checked={showAbandoned} onChange={/* abandonedVisibilityChange 只切换本地归档可见性，不发起列表请求。 */ event => setShowAbandoned(event.target.checked)} />
        <label htmlFor="resale-ledger-show-abandoned" className="text-xs text-slate-600">显示已放弃采购单</label>
      </div>

      <div className="grid gap-4 md:grid-cols-2">
        {purchases.filter(/* purchase 是当前服务端筛选结果中的采购单；未勾选时仅隐藏已放弃记录。 */ purchase => showAbandoned || purchase.status !== 'abandoned').map(/* purchase 是通过归档可见性过滤后待渲染的采购单。 */ purchase => (
          <article key={purchase.id} className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm">
            <div className="flex items-start justify-between gap-4">
              <div className="min-w-0">
                <h2 className="truncate font-black text-slate-900">{purchase.title}</h2>
                <p className="mt-1 text-xs text-slate-500">{purchase.category || '未填类目'} · 买入 {formatYuan(purchase.buyPrice)} + 运费 {formatYuan(purchase.buyShipping)}</p>
              </div>
              <span className={`shrink-0 rounded-full px-2.5 py-1 text-[11px] font-bold ${RESALE_STATUS_BADGES[purchase.status]}`}>{RESALE_STATUS_LABELS[purchase.status]}</span>
            </div>
            <dl className="mt-4 grid grid-cols-2 gap-2 rounded-2xl bg-slate-50 p-3 text-xs">
              <div><dt className="text-slate-500">最低售价（服务端冻结）</dt><dd className="mt-0.5 font-black text-slate-900">{formatYuan(purchase.floorPrice)}</dd></div>
              <div><dt className="text-slate-500">预期售价</dt><dd className="mt-0.5 font-black text-slate-900">{formatExpectedYuan(purchase.expectedPrice)}</dd></div>
              <div><dt className="text-slate-500">卖出运费</dt><dd className="mt-0.5 font-bold text-slate-700">{formatOptionalYuan(purchase.sellShipping)}</dd></div>
              <div><dt className="text-slate-500">目标毛利</dt><dd className="mt-0.5 font-bold text-slate-700">{formatOptionalYuan(purchase.targetProfit)}</dd></div>
            </dl>
            {(purchase.conditionNote || purchase.accessories) && <p className="mt-3 text-xs leading-5 text-slate-600">{purchase.conditionNote}{purchase.conditionNote && purchase.accessories ? ' · ' : ''}{purchase.accessories}</p>}
            {purchase.listedItemId && <p className="mt-2 text-xs text-indigo-700">已上架商品：{purchase.listedItemId}{purchase.listedCookieId ? `（账号 ${purchase.listedCookieId}）` : ''}</p>}
            <div className="mt-5 flex gap-2">
              <button type="button" onClick={/* callback 打开当前采购单编辑器。 */ () => openPurchase(purchase)} className="inline-flex items-center gap-1.5 rounded-lg bg-slate-100 px-3 py-2 text-xs font-bold text-slate-700"><Edit3 className="h-3.5 w-3.5" />编辑</button>
              <button type="button" onClick={/* callback 请求删除当前采购单，由确认框二次确认。 */ () => requestPurchaseRemoval(purchase.id)} className="inline-flex items-center gap-1.5 rounded-lg bg-red-50 px-3 py-2 text-xs font-bold text-red-600"><Trash2 className="h-3.5 w-3.5" />删除</button>
              {purchase.status === 'listed' && (
                <button type="button" onClick={/* callback 打开当前采购单的老商品改价面板；打开本身不发起任何平台请求。 */ () => setRepricePurchaseId(purchase.id)} className="inline-flex items-center gap-1.5 rounded-lg bg-slate-100 px-3 py-2 text-xs font-bold text-slate-700">{RESALE_LISTED_ITEM_REPRICE_ENTRY}</button>
              )}
            </div>
            {repricePurchaseId === purchase.id && (
              <ResaleListedItemRepricePanel purchaseId={purchase.id} onClose={/* closeReprice 关闭改价面板并丢弃未提交的目标价。 */ () => setRepricePurchaseId(null)} />
            )}
            <ResalePricingAdvicePanel purchaseId={purchase.id} advice={adviceState.adviceByPurchase[purchase.id] ?? null} loading={Boolean(adviceState.loadingByPurchase[purchase.id])} error={adviceState.errorByPurchase[purchase.id] ?? ''} onRequest={requestPricingAdvice} />
          </article>
        ))}
        {!loading && purchases.length === 0 && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500 md:col-span-2">还没有采购记录，先新建一条吧。</div>}
      </div>

      {editorOpen && createPortal(
        <div className="modal-overlay" role="presentation">
          <div className="modal-container" style={{ maxWidth: '64rem' }} role="dialog" aria-modal="true" aria-labelledby="resale-purchase-editor-title">
            <div className="modal-header flex items-start justify-between gap-4">
              <div>
                <p className="text-xs font-black uppercase tracking-[0.2em] text-sky-600">Resale purchase editor</p>
                <h2 id="resale-purchase-editor-title" className="mt-1 text-2xl font-black tracking-tight text-gray-950">{editingID === null ? '新建采购单' : '编辑采购单'}</h2>
                <p className="mt-1 text-sm font-medium text-gray-500">最低售价由服务端按成本参数冻结，保存后立即生效。</p>
              </div>
              <button type="button" onClick={closeEditor} className="flex h-10 w-10 flex-shrink-0 items-center justify-center rounded-2xl bg-gray-100 transition-colors hover:bg-gray-200" aria-label="关闭编辑器"><X className="h-5 w-5 text-gray-600" /></button>
            </div>

            <div className="modal-body space-y-5">
              {noticeNode}
              <div className="grid gap-4 md:grid-cols-2">
                <div className="space-y-2 md:col-span-2">
                  <label htmlFor="resale-title" className="block text-sm font-bold text-gray-800">商品标题</label>
                  <input id="resale-title" value={draft.title} onChange={/* callback 更新商品标题。 */ event => updateDraftField('title', event.target.value)} placeholder="例如：iPad Pro 11 寸 256G 深空灰" className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-category" className="block text-sm font-bold text-gray-800">类目</label>
                  <input id="resale-category" value={draft.category} onChange={/* callback 更新类目文本。 */ event => updateDraftField('category', event.target.value)} placeholder="例如：平板电脑" className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-status" className="block text-sm font-bold text-gray-800">状态</label>
                  <select id="resale-status" value={draft.status} onChange={updateDraftStatus} className="ios-input w-full rounded-xl px-4 py-3">
                    {RESALE_STATUS_OPTIONS.map(/* status 是状态下拉中的单个可选项。 */ status => <option key={status} value={status}>{RESALE_STATUS_LABELS[status]}</option>)}
                  </select>
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-buy-price" className="block text-sm font-bold text-gray-800">买入价（元，不含运费）</label>
                  <input id="resale-buy-price" value={draft.buyPrice} onChange={/* callback 更新买入价。 */ event => updateDraftField('buyPrice', event.target.value)} placeholder="例如：100.00" className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-buy-shipping" className="block text-sm font-bold text-gray-800">买入运费（元）</label>
                  <input id="resale-buy-shipping" value={draft.buyShipping} onChange={/* callback 更新买入运费。 */ event => updateDraftField('buyShipping', event.target.value)} placeholder="例如：10.00" className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-sell-shipping" className="block text-sm font-bold text-gray-800">卖出运费（元，留空沿用默认）</label>
                  <input id="resale-sell-shipping" value={draft.sellShipping} onChange={/* callback 更新本单卖出运费。 */ event => updateDraftField('sellShipping', event.target.value)} placeholder="留空或 0.00 沿用成本参数默认值" className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-target-profit" className="block text-sm font-bold text-gray-800">目标毛利（元，留空沿用默认）</label>
                  <input id="resale-target-profit" value={draft.targetProfit} onChange={/* callback 更新本单目标毛利。 */ event => updateDraftField('targetProfit', event.target.value)} placeholder="留空或 0.00 沿用成本参数默认值" className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-expected-price" className="block text-sm font-bold text-gray-800">预期售价（元，未校准可留空）</label>
                  <input id="resale-expected-price" value={draft.expectedPrice} onChange={/* callback 更新预期售价。 */ event => updateDraftField('expectedPrice', event.target.value)} placeholder="留空表示尚未校准" className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-bought-at" className="block text-sm font-bold text-gray-800">买入时间</label>
                  <input id="resale-bought-at" type="datetime-local" value={toDateTimeLocal(draft.boughtAt)} onChange={updateDraftBoughtAt} className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-source-item-id" className="block text-sm font-bold text-gray-800">原商品标识</label>
                  <input id="resale-source-item-id" value={draft.sourceItemId} onChange={/* callback 更新原卖家商品标识。 */ event => updateDraftField('sourceItemId', event.target.value)} placeholder="可留空" className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-source-url" className="block text-sm font-bold text-gray-800">原商品链接</label>
                  <input id="resale-source-url" value={draft.sourceUrl} onChange={/* callback 更新原商品链接。 */ event => updateDraftField('sourceUrl', event.target.value)} placeholder="仅用于人工核对" className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-listed-cookie-id" className="block text-sm font-bold text-gray-800">上架账号标识</label>
                  <input id="resale-listed-cookie-id" value={draft.listedCookieId} onChange={/* callback 更新上架账号标识。 */ event => updateDraftField('listedCookieId', event.target.value)} placeholder="未上架可留空" className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-listed-item-id" className="block text-sm font-bold text-gray-800">上架商品标识</label>
                  <input id="resale-listed-item-id" value={draft.listedItemId} onChange={/* callback 更新上架商品标识。 */ event => updateDraftField('listedItemId', event.target.value)} placeholder="上架后填写，AI 议价据此反查底价" className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2 md:col-span-2">
                  <label htmlFor="resale-condition-note" className="block text-sm font-bold text-gray-800">成色备注</label>
                  <textarea id="resale-condition-note" value={draft.conditionNote} onChange={/* callback 更新成色备注。 */ event => updateDraftField('conditionNote', event.target.value)} placeholder="例如：屏幕无划痕，电池健康 89%" className="ios-input min-h-24 w-full resize-y rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2 md:col-span-2">
                  <label htmlFor="resale-accessories" className="block text-sm font-bold text-gray-800">配件清单</label>
                  <textarea id="resale-accessories" value={draft.accessories} onChange={/* callback 更新配件清单。 */ event => updateDraftField('accessories', event.target.value)} placeholder="例如：原装充电器、包装盒、说明书" className="ios-input min-h-24 w-full resize-y rounded-xl px-4 py-3" />
                </div>
              </div>

              <aside className="rounded-2xl border border-sky-100 bg-sky-50/60 p-4 text-xs leading-5 text-slate-600">
                <p className="flex items-center gap-2 font-bold text-sky-900"><Receipt className="h-4 w-4" />底价说明</p>
                <p className="mt-2">最低售价由服务端按当前成本参数冻结，保存后不会随参数变化自动漂移；需要按新参数重算时请再次保存本单。</p>
                <p className="mt-2 flex items-center gap-2"><Package className="h-4 w-4" />卖出运费与目标毛利留空或填 0.00 时，沿用成本参数中的默认值。</p>
              </aside>
            </div>

            <div className="modal-footer flex items-center justify-end gap-3">
              <button type="button" onClick={closeEditor} className="rounded-xl bg-gray-100 px-5 py-2.5 text-sm font-bold text-gray-700 transition-colors hover:bg-gray-200">取消</button>
              <button type="button" disabled={saving} onClick={/* callback 保存采购单草稿。 */ () => void savePurchase()} className="inline-flex items-center gap-2 rounded-xl bg-sky-600 px-5 py-2.5 text-sm font-bold text-white transition-colors hover:bg-sky-700 disabled:opacity-50"><Save className="h-4 w-4" />保存采购单</button>
            </div>
          </div>
        </div>,
        document.body,
      )}
      <ConfirmDialog
        open={pendingRemovalId !== null}
        title="删除采购单"
        message="确定删除这条采购单吗？删除后无法恢复。"
        confirmLabel="确认删除采购单"
        cancelLabel="取消"
        onConfirm={/* confirmRemoval 用户确认后执行删除。 */ () => void confirmPurchaseRemoval()}
        onCancel={/* cancelRemoval 用户放弃删除，采购单保持不变。 */ () => setPendingRemovalId(null)}
      />
    </div>
  );
};

export default ResaleLedger;
