package adapter

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// seedManagedRepriceFixture 在适配器测试库里创建两个用户及其账号，返回主用户、主用户采购单与另一用户主键。
// 主用户的采购单处于在售状态并绑定账号 mreprice-acc-a 与商品 mreprice-item-a，供策略、熔断与事实读取共用；
// 另一用户只拥有独立账号 mreprice-acc-b，用于验证跨用户隔离。
func seedManagedRepriceFixture(t *testing.T, store *db.Store) (int64, int64, int64) {
	t.Helper()
	// ctx 是夹具写入使用的上下文。
	ctx := context.Background()
	// ownerID 是主用户主键，所有被测数据都归属该用户。
	ownerID := seedResaleAdapterUser(t, store, "managed-reprice-owner")
	// purchase 是主用户的在售采购单，底价与预期价固定以便断言参考价回退。
	purchase := adapterSamplePurchase(ownerID)
	purchase.Status = "listed"
	purchase.ListedCookieID = "mreprice-acc-a"
	purchase.ListedItemID = "mreprice-item-a"
	purchase.ExpectedPriceCents = 18000
	purchase.FloorPriceCents = 14457
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := NewResaleRepository(store).Create(ctx, purchase)
	if purchaseErr != nil || purchaseID == 0 {
		t.Fatalf("创建在售采购单失败: id=%d err=%v", purchaseID, purchaseErr)
	}
	// ownerCookieErr 保存主用户账号写入失败原因。
	ownerCookieErr := store.Cookies.Save(ctx, "mreprice-acc-a", "unb=1; _m_h5_tk=tk; havana_lgc2_77=lgc;", ownerID)
	if ownerCookieErr != nil {
		t.Fatalf("写入主用户账号失败: %v", ownerCookieErr)
	}
	// otherID 是另一用户主键，只拥有独立账号。
	otherID := seedResaleAdapterUser(t, store, "managed-reprice-other")
	// otherCookieErr 保存另一用户账号写入失败原因。
	otherCookieErr := store.Cookies.Save(ctx, "mreprice-acc-b", "unb=1; _m_h5_tk=tk; havana_lgc2_77=lgc;", otherID)
	if otherCookieErr != nil {
		t.Fatalf("写入另一用户账号失败: %v", otherCookieErr)
	}
	return ownerID, purchaseID, otherID
}

// newManagedRepriceRepository 基于测试库构造待测仓储，并在构造失败时终止测试。
func newManagedRepriceRepository(t *testing.T, store *db.Store) *ResaleManagedRepriceRepository {
	t.Helper()
	// repository 是待测的托管降价适配器仓储。
	repository := NewResaleManagedRepriceRepository(store)
	if repository == nil {
		t.Fatalf("已装配 ResaleManagedReprice 表入口时构造器不得返回 nil")
	}
	return repository
}

// managedRepriceSamplePolicy 返回一条字段齐全的应用层托管策略；主键与时间戳由调用方按需覆盖。
func managedRepriceSamplePolicy(userID, purchaseID int64) resaleapp.ManagedPolicy {
	return resaleapp.ManagedPolicy{
		UserID: userID, PurchaseID: purchaseID, CookieID: "mreprice-acc-a", ItemID: "mreprice-item-a",
		MinPriceCents: 15000, MaxSingleDropBps: 300, MinIntervalDays: 3, Enabled: true,
	}
}

// requireManagedPolicyEqual 断言应用层策略与期望值逐字段一致。
// got 是实际读回的策略，want 是期望值；任何字段不符都表示往返丢字段或转换错位。
func requireManagedPolicyEqual(t *testing.T, got, want resaleapp.ManagedPolicy) {
	t.Helper()
	if got != want {
		t.Fatalf("策略与期望值不一致:\n got=%+v\nwant=%+v", got, want)
	}
}

// requireManagedCircuitEqual 断言应用层熔断记录与期望值逐字段一致。
// got 是实际读回的熔断记录，want 是期望值。
func requireManagedCircuitEqual(t *testing.T, got, want resaleapp.ManagedCircuit) {
	t.Helper()
	if got != want {
		t.Fatalf("熔断记录与期望值不一致:\n got=%+v\nwant=%+v", got, want)
	}
}

// TestResaleManagedRepriceRepositoryFactoryNilBranches 验证两个工厂函数在依赖缺失时返回 nil 而不是 panic，
// 组合根据此判定托管能力未装配并保持端口为 nil。
func TestResaleManagedRepriceRepositoryFactoryNilBranches(t *testing.T) {
	if NewResaleManagedRepriceRepository(nil) != nil {
		t.Fatalf("nil store 构造器必须返回 nil")
	}
	if NewResaleManagedRepriceRepository(&db.Store{}) != nil {
		t.Fatalf("缺少 ResaleManagedReprice 表入口时构造器必须返回 nil")
	}
	if (*ResaleDependencies)(nil).NewResaleManagedRepriceRepository() != nil {
		t.Fatalf("nil ResaleDependencies 工厂必须返回 nil")
	}
	if (&ResaleDependencies{}).NewResaleManagedRepriceRepository() != nil {
		t.Fatalf("store 为 nil 的 ResaleDependencies 工厂必须返回 nil")
	}
	// bareStore 是未装配表入口的空 store，用于验证工厂对表入口缺失同样返回 nil。
	bareStore := &db.Store{}
	if (&ResaleDependencies{store: bareStore}).NewResaleManagedRepriceRepository() != nil {
		t.Fatalf("store 缺少 ResaleManagedReprice 表入口时工厂必须返回 nil")
	}
}

// TestResaleManagedRepriceRepositoryFactoryWiresStore 验证依赖集合工厂与直接构造器指向同一个底层 store。
func TestResaleManagedRepriceRepositoryFactoryWiresStore(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// repository 是经依赖集合工厂构造的仓储。
	repository := (&ResaleDependencies{store: store}).NewResaleManagedRepriceRepository()
	if repository == nil || repository.store != store {
		t.Fatalf("工厂必须构造出指向原 store 的仓储: %+v", repository)
	}
}

