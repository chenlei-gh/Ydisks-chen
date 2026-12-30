import { Coins, RefreshCw, TriangleAlert, TrendingDown } from 'lucide-react';
import React, { useEffect } from 'react';
import { PageHeader } from '../../../../shared/ui/PageHeader';
import {
  formatPressureAdviceText,
  formatPressureSuggestedPrice,
  formatProfitTruncation,
  formatSignedYuan,
  formatUnixSeconds,
  formatYuan,
} from '../format';
import { useResaleProfits } from '../hooks';
import type {
  ResalePressure,
  ResaleProfitCategoryRow,
  ResaleProfitMonthRow,
  ResaleProfitPurchaseRow,
  ResaleProfitTotals,
  ResaleProfitsProps,
} from '../types';
import { ResaleStaleWorkspace } from '../staleAdvice/ResaleStaleWorkspace';

/**
 * ProfitTotalsGrid 展示一组完整的毛利金额。
 * 六个金额都可能为负，因此统一走带符号的金额展示：符号必须落在货币符号之前，否则负毛利会被读成收益。
 * 退货损耗是按售价比例折算的预期值，实际损失是已发生的事实值；两者并列呈现，不得相加。
 */
const ProfitTotalsGrid: React.FC<{
  /** totals 是当前聚合行使用的金额集合，单位为元。 */
  totals: ResaleProfitTotals;
}> = ({ totals }) => (
  <dl className="mt-4 grid grid-cols-2 gap-2 rounded-2xl bg-slate-50 p-3 text-xs md:grid-cols-4">
    <div><dt className="text-slate-500">未退货成交</dt><dd className="mt-0.5 font-bold text-slate-700">{totals.saleCount} 笔</dd></div>
    <div><dt className="text-slate-500">毛利</dt><dd className="mt-0.5 font-black text-slate-900">{formatSignedYuan(totals.gross)}</dd></div>
    <div><dt className="text-slate-500">平台服务费</dt><dd className="mt-0.5 font-bold text-slate-700">{formatSignedYuan(totals.platformFee)}</dd></div>
    <div><dt className="text-slate-500">退货损耗（预期）</dt><dd className="mt-0.5 font-bold text-slate-700">{formatSignedYuan(totals.returnLoss)}</dd></div>
    <div><dt className="text-slate-500">预估净利</dt><dd className="mt-0.5 font-black text-slate-900">{formatSignedYuan(totals.estimatedNet)}</dd></div>
    <div><dt className="text-slate-500">实际损失</dt><dd className="mt-0.5 font-bold text-slate-700">{formatSignedYuan(totals.actualLoss)}</dd></div>
    <div><dt className="text-slate-500">实际净利</dt><dd className="mt-0.5 font-black text-slate-900">{formatSignedYuan(totals.actualNet)}</dd></div>
  </dl>
);

/** CategoryRowCard 展示按类目聚合的一行毛利；类目读不到时必须显式说明来源缺失而不是渲染成空白标题。 */
const CategoryRowCard: React.FC<{
  /** row 是当前展示的类目聚合行。 */
  row: ResaleProfitCategoryRow;
}> = ({ row }) => (
  <article className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm">
    <h3 className="font-black text-slate-900">{row.category.trim() === '' ? '未记录类目' : row.category}</h3>
    <ProfitTotalsGrid totals={row.totals} />
  </article>
);

/** PurchaseRowCard 展示按采购批次聚合的一行毛利；成本不可读时毛利偏高，必须提示而不能让使用者当成真实收益。 */
const PurchaseRowCard: React.FC<{
  /** row 是当前展示的批次聚合行。 */
  row: ResaleProfitPurchaseRow;
}> = ({ row }) => (
  <article className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm">
    <div className="flex items-start justify-between gap-4">
      <div className="min-w-0">
        <h3 className="font-black text-slate-900">采购单 #{row.purchaseId} · {row.title}</h3>
        <p className="mt-1 text-xs text-slate-500">{row.category.trim() === '' ? '未记录类目' : row.category}</p>
      </div>
      {!row.costKnown && <span className="shrink-0 rounded-full bg-amber-50 px-2.5 py-1 text-[11px] font-bold text-amber-700">成本按 0 计入，毛利偏高</span>}
    </div>
    <ProfitTotalsGrid totals={row.totals} />
  </article>
);

/**
 * MonthRowCard 展示按成交月份聚合的一行毛利。
 * 月份口径不含实际损失，因此只呈现四项金额；实际损失必须回到总览与批次口径查看，避免口径混读。
 */
