package db

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
)

// resaleManagedMigrationVersion 是第十四批托管降价迁移（00079）的编号；回滚与重升级都围绕该编号精确操作。
// 版本断言只钉下限，避免后续任何新增迁移让这条断言误报失败。
const resaleManagedMigrationVersion = 79

// managedSeedCookie 为指定用户裸 SQL 插入一个账号行；value 列只放测试占位密文，绝不放真实凭证。
// t 是测试句柄；s 是临时库；userID 是账号归属用户；cookieID 是账号标识（cookies.id 全局唯一，跨用户不得复用）。
func managedSeedCookie(t *testing.T, s *Store, userID int64, cookieID string) {
	t.Helper()
	// err 保存账号行插入错误；外键要求 users 行必须先存在。
	if _, err := s.DB.Exec(`INSERT INTO cookies (id,value,user_id) VALUES (?,?,?)`, cookieID, "enc-test-placeholder", userID); err != nil {
		t.Fatalf("插入账号 %s: %v", cookieID, err)
	}
}

// managedSeedPurchase 创建一条状态为 listed 的采购单并返回主键；预期售价可定制以覆盖参考价末级回退。
// t 是测试句柄；s 是临时库；userID 是归属用户；cookieID 是上架账号标识；expectedPriceCents 是预期售价（分）。
func managedSeedPurchase(t *testing.T, s *Store, userID int64, cookieID string, expectedPriceCents int64) int64 {
	t.Helper()
	// purchase 是基于标准样例改造的采购单：托管场景只处理 listed 状态，上架账号与商品标识固定便于断言。
	purchase := sampleResalePurchase(userID)
	purchase.Status = "listed"
	purchase.ListedCookieID = cookieID
	purchase.ListedItemID = "item-1"
	purchase.ExpectedPriceCents = expectedPriceCents
	// purchaseID、err 保存新采购单主键与写入错误。
	purchaseID, err := s.ResalePurchases.Create(context.Background(), purchase)
	if err != nil || purchaseID == 0 {
		t.Fatalf("创建采购单: id=%d err=%v", purchaseID, err)
	}
	return purchaseID
}

// managedViewFixture 搭建「用户+账号+采购单+启用策略」完整夹具，供视图与参考价回退测试复用。
// t 是测试句柄；s 是临时库；name 是用户与账号的唯一后缀；expectedPriceCents 是采购单预期售价（分）。
// 返回值依次是用户主键、采购单主键与账号标识；策略商品固定为 item-1。
func managedViewFixture(t *testing.T, s *Store, name string, expectedPriceCents int64) (int64, int64, string) {
	t.Helper()
	// userID 是本夹具的归属用户主键。
	userID := seedResaleUser(t, s, "managed-"+name)
	// cookieID 是本夹具账号标识；cookies.id 全局唯一，用用户名后缀避免跨夹具冲突。
	cookieID := "acc-" + name
	managedSeedCookie(t, s, userID, cookieID)
	// purchaseID 是本夹具采购单主键。
	purchaseID := managedSeedPurchase(t, s, userID, cookieID, expectedPriceCents)
	// policy 是待落库的启用策略；时间戳固定便于断言创建时间保留语义。
	policy := ResaleManagedPolicy{
		UserID: userID, PurchaseID: purchaseID, CookieID: cookieID, ItemID: "item-1",
		MinPriceCents: 15000, MaxSingleDropBps: 300, MinIntervalDays: 3,
		Enabled: true, CreatedAtUnix: 1000, UpdatedAtUnix: 1000,
	}
	// stored、upsertErr 保存落库后的策略行与写入错误。
	stored, upsertErr := s.ResaleManagedReprice.UpsertPolicy(context.Background(), policy)
	if upsertErr != nil || stored.ID == 0 {
		t.Fatalf("夹具策略落库: id=%d err=%v", stored.ID, upsertErr)
	}
	return userID, purchaseID, cookieID
}

// managedInsertDraft 裸 SQL 插入一条草稿，只填参考价回退关心的列；其余列走迁移默认值。
// t 是测试句柄；s 是临时库；userID/purchaseID 是归属（外键要求两行先存在）；priceCents 是草稿价（分）；
// status 是草稿状态；publishedItemID 是发布商品标识（空串表示未回填）；createdAtUnix 是创建时间（Unix 秒）。
func managedInsertDraft(t *testing.T, s *Store, userID, purchaseID, priceCents int64, status, publishedItemID string, createdAtUnix int64) {
	t.Helper()
	// err 保存草稿插入错误。
	if _, err := s.DB.Exec(
		`INSERT INTO resale_drafts (user_id,purchase_id,price_cents,status,published_item_id,created_at_unix,updated_at_unix)
		 VALUES (?,?,?,?,?,?,?)`,
		userID, purchaseID, priceCents, status, publishedItemID, createdAtUnix, createdAtUnix); err != nil {
		t.Fatalf("插入草稿: %v", err)
	}
}

// managedAppendEvent 追加一条改价审计事件，供三级参考价回退与最近联系时间测试构造事实。
// t 是测试句柄；s 是临时库；userID/purchaseID 是归属；cookieID/itemID 定位事件商品；
// afterPriceCents 是生效价（分）；status 是事件状态；contacted 表示是否真的联系过平台；createdAtUnix 是事件时间。
func managedAppendEvent(t *testing.T, s *Store, userID, purchaseID int64, cookieID, itemID string, afterPriceCents int64, status string, contacted bool, createdAtUnix int64) {
	t.Helper()
	// event 是待追加的审计事件；before/floor 固定为样例值，回退逻辑只关心 after 与状态。
	event := ResaleRepriceEvent{
		UserID: userID, PurchaseID: purchaseID, DraftID: 0, CookieID: cookieID, ItemID: itemID,
		BeforePriceCents: 18000, AfterPriceCents: afterPriceCents, FloorPriceCents: 14457,
		Status: status, Source: "managed", PlatformContacted: contacted,
		Reason: "托管降价测试事件", CreatedAtUnix: createdAtUnix,
	}
	// stored、err 保存追加后的事件与写入错误。
	stored, err := s.ResaleReprice.Append(context.Background(), event)
	if err != nil || stored.ID == 0 {
		t.Fatalf("追加改价事件: id=%d err=%v", stored.ID, err)
	}
}

