package composition

import (
	"context"
	"fmt"
	"time"

	"xianyu-go/internal/adapter"
	itemapp "xianyu-go/internal/application/items"
	libraryapp "xianyu-go/internal/application/library"
	resaleapp "xianyu-go/internal/application/resale"
)

// ResaleAssistanceServices 是转卖辅助能力（多模态选品验货、面单 OCR、行情去噪校准、三档定价建议）的组合层聚合。
//
// 它**刻意不是** resaleapp.ServiceSet 的延伸：四个能力各自的方法名在应用层已经分别属于四个不同服务，
// 用匿名嵌入指针靠方法提升拼装会让「某个能力为 nil」退化成运行时空指针，
// 而不是像 ServiceSet 那样由组合根在返回前逐个确认。因此这里用具名字段 + 逐能力显式委托方法，
// 未装配的能力在调用时返回明确错误。
//
// 四个能力都是增强项：任何一个为 nil 都不阻断进程启动，只有调用该能力时才返回「未接入」。
type ResaleAssistanceServices struct {
	// inspectionVision 是验货视觉预填服务；nil 表示视觉链路未接入。
	inspectionVision *resaleapp.InspectionVisionService
	// shippingLabelOCR 是面单 OCR 服务；nil 表示面单识别未接入。
	shippingLabelOCR *resaleapp.ShippingLabelOCRService
	// marketDenoise 是行情样本去噪与保守区间校准服务；nil 表示去噪未接入。
	marketDenoise *resaleapp.MarketDenoiseService
	// pricingAdvice 是三档定价建议服务；nil 表示定价建议未接入。
	pricingAdvice *resaleapp.PricingAdviceService
}

// PrefillInspection 为指定采购单生成验货视觉预填建议；能力未装配时返回明确错误。
// ctx 绑定调用方取消信号；userID 与 purchaseID 定位采购单归属；imageIDs 是已由传输层校验过的图片库主键。
// 返回值恒为预填建议（IsPrefillSuggestion 为 true），不写库、不改验货门禁、不生成通过结论。
func (s *ResaleAssistanceServices) PrefillInspection(ctx context.Context, userID, purchaseID int64, imageIDs []int64) (resaleapp.InspectionVisionPrefill, error) {
	if s == nil || s.inspectionVision == nil {
		return resaleapp.InspectionVisionPrefill{}, fmt.Errorf("验货视觉预填能力未接入")
	}
	return s.inspectionVision.PrefillInspection(ctx, userID, purchaseID, imageIDs)
}

// RecognizeShippingLabel 识别面单图片中的运单号与承运商建议；能力未装配时返回明确错误。
// ctx 绑定调用方取消信号；userID 是发起识别的用户；imageIDs 是已由传输层校验过的图片库主键。
// 返回值恒为表单建议（IsSuggestion 为 true），不读写订单、不改发货门禁、不自动确认发货。
func (s *ResaleAssistanceServices) RecognizeShippingLabel(ctx context.Context, userID int64, imageIDs []int64) (resaleapp.ShippingLabelOCR, error) {
	if s == nil || s.shippingLabelOCR == nil {
		return resaleapp.ShippingLabelOCR{}, fmt.Errorf("面单 OCR 能力未接入")
	}
	return s.shippingLabelOCR.RecognizeShippingLabel(ctx, userID, imageIDs)
}

// DenoiseMarketSamples 读取该用户该关键词的已落库样本并给出逐条保留/剔除结论；能力未装配时返回明确错误。
// ctx 绑定调用方取消信号；userID 是归属用户；keyword 是搜索关键词；limit 是本次参与去噪的样本条数上限。
// 本方法零平台请求：只读已落库样本，不触发搜索、不翻页、不落库。
func (s *ResaleAssistanceServices) DenoiseMarketSamples(ctx context.Context, userID int64, keyword string, limit int) (resaleapp.MarketDenoiseResult, error) {
	if s == nil || s.marketDenoise == nil {
		return resaleapp.MarketDenoiseResult{}, fmt.Errorf("行情去噪能力未接入")
	}
	return s.marketDenoise.DenoiseMarketSamples(ctx, userID, keyword, limit)
}

