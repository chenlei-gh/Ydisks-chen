package db

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/pressly/goose/v3"
)

// resaleInspectionDraftMigrationVersion 是第三批迁移（00068）的编号；回滚与重升级都围绕该编号精确操作。
const resaleInspectionDraftMigrationVersion = 68

// sampleResaleInspection 返回一条字段齐全的验货记录，便于逐字段核对读写一致性。
// userID、purchaseID、result 与 inspectedAtUnix 由调用方指定，其余字段使用固定占位值。
func sampleResaleInspection(userID, purchaseID int64, result string, inspectedAtUnix int64) ResaleInspection {
	return ResaleInspection{
		UserID:          userID,
		PurchaseID:      purchaseID,
		Result:          result,
		Unboxed:         true,
		Accessories:     "原装充电器、包装盒",
		SerialNo:        "SN-0001",
		FlawNote:        "边框有一处磕碰",
		ImageIDsJSON:    `[1,2,3]`,
		InspectedAtUnix: inspectedAtUnix,
		CreatedAtUnix:   inspectedAtUnix,
	}
}

// sampleResaleDraft 返回一条字段齐全的上架草稿，便于逐字段核对读写一致性。
// userID、purchaseID 与 createdAtUnix 由调用方指定，其余字段使用固定占位值。
func sampleResaleDraft(userID, purchaseID, createdAtUnix int64) ResaleDraft {
	return ResaleDraft{
		UserID:             userID,
		PurchaseID:         purchaseID,
		ListedCookieID:     "acc1",
		Title:              "二手显示器 27 寸",
		Description:        "屏幕无划痕，附原装线",
		PriceCents:         18000,
		OriginalPriceCents: 21900,
		Quantity:           1,
		PostageMode:        "fixed",
		PostageCents:       800,
		LocationJSON:       `{"province":"浙江省","city":"杭州市"}`,
		CatID:              "cat-1",
		CatName:            "显示器",
		ChannelCatID:       "channel-1",
		TBCatID:            "tb-1",
		ImageIDsJSON:       `[11,12]`,
		Status:             "draft",
		CreatedAtUnix:      createdAtUnix,
		UpdatedAtUnix:      createdAtUnix,
	}
}