// TestResaleManagedRepriceRepositoryRejectsUninitializedStore 验证未装配或空指针时全部 18 个端口方法都拒绝且不触碰数据库。
func TestResaleManagedRepriceRepositoryRejectsUninitializedStore(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// cases 是「名称、仓储实例」组合，覆盖空指针、空 store 与缺失表入口三种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// repository 是待测仓储实例。
		repository *ResaleManagedRepriceRepository
	}{
		{name: "空指针仓储", repository: nil},
		{name: "空 store", repository: &ResaleManagedRepriceRepository{}},
		{name: "store 缺少表入口", repository: &ResaleManagedRepriceRepository{store: &db.Store{}}},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// repository 是当前待测仓储。
			repository := testCase.repository
			// circuit 是写入熔断时携带的事实。
			circuit := resaleapp.ManagedCircuit{UserID: 1, CookieID: "c"}
			// wantErr 断言方法返回非 nil 错误；name 用于定位失败方法。
			wantErr := func(name string, err error) {
				t.Helper()
				if err == nil {
					t.Fatalf("%s 在未装配时必须返回错误", name)
				}
			}
			// value、settingErr 保存设置读取结果。
			value, settingErr := repository.GetManagedSetting(ctx, 1, "k")
			wantErr("GetManagedSetting", settingErr)
			if value != "" {
				t.Fatalf("GetManagedSetting 未装配时不得返回值: %q", value)
			}
			wantErr("SetManagedSetting", repository.SetManagedSetting(ctx, 1, "k", "v"))
			// views、listErr 保存策略列表结果。
			views, listErr := repository.ListManagedPoliciesWithPurchase(ctx, 1, false, 10)
			wantErr("ListManagedPoliciesWithPurchase", listErr)
			if views != nil {
				t.Fatalf("ListManagedPoliciesWithPurchase 未装配时不得返回切片: %+v", views)
			}
			// view、viewErr 保存单条策略读取结果。
			view, viewErr := repository.GetManagedPolicyWithPurchase(ctx, 1, 1)
			wantErr("GetManagedPolicyWithPurchase", viewErr)
			if view.Policy.ID != 0 {
				t.Fatalf("GetManagedPolicyWithPurchase 未装配时不得返回视图: %+v", view)
			}
			// saved、upsertErr 保存策略写入结果。
			saved, upsertErr := repository.UpsertManagedPolicyRow(ctx, managedRepriceSamplePolicy(1, 1), 1)
			wantErr("UpsertManagedPolicyRow", upsertErr)
			if saved.ID != 0 {
				t.Fatalf("UpsertManagedPolicyRow 未装配时不得返回策略: %+v", saved)
			}
			wantErr("SetManagedPolicyEnabled", repository.SetManagedPolicyEnabled(ctx, 1, 1, false, 1))
			// circuits、circuitsErr 保存熔断列表结果。
			circuits, circuitsErr := repository.ListManagedCircuits(ctx, 1)
			wantErr("ListManagedCircuits", circuitsErr)
			if circuits != nil {
				t.Fatalf("ListManagedCircuits 未装配时不得返回切片: %+v", circuits)
			}
			// gotCircuit、found、circuitErr 保存单条熔断读取结果。
			gotCircuit, found, circuitErr := repository.GetManagedCircuit(ctx, 1, "c")
			wantErr("GetManagedCircuit", circuitErr)
			if found || gotCircuit.ID != 0 {
				t.Fatalf("GetManagedCircuit 未装配时不得命中: %+v found=%v", gotCircuit, found)
			}
			// tripped、tripErr 保存熔断写入结果。
			tripped, tripErr := repository.TripManagedCircuit(ctx, circuit)
			wantErr("TripManagedCircuit", tripErr)
			if tripped.ID != 0 {
				t.Fatalf("TripManagedCircuit 未装配时不得返回记录: %+v", tripped)
			}
			// reset、resetErr 保存熔断复位结果。
			reset, resetErr := repository.ResetManagedCircuit(ctx, 1, "c", 1)
			wantErr("ResetManagedCircuit", resetErr)
			if reset.ID != 0 {
				t.Fatalf("ResetManagedCircuit 未装配时不得返回记录: %+v", reset)
			}
			// owned、ownedErr 保存账号归属判断结果。
			owned, ownedErr := repository.CookieOwnedByUser(ctx, 1, "c")
			wantErr("CookieOwnedByUser", ownedErr)
			if owned {
				t.Fatalf("CookieOwnedByUser 未装配时不得返回 true")
			}
			// purchase、purchaseErr 保存采购单读取结果。
			purchase, purchaseErr := repository.GetPurchase(ctx, 1, 1)
			wantErr("GetPurchase", purchaseErr)
			if purchase.ID != 0 {
				t.Fatalf("GetPurchase 未装配时不得返回采购单: %+v", purchase)
			}
			// floor、floorErr 保存底价读取结果。
			floor, floorErr := repository.FloorByListedItem(ctx, "c", "i")
			wantErr("FloorByListedItem", floorErr)
			if floor != 0 {
				t.Fatalf("FloorByListedItem 未装配时不得返回底价: %d", floor)
			}
			// ref、lastContact、refErr 保存参考价读取结果。
			ref, lastContact, refErr := repository.GetReferencePriceAndLastContact(ctx, 1, "c", "i", 1, 100)
			wantErr("GetReferencePriceAndLastContact", refErr)
			if ref != 0 || lastContact != 0 {
				t.Fatalf("GetReferencePriceAndLastContact 未装配时不得返回数值: ref=%d last=%d", ref, lastContact)
			}
			// polish、polishErr 保存擦亮状态读取结果。
			polish, polishErr := repository.ListAccountPolish(ctx, 1, "c")
			wantErr("ListAccountPolish", polishErr)
			if polish.Enabled || polish.LastPolishAt != 0 || polish.LastPolishDate != "" {
				t.Fatalf("ListAccountPolish 未装配时不得返回状态: %+v", polish)
			}
			// messages、messagesErr 保存买家消息读取结果。
			messages, messagesErr := repository.ListBuyerMessages(ctx, 1, "c", "i", 10)
			wantErr("ListBuyerMessages", messagesErr)
			if messages != nil {
				t.Fatalf("ListBuyerMessages 未装配时不得返回切片: %+v", messages)
			}
			// facts、factsErr 保存文案事实读取结果。
			facts, factsErr := repository.GetCopyFacts(ctx, 1, "c", "i")
			wantErr("GetCopyFacts", factsErr)
			if facts.Title != "" || facts.Description != "" || facts.SyncedContext != "" {
				t.Fatalf("GetCopyFacts 未装配时不得返回事实: %+v", facts)
			}
			// inspection、inspectionErr 保存验货读取结果。
			inspection, inspectionErr := repository.LatestInspection(ctx, 1, 1)
			wantErr("LatestInspection", inspectionErr)
			if inspection.ID != 0 {
				t.Fatalf("LatestInspection 未装配时不得返回验货: %+v", inspection)
			}
		})
	}
}

// TestResaleManagedRepriceRepositoryManagedSettingRoundTrip 验证设置读写往返、覆盖与无记录返回空串。
func TestResaleManagedRepriceRepositoryManagedSettingRoundTrip(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是设置归属用户。
	userID := seedResaleAdapterUser(t, store, "managed-reprice-setting")
	// repository 是待测仓储。
	repository := newManagedRepriceRepository(t, store)

	// value、err 保存未设置任何值时的读取结果；必须为空串且不报错。
	value, err := repository.GetManagedSetting(ctx, userID, "resale_managed_reprice_enabled")
	if err != nil || value != "" {
		t.Fatalf("无记录设置必须返回空串与 nil: value=%q err=%v", value, err)
	}
	// setErr 保存首次写入失败原因。
	setErr := repository.SetManagedSetting(ctx, userID, "resale_managed_reprice_enabled", "true")
	if setErr != nil {
		t.Fatalf("写入设置失败: %v", setErr)
	}
	// stored、getErr 保存写入后的读取结果。
	stored, getErr := repository.GetManagedSetting(ctx, userID, "resale_managed_reprice_enabled")
	if getErr != nil || stored != "true" {
		t.Fatalf("设置往返不一致: value=%q err=%v", stored, getErr)
	}
	// overwriteErr 保存覆盖写入失败原因。
	overwriteErr := repository.SetManagedSetting(ctx, userID, "resale_managed_reprice_enabled", "false")
	if overwriteErr != nil {
		t.Fatalf("覆盖设置失败: %v", overwriteErr)
	}
	// overwritten、overwriteGetErr 保存覆盖后的读取结果。
	overwritten, overwriteGetErr := repository.GetManagedSetting(ctx, userID, "resale_managed_reprice_enabled")
	if overwriteGetErr != nil || overwritten != "false" {
		t.Fatalf("设置覆盖后读取不一致: value=%q err=%v", overwritten, overwriteGetErr)
	}
	// otherValue、otherErr 保存另一用户读取同名键的结果；设置按用户隔离，必须为空串。
	otherValue, otherErr := repository.GetManagedSetting(ctx, userID+1000, "resale_managed_reprice_enabled")
	if otherErr != nil || otherValue != "" {
		t.Fatalf("他人设置必须隔离为空串: value=%q err=%v", otherValue, otherErr)
	}
}

