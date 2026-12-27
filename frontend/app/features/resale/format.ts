import type {
  ResaleCostSettings,
  ResaleCostSettingsDraft,
  ResaleDraft,
  ResaleDraftDraft,
  ResaleDraftLocation,
  ResaleDraftPostageMode,
  ResaleDraftStatus,
  ResaleInspectionResult,
  ResaleMarketSample,
  ResaleMarketStats,
  ResalePressureAdvice,
  ResalePurchase,
  ResalePurchaseDraft,
  ResaleRepriceStatus,
  ResaleReturnKind,
  ResaleReturnResponsibility,
  ResaleSaleCandidate,
} from './types';
import {
  emptyResaleCostSettingsDraft,
  RESALE_CONFIDENCE_FIELD_LABELS,
  RESALE_CONFIDENCE_LEVEL_LABELS,
  RESALE_DRAFT_STATUS_LABELS,
  RESALE_INSPECTION_RESULT_LABELS,
  RESALE_ORDER_STATUS_LABELS,
  RESALE_REPRICE_STATUS_LABELS,
  RESALE_RETURN_KIND_LABELS,
  RESALE_RETURN_RESPONSIBILITY_LABELS,
  RESALE_SCREENING_LAYER_LABELS,
} from './types';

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
  pressureDays: settings.pressureDays,
  // 四张关键词表必须复制成新数组：草稿在页面里会被就地编辑，不能让编辑污染服务端快照或被后续渲染共享引用。
  allowedCategories: [...settings.allowedCategories],
  bannedBrandKeywords: [...settings.bannedBrandKeywords],
  requireQualified: [...settings.requireQualified],
  virtualKeywords: [...settings.virtualKeywords],
  // 服务端把「不限制」持久化为 0 分并回传 "0.00"；草稿侧统一回落到空串，与零值草稿和「沿用默认」展示口径一致，避免用户看到无法再清空的 0.00。
  maxBuyPrice: settings.maxBuyPrice.trim() === '0.00' ? '' : settings.maxBuyPrice,
  minProfit: settings.minProfit.trim() === '0.00' ? '' : settings.minProfit,
});

/**
 * parseCostKeywordList 把用户输入的分隔文本拆成关键词数组；逗号（含中文逗号）与换行都是分隔符，空项剔除且保序去重。
 * 去重必须保序：四张表会被服务端按顺序逐条比对，重复项只会让同一条规则被重复命中而没有额外作用。
 */
export const parseCostKeywordList = (text: string): string[] => {
  // seen 保存已经出现过的关键词，用于保序去重。
  const seen = new Set<string>();
  // keywords 保存最终保留的关键词顺序。
  const keywords: string[] = [];
  for (const part /* part 是按分隔符拆出的单个候选关键词。 */ of text.split(/[\n,，]/)) {
    // keyword 是去除首尾空白后的候选关键词；纯空白项直接跳过。
    const keyword = part.trim();
    if (!keyword || seen.has(keyword)) continue;
    seen.add(keyword);
    keywords.push(keyword);
  }
  return keywords;
};

/** formatCostKeywordList 把关键词数组还原为输入框文本；逐行一条便于用户核对与增删。 */
export const formatCostKeywordList = (keywords: readonly string[]): string => keywords.join('\n');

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

/**
 * resaleFloorYuanText 把回收底价（分）换算成不带货币符号的元字符串。
 * 只用整数运算拼字符串，避免除以 100 引入浮点误差（例如 1999 分不能被渲染成 19.990000000000002）。
 * 0、负值与非整数一律返回空串：库里 0 表示未录入，调用方据此区分「未录入」与「零元」。
 */
const resaleFloorYuanText = (floorCents: number): string => {
  if (!Number.isSafeInteger(floorCents) || floorCents <= 0) return '';
  // wholeYuan 是底价的整数元部分；安全整数除以 100 后向下取整不会跨过整数边界。
  const wholeYuan = Math.floor(floorCents / 100);
  // remainderCents 是不足一元的分部分；补齐两位后与整数元拼成服务端口径的元字符串。
  const remainderCents = floorCents % 100;
  return `${wholeYuan}.${String(remainderCents).padStart(2, '0')}`;
};