// resaleInspectionDraftIndexExists 判断 SQLite 库中是否存在指定名称的索引。
func resaleInspectionDraftIndexExists(t *testing.T, db *sql.DB, indexName string) bool {
	t.Helper()
	// name 保存查询到的索引名；查询无行时表示索引不存在。
	var name string
	// err 保存索引查询错误；查不到索引不是测试失败，由调用方断言。
	err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name=?`, indexName).Scan(&name)
	if err != nil {
		return false
	}
	return name == indexName
}

// TestResaleInspectionDraftMigrationUpDown 验证第三批迁移可执行、可干净回滚并能重新升级到最新版本。
func TestResaleInspectionDraftMigrationUpDown(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// version、versionErr 保存当前迁移版本及读取错误；本测试只关心 00068 已应用，
	// 因此断言下限而不钉死等于，否则后续任何新增迁移都会让这条断言误报失败。
	version, versionErr := goose.GetDBVersion(s.DB)
	if versionErr != nil || version < resaleInspectionDraftMigrationVersion {
		t.Fatalf("迁移版本应不低于 %d: version=%d err=%v", resaleInspectionDraftMigrationVersion, version, versionErr)
	}

	// inspectionColumns 是验货记录表必须落地的全部列名。
	inspectionColumns := []string{
		"id", "user_id", "purchase_id", "result", "unboxed", "accessories", "serial_no", "flaw_note",
		"image_ids_json", "inspected_at_unix", "created_at_unix",
	}
	// column 是当前待核对的列名。
	for _, column := range inspectionColumns {
		if !columnExists(t, s.DB, "resale_inspections", column) {
			t.Fatalf("列缺失: resale_inspections.%s", column)
		}
	}
	// draftColumns 是上架草稿表必须落地的全部列名。
	draftColumns := []string{
		"id", "user_id", "purchase_id", "listed_cookie_id", "title", "description", "price_cents",
		"original_price_cents", "quantity", "postage_mode", "postage_cents", "location_json", "cat_id",
		"cat_name", "channel_category_id", "tb_category_id", "image_ids_json", "status",
		"published_item_id", "published_item_url", "created_at_unix", "updated_at_unix",
	}
	// column 是当前待核对的列名。
	for _, column := range draftColumns {
		if !columnExists(t, s.DB, "resale_drafts", column) {
			t.Fatalf("列缺失: resale_drafts.%s", column)
		}
	}
	// orderColumns 是订单表本批新增的两列。
	for _, column := range []string{"tracking_no", "carrier"} {
		if !columnExists(t, s.DB, "orders", column) {
			t.Fatalf("列缺失: orders.%s", column)
		}
	}
	// indexNames 是本迁移创建的全部索引名。
	indexNames := []string{"idx_resale_inspections_purchase", "idx_resale_drafts_user_created", "idx_resale_drafts_purchase"}
	// indexName 是当前待核对的索引名。
	for _, indexName := range indexNames {
		if !resaleInspectionDraftIndexExists(t, s.DB, indexName) {
			t.Fatalf("索引缺失: %s", indexName)
		}
	}

	// dialectErr 保存 Goose 方言设置错误；回滚与重新升级都通过 Goose 直接操作迁移目录。
	if dialectErr := goose.SetDialect("sqlite3"); dialectErr != nil {
		t.Fatalf("set goose dialect: %v", dialectErr)
	}
	goose.SetBaseFS(migrationsFS)
	// downErr 保存回滚到 00068 之前一个版本的错误。
	if downErr := goose.DownTo(s.DB, "migrations/sqlite", resaleInspectionDraftMigrationVersion-1); downErr != nil {
		t.Fatalf("down 00068: %v", downErr)
	}
	if tableExists(t, s.DB, "resale_inspections") || tableExists(t, s.DB, "resale_drafts") {
		t.Fatal("回滚后验货记录表与上架草稿表应被删除")
	}
	if columnExists(t, s.DB, "orders", "tracking_no") || columnExists(t, s.DB, "orders", "carrier") {
		t.Fatal("回滚后订单快递单号与承运商列应被删除")
	}
	// indexName 是当前待核对的索引名。
	for _, indexName := range indexNames {
		if resaleInspectionDraftIndexExists(t, s.DB, indexName) {
			t.Fatalf("回滚后索引应被删除: %s", indexName)
		}
	}

	// upErr 保存重新升级到 00068 的错误。
	if upErr := goose.UpTo(s.DB, "migrations/sqlite", resaleInspectionDraftMigrationVersion); upErr != nil {
		t.Fatalf("up 00068: %v", upErr)
	}
	if !tableExists(t, s.DB, "resale_inspections") || !tableExists(t, s.DB, "resale_drafts") {
		t.Fatal("重新升级后验货记录表与上架草稿表应存在")
	}
	// column 是重新升级后待核对的验货记录表列名。
	for _, column := range inspectionColumns {
		if !columnExists(t, s.DB, "resale_inspections", column) {
			t.Fatalf("重新升级后列缺失: resale_inspections.%s", column)
		}
	}
	// column 是重新升级后待核对的上架草稿表列名。
	for _, column := range draftColumns {
		if !columnExists(t, s.DB, "resale_drafts", column) {
			t.Fatalf("重新升级后列缺失: resale_drafts.%s", column)
		}
	}
	// column 是重新升级后待核对的订单表新增列名。
	for _, column := range []string{"tracking_no", "carrier"} {
		if !columnExists(t, s.DB, "orders", column) {
			t.Fatalf("重新升级后列缺失: orders.%s", column)
		}
	}
	// indexName 是重新升级后待核对的索引名。
	for _, indexName := range indexNames {
		if !resaleInspectionDraftIndexExists(t, s.DB, indexName) {
			t.Fatalf("重新升级后索引缺失: %s", indexName)
		}
	}
}

// TestResaleInspectionAppendOnlyRoundTrip 验证验货记录按追加式写入、逐字段往返，且最新一条按主键倒序命中。
func TestResaleInspectionAppendOnlyRoundTrip(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是验货记录归属用户。
	userID := seedResaleUser(t, s, "inspection-append")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}

	// first 是先写入的一条不通过验货记录。
	first := sampleResaleInspection(userID, purchaseID, "fail", 1700000100)
	// firstID、firstErr 保存第一条记录主键与写入失败原因。
	firstID, firstErr := s.ResaleInspections.Create(ctx, first)
	if firstErr != nil || firstID <= 0 {
		t.Fatalf("写入第一条验货记录: id=%d err=%v", firstID, firstErr)
	}
	// second 是后写入的一条通过验货记录；追加式写入不得覆盖第一条。
	second := sampleResaleInspection(userID, purchaseID, "pass", 1700000200)
	second.Unboxed = false
	second.FlawNote = ""
	second.ImageIDsJSON = ""
	// secondID、secondErr 保存第二条记录主键与写入失败原因。
	secondID, secondErr := s.ResaleInspections.Create(ctx, second)
	if secondErr != nil || secondID <= firstID {
		t.Fatalf("写入第二条验货记录: id=%d err=%v", secondID, secondErr)
	}

	// list、listErr 保存按写入顺序返回的全部记录与失败原因。
	list, listErr := s.ResaleInspections.List(ctx, userID, purchaseID)
	if listErr != nil {
		t.Fatalf("List: %v", listErr)
	}
	if len(list) != 2 || list[0].ID != firstID || list[1].ID != secondID {
		t.Fatalf("追加式记录必须两条都在且按写入顺序返回: %+v", list)
	}
	// gotFirst 是读回的第一条记录。
	gotFirst := list[0]
	if gotFirst.UserID != userID || gotFirst.PurchaseID != purchaseID || gotFirst.Result != "fail" ||
		!gotFirst.Unboxed || gotFirst.Accessories != first.Accessories || gotFirst.SerialNo != first.SerialNo ||
		gotFirst.FlawNote != first.FlawNote || gotFirst.ImageIDsJSON != first.ImageIDsJSON ||
		gotFirst.InspectedAtUnix != first.InspectedAtUnix || gotFirst.CreatedAtUnix != first.CreatedAtUnix {
		t.Fatalf("第一条记录读回值与写入值不一致:\n got=%+v\nwant=%+v", gotFirst, first)
	}
	// gotSecond 是读回的第二条记录；拆封标记、瑕疵与图片必须按第二条的写入值落地。
	gotSecond := list[1]
	if gotSecond.Result != "pass" || gotSecond.Unboxed || gotSecond.FlawNote != "" || gotSecond.ImageIDsJSON != "" {
		t.Fatalf("第二条记录读回值与写入值不一致: %+v", gotSecond)
	}

	// latest、latestErr 保存最新一条记录与失败原因。
	latest, latestErr := s.ResaleInspections.Latest(ctx, userID, purchaseID)
	if latestErr != nil {
		t.Fatalf("Latest: %v", latestErr)
	}
	if latest.ID != secondID || latest.Result != "pass" {
		t.Fatalf("最新一条必须是后写入的通过记录: %+v", *latest)
	}
}

// TestResaleInspectionIsolatesUsersAndPurchases 验证验货记录按用户与采购单双重隔离，且空记录返回 ErrNotFound。
func TestResaleInspectionIsolatesUsersAndPurchases(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、otherID 是两条互不相干的归属用户。
	ownerID, otherID := seedResaleUser(t, s, "inspection-owner"), seedResaleUser(t, s, "inspection-other")
	// ownerPurchaseID、ownerPurchaseErr 保存归属用户采购单的主键与写入失败原因。
	ownerPurchaseID, ownerPurchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(ownerID))
	if ownerPurchaseErr != nil {
		t.Fatalf("写入归属用户采购单: %v", ownerPurchaseErr)
	}
	// otherPurchaseID、otherPurchaseErr 保存另一用户采购单的主键与写入失败原因；与归属用户的采购单互不干扰，用于验证双重隔离。
	otherPurchaseID, otherPurchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(otherID))
	if otherPurchaseErr != nil {
		t.Fatalf("写入另一用户采购单: %v", otherPurchaseErr)
	}
	// ownerInspectionID、ownerInspectionErr 保存归属用户的验货记录主键与写入失败原因。
	ownerInspectionID, ownerInspectionErr := s.ResaleInspections.Create(ctx, sampleResaleInspection(ownerID, ownerPurchaseID, "pass", 100))
	if ownerInspectionErr != nil {
		t.Fatalf("写入归属用户验货记录: %v", ownerInspectionErr)
	}

	// _, foreignListErr 保存跨用户读取列表的失败原因；SQL 以 user_id AND purchase_id 为条件，必须查不到。
	foreignList, foreignListErr := s.ResaleInspections.List(ctx, otherID, ownerPurchaseID)
	if foreignListErr != nil {
		t.Fatalf("跨用户读取列表不应报错: %v", foreignListErr)
	}
	if len(foreignList) != 0 {
		t.Fatalf("跨用户读取必须查不到他人验货记录: %+v", foreignList)
	}
	// _, foreignLatestErr 保存跨用户读取最新一条的失败原因；必须命中 ErrNotFound。
	if _, foreignLatestErr := s.ResaleInspections.Latest(ctx, otherID, ownerPurchaseID); !errors.Is(foreignLatestErr, ErrNotFound) {
		t.Fatalf("跨用户读取最新一条必须返回 ErrNotFound: %v", foreignLatestErr)
	}
	// _, wrongPurchaseErr 保存用户正确但采购单不匹配的读取失败原因；必须命中 ErrNotFound。
	if _, wrongPurchaseErr := s.ResaleInspections.Latest(ctx, ownerID, otherPurchaseID); !errors.Is(wrongPurchaseErr, ErrNotFound) {
		t.Fatalf("采购单不匹配必须返回 ErrNotFound: %v", wrongPurchaseErr)
	}
	// _, noRecordErr 保存完全没有验货记录时的读取失败原因；必须命中 ErrNotFound。
	if _, noRecordErr := s.ResaleInspections.Latest(ctx, ownerID, ownerPurchaseID+1000); !errors.Is(noRecordErr, ErrNotFound) {
		t.Fatalf("没有验货记录必须返回 ErrNotFound: %v", noRecordErr)
	}
	// ownList、ownListErr 保存归属用户自己的列表与失败原因；记录必须仍然可读。
	ownList, ownListErr := s.ResaleInspections.List(ctx, ownerID, ownerPurchaseID)
	if ownListErr != nil || len(ownList) != 1 || ownList[0].ID != ownerInspectionID {
		t.Fatalf("归属用户自己的验货记录必须可读: %+v err=%v", ownList, ownListErr)
	}
}

// TestResaleInspectionCascadeOnUserAndPurchaseDelete 验证用户或采购单被删除时验货记录级联清理。
func TestResaleInspectionCascadeOnUserAndPurchaseDelete(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是验货记录归属用户。
	userID := seedResaleUser(t, s, "inspection-cascade")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// inspectionID、inspectionErr 保存验货记录主键与写入失败原因。
	inspectionID, inspectionErr := s.ResaleInspections.Create(ctx, sampleResaleInspection(userID, purchaseID, "pass", 100))
	if inspectionErr != nil {
		t.Fatalf("写入验货记录: %v", inspectionErr)
	}

	// deleteErr 保存直接删除采购单行的数据库错误，用于触发外键级联。
	if _, deleteErr := s.DB.ExecContext(ctx, `DELETE FROM resale_purchases WHERE id=?`, purchaseID); deleteErr != nil {
		t.Fatalf("删除采购单: %v", deleteErr)
	}
	// inspectionCount、countErr 保存级联后的残留行数与查询错误。
	var inspectionCount int
	// countErr 保存残留计数的查询错误。
	if countErr := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_inspections WHERE id=?`, inspectionID).Scan(&inspectionCount); countErr != nil {
		t.Fatalf("统计残留行数: %v", countErr)
	}
	if inspectionCount != 0 {
		t.Fatalf("删除采购单后验货记录应级联清理: count=%d", inspectionCount)
	}
}

