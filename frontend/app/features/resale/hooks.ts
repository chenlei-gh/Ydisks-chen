import { useCallback, useEffect, useRef, useState } from 'react';
import {
  addResaleCandidate,
  addResaleInspection,
  addResaleReturn,
  adoptResaleListedItem,
  createPurchaseFromCandidate,
  createResaleDraft,
  createResalePurchase,
  deleteResaleCandidate,
  deleteResaleDraft,
  deleteResalePurchase,
  delistResaleDraft,
  getLatestResaleInspection,
  getResaleCostSettings,
  listResaleAccountOptions,
  listResaleCandidates,
  listResaleDrafts,
  listResaleInspections,
  listResaleListedItems,
  listResalePressures,
  listResalePurchases,
  listResaleRepriceEvents,
  listResaleReturns,
  listResaleSaleCandidates,
  listResaleSales,
  promoteSampleToCandidate,
  publishResaleDraft,
  recommendDraftCategory,
  registerResaleSale,
  repriceResaleDraft,
  repriceResaleListedItem,
  saveResaleCostSettings,
  screenResaleCandidate,
  screenResaleCandidatesBatch,
  searchResaleMarket,
  summarizeResaleProfits,
  updateResaleCandidateDecision,
  updateResaleCandidateResaleFloor,
  updateResaleDraft,
  updateResalePurchase,
} from './api';
import {
  RESALE_LISTED_ITEM_ADOPTION_CONFLICT,
  RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_HINT,
  RESALE_LISTED_ITEM_REPRICE_CIRCUIT_OPEN,
  RESALE_LISTED_ITEM_REPRICE_RATE_LIMITED,
  RESALE_REPRICE_EVENTS_DEFAULT_LIMIT,
} from './types';
import type {
  ResaleAccountOption,
  ResaleCandidate,
  ResaleCandidateDecision,
  ResaleCostSettings,
  ResaleCostSettingsDraft,
  ResaleDraft,
  ResaleDraftCategory,
  ResaleDraftDraft,
  ResaleInspection,
  ResaleInspectionDraft,
  ResaleListedItem,
  ResaleListedItemAdoptionDraft,
  ResaleListedItemAdoptionResult,
  ResaleListedItemRepriceResult,
  ResaleMarketSearchResult,
  ResalePressure,
  ResaleProfitSummary,
  ResalePurchase,
  ResalePurchaseDraft,
  ResalePurchaseStatus,
  ResaleRepriceEvent,
  ResaleRepriceResult,
  ResaleReturn,
  ResaleReturnDraft,
  ResaleSale,
  ResaleSaleCandidate,
  ResaleSaleDraft,
  ResaleScreeningEntry,
  ResaleScreeningResult,
} from './types';

// ResaleLedgerHookResult 描述采购台账页面需要的列表、筛选、变更和竞态状态。
export type ResaleLedgerHookResult = {
  /** purchases 是当前最新列表请求返回的采购单。 */
  purchases: ResalePurchase[];
  /** statusFilter 是当前生效的状态筛选值，空串表示全部状态。 */
  statusFilter: ResalePurchaseStatus | '';
  /** loading 表示列表请求是否正在等待。 */
  loading: boolean;
  /** saving 表示采购单变更请求是否正在等待。 */
  saving: boolean;
  /** error 是最近一次真实请求的用户可见错误。 */
  error: string;
  /** changeStatusFilter 切换状态筛选并重新加载列表。 */
  changeStatusFilter: (status: ResalePurchaseStatus | '') => Promise<void>;
  /** loadPurchases 取消旧列表请求并加载最新采购台账。 */
  loadPurchases: () => Promise<void>;
  /** savePurchase 创建或覆盖采购单并刷新列表。 */
  savePurchase: (id: number | null, draft: ResalePurchaseDraft) => Promise<void>;
  /** removePurchase 删除采购单并刷新列表。 */
  removePurchase: (id: number) => Promise<void>;
};

// ResaleCostSettingsHookResult 描述成本参数表单需要的读取、保存和错误状态。
export type ResaleCostSettingsHookResult = {
  /** settings 是服务端最近一次返回的成本参数。 */
  settings: ResaleCostSettings | null;
  /** loading 表示成本参数读取是否正在等待。 */
  loading: boolean;
  /** saving 表示成本参数保存是否正在等待。 */
  saving: boolean;
  /** error 是最近一次真实请求的用户可见错误。 */
  error: string;
  /** loadSettings 取消旧读取请求并加载最新成本参数。 */
  loadSettings: () => Promise<void>;
  /** persistSettings 保存成本参数并用服务端结果覆盖本地状态。 */
  persistSettings: (draft: ResaleCostSettingsDraft) => Promise<void>;
};

// isAbortError 只精确匹配共享契约层取消文案「请求已取消」，避免把「订单未付款或已取消，不能登记成交」等业务拒绝误判为用户取消而吞掉错误。
const isAbortError = (error: unknown): boolean => error instanceof Error && error.message === '请求已取消';

// ResaleMarketHookResult 描述手动行情搜索页面需要的账号选项、关键词输入、搜索结果与竞态状态。
export type ResaleMarketHookResult = {
  /** accounts 是当前用户可用的非敏感账号摘要，没有凭证的账号不可用于平台搜索。 */
  accounts: ResaleAccountOption[];
  /** accountId 是用户选定的搜索账号标识；空串表示尚未选择。 */
  accountId: string;
  /** keyword 是用户输入的搜索关键词；搜索只在用户明确点击时发起。 */
  keyword: string;
  /** result 是最近一次成功搜索落库后重新聚合的结果；尚未搜索时为 null。 */
  result: ResaleMarketSearchResult | null;
  /** loadingAccounts 表示账号选项读取是否正在等待。 */
  loadingAccounts: boolean;
  /** searching 表示平台搜索请求是否正在等待；同账号连续搜索由后端节流器限制间隔。 */
  searching: boolean;
  /** promoting 表示样本转候选请求是否正在等待；该动作不发起平台请求，但同一时刻仍只允许一个。 */
  promoting: boolean;
  /** error 是最近一次真实请求的用户可见错误。 */
  error: string;
  /** changeAccountId 记录用户选择的搜索账号，不发起任何请求。 */
  changeAccountId: (id: string) => void;
  /** changeKeyword 记录用户输入的关键词，不发起任何请求。 */
  changeKeyword: (keyword: string) => void;
  /** loadAccounts 取消旧读取请求并加载最新账号选项。 */
  loadAccounts: () => Promise<void>;
  /** search 用当前账号与关键词执行一次手动行情搜索；结果以服务端落库聚合为准。 */
  search: () => Promise<void>;
  /** promoteSample 把一条已落库样本录入选品池并返回新候选；样本主键恒为正数，不存在时服务端返回 404。 */
  promoteSample: (sampleId: number) => Promise<ResaleCandidate>;
};

// ResaleCandidatesHookResult 描述选品池页面需要的候选列表、录入、结论、筛选与删除状态。
export type ResaleCandidatesHookResult = {
  /** candidates 是当前最新列表请求返回的候选。 */
  candidates: ResaleCandidate[];
  /** screeningResults 保存各候选最近一次四层筛选的完整留痕，键为候选主键。 */
  screeningResults: Record<number, ResaleScreeningResult>;
  /** loading 表示候选列表请求是否正在等待。 */
  loading: boolean;
  /** saving 表示录入、结论、筛选或删除请求是否正在等待。 */
  saving: boolean;
  /** error 是最近一次真实请求的用户可见错误。 */
  error: string;
  /** loadCandidates 取消旧列表请求并加载最新候选。 */
  loadCandidates: () => Promise<void>;
  /** addCandidate 录入整段原文并刷新列表；解析降级仍属于成功录入。 */
  addCandidate: (rawText: string) => Promise<void>;
  /** changeDecision 记录候选结论并刷新列表；空串表示清空结论。 */
  changeDecision: (id: number, decision: ResaleCandidateDecision) => Promise<void>;
  /** removeCandidate 删除候选、清除其筛选留痕并刷新列表。 */
  removeCandidate: (id: number) => Promise<void>;
  /** screenCandidate 对候选执行四层筛选并刷新列表；留痕写入 screeningResults。 */
  screenCandidate: (id: number) => Promise<void>;
  /**
   * screenCandidatesBatch 对一批候选执行一次本地四层筛选并刷新列表；留痕按响应里的候选主键写入 screeningResults。
   * 响应已按日均毛利降序重排且不可比较条目置尾，因此留痕必须按 candidateId 对应，不得假设顺序与入参一致。
   * 候选列表顺序不会因批量筛选而改变；返回值就是排序结果，由页面另行展示。
   * 返回 null 表示本次调用被在飞守卫忽略（已有变更正在进行），不代表筛选失败。
   */
  screenCandidatesBatch: (ids: number[]) => Promise<ResaleScreeningEntry[] | null>;
  /** createPurchaseFromCandidate 由候选解析结果预填并创建采购单；全程零平台请求，底价由服务端冻结。 */
  createPurchaseFromCandidate: (id: number) => Promise<void>;
  /** saveResaleFloor 记录候选的人工回收底价并刷新列表；floorCents 为 0 表示清空底价，全程零平台请求。 */
  saveResaleFloor: (id: number, floorCents: number, source: string) => Promise<void>;
};

