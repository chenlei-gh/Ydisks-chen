package server

import (
	"errors"
	"net/http"
	"strconv"

	resaleapp "xianyu-go/internal/application/resale"
)

// resaleRepriceFailureMessage 是改价失败时对外返回的固定文案。
// 平台错误（风控中止、会话失效、签名令牌耗尽、平台明确拒绝）不得原样回显：
// 平台原始报错既可能包含账号相关内部标识，也可能让使用者误以为「重试几次就好」而反复触发风控。
// 固定文案只传达「本次改价没成功」这一事实；是否需要人工核对由状态码与审计列表告知使用者。
const resaleRepriceFailureMessage = "商品改价失败，请稍后重试"

// resaleRepriceAuditMissingSuffix 是改价已生效但审计写入失败时追加到原因里的说明。
// 它必须出现在成功响应里而不是错误里：把「已生效」翻成失败会让使用者以为价格没改而再点一次，
// 从而对同一件商品发出第二次真实降价。
const resaleRepriceAuditMissingSuffix = "（改价已生效，但审计记录写入失败，需要补记）"

// resaleRepriceEventsDefaultLimit 是审计列表端点未指定条数时使用的默认值。
// 与持久层默认值保持同一数量级：单账号单日平台改价上限为 10 次，200 条足以覆盖数周内的全部尝试。
// 两处取值不一致会让调用方在未指定条数时拿到与熔断闸门扫描窗口不同口径的结果。
const resaleRepriceEventsDefaultLimit = 200

// resaleRepriceEventsMaxLimit 是审计列表端点允许的最大条数，防止一次拉取过多记录撑爆响应。
const resaleRepriceEventsMaxLimit = 1000

// writeResaleRepriceError 把改价端点的应用错误映射为统一错误信封。
//
// 映射口径：输入校验失败（含缺少二次确认）400；草稿或采购单不存在 404；
// 草稿已锁定、底价被跌破、只降不涨被拒、草稿远端状态不确定、改价结果不确定 409；
// 平台侧本地闸门拦下（平台零写请求）409；频率受限 429；熔断 409；无关联采购单（成本下限未知）409；其余一律 502。
//
// 平台侧本地闸门必须落 409 而不是 502：平台快照已读到、写请求确认未发出、价格未变，
// 它是「商品条件不成立」而不是「上游结果不可用」，落 502 会让使用者以为重试就能成功。
// 该分支只按闸门类型渲染固定中文文案并透出平台层固定安全说明，绝不回显平台字段原值。
//
// 刻意不提供 500 分支：改价必然依赖上游平台，平台不可用、平台拒绝、凭证不可用与本地收口失败
// 都属于「上游结果不可用」，统一成 502 能让前端用同一套提示处理，也避免把平台原始报错泄露给使用者。
//
// 本函数只在「平台未确认改价生效」时调用。平台已确认生效（含审计缺失）由 handler 直接返回 200，
// 因为改价是真实发生的写操作，把它翻成错误状态码会诱导使用者重复点击。
func writeResaleRepriceError(w http.ResponseWriter, r *http.Request, err error) {
	// validation 保存可直接展示给用户的校验失败原因。
	var validation *resaleapp.ValidationError
	// localGate 保存平台侧本地闸门事实；它决定 409 响应里透出的具体拦截原因。
	var localGate *resaleapp.RepriceLocalGateError
	switch {
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	case errors.Is(err, resaleapp.ErrDraftNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "上架草稿不存在")
	case errors.Is(err, resaleapp.ErrPurchaseNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "采购单不存在")
	case errors.Is(err, resaleapp.ErrDraftLocked):
		writeErrRequest(w, r, http.StatusConflict, "草稿或采购单已锁定，不能改价")
	case errors.Is(err, resaleapp.ErrRepriceDraftUncertain):
		writeErrRequest(w, r, http.StatusConflict, "草稿远端状态不确定，不能改价，需人工核对")
	case errors.Is(err, resaleapp.ErrRepriceFloorBreach):
		writeErrRequest(w, r, http.StatusConflict, "改价目标跌破冻结底价")
	case errors.Is(err, resaleapp.ErrRepriceNotDecrease):
		writeErrRequest(w, r, http.StatusConflict, "改价目标不低于平台当前售价，本批只做降价")
	case errors.Is(err, resaleapp.ErrRepriceCircuitOpen):
		writeErrRequest(w, r, http.StatusConflict, "改价已熔断，需人工核对后恢复")
	case errors.Is(err, resaleapp.ErrRepriceUncertain):
		writeErrRequest(w, r, http.StatusConflict, "改价结果不确定，需人工核对")
	case errors.Is(err, resaleapp.ErrRepriceLocalGate) && errors.As(err, &localGate):
		// message 是透出给使用者的具体拦截原因；闸门类型闭集 + 平台层固定安全说明，不含平台字段原值。
		writeErrRequest(w, r, http.StatusConflict, localGate.Error())
	case errors.Is(err, resaleapp.ErrNoFloor):
		writeErrRequest(w, r, http.StatusConflict, "无关联采购单，无法确认成本下限，不能改价")
	case errors.Is(err, resaleapp.ErrRepriceRateLimited):
		writeErrRequest(w, r, http.StatusTooManyRequests, "改价频率受限，请稍后再试")
	default:
		writeErrRequest(w, r, http.StatusBadGateway, resaleRepriceFailureMessage)
	}
}

