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

// ResalePort 定义转卖工作台对外暴露的全部 HTTP 用例能力：采购台账与成本参数、行情搜索与样本统计、选品池、四层筛选。
// 底价查询只供 engine 议价使用，不通过 HTTP 暴露，因此不在本接口内。
// 三个子接口的方法名互不冲突，嵌入后组合根只需继续交付单一 resale 端口。
type ResalePort interface {
	ResaleMarketPort
	ResaleCandidatePort
	ResaleScreeningPort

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
