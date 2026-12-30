// orders 只公开 OpenAPI 生成的订单传输类型；订单 UI 模型属于 orders feature。
import type { components } from './generated/schema';

/** OrderTransport 表示生成的订单行。 */
export type OrderTransport = components['schemas']['OrderDTO'];
/** OrderRefreshTransport 表示生成的订单刷新结果。 */
export type OrderRefreshTransport = components['schemas']['OrderRefreshResponse'];

/** OrderDeliveredCardsTransport 表示生成的订单已发卡密响应。 */
export type OrderDeliveredCardsTransport = components['schemas']['OrderDeliveredCardsResponse'];

/**
 * ShippingLabelOCRRequestTransport 表示生成的面单识别请求。
 * 只接受图片库主键，不接收运单号或承运商；至少一张，具体上限与去重由应用层校验。
 */
export type ShippingLabelOCRRequestTransport = components['schemas']['ResaleShippingLabelOCRRequest'];
/**
 * ShippingLabelOCRResponseTransport 表示生成的面单识别建议响应。
 * is_suggestion 恒为 true：识别结果只回填前端表单草稿，提交仍走既有订单更新端点。
 */
export type ShippingLabelOCRResponseTransport = components['schemas']['ResaleShippingLabelOCRResponse'];
