package server

import sourcingapp "xianyu-go/internal/application/sourcing"

// resaleSourcingProviderResponse 描述单个货源平台及其接入状态。
type resaleSourcingProviderResponse struct {
	// Platform 是稳定平台枚举。
	Platform string `json:"platform"`
	// DisplayName 是中文展示名称。
	DisplayName string `json:"display_name"`
	// ManualEnabled 表示是否开放手动/半自动导入。
	ManualEnabled bool `json:"manual_enabled"`
	// APIEnabled 表示是否已接入官方只读 API。
	APIEnabled bool `json:"api_enabled"`
	// StatusNote 是平台能力说明。
	StatusNote string `json:"status_note"`
}

// resaleSourcingOfferResponse 描述对外返回的货源商品视图。
type resaleSourcingOfferResponse struct {
	// ID 是货源主键。
	ID int64 `json:"id"`
	// Platform 是货源平台枚举。
	Platform string `json:"platform"`
	// SourceItemID 是上游商品标识。
	SourceItemID string `json:"source_item_id"`
	// Title 是商品标题。
	Title string `json:"title"`
	// SourceURL 是上游商品链接。
	SourceURL string `json:"source_url"`
	// CostCents 是进货单价（分）。
	CostCents int64 `json:"cost_cents"`
	// ShippingCents 是默认运费（分）。
	ShippingCents int64 `json:"shipping_cents"`
	// MOQ 是最小起批量。
	MOQ int64 `json:"moq"`
	// SKUs 是规格列表。
	SKUs []string `json:"skus"`
	// ImageIDs 是本地图片 ID 列表。
	ImageIDs []string `json:"image_ids"`
	// ImportMode 是录入模式。
	ImportMode string `json:"import_mode"`
	// RiskFlags 是风险词标记列表。
	RiskFlags []string `json:"risk_flags"`
	// Status 是货源状态。
	Status string `json:"status"`
	// Notes 是人工备注。
	Notes string `json:"notes"`
	// CreatedAt 是创建 Unix 秒。
	CreatedAt int64 `json:"created_at"`
	// UpdatedAt 是更新 Unix 秒。
	UpdatedAt int64 `json:"updated_at"`
}

// resaleSourcingOfferCreateRequest 是手动/半自动录入货源商品的请求体。
type resaleSourcingOfferCreateRequest struct {
	// Platform 是货源平台枚举。
	Platform string `json:"platform"`
	// SourceItemID 是上游商品标识。
	SourceItemID string `json:"source_item_id"`
	// Title 是商品标题。
	Title string `json:"title"`
	// SourceURL 是上游商品链接。
	SourceURL string `json:"source_url"`
	// CostCents 是进货单价（分）。
	CostCents int64 `json:"cost_cents"`
	// ShippingCents 是默认运费（分）。
	ShippingCents int64 `json:"shipping_cents"`
	// MOQ 是最小起批量。
	MOQ int64 `json:"moq"`
	// SKUs 是规格标签列表。
	SKUs []string `json:"skus"`
	// ImageIDs 是本地图片库图片 ID 列表。
	ImageIDs []string `json:"image_ids"`
	// ImportMode 是录入模式（manual 或 semi_auto）。
	ImportMode string `json:"import_mode"`
	// Notes 是人工备注。
	Notes string `json:"notes"`
}

// resaleSourcingOfferUpdateRequest 是局部更新货源商品的请求体。
type resaleSourcingOfferUpdateRequest struct {
	// Title 是新商品标题。
	Title *string `json:"title"`
	// SourceURL 是新上游链接。
	SourceURL *string `json:"source_url"`
	// CostCents 是新进货单价（分）。
	CostCents *int64 `json:"cost_cents"`
	// ShippingCents 是新运费（分）。
	ShippingCents *int64 `json:"shipping_cents"`
	// MOQ 是新最小起批量。
	MOQ *int64 `json:"moq"`
	// SKUs 是新规格列表；为 nil 表示不修改。
	SKUs *[]string `json:"skus"`
	// ImageIDs 是新图片 ID 列表；为 nil 表示不修改。
	ImageIDs *[]string `json:"image_ids"`
	// Status 是新状态（active 或 archived）。
	Status *string `json:"status"`
	// Notes 是新备注。
	Notes *string `json:"notes"`
}

