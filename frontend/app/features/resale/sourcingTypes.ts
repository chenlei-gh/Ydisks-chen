/**
 * 货源平台导入与厂家直发待采购队列的 UI 领域类型、标签与纯函数。
 * 本文件不导入任何传输契约；snake_case 到 camelCase 的转换集中在 sourcingApi.ts 完成。
 * 所有金额在 UI 模型中统一为整数分，时间统一为 Unix 秒；列表任务只持有脱敏收件字段。
 */

/** SourcingPlatform 是系统预留的货源平台标识；首期仅开放人工录入，官方 API 均未启用。 */
export type SourcingPlatform = '1688' | 'pdd_wholesale' | 'yiwugo';

/** SourcingImportMode 是货源录入方式；manual 为纯人工填写，semi_auto 为人工粘贴解析后核对录入。 */
export type SourcingImportMode = 'manual' | 'semi_auto';

/** SourcingOfferStatus 是货源条目状态；archived 的货源禁止新建或更新直发映射。 */
export type SourcingOfferStatus = 'active' | 'archived';

/** DropshipTaskStatus 是后端已知的六种直发任务状态；其中 upstream_shipped 与 shipped_on_xianyu 为 Phase 3 预留状态。 */
export type DropshipTaskStatus =
  | 'pending_purchase'
  | 'upstream_ordered'
  | 'upstream_shipped'
  | 'shipped_on_xianyu'
  | 'needs_review'
  | 'cancelled';

/** DropshipReviewTarget 是人工核查接口允许写入的三种目标状态。 */
export type DropshipReviewTarget = 'needs_review' | 'cancelled' | 'pending_purchase';

/** SourcingStatusFilter 是货源列表状态筛选；all 表示不过滤状态。 */
export type SourcingStatusFilter = SourcingOfferStatus | 'all';

/** DropshipStatusFilter 是直发任务列表状态筛选；all 表示不过滤状态。 */
export type DropshipStatusFilter = DropshipTaskStatus | 'all';

/** ResaleSourcingProvider 是货源平台能力描述的 UI 模型。 */
export interface ResaleSourcingProvider {
  /** platform 是平台标识。 */
  platform: string;
  /** displayName 是平台中文展示名。 */
  displayName: string;
  /** manualEnabled 表示是否允许人工/半自动导入。 */
  manualEnabled: boolean;
  /** apiEnabled 表示官方 API 自动拉取是否已启用；当前恒为 false。 */
  apiEnabled: boolean;
  /** statusNote 是平台当前能力边界说明。 */
  statusNote: string;
}

/** ResaleSourcingOffer 是一条货源商品的 UI 模型，金额单位为分。 */
export interface ResaleSourcingOffer {
  /** id 是货源主键。 */
  id: number;
  /** platform 是货源平台标识。 */
  platform: string;
  /** sourceItemId 是上游商品标识。 */
  sourceItemId: string;
  /** title 是货源商品标题。 */
  title: string;
  /** sourceUrl 是上游商品 http(s) 链接，供人工点击跳转下单。 */
  sourceUrl: string;
  /** costCents 是上游单件进价（分）。 */
  costCents: number;
  /** shippingCents 是上游单件运费（分）。 */
  shippingCents: number;
  /** moq 是最小起批量。 */
  moq: number;
  /** skus 是规格标签列表。 */
  skus: string[];
  /** imageIds 是本地图片库图片 ID 字符串列表，至少一张。 */
  imageIds: string[];
  /** importMode 是录入方式原文。 */
  importMode: string;
  /** riskFlags 是标题/规格/备注命中的风险标记代码列表。 */
  riskFlags: string[];
  /** status 是货源状态原文。 */
  status: string;
  /** notes 是人工备注。 */
  notes: string;
  /** createdAt 是创建时间（Unix 秒）。 */
  createdAt: number;
  /** updatedAt 是最近更新时间（Unix 秒）。 */
  updatedAt: number;
}

