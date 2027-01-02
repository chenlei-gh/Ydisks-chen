// settings 只公开 OpenAPI 生成的设置传输类型和跨 feature 共用的更新契约；表单状态属于各自 feature。
import type { components } from './generated/schema';

/** SystemSettingsTransport 表示受约束动态键的设置响应。 */
export type SystemSettingsTransport = components['schemas']['SystemSettingsResponse'];
/** AIModelsTransport 表示生成的模型发现响应。 */
export type AIModelsTransport = components['schemas']['AIModelsResponse'];
/** Sourcing1688StatusTransport 表示生成的 1688 凭据脱敏状态响应。 */
export type Sourcing1688StatusTransport = components['schemas']['Sourcing1688StatusResponse'];
/** Sourcing1688UpdateRequestTransport 表示生成的 1688 凭据保存或清空请求。 */
export type Sourcing1688UpdateRequestTransport = components['schemas']['Sourcing1688UpdateRequest'];
/** Sourcing1688UpdateResponseTransport 表示生成的 1688 凭据保存响应。 */
export type Sourcing1688UpdateResponseTransport = components['schemas']['Sourcing1688UpdateResponse'];
/** Sourcing1688TestRequestTransport 表示生成的 1688 只读连接测试请求。 */
export type Sourcing1688TestRequestTransport = components['schemas']['Sourcing1688TestRequest'];
/** Sourcing1688TestResponseTransport 表示生成的 1688 只读连接测试响应。 */
export type Sourcing1688TestResponseTransport = components['schemas']['Sourcing1688TestResponse'];
/** Sourcing1688OAuthStartRequestTransport 表示发起 1688 官方 OAuth2 授权的请求。 */
export type Sourcing1688OAuthStartRequestTransport = components['schemas']['Sourcing1688OAuthStartRequest'];
/** Sourcing1688OAuthStartResponseTransport 表示生成的 1688 官方授权链接响应。 */
export type Sourcing1688OAuthStartResponseTransport = components['schemas']['Sourcing1688OAuthStartResponse'];
/** Sourcing1688OAuthExchangeRequestTransport 表示使用授权码或回调链接换票的请求。 */
export type Sourcing1688OAuthExchangeRequestTransport = components['schemas']['Sourcing1688OAuthExchangeRequest'];
/** Sourcing1688OAuthCompleteResponseTransport 表示 OAuth2 换票或续期完成后的脱敏响应。 */
export type Sourcing1688OAuthCompleteResponseTransport = components['schemas']['Sourcing1688OAuthCompleteResponse'];

/** 敏感系统设置的显式三态变更命令。 */
export type SensitiveSettingChange = {
  /** 敏感值的保存策略。 */
  action: 'retain' | 'replace' | 'clear';
  /** replace 策略需要保存的新值，只存在于提交请求中。 */
  value?: string;
};

/** 系统设置更新请求，将普通配置与敏感命令分开传输。 */
export type SystemSettingsUpdate = {
  /** 非敏感配置字段。 */
  values?: Record<string, string | number | boolean>;
  /** 由服务端解释的敏感值变更命令。 */
  secrets?: Record<string, SensitiveSettingChange>;
};

/** SENSITIVE_SYSTEM_SETTING_KEYS 标识不得写入普通 values 的秘密键。 */
export const SENSITIVE_SYSTEM_SETTING_KEYS = new Set([
  'ai_api_key',
  'smtp_password',
  'qq_reply_secret_key',
  'captcha.remote_secret_key',
  'alibaba1688.app_key',
  'alibaba1688.app_secret',
  'alibaba1688.access_token',
  'alibaba1688.refresh_token',
]);

/** 将各 feature 的设置草稿转换为服务端要求的普通值与敏感命令结构。 */
export const normalizeSystemSettingsUpdate = (settings: Record<string, string | number | boolean | undefined> | SystemSettingsUpdate): SystemSettingsUpdate => {
  if ('values' in settings || 'secrets' in settings) return settings as SystemSettingsUpdate;
  // values 保存普通设置，永不容纳秘密文本。
  const values: Record<string, string | number | boolean> = {};
  // secrets 保存服务端需要独立处理的敏感设置命令。
  const secrets: Record<string, SensitiveSettingChange> = {};
  for (const /* key、value 是当前待分流的设置键和值。 */ [key, value] of Object.entries(settings)) {
    if (value === undefined || value === null) continue;
    if (SENSITIVE_SYSTEM_SETTING_KEYS.has(key)) {
      secrets[key] = value === '' ? { action: 'clear' } : { action: 'replace', value: String(value) };
      continue;
    }
    if (typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean') values[key] = value;
  }
  return Object.keys(secrets).length > 0 ? { values, secrets } : values;
};
