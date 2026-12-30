import { ClipboardList, Filter, ScanSearch, Trash2 } from 'lucide-react';
import React, { useCallback, useEffect, useState } from 'react';
import ConfirmDialog from '../../../../shared/ui/ConfirmDialog';
import { PageHeader } from '../../../../shared/ui/PageHeader';
import StatusNotice, { type StatusNoticeState, type StatusNoticeTone } from '../../../../shared/ui/StatusNotice';
import {
  formatAskPrice,
  formatConfidence,
  formatParsedFreeShipping,
  formatPressureDays,
  formatProfitPerDay,
  formatResaleFloorCents,
  formatScreeningLayerLabel,
  formatScreeningValue,
  formatSignedYuan,
  formatYuan,
  parseResaleFloorYuanCents,
  resaleFloorInputValue,
} from '../format';
import { useResaleCandidateEntry } from '../assistHooks';
import ResaleCandidateEntryPanel from '../components/ResaleCandidateEntryPanel';
import ResaleRiskFlagPanel from '../components/ResaleRiskFlagPanel';
import { useResaleCandidates } from '../hooks';
import {
  RESALE_DECISION_LABELS,
  RESALE_DECISION_OPTIONS,
  RESALE_FLOOR_SOURCE_MAX_CHARS,
  type ResaleCandidate,
  type ResaleCandidateDecision,
  type ResaleCandidatesProps,
  type ResaleScreeningEntry,
  type ResaleScreeningResult,
} from '../types';

/** RESALE_DECISION_BADGES 保存筛选结论到徽标配色的固定映射，让候选列表一眼区分建议买与不买。 */
const RESALE_DECISION_BADGES: Readonly<Record<ResaleCandidateDecision, string>> = {
  buy: 'bg-emerald-50 text-emerald-700',
  watch: 'bg-amber-50 text-amber-700',
  pass: 'bg-rose-50 text-rose-700',
  '': 'bg-slate-100 text-slate-500',
};

/** RESALE_CARD_ACTION_CLASS 是候选卡片内次要操作按钮（四层筛选、转采购、录入底价、取消录入）的统一样式。
 * 四处完全相同的类名只保留一份：页面分片有硬字节预算，按钮每多一个就多一份重复字符串会直接吃掉预算余量。 */
const RESALE_CARD_ACTION_CLASS = 'inline-flex items-center gap-1.5 rounded-lg bg-slate-100 px-3 py-2 text-xs font-bold text-slate-700 disabled:opacity-50';
/** RESALE_CARD_PRIMARY_ACTION_CLASS 是卡片内主操作（保存回收底价）按钮的样式，与次要操作在视觉上区分。 */
const RESALE_CARD_PRIMARY_ACTION_CLASS = 'inline-flex items-center gap-1.5 rounded-lg bg-slate-950 px-3 py-2 font-bold text-white disabled:opacity-50';

/**
 * BatchRankingPanel 展示一次批量筛选后的日均毛利排序汇总。
 * 候选列表顺序永远不变：列表顺序是用户录入与扫读的依据，重排会让同一个候选在两次刷新之间跳位置。
 * 因此排序结果只在这个独立面板里呈现，响应顺序与候选卡片顺序没有任何对应关系。
 */
const BatchRankingPanel: React.FC<{
  /** entries 是按日均毛利降序重排的批量筛选结论；不可比较条目已在服务端置尾。 */
  entries: ResaleScreeningEntry[];
}> = ({ entries }) => (
  <section className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm" aria-label="批量筛选排序">
    <h2 className="font-black text-slate-900">批量筛选排序</h2>
    <p className="mt-1 text-xs text-slate-500">按日均毛利从高到低排列；日均毛利无法估算的条目排在末尾。候选列表顺序不变。</p>
    <ol className="mt-4 space-y-2 text-xs">
      {entries.map(/* entry 是排序汇总中的单条带主键筛选结论。 */ entry => (
        <li key={entry.candidateId} className="flex flex-wrap items-center gap-2 rounded-2xl bg-slate-50 px-3 py-2">
          <span className="font-bold text-slate-900">候选 #{entry.candidateId}</span>
          <span className={`shrink-0 rounded-full px-2.5 py-1 text-[11px] font-bold ${RESALE_DECISION_BADGES[entry.result.decision]}`}>{RESALE_DECISION_LABELS[entry.result.decision]}</span>
          <span className="font-black text-slate-900">{formatProfitPerDay(entry.result.profitPerDay, entry.result.pressureDays)}</span>
        </li>
      ))}
    </ol>
  </section>
);