/** CreateSourcingOfferInput 是适配器创建货源时接收的已校验入参，金额已换算为分。 */
export interface CreateSourcingOfferInput {
  /** platform 是货源平台标识。 */
  platform: SourcingPlatform;
  /** sourceItemId 是上游商品标识。 */
  sourceItemId: string;
  /** title 是货源标题。 */
  title: string;
  /** sourceUrl 是已通过 http(s) 校验的上游链接。 */
  sourceUrl: string;
  /** costCents 是单件进价（分，非负）。 */
  costCents: number;
  /** shippingCents 是运费（分，非负）。 */
  shippingCents: number;
  /** moq 是最小起批量（大于等于 1）。 */
  moq: number;
  /** skus 是去空去重后的规格列表。 */
  skus: string[];
  /** imageIds 是本地图片库图片 ID 字符串列表（至少一张）。 */
  imageIds: string[];
  /** importMode 是录入方式。 */
  importMode: SourcingImportMode;
  /** notes 是人工备注。 */
  notes: string;
}

/** ResaleDropshipListing 是一条「货源 × 闲鱼商品/规格」直发映射的 UI 模型，金额单位为分。 */
export interface ResaleDropshipListing {
  /** id 是映射主键。 */
  id: number;
  /** offerId 是关联货源主键。 */
  offerId: number;
  /** cookieId 是闲鱼账号标识。 */
  cookieId: string;
  /** itemId 是闲鱼商品标识。 */
  itemId: string;
  /** skuLabel 是绑定的规格标签；空串表示默认规格。 */
  skuLabel: string;
  /** salePriceCents 是闲鱼售价快照（分）。 */
  salePriceCents: number;
  /** costCents 是进价快照（分）。 */
  costCents: number;
  /** shippingCents 是运费快照（分）。 */
  shippingCents: number;
  /** enabled 表示该映射是否参与已付款订单自动入队。 */
  enabled: boolean;
  /** createdAt 是创建时间（Unix 秒）。 */
  createdAt: number;
  /** updatedAt 是最近更新时间（Unix 秒）。 */
  updatedAt: number;
}

/** BindDropshipListingInput 是绑定闲鱼商品的已校验入参；costCents/shippingCents 省略时后端继承货源当前值。 */
export interface BindDropshipListingInput {
  /** cookieId 是闲鱼账号标识（非凭证，仅账号 ID）。 */
  cookieId: string;
  /** itemId 是闲鱼商品标识。 */
  itemId: string;
  /** skuLabel 是规格标签；不填表示默认规格。 */
  skuLabel: string;
  /** salePriceCents 是闲鱼售价（分，非负）。 */
  salePriceCents: number;
  /** costCents 是可选进价覆盖（分）；undefined 表示继承货源进价。 */
  costCents?: number;
  /** shippingCents 是可选运费覆盖（分）；undefined 表示继承货源运费。 */
  shippingCents?: number;
  /** enabled 表示是否立即启用该映射。 */
  enabled: boolean;
}

/**
 * ResaleDropshipTask 是直发待采购任务的列表 UI 模型。
 * 安全红线：本类型刻意只声明脱敏字段，绝不包含 receiverName/receiverPhone/receiverAddress 等明文键。
 */
export interface ResaleDropshipTask {
  /** id 是任务主键。 */
  id: number;
  /** orderId 是关联的闲鱼订单号。 */
  orderId: string;
  /** offerId 是关联货源主键。 */
  offerId: number;
  /** listingId 是命中的直发映射主键。 */
  listingId: number;
  /** cookieId 是卖家账号标识。 */
  cookieId: string;
  /** itemId 是闲鱼商品标识。 */
  itemId: string;
  /** skuLabel 是命中的规格标签。 */
  skuLabel: string;
  /** salePriceCents 是闲鱼售价快照（分）。 */
  salePriceCents: number;
  /** costCents 是进价快照（分）。 */
  costCents: number;
  /** shippingCents 是运费快照（分）。 */
  shippingCents: number;
  /** estimatedProfitCents 是预估毛利（分，可为负）。 */
  estimatedProfitCents: number;
  /** upstreamOrderId 是人工登记的上游采购单号。 */
  upstreamOrderId: string;
  /** status 是任务当前状态原文。 */
  status: string;
  /** reviewReason 是核查、取消或备注说明。 */
  reviewReason: string;
  /** orderStatus 是关联闲鱼订单当前状态。 */
  orderStatus: string;
  /** receiverNameMasked 是脱敏收件人姓名（如 张**）。 */
  receiverNameMasked: string;
  /** receiverPhoneMasked 是脱敏手机号（如 ****1234）。 */
  receiverPhoneMasked: string;
  /** receiverRegion 是粗粒度地区（城市或「仅详情可见」）。 */
  receiverRegion: string;
  /** trackingNo 是本地订单已记录的快递单号；Phase 2 只读展示。 */
  trackingNo: string;
  /** carrier 是本地订单已记录的承运商；Phase 2 只读展示。 */
  carrier: string;
  /** createdAt 是入队时间（Unix 秒）。 */
  createdAt: number;
  /** updatedAt 是最近更新时间（Unix 秒）。 */
  updatedAt: number;
}

