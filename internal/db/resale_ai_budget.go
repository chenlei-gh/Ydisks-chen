package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrResaleAIBudgetExceeded 表示该使用者的转卖 AI 调用次数或累计耗时预算已耗尽，本次模型请求不得发出。
// 调用方必须把它当作「静默降级」信号而不是系统错误：不得记账、不得上抛为故障。
var ErrResaleAIBudgetExceeded = errors.New("转卖 AI 调用预算已耗尽")

// ResaleAIBudgetScopeType 是转卖预算计数器的作用域类型。
// 作用域类型只描述「按什么粒度累计」，取值必须与 resale_ai_budget_counters.scope_type 列一致且不超过 16 字符。
type ResaleAIBudgetScopeType string

// 转卖预算作用域类型常量；刻意不复用账号级的 chat/message：转卖没有会话概念，
// 混用会让清理任务与诊断输出无法区分账号级与使用者级计数器。
const (
	// ResaleAIBudgetScopeSession 表示按一次使用者的操作会话累计（同一批次录入或同一次草稿生成会话）。
	ResaleAIBudgetScopeSession ResaleAIBudgetScopeType = "session"
	// ResaleAIBudgetScopeRequest 表示按单次转卖 AI 请求累计（一次解析或一次写稿）。
	ResaleAIBudgetScopeRequest ResaleAIBudgetScopeType = "request"
)

// ResaleAIBudgetLimits 是一次转卖模型请求需要满足的使用者级预算上限；0 或负数表示该维度不限制。
// 四个上限全部为 0 时调用方应当完全不启用预算闸门（默认不受限），避免开箱即被熔断。
type ResaleAIBudgetLimits struct {
	// MaxCallsPerSession 是单个操作会话允许的累计模型调用次数上限。
	MaxCallsPerSession int
	// MaxCallsPerRequest 是单次转卖 AI 请求允许的累计模型调用次数上限。
	MaxCallsPerRequest int
	// MaxDurationMSPerSession 是单个操作会话允许的累计模型请求耗时上限（毫秒）。
	MaxDurationMSPerSession int64
	// MaxDurationMSPerRequest 是单次转卖 AI 请求允许的累计模型请求耗时上限（毫秒）。
	MaxDurationMSPerRequest int64
}

// Unrestricted 判断四个上限是否全部不限制；为真时调用方必须跳过预算闸门，不做任何预留与结算。
// 判据是「全部 ≤0」而不是「全部为 0」：负数上限同样无法解释为可用额度，按不受限处理比拒绝请求更安全。
func (l ResaleAIBudgetLimits) Unrestricted() bool {
	return l.MaxCallsPerSession <= 0 && l.MaxCallsPerRequest <= 0 &&
		l.MaxDurationMSPerSession <= 0 && l.MaxDurationMSPerRequest <= 0
}

// ResaleAIBudgetScope 是转卖预算计数器的一个作用域定位：作用域类型 + 作用域标识。
type ResaleAIBudgetScope struct {
	// ScopeType 是作用域类型，必须是 session 或 request。
	ScopeType ResaleAIBudgetScopeType
	// ScopeID 是会话或请求标识或其不可逆哈希；不得包含粘贴原文、提示词或任何凭证。
	ScopeID string
}

// ResaleAIBudgetReservation 是一次成功预留的结果，后续结算必须原样回传 GrantMS。
type ResaleAIBudgetReservation struct {
	// Session 是本次预留涉及的会话作用域。
	Session ResaleAIBudgetScope
	// Request 是本次预留涉及的请求作用域。
	Request ResaleAIBudgetScope
	// GrantMS 是本次请求允许消耗的最大耗时（毫秒），受会话与请求剩余耗时共同约束。
	GrantMS int64
}

// ResaleAIBudget 以原子事务维护使用者级转卖 AI 调用预算计数器。
type ResaleAIBudget struct {
	// DB 是本预算使用的数据库连接池；由组合根装配，方法在未装配时必须拒绝而不是触碰数据库。
	DB *sql.DB
	// Dialect 决定「不存在则创建」语句的方言形态（MySQL 用 INSERT IGNORE，其余用 ON CONFLICT）。
	Dialect Dialect
}

// ResaleAIBudgetMaxGrantMS 是单次请求可预留的耗时上限，与转卖适配器侧模型请求总超时保持一致。
const ResaleAIBudgetMaxGrantMS int64 = 30_000

