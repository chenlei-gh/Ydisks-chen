package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

// TestIsBudgetReserveRetryableClassification 覆盖预算死锁重试判定的全部错误分类与包装穿透分支。
func TestIsBudgetReserveRetryableClassification(t *testing.T) {
	// cases 枚举不应重试的错误与必须重试的数据库并发冲突错误。
	cases := []struct {
		// name 是当前子用例名称。
		name string
		// err 是输入的原始错误。
		err error
		// want 是期望的判定结果。
		want bool
	}{
		{name: "nil error", err: nil, want: false},
		{name: "budget exceeded sentinel", err: ErrResaleAIBudgetExceeded, want: false},
		{name: "account budget exceeded sentinel", err: ErrAIBudgetExceeded, want: false},
		{name: "context canceled", err: context.Canceled, want: false},
		{name: "context deadline exceeded", err: context.DeadlineExceeded, want: false},
		{name: "plain sql error", err: errors.New("connection refused"), want: false},
		{name: "mysql duplicate key 1062 not retried", err: &mysql.MySQLError{Number: 1062, Message: "Duplicate entry"}, want: false},
		{name: "mysql deadlock 1213 retried", err: &mysql.MySQLError{Number: 1213, Message: "Deadlock found"}, want: true},
		{name: "mysql lock wait timeout 1205 retried", err: &mysql.MySQLError{Number: 1205, Message: "Lock wait timeout exceeded"}, want: true},
		{name: "postgres unique 23505 not retried", err: &pgconn.PgError{Code: "23505"}, want: false},
		{name: "postgres serialization 40001 retried", err: &pgconn.PgError{Code: "40001"}, want: true},
		{name: "postgres deadlock 40P01 retried", err: &pgconn.PgError{Code: "40P01"}, want: true},
	}
	// tc 保存当前遍历的错误分类子用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// got 是分类函数对原始输入错误的判定结果。
			if got := isBudgetReserveRetryable(tc.err); got != tc.want {
				t.Fatalf("原始错误判定=%v, want %v", got, tc.want)
			}
			if tc.err != nil {
				// wrappedErr 用标准 %w 包装错误，验证 errors.As 穿透 fmt 包装链。
				wrappedErr := fmt.Errorf("事务包装: %w", tc.err)
				// got 是分类函数对包装后错误的穿透判定结果。
				if got := isBudgetReserveRetryable(wrappedErr); got != tc.want {
					t.Fatalf("%%w 包装后判定=%v, want %v", got, tc.want)
				}
			}
		})
	}
}

