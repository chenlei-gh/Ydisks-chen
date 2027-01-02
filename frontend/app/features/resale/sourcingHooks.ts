import { useCallback, useEffect, useRef, useState } from 'react';
import {
  listResaleAccountOptions,
  listResaleListedItems,
} from './api';
import type { ResaleAccountOption, ResaleListedItem } from './types';
import {
  bindSourcingOfferListing,
  createSourcingOffer,
  fetchDropshipListings,
  fetchDropshipTaskDetail,
  fetchDropshipTasks,
  fetchSourcingOffers,
  fetchSourcingProviders,
  registerDropshipUpstreamOrder,
  reviewDropshipTask,
  syncDropshipTasksFromOrders,
  updateSourcingOffer,
} from './sourcingApi';
import type {
  BindDropshipListingInput,
  CreateSourcingOfferInput,
  DropshipReviewTarget,
  DropshipStatusFilter,
  ResaleDropshipListing,
  ResaleDropshipSyncResult,
  ResaleDropshipTask,
  ResaleDropshipTaskDetail,
  ResaleSourcingOffer,
  ResaleSourcingProvider,
  SourcingOfferStatus,
  SourcingStatusFilter,
} from './sourcingTypes';

/** CANCELLED_REQUEST_MESSAGE 是共享契约请求层在外部信号中止时抛出的取消文案。 */
const CANCELLED_REQUEST_MESSAGE = '请求已取消';

/** DROPSHIP_SYNC_DEFAULT_LIMIT 是手动同步单次扫描本地订单的上限，避免一次同步过多历史订单。 */
const DROPSHIP_SYNC_DEFAULT_LIMIT = 100;

/** isCancelledError 判断失败原因是否来自请求取消；取消属于正常生命周期，不写入错误状态。 */
const isCancelledError = (error: unknown): boolean => error instanceof Error && error.message === CANCELLED_REQUEST_MESSAGE;

/** sourcingErrorMessage 提取可读失败文案；非 Error 或空消息时回落到调用方提供的兜底文案。 */
const sourcingErrorMessage = (error: unknown, fallback: string): string => (error instanceof Error && error.message !== '' ? error.message : fallback);

/** ResaleSourcingHookResult 描述货源导入页 Hook 暴露的筛选、数据、加载与写入动作。 */
export interface ResaleSourcingHookResult {
  /** providers 是系统支持的货源平台能力列表。 */
  providers: ResaleSourcingProvider[];
  /** offers 是当前平台与状态筛选下的货源列表。 */
  offers: ResaleSourcingOffer[];
  /** listings 是当前已配置的直发商品映射列表。 */
  listings: ResaleDropshipListing[];
  /** accounts 是当前用户可用的闲鱼账号摘要（不含凭证）。 */
  accounts: ResaleAccountOption[];
  /** listedItems 是 bindCookieId 对应账号在本地已同步的商品列表。 */
  listedItems: ResaleListedItem[];
  /** listedItemsCookieId 是当前 listedItems 所属账号标识，防止跨账号误选商品。 */
  listedItemsCookieId: string;
  /** listedItemsLoading 表示正在读取所选账号的本地商品。 */
  listedItemsLoading: boolean;
  /** platformFilter 是平台筛选键；空串表示全部平台。 */
  platformFilter: string;
  /** offerStatusFilter 是货源状态筛选。 */
  offerStatusFilter: SourcingStatusFilter;
  /** loading 表示货源与映射列表正在读取。 */
  loading: boolean;
  /** saving 表示存在在飞的创建、状态变更或绑定写入。 */
  saving: boolean;
  /** error 是最近一次读取或写入失败的用户可见原因；空串表示无错误。 */
  error: string;
  /** setPlatformFilter 切换平台筛选，旧筛选在飞请求会被中止。 */
  setPlatformFilter: (platform: string) => void;
  /** setOfferStatusFilter 切换货源状态筛选。 */
  setOfferStatusFilter: (status: SourcingStatusFilter) => void;
  /** loadListedItems 按需读取指定账号的本地商品；空账号清空本地商品列表。 */
  loadListedItems: (cookieId: string) => void;
  /** createOffer 创建货源；成功返回 true 并刷新列表，失败写 error 并返回 false。 */
  createOffer: (input: CreateSourcingOfferInput) => Promise<boolean>;
  /** setOfferStatus 归档或恢复货源；成功后原地更新列表对应项。 */
  setOfferStatus: (offerId: number, status: SourcingOfferStatus) => Promise<boolean>;
  /** bindListing 绑定货源到闲鱼商品；成功返回 true 并刷新映射列表。 */
  bindListing: (offerId: number, input: BindDropshipListingInput) => Promise<boolean>;
  /** reload 重新读取当前筛选下的货源与映射列表。 */
  reload: () => void;
  /** clearError 清空当前错误横幅。 */
  clearError: () => void;
}

