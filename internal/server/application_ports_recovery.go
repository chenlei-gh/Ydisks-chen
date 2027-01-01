package server

import (
	"context"

	recoveryapp "xianyu-go/internal/application/recovery"
)

// RecoveryPort 定义恢复进度展示、账本人工核对与手动触发恢复扫描的传输层最小端口。
type RecoveryPort interface {
	// GetOverview 返回调用方可见账号的恢复进度列表及账本状态计数汇总。
	GetOverview(ctx context.Context, caller recoveryapp.Caller, accountID string) (recoveryapp.OverviewResult, error)
	// ListLedgerEntries 查询调用方可见的回复账本明细。
	ListLedgerEntries(ctx context.Context, caller recoveryapp.Caller, filter recoveryapp.LedgerFilter) ([]recoveryapp.LedgerEntry, error)
	// ResolveLedgerEntry 执行人工核对动作并返回更新后的账本记录。
	ResolveLedgerEntry(ctx context.Context, caller recoveryapp.Caller, entryID int64, action string) (recoveryapp.LedgerEntry, error)
	// TriggerAccountRecovery 按防重入与冷却规则触发单账号手动恢复扫描。
	TriggerAccountRecovery(ctx context.Context, caller recoveryapp.Caller, accountID string) (recoveryapp.TriggerResult, error)
}

// 编译期断言确认应用服务直接满足传输层恢复端口。
var _ RecoveryPort = (*recoveryapp.Service)(nil)