// TestResaleManagedRepriceRepositoryPolicyRoundTrip 验证策略 upsert 保留创建时间、刷新更新时间，
// 并验证单条读取、列表排序与启用过滤；同时确认 nil 上下文被兜底为 Background。
func TestResaleManagedRepriceRepositoryPolicyRoundTrip(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID、_ 是夹具返回的主用户、采购单与另一用户。
	userID, purchaseID, _ := seedManagedRepriceFixture(t, store)
	// repository 是待测仓储。
	repository := newManagedRepriceRepository(t, store)

	// created、createErr 保存首次 upsert 结果；传入 CreatedAtUnix=0 应被 nowUnix 填充。
	created, createErr := repository.UpsertManagedPolicyRow(ctx, managedRepriceSamplePolicy(userID, purchaseID), 1700000000)
	if createErr != nil {
		t.Fatalf("新建策略失败: %v", createErr)
	}
	if created.ID == 0 || created.CreatedAtUnix != 1700000000 || created.UpdatedAtUnix != 1700000000 {
		t.Fatalf("新建策略必须回填主键与时间戳: %+v", created)
	}
	// want 是期望落库的首版策略，主键取自返回值。
	want := managedRepriceSamplePolicy(userID, purchaseID)
	want.ID, want.CreatedAtUnix, want.UpdatedAtUnix = created.ID, 1700000000, 1700000000
	requireManagedPolicyEqual(t, created, want)

	// updatedInput 是再次 upsert 的入参：只改最低托管价与单次降幅，验证更新路径写入新值。
	updatedInput := managedRepriceSamplePolicy(userID, purchaseID)
	updatedInput.MinPriceCents = 16000
	updatedInput.MaxSingleDropBps = 500
	// updated、updateErr 保存再次 upsert 结果；创建时间必须保留、更新时间必须刷新、主键不变。
	updated, updateErr := repository.UpsertManagedPolicyRow(ctx, updatedInput, 1700000500)
	if updateErr != nil {
		t.Fatalf("更新策略失败: %v", updateErr)
	}
	if updated.ID != created.ID || updated.CreatedAtUnix != 1700000000 || updated.UpdatedAtUnix != 1700000500 {
		t.Fatalf("更新策略必须保留创建时间并刷新更新时间: %+v", updated)
	}
	if updated.MinPriceCents != 16000 || updated.MaxSingleDropBps != 500 {
		t.Fatalf("更新策略必须写入新字段值: %+v", updated)
	}

	// view、viewErr 保存单条联表读取结果；采购事实必须从采购单正确复制。
	view, viewErr := repository.GetManagedPolicyWithPurchase(ctx, userID, purchaseID)
	if viewErr != nil {
		t.Fatalf("读取策略视图失败: %v", viewErr)
	}
	requireManagedPolicyEqual(t, view.Policy, updated)
	if view.Title != "二手显示器" || view.PurchaseStatus != "listed" {
		t.Fatalf("视图必须复制采购单标题与状态: %+v", view)
	}
	if view.ListedCookieID != "mreprice-acc-a" || view.ListedItemID != "mreprice-item-a" {
		t.Fatalf("视图必须复制上架账号与商品标识: %+v", view)
	}
	if view.FloorPriceCents != 14457 || view.ExpectedPriceCents != 18000 {
		t.Fatalf("视图必须复制底价与预期价: %+v", view)
	}
	if view.ReferencePriceCents != 18000 {
		t.Fatalf("无改价事件与发布草稿时参考价必须回退预期价: %+v", view)
	}
	// CircuitOpen/PolishEnabled/EffectiveFloorCents 由应用层 enrich 填，适配器保持零值。
	if view.CircuitOpen || view.PolishEnabled || view.LastPolishAt != 0 || view.LastPolishDate != "" || view.EffectiveFloorCents != 0 {
		t.Fatalf("适配器不得越权填充熔断/擦亮/有效底价: %+v", view)
	}

	// disabled、disabledErr 保存停用开关结果；停用后 updated_at_unix 必须刷新。
	disabledErr := repository.SetManagedPolicyEnabled(ctx, userID, purchaseID, false, 1700000900)
	if disabledErr != nil {
		t.Fatalf("停用策略失败: %v", disabledErr)
	}
	// disabledView、disabledViewErr 保存停用后的读取结果。
	disabledView, disabledViewErr := repository.GetManagedPolicyWithPurchase(ctx, userID, purchaseID)
	if disabledViewErr != nil {
		t.Fatalf("读取停用后策略失败: %v", disabledViewErr)
	}
	if disabledView.Policy.Enabled || disabledView.Policy.UpdatedAtUnix != 1700000900 {
		t.Fatalf("停用必须写回 enabled=false 与新更新时间: %+v", disabledView.Policy)
	}
	// reEnabledErr 保存重新启用结果，供后续 enabledOnly 过滤断言使用。
	reEnabledErr := repository.SetManagedPolicyEnabled(ctx, userID, purchaseID, true, 1700001000)
	if reEnabledErr != nil {
		t.Fatalf("重新启用策略失败: %v", reEnabledErr)
	}

	// allViews、allErr 保存不过滤的列表；此时仅一条策略，且应反映重新启用后的最新状态。
	allViews, allErr := repository.ListManagedPoliciesWithPurchase(ctx, userID, false, 200)
	if allErr != nil || len(allViews) != 1 {
		t.Fatalf("列表应返回一条策略: %+v err=%v", allViews, allErr)
	}
	// reEnabledWant 是重新启用后期望的策略状态：开关为 true、更新时间取重新启用时刻。
	reEnabledWant := updated
	reEnabledWant.Enabled = true
	reEnabledWant.UpdatedAtUnix = 1700001000
	requireManagedPolicyEqual(t, allViews[0].Policy, reEnabledWant)

	// secondPurchase 是同用户另一条在售采购单，用于验证列表按 ID 升序与 enabledOnly 过滤。
	secondPurchase := adapterSamplePurchase(userID)
	secondPurchase.Status = "listed"
	secondPurchase.ListedCookieID = "mreprice-acc-a"
	secondPurchase.ListedItemID = "mreprice-item-b"
	// secondPurchaseID、secondCreateErr 保存第二条采购单主键与写入失败原因。
	secondPurchaseID, secondCreateErr := NewResaleRepository(store).Create(ctx, secondPurchase)
	if secondCreateErr != nil || secondPurchaseID == 0 {
		t.Fatalf("创建第二条采购单失败: id=%d err=%v", secondPurchaseID, secondCreateErr)
	}
	// secondPolicy 是第二条采购单的停用策略。
	secondPolicy := managedRepriceSamplePolicy(userID, secondPurchaseID)
	secondPolicy.ItemID = "mreprice-item-b"
	secondPolicy.Enabled = false
	// secondSaved、secondErr 保存第二条策略写入结果。
	secondSaved, secondErr := repository.UpsertManagedPolicyRow(ctx, secondPolicy, 1700002000)
	if secondErr != nil {
		t.Fatalf("写入第二条策略失败: %v", secondErr)
	}
	if secondSaved.ID <= created.ID {
		t.Fatalf("第二条策略主键必须递增: first=%d second=%d", created.ID, secondSaved.ID)
	}
	// enabledViews、enabledErr 保存 enabledOnly 列表；必须只剩第一条已启用策略。
	enabledViews, enabledErr := repository.ListManagedPoliciesWithPurchase(ctx, userID, true, 200)
	if enabledErr != nil || len(enabledViews) != 1 || enabledViews[0].Policy.ID != created.ID {
		t.Fatalf("enabledOnly 列表必须只含启用策略: %+v err=%v", enabledViews, enabledErr)
	}
	// orderedViews、orderedErr 保存全量列表；两条策略必须按 ID 升序。
	orderedViews, orderedErr := repository.ListManagedPoliciesWithPurchase(ctx, userID, false, 200)
	if orderedErr != nil || len(orderedViews) != 2 {
		t.Fatalf("全量列表应返回两条策略: %+v err=%v", orderedViews, orderedErr)
	}
	if orderedViews[0].Policy.ID != created.ID || orderedViews[1].Policy.ID != secondSaved.ID {
		t.Fatalf("列表必须按 ID 升序: %+v", orderedViews)
	}

	// nilCtx 是刻意保持为 nil 的上下文变量，用于验证被测方法的空上下文兜底分支并避免字面量 nil 触发 SA1012。
	var nilCtx context.Context
	// nilCtxView、nilCtxErr 保存 nil 上下文下的读取结果；必须被兜底为 Background 正常返回。
	nilCtxView, nilCtxErr := repository.GetManagedPolicyWithPurchase(nilCtx, userID, purchaseID)
	if nilCtxErr != nil || nilCtxView.Policy.ID != created.ID {
		t.Fatalf("nil 上下文必须被兜底: %+v err=%v", nilCtxView, nilCtxErr)
	}
}

