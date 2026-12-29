// readiness 的状态编排层：只负责取消、代次保护与界面状态，不直接发起网络请求。
// 读取快照、深度检测与草拟三者的副作用完全分离：挂载时只读快照，深度检测与草拟只能由显式点击触发。
import { useCallback, useEffect, useRef, useState } from 'react';
import {
  appendKeywordReply,
  createReadinessDeliveryTemplate,
  createReadinessDraft,
  getReadinessSnapshot,
  isReadinessAbortError,
  listReadinessAccountOptions,
  runReadinessChecks,
  saveAccountDefaultReply,
  saveAccountShopRules,
  toReadinessErrorMessage,
} from './api';
import { applyExecutedReadinessChecks } from './view';
import { emptyReadinessOverwriteConfirmation, emptyReadinessSelection } from './types';
import type {
  ReadinessAccountOption,
  ReadinessDraftResult,
  ReadinessDraftSelection,
  ReadinessOverwriteConfirmation,
  ReadinessSnapshot,
  ReadinessWriteOutcome,
} from './types';

// ReadinessSnapshotHookResult 描述快照读取与显式深度检测暴露给页面的状态与动作。
export type ReadinessSnapshotHookResult = {
  /** snapshot 是最近一次成功读取的自检快照；尚未读取成功时为 null。 */
  snapshot: ReadinessSnapshot | null;
  /** loading 表示快照读取是否正在等待。 */
  loading: boolean;
  /** checking 表示显式深度检测是否正在等待。 */
  checking: boolean;
  /** error 是最近一次真实请求的固定中文失败提示；空串表示当前没有失败提示。 */
  error: string;
  /** loadSnapshot 取消上一次请求并重新读取只读快照；该动作零平台请求、零 token、零外部副作用。 */
  loadSnapshot: () => Promise<void>;
  /** runChecks 用使用者勾选的动作键执行一次显式深度检测；返回本次是否有结论落地。 */
  runChecks: (keys: string[]) => Promise<boolean>;
};

// ReadinessAccountsHookResult 描述草拟账号下拉需要的账号摘要读取状态。
export type ReadinessAccountsHookResult = {
  /** accounts 是当前登录用户可见的非敏感账号摘要；没有凭证的账号不进入可选列表。 */
  accounts: ReadinessAccountOption[];
  /** loadingAccounts 表示账号摘要读取是否正在等待。 */
  loadingAccounts: boolean;
  /** accountsError 是账号摘要读取失败的固定中文提示；空串表示当前没有失败提示。 */
  accountsError: string;
  /** loadAccounts 取消上一次请求并重新读取账号摘要。 */
  loadAccounts: () => Promise<void>;
};

// ReadinessDraftsHookResult 描述 AI 草拟、逐条勾选与既有端点写入需要的表单、服务端与瞬时状态。
export type ReadinessDraftsHookResult = {
  /** accountId 是使用者选定的草拟账号标识；空串表示尚未选择。 */
  accountId: string;
  /** category 是使用者输入的主营品类文本；快照里的聚合建议只能预填它，不能替代它。 */
  category: string;
  /** draft 是最近一次成功草拟的结果；尚未草拟时为 null。 */
  draft: ReadinessDraftResult | null;
  /** drafting 表示草拟请求是否正在等待。 */
  drafting: boolean;
  /** draftError 是草拟与写入校验的固定中文失败提示；空串表示当前没有失败提示。 */
  draftError: string;
  /** selection 是使用者当前勾选的待写入条目；任何条目都不会被默认勾选。 */
  selection: ReadinessDraftSelection;
  /** confirmation 是两项覆盖写入的显式确认状态；确认框不会默认勾选。 */
  confirmation: ReadinessOverwriteConfirmation;
  /** outcomes 是本次写入逐条结果；同一时刻只保留最近一次写入的结果。 */
  outcomes: ReadinessWriteOutcome[];
  /** writing 表示写入请求是否正在等待。 */
  writing: boolean;
  /** changeAccountId 切换草拟账号，并丢弃该账号下已失效的草拟结果、勾选与写入结果。 */
  changeAccountId: (accountId: string) => void;
  /** changeCategory 改写主营品类输入；草拟只在使用者显式点击时发起。 */
  changeCategory: (category: string) => void;
  /** createDraft 用当前账号与主营品类执行一次草拟；账号或品类为空时本地拦下且不发请求。 */
  createDraft: () => Promise<boolean>;
  /** toggleKeyword 切换第 index 条关键词建议的勾选状态。 */
  toggleKeyword: (index: number) => void;
  /** toggleDefaultReply 切换草拟默认回复的勾选状态。 */
  toggleDefaultReply: () => void;
  /** toggleDeliveryTemplate 切换第 index 套发货模板建议的勾选状态。 */
  toggleDeliveryTemplate: (index: number) => void;
  /** toggleShopRules 切换草拟店铺规则的勾选状态。 */
  toggleShopRules: () => void;
  /** setDefaultReplyConfirmation 记录使用者是否已确认覆盖当前默认回复。 */
  setDefaultReplyConfirmation: (confirmed: boolean) => void;
  /** setShopRulesConfirmation 记录使用者是否已确认覆盖当前店铺规则。 */
  setShopRulesConfirmation: (confirmed: boolean) => void;
  /** applySelection 按当前勾选逐条调用既有写入端点；覆盖写入未显式确认时本地拦下且不发请求。 */
  applySelection: () => Promise<void>;
  /** clearOutcomes 清空上一次写入的逐条结果。 */
  clearOutcomes: () => void;
};