const MonthRowCard: React.FC<{
  /** row 是当前展示的月份聚合行，月份格式为 YYYY-MM（UTC）。 */
  row: ResaleProfitMonthRow;
}> = ({ row }) => (
  <article className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm">
    <h3 className="font-black text-slate-900">{row.month}</h3>
    <dl className="mt-4 grid grid-cols-2 gap-2 rounded-2xl bg-slate-50 p-3 text-xs md:grid-cols-5">
      <div><dt className="text-slate-500">未退货成交</dt><dd className="mt-0.5 font-bold text-slate-700">{row.saleCount} 笔</dd></div>
      <div><dt className="text-slate-500">毛利</dt><dd className="mt-0.5 font-black text-slate-900">{formatSignedYuan(row.gross)}</dd></div>
      <div><dt className="text-slate-500">平台服务费</dt><dd className="mt-0.5 font-bold text-slate-700">{formatSignedYuan(row.platformFee)}</dd></div>
      <div><dt className="text-slate-500">退货损耗（预期）</dt><dd className="mt-0.5 font-bold text-slate-700">{formatSignedYuan(row.returnLoss)}</dd></div>
      <div><dt className="text-slate-500">预估净利</dt><dd className="mt-0.5 font-black text-slate-900">{formatSignedYuan(row.estimatedNet)}</dd></div>
    </dl>
  </article>
);

/**
 * PressureCard 展示一条压货提醒与降价建议。
 * 页面本身永远只读：不发起任何平台请求，也不提供在本页直接改价的输入控件。
 * 只有当应用壳注入了跳转回调时才渲染跳转入口；真正的改价必须由上架草稿页在二次确认后执行，
 * 这样系统永远不会在没有人工拍板的情况下直接动线上价格。
 */
const PressureCard: React.FC<{
  /** pressure 是当前展示的压货提醒。 */
  pressure: ResalePressure;
  /** onOpenReprice 是应用壳注入的跳转回调；缺省时本卡片不渲染任何跳转入口。 */
  onOpenReprice?: (purchaseId: number) => void;
}> = ({ pressure, onOpenReprice }) => (
  <article className="rounded-3xl border border-amber-200 bg-white p-5 shadow-sm">
    <div className="flex items-start justify-between gap-4">
      <div className="min-w-0">
        <h3 className="font-black text-slate-900">采购单 #{pressure.purchaseId} · {pressure.title}</h3>
        <p className="mt-1 text-xs text-slate-500">{pressure.category.trim() === '' ? '未记录类目' : pressure.category} · 上架时间 {formatUnixSeconds(pressure.listedAt)}</p>
        <p className="mt-1 text-xs text-slate-500">上架账号 {pressure.listedCookieId} · 上架商品 {pressure.listedItemId}</p>
      </div>
      <span className="shrink-0 rounded-full bg-amber-50 px-2.5 py-1 text-[11px] font-bold text-amber-700">压货 {pressure.advice.pressureDays} 天</span>
    </div>
    <dl className="mt-4 grid grid-cols-2 gap-2 rounded-2xl bg-slate-50 p-3 text-xs md:grid-cols-4">
      <div><dt className="text-slate-500">预期售价</dt><dd className="mt-0.5 font-bold text-slate-700">{formatYuan(pressure.advice.expectedPrice)}</dd></div>
      <div><dt className="text-slate-500">冻结底价</dt><dd className="mt-0.5 font-bold text-slate-700">{formatYuan(pressure.advice.floorPrice)}</dd></div>
      <div><dt className="text-slate-500">建议售价</dt><dd className="mt-0.5 font-black text-slate-900">{formatPressureSuggestedPrice(pressure.advice)}</dd></div>
      <div><dt className="text-slate-500">阈值</dt><dd className="mt-0.5 font-bold text-slate-700">{pressure.advice.thresholdDays} 天</dd></div>
    </dl>
    <p className="mt-3 text-xs leading-5 text-slate-600">{formatPressureAdviceText(pressure.advice)}</p>
    <p className="mt-2 text-xs font-bold text-amber-700">建议仅供参考，本页不会自动改价；改价需由你在上架草稿页显式确认后执行。</p>
    {onOpenReprice && (
      <button type="button" onClick={/* callback 把本条压货的采购单主键交给应用壳，由应用壳跳转到上架草稿页定位对应草稿。 */ () => onOpenReprice(pressure.purchaseId)} className="mt-3 inline-flex items-center gap-1.5 rounded-lg bg-slate-100 px-3 py-2 text-xs font-bold text-slate-700"><TrendingDown className="h-3.5 w-3.5" />去草稿页处理</button>
    )}
  </article>
);

/**
 * 毛利看板与压货提醒页面。
 * 两个读取都只读本地转卖台账与本地订单表，不发起任何平台请求；压货提醒只提示建议价，从不在本页触发改价。
 * 应用壳注入 onOpenReprice 时每条压货卡片多一个跳转入口，但改价本身仍在上架草稿页由使用者二次确认后执行。
 */
