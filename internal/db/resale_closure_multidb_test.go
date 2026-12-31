package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// TestMultiDB_ResaleCandidateRiskFlagsJSON 验证 00077 的 risk_flags_json 列在三方言上的默认值与往返一致性。
// 仓储 Create 总是显式绑定该列（空串表示历史「尚未计算」），因此数据库层 DEFAULT '[]' 只能经省略该列的原生
// INSERT 触达；MySQL 因 Error 1101 禁止 TEXT 系列带 DEFAULT，该方言列为 LONGTEXT NOT NULL 且无默认值，
// 必须按方言分支断言而不是期待 MySQL 也有 '[]' 默认。本地只跑 SQLite，MySQL/PG 分支由远端 CI 实测。
func TestMultiDB_ResaleCandidateRiskFlagsJSON(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本，避免循环变量复用。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本测试读写使用的上下文。
			ctx := context.Background()
			// userID 是候选归属用户主键，满足 resale_candidates 的外键约束。
			userID := seedTargetUser(t, target.store, target.name+"_risk_flags_owner")
			// repo 是选品池候选仓储。
			repo := target.store.ResaleCandidates

			// 仓储显式传空串：读回必须仍是空串（历史「尚未计算」语义），而不是被数据库默认值改写成 '[]'。
			// emptyID、emptyErr 保存空红旗候选的主键与写入错误。
			emptyID, emptyErr := repo.Create(ctx, ResaleCandidate{
				UserID: userID, RawText: "原文-空红旗", CreatedAtUnix: 1700000000, UpdatedAtUnix: 1700000000,
			})
			if emptyErr != nil || emptyID <= 0 {
				t.Fatalf("创建空红旗候选: id=%d err=%v", emptyID, emptyErr)
			}
			// empty、emptyGetErr 保存按主键读回的空红旗候选与读取错误。
			empty, emptyGetErr := repo.Get(ctx, userID, emptyID)
			if emptyGetErr != nil || empty.RiskFlagsJSON != "" {
				t.Fatalf("空红旗候选读回应为空串: %+v err=%v", empty, emptyGetErr)
			}

			// 非默认 JSON 数组（含中文与转义引号）必须经 Create→Get→List 原样往返，本层不做任何编解码。
			// flags 是带中文规则名与转义摘录的红旗 JSON 文本。
			flags := `[{"rule_id":"refund_bait","name":"诱导退款","excerpt":"支持\"仅退款\""}]`
			// flagID、flagErr 保存非默认红旗候选的主键与写入错误。
			flagID, flagErr := repo.Create(ctx, ResaleCandidate{
				UserID: userID, RawText: "原文-红旗", RiskFlagsJSON: flags, CreatedAtUnix: 1700000001, UpdatedAtUnix: 1700000001,
			})
			if flagErr != nil || flagID <= 0 {
				t.Fatalf("创建非默认红旗候选: id=%d err=%v", flagID, flagErr)
			}
			// got、gotErr 保存按主键读回的非默认红旗候选与读取错误。
			got, gotErr := repo.Get(ctx, userID, flagID)
			if gotErr != nil || got.RiskFlagsJSON != flags {
				t.Fatalf("红旗 JSON 往返不一致: got=%q want=%q err=%v", got.RiskFlagsJSON, flags, gotErr)
			}
			// list、listErr 保存该用户候选列表与读取错误，用于核对列表路径同样原样返回红旗。
			list, listErr := repo.List(ctx, userID)
			if listErr != nil {
				t.Fatalf("列出候选: %v", listErr)
			}
			// listedFlags 记录列表中非默认候选的红旗文本，初值为未找到哨兵。
			listedFlags := "<missing>"
			// item 是当前遍历到的候选行。
			for _, item := range list {
				if item.ID == flagID {
					listedFlags = item.RiskFlagsJSON
				}
			}
			if listedFlags != flags {
				t.Fatalf("列表红旗 JSON 往返不一致: got=%q want=%q", listedFlags, flags)
			}

			// Update 的 SET 子句刻意不含 risk_flags_json：即便入参把红旗清零，整结构覆盖写回也不得抹掉红旗。
			// updated 是只改原文/结论/解析结果、并故意把红旗置空的覆盖写回入参。
			updated := *got
			updated.RawText = "改后原文"
			updated.Decision = "watch"
			updated.ParsedJSON = `{"category":"手机"}`
			updated.RiskFlagsJSON = ""
			updated.UpdatedAtUnix = 1700000002
			if // updateErr 是覆盖写回候选的数据库错误。
			updateErr := repo.Update(ctx, updated); updateErr != nil {
				t.Fatalf("覆盖写回候选: %v", updateErr)
			}
			// after、afterErr 保存覆盖写回后读回的候选与读取错误。
			after, afterErr := repo.Get(ctx, userID, flagID)
			if afterErr != nil || after.RiskFlagsJSON != flags || after.RawText != "改后原文" {
				t.Fatalf("Update 不得改写红旗: flags=%q raw=%q err=%v", after.RiskFlagsJSON, after.RawText, afterErr)
			}

			// 数据库层默认值按方言分支：MySQL 无 DEFAULT（LONGTEXT NOT NULL），SQLite/PG 省略列时默认 '[]'。
			if target.dialect == DialectMySQL {
				// MySQL 不允许 TEXT 系列带 DEFAULT，这里改为核对 information_schema 元数据而非期待默认值。
				// dataType、nullable 保存该列的数据类型与可空性元数据。
				var dataType, nullable string
				// columnDefault 保存该列默认值；无默认值时为 NULL（Valid=false）。
				var columnDefault sql.NullString
				if // metaErr 是读取 MySQL 列元数据的错误。
				metaErr := target.store.DB.QueryRowContext(ctx,
					`SELECT DATA_TYPE, IS_NULLABLE, COLUMN_DEFAULT FROM information_schema.COLUMNS
					 WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='resale_candidates' AND COLUMN_NAME='risk_flags_json'`).
					Scan(&dataType, &nullable, &columnDefault); metaErr != nil {
					t.Fatalf("读取 MySQL risk_flags_json 元数据: %v", metaErr)
				}
				if dataType != "longtext" || nullable != "NO" || columnDefault.Valid {
					t.Fatalf("MySQL risk_flags_json 应为 LONGTEXT NOT NULL 且无默认值: type=%s nullable=%s default=%+v", dataType, nullable, columnDefault)
				}
			} else {
				// SQLite/PG：省略 risk_flags_json 的原生 INSERT 必须落到数据库默认值 '[]'。
				// rawID、rawErr 保存省略红旗列的原生插入主键与错误；insertReturningID 在 PG 走 RETURNING id。
				rawID, rawErr := insertReturningID(ctx, target.store.DB, target.dialect,
					`INSERT INTO resale_candidates (user_id, raw_text, parsed_json, decision, created_at_unix, updated_at_unix)
					 VALUES (?,?,?,?,?,?)`,
					userID, "原文-默认红旗", "", "", 1700000003, 1700000003)
				if rawErr != nil || rawID <= 0 {
					t.Fatalf("省略红旗列原生插入: id=%d err=%v", rawID, rawErr)
				}
				// raw、rawGetErr 保存读回的默认红旗候选与读取错误。
				raw, rawGetErr := repo.Get(ctx, userID, rawID)
				if rawGetErr != nil || raw.RiskFlagsJSON != "[]" {
					t.Fatalf("省略红旗列应默认 '[]': got=%q err=%v", raw.RiskFlagsJSON, rawGetErr)
				}
			}
		})
	}
}

