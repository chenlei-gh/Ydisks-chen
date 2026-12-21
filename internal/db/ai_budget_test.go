package db

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// newAIBudgetTestAccount 为当前方言创建一个可用于预算测试的账号并返回其标识。
func newAIBudgetTestAccount(t *testing.T, target testTarget, prefix string) string {
	t.Helper()
	// ctx 是当前预算测试使用的请求上下文。
	ctx := context.Background()
	// suffix 保证每个方言测试创建的用户和账号标识唯一。
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	// ownerName 是预算测试账号所属的用户名称。
	ownerName := target.name + "_" + prefix + "_" + suffix
	// created 和 err 分别表示测试用户是否创建成功及创建错误。
	if created, err := target.store.Users.Create(ctx, ownerName, ownerName+"@example.invalid", "test-password"); err != nil || !created {
		t.Fatalf("create budget owner: created=%v err=%v", created, err)
	}
	// owner 和 err 分别保存预算账号所属用户及用户查询错误。
	owner, err := target.store.Users.GetByUsername(ctx, ownerName)
	if err != nil {
		t.Fatal(err)
	}
	// cookieID 是当前用户拥有的、将产生模型调用预算的账号标识。
	cookieID := prefix + "_" + suffix
	// err 是把测试账号写入 Cookie 表失败的原因，失败时后续预算测试无法定位账号。
	if err := target.store.Cookies.Save(ctx, cookieID, "test-cookie", owner.ID); err != nil {
		t.Fatal(err)
	}
	return cookieID
}

// budgetTestScopes 返回预算测试使用的固定会话与消息作用域。
func budgetTestScopes() (AIBudgetScope, AIBudgetScope) {
	return AIBudgetScope{ScopeType: AIBudgetScopeChat, ScopeID: "chat-1"},
		AIBudgetScope{ScopeType: AIBudgetScopeMessage, ScopeID: "msg-1"}
}

// TestAIBudgetReserveRejectsWhenCallLimitExhausted 验证会话或消息调用次数耗尽后预留被拒绝且计数不再增加。
func TestAIBudgetReserveRejectsWhenCallLimitExhausted(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前预算测试使用的请求上下文。
			ctx := context.Background()
			// cookieID 是产生预算消耗的测试账号。
			cookieID := newAIBudgetTestAccount(t, target, "budget_calls")
			// chatScope、messageScope 是当前测试使用的会话与消息作用域。
			chatScope, messageScope := budgetTestScopes()
			// limits 规定会话最多 2 次调用，消息最多 1 次调用。
			limits := AIBudgetLimits{MaxCallsPerChat: 2, MaxCallsPerMessage: 1}
			// reservation 是首次预留结果，必须成功。
			reservation, err := target.store.AIBudget.Reserve(ctx, cookieID, chatScope, messageScope, limits)
			if err != nil {
				t.Fatalf("first reserve: %v", err)
			}
			// err 是首次预留按实际耗时 100 毫秒结算失败的原因，结算失败会使后续拒绝断言失去前提。
			if err := target.store.AIBudget.Settle(ctx, cookieID, *reservation, 100); err != nil {
				t.Fatalf("settle: %v", err)
			}
			// 第二次预留因消息调用次数上限为 1 而被拒绝，且会话计数不得被部分扣减。
			if _, err := target.store.AIBudget.Reserve(ctx, cookieID, chatScope, messageScope, limits); !errors.Is(err, ErrAIBudgetExceeded) {
				t.Fatalf("second reserve want ErrAIBudgetExceeded, got %v", err)
			}
			// counters 保存拒绝后的预算计数，用于验证事务整体回滚。
			counters, err := target.store.AIBudget.Counters(ctx, cookieID, []AIBudgetScope{chatScope, messageScope})
			if err != nil {
				t.Fatal(err)
			}
			if counters[AIBudgetScopeChat].Calls != 1 || counters[AIBudgetScopeMessage].Calls != 1 {
				t.Fatalf("rejected reserve must not increase counters: chat=%d message=%d", counters[AIBudgetScopeChat].Calls, counters[AIBudgetScopeMessage].Calls)
			}
			// 新消息作用域仍可使用会话剩余的 1 次调用额度。
			// secondMessage 是同一会话下另一条买家消息的作用域。
			secondMessage := AIBudgetScope{ScopeType: AIBudgetScopeMessage, ScopeID: "msg-2"}
			// err 是为新消息作用域预留预算的错误；它必须成功，否则说明上一次拒绝错误地部分扣减了会话额度。
			if _, err := target.store.AIBudget.Reserve(ctx, cookieID, chatScope, secondMessage, limits); err != nil {
				t.Fatalf("reserve for second message: %v", err)
			}
			// 第三次预留因会话 2 次调用额度耗尽而被拒绝。
			if _, err := target.store.AIBudget.Reserve(ctx, cookieID, chatScope, AIBudgetScope{ScopeType: AIBudgetScopeMessage, ScopeID: "msg-3"}, limits); !errors.Is(err, ErrAIBudgetExceeded) {
				t.Fatalf("third reserve want ErrAIBudgetExceeded, got %v", err)
			}
		})
	}
}