// TestResaleManagedMigrationUpDown 验证第十四批迁移落地两张新表、四个索引与 source 列默认值，可干净回滚并重升级。
// source 列必须对省略该列的裸 INSERT 默认 'manual'，保证存量手动改价路径无需改写即可继续追加。
func TestResaleManagedMigrationUpDown(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// version、versionErr 保存当前迁移版本及读取错误；只断言下限，不钉死等于。
	version, versionErr := goose.GetDBVersion(s.DB)
	if versionErr != nil || version < resaleManagedMigrationVersion {
		t.Fatalf("迁移版本应不低于 %d: version=%d err=%v", resaleManagedMigrationVersion, version, versionErr)
	}

	// policyColumns 是策略表必须落地的全部列名。
	policyColumns := []string{
		"id", "user_id", "purchase_id", "cookie_id", "item_id", "min_price_cents",
		"max_single_drop_bps", "min_interval_days", "enabled", "created_at_unix", "updated_at_unix",
	}
	// circuitColumns 是熔断表必须落地的全部列名（无 created_at_unix）。
	circuitColumns := []string{
		"id", "user_id", "cookie_id", "circuit_open", "reason", "trigger_purchase_id",
		"tripped_at_unix", "reset_at_unix", "updated_at_unix",
	}
	// column 是当前待核对的策略表列名。
	for _, column := range policyColumns {
		if !columnExists(t, s.DB, "resale_managed_policies", column) {
			t.Fatalf("列缺失: resale_managed_policies.%s", column)
		}
	}
	// column 是当前待核对的熔断表列名。
	for _, column := range circuitColumns {
		if !columnExists(t, s.DB, "resale_managed_circuits", column) {
			t.Fatalf("列缺失: resale_managed_circuits.%s", column)
		}
	}
	if !columnExists(t, s.DB, "resale_reprice_events", "source") {
		t.Fatal("列缺失: resale_reprice_events.source")
	}
	// indexNames 是本迁移创建的四个索引名（两个唯一键 + 两个查询索引）。
	indexNames := []string{
		"uk_resale_managed_policy_user_purchase", "idx_resale_managed_policy_user_enabled",
		"uk_resale_managed_circuit_user_cookie", "idx_resale_managed_circuit_user",
	}
	// indexName 是当前待核对的索引名。
	for _, indexName := range indexNames {
		if !resaleRepriceIndexExists(t, s.DB, indexName) {
			t.Fatalf("索引缺失: %s", indexName)
		}
	}

	// insertErr 保存省略 source 列的裸插入错误；该写法模拟存量手动路径的旧 INSERT 语句。
	if _, insertErr := s.DB.Exec(
		`INSERT INTO resale_reprice_events
		 (user_id,purchase_id,draft_id,cookie_id,item_id,before_price_cents,after_price_cents,floor_price_cents,
		  status,platform_contacted,reason,created_at_unix)
		 VALUES (1,1,0,'acc-mig','item-1',18000,16200,14457,'applied',1,'迁移默认值测试',1700000000)`); insertErr != nil {
		t.Fatalf("省略 source 列插入: %v", insertErr)
	}
	// source 保存省略列插入后读回的来源值；必须为迁移默认 'manual'。
	var source string
	// sourceErr 保存来源值查询错误。
	if sourceErr := s.DB.QueryRow(`SELECT source FROM resale_reprice_events WHERE cookie_id='acc-mig'`).Scan(&source); sourceErr != nil {
		t.Fatalf("读取 source 默认值: %v", sourceErr)
	}
	if source != "manual" {
		t.Fatalf("source 默认值应为 manual: %q", source)
	}

	// dialectErr 保存 Goose 方言设置错误；回滚与重新升级都通过 Goose 直接操作迁移目录。
	if dialectErr := goose.SetDialect("sqlite3"); dialectErr != nil {
		t.Fatalf("set goose dialect: %v", dialectErr)
	}
	goose.SetBaseFS(migrationsFS)
	// downErr 保存回滚到 00079 之前一个版本的错误。
	if downErr := goose.DownTo(s.DB, "migrations/sqlite", resaleManagedMigrationVersion-1); downErr != nil {
		t.Fatalf("down 00079: %v", downErr)
	}
	if tableExists(t, s.DB, "resale_managed_policies") || tableExists(t, s.DB, "resale_managed_circuits") {
		t.Fatal("回滚后托管两张表应被删除")
	}
	if columnExists(t, s.DB, "resale_reprice_events", "source") {
		t.Fatal("回滚后 source 列应被删除")
	}
	// indexName 是回滚后待核对的索引名。
	for _, indexName := range indexNames {
		if resaleRepriceIndexExists(t, s.DB, indexName) {
			t.Fatalf("回滚后索引应被删除: %s", indexName)
		}
	}

	// upErr 保存重新升级到 00079 的错误。
	if upErr := goose.UpTo(s.DB, "migrations/sqlite", resaleManagedMigrationVersion); upErr != nil {
		t.Fatalf("up 00079: %v", upErr)
	}
	if !tableExists(t, s.DB, "resale_managed_policies") || !tableExists(t, s.DB, "resale_managed_circuits") {
		t.Fatal("重新升级后托管两张表应存在")
	}
	if !columnExists(t, s.DB, "resale_reprice_events", "source") {
		t.Fatal("重新升级后 source 列应存在")
	}
	// indexName 是重新升级后待核对的索引名。
	for _, indexName := range indexNames {
		if !resaleRepriceIndexExists(t, s.DB, indexName) {
			t.Fatalf("重新升级后索引缺失: %s", indexName)
		}
	}
}

// TestResaleManagedPolicyUpsertAndSetEnabled 验证策略 upsert 的新建与更新幂等：同一 (user,purchase) 始终一行、
// 主键与 CreatedAtUnix 不变；SetPolicyEnabled 只改开关与更新时间，无行返回 ErrNotFound。
func TestResaleManagedPolicyUpsertAndSetEnabled(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是当前测试的请求上下文。
	ctx := context.Background()
	// repo 是被测托管降价仓储。
	repo := s.ResaleManagedReprice
	// userID、purchaseID、cookieID 是完整夹具的归属标识。
	userID, purchaseID, cookieID := managedViewFixture(t, s, "upsert", 18000)

	// first、firstErr 保存首次读回的策略行与错误；夹具已落库，这里核对逐字段一致。
	first, firstErr := repo.GetPolicyWithPurchase(ctx, userID, purchaseID)
	if firstErr != nil {
		t.Fatalf("读取策略: %v", firstErr)
	}
	if first.Policy.ID == 0 || first.Policy.CreatedAtUnix != 1000 || !first.Policy.Enabled ||
		first.Policy.MinPriceCents != 15000 || first.Policy.MaxSingleDropBps != 300 || first.Policy.MinIntervalDays != 3 {
		t.Fatalf("策略字段不符: %+v", first.Policy)
	}
	if first.Title != "二手显示器" || first.PurchaseStatus != "listed" || first.ListedCookieID != cookieID ||
		first.ListedItemID != "item-1" || first.FloorPriceCents != 14457 || first.ExpectedPriceCents != 18000 {
		t.Fatalf("联表采购事实不符: %+v", first)
	}

	// updated 是第二次 upsert 的输入：改可变字段并故意给出不同的 CreatedAtUnix，验证更新不覆盖首建时间。
	updated := first.Policy
	updated.CookieID = cookieID
	updated.ItemID = "item-2"
	updated.MinPriceCents = 15500
	updated.MaxSingleDropBps = 500
	updated.MinIntervalDays = 7
	updated.Enabled = false
	updated.CreatedAtUnix = 9999
	updated.UpdatedAtUnix = 2000
	// second、secondErr 保存第二次 upsert 落库后的行与错误。
	second, secondErr := repo.UpsertPolicy(ctx, updated)
	if secondErr != nil {
		t.Fatalf("更新策略: %v", secondErr)
	}
	if second.ID != first.Policy.ID || second.CreatedAtUnix != 1000 || second.UpdatedAtUnix != 2000 ||
		second.ItemID != "item-2" || second.MinPriceCents != 15500 || second.MaxSingleDropBps != 500 ||
		second.MinIntervalDays != 7 || second.Enabled {
		t.Fatalf("更新后策略字段不符: %+v", second)
	}
	// count 保存该唯一键下的策略行数；upsert 幂等要求始终恰好一行。
	var count int
	// countErr 保存行数统计错误。
	if countErr := s.DB.QueryRow(`SELECT COUNT(*) FROM resale_managed_policies WHERE user_id=? AND purchase_id=?`, userID, purchaseID).Scan(&count); countErr != nil {
		t.Fatalf("统计策略行数: %v", countErr)
	}
	if count != 1 {
		t.Fatalf("同一 (user,purchase) 应只有一行策略: %d", count)
	}

	// enableErr 保存重新打开单品开关的错误。
	if enableErr := repo.SetPolicyEnabled(ctx, userID, purchaseID, true, 3000); enableErr != nil {
		t.Fatalf("打开单品开关: %v", enableErr)
	}
	// toggled、toggledErr 保存开关更新后读回的视图与错误。
	toggled, toggledErr := repo.GetPolicyWithPurchase(ctx, userID, purchaseID)
	if toggledErr != nil {
		t.Fatalf("开关后读取策略: %v", toggledErr)
	}
	if !toggled.Policy.Enabled || toggled.Policy.UpdatedAtUnix != 3000 {
		t.Fatalf("开关更新不符: %+v", toggled.Policy)
	}

	// missingErr 保存对不存在策略改开关的错误；必须为 ErrNotFound。
	if missingErr := repo.SetPolicyEnabled(ctx, userID, 999999, true, 4000); missingErr != ErrNotFound {
		t.Fatalf("无行改开关应返回 ErrNotFound: %v", missingErr)
	}
	// otherUserErr 保存跨用户改开关的错误；归属隔离同样必须 ErrNotFound。
	if otherUserErr := repo.SetPolicyEnabled(ctx, userID+1, purchaseID, true, 4000); otherUserErr != ErrNotFound {
		t.Fatalf("跨用户改开关应返回 ErrNotFound: %v", otherUserErr)
	}
	// getMissingErr 保存读取不存在策略的错误。
	if _, getMissingErr := repo.GetPolicyWithPurchase(ctx, userID, 999999); getMissingErr != ErrNotFound {
		t.Fatalf("读取不存在策略应返回 ErrNotFound: %v", getMissingErr)
	}
	// getOtherErr 保存跨用户读取策略的错误。
	if _, getOtherErr := repo.GetPolicyWithPurchase(ctx, userID+1, purchaseID); getOtherErr != ErrNotFound {
		t.Fatalf("跨用户读取策略应返回 ErrNotFound: %v", getOtherErr)
	}
}

