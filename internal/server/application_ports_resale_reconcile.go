package server

import (
	"context"

	resaleapp "xianyu-go/internal/application/resale"
)

// ResaleReconcilePort 是 HTTP 层消费的对账开关与人工待办窄端口。
//
// 本端口独立于 ResalePort，不改动生产交付的 *resaleapp.ServiceSet；
// 允许为 nil：未装配时对应 handler 返回 500（纯本地能力未接入，非上游网关错误），不阻断 Server 启动。
type ResaleReconcilePort interface {
	// GetReconcileEnabled 读取指定用户的自动对账开关；未显式开启时返回 false，存储读取失败返回错误。
	GetReconcileEnabled(ctx context.Context, userID int64) (bool, error)
	// SetReconcileEnabled 写入指定用户的自动对账开关；只改设置，不回溯扫描历史订单。
	SetReconcileEnabled(ctx context.Context, userID int64, enabled bool) error
	// ListReconcileCases 按状态过滤（pending/resolved/dismissed/all，空串视为 pending）返回该用户待办，硬上限 200。
	ListReconcileCases(ctx context.Context, userID int64, statusFilter string) ([]resaleapp.ReconcileCase, error)
	// SetReconcileCaseStatus 将待办置为 resolved 或 dismissed；跨用户或不存在返回 ErrReconcileCaseNotFound。
	SetReconcileCaseStatus(ctx context.Context, userID, caseID int64, status string) (resaleapp.ReconcileCase, error)
}

// ResaleDraftPricingSummaryPort 是 HTTP 层消费的草稿生效价汇总窄端口。
// 允许为 nil：未装配时对应 handler 返回 500。
type ResaleDraftPricingSummaryPort interface {
	// ListDraftPricingSummaries 返回该用户有过 applied 或 uncertain 改价草稿的生效价与次数汇总。
	ListDraftPricingSummaries(ctx context.Context, userID int64) ([]resaleapp.DraftPricingSummary, error)
}
