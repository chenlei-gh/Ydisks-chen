package server

import (
	"context"

	resaleapp "xianyu-go/internal/application/resale"
)

// ResaleMarketPort 定义转卖行情搜索与样本统计能力。
// 搜索端点必然发起一次平台请求，因此账号归属校验由传输层在调用前完成；其余方法只读本地样本。
type ResaleMarketPort interface {
	SearchMarket(context.Context, int64, string, string) (resaleapp.MarketSearchResult, error)
	ListSamples(context.Context, int64, string, int) ([]resaleapp.MarketSample, error)
	ListCategories(context.Context, int64) ([]string, error)
	StatsByKeyword(context.Context, int64, string) (resaleapp.MarketStats, error)
	StatsByCategory(context.Context, int64, string) (resaleapp.MarketStats, error)
}

// ResaleCandidatePort 定义选品池候选的录入、查询、结论记录与删除能力。
// 候选按用户归属而不是按账号归属：选品是人工行为，不需要任何平台凭证。
type ResaleCandidatePort interface {
	AddCandidate(context.Context, int64, string) (resaleapp.Candidate, error)
	ListCandidates(context.Context, int64) ([]resaleapp.Candidate, error)
	GetCandidate(context.Context, int64, int64) (resaleapp.Candidate, error)
	DeleteCandidate(context.Context, int64, int64) error
	UpdateCandidateDecision(context.Context, int64, int64, string) error
}

// ResaleScreeningPort 定义单条候选的四层筛选能力。
// 只暴露单条筛选：批量结果会被按日均毛利重排且不含候选主键，传输层无法把结论对应回具体候选。
type ResaleScreeningPort interface {
	ScreenCandidate(context.Context, int64, int64) (resaleapp.ScreeningResult, error)
}

// ResaleInspectionPort 定义实物验货记录的录入与读取能力。
// 验货是人工行为，按用户归属而不是按账号归属：录入与读取都不需要任何平台凭证，也不发起任何平台请求。
// 该端口刻意不提供更新与删除：验货是事实记录，覆盖会让上架门禁读到被伪造的结论。
type ResaleInspectionPort interface {
	// ListInspections 返回该采购单名下的全部验货记录，按写入顺序排列。
	ListInspections(context.Context, int64, int64) ([]resaleapp.Inspection, error)
	// LatestInspection 返回该采购单最新一条验货记录；没有任何记录时返回 ErrInspectionNotFound。
	LatestInspection(context.Context, int64, int64) (resaleapp.Inspection, error)
	// AddInspection 追加一条验货记录并返回落库后的完整记录。
	AddInspection(context.Context, int64, int64, resaleapp.Inspection) (resaleapp.Inspection, error)
}

// ResaleDraftPort 定义上架草稿的生成、编辑、删除与发布能力。
// 草稿本身不触发任何平台请求；只有 PublishDraft 会经发布端口发起一次平台发布请求。
type ResaleDraftPort interface {
	// ListDrafts 返回用户名下的全部草稿，按创建时间倒序排列。
	ListDrafts(context.Context, int64) ([]resaleapp.Draft, error)
	// GetDraft 返回用户名下的单条草稿；不存在或不属于该用户时返回 ErrDraftNotFound。
	GetDraft(context.Context, int64, int64) (resaleapp.Draft, error)
	// CreateDraft 为一条已通过验货的采购单生成上架草稿；未通过验货时返回验货门禁错误。
	CreateDraft(context.Context, int64, int64, resaleapp.Draft) (resaleapp.Draft, error)
	// UpdateDraft 覆盖一条可编辑草稿的内容；已上架或不确定状态下返回 ErrDraftLocked。
	UpdateDraft(context.Context, int64, int64, resaleapp.Draft) (resaleapp.Draft, error)
	// DeleteDraft 删除一条可编辑草稿；已上架或不确定状态下返回 ErrDraftLocked。
	DeleteDraft(context.Context, int64, int64) error
	// PublishDraft 发布一条草稿并把结果回写到草稿与采购单；远端结果不确定时返回 ErrDraftPublishUncertain。
	PublishDraft(context.Context, int64, int64) (resaleapp.Draft, error)
}

// ResalePort 定义转卖工作台对外暴露的全部 HTTP 用例能力：采购台账与成本参数、行情搜索与样本统计、选品池、四层筛选、
// 验货记录与上架草稿。
// 底价查询只供 engine 议价使用，不通过 HTTP 暴露，因此不在本接口内。
// 五个子接口的方法名互不冲突，嵌入后组合根只需继续交付单一 resale 端口。
type ResalePort interface {
	ResaleMarketPort
	ResaleCandidatePort
	ResaleScreeningPort
	ResaleInspectionPort
	ResaleDraftPort

	ListPurchases(context.Context, int64, string) ([]resaleapp.Purchase, error)
	GetPurchase(context.Context, int64, int64) (resaleapp.Purchase, error)
	CreatePurchase(context.Context, resaleapp.Purchase) (resaleapp.Purchase, error)
	UpdatePurchase(context.Context, resaleapp.Purchase) (resaleapp.Purchase, error)
	DeletePurchase(context.Context, int64, int64) error
	GetCostSettings(context.Context, int64) (resaleapp.CostSettings, error)
	SaveCostSettings(context.Context, resaleapp.CostSettings) (resaleapp.CostSettings, error)
}

// resaleApplication 返回转卖工作台全部 HTTP 用例。
func (server *Server) resaleApplication() ResalePort {
	return server.applicationServiceSet().resale
}
