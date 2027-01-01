package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const (
	// defaultLedgerListLimit 是待核对账本列表未指定条数时的默认上限。
	defaultLedgerListLimit = 50
	// maxLedgerListLimit 是待核对账本列表允许的单次查询硬上限。
	maxLedgerListLimit = 200
)

// ErrRecoveryEntryNotFound 表示目标账本记录不存在或调用方无权访问该记录所属账号。
var ErrRecoveryEntryNotFound = errors.New("账本记录不存在")

// ErrRecoveryEntryConflict 表示目标账本记录当前状态不允许执行所请求的人工核对动作。
var ErrRecoveryEntryConflict = errors.New("账本记录状态已变化，无法执行该核对动作")

// AccountRecoveryOverviewRow 是非敏感的账号恢复进度与异常账本聚合行，绝不读取 Cookie 或密码。
type AccountRecoveryOverviewRow struct {
	// CookieID 是账号标识。
	CookieID string
	// Remark 是账号备注名。
	Remark string
	// LastWSHealthyAtUnix 是最近一次确认 WebSocket 健康的 Unix 秒时间戳。
	LastWSHealthyAtUnix int64
	// LastMessageReconciledAtUnix 是最近一次消息补偿完成对账的 Unix 秒时间戳。
	LastMessageReconciledAtUnix int64
	// LastOrderReconciledAtUnix 是最近一次订单增量补偿完成对账的 Unix 秒时间戳。
	LastOrderReconciledAtUnix int64
	// LastRecoveryAtUnix 是最近一次恢复扫描执行的 Unix 秒时间戳。
	LastRecoveryAtUnix int64
	// LastRecoveryStatus 是最近恢复状态分类。
	LastRecoveryStatus string
	// LastRecoveryReason 是脱敏后的最近恢复说明。
	LastRecoveryReason string
	// LastMessageCursor 是可选的最近消息分页游标。
	LastMessageCursor int64
	// LastOrderCursor 是可选的最近订单分页游标。
	LastOrderCursor string
	// UpdatedAtUnix 是恢复进度记录最后更新的 Unix 秒时间戳。
	UpdatedAtUnix int64
	// NeedsReviewCount 是该账号当前需要重点核对的记录数（uncertain + needs_review + sending）。
	NeedsReviewCount int64
	// FailedCount 是该账号当前可重试的失败记录数。
	FailedCount int64
}

// ReplyLedgerStatusSummary 按状态汇总入站消息业务处理账本计数。
type ReplyLedgerStatusSummary struct {
	// Pending 是等待领取的记录数。
	Pending int64
	// Processing 是正在处理中的记录数。
	Processing int64
	// Sending 是已过门禁处于发送中的记录数。
	Sending int64
	// Sent 是已确认发送完成的记录数。
	Sent int64
	// Skipped 是已跳过无需回复的记录数。
	Skipped int64
	// Superseded 是被更新消息或人工回复替代的记录数。
	Superseded int64
	// Failed 是明确未发送失败、允许受控重试的记录数。
	Failed int64
	// Uncertain 是发送结果不确定、禁止自动重放的记录数。
	Uncertain int64
	// NeedsReview 是需人工介入处理的记录数。
	NeedsReview int64
	// Total 是汇总覆盖的全部账本记录总数。
	Total int64
}

// AccountBelongsToUser 使用非敏感主键存在性查询验证账号是否属于指定用户（管理员不受归属限制）。
func (r *RecoveryStore) AccountBelongsToUser(ctx context.Context, userID int64, isAdmin bool, cookieID string) (bool, error) {
	if r == nil || r.DB == nil {
		return false, errors.New("恢复进度仓储未初始化")
	}
	// normalizedID 是去除首尾空白后的账号标识。
	normalizedID := strings.TrimSpace(cookieID)
	if normalizedID == "" {
		return false, nil
	}
	// query 是只读存在性查询语句。
	query := `SELECT 1 FROM cookies WHERE id = ?`
	// args 保存绑定参数。
	args := []any{normalizedID}
	if !isAdmin {
		query += ` AND user_id = ?`
		args = append(args, userID)
	}
	// exists 接收占位返回值。
	var exists int
	// scanErr 保存单行查询结果。
	scanErr := r.DB.QueryRowContext(ctx, r.rebind(query), args...).Scan(&exists)
	if errors.Is(scanErr, sql.ErrNoRows) {
		return false, nil
	}
	if scanErr != nil {
		return false, fmt.Errorf("校验账号归属失败: %w", scanErr)
	}
	return true, nil
}