/**
 * ResaleDropshipTaskDetail 是点击「查看收件详情」后才拉取的审计详情模型。
 * 只能在详情弹窗生命周期内持有，关闭弹窗或切换任务/筛选时必须立即清空。
 */
export interface ResaleDropshipTaskDetail {
  /** task 是复用脱敏模型的任务基础字段（不含明文）。 */
  task: ResaleDropshipTask;
  /** receiverName 是收件人姓名明文，仅供人工到上游下单时核对。 */
  receiverName: string;
  /** receiverPhone 是收件人手机号明文，仅供人工到上游下单时填写。 */
  receiverPhone: string;
  /** receiverAddress 是收件详细地址明文，仅供人工到上游下单时填写。 */
  receiverAddress: string;
  /** receiverCity 是收件城市。 */
  receiverCity: string;
}

/** ResaleDropshipSyncResult 是一次从本地订单幂等同步直发任务的结果计数。 */
export interface ResaleDropshipSyncResult {
  /** scannedCount 是本次扫描的候选已付款订单数。 */
  scannedCount: number;
  /** createdCount 是本次新建入队的任务数。 */
  createdCount: number;
  /** skippedCount 是已存在或不符合条件的跳过订单数。 */
  skippedCount: number;
}

/** SOURCING_PLATFORM_LABELS 保存已知货源平台的中文名称。 */
export const SOURCING_PLATFORM_LABELS: Readonly<Record<string, string>> = {
  '1688': '1688 批发',
  pdd_wholesale: '拼多多批发',
  yiwugo: '义乌购',
};

/** SOURCING_IMPORT_MODE_LABELS 保存录入方式的中文说明。 */
export const SOURCING_IMPORT_MODE_LABELS: Readonly<Record<string, string>> = {
  manual: '人工录入',
  semi_auto: '粘贴解析后录入',
};

/** SOURCING_RISK_FLAG_LABELS 保存后端风险词标记代码对应的中文徽标文案。 */
export const SOURCING_RISK_FLAG_LABELS: Readonly<Record<string, string>> = {
  brand_ip_review: '品牌/IP 待复核',
  counterfeit_risk: '疑似售假风险',
  medical_or_food: '医药/食品敏感',
  presale_delay: '预售/定制工期',
  virtual_mismatch: '虚拟与实物不匹配',
};

/** SOURCING_OFFER_STATUS_LABELS 保存货源状态中文文案。 */
export const SOURCING_OFFER_STATUS_LABELS: Readonly<Record<string, string>> = {
  active: '启用中',
  archived: '已归档',
};

/** DROPSHIP_TASK_STATUS_LABELS 保存直发任务全部已知状态的中文文案。 */
export const DROPSHIP_TASK_STATUS_LABELS: Readonly<Record<DropshipTaskStatus, string>> = {
  pending_purchase: '待人工采购',
  upstream_ordered: '已登记上游单号',
  upstream_shipped: '上游已发货（预留）',
  shipped_on_xianyu: '闲鱼已发货（预留）',
  needs_review: '待人工核查',
  cancelled: '已取消',
};

/** REVIEW_TARGET_LABELS 保存人工核查目标状态的中文动作文案。 */
export const REVIEW_TARGET_LABELS: Readonly<Record<DropshipReviewTarget, string>> = {
  needs_review: '转人工核查',
  cancelled: '取消任务',
  pending_purchase: '恢复待采购',
};

/**
 * DROPSHIP_REVIEW_TRANSITIONS 镜像后端 dropship.go 中人工核查接口允许的状态迁移。
 * 注意：review 接口不接受 upstream_shipped / shipped_on_xianyu，那些状态不在本表目标中出现。
 */
