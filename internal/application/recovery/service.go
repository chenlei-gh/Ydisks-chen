package recovery

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// ResolutionMarkSent 表示人工核对确认该回复已成功发出，收口为终态 sent。
	ResolutionMarkSent = "mark_sent"
	// ResolutionMarkSkipped 表示人工核对确认无需再回复，收口为终态 skipped。
	ResolutionMarkSkipped = "mark_skipped"
	// ResolutionAllowRetry 表示人工核对确认未发出，放行回到 pending 等待后续补偿领取。
	ResolutionAllowRetry = "allow_retry"

	// LedgerStatusPending 表示等待补偿或处理链路领取。
	LedgerStatusPending = "pending"
	// LedgerStatusProcessing 表示已被领取并正在处理。
	LedgerStatusProcessing = "processing"
	// LedgerStatusSending 表示即将调用平台发送。
	LedgerStatusSending = "sending"
	// LedgerStatusSent 表示已完成发送。
	LedgerStatusSent = "sent"
	// LedgerStatusSkipped 表示已跳过无需回复。
	LedgerStatusSkipped = "skipped"
	// LedgerStatusSuperseded 表示已被更新消息或人工回复替代。
	LedgerStatusSuperseded = "superseded"
	// LedgerStatusFailed 表示明确未发送失败。
	LedgerStatusFailed = "failed"
	// LedgerStatusUncertain 表示外部发送结果不确定。
	LedgerStatusUncertain = "uncertain"
	// LedgerStatusNeedsReview 表示需要人工介入核对。
	LedgerStatusNeedsReview = "needs_review"

	// TriggerStatusScheduled 表示本次手动恢复扫描已异步启动。
	TriggerStatusScheduled = "scheduled"
	// TriggerStatusRunning 表示该账号当前已有恢复任务在运行，已合并待跑请求。
	TriggerStatusRunning = "running"
	// TriggerStatusCooldown 表示该账号仍处于冷却窗口内，未重复发起扫描。
	TriggerStatusCooldown = "cooldown"
	// TriggerStatusDisabled 表示恢复协调器未启用或尚未就绪。
	TriggerStatusDisabled = "disabled"

	// defaultLedgerLimit 是查询账本明细未传 limit 时的默认值。
	defaultLedgerLimit = 50
	// maxLedgerLimit 是账本明细单次查询允许的硬上限。
	maxLedgerLimit = 200
)

// ErrInvalidInput 表示请求参数不合法（如不支持的状态或核对动作）。
var ErrInvalidInput = errors.New("恢复核对参数无效")

// ErrNotFound 表示目标账号或账本记录不存在，或调用方无权访问。
var ErrNotFound = errors.New("目标账号或账本记录不存在")

// ErrConflict 表示目标账本记录当前状态不允许执行所请求的核对动作。
var ErrConflict = errors.New("账本记录状态已变化，无法执行该核对动作")

// ErrUnavailable 表示恢复协调器或底层存储当前不可用。
var ErrUnavailable = errors.New("恢复服务当前不可用")

// AccountOverview 是返回给上层的非敏感账号恢复进度与异常账本聚合信息。
type AccountOverview struct {
	// AccountID 是账号唯一标识。
	AccountID string
	// Remark 是账号备注名称。
	Remark string
	// LastWSHealthyAtUnix 是最近一次确认 WebSocket 健康的 Unix 秒时间戳。
	LastWSHealthyAtUnix int64
	// LastMessageReconciledAtUnix 是最近一次消息补偿完成对账的 Unix 秒时间戳。
	LastMessageReconciledAtUnix int64
	// LastOrderReconciledAtUnix 是最近一次订单增量补偿完成对账的 Unix 秒时间戳。
	LastOrderReconciledAtUnix int64
	// LastRecoveryAtUnix 是最近一次恢复扫描执行的 Unix 秒时间戳。
	LastRecoveryAtUnix int64
	// LastRecoveryStatus 是最近一次恢复扫描的结果分类。
	LastRecoveryStatus string
	// LastRecoveryReason 是脱敏后的最近恢复说明。
	LastRecoveryReason string
	// LastMessageCursor 是可选的最近消息分页游标。
	LastMessageCursor int64
	// LastOrderCursor 是可选的最近订单分页游标。
	LastOrderCursor string
	// UpdatedAtUnix 是记录最后更新的 Unix 秒时间戳。
	UpdatedAtUnix int64
	// NeedsReviewCount 是该账号待重点核对记录数（uncertain + needs_review + sending）。
	NeedsReviewCount int64
	// FailedCount 是该账号当前失败记录数。
	FailedCount int64
}

