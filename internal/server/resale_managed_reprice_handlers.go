package server

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	resaleapp "xianyu-go/internal/application/resale"
)

// resaleManagedPortMissingMessage 是滞销参谋或托管降价能力未装配时对外返回的固定文案。
// 两个端口都只读本地事实或经应用层护栏执行，端口缺失属于本地装配问题，落 500 而不是 502。
const resaleManagedPortMissingMessage = "滞销参谋或托管服务未装配"

// resaleManagedGenericErrorMessage 是应用层返回未识别错误时对外返回的固定文案。
// 底层报错可能带出表名、连接串或平台原始报文，一律不回显 err.Error()。
const resaleManagedGenericErrorMessage = "操作失败，请稍后重试"

// resaleManagedRunInProgressMessage 是同一用户并发触发托管单轮时对外返回的固定文案。
// 进程内单飞锁拒绝重入，调用方稍后读取结果即可，落 409。
const resaleManagedRunInProgressMessage = "托管改价正在执行，请稍后查看结果"

// resaleManagedPurchaseNotFoundMessage 是采购单不存在或不属于当前用户时对外返回的固定文案。
// 跨用户与不存在统一 404，避免泄露他人采购单是否存在。
const resaleManagedPurchaseNotFoundMessage = "采购单不存在"

// resaleManagedCookieNotFoundMessage 是复位目标账号不存在或不属于当前用户时对外返回的固定文案。
const resaleManagedCookieNotFoundMessage = "托管账号不存在或不属于当前用户"

// resaleManagedCircuitNotFoundMessage 是目标账号没有熔断记录可复位时对外返回的固定文案。
const resaleManagedCircuitNotFoundMessage = "该账号暂无托管熔断记录"

// resaleManagedPolicyNotFoundMessage 是目标采购单没有白名单策略时对外返回的固定文案。
const resaleManagedPolicyNotFoundMessage = "托管降价策略不存在"

// resaleManagedNotListedMessage 是采购单不在已上架状态时对外返回的固定文案。
// 已售出或已放弃的采购单不再对应可改价的在售商品，落 409 而不是 400：请求本身合法，是业务状态不允许。
const resaleManagedNotListedMessage = "仅已上架（listed）采购单可使用该功能"

// resaleManagedItemIDMissingMessage 是采购单缺少平台上架商品标识时对外返回的固定文案。
// 缺失标识时绝不按标题猜商品，落 409。
const resaleManagedItemIDMissingMessage = "采购单缺少平台上架商品标识"

// resaleManagedInvalidFloorMessage 是冻结成本底价非正时对外返回的固定文案。
// 零或负底价意味着没有成本事实，放行会让降价击穿成本，落 409。
const resaleManagedInvalidFloorMessage = "冻结成本底价无效，无法执行托管或调价建议"

// resaleManagedNoFloorMessage 是上架商品没有关联冻结成本底价时对外返回的固定文案。
// 应用层哨兵原文面向议价场景，这里必须使用托管场景的独立文案，落 409。
const resaleManagedNoFloorMessage = "该商品没有关联冻结成本底价"

// resaleManagedInvalidPurchaseIDMessage 是路径采购单主键非正整数时对外返回的固定文案。
const resaleManagedInvalidPurchaseIDMessage = "采购单 ID 必须为正整数"

// resaleManagedInvalidCookieIDMessage 是路径账号标识为空或超长时对外返回的固定文案。
const resaleManagedInvalidCookieIDMessage = "账号标识必须为 1 到 128 个字符"

// resaleManagedMissingEnabledMessage 是开关或策略请求体缺少显式 enabled 布尔值时对外返回的固定文案。
const resaleManagedMissingEnabledMessage = "必须显式提供 enabled 布尔值"

// resaleManagedMissingConfirmMessage 是熔断复位请求缺少显式 confirm=true 时对外返回的固定文案。
// 复位会恢复账号自动改价资格，必须人工二次确认，缺失或 false 一律 400 且零写入。
const resaleManagedMissingConfirmMessage = "复位熔断必须显式确认 confirm=true"

