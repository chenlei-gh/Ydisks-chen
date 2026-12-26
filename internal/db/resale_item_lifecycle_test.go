package db

import (
	"context"
	"testing"

	"github.com/pressly/goose/v3"
)

// resaleItemLifecycleMigrationVersion 是第六批受控单品下架迁移（00072）的编号。
const resaleItemLifecycleMigrationVersion = 72

// TestResaleItemLifecycleMigrationUpDown 验证第六批迁移把下架时间列落地、可干净回滚并能重新升级到该版本。
// 本批只加一列 BIGINT NOT NULL DEFAULT 0，三方言语句完全一致；SQLite 下回滚必须真正删掉该列，
// 否则重新升级会因为列已存在而失败，从而掩盖迁移本身不可回滚的问题。
func TestResaleItemLifecycleMigrationUpDown(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// version、versionErr 保存当前迁移版本及读取错误；本测试只关心 00072 已应用，
	// 因此断言下限而不钉死等于，否则后续任何新增迁移都会让这条断言误报失败。
	version, versionErr := goose.GetDBVersion(s.DB)
	if versionErr != nil || version < resaleItemLifecycleMigrationVersion {
		t.Fatalf("迁移版本应不低于 %d: version=%d err=%v", resaleItemLifecycleMigrationVersion, version, versionErr)
	}
	if !columnExists(t, s.DB, "resale_drafts", "delisted_at_unix") {
		t.Fatal("列缺失: resale_drafts.delisted_at_unix")
	}

	// dialectErr 保存 Goose 方言设置错误；回滚与重新升级都通过 Goose 直接操作迁移目录。
	if dialectErr := goose.SetDialect("sqlite3"); dialectErr != nil {
		t.Fatalf("set goose dialect: %v", dialectErr)
	}
	goose.SetBaseFS(migrationsFS)
	// downErr 保存回滚到 00072 之前一个版本的错误。
	if downErr := goose.DownTo(s.DB, "migrations/sqlite", resaleItemLifecycleMigrationVersion-1); downErr != nil {
		t.Fatalf("down 00072: %v", downErr)
	}
	if columnExists(t, s.DB, "resale_drafts", "delisted_at_unix") {
		t.Fatal("回滚后下架时间列应被删除")
	}
	// 回滚不得连带删掉上架草稿表：下架时间只是既有表上的一列，表本身由 00068 建立。
	if !tableExists(t, s.DB, "resale_drafts") {
		t.Fatal("回滚 00072 不得删除上架草稿表")
	}

	// upErr 保存重新升级到 00072 的错误。
	if upErr := goose.UpTo(s.DB, "migrations/sqlite", resaleItemLifecycleMigrationVersion); upErr != nil {
		t.Fatalf("up 00072: %v", upErr)
	}
	if !columnExists(t, s.DB, "resale_drafts", "delisted_at_unix") {
		t.Fatal("重新升级后下架时间列应存在")
	}
}

// TestResaleDraftDelistedAtDefaultsToZero 验证未下架的草稿（包括迁移前建立的历史行形态）下架时间读成 0，
// 且不会因为列是新增列而读成 NULL 或报错。
// 0 的语义是「没有下架事实」而不是 1970 年，因此迁移必须给出 NOT NULL DEFAULT 0。
func TestResaleDraftDelistedAtDefaultsToZero(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是草稿归属用户。
	userID := seedResaleUser(t, s, "draft-delisted-zero")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// want 是未下架的草稿；sampleResaleDraft 不设置下架时间，因此写入值必须是零值。
	want := sampleResaleDraft(userID, purchaseID, 1700000100)
	// id、createErr 保存新草稿主键与写入失败原因。
	id, createErr := s.ResaleDrafts.Create(ctx, want)
	if createErr != nil || id <= 0 {
		t.Fatalf("Create: id=%d err=%v", id, createErr)
	}
	// got、getErr 保存读回的草稿与失败原因。
	got, getErr := s.ResaleDrafts.Get(ctx, userID, id)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if got.DelistedAtUnix != 0 {
		t.Fatalf("未下架的草稿下架时间必须为 0: %+v", *got)
	}
	if !resaleDraftEqual(*got, want, id) {
		t.Fatalf("读回值与写入值不一致:\n got=%+v\nwant=%+v", *got, want)
	}
}

