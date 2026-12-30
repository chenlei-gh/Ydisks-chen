package server

import (
	"errors"
	"net/http"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/auth"
)

// resaleAssistanceMalformedBodyMessage 是转卖辅助端点请求体无法解析时对外返回的固定文案。
// 解码失败的底层文本可能包含调用方提交的原始片段与内部解码器细节，一律不回显。
const resaleAssistanceMalformedBodyMessage = "请求格式错误"

// resaleAssistanceUnauthorizedMessage 是转卖辅助端点缺少有效登录会话时对外返回的固定文案。
// 四个能力一律按用户归属：没有会话就没有业务身份，该分支必须先于任何端口调用与任何图片、采购单读取。
const resaleAssistanceUnauthorizedMessage = "未登录或会话已失效，请重新登录"

// resaleVisionPrefillPortMissingMessage 是验货视觉预填能力未装配时对外返回的固定文案。
// 它落 502 而不是 500：视觉预填必然依赖管理员配置的上游视觉模型，能力不可用与上游不可用
// 对前端是同一种「本次没拿到结果」的状态，归入同一个状态码可以用同一套提示处理。
const resaleVisionPrefillPortMissingMessage = "验货视觉预填能力未接入，请联系管理员"

// resaleShippingLabelOCRPortMissingMessage 是面单 OCR 能力未装配时对外返回的固定文案。
// 落 502 的理由与视觉预填相同：识别必然依赖上游视觉模型，而运单号与承运商仍可由使用者手工填写。
const resaleShippingLabelOCRPortMissingMessage = "面单 OCR 能力未接入，请联系管理员"

// resaleMarketDenoisePortMissingMessage 是行情去噪校准能力未装配时对外返回的固定文案。
// 它刻意落 500 而不是 502：去噪只读已落库本地样本，零上游模型依赖，端口缺失的真实原因是
// 本地样本仓储没有装配，把它报成「上游网关错误」会误导排查方向。
const resaleMarketDenoisePortMissingMessage = "行情去噪校准能力未接入，请联系管理员"

// resalePricingAdvicePortMissingMessage 是三档定价建议能力未装配时对外返回的固定文案。
// 落 500 的理由与去噪相同：定价建议只读本地采购单与成本参数，端口缺失属于本地装配问题。
const resalePricingAdvicePortMissingMessage = "三档定价建议能力未接入，请联系管理员"

// resaleAssistanceUserID 从认证上下文读取当前用户，并统一处理缺失会话。
//
// 四个辅助能力都按用户归属而不是按账号归属：userID 绝不能从请求体读取，
// 否则调用方可以冒充他人读取采购单与图片事实，或用别人的预算消耗模型调用。
// w 与 r 用于在缺失会话时写出 401；返回值依次是当前登录用户主键与读取是否成功，
// 失败时调用方必须立即返回，不得继续触碰端口。
func resaleAssistanceUserID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	// session 是认证中间件写入请求上下文的当前用户会话。
	session := auth.SessionFromContext(r.Context())
	if session == nil {
		writeErrRequest(w, r, http.StatusUnauthorized, resaleAssistanceUnauthorizedMessage)
		return 0, false
	}
	return session.UserID, true
}

// writeResaleVisionPrefillError 把验货视觉预填端点的应用错误映射为统一错误信封。
//
// 映射口径：输入校验失败 400（图片集合为空、格式非法、字节超限）；图片不存在或不归属 404；
// 采购单不存在或不归属 404；其余一律 502——本端点必然经过一次上游视觉模型调用，
// 未配置视觉模型、配置读取失败、上游超时或响应不合规都属于「上游没给出可用结果」。
// 错误信息一律改写为固定文案：上游原始报错可能带出服务地址、模型名与请求体片段。
func writeResaleVisionPrefillError(w http.ResponseWriter, r *http.Request, err error) {
	// validation 保存可直接展示给用户的校验失败原因。
	var validation *resaleapp.ValidationError
	switch {
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	case errors.Is(err, resaleapp.ErrImageNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "图片不存在")
	case errors.Is(err, resaleapp.ErrPurchaseNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "采购单不存在")
	default:
		writeErrRequest(w, r, http.StatusBadGateway, "验货视觉预填失败，请稍后重试")
	}
}

