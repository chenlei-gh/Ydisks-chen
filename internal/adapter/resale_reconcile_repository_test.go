package adapter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// TestResaleReconcileRepositoryRejectsUninitializedStore 验证未装配或空指针时全部端口方法都拒绝，不触碰数据库。
// 对账面板把「读取故障」误当成「零待办」会让人工核对漏单，因此每个方法都必须在入口拒绝。
func TestResaleReconcileRepositoryRejectsUninitializedStore(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// cases 是「名称、仓储实例」组合，覆盖空指针、空 store 与缺失对账表入口三种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// repository 是待测仓储实例。
		repository *ResaleReconcileRepository
	}{
		{name: "空指针仓储", repository: nil},
		{name: "空 store", repository: NewResaleReconcileRepository(nil)},
		{name: "store 缺少对账表入口", repository: NewResaleReconcileRepository(&db.Store{})},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// repository 是当前待测仓储。
			repository := testCase.repository
			// row、getErr 保存单条读取结果与失败原因。
			if row, getErr := repository.GetReconcileCase(ctx, 1, 1); getErr == nil || row.ID != 0 {
				t.Fatalf("GetReconcileCase 应拒绝，got %+v err=%v", row, getErr)
			}
			// pending、pendingErr 保存按去重键读取结果与失败原因。
			if pending, pendingErr := repository.GetPendingByActiveKey(ctx, 1, "key"); pendingErr == nil || pending.ID != 0 {
				t.Fatalf("GetPendingByActiveKey 应拒绝，got %+v err=%v", pending, pendingErr)
			}
			// created、isNew、createErr 保存写入结果、是否新建与失败原因。
			if created, isNew, createErr := repository.CreateReconcileCase(ctx, resaleapp.ReconcileCase{UserID: 1}); createErr == nil || isNew || created.ID != 0 {
				t.Fatalf("CreateReconcileCase 应拒绝，got %+v isNew=%v err=%v", created, isNew, createErr)
			}
			// list、listErr 保存列表结果与失败原因。
			if list, listErr := repository.ListReconcileCases(ctx, 1, "pending", 10); listErr == nil || list != nil {
				t.Fatalf("ListReconcileCases 应拒绝，got %+v err=%v", list, listErr)
			}
			// updated、updateErr 保存结案结果与失败原因。
			if updated, updateErr := repository.UpdateReconcileCaseStatus(ctx, 1, 1, resaleapp.ReconcileCaseStatusResolved, 100); updateErr == nil || updated.ID != 0 {
				t.Fatalf("UpdateReconcileCaseStatus 应拒绝，got %+v err=%v", updated, updateErr)
			}
			// ids、idsErr 保存在售采购单查询结果与失败原因。
			if ids, idsErr := repository.ListListedPurchaseIDs(ctx, 1, "acc1", "item-1", 2); idsErr == nil || ids != nil {
				t.Fatalf("ListListedPurchaseIDs 应拒绝，got %+v err=%v", ids, idsErr)
			}
			// value、settingErr 保存设置读取结果与失败原因。
			if value, settingErr := repository.GetReconcileSetting(ctx, 1, "key"); settingErr == nil || value != "" {
				t.Fatalf("GetReconcileSetting 应拒绝，got %q err=%v", value, settingErr)
			}
			// setErr 保存设置写入失败原因。
			if setErr := repository.SetReconcileSetting(ctx, 1, "key", "true"); setErr == nil {
				t.Fatal("SetReconcileSetting 应拒绝")
			}
			// baselines、baselineErr 保存草稿售价基线与失败原因。
			if baselines, baselineErr := repository.ListDraftPriceBaselines(ctx, 1); baselineErr == nil || baselines != nil {
				t.Fatalf("ListDraftPriceBaselines 应拒绝，got %+v err=%v", baselines, baselineErr)
			}
			// outcomes、outcomeErr 保存改价结果与失败原因。
			if outcomes, outcomeErr := repository.ListRecentDraftRepriceOutcomes(ctx, 1, 10); outcomeErr == nil || outcomes != nil {
				t.Fatalf("ListRecentDraftRepriceOutcomes 应拒绝，got %+v err=%v", outcomes, outcomeErr)
			}
		})
	}
}

