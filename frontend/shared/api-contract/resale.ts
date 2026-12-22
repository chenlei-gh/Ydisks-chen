// resale 只公开 OpenAPI 生成的转卖台账传输类型；UI 模型属于 resale feature。
import type { components } from './generated/schema';

/** ResalePurchaseTransport 表示生成的采购单响应。 */
export type ResalePurchaseTransport = components['schemas']['ResalePurchase'];
/** ResalePurchaseRequestTransport 表示生成的采购单请求，底价由服务端冻结因此不含底价字段。 */
export type ResalePurchaseRequestTransport = components['schemas']['ResalePurchaseRequest'];
/** ResaleCostSettingsTransport 表示生成的成本参数响应，费率单位为万分比。 */
export type ResaleCostSettingsTransport = components['schemas']['ResaleCostSettings'];
/** ResaleCostSettingsRequestTransport 表示生成的成本参数请求。 */
export type ResaleCostSettingsRequestTransport = components['schemas']['ResaleCostSettingsRequest'];
