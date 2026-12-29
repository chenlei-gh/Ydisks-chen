package server

import (
	"context"
	"errors"
	"net/http"

	resaleapp "xianyu-go/internal/application/resale"
)

// resaleAdoptionFailureMessage 是接入端点在未分类失败时对外返回的固定文案。
// 仓储与 SQL 细节绝不能原样回显：上层 fmt.Errorf 包装会把表名、列名与驱动错误文本带给客户端，
// 那既是内部实现泄露，也会让使用者误以为「换个参数再试」就能通过。
const resaleAdoptionFailureMessage = "老商品接入失败，请稍后重试"

// resaleAdoptionPortMissingMessage 是接入能力未装配时对外返回的固定文案。
// 端口缺失属于服务端装配问题而不是输入问题，因此落 500 而不是 400 或 409。
const resaleAdoptionPortMissingMessage = "老商品接入能力未接入，请联系管理员"

// resaleListedRepricePortMissingMessage 是老商品改价能力未装配时对外返回的固定文案。
// 它刻意落 502 而不是 500：改价必然依赖上游平台，契约里没有 500，
// 把「能力不可用」归入上游结果不可用可以让前端用同一套提示处理。
const resaleListedRepricePortMissingMessage = "老商品改价能力未接入，请联系管理员"

// resaleListedItemPort 是老商品接入与老商品改价的传输层端口。
//
// 它与主代理在 application_ports_resale.go 里定义的 ResaleListedItemPort 方法签名逐字一致：
// 传输层按消费者定义自己的窄接口，组合根交付的 *resaleapp.ServiceSet 同时满足两者，
// 因此无论主代理把该端口嵌入 ResalePort 还是单独加字段，本文件都能编译。
// 接入按用户归属：入参自带 UserID，采购单按用户隔离，不需要任何平台凭证。
type resaleListedItemPort interface {
	// AdoptListedItem 把一件已在售的老商品接入转卖工作台；发货门禁未确认时返回 ErrPhysicalShipmentUnconfirmed 且零写入。
	AdoptListedItem(ctx context.Context, input resaleapp.AdoptListedItemInput) (resaleapp.AdoptListedItemResult, error)
	// RepriceListedItem 对一件已接入的老商品执行一次受控降价；闸门不通过时零平台请求。
	RepriceListedItem(ctx context.Context, userID, purchaseID, newPriceCents int64) (resaleapp.DraftRepriceResult, error)
}

// listedItemPort 从转卖应用端口上取出老商品接入与改价能力。
// application 是转卖工作台对外暴露的全部 HTTP 用例；返回值是断言出的窄端口与断言是否成功。
// 断言失败（包括 application 为 nil 接口）时返回 false，由调用方落固定文案的错误而不是 panic。
func listedItemPort(application ResalePort) (resaleListedItemPort, bool) {
	// port、ok 分别是断言出的窄端口与断言结果；断言看动态类型，nil 接口必然失败。
	port, ok := application.(resaleListedItemPort)
	return port, ok
}

// writeResaleAdoptionError 把接入端点的应用错误映射为统一错误信封。
//
// 映射口径：输入校验失败 400；商品不存在或已软删、已接入过、多规格、未确认发货门禁 409；
// 端口未装配与其余未分类失败 500。
//
// 409 分支一律取哨兵的固定文案，绝不使用 err.Error()：接入链路上游会用 fmt.Errorf 包装仓储错误，
// 原样回显会把表名、列名与驱动错误文本带给客户端。409 在语义上表示「请求合法但当前事实不允许接入」，
// 它不是输入格式问题也不是服务端故障。
//
// 刻意不提供 502 与 429：接入全程零平台请求，既不存在上游不可用，也不存在频率限制。
func writeResaleAdoptionError(w http.ResponseWriter, r *http.Request, err error) {
	// validation 保存可直接展示给用户的校验失败原因。
	var validation *resaleapp.ValidationError
	switch {
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	case errors.Is(err, resaleapp.ErrPhysicalShipmentUnconfirmed):
		writeErrRequest(w, r, http.StatusConflict, "接入后该商品所有订单都需要登记快递单号，请先确认")
	case errors.Is(err, resaleapp.ErrListedItemAlreadyAdopted):
		writeErrRequest(w, r, http.StatusConflict, "该商品已接入转卖工作台")
	case errors.Is(err, resaleapp.ErrListedItemNotFound):
		writeErrRequest(w, r, http.StatusConflict, "本地在售商品不存在或已下架")
	case errors.Is(err, resaleapp.ErrListedItemMultiSpec):
		writeErrRequest(w, r, http.StatusConflict, "多规格商品不支持接入")
	case errors.Is(err, resaleapp.ErrListedItemPortMissing):
		writeErrRequest(w, r, http.StatusInternalServerError, resaleAdoptionPortMissingMessage)
	default:
		writeErrRequest(w, r, http.StatusInternalServerError, resaleAdoptionFailureMessage)
	}
}