// TestResaleReconcileRepositoryOptionalSubRepositoriesMissing 验证可选子仓储缺失时各方法独立判空。
// 核心对账表已装配不代表采购单、用户设置与改价审计也已装配，混用会让空指针 panic 出现在提交后路径。
func TestResaleReconcileRepositoryOptionalSubRepositoriesMissing(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// store 只装配对账表入口，其余可选子仓储保持 nil。
	store := &db.Store{ResaleReconcileCases: &db.ResaleReconcileCases{}}
	// repository 是只装配核心表入口的仓储。
	repository := NewResaleReconcileRepository(store)
	// checks 是「方法名、调用闭包、期望错误片段」组合，覆盖三个可选子仓储的独立判空。
	checks := []struct {
		// name 是子测试名称。
		name string
		// call 触发一个依赖可选子仓储的方法并返回其错误。
		call func() error
		// wantFragment 是期望出现在错误里的中文片段。
		wantFragment string
	}{
		{
			name: "在售采购单查询未装配",
			call: func() error {
				// _, err 保存在售采购单查询的空结果与失败原因。
				_, err := repository.ListListedPurchaseIDs(ctx, 1, "acc1", "item-1", 2)
				return err
			},
			wantFragment: "在售采购单查询数据库适配器未初始化",
		},
		{
			name: "用户设置读取未装配",
			call: func() error {
				// _, err 保存设置读取的空值与失败原因。
				_, err := repository.GetReconcileSetting(ctx, 1, "key")
				return err
			},
			wantFragment: "用户设置数据库适配器未初始化",
		},
		{
			name: "用户设置写入未装配",
			call: func() error {
				// err 保存设置写入失败原因。
				err := repository.SetReconcileSetting(ctx, 1, "key", "true")
				return err
			},
			wantFragment: "用户设置数据库适配器未初始化",
		},
		{
			name: "草稿售价基线未装配",
			call: func() error {
				// _, err 保存基线查询的空结果与失败原因。
				_, err := repository.ListDraftPriceBaselines(ctx, 1)
				return err
			},
			wantFragment: "改价审计数据库适配器未初始化",
		},
		{
			name: "改价结果未装配",
			call: func() error {
				// _, err 保存改价结果查询的空结果与失败原因。
				_, err := repository.ListRecentDraftRepriceOutcomes(ctx, 1, 10)
				return err
			},
			wantFragment: "改价审计数据库适配器未初始化",
		},
	}
	// check 是当前遍历的判空用例。
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			// err 是被测方法返回的错误。
			err := check.call()
			if err == nil || !strings.Contains(err.Error(), check.wantFragment) {
				t.Fatalf("期望错误含 %q，got %v", check.wantFragment, err)
			}
		})
	}
}