// repriceResaleDraft 对一件已上架商品执行一次受控降价。
//
// 处理顺序不可调整：先解析路径与请求体，再纯本地读取草稿，然后按草稿上的上架账号校验归属，
// 最后才调用应用层发起恰好一次平台改价请求。
// 归属校验必须排在应用层调用之前，否则调用方可以拿别人的账号去给别人的商品改价；
// 而草稿必须先读才知道上架账号，且读取是纯本地读、零平台请求。
//
// 一次调用在应用层内部最多对应「读快照 → 写编辑 → 回读确认」三次平台请求，不翻页、不轮询、不自动重放。
// 草稿处于不确定状态时返回 409 且永久禁止自动重放；平台结果不确定时同样返回 409。
//
// 二次确认在本层校验：应用层改价用例的签名不含确认参数（频率、底价、熔断与状态闸门都在应用层），
// 因此「使用者已确认这一件商品会被真实降价」这一项人工意图由传输层承载，
// 缺少它时返回 400 且不发起任何平台请求。
func (s *Server) repriceResaleDraft(w http.ResponseWriter, r *http.Request) {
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
	// req 是携带改价目标与二次确认的请求体 DTO。
	var req resaleRepriceRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// draft、getErr 保存待改价的草稿与读取失败原因；读不到草稿就不允许发起任何平台请求。
	draft, getErr := s.resaleApplication().GetDraft(r.Context(), userID, id)
	if getErr != nil {
		writeResaleRepriceError(w, r, getErr)
		return
	}
	// 上架账号必须属于当前用户；该校验只读账号所有权元数据，不解密凭证。
	if !s.requireCookieOwnership(w, r, draft.ListedCookieID) {
		return
	}
	// 二次确认必须在任何应用层调用之前校验：改价会真实降低平台在售价格，不允许隐式触发。
	if !req.Confirm {
		writeErrRequest(w, r, http.StatusBadRequest, "改价必须二次确认")
		return
	}
	// newPriceCents、priceErr 保存解析后的改价目标（单位：分）与解析失败原因。
	newPriceCents, priceErr := toRepricePriceCents(req.Price)
	if priceErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, priceErr.Error())
		return
	}
	// result、err 保存改价结果与失败原因；一次调用只发起一次平台改价请求，这里绝不重试。
	result, err := s.resaleApplication().RepriceDraft(r.Context(), userID, id, newPriceCents)
	// 平台已确认改价生效时必须返回成功，哪怕审计写入失败：
	// 改价是真实发生的写操作，把「已生效」翻成错误状态码会让使用者以为价格没改而再点一次，
	// 从而对同一件商品发出第二次真实降价。
	// 判据：生效价非零且错误链里没有不确定哨兵。本应用层的每一条「平台未确认生效」路径要么生效价为零
	// （被本地闸门拦下或平台明确拒绝），要么同时带不确定哨兵（写前售价缺失、价格漂移、生效价不符），
	// 因此「生效价非零且不含不确定哨兵」只可能来自「平台已确认生效」这一条路径。
	if !errors.Is(err, resaleapp.ErrRepriceUncertain) && result.AppliedPriceCents > 0 {
		// response 是成功响应；审计缺失时在原因里显式告知使用者需要补记，但不改变成功语义。
		response := newResaleRepriceResponse(id, result)
		if err != nil {
			response.Reason += resaleRepriceAuditMissingSuffix
		}
		writeJSON(w, http.StatusOK, response)
		return
	}
	if err != nil {
		writeResaleRepriceError(w, r, err)
		return
	}
	// 平台既没报错也没确认生效价：应用层不会走到这里，兜底按失败处理以免谎报改价成功。
	writeErrRequest(w, r, http.StatusBadGateway, resaleRepriceFailureMessage)
}

// listResaleRepriceEvents 返回当前用户的改价审计事件，按时间倒序排列。
//
// 本端点只读本地审计事实，不发起任何平台请求，也不读取或解密任何账号凭证。
// limit 查询参数非法时返回 400；未指定时使用默认值，超过硬上限时压到硬上限而不是报错：
// 超出 `limit` 或硬上限的记录直接截断；响应是裸数组，不携带 `truncated`/`has_more`，前端不得假定返回已覆盖全部历史。
func (s *Server) listResaleRepriceEvents(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// limit 是收敛后的返回条数：未指定时用默认值，过大时压到硬上限。
	limit := resaleRepriceEventsDefaultLimit
	// rawLimit 是调用方在查询参数里给出的原始条数文本。
	rawLimit := r.URL.Query().Get("limit")
	if rawLimit != "" {
		// parsedLimit、parseErr 保存解析后的条数与解析失败原因。
		parsedLimit, parseErr := strconv.Atoi(rawLimit)
		if parseErr != nil || parsedLimit <= 0 {
			writeErrRequest(w, r, http.StatusBadRequest, "条数参数无效")
			return
		}
		if parsedLimit > resaleRepriceEventsMaxLimit {
			parsedLimit = resaleRepriceEventsMaxLimit
		}
		limit = parsedLimit
	}
	// events、err 保存审计事件与查询失败原因。
	events, err := s.resaleApplication().ListRepriceEvents(r.Context(), userID, limit)
	if err != nil {
		writeResaleError(w, r, err, "查询改价审计失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleRepriceEventResponses(events))
}
