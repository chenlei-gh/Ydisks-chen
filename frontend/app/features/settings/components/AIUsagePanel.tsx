import { BarChart3 } from 'lucide-react';
import React from 'react';
import type { AIUsageCost } from '../models';
import { useAIUsage } from '../useAIUsage';

/** 把微元金额格式化为元，保留 4 位小数；单价未配置时显示为 0。 */
const formatMicros = (cost: AIUsageCost): string => (cost.total_micros / 1_000_000).toFixed(4);

/** 把毫秒格式化为秒，保留 2 位小数。 */
const formatSeconds = (durationMS: number): string => (durationMS / 1000).toFixed(2);

/** AIUsagePanel 展示当前用户账号的 AI 调用用量、Token 消耗和估算费用，支持按日期范围查询。 */
export const AIUsagePanel = () => {
  // usage 提供用量报告、加载态、错误和重新查询回调。
  const usage = useAIUsage();
  // startDate 是用户输入的查询起始日期；空字符串表示使用服务端默认窗口。
  const [startDate, setStartDate] = React.useState('');
  // endDate 是用户输入的查询结束日期；空字符串表示使用服务端默认窗口。
  const [endDate, setEndDate] = React.useState('');

  // handleSubmit 以当前输入的日期范围发起查询；两端都为空时交给服务端取默认窗口。
  const handleSubmit = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    usage.reload(startDate.trim(), endDate.trim());
  };

  // handleReset 清空日期输入并恢复默认窗口查询。
  const handleReset = () => {
    setStartDate('');
    setEndDate('');
    usage.reload('', '');
  };

  return (
    <section className="space-y-4">
      <h3 className="text-lg font-extrabold text-gray-800 flex items-center gap-2">
        <div className="p-1.5 rounded-lg bg-emerald-500 text-white">
          <BarChart3 className="w-4 h-4" />
        </div>
        AI 用量与费用
      </h3>
      <div className="ios-card rounded-xl p-6 bg-white space-y-5">
        <form onSubmit={handleSubmit} className="flex flex-wrap items-end gap-3">
          <div className="space-y-1">
            <label htmlFor="ai-usage-start" className="block text-xs font-bold text-gray-700">起始日期</label>
            <input id="ai-usage-start" type="date" value={startDate} onChange={/* 当前回调更新查询起始日期。 */ event => setStartDate(event.target.value)} className="ios-input px-3 py-2 rounded-lg text-sm" />
          </div>
          <div className="space-y-1">
            <label htmlFor="ai-usage-end" className="block text-xs font-bold text-gray-700">结束日期</label>
            <input id="ai-usage-end" type="date" value={endDate} onChange={/* 当前回调更新查询结束日期。 */ event => setEndDate(event.target.value)} className="ios-input px-3 py-2 rounded-lg text-sm" />
          </div>
          <button type="submit" disabled={usage.loading} className="px-4 py-2 rounded-xl bg-brand text-white text-sm font-bold disabled:opacity-50">{usage.loading ? '查询中…' : '查询'}</button>
          <button type="button" onClick={handleReset} disabled={usage.loading} className="px-4 py-2 rounded-xl bg-gray-100 text-gray-700 text-sm font-bold disabled:opacity-50">最近 7 天</button>
        </form>
        <p className="text-xs text-gray-500">单次查询跨度不超过 366 天。费用按每百万 Token 单价（系统设置项 <code>ai_prompt_price_micros_per_million</code> / <code>ai_completion_price_micros_per_million</code>，单位微元）估算；单价当前仅可通过管理 API 配置，未配置时显示为 0。</p>
        {usage.error && <div role="alert" className="p-3 rounded-xl bg-red-50 text-sm text-red-700">{usage.error}</div>}
        {usage.report && !usage.loading && (
          <div className="space-y-4">
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
              <div className="p-3 rounded-xl bg-gray-50"><div className="text-xs text-gray-500">调用次数</div><div className="text-lg font-extrabold text-gray-900">{usage.report.totals.calls}</div></div>
              <div className="p-3 rounded-xl bg-gray-50"><div className="text-xs text-gray-500">失败次数</div><div className="text-lg font-extrabold text-gray-900">{usage.report.totals.failed_calls}</div></div>
              <div className="p-3 rounded-xl bg-gray-50"><div className="text-xs text-gray-500">Token 合计</div><div className="text-lg font-extrabold text-gray-900">{usage.report.totals.total_tokens}</div></div>
              <div className="p-3 rounded-xl bg-gray-50"><div className="text-xs text-gray-500">估算费用 (元)</div><div className="text-lg font-extrabold text-gray-900">{formatMicros(usage.report.total_cost)}</div></div>
            </div>
            <p className="text-xs text-gray-500">统计范围 {usage.report.start_date} 至 {usage.report.end_date}，累计模型耗时 {formatSeconds(usage.report.totals.duration_ms)} 秒。</p>
            {usage.report.items.length === 0 ? (
              <p className="text-sm text-gray-500">该时间范围内没有 AI 调用记录。</p>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-sm">
                  <thead><tr className="text-left text-xs text-gray-500"><th className="py-2 pr-4">日期</th><th className="py-2 pr-4">模型</th><th className="py-2 pr-4">类型</th><th className="py-2 pr-4 text-right">调用</th><th className="py-2 pr-4 text-right">失败</th><th className="py-2 pr-4 text-right">Token</th><th className="py-2 pr-4 text-right">耗时 (秒)</th><th className="py-2 text-right">费用 (元)</th></tr></thead>
                  <tbody>
                    {usage.report.items.map(/* 当前回调渲染每条用量明细。 */ item => (
                      <tr key={`${item.date}-${item.provider}-${item.model}-${item.task_type}`} className="border-t border-gray-100">
                        <td className="py-2 pr-4 text-gray-700">{item.date}</td>
                        <td className="py-2 pr-4 text-gray-700">{item.model}</td>
                        <td className="py-2 pr-4 text-gray-700">{item.task_type}</td>
                        <td className="py-2 pr-4 text-right text-gray-700">{item.calls}</td>
                        <td className="py-2 pr-4 text-right text-gray-700">{item.failed_calls}</td>
                        <td className="py-2 pr-4 text-right text-gray-700">{item.total_tokens}</td>
                        <td className="py-2 pr-4 text-right text-gray-700">{formatSeconds(item.duration_ms)}</td>
                        <td className="py-2 text-right text-gray-700">{formatMicros(item.cost)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        )}
      </div>
    </section>
  );
};
