package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const (
	// ReplyLedgerStatusPending 表示消息已登记到处理账本，等待实时或补偿链路领取。
	ReplyLedgerStatusPending = "pending"
	// ReplyLedgerStatusProcessing 表示已有执行者原子领取该消息，正在进行上下文读取或模型/规则决策。
	ReplyLedgerStatusProcessing = "processing"
	// ReplyLedgerStatusSending 表示已通过发送前复核并即将调用平台发送，若在此处崩溃恢复时绝不得盲目重放。
	ReplyLedgerStatusSending = "sending"
	// ReplyLedgerStatusSent 表示回复已由平台确认发送完成。
	ReplyLedgerStatusSent = "sent"
	// ReplyLedgerStatusSkipped 表示经规则或风控校验无需回复（例如人工接管、买家侧会话或超过窗口）。
	ReplyLedgerStatusSkipped = "skipped"
	// ReplyLedgerStatusSuperseded 表示决策或发送前检测到更新的买家消息或己方回复，本批次被新状态替代。
	ReplyLedgerStatusSuperseded = "superseded"
	// ReplyLedgerStatusFailed 表示发送前或发送阶段确定未到达平台而失败，允许受控重试。
	ReplyLedgerStatusFailed = "failed"
	// ReplyLedgerStatusUncertain 表示外部发送结果不确定，严禁自动重放，需人工核对。
	ReplyLedgerStatusUncertain = "uncertain"
	// ReplyLedgerStatusNeedsReview 表示需要人工处理的异常状态。
	ReplyLedgerStatusNeedsReview = "needs_review"

	// RecoveryStatusOK 表示本轮恢复检查正常完成。
	RecoveryStatusOK = "ok"
	// RecoveryStatusPartial 表示本轮仅部分完成（例如达到限量或单侧失败）。
	RecoveryStatusPartial = "partial"
	// RecoveryStatusRiskPaused 表示遭遇平台风控或限流，已按规则中止本批请求。
	RecoveryStatusRiskPaused = "risk_paused"
	// RecoveryStatusAuthExpired 表示账号登录会话失效，等待重新扫码或续期。
	RecoveryStatusAuthExpired = "auth_expired"
	// RecoveryStatusClockRollback 表示检测到系统时间回拨，未推进对账进度时间戳。
	RecoveryStatusClockRollback = "clock_rollback"
	// RecoveryStatusFailed 表示本轮恢复因本地或网络错误失败。
	RecoveryStatusFailed = "failed"
)

// AccountRecoveryState 记录单个账号的持久化恢复进度，不存 Cookie、Token 或消息正文。
type AccountRecoveryState struct {
	// CookieID 是账号标识。
	CookieID string
	// LastWSHealthyAtUnix 是最近一次确认 WebSocket 健康的 Unix 秒时间。
	LastWSHealthyAtUnix int64
	// LastMessageReconciledAtUnix 是最近一次消息补偿完成对账的 Unix 秒时间。
	LastMessageReconciledAtUnix int64
	// LastOrderReconciledAtUnix 是最近一次订单补偿完成同步的 Unix 秒时间。
	LastOrderReconciledAtUnix int64
	// LastRecoveryAtUnix 是最近一次执行恢复协调的 Unix 秒时间。
	LastRecoveryAtUnix int64
	// LastRecoveryStatus 是最近恢复状态分类，取值为 RecoveryStatus* 常量。
	LastRecoveryStatus string
	// LastRecoveryReason 是脱敏后的恢复结果分类说明。
	LastRecoveryReason string
	// LastMessageCursor 是可选的最近消息分页游标。
	LastMessageCursor int64
	// LastOrderCursor 是可选的最近订单分页游标。
	LastOrderCursor string
	// UpdatedAtUnix 是记录最后更新的 Unix 秒时间。
	UpdatedAtUnix int64
}

// ReplyLedgerMessage 表示待原子领取到处理账本的单条入站消息标识元数据，不含消息正文。
type ReplyLedgerMessage struct {
	// MessageKey 是平台稳定消息 ID（或无法取得时的确定性消息键，严禁仅靠正文生成）。
	MessageKey string
	// SentAtMs 是平台消息发送时间的 Unix 毫秒时间戳。
	SentAtMs int64
}