// TestResaleManagedPolicyViewReferenceFallback 验证视图参考价的严格三级回退与排除项：
// applied 且 after>0 优先；after=0 的 applied、uncertain、skipped 一律排除；
// published 草稿只认 published_item_id 为空或等于当前商品的行；末级回退 expected（非正归 0）。
func TestResaleManagedPolicyViewReferenceFallback(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是当前测试的请求上下文。
	ctx := context.Background()
	// repo 是被测托管降价仓储。
	repo := s.ResaleManagedReprice

	t.Run("applied_latest", func(t *testing.T) {
		// userID、purchaseID、cookieID 是本场景夹具标识。
		userID, purchaseID, cookieID := managedViewFixture(t, s, "ref-applied", 18000)
		managedAppendEvent(t, s, userID, purchaseID, cookieID, "item-1", 15000, "applied", true, 100)
		managedAppendEvent(t, s, userID, purchaseID, cookieID, "item-1", 16000, "applied", true, 200)
		// view、err 保存本场景读回的视图与错误。
		view, err := repo.GetPolicyWithPurchase(ctx, userID, purchaseID)
		if err != nil {
			t.Fatalf("读取视图: %v", err)
		}
		if view.ReferencePriceCents != 16000 {
			t.Fatalf("应取最新 applied 生效价 16000: %+v", view)
		}
	})

	t.Run("applied_exclusions", func(t *testing.T) {
		// userID、purchaseID、cookieID 是本场景夹具标识。
		userID, purchaseID, cookieID := managedViewFixture(t, s, "ref-exclude", 18000)
		managedAppendEvent(t, s, userID, purchaseID, cookieID, "item-1", 15000, "applied", true, 100)
		managedAppendEvent(t, s, userID, purchaseID, cookieID, "item-1", 16500, "skipped", false, 240)
		managedAppendEvent(t, s, userID, purchaseID, cookieID, "item-1", 17000, "uncertain", true, 250)
		managedAppendEvent(t, s, userID, purchaseID, cookieID, "item-1", 0, "applied", true, 300)
		// view、err 保存本场景读回的视图与错误。
		view, err := repo.GetPolicyWithPurchase(ctx, userID, purchaseID)
		if err != nil {
			t.Fatalf("读取视图: %v", err)
		}
		if view.ReferencePriceCents != 15000 {
			t.Fatalf("after=0/uncertain/skipped 应被排除，回退到 15000: %+v", view)
		}
	})

	t.Run("published_match_and_empty", func(t *testing.T) {
		// userID、purchaseID、_ 是本场景夹具标识；账号标识本草稿场景不需要。
		userID, purchaseID, _ := managedViewFixture(t, s, "ref-published", 18000)
		managedInsertDraft(t, s, userID, purchaseID, 17000, "published", "", 100)
		managedInsertDraft(t, s, userID, purchaseID, 17500, "published", "item-1", 200)
		managedInsertDraft(t, s, userID, purchaseID, 99999, "published", "other-item", 300)
		managedInsertDraft(t, s, userID, purchaseID, 88888, "draft", "", 400)
		// view、err 保存本场景读回的视图与错误。
		view, err := repo.GetPolicyWithPurchase(ctx, userID, purchaseID)
		if err != nil {
			t.Fatalf("读取视图: %v", err)
		}
		if view.ReferencePriceCents != 17500 {
			t.Fatalf("应取匹配当前商品的最新 published 草稿价 17500: %+v", view)
		}
	})

	t.Run("published_empty_only", func(t *testing.T) {
		// userID、purchaseID、_ 是本场景夹具标识。
		userID, purchaseID, _ := managedViewFixture(t, s, "ref-published-empty", 18000)
		managedInsertDraft(t, s, userID, purchaseID, 17000, "published", "", 100)
		// view、err 保存本场景读回的视图与错误。
		view, err := repo.GetPolicyWithPurchase(ctx, userID, purchaseID)
		if err != nil {
			t.Fatalf("读取视图: %v", err)
		}
		if view.ReferencePriceCents != 17000 {
			t.Fatalf("published_item_id 为空串的草稿应命中 17000: %+v", view)
		}
	})

	t.Run("published_other_item_excluded", func(t *testing.T) {
		// userID、purchaseID、_ 是本场景夹具标识。
		userID, purchaseID, _ := managedViewFixture(t, s, "ref-published-other", 18000)
		managedInsertDraft(t, s, userID, purchaseID, 99999, "published", "other-item", 100)
		// view、err 保存本场景读回的视图与错误。
		view, err := repo.GetPolicyWithPurchase(ctx, userID, purchaseID)
		if err != nil {
			t.Fatalf("读取视图: %v", err)
		}
		if view.ReferencePriceCents != 18000 {
			t.Fatalf("指向其他商品的草稿应被排除，回退 expected 18000: %+v", view)
		}
	})

	t.Run("expected_fallback", func(t *testing.T) {
		// userID、purchaseID、_ 是本场景夹具标识。
		userID, purchaseID, _ := managedViewFixture(t, s, "ref-expected", 18000)
		// view、err 保存本场景读回的视图与错误。
		view, err := repo.GetPolicyWithPurchase(ctx, userID, purchaseID)
		if err != nil {
			t.Fatalf("读取视图: %v", err)
		}
		if view.ReferencePriceCents != 18000 {
			t.Fatalf("无事件无草稿应回退 expected 18000: %+v", view)
		}
	})

	t.Run("expected_nonpositive_zero", func(t *testing.T) {
		// userID、purchaseID、_ 是本场景夹具标识；预期售价为 0 验证末级归零。
		userID, purchaseID, _ := managedViewFixture(t, s, "ref-expected-zero", 0)
		// view、err 保存本场景读回的视图与错误。
		view, err := repo.GetPolicyWithPurchase(ctx, userID, purchaseID)
		if err != nil {
			t.Fatalf("读取视图: %v", err)
		}
		if view.ReferencePriceCents != 0 || view.ExpectedPriceCents != 0 {
			t.Fatalf("expected<=0 时参考价应归 0: %+v", view)
		}
	})
}

