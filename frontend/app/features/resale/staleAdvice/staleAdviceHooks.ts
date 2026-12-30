import { useCallback, useEffect, useRef, useState } from 'react';
import {
  getManagedRepricePolicies,
  getManagedRepriceSettings,
  putManagedRepriceSettings,
  requestResaleCopyAdvice,
  requestResaleStaleAdvice,
  resetManagedRepriceCircuit,
  runManagedRepriceOnce,
  upsertManagedRepricePolicy,
} from './staleAdviceApi';
import type {
  StaleCopyAdvice,
  StaleLadderAdvice,
  StaleManagedCircuit,
  StaleManagedPolicy,
  StaleManagedPolicyInput,
  StaleManagedRunResult,
  StaleManagedSettings,
} from './staleAdviceTypes';

/** CANCELLED_REQUEST_MESSAGE 是共享契约请求层在外部信号中止时抛出的取消文案。 */
const CANCELLED_REQUEST_MESSAGE = '请求已取消';

/** isCancelledRequestError 判断失败是否来自调用方主动中止；超时等其他错误不会被静默吞掉。 */
const isCancelledRequestError = (error: unknown): boolean =>
  error instanceof Error && error.message === CANCELLED_REQUEST_MESSAGE;

/** staleAdviceErrorMessage 提取非空错误消息；非 Error 或空消息时回落到给定业务兜底文案。 */
const staleAdviceErrorMessage = (error: unknown, fallback: string): string =>
  (error instanceof Error && error.message.trim() !== '' ? error.message : fallback);

/** isHttpConflictError 结构化识别 HTTP 409 冲突错误，Hook 无需直接依赖底层 HTTP 客户端模块。 */
const isHttpConflictError = (error: unknown): boolean =>
  typeof error === 'object' && error !== null && 'status' in error &&
  (error as { /** status 是待判定的 HTTP 状态码字段。 */ status?: unknown }).status === 409;

/** StaleManagedPanelHookResult 描述托管面板 Hook 暴露的设置、策略、熔断、执行状态与操作函数。 */
export interface StaleManagedPanelHookResult {
  /** settingsEnabled 是全局托管开关状态，初始默认 false，与服务端默认关闭一致。 */
  settingsEnabled: boolean;
  /** circuits 是服务端返回的账号熔断状态列表（来自 settings.circuits），非 null 数组。 */
  circuits: StaleManagedCircuit[];
  /** policies 是白名单策略列表，非 null 数组。 */
  policies: StaleManagedPolicy[];
  /** loading 表示初始 settings 或 policies 读取正在进行。 */
  loading: boolean;
  /** saving 表示开关、策略写入、熔断复位或单轮执行正在进行。 */
  saving: boolean;
  /** running 表示一轮托管检查正在进行。 */
  running: boolean;
  /** error 是最近一次读取或写操作失败的用户可见提示；空串表示无错误。 */
  error: string;
  /** notice 是最近一次成功操作或状态说明的用户可见提示；空串表示无提示。 */
  notice: string;
  /** runResult 是最近一次单轮托管检查成功返回的结果；尚未执行或失败清空后为 null。 */
  runResult: StaleManagedRunResult | null;
  /** toggleEnabled 切换全局托管开关；失败时回滚到原值并设置 error。 */
  toggleEnabled: (next: boolean) => Promise<boolean>;
  /** upsertPolicy 新增或更新白名单策略；成功后刷新策略列表与熔断设置。 */
  upsertPolicy: (input: StaleManagedPolicyInput) => Promise<boolean>;
  /** pausePolicy 暂停指定白名单单品，沿用原最低托管价、单次最大降幅和间隔天数提交 enabled:false。 */
  pausePolicy: (policy: StaleManagedPolicy) => Promise<boolean>;
  /** resetCircuit 在组件完成二次确认后复位指定账号熔断，并刷新设置与策略列表。 */
  resetCircuit: (cookieId: string) => Promise<boolean>;
  /** runOnce 执行一轮托管检查；HTTP 409 设置「正在执行中」提示，circuitTripped 时设置人工核对提示。 */
  runOnce: () => Promise<StaleManagedRunResult | null>;
  /** reload 重新读取设置与策略列表；推进读取代次使旧读取失效。 */
  reload: () => void;
}

