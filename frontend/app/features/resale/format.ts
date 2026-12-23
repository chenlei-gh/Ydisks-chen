import type { ResaleCostSettings, ResaleCostSettingsDraft, ResaleMarketSample, ResaleMarketStats, ResalePurchase, ResalePurchaseDraft } from './types';
import { emptyResaleCostSettingsDraft, RESALE_CONFIDENCE_FIELD_LABELS, RESALE_CONFIDENCE_LEVEL_LABELS, RESALE_SCREENING_LAYER_LABELS } from './types';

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

/** formatMarketPrice 把行情样本在售价转换为展示文本；"0.00" 表示平台未给价，不得展示成免费。 */
export const formatMarketPrice = (price: string): string => (price.trim() === '' || price.trim() === '0.00' ? '平台未给价' : formatYuan(price));

/** formatMarketShipping 把行情样本运费转换为展示文本；是否包邮以 freeShipping 为准，运费 0 不代表包邮。 */
export const formatMarketShipping = (sample: ResaleMarketSample): string => {
  if (sample.freeShipping) return '包邮';
  return sample.shipping.trim() === '' || sample.shipping.trim() === '0.00' ? '运费未知' : formatYuan(sample.shipping);
};

/** formatMarketStats 把行情统计转换为展示文本；样本数为 0 时一律展示暂无行情，避免零值被当成真实定价。 */
export const formatMarketStats = (stats: ResaleMarketStats): {
  /** sampleCountText 是参与统计的样本数说明。 */
  sampleCountText: string;
  /** medianText 是中位价展示文本。 */
  medianText: string;
  /** rangeText 是最低到最高价的展示文本。 */
  rangeText: string;
  /** quartilesText 是 25 分位到 75 分位价的展示文本。 */
  quartilesText: string;
  /** freeShippingText 是包邮占比的展示文本。 */
  freeShippingText: string;
} => {
  if (stats.sampleCount <= 0) {
    return { sampleCountText: '暂无行情', medianText: '暂无行情', rangeText: '暂无行情', quartilesText: '暂无行情', freeShippingText: '暂无行情' };
  }
  return {
    sampleCountText: `${stats.sampleCount} 条样本`,
    medianText: formatYuan(stats.medianPrice),
    rangeText: `${formatYuan(stats.minPrice)} ~ ${formatYuan(stats.maxPrice)}`,
    quartilesText: `${formatYuan(stats.p25Price)} ~ ${formatYuan(stats.p75Price)}`,
    freeShippingText: formatBasisPoints(stats.freeShippingRateBps),
  };
};

/** formatAskPrice 把候选卖家要价转换为展示文本；"0.00" 表示无法识别，不代表免费。 */
export const formatAskPrice = (askPrice: string): string => (askPrice.trim() === '' || askPrice.trim() === '0.00' ? '未能识别' : formatYuan(askPrice));

/** formatParsedFreeShipping 把候选解析出的包邮结论转换为展示文本；false 可能只是无法识别，必须提示人工核对。 */
export const formatParsedFreeShipping = (freeShipping: boolean): string => (freeShipping ? '卖家标注包邮' : '未标注包邮（需人工核对）');

/** formatConfidence 把置信映射转换为可读标签列表；未知字段名与未知标记分别回落到原始标识。 */
export const formatConfidence = (confidence: Record<string, string>): string[] => Object.entries(confidence).map(/* entry 是单个字段名到置信标记的映射项。 */ ([field, level]) => `${RESALE_CONFIDENCE_FIELD_LABELS[field] ?? field}：${RESALE_CONFIDENCE_LEVEL_LABELS[level] ?? level}`);

/** formatScreeningLayerLabel 把四层筛选层名转换为中文标签；未知层名回落到原始标识，避免出现空白。 */
export const formatScreeningLayerLabel = (layer: string): string => RESALE_SCREENING_LAYER_LABELS[layer] ?? layer;

/** formatSignedYuan 把可正可负的金额转换为带符号的展示文本；负值必须显式带负号且符号在货币符号之前，避免被误读为收益。 */
export const formatSignedYuan = (value: string): string => {
  // trimmed 是去除首尾空白后的金额文本。
  const trimmed = value.trim();
  if (trimmed === '') return '未产出';
  return trimmed.startsWith('-') ? `-¥${trimmed.slice(1)}` : formatYuan(trimmed);
};

/** formatScreeningValue 把单层关键金额转换为展示文本；空串表示该层未产出，负值把符号提到货币符号之前，与页面其他金额展示保持一致。 */
export const formatScreeningValue = (value: string): string => formatSignedYuan(value);

/** formatPressureDays 把预估压货天数转换为展示文本；0 表示流动性未知，不能展示成零天。 */
export const formatPressureDays = (pressureDays: number): string => (pressureDays > 0 ? `${pressureDays} 天` : '流动性未知');

/** formatProfitPerDay 把日均毛利转换为展示文本；压货天数未知时不得展示成真实的日均收益。 */
export const formatProfitPerDay = (profitPerDay: string, pressureDays: number): string => (pressureDays > 0 ? `${formatYuan(profitPerDay)}/天` : '无法估算');
