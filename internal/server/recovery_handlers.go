package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	recoveryapp "xianyu-go/internal/application/recovery"
	"xianyu-go/internal/auth"
)

// recoveryAccountOverviewDTO 是账号恢复进度与异常账本聚合的具名响应 DTO，不包含任何凭据字段。
type recoveryAccountOverviewDTO struct {
	// AccountID 是账号唯一标识。
	AccountID string `json:"account_id"`
	// Remark 是账号备注名。
	Remark string `json:"remark"`
	// LastWSHealthyAtUnix 是最近一次确认 WebSocket 健康的 Unix 秒时间戳。
	LastWSHealthyAtUnix int64 `json:"last_ws_healthy_at_unix"`
	// LastMessageReconciledAtUnix 是最近一次消息补偿完成对账的 Unix 秒时间戳。
	LastMessageReconciledAtUnix int64 `json:"last_message_reconciled_at_unix"`
	// LastOrderReconciledAtUnix 是最近一次订单增量补偿完成对账的 Unix 秒时间戳。
	LastOrderReconciledAtUnix int64 `json:"last_order_reconciled_at_unix"`
	// LastRecoveryAtUnix 是最近一次恢复扫描执行的 Unix 秒时间戳。
	LastRecoveryAtUnix int64 `json:"last_recovery_at_unix"`
	// LastRecoveryStatus 是最近恢复结果分类。
	LastRecoveryStatus string `json:"last_recovery_status"`
	// LastRecoveryReason 是脱敏后的最近恢复说明。
	LastRecoveryReason string `json:"last_recovery_reason"`
	// LastMessageCursor 是最近消息分页游标。
	LastMessageCursor int64 `json:"last_message_cursor"`
	// LastOrderCursor 是最近订单分页游标。
	LastOrderCursor string `json:"last_order_cursor"`
	// UpdatedAtUnix 是进度记录最后更新的 Unix 秒时间戳。
	UpdatedAtUnix int64 `json:"updated_at_unix"`
	// NeedsReviewCount 是该账号待重点核对记录数。
	NeedsReviewCount int64 `json:"needs_review_count"`
	// FailedCount 是该账号失败记录数。
	FailedCount int64 `json:"failed_count"`
}

// recoveryLedgerSummaryDTO 按状态汇总可见账号的回复账本数量。
type recoveryLedgerSummaryDTO struct {
	// Pending 是等待领取的记录数。
	Pending int64 `json:"pending"`
	// Processing 是处理中的记录数。
	Processing int64 `json:"processing"`
	// Sending 是发送中的记录数。
	Sending int64 `json:"sending"`
	// Sent 是已发送完成的记录数。
	Sent int64 `json:"sent"`
	// Skipped 是已跳过的记录数。
	Skipped int64 `json:"skipped"`
	// Superseded 是被替代的记录数。
	Superseded int64 `json:"superseded"`
	// Failed 是失败记录数。
	Failed int64 `json:"failed"`
	// Uncertain 是结果不确定记录数。
	Uncertain int64 `json:"uncertain"`
	// NeedsReview 是需人工核对记录数。
	NeedsReview int64 `json:"needs_review"`
	// Total 是记录总数。
	Total int64 `json:"total"`
}

// recoveryOverviewResponse 是恢复概览接口的具名响应 DTO。
type recoveryOverviewResponse struct {
	// Accounts 是按最近恢复时间倒序排列的账号列表。
	Accounts []recoveryAccountOverviewDTO `json:"accounts"`
	// Summary 是账本状态汇总计数。
	Summary recoveryLedgerSummaryDTO `json:"summary"`
	// SchedulerEnabled 表示进程内恢复调度器当前是否已启用。
	SchedulerEnabled bool `json:"scheduler_enabled"`
}

