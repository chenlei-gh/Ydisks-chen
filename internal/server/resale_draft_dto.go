package server

import (
	"errors"

	resaleapp "xianyu-go/internal/application/resale"
)

// resaleDraftLocationResponse 是草稿发货地的响应 DTO，字段名与平台发布接口的八字段一一对应。
// 本 DTO 与应用层 DraftLocation 是两个独立类型：传输层形状变更不得连带改动应用层与发布入参。
type resaleDraftLocationResponse struct {
	// Area 是发货地的区县名称。
	Area string `json:"area"`
	// City 是发货地的城市名称。
	City string `json:"city"`
	// DivisionID 是平台行政区划标识。
	DivisionID string `json:"division_id"`
	// Longitude 是发货地经度。
	Longitude float64 `json:"longitude"`
	// Latitude 是发货地纬度。
	Latitude float64 `json:"latitude"`
	// POIID 是地图服务返回的兴趣点标识，可为空串。
	POIID string `json:"poi_id"`
	// POIName 是地图服务返回的兴趣点名称，可为空串。
	POIName string `json:"poi_name"`
	// Province 是发货地的省份名称。
	Province string `json:"province"`
}

// resaleDraftResponse 是一条上架草稿的响应 DTO；金额一律为元单位的两位小数字符串。
// image_ids 只保存图片库主键，不含图片字节也不含外链 URL；location 在使用者尚未选择发货地时为 null。
type resaleDraftResponse struct {
	// ID 是草稿主键。
	ID int64 `json:"id"`
	// PurchaseID 是草稿对应的采购单主键。
	PurchaseID int64 `json:"purchase_id"`
	// ListedCookieID 是执行上架的账号标识。
	ListedCookieID string `json:"listed_cookie_id"`
	// Title 是商品标题。
	Title string `json:"title"`
	// Description 是商品描述。
	Description string `json:"description"`
	// Price 是售价，单位为元。
	Price string `json:"price"`
	// OriginalPrice 是原价，单位为元；"0.00" 表示不展示原价。
	OriginalPrice string `json:"original_price"`
	// Quantity 是库存数量；转卖是单件生意，固定为 1。
	Quantity int `json:"quantity"`
	// PostageMode 是邮费模式，取值为 free 或 fixed。
	PostageMode string `json:"postage_mode"`
	// Postage 是邮费金额，单位为元；包邮时为 "0.00"。
	Postage string `json:"postage"`
	// Location 是实物发布必需的发货地；尚未选择时为 null，发布会被拒绝。
	Location *resaleDraftLocationResponse `json:"location"`
	// CatID 是闲鱼类目主键。
	CatID string `json:"cat_id"`
	// CatName 是闲鱼类目名称。
	CatName string `json:"cat_name"`
	// ChannelCatID 是闲鱼频道类目主键。
	ChannelCatID string `json:"channel_cat_id"`
	// TBCatID 是可选的淘宝类目主键；未填写时为空串。
	TBCatID string `json:"tb_cat_id"`
	// ImageIDs 是实拍图的图片库主键集合；没有附图时为空数组。
	ImageIDs []int64 `json:"image_ids"`
	// Status 是草稿状态：draft（可编辑）、published（已上架，锁定）、delisted（已下架，锁定）
	// 或 uncertain（远端结果不确定，永久禁止自动重放）。
	Status string `json:"status"`
	// PublishedItemID 是发布成功后平台返回的商品标识；未发布时为空串。
	PublishedItemID string `json:"published_item_id"`
	// PublishedItemURL 是发布成功后平台返回的商品详情地址；未发布时为空串。
	PublishedItemURL string `json:"published_item_url"`
	// WriteDegradedReason 是写稿降级原因；空串表示未降级（AI 正常写稿）。
	// 非空时表示标题与描述来自确定性模板，使用者必须人工审核后才发布。
	// 该字段是服务端事实，调用方不能通过请求指定。
	WriteDegradedReason string `json:"write_degraded_reason"`
	// CreatedAt 是记录创建时间（Unix 秒）。
	CreatedAt int64 `json:"created_at"`
	// UpdatedAt 是最近更新时间（Unix 秒）。
	UpdatedAt int64 `json:"updated_at"`
	// DelistedAt 是平台确认下架完成的时间（Unix 秒）；0 表示从未下架，不等于 1970 年。
	DelistedAt int64 `json:"delisted_at"`
}

