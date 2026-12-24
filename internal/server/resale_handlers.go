package server

import (
	"errors"
	"net/http"

	resaleapp "xianyu-go/internal/application/resale"
)

// resalePurchaseID 解析路径中的采购单主键，非法值返回 400。
func resalePurchaseID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	return libraryPathID(w, r, "purchase_id", "采购单标识无效")
}

// writeResaleError 将转卖应用错误映射为统一错误信封。
//
// 映射口径：输入校验失败 400；采购单、验货记录、草稿、销售单、订单、退货记录不存在 404；
// 验货未通过、草稿已锁定、发布结果不确定、订单已登记过销售单、订单未付款或已取消 409
// （这五类都是「请求合法但当前状态不允许」，不是输入错误也不是服务端故障）；
// 其余（含发布能力未接入）返回 500。
//
// ErrReturnNotFound 当前没有 HTTP 路径可达：退货仓储的 Get 只供应用层内部校验使用，没有对外端点。
// 保留该映射是为了让将来新增读取单条退货记录的端点时不必再改错误映射，同时避免退化成 500。
func writeResaleError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	// validation 保存可直接展示给用户的校验错误。
	var validation *resaleapp.ValidationError
	switch {
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	case errors.Is(err, resaleapp.ErrPurchaseNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "采购单不存在")
	case errors.Is(err, resaleapp.ErrInspectionNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "该采购单尚无验货记录")
	case errors.Is(err, resaleapp.ErrDraftNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "上架草稿不存在")
	case errors.Is(err, resaleapp.ErrSaleNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "销售单不存在")
	case errors.Is(err, resaleapp.ErrOrderNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "订单不存在")
	case errors.Is(err, resaleapp.ErrReturnNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "退货记录不存在")
	case errors.Is(err, resaleapp.ErrInspectionNotPassed):
		writeErrRequest(w, r, http.StatusConflict, "最新验货结论未通过，不能上架")
	case errors.Is(err, resaleapp.ErrDraftLocked):
		writeErrRequest(w, r, http.StatusConflict, "草稿已锁定，不能修改或删除")
	case errors.Is(err, resaleapp.ErrDraftPublishUncertain):
		writeErrRequest(w, r, http.StatusConflict, "上架发布结果不确定，需人工核对")
	case errors.Is(err, resaleapp.ErrSaleAlreadyExists):
		writeErrRequest(w, r, http.StatusConflict, "该订单已登记过销售单")
	case errors.Is(err, resaleapp.ErrOrderNotPaid):
		writeErrRequest(w, r, http.StatusConflict, "订单未付款或已取消，不能登记成交")
	default:
		writeErrRequest(w, r, http.StatusInternalServerError, fallback)
	}
}

// listResalePurchases 返回当前用户的采购单；status 查询参数非空时只返回该状态。
func (s *Server) listResalePurchases(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// status 是可选状态过滤值，空串表示不过滤。
	status := r.URL.Query().Get("status")
	// purchases、err 保存采购单列表及查询错误。
	purchases, err := s.resaleApplication().ListPurchases(r.Context(), userID, status)
	if err != nil {
		writeResaleError(w, r, err, "查询采购单失败")
		return
	}
	// out 保存响应 DTO，空结果返回 []。
	out := make([]resalePurchaseResponse, 0, len(purchases))
	// purchase 是当前采购单。
	for _, purchase := range purchases {
		out = append(out, newResalePurchaseResponse(purchase))
	}
	writeJSON(w, http.StatusOK, out)
}

// getResalePurchase 返回当前用户的单条采购单。
func (s *Server) getResalePurchase(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// id、ok 保存路径中的采购单主键。
	id, ok := resalePurchaseID(w, r)
	if !ok {
		return
	}
	// purchase、err 保存采购单及查询错误。
	purchase, err := s.resaleApplication().GetPurchase(r.Context(), userID, id)
	if err != nil {
		writeResaleError(w, r, err, "查询采购单失败")
		return
	}
	writeJSON(w, http.StatusOK, newResalePurchaseResponse(purchase))
}

// createResalePurchase 创建采购单并按当前成本参数冻结底价，成功返回 201。
func (s *Server) createResalePurchase(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// req 是请求体 DTO。
	var req resalePurchaseRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// purchase、convertErr 保存转换后的应用层采购单。
	purchase, convertErr := req.toPurchase(userID, 0)
	if convertErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, convertErr.Error())
		return
	}
	// saved、err 保存写入后的采购单。
	saved, err := s.resaleApplication().CreatePurchase(r.Context(), purchase)
	if err != nil {
		writeResaleError(w, r, err, "创建采购单失败")
		return
	}
	writeJSON(w, http.StatusCreated, newResalePurchaseResponse(saved))
}

// updateResalePurchase 覆盖采购单并按当前成本参数重算底价。
func (s *Server) updateResalePurchase(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// id、ok 保存路径中的采购单主键。
	id, ok := resalePurchaseID(w, r)
	if !ok {
		return
	}
	// req 是请求体 DTO。
	var req resalePurchaseRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// purchase、convertErr 保存转换后的应用层采购单。
	purchase, convertErr := req.toPurchase(userID, id)
	if convertErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, convertErr.Error())
		return
	}
	// saved、err 保存写入后的采购单。
	saved, err := s.resaleApplication().UpdatePurchase(r.Context(), purchase)
	if err != nil {
		writeResaleError(w, r, err, "保存采购单失败")
		return
	}
	writeJSON(w, http.StatusOK, newResalePurchaseResponse(saved))
}

// deleteResalePurchase 删除当前用户的采购单。
func (s *Server) deleteResalePurchase(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// id、ok 保存路径中的采购单主键。
	id, ok := resalePurchaseID(w, r)
	if !ok {
		return
	}
	// err 保存删除采购单的失败原因。
	if err := s.resaleApplication().DeletePurchase(r.Context(), userID, id); err != nil {
		writeResaleError(w, r, err, "删除采购单失败")
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// getResaleCostSettings 返回当前用户的成本参数；从未保存过时返回零值默认。
func (s *Server) getResaleCostSettings(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// settings、err 保存成本参数及查询错误。
	settings, err := s.resaleApplication().GetCostSettings(r.Context(), userID)
	if err != nil {
		writeResaleError(w, r, err, "查询成本参数失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleCostSettingsResponse(settings))
}

// saveResaleCostSettings 校验并保存当前用户的成本参数。
func (s *Server) saveResaleCostSettings(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// req 是请求体 DTO。
	var req resaleCostSettingsRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// settings、convertErr 保存转换后的应用层成本参数。
	settings, convertErr := req.toCostSettings(userID)
	if convertErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, convertErr.Error())
		return
	}
	// saved、err 保存写入后的成本参数。
	saved, err := s.resaleApplication().SaveCostSettings(r.Context(), settings)
	if err != nil {
		writeResaleError(w, r, err, "保存成本参数失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleCostSettingsResponse(saved))
}
