package db

import (
	"context"
	"fmt"
	"testing"
)

// TestResaleDailyBriefStoreReconcileSummary 验证对账只计 pending、明细字段与排序、limit 截断与跨用户隔离。
func TestResaleDailyBriefStoreReconcileSummary(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid、otherUID 是两个本地用户。
	uid, otherUID := seedResaleUser(t, s, "brief-reconcile-owner"), seedResaleUser(t, s, "brief-reconcile-other")
	// insertCase 造一条对账待办；pending 时 active_key 用唯一串避免唯一索引冲突，结案置 NULL。
	insertCase := func(userID int64, caseType, orderID, reason, status string, amountCents, updatedAtUnix int64) {
		// activeKey 仅 pending 时非空，保证同一业务键最多一条 pending。
		activeKey := any(nil)
		if status == "pending" {
			activeKey = fmt.Sprintf("%d:%s:%s", userID, caseType, orderID)
		}
		// 插入失败直接终止测试。
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO resale_reconcile_cases (user_id,case_type,order_id,amount_cents,reason,status,active_key,created_at_unix,updated_at_unix) VALUES (?,?,?,?,?,?,?,?,?)`,
			userID, caseType, orderID, amountCents, reason, status, activeKey, updatedAtUnix, updatedAtUnix); err != nil {
			t.Fatalf("插入对账待办: %v", err)
		}
	}
	// 三条 pending（更新时间不同）+ 一条 resolved + 一条他人 pending。
	insertCase(uid, "refund", "ord-r1", "退款待核对", "pending", 1000, 300)
	insertCase(uid, "refund", "ord-r2", "退货待核对", "pending", 2000, 500)
	insertCase(uid, "sale", "ord-r3", "成交待核对", "pending", 3000, 400)
	insertCase(uid, "refund", "ord-r4", "已结案", "resolved", 4000, 600)
	insertCase(otherUID, "refund", "ord-r5", "他人待办", "pending", 5000, 700)
	// total、items 是对账汇总。
	total, items, err := s.ResaleDailyBrief.GetReconcileSummary(ctx, uid, 10)
	if err != nil {
		t.Fatalf("对账汇总: %v", err)
	}
	if total != 3 || len(items) != 3 {
		t.Fatalf("pending 应恰 3 条: total=%d len=%d", total, len(items))
	}
	// 按 updated_at_unix DESC：r2(500)、r3(400)、r1(300)。
	if items[0].OrderID != "ord-r2" || items[1].OrderID != "ord-r3" || items[2].OrderID != "ord-r1" {
		t.Fatalf("对账排序不符: %+v", items)
	}
	if items[0].Reason != "退货待核对" || items[0].AmountCents != 2000 || items[0].CaseType != "refund" {
		t.Fatalf("对账明细字段不符: %+v", items[0])
	}
	// limit=1 截断但总数精确。
	totalL, limited, lErr := s.ResaleDailyBrief.GetReconcileSummary(ctx, uid, 1)
	if lErr != nil || totalL != 3 || len(limited) != 1 || limited[0].OrderID != "ord-r2" {
		t.Fatalf("对账 limit 不符: total=%d len=%d err=%v", totalL, len(limited), lErr)
	}
	// 他人视角只见自己的 1 条。
	otherTotal, otherItems, otherErr := s.ResaleDailyBrief.GetReconcileSummary(ctx, otherUID, 10)
	if otherErr != nil || otherTotal != 1 || len(otherItems) != 1 {
		t.Fatalf("他人对账应 1 条: total=%d len=%d err=%v", otherTotal, len(otherItems), otherErr)
	}
}

// TestResaleDailyBriefStoreAutomationIssues 验证 needs_review 须规则未软删除且归属本人，dead_letter 须归属本人。
func TestResaleDailyBriefStoreAutomationIssues(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid、otherUID 是两个本地用户。
	uid, otherUID := seedResaleUser(t, s, "brief-auto-owner"), seedResaleUser(t, s, "brief-auto-other")
	// 账号归属：cookieA 属 uid，cookieOther 属他人。
	seedBriefCookie(t, s, "auto-cookie-a", uid)
	seedBriefCookie(t, s, "auto-cookie-other", otherUID)
	// insertRule 造一条自动化规则并返回主键；deletedAt 非空表示软删除。
	insertRule := func(userID int64, cookieID, name string, deletedAt any) int64 {
		// id、err 是新规则主键与插入失败原因。
		id, err := insertReturningID(ctx, s.DB, DialectSQLite,
			`INSERT INTO automation_rules (user_id,cookie_id,name,trigger_type,deleted_at) VALUES (?,?,?,?,?)`,
			userID, cookieID, name, "ws_system", deletedAt)
		if err != nil {
			t.Fatalf("插入规则: %v", err)
		}
		return id
	}
	// liveRule 未删除；deletedRule 已软删除。
	liveRule := insertRule(uid, "auto-cookie-a", "live-rule", nil)
	// deletedRule 已软删除，其运行不应计入自动化异常。
	deletedRule := insertRule(uid, "auto-cookie-a", "deleted-rule", "2026-01-01 00:00:00")
	// insertRun 造一条运行；status 与归属账号决定是否计入。
	insertRun := func(ruleID int64, cookieID, triggerKey, status string) {
		// 插入失败直接终止测试。
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO automation_runs (rule_id,cookie_id,trigger_type,trigger_key,status) VALUES (?,?,?,?,?)`,
			ruleID, cookieID, "ws_system", triggerKey, status); err != nil {
			t.Fatalf("插入运行: %v", err)
		}
	}
	// 计入：未删除规则 + needs_review + 归属 uid。
	insertRun(liveRule, "auto-cookie-a", "tk-live-review", "needs_review")
	// 不计：软删除规则的 needs_review。
	insertRun(deletedRule, "auto-cookie-a", "tk-deleted-review", "needs_review")
	// 不计：非 needs_review 状态。
	insertRun(liveRule, "auto-cookie-a", "tk-live-done", "succeeded")
	// 不计：他人账号的 needs_review。
	otherRule := insertRule(otherUID, "auto-cookie-other", "other-rule", nil)
	insertRun(otherRule, "auto-cookie-other", "tk-other-review", "needs_review")
	// insertTask 造一条待办任务；status 与归属账号决定是否计入死信。
	insertTask := func(cookieID, taskKey, status string) {
		// 插入失败直接终止测试。
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO automation_pending_tasks (task_key,cookie_id,trigger_type,task_json,status) VALUES (?,?,?,?,?)`,
			taskKey, cookieID, "ws_system", "{}", status); err != nil {
			t.Fatalf("插入待办任务: %v", err)
		}
	}
	// 计入：uid 账号 dead_letter。
	insertTask("auto-cookie-a", "task-dead-1", "dead_letter")
	// 不计：uid 账号非 dead_letter。
	insertTask("auto-cookie-a", "task-pending-1", "pending")
	// 不计：他人账号 dead_letter。
	insertTask("auto-cookie-other", "task-dead-other", "dead_letter")
	// needsReview、deadLetter 是自动化问题计数。
	needsReview, deadLetter, err := s.ResaleDailyBrief.CountAutomationIssues(ctx, uid)
	if err != nil {
		t.Fatalf("自动化问题计数: %v", err)
	}
	if needsReview != 1 || deadLetter != 1 {
		t.Fatalf("自动化计数不符: needsReview=%d deadLetter=%d", needsReview, deadLetter)
	}
}

// TestResaleDailyBriefStoreAIUsageSummary 验证转卖/账号 AI 用量半开窗口聚合与去噪降级批次区间统计。
func TestResaleDailyBriefStoreAIUsageSummary(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid、otherUID 是两个本地用户。
	uid, otherUID := seedResaleUser(t, s, "brief-aiusage-owner"), seedResaleUser(t, s, "brief-aiusage-other")
	// 账号归属：cookieA 属 uid，cookieOther 属他人。
	seedBriefCookie(t, s, "aiusage-cookie-a", uid)
	seedBriefCookie(t, s, "aiusage-cookie-other", otherUID)
	// windowStart、windowEnd、sevenStart 定义 AI 用量与降级批次窗口。
	windowStart, windowEnd, sevenStart := int64(100000), int64(200000), int64(50000)
	// insertResaleUsage 造一条转卖 AI 用量行。
	insertResaleUsage := func(userID int64, status string, tokens, createdAtUnix int64) {
		// 插入失败直接终止测试。
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO resale_ai_usage_records (user_id,model,task_type,status,total_tokens,usage_date,created_at_unix) VALUES (?,?,?,?,?,?,?)`,
			userID, "m", "resale_brief", status, tokens, "2026-12-30", createdAtUnix); err != nil {
			t.Fatalf("插入转卖用量: %v", err)
		}
	}
	// insertAccountUsage 造一条账号 AI 用量行。
	insertAccountUsage := func(cookieID, status string, tokens, createdAtUnix int64) {
		// 插入失败直接终止测试。
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO ai_usage_records (cookie_id,model,task_type,status,total_tokens,usage_date,created_at_unix) VALUES (?,?,?,?,?,?,?)`,
			cookieID, "m", "text", status, tokens, "2026-12-30", createdAtUnix); err != nil {
			t.Fatalf("插入账号用量: %v", err)
		}
	}
	// 窗口内转卖：success 100 + failed 200；窗口终点与他人不计。
	insertResaleUsage(uid, "success", 100, windowStart+1)
	insertResaleUsage(uid, "failed", 200, windowStart+2)
	insertResaleUsage(uid, "success", 999, windowEnd)
	insertResaleUsage(otherUID, "success", 888, windowStart+3)
	// 窗口内账号：success 300 + failed 400；窗口起点前与他人不计。
	insertAccountUsage("aiusage-cookie-a", "success", 300, windowStart+1)
	insertAccountUsage("aiusage-cookie-a", "failed", 400, windowStart+2)
	insertAccountUsage("aiusage-cookie-a", "success", 777, windowStart-1)
	insertAccountUsage("aiusage-cookie-other", "success", 666, windowStart+3)
	// appendBatch 造一条去噪批次，用于降级计数。
	appendBatch := func(keyword string, degraded bool, createdAtUnix int64) {
		// 插入失败直接终止测试。
		if _, err := s.ResaleDenoiseBatches.AppendBatch(ctx, ResaleDenoiseBatch{UserID: uid, Keyword: keyword, LatestSampledAtUnix: createdAtUnix, Degraded: degraded, CreatedAtUnix: createdAtUnix}); err != nil {
			t.Fatalf("插入去噪批次: %v", err)
		}
	}
	// [sevenStart, windowEnd) 内 degraded=true 计 2，false 与窗口外不计。
	appendBatch("kw-degraded-1", true, sevenStart+1)
	appendBatch("kw-degraded-2", true, windowStart+1)
	appendBatch("kw-normal", false, windowStart+2)
	appendBatch("kw-outside", true, windowEnd)
	appendBatch("kw-before", true, sevenStart-1)
	// out 是 AI 用量与降级批次聚合。
	out, err := s.ResaleDailyBrief.GetAIUsageSummary(ctx, uid, windowStart, windowEnd, sevenStart)
	if err != nil {
		t.Fatalf("AI 用量聚合: %v", err)
	}
	if out.ResaleCalls != 2 || out.ResaleFailedCalls != 1 || out.ResaleTotalTokens != 300 {
		t.Fatalf("转卖 AI 聚合不符: %+v", out)
	}
	if out.AccountCalls != 2 || out.AccountFailedCalls != 1 || out.AccountTotalTokens != 700 {
		t.Fatalf("账号 AI 聚合不符: %+v", out)
	}
	if out.DenoiseDegradedBatches != 2 {
		t.Fatalf("降级批次应 2: %+v", out)
	}
}

// TestResaleDailyBriefStoreAccountHealthBase 验证无状态行视为启用、禁用/启用分类、恒等式、ID 排序非 nil 与跨用户隔离。
func TestResaleDailyBriefStoreAccountHealthBase(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid、otherUID 是两个本地用户。
	uid, otherUID := seedResaleUser(t, s, "brief-health-owner"), seedResaleUser(t, s, "brief-health-other")
	// 三个账号：c-no-status 无状态行（视为启用）、c-disabled 禁用、c-enabled 启用；c-other 属他人。
	seedBriefCookie(t, s, "c-no-status", uid)
	seedBriefCookie(t, s, "c-disabled", uid)
	seedBriefCookie(t, s, "c-enabled", uid)
	seedBriefCookie(t, s, "c-other", otherUID)
	// 写入禁用状态行失败直接终止。
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO cookie_status (cookie_id,enabled) VALUES (?,?)`, "c-disabled", 0); err != nil {
		t.Fatalf("写入禁用状态: %v", err)
	}
	// 写入启用状态行失败直接终止。
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO cookie_status (cookie_id,enabled) VALUES (?,?)`, "c-enabled", 1); err != nil {
		t.Fatalf("写入启用状态: %v", err)
	}
	// total、enabled、disabled、ids 是账号健康基础统计。
	total, enabled, disabled, ids, err := s.ResaleDailyBrief.GetAccountHealthBase(ctx, uid)
	if err != nil {
		t.Fatalf("账号健康: %v", err)
	}
	if total != 3 || enabled != 2 || disabled != 1 || total != enabled+disabled {
		t.Fatalf("账号健康计数不符: total=%d enabled=%d disabled=%d", total, enabled, disabled)
	}
	// 启用 ID 升序且非 nil：c-enabled、c-no-status（按字典序）。
	if ids == nil || len(ids) != 2 || ids[0] != "c-enabled" || ids[1] != "c-no-status" {
		t.Fatalf("启用账号 ID 不符: %#v", ids)
	}
	// 跨用户不泄露：他人只见自己的 1 个启用账号。
	oTotal, oEnabled, oDisabled, oIDs, oErr := s.ResaleDailyBrief.GetAccountHealthBase(ctx, otherUID)
	if oErr != nil || oTotal != 1 || oEnabled != 1 || oDisabled != 0 || len(oIDs) != 1 || oIDs[0] != "c-other" {
		t.Fatalf("他人账号健康不符: total=%d ids=%#v err=%v", oTotal, oIDs, oErr)
	}
	// 空用户返回非 nil 空 ID 切片。
	_, _, _, emptyIDs, emptyErr := s.ResaleDailyBrief.GetAccountHealthBase(ctx, uid+99999)
	if emptyErr != nil || emptyIDs == nil || len(emptyIDs) != 0 {
		t.Fatalf("空用户应非 nil 空切片: %#v err=%v", emptyIDs, emptyErr)
	}
}

// TestResaleDailyBriefStoreSamplesAndCounts 验证类目让幅样本、利润样本、MVT 在售候选与未退货总数的口径与过滤。
func TestResaleDailyBriefStoreSamplesAndCounts(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid、otherUID 是两个本地用户。
	uid, otherUID := seedResaleUser(t, s, "brief-samples-owner"), seedResaleUser(t, s, "brief-samples-other")
	// pA 类目数码、pB 类目服饰；pOther 属他人。
	pA := seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid, Category: "数码", BuyPriceCents: 6000, BuyShippingCents: 100, SellShippingCents: 200, ExpectedPriceCents: 9000, FloorPriceCents: 7000, ListedAtUnix: 1000})
	// pB 是服饰类目采购单，用于类目让价样本分组。
	pB := seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid, Category: "服饰", BuyPriceCents: 3000, BuyShippingCents: 50, SellShippingCents: 0, ExpectedPriceCents: 5000, FloorPriceCents: 4000, ListedAtUnix: 2000})
	// pOther 属另一用户，验证样本查询的归属隔离。
	pOther := seedBriefPurchase(t, s, briefPurchaseSeed{UserID: otherUID, Category: "他人", ListedAtUnix: 500})
	// 非 listed 与未上架行不计入 MVT。
	seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid, Category: "已售", Status: "sold", ListedAtUnix: 3000})
	seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid, Category: "未上架", Status: "listed", ListedAtUnix: 0})
	// 成交：s1 未退货(最新)、s2 已退货、s3 未退货(较早)；他人成交 sOther。
	seedBriefSale(t, s, uid, pA, "ord-s1", 10000, 3000, false)
	seedBriefSale(t, s, uid, pB, "ord-s2", 5000, 2000, true)
	seedBriefSale(t, s, uid, pA, "ord-s3", 8000, 1000, false)
	seedBriefSale(t, s, otherUID, pOther, "ord-other", 7000, 4000, false)
	// 类目让幅样本：按成交倒序 s1、s2、s3；totalAllSales 含退货共 3。
	samples, totalAll, err := s.ResaleDailyBrief.ListCategoryConcessionSamples(ctx, uid, 10)
	if err != nil {
		t.Fatalf("类目样本: %v", err)
	}
	if totalAll != 3 || len(samples) != 3 {
		t.Fatalf("类目样本总数不符: total=%d len=%d", totalAll, len(samples))
	}
	if samples[0].Category != "数码" || samples[0].AmountCents != 10000 || samples[0].ExpectedPriceCents != 9000 || samples[0].Returned {
		t.Fatalf("类目样本首行不符: %+v", samples[0])
	}
	if !samples[1].Returned || samples[1].Category != "服饰" {
		t.Fatalf("类目样本退货标记不符: %+v", samples[1])
	}
	// limit<=0 返回非 nil 空切片但总数精确。
	emptySamples, emptyTotal, emptyErr := s.ResaleDailyBrief.ListCategoryConcessionSamples(ctx, uid, 0)
	if emptyErr != nil || emptySamples == nil || len(emptySamples) != 0 || emptyTotal != 3 {
		t.Fatalf("类目样本 limit<=0 不符: len=%d total=%d err=%v", len(emptySamples), emptyTotal, emptyErr)
	}
	// 利润样本排除已退货：s1、s3 共 2。
	profit, profitErr := s.ResaleDailyBrief.ListSoldProfitSamples(ctx, uid, 10)
	if profitErr != nil || len(profit) != 2 {
		t.Fatalf("利润样本应 2 条: len=%d err=%v", len(profit), profitErr)
	}
	if profit[0].Category != "数码" || profit[0].BuyPriceCents != 6000 || profit[0].BuyShippingCents != 100 || profit[0].SellShippingCents != 200 {
		t.Fatalf("利润样本字段不符: %+v", profit[0])
	}
	// MVT 在售候选：pA、pB 均 listed 且 listed_at>0；totalListed=2。
	mvt, totalListed, mvtErr := s.ResaleDailyBrief.ListListedCandidatesForMVT(ctx, uid, 9999999, 10)
	if mvtErr != nil || totalListed != 2 || len(mvt) != 2 {
		t.Fatalf("MVT 候选不符: total=%d len=%d err=%v", totalListed, len(mvt), mvtErr)
	}
	// 按上架最早排序：pA(1000) 在前。
	if mvt[0].PurchaseID != pA || mvt[0].Category != "数码" {
		t.Fatalf("MVT 排序不符: %+v", mvt[0])
	}
	// 未退货成交总数：s1、s3 共 2。
	unreturned, unretErr := s.ResaleDailyBrief.CountUnreturnedSales(ctx, uid)
	if unretErr != nil || unreturned != 2 {
		t.Fatalf("未退货总数应 2: %d err=%v", unreturned, unretErr)
	}
}
