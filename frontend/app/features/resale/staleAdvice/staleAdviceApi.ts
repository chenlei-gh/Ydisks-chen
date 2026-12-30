import type { RequestControlOptions } from '../../../../shared/http/client';
import {
  contractClient,
  runContractRequest,
  type ResaleCopyAdviceResponseTransport,
  type ResaleManagedCircuitResponseTransport,
  type ResaleManagedPolicyResponseTransport,
  type ResaleManagedPolicyUpsertRequestTransport,
  type ResaleManagedRepriceSettingsResponseTransport,
  type ResaleManagedRunResponseTransport,
  type ResaleStaleAdviceResponseTransport,
  type ResaleStaleLadderRungResponseTransport,
} from '../api';
import type {
  StaleCopyAdvice,
  StaleLadderAdvice,
  StaleLadderRung,
  StaleManagedCircuit,
  StaleManagedPolicy,
  StaleManagedPolicyInput,
  StaleManagedRunResult,
  StaleManagedRunStatus,
  StaleManagedSettings,
} from './staleAdviceTypes';

/** managedApiBase 是托管改价 6 个端点共享的 API 路径前缀。 */
const managedApiBase = '/api/v1/resale/managed-reprice';

/** mapSnakeFields 按空格分隔的 snake_case 字段清单显式挑选 DTO 字段并转成 camelCase UI 键，不夹带 DTO 未声明字段。 */
const mapSnakeFields = <T extends object>(dto: object, keys: string): T =>
  Object.fromEntries(keys.split(' ').map(
    /* key 是清单中的 snake_case 字段名。 */ key => [
      key.replace(/_([a-z])/g, /* match 是完整下划线匹配；letter 是下划线后需大写的首字母。 */ (_match, letter: string) => letter.toUpperCase()),
      (dto as Record<string, unknown>)[key],
    ],
  )) as T;

/** toManagedRunStatus 把服务端托管单轮状态收敛到四种已知取值；未知值保守归为 skipped 以避免误报已生效。 */
const toManagedRunStatus = (raw: ResaleManagedRunResponseTransport['status']): StaleManagedRunStatus =>
  (raw === 'applied' || raw === 'rejected' || raw === 'uncertain' ? raw : 'skipped');

/** toStaleTextSource 把文本来源收敛为 ai 或 rule；非 ai 一律按 rule 展示，避免误导使用者。 */
const toStaleTextSource = (raw: string): 'ai' | 'rule' => (raw === 'ai' ? 'ai' : 'rule');

/** toStaleLadderMode 把阶梯模式收敛为鲁棒或回退两种已知模式；未知值保守按回退阶梯说明。 */
const toStaleLadderMode = (raw: ResaleStaleAdviceResponseTransport['mode']): StaleLadderAdvice['mode'] =>
  (raw === 'robust_ladder' ? 'robust_ladder' : 'fallback_ladder');

/** toManagedCircuit 把账号托管熔断传输对象转换为 UI 模型。 */
export const toManagedCircuit = (dto: ResaleManagedCircuitResponseTransport): StaleManagedCircuit =>
  mapSnakeFields(dto, 'cookie_id circuit_open reason trigger_purchase_id tripped_at reset_at updated_at');

/** toManagedSettings 把托管全局设置传输对象转换为 UI 模型；circuits 非数组时归一为空数组。 */
export const toManagedSettings = (dto: ResaleManagedRepriceSettingsResponseTransport): StaleManagedSettings => ({
  enabled: dto.enabled,
  circuits: (Array.isArray(dto.circuits) ? dto.circuits : []).map(toManagedCircuit),
});

/** toManagedPolicy 把单品托管白名单策略传输对象转换为 UI 模型；金额保持元字符串不换算。 */
export const toManagedPolicy = (dto: ResaleManagedPolicyResponseTransport): StaleManagedPolicy =>
  mapSnakeFields(dto, 'id purchase_id cookie_id item_id title min_price current_price floor_price effective_floor max_single_drop_bps min_interval_days enabled circuit_open polish_enabled last_polish_at last_polish_date created_at updated_at');

/** toManagedRunResult 把托管单轮执行结果传输对象转换为 UI 模型；status 未知值收敛为 skipped。 */
export const toManagedRunResult = (dto: ResaleManagedRunResponseTransport): StaleManagedRunResult => ({
  ...mapSnakeFields<StaleManagedRunResult>(dto, 'started_at finished_at attempted scanned_policies skipped_local policy_id purchase_id cookie_id item_id target_price before_price after_price reason circuit_tripped notified'),
  status: toManagedRunStatus(dto.status),
});

/** toStaleLadderRung 把单档调价阶梯传输对象转换为 UI 模型。 */
export const toStaleLadderRung = (dto: ResaleStaleLadderRungResponseTransport): StaleLadderRung =>
  mapSnakeFields(dto, 'level after_days target_price discount_bps floor_hit');

/** toStaleLadderAdvice 把滞销调价参谋传输对象转换为 UI 模型；rungs 非数组时归为空数组，枚举值保守收敛。 */
export const toStaleLadderAdvice = (dto: ResaleStaleAdviceResponseTransport): StaleLadderAdvice => ({
  ...mapSnakeFields<StaleLadderAdvice>(dto, 'purchase_id reference_price floor_price effective_floor anchor_price sample_count buyer_max_offer pressure_days can_reprice polish_enabled last_polish_at last_polish_date summary ai_note'),
  mode: toStaleLadderMode(dto.mode),
  rungs: (Array.isArray(dto.rungs) ? dto.rungs : []).map(toStaleLadderRung),
  textSource: toStaleTextSource(dto.text_source),
});

