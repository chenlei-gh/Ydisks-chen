package adapter

import (
	"context"
	"errors"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// seedResaleAdapterUser 在适配器测试库里创建用户并返回主键。
func seedResaleAdapterUser(t *testing.T, store *db.Store, username string) int64 {
	t.Helper()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ok、err 保存用户创建结果与失败原因。
	ok, err := store.Users.Create(ctx, username, username+"@e.com", "pw")
	if err != nil || !ok {
		t.Fatalf("创建用户 %s 失败: ok=%v err=%v", username, ok, err)
	}
	// user、userErr 保存按用户名读回的用户与失败原因。
	user, userErr := store.Users.GetByUsername(ctx, username)
	if userErr != nil || user == nil {
		t.Fatalf("读取用户 %s 失败: %v", username, userErr)
	}
	return user.ID
}

// adapterSamplePurchase 返回一条字段齐全的应用层采购单。
func adapterSamplePurchase(userID int64) resaleapp.Purchase {
	return resaleapp.Purchase{
		UserID: userID, SourceItemID: "src-1", SourceURL: "https://example.test/item/1", Title: "二手显示器",
		Category: "数码", ConditionNote: "屏幕无划痕", Accessories: "原装线",
		BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 800, TargetProfitCents: 2000,
		ExpectedPriceCents: 18000, FloorPriceCents: 14457, Status: "pending_inspect",
		ListedCookieID: "acc1", ListedItemID: "item-1",
		BoughtAtUnix: 1700000000, CreatedAtUnix: 1700000100, UpdatedAtUnix: 1700000200,
	}
}

// TestResaleRepositoryRejectsUninitializedStore 验证未装配或空指针时所有方法都拒绝，不触碰数据库。
func TestResaleRepositoryRejectsUninitializedStore(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// cases 是「名称、仓储实例」组合，覆盖空指针、空 store 与缺失表入口三种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// repository 是待测仓储实例。
		repository *ResaleRepository
	}{
		{name: "空指针仓储", repository: nil},
		{name: "空 store", repository: NewResaleRepository(nil)},
		{name: "store 缺少表入口", repository: NewResaleRepository(&db.Store{})},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// repository 是当前待测仓储。
			repository := testCase.repository
			// list、listErr 保存列表结果与失败原因。
			if list, listErr := repository.List(ctx, 1, ""); listErr == nil || list != nil {
				t.Fatalf("List 应拒绝，got %+v err=%v", list, listErr)
			}
			// row、getErr 保存读取结果与失败原因。
			if row, getErr := repository.Get(ctx, 1, 1); getErr == nil || row.ID != 0 {
				t.Fatalf("Get 应拒绝，got %+v err=%v", row, getErr)
			}
			// id、createErr 保存写入结果与失败原因。
			if id, createErr := repository.Create(ctx, adapterSamplePurchase(1)); createErr == nil || id != 0 {
				t.Fatalf("Create 应拒绝，got id=%d err=%v", id, createErr)
			}
			// updateErr 保存更新失败原因。
			if updateErr := repository.Update(ctx, adapterSamplePurchase(1)); updateErr == nil {
				t.Fatal("Update 应拒绝")
			}
			// deleteErr 保存删除失败原因。
			if deleteErr := repository.Delete(ctx, 1, 1); deleteErr == nil {
				t.Fatal("Delete 应拒绝")
			}
			// floorCents、floorErr 保存底价查询结果与失败原因。
			if floorCents, floorErr := repository.FloorByListedItem(ctx, "acc1", "item-1"); floorErr == nil || floorCents != 0 {
				t.Fatalf("FloorByListedItem 应拒绝，got %d err=%v", floorCents, floorErr)
			}
			// settings、settingsErr 保存成本参数读取结果与失败原因。
			if settings, settingsErr := repository.GetCostSettings(ctx, 1); settingsErr == nil || settings.UserID != 0 {
				t.Fatalf("GetCostSettings 应拒绝，got %+v err=%v", settings, settingsErr)
			}
			// upsertErr 保存成本参数写入失败原因。
			if upsertErr := repository.UpsertCostSettings(ctx, resaleapp.CostSettings{UserID: 1}); upsertErr == nil {
				t.Fatal("UpsertCostSettings 应拒绝")
			}
		})
	}
}