/** ResaleDropshipHookResult 描述直发待采购队列 Hook 暴露的数据、详情与人工动作。 */
export interface ResaleDropshipHookResult {
  /** tasks 是当前状态筛选下的脱敏任务列表，绝不含收件明文。 */
  tasks: ResaleDropshipTask[];
  /** offers 是全部货源列表，用于关联展示上游链接与货源标题。 */
  offers: ResaleSourcingOffer[];
  /** statusFilter 是当前任务状态筛选。 */
  statusFilter: DropshipStatusFilter;
  /** loading 表示任务列表正在读取。 */
  loading: boolean;
  /** syncing 表示本地订单同步正在进行。 */
  syncing: boolean;
  /** processingId 是正在登记或核查的任务主键；null 表示无写入在飞。 */
  processingId: number | null;
  /** detail 是仅由显式点击加载的单条审计详情；未打开或已关闭时为 null。 */
  detail: ResaleDropshipTaskDetail | null;
  /** detailTaskId 是当前正在读取或展示详情的任务主键；null 表示无详情会话。 */
  detailTaskId: number | null;
  /** detailLoading 表示详情正在读取。 */
  detailLoading: boolean;
  /** detailError 是详情读取失败的原因；只渲染在详情弹窗内。 */
  detailError: string;
  /** error 是列表或写入失败的用户可见原因；空串表示无错误。 */
  error: string;
  /** lastSync 是最近一次同步完成的结果计数；尚未同步时为 null。 */
  lastSync: ResaleDropshipSyncResult | null;
  /** setStatusFilter 切换状态筛选，同时立即清空已打开的详情明文并中止详情请求。 */
  setStatusFilter: (status: DropshipStatusFilter) => void;
  /** syncFromLocalOrders 触发一次本地订单幂等入队扫描并刷新列表；返回结果或 null。 */
  syncFromLocalOrders: () => Promise<ResaleDropshipSyncResult | null>;
  /** openDetail 显式请求一条任务的收件详情；先清空旧详情并中止上一笔详情请求。 */
  openDetail: (taskId: number) => void;
  /** closeDetail 立即清空详情明文并中止在飞详情请求。 */
  closeDetail: () => void;
  /** registerUpstream 人工登记上游采购单号；成功更新列表、关闭详情并返回 true。 */
  registerUpstream: (taskId: number, upstreamOrderId: string, note?: string) => Promise<boolean>;
  /** reviewTask 人工核查、取消或恢复任务；失败（含 409）写 error 并返回 false。 */
  reviewTask: (taskId: number, status: DropshipReviewTarget, reason: string) => Promise<boolean>;
  /** reload 重新读取当前筛选下的任务列表。 */
  reload: () => void;
  /** clearError 清空列表或写入错误横幅。 */
  clearError: () => void;
}

/**
 * useResaleSourcing 管理货源导入页的平台能力、货源列表、直发映射与本地商品选项。
 * 筛选变化通过代次计数器与 AbortController 保证旧响应绝不覆盖新筛选结果；所有写入在飞期间拒绝重复提交。
 */
