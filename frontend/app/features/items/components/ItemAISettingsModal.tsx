import { AlertCircle,Bot,Loader2,Save,X } from 'lucide-react';
import React,{ useCallback,useEffect,useRef,useState } from 'react';
import { createPortal } from 'react-dom';
import { getItemAISettings,itemErrorMessage,itemKnowledgeResyncFailureKind,resyncItemKnowledge,updateItemAISettings } from '../api';
import type { Item,ItemAIOverride,ItemAISettings,ItemKnowledgeResyncFailureKind } from '../api';

// ITEM_CONTEXT_LIMIT 是商品专属资料允许提交的最大字符数，与服务端校验保持一致。
export const ITEM_CONTEXT_LIMIT = 12_000;

// itemContextLength 按 Unicode code point 计数，与服务端的 utf8.RuneCountInString 保持一致。
const itemContextLength = (value: string): number => Array.from(value).length;

// normalizeItemAISettings 把读取或保存结果补齐为完整 UI 模型：系统区三字段缺失时按零值兜底，
// 保证界面不会因为旧数据或部分替身而渲染出 undefined，也不会把缺失误当成「已同步」。
const normalizeItemAISettings = (value: Partial<ItemAISettings> | undefined): ItemAISettings => ({
  ai_override: value?.ai_override ?? 'inherit',
  item_context: value?.item_context ?? '',
  synced_context: value?.synced_context ?? '',
  context_manual_locked: value?.context_manual_locked ?? false,
  synced_at_unix: value?.synced_at_unix ?? 0,
});

// formatSyncedAt 把系统区同步时间（Unix 秒）换算为本地时区文本；0、负数与非法值统一显示为「从未同步」，
// 因为服务端用 0 表示从未同步，直接渲染会把「未同步」伪装成 1970 年的真实同步时刻。
const formatSyncedAt = (unixSeconds: number): string => {
  if (!Number.isFinite(unixSeconds) || unixSeconds <= 0) return '从未同步';
  // date 是把 Unix 秒按本地时区还原后的同步时刻；非法时间戳同样回落到「从未同步」而不抛出。
  const date = new Date(unixSeconds * 1000);
  if (Number.isNaN(date.getTime())) return '从未同步';
  return date.toLocaleString('zh-CN', { hour12: false });
};

// resyncFailureMessage 把重同步失败类别翻译成用户可见文案；分类结果来自 adapter，原始错误对象永不展示给用户。
const resyncFailureMessage = (kind /* kind 是 adapter 归一后的失败类别，只决定展示哪句文案。 */: ItemKnowledgeResyncFailureKind): string => {
  if (kind === 'no_purchase_order') return '该商品没有关联的已上架采购单，无法同步';
  if (kind === 'inspection_not_passed') return '验货未通过，无法同步上架事实';
  return '上架事实同步失败，请稍后重试。';
};

// ItemAIOverrideOption 描述三态控件中的单个可选策略。
interface ItemAIOverrideOption {
  // value 是提交给服务端的商品级覆盖值。
  value: ItemAIOverride;
  // label 是三态控件中的简短标题。
  label: string;
  // description 说明该策略与账号级 AI 开关的关系。
  description: string;
}

// ITEM_AI_OVERRIDE_OPTIONS 按继承、启用、停用顺序提供稳定的三态选项。
const ITEM_AI_OVERRIDE_OPTIONS: readonly ItemAIOverrideOption[] = [
  { value: 'inherit', label: '继承账号', description: '跟随所属账号的 AI 客服开关' },
  { value: 'enabled', label: '强制启用', description: '该商品始终允许 AI 客服参与回复' },
  { value: 'disabled', label: '强制停用', description: '该商品跳过 AI，继续使用其他回复规则' },
];

// ItemAISettingsModalProps 描述商品级 AI 配置弹窗的输入和保存回调。
export interface ItemAISettingsModalProps {
  // item 是当前正在编辑 AI 配置的商品；为空时弹窗不渲染。
  item: Item | null;
  // open 表示弹窗当前是否可见。
  open: boolean;
  // onClose 关闭弹窗并释放当前请求所有权。
  onClose: () => void;
  // onSaved 将服务端确认后的配置同步回商品列表卡片。
  onSaved: (settings: ItemAISettings) => void;
}

