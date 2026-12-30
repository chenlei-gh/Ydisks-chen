package db

import (
	"context"
	"errors"
	"testing"
)

// b13SampleReconcileCase 返回一条字段齐全的对账待办，便于逐字段核对读写一致性。
// userID、caseType、orderID 与 activeKey 由调用方指定，其余字段使用固定占位值；
// 金额列单位为分，本层原样读写，状态取值合法性由应用层校验。
func b13SampleReconcileCase(userID int64, caseType, orderID, activeKey string) ResaleReconcileCase {
	return ResaleReconcileCase{
		UserID:        userID,
		CaseType:      caseType,
		OrderID:       orderID,
		CookieID:      "acc1",
		ItemID:        "item-1",
		PurchaseID:    7,
		SaleID:        9,
		OrderStatus:   "completed",
		AmountCents:   18000,
		Reason:        "自动成交金额与本地台账不一致",
		Status:        "pending",
		ActiveKey:     activeKey,
		CreatedAtUnix: 1700000100,
		UpdatedAtUnix: 1700000200,
	}
}

// TestB13ResaleReconcileCreateIsIdempotentPerActiveKey 验证首次创建返回 created=true，
// 同一未结案唯一键重复创建返回已有记录且 created=false、主键不变。
func TestB13ResaleReconcileCreateIsIdempotentPerActiveKey(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// userID 是待办归属用户。
	userID := seedResaleUser(t, store, "b13-reconcile-idem")
	// activeKey 是未结案唯一键。
	activeKey := "7:auto_sale:order-1"

	// created、createdFlag、createErr 保存首次创建的结果。
	created, createdFlag, createErr := store.ResaleReconcileCases.Create(ctx, b13SampleReconcileCase(userID, "auto_sale", "order-1", activeKey))
	if createErr != nil || !createdFlag {
		t.Fatalf("首次创建应成功且 created=true: case=%+v created=%v err=%v", created, createdFlag, createErr)
	}
	if created.ID <= 0 || created.ActiveKey != activeKey || created.Status != "pending" {
		t.Fatalf("首次创建结果字段异常: %+v", created)
	}

	// again、againFlag、againErr 保存同键重复创建的结果；必须复用已有记录。
	again, againFlag, againErr := store.ResaleReconcileCases.Create(ctx, b13SampleReconcileCase(userID, "auto_sale", "order-1", activeKey))
	if againErr != nil || againFlag {
		t.Fatalf("重复创建应返回已有记录且 created=false: case=%+v created=%v err=%v", again, againFlag, againErr)
	}
	if again.ID != created.ID {
		t.Fatalf("重复创建必须复用已有主键: 首次=%d 再次=%d", created.ID, again.ID)
	}

	// byKey、byKeyErr 保存按唯一键读取的结果。
	byKey, byKeyErr := store.ResaleReconcileCases.GetPendingByActiveKey(ctx, userID, activeKey)
	if byKeyErr != nil || byKey.ID != created.ID {
		t.Fatalf("按唯一键读取应命中同一条: case=%+v err=%v", byKey, byKeyErr)
	}
	// _, missingErr 保存不存在的唯一键读取结果，必须是 ErrNotFound。
	if _, missingErr := store.ResaleReconcileCases.GetPendingByActiveKey(ctx, userID, "7:auto_sale:absent"); !errors.Is(missingErr, ErrNotFound) {
		t.Fatalf("不存在的唯一键应返回 ErrNotFound，实际=%v", missingErr)
	}
}

// TestB13ResaleReconcileCreateWithoutActiveKeyAlwaysInserts 验证空唯一键时每次都新建，
// 且空键落库为 NULL 读回空串。
func TestB13ResaleReconcileCreateWithoutActiveKeyAlwaysInserts(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// userID 是待办归属用户。
	userID := seedResaleUser(t, store, "b13-reconcile-nokey")

	// first、firstFlag、firstErr 保存第一次无键创建的结果。
	first, firstFlag, firstErr := store.ResaleReconcileCases.Create(ctx, b13SampleReconcileCase(userID, "auto_refund", "order-2", ""))
	if firstErr != nil || !firstFlag || first.ActiveKey != "" {
		t.Fatalf("无键创建应成功且读回空串: case=%+v created=%v err=%v", first, firstFlag, firstErr)
	}
	// second、secondFlag、secondErr 保存第二次无键创建的结果；无键不参与去重。
	second, secondFlag, secondErr := store.ResaleReconcileCases.Create(ctx, b13SampleReconcileCase(userID, "auto_refund", "order-2", ""))
	if secondErr != nil || !secondFlag || second.ID == first.ID {
		t.Fatalf("无键创建不应去重: case=%+v created=%v err=%v", second, secondFlag, secondErr)
	}
}

