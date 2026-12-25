import { ClipboardList, Filter, ScanSearch, Trash2 } from 'lucide-react';
import React, { useEffect, useState } from 'react';
import ConfirmDialog from '../../../../shared/ui/ConfirmDialog';
import { PageHeader } from '../../../../shared/ui/PageHeader';
import StatusNotice, { type StatusNoticeState, type StatusNoticeTone } from '../../../../shared/ui/StatusNotice';
import {
  formatAskPrice,
  formatConfidence,
  formatParsedFreeShipping,
  formatPressureDays,
  formatProfitPerDay,
  formatScreeningLayerLabel,
  formatScreeningValue,
  formatSignedYuan,
  formatYuan,
} from '../format';
import { useResaleCandidates } from '../hooks';
import {
  RESALE_DECISION_LABELS,
  RESALE_DECISION_OPTIONS,
  RESALE_RAW_TEXT_MAX_CHARS,
  type ResaleCandidate,
  type ResaleCandidateDecision,
  type ResaleScreeningResult,
} from '../types';

/** RESALE_DECISION_BADGES 保存筛选结论到徽标配色的固定映射，让候选列表一眼区分建议买与不买。 */
const RESALE_DECISION_BADGES: Readonly<Record<ResaleCandidateDecision, string>> = {
  buy: 'bg-emerald-50 text-emerald-700',
  watch: 'bg-amber-50 text-amber-700',
  pass: 'bg-rose-50 text-rose-700',
  '': 'bg-slate-100 text-slate-500',
};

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
}> = ({ candidate, screening, saving, onDecisionChange, onScreen, onCreatePurchase, onRemove }) => {
  // confidenceLabels 是解析字段置信标记的可读标签；尚未解析时为空列表。
  const confidenceLabels = formatConfidence(candidate.parsed.confidence);

  return (
    <article className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <h3 className="truncate font-black text-slate-900">{candidate.parsed.brand || '未识别品牌'} {candidate.parsed.model || '未识别型号'}</h3>
          <p className="mt-1 text-xs text-slate-500">{candidate.parsed.category || '未识别类目'} · {candidate.parsed.condition || '未识别成色'}</p>
        </div>
        <span className={`shrink-0 rounded-full px-2.5 py-1 text-[11px] font-bold ${RESALE_DECISION_BADGES[candidate.decision]}`}>{RESALE_DECISION_LABELS[candidate.decision]}</span>
      </div>
      <dl className="mt-4 grid grid-cols-2 gap-2 rounded-2xl bg-slate-50 p-3 text-xs md:grid-cols-3">
        <div><dt className="text-slate-500">卖家要价</dt><dd className="mt-0.5 font-black text-slate-900">{formatAskPrice(candidate.parsed.askPrice)}</dd></div>
        <div><dt className="text-slate-500">卖家运费</dt><dd className="mt-0.5 font-bold text-slate-700">{formatYuan(candidate.parsed.askShipping)}</dd></div>
        <div><dt className="text-slate-500">包邮</dt><dd className="mt-0.5 font-bold text-slate-700">{formatParsedFreeShipping(candidate.parsed.freeShipping)}</dd></div>
      </dl>
      {candidate.parsed.accessories && <p className="mt-3 text-xs text-slate-600">配件：{candidate.parsed.accessories}</p>}
      {confidenceLabels.length > 0 && <p className="mt-2 text-xs text-slate-500">解析置信：{confidenceLabels.join('、')}</p>}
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
        <button type="button" disabled={saving} onClick={/* callback 触发一次本地四层筛选。 */ () => onScreen(candidate.id)} className="inline-flex items-center gap-1.5 rounded-lg bg-slate-100 px-3 py-2 text-xs font-bold text-slate-700 disabled:opacity-50"><ScanSearch className="h-3.5 w-3.5" />四层筛选</button>
        <button type="button" disabled={saving} onClick={/* callback 由该候选预填并创建采购单。 */ () => onCreatePurchase(candidate.id)} className="inline-flex items-center gap-1.5 rounded-lg bg-slate-100 px-3 py-2 text-xs font-bold text-slate-700 disabled:opacity-50">转采购</button>
        <button type="button" disabled={saving} onClick={/* callback 请求删除当前候选，由父组件二次确认。 */ () => onRemove(candidate.id)} className="inline-flex items-center gap-1.5 rounded-lg bg-red-50 px-3 py-2 text-xs font-bold text-red-600 disabled:opacity-50"><Trash2 className="h-3.5 w-3.5" />删除</button>
      </div>
      {screening && <ScreeningPanel screening={screening} />}
    </article>
  );
};

