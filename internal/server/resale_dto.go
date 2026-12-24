package server

import (
	"errors"

	resaleapp "xianyu-go/internal/application/resale"
)

// resalePurchaseResponse 是采购单的响应 DTO；金额一律为元单位的两位小数字符串，避免前端处理浮点。
type resalePurchaseResponse struct {
	// ID 是采购单主键。
	ID int64 `json:"id"`
	// SourceItemID 是原卖家商品标识，无法获取时为空串。
	SourceItemID string `json:"source_item_id"`
	// SourceURL 是原商品链接，仅作为人工核对依据。
	SourceURL string `json:"source_url"`
	// Title 是买入时记录的商品标题。
	Title string `json:"title"`
	// Category 是类目文本。
	Category string `json:"category"`
	// ConditionNote 是成色备注。
	ConditionNote string `json:"condition_note"`
	// Accessories 是配件清单。
	Accessories string `json:"accessories"`
	// BuyPrice 是买入价，单位为元，不含运费。
	BuyPrice string `json:"buy_price"`
	// BuyShipping 是买入运费，单位为元。
	BuyShipping string `json:"buy_shipping"`
	// SellShipping 是卖出运费，单位为元；"0.00" 表示沿用成本参数默认值。
	SellShipping string `json:"sell_shipping"`
	// TargetProfit 是目标毛利，单位为元；"0.00" 表示沿用成本参数默认值。
	TargetProfit string `json:"target_profit"`
	// ExpectedPrice 是预期售价，单位为元；"0.00" 表示尚未校准。
	ExpectedPrice string `json:"expected_price"`
	// FloorPrice 是服务按成本参数冻结的最低售价，单位为元；调用方不能直接指定。
	FloorPrice string `json:"floor_price"`
	// Status 是采购单状态：pending_inspect、inspected、listed、sold、returned 或 abandoned。
	Status string `json:"status"`
	// ListedCookieID 是上架账号标识，未上架时为空串。
	ListedCookieID string `json:"listed_cookie_id"`
	// ListedItemID 是上架后的平台商品标识，未上架时为空串。
	ListedItemID string `json:"listed_item_id"`
	// BoughtAt 是买入时间（Unix 秒），0 表示未填写。
	BoughtAt int64 `json:"bought_at"`
	// ListedAt 是实际成功上架的时间（Unix 秒），0 表示未上架或迁移前上架的历史行。
	// 该字段由上架发布回写，调用方不能通过请求指定：压货天数必须从真实上架时间算起。
	ListedAt int64 `json:"listed_at"`
	// CreatedAt 是记录创建时间（Unix 秒）。
	CreatedAt int64 `json:"created_at"`
	// UpdatedAt 是最近更新时间（Unix 秒）。
	UpdatedAt int64 `json:"updated_at"`
}

// resalePurchaseRequest 是创建或覆盖采购单的请求 DTO。
// 底价由服务端按成本参数重算，因此本请求体不接受任何底价字段。
type resalePurchaseRequest struct {
	// SourceItemID 是原卖家商品标识，可为空串。
	SourceItemID string `json:"source_item_id"`
	// SourceURL 是原商品链接，仅作为人工核对依据。
	SourceURL string `json:"source_url"`
	// Title 是买入时记录的商品标题，必填。
	Title string `json:"title"`
	// Category 是类目文本。
	Category string `json:"category"`
	// ConditionNote 是成色备注。
	ConditionNote string `json:"condition_note"`
	// Accessories 是配件清单。
	Accessories string `json:"accessories"`
	// BuyPrice 是买入价，单位为元，不含运费。
	BuyPrice string `json:"buy_price"`
	// BuyShipping 是买入运费，单位为元。
	BuyShipping string `json:"buy_shipping"`
	// SellShipping 是卖出运费，单位为元；空串或 "0.00" 表示沿用成本参数默认值。
	SellShipping string `json:"sell_shipping"`
	// TargetProfit 是目标毛利，单位为元；空串或 "0.00" 表示沿用成本参数默认值。
	TargetProfit string `json:"target_profit"`
	// ExpectedPrice 是预期售价，单位为元；空串表示尚未校准。
	ExpectedPrice string `json:"expected_price"`
	// Status 是采购单状态；空串表示使用默认的 pending_inspect。
	Status string `json:"status"`
	// ListedCookieID 是上架账号标识，未上架时为空串。
	ListedCookieID string `json:"listed_cookie_id"`
	// ListedItemID 是上架后的平台商品标识，未上架时为空串。
	ListedItemID string `json:"listed_item_id"`
	// BoughtAt 是买入时间（Unix 秒），0 表示未填写。
	BoughtAt int64 `json:"bought_at"`
}

