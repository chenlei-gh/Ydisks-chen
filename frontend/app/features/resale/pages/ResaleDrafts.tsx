import { AlertTriangle, ClipboardCheck, Edit3, ImagePlus, MapPin, PackageCheck, PackageX, Plus, Save, Send, ShieldAlert, Sparkles, Store, Trash2, TrendingDown, X } from 'lucide-react';
import React, { useCallback, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import ConfirmDialog from '../../../../shared/ui/ConfirmDialog';
import { PageHeader } from '../../../../shared/ui/PageHeader';
import type { ResaleLocationValue } from '../../../../shared/ui/resaleLocation';
import StatusNotice, { type StatusNoticeState, type StatusNoticeTone } from '../../../../shared/ui/StatusNotice';
import {
  draftToEditDraft,
  formatDraftLocation,
  formatDraftOriginalPrice,
  formatDraftPostage,
  formatDraftStatus,
  formatImageCount,
  formatInspectionResult,
  formatRepricePlatformContact,
  formatRepriceStatus,
  formatUnixSeconds,
  formatYuan,
} from '../format';
import { useResaleDrafts } from '../hooks';
import {
  emptyResaleDraftDraft,
  RESALE_DRAFT_DESCRIPTION_MAX_CHARS,
  RESALE_DRAFT_ID_MAX_CHARS,
  RESALE_DRAFT_TITLE_MAX_CHARS,
  RESALE_INSPECTION_IMAGE_MAX,
  RESALE_POSTAGE_MODE_LABELS,
  RESALE_POSTAGE_MODE_OPTIONS,
  RESALE_REPRICE_EVENTS_DEFAULT_LIMIT,
  RESALE_REPRICE_SHARED_QUOTA_NOTE,
  RESALE_REPRICE_SOURCE_LISTED_ITEM,
  type ResaleDraft,
  type ResaleDraftDraft,
  type ResaleDraftPostageMode,
  type ResaleDraftStatus,
  type ResaleDraftsProps,
} from '../types';

/** RESALE_DRAFT_STATUS_BADGES 保存草稿状态到徽标配色的固定映射，让列表一眼区分可编辑、已上架、已下架与不可自动重放。 */
const RESALE_DRAFT_STATUS_BADGES: Readonly<Record<ResaleDraftStatus, string>> = {
  draft: 'bg-amber-50 text-amber-700',
  published: 'bg-emerald-50 text-emerald-700',
  delisted: 'bg-slate-100 text-slate-600',
  uncertain: 'bg-rose-50 text-rose-700',
};

/** RESALE_DRAFT_IMAGE_HINT 是上架实拍图张数上限的固定说明文本；单表达式渲染便于页面与测试读取同一口径。 */
const RESALE_DRAFT_IMAGE_HINT = `第一张为主图，单次最多 ${RESALE_INSPECTION_IMAGE_MAX} 张；只接受自己图片库里的实拍图。`;

/** RESALE_DRAFT_QUANTITY_HINT 说明库存为什么固定为一；转卖是单件生意，页面不提供库存输入。 */
const RESALE_DRAFT_QUANTITY_HINT = '转卖是单件生意，库存固定为 1，不支持修改。';

/** RESALE_DRAFT_PUBLISH_CONFIRM 是发布前的确认文案；发布会把草稿永久锁定，因此必须由使用者显式确认。 */
const RESALE_DRAFT_PUBLISH_CONFIRM = '确定发布这条上架草稿吗？发布后草稿锁定，不能再编辑或删除。';

/** RESALE_DRAFT_DELETE_CONFIRM 是删除前的确认文案；删除不可恢复。 */
const RESALE_DRAFT_DELETE_CONFIRM = '确定删除这条上架草稿吗？删除后无法恢复。';

/**
 * RESALE_DRAFT_DELIST_CONFIRM 是下架前的确认文案。
 * 下架会真实改变平台在售状态并让对应采购单转为已放弃（不再计入压货提醒与 AI 议价底价），
 * 因此必须由使用者显式二次确认；文案必须同时说明这两项后果，否则使用者无法判断是否要点下去。
 */
const RESALE_DRAFT_DELIST_CONFIRM = '确定下架这件已上架商品吗？下架会向平台发起一次真实请求，草稿随即锁定，对应采购单转为已放弃且不再计入压货提醒。';

/**
 * RESALE_DRAFT_DEGRADED_PREFIX 是写稿降级提示的固定前缀。
 * 降级草稿的标题与描述来自确定性模板而不是 AI 写稿，发布前必须由人工逐字审核，因此提示不能省略。
 */
const RESALE_DRAFT_DEGRADED_PREFIX = '文案非 AI 生成，需人工审核后才能发布：';

/**
 * RESALE_DRAFT_SECONDARY_ACTION_CLASS 是已上架草稿卡片上「下架」与「改价」共用的次级按钮样式。
 * 提取为模块级常量是因为两个按钮的类名完全相同；写成两遍会让页面分片多出一份重复字符串。
 */
const RESALE_DRAFT_SECONDARY_ACTION_CLASS = 'inline-flex items-center gap-1.5 rounded-lg bg-slate-100 px-3 py-2 text-xs font-bold text-slate-700 disabled:opacity-50';

/**
 * RESALE_DRAFT_FIELD_LABEL_CLASS 是草稿编辑器里所有字段标签的统一样式。
 * 十六处标签类名逐字相同：页面分片有硬字节预算，同一个字符串写十六遍会白白吃掉约五百字节。
 */
const RESALE_DRAFT_FIELD_LABEL_CLASS = 'block text-sm font-bold text-gray-800';

/**
 * RESALE_DRAFT_FIELD_INPUT_CLASS 是草稿编辑器里所有单行输入与下拉的统一样式。
 * 十二处逐字相同，与标签常量同理；带额外修饰（禁用态、文本域高度）的变体各自保留独立字面量，避免拼接产生可读性代价。
 */
const RESALE_DRAFT_FIELD_INPUT_CLASS = 'ios-input w-full rounded-xl px-4 py-3';

/**
 * RESALE_DRAFT_CARD_CLASS 是本页三块顶层容器（采购单选择区、草稿卡片、改价审计区）的统一外观。
 * 三处逐字相同；卡片与区块共用一套边框与阴影，使用者在列表里扫读时不会把它们误当成不同层级的内容。
 */
const RESALE_DRAFT_CARD_CLASS = 'rounded-3xl border border-slate-200 bg-white p-5 shadow-sm';

/**
 * RESALE_REPRICE_DIRECTION_HINT 说明改价方向约束的来源。
 * 方向校验只在平台阶段成立：服务端必须先读到平台当前售价才能判断是否降价，页面拿不到平台当前价，
 * 因此页面只能提示，绝不能用草稿上的发布价在本地硬拦截，否则会把合法降价挡在确认框之前。
 */
const RESALE_REPRICE_DIRECTION_HINT = '目标价必须低于平台当前售价，本批只做降价；页面读不到平台当前价，最终是否成立由服务端核对。';

/**
 * RESALE_REPRICE_PRICE_LABEL 是改价目标价输入框的标签文本。
 * 刻意不与草稿编辑器的「售价（元）」同名：同一页面按标签定位输入框时，同名会让两个输入框无法区分，
 * 使用者与测试都会把「改发布价」与「改线上价」搞混。
 */
const RESALE_REPRICE_PRICE_LABEL = '目标价（元）';

/**
 * RESALE_REPRICE_CONFIRM 是改价前的二次确认文案。
 * 改价会真实改变线上在售价格且无法由系统回滚，因此必须由使用者显式确认；
 * 文案必须同时说明「一次调用恰好一次平台请求」与「结果不确定时禁止自动重放」，否则使用者无法判断是否要点下去。
 */
const RESALE_REPRICE_CONFIRM = '确定把这件已上架商品改价到目标价吗？本次会向平台发起恰好一次真实改价请求；结果不确定时不会自动重放，必须人工核对。';

/**
 * describeRepriceFailure 把一次改价失败翻译成使用者可执行的中文提示。
 * 状态码语义来自服务端错误映射：400 表示请求本身非法，429 表示频率受限可稍后再试，
 * 409 表示被闸门拦下或结果不确定需人工核对，其余（含平台明确拒绝落到的 502）一律按最保守的人工核对处理。
 * 无论哪种情况本次尝试都已写入一行审计，因此提示必须引导使用者去看审计而不是再点一次。
 */
const describeRepriceFailure = (error: /* error 是本次改价抛出的原始错误，可能是契约错误也可能是网络错误。 */ unknown): string => {
  // statusCandidate 是错误对象上可能存在的 HTTP 状态码字段；共享 HTTP 客户端的契约错误把它暴露为只读数字。
  const statusCandidate = (error as { /* status 是共享 HTTP 客户端契约错误暴露的只读状态码；非契约错误（如网络中断）可能完全没有该字段。 */ status?: unknown } | null)?.status;
  // status 是服务端返回的 HTTP 状态码；缺字段或非数字（例如网络中断、超时、取消）一律按 0 落最保守分支。
  const status = typeof statusCandidate === 'number' ? statusCandidate : 0;
  // message 是服务端统一错误 envelope 给出的用户可见文案，不含凭证与平台原始错误文本。
  const message = error instanceof Error ? error.message : '未知错误';
  if (status === 400) return `改价请求被拒绝：${message}。本次尝试已写入改价审计。`;
  if (status === 429) return `改价频率受限：${message}。请等待后再试，本次尝试已写入改价审计。`;
  if (status === 409) return `改价被拦下或结果不确定：${message}。禁止自动重放，请先查看改价审计并人工核对。`;
  return `改价失败：${message}。本次尝试已写入改价审计，禁止自动重放，请人工核对平台当前售价。`;
};

/**
 * parseDraftMoneyCents 把元字符串解析为分，解析失败返回 null。
 * 口径与服务端金额解析逐条对齐：允许 ¥/￥ 前缀与正负号、整数部分必须非空且全为数字、小数最多两位。
 * 服务端对整数部分为空的输入（如「.5」）与三位小数一律报错，页面必须提前拦住而不是发出必然被拒的请求。
 */
const parseDraftMoneyCents = (raw: string): number | null => {
  // trimmed 是去除首尾空白后的金额文本；空串表示该字段留空，按 0 分处理。
  const trimmed = raw.trim();
  if (trimmed === '') return 0;
  // withoutSymbol 是剥掉货币符号后的金额文本；平台金额允许带 ¥ 或 ￥。
  const withoutSymbol = trimmed.replace(/^[¥￥]/u, '');
  // negative 表示本次金额是否为负数；负号只在最前面出现一次。
  const negative = withoutSymbol.startsWith('-');
  // unsigned 是剥掉符号后的金额文本；正号与负号都只剥一个字符，其余字符交给后续格式校验。
  const unsigned = negative || withoutSymbol.startsWith('+') ? withoutSymbol.slice(1) : withoutSymbol;
  // parts 是按小数点切分后的整数部分与小数部分；超过一段说明出现了多个小数点。
  const parts = unsigned.split('.');
  if (parts.length > 2) return null;
  // yuanText 是整数部分文本；必须全为数字且非空，与服务端严格解析口径一致。
  const yuanText = parts[0].trim();
  if (!/^\d+$/u.test(yuanText)) return null;
  // fracText 是小数部分文本；缺省为空串，随后补齐到两位。
  const fracText = parts.length === 2 ? parts[1].trim() : '';
  if (fracText.length > 2) return null;
  if (!/^\d*$/u.test(fracText)) return null;
  // cents 是解析出的金额，单位为分；小数部分不足两位时按补零处理。
  const cents = Number.parseInt(yuanText, 10) * 100 + Number.parseInt(fracText.padEnd(2, '0'), 10);
  return negative ? -cents : cents;
};

/**
 * missingPublishRequirements 返回发布前还缺的门禁项；空数组表示本地已具备全部发布前置条件。
 * 服务端在发布时会再校验一次，这里只是把必然被拒的请求拦在用户点击之后、平台请求之前。
 */
const missingPublishRequirements = (draft: ResaleDraft): string[] => {
  // missing 保存当前草稿缺失的发布门禁项名称，按服务端校验顺序排列。
  const missing: string[] = [];
  if (draft.catId.trim() === '' || draft.catName.trim() === '' || draft.channelCatId.trim() === '') missing.push('类目三项');
  if (draft.location === null) missing.push('发货地');
  if (draft.imageIds.length === 0) missing.push('实拍图');
  return missing;
};

/**
 * 上架草稿页面；草稿生成、编辑与发布都以「最新验货结论必须为通过」为前置门禁，发布后草稿锁定。
 * 已上架草稿额外提供受控改价：改价不改草稿（发布时已锁定），只改平台售价并追加一行审计。
 */
const ResaleDrafts: React.FC<ResaleDraftsProps> = ({
  libraryImageIDPicker: LibraryImageIDPicker,
  resaleLocationPicker: ResaleLocationPicker,
  focusPurchaseId,
  onRepriceTargetHandled,
}) => {
  // draftState 是草稿列表、可选数据、门禁读数、变更、发布、类目推荐与改价状态；类目推荐与改价都是真实平台请求，只能由点击触发。
  const {
    drafts, purchases, accounts, latestInspection, latestInspectionPurchaseId,
    loading, loadingOptions, saving, recommending, error,
    loadDrafts, loadOptions, checkGate, createDraft, updateDraft, removeDraft, publishDraft, delistDraft, recommendCategory,
    repriceEvents, repriceLoading, repricing, repriceError, loadRepriceEvents, repriceDraft,
  } = useResaleDrafts();
  // draft 保存上架草稿编辑器中的草稿；新建时标题与描述可留空由写稿端口填充，编辑时标题必须非空。
  const [draft, setDraft] = useState<ResaleDraftDraft>(emptyResaleDraftDraft);
  // editingID 保存正在编辑的草稿主键；null 表示正在为选定采购单生成新草稿。
  const [editingID, setEditingID] = useState<number | null>(null);
  // editorOpen 表示编辑器是否由使用者明确打开，避免空白草稿被条件渲染误判为关闭。
  const [editorOpen, setEditorOpen] = useState(false);
  // purchaseId 保存使用者选定的采购单主键；null 表示尚未选择，不能生成草稿。
  const [purchaseId, setPurchaseId] = useState<number | null>(null);
  // imagePickerOpen 表示实拍图选择器是否打开；未注入选择器时该状态永远保持关闭。
  const [imagePickerOpen, setImagePickerOpen] = useState(false);
  // locationPickerOpen 表示发货地选择器是否打开；未注入选择器时该状态永远保持关闭。
  const [locationPickerOpen, setLocationPickerOpen] = useState(false);
  // recommendKeyword 保存类目推荐关键词；输入本身不发起任何平台请求。
  const [recommendKeyword, setRecommendKeyword] = useState('');
  // recommendHint 保存最近一次类目推荐的结论提示；推荐失败或缺频道类目时必须显式告知使用者。
  const [recommendHint, setRecommendHint] = useState('');
  // gateReading 表示当前选定采购单的门禁读数是否仍在等待；读数落地前不得展示「尚无可用通过结论」这类结论性文案。
  const [gateReading, setGateReading] = useState(false);
  // gateTokenRef 记录最新一次门禁读取的本地序号；只有最后一次选择的读数落地后才能清除读取中状态。
  const gateTokenRef = useRef(0);
  // notice 保存当前页内提示的文案与色调；null 表示当前没有提示，属于瞬时界面状态，不与草稿列表混存。
  const [notice, setNotice] = useState<StatusNoticeState | null>(null);
  // pendingPublishId 保存等待二次确认发布的草稿主键；null 表示当前没有待确认的发布。
  const [pendingPublishId, setPendingPublishId] = useState<number | null>(null);
  // pendingRemovalId 保存等待二次确认删除的草稿主键；null 表示当前没有待确认的删除。
  const [pendingRemovalId, setPendingRemovalId] = useState<number | null>(null);
  // pendingDelistId 保存等待二次确认下架的草稿主键；null 表示当前没有待确认的下架。
  const [pendingDelistId, setPendingDelistId] = useState<number | null>(null);
  // editingDegradedReason 保存正在编辑的草稿的写稿降级原因；空串表示该草稿文案由 AI 正常生成，无需人工审核提示。
  const [editingDegradedReason, setEditingDegradedReason] = useState('');
  // repriceTargetId 保存当前打开改价面板的草稿主键；null 表示没有任何改价面板。
  const [repriceTargetId, setRepriceTargetId] = useState<number | null>(null);
  // repricePrice 保存使用者输入的目标价文本；空串表示尚未填写。
  const [repricePrice, setRepricePrice] = useState('');
  // pendingRepriceId 保存等待二次确认改价的草稿主键；null 表示当前没有待确认的改价。
  const [pendingRepriceId, setPendingRepriceId] = useState<number | null>(null);
  // repriceAuditOpen 表示使用者是否要求展示改价审计列表；默认关闭，因为审计只有在查看或改价尝试后才有意义。
  const [repriceAuditOpen, setRepriceAuditOpen] = useState(false);
  // focusHandledRef 记录已处理过的跳转采购单主键；同一个跳转目标只处理一次，否则每次列表刷新都会重新定位。
  const focusHandledRef = useRef<number | null>(null);

  // showNotice 写入一条页内提示并替换上一条；同一时刻只保留最新一条，避免多条提示堆叠遮挡草稿列表。
  const showNotice = useCallback(/* showNoticeCallback 写入页内提示并覆盖上一条提示，引用稳定以便被跳转定位 effect 列为依赖。 */ (message: string, tone: StatusNoticeTone = 'info'): void => {
    setNotice({ message, tone });
  }, []);

  // selectableAccounts 是已启用且持有凭证的账号；没有凭证的账号无法执行平台发布，不进入可选列表。
  const selectableAccounts = accounts.filter(/* account 是账号选项列表中的单个账号摘要。 */ account => account.enabled && account.hasCookie);
  // gateMatchesSelection 表示当前门禁读数是否属于使用者最新选定的采购单；旧采购单的读数不得套到新选择上。
  const gateMatchesSelection = purchaseId !== null && latestInspectionPurchaseId === purchaseId;
  // noticeNode 是页内提示节点；编辑器关闭时展示在页面顶部，打开时展示在编辑器浮窗内，避免提示被遮罩盖住。
  const noticeNode = <StatusNotice message={notice?.message ?? ''} tone={notice?.tone} onDismiss={/* dismissNotice 用户关闭当前提示。 */ () => setNotice(null)} />;
  // gateReadingText 是门禁读数的用户可见文本；读数仍在等待时只能展示等待文案，读数为 null 时必须展示「尚无可用通过结论」，绝不渲染成已通过。
  const gateReadingText = purchaseId === null
    ? '请先选择采购单，系统会读取该采购单的最新验货结论。'
    : gateReading || !gateMatchesSelection
      ? '正在读取最新验货结论…'
      : latestInspection === null
        ? '尚无可用通过结论：没有验货记录或采购单不存在，不能生成上架草稿。'
        : latestInspection.result === 'pass'
          ? `最新验货结论：${formatInspectionResult(latestInspection.result)}，可以生成上架草稿。`
          : `最新验货结论：${formatInspectionResult(latestInspection.result)}，不能生成上架草稿。`;

  // 首屏并行读取草稿列表与可选数据；两个读取互不依赖，页面只负责触发并吞掉已由 Hook 展示的错误。
  useEffect(/* 首屏副作用在页面挂载时并行加载草稿列表与可选数据，卸载后由 Hook 取消请求。 */ () => {
    void loadDrafts().catch(/* draftsError 是首屏草稿列表加载失败原因，Hook 已保存用户可见错误。 */ () => undefined);
    void loadOptions().catch(/* optionsError 是首屏可选数据加载失败原因，Hook 已保存用户可见错误。 */ () => undefined);
  }, [loadDrafts, loadOptions]);

  // changePurchase 记录新选定的采购单并读取一次该采购单的最新验货结论；门禁读数只读本地数据。
  const changePurchase = (event: /* event 是采购单下拉框的最新选择事件。 */ React.ChangeEvent<HTMLSelectElement>): void => {
    // nextID 是本次选择的采购单主键；空串表示清空选择。
    const nextID = event.target.value === '' ? null : Number(event.target.value);
    // token 是本次选择的本地序号；早于本次选择的读数落地后不得改动当前选择的读取中状态。
    const token = ++gateTokenRef.current;
    setPurchaseId(nextID);
    setGateReading(nextID !== null);
    if (nextID === null) return;
    void checkGate(nextID)
      .catch(/* gateError 是门禁读数失败原因，Hook 已保存用户可见错误。 */ () => undefined)
      .finally(/* settleCallback 在本次门禁读数落地后清除读取中状态；旧选择的读数不得影响当前选择。 */ () => {
        if (gateTokenRef.current === token) setGateReading(false);
      });
  };

  // openCreateEditor 打开空白草稿编辑器；未选择采购单时不允许凭空生成草稿。
  const openCreateEditor = (): void => {
    if (purchaseId === null) {
      showNotice('请先选择要生成草稿的采购单', 'warning');
      return;
    }
    setEditingID(null);
    setDraft(emptyResaleDraftDraft());
    setRecommendKeyword('');
    setRecommendHint('');
    setEditingDegradedReason('');
    setEditorOpen(true);
  };

  // openEditEditor 打开可编辑草稿的副本；标题与描述必须带服务端原值，编辑端口没有写稿兜底。
  const openEditEditor = (item: /* item 是使用者点击编辑的那条草稿。 */ ResaleDraft): void => {
    setEditingID(item.id);
    setDraft(draftToEditDraft(item));
    setRecommendKeyword('');
    setRecommendHint('');
    setEditingDegradedReason(item.writeDegradedReason);
    setEditorOpen(true);
  };

  // closeEditor 关闭编辑器并丢弃尚未提交的表单修改；编辑器内产生的提示随编辑器一起作废，避免关闭后仍在页面顶部显示过期的失败原因。
  const closeEditor = (): void => {
    setEditingID(null);
    setDraft(emptyResaleDraftDraft());
    setRecommendKeyword('');
    setRecommendHint('');
    setEditingDegradedReason('');
    setNotice(null);
    setEditorOpen(false);
    setImagePickerOpen(false);
    setLocationPickerOpen(false);
  };

  // updateDraftTextField 按字段名更新草稿中的单个文本字段。
  const updateDraftTextField = (field: /* field 是待更新的草稿文本字段名。 */ 'title' | 'description' | 'price' | 'originalPrice' | 'postage' | 'catId' | 'catName' | 'channelCatId' | 'tbCatId', value: /* value 是该字段的最新输入值。 */ string): void => {
    setDraft(/* current 是更新前的草稿。 */ current => ({ ...current, [field]: value }));
  };

  // updateDraftAccount 记录执行上架的账号；页面只拿到账号摘要，拿不到任何凭证。
  const updateDraftAccount = (event: /* event 是上架账号下拉框的最新选择事件。 */ React.ChangeEvent<HTMLSelectElement>): void => {
    setDraft(/* current 是更新前的草稿。 */ current => ({ ...current, listedCookieId: event.target.value }));
  };

  // updateDraftPostageMode 切换邮费模式并同步邮费金额；包邮时金额必须是 0.00，切到固定邮费时清掉包邮默认值避免误提交。
  const updateDraftPostageMode = (event: /* event 是邮费模式下拉框的最新选择事件。 */ React.ChangeEvent<HTMLSelectElement>): void => {
    // nextMode 是本次选定的邮费模式。
    const nextMode = event.target.value as ResaleDraftPostageMode;
    setDraft(/* current 是更新前的草稿。 */ current => ({
      ...current,
      postageMode: nextMode,
      postage: nextMode === 'free' ? '0.00' : current.postage === '0.00' ? '' : current.postage,
    }));
  };

  // applyPickedImages 写入选中的实拍图主键并关闭选择器；第一张为主图，选择顺序由选择器保证。
  const applyPickedImages = (ids: /* ids 是按使用者点击顺序排列的图片库主键。 */ number[]): void => {
    setDraft(/* current 是更新前的草稿。 */ current => ({ ...current, imageIds: ids }));
    setImagePickerOpen(false);
  };

  // applyPickedLocation 写入使用者在高德弹窗中确认的发货地并关闭选择器；八字段全部来自定位结果，页面不做拼装。
  const applyPickedLocation = (location: /* location 是选择器回传的完整发货地。 */ ResaleLocationValue): void => {
    setDraft(/* current 是更新前的草稿。 */ current => ({ ...current, location: { ...location } }));
    setLocationPickerOpen(false);
  };

  // runRecommend 在使用者明确点击时发起一次类目推荐；返回 null 时不得写入任何类目值，只能提示使用者手填。
  const runRecommend = async (): Promise<void> => {
    if (draft.listedCookieId.trim() === '') {
      showNotice('请先选择上架账号', 'warning');
      return;
    }
    if (recommendKeyword.trim() === '') {
      showNotice('请填写类目关键词', 'warning');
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
    } catch (/* recommendError 是类目推荐失败原因，Hook 已保存用户可见错误。 */ recommendError) {
      showNotice(`获取类目推荐失败：${(recommendError as Error).message}`, 'warning');
    }
  };

  // saveDraft 校验草稿后生成或覆盖一条上架草稿；全部校验在发起请求前完成，避免产生必然被拒绝的请求。
  const saveDraft = async (): Promise<void> => {
    if (editingID === null && purchaseId === null) {
      showNotice('请先选择要生成草稿的采购单', 'warning');
      return;
    }
    if (draft.listedCookieId.trim() === '') {
      showNotice('请选择上架账号', 'warning');
      return;
    }
    if (editingID !== null && draft.title.trim() === '') {
      showNotice('请填写商品标题', 'warning');
      return;
    }
    if (draft.title.length > RESALE_DRAFT_TITLE_MAX_CHARS) {
      showNotice(`商品标题超过 ${RESALE_DRAFT_TITLE_MAX_CHARS} 字符上限，请删减后再提交`, 'warning');
      return;
    }
    if (draft.description.length > RESALE_DRAFT_DESCRIPTION_MAX_CHARS) {
      showNotice(`商品描述超过 ${RESALE_DRAFT_DESCRIPTION_MAX_CHARS} 字符上限，请删减后再提交`, 'warning');
      return;
    }
    // priceCents 是解析后的售价，单位为分；null 表示格式非法。
    const priceCents = parseDraftMoneyCents(draft.price);
    if (priceCents === null) {
      showNotice('售价格式错误，请填写如 199.00 的金额', 'warning');
      return;
    }
    if (priceCents <= 0) {
      showNotice('售价必须大于零', 'warning');
      return;
    }
    // originalPriceCents 是解析后的原价，单位为分；留空表示不展示原价。
    const originalPriceCents = parseDraftMoneyCents(draft.originalPrice);
    if (originalPriceCents === null) {
      showNotice('原价格式错误，请填写如 299.00 的金额或留空', 'warning');
      return;
    }
    if (originalPriceCents < 0) {
      showNotice('原价不能为负数', 'warning');
      return;
    }
    // postageCents 是解析后的邮费金额，单位为分；包邮模式不读输入，固定按 0 处理。
    const postageCents = draft.postageMode === 'free' ? 0 : parseDraftMoneyCents(draft.postage);
    if (postageCents === null) {
      showNotice('邮费格式错误，请填写如 12.00 的金额', 'warning');
      return;
    }
    if (draft.postageMode === 'fixed' && postageCents <= 0) {
      showNotice('固定邮费时邮费金额必须大于零', 'warning');
      return;
    }
    if (draft.catId.trim() === '' || draft.catName.trim() === '' || draft.channelCatId.trim() === '') {
      showNotice('类目三项（类目主键、类目名称、频道类目主键）必须齐全', 'warning');
      return;
    }
    if ([draft.listedCookieId, draft.catId, draft.catName, draft.channelCatId, draft.tbCatId].some(/* id 是参与长度校验的单个标识文本。 */ id => id.length > RESALE_DRAFT_ID_MAX_CHARS)) {
      showNotice(`账号与类目标识超过 ${RESALE_DRAFT_ID_MAX_CHARS} 字符上限，请删减后再提交`, 'warning');
      return;
    }
    if (draft.imageIds.length > RESALE_INSPECTION_IMAGE_MAX) {
      showNotice(`实拍图超过 ${RESALE_INSPECTION_IMAGE_MAX} 张上限，请删减后再提交`, 'warning');
      return;
    }
    // payload 是本次提交给服务端的草稿；包邮时邮费金额归一为 0.00，避免包邮模式带着旧金额被拒。
    const payload: ResaleDraftDraft = { ...draft, postage: draft.postageMode === 'free' ? '0.00' : draft.postage };
    try {
      if (editingID === null) {
        await createDraft(purchaseId as number, payload);
      } else {
        await updateDraft(editingID, payload);
      }
      closeEditor();
    } catch (/* saveError 是草稿生成或保存失败原因，Hook 已保存用户可见错误。 */ saveError) {
      showNotice(`${editingID === null ? '生成上架草稿失败' : '保存上架草稿失败'}：${(saveError as Error).message}`, 'warning');
    }
  };

  // requestDraftPublish 校验发布门禁并记录待确认的主键；真正的发布必须等用户在确认框里再次确认。
  const requestDraftPublish = (item: /* item 是使用者点击发布的那条草稿。 */ ResaleDraft): void => {
    // missing 是当前草稿缺失的发布门禁项；缺项时不得打开确认框，也不得发出必然被平台或服务端拒绝的请求。
    const missing = missingPublishRequirements(item);
    if (missing.length > 0) {
      showNotice(`发布前还缺：${missing.join('、')}`, 'warning');
      return;
    }
    setPendingPublishId(item.id);
  };

  // confirmDraftPublish 执行用户已确认的发布；发布后无论成败都关闭确认框，避免重复提交。
  const confirmDraftPublish = async (): Promise<void> => {
    // targetId 是本次已确认发布的草稿主键；确认框关闭后该值不再可用，因此先读出。
    const targetId = pendingPublishId;
    setPendingPublishId(null);
    if (targetId === null) return;
    try {
      await publishDraft(targetId);
      showNotice('已发布上架草稿', 'success');
    } catch (/* publishError 是发布失败原因，Hook 已保存用户可见错误。 */ publishError) {
      showNotice(`发布上架草稿失败：${(publishError as Error).message}`, 'warning');
    }
  };

  // requestDraftRemoval 只记录待确认的主键；真正的删除必须等用户在确认框里再次确认。
  const requestDraftRemoval = (item: /* item 是使用者点击删除的那条草稿。 */ ResaleDraft): void => {
    setPendingRemovalId(item.id);
  };

  // confirmDraftRemoval 执行用户已确认的删除；删除后无论成败都关闭确认框，避免重复提交。
  const confirmDraftRemoval = async (): Promise<void> => {
    // targetId 是本次已确认删除的草稿主键；确认框关闭后该值不再可用，因此先读出。
    const targetId = pendingRemovalId;
    setPendingRemovalId(null);
    if (targetId === null) return;
    try {
      await removeDraft(targetId);
      showNotice('已删除上架草稿', 'success');
    } catch (/* removeError 是删除失败原因，Hook 已保存用户可见错误。 */ removeError) {
      showNotice(`删除上架草稿失败：${(removeError as Error).message}`, 'warning');
    }
  };

  // requestDraftDelist 校验下架前置事实并记录待确认的主键；真正的下架必须等用户在确认框里再次确认。
  // 缺少平台商品标识时本地就必然被拒（适配器拒绝空商品标识且不发出任何平台请求），因此直接拦在确认框之前。
  const requestDraftDelist = (item: /* item 是使用者点击下架的那条草稿。 */ ResaleDraft): void => {
    if (item.status !== 'published') {
      showNotice('只有已上架的草稿才能下架', 'warning');
      return;
    }
    if (item.publishedItemId.trim() === '') {
      showNotice('平台未返回商品标识，无法下架；请人工到平台核对该商品是否在售', 'warning');
      return;
    }
    setPendingDelistId(item.id);
  };

  // confirmDraftDelist 执行用户已确认的下架；下架后无论成败都关闭确认框，避免重复提交。
  // 下架恰好对应一次平台请求，因此这里不重试、不重放；失败原因由页内提示交给使用者判断。
  // 下架成功后必须关闭同一草稿的改价面板：商品已不在售，改价面板失去意义，
  // 留着会让使用者对着已下架商品再发一次真实改价请求。
  const confirmDraftDelist = async (): Promise<void> => {
    // targetId 是本次已确认下架的草稿主键；确认框关闭后该值不再可用，因此先读出。
    const targetId = pendingDelistId;
    setPendingDelistId(null);
    if (targetId === null) return;
    try {
      await delistDraft(targetId);
      // 同一草稿的改价面板必须一起关闭：商品已不在售，面板留着会让使用者对着已下架商品再发一次真实改价请求。
      // 只在面板确实属于这件草稿时关闭，避免误关使用者在下架等待期间打开的另一条草稿面板。
      // 下架失败时不动面板，保留输入便于使用者查看原因。
      if (repriceTargetId === targetId) {
        closeRepricePanel();
      }
      // 同一草稿的待确认改价也必须清掉：确认框若还开着，确认后会对已下架商品发起真实改价。
      setPendingRepriceId(/* previousPendingId 是清空前的待确认改价主键；null 表示当前没有待确认改价。 */ previousPendingId => (previousPendingId === targetId ? null : previousPendingId));
      showNotice('已下架该平台商品', 'success');
    } catch (/* delistError 是下架失败原因，Hook 已保存用户可见错误。 */ delistError) {
      showNotice(`下架失败：${(delistError as Error).message}`, 'warning');
    }
  };

  // requestDraftReprice 校验改价前置事实并打开改价面板；真正的改价必须等使用者在确认框里再次确认。
  // 缺少平台商品标识时本地就必然被拒（服务端绝不按标题猜商品），因此直接拦在面板之前。
  const requestDraftReprice = (item: /* item 是使用者点击改价的那条草稿。 */ ResaleDraft): void => {
    if (item.status !== 'published') {
      showNotice('只有已上架的草稿才能改价', 'warning');
      return;
    }
    if (item.publishedItemId.trim() === '') {
      showNotice('平台未返回商品标识，无法改价；请人工到平台核对该商品是否在售', 'warning');
      return;
    }
    setRepriceTargetId(item.id);
    setRepricePrice('');
  };

  // closeRepricePanel 关闭改价面板并丢弃尚未提交的目标价；已写入的审计不受影响。
  const closeRepricePanel = (): void => {
    setRepriceTargetId(null);
    setRepricePrice('');
  };

  // requestRepriceConfirm 校验目标价并记录待确认的主键；空串与非正金额在本地就是必然被拒的请求，必须拦在确认框之前。
  const requestRepriceConfirm = (item: /* item 是当前改价面板所属的草稿。 */ ResaleDraft): void => {
    if (repricePrice.trim() === '') {
      showNotice('请填写目标价', 'warning');
      return;
    }
    // priceCents 是解析后的目标价，单位为分；null 表示格式非法。
    const priceCents = parseDraftMoneyCents(repricePrice);
    if (priceCents === null) {
      showNotice('目标价格式错误，请填写如 199.00 的金额', 'warning');
      return;
    }
    if (priceCents <= 0) {
      showNotice('目标价必须大于零', 'warning');
      return;
    }
    setPendingRepriceId(item.id);
  };

  // confirmDraftReprice 执行使用者已确认的改价；一次点击恰好对应一次平台改价请求，绝不重试、绝不重放。
  // 改价不修改草稿，因此页面不刷新草稿列表；无论成败 Hook 都会刷新审计，因为被本地闸门拦下的尝试同样写一行审计。
  const confirmDraftReprice = async (): Promise<void> => {
    // targetId 是本次已确认改价的草稿主键；确认框关闭后该值不再可用，因此先读出。
    const targetId = pendingRepriceId;
    // targetPrice 是本次已确认的目标价文本；与主键一起读出，避免确认框关闭后读到已被清空的输入。
    const targetPrice = repricePrice;
    setPendingRepriceId(null);
    if (targetId === null) return;
    setRepriceAuditOpen(true);
    try {
      // result 是本次改价的直接结论；null 表示在飞期间重复调用被忽略，此时不得覆盖任何提示。
      const result = await repriceDraft(targetId, targetPrice);
      if (result === null) return;
      // skipped 为 true 表示平台零请求，beforePrice 与 appliedPrice 都不是新平台事实；
      // 此时绝不能展示「已生效」的价格变动，否则使用者会误以为已经降价而不再核对。
      if (result.skipped) {
        showNotice(`本次改价被拦下，平台未收到请求，价格未变动：${result.reason}`, 'warning');
        return;
      }
      closeRepricePanel();
      showNotice(`改价已生效：平台售价由 ${formatYuan(result.beforePrice)} 降至 ${formatYuan(result.appliedPrice)}；${result.reason}`, 'success');
    } catch (/* repriceFailure 是本次改价失败原因；Hook 已保存 repriceError 且已刷新审计。 */ repriceFailure) {
      showNotice(describeRepriceFailure(repriceFailure), 'warning');
    }
  };

  // toggleRepriceAudit 切换改价审计列表；首次展开时才读取审计，避免首屏多一次无意义读取。
  const toggleRepriceAudit = (): void => {
    // nextOpen 是切换后的展示状态。
    const nextOpen = !repriceAuditOpen;
    setRepriceAuditOpen(nextOpen);
    if (nextOpen) void loadRepriceEvents(RESALE_REPRICE_EVENTS_DEFAULT_LIMIT).catch(/* auditError 是审计读取失败原因，已由 Hook 写入 repriceError。 */ () => undefined);
  };

  // 消费压货提醒页的跳转目标：按采购单主键定位草稿并自动展开改价面板；同一个目标只处理一次。
  // 无论是否定位成功都要回调释放路由状态，否则跳转目标会粘住并在后续列表刷新时反复触发。
  // 该副作用只读已加载的草稿列表，不发起任何门禁、类目推荐或审计读取请求。
  useEffect(/* 跳转目标定位副作用在草稿列表变化后重新核对一次未处理的目标。 */ () => {
    if (focusPurchaseId === undefined || focusPurchaseId <= 0) {
      // 清空已处理记录：跳转目标被应用壳释放后，下一次对同一采购单的新跳转必须重新定位而不是被当成已处理。
      focusHandledRef.current = null;
      return;
    }
    if (focusHandledRef.current === focusPurchaseId) return;
    if (loading) return;
    focusHandledRef.current = focusPurchaseId;
    // matched 是该采购单名下优先已上架、否则任意状态的草稿；已上架才能直接改价。
    const matched = drafts.find(/* publishedItem 是该采购单名下已上架的草稿。 */ publishedItem => publishedItem.purchaseId === focusPurchaseId && publishedItem.status === 'published')
      ?? drafts.find(/* anyItem 是该采购单名下的任意草稿。 */ anyItem => anyItem.purchaseId === focusPurchaseId);
    if (matched === undefined) {
      showNotice(`采购单 #${focusPurchaseId} 还没有上架草稿，无法直接改价；请先生成并发布草稿。`, 'warning');
    } else if (matched.status !== 'published') {
      showNotice(`采购单 #${focusPurchaseId} 的草稿不是已上架状态，无法改价；请先发布上架。`, 'warning');
    } else if (matched.publishedItemId.trim() === '') {
      showNotice('平台未返回商品标识，无法改价；请人工到平台核对该商品是否在售', 'warning');
    } else {
      setRepriceTargetId(matched.id);
      setRepricePrice('');
    }
    onRepriceTargetHandled?.();
  }, [drafts, focusPurchaseId, loading, onRepriceTargetHandled, showNotice]);

  return (
    <div className="min-w-0 space-y-8 animate-fade-in">
      {error && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{error}</div>}
      {!editorOpen && noticeNode}
      <PageHeader title="上架草稿" description="只有最新验货结论为通过的采购单才能生成与发布草稿；发布后草稿锁定，不能再编辑或删除。">
        <div className="flex flex-wrap items-center gap-3">
          <div className="flex items-center gap-2 text-xs text-slate-500"><ClipboardCheck className="h-4 w-4 text-sky-500" />验货结论是生成与发布的唯一门禁</div>
          <button type="button" onClick={toggleRepriceAudit} className={RESALE_DRAFT_SECONDARY_ACTION_CLASS}><TrendingDown className="h-3.5 w-3.5" />{repriceAuditOpen ? '收起改价审计' : '查看改价审计'}</button>
        </div>
      </PageHeader>

      <section className={RESALE_DRAFT_CARD_CLASS} aria-labelledby="resale-draft-purchase-title">
        <h2 id="resale-draft-purchase-title" className="font-black text-slate-900">选择要生成草稿的采购单</h2>
        <p className="mt-1 text-xs text-slate-500">切换采购单只会读取本地最新验货结论，不会发起任何平台请求。</p>
        <div className="mt-4 grid gap-4 md:grid-cols-3">
          <div className="space-y-2 md:col-span-2">
            <label htmlFor="resale-draft-purchase" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>采购单</label>
            <select id="resale-draft-purchase" value={purchaseId === null ? '' : String(purchaseId)} onChange={changePurchase} className={RESALE_DRAFT_FIELD_INPUT_CLASS}>
              <option value="">{loadingOptions && purchases.length === 0 ? '正在读取采购单…' : '请选择采购单'}</option>
              {purchases.map(/* purchase 是可选采购单列表中的单条记录。 */ purchase => <option key={purchase.id} value={String(purchase.id)}>{purchase.title}</option>)}
            </select>
          </div>
          <div className="flex items-end">
            <button type="button" onClick={openCreateEditor} className="inline-flex w-full items-center justify-center gap-2 rounded-xl bg-slate-950 px-5 py-3 text-sm font-bold text-white hover:bg-slate-800"><Plus className="h-4 w-4" />生成上架草稿</button>
          </div>
        </div>
        <p className="mt-3 flex items-center gap-2 text-xs text-slate-600"><ShieldAlert className="h-4 w-4 text-amber-500" />{gateReadingText}</p>
        {!loadingOptions && selectableAccounts.length === 0 && <p className="mt-2 text-xs text-amber-700">没有可用于上架的账号：账号需要已启用并持有可用凭证。</p>}
      </section>

      <div className="grid gap-4 md:grid-cols-2">
        {drafts.map(/* item 是当前列表中的单条上架草稿。 */ item => {
          // missing 是当前草稿发布前还缺的门禁项；只有可编辑草稿才需要提示。
          const missing = item.status === 'draft' ? missingPublishRequirements(item) : [];
          return (
            <article key={item.id} className={RESALE_DRAFT_CARD_CLASS}>
              <div className="flex items-start justify-between gap-4">
                <div className="min-w-0">
                  <h3 className="truncate font-black text-slate-900">{item.title}</h3>
                  <p className="mt-1 text-xs text-slate-500">采购单 #{item.purchaseId} · 上架账号 {item.listedCookieId}</p>
                </div>
                <span className={`shrink-0 rounded-full px-2.5 py-1 text-[11px] font-bold ${RESALE_DRAFT_STATUS_BADGES[item.status]}`}>{formatDraftStatus(item.status)}</span>
              </div>
              <dl className="mt-4 grid grid-cols-2 gap-2 rounded-2xl bg-slate-50 p-3 text-xs md:grid-cols-4">
                <div><dt className="text-slate-500">售价</dt><dd className="mt-0.5 font-black text-slate-900">{formatYuan(item.price)}</dd></div>
                <div><dt className="text-slate-500">原价</dt><dd className="mt-0.5 font-bold text-slate-700">{formatDraftOriginalPrice(item.originalPrice)}</dd></div>
                <div><dt className="text-slate-500">邮费</dt><dd className="mt-0.5 font-bold text-slate-700">{formatDraftPostage(item.postageMode, item.postage)}</dd></div>
                <div><dt className="text-slate-500">库存</dt><dd className="mt-0.5 font-bold text-slate-700">{item.quantity}</dd></div>
                <div><dt className="text-slate-500">发货地</dt><dd className="mt-0.5 font-bold text-slate-700">{formatDraftLocation(item.location)}</dd></div>
                <div><dt className="text-slate-500">类目</dt><dd className="mt-0.5 font-bold text-slate-700">{item.catName || '未填类目'}</dd></div>
                <div><dt className="text-slate-500">实拍图</dt><dd className="mt-0.5 font-bold text-slate-700">{formatImageCount(item.imageIds.length)}</dd></div>
                <div><dt className="text-slate-500">频道类目</dt><dd className="mt-0.5 font-bold text-slate-700">{item.channelCatId || '未填'}</dd></div>
              </dl>
              {item.writeDegradedReason.trim() !== '' && <p className="mt-3 text-xs text-amber-700">{`${RESALE_DRAFT_DEGRADED_PREFIX}${item.writeDegradedReason}`}</p>}
              {item.status === 'uncertain' && <p className="mt-3 flex items-center gap-2 text-xs font-bold text-rose-700"><AlertTriangle className="h-4 w-4" />远端结果不确定，禁止自动重放，必须人工核对后再处理。</p>}
              {item.status === 'published' && <p className="mt-3 text-xs text-emerald-700">已上架商品：{item.publishedItemId || '平台未返回商品标识'}{item.publishedItemUrl ? ` · ${item.publishedItemUrl}` : ''}</p>}
              {item.status === 'delisted' && <p className="mt-3 text-xs text-slate-600">已下架：{formatUnixSeconds(item.delistedAtUnix)}；草稿已锁定，对应采购单已转为已放弃。</p>}
              {missing.length > 0 && <p className="mt-3 text-xs text-amber-700">发布前还缺：{missing.join('、')}</p>}
              {item.status === 'draft' && (
                <div className="mt-5 flex gap-2">
                  <button type="button" onClick={/* callback 打开当前草稿编辑器。 */ () => openEditEditor(item)} className={RESALE_DRAFT_SECONDARY_ACTION_CLASS}><Edit3 className="h-3.5 w-3.5" />编辑</button>
                  <button type="button" disabled={saving} onClick={/* callback 请求发布当前草稿，由确认框二次确认。 */ () => requestDraftPublish(item)} className="inline-flex items-center gap-1.5 rounded-lg bg-sky-600 px-3 py-2 text-xs font-bold text-white disabled:opacity-50"><Send className="h-3.5 w-3.5" />发布上架</button>
                  <button type="button" disabled={saving} onClick={/* callback 请求删除当前草稿，由确认框二次确认。 */ () => requestDraftRemoval(item)} className="inline-flex items-center gap-1.5 rounded-lg bg-red-50 px-3 py-2 text-xs font-bold text-red-600 disabled:opacity-50"><Trash2 className="h-3.5 w-3.5" />删除</button>
                </div>
              )}
              {item.status === 'published' && (
                <div className="mt-5 flex gap-2">
                  <button type="button" disabled={saving} onClick={/* callback 请求下架当前已上架商品，由确认框二次确认。 */ () => requestDraftDelist(item)} className={RESALE_DRAFT_SECONDARY_ACTION_CLASS}><PackageX className="h-3.5 w-3.5" />下架</button>
                  <button type="button" disabled={saving || repricing} onClick={/* callback 打开当前草稿的改价面板；改价本身由确认框二次确认。 */ () => requestDraftReprice(item)} className={RESALE_DRAFT_SECONDARY_ACTION_CLASS}><Edit3 className="h-3.5 w-3.5" />改价</button>
                </div>
              )}
              {repriceTargetId === item.id && item.status === 'published' && (
                <section className="mt-4 rounded-2xl border border-amber-200 bg-amber-50/60 p-4 text-xs" aria-label={`改价 ${item.title}`}>
                  <p className="font-bold text-amber-900">受控改价：草稿发布价 {formatYuan(item.price)} 只作参考，改价不会修改草稿</p>
                  <p className="mt-2 text-slate-600">{RESALE_REPRICE_DIRECTION_HINT}</p>
                  <div className="mt-3 space-y-2">
                    <label htmlFor={`resale-reprice-price-${item.id}`} className="block font-bold text-gray-800">{RESALE_REPRICE_PRICE_LABEL}</label>
                    <input id={`resale-reprice-price-${item.id}`} value={repricePrice} onChange={/* callback 更新改价目标价，输入本身不发起任何平台请求。 */ event => setRepricePrice(event.target.value)} placeholder="例如：188.00" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                  </div>
                  <div className="mt-3 flex gap-2">
                    <button type="button" disabled={repricing} onClick={/* callback 校验目标价并打开改价确认框。 */ () => requestRepriceConfirm(item)} className="inline-flex items-center gap-1.5 rounded-lg bg-slate-950 px-3 py-2 font-bold text-white disabled:opacity-50"><TrendingDown className="h-3.5 w-3.5" />{repricing ? '正在改价…' : '提交改价'}</button>
                    <button type="button" disabled={repricing} onClick={closeRepricePanel} className={RESALE_DRAFT_SECONDARY_ACTION_CLASS}>取消改价</button>
                  </div>
                </section>
              )}
            </article>
          );
        })}
        {!loading && drafts.length === 0 && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500 md:col-span-2"><PackageCheck className="mx-auto h-5 w-5 text-slate-400" />还没有上架草稿，先选一条已通过验货的采购单生成一条吧。</div>}
      </div>

      {repriceAuditOpen && (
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
                  <p className="font-bold text-slate-900">{formatRepriceStatus(event.status)} · {formatRepricePlatformContact(event.platformContacted)} · {formatUnixSeconds(event.createdAt)}</p>
                  <p className="mt-1 text-slate-600">采购单 #{event.purchaseId} · {event.draftId === 0 ? RESALE_REPRICE_SOURCE_LISTED_ITEM : `草稿 #${event.draftId}`} · 账号 {event.cookieId || '未确认'} · 商品 {event.itemId || '未确认'}</p>
                  <p className="mt-1 text-slate-600">改前 {formatYuan(event.beforePrice)} → 目标 {formatYuan(event.afterPrice)} · 冻结底价 {formatYuan(event.floorPrice)}</p>
                  <p className="mt-1 text-slate-600">{event.reason}</p>
                </li>
              ))}
            </ol>
          )}
        </section>
      )}

      {editorOpen && createPortal(
        <div className="modal-overlay" role="presentation">
          <div className="modal-container" style={{ maxWidth: '64rem' }} role="dialog" aria-modal="true" aria-labelledby="resale-draft-editor-title">
            <div className="modal-header flex items-start justify-between gap-4">
              <div>
                <p className="text-xs font-black uppercase tracking-[0.2em] text-sky-600">Resale draft editor</p>
                <h2 id="resale-draft-editor-title" className="mt-1 text-2xl font-black tracking-tight text-gray-950">{editingID === null ? '生成上架草稿' : '编辑上架草稿'}</h2>
                <p className="mt-1 text-sm font-medium text-gray-500">{editingID === null ? '标题与描述可留空，由写稿端口按采购与验货事实填充。' : '编辑草稿不会重新写稿，标题与描述必须显式提供。'}</p>
              </div>
              <button type="button" onClick={closeEditor} className="flex h-10 w-10 flex-shrink-0 items-center justify-center rounded-2xl bg-gray-100 transition-colors hover:bg-gray-200" aria-label="关闭编辑器"><X className="h-5 w-5 text-gray-600" /></button>
            </div>

            <div className="modal-body space-y-5">
              {noticeNode}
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
                  <input id="resale-draft-title" value={draft.title} onChange={/* callback 更新商品标题。 */ event => updateDraftTextField('title', event.target.value)} placeholder="留空则由写稿端口按采购与验货事实生成" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                </div>
                <div className="space-y-2 md:col-span-2">
                  <label htmlFor="resale-draft-description" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>商品描述</label>
                  <textarea id="resale-draft-description" value={draft.description} onChange={/* callback 更新商品描述。 */ event => updateDraftTextField('description', event.target.value)} placeholder="留空则由写稿端口摘录成色、配件与瑕疵原文" className="ios-input min-h-24 w-full resize-y rounded-xl px-4 py-3" />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-price" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>售价（元）</label>
                  <input id="resale-draft-price" value={draft.price} onChange={/* callback 更新售价。 */ event => updateDraftTextField('price', event.target.value)} placeholder="例如：199.00" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-original-price" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>原价（元，留空不展示）</label>
                  <input id="resale-draft-original-price" value={draft.originalPrice} onChange={/* callback 更新原价。 */ event => updateDraftTextField('originalPrice', event.target.value)} placeholder="留空表示不展示原价" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-postage-mode" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>邮费模式</label>
                  <select id="resale-draft-postage-mode" value={draft.postageMode} onChange={updateDraftPostageMode} className={RESALE_DRAFT_FIELD_INPUT_CLASS}>
                    {RESALE_POSTAGE_MODE_OPTIONS.map(/* mode 是邮费模式下拉中的单个可选项。 */ mode => <option key={mode} value={mode}>{RESALE_POSTAGE_MODE_LABELS[mode]}</option>)}
                  </select>
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-postage" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>邮费金额（元）</label>
                  <input id="resale-draft-postage" value={draft.postage} disabled={draft.postageMode === 'free'} onChange={/* callback 更新邮费金额。 */ event => updateDraftTextField('postage', event.target.value)} placeholder={draft.postageMode === 'free' ? '包邮时固定为 0.00' : '例如：12.00'} className="ios-input w-full rounded-xl px-4 py-3 disabled:bg-slate-100" />
                </div>
                <div className="space-y-2 md:col-span-2">
                  <p className={RESALE_DRAFT_FIELD_LABEL_CLASS}>发货地</p>
                  <p className="text-xs text-slate-500">{formatDraftLocation(draft.location)}</p>
                  {ResaleLocationPicker && (
                    <button type="button" onClick={/* callback 打开发货地选择器。 */ () => setLocationPickerOpen(true)} className={RESALE_DRAFT_SECONDARY_ACTION_CLASS}><MapPin className="h-3.5 w-3.5" />选择发货地</button>
                  )}
                </div>
                <div className="space-y-2 md:col-span-2">
                  <p className={RESALE_DRAFT_FIELD_LABEL_CLASS}>类目</p>
                  <div className="flex flex-wrap items-end gap-3">
                    <div className="min-w-48 flex-1 space-y-2">
                      <label htmlFor="resale-draft-recommend-keyword" className="block text-xs font-bold text-gray-700">类目关键词</label>
                      <input id="resale-draft-recommend-keyword" value={recommendKeyword} onChange={/* callback 更新类目关键词，输入本身不发起平台请求。 */ event => setRecommendKeyword(event.target.value)} placeholder="例如：iPad Pro 11" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                    </div>
                    <button type="button" disabled={recommending} onClick={/* callback 发起一次类目推荐平台请求。 */ () => void runRecommend()} className="inline-flex items-center gap-2 rounded-xl bg-slate-950 px-4 py-3 text-xs font-bold text-white disabled:opacity-50"><Sparkles className="h-3.5 w-3.5" />{recommending ? '正在获取类目…' : '获取类目推荐'}</button>
                  </div>
                  <p className="text-xs text-slate-500">类目推荐是一次真实平台请求，只在你点击时发起一次；频道类目主键平台可能给不出，此时必须手动补全。</p>
                  {recommendHint && <p className="text-xs text-amber-700">{recommendHint}</p>}
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-cat-id" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>类目主键</label>
                  <input id="resale-draft-cat-id" value={draft.catId} onChange={/* callback 更新类目主键。 */ event => updateDraftTextField('catId', event.target.value)} placeholder="平台类目主键" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-cat-name" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>类目名称</label>
                  <input id="resale-draft-cat-name" value={draft.catName} onChange={/* callback 更新类目名称。 */ event => updateDraftTextField('catName', event.target.value)} placeholder="例如：平板电脑" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-channel-cat-id" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>频道类目主键</label>
                  <input id="resale-draft-channel-cat-id" value={draft.channelCatId} onChange={/* callback 更新频道类目主键。 */ event => updateDraftTextField('channelCatId', event.target.value)} placeholder="平台推荐可能给不出，必须手动补全" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                </div>
                <div className="space-y-2">
                  <label htmlFor="resale-draft-tb-cat-id" className={RESALE_DRAFT_FIELD_LABEL_CLASS}>淘宝类目主键（可选）</label>
                  <input id="resale-draft-tb-cat-id" value={draft.tbCatId} onChange={/* callback 更新淘宝类目主键。 */ event => updateDraftTextField('tbCatId', event.target.value)} placeholder="可留空" className={RESALE_DRAFT_FIELD_INPUT_CLASS} />
                </div>
                <div className="space-y-2 md:col-span-2">
                  <p className={RESALE_DRAFT_FIELD_LABEL_CLASS}>上架实拍图</p>
                  <p className="text-xs text-slate-500">{formatImageCount(draft.imageIds.length)}</p>
                  <p className="text-xs text-slate-500">{RESALE_DRAFT_IMAGE_HINT}</p>
                  {LibraryImageIDPicker && (
                    <button type="button" onClick={/* callback 打开实拍图选择器。 */ () => setImagePickerOpen(true)} className={RESALE_DRAFT_SECONDARY_ACTION_CLASS}><ImagePlus className="h-3.5 w-3.5" />选择实拍图</button>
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
              <button type="button" onClick={closeEditor} className="rounded-xl bg-gray-100 px-5 py-2.5 text-sm font-bold text-gray-700 transition-colors hover:bg-gray-200">取消</button>
              <button type="button" disabled={saving} onClick={/* callback 提交上架草稿。 */ () => void saveDraft()} className="inline-flex items-center gap-2 rounded-xl bg-sky-600 px-5 py-2.5 text-sm font-bold text-white transition-colors hover:bg-sky-700 disabled:opacity-50"><Save className="h-4 w-4" />{editingID === null ? '生成上架草稿' : '保存上架草稿'}</button>
            </div>
          </div>
        </div>,
        document.body,
      )}

      {LibraryImageIDPicker && <LibraryImageIDPicker open={imagePickerOpen} maxSelect={RESALE_INSPECTION_IMAGE_MAX} initialSelected={draft.imageIds} title="选择上架实拍图" onClose={/* callback 关闭实拍图选择器而不改动已选图片。 */ () => setImagePickerOpen(false)} onSelect={applyPickedImages} />}
      {ResaleLocationPicker && <ResaleLocationPicker open={locationPickerOpen} onClose={/* callback 关闭发货地选择器而不改动已选发货地。 */ () => setLocationPickerOpen(false)} onConfirm={applyPickedLocation} />}
      <ConfirmDialog
        open={pendingPublishId !== null}
        title="发布上架草稿"
        message={RESALE_DRAFT_PUBLISH_CONFIRM}
        confirmLabel="确认发布上架草稿"
        cancelLabel="取消"
        onConfirm={/* confirmPublish 用户确认后执行发布。 */ () => void confirmDraftPublish()}
        onCancel={/* cancelPublish 用户放弃发布，草稿保持不变。 */ () => setPendingPublishId(null)}
      />
      <ConfirmDialog
        open={pendingRemovalId !== null}
        title="删除上架草稿"
        message={RESALE_DRAFT_DELETE_CONFIRM}
        confirmLabel="确认删除上架草稿"
        cancelLabel="取消"
        onConfirm={/* confirmRemoval 用户确认后执行删除。 */ () => void confirmDraftRemoval()}
        onCancel={/* cancelRemoval 用户放弃删除，草稿保持不变。 */ () => setPendingRemovalId(null)}
      />
      <ConfirmDialog
        open={pendingDelistId !== null}
        title="下架已上架商品"
        message={RESALE_DRAFT_DELIST_CONFIRM}
        confirmLabel="确认下架该商品"
        cancelLabel="取消"
        onConfirm={/* confirmDelist 用户确认后执行下架。 */ () => void confirmDraftDelist()}
        onCancel={/* cancelDelist 用户放弃下架，商品保持在售。 */ () => setPendingDelistId(null)}
      />
      <ConfirmDialog
        open={pendingRepriceId !== null}
        title="改价已上架商品"
        message={RESALE_REPRICE_CONFIRM}
        confirmLabel="确认改价该商品"
        cancelLabel="取消改价"
        onConfirm={/* confirmReprice 用户确认后执行恰好一次平台改价。 */ () => void confirmDraftReprice()}
        onCancel={/* cancelReprice 用户放弃改价，平台售价保持不变。 */ () => setPendingRepriceId(null)}
      />
    </div>
  );
};

export default ResaleDrafts;