/** ScreeningPanel 展示单条候选最近一次四层筛选的完整留痕；未校准的预期售价必须显式标记，不能当成真实定价。 */
const ScreeningPanel: React.FC<{
  /** screening 是该候选最近一次四层筛选的服务端结论；金额可为负，警示可直接展示。 */
  screening: ResaleScreeningResult;
}> = ({ screening }) => (
  <section className="mt-4 rounded-2xl border border-slate-200 bg-slate-50 p-4 text-xs" aria-label="四层筛选留痕">
    <div className="flex items-center gap-2 font-bold text-slate-900">
      <Filter className="h-3.5 w-3.5" />
      四层筛选结论：{RESALE_DECISION_LABELS[screening.decision]}
    </div>
    <dl className="mt-3 grid grid-cols-2 gap-2 md:grid-cols-4">
      <div><dt className="text-slate-500">预期售价</dt><dd className="mt-0.5 font-black text-slate-900">{screening.calibrated ? formatYuan(screening.expectedPrice) : '未校准'}</dd></div>
      <div><dt className="text-slate-500">最高可出价</dt><dd className="mt-0.5 font-black text-slate-900">{formatYuan(screening.maxBid)}</dd></div>
      <div><dt className="text-slate-500">预估毛利</dt><dd className="mt-0.5 font-black text-slate-900">{formatSignedYuan(screening.estimatedProfit)}</dd></div>
      <div><dt className="text-slate-500">压货天数</dt><dd className="mt-0.5 font-bold text-slate-700">{formatPressureDays(screening.pressureDays)}</dd></div>
    </dl>
    <p className="mt-2 text-slate-500">日均毛利：{formatProfitPerDay(screening.profitPerDay, screening.pressureDays)}</p>
    <ul className="mt-3 space-y-1">
      {screening.layers.map(/* layer 是四层留痕中的单层结论。 */ layer => (
        <li key={layer.layer} className="flex items-start gap-2">
          <span className={`shrink-0 rounded-full px-2 py-0.5 font-bold ${layer.passed ? 'bg-emerald-50 text-emerald-700' : 'bg-rose-50 text-rose-700'}`}>{formatScreeningLayerLabel(layer.layer)}</span>
          <span className="text-slate-600">{layer.reason}（{formatScreeningValue(layer.value)}）</span>
        </li>
      ))}
    </ul>
    {screening.warnings.length > 0 && (
      <ul className="mt-3 space-y-1 text-amber-700">
        {screening.warnings.map(/* warning 是筛选给出的单条中文警示。 */ warning => <li key={warning}>⚠ {warning}</li>)}
      </ul>
    )}
  </section>
);

