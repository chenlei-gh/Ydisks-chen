import type { RequestControlOptions } from '../../../shared/http/client';
import {
  contractClient,
  runContractRequest,
  type ResaleDraftPricingSummaryResponseTransport,
  type ResaleReconcileCaseResponseTransport,
} from './api';
import type {
  ResaleDraftPricingSummary,
  ResaleReconcileCase,
  ResaleReconcileCaseStatus,
  ResaleReconcileCaseType,
  ResaleReconcileStatusFilter,
} from './reconcileTypes';

/** toReconcileCaseStatus 把服务端状态收敛到受支持的三种取值；未知取值保守归为 pending，避免把待办误标为已处理。 */
const toReconcileCaseStatus = (raw: string): ResaleReconcileCaseStatus => {
  if (raw === 'resolved' || raw === 'dismissed') return raw;
  return 'pending';
};

/** toReconcileCaseType 把服务端类别收敛到受支持的两种取值；未知取值保守归为成交入账待核对，不提供预填退货入口。 */
const toReconcileCaseType = (raw: string): ResaleReconcileCaseType => (raw === 'return_reconcile' ? 'return_reconcile' : 'auto_sale_review');

/** toReconcileCase 把对账待办传输对象转换为 UI 模型；金额保持元字符串，未知状态与类别按保守取值收敛。 */
export const toReconcileCase = (dto: ResaleReconcileCaseResponseTransport): ResaleReconcileCase => ({
  id: dto.id,
  caseType: toReconcileCaseType(dto.case_type),
  orderId: dto.order_id,
  cookieId: dto.cookie_id,
  itemId: dto.item_id,
  purchaseId: dto.purchase_id,
  saleId: dto.sale_id,
  orderStatus: dto.order_status,
  amount: dto.amount,
  reason: dto.reason,
  status: toReconcileCaseStatus(dto.status),
  createdAt: dto.created_at,
  updatedAt: dto.updated_at,
});

/** toDraftPricingSummary 把草稿生效价汇总传输对象转换为 UI 模型；全部金额保持元字符串不换算。 */
export const toDraftPricingSummary = (dto: ResaleDraftPricingSummaryResponseTransport): ResaleDraftPricingSummary => ({
  draftId: dto.draft_id,
  originalPrice: dto.original_price,
  effectivePrice: dto.effective_price,
  repriceCount: dto.reprice_count,
  uncertainCount: dto.uncertain_count,
});

/** fetchResaleReconcileSettings 读取自动对账开关；只返回布尔值，调用方无需接触传输对象。 */
export const fetchResaleReconcileSettings = async (options?: RequestControlOptions): Promise<boolean> => {
  // response 是服务端返回的开关状态传输对象。
  const response = await runContractRequest(
    /* signal 控制本次开关读取的取消与超时。 */ signal => contractClient.GET('/api/v1/resale/reconcile/settings', { signal }),
    options,
  );
  return response.enabled;
};

/** updateResaleReconcileSettings 写入自动对账开关并返回服务端确认后的最新值；只写设置不回溯历史订单。 */
export const updateResaleReconcileSettings = async (enabled: boolean, options?: RequestControlOptions): Promise<boolean> => {
  // request 是开关写入请求体；只携带目标布尔值。
  const request = { enabled };
  // response 是服务端返回的开关状态传输对象。
  const response = await runContractRequest(
    /* signal 控制本次开关写入的取消与超时。 */ signal => contractClient.PUT('/api/v1/resale/reconcile/settings', { body: request, signal }),
    options,
  );
  return response.enabled;
};

/** fetchResaleReconcileCases 按状态筛选读取对账待办；服务端返回裸数组，缺省筛选为 pending。 */
export const fetchResaleReconcileCases = async (
  status: ResaleReconcileStatusFilter = 'pending',
  options?: RequestControlOptions,
): Promise<ResaleReconcileCase[]> => {
  // response 是服务端返回的待办传输对象数组；契约保证成功响应为裸数组。
  const response = await runContractRequest(
    /* signal 控制本次待办列表读取的取消与超时。 */ signal => contractClient.GET('/api/v1/resale/reconcile/cases', { params: { query: { status } }, signal }),
    options,
  );
  return (Array.isArray(response) ? response : []).map(toReconcileCase);
};

/** updateResaleReconcileCaseStatus 人工结案或忽略一条对账待办，并返回更新后的待办 UI 模型。 */
export const updateResaleReconcileCaseStatus = async (
  caseId: number,
  status: 'resolved' | 'dismissed',
  options?: RequestControlOptions,
): Promise<ResaleReconcileCase> => {
  // request 是状态更新请求体；只允许 resolved 或 dismissed，由调用方类型约束保证。
  const request = { status };
  // response 是服务端返回的更新后待办传输对象。
  const response = await runContractRequest(
    /* signal 控制本次状态更新的取消与超时。 */ signal => contractClient.PUT('/api/v1/resale/reconcile/cases/{case_id}/status', {
      params: { path: { case_id: caseId } },
      body: request,
      signal,
    }),
    options,
  );
  return toReconcileCase(response);
};

/** fetchResaleDraftPricingSummaries 读取全部草稿的生效价汇总；服务端返回裸数组，非数组时归为空数组。 */
export const fetchResaleDraftPricingSummaries = async (options?: RequestControlOptions): Promise<ResaleDraftPricingSummary[]> => {
  // response 是服务端返回的草稿生效价汇总传输对象数组。
  const response = await runContractRequest(
    /* signal 控制本次生效价汇总读取的取消与超时。 */ signal => contractClient.GET('/api/v1/resale/drafts/pricing-summary', { signal }),
    options,
  );
  return (Array.isArray(response) ? response : []).map(toDraftPricingSummary);
};