// writeResaleListedRepriceError 把老商品改价端点的应用错误映射为统一错误信封。
//
// 映射口径与草稿改价逐字同语义：输入校验失败 400；采购单不存在 404；
// 采购单已不在已上架状态、缺少平台商品标识、冻结底价无效、底价被跌破、只降不涨被拒、
// 熔断、改价结果不确定、无关联采购单（成本下限未知）409；平台侧本地闸门拦下（平台零写请求）409；
// 频率受限 429；其余一律 502。
//
// 刻意不提供 500 分支：改价必然依赖上游平台，平台不可用、平台拒绝、凭证不可用与本地收口失败
// 都属于「上游结果不可用」，统一成 502 能让前端用同一套提示处理，也避免把平台原始报错泄露给使用者。
// 409 分支一律取固定文案，绝不回显 err.Error() 与平台字段原值。
func writeResaleListedRepriceError(w http.ResponseWriter, r *http.Request, err error) {
	// validation 保存可直接展示给用户的校验失败原因。
	var validation *resaleapp.ValidationError
	// localGate 保存平台侧本地闸门事实；它决定 409 响应里透出的具体拦截原因。
	var localGate *resaleapp.RepriceLocalGateError
	switch {
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	case errors.Is(err, resaleapp.ErrPurchaseNotFound):
		writeErrRequest(w, r, http.StatusNotFound, "采购单不存在")
	case errors.Is(err, resaleapp.ErrListedPurchaseNotListed):
		writeErrRequest(w, r, http.StatusConflict, "采购单已不在已上架状态，不能改价")
	case errors.Is(err, resaleapp.ErrListedItemIDMissing):
		writeErrRequest(w, r, http.StatusConflict, "采购单缺少平台商品标识，不能改价")
	case errors.Is(err, resaleapp.ErrListedRepriceInvalidFloor):
		writeErrRequest(w, r, http.StatusConflict, "冻结底价无效，无法确认成本下限，不能改价")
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

// adoptResaleListedItem 把一件已在售的老商品接入转卖工作台。
//
// 处理顺序不可调整：先解析请求体，再按请求里的账号校验归属，最后才调用应用层建单。
// 归属校验必须排在应用层调用之前，否则调用方可以拿别人的账号为自己的商品建单，
// 让别人的发货门禁判定被悄悄改写。
//
// 本端点零平台请求，只读本地 item_info 事实。接入会立刻让该商品的所有订单（含已在途订单）
// 被发货单号门禁判定为实物订单，因此未确认发货门禁变更时返回 409 且不写入任何数据。
func (s *Server) adoptResaleListedItem(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；采购单按用户归属。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// req 是携带定位标识、人工补录成本与发货门禁确认的请求体 DTO。
	var req resaleListedItemAdoptionRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// 商品归属账号必须属于当前用户；该校验只读账号所有权元数据，不解密凭证。
	if !s.requireCookieOwnership(w, r, req.CookieID) {
		return
	}
	// input、inputErr 保存转换后的应用层入参与金额解析失败原因。
	input, inputErr := toAdoptListedItemInput(req, userID)
	if inputErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, inputErr.Error())
		return
	}
	// port、portOK 分别是老商品接入与改价的窄端口及其断言结果。
	port, portOK := listedItemPort(s.resaleApplication())
	if !portOK {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleAdoptionPortMissingMessage)
		return
	}
	// result、err 保存接入结果与失败原因；本端点零平台请求，不存在重试。
	result, err := port.AdoptListedItem(r.Context(), input)
	if err != nil {
		writeResaleAdoptionError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, newResaleListedItemAdoptionResponse(result))
}