// resaleDropshipBindListingRequest 是把货源绑定到闲鱼商品直发映射的请求体。
type resaleDropshipBindListingRequest struct {
	// CookieID 是闲鱼账号标识。
	CookieID string `json:"cookie_id"`
	// ItemID 是闲鱼商品标识。
	ItemID string `json:"item_id"`
	// SKULabel 是绑定的上游规格标签。
	SKULabel string `json:"sku_label"`
	// SalePriceCents 是闲鱼售价快照（分）。
	SalePriceCents int64 `json:"sale_price_cents"`
	// CostCents 是进价快照（分），可选。
	CostCents *int64 `json:"cost_cents"`
	// ShippingCents 是运费快照（分），可选。
	ShippingCents *int64 `json:"shipping_cents"`
	// Enabled 是是否启用，可选（默认 true）。
	Enabled *bool `json:"enabled"`
}

// resaleDropshipListingResponse 是对外返回的直发商品映射视图。
type resaleDropshipListingResponse struct {
	// ID 是直发映射主键。
	ID int64 `json:"id"`
	// OfferID 是关联货源主键。
	OfferID int64 `json:"offer_id"`
	// CookieID 是闲鱼账号标识。
	CookieID string `json:"cookie_id"`
	// ItemID 是闲鱼商品标识。
	ItemID string `json:"item_id"`
	// SKULabel 是规格标签。
	SKULabel string `json:"sku_label"`
	// SalePriceCents 是闲鱼售价快照（分）。
	SalePriceCents int64 `json:"sale_price_cents"`
	// CostCents 是进价快照（分）。
	CostCents int64 `json:"cost_cents"`
	// ShippingCents 是运费快照（分）。
	ShippingCents int64 `json:"shipping_cents"`
	// Enabled 表示映射是否启用。
	Enabled bool `json:"enabled"`
	// CreatedAt 是创建 Unix 秒。
	CreatedAt int64 `json:"created_at"`
	// UpdatedAt 是更新 Unix 秒。
	UpdatedAt int64 `json:"updated_at"`
}

// resaleDropshipTaskResponse 是直发任务列表使用的脱敏响应 DTO（不含收件明文）。
type resaleDropshipTaskResponse struct {
	// ID 是任务主键。
	ID int64 `json:"id"`
	// OrderID 是闲鱼订单号。
	OrderID string `json:"order_id"`
	// OfferID 是关联货源主键。
	OfferID int64 `json:"offer_id"`
	// ListingID 是直发映射主键。
	ListingID int64 `json:"listing_id"`
	// CookieID 是闲鱼卖家账号标识。
	CookieID string `json:"cookie_id"`
	// ItemID 是闲鱼商品标识。
	ItemID string `json:"item_id"`
	// SKULabel 是规格标签。
	SKULabel string `json:"sku_label"`
	// SalePriceCents 是闲鱼售价快照（分）。
	SalePriceCents int64 `json:"sale_price_cents"`
	// CostCents 是进价快照（分）。
	CostCents int64 `json:"cost_cents"`
	// ShippingCents 是运费快照（分）。
	ShippingCents int64 `json:"shipping_cents"`
	// EstimatedProfitCents 是预估毛利（分）。
	EstimatedProfitCents int64 `json:"estimated_profit_cents"`
	// UpstreamOrderID 是上游采购单号。
	UpstreamOrderID string `json:"upstream_order_id"`
	// Status 是任务状态。
	Status string `json:"status"`
	// ReviewReason 是人工核查或取消原因。
	ReviewReason string `json:"review_reason"`
	// OrderStatus 是关联订单当前状态。
	OrderStatus string `json:"order_status"`
	// ReceiverNameMasked 是脱敏后的收件人姓名。
	ReceiverNameMasked string `json:"receiver_name_masked"`
	// ReceiverPhoneMasked 是脱敏后的收件手机号。
	ReceiverPhoneMasked string `json:"receiver_phone_masked"`
	// ReceiverRegion 是粗粒度收件城市或提示。
	ReceiverRegion string `json:"receiver_region"`
	// TrackingNo 是订单快递单号。
	TrackingNo string `json:"tracking_no"`
	// Carrier 是快递公司。
	Carrier string `json:"carrier"`
	// CreatedAt 是创建 Unix 秒。
	CreatedAt int64 `json:"created_at"`
	// UpdatedAt 是更新 Unix 秒。
	UpdatedAt int64 `json:"updated_at"`
}

