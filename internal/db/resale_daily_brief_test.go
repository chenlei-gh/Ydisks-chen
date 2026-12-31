package db

import (
	"context"
	"sync"
	"testing"
)

// briefPurchaseSeed 描述造数用采购单的可填字段；未填字段按迁移列默认值落库。
type briefPurchaseSeed struct {
	// UserID 是采购单归属的本地用户主键。
	UserID int64
	// Title 是商品标题。
	Title string
	// Category 是自由归类类目。
	Category string
	// Status 是采购单状态；空串按 listed 落库便于压货与 MVT 复用。
	Status string
	// BuyPriceCents 是买入价，单位分。
	BuyPriceCents int64
	// BuyShippingCents 是买入运费，单位分。
	BuyShippingCents int64
	// SellShippingCents 是卖出运费，单位分；0 触发简报聚合的默认运费兜底。
	SellShippingCents int64
	// ExpectedPriceCents 是预期售价，单位分。
	ExpectedPriceCents int64
	// FloorPriceCents 是冻结底价，单位分。
	FloorPriceCents int64
	// ListedAtUnix 是上架 Unix 秒；0 表示未上架。
	ListedAtUnix int64
}

// seedBriefPurchase 插入一条采购台账并返回自增主键；status 空串默认按在售落库。
func seedBriefPurchase(t *testing.T, s *Store, seed briefPurchaseSeed) int64 {
	t.Helper()
	// ctx 是造数上下文。
	ctx := context.Background()
	// status 为空时按在售落库，便于压货与 MVT 测试直接复用。
	status := seed.Status
	if status == "" {
		status = "listed"
	}
	// id、err 是新采购单主键与插入失败原因。
	id, err := insertReturningID(ctx, s.DB, DialectSQLite,
		`INSERT INTO resale_purchases (user_id,title,category,status,buy_price_cents,buy_shipping_cents,sell_shipping_cents,expected_price_cents,floor_price_cents,listed_at_unix) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		seed.UserID, seed.Title, seed.Category, status, seed.BuyPriceCents, seed.BuyShippingCents, seed.SellShippingCents, seed.ExpectedPriceCents, seed.FloorPriceCents, seed.ListedAtUnix)
	if err != nil {
		t.Fatalf("插入采购单: %v", err)
	}
	return id
}

// seedBriefSale 插入一条销售单并返回主键；returned 以整型 0/1 落库。
func seedBriefSale(t *testing.T, s *Store, userID, purchaseID int64, orderID string, amountCents, soldAtUnix int64, returned bool) int64 {
	t.Helper()
	// ctx 是造数上下文。
	ctx := context.Background()
	// id、err 是新销售单主键与插入失败原因。
	id, err := insertReturningID(ctx, s.DB, DialectSQLite,
		`INSERT INTO resale_sales (user_id,purchase_id,order_id,amount_cents,sold_at_unix,returned) VALUES (?,?,?,?,?,?)`,
		userID, purchaseID, orderID, amountCents, soldAtUnix, boolToInt(returned))
	if err != nil {
		t.Fatalf("插入销售单 %s: %v", orderID, err)
	}
	return id
}

// seedBriefSaleWithoutPurchase 在临时关闭外键的单连接上插入采购关联不存在的销售单，模拟成本未知成交。
func seedBriefSaleWithoutPurchase(t *testing.T, s *Store, userID int64, orderID string, amountCents, soldAtUnix int64) int64 {
	t.Helper()
	// ctx 是造数上下文。
	ctx := context.Background()
	// 单连接保证 PRAGMA 开关与插入落在同一物理连接上。
	s.DB.SetMaxOpenConns(1)
	defer s.DB.SetMaxOpenConns(0)
	// 关闭外键校验失败直接终止测试。
	if _, err := s.DB.ExecContext(ctx, `PRAGMA foreign_keys=OFF`); err != nil {
		t.Fatalf("关闭外键: %v", err)
	}
	// id、err 是缺失采购关联销售单的主键与插入失败原因。
	id, err := insertReturningID(ctx, s.DB, DialectSQLite,
		`INSERT INTO resale_sales (user_id,purchase_id,order_id,amount_cents,sold_at_unix,returned) VALUES (?,?,?,?,?,?)`,
		userID, int64(999999), orderID, amountCents, soldAtUnix, 0)
	// 无论插入成败都恢复外键校验，避免污染后续造数。
	if _, pragmaErr := s.DB.ExecContext(ctx, `PRAGMA foreign_keys=ON`); pragmaErr != nil {
		t.Fatalf("恢复外键: %v", pragmaErr)
	}
	if err != nil {
		t.Fatalf("插入缺失采购销售单 %s: %v", orderID, err)
	}
	return id
}

// seedBriefReturn 插入一条退货对账记录并返回主键；按 occurred_at_unix 落库。
func seedBriefReturn(t *testing.T, s *Store, userID, purchaseID, actualLossCents, occurredAtUnix int64) int64 {
	t.Helper()
	// ctx 是造数上下文。
	ctx := context.Background()
	// id、err 是新退货记录主键与插入失败原因。
	id, err := insertReturningID(ctx, s.DB, DialectSQLite,
		`INSERT INTO resale_returns (user_id,purchase_id,actual_loss_cents,occurred_at_unix) VALUES (?,?,?,?)`,
		userID, purchaseID, actualLossCents, occurredAtUnix)
	if err != nil {
		t.Fatalf("插入退货记录: %v", err)
	}
	return id
}

// seedBriefCookie 插入一个占位账号（不写真实凭证），供归属 JOIN 测试使用。
func seedBriefCookie(t *testing.T, s *Store, cookieID string, userID int64) {
	t.Helper()
	// ctx 是造数上下文。
	ctx := context.Background()
	// 插入账号失败直接终止测试；value 仅为占位串，不含真实凭证。
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO cookies (id,value,user_id) VALUES (?,?,?)`, cookieID, "test-placeholder", userID); err != nil {
		t.Fatalf("插入账号 %s: %v", cookieID, err)
	}
}

