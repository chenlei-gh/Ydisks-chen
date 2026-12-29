package db

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// resaleBudgetTestScopes 返回转卖预算测试使用的固定会话与请求作用域。
// 作用域标识只是会话/请求标识，不得包含粘贴原文、提示词或任何凭证。
func resaleBudgetTestScopes() (ResaleAIBudgetScope, ResaleAIBudgetScope) {
	return ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeSession, ScopeID: "session-1"},
		ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-1"}
}

// newResaleAIBudgetTestUser 在指定方言的测试库里创建使用者并返回主键与预算仓储。
// Store 未装配转卖预算仓储，因此仓储必须直接构造并显式传入方言，保证「不存在则创建」语句形态正确。
func newResaleAIBudgetTestUser(t *testing.T, target testTarget, prefix string) (int64, *ResaleAIBudget) {
	t.Helper()
	// suffix 保证每个方言测试创建的使用者名称唯一。
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	// userID 是本测试使用者主键；转卖预算按使用者归属，不需要任何账号行。
	userID := seedTargetUser(t, target.store, target.name+"_"+prefix+"_"+suffix)
	// budget 是直接指向当前测试连接池的转卖预算仓储。
	budget := &ResaleAIBudget{DB: target.store.DB, Dialect: target.dialect}
	return userID, budget
}

// TestResaleAIBudgetUnrestrictedLimits 验证四项上限全部不限制时的判定与预留行为。
// 默认不受限是刻意选择：开箱即被熔断会让使用者无法完成任何转卖操作。
func TestResaleAIBudgetUnrestrictedLimits(t *testing.T) {
	// zero 是四项上限全为 0 的配置，表示该使用者未配置任何预算限制。
	zero := ResaleAIBudgetLimits{}
	if !zero.Unrestricted() {
		t.Fatal("四项上限全为 0 时必须判定为不受限")
	}
	// negative 是四项上限全为负数的配置；负数无法解释为可用额度，同样按不受限处理。
	negative := ResaleAIBudgetLimits{MaxCallsPerSession: -1, MaxCallsPerRequest: -1, MaxDurationMSPerSession: -1, MaxDurationMSPerRequest: -1}
	if !negative.Unrestricted() {
		t.Fatal("四项上限全为负时必须判定为不受限")
	}
	// limited 是只配置了会话调用次数上限的配置；任何一项有上限都不得判定为不受限。
	limited := ResaleAIBudgetLimits{MaxCallsPerSession: 1}
	if limited.Unrestricted() {
		t.Fatal("存在任一有效上限时不得判定为不受限")
	}
	// onlyDuration 是只配置了请求耗时上限的配置。
	onlyDuration := ResaleAIBudgetLimits{MaxDurationMSPerRequest: 100}
	if onlyDuration.Unrestricted() {
		t.Fatal("只配置耗时上限时不得判定为不受限")
	}
}

// TestResaleAIBudgetReserveRejectsWhenCallLimitExhausted 验证会话或请求调用次数耗尽后预留被拒绝且计数不再增加。
func TestResaleAIBudgetReserveRejectsWhenCallLimitExhausted(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前预算测试使用的请求上下文。
			ctx := context.Background()
			// userID、budget 是本测试使用者主键与转卖预算仓储。
			userID, budget := newResaleAIBudgetTestUser(t, target, "resale_budget_calls")
			// sessionScope、requestScope 是当前测试使用的会话与请求作用域。
			sessionScope, requestScope := resaleBudgetTestScopes()
			// limits 规定会话最多 2 次调用，单次请求最多 1 次调用。
			limits := ResaleAIBudgetLimits{MaxCallsPerSession: 2, MaxCallsPerRequest: 1}
			// reservation 是首次预留结果，必须成功。
			reservation, err := budget.Reserve(ctx, userID, sessionScope, requestScope, limits)
			if err != nil {
				t.Fatalf("首次预留: %v", err)
			}
			// err 是首次预留按实际耗时 100 毫秒结算失败的原因；结算失败会使后续拒绝断言失去前提。
			if err := budget.Settle(ctx, userID, *reservation, 100); err != nil {
				t.Fatalf("结算: %v", err)
			}
			// 第二次预留因请求调用次数上限为 1 而被拒绝，且会话计数不得被部分扣减。
			if _, err := budget.Reserve(ctx, userID, sessionScope, requestScope, limits); !errors.Is(err, ErrResaleAIBudgetExceeded) {
				t.Fatalf("第二次预留应返回 ErrResaleAIBudgetExceeded, got %v", err)
			}
			// counters 保存拒绝后的预算计数，用于验证事务整体回滚。
			counters, err := budget.Counters(ctx, userID, []ResaleAIBudgetScope{sessionScope, requestScope})
			if err != nil {
				t.Fatal(err)
			}
			if counters[ResaleAIBudgetScopeSession].Calls != 1 || counters[ResaleAIBudgetScopeRequest].Calls != 1 {
				t.Fatalf("被拒绝的预留不得增加计数: session=%d request=%d",
					counters[ResaleAIBudgetScopeSession].Calls, counters[ResaleAIBudgetScopeRequest].Calls)
			}
			// secondRequest 是同一会话下另一次转卖请求的作用域。
			secondRequest := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-2"}
			// err 是为新请求作用域预留预算的错误；它必须成功，否则说明上一次拒绝错误地部分扣减了会话额度。
			if _, err := budget.Reserve(ctx, userID, sessionScope, secondRequest, limits); err != nil {
				t.Fatalf("为新请求作用域预留: %v", err)
			}
			// 第三次预留因会话 2 次调用额度耗尽而被拒绝。
			if _, err := budget.Reserve(ctx, userID, sessionScope, ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-3"}, limits); !errors.Is(err, ErrResaleAIBudgetExceeded) {
				t.Fatalf("第三次预留应返回 ErrResaleAIBudgetExceeded, got %v", err)
			}
		})
	}
}

