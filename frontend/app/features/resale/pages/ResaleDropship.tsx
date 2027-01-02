import { ExternalLink, RefreshCw, ShieldAlert, Truck } from 'lucide-react';
import React, { useState } from 'react';
import { PageHeader } from '../../../../shared/ui/PageHeader';
import StatusNotice, { type StatusNoticeState } from '../../../../shared/ui/StatusNotice';
import { useResaleDropship } from '../sourcingHooks';
import {
  canRegisterUpstreamOrder,
  DROPSHIP_TASK_STATUS_LABELS,
  dropshipTaskStatusLabel,
  formatCents,
  REVIEW_TARGET_LABELS,
  reviewTargetsForStatus,
  type DropshipReviewTarget,
  type DropshipStatusFilter,
  type ResaleDropshipTask,
} from '../sourcingTypes';

/** FIELD_INPUT_CLASS 是直发弹窗输入框统一样式。 */
const FIELD_INPUT_CLASS = 'mt-1 w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm text-slate-800 outline-none focus:border-brand';
/** SECONDARY_BUTTON_CLASS 是次级按钮统一样式。 */
const SECONDARY_BUTTON_CLASS = 'inline-flex items-center gap-1.5 rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs font-bold text-slate-700 transition hover:bg-slate-50 disabled:opacity-50';

/** RegisterOrderDialogProps 描述登记上游采购单号弹窗的输入属性。 */
interface RegisterOrderDialogProps {
  /** task 是正在登记的目标任务（仅 pending_purchase 状态打开）。 */
  task: ResaleDropshipTask;
  /** saving 表示登记请求是否在飞。 */
  saving: boolean;
  /** serverError 是最近一次提交失败的服务端错误文案（含 409 冲突说明）。 */
  serverError: string;
  /** onClose 关闭弹窗并丢弃未提交输入。 */
  onClose: () => void;
  /** onSubmit 提交上游单号与备注并返回是否成功；失败时弹窗保留输入。 */
  onSubmit: (taskId: number, orderId: string, note: string) => Promise<boolean>;
}

/** RegisterOrderDialog 人工登记上游 1688 等平台的采购单号；绝不触发任何自动下单或扣款。 */
const RegisterOrderDialog: React.FC<RegisterOrderDialogProps> = ({ task, saving, serverError, onClose, onSubmit }) => {
  // orderId 是人工在上游平台下单后拿到的采购单号。
  const [orderId, setOrderId] = useState(task.upstreamOrderId || '');
  // note 是可选备注。
  const [note, setNote] = useState('');
  // localError 保存单号为空时的本地校验提示。
  const [localError, setLocalError] = useState('');

  // handleSubmit 本地校验单号非空后提交；只有后端确认成功才关闭弹窗。
  const handleSubmit = async (): Promise<void> => {
    if (orderId.trim() === '') {
      setLocalError('请填写上游采购单号');
      return;
    }
    setLocalError('');
    // ok 表示登记是否成功；409 冲突等失败返回 false 并保留弹窗与输入。
    const ok = await onSubmit(task.id, orderId.trim(), note.trim());
    if (ok) onClose();
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/40 p-4" role="dialog" aria-modal="true" aria-label="登记上游采购单号">
      <div className="w-full max-w-md rounded-2xl bg-white p-6 shadow-xl">
        <h3 className="text-lg font-extrabold text-slate-900">登记上游采购单号</h3>
        <p className="mt-1 text-xs text-slate-500">闲鱼订单：{task.orderId} · 仅作人工台账记录，不会向上游平台发起下单。</p>
        <label className="mt-4 block text-xs font-bold text-slate-600">
          <span>上游采购单号（必填）</span>
          <input aria-label="上游采购单号" className={FIELD_INPUT_CLASS} value={orderId} onChange={/* 更新上游单号输入。 */ e => setOrderId(e.target.value)} placeholder="输入已下单的上游订单号" />
        </label>
        <label className="mt-3 block text-xs font-bold text-slate-600">
          <span>备注（选填）</span>
          <input aria-label="登记备注" className={FIELD_INPUT_CLASS} value={note} onChange={/* 更新备注输入。 */ e => setNote(e.target.value)} />
        </label>
        {(localError || serverError) && <p role="alert" className="mt-3 text-xs font-bold text-rose-600">{localError || serverError}</p>}
        <div className="mt-6 flex justify-end gap-2">
          <button type="button" className={SECONDARY_BUTTON_CLASS} onClick={/* 取消登记并关闭弹窗。 */ onClose}>取消</button>
          <button
            type="button"
            disabled={saving}
            onClick={/* 提交上游采购单号登记。 */ () => { void handleSubmit(); }}
            className="rounded-xl bg-brand px-4 py-2 text-xs font-bold text-white disabled:opacity-50"
          >
            {saving ? '提交中…' : '确认登记'}
          </button>
        </div>
      </div>
    </div>
  );
};