// briefRunSeed 描述直接造台账行所需的状态机字段；其余列按定时首跑口径填充。
type briefRunSeed struct {
	// UserID 是台账归属的本地用户主键。
	UserID int64
	// RunKey 是运行幂等键。
	RunKey string
	// RunDate 是东八区触发日期。
	RunDate string
	// Status 是运行状态。
	Status string
	// AttemptCount 是已累计尝试次数。
	AttemptCount int64
	// StartedAtUnix 是本轮开始 Unix 秒。
	StartedAtUnix int64
	// ErrorKind 是失败分类标签。
	ErrorKind string
}

// seedBriefRunRow 直接插入一条指定状态的台账行并返回主键，用于构造认领前置状态。
func seedBriefRunRow(t *testing.T, s *Store, seed briefRunSeed) int64 {
	t.Helper()
	// ctx 是造数上下文。
	ctx := context.Background()
	// id、err 是新台账行主键与插入失败原因；created/updated 取 started 便于断言。
	id, err := insertReturningID(ctx, s.DB, DialectSQLite, briefRunInsertSQL,
		seed.UserID, seed.RunKey, seed.RunDate, "scheduled", seed.Status,
		int64(0), int64(0), int64(0), int64(0),
		"rule", "", "", "{}", "",
		int64(0), false, seed.ErrorKind, seed.AttemptCount,
		seed.StartedAtUnix, int64(0), seed.StartedAtUnix, seed.StartedAtUnix)
	if err != nil {
		t.Fatalf("插入台账行 %s: %v", seed.RunKey, err)
	}
	return id
}

// getBriefRunByID 按主键读回完整台账行，供状态机断言比对。
func getBriefRunByID(t *testing.T, s *Store, runID int64) ResaleDailyBriefRun {
	t.Helper()
	// ctx 是读取上下文。
	ctx := context.Background()
	// run 承接读回的台账行。
	var run ResaleDailyBriefRun
	// err 是读回失败原因；目标行必须存在。
	err := scanResaleDailyBriefRun(s.DB.QueryRowContext(ctx, `SELECT `+resaleDailyBriefColumns+` FROM resale_daily_brief_runs WHERE id=?`, runID), &run)
	if err != nil {
		t.Fatalf("读回台账行 %d: %v", runID, err)
	}
	return run
}