// TestReserveBudgetWithRetryBranches 覆盖有界重试循环的成功、耗尽、立即失败与取消退避全部分支。
func TestReserveBudgetWithRetryBranches(t *testing.T) {
	// ctx 是测试基础上下文。
	ctx := context.Background()

	t.Run("nil ctx succeeds on first call", func(t *testing.T) {
		// nilCtx 用变量承载 nil 上下文，验证生产代码对空上下文的兜底且不触发 SA1012。
		var nilCtx context.Context
		// calls 统计 run 回调被调用的次数。
		var calls int
		res, err := reserveBudgetWithRetry(nilCtx, func(context.Context) (*int, error) { // run 模拟第一次即成功的预留。
			calls++
			// v 是首次成功回调返回的模拟预留结果值。
			v := 42
			return &v, nil
		})
		if err != nil || res == nil || *res != 42 || calls != 1 {
			t.Fatalf("首次成功应原样返回且只调用 1 次: res=%v err=%v calls=%d", res, err, calls)
		}
	})

	t.Run("deadlock then success retries bounded times", func(t *testing.T) {
		// calls 记录尝试次数。
		var calls int
		res, err := reserveBudgetWithRetry(ctx, func(context.Context) (*int, error) { // run 前 3 次返回死锁，第 4 次成功。
			calls++
			if calls < 4 {
				return nil, &mysql.MySQLError{Number: 1213}
			}
			// v 是第 4 次重试成功后返回的模拟预留结果值。
			v := 7
			return &v, nil
		})
		if err != nil || res == nil || *res != 7 || calls != 4 {
			t.Fatalf("第 4 次应成功且共尝试 4 次: res=%v err=%v calls=%d", res, err, calls)
		}
	})

	t.Run("persistent deadlock exhausts and returns original error", func(t *testing.T) {
		// calls 记录尝试次数。
		var calls int
		_, err := reserveBudgetWithRetry(ctx, func(context.Context) (*int, error) { // run 每次返回 PostgreSQL 序列化冲突。
			calls++
			return nil, &pgconn.PgError{Code: "40001"}
		})
		// pgErr 用于确认最终返回的是底层原始错误而非包装后的哨兵或 nil。
		var pgErr *pgconn.PgError
		if calls != budgetReserveMaxAttempts || !errors.As(err, &pgErr) || pgErr.Code != "40001" {
			t.Fatalf("达到 %d 次上限后应返回原始冲突错误: calls=%d err=%v", budgetReserveMaxAttempts, calls, err)
		}
	})

	t.Run("non retryable error returns immediately", func(t *testing.T) {
		// calls 记录尝试次数。
		var calls int
		_, err := reserveBudgetWithRetry(ctx, func(context.Context) (*int, error) { // run 返回非冲突 SQL 错误。
			calls++
			return nil, errors.New("syntax error")
		})
		if err == nil || err.Error() != "syntax error" || calls != 1 {
			t.Fatalf("非冲突错误不得重试: calls=%d err=%v", calls, err)
		}
	})

	t.Run("ctx cancellation interrupts backoff", func(t *testing.T) {
		// cancelCtx 在首次返回死锁的回调内取消，验证退避 select 立即响应取消且不跑第二次。
		cancelCtx, cancel := context.WithCancel(context.Background())
		// calls 记录尝试次数。
		var calls int
		// started 记录进入重试循环的时间，用于确认取消不会等待完整退避之外的超时。
		started := time.Now()
		_, err := reserveBudgetWithRetry(cancelCtx, func(context.Context) (*int, error) { // run 返回死锁并触发取消。
			calls++
			cancel()
			return nil, &mysql.MySQLError{Number: 1213}
		})
		if !errors.Is(err, context.Canceled) || calls != 1 {
			t.Fatalf("退避期间取消应立即返回 context.Canceled 且不再重试: calls=%d err=%v", calls, err)
		}
		// elapsed 是从进入退避到返回取消错误的实际耗时，用于确认未发生无效等待。
		if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
			t.Fatalf("取消响应耗时过长（超过 500ms）: %v", elapsed)
		}
	})

	t.Run("already canceled ctx returns without running", func(t *testing.T) {
		// canceledCtx 在调用前已取消。
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		// calls 记录尝试次数。
		var calls int
		_, err := reserveBudgetWithRetry(canceledCtx, func(context.Context) (*int, error) { // run 不应被执行。
			calls++
			// v 是正常分支才会返回的模拟值；本分支预期不会执行到成功返回。
			v := 1
			return &v, nil
		})
		if !errors.Is(err, context.Canceled) || calls != 0 {
			t.Fatalf("已取消上下文应 0 次执行事务: calls=%d err=%v", calls, err)
		}
	})
}

// TestBudgetInsertIgnoreSQLAvoidsInsertIgnoreOnMySQL 锁定 MySQL 建行 SQL 不得回退为 INSERT IGNORE。
func TestBudgetInsertIgnoreSQLAvoidsInsertIgnoreOnMySQL(t *testing.T) {
	// resaleMySQL 是转卖预算仓储的 MySQL 建行语句。
	resaleMySQL := (&ResaleAIBudget{Dialect: DialectMySQL}).insertIgnoreSQL()
	if strings.Contains(strings.ToUpper(resaleMySQL), "INSERT IGNORE") ||
		!strings.Contains(resaleMySQL, "ON DUPLICATE KEY UPDATE user_id=user_id") ||
		!strings.Contains(resaleMySQL, "INTO resale_ai_budget_counters") {
		t.Fatalf("转卖预算 MySQL 建行必须使用自赋值 ON DUPLICATE KEY UPDATE 避免 S 锁升级: %s", resaleMySQL)
	}
	// accountMySQL 是账号级预算仓储的 MySQL 建行语句。
	accountMySQL := (&AIBudget{Dialect: DialectMySQL}).insertIgnoreSQL()
	if strings.Contains(strings.ToUpper(accountMySQL), "INSERT IGNORE") ||
		!strings.Contains(accountMySQL, "ON DUPLICATE KEY UPDATE cookie_id=cookie_id") ||
		!strings.Contains(accountMySQL, "INTO ai_budget_counters") {
		t.Fatalf("账号级预算 MySQL 建行必须使用自赋值 ON DUPLICATE KEY UPDATE 避免 S 锁升级: %s", accountMySQL)
	}
	// dialect 遍历 SQLite 与 Postgres 确认保持 ON CONFLICT DO NOTHING 不变。
	for _, dialect := range []Dialect{DialectSQLite, DialectPostgres} {
		// got 是转卖预算在 SQLite 方言下生成的建行语句。
		if got := (&ResaleAIBudget{Dialect: dialect}).insertIgnoreSQL(); !strings.Contains(got, "ON CONFLICT") {
			t.Fatalf("方言 %s 转卖建行应继续使用 ON CONFLICT: %s", dialect, got)
		}
		// got 是账号级预算在 SQLite 方言下生成的建行语句。
		if got := (&AIBudget{Dialect: dialect}).insertIgnoreSQL(); !strings.Contains(got, "ON CONFLICT") {
			t.Fatalf("方言 %s 账号级建行应继续使用 ON CONFLICT: %s", dialect, got)
		}
	}
}