// LedgerSummary 按状态汇总可见账号的回复账本计数。
type LedgerSummary struct {
	// Pending 是等待领取的记录数。
	Pending int64
	// Processing 是处理中的记录数。
	Processing int64
	// Sending 是发送中的记录数。
	Sending int64
	// Sent 是已发送完成的记录数。
	Sent int64
	// Skipped 是已跳过的记录数。
	Skipped int64
	// Superseded 是被替代的记录数。
	Superseded int64
	// Failed 是失败待处理的记录数。
	Failed int64
	// Uncertain 是发送结果不确定的记录数。
	Uncertain int64
	// NeedsReview 是需人工核对的记录数。
	NeedsReview int64
	// Total 是汇总覆盖的记录总数。
	Total int64
}

// OverviewResult 组合账号恢复进度列表与全局状态计数汇总。
type OverviewResult struct {
	// Accounts 是按最近恢复时间倒序排列的账号列表。
	Accounts []AccountOverview
	// Summary 是可见账号覆盖的回复账本状态汇总。
	Summary LedgerSummary
	// SchedulerEnabled 表示进程内恢复调度器当前是否已启用。
	SchedulerEnabled bool
}

// LedgerEntry 表示一条非敏感的回复处理账本元数据记录，不包含消息正文。
type LedgerEntry struct {
	// ID 是账本记录自增主键。
	ID int64
	// AccountID 是所属账号标识。
	AccountID string
	// ChatID 是所属会话标识。
	ChatID string
	// MessageKey 是消息幂等键。
	MessageKey string
	// ItemID 是关联商品标识。
	ItemID string
	// SenderID 是发送方用户标识。
	SenderID string
	// MessageSentAtMs 是消息发送时间的 Unix 毫秒时间戳。
	MessageSentAtMs int64
	// Source 是入账来源（ws 或 backfill）。
	Source string
	// Status 是当前处理状态。
	Status string
	// BatchKey 是连续消息合并回复批次标识。
	BatchKey string
	// AttemptCount 是累计领取尝试次数。
	AttemptCount int
	// ErrorKind 是脱敏后的错误分类或核对结论码。
	ErrorKind string
	// CreatedAtUnix 是记录创建的 Unix 秒时间戳。
	CreatedAtUnix int64
	// UpdatedAtUnix 是记录最后更新的 Unix 秒时间戳。
	UpdatedAtUnix int64
}

// TriggerResult 描述一次手动触发单账号恢复扫描的调度结果。
type TriggerResult struct {
	// AccountID 是目标账号标识。
	AccountID string
	// Status 是调度结果分类（scheduled/running/cooldown/disabled）。
	Status string
	// RetryAfterSeconds 是处于冷却期时建议等待的剩余秒数。
	RetryAfterSeconds int64
}

// Caller 标识发起查询或核对操作的用户身份。
type Caller struct {
	// UserID 是当前登录用户主键。
	UserID int64
	// IsAdmin 表示当前用户是否具有管理员权限。
	IsAdmin bool
}

// LedgerFilter 描述账本明细查询的筛选与分页参数。
type LedgerFilter struct {
	// AccountID 是可选的账号筛选条件。
	AccountID string
	// Status 是可选的状态筛选条件（空/attention/all 或具体状态值）。
	Status string
	// Limit 是单次返回条数上限。
	Limit int
}