// TestResaleReconcileRepositoryCaseLifecycle 验证待办创建去重、按用户隔离读取、结案释放去重键与列表过滤。
// 这是自动成交/退款对账的主干路径：重复触发不得堆叠待办，结案后同一订单必须能再次建单。
func TestResaleReconcileRepositoryCaseLifecycle(t *testing.T) {
	// store、cleanup 是临时 SQLite 入口与释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是被测对账仓储。
	repository := NewResaleReconcileRepository(store)
	// admin、adminErr 保存夹具预置用户与读取失败原因。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatalf("读取夹具用户失败: %v", adminErr)
	}
	// input 是未给状态与去重键的待办，用于验证适配器自动补齐缺省值。
	input := resaleapp.ReconcileCase{
		UserID: admin.ID, CaseType: resaleapp.ReconcileCaseTypeAutoSale,
		OrderID: "order-1", CookieID: "cid", ItemID: "item-1",
		OrderStatus: "paid", AmountCents: 12800, Reason: "自动成交需人工核对",
	}
	// created、isNew、createErr 保存首次落库待办、是否新建与写入失败原因。
	created, isNew, createErr := repository.CreateReconcileCase(ctx, input)
	if createErr != nil || !isNew || created.ID <= 0 {
		t.Fatalf("首次创建应新建成功，got %+v isNew=%v err=%v", created, isNew, createErr)
	}
	// wantKey 是按「用户:类别:订单」派生的期望去重键。
	wantKey := fmt.Sprintf("%d:%s:%s", admin.ID, input.CaseType, input.OrderID)
	if created.Status != resaleapp.ReconcileCaseStatusPending || created.ActiveKey != wantKey {
		t.Fatalf("缺省状态与去重键补齐错误，got status=%q key=%q want key=%q", created.Status, created.ActiveKey, wantKey)
	}
	if created.CreatedAtUnix <= 0 || created.UpdatedAtUnix <= 0 || created.AmountCents != 12800 {
		t.Fatalf("落库时间戳或金额异常: %+v", created)
	}
	// again、againNew、againErr 保存重复触发的落库结果、是否新建与失败原因。
	again, againNew, againErr := repository.CreateReconcileCase(ctx, input)
	if againErr != nil || againNew || again.ID != created.ID {
		t.Fatalf("重复触发应返回已有待办，got %+v isNew=%v err=%v", again, againNew, againErr)
	}
	// fetched、fetchErr 保存按主键读回的待办与失败原因。
	fetched, fetchErr := repository.GetReconcileCase(ctx, admin.ID, created.ID)
	if fetchErr != nil || fetched.OrderID != input.OrderID || fetched.ActiveKey != wantKey {
		t.Fatalf("按主键读取失败，got %+v err=%v", fetched, fetchErr)
	}
	// byKey、byKeyErr 保存按去重键读回的待办与失败原因。
	byKey, byKeyErr := repository.GetPendingByActiveKey(ctx, admin.ID, wantKey)
	if byKeyErr != nil || byKey.ID != created.ID {
		t.Fatalf("按去重键读取失败，got %+v err=%v", byKey, byKeyErr)
	}
	// pendingList、pendingErr 保存默认状态过滤的列表与失败原因。
	pendingList, pendingErr := repository.ListReconcileCases(ctx, admin.ID, "", 10)
	if pendingErr != nil || pendingList == nil || len(pendingList) != 1 {
		t.Fatalf("pending 列表应恰有一条且非 nil，got %+v err=%v", pendingList, pendingErr)
	}
	// otherCreateErr 保存第二用户创建失败原因。
	if _, otherCreateErr := store.Users.Create(ctx, "user2", "u2@e.com", "pw"); otherCreateErr != nil {
		t.Fatalf("创建第二用户失败: %v", otherCreateErr)
	}
	// other、otherErr 保存第二用户与读取失败原因；用于验证跨用户隔离。
	other, otherErr := store.Users.GetByUsername(ctx, "user2")
	if otherErr != nil {
		t.Fatalf("读取第二用户失败: %v", otherErr)
	}
	// crossRow、crossErr 保存跨用户读取结果与失败原因。
	if crossRow, crossErr := repository.GetReconcileCase(ctx, other.ID, created.ID); !errors.Is(crossErr, resaleapp.ErrReconcileCaseNotFound) || crossRow.ID != 0 {
		t.Fatalf("跨用户读取应映射为待办不存在，got %+v err=%v", crossRow, crossErr)
	}
	// crossKey、crossKeyErr 保存跨用户按去重键读取结果与失败原因。
	if crossKey, crossKeyErr := repository.GetPendingByActiveKey(ctx, other.ID, wantKey); !errors.Is(crossKeyErr, resaleapp.ErrReconcileCaseNotFound) || crossKey.ID != 0 {
		t.Fatalf("跨用户按键读取应映射为待办不存在，got %+v err=%v", crossKey, crossKeyErr)
	}
	// crossUpdate、crossUpdateErr 保存跨用户结案结果与失败原因。
	if crossUpdate, crossUpdateErr := repository.UpdateReconcileCaseStatus(ctx, other.ID, created.ID, resaleapp.ReconcileCaseStatusResolved, 1700009999); !errors.Is(crossUpdateErr, resaleapp.ErrReconcileCaseNotFound) || crossUpdate.ID != 0 {
		t.Fatalf("跨用户结案应映射为待办不存在，got %+v err=%v", crossUpdate, crossUpdateErr)
	}
	// missingRow、missingErr 保存不存在主键的读取结果与失败原因。
	if missingRow, missingErr := repository.GetReconcileCase(ctx, admin.ID, 999999); !errors.Is(missingErr, resaleapp.ErrReconcileCaseNotFound) || missingRow.ID != 0 {
		t.Fatalf("不存在主键应映射为待办不存在，got %+v err=%v", missingRow, missingErr)
	}
	// missingKey、missingKeyErr 保存不存在去重键的读取结果与失败原因。
	if missingKey, missingKeyErr := repository.GetPendingByActiveKey(ctx, admin.ID, "no-such-key"); !errors.Is(missingKeyErr, resaleapp.ErrReconcileCaseNotFound) || missingKey.ID != 0 {
		t.Fatalf("不存在去重键应映射为待办不存在，got %+v err=%v", missingKey, missingKeyErr)
	}
	// missingUpdate、missingUpdateErr 保存不存在主键的结案结果与失败原因。
	if missingUpdate, missingUpdateErr := repository.UpdateReconcileCaseStatus(ctx, admin.ID, 999999, resaleapp.ReconcileCaseStatusResolved, 1700009999); !errors.Is(missingUpdateErr, resaleapp.ErrReconcileCaseNotFound) || missingUpdate.ID != 0 {
		t.Fatalf("不存在主键结案应映射为待办不存在，got %+v err=%v", missingUpdate, missingUpdateErr)
	}
	// resolved、resolveErr 保存结案后的待办与失败原因。
	resolved, resolveErr := repository.UpdateReconcileCaseStatus(ctx, admin.ID, created.ID, resaleapp.ReconcileCaseStatusResolved, 1700009999)
	if resolveErr != nil || resolved.Status != resaleapp.ReconcileCaseStatusResolved || resolved.ActiveKey != "" || resolved.UpdatedAtUnix != 1700009999 {
		t.Fatalf("结案应释放去重键并写入结案时间，got %+v err=%v", resolved, resolveErr)
	}
	// afterKey、afterKeyErr 保存结案后按原去重键读取的结果与失败原因。
	if afterKey, afterKeyErr := repository.GetPendingByActiveKey(ctx, admin.ID, wantKey); !errors.Is(afterKeyErr, resaleapp.ErrReconcileCaseNotFound) || afterKey.ID != 0 {
		t.Fatalf("结案后原去重键应查不到 pending，got %+v err=%v", afterKey, afterKeyErr)
	}
	// allList、allErr 保存不过滤状态的列表与失败原因。
	allList, allErr := repository.ListReconcileCases(ctx, admin.ID, "all", 10)
	if allErr != nil || len(allList) != 1 || allList[0].Status != resaleapp.ReconcileCaseStatusResolved {
		t.Fatalf("all 列表应包含已结案待办，got %+v err=%v", allList, allErr)
	}
	// emptyList、emptyErr 保存无待办用户的列表与失败原因；必须是非 nil 空切片。
	emptyList, emptyErr := repository.ListReconcileCases(ctx, other.ID, "pending", 10)
	if emptyErr != nil || emptyList == nil || len(emptyList) != 0 {
		t.Fatalf("无待办用户应返回非 nil 空切片，got %+v err=%v", emptyList, emptyErr)
	}
}

