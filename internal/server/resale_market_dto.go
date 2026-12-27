package server

import (
	resaleapp "xianyu-go/internal/application/resale"
)

// resaleMarketSampleResponse 是单条行情样本的响应 DTO。
// 金额一律为元单位的两位小数字符串，前端不做浮点换算；卖家公开标识与详情链接只供人工核对。
type resaleMarketSampleResponse struct {
	// ID 是样本主键；响应里的样本必然已落库，因此恒为正数。
	// 「录入候选池」必须按主键定位使用者点选的那一条：按关键词整批拉取既不能保证顺序对齐，
	// 也不能保证 item_id 唯一，无法可靠定位。
	ID int64 `json:"id"`
	// Keyword 是触发本次搜索的关键词；同一用户同一关键词只保留最近一次搜索结果。
	Keyword string `json:"keyword"`
	// Category 是类目文本；平台给不出类目时为空串。
	Category string `json:"category"`
	// ItemID 是平台商品标识，平台未返回时为空串。
	ItemID string `json:"item_id"`
	// Title 是商品标题；平台裁剪时允许为空。
	Title string `json:"title"`
	// Price 是在售价，单位为元；"0.00" 表示平台未给出价格，统计时已排除。
	Price string `json:"price"`
	// Shipping 是运费，单位为元；"0.00" 表示包邮或运费未知。
	Shipping string `json:"shipping"`
	// FreeShipping 表示是否包邮。
	FreeShipping bool `json:"free_shipping"`
	// WantCount 是「想要」人数，反映在售商品热度。
	WantCount int `json:"want_count"`
	// SoldCount 是已售数量，反映该关键词下的成交活跃度。
	SoldCount int `json:"sold_count"`
	// ConditionText 是平台成色文本，例如「全新」「几乎全新」。
	ConditionText string `json:"condition_text"`
	// SellerID 是卖家公开标识，仅用于人工核对，不含任何卖家隐私或凭证。
	SellerID string `json:"seller_id"`
	// DetailURL 是商品详情页地址，仅作为人工核对依据，不参与任何自动化流程。
	DetailURL string `json:"detail_url"`
	// ImageURL 是商品主图地址。
	ImageURL string `json:"image_url"`
	// SampledAt 是采样时间（Unix 秒），由应用层统一写成本次搜索的发起时刻。
	SampledAt int64 `json:"sampled_at"`
	// CreatedAt 是样本入库时间（Unix 秒）。
	CreatedAt int64 `json:"created_at"`
}

// resaleMarketStatsResponse 是行情统计的响应 DTO。
// 样本数为 0 表示「暂无行情」，此时预期售价不得被当作已校准。
type resaleMarketStatsResponse struct {
	// SampleCount 是参与统计的样本数；0 表示无行情数据。
	SampleCount int `json:"sample_count"`
	// MedianPrice 是在售价中位数，单位为元；预期售价以它为基准。
	MedianPrice string `json:"median_price"`
	// P25Price 是 25 分位价，单位为元；仅供展示与分布判断。
	P25Price string `json:"p25_price"`
	// P75Price 是 75 分位价，单位为元；仅供展示与分布判断。
	P75Price string `json:"p75_price"`
	// MinPrice 是最低在售价，单位为元；仅供展示。
	MinPrice string `json:"min_price"`
	// MaxPrice 是最高在售价，单位为元；仅供展示。
	MaxPrice string `json:"max_price"`
	// FreeShippingRateBps 是包邮样本占比，单位为万分比（10000 表示 100%）。
	FreeShippingRateBps int `json:"free_shipping_rate_bps"`
}

// resaleMarketSearchResultResponse 是一次手动行情搜索的完整结果响应 DTO。
// 搜索固定只取平台第 1 页，has_more 仅用于提示「平台还有更多结果」，服务端永不自动翻页。
type resaleMarketSearchResultResponse struct {
	// Keyword 是规范化后的搜索关键词。
	Keyword string `json:"keyword"`
	// Samples 是本次搜索落库的在售商品；无结果时为空数组。
	Samples []resaleMarketSampleResponse `json:"samples"`
	// Stats 是落库后重新聚合的行情统计，保证展示的统计与库里样本一致。
	Stats resaleMarketStatsResponse `json:"stats"`
	// TotalCount 是平台给出的命中总数，仅用于展示；平台不给时为 0。
	TotalCount int `json:"total_count"`
	// TotalCountProvided 表示平台是否真的给出了命中总数。
	// 为 false 时 total_count 的 0 只代表「平台未提供」，展示层不得把它渲染成「命中 0 条」。
	TotalCountProvided bool `json:"total_count_provided"`
	// HasMore 表示平台是否还有后续页，仅用于展示；调用方不得据此自动翻页。
	HasMore bool `json:"has_more"`
}