// TestResaleManagedPolicyListFiltersAndLimits 验证策略列表的启用过滤、limit 收敛（<=0 取 200、>200 截断 200）、
// id 升序、跨用户隔离与空结果非 nil；孤儿策略行（采购单不存在）不得被 LEFT JOIN 丢弃且采购事实归零值。
func TestResaleManagedPolicyListFiltersAndLimits(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是当前测试的请求上下文。
	ctx := context.Background()
	// repo 是被测托管降价仓储。
	repo := s.ResaleManagedReprice
	// userA 是拥有 201 条策略的主测用户。
	userA := seedResaleUser(t, s, "managed-list-a")
	// userB 是用于隔离断言的第二用户。
	userB := seedResaleUser(t, s, "managed-list-b")
	// userEmpty 是没有任何策略的第三用户。
	userEmpty := seedResaleUser(t, s, "managed-list-empty")

	// i 是当前批量写入的策略序号；purchase_id 直接用序号（策略表无外键），奇偶决定启用状态。
	for i := 1; i <= 201; i++ {
		// err 保存第 i 条策略的裸插入错误。
		if _, err := s.DB.Exec(
			`INSERT INTO resale_managed_policies
			 (user_id,purchase_id,cookie_id,item_id,min_price_cents,max_single_drop_bps,min_interval_days,enabled,created_at_unix,updated_at_unix)
			 VALUES (?,?,?,?,15000,300,3,?,1000,1000)`,
			userA, i, "acc-list-a", "item-1", i%2 == 0); err != nil {
			t.Fatalf("批量插入策略 %d: %v", i, err)
		}
	}
	// err 保存用户 B 的策略插入错误。
	if _, err := s.DB.Exec(
		`INSERT INTO resale_managed_policies
		 (user_id,purchase_id,cookie_id,item_id,min_price_cents,max_single_drop_bps,min_interval_days,enabled,created_at_unix,updated_at_unix)
		 VALUES (?,?,?,?,15000,300,3,?,1000,1000)`,
		userB, 1, "acc-list-b", "item-1", true); err != nil {
		t.Fatalf("插入用户 B 策略: %v", err)
	}

	// defaultViews、defaultErr 保存 limit<=0 时的列表与错误；应收敛到默认 200 条。
	defaultViews, defaultErr := repo.ListPoliciesWithPurchase(ctx, userA, false, 0)
	if defaultErr != nil {
		t.Fatalf("默认 limit 列表: %v", defaultErr)
	}
	if len(defaultViews) != 200 {
		t.Fatalf("limit<=0 应返回 200 条: %d", len(defaultViews))
	}
	// idx 是当前核对排序的视图下标；从第二条起必须严格 id 升序。
	for idx := 1; idx < len(defaultViews); idx++ {
		if defaultViews[idx].Policy.ID <= defaultViews[idx-1].Policy.ID {
			t.Fatalf("列表必须按 id 升序: idx=%d prev=%d cur=%d", idx, defaultViews[idx-1].Policy.ID, defaultViews[idx].Policy.ID)
		}
	}
	// 孤儿策略行（无采购单）必须保留且采购事实归零值、参考价归 0。
	if defaultViews[0].Title != "" || defaultViews[0].ExpectedPriceCents != 0 || defaultViews[0].ReferencePriceCents != 0 {
		t.Fatalf("孤儿策略采购事实应归零值: %+v", defaultViews[0])
	}

	// cappedViews、cappedErr 保存超大 limit 的列表与错误；应截断到硬上限 200。
	cappedViews, cappedErr := repo.ListPoliciesWithPurchase(ctx, userA, false, 999)
	if cappedErr != nil {
		t.Fatalf("超大 limit 列表: %v", cappedErr)
	}
	if len(cappedViews) != 200 {
		t.Fatalf("limit>200 应截断到 200: %d", len(cappedViews))
	}

	// smallViews、smallErr 保存显式小 limit 的列表与错误。
	smallViews, smallErr := repo.ListPoliciesWithPurchase(ctx, userA, false, 5)
	if smallErr != nil {
		t.Fatalf("小 limit 列表: %v", smallErr)
	}
	if len(smallViews) != 5 {
		t.Fatalf("limit=5 应返回 5 条: %d", len(smallViews))
	}

	// enabledViews、enabledErr 保存只取启用策略的列表与错误；201 条中偶数序号共 100 条启用。
	enabledViews, enabledErr := repo.ListPoliciesWithPurchase(ctx, userA, true, 0)
	if enabledErr != nil {
		t.Fatalf("启用过滤列表: %v", enabledErr)
	}
	if len(enabledViews) != 100 {
		t.Fatalf("启用策略应为 100 条: %d", len(enabledViews))
	}
	// view 是当前核对启用状态的视图。
	for _, view := range enabledViews {
		if !view.Policy.Enabled {
			t.Fatalf("enabledOnly 列表混入停用策略: %+v", view.Policy)
		}
	}

	// otherViews、otherErr 保存用户 B 的列表与错误；只能看到自己的 1 条。
	otherViews, otherErr := repo.ListPoliciesWithPurchase(ctx, userB, false, 0)
	if otherErr != nil {
		t.Fatalf("用户 B 列表: %v", otherErr)
	}
	if len(otherViews) != 1 || otherViews[0].Policy.UserID != userB {
		t.Fatalf("跨用户隔离失败: %+v", otherViews)
	}

	// emptyViews、emptyErr 保存无策略用户的列表与错误；必须是非 nil 空切片。
	emptyViews, emptyErr := repo.ListPoliciesWithPurchase(ctx, userEmpty, false, 0)
	if emptyErr != nil {
		t.Fatalf("空用户列表: %v", emptyErr)
	}
	if emptyViews == nil || len(emptyViews) != 0 {
		t.Fatalf("空结果必须是非 nil 空切片: %#v", emptyViews)
	}
}