/** toCopyAdvice 把换题文案建议传输对象转换为 UI 模型；textSource 收敛为 ai 或 rule。 */
export const toCopyAdvice = (dto: ResaleCopyAdviceResponseTransport): StaleCopyAdvice => ({
  ...mapSnakeFields<StaleCopyAdvice>(dto, 'purchase_id title description original_title original_flaw flaw_preserved ai_note writeback_available buyer_topic_count'),
  textSource: toStaleTextSource(dto.text_source),
});

/** requestMapped 统一执行契约请求并把成功响应转换为 UI 模型，原样透传 reject 原因与外部取消信号。 */
const requestMapped = <D, M>(
  execute: Parameters<typeof runContractRequest<D>>[0],
  map: (dto: D) => M,
  options?: RequestControlOptions,
): Promise<M> => runContractRequest<D>(execute, options).then(map);

/** getManagedRepriceSettings 读取托管全局开关与账号熔断状态；只读本地数据，不发起平台请求。 */
export const getManagedRepriceSettings = (options?: RequestControlOptions): Promise<StaleManagedSettings> =>
  requestMapped(signal => /* 透传取消信号读取托管全局设置。 */ contractClient.GET(`${managedApiBase}/settings`, { signal }), toManagedSettings, options);

/** putManagedRepriceSettings 写入托管全局开关并返回服务端确认后的设置与熔断列表。 */
export const putManagedRepriceSettings = (enabled: boolean, options?: RequestControlOptions): Promise<StaleManagedSettings> =>
  requestMapped(signal => /* 携带 enabled 布尔值提交托管开关写入并透传取消信号。 */ contractClient.PUT(`${managedApiBase}/settings`, { body: { enabled }, signal }), toManagedSettings, options);

/** getManagedRepricePolicies 读取当前用户托管白名单策略列表；非数组响应防御性归为空数组。 */
export const getManagedRepricePolicies = (options?: RequestControlOptions): Promise<StaleManagedPolicy[]> =>
  requestMapped(
    signal => /* 透传取消信号读取白名单策略裸数组。 */ contractClient.GET(`${managedApiBase}/policies`, { signal }),
    /* list 是裸策略数组响应，非数组时归为空数组。 */ list => (Array.isArray(list) ? list : []).map(toManagedPolicy),
    options,
  );

/** upsertManagedRepricePolicy 新增或更新一条单品托管白名单策略，并返回服务端保存后的策略模型。 */
export const upsertManagedRepricePolicy = (
  input: StaleManagedPolicyInput,
  options?: RequestControlOptions,
): Promise<StaleManagedPolicy> => {
  // request 是白名单写入请求体，字段名严格按 OpenAPI snake_case 契约组装。
  const request: ResaleManagedPolicyUpsertRequestTransport = {
    purchase_id: input.purchaseId,
    min_price: input.minPrice,
    max_single_drop_bps: input.maxSingleDropBps,
    min_interval_days: input.minIntervalDays,
    enabled: input.enabled,
  };
  return requestMapped(
    signal => /* 提交组装好的 snake_case 白名单请求体并透传取消信号。 */ contractClient.PUT(`${managedApiBase}/policies`, { body: request, signal }),
    toManagedPolicy,
    options,
  );
};

/** resetManagedRepriceCircuit 在调用方已完成人工二次确认后复位指定账号熔断，固定发送 confirm: true。 */
export const resetManagedRepriceCircuit = (cookieId: string, options?: RequestControlOptions): Promise<StaleManagedCircuit> =>
  requestMapped(
    signal => /* 按路径账号标识提交 confirm:true 熔断复位并透传取消信号。 */ contractClient.POST(`${managedApiBase}/circuits/{cookie_id}/reset`, {
      params: { path: { cookie_id: cookieId } },
      body: { confirm: true },
      signal,
    }),
    toManagedCircuit,
    options,
  );

/** runManagedRepriceOnce 手动触发一轮托管检查；无业务参数按契约省略 body，重入冲突由服务端返回 409。 */
export const runManagedRepriceOnce = (options?: RequestControlOptions): Promise<StaleManagedRunResult> =>
  requestMapped(signal => /* 无业务请求体触发单轮托管检查并透传取消信号。 */ contractClient.POST(`${managedApiBase}/run`, { signal }), toManagedRunResult, options);

/** requestResaleStaleAdvice 为指定采购单生成滞销调价参谋建议；只读行情与本地数据，绝不触发改价或擦亮。 */
export const requestResaleStaleAdvice = (purchaseId: number, options?: RequestControlOptions): Promise<StaleLadderAdvice> =>
  requestMapped(
    signal => /* 按采购单主键请求调价参谋建议并透传取消信号。 */ contractClient.POST('/api/v1/resale/purchases/{purchase_id}/stale-advice', { params: { path: { purchase_id: purchaseId } }, signal }),
    toStaleLadderAdvice,
    options,
  );

/** requestResaleCopyAdvice 为指定采购单生成换题文案建议；只返回文本供人工复制，绝不写回平台。 */
export const requestResaleCopyAdvice = (purchaseId: number, options?: RequestControlOptions): Promise<StaleCopyAdvice> =>
  requestMapped(
    signal => /* 按采购单主键请求换题文案建议并透传取消信号。 */ contractClient.POST('/api/v1/resale/purchases/{purchase_id}/copy-advice', { params: { path: { purchase_id: purchaseId } }, signal }),
    toCopyAdvice,
    options,
  );