// resaleDropshipTaskDetailResponse 是单条直发任务详情响应 DTO，仅在归属校验与访问审计后返回完整收件信息。
type resaleDropshipTaskDetailResponse struct {
	// ID 是任务主键。
	ID int64 `json:"id"`
	// OrderID 是闲鱼订单号。
	OrderID string `json:"order_id"`
	// OfferID 是关联货源主键。
	OfferID int64 `json:"offer_id"`
	// ListingID 是直发映射主键。
	ListingID int64 `json:"listing_id"`
	// CookieID 是闲鱼卖家账号标识。
	CookieID string `json:"cookie_id"`
	// ItemID 是闲鱼商品标识。
	ItemID string `json:"item_id"`
	// SKULabel 是规格标签。
	SKULabel string `json:"sku_label"`
	// SalePriceCents 是闲鱼售价快照（分）。
	SalePriceCents int64 `json:"sale_price_cents"`
	// CostCents 是进价快照（分）。
	CostCents int64 `json:"cost_cents"`
	// ShippingCents 是运费快照（分）。
	ShippingCents int64 `json:"shipping_cents"`
	// EstimatedProfitCents 是预估毛利（分）。
	EstimatedProfitCents int64 `json:"estimated_profit_cents"`
	// UpstreamOrderID 是上游采购单号。
	UpstreamOrderID string `json:"upstream_order_id"`
	// Status 是任务状态。
	Status string `json:"status"`
	// ReviewReason 是核查或取消原因。
	ReviewReason string `json:"review_reason"`
	// OrderStatus 是关联订单当前状态。
	OrderStatus string `json:"order_status"`
	// ReceiverName 是收件人姓名。
	ReceiverName string `json:"receiver_name"`
	// ReceiverPhone 是收件人电话。
	ReceiverPhone string `json:"receiver_phone"`
	// ReceiverAddr 是收件详细地址。
	ReceiverAddr string `json:"receiver_address"`
	// ReceiverCity 是收件城市。
	ReceiverCity string `json:"receiver_city"`
	// TrackingNo 是订单快递单号。
	TrackingNo string `json:"tracking_no"`
	// Carrier 是快递公司。
	Carrier string `json:"carrier"`
	// CreatedAt 是创建 Unix 秒。
	CreatedAt int64 `json:"created_at"`
	// UpdatedAt 是更新 Unix 秒。
	UpdatedAt int64 `json:"updated_at"`
}

// resaleDropshipSyncResponse 是本地订单同步待采购队列的结果响应。
type resaleDropshipSyncResponse struct {
	// ScannedCount 是本次扫描到的待入队订单数。
	ScannedCount int `json:"scanned_count"`
	// CreatedCount 是本次新建的直发任务数。
	CreatedCount int `json:"created_count"`
	// SkippedCount 是本次跳过的重复订单数。
	SkippedCount int `json:"skipped_count"`
}

// resaleDropshipUpstreamOrderRequest 是人工登记上游采购单号的请求体。
type resaleDropshipUpstreamOrderRequest struct {
	// UpstreamOrderID 是上游采购单号。
	UpstreamOrderID string `json:"upstream_order_id"`
	// Note 是可选备注。
	Note string `json:"note"`
}

// resaleDropshipReviewRequest 是人工切换任务核查/取消/恢复状态的请求体。
type resaleDropshipReviewRequest struct {
	// Status 是目标状态（needs_review/cancelled/pending_purchase）。
	Status string `json:"status"`
	// Reason 是操作原因说明。
	Reason string `json:"reason"`
}

// toResaleSourcingOfferResponse 将应用层货源模型转为响应 DTO。
func toResaleSourcingOfferResponse(offer sourcingapp.Offer) resaleSourcingOfferResponse {
	// skus、images、flags 保证 JSON 编码为数组而不是 null。
	skus := offer.SKUs
	if skus == nil {
		skus = make([]string, 0)
	}
	// images 是保证非 nil 的本地图片 ID 切片，空值时编码为 JSON 数组。
	images := offer.ImageIDs
	if images == nil {
		images = make([]string, 0)
	}
	// flags 是保证非 nil 的风险标记切片，空值时编码为 JSON 数组。
	flags := offer.RiskFlags
	if flags == nil {
		flags = make([]string, 0)
	}
	return resaleSourcingOfferResponse{
		ID:            offer.ID,
		Platform:      offer.Platform,
		SourceItemID:  offer.SourceItemID,
		Title:         offer.Title,
		SourceURL:     offer.SourceURL,
		CostCents:     offer.CostCents,
		ShippingCents: offer.ShippingCents,
		MOQ:           offer.MOQ,
		SKUs:          skus,
		ImageIDs:      images,
		ImportMode:    offer.ImportMode,
		RiskFlags:     flags,
		Status:        offer.Status,
		Notes:         offer.Notes,
		CreatedAt:     offer.CreatedAtUnix,
		UpdatedAt:     offer.UpdatedAtUnix,
	}
}

