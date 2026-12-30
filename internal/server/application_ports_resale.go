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

// ResaleCandidatePort 定义选品池候选的录入、查询、结论记录、回收底价与删除能力。
// 候选按用户归属而不是按账号归属：选品是人工行为，不需要任何平台凭证。
type ResaleCandidatePort interface {
	AddCandidate(context.Context, int64, string) (resaleapp.Candidate, error)
	// AddCandidateWithImages 录入一条可以带实拍图的候选并回传重复提示；纯文本录入也走这里，
	// 因此两条路径的重复提示口径一致。imageIDs 为空时行为与 AddCandidate 逐字相同（先落库再解析）。
	// 图片不存在或不属于该用户时返回 ErrImageNotFound 且不写入任何数据；视觉降级不构成录入错误。
	AddCandidateWithImages(ctx context.Context, userID int64, rawText string, imageIDs []int64) (resaleapp.CandidateWithDuplicates, error)
	ListCandidates(context.Context, int64) ([]resaleapp.Candidate, error)
	GetCandidate(context.Context, int64, int64) (resaleapp.Candidate, error)
	DeleteCandidate(context.Context, int64, int64) error
	UpdateCandidateDecision(context.Context, int64, int64, string) error
	// UpdateCandidateResaleFloor 记录使用者人工录入的回收底价（分）与来源说明；底价为 0 表示清空。
	// 全程零平台请求，不参与任何定价或筛选判定。
	UpdateCandidateResaleFloor(context.Context, int64, int64, int64, string) (resaleapp.Candidate, error)
}

// ResaleScreeningPort 定义候选的四层筛选能力，含单条与带主键的批量两种形态。
// 批量结论按日均毛利重排后仍带候选主键，因此传输层能把每条结论对应回具体候选。
// 两个方法全程本地计算，不发起任何平台请求。
type ResaleScreeningPort interface {
	// ScreenCandidate 对单条候选执行四层筛选并把结论写回候选。
	ScreenCandidate(context.Context, int64, int64) (resaleapp.ScreeningResult, error)
	// ScreenBatchEntries 对一批候选逐条筛选并返回带候选主键的结论，按日均毛利重排；
	// 任一候选不存在时立即返回错误，调用方不得静默跳过。
	ScreenBatchEntries(context.Context, int64, []int64) ([]resaleapp.ScreeningEntry, error)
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

// ResaleDraftPort 定义上架草稿的生成、编辑、删除、发布与下架能力。
// 草稿本身不触发任何平台请求；只有 PublishDraft 与 DelistDraft 会各自发起一次平台请求，
// 两者都必须由使用者显式触发，不得由调度器或批量任务代替。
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
	// DelistDraft 下架一条已上架草稿对应的平台商品并把结果回写到草稿与采购单；
	// confirm 必须为 true 才会执行；远端结果不确定时返回 ErrDraftDelistUncertain。
	DelistDraft(context.Context, int64, int64, bool) (resaleapp.Draft, error)
}

// ResaleSalePort 定义成交候选读取、销售单登记与销售单列表能力。
// 登记是人工行为，按用户归属而不是按账号归属：候选订单的归属由仓储在 SQL 内按用户限制，
// 本端口全程只读本地订单事实与使用者录入，不发起任何平台请求，也不读取或解密任何账号凭证。
type ResaleSalePort interface {
	// ListSaleCandidates 返回该采购单可登记的候选订单；采购单尚未上架时返回校验错误而不是空列表。
	ListSaleCandidates(context.Context, int64, int64) ([]resaleapp.SaleCandidate, error)
	// RegisterSale 核对订单事实与连接键后登记一条销售单，并把采购单改为已售。
	RegisterSale(context.Context, int64, int64, resaleapp.Sale) (resaleapp.Sale, error)
	// ListSales 按成交时间倒序返回当前用户的全部销售单。
	ListSales(context.Context, int64) ([]resaleapp.Sale, error)
}