// briefClaimResult 承接一次认领的返回三元组，供并发测试按下标隔离写入。
type briefClaimResult struct {
	// run 是认领返回的台账行。
	run ResaleDailyBriefRun
	// claimed 表示本次是否成功认领。
	claimed bool
	// err 是认领失败原因。
	err error
}

// TestResaleDailyBriefStoreClaimStateMachine 覆盖认领状态机：新建、已成功拒绝、租约边界、次数上限、stale 接管、时钟回拨与跨日隔离。
func TestResaleDailyBriefStoreClaimStateMachine(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid 是归属用户。
	uid := seedResaleUser(t, s, "brief-claim-owner")
	// now 是统一的认领当前时间。
	now := int64(1_700_000_000)

	// 无行新建：首次认领建行并返回 attempt=1、running、scheduled。
	newRun, newClaimed, newErr := s.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, uid, "daily:new", "2026-12-30", now)
	if newErr != nil || !newClaimed {
		t.Fatalf("首次认领应成功: claimed=%v err=%v", newClaimed, newErr)
	}
	if newRun.AttemptCount != 1 || newRun.Status != BriefRunStatusRunning || newRun.TriggerSource != "scheduled" || newRun.TextSource != "rule" || newRun.MetricsJSON != "{}" {
		t.Fatalf("新建行初始字段不符: %+v", newRun)
	}
	if newRun.StartedAtUnix != now || newRun.CreatedAtUnix != now || newRun.UpdatedAtUnix != now || newRun.FinishedAtUnix != 0 || newRun.ID == 0 {
		t.Fatalf("新建行时间/主键字段不符: %+v", newRun)
	}

	// 已成功行即便远超租约也拒绝重跑且内容不变。
	seedBriefRunRow(t, s, briefRunSeed{UserID: uid, RunKey: "daily:succ", RunDate: "2026-12-30", Status: BriefRunStatusSucceeded, AttemptCount: 1, StartedAtUnix: now - 5000})
	// succRun、succClaimed、succErr 是已成功行的认领结果，应拒绝且行内容不变。
	succRun, succClaimed, succErr := s.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, uid, "daily:succ", "2026-12-30", now)
	if succErr != nil || succClaimed || succRun.Status != BriefRunStatusSucceeded || succRun.AttemptCount != 1 {
		t.Fatalf("已成功行应拒绝且不变: claimed=%v err=%v run=%+v", succClaimed, succErr, succRun)
	}

	// 失败行距开始 599 秒（不足租约）拒绝。
	seedBriefRunRow(t, s, briefRunSeed{UserID: uid, RunKey: "daily:599", RunDate: "2026-12-30", Status: BriefRunStatusFailed, AttemptCount: 1, StartedAtUnix: now - 599, ErrorKind: "store_error"})
	// claimed599、err599 是距开始 599 秒失败行的认领结果，租约未过期应拒绝。
	_, claimed599, err599 := s.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, uid, "daily:599", "2026-12-30", now)
	if err599 != nil || claimed599 {
		t.Fatalf("599 秒应拒绝: claimed=%v err=%v", claimed599, err599)
	}

	// 失败行距开始恰 600 秒允许接管，attempt 递增且错误标签清空。
	id600 := seedBriefRunRow(t, s, briefRunSeed{UserID: uid, RunKey: "daily:600", RunDate: "2026-12-30", Status: BriefRunStatusFailed, AttemptCount: 1, StartedAtUnix: now - 600, ErrorKind: "store_error"})
	// run600、claimed600、err600 是恰 600 秒失败行的接管结果，应允许且 attempt 递增。
	run600, claimed600, err600 := s.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, uid, "daily:600", "2026-12-30", now)
	if err600 != nil || !claimed600 {
		t.Fatalf("600 秒应允许: claimed=%v err=%v", claimed600, err600)
	}
	if run600.AttemptCount != 2 || run600.Status != BriefRunStatusRunning || run600.ErrorKind != "" || run600.StartedAtUnix != now || run600.FinishedAtUnix != 0 {
		t.Fatalf("600 秒接管字段不符: %+v", run600)
	}
	// 落库行与返回行一致。
	if persisted := getBriefRunByID(t, s, id600); persisted.AttemptCount != 2 || persisted.Status != BriefRunStatusRunning {
		t.Fatalf("600 秒接管落库不符: %+v", persisted)
	}

	// 尝试次数达上限的失败行即便过期也拒绝。
	seedBriefRunRow(t, s, briefRunSeed{UserID: uid, RunKey: "daily:exhausted", RunDate: "2026-12-30", Status: BriefRunStatusFailed, AttemptCount: 3, StartedAtUnix: now - 10000, ErrorKind: "store_error"})
	// claimedEx、errEx 是尝试次数达上限失败行的认领结果，即便过期也应拒绝。
	_, claimedEx, errEx := s.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, uid, "daily:exhausted", "2026-12-30", now)
	if errEx != nil || claimedEx {
		t.Fatalf("attempt>=3 应拒绝: claimed=%v err=%v", claimedEx, errEx)
	}

	// stale running 但尝试次数达上限同样拒绝。
	seedBriefRunRow(t, s, briefRunSeed{UserID: uid, RunKey: "daily:stale-exhausted", RunDate: "2026-12-30", Status: BriefRunStatusRunning, AttemptCount: 3, StartedAtUnix: now - 10000})
	// claimedSE、errSE 是 stale running 且尝试达上限行的认领结果，应拒绝。
	_, claimedSE, errSE := s.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, uid, "daily:stale-exhausted", "2026-12-30", now)
	if errSE != nil || claimedSE {
		t.Fatalf("stale running attempt>=3 应拒绝: claimed=%v err=%v", claimedSE, errSE)
	}

	// stale running 过期且未达上限：接管并递增 attempt。
	seedBriefRunRow(t, s, briefRunSeed{UserID: uid, RunKey: "daily:stale", RunDate: "2026-12-30", Status: BriefRunStatusRunning, AttemptCount: 1, StartedAtUnix: now - 601})
	// runStale、claimedStale、errStale 是过期 stale running 行的接管结果，应递增 attempt。
	runStale, claimedStale, errStale := s.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, uid, "daily:stale", "2026-12-30", now)
	if errStale != nil || !claimedStale || runStale.AttemptCount != 2 || runStale.Status != BriefRunStatusRunning {
		t.Fatalf("stale running 接管不符: claimed=%v err=%v run=%+v", claimedStale, errStale, runStale)
	}

	// 时钟回拨（started 在未来）视为租约未过期，拒绝。
	seedBriefRunRow(t, s, briefRunSeed{UserID: uid, RunKey: "daily:clockback", RunDate: "2026-12-30", Status: BriefRunStatusRunning, AttemptCount: 1, StartedAtUnix: now + 100})
	// claimedCB、errCB 是时钟回拨行的认领结果，未来 started 视为租约未过期应拒绝。
	_, claimedCB, errCB := s.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, uid, "daily:clockback", "2026-12-30", now)
	if errCB != nil || claimedCB {
		t.Fatalf("时钟回拨应拒绝: claimed=%v err=%v", claimedCB, errCB)
	}

	// 跨日新 run_key 与既有行互不影响，仍可首次认领。
	_, claimedNext, errNext := s.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, uid, "daily:next-day", "2026-12-31", now+86400)
	if errNext != nil || !claimedNext {
		t.Fatalf("跨日新键应可认领: claimed=%v err=%v", claimedNext, errNext)
	}
}

