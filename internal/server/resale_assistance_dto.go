package server

import (
	resaleapp "xianyu-go/internal/application/resale"
)

// resaleVisionPrefillRequest 是验货视觉预填端点的请求 DTO。
// 图片一律按图片库主键提交：服务端按当前登录用户身份读取即天然含归属校验，外链 URL 不被接受。
type resaleVisionPrefillRequest struct {
	// ImageIDs 是参与视觉预填的实拍图图片库主键集合；至少一张，具体上限与去重由应用层校验。
	ImageIDs []int64 `json:"image_ids"`
}

// resaleShippingLabelOCRRequest 是快递面单 OCR 端点的请求 DTO。
// 本端点只接收图片库主键，不接收运单号或承运商：识别结果恒为表单建议，绝不写库也不提交发货。
type resaleShippingLabelOCRRequest struct {
	// ImageIDs 是待识别的面单或揽收截图的图片库主键集合；至少一张，具体上限与去重由应用层校验。
	ImageIDs []int64 `json:"image_ids"`
}

// resaleMarketDenoiseRequest 是行情样本去噪端点的请求 DTO。
// 本端点零平台请求：只按关键词读已落库样本，绝不触发搜索、翻页或任何平台请求。
type resaleMarketDenoiseRequest struct {
	// Keyword 是要读取已落库样本的关键词；去除首尾空白后不能为空，长度上限由应用层校验。
	Keyword string `json:"keyword"`
	// Limit 是本次参与去噪的样本条数上限；省略或非正值表示取单次硬上限，超出硬上限返回 400。
	Limit int `json:"limit"`
}

// resaleVisionPrefillResponse 是验货视觉预填建议的响应 DTO。
// 本 DTO 不含任何通过或不通过字段：结论只能由使用者核对实物后提交验货记录产生。
type resaleVisionPrefillResponse struct {
	// Appearance 是外观描述建议，只描述可见外观，不对真实成色下结论。
	Appearance string `json:"appearance"`
	// SuspectedDefects 是疑似瑕疵清单建议，供使用者逐项核对实物。
	SuspectedDefects string `json:"suspected_defects"`
	// Accessories 是画面中可见的配件清单建议，供与采购台账比对。
	Accessories string `json:"accessories"`
	// SerialNo 是画面中可辨认的序列号建议；无法辨认时为空串，必须人工抄录。
	SerialNo string `json:"serial_no"`
	// Confidence 是字段名到置信度的映射，取值 high / medium / low；缺省视为 low。
	Confidence map[string]string `json:"confidence"`
	// Notes 是待人工核对的提示，包含视觉局限与不确定项；无提示时为空数组。
	Notes []string `json:"notes"`
	// IsPrefillSuggestion 恒为 true，表示这是预填建议而不是验货结论。
	IsPrefillSuggestion bool `json:"is_prefill_suggestion"`
}

// resaleShippingLabelOCRResponse 是面单识别建议的响应 DTO。
// 本 DTO 不含任何已提交或已确认字段：识别结果只回填表单草稿，保存仍走既有订单更新端点。
type resaleShippingLabelOCRResponse struct {
	// TrackingNo 是识别出的运单号建议；无法识别时为空串，必须人工抄录。
	TrackingNo string `json:"tracking_no"`
	// Carrier 是识别出的承运商建议；无法识别时为空串，由使用者选择。
	Carrier string `json:"carrier"`
	// Confidence 是字段名到置信度的映射，取值 high / medium / low；缺省视为 low。
	Confidence map[string]string `json:"confidence"`
	// Notes 是待人工核对的提示，包含图像清晰度与不确定项；无提示时为空数组。
	Notes []string `json:"notes"`
	// IsSuggestion 恒为 true，表示这是表单建议而不是已提交的发货事实。
	IsSuggestion bool `json:"is_suggestion"`
}

// resaleConformalPriceBandResponse 是单批有限样本经验分位区间的响应 DTO。
// 金额一律为分单位的整数：保守下界是残值保底的判断依据，经元字符串换算会失去可核对性；
// 非 ok 状态时三个金额恒为 0，不得被采信。
type resaleConformalPriceBandResponse struct {
	// Status 是确定性结论取值：ok / insufficient / low_confidence / all_noise；只有 ok 时金额才有意义。
	Status string `json:"status"`
	// ValidSamples 是参与分位计算的有效样本条数（价格为正且未被剔除）。
	ValidSamples int `json:"valid_samples"`
	// LowerCents 是保守下界，单位为分；非 ok 状态时为 0。选品保守估价与残值保底只允许采信该值。
	LowerCents int64 `json:"lower_cents"`
	// UpperCents 是上界，单位为分；非 ok 状态时为 0。仅用于展示与宽度判断，不参与保底。
	UpperCents int64 `json:"upper_cents"`
	// MedianCents 是同一批有效样本的中位数，单位为分；非 ok 状态时为 0。
	MedianCents int64 `json:"median_cents"`
	// RelativeWidthBps 是区间相对宽度，单位为万分比；中位数为 0 时该字段为 0，不代表宽度为零。
	RelativeWidthBps int `json:"relative_width_bps"`
	// Reason 是拒答时的中文原因；ok 状态时为空串。
	Reason string `json:"reason"`
}