// TestResaleManagedRepriceRepositoryPolicyNotFoundMapping 验证策略不存在或属于他人时映射为 ErrManagedPolicyNotFound，
// 列表无数据时返回非 nil 空切片。
func TestResaleManagedRepriceRepositoryPolicyNotFoundMapping(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID、otherID 是夹具返回的主用户、采购单与另一用户。
	userID, purchaseID, otherID := seedManagedRepriceFixture(t, store)
	// repository 是待测仓储。
	repository := newManagedRepriceRepository(t, store)
	// saved、savedErr 保存主用户策略写入结果。
	saved, savedErr := repository.UpsertManagedPolicyRow(ctx, managedRepriceSamplePolicy(userID, purchaseID), 1700000000)
	if savedErr != nil || saved.ID == 0 {
		t.Fatalf("写入策略失败: id=%d err=%v", saved.ID, savedErr)
	}

	// view、viewErr 保存读取不存在采购单策略的结果。
	view, viewErr := repository.GetManagedPolicyWithPurchase(ctx, userID, purchaseID+999)
	if !errors.Is(viewErr, resaleapp.ErrManagedPolicyNotFound) || view.Policy.ID != 0 {
		t.Fatalf("不存在的策略必须映射为 ErrManagedPolicyNotFound: %+v err=%v", view, viewErr)
	}
	// otherView、otherViewErr 保存他人视角读取同一采购单的结果；必须因用户隔离而不命中。
	otherView, otherViewErr := repository.GetManagedPolicyWithPurchase(ctx, otherID, purchaseID)
	if !errors.Is(otherViewErr, resaleapp.ErrManagedPolicyNotFound) || otherView.Policy.ID != 0 {
		t.Fatalf("他人读取策略必须映射为 ErrManagedPolicyNotFound: %+v err=%v", otherView, otherViewErr)
	}
	// enableErr 保存停用不存在策略的结果。
	enableErr := repository.SetManagedPolicyEnabled(ctx, userID, purchaseID+999, false, 1700000000)
	if !errors.Is(enableErr, resaleapp.ErrManagedPolicyNotFound) {
		t.Fatalf("停用不存在的策略必须映射为 ErrManagedPolicyNotFound: %v", enableErr)
	}
	// otherEnableErr 保存他人停用同一策略的结果。
	otherEnableErr := repository.SetManagedPolicyEnabled(ctx, otherID, purchaseID, false, 1700000000)
	if !errors.Is(otherEnableErr, resaleapp.ErrManagedPolicyNotFound) {
		t.Fatalf("他人停用策略必须映射为 ErrManagedPolicyNotFound: %v", otherEnableErr)
	}
	// otherViews、otherListErr 保存他人视角的策略列表；必须为非 nil 空切片。
	otherViews, otherListErr := repository.ListManagedPoliciesWithPurchase(ctx, otherID, false, 200)
	if otherListErr != nil || otherViews == nil || len(otherViews) != 0 {
		t.Fatalf("他人策略列表必须为非 nil 空切片: %+v err=%v", otherViews, otherListErr)
	}
}