// shouldCommit 判断一次异步响应是否仍属于当前代次且组件仍然挂载；过期响应与卸载后的响应一律丢弃。
const shouldCommit = (
  mounted: boolean,
  signal: AbortSignal,
  generation: number,
  currentGeneration: number,
): boolean => mounted && !signal.aborted && generation === currentGeneration;

/**
 * useReadinessSnapshot 提供自检快照读取与显式深度检测。
 * 挂载时只读取快照；深度检测只可能由调用方在事件处理器里触发，快照读取永远不会代为执行任何耗 token 或有外部副作用的检查。
 * 深度检测结论不写回服务端：快照里的动作项恒为 not_run，因此本 Hook 把本次执行结论并入本地快照并重新统计读数，
 * 之后不再重新读取快照，否则刚跑出的结论会被服务端的 not_run 占位覆盖。
 */
export const useReadinessSnapshot = (): ReadinessSnapshotHookResult => {
  // snapshot 保存最近一次成功读取的快照，并叠加本次会话内已执行的深度检测结论；它属于服务端事实与本地结论的合并视图。
  const [snapshot, setSnapshot] = useState<ReadinessSnapshot | null>(null);
  // loading 表示快照读取是否正在等待。
  const [loading, setLoading] = useState(false);
  // checking 表示显式深度检测是否正在等待。
  const [checking, setChecking] = useState(false);
  // error 保存最近一次真实请求的固定中文失败提示；上游原始报错永远不会被写入这里。
  const [error, setError] = useState('');
  // mountedRef 记录组件是否仍挂载；卸载后的响应不得再写入界面状态。
  const mountedRef = useRef(true);
  // generationRef 是快照域请求的代次计数器；每次新请求都会推进它，使更早的响应无法覆盖当前状态。
  const generationRef = useRef(0);
  // controllerRef 持有快照域当前请求的取消控制器；新请求与卸载都会取消它。
  const controllerRef = useRef<AbortController | null>(null);
  // checkingRef 是深度检测的在飞门闩；每次执行都真实消耗 token 且可能真发通知，重复点击绝不能发出第二个请求。
  const checkingRef = useRef(false);

  // 挂载状态与卸载清理：卸载时推进代次并取消在途请求，保证 StrictMode 重挂载后不会写入旧响应。
  useEffect(/* 生命周期副作用维护挂载标记，并在卸载时释放控制器与在飞门闩。 */ () => {
    mountedRef.current = true;
    return /* 清理函数把组件标记为已卸载、推进代次并取消在途请求。 */ () => {
      mountedRef.current = false;
      generationRef.current += 1;
      controllerRef.current?.abort();
      controllerRef.current = null;
      checkingRef.current = false;
    };
  }, []);

  // loadSnapshot 需要稳定的函数身份作为首屏副作用依赖，因此用空依赖缓存；它只读写引用与状态设置器。
  const loadSnapshot = useCallback(/* loadSnapshotAction 重新读取只读快照。 */ async (): Promise<void> => {
    // generation 是本次请求独占的代次；它大于任何更早的请求。
    const generation = generationRef.current + 1;
    generationRef.current = generation;
    controllerRef.current?.abort();
    // controller 是本次请求的取消控制器；它同时负责取消与过期判定。
    const controller = new AbortController();
    controllerRef.current = controller;
    setLoading(true);
    setError('');
    try {
      // next 是本次读取到的权威快照；它零平台请求、零 token、零外部副作用。
      const next = await getReadinessSnapshot({ signal: controller.signal });
      if (!shouldCommit(mountedRef.current, controller.signal, generation, generationRef.current)) return;
      setSnapshot(next);
    } catch (loadError /* loadError 是本次快照读取的失败原因。 */) {
      if (!shouldCommit(mountedRef.current, controller.signal, generation, generationRef.current)) return;
      if (isReadinessAbortError(loadError)) return;
      setError(toReadinessErrorMessage(loadError, '读取开卖就绪快照失败，请稍后重试。'));
    } finally {
      if (mountedRef.current && generation === generationRef.current) setLoading(false);
    }
  }, []);

  // runChecks 用使用者勾选的动作键执行一次显式深度检测；空集合在本地拦下且不发请求，在飞时重复点击同样拦下。
  const runChecks = async (keys: string[]): Promise<boolean> => {
    // actionableKeys 是去除空白与重复后的动作键集合；顺序保持使用者勾选顺序。
    const actionableKeys = [...new Set(keys.map(/* key 是使用者勾选的单个动作键。 */ key => key.trim()).filter(/* key 是已去除空白的动作键。 */ key => key.length > 0))];
    if (actionableKeys.length === 0) {
      setError('请先勾选至少一项深度检测。');
      return false;
    }
    if (checkingRef.current) return false;
    checkingRef.current = true;
    // generation 是本次请求独占的代次。
    const generation = generationRef.current + 1;
    generationRef.current = generation;
    controllerRef.current?.abort();
    // controller 是本次请求的取消控制器。
    const controller = new AbortController();
    controllerRef.current = controller;
    setChecking(true);
    setError('');
    try {
      // result 是本次实际执行的检查项结论；单项失败写进该项状态，不整体翻成失败。
      const result = await runReadinessChecks(actionableKeys, { signal: controller.signal });
      if (!shouldCommit(mountedRef.current, controller.signal, generation, generationRef.current)) return false;
      setSnapshot(/* previous 是界面当前持有的快照；函数式更新保证并发写入不会互相覆盖。 */ previous => applyExecutedReadinessChecks(previous, result.checks));
      return true;
    } catch (runError /* runError 是本次深度检测的失败原因。 */) {
      if (!shouldCommit(mountedRef.current, controller.signal, generation, generationRef.current)) return false;
      if (isReadinessAbortError(runError)) return false;
      setError(toReadinessErrorMessage(runError, '深度检测失败，请稍后重试。'));
      return false;
    } finally {
      if (mountedRef.current && generation === generationRef.current) setChecking(false);
      if (generation === generationRef.current) checkingRef.current = false;
    }
  };

  // 首屏只读取只读快照；深度检测永远不会在挂载时被代为执行。
  useEffect(/* 首屏副作用在挂载时读取一次快照，卸载清理由生命周期副作用负责。 */ () => {
    void loadSnapshot().catch(/* initialLoadError 是首屏读取的失败原因，Hook 已保存固定中文提示。 */ () => undefined);
  }, [loadSnapshot]);

  return { snapshot, loading, checking, error, loadSnapshot, runChecks };
};

