import { useCallback, useEffect, useRef, useState } from 'react';
import {
  fetchResaleDraftPricingSummaries,
  fetchResaleReconcileCases,
  fetchResaleReconcileSettings,
  updateResaleReconcileCaseStatus,
  updateResaleReconcileSettings,
} from './reconcileApi';
import type {
  ResaleDraftPricingSummary,
  ResaleReconcileCase,
} from './reconcileTypes';

/** CANCELLED_REQUEST_MESSAGE 是共享契约请求层在外部信号中止时抛出的取消文案；取消判定只认这一条与 signal.aborted。 */
const CANCELLED_REQUEST_MESSAGE = '请求已取消';

/** isCancelledError 判断失败原因是否来自用户取消；超时等其他错误绝不当成取消吞掉。 */
const isCancelledError = (error: unknown): boolean => error instanceof Error && error.message === CANCELLED_REQUEST_MESSAGE;

/** reconcileErrorMessage 把任意失败原因转换为用户可读文案；非 Error 值回落到调用方给定的兜底提示。 */
const reconcileErrorMessage = (error: unknown, fallback: string): string => (error instanceof Error && error.message !== '' ? error.message : fallback);

/** ResaleReconcileSettingsHookResult 描述自动对账开关 Hook 返回的状态与写入动作。 */
export interface ResaleReconcileSettingsHookResult {
  /** enabled 是最近一次确认的开关状态；首次读取完成前为 false，与默认关闭语义一致。 */
  enabled: boolean;
  /** loading 表示首次开关读取正在进行。 */
  loading: boolean;
  /** saving 表示一次开关写入正在进行，用于禁用重复切换。 */
  saving: boolean;
  /** error 是最近一次读取或写入失败的用户可见原因；空串表示无错误。 */
  error: string;
  /** setEnabled 写入开关；成功后更新 enabled，失败时保持原值并写 error，绝不向外抛出未处理拒绝。 */
  setEnabled: (next: boolean) => Promise<void>;
}

/** ResaleReconcileCasesHookResult 描述待办列表 Hook 返回的列表、状态与动作。 */
export interface ResaleReconcileCasesHookResult {
  /** cases 是最近一次成功读取的待核对列表；读取前或失败后为空数组。 */
  cases: ResaleReconcileCase[];
  /** loading 表示待办列表读取正在进行。 */
  loading: boolean;
  /** processingId 是正在结案或忽略的待办主键；null 表示当前没有处理中的项，用于禁用对应按钮。 */
  processingId: number | null;
  /** error 是最近一次读取或状态更新失败的用户可见原因；空串表示无错误。 */
  error: string;
  /** updateStatus 结案或忽略一条待办；成功后从本地列表移除并返回 true，失败保留该项、写 error 并返回 false。 */
  updateStatus: (caseId: number, status: 'resolved' | 'dismissed') => Promise<boolean>;
  /** reload 重新读取一次待办列表；每次调用都推进代次，使在飞的旧请求失效。 */
  reload: () => void;
}

/** ResaleDraftPricingSummariesHookResult 描述草稿生效价汇总 Hook 返回的汇总表与失败提示。 */
export interface ResaleDraftPricingSummariesHookResult {
  /** summaries 以草稿主键为键保存生效价汇总；读取失败时为空对象。 */
  summaries: Record<number, ResaleDraftPricingSummary>;
  /** error 是最近一次读取失败的用户可见原因；空串表示无错误。 */
  error: string;
}

/**
 * useResaleReconcileSettings 管理自动对账开关的读取与写入。
 * 挂载时读取一次；写入只由使用者显式调用 setEnabled 触发，同一时刻只允许一次在飞写入，卸载时中止在飞请求。
 */
