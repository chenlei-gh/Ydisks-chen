import { useAdvancedModels } from '../dailyBriefHooks';

/** formatBpsPercent 把万分比数值转换为保留两位小数的百分数文本，输入 1500 时返回 15.00。 */
const formatBpsPercent = (value: number): string => (value / 100).toFixed(2);

/**
 * AdvancedModelsPanel 展示 JS、MVT、分数凯利与 BOCPD 的只读观察结果。
 * 初始仅读取模型快照，BOCPD 必须由用户点击查询，组件不提供改价、下架、改仓或样本清理按钮。
 */
export function AdvancedModelsPanel() {
  // bocpdKeyword 与 minDropBpsInput 是变点查询表单；snapshot 和 bocpdResult 是服务端只读结果；其余字段管理加载、错误与手动查询。
  const {
    bocpdKeyword, setBocpdKeyword, minDropBpsInput, setMinDropBpsInput,
    snapshot, snapshotLoading, snapshotError, bocpdResult, bocpdLoading, bocpdError,
    runBocpdQuery,
  } = useAdvancedModels();

  return (
    <section aria-labelledby="advanced-models-panel-title" className="space-y-5 rounded-3xl border border-slate-200 bg-white p-5 shadow-sm">
      <div>
        <h2 id="advanced-models-panel-title" className="text-base font-black text-slate-900">进阶模型只读观察</h2>
        <p className="mt-1 text-xs text-slate-500">不修改过滤或让价阶梯、不改价、不下架、不清空行情样本。</p>
      </div>

      {snapshotLoading && <p className="text-xs text-slate-500">正在读取进阶模型快照…</p>}
      {snapshotError !== null && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{snapshotError}</div>}

      {snapshot !== null && (
        <div className="space-y-5">
          <div className="space-y-2 rounded-2xl border border-sky-100 bg-sky-50 p-4 text-xs text-slate-700">
            <p className="text-sm font-black text-slate-900">未退货成交 {snapshot.unreturnedSales} / {snapshot.requiredSales} 笔</p>
            {!snapshot.gateReached && <p>满 30 笔未退货成交后解锁，当前三模型保持锁定。</p>}
            {snapshot.gateReached && <p>已达到模型观察门槛，结果仍只读，不自动执行任何经营动作。</p>}
            {snapshot.truncated && <p>部分明细达到单次读取上限，当前结果可能截断。</p>}
            {snapshot.warnings.map(/* warning 是服务端返回的一条模型口径或样本限制说明。 */ warning => (
              <p key={warning}>{warning}</p>
            ))}
          </div>

          <section aria-labelledby="js-model-heading" className="space-y-3 rounded-2xl border border-slate-200 p-4">
            <div>
              <h3 id="js-model-heading" className="text-sm font-black text-slate-900">JS 品类让幅收缩</h3>
              <p className="mt-1 text-xs text-slate-500">状态：{snapshot.gateReached ? snapshot.jamesStein.status : 'locked'} · {snapshot.jamesStein.reason}</p>
            </div>
            <p className="text-xs text-slate-500">收缩权重 {formatBpsPercent(snapshot.jamesStein.shrinkWeightBps)}% · 先验平均让幅 {formatBpsPercent(snapshot.jamesStein.priorMeanConcessionBps)}%</p>
            {snapshot.jamesStein.items.length > 0 && (
              <ul className="space-y-2">
                {snapshot.jamesStein.items.map(/* item 是一个品类的原始与收缩后让幅观察，比率均以百分数展示。 */ item => (
                  <li key={item.category} className="rounded-xl bg-slate-50 p-3 text-xs leading-6 text-slate-700">
                    <strong className="text-slate-900">{item.category}</strong>
                    <p>样本 {item.sampleCount} 条 · 成交 {item.totalSales} 笔 · 原始让幅 {formatBpsPercent(item.rawConcessionBps)}% · 收缩让幅 {formatBpsPercent(item.shrunkConcessionBps)}%</p>
                    <p>30 日售出概率 {formatBpsPercent(item.sellProb30dBps)}% · 退货率 {formatBpsPercent(item.returnRateBps)}% · 售出中位天数 {item.medianDaysToSell} 天</p>
                  </li>
                ))}
              </ul>
            )}
          </section>

          <section aria-labelledby="mvt-model-heading" className="space-y-3 rounded-2xl border border-slate-200 p-4">
            <div>
              <h3 id="mvt-model-heading" className="text-sm font-black text-slate-900">MVT 止损边际信号</h3>
              <p className="mt-1 text-xs text-slate-500">状态：{snapshot.gateReached ? snapshot.mvt.status : 'locked'} · {snapshot.mvt.reason}</p>
            </div>
            <p className="text-xs text-slate-500">切换摩擦成本 {snapshot.mvt.switchCost} 元 · 全店日收益率 {formatBpsPercent(snapshot.mvt.shopDailyReturnBps)}% · 平均持有 {snapshot.mvt.avgHoldSeconds} 秒</p>
            {snapshot.mvt.items.length > 0 && (
              <ul className="space-y-2">
                {snapshot.mvt.items.map(/* item 是单件采购商品的出清与继续持有收益对比，所有金额均保留元字符串。 */ item => (
                  <li key={item.purchaseId} className="rounded-xl bg-slate-50 p-3 text-xs leading-6 text-slate-700">
                    <strong className="text-slate-900">{item.title}</strong>
                    <p>{item.category} · 压货 {item.pressureDays} 天 · 7 日售出概率 {formatBpsPercent(item.km7dSellProbBps)}% · 只读信号 {item.action || '无'}</p>
                    <p>出清价 {item.clearPrice} 元 · 出清净回款 {item.clearProceeds} 元 · 期望净利 {item.expectedNet} 元</p>
                    <p>继续持有 7 日收益 {item.expectedHold7dProfit} 元 · 出清再投资 7 日收益 {item.liquidateReinvest7dGain} 元 · 边际收益差 {item.marginalAdvantage} 元</p>
                    <p>{item.reason}</p>
                  </li>
                ))}
              </ul>
            )}
          </section>

          <section aria-labelledby="kelly-model-heading" className="space-y-3 rounded-2xl border border-slate-200 p-4">
            <div>
              <h3 id="kelly-model-heading" className="text-sm font-black text-slate-900">分数凯利仓位观察</h3>
              <p className="mt-1 text-xs text-slate-500">状态：{snapshot.gateReached ? snapshot.kelly.status : 'locked'} · {snapshot.kelly.reason}</p>
            </div>
            <p className="rounded-xl border border-amber-100 bg-amber-50 p-3 text-xs text-amber-900">分数凯利上限 25%，仅作建议观察，不改动硬上限设置。</p>
            <p className="text-xs text-slate-500">当前硬上限 {snapshot.kelly.hardCap} 元 · {snapshot.kelly.hardCapConfigured ? '已配置' : '未配置'}</p>
            {snapshot.kelly.items.length > 0 && (
              <ul className="space-y-2">
                {snapshot.kelly.items.map(/* item 是一个品类的分数凯利建议与既有硬上限对照，金额单位均为元。 */ item => (
                  <li key={item.category} className="rounded-xl bg-slate-50 p-3 text-xs leading-6 text-slate-700">
                    <strong className="text-slate-900">{item.category}</strong>
                    <p>状态 {item.status} · 样本 {item.sampleCount} 条 · 分数凯利 {formatBpsPercent(item.fractionKellyBps)}%</p>
                    <p>建议仓位上限 {item.suggestedCap} 元 · 当前硬上限 {item.hardCap} 元</p>
                    <p>{item.reason}</p>
                  </li>
                ))}
              </ul>
            )}
          </section>
        </div>
      )}

      <section aria-labelledby="bocpd-heading" className="space-y-3 rounded-2xl border border-slate-200 p-4">
        <div>
          <h3 id="bocpd-heading" className="text-sm font-black text-slate-900">BOCPD 行情变点观察</h3>
          <p className="mt-1 text-xs leading-6 text-slate-500">至少积累 15 批去噪行情快照才进入变点判断；仅当前 14 批参考中位数跌幅与变点概率双达标时提醒，系统绝不自动清空样本。</p>
        </div>
        <div className="flex flex-wrap items-end gap-3">
          <label htmlFor="bocpd-keyword" className="flex flex-col gap-1 text-xs font-bold text-slate-600">
            行情关键词
            <input
              id="bocpd-keyword"
              type="text"
              value={bocpdKeyword}
              onChange={/* event 更新 BOCPD 关键词并取消旧关键词的在飞查询，避免旧结果误导。 */ event => setBocpdKeyword(event.target.value)}
              className="rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm font-normal text-slate-800"
            />
          </label>
          <label htmlFor="bocpd-min-drop" className="flex flex-col gap-1 text-xs font-bold text-slate-600">
            跌幅门限（万分比）
            <input
              id="bocpd-min-drop"
              type="number"
              min={500}
              max={5000}
              step={1}
              value={minDropBpsInput}
              onChange={/* event 保留跌幅门限原始字符串，提交时统一校验整数与范围。 */ event => setMinDropBpsInput(event.target.value)}
              className="rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm font-normal text-slate-800"
            />
          </label>
          <button
            type="button"
            disabled={bocpdLoading}
            onClick={/* 用户点击后先执行本地校验，合法时才发起一次可取消的 BOCPD 只读查询。 */ () => void runBocpdQuery()}
            className="rounded-xl bg-sky-600 px-3 py-1.5 text-xs font-bold text-white hover:bg-sky-700 disabled:opacity-50"
          >
            {bocpdLoading ? '查询中…' : '查询变点'}
          </button>
        </div>
        {bocpdError !== null && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{bocpdError}</div>}
        {bocpdResult !== null && (
          <div className="space-y-2 rounded-xl bg-slate-50 p-4 text-xs leading-6 text-slate-700">
            <p><strong className="text-slate-900">{bocpdResult.keyword}</strong> · 状态 {bocpdResult.status} · {bocpdResult.alert ? '双指标达标提醒' : '不提醒'}</p>
            <p>有效批次 {bocpdResult.observedBatches} / 所需 {bocpdResult.requiredBatches} 批 · 总批次 {bocpdResult.totalBatches} 批</p>
            <p>当前跌幅 {formatBpsPercent(bocpdResult.dropBps)}% · 变点概率 {formatBpsPercent(bocpdResult.changeProbBps)}% · 门限 {formatBpsPercent(bocpdResult.minDropBps)}%</p>
            <p>参考中位数 {bocpdResult.referenceMedian} 元 · 最新中位数 {bocpdResult.latestMedian} 元</p>
            <p>{bocpdResult.reason}</p>
          </div>
        )}
      </section>
    </section>
  );
}