// TestResaleDraftDelistedAtRoundTrip 验证下架时间随状态一起写入并逐值读回，且列表读取与单条读取口径一致。
func TestResaleDraftDelistedAtRoundTrip(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是草稿归属用户。
	userID := seedResaleUser(t, s, "draft-delisted-roundtrip")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// created 是先写入的草稿。
	created := sampleResaleDraft(userID, purchaseID, 1700000100)
	// id、createErr 保存新草稿主键与写入失败原因。
	id, createErr := s.ResaleDrafts.Create(ctx, created)
	if createErr != nil || id <= 0 {
		t.Fatalf("Create: id=%d err=%v", id, createErr)
	}

	// delisted 是标记为已下架并写入下架时间的草稿；下架时间必须与状态在同一行同时生效。
	delisted := created
	delisted.ID = id
	delisted.Status = "delisted"
	delisted.PublishedItemID = "item-9"
	delisted.PublishedItemURL = "https://example.test/item/9"
	delisted.DelistedAtUnix = 1700000400
	delisted.UpdatedAtUnix = 1700000400
	// updateErr 保存写入下架事实的失败原因。
	if updateErr := s.ResaleDrafts.Update(ctx, delisted); updateErr != nil {
		t.Fatalf("Update: %v", updateErr)
	}
	// got、getErr 保存读回的草稿与失败原因；整结构体相等才能证明下架时间逐值往返。
	got, getErr := s.ResaleDrafts.Get(ctx, userID, id)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if !resaleDraftEqual(*got, delisted, id) {
		t.Fatalf("下架后读回不符:\n got=%+v\nwant=%+v", *got, delisted)
	}
	// list、listErr 保存列表读取结果与失败原因；列表与单条读取必须读同一列，不能只在一处生效。
	list, listErr := s.ResaleDrafts.List(ctx, userID)
	if listErr != nil || len(list) != 1 {
		t.Fatalf("List: %+v err=%v", list, listErr)
	}
	if list[0].DelistedAtUnix != 1700000400 || list[0].Status != "delisted" {
		t.Fatalf("列表读取必须同样带出下架事实: %+v", list[0])
	}
}

// TestResaleDraftUpdateRequiresExplicitDelistedAt 验证下架时间不由仓储从库内继承：
// 整结构覆盖写回如果漏带下架时间，库内的下架事实会被静默清零且不报错。
// 继承责任在应用层（编辑草稿必须从已存在记录继承），本测试把这一契约钉在仓储层，
// 避免未来有人为了「省事」把 delisted_at_unix 改成库内继承而让下架历史无声消失。
func TestResaleDraftUpdateRequiresExplicitDelistedAt(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是草稿归属用户。
	userID := seedResaleUser(t, s, "draft-delisted-explicit")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// created 是先写入的草稿。
	created := sampleResaleDraft(userID, purchaseID, 1700000100)
	// id、createErr 保存新草稿主键与写入失败原因。
	id, createErr := s.ResaleDrafts.Create(ctx, created)
	if createErr != nil || id <= 0 {
		t.Fatalf("Create: id=%d err=%v", id, createErr)
	}
	// delisted 是写入下架事实的草稿。
	delisted := created
	delisted.ID = id
	delisted.Status = "delisted"
	delisted.DelistedAtUnix = 1700000400
	delisted.UpdatedAtUnix = 1700000400
	// updateErr 保存写入下架事实的失败原因。
	if updateErr := s.ResaleDrafts.Update(ctx, delisted); updateErr != nil {
		t.Fatalf("写入下架事实: %v", updateErr)
	}

	// stale 是刻意漏带下架时间的整结构写回；它必须真的把下架时间清零，
	// 从而证明仓储不做库内继承，继承责任确实落在应用层。
	stale := created
	stale.ID = id
	stale.Title = "改价后的标题"
	stale.UpdatedAtUnix = 1700000500
	// staleErr 保存漏带下架时间写回的失败原因；写回必须成功，否则清零行为无从观察。
	if staleErr := s.ResaleDrafts.Update(ctx, stale); staleErr != nil {
		t.Fatalf("漏带下架时间写回: %v", staleErr)
	}
	// got、gotErr 保存漏带写回后的草稿与读取失败原因。
	got, gotErr := s.ResaleDrafts.Get(ctx, userID, id)
	if gotErr != nil {
		t.Fatalf("Get: %v", gotErr)
	}
	if got.DelistedAtUnix != 0 {
		t.Fatalf("仓储不得从库内继承下架时间，漏带必须清零: %+v", *got)
	}
	if got.Title != "改价后的标题" || got.UpdatedAtUnix != 1700000500 {
		t.Fatalf("漏带写回自身必须生效: %+v", *got)
	}
}
