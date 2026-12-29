package server

import (
	"errors"

	resaleapp "xianyu-go/internal/application/resale"
)

// resaleAdoptionMoneyMessage 是接入请求体里金额解析失败时对外返回的固定文案。
// 解析失败原因可能来自 parseMoneyCents 的底层整数转换错误，绝不能原样回显：
// 底层错误文本既与使用者无关，也可能让调用方误以为「换个数字格式再试」就能通过格式校验。
const resaleAdoptionMoneyMessage = "金额格式错误"

// resaleListedItemAdoptionRequest 是一次老商品接入的请求 DTO；金额一律为元单位的字符串。
//
// 上架时间、状态与来源候选全部由服务端决定，调用方不得指定：
// 允许调用方指定上架时间就等于允许伪造压货起点，允许指定状态就等于允许跳过验货直接声称已上架。
// 请求体只承载「定位哪一件在售商品」「人工补录的成本与文本」「使用者已确认发货门禁行为变更」三类输入。
type resaleListedItemAdoptionRequest struct {
	// CookieID 是商品归属的账号标识；必须属于当前登录用户，归属校验在调用应用层之前完成。
	CookieID string `json:"cookie_id"`
	// ItemID 是平台商品标识；它与账号标识共同定位本地在售商品事实，缺任一项都无法定位。
	ItemID string `json:"item_id"`
	// Title 是采购单标题；留空时由本地商品标题预填，请求与本地事实都为空时按校验失败处理。
	Title string `json:"title"`
	// Category 是类目文本；留空时由本地商品类目预填，该预填值是平台类目标识而不是类目名称。
	Category string `json:"category"`
	// ConditionNote 是成色备注；老商品的成色通常未知，允许留空。
	ConditionNote string `json:"condition_note"`
	// Accessories 是配件清单；老商品的配件通常未知，允许留空。
	Accessories string `json:"accessories"`
	// BuyPrice 是买入价，单位为元；空串按 0 处理，应用层据此计算成本与底价。
	BuyPrice string `json:"buy_price"`
	// BuyShipping 是买入运费，单位为元；空串按 0 处理。
	BuyShipping string `json:"buy_shipping"`
	// SellShipping 是卖出运费，单位为元；空串或 0.00 表示沿用成本参数默认值。
	SellShipping string `json:"sell_shipping"`
	// TargetProfit 是目标毛利，单位为元；空串或 0.00 表示沿用成本参数默认值。
	TargetProfit string `json:"target_profit"`
	// FloorPrice 是人工显式指定的冻结底价，单位为元；留空表示按成本公式推导，零或负一律由应用层拒绝。
	FloorPrice string `json:"floor_price"`
	// BoughtAt 是买入时间（Unix 秒）；老商品买入时间通常未知，省略或 0 表示未知。
	BoughtAt int64 `json:"bought_at"`
	// ConfirmPhysicalShipment 表示使用者已确认接入后该商品所有订单都需登记快递单号才能自动确认发货；
	// 缺失或为假一律拒绝且不写入任何数据，因为接入会立刻改变该商品全部订单（含已在途订单）的发货门禁判定。
	ConfirmPhysicalShipment bool `json:"confirm_physical_shipment"`
}

// resaleListedItemAdoptionResponse 是一次老商品接入的结果响应 DTO。
//
// 三个能力标记与声明必须原样展示：把「看起来都是成功」的响应里隐藏知识同步不可用、
// 下架后状态不自动变更这两个事实，等于让使用者以为台账会自动跟进一件已经下架的商品。
// 该响应刻意不含任何账号凭证、平台原始错误文本与商品详情正文。
type resaleListedItemAdoptionResponse struct {
	// Purchase 是新建的采购单；它已处于已上架状态并带接入时刻作为上架时间。
	Purchase resalePurchaseResponse `json:"purchase"`
	// KnowledgeSyncAvailable 表示知识同步是否可用；老商品没有上架草稿，因此恒为 false，不得伪装成可用。
	KnowledgeSyncAvailable bool `json:"knowledge_sync_available"`
	// SaleRegistrationAvailable 表示销售登记是否可用；销售登记只要求采购单处于已上架状态，因此恒为 true。
	SaleRegistrationAvailable bool `json:"sale_registration_available"`
	// ShipmentGateChanged 表示发货单号门禁行为是否已因本次接入而变更；接入后恒为 true。
	ShipmentGateChanged bool `json:"shipment_gate_changed"`
	// Notices 是必须展示给使用者的中文声明；空值必须归一化为空数组而不是 null。
	Notices []string `json:"notices"`
}

// resaleListedItemRepriceResponse 是一次老商品改价的结果响应 DTO；金额单位为元。
//
// 该响应以采购单主键而不是草稿主键定位来源：老商品没有上架草稿，
// 用草稿主键会让调用方无法把结果对应回具体商品。它同样不含任何凭证、平台原始错误文本与商品标题正文。
type resaleListedItemRepriceResponse struct {
	// PurchaseID 是被改价的采购单主键。
	PurchaseID int64 `json:"purchase_id"`
	// BeforePrice 是改价前平台实际售价，单位为元；"0.00" 表示未取得可信平台快照，不等于零元。
	BeforePrice string `json:"before_price"`
	// AppliedPrice 是改价后平台实际生效售价，单位为元；"0.00" 表示价格未生效，不等于零元。
	AppliedPrice string `json:"applied_price"`
	// FloorPrice 是当时生效的冻结底价，单位为元；底价未确认时为 "0.00"。
	FloorPrice string `json:"floor_price"`
	// Skipped 表示本次是否被本地闸门拦下；为 true 时平台零请求。
	Skipped bool `json:"skipped"`
	// Reason 是中文原因摘要，可直接展示给使用者；不含任何凭证与商品标题正文。
	Reason string `json:"reason"`
}

