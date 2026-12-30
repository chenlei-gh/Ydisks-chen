import { AlertTriangle, ClipboardCheck, Edit3, PackageCheck, PackageX, Plus, Send, ShieldAlert, Trash2, TrendingDown } from 'lucide-react';
import React, { useCallback, useEffect, useRef, useState } from 'react';
import ConfirmDialog from '../../../../shared/ui/ConfirmDialog';
import { PageHeader } from '../../../../shared/ui/PageHeader';
import StatusNotice, { type StatusNoticeState, type StatusNoticeTone } from '../../../../shared/ui/StatusNotice';
import ResaleDraftEditorModal from '../components/ResaleDraftEditorModal';
import ResaleRepriceAudit from '../components/ResaleRepriceAudit';
import ResaleRepricePanel, { RESALE_REPRICE_CONFIRM } from '../components/ResaleRepricePanel';
import {
  describeRepriceFailure,
  parseDraftMoneyCents,
  RESALE_DRAFT_CARD_CLASS,
  RESALE_DRAFT_DEGRADED_PREFIX,
  RESALE_DRAFT_FIELD_INPUT_CLASS,
  RESALE_DRAFT_FIELD_LABEL_CLASS,
  RESALE_DRAFT_SECONDARY_ACTION_CLASS,
} from '../components/resaleDraftRepriceFormat';
import {
  formatDraftLocation,
  formatDraftOriginalPrice,
  formatDraftPostage,
  formatDraftStatus,
  formatImageCount,
  formatInspectionResult,
  formatUnixSeconds,
  formatYuan,
} from '../format';
import { useResaleDrafts } from '../hooks';
import { useResaleDraftPricingSummaries } from '../reconcileHooks';
import {
  RESALE_REPRICE_EVENTS_DEFAULT_LIMIT,
  type ResaleDraft,
  type ResaleDraftStatus,
  type ResaleDraftsProps,
} from '../types';

export { RESALE_REPRICE_PRICE_LABEL, RESALE_REPRICE_CONFIRM } from '../components/ResaleRepricePanel';

/** RESALE_DRAFT_STATUS_BADGES 保存草稿状态到徽标配色的固定映射，让列表一眼区分可编辑、已上架、已下架与不可自动重放。 */
const RESALE_DRAFT_STATUS_BADGES: Readonly<Record<ResaleDraftStatus, string>> = {
  draft: 'bg-amber-50 text-amber-700',
  published: 'bg-emerald-50 text-emerald-700',
  delisted: 'bg-slate-100 text-slate-600',
  uncertain: 'bg-rose-50 text-rose-700',
};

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
 * missingPublishRequirements 返回发布前还缺的门禁项；空数组表示本地已具备全部发布前置条件。
 * 服务端在发布时会再校验一次，这里只是把必然被拒的请求拦在用户点击之后、平台请求之前。
 */
