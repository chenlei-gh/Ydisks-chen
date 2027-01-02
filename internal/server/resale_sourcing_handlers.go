package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	sourcingapp "xianyu-go/internal/application/sourcing"
)

// resaleSourcingPortMissingMessage 是多货源端口未装配时返回的固定错误文案。
const resaleSourcingPortMissingMessage = "多货源服务未初始化"

// resaleDropshipPortMissingMessage 是直发队列端口未装配时返回的固定错误文案。
const resaleDropshipPortMissingMessage = "直发待采购队列服务未初始化"

// writeResaleSourcingError 将货源与直发应用层错误映射为统一错误信封。
func writeResaleSourcingError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, sourcingapp.ErrValidation) {
		writeErrRequest(w, r, http.StatusBadRequest, err.Error())
		return
	}
	if errors.Is(err, sourcingapp.ErrNotFound) {
		writeErrRequest(w, r, http.StatusNotFound, "目标记录不存在")
		return
	}
	if errors.Is(err, sourcingapp.ErrConflict) {
		writeErrRequest(w, r, http.StatusConflict, err.Error())
		return
	}
	writeErrRequest(w, r, http.StatusInternalServerError, "货源或直发请求处理失败")
}

// parseResalePositiveID 解析路径中的正整数资源 ID。
func parseResalePositiveID(r *http.Request, param string) (int64, bool) {
	// raw 保存路由参数原文。
	raw := strings.TrimSpace(chi.URLParam(r, param))
	// id、err 保存解析后的正整数主键。
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// parseResaleQueryLimit 解析可选的 limit 查询参数；未提供时返回 0 交由仓储使用默认值。
func parseResaleQueryLimit(r *http.Request) (int, bool) {
	// raw 保存 limit 参数文本。
	raw := strings.TrimSpace(r.URL.Query().Get("limit"))
	if raw == "" {
		return 0, true
	}
	// limit、err 保存解析结果。
	limit, err := strconv.Atoi(raw)
	if err != nil || limit <= 0 {
		return 0, false
	}
	return limit, true
}

// listResaleSourcingProviders 返回预留的多货源平台清单。
func (s *Server) listResaleSourcingProviders(w http.ResponseWriter, r *http.Request) {
	// _, ok 校验登录会话。
	if _, ok := resaleAssistanceUserID(w, r); !ok {
		return
	}
	// port 保存货源应用服务端口。
	port := s.resaleSourcingApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleSourcingPortMissingMessage)
		return
	}
	// providers 保存平台描述符列表。
	providers := port.ListProviders()
	// out 保存对外响应切片。
	out := make([]resaleSourcingProviderResponse, 0, len(providers))
	// p 是当前遍历到的货源平台描述符。
	for _, p := range providers {
		out = append(out, resaleSourcingProviderResponse{
			Platform:      p.Platform,
			DisplayName:   p.DisplayName,
			ManualEnabled: p.ManualEnabled,
			APIEnabled:    p.APIEnabled,
			StatusNote:    p.StatusNote,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// listResaleSourcingOffers 按当前用户列出货源商品。
func (s *Server) listResaleSourcingOffers(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证用户主键。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 保存货源应用服务端口。
	port := s.resaleSourcingApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleSourcingPortMissingMessage)
		return
	}
	// limit、limitOK 保存分页条数上限。
	limit, limitOK := parseResaleQueryLimit(r)
	if !limitOK {
		writeErrRequest(w, r, http.StatusBadRequest, "limit 必须为正整数")
		return
	}
	// offers、err 保存货源列表与错误。
	offers, err := port.ListOffers(r.Context(), userID, r.URL.Query().Get("platform"), r.URL.Query().Get("status"), limit)
	if err != nil {
		writeResaleSourcingError(w, r, err)
		return
	}
	// out 保存响应 DTO 列表。
	out := make([]resaleSourcingOfferResponse, 0, len(offers))
	// offer 是当前遍历到的货源商品模型。
	for _, offer := range offers {
		out = append(out, toResaleSourcingOfferResponse(offer))
	}
	writeJSON(w, http.StatusOK, out)
}

// createResaleSourcingOffer 手动或半自动导入一条货源商品。
func (s *Server) createResaleSourcingOffer(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证用户主键。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 保存货源应用服务端口。
	port := s.resaleSourcingApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleSourcingPortMissingMessage)
		return
	}
	// req 保存严格解码后的请求体。
	var req resaleSourcingOfferCreateRequest
	// decodeErr 是严格 JSON 请求体解码返回的错误，非空时映射为 400。
	if decodeErr := decodeResaleReconcileJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求体格式不正确")
		return
	}
	// created、err 保存新建货源与错误。
	created, err := port.CreateOffer(r.Context(), userID, sourcingapp.CreateOfferInput{
		Platform:      req.Platform,
		SourceItemID:  req.SourceItemID,
		Title:         req.Title,
		SourceURL:     req.SourceURL,
		CostCents:     req.CostCents,
		ShippingCents: req.ShippingCents,
		MOQ:           req.MOQ,
		SKUs:          req.SKUs,
		ImageIDs:      req.ImageIDs,
		ImportMode:    req.ImportMode,
		Notes:         req.Notes,
	})
	if err != nil {
		writeResaleSourcingError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toResaleSourcingOfferResponse(created))
}

