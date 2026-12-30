import type { LibraryImageIDPickerComponent } from '../../../shared/ui/imageSource';
import type { ResaleCandidate, ResaleMarketSample, ResaleRiskFlag } from './types';

/**
 * ResaleAssistConfidence 是视觉与 OCR 建议的置信标记取值；服务端只保留 high / medium / low，其余一律归为 low。
 * 缺省与未知取值按 low 处理，页面必须提示人工核对，绝不能因为缺少标记而当作高置信。
 */
export type ResaleAssistConfidence = 'high' | 'medium' | 'low';

/**
 * ResaleVisionPrefill 是验货视觉预填建议的 UI 模型。
 * 本模型刻意不含任何通过或不通过字段：结论只能由使用者核对实物后提交验货记录产生。
 */
export interface ResaleVisionPrefill {
  /** appearance 是外观描述建议，只描述画面可见外观，不对真实成色下结论。 */
  appearance: string;
  /** suspectedDefects 是疑似瑕疵清单建议，供使用者逐项核对实物。 */
  suspectedDefects: string;
  /** accessories 是画面中可见的配件清单建议，供与采购台账比对。 */
  accessories: string;
  /** serialNo 是画面中可辨认的序列号建议；无法辨认时为空串，必须人工抄录。 */
  serialNo: string;
  /** confidence 是字段名到置信标记的映射；缺省视为 low，空时为空对象。 */
  confidence: Record<string, ResaleAssistConfidence>;
  /** notes 是待人工核对的提示，包含视觉局限与不确定项；无提示时为空数组。 */
  notes: string[];
  /** isPrefillSuggestion 恒为 true，表示这是预填建议而不是验货结论。 */
  isPrefillSuggestion: boolean;
}

/**
 * ResaleShippingLabelOCR 是快递面单识别建议的 UI 模型。
 * 本模型不含任何已提交或已确认字段：识别结果只回填订单编辑表单草稿，保存仍走既有订单更新端点。
 */
export interface ResaleShippingLabelOCR {
  /** trackingNo 是识别出的运单号建议；无法识别时为空串，必须人工抄录。 */
  trackingNo: string;
  /** carrier 是识别出的承运商建议；无法识别时为空串，由使用者选择。 */
  carrier: string;
  /** confidence 是字段名到置信标记的映射；缺省视为 low，空时为空对象。 */
  confidence: Record<string, ResaleAssistConfidence>;
  /** notes 是待人工核对的提示，包含图像清晰度与不确定项；无提示时为空数组。 */
  notes: string[];
  /** isSuggestion 恒为 true，表示这是表单建议而不是已提交的发货事实。 */
  isSuggestion: boolean;
}

/**
 * ResaleConformalBandStatus 是单批保守经验分位区间的确定性结论取值。
 * 只有 ok 时金额才有意义；非 ok 时三个金额恒为 0，页面不得把它们渲染成「价格为零」。
 */
export type ResaleConformalBandStatus = 'ok' | 'insufficient' | 'low_confidence' | 'all_noise';

/**
 * ResaleConformalPriceBand 是单批有限样本经验分位区间的 UI 模型。
 * 这是「单批有限样本经验分位近似」，不是时间序列共形、不是在线共形；金额单位一律是分。
 */
export interface ResaleConformalPriceBand {
  /** status 是确定性结论取值；只有 ok 时金额才可被采信。 */
  status: ResaleConformalBandStatus;
  /** validSamples 是参与分位计算的有效样本条数（价格为正且未被剔除）。 */
  validSamples: number;
  /** lowerCents 是保守下界，单位为分；非 ok 状态时为 0。选品保守估价与残值保底只允许采信该值。 */
  lowerCents: number;
  /** upperCents 是上界，单位为分；非 ok 状态时为 0。仅用于展示与宽度判断，不参与保底。 */
  upperCents: number;
  /** medianCents 是同一批有效样本的中位数，单位为分；非 ok 状态时为 0。 */
  medianCents: number;
  /** relativeWidthBps 是区间相对宽度，单位为万分比；中位数为 0 时该字段为 0，不代表宽度为零。 */
  relativeWidthBps: number;
  /** reason 是拒答时的中文原因；ok 状态时为空串。 */
  reason: string;
}

/** ResaleDenoiseSampleResult 是单条已落库样本的去噪结论；样本原样返回便于页面直接展示标题与价格。 */
export interface ResaleDenoiseSampleResult {
  /** sample 是原始已落库行情样本；不含任何卖家隐私或凭证。 */
  sample: ResaleMarketSample;
  /** keep 表示该样本是否保留为有效行情样本。 */
  keep: boolean;
  /** reason 是中文判定理由；保留时为空串，剔除时写明噪声类别（配件/壳膜/坏机/锁机/求购贴/不匹配配置/缺价）。 */
  reason: string;
}

