package server

import (
	"net/http"
)

// listResaleSaleCandidates 返回指定采购单可登记为成交的候选订单。
// 采购单尚未上架时返回 400 而不是空列表：空列表会让使用者以为没有订单，而不是订单无法关联。
// 金额不可解析的候选仍然返回，由前端禁用登记按钮；隐藏候选会让使用者以为订单丢了。
// 本端点只读本地订单事实，不发起任何平台请求。
func (s *Server) listResaleSaleCandidates(w http.ResponseWriter, r *http.Request) {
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
	// candidates、err 保存候选订单列表与查询失败原因。
	candidates, err := s.resaleApplication().ListSaleCandidates(r.Context(), userID, purchaseID)
	if err != nil {
		writeResaleError(w, r, err, "查询成交候选失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleSaleCandidateResponses(candidates))
}

// registerResaleSale 核对本地订单事实后登记一条销售单，成功返回 201。
// 成交金额、数量、订单状态与连接键全部由服务端从本地订单读取，请求体只接收订单标识与成交时间，
// 因此调用方无法绕过订单核对把毛利写成假账。
// 采购单不是已上架状态、订单不存在、连接键与上架账号商品不一致、订单未付款或金额不可解析时，
// 按应用层校验顺序返回 400、404 或 409，且不写入任何数据。
func (s *Server) registerResaleSale(w http.ResponseWriter, r *http.Request) {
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
	var req resaleSaleRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// saved、err 保存落库后的销售单与失败原因。
	saved, err := s.resaleApplication().RegisterSale(r.Context(), userID, purchaseID, req.toSale(userID, purchaseID))
	if err != nil {
		writeResaleError(w, r, err, "登记成交失败")
		return
	}
	writeJSON(w, http.StatusCreated, newResaleSaleResponse(saved))
}

// listResaleSales 按成交时间倒序返回当前用户的全部销售单。
// 销售单按用户归属而不是按账号归属：成交登记是人工行为，本端点不读取也不解密任何账号凭证。
func (s *Server) listResaleSales(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// sales、err 保存销售单列表与查询失败原因。
	sales, err := s.resaleApplication().ListSales(r.Context(), userID)
	if err != nil {
		writeResaleError(w, r, err, "查询销售单失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleSaleResponses(sales))
}