// getResaleSourcingOffer 读取当前用户的单条货源商品。
func (s *Server) getResaleSourcingOffer(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证用户主键。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 保存货源应用服务端口。
	port := s.resaleSourcingApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleSourcingPortMissingMessage)
		return
	}
	// offerID、idOK 保存货源主键。
	offerID, idOK := parseResalePositiveID(r, "offer_id")
	if !idOK {
		writeErrRequest(w, r, http.StatusBadRequest, "offer_id 必须为正整数")
		return
	}
	// offer、err 保存查询结果与错误。
	offer, err := port.GetOffer(r.Context(), userID, offerID)
	if err != nil {
		writeResaleSourcingError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toResaleSourcingOfferResponse(offer))
}

// patchResaleSourcingOffer 局部更新当前用户的货源商品。
func (s *Server) patchResaleSourcingOffer(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证用户主键。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 保存货源应用服务端口。
	port := s.resaleSourcingApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleSourcingPortMissingMessage)
		return
	}
	// offerID、idOK 保存货源主键。
	offerID, idOK := parseResalePositiveID(r, "offer_id")
	if !idOK {
		writeErrRequest(w, r, http.StatusBadRequest, "offer_id 必须为正整数")
		return
	}
	// req 保存严格解码后的局部更新请求。
	var req resaleSourcingOfferUpdateRequest
	// decodeErr 是严格 JSON 请求体解码返回的错误，非空时映射为 400。
	if decodeErr := decodeResaleReconcileJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求体格式不正确")
		return
	}
	// input 构造应用层更新参数。
	input := sourcingapp.UpdateOfferInput{
		Title:         req.Title,
		SourceURL:     req.SourceURL,
		CostCents:     req.CostCents,
		ShippingCents: req.ShippingCents,
		MOQ:           req.MOQ,
		Status:        req.Status,
		Notes:         req.Notes,
	}
	if req.SKUs != nil {
		input.SKUsProvided = true
		input.SKUs = *req.SKUs
	}
	if req.ImageIDs != nil {
		input.ImageIDsProvided = true
		input.ImageIDs = *req.ImageIDs
	}
	// updated、err 保存更新结果与错误。
	updated, err := port.UpdateOffer(r.Context(), userID, offerID, input)
	if err != nil {
		writeResaleSourcingError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toResaleSourcingOfferResponse(updated))
}

// bindResaleSourcingOfferListing 将货源绑定到用户的闲鱼商品直发映射。
func (s *Server) bindResaleSourcingOfferListing(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证用户主键。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 保存货源应用服务端口。
	port := s.resaleSourcingApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleSourcingPortMissingMessage)
		return
	}
	// offerID、idOK 保存货源主键。
	offerID, idOK := parseResalePositiveID(r, "offer_id")
	if !idOK {
		writeErrRequest(w, r, http.StatusBadRequest, "offer_id 必须为正整数")
		return
	}
	// req 保存绑定请求体。
	var req resaleDropshipBindListingRequest
	// decodeErr 是严格 JSON 请求体解码返回的错误，非空时映射为 400。
	if decodeErr := decodeResaleReconcileJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求体格式不正确")
		return
	}
	// listing、err 保存落库映射与错误。
	listing, err := port.BindListing(r.Context(), userID, offerID, sourcingapp.BindListingInput{
		CookieID:       req.CookieID,
		ItemID:         req.ItemID,
		SKULabel:       req.SKULabel,
		SalePriceCents: req.SalePriceCents,
		CostCents:      req.CostCents,
		ShippingCents:  req.ShippingCents,
		Enabled:        req.Enabled,
	})
	if err != nil {
		writeResaleSourcingError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toResaleDropshipListingResponse(listing))
}

// listResaleDropshipListings 按当前用户列出直发商品映射。
func (s *Server) listResaleDropshipListings(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证用户主键。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 保存货源应用服务端口。
	port := s.resaleSourcingApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleSourcingPortMissingMessage)
		return
	}
	// offerID 保存可选货源筛选 ID。
	var offerID int64
	// rawOffer 是查询字符串中未经解析的 offer_id 原文。
	if rawOffer := strings.TrimSpace(r.URL.Query().Get("offer_id")); rawOffer != "" {
		// parsed、err 保存解析后的 offer_id。
		parsed, err := strconv.ParseInt(rawOffer, 10, 64)
		if err != nil || parsed <= 0 {
			writeErrRequest(w, r, http.StatusBadRequest, "offer_id 必须为正整数")
			return
		}
		offerID = parsed
	}
	// limit、limitOK 保存条数上限。
	limit, limitOK := parseResaleQueryLimit(r)
	if !limitOK {
		writeErrRequest(w, r, http.StatusBadRequest, "limit 必须为正整数")
		return
	}
	// listings、err 保存直发映射列表与错误。
	listings, err := port.ListDropshipListings(r.Context(), userID, offerID, limit)
	if err != nil {
		writeResaleSourcingError(w, r, err)
		return
	}
	// out 保存响应 DTO 列表。
	out := make([]resaleDropshipListingResponse, 0, len(listings))
	// listing 是当前遍历到的直发商品映射。
	for _, listing := range listings {
		out = append(out, toResaleDropshipListingResponse(listing))
	}
	writeJSON(w, http.StatusOK, out)
}

