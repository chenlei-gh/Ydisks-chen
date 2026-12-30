package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	resaleapp "xianyu-go/internal/application/resale"
)

// resaleReconcilePortMissingMessage 是对账能力未装配时对外返回的固定文案。
// 对账只读本地订单与采购单事实、零上游依赖，端口缺失属于本地装配问题，因此落 500 而不是 502。
const resaleReconcilePortMissingMessage = "对账能力未接入，请联系管理员"

// resaleDraftPricingSummaryPortMissingMessage 是生效价汇总能力未装配时对外返回的固定文案。
// 汇总只读本地草稿与改价审计，端口缺失同样属于本地装配问题，落 500。
const resaleDraftPricingSummaryPortMissingMessage = "生效价汇总能力未接入，请联系管理员"

// resaleReconcileSettingsReadErrorMessage 是读取对账开关失败时对外返回的固定文案。
// 存储原始报错可能带出表名与连接细节，一律不回显。
const resaleReconcileSettingsReadErrorMessage = "读取对账开关失败，请稍后重试"

// resaleReconcileSettingsWriteErrorMessage 是保存对账开关失败时对外返回的固定文案。
const resaleReconcileSettingsWriteErrorMessage = "保存对账开关失败，请稍后重试"

// resaleReconcileCasesReadErrorMessage 是读取对账待办列表失败时对外返回的固定文案。
const resaleReconcileCasesReadErrorMessage = "读取对账待办失败，请稍后重试"

// resaleReconcileCaseUpdateErrorMessage 是结案或忽略待办失败时对外返回的固定文案。
const resaleReconcileCaseUpdateErrorMessage = "更新对账待办失败，请稍后重试"

// resaleReconcileCaseNotFoundMessage 是待办不存在或不属于当前用户时对外返回的固定文案。
// 跨用户与不存在统一 404，避免泄露他人待办是否存在。
const resaleReconcileCaseNotFoundMessage = "对账待办不存在"

// resaleDraftPricingSummaryReadErrorMessage 是读取生效价汇总失败时对外返回的固定文案。
const resaleDraftPricingSummaryReadErrorMessage = "读取生效价汇总失败，请稍后重试"

// resaleReconcileInvalidStatusFilterMessage 是列表状态过滤不在白名单时对外返回的固定文案。
const resaleReconcileInvalidStatusFilterMessage = "对账状态过滤仅支持 pending、resolved、dismissed 或 all"

// resaleReconcileInvalidCaseIDMessage 是路径待办主键非正整数时对外返回的固定文案。
const resaleReconcileInvalidCaseIDMessage = "对账待办 ID 必须为正整数"

// resaleReconcileInvalidTargetStatusMessage 是结案目标状态不是两个终态之一时对外返回的固定文案。
const resaleReconcileInvalidTargetStatusMessage = "对账待办目标状态仅支持 resolved 或 dismissed"

// resaleReconcileMissingEnabledMessage 是开关请求体缺少显式 enabled 布尔值时对外返回的固定文案。
const resaleReconcileMissingEnabledMessage = "必须显式提供 enabled 布尔值"

// decodeResaleReconcileJSON 严格解析对账端点请求体：拒绝未知字段、超限体积与多段 JSON。
// 既有 decodeJSON 不拒绝未知字段，而对账开关与结案请求必须逐字段锁定契约，
// 防止调用方夹带未声明字段被静默忽略后产生「以为写进去了」的错觉。
// r 提供请求体；v 是目标具名 DTO；返回值是解码失败原因，调用方一律映射为 400 固定文案。
func decodeResaleReconcileJSON(r *http.Request, v any) error {
	// body、readErr 保存限长读取的请求体字节与读取失败原因。
	body, readErr := io.ReadAll(io.LimitReader(r.Body, maxJSONRequestBytes+1))
	if readErr != nil {
		return readErr
	}
	if len(body) > maxJSONRequestBytes {
		return fmt.Errorf("JSON 请求体超过 %d 字节", maxJSONRequestBytes)
	}
	// dec 是拒绝未知字段的严格解码器。
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	// decodeErr 保存首个 JSON 值的解码失败原因。
	if decodeErr := dec.Decode(v); decodeErr != nil {
		return decodeErr
	}
	// trailing 承接第二次解码尝试，用于确认请求体只有一个 JSON 值。
	var trailing any
	// trailingErr 保存第二次解码结果；必须恰为 io.EOF，否则说明存在多段或尾随内容。
	if trailingErr := dec.Decode(&trailing); !errors.Is(trailingErr, io.EOF) {
		if trailingErr == nil {
			return errors.New("JSON 请求体只能包含一个值")
		}
		return trailingErr
	}
	return nil
}