// recoveryLedgerEntryDTO 是单条非敏感恢复账本记录的具名响应 DTO。
type recoveryLedgerEntryDTO struct {
	// ID 是账本记录自增主键。
	ID int64 `json:"id"`
	// AccountID 是所属账号标识。
	AccountID string `json:"account_id"`
	// ChatID 是所属会话标识。
	ChatID string `json:"chat_id"`
	// MessageKey 是消息幂等键。
	MessageKey string `json:"message_key"`
	// ItemID 是关联商品标识。
	ItemID string `json:"item_id"`
	// SenderID 是发送方用户标识。
	SenderID string `json:"sender_id"`
	// MessageSentAtMs 是消息发送时间的 Unix 毫秒时间戳。
	MessageSentAtMs int64 `json:"message_sent_at_ms"`
	// Source 是入账来源。
	Source string `json:"source"`
	// Status 是当前处理状态。
	Status string `json:"status"`
	// BatchKey 是连续消息合并回复批次标识。
	BatchKey string `json:"batch_key"`
	// AttemptCount 是累计领取尝试次数。
	AttemptCount int `json:"attempt_count"`
	// ErrorKind 是脱敏错误分类或人工结论码。
	ErrorKind string `json:"error_kind"`
	// CreatedAtUnix 是记录创建的 Unix 秒时间戳。
	CreatedAtUnix int64 `json:"created_at_unix"`
	// UpdatedAtUnix 是记录最后更新的 Unix 秒时间戳。
	UpdatedAtUnix int64 `json:"updated_at_unix"`
}

// recoveryLedgerListResponse 是恢复账本列表接口的具名响应 DTO。
type recoveryLedgerListResponse struct {
	// Entries 是满足筛选条件的账本记录列表。
	Entries []recoveryLedgerEntryDTO `json:"entries"`
}

// recoveryLedgerResolveRequest 是人工核对账本记录的具名请求 DTO。
type recoveryLedgerResolveRequest struct {
	// Action 是要执行的人工核对动作（mark_sent/mark_skipped/allow_retry）。
	Action string `json:"action"`
}

// recoveryLedgerEntryResponse 是人工核对成功后的具名响应 DTO。
type recoveryLedgerEntryResponse struct {
	// Entry 是核对更新后的账本记录。
	Entry recoveryLedgerEntryDTO `json:"entry"`
}

// recoveryTriggerResponse 是手动触发单账号恢复扫描的具名响应 DTO。
type recoveryTriggerResponse struct {
	// AccountID 是目标账号标识。
	AccountID string `json:"account_id"`
	// Status 是调度结果分类。
	Status string `json:"status"`
	// RetryAfterSeconds 是冷却期剩余等待秒数。
	RetryAfterSeconds int64 `json:"retry_after_seconds"`
}

// recoveryApplication 返回已装配的可选恢复后台应用端口；缺失时返回 nil。
func (s *Server) recoveryApplication() RecoveryPort {
	if s == nil || s.applications == nil {
		return nil
	}
	return s.applications.recovery
}

// recoveryCallerFromRequest 从已验证的请求会话中提取用户身份与管理员标志。
func recoveryCallerFromRequest(r *http.Request) (recoveryapp.Caller, bool) {
	// sess 是认证中间件注入的会话信息。
	sess := auth.SessionFromContext(r.Context())
	if sess == nil || sess.UserID <= 0 {
		return recoveryapp.Caller{}, false
	}
	return recoveryapp.Caller{
		UserID:  sess.UserID,
		IsAdmin: sess.IsAdmin,
	}, true
}

// writeRecoveryAppError 将恢复应用层语义错误映射为统一的 HTTP 状态与脱敏错误响应。
func writeRecoveryAppError(w http.ResponseWriter, err error, fallbackMessage string) {
	switch {
	case errors.Is(err, recoveryapp.ErrInvalidInput):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, recoveryapp.ErrNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, recoveryapp.ErrConflict):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, recoveryapp.ErrUnavailable):
		writeErr(w, http.StatusServiceUnavailable, "恢复服务当前未启用")
	default:
		writeErr(w, http.StatusInternalServerError, fallbackMessage)
	}
}

