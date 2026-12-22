package composition

import (
	"fmt"

	resaleapp "xianyu-go/internal/application/resale"
)

// buildResaleService 构造转卖采购台账与成本参数应用服务集合。
// 台账服务与底价查询服务共用同一个数据库适配器，因此一次构造即可同时满足两个消费者端口。
func buildResaleService(dependencies Dependencies) (*resaleapp.ServiceSet, error) {
	// repository 是采购台账、成本参数和底价读取共用的数据库适配器。
	repository := dependencies.ResaleDependencies.NewResaleRepository()
	if repository == nil {
		return nil, fmt.Errorf("转卖台账数据库适配器未初始化")
	}
	// ledger、ledgerErr 是采购台账应用服务及其构造错误。
	ledger, ledgerErr := resaleapp.NewService(repository, repository)
	if ledgerErr != nil {
		return nil, fmt.Errorf("构造采购台账服务失败: %w", ledgerErr)
	}
	// floors、floorsErr 是底价查询应用服务及其构造错误。
	floors, floorsErr := resaleapp.NewFloorLookupService(repository)
	if floorsErr != nil {
		return nil, fmt.Errorf("构造底价查询服务失败: %w", floorsErr)
	}
	return resaleapp.NewServiceSet(ledger, floors), nil
}