// TestAIBudgetReserveRejectsWhenDurationExhausted 验证累计耗时（含在途预留）超过上限后预留被拒绝。
func TestAIBudgetReserveRejectsWhenDurationExhausted(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前预算测试使用的请求上下文。
			ctx := context.Background()
			// cookieID 是产生预算消耗的测试账号。
			cookieID := newAIBudgetTestAccount(t, target, "budget_duration")
			// chatScope、messageScope 是当前测试使用的会话与消息作用域。
			chatScope, messageScope := budgetTestScopes()
			// limits 规定会话累计耗时上限为 500 毫秒；单次预留上限会被收紧到剩余额度。
			limits := AIBudgetLimits{MaxDurationMSPerChat: 500}
			// reservation 是首次预留，允许消耗的耗时应被收紧为 500 毫秒。
			reservation, err := target.store.AIBudget.Reserve(ctx, cookieID, chatScope, messageScope, limits)
			if err != nil {
				t.Fatalf("first reserve: %v", err)
			}
			if reservation.GrantMS != 500 {
				t.Fatalf("grant want 500, got %d", reservation.GrantMS)
			}
			// 在途预留占满 500 毫秒后，同会话第二条消息的预留必须被拒绝。
			if _, err := target.store.AIBudget.Reserve(ctx, cookieID, chatScope, AIBudgetScope{ScopeType: AIBudgetScopeMessage, ScopeID: "msg-2"}, limits); !errors.Is(err, ErrAIBudgetExceeded) {
				t.Fatalf("reserve with in-flight reservation want ErrAIBudgetExceeded, got %v", err)
			}
			// 结算时实际耗时超过预留，按预留值封顶计入 500 毫秒。
			if err := target.store.AIBudget.Settle(ctx, cookieID, *reservation, 9_999); err != nil {
				t.Fatalf("settle: %v", err)
			}
			// counters 保存结算后的预算计数。
			counters, err := target.store.AIBudget.Counters(ctx, cookieID, []AIBudgetScope{chatScope})
			if err != nil {
				t.Fatal(err)
			}
			if counters[AIBudgetScopeChat].DurationMS != 500 || counters[AIBudgetScopeChat].ReservedMS != 0 {
				t.Fatalf("settle must cap to grant and release reservation: duration=%d reserved=%d", counters[AIBudgetScopeChat].DurationMS, counters[AIBudgetScopeChat].ReservedMS)
			}
			// 已结算耗时达到上限后，新消息预留仍被拒绝。
			if _, err := target.store.AIBudget.Reserve(ctx, cookieID, chatScope, AIBudgetScope{ScopeType: AIBudgetScopeMessage, ScopeID: "msg-3"}, limits); !errors.Is(err, ErrAIBudgetExceeded) {
				t.Fatalf("reserve after exhaustion want ErrAIBudgetExceeded, got %v", err)
			}
		})
	}
}

