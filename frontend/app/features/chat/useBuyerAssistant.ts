import { useCallback, useEffect, useRef, useState } from 'react';

import {
  buyerAssistantDraftFromSettings,
  createDefaultBuyerAssistantDraft,
  fetchBuyerAssistant,
  updateBuyerAssistant,
  type BuyerAssistantUpdateInput,
} from './api';
import type { BuyerAssistantAction, BuyerAssistantDraft, BuyerAssistantSettings } from './models';

/** 把请求异常收敛为可直接展示的文本，不自行拼接预算或其他敏感配置。 */
const buyerAssistantErrorMessage = (
  /** err 是读取或更新采购助手时捕获的原始异常。 */
  err: unknown,
  /** fallback 是异常没有可用 message 时展示的通用中文提示。 */
  fallback: string,
): string => err instanceof Error && err.message ? err.message : fallback;

/** useBuyerAssistant 的返回值分离服务端快照、本地草稿、异步状态与用户动作。 */
export interface UseBuyerAssistantResult {
  /** settings 是当前账号会话最新的服务端快照，尚未加载或上下文失效时为 null。 */
  settings: BuyerAssistantSettings | null;
  /** draft 是用户正在编辑的表单草稿，不与服务端快照共用可变状态。 */
  draft: BuyerAssistantDraft;
  /** loading 表示当前上下文正在读取服务端配置。 */
  loading: boolean;
  /** saving 表示当前上下文正在提交一个动作。 */
  saving: boolean;
  /** error 是最近一次有效请求失败的用户可见提示，取消请求不会写入。 */
  error: string | null;
  /** configured 表示数据库是否已有显式保存的配置。 */
  configured: boolean;
  /** updateDraft 以局部补丁函数式更新当前草稿。 */
  updateDraft: (patch: Partial<BuyerAssistantDraft>) => void;
  /** submit 执行一个采购助手动作，并返回该动作是否在当前上下文成功生效。 */
  submit: (action: BuyerAssistantAction) => Promise<boolean>;
  /** reload 取消旧请求并重新读取当前上下文。 */
  reload: () => void;
}

/**
 * 管理买家侧采购助手的读取、草稿编辑和动作提交。
 * 读取与保存共用递增代次；账号、会话或 enabled 变化会重置旧快照和草稿。
 * cleanup 会取消读取与保存，所有迟到响应在写状态前同时检查代次和 AbortSignal。
 */