// ReplyLedgerEntry 表示入站消息业务处理账本中的一行状态记录。
type ReplyLedgerEntry struct {
	// ID 是数据库自增主键。
	ID int64
	// CookieID 是账号标识。
	CookieID string
	// ChatID 是会话标识。
	ChatID string
	// MessageKey 是消息幂等键。
	MessageKey string
	// ItemID 是商品标识。
	ItemID string
	// SenderID 是发送方用户标识。
	SenderID string
	// MessageSentAtMs 是消息发送时间的 Unix 毫秒时间戳。
	MessageSentAtMs int64
	// Source 是领取来源（ws 或 backfill）。
	Source string
	// Status 是当前处理状态。
	Status string
	// BatchKey 是连续买家消息合并回复共享的批次标识。
	BatchKey string
	// AttemptCount 是累计领取尝试次数。
	AttemptCount int
	// ErrorKind 是脱敏错误分类码。
	ErrorKind string
	// CreatedAtUnix 是记录创建时间的 Unix 秒时间戳。
	CreatedAtUnix int64
	// UpdatedAtUnix 是记录最后更新时间的 Unix 秒时间戳。
	UpdatedAtUnix int64
}

// RecoveryStore 提供账号级恢复进度与入站消息业务处理账本的持久化操作。
type RecoveryStore struct {
	// DB 是底层数据库连接池。
	DB *sql.DB
	// Dialect 用于多方言占位符转换与冲突判断。
	Dialect Dialect
}

// GetState 读取账号的恢复进度快照；不存在时返回零值且不报错，方便新账号无迁移负担起步。
func (r *RecoveryStore) GetState(ctx context.Context, cookieID string) (AccountRecoveryState, error) {
	if r == nil || r.DB == nil {
		return AccountRecoveryState{}, errors.New("恢复进度仓储未初始化")
	}
	// normalizedID 去除首尾空白。
	normalizedID := strings.TrimSpace(cookieID)
	if normalizedID == "" {
		return AccountRecoveryState{}, errors.New("账号标识不能为空")
	}
	// query 按主键读取恢复进度。
	query := r.rebind(`SELECT cookie_id, last_ws_healthy_at_unix, last_message_reconciled_at_unix, last_order_reconciled_at_unix,
		last_recovery_at_unix, last_recovery_status, last_recovery_reason, last_message_cursor, last_order_cursor, updated_at_unix
		FROM account_recovery_states WHERE cookie_id = ?`)
	// state 接收查询结果。
	var state AccountRecoveryState
	// scanErr 保存单行扫描错误。
	scanErr := r.DB.QueryRowContext(ctx, query, normalizedID).Scan(
		&state.CookieID, &state.LastWSHealthyAtUnix, &state.LastMessageReconciledAtUnix, &state.LastOrderReconciledAtUnix,
		&state.LastRecoveryAtUnix, &state.LastRecoveryStatus, &state.LastRecoveryReason, &state.LastMessageCursor, &state.LastOrderCursor, &state.UpdatedAtUnix,
	)
	if errors.Is(scanErr, sql.ErrNoRows) {
		return AccountRecoveryState{CookieID: normalizedID}, nil
	}
	if scanErr != nil {
		return AccountRecoveryState{}, fmt.Errorf("读取账号恢复进度失败: %w", scanErr)
	}
	return state, nil
}

// ensureStateRow 在事务或直接连接中保证账号恢复进度行存在；并发插入冲突会被安全忽略。
func (r *RecoveryStore) ensureStateRow(ctx context.Context, cookieID string, nowUnix int64) error {
	// insertSQL 使用三方言通用的插入尝试，冲突时不覆盖已有进度。
	insertSQL := r.rebind(`INSERT INTO account_recovery_states (cookie_id, updated_at_unix) VALUES (?, ?)`)
	// execErr 保存插入结果；若已存在同一主键行则忽略冲突。
	_, execErr := r.DB.ExecContext(ctx, insertSQL, cookieID, nowUnix)
	if execErr != nil && !isUniqueViolation(execErr) {
		return fmt.Errorf("初始化账号恢复进度失败: %w", execErr)
	}
	return nil
}