// resaleManagedInvalidMinPriceMessage 是最低托管价文本不合法时对外返回的固定文案。
// 不回显调用方原始输入，避免把脏金额文本反射进响应。
const resaleManagedInvalidMinPriceMessage = "最低托管价必须为大于 0 且不超过 100 万元的元金额（最多两位小数）"

// resaleManagedMaxCookieIDRunes 是路径账号标识允许的最大字符数（按 Unicode 字符计），与应用层校验同口径。
const resaleManagedMaxCookieIDRunes = 128

// decodeResaleManagedOptionalJSON 解析三个无业务参数 POST（托管单轮、调价参谋、换题建议）的可选请求体。
// 空 body（EOF / http.NoBody）与 {} 都合法；非空内容委托既有严格解码器，
// 拒绝未知字段、多段 JSON 与超过 maxJSONRequestBytes 的体积，防止调用方夹带业务参数影响执行目标。
// r 提供请求体；v 是目标空对象守卫 DTO；返回值是解码失败原因，调用方一律映射为 400 固定文案。
func decodeResaleManagedOptionalJSON(r *http.Request, v any) error {
	// body、readErr 保存限长读取的请求体字节与读取失败原因；多读 1 字节用于识别超限。
	body, readErr := io.ReadAll(io.LimitReader(r.Body, maxJSONRequestBytes+1))
	if readErr != nil {
		return readErr
	}
	if len(body) == 0 {
		return nil
	}
	// shallowCopy 是请求的浅拷贝，仅替换 Body 供严格解码器重读，不改动调用方持有的原请求。
	shallowCopy := *r
	shallowCopy.Body = io.NopCloser(bytes.NewReader(body))
	return decodeResaleReconcileJSON(&shallowCopy, v)
}

// writeResaleManagedRepriceError 把托管降价与滞销参谋端点的应用错误映射为统一错误信封。
// 映射口径：应用层校验失败 400（Message 是面向用户的文案，可直接展示）；
// 并发重入与业务状态不允许 409；四类不存在 404；其余一律 500 固定文案，底层报错绝不外泄。
// w 与 r 用于写出响应；err 是应用层返回的失败原因。
func writeResaleManagedRepriceError(w http.ResponseWriter, r *http.Request, err error) {
	// validation 保存可直接展示给用户的校验失败原因；指针类型配合 errors.As 提取。
	var validation *resaleapp.ValidationError
	switch {
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	case errors.Is(err, resaleapp.ErrManagedRunInProgress):
		writeErrRequest(w, r, http.StatusConflict, resaleManagedRunInProgressMessage)
	case errors.Is(err, resaleapp.ErrPurchaseNotFound):
		writeErrRequest(w, r, http.StatusNotFound, resaleManagedPurchaseNotFoundMessage)
	case errors.Is(err, resaleapp.ErrManagedCookieNotFound):
		writeErrRequest(w, r, http.StatusNotFound, resaleManagedCookieNotFoundMessage)
	case errors.Is(err, resaleapp.ErrManagedCircuitNotFound):
		writeErrRequest(w, r, http.StatusNotFound, resaleManagedCircuitNotFoundMessage)
	case errors.Is(err, resaleapp.ErrManagedPolicyNotFound):
		writeErrRequest(w, r, http.StatusNotFound, resaleManagedPolicyNotFoundMessage)
	case errors.Is(err, resaleapp.ErrListedPurchaseNotListed):
		writeErrRequest(w, r, http.StatusConflict, resaleManagedNotListedMessage)
	case errors.Is(err, resaleapp.ErrListedItemIDMissing):
		writeErrRequest(w, r, http.StatusConflict, resaleManagedItemIDMissingMessage)
	case errors.Is(err, resaleapp.ErrListedRepriceInvalidFloor):
		writeErrRequest(w, r, http.StatusConflict, resaleManagedInvalidFloorMessage)
	case errors.Is(err, resaleapp.ErrNoFloor):
		writeErrRequest(w, r, http.StatusConflict, resaleManagedNoFloorMessage)
	default:
		writeErrRequest(w, r, http.StatusInternalServerError, resaleManagedGenericErrorMessage)
	}
}

