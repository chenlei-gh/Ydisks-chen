package server

import (
	resaleapp "xianyu-go/internal/application/resale"
)

// resaleSaleCandidateResponse 是一条可登记为成交的候选订单响应 DTO。
//
// amount 是订单金额原文，可能带货币符号与千位分隔符，也可能为空串，只用于人工核对；
// amount_price 是换算后的「元」文本，amount_valid 为 false 时恒为 "0.00"——
// 金额不可解析的候选必须由前端禁用而不是隐藏，隐藏会让使用者以为订单丢了。
// created_at、paid_at 与 quantity 都是订单原文文本：平台时间与数量格式未实测，
// 因此一律按字符串原样返回，不在传输层做任何解析或换算。
type resaleSaleCandidateResponse struct {
	// OrderID 是候选订单标识；登记成交时按它关联本地订单事实。
	OrderID string `json:"order_id"`
	// CookieID 是订单所属账号标识，用于与采购单的上架账号人工核对。
	CookieID string `json:"cookie_id"`
	// ItemID 是订单商品标识，用于与采购单的上架商品人工核对。
	ItemID string `json:"item_id"`
	// Amount 是订单金额原文，可能为空串。
	Amount string `json:"amount"`
	// AmountPrice 是换算后的成交金额，单位为元；金额不可解析时为 "0.00"。
	AmountPrice string `json:"amount_price"`
	// AmountValid 表示金额是否可解析；为 false 时该候选禁止登记成交。
	AmountValid bool `json:"amount_valid"`
	// Quantity 是订单数量原文，只作展示，不参与任何算术。
	Quantity string `json:"quantity"`
	// OrderStatus 是归一后的订单状态文本；原文为空串时归一为 unknown。
	OrderStatus string `json:"order_status"`
	// BuyerID 是买家标识，只作人工核对。
	BuyerID string `json:"buyer_id"`
	// CreatedAt 是订单创建时间原文，平台格式未实测，只作展示。
	CreatedAt string `json:"created_at"`
	// PaidAt 是订单付款时间原文，平台格式未实测，只作展示。
	PaidAt string `json:"paid_at"`
	// AlreadyRegistered 表示该订单是否已登记过销售单；前端据此禁用而不是隐藏。
	AlreadyRegistered bool `json:"already_registered"`
}

// resaleSaleResponse 是一条已登记销售单的响应 DTO；金额一律为元单位的两位小数字符串。
// 归属用户由会话决定，因此本 DTO 不返回 user_id；订单数量保留原文，不参与任何算术。
type resaleSaleResponse struct {
	// ID 是销售单主键。
	ID int64 `json:"id"`
	// PurchaseID 是成交对应的采购单主键。
	PurchaseID int64 `json:"purchase_id"`
	// OrderID 是本地订单表中的订单标识；同一订单只能登记一条销售单。
	OrderID string `json:"order_id"`
	// CookieID 是成交账号标识，取自订单的账号列。
	CookieID string `json:"cookie_id"`
	// ItemID 是成交商品标识，取自订单的商品列。
	ItemID string `json:"item_id"`
	// Amount 是整单成交金额，单位为元。
	Amount string `json:"amount"`
	// Quantity 是订单数量原文，只作展示。
	Quantity string `json:"quantity"`
	// OrderStatus 是登记时的订单状态原文（已归一）。
	OrderStatus string `json:"order_status"`
	// Returned 表示该销售单是否已发生卖出退货；毛利口径只统计未退货的成交。
	Returned bool `json:"returned"`
	// SoldAt 是成交时间（Unix 秒）。
	SoldAt int64 `json:"sold_at"`
	// CreatedAt 是记录创建时间（Unix 秒）。
	CreatedAt int64 `json:"created_at"`
	// UpdatedAt 是最近更新时间（Unix 秒）。
	UpdatedAt int64 `json:"updated_at"`
}