// TestB13ResaleReconcileGetAndUpdateStatusIsolateUsers 验证读取与结案都按用户隔离，
// 跨用户访问返回 ErrNotFound。
func TestB13ResaleReconcileGetAndUpdateStatusIsolateUsers(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// ownerID 是待办归属用户的主键。
	ownerID := seedResaleUser(t, store, "b13-reconcile-owner")
	// otherID 是与归属用户无关的另一用户主键，用于验证跨用户隔离。
	otherID := seedResaleUser(t, store, "b13-reconcile-other")

	// owned、ownedFlag、ownedErr 保存归属用户的待办创建结果。
	owned, ownedFlag, ownedErr := store.ResaleReconcileCases.Create(ctx, b13SampleReconcileCase(ownerID, "auto_sale", "order-3", "9:auto_sale:order-3"))
	if ownedErr != nil || !ownedFlag {
		t.Fatalf("创建待办失败: created=%v err=%v", ownedFlag, ownedErr)
	}

	// _, foreignGetErr 保存另一用户读取的结果，必须是 ErrNotFound。
	if _, foreignGetErr := store.ResaleReconcileCases.Get(ctx, otherID, owned.ID); !errors.Is(foreignGetErr, ErrNotFound) {
		t.Fatalf("跨用户读取应返回 ErrNotFound，实际=%v", foreignGetErr)
	}
	// _, missingGetErr 保存不存在的待办读取结果，必须是 ErrNotFound。
	if _, missingGetErr := store.ResaleReconcileCases.Get(ctx, ownerID, owned.ID+1000); !errors.Is(missingGetErr, ErrNotFound) {
		t.Fatalf("不存在的待办应返回 ErrNotFound，实际=%v", missingGetErr)
	}
	// _, foreignUpdateErr 保存另一用户结案的结果，必须是 ErrNotFound。
	if _, foreignUpdateErr := store.ResaleReconcileCases.UpdateStatus(ctx, otherID, owned.ID, "resolved", 1700000300); !errors.Is(foreignUpdateErr, ErrNotFound) {
		t.Fatalf("跨用户结案应返回 ErrNotFound，实际=%v", foreignUpdateErr)
	}
	// foreignList、foreignListErr 保存另一用户的列表结果，必须为空。
	foreignList, foreignListErr := store.ResaleReconcileCases.List(ctx, otherID, "all", 0)
	if foreignListErr != nil || len(foreignList) != 0 {
		t.Fatalf("另一用户不应看到任何待办: list=%+v err=%v", foreignList, foreignListErr)
	}
}

// TestB13ResaleReconcileUpdateStatusReleasesActiveKey 验证结案后 active_key 置 NULL 读回空串，
// 且同一唯一键可以再次新建 pending 待办。
func TestB13ResaleReconcileUpdateStatusReleasesActiveKey(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// userID 是待办归属用户。
	userID := seedResaleUser(t, store, "b13-reconcile-resolve")
	// activeKey 是本用例使用的未结案唯一键。
	activeKey := "11:auto_sale:order-4"

	// first、firstFlag、firstErr 保存首次创建结果。
	first, firstFlag, firstErr := store.ResaleReconcileCases.Create(ctx, b13SampleReconcileCase(userID, "auto_sale", "order-4", activeKey))
	if firstErr != nil || !firstFlag {
		t.Fatalf("首次创建失败: created=%v err=%v", firstFlag, firstErr)
	}

	// resolved、resolveErr 保存结案后的最新行。
	resolved, resolveErr := store.ResaleReconcileCases.UpdateStatus(ctx, userID, first.ID, "resolved", 1700000400)
	if resolveErr != nil {
		t.Fatalf("结案失败: %v", resolveErr)
	}
	if resolved.Status != "resolved" || resolved.ActiveKey != "" || resolved.UpdatedAtUnix != 1700000400 {
		t.Fatalf("结案后字段异常: %+v", resolved)
	}

	// _, pendingErr 保存结案后按唯一键读取 pending 的结果；结案已释放该键，必须 ErrNotFound。
	if _, pendingErr := store.ResaleReconcileCases.GetPendingByActiveKey(ctx, userID, activeKey); !errors.Is(pendingErr, ErrNotFound) {
		t.Fatalf("结案后唯一键应已释放，实际=%v", pendingErr)
	}

	// second、secondFlag、secondErr 保存结案后同键重建的结果；唯一索引必须放行。
	second, secondFlag, secondErr := store.ResaleReconcileCases.Create(ctx, b13SampleReconcileCase(userID, "auto_sale", "order-4", activeKey))
	if secondErr != nil || !secondFlag || second.ID == first.ID {
		t.Fatalf("结案后同键应能新建: case=%+v created=%v err=%v", second, secondFlag, secondErr)
	}
}