// Store 是恢复后台应用服务依赖的最小持久化端口。
type Store interface {
	// AccountBelongsToUser 校验账号是否属于指定用户（管理员可跳过归属限制）。
	AccountBelongsToUser(ctx context.Context, userID int64, isAdmin bool, accountID string) (bool, error)
	// ListOverviewForUser 返回用户可见账号的恢复进度列表及账本状态汇总。
	ListOverviewForUser(ctx context.Context, userID int64, isAdmin bool, accountID string) ([]AccountOverview, LedgerSummary, error)
	// ListLedgerEntriesForUser 限量查询用户可见的回复账本明细。
	ListLedgerEntriesForUser(ctx context.Context, userID int64, isAdmin bool, accountID, status string, limit int) ([]LedgerEntry, error)
	// ResolveLedgerEntryForUser 条件更新可核对账本记录的状态与脱敏说明码。
	ResolveLedgerEntryForUser(ctx context.Context, userID int64, isAdmin bool, entryID int64, nextStatus, errorKind string, nowUnix int64) (LedgerEntry, error)
}

// Triggerer 是可选的账号级恢复扫描调度端口。
type Triggerer interface {
	// IsEnabled 返回恢复调度器当前是否已启用。
	IsEnabled() bool
	// ScheduleManual 按防重入和冷却规则安排一次单账号手动恢复扫描。
	ScheduleManual(accountID string) (status string, retryAfterSeconds int64)
}

// Service 提供恢复进度展示、异常账本核对收口与手动触发恢复扫描的应用服务。
type Service struct {
	// store 是必需的恢复后台持久化端口。
	store Store
	// triggerer 是可选的进程内恢复调度器端口。
	triggerer Triggerer
	// now 返回当前时间，便于单测控制时间戳。
	now func() time.Time
}

// NewService 构造恢复后台应用服务；store 为空时返回明确错误。
func NewService(store Store, triggerer Triggerer) (*Service, error) {
	if store == nil {
		return nil, errors.New("恢复后台存储端口未初始化")
	}
	return &Service{
		store:     store,
		triggerer: triggerer,
		now:       time.Now,
	}, nil
}

// GetOverview 返回调用方可见账号的恢复进度列表和账本状态汇总。
func (s *Service) GetOverview(ctx context.Context, caller Caller, accountID string) (OverviewResult, error) {
	if s == nil || s.store == nil {
		return OverviewResult{}, ErrUnavailable
	}
	// normalizedAccount 去除筛选条件首尾空白。
	normalizedAccount := strings.TrimSpace(accountID)
	// accounts 保存查询到的非敏感账号恢复进度。
	accounts, summary, err := s.store.ListOverviewForUser(ctx, caller.UserID, caller.IsAdmin, normalizedAccount)
	if err != nil {
		return OverviewResult{}, fmt.Errorf("读取恢复概览失败: %w", err)
	}
	if accounts == nil {
		accounts = make([]AccountOverview, 0)
	}
	// enabled 反映调度器当前是否已装配且开启。
	enabled := s.triggerer != nil && s.triggerer.IsEnabled()
	return OverviewResult{
		Accounts:         accounts,
		Summary:          summary,
		SchedulerEnabled: enabled,
	}, nil
}

// ListLedgerEntries 查询调用方可见的回复账本明细，校验状态白名单并钳位返回条数。
func (s *Service) ListLedgerEntries(ctx context.Context, caller Caller, filter LedgerFilter) ([]LedgerEntry, error) {
	if s == nil || s.store == nil {
		return nil, ErrUnavailable
	}
	// normalizedStatus 统一状态筛选值。
	normalizedStatus := strings.TrimSpace(filter.Status)
	if !isAllowedLedgerFilterStatus(normalizedStatus) {
		return nil, fmt.Errorf("%w: 不支持的状态筛选 %q", ErrInvalidInput, normalizedStatus)
	}
	// limit 钳位在默认与硬上限之间。
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultLedgerLimit
	}
	if limit > maxLedgerLimit {
		limit = maxLedgerLimit
	}
	// entries 保存查询到的账本记录列表。
	entries, err := s.store.ListLedgerEntriesForUser(ctx, caller.UserID, caller.IsAdmin, strings.TrimSpace(filter.AccountID), normalizedStatus, limit)
	if err != nil {
		return nil, fmt.Errorf("读取回复账本列表失败: %w", err)
	}
	if entries == nil {
		entries = make([]LedgerEntry, 0)
	}
	return entries, nil
}

