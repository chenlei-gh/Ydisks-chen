package db

import (
	"context"
	"errors"
	"testing"
)

// seedResaleUser 创建一个只用于转卖台账的用户并返回其主键。
func seedResaleUser(t *testing.T, s *Store, username string) int64 {
	t.Helper()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ok、err 保存用户创建结果与失败原因。
	ok, err := s.Users.Create(ctx, username, username+"@e.com", "pw")
	if err != nil || !ok {
		t.Fatalf("创建用户 %s 失败: ok=%v err=%v", username, ok, err)
	}
	// user、userErr 保存按用户名读回的用户与失败原因。
	user, userErr := s.Users.GetByUsername(ctx, username)
	if userErr != nil || user == nil {
		t.Fatalf("读取用户 %s 失败: %v", username, userErr)
	}
	return user.ID
}

// sampleResalePurchase 返回一条字段齐全的采购单，便于逐字段核对读写一致性。
func sampleResalePurchase(userID int64) ResalePurchase {
	return ResalePurchase{
		UserID: userID, SourceItemID: "src-1", SourceURL: "https://example.test/item/1", Title: "二手显示器",
		Category: "数码", ConditionNote: "屏幕无划痕", Accessories: "原装线",
		BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 800, TargetProfitCents: 2000,
		ExpectedPriceCents: 18000, FloorPriceCents: 14457, Status: "pending_inspect",
		ListedCookieID: "acc1", ListedItemID: "item-1",
		BoughtAtUnix: 1700000000, CreatedAtUnix: 1700000100, UpdatedAtUnix: 1700000200,
	}
}

// TestResalePurchasesCRUDRoundTrip 验证采购单写入、读取、更新与删除的逐字段一致性。
func TestResalePurchasesCRUDRoundTrip(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是采购单归属用户。
	userID := seedResaleUser(t, s, "resale-crud")

	// id、err 保存新采购单主键与写入错误。
	id, err := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if err != nil || id == 0 {
		t.Fatalf("Create: id=%d err=%v", id, err)
	}
	// got、getErr 保存读回的采购单与失败原因。
	got, getErr := s.ResalePurchases.Get(ctx, userID, id)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	// want 是写入前的原始值，补上主键后用于逐字段核对。
	want := sampleResalePurchase(userID)
	want.ID = id
	if *got != want {
		t.Fatalf("读回值与写入值不一致:\n got=%+v\nwant=%+v", *got, want)
	}

	// update 改写全部可变字段。
	update := want
	update.Title = "二手显示器（已验货）"
	update.Status = "listed"
	update.FloorPriceCents = 16631
	update.BoughtAtUnix = 1700000500
	update.UpdatedAtUnix = 1700000600
	// updateErr 保存覆盖写入的失败原因。
	if updateErr := s.ResalePurchases.Update(ctx, update); updateErr != nil {
		t.Fatalf("Update: %v", updateErr)
	}
	// updated、updatedErr 保存更新后读回的采购单与失败原因。
	updated, updatedErr := s.ResalePurchases.Get(ctx, userID, id)
	if updatedErr != nil {
		t.Fatalf("Get after update: %v", updatedErr)
	}
	if *updated != update {
		t.Fatalf("更新后读回值不一致:\n got=%+v\nwant=%+v", *updated, update)
	}

	// deleteErr 保存删除采购单的失败原因。
	if deleteErr := s.ResalePurchases.Delete(ctx, userID, id); deleteErr != nil {
		t.Fatalf("Delete: %v", deleteErr)
	}
	// missing、missingErr 保存删除后的读取结果与失败原因。
	if _, missingErr := s.ResalePurchases.Get(ctx, userID, id); !errors.Is(missingErr, ErrNotFound) {
		t.Fatalf("删除后应返回 ErrNotFound，got err=%v", missingErr)
	}
}

