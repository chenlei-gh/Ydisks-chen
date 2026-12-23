package composition

import (
	"fmt"

	"xianyu-go/internal/adapter"
	resaleapp "xianyu-go/internal/application/resale"
)

// buildResaleService 构造转卖工作台全部应用服务集合：采购台账、成本底价、行情搜索与样本、选品池、四层筛选。
//
// 台账、底价、行情样本与选品池共用同一个数据库适配器，因此一次构造即可同时满足多个消费者端口。
// 行情搜索需要平台客户端：clientProvider 由组合根注入，适配器内部不得自行构造平台客户端，
// 否则会绕开账号级节流器。
//
// AI 解析器构造失败不会阻断启动：解析能力是选品录入的增强项，缺失时选品池仍然可用，
// 录入的候选保持原文并在提示里标注「未配置 AI，需人工填写字段」。因此这里把构造失败降级为 nil parser，
// 而不是让整个服务组合失败。
func buildResaleService(dependencies Dependencies) (*resaleapp.ServiceSet, error) {
	// repository 是采购台账、成本参数和底价读取共用的数据库适配器。
	repository := dependencies.ResaleDependencies.NewResaleRepository()
	if repository == nil {
		return nil, fmt.Errorf("转卖台账数据库适配器未初始化")
	}
	// marketRepository 是行情样本数据库适配器；缺失时行情与筛选都不可用，必须报错而不是半装配。
	marketRepository := dependencies.ResaleDependencies.NewResaleMarketRepository()
	if marketRepository == nil {
		return nil, fmt.Errorf("转卖行情样本数据库适配器未初始化")
	}
	// candidateRepository 是选品池数据库适配器。
	candidateRepository := dependencies.ResaleDependencies.NewResaleCandidateRepository()
	if candidateRepository == nil {
		return nil, fmt.Errorf("转卖选品池数据库适配器未初始化")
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
	// searcher 是行情搜索平台适配器；它只接收账号标识，凭证不出适配器。
	searcher := dependencies.ResaleDependencies.NewResaleMarketSearcher(dependencies.MTopClient)
	if searcher == nil {
		return nil, fmt.Errorf("转卖行情搜索适配器未初始化")
	}
	// market、marketErr 是行情搜索与样本应用服务及其构造错误。
	market, marketErr := resaleapp.NewMarketService(searcher, marketRepository)
	if marketErr != nil {
		return nil, fmt.Errorf("构造行情服务失败: %w", marketErr)
	}
	// parser 是选品解析适配器；nil 表示未配置 AI 的降级形态（见函数说明）。
	parser := buildResaleCandidateParser(dependencies)
	// candidates、candidatesErr 是选品池应用服务及其构造错误。
	candidates, candidatesErr := resaleapp.NewCandidateService(candidateRepository, parser)
	if candidatesErr != nil {
		return nil, fmt.Errorf("构造选品池服务失败: %w", candidatesErr)
	}
	// screening、screeningErr 是四层筛选应用服务及其构造错误；成本参数与行情样本与上面共用同一仓储。
	screening, screeningErr := resaleapp.NewScreeningService(candidateRepository, repository, marketRepository)
	if screeningErr != nil {
		return nil, fmt.Errorf("构造筛选服务失败: %w", screeningErr)
	}
	return resaleapp.NewServiceSet(ledger, floors, market, candidates, screening), nil
}

// buildResaleCandidateParser 构造选品解析适配器，任何失败都降级为 nil。
//
// 降级范围包括：AI 配置读取适配器缺失、解析器构造失败。两种情况都只是让候选失去自动结构化能力，
// 原文仍然入库，人工可以补齐字段；因此不向上返回错误。
// 成功时返回的解析器满足应用层 CandidateParser 端口，未配置 AI 时调用会在读取配置后给出面向用户的提示。
func buildResaleCandidateParser(dependencies Dependencies) resaleapp.CandidateParser {
	// configReader 是 AI 配置读取适配器；nil 接收者返回 nil。
	configReader := dependencies.ResaleDependencies.NewResaleAIConfigReader()
	if configReader == nil {
		return nil
	}
	// parser、parserErr 是解析适配器及其构造错误；configReader 为 nil 时构造必然失败。
	parser, parserErr := adapter.NewResaleAIParser(configReader)
	if parserErr != nil {
		return nil
	}
	return parser
}