// ItemAISettingsModal 负责按需加载、编辑并保存单件商品的 AI 客服配置。
export const ItemAISettingsModal: React.FC<ItemAISettingsModalProps> = ({ item, open, onClose, onSaved }) => {
  // [settings, setSettings] 保存弹窗内可编辑且在失败后继续保留的配置草稿；系统区三字段只读展示，不提供任何编辑入口。
  const [settings, setSettings] = useState<ItemAISettings>(() => normalizeItemAISettings(undefined));
  // [loading, setLoading] 表示弹窗是否正在读取服务端配置。
  const [loading, setLoading] = useState(false);
  // [saving, setSaving] 表示用户提交是否仍在进行。
  const [saving, setSaving] = useState(false);
  // [errorMessage, setErrorMessage] 保存当前加载或保存失败的用户可见说明。
  const [errorMessage, setErrorMessage] = useState('');
  // [loadFailed, setLoadFailed] 阻止未取得服务端原值时提交空资料覆盖已有配置。
  const [loadFailed, setLoadFailed] = useState(false);
  // [loadRevision, setLoadRevision] 由用户点击重试时递增，重新触发当前商品配置读取。
  const [loadRevision, setLoadRevision] = useState(0);
  // [resyncing, setResyncing] 表示上架事实重同步请求是否仍在飞行中；切换商品或关闭弹窗时必须复位。
  const [resyncing, setResyncing] = useState(false);
  // [resyncErrorMessage, setResyncErrorMessage] 保存重同步失败的分类文案；切换商品或关闭弹窗时必须清空。
  const [resyncErrorMessage, setResyncErrorMessage] = useState('');
  // requestGeneration 标识当前弹窗请求代次，旧商品响应不得覆盖新商品草稿。
  const requestGeneration = useRef(0);
  // loadController 保存当前读取请求的取消控制器。
  const loadController = useRef<AbortController | null>(null);
  // saveController 保存当前保存请求的取消控制器。
  const saveController = useRef<AbortController | null>(null);
  // resyncController 保存当前重同步请求的取消控制器；切换商品或关闭弹窗时必须中止它。
  const resyncController = useRef<AbortController | null>(null);

  // cancelRequests 取消弹窗当前持有的读取、保存和重同步请求。
  const cancelRequests = useCallback(/* cancelRequestsCallback 释放旧商品或已关闭弹窗的网络请求。 */ () => {
    loadController.current?.abort();
    saveController.current?.abort();
    resyncController.current?.abort();
    loadController.current = null;
    saveController.current = null;
    resyncController.current = null;
  }, []);

  useEffect(/* itemSettingsLoadEffect 在弹窗打开或商品切换时读取一次完整配置。 */ () => {
    if (!open || !item) return undefined;
    cancelRequests();
    // generation 是本次商品配置读取的单调递增代次。
    const generation = ++requestGeneration.current;
    // controller 允许关闭弹窗或切换商品时取消本次读取。
    const controller = new AbortController();
    loadController.current = controller;
    setSettings(normalizeItemAISettings({ ai_override: item.ai_override || 'inherit', item_context: '' }));
    setErrorMessage('');
    setResyncErrorMessage('');
    setLoadFailed(false);
    setLoading(true);
    setSaving(false);
    setResyncing(false);
    void getItemAISettings(item.cookie_id, item.item_id, { signal: controller.signal })
      .then(/* settingsResponseHandler 仅接收当前商品仍有效的读取结果。 */ response => {
        if (generation !== requestGeneration.current || controller.signal.aborted) return;
        setSettings(normalizeItemAISettings(response));
        setLoadFailed(false);
      })
      .catch(/* settingsLoadErrorHandler 忽略主动取消，并展示仍有效的加载失败。 */ error => {
        if (generation !== requestGeneration.current || controller.signal.aborted) return;
        setLoadFailed(true);
        setErrorMessage(itemErrorMessage(error, '商品 AI 配置加载失败，请重试。'));
      })
      .finally(/* settingsLoadFinallyHandler 只结束当前代次的加载状态。 */ () => {
        if (generation === requestGeneration.current && !controller.signal.aborted) setLoading(false);
      });
    return /* itemSettingsLoadCleanup 取消离开当前商品后仍在执行的读取、保存或重同步。 */ () => {
      controller.abort();
      saveController.current?.abort();
      resyncController.current?.abort();
    };
  }, [cancelRequests, item, loadRevision, open]);

  // closeModal 关闭弹窗，阻止所有晚到响应继续写入界面状态，并清空草稿与全部错误态。
  const closeModal = () => {
    requestGeneration.current += 1;
    cancelRequests();
    setLoading(false);
    setSaving(false);
    setResyncing(false);
    setLoadFailed(false);
    setErrorMessage('');
    setResyncErrorMessage('');
    setSettings(normalizeItemAISettings(undefined));
    onClose();
  };

  // saveSettings 校验资料长度并提交当前商品的配置草稿；重同步进行中拒绝提交，避免提交被重同步结果覆盖的旧草稿。
  const saveSettings = async () => {
    if (!item || saving || loading || resyncing || loadFailed) return;
    if (itemContextLength(settings.item_context) > ITEM_CONTEXT_LIMIT) {
      setErrorMessage(`商品资料不能超过 ${ITEM_CONTEXT_LIMIT} 个字符。`);
      return;
    }
    saveController.current?.abort();
    // generation 是本次保存所属的弹窗请求代次。
    const generation = requestGeneration.current;
    // controller 允许关闭弹窗或切换商品时取消保存。
    const controller = new AbortController();
    saveController.current = controller;
    setSaving(true);
    setErrorMessage('');
    try {
      // savedSettings 是服务端校验并持久化后的商品级 AI 配置；补齐后回写列表，避免列表拿到缺字段对象。
      const savedSettings = normalizeItemAISettings(await updateItemAISettings(item.cookie_id, item.item_id, { ai_override: settings.ai_override, item_context: settings.item_context }, { signal: controller.signal }));
      if (generation !== requestGeneration.current || controller.signal.aborted) return;
      onSaved(savedSettings);
      closeModal();
    } catch (error /* error 是保存接口返回且需要保留当前草稿的失败原因。 */) {
      if (generation !== requestGeneration.current || controller.signal.aborted) return;
      setErrorMessage(itemErrorMessage(error, '商品 AI 配置保存失败，请重试。'));
    } finally {
      if (generation === requestGeneration.current && !controller.signal.aborted) setSaving(false);
    }
  };

  // resyncKnowledge 请求服务端按已上架采购单重写系统区事实，并用返回的完整配置整体刷新弹窗草稿；
  // 读取或保存进行中拒绝发起，避免本请求与它们互相覆盖对方结果。
  const resyncKnowledge = async () => {
    if (!item || resyncing || saving || loading || loadFailed) return;
    resyncController.current?.abort();
    // generation 是本次重同步所属的弹窗请求代次；切换商品或关闭弹窗会递增它。
    const generation = requestGeneration.current;
    // controller 允许切换商品或关闭弹窗时取消本次重同步。
    const controller = new AbortController();
    resyncController.current = controller;
    setResyncing(true);
    setResyncErrorMessage('');
    try {
      // resyncedSettings 是服务端重写系统区后返回的完整配置；人工区字段以服务端值为准，不保留未提交草稿。
      const resyncedSettings = normalizeItemAISettings(await resyncItemKnowledge(item.cookie_id, item.item_id, { signal: controller.signal }));
      if (generation !== requestGeneration.current || controller.signal.aborted) return;
      setSettings(resyncedSettings);
    } catch (error /* error 是重同步失败原因，只用于归类文案，绝不直接展示。 */) {
      if (generation !== requestGeneration.current || controller.signal.aborted) return;
      setResyncErrorMessage(resyncFailureMessage(itemKnowledgeResyncFailureKind(error)));
    } finally {
      if (generation === requestGeneration.current && !controller.signal.aborted) setResyncing(false);
    }
  };

  if (!open || !item) return null;

  return createPortal(
    <div className="modal-overlay-centered" role="presentation">
      <div className="modal-container" role="dialog" aria-modal="true" aria-labelledby="item-ai-settings-title" style={{ maxWidth: '680px' }}>
        <div className="modal-header flex items-start justify-between gap-4">
          <div className="min-w-0">
            <div className="flex items-center gap-2 text-brand">
              <Bot className="h-5 w-5 shrink-0" />
              <h3 id="item-ai-settings-title" className="truncate text-xl font-extrabold text-gray-900">商品 AI 客服</h3>
            </div>
            <p className="mt-1 truncate text-xs text-gray-500" title={item.item_title || item.item_id}>{item.item_title || `商品 ${item.item_id}`}</p>
          </div>
          <button type="button" onClick={closeModal} className="rounded-xl p-2 transition-colors hover:bg-gray-100" aria-label="关闭商品 AI 配置">
            <X className="h-5 w-5 text-gray-500" />
          </button>
        </div>

        <div className="modal-body space-y-6">
          {loading ? (
            <div className="flex min-h-52 items-center justify-center gap-2 text-sm font-bold text-gray-500">
              <Loader2 className="h-5 w-5 animate-spin text-brand" />
              正在加载配置
            </div>
          ) : loadFailed ? (
            <div className="flex min-h-52 flex-col items-center justify-center gap-4 text-center">
              <AlertCircle className="h-7 w-7 text-red-500" />
              <p role="alert" className="max-w-md text-sm font-medium leading-6 text-red-700">{errorMessage}</p>
              <button type="button" onClick={/* reloadClickHandler 重新读取当前商品配置，成功前仍禁止保存。 */ () => setLoadRevision(/* previousRevision 保证连续重试都产生新请求代次。 */ previousRevision => previousRevision + 1)} className="rounded-xl bg-gray-900 px-5 py-2.5 text-sm font-bold text-white hover:bg-black">
                重新加载
              </button>
            </div>
          ) : (
            <>
              <fieldset className="space-y-3">
                <legend className="text-sm font-extrabold text-gray-900">AI 回复策略</legend>
                <div className="grid grid-cols-1 gap-2 rounded-xl bg-gray-100 p-1 sm:grid-cols-3" role="radiogroup" aria-label="商品 AI 回复策略">
                  {ITEM_AI_OVERRIDE_OPTIONS.map(/* overrideOptionRenderer 渲染单个商品 AI 三态选项。 */ option => {
                    // selected 表示当前选项是否与配置草稿一致。
                    const selected = settings.ai_override === option.value;
                    return (
                      <label key={option.value} className={`min-w-0 cursor-pointer rounded-lg px-3 py-2.5 text-left transition-colors ${selected ? 'bg-white text-gray-900 shadow-sm' : 'text-gray-500 hover:text-gray-800'}`}>
                        <input
                          type="radio"
                          name="item-ai-override"
                          value={option.value}
                          checked={selected}
                          onChange={/* overrideChangeHandler 将用户选择写入配置草稿。 */ () => setSettings(/* previousSettings 保留尚未提交的商品资料。 */ previousSettings => ({ ...previousSettings, ai_override: option.value }))}
                          className="sr-only"
                        />
                        <span className="block text-xs font-extrabold">{option.label}</span>
                        <span className="mt-1 block text-[11px] leading-4 text-gray-500">{option.description}</span>
                      </label>
                    );
                  })}
                </div>
              </fieldset>

              <div className="space-y-2">
                <div className="flex items-end justify-between gap-3">
                  <label htmlFor="item-ai-context" className="text-sm font-extrabold text-gray-900">商品专属资料</label>
                  <span className={`text-xs font-bold ${itemContextLength(settings.item_context) >= ITEM_CONTEXT_LIMIT ? 'text-red-600' : 'text-gray-400'}`}>{itemContextLength(settings.item_context)} / {ITEM_CONTEXT_LIMIT}</span>
                </div>
                <textarea
                  id="item-ai-context"
                  value={settings.item_context}
                  rows={10}
                  onChange={/* contextChangeHandler 更新商品专属资料草稿并清理旧保存错误。 */ event => {
                    // nextContext 按 Unicode 字符边界裁剪资料，避免截断代理对并保持服务端计数一致。
                    const nextContext = Array.from(event.target.value).slice(0, ITEM_CONTEXT_LIMIT).join('');
                    setSettings(/* previousSettings 保留当前商品 AI 覆盖状态。 */ previousSettings => ({ ...previousSettings, item_context: nextContext }));
                    if (errorMessage) setErrorMessage('');
                  }}
                  placeholder={'例如：\n- 材质：全新未拆封，黑色款\n- 发货：付款后 24 小时内寄出\n- 使用方式：收到后按包装内说明操作'}
                  className="ios-input min-h-56 w-full resize-y rounded-xl px-4 py-3 text-sm leading-6"
                />
              </div>

              <div className="space-y-2">
                <div className="flex items-end justify-between gap-3">
                  <span className="text-sm font-extrabold text-gray-900">上架同步事实（只读）</span>
                  <div className="flex items-center gap-3">
                    <span data-testid="item-ai-synced-at" className="text-xs font-bold text-gray-400">{formatSyncedAt(settings.synced_at_unix)}</span>
                    <button
                      type="button"
                      onClick={/* resyncClickHandler 发起当前商品的上架事实重同步。 */ () => void resyncKnowledge()}
                      disabled={resyncing || saving || loading || loadFailed}
                      className="flex items-center gap-1.5 rounded-lg bg-gray-100 px-3 py-1.5 text-xs font-bold text-gray-700 transition-colors hover:bg-gray-200 disabled:cursor-not-allowed disabled:opacity-50"
                    >
                      {resyncing ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
                      {resyncing ? '同步中...' : '重新同步'}
                    </button>
                  </div>
                </div>
                <p data-testid="item-ai-synced-context" className="min-h-24 w-full whitespace-pre-wrap break-words rounded-xl bg-gray-100 px-4 py-3 text-sm leading-6 text-gray-600">
                  {settings.synced_context.trim() === '' ? '尚未同步上架事实；上架成功后由系统自动写入。' : settings.synced_context}
                </p>
                <p data-testid="item-ai-manual-lock" className="text-xs leading-5 text-gray-500">
                  {settings.context_manual_locked ? '人工区已接管：该标记只升不降，表示人工资料已生效。' : '人工区尚未接管：尚未保存过人工资料。'}
                </p>
                {resyncErrorMessage && (
                  <p data-testid="item-ai-resync-error" role="alert" className="flex items-start gap-2 rounded-xl border border-red-100 bg-red-50 px-3 py-2.5 text-xs font-medium leading-5 text-red-700">
                    <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
                    <span>{resyncErrorMessage}</span>
                  </p>
                )}
              </div>

              {errorMessage && (
                <div role="alert" className="flex items-start gap-2 rounded-xl border border-red-100 bg-red-50 px-3 py-2.5 text-xs font-medium leading-5 text-red-700">
                  <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
                  <span>{errorMessage}</span>
                </div>
              )}
            </>
          )}
        </div>

        <div className="modal-footer flex gap-3">
          <button type="button" onClick={closeModal} className="flex-1 rounded-xl bg-gray-100 px-5 py-3 font-bold text-gray-700 transition-colors hover:bg-gray-200">取消</button>
          <button type="button" onClick={/* saveClickHandler 提交当前商品级 AI 配置。 */ () => void saveSettings()} disabled={loading || saving || resyncing || loadFailed} className="ios-btn-primary flex flex-1 items-center justify-center gap-2 rounded-xl px-5 py-3 font-bold disabled:cursor-not-allowed disabled:opacity-50">
            {saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
            {saving ? '保存中...' : '保存配置'}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
};
