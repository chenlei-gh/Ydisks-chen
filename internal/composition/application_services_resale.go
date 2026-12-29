package composition

import (
	"fmt"
	"time"

	"xianyu-go/internal/adapter"
	itemapp "xianyu-go/internal/application/items"
	libraryapp "xianyu-go/internal/application/library"
	resaleapp "xianyu-go/internal/application/resale"
)

// buildResaleService 构造转卖工作台全部应用服务集合：采购台账、成本底价、行情搜索与样本、选品池、四层筛选、
// 验货记录与上架门禁、上架草稿与发布编排、销售单登记、退货对账、毛利看板与压货提醒、样本到采购单的闭环。
//
// 台账、底价、行情样本、选品池、验货记录、草稿、销售单、退货与写入事务共用同一组数据库适配器，
// 因此一次构造即可同时满足多个消费者端口：采购台账适配器同时满足采购单读取与成本参数读取，
// 销售单适配器同时满足销售单读取与已售耗时明细读取。
// 行情搜索需要平台客户端：clientProvider 由组合根注入，适配器内部不得自行构造平台客户端，
// 否则会绕开账号级节流器。
//
// 装配顺序有单向依赖：毛利服务是筛选服务的类目流动性来源，因此必须先构造毛利服务再构造筛选服务，
// 依赖方向单向无环，两者之间不需要延迟注入或运行时 setter。
//
// 销售单、退货与写入事务是本批次新增的必需能力，没有降级形态：三者任一缺失都会让成交登记、退货对账与
// 毛利核算失去唯一数据来源，因此必须拒绝装配而不是半装配——半装配会让毛利看板把「读不到数据」
// 呈现成「零损失」，比直接启动失败危险得多。
//
// libraryService 与 singlePublish 供草稿发布适配器使用：发布必须复用既有单品发布能力（走操作账本），
// 图片字节必须来自图片库（带归属校验）。两者都允许为 nil，此时发布能力降级为缺失，
// 草稿生成与编辑照常可用，只有发布调用会失败——发布能力缺失不能阻断整个转卖工作台启动。
//
// 草稿下架适配器只依赖平台客户端工厂，因此只要转卖依赖与平台客户端工厂存在就一定可用；
// 它仍然走降级为 nil 的构造路径，是为了让「未接入平台」与「平台客户端不支持下架」共用同一套降级口径，
// 而不是让组合根在这里多一条无法验证的分支。
//
// AI 解析器与 AI 写稿器构造失败都不会阻断启动：两者都是增强项，缺失时选品池保留原文、草稿退回确定性模板。
func buildResaleService(dependencies Dependencies, libraryService *libraryapp.Service, singlePublish *itemapp.Service) (*resaleapp.ServiceSet, error) {
	// repository 是采购台账、成本参数、底价读取、验货归属校验与草稿回写共用的数据库适配器。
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
	// inspectionRepository 是验货记录数据库适配器；缺失时上架门禁失去唯一数据来源，必须报错而不是半装配。
	inspectionRepository := dependencies.ResaleDependencies.NewResaleInspectionRepository()
	if inspectionRepository == nil {
		return nil, fmt.Errorf("转卖验货记录数据库适配器未初始化")
	}
	// draftRepository 是上架草稿数据库适配器；缺失时草稿无处落库，必须报错而不是半装配。
	draftRepository := dependencies.ResaleDependencies.NewResaleDraftRepository()
	if draftRepository == nil {
		return nil, fmt.Errorf("转卖上架草稿数据库适配器未初始化")
	}
	// saleRepository 是销售单数据库适配器，同时提供已售耗时明细；缺失时成交登记与流动性参照都失去数据来源，必须报错而不是半装配。
	saleRepository := dependencies.ResaleDependencies.NewResaleSaleRepository()
	if saleRepository == nil {
		return nil, fmt.Errorf("转卖销售单数据库适配器未初始化")
	}
	// returnRepository 是退货对账数据库适配器；缺失时实际损失无处落库，毛利看板会把故障呈现成零损失，必须报错而不是半装配。
	returnRepository := dependencies.ResaleDependencies.NewResaleReturnRepository()
	if returnRepository == nil {
		return nil, fmt.Errorf("转卖退货对账数据库适配器未初始化")
	}
	// writeUnitOfWork 是转卖跨仓储写入事务适配器；缺失时登记成交与登记退货都无法原子提交，必须报错而不是半装配。
	writeUnitOfWork := dependencies.ResaleDependencies.NewResaleWriteUnitOfWork()
	if writeUnitOfWork == nil {
		return nil, fmt.Errorf("转卖写入事务适配器未初始化")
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
	// sales、salesErr 是销售单登记与列表应用服务及其构造错误；候选订单读取与跨仓储原子写入都复用上面已构造的适配器。
	sales, salesErr := resaleapp.NewSaleService(saleRepository, repository, writeUnitOfWork)
	if salesErr != nil {
		return nil, fmt.Errorf("构造销售单服务失败: %w", salesErr)
	}
	// returns、returnsErr 是退货对账应用服务及其构造错误；卖出退货指向的销售单归属由销售单适配器校验。
	returns, returnsErr := resaleapp.NewReturnService(returnRepository, repository, saleRepository, writeUnitOfWork)
	if returnsErr != nil {
		return nil, fmt.Errorf("构造退货对账服务失败: %w", returnsErr)
	}
	// profits、profitsErr 是毛利看板与压货提醒应用服务及其构造错误；销售单适配器同时提供已售耗时明细端口。
	profits, profitsErr := resaleapp.NewProfitService(repository, saleRepository, returnRepository, repository, saleRepository)
	if profitsErr != nil {
		return nil, fmt.Errorf("构造毛利服务失败: %w", profitsErr)
	}
	// screening、screeningErr 是四层筛选应用服务及其构造错误；成本参数与行情样本与上面共用同一仓储，
	// 类目流动性由上面已构造的毛利服务提供，因此本行必须排在毛利服务构造之后。
	screening, screeningErr := resaleapp.NewScreeningService(candidateRepository, repository, marketRepository, profits)
	if screeningErr != nil {
		return nil, fmt.Errorf("构造筛选服务失败: %w", screeningErr)
	}
	// inspections、inspectionsErr 是验货记录与上架门禁应用服务及其构造错误；门禁口径只有这一处。
	inspections, inspectionsErr := resaleapp.NewInspectionService(inspectionRepository, repository)
	if inspectionsErr != nil {
		return nil, fmt.Errorf("构造验货服务失败: %w", inspectionsErr)
	}
	// writer 是上架写稿适配器；nil 表示未配置 AI 的降级形态（见 buildResaleAIDraftWriter 说明）。
	writer := buildResaleAIDraftWriter(dependencies)
	// publisher 是上架草稿发布适配器；nil 表示发布能力未接入的降级形态（见 buildResaleDraftPublisher 说明）。
	publisher := buildResaleDraftPublisher(dependencies, libraryService, singlePublish)
	// delister 是上架草稿下架适配器；nil 表示下架能力未接入的降级形态（见 buildResaleDraftDelister 说明）。
	delister := buildResaleDraftDelister(dependencies)
	// knowledgeSyncer 是商品 AI 知识库同步适配器；nil 表示未接入同步能力的降级形态，发布成功后跳过同步。
	// 它复用商品依赖工厂里的商品 AI 配置仓储，因此只能写系统区，人工区与三态覆盖不受影响。
	knowledgeSyncer := buildItemKnowledgeSyncer(dependencies)
	// drafts、draftsErr 是上架草稿与发布编排应用服务及其构造错误；门禁依赖上面已构造的验货服务。
	drafts, draftsErr := resaleapp.NewDraftService(draftRepository, repository, inspections, writer, publisher, delister, knowledgeSyncer)
	if draftsErr != nil {
		return nil, fmt.Errorf("构造上架草稿服务失败: %w", draftsErr)
	}
	// pipeline、pipelineErr 是「样本 → 候选 → 采购单」闭环应用服务及其构造错误；
	// 它复用上面已构造的台账、选品池与行情样本仓储，不引入第二套解析或计价口径。
	pipeline, pipelineErr := resaleapp.NewPipelineService(ledger, candidates, marketRepository)
	if pipelineErr != nil {
		return nil, fmt.Errorf("构造转卖闭环服务失败: %w", pipelineErr)
	}
	// repriceRepository 是改价审计与频率统计数据库适配器；缺失时频率闸门与熔断失去唯一数据来源，必须报错而不是半装配。
	repriceRepository := dependencies.ResaleDependencies.NewResaleRepriceRepository()
	if repriceRepository == nil {
		return nil, fmt.Errorf("转卖改价审计数据库适配器未初始化")
	}
	// repricer 是受控在售改价平台适配器；nil 表示改价能力未接入的降级形态（见 buildResaleRepricer 说明）。
	repricer := buildResaleRepricer(dependencies)
	// repricing、repricingErr 是受控在售改价应用服务及其构造错误；审计仓储与底价、台账、草稿仓储都在上面构造，
	// 时钟在这里显式注入以与应用层频率闸门共用同一时间基准。平台改价能力允许为 nil（只有改价调用会失败，审计列表照常可用）。
	repricing, repricingErr := resaleapp.NewRepriceService(draftRepository, repository, repository, repriceRepository, repricer, func() int64 { return time.Now().Unix() })
	if repricingErr != nil {
		return nil, fmt.Errorf("构造受控在售改价服务失败: %w", repricingErr)
	}
	return resaleapp.NewServiceSet(ledger, floors, market, candidates, screening, inspections, drafts, sales, returns, profits, pipeline, repricing), nil
}

// buildItemKnowledgeSyncer 构造商品 AI 知识库同步适配器，任何失败都降级为 nil。
//
// 降级范围只有一种：商品依赖工厂缺失（组合根未接入商品用例）。此时上架发布照常可用，
// 只是知识库系统区不会获得上架事实，AI 提示词少一条公开事实；因此不向上返回错误。
// 同步适配器本身没有必须失败的构造步骤：它只包一个仓储，仓储缺失时同步调用才会报错，
// 而同步错误按设计本来就不影响发布结果。
func buildItemKnowledgeSyncer(dependencies Dependencies) resaleapp.ItemKnowledgeSyncer {
	// itemRepository 是商品 AI 配置仓储；nil 表示组合根未接入商品用例。
	itemRepository := dependencies.ItemDependencies.NewItemAISettingsRepository()
	if itemRepository == nil {
		return nil
	}
	return adapter.NewItemKnowledgeSyncer(itemRepository)
}

// buildResaleCandidateParser 构造选品解析适配器，任何失败都降级为 nil。
//
// 降级范围包括：AI 配置读取适配器缺失、解析器构造失败。两种情况都只是让候选失去自动结构化能力，
// 原文仍然入库，人工可以补齐字段；因此不向上返回错误。
// 成功时返回的解析器满足应用层 CandidateParser 端口，未配置 AI 时调用会在读取配置后给出面向用户的提示。
//
// 用量账本可用时走带记账的构造函数；账本缺失时回落旧构造函数，保持「未接入记账也照常可用」的降级语义。
func buildResaleCandidateParser(dependencies Dependencies) resaleapp.CandidateParser {
	// configReader 是 AI 配置读取适配器；nil 接收者返回 nil。
	configReader := dependencies.ResaleDependencies.NewResaleAIConfigReader()
	if configReader == nil {
		return nil
	}
	// recorder 是转卖 AI 用量账本；nil 表示账本未接入，此时解析器不带记账。
	recorder := dependencies.ResaleDependencies.NewResaleAIUsage()
	if recorder == nil {
		// parser、parserErr 是解析适配器及其构造错误；configReader 为 nil 时构造必然失败。
		parser, parserErr := adapter.NewResaleAIParser(configReader)
		if parserErr != nil {
			return nil
		}
		return parser
	}
	// recordedParser、recordedParserErr 是带记账的解析适配器及其构造错误。
	recordedParser, recordedParserErr := adapter.NewResaleAIParserWithRecorder(configReader, recorder)
	if recordedParserErr != nil {
		return nil
	}
	return recordedParser
}

// buildResaleAIDraftWriter 构造上架写稿适配器，任何失败都降级为 nil。
//
// 降级范围包括：AI 配置读取适配器缺失、写稿器构造失败。两种情况都只是让草稿退回确定性模板，
// 模板只摘录采购与验货原文，草稿仍然生成，人工审核后可以照常发布；因此不向上返回错误。
// 返回值必须是接口本身而不是带类型的 nil 指针：带类型的 nil 装进接口后不等于 nil，
// 会让应用层的「未配置 AI」判断失效并在调用时触发空指针。
//
// 用量账本可用时走带记账的构造函数；账本缺失时回落旧构造函数，降级口径与选品解析完全一致。
func buildResaleAIDraftWriter(dependencies Dependencies) resaleapp.DraftWriter {
	// configReader 是上架写稿专用的 AI 配置读取适配器；审计资源名与选品解析区分，nil 接收者返回 nil。
	configReader := dependencies.ResaleDependencies.NewResaleAIDraftConfigReader()
	if configReader == nil {
		return nil
	}
	// recorder 是转卖 AI 用量账本；nil 表示账本未接入，此时写稿器不带记账。
	recorder := dependencies.ResaleDependencies.NewResaleAIUsage()
	if recorder == nil {
		// writer、writerErr 是写稿适配器及其构造错误。
		writer, writerErr := dependencies.ResaleDependencies.NewResaleAIDraftWriter(configReader)
		if writerErr != nil {
			return nil
		}
		return writer
	}
	// recordedWriter、recordedWriterErr 是带记账的写稿适配器及其构造错误。
	recordedWriter, recordedWriterErr := adapter.NewResaleAIDraftWriterWithRecorder(configReader, recorder)
	if recordedWriterErr != nil {
		return nil
	}
	return recordedWriter
}

// buildResaleDraftPublisher 构造上架草稿发布适配器，任何失败都降级为 nil。
//
// 降级范围包括：图片库服务缺失、单品发布服务缺失、发布适配器构造失败。三种情况都只是让「发布」这一步不可用，
// 草稿生成、编辑与验货门禁照常工作；发布调用会返回明确错误而不是让整个转卖工作台无法启动。
// 这里必须在调用适配器工厂之前判空：把 nil 指针装进端口接口后不等于 nil，适配器的非空校验会误判为已装配。
func buildResaleDraftPublisher(dependencies Dependencies, libraryService *libraryapp.Service, singlePublish *itemapp.Service) resaleapp.DraftPublisher {
	if libraryService == nil || singlePublish == nil {
		return nil
	}
	// publisher、publisherErr 是草稿发布适配器及其构造错误。
	publisher, publisherErr := dependencies.ResaleDependencies.NewResaleDraftPublisher(libraryService, singlePublish)
	if publisherErr != nil {
		return nil
	}
	return publisher
}

// buildResaleDraftDelister 构造上架草稿下架适配器，任何失败都降级为 nil。
//
// 降级范围包括：转卖依赖缺失、平台客户端工厂缺失、适配器工厂返回 nil。三种情况都只是让「下架」这一步不可用，
// 草稿生成、编辑、发布与验货门禁照常工作；下架调用会返回明确错误而不是让整个转卖工作台无法启动。
// 这里必须在调用适配器工厂之前判空：把 nil 指针装进端口接口后不等于 nil，应用层的「下架能力未接入」判断会失效。
// 平台客户端是否具备下架能力由适配器在运行时按需断言，组合根不做也无法做这项检查。
func buildResaleDraftDelister(dependencies Dependencies) resaleapp.DraftDelister {
	if dependencies.MTopClient == nil {
		return nil
	}
	// delister 是草稿下架适配器；nil 接收者返回 nil。
	delister := dependencies.ResaleDependencies.NewResaleDraftDelister(dependencies.MTopClient)
	if delister == nil {
		return nil
	}
	return delister
}

// buildResaleRepricer 构造受控在售改价平台适配器，任何失败都降级为 nil。
//
// 降级范围与下架适配器完全一致：转卖依赖缺失、平台客户端工厂缺失、适配器工厂返回 nil。
// 三种情况都只是让「改价」这一步不可用（应用层会返回明确的「改价能力未接入」错误并写入 skipped 审计），
// 改价审计列表、草稿、底价与其它转卖能力照常工作；不能让一个未接入的平台能力阻断整个转卖工作台启动。
// 这里必须在调用适配器工厂之前判空：把 nil 指针装进端口接口后不等于 nil，
// 应用层「repricer == nil 表示未接入」的判断会失效并在调用时触发空指针。
// 平台客户端是否具备改价能力由适配器在运行时按需断言，组合根不做也无法做这项检查。
func buildResaleRepricer(dependencies Dependencies) resaleapp.DraftRepricer {
	if dependencies.MTopClient == nil {
		return nil
	}
	// repricer 是受控在售改价适配器；nil 接收者返回 nil。
	repricer := dependencies.ResaleDependencies.NewResaleRepricer(dependencies.MTopClient)
	if repricer == nil {
		return nil
	}
	return repricer
}

// buildKnowledgeResyncService 构造商品 AI 知识库一键重同步应用服务。
//
// 它按同一组依赖工厂重新构造采购单、草稿与验货适配器，而不是复用 buildResaleService 内部的局部实例：
// buildResaleService 只返回 ServiceSet，把重同步挂进去会改动既有签名并波及全部既有装配测试。
// 重新构造是安全的：这三个适配器只包数据库仓储，构造期不触碰平台客户端，也不发起任何平台请求，
// 因此不会绕开账号级节流器；验货门禁仍然只有 requirePassedInspection 一处口径。
//
// 降级范围只有一种：商品依赖缺失导致知识库同步适配器为 nil。此时重同步没有写入目标，
// 返回 nil 服务与 nil 错误，由调用方按「能力未接入」处理，而不是让一个增强项阻断整个应用启动。
func buildKnowledgeResyncService(dependencies Dependencies) (*resaleapp.KnowledgeResyncService, error) {
	// repository 是带 user 过滤的采购单反查适配器；缺失时重同步失去授权依据，必须拒绝而不是半装配。
	repository := dependencies.ResaleDependencies.NewResaleRepository()
	if repository == nil {
		return nil, fmt.Errorf("转卖台账数据库适配器未初始化")
	}
	// draftRepository 是已上架草稿反查适配器；缺失时邮费与发货地事实无处可取，必须拒绝而不是半装配。
	draftRepository := dependencies.ResaleDependencies.NewResaleDraftRepository()
	if draftRepository == nil {
		return nil, fmt.Errorf("转卖上架草稿数据库适配器未初始化")
	}
	// inspectionRepository 是验货记录适配器；缺失时上架门禁失去唯一数据来源，必须拒绝而不是半装配。
	inspectionRepository := dependencies.ResaleDependencies.NewResaleInspectionRepository()
	if inspectionRepository == nil {
		return nil, fmt.Errorf("转卖验货记录数据库适配器未初始化")
	}
	// inspections、inspectionsErr 是验货门禁应用服务及其构造错误；重同步必须复用它的 requirePassedInspection，不另写验货判断。
	inspections, inspectionsErr := resaleapp.NewInspectionService(inspectionRepository, repository)
	if inspectionsErr != nil {
		return nil, fmt.Errorf("构造验货服务失败: %w", inspectionsErr)
	}
	// syncer 是商品 AI 知识库系统区写入适配器；nil 表示组合根未接入商品用例，重同步整体降级为不可用。
	syncer := buildItemKnowledgeSyncer(dependencies)
	if syncer == nil {
		return nil, nil
	}
	// service、serviceErr 是重同步服务及其构造错误；时钟在这里显式注入，与受控改价共用同一时间基准。
	service, serviceErr := resaleapp.NewKnowledgeResyncService(repository, draftRepository, inspections, syncer, func() int64 { return time.Now().Unix() })
	if serviceErr != nil {
		return nil, fmt.Errorf("构造知识库重同步服务失败: %w", serviceErr)
	}
	return service, nil
}