// RecordWSHealthy 单调推进账号的最近 WebSocket 健康时间；时间回拨时不会向后倒退。
func (r *RecoveryStore) RecordWSHealthy(ctx context.Context, cookieID string, healthyAtUnix int64) error {
	if r == nil || r.DB == nil {
		return errors.New("恢复进度仓储未初始化")
	}
	// normalizedID 去除空白。
	normalizedID := strings.TrimSpace(cookieID)
	if normalizedID == "" || healthyAtUnix <= 0 {
		return nil
	}
	// ensureErr 确保目标行存在。
	if ensureErr := r.ensureStateRow(ctx, normalizedID, healthyAtUnix); ensureErr != nil {
		return ensureErr
	}
	// updateSQL 仅在传入时间更新时才推进健康时间戳，避免回拨覆盖。
	updateSQL := r.rebind(`UPDATE account_recovery_states
		SET last_ws_healthy_at_unix = ?, updated_at_unix = ?
		WHERE cookie_id = ? AND last_ws_healthy_at_unix < ?`)
	// execErr 保存更新错误。
	_, execErr := r.DB.ExecContext(ctx, updateSQL, healthyAtUnix, healthyAtUnix, normalizedID, healthyAtUnix)
	if execErr != nil {
		return fmt.Errorf("更新 WS 健康时间失败: %w", execErr)
	}
	return nil
}

// RecordMessageReconciled 单调推进账号的消息对账进度与可选游标。
func (r *RecoveryStore) RecordMessageReconciled(ctx context.Context, cookieID string, reconciledAtUnix, cursor int64) error {
	if r == nil || r.DB == nil {
		return errors.New("恢复进度仓储未初始化")
	}
	// normalizedID 去除空白。
	normalizedID := strings.TrimSpace(cookieID)
	if normalizedID == "" || reconciledAtUnix <= 0 {
		return nil
	}
	// ensureErr 确保目标行存在。
	if ensureErr := r.ensureStateRow(ctx, normalizedID, reconciledAtUnix); ensureErr != nil {
		return ensureErr
	}
	// updateSQL 仅在时间戳向前推进时更新对账进度与游标。
	updateSQL := r.rebind(`UPDATE account_recovery_states
		SET last_message_reconciled_at_unix = ?, last_message_cursor = ?, updated_at_unix = ?
		WHERE cookie_id = ? AND last_message_reconciled_at_unix <= ?`)
	// execErr 保存更新错误。
	_, execErr := r.DB.ExecContext(ctx, updateSQL, reconciledAtUnix, cursor, reconciledAtUnix, normalizedID, reconciledAtUnix)
	if execErr != nil {
		return fmt.Errorf("更新消息对账进度失败: %w", execErr)
	}
	return nil
}

// RecordOrderReconciled 单调推进账号的订单对账进度与可选游标。
func (r *RecoveryStore) RecordOrderReconciled(ctx context.Context, cookieID string, reconciledAtUnix int64, cursor string) error {
	if r == nil || r.DB == nil {
		return errors.New("恢复进度仓储未初始化")
	}
	// normalizedID 去除空白。
	normalizedID := strings.TrimSpace(cookieID)
	if normalizedID == "" || reconciledAtUnix <= 0 {
		return nil
	}
	// ensureErr 确保目标行存在。
	if ensureErr := r.ensureStateRow(ctx, normalizedID, reconciledAtUnix); ensureErr != nil {
		return ensureErr
	}
	// updateSQL 仅在时间戳向前推进时更新订单对账进度。
	updateSQL := r.rebind(`UPDATE account_recovery_states
		SET last_order_reconciled_at_unix = ?, last_order_cursor = ?, updated_at_unix = ?
		WHERE cookie_id = ? AND last_order_reconciled_at_unix <= ?`)
	// execErr 保存更新错误。
	_, execErr := r.DB.ExecContext(ctx, updateSQL, reconciledAtUnix, strings.TrimSpace(cursor), reconciledAtUnix, normalizedID, reconciledAtUnix)
	if execErr != nil {
		return fmt.Errorf("更新订单对账进度失败: %w", execErr)
	}
	return nil
}