// writeResaleShippingLabelOCRError 把面单 OCR 端点的应用错误映射为统一错误信封。
//
// 映射口径与视觉预填一致（400 / 404 / 502），但本端点没有采购单定位，
// 因此不存在「采购单不存在」这条 404 分支；图片归属由应用层按会话用户校验。
func writeResaleShippingLabelOCRError(w http.ResponseWriter, r *http.Request, err error) {
	// validation 保存可直接展示给用户的校验失败原因。
	var validation *resaleapp.ValidationError
	switch {
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	case errors.Is(err, resaleapp.ErrImageNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "图片不存在")
	default:
		writeErrRequest(w, r, http.StatusBadGateway, "面单识别失败，请稍后重试")
	}
}

// writeResaleMarketDenoiseError 把行情去噪端点的应用错误映射为统一错误信封。
//
// 映射口径：输入校验失败 400（关键词为空或超长、limit 超出单批硬上限）；
// 其余一律 502。本端点零平台请求，但读库失败可能发生在样本仓储或模型端口，
// 归入 502 能把「本地读取失败」与「参数非法」明确区分开。
// 去噪本身有确定性规则降级：模型未配置或调用失败不报错，只在响应里标注降级。
func writeResaleMarketDenoiseError(w http.ResponseWriter, r *http.Request, err error) {
	// validation 保存可直接展示给用户的校验失败原因。
	var validation *resaleapp.ValidationError
	switch {
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	default:
		writeErrRequest(w, r, http.StatusBadGateway, "行情去噪校准失败，请稍后重试")
	}
}

// writeResalePricingAdviceError 把三档定价建议端点的应用错误映射为统一错误信封。
//
// 映射口径：输入校验失败 400（成本参数无效，费率之和达到或超过 100% 时底价方程无解）；
// 采购单不存在或不归属 404；其余一律 502。本端点零平台请求、不改价、不落库。
func writeResalePricingAdviceError(w http.ResponseWriter, r *http.Request, err error) {
	// validation 保存可直接展示给用户的校验失败原因。
	var validation *resaleapp.ValidationError
	switch {
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	case errors.Is(err, resaleapp.ErrPurchaseNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "采购单不存在")
	default:
		writeErrRequest(w, r, http.StatusBadGateway, "三档定价建议生成失败，请稍后重试")
	}
}

// prefillResaleInspectionVision 按实拍图生成指定采购单的验货预填建议。
//
// 本端点**不写库、不改验货门禁、不生成通过或不通过的结论**：响应恒带 is_prefill_suggestion=true，
// 真正的验货结论只能由使用者核对实物后调用既有 AddInspection 提交。
// 处理顺序固定为：取会话用户 → 解析采购单主键 → 解析请求体 → 端口判空 → 调用端口，
// 端口判空刻意排在任何采购单与图片读取之前，因此能力未接入时不会泄露任何归属事实。
func (s *Server) prefillResaleInspectionVision(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；视觉预填按用户归属，缺失会话时请求不具备业务身份。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// purchaseID、ok 保存路径中的采购单主键；非法值直接 400，不触碰端口。
	purchaseID, ok := resalePurchaseID(w, r)
	if !ok {
		return
	}
	// req 是请求体 DTO；图片一律按图片库主键提交，不接受外链 URL。
	var req resaleVisionPrefillRequest
	// decodeErr 保存 decodeJSON 调用的失败原因；格式错误一律 400 且零模型调用。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleAssistanceMalformedBodyMessage)
		return
	}
	// port 是组合根交付的转卖辅助窄端口；能力未接入时落 502 而不是 panic。
	port := s.resaleAssistanceApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusBadGateway, resaleVisionPrefillPortMissingMessage)
		return
	}
	// prefill、prefillErr 保存预填建议与失败原因；本端点一次调用最多对应一次模型请求，绝不重试。
	prefill, prefillErr := port.PrefillInspection(r.Context(), userID, purchaseID, req.ImageIDs)
	if prefillErr != nil {
		writeResaleVisionPrefillError(w, r, prefillErr)
		return
	}
	writeJSON(w, http.StatusOK, newResaleVisionPrefillResponse(prefill))
}

