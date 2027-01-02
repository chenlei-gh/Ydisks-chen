import type { RequestControlOptions } from '../../../shared/http/client';
import {
  contractClient,
  runContractRequest,
  type ResaleDropshipBindListingRequestTransport,
  type ResaleDropshipListingResponseTransport,
  type ResaleDropshipReviewRequestTransport,
  type ResaleDropshipSyncResponseTransport,
  type ResaleDropshipTaskDetailResponseTransport,
  type ResaleDropshipTaskResponseTransport,
  type ResaleDropshipUpstreamOrderRequestTransport,
  type ResaleSourcingOfferCreateRequestTransport,
  type ResaleSourcingOfferResponseTransport,
  type ResaleSourcingOfferUpdateRequestTransport,
  type ResaleSourcingProviderResponseTransport,
} from './api';
import type {
  BindDropshipListingInput,
  CreateSourcingOfferInput,
  DropshipReviewTarget,
  DropshipStatusFilter,
  ResaleDropshipListing,
  ResaleDropshipSyncResult,
  ResaleDropshipTask,
  ResaleDropshipTaskDetail,
  ResaleSourcingOffer,
  ResaleSourcingProvider,
  SourcingStatusFilter,
} from './sourcingTypes';

/** toProvider 把平台能力传输对象转换为 UI 模型。 */
const toProvider = (dto: ResaleSourcingProviderResponseTransport): ResaleSourcingProvider => ({
  platform: dto.platform,
  displayName: dto.display_name,
  manualEnabled: dto.manual_enabled,
  apiEnabled: dto.api_enabled,
  statusNote: dto.status_note,
});

/** toSourcingOffer 把货源商品传输对象转换为 UI 模型；字符串数组做只读拷贝避免引用外部可变数组。 */
export const toSourcingOffer = (dto: ResaleSourcingOfferResponseTransport): ResaleSourcingOffer => ({
  id: dto.id,
  platform: dto.platform,
  sourceItemId: dto.source_item_id,
  title: dto.title,
  sourceUrl: dto.source_url,
  costCents: dto.cost_cents,
  shippingCents: dto.shipping_cents,
  moq: dto.moq,
  skus: [...dto.skus],
  imageIds: [...dto.image_ids],
  importMode: dto.import_mode,
  riskFlags: [...dto.risk_flags],
  status: dto.status,
  notes: dto.notes,
  createdAt: dto.created_at,
  updatedAt: dto.updated_at,
});

/** toDropshipListing 把直发商品映射传输对象转换为 UI 模型。 */
export const toDropshipListing = (dto: ResaleDropshipListingResponseTransport): ResaleDropshipListing => ({
  id: dto.id,
  offerId: dto.offer_id,
  cookieId: dto.cookie_id,
  itemId: dto.item_id,
  skuLabel: dto.sku_label,
  salePriceCents: dto.sale_price_cents,
  costCents: dto.cost_cents,
  shippingCents: dto.shipping_cents,
  enabled: dto.enabled,
  createdAt: dto.created_at,
  updatedAt: dto.updated_at,
});

/**
 * toMaskedTask 把列表脱敏任务传输对象转换为 UI 模型。
 * 安全约束：必须逐字段显式映射，绝不使用对象展开，防止服务端异常夹带的明文键混入列表模型。
 */
export const toMaskedTask = (dto: ResaleDropshipTaskResponseTransport): ResaleDropshipTask => ({
  id: dto.id,
  orderId: dto.order_id,
  offerId: dto.offer_id,
  listingId: dto.listing_id,
  cookieId: dto.cookie_id,
  itemId: dto.item_id,
  skuLabel: dto.sku_label,
  salePriceCents: dto.sale_price_cents,
  costCents: dto.cost_cents,
  shippingCents: dto.shipping_cents,
  estimatedProfitCents: dto.estimated_profit_cents,
  upstreamOrderId: dto.upstream_order_id,
  status: dto.status,
  reviewReason: dto.review_reason,
  orderStatus: dto.order_status,
  receiverNameMasked: dto.receiver_name_masked,
  receiverPhoneMasked: dto.receiver_phone_masked,
  receiverRegion: dto.receiver_region,
  trackingNo: dto.tracking_no,
  carrier: dto.carrier,
  createdAt: dto.created_at,
  updatedAt: dto.updated_at,
});