// RecordRecoveryOutcome 记录本轮恢复的结果分类与脱敏说明，绝不写入凭据或消息正文。
func (r *RecoveryStore) RecordRecoveryOutcome(ctx context.Context, cookieID, status, reason string, nowUnix int64) error {
	if r == nil || r.DB == nil {
		return errors.New("恢复进度仓储未初始化")
	}
	// normalizedID 去除空白。
	normalizedID := strings.TrimSpace(cookieID)
	if normalizedID == "" {
		return nil
	}
	// ensureErr 确保目标行存在。
	if ensureErr := r.ensureStateRow(ctx, normalizedID, nowUnix); ensureErr != nil {
		return ensureErr
	}
	// safeReason 裁剪说明长度，避免超出列宽度。
	safeReason := truncateRunes(strings.TrimSpace(reason), 240)
	// updateSQL 写入本轮恢复状态与说明。
	updateSQL := r.rebind(`UPDATE account_recovery_states
		SET last_recovery_at_unix = ?, last_recovery_status = ?, last_recovery_reason = ?, updated_at_unix = ?
		WHERE cookie_id = ?`)
	// execErr 保存更新错误。
	_, execErr := r.DB.ExecContext(ctx, updateSQL, nowUnix, strings.TrimSpace(status), safeReason, nowUnix, normalizedID)
	if execErr != nil {
		return fmt.Errorf("更新恢复结果状态失败: %w", execErr)
	}
	return nil
}