// budgetRetryFaultKind 指定注入的并发冲突或普通数据库错误类别。
type budgetRetryFaultKind int

const (
	// budgetFaultMysqlDeadlock 注入 MySQL 1213 死锁错误。
	budgetFaultMysqlDeadlock budgetRetryFaultKind = iota + 1
	// budgetFaultPostgresSerialization 注入 PostgreSQL 40001 序列化失败错误。
	budgetFaultPostgresSerialization
	// budgetFaultPlainError 注入不可重试的普通数据库错误。
	budgetFaultPlainError
)

// errBudgetRetryPlain 是非冲突注入错误，用于验证非冲突失败立即回滚且不重试。
var errBudgetRetryPlain = errors.New("injected non-retryable budget store failure")

// budgetRetryFaultState 控制包装连接器在倒计时归零的语句上注入错误，支持匹配指定 SQL 子串后每次事务重复触发。
type budgetRetryFaultState struct {
	// remaining 距离触发故障还剩多少次匹配操作；≤0 表示倒计时模式不再触发。
	remaining atomic.Int64
	// kind 指定触发时返回的错误类别。
	kind budgetRetryFaultKind
	// matchSQL 非空时仅统计包含该子串的 SQL，并按 everyMatch 决定是否每次命中都触发。
	matchSQL string
	// everyMatch 为 true 且 matchSQL 命中时忽略 remaining 每次必触发，用于模拟跨事务持续冲突。
	everyMatch bool
}

// tick 在触发条件满足时返回注入错误，否则返回 nil；counted 表示本次 SQL 是否匹配 matchSQL。
func (s *budgetRetryFaultState) tick(query string) (err error, counted bool) {
	if s.matchSQL != "" && !strings.Contains(query, s.matchSQL) {
		return nil, false
	}
	if s.everyMatch {
		return s.faultErr(), true
	}
	if s.remaining.Load() <= 0 {
		return nil, true
	}
	if s.remaining.Add(-1) == 0 {
		return s.faultErr(), true
	}
	return nil, true
}

// faultErr 按 kind 构造对应的底层数据库错误实例。
func (s *budgetRetryFaultState) faultErr() error {
	switch s.kind {
	case budgetFaultMysqlDeadlock:
		return &mysql.MySQLError{Number: 1213, SQLState: [5]byte{'4', '0', '0', '0', '1'}, Message: "Deadlock found when trying to get lock"}
	case budgetFaultPostgresSerialization:
		return &pgconn.PgError{Code: "40001", Message: "could not serialize access due to concurrent update"}
	default:
		return errBudgetRetryPlain
	}
}

// budgetFaultConnector 包装真实 SQLite 连接器并按共享状态在 Exec/Query 前注入错误。
type budgetFaultConnector struct {
	// base 是底层真实 SQLite 连接器。
	base driver.Connector
	// state 是本测试所有连接共享的注入状态。
	state *budgetRetryFaultState
}

// Connect 建立真实 SQLite 连接并返回带注入钩子的连接包装。
func (c *budgetFaultConnector) Connect(ctx context.Context) (driver.Conn, error) {
	// conn、err 是底层真实连接及其错误。
	conn, err := c.base.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &budgetFaultConn{Conn: conn, state: c.state}, nil
}

// Driver 返回底层驱动实例。
func (c *budgetFaultConnector) Driver() driver.Driver { return c.base.Driver() }

