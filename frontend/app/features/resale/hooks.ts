import { useCallback, useEffect, useRef, useState } from 'react';
import {
  createResalePurchase,
  deleteResalePurchase,
  getResaleCostSettings,
  listResalePurchases,
  saveResaleCostSettings,
  updateResalePurchase,
} from './api';
import type { ResaleCostSettings, ResaleCostSettingsDraft, ResalePurchase, ResalePurchaseDraft, ResalePurchaseStatus } from './types';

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