// ClaimMessagesForReply 在单事务内原子领取一批入站消息的回复处理权。
// 若批次中任一消息处于 sending / uncertain / needs_review（可能已发往平台），整批拒绝避免盲目重放；
// 若消息已为 sent / skipped / superseded 或仍在未超时的 processing 中，则跳过该消息。
// 返回实际被本批次领取到的消息键列表。
func (r *RecoveryStore) ClaimMessagesForReply(ctx context.Context, cookieID, chatID, itemID, senderID, source, batchKey string, messages []ReplyLedgerMessage, nowUnix, staleProcessingBeforeUnix int64) ([]string, bool, error) {
	if r == nil || r.DB == nil {
		return nil, false, errors.New("恢复进度仓储未初始化")
	}
	// normalizedAccount 是去除首尾空白后的账号 ID。
	normalizedAccount := strings.TrimSpace(cookieID)
	// normalizedBatch 是去除首尾空白后的批处理幂等键。
	normalizedBatch := strings.TrimSpace(batchKey)
	if normalizedAccount == "" || normalizedBatch == "" || len(messages) == 0 {
		return nil, false, nil
	}
	// tx、txErr 开启事务以保障整批消息领取的原子性。
	tx, txErr := r.DB.BeginTx(ctx, nil)
	if txErr != nil {
		return nil, false, fmt.Errorf("开启回复账本领取事务失败: %w", txErr)
	}
	// committed 控制 defer 是否回滚未提交事务。
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	// claimed 保存本次事务成功领取的消息键列表。
	claimed := make([]string, 0, len(messages))
	// seen 去重本次输入中重复出现的同一消息键。
	seen := make(map[string]struct{}, len(messages))
	// selectSQL 查询消息当前账本状态。
	selectSQL := r.rebind(`SELECT status, updated_at_unix FROM incoming_reply_ledger WHERE cookie_id = ? AND message_key = ?`)
	// insertSQL 为首次出现的新消息插入 processing 占位。
	insertSQL := r.rebind(`INSERT INTO incoming_reply_ledger
		(cookie_id, chat_id, message_key, item_id, sender_id, message_sent_at_ms, source, status, batch_key, attempt_count, error_kind, created_at_unix, updated_at_unix)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, '', ?, ?)`)
	// updateSQL 对允许重领的 pending / failed / 超时 processing 行原子接管。
	updateSQL := r.rebind(`UPDATE incoming_reply_ledger
		SET status = ?, batch_key = ?, source = ?, attempt_count = attempt_count + 1, error_kind = '', updated_at_unix = ?
		WHERE cookie_id = ? AND message_key = ? AND (status IN (?, ?) OR (status = ? AND updated_at_unix <= ?))`)
	// msg 是待领取的当前消息元数据。
	for _, msg := range messages {
		// key 去除空白。
		key := strings.TrimSpace(msg.MessageKey)
		if key == "" {
			continue
		}
		// duplicated 表示本批内已出现过相同消息键。
		if _, duplicated := seen[key]; duplicated {
			continue
		}
		seen[key] = struct{}{}
		// currentStatus 保存已有账本行的处理状态。
		var currentStatus string
		// updatedAt 保存已有账本行的最后更新时间（Unix 秒）。
		var updatedAt int64
		// rowErr 保存单行查询结果。
		rowErr := tx.QueryRowContext(ctx, selectSQL, normalizedAccount, key).Scan(&currentStatus, &updatedAt)
		if errors.Is(rowErr, sql.ErrNoRows) {
			// _, insertErr 插入新账本记录；并发唯一键冲突时视为另一执行者已抢占。
			_, insertErr := tx.ExecContext(ctx, insertSQL,
				normalizedAccount, strings.TrimSpace(chatID), key, strings.TrimSpace(itemID), strings.TrimSpace(senderID),
				msg.SentAtMs, strings.TrimSpace(source), ReplyLedgerStatusProcessing, normalizedBatch, nowUnix, nowUnix,
			)
			if insertErr != nil {
				if isUniqueViolation(insertErr) {
					return nil, false, nil
				}
				return nil, false, fmt.Errorf("插入回复账本记录失败: %w", insertErr)
			}
			claimed = append(claimed, key)
			continue
		}
		if rowErr != nil {
			return nil, false, fmt.Errorf("查询回复账本记录失败: %w", rowErr)
		}
		if isReplyLedgerBlockedStatus(currentStatus) {
			// 任一消息已进入 sending / uncertain / needs_review，整批禁止重放。
			return nil, false, nil
		}
		if currentStatus == ReplyLedgerStatusSent || currentStatus == ReplyLedgerStatusSkipped || currentStatus == ReplyLedgerStatusSuperseded {
			// 已终态的消息直接跳过，不阻止同批次中尚未处理的新消息。
			continue
		}
		if currentStatus == ReplyLedgerStatusProcessing && (staleProcessingBeforeUnix <= 0 || updatedAt > staleProcessingBeforeUnix) {
			// 仍有活跃执行者处理中，整批放弃等待对方完成。
			return nil, false, nil
		}
		// res、updateErr 条件更新可重试或已过期的处理行。
		res, updateErr := tx.ExecContext(ctx, updateSQL,
			ReplyLedgerStatusProcessing, normalizedBatch, strings.TrimSpace(source), nowUnix,
			normalizedAccount, key, ReplyLedgerStatusPending, ReplyLedgerStatusFailed, ReplyLedgerStatusProcessing, staleProcessingBeforeUnix,
		)
		if updateErr != nil {
			return nil, false, fmt.Errorf("更新回复账本领取状态失败: %w", updateErr)
		}
		// affected、affErr 保存受影响行数。
		affected, affErr := res.RowsAffected()
		if affErr != nil {
			return nil, false, fmt.Errorf("读取回复账本更新行数失败: %w", affErr)
		}
		if affected == 0 {
			return nil, false, nil
		}
		claimed = append(claimed, key)
	}
	if len(claimed) == 0 {
		return nil, false, nil
	}
	// commitErr 提交事务。
	if commitErr := tx.Commit(); commitErr != nil {
		return nil, false, fmt.Errorf("提交回复账本领取事务失败: %w", commitErr)
	}
	committed = true
	return claimed, true, nil
}

// MarkBatchSending 在真正调用外部平台发送之前将整批账本由 processing 原子推进为 sending。
func (r *RecoveryStore) MarkBatchSending(ctx context.Context, cookieID, batchKey string, nowUnix int64) error {
	if r == nil || r.DB == nil {
		return errors.New("恢复进度仓储未初始化")
	}
	// updateSQL 仅更新仍处于 processing 状态的同一批次记录。
	updateSQL := r.rebind(`UPDATE incoming_reply_ledger SET status = ?, updated_at_unix = ? WHERE cookie_id = ? AND batch_key = ? AND status = ?`)
	// execErr 保存更新错误。
	_, execErr := r.DB.ExecContext(ctx, updateSQL, ReplyLedgerStatusSending, nowUnix, strings.TrimSpace(cookieID), strings.TrimSpace(batchKey), ReplyLedgerStatusProcessing)
	if execErr != nil {
		return fmt.Errorf("推进回复账本为发送中失败: %w", execErr)
	}
	return nil
}