// resaleSaleRequest 是登记一条销售单的请求 DTO。
// 归属用户由会话决定、采购单由路径决定，因此本请求体不接受 user_id 与 purchase_id。
// 本请求体刻意只接收订单标识与成交时间：成交金额、数量、订单状态与连接键全部由应用层
// 从本地订单事实读取，调用方指定它们会让登记绕过订单核对，把毛利写成假账。
type resaleSaleRequest struct {
	// OrderID 是要登记为成交的订单标识，必填且必须在本地订单表中存在。
	OrderID string `json:"order_id"`
	// SoldAt 是成交时间（Unix 秒）；0 表示由服务按当前时间写入，负数会被拒绝。
	SoldAt int64 `json:"sold_at"`
}

// newResaleSaleCandidateResponse 把应用层候选订单转换为响应 DTO。
// 金额一律用 FormatCents：候选金额来自订单文本换算，可能为负（平台给出负金额时），
// centsDecimal 对负数会输出错误文本。
func newResaleSaleCandidateResponse(candidate resaleapp.SaleCandidate) resaleSaleCandidateResponse {
	return resaleSaleCandidateResponse{
		OrderID: candidate.OrderID, CookieID: candidate.CookieID, ItemID: candidate.ItemID,
		Amount: candidate.Amount, AmountPrice: resaleapp.FormatCents(candidate.AmountCents),
		AmountValid: candidate.AmountValid, Quantity: candidate.Quantity,
		OrderStatus: candidate.OrderStatus, BuyerID: candidate.BuyerID,
		CreatedAt: candidate.CreatedAt, PaidAt: candidate.PaidAt,
		AlreadyRegistered: candidate.AlreadyRegistered,
	}
}

// newResaleSaleCandidateResponses 把应用层候选订单切片转换为响应 DTO 切片；空结果必须返回 [] 而不是 null。
func newResaleSaleCandidateResponses(candidates []resaleapp.SaleCandidate) []resaleSaleCandidateResponse {
	// out 预分配与入参等长的切片，保证空结果仍是非 nil 的空数组。
	out := make([]resaleSaleCandidateResponse, 0, len(candidates))
	// candidate 是当前待转换的候选订单。
	for _, candidate := range candidates {
		out = append(out, newResaleSaleCandidateResponse(candidate))
	}
	return out
}

// newResaleSaleResponse 把应用层销售单转换为响应 DTO。
func newResaleSaleResponse(sale resaleapp.Sale) resaleSaleResponse {
	return resaleSaleResponse{
		ID: sale.ID, PurchaseID: sale.PurchaseID, OrderID: sale.OrderID,
		CookieID: sale.CookieID, ItemID: sale.ItemID,
		Amount: resaleapp.FormatCents(sale.AmountCents), Quantity: sale.Quantity,
		OrderStatus: sale.OrderStatus, Returned: sale.Returned,
		SoldAt: sale.SoldAtUnix, CreatedAt: sale.CreatedAtUnix, UpdatedAt: sale.UpdatedAtUnix,
	}
}

// newResaleSaleResponses 把应用层销售单切片转换为响应 DTO 切片；空结果必须返回 [] 而不是 null。
func newResaleSaleResponses(sales []resaleapp.Sale) []resaleSaleResponse {
	// out 预分配与入参等长的切片，保证空结果仍是非 nil 的空数组。
	out := make([]resaleSaleResponse, 0, len(sales))
	// sale 是当前待转换的销售单。
	for _, sale := range sales {
		out = append(out, newResaleSaleResponse(sale))
	}
	return out
}

// toSale 把请求 DTO 转换为应用层销售单。
// 归属用户与采购单主键由 handler 传入；本转换不做任何校验，订单标识长度、订单存在性、
// 连接键一致性与订单状态白名单全部交给应用层，保证「拒绝规则只有一处」。
func (req resaleSaleRequest) toSale(userID, purchaseID int64) resaleapp.Sale {
	return resaleapp.Sale{
		UserID: userID, PurchaseID: purchaseID, OrderID: req.OrderID, SoldAtUnix: req.SoldAt,
	}
}
