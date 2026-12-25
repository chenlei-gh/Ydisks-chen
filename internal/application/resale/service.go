package resale

// ServiceSet 把转卖工作台十一个应用服务组合为单一入口，供传输层通过一个消费者端口使用。
// 十一个服务的方法名互不冲突，嵌入后各自的依赖与并发状态保持独立。
type ServiceSet struct {
	*Service
	*FloorLookupService
	*MarketService
	*CandidateService
	*ScreeningService
	*InspectionService
	*DraftService
	*SaleService
	*ReturnService
	*ProfitService
	*PipelineService
}

// NewServiceSet 组合已构造完成的十一个服务。
// ledger 是采购台账与成本参数服务；floors 是底价查询服务；
// market 是行情搜索与样本服务；candidates 是选品池服务；screening 是四层筛选服务；
// inspections 是验货记录与上架门禁服务；drafts 是上架草稿与发布编排服务；
// sales 是销售单登记与列表服务；returns 是退货对账服务；profits 是毛利看板与压货提醒服务；
// pipeline 是「样本 → 候选 → 采购单」闭环服务。
// 任一服务为 nil 时不写入对应字段，传输层调用会得到空指针错误而不是静默成功，
// 因此组合根必须在返回前确认十一个服务都已构造。
func NewServiceSet(
	ledger *Service,
	floors *FloorLookupService,
	market *MarketService,
	candidates *CandidateService,
	screening *ScreeningService,
	inspections *InspectionService,
	drafts *DraftService,
	sales *SaleService,
	returns *ReturnService,
	profits *ProfitService,
	pipeline *PipelineService,
) *ServiceSet {
	return &ServiceSet{
		Service:            ledger,
		FloorLookupService: floors,
		MarketService:      market,
		CandidateService:   candidates,
		ScreeningService:   screening,
		InspectionService:  inspections,
		DraftService:       drafts,
		SaleService:        sales,
		ReturnService:      returns,
		ProfitService:      profits,
		PipelineService:    pipeline,
	}
}