// MarkBatchStatus 收口整批账本记录为指定状态（sent / skipped / superseded / failed / uncertain / needs_review）。
func (r *RecoveryStore) MarkBatchStatus(ctx context.Context, cookieID, batchKey, status, errorKind string, nowUnix int64) error {
	if r == nil || r.DB == nil {
		return errors.New("恢复进度仓储未初始化")
	}
	// updateSQL 更新仍处于活跃态（processing / sending）的记录，防止覆写其他终态。
	updateSQL := r.rebind(`UPDATE incoming_reply_ledger SET status = ?, error_kind = ?, updated_at_unix = ? WHERE cookie_id = ? AND batch_key = ? AND status IN (?, ?)`)
	// execErr 保存更新错误。
	_, execErr := r.DB.ExecContext(ctx, updateSQL, strings.TrimSpace(status), truncateRunes(strings.TrimSpace(errorKind), 60), nowUnix, strings.TrimSpace(cookieID), strings.TrimSpace(batchKey), ReplyLedgerStatusProcessing, ReplyLedgerStatusSending)
	if execErr != nil {
		return fmt.Errorf("收口回复账本状态失败: %w", execErr)
	}
	return nil
}

// GetMessageStatuses 批量查询一组消息键在账本中的当前状态，供补偿扫描跳过终态或不确定态。
func (r *RecoveryStore) GetMessageStatuses(ctx context.Context, cookieID string, messageKeys []string) (map[string]string, error) {
	if r == nil || r.DB == nil {
		return nil, errors.New("恢复进度仓储未初始化")
	}
	// result 保存消息键到账本状态的映射。
	result := make(map[string]string, len(messageKeys))
	// cleanKeys 保存去空去重后的查询键。
	cleanKeys := make([]string, 0, len(messageKeys))
	// seen 去重。
	seen := make(map[string]struct{}, len(messageKeys))
	// rawKey 是输入消息键。
	for _, rawKey := range messageKeys {
		// key 去除空白。
		key := strings.TrimSpace(rawKey)
		if key == "" {
			continue
		}
		// ok 表示该消息键已在去重集合中。
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		cleanKeys = append(cleanKeys, key)
	}
	if len(cleanKeys) == 0 {
		return result, nil
	}
	// placeholders 是 IN 子句占位符切片。
	placeholders := make([]string, len(cleanKeys))
	// args 保存 SQL 绑定参数。
	args := make([]any, 0, len(cleanKeys)+1)
	args = append(args, strings.TrimSpace(cookieID))
	// idx 与 key 填充占位符和参数。
	for idx, key := range cleanKeys {
		placeholders[idx] = "?"
		args = append(args, key)
	}
	// query 按账号与消息键集合批量读取状态。
	query := r.rebind(`SELECT message_key, status FROM incoming_reply_ledger WHERE cookie_id = ? AND message_key IN (` + strings.Join(placeholders, ",") + `)`)
	// rows、queryErr 保存查询游标及错误。
	rows, queryErr := r.DB.QueryContext(ctx, query, args...)
	if queryErr != nil {
		return nil, fmt.Errorf("批量查询回复账本状态失败: %w", queryErr)
	}
	defer rows.Close()
	for rows.Next() {
		// msgKey、status 接收单行扫描结果。
		var msgKey, status string
		// scanErr 保存行扫描错误。
		if scanErr := rows.Scan(&msgKey, &status); scanErr != nil {
			return nil, fmt.Errorf("扫描回复账本状态失败: %w", scanErr)
		}
		result[msgKey] = status
	}
	// rowsErr 保存游标迭代回复账本状态时的底层错误。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, fmt.Errorf("遍历回复账本状态失败: %w", rowsErr)
	}
	return result, nil
}

