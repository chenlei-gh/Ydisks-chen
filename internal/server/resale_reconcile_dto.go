package server

import (
	resaleapp "xianyu-go/internal/application/resale"
)

// resaleReconcileSettingsResponse 是自动成交与退款对账开关的读取与写入响应。
// 开关默认关闭；写入成功后直接回显本次提交的目标状态，避免再读一次存储。
type resaleReconcileSettingsResponse struct {
	// Enabled 表示是否开启唯一匹配自动成交与退款对账；false 为默认关闭状态。
	Enabled bool `json:"enabled"`
}

// resaleReconcileSettingsRequest 是设置对账开关的请求体。
// 只写用户设置，不回溯扫描历史订单；enabled 必须显式提供布尔值。
type resaleReconcileSettingsRequest struct {
	// Enabled 用指针区分「字段缺失」与「显式 false」：缺失返回 400，显式 false 表示关闭。
	Enabled *bool `json:"enabled"`
}

// resaleReconcileCaseStatusRequest 是人工结案或忽略对账待办的请求体。
// 只允许 resolved 或 dismissed 两个终态；pending 不能由人工写回。
type resaleReconcileCaseStatusRequest struct {
	// Status 是目标终态，取值仅限 resolved（结案）或 dismissed（忽略）。
	Status string `json:"status"`
}

// resaleReconcileCaseResponse 是单条对账待办的对外响应。
// 金额单位为元字符串；内部未结案去重键 active_key 绝不暴露给传输层。
type resaleReconcileCaseResponse struct {
	// ID 是待办主键，前端结案与忽略按钮靠它定位待办。
	ID int64 `json:"id"`
	// CaseType 是待办类别：auto_sale_review（成交入账待核对）或 return_reconcile（退款退货待核对）。
	CaseType string `json:"case_type"`
	// OrderID 是关联订单标识，用于退货预填时回写备注。
	OrderID string `json:"order_id"`
	// CookieID 是关联账号标识（非凭证），只用于展示归属账号。
	CookieID string `json:"cookie_id"`
	// ItemID 是关联商品标识，只用于展示与定位。
	ItemID string `json:"item_id"`
	// PurchaseID 是关联采购单主键；歧义时仅作线索，未知为 0。
	PurchaseID int64 `json:"purchase_id"`
	// SaleID 是关联销售单主键；未登记销售单时为 0。
	SaleID int64 `json:"sale_id"`
	// OrderStatus 是触发待办时的归一订单状态，供使用者核对订单阶段。
	OrderStatus string `json:"order_status"`
	// Amount 是成交金额，元，两位小数字符串，由分单位金额格式化而来。
	Amount string `json:"amount"`
	// Reason 是中文原因摘要，可直接展示给使用者。
	Reason string `json:"reason"`
	// Status 是待办状态：pending、resolved 或 dismissed。
	Status string `json:"status"`
	// CreatedAt 是创建时间，Unix 秒。
	CreatedAt int64 `json:"created_at"`
	// UpdatedAt 是最近更新时间，Unix 秒；结案后等于结案时间。
	UpdatedAt int64 `json:"updated_at"`
}

// resaleDraftPricingSummaryResponse 是单条草稿的当前平台生效价与改价次数汇总响应。
// 金额单位为元字符串；只包含有过 applied 或 uncertain 改价事件的草稿。
type resaleDraftPricingSummaryResponse struct {
	// DraftID 是上架草稿主键，前端按它把汇总挂到对应草稿卡片。
	DraftID int64 `json:"draft_id"`
	// OriginalPrice 是草稿原发布价，元，两位小数字符串。
	OriginalPrice string `json:"original_price"`
	// EffectivePrice 是当前平台生效参考价：最新一条确认生效价，无则回落原价；元，两位小数字符串。
	EffectivePrice string `json:"effective_price"`
	// RepriceCount 是已确认生效（applied）的改价次数。
	RepriceCount int `json:"reprice_count"`
	// UncertainCount 是结果不确定（uncertain）的改价次数。
	UncertainCount int `json:"uncertain_count"`
}

// toResaleReconcileCaseResponse 把应用层对账待办转换为对外响应 DTO。
// c 是应用层待办模型；金额从分格式化为元字符串，ActiveKey 与 UserID 刻意不进入响应，
// 前者是内部去重键，后者由会话隐含，暴露它们只会扩大攻击面与契约噪声。
func toResaleReconcileCaseResponse(c resaleapp.ReconcileCase) resaleReconcileCaseResponse {
	return resaleReconcileCaseResponse{
		ID:          c.ID,
		CaseType:    c.CaseType,
		OrderID:     c.OrderID,
		CookieID:    c.CookieID,
		ItemID:      c.ItemID,
		PurchaseID:  c.PurchaseID,
		SaleID:      c.SaleID,
		OrderStatus: c.OrderStatus,
		Amount:      resaleapp.FormatCents(c.AmountCents),
		Reason:      c.Reason,
		Status:      c.Status,
		CreatedAt:   c.CreatedAtUnix,
		UpdatedAt:   c.UpdatedAtUnix,
	}
}

// toResaleDraftPricingSummaryResponse 把应用层草稿生效价汇总转换为对外响应 DTO。
// item 是应用层汇总模型；两个金额字段都从分格式化为元字符串，计数字段原样透传。
func toResaleDraftPricingSummaryResponse(item resaleapp.DraftPricingSummary) resaleDraftPricingSummaryResponse {
	return resaleDraftPricingSummaryResponse{
		DraftID:        item.DraftID,
		OriginalPrice:  resaleapp.FormatCents(item.OriginalPriceCents),
		EffectivePrice: resaleapp.FormatCents(item.EffectivePriceCents),
		RepriceCount:   item.RepriceCount,
		UncertainCount: item.UncertainCount,
	}
}