export const useResaleSourcing = (): ResaleSourcingHookResult => {
  // providers 保存货源平台能力列表。
  const [providers, setProviders] = useState<ResaleSourcingProvider[]>([]);
  // offers 保存当前筛选下的货源列表。
  const [offers, setOffers] = useState<ResaleSourcingOffer[]>([]);
  // listings 保存直发商品映射列表。
  const [listings, setListings] = useState<ResaleDropshipListing[]>([]);
  // accounts 保存闲鱼账号摘要列表。
  const [accounts, setAccounts] = useState<ResaleAccountOption[]>([]);
  // listedItems 保存当前绑定账号对应的本地商品列表。
  const [listedItems, setListedItems] = useState<ResaleListedItem[]>([]);
  // listedItemsCookieId 记录 listedItems 对应的账号标识。
  const [listedItemsCookieId, setListedItemsCookieId] = useState('');
  // listedItemsLoading 标记本地商品读取是否正在进行。
  const [listedItemsLoading, setListedItemsLoading] = useState(false);
  // platformFilter 是平台筛选状态，空串表示全部。
  const [platformFilter, setPlatformFilter] = useState('');
  // offerStatusFilter 是货源状态筛选状态，默认全部。
  const [offerStatusFilter, setOfferStatusFilter] = useState<SourcingStatusFilter>('all');
  // loading 标记货源与映射列表读取状态。
  const [loading, setLoading] = useState(true);
  // saving 标记是否有创建、状态或绑定写入在飞。
  const [saving, setSaving] = useState(false);
  // error 保存最近一次读取或写入失败原因。
  const [error, setError] = useState('');
  // reloadNonce 是手动刷新计数器，递增时触发列表重新读取。
  const [reloadNonce, setReloadNonce] = useState(0);
  // mountedRef 标记组件是否仍处于挂载状态。
  const mountedRef = useRef(true);
  // listGenRef 是货源与映射列表读取代次。
  const listGenRef = useRef(0);
  // listControllerRef 保存当前在飞的货源与映射读取控制器。
  const listControllerRef = useRef<AbortController | null>(null);
  // listedGenRef 是本地商品读取代次。
  const listedGenRef = useRef(0);
  // listedControllerRef 保存当前在飞的本地商品读取控制器。
  const listedControllerRef = useRef<AbortController | null>(null);
  // writeControllerRef 保存当前在飞写入的控制器，非 null 即占用写入槽位。
  const writeControllerRef = useRef<AbortController | null>(null);

  useEffect(() => /* 挂载时并行读取平台能力与账号摘要；卸载时中止全部在飞请求并推进所有代次 */ {
    mountedRef.current = true;
    // staticController 统一取消平台能力与账号摘要两笔初始化读取。
    const staticController = new AbortController();
    void (async () => /* loadStatic 读取平台能力与账号摘要，失败写入可读错误 */ {
      try {
        // results 并行返回平台列表与账号摘要，互不等候串行耗时。
        const results = await Promise.all([
          fetchSourcingProviders({ signal: staticController.signal }),
          listResaleAccountOptions({ signal: staticController.signal }),
        ]);
        if (!staticController.signal.aborted && mountedRef.current) {
          setProviders(results[0]);
          setAccounts(results[1]);
        }
      } catch (loadError /* loadError 是初始化静态数据读取失败原因，取消时保持静默 */) {
        if (!staticController.signal.aborted && !isCancelledError(loadError) && mountedRef.current) {
          setError(sourcingErrorMessage(loadError, '读取货源平台或账号列表失败'));
        }
      }
    })();
    return () => /* 卸载清理：使迟到响应失效并中止全部读取与写入 */ {
      mountedRef.current = false;
      ++listGenRef.current;
      ++listedGenRef.current;
      listControllerRef.current?.abort();
      listedControllerRef.current?.abort();
      writeControllerRef.current?.abort();
      staticController.abort();
    };
  }, []);

  useEffect(() => /* 平台/状态筛选变化或手动刷新时，并行重读货源与直发映射列表 */ {
    // gen 是本次列表读取的代次快照。
    const gen = ++listGenRef.current;
    listControllerRef.current?.abort();
    // controller 是本次列表读取的取消控制器。
    const controller = new AbortController();
    listControllerRef.current = controller;
    setLoading(true);
    void (async () => /* loadLists 并行读取货源与映射，只写入最新代次结果 */ {
      try {
        // result 同时携带货源列表与映射列表。
        const [offerList, listingList] = await Promise.all([
          fetchSourcingOffers({ platform: platformFilter || undefined, status: offerStatusFilter }, { signal: controller.signal }),
          fetchDropshipListings(undefined, { signal: controller.signal }),
        ]);
        if (!controller.signal.aborted && mountedRef.current && listGenRef.current === gen) {
          setOffers(offerList);
          setListings(listingList);
          setError('');
        }
      } catch (loadError /* loadError 是货源或映射读取失败原因，取消时保持静默 */) {
        if (!controller.signal.aborted && !isCancelledError(loadError) && mountedRef.current && listGenRef.current === gen) {
          setError(sourcingErrorMessage(loadError, '读取货源或直发映射列表失败'));
        }
      } finally {
        if (mountedRef.current && listGenRef.current === gen) setLoading(false);
      }
    })();
  }, [platformFilter, offerStatusFilter, reloadNonce]);

  // loadListedItems 按需读取指定账号的本地商品；中止上一账号在飞请求并推进代次防止串号。
  const loadListedItems = useCallback(/* loadListedItemsCallback 按账号读取本地在售商品。 */ (cookieId: string): void => {
    ++listedGenRef.current;
    listedControllerRef.current?.abort();
    // trimmedCookieId 是去掉首尾空白的账号标识。
    const trimmedCookieId = cookieId.trim();
    if (trimmedCookieId === '') {
      setListedItems([]);
      setListedItemsCookieId('');
      setListedItemsLoading(false);
      return;
    }
    // gen 是本次本地商品读取的代次快照。
    const gen = listedGenRef.current;
    // controller 是本次本地商品读取的取消控制器。
    const controller = new AbortController();
    listedControllerRef.current = controller;
    setListedItems([]);
    setListedItemsCookieId(trimmedCookieId);
    setListedItemsLoading(true);
    void (async () => /* fetchLocalItems 等待本地商品返回并只写入当前账号的最新结果 */ {
      try {
        // result 是该账号在本地已同步的商品列表。
        const result = await listResaleListedItems(trimmedCookieId, { signal: controller.signal });
        if (!controller.signal.aborted && mountedRef.current && listedGenRef.current === gen) {
          setListedItems(result);
          setListedItemsCookieId(trimmedCookieId);
          setListedItemsLoading(false);
        }
      } catch (loadError /* loadError 是本地商品读取失败原因，取消时不打扰使用者 */) {
        if (!controller.signal.aborted && !isCancelledError(loadError) && mountedRef.current && listedGenRef.current === gen) {
          setListedItems([]);
          setListedItemsLoading(false);
          setError(sourcingErrorMessage(loadError, '读取本地商品列表失败'));
        }
      }
    })();
  }, []);

  // runWrite 统一封装写入槽位占用、取消判定与 saving 收尾，具体请求与成功副作用由 action 提供。
  const runWrite = useCallback(/* 统一写入槽位占用与取消收尾。 */ async (
    action: (signal: AbortSignal) => Promise<void>,
    fallbackMessage: string,
  ): Promise<boolean> => /* 执行一次受防连击保护的写操作并返回是否成功。 */ {
    if (writeControllerRef.current !== null) return false;
    // controller 是本次写入的取消控制器，同时作为槽位占用凭证。
    const controller = new AbortController();
    writeControllerRef.current = controller;
    setSaving(true);
    setError('');
    try {
      await action(controller.signal);
      return !controller.signal.aborted && mountedRef.current;
    } catch (writeError /* writeError 是写入失败原因，取消时保持静默并返回 false */) {
      if (!controller.signal.aborted && !isCancelledError(writeError) && mountedRef.current) {
        setError(sourcingErrorMessage(writeError, fallbackMessage));
      }
      return false;
    } finally {
      if (writeControllerRef.current === controller) {
        writeControllerRef.current = null;
        if (mountedRef.current) setSaving(false);
      }
    }
  }, []);

  // createOffer 提交一条新货源；成功后递增刷新计数器重读列表。
  const handleCreateOffer = useCallback((input: CreateSourcingOfferInput): Promise<boolean> => runWrite(async signal => /* 写入一条货源并触发列表刷新。 */ {
    await createSourcingOffer(input, { signal });
    if (mountedRef.current) setReloadNonce(/* 当前刷新计数加一以触发重读。 */ /* 当前刷新计数加一。 */ nonce => nonce + 1);
  }, '创建货源失败'), [runWrite]);

  // setOfferStatus 归档或恢复货源；成功后用服务端返回对象替换本地列表中的对应项。
  const handleSetOfferStatus = useCallback((offerId: number, status: SourcingOfferStatus): Promise<boolean> => runWrite(async signal => /* 更新一条货源的启用或归档状态并替换列表项。 */ {
    // updated 是服务端确认后的货源对象。
    const updated = await updateSourcingOffer(offerId, { status }, { signal });
    if (!signal.aborted && mountedRef.current) {
      setOffers(current => current.map(/* item 是列表中待比对的货源条目。 */ item => (item.id === updated.id ? updated : item)));
    }
  }, '更新货源状态失败'), [runWrite]);

  // bindListing 绑定货源到闲鱼商品；成功后重读映射列表以反映 upsert 结果。
  const handleBindListing = useCallback((offerId: number, input: BindDropshipListingInput): Promise<boolean> => runWrite(/* 执行绑定货源请求并触发映射重读。 */ async signal => {
    await bindSourcingOfferListing(offerId, input, { signal });
    if (mountedRef.current) setReloadNonce(/* 当前刷新计数加一以重读映射。 */ /* 当前刷新计数加一。 */ nonce => nonce + 1);
  }, '绑定直发商品失败'), [runWrite]);

  // reload 递增刷新计数器，触发当前筛选下列表重读。
  const reload = useCallback(/* reloadCallback 触发列表重新读取。 */ (): void => {
    setReloadNonce(/* 当前刷新计数加一。 */ nonce => nonce + 1);
  }, []);

  // clearError 清空当前错误文案。
  const clearError = useCallback(/* clearErrorCallback 清空错误提示。 */ (): void => {
    setError('');
  }, []);

  return {
    providers, offers, listings, accounts, listedItems, listedItemsCookieId, listedItemsLoading,
    platformFilter, offerStatusFilter, loading, saving, error,
    setPlatformFilter, setOfferStatusFilter, loadListedItems,
    createOffer: handleCreateOffer, setOfferStatus: handleSetOfferStatus, bindListing: handleBindListing,
    reload, clearError,
  };
};