// TestResaleAIBudgetReserveRejectsWhenDurationExhausted 验证累计耗时（含在途预留）超过上限后预留被拒绝。
func TestResaleAIBudgetReserveRejectsWhenDurationExhausted(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前预算测试使用的请求上下文。
			ctx := context.Background()
			// userID、budget 是本测试使用者主键与转卖预算仓储。
			userID, budget := newResaleAIBudgetTestUser(t, target, "resale_budget_duration")
			// sessionScope、requestScope 是当前测试使用的会话与请求作用域。
			sessionScope, requestScope := resaleBudgetTestScopes()
			// limits 规定会话累计耗时上限为 500 毫秒；单次预留上限会被收紧到剩余额度。
			limits := ResaleAIBudgetLimits{MaxDurationMSPerSession: 500}
			// reservation 是首次预留，允许消耗的耗时应被收紧为 500 毫秒。
			reservation, err := budget.Reserve(ctx, userID, sessionScope, requestScope, limits)
			if err != nil {
				t.Fatalf("首次预留: %v", err)
			}
			if reservation.GrantMS != 500 {
				t.Fatalf("预留耗时应被收紧为 500, got %d", reservation.GrantMS)
			}
			// 在途预留占满 500 毫秒后，同会话下一次请求的预留必须被拒绝。
			if _, err := budget.Reserve(ctx, userID, sessionScope, ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-2"}, limits); !errors.Is(err, ErrResaleAIBudgetExceeded) {
				t.Fatalf("存在在途预留时应返回 ErrResaleAIBudgetExceeded, got %v", err)
			}
			// 结算时实际耗时超过预留，按预留值封顶计入 500 毫秒。
			if err := budget.Settle(ctx, userID, *reservation, 9_999); err != nil {
				t.Fatalf("结算: %v", err)
			}
			// counters 保存结算后的预算计数。
			counters, err := budget.Counters(ctx, userID, []ResaleAIBudgetScope{sessionScope})
			if err != nil {
				t.Fatal(err)
			}
			if counters[ResaleAIBudgetScopeSession].DurationMS != 500 || counters[ResaleAIBudgetScopeSession].ReservedMS != 0 {
				t.Fatalf("结算必须按预留封顶并释放在途预留: duration=%d reserved=%d",
					counters[ResaleAIBudgetScopeSession].DurationMS, counters[ResaleAIBudgetScopeSession].ReservedMS)
			}
			// 已结算耗时达到上限后，新请求预留仍被拒绝。
			if _, err := budget.Reserve(ctx, userID, sessionScope, ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-3"}, limits); !errors.Is(err, ErrResaleAIBudgetExceeded) {
				t.Fatalf("耗时耗尽后应返回 ErrResaleAIBudgetExceeded, got %v", err)
			}
		})
	}
}

