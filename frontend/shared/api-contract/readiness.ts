// readiness 只公开 OpenAPI 生成的开卖就绪自检传输类型；UI 模型属于 readiness feature。
import type { components } from './generated/schema';

/** ReadinessCheckItemTransport 表示生成的单项自检结论；status 为 not_run 时只能由显式动作端点触发。 */
export type ReadinessCheckItemTransport = components['schemas']['ReadinessCheckItem'];
/** ReadinessSnapshotResponseTransport 表示生成的自检快照响应；读取快照不重跑任何检查，零平台请求、零 token、零外部副作用。 */
export type ReadinessSnapshotResponseTransport = components['schemas']['ReadinessSnapshotResponse'];
/** ReadinessCheckRunRequestTransport 表示生成的显式深度检测请求；keys 为空数组或含未知 key 一律 400。 */
export type ReadinessCheckRunRequestTransport = components['schemas']['ReadinessCheckRunRequest'];
/** ReadinessCheckRunResponseTransport 表示生成的显式深度检测响应；单项失败写进该项 status，不整体翻成错误状态。 */
export type ReadinessCheckRunResponseTransport = components['schemas']['ReadinessCheckRunResponse'];
/** ReadinessDraftRequestTransport 表示生成的 AI 草拟请求；主营品类由使用者输入，本地聚合只能作预填。 */
export type ReadinessDraftRequestTransport = components['schemas']['ReadinessDraftRequest'];
/** ReadinessDraftKeywordTransport 表示生成的一条草拟关键词回复建议。 */
export type ReadinessDraftKeywordTransport = components['schemas']['ReadinessDraftKeyword'];
/** ReadinessDraftDeliveryTemplateTransport 表示生成的一套草拟发货模板建议。 */
export type ReadinessDraftDeliveryTemplateTransport = components['schemas']['ReadinessDraftDeliveryTemplate'];
/** ReadinessDraftResponseTransport 表示生成的草拟响应；只返回建议不写入配置，existing_* 非空时前端必须强制显式确认覆盖。 */
export type ReadinessDraftResponseTransport = components['schemas']['ReadinessDraftResponse'];
