/**
 * 转卖对账 UI 领域类型与标签。
 * 本文件只放纯类型与常量，不导入任何传输层契约；snake_case 传输对象到这里的 camelCase 转换统一在 reconcileApi.ts 完成。
 * 对账待办只读本地订单事实，金额沿用服务端给出的元字符串，前端不做任何换算。
 */

/** ResaleReconcileCaseType 是对账待办类别：成交入账待核对或退款退货待核对，决定面板徽标与可用操作。 */
export type ResaleReconcileCaseType = 'auto_sale_review' | 'return_reconcile';

/** ResaleReconcileCaseStatus 是对账待办的当前处理状态；pending 表示仍待人工处理。 */
export type ResaleReconcileCaseStatus = 'pending' | 'resolved' | 'dismissed';

/** ResaleReconcileStatusFilter 是列表查询的状态筛选；all 表示不分状态全部返回，其余只返回对应状态。 */
export type ResaleReconcileStatusFilter = ResaleReconcileCaseStatus | 'all';

/** ResaleReconcileCase 是单条对账待办的 UI 模型；由传输对象转换而来，金额保持元字符串。 */
export interface ResaleReconcileCase {
  /** id 是待办主键，结案与忽略请求以此定位记录。 */
  id: number;
  /** caseType 是待办类别，决定徽标文案与是否提供按单预填退货入口。 */
  caseType: ResaleReconcileCaseType;
  /** orderId 是关联订单标识，供人工核对与写入退货说明。 */
  orderId: string;
  /** cookieId 是关联账号标识，仅用于展示，不含任何凭证。 */
  cookieId: string;
  /** itemId 是关联商品标识，供人工核对。 */
  itemId: string;
  /** purchaseId 是关联采购单主键；歧义或未知时为 0，只在大于 0 时用于自动切换采购单。 */
  purchaseId: number;
  /** saleId 是关联销售单主键；预填卖出退货时直接写入退货草稿，为 0 时由使用者手动选择。 */
  saleId: number;
  /** orderStatus 是订单在本地事实中的状态原文，供人工核对。 */
  orderStatus: string;
  /** amount 是订单金额，单位为元的两位小数字符串；只用于展示，预填退货时不得写入退款金额。 */
  amount: string;
  /** reason 是服务端生成该待办的原因说明，供人工判断如何处理。 */
  reason: string;
  /** status 是当前处理状态；面板只展示 pending 项。 */
  status: ResaleReconcileCaseStatus;
  /** createdAt 是待办创建时间（Unix 秒）。 */
  createdAt: number;
  /** updatedAt 是待办最近更新时间（Unix 秒）。 */
  updatedAt: number;
}

/** ResaleDraftPricingSummary 是单张上架草稿的生效价汇总 UI 模型；全部金额为元字符串而非整数分。 */
export interface ResaleDraftPricingSummary {
  /** draftId 是上架草稿主键，作为汇总表的键。 */
  draftId: number;
  /** originalPrice 是草稿原始价格，单位为元的字符串。 */
  originalPrice: string;
  /** effectivePrice 是草稿当前平台生效价，单位为元的字符串；可直接展示，不得按分再次换算。 */
  effectivePrice: string;
  /** repriceCount 是该草稿累计改价次数。 */
  repriceCount: number;
  /** uncertainCount 是该草稿生效价不确定的记录条数；大于 0 表示生效价仅供参考。 */
  uncertainCount: number;
}

/** RESALE_RECONCILE_CASE_TYPE_LABELS 把待办类别映射为面板徽标文案；未知类别不在此表内，由调用方回落到原文。 */
export const RESALE_RECONCILE_CASE_TYPE_LABELS: Record<ResaleReconcileCaseType, string> = {
  auto_sale_review: '成交入账待核对',
  return_reconcile: '退款退货待核对',
};

/** reconcileCaseTypeLabel 返回待办类别的中文徽标文案；未知类别原样返回类别字符串，绝不猜测成任一已知类别。 */
export const reconcileCaseTypeLabel = (caseType: string): string => {
  // label 是类别表中登记的中文文案；未登记时为 undefined。
  const label = (RESALE_RECONCILE_CASE_TYPE_LABELS as Record<string, string>)[caseType];
  return label ?? caseType;
};