// getResaleManagedRepriceSettings 读取当前用户的托管降价全局开关与账号熔断列表。
// 处理顺序固定为：取会话用户 → 端口判空 → 读取设置；未登录 401 必须先于任何端口调用。
// 本端点零平台请求，只读本地设置与熔断事实。
func (s *Server) getResaleManagedRepriceSettings(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；设置按用户归属，缺失会话时请求不具备业务身份。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 是组合根交付的托管降价窄端口；能力未接入时落 500 而不是 panic。
	port := s.resaleManagedRepriceApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleManagedPortMissingMessage)
		return
	}
	// settings、readErr 保存全局开关与熔断列表及读取失败原因。
	settings, readErr := port.GetManagedSettings(r.Context(), userID)
	if readErr != nil {
		writeResaleManagedRepriceError(w, r, readErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleManagedRepriceSettingsResponse(settings))
}

// putResaleManagedRepriceSettings 设置当前用户的托管降价全局开关并返回最新设置视图。
// 处理顺序固定为：取会话用户 → 严格解码 → 显式 enabled 校验 → 端口判空 → 写入；
// 空 body、未知字段与缺失 enabled 都在触碰端口前返回 400。
func (s *Server) putResaleManagedRepriceSettings(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；开关写入绝不接收请求体里的归属字段。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// req 是严格解码后的开关写入请求；Enabled 用指针区分缺失与显式 false。
	var req resaleManagedRepriceSettingsRequest
	// decodeErr 保存严格解码失败原因；空 body、未知字段与多段 JSON 都在这里被拒绝。
	if decodeErr := decodeResaleReconcileJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleAssistanceMalformedBodyMessage)
		return
	}
	if req.Enabled == nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleManagedMissingEnabledMessage)
		return
	}
	// port 是托管降价窄端口；能力未接入时落 500。
	port := s.resaleManagedRepriceApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleManagedPortMissingMessage)
		return
	}
	// settings、writeErr 保存写入后的最新设置视图与写入失败原因。
	settings, writeErr := port.SetManagedEnabled(r.Context(), userID, *req.Enabled)
	if writeErr != nil {
		writeResaleManagedRepriceError(w, r, writeErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleManagedRepriceSettingsResponse(settings))
}

// listResaleManagedPolicies 列出当前用户全部托管降价白名单策略视图。
// 200 响应恒为非 nil 裸数组：无策略时输出 [] 而不是 null，前端无需区分两种空形态。
// 本端点零平台请求，只读本地策略联表视图。
func (s *Server) listResaleManagedPolicies(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；策略列表按用户隔离。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 是托管降价窄端口；能力未接入时落 500。
	port := s.resaleManagedRepriceApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleManagedPortMissingMessage)
		return
	}
	// policies、readErr 保存策略联表视图切片与读取失败原因。
	policies, readErr := port.ListManagedPolicies(r.Context(), userID)
	if readErr != nil {
		writeResaleManagedRepriceError(w, r, readErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleManagedPolicyResponses(policies))
}