// AdviceForPurchase 返回指定采购单的三档定价建议；能力未装配时返回明确错误。
// ctx 绑定调用方取消信号；userID 与 purchaseID 定位采购单归属。
// 本方法零平台请求：不改价、不落库、不发起任何平台写请求；任何一档建议都不低于冻结底价。
func (s *ResaleAssistanceServices) AdviceForPurchase(ctx context.Context, userID, purchaseID int64) (resaleapp.PricingAdvice, error) {
	if s == nil || s.pricingAdvice == nil {
		return resaleapp.PricingAdvice{}, fmt.Errorf("定价建议能力未接入")
	}
	return s.pricingAdvice.AdviceForPurchase(ctx, userID, purchaseID)
}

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
	// visionImages 是视觉链路图片读取适配器；nil 表示图片库未接入，附图录入会在校验阶段被明确拒绝。
	visionImages := buildResaleVisionImageSource(dependencies, libraryService)
	// visionParser 是多模态选品解析适配器；nil 表示视觉配置读取适配器缺失，附图录入降级为纯文本解析。
	visionParser := buildResaleCandidateVisionParser(dependencies)
	// candidateVisionParser 是投影给选品池服务的视觉解析端口；底层适配器缺失时必须保持 nil 接口，
	// 否则 nil 指针会被装进接口形成 typed-nil，应用层「未配置视觉模型」的判断会失效并在调用时触发空指针。
	var candidateVisionParser resaleapp.VisionCandidateParser
	if visionParser != nil {
		candidateVisionParser = visionParser
	}
	// candidates、candidatesErr 是选品池应用服务及其构造错误。
	candidates, candidatesErr := resaleapp.NewCandidateServiceWithVision(candidateRepository, parser, visionImages, candidateVisionParser)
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
	// 归属判定适配器缺失时必须拒绝装配：验货记录只存图片库主键，缺少归属判定等于允许引用他人的实拍图当验货证据。
	inspections, inspectionsErr := resaleapp.NewInspectionService(inspectionRepository, repository, buildResaleInspectionImageOwnership(dependencies))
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
		return parser.WithResaleAIBudgetGate(dependencies.ResaleDependencies.NewResaleAIBudgetGate())
	}
	// recordedParser、recordedParserErr 是带记账的解析适配器及其构造错误。
	recordedParser, recordedParserErr := adapter.NewResaleAIParserWithRecorder(configReader, recorder)
	if recordedParserErr != nil {
		return nil
	}
	return recordedParser.WithResaleAIBudgetGate(dependencies.ResaleDependencies.NewResaleAIBudgetGate())
}

// buildResaleVisionImageSource 构造视觉链路图片读取适配器，任何失败都降级为 nil。
//
// 降级范围包括：图片库服务缺失、适配器构造失败。两者都只是让附图录入与视觉预填在图片校验阶段被明确拒绝，
// 纯文本录入、验货录入与草稿照常可用；因此不向上返回错误。
// 返回值必须是接口本身而不是带类型的 nil 指针：带类型的 nil 装进接口后不等于 nil，
// 应用层「未接入图片库」的判断会失效并把 nil 当成已装配。
func buildResaleVisionImageSource(dependencies Dependencies, libraryService *libraryapp.Service) resaleapp.VisionImageSource {
	if libraryService == nil {
		return nil
	}
	// images、imagesErr 是视觉图片读取适配器及其构造错误；图片库服务缺失时这里必然失败。
	images, imagesErr := dependencies.ResaleDependencies.NewResaleVisionImageSource(libraryService)
	if imagesErr != nil || images == nil {
		return nil
	}
	return images
}

