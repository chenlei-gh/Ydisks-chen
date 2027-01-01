import { AlertCircle, CheckCircle2, Loader2, RefreshCw, Send, ShieldAlert, X } from 'lucide-react';
import React from 'react';
import {
  parseProactiveError,
  resetProactiveRiskBlock,
  startProactiveChat,
  type AccountDetail,
  type ProactiveFailureState,
} from '../api';

/** ProactiveChatModalProps 描述主动开聊弹窗所需的上下文与回调。 */
export interface ProactiveChatModalProps {
  /** open 控制弹窗是否展示。 */
  open: boolean;
  /** accounts 是当前可用的执行账号列表。 */
  accounts: AccountDetail[];
  /** defaultAccountID 是打开弹窗时默认选中的账号标识。 */
  defaultAccountID: string;
  /** isAdmin 表示当前用户是否具备管理员权限（仅管理员可解除账号熔断）。 */
  isAdmin?: boolean;
  /** onClose 关闭弹窗。 */
  onClose: () => void;
  /** onOpenChat 在发送成功或用户点击失败详情中的会话标识后跳转至目标会话。 */
  onOpenChat: (accountID: string, chatID: string) => void;
}

/** 生成默认幂等键，避免同一弹窗多次新建外联意外碰撞。 */
const buildProactiveRequestKey = (): string => {
  // randomPart 在浏览器支持 randomUUID 时取短随机段，否则退回时间戳与随机数。
  const randomPart = typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
    ? crypto.randomUUID().slice(0, 12)
    : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
  return `proactive-${randomPart}`;
};

/** 将冷却秒数格式化为简洁中文时长。 */
const formatCooldownSeconds = (
  /** seconds 是剩余冷却秒数。 */
  seconds: number,
): string => {
  if (seconds >= 3600) {
    // hours 是向上取整的小时数。
    const hours = Math.ceil(seconds / 3600);
    return `${seconds} 秒（约 ${hours} 小时）`;
  }
  if (seconds >= 60) {
    // minutes 是向上取整的分钟数。
    const minutes = Math.ceil(seconds / 60);
    return `${seconds} 秒（约 ${minutes} 分钟）`;
  }
  return `${seconds} 秒`;
};

