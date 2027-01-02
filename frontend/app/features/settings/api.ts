import type { AIUsageReport,OperationResponse,SystemSettings } from './models';
import { contractClient, runContractRequest } from '../../../shared/api-contract/client';
import { normalizeSystemSettingsUpdate,SENSITIVE_SYSTEM_SETTING_KEYS } from '../../../shared/api-contract/settings';
import { type RequestControlOptions } from '../../../shared/http/client';
import type {
  Sourcing1688OAuthCompleteResponseTransport,
  Sourcing1688OAuthExchangeRequestTransport,
  Sourcing1688OAuthStartRequestTransport,
  Sourcing1688OAuthStartResponseTransport,
  Sourcing1688StatusTransport,
  Sourcing1688TestRequestTransport,
  Sourcing1688TestResponseTransport,
  Sourcing1688UpdateRequestTransport,
  Sourcing1688UpdateResponseTransport,
  SystemSettingsUpdate,
} from '../../../shared/api-contract/settings';
export type * from './models';
export { normalizeSystemSettingsUpdate } from '../../../shared/api-contract/settings';
export type { SensitiveSettingChange,SystemSettingsUpdate } from '../../../shared/api-contract/settings';

/** 设置页面使用的会话状态传输契约，避免跨 feature 依赖。 */
export interface SettingsSessionStatusResponse {
  /** 当前浏览器会话是否已认证。 */
  authenticated: boolean;
  /** 服务是否已经完成首次管理员初始化。 */
  initialized?: boolean;
  /** 当前用户的数据库标识。 */
  user_id?: number;
  /** 当前用户的登录名称。 */
  username?: string;
  /** 当前用户是否具有管理员权限。 */
  is_admin?: boolean;
}

/** 将服务端可兼容的字符串和数值设置归一为 UI 可消费的只读契约。 */
const normalizeSettings = (settings: Record<string, unknown>): SystemSettings => {
  // result 是不修改原始响应的设置副本。
  const result: Record<string, unknown> = { ...settings };
  // sensitiveKey 是当前需要转为布尔状态的敏感键。
  for (const /* sensitiveKey 是当前需要读取配置状态的敏感设置键。 */ sensitiveKey of SENSITIVE_SYSTEM_SETTING_KEYS) {
    // configuredKey 是敏感键对应的配置状态字段。
    const configuredKey = `${sensitiveKey}_configured`;
    if (configuredKey in result) result[configuredKey] = result[configuredKey] === true || result[configuredKey] === 'true';
  }
  if ('renewal_log_retention_days' in result) {
    // days 是完成数值转换后的日志保留天数。
    const days = Number(result.renewal_log_retention_days);
    result.renewal_log_retention_days = Number.isFinite(days) ? days : 10;
  }
  for (const /* priceKey 是需要转为非负整数的 AI 单价设置键。 */ priceKey of ['ai_prompt_price_micros_per_million', 'ai_completion_price_micros_per_million']) {
    if (priceKey in result) {
      // micros 是完成转换后的微元单价；非法值按 0 处理，表示未配置。
      const micros = Number(result[priceKey]);
      result[priceKey] = Number.isFinite(micros) && micros > 0 ? Math.floor(micros) : 0;
    }
  }
  if ('outbound_http_public_only' in result) {
    // publicOnly 保存统一出站策略的布尔状态，兼容旧服务端返回的字符串。
    result.outbound_http_public_only = result.outbound_http_public_only === true || result.outbound_http_public_only === 'true';
  }
  return result as SystemSettings;
};

