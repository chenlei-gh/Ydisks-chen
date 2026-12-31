import { useDailyBrief } from '../dailyBriefHooks';

/**
 * DailyBriefPanel 提供每日简报设置、手动预览、手动发送与运行历史展示。
 * 组件只组合 Hook 状态，不在挂载时触发预览或发送，也不提供任何改价或清理操作。
 */
export function DailyBriefPanel() {
  // enabled 与 timeInput 是设置表单；useAI 是预览选项；runs、previewResult、lastSent 是服务端结果；其余字段控制加载、错误与手动操作。
  const {
    enabled, setEnabled, timeInput, setTimeInput, useAI, setUseAI,
    runs, previewResult, lastSent, loading, saving, previewing, sending, error,
    saveSettings, preview, send,
  } = useDailyBrief();

  return (
    <section aria-labelledby="daily-brief-panel-title" className="space-y-5 rounded-3xl border border-slate-200 bg-white p-5 shadow-sm">
      <div>
        <h2 id="daily-brief-panel-title" className="text-base font-black text-slate-900">每日经营简报</h2>
        <p className="mt-1 text-xs text-slate-500">查看本地经营快照，按需生成预览或提交通知队列。</p>
      </div>

      <div className="space-y-3 rounded-2xl border border-slate-200 p-4">
        <h3 className="text-sm font-black text-slate-900">简报设置</h3>
        <div className="flex flex-wrap items-end gap-3">
          <label htmlFor="daily-brief-enabled" className="flex cursor-pointer items-center gap-2 text-sm font-bold text-slate-700">
            <input
              id="daily-brief-enabled"
              type="checkbox"
              checked={enabled}
              disabled={loading || saving}
              onChange={/* event 读取启用每日简报复选框的最新选中状态，只更新本地表单。 */ event => setEnabled(event.target.checked)}
              className="h-4 w-4 accent-sky-600"
            />
            <span>启用每日简报</span>
          </label>
          <label htmlFor="daily-brief-time" className="flex flex-col gap-1 text-xs font-bold text-slate-600">
            推送时间（东八区）
            <input
              id="daily-brief-time"
              type="time"
              value={timeInput}
              disabled={loading || saving}
              onChange={/* event 把用户选择的 HH:MM 推送时间写入受控表单。 */ event => setTimeInput(event.target.value)}
              className="rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm font-normal text-slate-800"
            />
          </label>
          <button
            type="button"
            disabled={loading || saving}
            onClick={/* 用户点击后保存当前开关与时间，请求期间由 saving 防止重复提交。 */ () => void saveSettings()}
            className="rounded-xl bg-slate-950 px-4 py-2 text-xs font-bold text-white transition-colors hover:bg-slate-800 disabled:cursor-not-allowed disabled:opacity-50"
          >
            {saving ? '保存中…' : '保存设置'}
          </button>
        </div>
      </div>

      <div className="space-y-3 rounded-2xl border border-slate-200 p-4">
        <div className="flex flex-wrap items-center gap-3">
          <label htmlFor="daily-brief-use-ai" className="flex cursor-pointer items-center gap-2 text-sm font-bold text-slate-700">
            <input
              id="daily-brief-use-ai"
              type="checkbox"
              checked={useAI}
              disabled={previewing}
              onChange={/* event 更新下一次手动预览是否使用 AI 点评的本地选项。 */ event => setUseAI(event.target.checked)}
              className="h-4 w-4 accent-sky-600"
            />
            <span>预览时使用 AI 点评</span>
          </label>
          <button
            type="button"
            disabled={previewing}
            onClick={/* 用户点击后按当前 AI 选项生成一次不落库、不发通知的预览。 */ () => void preview()}
            className="rounded-xl bg-sky-600 px-3 py-1.5 text-xs font-bold text-white hover:bg-sky-700 disabled:opacity-50"
          >
            {previewing ? '预览生成中…' : '预览简报'}
          </button>
          <button
            type="button"
            disabled={sending}
            onClick={/* 用户点击后手动生成并提交一次简报通知，不触发其他自动化动作。 */ () => void send()}
            className="rounded-xl bg-slate-950 px-4 py-2 text-xs font-bold text-white transition-colors hover:bg-slate-800 disabled:cursor-not-allowed disabled:opacity-50"
          >
            {sending ? '发送中…' : '立即发送'}
          </button>
        </div>
        {loading && <p className="text-xs text-slate-500">正在读取简报设置与运行记录…</p>}
        {error !== null && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{error}</div>}
      </div>

      <div className="space-y-2 rounded-2xl border border-sky-100 bg-sky-50 p-4 text-xs leading-6 text-slate-700">
        <p>压货、对账与自动化待办均为生成时本地快照；意向计数为窗口内有非空意向标记的去重会话计数，仅供参考，非触底高意向买家清单。</p>
        <p>AI 预算请求前拒绝与软拦截未单独落库，失败数为模型调用失败而非预算拦截；转卖 AI 预算熔断按用户设置生效（默认四项上限为 0 不受限）。</p>
        <p>通知状态表示已提交通知队列受理的渠道数，不代表外部渠道实际送达。</p>
      </div>

      {previewResult !== null && (
        <article aria-label="简报预览" className="space-y-3 rounded-2xl border border-slate-200 p-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <h3 className="text-sm font-black text-slate-900">{previewResult.run.title}</h3>
            <span className="rounded-full bg-slate-100 px-2.5 py-1 text-xs font-bold text-slate-700">{previewResult.run.textSource === 'ai' ? 'AI 点评' : '规则正文'}</span>
          </div>
          <pre className="whitespace-pre-wrap rounded-xl bg-slate-50 p-3 text-xs leading-6 text-slate-700">{previewResult.run.body}</pre>
          {previewResult.run.aiNote !== '' && <p className="text-xs text-slate-500">{previewResult.run.aiNote}</p>}
          {previewResult.metrics.aiBudgetNote !== '' && <p className="text-xs text-slate-500">{previewResult.metrics.aiBudgetNote}</p>}
        </article>
      )}

      {lastSent !== null && (
        <article aria-label="最近发送结果" className="space-y-3 rounded-2xl border border-emerald-100 bg-emerald-50 p-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <h3 className="text-sm font-black text-slate-900">最近发送：{lastSent.run.title}</h3>
            <span className="text-xs font-bold text-emerald-700">{lastSent.run.textSource === 'ai' ? 'AI 点评' : '规则正文'} · 队列受理 {lastSent.run.channelCount} 个渠道</span>
          </div>
          <pre className="whitespace-pre-wrap rounded-xl bg-white p-3 text-xs leading-6 text-slate-700">{lastSent.run.body}</pre>
          {lastSent.run.aiNote !== '' && <p className="text-xs text-slate-500">{lastSent.run.aiNote}</p>}
          {lastSent.metrics.aiBudgetNote !== '' && <p className="text-xs text-slate-500">{lastSent.metrics.aiBudgetNote}</p>}
        </article>
      )}

      <div className="space-y-3">
        <h3 className="text-sm font-black text-slate-900">简报运行记录</h3>
        {runs.length === 0 ? (
          <p className="rounded-2xl border border-dashed border-slate-300 p-4 text-xs text-slate-500">暂无简报运行记录</p>
        ) : (
          <ul className="space-y-2">
            {runs.map(/* run 是一条已持久化的简报运行记录，只展示生成状态与通知队列受理数量。 */ run => (
              <li key={run.id || run.runKey} className="space-y-1 rounded-2xl border border-slate-200 p-4 text-xs text-slate-600">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <strong className="text-sm text-slate-900">{run.runDate} · {run.title}</strong>
                  <span>{run.status}</span>
                </div>
                <p>触发来源：{run.triggerSource} · 正文来源：{run.textSource} · 队列受理渠道：{run.channelCount} 个</p>
                {run.errorKind !== '' && <p className="text-red-700">失败分类：{run.errorKind}</p>}
              </li>
            ))}
          </ul>
        )}
      </div>
    </section>
  );
}