// TestResaleReconcileRepositoryCreatePreservesExplicitKeyAndStatus 验证显式去重键原样保留、终态待办不被补键。
// 补键只服务于 pending 去重；给已结案待办补键会让唯一索引错误地阻止后续同订单建单。
func TestResaleReconcileRepositoryCreatePreservesExplicitKeyAndStatus(t *testing.T) {
	// store、cleanup 是临时 SQLite 入口与释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是被测对账仓储。
	repository := NewResaleReconcileRepository(store)
	// admin、adminErr 保存夹具预置用户与读取失败原因。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatalf("读取夹具用户失败: %v", adminErr)
	}
	// explicit 是显式给出去重键的 pending 待办。
	explicit := resaleapp.ReconcileCase{
		UserID: admin.ID, CaseType: resaleapp.ReconcileCaseTypeReturn,
		OrderID: "order-2", ActiveKey: "custom-key", Status: resaleapp.ReconcileCaseStatusPending,
	}
	// savedExplicit、explicitNew、explicitErr 保存显式键待办的落库结果、是否新建与失败原因。
	savedExplicit, explicitNew, explicitErr := repository.CreateReconcileCase(ctx, explicit)
	if explicitErr != nil || !explicitNew || savedExplicit.ActiveKey != "custom-key" {
		t.Fatalf("显式去重键应原样保留，got %+v isNew=%v err=%v", savedExplicit, explicitNew, explicitErr)
	}
	// dupExplicit、dupNew、dupErr 保存同键重复触发的结果、是否新建与失败原因。
	dupExplicit, dupNew, dupErr := repository.CreateReconcileCase(ctx, explicit)
	if dupErr != nil || dupNew || dupExplicit.ID != savedExplicit.ID {
		t.Fatalf("同显式键重复触发应返回已有待办，got %+v isNew=%v err=%v", dupExplicit, dupNew, dupErr)
	}
	// resolvedInput 是直接以终态写入且不带去重键的待办。
	resolvedInput := resaleapp.ReconcileCase{
		UserID: admin.ID, CaseType: resaleapp.ReconcileCaseTypeReturn,
		OrderID: "order-3", Status: resaleapp.ReconcileCaseStatusResolved,
	}
	// savedResolved、resolvedNew、resolvedErr 保存终态待办的落库结果、是否新建与失败原因。
	savedResolved, resolvedNew, resolvedErr := repository.CreateReconcileCase(ctx, resolvedInput)
	if resolvedErr != nil || !resolvedNew || savedResolved.ActiveKey != "" || savedResolved.Status != resaleapp.ReconcileCaseStatusResolved {
		t.Fatalf("终态待办不得被补去重键，got %+v isNew=%v err=%v", savedResolved, resolvedNew, resolvedErr)
	}
}

