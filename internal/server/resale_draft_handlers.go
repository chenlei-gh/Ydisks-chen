package server

import (
	"errors"
	"net/http"

	resaleapp "xianyu-go/internal/application/resale"
)

// resaleDraftDelistFailureMessage 是下架失败时对外返回的固定文案。
// 平台错误（风控中止、会话失效、签名令牌耗尽、平台明确拒绝）不得原样回显：
// 平台原始报错既可能包含账号相关内部标识，也可能让使用者误以为「重试几次就好」而反复触发风控。
// 固定文案只传达「本次下架没成功」这一事实；草稿是否已置为不确定由状态字段告知使用者。
const resaleDraftDelistFailureMessage = "商品下架失败，请稍后重试"

// writeResaleDraftDelistError 把下架端点的应用错误映射为统一错误信封。
//
// 映射口径：输入校验失败（含缺少二次确认）400；草稿不存在 404；
// 草稿已锁定或下架结果不确定 409；其余一律 502。
// 刻意不提供 500 分支：下架必然依赖上游平台，平台不可用、平台拒绝、凭证不可用与本地收口失败
// 都属于「上游结果不可用」，统一成 502 能让前端用同一套提示处理，也避免把平台原始报错泄露给使用者。
func writeResaleDraftDelistError(w http.ResponseWriter, r *http.Request, err error) {
	// validation 保存可直接展示给用户的校验失败原因。
	var validation *resaleapp.ValidationError
	switch {
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	case errors.Is(err, resaleapp.ErrDraftNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "上架草稿不存在")
	case errors.Is(err, resaleapp.ErrDraftLocked):
		writeErrRequest(w, r, http.StatusConflict, "草稿已锁定，不能下架")
	case errors.Is(err, resaleapp.ErrDraftDelistUncertain):
		writeErrRequest(w, r, http.StatusConflict, "下架结果不确定，需人工核对")
	default:
		writeErrRequest(w, r, http.StatusBadGateway, resaleDraftDelistFailureMessage)
	}
}

// resaleDraftID 解析路径中的草稿主键，非法值返回 400。
func resaleDraftID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	return libraryPathID(w, r, "draft_id", "草稿标识无效")
}

// listResaleDrafts 返回当前用户的全部上架草稿，按创建时间倒序排列。
// 条数受存储层硬上限约束，超出部分静默截断；被截断的草稿仍可按主键单条读取。
func (s *Server) listResaleDrafts(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// drafts、err 保存草稿列表与查询失败原因。
	drafts, err := s.resaleApplication().ListDrafts(r.Context(), userID)
	if err != nil {
		writeResaleError(w, r, err, "查询上架草稿失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleDraftResponses(drafts))
}

// createResaleDraft 为指定采购单生成上架草稿，成功返回 201。
// 采购单未验货或最新结论非通过时返回 404/409 且不写入任何数据；
// 标题与描述留空时由 AI 写稿端口填充，未配置 AI 或写稿失败时降级为确定性模板，不阻断草稿生成。
func (s *Server) createResaleDraft(w http.ResponseWriter, r *http.Request) {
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
	var req resaleDraftRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// draft、convertErr 保存转换后的应用层草稿与金额解析失败原因。
	draft, convertErr := req.toDraft(userID, purchaseID)
	if convertErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, convertErr.Error())
		return
	}
	// saved、err 保存落库后的草稿与失败原因。
	saved, err := s.resaleApplication().CreateDraft(r.Context(), userID, purchaseID, draft)
	if err != nil {
		writeResaleError(w, r, err, "生成上架草稿失败")
		return
	}
	writeJSON(w, http.StatusCreated, newResaleDraftResponse(saved))
}

