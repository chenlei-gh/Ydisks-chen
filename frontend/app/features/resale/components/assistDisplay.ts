import { RESALE_ASSIST_CONFIDENCE_LEVEL_LABELS } from '../assistTypes';

/**
 * formatAssistCents 把转卖辅助结果中的整数分转换成带人民币符号的元文本。
 * 全部计算保持整数运算，避免浮点乘法造成分位误差；非有限输入按零元兜底，负值保留负号。
 */
export const formatAssistCents = (cents: number): string => {
  if (!Number.isFinite(cents)) return '¥0.00';
  // negative 记录原始分值是否为负，格式化绝对值后再补回负号。
  const negative = cents < 0;
  // absoluteCents 是截去小数部分后的绝对分值，确保元与分都只由整数参与运算。
  const absoluteCents = Math.abs(Math.trunc(cents));
  // wholeYuan 是绝对分值对应的整数元部分。
  const wholeYuan = Math.floor(absoluteCents / 100);
  // remainderCents 是不足一元的分位余数，展示时固定补足两位。
  const remainderCents = absoluteCents % 100;
  return `${negative ? '-' : ''}¥${wholeYuan}.${String(remainderCents).padStart(2, '0')}`;
};

/**
 * formatAssistConfidence 把视觉辅助字段的置信标记转换为中文短标签。
 * high 与 medium 分别显示高与中；缺省、low 及未识别取值一律保守显示低。
 */
export const formatAssistConfidence = (level: string | undefined): string => {
  if (level === 'high' || level === 'medium' || level === 'low') {
    return RESALE_ASSIST_CONFIDENCE_LEVEL_LABELS[level];
  }
  return RESALE_ASSIST_CONFIDENCE_LEVEL_LABELS.low;
};