// budgetFaultConn 在 ExecContext 与 QueryContext 执行前检查注入条件。
type budgetFaultConn struct {
	// Conn 是底层真实连接。
	driver.Conn
	// state 是共享注入状态。
	state *budgetRetryFaultState
}

// ExecContext 在底层执行前检查注入错误。
func (c *budgetFaultConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	// injectErr 是本次操作命中注入条件时产生的模拟数据库错误。
	if err, _ := c.state.tick(query); err != nil {
		return nil, err
	}
	// execer 是底层连接的 ExecerContext 能力。
	execer, ok := c.Conn.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	return execer.ExecContext(ctx, query, args)
}

// QueryContext 在底层查询前检查注入错误。
func (c *budgetFaultConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	// injectErr 是本次查询命中注入条件时产生的模拟数据库错误。
	if err, _ := c.state.tick(query); err != nil {
		return nil, err
	}
	// queryer 是底层连接的 QueryerContext 能力。
	queryer, ok := c.Conn.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	return queryer.QueryContext(ctx, query, args)
}

// openBudgetRetryTemplate 创建预置 1 个用户（ID=1）与可选测试账号的干净 SQLite 模板库路径。
func openBudgetRetryTemplate(t *testing.T, cookieID string) string {
	t.Helper()
	// path 是模板库文件路径。
	path := filepath.Join(t.TempDir(), "template.db")
	// handle 是迁移后的模板数据库连接池。
	handle, _, openErr := Open(context.Background(), path)
	if openErr != nil {
		t.Fatalf("迁移模板库: %v", openErr)
	}
	// ctx 是种子数据写入上下文。
	ctx := context.Background()
	// store 是临时 Store 包装以复用 Users.Create 与 Cookies.Save 的字段约束。
	store := NewStore(handle, DialectSQLite)
	// created 表示种子用户是否成功创建；createErr 是创建失败的数据库错误。
	created, createErr := store.Users.Create(ctx, "budget_retry_seed", "budget_retry_seed@example.invalid", "hash")
	if createErr != nil || !created {
		_ = handle.Close()
		t.Fatalf("插入模板用户: created=%v err=%v", created, createErr)
	}
	if cookieID != "" {
		// owner 保存种子用户摘要，用于取得外键 user_id。
		owner, userErr := store.Users.GetByUsername(ctx, "budget_retry_seed")
		if userErr != nil {
			_ = handle.Close()
			t.Fatalf("查询模板用户: %v", userErr)
		}
		// saveErr 是向模板库写入测试 Cookie 账号失败的错误。
		if saveErr := store.Cookies.Save(ctx, cookieID, "test-cookie", owner.ID); saveErr != nil {
			_ = handle.Close()
			t.Fatalf("写入模板账号: %v", saveErr)
		}
	}
	// closeErr 是关闭模板库连接池时返回的错误。
	if closeErr := handle.Close(); closeErr != nil {
		t.Fatalf("关闭模板库: %v", closeErr)
	}
	return path
}

// openBudgetRetryFaultDB 复制模板库并返回挂载故障注入连接器的 SQLite 连接池。
func openBudgetRetryFaultDB(t *testing.T, template string, state *budgetRetryFaultState) (*sql.DB, func()) {
	t.Helper()
	// path 是本次调用独占的数据库文件路径。
	path := filepath.Join(t.TempDir(), "budget_retry.db")
	// content 读取模板字节内容。
	content, readErr := os.ReadFile(template)
	if readErr != nil {
		t.Fatalf("读取模板库: %v", readErr)
	}
	// writeErr 是把模板字节写入本次副本库文件失败的文件系统错误。
	if writeErr := os.WriteFile(path, content, 0o600); writeErr != nil {
		t.Fatalf("写入副本库: %v", writeErr)
	}
	// probe 仅用于获取 modernc SQLite 驱动实例。
	probe, probeErr := sql.Open("sqlite", sqliteDSN(path))
	if probeErr != nil {
		t.Fatalf("打开探测连接: %v", probeErr)
	}
	// base 是复用真实驱动 Open 的连接器。
	base := &dsnConnector{drv: probe.Driver(), dsn: sqliteDSN(path)}
	_ = probe.Close()
	// handle 是挂载故障注入连接器的连接池。
	handle := sql.OpenDB(&budgetFaultConnector{base: base, state: state})
	return handle, func() { _ = handle.Close() }
}