/**
 * ResaleMarketDenoise 是一次行情去噪的完整结论 UI 模型。
 * 全程零平台请求、不落库、不改任何既有统计语义；一次用户操作最多对应一次模型请求。
 */
export interface ResaleMarketDenoise {
  /** keyword 是规范化后的关键词。 */
  keyword: string;
  /** results 是与本次入参样本逐条对应的去噪结论，顺序与入参一致；无样本时为空数组。 */
  results: ResaleDenoiseSampleResult[];
  /** keptCount 是保留为有效行情的样本条数。 */
  keptCount: number;
  /** droppedCount 是作为噪声剔除的样本条数。 */
  droppedCount: number;
  /** degraded 表示本次是否走了确定性规则降级（模型未配置或调用失败）。 */
  degraded: boolean;
  /** degradedReason 是降级原因的中文说明；未降级时为空串。 */
  degradedReason: string;
  /** band 是基于去噪后有效样本计算的单批保守经验分位区间；status 非 ok 时金额不得被采信。 */
  band: ResaleConformalPriceBand;
  /** notes 是固定追加的说明（例如降级提示），页面必须展示；无说明时为空数组。 */
  notes: string[];
}

/**
 * ResalePricingAdvice 是单张采购单的三档定价建议 UI 模型。
 * 金额单位一律是分；任何一档都不低于冻结底价，底价绝不进入任何 AI 提示词。
 */
export interface ResalePricingAdvice {
  /** purchaseId 是建议对应的采购单主键。 */
  purchaseId: number;
  /** floorCents 是冻结成本底价，单位为分；三档建议的绝对下界。 */
  floorCents: number;
  /** listPriceCents 是挂牌价建议，单位为分：心理成交价加上砍价缓冲，且不低于底价。 */
  listPriceCents: number;
  /** targetPriceCents 是心理成交价建议，单位为分：预期售价与保守下界中较高者，且不低于底价。 */
  targetPriceCents: number;
  /** marketLowerCents 是行情保守下界，单位为分；没有可用行情或区间被拒答时为 0。 */
  marketLowerCents: number;
  /** marketUpperCents 是行情上界，单位为分；没有可用行情或区间被拒答时为 0。仅供展示，不参与保底。 */
  marketUpperCents: number;
  /** bandStatus 是行情区间的确定性结论取值；非 ok 时行情上下界必为 0。 */
  bandStatus: ResaleConformalBandStatus;
  /** notes 是需要展示给使用者的中文说明，包含行情不可用等降级提示；无说明时为空数组。 */
  notes: string[];
}

/**
 * ResaleCandidateWithImages 是带实拍图的候选录入结果；duplicateOf 只在录入响应里非空。
 * 红旗与重复提示来自同一个录入响应：红旗是确定性规则产物，不依赖 AI 解析成败。
 */
export interface ResaleCandidateWithImages {
  /** candidate 是录入成功后的候选；解析降级仍属于成功录入，降级原因写在候选 notes 里。 */
  candidate: ResaleCandidate;
  /** duplicateOf 是与本次录入构成重复的既有候选主键；不阻断录入、不返回 409，仅强提醒使用者。 */
  duplicateOf: number[];
}

/** ResaleRiskFlagPanelProps 描述候选卡片内红旗与重复提示面板接收的属性。 */
export interface ResaleRiskFlagPanelProps {
  /** riskFlags 是该候选命中的红旗信号；无红旗时为空数组，面板因此不渲染红旗列表。 */
  riskFlags: ResaleRiskFlag[];
  /** duplicateOf 是与该候选构成重复的既有候选主键；列表与单条响应恒为空数组，只有录入响应会填充。 */
  duplicateOf: number[];
}

/** ResaleCandidateEntryPanelProps 描述候选录入面板接收的属性；选图器由应用壳按需注入。 */
export interface ResaleCandidateEntryPanelProps {
  /** saving 表示候选录入请求是否正在进行，用于禁用重复提交。 */
  saving: boolean;
  /** libraryImageIDPicker 是应用壳按需注入的多选图片库选择器；缺省时面板不显示选图入口，只能纯文本录入。 */
  libraryImageIDPicker?: LibraryImageIDPickerComponent;
  /** onSubmit 提交原文与实拍图主键；成功后 resolve 并由页面清空面板，失败后 reject 以便面板保留用户输入。 */
  onSubmit: (rawText: string, imageIDs: number[]) => Promise<void>;
  /** onInvalid 在原文与图片同时为空或超限时由面板写入页内提示；面板内不自己渲染提示，避免出现第二个 role="status"。 */
  onInvalid: (message: string) => void;
}