// TestMultiDB_ResaleReconcileCasesIdempotent 验证 00078 的 resale_reconcile_cases 在三方言上的幂等创建、
// 按主键/唯一键查询、状态结案释放唯一键、空键多行放行、跨用户隔离，以及并发同键创建恰好新建一条。
// Create 走 insertReturningID（PG RETURNING id，SQLite/MySQL LastInsertId），唯一冲突后回查既有 pending 行，
// 三方言共用同一条不解析驱动错误串的路径。本地只跑 SQLite，MySQL Duplicate entry / PG duplicate key 分支由远端 CI 实测。
func TestMultiDB_ResaleReconcileCasesIdempotent(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本，避免循环变量复用。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本测试读写使用的上下文。
			ctx := context.Background()
			// userID、otherID 是待办归属用户与用于跨用户隔离的另一用户主键。
			userID, otherID := seedTargetUser(t, target.store, target.name+"_reconcile_owner"), seedTargetUser(t, target.store, target.name+"_reconcile_other")
			// repo 是对账待办仓储。
			repo := target.store.ResaleReconcileCases
			// now 是本测试固定使用的创建/更新时间基准（Unix 秒）。
			now := int64(1700000000)

			// 显式字段 + 非空唯一键首次创建必须新建并逐字段往返。
			// input 是携带完整业务字段与未结案唯一键的待办入参。
			input := ResaleReconcileCase{
				UserID: userID, CaseType: "auto_sale", OrderID: "order-1", CookieID: "cookie-1", ItemID: "item-1",
				PurchaseID: 11, SaleID: 22, OrderStatus: "pending_ship", AmountCents: 3456,
				Reason: "自动成交后金额不一致", Status: "pending", ActiveKey: "auto_sale:order-1",
				CreatedAtUnix: now, UpdatedAtUnix: now,
			}
			// created、isNew、createErr 保存首次创建的待办、是否新建与错误。
			created, isNew, createErr := repo.Create(ctx, input)
			if createErr != nil || !isNew || created.ID <= 0 {
				t.Fatalf("首次创建待办: id=%d isNew=%v err=%v", created.ID, isNew, createErr)
			}
			if created.UserID != userID || created.CaseType != "auto_sale" || created.OrderID != "order-1" ||
				created.CookieID != "cookie-1" || created.ItemID != "item-1" || created.PurchaseID != 11 || created.SaleID != 22 ||
				created.OrderStatus != "pending_ship" || created.AmountCents != 3456 || created.Reason != input.Reason ||
				created.Status != "pending" || created.ActiveKey != input.ActiveKey || created.CreatedAtUnix != now || created.UpdatedAtUnix != now {
				t.Fatalf("待办字段往返不一致: %+v", created)
			}
			// byID、byIDErr 保存按主键读回的待办与错误。
			byID, byIDErr := repo.Get(ctx, userID, created.ID)
			if byIDErr != nil || byID.ID != created.ID || byID.ActiveKey != input.ActiveKey {
				t.Fatalf("按主键查询待办: %+v err=%v", byID, byIDErr)
			}
			// byKey、byKeyErr 保存按未结案唯一键读回的 pending 待办与错误。
			byKey, byKeyErr := repo.GetPendingByActiveKey(ctx, userID, input.ActiveKey)
			if byKeyErr != nil || byKey.ID != created.ID {
				t.Fatalf("按唯一键查询待办: %+v err=%v", byKey, byKeyErr)
			}

			// 同键重复触发必须幂等返回既有记录（created=false），且不改写既有原因与金额。
			// dupInput 是同键但换了原因与金额的重复触发入参。
			dupInput := input
			dupInput.Reason = "重复触发"
			dupInput.AmountCents = 999
			// dup、dupNew、dupErr 保存重复触发的返回待办、是否新建与错误。
			dup, dupNew, dupErr := repo.Create(ctx, dupInput)
			if dupErr != nil || dupNew || dup.ID != created.ID || dup.Reason != input.Reason || dup.AmountCents != 3456 {
				t.Fatalf("同键重复触发应幂等返回既有行: id=%d isNew=%v reason=%q amount=%d err=%v", dup.ID, dupNew, dup.Reason, dup.AmountCents, dupErr)
			}
			// keyCount、keyCountErr 保存该唯一键的落库行数与统计错误，必须恰为 1。
			var keyCount int64
			if // countErr 是统计唯一键行数的错误。
			countErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_reconcile_cases WHERE user_id=? AND active_key=?`, userID, input.ActiveKey).Scan(&keyCount); countErr != nil {
				t.Fatalf("统计唯一键行数: %v", countErr)
			}
			if keyCount != 1 {
				t.Fatalf("同键应恰有 1 行, got %d", keyCount)
			}

			// 空唯一键必须写成 NULL 并每次新建，让三方言唯一索引放行多个无键待办。
			// empty1、empty1New、empty1Err 保存第一条无键待办的创建结果。
			empty1, empty1New, empty1Err := repo.Create(ctx, ResaleReconcileCase{UserID: userID, CaseType: "refund", OrderID: "order-2", Reason: "无键一", CreatedAtUnix: now, UpdatedAtUnix: now})
			// empty2、empty2New、empty2Err 保存第二条无键待办的创建结果。
			empty2, empty2New, empty2Err := repo.Create(ctx, ResaleReconcileCase{UserID: userID, CaseType: "refund", OrderID: "order-3", Reason: "无键二", CreatedAtUnix: now, UpdatedAtUnix: now})
			if empty1Err != nil || empty2Err != nil || !empty1New || !empty2New || empty1.ID == empty2.ID {
				t.Fatalf("空键应每次新建且主键不同: id1=%d id2=%d new1=%v new2=%v err1=%v err2=%v", empty1.ID, empty2.ID, empty1New, empty2New, empty1Err, empty2Err)
			}
			if empty1.ActiveKey != "" {
				t.Fatalf("空键读回应为空串（COALESCE）: %q", empty1.ActiveKey)
			}
			// nullCount、nullCountErr 保存 active_key IS NULL 的行数与统计错误，两条无键待办都应为 NULL。
			var nullCount int64
			if // nullErr 是统计 NULL 唯一键行数的错误。
			nullErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_reconcile_cases WHERE user_id=? AND active_key IS NULL`, userID).Scan(&nullCount); nullErr != nil {
				t.Fatalf("统计 NULL 唯一键行数: %v", nullErr)
			}
			if nullCount != 2 {
				t.Fatalf("空键应落库为 NULL 且恰有 2 行, got %d", nullCount)
			}

			// 零时间戳与空状态必须被补默认：状态 pending、时间取当前时间（>0）。
			// defaulted、defaultNew、defaultErr 保存省略时间与状态的待办创建结果。
			defaulted, defaultNew, defaultErr := repo.Create(ctx, ResaleReconcileCase{UserID: userID, CaseType: "return", OrderID: "order-4", ActiveKey: "return:order-4"})
			if defaultErr != nil || !defaultNew || defaulted.Status != "pending" || defaulted.CreatedAtUnix <= 0 || defaulted.UpdatedAtUnix <= 0 {
				t.Fatalf("默认值补齐失败: %+v isNew=%v err=%v", defaulted, defaultNew, defaultErr)
			}

			// 列表按用户隔离：空串状态等价 pending，all 不过滤，另一用户看不到任何待办。
			// pendingList、pendingErr 保存默认（pending）列表与错误。
			pendingList, pendingErr := repo.List(ctx, userID, "", 0)
			if pendingErr != nil || len(pendingList) != 4 {
				t.Fatalf("pending 列表应为 4 条: len=%d err=%v", len(pendingList), pendingErr)
			}
			// allList、allErr 保存 all 列表与错误。
			allList, allErr := repo.List(ctx, userID, "all", 0)
			if allErr != nil || len(allList) != 4 {
				t.Fatalf("all 列表应为 4 条: len=%d err=%v", len(allList), allErr)
			}
			// otherList、otherErr 保存另一用户列表与错误，必须非 nil 且为空。
			otherList, otherErr := repo.List(ctx, otherID, "all", 0)
			if otherErr != nil || otherList == nil || len(otherList) != 0 {
				t.Fatalf("另一用户列表应为空: len=%d err=%v", len(otherList), otherErr)
			}

			// 结案必须把 active_key 置 NULL 并释放唯一键，使同键可以再次新建。
			// resolved、resolveErr 保存结案后的待办与错误。
			resolved, resolveErr := repo.UpdateStatus(ctx, userID, created.ID, "resolved", now+10)
			if resolveErr != nil || resolved.Status != "resolved" || resolved.ActiveKey != "" || resolved.UpdatedAtUnix != now+10 {
				t.Fatalf("结案失败: %+v err=%v", resolved, resolveErr)
			}
			// resolvedNull、resolvedNullErr 保存结案行 active_key IS NULL 的核对计数与错误。
			var resolvedNull int64
			if // resolvedNullErr 是核对结案行唯一键已置 NULL 的错误。
			resolvedNullErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_reconcile_cases WHERE id=? AND active_key IS NULL`, created.ID).Scan(&resolvedNull); resolvedNullErr != nil {
				t.Fatalf("核对结案行唯一键: %v", resolvedNullErr)
			}
			if resolvedNull != 1 {
				t.Fatalf("结案后 active_key 应为 NULL, got %d", resolvedNull)
			}
			// recreated、recreatedNew、recreateErr 保存同键再次新建的待办、是否新建与错误。
			recreated, recreatedNew, recreateErr := repo.Create(ctx, input)
			if recreateErr != nil || !recreatedNew || recreated.ID == created.ID {
				t.Fatalf("结案后同键应可再次新建: id=%d isNew=%v err=%v", recreated.ID, recreatedNew, recreateErr)
			}
			// resolvedList、resolvedListErr 保存 resolved 状态列表与错误，应只含旧结案行。
			resolvedList, resolvedListErr := repo.List(ctx, userID, "resolved", 0)
			if resolvedListErr != nil || len(resolvedList) != 1 || resolvedList[0].ID != created.ID {
				t.Fatalf("resolved 列表应只含旧结案行: len=%d err=%v", len(resolvedList), resolvedListErr)
			}

			// 跨用户访问统一返回 ErrNotFound，不泄漏他人待办是否存在。
			if _, crossGetErr := repo.Get(ctx, otherID, created.ID); !errors.Is(crossGetErr, ErrNotFound) {
				t.Fatalf("跨用户 Get 应 ErrNotFound: %v", crossGetErr)
			}
			// crossUpdateErr 是跨用户更新待办状态的错误，契约要求 ErrNotFound 不泄漏他人待办。
			if _, crossUpdateErr := repo.UpdateStatus(ctx, otherID, created.ID, "dismissed", now); !errors.Is(crossUpdateErr, ErrNotFound) {
				t.Fatalf("跨用户 UpdateStatus 应 ErrNotFound: %v", crossUpdateErr)
			}
			// crossKeyErr 是跨用户按活动键查询待办的错误，契约要求 ErrNotFound。
			if _, crossKeyErr := repo.GetPendingByActiveKey(ctx, otherID, input.ActiveKey); !errors.Is(crossKeyErr, ErrNotFound) {
				t.Fatalf("跨用户 GetPendingByActiveKey 应 ErrNotFound: %v", crossKeyErr)
			}

			// 并发同键创建：8 个 goroutine 同时 Create 同一新键，恰好 1 个新建，其余幂等返回同一行且无错误。
			// concurrentCtx 是带超时的并发上下文，防止个别方言锁等待导致 goroutine 泄漏。
			concurrentCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			// concurrentKey 是本轮并发竞争的全新未结案唯一键。
			concurrentKey := "concurrent:order-9"
			// barrier 让全部 goroutine 尽量同时进入 Create，制造前置查询与唯一索引的竞态。
			barrier := make(chan struct{})
			// caseRows 按下标隔离保存各 goroutine 返回的待办指针，避免共享变量数据竞争。
			var caseRows [8]*ResaleReconcileCase
			// createdFlags 按下标隔离保存各 goroutine 的是否新建标记。
			var createdFlags [8]bool
			// createErrs 按下标隔离保存各 goroutine 的创建错误。
			var createErrs [8]error
			// wg 等待全部并发创建 goroutine 结束。
			var wg sync.WaitGroup
			// slot 是当前并发创建 goroutine 的结果槽下标。
			for slot := 0; slot < 8; slot++ {
				wg.Add(1)
				go func(idx int) { // 该 goroutine 模拟一次并发的同键对账待办触发。
					defer wg.Done()
					<-barrier
					caseRows[idx], createdFlags[idx], createErrs[idx] = repo.Create(concurrentCtx, ResaleReconcileCase{
						UserID: userID, CaseType: "auto_sale", OrderID: "order-9",
						Reason: fmt.Sprintf("并发触发-%d", idx), ActiveKey: concurrentKey, CreatedAtUnix: now, UpdatedAtUnix: now,
					})
				}(slot)
			}
			close(barrier)
			wg.Wait()
			// newCount 统计 created=true 的个数，首次同键竞争下必须恰为 1。
			newCount := 0
			// concurrentID 记录唯一新建行的主键，用于核对所有 goroutine 返回同一行。
			var concurrentID int64
			// i、res 遍历各结果槽，核对错误、新建数与主键一致性。
			for i, res := range caseRows {
				if createErrs[i] != nil {
					t.Fatalf("并发创建槽 %d 报错: %v", i, createErrs[i])
				}
				if res == nil {
					t.Fatalf("并发创建槽 %d 返回空待办", i)
				}
				if createdFlags[i] {
					newCount++
					concurrentID = res.ID
				}
			}
			if newCount != 1 {
				t.Fatalf("并发同键创建应恰有 1 个新建, got %d", newCount)
			}
			// row 是当前核对主键一致性的并发返回待办。
			for _, row := range caseRows {
				if row.ID != concurrentID {
					t.Fatalf("并发创建应返回同一行: got %d want %d", row.ID, concurrentID)
				}
			}
			// concurrentCount、concurrentCountErr 保存并发键的落库行数与统计错误，必须恰为 1。
			var concurrentCount int64
			if // concurrentCountErr 是统计并发键行数的错误。
			concurrentCountErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_reconcile_cases WHERE user_id=? AND active_key=?`, userID, concurrentKey).Scan(&concurrentCount); concurrentCountErr != nil {
				t.Fatalf("统计并发键行数: %v", concurrentCountErr)
			}
			if concurrentCount != 1 {
				t.Fatalf("并发同键应恰有 1 行, got %d", concurrentCount)
			}
		})
	}
}