// TestResaleDailyBriefStoreClaimSucceededNoRerun 是变异锚点测试：已成功行永不重跑，并用外部写锁证明防重判断未被绕过。
func TestResaleDailyBriefStoreClaimSucceededNoRerun(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid 是归属用户。
	uid := seedResaleUser(t, s, "brief-succeeded-owner")
	// now 是认领当前时间。
	now := int64(1_700_000_000)
	// 造一条已成功行：尝试次数小于上限且距开始远超租约，迫使任何重跑分支都会走到条件更新。
	runID := seedBriefRunRow(t, s, briefRunSeed{UserID: uid, RunKey: "daily:succeeded", RunDate: "2026-12-30", Status: BriefRunStatusSucceeded, AttemptCount: 1, StartedAtUnix: now - 700})
	// before 是认领前的完整行快照。
	before := getBriefRunByID(t, s, runID)
	// 常规认领：已成功行必须只读返回，claimed=false 且行内容不变。
	got, claimed, err := s.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, uid, "daily:succeeded", "2026-12-30", now)
	if err != nil || claimed {
		t.Fatalf("已成功行认领应只读拒绝: claimed=%v err=%v", claimed, err)
	}
	if got != before {
		t.Fatalf("已成功行内容被改动: before=%+v got=%+v", before, got)
	}
	// 外部写锁场景：专用连接持 BEGIN IMMEDIATE 写锁（WAL 不阻塞读）。正确实现只读+提交可成功；
	// 若防重判断被变异绕过，条件更新会撞写锁并在 busy_timeout 后报错，使下方 err==nil 断言变红。
	conn, connErr := s.DB.Conn(ctx)
	if connErr != nil {
		t.Fatalf("获取专用连接: %v", connErr)
	}
	defer conn.Close()
	// 持有写锁失败直接终止测试。
	if _, lockErr := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); lockErr != nil {
		t.Fatalf("持有写锁: %v", lockErr)
	}
	defer conn.ExecContext(ctx, `ROLLBACK`)
	// lockedGot、lockedClaimed、lockedErr 是写锁期间的认领结果；正确实现不发起任何写操作。
	lockedGot, lockedClaimed, lockedErr := s.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, uid, "daily:succeeded", "2026-12-30", now)
	if lockedErr != nil || lockedClaimed {
		t.Fatalf("写锁下已成功行仍应只读拒绝: claimed=%v err=%v", lockedClaimed, lockedErr)
	}
	if lockedGot != before {
		t.Fatalf("写锁下已成功行内容被改动: %+v", lockedGot)
	}
}