// TestResalePurchasesIsolatesUsers 验证采购单按用户隔离：读、改、删都不能跨用户。
func TestResalePurchasesIsolatesUsers(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、otherID 是两条互不相干的归属用户。
	ownerID, otherID := seedResaleUser(t, s, "resale-owner"), seedResaleUser(t, s, "resale-other")
	// id、err 保存采购单主键与写入错误。
	id, err := s.ResalePurchases.Create(ctx, sampleResalePurchase(ownerID))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// row、getErr 保存跨用户读取结果与失败原因。
	if _, getErr := s.ResalePurchases.Get(ctx, otherID, id); !errors.Is(getErr, ErrNotFound) {
		t.Fatalf("跨用户读取应返回 ErrNotFound，got err=%v", getErr)
	}
	// foreign 是把归属改成另一用户的更新内容。
	foreign := sampleResalePurchase(otherID)
	foreign.ID = id
	// updateErr 保存跨用户更新的失败原因。
	if updateErr := s.ResalePurchases.Update(ctx, foreign); !errors.Is(updateErr, ErrNotFound) {
		t.Fatalf("跨用户更新应返回 ErrNotFound，got err=%v", updateErr)
	}
	// deleteErr 保存跨用户删除的失败原因。
	if deleteErr := s.ResalePurchases.Delete(ctx, otherID, id); !errors.Is(deleteErr, ErrNotFound) {
		t.Fatalf("跨用户删除应返回 ErrNotFound，got err=%v", deleteErr)
	}
	// list、listErr 保存归属用户的列表与失败原因。
	list, listErr := s.ResalePurchases.List(ctx, ownerID, "")
	if listErr != nil || len(list) != 1 || list[0].ID != id {
		t.Fatalf("归属用户仍应能读到记录: %+v err=%v", list, listErr)
	}
	// otherList、otherListErr 保存另一用户的列表与失败原因。
	otherList, otherListErr := s.ResalePurchases.List(ctx, otherID, "")
	if otherListErr != nil || len(otherList) != 0 {
		t.Fatalf("另一用户列表应为空: %+v err=%v", otherList, otherListErr)
	}
}

// TestResalePurchasesNotFoundOnMissingRecords 验证对不存在主键的读取、更新、删除都返回 ErrNotFound。
func TestResalePurchasesNotFoundOnMissingRecords(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是采购单归属用户。
	userID := seedResaleUser(t, s, "resale-missing")
	// row、getErr 保存读取结果与失败原因。
	if _, getErr := s.ResalePurchases.Get(ctx, userID, 9999); !errors.Is(getErr, ErrNotFound) {
		t.Fatalf("读取不存在记录应返回 ErrNotFound，got err=%v", getErr)
	}
	// ghost 是指向不存在主键的更新内容。
	ghost := sampleResalePurchase(userID)
	ghost.ID = 9999
	// updateErr 保存更新不存在记录的失败原因。
	if updateErr := s.ResalePurchases.Update(ctx, ghost); !errors.Is(updateErr, ErrNotFound) {
		t.Fatalf("更新不存在记录应返回 ErrNotFound，got err=%v", updateErr)
	}
	// deleteErr 保存删除不存在记录的失败原因。
	if deleteErr := s.ResalePurchases.Delete(ctx, userID, 9999); !errors.Is(deleteErr, ErrNotFound) {
		t.Fatalf("删除不存在记录应返回 ErrNotFound，got err=%v", deleteErr)
	}
}