/** CandidateCard 展示单条候选的原文摘要、AI 解析字段、置信标记、结论选择与筛选入口；原文是唯一事实来源。 */
const CandidateCard: React.FC<{
  /** candidate 是当前候选的服务端模型。 */
  candidate: ResaleCandidate;
  /** screening 是该候选最近一次筛选留痕；尚未筛选时为 undefined。 */
  screening?: ResaleScreeningResult;
  /** saving 表示变更请求是否正在进行，用于禁用重复提交。 */
  saving: boolean;
  /** onDecisionChange 记录用户选择的结论；空串表示清空结论。 */
  onDecisionChange: (id: number, decision: ResaleCandidateDecision) => void;
  /** onScreen 触发一次本地四层筛选。 */
  onScreen: (id: number) => void;
  /** onCreatePurchase 由该候选的解析结果预填并创建采购单；全程零平台请求。 */
  onCreatePurchase: (id: number) => void;
  /** onRemove 请求删除该候选；真正的删除由父组件在二次确认后执行。 */
  onRemove: (id: number) => void;
  /** onSaveFloor 保存人工录入的回收底价；floorCents 为 0 表示清空底价，成功后 resolve、失败后 reject 由父组件统一提示。 */
  onSaveFloor: (id: number, floorCents: number, source: string) => Promise<void>;
  /** onFloorInvalid 在金额格式非法时由父组件写入页内提示；卡片内不自己渲染提示，避免出现第二个 role="status"。 */
  onFloorInvalid: (message: string) => void;
}> = ({ candidate, screening, saving, onDecisionChange, onScreen, onCreatePurchase, onRemove, onSaveFloor, onFloorInvalid }) => {
  // confidenceLabels 是解析字段置信标记的可读标签；尚未解析时为空列表。
  const confidenceLabels = formatConfidence(candidate.parsed.confidence);
  // editingFloor 表示当前卡片是否展开回收底价录入表单；每个候选各自持有，切换候选不会带走另一个候选的草稿。
  const [editingFloor, setEditingFloor] = useState(false);
  // floorYuan 是用户正在编辑的回收底价元字符串；未录入时初值为空串，绝不预填 0。
  const [floorYuan, setFloorYuan] = useState('');
  // floorSource 是用户正在编辑的底价来源说明；超长由输入框上限与服务端截断双重约束。
  const [floorSource, setFloorSource] = useState('');
  // hasFloor 表示该候选是否已录入回收底价；库里 0 表示未录入，按钮文案据此区分录入与修改。
  const hasFloor = candidate.resaleFloorCents > 0;

  // openFloorEditor 用服务端当前值初始化录入表单；每次展开都重新取服务端值，避免上一轮残留草稿被误提交。
  const openFloorEditor = (): void => {
    setFloorYuan(resaleFloorInputValue(candidate.resaleFloorCents));
    setFloorSource(candidate.resaleFloorSource);
    setEditingFloor(true);
  };

  // cancelFloorEditor 丢弃本次草稿并收起表单；取消不发起任何请求，也不改写服务端值。
  const cancelFloorEditor = (): void => {
    setFloorYuan('');
    setFloorSource('');
    setEditingFloor(false);
  };

  // submitFloor 校验金额后提交回收底价；格式非法时只写页内提示，保存失败时保留用户输入以便改正后重试。
  const submitFloor = async (): Promise<void> => {
    // floorCents 是解析出的回收底价（分）；null 表示格式非法，必须在发起请求前拦住。
    const floorCents = parseResaleFloorYuanCents(floorYuan);
    if (floorCents === null) {
      onFloorInvalid('回收底价格式不正确：请填写非负金额，最多两位小数');
      return;
    }
    // 成功后收起表单；失败时父组件已写入页内提示，这里保留草稿不收起，方便用户改正后重试。
    await onSaveFloor(candidate.id, floorCents, floorSource)
      .then(/* floorSaved 底价保存成功，收起录入表单并丢弃草稿。 */ () => setEditingFloor(false))
      .catch(/* floorRejected 底价保存失败，父组件已写入提示；不收起表单以便改正后重试。 */ () => undefined);
  };

  return (
    <article className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <h3 className="truncate font-black text-slate-900">{candidate.parsed.brand || '未识别品牌'} {candidate.parsed.model || '未识别型号'}</h3>
          <p className="mt-1 text-xs text-slate-500">{candidate.parsed.category || '未识别类目'} · {candidate.parsed.condition || '未识别成色'}</p>
        </div>
        <span className={`shrink-0 rounded-full px-2.5 py-1 text-[11px] font-bold ${RESALE_DECISION_BADGES[candidate.decision]}`}>{RESALE_DECISION_LABELS[candidate.decision]}</span>
      </div>
      <dl className="mt-4 grid grid-cols-2 gap-2 rounded-2xl bg-slate-50 p-3 text-xs md:grid-cols-4">
        <div><dt className="text-slate-500">卖家要价</dt><dd className="mt-0.5 font-black text-slate-900">{formatAskPrice(candidate.parsed.askPrice)}</dd></div>
        <div><dt className="text-slate-500">卖家运费</dt><dd className="mt-0.5 font-bold text-slate-700">{formatYuan(candidate.parsed.askShipping)}</dd></div>
        <div><dt className="text-slate-500">包邮</dt><dd className="mt-0.5 font-bold text-slate-700">{formatParsedFreeShipping(candidate.parsed.freeShipping)}</dd></div>
        <div><dt className="text-slate-500">回收底价</dt><dd className="mt-0.5 font-bold text-slate-700">{formatResaleFloorCents(candidate.resaleFloorCents)}</dd></div>
      </dl>
      {hasFloor && candidate.resaleFloorSource && <p className="mt-2 text-xs text-slate-500">回收底价来源：{candidate.resaleFloorSource}</p>}
      {candidate.parsed.accessories && <p className="mt-3 text-xs text-slate-600">配件：{candidate.parsed.accessories}</p>}
      {confidenceLabels.length > 0 && <p className="mt-2 text-xs text-slate-500">解析置信：{confidenceLabels.join('、')}</p>}
      <ResaleRiskFlagPanel riskFlags={candidate.riskFlags} duplicateOf={candidate.duplicateOf} />
      {candidate.parsed.notes.length > 0 && (
        <ul className="mt-2 space-y-1 text-xs text-amber-700">
          {candidate.parsed.notes.map(/* note 是解析给出的单条待人工核对提示。 */ note => <li key={note}>⚠ {note}</li>)}
        </ul>
      )}
      <details className="mt-3 text-xs text-slate-500">
        <summary className="cursor-pointer font-bold text-slate-700">查看原文</summary>
        <p className="mt-2 whitespace-pre-wrap break-words leading-5 text-slate-600">{candidate.rawText}</p>
      </details>
      <div className="mt-5 flex flex-wrap items-center gap-2">
        <label htmlFor={`resale-candidate-decision-${candidate.id}`} className="sr-only">筛选结论</label>
        <select id={`resale-candidate-decision-${candidate.id}`} value={candidate.decision} disabled={saving} onChange={/* callback 记录用户选择的结论。 */ event => onDecisionChange(candidate.id, event.target.value as ResaleCandidateDecision)} className="ios-input rounded-xl px-3 py-2 text-xs">
          {RESALE_DECISION_OPTIONS.map(/* decision 是结论下拉中的单个可选项。 */ decision => <option key={decision} value={decision}>{RESALE_DECISION_LABELS[decision]}</option>)}
        </select>
        <button type="button" disabled={saving} onClick={/* callback 触发一次本地四层筛选。 */ () => onScreen(candidate.id)} className={RESALE_CARD_ACTION_CLASS}><ScanSearch className="h-3.5 w-3.5" />四层筛选</button>
        <button type="button" disabled={saving} onClick={/* callback 由该候选预填并创建采购单。 */ () => onCreatePurchase(candidate.id)} className={RESALE_CARD_ACTION_CLASS}>转采购</button>
        <button type="button" disabled={saving} onClick={/* callback 展开回收底价录入表单并用服务端当前值初始化。 */ () => openFloorEditor()} className={RESALE_CARD_ACTION_CLASS}>{hasFloor ? '修改回收底价' : '录入回收底价'}</button>
        <button type="button" disabled={saving} onClick={/* callback 请求删除当前候选，由父组件二次确认。 */ () => onRemove(candidate.id)} className="inline-flex items-center gap-1.5 rounded-lg bg-red-50 px-3 py-2 text-xs font-bold text-red-600 disabled:opacity-50"><Trash2 className="h-3.5 w-3.5" />删除</button>
      </div>
      {editingFloor && (
        <section className="mt-4 rounded-2xl border border-slate-200 bg-slate-50 p-4 text-xs" aria-label={`回收底价录入 ${candidate.id}`}>
          <p className="text-slate-500">回收底价只与行情中位价并列展示，不参与任何定价或筛选判定；留空金额保存即清空底价。</p>
          <div className="mt-3 grid gap-2 md:grid-cols-2">
            <div>
              <label htmlFor={`resale-candidate-floor-yuan-${candidate.id}`} className="block font-bold text-slate-700">回收底价（元）</label>
              <input id={`resale-candidate-floor-yuan-${candidate.id}`} value={floorYuan} disabled={saving} onChange={/* callback 记录金额输入，输入本身不发起请求。 */ event => setFloorYuan(event.target.value)} placeholder="例如 880.00" className="ios-input mt-1 w-full rounded-xl px-3 py-2" />
            </div>
            <div>
              <label htmlFor={`resale-candidate-floor-source-${candidate.id}`} className="block font-bold text-slate-700">底价来源说明</label>
              <input id={`resale-candidate-floor-source-${candidate.id}`} value={floorSource} maxLength={RESALE_FLOOR_SOURCE_MAX_CHARS} disabled={saving} onChange={/* callback 记录来源说明输入，输入本身不发起请求。 */ event => setFloorSource(event.target.value)} placeholder="例如 转转询价" className="ios-input mt-1 w-full rounded-xl px-3 py-2" />
            </div>
          </div>
          <div className="mt-3 flex flex-wrap items-center gap-2">
            <button type="button" disabled={saving} onClick={/* callback 校验金额并提交回收底价。 */ () => void submitFloor()} className={RESALE_CARD_PRIMARY_ACTION_CLASS}>保存回收底价</button>
            <button type="button" disabled={saving} onClick={/* callback 丢弃草稿并收起表单，不发起任何请求。 */ () => cancelFloorEditor()} className={RESALE_CARD_ACTION_CLASS}>取消录入</button>
          </div>
        </section>
      )}
      {screening && <ScreeningPanel screening={screening} />}
    </article>
  );
};