// TestResaleManagedCircuitLifecycle 验证熔断行的触发、复位与再触发全生命周期：
// Trip 幂等（同一行、清 reset_at_unix）、Reset 保留 reason/tripped_at 且重复幂等、无行 ErrNotFound、
// Get 无行三态返回、List 按 cookie_id 升序且含已复位行并跨用户隔离。
func TestResaleManagedCircuitLifecycle(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是当前测试的请求上下文。
	ctx := context.Background()
	// repo 是被测托管降价仓储。
	repo := s.ResaleManagedReprice
	// userID 是熔断归属用户。
	userID := seedResaleUser(t, s, "managed-circuit")
	// otherUserID 是用于隔离断言的第二用户。
	otherUserID := seedResaleUser(t, s, "managed-circuit-other")

	// missing、missingFound、missingErr 保存无行时 GetCircuit 的三态返回；必须是 (零值,false,nil)。
	missing, missingFound, missingErr := repo.GetCircuit(ctx, userID, "acc-a")
	if missingErr != nil || missingFound || missing.ID != 0 {
		t.Fatalf("无行 GetCircuit 应为 (零值,false,nil): %+v found=%v err=%v", missing, missingFound, missingErr)
	}
	// resetMissingErr 保存从未熔断账号复位的错误；必须 ErrNotFound。
	if _, resetMissingErr := repo.ResetCircuit(ctx, userID, "acc-a", 2000); resetMissingErr != ErrNotFound {
		t.Fatalf("无行复位应返回 ErrNotFound: %v", resetMissingErr)
	}

	// trippedA、tripAErr 保存账号 acc-a 首次熔断落库行与错误；UpdatedAtUnix 未传时应回退到 TrippedAtUnix。
	trippedA, tripAErr := repo.TripCircuit(ctx, ResaleManagedCircuit{
		UserID: userID, CookieID: "acc-a", Reason: "平台返回不确定结果", TriggerPurchaseID: 7, TrippedAtUnix: 1000,
	})
	if tripAErr != nil {
		t.Fatalf("首次熔断 acc-a: %v", tripAErr)
	}
	if trippedA.ID == 0 || !trippedA.CircuitOpen || trippedA.ResetAtUnix != 0 || trippedA.UpdatedAtUnix != 1000 ||
		trippedA.Reason != "平台返回不确定结果" || trippedA.TriggerPurchaseID != 7 || trippedA.TrippedAtUnix != 1000 {
		t.Fatalf("首次熔断字段不符: %+v", trippedA)
	}
	// trippedB、tripBErr 保存账号 acc-b 熔断落库行与错误；先插 b 后插 a 的顺序不影响列表排序断言。
	trippedB, tripBErr := repo.TripCircuit(ctx, ResaleManagedCircuit{
		UserID: userID, CookieID: "acc-b", Reason: "会话过期", TrippedAtUnix: 1100, UpdatedAtUnix: 1100,
	})
	if tripBErr != nil || trippedB.ID == 0 {
		t.Fatalf("熔断 acc-b: id=%d err=%v", trippedB.ID, tripBErr)
	}

	// circuits、listErr 保存熔断列表与错误；必须按 cookie_id 升序。
	circuits, listErr := repo.ListCircuits(ctx, userID)
	if listErr != nil {
		t.Fatalf("熔断列表: %v", listErr)
	}
	if len(circuits) != 2 || circuits[0].CookieID != "acc-a" || circuits[1].CookieID != "acc-b" {
		t.Fatalf("熔断列表应按 cookie_id 升序: %+v", circuits)
	}

	// resetA、resetErr 保存 acc-a 人工复位后的行与错误；reason 与 tripped_at 必须保留。
	resetA, resetErr := repo.ResetCircuit(ctx, userID, "acc-a", 2000)
	if resetErr != nil {
		t.Fatalf("复位 acc-a: %v", resetErr)
	}
	if resetA.ID != trippedA.ID || resetA.CircuitOpen || resetA.ResetAtUnix != 2000 || resetA.UpdatedAtUnix != 2000 ||
		resetA.Reason != "平台返回不确定结果" || resetA.TrippedAtUnix != 1000 {
		t.Fatalf("复位后应保留 reason/tripped_at 且同一行: %+v", resetA)
	}
	// resetAgain、resetAgainErr 保存重复复位的行与错误；已有行时幂等成功。
	resetAgain, resetAgainErr := repo.ResetCircuit(ctx, userID, "acc-a", 2500)
	if resetAgainErr != nil || resetAgain.ID != trippedA.ID || resetAgain.CircuitOpen || resetAgain.ResetAtUnix != 2500 ||
		resetAgain.Reason != "平台返回不确定结果" || resetAgain.TrippedAtUnix != 1000 {
		t.Fatalf("重复复位应幂等: %+v err=%v", resetAgain, resetAgainErr)
	}

	// afterReset、afterResetErr 保存复位后的列表与错误；已复位行必须仍在列表中供面板展示。
	afterReset, afterResetErr := repo.ListCircuits(ctx, userID)
	if afterResetErr != nil || len(afterReset) != 2 || afterReset[0].CircuitOpen {
		t.Fatalf("列表应含已复位行: %+v err=%v", afterReset, afterResetErr)
	}

	// retripped、retripErr 保存 acc-a 再次熔断的行与错误；必须复用同一行并把 reset_at_unix 清 0。
	retripped, retripErr := repo.TripCircuit(ctx, ResaleManagedCircuit{
		UserID: userID, CookieID: "acc-a", Reason: "再次触发风控", TriggerPurchaseID: 8, TrippedAtUnix: 3000,
	})
	if retripErr != nil {
		t.Fatalf("再次熔断 acc-a: %v", retripErr)
	}
	if retripped.ID != trippedA.ID || !retripped.CircuitOpen || retripped.ResetAtUnix != 0 ||
		retripped.Reason != "再次触发风控" || retripped.TrippedAtUnix != 3000 || retripped.TriggerPurchaseID != 8 {
		t.Fatalf("再次熔断应复用同一行并清复位时间: %+v", retripped)
	}
	// rowCount 保存 acc-a 的熔断行数；幂等要求始终恰好一行。
	var rowCount int
	// rowCountErr 保存行数统计错误。
	if rowCountErr := s.DB.QueryRow(`SELECT COUNT(*) FROM resale_managed_circuits WHERE user_id=? AND cookie_id='acc-a'`, userID).Scan(&rowCount); rowCountErr != nil {
		t.Fatalf("统计熔断行数: %v", rowCountErr)
	}
	if rowCount != 1 {
		t.Fatalf("同一 (user,cookie) 应只有一行熔断: %d", rowCount)
	}

	// otherCircuits、otherListErr 保存第二用户的熔断列表与错误；必须非 nil 空切片。
	otherCircuits, otherListErr := repo.ListCircuits(ctx, otherUserID)
	if otherListErr != nil || otherCircuits == nil || len(otherCircuits) != 0 {
		t.Fatalf("跨用户熔断列表应为非 nil 空切片: %#v err=%v", otherCircuits, otherListErr)
	}
	// otherGet、otherFound、otherGetErr 保存跨用户读取 acc-a 熔断的三态；必须查不到。
	otherGet, otherFound, otherGetErr := repo.GetCircuit(ctx, otherUserID, "acc-a")
	if otherGetErr != nil || otherFound || otherGet.ID != 0 {
		t.Fatalf("跨用户 GetCircuit 应查不到: %+v found=%v err=%v", otherGet, otherFound, otherGetErr)
	}
	// otherResetErr 保存跨用户复位的错误；必须 ErrNotFound。
	if _, otherResetErr := repo.ResetCircuit(ctx, otherUserID, "acc-a", 4000); otherResetErr != ErrNotFound {
		t.Fatalf("跨用户复位应返回 ErrNotFound: %v", otherResetErr)
	}
}

// TestResaleManagedCookieOwnedByUser 验证账号归属探针三态：本人账号 true、他人账号 false、不存在 false；
// 探针只查存在性，绝不读取 Cookie 密文列。
func TestResaleManagedCookieOwnedByUser(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是当前测试的请求上下文。
	ctx := context.Background()
	// repo 是被测托管降价仓储。
	repo := s.ResaleManagedReprice
	// userA 是拥有被测账号的主测用户主键。
	userA := seedResaleUser(t, s, "managed-own-a")
	// userB 是用于隔离断言的第二用户主键。
	userB := seedResaleUser(t, s, "managed-own-b")
	managedSeedCookie(t, s, userA, "acc-own-a")

	// owned、ownedErr 保存本人账号归属判定与错误。
	owned, ownedErr := repo.CookieOwnedByUser(ctx, userA, "acc-own-a")
	if ownedErr != nil || !owned {
		t.Fatalf("本人账号应归属: owned=%v err=%v", owned, ownedErr)
	}
	// foreign、foreignErr 保存他人账号归属判定与错误。
	foreign, foreignErr := repo.CookieOwnedByUser(ctx, userB, "acc-own-a")
	if foreignErr != nil || foreign {
		t.Fatalf("他人账号不应归属: owned=%v err=%v", foreign, foreignErr)
	}
	// absent、absentErr 保存不存在账号的归属判定与错误。
	absent, absentErr := repo.CookieOwnedByUser(ctx, userA, "acc-not-exist")
	if absentErr != nil || absent {
		t.Fatalf("不存在账号不应归属: owned=%v err=%v", absent, absentErr)
	}
}

