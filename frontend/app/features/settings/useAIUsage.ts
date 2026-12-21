import { useCallback,useEffect,useRef,useState } from 'react';
import type { AIUsageReport } from './models';
import { getAIUsage } from './api';
import { isCurrentSettingsRequest,isSettingsAbortError,settingsErrorMessage } from './state';

/** useAIUsage 的返回值。 */
export interface UseAIUsageResult {
  /** 最近一次成功读取的用量报告；尚未加载或上次失败时为 null。 */
  report: AIUsageReport | null;
  /** 是否正在读取用量。 */
  loading: boolean;
  /** 读取失败的用户可读原因；成功或加载中为空字符串。 */
  error: string;
  /** 按给定日期范围重新查询；新请求会取消旧请求并使晚到的旧响应失效。 */
  reload: (startDate: string, endDate: string) => void;
}

/** 读取当前用户账号的 AI 用量；每次查询独立代次，切换日期范围或卸载时取消在途请求并丢弃晚到响应。 */
export const useAIUsage = (): UseAIUsageResult => {
  // report 保存最近一次成功的用量报告。
  const [report, setReport] = useState<AIUsageReport | null>(null);
  // loading 表示是否有用量查询在途。
  const [loading, setLoading] = useState(false);
  // error 保存最近一次失败的可读原因。
  const [error, setError] = useState('');
  // requestSequence 隔离连续切换日期范围产生的旧响应。
  const requestSequence = useRef(0);
  // requestController 保存当前可取消的用量请求。
  const requestController = useRef<AbortController | null>(null);

  // reload 发起一次新的用量查询；调用方传入空字符串表示使用服务端默认窗口。
  const reload = useCallback(/* 当前回调封装用量查询的取消和代次隔离。 */ (startDate: string, endDate: string) => {
    requestController.current?.abort();
    // controller 是本次查询的取消控制器。
    const controller = new AbortController();
    requestController.current = controller;
    requestSequence.current += 1;
    // sequence 是本次查询的代次，用于丢弃晚到的旧响应。
    const sequence = requestSequence.current;
    setLoading(true);
    setError('');
    void getAIUsage(startDate, endDate, { signal: controller.signal }).then(/* 当前回调处理成功响应。 */ data => {
      if (!isCurrentSettingsRequest(requestSequence.current, sequence, controller.signal)) return;
      setReport(data);
    }).catch(/* error 保存用量查询失败原因；主动取消和过期响应不进入错误状态。 */ (error: unknown) => {
      if (!isCurrentSettingsRequest(requestSequence.current, sequence, controller.signal) || isSettingsAbortError(error)) return;
      setReport(null);
      setError(settingsErrorMessage(error, '读取用量失败'));
    }).finally(/* 当前回调在请求结束后关闭加载态。 */ () => {
      if (isCurrentSettingsRequest(requestSequence.current, sequence, controller.signal)) setLoading(false);
    });
  }, []);

  // 卸载时取消在途请求并使晚到响应失效。
  useEffect(() => {
    requestSequence.current += 1;
    void reload('', '');
    return /* 当前回调在组件卸载时终止请求。 */ () => {
      requestSequence.current += 1;
      requestController.current?.abort();
      requestController.current = null;
    };
  }, [reload]);

  return { report, loading, error, reload };
};
