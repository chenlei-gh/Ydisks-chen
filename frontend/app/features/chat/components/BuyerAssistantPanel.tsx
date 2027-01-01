import type React from 'react';

import type { BuyerAssistantSettings } from '../models';
import { useBuyerAssistant } from '../useBuyerAssistant';

/** BuyerAssistantPanelProps 指定采购助手所属的账号与买家会话。 */
export interface BuyerAssistantPanelProps {
  /** accountId 是当前登录用户拥有的闲鱼账号标识。 */
  accountId: string;
  /** chatId 是当前买家角色会话标识。 */
  chatId: string;
}

// buyerAssistantStatusLabels 将后端生命周期状态转换为紧凑的中文状态文案。
const buyerAssistantStatusLabels: Record<BuyerAssistantSettings['status'], string> = {
  active: '自动跟进中',
  paused: '已暂停',
  completed: '已完成',
  stopped: '已终止',
};

// buyerAssistantPauseReasonLabels 覆盖全部已知暂停与收口原因；空串使用占位符且默认不单独渲染。
const buyerAssistantPauseReasonLabels: Record<string, string> = {
  '': '—',
  manual_takeover: '人工接管',
  user_pause: '用户暂停',
  needs_human: '需要人工处理',
  expired: '有效期已过期',
  peer_missing: '缺少卖家身份',
  safety_blocked: '安全策略拦截',
  offer_over_budget: '出价超出心理预算',
  offer_disabled: '未允许主动出价',
  budget_leak_blocked: '回复包含预算敏感信息已拦截',
  contact_info_blocked: '回复包含联系方式已拦截',
  order_promise_blocked: '回复包含下单承诺已拦截',
  send_uncertain: '发送结果不确定需人工核对',
  risk_blocked: '触发平台风控',
  send_failed: '消息发送失败',
  ai_budget: '模型调用额度已达上限',
  ai_config_missing: '未配置模型服务',
  ai_error: '模型调用异常',
  ai_stop: 'AI 决定结束跟进',
  ai_completed: 'AI 判断目标已达成',
  max_rounds_reached: '已达到最大轮次',
};

// buyerAssistantInputClassName 复用轻量原生输入样式，避免为低频面板引入新的组件依赖。
const buyerAssistantInputClassName = 'mt-1 w-full rounded-lg border border-slate-200 bg-white px-2.5 py-1.5 text-xs text-slate-800 outline-none focus:border-sky-400 focus:ring-2 focus:ring-sky-100 disabled:bg-slate-50';
// buyerAssistantButtonClassName 统一次级动作按钮的紧凑尺寸和禁用反馈。
const buyerAssistantButtonClassName = 'rounded-lg border border-slate-200 bg-white px-3 py-1.5 text-xs font-bold text-slate-600 hover:border-sky-200 hover:text-sky-700 disabled:cursor-not-allowed disabled:opacity-40';

/** 把暂停原因代码转换为中文；未知非空代码保留原代码以便排查新版本后端原因。 */
const buyerAssistantPauseReasonLabel = (
  /** reason 是服务端返回的暂停或收口原因代码。 */
  reason: string,
): string => buyerAssistantPauseReasonLabels[reason] ?? `已暂停（${reason}）`;

/** 将卖家报价的分值换算为元文本，仅用于公开展示报价，不用于心理预算。 */
const buyerAssistantQuotedYuan = (
  /** cents 是最近识别到的卖家报价分值。 */
  cents: number,
): string => (cents / 100).toFixed(2).replace(/\.?0+$/, '');

