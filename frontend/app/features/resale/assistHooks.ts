import { useCallback, useEffect, useRef, useState } from 'react';
import {
  addResaleCandidateWithImages,
  adviseResalePricing,
  denoiseResaleMarketSamples,
  prefillResaleInspectionVision,
} from './assistApi';
import {
  RESALE_ASSIST_IMAGE_MAX,
  RESALE_MARKET_DENOISE_LIMIT,
  RESALE_MARKET_KEYWORD_MAX_CHARS,
  type ResaleCandidateEntryHookResult,
  type ResaleCandidateWithImages,
  type ResaleMarketDenoise,
  type ResaleMarketDenoiseHookResult,
  type ResalePricingAdvice,
  type ResalePricingAdviceHookResult,
  type ResaleVisionPrefill,
  type ResaleVisionPrefillHookResult,
} from './assistTypes';
import {
  RESALE_NOTE_MAX_CHARS,
  RESALE_RAW_TEXT_MAX_CHARS,
  RESALE_SERIAL_NO_MAX_CHARS,
  type ResaleInspectionDraft,
} from './types';

/** CANCELLED_REQUEST_MESSAGE 是共享契约请求层在外部信号中止时抛出的取消文案；取消判定只认这一条与 signal.aborted。 */
const CANCELLED_REQUEST_MESSAGE = '请求已取消';

/** isCancelledError 判断失败原因是否来自用户取消；超时等其他错误绝不当成取消吞掉。 */
const isCancelledError = (error: unknown): boolean => error instanceof Error && error.message === CANCELLED_REQUEST_MESSAGE;

/** ResalePricingControllerEntry 保存单个采购单在飞定价建议请求的取消控制器与创建代次。 */
interface ResalePricingControllerEntry {
  /** controller 是本次定价建议请求的取消控制器，用于卸载中止与代次身份比对。 */
  controller: AbortController;
  /** gen 是创建该条目时递增的全局代次，便于调试时区分新旧请求。 */
  gen: number;
}

/**
 * applyVisionPrefillToDraft 把视觉预填建议合并进验货草稿并返回新对象，绝不修改入参草稿。
 * 只回填配件、序列号和疑似瑕疵三个文本字段；结论、是否拆封、实拍图与验货时间原样保留。
 * 外观建议不回填瑕疵说明，由面板单独展示供人工核对，避免把画面描述误当成已确认瑕疵。
 */
export const applyVisionPrefillToDraft = (draft: ResaleInspectionDraft, prefill: ResaleVisionPrefill): ResaleInspectionDraft => {
  // trimmedAccessories 是去除首尾空白后的配件建议文本；为空时不覆盖原草稿。
  const trimmedAccessories = prefill.accessories.trim();
  // trimmedSerialNo 是去除首尾空白后的序列号建议文本；为空时不覆盖原草稿。
  const trimmedSerialNo = prefill.serialNo.trim();
  // trimmedDefects 是去除首尾空白后的疑似瑕疵建议文本；为空时不覆盖原草稿。
  const trimmedDefects = prefill.suspectedDefects.trim();
  return {
    ...draft,
    accessories: trimmedAccessories !== '' ? trimmedAccessories.slice(0, RESALE_NOTE_MAX_CHARS) : draft.accessories,
    serialNo: trimmedSerialNo !== '' ? trimmedSerialNo.slice(0, RESALE_SERIAL_NO_MAX_CHARS) : draft.serialNo,
    flawNote: trimmedDefects !== '' ? trimmedDefects.slice(0, RESALE_NOTE_MAX_CHARS) : draft.flawNote,
    imageIds: [...draft.imageIds],
  };
};

/**
 * useResaleCandidateEntry 管理带实拍图候选录入的提交状态。
 * 请求只由用户显式调用 submit 触发；同一时刻只允许一次在飞提交，卸载时中止在飞请求。
 */