// newResaleListedItemAdoptionResponse 把应用层接入结果转换为响应 DTO。
// result 是应用层接入结果；返回值是可直接序列化的响应 DTO，金额单位由分换算为元。
// 采购单直接复用既有采购单响应构造：接入不引入第二套采购单字段口径，两处字段一旦分叉就会让前端读到两种形状。
func newResaleListedItemAdoptionResponse(result resaleapp.AdoptListedItemResult) resaleListedItemAdoptionResponse {
	return resaleListedItemAdoptionResponse{
		Purchase:                  newResalePurchaseResponse(result.Purchase),
		KnowledgeSyncAvailable:    result.KnowledgeSyncAvailable,
		SaleRegistrationAvailable: result.SaleRegistrationAvailable,
		ShipmentGateChanged:       result.ShipmentGateChanged,
		Notices:                   nonNilStrings(result.Notices),
	}
}

// newResaleListedItemRepriceResponse 把应用层改价结果转换为老商品改价响应 DTO。
// purchaseID 由 handler 从路径解析后传入：应用层结果本身不带采购单主键，但调用方需要它把结果对应回具体商品。
// result 是应用层改价结果；返回值是可直接序列化的响应 DTO。
// 金额一律用 resaleapp.FormatCents 而不是 centsDecimal：改价结果里的价格可能来自平台快照，
// 本层不假设它们非负，统一走允许负号的格式化函数。
func newResaleListedItemRepriceResponse(purchaseID int64, result resaleapp.DraftRepriceResult) resaleListedItemRepriceResponse {
	return resaleListedItemRepriceResponse{
		PurchaseID:   purchaseID,
		BeforePrice:  resaleapp.FormatCents(result.BeforePriceCents),
		AppliedPrice: resaleapp.FormatCents(result.AppliedPriceCents),
		FloorPrice:   resaleapp.FormatCents(result.FloorPriceCents),
		Skipped:      result.Skipped,
		Reason:       result.Reason,
	}
}

// toAdoptListedItemInput 把接入请求 DTO 转换为应用层入参。
// req 是接入请求体；userID 是当前会话用户，采购单按用户归属，因此归属用户由 handler 传入而不是从请求体读取。
// 返回值是应用层入参与解析失败原因；失败原因恒为固定文案，调用方据此返回 400。
//
// 本函数只做格式解析，不做正负、底价与准入判定：那些判定属于应用层闸门，
// 传输层提前拦截会让应用层被单独调用时失去同一套约束。
func toAdoptListedItemInput(req resaleListedItemAdoptionRequest, userID int64) (resaleapp.AdoptListedItemInput, error) {
	// buyPriceCents、buyPriceErr 是解析后的买入价（单位：分）与解析失败原因。
	buyPriceCents, buyPriceErr := parseMoneyCents(req.BuyPrice)
	// buyShippingCents 保存 parseMoneyCents 的返回结果，buyShippingErr 保存其失败原因。
	buyShippingCents, buyShippingErr := parseMoneyCents(req.BuyShipping)
	// sellShippingCents 保存 parseMoneyCents 的返回结果，sellShippingErr 保存其失败原因。
	sellShippingCents, sellShippingErr := parseMoneyCents(req.SellShipping)
	// targetProfitCents 保存 parseMoneyCents 的返回结果，targetProfitErr 保存其失败原因。
	targetProfitCents, targetProfitErr := parseMoneyCents(req.TargetProfit)
	// floorPriceCents 保存 parseMoneyCents 的返回结果，floorPriceErr 保存其失败原因。
	floorPriceCents, floorPriceErr := parseMoneyCents(req.FloorPrice)
	if buyPriceErr != nil || buyShippingErr != nil || sellShippingErr != nil || targetProfitErr != nil || floorPriceErr != nil {
		return resaleapp.AdoptListedItemInput{}, errors.New(resaleAdoptionMoneyMessage)
	}
	return resaleapp.AdoptListedItemInput{
		UserID:                  userID,
		CookieID:                req.CookieID,
		ItemID:                  req.ItemID,
		Title:                   req.Title,
		Category:                req.Category,
		ConditionNote:           req.ConditionNote,
		Accessories:             req.Accessories,
		BuyPriceCents:           buyPriceCents,
		BuyShippingCents:        buyShippingCents,
		SellShippingCents:       sellShippingCents,
		TargetProfitCents:       targetProfitCents,
		FloorPriceCents:         floorPriceCents,
		BoughtAtUnix:            req.BoughtAt,
		ConfirmPhysicalShipment: req.ConfirmPhysicalShipment,
	}, nil
}