// ResaleReturnPort 定义退货对账记录的读取与追加能力。
// 退货是追加式事实记录：该端口刻意不提供更新与删除，覆盖会让毛利核算读到被改写的历史。
type ResaleReturnPort interface {
	// ListReturns 按发生时间倒序返回该采购单名下的全部退货记录。
	ListReturns(context.Context, int64, int64) ([]resaleapp.Return, error)
	// AddReturn 追加一条退货对账记录，并在同一事务内同步销售单标记或采购单状态。
	AddReturn(context.Context, int64, int64, resaleapp.Return) (resaleapp.Return, error)
}

// ResaleProfitPort 定义毛利看板聚合与压货提醒能力。
// 压货提醒只提示：本端口不调用任何改价接口，也不代替使用者决定是否下架。
type ResaleProfitPort interface {
	// SummarizeProfits 按类目、批次与成交月份聚合毛利；明细可能被硬上限截断，由响应显式标记。
	SummarizeProfits(context.Context, int64) (resaleapp.ProfitSummary, error)
	// ListPressures 返回已上架未售且超过压货阈值的采购单与降价建议；阈值为 0 时返回空列表。
	ListPressures(context.Context, int64) ([]resaleapp.PurchasePressure, error)
}

// ResalePipelinePort 定义「行情样本 → 选品池 → 采购单」闭环能力。
// 两个用例都只读写本地事实，不发起任何平台请求，因此按用户归属校验，不需要任何平台凭证。
// 端口刻意不暴露「按候选反查采购单」：采购单已带 candidate_id，单条读取即可满足复盘需要。
type ResalePipelinePort interface {
	// PromoteSampleToCandidate 把一条已落库行情样本录入选品池并返回新候选；
	// 样本不存在或不属于该用户时返回 ErrMarketSampleNotFound，样本内容为空时返回校验错误。
	PromoteSampleToCandidate(context.Context, int64, int64) (resaleapp.Candidate, error)
	// CreatePurchaseFromCandidate 由一条候选的解析结果预填并创建采购单；
	// overrides 允许覆盖预填值，候选不存在或不属于该用户时返回 ErrCandidateNotFound。
	CreatePurchaseFromCandidate(context.Context, int64, int64, resaleapp.Purchase) (resaleapp.Purchase, error)
}

// ResaleRepricePort 定义受控在售改价与改价审计读取能力。
//
// RepriceDraft 是本批次唯一会发起平台写请求的转卖端点：一次调用在平台层恰好对应
// 「读快照 → 写编辑 → 回读确认」三次请求，应用层本地闸门全部成立才会放行。
// 它必须由使用者显式触发：端口刻意不提供「批量改价」「按列表改价」「自动巡检改价」这类扇出方法，
// 否则一个调用方就能绕过应用层单账号频率闸门把平台请求密度抬高。
//
// ListRepriceEvents 只读本地审计事实，不发起任何平台请求，也不读取任何账号凭证。
type ResaleRepricePort interface {
	// RepriceDraft 把一件已上架商品降价到 newPriceCents（单位：分）。
	// newPriceCents 必须为正且不得跌破冻结底价；频率与熔断闸门不通过时零平台请求。
	// 平台结果不确定时返回 ErrRepriceUncertain，该状态下永久禁止自动重放。
	RepriceDraft(ctx context.Context, userID, draftID, newPriceCents int64) (resaleapp.DraftRepriceResult, error)
	// ListRepriceEvents 按时间倒序返回用户名下的改价审计事件；limit 非正时由持久层使用默认上限。
	ListRepriceEvents(ctx context.Context, userID int64, limit int) ([]resaleapp.RepriceEvent, error)
}

