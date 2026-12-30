package server

import (
	"errors"
	"io"
	"net/http"

	resaleapp "xianyu-go/internal/application/resale"
)

// resaleCandidateID 解析路径中的候选主键，非法值返回 400。
func resaleCandidateID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	return libraryPathID(w, r, "candidate_id", "候选标识无效")
}

// writeResaleCandidateError 把选品池应用错误映射为统一错误信封。
// 输入校验失败返回 400，候选或图片不存在或不属于当前用户返回 404，其余返回 500。
// 解析结果损坏也落到 500：此时不能让调用方以为结论可信，必须显式失败而不是静默回退零值。
func writeResaleCandidateError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	// validation 保存可直接展示给用户的校验失败原因。
	var validation *resaleapp.ValidationError
	switch {
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	case errors.Is(err, resaleapp.ErrCandidateNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "候选商品不存在")
	case errors.Is(err, resaleapp.ErrImageNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "图片不存在")
	default:
		writeErrRequest(w, r, http.StatusInternalServerError, fallback)
	}
}

// createResaleCandidate 录入一条候选：服务端先落原文再调用 AI 解析，成功返回 201。
// AI 解析失败是降级而不是错误：候选仍然入库，notes 里标注失败原因，字段留待人工补齐，因此本端点不会因解析失败返回失败状态。
// 纯文本与附图录入都走 AddCandidateWithImages：两条路径的重复提示口径必须一致，
// 否则「同一件商品重复粘贴」只在附图时才提醒，使用者会得到不一致的录入口径。
func (s *Server) createResaleCandidate(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// req 是请求体 DTO。
	var req resaleCandidateCreateRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// stored、err 保存写入后的候选、重复提示与失败原因；图片不存在或不归属时返回 404 且不写入任何数据。
	stored, err := s.resaleApplication().AddCandidateWithImages(r.Context(), userID, req.RawText, req.ImageIDs)
	if err != nil {
		writeResaleCandidateError(w, r, err, "录入候选失败")
		return
	}
	writeJSON(w, http.StatusCreated, newResaleCandidateResponseWithDuplicates(stored.Candidate, stored.DuplicateOf))
}