// resaleMarketSearchRequest 是发起一次手动行情搜索的请求 DTO。
// 账号归属由传输层按当前登录用户校验，因此这里只接收账号标识与关键词。
type resaleMarketSearchRequest struct {
	// AccountID 是执行搜索的闲鱼账号标识；必须属于当前登录用户。
	AccountID string `json:"account_id"`
	// Keyword 是搜索关键词，去除首尾空白后不能为空。
	Keyword string `json:"keyword"`
}

// newResaleMarketSampleResponse 把应用层行情样本转换为响应 DTO。
// 金额统一用 resaleapp.FormatCents 而非 centsDecimal：样本金额可能为负（平台给出负价），后者对负数会输出错误文本。
func newResaleMarketSampleResponse(sample resaleapp.MarketSample) resaleMarketSampleResponse {
	return resaleMarketSampleResponse{
		ID: sample.ID, Keyword: sample.Keyword, Category: sample.Category, ItemID: sample.ItemID, Title: sample.Title,
		Price: resaleapp.FormatCents(sample.PriceCents), Shipping: resaleapp.FormatCents(sample.ShippingCents),
		FreeShipping: sample.FreeShipping, WantCount: sample.WantCount, SoldCount: sample.SoldCount,
		ConditionText: sample.ConditionText, SellerID: sample.SellerID, DetailURL: sample.DetailURL, ImageURL: sample.ImageURL,
		SampledAt: sample.SampledAtUnix, CreatedAt: sample.CreatedAtUnix,
	}
}

// newResaleMarketSampleResponses 把应用层行情样本切片转换为响应 DTO 切片；空结果必须返回 [] 而不是 null，
// 否则前端与 OpenAPI 的 array 类型校验都会因 null 失败。
func newResaleMarketSampleResponses(samples []resaleapp.MarketSample) []resaleMarketSampleResponse {
	// out 预分配与入参等长的切片，保证空结果仍是非 nil 的空数组。
	out := make([]resaleMarketSampleResponse, 0, len(samples))
	// sample 是当前待转换的行情样本。
	for _, sample := range samples {
		out = append(out, newResaleMarketSampleResponse(sample))
	}
	return out
}

// newResaleMarketStatsResponse 把应用层行情统计转换为响应 DTO；统计金额一律走 FormatCents 以正确处理负值。
func newResaleMarketStatsResponse(stats resaleapp.MarketStats) resaleMarketStatsResponse {
	return resaleMarketStatsResponse{
		SampleCount: stats.SampleCount,
		MedianPrice: resaleapp.FormatCents(stats.MedianPriceCents), P25Price: resaleapp.FormatCents(stats.P25PriceCents),
		P75Price: resaleapp.FormatCents(stats.P75PriceCents), MinPrice: resaleapp.FormatCents(stats.MinPriceCents),
		MaxPrice: resaleapp.FormatCents(stats.MaxPriceCents), FreeShippingRateBps: stats.FreeShippingRateBps,
	}
}

// newResaleMarketSearchResultResponse 把应用层搜索结果转换为响应 DTO。
// samples 为 nil 时归一化为空数组，保证响应 JSON 形状稳定。
func newResaleMarketSearchResultResponse(result resaleapp.MarketSearchResult) resaleMarketSearchResultResponse {
	return resaleMarketSearchResultResponse{
		Keyword: result.Keyword, Samples: newResaleMarketSampleResponses(result.Samples),
		Stats: newResaleMarketStatsResponse(result.Stats), TotalCount: result.TotalCount,
		TotalCountProvided: result.TotalCountProvided, HasMore: result.HasMore,
	}
}
