package server

import (
	"errors"
	"net/http"

	resaleapp "xianyu-go/internal/application/resale"
)

// resaleCandidateID 解析路径中的候选主键，非法值返回 400。
func resaleCandidateID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	return libraryPathID(w, r, "candidate_id", "候选标识无效")
}

// writeResaleCandidateError 把选品池应用错误映射为统一错误信封。
// 输入校验失败返回 400，候选不存在或不属于当前用户返回 404，其余返回 500。
// 解析结果损坏也落到 500：此时不能让调用方以为结论可信，必须显式失败而不是静默回退零值。
func writeResaleCandidateError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	// validation 保存可直接展示给用户的校验失败原因。
	var validation *resaleapp.ValidationError
	switch {
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	case errors.Is(err, resaleapp.ErrCandidateNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "候选商品不存在")
	default:
		writeErrRequest(w, r, http.StatusInternalServerError, fallback)
	}
}

// createResaleCandidate 录入一条候选：服务端先落原文再调用 AI 解析，成功返回 201。
// AI 解析失败是降级而不是错误：候选仍然入库，notes 里标注失败原因，字段留待人工补齐，因此本端点不会因解析失败返回失败状态。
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
	// candidate、err 保存写入后的候选与失败原因。
	candidate, err := s.resaleApplication().AddCandidate(r.Context(), userID, req.RawText)
	if err != nil {
		writeResaleCandidateError(w, r, err, "录入候选失败")
		return
	}
	writeJSON(w, http.StatusCreated, newResaleCandidateResponse(candidate))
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

// screenResaleCandidate 对单条候选执行四层筛选并把结论写回候选，返回完整留痕。
//
// 本端点只处理单条候选：批量筛选的结果会被按日均毛利重排且不含候选主键，前端无法把结论对应回具体候选，
// 因此本批次不暴露批量端点，留待后续批次补齐。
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
