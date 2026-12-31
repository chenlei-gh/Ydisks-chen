package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ErrAIBudgetExceeded 表示账号的 AI 调用次数或累计耗时预算已耗尽，本次模型请求不得发出。
var ErrAIBudgetExceeded = errors.New("AI 调用预算已耗尽")

// AIBudgetScopeType 是预算计数器的作用域类型：chat 按会话累计，message 按单条买家消息累计。
type AIBudgetScopeType string

// 预算作用域类型常量；取值与 ai_budget_counters.scope_type 列一致。
const (
	// AIBudgetScopeChat 表示按会话累计的预算作用域。
	AIBudgetScopeChat AIBudgetScopeType = "chat"
	// AIBudgetScopeMessage 表示按单条买家消息累计的预算作用域。
	AIBudgetScopeMessage AIBudgetScopeType = "message"
)

// AIBudgetLimits 是一次模型请求需要满足的账号级预算上限；0 表示该维度不限制。
type AIBudgetLimits struct {
	// MaxCallsPerChat 是单个会话允许的累计模型调用次数上限。
	MaxCallsPerChat int
	// MaxCallsPerMessage 是单条买家消息允许的累计模型调用次数上限（含重试）。
	MaxCallsPerMessage int
	// MaxDurationMSPerChat 是单个会话允许的累计模型请求耗时上限（毫秒）。
	MaxDurationMSPerChat int64
	// MaxDurationMSPerMessage 是单条买家消息允许的累计模型请求耗时上限（毫秒）。
	MaxDurationMSPerMessage int64
}

// AIBudgetScope 是预算计数器的一个作用域定位：作用域类型 + 作用域标识。
type AIBudgetScope struct {
	// ScopeType 是作用域类型，必须是 chat 或 message。
	ScopeType AIBudgetScopeType
	// ScopeID 是会话标识、消息标识或其不可逆哈希；不得包含消息原文。
	ScopeID string
}

// AIBudgetReservation 是一次成功预留的结果，后续结算必须原样回传 GrantMS。
type AIBudgetReservation struct {
	// Chat 是本次预留涉及的会话作用域。
	Chat AIBudgetScope
	// Message 是本次预留涉及的消息作用域。
	Message AIBudgetScope
	// GrantMS 是本次请求允许消耗的最大耗时（毫秒），受会话与消息剩余耗时共同约束。
	GrantMS int64
}

// AIBudget 以原子事务维护账号级 AI 调用预算计数器。
type AIBudget struct {
	DB      *sql.DB
	Dialect Dialect
}

// AIBudgetMaxGrantMS 是单次请求可预留的耗时上限，与引擎侧模型请求总超时保持一致。
const AIBudgetMaxGrantMS int64 = 30_000

// Reserve 在单个短事务内为一次模型尝试预留调用次数和耗时；任一作用域不足时整体回滚。
// 预留成功后 calls 加一且 reserved_ms 增加 GrantMS；失败或取消的请求也不会返还调用次数。
// MySQL 建行同样使用自赋值 ON DUPLICATE KEY UPDATE 消除 S→X 死锁，并共享 8 次上限的死锁/序列化冲突有界重试；
// 额度耗尽与其它数据库错误语义不变（fail-closed）。该方法不执行任何网络 I/O，事务只在本地数据库内短暂持有。
func (b *AIBudget) Reserve(ctx context.Context, cookieID string, chatScope, messageScope AIBudgetScope, limits AIBudgetLimits) (*AIBudgetReservation, error) {
	return reserveBudgetWithRetry(ctx, func(callCtx context.Context) (*AIBudgetReservation, error) { // callCtx 是单次预留事务及其重试退避共享的上下文。
		return b.reserveOnce(callCtx, cookieID, chatScope, messageScope, limits)
	})
}

