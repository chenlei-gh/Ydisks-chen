import type { RequestControlOptions } from '../../../../shared/http/client';
import {
  contractClient,
  runContractRequest,
  type ResaleAdvancedModelsSnapshotResponseTransport,
  type ResaleBOCPDResponseTransport,
  type ResaleBriefAccountHealthResponseTransport,
  type ResaleBriefPressureItemResponseTransport,
  type ResaleBriefReconcileItemResponseTransport,
  type ResaleBriefWindowMetricsResponseTransport,
  type ResaleDailyBriefEmptyRequestTransport,
  type ResaleDailyBriefMetricsResponseTransport,
  type ResaleDailyBriefPreviewRequestTransport,
  type ResaleDailyBriefResultResponseTransport,
  type ResaleDailyBriefRunResponseTransport,
  type ResaleDailyBriefSettingsRequestTransport,
  type ResaleDailyBriefSettingsResponseTransport,
  type ResaleJSCategoryItemResponseTransport,
  type ResaleJSModelResponseTransport,
  type ResaleKellyCategoryItemResponseTransport,
  type ResaleKellyModelResponseTransport,
  type ResaleMVTModelResponseTransport,
  type ResaleMVTSignalItemResponseTransport,
} from '../api';
import type {
  AdvancedModelsSnapshot,
  BOCPDResult,
  BOCPDStatus,
  BriefAccountHealth,
  BriefPressureItem,
  BriefReconcileItem,
  BriefRunStatus,
  BriefTextSource,
  BriefTriggerSource,
  BriefWindowMetrics,
  DailyBriefMetrics,
  DailyBriefResult,
  DailyBriefRun,
  DailyBriefSettings,
  DailyBriefSettingsInput,
  JSCategoryItem,
  JSModel,
  JSModelStatus,
  KellyCategoryItem,
  KellyCategoryStatus,
  KellyModel,
  KellyModelStatus,
  MVTModel,
  MVTModelStatus,
  MVTSignalAction,
  MVTSignalItem,
} from './dailyBriefTypes';

/** mapSnakeFields 按显式 snake_case 字段清单生成 camelCase UI 键，不夹带传输对象中的额外属性。 */
const mapSnakeFields = <T extends object>(dto: object, keys: string): T =>
  Object.fromEntries(keys.split(' ').map(
    /* key 是当前待转换的 OpenAPI snake_case 字段名。 */ key => [
      key.replace(/_([a-z0-9])/g, /* match 是完整下划线匹配；letter 是下划线后需要大写的字母或保留的数字。 */ (_match, letter: string) => letter.toUpperCase()),
      (dto as Record<string, unknown>)[key],
    ],
  )) as T;

/** toBriefRunStatus 收敛运行状态；未知值按 failed 展示，避免把未知结果误报为成功。 */
const toBriefRunStatus = (raw: string): BriefRunStatus =>
  (raw === 'running' || raw === 'succeeded' || raw === 'preview' ? raw : 'failed');

/** toBriefTextSource 收敛正文来源；非 ai 值一律按确定性规则文本展示。 */
const toBriefTextSource = (raw: string): BriefTextSource => (raw === 'ai' ? 'ai' : 'rule');

/** toBriefTriggerSource 收敛触发来源；未知值按 manual 展示，避免伪装成定时成功任务。 */
const toBriefTriggerSource = (raw: string): BriefTriggerSource =>
  (raw === 'scheduled' || raw === 'preview' ? raw : 'manual');

/** toJSModelStatus 收敛 JS 模型状态；未知值按锁定处理，不开放任何写操作。 */
const toJSModelStatus = (raw: string): JSModelStatus =>
  (raw === 'ready' || raw === 'insufficient_categories' || raw === 'insufficient_category_samples' ? raw : 'locked');

/** toMVTModelStatus 收敛 MVT 模型状态；未知值按锁定处理。 */
const toMVTModelStatus = (raw: string): MVTModelStatus =>
  (raw === 'ready' || raw === 'insufficient_turnover' ? raw : 'locked');

/** toMVTSignalAction 收敛止损信号；未知或缺失动作使用空串而非猜测持有或出清。 */
const toMVTSignalAction = (raw: string): MVTSignalAction =>
  (raw === 'liquidate' || raw === 'hold' ? raw : '');

/** toKellyModelStatus 收敛凯利模型整体状态；未知值按锁定处理。 */
const toKellyModelStatus = (raw: string): KellyModelStatus =>
  (raw === 'ready' || raw === 'insufficient_category_samples' ? raw : 'locked');