// recognizeResaleShippingLabel 识别面单图片中的运单号与承运商建议。
//
// 本端点**不读写任何订单、不改发货门禁、不自动确认发货**：识别结果只回填前端表单草稿，
// 使用者核对后点击保存走既有订单更新端点提交。响应恒带 is_suggestion=true。
func (s *Server) recognizeResaleShippingLabel(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；识别按用户归属读取图片，缺失会话时请求不具备业务身份。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// req 是请求体 DTO；只接收图片库主键，不接收运单号或承运商。
	var req resaleShippingLabelOCRRequest
	// decodeErr 保存 decodeJSON 调用的失败原因；格式错误一律 400 且零模型调用。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleAssistanceMalformedBodyMessage)
		return
	}
	// port 是组合根交付的转卖辅助窄端口；能力未接入时落 502 而不是 panic。
	port := s.resaleAssistanceApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusBadGateway, resaleShippingLabelOCRPortMissingMessage)
		return
	}
	// ocr、ocrErr 保存识别建议与失败原因；本端点一次调用最多对应一次模型请求，绝不重试。
	ocr, ocrErr := port.RecognizeShippingLabel(r.Context(), userID, req.ImageIDs)
	if ocrErr != nil {
		writeResaleShippingLabelOCRError(w, r, ocrErr)
		return
	}
	writeJSON(w, http.StatusOK, newResaleShippingLabelOCRResponse(ocr))
}

// denoiseResaleMarketSamples 读取已落库样本并给出逐条保留/剔除结论与保守区间。
//
// 本端点**零平台请求、不落库、不改任何既有统计语义**：只按关键词读已落库样本，
// 绝不触发搜索或翻页；模型未配置或调用失败时由应用层确定性规则降级并在响应里标注，
// 不阻断本次调用。
func (s *Server) denoiseResaleMarketSamples(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；样本按用户归属，缺失会话时请求不具备业务身份。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// req 是请求体 DTO；limit 省略或非正时由应用层取单批硬上限。
	var req resaleMarketDenoiseRequest
	// decodeErr 保存 decodeJSON 调用的失败原因；格式错误一律 400 且零样本读取。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleAssistanceMalformedBodyMessage)
		return
	}
	// port 是组合根交付的转卖辅助窄端口；能力未接入时落 500 而不是 panic。
	port := s.resaleAssistanceApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleMarketDenoisePortMissingMessage)
		return
	}
	// result、resultErr 保存去噪结论与失败原因；本端点一次调用最多对应一次模型请求，绝不重试。
	result, resultErr := port.DenoiseMarketSamples(r.Context(), userID, req.Keyword, req.Limit)
	if resultErr != nil {
		writeResaleMarketDenoiseError(w, r, resultErr)
		return
	}
	writeJSON(w, http.StatusOK, newResaleMarketDenoiseResponse(result))
}

// adviseResalePricing 返回单张采购单的三档定价建议。
//
// 本端点**零平台请求、不改价、不落库、不向买家暴露**：只读采购单、成本参数与已落库行情样本。
// 任何一档都不低于冻结底价，底价绝不进入任何 AI 提示词。
// 本端点刻意不解析请求体：全部输入只有路径里的采购单主键，调用方不得通过请求体覆盖任何金额。
func (s *Server) adviseResalePricing(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；定价建议按用户归属，缺失会话时请求不具备业务身份。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// purchaseID、ok 保存路径中的采购单主键；非法值直接 400，不触碰端口。
	purchaseID, ok := resalePurchaseID(w, r)
	if !ok {
		return
	}
	// port 是组合根交付的转卖辅助窄端口；能力未接入时落 500 而不是 panic。
	port := s.resaleAssistanceApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resalePricingAdvicePortMissingMessage)
		return
	}
	// advice、adviceErr 保存三档建议与失败原因；本端点一次调用最多对应一次模型请求，绝不重试。
	advice, adviceErr := port.AdviceForPurchase(r.Context(), userID, purchaseID)
	if adviceErr != nil {
		writeResalePricingAdviceError(w, r, adviceErr)
		return
	}
	writeJSON(w, http.StatusOK, newResalePricingAdviceResponse(advice))
}
