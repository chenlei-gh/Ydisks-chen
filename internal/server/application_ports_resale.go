package server

import (
	"context"

	resaleapp "xianyu-go/internal/application/resale"
)

// ResalePort 定义转卖采购台账与成本参数能力；底价查询只供 engine 议价使用，不通过 HTTP 暴露。
type ResalePort interface {
	ListPurchases(context.Context, int64, string) ([]resaleapp.Purchase, error)
	GetPurchase(context.Context, int64, int64) (resaleapp.Purchase, error)
	CreatePurchase(context.Context, resaleapp.Purchase) (resaleapp.Purchase, error)
	UpdatePurchase(context.Context, resaleapp.Purchase) (resaleapp.Purchase, error)
	DeletePurchase(context.Context, int64, int64) error
	GetCostSettings(context.Context, int64) (resaleapp.CostSettings, error)
	SaveCostSettings(context.Context, resaleapp.CostSettings) (resaleapp.CostSettings, error)
}

// resaleApplication 返回转卖采购台账与成本参数用例。
func (server *Server) resaleApplication() ResalePort {
	return server.applicationServiceSet().resale
}
