/** RESALE_DRAFT_SECONDARY_ACTION_CLASS 是草稿页面次级操作按钮的共用样式，保持编辑、下架、改价与选择器入口的视觉层级一致。 */
export const RESALE_DRAFT_SECONDARY_ACTION_CLASS = 'inline-flex items-center gap-1.5 rounded-lg bg-slate-100 px-3 py-2 text-xs font-bold text-slate-700 disabled:opacity-50';

/** RESALE_DRAFT_FIELD_LABEL_CLASS 是采购单选择与草稿编辑器字段标签的统一样式。 */
export const RESALE_DRAFT_FIELD_LABEL_CLASS = 'block text-sm font-bold text-gray-800';

/** RESALE_DRAFT_FIELD_INPUT_CLASS 是草稿页面单行输入框与下拉框的统一样式。 */
export const RESALE_DRAFT_FIELD_INPUT_CLASS = 'ios-input w-full rounded-xl px-4 py-3';

/** RESALE_DRAFT_CARD_CLASS 是采购单选择区、草稿卡片与改价审计区共用的卡片外观。 */
export const RESALE_DRAFT_CARD_CLASS = 'rounded-3xl border border-slate-200 bg-white p-5 shadow-sm';

/** RESALE_DRAFT_DEGRADED_PREFIX 提醒使用者当前文案来自确定性降级模板，发布前必须人工审核。 */
export const RESALE_DRAFT_DEGRADED_PREFIX = '文案非 AI 生成，需人工审核后才能发布：';

/**
 * parseDraftMoneyCents 把元字符串解析为分，解析失败返回 null。
 * 口径与服务端金额解析逐条对齐：允许 ¥/￥ 前缀与正负号、整数部分必须非空且全为数字、小数最多两位。
 * 服务端对整数部分为空的输入（如「.5」）与三位小数一律报错，页面必须提前拦住而不是发出必然被拒的请求。
 */
export const parseDraftMoneyCents = (/* raw 是输入框中的元字符串，允许货币符号与正负号。 */ raw: string): number | null => {
  // trimmed 是去除首尾空白后的金额文本；空串表示该字段留空，按 0 分处理。
  const trimmed = raw.trim();
  if (trimmed === '') return 0;
  // withoutSymbol 是剥掉货币符号后的金额文本；平台金额允许带 ¥ 或 ￥。
  const withoutSymbol = trimmed.replace(/^[¥￥]/u, '');
  // negative 记录金额是否带负号；负号只允许出现在最前面。
  const negative = withoutSymbol.startsWith('-');
  // unsigned 是剥掉正负号后的金额文本，其余字符继续接受严格格式校验。
  const unsigned = negative || withoutSymbol.startsWith('+') ? withoutSymbol.slice(1) : withoutSymbol;
  // parts 是按小数点切分后的整数部分与小数部分；超过一段说明出现了多个小数点。
  const parts = unsigned.split('.');
  if (parts.length > 2) return null;
  // yuanText 是整数部分文本；必须全为数字且非空，与服务端严格解析口径一致。
  const yuanText = parts[0].trim();
  if (!/^\d+$/u.test(yuanText)) return null;
  // fracText 是小数部分文本；缺省为空串，随后补齐到两位。
  const fracText = parts.length === 2 ? parts[1].trim() : '';
  if (fracText.length > 2) return null;
  if (!/^\d*$/u.test(fracText)) return null;
  // cents 是解析出的金额，单位为分；小数部分不足两位时按补零处理。
  const cents = Number.parseInt(yuanText, 10) * 100 + Number.parseInt(fracText.padEnd(2, '0'), 10);
  return negative ? -cents : cents;
};

/**
 * describeRepriceFailure 把一次改价失败翻译成使用者可执行的中文提示。
 * 状态码语义来自服务端错误映射：400 为请求非法，429 为频率受限，409 为闸门拦截或结果不确定；
 * 其余失败一律按最保守的人工核对处理。每种情况都可能已经追加审计，因此不得诱导使用者直接重试。
 */
export const describeRepriceFailure = (/* error 是本次改价抛出的原始错误，可能携带共享客户端的 HTTP 状态码。 */ error: unknown): string => {
  // statusCandidate 是错误对象上可能存在的 HTTP 状态码字段；非契约错误可以没有该字段。
  const statusCandidate = (error as { /* status 是共享 HTTP 客户端契约错误暴露的只读状态码。 */ status?: unknown } | null)?.status;
  // status 是服务端返回的 HTTP 状态码；缺字段或非数字时按 0 落入最保守分支。
  const status = typeof statusCandidate === 'number' ? statusCandidate : 0;
  // message 是服务端统一错误 envelope 给出的用户可见文案，不含凭证与平台原始错误文本。
  const message = error instanceof Error ? error.message : '未知错误';
  if (status === 400) return `改价请求被拒绝：${message}。本次尝试已写入改价审计。`;
  if (status === 429) return `改价频率受限：${message}。请等待后再试，本次尝试已写入改价审计。`;
  if (status === 409) return `改价被拦下或结果不确定：${message}。禁止自动重放，请先查看改价审计并人工核对。`;
  return `改价失败：${message}。本次尝试已写入改价审计，禁止自动重放，请人工核对平台当前售价。`;
};