/** StaleAdviceRequestHookResult 描述调价参谋手动请求 Hook 的状态与动作。 */
export interface StaleAdviceRequestHookResult {
  /** staleAdvice 是最近一次成功生成的调价参谋建议；未生成或已重置时为 null。 */
  staleAdvice: StaleLadderAdvice | null;
  /** staleLoading 表示调价参谋请求正在进行。 */
  staleLoading: boolean;
  /** staleError 是最近一次调价参谋请求失败的用户可见原因；空串表示无错误。 */
  staleError: string;
  /** requestStaleAdvice 仅在手动调用时发起调价参谋请求；切换采购单会推进代次使旧响应失效。 */
  requestStaleAdvice: (purchaseId: number) => Promise<StaleLadderAdvice | null>;
  /** resetStaleAdvice 清空当前调价参谋结果与错误并中止在飞请求，供切换压货项时调用。 */
  resetStaleAdvice: () => void;
  /** resetForPurchase 供外部按采购单显式切换上下文，语义与 resetStaleAdvice 相同。 */
  resetForPurchase: (purchaseId: number) => void;
}

/** CopyAdviceRequestHookResult 描述换题文案手动请求 Hook 的状态与动作。 */
export interface CopyAdviceRequestHookResult {
  /** copyAdvice 是最近一次成功生成的换题文案建议；未生成或已重置时为 null。 */
  copyAdvice: StaleCopyAdvice | null;
  /** copyLoading 表示换题文案建议正在进行。 */
  copyLoading: boolean;
  /** copyError 是最近一次换题文案请求失败的用户可见原因；空串表示无错误。 */
  copyError: string;
  /** requestCopyAdvice 仅在手动调用时发起换题文案请求；切换采购单会推进代次使旧响应失效。 */
  requestCopyAdvice: (purchaseId: number) => Promise<StaleCopyAdvice | null>;
  /** resetCopyAdvice 清空当前换题文案结果与错误并中止在飞请求，供切换压货项时调用。 */
  resetCopyAdvice: () => void;
  /** resetForPurchase 供外部按采购单显式切换上下文，语义与 resetCopyAdvice 相同。 */
  resetForPurchase: (purchaseId: number) => void;
}

/** abortRef 中止给定 ref 中保存的在飞控制器并置空，统一卸载、重请求与重置时的取消路径。 */
const abortRef = (ref: { /** current 是待中止的控制器引用槽位。 */ current: AbortController | null }): void => {
  // current 是 ref 中当前保存的取消控制器实例。
  const current = ref.current;
  if (current !== null) current.abort();
  ref.current = null;
};

/** ManualAdviceState 是调价与换题共用的内部手动请求状态与动作集合。 */
interface ManualAdviceState<T> {
  /** advice 是最新有效建议结果；未生成或已清空时为 null。 */
  advice: T | null;
  /** loading 表示建议请求是否在飞。 */
  loading: boolean;
  /** error 是可见错误原因；空串表示无错误。 */
  error: string;
  /** request 手动发起指定采购单的建议请求。 */
  request: (purchaseId: number) => Promise<T | null>;
  /** reset 清空结果、中止在飞请求并推进代次。 */
  reset: () => void;
}

