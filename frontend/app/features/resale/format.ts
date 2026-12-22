import type { ResaleCostSettings, ResaleCostSettingsDraft, ResalePurchase, ResalePurchaseDraft } from './types';
import { emptyResaleCostSettingsDraft } from './types';

/** formatYuan 把服务端返回的元字符串包装成带货币符号的展示文本；空串按 0.00 展示，避免出现裸 ¥。 */
export const formatYuan = (value: string): string => `¥${value.trim() === '' ? '0.00' : value.trim()}`;

/** formatBasisPoints 把万分比整数转换为百分比文本；100 表示 1.00%，页面不参与任何底价运算。 */
export const formatBasisPoints = (basisPoints: number): string => `${(basisPoints / 100).toFixed(2)}%`;

/** formatOptionalYuan 把可沿用默认的金额转换为展示文本；空串与 0.00 都表示沿用成本参数默认值。 */
export const formatOptionalYuan = (value: string): string => (value.trim() === '' || value.trim() === '0.00' ? '沿用默认' : formatYuan(value));

/** formatExpectedYuan 把预期售价转换为展示文本；空串与 0.00 都表示尚未校准，不能当成真实定价展示。 */
export const formatExpectedYuan = (value: string): string => (value.trim() === '' || value.trim() === '0.00' ? '未校准' : formatYuan(value));

/** toDateTimeLocal 把 Unix 秒转换为浏览器本地 datetime-local 输入值；0 或非法时间返回空串表示未填写。 */
export const toDateTimeLocal = (unixSeconds: number): string => {
  if (!Number.isFinite(unixSeconds) || unixSeconds <= 0) return '';
  // date 是按浏览器本地时区解释后的买入时间。
  const date = new Date(unixSeconds * 1000);
  if (Number.isNaN(date.getTime())) return '';
  // pad 把月日时分补齐两位，满足 datetime-local 要求的 YYYY-MM-DDTHH:mm 格式。
  const pad = (/* part 是待补齐的月、日、时或分数值。 */ part: number): string => String(part).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
};

/** fromDateTimeLocal 把 datetime-local 输入值转换为 Unix 秒；空串或非法值返回 0，服务端按未填写处理。 */
export const fromDateTimeLocal = (value: string): number => {
  // trimmed 是去除首尾空白后的输入值。
  const trimmed = value.trim();
  if (trimmed === '') return 0;
  // milliseconds 是浏览器按本地时区解析出的毫秒时间戳。
  const milliseconds = new Date(trimmed).getTime();
  if (Number.isNaN(milliseconds) || milliseconds < 0) return 0;
  return Math.floor(milliseconds / 1000);
};

/** purchaseToDraft 把服务端采购单转换为可编辑草稿；沿用默认的金额字段保留服务端原值，提交语义不变。 */
export const purchaseToDraft = (purchase: ResalePurchase): ResalePurchaseDraft => ({
  sourceItemId: purchase.sourceItemId,
  sourceUrl: purchase.sourceUrl,
  title: purchase.title,
  category: purchase.category,
  conditionNote: purchase.conditionNote,
  accessories: purchase.accessories,
  buyPrice: purchase.buyPrice,
  buyShipping: purchase.buyShipping,
  sellShipping: purchase.sellShipping,
  targetProfit: purchase.targetProfit,
  expectedPrice: purchase.expectedPrice,
  status: purchase.status,
  listedCookieId: purchase.listedCookieId,
  listedItemId: purchase.listedItemId,
  boughtAt: purchase.boughtAt,
});

/** settingsToDraft 把服务端成本参数转换为表单草稿；尚未读取成功时回落到零值草稿。 */
export const settingsToDraft = (settings: ResaleCostSettings | null): ResaleCostSettingsDraft => (settings === null ? emptyResaleCostSettingsDraft() : {
  platformFeeBps: settings.platformFeeBps,
  returnLossBps: settings.returnLossBps,
  defaultSellShipping: settings.defaultSellShipping,
  defaultTargetProfit: settings.defaultTargetProfit,
});
