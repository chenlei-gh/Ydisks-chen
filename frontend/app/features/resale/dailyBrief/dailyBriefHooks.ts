import { useCallback, useEffect, useRef, useState } from 'react';
import {
  getAdvancedModelsSnapshot,
  getBocpdObservation,
  getDailyBriefSettings,
  listDailyBriefRuns,
  previewDailyBrief,
  putDailyBriefSettings,
  sendDailyBrief,
} from './dailyBriefApi';
import type {
  AdvancedModelsSnapshot,
  BOCPDResult,
  DailyBriefResult,
  DailyBriefRun,
  DailyBriefSettings,
} from './dailyBriefTypes';

/** CANCELLED_REQUEST_MESSAGE 是共享契约请求层在外部信号中止时抛出的固定取消文案。 */
const CANCELLED_REQUEST_MESSAGE = '请求已取消';

/** BOCPD_INPUT_ERROR 是关键词或跌幅门限未通过本地校验时的统一安全提示。 */
const BOCPD_INPUT_ERROR = '关键词须为 1 到 60 个字符，跌幅门限须为 500 到 5000 的整数';

/** isCancelledRequestError 判断失败是否来自调用方主动取消，避免卸载或切换请求后写入错误状态。 */
const isCancelledRequestError = (error: unknown): boolean =>
  error instanceof Error && error.message === CANCELLED_REQUEST_MESSAGE;

/** dailyBriefErrorMessage 提取可安全展示的非空错误消息，缺少消息时使用业务兜底文案。 */
const dailyBriefErrorMessage = (error: unknown, fallback: string): string =>
  (error instanceof Error && error.message.trim() !== '' ? error.message : fallback);

/** isHttpConflictError 结构化识别 HTTP 409，不把普通文本相似的服务端失败误判为重入冲突。 */
const isHttpConflictError = (error: unknown): boolean =>
  typeof error === 'object' && error !== null && 'status' in error &&
  (error as { /** status 是待判定的 HTTP 状态码字段。 */ status?: unknown }).status === 409;

/** abortRef 中止 ref 中保存的在飞请求并清空槽位，供重新请求、关键词变化和卸载路径复用。 */
const abortRef = (ref: { /** current 是当前操作唯一的取消控制器槽位。 */ current: AbortController | null }): void => {
  // current 是本次需要取消的控制器；空槽位表示没有可取消请求。
  const current = ref.current;
  if (current !== null) current.abort();
  ref.current = null;
};