/**
 * formatResaleFloorCents 把人工录入的回收底价（分）转换为展示文本。
 * 库里 0 表示未录入，因此未录入一律展示「未录入回收底价」，绝不能渲染成 ¥0.00 被读成零元底价。
 * 底价只做展示，不参与任何定价或筛选判定。
 */
export const formatResaleFloorCents = (floorCents: number): string => {
  // yuanText 是换算后的元字符串；空串表示未录入或数值非法。
  const yuanText = resaleFloorYuanText(floorCents);
  return yuanText === '' ? '未录入回收底价' : formatYuan(yuanText);
};

/**
 * resaleFloorInputValue 把回收底价（分）转换为录入框初值；未录入时返回空串，绝不预填 0。
 * 用户必须能一眼看出「没填过」与「填了零元」的区别，因此不能用 formatResaleFloorCents 的展示文本。
 */
export const resaleFloorInputValue = (floorCents: number): string => resaleFloorYuanText(floorCents);

/**
 * parseResaleFloorYuanCents 把用户输入的元字符串解析为回收底价（分），解析失败返回 null。
 * 口径与服务端金额解析逐条对齐：允许 ¥/￥ 前缀、整数部分必须非空且全为数字、小数最多两位。
 * 与草稿金额解析的差异是刻意为之：回收底价不允许负号，负值一律按非法输入拦在发起请求之前。
 * 空串返回 0 表示清空底价；超出安全整数范围的输入返回 null，服务端同样无法接收。
 */
export const parseResaleFloorYuanCents = (raw: string): number | null => {
  // trimmed 是去除首尾空白后的金额文本；空串表示清空底价，按 0 分处理。
  const trimmed = raw.trim();
  if (trimmed === '') return 0;
  // withoutSymbol 是剥掉货币符号后的金额文本；页面允许用户带 ¥ 或 ￥ 输入。
  const withoutSymbol = trimmed.replace(/^[¥￥]/u, '');
  // parts 是按小数点切分后的整数部分与小数部分；超过一段说明出现了多个小数点。
  const parts = withoutSymbol.split('.');
  if (parts.length > 2) return null;
  // yuanText 是整数部分文本；必须非空且全为数字，负号与非数字都会在这里被拦下。
  const yuanText = parts[0].trim();
  if (!/^\d+$/u.test(yuanText)) return null;
  // fracText 是小数部分文本；缺省为空串，随后补齐到两位。
  const fracText = parts.length === 2 ? parts[1].trim() : '';
  if (fracText.length > 2 || !/^\d*$/u.test(fracText)) return null;
  // cents 是解析出的回收底价，单位为分；小数部分不足两位时按补零处理。
  const cents = Number.parseInt(yuanText, 10) * 100 + Number.parseInt(fracText.padEnd(2, '0'), 10);
  // isSafe 表示解析结果仍在安全整数范围内；超出范围时服务端同样无法接收，必须提前拦住而不是发出必然被拒的请求。
  const isSafe = Number.isSafeInteger(cents);
  return isSafe ? cents : null;
};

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

/** formatInspectionResult 把验货结论转换为中文标签；未知取值回落到原始标识，避免出现空白标签。 */
export const formatInspectionResult = (result: ResaleInspectionResult | string): string => RESALE_INSPECTION_RESULT_LABELS[result as ResaleInspectionResult] ?? result;

/** formatUnboxed 把拆封事实转换为展示文本；验货记录必须让使用者一眼看出到货时是否已拆封。 */
export const formatUnboxed = (unboxed: boolean): string => (unboxed ? '已拆封' : '原封未拆');

/** formatDraftStatus 把草稿状态转换为中文标签；不确定状态必须显式提示不可自动重放而不是渲染成普通文字。 */
export const formatDraftStatus = (status: ResaleDraftStatus | string): string => RESALE_DRAFT_STATUS_LABELS[status as ResaleDraftStatus] ?? status;

/** formatDraftPostage 把邮费模式与金额合并为展示文本；包邮时不得再展示金额，避免被误读为还有运费。 */
export const formatDraftPostage = (mode: ResaleDraftPostageMode, postage: string): string => (mode === 'free' ? '包邮' : `固定邮费 ${formatYuan(postage)}`);