/** toKellyCategoryStatus 收敛品类凯利状态；未知值按样本不足处理。 */
const toKellyCategoryStatus = (raw: string): KellyCategoryStatus =>
  (raw === 'ready' ? raw : 'insufficient_category_samples');

/** toBOCPDStatus 收敛 BOCPD 状态；未知值按批次不足处理，避免误报警。 */
const toBOCPDStatus = (raw: string): BOCPDStatus =>
  (raw === 'normal' || raw === 'alert' ? raw : 'insufficient_batches');

/** toDailyBriefSettings 把每日简报设置传输对象转换为 UI 模型。 */
const toDailyBriefSettings = (dto: ResaleDailyBriefSettingsResponseTransport): DailyBriefSettings =>
  mapSnakeFields(dto, 'enabled time');

/** toBriefWindowMetrics 把半开窗口经营与 AI 用量指标转换为 UI 模型；金额保持元字符串。 */
const toBriefWindowMetrics = (dto: ResaleBriefWindowMetricsResponseTransport): BriefWindowMetrics =>
  mapSnakeFields(dto, 'sale_count gross platform_fee expected_return_loss estimated_net window_return_count window_return_loss actual_net returned_sale_count unknown_cost_sales resale_calls resale_failed_calls resale_total_tokens account_calls account_failed_calls account_total_tokens');

/** toBriefPressureItem 把单条压货快照转换为 UI 模型；金额保持元字符串。 */
const toBriefPressureItem = (dto: ResaleBriefPressureItemResponseTransport): BriefPressureItem =>
  mapSnakeFields(dto, 'purchase_id pressure_days threshold_days over_days title expected_price floor_price suggested_price actual_drop reason');

/** toBriefReconcileItem 把单条对账待办快照转换为 UI 模型；updated_at 保持 Unix 秒。 */
const toBriefReconcileItem = (dto: ResaleBriefReconcileItemResponseTransport): BriefReconcileItem =>
  mapSnakeFields(dto, 'id case_type order_id amount reason updated_at');

/** toBriefAccountHealth 把账号数量与运行时状态快照转换为 UI 模型。 */
const toBriefAccountHealth = (dto: ResaleBriefAccountHealthResponseTransport): BriefAccountHealth =>
  mapSnakeFields(dto, 'account_total account_enabled account_disabled account_online account_auth_expired account_runtime_other runtime_available runtime_note');

/** toDailyBriefMetrics 转换结构化简报指标，并防御 pressure_items 与 reconcile_items 的非数组异常值。 */
const toDailyBriefMetrics = (dto: ResaleDailyBriefMetricsResponseTransport): DailyBriefMetrics => ({
  ...mapSnakeFields<DailyBriefMetrics>(dto, 'window_start window_end seven_day_start seven_day_end run_date stat_date floor_intent_available floor_intent_note tagged_conversation_count pressure_enabled pressure_threshold_days pressure_count reconcile_pending_count automation_needs_review_count automation_dead_letter_count denoise_degraded_batches_7d ai_budget_note'),
  yesterday: toBriefWindowMetrics(dto.yesterday),
  last7Days: toBriefWindowMetrics(dto.last_7_days),
  pressureItems: (Array.isArray(dto.pressure_items) ? dto.pressure_items : []).map(toBriefPressureItem),
  reconcileItems: (Array.isArray(dto.reconcile_items) ? dto.reconcile_items : []).map(toBriefReconcileItem),
  accounts: toBriefAccountHealth(dto.accounts),
});

/** toDailyBriefRun 把简报运行台账转换为 UI 模型；时间字段保持 Unix 秒且收敛三个字符串枚举。 */
const toDailyBriefRun = (dto: ResaleDailyBriefRunResponseTransport): DailyBriefRun => ({
  ...mapSnakeFields<DailyBriefRun>(dto, 'id run_key run_date window_start window_end title body ai_note channel_count notified error_kind attempt_count started_at finished_at created_at updated_at'),
  triggerSource: toBriefTriggerSource(dto.trigger_source),
  status: toBriefRunStatus(dto.status),
  textSource: toBriefTextSource(dto.text_source),
});

/** toDailyBriefResult 把预览或发送响应的 run 与 metrics 嵌套结构完整转换为 UI 模型。 */
const toDailyBriefResult = (dto: ResaleDailyBriefResultResponseTransport): DailyBriefResult => ({
  run: toDailyBriefRun(dto.run),
  metrics: toDailyBriefMetrics(dto.metrics),
});