// repriceResaleListedItem 对一件已接入的老商品执行一次受控降价。
//
// 处理顺序不可调整：先解析路径与请求体，再纯本地读取采购单，然后按采购单上的上架账号校验归属，
// 再校验二次确认与金额，最后才调用应用层发起恰好一次平台改价请求。
// 归属校验必须排在应用层调用之前，否则调用方可以拿别人的账号去给别人的商品改价；
// 而采购单必须先读才知道上架账号，且读取是纯本地读、零平台请求。
//
// 采购单读取必须排在金额解析之前：采购单不存在时该请求在语义上就是「目标不存在」，
// 无论请求体里的金额文本是否可解析都应该落 404，否则调用方会按 400 去修一个根本不存在的目标。
//
// 一次调用在应用层内部最多对应「读快照 → 写编辑 → 回读确认」三次平台请求，不翻页、不轮询、不自动重放。
// 老商品改价与草稿改价共用同一套频率配额与熔断状态：审计事件以草稿主键 0 标识老商品来源，
// 频率统计按账号聚合，因此两种来源的配额天然互通。
func (s *Server) repriceResaleListedItem(w http.ResponseWriter, r *http.Request) {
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
	// req 是携带改价目标与二次确认的请求体 DTO。
	var req resaleRepriceRequest
	// decodeErr 保存 decodeJSON 调用的失败原因。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// application 是转卖工作台对外暴露的全部 HTTP 用例；本端点既要用它读采购单，也要从中取出改价能力。
	application := s.resaleApplication()
	// port、portOK 分别是老商品接入与改价的窄端口及其断言结果。
	// 断言必须排在采购单读取之前：应用端口未装配时它就是 nil 接口，先读采购单会在方法调用处崩溃，
	// 而崩溃会逃逸成契约里不存在的 500。
	port, portOK := listedItemPort(application)
	if !portOK {
		writeErrRequest(w, r, http.StatusBadGateway, resaleListedRepricePortMissingMessage)
		return
	}
	// purchase、getErr 保存待改价的采购单与读取失败原因；读不到采购单就不允许发起任何平台请求。
	purchase, getErr := application.GetPurchase(r.Context(), userID, purchaseID)
	if getErr != nil {
		writeResaleListedRepriceError(w, r, getErr)
		return
	}
	// 上架账号必须属于当前用户；该校验只读账号所有权元数据，不解密凭证。
	if !s.requireCookieOwnership(w, r, purchase.ListedCookieID) {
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
	result, err := port.RepriceListedItem(r.Context(), userID, purchaseID, newPriceCents)
	// 平台已确认改价生效时必须返回成功，哪怕审计写入失败：
	// 改价是真实发生的写操作，把「已生效」翻成错误状态码会让使用者以为价格没改而再点一次，
	// 从而对同一件商品发出第二次真实降价。
	// 判据：生效价非零且错误链里没有不确定哨兵。本应用层的每一条「平台未确认生效」路径要么生效价为零
	// （被本地闸门拦下或平台明确拒绝），要么同时带不确定哨兵（写前售价缺失、价格漂移、生效价不符），
	// 因此「生效价非零且不含不确定哨兵」只可能来自「平台已确认生效」这一条路径。
	if !errors.Is(err, resaleapp.ErrRepriceUncertain) && result.AppliedPriceCents > 0 {
		// response 是成功响应；审计缺失时在原因里显式告知使用者需要补记，但不改变成功语义。
		response := newResaleListedItemRepriceResponse(purchaseID, result)
		if err != nil {
			response.Reason += resaleRepriceAuditMissingSuffix
		}
		writeJSON(w, http.StatusOK, response)
		return
	}
	if err != nil {
		writeResaleListedRepriceError(w, r, err)
		return
	}
	// 平台既没报错也没确认生效价：应用层不会走到这里，兜底按失败处理以免谎报改价成功。
	writeErrRequest(w, r, http.StatusBadGateway, resaleRepriceFailureMessage)
}
