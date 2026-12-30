package composition

import (
	"log/slog"

	"xianyu-go/internal/adapter"
	resaleapp "xianyu-go/internal/application/resale"
)

// buildResaleReconcileServices 装配自动成交/退货对账与草稿生效价汇总服务，并在装配成功后安装订单提交后观测钩子。
// dependencies 是进程组合根依赖；services 是正在填充的应用服务集合。
// 对账与汇总均为可选本地增强：依赖缺失或构造失败只记 Warn 并保持对应字段为 nil（HTTP 落 500），绝不阻断进程启动。
// 订单提交后观测钩子只在 ReconcileService 构造成功时安装一次，且纯本地读写、零平台请求。
func buildResaleReconcileServices(dependencies Dependencies, services *Services) {
	// logger 记录可降级装配失败原因；组合根未显式注入日志器时退回进程默认日志器。
	logger := dependencies.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if services == nil || dependencies.ResaleDependencies == nil {
		logger.Warn("自动成交对账与生效价汇总跳过装配：缺少服务容器或转卖依赖入口")
		return
	}
	// reconcileRepo 同时承载对账待办、在售采购单查询、开关 KV 与生效价汇总四类本地仓储能力。
	reconcileRepo := dependencies.ResaleDependencies.NewResaleReconcileRepository()
	// saleRepo 提供订单候选、既有销售单查询以及自动入账所需的销售单仓储能力。
	saleRepo := dependencies.ResaleDependencies.NewResaleSaleRepository()
	// purchaseRepo 提供既有成交登记用例读取采购单所需的仓储能力。
	purchaseRepo := dependencies.ResaleDependencies.NewResaleRepository()
	// writeUoW 提供成交登记与采购单状态更新的跨仓储原子事务边界。
	writeUoW := dependencies.ResaleDependencies.NewResaleWriteUnitOfWork()
	if reconcileRepo == nil || saleRepo == nil || purchaseRepo == nil || writeUoW == nil {
		logger.Warn("自动成交对账跳过装配：本地仓储适配器缺失")
		return
	}
	// sales 复用既有 RegisterSale 规则与校验逻辑的成交登记服务；绝不绕过业务门禁直接写销售表。
	sales, salesErr := resaleapp.NewSaleService(saleRepo, purchaseRepo, writeUoW)
	if salesErr != nil {
		logger.Warn("自动成交对账跳过装配：成交登记服务构造失败", "error", salesErr)
		return
	}
	// reconcile 是无内部可变状态的自动对账应用服务，同时满足传输层 ResaleReconcilePort。
	reconcile, reconcileErr := resaleapp.NewReconcileService(
		reconcileRepo, saleRepo, reconcileRepo, reconcileRepo, sales,
		adapter.NewResaleReconcileNotifier(dependencies.Notifier), nil, logger,
	)
	if reconcileErr != nil {
		logger.Warn("自动成交对账跳过装配：对账服务构造失败", "error", reconcileErr)
		return
	}
	services.resaleReconcile = reconcile

	// summary 汇总草稿最近一次确认生效价与改价次数；它的失败不影响已装配成功的自动对账能力。
	summary, summaryErr := resaleapp.NewDraftPricingSummaryService(reconcileRepo)
	if summaryErr != nil {
		logger.Warn("草稿生效价汇总降级为未装配：汇总服务构造失败", "error", summaryErr)
	} else {
		services.draftPricingSummary = summary
	}

	// 仅在启动期绑定一次共享 Orders 仓储的 AfterCommit 回调；回调内部按账号解析归属用户并默认关闭跳过。
	dependencies.ResaleDependencies.InstallOrderStatusObserver(reconcile.ObserveCommittedOrders)
}