/** toTaskDetail 把审计详情传输对象转换为详情模型；脱敏占位字段不承载明文，明文只在详情专用字段出现。 */
export const toTaskDetail = (dto: ResaleDropshipTaskDetailResponseTransport): ResaleDropshipTaskDetail => ({
  task: {
    id: dto.id,
    orderId: dto.order_id,
    offerId: dto.offer_id,
    listingId: dto.listing_id,
    cookieId: dto.cookie_id,
    itemId: dto.item_id,
    skuLabel: dto.sku_label,
    salePriceCents: dto.sale_price_cents,
    costCents: dto.cost_cents,
    shippingCents: dto.shipping_cents,
    estimatedProfitCents: dto.estimated_profit_cents,
    upstreamOrderId: dto.upstream_order_id,
    status: dto.status,
    reviewReason: dto.review_reason,
    orderStatus: dto.order_status,
    receiverNameMasked: '',
    receiverPhoneMasked: '',
    receiverRegion: dto.receiver_city,
    trackingNo: dto.tracking_no,
    carrier: dto.carrier,
    createdAt: dto.created_at,
    updatedAt: dto.updated_at,
  },
  receiverName: dto.receiver_name,
  receiverPhone: dto.receiver_phone,
  receiverAddress: dto.receiver_address,
  receiverCity: dto.receiver_city,
});

/** fetchSourcingProviders 读取系统预留的货源平台能力列表；服务端返回裸数组。 */
export const fetchSourcingProviders = async (options?: RequestControlOptions): Promise<ResaleSourcingProvider[]> => {
  // response 是服务端返回的平台能力裸数组。
  const response = await runContractRequest(
    /* signal 控制本次平台列表读取的取消与超时。 */ signal => contractClient.GET('/api/v1/resale/sourcing/providers', { signal }),
    options,
  );
  return (Array.isArray(response) ? response : []).map(toProvider);
};

/** fetchSourcingOffers 按平台与状态筛选读取当前用户的货源列表；空筛选键会被省略。 */
export const fetchSourcingOffers = async (
  filter?: { /** platform 是按上游平台筛选的可选键。 */ platform?: string; /** status 是按货源状态筛选的可选键。 */ status?: SourcingStatusFilter },
  options?: RequestControlOptions,
): Promise<ResaleSourcingOffer[]> => {
  // query 是按需携带非空筛选条件的查询参数集合。
  const query: { /** platform 是发给服务端的平台筛选键。 */ platform?: string; /** status 是发给服务端的货源状态筛选键。 */ status?: string } = {};
  if (filter?.platform) query.platform = filter.platform;
  if (filter?.status && filter.status !== 'all') query.status = filter.status;
  // response 是货源裸数组响应。
  const response = await runContractRequest(
    /* signal 控制本次货源列表读取的取消与超时。 */ signal => contractClient.GET('/api/v1/resale/sourcing/offers', {
      params: { query },
      signal,
    }),
    options,
  );
  return (Array.isArray(response) ? response : []).map(toSourcingOffer);
};

/** createSourcingOffer 导入一条手动/半自动货源；绝不向请求体写入 risk_flags 或 status 等服务端维护字段。 */
export const createSourcingOffer = async (
  input: CreateSourcingOfferInput,
  options?: RequestControlOptions,
): Promise<ResaleSourcingOffer> => {
  // request 严格匹配 CreateRequest 契约；金额为整数分。
  const request: ResaleSourcingOfferCreateRequestTransport = {
    platform: input.platform,
    source_item_id: input.sourceItemId,
    title: input.title,
    source_url: input.sourceUrl,
    cost_cents: input.costCents,
    shipping_cents: input.shippingCents,
    moq: input.moq,
    skus: input.skus,
    image_ids: input.imageIds,
    import_mode: input.importMode,
    notes: input.notes,
  };
  // response 是服务端创建成功（201）后返回的货源对象。
  const response = await runContractRequest(
    /* signal 控制本次货源创建的取消与超时。 */ signal => contractClient.POST('/api/v1/resale/sourcing/offers', { body: request, signal }),
    options,
  );
  return toSourcingOffer(response);
};