/** 选品池页面；候选原文是唯一事实来源，AI 只做结构化解析，筛选全程本地计算、不发起任何平台请求。 */
const ResaleCandidates: React.FC = () => {
  // pool 是候选列表、筛选留痕、变更状态与竞态保护。
  const { candidates, screeningResults, loading, saving, error, loadCandidates, addCandidate, changeDecision, removeCandidate, screenCandidate, createPurchaseFromCandidate } = useResaleCandidates();
  // rawText 保存用户粘贴的整段原文；只在用户明确提交时发给服务端解析。
  const [rawText, setRawText] = useState('');
  // notice 保存当前页内提示的文案与色调；null 表示当前没有提示，属于瞬时界面状态，不与候选列表混存。
  const [notice, setNotice] = useState<StatusNoticeState | null>(null);
  // pendingRemovalId 保存等待二次确认的候选主键；null 表示当前没有待确认的删除。
  const [pendingRemovalId, setPendingRemovalId] = useState<number | null>(null);

  // showNotice 写入一条页内提示并替换上一条；同一时刻只保留最新一条，避免多条提示堆叠遮挡候选列表。
  const showNotice = (message: string, tone: StatusNoticeTone = 'info'): void => {
    setNotice({ message, tone });
  };

  // 首屏只读取本地候选列表；筛选与录入都由用户操作触发。
  useEffect(/* 首屏副作用在页面挂载时加载候选列表，卸载后由 Hook 取消请求。 */ () => {
    void loadCandidates().catch(/* loadError 是首屏候选加载失败原因，Hook 已保存用户可见错误。 */ () => undefined);
  }, [loadCandidates]);

  // submitCandidate 校验原文后录入候选；解析降级仍属于成功录入，降级原因在候选 notes 里。
  const submitCandidate = async (): Promise<void> => {
    // trimmed 是去除首尾空白后的原文；服务端按同样口径校验。
    const trimmed = rawText.trim();
    if (!trimmed) {
      showNotice('请粘贴卖家的标题、描述或聊天记录', 'warning');
      return;
    }
    if (trimmed.length > RESALE_RAW_TEXT_MAX_CHARS) {
      showNotice(`原文超过 ${RESALE_RAW_TEXT_MAX_CHARS} 字符上限，请删减后再提交`, 'warning');
      return;
    }
    try {
      await addCandidate(trimmed);
      setRawText('');
      showNotice('已录入候选并完成解析', 'success');
    } catch (/* addError 是候选录入失败原因，Hook 已保存用户可见错误。 */ addError) {
      showNotice(`录入候选失败：${(addError as Error).message}`, 'warning');
    }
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

  // createPurchaseFor 由候选解析结果预填并创建采购单；买入价与底价全部由服务端冻结，页面不代为指定。
  const createPurchaseFor = (id: number): void => {
    void createPurchaseFromCandidate(id)
      .then(/* purchaseCreated 转采购成功后的提示。 */ () => showNotice(`已由候选 #${id} 创建采购单`, 'success'))
      .catch(/* purchaseError 是转采购失败原因，Hook 已保存用户可见错误。 */ purchaseError => {
        showNotice(`转采购失败：${(purchaseError as Error).message}`, 'warning');
      });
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
        <div className="flex items-center gap-2 text-xs text-slate-500"><ClipboardList className="h-4 w-4 text-sky-500" />原文是唯一事实来源</div>
      </PageHeader>

      <section className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm" aria-labelledby="resale-candidate-input-title">
        <h2 id="resale-candidate-input-title" className="font-black text-slate-900">录入候选</h2>
        <p className="mt-1 text-xs text-slate-500">把看到的整段东西直接贴进来：卖家的标题、描述、聊天记录、截图里的文字，一坨也行。AI 只负责拆成结构，不判断真伪、不判断真实成色。</p>
        <div className="mt-4 space-y-2">
          <label htmlFor="resale-candidate-raw-text" className="block text-sm font-bold text-gray-800">卖家原文</label>
          <textarea id="resale-candidate-raw-text" value={rawText} onChange={/* callback 记录原文输入，输入本身不发起请求。 */ event => setRawText(event.target.value)} placeholder="例如：iPad Pro 11 256G 深空灰 几乎全新 原装充电器 1200 包邮" className="ios-input min-h-32 w-full resize-y rounded-xl px-4 py-3" />
        </div>
        <div className="mt-5 flex items-center justify-between gap-3">
          <p className="text-xs text-slate-500">{rawText.trim().length} / {RESALE_RAW_TEXT_MAX_CHARS} 字符</p>
          <button type="button" disabled={saving} onClick={/* callback 提交原文并由服务端解析。 */ () => void submitCandidate()} className="inline-flex items-center gap-2 rounded-xl bg-slate-950 px-5 py-2.5 text-sm font-bold text-white transition-colors hover:bg-slate-800 disabled:opacity-50">录入并解析</button>
        </div>
      </section>

      <div className="grid gap-4">
        {candidates.map(/* candidate 是当前候选列表中的单条候选。 */ candidate => (
          <CandidateCard
            key={candidate.id}
            candidate={candidate}
            screening={screeningResults[candidate.id]}
            saving={saving}
            onDecisionChange={changeCandidateDecision}
            onScreen={screenCandidateFor}
            onCreatePurchase={createPurchaseFor}
            onRemove={requestCandidateRemoval}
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
