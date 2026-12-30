import { useCallback, useEffect, useRef, useState } from 'react';
import { recognizeShippingLabelOCR, SHIPPING_LABEL_OCR_IMAGE_MAX, type ShippingLabelConfidence, type ShippingLabelOCRSuggestion } from './api';

/** 识别字段在人工核对区的名称。 */
export const OCR_FIELD_LABELS: Readonly<Record<string, string>> = { trackingNo: '运单号', carrier: '承运商' };
/** 将识别等级转换为中文核对提示。 */
export const OCR_CONFIDENCE_LABELS: Readonly<Record<ShippingLabelConfidence, string>> = { high: '高', medium: '中', low: '低' };
/** 区分建议回填和正式提交。 */
export const SHIPPING_LABEL_OCR_NOTICE = '以上为面单识别建议，请人工核对单号与承运商后点击保存';

/** 只取 suggestion 中有效的物流字段，避免空建议清除人工草稿。 */
export const buildOCRDraftPatch = (suggestion: ShippingLabelOCRSuggestion) => ({
  ...(suggestion.trackingNo.trim() ? { tracking_no: suggestion.trackingNo } : {}),
  ...(suggestion.carrier.trim() ? { carrier: suggestion.carrier } : {}),
});

/** 单次订单编辑会话的识别状态及人工操作。 */
export interface ShippingLabelOCRHookResult {
  /** 当前面单的图片库主键快照。 */
  selectedImageIDs: number[];
  /** 最新一轮识别尚未结束。 */
  loading: boolean;
  /** 本地校验或服务失败的提示。 */
  error: string;
  /** 当前选图的最近成功结果，尚未提交订单。 */
  suggestion: ShippingLabelOCRSuggestion | null;
  /** 图片库浮窗的可见状态。 */
  pickerOpen: boolean;
  /** 打开图片库以选择面单。 */
  openPicker: () => void;
  /** 取消选图并保留原选择。 */
  closePicker: () => void;
  /** 用 ids 替换选图并清除旧建议，不启动识别。 */
  selectImages: (ids: number[]) => void;
  /** 移除本次选图及关联提示。 */
  clearImages: () => void;
  /** 手动识别；失败、取消或过期均返回空值。 */
  recognize: () => Promise<ShippingLabelOCRSuggestion | null>;
  /** 切换到 orderId 对应的草稿，关闭时传空值。 */
  resetForOrder: (orderId: string | null) => void;
}

/** 管理编辑浮窗的面单识别会话，只向调用方返回仍有效的建议。 */
export function useShippingLabelOCR(): ShippingLabelOCRHookResult {
  // selectedImageIDs 由 setSelectedImageIDs 在确认选图或重置时替换。
  const [selectedImageIDs, setSelectedImageIDs] = useState<number[]>([]);
  // loading 由 setLoading 跟踪最新请求，旧请求不能结束新的等待状态。
  const [loading, setLoading] = useState(false);
  // error 由 setError 写入本次识别提示，取消时不报错。
  const [error, setError] = useState('');
  // suggestion 由 setSuggestion 按当前选图更新，与订单草稿分开管理。
  const [suggestion, setSuggestion] = useState<ShippingLabelOCRSuggestion | null>(null);
  // pickerOpen 由 setPickerOpen 控制图片库浮窗。
  const [pickerOpen, setPickerOpen] = useState(false);
  // controllerRef 持有当前会话唯一可取消的识别请求。
  const controllerRef = useRef<AbortController | null>(null);
  // genRef 区分同一订单连续识别或重新打开的不同轮次。
  const genRef = useRef(0);
  // orderIdRef 绑定当前编辑订单，关闭后解除绑定。
  const orderIdRef = useRef<string | null>(null);
  // mountedRef 阻止卸载后返回的建议进入表单。
  const mountedRef = useRef(true);

  useEffect(/* 生命周期内只管理取消，不自动发起识别。 */ () => {
    mountedRef.current = true;
    return /* 卸载时连同不响应取消的旧结果一起作废。 */ () => {
      mountedRef.current = false;
      controllerRef.current?.abort();
      genRef.current += 1;
    };
  }, []);

  // resetForOrder 只依赖稳定的引用与更新器，避免输入草稿时重置选图。
  const resetForOrder = useCallback(/* orderId 指定下一编辑会话，空值代表关闭。 */ (orderId: string | null) => {
    controllerRef.current?.abort();
    controllerRef.current = null;
    genRef.current += 1;
    orderIdRef.current = orderId;
    setLoading(false);
    setSelectedImageIDs([]);
    setSuggestion(null);
    setError('');
    setPickerOpen(false);
  }, []);

  // selectImages 将 ids 复制到同一订单的新识别轮次，旧图片的响应随即失效。
  const selectImages = (ids: number[]) => {
    resetForOrder(orderIdRef.current);
    setSelectedImageIDs([...ids]);
  };

  // recognize 只在用户确认后请求，返回可用于当前草稿的建议或空值。
  const recognize = async (): Promise<ShippingLabelOCRSuggestion | null> => {
    if (!selectedImageIDs.length) {
      setError('请先选择至少一张面单图片');
      return null;
    }
    if (selectedImageIDs.length > SHIPPING_LABEL_OCR_IMAGE_MAX) {
      setError(`单次面单识别最多选择 ${SHIPPING_LABEL_OCR_IMAGE_MAX} 张图片`);
      return null;
    }
    controllerRef.current?.abort();
    // gen 标识本次请求，controller 仅取消本轮网络操作。
    const gen = ++genRef.current;
    // controller 的信号也用于过滤忽略取消的迟到结果。
    const controller = new AbortController();
    controllerRef.current = controller;
    // startOrderId 是请求发起时的订单归属。
    const startOrderId = orderIdRef.current;
    // isCurrent 在响应抵达时重新核对会话，不读取旧渲染中的表单对象。
    const isCurrent = () => !controller.signal.aborted && mountedRef.current && genRef.current === gen && orderIdRef.current === startOrderId;
    setLoading(true);
    setError('');
    try {
      // result 必须同时通过代次与订单检查才能交给页面。
      const result = await recognizeShippingLabelOCR(selectedImageIDs, { signal: controller.signal });
      if (!isCurrent()) return null;
      setSuggestion(result);
      return result;
    } catch (/* err 用于区分主动取消和需要展示的超时或服务失败。 */ err) {
      if (isCurrent() && !(err instanceof Error && err.message === '请求已取消')) {
        setError(err instanceof Error && err.message ? err.message : '面单识别失败，请稍后重试');
      }
      return null;
    } finally {
      if (mountedRef.current && genRef.current === gen) {
        controllerRef.current = null;
        setLoading(false);
      }
    }
  };

  return {
    selectedImageIDs, loading, error, suggestion, pickerOpen, selectImages, recognize, resetForOrder,
    openPicker: /* 打开图片库，不改变已选图片。 */ () => setPickerOpen(true),
    closePicker: /* 取消选图不影响已有建议。 */ () => setPickerOpen(false),
    clearImages: /* 清除选图时保留当前订单身份。 */ () => resetForOrder(orderIdRef.current),
  };
}