/** useManualAdviceRequest 管理调价/换题共用的手动请求状态机；绝不自动发 POST，卸载或重新请求时中止并丢弃迟到响应。 */
const useManualAdviceRequest = <T,>(
  /* fetcher 是具体建议接口的适配器函数，接收采购单主键与取消信号。 */ fetcher: (
    /* purchaseId 是目标采购单主键。 */ purchaseId: number,
    /* options 携带本次请求的中止信号。 */ options: {
      /** signal 用于在卸载、切换采购单或重新发起时取消本次建议 HTTP 请求。 */
      signal: AbortSignal;
    },
  ) => Promise<T>,
  /* fallbackError 是请求失败且缺少可读消息时展示的兜底文案。 */ fallbackError: string,
): ManualAdviceState<T> => {
  // advice 保存最新有效建议结果；setAdvice 写入新结果或清空。
  const [advice, setAdvice] = useState<T | null>(null);
  // loading 标记建议请求是否在飞；setLoading 更新在飞标记。
  const [loading, setLoading] = useState(false);
  // error 保存可见错误原因；setError 写入或清空错误文案。
  const [error, setError] = useState('');
  // genRef 是请求代次计数器；每次请求、重置或卸载都推进它，因此 genRef.current === gen 即代表仍挂载且为最新代次。
  const genRef = useRef(0);
  // controllerRef 保存当前在飞请求的取消控制器。
  const controllerRef = useRef<AbortController | null>(null);

  useEffect(() => /* 卸载时推进代次并中止在飞请求；挂载与 StrictMode 重挂载均不发起任何建议请求 */ () => /* 卸载清理使全部在飞与迟到响应失效 */ {
    ++genRef.current;
    abortRef(controllerRef);
  }, []);

  // reset 清空结果并推进代次；供切换压货项、手动清除或 resetForPurchase 调用。
  const reset = useCallback(/* 清空建议状态并使旧请求失效 */ (): void => {
    ++genRef.current;
    abortRef(controllerRef);
    setAdvice(null);
    setLoading(false);
    setError('');
  }, []);

  // request 手动发起指定采购单的建议请求；新请求推进代次并中止旧请求，只有最新代次允许写入状态。
  const request = useCallback(/* 手动触发指定采购单的建议请求并管理代次与取消。 */ async (purchaseId: number): Promise<T | null> => {
    // gen 是本次请求的代次快照。
    const gen = ++genRef.current;
    abortRef(controllerRef);
    // controller 是本次请求的取消控制器。
    const controller = new AbortController();
    controllerRef.current = controller;
    setLoading(true);
    setError('');
    try {
      // result 是服务端返回的建议模型。
      const result = await fetcher(purchaseId, { signal: controller.signal });
      if (!controller.signal.aborted && genRef.current === gen) {
        setAdvice(result);
        setError('');
        return result;
      }
      return null;
    } catch (requestError /* requestError 是建议生成失败原因，主动取消不写入错误 */) {
      if (!controller.signal.aborted && !isCancelledRequestError(requestError) && genRef.current === gen) {
        setError(staleAdviceErrorMessage(requestError, fallbackError));
      }
      return null;
    } finally {
      if (controllerRef.current === controller) controllerRef.current = null;
      if (genRef.current === gen) setLoading(false);
    }
  }, [fetcher, fallbackError]);

  return { advice, loading, error, request, reset };
};

/** useStaleAdviceRequest 管理滞销调价参谋建议的手动请求生命周期；绝不在 useEffect 中自动发起 POST。 */
export const useStaleAdviceRequest = (): StaleAdviceRequestHookResult => {
  // state 是调价参谋共用手动状态机实例。
  const state = useManualAdviceRequest<StaleLadderAdvice>(requestResaleStaleAdvice, '调价建议生成失败');
  return {
    staleAdvice: state.advice,
    staleLoading: state.loading,
    staleError: state.error,
    requestStaleAdvice: state.request,
    resetStaleAdvice: state.reset,
    resetForPurchase: state.reset,
  };
};