// adapterReconcileSeedPurchase 写入一张指定状态与上架标识的采购单并返回主键。
// t 用于失败即终止；store 是临时数据库入口；userID 是归属用户；status 是采购单状态；
// cookieID、itemID 是上架账号与上架商品标识；返回值是新采购单主键。
func adapterReconcileSeedPurchase(t *testing.T, store *db.Store, userID int64, status, cookieID, itemID string) int64 {
	t.Helper()
	// purchase 是本次写入的采购单夹具，状态与上架标识由调用方精确指定。
	purchase := adapterSamplePurchase(userID)
	purchase.Status, purchase.ListedCookieID, purchase.ListedItemID = status, cookieID, itemID
	// purchaseID、createErr 保存新采购单主键与写入失败原因。
	purchaseID, createErr := NewResaleRepository(store).Create(context.Background(), purchase)
	if createErr != nil || purchaseID == 0 {
		t.Fatalf("写入采购单失败: id=%d err=%v", purchaseID, createErr)
	}
	return purchaseID
}

// TestResaleReconcileRepositoryListListedPurchaseIDs 验证在售采购单唯一匹配查询的三重过滤与非 nil 空结果。
// 只有同用户、同上架账号、同上架商品且仍 listed 的采购单才算命中，否则会把别人的在售商品算进对账。
func TestResaleReconcileRepositoryListListedPurchaseIDs(t *testing.T) {
	// store、cleanup 是临时 SQLite 入口与释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是被测对账仓储。
	repository := NewResaleReconcileRepository(store)
	// admin、adminErr 保存夹具预置用户与读取失败原因。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatalf("读取夹具用户失败: %v", adminErr)
	}
	// otherCreateErr 保存第二用户创建失败原因。
	if _, otherCreateErr := store.Users.Create(ctx, "user2", "u2@e.com", "pw"); otherCreateErr != nil {
		t.Fatalf("创建第二用户失败: %v", otherCreateErr)
	}
	// other、otherErr 保存第二用户与读取失败原因。
	other, otherErr := store.Users.GetByUsername(ctx, "user2")
	if otherErr != nil {
		t.Fatalf("读取第二用户失败: %v", otherErr)
	}
	// listedID 是同用户同账号同商品的在售采购单，应被命中。
	listedID := adapterReconcileSeedPurchase(t, store, admin.ID, "listed", "acc1", "item-1")
	// inspectID 是未上架采购单，状态不是 listed，应被排除。
	inspectID := adapterReconcileSeedPurchase(t, store, admin.ID, "pending_inspect", "acc1", "item-1")
	// otherItemID 是同账号不同商品的在售采购单，应被排除。
	otherItemID := adapterReconcileSeedPurchase(t, store, admin.ID, "listed", "acc1", "item-2")
	// otherUserID 是第二用户同账号同商品的在售采购单，应被排除。
	otherUserID := adapterReconcileSeedPurchase(t, store, other.ID, "listed", "acc1", "item-1")
	// ids、idsErr 保存命中查询结果与失败原因。
	ids, idsErr := repository.ListListedPurchaseIDs(ctx, admin.ID, "acc1", "item-1", 10)
	if idsErr != nil || len(ids) != 1 || ids[0] != listedID {
		t.Fatalf("应只命中在售且三重匹配的采购单 %d，got %+v err=%v", listedID, ids, idsErr)
	}
	if ids[0] == inspectID || ids[0] == otherItemID || ids[0] == otherUserID {
		t.Fatalf("命中结果混入了应排除的采购单: %+v", ids)
	}
	// empty、emptyErr 保存无命中组合的查询结果与失败原因；必须是非 nil 空切片。
	empty, emptyErr := repository.ListListedPurchaseIDs(ctx, admin.ID, "acc1", "item-9", 10)
	if emptyErr != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("无命中应返回非 nil 空切片，got %+v err=%v", empty, emptyErr)
	}
	// otherIDs、otherIDsErr 保存第二用户的命中结果与失败原因。
	otherIDs, otherIDsErr := repository.ListListedPurchaseIDs(ctx, other.ID, "acc1", "item-1", 10)
	if otherIDsErr != nil || len(otherIDs) != 1 || otherIDs[0] != otherUserID {
		t.Fatalf("第二用户应只命中自己的采购单 %d，got %+v err=%v", otherUserID, otherIDs, otherIDsErr)
	}
}

