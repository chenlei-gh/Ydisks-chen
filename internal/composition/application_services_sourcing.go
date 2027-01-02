package composition

import (
	"context"
	"log/slog"

	sourcingapp "xianyu-go/internal/application/sourcing"
)

// ResaleSourcingPort 是组合层向传输层投影的货源导入与直发映射窄端口。
type ResaleSourcingPort interface {
	// ListProviders 返回系统预留的货源平台清单。
	ListProviders() []sourcingapp.ProviderDescriptor
	// CreateOffer 手动或半自动导入一条货源商品。
	CreateOffer(ctx context.Context, userID int64, in sourcingapp.CreateOfferInput) (sourcingapp.Offer, error)
	// GetOffer 按用户隔离查询单条货源商品。
	GetOffer(ctx context.Context, userID, offerID int64) (sourcingapp.Offer, error)
	// ListOffers 按用户查询货源商品列表。
	ListOffers(ctx context.Context, userID int64, platform, status string, limit int) ([]sourcingapp.Offer, error)
	// UpdateOffer 按用户隔离更新货源商品。
	UpdateOffer(ctx context.Context, userID, offerID int64, in sourcingapp.UpdateOfferInput) (sourcingapp.Offer, error)
	// BindListing 将货源绑定到用户的闲鱼商品直发映射。
	BindListing(ctx context.Context, userID, offerID int64, in sourcingapp.BindListingInput) (sourcingapp.DropshipListing, error)
	// ListDropshipListings 按用户列出直发商品映射。
	ListDropshipListings(ctx context.Context, userID, offerID int64, limit int) ([]sourcingapp.DropshipListing, error)
}

// ResaleDropshipPort 是组合层向传输层投影的直发待采购队列窄端口。
type ResaleDropshipPort interface {
	// SyncPendingOrders 从本地订单幂等同步命中启用直发映射的 pending_ship 订单。
	SyncPendingOrders(ctx context.Context, userID int64, limit int) (sourcingapp.DropshipSyncResult, error)
	// ListTasksMasked 按用户返回收件信息脱敏后的直发任务列表。
	ListTasksMasked(ctx context.Context, userID int64, status string, limit int) ([]sourcingapp.MaskedDropshipTaskView, error)
	// GetTaskDetail 校验归属后返回完整收件信息并触发审计记录。
	GetTaskDetail(ctx context.Context, userID, taskID int64) (sourcingapp.DropshipTaskDetailView, error)
	// RegisterUpstreamOrder 人工登记上游采购单号并推进任务状态。
	RegisterUpstreamOrder(ctx context.Context, userID, taskID int64, upstreamOrderID, note string) (sourcingapp.MaskedDropshipTaskView, error)
	// ReviewTask 人工切换任务到 needs_review、cancelled 或恢复 pending_purchase。
	ReviewTask(ctx context.Context, userID, taskID int64, targetStatus, reason string) (sourcingapp.MaskedDropshipTaskView, error)
}

// buildResaleSourcingServices 装配货源导入与直发待采购队列服务。
// 依赖缺失时记 Warn 并保持端口为 nil（不阻断主服务启动，相关路由返回 500）。
func buildResaleSourcingServices(dependencies Dependencies, services *Services) {
	// logger 保存组合根日志器。
	logger := dependencies.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if services == nil || dependencies.ResaleDependencies == nil {
		logger.Warn("多货源与直发队列跳过装配：缺少服务容器或转卖依赖入口")
		return
	}
	// repo 同时实现货源、直发任务、账号归属校验与详情审计四个窄端口。
	repo := dependencies.ResaleDependencies.NewResaleSourcingRepository(logger)
	if repo == nil {
		logger.Warn("多货源与直发队列跳过装配：本地仓储适配器缺失")
		return
	}
	services.resaleSourcing = sourcingapp.NewSourcingService(repo, repo, nil)
	services.resaleDropship = sourcingapp.NewDropshipService(repo, repo, nil)
}
