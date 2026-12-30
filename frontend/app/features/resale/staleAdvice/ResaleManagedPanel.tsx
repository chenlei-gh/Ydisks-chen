import { useEffect, useState } from 'react';
import { formatBasisPoints, formatUnixSeconds, formatYuan } from '../format';
import type { ResalePressure } from '../types';
import {
  AdviceCardShell,
  AdviceErrorAlert,
  AdviceSectionHeading,
  CARD_TITLE_TEXT_CLASS,
  DARK_BUTTON_CLASS,
  FIELD_LABEL_CLASS,
  INPUT_CLASS,
  MUTED_TEXT_CLASS,
  PANEL_BORDER_CLASS,
  ROW_BETWEEN_CLASS,
  SKY_BUTTON_CLASS,
  SUB_TEXT_CLASS,
} from './AdviceShared';
import { useManagedRepricePanel } from './staleAdviceHooks';
import type { StaleManagedPolicy } from './staleAdviceTypes';

/** ResaleManagedPanelProps 描述托管面板所需的压货列表，用于白名单表单的默认底价填充。 */
export interface ResaleManagedPanelProps {
  /** pressures 是当前用户的压货商品列表；默认最低托管价取对应项 advice.floorPrice。 */
  pressures: readonly ResalePressure[];
}

/** floorPriceForPurchase 查找指定采购单在压货列表中的冻结成本底价；找不到时返回空串。 */
const floorPriceForPurchase = (pressures: readonly ResalePressure[], purchaseId: string): string => {
  // hit 是采购单主键匹配的压货记录，未命中时为 undefined。
  const hit = pressures.find(/* pressure 是候选压货记录，按采购单主键字符串比对。 */ pressure => String(pressure.purchaseId) === purchaseId);
  return hit ? hit.advice.floorPrice : '';
};

/** formatCircuitTime 把熔断时间 Unix 秒格式化为可读时间；0 表示未发生，展示「无」。 */
const formatCircuitTime = (unixSeconds: number): string => (unixSeconds > 0 ? formatUnixSeconds(unixSeconds) : '无');

/** formatPolicyStatusLine 拼接单条白名单策略的启停、熔断与只读擦亮状态摘要。 */
const formatPolicyStatusLine = (policy: StaleManagedPolicy): string => {
  // polishText 是策略所属账号自动擦亮状态的只读摘要文案。
  const polishText = policy.polishEnabled
    ? (policy.lastPolishDate !== '' ? `已开启（${policy.lastPolishDate}）` : (policy.lastPolishAt > 0 ? `已开启（${formatUnixSeconds(policy.lastPolishAt)}）` : '已开启（暂无记录）'))
    : '未开启';
  return `状态：${policy.enabled ? '已启用' : '已暂停'}${policy.circuitOpen ? ' · 熔断中' : ''} · 擦亮：${polishText}`;
};

/** validateManagedPolicyForm 校验白名单表单四个输入项，返回空串表示通过，否则返回本地错误文案。 */
const validateManagedPolicyForm = (
  /* purchaseIdRaw 是表单采购单主键字符串。 */ purchaseIdRaw: string,
  /* minPriceRaw 是最低托管价元字符串。 */ minPriceRaw: string,
  /* maxDropRaw 是单次最大降幅基点字符串。 */ maxDropRaw: string,
  /* intervalRaw 是最小间隔天数字符串。 */ intervalRaw: string,
): string => {
  // purchaseId 是数值化后的采购单主键。
  const purchaseId = Number(purchaseIdRaw);
  // minPrice 是数值化后的最低托管价。
  const minPrice = Number(minPriceRaw);
  // maxDrop 是数值化后的单次最大降幅基点。
  const maxDrop = Number(maxDropRaw);
  // intervalDays 是数值化后的最小间隔天数。
  const intervalDays = Number(intervalRaw);
  if (!Number.isInteger(purchaseId) || purchaseId <= 0) return '请选择有效的压货采购单';
  if (minPriceRaw === '' || Number.isNaN(minPrice) || minPrice <= 0) return '最低托管价须大于 0';
  if (!Number.isInteger(maxDrop) || maxDrop < 1 || maxDrop > 500) return '单次最大降幅须为 1–500 整数';
  if (!Number.isInteger(intervalDays) || intervalDays < 1 || intervalDays > 30) return '最小间隔天数须为 1–30 整数';
  return '';
};