// TestMultiDB_ResaleRepriceEventSource 验证 00079 的 resale_reprice_events.source 列在三方言上的默认值与托管来源往返。
// Append 把空串来源归一为 manual；省略 source 列的原生 INSERT 在三方言都落到 DEFAULT 'manual'。
// 原生插入经 insertReturningID（PG RETURNING id，SQLite/MySQL LastInsertId）。本地只跑 SQLite，MySQL/PG 由远端 CI 实测。
func TestMultiDB_ResaleRepriceEventSource(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本，避免循环变量复用。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本测试读写使用的上下文。
			ctx := context.Background()
			// userID 是改价事件归属用户主键。
			userID := seedTargetUser(t, target.store, target.name+"_reprice_source_owner")
			// repo 是改价审计事件仓储。
			repo := target.store.ResaleReprice
			// now 是事件时间基准（Unix 秒）。
			now := int64(1700000100)

			// 空串来源必须被归一为 manual，并在返回副本与列表读取中一致。
			// manualEvent 是来源留空的手动改价事件入参。
			manualEvent := ResaleRepriceEvent{
				UserID: userID, PurchaseID: 7, DraftID: 9, CookieID: "cookie-src", ItemID: "item-src",
				BeforePriceCents: 10000, AfterPriceCents: 9500, FloorPriceCents: 8000,
				Status: "applied", Source: "", PlatformContacted: true, Reason: "手动降价", CreatedAtUnix: now,
			}
			// manualStored、manualErr 保存归一后的事件副本与写入错误。
			manualStored, manualErr := repo.Append(ctx, manualEvent)
			if manualErr != nil || manualStored.ID <= 0 || manualStored.Source != "manual" {
				t.Fatalf("空来源应归一为 manual: id=%d source=%q err=%v", manualStored.ID, manualStored.Source, manualErr)
			}
			// manualList、manualListErr 保存该用户事件列表与读取错误。
			manualList, manualListErr := repo.ListByUser(ctx, userID, 10)
			if manualListErr != nil || len(manualList) != 1 || manualList[0].ID != manualStored.ID || manualList[0].Source != "manual" {
				t.Fatalf("列表读取手动来源不一致: len=%d err=%v", len(manualList), manualListErr)
			}

			// 托管来源 managed 必须原样写入并读回。
			// managedEvent 是托管改价事件入参。
			managedEvent := manualEvent
			managedEvent.Source = "managed"
			managedEvent.AfterPriceCents = 9000
			managedEvent.CreatedAtUnix = now + 1
			// managedStored、managedErr 保存托管事件副本与写入错误。
			managedStored, managedErr := repo.Append(ctx, managedEvent)
			if managedErr != nil || managedStored.Source != "managed" {
				t.Fatalf("托管来源往返不一致: source=%q err=%v", managedStored.Source, managedErr)
			}

			// 省略 source 列的原生 INSERT 必须落到三方言共同的 DEFAULT 'manual'。
			// rawID、rawErr 保存省略来源列的原生插入主键与错误。
			rawID, rawErr := insertReturningID(ctx, target.store.DB, target.dialect,
				`INSERT INTO resale_reprice_events
				 (user_id, purchase_id, draft_id, cookie_id, item_id, before_price_cents, after_price_cents,
				  floor_price_cents, status, platform_contacted, created_at_unix)
				 VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
				userID, 7, 9, "cookie-src", "item-src", 10000, 9300, 8000, "applied", true, now+2)
			if rawErr != nil || rawID <= 0 {
				t.Fatalf("省略来源列原生插入: id=%d err=%v", rawID, rawErr)
			}
			// rawList、rawListErr 保存插入后的事件列表与读取错误，最新一条即原生插入行。
			rawList, rawListErr := repo.ListByUser(ctx, userID, 10)
			if rawListErr != nil || len(rawList) != 3 || rawList[0].ID != rawID || rawList[0].Source != "manual" || rawList[0].Reason != "" {
				t.Fatalf("省略来源列应默认 manual: len=%d first=%+v err=%v", len(rawList), rawList[0], rawListErr)
			}
		})
	}
}

// TestMultiDB_ResaleManagedPolicyUpsertAndEnable 验证 00079 的 resale_managed_policies 在三方言上的 Upsert（新建+更新）、
// 创建时间保留、开关单独更新、缺失返回 ErrNotFound、联表视图与 enabledOnly 过滤。
// UpsertPolicy 走 UPDATE-first→insertReturningID→冲突回退 UPDATE，三方言共用；enabled 绑定 Go bool 兼容 PG 原生 BOOLEAN。
// 本地只跑 SQLite，MySQL clientFoundRows 与 PG RETURNING/布尔分支由远端 CI 实测。
func TestMultiDB_ResaleManagedPolicyUpsertAndEnable(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本，避免循环变量复用。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本测试读写使用的上下文。
			ctx := context.Background()
			// userID、otherID 是策略归属用户与用于跨用户隔离的另一用户主键。
			userID, otherID := seedTargetUser(t, target.store, target.name+"_policy_owner"), seedTargetUser(t, target.store, target.name+"_policy_other")
			// repo 是托管降价策略与熔断仓储。
			repo := target.store.ResaleManagedReprice
			// createdAt 是策略首次创建时间基准（Unix 秒）。
			createdAt := int64(1700000000)

			// 首次 Upsert 必须新建并逐字段往返（采购单 101 无需真实存在，策略表无外键）。
			// policy 是携带完整可变字段与创建时间的策略入参。
			policy := ResaleManagedPolicy{
				UserID: userID, PurchaseID: 101, CookieID: "cookie-p", ItemID: "item-p",
				MinPriceCents: 5000, MaxSingleDropBps: 200, MinIntervalDays: 5, Enabled: true,
				CreatedAtUnix: createdAt, UpdatedAtUnix: createdAt,
			}
			// stored、storedErr 保存首次 Upsert 落库后的策略与错误。
			stored, storedErr := repo.UpsertPolicy(ctx, policy)
			if storedErr != nil || stored.ID <= 0 || stored.PurchaseID != 101 || stored.CookieID != "cookie-p" ||
				stored.MinPriceCents != 5000 || stored.MaxSingleDropBps != 200 || stored.MinIntervalDays != 5 ||
				!stored.Enabled || stored.CreatedAtUnix != createdAt || stored.UpdatedAtUnix != createdAt {
				t.Fatalf("首次 Upsert 策略往返不一致: %+v err=%v", stored, storedErr)
			}

			// 再次 Upsert 必须更新同一行：主键稳定、创建时间保留（即便入参给了新值）、更新时间与可变字段刷新。
			// update 是换了可变字段并故意给了新创建时间的更新入参。
			update := policy
			update.CookieID = "cookie-p2"
			update.MinPriceCents = 6000
			update.MaxSingleDropBps = 300
			update.MinIntervalDays = 7
			update.Enabled = false
			update.CreatedAtUnix = createdAt + 999
			update.UpdatedAtUnix = createdAt + 100
			// stored2、stored2Err 保存更新后的策略与错误。
			stored2, stored2Err := repo.UpsertPolicy(ctx, update)
			if stored2Err != nil || stored2.ID != stored.ID || stored2.CreatedAtUnix != createdAt || stored2.UpdatedAtUnix != createdAt+100 ||
				stored2.CookieID != "cookie-p2" || stored2.MinPriceCents != 6000 || stored2.MaxSingleDropBps != 300 || stored2.MinIntervalDays != 7 || stored2.Enabled {
				t.Fatalf("更新 Upsert 应保留主键与创建时间: %+v err=%v", stored2, stored2Err)
			}
			// policyCount、policyCountErr 保存该用户该采购单的策略行数与统计错误，必须恰为 1。
			var policyCount int64
			if // policyCountErr 是统计策略行数的错误。
			policyCountErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_managed_policies WHERE user_id=? AND purchase_id=?`, userID, 101).Scan(&policyCount); policyCountErr != nil {
				t.Fatalf("统计策略行数: %v", policyCountErr)
			}
			if policyCount != 1 {
				t.Fatalf("同用户同采购单应恰有 1 条策略, got %d", policyCount)
			}

			// 联表视图：采购单缺失时 LEFT JOIN 不丢策略行，采购事实归零值。
			// view、viewErr 保存策略联表视图与读取错误。
			view, viewErr := repo.GetPolicyWithPurchase(ctx, userID, 101)
			if viewErr != nil || view.Policy.ID != stored.ID || view.Policy.Enabled || view.PurchaseStatus != "" || view.FloorPriceCents != 0 || view.ReferencePriceCents != 0 {
				t.Fatalf("联表视图应在采购单缺失时归零: %+v err=%v", view, viewErr)
			}

			// 单独开关更新必须刷新 enabled 与更新时间，并可读回。
			if // enableErr 是单独打开策略开关的错误。
			enableErr := repo.SetPolicyEnabled(ctx, userID, 101, true, createdAt+200); enableErr != nil {
				t.Fatalf("SetPolicyEnabled: %v", enableErr)
			}
			// view2、view2Err 保存开关更新后的视图与读取错误。
			view2, view2Err := repo.GetPolicyWithPurchase(ctx, userID, 101)
			if view2Err != nil || !view2.Policy.Enabled || view2.Policy.UpdatedAtUnix != createdAt+200 {
				t.Fatalf("开关更新读回不一致: %+v err=%v", view2, view2Err)
			}

			// 缺失策略的开关更新与视图读取都必须返回 ErrNotFound。
			if // missingEnableErr 是对不存在策略更新开关的错误，应为 ErrNotFound。
			missingEnableErr := repo.SetPolicyEnabled(ctx, userID, 999, true, createdAt); !errors.Is(missingEnableErr, ErrNotFound) {
				t.Fatalf("缺失策略 SetPolicyEnabled 应 ErrNotFound: %v", missingEnableErr)
			}
			// missingViewErr 是读取不存在策略视图的错误，应为 ErrNotFound。
			if _, missingViewErr := repo.GetPolicyWithPurchase(ctx, userID, 999); !errors.Is(missingViewErr, ErrNotFound) {
				t.Fatalf("缺失策略 GetPolicyWithPurchase 应 ErrNotFound: %v", missingViewErr)
			}

			// 第二条策略（采购单 102，关闭）用于验证 enabledOnly 过滤与按主键升序列表。
			// policy2 是另一采购单的关闭态策略入参。
			policy2 := policy
			policy2.PurchaseID = 102
			policy2.Enabled = false
			// stored3、stored3Err 保存第二条策略与错误，主键必须不同于第一条。
			stored3, stored3Err := repo.UpsertPolicy(ctx, policy2)
			if stored3Err != nil || stored3.ID == stored.ID {
				t.Fatalf("第二条策略应新建: id=%d err=%v", stored3.ID, stored3Err)
			}
			// enabledList、enabledListErr 保存只看开启策略的列表与错误，应只含采购单 101。
			enabledList, enabledListErr := repo.ListPoliciesWithPurchase(ctx, userID, true, 0)
			if enabledListErr != nil || len(enabledList) != 1 || enabledList[0].Policy.PurchaseID != 101 {
				t.Fatalf("enabledOnly 列表应只含开启策略: len=%d err=%v", len(enabledList), enabledListErr)
			}
			// allPolicies、allPoliciesErr 保存全部策略列表与错误，按主键升序应含 101、102。
			allPolicies, allPoliciesErr := repo.ListPoliciesWithPurchase(ctx, userID, false, 0)
			if allPoliciesErr != nil || len(allPolicies) != 2 || allPolicies[0].Policy.PurchaseID != 101 || allPolicies[1].Policy.PurchaseID != 102 {
				t.Fatalf("全部策略列表应按主键升序: len=%d err=%v", len(allPolicies), allPoliciesErr)
			}
			// otherPolicies、otherPoliciesErr 保存另一用户策略列表与错误，必须为空。
			otherPolicies, otherPoliciesErr := repo.ListPoliciesWithPurchase(ctx, otherID, false, 0)
			if otherPoliciesErr != nil || len(otherPolicies) != 0 {
				t.Fatalf("另一用户策略列表应为空: len=%d err=%v", len(otherPolicies), otherPoliciesErr)
			}
		})
	}
}