// TestResaleRepositoryRoundTrip 验证应用模型与数据库行之间的双向转换逐字段一致。
func TestResaleRepositoryRoundTrip(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是待测适配器。
	repository := NewResaleRepository(store)
	// userID 是采购单归属用户。
	userID := seedResaleAdapterUser(t, store, "resale-adapter")

	// input 是待写入的应用层采购单。
	input := adapterSamplePurchase(userID)
	// id、err 保存写入结果与失败原因。
	id, err := repository.Create(ctx, input)
	if err != nil || id == 0 {
		t.Fatalf("Create: id=%d err=%v", id, err)
	}
	// want 是补上主键后的期望值。
	want := input
	want.ID = id
	// got、getErr 保存读回结果与失败原因。
	got, getErr := repository.Get(ctx, userID, id)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if got != want {
		t.Fatalf("读回值与写入值不一致:\n got=%+v\nwant=%+v", got, want)
	}

	// update 改写状态、底价与更新时间。
	update := want
	update.Status = "listed"
	update.FloorPriceCents = 16631
	update.UpdatedAtUnix = 1700000900
	// updateErr 保存覆盖写入的失败原因。
	if updateErr := repository.Update(ctx, update); updateErr != nil {
		t.Fatalf("Update: %v", updateErr)
	}
	// updated、updatedErr 保存更新后读回结果与失败原因。
	updated, updatedErr := repository.Get(ctx, userID, id)
	if updatedErr != nil || updated != update {
		t.Fatalf("更新后读回值不一致:\n got=%+v\nwant=%+v err=%v", updated, update, updatedErr)
	}

	// list、listErr 保存列表结果与失败原因。
	list, listErr := repository.List(ctx, userID, "")
	if listErr != nil || len(list) != 1 || list[0] != update {
		t.Fatalf("List 结果异常: %+v err=%v", list, listErr)
	}
	// filtered、filteredErr 保存按状态过滤的列表与失败原因。
	filtered, filteredErr := repository.List(ctx, userID, "listed")
	if filteredErr != nil || len(filtered) != 1 {
		t.Fatalf("状态过滤异常: %+v err=%v", filtered, filteredErr)
	}

	// floorCents、floorErr 保存底价查询结果与失败原因。
	floorCents, floorErr := repository.FloorByListedItem(ctx, "acc1", "item-1")
	if floorErr != nil || floorCents != 16631 {
		t.Fatalf("底价反查异常: floor=%d err=%v", floorCents, floorErr)
	}

	// deleteErr 保存删除采购单的失败原因。
	if deleteErr := repository.Delete(ctx, userID, id); deleteErr != nil {
		t.Fatalf("Delete: %v", deleteErr)
	}
}

// TestResaleRepositoryMapsNotFoundErrors 验证数据库不存在错误被映射为应用层语义错误。
func TestResaleRepositoryMapsNotFoundErrors(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是待测适配器。
	repository := NewResaleRepository(store)
	// userID 是采购单归属用户。
	userID := seedResaleAdapterUser(t, store, "resale-adapter-missing")

	// row、getErr 保存读取不存在主键的结果与失败原因。
	if row, getErr := repository.Get(ctx, userID, 9999); !errors.Is(getErr, resaleapp.ErrPurchaseNotFound) || row.ID != 0 {
		t.Fatalf("Get 应映射为 ErrPurchaseNotFound，got %+v err=%v", row, getErr)
	}
	// ghost 是指向不存在主键的更新内容。
	ghost := adapterSamplePurchase(userID)
	ghost.ID = 9999
	// updateErr 保存更新不存在主键的失败原因。
	if updateErr := repository.Update(ctx, ghost); !errors.Is(updateErr, resaleapp.ErrPurchaseNotFound) {
		t.Fatalf("Update 应映射为 ErrPurchaseNotFound，got err=%v", updateErr)
	}
	// deleteErr 保存删除不存在主键的失败原因。
	if deleteErr := repository.Delete(ctx, userID, 9999); !errors.Is(deleteErr, resaleapp.ErrPurchaseNotFound) {
		t.Fatalf("Delete 应映射为 ErrPurchaseNotFound，got err=%v", deleteErr)
	}
	// floorCents、floorErr 保存未命中底价查询的结果与失败原因。
	if floorCents, floorErr := repository.FloorByListedItem(ctx, "acc1", "item-absent"); !errors.Is(floorErr, resaleapp.ErrNoFloor) || floorCents != 0 {
		t.Fatalf("底价未命中应映射为 ErrNoFloor，got %d err=%v", floorCents, floorErr)
	}
	// settings、settingsErr 保存从未设置成本参数的读取结果与失败原因。
	if settings, settingsErr := repository.GetCostSettings(ctx, userID); !errors.Is(settingsErr, resaleapp.ErrCostSettingsNotFound) || settings.UserID != 0 {
		t.Fatalf("成本参数未设置应映射为 ErrCostSettingsNotFound，got %+v err=%v", settings, settingsErr)
	}
}