/** ResaleVisionPrefillPanelProps 描述验货编辑器内视觉预填建议面板接收的属性。 */
export interface ResaleVisionPrefillPanelProps {
  /** prefill 是最近一次成功的视觉预填建议；null 表示尚未生成建议，面板因此只渲染触发入口。 */
  prefill: ResaleVisionPrefill | null;
  /** loading 表示视觉预填请求是否正在进行。 */
  loading: boolean;
  /** error 是最近一次视觉预填失败的用户可见错误；空串表示没有失败。 */
  error: string;
  /** imageIDs 是当前验货草稿中的实拍图主键；为空时点击触发只给出本地提示，不调用 onRequest。 */
  imageIDs: number[];
  /** onRequest 用当前草稿里的实拍图主键发起一次视觉预填；图片为空时由面板先写入提示而不发起必然被拒的请求。 */
  onRequest: (imageIDs: number[]) => void;
  /** onApply 把建议写回验货草稿；只回填草稿，绝不自动提交验货记录。 */
  onApply: (prefill: ResaleVisionPrefill) => void;
}

/** ResaleMarketDenoisePanelProps 描述行情页去噪与保守区间面板接收的属性。 */
export interface ResaleMarketDenoisePanelProps {
  /** keyword 是当前关键词输入；去噪只读该关键词已落库样本，零平台请求。 */
  keyword: string;
  /** denoise 是最近一次成功的去噪结论；null 表示尚未执行，面板因此只渲染触发入口。 */
  denoise: ResaleMarketDenoise | null;
  /** loading 表示去噪请求是否正在进行。 */
  loading: boolean;
  /** error 是最近一次去噪失败的用户可见错误；空串表示没有失败。 */
  error: string;
  /** onRequest 发起一次去噪；关键词为空时由面板先写入提示而不发起必然被拒的请求。 */
  onRequest: () => void;
}

/** ResalePricingAdvicePanelProps 描述采购台账卡片内三档定价建议面板接收的属性。 */
export interface ResalePricingAdvicePanelProps {
  /** purchaseId 是建议对应的采购单主键。 */
  purchaseId: number;
  /** advice 是最近一次成功的三档定价建议；null 表示尚未生成建议，面板因此只渲染触发入口。 */
  advice: ResalePricingAdvice | null;
  /** loading 表示定价建议请求是否正在进行。 */
  loading: boolean;
  /** error 是最近一次定价建议失败的用户可见错误；空串表示没有失败。 */
  error: string;
  /** onRequest 发起一次三档定价建议；全程零平台请求、不改价、不向买家暴露。 */
  onRequest: (purchaseId: number) => void;
}

/** RESALE_ASSIST_IMAGE_MAX 是候选附图、视觉预填与面单 OCR 共用的单次图片张数上限，与服务端校验一致。 */
export const RESALE_ASSIST_IMAGE_MAX = 20;

/** RESALE_MARKET_DENOISE_LIMIT 是单次行情去噪的样本条数硬上限，与服务端 MaxMarketDenoiseSamples 一致。 */
export const RESALE_MARKET_DENOISE_LIMIT = 30;

/** RESALE_MARKET_KEYWORD_MAX_CHARS 是行情关键词的字符上限，与服务端校验一致。 */
export const RESALE_MARKET_KEYWORD_MAX_CHARS = 60;

/** RESALE_ASSIST_CONFIDENCE_LEVEL_LABELS 保存置信标记到中文标签的固定映射；未知标记由调用方回落到原始取值。 */
export const RESALE_ASSIST_CONFIDENCE_LEVEL_LABELS: Readonly<Record<ResaleAssistConfidence, string>> = {
  high: '高',
  medium: '中',
  low: '低',
};

/** RESALE_VISION_PREFILL_FIELD_LABELS 保存视觉预填字段名到中文标签的固定映射；键名与视觉提示词约定的字段名一致。 */
export const RESALE_VISION_PREFILL_FIELD_LABELS: Readonly<Record<string, string>> = {
  appearance: '外观',
  suspectedDefects: '疑似瑕疵',
  accessories: '配件',
  serialNo: '序列号',
};

/** RESALE_OCR_FIELD_LABELS 保存面单识别字段名到中文标签的固定映射；键名与 OCR 提示词约定的字段名一致。 */
export const RESALE_OCR_FIELD_LABELS: Readonly<Record<string, string>> = {
  trackingNo: '运单号',
  carrier: '承运商',
};