/** useDailyBrief 管理设置、运行历史、手动预览与发送；初始并行只读加载，所有写操作均由用户显式触发。 */
export const useDailyBrief = () => {
  // enabled 是每日定时简报开关表单值；setEnabled 只更新本地表单，保存由 saveSettings 显式执行。
  const [enabled, setEnabled] = useState(false);
  // timeInput 是东八区推送时间表单值；setTimeInput 接收 HH:MM 字符串，不自动提交。
  const [timeInput, setTimeInput] = useState('09:00');
  // useAI 是预览时的 AI 点评选择；setUseAI 只影响下一次手动预览。
  const [useAI, setUseAI] = useState(false);
  // settings 是服务端最近确认的设置；setSettings 仅在有效读取或保存成功后更新。
  const [settings, setSettings] = useState<DailyBriefSettings | null>(null);
  // runs 是服务端简报运行历史；setRuns 只接受当前最新 runs 请求的结果。
  const [runs, setRuns] = useState<DailyBriefRun[]>([]);
  // previewResult 是最近一次成功预览；setPreviewResult 不在失败时清空已有结果。
  const [previewResult, setPreviewResult] = useState<DailyBriefResult | null>(null);
  // lastSent 是最近一次手动发送成功结果；setLastSent 只在最新发送请求成功时更新。
  const [lastSent, setLastSent] = useState<DailyBriefResult | null>(null);
  // loading 标记初始设置与运行历史是否仍在并行加载；setLoading 在两个请求均落定后关闭。
  const [loading, setLoading] = useState(true);
  // saving 标记设置保存是否在飞；setSaving 仅由最新保存代次收尾。
  const [saving, setSaving] = useState(false);
  // previewing 标记预览请求是否在飞；setPreviewing 仅由最新预览代次收尾。
  const [previewing, setPreviewing] = useState(false);
  // sending 标记发送及随后历史刷新是否在飞；setSending 仅由最新发送代次收尾。
  const [sending, setSending] = useState(false);
  // error 是初始读取或手动操作的用户可见错误；setError 以 null 表示当前无错误。
  const [error, setError] = useState<string | null>(null);
  // mountedRef 标记组件是否仍挂载，所有异步响应写入状态前都必须检查。
  const mountedRef = useRef(false);
  // initialGenRef 是初始设置请求代次，卸载时递增以丢弃迟到响应。
  const initialGenRef = useRef(0);
  // runsGenRef 是运行历史请求代次，初始加载与发送后的刷新共用以防旧列表覆盖新列表。
  const runsGenRef = useRef(0);
  // saveGenRef 是保存操作代次，连续保存时只允许最后一次请求更新表单。
  const saveGenRef = useRef(0);
  // previewGenRef 是预览操作代次，连续预览时旧响应不得覆盖新预览。
  const previewGenRef = useRef(0);
  // sendGenRef 是发送操作代次，连续发送时旧结果与旧错误均不得覆盖新状态。
  const sendGenRef = useRef(0);
  // controllersRef 登记全部在飞控制器，卸载 cleanup 统一中止初始请求和手动操作。
  const controllersRef = useRef<Set<AbortController>>(new Set());
  // runsControllerRef 保存当前历史读取控制器，新刷新会先取消旧读取。
  const runsControllerRef = useRef<AbortController | null>(null);
  // saveControllerRef 保存当前设置写入控制器，连续保存会取消前一次写入。
  const saveControllerRef = useRef<AbortController | null>(null);
  // previewControllerRef 保存当前预览控制器，连续预览会取消前一次预览。
  const previewControllerRef = useRef<AbortController | null>(null);
  // sendControllerRef 保存当前发送控制器，连续发送会取消前一次发送。
  const sendControllerRef = useRef<AbortController | null>(null);

  // refreshRuns 重新读取运行历史；reportError 控制是否写统一错误，409 流程调用时关闭以保留固定冲突文案。
  const refreshRuns = useCallback(/* 中止旧历史读取并仅接受最新代次结果。 */ async (reportError: boolean): Promise<void> => {
    // gen 是本次历史读取的代次快照。
    const gen = ++runsGenRef.current;
    abortRef(runsControllerRef);
    // controller 是本次历史读取的取消控制器，并登记到统一卸载集合。
    const controller = new AbortController();
    runsControllerRef.current = controller;
    controllersRef.current.add(controller);
    try {
      // nextRuns 是服务端返回的最新运行历史，缺省 limit 由服务端应用默认值。
      const nextRuns = await listDailyBriefRuns(undefined, { signal: controller.signal });
      if (mountedRef.current && runsGenRef.current === gen && !controller.signal.aborted) {
        setRuns(nextRuns);
      }
    } catch (loadError /* loadError 是历史读取失败原因，主动取消时不展示。 */) {
      if (reportError && mountedRef.current && runsGenRef.current === gen && !controller.signal.aborted && !isCancelledRequestError(loadError)) {
        setError(dailyBriefErrorMessage(loadError, '读取简报运行记录失败'));
      }
    } finally {
      controllersRef.current.delete(controller);
      if (runsControllerRef.current === controller) runsControllerRef.current = null;
    }
  }, []);

  useEffect(() => /* 挂载后并行读取设置和历史，卸载时中止全部在飞请求并使所有代次失效。 */ {
    mountedRef.current = true;
    // gen 是本次初始设置读取的代次快照。
    const gen = ++initialGenRef.current;
    // controller 是初始设置读取控制器，与历史读取同时发起而互不等待。
    const controller = new AbortController();
    controllersRef.current.add(controller);
    setLoading(true);
    setError(null);
    // settingsTask 独立回填设置与表单，历史读取失败不会阻止设置成功展示。
    const settingsTask = getDailyBriefSettings({ signal: controller.signal }).then(
      /* loadedSettings 是服务端返回的简报设置，仅当前初始代次可回填。 */ loadedSettings => {
        if (mountedRef.current && initialGenRef.current === gen && !controller.signal.aborted) {
          setSettings(loadedSettings);
          setEnabled(loadedSettings.enabled);
          setTimeInput(loadedSettings.time);
        }
      },
    ).catch(/* loadError 是初始设置读取失败原因，主动取消时保持静默。 */ loadError => {
      if (mountedRef.current && initialGenRef.current === gen && !controller.signal.aborted && !isCancelledRequestError(loadError)) {
        setError(dailyBriefErrorMessage(loadError, '读取每日简报设置失败'));
      }
    }).finally(/* 初始设置请求无论成败都释放其卸载取消登记。 */ () => {
      controllersRef.current.delete(controller);
    });
    // runsTask 与 settingsTask 同步开始，二者独立处理成功和失败。
    const runsTask = refreshRuns(true);
    void Promise.allSettled([settingsTask, runsTask]).then(/* settled 是两项初始请求均已落定的结果列表，仅用于结束加载状态。 */ settled => {
      if (settled.length === 2 && mountedRef.current && initialGenRef.current === gen) setLoading(false);
    });
    return () => /* 卸载 cleanup 中止全部请求并推进每类代次，确保迟到响应不能写状态。 */ {
      mountedRef.current = false;
      ++initialGenRef.current;
      ++runsGenRef.current;
      ++saveGenRef.current;
      ++previewGenRef.current;
      ++sendGenRef.current;
      controllersRef.current.forEach(/* activeController 是卸载时仍在飞的请求控制器。 */ activeController => activeController.abort());
      controllersRef.current.clear();
    };
  }, [refreshRuns]);

  // saveSettings 由保存按钮触发，成功后采用服务端确认值，失败保留用户当前表单输入。
  const saveSettings = useCallback(/* 保存当前开关与时间，并通过保存代次隔离连续操作。 */ async (): Promise<void> => {
    // gen 是本次保存的代次快照。
    const gen = ++saveGenRef.current;
    abortRef(saveControllerRef);
    // controller 是本次保存控制器，组件卸载时由统一集合中止。
    const controller = new AbortController();
    saveControllerRef.current = controller;
    controllersRef.current.add(controller);
    setSaving(true);
    setError(null);
    try {
      // confirmed 是服务端确认后的设置，用于同步服务端数据与表单值。
      const confirmed = await putDailyBriefSettings({ enabled, time: timeInput }, { signal: controller.signal });
      if (mountedRef.current && saveGenRef.current === gen && !controller.signal.aborted) {
        setSettings(confirmed);
        setEnabled(confirmed.enabled);
        setTimeInput(confirmed.time);
        setError(null);
      }
    } catch (saveError /* saveError 是保存失败原因，400 的安全 message 可直接展示且表单保持不变。 */) {
      if (mountedRef.current && saveGenRef.current === gen && !controller.signal.aborted && !isCancelledRequestError(saveError)) {
        setError(dailyBriefErrorMessage(saveError, '保存每日简报设置失败'));
      }
    } finally {
      controllersRef.current.delete(controller);
      if (saveControllerRef.current === controller) saveControllerRef.current = null;
      if (mountedRef.current && saveGenRef.current === gen) setSaving(false);
    }
  }, [enabled, timeInput]);

  // preview 由预览按钮触发，只生成预览，不写库也不发送通知；失败时保留已有预览。
  const preview = useCallback(/* 按当前 useAI 选择生成预览，并丢弃旧代次的迟到结果。 */ async (): Promise<void> => {
    // gen 是本次预览的代次快照。
    const gen = ++previewGenRef.current;
    abortRef(previewControllerRef);
    // controller 是本次预览控制器，重新预览或卸载时可取消。
    const controller = new AbortController();
    previewControllerRef.current = controller;
    controllersRef.current.add(controller);
    setPreviewing(true);
    setError(null);
    try {
      // result 是最新预览响应，包含嵌套的 run 与 metrics。
      const result = await previewDailyBrief(useAI, { signal: controller.signal });
      if (mountedRef.current && previewGenRef.current === gen && !controller.signal.aborted) {
        setPreviewResult(result);
        setError(null);
      }
    } catch (previewError /* previewError 是预览失败原因，不清空上一次成功预览。 */) {
      if (mountedRef.current && previewGenRef.current === gen && !controller.signal.aborted && !isCancelledRequestError(previewError)) {
        setError(dailyBriefErrorMessage(previewError, '生成简报预览失败'));
      }
    } finally {
      controllersRef.current.delete(controller);
      if (previewControllerRef.current === controller) previewControllerRef.current = null;
      if (mountedRef.current && previewGenRef.current === gen) setPreviewing(false);
    }
  }, [useAI]);

  // send 由立即发送按钮触发；成功与 409 都刷新一次历史，409 使用固定冲突说明。
  const send = useCallback(/* 手动发送简报并处理成功、冲突与普通失败三条路径。 */ async (): Promise<void> => {
    // gen 是本次发送的代次快照。
    const gen = ++sendGenRef.current;
    abortRef(sendControllerRef);
    // controller 是本次发送控制器，重新发送或卸载时可取消。
    const controller = new AbortController();
    sendControllerRef.current = controller;
    controllersRef.current.add(controller);
    setSending(true);
    setError(null);
    try {
      // result 是手动发送成功结果，通知数量只表示队列受理渠道数。
      const result = await sendDailyBrief({ signal: controller.signal });
      if (mountedRef.current && sendGenRef.current === gen && !controller.signal.aborted) {
        setLastSent(result);
        await refreshRuns(false);
        if (mountedRef.current && sendGenRef.current === gen) setError(null);
      }
    } catch (sendError /* sendError 是发送失败原因，409 表示已有简报任务正在生成。 */) {
      if (mountedRef.current && sendGenRef.current === gen && !controller.signal.aborted && !isCancelledRequestError(sendError)) {
        if (isHttpConflictError(sendError)) {
          setError('已有简报任务正在生成，请稍后再试');
          await refreshRuns(false);
          if (mountedRef.current && sendGenRef.current === gen) setError('已有简报任务正在生成，请稍后再试');
        } else {
          setError(dailyBriefErrorMessage(sendError, '发送每日简报失败'));
        }
      }
    } finally {
      controllersRef.current.delete(controller);
      if (sendControllerRef.current === controller) sendControllerRef.current = null;
      if (mountedRef.current && sendGenRef.current === gen) setSending(false);
    }
  }, [refreshRuns]);

  return {
    enabled,
    setEnabled,
    timeInput,
    setTimeInput,
    useAI,
    setUseAI,
    settings,
    runs,
    previewResult,
    lastSent,
    loading,
    saving,
    previewing,
    sending,
    error,
    saveSettings,
    preview,
    send,
  };
};