// listResaleDropshipTasks 按当前用户列出脱敏后的直发待采购任务。
func (s *Server) listResaleDropshipTasks(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证用户主键。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 保存直发队列端口。
	port := s.resaleDropshipApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleDropshipPortMissingMessage)
		return
	}
	// limit、limitOK 保存条数上限。
	limit, limitOK := parseResaleQueryLimit(r)
	if !limitOK {
		writeErrRequest(w, r, http.StatusBadRequest, "limit 必须为正整数")
		return
	}
	// tasks、err 保存脱敏任务列表与错误。
	tasks, err := port.ListTasksMasked(r.Context(), userID, r.URL.Query().Get("status"), limit)
	if err != nil {
		writeResaleSourcingError(w, r, err)
		return
	}
	// out 保存响应 DTO 列表。
	out := make([]resaleDropshipTaskResponse, 0, len(tasks))
	// task 是当前遍历到的脱敏直发任务视图。
	for _, task := range tasks {
		out = append(out, toResaleDropshipTaskResponse(task))
	}
	writeJSON(w, http.StatusOK, out)
}

// syncResaleDropshipTasks 从本地 orders 幂等同步直发待采购任务（零外部请求）。
func (s *Server) syncResaleDropshipTasks(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证用户主键。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 保存直发队列端口。
	port := s.resaleDropshipApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleDropshipPortMissingMessage)
		return
	}
	// limit、limitOK 保存条数上限。
	limit, limitOK := parseResaleQueryLimit(r)
	if !limitOK {
		writeErrRequest(w, r, http.StatusBadRequest, "limit 必须为正整数")
		return
	}
	// result、err 保存同步统计与错误。
	result, err := port.SyncPendingOrders(r.Context(), userID, limit)
	if err != nil {
		writeResaleSourcingError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resaleDropshipSyncResponse(result))
}

// getResaleDropshipTaskDetail 校验归属并返回单条直发任务的完整收件信息（触发访问审计）。
func (s *Server) getResaleDropshipTaskDetail(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证用户主键。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 保存直发队列端口。
	port := s.resaleDropshipApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleDropshipPortMissingMessage)
		return
	}
	// taskID、idOK 保存任务主键。
	taskID, idOK := parseResalePositiveID(r, "task_id")
	if !idOK {
		writeErrRequest(w, r, http.StatusBadRequest, "task_id 必须为正整数")
		return
	}
	// detail、err 保存详情视图与错误。
	detail, err := port.GetTaskDetail(r.Context(), userID, taskID)
	if err != nil {
		writeResaleSourcingError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, toResaleDropshipTaskDetailResponse(detail))
}

// registerResaleDropshipUpstreamOrder 人工登记上游采购单号并推进任务到 upstream_ordered。
func (s *Server) registerResaleDropshipUpstreamOrder(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证用户主键。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 保存直发队列端口。
	port := s.resaleDropshipApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleDropshipPortMissingMessage)
		return
	}
	// taskID、idOK 保存任务主键。
	taskID, idOK := parseResalePositiveID(r, "task_id")
	if !idOK {
		writeErrRequest(w, r, http.StatusBadRequest, "task_id 必须为正整数")
		return
	}
	// req 保存登记上游单号请求体。
	var req resaleDropshipUpstreamOrderRequest
	// decodeErr 是严格 JSON 请求体解码返回的错误，非空时映射为 400。
	if decodeErr := decodeResaleReconcileJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求体格式不正确")
		return
	}
	// updated、err 保存更新后的脱敏任务与错误。
	updated, err := port.RegisterUpstreamOrder(r.Context(), userID, taskID, req.UpstreamOrderID, req.Note)
	if err != nil {
		writeResaleSourcingError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toResaleDropshipTaskResponse(updated))
}

// reviewResaleDropshipTask 人工将直发任务转入 needs_review、cancelled 或恢复 pending_purchase。
func (s *Server) reviewResaleDropshipTask(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证用户主键。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 保存直发队列端口。
	port := s.resaleDropshipApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleDropshipPortMissingMessage)
		return
	}
	// taskID、idOK 保存任务主键。
	taskID, idOK := parseResalePositiveID(r, "task_id")
	if !idOK {
		writeErrRequest(w, r, http.StatusBadRequest, "task_id 必须为正整数")
		return
	}
	// req 保存核查状态切换请求体。
	var req resaleDropshipReviewRequest
	// decodeErr 是严格 JSON 请求体解码返回的错误，非空时映射为 400。
	if decodeErr := decodeResaleReconcileJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求体格式不正确")
		return
	}
	// updated、err 保存更新后的脱敏任务与错误。
	updated, err := port.ReviewTask(r.Context(), userID, taskID, req.Status, req.Reason)
	if err != nil {
		writeResaleSourcingError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toResaleDropshipTaskResponse(updated))
}