// TestB13ResaleReconcileListFiltersAndBounds 验证列表的状态过滤、硬上限截断与非 nil 空切片。
func TestB13ResaleReconcileListFiltersAndBounds(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// userID 是待办归属用户。
	userID := seedResaleUser(t, store, "b13-reconcile-list")

	// empty、emptyErr 保存没有任何待办时的列表结果；必须是非 nil 空切片。
	empty, emptyErr := store.ResaleReconcileCases.List(ctx, userID, "pending", 0)
	if emptyErr != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("空列表必须非 nil 且长度为 0: list=%#v err=%v", empty, emptyErr)
	}

	// index 是当前构造的待办序号，用于生成互不相同的订单与唯一键。
	for index := 0; index < 3; index++ {
		// orderID 是本条待办的订单标识。
		orderID := "order-list-" + string(rune('a'+index))
		// activeKey 是本条待办的唯一键，同键重复创建必须被去重。
		activeKey := "13:auto_sale:" + orderID
		// sample 是本条待办的写入内容；更新时间随序号递增，便于断言倒序。
		sample := b13SampleReconcileCase(userID, "auto_sale", orderID, activeKey)
		sample.UpdatedAtUnix = 1700000200 + int64(index)
		// _, createdFlag、createErr 保存本条待办的创建结果。
		_, createdFlag, createErr := store.ResaleReconcileCases.Create(ctx, sample)
		if createErr != nil || !createdFlag {
			t.Fatalf("创建第 %d 条待办失败: created=%v err=%v", index, createdFlag, createErr)
		}
	}
	// pending、pendingErr 保存 pending 过滤结果；三条都还没有结案。
	pending, pendingErr := store.ResaleReconcileCases.List(ctx, userID, "pending", 0)
	if pendingErr != nil || len(pending) != 3 {
		t.Fatalf("pending 过滤应返回三条: list=%+v err=%v", pending, pendingErr)
	}
	// 列表按 updated_at_unix 倒序，同秒按主键倒序。
	if pending[0].UpdatedAtUnix < pending[2].UpdatedAtUnix {
		t.Fatalf("列表应按更新时间倒序: %+v", pending)
	}
	// emptyStatus、emptyStatusErr 保存空串状态的过滤结果；空串按 pending 处理。
	emptyStatus, emptyStatusErr := store.ResaleReconcileCases.List(ctx, userID, "", 0)
	if emptyStatusErr != nil || len(emptyStatus) != 3 {
		t.Fatalf("空串状态应按 pending 处理: list=%+v err=%v", emptyStatus, emptyStatusErr)
	}
	// resolved、resolvedErr 保存 resolved 过滤结果；尚未结案，必须为空。
	resolved, resolvedErr := store.ResaleReconcileCases.List(ctx, userID, "resolved", 0)
	if resolvedErr != nil || len(resolved) != 0 {
		t.Fatalf("resolved 过滤应为空: list=%+v err=%v", resolved, resolvedErr)
	}
	// all、allErr 保存 all 过滤结果；all 不加状态过滤。
	all, allErr := store.ResaleReconcileCases.List(ctx, userID, "all", 0)
	if allErr != nil || len(all) != 3 {
		t.Fatalf("all 过滤应返回三条: list=%+v err=%v", all, allErr)
	}
	// bounded、boundedErr 保存 limit 生效的结果。
	bounded, boundedErr := store.ResaleReconcileCases.List(ctx, userID, "all", 2)
	if boundedErr != nil || len(bounded) != 2 {
		t.Fatalf("limit=2 应只返回两条: list=%+v err=%v", bounded, boundedErr)
	}
	// hardBounded、hardBoundedErr 保存超过硬上限时的结果；必须截断到硬上限而不是报错。
	hardBounded, hardBoundedErr := store.ResaleReconcileCases.List(ctx, userID, "all", 1000)
	if hardBoundedErr != nil || len(hardBounded) != 3 {
		t.Fatalf("超出硬上限应截断而不报错: list=%+v err=%v", hardBounded, hardBoundedErr)
	}
}

