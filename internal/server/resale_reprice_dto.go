package server

import (
	"errors"

	resaleapp "xianyu-go/internal/application/resale"
)

// resaleRepriceRequest 是一次受控在售改价的请求 DTO。
//
// 草稿主键、上架账号与平台商品标识全部来自服务端已落库事实，调用方不得指定：
// 允许调用方指定账号或商品就等于允许「拿别人的账号给别人的商品改价」。
// 请求体只承载两样东西：改价目标价（业务输入）与使用者二次确认（人工意图）。
// 缺少确认时应用层拒绝执行，因此前端必须先让使用者确认这一件商品会被真实降价。
type resaleRepriceRequest struct {
	// Price 是改价目标价，单位为元，必须大于零且不得跌破冻结底价。
	// 只接受元单位字符串而不是分：与转卖工作台其它金额字段保持同一口径，避免前端再引入一套换算。
	Price string `json:"price"`
	// Confirm 表示使用者已在页面上确认本次降价；必须为 true 才会执行平台改价。
	Confirm bool `json:"confirm"`
}

// resaleRepriceResponse 是一次改价尝试的结果响应 DTO；金额单位为元。
//
// 该响应刻意不包含任何账号凭证、平台原始错误文本与商品标题正文：
// 平台错误文本可能含平台内部返回码与响应片段，由传输层统一改用固定文案。
type resaleRepriceResponse struct {
	// DraftID 是被改价的草稿主键。
	DraftID int64 `json:"draft_id"`
	// BeforePrice 是改价前平台实际售价，单位为元；"0.00" 表示未取得可信平台快照，不等于零元。
	BeforePrice string `json:"before_price"`
	// AppliedPrice 是改价后平台实际生效售价，单位为元；"0.00" 表示价格未生效，不等于零元。
	AppliedPrice string `json:"applied_price"`
	// FloorPrice 是当时生效的冻结底价，单位为元；底价未确认时为 "0.00"。
	FloorPrice string `json:"floor_price"`
	// Skipped 表示本次是否被本地闸门拦下；为 true 时平台零请求。
	Skipped bool `json:"skipped"`
	// Reason 是中文原因摘要，可直接展示给使用者；不含任何凭证。
	Reason string `json:"reason"`
}

// resaleRepriceEventResponse 是一条改价审计事件的响应 DTO；金额单位为元。
// 审计是追加式事实记录，因此该 DTO 没有对应的请求结构，也不提供任何更新或删除入口。
type resaleRepriceEventResponse struct {
	// ID 是审计事件主键。
	ID int64 `json:"id"`
	// PurchaseID 是关联采购单主键；前置事实未确认时为 0。
	PurchaseID int64 `json:"purchase_id"`
	// DraftID 是关联草稿主键。
	DraftID int64 `json:"draft_id"`
	// CookieID 是执行改价的账号标识；前置事实未确认时为空串。
	CookieID string `json:"cookie_id"`
	// ItemID 是平台商品标识；前置事实未确认时为空串。
	ItemID string `json:"item_id"`
	// BeforePrice 是改价前平台实际售价，单位为元；"0.00" 表示未取得可信快照。
	BeforePrice string `json:"before_price"`
	// AfterPrice 是改价目标价，单位为元；价格未生效时为 "0.00"。
	AfterPrice string `json:"after_price"`
	// FloorPrice 是当时生效的冻结底价，单位为元；底价未确认时为 "0.00"。
	FloorPrice string `json:"floor_price"`
	// Status 是本次尝试的状态：applied（已生效）、rejected（平台明确拒绝或零写请求）、
	// uncertain（结果不确定，永久禁止自动重放）或 skipped（被本地闸门拦下，零平台请求）。
	Status string `json:"status"`
	// Source 是改价来源：manual（手动）或 managed（托管）；历史空值统一输出 manual。
	Source string `json:"source"`
	// PlatformContacted 表示本次尝试是否真的向平台发出了请求；本地闸门拦下时为 false。
	PlatformContacted bool `json:"platform_contacted"`
	// Reason 是中文原因摘要；不含任何凭证与商品标题正文。
	Reason string `json:"reason"`
	// CreatedAt 是事件时间（Unix 秒）。
	CreatedAt int64 `json:"created_at"`
}