// resaleDraftDelistRequest 是下架一条已上架草稿的请求 DTO。
// 草稿主键、上架账号与平台商品标识全部来自服务端已落库事实，调用方不得指定；
// 请求体只承载「使用者已二次确认」这一项人工意图，缺少它时应用层拒绝执行。
type resaleDraftDelistRequest struct {
	// Confirm 表示使用者已在页面上确认下架；必须为 true 才会执行平台下架。
	Confirm bool `json:"confirm"`
}

// resaleDraftLocationRequest 是草稿发货地的请求 DTO。
// 城市文本无法构造合法发货地，因此这八字段必须由使用者在前端定位选择后写入，服务端不做自动定位。
type resaleDraftLocationRequest struct {
	// Area 是发货地的区县名称。
	Area string `json:"area"`
	// City 是发货地的城市名称。
	City string `json:"city"`
	// DivisionID 是平台行政区划标识；发布实物时必须非空。
	DivisionID string `json:"division_id"`
	// Longitude 是发货地经度，合法范围为 [-180, 180]。
	Longitude float64 `json:"longitude"`
	// Latitude 是发货地纬度，合法范围为 [-90, 90]。
	Latitude float64 `json:"latitude"`
	// POIID 是地图服务返回的兴趣点标识，可为空串。
	POIID string `json:"poi_id"`
	// POIName 是地图服务返回的兴趣点名称，可为空串。
	POIName string `json:"poi_name"`
	// Province 是发货地的省份名称；发布实物时必须非空。
	Province string `json:"province"`
}

// resaleDraftRequest 是生成或覆盖上架草稿的请求 DTO。
// 归属用户由会话决定、采购单由路径决定，因此本请求体不接受 user_id、purchase_id 与主键；
// 状态与发布结果都是服务端事实，调用方不得指定。
// 生成时标题与描述可以留空，由 AI 写稿端口或确定性模板填充；编辑时必须由调用方显式提供。
type resaleDraftRequest struct {
	// ListedCookieID 是执行上架的账号标识，必填。
	ListedCookieID string `json:"listed_cookie_id"`
	// Title 是商品标题；生成时可留空由写稿端口填充，编辑时必填。
	Title string `json:"title"`
	// Description 是商品描述；生成时可留空由写稿端口填充。
	Description string `json:"description"`
	// Price 是售价，单位为元，必须大于零。
	Price string `json:"price"`
	// OriginalPrice 是原价，单位为元；空串表示不展示原价。
	OriginalPrice string `json:"original_price"`
	// Quantity 是库存数量；转卖是单件生意，只能是 1。
	Quantity int `json:"quantity"`
	// PostageMode 是邮费模式，取值为 free 或 fixed；空串表示包邮。
	PostageMode string `json:"postage_mode"`
	// Postage 是邮费金额，单位为元；包邮时必须为零。
	Postage string `json:"postage"`
	// Location 是实物发布必需的发货地；省略表示尚未选择，发布会被拒绝。
	Location *resaleDraftLocationRequest `json:"location"`
	// CatID 是闲鱼类目主键，必填。
	CatID string `json:"cat_id"`
	// CatName 是闲鱼类目名称，必填。
	CatName string `json:"cat_name"`
	// ChannelCatID 是闲鱼频道类目主键，必填。
	ChannelCatID string `json:"channel_cat_id"`
	// TBCatID 是可选的淘宝类目主键。
	TBCatID string `json:"tb_cat_id"`
	// ImageIDs 是实拍图的图片库主键集合；只接受图片库主键，不接受外链 URL。
	ImageIDs []int64 `json:"image_ids"`
}

// newResaleDraftLocationResponse 把应用层发货地转换为响应 DTO；应用层发货地为 nil 时返回 nil，
// 让响应输出 null 而不是伪造一个全空的发货地（后者会让前端误以为发货地已选）。
func newResaleDraftLocationResponse(location *resaleapp.DraftLocation) *resaleDraftLocationResponse {
	if location == nil {
		return nil
	}
	return &resaleDraftLocationResponse{
		Area: location.Area, City: location.City, DivisionID: location.DivisionID,
		Longitude: location.Longitude, Latitude: location.Latitude,
		POIID: location.POIID, POIName: location.POIName, Province: location.Province,
	}
}