/** ProactiveChatModal 提供主动联系闲鱼卖家的受控表单弹窗，支持幂等键、失败会话直达与管理员解除熔断。 */
export const ProactiveChatModal: React.FC<ProactiveChatModalProps> = ({
  open,
  accounts,
  defaultAccountID,
  isAdmin = false,
  onClose,
  onOpenChat,
}) => {
  // [accountID, setAccountID] 保存当前选择执行主动开聊的账号标识。
  const [accountID, setAccountID] = React.useState(defaultAccountID);
  // [itemID, setItemID] 保存目标闲鱼商品 ID。
  const [itemID, setItemID] = React.useState('');
  // [sellerID, setSellerID] 保存可选的目标卖家平台 ID。
  const [sellerID, setSellerID] = React.useState('');
  // [requestKey, setRequestKey] 保存本次外联幂等键。
  const [requestKey, setRequestKey] = React.useState(buildProactiveRequestKey);
  // [text, setText] 保存首条问候或询价文本。
  const [text, setText] = React.useState('');
  // [submitting, setSubmitting] 表示主动开聊请求是否正在执行。
  const [submitting, setSubmitting] = React.useState(false);
  // [resetting, setResetting] 表示管理员解除熔断请求是否正在执行。
  const [resetting, setResetting] = React.useState(false);
  // [failure, setFailure] 保存最近一次失败的结构化提示。
  const [failure, setFailure] = React.useState<ProactiveFailureState | null>(null);
  // [notice, setNotice] 保存解除熔断成功后的非错误反馈。
  const [notice, setNotice] = React.useState('');
  // generationRef 标记最新一次请求代际，防止关闭弹窗或切换账号后过期响应覆盖界面状态。
  const generationRef = React.useRef(0);
  // abortRef 保存当前在途请求的 AbortController，用于关闭弹窗或卸载时取消请求。
  const abortRef = React.useRef<AbortController | null>(null);

  /** cancelInFlight 递增代际并取消当前在途请求。 */
  const cancelInFlight = React.useCallback(/* 当前回调中止过期异步请求并推进代际计数。 */ (): void => {
    generationRef.current += 1;
    abortRef.current?.abort();
    abortRef.current = null;
  }, []);

  React.useEffect(/* 当前副作用在弹窗打开或默认账号变更时重置瞬时状态并同步账号。 */ () => {
    if (!open) {
      cancelInFlight();
      setSubmitting(false);
      setResetting(false);
      setFailure(null);
      setNotice('');
      return;
    }
    setAccountID(defaultAccountID || accounts[0]?.id || '');
    setRequestKey(buildProactiveRequestKey());
    setFailure(null);
    setNotice('');
  }, [open, defaultAccountID, accounts, cancelInFlight]);

  React.useEffect(/* 当前副作用在组件卸载时中止未完成请求。 */ () => /* 清理函数在卸载时取消在途请求。 */ () => cancelInFlight(), [cancelInFlight]);

  if (!open) return null;

  /** handleAccountChange 切换执行账号并清理旧账号的错误/提示及在途请求。 */
  const handleAccountChange = (
    /** nextAccountID 是用户新选中的执行账号标识。 */
    nextAccountID: string,
  ): void => {
    cancelInFlight();
    setSubmitting(false);
    setResetting(false);
    setAccountID(nextAccountID);
    setFailure(null);
    setNotice('');
  };

  /** handleSubmit 提交主动开聊首条消息并在成功后跳转至目标会话。 */
  const handleSubmit = async (
    /** event 是表单提交事件。 */
    event: React.FormEvent,
  ): Promise<void> => {
    event.preventDefault();
    if (submitting || resetting) return;
    // trimmedAccount 是去除空白后的账号 ID。
    const trimmedAccount = accountID.trim();
    // trimmedItem 是去除空白后的商品 ID。
    const trimmedItem = itemID.trim();
    // trimmedKey 是去除空白后的幂等键。
    const trimmedKey = requestKey.trim();
    // trimmedText 是去除空白后的首条消息文本。
    const trimmedText = text.trim();
    if (!trimmedAccount || !trimmedItem || !trimmedKey || !trimmedText) {
      setFailure({
        message: '请填写执行账号、商品 ID、幂等键与首条消息',
        code: 'chat_proactive_invalid',
        chatID: '',
        retryAfterSeconds: 0,
        errorKind: '',
        canResetBlock: false,
      });
      return;
    }
    cancelInFlight();
    // currentGen 捕获本次提交的代际编号。
    const currentGen = generationRef.current;
    // controller 负责在关闭或切换时取消本次网络请求。
    const controller = new AbortController();
    abortRef.current = controller;
    setSubmitting(true);
    setFailure(null);
    setNotice('');
    try {
      // result 是服务端创建或幂等回放的主动开聊结果。
      const result = await startProactiveChat(
        {
          account_id: trimmedAccount,
          item_id: trimmedItem,
          seller_id: sellerID.trim() || undefined,
          request_key: trimmedKey,
          text: trimmedText,
        },
        { signal: controller.signal },
      );
      if (generationRef.current !== currentGen) return;
      onOpenChat(result.account_id || trimmedAccount, result.chat_id);
      onClose();
    } catch (/* error 是主动开聊请求失败抛出的异常对象。 */ error) {
      if (generationRef.current !== currentGen || controller.signal.aborted) return;
      setFailure(parseProactiveError(error, isAdmin));
    } finally {
      if (generationRef.current === currentGen) {
        abortRef.current = null;
        setSubmitting(false);
      }
    }
  };

  /** handleResetRiskBlock 由管理员手动解除当前账号的 blocked_risk 熔断记录。 */
  const handleResetRiskBlock = async (): Promise<void> => {
    if (!isAdmin || resetting || submitting) return;
    // trimmedAccount 是待解除熔断的目标账号标识。
    const trimmedAccount = accountID.trim();
    if (!trimmedAccount) return;
    cancelInFlight();
    // currentGen 捕获本次解除请求的代际编号。
    const currentGen = generationRef.current;
    // controller 用于在弹窗关闭或账号切换时取消请求。
    const controller = new AbortController();
    abortRef.current = controller;
    setResetting(true);
    setNotice('');
    try {
      // resetResult 是服务端返回的已解除熔断记录统计。
      const resetResult = await resetProactiveRiskBlock(trimmedAccount, { signal: controller.signal });
      if (generationRef.current !== currentGen) return;
      setFailure(null);
      setNotice(`已解除账号 ${resetResult.account_id} 的风控熔断（清除 ${resetResult.cleared_count} 条记录），请确认账号状态后重试。`);
    } catch (/* error 是管理员解除熔断请求失败抛出的异常对象。 */ error) {
      if (generationRef.current !== currentGen || controller.signal.aborted) return;
      setFailure(parseProactiveError(error, isAdmin));
    } finally {
      if (generationRef.current === currentGen) {
        abortRef.current = null;
        setResetting(false);
      }
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/60 p-4"
      role="dialog"
      aria-modal="true"
      aria-labelledby="proactive-chat-modal-title"
      onClick={/* 当前回调点击遮罩层关闭主动开聊弹窗。 */ onClose}
    >
      <div
        className="w-full max-w-lg overflow-hidden rounded-2xl bg-white shadow-2xl"
        onClick={/* 当前回调阻止弹窗内容点击冒泡到遮罩层。 */ event => event.stopPropagation()}
      >
        <div className="flex items-center justify-between border-b border-slate-200 px-5 py-4">
          <div>
            <h3 id="proactive-chat-modal-title" className="text-base font-black text-slate-950">主动联系卖家</h3>
            <p className="mt-0.5 text-xs text-slate-500">新建会话默认以买家身份人工接管，避免误触发 AI 自动客服</p>
          </div>
          <button
            type="button"
            aria-label="关闭主动开聊弹窗"
            onClick={/* 当前回调关闭弹窗。 */ onClose}
            className="rounded-lg p-1.5 text-slate-400 transition hover:bg-slate-100 hover:text-slate-700"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        <form onSubmit={/* 当前回调提交主动开聊表单。 */ handleSubmit} className="space-y-4 px-5 py-4">
          <div>
            <label htmlFor="proactive-account" className="mb-1 block text-xs font-bold text-slate-700">执行账号</label>
            <select
              id="proactive-account"
              value={accountID}
              onChange={/* 当前回调切换执行账号并清理旧提示。 */ event => handleAccountChange(event.target.value)}
              className="h-10 w-full rounded-xl border border-slate-200 bg-white px-3 text-sm outline-none transition focus:border-sky-400 focus:ring-2 focus:ring-sky-100"
            >
              {accounts.map(/* account 是可选的执行账号项。 */ account => (
                <option key={account.id} value={account.id}>
                  {account.nickname || account.remark || account.id}
                </option>
              ))}
            </select>
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label htmlFor="proactive-item-id" className="mb-1 block text-xs font-bold text-slate-700">商品 ID（必填）</label>
              <input
                id="proactive-item-id"
                value={itemID}
                onChange={/* 当前回调更新目标商品标识。 */ event => setItemID(event.target.value)}
                placeholder="输入闲鱼商品 ID"
                className="h-10 w-full rounded-xl border border-slate-200 bg-white px-3 text-sm outline-none transition focus:border-sky-400 focus:ring-2 focus:ring-sky-100"
              />
            </div>
            <div>
              <label htmlFor="proactive-seller-id" className="mb-1 block text-xs font-bold text-slate-700">卖家 ID（可选）</label>
              <input
                id="proactive-seller-id"
                value={sellerID}
                onChange={/* 当前回调更新可选卖家标识。 */ event => setSellerID(event.target.value)}
                placeholder="已知时填写，跳过详情请求"
                className="h-10 w-full rounded-xl border border-slate-200 bg-white px-3 text-sm outline-none transition focus:border-sky-400 focus:ring-2 focus:ring-sky-100"
              />
            </div>
          </div>

          <div>
            <label htmlFor="proactive-request-key" className="mb-1 block text-xs font-bold text-slate-700">幂等键（request_key）</label>
            <div className="flex gap-2">
              <input
                id="proactive-request-key"
                value={requestKey}
                onChange={/* 当前回调允许用户手工编辑幂等键以核对或重试。 */ event => setRequestKey(event.target.value)}
                className="h-10 min-w-0 flex-1 rounded-xl border border-slate-200 bg-white px-3 font-mono text-xs outline-none transition focus:border-sky-400 focus:ring-2 focus:ring-sky-100"
              />
              <button
                type="button"
                title="生成新幂等键"
                onClick={/* 当前回调生成新的默认幂等键。 */ () => setRequestKey(buildProactiveRequestKey())}
                className="inline-flex h-10 shrink-0 items-center gap-1 rounded-xl border border-slate-200 bg-slate-50 px-3 text-xs font-bold text-slate-600 transition hover:bg-slate-100"
              >
                <RefreshCw className="h-3.5 w-3.5" />
                换一个
              </button>
            </div>
          </div>

          <div>
            <label htmlFor="proactive-text" className="mb-1 block text-xs font-bold text-slate-700">首条消息</label>
            <textarea
              id="proactive-text"
              rows={3}
              value={text}
              onChange={/* 当前回调更新首条问候消息草稿。 */ event => setText(event.target.value)}
              placeholder="你好，请问这个商品还在吗？"
              className="w-full resize-none rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm outline-none transition focus:border-sky-400 focus:ring-2 focus:ring-sky-100"
            />
          </div>

          {notice && (
            <div role="status" className="flex items-start gap-2 rounded-xl border border-emerald-200 bg-emerald-50 px-3 py-2.5 text-xs font-medium text-emerald-800">
              <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-600" />
              <span>{notice}</span>
            </div>
          )}

          {failure && (
            <div role="alert" className="space-y-2 rounded-xl border border-red-200 bg-red-50 px-3 py-2.5 text-xs text-red-800">
              <div className="flex items-start gap-2">
                <AlertCircle className="mt-0.5 h-4 w-4 shrink-0 text-red-600" />
                <div className="min-w-0 space-y-1">
                  <div className="font-bold">{failure.message}</div>
                  {failure.retryAfterSeconds > 0 && (
                    <div className="text-red-700">
                      剩余冷却：{formatCooldownSeconds(failure.retryAfterSeconds)}
                      {failure.errorKind ? `（原因：${failure.errorKind}）` : ''}
                    </div>
                  )}
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-2 pl-6">
                {failure.chatID && (
                  <button
                    type="button"
                    onClick={/* 当前回调直接跳转到已创建但首发失败的会话以便续聊核对。 */ () => {
                      onOpenChat(accountID.trim(), failure.chatID);
                      onClose();
                    }}
                    className="rounded-lg border border-sky-200 bg-white px-2.5 py-1 text-xs font-bold text-sky-700 transition hover:bg-sky-50"
                  >
                    打开已创建会话（{failure.chatID}）
                  </button>
                )}
                {failure.canResetBlock && (
                  <button
                    type="button"
                    disabled={resetting}
                    onClick={/* 当前回调触发管理员解除风控熔断请求。 */ () => void handleResetRiskBlock()}
                    className="inline-flex items-center gap-1 rounded-lg border border-amber-300 bg-amber-50 px-2.5 py-1 text-xs font-bold text-amber-900 transition hover:bg-amber-100 disabled:cursor-wait disabled:opacity-60"
                  >
                    {resetting ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <ShieldAlert className="h-3.5 w-3.5" />}
                    {resetting ? '正在解除…' : '解除该账号熔断'}
                  </button>
                )}
              </div>
            </div>
          )}

          <div className="flex items-center justify-end gap-2 border-t border-slate-100 pt-3">
            <button
              type="button"
              onClick={/* 当前回调取消并关闭弹窗。 */ onClose}
              className="rounded-xl px-4 py-2 text-sm font-bold text-slate-600 transition hover:bg-slate-100"
            >
              取消
            </button>
            <button
              type="submit"
              disabled={submitting || resetting || accounts.length === 0}
              className="inline-flex items-center gap-2 rounded-xl bg-sky-500 px-4 py-2 text-sm font-bold text-white shadow-md shadow-sky-100 transition hover:bg-sky-600 disabled:cursor-not-allowed disabled:opacity-50"
            >
              {submitting ? <Loader2 className="h-4 w-4 animate-spin" /> : <Send className="h-4 w-4" />}
              {submitting ? '正在发送…' : '发送并打开会话'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
};