export const useResaleCandidateEntry = (onSuccess: () => void | Promise<void>): ResaleCandidateEntryHookResult => {
  // saving 标记一次录入请求是否正在进行，用于页面禁用重复提交。
  const [saving, setSaving] = useState(false);
  // inFlightControllerRef 保存当前在飞请求的取消控制器；非 null 即在飞，兼作连击守卫与卸载中止句柄。
  const inFlightControllerRef = useRef<AbortController | null>(null);
  // mountedRef 标记组件是否仍处于挂载状态，避免卸载后迟到响应写入状态。
  const mountedRef = useRef(true);
  // onSuccessRef 始终指向最新的刷新回调，使 submit 保持稳定引用而不必因回调身份变化重建。
  const onSuccessRef = useRef(onSuccess);
  onSuccessRef.current = onSuccess;

  useEffect(() => /* 挂载时置位标记，卸载时清除标记并中止在飞录入请求 */ {
    mountedRef.current = true;
    return () => /* 卸载清理：标记已卸载并中止在飞请求 */ {
      mountedRef.current = false;
      inFlightControllerRef.current?.abort();
      inFlightControllerRef.current = null;
    };
  }, []);

  // submit 是稳定的提交函数：在飞守卫或取消时返回 null，真实失败原样抛出。
  const submit = useCallback(/* 提交一次带图候选录入；在飞守卫或取消时返回 null，真实失败原样抛出 */ async (rawText: string, imageIDs: number[]): Promise<ResaleCandidateWithImages | null> => {
    if (inFlightControllerRef.current !== null) return null;
    // trimmed 是去除首尾空白后的候选原文，用于空值与长度校验，并作为请求原文提交。
    const trimmed = rawText.trim();
    // imageList 是复制后的图片主键数组，避免调用方后续修改影响本次请求。
    const imageList = [...imageIDs];
    if (trimmed === '' && imageList.length === 0) throw new Error('请粘贴卖家原文或至少选择一张实拍图');
    if (trimmed.length > RESALE_RAW_TEXT_MAX_CHARS) throw new Error('候选原文超过长度上限');
    if (imageList.length > RESALE_ASSIST_IMAGE_MAX) throw new Error('单次最多选择 20 张实拍图');
    // controller 是本次录入请求的取消控制器，同时作为槽位占用凭证。
    const controller = new AbortController();
    inFlightControllerRef.current = controller;
    if (mountedRef.current) setSaving(true);
    try {
      // result 是适配器返回的录入结果。
      const result = await addResaleCandidateWithImages(trimmed, imageList, { signal: controller.signal });
      if (controller.signal.aborted || !mountedRef.current) return null;
      try {
        await onSuccessRef.current();
      } catch {
        // 刷新列表失败由列表自身的失败提示呈现，不推翻已经成功的录入结果。
      }
      return { candidate: result.candidate, duplicateOf: [...result.duplicateOf] };
    } catch (error /* 捕获的失败原因，用于区分取消与真实失败 */) {
      if (controller.signal.aborted || isCancelledError(error)) return null;
      throw error;
    } finally {
      if (inFlightControllerRef.current === controller) {
        inFlightControllerRef.current = null;
        if (mountedRef.current) setSaving(false);
      }
    }
  }, []);

  return { saving, submit };
};

/**
 * useResaleVisionPrefill 管理单张采购单的验货视觉预填建议、加载状态与失败提示。
 * 请求只由用户显式调用 request 触发；切换采购单或 reset 会清空旧建议并中止在飞请求。
 */