const DROPSHIP_REVIEW_TRANSITIONS: Readonly<Record<string, readonly DropshipReviewTarget[]>> = {
  pending_purchase: ['needs_review', 'cancelled'],
  upstream_ordered: ['needs_review', 'cancelled'],
  upstream_shipped: ['needs_review'],
  needs_review: ['pending_purchase', 'cancelled'],
  cancelled: [],
  shipped_on_xianyu: [],
};

/** sourcingPlatformLabel 返回平台中文名；未知平台回落到原文。 */
export const sourcingPlatformLabel = (platform: string): string => SOURCING_PLATFORM_LABELS[platform] ?? platform;

/** sourcingRiskFlagLabel 返回风险标记中文说明；未知标记回落到原文。 */
export const sourcingRiskFlagLabel = (flag: string): string => SOURCING_RISK_FLAG_LABELS[flag] ?? flag;

/** dropshipTaskStatusLabel 返回任务状态中文文案；未知状态回落到原文。 */
export const dropshipTaskStatusLabel = (status: string): string => DROPSHIP_TASK_STATUS_LABELS[status as DropshipTaskStatus] ?? status;

/** reviewTargetsForStatus 返回当前任务状态允许通过核查接口写入的目标状态列表；终态返回空数组。 */
export const reviewTargetsForStatus = (status: string): readonly DropshipReviewTarget[] => DROPSHIP_REVIEW_TRANSITIONS[status] ?? [];

/** canRegisterUpstreamOrder 判断任务当前是否允许登记上游采购单号（仅 pending_purchase 允许）。 */
export const canRegisterUpstreamOrder = (status: string): boolean => status === 'pending_purchase';

/**
 * formatCents 把整数分格式化为两位小数的元字符串（不带货币符号，支持负数）。
 * 全程用整数商与余数计算，避免浮点乘除精度误差。
 */
export const formatCents = (cents: number): string => {
  // normalized 是非负安全整数分；非有限数按 0 处理，避免渲染 NaN。
  const normalized = Number.isFinite(cents) ? Math.trunc(cents) : 0;
  // wholeYuan 是整数元部分。
  const wholeYuan = Math.floor(Math.abs(normalized) / 100);
  // remainderCents 是余下的分（0-99）。
  const remainderCents = Math.abs(normalized) % 100;
  return `${normalized < 0 ? '-' : ''}${wholeYuan}.${String(remainderCents).padStart(2, '0')}`;
};

/**
 * parseYuanToCents 把用户输入的元金额字符串解析为非负整数分。
 * 仅接受非负整数或最多两位小数的十进制写法；空串、负数、多余小数位或非数字一律返回 null，绝不抛异常。
 */
export const parseYuanToCents = (raw: string): number | null => {
  // trimmed 是去首尾空白后的输入文本。
  const trimmed = raw.trim();
  if (!/^\d+(?:\.\d{1,2})?$/.test(trimmed)) return null;
  // cents 是按分四舍五入后的整数值。
  const cents = Math.round(Number(trimmed) * 100);
  return Number.isSafeInteger(cents) && cents >= 0 ? cents : null;
};

/**
 * parseSkusInput 把逗号、中文逗号、顿号或换行分隔的规格文本拆成去空白、去重且保留顺序的数组。
 */
export const parseSkusInput = (raw: string): string[] => {
  // seen 记录已收录规格，避免重复。
  const seen = new Set<string>();
  // result 保存按首次出现顺序排列的规格标签。
  const result: string[] = [];
  for (const piece /* piece 是按分隔符切出的单段原始规格文本。 */ of raw.split(/[\n,，、]/)) {
    // trimmed 是单个规格去空白后的文本。
    const trimmed = piece.trim();
    if (trimmed === '' || seen.has(trimmed)) continue;
    seen.add(trimmed);
    result.push(trimmed);
  }
  return result;
};

/** isValidHttpUrl 校验字符串是否为带非空主机名的 http 或 https 地址；拒绝 javascript: 等危险协议。 */
export const isValidHttpUrl = (raw: string): boolean => {
  // trimmed 是去空白后的链接文本。
  const trimmed = raw.trim();
  if (trimmed === '') return false;
  try {
    // parsed 是标准 URL 解析结果。
    const parsed = new URL(trimmed);
    return (parsed.protocol === 'http:' || parsed.protocol === 'https:') && parsed.hostname.trim() !== '';
  } catch {
    return false;
  }
};