const missingPublishRequirements = (/* draft 是待核对发布门禁的已落库草稿。 */ draft: ResaleDraft): string[] => {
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
  // editingDraft 是正在编辑的已落库草稿；null 表示为当前采购单生成新草稿，完整表单由弹窗子组件持有。
  const [editingDraft, setEditingDraft] = useState<ResaleDraft | null>(null);
  // editorOpen 表示编辑器是否由使用者明确打开；关闭即卸载弹窗并丢弃本地表单。
  const [editorOpen, setEditorOpen] = useState(false);
  // purchaseId 保存使用者选定的采购单主键；null 表示尚未选择，不能生成草稿。
  const [purchaseId, setPurchaseId] = useState<number | null>(null);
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
  // showDelisted 表示是否在本地列表中展示已下架草稿；默认 false 隐藏已下架归档项，仅保存在组件内 UI 状态。
  const [showDelisted, setShowDelisted] = useState(false);
  // pricingSummaries 保存按草稿主键索引的当前平台生效价与改价次数；pricingSummaryError 保存轻量加载失败原因。
  const { summaries: pricingSummaries, error: pricingSummaryError } = useResaleDraftPricingSummaries();

  // showNotice 写入一条页内提示并替换上一条；同一时刻只保留最新一条，避免多条提示堆叠遮挡草稿列表。
  const showNotice = useCallback(/* showNoticeCallback 写入页内提示并覆盖上一条提示，引用稳定以便被跳转定位 effect 列为依赖。 */ (message: string, tone: StatusNoticeTone = 'info'): void => {
    setNotice({ message, tone });
  }, []);

  // selectableAccounts 是已启用且持有凭证的账号；没有凭证的账号无法执行平台发布，不进入可选列表。
  const selectableAccounts = accounts.filter(/* account 是账号选项列表中的单个账号摘要。 */ account => account.enabled && account.hasCookie);
  // gateMatchesSelection 表示当前门禁读数是否属于使用者最新选定的采购单；旧采购单的读数不得套到新选择上。
  const gateMatchesSelection = purchaseId !== null && latestInspectionPurchaseId === purchaseId;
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
  const changePurchase = (/* event 是采购单下拉框的最新选择事件。 */ event: React.ChangeEvent<HTMLSelectElement>): void => {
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
    setEditingDraft(null);
    setEditorOpen(true);
  };

  // openEditEditor 以点击的已落库草稿打开编辑器；表单初值由弹窗挂载时转换一次。
  const openEditEditor = (/* item 是使用者点击编辑的那条草稿。 */ item: ResaleDraft): void => {
    setEditingDraft(item);
    setEditorOpen(true);
  };

  // closeEditor 关闭编辑器并丢弃尚未提交的表单修改；编辑器内提示随弹窗一起作废，避免关闭后仍显示过期原因。
  const closeEditor = (): void => {
    setEditingDraft(null);
    setNotice(null);
    setEditorOpen(false);
  };

  // requestDraftPublish 校验发布门禁并记录待确认的主键；真正的发布必须等用户在确认框里再次确认。
  const requestDraftPublish = (/* item 是使用者点击发布的那条草稿。 */ item: ResaleDraft): void => {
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
  const requestDraftRemoval = (/* item 是使用者点击删除的那条草稿。 */ item: ResaleDraft): void => {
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

  // requestDraftDelist 校验下架前置事实并记录待确认的主键；缺少平台商品标识时本地直接拦截，不打开确认框。
  const requestDraftDelist = (/* item 是使用者点击下架的那条草稿。 */ item: ResaleDraft): void => {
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

  // confirmDraftDelist 执行用户已确认的一次真实下架；失败不重试，成功时同步关闭同商品改价入口并清理待确认改价。
  const confirmDraftDelist = async (): Promise<void> => {
    // targetId 是本次已确认下架的草稿主键；确认框关闭后该值不再可用，因此先读出。
    const targetId = pendingDelistId;
    setPendingDelistId(null);
    if (targetId === null) return;
    try {
      await delistDraft(targetId);
      if (repriceTargetId === targetId) closeRepricePanel();
      setPendingRepriceId(/* previousPendingId 是清空前的待确认改价主键；null 表示当前没有待确认改价。 */ previousPendingId => (previousPendingId === targetId ? null : previousPendingId));
      showNotice('已下架该平台商品', 'success');
    } catch (/* delistError 是下架失败原因，Hook 已保存用户可见错误。 */ delistError) {
      showNotice(`下架失败：${(delistError as Error).message}`, 'warning');
    }
  };

  // requestDraftReprice 校验改价前置事实并打开改价面板；缺少平台商品标识时本地直接拦截。
  const requestDraftReprice = (/* item 是使用者点击改价的那条草稿。 */ item: ResaleDraft): void => {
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
  const requestRepriceConfirm = (/* item 是当前改价面板所属的草稿。 */ item: ResaleDraft): void => {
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

  // visibleDrafts 是按本地归档开关过滤后的可见草稿；直接渲染期派生，不存冗余 state，也不额外发起列表请求。
  const visibleDrafts = showDelisted ? drafts : drafts.filter(/* draft 是待判断是否隐藏的草稿记录。 */ draft => draft.status !== 'delisted');

  return (
    <div className="min-w-0 space-y-8 animate-fade-in">
      {error && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{error}</div>}
      {!editorOpen && <StatusNotice message={notice?.message ?? ''} tone={notice?.tone} onDismiss={/* dismissNotice 用户关闭当前页内提示。 */ () => setNotice(null)} />}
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

      <div className="flex flex-wrap items-center gap-2 text-xs text-slate-600">
        <input id="resale-draft-show-delisted" type="checkbox" checked={showDelisted} onChange={/* delistedVisibilityChange 只切换本地已下架草稿可见性，不发起列表请求。 */ event => setShowDelisted(event.target.checked)} />
        <label htmlFor="resale-draft-show-delisted">显示已下架草稿</label>
      </div>
      {pricingSummaryError !== '' && <p className="text-xs text-amber-700">当前平台生效价汇总暂时加载失败：{pricingSummaryError}</p>}

      <div className="grid gap-4 md:grid-cols-2">
        {visibleDrafts.map(/* item 是归档过滤后当前可见的单条上架草稿。 */ item => {
          // missing 是当前草稿发布前还缺的门禁项；只有可编辑草稿才需要提示。
          const missing = item.status === 'draft' ? missingPublishRequirements(item) : [];
          // pricingSummary 是当前草稿的生效价汇总；没有改价记录时为 undefined，此时不展示额外改价行。
          const pricingSummary = pricingSummaries[item.id];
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
              {pricingSummary && (
                <p className="mt-3 text-xs font-bold text-sky-700">
                  当前平台生效价：¥{pricingSummary.effectivePrice} · 已生效改价 {pricingSummary.repriceCount} 次
                  {pricingSummary.uncertainCount > 0 ? `（含 ${pricingSummary.uncertainCount} 次未确认改价）` : ''}
                </p>
              )}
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
                <ResaleRepricePanel item={item} price={repricePrice} repricing={repricing} onPriceChange={setRepricePrice} onSubmit={requestRepriceConfirm} onClose={closeRepricePanel} />
              )}
            </article>
          );
        })}
        {!loading && visibleDrafts.length === 0 && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500 md:col-span-2"><PackageCheck className="mx-auto h-5 w-5 text-slate-400" />{drafts.length > 0 ? '当前可见列表为空，已下架草稿已被隐藏；可勾选上方「显示已下架草稿」查看。' : '还没有上架草稿，先选一条已通过验货的采购单生成一条吧。'}</div>}
      </div>

      {repriceAuditOpen && <ResaleRepriceAudit repriceEvents={repriceEvents} repriceLoading={repriceLoading} repriceError={repriceError} />}

      {editorOpen && (
        <ResaleDraftEditorModal
          editingDraft={editingDraft}
          purchaseId={purchaseId}
          selectableAccounts={selectableAccounts}
          saving={saving}
          recommending={recommending}
          notice={notice}
          onNotice={showNotice}
          onDismissNotice={/* dismissEditorNotice 用户关闭弹窗内的当前提示。 */ () => setNotice(null)}
          libraryImageIDPicker={LibraryImageIDPicker}
          resaleLocationPicker={ResaleLocationPicker}
          createDraft={createDraft}
          updateDraft={updateDraft}
          recommendCategory={recommendCategory}
          onClose={closeEditor}
        />
      )}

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
