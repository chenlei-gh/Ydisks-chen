import { formatBasisPoints, formatUnixSeconds, formatYuan } from '../format';
import type { ResalePressure } from '../types';
import {
  AdviceCardShell,
  AdviceErrorAlert,
  CARD_TITLE_TEXT_CLASS,
  DARK_BUTTON_CLASS,
  FIELD_LABEL_CLASS,
  INPUT_CLASS,
  MUTED_TEXT_CLASS,
  PANEL_BORDER_CLASS,
  SUB_TEXT_CLASS,
} from './AdviceShared';
import type { StaleLadderAdvice } from './staleAdviceTypes';

/** ResaleStaleLadderCardProps 描述调价参谋卡所需的压货选项、受控选择、结果与手动生成回调。 */
export interface ResaleStaleLadderCardProps {
  /** pressures 是当前用户压货商品列表，供下拉选择目标采购单。 */
  pressures: readonly ResalePressure[];
  /** selectedPurchaseId 是当前选中的采购单主键；null 表示尚未选择。 */
  selectedPurchaseId: number | null;
  /** onSelectPurchase 在用户切换压货下拉时回调新的采购单主键，由父组件重置旧建议。 */
  onSelectPurchase: (purchaseId: number | null) => void;
  /** advice 是最近一次成功生成的调价参谋建议；未生成时为 null。 */
  advice: StaleLadderAdvice | null;
  /** loading 表示调价参谋建议正在生成。 */
  loading: boolean;
  /** error 是最近一次生成失败的用户可见原因；空串表示无错误。 */
  error: string;
  /** onGenerate 在用户显式点击「生成调价参谋建议」时触发；未点击绝不调用。 */
  onGenerate: (purchaseId: number) => void;
}

/** hasBuyerOffer 判断买家最高出价是否为有效非零金额；空串、非数值与等价零值均视为暂无明确出价。 */
const hasBuyerOffer = (value: string): boolean => {
  // trimmed 是去除首尾空白后的出价字符串。
  const trimmed = value.trim();
  // numeric 是数值解析结果，用于排除空串或零值等价写法。
  const numeric = Number(trimmed);
  return trimmed !== '' && (!Number.isFinite(numeric) || numeric !== 0);
};

/** formatPolishEnabledText 在已开启自动擦亮时按日期、时间戳、无记录优先级生成只读状态文案。 */
const formatPolishEnabledText = (advice: StaleLadderAdvice): string => {
  if (advice.lastPolishDate !== '') return `最近擦亮日期：${advice.lastPolishDate}`;
  if (advice.lastPolishAt > 0) return `最近擦亮时间：${formatUnixSeconds(advice.lastPolishAt)}`;
  return '已开启自动擦亮（暂无擦亮记录）';
};

/** MetricItemProps 描述参考价、底价等单个只读指标的名称与展示值。 */
interface MetricItemProps {
  /** label 是指标名称（如参考价、有效底价）。 */
  label: string;
  /** value 是已格式化好的指标展示值。 */
  value: string;
  /** secondary 为 true 时使用次级字号字重（如冻结底价、锚点价）。 */
  secondary?: boolean;
}

/** MetricItem 渲染 dt 紧跟 dd 的单个指标项，保持 dt.nextElementSibling 即数值节点。 */
function MetricItem(props: MetricItemProps) {
  return (
    <div>
      <dt className={SUB_TEXT_CLASS}>{props.label}</dt>
      <dd className={props.secondary ? 'mt-1 text-sm font-bold text-slate-700' : `mt-1 ${CARD_TITLE_TEXT_CLASS}`}>{props.value}</dd>
    </div>
  );
}

/**
 * ResaleStaleLadderCard 展示单件压货商品的滞销阶梯调价建议与只读擦亮状态。
 * 建议只在用户点击按钮后生成，绝不自动改价、绝不触发平台擦亮。
 */