// listResaleCandidates 返回当前用户的选品池候选。
// 条数受存储层硬上限约束，超出部分静默截断；被截断的候选仍可按主键单条读取。
func (s *Server) listResaleCandidates(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// candidates、err 保存候选列表与查询失败原因。
	candidates, err := s.resaleApplication().ListCandidates(r.Context(), userID)
	if err != nil {
		writeResaleCandidateError(w, r, err, "查询候选失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleCandidateResponses(candidates))
}

// getResaleCandidate 返回当前用户的单条候选；不存在或不属于当前用户时返回 404。
func (s *Server) getResaleCandidate(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// id、ok 保存路径中的候选主键。
	id, ok := resaleCandidateID(w, r)
	if !ok {
		return
	}
	// candidate、err 保存候选与查询失败原因。
	candidate, err := s.resaleApplication().GetCandidate(r.Context(), userID, id)
	if err != nil {
		writeResaleCandidateError(w, r, err, "查询候选失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleCandidateResponse(candidate))
}

// updateResaleCandidateDecision 记录当前用户对单条候选的筛选结论；结论非法返回 400 且不触碰持久化。
func (s *Server) updateResaleCandidateDecision(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// id、ok 保存路径中的候选主键。
	id, ok := resaleCandidateID(w, r)
	if !ok {
		return
	}
	// req 是请求体 DTO。
	var req resaleCandidateDecisionRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// err 保存记录结论的失败原因。
	if err := s.resaleApplication().UpdateCandidateDecision(r.Context(), userID, id, req.Decision); err != nil {
		writeResaleCandidateError(w, r, err, "保存筛选结论失败")
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// deleteResaleCandidate 删除当前用户的单条候选；不存在或不属于当前用户时返回 404。
func (s *Server) deleteResaleCandidate(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// id、ok 保存路径中的候选主键。
	id, ok := resaleCandidateID(w, r)
	if !ok {
		return
	}
	// err 保存删除候选的失败原因。
	if err := s.resaleApplication().DeleteCandidate(r.Context(), userID, id); err != nil {
		writeResaleCandidateError(w, r, err, "删除候选失败")
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// updateResaleCandidateResaleFloor 记录使用者对单条候选人工录入的回收底价，成功返回 200 与读回的完整候选。
// 底价为负时返回 400 且不触碰持久化；来源说明超长时由应用层截断而不是拒绝。
// 底价只与行情中位价并列展示，不参与任何定价或筛选判定；本端点全程零平台请求，不做账号归属校验。
func (s *Server) updateResaleCandidateResaleFloor(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// id、ok 保存路径中的候选主键。
	id, ok := resaleCandidateID(w, r)
	if !ok {
		return
	}
	// req 是请求体 DTO。
	var req resaleFloorRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// candidate、err 保存底价写入后读回的完整候选与失败原因。
	candidate, err := s.resaleApplication().UpdateCandidateResaleFloor(r.Context(), userID, id, req.FloorCents, req.Source)
	if err != nil {
		writeResaleCandidateError(w, r, err, "保存回收底价失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleCandidateResponse(candidate))
}

// screenResaleCandidate 对单条候选执行四层筛选并把结论写回候选，返回完整留痕。
//
// 本端点只处理单条候选；按日均毛利重排并带候选主键的批量结论由 screenBatchResaleCandidates 提供。
// 筛选全程本地计算，不发起任何平台请求。
func (s *Server) screenResaleCandidate(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// id、ok 保存路径中的候选主键。
	id, ok := resaleCandidateID(w, r)
	if !ok {
		return
	}
	// result、err 保存筛选结论与失败原因。
	result, err := s.resaleApplication().ScreenCandidate(r.Context(), userID, id)
	if err != nil {
		writeResaleCandidateError(w, r, err, "筛选候选失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleScreeningResultResponse(result))
}

// screenBatchResaleCandidates 对一批候选逐条执行四层筛选，返回按日均毛利重排且带候选主键的结论。
//
// 与单条筛选端点的差别只有两点：一次请求覆盖多条候选，以及响应带主键，因此重排之后仍能对应回具体候选。
// 本端点全程本地计算，不发起任何平台请求，也不做账号归属校验（候选按用户归属）。
//
// 超过应用层单批硬上限返回 400 且不触碰任何候选；任一候选不存在或不属于当前用户立即返回 404，
// 中断前已完成的筛选保持已写回状态；其余失败返回 500。
func (s *Server) screenBatchResaleCandidates(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// req 是请求体 DTO。
	var req resaleCandidateScreenBatchRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// entries、err 保存带主键的筛选条目与失败原因。
	entries, err := s.resaleApplication().ScreenBatchEntries(r.Context(), userID, req.CandidateIDs)
	if err != nil {
		writeResaleCandidateError(w, r, err, "批量筛选候选失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleCandidateScreeningEntryResponses(entries))
}

// createResalePurchaseFromCandidate 由一条候选的解析结果预填并创建采购单，成功返回 201 与新采购单。
//
// 请求体全部可选：前端可以直接发空体拿预填值，也可以只覆盖实际谈成的买入价。
// 空体必须被当成「无覆盖」而不是格式错误——预填是本端点的默认行为，
// 要求前端必须发一个 JSON 体会让最常见的「直接转采购」变成一个可避免的 400。
// 本端点不发起任何平台请求，也不做账号归属校验；底价仍由台账服务按当前成本参数冻结。
func (s *Server) createResalePurchaseFromCandidate(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// id、ok 保存路径中的候选主键。
	id, ok := resaleCandidateID(w, r)
	if !ok {
		return
	}
	// req 是请求体 DTO；未发请求体时保持零值，表示全部采用候选预填。
	var req resalePurchaseFromCandidateRequest
	// decodeErr 保存 decodeJSON 调用的失败原因；io.EOF 表示请求体为空，属于合法输入。
	decodeErr := decodeJSON(r, &req)
	if decodeErr != nil && !errors.Is(decodeErr, io.EOF) {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// overrides、convertErr 保存转换后的覆盖值与转换失败原因。
	overrides, convertErr := req.toPurchaseOverrides()
	if convertErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, convertErr.Error())
		return
	}
	// purchase、err 保存写入后的采购单与失败原因。
	purchase, err := s.resaleApplication().CreatePurchaseFromCandidate(r.Context(), userID, id, overrides)
	if err != nil {
		writeResaleCandidateError(w, r, err, "由候选创建采购单失败")
		return
	}
	writeJSON(w, http.StatusCreated, newResalePurchaseResponse(purchase))
}