// writeResaleReconcileCaseStatusError 把结案端点的应用错误映射为统一错误信封。
// 映射口径：待办不存在或跨用户 404；应用层校验失败 400（文案可直接展示）；
// 其余一律 500 固定文案，存储原始报错绝不外泄。
// w 与 r 用于写出响应；err 是应用层返回的失败原因。
func writeResaleReconcileCaseStatusError(w http.ResponseWriter, r *http.Request, err error) {
	// validation 保存可直接展示给用户的校验失败原因。
	var validation *resaleapp.ValidationError
	switch {
	case errors.Is(err, resaleapp.ErrReconcileCaseNotFound):
		writeErrRequest(w, r, http.StatusNotFound, resaleReconcileCaseNotFoundMessage)
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	default:
		writeErrRequest(w, r, http.StatusInternalServerError, resaleReconcileCaseUpdateErrorMessage)
	}
}

// getResaleReconcileSettings 读取当前用户的自动对账开关。
// 处理顺序固定为：取会话用户 → 端口判空 → 读取设置；未登录 401 必须先于任何端口调用。
// 本端点零平台请求，只读一条用户设置。
func (s *Server) getResaleReconcileSettings(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；开关按用户归属，缺失会话时请求不具备业务身份。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 是组合根交付的对账窄端口；能力未接入时落 500 而不是 panic。
	port := s.resaleReconcileApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleReconcilePortMissingMessage)
		return
	}
	// enabled、readErr 保存开关当前状态与读取失败原因；未显式开启时应用层返回 false。
	enabled, readErr := port.GetReconcileEnabled(r.Context(), userID)
	if readErr != nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleReconcileSettingsReadErrorMessage)
		return
	}
	writeJSON(w, http.StatusOK, resaleReconcileSettingsResponse{Enabled: enabled})
}

// putResaleReconcileSettings 设置当前用户的自动对账开关；只写设置，不回溯历史订单。
// 处理顺序固定为：取会话用户 → 严格解码与 enabled 判空 → 端口判空 → 写入设置。
// 写入成功后直接回显本次提交的目标状态，不再二次读取存储。
func (s *Server) putResaleReconcileSettings(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；开关按用户归属，缺失会话时请求不具备业务身份。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// req 是开关请求体 DTO；enabled 用指针承接，缺失与显式 false 必须区分。
	var req resaleReconcileSettingsRequest
	// decodeErr 保存严格解码失败原因；格式错误一律 400 且零写入。
	if decodeErr := decodeResaleReconcileJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleAssistanceMalformedBodyMessage)
		return
	}
	if req.Enabled == nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleReconcileMissingEnabledMessage)
		return
	}
	// port 是组合根交付的对账窄端口；能力未接入时落 500 而不是 panic。
	port := s.resaleReconcileApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleReconcilePortMissingMessage)
		return
	}
	// writeErr 保存开关写入失败原因；写入只改一条用户设置，不触发任何订单扫描。
	if writeErr := port.SetReconcileEnabled(r.Context(), userID, *req.Enabled); writeErr != nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleReconcileSettingsWriteErrorMessage)
		return
	}
	writeJSON(w, http.StatusOK, resaleReconcileSettingsResponse{Enabled: *req.Enabled})
}