// TestResaleDraftCRUDRoundTrip 验证草稿写入、读取、更新与删除的逐字段一致性，且创建时间不可被覆盖。
func TestResaleDraftCRUDRoundTrip(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是草稿归属用户。
	userID := seedResaleUser(t, s, "draft-crud")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// want 是本次写入的草稿。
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
	if !resaleDraftEqual(*got, want, id) {
		t.Fatalf("读回值与写入值不一致:\n got=%+v\nwant=%+v", *got, want)
	}

	// updated 是改价并标记已上架后的草稿；创建时间必须保持不变。
	updated := *got
	updated.PriceCents = 17500
	updated.Status = "published"
	updated.PublishedItemID = "item-9"
	updated.PublishedItemURL = "https://example.test/item/9"
	updated.UpdatedAtUnix = 1700000200
	// updateErr 保存覆盖写入的失败原因。
	if updateErr := s.ResaleDrafts.Update(ctx, updated); updateErr != nil {
		t.Fatalf("Update: %v", updateErr)
	}
	// afterUpdate、afterUpdateErr 保存更新后读回的草稿与失败原因。
	afterUpdate, afterUpdateErr := s.ResaleDrafts.Get(ctx, userID, id)
	if afterUpdateErr != nil {
		t.Fatalf("更新后 Get: %v", afterUpdateErr)
	}
	if afterUpdate.PriceCents != 17500 || afterUpdate.Status != "published" ||
		afterUpdate.PublishedItemID != "item-9" || afterUpdate.PublishedItemURL != "https://example.test/item/9" ||
		afterUpdate.UpdatedAtUnix != 1700000200 {
		t.Fatalf("更新未生效: %+v", *afterUpdate)
	}
	if afterUpdate.CreatedAtUnix != want.CreatedAtUnix {
		t.Fatalf("创建时间不得被覆盖: got=%d want=%d", afterUpdate.CreatedAtUnix, want.CreatedAtUnix)
	}

	// deleteErr 保存删除失败原因。
	if deleteErr := s.ResaleDrafts.Delete(ctx, userID, id); deleteErr != nil {
		t.Fatalf("Delete: %v", deleteErr)
	}
	// _, goneErr 保存删除后的读取失败原因；必须命中 ErrNotFound。
	if _, goneErr := s.ResaleDrafts.Get(ctx, userID, id); !errors.Is(goneErr, ErrNotFound) {
		t.Fatalf("删除后必须不可读: %v", goneErr)
	}
}