/** 修改当前管理员的密码。 */
export const changePassword = async (currentPassword: string, newPassword: string): Promise<OperationResponse> =>
  runContractRequest(/* signal 是本次管理员密码更新请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/session/password', { body: { current_password: currentPassword, new_password: newPassword }, signal }));

/** 修改当前管理员的登录名称与可选密码。 */
export const updateLoginCredentials = async (data: { /** 当前密码用于服务端重新验证身份。 */ current_password: string; /** 新的管理员名称。 */ new_username: string; /** 可选的新密码。 */ new_password?: string }, options?: RequestControlOptions): Promise<OperationResponse> =>
  runContractRequest(/* signal 是本次管理员凭据更新请求的超时与取消控制信号。 */ signal => contractClient.PUT('/api/v1/session/credentials', { body: data, signal }), options);

/** 获取系统设置；仅保留敏感值是否已配置的状态，不接收敏感明文。 */
export const getSystemSettings = async (options?: RequestControlOptions): Promise<SystemSettings> => {
  // response 是 OpenAPI 约束的脱敏系统设置键值对象。
  const response = await runContractRequest(/* signal 是本次系统设置读取请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/settings/system', { signal }), options);
  return normalizeSettings(response);
};

/** 保存普通系统配置和敏感设置命令。 */
export const updateSystemSettings = async (settings: Partial<SystemSettings> | SystemSettingsUpdate, options?: RequestControlOptions): Promise<OperationResponse> =>
  runContractRequest(/* signal 是本次系统设置更新请求的超时与取消控制信号。 */ signal => contractClient.PUT('/api/v1/settings/system', {
    body: normalizeSystemSettingsUpdate(settings),
    signal,
  }), options);

/** 向服务端请求指定人工智能服务的可用模型列表。 */
export const fetchAIModels = async (baseURL: string, apiKey = '', options?: RequestControlOptions): Promise<string[]> => {
  // response 是模型发现接口的具名响应。
  const response = await runContractRequest(/* signal 是本次模型发现请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/settings/ai-models', {
    body: { base_url: baseURL, api_key: apiKey },
    signal,
  }), options);
  return Array.isArray(response.models) ? response.models : [];
};

/** AI 连接测试结果。 */
export interface AIConnectionTestResult {
  /** 测试是否成功。 */
  success: boolean;
  /** 实际被测试的模型名称。 */
  model: string;
  /** 请求耗时毫秒数。 */
  latency_ms: number;
  /** 模型回复摘要。 */
  reply: string;
}

/** 发送一次最小对话请求验证 AI API 地址、密钥和模型的组合是否可用。 */
export const testAIConnection = async (baseURL: string, apiKey: string, model: string, options?: RequestControlOptions): Promise<AIConnectionTestResult> => {
  // response 是由版本化 OpenAPI operation 校验后的非敏感连接诊断结果。
  const response = await runContractRequest(/* signal 是本次长时连接测试的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/settings/ai-test', {
    body: { base_url: baseURL, api_key: apiKey, model },
    signal,
  }), { timeoutMs: 60_000, ...options });
  return response;
};

/** 在保存登录凭据前读取当前会话状态。 */
export const verifySession = async (options?: RequestControlOptions): Promise<SettingsSessionStatusResponse> =>
  runContractRequest(/* signal 是本次设置页会话校验请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/session', { signal }), options);

/** 查询当前用户账号在指定日期范围内的聚合 AI 用量与估算费用；两端日期都省略时服务端默认最近 7 天。 */
export const getAIUsage = async (startDate: string, endDate: string, options?: RequestControlOptions): Promise<AIUsageReport> => {
  // query 是只包含非空日期的查询参数，空值不下发以触发服务端默认窗口。
  const query: {
    /** 查询起始日期；空值不下发。 */
    start_date?: string;
    /** 查询结束日期；空值不下发。 */
    end_date?: string;
  } = {};
  if (startDate) query.start_date = startDate;
  if (endDate) query.end_date = endDate;
  // response 是 OpenAPI 约束的用量报告，字段结构与 UI 模型一致，无需额外归一。
  const response = await runContractRequest(/* signal 是本次用量查询的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/settings/ai-usage', { params: { query }, signal }), options);
  return { ...response, items: Array.isArray(response.items) ? response.items : [] };
};

/** 1688 开放平台凭据的脱敏配置状态模型。 */
export interface Sourcing1688Status {
  /** AppKey 是否已在服务端加密保存。 */
  appKeyConfigured: boolean;
  /** AppSecret 是否已在服务端加密保存。 */
  appSecretConfigured: boolean;
  /** AccessToken 是否已在服务端加密保存。 */
  accessTokenConfigured: boolean;
  /** RefreshToken 是否已在服务端加密保存（用于自动续期）。 */
  refreshTokenConfigured: boolean;
  /** 三项必需凭据是否均已配置。 */
  configured: boolean;
  /** 当前生效的开放平台网关根地址。 */
  gatewayUrl: string;
  /** 当前生效的 OAuth2 回调地址。 */
  oauthRedirectUri: string;
  /** AccessToken 预计过期时间（RFC3339 UTC）。 */
  accessTokenExpiresAt: string;
  /** RefreshToken 过期时间（RFC3339 UTC）。 */
  refreshTokenExpiresAt: string;
  /** 授权返回的 1688 非敏感会员标识。 */
  oauthMemberId: string;
  /** 最近一次只读连接测试状态（ok、failed 或空串）。 */
  lastTestStatus: '' | 'ok' | 'failed';
  /** 最近一次测试失败时的脱敏错误分类。 */
  lastTestErrorKind: string;
  /** 最近一次测试结果的脱敏中文说明。 */
  lastTestMessage: string;
  /** 最近一次测试时间（RFC3339 UTC）。 */
  lastTestedAt: string;
}

/** 1688 官方 OAuth2 授权链接生成结果模型。 */
export interface Sourcing1688OAuthStartResult {
  /** 1688 官方授权页面 URL（不含 AppSecret）。 */
  authorizeUrl: string;
  /** 本次授权绑定的标准回调地址。 */
  redirectUri: string;
  /** 一次性 state 过期时间（RFC3339 UTC）。 */
  expiresAt: string;
}

/** 1688 官方 OAuth2 换票或续期完成后的结果模型。 */
export interface Sourcing1688OAuthCompleteResult {
  /** 更新后的脱敏配置状态。 */
  status: Sourcing1688Status;
  /** 新的 AccessToken 预计过期时间（RFC3339 UTC）。 */
  accessTokenExpiresAt: string;
  /** 保存的 RefreshToken 过期时间（RFC3339 UTC）。 */
  refreshTokenExpiresAt: string;
  /** 授权返回的 1688 非敏感会员标识。 */
  oauthMemberId: string;
}

/** 1688 只读连接测试的脱敏结果模型。 */
export interface Sourcing1688TestResult {
  /** 本次只读商品查询是否成功。 */
  success: boolean;
  /** 查询的 1688 纯数字商品 ID。 */
  productId: string;
  /** 成功时返回的商品标题摘要。 */
  title: string;
  /** 成功时返回的基准单价（单位：分）。 */
  priceCents: number;
  /** 成功时识别出的规格数量。 */
  skuCount: number;
  /** 成功时解析出的最小起批量。 */
  moq: number;
  /** 查询完成时间（RFC3339 UTC）。 */
  fetchedAt: string;
  /** 失败时的脱敏错误分类。 */
  errorKind: string;
  /** 失败时的上游结构化错误码。 */
  errorCode: string;
  /** 失败时的脱敏中文说明。 */
  errorMessage: string;
  /** 是否要求中止后续批量探测。 */
  shouldAbort: boolean;
}

/** 保存或清空 1688 凭据的输入模型。 */
export interface Sourcing1688SaveInput {
  /** 待替换的新 AppKey；留空时保留原值。 */
  appKey?: string;
  /** 待替换的新 AppSecret；留空时保留原值。 */
  appSecret?: string;
  /** 待替换的新 AccessToken；留空时保留原值。 */
  accessToken?: string;
  /** 可选自定义网关根地址。 */
  gatewayUrl?: string;
  /** 是否清空全部已保存凭据与测试状态。 */
  clear?: boolean;
  /** 保存后用于验证连接的 1688 纯数字商品 ID。 */
  testProductId?: string;
  /** 是否在保存成功后立即执行一次只读连接测试。 */
  testAfterSave?: boolean;
}

/** 保存或清空 1688 凭据后的返回模型。 */
export interface Sourcing1688SaveResult {
  /** 更新后的最新脱敏状态。 */
  status: Sourcing1688Status;
  /** 若执行了即时连接测试则携带脱敏诊断结果。 */
  testResult: Sourcing1688TestResult | null;
}

/** 单次只读连接测试的输入模型。 */
export interface Sourcing1688TestInput {
  /** 用于探测的 1688 纯数字商品 ID。 */
  productId: string;
  /** 可选临时覆盖 AppKey。 */
  appKey?: string;
  /** 可选临时覆盖 AppSecret。 */
  appSecret?: string;
  /** 可选临时覆盖 AccessToken。 */
  accessToken?: string;
  /** 可选临时覆盖网关地址。 */
  gatewayUrl?: string;
}

/** 将传输层的 1688 脱敏状态 DTO 转换为前端 UI 模型。 */
const mapSourcing1688Status = (raw: Sourcing1688StatusTransport): Sourcing1688Status => ({
  appKeyConfigured: raw.app_key_configured,
  appSecretConfigured: raw.app_secret_configured,
  accessTokenConfigured: raw.access_token_configured,
  refreshTokenConfigured: raw.refresh_token_configured,
  configured: raw.configured,
  gatewayUrl: raw.gateway_url,
  oauthRedirectUri: raw.oauth_redirect_uri,
  accessTokenExpiresAt: raw.access_token_expires_at,
  refreshTokenExpiresAt: raw.refresh_token_expires_at,
  oauthMemberId: raw.oauth_member_id,
  lastTestStatus: raw.last_test_status === 'ok' || raw.last_test_status === 'failed' ? raw.last_test_status : '',
  lastTestErrorKind: raw.last_test_error_kind,
  lastTestMessage: raw.last_test_message,
  lastTestedAt: raw.last_tested_at,
});

/** 将传输层的 OAuth 换票或续期响应 DTO 转换为前端 UI 模型。 */
const mapSourcing1688OAuthComplete = (raw: Sourcing1688OAuthCompleteResponseTransport): Sourcing1688OAuthCompleteResult => ({
  status: mapSourcing1688Status(raw.status),
  accessTokenExpiresAt: raw.access_token_expires_at,
  refreshTokenExpiresAt: raw.refresh_token_expires_at,
  oauthMemberId: raw.oauth_member_id,
});

/** 将传输层的 1688 测试结果 DTO 转换为前端 UI 模型。 */
const mapSourcing1688TestResult = (raw: Sourcing1688TestResponseTransport): Sourcing1688TestResult => ({
  success: raw.success,
  productId: raw.product_id,
  title: raw.title,
  priceCents: raw.price_cents,
  skuCount: raw.sku_count,
  moq: raw.moq,
  fetchedAt: raw.fetched_at,
  errorKind: raw.error_kind,
  errorCode: raw.error_code,
  errorMessage: raw.error_message,
  shouldAbort: raw.should_abort,
});

/** 读取管理员可见的 1688 脱敏配置状态。 */
export const getSourcing1688Settings = async (options?: RequestControlOptions): Promise<Sourcing1688Status> => {
  // raw 保存后端返回的脱敏配置 DTO。
  const raw = await runContractRequest<Sourcing1688StatusTransport>(
    /* signal 是本次状态查询的取消控制信号。 */ signal => contractClient.GET('/api/v1/settings/sourcing/1688', { signal }),
    options,
  );
  return mapSourcing1688Status(raw);
};

/** 原子保存或清空 1688 凭据，并按需在保存后执行一次只读连接测试。 */
export const saveSourcing1688Settings = async (
  input: Sourcing1688SaveInput,
  options?: RequestControlOptions,
): Promise<Sourcing1688SaveResult> => {
  // body 按 OpenAPI 契约构造更新请求体。
  const body: Sourcing1688UpdateRequestTransport = {
    app_key: input.appKey ?? '',
    app_secret: input.appSecret ?? '',
    access_token: input.accessToken ?? '',
    gateway_url: input.gatewayUrl ?? '',
    clear: Boolean(input.clear),
    test_product_id: input.testProductId ?? '',
    test_after_save: Boolean(input.testAfterSave),
  };
  // raw 保存后端返回的保存结果 DTO。
  const raw = await runContractRequest<Sourcing1688UpdateResponseTransport>(
    /* signal 是本次保存请求的取消控制信号。 */ signal => contractClient.PUT('/api/v1/settings/sourcing/1688', { body, signal }),
    options,
  );
  return {
    status: mapSourcing1688Status(raw.status),
    testResult: raw.test_result ? mapSourcing1688TestResult(raw.test_result) : null,
  };
};

/** 执行一次只读 1688 商品详情连接验证。 */
export const testSourcing1688Connection = async (
  input: Sourcing1688TestInput,
  options?: RequestControlOptions,
): Promise<Sourcing1688TestResult> => {
  // body 按 OpenAPI 契约构造连接测试请求体。
  const body: Sourcing1688TestRequestTransport = {
    product_id: input.productId,
    app_key: input.appKey ?? '',
    app_secret: input.appSecret ?? '',
    access_token: input.accessToken ?? '',
    gateway_url: input.gatewayUrl ?? '',
  };
  // raw 保存后端返回的脱敏诊断结果 DTO。
  const raw = await runContractRequest<Sourcing1688TestResponseTransport>(
    /* signal 是本次只读探测请求的取消控制信号。 */ signal => contractClient.POST('/api/v1/settings/sourcing/1688/test', { body, signal }),
    options,
  );
  return mapSourcing1688TestResult(raw);
};

/** 发起 1688 官方 OAuth2 授权并获取一次性授权页面 URL。 */
export const startSourcing1688OAuth = async (
  redirectUri = '',
  options?: RequestControlOptions,
): Promise<Sourcing1688OAuthStartResult> => {
  // body 按 OpenAPI 契约构造发起授权请求体。
  const body: Sourcing1688OAuthStartRequestTransport = { redirect_uri: redirectUri };
  // raw 保存后端返回的官方授权链接 DTO。
  const raw = await runContractRequest<Sourcing1688OAuthStartResponseTransport>(
    /* signal 是本次授权链接生成请求的取消控制信号。 */ signal => contractClient.POST('/api/v1/settings/sourcing/1688/oauth/start', { body, signal }),
    options,
  );
  return {
    authorizeUrl: raw.authorize_url,
    redirectUri: raw.redirect_uri,
    expiresAt: raw.expires_at,
  };
};

/** 使用授权码或完整回调链接向服务端换取令牌并加密落库。 */
export const exchangeSourcing1688OAuth = async (
  codeOrUrl: string,
  redirectUri = '',
  options?: RequestControlOptions,
): Promise<Sourcing1688OAuthCompleteResult> => {
  // body 按 OpenAPI 契约构造换票请求体。
  const body: Sourcing1688OAuthExchangeRequestTransport = {
    code_or_url: codeOrUrl,
    redirect_uri: redirectUri,
  };
  // raw 保存后端返回的脱敏换票结果 DTO。
  const raw = await runContractRequest<Sourcing1688OAuthCompleteResponseTransport>(
    /* signal 是本次换票请求的取消控制信号。 */ signal => contractClient.POST('/api/v1/settings/sourcing/1688/oauth/exchange', { body, signal }),
    options,
  );
  return mapSourcing1688OAuthComplete(raw);
};

/** 使用已保存的长时 RefreshToken 立即续期 AccessToken。 */
export const refreshSourcing1688OAuth = async (
  options?: RequestControlOptions,
): Promise<Sourcing1688OAuthCompleteResult> => {
  // raw 保存后端返回的脱敏续期结果 DTO。
  const raw = await runContractRequest<Sourcing1688OAuthCompleteResponseTransport>(
    /* signal 是本次手动续期请求的取消控制信号。 */ signal => contractClient.POST('/api/v1/settings/sourcing/1688/oauth/refresh', { signal }),
    options,
  );
  return mapSourcing1688OAuthComplete(raw);
};