/** ManagedFieldProps 描述托管表单单个文本/数字输入字段的属性。 */
interface ManagedFieldProps {
  /** id 是输入框 DOM id，同时供外层 label 的 htmlFor 关联。 */
  id: string;
  /** label 是字段可见说明文字。 */
  label: string;
  /** value 是输入框当前文本值。 */
  value: string;
  /** onChange 在输入文本变化时接收最新字符串值。 */
  onChange: (value: string) => void;
  /** type 是 input 的 type 属性，默认 text。 */
  type?: 'text' | 'number';
  /** inputMode 提示移动端软键盘类型，仅最低托管价使用 decimal。 */
  inputMode?: 'decimal';
  /** min 是数值输入允许的最小值提示。 */
  min?: number;
  /** max 是数值输入允许的最大值提示。 */
  max?: number;
}

/** ManagedField 渲染 label 包裹单个 input 的托管表单项，保持 getByLabelText 可直接定位。 */
function ManagedField(props: ManagedFieldProps) {
  return (
    <label htmlFor={props.id} className={FIELD_LABEL_CLASS}>
      {props.label}
      <input
        id={props.id}
        type={props.type}
        inputMode={props.inputMode}
        min={props.min}
        max={props.max}
        value={props.value}
        onChange={/* event 把输入框最新文本值回传给表单状态 setter。 */ event => props.onChange(event.target.value)}
        className={INPUT_CLASS}
      />
    </label>
  );
}

/**
 * ResaleManagedPanel 管理白名单托管改价：全局开关、白名单 CRUD、暂停单品、熔断人工二次确认复位与单轮手动执行。
 * 没有任何定时器、轮询或自动托管执行；所有写操作与托管单轮执行都由用户显式点击触发。
 */