// TestResaleAIBudgetZeroLimitsKeepUnrestrictedBehavior 验证上限为 0 时表示不限制，预留始终成功。
func TestResaleAIBudgetZeroLimitsKeepUnrestrictedBehavior(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前预算测试使用的请求上下文。
			ctx := context.Background()
			// userID、budget 是本测试使用者主键与转卖预算仓储。
			userID, budget := newResaleAIBudgetTestUser(t, target, "resale_budget_unlimited")
			// sessionScope、requestScope 是当前测试使用的会话与请求作用域。
			sessionScope, requestScope := resaleBudgetTestScopes()
			// limits 全部为 0，表示该使用者未配置任何预算限制。
			limits := ResaleAIBudgetLimits{}
			// i 是当前进行的不受限制预留序号。
			for i := 0; i < 5; i++ {
				// reservation 是第 i 次预留结果；不限制时 GrantMS 固定为单次上限。
				reservation, err := budget.Reserve(ctx, userID, sessionScope, requestScope, limits)
				if err != nil {
					t.Fatalf("第 %d 次预留: %v", i, err)
				}
				if reservation.GrantMS != ResaleAIBudgetMaxGrantMS {
					t.Fatalf("不受限时预留耗时应为 %d, got %d", ResaleAIBudgetMaxGrantMS, reservation.GrantMS)
				}
				// err 是第 i 次预留按实际耗时 10 毫秒结算失败的原因；结算失败会导致最终累计耗时断言不准确。
				if err := budget.Settle(ctx, userID, *reservation, 10); err != nil {
					t.Fatalf("第 %d 次结算: %v", i, err)
				}
			}
			// counters 保存五次预留结算后的预算计数。
			counters, err := budget.Counters(ctx, userID, []ResaleAIBudgetScope{sessionScope})
			if err != nil {
				t.Fatal(err)
			}
			if counters[ResaleAIBudgetScopeSession].Calls != 5 || counters[ResaleAIBudgetScopeSession].DurationMS != 50 {
				t.Fatalf("不受限计数应为 calls=5 duration=50, got calls=%d duration=%d",
					counters[ResaleAIBudgetScopeSession].Calls, counters[ResaleAIBudgetScopeSession].DurationMS)
			}
		})
	}
}

// TestResaleAIBudgetConcurrentReserveNeverExceedsHardLimit 验证并发预留不会突破调用次数硬上限。
func TestResaleAIBudgetConcurrentReserveNeverExceedsHardLimit(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前预算测试使用的请求上下文。
			ctx := context.Background()
			// userID、budget 是本测试使用者主键与转卖预算仓储。
			userID, budget := newResaleAIBudgetTestUser(t, target, "resale_budget_concurrent")
			// sessionScope、requestScope 是所有并发预留竞争的同一会话与请求作用域。
			sessionScope, requestScope := resaleBudgetTestScopes()
			// limits 规定会话最多 3 次调用。
			limits := ResaleAIBudgetLimits{MaxCallsPerSession: 3}
			// granted 统计成功预留的次数；rejected 统计被预算拒绝的次数。
			var granted, rejected int
			// mu 保护 granted 与 rejected 两个并发计数器。
			var mu sync.Mutex
			// wg 等待全部并发预留结束。
			var wg sync.WaitGroup
			// i 是当前并发预留的序号。
			for i := 0; i < 12; i++ {
				wg.Add(1)
				go func() { // 该 goroutine 模拟一次并发的转卖模型请求尝试预留预算。
					defer wg.Done()
					// err 是本次并发预留的结果错误：ErrResaleAIBudgetExceeded 表示被预算正常拒绝，其他错误视为测试失败。
					_, err := budget.Reserve(ctx, userID, sessionScope, requestScope, limits)
					mu.Lock()
					defer mu.Unlock()
					if errors.Is(err, ErrResaleAIBudgetExceeded) {
						rejected++
						return
					}
					if err != nil {
						t.Errorf("并发预留: %v", err)
						return
					}
					granted++
				}()
			}
			wg.Wait()
			if granted != 3 || rejected != 9 {
				t.Fatalf("并发预留应为 granted=3 rejected=9, got granted=%d rejected=%d", granted, rejected)
			}
		})
	}
}