// TestB13ListListedPurchaseIDsFiltersAndBounds 验证只返回同用户、同账号、同商品且仍为 listed 的采购单主键。
func TestB13ListListedPurchaseIDsFiltersAndBounds(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// userID 是被查询采购单的归属用户主键。
	userID := seedResaleUser(t, store, "b13-listed-owner")
	// otherID 是无关用户主键，用于验证查询不串用户。
	otherID := seedResaleUser(t, store, "b13-listed-other")

	// seedListed 写入一条采购单并返回其主键；status、cookieID、itemID 由调用方指定。
	seedListed := func(ownerID int64, status, cookieID, itemID string) int64 {
		// purchase 是本条采购单的写入内容。
		purchase := sampleResalePurchase(ownerID)
		purchase.Status = status
		purchase.ListedCookieID = cookieID
		purchase.ListedItemID = itemID
		// id、createErr 保存新建采购单主键与写入错误。
		id, createErr := store.ResalePurchases.Create(ctx, purchase)
		if createErr != nil {
			t.Fatalf("写入采购单失败: %v", createErr)
		}
		return id
	}
	// firstID 是同用户同账号同商品的第一条在售采购单主键。
	firstID := seedListed(userID, "listed", "acc1", "item-1")
	// secondID 是同用户同账号同商品的第二条在售采购单主键，应排在 firstID 之后。
	secondID := seedListed(userID, "listed", "acc1", "item-1")
	// 下面这条是同用户同商品但不同账号的在售采购单，不应命中。
	seedListed(userID, "listed", "acc2", "item-1")
	// 下面这条是同用户同账号同商品但已售出的采购单，不应命中。
	seedListed(userID, "sold", "acc1", "item-1")
	// 下面这条是另一用户的同账号同商品在售采购单，不应命中。
	seedListed(otherID, "listed", "acc1", "item-1")

	// ids、idsErr 保存按主键升序的查询结果。
	ids, idsErr := store.ResalePurchases.ListListedPurchaseIDs(ctx, userID, "acc1", "item-1", 0)
	if idsErr != nil {
		t.Fatalf("查询在售采购单失败: %v", idsErr)
	}
	if len(ids) != 2 || ids[0] != firstID || ids[1] != secondID {
		t.Fatalf("默认应返回两条同用户在售采购单并按主键升序: ids=%v 期望=[%d %d]", ids, firstID, secondID)
	}

	// limited、limitedErr 保存 limit=1 的结果。
	limited, limitedErr := store.ResalePurchases.ListListedPurchaseIDs(ctx, userID, "acc1", "item-1", 1)
	if limitedErr != nil || len(limited) != 1 || limited[0] != firstID {
		t.Fatalf("limit=1 应只返回最早一条: ids=%v err=%v", limited, limitedErr)
	}
	// capped、cappedErr 保存超过硬上限的结果；必须截断到 10 条以内而不报错。
	capped, cappedErr := store.ResalePurchases.ListListedPurchaseIDs(ctx, userID, "acc1", "item-1", 999)
	if cappedErr != nil || len(capped) != 2 {
		t.Fatalf("超出硬上限应截断而不报错: ids=%v err=%v", capped, cappedErr)
	}
	// missing、missingErr 保存不匹配账号商品的结果；必须是非 nil 空切片。
	missing, missingErr := store.ResalePurchases.ListListedPurchaseIDs(ctx, userID, "acc-absent", "item-absent", 0)
	if missingErr != nil || missing == nil || len(missing) != 0 {
		t.Fatalf("不匹配时必须返回非 nil 空切片: ids=%#v err=%v", missing, missingErr)
	}
}