/** RESALE_CONFORMAL_BAND_STATUS_LABELS 保存保守区间结论到中文标签的固定映射；未知取值由调用方回落到原始标识。 */
export const RESALE_CONFORMAL_BAND_STATUS_LABELS: Readonly<Record<ResaleConformalBandStatus, string>> = {
  ok: '可采信',
  insufficient: '有效样本不足',
  low_confidence: '区间过宽，已拒答',
  all_noise: '全部为噪声样本',
};

/** RESALE_ASSIST_PREFILL_NOTICE 是预填建议面板的固定声明；预填建议永远不等于验货结论，必须原样展示。 */
export const RESALE_ASSIST_PREFILL_NOTICE = '以上为视觉预填建议，非验货结论，最终通过或不通过须人工核对后提交';

/** RESALE_ASSIST_OCR_NOTICE 是面单识别面板的固定声明；识别结果只回填表单草稿，保存仍由使用者确认。 */
export const RESALE_ASSIST_OCR_NOTICE = '以上为面单识别建议，请人工核对单号与承运商后点击保存';

/** RESALE_ASSIST_CONFORMAL_NOTICE 是保守区间的固定声明；这是单批有限样本经验分位近似，不是时间序列共形。 */
export const RESALE_ASSIST_CONFORMAL_NOTICE = '区间为单批有限样本经验分位近似，非时间序列共形；只有「可采信」时下界才可用于保守估价与残值保底';

/** ResaleCandidateEntryHookResult 描述带图候选录入 Hook 返回的状态与动作。 */
export interface ResaleCandidateEntryHookResult {
  /** saving 表示一次录入请求正在进行，用于禁用重复提交。 */
  saving: boolean;
  /** submit 提交原文与实拍图主键；成功返回录入结果并触发刷新回调，在飞守卫拦截或请求取消时返回 null，真实失败 reject。 */
  submit: (rawText: string, imageIDs: number[]) => Promise<ResaleCandidateWithImages | null>;
}

/** ResaleVisionPrefillHookResult 描述验货视觉预填 Hook 返回的建议、状态与动作。 */
export interface ResaleVisionPrefillHookResult {
  /** prefill 是最近一次成功的预填建议；尚未生成或切换采购单后为 null。 */
  prefill: ResaleVisionPrefill | null;
  /** loading 表示视觉预填请求正在进行。 */
  loading: boolean;
  /** error 是最近一次失败的用户可见原因或本地校验提示；空串表示无错误。 */
  error: string;
  /** request 对指定实拍图发起一次视觉预填；校验失败或上游失败只写 error，不抛出未处理拒绝。 */
  request: (imageIDs: number[]) => Promise<void>;
  /** reset 清空当前建议与错误并取消在飞请求，关闭编辑器时调用。 */
  reset: () => void;
}

/** ResaleMarketDenoiseHookResult 描述行情去噪 Hook 返回的结论、状态与动作。 */
export interface ResaleMarketDenoiseHookResult {
  /** denoise 是最近一次成功的去噪结论；尚未执行时为 null。 */
  denoise: ResaleMarketDenoise | null;
  /** loading 表示去噪请求正在进行。 */
  loading: boolean;
  /** error 是最近一次失败的用户可见原因或本地校验提示；空串表示无错误。 */
  error: string;
  /** request 按关键词读取已落库样本做一次去噪；全程零平台请求，失败只写 error 不抛出。 */
  request: (keyword: string) => Promise<void>;
  /** reset 清空当前去噪结论与错误并取消在飞请求。 */
  reset: () => void;
}

/** ResalePricingAdviceHookResult 描述按采购单主键隔离的三档定价建议 Hook 返回状态与动作。 */
export interface ResalePricingAdviceHookResult {
  /** adviceByPurchase 保存各采购单最近一次成功的三档建议，键为采购单主键，互不串台。 */
  adviceByPurchase: Record<number, ResalePricingAdvice>;
  /** loadingByPurchase 保存各采购单建议请求是否在飞，键为采购单主键。 */
  loadingByPurchase: Record<number, boolean>;
  /** errorByPurchase 保存各采购单最近一次建议失败原因，键为采购单主键；无错误时对应键不存在或为空串。 */
  errorByPurchase: Record<number, string>;
  /** request 为指定采购单发起一次三档定价建议；同一采购单在飞时忽略重复触发，不同采购单互不影响。 */
  request: (purchaseId: number) => Promise<void>;
}