// TestResaleRepositoryCostSettingsRoundTrip 验证成本参数经适配器读写一致。
func TestResaleRepositoryCostSettingsRoundTrip(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是待测适配器。
	repository := NewResaleRepository(store)
	// userID 是参数归属用户。
	userID := seedResaleAdapterUser(t, store, "resale-adapter-cost")

	// input 是待写入的成本参数。
	input := resaleapp.CostSettings{
		UserID: userID, PlatformFeeBps: 500, ReturnLossBps: 300,
		DefaultSellShippingCents: 800, DefaultTargetProfitCents: 2000, UpdatedAtUnix: 1700000000,
	}
	// upsertErr 保存写入成本参数的失败原因。
	if upsertErr := repository.UpsertCostSettings(ctx, input); upsertErr != nil {
		t.Fatalf("UpsertCostSettings: %v", upsertErr)
	}
	// got、getErr 保存读回结果与失败原因。
	got, getErr := repository.GetCostSettings(ctx, userID)
	if getErr != nil || got != input {
		t.Fatalf("成本参数读回不符:\n got=%+v\nwant=%+v err=%v", got, input, getErr)
	}
}

// TestResaleRepositoryPropagatesDatabaseErrors 验证数据库关闭后错误原样传播，不被映射成「不存在」。
func TestResaleRepositoryPropagatesDatabaseErrors(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是待测适配器。
	repository := NewResaleRepository(store)
	// userID 是采购单归属用户。
	userID := seedResaleAdapterUser(t, store, "resale-adapter-closed")
	// id、err 保存采购单主键与写入错误。
	id, err := repository.Create(ctx, adapterSamplePurchase(userID))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// 提前关闭数据库，使后续调用全部命中连接错误。
	cleanup()

	// list、listErr 保存列表结果与失败原因。
	if list, listErr := repository.List(ctx, userID, ""); listErr == nil || list != nil {
		t.Fatalf("关闭后 List 应报错，got %+v err=%v", list, listErr)
	}
	// row、getErr 保存读取结果与失败原因。
	if row, getErr := repository.Get(ctx, userID, id); getErr == nil || row.ID != 0 {
		t.Fatalf("关闭后 Get 应报错，got %+v err=%v", row, getErr)
	}
	// newID、createErr 保存写入结果与失败原因。
	if newID, createErr := repository.Create(ctx, adapterSamplePurchase(userID)); createErr == nil || newID != 0 {
		t.Fatalf("关闭后 Create 应报错，got id=%d err=%v", newID, createErr)
	}
	// update 是更新内容。
	update := adapterSamplePurchase(userID)
	update.ID = id
	// updateErr 保存更新失败原因；连接错误不得被误映射成「不存在」。
	if updateErr := repository.Update(ctx, update); updateErr == nil || errors.Is(updateErr, resaleapp.ErrPurchaseNotFound) {
		t.Fatalf("关闭后 Update 应传播原始错误，got err=%v", updateErr)
	}
	// deleteErr 保存删除失败原因。
	if deleteErr := repository.Delete(ctx, userID, id); deleteErr == nil || errors.Is(deleteErr, resaleapp.ErrPurchaseNotFound) {
		t.Fatalf("关闭后 Delete 应传播原始错误，got err=%v", deleteErr)
	}
	// floorCents、floorErr 保存底价查询结果与失败原因。
	if floorCents, floorErr := repository.FloorByListedItem(ctx, "acc1", "item-1"); floorErr == nil || errors.Is(floorErr, resaleapp.ErrNoFloor) || floorCents != 0 {
		t.Fatalf("关闭后底价查询应传播原始错误，got %d err=%v", floorCents, floorErr)
	}
	// settings、settingsErr 保存成本参数读取结果与失败原因。
	if settings, settingsErr := repository.GetCostSettings(ctx, userID); settingsErr == nil || errors.Is(settingsErr, resaleapp.ErrCostSettingsNotFound) || settings.UserID != 0 {
		t.Fatalf("关闭后成本参数读取应传播原始错误，got %+v err=%v", settings, settingsErr)
	}
	// upsertErr 保存成本参数写入失败原因。
	if upsertErr := repository.UpsertCostSettings(ctx, resaleapp.CostSettings{UserID: userID, UpdatedAtUnix: 1}); upsertErr == nil {
		t.Fatal("关闭后成本参数写入应报错")
	}
}

// TestResaleRepositoryModelConversions 验证模型转换函数逐字段保真，不丢字段也不改类型。
func TestResaleRepositoryModelConversions(t *testing.T) {
	// app 是应用层采购单。
	app := adapterSamplePurchase(7)
	// row 是它的数据库行表示。
	row := resalePurchaseRow(app)
	// back 是从数据库行转回的应用层采购单。
	back := resalePurchaseModel(row)
	if back != app {
		t.Fatalf("往返转换丢失字段:\n got=%+v\nwant=%+v", back, app)
	}
}