/** formatDraftOriginalPrice 把原价转换为展示文本；0.00 与空串都表示不展示原价，不能渲染成免费。 */
export const formatDraftOriginalPrice = (originalPrice: string): string => (originalPrice.trim() === '' || originalPrice.trim() === '0.00' ? '不展示原价' : formatYuan(originalPrice));

/** formatDraftLocation 把发货地拼接为展示文本；null 表示使用者尚未选择，必须给出可操作的提示而不是空白。 */
export const formatDraftLocation = (location: ResaleDraftLocation | null): string => {
  if (location === null) return '尚未选择发货地';
  // parts 保存按省、市、区顺序拼接的非空行政区文本；兴趣点名称作为可选的精细位置附加在末尾。
  const parts = [location.province, location.city, location.area].filter(/* part 是当前待拼接的行政区文本，空白项不参与拼接。 */ part => part.trim() !== '');
  if (location.poiName.trim() !== '') parts.push(location.poiName);
  return parts.length > 0 ? parts.join(' ') : '发货地信息不完整';
};

/** formatImageCount 把实拍图张数转换为展示文本；0 张必须明确提示发布实物前还缺实拍图。 */
export const formatImageCount = (count: number): string => (count > 0 ? `${count} 张实拍图` : '尚无实拍图');

/** formatUnixSeconds 把 Unix 秒转换为本地时区的展示文本；0 与非法值统一展示为未填写，不渲染成 1970 年。 */
export const formatUnixSeconds = (unixSeconds: number): string => {
  // local 是复用 datetime-local 转换得到的本地时间文本，避免两处时区换算出现偏差。
  const local = toDateTimeLocal(unixSeconds);
  return local === '' ? '未填写' : local.replace('T', ' ');
};

/** formatOptionalNote 把可留空的备注文本转换为展示文本；空白值回落到调用方给定的兜底文案。 */
export const formatOptionalNote = (value: string, fallback: string): string => {
  // trimmed 是去除首尾空白后的备注文本。
  const trimmed = value.trim();
  return trimmed === '' ? fallback : trimmed;
};

/** draftToEditDraft 把服务端草稿转换为可编辑草稿；状态与发布结果都是服务端事实，因此不进入编辑草稿。 */
export const draftToEditDraft = (draft: ResaleDraft): ResaleDraftDraft => ({
  listedCookieId: draft.listedCookieId,
  title: draft.title,
  description: draft.description,
  price: draft.price,
  originalPrice: draft.originalPrice,
  quantity: draft.quantity,
  postageMode: draft.postageMode,
  postage: draft.postage,
  location: draft.location,
  catId: draft.catId,
  catName: draft.catName,
  channelCatId: draft.channelCatId,
  tbCatId: draft.tbCatId,
  imageIds: [...draft.imageIds],
});

/** formatOrderStatus 把归一后的订单状态转换为中文标签；未知取值回落到原始标识，避免出现空白标签。 */
export const formatOrderStatus = (status: string): string => RESALE_ORDER_STATUS_LABELS[status] ?? status;

/**
 * formatSaleAmount 把可登记候选的成交金额转换为展示文本。
 * 金额不可解析时必须显式说明而不是展示零元：零元会被误读为免费成交，进而让毛利核算变成假账。
 */
export const formatSaleAmount = (candidate: ResaleSaleCandidate): string => (candidate.amountValid ? formatYuan(candidate.amountPrice) : '金额无法解析');

/**
 * saleCandidateBlockReason 返回该候选不能登记成交的原因；空串表示可以登记。
 * 页面必须据此禁用登记按钮而不是隐藏整条候选：隐藏会让使用者以为订单丢了。
 * 两个原因同时成立时优先提示已登记，因为那代表该订单的毛利已经入账。
 */
export const saleCandidateBlockReason = (candidate: ResaleSaleCandidate): string => {
  if (candidate.alreadyRegistered) return '该订单已登记过销售单';
  if (!candidate.amountValid) return '订单金额无法解析，不能登记成交';
  return '';
};

/** formatOrderQuantity 把订单数量原文转换为展示文本；平台未给出数量时不得渲染成 0 件。 */
export const formatOrderQuantity = (quantity: string): string => {
  // trimmed 是去除首尾空白后的数量原文。
  const trimmed = quantity.trim();
  return trimmed === '' ? '平台未给出数量' : trimmed;
};