// toResaleDropshipListingResponse 将应用层直发映射转为响应 DTO。
func toResaleDropshipListingResponse(listing sourcingapp.DropshipListing) resaleDropshipListingResponse {
	return resaleDropshipListingResponse{
		ID:             listing.ID,
		OfferID:        listing.OfferID,
		CookieID:       listing.CookieID,
		ItemID:         listing.ItemID,
		SKULabel:       listing.SKULabel,
		SalePriceCents: listing.SalePriceCents,
		CostCents:      listing.CostCents,
		ShippingCents:  listing.ShippingCents,
		Enabled:        listing.Enabled,
		CreatedAt:      listing.CreatedAtUnix,
		UpdatedAt:      listing.UpdatedAtUnix,
	}
}

// toResaleDropshipTaskResponse 将脱敏任务视图转为列表响应 DTO。
func toResaleDropshipTaskResponse(view sourcingapp.MaskedDropshipTaskView) resaleDropshipTaskResponse {
	return resaleDropshipTaskResponse{
		ID:                   view.Task.ID,
		OrderID:              view.Task.OrderID,
		OfferID:              view.Task.OfferID,
		ListingID:            view.Task.ListingID,
		CookieID:             view.Task.CookieID,
		ItemID:               view.Task.ItemID,
		SKULabel:             view.Task.SKULabel,
		SalePriceCents:       view.Task.SalePriceCents,
		CostCents:            view.Task.CostCents,
		ShippingCents:        view.Task.ShippingCents,
		EstimatedProfitCents: view.Task.EstimatedProfitCents,
		UpstreamOrderID:      view.Task.UpstreamOrderID,
		Status:               view.Task.Status,
		ReviewReason:         view.Task.ReviewReason,
		OrderStatus:          view.OrderStatus,
		ReceiverNameMasked:   view.ReceiverNameMasked,
		ReceiverPhoneMasked:  view.ReceiverPhoneMasked,
		ReceiverRegion:       view.ReceiverRegion,
		TrackingNo:           view.TrackingNo,
		Carrier:              view.Carrier,
		CreatedAt:            view.Task.CreatedAtUnix,
		UpdatedAt:            view.Task.UpdatedAtUnix,
	}
}

// toResaleDropshipTaskDetailResponse 将任务详情视图转为响应 DTO。
func toResaleDropshipTaskDetailResponse(view sourcingapp.DropshipTaskDetailView) resaleDropshipTaskDetailResponse {
	return resaleDropshipTaskDetailResponse{
		ID:                   view.Task.ID,
		OrderID:              view.Task.OrderID,
		OfferID:              view.Task.OfferID,
		ListingID:            view.Task.ListingID,
		CookieID:             view.Task.CookieID,
		ItemID:               view.Task.ItemID,
		SKULabel:             view.Task.SKULabel,
		SalePriceCents:       view.Task.SalePriceCents,
		CostCents:            view.Task.CostCents,
		ShippingCents:        view.Task.ShippingCents,
		EstimatedProfitCents: view.Task.EstimatedProfitCents,
		UpstreamOrderID:      view.Task.UpstreamOrderID,
		Status:               view.Task.Status,
		ReviewReason:         view.Task.ReviewReason,
		OrderStatus:          view.OrderStatus,
		ReceiverName:         view.ReceiverName,
		ReceiverPhone:        view.ReceiverPhone,
		ReceiverAddr:         view.ReceiverAddr,
		ReceiverCity:         view.ReceiverCity,
		TrackingNo:           view.TrackingNo,
		Carrier:              view.Carrier,
		CreatedAt:            view.Task.CreatedAtUnix,
		UpdatedAt:            view.Task.UpdatedAtUnix,
	}
}
