package adapter

import (
	"context"
	"errors"

	recoveryapp "xianyu-go/internal/application/recovery"
	"xianyu-go/internal/db"
)

// RecoveryAdminStoreAdapter 将 *db.RecoveryStore 适配为恢复后台应用服务的最小持久化端口。
type RecoveryAdminStoreAdapter struct {
	// store 是底层的恢复进度与回复账本仓储。
	store *db.RecoveryStore
}

// 编译期断言确保适配器满足应用服务存储端口。
var _ recoveryapp.Store = (*RecoveryAdminStoreAdapter)(nil)

// NewRecoveryAdminStoreAdapter 构造恢复后台仓储适配器；store 为空时返回 nil。
func NewRecoveryAdminStoreAdapter(store *db.RecoveryStore) *RecoveryAdminStoreAdapter {
	if store == nil {
		return nil
	}
	return &RecoveryAdminStoreAdapter{store: store}
}

// AccountBelongsToUser 委托底层仓储完成非敏感账号归属存在性校验。
func (a *RecoveryAdminStoreAdapter) AccountBelongsToUser(ctx context.Context, userID int64, isAdmin bool, accountID string) (bool, error) {
	if a == nil || a.store == nil {
		return false, recoveryapp.ErrUnavailable
	}
	return a.store.AccountBelongsToUser(ctx, userID, isAdmin, accountID)
}

// ListOverviewForUser 读取可见账号恢复进度与账本汇总并转换为应用层模型。
func (a *RecoveryAdminStoreAdapter) ListOverviewForUser(ctx context.Context, userID int64, isAdmin bool, accountID string) ([]recoveryapp.AccountOverview, recoveryapp.LedgerSummary, error) {
	if a == nil || a.store == nil {
		return nil, recoveryapp.LedgerSummary{}, recoveryapp.ErrUnavailable
	}
	// rows 保存底层账号恢复行。
	// summary 保存底层账本汇总计数。
	rows, summary, err := a.store.ListOverviewForUser(ctx, userID, isAdmin, accountID)
	if err != nil {
		return nil, recoveryapp.LedgerSummary{}, err
	}
	// accounts 保存转换后的应用层账号概览列表。
	accounts := make([]recoveryapp.AccountOverview, 0, len(rows))
	// row 逐条映射非敏感账号恢复进度字段。
	for _, row := range rows {
		accounts = append(accounts, recoveryapp.AccountOverview{
			AccountID:                   row.CookieID,
			Remark:                      row.Remark,
			LastWSHealthyAtUnix:         row.LastWSHealthyAtUnix,
			LastMessageReconciledAtUnix: row.LastMessageReconciledAtUnix,
			LastOrderReconciledAtUnix:   row.LastOrderReconciledAtUnix,
			LastRecoveryAtUnix:          row.LastRecoveryAtUnix,
			LastRecoveryStatus:          row.LastRecoveryStatus,
			LastRecoveryReason:          row.LastRecoveryReason,
			LastMessageCursor:           row.LastMessageCursor,
			LastOrderCursor:             row.LastOrderCursor,
			UpdatedAtUnix:               row.UpdatedAtUnix,
			NeedsReviewCount:            row.NeedsReviewCount,
			FailedCount:                 row.FailedCount,
		})
	}
	return accounts, recoveryapp.LedgerSummary{
		Pending:     summary.Pending,
		Processing:  summary.Processing,
		Sending:     summary.Sending,
		Sent:        summary.Sent,
		Skipped:     summary.Skipped,
		Superseded:  summary.Superseded,
		Failed:      summary.Failed,
		Uncertain:   summary.Uncertain,
		NeedsReview: summary.NeedsReview,
		Total:       summary.Total,
	}, nil
}

// ListLedgerEntriesForUser 读取账本明细并映射为应用层模型。
func (a *RecoveryAdminStoreAdapter) ListLedgerEntriesForUser(ctx context.Context, userID int64, isAdmin bool, accountID, status string, limit int) ([]recoveryapp.LedgerEntry, error) {
	if a == nil || a.store == nil {
		return nil, recoveryapp.ErrUnavailable
	}
	// rows 保存底层账本明细列表。
	rows, err := a.store.ListLedgerEntriesForUser(ctx, userID, isAdmin, accountID, status, limit)
	if err != nil {
		return nil, err
	}
	// result 保存映射后的应用层账本条目。
	result := make([]recoveryapp.LedgerEntry, 0, len(rows))
	// row 逐条映射非敏感元数据字段。
	for _, row := range rows {
		result = append(result, toAppLedgerEntry(row))
	}
	return result, nil
}

// ResolveLedgerEntryForUser 执行条件更新并将底层哨兵错误映射为应用层语义错误。
func (a *RecoveryAdminStoreAdapter) ResolveLedgerEntryForUser(ctx context.Context, userID int64, isAdmin bool, entryID int64, nextStatus, errorKind string, nowUnix int64) (recoveryapp.LedgerEntry, error) {
	if a == nil || a.store == nil {
		return recoveryapp.LedgerEntry{}, recoveryapp.ErrUnavailable
	}
	// row 保存更新后的底层账本记录。
	row, err := a.store.ResolveLedgerEntryForUser(ctx, userID, isAdmin, entryID, nextStatus, errorKind, nowUnix)
	if err != nil {
		if errors.Is(err, db.ErrRecoveryEntryNotFound) {
			return recoveryapp.LedgerEntry{}, recoveryapp.ErrNotFound
		}
		if errors.Is(err, db.ErrRecoveryEntryConflict) {
			return recoveryapp.LedgerEntry{}, recoveryapp.ErrConflict
		}
		return recoveryapp.LedgerEntry{}, err
	}
	return toAppLedgerEntry(row), nil
}

// toAppLedgerEntry 将数据库账本记录转换为不含敏感内容的应用层模型。
func toAppLedgerEntry(row db.ReplyLedgerEntry) recoveryapp.LedgerEntry {
	return recoveryapp.LedgerEntry{
		ID:              row.ID,
		AccountID:       row.CookieID,
		ChatID:          row.ChatID,
		MessageKey:      row.MessageKey,
		ItemID:          row.ItemID,
		SenderID:        row.SenderID,
		MessageSentAtMs: row.MessageSentAtMs,
		Source:          row.Source,
		Status:          row.Status,
		BatchKey:        row.BatchKey,
		AttemptCount:    row.AttemptCount,
		ErrorKind:       row.ErrorKind,
		CreatedAtUnix:   row.CreatedAtUnix,
		UpdatedAtUnix:   row.UpdatedAtUnix,
	}
}

// 编译期断言确保 *RecoveryCoordinator 满足应用层可选触发端口。
var _ recoveryapp.Triggerer = (*RecoveryCoordinator)(nil)
