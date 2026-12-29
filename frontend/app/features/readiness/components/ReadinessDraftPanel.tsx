import React from 'react';
import { Sparkles } from 'lucide-react';
import type { ReadinessAccountsHookResult, ReadinessDraftsHookResult } from '../hooks';
import { readinessAccountLabel, selectableReadinessAccounts } from '../view';

/** ReadinessDraftPanelProps 描述草拟面板接收的账号来源、主营品类预填建议与草拟状态动作。 */
interface ReadinessDraftPanelProps {
  /** accounts 是账号摘要读取的状态与动作；面板只展示可选账号与读取失败提示，不自行重新读取。 */
  accounts: ReadinessAccountsHookResult;
  /** categorySuggestions 是快照聚合出的主营品类预填建议；它只能预填输入框，不能替代使用者输入。 */
  categorySuggestions: string[];
  /** drafts 是草拟、逐条勾选与既有端点写入的全部状态与动作；面板不自行发起任何请求。 */
  drafts: ReadinessDraftsHookResult;
}

// ReadinessDraftPanel 渲染 AI 草拟与逐条写入面板。
// 草拟只返回建议、不写入任何配置；写入必须由使用者逐条勾选后点击按钮触发。
// 关键词只能追加，默认回复与店铺规则是整行覆盖且当前内容非空时必须显式确认，notices 必须全部展示。
const ReadinessDraftPanel: React.FC<ReadinessDraftPanelProps> = ({ accounts, categorySuggestions, drafts }) => {
  // selectableAccounts 是已启用且持有有效凭证的账号摘要；其余账号发起草拟必然失败，因此不进入下拉。
  const selectableAccounts = selectableReadinessAccounts(accounts.accounts);
  // draft 是最近一次成功草拟的结果；尚未草拟时为 null，此时不渲染任何建议与写入入口。
  const draft = drafts.draft;
  // selection 是使用者当前勾选的待写入条目；草拟结果到达后没有任何条目被默认勾选。
  const selection = drafts.selection;
  // confirmation 是两项覆盖写入的显式确认状态；确认框不会默认勾选，也不会被折叠隐藏。
  const confirmation = drafts.confirmation;

  return (
    <section className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm" aria-labelledby="readiness-draft-heading">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 id="readiness-draft-heading" className="text-lg font-extrabold text-slate-900">AI 草拟店铺话术</h2>
        <span className="text-xs font-medium text-slate-500">草拟只返回建议，不会写入任何配置</span>
      </div>

      <div className="mt-4 grid gap-4 md:grid-cols-3">
        <div className="space-y-2">
          <label htmlFor="readiness-draft-account" className="block text-sm font-bold text-gray-800">草拟账号</label>
          <select id="readiness-draft-account" value={drafts.accountId} onChange={/* accountChange 记录账号选择并丢弃该账号下已失效的草拟结果、勾选与写入结果。 */ event => drafts.changeAccountId(event.target.value)} className="ios-input w-full rounded-xl px-4 py-3">
            <option value="">{accounts.loadingAccounts ? '正在读取账号…' : '请选择账号'}</option>
            {selectableAccounts.map(/* account 是可选账号列表中的单个账号摘要。 */ account => <option key={account.id} value={account.id}>{readinessAccountLabel(account)}</option>)}
          </select>
        </div>
        <div className="space-y-2 md:col-span-2">
          <label htmlFor="readiness-draft-category" className="block text-sm font-bold text-gray-800">主营品类</label>
          <input id="readiness-draft-category" value={drafts.category} onChange={/* categoryChange 记录主营品类输入，输入本身不发起任何请求。 */ event => drafts.changeCategory(event.target.value)} placeholder="例如：数码配件" className="ios-input w-full rounded-xl px-4 py-3" />
        </div>
      </div>

      {categorySuggestions.length > 0 && (
        <div className="mt-3">
          <p className="text-xs text-slate-500">本地聚合出的品类建议（只是预填，点击填入输入框后仍可修改，草拟不会自动提交）：</p>
          <div className="mt-2 flex flex-wrap gap-2">
            {categorySuggestions.map(/* suggestion 是本地聚合出的单个品类预填建议。 */ suggestion => (
              <button key={suggestion} type="button" onClick={/* pickSuggestion 把该建议填入主营品类输入框；它只是预填，不会触发草拟。 */ () => drafts.changeCategory(suggestion)} className="rounded-full border border-slate-200 bg-slate-50 px-3 py-1 text-xs font-bold text-slate-700 hover:bg-slate-100">{suggestion}</button>
            ))}
          </div>
        </div>
      )}

      {accounts.accountsError && <p className="mt-3 text-xs text-amber-700">{accounts.accountsError}</p>}
      {!accounts.loadingAccounts && selectableAccounts.length === 0 && <p className="mt-3 text-xs text-amber-700">没有可用于草拟的账号：账号需要已启用并持有可用凭证。</p>}

      <div className="mt-5 flex items-center justify-between gap-3">
        <p className="text-xs text-slate-500">草拟会真实调用一次 AI 并消耗 token，因此只在你点击时发起。</p>
        <button type="button" disabled={drafts.drafting} onClick={/* createDraftAction 使用者显式发起一次草拟。 */ () => void drafts.createDraft()} className="inline-flex items-center gap-2 rounded-xl bg-slate-950 px-5 py-2.5 text-sm font-bold text-white transition-colors hover:bg-slate-800 disabled:opacity-50"><Sparkles className="h-4 w-4" />{drafts.drafting ? '正在草拟…' : '生成草拟建议'}</button>
      </div>

      {drafts.draftError && <div role="alert" className="mt-4 rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{drafts.draftError}</div>}

      {!draft && !drafts.drafting && <p className="mt-4 text-xs text-slate-500">选择账号并填写主营品类后点击「生成草拟建议」。</p>}

      {draft && (
        <div className="mt-6 space-y-5">
          <div className="rounded-2xl border border-amber-100 bg-amber-50 p-4">
            <p className="text-xs font-bold text-amber-800">本次草拟使用的主营品类：{draft.category}</p>
            <ul className="mt-2 list-disc space-y-1 pl-5 text-xs text-amber-800">
              {draft.notices.map(/* notice 是必须完整展示的一条中文声明。 */ notice => <li key={notice}>{notice}</li>)}
            </ul>
          </div>

          <div>
            <h3 className="text-sm font-extrabold text-slate-900">关键词回复建议（只能追加）</h3>
            <p className="mt-1 text-xs text-slate-500">追加不会影响已有规则；关键词表没有唯一约束，重复追加会产生重复规则。</p>
            {draft.keywords.length === 0 ? (
              <p className="mt-2 text-xs text-slate-500">本次没有可用的关键词建议。</p>
            ) : (
              <ul className="mt-3 space-y-3">
                {draft.keywords.map(/* suggestion 是本次草拟的第 index 条关键词建议。 */ (suggestion, index) => (
                  <li key={`readiness-keyword-${index}`} className="rounded-2xl border border-slate-100 bg-slate-50 p-4">
                    <div className="flex items-start gap-2">
                      <input id={`readiness-keyword-${index}`} type="checkbox" className="mt-1 h-4 w-4 rounded border-slate-300" checked={selection.keywordIndexes.includes(index)} disabled={drafts.writing} onChange={/* toggleKeywordAction 使用者切换该条关键词建议的勾选状态。 */ () => drafts.toggleKeyword(index)} />
                      <label htmlFor={`readiness-keyword-${index}`} className="text-sm font-bold text-slate-900">关键词：{suggestion.keyword}</label>
                    </div>
                    <p className="mt-2 whitespace-pre-wrap text-xs text-slate-600">{suggestion.reply}</p>
                  </li>
                ))}
              </ul>
            )}
          </div>

          <div className="rounded-2xl border border-slate-100 bg-slate-50 p-4">
            <div className="flex items-start gap-2">
              <input id="readiness-default-reply" type="checkbox" className="mt-1 h-4 w-4 rounded border-slate-300" checked={selection.defaultReply} disabled={drafts.writing} onChange={/* toggleDefaultReplyAction 使用者切换草拟默认回复的勾选状态。 */ () => drafts.toggleDefaultReply()} />
              <label htmlFor="readiness-default-reply" className="text-sm font-bold text-slate-900">默认回复（整行覆盖）</label>
            </div>
            <p className="mt-2 whitespace-pre-wrap text-xs text-slate-600">{draft.defaultReply || '本次没有草拟出默认回复内容。'}</p>
            <div className="mt-3 rounded-xl border border-slate-200 bg-white p-3">
              <p className="text-xs font-bold text-slate-500">当前已配置的默认回复</p>
              <p className="mt-1 whitespace-pre-wrap text-xs text-slate-700">{draft.existingDefaultReply || '当前未配置默认回复。'}</p>
            </div>
            {draft.existingDefaultReply && (
              <div className="mt-3 flex items-start gap-2">
                <input id="readiness-default-reply-confirm" type="checkbox" className="mt-1 h-4 w-4 rounded border-slate-300" checked={confirmation.defaultReply} disabled={drafts.writing} onChange={/* defaultReplyConfirmAction 使用者显式确认整行覆盖当前默认回复。 */ event => drafts.setDefaultReplyConfirmation(event.target.checked)} />
                <label htmlFor="readiness-default-reply-confirm" className="text-xs font-bold text-amber-700">我已确认整行覆盖当前默认回复</label>
              </div>
            )}
          </div>

          <div>
            <h3 className="text-sm font-extrabold text-slate-900">发货模板建议（用户级归属）</h3>
            <p className="mt-1 text-xs text-slate-500">发货模板会写入当前登录用户名下，而不是只属于本次草拟所选的账号。</p>
            {draft.deliveryTemplates.length === 0 ? (
              <p className="mt-2 text-xs text-slate-500">本次没有可用的发货模板建议。</p>
            ) : (
              <ul className="mt-3 space-y-3">
                {draft.deliveryTemplates.map(/* template 是本次草拟的第 index 套发货模板建议。 */ (template, index) => (
                  <li key={`readiness-template-${index}`} className="rounded-2xl border border-slate-100 bg-slate-50 p-4">
                    <div className="flex items-start gap-2">
                      <input id={`readiness-template-${index}`} type="checkbox" className="mt-1 h-4 w-4 rounded border-slate-300" checked={selection.deliveryTemplateIndexes.includes(index)} disabled={drafts.writing} onChange={/* toggleTemplateAction 使用者切换该套发货模板建议的勾选状态。 */ () => drafts.toggleDeliveryTemplate(index)} />
                      <label htmlFor={`readiness-template-${index}`} className="text-sm font-bold text-slate-900">发货模板：{template.name}</label>
                    </div>
                    <ol className="mt-2 list-decimal space-y-1 pl-5 text-xs text-slate-600">
                      {template.messages.map(/* message 是该模板按发送顺序排列的第 messageIndex 条消息正文。 */ (message, messageIndex) => (
                        <li key={`readiness-template-${index}-message-${messageIndex}`} className="whitespace-pre-wrap">{message}</li>
                      ))}
                    </ol>
                  </li>
                ))}
              </ul>
            )}
          </div>

          <div className="rounded-2xl border border-slate-100 bg-slate-50 p-4">
            <div className="flex items-start gap-2">
              <input id="readiness-shop-rules" type="checkbox" className="mt-1 h-4 w-4 rounded border-slate-300" checked={selection.shopRules} disabled={drafts.writing} onChange={/* toggleShopRulesAction 使用者切换草拟店铺规则的勾选状态。 */ () => drafts.toggleShopRules()} />
              <label htmlFor="readiness-shop-rules" className="text-sm font-bold text-slate-900">店铺规则（整行覆盖）</label>
            </div>
            <p className="mt-2 whitespace-pre-wrap text-xs text-slate-600">{draft.shopRules || '本次没有草拟出店铺规则内容。'}</p>
            <div className="mt-3 rounded-xl border border-slate-200 bg-white p-3">
              <p className="text-xs font-bold text-slate-500">当前已配置的店铺规则</p>
              <p className="mt-1 whitespace-pre-wrap text-xs text-slate-700">{draft.existingShopRules || '当前未配置店铺规则。'}</p>
            </div>
            {draft.existingShopRules && (
              <div className="mt-3 flex items-start gap-2">
                <input id="readiness-shop-rules-confirm" type="checkbox" className="mt-1 h-4 w-4 rounded border-slate-300" checked={confirmation.shopRules} disabled={drafts.writing} onChange={/* shopRulesConfirmAction 使用者显式确认整行覆盖当前店铺规则。 */ event => drafts.setShopRulesConfirmation(event.target.checked)} />
                <label htmlFor="readiness-shop-rules-confirm" className="text-xs font-bold text-amber-700">我已确认整行覆盖当前店铺规则</label>
              </div>
            )}
          </div>

          <div className="flex flex-wrap items-center justify-between gap-3">
            <p className="text-xs text-slate-500">写入会真实修改配置，因此只在你勾选并点击后执行；每条结果单独展示。</p>
            <button type="button" disabled={drafts.writing} onClick={/* applySelectionAction 使用者显式按当前勾选逐条调用既有写入端点。 */ () => void drafts.applySelection()} className="inline-flex items-center gap-2 rounded-xl bg-slate-950 px-5 py-2.5 text-sm font-bold text-white transition-colors hover:bg-slate-800 disabled:opacity-50">{drafts.writing ? '正在写入…' : '写入已勾选建议'}</button>
          </div>

          {drafts.outcomes.length > 0 && (
            <div className="rounded-2xl border border-slate-200 bg-slate-50 p-4">
              <div className="flex items-center justify-between gap-3">
                <p className="text-xs font-bold text-slate-700">本次写入结果</p>
                <button type="button" onClick={/* clearOutcomesAction 使用者清空上一次写入的逐条结果。 */ () => drafts.clearOutcomes()} className="text-xs font-bold text-slate-500 hover:text-slate-700">清除结果</button>
              </div>
              <ul className="mt-2 space-y-2">
                {drafts.outcomes.map(/* outcome 是本次写入中单条建议的最终结果。 */ outcome => (
                  <li key={`${outcome.kind}-${outcome.index}`} className={`rounded-xl border px-3 py-2 text-xs ${outcome.succeeded ? 'border-emerald-100 bg-emerald-50 text-emerald-700' : 'border-red-100 bg-red-50 text-red-700'}`}>
                    {outcome.label}：{outcome.message}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      )}
    </section>
  );
};

export default ReadinessDraftPanel;