// TestResaleDailyBriefStoreClaimConcurrent 验证两个 goroutine 并发首次认领同一键时至多 1 个 claimed=true 且全部无错误。
func TestResaleDailyBriefStoreClaimConcurrent(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid 是归属用户。
	uid := seedResaleUser(t, s, "brief-concurrent-owner")
	// now 是认领当前时间。
	now := int64(1_700_000_000)
	// barrier 用于让两个 goroutine 尽量同时进入认领，制造首次建行竞争。
	barrier := make(chan struct{})
	// results 按下标隔离写入，避免两个 goroutine 共享同一变量产生数据竞争。
	var results [2]briefClaimResult
	// wg 等待两个认领 goroutine 全部结束。
	var wg sync.WaitGroup
	// idx 是当前 goroutine 的结果槽下标。
	for idx := 0; idx < 2; idx++ {
		wg.Add(1)
		// 每个 goroutine 认领同一 (uid, runKey)，slot 是其结果槽下标，结果写入各自槽位。
		go func(slot int) {
			defer wg.Done()
			<-barrier
			// run、claimed、err 是本 goroutine 的认领结果。
			run, claimed, err := s.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, uid, "daily:race", "2026-12-30", now)
			results[slot] = briefClaimResult{run: run, claimed: claimed, err: err}
		}(idx)
	}
	close(barrier)
	wg.Wait()
	// claimedCount 统计 claimed=true 的个数；首次建行竞争下至多 1 个。
	claimedCount := 0
	// i、res 遍历两个结果槽，检查错误与认领数。
	for i, res := range results {
		if res.err != nil {
			t.Fatalf("并发认领槽 %d 报错: %v", i, res.err)
		}
		if res.claimed {
			claimedCount++
		}
	}
	if claimedCount > 1 {
		t.Fatalf("并发首次认领至多 1 个 claimed=true，实际 %d", claimedCount)
	}
	// rowCount 是该键落库行数，必须恰为 1。
	var rowCount int64
	// 统计竞态行数失败直接终止测试。
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_daily_brief_runs WHERE user_id=? AND run_key=?`, uid, "daily:race").Scan(&rowCount); err != nil {
		t.Fatalf("统计竞态行数: %v", err)
	}
	if rowCount != 1 {
		t.Fatalf("竞态后应恰有 1 行，实际 %d", rowCount)
	}
}