// TestResalePurchasesListFiltersAndOrders 验证状态过滤与「买入时间倒序、主键倒序」的排序。
func TestResalePurchasesListFiltersAndOrders(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是采购单归属用户。
	userID := seedResaleUser(t, s, "resale-list")

	// first 是最早买入的待验货记录。
	first := sampleResalePurchase(userID)
	first.Title, first.Status, first.BoughtAtUnix = "最早", "pending_inspect", 100
	// second 是买入时间相同但主键更大的已上架记录。
	second := sampleResalePurchase(userID)
	second.Title, second.Status, second.BoughtAtUnix = "同时间较晚写入", "listed", 200
	// third 是最晚买入的已上架记录。
	third := sampleResalePurchase(userID)
	third.Title, third.Status, third.BoughtAtUnix = "最晚", "listed", 300
	// rows 是按写入顺序排列的三条记录。
	rows := []ResalePurchase{first, second, third}
	// row 是当前遍历的待写入记录。
	for _, row := range rows {
		// id、err 保存写入结果与失败原因。
		if _, err := s.ResalePurchases.Create(ctx, row); err != nil {
			t.Fatalf("Create %s: %v", row.Title, err)
		}
	}

	// all、allErr 保存不过滤的列表与失败原因。
	all, allErr := s.ResalePurchases.List(ctx, userID, "")
	if allErr != nil || len(all) != 3 {
		t.Fatalf("不过滤列表异常: len=%d err=%v", len(all), allErr)
	}
	// order 是期望的标题顺序：买入时间倒序，买入时间相同时主键倒序。
	if order := []string{all[0].Title, all[1].Title, all[2].Title}; order[0] != "最晚" || order[1] != "同时间较晚写入" || order[2] != "最早" {
		t.Fatalf("排序不符合买入时间倒序: %v", order)
	}
	// listed、listedErr 保存已上架过滤结果与失败原因。
	listed, listedErr := s.ResalePurchases.List(ctx, userID, "listed")
	if listedErr != nil || len(listed) != 2 || listed[0].Title != "最晚" || listed[1].Title != "同时间较晚写入" {
		t.Fatalf("状态过滤异常: %+v err=%v", listed, listedErr)
	}
	// pending、pendingErr 保存待验货过滤结果与失败原因。
	pending, pendingErr := s.ResalePurchases.List(ctx, userID, "pending_inspect")
	if pendingErr != nil || len(pending) != 1 || pending[0].Title != "最早" {
		t.Fatalf("待验货过滤异常: %+v err=%v", pending, pendingErr)
	}
	// empty、emptyErr 保存无匹配状态时的列表与失败原因；必须返回空切片而不是 nil。
	empty, emptyErr := s.ResalePurchases.List(ctx, userID, "sold")
	if emptyErr != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("无匹配时应返回空切片: %+v err=%v", empty, emptyErr)
	}
}

// TestResalePurchasesFloorByListedItem 验证按上架账号与商品标识反查冻结底价，并取最新一条。
func TestResalePurchasesFloorByListedItem(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是采购单归属用户。
	userID := seedResaleUser(t, s, "resale-floor")

	// older 是同一上架商品的旧采购单，底价较低。
	older := sampleResalePurchase(userID)
	older.FloorPriceCents = 12000
	// newer 是同一上架商品的新采购单，底价较高，应作为最终取值。
	newer := sampleResalePurchase(userID)
	newer.FloorPriceCents = 14457
	// unrelated 是另一上架商品的采购单，不应被命中。
	unrelated := sampleResalePurchase(userID)
	unrelated.ListedItemID = "item-2"
	unrelated.FloorPriceCents = 99999
	// rows 是按写入顺序排列的三条记录。
	rows := []ResalePurchase{older, newer, unrelated}
	// row 是当前遍历的待写入记录。
	for _, row := range rows {
		// id、err 保存写入结果与失败原因。
		if _, err := s.ResalePurchases.Create(ctx, row); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}

	// floorCents、err 保存命中结果与失败原因。
	floorCents, err := s.ResalePurchases.FloorByListedItem(ctx, "acc1", "item-1")
	if err != nil || floorCents != 14457 {
		t.Fatalf("应命中最新一条底价 14457，got %d err=%v", floorCents, err)
	}
	// other、otherErr 保存另一商品的查询结果与失败原因。
	if _, otherErr := s.ResalePurchases.FloorByListedItem(ctx, "acc1", "item-2"); otherErr != nil {
		t.Fatalf("另一商品应可查到: %v", otherErr)
	}
	// missing、missingErr 保存未命中结果与失败原因。
	if _, missingErr := s.ResalePurchases.FloorByListedItem(ctx, "acc1", "item-absent"); !errors.Is(missingErr, ErrNotFound) {
		t.Fatalf("未命中应返回 ErrNotFound，got err=%v", missingErr)
	}
	// wrongAccount、wrongAccountErr 保存账号不匹配时的查询结果与失败原因。
	if _, wrongAccountErr := s.ResalePurchases.FloorByListedItem(ctx, "acc-other", "item-1"); !errors.Is(wrongAccountErr, ErrNotFound) {
		t.Fatalf("账号不匹配应返回 ErrNotFound，got err=%v", wrongAccountErr)
	}
}