// ListOverviewForUser 返回用户可见账号的恢复进度列表及账本状态计数汇总，绝不读取敏感凭据。
func (r *RecoveryStore) ListOverviewForUser(ctx context.Context, userID int64, isAdmin bool, filterCookieID string) ([]AccountRecoveryOverviewRow, ReplyLedgerStatusSummary, error) {
	if r == nil || r.DB == nil {
		return nil, ReplyLedgerStatusSummary{}, errors.New("恢复进度仓储未初始化")
	}
	// normalizedFilter 是可选的账号筛选条件。
	normalizedFilter := strings.TrimSpace(filterCookieID)
	// accounts、accountsErr 查询可见账号及恢复状态快照。
	accounts, accountsErr := r.queryOverviewAccounts(ctx, userID, isAdmin, normalizedFilter)
	if accountsErr != nil {
		return nil, ReplyLedgerStatusSummary{}, accountsErr
	}
	// summary、perAccount、summaryErr 按账号与状态聚合账本数量。
	summary, perAccount, summaryErr := r.queryLedgerCounts(ctx, userID, isAdmin, normalizedFilter)
	if summaryErr != nil {
		return nil, ReplyLedgerStatusSummary{}, summaryErr
	}
	// index 遍历账号行回填异常计数。
	for index := range accounts {
		// counts 是当前账号对应的异常状态统计。
		if counts, ok := perAccount[accounts[index].CookieID]; ok {
			accounts[index].NeedsReviewCount = counts.needsReview
			accounts[index].FailedCount = counts.failed
		}
	}
	return accounts, summary, nil
}

// accountAnomalyCounts 暂存单个账号的待核对与失败记录计数。
type accountAnomalyCounts struct {
	// needsReview 是 uncertain + needs_review + sending 计数之和。
	needsReview int64
	// failed 是 failed 状态计数。
	failed int64
}

// queryOverviewAccounts 查询用户可见账号及其非敏感恢复进度行。
func (r *RecoveryStore) queryOverviewAccounts(ctx context.Context, userID int64, isAdmin bool, filterCookieID string) ([]AccountRecoveryOverviewRow, error) {
	// query 使用 LEFT JOIN 确保尚未触发过恢复扫描的账号也能在列表中展示。
	query := `SELECT c.id, COALESCE(c.remark, ''),
		COALESCE(s.last_ws_healthy_at_unix, 0),
		COALESCE(s.last_message_reconciled_at_unix, 0),
		COALESCE(s.last_order_reconciled_at_unix, 0),
		COALESCE(s.last_recovery_at_unix, 0),
		COALESCE(s.last_recovery_status, ''),
		COALESCE(s.last_recovery_reason, ''),
		COALESCE(s.last_message_cursor, 0),
		COALESCE(s.last_order_cursor, ''),
		COALESCE(s.updated_at_unix, 0)
		FROM cookies c
		LEFT JOIN account_recovery_states s ON s.cookie_id = c.id
		WHERE 1 = 1`
	// args 保存动态查询绑定参数。
	args := make([]any, 0, 2)
	if !isAdmin {
		query += ` AND c.user_id = ?`
		args = append(args, userID)
	}
	if filterCookieID != "" {
		query += ` AND c.id = ?`
		args = append(args, filterCookieID)
	}
	query += ` ORDER BY COALESCE(s.last_recovery_at_unix, 0) DESC, c.id ASC`
	// rows、queryErr 执行查询。
	rows, queryErr := r.DB.QueryContext(ctx, r.rebind(query), args...)
	if queryErr != nil {
		return nil, fmt.Errorf("查询账号恢复进度列表失败: %w", queryErr)
	}
	defer func() { _ = rows.Close() }()
	// result 保存扫描后的全部账号恢复行。
	result := make([]AccountRecoveryOverviewRow, 0)
	for rows.Next() {
		// row 保存当前账号的恢复状态。
		var row AccountRecoveryOverviewRow
		// scanErr 保存单行扫描错误。
		scanErr := rows.Scan(
			&row.CookieID, &row.Remark,
			&row.LastWSHealthyAtUnix, &row.LastMessageReconciledAtUnix, &row.LastOrderReconciledAtUnix,
			&row.LastRecoveryAtUnix, &row.LastRecoveryStatus, &row.LastRecoveryReason,
			&row.LastMessageCursor, &row.LastOrderCursor, &row.UpdatedAtUnix,
		)
		if scanErr != nil {
			return nil, fmt.Errorf("扫描账号恢复进度失败: %w", scanErr)
		}
		result = append(result, row)
	}
	// rowsErr 保存游标遍历错误。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, fmt.Errorf("遍历账号恢复进度失败: %w", rowsErr)
	}
	return result, nil
}