// ResalePort 定义转卖工作台对外暴露的全部 HTTP 用例能力：采购台账与成本参数、行情搜索与样本统计、选品池、四层筛选、
// 验货记录与上架草稿、销售单登记、退货对账与毛利看板、样本到采购单的闭环、受控在售改价与改价审计。
// 底价查询只供 engine 议价使用、类目流动性只供四层筛选使用，两者都不通过 HTTP 暴露，因此不在本接口内。
// 十个子接口的方法名互不冲突，嵌入后组合根只需继续交付单一 resale 端口。
type ResalePort interface {
	ResaleMarketPort
	ResaleCandidatePort
	ResaleScreeningPort
	ResaleInspectionPort
	ResaleDraftPort
	ResaleSalePort
	ResaleReturnPort
	ResaleProfitPort
	ResalePipelinePort
	ResaleRepricePort

	ListPurchases(context.Context, int64, string) ([]resaleapp.Purchase, error)
	GetPurchase(context.Context, int64, int64) (resaleapp.Purchase, error)
	CreatePurchase(context.Context, resaleapp.Purchase) (resaleapp.Purchase, error)
	UpdatePurchase(context.Context, resaleapp.Purchase) (resaleapp.Purchase, error)
	DeletePurchase(context.Context, int64, int64) error
	GetCostSettings(context.Context, int64) (resaleapp.CostSettings, error)
	SaveCostSettings(context.Context, resaleapp.CostSettings) (resaleapp.CostSettings, error)
}

// ResaleAssistancePort 定义转卖辅助能力（验货视觉预填、面单 OCR、行情去噪校准、三档定价建议）的传输层端口。
//
// 本接口由传输层（消费者）定义并保持最小：只声明四个 handler 真正调用的方法，组合根按结构化子类型
// 交付聚合实例满足它。四个能力都是可选增强：端口为 nil 时四个端点返回固定文案，不阻断 Server 启动。
//
// 四个方法一律按用户归属：userID 由认证会话提供，绝不从请求体读取，
// 否则调用方可以冒充他人读取采购单与图片事实，或用别人的预算消耗模型调用。
//
// 本端口刻意不做应用层编译期断言：四个方法分别属于四个独立的应用层服务，不存在同时实现它们的单一
// 应用层类型，因此组合根交付的是显式委托聚合而不是某个 *resaleapp 服务。
type ResaleAssistancePort interface {
	// PrefillInspection 为指定采购单生成验货视觉预填建议；只返回建议，不写库、不改验货门禁、不生成通过结论。
	// ctx 绑定调用方取消信号；userID 与 purchaseID 定位采购单归属；imageIDs 是已由传输层校验过的图片库主键。
	PrefillInspection(ctx context.Context, userID, purchaseID int64, imageIDs []int64) (resaleapp.InspectionVisionPrefill, error)
	// RecognizeShippingLabel 识别面单图片中的运单号与承运商建议；只返回表单建议，不读写订单、不改发货门禁。
	// ctx 绑定调用方取消信号；userID 是发起识别的用户；imageIDs 是已由传输层校验过的图片库主键。
	RecognizeShippingLabel(ctx context.Context, userID int64, imageIDs []int64) (resaleapp.ShippingLabelOCR, error)
	// DenoiseMarketSamples 读取已落库样本并给出逐条保留/剔除结论与保守区间；零平台请求、不落库。
	// ctx 绑定调用方取消信号；userID 是归属用户；keyword 是搜索关键词；limit 是本次参与去噪的样本条数上限。
	DenoiseMarketSamples(ctx context.Context, userID int64, keyword string, limit int) (resaleapp.MarketDenoiseResult, error)
	// AdviceForPurchase 返回单张采购单的三档定价建议；零平台请求、不改价、不落库，任何一档都不低于冻结底价。
	// ctx 绑定调用方取消信号；userID 与 purchaseID 定位采购单归属。
	AdviceForPurchase(ctx context.Context, userID, purchaseID int64) (resaleapp.PricingAdvice, error)
}

// resaleApplication 返回转卖工作台全部 HTTP 用例。
func (server *Server) resaleApplication() ResalePort {
	return server.applicationServiceSet().resale
}