export function ResaleManagedPanel(props: ResaleManagedPanelProps) {
  // settingsEnabled, circuits, policies, loading, saving, running, error, notice, runResult, toggleEnabled, upsertPolicy, pausePolicy, resetCircuit, runOnce 是托管面板 Hook 暴露的状态与动作。
  const {
    settingsEnabled, circuits, policies, loading, saving, running, error, notice, runResult,
    toggleEnabled, upsertPolicy, pausePolicy, resetCircuit, runOnce,
  } = useManagedRepricePanel();
  // initialPressure 是表单初始默认选中的压货项（取列表第一项），其冻结底价作为最低托管价默认值。
  const initialPressure = props.pressures.length > 0 ? props.pressures[0] : null;
  // formPurchaseId 是白名单表单当前填写的采购单主键字符串；空串表示未选择。
  const [formPurchaseId, setFormPurchaseId] = useState<string>(initialPressure ? String(initialPressure.purchaseId) : '');
  // formMinPrice 是最低托管价输入值，默认取所选压货的 advice.floorPrice（元字符串）。
  const [formMinPrice, setFormMinPrice] = useState<string>(initialPressure ? initialPressure.advice.floorPrice : '');
  // formMaxDropBps 是单次最大降幅基点输入值，默认 '300'（即 3%）。
  const [formMaxDropBps, setFormMaxDropBps] = useState<string>('300');
  // formMinIntervalDays 是最小改价间隔天数输入值，默认 '3'。
  const [formMinIntervalDays, setFormMinIntervalDays] = useState<string>('3');
  // formEnabled 是白名单单品启用复选框值，默认 false（与服务端默认关闭一致）。
  const [formEnabled, setFormEnabled] = useState<boolean>(false);
  // formError 是表单本地校验失败提示；空串表示无本地校验错误。
  const [formError, setFormError] = useState<string>('');
  // confirmingCookieId 是正在展开内联二次确认的账号标识；null 表示当前无待确认复位项。
  const [confirmingCookieId, setConfirmingCookieId] = useState<string | null>(null);

  // 当压货列表异步加载到位且表单尚未选择任何采购单时，补齐第一项的默认采购单与底价，不覆盖用户已编辑内容。
  useEffect(() => /* 仅在表单未选采购单时补齐首个压货默认底价 */ {
    if (formPurchaseId === '' && props.pressures.length > 0) {
      // first 是首个压货项，其冻结底价作为表单最低托管价初值。
      const first = props.pressures[0];
      setFormPurchaseId(String(first.purchaseId));
      setFormMinPrice(first.advice.floorPrice);
    }
  }, [formPurchaseId, props.pressures]);

  // submitPolicy 校验表单输入并调用 upsertPolicy；成功后仅清理本地校验错误，保留用户表单值便于连续调整。
  const submitPolicy = async (): Promise<void> => {
    // minPrice 是去除首尾空白后的最低托管价元字符串。
    const minPrice = formMinPrice.trim();
    // localError 是本地表单校验结果，空串表示校验通过。
    const localError = validateManagedPolicyForm(formPurchaseId, minPrice, formMaxDropBps, formMinIntervalDays);
    setFormError(localError);
    if (localError !== '') return;
    await upsertPolicy({
      purchaseId: Number(formPurchaseId),
      minPrice,
      maxSingleDropBps: Number(formMaxDropBps),
      minIntervalDays: Number(formMinIntervalDays),
      enabled: formEnabled,
    });
  };

  return (
    <AdviceCardShell
      titleId="resale-managed-panel-title"
      title="白名单托管改价面板"
      subtitle="默认关闭、不轮询；单轮最多处理 1 件商品，需手动点击执行。"
      action={(
        <label htmlFor="managed-reprice-enabled" className="flex cursor-pointer items-center gap-2 text-sm font-bold text-slate-700">
          <input
            id="managed-reprice-enabled"
            type="checkbox"
            checked={settingsEnabled}
            disabled={loading || saving}
            onChange={/* event 读取复选框最新状态并触发全局开关写入（失败由 Hook 回滚并提示）。 */ event => void toggleEnabled(event.target.checked)}
            className="h-4 w-4 accent-sky-600"
          />
          <span>开启全局托管改价（默认关闭）</span>
        </label>
      )}
    >
      {loading && <p className={MUTED_TEXT_CLASS}>正在读取托管设置与白名单…</p>}
      {saving && <p className={MUTED_TEXT_CLASS}>正在保存托管设置…</p>}
      <AdviceErrorAlert message={error} />
      {notice !== '' && (
        <p role="status" className="rounded-xl border border-sky-100 bg-sky-50 px-4 py-3 text-xs font-bold text-sky-800">{notice}</p>
      )}

      <div className="space-y-3">
        <AdviceSectionHeading>白名单策略列表</AdviceSectionHeading>
        {!loading && policies.length === 0 && (
          <p className="rounded-2xl border border-dashed border-slate-300 p-4 text-xs text-slate-500">暂无托管白名单策略，可在下方表单添加。</p>
        )}
        {policies.length > 0 && (
          <ul className="space-y-2">
            {policies.map(/* policy 是单条白名单托管策略，渲染为一行策略项。 */ policy => (
              <li key={policy.id} className={`${PANEL_BORDER_CLASS} ${ROW_BETWEEN_CLASS} p-3 text-xs`}>
                <div className="space-y-1">
                  <p className="text-sm font-bold text-slate-900">
                    {policy.title} <span className={`text-xs font-normal ${SUB_TEXT_CLASS}`}>{`#${policy.purchaseId}`}</span>
                  </p>
                  <p className="text-slate-600">{`最低托管价 ${formatYuan(policy.minPrice)} · 冻结底价 ${formatYuan(policy.floorPrice)} · 单次最大降幅 ${formatBasisPoints(policy.maxSingleDropBps)}（${policy.maxSingleDropBps} bps） · 间隔 ${policy.minIntervalDays} 天`}</p>
                  <p className={SUB_TEXT_CLASS}>{formatPolicyStatusLine(policy)}</p>
                </div>
                <div className="flex flex-wrap gap-2">
                  {policy.enabled && (
                    <button
                      type="button"
                      disabled={saving}
                      onClick={/* 点击暂停单品按原参数提交 enabled:false。 */ () => void pausePolicy(policy)}
                      className="rounded-xl bg-gray-100 px-3 py-1.5 font-bold text-gray-700 hover:bg-gray-200 disabled:opacity-50"
                    >
                      暂停单品
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={/* 把该策略现有参数填入下方表单供修改。 */ () => {
                      setFormPurchaseId(String(policy.purchaseId));
                      setFormMinPrice(policy.minPrice);
                      setFormMaxDropBps(String(policy.maxSingleDropBps));
                      setFormMinIntervalDays(String(policy.minIntervalDays));
                      setFormEnabled(policy.enabled);
                      setFormError('');
                    }}
                    className="rounded-xl bg-slate-100 px-3 py-1.5 font-bold text-slate-700 hover:bg-slate-200"
                  >
                    编辑/填入表单
                  </button>
                </div>
              </li>
            ))}
          </ul>
        )}
      </div>

      <div className={`space-y-3 ${PANEL_BORDER_CLASS} bg-slate-50/60 p-4`}>
        <AdviceSectionHeading>加入 / 更新白名单</AdviceSectionHeading>
        <div className="grid gap-3 md:grid-cols-2">
          <label htmlFor="managed-form-pressure" className={FIELD_LABEL_CLASS}>
            选择白名单压货
            <select
              id="managed-form-pressure"
              value={formPurchaseId}
              onChange={/* event 切换压货时同步把最低托管价默认值更新为该压货的冻结底价。 */ event => {
                // nextId 是新选中的采购单主键字符串。
                const nextId = event.target.value;
                setFormPurchaseId(nextId);
                setFormMinPrice(floorPriceForPurchase(props.pressures, nextId));
              }}
              className={INPUT_CLASS}
            >
              {formPurchaseId === '' && <option value="">请选择压货商品</option>}
              {props.pressures.map(/* pressure 是可加入白名单的压货项，渲染为下拉选项。 */ pressure => (
                <option key={pressure.purchaseId} value={String(pressure.purchaseId)}>
                  {`${pressure.title}（#${pressure.purchaseId}）`}
                </option>
              ))}
            </select>
          </label>
          <ManagedField id="managed-form-min-price" label="最低托管价 min_price" value={formMinPrice} onChange={setFormMinPrice} inputMode="decimal" />
          <ManagedField id="managed-form-max-drop" label="单次最大降幅 max_single_drop_bps" value={formMaxDropBps} onChange={setFormMaxDropBps} type="number" min={1} max={500} />
          <ManagedField id="managed-form-interval" label="最小间隔天数 min_interval_days" value={formMinIntervalDays} onChange={setFormMinIntervalDays} type="number" min={1} max={30} />
        </div>
        <label htmlFor="managed-form-enabled" className="flex cursor-pointer items-center gap-2 text-xs font-bold text-slate-700">
          <input
            id="managed-form-enabled"
            type="checkbox"
            checked={formEnabled}
            onChange={/* event 更新白名单单品启用复选框值。 */ event => setFormEnabled(event.target.checked)}
            className="h-4 w-4 accent-sky-600"
          />
          <span>加入后立即启用该单品托管</span>
        </label>
        {formError !== '' && <p className="text-xs font-bold text-red-600">{formError}</p>}
        <button type="button" disabled={saving} onClick={/* 点击提交白名单新增或更新。 */ () => void submitPolicy()} className={DARK_BUTTON_CLASS}>
          保存白名单策略
        </button>
      </div>

      <div className="space-y-3">
        <AdviceSectionHeading>账号熔断记录</AdviceSectionHeading>
        {circuits.length === 0 ? (
          <p className={MUTED_TEXT_CLASS}>暂无账号熔断记录。</p>
        ) : (
          <ul className="space-y-2">
            {circuits.map(/* circuit 是账号级熔断记录，渲染状态、原因与复位入口。 */ circuit => (
              <li key={circuit.cookieId} className={`${PANEL_BORDER_CLASS} p-3 text-xs`}>
                <div className={ROW_BETWEEN_CLASS}>
                  <div className="space-y-1">
                    <p className="font-bold text-slate-900">{`账号 ${circuit.cookieId} · ${circuit.circuitOpen ? '熔断打开中' : '熔断已闭合'}`}</p>
                    <p className="text-slate-600">{`原因：${circuit.reason || '无'}`}</p>
                    <p className={SUB_TEXT_CLASS}>{`熔断时间：${formatCircuitTime(circuit.trippedAt)} · 复位时间：${formatCircuitTime(circuit.resetAt)}`}</p>
                  </div>
                  {circuit.circuitOpen && confirmingCookieId !== circuit.cookieId && (
                    <button
                      type="button"
                      onClick={/* 点击复位熔断只展开内联二次确认，绝不直接发送请求。 */ () => setConfirmingCookieId(circuit.cookieId)}
                      className="rounded-xl bg-amber-50 px-3 py-1.5 font-bold text-amber-800 hover:bg-amber-100"
                    >
                      复位熔断
                    </button>
                  )}
                </div>
                {confirmingCookieId === circuit.cookieId && (
                  <div className="mt-3 flex flex-wrap items-center gap-2 rounded-xl border border-amber-200 bg-amber-50 px-3 py-2">
                    <span className="font-bold text-amber-900">{`确认复位账号 ${circuit.cookieId} 的托管熔断？`}</span>
                    <button
                      type="button"
                      disabled={saving}
                      onClick={/* 只有点击确认复位后才调用复位 API（发送 confirm:true）。 */ () => {
                        setConfirmingCookieId(null);
                        void resetCircuit(circuit.cookieId);
                      }}
                      className="rounded-lg bg-amber-600 px-3 py-1 font-bold text-white hover:bg-amber-700 disabled:opacity-50"
                    >
                      确认复位
                    </button>
                    <button
                      type="button"
                      onClick={/* 点击取消只收起确认区，不发送任何请求。 */ () => setConfirmingCookieId(null)}
                      className="rounded-lg bg-white px-3 py-1 font-bold text-slate-700 hover:bg-slate-100"
                    >
                      取消
                    </button>
                  </div>
                )}
              </li>
            ))}
          </ul>
        )}
      </div>

      <div className="space-y-3 border-t border-slate-100 pt-4">
        <button
          type="button"
          disabled={running || saving}
          onClick={/* 点击执行一轮托管检查，并发与熔断提示由 Hook 处理。 */ () => void runOnce()}
          className={SKY_BUTTON_CLASS}
        >
          {running ? '正在执行托管检查…' : '执行一轮托管检查'}
        </button>
        {runResult && (
          <div className="space-y-1 rounded-2xl bg-slate-50 p-4 text-xs text-slate-700">
            <p>{'状态（status）：'}<span className={CARD_TITLE_TEXT_CLASS}>{runResult.status}</span></p>
            <p>{`原因：${runResult.reason}`}</p>
            <p>{`目标价：${formatYuan(runResult.targetPrice)}`}</p>
            <p>{`熔断：${runResult.circuitTripped ? 'true（已熔断）' : 'false'}`}</p>
          </div>
        )}
      </div>
    </AdviceCardShell>
  );
}