// listResaleReconcileCases 按状态过滤列出当前用户的对账待办。
// 处理顺序固定为：取会话用户 → 状态白名单校验 → 端口判空 → 读取列表。
// status 省略时默认 pending；响应是裸数组，空结果序列化为 [] 而不是 null。
func (s *Server) listResaleReconcileCases(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；待办按用户归属，缺失会话时请求不具备业务身份。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// status 是最终传给端口的状态过滤；空串按 pending，all 表示不区分状态。
	status := r.URL.Query().Get("status")
	if status == "" {
		status = resaleapp.ReconcileCaseStatusPending
	}
	switch status {
	case resaleapp.ReconcileCaseStatusPending, resaleapp.ReconcileCaseStatusResolved, resaleapp.ReconcileCaseStatusDismissed, "all":
	default:
		writeErrRequest(w, r, http.StatusBadRequest, resaleReconcileInvalidStatusFilterMessage)
		return
	}
	// port 是组合根交付的对账窄端口；能力未接入时落 500 而不是 panic。
	port := s.resaleReconcileApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleReconcilePortMissingMessage)
		return
	}
	// cases、listErr 保存待办列表与读取失败原因；应用层硬上限 200 条。
	cases, listErr := port.ListReconcileCases(r.Context(), userID, status)
	if listErr != nil {
		// validation 保存应用层校验失败原因；白名单已在入口拦截，这里只作防御性兜底。
		var validation *resaleapp.ValidationError
		if errors.As(listErr, &validation) {
			writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
			return
		}
		writeErrRequest(w, r, http.StatusInternalServerError, resaleReconcileCasesReadErrorMessage)
		return
	}
	// items 是对外响应数组；初始化为空切片保证空结果序列化为 [] 而不是 null。
	items := make([]resaleReconcileCaseResponse, 0, len(cases))
	// c 是当前待转换的应用层待办。
	for _, c := range cases {
		items = append(items, toResaleReconcileCaseResponse(c))
	}
	writeJSON(w, http.StatusOK, items)
}

// putResaleReconcileCaseStatus 人工结案或忽略当前用户的一条对账待办。
// 处理顺序固定为：取会话用户 → 路径主键校验 → 严格解码与终态白名单 → 端口判空 → 更新。
// 跨用户或不存在统一 404；目标状态只允许 resolved 或 dismissed，pending 不能由人工写回。
func (s *Server) putResaleReconcileCaseStatus(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；结案按用户归属，缺失会话时请求不具备业务身份。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// caseID、parseErr 保存路径中的待办主键与解析失败原因；非正整数直接 400，不触碰端口。
	caseID, parseErr := strconv.ParseInt(chi.URLParam(r, "case_id"), 10, 64)
	if parseErr != nil || caseID <= 0 {
		writeErrRequest(w, r, http.StatusBadRequest, resaleReconcileInvalidCaseIDMessage)
		return
	}
	// req 是结案请求体 DTO；只接收目标终态，不接收任何金额或归属字段。
	var req resaleReconcileCaseStatusRequest
	// decodeErr 保存严格解码失败原因；格式错误一律 400 且零写入。
	if decodeErr := decodeResaleReconcileJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleAssistanceMalformedBodyMessage)
		return
	}
	if req.Status != resaleapp.ReconcileCaseStatusResolved && req.Status != resaleapp.ReconcileCaseStatusDismissed {
		writeErrRequest(w, r, http.StatusBadRequest, resaleReconcileInvalidTargetStatusMessage)
		return
	}
	// port 是组合根交付的对账窄端口；能力未接入时落 500 而不是 panic。
	port := s.resaleReconcileApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleReconcilePortMissingMessage)
		return
	}
	// updated、updateErr 保存结案后的最新待办与更新失败原因；归属校验由应用层按会话用户执行。
	updated, updateErr := port.SetReconcileCaseStatus(r.Context(), userID, caseID, req.Status)
	if updateErr != nil {
		writeResaleReconcileCaseStatusError(w, r, updateErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleReconcileCaseResponse(updated))
}

// getResaleDraftPricingSummary 读取当前用户草稿的当前平台生效价与改价次数汇总。
// 处理顺序固定为：取会话用户 → 端口判空 → 读取汇总。
// 本端点零平台请求，只读本地草稿与改价审计；响应是裸数组，空结果序列化为 [] 而不是 null。
func (s *Server) getResaleDraftPricingSummary(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；汇总按用户归属，缺失会话时请求不具备业务身份。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 是组合根交付的生效价汇总窄端口；能力未接入时落 500 而不是 panic。
	port := s.draftPricingSummaryApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleDraftPricingSummaryPortMissingMessage)
		return
	}
	// summaries、listErr 保存汇总列表与读取失败原因；只包含有过 applied 或 uncertain 改价的草稿。
	summaries, listErr := port.ListDraftPricingSummaries(r.Context(), userID)
	if listErr != nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleDraftPricingSummaryReadErrorMessage)
		return
	}
	// items 是对外响应数组；初始化为空切片保证空结果序列化为 [] 而不是 null。
	items := make([]resaleDraftPricingSummaryResponse, 0, len(summaries))
	// item 是当前待转换的应用层汇总。
	for _, item := range summaries {
		items = append(items, toResaleDraftPricingSummaryResponse(item))
	}
	writeJSON(w, http.StatusOK, items)
}