// HasNewerMessageInSession 检查指定会话中是否存在比给定时刻更新的指定方向消息（排除本批次消息键），
// 供自动回复发送前锁内复核人工新回复或更新的买家追问。
func (r *RecoveryStore) HasNewerMessageInSession(ctx context.Context, cookieID, chatID, direction string, afterSentAtMs int64, excludeKeys []string) (bool, error) {
	if r == nil || r.DB == nil {
		return false, errors.New("恢复进度仓储未初始化")
	}
	if strings.TrimSpace(cookieID) == "" || strings.TrimSpace(chatID) == "" || strings.TrimSpace(direction) == "" {
		return false, nil
	}
	// args 构造查询参数。
	args := []any{strings.TrimSpace(cookieID), strings.TrimSpace(chatID), strings.TrimSpace(direction), afterSentAtMs}
	// queryBuilder 拼接基础查询与可选排除键条件。
	var queryBuilder strings.Builder
	queryBuilder.WriteString(`SELECT 1 FROM chat_messages WHERE cookie_id = ? AND chat_id = ? AND direction = ? AND message_type != 'system' AND sent_at > ?`)
	// filteredKeys 去除空白排除键。
	filteredKeys := make([]string, 0, len(excludeKeys))
	// raw 是待过滤的消息键。
	for _, raw := range excludeKeys {
		// trimmed 去除首尾空白。
		trimmed := strings.TrimSpace(raw)
		if trimmed != "" {
			filteredKeys = append(filteredKeys, trimmed)
		}
	}
	if len(filteredKeys) > 0 {
		// placeholders 构造 NOT IN 占位符。
		placeholders := make([]string, len(filteredKeys))
		// idx、key 填充排除参数。
		for idx, key := range filteredKeys {
			placeholders[idx] = "?"
			args = append(args, key)
		}
		queryBuilder.WriteString(` AND message_key NOT IN (`)
		queryBuilder.WriteString(strings.Join(placeholders, ","))
		queryBuilder.WriteString(`)`)
	}
	queryBuilder.WriteString(` LIMIT 1`)
	// exists 接收命中标记。
	var exists int
	// queryErr 保存查询错误。
	queryErr := r.DB.QueryRowContext(ctx, r.rebind(queryBuilder.String()), args...).Scan(&exists)
	if errors.Is(queryErr, sql.ErrNoRows) {
		return false, nil
	}
	if queryErr != nil {
		return false, fmt.Errorf("检查会话是否有更新消息失败: %w", queryErr)
	}
	return true, nil
}

// ListRecentSessionMessages 按时间倒序读取指定会话最近的非系统消息，供补偿扫描聚合连续未回复的买家消息。
func (r *RecoveryStore) ListRecentSessionMessages(ctx context.Context, cookieID, chatID string, limit int) ([]ChatMessage, error) {
	if r == nil || r.DB == nil {
		return nil, errors.New("恢复进度仓储未初始化")
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	// query 读取会话最新消息（排除系统通知卡片），按 sent_at 与 id 倒序。
	query := r.rebind(`SELECT id, cookie_id, chat_id, message_key, direction, sender_id, sender_name, message_type, content, status, sent_at
		FROM chat_messages
		WHERE cookie_id = ? AND chat_id = ? AND message_type != 'system'
		ORDER BY sent_at DESC, id DESC LIMIT ?`)
	// rows、queryErr 保存查询游标及错误。
	rows, queryErr := r.DB.QueryContext(ctx, query, strings.TrimSpace(cookieID), strings.TrimSpace(chatID), limit)
	if queryErr != nil {
		return nil, fmt.Errorf("读取会话最近消息失败: %w", queryErr)
	}
	defer rows.Close()
	// messages 累积查询结果。
	messages := make([]ChatMessage, 0, limit)
	for rows.Next() {
		// msg 接收单行消息记录。
		var msg ChatMessage
		// scanErr 保存行扫描错误。
		if scanErr := rows.Scan(&msg.ID, &msg.CookieID, &msg.ChatID, &msg.MessageKey, &msg.Direction, &msg.SenderID, &msg.SenderName, &msg.MessageType, &msg.Content, &msg.Status, &msg.SentAt); scanErr != nil {
			return nil, fmt.Errorf("扫描会话最近消息失败: %w", scanErr)
		}
		messages = append(messages, msg)
	}
	// rowsErr 保存游标迭代会话最近消息时的底层错误。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, fmt.Errorf("遍历会话最近消息失败: %w", rowsErr)
	}
	return messages, nil
}