// TestResaleManagedReferenceAndLastContact 验证独立参考价接口的三级回退（事件按 cookie+item 定位、草稿按采购单定位）、
// 排除项（after<=0/uncertain/skipped/其他商品）与最近联系时间只统计 platform_contacted=true 的事件。
func TestResaleManagedReferenceAndLastContact(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是当前测试的请求上下文。
	ctx := context.Background()
	// repo 是被测托管降价仓储。
	repo := s.ResaleManagedReprice

	t.Run("expected_fallback", func(t *testing.T) {
		// userID、purchaseID、cookieID 是本场景夹具标识。
		userID, purchaseID, cookieID := managedViewFixture(t, s, "rlc-expected", 18000)
		// ref、contact、err 保存参考价、最近联系时间与查询错误。
		ref, contact, err := repo.GetReferenceAndLastContact(ctx, userID, cookieID, "item-1", purchaseID, 18000)
		if err != nil {
			t.Fatalf("参考价查询: %v", err)
		}
		if ref != 18000 || contact != 0 {
			t.Fatalf("无事件无草稿应回退 expected 且联系时间为 0: ref=%d contact=%d", ref, contact)
		}
	})

	t.Run("expected_nonpositive_zero", func(t *testing.T) {
		// userID、purchaseID、cookieID 是本场景夹具标识。
		userID, purchaseID, cookieID := managedViewFixture(t, s, "rlc-zero", 0)
		// ref、contact、err 保存参考价、最近联系时间与查询错误；传入负预期价必须归 0。
		ref, contact, err := repo.GetReferenceAndLastContact(ctx, userID, cookieID, "item-1", purchaseID, -5)
		if err != nil {
			t.Fatalf("参考价查询: %v", err)
		}
		if ref != 0 || contact != 0 {
			t.Fatalf("expected<=0 应归 0: ref=%d contact=%d", ref, contact)
		}
	})

	t.Run("draft_fallback", func(t *testing.T) {
		// userID、purchaseID、cookieID 是本场景夹具标识。
		userID, purchaseID, cookieID := managedViewFixture(t, s, "rlc-draft", 18000)
		managedInsertDraft(t, s, userID, purchaseID, 17000, "published", "", 100)
		managedInsertDraft(t, s, userID, purchaseID, 17500, "published", "item-1", 200)
		managedInsertDraft(t, s, userID, purchaseID, 99999, "published", "other-item", 300)
		// ref、contact、err 保存参考价、最近联系时间与查询错误。
		ref, contact, err := repo.GetReferenceAndLastContact(ctx, userID, cookieID, "item-1", purchaseID, 18000)
		if err != nil {
			t.Fatalf("参考价查询: %v", err)
		}
		if ref != 17500 || contact != 0 {
			t.Fatalf("应取匹配当前商品的最新 published 草稿价: ref=%d contact=%d", ref, contact)
		}
	})

	t.Run("applied_precedence_and_contact", func(t *testing.T) {
		// userID、purchaseID、cookieID 是本场景夹具标识。
		userID, purchaseID, cookieID := managedViewFixture(t, s, "rlc-applied", 18000)
		managedInsertDraft(t, s, userID, purchaseID, 17500, "published", "item-1", 50)
		managedAppendEvent(t, s, userID, purchaseID, cookieID, "item-1", 16000, "applied", true, 500)
		managedAppendEvent(t, s, userID, purchaseID, cookieID, "item-1", 0, "applied", true, 600)
		managedAppendEvent(t, s, userID, purchaseID, cookieID, "item-1", 19000, "uncertain", true, 700)
		managedAppendEvent(t, s, userID, purchaseID, cookieID, "item-1", 18000, "skipped", false, 900)
		managedAppendEvent(t, s, userID, purchaseID, cookieID, "item-2", 20000, "applied", true, 1000)
		// ref、contact、err 保存参考价、最近联系时间与查询错误。
		ref, contact, err := repo.GetReferenceAndLastContact(ctx, userID, cookieID, "item-1", purchaseID, 18000)
		if err != nil {
			t.Fatalf("参考价查询: %v", err)
		}
		if ref != 16000 {
			t.Fatalf("applied 优先且排除 after=0/uncertain/skipped/其他商品: ref=%d", ref)
		}
		// 最近联系只看 platform_contacted=true：uncertain(t=700) 计入，skipped(t=900) 与 item-2(t=1000) 不计入。
		if contact != 700 {
			t.Fatalf("最近联系应为 contacted=true 的最大时间 700: contact=%d", contact)
		}
	})

	t.Run("cross_user_isolation", func(t *testing.T) {
		// userID、purchaseID、cookieID 是主测用户夹具标识。
		userID, purchaseID, cookieID := managedViewFixture(t, s, "rlc-iso-a", 18000)
		// otherUserID、otherPurchaseID、otherCookieID 是另一用户的夹具标识；其事件与草稿不得泄漏进主测用户结果。
		otherUserID, otherPurchaseID, otherCookieID := managedViewFixture(t, s, "rlc-iso-b", 18000)
		managedAppendEvent(t, s, otherUserID, otherPurchaseID, otherCookieID, "item-1", 16000, "applied", true, 500)
		managedInsertDraft(t, s, otherUserID, otherPurchaseID, 17500, "published", "item-1", 200)
		// ref、contact、err 保存主测用户的参考价、最近联系时间与查询错误；必须完全看不到他人事实。
		ref, contact, err := repo.GetReferenceAndLastContact(ctx, userID, cookieID, "item-1", purchaseID, 18000)
		if err != nil {
			t.Fatalf("参考价查询: %v", err)
		}
		if ref != 18000 || contact != 0 {
			t.Fatalf("跨用户事实不得泄漏: ref=%d contact=%d", ref, contact)
		}
	})
}

// TestResaleManagedPolishStatus 验证擦亮状态三种形态（开启、关闭、无设置行）与账号不存在/跨用户的 ErrNotFound；
// auto_polish_enabled 是整数列，必须按 NullInt64 判非零而不是当布尔扫描。
func TestResaleManagedPolishStatus(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是当前测试的请求上下文。
	ctx := context.Background()
	// repo 是被测托管降价仓储。
	repo := s.ResaleManagedReprice
	// userID 是擦亮账号的归属用户主键。
	userID := seedResaleUser(t, s, "managed-polish")
	// otherUserID 是用于跨用户隔离断言的第二用户主键。
	otherUserID := seedResaleUser(t, s, "managed-polish-other")
	managedSeedCookie(t, s, userID, "acc-polish-on")
	managedSeedCookie(t, s, userID, "acc-polish-off")
	managedSeedCookie(t, s, userID, "acc-polish-none")

	// onErr 保存开启擦亮账号的任务设置插入错误。
	if _, onErr := s.DB.Exec(
		`INSERT INTO account_task_settings (cookie_id,auto_polish_enabled,last_polish_date,last_polish_at) VALUES (?,1,'2026-01-02',1234)`,
		"acc-polish-on"); onErr != nil {
		t.Fatalf("插入开启擦亮设置: %v", onErr)
	}
	// offErr 保存关闭擦亮账号的任务设置插入错误；历史擦亮时间仍保留。
	if _, offErr := s.DB.Exec(
		`INSERT INTO account_task_settings (cookie_id,auto_polish_enabled,last_polish_date,last_polish_at) VALUES (?,0,'2026-01-01',555)`,
		"acc-polish-off"); offErr != nil {
		t.Fatalf("插入关闭擦亮设置: %v", offErr)
	}

	// onEnabled、onAt、onDate、onQueryErr 保存开启形态的四元返回。
	onEnabled, onAt, onDate, onQueryErr := repo.GetPolishStatus(ctx, userID, "acc-polish-on")
	if onQueryErr != nil || !onEnabled || onAt != 1234 || onDate != "2026-01-02" {
		t.Fatalf("开启形态不符: enabled=%v at=%d date=%q err=%v", onEnabled, onAt, onDate, onQueryErr)
	}
	// offEnabled、offAt、offDate、offQueryErr 保存关闭形态的四元返回；开关 false 但历史时间保留。
	offEnabled, offAt, offDate, offQueryErr := repo.GetPolishStatus(ctx, userID, "acc-polish-off")
	if offQueryErr != nil || offEnabled || offAt != 555 || offDate != "2026-01-01" {
		t.Fatalf("关闭形态不符: enabled=%v at=%d date=%q err=%v", offEnabled, offAt, offDate, offQueryErr)
	}
	// noneEnabled、noneAt、noneDate、noneQueryErr 保存无设置行形态的四元返回；必须 false/0/空串且不报错。
	noneEnabled, noneAt, noneDate, noneQueryErr := repo.GetPolishStatus(ctx, userID, "acc-polish-none")
	if noneQueryErr != nil || noneEnabled || noneAt != 0 || noneDate != "" {
		t.Fatalf("无设置行形态不符: enabled=%v at=%d date=%q err=%v", noneEnabled, noneAt, noneDate, noneQueryErr)
	}
	// missingErr 保存账号不存在的查询错误；必须 ErrNotFound。
	if _, _, _, missingErr := repo.GetPolishStatus(ctx, userID, "acc-not-exist"); missingErr != ErrNotFound {
		t.Fatalf("账号不存在应返回 ErrNotFound: %v", missingErr)
	}
	// foreignErr 保存跨用户查询的查询错误；必须 ErrNotFound。
	if _, _, _, foreignErr := repo.GetPolishStatus(ctx, otherUserID, "acc-polish-on"); foreignErr != ErrNotFound {
		t.Fatalf("跨用户查询应返回 ErrNotFound: %v", foreignErr)
	}
}