// TestResaleAIBudgetReserveRetriesDeadlockAndRollsBackScopeInsert 验证转卖 Reserve 在会话 INSERT 后死锁：
// 第一个作用域写入必须随事务回滚清除，重试后成功落库，且计数与 GrantMS 正确。
func TestResaleAIBudgetReserveRetriesDeadlockAndRollsBackScopeInsert(t *testing.T) {
	// template 预置用户但不预建任何预算计数行，使第一次尝试真实执行 session INSERT 并在其后的 request INSERT 处注入死锁。
	template := openBudgetRetryTemplate(t, "")
	// state 在第 2 次匹配 INSERT 的语句（session INSERT 成功之后的 request INSERT）注入一次 MySQL 1213 死锁。
	state := &budgetRetryFaultState{kind: budgetFaultMysqlDeadlock, matchSQL: "INSERT INTO resale_ai_budget_counters"}
	state.remaining.Store(2)
	// handle 是该场景独占的故障注入连接池。
	handle, cleanup := openBudgetRetryFaultDB(t, template, state)
	defer cleanup()

	// budget 使用 SQLite 方言执行底层真实 SQL（验证事务回滚与重放语义）。
	budget := &ResaleAIBudget{DB: handle, Dialect: DialectSQLite}
	// ctx 限定本场景最长 10 秒完成。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// sessionScope 是本次预留的会话作用域。
	sessionScope := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeSession, ScopeID: "s-retry"}
	// requestScope 是本次预留的请求作用域。
	requestScope := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "r-retry"}
	// limits 设置会话最多 5 次调用、请求耗时上限 8000ms，验证重放后按剩余额度收紧 GrantMS。
	limits := ResaleAIBudgetLimits{MaxCallsPerSession: 5, MaxDurationMSPerRequest: 8000}

	// reservation、err 是带一次中途死锁的完整预留结果。
	reservation, err := budget.Reserve(ctx, 1, sessionScope, requestScope, limits)
	if err != nil {
		t.Fatalf("死锁后重试应成功，实际失败: %v", err)
	}
	if reservation.GrantMS != 8000 {
		t.Fatalf("重试后 GrantMS 应为请求上限 8000，实际 %d", reservation.GrantMS)
	}
	// rows 统计两个作用域最终计数行，确认第一次失败事务插入的行已回滚、未产生残留或重复。
	var rows int
	// countErr 是统计重试后计数行数的查询错误。
	if countErr := handle.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_ai_budget_counters WHERE user_id=1`).Scan(&rows); countErr != nil {
		t.Fatal(countErr)
	}
	if rows != 2 {
		t.Fatalf("重试成功后计数行应恰好 2 行（首次回滚无残留），实际 %d", rows)
	}
	// counters 核对会话与请求计数均恰好为 1（首次尝试未把计数部分提交）。
	counters, err := budget.Counters(ctx, 1, []ResaleAIBudgetScope{sessionScope, requestScope})
	if err != nil {
		t.Fatal(err)
	}
	if counters[ResaleAIBudgetScopeSession].Calls != 1 || counters[ResaleAIBudgetScopeRequest].Calls != 1 {
		t.Fatalf("首次死锁事务不得部分增加 calls: %+v", counters)
	}
}

// TestResaleAIBudgetReserveRetriesQueryDeadlock 验证第一阶段耗时读取（QueryContext）遇到死锁时同样整事务回滚并重放成功。
func TestResaleAIBudgetReserveRetriesQueryDeadlock(t *testing.T) {
	// template 预置用户。
	template := openBudgetRetryTemplate(t, "")
	// state 在第一次 SELECT 已用耗时查询时注入 PostgreSQL 40001 序列化冲突。
	state := &budgetRetryFaultState{kind: budgetFaultPostgresSerialization, matchSQL: "SELECT duration_ms+reserved_ms FROM resale_ai_budget_counters"}
	state.remaining.Store(1)
	// handle 是该场景独占的故障注入连接池。
	handle, cleanup := openBudgetRetryFaultDB(t, template, state)
	defer cleanup()
	// budget 是转卖预算仓储。
	budget := &ResaleAIBudget{DB: handle, Dialect: DialectSQLite}
	// ctx 限定本场景 10 秒内完成。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// reservation、err 是在读取阶段遇到一次序列化冲突后的预留结果。
	reservation, err := budget.Reserve(ctx, 1,
		ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeSession, ScopeID: "s-q"},
		ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "r-q"},
		ResaleAIBudgetLimits{MaxDurationMSPerSession: 9000})
	if err != nil || reservation == nil || reservation.GrantMS != 9000 {
		t.Fatalf("查询阶段冲突重试后应成功且 GrantMS=9000: res=%+v err=%v", reservation, err)
	}
	// counters 读取会话作用域最新计数；counterErr 是读取失败的数据库错误。
	counters, counterErr := budget.Counters(ctx, 1, []ResaleAIBudgetScope{{ScopeType: ResaleAIBudgetScopeSession, ScopeID: "s-q"}})
	if counterErr != nil {
		t.Fatal(counterErr)
	}
	// sessionCounter 核对会话调用次数只累计一次，首次回滚未残留计数。
	sessionCounter := counters[ResaleAIBudgetScopeSession]
	if sessionCounter.Calls != 1 {
		t.Fatalf("查询冲突回滚后 calls 应为 1，实际 %+v", sessionCounter)
	}
}

// TestResaleAIBudgetReservePersistentDeadlockRollsBackAndReturnsOriginal 验证耗尽 8 次重试后事务回滚、返回原始冲突错误且零计数残留。
func TestResaleAIBudgetReservePersistentDeadlockRollsBackAndReturnsOriginal(t *testing.T) {
	// template 预置一个用户。
	template := openBudgetRetryTemplate(t, "")
	// state 让每次事务的两条 INSERT 都成功落行后再在第一条 UPDATE 扣减处失败，确保部分写入真实发生后随整事务回滚。
	state := &budgetRetryFaultState{
		kind:       budgetFaultPostgresSerialization,
		matchSQL:   "UPDATE resale_ai_budget_counters",
		everyMatch: true,
	}
	// handle 是该场景独占的故障注入连接池。
	handle, cleanup := openBudgetRetryFaultDB(t, template, state)
	defer cleanup()

	// budget 使用转卖预算仓储。
	budget := &ResaleAIBudget{DB: handle, Dialect: DialectSQLite}
	// ctx 限定 15 秒防止退避失控。
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// reservation、err 是持续冲突下的预留结果。
	reservation, err := budget.Reserve(ctx, 1,
		ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeSession, ScopeID: "s-persist"},
		ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "r-persist"},
		ResaleAIBudgetLimits{MaxCallsPerSession: 10})
	// pgErr 验证返回原始 PostgreSQL 40001 而非 ErrResaleAIBudgetExceeded。
	var pgErr *pgconn.PgError
	if reservation != nil || !errors.As(err, &pgErr) || errors.Is(err, ErrResaleAIBudgetExceeded) {
		t.Fatalf("持续冲突必须返回原始错误且非预算耗尽哨兵: res=%v err=%v", reservation, err)
	}
	// rows 必须严格为 0（每次事务写入的 session/request INSERT 都已回滚）。
	var rows int
	// countErr 是统计残留预算行数的查询错误。
	if countErr := handle.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_ai_budget_counters WHERE user_id=1`).Scan(&rows); countErr != nil {
		t.Fatal(countErr)
	}
	if rows != 0 {
		t.Fatalf("持续失败回滚后不得残留任何预算行，实际 %d", rows)
	}
}