// resaleCostSettingsResponse 是成本参数的响应 DTO；费率单位为万分比，金额单位为元。
type resaleCostSettingsResponse struct {
	// PlatformFeeBps 是平台服务费率，单位为万分比（100 表示 1%）。
	PlatformFeeBps int `json:"platform_fee_bps"`
	// ReturnLossBps 是退货损耗率，单位为万分比（100 表示 1%）。
	ReturnLossBps int `json:"return_loss_bps"`
	// DefaultSellShipping 是默认卖出运费，单位为元。
	DefaultSellShipping string `json:"default_sell_shipping"`
	// DefaultTargetProfit 是默认目标毛利，单位为元。
	DefaultTargetProfit string `json:"default_target_profit"`
	// PressureDays 是压货天数阈值，超过则给出降价建议；0 表示不提醒。
	PressureDays int `json:"pressure_days"`
	// UpdatedAt 是最近更新时间（Unix 秒）；从未保存过时为 0。
	UpdatedAt int64 `json:"updated_at"`
}

// resaleCostSettingsRequest 是保存成本参数的请求 DTO；归属用户由会话决定，因此不接受 user_id。
type resaleCostSettingsRequest struct {
	// PlatformFeeBps 是平台服务费率，单位为万分比（100 表示 1%）。
	PlatformFeeBps int `json:"platform_fee_bps"`
	// ReturnLossBps 是退货损耗率，单位为万分比（100 表示 1%）。
	ReturnLossBps int `json:"return_loss_bps"`
	// DefaultSellShipping 是默认卖出运费，单位为元。
	DefaultSellShipping string `json:"default_sell_shipping"`
	// DefaultTargetProfit 是默认目标毛利，单位为元。
	DefaultTargetProfit string `json:"default_target_profit"`
	// PressureDays 是压货天数阈值，超过则给出降价建议；0 表示不提醒。
	PressureDays int `json:"pressure_days"`
}

// newResalePurchaseResponse 把应用层采购单转换为响应 DTO。
func newResalePurchaseResponse(purchase resaleapp.Purchase) resalePurchaseResponse {
	return resalePurchaseResponse{
		ID: purchase.ID, SourceItemID: purchase.SourceItemID, SourceURL: purchase.SourceURL,
		Title: purchase.Title, Category: purchase.Category, ConditionNote: purchase.ConditionNote, Accessories: purchase.Accessories,
		BuyPrice: centsDecimal(purchase.BuyPriceCents), BuyShipping: centsDecimal(purchase.BuyShippingCents),
		SellShipping: centsDecimal(purchase.SellShippingCents), TargetProfit: centsDecimal(purchase.TargetProfitCents),
		ExpectedPrice: centsDecimal(purchase.ExpectedPriceCents), FloorPrice: centsDecimal(purchase.FloorPriceCents),
		Status: purchase.Status, ListedCookieID: purchase.ListedCookieID, ListedItemID: purchase.ListedItemID,
		BoughtAt: purchase.BoughtAtUnix, ListedAt: purchase.ListedAtUnix,
		CreatedAt: purchase.CreatedAtUnix, UpdatedAt: purchase.UpdatedAtUnix,
	}
}