// TestResaleManagedRepriceRepositoryCircuitRoundTrip 验证熔断触发、读取、列表、复位的完整往返，
// 以及无行读取返回 (零值, false, nil)、复位无行映射 ErrManagedCircuitNotFound。
func TestResaleManagedRepriceRepositoryCircuitRoundTrip(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID、otherID 是夹具返回的主用户、采购单与另一用户。
	userID, purchaseID, otherID := seedManagedRepriceFixture(t, store)
	// repository 是待测仓储。
	repository := newManagedRepriceRepository(t, store)

	// empty、found、emptyErr 保存无行时的读取结果。
	empty, found, emptyErr := repository.GetManagedCircuit(ctx, userID, "mreprice-acc-a")
	if emptyErr != nil || found || empty.ID != 0 || empty.CookieID != "" {
		t.Fatalf("无熔断记录必须返回 (零值,false,nil): %+v found=%v err=%v", empty, found, emptyErr)
	}
	// emptyList、emptyListErr 保存无行时的列表结果；必须为非 nil 空切片。
	emptyList, emptyListErr := repository.ListManagedCircuits(ctx, userID)
	if emptyListErr != nil || emptyList == nil || len(emptyList) != 0 {
		t.Fatalf("无熔断记录时列表必须为非 nil 空切片: %+v err=%v", emptyList, emptyListErr)
	}
	// resetMissing、resetMissingErr 保存复位从未熔断账号的结果；必须映射为 ErrManagedCircuitNotFound。
	resetMissing, resetMissingErr := repository.ResetManagedCircuit(ctx, userID, "mreprice-acc-a", 1700000000)
	if !errors.Is(resetMissingErr, resaleapp.ErrManagedCircuitNotFound) || resetMissing.ID != 0 {
		t.Fatalf("复位不存在的熔断必须映射为 ErrManagedCircuitNotFound: %+v err=%v", resetMissing, resetMissingErr)
	}

	// tripInput 是首次熔断携带的事实。
	tripInput := resaleapp.ManagedCircuit{
		UserID: userID, CookieID: "mreprice-acc-a", CircuitOpen: true,
		Reason: "托管改价结果不确定，已保守熔断", TriggerPurchaseID: purchaseID, TrippedAtUnix: 1700000100,
	}
	// tripped、tripErr 保存首次熔断写入结果。
	tripped, tripErr := repository.TripManagedCircuit(ctx, tripInput)
	if tripErr != nil {
		t.Fatalf("触发熔断失败: %v", tripErr)
	}
	if tripped.ID == 0 || !tripped.CircuitOpen || tripped.ResetAtUnix != 0 {
		t.Fatalf("首次熔断必须打开且未复位: %+v", tripped)
	}
	// wantTripped 是期望落库的熔断记录；底层以触发时间回退空的更新时间。
	wantTripped := tripInput
	wantTripped.ID = tripped.ID
	wantTripped.UpdatedAtUnix = 1700000100
	requireManagedCircuitEqual(t, tripped, wantTripped)

	// got、gotFound、gotErr 保存触发后的读取结果。
	got, gotFound, gotErr := repository.GetManagedCircuit(ctx, userID, "mreprice-acc-a")
	if gotErr != nil || !gotFound {
		t.Fatalf("触发后必须能读到熔断记录: found=%v err=%v", gotFound, gotErr)
	}
	requireManagedCircuitEqual(t, got, wantTripped)

	// otherGot、otherFound、otherErr 保存他人视角读取同一账号的结果；必须因用户隔离而不命中。
	otherGot, otherFound, otherErr := repository.GetManagedCircuit(ctx, otherID, "mreprice-acc-a")
	if otherErr != nil || otherFound || otherGot.ID != 0 {
		t.Fatalf("他人读取熔断必须不命中: %+v found=%v err=%v", otherGot, otherFound, otherErr)
	}

	// retripped、retripErr 保存再次熔断结果；必须更新触发时间并清空复位时间，主键不变。
	retripped, retripErr := repository.TripManagedCircuit(ctx, resaleapp.ManagedCircuit{
		UserID: userID, CookieID: "mreprice-acc-a", CircuitOpen: true,
		Reason: "第二次熔断", TriggerPurchaseID: purchaseID, TrippedAtUnix: 1700000200,
	})
	if retripErr != nil {
		t.Fatalf("再次触发熔断失败: %v", retripErr)
	}
	if retripped.ID != tripped.ID || retripped.TrippedAtUnix != 1700000200 || retripped.Reason != "第二次熔断" {
		t.Fatalf("再次熔断必须更新原因与触发时间且主键不变: %+v", retripped)
	}

	// reset、resetErr 保存人工复位结果；必须关闭熔断、记录复位时间并保留原因与触发时间。
	reset, resetErr := repository.ResetManagedCircuit(ctx, userID, "mreprice-acc-a", 1700000300)
	if resetErr != nil {
		t.Fatalf("复位熔断失败: %v", resetErr)
	}
	if reset.CircuitOpen || reset.ResetAtUnix != 1700000300 || reset.UpdatedAtUnix != 1700000300 {
		t.Fatalf("复位必须关闭熔断并记录复位时间: %+v", reset)
	}
	if reset.Reason != "第二次熔断" || reset.TrippedAtUnix != 1700000200 {
		t.Fatalf("复位必须保留原因与触发时间: %+v", reset)
	}
	// resetAgain、resetAgainErr 保存重复复位结果；必须幂等成功。
	resetAgain, resetAgainErr := repository.ResetManagedCircuit(ctx, userID, "mreprice-acc-a", 1700000400)
	if resetAgainErr != nil || resetAgain.ID != reset.ID || resetAgain.ResetAtUnix != 1700000400 {
		t.Fatalf("重复复位必须幂等: %+v err=%v", resetAgain, resetAgainErr)
	}
	// otherReset、otherResetErr 保存他人复位该账号的结果；必须映射为 ErrManagedCircuitNotFound。
	_, otherResetErr := repository.ResetManagedCircuit(ctx, otherID, "mreprice-acc-a", 1700000500)
	if !errors.Is(otherResetErr, resaleapp.ErrManagedCircuitNotFound) {
		t.Fatalf("他人复位熔断必须映射为 ErrManagedCircuitNotFound: %v", otherResetErr)
	}

	// otherTripped、otherTripErr 保存另一用户在自己账号上的熔断，用于验证列表按账号排序且用户隔离。
	otherTripped, otherTripErr := repository.TripManagedCircuit(ctx, resaleapp.ManagedCircuit{
		UserID: otherID, CookieID: "mreprice-acc-b", CircuitOpen: true,
		Reason: "他人熔断", TrippedAtUnix: 1700000600,
	})
	if otherTripErr != nil || otherTripped.ID == 0 {
		t.Fatalf("写入他人熔断失败: %+v err=%v", otherTripped, otherTripErr)
	}
	// circuits、circuitsErr 保存主用户的熔断列表；必须只含自己的记录且含已复位历史行。
	circuits, circuitsErr := repository.ListManagedCircuits(ctx, userID)
	if circuitsErr != nil || len(circuits) != 1 {
		t.Fatalf("主用户熔断列表必须只含自己的一条记录: %+v err=%v", circuits, circuitsErr)
	}
	requireManagedCircuitEqual(t, circuits[0], resetAgain)
	// otherCircuits、otherCircuitsErr 保存另一用户的列表；必须只含其自己的熔断。
	otherCircuits, otherCircuitsErr := repository.ListManagedCircuits(ctx, otherID)
	if otherCircuitsErr != nil || len(otherCircuits) != 1 || otherCircuits[0].CookieID != "mreprice-acc-b" {
		t.Fatalf("他人熔断列表必须隔离: %+v err=%v", otherCircuits, otherCircuitsErr)
	}
}

// TestResaleManagedRepriceRepositoryCookieOwnedByUser 验证账号归属判断：本用户 true、他人 false、不存在 false。
func TestResaleManagedRepriceRepositoryCookieOwnedByUser(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、_、otherID 是夹具返回的主用户、采购单与另一用户。
	userID, _, otherID := seedManagedRepriceFixture(t, store)
	// repository 是待测仓储。
	repository := newManagedRepriceRepository(t, store)

	// owned、ownedErr 保存本用户对自己账号的归属判断。
	owned, ownedErr := repository.CookieOwnedByUser(ctx, userID, "mreprice-acc-a")
	if ownedErr != nil || !owned {
		t.Fatalf("本用户账号必须归属为 true: owned=%v err=%v", owned, ownedErr)
	}
	// otherOwned、otherOwnedErr 保存他人视角判断同一账号的结果。
	otherOwned, otherOwnedErr := repository.CookieOwnedByUser(ctx, otherID, "mreprice-acc-a")
	if otherOwnedErr != nil || otherOwned {
		t.Fatalf("他人账号必须归属为 false: owned=%v err=%v", otherOwned, otherOwnedErr)
	}
	// missingOwned、missingErr 保存不存在账号的归属判断。
	missingOwned, missingErr := repository.CookieOwnedByUser(ctx, userID, "mreprice-acc-missing")
	if missingErr != nil || missingOwned {
		t.Fatalf("不存在的账号必须归属为 false: owned=%v err=%v", missingOwned, missingErr)
	}
}