export const useBuyerAssistant = (
  /** accountId 是采购助手所属的闲鱼账号标识。 */
  accountId: string,
  /** chatId 是当前买家会话标识。 */
  chatId: string,
  /** enabled 控制是否允许读取和提交，关闭时只保留默认本地状态。 */
  enabled: boolean,
): UseBuyerAssistantResult => {
  // settings 保存当前账号会话的服务端快照，切换上下文后立即清空，避免串用其他会话数据。
  const [settings, setSettings] = useState<BuyerAssistantSettings | null>(null);
  // draft 保存独立于服务端快照的可编辑表单，切会话时恢复默认值。
  const [draft, setDraft] = useState<BuyerAssistantDraft>(createDefaultBuyerAssistantDraft);
  // loading 跟踪当前有效读取请求，旧请求结束不能清除新请求的加载状态。
  const [loading, setLoading] = useState(false);
  // saving 跟踪当前有效动作请求，为全部动作按钮提供禁用状态。
  const [saving, setSaving] = useState(false);
  // error 保存最近一次未被取消且仍属于当前上下文的请求失败提示。
  const [error, setError] = useState<string | null>(null);
  // reloadVersion 通过递增触发同一账号会话的重新读取，不作为服务端数据存储。
  const [reloadVersion, setReloadVersion] = useState(0);
  // requestSeqRef 为每次读取和保存分配递增代次，使迟到的旧响应失去写状态资格。
  const requestSeqRef = useRef(0);
  // loadControllerRef 指向当前读取控制器，保存或上下文切换时会中止旧读取。
  const loadControllerRef = useRef<AbortController | null>(null);
  // saveControllerRef 指向当前保存控制器，重新加载、切会话或卸载时会中止旧保存。
  const saveControllerRef = useRef<AbortController | null>(null);
  // savingRef 在点击事件同步阶段阻止重入，避免等待 React 渲染期间发出重复 PUT。
  const savingRef = useRef(false);

  useEffect(/* 同步采购助手服务端配置到本地快照与表单草稿；cleanup 中止在途读取和保存并使旧响应失效。 */ () => {
    // requestSeq 是本次读取的独占代次，后续读取或保存会使它失效。
    const requestSeq = ++requestSeqRef.current;
    loadControllerRef.current?.abort();
    saveControllerRef.current?.abort();
    savingRef.current = false;
    setSettings(null);
    setDraft(createDefaultBuyerAssistantDraft());
    setSaving(false);
    setError(null);
    if (!enabled || !accountId || !chatId) {
      setLoading(false);
      return undefined;
    }
    // controller 只拥有本次读取的取消权，cleanup 不直接写入已卸载组件的状态。
    const controller = new AbortController();
    loadControllerRef.current = controller;
    setLoading(true);
    void fetchBuyerAssistant(accountId, chatId, controller.signal).then(/* nextSettings 是本次读取成功返回的服务端规范快照。 */ nextSettings => {
      if (requestSeqRef.current !== requestSeq || controller.signal.aborted) return;
      setSettings(nextSettings);
      setDraft(buyerAssistantDraftFromSettings(nextSettings));
      setError(null);
    }).catch(/* err 是本次读取失败的原因；已取消或过期请求直接忽略。 */ err => {
      if (requestSeqRef.current !== requestSeq || controller.signal.aborted) return;
      setError(buyerAssistantErrorMessage(err, '读取采购助手配置失败'));
    }).finally(/* 当前收尾只释放仍属于本代次的加载状态。 */ () => {
      if (requestSeqRef.current !== requestSeq || controller.signal.aborted) return;
      setLoading(false);
    });
    return /* cleanup 取消当前读取以及由本上下文发起的保存，防止旧上下文晚到回写。 */ () => {
      controller.abort();
      saveControllerRef.current?.abort();
    };
  }, [accountId, chatId, enabled, reloadVersion]);

  /** 以函数式更新合并局部草稿补丁，避免连续输入覆盖彼此。 */
  const updateDraft = useCallback(/* updateDraftCallback 把局部输入补丁合并到最新草稿。 */ (
    /** patch 是用户本次编辑涉及的草稿字段。 */
    patch: Partial<BuyerAssistantDraft>,
  ): void => {
    setDraft(/* currentDraft 是 React 提交本次更新前的最新草稿。 */ currentDraft => ({ ...currentDraft, ...patch }));
  }, []);

  /** 提交保存、暂停、恢复或人工接管；保存成功后只用服务端规范值回填，且 resetProgress 复位为 false。 */
  const submit = useCallback(/* submitCallback 在当前上下文中执行一次动作并捕获全部请求异常。 */ async (
    /** action 是用户本次点击对应的采购助手动作。 */
    action: BuyerAssistantAction,
  ): Promise<boolean> => {
    if (savingRef.current || !enabled || !accountId || !chatId) return false;
    // requestSeq 使旧读取立即失效，防止保存期间旧 GET 覆盖 PUT 的规范结果。
    const requestSeq = ++requestSeqRef.current;
    loadControllerRef.current?.abort();
    // controller 拥有本次 PUT 的取消权，旧上下文完成时不得覆盖新上下文。
    const controller = new AbortController();
    saveControllerRef.current = controller;
    savingRef.current = true;
    setSaving(true);
    setLoading(false);
    setError(null);
    try {
      // input 只在 save 分支携带草稿，其余动作不向前端 adapter 传递无关配置。
      const input: BuyerAssistantUpdateInput = action === 'save'
        ? { accountId, chatId, action, draft }
        : { accountId, chatId, action };
      // nextSettings 是服务端接受动作后返回的规范快照。
      const nextSettings = await updateBuyerAssistant(input, controller.signal);
      if (requestSeqRef.current !== requestSeq || controller.signal.aborted) return false;
      setSettings(nextSettings);
      setDraft(buyerAssistantDraftFromSettings(nextSettings));
      setError(null);
      return true;
    } catch (/* err 是本次动作失败的原因；取消与过期响应不会生成错误提示。 */ err) {
      if (requestSeqRef.current !== requestSeq || controller.signal.aborted) return false;
      setError(buyerAssistantErrorMessage(err, '操作失败'));
      return false;
    } finally {
      if (requestSeqRef.current === requestSeq && !controller.signal.aborted) {
        savingRef.current = false;
        setSaving(false);
      }
    }
  }, [accountId, chatId, draft, enabled]);

  /** 通过递增刷新代次重新执行读取副作用，由该副作用负责取消旧请求。 */
  const reload = useCallback((): void => {
    setReloadVersion(/* currentVersion 是上一次刷新代次。 */ currentVersion => currentVersion + 1);
  }, []);

  return {
    settings,
    draft,
    loading,
    saving,
    error,
    configured: settings?.configured ?? false,
    updateDraft,
    submit,
    reload,
  };
};