/** updateSourcingOffer 局部更新货源的指定字段（当前用于归档/恢复及备注维护）；只传显式给出的键。 */
export const updateSourcingOffer = async (
  offerId: number,
  patch: { /** status 是可选的归档或恢复目标状态。 */ status?: 'active' | 'archived'; /** notes 是可选的新备注文本。 */ notes?: string },
  options?: RequestControlOptions,
): Promise<ResaleSourcingOffer> => {
  // request 按指针语义仅携带调用方明确要求修改的字段。
  const request: ResaleSourcingOfferUpdateRequestTransport = {};
  if (patch.status !== undefined) request.status = patch.status;
  if (patch.notes !== undefined) request.notes = patch.notes;
  // response 是更新后的货源对象。
  const response = await runContractRequest(
    /* signal 控制本次货源更新的取消与超时。 */ signal => contractClient.PATCH('/api/v1/resale/sourcing/offers/{offer_id}', {
      params: { path: { offer_id: offerId } },
      body: request,
      signal,
    }),
    options,
  );
  return toSourcingOffer(response);
};

/** fetchDropshipListings 读取直发商品映射列表；可选按货源主键过滤。 */
export const fetchDropshipListings = async (
  offerId?: number,
  options?: RequestControlOptions,
): Promise<ResaleDropshipListing[]> => {
  // query 只在提供有效主键时携带 offer_id。
  const query: { /** offer_id 是可选的货源主键筛选参数。 */ offer_id?: number } = {};
  if (offerId !== undefined && offerId > 0) query.offer_id = offerId;
  // response 是映射裸数组响应。
  const response = await runContractRequest(
    /* signal 控制本次映射列表读取的取消与超时。 */ signal => contractClient.GET('/api/v1/resale/dropship/listings', {
      params: { query },
      signal,
    }),
    options,
  );
  return (Array.isArray(response) ? response : []).map(toDropshipListing);
};

/** bindSourcingOfferListing 将启用中的货源绑定到指定闲鱼商品/规格；已存在同键映射时由服务端幂等更新。 */
export const bindSourcingOfferListing = async (
  offerId: number,
  input: BindDropshipListingInput,
  options?: RequestControlOptions,
): Promise<ResaleDropshipListing> => {
  // request 严格构造绑定请求；可选成本与运费仅在显式填写时写入。
  const request: ResaleDropshipBindListingRequestTransport = {
    cookie_id: input.cookieId,
    item_id: input.itemId,
    sku_label: input.skuLabel,
    sale_price_cents: input.salePriceCents,
    enabled: input.enabled,
  };
  if (input.costCents !== undefined) request.cost_cents = input.costCents;
  if (input.shippingCents !== undefined) request.shipping_cents = input.shippingCents;
  // response 是绑定后的映射对象。
  const response = await runContractRequest(
    /* signal 控制本次绑定请求的取消与超时。 */ signal => contractClient.POST('/api/v1/resale/sourcing/offers/{offer_id}/bind-listing', {
      params: { path: { offer_id: offerId } },
      body: request,
      signal,
    }),
    options,
  );
  return toDropshipListing(response);
};

/** fetchDropshipTasks 读取脱敏后的直发待采购任务列表；返回值绝不包含收件人明文。 */
export const fetchDropshipTasks = async (
  status: DropshipStatusFilter = 'all',
  options?: RequestControlOptions,
): Promise<ResaleDropshipTask[]> => {
  // query 在 all 时省略 status 参数。
  const query: { /** status 是可选的直发任务状态筛选参数。 */ status?: string } = {};
  if (status !== 'all') query.status = status;
  // response 是脱敏任务裸数组响应。
  const response = await runContractRequest(
    /* signal 控制本次任务列表读取的取消与超时。 */ signal => contractClient.GET('/api/v1/resale/dropship/tasks', {
      params: { query },
      signal,
    }),
    options,
  );
  return (Array.isArray(response) ? response : []).map(toMaskedTask);
};