// TestResaleManagedRepriceRepositoryFactsSentinels 验证采购单、底价、验货三个委托方法透传既有哨兵错误。
func TestResaleManagedRepriceRepositoryFactsSentinels(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID、otherID 是夹具返回的主用户、采购单与另一用户。
	userID, purchaseID, otherID := seedManagedRepriceFixture(t, store)
	// repository 是待测仓储。
	repository := newManagedRepriceRepository(t, store)

	// purchase、purchaseErr 保存读取本用户采购单的结果。
	purchase, purchaseErr := repository.GetPurchase(ctx, userID, purchaseID)
	if purchaseErr != nil || purchase.ID != purchaseID || purchase.Status != "listed" {
		t.Fatalf("读取采购单失败: %+v err=%v", purchase, purchaseErr)
	}
	// missingPurchase、missingPurchaseErr 保存读取不存在采购单的结果。
	missingPurchase, missingPurchaseErr := repository.GetPurchase(ctx, userID, purchaseID+999)
	if !errors.Is(missingPurchaseErr, resaleapp.ErrPurchaseNotFound) || missingPurchase.ID != 0 {
		t.Fatalf("不存在的采购单必须映射为 ErrPurchaseNotFound: %+v err=%v", missingPurchase, missingPurchaseErr)
	}
	// otherPurchase、otherPurchaseErr 保存他人视角读取同一采购单的结果。
	otherPurchase, otherPurchaseErr := repository.GetPurchase(ctx, otherID, purchaseID)
	if !errors.Is(otherPurchaseErr, resaleapp.ErrPurchaseNotFound) || otherPurchase.ID != 0 {
		t.Fatalf("他人读取采购单必须映射为 ErrPurchaseNotFound: %+v err=%v", otherPurchase, otherPurchaseErr)
	}

	// floor、floorErr 保存读取在售商品底价的结果；必须等于采购单冻结底价。
	floor, floorErr := repository.FloorByListedItem(ctx, "mreprice-acc-a", "mreprice-item-a")
	if floorErr != nil || floor != 14457 {
		t.Fatalf("读取底价失败: floor=%d err=%v", floor, floorErr)
	}
	// missingFloor、missingFloorErr 保存读取未登记商品底价的结果。
	missingFloor, missingFloorErr := repository.FloorByListedItem(ctx, "mreprice-acc-a", "mreprice-item-missing")
	if !errors.Is(missingFloorErr, resaleapp.ErrNoFloor) || missingFloor != 0 {
		t.Fatalf("未登记商品必须映射为 ErrNoFloor: floor=%d err=%v", missingFloor, missingFloorErr)
	}

	// inspection、inspectionErr 保存读取验货记录的结果；尚无记录时必须映射为 ErrInspectionNotFound。
	inspection, inspectionErr := repository.LatestInspection(ctx, userID, purchaseID)
	if !errors.Is(inspectionErr, resaleapp.ErrInspectionNotFound) || inspection.ID != 0 {
		t.Fatalf("无验货记录必须映射为 ErrInspectionNotFound: %+v err=%v", inspection, inspectionErr)
	}
	// inspectionID、inspectionErr2 保存写入一条验货记录的结果。
	inspectionID, inspectionErr2 := NewResaleInspectionRepository(store).Create(ctx, adapterSampleInspection(userID, purchaseID, "pass"))
	if inspectionErr2 != nil || inspectionID == 0 {
		t.Fatalf("写入验货记录失败: id=%d err=%v", inspectionID, inspectionErr2)
	}
	// latest、latestErr 保存写入后的最新验货记录。
	latest, latestErr := repository.LatestInspection(ctx, userID, purchaseID)
	if latestErr != nil || latest.ID != inspectionID || latest.Result != "pass" {
		t.Fatalf("读取最新验货记录失败: %+v err=%v", latest, latestErr)
	}
	// otherLatest、otherLatestErr 保存他人视角读取验货的结果；必须因用户隔离而不命中。
	otherLatest, otherLatestErr := repository.LatestInspection(ctx, otherID, purchaseID)
	if !errors.Is(otherLatestErr, resaleapp.ErrInspectionNotFound) || otherLatest.ID != 0 {
		t.Fatalf("他人读取验货必须映射为 ErrInspectionNotFound: %+v err=%v", otherLatest, otherLatestErr)
	}
}

// TestResaleManagedRepriceRepositoryReferencePriceAndLastContact 验证参考价三级回退中的前两级与最近平台联系时间。
func TestResaleManagedRepriceRepositoryReferencePriceAndLastContact(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID、otherID 是夹具返回的主用户、采购单与另一用户。
	userID, purchaseID, otherID := seedManagedRepriceFixture(t, store)
	// repository 是待测仓储。
	repository := newManagedRepriceRepository(t, store)

	// ref、lastContact、refErr 保存无事件与草稿时的读取结果；必须回退预期价且最近联系为 0。
	ref, lastContact, refErr := repository.GetReferencePriceAndLastContact(ctx, userID, "mreprice-acc-a", "mreprice-item-a", purchaseID, 18000)
	if refErr != nil || ref != 18000 || lastContact != 0 {
		t.Fatalf("无事件时参考价必须回退预期价: ref=%d last=%d err=%v", ref, lastContact, refErr)
	}
	// insertErr 保存写入一条已联系平台的改价事件失败原因。
	_, insertErr := store.DB.ExecContext(ctx,
		"INSERT INTO resale_reprice_events (user_id, purchase_id, draft_id, cookie_id, item_id, status, source, platform_contacted, before_price_cents, after_price_cents, floor_price_cents, reason, created_at_unix) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)",
		userID, purchaseID, 0, "mreprice-acc-a", "mreprice-item-a", "applied", "managed", true, 18000, 17500, 14457, "托管改价已生效", 1700000700)
	if insertErr != nil {
		t.Fatalf("写入改价事件失败: %v", insertErr)
	}
	// appliedRef、appliedContact、appliedErr 保存写入 applied 事件后的读取结果；参考价取生效价、联系时间取事件时间。
	appliedRef, appliedContact, appliedErr := repository.GetReferencePriceAndLastContact(ctx, userID, "mreprice-acc-a", "mreprice-item-a", purchaseID, 18000)
	if appliedErr != nil || appliedRef != 17500 || appliedContact != 1700000700 {
		t.Fatalf("applied 事件必须优先作为参考价: ref=%d last=%d err=%v", appliedRef, appliedContact, appliedErr)
	}
	// otherRef、otherContact、otherErr 保存他人视角读取同一商品的结果；必须因用户隔离而回退预期价。
	otherRef, otherContact, otherErr := repository.GetReferencePriceAndLastContact(ctx, otherID, "mreprice-acc-a", "mreprice-item-a", purchaseID, 18000)
	if otherErr != nil || otherRef != 18000 || otherContact != 0 {
		t.Fatalf("他人读取参考价必须隔离: ref=%d last=%d err=%v", otherRef, otherContact, otherErr)
	}
}