// TestResalePurchasesFloorByListedItemSkipsClosedStatuses 验证底价反查只认仍可能成交的状态。
// 同一件货可能先放弃再重新上架：已售、已退回与已放弃的旧单不再是当前挂牌商品的成本约束，
// 若不排除，主键更大的旧单会静默覆盖在售底价，让 AI 议价按过期成本让步。
// 存在性判定（ExistsByListedItem）刻意不受影响：发货单号门禁只关心「是否关联过实物采购单」。
func TestResalePurchasesFloorByListedItemSkipsClosedStatuses(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是采购单归属用户。
	userID := seedResaleUser(t, s, "resale-floor-status")

	// inspected 是最早写入的已验货记录，底价较低；它参与反查但主键最小。
	inspected := sampleResalePurchase(userID)
	inspected.Status = "inspected"
	inspected.FloorPriceCents = 12000
	// listed 是当前在售记录，底价是本次反查必须命中的取值。
	listed := sampleResalePurchase(userID)
	listed.Status = "listed"
	listed.FloorPriceCents = 14457
	// sold 是主键更大的已售记录，底价故意抬高以暴露「取最新一条」的越权覆盖。
	sold := sampleResalePurchase(userID)
	sold.Status = "sold"
	sold.FloorPriceCents = 99999
	// returned 是主键更大的已退回记录。
	returned := sampleResalePurchase(userID)
	returned.Status = "returned"
	returned.FloorPriceCents = 88888
	// abandoned 是主键最大的已放弃记录。
	abandoned := sampleResalePurchase(userID)
	abandoned.Status = "abandoned"
	abandoned.FloorPriceCents = 77777
	// closedOnly 是另一件商品下只有已关闭状态的记录；该商品必须查不到底价。
	closedOnly := sampleResalePurchase(userID)
	closedOnly.Status = "sold"
	closedOnly.ListedItemID = "item-2"
	closedOnly.FloorPriceCents = 66666
	// rows 按写入顺序排列，保证已关闭记录的主键都大于在售记录。
	rows := []ResalePurchase{inspected, listed, sold, returned, abandoned, closedOnly}
	// row 是当前遍历的待写入记录。
	for _, row := range rows {
		// id、err 保存写入结果与失败原因。
		if id, err := s.ResalePurchases.Create(ctx, row); err != nil || id <= 0 {
			t.Fatalf("写入 %s 失败: id=%d err=%v", row.Status, id, err)
		}
	}

	// floorCents、floorErr 保存在售商品的反查结果与失败原因；必须命中在售那条而不是主键最大的已放弃记录。
	floorCents, floorErr := s.ResalePurchases.FloorByListedItem(ctx, "acc1", "item-1")
	if floorErr != nil || floorCents != listed.FloorPriceCents {
		t.Fatalf("已关闭状态不得覆盖在售底价: floor=%d want=%d err=%v", floorCents, listed.FloorPriceCents, floorErr)
	}
	// closedFloor、closedErr 保存只有已关闭状态的商品的反查结果与失败原因；必须未命中。
	if closedFloor, closedErr := s.ResalePurchases.FloorByListedItem(ctx, "acc1", "item-2"); !errors.Is(closedErr, ErrNotFound) || closedFloor != 0 {
		t.Fatalf("只有已关闭状态时必须返回 ErrNotFound: floor=%d err=%v", closedFloor, closedErr)
	}
	// exists、existsErr 保存存在性判定结果与失败原因；底价过滤不得连带改变发货单号门禁。
	exists, existsErr := s.ResalePurchases.ExistsByListedItem(ctx, "acc1", "item-2")
	if existsErr != nil || !exists {
		t.Fatalf("存在性判定不受底价状态过滤影响: exists=%v err=%v", exists, existsErr)
	}
}