/** useCopyAdviceRequest 管理换题文案建议的手动请求生命周期；绝不在 useEffect 中自动发起 POST。 */
export const useCopyAdviceRequest = (): CopyAdviceRequestHookResult => {
  // state 是换题文案共用手动状态机实例。
  const state = useManualAdviceRequest<StaleCopyAdvice>(requestResaleCopyAdvice, '换题建议生成失败');
  return {
    copyAdvice: state.advice,
    copyLoading: state.loading,
    copyError: state.error,
    requestCopyAdvice: state.request,
    resetCopyAdvice: state.reset,
    resetForPurchase: state.reset,
  };
};

/** fetchManagedSnapshot 并行读取设置与策略列表（可带取消信号）。 */
const fetchManagedSnapshot = (/* signal 可选，用于初始加载与手动刷新时的取消控制。 */ signal?: AbortSignal): Promise<[StaleManagedSettings, StaleManagedPolicy[]]> =>
  Promise.all([
    getManagedRepriceSettings(signal !== undefined ? { signal } : undefined),
    getManagedRepricePolicies(signal !== undefined ? { signal } : undefined),
  ]);

/** applyManagedSnapshot 把最新设置与策略列表原子写入对应 React 状态槽位。 */
const applyManagedSnapshot = (
  /* snapshot 是并行读取返回的设置与策略列表二元组。 */ snapshot: [StaleManagedSettings, StaleManagedPolicy[]],
  /* setEnabled 是写入全局托管开关的 setter。 */ setEnabled: (enabled: boolean) => void,
  /* setCircuits 是写入熔断列表的 setter。 */ setCircuits: (circuits: StaleManagedCircuit[]) => void,
  /* setPolicies 是写入白名单列表的 setter。 */ setPolicies: (policies: StaleManagedPolicy[]) => void,
): void => {
  setEnabled(snapshot[0].enabled);
  setCircuits(snapshot[0].circuits);
  setPolicies(snapshot[1]);
};

