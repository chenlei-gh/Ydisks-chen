import { ImagePlus, MapPin, Save, Sparkles, Store, X } from 'lucide-react';
import React, { useState } from 'react';
import { createPortal } from 'react-dom';
import type { LibraryImageIDPickerComponent } from '../../../../shared/ui/imageSource';
import type { ResaleLocationPickerComponent, ResaleLocationValue } from '../../../../shared/ui/resaleLocation';
import StatusNotice, { type StatusNoticeState, type StatusNoticeTone } from '../../../../shared/ui/StatusNotice';
import { draftToEditDraft, formatDraftLocation, formatImageCount } from '../format';
import {
  emptyResaleDraftDraft,
  RESALE_DRAFT_DESCRIPTION_MAX_CHARS,
  RESALE_DRAFT_ID_MAX_CHARS,
  RESALE_DRAFT_TITLE_MAX_CHARS,
  RESALE_INSPECTION_IMAGE_MAX,
  RESALE_POSTAGE_MODE_LABELS,
  RESALE_POSTAGE_MODE_OPTIONS,
  type ResaleAccountOption,
  type ResaleDraft,
  type ResaleDraftCategory,
  type ResaleDraftDraft,
  type ResaleDraftPostageMode,
} from '../types';
import {
  parseDraftMoneyCents,
  RESALE_DRAFT_DEGRADED_PREFIX,
  RESALE_DRAFT_FIELD_INPUT_CLASS,
  RESALE_DRAFT_FIELD_LABEL_CLASS,
  RESALE_DRAFT_SECONDARY_ACTION_CLASS,
} from './resaleDraftRepriceFormat';

/** RESALE_DRAFT_IMAGE_HINT 是上架实拍图来源、主图顺序与张数上限的固定说明。 */
const RESALE_DRAFT_IMAGE_HINT = `第一张为主图，单次最多 ${RESALE_INSPECTION_IMAGE_MAX} 张；只接受自己图片库里的实拍图。`;

/** RESALE_DRAFT_QUANTITY_HINT 说明转卖是单件生意，库存固定为一且不提供编辑入口。 */
const RESALE_DRAFT_QUANTITY_HINT = '转卖是单件生意，库存固定为 1，不支持修改。';

/** ResaleDraftEditorModalProps 描述草稿编辑器所需的编辑目标、非敏感选项、异步动作与页内提示通道。 */
export interface ResaleDraftEditorModalProps {
  /** editingDraft 是正在编辑的已落库草稿；null 表示为当前采购单生成新草稿。 */
  editingDraft: ResaleDraft | null;
  /** purchaseId 是生成新草稿所归属的采购单主键；编辑既有草稿时仍保留当前页面选择以复核提交前提。 */
  purchaseId: number | null;
  /** selectableAccounts 是已启用且持有凭证的非敏感账号摘要，编辑器不会接触凭证内容。 */
  selectableAccounts: ResaleAccountOption[];
  /** saving 表示草稿创建或保存是否在飞，用于禁用重复提交。 */
  saving: boolean;
  /** recommending 表示类目推荐平台请求是否在飞，用于保证一次点击最多一次请求。 */
  recommending: boolean;
  /** notice 是父页面持有的当前提示；编辑器打开时提示必须渲染在遮罩内部。 */
  notice: StatusNoticeState | null;
  /** onNotice 用最新校验或请求结论替换父页面提示，message 为用户可见文案，tone 为展示色调。 */
  onNotice: (/* message 是最新用户可见提示。 */ message: string, /* tone 是提示色调，缺省为普通信息。 */ tone?: StatusNoticeTone) => void;
  /** onDismissNotice 清除当前提示，不改变已输入的草稿。 */
  onDismissNotice: () => void;
  /** libraryImageIDPicker 是应用壳可选注入的实拍图多选器；未注入时不显示选图入口。 */
  libraryImageIDPicker?: LibraryImageIDPickerComponent;
  /** resaleLocationPicker 是应用壳可选注入的发货地选择器；未注入时不显示发货地入口。 */
  resaleLocationPicker?: ResaleLocationPickerComponent;
  /** createDraft 为指定采购单生成草稿并刷新列表，只有全部本地校验通过后才允许调用。 */
  createDraft: (/* purchaseId 是新草稿归属的采购单主键。 */ purchaseId: number, /* draft 是待提交的完整草稿。 */ draft: ResaleDraftDraft) => Promise<void>;
  /** updateDraft 覆盖指定可编辑草稿并刷新列表，失败时编辑器保留输入供修正。 */
  updateDraft: (/* id 是待覆盖的草稿主键。 */ id: number, /* draft 是待提交的完整草稿。 */ draft: ResaleDraftDraft) => Promise<void>;
  /** recommendCategory 在使用者明确点击时请求一次平台类目推荐，返回 null 表示没有可用结论。 */
  recommendCategory: (/* cookieId 是执行推荐的上架账号标识。 */ cookieId: string, /* keyword 是用户输入的类目关键词。 */ keyword: string) => Promise<ResaleDraftCategory | null>;
  /** onClose 关闭编辑器并卸载本地表单，丢弃尚未提交的修改与编辑器内提示。 */
  onClose: () => void;
}

