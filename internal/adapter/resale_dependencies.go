package adapter

import (
	"errors"

	"xianyu-go/internal/db"
)

// ResaleDependencies 封装转卖工作台各用例所需的窄适配器构造能力。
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

// NewResaleMarketRepository 创建行情样本仓储适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleMarketRepository() *ResaleMarketRepository {
	if d == nil {
		return nil
	}
	return NewResaleMarketRepository(d.store)
}

// NewResaleCandidateRepository 创建选品池仓储适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleCandidateRepository() *ResaleCandidateRepository {
	if d == nil {
		return nil
	}
	return NewResaleCandidateRepository(d.store)
}

// NewResaleMarketSearcher 创建行情搜索平台适配器；nil 接收者返回 nil 以便组合根统一判空。
// clientProvider 由组合根传入平台客户端工厂：适配器内部不得自行构造平台客户端，也不得注入自带 HTTP 客户端，
// 否则会绕开账号级节流器。
func (d *ResaleDependencies) NewResaleMarketSearcher(clientProvider func() MTOPClient) *ResaleMarketSearcher {
	if d == nil {
		return nil
	}
	return NewResaleMarketSearcher(d.store, clientProvider)
}

// NewResaleAIConfigReader 创建选品解析的 AI 配置读取适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleAIConfigReader() *ResaleAIConfigReader {
	if d == nil {
		return nil
	}
	return NewResaleAIConfigReader(NewSettingsRepository(d.store))
}