/** 选品池页面；候选原文是唯一事实来源，AI 只做结构化解析，筛选全程本地计算、不发起任何平台请求。 */
const ResaleCandidates: React.FC<ResaleCandidatesProps> = ({ libraryImageIDPicker: LibraryImageIDPicker }) => {
  // pool 是候选列表、筛选留痕、变更状态与竞态保护；带图录入由独立录入 Hook 承载。
  const { candidates, screeningResults, loading, saving, error, loadCandidates, changeDecision, removeCandidate, screenCandidate, screenCandidatesBatch, createPurchaseFromCandidate, saveResaleFloor } = useResaleCandidates();
  // notice 保存当前页内提示的文案与色调；null 表示当前没有提示，属于瞬时界面状态，不与候选列表混存。
  const [notice, setNotice] = useState<StatusNoticeState | null>(null);
  // pendingRemovalId 保存等待二次确认的候选主键；null 表示当前没有待确认的删除。
  const [pendingRemovalId, setPendingRemovalId] = useState<number | null>(null);
  // batchRanking 保存最近一次批量筛选的排序结果；null 表示尚未批量筛选，面板因此不渲染。
  const [batchRanking, setBatchRanking] = useState<ResaleScreeningEntry[] | null>(null);
  // showPassed 表示是否在候选列表中展示已放弃候选；默认隐藏，但不影响批量筛选使用完整候选集合。
  const [showPassed, setShowPassed] = useState(false);

  // showNotice 写入一条页内提示并替换上一条；同一时刻只保留最新一条，避免多条提示堆叠遮挡候选列表。
  const showNotice = (message: string, tone: StatusNoticeTone = 'info'): void => {
    setNotice({ message, tone });
  };

  // 首屏只读取本地候选列表；筛选与录入都由用户操作触发。
  useEffect(/* 首屏副作用在页面挂载时加载候选列表，卸载后由 Hook 取消请求。 */ () => {
    void loadCandidates().catch(/* loadError 是首屏候选加载失败原因，Hook 已保存用户可见错误。 */ () => undefined);
  }, [loadCandidates]);

  // refreshAfterEntry 在带图录入成功后刷新候选列表；刷新失败已由列表错误状态呈现，不推翻已成功的录入。
  const refreshAfterEntry = useCallback(async () => {
    await loadCandidates().catch(/* refreshError 是录入后列表刷新失败原因，列表自身错误状态已呈现。 */ () => undefined);
  }, [loadCandidates]);
  // entry 承载带图录入请求状态与取消守卫；成功后触发本地列表刷新。
  const entry = useResaleCandidateEntry(refreshAfterEntry);

  // submitCandidate 提交候选原文与实拍图；重复信号只强提醒不阻断，失败时向面板抛错以保留草稿。
  const submitCandidate = async (text: string, imageIDs: number[]): Promise<void> => {
    try {
      // result 是服务端录入结果；null 表示请求被取消或被在飞守卫忽略。
      const result = await entry.submit(text, imageIDs);
      if (result === null) return;
      if (result.duplicateOf.length > 0) {
        showNotice(`已录入候选 #${result.candidate.id}，疑似与候选 ${result.duplicateOf.map(/* dupId 是疑似重复的既有候选主键。 */ dupId => `#${dupId}`).join('、')} 重复（仅提醒，未阻断录入）`, 'warning');
      } else {
        showNotice(`已录入候选 #${result.candidate.id} 并完成解析`, 'success');
      }
    } catch (/* addError 是候选录入失败原因，需继续抛给面板保留草稿。 */ addError) {
      showNotice(`录入候选失败：${(addError as Error).message}`, 'warning');
      throw addError;
    }
  };

  // handleCandidateEntryInvalid 把录入面板的本地校验提示写入页内提示，保持全页只有一条提示通道。
  const handleCandidateEntryInvalid = (message: string): void => {
    showNotice(message, 'warning');
  };

  // changeCandidateDecision 保存结论并在失败时提示用户。
  const changeCandidateDecision = (id: number, decision: ResaleCandidateDecision): void => {
    void changeDecision(id, decision).catch(/* decisionError 是结论保存失败原因，Hook 已保存用户可见错误。 */ decisionError => {
      showNotice(`保存结论失败：${(decisionError as Error).message}`, 'warning');
    });
  };

  // screenCandidateFor 对候选执行一次本地四层筛选并在失败时提示用户。
  const screenCandidateFor = (id: number): void => {
    void screenCandidate(id).catch(/* screenError 是候选筛选失败原因，Hook 已保存用户可见错误。 */ screenError => {
      showNotice(`筛选候选失败：${(screenError as Error).message}`, 'warning');
    });
  };

  // screenAllCandidates 对当前候选列表执行一次本地批量筛选并展示排序汇总；空列表时直接提示，不发出必然为空的请求。
  const screenAllCandidates = (): void => {
    // ids 是当前候选列表的全部主键；筛选顺序由服务端按日均毛利决定，页面不预排。
    const ids = candidates.map(/* candidate 是当前候选列表中的单条候选。 */ candidate => candidate.id);
    if (ids.length === 0) {
      showNotice('选品池里还没有候选，先录入一条再批量筛选', 'warning');
      return;
    }
    void screenCandidatesBatch(ids)
      .then(/* batchScreened 批量筛选成功；返回 null 表示被在飞守卫忽略，不覆盖已有排序结果。 */ ranked => {
        if (ranked === null) return;
        setBatchRanking(ranked);
        showNotice(`已批量筛选 ${ids.length} 条候选`, 'success');
      })
      .catch(/* batchError 是批量筛选失败原因，Hook 已保存用户可见错误。 */ batchError => {
        showNotice(`批量筛选失败：${(batchError as Error).message}`, 'warning');
      });
  };

  // createPurchaseFor 由候选解析结果预填并创建采购单；买入价与底价全部由服务端冻结，页面不代为指定。
  const createPurchaseFor = (id: number): void => {
    void createPurchaseFromCandidate(id)
      .then(/* purchaseCreated 转采购成功后的提示。 */ () => showNotice(`已由候选 #${id} 创建采购单`, 'success'))
      .catch(/* purchaseError 是转采购失败原因，Hook 已保存用户可见错误。 */ purchaseError => {
        showNotice(`转采购失败：${(purchaseError as Error).message}`, 'warning');
      });
  };

  // saveFloorFor 保存人工录入的回收底价；失败时写入页内提示并继续向卡片抛错，卡片据此保留草稿而不收起表单。
  const saveFloorFor = async (id: number, floorCents: number, source: string): Promise<void> => {
    try {
      await saveResaleFloor(id, floorCents, source);
      showNotice(floorCents > 0 ? `已保存候选 #${id} 的回收底价` : `已清空候选 #${id} 的回收底价`, 'success');
    } catch (/* floorError 是回收底价保存失败原因，Hook 已保存用户可见错误。 */ floorError) {
      showNotice(`保存回收底价失败：${(floorError as Error).message}`, 'warning');
      throw floorError;
    }
  };

  // requestCandidateRemoval 只记录待确认的主键；真正的删除必须等用户在确认框里再次确认。
  const requestCandidateRemoval = (id: number): void => {
    setPendingRemovalId(id);
  };

  // confirmCandidateRemoval 执行用户已确认的删除；删除后无论成败都关闭确认框，避免重复提交。
  const confirmCandidateRemoval = (): void => {
    // targetId 是本次已确认删除的候选主键；确认框关闭后该值不再可用，因此先读出。
    const targetId = pendingRemovalId;
    setPendingRemovalId(null);
    if (targetId === null) return;
    void removeCandidate(targetId).catch(/* removeError 是候选删除失败原因，Hook 已保存用户可见错误。 */ removeError => {
      showNotice(`删除候选失败：${(removeError as Error).message}`, 'warning');
    });
  };

  return (
    <div className="min-w-0 space-y-8 animate-fade-in">
      {error && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{error}</div>}
      <StatusNotice message={notice?.message ?? ''} tone={notice?.tone} onDismiss={/* dismissNotice 用户关闭当前提示。 */ () => setNotice(null)} />
      <PageHeader title="选品池" description="粘贴卖家原文，由 AI 拆成结构化字段，再用四层筛选给出建议买、观察或不买；筛选全程本地计算。">
        <div className="flex items-center gap-3">
          <div className="flex items-center gap-2 text-xs text-slate-500"><ClipboardList className="h-4 w-4 text-sky-500" />原文是唯一事实来源</div>
          <button type="button" disabled={saving} onClick={/* callback 对当前全部候选执行一次本地批量筛选。 */ () => screenAllCandidates()} className={RESALE_CARD_ACTION_CLASS}><ScanSearch className="h-3.5 w-3.5" />一键筛选全部候选</button>
        </div>
      </PageHeader>

      <ResaleCandidateEntryPanel saving={entry.saving || saving} libraryImageIDPicker={LibraryImageIDPicker} onSubmit={submitCandidate} onInvalid={handleCandidateEntryInvalid} />

      {batchRanking && <BatchRankingPanel entries={batchRanking} />}

      <div className="flex items-center gap-2">
        <input id="resale-candidates-show-passed" type="checkbox" checked={showPassed} onChange={/* passedVisibilityChange 只切换本地放弃候选可见性，不发起列表请求。 */ event => setShowPassed(event.target.checked)} />
        <label htmlFor="resale-candidates-show-passed" className="text-xs text-slate-600">显示已放弃候选</label>
      </div>
      <div className="grid gap-4">
        {candidates.filter(/* candidate 是当前候选；未勾选时仅隐藏结论为放弃的条目。 */ candidate => showPassed || candidate.decision !== 'pass').map(/* candidate 是通过归档可见性过滤后待渲染的候选。 */ candidate => (
          <CandidateCard
            key={candidate.id}
            candidate={candidate}
            screening={screeningResults[candidate.id]}
            saving={saving}
            onDecisionChange={changeCandidateDecision}
            onScreen={screenCandidateFor}
            onCreatePurchase={createPurchaseFor}
            onRemove={requestCandidateRemoval}
            onSaveFloor={saveFloorFor}
            onFloorInvalid={/* floorInvalidNotice 把金额格式拦截统一写入页内提示，避免卡片自己渲染第二个 role="status"。 */ floorInvalidMessage => showNotice(floorInvalidMessage, 'warning')}
          />
        ))}
        {!loading && candidates.length === 0 && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500">选品池还是空的，先粘贴一条卖家原文试试。</div>}
      </div>
      <ConfirmDialog
        open={pendingRemovalId !== null}
        title="删除候选"
        message="确定删除这条候选吗？删除后无法恢复。"
        confirmLabel="确认删除候选"
        cancelLabel="取消"
        onConfirm={confirmCandidateRemoval}
        onCancel={/* cancelRemoval 用户放弃删除，候选保持不变。 */ () => setPendingRemovalId(null)}
      />
    </div>
  );
};

export default ResaleCandidates;