// resaleDenoiseSampleResultResponse 是单条样本去噪结论的响应 DTO。
// 样本原样返回便于前端直接展示标题与价格；不含任何卖家隐私或凭证。
type resaleDenoiseSampleResultResponse struct {
	// Sample 是原始已落库样本。
	Sample resaleMarketSampleResponse `json:"sample"`
	// Keep 表示该样本是否保留为有效行情样本。
	Keep bool `json:"keep"`
	// Reason 是中文判定理由；保留时为空串，剔除时写明噪声类别。
	Reason string `json:"reason"`
}

// resaleMarketDenoiseResponse 是一次行情去噪的完整结论响应 DTO。
// 本响应只读已落库样本、零平台请求、不落库、不改任何既有统计语义。
type resaleMarketDenoiseResponse struct {
	// Keyword 是规范化后的关键词。
	Keyword string `json:"keyword"`
	// Results 是与本次入参样本逐条对应的去噪结论，顺序与入参一致；无样本时为空数组。
	Results []resaleDenoiseSampleResultResponse `json:"results"`
	// KeptCount 是保留为有效行情的样本条数。
	KeptCount int `json:"kept_count"`
	// DroppedCount 是作为噪声剔除的样本条数。
	DroppedCount int `json:"dropped_count"`
	// Degraded 表示本次是否走了确定性规则降级（模型未配置或调用失败）。
	Degraded bool `json:"degraded"`
	// DegradedReason 是降级原因的中文说明；未降级时为空串。
	DegradedReason string `json:"degraded_reason"`
	// Band 是基于去噪后有效样本计算的单批保守经验分位区间。
	Band resaleConformalPriceBandResponse `json:"band"`
	// Notes 是固定追加的说明（例如降级提示），前端必须展示；无说明时为空数组。
	Notes []string `json:"notes"`
}

// resalePricingAdviceResponse 是单张采购单三档定价建议的响应 DTO。
// 金额一律为分单位的整数：任何一档都不低于冻结底价，浮点换算会破坏这条不变式的前端核对能力；
// 底价绝不进入任何 AI 提示词。
type resalePricingAdviceResponse struct {
	// PurchaseID 是建议对应的采购单主键。
	PurchaseID int64 `json:"purchase_id"`
	// FloorCents 是冻结成本底价，单位为分；三档建议的绝对下界。
	FloorCents int64 `json:"floor_cents"`
	// ListPriceCents 是挂牌价建议，单位为分：心理成交价加上砍价缓冲，且不低于底价。
	ListPriceCents int64 `json:"list_price_cents"`
	// TargetPriceCents 是心理成交价建议，单位为分：预期售价与保守下界中较高者，且不低于底价。
	TargetPriceCents int64 `json:"target_price_cents"`
	// MarketLowerCents 是行情保守下界，单位为分；没有可用行情或区间被拒答时为 0。
	MarketLowerCents int64 `json:"market_lower_cents"`
	// MarketUpperCents 是行情上界，单位为分；没有可用行情或区间被拒答时为 0。仅供展示，不参与保底。
	MarketUpperCents int64 `json:"market_upper_cents"`
	// BandStatus 是行情区间的确定性结论取值；非 ok 时行情上下界必为 0。
	BandStatus string `json:"band_status"`
	// Notes 是需要展示给使用者的中文说明，包含行情不可用等降级提示；无说明时为空数组。
	Notes []string `json:"notes"`
}

// newResaleVisionPrefillResponse 把应用层验货预填建议转换为响应 DTO。
// Confidence 与 Notes 在应用层已收敛为非 nil，但这里仍做归一化，避免未来应用层改动把 null 泄漏到 array/object 契约。
func newResaleVisionPrefillResponse(prefill resaleapp.InspectionVisionPrefill) resaleVisionPrefillResponse {
	// confidence 保存非 nil 的置信度映射；nil 输入归一化为空对象。
	confidence := prefill.Confidence
	if confidence == nil {
		confidence = map[string]string{}
	}
	// notes 保存非 nil 的待核对提示；nil 输入归一化为空数组。
	notes := prefill.Notes
	if notes == nil {
		notes = []string{}
	}
	return resaleVisionPrefillResponse{
		Appearance:          prefill.Appearance,
		SuspectedDefects:    prefill.SuspectedDefects,
		Accessories:         prefill.Accessories,
		SerialNo:            prefill.SerialNo,
		Confidence:          confidence,
		Notes:               notes,
		IsPrefillSuggestion: prefill.IsPrefillSuggestion,
	}
}