// TestMultiDB_ResaleManagedCircuitTripReset 验证 00079 的 resale_managed_circuits 在三方言上的触发熔断、查询、
// 人工复位（保留原因与触发时间）、重复复位幂等、缺失复位 ErrNotFound 与按账号升序列表。
// TripCircuit 走 UPDATE-first→insertReturningID→冲突回退 UPDATE；circuit_open 绑定 Go bool 兼容 PG 原生 BOOLEAN。
// 本地只跑 SQLite，MySQL/PG 的 upsert 与布尔分支由远端 CI 实测。
func TestMultiDB_ResaleManagedCircuitTripReset(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本，避免循环变量复用。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本测试读写使用的上下文。
			ctx := context.Background()
			// userID、otherID 是熔断归属用户与用于跨用户隔离的另一用户主键。
			userID, otherID := seedTargetUser(t, target.store, target.name+"_circuit_owner"), seedTargetUser(t, target.store, target.name+"_circuit_other")
			// repo 是托管降价策略与熔断仓储。
			repo := target.store.ResaleManagedReprice
			// tripped 是首次触发熔断的时间基准（Unix 秒）。
			tripped := int64(1700000000)

			// 从未熔断的账号查询必须返回零值、found=false 且无错误。
			// absent、found、absentErr 保存缺失熔断行的查询结果。
			absent, found, absentErr := repo.GetCircuit(ctx, userID, "cookie-c")
			if absentErr != nil || found || absent.ID != 0 || absent.CircuitOpen {
				t.Fatalf("缺失熔断行应返回零值且 found=false: %+v found=%v err=%v", absent, found, absentErr)
			}

			// 触发熔断：UpdatedAtUnix 留 0 时必须回退到 TrippedAtUnix，reset 清 0。
			// circuit 是首次触发熔断的入参。
			circuit := ResaleManagedCircuit{UserID: userID, CookieID: "cookie-c", Reason: "改价结果不确定", TriggerPurchaseID: 55, TrippedAtUnix: tripped, UpdatedAtUnix: 0}
			// opened、openedErr 保存触发后的熔断行与错误。
			opened, openedErr := repo.TripCircuit(ctx, circuit)
			if openedErr != nil || opened.ID <= 0 || !opened.CircuitOpen || opened.Reason != "改价结果不确定" ||
				opened.TriggerPurchaseID != 55 || opened.TrippedAtUnix != tripped || opened.ResetAtUnix != 0 || opened.UpdatedAtUnix != tripped {
				t.Fatalf("触发熔断往返不一致: %+v err=%v", opened, openedErr)
			}

			// 再次触发必须更新同一行（主键稳定、恰 1 行），覆盖原因与触发时间并保持 reset=0。
			// circuit2 是换了原因与触发时间的再次触发入参。
			circuit2 := circuit
			circuit2.Reason = "再次触发"
			circuit2.TriggerPurchaseID = 66
			circuit2.TrippedAtUnix = tripped + 50
			circuit2.UpdatedAtUnix = tripped + 50
			// opened2、opened2Err 保存再次触发后的熔断行与错误。
			opened2, opened2Err := repo.TripCircuit(ctx, circuit2)
			if opened2Err != nil || opened2.ID != opened.ID || opened2.Reason != "再次触发" || opened2.TrippedAtUnix != tripped+50 || opened2.ResetAtUnix != 0 || opened2.UpdatedAtUnix != tripped+50 {
				t.Fatalf("再次触发应更新同一行: %+v err=%v", opened2, opened2Err)
			}
			// circuitCount、circuitCountErr 保存该用户该账号的熔断行数与统计错误，必须恰为 1。
			var circuitCount int64
			if // circuitCountErr 是统计熔断行数的错误。
			circuitCountErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_managed_circuits WHERE user_id=? AND cookie_id=?`, userID, "cookie-c").Scan(&circuitCount); circuitCountErr != nil {
				t.Fatalf("统计熔断行数: %v", circuitCountErr)
			}
			if circuitCount != 1 {
				t.Fatalf("同用户同账号应恰有 1 条熔断行, got %d", circuitCount)
			}

			// 人工复位必须关闭熔断、刷新 reset/updated，并保留原因与触发时间供审计。
			// reset、resetErr 保存复位后的熔断行与错误。
			reset, resetErr := repo.ResetCircuit(ctx, userID, "cookie-c", tripped+100)
			if resetErr != nil || reset.CircuitOpen || reset.ResetAtUnix != tripped+100 || reset.UpdatedAtUnix != tripped+100 ||
				reset.Reason != "再次触发" || reset.TrippedAtUnix != tripped+50 || reset.TriggerPurchaseID != 66 {
				t.Fatalf("复位应保留原因与触发时间: %+v err=%v", reset, resetErr)
			}
			// got、gotFound、gotErr 保存复位后按账号查询的熔断行。
			got, gotFound, gotErr := repo.GetCircuit(ctx, userID, "cookie-c")
			if gotErr != nil || !gotFound || got.CircuitOpen || got.ResetAtUnix != tripped+100 {
				t.Fatalf("复位后查询不一致: %+v found=%v err=%v", got, gotFound, gotErr)
			}

			// 重复复位在已有行时幂等返回复位行。
			// reset2、reset2Err 保存再次复位的熔断行与错误。
			reset2, reset2Err := repo.ResetCircuit(ctx, userID, "cookie-c", tripped+200)
			if reset2Err != nil || reset2.CircuitOpen || reset2.ResetAtUnix != tripped+200 || reset2.Reason != "再次触发" {
				t.Fatalf("重复复位应幂等: %+v err=%v", reset2, reset2Err)
			}
			// 从未熔断的账号复位必须返回 ErrNotFound。
			if _, missingResetErr := repo.ResetCircuit(ctx, userID, "cookie-none", tripped); !errors.Is(missingResetErr, ErrNotFound) {
				t.Fatalf("缺失熔断行复位应 ErrNotFound: %v", missingResetErr)
			}

			// 第二个账号熔断后，列表必须按 cookie_id 升序返回两条。
			// tripA 是另一账号的触发熔断入参。
			tripA := ResaleManagedCircuit{UserID: userID, CookieID: "acc-a", Reason: "账号熔断", TrippedAtUnix: tripped, UpdatedAtUnix: tripped}
			// tripAErr 是触发第二账号熔断的数据库错误。
			if _, tripAErr := repo.TripCircuit(ctx, tripA); tripAErr != nil {
				t.Fatalf("触发第二账号熔断: %v", tripAErr)
			}
			// circuits、circuitsErr 保存该用户全部熔断行与读取错误。
			circuits, circuitsErr := repo.ListCircuits(ctx, userID)
			if circuitsErr != nil || len(circuits) != 2 || circuits[0].CookieID != "acc-a" || circuits[1].CookieID != "cookie-c" {
				t.Fatalf("熔断列表应按账号升序: len=%d err=%v", len(circuits), circuitsErr)
			}
			// 跨用户查询不得看到他人熔断行。
			if _, otherFound, otherErr := repo.GetCircuit(ctx, otherID, "cookie-c"); otherErr != nil || otherFound {
				t.Fatalf("跨用户查询熔断应 found=false: found=%v err=%v", otherFound, otherErr)
			}
		})
	}
}