export function ResaleStaleLadderCard(props: ResaleStaleLadderCardProps) {
  // selectedPressure 是当前下拉选中的压货项，用于在无建议时提示上下文。
  const selectedPressure = props.pressures.find(/* pressure 是候选压货项，用于定位当前选中的采购单。 */ pressure => pressure.purchaseId === props.selectedPurchaseId);
  // advice 是当前已生成的调价参谋建议，作为卡片主体数据来源。
  const advice = props.advice;

  return (
    <AdviceCardShell
      titleId="resale-stale-ladder-title"
      title="滞销调价参谋"
      subtitle="本地生成三档建议，不自动改价、不触发擦亮。"
      textSource={advice ? advice.textSource : undefined}
    >
      <div className="flex flex-wrap items-end gap-3">
        <label htmlFor="stale-ladder-pressure" className={FIELD_LABEL_CLASS}>
          选择压货商品
          <select
            id="stale-ladder-pressure"
            value={props.selectedPurchaseId === null ? '' : String(props.selectedPurchaseId)}
            onChange={/* event 读取下拉选中的采购单主键字符串并通知父组件切换上下文。 */ event => {
              // raw 是下拉当前选中值，空串代表未选择。
              const raw = event.target.value;
              props.onSelectPurchase(raw === '' ? null : Number(raw));
            }}
            className={`min-w-64 ${INPUT_CLASS}`}
          >
            <option value="">请选择压货商品</option>
            {props.pressures.map(/* pressure 是压货下拉中的单个选项数据。 */ pressure => (
              <option key={pressure.purchaseId} value={String(pressure.purchaseId)}>
                {`${pressure.title}（#${pressure.purchaseId}）`}
              </option>
            ))}
          </select>
        </label>
        <button
          type="button"
          disabled={props.selectedPurchaseId === null || props.loading}
          onClick={/* 用户显式点击后才发起调价参谋请求。 */ () => {
            if (props.selectedPurchaseId !== null) props.onGenerate(props.selectedPurchaseId);
          }}
          className={DARK_BUTTON_CLASS}
        >
          {props.loading ? '正在生成调价建议…' : '生成调价参谋建议'}
        </button>
      </div>

      <AdviceErrorAlert message={props.error} />

      {advice ? (
        <div className="space-y-4">
          <div className="rounded-2xl bg-slate-50 px-4 py-3 text-xs text-slate-700">
            <p>
              <span className="font-bold">{advice.mode === 'robust_ladder' ? '鲁棒阶梯模式' : '回退阶梯（样本不足 8 个）'}</span>
              {' '}<code className={SUB_TEXT_CLASS}>{advice.mode}</code>
            </p>
            <p className="mt-1">
              {advice.mode === 'robust_ladder'
                ? '样本充足，按去噪分位价计算。'
                : `有效样本 ${advice.sampleCount} 个（不足 8），按冷启动规则计算。`}
            </p>
          </div>

          <p className="rounded-2xl bg-sky-50/60 px-4 py-3 text-sm leading-6 text-slate-800">{advice.summary}</p>
          {advice.aiNote !== '' && <p className="text-xs text-amber-700">{`说明：${advice.aiNote}`}</p>}

          {!advice.canReprice && (
            <div role="status" className="rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm font-bold text-amber-800">
              当前无可降价空间：参考价未高于有效底价，请勿盲目降价。
            </div>
          )}

          <dl className="grid grid-cols-2 gap-3 rounded-2xl bg-slate-50 p-4 text-xs md:grid-cols-3">
            <MetricItem label="参考价" value={formatYuan(advice.referencePrice)} />
            <MetricItem label="有效底价" value={formatYuan(advice.effectiveFloor)} />
            <MetricItem label="底价（冻结成本底价）" value={formatYuan(advice.floorPrice)} secondary />
            <MetricItem label="锚点价" value={formatYuan(advice.anchorPrice)} secondary />
            <MetricItem label="买家最高出价" value={hasBuyerOffer(advice.buyerMaxOffer) ? formatYuan(advice.buyerMaxOffer) : '暂无明确出价'} secondary />
            <MetricItem label="样本与压货" value={`样本 ${advice.sampleCount} 个 · 已压货 ${advice.pressureDays} 天`} secondary />
          </dl>

          {advice.rungs.length > 0 ? (
            <ol className="grid gap-3 md:grid-cols-3">
              {advice.rungs.map(/* rung 是一档阶梯建议。 */ rung => (
                <li key={rung.level} className={`space-y-2 ${PANEL_BORDER_CLASS} p-4 text-xs`}>
                  <div className="flex items-center justify-between">
                    <span className="font-black text-slate-900">{`第 ${rung.level} 档`}</span>
                    {rung.floorHit && <span className="rounded-full bg-amber-100 px-2 py-0.5 font-bold text-amber-800">触底</span>}
                  </div>
                  <p className={CARD_TITLE_TEXT_CLASS}>{`目标价：${formatYuan(rung.targetPrice)}`}</p>
                  <p className="text-slate-600">{`建议 ${rung.afterDays} 天后执行`}</p>
                  <p className="text-slate-600">{`累计降幅 ${formatBasisPoints(rung.discountBps)}`}</p>
                </li>
              ))}
            </ol>
          ) : (
            <p className={MUTED_TEXT_CLASS}>当前没有可执行的三档阶梯价格。</p>
          )}

          <div className={`${PANEL_BORDER_CLASS} px-4 py-3 text-xs text-slate-600`}>
            <p className="font-bold text-slate-700">自动擦亮状态（只读展示）</p>
            {!advice.polishEnabled
              ? <p className="mt-1 text-amber-800">该账号未开启自动擦亮，请到账号任务设置中检查自动擦亮（本页不会自动触发擦亮）</p>
              : <p className="mt-1">{formatPolishEnabledText(advice)}</p>}
          </div>
        </div>
      ) : (
        !props.loading && (
          <p className={MUTED_TEXT_CLASS}>
            {selectedPressure ? `已选「${selectedPressure.title}」，点击按钮生成建议。` : '请选择压货商品后点击生成建议。'}
          </p>
        )
      )}
    </AdviceCardShell>
  );
}