// TestResaleCostSettingsUpsertAndGet 验证成本参数读取、首次写入与覆盖写入。
func TestResaleCostSettingsUpsertAndGet(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是参数归属用户。
	userID := seedResaleUser(t, s, "resale-cost")

	// missing、missingErr 保存首次读取结果与失败原因。
	if _, missingErr := s.ResaleCosts.Get(ctx, userID); !errors.Is(missingErr, ErrNotFound) {
		t.Fatalf("从未保存时应返回 ErrNotFound，got err=%v", missingErr)
	}

	// first 是首次写入的成本参数。
	first := ResaleCostSettings{
		UserID: userID, PlatformFeeBps: 500, ReturnLossBps: 300,
		DefaultSellShippingCents: 800, DefaultTargetProfitCents: 2000, UpdatedAtUnix: 1700000000,
	}
	// upsertErr 保存首次写入成本参数的失败原因。
	if upsertErr := s.ResaleCosts.Upsert(ctx, first); upsertErr != nil {
		t.Fatalf("首次 Upsert: %v", upsertErr)
	}
	// got、getErr 保存读回结果与失败原因。
	got, getErr := s.ResaleCosts.Get(ctx, userID)
	if getErr != nil || *got != first {
		t.Fatalf("读回值不符:\n got=%+v\nwant=%+v err=%v", got, first, getErr)
	}

	// second 是覆盖写入的新参数，费率改为零值并刷新更新时间。
	second := ResaleCostSettings{UserID: userID, UpdatedAtUnix: 1700000900}
	// upsertErr 保存覆盖写入成本参数的失败原因。
	if upsertErr := s.ResaleCosts.Upsert(ctx, second); upsertErr != nil {
		t.Fatalf("覆盖 Upsert: %v", upsertErr)
	}
	// overridden、overriddenErr 保存覆盖后读回结果与失败原因。
	overridden, overriddenErr := s.ResaleCosts.Get(ctx, userID)
	if overriddenErr != nil || *overridden != second {
		t.Fatalf("覆盖后读回值不符:\n got=%+v\nwant=%+v err=%v", overridden, second, overriddenErr)
	}
	// count、countErr 保存该用户的参数行数，覆盖写入不得产生重复行。
	var count int
	// countErr 保存行数查询错误。
	if countErr := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_cost_settings WHERE user_id=?`, userID).Scan(&count); countErr != nil {
		t.Fatalf("统计参数行数: %v", countErr)
	}
	if count != 1 {
		t.Fatalf("覆盖写入后应只有一行，got %d", count)
	}
}

// TestResaleCostSettingsScreeningRuleColumnsRoundTrip 验证四层筛选规则与两个金额护栏在读写两个方向逐字段往返。
// 四张关键词表以 JSON 数组文本保存，空串表示不限制；买入价上限与最低毛利以「分」为单位，0 表示不限制。
// 本层只原样读写文本，JSON 编解码与损坏报错都在 adapter 层完成。
func TestResaleCostSettingsScreeningRuleColumnsRoundTrip(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是参数归属用户。
	userID := seedResaleUser(t, s, "resale-cost-rules")

	// full 是四张关键词表与两个金额护栏全部非零的参数。
	full := ResaleCostSettings{
		UserID: userID, PlatformFeeBps: 500, ReturnLossBps: 300,
		DefaultSellShippingCents: 800, DefaultTargetProfitCents: 2000, PressureDays: 30,
		AllowedCategoriesJSON:   `["数码","耳机"]`,
		BannedBrandKeywordsJSON: `["高仿","翻新"]`,
		RequireQualifiedJSON:    `["国行","在保"]`,
		VirtualKeywordsJSON:     `["卡密","点卡"]`,
		MaxBuyPriceCents:        50000,
		MinProfitCents:          3000,
		UpdatedAtUnix:           1700000000,
	}
	// upsertErr 保存首次写入的失败原因。
	if upsertErr := s.ResaleCosts.Upsert(ctx, full); upsertErr != nil {
		t.Fatalf("首次 Upsert: %v", upsertErr)
	}
	// got、getErr 保存读回结果与失败原因。
	got, getErr := s.ResaleCosts.Get(ctx, userID)
	if getErr != nil || *got != full {
		t.Fatalf("筛选规则读回不符:\n got=%+v\nwant=%+v err=%v", got, full, getErr)
	}

	// empty 是把四张表与两个金额护栏全部清零的参数；空串与 0 必须真正落库而不是被忽略。
	empty := ResaleCostSettings{UserID: userID, UpdatedAtUnix: 1700000900}
	// upsertErr 保存覆盖写入的失败原因。
	if upsertErr := s.ResaleCosts.Upsert(ctx, empty); upsertErr != nil {
		t.Fatalf("覆盖 Upsert: %v", upsertErr)
	}
	// afterEmpty、afterEmptyErr 保存清零后读回结果与失败原因。
	afterEmpty, afterEmptyErr := s.ResaleCosts.Get(ctx, userID)
	if afterEmptyErr != nil || *afterEmpty != empty {
		t.Fatalf("清零后读回不符:\n got=%+v\nwant=%+v err=%v", afterEmpty, empty, afterEmptyErr)
	}
}

// TestResaleCostSettingsIsolatesUsers 验证成本参数按用户隔离。
func TestResaleCostSettingsIsolatesUsers(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、otherID 是两条互不相干的归属用户。
	ownerID, otherID := seedResaleUser(t, s, "resale-cost-owner"), seedResaleUser(t, s, "resale-cost-other")

	// settings 是归属用户写入的参数。
	settings := ResaleCostSettings{UserID: ownerID, PlatformFeeBps: 500, UpdatedAtUnix: 1700000000}
	// upsertErr 保存写入成本参数的失败原因。
	if upsertErr := s.ResaleCosts.Upsert(ctx, settings); upsertErr != nil {
		t.Fatalf("Upsert: %v", upsertErr)
	}
	// other、otherErr 保存另一用户的读取结果与失败原因。
	if _, otherErr := s.ResaleCosts.Get(ctx, otherID); !errors.Is(otherErr, ErrNotFound) {
		t.Fatalf("另一用户应未设置参数，got err=%v", otherErr)
	}
	// got、getErr 保存归属用户读回结果与失败原因。
	got, getErr := s.ResaleCosts.Get(ctx, ownerID)
	if getErr != nil || *got != settings {
		t.Fatalf("归属用户读回值不符: %+v err=%v", got, getErr)
	}
}

// TestResalePurchasesCascadeOnUserDelete 验证删除用户时采购单与成本参数随外键级联清理。
func TestResalePurchasesCascadeOnUserDelete(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是采购单归属用户。
	userID := seedResaleUser(t, s, "resale-cascade")
	// id、err 保存采购单主键与写入错误。
	if _, err := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID)); err != nil {
		t.Fatalf("Create: %v", err)
	}
	// settingsErr 保存成本参数写入错误。
	if settingsErr := s.ResaleCosts.Upsert(ctx, ResaleCostSettings{UserID: userID, UpdatedAtUnix: 1}); settingsErr != nil {
		t.Fatalf("Upsert: %v", settingsErr)
	}

	// deleteErr 保存直接删除用户行的数据库错误，用于触发外键级联。
	if _, deleteErr := s.DB.ExecContext(ctx, `DELETE FROM users WHERE id=?`, userID); deleteErr != nil {
		t.Fatalf("删除用户: %v", deleteErr)
	}
	// purchaseCount、costCount 保存级联后的残留行数。
	var purchaseCount, costCount int
	// purchaseErr 保存采购单残留计数的查询错误。
	purchaseErr := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_purchases WHERE user_id=?`, userID).Scan(&purchaseCount)
	// costErr 保存成本参数残留计数的查询错误。
	costErr := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_cost_settings WHERE user_id=?`, userID).Scan(&costCount)
	// 级联清理必须两个表都生效，任一计数查询失败都直接终止。
	if purchaseErr != nil || costErr != nil {
		t.Fatalf("统计残留行数失败: purchaseErr=%v costErr=%v", purchaseErr, costErr)
	}
	if purchaseCount != 0 || costCount != 0 {
		t.Fatalf("删除用户后应级联清理: purchases=%d costs=%d", purchaseCount, costCount)
	}
}

// TestResalePurchasesRejectsUnknownUser 验证外键约束拒绝指向不存在用户的采购单。
func TestResalePurchasesRejectsUnknownUser(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// seedResaleUser 让迁移与用户表就位。
	seedResaleUser(t, s, "resale-fk")
	// id、err 保存指向不存在用户的写入结果与失败原因。
	if id, err := s.ResalePurchases.Create(ctx, sampleResalePurchase(999999)); err == nil {
		t.Fatalf("外键应拒绝不存在的用户，got id=%d", id)
	}
}

// TestResalePurchasesRejectsInvalidStatus 验证状态列 CHECK 约束拒绝非法状态值。
func TestResalePurchasesRejectsInvalidStatus(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是采购单归属用户。
	userID := seedResaleUser(t, s, "resale-status")
	// invalid 是状态非法的采购单。
	invalid := sampleResalePurchase(userID)
	invalid.Status = "unknown"
	// id、err 保存写入结果与失败原因。
	if id, err := s.ResalePurchases.Create(ctx, invalid); err == nil {
		t.Fatalf("CHECK 约束应拒绝非法状态，got id=%d", id)
	}
}

// TestResalePurchasesRejectsNegativeAmounts 验证金额列 CHECK 约束拒绝负数。
func TestResalePurchasesRejectsNegativeAmounts(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是采购单归属用户。
	userID := seedResaleUser(t, s, "resale-negative")
	// cases 是「名称、金额字段改写」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// mutate 是对合法采购单的金额改写。
		mutate func(*ResalePurchase)
	}{
		{name: "买入价为负", mutate: func(p *ResalePurchase) { p.BuyPriceCents = -1 }},
		{name: "买入运费为负", mutate: func(p *ResalePurchase) { p.BuyShippingCents = -1 }},
		{name: "卖出运费为负", mutate: func(p *ResalePurchase) { p.SellShippingCents = -1 }},
		{name: "目标毛利为负", mutate: func(p *ResalePurchase) { p.TargetProfitCents = -1 }},
		{name: "预期售价为负", mutate: func(p *ResalePurchase) { p.ExpectedPriceCents = -1 }},
		{name: "冻结底价为负", mutate: func(p *ResalePurchase) { p.FloorPriceCents = -1 }},
	}
	// testCase 是当前遍历的金额改写。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// row 是套用改写后的采购单。
			row := sampleResalePurchase(userID)
			testCase.mutate(&row)
			// id、err 保存写入结果与失败原因。
			if id, err := s.ResalePurchases.Create(ctx, row); err == nil {
				t.Fatalf("CHECK 约束应拒绝负金额，got id=%d", id)
			}
		})
	}
}

// TestResalePurchasesPropagatesErrorsAfterClose 验证数据库关闭后各方法原样返回错误，不静默成功。
func TestResalePurchasesPropagatesErrorsAfterClose(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是采购单归属用户。
	userID := seedResaleUser(t, s, "resale-closed")
	// id、err 保存采购单主键与写入错误。
	id, err := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// 提前关闭数据库，使后续调用全部命中连接错误。
	cleanup()

	// list、listErr 保存列表结果与失败原因。
	if list, listErr := s.ResalePurchases.List(ctx, userID, ""); listErr == nil || list != nil {
		t.Fatalf("关闭后 List 应报错，got %+v err=%v", list, listErr)
	}
	// row、getErr 保存读取结果与失败原因。
	if row, getErr := s.ResalePurchases.Get(ctx, userID, id); getErr == nil || row != nil {
		t.Fatalf("关闭后 Get 应报错，got %+v err=%v", row, getErr)
	}
	// newID、createErr 保存写入结果与失败原因。
	if newID, createErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID)); createErr == nil || newID != 0 {
		t.Fatalf("关闭后 Create 应报错，got id=%d err=%v", newID, createErr)
	}
	// update 是更新内容。
	update := sampleResalePurchase(userID)
	update.ID = id
	// updateErr 保存关闭后的更新错误。
	if updateErr := s.ResalePurchases.Update(ctx, update); updateErr == nil {
		t.Fatal("关闭后 Update 应报错")
	}
	// deleteErr 保存关闭后的删除错误。
	if deleteErr := s.ResalePurchases.Delete(ctx, userID, id); deleteErr == nil {
		t.Fatal("关闭后 Delete 应报错")
	}
	// floorCents、floorErr 保存底价查询结果与失败原因。
	if floorCents, floorErr := s.ResalePurchases.FloorByListedItem(ctx, "acc1", "item-1"); floorErr == nil || floorCents != 0 {
		t.Fatalf("关闭后 FloorByListedItem 应报错，got %d err=%v", floorCents, floorErr)
	}
	// settings、settingsErr 保存成本参数读取结果与失败原因。
	if settings, settingsErr := s.ResaleCosts.Get(ctx, userID); settingsErr == nil || settings != nil {
		t.Fatalf("关闭后成本参数 Get 应报错，got %+v err=%v", settings, settingsErr)
	}
	// upsertErr 保存成本参数写入错误。
	if upsertErr := s.ResaleCosts.Upsert(ctx, ResaleCostSettings{UserID: userID, UpdatedAtUnix: 1}); upsertErr == nil {
		t.Fatal("关闭后成本参数 Upsert 应报错")
	}
}