/**
 * useReadinessAccounts 提供草拟账号下拉需要的非敏感账号摘要。
 * 该读取只取展示与可选性判断需要的字段，不触碰任何凭证。
 */
export const useReadinessAccounts = (): ReadinessAccountsHookResult => {
  // accounts 保存最近一次成功读取的账号摘要。
  const [accounts, setAccounts] = useState<ReadinessAccountOption[]>([]);
  // loadingAccounts 表示账号摘要读取是否正在等待。
  const [loadingAccounts, setLoadingAccounts] = useState(false);
  // accountsError 保存账号摘要读取失败的固定中文提示。
  const [accountsError, setAccountsError] = useState('');
  // mountedRef 记录组件是否仍挂载。
  const mountedRef = useRef(true);
  // generationRef 是账号域请求的代次计数器。
  const generationRef = useRef(0);
  // controllerRef 持有账号域当前请求的取消控制器。
  const controllerRef = useRef<AbortController | null>(null);

  // 挂载状态与卸载清理。
  useEffect(/* 生命周期副作用维护挂载标记，并在卸载时释放控制器。 */ () => {
    mountedRef.current = true;
    return /* 清理函数把组件标记为已卸载、推进代次并取消在途请求。 */ () => {
      mountedRef.current = false;
      generationRef.current += 1;
      controllerRef.current?.abort();
      controllerRef.current = null;
    };
  }, []);

  // loadAccounts 需要稳定的函数身份作为首屏副作用依赖，因此用空依赖缓存。
  const loadAccounts = useCallback(/* loadAccountsAction 重新读取账号摘要。 */ async (): Promise<void> => {
    // generation 是本次请求独占的代次。
    const generation = generationRef.current + 1;
    generationRef.current = generation;
    controllerRef.current?.abort();
    // controller 是本次请求的取消控制器。
    const controller = new AbortController();
    controllerRef.current = controller;
    setLoadingAccounts(true);
    setAccountsError('');
    try {
      // next 是本次读取到的账号摘要。
      const next = await listReadinessAccountOptions({ signal: controller.signal });
      if (!shouldCommit(mountedRef.current, controller.signal, generation, generationRef.current)) return;
      setAccounts(next);
    } catch (loadError /* loadError 是本次账号摘要读取的失败原因。 */) {
      if (!shouldCommit(mountedRef.current, controller.signal, generation, generationRef.current)) return;
      if (isReadinessAbortError(loadError)) return;
      setAccountsError(toReadinessErrorMessage(loadError, '读取账号列表失败，请稍后重试。'));
    } finally {
      if (mountedRef.current && generation === generationRef.current) setLoadingAccounts(false);
    }
  }, []);

  // 首屏只读取账号摘要；它与快照读取互不依赖，页面可以并行发起。
  useEffect(/* 首屏副作用在挂载时读取一次账号摘要。 */ () => {
    void loadAccounts().catch(/* initialLoadError 是首屏读取的失败原因，Hook 已保存固定中文提示。 */ () => undefined);
  }, [loadAccounts]);

  return { accounts, loadingAccounts, accountsError, loadAccounts };
};

