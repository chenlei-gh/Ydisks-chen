import React, { useState } from 'react';
import {
  RESALE_ASSIST_CONFORMAL_NOTICE,
  RESALE_CONFORMAL_BAND_STATUS_LABELS,
  RESALE_MARKET_KEYWORD_MAX_CHARS,
  type ResaleMarketDenoisePanelProps,
} from '../assistTypes';
import { formatBasisPoints, formatMarketPrice } from '../format';
import { formatAssistCents } from './assistDisplay';

/** 行情去噪面板只读已落库样本的展示结果，在用户点击后转发一次去噪请求并保守呈现区间状态。 */
export const ResaleMarketDenoisePanel: React.FC<ResaleMarketDenoisePanelProps> = ({ keyword, denoise, loading, error, onRequest }) => {
  // localHint 保存关键词本地校验提示，不与上层返回的去噪错误混用。
  const [localHint, setLocalHint] = useState('');

  // handleDenoise 校验去除首尾空白后的关键词长度，只有合法时才转发去噪操作。
  const handleDenoise = (): void => {
    // trimmed 是本次待校准的规范化关键词，空白关键词不进入上层流程。
    const trimmed = keyword.trim();
    if (trimmed === '') {
      setLocalHint('请先填写要校准的搜索关键词');
      return;
    }
    // keywordLength 按 Unicode 码点计算字符数，与服务端字符上限口径一致。
    const keywordLength = [...trimmed].length;
    if (keywordLength > RESALE_MARKET_KEYWORD_MAX_CHARS) {
      setLocalHint('搜索关键词超过 60 字符上限');
      return;
    }
    setLocalHint('');
    onRequest();
  };

  return (
    <section aria-label="行情去噪与保守区间" className="rounded-2xl border border-slate-200 bg-white p-4 text-sm text-slate-700 shadow-sm">
      <p className="text-xs text-slate-500">只读取本地已落库样本做去噪与保守区间估算，不触发平台搜索；模型不可用时按确定性规则降级</p>
      <p className="mt-2 text-xs font-bold text-slate-600">校准关键词：{keyword.trim() || '未填写'}</p>
      <button type="button" disabled={loading} onClick={handleDenoise} className="mt-3 rounded-lg bg-slate-900 px-4 py-2 text-sm font-bold text-white disabled:opacity-50">{loading ? '正在校准…' : '去噪校准'}</button>
      {localHint !== '' && <p className="mt-2 text-xs text-amber-700">{localHint}</p>}
      {error !== '' && <p className="mt-2 text-xs text-red-700">{error}</p>}
      {denoise !== null && (
        <div className="mt-4 space-y-3">
          <h3 className="font-bold text-slate-900">关键词「{denoise.keyword}」去噪结果：保留 {denoise.keptCount} 条，剔除 {denoise.droppedCount} 条</h3>
          {denoise.degraded && (
            <div className="rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-800">
              <p>已使用确定性规则降级（非模型判定）</p>
              {denoise.degradedReason !== '' && <p>{denoise.degradedReason}</p>}
            </div>
          )}
          <ul aria-label="去噪说明" className="list-inside list-disc text-xs text-slate-600">
            {denoise.notes.map(/* note 是本次去噪必须展示的单条说明；index 用于保持重复说明的 key 唯一。 */ (note, index) => <li key={`${note}-${index}`}>{note}</li>)}
          </ul>
          <div className="rounded-xl bg-slate-50 p-3">
            <p className="text-xs text-slate-500">{RESALE_ASSIST_CONFORMAL_NOTICE}</p>
            <p className="mt-2 font-bold">结论：{RESALE_CONFORMAL_BAND_STATUS_LABELS[denoise.band.status]}</p>
            <p>有效样本：{denoise.band.validSamples} 条</p>
            {denoise.band.status === 'ok' ? (
              <div className="mt-2 grid gap-1 sm:grid-cols-2">
                <p>下界：{formatAssistCents(denoise.band.lowerCents)}</p>
                <p>中位价：{formatAssistCents(denoise.band.medianCents)}</p>
                <p>上界：{formatAssistCents(denoise.band.upperCents)}</p>
                <p>相对宽度：{formatBasisPoints(denoise.band.relativeWidthBps)}</p>
              </div>
            ) : (
              <p className="mt-2 text-amber-800">拒答原因：{denoise.band.reason || '当前样本不满足保守区间输出条件'}</p>
            )}
          </div>
          <ul className="space-y-2">
            {denoise.results.map(/* item 是单条样本的去噪结果；index 用于区分重复样本主键。 */ (item, index) => (
              <li key={`${item.sample.id}-${index}`} className="rounded-lg border border-slate-100 px-3 py-2">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <p className="font-bold text-slate-800">{item.sample.title}</p>
                  <span className={item.keep ? 'text-emerald-700' : 'text-red-700'}>{item.keep ? '保留' : '剔除'}</span>
                </div>
                <p className="mt-1">{formatMarketPrice(item.sample.price)}</p>
                {!item.keep && item.reason !== '' && <p className="mt-1 text-xs text-red-700">原因：{item.reason}</p>}
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  );
};

export default ResaleMarketDenoisePanel;
