package server

import (
	"context"

	sourcingapp "xianyu-go/internal/application/sourcing"
)

// ResaleSourcingPort 是 HTTP 层消费的多货源导入与直发商品映射窄端口。
type ResaleSourcingPort interface {
	// ListProviders 返回系统预留的货源平台清单。
	ListProviders() []sourcingapp.ProviderDescriptor
	// CreateOffer 导入一条货源商品。
	CreateOffer(ctx context.Context, userID int64, in sourcingapp.CreateOfferInput) (sourcingapp.Offer, error)
	// GetOffer 按用户隔离读取单条货源商品。
	GetOffer(ctx context.Context, userID, offerID int64) (sourcingapp.Offer, error)
	// ListOffers 按用户列出货源商品。
	ListOffers(ctx context.Context, userID int64, platform, status string, limit int) ([]sourcingapp.Offer, error)
	// UpdateOffer 按用户隔离更新货源商品。
	UpdateOffer(ctx context.Context, userID, offerID int64, in sourcingapp.UpdateOfferInput) (sourcingapp.Offer, error)
	// BindListing 绑定货源与闲鱼直发商品映射。
	BindListing(ctx context.Context, userID, offerID int64, in sourcingapp.BindListingInput) (sourcingapp.DropshipListing, error)
	// ListDropshipListings 按用户列出直发商品映射。
	ListDropshipListings(ctx context.Context, userID, offerID int64, limit int) ([]sourcingapp.DropshipListing, error)
}

// ResaleDropshipPort 是 HTTP 层消费的直发待采购队列窄端口。
type ResaleDropshipPort interface {
	// SyncPendingOrders 从本地订单幂等同步待采购直发任务。
	SyncPendingOrders(ctx context.Context, userID int64, limit int) (sourcingapp.DropshipSyncResult, error)
	// ListTasksMasked 按用户返回脱敏后的直发待采购任务列表。
	ListTasksMasked(ctx context.Context, userID int64, status string, limit int) ([]sourcingapp.MaskedDropshipTaskView, error)
	// GetTaskDetail 校验归属并返回完整收件信息（触发脱敏访问审计）。
	GetTaskDetail(ctx context.Context, userID, taskID int64) (sourcingapp.DropshipTaskDetailView, error)
	// RegisterUpstreamOrder 人工登记上游采购单号。
	RegisterUpstreamOrder(ctx context.Context, userID, taskID int64, upstreamOrderID, note string) (sourcingapp.MaskedDropshipTaskView, error)
	// ReviewTask 人工切换任务到 needs_review、cancelled 或恢复 pending_purchase。
	ReviewTask(ctx context.Context, userID, taskID int64, targetStatus, reason string) (sourcingapp.MaskedDropshipTaskView, error)
}