// getResaleDraft 返回当前用户的单条草稿；不存在或不属于当前用户时返回 404。
func (s *Server) getResaleDraft(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// id、ok 保存路径中的草稿主键。
	id, ok := resaleDraftID(w, r)
	if !ok {
		return
	}
	// draft、err 保存草稿与查询失败原因。
	draft, err := s.resaleApplication().GetDraft(r.Context(), userID, id)
	if err != nil {
		writeResaleError(w, r, err, "查询上架草稿失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleDraftResponse(draft))
}

// updateResaleDraft 覆盖一条可编辑草稿的内容。
// 草稿处于已上架或不确定状态时返回 409；最新验货结论非通过时同样被门禁拒绝。
// 采购单归属、状态、创建时间与发布结果都是既有事实，编辑不得改动它们。
func (s *Server) updateResaleDraft(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// id、ok 保存路径中的草稿主键。
	id, ok := resaleDraftID(w, r)
	if !ok {
		return
	}
	// req 是请求体 DTO。
	var req resaleDraftRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// draft、convertErr 保存转换后的应用层草稿与金额解析失败原因；采购单主键由应用层按既有草稿保留。
	draft, convertErr := req.toDraft(userID, 0)
	if convertErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, convertErr.Error())
		return
	}
	// saved、err 保存覆盖后的草稿与失败原因。
	saved, err := s.resaleApplication().UpdateDraft(r.Context(), userID, id, draft)
	if err != nil {
		writeResaleError(w, r, err, "保存上架草稿失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleDraftResponse(saved))
}

// deleteResaleDraft 删除一条可编辑草稿；已上架或不确定状态下返回 409。
func (s *Server) deleteResaleDraft(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// id、ok 保存路径中的草稿主键。
	id, ok := resaleDraftID(w, r)
	if !ok {
		return
	}
	// err 保存删除草稿的失败原因。
	if err := s.resaleApplication().DeleteDraft(r.Context(), userID, id); err != nil {
		writeResaleError(w, r, err, "删除上架草稿失败")
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// publishResaleDraft 发布一条草稿并把结果回写到草稿与采购单。
//
// 本端点不接受请求体：发布内容全部来自已落库的草稿，调用方不得在发布时临时改价或改类目。
// 一次调用在应用层内部最多对应一次平台发布请求（走既有单品发布与操作账本），不翻页、不轮询。
// 草稿处于不确定状态时返回 409 且永久禁止自动重放；远端结果不确定时同样返回 409 并把草稿标记为不确定。
func (s *Server) publishResaleDraft(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// id、ok 保存路径中的草稿主键。
	id, ok := resaleDraftID(w, r)
	if !ok {
		return
	}
	// published、err 保存发布后的草稿与失败原因。
	published, err := s.resaleApplication().PublishDraft(r.Context(), userID, id)
	if err != nil {
		writeResaleError(w, r, err, "发布上架草稿失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleDraftResponse(published))
}

// delistResaleDraft 下架一条已上架草稿对应的平台商品，并把结果回写到草稿与采购单。
//
// 处理顺序不可调整：先解析路径与请求体，再纯本地读取草稿，然后按草稿上的上架账号校验归属，
// 最后才调用应用层发起恰好一次平台下架请求。
// 归属校验必须排在应用层调用之前，否则调用方可以拿别人的账号去下架别人的商品；
// 而草稿必须先读才知道上架账号，且读取是纯本地读、零平台请求。
//
// 一次调用在应用层内部最多对应一次平台下架请求，不翻页、不轮询、不自动重放。
// 草稿处于不确定状态时返回 409 且永久禁止自动重放；远端结果不确定时同样返回 409 并把草稿标记为不确定。
func (s *Server) delistResaleDraft(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// id、ok 保存路径中的草稿主键。
	id, ok := resaleDraftID(w, r)
	if !ok {
		return
	}
	// req 是只携带二次确认的请求体 DTO。
	var req resaleDraftDelistRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// draft、getErr 保存待下架的草稿与读取失败原因；读不到草稿就不允许发起任何平台请求。
	draft, getErr := s.resaleApplication().GetDraft(r.Context(), userID, id)
	if getErr != nil {
		writeResaleDraftDelistError(w, r, getErr)
		return
	}
	// 上架账号必须属于当前用户；该校验只读账号所有权元数据，不解密凭证。
	if !s.requireCookieOwnership(w, r, draft.ListedCookieID) {
		return
	}
	// delisted、err 保存下架后的草稿与失败原因。
	delisted, err := s.resaleApplication().DelistDraft(r.Context(), userID, id, req.Confirm)
	if err != nil {
		writeResaleDraftDelistError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newResaleDraftResponse(delisted))
}