/** UseDailyBriefReturn 是每日简报面板 Hook 的完整状态与事件处理器类型。 */
export type UseDailyBriefReturn = ReturnType<typeof useDailyBrief>;

/** useAdvancedModels 管理进阶模型快照与手动 BOCPD 查询；初始只读快照，绝不自动查询变点或触发写操作。 */
export const useAdvancedModels = () => {
  // bocpdKeyword 是 BOCPD 行情关键词表单值；内部 setter 只在受控输入变化时更新。
  const [bocpdKeyword, setBocpdKeywordState] = useState('');
  // minDropBpsInput 是跌幅门限字符串表单值；setMinDropBpsInput 保留原始输入便于本地校验。
  const [minDropBpsInput, setMinDropBpsInput] = useState('1500');
  // snapshot 是进阶模型只读快照；setSnapshot 只接受当前初始请求的有效结果。
  const [snapshot, setSnapshot] = useState<AdvancedModelsSnapshot | null>(null);
  // snapshotLoading 标记初始快照读取是否在飞。
  const [snapshotLoading, setSnapshotLoading] = useState(true);
  // snapshotError 是快照读取错误；null 表示当前无快照错误。
  const [snapshotError, setSnapshotError] = useState<string | null>(null);
  // bocpdResult 是最近一次有效变点观察；关键词变化时清空以避免误读旧关键词结果。
  const [bocpdResult, setBocpdResult] = useState<BOCPDResult | null>(null);
  // bocpdLoading 标记 BOCPD 查询是否在飞；只有最新查询代次可以收尾。
  const [bocpdLoading, setBocpdLoading] = useState(false);
  // bocpdError 是本地校验或查询失败提示；null 表示当前无 BOCPD 错误。
  const [bocpdError, setBocpdError] = useState<string | null>(null);
  // mountedRef 标记组件是否仍挂载，所有异步响应写入前必须检查。
  const mountedRef = useRef(false);
  // snapshotGenRef 是快照请求代次，卸载时递增使迟到响应失效。
  const snapshotGenRef = useRef(0);
  // bocpdGenRef 是 BOCPD 请求代次，重新查询或关键词变化都会推进。
  const bocpdGenRef = useRef(0);
  // bocpdControllerRef 保存当前 BOCPD 控制器，关键词变化或重新查询会先中止旧请求。
  const bocpdControllerRef = useRef<AbortController | null>(null);
  // controllersRef 登记快照与 BOCPD 在飞控制器，卸载 cleanup 统一中止。
  const controllersRef = useRef<Set<AbortController>>(new Set());

  useEffect(() => /* 挂载时只读取一次进阶模型快照，卸载时中止快照和 BOCPD 并使迟到响应失效。 */ {
    mountedRef.current = true;
    // gen 是本次快照请求的代次快照。
    const gen = ++snapshotGenRef.current;
    // controller 是初始快照请求控制器，并登记到统一卸载集合。
    const controller = new AbortController();
    controllersRef.current.add(controller);
    setSnapshotLoading(true);
    setSnapshotError(null);
    void getAdvancedModelsSnapshot({ signal: controller.signal }).then(
      /* loadedSnapshot 是服务端返回的只读模型快照，仅当前代次可写入。 */ loadedSnapshot => {
        if (mountedRef.current && snapshotGenRef.current === gen && !controller.signal.aborted) setSnapshot(loadedSnapshot);
      },
    ).catch(/* loadError 是快照读取失败原因，主动取消时保持静默。 */ loadError => {
      if (mountedRef.current && snapshotGenRef.current === gen && !controller.signal.aborted && !isCancelledRequestError(loadError)) {
        setSnapshotError(dailyBriefErrorMessage(loadError, '读取进阶模型快照失败'));
      }
    }).finally(/* 快照请求落定后释放控制器，并仅由当前代次结束加载状态。 */ () => {
      controllersRef.current.delete(controller);
      if (mountedRef.current && snapshotGenRef.current === gen) setSnapshotLoading(false);
    });
    return () => /* 卸载 cleanup 统一中止在飞请求并推进两类请求代次。 */ {
      mountedRef.current = false;
      ++snapshotGenRef.current;
      ++bocpdGenRef.current;
      controllersRef.current.forEach(/* activeController 是卸载时仍在飞的快照或 BOCPD 控制器。 */ activeController => activeController.abort());
      controllersRef.current.clear();
    };
  }, []);

  // setBocpdKeyword 是关键词包装 setter；值变化时先取消旧查询并推进代次，再更新关键词并清理旧结果。
  const setBocpdKeyword = useCallback(/* value 是输入框最新关键词，相同值不触发取消或状态清理。 */ (value: string): void => {
    if (value === bocpdKeyword) return;
    ++bocpdGenRef.current;
    abortRef(bocpdControllerRef);
    setBocpdKeywordState(value);
    setBocpdResult(null);
    setBocpdLoading(false);
    setBocpdError(null);
  }, [bocpdKeyword]);

  // runBocpdQuery 由查询变点按钮触发，本地校验失败保持 0 请求，合法查询只允许最新代次写状态。
  const runBocpdQuery = useCallback(/* 校验关键词和整数门限后执行一次可取消的 BOCPD 查询。 */ async (): Promise<void> => {
    // keyword 是去除首尾空白后的行情关键词，长度按 Unicode 字符数计算。
    const keyword = bocpdKeyword.trim();
    // rawMinDrop 是去除首尾空白后的跌幅门限原始字符串。
    const rawMinDrop = minDropBpsInput.trim();
    // minDropBps 是数值化后的跌幅门限，只有纯十进制整数写法才允许提交。
    const minDropBps = Number(rawMinDrop);
    // keywordLength 是按 Unicode 码点计数的关键词长度，避免代理对被重复计数。
    const keywordLength = Array.from(keyword).length;
    if (keywordLength < 1 || keywordLength > 60 || !/^\d+$/.test(rawMinDrop) || !Number.isInteger(minDropBps) || minDropBps < 500 || minDropBps > 5000) {
      setBocpdError(BOCPD_INPUT_ERROR);
      return;
    }
    // gen 是本次 BOCPD 查询的代次快照。
    const gen = ++bocpdGenRef.current;
    abortRef(bocpdControllerRef);
    // controller 是本次 BOCPD 控制器，重新查询、关键词变化或卸载时可取消。
    const controller = new AbortController();
    bocpdControllerRef.current = controller;
    controllersRef.current.add(controller);
    setBocpdLoading(true);
    setBocpdError(null);
    try {
      // result 是最新 BOCPD 只读观察结果。
      const result = await getBocpdObservation(keyword, minDropBps, { signal: controller.signal });
      if (mountedRef.current && bocpdGenRef.current === gen && !controller.signal.aborted) setBocpdResult(result);
    } catch (queryError /* queryError 是 BOCPD 查询失败原因，主动取消时不写错误。 */) {
      if (mountedRef.current && bocpdGenRef.current === gen && !controller.signal.aborted && !isCancelledRequestError(queryError)) {
        setBocpdError(dailyBriefErrorMessage(queryError, '查询行情变点失败'));
      }
    } finally {
      controllersRef.current.delete(controller);
      if (bocpdControllerRef.current === controller) bocpdControllerRef.current = null;
      if (mountedRef.current && bocpdGenRef.current === gen) setBocpdLoading(false);
    }
  }, [bocpdKeyword, minDropBpsInput]);

  return {
    bocpdKeyword,
    setBocpdKeyword,
    minDropBpsInput,
    setMinDropBpsInput,
    snapshot,
    snapshotLoading,
    snapshotError,
    bocpdResult,
    bocpdLoading,
    bocpdError,
    runBocpdQuery,
  };
};

/** UseAdvancedModelsReturn 是进阶模型面板 Hook 的完整表单、快照、BOCPD 状态与查询动作类型。 */
export type UseAdvancedModelsReturn = ReturnType<typeof useAdvancedModels>;