// newResaleDraftResponse 把应用层草稿转换为响应 DTO。
// 草稿金额全部非负，因此用 centsDecimal；ImageIDs 做 nil 归一化，避免 null 泄漏到 array 契约之外。
func newResaleDraftResponse(draft resaleapp.Draft) resaleDraftResponse {
	// imageIDs 保存非 nil 的实拍图主键集合；nil 输入归一化为空数组。
	imageIDs := draft.ImageIDs
	if imageIDs == nil {
		imageIDs = []int64{}
	}
	return resaleDraftResponse{
		ID: draft.ID, PurchaseID: draft.PurchaseID, ListedCookieID: draft.ListedCookieID,
		Title: draft.Title, Description: draft.Description,
		Price: centsDecimal(draft.PriceCents), OriginalPrice: centsDecimal(draft.OriginalPriceCents),
		Quantity: draft.Quantity, PostageMode: draft.PostageMode, Postage: centsDecimal(draft.PostageCents),
		Location: newResaleDraftLocationResponse(draft.Location),
		CatID:    draft.CatID, CatName: draft.CatName, ChannelCatID: draft.ChannelCatID, TBCatID: draft.TBCatID,
		ImageIDs: imageIDs, Status: draft.Status,
		PublishedItemID: draft.PublishedItemID, PublishedItemURL: draft.PublishedItemURL,
		WriteDegradedReason: draft.WriteDegradedReason,
		CreatedAt:           draft.CreatedAtUnix, UpdatedAt: draft.UpdatedAtUnix,
		DelistedAt: draft.DelistedAtUnix,
	}
}

// newResaleDraftResponses 把应用层草稿切片转换为响应 DTO 切片；空结果必须返回 [] 而不是 null。
func newResaleDraftResponses(drafts []resaleapp.Draft) []resaleDraftResponse {
	// out 预分配与入参等长的切片，保证空结果仍是非 nil 的空数组。
	out := make([]resaleDraftResponse, 0, len(drafts))
	// draft 是当前待转换的草稿。
	for _, draft := range drafts {
		out = append(out, newResaleDraftResponse(draft))
	}
	return out
}

// toDraft 把请求 DTO 转换为应用层草稿；金额解析失败返回面向用户的错误。
// 归属用户与采购单主键由 handler 传入；字段合法性（标题长度、类目齐全、邮费模式、发货地）全部交给应用层校验，
// 保证拒绝规则只有一处：传输层提前拦截会让应用层单独调用时失去同一套约束。
func (req resaleDraftRequest) toDraft(userID, purchaseID int64) (resaleapp.Draft, error) {
	// priceCents、originalPriceCents、postageCents 是解析后的金额，单位为分。
	priceCents, priceErr := parseMoneyCents(req.Price)
	// originalPriceCents 保存 parseMoneyCents 的返回结果，originalPriceErr 保存其失败原因。
	originalPriceCents, originalPriceErr := parseMoneyCents(req.OriginalPrice)
	// postageCents 保存 parseMoneyCents 的返回结果，postageErr 保存其失败原因。
	postageCents, postageErr := parseMoneyCents(req.Postage)
	if priceErr != nil || originalPriceErr != nil || postageErr != nil {
		return resaleapp.Draft{}, errors.New("金额格式错误")
	}
	return resaleapp.Draft{
		UserID: userID, PurchaseID: purchaseID, ListedCookieID: req.ListedCookieID,
		Title: req.Title, Description: req.Description,
		PriceCents: priceCents, OriginalPriceCents: originalPriceCents,
		Quantity: req.Quantity, PostageMode: req.PostageMode, PostageCents: postageCents,
		Location: req.Location.toDraftLocation(),
		CatID:    req.CatID, CatName: req.CatName, ChannelCatID: req.ChannelCatID, TBCatID: req.TBCatID,
		ImageIDs: req.ImageIDs,
	}, nil
}

// toDraftLocation 把请求发货地转换为应用层发货地；请求未携带发货地时返回 nil，
// 表示「尚未选择」而不是「全空发货地」，两者在应用层校验与发布门禁中的语义不同。
func (req *resaleDraftLocationRequest) toDraftLocation() *resaleapp.DraftLocation {
	if req == nil {
		return nil
	}
	return &resaleapp.DraftLocation{
		Area: req.Area, City: req.City, DivisionID: req.DivisionID,
		Longitude: req.Longitude, Latitude: req.Latitude,
		POIID: req.POIID, POIName: req.POIName, Province: req.Province,
	}
}