// TestResaleReconcileRepositorySettingsRoundTrip 验证对账开关设置的读写往返、覆盖与跨用户隔离。
// 开关值按原始字符串保存，只有严格等于 "true" 才表示开启，适配器不得自行解释或归一化。
func TestResaleReconcileRepositorySettingsRoundTrip(t *testing.T) {
	// store、cleanup 是临时 SQLite 入口与释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是被测对账仓储。
	repository := NewResaleReconcileRepository(store)
	// admin、adminErr 保存夹具预置用户与读取失败原因。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatalf("读取夹具用户失败: %v", adminErr)
	}
	// key 是被测设置键名。
	key := "resale_reconcile_enabled"
	// initial、initialErr 保存未写入时的读取结果与失败原因。
	initial, initialErr := repository.GetReconcileSetting(ctx, admin.ID, key)
	if initialErr != nil || initial != "" {
		t.Fatalf("未写入的键应返回空串，got %q err=%v", initial, initialErr)
	}
	// setErr 保存首次写入失败原因。
	if setErr := repository.SetReconcileSetting(ctx, admin.ID, key, "true"); setErr != nil {
		t.Fatalf("写入设置失败: %v", setErr)
	}
	// enabled、enabledErr 保存开启后的读取结果与失败原因。
	enabled, enabledErr := repository.GetReconcileSetting(ctx, admin.ID, key)
	if enabledErr != nil || enabled != "true" {
		t.Fatalf("写入后应读回 true，got %q err=%v", enabled, enabledErr)
	}
	// overwriteErr 保存覆盖写入失败原因。
	if overwriteErr := repository.SetReconcileSetting(ctx, admin.ID, key, "false"); overwriteErr != nil {
		t.Fatalf("覆盖设置失败: %v", overwriteErr)
	}
	// disabled、disabledErr 保存关闭后的读取结果与失败原因。
	disabled, disabledErr := repository.GetReconcileSetting(ctx, admin.ID, key)
	if disabledErr != nil || disabled != "false" {
		t.Fatalf("覆盖后应读回 false，got %q err=%v", disabled, disabledErr)
	}
	// otherCreateErr 保存第二用户创建失败原因。
	if _, otherCreateErr := store.Users.Create(ctx, "user2", "u2@e.com", "pw"); otherCreateErr != nil {
		t.Fatalf("创建第二用户失败: %v", otherCreateErr)
	}
	// other、otherErr 保存第二用户与读取失败原因。
	other, otherErr := store.Users.GetByUsername(ctx, "user2")
	if otherErr != nil {
		t.Fatalf("读取第二用户失败: %v", otherErr)
	}
	// otherValue、otherValueErr 保存第二用户同名键的读取结果与失败原因。
	otherValue, otherValueErr := repository.GetReconcileSetting(ctx, other.ID, key)
	if otherValueErr != nil || otherValue != "" {
		t.Fatalf("设置必须按用户隔离，got %q err=%v", otherValue, otherValueErr)
	}
}