// buildResaleCandidateVisionParser 构造多模态选品解析适配器，任何失败都降级为 nil。
//
// 降级范围包括：视觉配置读取适配器缺失、解析器构造失败。两者都只是让附图录入降级为纯文本解析，
// 原文仍然入库并在 Notes 里标注「未生效」；因此不向上返回错误。
//
// 构造成功**不等于**模型可用：视觉模型名（ai_vision_model）只在请求期读取，
// 未配置时由适配器在调用时返回错误并由应用层降级。启动期探测并永久禁用视觉能力会拒绝后续配置生效，因此不做。
//
// 用量账本可用时走带记账的构造函数；账本缺失时回落旧构造函数，降级口径与选品解析完全一致。
func buildResaleCandidateVisionParser(dependencies Dependencies) *adapter.ResaleAIVisionParser {
	// configReader 是视觉链路专用的 AI 配置读取适配器；nil 接收者返回 nil。
	configReader := dependencies.ResaleDependencies.NewResaleAIVisionConfigReader()
	if configReader == nil {
		return nil
	}
	// recorder 是转卖 AI 用量账本；nil 表示账本未接入，此时解析器不带记账。
	recorder := dependencies.ResaleDependencies.NewResaleAIUsage()
	if recorder == nil {
		// parser、parserErr 是视觉解析适配器及其构造错误。
		parser, parserErr := dependencies.ResaleDependencies.NewResaleAIVisionParser(configReader)
		if parserErr != nil {
			return nil
		}
		return parser.WithResaleAIBudgetGate(dependencies.ResaleDependencies.NewResaleAIBudgetGate())
	}
	// recordedParser、recordedParserErr 是带记账的视觉解析适配器及其构造错误。
	recordedParser, recordedParserErr := adapter.NewResaleAIVisionParserWithRecorder(configReader, recorder)
	if recordedParserErr != nil {
		return nil
	}
	return recordedParser.WithResaleAIBudgetGate(dependencies.ResaleDependencies.NewResaleAIBudgetGate())
}

// buildResaleInspectionImageOwnership 构造验货图片归属判定适配器，失败时返回 nil 由调用方拒绝装配。
//
// 归属判定是验货写入的安全前置：验货记录只保存图片库主键，缺少归属判定等于允许使用者填入他人的图片主键，
// 把别人的实拍图挂到自己的验货记录上当作验货证据。因此这里不降级——nil 会让 NewInspectionService 拒绝装配。
//
// 降级范围只有一种：图片元数据仓储缺失（组合根未接入商品用例）。此时判定没有数据来源，必须拒绝而不是放行。
func buildResaleInspectionImageOwnership(dependencies Dependencies) resaleapp.InspectionImageOwnership {
	// images 是图片元数据仓储；nil 表示组合根未接入商品用例。
	images := dependencies.ItemDependencies.NewLibraryImageRepository()
	if images == nil {
		return nil
	}
	// ownership、ownershipErr 是归属判定适配器及其构造错误；端口缺失时构造必然失败。
	ownership, ownershipErr := dependencies.ResaleDependencies.NewResaleInspectionImageOwnership(images)
	if ownershipErr != nil || ownership == nil {
		return nil
	}
	return ownership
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
		return writer.WithResaleAIBudgetGate(dependencies.ResaleDependencies.NewResaleAIBudgetGate())
	}
	// recordedWriter、recordedWriterErr 是带记账的写稿适配器及其构造错误。
	recordedWriter, recordedWriterErr := adapter.NewResaleAIDraftWriterWithRecorder(configReader, recorder)
	if recordedWriterErr != nil {
		return nil
	}
	return recordedWriter.WithResaleAIBudgetGate(dependencies.ResaleDependencies.NewResaleAIBudgetGate())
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