// TestAIBudgetReserveRetriesDeadlockAndDoesNotRetryNonConflict 验证账号级 Reserve 共享死锁重试且普通错误与额度耗尽不重试。
func TestAIBudgetReserveRetriesDeadlockAndDoesNotRetryNonConflict(t *testing.T) {
	// template 预置一个用户和归属该用户的 Cookie 账号。
	const cookieID = "cookie-budget-retry"
	// template 预置一个用户和归属该用户的 Cookie 账号。
	template := openBudgetRetryTemplate(t, cookieID)
	t.Run("deadlock on chat insert retries and succeeds", func(t *testing.T) {
		// state 在第一次 ai_budget_counters 建行时注入一次 MySQL 1213 死锁。
		state := &budgetRetryFaultState{kind: budgetFaultMysqlDeadlock, matchSQL: "INSERT INTO ai_budget_counters"}
		state.remaining.Store(1)
		// handle 是故障注入连接池。
		handle, cleanup := openBudgetRetryFaultDB(t, template, state)
		defer cleanup()
		// budget 是账号级预算仓储。
		budget := &AIBudget{DB: handle, Dialect: DialectSQLite}
		// ctx 限定本场景 10 秒内完成。
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// chatScope 是账号级会话作用域。
		chatScope := AIBudgetScope{ScopeType: AIBudgetScopeChat, ScopeID: "chat-r"}
		// messageScope 是账号级消息作用域。
		messageScope := AIBudgetScope{ScopeType: AIBudgetScopeMessage, ScopeID: "msg-r"}
		// reservation、err 是注入一次死锁后的预留结果。
		reservation, err := budget.Reserve(ctx, cookieID, chatScope, messageScope, AIBudgetLimits{MaxCallsPerChat: 5, MaxDurationMSPerChat: 6000})
		if err != nil || reservation == nil || reservation.GrantMS != 6000 {
			t.Fatalf("账号级死锁重试后应成功: res=%+v err=%v", reservation, err)
		}
		// counters 核对会话与消息计数均恰好 1。
		counters, counterErr := budget.Counters(ctx, cookieID, []AIBudgetScope{chatScope, messageScope})
		if counterErr != nil {
			t.Fatal(counterErr)
		}
		if counters[AIBudgetScopeChat].Calls != 1 || counters[AIBudgetScopeMessage].Calls != 1 {
			t.Fatalf("账号级重试后计数应为 1: %+v", counters)
		}
	})

	t.Run("non retryable insert error does not retry", func(t *testing.T) {
		// state 在第一次建行时注入普通非冲突错误。
		state := &budgetRetryFaultState{kind: budgetFaultPlainError, matchSQL: "INSERT INTO ai_budget_counters"}
		state.remaining.Store(1)
		// handle 是故障注入连接池。
		handle, cleanup := openBudgetRetryFaultDB(t, template, state)
		defer cleanup()
		// budget 是账号级预算仓储。
		budget := &AIBudget{DB: handle, Dialect: DialectSQLite}
		// ctx 限定本场景 10 秒内完成。
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// _, err 是普通错误下的预留结果，必须直接返回注入错误。
		_, err := budget.Reserve(ctx, cookieID,
			AIBudgetScope{ScopeType: AIBudgetScopeChat, ScopeID: "chat-plain"},
			AIBudgetScope{ScopeType: AIBudgetScopeMessage, ScopeID: "msg-plain"},
			AIBudgetLimits{MaxCallsPerChat: 5})
		if !errors.Is(err, errBudgetRetryPlain) {
			t.Fatalf("普通 SQL 错误不得被重试吞掉或改写: %v", err)
		}
		// rows 确认失败后没有任何部分提交。
		var rows int
		// countErr 是统计账号级残留预算行数的查询错误。
		if countErr := handle.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_budget_counters WHERE cookie_id=?`, cookieID).Scan(&rows); countErr != nil {
			t.Fatal(countErr)
		}
		if rows != 0 {
			t.Fatalf("普通错误回滚后不得残留预算行，实际 %d", rows)
		}
	})

	t.Run("budget exhausted sentinel is not retried", func(t *testing.T) {
		// state 不注入任何故障，直接以真实 SQL 消耗完唯一一次调用额度。
		state := &budgetRetryFaultState{}
		// handle 是正常连接池（无故障）。
		handle, cleanup := openBudgetRetryFaultDB(t, template, state)
		defer cleanup()
		// budget 是账号级预算仓储。
		budget := &AIBudget{DB: handle, Dialect: DialectSQLite}
		// ctx 限定本场景 10 秒内完成。
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// chatScope 是本用例会话作用域。
		chatScope := AIBudgetScope{ScopeType: AIBudgetScopeChat, ScopeID: "chat-exhaust"}
		// messageScope 是本用例消息作用域。
		messageScope := AIBudgetScope{ScopeType: AIBudgetScopeMessage, ScopeID: "msg-exhaust"}
		// limits 限定会话只能调用 1 次。
		limits := AIBudgetLimits{MaxCallsPerChat: 1}
		// firstErr 是首次正常预留的返回错误，预期为 nil。
		if _, firstErr := budget.Reserve(ctx, cookieID, chatScope, messageScope, limits); firstErr != nil {
			t.Fatalf("首次预留应成功: %v", firstErr)
		}
		// _, err 是第二次预留结果，应立即返回 ErrAIBudgetExceeded。
		_, err := budget.Reserve(ctx, cookieID, chatScope, messageScope, limits)
		if !errors.Is(err, ErrAIBudgetExceeded) {
			t.Fatalf("额度耗尽应返回 ErrAIBudgetExceeded，实际 %v", err)
		}
	})
}