/** useManagedRepricePanel 管理托管设置、白名单策略、熔断复位与手动单轮检查；初始并行加载，绝不轮询或自动执行托管。 */
export const useManagedRepricePanel = (): StaleManagedPanelHookResult => {
  // settingsEnabled 保存全局托管开关，初始默认 false。
  const [settingsEnabled, setSettingsEnabled] = useState(false);
  // circuits 保存账号熔断状态列表，供面板展示熔断原因与复位入口。
  const [circuits, setCircuits] = useState<StaleManagedCircuit[]>([]);
  // policies 保存白名单策略列表，初始为空数组。
  const [policies, setPolicies] = useState<StaleManagedPolicy[]>([]);
  // loading 标记初始设置与策略读取是否正在进行。
  const [loading, setLoading] = useState(true);
  // saving 标记写操作（开关/策略/熔断复位）是否正在进行。
  const [saving, setSaving] = useState(false);
  // running 标记单轮托管检查是否正在进行。
  const [running, setRunning] = useState(false);
  // error 保存最近一次读取或写操作失败的提示文案。
  const [error, setError] = useState('');
  // notice 保存最近一次操作成功或执行状态提示文案。
  const [notice, setNotice] = useState('');
  // runResult 保存最近一次单轮托管检查的返回结果。
  const [runResult, setRunResult] = useState<StaleManagedRunResult | null>(null);
  // genRef 是读取代次计数器；初始加载、reload、写操作或卸载都会推进它，因此 genRef.current === gen 即代表仍挂载且为最新代次。
  const genRef = useRef(0);
  // loadControllerRef 保存当前读取批次的取消控制器。
  const loadControllerRef = useRef<AbortController | null>(null);
  // isCurrent 判断给定代次当前是否仍可写入状态（卸载会推进代次，故代次相等已蕴含仍挂载）。
  const isCurrent = useCallback(/* gen 是待校验的读取代次快照。 */ (gen: number): boolean => genRef.current === gen, []);

  // loadPanel 并行读取设置与策略列表，只把最新代次的结果写入状态。
  const loadPanel = useCallback(/* 并行拉取托管设置与白名单列表并做代次保护 */ (): void => {
    // gen 是本次读取的代次快照。
    const gen = ++genRef.current;
    abortRef(loadControllerRef);
    // controller 是本次并行读取共享的取消控制器。
    const controller = new AbortController();
    loadControllerRef.current = controller;
    setLoading(true);
    setError('');
    void (async () => /* 并行等待两个本地只读接口，任一失败都展示明确错误 */ {
      try {
        // snapshot 是并行请求返回的设置与策略二元组。
        const snapshot = await fetchManagedSnapshot(controller.signal);
        if (!controller.signal.aborted && isCurrent(gen)) {
          applyManagedSnapshot(snapshot, setSettingsEnabled, setCircuits, setPolicies);
          setError('');
        }
      } catch (loadError /* loadError 是设置或白名单读取失败原因，取消时保持静默 */) {
        if (!controller.signal.aborted && !isCancelledRequestError(loadError) && isCurrent(gen)) {
          setError(staleAdviceErrorMessage(loadError, '读取托管数据失败'));
        }
      } finally {
        if (isCurrent(gen)) setLoading(false);
      }
    })();
  }, [isCurrent]);

  useEffect(() => /* 挂载时并行加载一次设置与白名单；卸载时中止读取并推进代次 */ {
    loadPanel();
    return () => /* 卸载清理：推进代次使迟到响应失效并中止在飞读取 */ {
      ++genRef.current;
      abortRef(loadControllerRef);
    };
  }, [loadPanel]);

  // toggleEnabled 切换全局开关：先乐观更新，成功后采用服务端确认值；失败回滚并写入错误提示。
  const toggleEnabled = useCallback(/* 乐观切换全局托管开关，写入失败时回滚并给出提示。 */ async (next: boolean): Promise<boolean> => {
    // previous 是切换前的开关快照，用于 PUT 失败时精确回滚。
    const previous = settingsEnabled;
    // gen 是本次写操作对应的读取代次，成功后使此前未完成的旧读取失效。
    const gen = ++genRef.current;
    setSettingsEnabled(next);
    setSaving(true);
    setError('');
    setNotice('');
    try {
      // confirmed 是服务端确认后的最新设置与熔断列表。
      const confirmed = await putManagedRepriceSettings(next);
      if (isCurrent(gen)) {
        setSettingsEnabled(confirmed.enabled);
        setCircuits(confirmed.circuits);
        setNotice(confirmed.enabled ? '已开启全局托管改价' : '已关闭全局托管改价');
      }
      return true;
    } catch (saveError /* saveError 是开关写入失败原因，需要回滚到切换前状态 */) {
      if (isCurrent(gen)) {
        setSettingsEnabled(previous);
        setError(`保存托管全局开关失败，已恢复原设置：${staleAdviceErrorMessage(saveError, '操作失败')}`);
      }
      return false;
    } finally {
      if (isCurrent(gen)) setSaving(false);
    }
  }, [isCurrent, settingsEnabled]);

  // runRefreshingAction 执行写操作并在当前代次内刷新设置与白名单快照、写入成功提示；失败写错误兜底。
  const runRefreshingAction = useCallback(/* action 是具体写请求；successNotice 是成功提示；fallbackError 是失败兜底文案。 */ async (
    action: () => Promise<unknown>,
    successNotice: string,
    fallbackError: string,
  ): Promise<boolean> => {
    // gen 是本次写操作对应的代次快照。
    const gen = ++genRef.current;
    setSaving(true);
    setError('');
    setNotice('');
    try {
      await action();
      if (!isCurrent(gen)) return true;
      // snapshot 是写入成功后重新拉取的最新设置与白名单（策略上的 circuitOpen 同步更新）。
      const snapshot = await fetchManagedSnapshot();
      if (isCurrent(gen)) {
        applyManagedSnapshot(snapshot, setSettingsEnabled, setCircuits, setPolicies);
        setNotice(successNotice);
      }
      return true;
    } catch (saveError /* saveError 是写请求或后续刷新失败原因 */) {
      if (isCurrent(gen)) setError(staleAdviceErrorMessage(saveError, fallbackError));
      return false;
    } finally {
      if (isCurrent(gen)) setSaving(false);
    }
  }, [isCurrent]);

  // upsertPolicy 提交白名单新增或更新，成功后刷新白名单与设置熔断状态。
  const upsertPolicy = useCallback(/* 提交单条白名单策略并刷新设置与白名单列表。 */ (input: StaleManagedPolicyInput): Promise<boolean> =>
    runRefreshingAction(
      () => /* 调用后端托管白名单保存接口提交当前策略参数。 */ upsertManagedRepricePolicy(input),
      input.enabled ? '白名单策略已保存并启用' : '白名单策略已保存（未启用）',
      '保存白名单失败',
    ), [runRefreshingAction]);

  // pausePolicy 按原价格与门槛参数提交 enabled:false，避免暂停时误改用户已设的底价。
  const pausePolicy = useCallback(/* 保留原价格与门槛参数，仅把目标白名单策略停用。 */ (policy: StaleManagedPolicy): Promise<boolean> =>
    upsertPolicy({
      purchaseId: policy.purchaseId,
      minPrice: policy.minPrice,
      maxSingleDropBps: policy.maxSingleDropBps,
      minIntervalDays: policy.minIntervalDays,
      enabled: false,
    }), [upsertPolicy]);

  // resetCircuit 在组件完成二次确认后调用，提交复位并刷新设置与白名单的熔断状态。
  const resetCircuit = useCallback(/* 经上层二次确认后复位指定账号熔断并重新拉取状态。 */ (cookieId: string): Promise<boolean> =>
    runRefreshingAction(
      () => /* 调用后端托管熔断复位接口清除指定账号熔断状态。 */ resetManagedRepriceCircuit(cookieId),
      `账号 ${cookieId} 熔断已复位`,
      '熔断复位失败',
    ), [runRefreshingAction]);

  // runOnce 手动执行一轮托管检查；处理 409 重入冲突与熔断结果提示，并刷新熔断列表。
  const runOnce = useCallback(/* 手动执行一轮托管检查并处理 409 冲突与熔断提示。 */ async (): Promise<StaleManagedRunResult | null> => {
    if (running) return null;
    // gen 是本次执行对应的读取代次快照；刷新设置失败时不覆盖已拿到的 run 结果。
    const gen = ++genRef.current;
    setRunning(true);
    setError('');
    setNotice('');
    setRunResult(null);
    try {
      // result 是服务端完成的一轮托管检查结果。
      const result = await runManagedRepriceOnce();
      if (isCurrent(gen)) {
        setRunResult(result);
        if (result.circuitTripped) {
          setNotice('已触发熔断（已熔断），请人工核对');
        } else {
          setNotice(`托管检查完成：${result.status}，${result.reason}`);
        }
      }
      try {
        // settingsResult 是执行后最新的设置与账号熔断列表。
        const settingsResult = await getManagedRepriceSettings();
        if (isCurrent(gen)) setCircuits(settingsResult.circuits);
      } catch {
        // 设置刷新失败不影响已获得的托管执行结果展示。
      }
      return result;
    } catch (runError /* runError 是单轮执行失败原因，409 表示已有托管任务正在执行 */) {
      if (isCurrent(gen)) {
        if (isHttpConflictError(runError)) {
          setNotice('托管改价正在执行中，请稍后查看');
        } else {
          setError(staleAdviceErrorMessage(runError, '托管检查失败'));
        }
      }
      return null;
    } finally {
      if (isCurrent(gen)) setRunning(false);
    }
  }, [isCurrent, running]);

  return {
    settingsEnabled,
    circuits,
    policies,
    loading,
    saving,
    running,
    error,
    notice,
    runResult,
    toggleEnabled,
    upsertPolicy,
    pausePolicy,
    resetCircuit,
    runOnce,
    reload: loadPanel,
  };
};
