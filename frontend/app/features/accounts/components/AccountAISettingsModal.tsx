import { Bot,Loader2,Save,Settings,X } from 'lucide-react';
import React from 'react';
import { createPortal } from 'react-dom';
import type { AccountDetail,AIReplySettings } from '../api';

// fieldLabelClass 是数值输入框字段标签的共享类名；八处标签外观完全一致，提取为常量避免重复字符串撑大页面分片。
const fieldLabelClass = 'block text-sm font-bold text-gray-700 mb-2';
// inputClass 是数值输入框与提示词文本框共享的基础外观类名；文本框在它之后另行追加高度与缩放类名。
const inputClass = 'w-full ios-input px-4 py-3 rounded-xl';
// hintClass 是输入框下方单位与口径说明的共享类名；八处说明文字的小字外观完全一致。
const hintClass = 'text-xs text-gray-500 mt-1';
// switchTrackClass 是开关胶囊底座的共享类名；底色由各自开关状态决定，宽度与过渡完全一致。
const switchTrackClass = 'w-14 h-8 rounded-full transition-colors duration-300 relative';
// switchThumbClass 是开关圆形滑块的共享类名；位移方向由各自开关状态决定，外观与过渡完全一致。
const switchThumbClass = 'absolute left-1 top-1 w-6 h-6 bg-white rounded-full shadow-md transition-transform duration-300';

// AccountAISettingsModalProps 描述账号 AI 设置弹窗需要的状态和回调。
export interface AccountAISettingsModalProps {
  // account 是当前正在编辑 AI 设置的账号。
  account: AccountDetail;
  // settings 是账号 AI 设置编辑草稿。
  settings: AIReplySettings;
  // saving 表示 AI 设置保存请求是否正在执行。
  saving: boolean;
  // onChange 更新 AI 设置草稿。
  onChange: (settings: AIReplySettings) => void;
  // onClose 关闭 AI 设置弹窗。
  onClose: () => void;
  // onSave 保存 AI 设置并刷新账号列表。
  onSave: () => void | Promise<void>;
}