/** syncDropshipTasksFromOrders 从本地已付款订单幂等同步待采购队列；纯本地读取，不发起任何上游平台请求。 */
export const syncDropshipTasksFromOrders = async (
  limit = 100,
  options?: RequestControlOptions,
): Promise<ResaleDropshipSyncResult> => {
  // response 是同步结果计数；本端点契约无请求体，刻意不传递 body 键。
  const response = await runContractRequest(
    /* signal 控制本次本地同步的取消与超时。 */ signal => contractClient.POST('/api/v1/resale/dropship/tasks/sync', {
      params: { query: { limit } },
      signal,
    }),
    options,
  );
  return toSyncResult(response);
};

/** toSyncResult 把同步计数传输对象转换为 UI 模型。 */
const toSyncResult = (dto: ResaleDropshipSyncResponseTransport): ResaleDropshipSyncResult => ({
  scannedCount: dto.scanned_count,
  createdCount: dto.created_count,
  skippedCount: dto.skipped_count,
});

/** fetchDropshipTaskDetail 读取单条任务的完整收件详情；服务端会记录本次访问审计，只能由用户显式点击触发。 */
export const fetchDropshipTaskDetail = async (
  taskId: number,
  options?: RequestControlOptions,
): Promise<ResaleDropshipTaskDetail> => {
  // response 是包含收件明文的审计详情响应。
  const response = await runContractRequest(
    /* signal 控制本次详情读取的取消与超时。 */ signal => contractClient.GET('/api/v1/resale/dropship/tasks/{task_id}', {
      params: { path: { task_id: taskId } },
      signal,
    }),
    options,
  );
  return toTaskDetail(response);
};

/** registerDropshipUpstreamOrder 人工登记上游采购单号并把任务从 pending_purchase 推进到 upstream_ordered。 */
export const registerDropshipUpstreamOrder = async (
  taskId: number,
  upstreamOrderId: string,
  note?: string,
  options?: RequestControlOptions,
): Promise<ResaleDropshipTask> => {
  // request 仅携带去空白后的上游单号与非空备注。
  const request: ResaleDropshipUpstreamOrderRequestTransport = { upstream_order_id: upstreamOrderId.trim() };
  // trimmedNote 是去空白后的可选备注；空串不写入请求体。
  const trimmedNote = note?.trim();
  if (trimmedNote) request.note = trimmedNote;
  // response 是更新后的脱敏任务。
  const response = await runContractRequest(
    /* signal 控制本次单号登记的取消与超时。 */ signal => contractClient.POST('/api/v1/resale/dropship/tasks/{task_id}/upstream-order', {
      params: { path: { task_id: taskId } },
      body: request,
      signal,
    }),
    options,
  );
  return toMaskedTask(response);
};

/** reviewDropshipTask 按合法状态机人工核查、取消或恢复任务；reason 必填，后端冲突（409）原样抛出。 */
export const reviewDropshipTask = async (
  taskId: number,
  status: DropshipReviewTarget,
  reason: string,
  options?: RequestControlOptions,
): Promise<ResaleDropshipTask> => {
  // request 为必填的 status 与 reason（去空白后提交）。
  const request: ResaleDropshipReviewRequestTransport = { status, reason: reason.trim() };
  // response 是更新后的脱敏任务。
  const response = await runContractRequest(
    /* signal 控制本次核查写入的取消与超时。 */ signal => contractClient.POST('/api/v1/resale/dropship/tasks/{task_id}/review', {
      params: { path: { task_id: taskId } },
      body: request,
      signal,
    }),
    options,
  );
  return toMaskedTask(response);
};