/** toJSCategoryItem 把 JS 单品类观察转换为 UI 模型，包含 sell_prob_30d_bps 的精确映射。 */
const toJSCategoryItem = (dto: ResaleJSCategoryItemResponseTransport): JSCategoryItem =>
  mapSnakeFields(dto, 'category sample_count total_sales raw_concession_bps shrunk_concession_bps return_rate_bps median_days_to_sell sell_prob_30d_bps median_reached');

/** toJSModel 转换 JS 模型并防御 items 非数组异常值。 */
const toJSModel = (dto: ResaleJSModelResponseTransport): JSModel => ({
  ...mapSnakeFields<JSModel>(dto, 'reason shrink_weight_bps prior_mean_concession_bps'),
  status: toJSModelStatus(dto.status),
  items: (Array.isArray(dto.items) ? dto.items : []).map(toJSCategoryItem),
});

/** toMVTSignalItem 把 MVT 单件信号转换为 UI 模型，包含 km_7d_sell_prob_bps 的精确映射。 */
const toMVTSignalItem = (dto: ResaleMVTSignalItemResponseTransport): MVTSignalItem => ({
  ...mapSnakeFields<MVTSignalItem>(dto, 'purchase_id pressure_days km_7d_sell_prob_bps title category clear_price clear_proceeds expected_net expected_hold_7d_profit liquidate_reinvest_7d_gain marginal_advantage reason'),
  action: toMVTSignalAction(dto.action),
});

/** toMVTModel 转换 MVT 模型并防御 items 非数组异常值；switch_cost 保持元字符串。 */
const toMVTModel = (dto: ResaleMVTModelResponseTransport): MVTModel => ({
  ...mapSnakeFields<MVTModel>(dto, 'reason shop_daily_return_bps avg_hold_seconds turnover_sample_count profit_sample_count switch_cost'),
  status: toMVTModelStatus(dto.status),
  items: (Array.isArray(dto.items) ? dto.items : []).map(toMVTSignalItem),
});

/** toKellyCategoryItem 把凯利品类观察转换为 UI 模型，精确映射 hard_cap 与 suggested_cap。 */
const toKellyCategoryItem = (dto: ResaleKellyCategoryItemResponseTransport): KellyCategoryItem => ({
  ...mapSnakeFields<KellyCategoryItem>(dto, 'category sample_count mean_return_bps volatility_bps fraction_kelly_bps hard_cap suggested_cap reason'),
  status: toKellyCategoryStatus(dto.status),
});

/** toKellyModel 转换凯利模型并防御 items 非数组异常值。 */
const toKellyModel = (dto: ResaleKellyModelResponseTransport): KellyModel => ({
  ...mapSnakeFields<KellyModel>(dto, 'reason hard_cap_configured hard_cap'),
  status: toKellyModelStatus(dto.status),
  items: (Array.isArray(dto.items) ? dto.items : []).map(toKellyCategoryItem),
});

/** toAdvancedModelsSnapshot 转换三个进阶模型快照，并防御 warnings 非数组异常值。 */
const toAdvancedModelsSnapshot = (dto: ResaleAdvancedModelsSnapshotResponseTransport): AdvancedModelsSnapshot => ({
  ...mapSnakeFields<AdvancedModelsSnapshot>(dto, 'unreturned_sales required_sales gate_reached truncated'),
  warnings: (Array.isArray(dto.warnings) ? dto.warnings : []).map(
    /* warning 是服务端生成的一条中文口径提示，只做字符串透传。 */ warning => warning,
  ),
  jamesStein: toJSModel(dto.james_stein),
  mvt: toMVTModel(dto.mvt),
  kelly: toKellyModel(dto.kelly),
});

/** toBOCPDResult 把变点观察转换为 UI 模型，精确映射 reference_median 与 latest_median。 */
const toBOCPDResult = (dto: ResaleBOCPDResponseTransport): BOCPDResult => ({
  ...mapSnakeFields<BOCPDResult>(dto, 'keyword min_drop_bps total_batches observed_batches window_batch_limit required_batches change_prob_bps reference_median latest_median drop_bps alert reason'),
  status: toBOCPDStatus(dto.status),
});

