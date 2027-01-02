package server

import (
	"github.com/go-chi/chi/v5"

	"xianyu-go/internal/auth"
)

// mountVersionedResaleRoutes 挂载转卖工作台的 `/api/v1/resale` 入口。
// 除行情搜索外的入口都只读写本地数据；行情搜索每次请求最多对应一次平台请求，且账号归属在 handler 内先于应用层校验。
func (s *Server) mountVersionedResaleRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(s.Auth.Middleware)
		r.Use(auth.RequireAuth)

		r.Get("/api/v1/resale/purchases", s.listResalePurchases)
		r.Post("/api/v1/resale/purchases", s.createResalePurchase)
		r.Get("/api/v1/resale/purchases/{purchase_id}", s.getResalePurchase)
		r.Put("/api/v1/resale/purchases/{purchase_id}", s.updateResalePurchase)
		r.Delete("/api/v1/resale/purchases/{purchase_id}", s.deleteResalePurchase)

		r.Get("/api/v1/resale/cost-settings", s.getResaleCostSettings)
		r.Put("/api/v1/resale/cost-settings", s.saveResaleCostSettings)

		r.Post("/api/v1/resale/market/searches", s.searchResaleMarket)
		r.Get("/api/v1/resale/market/samples", s.listResaleMarketSamples)
		// 行情去噪校准：只读已落库样本给出逐条保留/剔除结论与保守区间，零平台请求、不落库。
		r.Post("/api/v1/resale/market/samples/denoise", s.denoiseResaleMarketSamples)
		// 样本 → 选品池：把一条已落库样本录入选品池，全程零平台请求。
		r.Post("/api/v1/resale/market/samples/{sample_id}/candidates", s.promoteResaleMarketSampleToCandidate)
		r.Get("/api/v1/resale/market/categories", s.listResaleMarketCategories)
		r.Get("/api/v1/resale/market/stats", s.getResaleMarketKeywordStats)
		r.Get("/api/v1/resale/market/category-stats", s.getResaleMarketCategoryStats)

		r.Post("/api/v1/resale/candidates", s.createResaleCandidate)
		r.Get("/api/v1/resale/candidates", s.listResaleCandidates)
		r.Get("/api/v1/resale/candidates/{candidate_id}", s.getResaleCandidate)
		r.Put("/api/v1/resale/candidates/{candidate_id}/decision", s.updateResaleCandidateDecision)
		// 回收底价：人工录入的残值，与行情中位价并列展示，全程零平台请求。
		r.Put("/api/v1/resale/candidates/{candidate_id}/resale-floor", s.updateResaleCandidateResaleFloor)
		r.Delete("/api/v1/resale/candidates/{candidate_id}", s.deleteResaleCandidate)
		r.Post("/api/v1/resale/candidates/{candidate_id}/screen", s.screenResaleCandidate)
		// 批量筛选：响应带候选主键，重排后仍能对应回具体候选；全程本地计算，零平台请求。
		r.Post("/api/v1/resale/candidates/screen-batch", s.screenBatchResaleCandidates)
		// 候选 → 采购单：按候选解析结果预填并建单，全程零平台请求。
		r.Post("/api/v1/resale/candidates/{candidate_id}/purchases", s.createResalePurchaseFromCandidate)

		// 验货记录：追加式事实记录，因此只有列表、最新一条与追加三个入口，没有更新与删除。
		r.Get("/api/v1/resale/purchases/{purchase_id}/inspections", s.listResaleInspections)
		r.Get("/api/v1/resale/purchases/{purchase_id}/inspections/latest", s.getLatestResaleInspection)
		r.Post("/api/v1/resale/purchases/{purchase_id}/inspections", s.addResaleInspection)
		// 验货视觉预填：只返回建议，不写库、不改验货门禁；真正的结论仍由使用者提交 AddInspection。
		r.Post("/api/v1/resale/purchases/{purchase_id}/inspections/prefill-vision", s.prefillResaleInspectionVision)

		// 上架草稿：草稿本身不发起平台请求，只有 publish 与 delist 会各自发起一次平台请求。
		r.Get("/api/v1/resale/drafts", s.listResaleDrafts)
		r.Post("/api/v1/resale/purchases/{purchase_id}/drafts", s.createResaleDraft)
		// 草稿生效价汇总：静态路由必须注册在 /drafts/{draft_id} 之前，避免被路径参数吞掉；只读本地改价审计。
		r.Get("/api/v1/resale/drafts/pricing-summary", s.getResaleDraftPricingSummary)
		r.Get("/api/v1/resale/drafts/{draft_id}", s.getResaleDraft)
		r.Put("/api/v1/resale/drafts/{draft_id}", s.updateResaleDraft)
		r.Delete("/api/v1/resale/drafts/{draft_id}", s.deleteResaleDraft)
		r.Post("/api/v1/resale/drafts/{draft_id}/publish", s.publishResaleDraft)
		r.Post("/api/v1/resale/drafts/{draft_id}/delist", s.delistResaleDraft)

		// 成交登记：候选与成交金额全部由服务端从本地订单事实读取，请求体只接收订单标识与成交时间。
		r.Get("/api/v1/resale/purchases/{purchase_id}/sale-candidates", s.listResaleSaleCandidates)
		r.Post("/api/v1/resale/purchases/{purchase_id}/sales", s.registerResaleSale)
		r.Get("/api/v1/resale/sales", s.listResaleSales)

		// 毛利看板与压货提醒：只读本地事实，不发起任何平台请求，也不调用任何改价接口。
		r.Get("/api/v1/resale/profits/summary", s.summarizeResaleProfits)
		r.Get("/api/v1/resale/pressures", s.listResalePressures)

		// 退货对账：追加式事实记录，因此只有列表与追加两个入口，没有更新与删除。
		r.Get("/api/v1/resale/purchases/{purchase_id}/returns", s.listResaleReturns)
		r.Post("/api/v1/resale/purchases/{purchase_id}/returns", s.addResaleReturn)

		// 受控在售改价：单件改价必须由使用者显式触发并二次确认，一次调用在平台层恰好对应
		// 「读快照 → 写编辑 → 回读确认」三次请求；本路由组刻意不提供批量或按列表改价的入口。
		r.Post("/api/v1/resale/drafts/{draft_id}/reprice", s.repriceResaleDraft)
		// 改价审计：追加式事实记录，因此只有列表入口，没有更新与删除。
		r.Get("/api/v1/resale/reprice-events", s.listResaleRepriceEvents)

		// 老商品接入：把一件已在售的存量商品纳管进转卖工作台，全程零平台请求。
		// 接入会立刻改变发货门禁对该商品全部订单的判定，因此必须由使用者显式确认发货行为变更。
		r.Post("/api/v1/resale/listed-items/adoptions", s.adoptResaleListedItem)
		// 老商品改价：单件改价必须由使用者显式触发并二次确认；一次调用在平台层最多对应
		// 「读快照 → 写编辑 → 回读确认」三次请求，与草稿改价共用同一套频率配额与熔断状态。
		// 本路由组刻意不提供批量或按列表改价的入口。
		r.Post("/api/v1/resale/purchases/{purchase_id}/reprice", s.repriceResaleListedItem)

		// 三档定价建议：零平台请求、不改价、不落库；任何一档都不低于冻结底价。
		r.Post("/api/v1/resale/purchases/{purchase_id}/pricing-advice", s.adviseResalePricing)
		// 面单 OCR：只回填表单草稿，不读写订单、不改发货门禁、不自动确认发货。
		r.Post("/api/v1/resale/shipping-labels/ocr", s.recognizeResaleShippingLabel)

		// 自动成交与退款对账：全部只读写本地数据库与 user_settings，默认关闭，绝不发起平台请求。
		r.Get("/api/v1/resale/reconcile/settings", s.getResaleReconcileSettings)
		r.Put("/api/v1/resale/reconcile/settings", s.putResaleReconcileSettings)
		r.Get("/api/v1/resale/reconcile/cases", s.listResaleReconcileCases)
		r.Put("/api/v1/resale/reconcile/cases/{case_id}/status", s.putResaleReconcileCaseStatus)

		// 滞销调价/换题参谋与白名单托管降价：参谋只读本地事实并返回文案建议（不提供换题写回路由）；
		// 托管单轮只在用户手动触发时执行且单轮最多推进一件商品，熔断只能由人工显式确认复位。
		r.Get("/api/v1/resale/managed-reprice/settings", s.getResaleManagedRepriceSettings)
		r.Put("/api/v1/resale/managed-reprice/settings", s.putResaleManagedRepriceSettings)
		r.Get("/api/v1/resale/managed-reprice/policies", s.listResaleManagedPolicies)
		r.Put("/api/v1/resale/managed-reprice/policies", s.upsertResaleManagedPolicy)
		r.Post("/api/v1/resale/managed-reprice/circuits/{cookie_id}/reset", s.resetResaleManagedCircuit)
		r.Post("/api/v1/resale/managed-reprice/run", s.runResaleManagedReprice)
		r.Post("/api/v1/resale/purchases/{purchase_id}/stale-advice", s.adviseResaleStaleLadder)
		r.Post("/api/v1/resale/purchases/{purchase_id}/copy-advice", s.adviseResaleCopy)

		// 每日经营简报与进阶只读模型：全部只读本地数据库事实与通知队列，零 MTOP/平台请求。
		// AI 点评仅在 preview(use_ai=true) 或 send 时按应用层单次上限尝试，失败自动回退确定性规则文案。
		r.Get("/api/v1/resale/daily-brief/settings", s.getResaleDailyBriefSettings)
		r.Put("/api/v1/resale/daily-brief/settings", s.putResaleDailyBriefSettings)
		r.Get("/api/v1/resale/daily-brief/runs", s.listResaleDailyBriefRuns)
		r.Post("/api/v1/resale/daily-brief/preview", s.previewResaleDailyBrief)
		r.Post("/api/v1/resale/daily-brief/send", s.sendResaleDailyBrief)
		r.Get("/api/v1/resale/advanced-models/snapshot", s.getResaleAdvancedModelsSnapshot)
		r.Get("/api/v1/resale/advanced-models/bocpd", s.getResaleAdvancedModelsBocpd)

		// 多货源手动/半自动导入与厂家直发待采购队列（Phase 1 + Phase 2 底座）：零爬虫、零自动下单、零平台请求。
		r.Get("/api/v1/resale/sourcing/providers", s.listResaleSourcingProviders)
		r.Get("/api/v1/resale/sourcing/offers", s.listResaleSourcingOffers)
		r.Post("/api/v1/resale/sourcing/offers", s.createResaleSourcingOffer)
		r.Get("/api/v1/resale/sourcing/offers/{offer_id}", s.getResaleSourcingOffer)
		r.Patch("/api/v1/resale/sourcing/offers/{offer_id}", s.patchResaleSourcingOffer)
		r.Post("/api/v1/resale/sourcing/offers/{offer_id}/bind-listing", s.bindResaleSourcingOfferListing)
		r.Get("/api/v1/resale/dropship/listings", s.listResaleDropshipListings)
		r.Get("/api/v1/resale/dropship/tasks", s.listResaleDropshipTasks)
		r.Post("/api/v1/resale/dropship/tasks/sync", s.syncResaleDropshipTasks)
		r.Get("/api/v1/resale/dropship/tasks/{task_id}", s.getResaleDropshipTaskDetail)
		r.Post("/api/v1/resale/dropship/tasks/{task_id}/upstream-order", s.registerResaleDropshipUpstreamOrder)
		r.Post("/api/v1/resale/dropship/tasks/{task_id}/review", s.reviewResaleDropshipTask)
	})
}