// toPurchase 把请求 DTO 转换为应用层采购单；金额解析失败返回面向用户的错误。
// 归属用户与主键由 handler 传入，底价由应用层重算后覆盖。
func (req resalePurchaseRequest) toPurchase(userID, id int64) (resaleapp.Purchase, error) {
	// buyPriceCents、buyShippingCents、sellShippingCents、targetProfitCents、expectedPriceCents 是解析后的金额，单位为分。
	buyPriceCents, buyPriceErr := parseMoneyCents(req.BuyPrice)
	// buyShippingCents 保存 parseMoneyCents 的返回结果，buyShippingErr 保存其失败原因。
	buyShippingCents, buyShippingErr := parseMoneyCents(req.BuyShipping)
	// sellShippingCents 保存 parseMoneyCents 的返回结果，sellShippingErr 保存其失败原因。
	sellShippingCents, sellShippingErr := parseMoneyCents(req.SellShipping)
	// targetProfitCents 保存 parseMoneyCents 的返回结果，targetProfitErr 保存其失败原因。
	targetProfitCents, targetProfitErr := parseMoneyCents(req.TargetProfit)
	// expectedPriceCents 保存 parseMoneyCents 的返回结果，expectedPriceErr 保存其失败原因。
	expectedPriceCents, expectedPriceErr := parseMoneyCents(req.ExpectedPrice)
	if buyPriceErr != nil || buyShippingErr != nil || sellShippingErr != nil || targetProfitErr != nil || expectedPriceErr != nil {
		return resaleapp.Purchase{}, errors.New("金额格式错误")
	}
	return resaleapp.Purchase{
		ID: id, UserID: userID, SourceItemID: req.SourceItemID, SourceURL: req.SourceURL,
		Title: req.Title, Category: req.Category, ConditionNote: req.ConditionNote, Accessories: req.Accessories,
		BuyPriceCents: buyPriceCents, BuyShippingCents: buyShippingCents, SellShippingCents: sellShippingCents,
		TargetProfitCents: targetProfitCents, ExpectedPriceCents: expectedPriceCents,
		Status: req.Status, ListedCookieID: req.ListedCookieID, ListedItemID: req.ListedItemID,
		BoughtAtUnix: req.BoughtAt,
	}, nil
}

// newResaleCostSettingsResponse 把应用层成本参数转换为响应 DTO。
func newResaleCostSettingsResponse(settings resaleapp.CostSettings) resaleCostSettingsResponse {
	return resaleCostSettingsResponse{
		PlatformFeeBps: settings.PlatformFeeBps, ReturnLossBps: settings.ReturnLossBps,
		DefaultSellShipping: centsDecimal(settings.DefaultSellShippingCents), DefaultTargetProfit: centsDecimal(settings.DefaultTargetProfitCents),
		PressureDays: settings.PressureDays, UpdatedAt: settings.UpdatedAtUnix,
	}
}

// toCostSettings 把请求 DTO 转换为应用层成本参数；金额解析失败返回面向用户的错误。
func (req resaleCostSettingsRequest) toCostSettings(userID int64) (resaleapp.CostSettings, error) {
	// shippingCents、shippingErr 是解析后的默认卖出运费，单位为分。
	shippingCents, shippingErr := parseMoneyCents(req.DefaultSellShipping)
	// profitCents 保存 parseMoneyCents 的返回结果，profitErr 保存其失败原因。
	profitCents, profitErr := parseMoneyCents(req.DefaultTargetProfit)
	if shippingErr != nil || profitErr != nil {
		return resaleapp.CostSettings{}, errors.New("金额格式错误")
	}
	return resaleapp.CostSettings{
		UserID: userID, PlatformFeeBps: req.PlatformFeeBps, ReturnLossBps: req.ReturnLossBps,
		DefaultSellShippingCents: shippingCents, DefaultTargetProfitCents: profitCents,
		PressureDays: req.PressureDays,
	}, nil
}