/** ReviewTaskDialogProps 描述人工核查/取消/恢复弹窗的输入属性。 */
interface ReviewTaskDialogProps {
  /** task 是正在核查的任务。 */
  task: ResaleDropshipTask;
  /** saving 表示核查请求是否在飞。 */
  saving: boolean;
  /** serverError 是最近一次提交失败原因（含 409 状态机冲突）。 */
  serverError: string;
  /** onClose 关闭弹窗。 */
  onClose: () => void;
  /** onSubmit 提交目标状态与原因并返回是否成功；失败保留弹窗与原因输入。 */
  onSubmit: (taskId: number, target: DropshipReviewTarget, reason: string) => Promise<boolean>;
}

/** ReviewTaskDialog 按当前状态允许的合法迁移渲染目标选项，强制填写非空原因。 */
const ReviewTaskDialog: React.FC<ReviewTaskDialogProps> = ({ task, saving, serverError, onClose, onSubmit }) => {
  // targets 是当前任务状态允许的核查目标列表。
  const targets = reviewTargetsForStatus(task.status);
  // target 是用户当前选中的核查目标状态。
  const [target, setTarget] = useState<DropshipReviewTarget>(targets[0] ?? 'needs_review');
  // reason 是必填的操作原因说明。
  const [reason, setReason] = useState('');
  // localError 保存原因必填校验提示。
  const [localError, setLocalError] = useState('');

  // handleSubmit 校验原因非空后提交核查请求。
  const handleSubmit = async (): Promise<void> => {
    if (reason.trim() === '') {
      setLocalError('请填写操作原因');
      return;
    }
    setLocalError('');
    // ok 表示核查是否成功。
    const ok = await onSubmit(task.id, target, reason.trim());
    if (ok) onClose();
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/40 p-4" role="dialog" aria-modal="true" aria-label="核查任务">
      <div className="w-full max-w-md rounded-2xl bg-white p-6 shadow-xl">
        <h3 className="text-lg font-extrabold text-slate-900">任务核查与流转</h3>
        <p className="mt-1 text-xs text-slate-500">当前状态：{dropshipTaskStatusLabel(task.status)}</p>
        {targets.length === 0 ? (
          <p className="mt-4 text-sm text-slate-600">该任务处于终态，不能继续变更状态。</p>
        ) : (
          <>
            <label className="mt-4 block text-xs font-bold text-slate-600">
              <span>目标操作</span>
              <select aria-label="核查目标操作" className={FIELD_INPUT_CLASS} value={target} onChange={/* 切换核查目标状态。 */ e => setTarget(e.target.value as DropshipReviewTarget)}>
                {targets.map(/* renderTargetOption 渲染一个允许的核查目标选项。 */ option => (
                  <option key={option} value={option}>{REVIEW_TARGET_LABELS[option]}</option>
                ))}
              </select>
            </label>
            <label className="mt-3 block text-xs font-bold text-slate-600">
              <span>原因说明（必填）</span>
              <textarea aria-label="操作原因" className={FIELD_INPUT_CLASS} rows={3} value={reason} onChange={/* 更新原因输入。 */ e => setReason(e.target.value)} placeholder="例如：上游涨价 / 缺货 / SKU 不一致" />
            </label>
          </>
        )}
        {(localError || serverError) && <p role="alert" className="mt-3 text-xs font-bold text-rose-600">{localError || serverError}</p>}
        <div className="mt-6 flex justify-end gap-2">
          <button type="button" className={SECONDARY_BUTTON_CLASS} onClick={/* 关闭核查弹窗。 */ onClose}>关闭</button>
          {targets.length > 0 && (
            <button
              type="button"
              disabled={saving}
              onClick={/* 提交人工核查流转请求。 */ () => { void handleSubmit(); }}
              className="rounded-xl bg-brand px-4 py-2 text-xs font-bold text-white disabled:opacity-50"
            >
              {saving ? '提交中…' : '确认提交'}
            </button>
          )}
        </div>
      </div>
    </div>
  );
};