// TestResaleReconcileRepositoryDraftPricingQueries 验证草稿售价基线与改价结果查询的过滤、倒序与用户隔离。
// 生效价汇总只能统计真正作用于草稿的 applied/uncertain 结果，否则「已生效售价」会被闸门拦下的尝试污染。
func TestResaleReconcileRepositoryDraftPricingQueries(t *testing.T) {
	// store、cleanup 是临时 SQLite 入口与释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是被测对账仓储。
	repository := NewResaleReconcileRepository(store)
	// admin、adminErr 保存夹具预置用户与读取失败原因。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatalf("读取夹具用户失败: %v", adminErr)
	}
	// otherCreateErr 保存第二用户创建失败原因。
	if _, otherCreateErr := store.Users.Create(ctx, "user2", "u2@e.com", "pw"); otherCreateErr != nil {
		t.Fatalf("创建第二用户失败: %v", otherCreateErr)
	}
	// other、otherErr 保存第二用户与读取失败原因。
	other, otherErr := store.Users.GetByUsername(ctx, "user2")
	if otherErr != nil {
		t.Fatalf("读取第二用户失败: %v", otherErr)
	}
	// purchaseID 是草稿关联的采购单主键。
	purchaseID := adapterReconcileSeedPurchase(t, store, admin.ID, "listed", "acc1", "item-1")
	// draftID、draftErr 保存新草稿主键与写入失败原因。
	draftID, draftErr := NewResaleDraftRepository(store).Create(ctx, adapterSampleDraft(admin.ID, purchaseID))
	if draftErr != nil || draftID == 0 {
		t.Fatalf("写入草稿失败: id=%d err=%v", draftID, draftErr)
	}
	// events 是待追加的改价审计事实，覆盖两种有效结果、两种被过滤状态、无草稿关联与跨用户事件。
	events := []db.ResaleRepriceEvent{
		{UserID: admin.ID, DraftID: draftID, Status: "applied", AfterPriceCents: 17500, CreatedAtUnix: 1700000300},
		{UserID: admin.ID, DraftID: draftID, Status: "uncertain", AfterPriceCents: 17000, CreatedAtUnix: 1700000400},
		{UserID: admin.ID, DraftID: draftID, Status: "rejected", AfterPriceCents: 0, CreatedAtUnix: 1700000500},
		{UserID: admin.ID, DraftID: draftID, Status: "skipped", AfterPriceCents: 0, CreatedAtUnix: 1700000600},
		{UserID: admin.ID, DraftID: 0, Status: "applied", AfterPriceCents: 16000, CreatedAtUnix: 1700000700},
		{UserID: other.ID, DraftID: draftID, Status: "applied", AfterPriceCents: 15000, CreatedAtUnix: 1700000800},
	}
	// event 是当前待追加的审计事实。
	for _, event := range events {
		// _, appendErr 保存带主键的审计事实与写入失败原因。
		if _, appendErr := store.ResaleReprice.Append(ctx, event); appendErr != nil {
			t.Fatalf("追加改价审计失败: %v", appendErr)
		}
	}
	// baselines、baselineErr 保存草稿售价基线与失败原因。
	baselines, baselineErr := repository.ListDraftPriceBaselines(ctx, admin.ID)
	if baselineErr != nil || baselines == nil || len(baselines) != 1 {
		t.Fatalf("应返回一条非 nil 基线，got %+v err=%v", baselines, baselineErr)
	}
	if baselines[0].DraftID != draftID || baselines[0].PriceCents != 18000 {
		t.Fatalf("基线应取草稿当前售价 18000 分，got %+v", baselines[0])
	}
	// outcomes、outcomeErr 保存改价结果与失败原因。
	outcomes, outcomeErr := repository.ListRecentDraftRepriceOutcomes(ctx, admin.ID, 10)
	if outcomeErr != nil || outcomes == nil || len(outcomes) != 2 {
		t.Fatalf("应只保留 applied 与 uncertain 且关联草稿的两条结果，got %+v err=%v", outcomes, outcomeErr)
	}
	if outcomes[0].Status != "uncertain" || outcomes[0].AfterPriceCents != 17000 || outcomes[0].DraftID != draftID {
		t.Fatalf("结果应按时间倒序，首条为 uncertain，got %+v", outcomes[0])
	}
	if outcomes[1].Status != "applied" || outcomes[1].AfterPriceCents != 17500 {
		t.Fatalf("第二条应为 applied，got %+v", outcomes[1])
	}
	// limited、limitedErr 保存受条数限制的结果与失败原因。
	limited, limitedErr := repository.ListRecentDraftRepriceOutcomes(ctx, admin.ID, 1)
	if limitedErr != nil || len(limited) != 1 || limited[0].Status != "uncertain" {
		t.Fatalf("limit=1 应只返回最新一条，got %+v err=%v", limited, limitedErr)
	}
	// otherBaselines、otherBaselineErr 保存第二用户的基线与失败原因；必须是非 nil 空切片。
	otherBaselines, otherBaselineErr := repository.ListDraftPriceBaselines(ctx, other.ID)
	if otherBaselineErr != nil || otherBaselines == nil || len(otherBaselines) != 0 {
		t.Fatalf("第二用户没有草稿，应返回非 nil 空切片，got %+v err=%v", otherBaselines, otherBaselineErr)
	}
	// otherOutcomes、otherOutcomeErr 保存第二用户的改价结果与失败原因。
	otherOutcomes, otherOutcomeErr := repository.ListRecentDraftRepriceOutcomes(ctx, other.ID, 10)
	if otherOutcomeErr != nil || len(otherOutcomes) != 1 || otherOutcomes[0].AfterPriceCents != 15000 {
		t.Fatalf("改价结果必须按用户隔离，got %+v err=%v", otherOutcomes, otherOutcomeErr)
	}
}