// queryLedgerCounts 按账号与状态一次性聚合可见账本计数，避免 N+1 查询。
func (r *RecoveryStore) queryLedgerCounts(ctx context.Context, userID int64, isAdmin bool, filterCookieID string) (ReplyLedgerStatusSummary, map[string]accountAnomalyCounts, error) {
	// query 仅关联 cookies.id 与 cookies.user_id 做归属过滤。
	query := `SELECT l.cookie_id, l.status, COUNT(*)
		FROM incoming_reply_ledger l
		INNER JOIN cookies c ON c.id = l.cookie_id
		WHERE 1 = 1`
	// args 保存动态参数。
	args := make([]any, 0, 2)
	if !isAdmin {
		query += ` AND c.user_id = ?`
		args = append(args, userID)
	}
	if filterCookieID != "" {
		query += ` AND l.cookie_id = ?`
		args = append(args, filterCookieID)
	}
	query += ` GROUP BY l.cookie_id, l.status`
	// rows、queryErr 执行分组计数查询。
	rows, queryErr := r.DB.QueryContext(ctx, r.rebind(query), args...)
	if queryErr != nil {
		return ReplyLedgerStatusSummary{}, nil, fmt.Errorf("汇总回复账本状态失败: %w", queryErr)
	}
	defer func() { _ = rows.Close() }()
	// summary 累计总体各状态数量。
	var summary ReplyLedgerStatusSummary
	// perAccount 保存每个账号的待核对与失败计数。
	perAccount := make(map[string]accountAnomalyCounts)
	for rows.Next() {
		// cookieID 保存当前分组账号标识。
		var cookieID string
		// status 保存当前分组状态值。
		var status string
		// count 保存当前分组行数。
		var count int64
		// scanErr 保存单行扫描错误。
		if scanErr := rows.Scan(&cookieID, &status, &count); scanErr != nil {
			return ReplyLedgerStatusSummary{}, nil, fmt.Errorf("扫描回复账本汇总失败: %w", scanErr)
		}
		summary.Total += count
		// anomaly 暂存当前账号的异常计数副本。
		anomaly := perAccount[cookieID]
		switch status {
		case ReplyLedgerStatusPending:
			summary.Pending += count
		case ReplyLedgerStatusProcessing:
			summary.Processing += count
		case ReplyLedgerStatusSending:
			summary.Sending += count
			anomaly.needsReview += count
		case ReplyLedgerStatusSent:
			summary.Sent += count
		case ReplyLedgerStatusSkipped:
			summary.Skipped += count
		case ReplyLedgerStatusSuperseded:
			summary.Superseded += count
		case ReplyLedgerStatusFailed:
			summary.Failed += count
			anomaly.failed += count
		case ReplyLedgerStatusUncertain:
			summary.Uncertain += count
			anomaly.needsReview += count
		case ReplyLedgerStatusNeedsReview:
			summary.NeedsReview += count
			anomaly.needsReview += count
		}
		perAccount[cookieID] = anomaly
	}
	// rowsErr 保存游标迭代错误。
	if rowsErr := rows.Err(); rowsErr != nil {
		return ReplyLedgerStatusSummary{}, nil, fmt.Errorf("遍历回复账本汇总失败: %w", rowsErr)
	}
	return summary, perAccount, nil
}