// newResaleRepriceResponse 把应用层改价结果转换为响应 DTO。
// draftID 由 handler 从路径解析后传入：应用层结果本身不带草稿主键，但调用方需要它把结果对应回具体草稿。
// 金额一律用 resaleapp.FormatCents 而不是 centsDecimal：改价结果里的价格可能来自平台快照，
// 本层不假设它们非负，统一走允许负号的格式化函数。
func newResaleRepriceResponse(draftID int64, result resaleapp.DraftRepriceResult) resaleRepriceResponse {
	return resaleRepriceResponse{
		DraftID:      draftID,
		BeforePrice:  resaleapp.FormatCents(result.BeforePriceCents),
		AppliedPrice: resaleapp.FormatCents(result.AppliedPriceCents),
		FloorPrice:   resaleapp.FormatCents(result.FloorPriceCents),
		Skipped:      result.Skipped,
		Reason:       result.Reason,
	}
}

// newResaleRepriceEventResponse 把应用层审计事件转换为响应 DTO。
// event 是应用层审计事件；返回值是可直接序列化的响应 DTO，金额单位由分换算为元。
func newResaleRepriceEventResponse(event resaleapp.RepriceEvent) resaleRepriceEventResponse {
	return resaleRepriceEventResponse{
		ID:                event.ID,
		PurchaseID:        event.PurchaseID,
		DraftID:           event.DraftID,
		CookieID:          event.CookieID,
		ItemID:            event.ItemID,
		BeforePrice:       resaleapp.FormatCents(event.BeforePriceCents),
		AfterPrice:        resaleapp.FormatCents(event.AfterPriceCents),
		FloorPrice:        resaleapp.FormatCents(event.FloorPriceCents),
		Status:            event.Status,
		Source:            resaleRepriceEventSource(event.Source),
		PlatformContacted: event.PlatformContacted,
		Reason:            event.Reason,
		CreatedAt:         event.CreatedAtUnix,
	}
}

// resaleRepriceEventSource 归一改价事件来源；空串（如测试直接构造的历史字面量）按手动改价输出。
// source 是应用层事件来源编码；返回值是 non-empty 的 manual 或 managed 编码（未知非空值原样保留由契约校验拦截）。
func resaleRepriceEventSource(source string) string {
	if source == "" {
		return resaleapp.RepriceSourceManual
	}
	return source
}

// newResaleRepriceEventResponses 把应用层审计事件切片转换为响应 DTO 切片；空结果必须返回 [] 而不是 null。
// events 是应用层审计事件切片；返回值是与入参等长的非 nil 响应 DTO 切片。
func newResaleRepriceEventResponses(events []resaleapp.RepriceEvent) []resaleRepriceEventResponse {
	// out 预分配与入参等长的切片，保证空结果仍是非 nil 的空数组。
	out := make([]resaleRepriceEventResponse, 0, len(events))
	// event 是当前待转换的审计事件。
	for _, event := range events {
		out = append(out, newResaleRepriceEventResponse(event))
	}
	return out
}

// toRepricePriceCents 把请求里的元单位金额解析为分。
// raw 是元单位金额文本；返回值是解析后的金额（单位：分）与面向使用者的解析失败原因。
// 解析失败时金额为 0 且错误非空；本函数只负责格式解析，不做正负与底价判定——
// 那些判定属于应用层闸门，传输层提前拦截会让应用层单独调用时失去同一套约束。
func toRepricePriceCents(raw string) (int64, error) {
	// cents、parseErr 保存解析后的金额与解析失败原因。
	cents, parseErr := parseMoneyCents(raw)
	if parseErr != nil {
		return 0, errors.New("金额格式错误")
	}
	return cents, nil
}