/** mergeTaskByFilter 把更新后的脱敏任务合并回列表；若当前筛选不包含其新状态则将其移除。 */
const mergeTaskByFilter = (
  current: ResaleDropshipTask[],
  updated: ResaleDropshipTask,
  statusFilter: DropshipStatusFilter,
): ResaleDropshipTask[] => {
  // exists 标记原列表是否包含该任务。
  const exists = current.some(/* item 是原列表中待比对的任务。 */ item => item.id === updated.id);
  if (statusFilter !== 'all' && updated.status !== statusFilter) {
    return current.filter(/* item 是非本次更新或保留在当前筛选内的任务。 */ item => item.id !== updated.id);
  }
  if (!exists) return current;
  return current.map(/* item 是原列表中逐条比对的任务。 */ item => (item.id === updated.id ? updated : item));
};

/**
 * useResaleDropship 管理直发待采购队列的脱敏列表、本地同步、审计详情与人工状态流转。
 * 详情明文只在显式 openDetail 后进入 state；切换任务、关闭弹窗、切换筛选、写入成功或卸载都会立即清空。
 */
export const useResaleDropship = (): ResaleDropshipHookResult => {
  // tasks 保存脱敏任务列表。
  const [tasks, setTasks] = useState<ResaleDropshipTask[]>([]);
  // offers 保存货源列表供关联查询上游链接。
  const [offers, setOffers] = useState<ResaleSourcingOffer[]>([]);
  // statusFilter 是任务状态筛选，默认全部。
  const [statusFilter, setStatusFilterState] = useState<DropshipStatusFilter>('all');
  // loading 标记任务列表读取状态。
  const [loading, setLoading] = useState(true);
  // syncing 标记本地订单同步是否在进行。
  const [syncing, setSyncing] = useState(false);
  // processingId 保存正在登记或核查的任务主键。
  const [processingId, setProcessingId] = useState<number | null>(null);
  // detail 保存当前弹窗展示的审计详情；null 表示未展示任何明文。
  const [detail, setDetail] = useState<ResaleDropshipTaskDetail | null>(null);
  // detailTaskId 保存当前详情会话关联的任务主键，供慢响应判别归属。
  const [detailTaskId, setDetailTaskId] = useState<number | null>(null);
  // detailLoading 标记详情读取是否正在进行。
  const [detailLoading, setDetailLoading] = useState(false);
  // detailError 保存详情读取失败原因。
  const [detailError, setDetailError] = useState('');
  // error 保存列表或写入失败原因。
  const [error, setError] = useState('');
  // lastSync 保存最近一次本地同步计数结果。
  const [lastSync, setLastSync] = useState<ResaleDropshipSyncResult | null>(null);
  // reloadNonce 是手动刷新任务列表的计数器。
  const [reloadNonce, setReloadNonce] = useState(0);
  // mountedRef 标记组件是否仍处于挂载状态。
  const mountedRef = useRef(true);
  // tasksGenRef 是任务列表读取代次。
  const tasksGenRef = useRef(0);
  // tasksControllerRef 保存当前在飞的任务列表读取控制器。
  const tasksControllerRef = useRef<AbortController | null>(null);
  // detailGenRef 是详情读取代次，确保 A 慢 B 快时 A 的迟到响应被丢弃。
  const detailGenRef = useRef(0);
  // detailControllerRef 保存当前在飞的详情请求控制器。
  const detailControllerRef = useRef<AbortController | null>(null);
  // detailTaskIdRef 同步记录当前详情会话的任务主键，供异步闭包同步读取。
  const detailTaskIdRef = useRef<number | null>(null);
  // writeControllerRef 保存当前在飞写入（同步/登记/核查共用）的控制器。
  const writeControllerRef = useRef<AbortController | null>(null);

  useEffect(() => /* 挂载时读取货源列表用于关联上游链接；卸载时中止全部请求并清空详情 */ {
    mountedRef.current = true;
    // offersController 取消挂载期货源读取。
    const offersController = new AbortController();
    void (async () => /* loadOffers 读取货源列表供详情弹窗与列表关联展示 */ {
      try {
        // result 是全部货源列表。
        const result = await fetchSourcingOffers(undefined, { signal: offersController.signal });
        if (!offersController.signal.aborted && mountedRef.current) setOffers(result);
      } catch (loadError /* loadError 是货源读取失败原因；不影响任务列表使用，降级为不显示外链关联 */) {
        if (!offersController.signal.aborted && !isCancelledError(loadError) && mountedRef.current) setOffers([]);
      }
    })();
    return () => /* 卸载清理：标记卸载、推进代次、中止全部请求并清空详情引用 */ {
      mountedRef.current = false;
      ++tasksGenRef.current;
      ++detailGenRef.current;
      detailTaskIdRef.current = null;
      tasksControllerRef.current?.abort();
      detailControllerRef.current?.abort();
      writeControllerRef.current?.abort();
      offersController.abort();
    };
  }, []);

  useEffect(() => /* 状态筛选或刷新计数变化时重新读取脱敏任务列表 */ {
    // gen 是本次任务列表读取代次。
    const gen = ++tasksGenRef.current;
    tasksControllerRef.current?.abort();
    // controller 是本次任务列表读取控制器。
    const controller = new AbortController();
    tasksControllerRef.current = controller;
    setLoading(true);
    void (async () => /* loadTasks 读取脱敏任务列表并只写入最新代次 */ {
      try {
        // result 是服务端返回的脱敏任务列表。
        const result = await fetchDropshipTasks(statusFilter, { signal: controller.signal });
        if (!controller.signal.aborted && mountedRef.current && tasksGenRef.current === gen) {
          setTasks(result);
          setError('');
        }
      } catch (loadError /* loadError 是任务列表读取失败原因，取消时保持静默 */) {
        if (!controller.signal.aborted && !isCancelledError(loadError) && mountedRef.current && tasksGenRef.current === gen) {
          setError(sourcingErrorMessage(loadError, '读取直发任务列表失败'));
        }
      } finally {
        if (mountedRef.current && tasksGenRef.current === gen) setLoading(false);
      }
    })();
  }, [statusFilter, reloadNonce]);

  // closeDetail 立即中止在飞详情请求并清空所有详情状态与任务归属记录。
  const closeDetail = useCallback(/* closeDetailCallback 关闭详情并立即释放明文引用。 */ (): void => {
    ++detailGenRef.current;
    detailTaskIdRef.current = null;
    detailControllerRef.current?.abort();
    detailControllerRef.current = null;
    setDetail(null);
    setDetailTaskId(null);
    setDetailLoading(false);
    setDetailError('');
  }, []);

  // handleSetStatusFilter 切换状态筛选时同步关闭详情，防止旧筛选的收件明文残留。
  const handleSetStatusFilter = useCallback(/* setStatusFilterCallback 更新任务状态筛选并关闭详情。 */ (next: DropshipStatusFilter): void => {
    closeDetail();
    setStatusFilterState(next);
  }, [closeDetail]);

  // openDetail 显式读取指定任务的收件详情；先清空旧明文再发起请求，慢响应不覆盖新任务。
  const openDetail = useCallback(/* openDetailCallback 发起一次带代次保护的详情读取。 */ (taskId: number): void => {
    ++detailGenRef.current;
    // gen 是本次详情请求的代次快照。
    const gen = detailGenRef.current;
    detailControllerRef.current?.abort();
    // controller 是本次详情请求的取消控制器。
    const controller = new AbortController();
    detailControllerRef.current = controller;
    detailTaskIdRef.current = taskId;
    setDetail(null);
    setDetailTaskId(taskId);
    setDetailLoading(true);
    setDetailError('');
    void (async () => /* loadDetail 等待详情响应并只写入当前任务与最新代次 */ {
      try {
        // result 是服务端返回并记录审计后的详情模型。
        const result = await fetchDropshipTaskDetail(taskId, { signal: controller.signal });
        if (!controller.signal.aborted && mountedRef.current && detailGenRef.current === gen && detailTaskIdRef.current === taskId) {
          setDetail(result);
          setDetailLoading(false);
        }
      } catch (loadError /* loadError 是详情读取失败原因，取消时保持静默 */) {
        if (!controller.signal.aborted && !isCancelledError(loadError) && mountedRef.current && detailGenRef.current === gen && detailTaskIdRef.current === taskId) {
          setDetailError(sourcingErrorMessage(loadError, '读取收件详情失败'));
          setDetailLoading(false);
        }
      }
    })();
  }, []);

  // handleSync 从本地订单幂等同步已付款订单到待采购队列；成功后递增刷新计数器重读列表。
  const handleSync = useCallback(/* handleSyncCallback 执行本地订单同步并刷新任务列表。 */ async (): Promise<ResaleDropshipSyncResult | null> => {
    if (writeControllerRef.current !== null) return null;
    // controller 是本次同步的取消控制器。
    const controller = new AbortController();
    writeControllerRef.current = controller;
    setSyncing(true);
    setError('');
    try {
      // result 是本次同步的扫描、新建与跳过计数。
      const result = await syncDropshipTasksFromOrders(DROPSHIP_SYNC_DEFAULT_LIMIT, { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current) {
        setLastSync(result);
        setReloadNonce(/* 当前刷新计数加一。 */ nonce => nonce + 1);
      }
      return result;
    } catch (syncError /* syncError 是本地同步失败原因，取消时保持静默 */) {
      if (!controller.signal.aborted && !isCancelledError(syncError) && mountedRef.current) {
        setError(sourcingErrorMessage(syncError, '从本地订单同步直发任务失败'));
      }
      return null;
    } finally {
      if (writeControllerRef.current === controller) {
        writeControllerRef.current = null;
        if (mountedRef.current) setSyncing(false);
      }
    }
  }, []);

  // runTaskWrite 统一封装任务写入的防连击、错误写入与成功后详情清理。
  const runTaskWrite = useCallback(/* 执行单任务状态写入并返回成败。 */ async (
    taskId: number,
    request: (signal: AbortSignal) => Promise<ResaleDropshipTask>,
    fallbackMessage: string,
  ): Promise<boolean> => {
    if (writeControllerRef.current !== null) return false;
    // controller 是本次写入的控制器。
    const controller = new AbortController();
    writeControllerRef.current = controller;
    setProcessingId(taskId);
    setError('');
    try {
      // updated 是服务端返回的更新后脱敏任务。
      const updated = await request(controller.signal);
      if (!controller.signal.aborted && mountedRef.current) {
        // 按最新状态筛选把更新后的任务合并回列表；若新状态不属于当前筛选则从列表移除。
        setTasks(current => /* 按当前筛选合并最新任务或将其移出当前筛选列表。 */ mergeTaskByFilter(current, updated, statusFilterRef.current));
        if (detailTaskIdRef.current === taskId) closeDetail();
        setReloadNonce(/* 当前刷新计数加一以重读任务。 */ /* 当前刷新计数加一。 */ nonce => nonce + 1);
      }
      return true;
    } catch (writeError /* writeError 是状态写入失败原因（含 409 冲突），写入 error 供弹窗展示 */) {
      if (!controller.signal.aborted && !isCancelledError(writeError) && mountedRef.current) {
        setError(sourcingErrorMessage(writeError, fallbackMessage));
      }
      return false;
    } finally {
      if (writeControllerRef.current === controller) {
        writeControllerRef.current = null;
        if (mountedRef.current) setProcessingId(null);
      }
    }
  }, [closeDetail]);

  // statusFilterRef 保存最新状态筛选引用，使列表合并闭包无需随筛选频繁重建回调。
  const statusFilterRef = useRef<DropshipStatusFilter>(statusFilter);
  statusFilterRef.current = statusFilter;

  // registerUpstream 人工登记上游采购单号；409 或非 pending_purchase 失败时保留弹窗输入并返回 false。
  const registerUpstream = useCallback(/* registerUpstreamCallback 登记上游单号并更新任务状态。 */ (
    taskId: number,
    upstreamOrderId: string,
    note?: string,
  ): Promise<boolean> => runTaskWrite(taskId, signal => /* 调用后端登记上游单号接口。 */ registerDropshipUpstreamOrder(taskId, upstreamOrderId, note, { signal }), '登记上游采购单号失败'), [runTaskWrite]);

  // reviewTask 人工核查、取消或恢复任务；原因必填校验在页面与后端双重把关。
  const reviewTask = useCallback(/* reviewTaskCallback 提交人工核查状态迁移。 */ (
    taskId: number,
    target: DropshipReviewTarget,
    reason: string,
  ): Promise<boolean> => runTaskWrite(taskId, signal => /* 调用后端核查状态迁移接口。 */ reviewDropshipTask(taskId, target, reason, { signal }), '更新任务核查状态失败'), [runTaskWrite]);

  // reload 触发当前状态筛选下的任务列表重读。
  const reload = useCallback(/* reloadCallback 递增刷新计数器重读任务。 */ (): void => {
    setReloadNonce(/* 当前刷新计数加一。 */ nonce => nonce + 1);
  }, []);

  // clearError 清空任务列表或写入错误横幅。
  const clearError = useCallback(/* clearErrorCallback 清空错误文案。 */ (): void => {
    setError('');
  }, []);

  return {
    tasks, offers, statusFilter, loading, syncing, processingId,
    detail, detailTaskId, detailLoading, detailError, error, lastSync,
    setStatusFilter: handleSetStatusFilter, syncFromLocalOrders: handleSync,
    openDetail, closeDetail, registerUpstream, reviewTask, reload, clearError,
  };
};
