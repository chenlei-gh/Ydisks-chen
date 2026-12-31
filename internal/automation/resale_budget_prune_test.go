package automation

import (
	"context"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// TestSchedulerPruneAIBudgetCountersAlsoPrunesResaleBudget 验证 24h 清理节拍同时清理转卖 AI 预算计数器，
// 只删除早于 30 天保留期且没有在途预留（reserved_ms<=0）的行，近期行与有在途预留行必须保留。
func TestSchedulerPruneAIBudgetCountersAlsoPrunesResaleBudget(t *testing.T) {
	// store、cleanup 是隔离的 SQLite 测试库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// 创建真实用户以满足 resale_ai_budget_counters.user_id 外键约束。
	if ok, err := store.Users.Create(ctx, "budget-prune-user", "budget-prune@example.test", "pw-budget-prune"); err != nil || !ok {
		t.Fatalf("创建测试用户失败: ok=%v err=%v", ok, err)
	}
	// user 保存刚创建的测试用户记录，其 ID 用于计数器行外键。
	user, userErr := store.Users.GetByUsername(ctx, "budget-prune-user")
	if userErr != nil || user == nil {
		t.Fatalf("读取测试用户失败: %v", userErr)
	}
	// now 是清理判断基准时间。
	now := time.Now().UTC()
	// rows 覆盖三类场景：超期空闲（应删）、超期有预留（保留）、近期空闲（保留）。
	rows := []struct {
		// scopeID 是预算作用域标识。
		scopeID string
		// reservedMS 是在途预留毫秒数。
		reservedMS int64
		// updatedAt 是最后活动时间。
		updatedAt time.Time
	}{
		{"resale-idle-old", 0, now.Add(-aiBudgetRetention - time.Hour)},
		{"resale-inflight-old", 5000, now.Add(-aiBudgetRetention - time.Hour)},
		{"resale-recent", 0, now.Add(-time.Hour)},
	}
	// row 是当前待插入的测试计数器行。
	for _, row := range rows {
		// err 是写入单条转卖预算计数器夹具的数据库错误。
		if _, err := store.DB.ExecContext(ctx, `INSERT INTO resale_ai_budget_counters (user_id,scope_type,scope_id,calls,duration_ms,reserved_ms,updated_at_unix) VALUES (?,?,?,?,?,?,?)`,
			user.ID, string(db.ResaleAIBudgetScopeSession), row.scopeID, 1, 100, row.reservedMS, row.updatedAt.Unix()); err != nil {
			t.Fatalf("插入转卖预算计数器 %s 失败: %v", row.scopeID, err)
		}
	}
	// scheduler 使用真实 store 构造，直接调用 pruneAIBudgetCounters 避开审计表删除的副作用。
	scheduler := NewScheduler(New(store, testSenderProvider{sender: &testSender{}}, nil))
	scheduler.pruneAIBudgetCounters(ctx, now)
	// countScope 查询指定 scope_id 的剩余行数。
	countScope := func(scopeID string) int {
		// count 保存匹配行数。
		var count int
		// err 是查询指定作用域剩余行数的查询错误。
		if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_ai_budget_counters WHERE scope_id=?`, scopeID).Scan(&count); err != nil {
			t.Fatalf("统计行数失败: %v", err)
		}
		return count
	}
	if countScope("resale-idle-old") != 0 {
		t.Fatal("超期且无预留的转卖预算计数器必须被删除")
	}
	if countScope("resale-inflight-old") != 1 || countScope("resale-recent") != 1 {
		t.Fatal("有在途预留或近期的转卖预算计数器不得被删除")
	}
}

// TestSchedulerPruneAIBudgetCountersAccountFailureDoesNotBlockResale 验证账号级预算清理失败不会提前 return 阻断转卖预算清理；
// 反向验证转卖预算表损坏时账号级清理依然正常完成。
func TestSchedulerPruneAIBudgetCountersAccountFailureDoesNotBlockResale(t *testing.T) {
	// 子用例 1：账号级表被 DROP 导致清理报错，转卖超期空闲行仍必须被清掉。
	t.Run("账号级失败不阻断转卖", func(t *testing.T) {
		// store、cleanup 是子用例 1 独立的测试数据库及其关闭回调。
		store, cleanup := newAutomationTestStore(t)
		defer cleanup()
		// ctx 是测试上下文。
		ctx := context.Background()
		// ok 表示用户首次创建成功；err 是创建用户失败的数据库错误。
		if ok, err := store.Users.Create(ctx, "prune-u1", "prune-u1@example.test", "pw-prune-1"); err != nil || !ok {
			t.Fatalf("创建用户失败: %v", err)
		}
		// user 保存测试用户以获取外键 ID。
		user, _ := store.Users.GetByUsername(ctx, "prune-u1")
		// now 是子用例 1 用于计算 30 天保留期水位线的当前时间。
		now := time.Now().UTC()
		// err 是向转卖预算表写入超期空闲行的错误。
		if _, err := store.DB.ExecContext(ctx, `INSERT INTO resale_ai_budget_counters (user_id,scope_type,scope_id,calls,duration_ms,reserved_ms,updated_at_unix) VALUES (?,?,?,?,?,?,?)`,
			user.ID, string(db.ResaleAIBudgetScopeRequest), "req-old-after-acct-fail", 1, 10, 0, now.Add(-aiBudgetRetention-time.Hour).Unix()); err != nil {
			t.Fatalf("插入转卖预算行失败: %v", err)
		}
		// err 是删除账号级预算表以模拟账号级清理必然失败的执行错误。
		if _, err := store.DB.ExecContext(ctx, `DROP TABLE ai_budget_counters`); err != nil {
			t.Fatalf("删除账号级预算表失败: %v", err)
		}
		// scheduler 是挂载该测试库的调度器，用于触发预算计数器清理。
		scheduler := NewScheduler(New(store, testSenderProvider{sender: &testSender{}}, nil))
		scheduler.pruneAIBudgetCounters(ctx, now)
		// remaining 是账号级清理失败后转卖旧空闲行的剩余数量。
		var remaining int
		// err 是统计转卖旧空闲行剩余数量的查询错误。
		if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_ai_budget_counters WHERE scope_id='req-old-after-acct-fail'`).Scan(&remaining); err != nil {
			t.Fatalf("统计剩余行失败: %v", err)
		}
		if remaining != 0 {
			t.Fatalf("账号级清理失败不得阻断转卖预算清理，剩余=%d", remaining)
		}
	})

	// 子用例 2：转卖级表被 DROP 导致清理报错，账号级超期空闲行仍必须已被清掉。
	t.Run("转卖级失败不影响账号级", func(t *testing.T) {
		// store、cleanup 是子用例 2 独立的测试数据库及其关闭回调。
		store, cleanup := newAutomationTestStore(t)
		defer cleanup()
		// ctx 是测试上下文。
		ctx := context.Background()
		// now 是子用例 2 用于写入超期账号级行的时间基准。
		now := time.Now().UTC()
		// err 是向账号级预算表写入超期空闲行的错误。
		if _, err := store.DB.ExecContext(ctx, `INSERT INTO ai_budget_counters (cookie_id,scope_type,scope_id,calls,duration_ms,reserved_ms,updated_at_unix) VALUES (?,?,?,?,?,?,?)`,
			"cid", string(db.AIBudgetScopeMessage), "acct-old-before-resale-fail", 1, 10, 0, now.Add(-aiBudgetRetention-time.Hour).Unix()); err != nil {
			t.Fatalf("插入账号级预算行失败: %v", err)
		}
		// err 是删除转卖预算表以模拟转卖级清理失败的执行错误。
		if _, err := store.DB.ExecContext(ctx, `DROP TABLE resale_ai_budget_counters`); err != nil {
			t.Fatalf("删除转卖预算表失败: %v", err)
		}
		// scheduler 是挂载该测试库的调度器，用于验证账号级清理优先执行。
		scheduler := NewScheduler(New(store, testSenderProvider{sender: &testSender{}}, nil))
		scheduler.pruneAIBudgetCounters(ctx, now)
		// remaining 是转卖级清理失败后账号级旧空闲行的剩余数量。
		var remaining int
		// err 是统计账号级旧空闲行剩余数量的查询错误。
		if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_budget_counters WHERE scope_id='acct-old-before-resale-fail'`).Scan(&remaining); err != nil {
			t.Fatalf("统计剩余行失败: %v", err)
		}
		if remaining != 0 {
			t.Fatalf("转卖级清理不应影响已完成的账号级清理，剩余=%d", remaining)
		}
	})
}