/**
 * ResaleDropship 是厂家直发待采购队列页面（Phase 2）。
 * 列表只渲染脱敏收件信息；完整收件详情必须由用户点击后单独拉取并展示安全审计提示，关闭即销毁。
 * 本页面不提供自动下单、自动扣款、上游运单回填或闲鱼实物物流发货按钮。
 */
const ResaleDropship: React.FC = () => {
  // state 是直发队列 Hook 的全部状态与动作。
  const state = useResaleDropship();
  // notice 保存同步结果或操作成功的页内提示。
  const [notice, setNotice] = useState<StatusNoticeState | null>(null);
  // registeringTask 是当前打开登记单号弹窗的任务；null 表示未打开。
  const [registeringTask, setRegisteringTask] = useState<ResaleDropshipTask | null>(null);
  // reviewingTask 是当前打开核查弹窗的任务；null 表示未打开。
  const [reviewingTask, setReviewingTask] = useState<ResaleDropshipTask | null>(null);

  // handleSync 触发本地订单同步并在成功时展示计数。
  const handleSync = async (): Promise<void> => {
    // result 是同步返回的扫描、新建与跳过计数。
    const result = await state.syncFromLocalOrders();
    if (result) {
      setNotice({
        message: `本地订单同步完成：扫描 ${result.scannedCount} 单，新建入队 ${result.createdCount} 单，跳过 ${result.skippedCount} 单（未访问任何上游平台）。`,
        tone: 'success',
      });
    }
  };

  // handleRegister 包装上游单号登记提交并在成功时给出提示。
  const handleRegister = async (taskId: number, orderId: string, note: string): Promise<boolean> => {
    // ok 表示登记是否成功。
    const ok = await state.registerUpstream(taskId, orderId, note || undefined);
    if (ok) setNotice({ message: '已登记上游采购单号，任务进入「已登记上游单号」状态。', tone: 'success' });
    return ok;
  };

  // handleReview 包装核查状态提交并在成功时给出提示。
  const handleReview = async (taskId: number, target: DropshipReviewTarget, reason: string): Promise<boolean> => {
    // ok 表示核查写入是否成功。
    const ok = await state.reviewTask(taskId, target, reason);
    if (ok) setNotice({ message: `任务已执行「${REVIEW_TARGET_LABELS[target]}」。`, tone: 'success' });
    return ok;
  };

  return (
    <div className="space-y-6">
      <PageHeader title="直发待采购" description="Phase 2：厂家直发人工采购台账。买家付款后在此核对订单、前往上游下单并登记上游采购单号。">
        <button type="button" className={SECONDARY_BUTTON_CLASS} disabled={state.loading} onClick={/* 手动刷新脱敏任务列表。 */ state.reload}>
          <RefreshCw className="h-3.5 w-3.5" /> 刷新列表
        </button>
        <button
          type="button"
          disabled={state.syncing}
          onClick={/* 触发一次本地已付款订单幂等同步。 */ () => { void handleSync(); }}
          className="inline-flex items-center gap-1.5 rounded-xl bg-brand px-4 py-2 text-xs font-bold text-white shadow-brand-active disabled:opacity-50"
        >
          <Truck className="h-3.5 w-3.5" /> {state.syncing ? '同步中…' : '从本地订单同步'}
        </button>
      </PageHeader>

      <section className="rounded-2xl border border-amber-200 bg-amber-50/80 p-5 text-sm text-amber-900">
        <div className="flex items-start gap-3">
          <ShieldAlert className="mt-0.5 h-5 w-5 shrink-0 text-amber-600" />
          <div className="space-y-1 text-xs leading-relaxed">
            <p className="font-extrabold text-sm">安全边界：人工下单、人工核对、不碰资金</p>
            <p>1. 本系统绝不自动向上游平台下单、绝不自动扣款；请人工点击上游链接核对价格、库存与 SKU 后自行下单。</p>
            <p>2. Phase 3（上游运单自动回填、闲鱼真实物流发货接口）尚未开放；「上游已发货（预留）」「闲鱼已发货（预留）」仅为后续状态预留展示。</p>
            <p>3. 物理发货门禁仍然生效：未具备真实物流单号的实物订单不会被自动确认发货。</p>
          </div>
        </div>
      </section>

      {state.error && !reviewingTask && !registeringTask && (
        <div role="alert" className="rounded-xl border border-rose-200 bg-rose-50 px-4 py-3 text-sm text-rose-700">{state.error}</div>
      )}
      {notice && <StatusNotice message={notice.message} tone={notice.tone} onDismiss={/* 关闭同步或操作成功提示。 */ () => setNotice(null)} />}

      <section className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-slate-200/80 bg-white px-5 py-4">
        <label className="text-xs font-bold text-slate-600">
          <span className="mr-2">任务状态筛选</span>
          <select aria-label="任务状态筛选" className="rounded-lg border border-slate-200 px-2.5 py-1.5 text-xs" value={state.statusFilter} onChange={/* 切换任务状态筛选并清空详情。 */ e => state.setStatusFilter(e.target.value as DropshipStatusFilter)}>
            <option value="all">全部状态</option>
            {Object.entries(DROPSHIP_TASK_STATUS_LABELS).map(([key, label]) => /* 渲染任务状态筛选选项。 */ (
              <option key={key} value={key}>{label}</option>
            ))}
          </select>
        </label>
        <span className="text-xs text-slate-500">共 {state.tasks.length} 条脱敏任务</span>
      </section>

      {state.loading && <p className="text-sm text-slate-500">正在加载直发任务…</p>}
      {!state.loading && state.tasks.length === 0 && (
        <div className="rounded-2xl border border-dashed border-slate-300 bg-white/60 p-8 text-center text-sm text-slate-500">
          暂无匹配的直发任务。请先在「货源导入」绑定直发商品，再点击「从本地订单同步」。
        </div>
      )}

      <div className="space-y-4">
        {state.tasks.map(/* renderTaskCard 渲染单条脱敏直发任务卡片。 */ task => {
          // offerUrl 是关联货源的上游商品链接（存在时提供人工跳转入口）。
          const offerUrl = state.offers.find(/* findOffer 按主键匹配任务关联的货源。 */ offer => offer.id === task.offerId)?.sourceUrl;
          // reviewTargets 是当前状态允许的核查目标列表。
          const reviewTargets = reviewTargetsForStatus(task.status);
          return (
            <article key={task.id} className="rounded-2xl border border-slate-200/80 bg-white p-5 shadow-sm">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="rounded-full bg-slate-100 px-2.5 py-0.5 text-xs font-bold text-slate-700">{dropshipTaskStatusLabel(task.status)}</span>
                  <span className="text-xs text-slate-500">订单号：{task.orderId}</span>
                  <span className="text-xs text-slate-400">订单状态：{task.orderStatus || '-'}</span>
                </div>
                {offerUrl && (
                  <a href={offerUrl} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1 text-xs font-bold text-brand hover:underline">
                    <ExternalLink className="h-3.5 w-3.5" /> 去上游下单（人工）
                  </a>
                )}
              </div>
              <div className="mt-3 grid gap-3 text-xs text-slate-600 md:grid-cols-4">
                <div>
                  <p className="text-slate-400">商品与规格</p>
                  <p className="mt-0.5 font-bold text-slate-800">{task.itemId}{task.skuLabel ? ` · ${task.skuLabel}` : ''}</p>
                </div>
                <div>
                  <p className="text-slate-400">售价 / 成本+运费 / 预估毛利</p>
                  <p className="mt-0.5 font-bold text-slate-800">
                    ¥{formatCents(task.salePriceCents)} / ¥{formatCents(task.costCents + task.shippingCents)} /{' '}
                    <span className={task.estimatedProfitCents < 0 ? 'text-rose-600' : 'text-emerald-700'}>¥{formatCents(task.estimatedProfitCents)}</span>
                  </p>
                </div>
                <div>
                  <p className="text-slate-400">收件信息（脱敏）</p>
                  <p className="mt-0.5 font-bold text-slate-800">{task.receiverNameMasked} · {task.receiverPhoneMasked} · {task.receiverRegion}</p>
                </div>
                <div>
                  <p className="text-slate-400">上游采购单号</p>
                  <p className="mt-0.5 font-bold text-slate-800">{task.upstreamOrderId || '尚未登记'}</p>
                </div>
              </div>
              {task.reviewReason && <p className="mt-2 text-xs text-amber-700">说明：{task.reviewReason}</p>}
              {task.trackingNo && <p className="mt-2 text-xs text-slate-500">本地已记录物流：{task.carrier} {task.trackingNo}</p>}
              <div className="mt-4 flex flex-wrap items-center gap-2 border-t border-slate-100 pt-3">
                <button type="button" className={SECONDARY_BUTTON_CLASS} onClick={/* 显式点击查看收件明文详情并触发审计记录。 */ () => state.openDetail(task.id)}>
                  查看收件详情
                </button>
                {canRegisterUpstreamOrder(task.status) && (
                  <button
                    type="button"
                    className={SECONDARY_BUTTON_CLASS}
                    onClick={/* 打开当前待采购任务的登记上游单号弹窗。 */ () => setRegisteringTask(task)}
                  >
                    登记上游单号
                  </button>
                )}
                {reviewTargets.length > 0 && (
                  <button
                    type="button"
                    className={SECONDARY_BUTTON_CLASS}
                    onClick={/* 打开当前任务的核查与流转弹窗。 */ () => setReviewingTask(task)}
                  >
                    核查 / 取消 / 恢复
                  </button>
                )}
              </div>
            </article>
          );
        })}
      </div>

      {state.detailTaskId !== null && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/40 p-4" role="dialog" aria-modal="true" aria-label="收件详情">
          <div className="w-full max-w-lg rounded-2xl bg-white p-6 shadow-xl">
            <h3 className="text-lg font-extrabold text-slate-900">收件详情（人工下单专用）</h3>
            <p className="mt-1 text-xs font-bold text-amber-700">本次查看已记录安全审计；关闭弹窗或切换任务后立即从页面清除。</p>
            {state.detailLoading && <p className="mt-4 text-sm text-slate-500">正在读取收件详情…</p>}
            {state.detailError && <p role="alert" className="mt-4 text-xs font-bold text-rose-600">{state.detailError}</p>}
            {state.detail && !state.detailLoading && (
              <dl className="mt-4 space-y-2 text-sm text-slate-800">
                <div className="flex justify-between gap-4 border-b border-slate-100 pb-2">
                  <dt className="text-slate-500">收件人</dt>
                  <dd className="font-bold">{state.detail.receiverName}</dd>
                </div>
                <div className="flex justify-between gap-4 border-b border-slate-100 pb-2">
                  <dt className="text-slate-500">联系电话</dt>
                  <dd className="font-bold">{state.detail.receiverPhone}</dd>
                </div>
                <div className="flex justify-between gap-4 border-b border-slate-100 pb-2">
                  <dt className="text-slate-500">所在城市</dt>
                  <dd>{state.detail.receiverCity || '-'}</dd>
                </div>
                <div className="flex justify-between gap-4">
                  <dt className="shrink-0 text-slate-500">详细地址</dt>
                  <dd className="text-right font-bold">{state.detail.receiverAddress}</dd>
                </div>
              </dl>
            )}
            <div className="mt-6 flex justify-end">
              <button type="button" className={SECONDARY_BUTTON_CLASS} onClick={/* 关闭详情并立即从状态中清除明文。 */ state.closeDetail}>
                关闭并清除
              </button>
            </div>
          </div>
        </div>
      )}

      {registeringTask && (
        <RegisterOrderDialog
          key={`reg-${registeringTask.id}`}
          task={registeringTask}
          saving={state.processingId === registeringTask.id}
          serverError={state.error}
          onClose={/* 关闭登记弹窗并清除全局写入错误。 */ () => { state.clearError(); setRegisteringTask(null); }}
          onSubmit={handleRegister}
        />
      )}

      {reviewingTask && (
        <ReviewTaskDialog
          key={`rev-${reviewingTask.id}`}
          task={reviewingTask}
          saving={state.processingId === reviewingTask.id}
          serverError={state.error}
          onClose={/* 关闭核查弹窗并清除全局写入错误。 */ () => { state.clearError(); setReviewingTask(null); }}
          onSubmit={handleReview}
        />
      )}
    </div>
  );
};

export default ResaleDropship;