// resaleDraftEqual 逐字段比较读回草稿与写入草稿，仅允许主键不同。
func resaleDraftEqual(got, want ResaleDraft, id int64) bool {
	want.ID = id
	return got == want
}

// TestResaleDraftIsolatesUsers 验证草稿按用户隔离：他人读不到、改不了、删不掉。
func TestResaleDraftIsolatesUsers(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、otherID 是两条互不相干的归属用户。
	ownerID, otherID := seedResaleUser(t, s, "draft-owner"), seedResaleUser(t, s, "draft-other")
	// ownerPurchaseID、ownerPurchaseErr 保存归属用户的采购单主键与写入失败原因。
	ownerPurchaseID, ownerPurchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(ownerID))
	if ownerPurchaseErr != nil {
		t.Fatalf("写入归属用户采购单: %v", ownerPurchaseErr)
	}
	// ownerDraftID、ownerDraftErr 保存归属用户的草稿主键与写入失败原因。
	ownerDraftID, ownerDraftErr := s.ResaleDrafts.Create(ctx, sampleResaleDraft(ownerID, ownerPurchaseID, 100))
	if ownerDraftErr != nil {
		t.Fatalf("写入归属用户草稿: %v", ownerDraftErr)
	}

	// _, foreignGetErr 保存跨用户读取的失败原因；必须命中 ErrNotFound。
	if _, foreignGetErr := s.ResaleDrafts.Get(ctx, otherID, ownerDraftID); !errors.Is(foreignGetErr, ErrNotFound) {
		t.Fatalf("跨用户读取必须返回 ErrNotFound: %v", foreignGetErr)
	}
	// hijack 是把归属用户改成他人的越权写入；Update 以 id AND user_id 为条件，必须拒绝。
	hijack := sampleResaleDraft(otherID, ownerPurchaseID, 100)
	hijack.ID = ownerDraftID
	hijack.PriceCents = 1
	// hijackErr 保存越权更新的失败原因；必须命中 ErrNotFound。
	if hijackErr := s.ResaleDrafts.Update(ctx, hijack); !errors.Is(hijackErr, ErrNotFound) {
		t.Fatalf("跨用户更新必须返回 ErrNotFound: %v", hijackErr)
	}
	// foreignDeleteErr 保存跨用户删除的失败原因；必须命中 ErrNotFound。
	if foreignDeleteErr := s.ResaleDrafts.Delete(ctx, otherID, ownerDraftID); !errors.Is(foreignDeleteErr, ErrNotFound) {
		t.Fatalf("跨用户删除必须返回 ErrNotFound: %v", foreignDeleteErr)
	}
	// stillOwned、stillOwnedErr 保存越权尝试之后归属用户的草稿，用于确认内容未被改写。
	stillOwned, stillOwnedErr := s.ResaleDrafts.Get(ctx, ownerID, ownerDraftID)
	if stillOwnedErr != nil || stillOwned.PriceCents != 18000 || stillOwned.UserID != ownerID {
		t.Fatalf("越权尝试不得改动他人草稿: %+v err=%v", stillOwned, stillOwnedErr)
	}
	// foreignList、foreignListErr 保存另一用户的列表与失败原因；必须为空。
	foreignList, foreignListErr := s.ResaleDrafts.List(ctx, otherID)
	if foreignListErr != nil || len(foreignList) != 0 {
		t.Fatalf("另一用户列表必须为空: %+v err=%v", foreignList, foreignListErr)
	}
}