// newResaleShippingLabelOCRResponse 把应用层面单识别建议转换为响应 DTO。
// Confidence 与 Notes 在应用层已收敛为非 nil，但这里仍做归一化，避免未来应用层改动把 null 泄漏到 array/object 契约。
func newResaleShippingLabelOCRResponse(ocr resaleapp.ShippingLabelOCR) resaleShippingLabelOCRResponse {
	// confidence 保存非 nil 的置信度映射；nil 输入归一化为空对象。
	confidence := ocr.Confidence
	if confidence == nil {
		confidence = map[string]string{}
	}
	// notes 保存非 nil 的待核对提示；nil 输入归一化为空数组。
	notes := ocr.Notes
	if notes == nil {
		notes = []string{}
	}
	return resaleShippingLabelOCRResponse{
		TrackingNo:   ocr.TrackingNo,
		Carrier:      ocr.Carrier,
		Confidence:   confidence,
		Notes:        notes,
		IsSuggestion: ocr.IsSuggestion,
	}
}

// newResaleConformalPriceBandResponse 把应用层保守区间转换为响应 DTO。
// 金额保持分为单位的整数：区间只作保守估价与残值保底的判断依据，前端不得做浮点换算后再比较。
func newResaleConformalPriceBandResponse(band resaleapp.ConformalPriceBand) resaleConformalPriceBandResponse {
	return resaleConformalPriceBandResponse{
		Status:           band.Status,
		ValidSamples:     band.ValidSamples,
		LowerCents:       band.LowerCents,
		UpperCents:       band.UpperCents,
		MedianCents:      band.MedianCents,
		RelativeWidthBps: band.RelativeWidthBps,
		Reason:           band.Reason,
	}
}

// newResaleDenoiseSampleResultResponses 把应用层逐条去噪结论转换为响应 DTO 切片；空结果必须返回 [] 而不是 null。
func newResaleDenoiseSampleResultResponses(results []resaleapp.DenoiseSampleResult) []resaleDenoiseSampleResultResponse {
	// out 预分配与入参等长的切片，保证空结果仍是非 nil 的空数组。
	out := make([]resaleDenoiseSampleResultResponse, 0, len(results))
	// result 是当前待转换的单条去噪结论。
	for _, result := range results {
		out = append(out, resaleDenoiseSampleResultResponse{
			Sample: newResaleMarketSampleResponse(result.Sample),
			Keep:   result.Keep,
			Reason: result.Reason,
		})
	}
	return out
}

// newResaleMarketDenoiseResponse 把应用层去噪结论转换为响应 DTO。
// Results 与 Notes 必须归一化为非 nil，否则响应 JSON 会输出 null 而不符合 array 契约。
func newResaleMarketDenoiseResponse(result resaleapp.MarketDenoiseResult) resaleMarketDenoiseResponse {
	// notes 保存非 nil 的说明列表；nil 输入归一化为空数组。
	notes := result.Notes
	if notes == nil {
		notes = []string{}
	}
	return resaleMarketDenoiseResponse{
		Keyword:        result.Keyword,
		Results:        newResaleDenoiseSampleResultResponses(result.Results),
		KeptCount:      result.KeptCount,
		DroppedCount:   result.DroppedCount,
		Degraded:       result.Degraded,
		DegradedReason: result.DegradedReason,
		Band:           newResaleConformalPriceBandResponse(result.Band),
		Notes:          notes,
	}
}

// newResalePricingAdviceResponse 把应用层三档定价建议转换为响应 DTO。
// 金额保持分为单位的整数：任何一档都不低于冻结底价，浮点换算会破坏这条不变式的前端核对能力。
func newResalePricingAdviceResponse(advice resaleapp.PricingAdvice) resalePricingAdviceResponse {
	// notes 保存非 nil 的说明列表；nil 输入归一化为空数组。
	notes := advice.Notes
	if notes == nil {
		notes = []string{}
	}
	return resalePricingAdviceResponse{
		PurchaseID:       advice.PurchaseID,
		FloorCents:       advice.FloorCents,
		ListPriceCents:   advice.ListPriceCents,
		TargetPriceCents: advice.TargetPriceCents,
		MarketLowerCents: advice.MarketLowerCents,
		MarketUpperCents: advice.MarketUpperCents,
		BandStatus:       advice.BandStatus,
		Notes:            notes,
	}
}