export const useResaleVisionPrefill = (purchaseId: number | null): ResaleVisionPrefillHookResult => {
  // prefill 是最近一次成功的视觉预填建议；尚未生成或切换采购单后为 null。
  const [prefill, setPrefill] = useState<ResaleVisionPrefill | null>(null);
  // loading 标记视觉预填请求是否正在进行。
  const [loading, setLoading] = useState(false);
  // error 是最近一次失败原因或本地校验提示；空串表示无错误。
  const [error, setError] = useState('');
  // genRef 是请求代次计数器；只有最新代次的响应与收尾才允许写入状态。
  const genRef = useRef(0);
  // controllerRef 保存当前在飞请求的取消控制器，供新请求、reset 与卸载中止使用。
  const controllerRef = useRef<AbortController | null>(null);
  // mountedRef 标记组件是否仍处于挂载状态。
  const mountedRef = useRef(true);
  // purchaseIdRef 始终指向最新的采购单主键，使 request 保持稳定引用而不必因采购单变化重建。
  const purchaseIdRef = useRef<number | null>(purchaseId);
  purchaseIdRef.current = purchaseId;

  const reset = useCallback(() => /* 清空建议与错误、取消在飞请求并推进代次使迟到响应失效 */ {
    genRef.current += 1;
    controllerRef.current?.abort();
    controllerRef.current = null;
    if (!mountedRef.current) return;
    setPrefill(null);
    setError('');
    setLoading(false);
  }, []);

  useEffect(() => /* 挂载时置位标记，卸载时清除标记、推进代次并中止在飞请求 */ {
    mountedRef.current = true;
    return () => /* 卸载清理：使全部迟到响应失效并中止在飞请求 */ {
      mountedRef.current = false;
      genRef.current += 1;
      controllerRef.current?.abort();
      controllerRef.current = null;
    };
  }, []);

  useEffect(() => /* 切换采购单时清空旧建议并取消旧采购单的在飞请求 */ {
    reset();
  }, [purchaseId, reset]);

  const request = useCallback(async (imageIDs: number[]): Promise<void> => /* 发起一次视觉预填；本地校验与上游失败只写 error，绝不向外抛出 */ {
    // currentPurchaseId 是发起瞬间读取的最新采购单主键。
    const currentPurchaseId = purchaseIdRef.current;
    if (currentPurchaseId === null) {
      setError('请先选择要验货的采购单');
      return;
    }
    // imageList 是复制后的实拍图主键数组，避免调用方后续修改影响本次请求。
    const imageList = [...imageIDs];
    if (imageList.length === 0) {
      setError('请先选择验货实拍图再生成视觉预填建议');
      return;
    }
    if (imageList.length > RESALE_ASSIST_IMAGE_MAX) {
      setError('单次最多选择 20 张验货实拍图');
      return;
    }
    controllerRef.current?.abort();
    genRef.current += 1;
    // gen 是本次请求的代次快照，用于判断响应与收尾是否仍属最新请求。
    const gen = genRef.current;
    // controller 是本次请求的取消控制器。
    const controller = new AbortController();
    controllerRef.current = controller;
    setLoading(true);
    setError('');
    try {
      // result 是适配器返回的视觉预填建议。
      const result = await prefillResaleInspectionVision(currentPurchaseId, imageList, { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && genRef.current === gen) {
        setPrefill(result);
        setError('');
      }
    } catch (error /* 捕获的失败原因，取消时不写入错误 */) {
      if (!controller.signal.aborted && !isCancelledError(error) && mountedRef.current && genRef.current === gen) {
        setError(error instanceof Error ? error.message : '视觉预填失败，请稍后重试');
      }
    } finally {
      if (mountedRef.current && genRef.current === gen) setLoading(false);
    }
  }, []);

  return { prefill, loading, error, request, reset };
};

/**
 * useResaleMarketDenoise 管理行情去噪结论、加载状态与失败提示。
 * 请求只由用户显式调用 request 触发；reset 会清空结论并中止在飞请求。
 */
export const useResaleMarketDenoise = (): ResaleMarketDenoiseHookResult => {
  // denoise 是最近一次成功的去噪结论；尚未执行时为 null。
  const [denoise, setDenoise] = useState<ResaleMarketDenoise | null>(null);
  // loading 标记去噪请求是否正在进行。
  const [loading, setLoading] = useState(false);
  // error 是最近一次失败原因或本地校验提示；空串表示无错误。
  const [error, setError] = useState('');
  // genRef 是请求代次计数器；只有最新代次的响应与收尾才允许写入状态。
  const genRef = useRef(0);
  // controllerRef 保存当前在飞请求的取消控制器，供新请求、reset 与卸载中止使用。
  const controllerRef = useRef<AbortController | null>(null);
  // mountedRef 标记组件是否仍处于挂载状态。
  const mountedRef = useRef(true);

  const reset = useCallback(() => /* 清空结论与错误、取消在飞请求并推进代次使迟到响应失效 */ {
    genRef.current += 1;
    controllerRef.current?.abort();
    controllerRef.current = null;
    if (!mountedRef.current) return;
    setDenoise(null);
    setError('');
    setLoading(false);
  }, []);

  useEffect(() => /* 挂载时置位标记，卸载时清除标记、推进代次并中止在飞请求 */ {
    mountedRef.current = true;
    return () => /* 卸载清理：使全部迟到响应失效并中止在飞请求 */ {
      mountedRef.current = false;
      genRef.current += 1;
      controllerRef.current?.abort();
      controllerRef.current = null;
    };
  }, []);

  const request = useCallback(async (keyword: string): Promise<void> => /* 按关键词发起一次去噪；本地校验与上游失败只写 error，绝不向外抛出 */ {
    // trimmed 是去除首尾空白后的关键词，用于空值与长度校验，并作为请求关键词提交。
    const trimmed = keyword.trim();
    if (trimmed === '') {
      setError('请先填写要校准的搜索关键词');
      return;
    }
    if ([...trimmed].length > RESALE_MARKET_KEYWORD_MAX_CHARS) {
      setError('搜索关键词超过 60 字符上限');
      return;
    }
    controllerRef.current?.abort();
    genRef.current += 1;
    // gen 是本次请求的代次快照，用于判断响应与收尾是否仍属最新请求。
    const gen = genRef.current;
    // controller 是本次请求的取消控制器。
    const controller = new AbortController();
    controllerRef.current = controller;
    setLoading(true);
    setError('');
    try {
      // result 是适配器返回的去噪结论。
      const result = await denoiseResaleMarketSamples(trimmed, RESALE_MARKET_DENOISE_LIMIT, { signal: controller.signal });
      if (!controller.signal.aborted && mountedRef.current && genRef.current === gen) {
        setDenoise(result);
        setError('');
      }
    } catch (error /* 捕获的失败原因，取消时不写入错误 */) {
      if (!controller.signal.aborted && !isCancelledError(error) && mountedRef.current && genRef.current === gen) {
        setError(error instanceof Error ? error.message : '行情去噪失败，请稍后重试');
      }
    } finally {
      if (mountedRef.current && genRef.current === gen) setLoading(false);
    }
  }, []);

  return { denoise, loading, error, request, reset };
};

/**
 * useResalePricingAdvice 管理按采购单主键隔离的三档定价建议、加载状态与失败提示。
 * 同一采购单在飞时忽略重复触发；不同采购单互不干扰，卸载时中止全部在飞请求。
 */
export const useResalePricingAdvice = (): ResalePricingAdviceHookResult => {
  // adviceByPurchase 保存各采购单最近一次成功的三档建议，键为采购单主键。
  const [adviceByPurchase, setAdviceByPurchase] = useState<Record<number, ResalePricingAdvice>>({});
  // loadingByPurchase 保存各采购单请求是否在飞，键为采购单主键。
  const [loadingByPurchase, setLoadingByPurchase] = useState<Record<number, boolean>>({});
  // errorByPurchase 保存各采购单最近一次失败原因，键为采购单主键。
  const [errorByPurchase, setErrorByPurchase] = useState<Record<number, string>>({});
  // controllersRef 保存各采购单在飞请求的控制器与代次，键为采购单主键，用于并发隔离与卸载中止。
  const controllersRef = useRef(new Map<number, ResalePricingControllerEntry>());
  // genCounterRef 是全局递增代次计数器，为每个新请求分配唯一代次。
  const genCounterRef = useRef(0);
  // mountedRef 标记组件是否仍处于挂载状态。
  const mountedRef = useRef(true);

  useEffect(() => /* 挂载时置位标记，卸载时清除标记并中止全部在飞请求 */ {
    mountedRef.current = true;
    return () => /* 卸载清理：中止全部采购单的在飞请求并清空登记表 */ {
      mountedRef.current = false;
      controllersRef.current.forEach(entry => /* 中止单个采购单的在飞请求 */ {
        entry.controller.abort();
      });
      controllersRef.current.clear();
    };
  }, []);

  const request = useCallback(async (purchaseId: number): Promise<void> => /* 为指定采购单发起一次定价建议；同一采购单在飞时忽略重复触发，失败只写对应键 */ {
    if (!Number.isInteger(purchaseId) || purchaseId <= 0) {
      setErrorByPurchase(prev => /* 写入无效主键提示 */ ({ ...prev, [purchaseId]: '采购单主键无效' }));
      return;
    }
    if (controllersRef.current.has(purchaseId)) return;
    // controller 是本次请求的取消控制器。
    const controller = new AbortController();
    genCounterRef.current += 1;
    // gen 是本次请求的全局代次快照。
    const gen = genCounterRef.current;
    controllersRef.current.set(purchaseId, { controller, gen });
    setLoadingByPurchase(prev => /* 标记该采购单请求进行中 */ ({ ...prev, [purchaseId]: true }));
    setErrorByPurchase(prev => /* 清除该采购单的旧失败原因 */ {
      if (!(purchaseId in prev)) return prev;
      // next 是剔除该采购单旧失败原因后的新映射。
      const next = { ...prev };
      delete next[purchaseId];
      return next;
    });
    try {
      // result 是适配器返回的三档定价建议。
      const result = await adviseResalePricing(purchaseId, { signal: controller.signal });
      if (mountedRef.current && !controller.signal.aborted && controllersRef.current.get(purchaseId)?.controller === controller) {
        setAdviceByPurchase(prev => /* 写入该采购单的最新建议 */ ({ ...prev, [purchaseId]: result }));
      }
    } catch (error /* 捕获的失败原因，取消时不写入错误 */) {
      if (
        !controller.signal.aborted
        && !isCancelledError(error)
        && mountedRef.current
        && controllersRef.current.get(purchaseId)?.controller === controller
      ) {
        setErrorByPurchase(prev => /* 只记录该采购单的失败原因 */ ({
          ...prev,
          [purchaseId]: error instanceof Error ? error.message : '定价建议失败，请稍后重试',
        }));
      }
    } finally {
      if (mountedRef.current && controllersRef.current.get(purchaseId)?.controller === controller) {
        controllersRef.current.delete(purchaseId);
        setLoadingByPurchase(prev => /* 标记该采购单请求已结束 */ ({ ...prev, [purchaseId]: false }));
      }
    }
  }, []);

  return { adviceByPurchase, loadingByPurchase, errorByPurchase, request };
};