// getRecoveryOverview 返回调用方可见账号的恢复进度列表及账本状态汇总。
func (s *Server) getRecoveryOverview(w http.ResponseWriter, r *http.Request) {
	// port 是恢复后台应用端口。
	port := s.recoveryApplication()
	if port == nil {
		writeErr(w, http.StatusServiceUnavailable, "恢复服务当前未启用")
		return
	}
	// caller 保存当前认证用户身份。
	caller, ok := recoveryCallerFromRequest(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	// accountID 是可选的账号筛选参数。
	accountID := strings.TrimSpace(r.URL.Query().Get("account_id"))
	// result 保存概览查询结果。
	result, err := port.GetOverview(r.Context(), caller, accountID)
	if err != nil {
		writeRecoveryAppError(w, err, "获取恢复概览失败")
		return
	}
	// accounts 保存转换后的账号进度 DTO 切片。
	accounts := make([]recoveryAccountOverviewDTO, 0, len(result.Accounts))
	// item 逐条映射账号恢复概览。
	for _, item := range result.Accounts {
		accounts = append(accounts, recoveryAccountOverviewDTO{
			AccountID:                   item.AccountID,
			Remark:                      item.Remark,
			LastWSHealthyAtUnix:         item.LastWSHealthyAtUnix,
			LastMessageReconciledAtUnix: item.LastMessageReconciledAtUnix,
			LastOrderReconciledAtUnix:   item.LastOrderReconciledAtUnix,
			LastRecoveryAtUnix:          item.LastRecoveryAtUnix,
			LastRecoveryStatus:          item.LastRecoveryStatus,
			LastRecoveryReason:          item.LastRecoveryReason,
			LastMessageCursor:           item.LastMessageCursor,
			LastOrderCursor:             item.LastOrderCursor,
			UpdatedAtUnix:               item.UpdatedAtUnix,
			NeedsReviewCount:            item.NeedsReviewCount,
			FailedCount:                 item.FailedCount,
		})
	}
	writeJSON(w, http.StatusOK, recoveryOverviewResponse{
		Accounts: accounts,
		Summary: recoveryLedgerSummaryDTO{
			Pending:     result.Summary.Pending,
			Processing:  result.Summary.Processing,
			Sending:     result.Summary.Sending,
			Sent:        result.Summary.Sent,
			Skipped:     result.Summary.Skipped,
			Superseded:  result.Summary.Superseded,
			Failed:      result.Summary.Failed,
			Uncertain:   result.Summary.Uncertain,
			NeedsReview: result.Summary.NeedsReview,
			Total:       result.Summary.Total,
		},
		SchedulerEnabled: result.SchedulerEnabled,
	})
}

// listRecoveryLedger 限量返回调用方可见的恢复回复账本明细。
func (s *Server) listRecoveryLedger(w http.ResponseWriter, r *http.Request) {
	// port 是恢复后台应用端口。
	port := s.recoveryApplication()
	if port == nil {
		writeErr(w, http.StatusServiceUnavailable, "恢复服务当前未启用")
		return
	}
	// caller 保存当前认证用户身份。
	caller, ok := recoveryCallerFromRequest(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	// values 是请求查询参数集合。
	values := r.URL.Query()
	// limit 保存可选的单次返回条数上限。
	limit := 0
	// rawLimit 是未经解析的条数文本。
	rawLimit := strings.TrimSpace(values.Get("limit"))
	if rawLimit != "" {
		// parsedLimit 保存解析后的整数条数。
		parsedLimit, parseErr := strconv.Atoi(rawLimit)
		if parseErr != nil || parsedLimit <= 0 {
			writeErr(w, http.StatusBadRequest, "limit 参数必须为正整数")
			return
		}
		limit = parsedLimit
	}
	// entries 保存应用层查询结果。
	entries, err := port.ListLedgerEntries(r.Context(), caller, recoveryapp.LedgerFilter{
		AccountID: values.Get("account_id"),
		Status:    values.Get("status"),
		Limit:     limit,
	})
	if err != nil {
		writeRecoveryAppError(w, err, "查询回复账本失败")
		return
	}
	// dtoEntries 保存响应 DTO 切片。
	dtoEntries := make([]recoveryLedgerEntryDTO, 0, len(entries))
	// item 逐条转换账本记录。
	for _, item := range entries {
		dtoEntries = append(dtoEntries, newRecoveryLedgerEntryDTO(item))
	}
	writeJSON(w, http.StatusOK, recoveryLedgerListResponse{Entries: dtoEntries})
}

// resolveRecoveryLedgerEntry 处理人工核对单条待核对/异常账本记录的请求。
func (s *Server) resolveRecoveryLedgerEntry(w http.ResponseWriter, r *http.Request) {
	// port 是恢复后台应用端口。
	port := s.recoveryApplication()
	if port == nil {
		writeErr(w, http.StatusServiceUnavailable, "恢复服务当前未启用")
		return
	}
	// caller 保存当前认证用户身份。
	caller, ok := recoveryCallerFromRequest(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	// rawID 是路径参数中的账本记录主键文本。
	rawID := strings.TrimSpace(chi.URLParam(r, "entry_id"))
	// entryID 保存解析后的账本主键。
	entryID, idErr := strconv.ParseInt(rawID, 10, 64)
	if idErr != nil || entryID <= 0 {
		writeErr(w, http.StatusBadRequest, "账本记录 ID 无效")
		return
	}
	// req 保存解码后的核对请求体。
	var req recoveryLedgerResolveRequest
	// decodeErr 校验请求体 JSON 合法性。
	if decodeErr := json.NewDecoder(r.Body).Decode(&req); decodeErr != nil {
		writeErr(w, http.StatusBadRequest, "请求体格式无效")
		return
	}
	// updated 保存核对更新后的账本记录。
	updated, err := port.ResolveLedgerEntry(r.Context(), caller, entryID, req.Action)
	if err != nil {
		writeRecoveryAppError(w, err, "人工核对账本失败")
		return
	}
	writeJSON(w, http.StatusOK, recoveryLedgerEntryResponse{Entry: newRecoveryLedgerEntryDTO(updated)})
}

// triggerAccountRecovery 按防重入与冷却规则手动触发单账号恢复扫描。
func (s *Server) triggerAccountRecovery(w http.ResponseWriter, r *http.Request) {
	// port 是恢复后台应用端口。
	port := s.recoveryApplication()
	if port == nil {
		writeErr(w, http.StatusServiceUnavailable, "恢复服务当前未启用")
		return
	}
	// caller 保存当前认证用户身份。
	caller, ok := recoveryCallerFromRequest(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	// accountID 是路径参数指定的账号标识。
	accountID := strings.TrimSpace(chi.URLParam(r, "account_id"))
	if accountID == "" {
		writeErr(w, http.StatusBadRequest, "账号 ID 不能为空")
		return
	}
	// result 保存本次手动触发的调度反馈。
	result, err := port.TriggerAccountRecovery(r.Context(), caller, accountID)
	if err != nil {
		writeRecoveryAppError(w, err, "触发账号恢复扫描失败")
		return
	}
	writeJSON(w, http.StatusOK, recoveryTriggerResponse{
		AccountID:         result.AccountID,
		Status:            result.Status,
		RetryAfterSeconds: result.RetryAfterSeconds,
	})
}

// newRecoveryLedgerEntryDTO 将应用层账本条目转换为不含敏感正文的响应 DTO。
func newRecoveryLedgerEntryDTO(item recoveryapp.LedgerEntry) recoveryLedgerEntryDTO {
	return recoveryLedgerEntryDTO{
		ID:              item.ID,
		AccountID:       item.AccountID,
		ChatID:          item.ChatID,
		MessageKey:      item.MessageKey,
		ItemID:          item.ItemID,
		SenderID:        item.SenderID,
		MessageSentAtMs: item.MessageSentAtMs,
		Source:          item.Source,
		Status:          item.Status,
		BatchKey:        item.BatchKey,
		AttemptCount:    item.AttemptCount,
		ErrorKind:       item.ErrorKind,
		CreatedAtUnix:   item.CreatedAtUnix,
		UpdatedAtUnix:   item.UpdatedAtUnix,
	}
}