// ListLedgerEntriesForUser 限量查询用户可见的恢复账本明细；statusFilter 为空或 attention 时返回需关注状态集合。
func (r *RecoveryStore) ListLedgerEntriesForUser(ctx context.Context, userID int64, isAdmin bool, cookieID, statusFilter string, limit int) ([]ReplyLedgerEntry, error) {
	if r == nil || r.DB == nil {
		return nil, errors.New("恢复进度仓储未初始化")
	}
	// effectiveLimit 将条数限制在安全范围内。
	effectiveLimit := limit
	if effectiveLimit <= 0 {
		effectiveLimit = defaultLedgerListLimit
	}
	if effectiveLimit > maxLedgerListLimit {
		effectiveLimit = maxLedgerListLimit
	}
	// normalizedCookie 是可选账号过滤值。
	normalizedCookie := strings.TrimSpace(cookieID)
	// normalizedStatus 是可选状态过滤值。
	normalizedStatus := strings.TrimSpace(statusFilter)
	// query 仅读取非敏感元数据，不涉及消息正文。
	query := `SELECT l.id, l.cookie_id, l.chat_id, l.message_key, l.item_id, l.sender_id,
		l.message_sent_at_ms, l.source, l.status, l.batch_key, l.attempt_count, l.error_kind,
		l.created_at_unix, l.updated_at_unix
		FROM incoming_reply_ledger l
		INNER JOIN cookies c ON c.id = l.cookie_id
		WHERE 1 = 1`
	// args 保存动态查询绑定参数。
	args := make([]any, 0, 6)
	if !isAdmin {
		query += ` AND c.user_id = ?`
		args = append(args, userID)
	}
	if normalizedCookie != "" {
		query += ` AND l.cookie_id = ?`
		args = append(args, normalizedCookie)
	}
	switch normalizedStatus {
	case "", "attention":
		query += ` AND l.status IN (?, ?, ?, ?)`
		args = append(args, ReplyLedgerStatusUncertain, ReplyLedgerStatusNeedsReview, ReplyLedgerStatusSending, ReplyLedgerStatusFailed)
	case "all":
		// 不附加状态过滤条件。
	default:
		query += ` AND l.status = ?`
		args = append(args, normalizedStatus)
	}
	query += ` ORDER BY l.updated_at_unix DESC, l.id DESC LIMIT ?`
	args = append(args, effectiveLimit)
	// rows、queryErr 执行明细查询。
	rows, queryErr := r.DB.QueryContext(ctx, r.rebind(query), args...)
	if queryErr != nil {
		return nil, fmt.Errorf("查询回复账本明细失败: %w", queryErr)
	}
	defer func() { _ = rows.Close() }()
	// entries 保存返回结果切片。
	entries := make([]ReplyLedgerEntry, 0)
	for rows.Next() {
		// entry 保存当前账本记录。
		var entry ReplyLedgerEntry
		// scanErr 保存单行扫描错误。
		scanErr := rows.Scan(
			&entry.ID, &entry.CookieID, &entry.ChatID, &entry.MessageKey, &entry.ItemID, &entry.SenderID,
			&entry.MessageSentAtMs, &entry.Source, &entry.Status, &entry.BatchKey, &entry.AttemptCount, &entry.ErrorKind,
			&entry.CreatedAtUnix, &entry.UpdatedAtUnix,
		)
		if scanErr != nil {
			return nil, fmt.Errorf("扫描回复账本明细失败: %w", scanErr)
		}
		entries = append(entries, entry)
	}
	// rowsErr 保存游标遍历错误。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, fmt.Errorf("遍历回复账本明细失败: %w", rowsErr)
	}
	return entries, nil
}

