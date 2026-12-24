package server

import (
	"errors"

	resaleapp "xianyu-go/internal/application/resale"
)

// resaleReturnResponse 是一条退货对账记录的响应 DTO；金额一律为元单位的两位小数字符串。
// 归属用户由会话决定，因此本 DTO 不返回 user_id。
// 卖出退货的 sale_id 指向具体销售单；买入退款没有销售单，恒为 0（列类型为整数，刻意不加外键）。
type resaleReturnResponse struct {
	// ID 是退货记录主键。
	ID int64 `json:"id"`
	// PurchaseID 是退货对应的采购单主键，也是本记录的归属键。
	PurchaseID int64 `json:"purchase_id"`
	// SaleID 是卖出退货指向的销售单主键；买入退款恒为 0。
	SaleID int64 `json:"sale_id"`
	// Kind 是退货类型，取值为 sell_return 或 buy_refund。
	Kind string `json:"kind"`
	// Responsibility 是责任方，取值为 seller / buyer / carrier / platform。
	Responsibility string `json:"responsibility"`
	// Refund 是退款金额，单位为元；"0.00" 表示未填写或全额不退。
	Refund string `json:"refund"`
	// ActualLoss 是使用者填写的实际损失，单位为元；系统只原样呈现，不重算也不覆盖。
	ActualLoss string `json:"actual_loss"`
	// Note 是退货说明文本；为空串表示未填写。
	Note string `json:"note"`
	// OccurredAt 是退货实际发生时间（Unix 秒）。
	OccurredAt int64 `json:"occurred_at"`
	// CreatedAt 是记录写入时间（Unix 秒）。
	CreatedAt int64 `json:"created_at"`
}

// resaleReturnRequest 是追加一条退货对账记录的请求 DTO。
// 归属用户由会话决定、采购单由路径决定，因此本请求体不接受 user_id 与 purchase_id。
// 实际损失必须由使用者填写：图片与文本判断不出货损，服务端不按退款金额推算，也不覆盖调用方给的值。
// 本请求体刻意不提供更新或删除语义：退货是追加式事实记录，覆盖会让毛利核算读到被改写的历史。
type resaleReturnRequest struct {
	// SaleID 是卖出退货指向的销售单主键；买入退款必须为 0，卖出退货必须大于 0。
	SaleID int64 `json:"sale_id"`
	// Kind 是退货类型，只能是 sell_return 或 buy_refund。
	Kind string `json:"kind"`
	// Responsibility 是责任方，只能是 seller / buyer / carrier / platform。
	Responsibility string `json:"responsibility"`
	// Refund 是退款金额，单位为元；空串按 0 处理，负数会被拒绝。
	Refund string `json:"refund"`
	// ActualLoss 是实际损失，单位为元；空串按 0 处理，负数会被拒绝。
	ActualLoss string `json:"actual_loss"`
	// Note 是退货说明文本，长度上限由应用层校验。
	Note string `json:"note"`
	// OccurredAt 是退货实际发生时间（Unix 秒）；0 表示由服务按当前时间写入，负数会被拒绝。
	OccurredAt int64 `json:"occurred_at"`
}

// newResaleReturnResponse 把应用层退货记录转换为响应 DTO。
// 金额一律用 FormatCents：即使应用层当前拒绝负数，传输层也不假设金额非负——
// 只接受非负的格式化会让将来放宽校验时静默输出错误文本。
func newResaleReturnResponse(record resaleapp.Return) resaleReturnResponse {
	return resaleReturnResponse{
		ID: record.ID, PurchaseID: record.PurchaseID, SaleID: record.SaleID,
		Kind: record.Kind, Responsibility: record.Responsibility,
		Refund:     resaleapp.FormatCents(record.RefundCents),
		ActualLoss: resaleapp.FormatCents(record.ActualLossCents),
		Note:       record.Note,
		OccurredAt: record.OccurredAtUnix, CreatedAt: record.CreatedAtUnix,
	}
}

// newResaleReturnResponses 把应用层退货记录切片转换为响应 DTO 切片；空结果必须返回 [] 而不是 null。
func newResaleReturnResponses(records []resaleapp.Return) []resaleReturnResponse {
	// out 预分配与入参等长的切片，保证空结果仍是非 nil 的空数组。
	out := make([]resaleReturnResponse, 0, len(records))
	// record 是当前待转换的退货记录。
	for _, record := range records {
		out = append(out, newResaleReturnResponse(record))
	}
	return out
}

// toReturn 把请求 DTO 转换为应用层退货记录；金额解析失败返回面向用户的错误。
// 归属用户与采购单主键由 handler 传入；退货类型、责任方取值、金额非负、说明长度与销售单主键一致性
// 全部交给应用层校验，保证「拒绝规则只有一处」。
func (req resaleReturnRequest) toReturn(userID, purchaseID int64) (resaleapp.Return, error) {
	// refundCents、refundErr 是解析后的退款金额，单位为分。
	refundCents, refundErr := parseMoneyCents(req.Refund)
	// actualLossCents 保存 parseMoneyCents 的返回结果，actualLossErr 保存其失败原因。
	actualLossCents, actualLossErr := parseMoneyCents(req.ActualLoss)
	if refundErr != nil || actualLossErr != nil {
		return resaleapp.Return{}, errors.New("金额格式错误")
	}
	return resaleapp.Return{
		UserID: userID, PurchaseID: purchaseID, SaleID: req.SaleID,
		Kind: req.Kind, Responsibility: req.Responsibility,
		RefundCents: refundCents, ActualLossCents: actualLossCents,
		Note: req.Note, OccurredAtUnix: req.OccurredAt,
	}, nil
}