// buildResaleAssistanceService 构造转卖辅助能力聚合：验货视觉预填、面单 OCR、行情去噪校准与三档定价建议。
//
// 它与 buildKnowledgeResyncService 用同一套做法：按同一组依赖工厂重新构造适配器，
// 而不是复用 buildResaleService 内部的局部实例——buildResaleService 只返回 ServiceSet，
// 把四个新能力挂进去会改动既有签名并波及全部既有装配测试。
// 重新构造是安全的：这些适配器只包数据库仓储与 AI 配置读取，构造期不触碰平台客户端，也不发起任何平台请求。
//
// 降级口径分两类，刻意不同：
//  1. 视觉与面单链路**：图片库服务缺失、配置读取适配器缺失或解析器构造失败都降级为 nil。
//     两者都是增强项，缺失时只让对应端点返回「能力未接入」，不能阻断整个应用启动。
//     构造成功不等于模型可用：视觉模型名只在请求期读取，未配置时由适配器在调用时返回错误。
//  2. 行情去噪与定价建议**：样本仓储与采购台账是必需输入，缺失时同样降级为 nil，
//     因为去噪与定价都只读已落库本地事实，没有数据来源就没有任何可给出的结论。
//
// 本函数不向上返回错误：四个能力都是可选增强，装配失败只让对应端点不可用。
func buildResaleAssistanceService(dependencies Dependencies, libraryService *libraryapp.Service) *ResaleAssistanceServices {
	// repository 是采购单与成本参数适配器；nil 表示台账不可用，定价建议与视觉预填的归属校验都没有依据。
	repository := dependencies.ResaleDependencies.NewResaleRepository()
	// marketRepository 是行情样本适配器；nil 表示去噪与定价都没有样本可读。
	marketRepository := dependencies.ResaleDependencies.NewResaleMarketRepository()
	// visionImages 是视觉链路图片读取适配器；nil 表示图片库未接入，视觉预填与面单 OCR 都不装配。
	visionImages := buildResaleVisionImageSource(dependencies, libraryService)
	// assistance 是待填充的聚合；未装配的能力保持 nil，由委托方法在调用时明确拒绝。
	assistance := &ResaleAssistanceServices{}

	if repository != nil && visionImages != nil {
		// visionParser 是视觉链路解析适配器；它同时满足验货预填端口，nil 时预填能力不装配。
		if visionParser := buildResaleCandidateVisionParser(dependencies); visionParser != nil {
			// inspectionVision、inspectionVisionErr 是验货视觉预填服务及其构造错误。
			inspectionVision, inspectionVisionErr := resaleapp.NewInspectionVisionService(repository, visionImages, visionParser)
			if inspectionVisionErr == nil {
				assistance.inspectionVision = inspectionVision
			}
		}
		// ocrParser 是面单识别适配器；nil 时面单 OCR 能力不装配。
		if ocrParser := buildResaleShippingLabelOCRParser(dependencies); ocrParser != nil {
			// shippingLabelOCR、shippingLabelOCRErr 是面单 OCR 服务及其构造错误。
			shippingLabelOCR, shippingLabelOCRErr := resaleapp.NewShippingLabelOCRService(visionImages, ocrParser)
			if shippingLabelOCRErr == nil {
				assistance.shippingLabelOCR = shippingLabelOCR
			}
		}
	}

	if marketRepository != nil {
		// denoiseParser 是行情去噪适配器；nil 是合法降级状态，应用层会恒走确定性规则并在结果里标注降级。
		var denoiseParser resaleapp.MarketDenoiseParser
		// parsed 是工厂返回的具体去噪适配器；赋给接口前必须先判 nil，否则 nil 指针会被装进接口形成 typed-nil，
		// 应用层的 nil 判空会失效并恒走模型路径而不是规则降级。
		if parsed := buildResaleMarketDenoiseParser(dependencies); parsed != nil {
			denoiseParser = parsed
		}
		// marketDenoise、marketDenoiseErr 是行情去噪服务及其构造错误。
		marketDenoise, marketDenoiseErr := resaleapp.NewMarketDenoiseService(marketRepository, denoiseParser)
		if marketDenoiseErr == nil {
			// snapshotWriter 是把去噪批次摘要幂等追加到独立批次表的可选写入器；只写摘要不改行情样本表。
			if snapshotWriter := dependencies.ResaleDependencies.NewResaleDenoiseSnapshotWriter(); snapshotWriter != nil {
				marketDenoise.WithSnapshotSink(snapshotWriter)
			}
			assistance.marketDenoise = marketDenoise
		}
	}

	if repository != nil {
		// ledger、ledgerErr 是采购台账应用服务及其构造错误；定价建议必须拿到非 nil 的台账。
		ledger, ledgerErr := resaleapp.NewService(repository, repository)
		if ledgerErr == nil {
			// pricingAdvice、pricingAdviceErr 是三档定价建议服务及其构造错误；样本仓储允许为 nil（只按成本给建议）。
			pricingAdvice, pricingAdviceErr := resaleapp.NewPricingAdviceService(ledger, marketRepository)
			if pricingAdviceErr == nil {
				assistance.pricingAdvice = pricingAdvice
			}
		}
	}
	return assistance
}

