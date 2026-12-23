import { Radar, Search, Sparkles } from 'lucide-react';
import React, { useEffect } from 'react';
import { PageHeader } from '../../../../shared/ui/PageHeader';
import { formatMarketPrice, formatMarketShipping, formatMarketStats } from '../format';
import { useResaleMarket } from '../hooks';
import type { ResaleMarketSample } from '../types';

/** 手动行情搜索页面；平台请求只在用户明确点击搜索时发起，页面不做轮询、不自动翻页、不做多关键词扫描。 */
const ResaleMarket: React.FC = () => {
  // market 是账号选项、关键词输入、单次搜索结果与竞态状态。
  const { accounts, accountId, keyword, result, loadingAccounts, searching, error, changeAccountId, changeKeyword, loadAccounts, search } = useResaleMarket();
  // selectableAccounts 是有凭证且已启用的账号；无凭证账号无法执行平台搜索，不进入可选列表。
  const selectableAccounts = accounts.filter(/* account 是账号选项列表中的单个账号摘要。 */ account => account.enabled && account.hasCookie);

  // 首屏只读取本地账号摘要；平台搜索由用户点击触发，不在挂载时发起。
  useEffect(/* 首屏副作用在页面挂载时加载账号选项，卸载后由 Hook 取消请求。 */ () => {
    void loadAccounts().catch(/* loadError 是首屏账号读取失败原因，Hook 已保存用户可见错误。 */ () => undefined);
  }, [loadAccounts]);

  // runSearch 校验输入后执行一次手动行情搜索；搜索期间不再接受重复点击，避免额外平台请求。
  const runSearch = async (): Promise<void> => {
    if (!accountId) {
      alert('请选择搜索账号');
      return;
    }
    if (!keyword.trim()) {
      alert('请填写搜索关键词');
      return;
    }
    try {
      await search();
    } catch (/* searchError 是行情搜索失败原因，Hook 已保存用户可见错误。 */ searchError) {
      alert(`行情搜索失败：${(searchError as Error).message}`);
    }
  };

  // statsView 是当前结果统计的展示文本；结果为空时按暂无行情处理。
  const statsView = formatMarketStats(result ? result.stats : { sampleCount: 0, medianPrice: '0.00', p25Price: '0.00', p75Price: '0.00', minPrice: '0.00', maxPrice: '0.00', freeShippingRateBps: 0 });
  // samples 是当前结果的在售样本；结果为空时为空列表。
  const samples: ResaleMarketSample[] = result ? result.samples : [];

  return (
    <div className="min-w-0 space-y-8 animate-fade-in">
      {error && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{error}</div>}
      <PageHeader title="行情搜索" description="手动搜一个关键词、一页在售商品，落库后给出中位价与分布；系统不会定时扫货，也不会自动翻页。">
        <div className="flex items-center gap-2 text-xs text-slate-500"><Radar className="h-4 w-4 text-sky-500" />单次搜索固定第 1 页</div>
      </PageHeader>

      <section className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm" aria-labelledby="resale-market-search-title">
        <h2 id="resale-market-search-title" className="font-black text-slate-900">搜索条件</h2>
        <p className="mt-1 text-xs text-slate-500">行情搜索使用账号的平台凭证在服务端执行；同账号连续搜索由服务端节流器保证间隔，不会因为连点而提高频率。</p>
        <div className="mt-4 grid gap-4 md:grid-cols-3">
          <div className="space-y-2">
            <label htmlFor="resale-market-account" className="block text-sm font-bold text-gray-800">搜索账号</label>
            <select id="resale-market-account" value={accountId} onChange={/* callback 记录搜索账号选择。 */ event => changeAccountId(event.target.value)} className="ios-input w-full rounded-xl px-4 py-3">
              <option value="">{loadingAccounts ? '正在读取账号…' : '请选择账号'}</option>
              {selectableAccounts.map(/* account 是可选账号列表中的单个账号摘要。 */ account => <option key={account.id} value={account.id}>{account.nickname || account.username}</option>)}
            </select>
          </div>
          <div className="space-y-2 md:col-span-2">
            <label htmlFor="resale-market-keyword" className="block text-sm font-bold text-gray-800">搜索关键词</label>
            <input id="resale-market-keyword" value={keyword} onChange={/* callback 记录关键词输入，输入本身不发起请求。 */ event => changeKeyword(event.target.value)} placeholder="例如：iPad Pro 11 256G" className="ios-input w-full rounded-xl px-4 py-3" />
          </div>
        </div>
        {!loadingAccounts && selectableAccounts.length === 0 && <p className="mt-3 text-xs text-amber-700">没有可用于搜索的账号：账号需要已启用并持有可用凭证。</p>}
        <div className="mt-5 flex items-center justify-between gap-3">
          <p className="text-xs text-slate-500">遇到验证码、风控或会话失效时本次搜索立即终止，不自动重试。</p>
          <button type="button" disabled={searching} onClick={/* callback 执行一次手动行情搜索。 */ () => void runSearch()} className="inline-flex items-center gap-2 rounded-xl bg-slate-950 px-5 py-2.5 text-sm font-bold text-white transition-colors hover:bg-slate-800 disabled:opacity-50"><Search className="h-4 w-4" />{searching ? '正在搜索…' : '搜索行情'}</button>
        </div>
      </section>

      <section className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm" aria-labelledby="resale-market-stats-title">
        <h2 id="resale-market-stats-title" className="font-black text-slate-900">行情统计</h2>
        <dl className="mt-4 grid grid-cols-2 gap-3 rounded-2xl bg-slate-50 p-4 text-xs md:grid-cols-5">
          <div><dt className="text-slate-500">样本数</dt><dd className="mt-0.5 font-black text-slate-900">{statsView.sampleCountText}</dd></div>
          <div><dt className="text-slate-500">中位价</dt><dd className="mt-0.5 font-black text-slate-900">{statsView.medianText}</dd></div>
          <div><dt className="text-slate-500">最低 ~ 最高</dt><dd className="mt-0.5 font-bold text-slate-700">{statsView.rangeText}</dd></div>
          <div><dt className="text-slate-500">25 ~ 75 分位</dt><dd className="mt-0.5 font-bold text-slate-700">{statsView.quartilesText}</dd></div>
          <div><dt className="text-slate-500">包邮占比</dt><dd className="mt-0.5 font-bold text-slate-700">{statsView.freeShippingText}</dd></div>
        </dl>
        {result && <p className="mt-3 text-xs text-slate-500">关键词「{result.keyword}」平台命中 {result.totalCount} 条{result.hasMore ? '，后续页需手动再搜，系统不会自动翻页' : ''}。</p>}
      </section>

      <div className="grid gap-4 md:grid-cols-2">
        {samples.map(/* sample 是当前搜索结果中的单个在售样本。 */ sample => (
          <article key={`${sample.itemId}-${sample.id}`} className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm">
            <div className="flex items-start justify-between gap-4">
              <h3 className="min-w-0 truncate font-black text-slate-900">{sample.title || '平台未返回标题'}</h3>
              <span className="shrink-0 font-black text-slate-900">{formatMarketPrice(sample.price)}</span>
            </div>
            <p className="mt-1 text-xs text-slate-500">{sample.category || '未给类目'} · {sample.conditionText || '未给成色'}</p>
            <dl className="mt-4 grid grid-cols-3 gap-2 rounded-2xl bg-slate-50 p-3 text-xs">
              <div><dt className="text-slate-500">运费</dt><dd className="mt-0.5 font-bold text-slate-700">{formatMarketShipping(sample)}</dd></div>
              <div><dt className="text-slate-500">想要</dt><dd className="mt-0.5 font-bold text-slate-700">{sample.wantCount}</dd></div>
              <div><dt className="text-slate-500">已售</dt><dd className="mt-0.5 font-bold text-slate-700">{sample.soldCount}</dd></div>
            </dl>
            {sample.detailUrl && <p className="mt-3 truncate text-xs text-slate-500">详情页（仅供人工核对）：{sample.detailUrl}</p>}
          </article>
        ))}
        {result && samples.length === 0 && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500 md:col-span-2">本次搜索没有在售商品，换个关键词再试。</div>}
        {!result && !searching && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500 md:col-span-2"><Sparkles className="mx-auto h-5 w-5 text-slate-400" />选择账号并填写关键词后点击「搜索行情」。</div>}
      </div>
    </div>
  );
};

export default ResaleMarket;