// TestMultiDB_ResaleAIBudgetPruneIdleCountersKeepsActiveAndReservedRows 验证清理只删除空闲且无在途预留的计数器，
// 活跃行与带在途预留的行必须保留；被清理的空闲作用域再次使用时会重新获得完整预算。
// 函数名以 TestMultiDB_ 开头，使 CI 的 make test-multidb（只跑 ^TestMultiDB_）会在 MySQL 与 PostgreSQL 上执行它。
func TestMultiDB_ResaleAIBudgetPruneIdleCountersKeepsActiveAndReservedRows(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前预算测试使用的请求上下文。
			ctx := context.Background()
			// userID、budget 是本测试使用者主键与转卖预算仓储。
			userID, budget := newResaleAIBudgetTestUser(t, target, "resale_budget_prune")
			// sessionScope 是三个用例共用的会话作用域。
			sessionScope := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeSession, ScopeID: "session-prune"}
			// idleRequest 是将被标记为空闲且已结算的请求作用域，应被删除。
			idleRequest := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-idle"}
			// reservedRequest 是将被标记为空闲但仍带在途预留的请求作用域，必须保留。
			reservedRequest := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-reserved"}
			// activeRequest 是最近更新的请求作用域，必须保留。
			activeRequest := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-active"}
			// 三次预留各自占用一个请求作用域，并且不设上限以便全部成功。
			for _, request := range []ResaleAIBudgetScope{idleRequest, reservedRequest, activeRequest} { // request 是当前要创建计数行的请求作用域。
				// reservation 是为当前请求作用域创建计数行的预留结果。
				reservation, err := budget.Reserve(ctx, userID, sessionScope, request, ResaleAIBudgetLimits{})
				if err != nil {
					t.Fatalf("预留 %s: %v", request.ScopeID, err)
				}
				// idleRequest 结算后释放预留；reservedRequest 故意不结算以模拟在途请求；activeRequest 也结算。
				if request.ScopeID != reservedRequest.ScopeID {
					// err 是结算当前请求作用域预留的错误；结算失败会使后续「空闲」判定失去前提。
					if err := budget.Settle(ctx, userID, *reservation, 10); err != nil {
						t.Fatalf("结算 %s: %v", request.ScopeID, err)
					}
				}
			}
			// cutoff 是保留期分界线：早于此时间且无在途预留的行为空闲，应被删除。
			cutoff := time.Now().UTC().Add(-24 * time.Hour).Unix()
			// 把 idleRequest 与 reservedRequest 的最后活动时间改到分界线之前，模拟长期无活动。
			if _, err := target.store.DB.ExecContext(ctx, `UPDATE resale_ai_budget_counters SET updated_at_unix=? WHERE user_id=? AND scope_id IN (?,?)`,
				cutoff-1, userID, idleRequest.ScopeID, reservedRequest.ScopeID); err != nil {
				t.Fatal(err)
			}
			// removed、err 是清理返回的删除行数及错误；只应删掉 idleRequest 一行。
			removed, err := budget.PruneIdleCounters(ctx, cutoff)
			if err != nil {
				t.Fatalf("清理: %v", err)
			}
			if removed != 1 {
				t.Fatalf("清理必须只删除空闲且已结算的那一行, removed=%d", removed)
			}
			// Counters 按作用域类型聚合，同一类型的多行会相互覆盖，因此逐行查询存在性来核对保留范围。
			for _, request := range []ResaleAIBudgetScope{idleRequest, reservedRequest, activeRequest} { // request 是当前核对存在性的请求作用域。
				// count 是该作用域清理后剩余的行数。
				var count int
				// err 是逐行统计当前请求作用域剩余行数的错误。
				if err := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_ai_budget_counters WHERE user_id=? AND scope_type=? AND scope_id=?`,
					userID, string(request.ScopeType), request.ScopeID).Scan(&count); err != nil {
					t.Fatal(err)
				}
				// want 是该作用域期望的剩余行数：仅 idleRequest 应为 0。
				want := 1
				if request.ScopeID == idleRequest.ScopeID {
					want = 0
				}
				if count != want {
					t.Fatalf("作用域 %s: 期望剩余 %d 行, got %d", request.ScopeID, want, count)
				}
			}
			// 被清理的空闲作用域再次使用时必须重新获得完整预算：这里验证它能重新预留成功。
			if _, err := budget.Reserve(ctx, userID, sessionScope, idleRequest, ResaleAIBudgetLimits{MaxCallsPerRequest: 1}); err != nil {
				t.Fatalf("清理后的空闲作用域应重新获得预算: %v", err)
			}
		})
	}
}

// TestResaleAIBudgetSettleFailureKeepsReservationFailClosed 验证结算失败时预留不会丢失：事务整体回滚，在途耗时保留，
// 耗时预算保持被占用，后续预留被拒绝而不是被放行。该场景只在 SQLite 上验证，因为故障注入框架仅支持 SQLite。
func TestResaleAIBudgetSettleFailureKeepsReservationFailClosed(t *testing.T) {
	// template 是已迁移的空库模板，供故障注入存储复制。
	template := faultTemplate(t)
	// store、state、cleanup 是本测试独占的故障注入存储、故障倒计时与清理函数。
	store, state, cleanup := openFaultStore(t, template)
	defer cleanup()
	// ctx 是当前测试使用的请求上下文。
	ctx := context.Background()
	// suffix 保证测试使用者名称在模板库中唯一。
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	// userID 是本测试使用者主键；转卖预算按使用者归属，不需要任何账号行。
	userID := seedTargetUser(t, store, "resale_budget_settle_"+suffix)
	// budget 是直接指向故障注入连接池的转卖预算仓储。
	budget := &ResaleAIBudget{DB: store.DB, Dialect: DialectSQLite}
	// sessionScope、requestScope 是当前测试使用的会话与请求作用域。
	sessionScope, requestScope := resaleBudgetTestScopes()
	// limits 规定会话累计耗时上限为 500 毫秒，使在途预留足以占满预算。
	limits := ResaleAIBudgetLimits{MaxDurationMSPerSession: 500}
	// reservation 是首次预留结果，必须成功；此后故障才布防。
	reservation, err := budget.Reserve(ctx, userID, sessionScope, requestScope, limits)
	if err != nil {
		t.Fatalf("首次预留: %v", err)
	}
	// Settle 的数据库操作顺序固定为：开启事务、更新会话作用域、更新请求作用域、提交事务。
	// 在第 4 次操作（提交）注入失败，才能验证整个结算事务回滚而不是半途生效。
	state.remaining.Store(4)
	// settleErr 是注入提交失败后结算返回的错误，必须非 nil 以便调用方记录告警。
	settleErr := budget.Settle(ctx, userID, *reservation, 100)
	if settleErr == nil {
		t.Fatal("注入提交失败后结算必须返回错误")
	}
	if !state.fired.Load() {
		t.Fatal("故障必须在结算提交时触发")
	}
	// state 在结算失败后解除布防，避免影响后续断言用的查询。
	state.remaining.Store(0)
	// counters 保存结算失败后的预算计数，用于验证预留被保留而非被静默丢弃。
	counters, err := budget.Counters(ctx, userID, []ResaleAIBudgetScope{sessionScope, requestScope})
	if err != nil {
		t.Fatal(err)
	}
	// 预留耗时必须原样保留，已结算耗时必须仍为 0。
	if counters[ResaleAIBudgetScopeSession].ReservedMS != 500 || counters[ResaleAIBudgetScopeSession].DurationMS != 0 {
		t.Fatalf("结算失败必须保留预留: reserved=%d duration=%d",
			counters[ResaleAIBudgetScopeSession].ReservedMS, counters[ResaleAIBudgetScopeSession].DurationMS)
	}
	if counters[ResaleAIBudgetScopeRequest].ReservedMS != 500 || counters[ResaleAIBudgetScopeRequest].DurationMS != 0 {
		t.Fatalf("结算失败必须保留请求作用域预留: reserved=%d duration=%d",
			counters[ResaleAIBudgetScopeRequest].ReservedMS, counters[ResaleAIBudgetScopeRequest].DurationMS)
	}
	// 在途预留占满 500 毫秒预算后，后续预留必须被拒绝（fail-closed），不能因为结算失败而放行。
	if _, err := budget.Reserve(ctx, userID, sessionScope, ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-after-failure"}, limits); !errors.Is(err, ErrResaleAIBudgetExceeded) {
		t.Fatalf("结算失败后预留应返回 ErrResaleAIBudgetExceeded, got %v", err)
	}
}

// TestResaleAIBudgetRejectsMissingScopeAndUser 验证缺少使用者或作用域标识时预留与结算都被拒绝，避免绕过硬上限。
func TestResaleAIBudgetRejectsMissingScopeAndUser(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前预算测试使用的请求上下文。
			ctx := context.Background()
			// userID、budget 是本测试使用者主键与转卖预算仓储。
			userID, budget := newResaleAIBudgetTestUser(t, target, "resale_budget_missing")
			// sessionScope 是有效的会话作用域。
			sessionScope := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeSession, ScopeID: "session-1"}
			// err 是请求作用域标识为空时的预留错误；为空标识必须被拒绝以避免绕过硬上限。
			if _, err := budget.Reserve(ctx, userID, sessionScope, ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: ""}, ResaleAIBudgetLimits{}); err == nil {
				t.Fatal("空的请求作用域标识必须被拒绝")
			}
			// err 是会话作用域标识仅为空白字符时的预留错误；空白同样无法定位到具体作用域。
			if _, err := budget.Reserve(ctx, userID, ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeSession, ScopeID: "  "}, sessionScope, ResaleAIBudgetLimits{}); err == nil {
				t.Fatal("空白的会话作用域标识必须被拒绝")
			}
			// err 是使用者标识非正时的预留错误；非正使用者无法归属预算。
			if _, err := budget.Reserve(ctx, 0, sessionScope, ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-1"}, ResaleAIBudgetLimits{}); err != ErrInvalidUserID {
				t.Fatalf("使用者标识非正必须返回 ErrInvalidUserID, got %v", err)
			}
			// reservation 是用于结算校验的合法预留结果。
			reservation, err := budget.Reserve(ctx, userID, sessionScope, ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-1"}, ResaleAIBudgetLimits{})
			if err != nil {
				t.Fatalf("合法预留: %v", err)
			}
			// err 是使用者标识非正时结算返回的参数校验错误；结算不得把预留记到无效使用者上。
			if err := budget.Settle(ctx, 0, *reservation, 10); err != ErrInvalidUserID {
				t.Fatalf("结算时使用者标识非正必须返回 ErrInvalidUserID, got %v", err)
			}
			// err 是查询不存在的作用域时不报错、结果中不出现该作用域的核对错误。
			if _, err := budget.Counters(ctx, userID, []ResaleAIBudgetScope{{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-absent"}}); err != nil {
				t.Fatalf("查询不存在的作用域不应报错: %v", err)
			}
			// err 是使用者标识非正时计数查询返回的参数校验错误。
			if _, err := budget.Counters(ctx, -1, []ResaleAIBudgetScope{sessionScope}); err != ErrInvalidUserID {
				t.Fatalf("计数查询时使用者标识非正必须返回 ErrInvalidUserID, got %v", err)
			}
		})
	}
}

// TestResaleAIBudgetRejectsUninitializedStore 验证未装配的预算仓储拒绝一切操作，而不是触碰数据库。
func TestResaleAIBudgetRejectsUninitializedStore(t *testing.T) {
	// ctx 是当前校验测试使用的请求上下文。
	ctx := context.Background()
	// sessionScope、requestScope 是当前测试使用的会话与请求作用域。
	sessionScope, requestScope := resaleBudgetTestScopes()
	// nilBudget 是完全未装配的预算仓储实例。
	var nilBudget *ResaleAIBudget
	// err 是未装配仓储预留时返回的初始化错误。
	if _, err := nilBudget.Reserve(ctx, 1, sessionScope, requestScope, ResaleAIBudgetLimits{}); err == nil {
		t.Fatal("未装配仓储必须拒绝预留")
	}
	// err 是未装配仓储结算时返回的初始化错误。
	if err := nilBudget.Settle(ctx, 1, ResaleAIBudgetReservation{Session: sessionScope, Request: requestScope, GrantMS: 10}, 1); err == nil {
		t.Fatal("未装配仓储必须拒绝结算")
	}
	// err 是未装配仓储查询计数时返回的初始化错误。
	if _, err := nilBudget.Counters(ctx, 1, []ResaleAIBudgetScope{sessionScope}); err == nil {
		t.Fatal("未装配仓储必须拒绝计数查询")
	}
	// err 是未装配仓储清理时返回的初始化错误。
	if _, err := nilBudget.PruneIdleCounters(ctx, 1); err == nil {
		t.Fatal("未装配仓储必须拒绝清理")
	}
	// emptyBudget 是连接池为空的预算仓储实例。
	emptyBudget := &ResaleAIBudget{}
	// err 是连接池为空时预留返回的初始化错误。
	if _, err := emptyBudget.Reserve(ctx, 1, sessionScope, requestScope, ResaleAIBudgetLimits{}); err == nil {
		t.Fatal("连接池为空时必须拒绝预留")
	}
	// err 是连接池为空时清理返回的初始化错误。
	if _, err := emptyBudget.PruneIdleCounters(ctx, 1); err == nil {
		t.Fatal("连接池为空时必须拒绝清理")
	}
}
