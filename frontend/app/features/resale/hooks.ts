import { useCallback, useEffect, useRef, useState } from 'react';
import {
  addResaleCandidate,
  createResalePurchase,
  deleteResaleCandidate,
  deleteResalePurchase,
  getResaleCostSettings,
  listResaleAccountOptions,
  listResaleCandidates,
  listResalePurchases,
  saveResaleCostSettings,
  screenResaleCandidate,
  searchResaleMarket,
  updateResaleCandidateDecision,
  updateResalePurchase,
} from './api';
import type {
  ResaleAccountOption,
  ResaleCandidate,
  ResaleCandidateDecision,
  ResaleCostSettings,
  ResaleCostSettingsDraft,
  ResaleMarketSearchResult,
  ResalePurchase,
  ResalePurchaseDraft,
  ResalePurchaseStatus,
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

// isAbortError 判断取消请求错误，避免用户主动取消或切换筛选时弹出失败提示。
const isAbortError = (error: unknown): boolean => error instanceof Error && error.message.includes('取消');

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
  // error 保存最近一次真实请求失败的用户可见错误。
  const [error, setError] = useState('');
  // accountsControllerRef 保存当前账号读取控制器，重新读取时先取消旧请求。
  const accountsControllerRef = useRef<AbortController | null>(null);
  // searchControllerRef 保存当前搜索请求控制器，卸载时统一取消；同一时刻最多一个在飞搜索。
  const searchControllerRef = useRef<AbortController | null>(null);
  // accountsGenerationRef 标记账号读取的最新代次；账号读取允许多次并发，旧响应不能覆盖最新选项。
  const accountsGenerationRef = useRef(0);
  // mountedRef 防止卸载后的异步回调修改 React 状态。
  const mountedRef = useRef(true);
  // searchInFlightRef 记录搜索请求是否正在进行；守卫不依赖渲染时机，同一事件循环内的连点也能被拦截。
  const searchInFlightRef = useRef(false);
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

  useEffect(/* 当前副作用管理组件挂载状态，并在卸载时取消请求和推进代次。 */ () => {
    // mountedRef 在 effect 重新建立时恢复为可写状态，兼容 React StrictMode 的开发期模拟重挂载。
    mountedRef.current = true;
    return /* 当前清理函数释放所有请求控制器并推进账号读取代次。 */ () => {
      mountedRef.current = false;
      ++accountsGenerationRef.current;
      accountsControllerRef.current?.abort();
      searchControllerRef.current?.abort();
    };
  }, []);

  return { accounts, accountId, keyword, result, loadingAccounts, searching, error, changeAccountId, changeKeyword, loadAccounts, search };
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

  return { candidates, screeningResults, loading, saving, error, loadCandidates, addCandidate, changeDecision, removeCandidate, screenCandidate };
};
