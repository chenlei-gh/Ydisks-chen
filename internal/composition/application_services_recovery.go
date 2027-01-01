package composition

import (
	"context"

	recoveryapp "xianyu-go/internal/application/recovery"
)

// RecoveryPort 是组合层向 HTTP transport 投影的恢复进度与人工核对窄端口。
// 它只声明 transport 调用的四个方法，避免 composition 反向依赖 internal/server。
type RecoveryPort interface {
	// GetOverview 返回调用方可见账号的恢复进度列表及回复账本状态汇总。
	GetOverview(ctx context.Context, caller recoveryapp.Caller, accountID string) (recoveryapp.OverviewResult, error)
	// ListLedgerEntries 查询调用方可见的回复账本明细。
	ListLedgerEntries(ctx context.Context, caller recoveryapp.Caller, filter recoveryapp.LedgerFilter) ([]recoveryapp.LedgerEntry, error)
	// ResolveLedgerEntry 执行人工核对动作并返回更新后的账本记录。
	ResolveLedgerEntry(ctx context.Context, caller recoveryapp.Caller, entryID int64, action string) (recoveryapp.LedgerEntry, error)
	// TriggerAccountRecovery 按防重入与冷却保护触发单账号手动恢复扫描。
	TriggerAccountRecovery(ctx context.Context, caller recoveryapp.Caller, accountID string) (recoveryapp.TriggerResult, error)
}