// PendingReplySessionCandidate 描述本地已入库但可能尚未完成回复的卖家会话候选。
type PendingReplySessionCandidate struct {
	// ChatID 是会话标识。
	ChatID string
	// BuyerID 是买家用户标识。
	BuyerID string
	// BuyerName 是买家昵称快照。
	BuyerName string
	// ItemID 是会话关联商品标识。
	ItemID string
	// AccountRole 是会话持久化角色。
	AccountRole string
	// AutoReplyMode 是会话自动回复模式。
	AutoReplyMode string
	// LastMessageAt 是会话最后消息时间戳（Unix 毫秒）。
	LastMessageAt int64
}

// ListRecentSellerAutoSessions 列出窗口内角色为 seller（或本地未标 buyer）且处于 auto 模式的活跃会话，
// 供恢复协调器发现“已入库未回复”的会话并复核消息账本。
func (r *RecoveryStore) ListRecentSellerAutoSessions(ctx context.Context, cookieID string, sinceAtMs int64, limit int) ([]PendingReplySessionCandidate, error) {
	if r == nil || r.DB == nil {
		return nil, errors.New("恢复进度仓储未初始化")
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	// query 过滤出窗口内、未隐藏、未标记为 buyer 且自动回复开启的会话；布尔列通过参数绑定兼容三方言。
	query := r.rebind(`SELECT chat_id, buyer_id, buyer_name, item_id, account_role, auto_reply_mode, last_message_at
		FROM chat_sessions
		WHERE cookie_id = ? AND is_visible = ? AND user_hidden_at = 0 AND account_role != 'buyer' AND auto_reply_mode = 'auto' AND item_id != '' AND last_message_at >= ?
		ORDER BY last_message_at DESC LIMIT ?`)
	// rows、queryErr 保存查询游标及错误。
	rows, queryErr := r.DB.QueryContext(ctx, query, strings.TrimSpace(cookieID), true, sinceAtMs, limit)
	if queryErr != nil {
		return nil, fmt.Errorf("查询近期自动回复会话失败: %w", queryErr)
	}
	defer rows.Close()
	// candidates 累积候选列表。
	candidates := make([]PendingReplySessionCandidate, 0, limit)
	for rows.Next() {
		// item 接收单行会话摘要。
		var item PendingReplySessionCandidate
		// scanErr 保存行扫描错误。
		if scanErr := rows.Scan(&item.ChatID, &item.BuyerID, &item.BuyerName, &item.ItemID, &item.AccountRole, &item.AutoReplyMode, &item.LastMessageAt); scanErr != nil {
			return nil, fmt.Errorf("扫描近期自动回复会话失败: %w", scanErr)
		}
		candidates = append(candidates, item)
	}
	// rowsErr 保存游标迭代近期自动回复会话时的底层错误。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, fmt.Errorf("遍历近期自动回复会话失败: %w", rowsErr)
	}
	return candidates, nil
}

// isReplyLedgerBlockedStatus 判断消息账本状态是否属于“禁止自动重放”的在途或不确定终态。
func isReplyLedgerBlockedStatus(status string) bool {
	switch status {
	case ReplyLedgerStatusSending, ReplyLedgerStatusUncertain, ReplyLedgerStatusNeedsReview:
		return true
	default:
		return false
	}
}

// rebind 保留仓储统一的 SQL 改写入口；本仓底层驱动包装器已负责按方言转换问号占位符。
func (r *RecoveryStore) rebind(query string) string {
	return query
}

// truncateRunes 按 rune 安全截断字符串，避免破坏多字节 UTF-8。
func truncateRunes(text string, maxRunes int) string {
	if maxRunes <= 0 || text == "" {
		return ""
	}
	// runes 保存转换后的字符切片。
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	return string(runes[:maxRunes])
}