// TestResaleManagedRepriceRepositoryListAccountPolish 验证擦亮状态三种形态：无设置行、已开启、已关闭，以及账号不存在映射 ErrManagedCookieNotFound。
func TestResaleManagedRepriceRepositoryListAccountPolish(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、_、otherID 是夹具返回的主用户、采购单与另一用户。
	userID, _, otherID := seedManagedRepriceFixture(t, store)
	// repository 是待测仓储。
	repository := newManagedRepriceRepository(t, store)

	// empty、emptyErr 保存无任务设置行时的擦亮状态；必须全部零值且不报错。
	empty, emptyErr := repository.ListAccountPolish(ctx, userID, "mreprice-acc-a")
	if emptyErr != nil || empty.Enabled || empty.LastPolishAt != 0 || empty.LastPolishDate != "" {
		t.Fatalf("无设置行时擦亮状态必须为零值: %+v err=%v", empty, emptyErr)
	}
	// insertErr 保存写入开启擦亮的任务设置行失败原因。
	_, insertErr := store.DB.ExecContext(ctx,
		"INSERT INTO account_task_settings (cookie_id, auto_polish_enabled, last_polish_at, last_polish_date) VALUES (?,?,?,?)",
		"mreprice-acc-a", 1, 1700000100, "2026-12-30")
	if insertErr != nil {
		t.Fatalf("写入擦亮设置失败: %v", insertErr)
	}
	// enabled、enabledErr 保存开启擦亮后的状态。
	enabled, enabledErr := repository.ListAccountPolish(ctx, userID, "mreprice-acc-a")
	if enabledErr != nil || !enabled.Enabled || enabled.LastPolishAt != 1700000100 || enabled.LastPolishDate != "2026-12-30" {
		t.Fatalf("开启擦亮的状态读取不一致: %+v err=%v", enabled, enabledErr)
	}
	// updateErr 保存关闭擦亮开关的更新失败原因。
	_, updateErr := store.DB.ExecContext(ctx, "UPDATE account_task_settings SET auto_polish_enabled=0 WHERE cookie_id=?", "mreprice-acc-a")
	if updateErr != nil {
		t.Fatalf("关闭擦亮开关失败: %v", updateErr)
	}
	// disabled、disabledErr 保存关闭擦亮后的状态；开关为 false 但历史擦亮时间保留。
	disabled, disabledErr := repository.ListAccountPolish(ctx, userID, "mreprice-acc-a")
	if disabledErr != nil || disabled.Enabled || disabled.LastPolishAt != 1700000100 || disabled.LastPolishDate != "2026-12-30" {
		t.Fatalf("关闭擦亮的状态读取不一致: %+v err=%v", disabled, disabledErr)
	}
	// missing、missingErr 保存读取不存在账号的结果；必须映射为 ErrManagedCookieNotFound。
	missing, missingErr := repository.ListAccountPolish(ctx, userID, "mreprice-acc-missing")
	if !errors.Is(missingErr, resaleapp.ErrManagedCookieNotFound) || missing.Enabled {
		t.Fatalf("不存在的账号必须映射为 ErrManagedCookieNotFound: %+v err=%v", missing, missingErr)
	}
	// other、otherErr 保存他人视角读取主用户账号的结果；必须映射为 ErrManagedCookieNotFound。
	other, otherErr := repository.ListAccountPolish(ctx, otherID, "mreprice-acc-a")
	if !errors.Is(otherErr, resaleapp.ErrManagedCookieNotFound) {
		t.Fatalf("他人账号必须映射为 ErrManagedCookieNotFound: %+v err=%v", other, otherErr)
	}
}

// TestResaleManagedRepriceRepositoryListBuyerMessages 验证买家消息只返回 role='user' 的非空内容、按新到旧排序、
// 跨用户账号隔离，以及无消息时返回非 nil 空切片。
func TestResaleManagedRepriceRepositoryListBuyerMessages(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、_、otherID 是夹具返回的主用户、采购单与另一用户。
	userID, _, otherID := seedManagedRepriceFixture(t, store)
	// repository 是待测仓储。
	repository := newManagedRepriceRepository(t, store)

	// empty、emptyErr 保存无会话时的读取结果；必须为非 nil 空切片。
	empty, emptyErr := repository.ListBuyerMessages(ctx, userID, "mreprice-acc-a", "mreprice-item-a", 30)
	if emptyErr != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("无买家消息时必须返回非 nil 空切片: %+v err=%v", empty, emptyErr)
	}
	// rows 是依次写入的会话行：买家出价、助手回复、买家空串、买家追问、另一商品买家消息。
	rows := []struct {
		// cookieID 是会话归属账号。
		cookieID string
		// itemID 是会话归属商品。
		itemID string
		// role 是消息角色。
		role string
		// content 是消息正文。
		content string
	}{
		{cookieID: "mreprice-acc-a", itemID: "mreprice-item-a", role: "user", content: "180元出吗"},
		{cookieID: "mreprice-acc-a", itemID: "mreprice-item-a", role: "assistant", content: "可以的"},
		{cookieID: "mreprice-acc-a", itemID: "mreprice-item-a", role: "user", content: "   "},
		{cookieID: "mreprice-acc-a", itemID: "mreprice-item-a", role: "user", content: "有划痕吗"},
		{cookieID: "mreprice-acc-a", itemID: "mreprice-item-b", role: "user", content: "另一商品"},
	}
	// insertErr 保存逐行写入会话失败原因。
	var insertErr error
	// index 是当前遍历的会话行下标。
	for index := range rows {
		// row 是当前待写入的会话行。
		row := rows[index]
		_, insertErr = store.DB.ExecContext(ctx,
			"INSERT INTO ai_conversations (cookie_id, chat_id, user_id, item_id, role, content) VALUES (?,?,?,?,?,?)",
			row.cookieID, "chat-"+strconv.Itoa(index), "buyer-platform-id", row.itemID, row.role, row.content)
		if insertErr != nil {
			t.Fatalf("写入会话行 %d 失败: %v", index, insertErr)
		}
	}
	// messages、messagesErr 保存读取结果；必须只剩两条买家非空消息且新到旧。
	messages, messagesErr := repository.ListBuyerMessages(ctx, userID, "mreprice-acc-a", "mreprice-item-a", 30)
	if messagesErr != nil {
		t.Fatalf("读取买家消息失败: %v", messagesErr)
	}
	if len(messages) != 2 || messages[0] != "有划痕吗" || messages[1] != "180元出吗" {
		t.Fatalf("买家消息必须只含 role=user 的非空内容且新到旧: %+v", messages)
	}
	// limited、limitedErr 保存 limit=1 时的读取结果；必须只取最新一条。
	limited, limitedErr := repository.ListBuyerMessages(ctx, userID, "mreprice-acc-a", "mreprice-item-a", 1)
	if limitedErr != nil || len(limited) != 1 || limited[0] != "有划痕吗" {
		t.Fatalf("limit=1 必须只取最新一条: %+v err=%v", limited, limitedErr)
	}
	// otherMessages、otherErr 保存他人视角读取主用户账号会话的结果；必须为非 nil 空切片。
	otherMessages, otherErr := repository.ListBuyerMessages(ctx, otherID, "mreprice-acc-a", "mreprice-item-a", 30)
	if otherErr != nil || otherMessages == nil || len(otherMessages) != 0 {
		t.Fatalf("他人账号会话必须隔离为非 nil 空切片: %+v err=%v", otherMessages, otherErr)
	}
}