// Reserve 在单个短事务内为一次转卖模型尝试预留调用次数和耗时；任一作用域不足时整体回滚。
// 预留成功后 calls 加一且 reserved_ms 增加 GrantMS；失败或取消的请求也不会返还调用次数。
// MySQL 建行使用 ON DUPLICATE KEY UPDATE 直接获取排他锁，并对死锁/序列化冲突整事务回滚后最多重试 8 次；
// 额度耗尽与非冲突类数据库错误不重试，后者保持原样 fail-closed 返回。
// 该方法不执行任何网络 I/O，事务只在本地数据库内短暂持有；userID 必须为正数且两个作用域标识都必须非空。
func (b *ResaleAIBudget) Reserve(ctx context.Context, userID int64, sessionScope, requestScope ResaleAIBudgetScope, limits ResaleAIBudgetLimits) (*ResaleAIBudgetReservation, error) {
	return reserveBudgetWithRetry(ctx, func(callCtx context.Context) (*ResaleAIBudgetReservation, error) { // callCtx 是单次预留事务及其重试退避共享的上下文。
		return b.reserveOnce(callCtx, userID, sessionScope, requestScope, limits)
	})
}

// reserveOnce 执行一次完整的转卖预算预留事务，不负责跨事务重试。
func (b *ResaleAIBudget) reserveOnce(ctx context.Context, userID int64, sessionScope, requestScope ResaleAIBudgetScope, limits ResaleAIBudgetLimits) (*ResaleAIBudgetReservation, error) {
	if b == nil || b.DB == nil {
		return nil, errors.New("转卖 AI 预算存储未初始化")
	}
	sessionScope.ScopeID = strings.TrimSpace(sessionScope.ScopeID)
	requestScope.ScopeID = strings.TrimSpace(requestScope.ScopeID)
	if userID <= 0 {
		return nil, ErrInvalidUserID
	}
	if sessionScope.ScopeID == "" || requestScope.ScopeID == "" {
		return nil, errors.New("转卖 AI 预算缺少作用域标识")
	}
	// tx 保证会话与请求两个作用域的预留要么同时成功，要么同时不生效；err 是事务创建错误。
	tx, err := b.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// now 是本次预留写入的 Unix 时间戳。
	now := time.Now().UTC().Unix()
	// scopes 按固定顺序（先会话后请求）处理，保证并发预留不会形成相反的加锁顺序。
	scopes := []ResaleAIBudgetScope{sessionScope, requestScope}
	for _, scope := range scopes { // scope 是当前正在确保存在并扣减的预算作用域。
		if _, err = tx.ExecContext(ctx, b.insertIgnoreSQL(), userID, string(scope.ScopeType), scope.ScopeID, now); err != nil {
			return nil, err
		}
	}
	// grantMS 是本次允许消耗的耗时上限，依次被会话与请求剩余耗时收紧。
	grantMS := ResaleAIBudgetMaxGrantMS
	// 第一阶段：读取每个作用域的已用与在途耗时，把预留收紧到各作用域的剩余额度。
	for _, scope := range scopes { // scope 是当前读取剩余耗时的作用域。
		// maxDurationMS 是当前作用域的耗时上限，0 表示不限制。
		var maxDurationMS int64
		if scope.ScopeType == ResaleAIBudgetScopeSession {
			maxDurationMS = limits.MaxDurationMSPerSession
		} else {
			maxDurationMS = limits.MaxDurationMSPerRequest
		}
		if maxDurationMS <= 0 {
			continue
		}
		// usedMS 是当前作用域已结算与在途预留的耗时之和。
		var usedMS int64
		if err = tx.QueryRowContext(ctx, `SELECT duration_ms+reserved_ms FROM resale_ai_budget_counters
			WHERE user_id=? AND scope_type=? AND scope_id=?`, userID, string(scope.ScopeType), scope.ScopeID).Scan(&usedMS); err != nil {
			return nil, err
		}
		// remaining 是扣除已用耗时后该作用域还允许的额度。
		remaining := maxDurationMS - usedMS
		if remaining <= 0 {
			return nil, ErrResaleAIBudgetExceeded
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
		if scope.ScopeType == ResaleAIBudgetScopeSession {
			maxCalls, maxDurationMS = limits.MaxCallsPerSession, limits.MaxDurationMSPerSession
		} else {
			maxCalls, maxDurationMS = limits.MaxCallsPerRequest, limits.MaxDurationMSPerRequest
		}
		// result 是带前置条件的原子扣减：仅当调用次数和剩余耗时同时满足时才会生效。
		result, err := tx.ExecContext(ctx, `
			UPDATE resale_ai_budget_counters
			   SET calls=calls+1, reserved_ms=reserved_ms+?, updated_at_unix=?
			 WHERE user_id=? AND scope_type=? AND scope_id=?
			   AND (?<=0 OR calls<?)
			   AND (?<=0 OR duration_ms+reserved_ms+?<=?)`,
			grantMS, now, userID, string(scope.ScopeType), scope.ScopeID,
			maxCalls, maxCalls, maxDurationMS, grantMS, maxDurationMS)
		if err != nil {
			return nil, err
		}
		// affected 表示条件扣减是否命中；零表示该作用域调用次数或耗时额度已耗尽。
		affected, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if affected != 1 {
			return nil, ErrResaleAIBudgetExceeded
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &ResaleAIBudgetReservation{Session: sessionScope, Request: requestScope, GrantMS: grantMS}, nil
}

// Settle 在请求结束后结算一次预留：释放预留耗时并按实际耗时（封顶到预留值）累计已消耗耗时。
// 结算失败只返回错误，由调用方决定记录告警；预留不会被静默丢弃，保证 fail-closed。
func (b *ResaleAIBudget) Settle(ctx context.Context, userID int64, reservation ResaleAIBudgetReservation, actualMS int64) error {
	if b == nil || b.DB == nil {
		return errors.New("转卖 AI 预算存储未初始化")
	}
	if userID <= 0 {
		return ErrInvalidUserID
	}
	if actualMS < 0 {
		actualMS = 0
	}
	// chargedMS 是计入累计耗时的数值，实际耗时超过预留时按预留封顶，保证累计不超预算。
	chargedMS := actualMS
	if chargedMS > reservation.GrantMS {
		chargedMS = reservation.GrantMS
	}
	// tx 保证会话与请求两个作用域的结算要么同时生效，要么同时不生效。
	tx, err := b.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// now 是本次结算写入的 Unix 时间戳。
	now := time.Now().UTC().Unix()
	// scopes 按与预留一致的固定顺序结算。
	scopes := []ResaleAIBudgetScope{reservation.Session, reservation.Request}
	for _, scope := range scopes { // scope 是当前正在结算的预算作用域。
		if _, err = tx.ExecContext(ctx, `
			UPDATE resale_ai_budget_counters
			   SET reserved_ms=CASE WHEN reserved_ms>? THEN reserved_ms-? ELSE 0 END,
			       duration_ms=duration_ms+?, updated_at_unix=?
			 WHERE user_id=? AND scope_type=? AND scope_id=?`,
			reservation.GrantMS, reservation.GrantMS, chargedMS, now,
			userID, string(scope.ScopeType), scope.ScopeID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ResaleAIBudgetCounter 是单个预算作用域的当前计数快照，仅供诊断与测试使用。
type ResaleAIBudgetCounter struct {
	// Calls 是该作用域累计预留的调用次数。
	Calls int
	// DurationMS 是该作用域已结算的累计耗时（毫秒）。
	DurationMS int64
	// ReservedMS 是该作用域尚未结算的在途预留耗时（毫秒）。
	ReservedMS int64
}

// Counters 返回该使用者在指定作用域集合上的当前预算计数；不存在的行不出现在结果中。
// 结果按作用域类型聚合：同一类型传入多个作用域时后读到的行会覆盖先读到的行，调用方需要逐行核对时必须直接查表。
func (b *ResaleAIBudget) Counters(ctx context.Context, userID int64, scopes []ResaleAIBudgetScope) (map[ResaleAIBudgetScopeType]ResaleAIBudgetCounter, error) {
	if b == nil || b.DB == nil {
		return nil, errors.New("转卖 AI 预算存储未初始化")
	}
	if userID <= 0 {
		return nil, ErrInvalidUserID
	}
	// result 按作用域类型汇总该使用者的预算计数。
	result := make(map[ResaleAIBudgetScopeType]ResaleAIBudgetCounter)
	for _, scope := range scopes { // scope 是当前查询的预算作用域。
		// counter 保存单个作用域的 calls、duration_ms 和 reserved_ms。
		var counter ResaleAIBudgetCounter
		// err 是查询单个作用域预算计数行的错误；sql.ErrNoRows 表示该作用域尚无计数行，按跳过处理。
		err := b.DB.QueryRowContext(ctx, `SELECT calls,duration_ms,reserved_ms FROM resale_ai_budget_counters
			WHERE user_id=? AND scope_type=? AND scope_id=?`, userID, string(scope.ScopeType), scope.ScopeID).Scan(&counter.Calls, &counter.DurationMS, &counter.ReservedMS)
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

// PruneIdleCounters 删除最后活动时间早于 before（Unix 秒）的空闲转卖预算计数器并返回删除行数，用于控制表体增长。
// 只删除没有任何在途预留的行：有在途预留的作用域可能对应尚未结束的请求，不得被清理重置预算。
// 空闲作用域的计数被删除后再次使用时重新获得完整预算；活跃作用域不受影响。
func (b *ResaleAIBudget) PruneIdleCounters(ctx context.Context, before int64) (int64, error) {
	if b == nil || b.DB == nil {
		return 0, errors.New("转卖 AI 预算存储未初始化")
	}
	// result、execErr 保存删除结果及执行错误。
	result, execErr := b.DB.ExecContext(ctx, `DELETE FROM resale_ai_budget_counters WHERE updated_at_unix<? AND reserved_ms<=0`, before)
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

// insertIgnoreSQL 返回三方言兼容的转卖预算计数器「不存在则创建」语句。
// MySQL 用自赋值 ON DUPLICATE KEY UPDATE 而非 INSERT IGNORE：后者在唯一键冲突时对既有行加共享锁并持有至提交，
// 并发事务随后 UPDATE 同一行升级排他锁会形成 S→X 死锁（Error 1213）；自赋值不改动计数列与主键，直接按固定顺序争用排他锁。
func (b *ResaleAIBudget) insertIgnoreSQL() string {
	if b.Dialect == DialectMySQL {
		return `INSERT INTO resale_ai_budget_counters (user_id,scope_type,scope_id,calls,duration_ms,reserved_ms,updated_at_unix)
			VALUES (?,?,?,0,0,0,?) ON DUPLICATE KEY UPDATE user_id=user_id`
	}
	return dialectInsertIgnorePrefix(b.Dialect) + ` INTO resale_ai_budget_counters (user_id,scope_type,scope_id,calls,duration_ms,reserved_ms,updated_at_unix)
		VALUES (?,?,?,0,0,0,?)` + dialectInsertIgnore(b.Dialect, []string{"user_id", "scope_type", "scope_id"})
}

// 预算预留并发冲突重试参数：固定 8 次上限避免重试放大数据库负载，10ms 退避让持锁短事务先完成提交。
const (
	// budgetReserveMaxAttempts 是单次 Reserve 含首次尝试在内的最大事务执行次数。
	budgetReserveMaxAttempts = 8
	// budgetReserveRetryDelay 是相邻两次预留事务重试之间的固定退避时长。
	budgetReserveRetryDelay = 10 * time.Millisecond
)

// reserveBudgetWithRetry 在单次预留事务遇到死锁或序列化冲突回滚后做有界重试；重试全程不持有数据库连接或锁。
func reserveBudgetWithRetry[T any](ctx context.Context, run func(context.Context) (*T, error)) (*T, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// lastErr 保存上一次冲突尝试返回的错误，用于重试全部耗尽后返回原始数据库错误。
	var lastErr error
	// attempt 是当前事务尝试序号，上限 budgetReserveMaxAttempts 次。
	for attempt := 0; attempt < budgetReserveMaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil { // err 是本轮回退尝试前已生效的调用方取消或超时原因。
			return nil, err
		}
		// result、err 是本轮完整预留事务的结果与错误；非冲突错误直接返回不等待。
		result, err := run(ctx)
		if err == nil || !isBudgetReserveRetryable(err) {
			return result, err
		}
		lastErr = err
		if attempt+1 >= budgetReserveMaxAttempts {
			break
		}
		// timer 是本次退避定时器；通过 select 监听 ctx.Done 保证取消即时生效且显式 Stop 释放资源。
		timer := time.NewTimer(budgetReserveRetryDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return nil, lastErr
}

// isBudgetReserveRetryable 判断错误是否属于可安全整事务重放的死锁或序列化冲突。
// 额度耗尽哨兵与连接/权限/SQL 语法错误绝不返回 true，避免把预算拒绝或真实故障误判为可重试。
func isBudgetReserveRetryable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	// mysqlErr 是 MySQL 驱动错误：1213 死锁、1205 锁等待超时均只影响当前事务，整事务回滚后可重试。
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1213 || mysqlErr.Number == 1205
	}
	// pgErr 是 PostgreSQL 错误：40001 序列化失败、40P01 死锁检测同样可整事务重放。
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "40001" || pgErr.Code == "40P01"
	}
	return false
}