// TestResaleManagedBuyerMessages 验证买家消息只读查询：role='user' 且非空白、id 倒序、limit 收敛（<=0 取 30、>50 截 50）、
// 跨用户隔离与空结果非 nil；conv.user_id 是平台买家标识，绝不参与归属过滤。
func TestResaleManagedBuyerMessages(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是当前测试的请求上下文。
	ctx := context.Background()
	// repo 是被测托管降价仓储。
	repo := s.ResaleManagedReprice
	// userA 是拥有 55 条买家消息账号的主测用户主键。
	userA := seedResaleUser(t, s, "managed-msg-a")
	// userB 是用于跨用户隔离断言的第二用户主键。
	userB := seedResaleUser(t, s, "managed-msg-b")
	managedSeedCookie(t, s, userA, "acc-msg-a")
	managedSeedCookie(t, s, userB, "acc-msg-b")

	// i 是当前批量写入的买家消息序号；conv.user_id 一律填平台买家标识（与本地用户主键无关），证明归属过滤不走该列。
	for i := 1; i <= 55; i++ {
		// err 保存第 i 条买家消息的插入错误。
		if _, err := s.DB.Exec(
			`INSERT INTO ai_conversations (cookie_id,chat_id,user_id,item_id,role,content) VALUES (?,?,?,?,?,?)`,
			"acc-msg-a", "chat-1", "platform-buyer-999", "item-1", "user", fmt.Sprintf("msg-%02d", i)); err != nil {
			t.Fatalf("插入买家消息 %d: %v", i, err)
		}
	}
	// noiseRows 是必须被过滤掉的干扰会话行：助手回复、空串、纯空白、其他商品与他人账号的消息。
	noiseRows := []struct {
		// cookieID 是干扰行所属账号标识。
		cookieID string
		// itemID 是干扰行所属商品标识。
		itemID string
		// role 是干扰行会话角色。
		role string
		// content 是干扰行消息正文。
		content string
	}{
		{"acc-msg-a", "item-1", "assistant", "assistant-should-not-appear"},
		{"acc-msg-a", "item-1", "user", ""},
		{"acc-msg-a", "item-1", "user", "   "},
		{"acc-msg-a", "item-2", "user", "other-item-should-not-appear"},
		{"acc-msg-b", "item-1", "user", "other-user-should-not-appear"},
	}
	// noise 是当前待插入的干扰会话行。
	for _, noise := range noiseRows {
		// err 保存干扰行插入错误。
		if _, err := s.DB.Exec(
			`INSERT INTO ai_conversations (cookie_id,chat_id,user_id,item_id,role,content) VALUES (?,?,?,?,?,?)`,
			noise.cookieID, "chat-1", "platform-buyer-999", noise.itemID, noise.role, noise.content); err != nil {
			t.Fatalf("插入干扰会话行: %v", err)
		}
	}

	// defaultMsgs、defaultErr 保存 limit<=0 的消息列表与错误；应默认 30 条且新→旧。
	defaultMsgs, defaultErr := repo.ListBuyerMessages(ctx, userA, "acc-msg-a", "item-1", 0)
	if defaultErr != nil {
		t.Fatalf("默认 limit 消息列表: %v", defaultErr)
	}
	if len(defaultMsgs) != 30 || defaultMsgs[0] != "msg-55" || defaultMsgs[29] != "msg-26" {
		t.Fatalf("默认应返回最新 30 条（msg-55..msg-26）: %v", defaultMsgs)
	}
	// idx 是当前核对倒序的消息下标；序号必须严格递减。
	for idx := 1; idx < len(defaultMsgs); idx++ {
		if defaultMsgs[idx] >= defaultMsgs[idx-1] {
			t.Fatalf("消息必须按 id 倒序: idx=%d prev=%q cur=%q", idx, defaultMsgs[idx-1], defaultMsgs[idx])
		}
	}

	// cappedMsgs、cappedErr 保存超大 limit 的消息列表与错误；应截断到 50。
	cappedMsgs, cappedErr := repo.ListBuyerMessages(ctx, userA, "acc-msg-a", "item-1", 999)
	if cappedErr != nil || len(cappedMsgs) != 50 || cappedMsgs[0] != "msg-55" {
		t.Fatalf("limit>50 应截断到 50: len=%d err=%v", len(cappedMsgs), cappedErr)
	}
	// smallMsgs、smallErr 保存显式小 limit 的消息列表与错误。
	smallMsgs, smallErr := repo.ListBuyerMessages(ctx, userA, "acc-msg-a", "item-1", 3)
	if smallErr != nil || len(smallMsgs) != 3 || smallMsgs[0] != "msg-55" || smallMsgs[1] != "msg-54" || smallMsgs[2] != "msg-53" {
		t.Fatalf("limit=3 应返回最新 3 条: %v err=%v", smallMsgs, smallErr)
	}
	// msg 是当前核对内容合法性的消息正文；不得混入助手/空白/其他商品/他人消息。
	for _, msg := range cappedMsgs {
		if !strings.HasPrefix(msg, "msg-") {
			t.Fatalf("混入干扰消息: %q", msg)
		}
	}

	// foreignMsgs、foreignErr 保存用户 B 查询用户 A 账号消息的结果；必须非 nil 空切片。
	foreignMsgs, foreignErr := repo.ListBuyerMessages(ctx, userB, "acc-msg-a", "item-1", 0)
	if foreignErr != nil || foreignMsgs == nil || len(foreignMsgs) != 0 {
		t.Fatalf("跨用户消息应为非 nil 空切片: %#v err=%v", foreignMsgs, foreignErr)
	}
	// ownBMsgs、ownBErr 保存用户 B 查询自己账号消息的结果；只应看到自己的 1 条。
	ownBMsgs, ownBErr := repo.ListBuyerMessages(ctx, userB, "acc-msg-b", "item-1", 0)
	if ownBErr != nil || len(ownBMsgs) != 1 || ownBMsgs[0] != "other-user-should-not-appear" {
		t.Fatalf("用户 B 应只看到自己的消息: %v err=%v", ownBMsgs, ownBErr)
	}
	// emptyMsgs、emptyErr 保存无消息商品的结果；必须非 nil 空切片。
	emptyMsgs, emptyErr := repo.ListBuyerMessages(ctx, userA, "acc-msg-a", "item-none", 0)
	if emptyErr != nil || emptyMsgs == nil || len(emptyMsgs) != 0 {
		t.Fatalf("无消息应为非 nil 空切片: %#v err=%v", emptyMsgs, emptyErr)
	}
}

