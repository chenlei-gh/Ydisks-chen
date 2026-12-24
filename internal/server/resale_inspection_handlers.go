package server

import (
	"net/http"
)

// listResaleInspections 返回指定采购单名下的全部验货记录，按写入顺序排列。
// 采购单不存在或不属于当前用户时返回 404；本端点只读本地数据，不发起任何平台请求。
func (s *Server) listResaleInspections(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// purchaseID、ok 保存路径中的采购单主键。
	purchaseID, ok := resalePurchaseID(w, r)
	if !ok {
		return
	}
	// inspections、err 保存验货记录列表与查询失败原因。
	inspections, err := s.resaleApplication().ListInspections(r.Context(), userID, purchaseID)
	if err != nil {
		writeResaleError(w, r, err, "查询验货记录失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleInspectionResponses(inspections))
}

// getLatestResaleInspection 返回指定采购单最新一条验货记录。
// 该记录是上架门禁的唯一判断依据：没有任何记录时返回 404，等同于「未验货」。
func (s *Server) getLatestResaleInspection(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// purchaseID、ok 保存路径中的采购单主键。
	purchaseID, ok := resalePurchaseID(w, r)
	if !ok {
		return
	}
	// inspection、err 保存最新验货记录与读取失败原因。
	inspection, err := s.resaleApplication().LatestInspection(r.Context(), userID, purchaseID)
	if err != nil {
		writeResaleError(w, r, err, "查询最新验货记录失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleInspectionResponse(inspection))
}

// addResaleInspection 追加一条验货记录，成功返回 201。
// 验货是追加式事实记录：本端点不存在更新或删除语义，重复验货只会新增一行。
// 结论非法、文本超长或图片主键非法时返回 400 且不写入任何数据。
func (s *Server) addResaleInspection(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// purchaseID、ok 保存路径中的采购单主键。
	purchaseID, ok := resalePurchaseID(w, r)
	if !ok {
		return
	}
	// req 是请求体 DTO。
	var req resaleInspectionRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// saved、err 保存落库后的验货记录与失败原因。
	saved, err := s.resaleApplication().AddInspection(r.Context(), userID, purchaseID, req.toInspection(userID, purchaseID))
	if err != nil {
		writeResaleError(w, r, err, "写入验货记录失败")
		return
	}
	writeJSON(w, http.StatusCreated, newResaleInspectionResponse(saved))
}
