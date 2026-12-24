package server

import (
	resaleapp "xianyu-go/internal/application/resale"
)

// resaleInspectionResponse 是一条实物验货记录的响应 DTO。
// 本 DTO 不含任何金额字段：验货只记录事实，不涉及任何定价。
// image_ids 只保存图片库主键，不含图片字节也不含外链 URL；响应中永远是非 null 的数组。
type resaleInspectionResponse struct {
	// ID 是验货记录主键。
	ID int64 `json:"id"`
	// PurchaseID 是被验货的采购单主键。
	PurchaseID int64 `json:"purchase_id"`
	// Result 是验货结论，取值为 pass 或 fail；只有 pass 允许生成与发布上架草稿。
	Result string `json:"result"`
	// Unboxed 表示到货时是否已拆封；false 表示原封未拆。
	Unboxed bool `json:"unboxed"`
	// Accessories 是实际到货的配件清单文本，用于与采购台账记录比对。
	Accessories string `json:"accessories"`
	// SerialNo 是实物序列号文本，供后续售后与退货核对。
	SerialNo string `json:"serial_no"`
	// FlawNote 是瑕疵说明文本；未发现瑕疵时为空串。
	FlawNote string `json:"flaw_note"`
	// ImageIDs 是验货实拍图的图片库主键集合；没有附图时为空数组。
	ImageIDs []int64 `json:"image_ids"`
	// InspectedAt 是实际验货时间（Unix 秒）。
	InspectedAt int64 `json:"inspected_at"`
	// CreatedAt 是记录写入时间（Unix 秒）。
	CreatedAt int64 `json:"created_at"`
}

// resaleInspectionRequest 是追加一条验货记录的请求 DTO。
// 归属用户与采购单主键由会话与路径决定，因此本请求体不接受 user_id 与 purchase_id。
// 验货是追加式记录：本请求体不存在更新语义，重复验货只会新增一行。
type resaleInspectionRequest struct {
	// Result 是验货结论，取值为 pass 或 fail；其它取值一律被拒绝，不做「未知即通过」的兜底。
	Result string `json:"result"`
	// Unboxed 表示到货时是否已拆封。
	Unboxed bool `json:"unboxed"`
	// Accessories 是实际到货的配件清单文本。
	Accessories string `json:"accessories"`
	// SerialNo 是实物序列号文本。
	SerialNo string `json:"serial_no"`
	// FlawNote 是瑕疵说明文本。
	FlawNote string `json:"flaw_note"`
	// ImageIDs 是验货实拍图的图片库主键集合；只接受图片库主键，不接受外链 URL。
	ImageIDs []int64 `json:"image_ids"`
	// InspectedAt 是实际验货时间（Unix 秒）；0 表示由服务按当前时间写入。
	InspectedAt int64 `json:"inspected_at"`
}

// newResaleInspectionResponse 把应用层验货记录转换为响应 DTO。
// ImageIDs 在应用层已保证非 nil（normalizeImageIDs 返回空切片），这里仍做归一化，
// 避免未来应用层改动把 null 泄漏到 OpenAPI 的 array 契约之外。
func newResaleInspectionResponse(inspection resaleapp.Inspection) resaleInspectionResponse {
	// imageIDs 保存非 nil 的图片主键集合；nil 输入归一化为空数组。
	imageIDs := inspection.ImageIDs
	if imageIDs == nil {
		imageIDs = []int64{}
	}
	return resaleInspectionResponse{
		ID: inspection.ID, PurchaseID: inspection.PurchaseID, Result: inspection.Result,
		Unboxed: inspection.Unboxed, Accessories: inspection.Accessories,
		SerialNo: inspection.SerialNo, FlawNote: inspection.FlawNote, ImageIDs: imageIDs,
		InspectedAt: inspection.InspectedAtUnix, CreatedAt: inspection.CreatedAtUnix,
	}
}

// newResaleInspectionResponses 把应用层验货记录切片转换为响应 DTO 切片；空结果必须返回 [] 而不是 null。
func newResaleInspectionResponses(inspections []resaleapp.Inspection) []resaleInspectionResponse {
	// out 预分配与入参等长的切片，保证空结果仍是非 nil 的空数组。
	out := make([]resaleInspectionResponse, 0, len(inspections))
	// inspection 是当前待转换的验货记录。
	for _, inspection := range inspections {
		out = append(out, newResaleInspectionResponse(inspection))
	}
	return out
}

// toInspection 把请求 DTO 转换为应用层验货记录。
// 归属用户与采购单主键由 handler 传入；本转换不做任何校验，结论取值、文本长度与图片主键合法性全部交给应用层，
// 保证「拒绝规则只有一处」：传输层提前拦截会让应用层单独调用时失去同一套约束。
func (req resaleInspectionRequest) toInspection(userID, purchaseID int64) resaleapp.Inspection {
	return resaleapp.Inspection{
		UserID: userID, PurchaseID: purchaseID, Result: req.Result, Unboxed: req.Unboxed,
		Accessories: req.Accessories, SerialNo: req.SerialNo, FlawNote: req.FlawNote,
		ImageIDs: req.ImageIDs, InspectedAtUnix: req.InspectedAt,
	}
}