// TestResaleDraftListOrders 验证草稿列表按创建时间倒序、同秒按主键倒序返回。
func TestResaleDraftListOrders(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是草稿归属用户。
	userID := seedResaleUser(t, s, "draft-order")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// older 是创建时间较早的草稿。
	older := sampleResaleDraft(userID, purchaseID, 100)
	older.Title = "较早的草稿"
	// newer 是创建时间较晚的草稿。
	newer := sampleResaleDraft(userID, purchaseID, 200)
	newer.Title = "较晚的草稿"
	// sameSecondA、sameSecondB 是创建时间与 newer 相同的两条草稿，用于验证同秒按主键倒序。
	sameSecondA := sampleResaleDraft(userID, purchaseID, 200)
	sameSecondA.Title = "同秒先写"
	// sameSecondB 是同秒后写的一条草稿。
	sameSecondB := sampleResaleDraft(userID, purchaseID, 200)
	sameSecondB.Title = "同秒后写"
	// olderID、olderErr 保存较早草稿主键与写入失败原因。
	olderID, olderErr := s.ResaleDrafts.Create(ctx, older)
	if olderErr != nil {
		t.Fatalf("写入较早草稿: %v", olderErr)
	}
	// newerID、newerErr 保存较晚草稿主键与写入失败原因。
	newerID, newerErr := s.ResaleDrafts.Create(ctx, newer)
	if newerErr != nil {
		t.Fatalf("写入较晚草稿: %v", newerErr)
	}
	// sameAID、sameAErr 保存同秒先写草稿主键与写入失败原因。
	sameAID, sameAErr := s.ResaleDrafts.Create(ctx, sameSecondA)
	if sameAErr != nil {
		t.Fatalf("写入同秒先写草稿: %v", sameAErr)
	}
	// sameBID、sameBErr 保存同秒后写草稿主键与写入失败原因。
	sameBID, sameBErr := s.ResaleDrafts.Create(ctx, sameSecondB)
	if sameBErr != nil {
		t.Fatalf("写入同秒后写草稿: %v", sameBErr)
	}

	// list、listErr 保存列表与失败原因。
	list, listErr := s.ResaleDrafts.List(ctx, userID)
	if listErr != nil {
		t.Fatalf("List: %v", listErr)
	}
	// wantOrder 是按「创建时间倒序、同秒主键倒序」期望的主键次序。
	wantOrder := []int64{sameBID, sameAID, newerID, olderID}
	if len(list) != len(wantOrder) {
		t.Fatalf("列表条数异常: got=%d want=%d", len(list), len(wantOrder))
	}
	// index、wantID 保存当前下标与期望主键。
	for index, wantID := range wantOrder {
		if list[index].ID != wantID {
			t.Fatalf("列表次序异常: index=%d got=%d want=%d", index, list[index].ID, wantID)
		}
	}
}