/** requestMapped 统一执行契约请求并把成功响应转换为 UI 模型，取消与错误原因原样透传。 */
const requestMapped = <D, M>(
  /* execute 接收共享请求层派生的取消信号并执行一个类型化 operation。 */ execute: Parameters<typeof runContractRequest<D>>[0],
  /* map 把成功传输对象转换为 camelCase UI 模型。 */ map: (dto: D) => M,
  /* options 携带调用方的外部取消信号与可选超时。 */ options?: RequestControlOptions,
): Promise<M> => runContractRequest<D>(execute, options).then(map);

/** getDailyBriefSettings 读取每日简报开关与东八区推送时间。 */
export const getDailyBriefSettings = (options?: RequestControlOptions): Promise<DailyBriefSettings> =>
  requestMapped(
    signal => /* 透传取消信号读取每日简报设置。 */ contractClient.GET('/api/v1/resale/daily-brief/settings', { signal }),
    toDailyBriefSettings,
    options,
  );

/** putDailyBriefSettings 保存开关与推送时间，并返回服务端确认后的设置。 */
export const putDailyBriefSettings = (input: DailyBriefSettingsInput, options?: RequestControlOptions): Promise<DailyBriefSettings> => {
  // request 是严格按 OpenAPI snake_case 契约组装的每日简报设置请求体。
  const request: ResaleDailyBriefSettingsRequestTransport = { enabled: input.enabled, time: input.time };
  return requestMapped(
    signal => /* 提交每日简报设置并透传取消信号。 */ contractClient.PUT('/api/v1/resale/daily-brief/settings', { body: request, signal }),
    toDailyBriefSettings,
    options,
  );
};

/** listDailyBriefRuns 读取最近简报运行记录；limit 缺省时省略 query，非数组响应防御归为空数组。 */
export const listDailyBriefRuns = (limit?: number, options?: RequestControlOptions): Promise<DailyBriefRun[]> =>
  requestMapped(
    signal => /* 按可选 limit 读取运行记录并透传取消信号。 */ contractClient.GET('/api/v1/resale/daily-brief/runs', limit === undefined
      ? { signal }
      : { params: { query: { limit } }, signal }),
    /* list 是运行记录裸数组，后端异常返回 null 时归为空数组。 */ list => (Array.isArray(list) ? list : []).map(toDailyBriefRun),
    options,
  );

/** previewDailyBrief 按 useAI 请求一次不落库、不发通知的简报预览。 */
export const previewDailyBrief = (useAI: boolean, options?: RequestControlOptions): Promise<DailyBriefResult> => {
  // request 是预览请求体，use_ai 明确反映用户是否选择 AI 点评。
  const request: ResaleDailyBriefPreviewRequestTransport = { use_ai: useAI };
  return requestMapped(
    signal => /* 提交预览请求并透传取消信号。 */ contractClient.POST('/api/v1/resale/daily-brief/preview', { body: request, signal }),
    toDailyBriefResult,
    options,
  );
};

/** sendDailyBrief 手动生成并提交一次简报通知，固定发送空对象请求体。 */
export const sendDailyBrief = (options?: RequestControlOptions): Promise<DailyBriefResult> => {
  // request 是手动发送接口要求的空对象，不携带任何隐藏写操作参数。
  const request: ResaleDailyBriefEmptyRequestTransport = {};
  return requestMapped(
    signal => /* 提交手动发送请求并透传取消信号。 */ contractClient.POST('/api/v1/resale/daily-brief/send', { body: request, signal }),
    toDailyBriefResult,
    options,
  );
};

/** getAdvancedModelsSnapshot 读取进阶统计模型快照；只读本地数据，不触发改价、下架或样本清理。 */
export const getAdvancedModelsSnapshot = (options?: RequestControlOptions): Promise<AdvancedModelsSnapshot> =>
  requestMapped(
    signal => /* 透传取消信号读取进阶模型只读快照。 */ contractClient.GET('/api/v1/resale/advanced-models/snapshot', { signal }),
    toAdvancedModelsSnapshot,
    options,
  );

/** getBocpdObservation 按关键词与跌幅门限查询一次 BOCPD 只读观察结果。 */
export const getBocpdObservation = (keyword: string, minDropBps: number, options?: RequestControlOptions): Promise<BOCPDResult> =>
  requestMapped(
    signal => /* 使用 snake_case query 查询变点并透传取消信号。 */ contractClient.GET('/api/v1/resale/advanced-models/bocpd', {
      params: { query: { keyword, min_drop_bps: minDropBps } },
      signal,
    }),
    toBOCPDResult,
    options,
  );