// TestResaleManagedCopyFacts 验证换题事实只读查询：归属校验 ErrNotFound、NULL 归一空串、无行空串不报错、
// synced_context 正常返回，且人工私有区哨兵绝不出现在任何返回字段。
func TestResaleManagedCopyFacts(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是当前测试的请求上下文。
	ctx := context.Background()
	// repo 是被测托管降价仓储。
	repo := s.ResaleManagedReprice
	// userID 是换题事实账号的归属用户主键。
	userID := seedResaleUser(t, s, "managed-copy")
	// otherUserID 是用于跨用户隔离断言的第二用户主键。
	otherUserID := seedResaleUser(t, s, "managed-copy-other")
	managedSeedCookie(t, s, userID, "acc-copy")

	// nullInfoErr 保存标题描述为 NULL 的商品行插入错误。
	if _, nullInfoErr := s.DB.Exec(
		`INSERT INTO item_info (cookie_id,item_id,item_title,item_description) VALUES ('acc-copy','item-null',NULL,NULL)`); nullInfoErr != nil {
		t.Fatalf("插入 NULL 标题商品: %v", nullInfoErr)
	}
	// aiErr 保存 AI 设置行插入错误；item_context 写入哨兵，synced_context 写入可披露事实。
	if _, aiErr := s.DB.Exec(
		`INSERT INTO item_ai_settings (cookie_id,item_id,item_context,synced_context) VALUES ('acc-copy','item-null','PRIVATE_ITEM_CONTEXT_SECRET','系统同步的可披露事实')`); aiErr != nil {
		t.Fatalf("插入 AI 设置: %v", aiErr)
	}

	// nullTitle、nullDesc、nullSynced、nullQueryErr 保存 NULL 归一形态的四元返回；哨兵不得出现在任何字段。
	nullTitle, nullDesc, nullSynced, nullQueryErr := repo.GetCopyFacts(ctx, userID, "acc-copy", "item-null")
	if nullQueryErr != nil || nullTitle != "" || nullDesc != "" || nullSynced != "系统同步的可披露事实" {
		t.Fatalf("NULL 归一形态不符: title=%q desc=%q synced=%q err=%v", nullTitle, nullDesc, nullSynced, nullQueryErr)
	}
	// field 是当前核对哨兵泄漏的返回字段值。
	for _, field := range []string{nullTitle, nullDesc, nullSynced} {
		if strings.Contains(field, "PRIVATE_ITEM_CONTEXT_SECRET") {
			t.Fatalf("人工私有区哨兵泄漏进返回字段: %q", field)
		}
	}

	// filledInfoErr 保存标题描述齐全的商品行插入错误。
	if _, filledInfoErr := s.DB.Exec(
		`INSERT INTO item_info (cookie_id,item_id,item_title,item_description) VALUES ('acc-copy','item-full','二手显示器','屏幕无划痕')`); filledInfoErr != nil {
		t.Fatalf("插入完整标题商品: %v", filledInfoErr)
	}
	// fullTitle、fullDesc、fullSynced、fullQueryErr 保存完整形态的四元返回；无 AI 设置行时 synced 归空串。
	fullTitle, fullDesc, fullSynced, fullQueryErr := repo.GetCopyFacts(ctx, userID, "acc-copy", "item-full")
	if fullQueryErr != nil || fullTitle != "二手显示器" || fullDesc != "屏幕无划痕" || fullSynced != "" {
		t.Fatalf("完整形态不符: title=%q desc=%q synced=%q err=%v", fullTitle, fullDesc, fullSynced, fullQueryErr)
	}
	// ghostTitle、ghostDesc、ghostSynced、ghostQueryErr 保存两表都无行形态的四元返回；必须全空串且不报错。
	ghostTitle, ghostDesc, ghostSynced, ghostQueryErr := repo.GetCopyFacts(ctx, userID, "acc-copy", "item-ghost")
	if ghostQueryErr != nil || ghostTitle != "" || ghostDesc != "" || ghostSynced != "" {
		t.Fatalf("无行形态应全空串: title=%q desc=%q synced=%q err=%v", ghostTitle, ghostDesc, ghostSynced, ghostQueryErr)
	}
	// foreignErr 保存跨用户查询的错误；必须 ErrNotFound。
	if _, _, _, foreignErr := repo.GetCopyFacts(ctx, otherUserID, "acc-copy", "item-null"); foreignErr != ErrNotFound {
		t.Fatalf("跨用户查询应返回 ErrNotFound: %v", foreignErr)
	}
	// missingErr 保存账号不存在的查询错误；必须 ErrNotFound。
	if _, _, _, missingErr := repo.GetCopyFacts(ctx, userID, "acc-not-exist", "item-null"); missingErr != ErrNotFound {
		t.Fatalf("账号不存在应返回 ErrNotFound: %v", missingErr)
	}
}

// TestResaleManagedSourceGuardNoPrivateColumns 是源码级守护：解析生产文件的全部字符串字面量，
// 断言任何 SQL 都不引用人工私有区 item_context 列，且归属探针 SQL 不触碰 cookies.value 密文列。
// 注释里提到列名不算违规（注释不是字符串字面量），只有真正进入 SQL 的列引用才会被拦截。
func TestResaleManagedSourceGuardNoPrivateColumns(t *testing.T) {
	// fileSet 是源码解析使用的位置信息集合。
	fileSet := token.NewFileSet()
	// file、parseErr 保存生产文件的语法树与解析错误；测试工作目录即包目录，相对路径可直接读取。
	file, parseErr := parser.ParseFile(fileSet, "resale_managed_reprice.go", nil, 0)
	if parseErr != nil {
		t.Fatalf("解析生产文件: %v", parseErr)
	}
	// inspect 遍历语法树节点：字符串字面量含 item_context 即判定私有区泄漏。
	inspect := func(node ast.Node) bool {
		// lit、isLit 保存当前节点断言出的字面量与断言结果。
		lit, isLit := node.(*ast.BasicLit)
		if isLit && lit.Kind == token.STRING && strings.Contains(lit.Value, "item_context") {
			t.Errorf("SQL 字符串字面量不得引用人工私有区列 item_context: %s", lit.Value)
		}
		return true
	}
	ast.Inspect(file, inspect)

	// decl 是当前核对的顶层声明；用于定位归属探针函数本体。
	for _, decl := range file.Decls {
		// fn、isFn 保存当前声明断言出的函数与断言结果。
		fn, isFn := decl.(*ast.FuncDecl)
		if !isFn || fn.Name.Name != "CookieOwnedByUser" {
			continue
		}
		// probeInspect 遍历归属探针函数体：任何字符串字面量引用 value 列都判定触碰密文。
		probeInspect := func(node ast.Node) bool {
			// lit、isLit 保存当前节点断言出的字面量与断言结果。
			lit, isLit := node.(*ast.BasicLit)
			if isLit && lit.Kind == token.STRING && strings.Contains(lit.Value, "value") {
				t.Errorf("归属探针 SQL 不得触碰 cookies.value 密文列: %s", lit.Value)
			}
			return true
		}
		ast.Inspect(fn.Body, probeInspect)
	}
}