// ResolveLedgerEntryForUser 将处于待核对/异常状态的账本记录原子更新为人工核对结论。
// 通过条件更新保证并发核对不会覆盖已被发送或已收口的终态记录。
func (r *RecoveryStore) ResolveLedgerEntryForUser(ctx context.Context, userID int64, isAdmin bool, entryID int64, nextStatus, errorKind string, nowUnix int64) (ReplyLedgerEntry, error) {
	if r == nil || r.DB == nil {
		return ReplyLedgerEntry{}, errors.New("恢复进度仓储未初始化")
	}
	if entryID <= 0 {
		return ReplyLedgerEntry{}, ErrRecoveryEntryNotFound
	}
	// existing、getErr 先校验记录存在性与账号归属权限。
	existing, getErr := r.getLedgerEntryForUser(ctx, userID, isAdmin, entryID)
	if getErr != nil {
		return ReplyLedgerEntry{}, getErr
	}
	if !isResolvableLedgerStatus(existing.Status) {
		return ReplyLedgerEntry{}, ErrRecoveryEntryConflict
	}
	// updateSQL 使用状态白名单做条件更新，避免并发竞态覆盖终态。
	updateSQL := r.rebind(`UPDATE incoming_reply_ledger
		SET status = ?, error_kind = ?, updated_at_unix = ?
		WHERE id = ? AND status IN (?, ?, ?, ?)`)
	// result、execErr 执行条件更新。
	result, execErr := r.DB.ExecContext(ctx, updateSQL,
		nextStatus, errorKind, nowUnix, entryID,
		ReplyLedgerStatusUncertain, ReplyLedgerStatusNeedsReview, ReplyLedgerStatusSending, ReplyLedgerStatusFailed,
	)
	if execErr != nil {
		return ReplyLedgerEntry{}, fmt.Errorf("更新账本核对状态失败: %w", execErr)
	}
	// affected、affectedErr 检查是否确实命中了可核对行。
	affected, affectedErr := result.RowsAffected()
	if affectedErr != nil {
		return ReplyLedgerEntry{}, fmt.Errorf("读取账本更新行数失败: %w", affectedErr)
	}
	if affected == 0 {
		return ReplyLedgerEntry{}, ErrRecoveryEntryConflict
	}
	existing.Status = nextStatus
	existing.ErrorKind = errorKind
	existing.UpdatedAtUnix = nowUnix
	return existing, nil
}

// getLedgerEntryForUser 按主键与账号归属读取单条账本记录。
func (r *RecoveryStore) getLedgerEntryForUser(ctx context.Context, userID int64, isAdmin bool, entryID int64) (ReplyLedgerEntry, error) {
	// query 关联 cookies 仅校验归属用户。
	query := `SELECT l.id, l.cookie_id, l.chat_id, l.message_key, l.item_id, l.sender_id,
		l.message_sent_at_ms, l.source, l.status, l.batch_key, l.attempt_count, l.error_kind,
		l.created_at_unix, l.updated_at_unix
		FROM incoming_reply_ledger l
		INNER JOIN cookies c ON c.id = l.cookie_id
		WHERE l.id = ?`
	// args 保存绑定参数。
	args := []any{entryID}
	if !isAdmin {
		query += ` AND c.user_id = ?`
		args = append(args, userID)
	}
	// entry 接收扫描结果。
	var entry ReplyLedgerEntry
	// scanErr 保存单行扫描错误。
	scanErr := r.DB.QueryRowContext(ctx, r.rebind(query), args...).Scan(
		&entry.ID, &entry.CookieID, &entry.ChatID, &entry.MessageKey, &entry.ItemID, &entry.SenderID,
		&entry.MessageSentAtMs, &entry.Source, &entry.Status, &entry.BatchKey, &entry.AttemptCount, &entry.ErrorKind,
		&entry.CreatedAtUnix, &entry.UpdatedAtUnix,
	)
	if errors.Is(scanErr, sql.ErrNoRows) {
		return ReplyLedgerEntry{}, ErrRecoveryEntryNotFound
	}
	if scanErr != nil {
		return ReplyLedgerEntry{}, fmt.Errorf("读取账本记录失败: %w", scanErr)
	}
	return entry, nil
}

// isResolvableLedgerStatus 判断账本状态是否允许由人工核对界面直接收口。
func isResolvableLedgerStatus(status string) bool {
	switch status {
	case ReplyLedgerStatusUncertain, ReplyLedgerStatusNeedsReview, ReplyLedgerStatusSending, ReplyLedgerStatusFailed:
		return true
	default:
		return false
	}
}