const ResaleProfits: React.FC<ResaleProfitsProps> = ({ onOpenReprice }) => {
  // profitsState 是毛利看板、压货提醒与竞态保护；首屏并行读取两者。
  const { summary, pressures, loading, error, loadProfits, loadPressures } = useResaleProfits();

  // 首屏并行读取毛利看板与压货提醒；两者互不依赖，卸载后由 Hook 取消请求。
  useEffect(/* 首屏副作用并行加载毛利看板与压货提醒。 */ () => {
    void Promise.allSettled([loadProfits(), loadPressures()]);
  }, [loadProfits, loadPressures]);

  // reload 重新读取毛利看板与压货提醒；两个读取仍然并行，不产生任何平台请求。
  const reload = (): void => {
    void Promise.allSettled([loadProfits(), loadPressures()]);
  };

  // truncationText 是明细被硬上限截断时的警示文本；空串表示数据完整，不需要提示。
  const truncationText = summary ? formatProfitTruncation(summary.truncated) : '';

  return (
    <div className="min-w-0 space-y-8 animate-fade-in">
      {error && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{error}</div>}
      <PageHeader title="毛利与压货" description="按类目、批次与成交月份核对毛利，并列出超过压货阈值的上架采购单；全部数据来自本地转卖台账，不发起平台请求。">
        <div className="flex items-center gap-3">
          <div className="flex items-center gap-2 text-xs text-slate-500"><Coins className="h-4 w-4 text-sky-500" />退货损耗与实际损失并列呈现，不叠加</div>
          <button type="button" onClick={reload} className="inline-flex items-center gap-2 rounded-xl bg-slate-950 px-4 py-2 text-xs font-bold text-white transition-colors hover:bg-slate-800"><RefreshCw className="h-3.5 w-3.5" />重新读取</button>
        </div>
      </PageHeader>

      {truncationText !== '' && <div role="alert" className="rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm font-bold text-amber-800">{truncationText}</div>}
      {summary && summary.warnings.map(/* warning 是服务端给出的单条中文警示。 */ warning => <div key={warning} role="alert" className="rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-800">{warning}</div>)}

      <section className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm" aria-labelledby="resale-profit-total-title">
        <h2 id="resale-profit-total-title" className="font-black text-slate-900">全部未退货成交</h2>
        <p className="mt-1 text-xs text-slate-500">毛利 = 售价 − 买入价 − 买入运费 − 卖出运费；预估净利再扣平台服务费与退货损耗；实际净利改扣已发生的实际损失。</p>
        {summary ? <ProfitTotalsGrid totals={summary.totals} /> : <p className="mt-4 text-sm text-slate-500">{loading ? '正在读取毛利看板…' : '还没有可统计的成交。'}</p>}
      </section>

      <section className="space-y-4" aria-labelledby="resale-profit-category-title">
        <h2 id="resale-profit-category-title" className="font-black text-slate-900">按类目</h2>
        <div className="grid gap-4 md:grid-cols-2">
          {summary && summary.byCategory.map(/* row 是类目聚合列表中的单行。 */ row => <CategoryRowCard key={row.category} row={row} />)}
          {summary && summary.byCategory.length === 0 && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500 md:col-span-2">还没有按类目可聚合的成交。</div>}
        </div>
      </section>

      <section className="space-y-4" aria-labelledby="resale-profit-purchase-title">
        <h2 id="resale-profit-purchase-title" className="font-black text-slate-900">按采购批次</h2>
        <div className="grid gap-4 md:grid-cols-2">
          {summary && summary.byPurchase.map(/* row 是批次聚合列表中的单行。 */ row => <PurchaseRowCard key={row.purchaseId} row={row} />)}
          {summary && summary.byPurchase.length === 0 && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500 md:col-span-2">还没有按批次可聚合的成交。</div>}
        </div>
      </section>

      <section className="space-y-4" aria-labelledby="resale-profit-month-title">
        <h2 id="resale-profit-month-title" className="font-black text-slate-900">按成交月份</h2>
        <p className="text-xs text-slate-500">月份口径不含实际损失；实际损失请在总览与批次口径查看。</p>
        <div className="grid gap-4 md:grid-cols-2">
          {summary && summary.byMonth.map(/* row 是月份聚合列表中的单行。 */ row => <MonthRowCard key={row.month} row={row} />)}
          {summary && summary.byMonth.length === 0 && <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500 md:col-span-2">还没有按月份可聚合的成交。</div>}
        </div>
      </section>

      <section className="space-y-4" aria-labelledby="resale-pressure-title">
        <h2 id="resale-pressure-title" className="flex items-center gap-2 font-black text-slate-900"><TrendingDown className="h-5 w-5 text-amber-600" />压货提醒</h2>
        <p className="text-xs text-slate-500">压货阈值为 0 时提醒关闭；提醒只提示建议价，从不自动修改线上价格。</p>
        <div className="grid gap-4">
          {pressures.map(/* pressure 是压货提醒列表中的单条记录。 */ pressure => <PressureCard key={pressure.purchaseId} pressure={pressure} onOpenReprice={onOpenReprice} />)}
          {!loading && pressures.length === 0 && (
            <div className="flex items-center gap-2 rounded-3xl border border-dashed border-slate-300 bg-white p-12 text-center text-sm text-slate-500">
              <TriangleAlert className="h-4 w-4 text-slate-400" />压货阈值为 0 或没有超阈值采购单。
            </div>
          )}
        </div>
      </section>

      <ResaleStaleWorkspace pressures={pressures} />
    </div>
  );
};

export default ResaleProfits;