// reserveOnce 执行一次完整的账号级预算预留事务，不负责跨事务重试。
func (b *AIBudget) reserveOnce(ctx context.Context, cookieID string, chatScope, messageScope AIBudgetScope, limits AIBudgetLimits) (*AIBudgetReservation, error) {
	if b == nil || b.DB == nil {
		return nil, errors.New("AI 预算存储未初始化")
	}
	cookieID = strings.TrimSpace(cookieID)
	chatScope.ScopeID = strings.TrimSpace(chatScope.ScopeID)
	messageScope.ScopeID = strings.TrimSpace(messageScope.ScopeID)
	if cookieID == "" {
		return nil, errors.New("AI 预算缺少账号")
	}
	if chatScope.ScopeID == "" || messageScope.ScopeID == "" {
		return nil, errors.New("AI 预算缺少作用域标识")
	}
	// tx 保证会话与消息两个作用域的预留要么同时成功，要么同时不生效；err 是事务创建错误。
	tx, err := b.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// now 是本次预留写入的 Unix 时间戳。
	now := time.Now().UTC().Unix()
	// scopes 按固定顺序（先会话后消息）处理，保证并发预留不会形成相反的加锁顺序。
	scopes := []AIBudgetScope{chatScope, messageScope}
	for _, scope := range scopes { // scope 是当前正在确保存在并扣减的预算作用域。
		if _, err = tx.ExecContext(ctx, b.insertIgnoreSQL(), cookieID, string(scope.ScopeType), scope.ScopeID, now); err != nil {
			return nil, err
		}
	}
	// grantMS 是本次允许消耗的耗时上限，依次被会话与消息剩余耗时收紧。
	grantMS := AIBudgetMaxGrantMS
	// 第一阶段：读取每个作用域的已用与在途耗时，把预留收紧到各作用域的剩余额度。
	for _, scope := range scopes { // scope 是当前读取剩余耗时的作用域。
		// maxDurationMS 是当前作用域的耗时上限，0 表示不限制。
		var maxDurationMS int64
		if scope.ScopeType == AIBudgetScopeChat {
			maxDurationMS = limits.MaxDurationMSPerChat
		} else {
			maxDurationMS = limits.MaxDurationMSPerMessage
		}
		if maxDurationMS <= 0 {
			continue
		}
		// usedMS 是当前作用域已结算与在途预留的耗时之和。
		var usedMS int64
		if err = tx.QueryRowContext(ctx, `SELECT duration_ms+reserved_ms FROM ai_budget_counters
			WHERE cookie_id=? AND scope_type=? AND scope_id=?`, cookieID, string(scope.ScopeType), scope.ScopeID).Scan(&usedMS); err != nil {
			return nil, err
		}
		// remaining 是扣除已用耗时后该作用域还允许的额度。
		remaining := maxDurationMS - usedMS
		if remaining <= 0 {
			return nil, ErrAIBudgetExceeded
		}
		if remaining < grantMS {
			grantMS = remaining
		}
	}
	// 第二阶段：以收紧后的预留值对每个作用域执行带调用次数前置条件的原子扣减。
	for _, scope := range scopes { // scope 是当前正在条件扣减的预算作用域。
		// maxCalls 是当前作用域允许的累计调用次数上限，0 表示不限制；该条件在 UPDATE 语句中原子复核，防止并发读后超额。
		var maxCalls int
		// maxDurationMS 是当前作用域允许的累计耗时上限（毫秒，含已结算与在途预留），0 表示不限制；同样在 UPDATE 语句中原子复核。
		var maxDurationMS int64
		if scope.ScopeType == AIBudgetScopeChat {
			maxCalls, maxDurationMS = limits.MaxCallsPerChat, limits.MaxDurationMSPerChat
		} else {
			maxCalls, maxDurationMS = limits.MaxCallsPerMessage, limits.MaxDurationMSPerMessage
		}
		// result 是带前置条件的原子扣减：仅当调用次数和剩余耗时同时满足时才会生效。
		result, err := tx.ExecContext(ctx, `
			UPDATE ai_budget_counters
			   SET calls=calls+1, reserved_ms=reserved_ms+?, updated_at_unix=?
			 WHERE cookie_id=? AND scope_type=? AND scope_id=?
			   AND (?<=0 OR calls<?)
			   AND (?<=0 OR duration_ms+reserved_ms+?<=?)`,
			grantMS, now, cookieID, string(scope.ScopeType), scope.ScopeID,
			maxCalls, maxCalls, maxDurationMS, grantMS, maxDurationMS)
		if err != nil {
			return nil, err
		}
		// affected 表示条件扣减是否命中；零表示该作用域调用次数已耗尽。
		affected, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if affected != 1 {
			return nil, ErrAIBudgetExceeded
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &AIBudgetReservation{Chat: chatScope, Message: messageScope, GrantMS: grantMS}, nil
}

// Settle 在请求结束后结算一次预留：释放预留耗时并按实际耗时（封顶到预留值）累计已消耗耗时。
// 结算失败只返回错误，由调用方决定记录告警；预留不会被静默丢弃，保证 fail-closed。
func (b *AIBudget) Settle(ctx context.Context, cookieID string, reservation AIBudgetReservation, actualMS int64) error {
	if b == nil || b.DB == nil {
		return errors.New("AI 预算存储未初始化")
	}
	cookieID = strings.TrimSpace(cookieID)
	if cookieID == "" {
		return errors.New("AI 预算缺少账号")
	}
	if actualMS < 0 {
		actualMS = 0
	}
	// chargedMS 是计入累计耗时的数值，实际耗时超过预留时按预留封顶，保证累计不超预算。
	chargedMS := actualMS
	if chargedMS > reservation.GrantMS {
		chargedMS = reservation.GrantMS
	}
	// tx 保证会话与消息两个作用域的结算要么同时生效，要么同时不生效。
	tx, err := b.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// now 是本次结算写入的 Unix 时间戳。
	now := time.Now().UTC().Unix()
	// scopes 按与预留一致的固定顺序结算。
	scopes := []AIBudgetScope{reservation.Chat, reservation.Message}
	for _, scope := range scopes { // scope 是当前正在结算的预算作用域。
		if _, err = tx.ExecContext(ctx, `
			UPDATE ai_budget_counters
			   SET reserved_ms=CASE WHEN reserved_ms>? THEN reserved_ms-? ELSE 0 END,
			       duration_ms=duration_ms+?, updated_at_unix=?
			 WHERE cookie_id=? AND scope_type=? AND scope_id=?`,
			reservation.GrantMS, reservation.GrantMS, chargedMS, now,
			cookieID, string(scope.ScopeType), scope.ScopeID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AIBudgetCounter 是单个预算作用域的当前计数快照，仅供诊断与测试使用。
type AIBudgetCounter struct {
	// Calls 是该作用域累计预留的调用次数。
	Calls int
	// DurationMS 是该作用域已结算的累计耗时（毫秒）。
	DurationMS int64
	// ReservedMS 是该作用域尚未结算的在途预留耗时（毫秒）。
	ReservedMS int64
}

// Counters 返回账号在指定作用域集合上的当前预算计数；不存在的行不出现在结果中。
func (b *AIBudget) Counters(ctx context.Context, cookieID string, scopes []AIBudgetScope) (map[AIBudgetScopeType]AIBudgetCounter, error) {
	if b == nil || b.DB == nil {
		return nil, errors.New("AI 预算存储未初始化")
	}
	// result 按作用域类型汇总当前账号的预算计数。
	result := make(map[AIBudgetScopeType]AIBudgetCounter)
	for _, scope := range scopes { // scope 是当前查询的预算作用域。
		// counter 保存单个作用域的 calls、duration_ms 和 reserved_ms。
		var counter AIBudgetCounter
		// err 是查询单个作用域预算计数行的错误；sql.ErrNoRows 表示该作用域尚无计数行，按跳过处理。
		err := b.DB.QueryRowContext(ctx, `SELECT calls,duration_ms,reserved_ms FROM ai_budget_counters
			WHERE cookie_id=? AND scope_type=? AND scope_id=?`, cookieID, string(scope.ScopeType), scope.ScopeID).Scan(&counter.Calls, &counter.DurationMS, &counter.ReservedMS)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		result[scope.ScopeType] = counter
	}
	return result, nil
}

// PruneIdleCounters 删除最后活动时间早于 before（Unix 秒）的空闲预算计数器并返回删除行数，用于控制表体增长。
// 只删除没有任何在途预留的行：有在途预留的作用域可能对应尚未结束的请求，不得被清理重置预算。
// 空闲会话的计数被删除后，该会话再次收到消息时会重新获得完整预算；活跃会话不受影响。
func (b *AIBudget) PruneIdleCounters(ctx context.Context, before int64) (int64, error) {
	if b == nil || b.DB == nil {
		return 0, errors.New("AI 预算存储未初始化")
	}
	// result、execErr 保存删除结果及执行错误。
	result, execErr := b.DB.ExecContext(ctx, `DELETE FROM ai_budget_counters WHERE updated_at_unix<? AND reserved_ms<=0`, before)
	if execErr != nil {
		return 0, execErr
	}
	// removed 是实际删除的行数；读取失败时按 0 处理，删除本身已经生效。
	removed, rowsErr := result.RowsAffected()
	if rowsErr != nil {
		return 0, rowsErr
	}
	return removed, nil
}

// insertIgnoreSQL 返回三方言兼容的预算计数器"不存在则创建"语句。
// MySQL 分支说明与 ResaleAIBudget.insertIgnoreSQL 一致：避免 INSERT IGNORE 的共享锁升级死锁。
func (b *AIBudget) insertIgnoreSQL() string {
	if b.Dialect == DialectMySQL {
		return `INSERT INTO ai_budget_counters (cookie_id,scope_type,scope_id,calls,duration_ms,reserved_ms,updated_at_unix)
			VALUES (?,?,?,0,0,0,?) ON DUPLICATE KEY UPDATE cookie_id=cookie_id`
	}
	return dialectInsertIgnorePrefix(b.Dialect) + ` INTO ai_budget_counters (cookie_id,scope_type,scope_id,calls,duration_ms,reserved_ms,updated_at_unix)
		VALUES (?,?,?,0,0,0,?)` + dialectInsertIgnore(b.Dialect, []string{"cookie_id", "scope_type", "scope_id"})
}