// AccountAISettingsModal 渲染账号 AI 自动回复策略编辑界面。
export const AccountAISettingsModal: React.FC<AccountAISettingsModalProps> = ({ account, settings, saving, onChange, onClose, onSave }) => {
  // updateSettings 使用最新草稿合并单个 AI 字段变化。
  const updateSettings = (patch: Partial<AIReplySettings>) => onChange({ ...settings, ...patch });
  // handleEnabledChange 切换 AI 自动回复开关。
  const handleEnabledChange = () => updateSettings(settings.ai_enabled ? { ai_enabled: false, auto_adjust_price_enabled: false } : { ai_enabled: true });
  // handleAutoAdjustChange 切换真实订单自动改价开关，AI 议价关闭时不允许单独开启。
  const handleAutoAdjustChange = () => {
    if (!settings.ai_enabled) return;
    updateSettings({ auto_adjust_price_enabled: !settings.auto_adjust_price_enabled });
  };
  // handleReversePriceChange 切换“先拍后砍”反向自动改订单价开关；它刻意不绑定 ai_enabled，也不随 AI 自动回复关闭而联动关闭。
  const handleReversePriceChange = () => updateSettings({ reverse_price_enabled: !settings.reverse_price_enabled });
  // handleDiscountPercentChange 更新最大折扣比例。
  const handleDiscountPercentChange = (event: React.ChangeEvent<HTMLInputElement>) => updateSettings({ max_discount_percent: parseInt(event.target.value, 10) || 0 });
  // handleDiscountAmountChange 更新最大折扣金额。
  const handleDiscountAmountChange = (event: React.ChangeEvent<HTMLInputElement>) => updateSettings({ max_discount_amount: parseInt(event.target.value, 10) || 0 });
  // handleBargainRoundsChange 更新最大砍价轮次。
  const handleBargainRoundsChange = (event: React.ChangeEvent<HTMLInputElement>) => updateSettings({ max_bargain_rounds: parseInt(event.target.value, 10) || 1 });
  // handleMaxCompletionTokensChange 更新账号级最大输出 Token 数；0 表示不设置应用层上限。
  const handleMaxCompletionTokensChange = (event: React.ChangeEvent<HTMLInputElement>) => updateSettings({ max_completion_tokens: Math.max(0, parseInt(event.target.value, 10) || 0) });
  // handleBudgetChange 生成更新指定预算字段的回调；负数归零，所有预算 0 均表示不限制。
  const handleBudgetChange = (field: 'max_calls_per_chat' | 'max_calls_per_message' | 'max_duration_ms_per_chat' | 'max_duration_ms_per_message') => (event: React.ChangeEvent<HTMLInputElement>) => updateSettings({ [field]: Math.max(0, parseInt(event.target.value, 10) || 0) });
  // handlePromptChange 更新自定义 AI 提示词。
  const handlePromptChange = (event: React.ChangeEvent<HTMLTextAreaElement>) => updateSettings({ custom_prompts: event.target.value });
  // handleModeChange 更新账号 AI 工作模式。
  const handleModeChange = (mode: AIReplySettings['ai_mode']) => updateSettings({ ai_mode: mode });
  // handleSalesStrategyChange 更新账号对话策略；未显式选择时按 standard 渲染选中态。
  const handleSalesStrategyChange = (strategy: NonNullable<AIReplySettings['sales_strategy']>) => updateSettings({ sales_strategy: strategy });
  // activeSalesStrategy 是当前草稿生效的对话策略，缺失时回退 standard 以保持与后端默认行为一致。
  const activeSalesStrategy = settings.sales_strategy ?? 'standard';

  return createPortal(
    <div className="modal-overlay-centered">
      <div className="modal-container" style={{ maxWidth: '600px' }}>
        <div className="modal-header">
          <div>
            <h3 className="text-2xl font-extrabold text-gray-900 flex items-center gap-2"><Bot className="w-6 h-6 text-purple-500" />AI助手设置</h3>
            <p className="text-sm text-gray-500 mt-1">{account.nickname || account.remark || account.id}</p>
          </div>
          <button onClick={onClose} className="p-2 rounded-xl hover:bg-gray-100 transition-colors flex-shrink-0" aria-label="关闭 AI 设置"><X className="w-5 h-5 text-gray-500" /></button>
        </div>

        <div className="modal-body space-y-6">
          <div className="flex items-center justify-between p-4 bg-purple-50 rounded-xl">
            <div><div className="font-bold text-gray-900 flex items-center gap-2"><Bot className="w-4 h-4 text-purple-500" />启用 AI 自动回复</div><div className="text-xs text-gray-500">按下方模式处理买家消息</div></div>
            <button type="button" onClick={handleEnabledChange} className={`${switchTrackClass} ${settings.ai_enabled ? 'bg-brand' : 'bg-gray-300'}`} aria-label="切换 AI 自动回复">
              <span className={`${switchThumbClass} ${settings.ai_enabled ? 'translate-x-6' : 'translate-x-0'}`} />
            </button>
          </div>

          <div className="space-y-3">
            <label className="block text-sm font-bold text-gray-700">工作模式</label>
            <div className="grid grid-cols-2 rounded-lg bg-gray-100 p-1" role="group" aria-label="AI 工作模式">
              <button type="button" onClick={/* 当前回调切换到仅砍价模式。 */ () => handleModeChange('bargain_only')} className={`min-h-10 rounded-md px-3 py-2 text-sm font-bold transition-colors ${settings.ai_mode === 'bargain_only' ? 'bg-white text-gray-900 shadow-sm' : 'text-gray-500 hover:text-gray-800'}`}>仅砍价</button>
              <button type="button" onClick={/* 当前回调切换到全场景客服模式。 */ () => handleModeChange('full_service')} className={`min-h-10 rounded-md px-3 py-2 text-sm font-bold transition-colors ${settings.ai_mode === 'full_service' ? 'bg-white text-gray-900 shadow-sm' : 'text-gray-500 hover:text-gray-800'}`}>全场景客服</button>
            </div>
            <p className="text-xs leading-5 text-gray-500">{settings.ai_mode === 'full_service' ? '未命中关键词时，AI 会处理商品咨询、发货、售后和砍价消息。' : '仅在识别到砍价意图时调用 AI，其他消息继续使用默认回复。'}</p>
          </div>

          <div className="space-y-3">
            <label className="block text-sm font-bold text-gray-700">对话策略</label>
            <div className="grid grid-cols-2 rounded-lg bg-gray-100 p-1" role="group" aria-label="对话策略">
              <button type="button" onClick={/* 当前回调切换到标准客服对话策略。 */ () => handleSalesStrategyChange('standard')} className={`min-h-10 rounded-md px-3 py-2 text-sm font-bold transition-colors ${activeSalesStrategy === 'standard' ? 'bg-white text-gray-900 shadow-sm' : 'text-gray-500 hover:text-gray-800'}`}>标准客服</button>
              <button type="button" onClick={/* 当前回调切换到智能销售对话策略。 */ () => handleSalesStrategyChange('smart_sales')} className={`min-h-10 rounded-md px-3 py-2 text-sm font-bold transition-colors ${activeSalesStrategy === 'smart_sales' ? 'bg-white text-gray-900 shadow-sm' : 'text-gray-500 hover:text-gray-800'}`}>智能销售</button>
            </div>
            <p className="text-xs leading-5 text-gray-500">{activeSalesStrategy === 'smart_sales' ? '智能销售：普通关键词让位给 AI，记住买家需求与历史报价并围绕成交沟通；静默关键词、API 规则仍优先，且仍受上方工作模式约束。' : '标准客服：保持原有规则优先逻辑，关键词优先于 AI 回复，议价按固定折扣与轮次执行。'}</p>
          </div>

          <div className="flex items-center justify-between p-4 bg-amber-50 border border-amber-200 rounded-xl">
            <div className="pr-4"><div className="font-bold text-gray-900">自动执行 AI 报价改价</div><div className="text-xs text-gray-600 mt-1">AI 明确报价后，买家在 30 分钟内拍下对应商品时自动修改待付款订单价格。开启 AI 议价后，固定自动化规则改价将不能同时启用。</div></div>
            <button type="button" onClick={handleAutoAdjustChange} disabled={!settings.ai_enabled} className={`${switchTrackClass} flex-shrink-0 ${settings.auto_adjust_price_enabled ? 'bg-amber-500' : 'bg-gray-300'} ${!settings.ai_enabled ? 'opacity-50 cursor-not-allowed' : ''}`} aria-label="切换 AI 自动改价">
              <span className={`${switchThumbClass} ${settings.auto_adjust_price_enabled ? 'translate-x-6' : 'translate-x-0'}`} />
            </button>
          </div>

          <div className="flex items-center justify-between p-4 bg-red-50 border border-red-200 rounded-xl">
            <div className="pr-4"><div className="font-bold text-gray-900">先拍后砍：反向自动改订单价</div><div className="text-xs text-gray-600 mt-1">买家先拍下未付款、聊天谈妥价格后，系统会自动修改真实订单价格。默认关闭；需与上方「自动执行 AI 报价改价」同时开启才生效。AI 报价回复发送成功后异步评估，不阻塞聊天回复。</div><div className="text-xs text-red-700 mt-2">风险提示：该平台路径尚未在真实未付款订单上实测，建议先小范围验证后再全量开启。</div></div>
            <button type="button" onClick={handleReversePriceChange} className={`${switchTrackClass} flex-shrink-0 ${settings.reverse_price_enabled ? 'bg-red-500' : 'bg-gray-300'}`} aria-label="切换先拍后砍反向自动改价">
              <span className={`${switchThumbClass} ${settings.reverse_price_enabled ? 'translate-x-6' : 'translate-x-0'}`} />
            </button>
          </div>

          <div className="border-t border-gray-200 pt-6">
            <h3 className="text-lg font-bold text-gray-900 mb-4">砍价策略</h3>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
              <div><label className={fieldLabelClass}>最大折扣比例 (%)</label><input type="number" value={settings.max_discount_percent} onChange={handleDiscountPercentChange} className={inputClass} min="0" max="100" /><p className={hintClass}>例如：10 表示最多降价 10%；设为 0 表示不允许降价</p></div>
              <div><label className={fieldLabelClass}>最大折扣金额 (元)</label><input type="number" value={settings.max_discount_amount} onChange={handleDiscountAmountChange} className={inputClass} min="0" /><p className={hintClass}>例如：100 表示最多降价 100 元；设为 0 表示不允许降价</p></div>
              <div><label className={fieldLabelClass}>最大砍价轮次</label><input type="number" value={settings.max_bargain_rounds} onChange={handleBargainRoundsChange} className={inputClass} min="1" max="10" /><p className={hintClass}>买家最多可以砍价的次数</p></div>
            </div>
          </div>

          <div className="border-t border-gray-200 pt-6">
            <h3 className="text-lg font-bold text-gray-900 mb-3">模型输出限制</h3>
            <div className="max-w-md"><label className={fieldLabelClass}>最大输出 Token 数</label><input type="number" inputMode="numeric" min="0" step="1" value={settings.max_completion_tokens ?? 0} onChange={handleMaxCompletionTokensChange} className={inputClass} /><p className={hintClass}>设为 0 表示不设置应用层上限，实际输出由模型服务商决定。不同模型可能有各自的限制。</p><p className="text-xs text-amber-700 mt-1.5">提示：使用推理模型时，思考过程也会消耗输出 Token；若数值设得过小，可能导致额度耗尽、回复为空。建议保持为 0（不限制）或设得足够大。</p></div>
          </div>

          <div className="border-t border-gray-200 pt-6">
            <h3 className="text-lg font-bold text-gray-900 mb-4">调用预算</h3>
            <p className="text-xs text-gray-500 mb-4">限制 AI 在单个会话或单条消息上的调用次数与累计耗时，防止异常消息持续消耗模型费用。所有值设为 0 表示不限制；预算耗尽后该消息将回退到默认回复。</p>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <div><label className={fieldLabelClass}>单会话最多调用次数</label><input type="number" inputMode="numeric" min="0" step="1" value={settings.max_calls_per_chat ?? 0} onChange={handleBudgetChange('max_calls_per_chat')} className={inputClass} aria-label="单会话最多调用次数" /><p className={hintClass}>同一买家会话内允许的模型调用总次数</p></div>
              <div><label className={fieldLabelClass}>单条消息最多调用次数</label><input type="number" inputMode="numeric" min="0" step="1" value={settings.max_calls_per_message ?? 0} onChange={handleBudgetChange('max_calls_per_message')} className={inputClass} aria-label="单条消息最多调用次数" /><p className={hintClass}>同一买家消息含重试在内允许的调用次数</p></div>
              <div><label className={fieldLabelClass}>单会话累计耗时上限 (毫秒)</label><input type="number" inputMode="numeric" min="0" step="100" value={settings.max_duration_ms_per_chat ?? 0} onChange={handleBudgetChange('max_duration_ms_per_chat')} className={inputClass} aria-label="单会话累计耗时上限" /><p className={hintClass}>同一买家会话内模型调用的累计时长，例如 60000 表示 60 秒</p></div>
              <div><label className={fieldLabelClass}>单条消息累计耗时上限 (毫秒)</label><input type="number" inputMode="numeric" min="0" step="100" value={settings.max_duration_ms_per_message ?? 0} onChange={handleBudgetChange('max_duration_ms_per_message')} className={inputClass} aria-label="单条消息累计耗时上限" /><p className={hintClass}>同一买家消息含重试在内的累计时长</p></div>
            </div>
          </div>

          <div><label className={fieldLabelClass}>{settings.ai_mode === 'full_service' ? '店铺客服规则（可选）' : '自定义提示词（可选）'}</label><textarea value={settings.custom_prompts} onChange={handlePromptChange} placeholder={settings.ai_mode === 'full_service' ? '例如：现货商品 24 小时内发货；不确定的问题请引导买家联系人工客服。' : '例如：回复时保持礼貌专业，使用简洁的语言。'} className={`${inputClass} h-40 resize-none`} /></div>
          <div className="bg-blue-50 border border-blue-200 rounded-xl p-4">
            <h4 className="font-bold text-blue-900 mb-2 flex items-center gap-2"><Settings className="w-4 h-4" />AI如何工作</h4>
            <ul className="text-xs text-blue-800 space-y-1"><li>{activeSalesStrategy === 'smart_sales' ? '• 普通关键词让位给 AI，静默与 API 规则仍优先' : '• 关键词回复仍然优先于 AI'}</li><li>• 全场景模式会结合商品信息和店铺规则回答</li><li>• 砍价消息始终受折扣和轮次限制</li><li>• 只有开启自动改价后，已发送给买家的有效报价才会用于真实订单改价</li></ul>
          </div>
        </div>

        <div className="modal-footer"><div className="flex gap-3 w-full">
          <button onClick={onClose} className="flex-1 px-6 py-3 rounded-xl font-bold bg-gray-100 text-gray-700 hover:bg-gray-200 transition-colors" disabled={saving}>取消</button>
          <button onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => void onSave()} className="flex-1 ios-btn-primary px-6 py-3 rounded-xl font-bold flex items-center justify-center gap-2" disabled={saving}>{saving ? <Loader2 className="w-4 h-4 animate-spin" /> : <Save className="w-4 h-4" />}{saving ? '保存中...' : '保存'}</button>
        </div></div>
      </div>
    </div>,
    document.body,
  );
};