/**
 * useReadinessDrafts 提供 AI 草拟、逐条勾选与既有写入端点编排。
 * 草拟只返回建议；写入必须由使用者逐条勾选后触发，且关键词只能追加、覆盖写入必须显式确认。
 */
export const useReadinessDrafts = (): ReadinessDraftsHookResult => {
  // accountId 是使用者选定的草拟账号标识；它属于表单状态，不与服务端数据混存。
  const [accountId, setAccountId] = useState('');
  // category 是使用者输入的主营品类；快照里的聚合建议只能预填它。
  const [category, setCategory] = useState('');
  // draft 保存最近一次成功草拟的结果；它只包含建议，不含任何已写入的配置。
  const [draft, setDraft] = useState<ReadinessDraftResult | null>(null);
  // drafting 表示草拟请求是否正在等待。
  const [drafting, setDrafting] = useState(false);
  // draftError 保存草拟与写入校验的固定中文失败提示。
  const [draftError, setDraftError] = useState('');
  // selection 是使用者当前勾选的待写入条目；草拟结果到达后没有任何条目被默认勾选。
  const [selection, setSelection] = useState<ReadinessDraftSelection>(emptyReadinessSelection);
  // confirmation 是两项覆盖写入的显式确认状态；确认框不会默认勾选。
  const [confirmation, setConfirmation] = useState<ReadinessOverwriteConfirmation>(emptyReadinessOverwriteConfirmation);
  // outcomes 保存最近一次写入的逐条结果。
  const [outcomes, setOutcomes] = useState<ReadinessWriteOutcome[]>([]);
  // writing 表示写入请求是否正在等待。
  const [writing, setWriting] = useState(false);
  // mountedRef 记录组件是否仍挂载。
  const mountedRef = useRef(true);
  // draftGenerationRef 是草拟请求的代次计数器；切换账号会推进它，让旧账号的草拟响应无法落地。
  const draftGenerationRef = useRef(0);
  // draftControllerRef 持有草拟请求的取消控制器。
  const draftControllerRef = useRef<AbortController | null>(null);
  // writeGenerationRef 是写入请求的代次计数器。
  const writeGenerationRef = useRef(0);
  // writeControllerRef 持有写入请求的取消控制器。
  const writeControllerRef = useRef<AbortController | null>(null);
  // draftingRef 是草拟请求的在飞门闩；每次草拟都真实消耗 token，重复点击绝不能发出第二个请求。
  const draftingRef = useRef(false);
  // writingRef 是写入请求的在飞门闩；写入会修改真实配置，重复点击绝不能发出第二轮写入。
  const writingRef = useRef(false);

  // 挂载状态与卸载清理：卸载时取消草拟与写入两类在途请求。
  useEffect(/* 生命周期副作用维护挂载标记，并在卸载时释放两类控制器与在飞门闩。 */ () => {
    mountedRef.current = true;
    return /* 清理函数把组件标记为已卸载、推进两域代次并取消在途请求。 */ () => {
      mountedRef.current = false;
      draftGenerationRef.current += 1;
      writeGenerationRef.current += 1;
      draftControllerRef.current?.abort();
      writeControllerRef.current?.abort();
      draftControllerRef.current = null;
      writeControllerRef.current = null;
      draftingRef.current = false;
      writingRef.current = false;
    };
  }, []);

  // changeAccountId 切换账号并丢弃该账号下已失效的草拟结果、勾选、确认与写入结果。
  const changeAccountId = (nextAccountId: string): void => {
    draftGenerationRef.current += 1;
    writeGenerationRef.current += 1;
    draftControllerRef.current?.abort();
    writeControllerRef.current?.abort();
    draftControllerRef.current = null;
    writeControllerRef.current = null;
    draftingRef.current = false;
    writingRef.current = false;
    setAccountId(nextAccountId);
    setDraft(null);
    setSelection(emptyReadinessSelection());
    setConfirmation(emptyReadinessOverwriteConfirmation());
    setOutcomes([]);
    setDraftError('');
    setDrafting(false);
    setWriting(false);
  };

  // changeCategory 改写主营品类输入；它不会触发任何请求。
  const changeCategory = (nextCategory: string): void => {
    setCategory(nextCategory);
  };

  // createDraft 用当前账号与主营品类执行一次草拟；账号或品类为空时本地拦下且不发请求，在飞时重复点击同样拦下。
  const createDraft = async (): Promise<boolean> => {
    // normalizedAccountID 是去除首尾空白后的账号标识。
    const normalizedAccountID = accountId.trim();
    // normalizedCategory 是去除首尾空白后的主营品类文本。
    const normalizedCategory = category.trim();
    if (!normalizedAccountID) {
      setDraftError('请先选择草拟使用的账号。');
      return false;
    }
    if (!normalizedCategory) {
      setDraftError('请先填写主营品类。');
      return false;
    }
    if (draftingRef.current) return false;
    draftingRef.current = true;
    // generation 是本次请求独占的代次。
    const generation = draftGenerationRef.current + 1;
    draftGenerationRef.current = generation;
    draftControllerRef.current?.abort();
    // controller 是本次请求的取消控制器。
    const controller = new AbortController();
    draftControllerRef.current = controller;
    setDrafting(true);
    setDraftError('');
    setOutcomes([]);
    try {
      // result 是本次草拟结果；它只包含建议，不写入任何配置。
      const result = await createReadinessDraft(normalizedAccountID, normalizedCategory, { signal: controller.signal });
      if (!shouldCommit(mountedRef.current, controller.signal, generation, draftGenerationRef.current)) return false;
      setDraft(result);
      setSelection(emptyReadinessSelection());
      setConfirmation(emptyReadinessOverwriteConfirmation());
      return true;
    } catch (draftFailed /* draftFailed 是本次草拟的失败原因。 */) {
      if (!shouldCommit(mountedRef.current, controller.signal, generation, draftGenerationRef.current)) return false;
      if (isReadinessAbortError(draftFailed)) return false;
      setDraftError(toReadinessErrorMessage(draftFailed, 'AI 草拟失败，请稍后重试。'));
      return false;
    } finally {
      if (mountedRef.current && generation === draftGenerationRef.current) setDrafting(false);
      if (generation === draftGenerationRef.current) draftingRef.current = false;
    }
  };

  // toggleKeyword 切换第 index 条关键词建议的勾选状态；下一值依赖上一个值，因此使用函数式更新。
  const toggleKeyword = (index: number): void => {
    setSelection(/* previous 是当前勾选状态。 */ previous => ({
      ...previous,
      keywordIndexes: previous.keywordIndexes.includes(index)
        ? previous.keywordIndexes.filter(/* current 是当前保留的关键词序号。 */ current => current !== index)
        : [...previous.keywordIndexes, index],
    }));
  };

  // toggleDefaultReply 切换草拟默认回复的勾选状态。
  const toggleDefaultReply = (): void => {
    setSelection(/* previous 是当前勾选状态。 */ previous => ({ ...previous, defaultReply: !previous.defaultReply }));
  };

  // toggleDeliveryTemplate 切换第 index 套发货模板建议的勾选状态。
  const toggleDeliveryTemplate = (index: number): void => {
    setSelection(/* previous 是当前勾选状态。 */ previous => ({
      ...previous,
      deliveryTemplateIndexes: previous.deliveryTemplateIndexes.includes(index)
        ? previous.deliveryTemplateIndexes.filter(/* current 是当前保留的发货模板序号。 */ current => current !== index)
        : [...previous.deliveryTemplateIndexes, index],
    }));
  };

  // toggleShopRules 切换草拟店铺规则的勾选状态。
  const toggleShopRules = (): void => {
    setSelection(/* previous 是当前勾选状态。 */ previous => ({ ...previous, shopRules: !previous.shopRules }));
  };

  // setDefaultReplyConfirmation 记录使用者是否已确认覆盖当前默认回复。
  const setDefaultReplyConfirmation = (confirmed: boolean): void => {
    setConfirmation(/* previous 是当前确认状态。 */ previous => ({ ...previous, defaultReply: confirmed }));
  };

  // setShopRulesConfirmation 记录使用者是否已确认覆盖当前店铺规则。
  const setShopRulesConfirmation = (confirmed: boolean): void => {
    setConfirmation(/* previous 是当前确认状态。 */ previous => ({ ...previous, shopRules: confirmed }));
  };

  // clearOutcomes 清空上一次写入的逐条结果。
  const clearOutcomes = (): void => {
    setOutcomes([]);
  };

  // applySelection 按当前勾选逐条调用既有写入端点；覆盖写入未显式确认时本地拦下且不发请求，在飞时重复点击同样拦下。
  const applySelection = async (): Promise<void> => {
    if (!draft) {
      setDraftError('请先执行一次草拟。');
      return;
    }
    if (writingRef.current) return;
    if (selection.keywordIndexes.length === 0 && !selection.defaultReply && selection.deliveryTemplateIndexes.length === 0 && !selection.shopRules) {
      setDraftError('请先勾选至少一条要写入的建议。');
      return;
    }
    if (selection.defaultReply && draft.existingDefaultReply && !confirmation.defaultReply) {
      setDraftError('默认回复是整行覆盖，当前已配置内容非空，请先显式确认覆盖。');
      return;
    }
    if (selection.shopRules && draft.existingShopRules && !confirmation.shopRules) {
      setDraftError('店铺规则是整行覆盖，当前已配置内容非空，请先显式确认覆盖。');
      return;
    }
    writingRef.current = true;
    // generation 是本次写入独占的代次。
    const generation = writeGenerationRef.current + 1;
    writeGenerationRef.current = generation;
    writeControllerRef.current?.abort();
    // controller 是本次写入的取消控制器。
    const controller = new AbortController();
    writeControllerRef.current = controller;
    // targetAccountID 是本次写入锁定的账号标识；写入期间切换账号会让本次结果整体作废。
    const targetAccountID = accountId;
    // currentDraft 是本次写入依据的草拟结果快照。
    const currentDraft = draft;
    // currentSelection 是本次写入依据的勾选快照。
    const currentSelection = selection;
    setWriting(true);
    setDraftError('');
    setOutcomes([]);
    // appendOutcome 追加一条写入结果；下一值依赖上一个值，因此使用函数式更新。
    const appendOutcome = (outcome: ReadinessWriteOutcome): void => {
      if (!shouldCommit(mountedRef.current, controller.signal, generation, writeGenerationRef.current)) return;
      setOutcomes(/* previous 是已累积的写入结果。 */ previous => [...previous, outcome]);
    };
    try {
      // keywordIndexes 是按序号升序排列的关键词勾选集合，保证写入顺序与展示顺序一致。
      const keywordIndexes = [...currentSelection.keywordIndexes].sort(/* left、right 是待比较的两个关键词序号。 */ (left, right) => left - right);
      for (const index /* index 是本次要追加的关键词建议序号。 */ of keywordIndexes) {
        // suggestion 是本次要追加的关键词建议；序号越界时跳过。
        const suggestion = currentDraft.keywords[index];
        if (!suggestion) continue;
        try {
          await appendKeywordReply(targetAccountID, suggestion.keyword, suggestion.reply, { signal: controller.signal });
          appendOutcome({ kind: 'keyword', index, label: suggestion.keyword, succeeded: true, message: '已追加到关键词回复规则。' });
        } catch (keywordError /* keywordError 是本次关键词追加的失败原因。 */) {
          if (!shouldCommit(mountedRef.current, controller.signal, generation, writeGenerationRef.current)) return;
          appendOutcome({ kind: 'keyword', index, label: suggestion.keyword, succeeded: false, message: toReadinessErrorMessage(keywordError, '关键词追加失败，请稍后重试。') });
        }
      }
      if (currentSelection.defaultReply) {
        try {
          await saveAccountDefaultReply(targetAccountID, currentDraft.defaultReply, { signal: controller.signal });
          appendOutcome({ kind: 'default_reply', index: 0, label: '默认回复', succeeded: true, message: '已整行覆盖默认回复。' });
        } catch (replyError /* replyError 是本次默认回复写入的失败原因。 */) {
          if (!shouldCommit(mountedRef.current, controller.signal, generation, writeGenerationRef.current)) return;
          appendOutcome({ kind: 'default_reply', index: 0, label: '默认回复', succeeded: false, message: toReadinessErrorMessage(replyError, '默认回复写入失败，请稍后重试。') });
        }
      }
      // templateIndexes 是按序号升序排列的发货模板勾选集合。
      const templateIndexes = [...currentSelection.deliveryTemplateIndexes].sort(/* left、right 是待比较的两个发货模板序号。 */ (left, right) => left - right);
      for (const index /* index 是本次要创建的发货模板建议序号。 */ of templateIndexes) {
        // template 是本次要创建的发货模板建议；序号越界时跳过。
        const template = currentDraft.deliveryTemplates[index];
        if (!template) continue;
        try {
          await createReadinessDeliveryTemplate(template, { signal: controller.signal });
          appendOutcome({ kind: 'delivery_template', index, label: template.name, succeeded: true, message: '已写入当前登录用户名下的发货模板。' });
        } catch (templateError /* templateError 是本次发货模板创建的失败原因。 */) {
          if (!shouldCommit(mountedRef.current, controller.signal, generation, writeGenerationRef.current)) return;
          appendOutcome({ kind: 'delivery_template', index, label: template.name, succeeded: false, message: toReadinessErrorMessage(templateError, '发货模板写入失败，请稍后重试。') });
        }
      }
      if (currentSelection.shopRules) {
        try {
          await saveAccountShopRules(targetAccountID, currentDraft.shopRules, { signal: controller.signal });
          appendOutcome({ kind: 'shop_rules', index: 0, label: '店铺规则', succeeded: true, message: '已整行覆盖店铺规则。' });
        } catch (rulesError /* rulesError 是本次店铺规则写入的失败原因。 */) {
          if (!shouldCommit(mountedRef.current, controller.signal, generation, writeGenerationRef.current)) return;
          appendOutcome({ kind: 'shop_rules', index: 0, label: '店铺规则', succeeded: false, message: toReadinessErrorMessage(rulesError, '店铺规则写入失败，请稍后重试。') });
        }
      }
    } finally {
      if (mountedRef.current && generation === writeGenerationRef.current) setWriting(false);
      if (generation === writeGenerationRef.current) writingRef.current = false;
    }
  };

  return {
    accountId,
    category,
    draft,
    drafting,
    draftError,
    selection,
    confirmation,
    outcomes,
    writing,
    changeAccountId,
    changeCategory,
    createDraft,
    toggleKeyword,
    toggleDefaultReply,
    toggleDeliveryTemplate,
    toggleShopRules,
    setDefaultReplyConfirmation,
    setShopRulesConfirmation,
    applySelection,
    clearOutcomes,
  };
};
