package server

import (
	"net/http"
)

// listResaleReturns 返回指定采购单名下的全部退货记录，按发生时间倒序。
// 采购单不存在或不属于当前用户时返回 404；本端点只读本地数据，不发起任何平台请求。
func (s *Server) listResaleReturns(w http.ResponseWriter, r *http.Request) {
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
	// records、err 保存退货记录列表与查询失败原因。
	records, err := s.resaleApplication().ListReturns(r.Context(), userID, purchaseID)
	if err != nil {
		writeResaleError(w, r, err, "查询退货记录失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleReturnResponses(records))
}

// addResaleReturn 追加一条退货对账记录，成功返回 201。
// 退货是追加式事实记录：本端点不存在更新或删除语义，重复登记只会新增一行。
// 卖出退货只标记销售单，买入退款把采购单改为已退货，两者与退货记录在同一事务内提交，任一失败整体回滚。
// 退货类型或责任方取值非法、金额为负、说明超长、销售单不属于该采购单或已登记过退货时，
// 返回 400 或 404 且不写入任何数据。
func (s *Server) addResaleReturn(w http.ResponseWriter, r *http.Request) {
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
	var req resaleReturnRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// record、convertErr 保存转换后的应用层退货记录与金额解析失败原因。
	record, convertErr := req.toReturn(userID, purchaseID)
	if convertErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, convertErr.Error())
		return
	}
	// saved、err 保存落库后的退货记录与失败原因。
	saved, err := s.resaleApplication().AddReturn(r.Context(), userID, purchaseID, record)
	if err != nil {
		writeResaleError(w, r, err, "写入退货记录失败")
		return
	}
	writeJSON(w, http.StatusCreated, newResaleReturnResponse(saved))
}