/** formatOrderRawTime 把订单时间原文转换为展示文本；平台格式未实测，因此原样展示而不做任何解析。 */
export const formatOrderRawTime = (raw: string): string => {
  // trimmed 是去除首尾空白后的时间原文。
  const trimmed = raw.trim();
  return trimmed === '' ? '平台未给出时间' : trimmed;
};

/** formatReturnKind 把退货类型转换为中文标签；未知取值回落到原始标识，避免出现空白标签。 */
export const formatReturnKind = (kind: ResaleReturnKind | string): string => RESALE_RETURN_KIND_LABELS[kind as ResaleReturnKind] ?? kind;

/** formatReturnResponsibility 把责任方转换为中文标签；未知取值回落到原始标识，避免出现空白标签。 */
export const formatReturnResponsibility = (responsibility: ResaleReturnResponsibility | string): string => RESALE_RETURN_RESPONSIBILITY_LABELS[responsibility as ResaleReturnResponsibility] ?? responsibility;

/** formatReturnSaleTarget 把退货指向的销售单转换为展示文本；买入退款没有销售单，主键恒为 0。 */
export const formatReturnSaleTarget = (saleId: number): string => (saleId > 0 ? `销售单 #${saleId}` : '不指向销售单');

/** formatSaleReturned 把销售单是否已退货转换为展示文本；已退货的成交不计入毛利统计，必须一眼可辨。 */
export const formatSaleReturned = (returned: boolean): string => (returned ? '已退货' : '未退货');

/** formatPressureSuggestedPrice 把压货建议售价转换为展示文本；预期售价未校准时不得把零值建议价当成真实定价。 */
export const formatPressureSuggestedPrice = (advice: ResalePressureAdvice): string => {
  // trimmed 是去除首尾空白后的建议售价。
  const trimmed = advice.suggestedPrice.trim();
  return trimmed === '' || trimmed === '0.00' ? '无法给出建议价' : formatYuan(trimmed);
};

/**
 * formatPressureAdviceText 把压货建议拼接为一句可直接展示的中文说明。
 * 建议只用于提示：页面不得据此自动改价，也不得把未校准的零值建议价呈现为可执行动作。
 */
export const formatPressureAdviceText = (advice: ResalePressureAdvice): string => {
  // suggestedText 是建议售价的展示文本；未校准时它已经是「无法给出建议价」。
  const suggestedText = formatPressureSuggestedPrice(advice);
  if (suggestedText === '无法给出建议价') return `${advice.reason}（冻结底价 ${formatYuan(advice.floorPrice)}）`;
  return `已压货 ${advice.pressureDays} 天，超出阈值 ${advice.overDays} 天；建议降到 ${suggestedText}，下调 ${formatYuan(advice.actualDrop)}，不得跌破冻结底价 ${formatYuan(advice.floorPrice)}。`;
};

/** formatProfitTruncation 把毛利明细是否被硬上限截断转换为展示文本；空串表示数据完整，不需要提示。 */
export const formatProfitTruncation = (truncated: boolean): string => (truncated ? '明细读取已达硬上限，看板数据不完整，不能当作全量统计。' : '');

/**
 * formatRepriceStatus 把改价审计状态转换为中文标签；未知取值回落到原始标识，避免出现空白标签。
 * uncertain 必须让使用者一眼看出不可自动重放，而不是渲染成普通状态文字。
 * rejected 必须保持中性：该状态同时覆盖平台明确拒绝与平台侧本地闸门拦下（零写请求），具体原因在审计原因行展示。
 */
export const formatRepriceStatus = (status: ResaleRepriceStatus | string): string => RESALE_REPRICE_STATUS_LABELS[status as ResaleRepriceStatus] ?? status;

/**
 * formatRepricePlatformContact 把改价审计是否联系过平台转换为展示文本。
 * 服务端该字段的语义是「是否联系过平台（含读取快照，计入频率统计）」，不等于「已发出改价写请求」；
 * 写成「已发出改价请求」会与「平台零写请求」的审计原因自相矛盾，因此只陈述联系事实。
 * 应用层本地闸门拦下时平台零请求，必须与联系过平台的尝试一眼区分。
 */
export const formatRepricePlatformContact = (platformContacted: boolean): string => (platformContacted ? '已联系平台' : '平台零请求');