// buildResaleShippingLabelOCRParser 构造面单识别适配器，任何失败都降级为 nil。
//
// 降级范围包括：面单配置读取适配器缺失、识别器构造失败。两者都只是让面单 OCR 端点不可用，
// 物流表单仍由使用者手工填写；因此不向上返回错误。
//
// 构造成功不等于模型可用：视觉模型名（ai_vision_model）只在请求期读取，
// 未配置时由适配器在调用时返回错误并由传输层映射 502。启动期探测并永久禁用会拒绝后续配置生效，因此不做。
//
// 用量账本可用时走带记账的构造函数；账本缺失时回落旧构造函数，降级口径与选品解析完全一致。
func buildResaleShippingLabelOCRParser(dependencies Dependencies) *adapter.ResaleAIOcrParser {
	// configReader 是面单 OCR 专用的 AI 配置读取适配器；nil 接收者返回 nil。
	configReader := dependencies.ResaleDependencies.NewResaleAIOcrConfigReader()
	if configReader == nil {
		return nil
	}
	// recorder 是转卖 AI 用量账本；nil 表示账本未接入，此时识别器不带记账。
	recorder := dependencies.ResaleDependencies.NewResaleAIUsage()
	if recorder == nil {
		// parser、parserErr 是面单识别适配器及其构造错误。
		parser, parserErr := dependencies.ResaleDependencies.NewResaleAIOcrParser(configReader)
		if parserErr != nil {
			return nil
		}
		return parser.WithResaleAIBudgetGate(dependencies.ResaleDependencies.NewResaleAIBudgetGate())
	}
	// recordedParser、recordedParserErr 是带记账的面单识别适配器及其构造错误。
	recordedParser, recordedParserErr := adapter.NewResaleAIOcrParserWithRecorder(configReader, recorder)
	if recordedParserErr != nil {
		return nil
	}
	return recordedParser.WithResaleAIBudgetGate(dependencies.ResaleDependencies.NewResaleAIBudgetGate())
}

// buildResaleMarketDenoiseParser 构造行情去噪适配器，任何失败都降级为 nil。
//
// 降级为 nil 不等于能力不可用：应用层在 parser 为 nil 时恒走确定性规则降级并在结果里显式标注，
// 因此去噪端点仍然可用，只是结论不是模型判定。
//
// 用量账本可用时走带记账的构造函数；账本缺失时回落旧构造函数，降级口径与选品解析完全一致。
func buildResaleMarketDenoiseParser(dependencies Dependencies) *adapter.ResaleAIDenoiseParser {
	// configReader 是行情去噪专用的 AI 配置读取适配器；nil 接收者返回 nil。
	configReader := dependencies.ResaleDependencies.NewResaleAIDenoiseConfigReader()
	if configReader == nil {
		return nil
	}
	// recorder 是转卖 AI 用量账本；nil 表示账本未接入，此时去噪器不带记账。
	recorder := dependencies.ResaleDependencies.NewResaleAIUsage()
	if recorder == nil {
		// parser、parserErr 是行情去噪适配器及其构造错误。
		parser, parserErr := dependencies.ResaleDependencies.NewResaleAIDenoiseParser(configReader)
		if parserErr != nil {
			return nil
		}
		return parser.WithResaleAIBudgetGate(dependencies.ResaleDependencies.NewResaleAIBudgetGate())
	}
	// recordedParser、recordedParserErr 是带记账的行情去噪适配器及其构造错误。
	recordedParser, recordedParserErr := adapter.NewResaleAIDenoiseParserWithRecorder(configReader, recorder)
	if recordedParserErr != nil {
		return nil
	}
	return recordedParser.WithResaleAIBudgetGate(dependencies.ResaleDependencies.NewResaleAIBudgetGate())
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
	inspections, inspectionsErr := resaleapp.NewInspectionService(inspectionRepository, repository, buildResaleInspectionImageOwnership(dependencies))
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