// upsertResaleManagedPolicy 新增或更新当前用户某采购单的托管降价白名单策略。
// 处理顺序固定为：取会话用户 → 严格解码 → enabled 缺失 / purchase_id 非正 / 金额非法本地拦截 →
// 端口判空 → 写入；降幅与间隔的范围校验交给应用层返回可展示的 ValidationError。
func (s *Server) upsertResaleManagedPolicy(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；策略归属绝不接收请求体里的 user_id。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// req 是严格解码后的策略写入请求；未知字段（含夹带的 user_id）在解码阶段即被拒绝。
	var req resaleManagedPolicyUpsertRequest
	// decodeErr 保存严格解码失败原因；夹带的 user_id 等未知字段在这里被拒绝。
	if decodeErr := decodeResaleReconcileJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleAssistanceMalformedBodyMessage)
		return
	}
	if req.Enabled == nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleManagedMissingEnabledMessage)
		return
	}
	if req.PurchaseID <= 0 {
		writeErrRequest(w, r, http.StatusBadRequest, resaleManagedInvalidPurchaseIDMessage)
		return
	}
	// minPriceCents、priceErr 保存解析后的最低托管价（分）与解析失败原因；全程整数换算零浮点。
	minPriceCents, priceErr := parseResaleManagedPriceCents(req.MinPrice)
	if priceErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleManagedInvalidMinPriceMessage)
		return
	}
	// port 是托管降价窄端口；能力未接入时落 500。
	port := s.resaleManagedRepriceApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleManagedPortMissingMessage)
		return
	}
	// input 是交给应用层的策略写入入参；金额已为分，归属用户取自会话。
	input := resaleapp.ManagedPolicyUpsertInput{
		PurchaseID:       req.PurchaseID,
		MinPriceCents:    minPriceCents,
		MaxSingleDropBps: req.MaxSingleDropBps,
		MinIntervalDays:  req.MinIntervalDays,
		Enabled:          *req.Enabled,
	}
	// view、writeErr 保存写入后的策略联表视图与写入失败原因。
	view, writeErr := port.UpsertManagedPolicy(r.Context(), userID, input)
	if writeErr != nil {
		writeResaleManagedRepriceError(w, r, writeErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleManagedPolicyResponse(view))
}

// resetResaleManagedCircuit 人工确认复位指定账号的托管熔断记录。
// 处理顺序固定为：取会话用户 → 路径账号标识本地校验 → 严格解码（空 body 即 400）→
// confirm 显式 true 校验 → 端口判空 → 复位；任何本地校验失败都零写入。
func (s *Server) resetResaleManagedCircuit(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；复位只能作用于本人账号。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// cookieID 是去除首尾空白后的路径账号标识；与应用层同口径按 Unicode 字符数限长。
	cookieID := strings.TrimSpace(chi.URLParam(r, "cookie_id"))
	if cookieID == "" || utf8.RuneCountInString(cookieID) > resaleManagedMaxCookieIDRunes {
		writeErrRequest(w, r, http.StatusBadRequest, resaleManagedInvalidCookieIDMessage)
		return
	}
	// req 是严格解码后的复位确认请求；空 body 会被严格解码器拒绝为 400。
	var req resaleManagedCircuitResetRequest
	// decodeErr 保存严格解码失败原因；空 body 因缺少 confirm 载体在这里被拒绝。
	if decodeErr := decodeResaleReconcileJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleAssistanceMalformedBodyMessage)
		return
	}
	if req.Confirm == nil || !*req.Confirm {
		writeErrRequest(w, r, http.StatusBadRequest, resaleManagedMissingConfirmMessage)
		return
	}
	// port 是托管降价窄端口；能力未接入时落 500。
	port := s.resaleManagedRepriceApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleManagedPortMissingMessage)
		return
	}
	// circuit、resetErr 保存复位后的熔断记录与复位失败原因；传入的是 TrimSpace 后的账号标识。
	circuit, resetErr := port.ResetManagedCircuit(r.Context(), userID, cookieID)
	if resetErr != nil {
		writeResaleManagedRepriceError(w, r, resetErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleManagedCircuitResponse(circuit))
}