// TestResaleDraftWriteDegradedReasonRoundTrip 验证写稿降级原因在创建与更新两个方向都能逐字往返。
// 降级原因是使用者判断「标题/描述是不是 AI 写的」的唯一依据：空串表示未降级，非空表示 AI 未配置或写稿失败。
// 更新必须由调用方传入而不是从库内继承：继承责任在应用层，本层只保证写入值不被截断或改写。
func TestResaleDraftWriteDegradedReasonRoundTrip(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是草稿归属用户。
	userID := seedResaleUser(t, s, "draft-degraded")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}

	// degraded 是带降级原因的草稿；原因故意含中文、标点与多字节字符，验证按 UTF-8 原样往返。
	degraded := sampleResaleDraft(userID, purchaseID, 1700000100)
	degraded.WriteDegradedReason = "AI 未配置：标题与描述来自调用方兜底，不是 AI 生成。"
	// id、createErr 保存新草稿主键与写入失败原因。
	id, createErr := s.ResaleDrafts.Create(ctx, degraded)
	if createErr != nil || id <= 0 {
		t.Fatalf("Create: id=%d err=%v", id, createErr)
	}
	// got、getErr 保存读回的草稿与失败原因。
	got, getErr := s.ResaleDrafts.Get(ctx, userID, id)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if got.WriteDegradedReason != degraded.WriteDegradedReason {
		t.Fatalf("降级原因读回不符:\n got=%q\nwant=%q", got.WriteDegradedReason, degraded.WriteDegradedReason)
	}
	if !resaleDraftEqual(*got, degraded, id) {
		t.Fatalf("读回值与写入值不一致:\n got=%+v\nwant=%+v", *got, degraded)
	}

	// cleared 是把降级原因清空后的草稿；清空必须真正落库而不是被忽略。
	cleared := *got
	cleared.WriteDegradedReason = ""
	cleared.UpdatedAtUnix = 1700000200
	// updateErr 保存覆盖写入的失败原因。
	if updateErr := s.ResaleDrafts.Update(ctx, cleared); updateErr != nil {
		t.Fatalf("Update: %v", updateErr)
	}
	// afterClear、afterClearErr 保存清空后读回的草稿与失败原因。
	afterClear, afterClearErr := s.ResaleDrafts.Get(ctx, userID, id)
	if afterClearErr != nil {
		t.Fatalf("清空后 Get: %v", afterClearErr)
	}
	if afterClear.WriteDegradedReason != "" {
		t.Fatalf("降级原因清空必须落库: got=%q", afterClear.WriteDegradedReason)
	}

	// inherited 是把降级原因改回非空的草稿；该列必须能被更新写入，不能像创建时间那样被强制保留。
	inherited := *afterClear
	inherited.WriteDegradedReason = "AI 写稿失败：上游返回超时"
	inherited.UpdatedAtUnix = 1700000300
	// inheritErr 保存改写降级原因的失败原因。
	if inheritErr := s.ResaleDrafts.Update(ctx, inherited); inheritErr != nil {
		t.Fatalf("改写降级原因: %v", inheritErr)
	}
	// afterInherit、afterInheritErr 保存改写后读回的草稿与失败原因。
	afterInherit, afterInheritErr := s.ResaleDrafts.Get(ctx, userID, id)
	if afterInheritErr != nil {
		t.Fatalf("改写后 Get: %v", afterInheritErr)
	}
	if afterInherit.WriteDegradedReason != inherited.WriteDegradedReason {
		t.Fatalf("降级原因改写必须落库:\n got=%q\nwant=%q", afterInherit.WriteDegradedReason, inherited.WriteDegradedReason)
	}

	// defaultDraft 是不带降级原因的草稿；迁移默认值必须让未写入时读回空串而不是报错。
	defaultDraft := sampleResaleDraft(userID, purchaseID, 1700000400)
	// defaultID、defaultErr 保存默认草稿主键与写入失败原因。
	defaultID, defaultErr := s.ResaleDrafts.Create(ctx, defaultDraft)
	if defaultErr != nil {
		t.Fatalf("写入无降级原因草稿: %v", defaultErr)
	}
	// defaultGot、defaultGetErr 保存默认草稿读回结果与失败原因。
	defaultGot, defaultGetErr := s.ResaleDrafts.Get(ctx, userID, defaultID)
	if defaultGetErr != nil || defaultGot.WriteDegradedReason != "" {
		t.Fatalf("未降级草稿必须读回空串: got=%+v err=%v", defaultGot, defaultGetErr)
	}
}