// TestResaleManagedRepriceRepositoryGetCopyFacts 验证文案事实读取：标题、描述、同步上下文，
// 绝不包含人工私有笔记区哨兵，以及账号不属该用户时映射 ErrManagedCookieNotFound。
func TestResaleManagedRepriceRepositoryGetCopyFacts(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、_、otherID 是夹具返回的主用户、采购单与另一用户。
	userID, _, otherID := seedManagedRepriceFixture(t, store)
	// repository 是待测仓储。
	repository := newManagedRepriceRepository(t, store)
	// privateSentinel 是写入人工私有笔记区的哨兵文本，用于断言其绝不进入返回值。
	privateSentinel := "PRIVATE_ITEM_CONTEXT_SECRET"

	// empty、emptyErr 保存无商品信息与 AI 设置时的读取结果；三个字段都必须为空串且不报错。
	empty, emptyErr := repository.GetCopyFacts(ctx, userID, "mreprice-acc-a", "mreprice-item-a")
	if emptyErr != nil || empty.Title != "" || empty.Description != "" || empty.SyncedContext != "" {
		t.Fatalf("无商品事实时三个字段必须为空串: %+v err=%v", empty, emptyErr)
	}
	// infoErr 保存写入商品信息的失败原因；描述故意留 NULL 以验证归一为空串。
	_, infoErr := store.DB.ExecContext(ctx,
		"INSERT INTO item_info (cookie_id, item_id, item_title, item_description) VALUES (?,?,?,NULL)",
		"mreprice-acc-a", "mreprice-item-a", "二手显示器 27 寸")
	if infoErr != nil {
		t.Fatalf("写入商品信息失败: %v", infoErr)
	}
	// aiErr 保存写入 AI 设置的失败原因；人工区写入哨兵，系统区写入公开事实。
	_, aiErr := store.DB.ExecContext(ctx,
		"INSERT INTO item_ai_settings (cookie_id, item_id, item_context, synced_context) VALUES (?,?,?,?)",
		"mreprice-acc-a", "mreprice-item-a", privateSentinel, "公开同步事实：27 寸 2K 显示器")
	if aiErr != nil {
		t.Fatalf("写入 AI 设置失败: %v", aiErr)
	}
	// facts、factsErr 保存读取结果；标题与同步上下文必须正确，描述归一为空串。
	facts, factsErr := repository.GetCopyFacts(ctx, userID, "mreprice-acc-a", "mreprice-item-a")
	if factsErr != nil {
		t.Fatalf("读取文案事实失败: %v", factsErr)
	}
	if facts.Title != "二手显示器 27 寸" || facts.Description != "" || facts.SyncedContext != "公开同步事实：27 寸 2K 显示器" {
		t.Fatalf("文案事实读取不一致: %+v", facts)
	}
	// leaked 断言三个字段都不包含人工私有笔记区哨兵。
	leaked := strings.Contains(facts.Title+facts.Description+facts.SyncedContext, privateSentinel)
	if leaked {
		t.Fatalf("文案事实绝不能包含人工私有笔记区内容: %+v", facts)
	}
	// otherFacts、otherErr 保存他人视角读取同一商品的结果；必须映射为 ErrManagedCookieNotFound。
	otherFacts, otherErr := repository.GetCopyFacts(ctx, otherID, "mreprice-acc-a", "mreprice-item-a")
	if !errors.Is(otherErr, resaleapp.ErrManagedCookieNotFound) || otherFacts.Title != "" {
		t.Fatalf("他人账号必须映射为 ErrManagedCookieNotFound: %+v err=%v", otherFacts, otherErr)
	}
	// missingFacts、missingErr 保存读取不存在账号的结果；必须映射为 ErrManagedCookieNotFound。
	missingFacts, missingErr := repository.GetCopyFacts(ctx, userID, "mreprice-acc-missing", "mreprice-item-a")
	if !errors.Is(missingErr, resaleapp.ErrManagedCookieNotFound) {
		t.Fatalf("不存在的账号必须映射为 ErrManagedCookieNotFound: %+v err=%v", missingFacts, missingErr)
	}
}

// TestResaleManagedRepriceRepositoryProductionFileHasNoSQL 验证生产文件不 import database/sql 且不含任何 SQL 字符串字面量，
// 确保所有 SQL 都留在 internal/db 内，适配层只做转换与委托。
func TestResaleManagedRepriceRepositoryProductionFileHasNoSQL(t *testing.T) {
	// fileSet 保存生产文件语法树的位置映射。
	fileSet := token.NewFileSet()
	// fileNode 是带注释解析出的生产文件语法树。
	fileNode, err := parser.ParseFile(fileSet, "resale_managed_reprice_repository.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("解析生产文件失败: %v", err)
	}
	// imports 是生产文件导入路径集合，用于断言没有 database/sql。
	imports := make(map[string]bool)
	// spec 是当前遍历的导入声明。
	for _, spec := range fileNode.Imports {
		// path 是去掉引号后的导入路径。
		path, pathErr := strconv.Unquote(spec.Path.Value)
		if pathErr != nil {
			t.Fatalf("解析导入路径失败: %v", pathErr)
		}
		imports[path] = true
	}
	if imports["database/sql"] {
		t.Fatalf("生产文件不得 import database/sql")
	}
	// sqlKeywords 是被禁止出现在生产文件字符串字面量中的 SQL 片段（大小写不敏感）。
	sqlKeywords := []string{"select ", "insert into", "update ", "delete from"}
	// violated 收集第一个命中的 SQL 片段与字面量，供失败输出定位。
	var violated string
	ast.Inspect(fileNode, func(node ast.Node) bool {
		// literal、ok 是类型断言出的字符串字面量节点与断言结果；非字符串节点直接跳过。
		literal, ok := node.(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING || violated != "" {
			return true
		}
		// text 是去掉引号后的字面量内容。
		text, textErr := strconv.Unquote(literal.Value)
		if textErr != nil {
			return true
		}
		// lowered 是小写化后的字面量，用于大小写不敏感匹配。
		lowered := strings.ToLower(text)
		// keyword 是当前检查的 SQL 片段。
		for _, keyword := range sqlKeywords {
			if strings.Contains(lowered, keyword) {
				violated = keyword + " <- " + text
				return false
			}
		}
		return true
	})
	if violated != "" {
		t.Fatalf("生产文件不得包含 SQL 字符串字面量: %s", violated)
	}
}
