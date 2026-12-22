import { contractClient, runContractRequest } from '../../../shared/api-contract/client';
import type {
  ResaleCostSettingsRequestTransport,
  ResaleCostSettingsTransport,
  ResalePurchaseRequestTransport,
  ResalePurchaseTransport,
} from '../../../shared/api-contract/resale';
import type { RequestControlOptions } from '../../../shared/http/client';
import type { ResaleCostSettings, ResaleCostSettingsDraft, ResalePurchase, ResalePurchaseDraft, ResalePurchaseStatus } from './types';

/** toPurchase 把采购单传输对象转换为 UI 模型；金额保持服务端给出的元字符串，避免前端二次换算引入误差。 */
export const toPurchase = (dto: ResalePurchaseTransport): ResalePurchase => ({
  id: dto.id,
  sourceItemId: dto.source_item_id,
  sourceUrl: dto.source_url,
  title: dto.title,
  category: dto.category,
  conditionNote: dto.condition_note,
  accessories: dto.accessories,
  buyPrice: dto.buy_price,
  buyShipping: dto.buy_shipping,
  sellShipping: dto.sell_shipping,
  targetProfit: dto.target_profit,
  expectedPrice: dto.expected_price,
  floorPrice: dto.floor_price,
  status: dto.status,
  listedCookieId: dto.listed_cookie_id,
  listedItemId: dto.listed_item_id,
  boughtAt: dto.bought_at,
  createdAt: dto.created_at,
  updatedAt: dto.updated_at,
});

/** toCostSettings 把成本参数传输对象转换为 UI 模型；费率保持万分比整数，由页面负责展示换算。 */
export const toCostSettings = (dto: ResaleCostSettingsTransport): ResaleCostSettings => ({
  platformFeeBps: dto.platform_fee_bps,
  returnLossBps: dto.return_loss_bps,
  defaultSellShipping: dto.default_sell_shipping,
  defaultTargetProfit: dto.default_target_profit,
  updatedAt: dto.updated_at,
});

/** toPurchaseRequest 把编辑草稿转换为契约请求体；空状态回落到待验货，底价字段因服务端冻结而不提交。 */
const toPurchaseRequest = (draft: ResalePurchaseDraft): ResalePurchaseRequestTransport => ({
  source_item_id: draft.sourceItemId,
  source_url: draft.sourceUrl,
  title: draft.title,
  category: draft.category,
  condition_note: draft.conditionNote,
  accessories: draft.accessories,
  buy_price: draft.buyPrice,
  buy_shipping: draft.buyShipping,
  sell_shipping: draft.sellShipping,
  target_profit: draft.targetProfit,
  expected_price: draft.expectedPrice,
  status: draft.status === '' ? 'pending_inspect' : draft.status,
  listed_cookie_id: draft.listedCookieId,
  listed_item_id: draft.listedItemId,
  bought_at: draft.boughtAt,
});

/** toCostSettingsRequest 把成本参数草稿转换为契约请求体；归属用户由会话决定，因此不提交用户标识。 */
const toCostSettingsRequest = (draft: ResaleCostSettingsDraft): ResaleCostSettingsRequestTransport => ({
  platform_fee_bps: draft.platformFeeBps,
  return_loss_bps: draft.returnLossBps,
  default_sell_shipping: draft.defaultSellShipping,
  default_target_profit: draft.defaultTargetProfit,
});

/** listResalePurchases 读取当前用户的采购台账；status 为空时返回全部状态。 */
export const listResalePurchases = async (status: ResalePurchaseStatus | '', options?: RequestControlOptions): Promise<ResalePurchase[]> => {
  // response 是采购单列表接口返回的裸数组。
  const response = await runContractRequest(/* signal 控制台账列表请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/purchases', {
    ...(status ? { params: { query: { status } } } : {}),
    signal,
  }), options);
  return (Array.isArray(response) ? response : []).map(toPurchase);
};

/** getResalePurchase 读取单条采购单，用于刷新后核对服务端冻结的底价。 */
export const getResalePurchase = async (id: number, options?: RequestControlOptions): Promise<ResalePurchase> => {
  // response 是单条采购单传输对象。
  const response = await runContractRequest(/* signal 控制单条台账请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/purchases/{purchase_id}', { params: { path: { purchase_id: id } }, signal }), options);
  return toPurchase(response);
};

/** createResalePurchase 创建采购单并返回服务端冻结底价后的完整记录。 */
export const createResalePurchase = async (draft: ResalePurchaseDraft, options?: RequestControlOptions): Promise<ResalePurchase> => {
  // response 是创建成功后的采购单传输对象。
  const response = await runContractRequest(/* signal 控制采购单创建请求的取消和超时。 */ signal => contractClient.POST('/api/v1/resale/purchases', { body: toPurchaseRequest(draft), signal }), options);
  return toPurchase(response);
};

/** updateResalePurchase 覆盖采购单；服务端按当前成本参数重算并重新冻结底价。 */
export const updateResalePurchase = async (id: number, draft: ResalePurchaseDraft, options?: RequestControlOptions): Promise<ResalePurchase> => {
  // response 是覆盖保存后的采购单传输对象。
  const response = await runContractRequest(/* signal 控制采购单保存请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/resale/purchases/{purchase_id}', { params: { path: { purchase_id: id } }, body: toPurchaseRequest(draft), signal }), options);
  return toPurchase(response);
};

/** deleteResalePurchase 删除一条采购单；服务端不存在时返回 404。 */
export const deleteResalePurchase = async (id: number, options?: RequestControlOptions): Promise<void> => {
  await runContractRequest(/* signal 控制采购单删除请求的取消和超时。 */ signal => contractClient.DELETE('/api/v1/resale/purchases/{purchase_id}', { params: { path: { purchase_id: id } }, signal }), options);
};

/** getResaleCostSettings 读取当前用户的成本参数；从未保存过时返回零值默认。 */
export const getResaleCostSettings = async (options?: RequestControlOptions): Promise<ResaleCostSettings> => {
  // response 是成本参数传输对象。
  const response = await runContractRequest(/* signal 控制成本参数读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/resale/cost-settings', { signal }), options);
  return toCostSettings(response);
};

/** saveResaleCostSettings 保存成本参数；费率之和达到 100% 时服务端拒绝并返回可展示的校验错误。 */
export const saveResaleCostSettings = async (draft: ResaleCostSettingsDraft, options?: RequestControlOptions): Promise<ResaleCostSettings> => {
  // response 是保存后的成本参数传输对象。
  const response = await runContractRequest(/* signal 控制成本参数保存请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/resale/cost-settings', { body: toCostSettingsRequest(draft), signal }), options);
  return toCostSettings(response);
};