export const useResaleReconcileSettings = (): ResaleReconcileSettingsHookResult => {
  // enabled 是最近一次确认的开关状态；默认 false 与服务端默认关闭一致。
  const [enabled, setEnabledState] = useState(false);
  // loading 标记首次开关读取是否正在进行。
  const [loading, setLoading] = useState(true);
  // saving 标记一次开关写入是否正在进行。
  const [saving, setSaving] = useState(false);
  // error 是最近一次读取或写入失败的用户可见原因；空串表示无错误。
  const [error, setError] = useState('');
  // genRef 是请求代次计数器；只有最新代次的响应才允许写入读取状态。
  const genRef = useRef(0);
  // controllerRef 保存当前在飞读取的取消控制器，供卸载中止使用。
  const controllerRef = useRef<AbortController | null>(null);
  // savingControllerRef 保存当前在飞写入的取消控制器；非 null 即在飞，兼作连击守卫。
  const savingControllerRef = useRef<AbortController | null>(null);
  // mountedRef 标记组件是否仍处于挂载状态，避免卸载后迟到响应写入状态。
  const mountedRef = useRef(true);

  useEffect(() => /* 挂载时读取一次开关；卸载时推进代次并中止全部在飞请求 */ {
    mountedRef.current = true;
    // gen 是本次读取的代次快照，用于判断响应是否仍属最新请求。
    const gen = ++genRef.current;
    // controller 是本次读取的取消控制器。
    const controller = new AbortController();
    controllerRef.current = controller;
    setLoading(true);
    void (async () => /* loadSettings 读取开关并只写入最新代次的读取状态 */ {
      try {
        // result 是服务端返回的开关状态。
        const result = await fetchResaleReconcileSettings({ signal: controller.signal });
        if (!controller.signal.aborted && mountedRef.current && genRef.current === gen) {
          setEnabledState(result);
          setError('');
        }
      } catch (loadError /* loadError 是开关读取失败原因，取消时不写入错误 */) {
        if (!controller.signal.aborted && !isCancelledError(loadError) && mountedRef.current && genRef.current === gen) {
          setError(reconcileErrorMessage(loadError, '读取自动对账开关失败'));
        }
      } finally {
        if (mountedRef.current && genRef.current === gen) setLoading(false);
      }
    })();
    return () => /* 卸载清理：标记已卸载、推进代次并中止在飞请求 */ {
      mountedRef.current = false;
      ++genRef.current;
      controllerRef.current?.abort();
      controllerRef.current = null;
      savingControllerRef.current?.abort();
      savingControllerRef.current = null;
    };
  }, []);

  // setEnabled 写入开关；在飞守卫拦截重复提交，成功后更新开关，失败时保持原值并写 error。
  const setEnabled = useCallback(async (next: boolean): Promise<void> => /* 写入一次开关状态，全程不向外抛出 */ {
    if (savingControllerRef.current !== null) return;
    // controller 是本次写入的取消控制器，同时作为槽位占用凭证。
    const controller = new AbortController();
    savingControllerRef.current = controller;
    setSaving(true);
    setError('');
    try {
      // result 是服务端确认后的开关状态。
      const result = await updateResaleReconcileSettings(next, { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current) {
        setEnabledState(result);
        setError('');
      }
    } catch (saveError /* saveError 是开关写入失败原因，取消时保持静默 */) {
      if (!controller.signal.aborted && !isCancelledError(saveError) && mountedRef.current) {
        setError(reconcileErrorMessage(saveError, '保存自动对账开关失败，已保持原设置'));
      }
    } finally {
      if (savingControllerRef.current === controller) {
        savingControllerRef.current = null;
        if (mountedRef.current) setSaving(false);
      }
    }
  }, []);

  return { enabled, loading, saving, error, setEnabled };
};

/**
 * useResaleReconcileCases 管理待核对列表的读取与逐条状态更新。
 * 挂载与 refreshToken 变化时重新读取 pending 列表；读取受代次保护，晚到的旧响应不得覆盖新列表。
 */
export const useResaleReconcileCases = (refreshToken: number): ResaleReconcileCasesHookResult => {
  // cases 是最近一次成功读取的待核对列表。
  const [cases, setCases] = useState<ResaleReconcileCase[]>([]);
  // loading 标记待办列表读取是否正在进行。
  const [loading, setLoading] = useState(true);
  // processingId 是正在结案或忽略的待办主键；null 表示没有处理中的项。
  const [processingId, setProcessingId] = useState<number | null>(null);
  // error 是最近一次读取或状态更新失败的用户可见原因。
  const [error, setError] = useState('');
  // genRef 是读取代次计数器；只有最新代次的响应才允许写入列表与 loading。
  const genRef = useRef(0);
  // controllerRef 保存当前在飞读取的取消控制器。
  const controllerRef = useRef<AbortController | null>(null);
  // updateControllerRef 保存当前在飞状态更新的取消控制器；非 null 即在飞。
  const updateControllerRef = useRef<AbortController | null>(null);
  // mountedRef 标记组件是否仍处于挂载状态。
  const mountedRef = useRef(true);

  // load 读取一次 pending 列表；每次调用都推进代次并中止上一笔在飞读取，晚到的旧响应不得写入状态。
  const load = useCallback(/* loadCallback 读取一次 pending 列表并推进代次。 */ (): void => {
    // gen 是本次读取的代次快照。
    const gen = ++genRef.current;
    controllerRef.current?.abort();
    // controller 是本次读取的取消控制器。
    const controller = new AbortController();
    controllerRef.current = controller;
    setLoading(true);
    void (async () => /* fetchCases 等待待办列表并只写入最新代次的读取结果 */ {
      try {
        // result 是服务端返回的待核对列表。
        const result = await fetchResaleReconcileCases('pending', { signal: controller.signal });
        if (!controller.signal.aborted && mountedRef.current && genRef.current === gen) {
          setCases(result);
          setError('');
        }
      } catch (loadError /* loadError 是待办列表读取失败原因，取消时不写入错误 */) {
        if (!controller.signal.aborted && !isCancelledError(loadError) && mountedRef.current && genRef.current === gen) {
          setError(reconcileErrorMessage(loadError, '读取对账待办失败'));
        }
      } finally {
        if (mountedRef.current && genRef.current === gen) setLoading(false);
      }
    })();
  }, []);

  useEffect(() => /* 挂载时标记挂载状态，卸载时推进代次并中止全部在飞请求 */ {
    mountedRef.current = true;
    return () => /* 卸载清理：使全部迟到响应失效并中止在飞请求 */ {
      mountedRef.current = false;
      ++genRef.current;
      controllerRef.current?.abort();
      controllerRef.current = null;
      updateControllerRef.current?.abort();
      updateControllerRef.current = null;
    };
  }, []);

  useEffect(() => /* 挂载与 refreshToken 变化时各重新读取一次待办列表 */ {
    load();
  }, [refreshToken, load]);

  // updateStatus 结案或忽略一条待办；成功后从本地列表移除并返回 true，失败保留该项并返回 false。
  const updateStatus = useCallback(async (caseId: number, status: 'resolved' | 'dismissed'): Promise<boolean> => /* 处理一条待办并返回成败 */ {
    if (updateControllerRef.current !== null) return false;
    // controller 是本次状态更新的取消控制器，同时作为槽位占用凭证。
    const controller = new AbortController();
    updateControllerRef.current = controller;
    setProcessingId(caseId);
    setError('');
    try {
      await updateResaleReconcileCaseStatus(caseId, status, { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current) {
        setCases(/* current 是更新前的待办列表，只移除已处理的那一项。 */ current => current.filter(/* item 是列表中逐条比对待办。 */ item => item.id !== caseId));
        setError('');
      }
      return true;
    } catch (updateError /* updateError 是状态更新失败原因，取消时保持静默 */) {
      if (!controller.signal.aborted && !isCancelledError(updateError) && mountedRef.current) {
        setError(reconcileErrorMessage(updateError, '更新对账待办状态失败'));
      }
      return false;
    } finally {
      if (updateControllerRef.current === controller) {
        updateControllerRef.current = null;
        if (mountedRef.current) setProcessingId(null);
      }
    }
  }, []);

  return { cases, loading, processingId, error, updateStatus, reload: load };
};

/**
 * useResaleDraftPricingSummaries 挂载时读取一次全部草稿的生效价汇总并整理为以草稿主键为键的表。
 * 读取受代次保护；失败时汇总表为空对象并给出可读提示，不向外抛出。
 */
export const useResaleDraftPricingSummaries = (): ResaleDraftPricingSummariesHookResult => {
  // summaries 以草稿主键为键保存生效价汇总；读取前为空对象。
  const [summaries, setSummaries] = useState<Record<number, ResaleDraftPricingSummary>>({});
  // error 是最近一次读取失败的用户可见原因；空串表示无错误。
  const [error, setError] = useState('');
  // genRef 是读取代次计数器；只有最新代次的响应才允许写入汇总表。
  const genRef = useRef(0);
  // controllerRef 保存当前在飞读取的取消控制器。
  const controllerRef = useRef<AbortController | null>(null);
  // mountedRef 标记组件是否仍处于挂载状态。
  const mountedRef = useRef(true);

  useEffect(() => /* 挂载时读取一次生效价汇总；卸载时推进代次并中止在飞请求 */ {
    mountedRef.current = true;
    // gen 是本次读取的代次快照。
    const gen = ++genRef.current;
    // controller 是本次读取的取消控制器。
    const controller = new AbortController();
    controllerRef.current = controller;
    void (async () => /* loadSummaries 读取汇总并只写入最新代次的结果 */ {
      try {
        // result 是服务端返回的生效价汇总数组。
        const result = await fetchResaleDraftPricingSummaries({ signal: controller.signal });
        if (!controller.signal.aborted && mountedRef.current && genRef.current === gen) {
          // next 是以草稿主键为键整理后的汇总表；后出现的同主键记录覆盖先出现的。
          const next: Record<number, ResaleDraftPricingSummary> = {};
          for (const /* summary 是数组中逐条生效价汇总。 */ summary of result) next[summary.draftId] = summary;
          setSummaries(next);
          setError('');
        }
      } catch (loadError /* loadError 是汇总读取失败原因，取消时不写入错误 */) {
        if (!controller.signal.aborted && !isCancelledError(loadError) && mountedRef.current && genRef.current === gen) {
          setSummaries({});
          setError(reconcileErrorMessage(loadError, '读取草稿生效价汇总失败'));
        }
      }
    })();
    return () => /* 卸载清理：使迟到响应失效并中止在飞请求 */ {
      mountedRef.current = false;
      ++genRef.current;
      controllerRef.current?.abort();
      controllerRef.current = null;
    };
  }, []);

  return { summaries, error };
};
