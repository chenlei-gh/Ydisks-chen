import { ClipboardCheck, ImagePlus, Plus, Save, X } from 'lucide-react';
import React, { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import { PageHeader } from '../../../../shared/ui/PageHeader';
import StatusNotice, { type StatusNoticeState, type StatusNoticeTone } from '../../../../shared/ui/StatusNotice';
import {
  formatImageCount,
  formatInspectionResult,
  formatOptionalNote,
  formatUnboxed,
  formatUnixSeconds,
  fromDateTimeLocal,
  toDateTimeLocal,
} from '../format';
import { applyVisionPrefillToDraft, useResaleVisionPrefill } from '../assistHooks';
import type { ResaleVisionPrefill } from '../assistTypes';
import ResaleVisionPrefillPanel from '../components/ResaleVisionPrefillPanel';
import { useResaleInspections } from '../hooks';
import {
  emptyResaleInspectionDraft,
  RESALE_INSPECTION_IMAGE_MAX,
  RESALE_INSPECTION_RESULT_LABELS,
  RESALE_INSPECTION_RESULT_OPTIONS,
  RESALE_NOTE_MAX_CHARS,
  RESALE_SERIAL_NO_MAX_CHARS,
  type ResaleInspection,
  type ResaleInspectionDraft,
  type ResaleInspectionResult,
  type ResaleInspectionsProps,
} from '../types';

/** RESALE_INSPECTION_RESULT_BADGES 保存验货结论到徽标配色的固定映射，让记录列表一眼区分能否继续生成上架草稿。 */
const RESALE_INSPECTION_RESULT_BADGES: Readonly<Record<ResaleInspectionResult, string>> = {
  pass: 'bg-emerald-50 text-emerald-700',
  fail: 'bg-rose-50 text-rose-700',
};

/** RESALE_INSPECTION_IMAGE_HINT 是实拍图张数上限的固定说明文本；单表达式渲染便于页面与测试读取同一口径。 */
const RESALE_INSPECTION_IMAGE_HINT = `第一张为主图，单次最多 ${RESALE_INSPECTION_IMAGE_MAX} 张。`;

/** InspectionCard 展示单条验货记录的结论、拆封事实、配件、序列号、瑕疵与实拍图张数；验货是追加式事实记录，因此没有编辑与删除入口。 */
const InspectionCard: React.FC<{
  /** inspection 是当前展示的验货记录服务端模型。 */
  inspection: ResaleInspection;
}> = ({ inspection }) => {
  // heading 是记录卡片标题，包含主键便于与后台数据逐条核对。
  const heading = `验货记录 #${inspection.id}`;
  // inspectedAtText 是验货时间的展示文本；0 与非法值由格式化函数统一展示为未填写。
  const inspectedAtText = `验货时间：${formatUnixSeconds(inspection.inspectedAt)}`;
  // accessoriesText 是配件清单的展示文本；空白值回落到未记录，避免渲染成空行。
  const accessoriesText = `配件：${formatOptionalNote(inspection.accessories, '未记录配件')}`;
  // flawText 是瑕疵说明的展示文本；空白值表示未发现瑕疵，不能渲染成空白。
  const flawText = `瑕疵：${formatOptionalNote(inspection.flawNote, '未发现瑕疵')}`;

  return (
    <article className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <h3 className="font-black text-slate-900">{heading}</h3>
          <p className="mt-1 text-xs text-slate-500">{inspectedAtText}</p>
        </div>
        <span className={`shrink-0 rounded-full px-2.5 py-1 text-[11px] font-bold ${RESALE_INSPECTION_RESULT_BADGES[inspection.result]}`}>{formatInspectionResult(inspection.result)}</span>
      </div>
      <dl className="mt-4 grid grid-cols-2 gap-2 rounded-2xl bg-slate-50 p-3 text-xs md:grid-cols-3">
        <div><dt className="text-slate-500">拆封状态</dt><dd className="mt-0.5 font-bold text-slate-700">{formatUnboxed(inspection.unboxed)}</dd></div>
        <div><dt className="text-slate-500">序列号</dt><dd className="mt-0.5 font-bold text-slate-700">{formatOptionalNote(inspection.serialNo, '未记录')}</dd></div>
        <div><dt className="text-slate-500">实拍图</dt><dd className="mt-0.5 font-bold text-slate-700">{formatImageCount(inspection.imageIds.length)}</dd></div>
      </dl>
      <p className="mt-3 text-xs leading-5 text-slate-600">{accessoriesText}</p>
      <p className="mt-1 text-xs leading-5 text-slate-600">{flawText}</p>
    </article>
  );
};

/** 验货记录页面；验货结论是上架草稿的唯一门禁依据，记录只能追加，页面不提供修改或删除入口。 */
const ResaleInspections: React.FC<ResaleInspectionsProps> = ({ libraryImageIDPicker: LibraryImageIDPicker }) => {
  // inspectionState 是采购单选择、验货记录列表、追加与竞态保护；首屏只读取本地采购台账。
  const { purchases, purchaseId, inspections, loading, saving, error, loadPurchases, changePurchaseId, addInspection } = useResaleInspections();
  // draft 保存验货编辑器中的草稿；结论为空串表示使用者尚未选择，提交前必须显式选定。
  const [draft, setDraft] = useState<ResaleInspectionDraft>(emptyResaleInspectionDraft);
  // editorOpen 表示验货编辑器是否由使用者明确打开，避免空白草稿被条件渲染误判为关闭。
  const [editorOpen, setEditorOpen] = useState(false);
  // pickerOpen 表示实拍图选择器是否打开；未注入选择器时该状态永远保持关闭。
  const [pickerOpen, setPickerOpen] = useState(false);
  // notice 保存当前页内提示的文案与色调；null 表示当前没有提示，属于瞬时界面状态，不与验货记录混存。
  const [notice, setNotice] = useState<StatusNoticeState | null>(null);
  // vision 管理视觉预填建议的独立请求状态；切换采购单时 Hook 自动清空旧建议。
  const vision = useResaleVisionPrefill(purchaseId);

  // showNotice 写入一条页内提示并替换上一条；同一时刻只保留最新一条，避免多条提示堆叠遮挡记录列表。
  const showNotice = (message: string, tone: StatusNoticeTone = 'info'): void => {
    setNotice({ message, tone });
  };

  // noticeNode 是页内提示节点；编辑器关闭时展示在页面顶部，打开时展示在编辑器浮窗内。
  // 浮窗遮罩是 fixed 且层级很高，页内提示会被完全盖住，因此必须按编辑器开关条件二选一，同一时刻只存在一个 role="status"。
  const noticeNode = <StatusNotice message={notice?.message ?? ''} tone={notice?.tone} onDismiss={/* dismissNotice 用户关闭当前提示。 */ () => setNotice(null)} />;

  // 首屏只读取本地采购台账；验货记录读取由切换采购单触发，不在挂载时发起。
  useEffect(/* 首屏副作用在页面挂载时加载采购台账，卸载后由 Hook 取消请求。 */ () => {
    void loadPurchases().catch(/* loadError 是首屏采购台账加载失败原因，Hook 已保存用户可见错误。 */ () => undefined);
  }, [loadPurchases]);

  // openEditor 打开空白验货编辑器；未选择采购单时不允许凭空写一条验货记录。
  const openEditor = (): void => {
    if (purchaseId === null) {
      showNotice('请先选择要验货的采购单', 'warning');
      return;
    }
    vision.reset();
    setDraft(emptyResaleInspectionDraft());
    setEditorOpen(true);
  };

  // closeEditor 关闭验货浮窗并丢弃尚未提交的表单修改；编辑器内产生的提示随编辑器一起作废，避免关闭后仍在页面顶部显示过期的失败原因。
  const closeEditor = (): void => {
    vision.reset();
    setDraft(emptyResaleInspectionDraft());
    setNotice(null);
    setEditorOpen(false);
    setPickerOpen(false);
  };

  // updateDraftTextField 按字段名更新验货草稿中的单个文本字段。
  const updateDraftTextField = (field: /* field 是待更新的验货草稿文本字段名。 */ 'accessories' | 'serialNo' | 'flawNote', value: /* value 是该字段的最新输入值。 */ string): void => {
    setDraft(/* current 是更新前的验货草稿。 */ current => ({ ...current, [field]: value }));
  };

  // updateDraftResult 记录使用者显式选定的验货结论；空串表示撤销选择，绝不静默写成通过。
  const updateDraftResult = (event: /* event 是结论下拉框的最新选择事件。 */ React.ChangeEvent<HTMLSelectElement>): void => {
    setDraft(/* current 是更新前的验货草稿。 */ current => ({ ...current, result: event.target.value as ResaleInspectionResult | '' }));
  };

  // updateDraftUnboxed 记录到货时是否已拆封。
  const updateDraftUnboxed = (event: /* event 是拆封复选框的最新勾选事件。 */ React.ChangeEvent<HTMLInputElement>): void => {
    setDraft(/* current 是更新前的验货草稿。 */ current => ({ ...current, unboxed: event.target.checked }));
  };

  // updateDraftInspectedAt 把 datetime-local 输入转换为 Unix 秒后写入草稿；0 表示交给服务端按当前时间写入。
  const updateDraftInspectedAt = (event: /* event 是验货时间输入框的最新编辑事件。 */ React.ChangeEvent<HTMLInputElement>): void => {
    setDraft(/* current 是更新前的验货草稿。 */ current => ({ ...current, inspectedAt: fromDateTimeLocal(event.target.value) }));
  };

  // applyPickedImages 写入选中的实拍图主键并关闭选择器；第一张为主图，选择顺序由选择器保证。
  const applyPickedImages = (ids: /* ids 是按使用者点击顺序排列的图片库主键。 */ number[]): void => {
    setDraft(/* current 是更新前的验货草稿。 */ current => ({ ...current, imageIds: ids }));
    setPickerOpen(false);
  };

  // changePurchase 切换被验货的采购单并触发一次受代次保护的验货记录读取；该读取只读本地数据。
  const changePurchase = (event: /* event 是采购单下拉框的最新选择事件。 */ React.ChangeEvent<HTMLSelectElement>): void => {
    vision.reset();
    // nextID 是本次选择的采购单主键；空串表示清空选择。
    const nextID = event.target.value === '' ? null : Number(event.target.value);
    void changePurchaseId(nextID).catch(/* changeError 是切换采购单后的记录读取失败原因，Hook 已保存用户可见错误。 */ () => undefined);
  };

  // requestVisionPrefill 按草稿实拍图请求一次视觉预填建议；失败原因由 Hook 写入面板错误位。
  const requestVisionPrefill = (imageIDs: number[]): void => {
    void vision.request(imageIDs);
  };

  // applyVisionSuggestion 只把非空建议字段回填到本地草稿，绝不改写验货结论，也不自动提交。
  const applyVisionSuggestion = (suggestion: ResaleVisionPrefill): void => {
    setDraft(/* current 是回填前的验货草稿。 */ current => applyVisionPrefillToDraft(current, suggestion));
    showNotice('已回填视觉预填建议，请核对后再手动提交', 'info');
  };

  // saveInspection 校验草稿后追加一条验货记录；全部校验在发起请求前完成，避免产生必然被拒绝的请求。
  const saveInspection = async (): Promise<void> => {
    if (draft.result === '') {
      showNotice('请先选择验货结论', 'warning');
      return;
    }
    if (draft.accessories.length > RESALE_NOTE_MAX_CHARS) {
      showNotice(`配件清单超过 ${RESALE_NOTE_MAX_CHARS} 字符上限，请删减后再提交`, 'warning');
      return;
    }
    if (draft.serialNo.length > RESALE_SERIAL_NO_MAX_CHARS) {
      showNotice(`序列号超过 ${RESALE_SERIAL_NO_MAX_CHARS} 字符上限，请删减后再提交`, 'warning');
      return;
    }
    if (draft.flawNote.length > RESALE_NOTE_MAX_CHARS) {
      showNotice(`瑕疵说明超过 ${RESALE_NOTE_MAX_CHARS} 字符上限，请删减后再提交`, 'warning');
      return;
    }
    if (draft.imageIds.length > RESALE_INSPECTION_IMAGE_MAX) {
      showNotice(`实拍图超过 ${RESALE_INSPECTION_IMAGE_MAX} 张上限，请删减后再提交`, 'warning');
      return;
    }
    try {
      await addInspection(draft);
      closeEditor();
      showNotice('已追加验货记录', 'success');
    } catch (/* saveError 是验货记录追加失败原因，Hook 已保存用户可见错误。 */ saveError) {
      showNotice(`追加验货记录失败：${(saveError as Error).message}`, 'warning');
    }
  };

  return (
    <div className="min-w-0 space-y-8 animate-fade-in">
      {error && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{error}</div>}
      {!editorOpen && noticeNode}
      <PageHeader title="验货记录" description="记录到货实况；只有最新一条结论为通过，采购单才允许生成与发布上架草稿。">
        <div className="flex items-center gap-2 text-xs text-slate-500"><ClipboardCheck className="h-4 w-4 text-sky-500" />验货结论是上架门禁的唯一依据</div>
      </PageHeader>

      <section className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm" aria-labelledby="resale-inspection-purchase-title">
        <h2 id="resale-inspection-purchase-title" className="font-black text-slate-900">选择要验货的采购单</h2>
        <p className="mt-1 text-xs text-slate-500">切换采购单只会读取本地验货记录，不会发起任何平台请求。</p>
        <div className="mt-4 grid gap-4 md:grid-cols-3">
          <div className="space-y-2 md:col-span-2">
            <label htmlFor="resale-inspection-purchase" className="block text-sm font-bold text-gray-800">采购单</label>
            <select id="resale-inspection-purchase" value={purchaseId === null ? '' : String(purchaseId)} onChange={changePurchase} className="ios-input w-full rounded-xl px-4 py-3">
              <option value="">{loading && purchases.length === 0 ? '正在读取采购单…' : '请选择采购单'}</option>
              {purchases.map(/* purchase 是可选采购单列表中的单条记录。 */ purchase => <option key={purchase.id} value={String(purchase.id)}>{purchase.title}</option>)}
            </select>
          </div>
          <div className="flex items-end">
            <button type="button" onClick={openEditor} className="inline-flex w-full items-center justify-center gap-2 rounded-xl bg-slate-950 px-5 py-3 text-sm font-bold text-white hover:bg-slate-800"><Plus className="h-4 w-4" />新增验货记录</button>
          </div>
        </div>
      </section>

      <div className="grid gap-4 md:grid-cols-2">
        {inspections.map(/* inspection 是当前列表中的单条验货记录。 */ inspection => <InspectionCard key={inspection.id} inspection={inspection} />)}
        {!loading && purchaseId === null && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500 md:col-span-2">请先在上方选择要验货的采购单。</div>}
        {!loading && purchaseId !== null && inspections.length === 0 && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500 md:col-span-2">该采购单还没有验货记录。</div>}
      </div>

      {editorOpen && createPortal(
        <div className="modal-overlay" role="presentation">
          <div className="modal-container" style={{ maxWidth: '48rem' }} role="dialog" aria-modal="true" aria-labelledby="resale-inspection-editor-title">
            <div className="modal-header flex items-start justify-between gap-4">
              <div>
                <p className="text-xs font-black uppercase tracking-[0.2em] text-sky-600">Resale inspection editor</p>
                <h2 id="resale-inspection-editor-title" className="mt-1 text-2xl font-black tracking-tight text-gray-950">新增验货记录</h2>
                <p className="mt-1 text-sm font-medium text-gray-500">验货记录只能追加，提交后无法修改或删除。</p>
              </div>
              <button type="button" onClick={closeEditor} className="flex h-10 w-10 flex-shrink-0 items-center justify-center rounded-2xl bg-gray-100 transition-colors hover:bg-gray-200" aria-label="关闭编辑器"><X className="h-5 w-5 text-gray-600" /></button>
            </div>

            <div className="modal-body space-y-5">
              {noticeNode}
              <div className="grid gap-4 md:grid-cols-2">
                <div className="space-y-2">
                  <label htmlFor="resale-inspection-result" className="block text-sm font-bold text-gray-800">验货结论</label>
                  <select id="resale-inspection-result" value={draft.result} onChange={updateDraftResult} className="ios-input w-full rounded-xl px-4 py-3">
                    <option value="">请选择结论</option>
                    {RESALE_INSPECTION_RESULT_OPTIONS.map(/* result 是结论下拉中的单个可选项。 */ result => <option key={result} value={result}>{RESALE_INSPECTION_RESULT_LABELS[result]}</option>)}
                  </select>
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-inspection-inspected-at" className="block text-sm font-bold text-gray-800">验货时间（留空按当前时间）</label>
                  <input id="resale-inspection-inspected-at" type="datetime-local" value={toDateTimeLocal(draft.inspectedAt)} onChange={updateDraftInspectedAt} className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-inspection-serial-no" className="block text-sm font-bold text-gray-800">序列号</label>
                  <input id="resale-inspection-serial-no" value={draft.serialNo} onChange={/* callback 更新序列号输入。 */ event => updateDraftTextField('serialNo', event.target.value)} placeholder="供售后与退货核对" className="ios-input w-full rounded-xl px-4 py-3" />
                </div>
                <div className="flex items-center gap-2 pt-6">
                  <input id="resale-inspection-unboxed" type="checkbox" checked={draft.unboxed} onChange={updateDraftUnboxed} className="h-4 w-4" />
                  <label htmlFor="resale-inspection-unboxed" className="text-sm font-bold text-gray-800">到货时已拆封</label>
                </div>
                <div className="space-y-2 md:col-span-2">
                  <label htmlFor="resale-inspection-accessories" className="block text-sm font-bold text-gray-800">配件清单</label>
                  <textarea id="resale-inspection-accessories" value={draft.accessories} onChange={/* callback 更新配件清单输入。 */ event => updateDraftTextField('accessories', event.target.value)} placeholder="例如：原装充电器、包装盒、说明书" className="ios-input min-h-24 w-full resize-y rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2 md:col-span-2">
                  <label htmlFor="resale-inspection-flaw-note" className="block text-sm font-bold text-gray-800">瑕疵说明</label>
                  <textarea id="resale-inspection-flaw-note" value={draft.flawNote} onChange={/* callback 更新瑕疵说明输入。 */ event => updateDraftTextField('flawNote', event.target.value)} placeholder="未发现瑕疵可留空" className="ios-input min-h-24 w-full resize-y rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2 md:col-span-2">
                  <p className="text-sm font-bold text-gray-800">验货实拍图</p>
                  <p className="text-xs text-slate-500">{formatImageCount(draft.imageIds.length)}</p>
                  <p className="text-xs text-slate-500">{RESALE_INSPECTION_IMAGE_HINT}</p>
                  {LibraryImageIDPicker && (
                    <button type="button" onClick={/* callback 打开实拍图选择器。 */ () => setPickerOpen(true)} className="inline-flex items-center gap-1.5 rounded-lg bg-slate-100 px-3 py-2 text-xs font-bold text-slate-700"><ImagePlus className="h-3.5 w-3.5" />选择实拍图</button>
                  )}
                  <ResaleVisionPrefillPanel imageIDs={draft.imageIds} prefill={vision.prefill} loading={vision.loading} error={vision.error} onRequest={requestVisionPrefill} onApply={applyVisionSuggestion} />
                </div>
              </div>
            </div>

            <div className="modal-footer flex items-center justify-end gap-3">
              <button type="button" onClick={closeEditor} className="rounded-xl bg-gray-100 px-5 py-2.5 text-sm font-bold text-gray-700 transition-colors hover:bg-gray-200">取消</button>
              <button type="button" disabled={saving} onClick={/* callback 提交验货草稿。 */ () => void saveInspection()} className="inline-flex items-center gap-2 rounded-xl bg-sky-600 px-5 py-2.5 text-sm font-bold text-white transition-colors hover:bg-sky-700 disabled:opacity-50"><Save className="h-4 w-4" />提交验货记录</button>
            </div>
          </div>
        </div>,
        document.body,
      )}

      {LibraryImageIDPicker && <LibraryImageIDPicker open={pickerOpen} maxSelect={RESALE_INSPECTION_IMAGE_MAX} initialSelected={draft.imageIds} title="选择验货实拍图" onClose={/* callback 关闭实拍图选择器而不改动已选图片。 */ () => setPickerOpen(false)} onSelect={applyPickedImages} />}
    </div>
  );
};

export default ResaleInspections;