// TestResaleDependenciesNewResaleReconcileRepository 验证组合根工厂在依赖缺失时降级为 nil 而不是 panic。
// 对账能力未接入时组合根需要拿到 nil 以便把端口置空，让 HTTP 层稳定返回「能力未接入」。
func TestResaleDependenciesNewResaleReconcileRepository(t *testing.T) {
	// nilDeps 是空指针依赖，工厂必须返回 nil。
	var nilDeps *ResaleDependencies
	// nilGot 是空指针依赖的工厂产出。
	if nilGot := nilDeps.NewResaleReconcileRepository(); nilGot != nil {
		t.Fatalf("空指针依赖应返回 nil，got %+v", nilGot)
	}
	// emptyDeps 是缺少数据库入口的依赖。
	emptyDeps := &ResaleDependencies{}
	// emptyGot 是缺少数据库入口时的工厂产出。
	if emptyGot := emptyDeps.NewResaleReconcileRepository(); emptyGot != nil {
		t.Fatalf("缺少 store 应返回 nil，got %+v", emptyGot)
	}
	// store、cleanup 是临时 SQLite 入口与释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// deps、depsErr 保存有效依赖与构造失败原因。
	deps, depsErr := NewResaleDependencies(store)
	if depsErr != nil {
		t.Fatalf("构造转卖依赖失败: %v", depsErr)
	}
	// repository 是工厂产出的仓储，必须复用同一数据库入口。
	repository := deps.NewResaleReconcileRepository()
	if repository == nil || repository.store != store {
		t.Fatalf("工厂应产出复用同一 store 的仓储，got %+v", repository)
	}
}