// TestAIBudgetZeroLimitsKeepOldBehavior 验证上限为 0 时表示不限制，预留始终成功。
func TestAIBudgetZeroLimitsKeepOldBehavior(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前预算测试使用的请求上下文。
			ctx := context.Background()
			// cookieID 是产生预算消耗的测试账号。
			cookieID := newAIBudgetTestAccount(t, target, "budget_unlimited")
			// chatScope、messageScope 是当前测试使用的会话与消息作用域。
			chatScope, messageScope := budgetTestScopes()
			// limits 全部为 0，表示账号未配置任何预算限制。
			limits := AIBudgetLimits{}
			// i 是当前进行的不受限制预留序号。
			for i := 0; i < 5; i++ {
				// reservation 是第 i 次预留结果；不限制时 GrantMS 固定为单次上限。
				reservation, err := target.store.AIBudget.Reserve(ctx, cookieID, chatScope, messageScope, limits)
				if err != nil {
					t.Fatalf("reserve %d: %v", i, err)
				}
				if reservation.GrantMS != AIBudgetMaxGrantMS {
					t.Fatalf("unlimited grant want %d, got %d", AIBudgetMaxGrantMS, reservation.GrantMS)
				}
				// err 是第 i 次预留按实际耗时 10 毫秒结算失败的原因，结算失败会导致最终累计耗时断言不准确。
				if err := target.store.AIBudget.Settle(ctx, cookieID, *reservation, 10); err != nil {
					t.Fatalf("settle %d: %v", i, err)
				}
			}
			// counters 保存五次预留结算后的预算计数。
			counters, err := target.store.AIBudget.Counters(ctx, cookieID, []AIBudgetScope{chatScope})
			if err != nil {
				t.Fatal(err)
			}
			if counters[AIBudgetScopeChat].Calls != 5 || counters[AIBudgetScopeChat].DurationMS != 50 {
				t.Fatalf("unlimited counters want calls=5 duration=50, got calls=%d duration=%d", counters[AIBudgetScopeChat].Calls, counters[AIBudgetScopeChat].DurationMS)
			}
		})
	}
}

// TestAIBudgetConcurrentReserveNeverExceedsHardLimit 验证并发预留不会突破调用次数硬上限。
func TestAIBudgetConcurrentReserveNeverExceedsHardLimit(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前预算测试使用的请求上下文。
			ctx := context.Background()
			// cookieID 是产生预算消耗的测试账号。
			cookieID := newAIBudgetTestAccount(t, target, "budget_concurrent")
			// chatScope、messageScope 是所有并发预留竞争的同一会话与消息作用域。
			chatScope, messageScope := budgetTestScopes()
			// limits 规定会话最多 3 次调用。
			limits := AIBudgetLimits{MaxCallsPerChat: 3}
			// granted 统计成功预留的次数；rejected 统计被预算拒绝的次数。
			var granted, rejected int
			// mu 保护 granted 与 rejected 两个并发计数器。
			var mu sync.Mutex
			// wg 等待全部并发预留结束。
			var wg sync.WaitGroup
			// i 是当前并发预留的序号。
			for i := 0; i < 12; i++ {
				wg.Add(1)
				go func() { // 该 goroutine 模拟一个并发的模型请求尝试预留预算。
					defer wg.Done()
					// err 是本次并发预留的结果错误：ErrAIBudgetExceeded 表示被预算正常拒绝，其他错误视为测试失败。
					_, err := target.store.AIBudget.Reserve(ctx, cookieID, chatScope, messageScope, limits)
					mu.Lock()
					defer mu.Unlock()
					if errors.Is(err, ErrAIBudgetExceeded) {
						rejected++
						return
					}
					if err != nil {
						t.Errorf("concurrent reserve: %v", err)
						return
					}
					granted++
				}()
			}
			wg.Wait()
			if granted != 3 || rejected != 9 {
				t.Fatalf("concurrent reserve want granted=3 rejected=9, got granted=%d rejected=%d", granted, rejected)
			}
		})
	}
}