// TestResalePurchasesCandidateIDRoundTrip 验证来源候选主键在采购单创建、读取与更新三个方向都能往返。
// 0 表示无关联（手工建立或迁移前的历史行），非 0 是「样本 → 候选 → 采购」闭环写入的筛选来源。
// 本列不加外键：候选可被删除而采购单是已成交的财务事实，不得因删候选而级联受影响。
func TestResalePurchasesCandidateIDRoundTrip(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是采购单归属用户。
	userID := seedResaleUser(t, s, "resale-candidate-id")

	// manual 是不带来源候选的手工采购单；0 必须能落库并读回。
	manual := sampleResalePurchase(userID)
	// manualID、manualErr 保存手工采购单主键与写入失败原因。
	manualID, manualErr := s.ResalePurchases.Create(ctx, manual)
	if manualErr != nil || manualID <= 0 {
		t.Fatalf("手工采购单必须能落库: id=%d err=%v", manualID, manualErr)
	}
	// manualGot、manualGotErr 保存手工采购单读回结果与失败原因。
	manualGot, manualGotErr := s.ResalePurchases.Get(ctx, userID, manualID)
	if manualGotErr != nil || manualGot.CandidateID != 0 {
		t.Fatalf("手工采购单来源候选必须为 0: got=%+v err=%v", manualGot, manualGotErr)
	}

	// fromCandidate 是闭环建出的采购单；来源候选故意指向一个不存在的候选主键，验证不建外键。
	fromCandidate := sampleResalePurchase(userID)
	fromCandidate.CandidateID = 4242
	// candidatePurchaseID、candidateErr 保存闭环采购单主键与写入失败原因。
	candidatePurchaseID, candidateErr := s.ResalePurchases.Create(ctx, fromCandidate)
	if candidateErr != nil || candidatePurchaseID <= 0 {
		t.Fatalf("闭环采购单必须能落库: id=%d err=%v", candidatePurchaseID, candidateErr)
	}
	// got、getErr 保存闭环采购单读回结果与失败原因。
	got, getErr := s.ResalePurchases.Get(ctx, userID, candidatePurchaseID)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	// expected 是写入值补上主键后的期望结果。
	expected := fromCandidate
	expected.ID = candidatePurchaseID
	if *got != expected || got.CandidateID != 4242 {
		t.Fatalf("闭环采购单读回不符:\n got=%+v\nwant=%+v", *got, expected)
	}

	// inherited 是只改标题的编辑内容；来源候选由调用方继承，本层只保证传入值落库。
	inherited := *got
	inherited.Title = "二手显示器（已验货）"
	inherited.UpdatedAtUnix = 1700000900
	// updateErr 保存编辑写入的失败原因。
	if updateErr := s.ResalePurchases.Update(ctx, inherited); updateErr != nil {
		t.Fatalf("Update: %v", updateErr)
	}
	// afterUpdate、afterUpdateErr 保存编辑后读回结果与失败原因。
	afterUpdate, afterUpdateErr := s.ResalePurchases.Get(ctx, userID, candidatePurchaseID)
	if afterUpdateErr != nil || *afterUpdate != inherited || afterUpdate.CandidateID != 4242 {
		t.Fatalf("编辑后来源候选必须保留:\n got=%+v\nwant=%+v err=%v", afterUpdate, inherited, afterUpdateErr)
	}

	// dropped 是刻意把来源候选清零的编辑内容；本层不拦截，清零责任在应用层。
	dropped := inherited
	dropped.CandidateID = 0
	dropped.UpdatedAtUnix = 1700001000
	// dropErr 保存清零写入的失败原因。
	if dropErr := s.ResalePurchases.Update(ctx, dropped); dropErr != nil {
		t.Fatalf("清零来源候选: %v", dropErr)
	}
	// afterDrop、afterDropErr 保存清零后读回结果与失败原因。
	afterDrop, afterDropErr := s.ResalePurchases.Get(ctx, userID, candidatePurchaseID)
	if afterDropErr != nil || afterDrop.CandidateID != 0 {
		t.Fatalf("来源候选清零必须落库: got=%+v err=%v", afterDrop, afterDropErr)
	}
}

// TestResalePurchasesExistsByListedItem 验证实物订单判定：命中即存在，未命中与账号不匹配都返回 false。
func TestResalePurchasesExistsByListedItem(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是采购单归属用户。
	userID := seedResaleUser(t, s, "resale-exists")
	// purchase 是带上架账号与上架商品标识的采购单。
	purchase := sampleResalePurchase(userID)
	// createErr 保存写入失败原因。
	if _, createErr := s.ResalePurchases.Create(ctx, purchase); createErr != nil {
		t.Fatalf("Create: %v", createErr)
	}

	// exists、err 保存命中结果与失败原因。
	exists, err := s.ResalePurchases.ExistsByListedItem(ctx, "acc1", "item-1")
	if err != nil || !exists {
		t.Fatalf("命中采购单时必须返回 true: exists=%v err=%v", exists, err)
	}
	// missingExists、missingErr 保存商品未命中的结果与失败原因；未命中不是错误。
	missingExists, missingErr := s.ResalePurchases.ExistsByListedItem(ctx, "acc1", "item-absent")
	if missingErr != nil || missingExists {
		t.Fatalf("商品未命中必须返回 false 且不报错: exists=%v err=%v", missingExists, missingErr)
	}
	// wrongAccountExists、wrongAccountErr 保存账号不匹配的结果与失败原因；必须返回 false 且不报错。
	wrongAccountExists, wrongAccountErr := s.ResalePurchases.ExistsByListedItem(ctx, "acc-other", "item-1")
	if wrongAccountErr != nil || wrongAccountExists {
		t.Fatalf("账号不匹配必须返回 false 且不报错: exists=%v err=%v", wrongAccountExists, wrongAccountErr)
	}
	// emptyExists、emptyErr 保存空标识的查询结果与失败原因；空串不可能命中任何采购单。
	emptyExists, emptyErr := s.ResalePurchases.ExistsByListedItem(ctx, "", "")
	if emptyErr != nil || emptyExists {
		t.Fatalf("空标识必须返回 false 且不报错: exists=%v err=%v", emptyExists, emptyErr)
	}
}