/** 买家侧 AI 采购助手面板：编辑保密预算与跟进规则，展示服务端进度，并提供保存、暂停、恢复和人工接管动作。 */
export const BuyerAssistantPanel: React.FC<BuyerAssistantPanelProps> = ({ accountId, chatId }) => {
  // 这些绑定分别提供服务端快照、可编辑草稿、异步状态、派生配置状态以及草稿更新、动作提交和刷新入口。
  const {
    settings,
    draft,
    loading,
    saving,
    error,
    configured,
    updateDraft,
    submit,
  } = useBuyerAssistant(accountId, chatId, true);

  return (
    <details className="max-h-96 shrink-0 overflow-y-auto border-b border-slate-200 bg-white text-xs text-slate-600">
      <summary className="flex cursor-pointer list-none items-center justify-between px-5 py-2.5 font-bold text-slate-700">
        <span>AI 采购助手</span>
        <span className="text-[11px] font-medium text-slate-400">
          {configured && settings ? buyerAssistantStatusLabels[settings.status] : '买家侧自动跟进'}
        </span>
      </summary>
      <div className="space-y-3 px-5 pb-4">
        {loading && <p role="status" className="text-slate-400">正在读取采购助手配置…</p>}
        {error && <p role="alert" className="rounded-lg bg-red-50 px-3 py-2 text-red-700">{error}</p>}
        {!loading && !configured && <p className="text-slate-400">尚未开启采购助手</p>}

        {configured && settings && <section aria-label="采购助手当前进度" className="space-y-1 rounded-lg bg-slate-50 px-3 py-2">
          <p>当前状态：{buyerAssistantStatusLabels[settings.status]}</p>
          <p>已用轮次：{settings.usedRounds} / {settings.maxRounds}</p>
          {settings.quotedPriceCents > 0 && <p>已确认报价：{buyerAssistantQuotedYuan(settings.quotedPriceCents)} 元</p>}
          {settings.pauseReason && <p>暂停原因：{buyerAssistantPauseReasonLabel(settings.pauseReason)}</p>}
          {settings.confirmedFacts.length > 0 && <div>
            <p className="font-bold text-slate-700">已确认事实</p>
            <ul className="list-disc pl-4">
              {settings.confirmedFacts.map(/* fact 是当前展示的一条已确认商品事实。 */ fact => <li key={fact}>{fact}</li>)}
            </ul>
          </div>}
          {settings.summary && <p><span className="font-bold text-slate-700">跟进摘要：</span>{settings.summary}</p>}
        </section>}

        <div className="grid grid-cols-2 gap-3">
          <label className="col-span-2 font-medium text-slate-600">
            跟进目标
            <textarea aria-label="跟进目标" rows={2} value={draft.goalPrompt} disabled={loading || saving}
              onChange={/* event 携带用户编辑后的跟进目标。 */ event => updateDraft({ goalPrompt: event.target.value })}
              className={buyerAssistantInputClassName} placeholder="例如：确认成色与配件，并在合适时争取优惠" />
          </label>
          <label className="col-span-2 font-medium text-slate-600">
            重点关注
            <input aria-label="重点关注" value={draft.focusPoints} disabled={loading || saving}
              onChange={/* event 携带用户编辑后的重点关注事项。 */ event => updateDraft({ focusPoints: event.target.value })}
              className={buyerAssistantInputClassName} placeholder="例如：序列号、维修记录、配件是否齐全" />
          </label>
          <div className="col-span-2">
            <label htmlFor="buyer-assistant-budget" className="font-medium text-slate-600">心理预算上限（元，选填）</label>
            <input id="buyer-assistant-budget" type="number" min="0" step="0.01" inputMode="decimal" value={draft.budgetYuan} disabled={loading || saving}
              onChange={/* event 只把用户自己输入的元单位文本写入本地草稿。 */ event => updateDraft({ budgetYuan: event.target.value })}
              className={buyerAssistantInputClassName} placeholder="留空表示不限预算" />
            <p className="mt-1 text-[11px] text-amber-700">仅本地安全阀使用，绝不告知 AI 或卖家</p>
          </div>
          <label className="flex items-center gap-2 font-medium text-slate-600">
            <input type="checkbox" checked={draft.allowInquiry} disabled={loading || saving}
              onChange={/* event 携带是否允许询问细节的最新勾选状态。 */ event => updateDraft({ allowInquiry: event.target.checked })} />
            允许询问细节
          </label>
          <label className="flex items-center gap-2 font-medium text-slate-600">
            <input type="checkbox" checked={draft.allowOffer} disabled={loading || saving}
              onChange={/* event 携带是否允许预算内出价的最新勾选状态。 */ event => updateDraft({ allowOffer: event.target.checked })} />
            允许预算内出价
          </label>
          <label className="font-medium text-slate-600">
            最大轮次
            <input aria-label="最大轮次" type="number" min="1" max="50" value={draft.maxRounds} disabled={loading || saving}
              onChange={/* event 携带最大自动跟进轮次的最新输入。 */ event => updateDraft({ maxRounds: Number(event.target.value) })}
              className={buyerAssistantInputClassName} />
          </label>
          <label className="font-medium text-slate-600">
            最小间隔秒数
            <input aria-label="最小间隔秒数" type="number" min="0" max="300" value={draft.minIntervalSeconds} disabled={loading || saving}
              onChange={/* event 携带最小回复间隔秒数的最新输入。 */ event => updateDraft({ minIntervalSeconds: Number(event.target.value) })}
              className={buyerAssistantInputClassName} />
          </label>
          <label className="font-medium text-slate-600">
            有效期小时
            <input aria-label="有效期小时" type="number" min="1" max="720" value={draft.ttlHours} disabled={loading || saving}
              onChange={/* event 携带本次保存有效期的最新小时输入。 */ event => updateDraft({ ttlHours: Number(event.target.value) })}
              className={buyerAssistantInputClassName} />
          </label>
          <label className="flex items-center gap-2 self-end pb-2 font-medium text-slate-600">
            <input type="checkbox" checked={draft.resetProgress} disabled={loading || saving}
              onChange={/* event 携带是否在本次保存时重置进度的最新勾选状态。 */ event => updateDraft({ resetProgress: event.target.checked })} />
            重置跟进进度（仅保存时生效）
          </label>
        </div>

        <div className="flex flex-wrap justify-end gap-2 border-t border-slate-100 pt-3">
          <button type="button" disabled={loading || saving || settings?.status !== 'active'} onClick={/* 当前回调请求暂停自动跟进。 */ () => { void submit('pause'); }} className={buyerAssistantButtonClassName}>暂停</button>
          <button type="button" disabled={loading || saving || !configured || settings?.status !== 'paused'} onClick={/* 当前回调请求恢复已暂停的自动跟进。 */ () => { void submit('resume'); }} className={buyerAssistantButtonClassName}>恢复</button>
          <button type="button" disabled={loading || saving || !configured} onClick={/* 当前回调请求人工接管并停止自动动作。 */ () => { void submit('handoff'); }} className={buyerAssistantButtonClassName}>人工接管</button>
          <button type="button" disabled={loading || saving} onClick={/* 当前回调保存完整配置并开启自动跟进。 */ () => { void submit('save'); }} className="rounded-lg bg-sky-500 px-3 py-1.5 text-xs font-bold text-white hover:bg-sky-600 disabled:cursor-not-allowed disabled:opacity-40">
            {saving ? '正在提交…' : '保存并开启'}
          </button>
        </div>
      </div>
    </details>
  );
};