// ResolveLedgerEntry 执行人工核对动作，将待核对/异常记录条件更新为目标状态。
func (s *Service) ResolveLedgerEntry(ctx context.Context, caller Caller, entryID int64, action string) (LedgerEntry, error) {
	if s == nil || s.store == nil {
		return LedgerEntry{}, ErrUnavailable
	}
	if entryID <= 0 {
		return LedgerEntry{}, fmt.Errorf("%w: 账本记录 ID 必须为正整数", ErrInvalidInput)
	}
	// nextStatus 保存目标账本状态。
	// errorKind 保存写入账本的脱敏人工结论码。
	nextStatus, errorKind, ok := mapResolutionAction(strings.TrimSpace(action))
	if !ok {
		return LedgerEntry{}, fmt.Errorf("%w: 不支持的核对动作 %q", ErrInvalidInput, strings.TrimSpace(action))
	}
	// nowUnix 是本次核对动作写入的 Unix 秒时间戳。
	nowUnix := s.now().Unix()
	// entry 保存核对更新后的账本记录。
	entry, err := s.store.ResolveLedgerEntryForUser(ctx, caller.UserID, caller.IsAdmin, entryID, nextStatus, errorKind, nowUnix)
	if err != nil {
		return LedgerEntry{}, err
	}
	return entry, nil
}

// TriggerAccountRecovery 在校验账号归属权限后，按防重入和冷却规则触发单账号恢复扫描。
func (s *Service) TriggerAccountRecovery(ctx context.Context, caller Caller, accountID string) (TriggerResult, error) {
	if s == nil || s.store == nil {
		return TriggerResult{}, ErrUnavailable
	}
	// normalizedAccount 去除账号标识首尾空白。
	normalizedAccount := strings.TrimSpace(accountID)
	if normalizedAccount == "" {
		return TriggerResult{}, fmt.Errorf("%w: 账号 ID 不能为空", ErrInvalidInput)
	}
	// belongs 确认目标账号存在且对调用方可见。
	belongs, checkErr := s.store.AccountBelongsToUser(ctx, caller.UserID, caller.IsAdmin, normalizedAccount)
	if checkErr != nil {
		return TriggerResult{}, fmt.Errorf("校验账号权限失败: %w", checkErr)
	}
	if !belongs {
		return TriggerResult{}, ErrNotFound
	}
	if s.triggerer == nil || !s.triggerer.IsEnabled() {
		return TriggerResult{}, ErrUnavailable
	}
	// status 与 retryAfter 记录本次手动调度的防重入/冷却反馈。
	status, retryAfter := s.triggerer.ScheduleManual(normalizedAccount)
	if status == "" {
		status = TriggerStatusDisabled
	}
	if status == TriggerStatusDisabled {
		return TriggerResult{}, ErrUnavailable
	}
	return TriggerResult{
		AccountID:         normalizedAccount,
		Status:            status,
		RetryAfterSeconds: retryAfter,
	}, nil
}

// mapResolutionAction 将人工核对动作映射为目标账本状态与脱敏原因码。
func mapResolutionAction(action string) (string, string, bool) {
	switch action {
	case ResolutionMarkSent:
		return LedgerStatusSent, "manual_sent", true
	case ResolutionMarkSkipped:
		return LedgerStatusSkipped, "manual_skipped", true
	case ResolutionAllowRetry:
		return LedgerStatusPending, "manual_retry_allowed", true
	default:
		return "", "", false
	}
}

// isAllowedLedgerFilterStatus 校验账本明细查询允许的状态筛选参数。
func isAllowedLedgerFilterStatus(status string) bool {
	switch status {
	case "", "attention", "all",
		LedgerStatusPending, LedgerStatusProcessing, LedgerStatusSending,
		LedgerStatusSent, LedgerStatusSkipped, LedgerStatusSuperseded,
		LedgerStatusFailed, LedgerStatusUncertain, LedgerStatusNeedsReview:
		return true
	default:
		return false
	}
}
