package db

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// TestMultiDB_ResaleAIBudgetConcurrentSingleCall 验证 00076 预算计数器在三方言下的并发抢占原子性：
// 会话调用上限为 1 时 8 个并发预留恰好 1 个成功，其余返回预算耗尽哨兵，且失败者的请求作用域插入随事务回滚不残留。
func TestMultiDB_ResaleAIBudgetConcurrentSingleCall(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本，避免循环变量复用。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本测试顺序读写使用的上下文。
			ctx := context.Background()
			// userID 是产生预算消耗的真实临时用户，满足计数器表用户外键。
			userID := seedTargetUser(t, target.store, target.name+"_budget_single")
			// limits 只限制会话累计调用次数为 1，用于验证并发抢占恰好一次成功。
			limits := ResaleAIBudgetLimits{MaxCallsPerSession: 1}
			// sessionScope 是所有并发预留共用的会话作用域。
			sessionScope := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeSession, ScopeID: "session-single"}
			// barrier 是同时释放 8 个预留 goroutine 的同步屏障。
			barrier := make(chan struct{})
			// wg 等待全部并发预留 goroutine 结束，避免泄漏。
			var wg sync.WaitGroup
			// reservations、reserveErrs 按槽位收集每个 goroutine 的预留结果与错误。
			var (
				reservations [8]*ResaleAIBudgetReservation
				reserveErrs  [8]error
			)
			// reserveCtx 限定并发预留总时长，防止数据库锁等待导致测试挂死。
			reserveCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			// slot 是当前并发预留 goroutine 的结果槽下标。
			for slot := 0; slot < 8; slot++ {
				wg.Add(1)
				go func(idx int) { // 该 goroutine 模拟一次同会话、不同请求作用域的并发预算预留。
					defer wg.Done()
					<-barrier
					reservations[idx], reserveErrs[idx] = target.store.ResaleAIBudget.Reserve(reserveCtx, userID, sessionScope,
						ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: fmt.Sprintf("request-single-%d", idx)}, limits)
				}(slot)
			}
			close(barrier)
			wg.Wait()
			// successCount 统计成功预留的 goroutine 数量，契约要求恰好为 1。
			successCount := 0
			// winner 保存唯一成功预留的结果，用于核对 GrantMS 与后续结算。
			var winner *ResaleAIBudgetReservation
			// idx 是当前核对并发预留结果的槽位下标。
			for idx := 0; idx < 8; idx++ {
				if reserveErrs[idx] == nil {
					successCount++
					winner = reservations[idx]
				} else if !errors.Is(reserveErrs[idx], ErrResaleAIBudgetExceeded) {
					t.Fatalf("并发预留失败应返回预算耗尽哨兵 slot=%d: %v", idx, reserveErrs[idx])
				}
			}
			if successCount != 1 || winner == nil {
				t.Fatalf("会话上限 1 时并发预留应恰好 1 次成功，实际 %d", successCount)
			}
			if winner.GrantMS != ResaleAIBudgetMaxGrantMS {
				t.Fatalf("无耗时限制时 GrantMS 应为默认上限 %d，got %d", ResaleAIBudgetMaxGrantMS, winner.GrantMS)
			}
			// sessionCounters 是按作用域类型聚合的会话预算计数快照。
			sessionCounters, counterErr := target.store.ResaleAIBudget.Counters(ctx, userID, []ResaleAIBudgetScope{sessionScope})
			if counterErr != nil {
				t.Fatal(counterErr)
			}
			// sessionCounter 是会话作用域的当前计数：1 次调用、全额在途预留、尚未结算。
			sessionCounter := sessionCounters[ResaleAIBudgetScopeSession]
			if sessionCounter.Calls != 1 || sessionCounter.ReservedMS != ResaleAIBudgetMaxGrantMS || sessionCounter.DurationMS != 0 {
				t.Fatalf("并发后会话计数不符: %+v", sessionCounter)
			}
			// requestRows 是请求作用域计数器行数；失败者的 insertIgnore 必须随事务回滚，只保留成功者一行。
			var requestRows int
			if // reqCountErr 是统计请求作用域计数器行数的数据库错误。
			reqCountErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_ai_budget_counters WHERE user_id=? AND scope_type=?`, userID, string(ResaleAIBudgetScopeRequest)).Scan(&requestRows); reqCountErr != nil {
				t.Fatal(reqCountErr)
			}
			if requestRows != 1 {
				t.Fatalf("失败者请求作用域插入应回滚，请求行数=%d 期望 1", requestRows)
			}
			if // settleErr 是结算成功预留（实际耗时 1234ms）的数据库错误。
			settleErr := target.store.ResaleAIBudget.Settle(ctx, userID, *winner, 1234); settleErr != nil {
				t.Fatal(settleErr)
			}
			// settledCounters 是结算后的会话计数快照。
			settledCounters, settledErr := target.store.ResaleAIBudget.Counters(ctx, userID, []ResaleAIBudgetScope{sessionScope})
			if settledErr != nil {
				t.Fatal(settledErr)
			}
			// settledSession 是结算后的会话计数：累计耗时 1234、在途预留归零、调用次数仍 1。
			settledSession := settledCounters[ResaleAIBudgetScopeSession]
			if settledSession.DurationMS != 1234 || settledSession.ReservedMS != 0 || settledSession.Calls != 1 {
				t.Fatalf("结算后会话计数不符: %+v", settledSession)
			}
			// againErr 是额度耗尽后再次预留的错误，契约要求哨兵拒绝。
			_, againErr := target.store.ResaleAIBudget.Reserve(ctx, userID, sessionScope,
				ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-single-after"}, limits)
			if !errors.Is(againErr, ErrResaleAIBudgetExceeded) {
				t.Fatalf("调用次数耗尽后再次预留应返回哨兵，got %v", againErr)
			}
			// finalCounters 是再次被拒后的会话计数，调用次数必须保持 1 不被拒绝请求增加。
			finalCounters, finalErr := target.store.ResaleAIBudget.Counters(ctx, userID, []ResaleAIBudgetScope{sessionScope})
			if finalErr != nil {
				t.Fatal(finalErr)
			}
			if finalCounters[ResaleAIBudgetScopeSession].Calls != 1 {
				t.Fatalf("被拒预留不得增加调用次数，got %d", finalCounters[ResaleAIBudgetScopeSession].Calls)
			}
		})
	}
}

// TestMultiDB_ResaleAIBudgetSettleCapsAtGrant 验证 00076 结算封顶与剩余额度收紧在三方言下的一致性：
// 实际耗时超过 GrantMS 时累计封顶到 GrantMS，负数耗时按 0 计，部分结算后再次预留的 GrantMS 收紧到剩余额度。
func TestMultiDB_ResaleAIBudgetSettleCapsAtGrant(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本，避免循环变量复用。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本测试读写使用的上下文。
			ctx := context.Background()
			// userID 是产生预算消耗的真实临时用户。
			userID := seedTargetUser(t, target.store, target.name+"_budget_cap")
			// limits 把会话与请求耗时上限都设为 5000ms，使单次预留 GrantMS 收紧到 5000。
			limits := ResaleAIBudgetLimits{MaxDurationMSPerSession: 5000, MaxDurationMSPerRequest: 5000}
			// sessionScope 是封顶测试共用的会话作用域。
			sessionScope := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeSession, ScopeID: "session-cap"}
			// res 是首次预留结果，GrantMS 应为 5000。
			res, resErr := target.store.ResaleAIBudget.Reserve(ctx, userID, sessionScope,
				ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-cap-1"}, limits)
			if resErr != nil {
				t.Fatal(resErr)
			}
			if res.GrantMS != 5000 {
				t.Fatalf("耗时上限 5000 时 GrantMS 应收紧到 5000，got %d", res.GrantMS)
			}
			if // settleErr 是结算远超 GrantMS 的实际耗时（999999ms）的数据库错误。
			settleErr := target.store.ResaleAIBudget.Settle(ctx, userID, *res, 999999); settleErr != nil {
				t.Fatal(settleErr)
			}
			// cappedCounters 是封顶结算后的会话计数快照。
			cappedCounters, cappedErr := target.store.ResaleAIBudget.Counters(ctx, userID, []ResaleAIBudgetScope{sessionScope})
			if cappedErr != nil {
				t.Fatal(cappedErr)
			}
			// cappedSession 是封顶后的会话计数：累计耗时封顶 5000、在途预留归零。
			cappedSession := cappedCounters[ResaleAIBudgetScopeSession]
			if cappedSession.DurationMS != 5000 || cappedSession.ReservedMS != 0 || cappedSession.Calls != 1 {
				t.Fatalf("结算应封顶到 GrantMS 且释放在途预留: %+v", cappedSession)
			}
			// exhaustedErr 是耗时耗尽后再次预留的错误，第一阶段剩余额度≤0 应直接哨兵拒绝。
			_, exhaustedErr := target.store.ResaleAIBudget.Reserve(ctx, userID, sessionScope,
				ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-cap-2"}, limits)
			if !errors.Is(exhaustedErr, ErrResaleAIBudgetExceeded) {
				t.Fatalf("耗时额度耗尽后预留应返回哨兵，got %v", exhaustedErr)
			}
			// exhaustedCounters 是被拒后的会话计数，调用次数不得增加。
			exhaustedCounters, exhaustedCountErr := target.store.ResaleAIBudget.Counters(ctx, userID, []ResaleAIBudgetScope{sessionScope})
			if exhaustedCountErr != nil {
				t.Fatal(exhaustedCountErr)
			}
			if exhaustedCounters[ResaleAIBudgetScopeSession].Calls != 1 {
				t.Fatalf("被拒预留不得增加调用次数，got %d", exhaustedCounters[ResaleAIBudgetScopeSession].Calls)
			}
			// negSession 是负数结算测试的独立会话，避免与封顶测试计数互相影响。
			negSession := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeSession, ScopeID: "session-cap-neg"}
			// negRes 是负数结算测试的预留结果。
			negRes, negErr := target.store.ResaleAIBudget.Reserve(ctx, userID, negSession,
				ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-cap-neg"}, limits)
			if negErr != nil {
				t.Fatal(negErr)
			}
			if // negSettleErr 是结算负数实际耗时（-100ms）的数据库错误，应按 0 计。
			negSettleErr := target.store.ResaleAIBudget.Settle(ctx, userID, *negRes, -100); negSettleErr != nil {
				t.Fatal(negSettleErr)
			}
			// negCounters 是负数结算后的会话计数快照。
			negCounters, negCountErr := target.store.ResaleAIBudget.Counters(ctx, userID, []ResaleAIBudgetScope{negSession})
			if negCountErr != nil {
				t.Fatal(negCountErr)
			}
			// negSessionCounter 是负数结算后的会话计数：累计耗时 0、在途预留归零。
			negSessionCounter := negCounters[ResaleAIBudgetScopeSession]
			if negSessionCounter.DurationMS != 0 || negSessionCounter.ReservedMS != 0 {
				t.Fatalf("负数耗时应按 0 结算并释放预留: %+v", negSessionCounter)
			}
			// negAgainRes 是负数结算后再次预留，剩余额度完整，GrantMS 应恢复 5000。
			negAgainRes, negAgainErr := target.store.ResaleAIBudget.Reserve(ctx, userID, negSession,
				ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-cap-neg-2"}, limits)
			if negAgainErr != nil {
				t.Fatal(negAgainErr)
			}
			if negAgainRes.GrantMS != 5000 {
				t.Fatalf("负数结算后剩余额度完整，GrantMS 应为 5000，got %d", negAgainRes.GrantMS)
			}
			// partSession 是部分结算测试的独立会话。
			partSession := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeSession, ScopeID: "session-cap-part"}
			// partRes 是部分结算测试的首次预留，GrantMS 5000。
			partRes, partErr := target.store.ResaleAIBudget.Reserve(ctx, userID, partSession,
				ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-cap-part-1"}, limits)
			if partErr != nil {
				t.Fatal(partErr)
			}
			if // partSettleErr 是结算部分实际耗时（2000ms）的数据库错误。
			partSettleErr := target.store.ResaleAIBudget.Settle(ctx, userID, *partRes, 2000); partSettleErr != nil {
				t.Fatal(partSettleErr)
			}
			// nextRes 是部分结算后再次预留，GrantMS 应收紧到剩余 3000ms。
			nextRes, nextErr := target.store.ResaleAIBudget.Reserve(ctx, userID, partSession,
				ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-cap-part-2"}, limits)
			if nextErr != nil {
				t.Fatal(nextErr)
			}
			if nextRes.GrantMS != 3000 {
				t.Fatalf("部分结算后 GrantMS 应收紧到剩余 3000，got %d", nextRes.GrantMS)
			}
		})
	}
}

// TestMultiDB_ResaleAIBudgetUnrestrictedReserve 验证 00076 四项上限全 0 的不受限语义在三方言下一致：
// 多次预留均成功且不受次数/耗时闸门限制，Settle 仍照常释放在途预留并累计实际耗时（源码无不受限短路）。
func TestMultiDB_ResaleAIBudgetUnrestrictedReserve(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本，避免循环变量复用。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本测试读写使用的上下文。
			ctx := context.Background()
			// userID 是产生预算消耗的真实临时用户。
			userID := seedTargetUser(t, target.store, target.name+"_budget_free")
			// freeLimits 四项全 0，Unrestricted 为真，预留不受次数与耗时闸门限制。
			freeLimits := ResaleAIBudgetLimits{}
			if !freeLimits.Unrestricted() {
				t.Fatalf("四项全 0 的预算上限应判定为不受限")
			}
			// sessionScope 是不受限测试共用的会话作用域。
			sessionScope := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeSession, ScopeID: "session-free"}
			// reservations 收集三次不受限预留结果，供后续逐一结算。
			var reservations [3]*ResaleAIBudgetReservation
			// i 是当前不受限预留的序号。
			for i := 0; i < 3; i++ {
				// res、resErr 保存第 i 次不受限预留的结果与错误。
				res, resErr := target.store.ResaleAIBudget.Reserve(ctx, userID, sessionScope,
					ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: fmt.Sprintf("request-free-%d", i)}, freeLimits)
				if resErr != nil {
					t.Fatalf("不受限第 %d 次预留不应失败: %v", i, resErr)
				}
				if res.GrantMS != ResaleAIBudgetMaxGrantMS {
					t.Fatalf("不受限预留 GrantMS 应为默认上限 %d，got %d", ResaleAIBudgetMaxGrantMS, res.GrantMS)
				}
				reservations[i] = res
			}
			// beforeCounters 是三次预留后会话计数快照：3 次调用、累计在途预留 90000ms。
			beforeCounters, beforeErr := target.store.ResaleAIBudget.Counters(ctx, userID, []ResaleAIBudgetScope{sessionScope})
			if beforeErr != nil {
				t.Fatal(beforeErr)
			}
			// beforeSession 是三次预留后的会话计数。
			beforeSession := beforeCounters[ResaleAIBudgetScopeSession]
			if beforeSession.Calls != 3 || beforeSession.ReservedMS != 3*ResaleAIBudgetMaxGrantMS {
				t.Fatalf("不受限三次预留计数不符: %+v", beforeSession)
			}
			// i 是当前结算的不受限预留序号。
			for i := 0; i < 3; i++ {
				if // settleErr 是结算第 i 次不受限预留（实际耗时 100ms）的数据库错误。
				settleErr := target.store.ResaleAIBudget.Settle(ctx, userID, *reservations[i], 100); settleErr != nil {
					t.Fatalf("不受限结算第 %d 次不应失败: %v", i, settleErr)
				}
			}
			// afterCounters 是三次结算后的会话计数快照：累计耗时 300ms、在途预留归零。
			afterCounters, afterErr := target.store.ResaleAIBudget.Counters(ctx, userID, []ResaleAIBudgetScope{sessionScope})
			if afterErr != nil {
				t.Fatal(afterErr)
			}
			// afterSession 是三次结算后的会话计数，验证不受限时 Settle 仍照常释放与累计。
			afterSession := afterCounters[ResaleAIBudgetScopeSession]
			if afterSession.DurationMS != 300 || afterSession.ReservedMS != 0 || afterSession.Calls != 3 {
				t.Fatalf("不受限结算后计数不符: %+v", afterSession)
			}
			// fourthRes 是第四次不受限预留，仍应成功且调用次数加一。
			fourthRes, fourthErr := target.store.ResaleAIBudget.Reserve(ctx, userID, sessionScope,
				ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "request-free-3"}, freeLimits)
			if fourthErr != nil {
				t.Fatal(fourthErr)
			}
			if fourthRes.GrantMS != ResaleAIBudgetMaxGrantMS {
				t.Fatalf("不受限第四次预留 GrantMS 应为默认上限，got %d", fourthRes.GrantMS)
			}
			// finalCounters 是第四次预留后的会话计数，调用次数应为 4。
			finalCounters, finalErr := target.store.ResaleAIBudget.Counters(ctx, userID, []ResaleAIBudgetScope{sessionScope})
			if finalErr != nil {
				t.Fatal(finalErr)
			}
			if finalCounters[ResaleAIBudgetScopeSession].Calls != 4 {
				t.Fatalf("不受限第四次预留后调用次数应为 4，got %d", finalCounters[ResaleAIBudgetScopeSession].Calls)
			}
		})
	}
}

// TestMultiDB_ResaleAIBudgetPruneIdleStrictBeforeBoundary 验证 00076 空闲计数器清理的严格边界与在途预留保护在三方言下一致：
// 只删除 updated_at_unix 严格早于 before 且 reserved_ms<=0 的行；等于 before 的行、带在途预留的旧行、晚于 before 的新行均保留，重复清理幂等。
func TestMultiDB_ResaleAIBudgetPruneIdleStrictBeforeBoundary(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本，避免循环变量复用。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本测试读写使用的上下文。
			ctx := context.Background()
			// userID 是拥有预算计数器的真实临时用户。
			userID := seedTargetUser(t, target.store, target.name+"_budget_prune")
			// before 是清理 cutoff 时间戳，用于构造严格小于/等于/大于三种边界。
			before := int64(1700000000)
			// freeLimits 四项全 0，确保预留与结算只受测试构造的时间影响而不被额度闸门拒绝。
			freeLimits := ResaleAIBudgetLimits{}
			// sessionScope 是清理测试共用的会话作用域，其行始终带在途预留因而受保护。
			sessionScope := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeSession, ScopeID: "session-prune"}
			// scopeRowCount 查询指定作用域的计数器行数，用于核对清理是否误删。
			scopeRowCount := func(scopeType ResaleAIBudgetScopeType, scopeID string) int {
				// n 是该作用域当前存在的计数器行数。
				var n int
				if // qErr 是查询计数器行数的数据库错误。
				qErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_ai_budget_counters WHERE user_id=? AND scope_type=? AND scope_id=?`, userID, string(scopeType), scopeID).Scan(&n); qErr != nil {
					t.Fatalf("查询计数器行数失败: %v", qErr)
				}
				return n
			}
			// setUpdatedAt 把指定作用域计数行的最后活动时间改写为测试构造的时间戳。
			setUpdatedAt := func(scopeType ResaleAIBudgetScopeType, scopeID string, ts int64) {
				if // uErr 是改写计数器活动时间的数据库错误。
				_, uErr := target.store.DB.ExecContext(ctx, `UPDATE resale_ai_budget_counters SET updated_at_unix=? WHERE user_id=? AND scope_type=? AND scope_id=?`, ts, userID, string(scopeType), scopeID); uErr != nil {
					t.Fatalf("改写计数器活动时间失败: %v", uErr)
				}
			}
			// reserveRequest 是不受限预留一个请求作用域的便捷闭包，返回预留结果供按需结算。
			reserveRequest := func(scopeID string) *ResaleAIBudgetReservation {
				// res、err 保存本次请求作用域预留结果与错误。
				res, err := target.store.ResaleAIBudget.Reserve(ctx, userID, sessionScope,
					ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: scopeID}, freeLimits)
				if err != nil {
					t.Fatalf("预留请求作用域 %s 失败: %v", scopeID, err)
				}
				return res
			}
			// oldIdleRes 是旧空闲作用域预留，结算后活动时间改写为 before 之前，应被清理。
			oldIdleRes := reserveRequest("req-old-idle")
			if // s1Err 是结算旧空闲预留的数据库错误。
			s1Err := target.store.ResaleAIBudget.Settle(ctx, userID, *oldIdleRes, 10); s1Err != nil {
				t.Fatal(s1Err)
			}
			setUpdatedAt(ResaleAIBudgetScopeRequest, "req-old-idle", before-1)
			// oldReservedRes 是旧在途预留作用域，不结算，活动时间虽早于 before 但 reserved_ms>0 必须保留。
			_ = reserveRequest("req-old-reserved")
			setUpdatedAt(ResaleAIBudgetScopeRequest, "req-old-reserved", before-1)
			// boundaryRes 是边界空闲作用域，结算后活动时间恰好等于 before，严格小于判定下必须保留。
			boundaryRes := reserveRequest("req-boundary-idle")
			if // s2Err 是结算边界空闲预留的数据库错误。
			s2Err := target.store.ResaleAIBudget.Settle(ctx, userID, *boundaryRes, 10); s2Err != nil {
				t.Fatal(s2Err)
			}
			setUpdatedAt(ResaleAIBudgetScopeRequest, "req-boundary-idle", before)
			// newIdleRes 是新空闲作用域，结算后活动时间晚于 before，必须保留。
			newIdleRes := reserveRequest("req-new-idle")
			if // s3Err 是结算新空闲预留的数据库错误。
			s3Err := target.store.ResaleAIBudget.Settle(ctx, userID, *newIdleRes, 10); s3Err != nil {
				t.Fatal(s3Err)
			}
			setUpdatedAt(ResaleAIBudgetScopeRequest, "req-new-idle", before+1)
			// 会话行活动时间设为 before 之后，且仍带 req-old-reserved 的在途预留，双重保护下必须保留。
			setUpdatedAt(ResaleAIBudgetScopeSession, "session-prune", before+1)
			// removed 是首次清理实际删除的行数，只有旧空闲行同时满足严格早于 before 与无在途预留。
			removed, pruneErr := target.store.ResaleAIBudget.PruneIdleCounters(ctx, before)
			if pruneErr != nil {
				t.Fatal(pruneErr)
			}
			if removed != 1 {
				t.Fatalf("首次清理应只删除 1 行旧空闲计数器，实际 %d", removed)
			}
			if scopeRowCount(ResaleAIBudgetScopeRequest, "req-old-idle") != 0 {
				t.Fatalf("旧空闲行应被删除")
			}
			if scopeRowCount(ResaleAIBudgetScopeRequest, "req-old-reserved") != 1 {
				t.Fatalf("旧在途预留行必须保留")
			}
			if scopeRowCount(ResaleAIBudgetScopeRequest, "req-boundary-idle") != 1 {
				t.Fatalf("活动时间等于 before 的边界行必须保留（严格小于）")
			}
			if scopeRowCount(ResaleAIBudgetScopeRequest, "req-new-idle") != 1 {
				t.Fatalf("活动时间晚于 before 的新行必须保留")
			}
			if scopeRowCount(ResaleAIBudgetScopeSession, "session-prune") != 1 {
				t.Fatalf("带在途预留的会话行必须保留")
			}
			// oldReservedMS 是旧在途预留作用域仍保留的预留耗时，清理不得将其归零。
			var oldReservedMS int64
			if // rErr 是查询旧在途预留耗时的数据库错误。
			rErr := target.store.DB.QueryRowContext(ctx, `SELECT reserved_ms FROM resale_ai_budget_counters WHERE user_id=? AND scope_type=? AND scope_id=?`, userID, string(ResaleAIBudgetScopeRequest), "req-old-reserved").Scan(&oldReservedMS); rErr != nil {
				t.Fatal(rErr)
			}
			if oldReservedMS != ResaleAIBudgetMaxGrantMS {
				t.Fatalf("旧在途预留耗时必须保持 %d，got %d", ResaleAIBudgetMaxGrantMS, oldReservedMS)
			}
			// removedAgain 是重复同 cutoff 清理的删除行数，幂等要求为 0。
			removedAgain, againErr := target.store.ResaleAIBudget.PruneIdleCounters(ctx, before)
			if againErr != nil {
				t.Fatal(againErr)
			}
			if removedAgain != 0 {
				t.Fatalf("重复同 cutoff 清理应幂等删除 0 行，实际 %d", removedAgain)
			}
			// removedLater 是把 cutoff 推进到 before+2 后的删除行数，边界行与新空闲行此时变为旧空闲行被删除，会话与旧在途预留行仍受保护。
			removedLater, laterErr := target.store.ResaleAIBudget.PruneIdleCounters(ctx, before+2)
			if laterErr != nil {
				t.Fatal(laterErr)
			}
			if removedLater != 2 {
				t.Fatalf("cutoff=before+2 应删除边界行与新空闲行共 2 行，实际 %d", removedLater)
			}
			if scopeRowCount(ResaleAIBudgetScopeRequest, "req-old-reserved") != 1 || scopeRowCount(ResaleAIBudgetScopeSession, "session-prune") != 1 {
				t.Fatalf("推进 cutoff 后带在途预留的行仍必须保留")
			}
			// totalRows 是最终剩余计数器行数，只应保留会话行与旧在途预留行。
			var totalRows int
			if // totalErr 是统计剩余计数器总行数的数据库错误。
			totalErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_ai_budget_counters WHERE user_id=?`, userID).Scan(&totalRows); totalErr != nil {
				t.Fatal(totalErr)
			}
			if totalRows != 2 {
				t.Fatalf("最终应只剩 2 行带在途预留的计数器，实际 %d", totalRows)
			}
		})
	}
}