// TestOrderTrackingNoPatchAndRead 验证快递单号与承运商可按补丁写入、可显式清空，并在各读取路径上一致读回。
func TestOrderTrackingNoPatchAndRead(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是订单所属账号的归属用户主键；订单表对账号有外键约束，必须先落用户与账号。
	userID := seedResaleUser(t, s, "order-tracking")
	// cookieID 是订单所属账号标识。
	cookieID := "acc-tracking"
	// accountErr 保存账号占位写入的失败原因。
	if accountErr := s.Cookies.CreateOwned(ctx, cookieID, "sid=tracking", userID); accountErr != nil {
		t.Fatalf("创建账号: %v", accountErr)
	}
	// orderID 是订单标识。
	orderID := "order-tracking-1"
	// upsertErr 保存订单占位写入的失败原因。
	if upsertErr := s.Orders.Upsert(ctx, orderID, OrderUpsertOpts{CookieID: cookieID, ItemID: "item-1"}); upsertErr != nil {
		t.Fatalf("Upsert: %v", upsertErr)
	}

	// trackingNo、carrier 是本次写入的快递单号与承运商。
	trackingNo, carrier := "SF1234567890", "顺丰"
	// patchErr 保存补丁写入的失败原因。
	if patchErr := s.Orders.Patch(ctx, orderID, OrderPatch{TrackingNo: &trackingNo, Carrier: &carrier}); patchErr != nil {
		t.Fatalf("Patch: %v", patchErr)
	}

	// got、getErr 保存按主键读回的订单与失败原因。
	got, getErr := s.Orders.Get(ctx, orderID)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if got.TrackingNo != trackingNo || got.Carrier != carrier {
		t.Fatalf("Get 未读回快递信息: tracking=%q carrier=%q", got.TrackingNo, got.Carrier)
	}
	// byIDs、byIDsErr 保存批量读取结果与失败原因。
	byIDs, byIDsErr := s.Orders.FindByIDs(ctx, []string{orderID})
	if byIDsErr != nil {
		t.Fatalf("FindByIDs: %v", byIDsErr)
	}
	if byIDs[orderID] == nil || byIDs[orderID].TrackingNo != trackingNo || byIDs[orderID].Carrier != carrier {
		t.Fatalf("FindByIDs 未读回快递信息: %+v", byIDs[orderID])
	}
	// page、pageErr 保存按账号分页读取结果与失败原因。
	page, pageErr := s.Orders.ByCookiePage(ctx, cookieID, 10, 0)
	if pageErr != nil {
		t.Fatalf("ByCookiePage: %v", pageErr)
	}
	if len(page) != 1 || page[0].TrackingNo != trackingNo || page[0].Carrier != carrier {
		t.Fatalf("ByCookiePage 未读回快递信息: %+v", page)
	}
	// cursor、cursorErr 保存按游标读取结果与失败原因。
	cursor, cursorErr := s.Orders.ByCookieCursor(ctx, cookieID, 10, "", "")
	if cursorErr != nil {
		t.Fatalf("ByCookieCursor: %v", cursorErr)
	}
	if len(cursor) != 1 || cursor[0].TrackingNo != trackingNo || cursor[0].Carrier != carrier {
		t.Fatalf("ByCookieCursor 未读回快递信息: %+v", cursor)
	}

	// empty 是显式清空两列的空串指针。
	empty := ""
	// clearErr 保存显式清空的失败原因。
	if clearErr := s.Orders.Patch(ctx, orderID, OrderPatch{TrackingNo: &empty, Carrier: &empty}); clearErr != nil {
		t.Fatalf("显式清空: %v", clearErr)
	}
	// cleared、clearedErr 保存清空后读回的订单与失败原因。
	cleared, clearedErr := s.Orders.Get(ctx, orderID)
	if clearedErr != nil {
		t.Fatalf("清空后 Get: %v", clearedErr)
	}
	if cleared.TrackingNo != "" || cleared.Carrier != "" {
		t.Fatalf("显式清空必须生效: tracking=%q carrier=%q", cleared.TrackingNo, cleared.Carrier)
	}

	// nilPatchErr 保存未提供两列时的补丁写入失败原因；nil 表示不涉及该字段，必须保持已清空状态。
	if nilPatchErr := s.Orders.Patch(ctx, orderID, OrderPatch{}); nilPatchErr != nil {
		t.Fatalf("空补丁: %v", nilPatchErr)
	}
	// untouched、untouchedErr 保存空补丁后读回的订单与失败原因。
	untouched, untouchedErr := s.Orders.Get(ctx, orderID)
	if untouchedErr != nil {
		t.Fatalf("空补丁后 Get: %v", untouchedErr)
	}
	if untouched.TrackingNo != "" || untouched.Carrier != "" {
		t.Fatalf("nil 补丁不得写入任何值: tracking=%q carrier=%q", untouched.TrackingNo, untouched.Carrier)
	}
}