// runResaleManagedReprice 手动触发一轮受护栏托管降价检查。
// 请求体允许空 body 或 {}，不接受任何业务参数；执行目标完全由会话用户与应用层护栏决定。
// 单轮最多一件商品进入平台改价链路，并发重入由应用层单飞锁映射为 409。
func (s *Server) runResaleManagedReprice(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；单轮托管只处理本人白名单。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// guard 是空对象守卫 DTO：任何非空字段都会被严格解码器拒绝。
	var guard resaleManagedRunRequest
	// decodeErr 保存可选请求体解码失败原因；空 body 与 {} 合法，其余非法形状被拒绝。
	if decodeErr := decodeResaleManagedOptionalJSON(r, &guard); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleAssistanceMalformedBodyMessage)
		return
	}
	// port 是托管降价窄端口；能力未接入时落 500。
	port := s.resaleManagedRepriceApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleManagedPortMissingMessage)
		return
	}
	// result、runErr 保存单轮托管检查结果与执行失败原因。
	result, runErr := port.RunManagedOnce(r.Context(), userID)
	if runErr != nil {
		writeResaleManagedRepriceError(w, r, runErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleManagedRunResponse(result))
}

// adviseResaleStaleLadder 生成指定采购单的滞销阶梯调价建议。
// 处理顺序固定为：取会话用户 → 路径采购单主键本地校验 → 可选请求体守卫 → 端口判空 → 生成建议。
// 本端点零改价、零 MTOP，只输出建议与只读擦亮状态，供使用者人工决策。
func (s *Server) adviseResaleStaleLadder(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；建议只针对本人采购单。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// purchaseID、parseErr 保存路径采购单主键与解析失败原因；非正整数在触碰端口前拦截。
	purchaseID, parseErr := strconv.ParseInt(chi.URLParam(r, "purchase_id"), 10, 64)
	if parseErr != nil || purchaseID <= 0 {
		writeErrRequest(w, r, http.StatusBadRequest, resaleManagedInvalidPurchaseIDMessage)
		return
	}
	// guard 是空对象守卫 DTO：拒绝调用方夹带任何业务参数。
	var guard resaleManagedRunRequest
	// decodeErr 保存可选请求体解码失败原因；空 body 与 {} 合法，夹带字段被拒绝。
	if decodeErr := decodeResaleManagedOptionalJSON(r, &guard); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleAssistanceMalformedBodyMessage)
		return
	}
	// port 是滞销参谋窄端口；能力未接入时落 500。
	port := s.resaleStaleAdviceApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleManagedPortMissingMessage)
		return
	}
	// result、adviceErr 保存完整阶梯调价建议与生成失败原因。
	result, adviceErr := port.StaleAdvice(r.Context(), userID, purchaseID)
	if adviceErr != nil {
		writeResaleManagedRepriceError(w, r, adviceErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleStaleAdviceResponse(result))
}

// adviseResaleCopy 生成指定采购单的换题标题与描述建议。
// 处理顺序与调价参谋一致；本端点零写回，建议只能复制后人工到平台修改，
// writeback_available 原样输出应用层的恒 false 事实。
func (s *Server) adviseResaleCopy(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；建议只针对本人采购单。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// purchaseID、parseErr 保存路径采购单主键与解析失败原因；非正整数在触碰端口前拦截。
	purchaseID, parseErr := strconv.ParseInt(chi.URLParam(r, "purchase_id"), 10, 64)
	if parseErr != nil || purchaseID <= 0 {
		writeErrRequest(w, r, http.StatusBadRequest, resaleManagedInvalidPurchaseIDMessage)
		return
	}
	// guard 是空对象守卫 DTO：拒绝调用方夹带任何业务参数。
	var guard resaleManagedRunRequest
	// decodeErr 保存可选请求体解码失败原因；空 body 与 {} 合法，夹带字段被拒绝。
	if decodeErr := decodeResaleManagedOptionalJSON(r, &guard); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleAssistanceMalformedBodyMessage)
		return
	}
	// port 是滞销参谋窄端口；能力未接入时落 500。
	port := s.resaleStaleAdviceApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleManagedPortMissingMessage)
		return
	}
	// result、adviceErr 保存换题建议结果与生成失败原因。
	result, adviceErr := port.CopyAdvice(r.Context(), userID, purchaseID)
	if adviceErr != nil {
		writeResaleManagedRepriceError(w, r, adviceErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleCopyAdviceResponse(result))
}
