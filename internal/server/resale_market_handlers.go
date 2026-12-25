package server

import (
	"errors"
	"net/http"

	resaleapp "xianyu-go/internal/application/resale"
)

// resaleMarketSearchFailureMessage 是行情搜索失败时对外返回的固定文案。
// 平台错误（风控中止、会话失效、签名令牌耗尽）不得原样回显：平台原始报错既可能包含账号相关内部标识，
// 也可能让使用者误以为「重试几次就好」而反复触发风控。固定文案只传达「本次搜索没成功」这一事实。
const resaleMarketSearchFailureMessage = "行情搜索失败，请稍后重试"

// writeResaleMarketSearchError 把行情搜索的应用错误映射为统一错误信封。
// 输入校验失败返回 400；其余一律返回 502：搜索必然依赖上游平台，平台不可用与本地落库失败都属于「上游结果不可用」，
// 统一成 502 能让前端用同一套提示处理，也避免把平台原始报错泄露给使用者。
func writeResaleMarketSearchError(w http.ResponseWriter, r *http.Request, err error) {
	// validation 保存可直接展示给用户的校验失败原因。
	var validation *resaleapp.ValidationError
	if errors.As(err, &validation) {
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
		return
	}
	writeErrRequest(w, r, http.StatusBadGateway, resaleMarketSearchFailureMessage)
}

// writeResaleMarketReadError 把行情只读端点的应用错误映射为统一错误信封。
// 这些端点只读本地样本，不发起平台请求，因此除输入校验失败与样本不存在外的失败都是本地故障，返回 500。
// 样本不存在必须单独映射为 404：「样本 → 候选池」闭环按主键定位使用者点选的那一条，
// 混进 500 会让前端无法区分「点错了」与「服务坏了」。
func writeResaleMarketReadError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	// validation 保存可直接展示给用户的校验失败原因。
	var validation *resaleapp.ValidationError
	switch {
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	case errors.Is(err, resaleapp.ErrMarketSampleNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "行情样本不存在")
	default:
		writeErrRequest(w, r, http.StatusInternalServerError, fallback)
	}
}

// promoteResaleMarketSampleToCandidate 把一条已落库行情样本录入选品池，成功返回 201 与新候选。
//
// 本端点刻意不读请求体：全部输入只有路径主键，读体只会把格式错误变成一个与业务无关的 400。
// 它不发起任何平台请求，因此也不做账号归属校验——样本按用户隔离，跨用户读不到就会落到 404。
// 解析降级不是错误：候选仍然入库，原文保留，结构化字段留待人工补齐。
func (s *Server) promoteResaleMarketSampleToCandidate(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// id、ok 保存路径中的样本主键。
	id, ok := libraryPathID(w, r, "sample_id", "行情样本标识无效")
	if !ok {
		return
	}
	// candidate、err 保存录入后的候选与失败原因。
	candidate, err := s.resaleApplication().PromoteSampleToCandidate(r.Context(), userID, id)
	if err != nil {
		writeResaleMarketReadError(w, r, err, "行情样本录入候选池失败")
		return
	}
	writeJSON(w, http.StatusCreated, newResaleCandidateResponse(candidate))
}

// searchResaleMarket 用指定账号执行一次手动行情搜索并落库，返回最新样本与统计。
//
// 校验顺序不可调换：账号归属必须在任何应用层调用之前完成。行情搜索端口的签名里没有用户标识，
// 应用层与适配器都只按账号标识取凭证，因此越权拦截只能在这里做；先调应用层等于让别人的账号先发起一次平台请求。
// 归属校验只读取账号所有权元数据，不解密任何凭证。
func (s *Server) searchResaleMarket(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// req 是请求体 DTO。
	var req resaleMarketSearchRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// 越权账号在这里返回 403/404，绝不进入应用层。
	if !s.requireCookieOwnership(w, r, req.AccountID) {
		return
	}
	// result、err 保存搜索结果与失败原因；本调用在应用层内部只对应一次平台请求。
	result, err := s.resaleApplication().SearchMarket(r.Context(), userID, req.AccountID, req.Keyword)
	if err != nil {
		writeResaleMarketSearchError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newResaleMarketSearchResultResponse(result))
}

// listResaleMarketSamples 返回当前用户指定关键词已落库的行情样本。
// limit 非法或小于等于 0 时回落为 0，由存储层套用默认值与硬上限；这里不报错，避免把可选参数当成必填校验。
func (s *Server) listResaleMarketSamples(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// keyword 是必填查询参数；空值由应用层返回校验错误。
	keyword := r.URL.Query().Get("keyword")
	// limit 是可选条数；非法文本静默回落到 0（存储层默认值）。
	limit := parsePositiveInt(r.URL.Query().Get("limit"), 0)
	// samples、err 保存样本列表与查询失败原因。
	samples, err := s.resaleApplication().ListSamples(r.Context(), userID, keyword, limit)
	if err != nil {
		writeResaleMarketReadError(w, r, err, "查询行情样本失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleMarketSampleResponses(samples))
}

// listResaleMarketCategories 返回当前用户已有样本的去重类目列表，供前端筛选。
func (s *Server) listResaleMarketCategories(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// categories、err 保存类目列表与查询失败原因。
	categories, err := s.resaleApplication().ListCategories(r.Context(), userID)
	if err != nil {
		writeResaleMarketReadError(w, r, err, "查询行情类目失败")
		return
	}
	// out 保存响应 DTO；应用层返回 nil 时必须归一化为 [] 而不是 null，
	// 否则前端与 OpenAPI 的 array 类型校验都会因 null 失败。
	out := make([]string, 0, len(categories))
	out = append(out, categories...)
	writeJSON(w, http.StatusOK, out)
}

// getResaleMarketKeywordStats 返回当前用户指定关键词的行情统计；没有样本时返回零值统计而不是错误。
func (s *Server) getResaleMarketKeywordStats(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// keyword 是必填查询参数；应用层只去空白不校验非空，查不到时返回零值统计。
	keyword := r.URL.Query().Get("keyword")
	// stats、err 保存行情统计与查询失败原因。
	stats, err := s.resaleApplication().StatsByKeyword(r.Context(), userID, keyword)
	if err != nil {
		writeResaleMarketReadError(w, r, err, "查询行情统计失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleMarketStatsResponse(stats))
}

// getResaleMarketCategoryStats 返回当前用户指定类目的行情统计，只供人工查看分布。
// 类目粒度远粗于具体商品，统计结果不参与预期售价校准（校准一律按关键词），因此本端点不服务于任何自动定价。
func (s *Server) getResaleMarketCategoryStats(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// category 是必填查询参数；应用层只去空白不校验非空，查不到时返回零值统计。
	category := r.URL.Query().Get("category")
	// stats、err 保存行情统计与查询失败原因。
	stats, err := s.resaleApplication().StatsByCategory(r.Context(), userID, category)
	if err != nil {
		writeResaleMarketReadError(w, r, err, "查询类目行情统计失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleMarketStatsResponse(stats))
}