/** ResaleDraftEditorModal 承载新建与编辑草稿的完整表单；组件仅在编辑器打开时挂载，关闭即丢弃本地草稿。 */
const ResaleDraftEditorModal: React.FC<ResaleDraftEditorModalProps> = ({
  editingDraft,
  purchaseId,
  selectableAccounts,
  saving,
  recommending,
  notice,
  onNotice,
  onDismissNotice,
  libraryImageIDPicker: LibraryImageIDPicker,
  resaleLocationPicker: ResaleLocationPicker,
  createDraft,
  updateDraft,
  recommendCategory,
  onClose,
}) => {
  // draft 保存编辑器中的可提交草稿；新建时使用空白值，编辑时从服务端事实转换一次，关闭后随组件卸载。
  const [draft, setDraft] = useState<ResaleDraftDraft>(/* draftInitializer 按编辑目标建立表单初值，避免保留上一次弹窗输入。 */ () => editingDraft === null ? emptyResaleDraftDraft() : draftToEditDraft(editingDraft));
  // imagePickerOpen 表示实拍图选择器是否打开；未注入选择器时该状态永远保持关闭。
  const [imagePickerOpen, setImagePickerOpen] = useState(false);
  // locationPickerOpen 表示发货地选择器是否打开；未注入选择器时该状态永远保持关闭。
  const [locationPickerOpen, setLocationPickerOpen] = useState(false);
  // recommendKeyword 保存类目推荐关键词；输入本身不发起任何平台请求。
  const [recommendKeyword, setRecommendKeyword] = useState('');
  // recommendHint 保存最近一次类目推荐的结论提示；推荐失败或缺频道类目时必须显式告知使用者。
  const [recommendHint, setRecommendHint] = useState('');
  // editingDegradedReason 是当前编辑草稿的写稿降级原因；新建草稿与 AI 正常写稿时为空串。
  const editingDegradedReason = editingDraft?.writeDegradedReason ?? '';

  // updateDraftTextField 按字段名更新草稿中的单个文本字段。
  const updateDraftTextField = (/* field 是待更新的草稿文本字段名。 */ field: 'title' | 'description' | 'price' | 'originalPrice' | 'postage' | 'catId' | 'catName' | 'channelCatId' | 'tbCatId', /* value 是该字段的最新输入值。 */ value: string): void => {
    setDraft(/* current 是更新前的草稿。 */ current => ({ ...current, [field]: value }));
  };

  // updateDraftAccount 记录执行上架的账号；编辑器只接收账号摘要，拿不到任何凭证。
  const updateDraftAccount = (/* event 是上架账号下拉框的最新选择事件。 */ event: React.ChangeEvent<HTMLSelectElement>): void => {
    setDraft(/* current 是更新前的草稿。 */ current => ({ ...current, listedCookieId: event.target.value }));
  };

  // updateDraftPostageMode 切换邮费模式并同步邮费金额；包邮固定为零，切回固定邮费时清掉包邮默认值避免误提交。
  const updateDraftPostageMode = (/* event 是邮费模式下拉框的最新选择事件。 */ event: React.ChangeEvent<HTMLSelectElement>): void => {
    // nextMode 是本次选定的邮费模式。
    const nextMode = event.target.value as ResaleDraftPostageMode;
    setDraft(/* current 是更新前的草稿。 */ current => ({
      ...current,
      postageMode: nextMode,
      postage: nextMode === 'free' ? '0.00' : current.postage === '0.00' ? '' : current.postage,
    }));
  };

  // applyPickedImages 写入选中的实拍图主键并关闭选择器；第一张为主图，选择顺序由选择器保证。
  const applyPickedImages = (/* ids 是按使用者点击顺序排列的图片库主键。 */ ids: number[]): void => {
    setDraft(/* current 是更新前的草稿。 */ current => ({ ...current, imageIds: ids }));
    setImagePickerOpen(false);
  };

  // applyPickedLocation 写入使用者在高德弹窗中确认的发货地并关闭选择器；八字段全部来自定位结果，编辑器不做拼装。
  const applyPickedLocation = (/* location 是选择器回传的完整发货地。 */ location: ResaleLocationValue): void => {
    setDraft(/* current 是更新前的草稿。 */ current => ({ ...current, location: { ...location } }));
    setLocationPickerOpen(false);
  };

  // runRecommend 在使用者明确点击时发起一次类目推荐；返回 null 时不得写入任何类目值，只能提示使用者手填。
  const runRecommend = async (): Promise<void> => {
    if (draft.listedCookieId.trim() === '') {
      onNotice('请先选择上架账号', 'warning');
      return;
    }
    if (recommendKeyword.trim() === '') {
      onNotice('请填写类目关键词', 'warning');
      return;
    }
    try {
      // category 保存平台给出的发布类目；null 表示平台没有给出可信类目。
      const category = await recommendCategory(draft.listedCookieId, recommendKeyword);
      if (category === null) {
        setRecommendHint('未获取到可用类目，类目三项保持不变，请手动填写后再提交。');
        return;
      }
      setDraft(/* current 是更新前的草稿。 */ current => ({
        ...current,
        catId: category.catId,
        catName: category.catName,
        channelCatId: category.channelCatId,
        tbCatId: category.tbCatId,
      }));
      setRecommendHint(category.channelCatId.trim() === ''
        ? '平台未给出频道类目主键，请手动补全后再提交。'
        : '已按平台推荐写入类目，提交前请核对。');
    } catch (/* recommendError 是类目推荐失败原因，需要保留当前表单供重试。 */ recommendError) {
      onNotice(`获取类目推荐失败：${(recommendError as Error).message}`, 'warning');
    }
  };

  // saveDraft 校验草稿后生成或覆盖一条上架草稿；全部校验在发起请求前完成，避免产生必然被拒绝的请求。
  const saveDraft = async (): Promise<void> => {
    if (editingDraft === null && purchaseId === null) {
      onNotice('请先选择要生成草稿的采购单', 'warning');
      return;
    }
    if (draft.listedCookieId.trim() === '') {
      onNotice('请选择上架账号', 'warning');
      return;
    }
    if (editingDraft !== null && draft.title.trim() === '') {
      onNotice('请填写商品标题', 'warning');
      return;
    }
    if (draft.title.length > RESALE_DRAFT_TITLE_MAX_CHARS) {
      onNotice(`商品标题超过 ${RESALE_DRAFT_TITLE_MAX_CHARS} 字符上限，请删减后再提交`, 'warning');
      return;
    }
    if (draft.description.length > RESALE_DRAFT_DESCRIPTION_MAX_CHARS) {
      onNotice(`商品描述超过 ${RESALE_DRAFT_DESCRIPTION_MAX_CHARS} 字符上限，请删减后再提交`, 'warning');
      return;
    }
    // priceCents 是解析后的售价，单位为分；null 表示格式非法。
    const priceCents = parseDraftMoneyCents(draft.price);
    if (priceCents === null) {
      onNotice('售价格式错误，请填写如 199.00 的金额', 'warning');
      return;
    }
    if (priceCents <= 0) {
      onNotice('售价必须大于零', 'warning');
      return;
    }
    // originalPriceCents 是解析后的原价，单位为分；留空表示不展示原价。
    const originalPriceCents = parseDraftMoneyCents(draft.originalPrice);
    if (originalPriceCents === null) {
      onNotice('原价格式错误，请填写如 299.00 的金额或留空', 'warning');
      return;
    }
    if (originalPriceCents < 0) {
      onNotice('原价不能为负数', 'warning');
      return;
    }
    // postageCents 是解析后的邮费金额，单位为分；包邮模式不读输入，固定按 0 处理。
    const postageCents = draft.postageMode === 'free' ? 0 : parseDraftMoneyCents(draft.postage);
    if (postageCents === null) {
      onNotice('邮费格式错误，请填写如 12.00 的金额', 'warning');
      return;
    }
    if (draft.postageMode === 'fixed' && postageCents <= 0) {
      onNotice('固定邮费时邮费金额必须大于零', 'warning');
      return;
    }
    if (draft.catId.trim() === '' || draft.catName.trim() === '' || draft.channelCatId.trim() === '') {
      onNotice('类目三项（类目主键、类目名称、频道类目主键）必须齐全', 'warning');
      return;
    }
    if ([draft.listedCookieId, draft.catId, draft.catName, draft.channelCatId, draft.tbCatId].some(/* id 是参与长度校验的单个标识文本。 */ id => id.length > RESALE_DRAFT_ID_MAX_CHARS)) {
      onNotice(`账号与类目标识超过 ${RESALE_DRAFT_ID_MAX_CHARS} 字符上限，请删减后再提交`, 'warning');
      return;
    }
    if (draft.imageIds.length > RESALE_INSPECTION_IMAGE_MAX) {
      onNotice(`实拍图超过 ${RESALE_INSPECTION_IMAGE_MAX} 张上限，请删减后再提交`, 'warning');
      return;
    }
    // payload 是本次提交给服务端的草稿；包邮时邮费金额归一为 0.00，避免包邮模式带着旧金额被拒。
    const payload: ResaleDraftDraft = { ...draft, postage: draft.postageMode === 'free' ? '0.00' : draft.postage };
    try {
      if (editingDraft === null) {
        await createDraft(purchaseId as number, payload);
      } else {
        await updateDraft(editingDraft.id, payload);
      }
      onClose();
    } catch (/* saveError 是草稿生成或保存失败原因，需要保留编辑器内容供修正。 */ saveError) {
      onNotice(`${editingDraft === null ? '生成上架草稿失败' : '保存上架草稿失败'}：${(saveError as Error).message}`, 'warning');
    }
  };

  return (
    <>
      {createPortal(
        <div className="modal-overlay" role="presentation">
          <div className="modal-container" style={{ maxWidth: '64rem' }} role="dialog" aria-modal="true" aria-labelledby="resale-draft-editor-title">
            <div className="modal-header flex items-start justify-between gap-4">
              <div>
                <p className="text-xs font-black uppercase tracking-[0.2em] text-sky-600">Resale draft editor</p>
                <h2 id="resale-draft-editor-title" className="mt-1 text-2xl font-black tracking-tight text-gray-950">{editingDraft === null ? '生成上架草稿' : '编辑上架草稿'}</h2>
                <p className="mt-1 text-sm font-medium text-gray-500">{editingDraft === null ? '标题与描述可留空，由写稿端口按采购与验货事实填充。' : '编辑草稿不会重新写稿，标题与描述必须显式提供。'}</p>
              </div>
              <button type="button" onClick={onClose} className="flex h-10 w-10 flex-shrink-0 items-center justify-center rounded-2xl bg-gray-100 transition-colors hover:bg-gray-200" aria-label="关闭编辑器"><X className="h-5 w-5 text-gray-600" /></button>
            </div>

            <div className="modal-body space-y-5">
              <StatusNotice message={notice?.message ?? ''} tone={notice?.tone} onDismiss={onDismissNotice} />
              {editingDegradedReason !== '' && <p className="text-xs text-amber-700">{`${RESALE_DRAFT_DEGRADED_PREFIX}${editingDegradedReason}`}</p>}
              <div className="grid gap-4 md:grid-cols-2">
                <div className="space-y-2">
                  <label htmlFor="resale-draft-account" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>上架账号</label>
                  <select id="resale-draft-account" value={draft.listedCookieId} onChange={updateDraftAccount} className={RESALE_DRAFT_FIELD_INPUT_CLASS}>
                    <option value="">请选择上架账号</option>
                    {selectableAccounts.map(/* account 是可选上架账号列表中的单个账号摘要。 */ account => <option key={account.id} value={account.id}>{account.nickname || account.username}</option>)}
                  </select>
                </div>
                <div className="space-y-2">
                  <p className={RESALE_DRAFT_FIELD_LABEL_CLASS}>库存</p>
                  <p className="text-xs leading-5 text-slate-500">{RESALE_DRAFT_QUANTITY_HINT}</p>
                </div>
                <div className="space-y-2 md:col-span-2">
                  <label htmlFor="resale-draft-title" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>商品标题</label>
                  <input id="resale-draft-title" value={draft.title} onChange={/* titleChange 更新商品标题。 */ event => updateDraftTextField('title', event.target.value)} placeholder="留空则由写稿端口按采购与验货事实生成" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                </div>
                <div className="space-y-2 md:col-span-2">
                  <label htmlFor="resale-draft-description" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>商品描述</label>
                  <textarea id="resale-draft-description" value={draft.description} onChange={/* descriptionChange 更新商品描述。 */ event => updateDraftTextField('description', event.target.value)} placeholder="留空则由写稿端口摘录成色、配件与瑕疵原文" className="ios-input min-h-24 w-full resize-y rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-price" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>售价（元）</label>
                  <input id="resale-draft-price" value={draft.price} onChange={/* priceChange 更新售价。 */ event => updateDraftTextField('price', event.target.value)} placeholder="例如：199.00" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-original-price" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>原价（元，留空不展示）</label>
                  <input id="resale-draft-original-price" value={draft.originalPrice} onChange={/* originalPriceChange 更新原价。 */ event => updateDraftTextField('originalPrice', event.target.value)} placeholder="留空表示不展示原价" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-postage-mode" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>邮费模式</label>
                  <select id="resale-draft-postage-mode" value={draft.postageMode} onChange={updateDraftPostageMode} className={RESALE_DRAFT_FIELD_INPUT_CLASS}>
                    {RESALE_POSTAGE_MODE_OPTIONS.map(/* mode 是邮费模式下拉中的单个可选项。 */ mode => <option key={mode} value={mode}>{RESALE_POSTAGE_MODE_LABELS[mode]}</option>)}
                  </select>
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-postage" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>邮费金额（元）</label>
                  <input id="resale-draft-postage" value={draft.postage} disabled={draft.postageMode === 'free'} onChange={/* postageChange 更新邮费金额。 */ event => updateDraftTextField('postage', event.target.value)} placeholder={draft.postageMode === 'free' ? '包邮时固定为 0.00' : '例如：12.00'} className="ios-input w-full rounded-xl px-4 py-3 disabled:bg-slate-100" />
                </div>
                <div className="space-y-2 md:col-span-2">
                  <p className={RESALE_DRAFT_FIELD_LABEL_CLASS}>发货地</p>
                  <p className="text-xs text-slate-500">{formatDraftLocation(draft.location)}</p>
                  {ResaleLocationPicker && (
                    <button type="button" onClick={/* openLocationPicker 打开发货地选择器。 */ () => setLocationPickerOpen(true)} className={RESALE_DRAFT_SECONDARY_ACTION_CLASS}><MapPin className="h-3.5 w-3.5" />选择发货地</button>
                  )}
                </div>
                <div className="space-y-2 md:col-span-2">
                  <p className={RESALE_DRAFT_FIELD_LABEL_CLASS}>类目</p>
                  <div className="flex flex-wrap items-end gap-3">
                    <div className="min-w-48 flex-1 space-y-2">
                      <label htmlFor="resale-draft-recommend-keyword" className="block text-xs font-bold text-gray-700">类目关键词</label>
                      <input id="resale-draft-recommend-keyword" value={recommendKeyword} onChange={/* keywordChange 更新类目关键词，输入本身不发起平台请求。 */ event => setRecommendKeyword(event.target.value)} placeholder="例如：iPad Pro 11" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                    </div>
                    <button type="button" disabled={recommending} onClick={/* startRecommend 发起一次类目推荐平台请求。 */ () => void runRecommend()} className="inline-flex items-center gap-2 rounded-xl bg-slate-950 px-4 py-3 text-xs font-bold text-white disabled:opacity-50"><Sparkles className="h-3.5 w-3.5" />{recommending ? '正在获取类目…' : '获取类目推荐'}</button>
                  </div>
                  <p className="text-xs text-slate-500">类目推荐是一次真实平台请求，只在你点击时发起一次；频道类目主键平台可能给不出，此时必须手动补全。</p>
                  {recommendHint && <p className="text-xs text-amber-700">{recommendHint}</p>}
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-cat-id" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>类目主键</label>
                  <input id="resale-draft-cat-id" value={draft.catId} onChange={/* catIDChange 更新类目主键。 */ event => updateDraftTextField('catId', event.target.value)} placeholder="平台类目主键" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-cat-name" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>类目名称</label>
                  <input id="resale-draft-cat-name" value={draft.catName} onChange={/* catNameChange 更新类目名称。 */ event => updateDraftTextField('catName', event.target.value)} placeholder="例如：平板电脑" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-channel-cat-id" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>频道类目主键</label>
                  <input id="resale-draft-channel-cat-id" value={draft.channelCatId} onChange={/* channelCatIDChange 更新频道类目主键。 */ event => updateDraftTextField('channelCatId', event.target.value)} placeholder="平台推荐可能给不出，必须手动补全" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-tb-cat-id" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>淘宝类目主键（可选）</label>
                  <input id="resale-draft-tb-cat-id" value={draft.tbCatId} onChange={/* tbCatIDChange 更新淘宝类目主键。 */ event => updateDraftTextField('tbCatId', event.target.value)} placeholder="可留空" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                </div>
                <div className="space-y-2 md:col-span-2">
                  <p className={RESALE_DRAFT_FIELD_LABEL_CLASS}>上架实拍图</p>
                  <p className="text-xs text-slate-500">{formatImageCount(draft.imageIds.length)}</p>
                  <p className="text-xs text-slate-500">{RESALE_DRAFT_IMAGE_HINT}</p>
                  {LibraryImageIDPicker && (
                    <button type="button" onClick={/* openImagePicker 打开实拍图选择器。 */ () => setImagePickerOpen(true)} className={RESALE_DRAFT_SECONDARY_ACTION_CLASS}><ImagePlus className="h-3.5 w-3.5" />选择实拍图</button>
                  )}
                </div>
              </div>

              <aside className="rounded-2xl border border-sky-100 bg-sky-50/60 p-4 text-xs leading-5 text-slate-600">
                <p className="flex items-center gap-2 font-bold text-sky-900"><Store className="h-4 w-4" />发布门禁</p>
                <p className="mt-2">发布前必须同时具备类目三项、发货地与至少一张实拍图；缺一即被拒绝，不会交给平台兜底成错误类目。</p>
                <p className="mt-2">发布内容全部来自已落库的草稿，发布时不能临时改价；结果不确定的草稿永久禁止自动重放。</p>
              </aside>
            </div>

            <div className="modal-footer flex items-center justify-end gap-3">
              <button type="button" onClick={onClose} className="rounded-xl bg-gray-100 px-5 py-2.5 text-sm font-bold text-gray-700 transition-colors hover:bg-gray-200">取消</button>
              <button type="button" disabled={saving} onClick={/* startSave 提交上架草稿。 */ () => void saveDraft()} className="inline-flex items-center gap-2 rounded-xl bg-sky-600 px-5 py-2.5 text-sm font-bold text-white transition-colors hover:bg-sky-700 disabled:opacity-50"><Save className="h-4 w-4" />{editingDraft === null ? '生成上架草稿' : '保存上架草稿'}</button>
            </div>
          </div>
        </div>,
        document.body,
      )}
      {LibraryImageIDPicker && <LibraryImageIDPicker open={imagePickerOpen} maxSelect={RESALE_INSPECTION_IMAGE_MAX} initialSelected={draft.imageIds} title="选择上架实拍图" onClose={/* closeImagePicker 关闭实拍图选择器而不改动已选图片。 */ () => setImagePickerOpen(false)} onSelect={applyPickedImages} />}
      {ResaleLocationPicker && <ResaleLocationPicker open={locationPickerOpen} onClose={/* closeLocationPicker 关闭发货地选择器而不改动已选发货地。 */ () => setLocationPickerOpen(false)} onConfirm={applyPickedLocation} />}
    </>
  );
};

export default ResaleDraftEditorModal;