// TestMultiDB_AIBudgetPruneIdleCountersKeepsActiveAndReservedRows 验证清理只删除空闲且无在途预留的计数器，活跃行与带预留的行必须保留。
// 函数名以 TestMultiDB_ 开头，使 CI 的 make test-multidb（只跑 ^TestMultiDB_）会在 MySQL 与 PostgreSQL 上执行它。
func TestMultiDB_AIBudgetPruneIdleCountersKeepsActiveAndReservedRows(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前预算测试使用的请求上下文。
			ctx := context.Background()
			// cookieID 是产生预算消耗的测试账号。
			cookieID := newAIBudgetTestAccount(t, target, "budget_prune")
			// chatScope 是三个用例共用的会话作用域。
			chatScope := AIBudgetScope{ScopeType: AIBudgetScopeChat, ScopeID: "chat-prune"}
			// idleMessage 是将被标记为空闲且已结算的消息作用域，应被删除。
			idleMessage := AIBudgetScope{ScopeType: AIBudgetScopeMessage, ScopeID: "msg-idle"}
			// reservedMessage 是将被标记为空闲但仍带在途预留的消息作用域，必须保留。
			reservedMessage := AIBudgetScope{ScopeType: AIBudgetScopeMessage, ScopeID: "msg-reserved"}
			// activeMessage 是最近更新的消息作用域，必须保留。
			activeMessage := AIBudgetScope{ScopeType: AIBudgetScopeMessage, ScopeID: "msg-active"}
			// 三次预留各自占用一个消息作用域，并且不设上限以便全部成功。
			for _, message := range []AIBudgetScope{idleMessage, reservedMessage, activeMessage} { // message 是当前要创建计数行的消息作用域。
				// reservation 是为当前消息作用域创建计数行的预留结果。
				reservation, err := target.store.AIBudget.Reserve(ctx, cookieID, chatScope, message, AIBudgetLimits{})
				if err != nil {
					t.Fatalf("reserve %s: %v", message.ScopeID, err)
				}
				// idleMessage 结算后释放预留；reservedMessage 故意不结算以模拟在途请求；activeMessage 也结算。
				if message.ScopeID != reservedMessage.ScopeID {
					// err 是结算当前消息作用域预留的错误；结算失败会使后续“空闲”判定失去前提。
					if err := target.store.AIBudget.Settle(ctx, cookieID, *reservation, 10); err != nil {
						t.Fatalf("settle %s: %v", message.ScopeID, err)
					}
				}
			}
			// cutoff 是保留期分界线：早于此时间且无预留的行为空闲，应被删除。
			cutoff := time.Now().UTC().Add(-24 * time.Hour).Unix()
			// 把 idleMessage 与 reservedMessage 的最后活动时间改到分界线之前，模拟长期无活动。
			if _, err := target.store.DB.ExecContext(ctx, `UPDATE ai_budget_counters SET updated_at_unix=? WHERE cookie_id=? AND scope_id IN (?,?)`, cutoff-1, cookieID, idleMessage.ScopeID, reservedMessage.ScopeID); err != nil {
				t.Fatal(err)
			}
			// removed、err 是清理返回的删除行数及错误；只应删掉 idleMessage 一行。
			removed, err := target.store.AIBudget.PruneIdleCounters(ctx, cutoff)
			if err != nil {
				t.Fatalf("prune: %v", err)
			}
			if removed != 1 {
				t.Fatalf("prune must remove exactly the idle settled row, removed=%d", removed)
			}
			// Counters 按作用域类型聚合，同一类型的多行会相互覆盖，因此逐行查询存在性来核对保留范围。
			for _, message := range []AIBudgetScope{idleMessage, reservedMessage, activeMessage} { // message 是当前核对存在性的消息作用域。
				// count 是该作用域清理后剩余的行数。
				var count int
				// err 是逐行统计当前消息作用域剩余行数的错误。
				if err := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_budget_counters WHERE cookie_id=? AND scope_type=? AND scope_id=?`, cookieID, string(message.ScopeType), message.ScopeID).Scan(&count); err != nil {
					t.Fatal(err)
				}
				// want 是该作用域期望的剩余行数：仅 idleMessage 应为 0。
				want := 1
				if message.ScopeID == idleMessage.ScopeID {
					want = 0
				}
				if count != want {
					t.Fatalf("scope %s: want %d row(s), got %d", message.ScopeID, want, count)
				}
			}
		})
	}
}

// TestAIBudgetSettleFailureKeepsReservationFailClosed 验证结算失败时预留不会丢失：事务整体回滚，在途耗时保留，
// 耗时预算保持被占用，后续预留被拒绝而不是被放行。该场景只在 SQLite 上验证，因为故障注入框架仅支持 SQLite。
func TestAIBudgetSettleFailureKeepsReservationFailClosed(t *testing.T) {
	// template 是已迁移的空库模板，供故障注入存储复制。
	template := faultTemplate(t)
	// store、state、cleanup 是本测试独占的故障注入存储、故障倒计时与清理函数。
	store, state, cleanup := openFaultStore(t, template)
	defer cleanup()
	// ctx 是当前测试使用的请求上下文。
	ctx := context.Background()
	// suffix 保证测试用户名在模板库中唯一。
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	// created、err 分别表示测试用户是否创建成功及创建错误。
	if created, err := store.Users.Create(ctx, "budget_settle_"+suffix, "budget_settle_"+suffix+"@example.invalid", "test-password"); err != nil || !created {
		t.Fatalf("create budget owner: created=%v err=%v", created, err)
	}
	// owner、err 分别保存刚创建的测试用户及查询错误。
	owner, err := store.Users.GetByUsername(ctx, "budget_settle_"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	// cookieID 是产生预算消耗的测试账号。
	cookieID := "budget_settle_" + suffix
	// err 是把测试账号写入 Cookie 表失败的原因。
	if err := store.Cookies.Save(ctx, cookieID, "test-cookie", owner.ID); err != nil {
		t.Fatal(err)
	}
	// chatScope、messageScope 是当前测试使用的会话与消息作用域。
	chatScope, messageScope := budgetTestScopes()
	// limits 规定会话累计耗时上限为 500 毫秒，使在途预留足以占满预算。
	limits := AIBudgetLimits{MaxDurationMSPerChat: 500}
	// reservation 是首次预留结果，必须成功；此后故障才布防。
	reservation, err := store.AIBudget.Reserve(ctx, cookieID, chatScope, messageScope, limits)
	if err != nil {
		t.Fatalf("first reserve: %v", err)
	}
	// Settle 的数据库操作顺序固定为：开启事务、更新会话作用域、更新消息作用域、提交事务。
	// 在第 4 次操作（提交）注入失败，才能验证整个结算事务回滚而不是半途生效。
	state.remaining.Store(4)
	// settleErr 是注入提交失败后结算返回的错误，必须非 nil 以便调用方记录告警。
	settleErr := store.AIBudget.Settle(ctx, cookieID, *reservation, 100)
	if settleErr == nil {
		t.Fatal("settle must fail when the commit is injected to fail")
	}
	if !state.fired.Load() {
		t.Fatal("fault must fire on the settle commit")
	}
	// state 在结算失败后解除布防，避免影响后续断言用的查询。
	state.remaining.Store(0)
	// counters 保存结算失败后的预算计数，用于验证预留被保留而非被静默丢弃。
	counters, err := store.AIBudget.Counters(ctx, cookieID, []AIBudgetScope{chatScope, messageScope})
	if err != nil {
		t.Fatal(err)
	}
	// 预留耗时必须原样保留，已结算耗时必须仍为 0。
	if counters[AIBudgetScopeChat].ReservedMS != 500 || counters[AIBudgetScopeChat].DurationMS != 0 {
		t.Fatalf("failed settle must keep reservation: reserved=%d duration=%d", counters[AIBudgetScopeChat].ReservedMS, counters[AIBudgetScopeChat].DurationMS)
	}
	if counters[AIBudgetScopeMessage].ReservedMS != 500 || counters[AIBudgetScopeMessage].DurationMS != 0 {
		t.Fatalf("failed settle must keep message reservation: reserved=%d duration=%d", counters[AIBudgetScopeMessage].ReservedMS, counters[AIBudgetScopeMessage].DurationMS)
	}
	// 在途预留占满 500 毫秒预算后，后续预留必须被拒绝（fail-closed），不能因为结算失败而放行。
	if _, err := store.AIBudget.Reserve(ctx, cookieID, chatScope, AIBudgetScope{ScopeType: AIBudgetScopeMessage, ScopeID: "msg-after-failure"}, limits); !errors.Is(err, ErrAIBudgetExceeded) {
		t.Fatalf("reserve after failed settle want ErrAIBudgetExceeded, got %v", err)
	}
}

// TestAIBudgetRejectsMissingScopeAndAccount 验证缺少账号或作用域标识时拒绝预留，避免绕过硬上限。
func TestAIBudgetRejectsMissingScopeAndAccount(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前预算测试使用的请求上下文。
			ctx := context.Background()
			// cookieID 是产生预算消耗的测试账号。
			cookieID := newAIBudgetTestAccount(t, target, "budget_missing")
			// chatScope 是有效的会话作用域。
			chatScope := AIBudgetScope{ScopeType: AIBudgetScopeChat, ScopeID: "chat-1"}
			// err 是消息作用域标识为空时的预留错误，为空标识必须被拒绝以避免绕过硬上限。
			if _, err := target.store.AIBudget.Reserve(ctx, cookieID, chatScope, AIBudgetScope{ScopeType: AIBudgetScopeMessage, ScopeID: ""}, AIBudgetLimits{}); err == nil {
				t.Fatal("empty message scope must be rejected")
			}
			// err 是账号标识仅为空白字符时的预留错误，空白账号必须被拒绝以避免预算被记到无效账号上。
			if _, err := target.store.AIBudget.Reserve(ctx, " ", chatScope, chatScope, AIBudgetLimits{}); err == nil {
				t.Fatal("empty cookie must be rejected")
			}
		})
	}
}