// useResaleLedger 集中管理采购台账请求的取消、最新代次和变更后唯一刷新。
export const useResaleLedger = (): ResaleLedgerHookResult => {
  // purchases 保存当前唯一有效列表请求返回的采购单数据。
  const [purchases, setPurchases] = useState<ResalePurchase[]>([]);
  // statusFilter 保存用户选择的状态筛选，切换时必须重新请求服务端而不是本地过滤。
  const [statusFilter, setStatusFilter] = useState<ResalePurchaseStatus | ''>('');
  // loading 表示首屏或刷新列表请求正在进行。
  const [loading, setLoading] = useState(true);
  // saving 表示创建、覆盖或删除操作正在进行，防止重复提交。
  const [saving, setSaving] = useState(false);
  // error 保存最近一次真实请求失败的用户可见错误。
  const [error, setError] = useState('');
  // listControllerRef 保存当前列表请求控制器，开始新列表请求时先取消旧请求。
  const listControllerRef = useRef<AbortController | null>(null);
  // actionControllerRef 保存当前变更请求控制器，卸载时统一取消。
  const actionControllerRef = useRef<AbortController | null>(null);
  // generationRef 标记最新请求代次，旧响应不能覆盖当前页面状态。
  const generationRef = useRef(0);
  // mountedRef 防止卸载后的异步 finally 修改 React 状态。
  const mountedRef = useRef(true);
  // statusFilterRef 保存最新筛选值，使加载回调无需依赖筛选状态即可读取当前值。
  const statusFilterRef = useRef<ResalePurchaseStatus | ''>('');
  // actionInFlightRef 记录变更请求是否正在进行；守卫不依赖渲染时机，同一事件循环内的连击也能被拦截。
  const actionInFlightRef = useRef(false);

  // loadPurchases 取消旧列表请求并只允许最新代次写入页面状态。
  const loadPurchases = useCallback(/* loadPurchasesCallback 只允许最新列表请求写入页面状态。 */ async (): Promise<void> => {
    // generation 保存本次列表请求的最新代次。
    const generation = ++generationRef.current;
    listControllerRef.current?.abort();
    // controller 控制本次列表请求的取消生命周期。
    const controller = new AbortController();
    listControllerRef.current = controller;
    if (mountedRef.current) {
      setLoading(true);
      setError('');
    }
    try {
      // result 保存本次列表请求返回的采购单数据。
      const result = await listResalePurchases(statusFilterRef.current, { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === generationRef.current) setPurchases(result);
    } catch (/* listError 是本次列表请求失败原因。 */ listError) {
      if (!isAbortError(listError) && mountedRef.current && generation === generationRef.current) {
        setError((listError as Error).message);
        throw listError;
      }
    } finally {
      if (mountedRef.current && generation === generationRef.current) setLoading(false);
    }
  }, []);

  // changeStatusFilter 记录新筛选值并触发一次受代次保护的服务端列表请求。
  const changeStatusFilter = useCallback(/* changeStatusFilterCallback 记录筛选并触发一次列表刷新。 */ async (status: ResalePurchaseStatus | ''): Promise<void> => {
    statusFilterRef.current = status;
    setStatusFilter(status);
    await loadPurchases();
  }, [loadPurchases]);

  // savePurchase 串行化采购单保存并在成功后刷新一次列表。
  const savePurchase = useCallback(/* savePurchaseCallback 串行化采购单保存并在成功后刷新一次列表。 */ async (id: number | null, draft: ResalePurchaseDraft): Promise<void> => {
    if (actionInFlightRef.current) return;
    actionInFlightRef.current = true;
    setSaving(true);
    setError('');
    listControllerRef.current?.abort();
    actionControllerRef.current?.abort();
    // controller 控制本次创建或覆盖请求的取消生命周期。
    const controller = new AbortController();
    actionControllerRef.current = controller;
    ++generationRef.current;
    try {
      try {
        if (id === null) await createResalePurchase(draft, { signal: controller.signal });
        else await updateResalePurchase(id, draft, { signal: controller.signal });
      } catch (/* saveError 是本次采购单保存请求失败原因。 */ saveError) {
        if (!isAbortError(saveError) && mountedRef.current) {
          setError((saveError as Error).message);
          throw saveError;
        }
        return;
      }
      if (!controller.signal.aborted && mountedRef.current) {
        try {
          await loadPurchases();
        } catch (/* refreshError 是保存成功后列表刷新失败原因。 */ refreshError) {
          if (!isAbortError(refreshError) && mountedRef.current) setError(`采购单已保存，但列表刷新失败：${(refreshError as Error).message}`);
        }
      }
    } finally {
      actionInFlightRef.current = false;
      if (mountedRef.current) setSaving(false);
    }
  }, [loadPurchases]);

  // removePurchase 串行化删除并在成功后刷新一次列表。
  const removePurchase = useCallback(/* removePurchaseCallback 串行化删除并在成功后刷新一次列表。 */ async (id: number): Promise<void> => {
    if (actionInFlightRef.current) return;
    actionInFlightRef.current = true;
    setSaving(true);
    setError('');
    listControllerRef.current?.abort();
    actionControllerRef.current?.abort();
    // controller 控制本次删除请求的取消生命周期。
    const controller = new AbortController();
    actionControllerRef.current = controller;
    ++generationRef.current;
    try {
      try {
        await deleteResalePurchase(id, { signal: controller.signal });
      } catch (/* removeError 是本次删除请求失败原因。 */ removeError) {
        if (!isAbortError(removeError) && mountedRef.current) {
          setError((removeError as Error).message);
          throw removeError;
        }
        return;
      }
      if (!controller.signal.aborted && mountedRef.current) {
        try {
          await loadPurchases();
        } catch (/* refreshError 是删除成功后列表刷新失败原因。 */ refreshError) {
          if (!isAbortError(refreshError) && mountedRef.current) setError(`采购单已删除，但列表刷新失败：${(refreshError as Error).message}`);
        }
      }
    } finally {
      actionInFlightRef.current = false;
      if (mountedRef.current) setSaving(false);
    }
  }, [loadPurchases]);

  useEffect(/* 当前副作用管理组件挂载状态，并在卸载时取消请求和推进代次。 */ () => {
    // mountedRef 在 effect 重新建立时恢复为可写状态，兼容 React StrictMode 的开发期模拟重挂载。
    mountedRef.current = true;
    return /* 当前清理函数释放所有请求控制器并推进代次。 */ () => {
      mountedRef.current = false;
      ++generationRef.current;
      listControllerRef.current?.abort();
      actionControllerRef.current?.abort();
    };
  }, []);

  return { purchases, statusFilter, loading, saving, error, changeStatusFilter, loadPurchases, savePurchase, removePurchase };
};

// useResaleCostSettings 集中管理成本参数的读取、保存与竞态保护；表单草稿由页面持有。
export const useResaleCostSettings = (): ResaleCostSettingsHookResult => {
  // settings 保存服务端最近一次返回的成本参数；null 表示尚未读取成功。
  const [settings, setSettings] = useState<ResaleCostSettings | null>(null);
  // loading 表示成本参数读取正在进行。
  const [loading, setLoading] = useState(true);
  // saving 表示成本参数保存正在进行，防止重复提交。
  const [saving, setSaving] = useState(false);
  // error 保存最近一次真实请求失败的用户可见错误。
  const [error, setError] = useState('');
  // loadControllerRef 保存当前读取请求控制器，重新读取时先取消旧请求。
  const loadControllerRef = useRef<AbortController | null>(null);
  // saveControllerRef 保存当前保存请求控制器，卸载时统一取消。
  const saveControllerRef = useRef<AbortController | null>(null);
  // generationRef 标记最新请求代次，旧响应不能覆盖当前表单状态。
  const generationRef = useRef(0);
  // mountedRef 防止卸载后的异步 finally 修改 React 状态。
  const mountedRef = useRef(true);
  // saveInFlightRef 记录成本参数保存是否正在进行；守卫不依赖渲染时机，同一事件循环内的连击也能被拦截。
  const saveInFlightRef = useRef(false);

  // loadSettings 取消旧读取请求并只允许最新代次写入成本参数。
  const loadSettings = useCallback(/* loadSettingsCallback 只允许最新读取请求写入成本参数。 */ async (): Promise<void> => {
    // generation 保存本次读取请求的最新代次。
    const generation = ++generationRef.current;
    loadControllerRef.current?.abort();
    // controller 控制本次读取请求的取消生命周期。
    const controller = new AbortController();
    loadControllerRef.current = controller;
    if (mountedRef.current) {
      setLoading(true);
      setError('');
    }
    try {
      // result 保存本次读取返回的成本参数。
      const result = await getResaleCostSettings({ signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === generationRef.current) setSettings(result);
    } catch (/* loadError 是本次成本参数读取失败原因。 */ loadError) {
      if (!isAbortError(loadError) && mountedRef.current && generation === generationRef.current) {
        setError((loadError as Error).message);
        throw loadError;
      }
    } finally {
      if (mountedRef.current && generation === generationRef.current) setLoading(false);
    }
  }, []);

  // persistSettings 保存成本参数并用服务端结果覆盖本地状态，避免页面继续展示未生效的旧值。
  const persistSettings = useCallback(/* persistSettingsCallback 保存成本参数并以服务端结果为准。 */ async (draft: ResaleCostSettingsDraft): Promise<void> => {
    if (saveInFlightRef.current) return;
    saveInFlightRef.current = true;
    setSaving(true);
    setError('');
    loadControllerRef.current?.abort();
    saveControllerRef.current?.abort();
    // controller 控制本次保存请求的取消生命周期。
    const controller = new AbortController();
    saveControllerRef.current = controller;
    ++generationRef.current;
    try {
      // saved 保存服务端写入后的成本参数。
      const saved = await saveResaleCostSettings(draft, { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current) setSettings(saved);
    } catch (/* saveError 是本次成本参数保存失败原因。 */ saveError) {
      if (!isAbortError(saveError) && mountedRef.current) {
        setError((saveError as Error).message);
        throw saveError;
      }
    } finally {
      saveInFlightRef.current = false;
      if (mountedRef.current) setSaving(false);
    }
  }, []);

  useEffect(/* 当前副作用管理组件挂载状态，并在卸载时取消请求和推进代次。 */ () => {
    // mountedRef 在 effect 重新建立时恢复为可写状态，兼容 React StrictMode 的开发期模拟重挂载。
    mountedRef.current = true;
    return /* 当前清理函数释放所有请求控制器并推进代次。 */ () => {
      mountedRef.current = false;
      ++generationRef.current;
      loadControllerRef.current?.abort();
      saveControllerRef.current?.abort();
    };
  }, []);

  return { settings, loading, saving, error, loadSettings, persistSettings };
};

// useResaleMarket 集中管理手动行情搜索的账号选项读取与单次搜索请求；搜索只在用户明确触发时发起，页面不得自动轮询。
export const useResaleMarket = (): ResaleMarketHookResult => {
  // accounts 保存当前用户可用的非敏感账号摘要；凭证由服务端持有，页面永远拿不到。
  const [accounts, setAccounts] = useState<ResaleAccountOption[]>([]);
  // accountId 保存用户选定的搜索账号标识；空串表示尚未选择，页面不代为猜测。
  const [accountId, setAccountId] = useState('');
  // keyword 保存用户输入的搜索关键词；输入本身不触发任何平台请求。
  const [keyword, setKeyword] = useState('');
  // result 保存最近一次成功搜索落库后重新聚合的结果；null 表示尚未搜索或搜索已失败。
  const [result, setResult] = useState<ResaleMarketSearchResult | null>(null);
  // loadingAccounts 表示账号选项读取正在进行。
  const [loadingAccounts, setLoadingAccounts] = useState(true);
  // searching 表示平台搜索请求正在进行，防止用户重复点击造成额外平台请求。
  const [searching, setSearching] = useState(false);
  // promoting 表示样本转候选请求正在进行；该请求不触碰平台，但重复提交会建出重复候选，因此同样需要禁用入口。
  const [promoting, setPromoting] = useState(false);
  // error 保存最近一次真实请求失败的用户可见错误。
  const [error, setError] = useState('');
  // accountsControllerRef 保存当前账号读取控制器，重新读取时先取消旧请求。
  const accountsControllerRef = useRef<AbortController | null>(null);
  // searchControllerRef 保存当前搜索请求控制器，卸载时统一取消；同一时刻最多一个在飞搜索。
  const searchControllerRef = useRef<AbortController | null>(null);
  // promoteControllerRef 保存当前样本转候选请求控制器，卸载时统一取消。
  const promoteControllerRef = useRef<AbortController | null>(null);
  // accountsGenerationRef 标记账号读取的最新代次；账号读取允许多次并发，旧响应不能覆盖最新选项。
  const accountsGenerationRef = useRef(0);
  // mountedRef 防止卸载后的异步回调修改 React 状态。
  const mountedRef = useRef(true);
  // searchInFlightRef 记录搜索请求是否正在进行；守卫不依赖渲染时机，同一事件循环内的连点也能被拦截。
  const searchInFlightRef = useRef(false);
  // promoteInFlightRef 记录样本转候选请求是否正在进行；与搜索守卫分开，两类动作互不阻塞。
  const promoteInFlightRef = useRef(false);
  // accountIdRef 与 keywordRef 保存最新输入，使搜索回调无需依赖输入状态即可读取当前值。
  const accountIdRef = useRef('');
  // keywordRef 保存最新关键词输入，避免搜索回调因输入变化而反复重建。
  const keywordRef = useRef('');

  // loadAccounts 取消旧读取请求并只允许最新代次写入账号选项。
  const loadAccounts = useCallback(/* loadAccountsCallback 只允许最新读取请求写入账号选项。 */ async (): Promise<void> => {
    // generation 保存本次账号读取的最新代次。
    const generation = ++accountsGenerationRef.current;
    accountsControllerRef.current?.abort();
    // controller 控制本次账号读取请求的取消生命周期。
    const controller = new AbortController();
    accountsControllerRef.current = controller;
    if (mountedRef.current) {
      setLoadingAccounts(true);
      setError('');
    }
    try {
      // options 保存本次读取返回的账号选项。
      const options = await listResaleAccountOptions({ signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === accountsGenerationRef.current) setAccounts(options);
    } catch (/* accountsError 是本次账号读取失败原因。 */ accountsError) {
      if (!isAbortError(accountsError) && mountedRef.current && generation === accountsGenerationRef.current) {
        setError((accountsError as Error).message);
        throw accountsError;
      }
    } finally {
      if (mountedRef.current && generation === accountsGenerationRef.current) setLoadingAccounts(false);
    }
  }, []);

  // changeAccountId 记录用户选择的搜索账号；纯本地输入，不发起任何请求。
  const changeAccountId = useCallback(/* changeAccountIdCallback 仅记录账号选择。 */ (id: string): void => {
    accountIdRef.current = id;
    setAccountId(id);
  }, []);

  // changeKeyword 记录用户输入的关键词；纯本地输入，不发起任何请求。
  const changeKeyword = useCallback(/* changeKeywordCallback 仅记录关键词输入。 */ (next: string): void => {
    keywordRef.current = next;
    setKeyword(next);
  }, []);

  // search 执行一次手动行情搜索；在飞守卫保证同一时刻最多一个平台请求（平台频率约束要求从源头限流，不能靠取消已发出的请求），
  // 因此不存在并发搜索需要代次保护；晚到响应只能来自卸载，由取消信号与挂载标记共同拦住。
  const search = useCallback(/* searchCallback 执行一次手动行情搜索并写回服务端聚合结果。 */ async (): Promise<void> => {
    if (searchInFlightRef.current) return;
    searchInFlightRef.current = true;
    setSearching(true);
    setError('');
    // controller 控制本次搜索请求的取消生命周期；搜索参数在发起时读取最新输入，在飞期间输入变化不影响本次请求。
    const controller = new AbortController();
    searchControllerRef.current = controller;
    try {
      // searchResult 保存服务端落库后重新聚合的搜索结果。
      const searchResult = await searchResaleMarket(accountIdRef.current, keywordRef.current, { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current) setResult(searchResult);
    } catch (/* searchError 是本次行情搜索失败原因。 */ searchError) {
      if (!isAbortError(searchError) && mountedRef.current) {
        setError((searchError as Error).message);
        throw searchError;
      }
    } finally {
      searchInFlightRef.current = false;
      if (mountedRef.current) setSearching(false);
    }
  }, []);

  // promoteSample 把一条已落库样本录入选品池；样本主键恒为正数，样本不存在或不属于当前用户时服务端返回 404。
  // 本动作不发起任何平台请求，因此不需要搜索那样的频率守卫；但同一时刻仍只允许一个在飞请求，避免连点建出重复候选。
  // 结果只作为返回值交给页面，不写入本页状态，因此不存在旧响应覆盖新结果的问题；卸载由取消信号与挂载标记共同拦住。
  const promoteSample = useCallback(/* promoteSampleCallback 录入一条样本为候选并返回服务端结果。 */ async (sampleId: number): Promise<ResaleCandidate> => {
    if (promoteInFlightRef.current) throw new Error('正在录入候选池，请稍候');
    promoteInFlightRef.current = true;
    if (mountedRef.current) {
      setPromoting(true);
      setError('');
    }
    // controller 控制本次转候选请求的取消生命周期。
    const controller = new AbortController();
    promoteControllerRef.current = controller;
    try {
      // candidate 是服务端解析后返回的新候选；解析降级不是失败，降级原因写在候选 notes 里。
      return await promoteSampleToCandidate(sampleId, { signal: controller.signal });
    } catch (/* promoteError 是本次样本转候选失败原因。 */ promoteError) {
      if (!isAbortError(promoteError) && mountedRef.current) setError((promoteError as Error).message);
      throw promoteError;
    } finally {
      promoteInFlightRef.current = false;
      if (mountedRef.current) setPromoting(false);
    }
  }, []);

  useEffect(/* 当前副作用管理组件挂载状态，并在卸载时取消请求和推进代次。 */ () => {
    // mountedRef 在 effect 重新建立时恢复为可写状态，兼容 React StrictMode 的开发期模拟重挂载。
    mountedRef.current = true;
    return /* 当前清理函数释放所有请求控制器并推进账号读取代次。 */ () => {
      mountedRef.current = false;
      ++accountsGenerationRef.current;
      accountsControllerRef.current?.abort();
      searchControllerRef.current?.abort();
      promoteControllerRef.current?.abort();
    };
  }, []);

  return { accounts, accountId, keyword, result, loadingAccounts, searching, promoting, error, changeAccountId, changeKeyword, loadAccounts, search, promoteSample };
};

// useResaleCandidates 集中管理选品池请求的取消、最新代次与变更后唯一刷新；筛选留痕与列表分开保存。
export const useResaleCandidates = (): ResaleCandidatesHookResult => {
  // candidates 保存当前唯一有效列表请求返回的候选。
  const [candidates, setCandidates] = useState<ResaleCandidate[]>([]);
  // screeningResults 保存各候选最近一次筛选留痕；仅在用户明确筛选后写入，列表刷新不会清空。
  const [screeningResults, setScreeningResults] = useState<Record<number, ResaleScreeningResult>>({});
  // loading 表示首屏或刷新列表请求正在进行。
  const [loading, setLoading] = useState(true);
  // saving 表示录入、结论、筛选或删除请求正在进行，防止重复提交。
  const [saving, setSaving] = useState(false);
  // error 保存最近一次真实请求失败的用户可见错误。
  const [error, setError] = useState('');
  // listControllerRef 保存当前列表请求控制器，开始新列表请求时先取消旧请求。
  const listControllerRef = useRef<AbortController | null>(null);
  // actionControllerRef 保存当前变更请求控制器，卸载时统一取消。
  const actionControllerRef = useRef<AbortController | null>(null);
  // generationRef 标记最新请求代次，旧响应不能覆盖当前页面状态。
  const generationRef = useRef(0);
  // mountedRef 防止卸载后的异步 finally 修改 React 状态。
  const mountedRef = useRef(true);
  // actionInFlightRef 记录变更请求是否正在进行；守卫不依赖渲染时机，同一事件循环内的连击也能被拦截。
  const actionInFlightRef = useRef(false);

  // loadCandidates 取消旧列表请求并只允许最新代次写入页面状态。
  const loadCandidates = useCallback(/* loadCandidatesCallback 只允许最新列表请求写入页面状态。 */ async (): Promise<void> => {
    // generation 保存本次列表请求的最新代次。
    const generation = ++generationRef.current;
    listControllerRef.current?.abort();
    // controller 控制本次列表请求的取消生命周期。
    const controller = new AbortController();
    listControllerRef.current = controller;
    if (mountedRef.current) {
      setLoading(true);
      setError('');
    }
    try {
      // result 保存本次列表请求返回的候选。
      const result = await listResaleCandidates({ signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === generationRef.current) setCandidates(result);
    } catch (/* listError 是本次列表请求失败原因。 */ listError) {
      if (!isAbortError(listError) && mountedRef.current && generation === generationRef.current) {
        setError((listError as Error).message);
        throw listError;
      }
    } finally {
      if (mountedRef.current && generation === generationRef.current) setLoading(false);
    }
  }, []);

  // runCandidateAction 串行化一次候选变更并在成功后刷新一次列表；刷新失败保留变更成功语义并给出可读提示。
  const runCandidateAction = useCallback(/* runCandidateActionCallback 执行一次候选变更并在成功后刷新列表。 */ async (
    action: /* action 是本次要执行的候选变更请求。 */ (signal: AbortSignal) => Promise<void>,
    failureLabel: /* failureLabel 是变更成功后刷新失败时使用的可读前缀。 */ string,
  ): Promise<void> => {
    if (actionInFlightRef.current) return;
    actionInFlightRef.current = true;
    setSaving(true);
    setError('');
    listControllerRef.current?.abort();
    actionControllerRef.current?.abort();
    // controller 控制本次变更请求的取消生命周期。
    const controller = new AbortController();
    actionControllerRef.current = controller;
    ++generationRef.current;
    try {
      try {
        await action(controller.signal);
      } catch (/* actionError 是本次候选变更失败原因。 */ actionError) {
        if (!isAbortError(actionError) && mountedRef.current) {
          setError((actionError as Error).message);
          throw actionError;
        }
        return;
      }
      if (!controller.signal.aborted && mountedRef.current) {
        try {
          await loadCandidates();
        } catch (/* refreshError 是变更成功后列表刷新失败原因。 */ refreshError) {
          if (!isAbortError(refreshError) && mountedRef.current) setError(`${failureLabel}，但列表刷新失败：${(refreshError as Error).message}`);
        }
      }
    } finally {
      actionInFlightRef.current = false;
      if (mountedRef.current) setSaving(false);
    }
  }, [loadCandidates]);

  // addCandidate 录入整段原文并刷新列表；解析降级仍属于成功录入，降级原因在候选 notes 里。
  const addCandidate = useCallback(/* addCandidateCallback 录入候选并刷新列表。 */ async (rawText: string): Promise<void> => {
    await runCandidateAction(/* addAction 提交原文并丢弃服务端返回的候选，由列表刷新统一呈现。 */ async signal => {
      await addResaleCandidate(rawText, { signal });
    }, '候选已录入');
  }, [runCandidateAction]);

  // changeDecision 记录候选结论并刷新列表；空串表示清空结论。
  const changeDecision = useCallback(/* changeDecisionCallback 记录结论并刷新列表。 */ async (id: number, decision: ResaleCandidateDecision): Promise<void> => {
    await runCandidateAction(/* decisionAction 按候选主键提交结论。 */ async signal => {
      await updateResaleCandidateDecision(id, decision, { signal });
    }, '结论已保存');
  }, [runCandidateAction]);

  // saveResaleFloor 记录候选的人工回收底价并刷新列表；底价不参与任何定价或筛选判定，录入后筛选结论保持不变。
  const saveResaleFloor = useCallback(/* saveResaleFloorCallback 记录回收底价并刷新列表。 */ async (id: number, floorCents: number, source: string): Promise<void> => {
    await runCandidateAction(/* floorAction 按候选主键提交回收底价与来源说明；服务端会裁剪超长来源说明，列表刷新呈现最终值。 */ async signal => {
      await updateResaleCandidateResaleFloor(id, floorCents, source, { signal });
    }, '回收底价已保存');
  }, [runCandidateAction]);

  // removeCandidate 删除候选并清除其筛选留痕，避免已删除候选的留痕残留。
  const removeCandidate = useCallback(/* removeCandidateCallback 删除候选、清除留痕并刷新列表。 */ async (id: number): Promise<void> => {
    await runCandidateAction(/* removeAction 按候选主键发起删除请求。 */ async signal => {
      await deleteResaleCandidate(id, { signal });
      if (!signal.aborted && mountedRef.current) {
        setScreeningResults(/* current 是删除前的筛选留痕映射。 */ current => {
          // next 是去掉当前候选留痕后的新映射；原映射不可变，避免影响其他候选。
          const next = { ...current };
          delete next[id];
          return next;
        });
      }
    }, '候选已删除');
  }, [runCandidateAction]);

  // screenCandidate 执行四层筛选并刷新列表；留痕仅在请求成功且未取消时写入。
  const screenCandidate = useCallback(/* screenCandidateCallback 执行筛选、写回留痕并刷新列表。 */ async (id: number): Promise<void> => {
    await runCandidateAction(/* screenAction 执行筛选并写回留痕。 */ async signal => {
      // screening 是本次筛选返回的四层完整留痕。
      const screening = await screenResaleCandidate(id, { signal });
      if (!signal.aborted && mountedRef.current) {
        setScreeningResults(/* current 是写入前的筛选留痕映射。 */ current => ({ ...current, [id]: screening }));
      }
    }, '筛选已完成');
  }, [runCandidateAction]);

  // screenCandidatesBatch 对一批候选执行一次本地筛选并写回留痕；逐条写入是因为响应顺序已按日均毛利重排，不能按位置对应。
  const screenCandidatesBatch = useCallback(/* screenCandidatesBatchCallback 执行批量筛选、按主键写回留痕并返回排序结果。 */ async (ids: number[]): Promise<ResaleScreeningEntry[] | null> => {
    // ranked 保存本次批量筛选的排序结果；被在飞守卫拦下或请求被取消时保持 null，调用方据此区分「被忽略」与「真失败」。
    let ranked: ResaleScreeningEntry[] | null = null;
    await runCandidateAction(/* batchScreenAction 提交主键列表并按响应里的候选主键写回留痕。 */ async signal => {
      // entries 是按日均毛利降序重排后的带主键筛选结论；不可比较条目已置尾。
      const entries = await screenResaleCandidatesBatch(ids, { signal });
      if (!signal.aborted && mountedRef.current) {
        setScreeningResults(/* current 是写入前的筛选留痕映射。 */ current => {
          // next 是并入本次批量留痕后的新映射；原映射不可变，避免影响未参与本次批量的候选。
          const next = { ...current };
          for (const /* entry 是本次批量响应中的单条筛选结论；写回时按候选主键定位，不依赖响应顺序。 */ entry of entries) next[entry.candidateId] = entry.result;
          return next;
        });
        ranked = entries;
      }
    }, '批量筛选已完成');
    return ranked;
  }, [runCandidateAction]);

  // createPurchaseFromCandidateAction 由候选解析结果预填并创建采购单；本地回调不与同名 API 函数重名，避免递归调用自身。
  const createPurchaseFromCandidateAction = useCallback(/* createPurchaseCallback 创建采购单并刷新候选列表。 */ async (id: number): Promise<void> => {
    await runCandidateAction(/* purchaseAction 按候选主键发起转采购请求且不携带覆盖值，全部采用候选预填值。 */ async signal => {
      await createPurchaseFromCandidate(id, undefined, { signal });
    }, '采购单已创建');
  }, [runCandidateAction]);

  useEffect(/* 当前副作用管理组件挂载状态，并在卸载时取消请求和推进代次。 */ () => {
    // mountedRef 在 effect 重新建立时恢复为可写状态，兼容 React StrictMode 的开发期模拟重挂载。
    mountedRef.current = true;
    return /* 当前清理函数释放所有请求控制器并推进代次。 */ () => {
      mountedRef.current = false;
      ++generationRef.current;
      listControllerRef.current?.abort();
      actionControllerRef.current?.abort();
    };
  }, []);

  return { candidates, screeningResults, loading, saving, error, loadCandidates, addCandidate, changeDecision, removeCandidate, screenCandidate, screenCandidatesBatch, createPurchaseFromCandidate: createPurchaseFromCandidateAction, saveResaleFloor };
};

// ResaleInspectionsHookResult 描述验货页面需要的采购单选择、记录列表、追加与竞态状态。
export type ResaleInspectionsHookResult = {
  /** purchases 是当前用户的采购台账，仅用于选择被验货的采购单；该读取不发起任何平台请求。 */
  purchases: ResalePurchase[];
  /** purchaseId 是使用者选定的被验货采购单主键；null 表示尚未选择。 */
  purchaseId: number | null;
  /** inspections 是选定采购单名下的全部验货记录，按写入顺序排列，最新的排在最后。 */
  inspections: ResaleInspection[];
  /** loading 表示采购台账或验货记录读取是否正在等待。 */
  loading: boolean;
  /** saving 表示追加验货记录请求是否正在等待。 */
  saving: boolean;
  /** error 是最近一次真实请求的用户可见错误。 */
  error: string;
  /** loadPurchases 取消旧读取请求并加载最新采购台账。 */
  loadPurchases: () => Promise<void>;
  /** changePurchaseId 切换被验货的采购单并重新读取其验货记录；null 表示清空选择并清空记录列表。 */
  changePurchaseId: (id: number | null) => Promise<void>;
  /** loadInspections 取消旧读取请求并加载选定采购单的验货记录；未选择采购单时只清空列表。 */
  loadInspections: () => Promise<void>;
  /** addInspection 为选定采购单追加一条验货记录并刷新列表；未选择采购单时拒绝提交并抛出可读错误。 */
  addInspection: (draft: ResaleInspectionDraft) => Promise<void>;
};

// useResaleInspections 集中管理验货记录请求的取消、最新代次与变更后唯一刷新；验货是追加式事实记录，因此没有更新与删除。
export const useResaleInspections = (): ResaleInspectionsHookResult => {
  // purchases 保存用于选择被验货对象的采购台账。
  const [purchases, setPurchases] = useState<ResalePurchase[]>([]);
  // purchaseId 保存使用者选定的被验货采购单主键；null 表示尚未选择。
  const [purchaseId, setPurchaseId] = useState<number | null>(null);
  // inspections 保存选定采购单名下的验货记录，按写入顺序排列。
  const [inspections, setInspections] = useState<ResaleInspection[]>([]);
  // loading 表示采购台账或验货记录读取正在进行。
  const [loading, setLoading] = useState(true);
  // saving 表示追加验货记录请求正在进行，防止重复提交。
  const [saving, setSaving] = useState(false);
  // error 保存最近一次真实请求失败的用户可见错误。
  const [error, setError] = useState('');
  // purchasesControllerRef 保存当前采购台账读取控制器，重新读取时先取消旧请求。
  const purchasesControllerRef = useRef<AbortController | null>(null);
  // listControllerRef 保存当前验货记录列表请求控制器，开始新列表请求时先取消旧请求。
  const listControllerRef = useRef<AbortController | null>(null);
  // actionControllerRef 保存当前追加请求控制器，卸载时统一取消。
  const actionControllerRef = useRef<AbortController | null>(null);
  // purchasesGenerationRef 标记采购台账读取的最新代次，旧响应不能覆盖最新台账。
  const purchasesGenerationRef = useRef(0);
  // generationRef 标记验货记录请求的最新代次，旧响应不能覆盖当前页面状态。
  const generationRef = useRef(0);
  // mountedRef 防止卸载后的异步回调修改 React 状态。
  const mountedRef = useRef(true);
  // purchaseIdRef 保存最新选定的采购单主键，使读取与追加回调无需依赖状态即可读取当前值。
  const purchaseIdRef = useRef<number | null>(null);
  // actionInFlightRef 记录追加请求是否正在进行；守卫不依赖渲染时机，同一事件循环内的连击也能被拦截。
  const actionInFlightRef = useRef(false);

  // loadPurchases 取消旧读取请求并只允许最新代次写入采购台账。
  const loadPurchases = useCallback(/* loadPurchasesCallback 只允许最新读取请求写入采购台账。 */ async (): Promise<void> => {
    // generation 保存本次台账读取的最新代次。
    const generation = ++purchasesGenerationRef.current;
    purchasesControllerRef.current?.abort();
    // controller 控制本次台账读取请求的取消生命周期。
    const controller = new AbortController();
    purchasesControllerRef.current = controller;
    if (mountedRef.current) {
      setLoading(true);
      setError('');
    }
    try {
      // result 保存本次读取返回的采购台账；空串状态表示读取全部状态。
      const result = await listResalePurchases('', { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === purchasesGenerationRef.current) setPurchases(result);
    } catch (/* purchasesError 是本次采购台账读取失败原因。 */ purchasesError) {
      if (!isAbortError(purchasesError) && mountedRef.current && generation === purchasesGenerationRef.current) {
        setError((purchasesError as Error).message);
        throw purchasesError;
      }
    } finally {
      if (mountedRef.current && generation === purchasesGenerationRef.current) setLoading(false);
    }
  }, []);

  // loadInspections 取消旧列表请求并只允许最新代次写入验货记录；未选择采购单时只清空列表而不发起请求。
  const loadInspections = useCallback(/* loadInspectionsCallback 只允许最新列表请求写入验货记录。 */ async (): Promise<void> => {
    // generation 保存本次列表请求的最新代次。
    const generation = ++generationRef.current;
    listControllerRef.current?.abort();
    // currentPurchaseId 是发起请求时选定的采购单主键；在飞期间切换选择由代次保护丢弃旧响应。
    const currentPurchaseId = purchaseIdRef.current;
    if (currentPurchaseId === null) {
      if (mountedRef.current) {
        setInspections([]);
        setLoading(false);
      }
      return;
    }
    // controller 控制本次列表请求的取消生命周期。
    const controller = new AbortController();
    listControllerRef.current = controller;
    if (mountedRef.current) {
      setLoading(true);
      setError('');
    }
    try {
      // result 保存本次列表请求返回的验货记录。
      const result = await listResaleInspections(currentPurchaseId, { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === generationRef.current) setInspections(result);
    } catch (/* listError 是本次验货记录列表请求失败原因。 */ listError) {
      if (!isAbortError(listError) && mountedRef.current && generation === generationRef.current) {
        setError((listError as Error).message);
        throw listError;
      }
    } finally {
      if (mountedRef.current && generation === generationRef.current) setLoading(false);
    }
  }, []);

  // changePurchaseId 记录新选定的采购单并触发一次受代次保护的验货记录读取。
  const changePurchaseId = useCallback(/* changePurchaseIdCallback 记录选择并触发一次验货记录刷新。 */ async (id: number | null): Promise<void> => {
    purchaseIdRef.current = id;
    setPurchaseId(id);
    await loadInspections();
  }, [loadInspections]);

  // addInspection 串行化追加验货记录并在成功后刷新一次列表；未选择采购单时拒绝提交。
  const addInspection = useCallback(/* addInspectionCallback 串行化追加验货记录并在成功后刷新列表。 */ async (draft: ResaleInspectionDraft): Promise<void> => {
    if (actionInFlightRef.current) return;
    // currentPurchaseId 是发起追加时选定的采购单主键；没有选择时不允许凭空写一条验货记录。
    const currentPurchaseId = purchaseIdRef.current;
    if (currentPurchaseId === null) {
      if (mountedRef.current) setError('请先选择要验货的采购单');
      throw new Error('请先选择要验货的采购单');
    }
    actionInFlightRef.current = true;
    setSaving(true);
    setError('');
    listControllerRef.current?.abort();
    actionControllerRef.current?.abort();
    // controller 控制本次追加请求的取消生命周期。
    const controller = new AbortController();
    actionControllerRef.current = controller;
    ++generationRef.current;
    try {
      try {
        await addResaleInspection(currentPurchaseId, draft, { signal: controller.signal });
      } catch (/* actionError 是本次追加验货记录失败原因。 */ actionError) {
        if (!isAbortError(actionError) && mountedRef.current) {
          setError((actionError as Error).message);
          throw actionError;
        }
        return;
      }
      if (!controller.signal.aborted && mountedRef.current) {
        try {
          await loadInspections();
        } catch (/* refreshError 是追加成功后列表刷新失败原因。 */ refreshError) {
          if (!isAbortError(refreshError) && mountedRef.current) setError(`验货记录已保存，但列表刷新失败：${(refreshError as Error).message}`);
        }
      }
    } finally {
      actionInFlightRef.current = false;
      if (mountedRef.current) setSaving(false);
    }
  }, [loadInspections]);

  useEffect(/* 当前副作用管理组件挂载状态，并在卸载时取消请求和推进代次。 */ () => {
    // mountedRef 在 effect 重新建立时恢复为可写状态，兼容 React StrictMode 的开发期模拟重挂载。
    mountedRef.current = true;
    return /* 当前清理函数释放所有请求控制器并推进代次。 */ () => {
      mountedRef.current = false;
      ++purchasesGenerationRef.current;
      ++generationRef.current;
      purchasesControllerRef.current?.abort();
      listControllerRef.current?.abort();
      actionControllerRef.current?.abort();
    };
  }, []);

  return { purchases, purchaseId, inspections, loading, saving, error, loadPurchases, changePurchaseId, loadInspections, addInspection };
};

// ResaleDraftsHookResult 描述上架草稿页面需要的列表、可选数据、门禁读数、变更、发布、下架与类目推荐状态。
export type ResaleDraftsHookResult = {
  /** drafts 是当前最新列表请求返回的上架草稿，按创建时间倒序排列。 */
  drafts: ResaleDraft[];
  /** purchases 是当前用户的采购台账，仅用于选择要生成草稿的采购单；该读取不发起任何平台请求。 */
  purchases: ResalePurchase[];
  /** accounts 是可用于上架的账号摘要，没有凭证的账号不可选；页面永远拿不到凭证本身。 */
  accounts: ResaleAccountOption[];
  /** latestInspection 是门禁读数对应的最新一条验货记录；null 表示尚无记录或采购单不存在，两者都不等于已通过。 */
  latestInspection: ResaleInspection | null;
  /** latestInspectionPurchaseId 是当前门禁读数所属的采购单主键；null 表示尚未读取过门禁。 */
  latestInspectionPurchaseId: number | null;
  /** loading 表示草稿列表读取是否正在等待。 */
  loading: boolean;
  /** loadingOptions 表示采购台账与账号摘要并行读取是否正在等待。 */
  loadingOptions: boolean;
  /** saving 表示生成、覆盖、删除、发布或下架请求是否正在等待。 */
  saving: boolean;
  /** recommending 表示类目推荐的平台请求是否正在等待；该请求只能由用户明确点击触发。 */
  recommending: boolean;
  /** error 是最近一次真实请求的用户可见错误。 */
  error: string;
  /** loadDrafts 取消旧列表请求并加载最新上架草稿。 */
  loadDrafts: () => Promise<void>;
  /** loadOptions 取消旧读取请求并并行加载采购台账与账号摘要。 */
  loadOptions: () => Promise<void>;
  /** checkGate 读取指定采购单最新一条验货记录，用于在生成草稿前提示门禁结论；只读本地数据。 */
  checkGate: (purchaseId: number) => Promise<void>;
  /** createDraft 为已通过验货的采购单生成上架草稿并刷新列表；最新验货结论非通过时服务端返回 409。 */
  createDraft: (purchaseId: number, draft: ResaleDraftDraft) => Promise<void>;
  /** updateDraft 覆盖一条可编辑草稿并刷新列表；草稿已上架或结果不确定时服务端返回 409。 */
  updateDraft: (id: number, draft: ResaleDraftDraft) => Promise<void>;
  /** removeDraft 删除一条可编辑草稿并刷新列表；草稿已上架或结果不确定时服务端返回 409。 */
  removeDraft: (id: number) => Promise<void>;
  /** publishDraft 发布一条已通过验货的草稿并刷新列表；一次调用最多对应一次平台发布请求。 */
  publishDraft: (id: number) => Promise<void>;
  /**
   * delistDraft 下架一条已上架草稿对应的平台商品并刷新列表；一次调用恰好对应一次平台下架请求。
   * 只有已上架草稿可调用；结果不确定时服务端返回 409 且永久禁止重放，调用方不得为了重试而重复调用。
   */
  delistDraft: (id: number) => Promise<void>;
  /**
   * recommendCategory 用上架账号与关键词向平台请求一次类目推荐。
   * 该函数是真实平台请求：只能在用户明确点击时调用一次，在飞期间重复调用直接返回 null，
   * 禁止自动触发、循环或翻页；success 为 false 时返回 null，调用方不得把任何类目值写入草稿。
   */
  recommendCategory: (cookieId: string, keyword: string) => Promise<ResaleDraftCategory | null>;
  /**
   * repriceEvents 是最近一次审计读取返回的改价审计事件，按时间倒序。
   * 首屏不读取：审计列表只能由使用者查看或改价尝试触发，避免无意义的读取。
   */
  repriceEvents: ResaleRepriceEvent[];
  /** repriceLoading 表示改价审计列表读取是否正在等待。 */
  repriceLoading: boolean;
  /** repricing 表示改价请求是否正在等待；在飞期间重复调用会被直接忽略，一次调用最多对应一次平台请求。 */
  repricing: boolean;
  /**
   * repriceError 是改价或审计读取失败的用户可见错误。
   * 它与草稿列表的 error 严格分开：审计读取失败不得在页面上渲染第二个 role="alert"，否则使用者会同时看到两条失败。
   */
  repriceError: string;
  /**
   * loadRepriceEvents 取消旧读取并加载改价审计列表；该读取只读本地数据，不发起任何平台请求。
   * limit 缺省时使用 RESALE_REPRICE_EVENTS_DEFAULT_LIMIT；非正或非法时服务端返回 400。
   */
  loadRepriceEvents: (limit?: number) => Promise<void>;
  /**
   * repriceDraft 对一条已上架草稿执行一次受控降价，price 是元字符串；confirm 恒为 true，
   * 「使用者已确认这件商品会被真实降价」这一人工意图由页面确认框在调用前承载。
   * 一次调用最多对应一次平台改价请求，绝不重试；成败两侧都会刷新审计，因为被本地闸门拦下的尝试同样写一行审计。
   * 返回 null 表示在飞期间重复调用被忽略（不代表失败）；该路径没有产生平台请求也没有新审计行，因此不刷新审计。
   * 失败时抛出原始错误（包括取消），页面据此提示并展示审计；改价不得因取消而自动重放。
   */
  repriceDraft: (id: number, price: string) => Promise<ResaleRepriceResult | null>;
};

// useResaleDrafts 集中管理上架草稿请求的取消、最新代次、变更后唯一刷新与平台请求的单次约束。
export const useResaleDrafts = (): ResaleDraftsHookResult => {
  // drafts 保存当前唯一有效列表请求返回的上架草稿。
  const [drafts, setDrafts] = useState<ResaleDraft[]>([]);
  // purchases 保存用于选择生成对象的采购台账。
  const [purchases, setPurchases] = useState<ResalePurchase[]>([]);
  // accounts 保存可用于上架的账号摘要；凭证由服务端持有，页面永远拿不到。
  const [accounts, setAccounts] = useState<ResaleAccountOption[]>([]);
  // latestInspection 保存门禁读数；null 表示没有可用的通过结论，不得当成已通过。
  const [latestInspection, setLatestInspection] = useState<ResaleInspection | null>(null);
  // latestInspectionPurchaseId 保存当前门禁读数所属的采购单主键，用于避免把旧采购单的读数套到新选择上。
  const [latestInspectionPurchaseId, setLatestInspectionPurchaseId] = useState<number | null>(null);
  // loading 表示草稿列表读取正在进行。
  const [loading, setLoading] = useState(true);
  // loadingOptions 表示采购台账与账号摘要并行读取正在进行。
  const [loadingOptions, setLoadingOptions] = useState(true);
  // saving 表示生成、覆盖、删除或发布请求正在进行，防止重复提交。
  const [saving, setSaving] = useState(false);
  // recommending 表示类目推荐的平台请求正在进行，防止同一时刻发出第二个平台请求。
  const [recommending, setRecommending] = useState(false);
  // repriceEvents 保存最近一次审计读取返回的改价审计事件；首屏为空数组，因为审计只能在用户查看或改价尝试后读取。
  const [repriceEvents, setRepriceEvents] = useState<ResaleRepriceEvent[]>([]);
  // repriceLoading 表示改价审计列表读取正在进行。
  const [repriceLoading, setRepriceLoading] = useState(false);
  // repricing 表示改价请求正在进行；在飞期间重复调用直接忽略，保证一次点击最多对应一次平台请求。
  const [repricing, setRepricing] = useState(false);
  // repriceError 保存改价或审计读取失败的用户可见错误；它与草稿列表 error 分开，避免页面上出现第二个 role="alert"。
  const [repriceError, setRepriceError] = useState('');
  // error 保存最近一次真实请求失败的用户可见错误。
  const [error, setError] = useState('');
  // listControllerRef 保存当前草稿列表请求控制器，开始新列表请求时先取消旧请求。
  const listControllerRef = useRef<AbortController | null>(null);
  // optionsControllerRef 保存当前可选数据并行读取控制器，重新读取时先取消旧请求。
  const optionsControllerRef = useRef<AbortController | null>(null);
  // gateControllerRef 保存当前门禁读数控制器，切换采购单时先取消旧读数。
  const gateControllerRef = useRef<AbortController | null>(null);
  // actionControllerRef 保存当前变更请求控制器，卸载时统一取消。
  const actionControllerRef = useRef<AbortController | null>(null);
  // recommendControllerRef 保存当前类目推荐请求控制器，卸载时统一取消。
  const recommendControllerRef = useRef<AbortController | null>(null);
  // repriceEventsControllerRef 保存当前改价审计读取控制器，重新读取时先取消旧请求。
  const repriceEventsControllerRef = useRef<AbortController | null>(null);
  // repriceControllerRef 保存当前改价请求控制器，卸载时统一取消。
  const repriceControllerRef = useRef<AbortController | null>(null);
  // repriceEventsGenerationRef 标记改价审计读取的最新代次，旧响应不能覆盖当前列表。
  const repriceEventsGenerationRef = useRef(0);
  // repriceInFlightRef 记录改价请求是否正在进行；守卫不依赖渲染时机，同一事件循环内的连点也能被拦截。
  const repriceInFlightRef = useRef(false);
  // generationRef 标记草稿列表与变更请求的最新代次，旧响应不能覆盖当前页面状态。
  const generationRef = useRef(0);
  // optionsGenerationRef 标记可选数据读取的最新代次。
  const optionsGenerationRef = useRef(0);
  // gateGenerationRef 标记门禁读数的最新代次，切换采购单后旧读数不能覆盖新读数。
  const gateGenerationRef = useRef(0);
  // mountedRef 防止卸载后的异步回调修改 React 状态。
  const mountedRef = useRef(true);
  // actionInFlightRef 记录变更请求是否正在进行；守卫不依赖渲染时机，同一事件循环内的连击也能被拦截。
  const actionInFlightRef = useRef(false);
  // recommendInFlightRef 记录类目推荐请求是否正在进行；平台频率约束要求从源头保证同一时刻最多一个平台请求。
  const recommendInFlightRef = useRef(false);

  // loadDrafts 取消旧列表请求并只允许最新代次写入页面状态。
  const loadDrafts = useCallback(/* loadDraftsCallback 只允许最新列表请求写入页面状态。 */ async (): Promise<void> => {
    // generation 保存本次列表请求的最新代次。
    const generation = ++generationRef.current;
    listControllerRef.current?.abort();
    // controller 控制本次列表请求的取消生命周期。
    const controller = new AbortController();
    listControllerRef.current = controller;
    if (mountedRef.current) {
      setLoading(true);
      setError('');
    }
    try {
      // result 保存本次列表请求返回的上架草稿。
      const result = await listResaleDrafts({ signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === generationRef.current) setDrafts(result);
    } catch (/* listError 是本次草稿列表请求失败原因。 */ listError) {
      if (!isAbortError(listError) && mountedRef.current && generation === generationRef.current) {
        setError((listError as Error).message);
        throw listError;
      }
    } finally {
      if (mountedRef.current && generation === generationRef.current) setLoading(false);
    }
  }, []);

  // loadOptions 取消旧读取请求并并行加载采购台账与账号摘要；两个读取互不依赖，因此同时发起。
  const loadOptions = useCallback(/* loadOptionsCallback 并行加载两个互不依赖的可选数据读取。 */ async (): Promise<void> => {
    // generation 保存本次可选数据读取的最新代次。
    const generation = ++optionsGenerationRef.current;
    optionsControllerRef.current?.abort();
    // controller 控制本次可选数据读取请求的取消生命周期。
    const controller = new AbortController();
    optionsControllerRef.current = controller;
    if (mountedRef.current) {
      setLoadingOptions(true);
      setError('');
    }
    try {
      // purchasesResult 与 accountsResult 是同时发起的两个本地读取；任一失败都按整体失败处理。
      const [purchasesResult, accountsResult] = await Promise.all([
        listResalePurchases('', { signal: controller.signal }),
        listResaleAccountOptions({ signal: controller.signal }),
      ]);
      if (!controller.signal.aborted && mountedRef.current && generation === optionsGenerationRef.current) {
        setPurchases(purchasesResult);
        setAccounts(accountsResult);
      }
    } catch (/* optionsError 是本次可选数据读取失败原因。 */ optionsError) {
      if (!isAbortError(optionsError) && mountedRef.current && generation === optionsGenerationRef.current) {
        setError((optionsError as Error).message);
        throw optionsError;
      }
    } finally {
      if (mountedRef.current && generation === optionsGenerationRef.current) setLoadingOptions(false);
    }
  }, []);

  // checkGate 取消旧门禁读数并只允许最新代次写入；切换采购单时先清空旧读数，避免旧结论被误当成新选择的门禁。
  const checkGate = useCallback(/* checkGateCallback 读取最新验货记录作为上架门禁提示。 */ async (purchaseId: number): Promise<void> => {
    // generation 保存本次门禁读数的最新代次。
    const generation = ++gateGenerationRef.current;
    gateControllerRef.current?.abort();
    // controller 控制本次门禁读数请求的取消生命周期。
    const controller = new AbortController();
    gateControllerRef.current = controller;
    if (mountedRef.current) {
      setLatestInspectionPurchaseId(purchaseId);
      setLatestInspection(null);
      setError('');
    }
    try {
      // latest 保存最新一条验货记录；null 表示尚无记录或采购单不存在，两者都不等于已通过。
      const latest = await getLatestResaleInspection(purchaseId, { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === gateGenerationRef.current) setLatestInspection(latest);
    } catch (/* gateError 是本次门禁读数失败原因。 */ gateError) {
      if (!isAbortError(gateError) && mountedRef.current && generation === gateGenerationRef.current) {
        setError((gateError as Error).message);
        throw gateError;
      }
    }
  }, []);

  // runDraftAction 串行化一次草稿变更并在成功后刷新一次列表；刷新失败保留变更成功语义并给出可读提示。
  const runDraftAction = useCallback(/* runDraftActionCallback 执行一次草稿变更并在成功后刷新列表。 */ async (
    action: /* action 是本次要执行的草稿变更请求。 */ (signal: AbortSignal) => Promise<void>,
    failureLabel: /* failureLabel 是变更成功后刷新失败时使用的可读前缀。 */ string,
  ): Promise<void> => {
    if (actionInFlightRef.current) return;
    actionInFlightRef.current = true;
    setSaving(true);
    setError('');
    listControllerRef.current?.abort();
    actionControllerRef.current?.abort();
    // controller 控制本次变更请求的取消生命周期。
    const controller = new AbortController();
    actionControllerRef.current = controller;
    ++generationRef.current;
    try {
      try {
        await action(controller.signal);
      } catch (/* actionError 是本次草稿变更失败原因。 */ actionError) {
        if (!isAbortError(actionError) && mountedRef.current) {
          setError((actionError as Error).message);
          throw actionError;
        }
        return;
      }
      if (!controller.signal.aborted && mountedRef.current) {
        try {
          await loadDrafts();
        } catch (/* refreshError 是变更成功后列表刷新失败原因。 */ refreshError) {
          if (!isAbortError(refreshError) && mountedRef.current) setError(`${failureLabel}，但列表刷新失败：${(refreshError as Error).message}`);
        }
      }
    } finally {
      actionInFlightRef.current = false;
      if (mountedRef.current) setSaving(false);
    }
  }, [loadDrafts]);

  // createDraft 为已通过验货的采购单生成上架草稿并刷新列表。
  const createDraft = useCallback(/* createDraftCallback 生成上架草稿并刷新列表。 */ async (purchaseId: number, draft: ResaleDraftDraft): Promise<void> => {
    await runDraftAction(/* createAction 按采购单主键提交草稿生成请求。 */ async signal => {
      await createResaleDraft(purchaseId, draft, { signal });
    }, '上架草稿已生成');
  }, [runDraftAction]);

  // updateDraft 覆盖一条可编辑草稿并刷新列表；编辑端口没有写稿兜底，因此请求必须显式携带非空标题。
  const updateDraft = useCallback(/* updateDraftCallback 覆盖草稿并刷新列表。 */ async (id: number, draft: ResaleDraftDraft): Promise<void> => {
    await runDraftAction(/* updateAction 按草稿主键提交覆盖请求。 */ async signal => {
      await updateResaleDraft(id, draft, { signal });
    }, '上架草稿已保存');
  }, [runDraftAction]);

  // removeDraft 删除一条可编辑草稿并刷新列表。
  const removeDraft = useCallback(/* removeDraftCallback 删除草稿并刷新列表。 */ async (id: number): Promise<void> => {
    await runDraftAction(/* removeAction 按草稿主键发起删除请求。 */ async signal => {
      await deleteResaleDraft(id, { signal });
    }, '上架草稿已删除');
  }, [runDraftAction]);

  // publishDraft 发布一条已通过验货的草稿并刷新列表；一次调用最多对应一次平台发布请求。
  const publishDraft = useCallback(/* publishDraftCallback 发布草稿并刷新列表。 */ async (id: number): Promise<void> => {
    await runDraftAction(/* publishAction 按草稿主键发起无请求体的发布请求。 */ async signal => {
      await publishResaleDraft(id, { signal });
    }, '上架草稿已发布');
  }, [runDraftAction]);

  // delistDraft 下架一条已上架草稿对应的平台商品并刷新列表；一次调用恰好对应一次平台下架请求，失败不得自动重放。
  const delistDraft = useCallback(/* delistDraftCallback 下架草稿对应的平台商品并刷新列表。 */ async (id: number): Promise<void> => {
    await runDraftAction(/* delistAction 按草稿主键发起已二次确认的下架请求。 */ async signal => {
      await delistResaleDraft(id, { signal });
    }, '上架草稿已下架');
  }, [runDraftAction]);

  // recommendCategory 在用户明确点击时发起一次类目推荐；在飞守卫保证同一时刻最多一个平台请求（平台频率约束要求从源头限流，
  // 不能靠取消已发出的请求），因此不存在并发推荐需要代次保护；晚到响应只能来自卸载，由取消信号与挂载标记共同拦住。
  const recommendCategory = useCallback(/* recommendCategoryCallback 执行一次类目推荐并返回平台给出的类目。 */ async (cookieId: string, keyword: string): Promise<ResaleDraftCategory | null> => {
    if (recommendInFlightRef.current) return null;
    recommendInFlightRef.current = true;
    setRecommending(true);
    setError('');
    // controller 控制本次类目推荐请求的取消生命周期。
    const controller = new AbortController();
    recommendControllerRef.current = controller;
    try {
      // category 保存平台推荐的发布类目；success 为 false 时为 null，调用方不得写入草稿。
      const category = await recommendDraftCategory(cookieId, keyword, { signal: controller.signal });
      return controller.signal.aborted ? null : category;
    } catch (/* recommendError 是本次类目推荐失败原因。 */ recommendError) {
      if (isAbortError(recommendError)) return null;
      if (mountedRef.current) setError((recommendError as Error).message);
      throw recommendError;
    } finally {
      recommendInFlightRef.current = false;
      if (mountedRef.current) setRecommending(false);
    }
  }, []);

  // loadRepriceEvents 取消旧读取并只允许最新代次写入；失败只写 repriceError，不污染草稿列表的 error。
  const loadRepriceEvents = useCallback(/* loadRepriceEventsCallback 只允许最新审计读取写入页面状态。 */ async (limit: number = RESALE_REPRICE_EVENTS_DEFAULT_LIMIT): Promise<void> => {
    // generation 保存本次审计读取的最新代次。
    const generation = ++repriceEventsGenerationRef.current;
    repriceEventsControllerRef.current?.abort();
    // controller 控制本次审计读取请求的取消生命周期。
    const controller = new AbortController();
    repriceEventsControllerRef.current = controller;
    if (mountedRef.current) {
      setRepriceLoading(true);
      setRepriceError('');
    }
    try {
      // events 保存本次审计读取返回的改价审计事件，按时间倒序。
      const events = await listResaleRepriceEvents(limit, { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === repriceEventsGenerationRef.current) setRepriceEvents(events);
    } catch (/* eventsError 是本次审计读取失败原因。 */ eventsError) {
      if (!isAbortError(eventsError) && mountedRef.current && generation === repriceEventsGenerationRef.current) {
        setRepriceError((eventsError as Error).message);
        throw eventsError;
      }
    } finally {
      if (mountedRef.current && generation === repriceEventsGenerationRef.current) setRepriceLoading(false);
    }
  }, []);

  // repriceDraft 在使用者已二次确认的前提下发起恰好一次受控降价；成败两侧都刷新审计，因为本地闸门拦下的尝试同样写一行审计。
  // 在飞期间被守卫拦下的重复调用直接返回 null 且不刷新审计：那次调用没发出平台请求，也不会产生新审计行。
  // 不走 runDraftAction：改价不修改草稿，也不刷新草稿列表（草稿在发布时已锁定），因此刷新草稿列表只会多一次无意义请求。
  const repriceDraft = useCallback(/* repriceDraftCallback 发起一次受控降价并在成败两侧刷新审计。 */ async (id: number, price: string): Promise<ResaleRepriceResult | null> => {
    if (repriceInFlightRef.current) return null;
    repriceInFlightRef.current = true;
    setRepricing(true);
    setRepriceError('');
    // controller 控制本次改价请求的取消生命周期；取消后平台可能已收到请求，因此页面不得因取消而自动重放。
    const controller = new AbortController();
    repriceControllerRef.current = controller;
    try {
      // result 保存本次改价的直接结论；金额是服务端给出的元字符串，页面不重算。
      const result = await repriceResaleDraft(id, price, true, { signal: controller.signal });
      return controller.signal.aborted ? null : result;
    } catch (/* repriceError 是本次改价失败原因；4xx/5xx 一律表示被拦下或失败，但审计行已经写入。 */ repriceError) {
      if (!isAbortError(repriceError) && mountedRef.current) setRepriceError((repriceError as Error).message);
      throw repriceError;
    } finally {
      repriceInFlightRef.current = false;
      if (mountedRef.current) {
        setRepricing(false);
        // 审计刷新失败不得改变改价本身的结论：改价成败已由平台结果唯一确定，审计只是旁路记录。
        void loadRepriceEvents().catch(/* auditRefreshError 是审计刷新失败原因，已由 loadRepriceEvents 写入 repriceError。 */ () => undefined);
      }
    }
  }, [loadRepriceEvents]);

  useEffect(/* 当前副作用管理组件挂载状态，并在卸载时取消请求和推进代次。 */ () => {
    // mountedRef 在 effect 重新建立时恢复为可写状态，兼容 React StrictMode 的开发期模拟重挂载。
    mountedRef.current = true;
    return /* 当前清理函数释放所有请求控制器并推进代次。 */ () => {
      mountedRef.current = false;
      ++generationRef.current;
      ++optionsGenerationRef.current;
      ++gateGenerationRef.current;
      ++repriceEventsGenerationRef.current;
      listControllerRef.current?.abort();
      optionsControllerRef.current?.abort();
      gateControllerRef.current?.abort();
      actionControllerRef.current?.abort();
      recommendControllerRef.current?.abort();
      repriceEventsControllerRef.current?.abort();
      repriceControllerRef.current?.abort();
    };
  }, []);

  return {
    drafts, purchases, accounts, latestInspection, latestInspectionPurchaseId,
    loading, loadingOptions, saving, recommending, error,
    repriceEvents, repriceLoading, repricing, repriceError,
    loadDrafts, loadOptions, checkGate, createDraft, updateDraft, removeDraft, publishDraft, delistDraft, recommendCategory,
    loadRepriceEvents, repriceDraft,
  };
};

// ResaleSalesHookResult 描述成交登记页面需要的采购单选择、候选订单、销售单、退货记录与竞态状态。
export type ResaleSalesHookResult = {
  /** purchases 是当前用户的采购台账，仅用于选择要登记成交的采购单；该读取不发起任何平台请求。 */
  purchases: ResalePurchase[];
  /** purchaseId 是使用者选定的采购单主键；null 表示尚未选择。 */
  purchaseId: number | null;
  /** candidates 是选定采购单可登记为成交的候选订单；金额不可解析或已登记的候选仍然列出，由页面禁用而不是隐藏。 */
  candidates: ResaleSaleCandidate[];
  /** sales 是当前用户的全部销售单，按成交时间倒序。 */
  sales: ResaleSale[];
  /** returns 是选定采购单名下的全部退货对账记录。 */
  returns: ResaleReturn[];
  /** loading 表示采购台账、候选、销售单或退货读取是否正在等待。 */
  loading: boolean;
  /** saving 表示登记成交或登记退货请求是否正在等待。 */
  saving: boolean;
  /** error 是最近一次真实请求的用户可见错误。 */
  error: string;
  /** loadPurchases 取消旧读取请求并加载最新采购台账。 */
  loadPurchases: () => Promise<void>;
  /** changePurchaseId 切换采购单并重新读取其候选订单与退货记录；null 表示清空选择并清空两个列表。 */
  changePurchaseId: (id: number | null) => Promise<void>;
  /** loadCandidates 取消旧读取请求并加载选定采购单的候选订单；未选择采购单时只清空列表而不发起请求。 */
  loadCandidates: () => Promise<void>;
  /** loadSales 取消旧读取请求并加载当前用户的全部销售单。 */
  loadSales: () => Promise<void>;
  /** registerSale 为选定采购单登记一条销售单并刷新候选与销售单；未选择采购单时拒绝提交并抛出可读错误。 */
  registerSale: (draft: ResaleSaleDraft) => Promise<void>;
  /** addReturn 为选定采购单追加一条退货对账记录并刷新退货与销售单；未选择采购单时拒绝提交并抛出可读错误。 */
  addReturn: (draft: ResaleReturnDraft) => Promise<void>;
};

// useResaleSales 集中管理成交登记与退货对账请求的取消、最新代次与变更后唯一刷新；全部端点只读本地数据，不发起任何平台请求。
export const useResaleSales = (): ResaleSalesHookResult => {
  // purchases 保存用于选择登记对象的采购台账。
  const [purchases, setPurchases] = useState<ResalePurchase[]>([]);
  // purchaseId 保存使用者选定的采购单主键；null 表示尚未选择。
  const [purchaseId, setPurchaseId] = useState<number | null>(null);
  // candidates 保存选定采购单可登记为成交的候选订单。
  const [candidates, setCandidates] = useState<ResaleSaleCandidate[]>([]);
  // sales 保存当前用户的全部销售单，按成交时间倒序。
  const [sales, setSales] = useState<ResaleSale[]>([]);
  // returns 保存选定采购单名下的退货对账记录。
  const [returns, setReturns] = useState<ResaleReturn[]>([]);
  // loading 表示采购台账、候选、销售单或退货读取正在进行。
  const [loading, setLoading] = useState(true);
  // saving 表示登记成交或登记退货请求正在进行，防止重复提交。
  const [saving, setSaving] = useState(false);
  // error 保存最近一次真实请求失败的用户可见错误。
  const [error, setError] = useState('');
  // purchasesControllerRef 保存当前采购台账读取控制器，重新读取时先取消旧请求。
  const purchasesControllerRef = useRef<AbortController | null>(null);
  // candidatesControllerRef 保存当前候选订单读取控制器，开始新读取时先取消旧请求。
  const candidatesControllerRef = useRef<AbortController | null>(null);
  // salesControllerRef 保存当前销售单列表请求控制器，开始新读取时先取消旧请求。
  const salesControllerRef = useRef<AbortController | null>(null);
  // returnsControllerRef 保存当前退货记录读取控制器，开始新读取时先取消旧请求。
  const returnsControllerRef = useRef<AbortController | null>(null);
  // actionControllerRef 保存当前变更请求控制器，卸载时统一取消。
  const actionControllerRef = useRef<AbortController | null>(null);
  // purchasesGenerationRef 标记采购台账读取的最新代次，旧响应不能覆盖最新台账。
  const purchasesGenerationRef = useRef(0);
  // candidatesGenerationRef 标记候选订单读取的最新代次，切换采购单后旧响应不能覆盖新选择。
  const candidatesGenerationRef = useRef(0);
  // salesGenerationRef 标记销售单列表读取的最新代次。
  const salesGenerationRef = useRef(0);
  // returnsGenerationRef 标记退货记录读取的最新代次，切换采购单后旧响应不能覆盖新选择。
  const returnsGenerationRef = useRef(0);
  // mountedRef 防止卸载后的异步回调修改 React 状态。
  const mountedRef = useRef(true);
  // purchaseIdRef 保存最新选定的采购单主键，使读取与变更回调无需依赖状态即可读取当前值。
  const purchaseIdRef = useRef<number | null>(null);
  // actionInFlightRef 记录变更请求是否正在进行；守卫不依赖渲染时机，同一事件循环内的连击也能被拦截。
  const actionInFlightRef = useRef(false);

  // loadPurchases 取消旧读取请求并只允许最新代次写入采购台账。
  const loadPurchases = useCallback(/* loadPurchasesCallback 只允许最新读取请求写入采购台账。 */ async (): Promise<void> => {
    // generation 保存本次台账读取的最新代次。
    const generation = ++purchasesGenerationRef.current;
    purchasesControllerRef.current?.abort();
    // controller 控制本次台账读取请求的取消生命周期。
    const controller = new AbortController();
    purchasesControllerRef.current = controller;
    if (mountedRef.current) {
      setLoading(true);
      setError('');
    }
    try {
      // result 保存本次读取返回的采购台账；空串状态表示读取全部状态。
      const result = await listResalePurchases('', { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === purchasesGenerationRef.current) setPurchases(result);
    } catch (/* purchasesError 是本次采购台账读取失败原因。 */ purchasesError) {
      if (!isAbortError(purchasesError) && mountedRef.current && generation === purchasesGenerationRef.current) {
        setError((purchasesError as Error).message);
        throw purchasesError;
      }
    } finally {
      if (mountedRef.current && generation === purchasesGenerationRef.current) setLoading(false);
    }
  }, []);

  // loadSales 取消旧读取请求并只允许最新代次写入销售单列表。
  const loadSales = useCallback(/* loadSalesCallback 只允许最新读取请求写入销售单列表。 */ async (): Promise<void> => {
    // generation 保存本次销售单读取的最新代次。
    const generation = ++salesGenerationRef.current;
    salesControllerRef.current?.abort();
    // controller 控制本次销售单读取请求的取消生命周期。
    const controller = new AbortController();
    salesControllerRef.current = controller;
    if (mountedRef.current) {
      setLoading(true);
      setError('');
    }
    try {
      // result 保存本次读取返回的销售单列表。
      const result = await listResaleSales({ signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === salesGenerationRef.current) setSales(result);
    } catch (/* salesError 是本次销售单列表读取失败原因。 */ salesError) {
      if (!isAbortError(salesError) && mountedRef.current && generation === salesGenerationRef.current) {
        setError((salesError as Error).message);
        throw salesError;
      }
    } finally {
      if (mountedRef.current && generation === salesGenerationRef.current) setLoading(false);
    }
  }, []);

  // loadCandidates 取消旧读取请求并只允许最新代次写入候选订单；未选择采购单时只清空列表而不发起请求。
  const loadCandidates = useCallback(/* loadCandidatesCallback 只允许最新读取请求写入候选订单。 */ async (): Promise<void> => {
    // generation 保存本次候选读取的最新代次。
    const generation = ++candidatesGenerationRef.current;
    candidatesControllerRef.current?.abort();
    // currentPurchaseId 是发起请求时选定的采购单主键；在飞期间切换选择由代次保护丢弃旧响应。
    const currentPurchaseId = purchaseIdRef.current;
    if (currentPurchaseId === null) {
      if (mountedRef.current) {
        setCandidates([]);
        setLoading(false);
      }
      return;
    }
    // controller 控制本次候选读取请求的取消生命周期。
    const controller = new AbortController();
    candidatesControllerRef.current = controller;
    if (mountedRef.current) {
      setLoading(true);
      setError('');
    }
    try {
      // result 保存本次读取返回的候选订单。
      const result = await listResaleSaleCandidates(currentPurchaseId, { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === candidatesGenerationRef.current) setCandidates(result);
    } catch (/* candidatesError 是本次候选订单读取失败原因。 */ candidatesError) {
      if (!isAbortError(candidatesError) && mountedRef.current && generation === candidatesGenerationRef.current) {
        setError((candidatesError as Error).message);
        throw candidatesError;
      }
    } finally {
      if (mountedRef.current && generation === candidatesGenerationRef.current) setLoading(false);
    }
  }, []);

  // loadReturns 取消旧读取请求并只允许最新代次写入退货记录；未选择采购单时只清空列表而不发起请求。
  const loadReturns = useCallback(/* loadReturnsCallback 只允许最新读取请求写入退货记录。 */ async (): Promise<void> => {
    // generation 保存本次退货读取的最新代次。
    const generation = ++returnsGenerationRef.current;
    returnsControllerRef.current?.abort();
    // currentPurchaseId 是发起请求时选定的采购单主键；在飞期间切换选择由代次保护丢弃旧响应。
    const currentPurchaseId = purchaseIdRef.current;
    if (currentPurchaseId === null) {
      if (mountedRef.current) {
        setReturns([]);
        setLoading(false);
      }
      return;
    }
    // controller 控制本次退货读取请求的取消生命周期。
    const controller = new AbortController();
    returnsControllerRef.current = controller;
    if (mountedRef.current) {
      setLoading(true);
      setError('');
    }
    try {
      // result 保存本次读取返回的退货记录。
      const result = await listResaleReturns(currentPurchaseId, { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === returnsGenerationRef.current) setReturns(result);
    } catch (/* returnsError 是本次退货记录读取失败原因。 */ returnsError) {
      if (!isAbortError(returnsError) && mountedRef.current && generation === returnsGenerationRef.current) {
        setError((returnsError as Error).message);
        throw returnsError;
      }
    } finally {
      if (mountedRef.current && generation === returnsGenerationRef.current) setLoading(false);
    }
  }, []);

  // changePurchaseId 记录新选定的采购单并触发一次受代次保护的候选与退货读取；两个读取互不依赖，因此同时发起。
  const changePurchaseId = useCallback(/* changePurchaseIdCallback 记录选择并触发一次候选与退货刷新。 */ async (id: number | null): Promise<void> => {
    purchaseIdRef.current = id;
    setPurchaseId(id);
    // results 保存两个并行读取的成败；任一失败都由各自的回调抛出，这里只关心是否全部成功。
    const results = await Promise.allSettled([loadCandidates(), loadReturns()]);
    // rejected 是本次并行读取中失败的那些原因；取消造成的失败不算真实错误。
    const rejected = results.filter(/* result 是单个读取的成败结果。 */ result => result.status === 'rejected').map(/* result 是已确认为失败的单个读取结果。 */ result => (result as PromiseRejectedResult).reason);
    // failure 是第一个非取消的真实失败原因；全部成功或全部为取消时保持 undefined。
    const failure = rejected.find(/* reason 是单个读取失败原因。 */ reason => !isAbortError(reason));
    if (failure !== undefined) throw failure;
  }, [loadCandidates, loadReturns]);

  // runSaleAction 串行化一次变更并在成功后刷新受影响的三份本地列表；刷新失败保留变更成功语义并给出可读提示。
  const runSaleAction = useCallback(/* runSaleActionCallback 执行一次变更并在成功后刷新候选、退货与销售单。 */ async (
    action: /* action 是本次要执行的变更请求。 */ (signal: AbortSignal) => Promise<void>,
    failureLabel: /* failureLabel 是变更成功后刷新失败时使用的可读前缀。 */ string,
  ): Promise<void> => {
    if (actionInFlightRef.current) return;
    actionInFlightRef.current = true;
    setSaving(true);
    setError('');
    candidatesControllerRef.current?.abort();
    returnsControllerRef.current?.abort();
    salesControllerRef.current?.abort();
    actionControllerRef.current?.abort();
    // controller 控制本次变更请求的取消生命周期。
    const controller = new AbortController();
    actionControllerRef.current = controller;
    ++candidatesGenerationRef.current;
    ++returnsGenerationRef.current;
    ++salesGenerationRef.current;
    try {
      try {
        await action(controller.signal);
      } catch (/* actionError 是本次变更失败原因。 */ actionError) {
        if (!isAbortError(actionError) && mountedRef.current) {
          setError((actionError as Error).message);
          throw actionError;
        }
        return;
      }
      if (!controller.signal.aborted && mountedRef.current) {
        try {
          // refreshResults 保存三份并行刷新的成败；任一真实失败都只提示而不撤销已完成的变更。
          const refreshResults = await Promise.allSettled([loadCandidates(), loadReturns(), loadSales()]);
          // refreshFailure 是第一个非取消的刷新失败原因；全部成功时保持 undefined。
          const refreshFailure = refreshResults
            .filter(/* result 是单个刷新读取的成败结果。 */ result => result.status === 'rejected')
            .map(/* result 是已确认为失败的单个刷新结果。 */ result => (result as PromiseRejectedResult).reason)
            .find(/* reason 是单个刷新失败原因。 */ reason => !isAbortError(reason));
          if (refreshFailure !== undefined && mountedRef.current) setError(`${failureLabel}，但列表刷新失败：${(refreshFailure as Error).message}`);
        } catch (/* refreshError 是变更成功后刷新阶段意外抛出失败原因。 */ refreshError) {
          if (!isAbortError(refreshError) && mountedRef.current) setError(`${failureLabel}，但列表刷新失败：${(refreshError as Error).message}`);
        }
      }
    } finally {
      actionInFlightRef.current = false;
      if (mountedRef.current) setSaving(false);
    }
  }, [loadCandidates, loadReturns, loadSales]);

  // registerSale 为选定采购单登记一条销售单并刷新候选、退货与销售单；未选择采购单时拒绝提交。
  const registerSale = useCallback(/* registerSaleCallback 登记销售单并刷新受影响列表。 */ async (draft: ResaleSaleDraft): Promise<void> => {
    // currentPurchaseId 是发起登记时选定的采购单主键；没有选择时不允许凭空写一条销售单。
    const currentPurchaseId = purchaseIdRef.current;
    if (currentPurchaseId === null) {
      if (mountedRef.current) setError('请先选择要登记成交的采购单');
      throw new Error('请先选择要登记成交的采购单');
    }
    await runSaleAction(/* saleAction 按采购单主键提交销售单登记请求。 */ async signal => {
      await registerResaleSale(currentPurchaseId, draft, { signal });
    }, '销售单已登记');
  }, [runSaleAction]);

  // addReturn 为选定采购单追加一条退货对账记录并刷新候选、退货与销售单；未选择采购单时拒绝提交。
  const addReturn = useCallback(/* addReturnCallback 追加退货记录并刷新受影响列表。 */ async (draft: ResaleReturnDraft): Promise<void> => {
    // currentPurchaseId 是发起退货登记时选定的采购单主键；没有选择时不允许凭空写一条退货记录。
    const currentPurchaseId = purchaseIdRef.current;
    if (currentPurchaseId === null) {
      if (mountedRef.current) setError('请先选择要登记退货的采购单');
      throw new Error('请先选择要登记退货的采购单');
    }
    await runSaleAction(/* returnAction 按采购单主键提交退货登记请求。 */ async signal => {
      await addResaleReturn(currentPurchaseId, draft, { signal });
    }, '退货记录已登记');
  }, [runSaleAction]);

  useEffect(/* 当前副作用管理组件挂载状态，并在卸载时取消请求和推进代次。 */ () => {
    // mountedRef 在 effect 重新建立时恢复为可写状态，兼容 React StrictMode 的开发期模拟重挂载。
    mountedRef.current = true;
    return /* 当前清理函数释放所有请求控制器并推进代次。 */ () => {
      mountedRef.current = false;
      ++purchasesGenerationRef.current;
      ++candidatesGenerationRef.current;
      ++salesGenerationRef.current;
      ++returnsGenerationRef.current;
      purchasesControllerRef.current?.abort();
      candidatesControllerRef.current?.abort();
      salesControllerRef.current?.abort();
      returnsControllerRef.current?.abort();
      actionControllerRef.current?.abort();
    };
  }, []);

  return { purchases, purchaseId, candidates, sales, returns, loading, saving, error, loadPurchases, changePurchaseId, loadCandidates, loadSales, registerSale, addReturn };
};

// ResaleProfitsHookResult 描述毛利看板页面需要的汇总、压货提醒与竞态状态。
export type ResaleProfitsHookResult = {
  /** summary 是最近一次成功读取的毛利看板；尚未读取成功时为 null。 */
  summary: ResaleProfitSummary | null;
  /** pressures 是已上架未售且超过压货阈值的采购单与降价建议；阈值为 0 时恒为空列表。 */
  pressures: ResalePressure[];
  /** loading 表示毛利看板或压货提醒读取是否正在等待。 */
  loading: boolean;
  /** error 是最近一次真实请求的用户可见错误。 */
  error: string;
  /** loadProfits 取消旧读取请求并加载最新毛利看板。 */
  loadProfits: () => Promise<void>;
  /** loadPressures 取消旧读取请求并加载最新压货提醒。 */
  loadPressures: () => Promise<void>;
};

// useResaleProfits 集中管理毛利看板与压货提醒读取的取消与最新代次；两个读取互不依赖，因此由页面并行发起。
// 本 Hook 只读不写：压货提醒只提示，不提供任何改价入口；改价跳转由页面通过回调交给应用壳，
// 真正的改价必须在已上架草稿页由使用者显式确认后发起。
export const useResaleProfits = (): ResaleProfitsHookResult => {
  // summary 保存当前唯一有效请求返回的毛利看板。
  const [summary, setSummary] = useState<ResaleProfitSummary | null>(null);
  // pressures 保存当前唯一有效请求返回的压货提醒。
  const [pressures, setPressures] = useState<ResalePressure[]>([]);
  // loading 表示毛利看板或压货提醒读取正在进行。
  const [loading, setLoading] = useState(true);
  // error 保存最近一次真实请求失败的用户可见错误。
  const [error, setError] = useState('');
  // summaryControllerRef 保存当前毛利看板读取控制器，重新读取时先取消旧请求。
  const summaryControllerRef = useRef<AbortController | null>(null);
  // pressuresControllerRef 保存当前压货提醒读取控制器，重新读取时先取消旧请求。
  const pressuresControllerRef = useRef<AbortController | null>(null);
  // summaryGenerationRef 标记毛利看板读取的最新代次，旧响应不能覆盖最新看板。
  const summaryGenerationRef = useRef(0);
  // pressuresGenerationRef 标记压货提醒读取的最新代次，旧响应不能覆盖最新提醒。
  const pressuresGenerationRef = useRef(0);
  // mountedRef 防止卸载后的异步回调修改 React 状态。
  const mountedRef = useRef(true);

  // loadProfits 取消旧读取请求并只允许最新代次写入毛利看板。
  const loadProfits = useCallback(/* loadProfitsCallback 只允许最新读取请求写入毛利看板。 */ async (): Promise<void> => {
    // generation 保存本次毛利看板读取的最新代次。
    const generation = ++summaryGenerationRef.current;
    summaryControllerRef.current?.abort();
    // controller 控制本次毛利看板读取请求的取消生命周期。
    const controller = new AbortController();
    summaryControllerRef.current = controller;
    if (mountedRef.current) {
      setLoading(true);
      setError('');
    }
    try {
      // result 保存本次读取返回的毛利看板。
      const result = await summarizeResaleProfits({ signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === summaryGenerationRef.current) setSummary(result);
    } catch (/* summaryError 是本次毛利看板读取失败原因。 */ summaryError) {
      if (!isAbortError(summaryError) && mountedRef.current && generation === summaryGenerationRef.current) {
        setError((summaryError as Error).message);
        throw summaryError;
      }
    } finally {
      if (mountedRef.current && generation === summaryGenerationRef.current) setLoading(false);
    }
  }, []);

  // loadPressures 取消旧读取请求并只允许最新代次写入压货提醒。
  const loadPressures = useCallback(/* loadPressuresCallback 只允许最新读取请求写入压货提醒。 */ async (): Promise<void> => {
    // generation 保存本次压货提醒读取的最新代次。
    const generation = ++pressuresGenerationRef.current;
    pressuresControllerRef.current?.abort();
    // controller 控制本次压货提醒读取请求的取消生命周期。
    const controller = new AbortController();
    pressuresControllerRef.current = controller;
    if (mountedRef.current) {
      setLoading(true);
      setError('');
    }
    try {
      // result 保存本次读取返回的压货提醒。
      const result = await listResalePressures({ signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === pressuresGenerationRef.current) setPressures(result);
    } catch (/* pressuresError 是本次压货提醒读取失败原因。 */ pressuresError) {
      if (!isAbortError(pressuresError) && mountedRef.current && generation === pressuresGenerationRef.current) {
        setError((pressuresError as Error).message);
        throw pressuresError;
      }
    } finally {
      if (mountedRef.current && generation === pressuresGenerationRef.current) setLoading(false);
    }
  }, []);

  useEffect(/* 当前副作用管理组件挂载状态，并在卸载时取消请求和推进代次。 */ () => {
    // mountedRef 在 effect 重新建立时恢复为可写状态，兼容 React StrictMode 的开发期模拟重挂载。
    mountedRef.current = true;
    return /* 当前清理函数释放所有请求控制器并推进代次。 */ () => {
      mountedRef.current = false;
      ++summaryGenerationRef.current;
      ++pressuresGenerationRef.current;
      summaryControllerRef.current?.abort();
      pressuresControllerRef.current?.abort();
    };
  }, []);

  return { summary, pressures, loading, error, loadProfits, loadPressures };
};

// ResaleListedItemAdoptionHookResult 描述老商品接入面板需要的在售商品读取、提交与结论状态。
export type ResaleListedItemAdoptionHookResult = {
  /** listedItems 是当前唯一有效读取返回的本地在售商品；该读取零平台请求。 */
  listedItems: ResaleListedItem[];
  /** loading 表示在售商品读取是否正在等待。 */
  loading: boolean;
  /** submitting 表示接入请求是否正在等待。 */
  submitting: boolean;
  /** error 是最近一次真实请求的用户可见错误；409 一律改写为固定中文文案，不透出上游原始报错。 */
  error: string;
  /** result 是最近一次成功接入的结论；三个能力标记与 notices 必须由页面原样完整展示。 */
  result: ResaleListedItemAdoptionResult | null;
  /** loadListedItems 取消旧读取并加载当前用户的本地在售商品；cookieId 省略时读取全部账号。 */
  loadListedItems: (cookieId?: string) => Promise<void>;
  /** adoptListedItem 提交一次接入；未勾选发货确认时拒绝发起任何请求并返回 null。 */
  adoptListedItem: (draft: ResaleListedItemAdoptionDraft) => Promise<ResaleListedItemAdoptionResult | null>;
};

// ResaleListedItemRepriceHookResult 描述老商品改价面板需要的草稿占用核对、改价与结论状态。
export type ResaleListedItemRepriceHookResult = {
  /** drafts 是当前用户的全部上架草稿，仅用于判断某张采购单是否已被草稿占用；该读取零平台请求。 */
  drafts: ResaleDraft[];
  /** checkingDrafts 表示草稿占用核对是否正在等待。 */
  checkingDrafts: boolean;
  /** repricing 表示改价请求是否正在等待。 */
  repricing: boolean;
  /** repriceError 是最近一次改价失败的中文提示；429 与 409 必须可区分。 */
  repriceError: string;
  /** result 是最近一次成功改价的直接结论；skipped 与 appliedPrice 为 "0.00" 时页面不得渲染成零元。 */
  result: ResaleListedItemRepriceResult | null;
  /** loadDraftsForReprice 取消旧读取并核对哪些采购单已有上架草稿。 */
  loadDraftsForReprice: () => Promise<void>;
  /** repriceListedItem 在页面已二次确认的前提下发起恰好一次改价；confirm 由本函数固定为 true。 */
  repriceListedItem: (purchaseId: number, price: string) => Promise<ResaleListedItemRepriceResult | null>;
};

// readErrorStatus 读取错误对象上的 HTTP 状态码；网络中断、超时与取消等非契约错误没有该字段，一律回落为 0。
const readErrorStatus = (error: /* error 是本次请求抛出的原始失败原因，可能是契约错误也可能是网络错误。 */ unknown): number => {
  // statusCandidate 是错误对象上可能存在的状态码字段；共享 HTTP 客户端的契约错误把它暴露为只读数字。
  const statusCandidate = (error as { /* status 是共享 HTTP 客户端契约错误暴露的只读状态码；非契约错误可能完全没有该字段。 */ status?: unknown } | null)?.status;
  return typeof statusCandidate === 'number' ? statusCandidate : 0;
};

// describeListedItemAdoptionFailure 把一次接入失败翻译成使用者可执行的中文提示。
// 409 一律改写为固定文案：服务端只给固定文案、不透出仓储与 SQL 细节，页面与 Hook 都不得把上游原始报错直接展示给使用者。
const describeListedItemAdoptionFailure = (error: /* error 是本次接入抛出的原始失败原因。 */ unknown): string => {
  if (readErrorStatus(error) === 409) return RESALE_LISTED_ITEM_ADOPTION_CONFLICT;
  return error instanceof Error ? error.message : '未知错误';
};

// describeListedItemRepriceFailure 把一次老商品改价失败翻译成可区分的中文提示。
// 429 表示频率受限、等待后可能恢复；409 表示熔断或结果不确定、禁止自动重放；两者必须一眼可区分。
const describeListedItemRepriceFailure = (error: /* error 是本次改价抛出的原始失败原因。 */ unknown): string => {
  // status 是本次失败的 HTTP 状态码；非契约错误回落为 0，按最保守的原始文案处理。
  const status = readErrorStatus(error);
  if (status === 429) return RESALE_LISTED_ITEM_REPRICE_RATE_LIMITED;
  if (status === 409) return RESALE_LISTED_ITEM_REPRICE_CIRCUIT_OPEN;
  return error instanceof Error ? error.message : '未知错误';
};

// useResaleListedItemAdoption 集中管理老商品接入的读取、提交与取消；接入请求零平台请求，只读本地 item_info 事实。
// 发货确认是硬门禁：本 Hook 在未勾选时直接拒绝发起请求，页面不得依赖服务端 409 充当唯一提醒。
export const useResaleListedItemAdoption = (): ResaleListedItemAdoptionHookResult => {
  // listedItems 保存当前唯一有效读取返回的本地在售商品。
  const [listedItems, setListedItems] = useState<ResaleListedItem[]>([]);
  // loading 表示在售商品读取正在进行。
  const [loading, setLoading] = useState(false);
  // submitting 表示接入请求正在进行。
  const [submitting, setSubmitting] = useState(false);
  // error 保存最近一次真实请求失败的用户可见错误。
  const [error, setError] = useState('');
  // result 保存最近一次成功接入的结论；尚未接入时为 null。
  const [result, setResult] = useState<ResaleListedItemAdoptionResult | null>(null);
  // listControllerRef 保存当前在售商品读取控制器，重新读取时先取消旧请求。
  const listControllerRef = useRef<AbortController | null>(null);
  // listGenerationRef 标记在售商品读取的最新代次，旧响应不能覆盖最新列表。
  const listGenerationRef = useRef(0);
  // submitControllerRef 保存当前接入请求控制器，卸载时必须取消。
  const submitControllerRef = useRef<AbortController | null>(null);
  // submitInFlightRef 保证同一时刻最多一个接入请求；接入会写入采购单，重复提交会多建一张单。
  const submitInFlightRef = useRef(false);
  // mountedRef 防止卸载后的异步回调修改 React 状态。
  const mountedRef = useRef(true);

  // loadListedItems 取消旧读取并只允许最新代次写入在售商品列表。
  const loadListedItems = useCallback(/* loadListedItemsCallback 只允许最新在售商品读取写入面板状态。 */ async (cookieId?: string): Promise<void> => {
    // generation 保存本次在售商品读取的最新代次。
    const generation = ++listGenerationRef.current;
    listControllerRef.current?.abort();
    // controller 控制本次在售商品读取请求的取消生命周期。
    const controller = new AbortController();
    listControllerRef.current = controller;
    if (mountedRef.current) {
      setLoading(true);
      setError('');
    }
    try {
      // items 保存本次读取返回的本地在售商品；该读取零平台请求。
      const items = await listResaleListedItems(cookieId, { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === listGenerationRef.current) setListedItems(items);
    } catch (/* itemsError 是本次在售商品读取失败原因。 */ itemsError) {
      if (!isAbortError(itemsError) && mountedRef.current && generation === listGenerationRef.current) {
        setError((itemsError as Error).message);
        throw itemsError;
      }
    } finally {
      if (mountedRef.current && generation === listGenerationRef.current) setLoading(false);
    }
  }, []);

  // adoptListedItem 在使用者已勾选发货确认的前提下提交恰好一次接入；未勾选时既不发请求也不写入任何错误以外的结论。
  const adoptListedItem = useCallback(/* adoptListedItemCallback 提交一次老商品接入并把结论交给页面原样展示。 */ async (draft: ResaleListedItemAdoptionDraft): Promise<ResaleListedItemAdoptionResult | null> => {
    if (!draft.confirmPhysicalShipment) {
      if (mountedRef.current) setError(RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_HINT);
      return null;
    }
    if (submitInFlightRef.current) return null;
    submitInFlightRef.current = true;
    setSubmitting(true);
    setError('');
    // controller 控制本次接入请求的取消生命周期；取消后服务端可能已写入采购单，因此页面不得因取消而自动重放。
    const controller = new AbortController();
    submitControllerRef.current = controller;
    try {
      // adoption 保存本次接入的直接结论；三个能力标记与 notices 必须原样展示。
      const adoption = await adoptResaleListedItem(draft, { signal: controller.signal });
      if (controller.signal.aborted || !mountedRef.current) return null;
      setResult(adoption);
      return adoption;
    } catch (/* adoptionError 是本次接入失败原因；409 一律改写为固定中文文案。 */ adoptionError) {
      if (isAbortError(adoptionError)) return null;
      if (mountedRef.current) setError(describeListedItemAdoptionFailure(adoptionError));
      throw adoptionError;
    } finally {
      submitInFlightRef.current = false;
      if (mountedRef.current) setSubmitting(false);
    }
  }, []);

  useEffect(/* 当前副作用管理组件挂载状态，并在卸载时取消请求和推进代次。 */ () => {
    // mountedRef 在 effect 重新建立时恢复为可写状态，兼容 React StrictMode 的开发期模拟重挂载。
    mountedRef.current = true;
    return /* 当前清理函数释放所有请求控制器并推进代次。 */ () => {
      mountedRef.current = false;
      ++listGenerationRef.current;
      listControllerRef.current?.abort();
      submitControllerRef.current?.abort();
    };
  }, []);

  return { listedItems, loading, submitting, error, result, loadListedItems, adoptListedItem };
};

// useResaleListedItemReprice 集中管理老商品改价的草稿占用核对、提交与取消；本 Hook 不提供任何批量或列表改价入口。
// 改价会真实改变线上在售价格，因此 confirm 固定为 true，页面必须在确认框里完成二次确认后才能调用。
export const useResaleListedItemReprice = (): ResaleListedItemRepriceHookResult => {
  // drafts 保存当前用户的全部上架草稿；页面据此判断某张采购单是否应改走草稿改价。
  const [drafts, setDrafts] = useState<ResaleDraft[]>([]);
  // checkingDrafts 表示草稿占用核对正在进行。
  const [checkingDrafts, setCheckingDrafts] = useState(false);
  // repricing 表示改价请求正在进行。
  const [repricing, setRepricing] = useState(false);
  // repriceError 保存最近一次改价失败的中文提示。
  const [repriceError, setRepriceError] = useState('');
  // result 保存最近一次成功改价的直接结论；尚未改价时为 null。
  const [result, setResult] = useState<ResaleListedItemRepriceResult | null>(null);
  // draftsControllerRef 保存当前草稿占用核对控制器，重新核对时先取消旧请求。
  const draftsControllerRef = useRef<AbortController | null>(null);
  // draftsGenerationRef 标记草稿占用核对的最新代次，旧响应不能覆盖最新结论。
  const draftsGenerationRef = useRef(0);
  // repriceControllerRef 保存当前改价请求控制器，卸载时必须取消。
  const repriceControllerRef = useRef<AbortController | null>(null);
  // repriceInFlightRef 保证同一时刻最多一次平台改价请求；平台频率约束要求从源头限流，不能靠取消已发出的请求。
  const repriceInFlightRef = useRef(false);
  // mountedRef 防止卸载后的异步回调修改 React 状态。
  const mountedRef = useRef(true);

  // loadDraftsForReprice 取消旧读取并只允许最新代次写入草稿占用事实；该读取零平台请求。
  const loadDraftsForReprice = useCallback(/* loadDraftsForRepriceCallback 只允许最新草稿占用核对写入面板状态。 */ async (): Promise<void> => {
    // generation 保存本次草稿占用核对的最新代次。
    const generation = ++draftsGenerationRef.current;
    draftsControllerRef.current?.abort();
    // controller 控制本次草稿占用核对请求的取消生命周期。
    const controller = new AbortController();
    draftsControllerRef.current = controller;
    if (mountedRef.current) {
      setCheckingDrafts(true);
      setRepriceError('');
    }
    try {
      // loaded 保存本次核对返回的上架草稿；只用于判断采购单是否已被草稿占用。
      const loaded = await listResaleDrafts({ signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && generation === draftsGenerationRef.current) setDrafts(loaded);
    } catch (/* draftsError 是本次草稿占用核对失败原因。 */ draftsError) {
      if (!isAbortError(draftsError) && mountedRef.current && generation === draftsGenerationRef.current) {
        setRepriceError((draftsError as Error).message);
        throw draftsError;
      }
    } finally {
      if (mountedRef.current && generation === draftsGenerationRef.current) setCheckingDrafts(false);
    }
  }, []);

  // repriceListedItem 在页面已二次确认的前提下发起恰好一次老商品改价；一次调用对应一件商品，调用方不得用循环扇出。
  const repriceListedItem = useCallback(/* repriceListedItemCallback 发起一次老商品改价并把结论交给页面。 */ async (purchaseId: number, price: string): Promise<ResaleListedItemRepriceResult | null> => {
    if (repriceInFlightRef.current) return null;
    repriceInFlightRef.current = true;
    setRepricing(true);
    setRepriceError('');
    // controller 控制本次改价请求的取消生命周期；取消后平台可能已收到请求，因此页面不得因取消而自动重放。
    const controller = new AbortController();
    repriceControllerRef.current = controller;
    try {
      // outcome 保存本次改价的直接结论；金额是服务端给出的元字符串，页面不重算。
      const outcome = await repriceResaleListedItem(purchaseId, price, true, { signal: controller.signal });
      if (controller.signal.aborted || !mountedRef.current) return null;
      setResult(outcome);
      return outcome;
    } catch (/* outcomeError 是本次改价失败原因；429 与 409 必须给出可区分的中文提示。 */ outcomeError) {
      if (isAbortError(outcomeError)) return null;
      if (mountedRef.current) setRepriceError(describeListedItemRepriceFailure(outcomeError));
      throw outcomeError;
    } finally {
      repriceInFlightRef.current = false;
      if (mountedRef.current) setRepricing(false);
    }
  }, []);

  useEffect(/* 当前副作用管理组件挂载状态，并在卸载时取消请求和推进代次。 */ () => {
    // mountedRef 在 effect 重新建立时恢复为可写状态，兼容 React StrictMode 的开发期模拟重挂载。
    mountedRef.current = true;
    return /* 当前清理函数释放所有请求控制器并推进代次。 */ () => {
      mountedRef.current = false;
      ++draftsGenerationRef.current;
      draftsControllerRef.current?.abort();
      repriceControllerRef.current?.abort();
    };
  }, []);

  return { drafts, checkingDrafts, repricing, repriceError, result, loadDraftsForReprice, repriceListedItem };
};
