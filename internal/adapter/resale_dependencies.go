package adapter

import (
	"errors"

	"xianyu-go/internal/db"
)

// ResaleDependencies 封装转卖采购台账与成本参数用例所需的窄适配器构造能力。
// 它只在 adapter 内部持有 Store，避免转卖装配依赖通用设施容器。
type ResaleDependencies struct {
	// store 是转卖适配器共享的数据库入口，不向 Server 或应用层暴露。
	store *db.Store
}

// NewResaleDependencies 构造转卖专用依赖，并在缺少数据库入口时立即返回错误。
func NewResaleDependencies(store *db.Store) (*ResaleDependencies, error) {
	if store == nil {
		return nil, errors.New("转卖依赖 Store 不能为空")
	}
	return &ResaleDependencies{store: store}, nil
}

// NewResaleRepository 创建采购台账与成本参数仓储适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleRepository() *ResaleRepository {
	if d == nil {
		return nil
	}
	return NewResaleRepository(d.store)
}
