package db

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// sampleResaleSale 返回一条字段齐全的销售单，便于逐字段核对读写一致性。
// userID、purchaseID、orderID 与 soldAtUnix 由调用方指定，其余字段使用固定占位值；
// 金额列单位为分，本层原样读写，成交时间由调用方显式传入而不从订单文本解析。
func sampleResaleSale(userID, purchaseID int64, orderID string, soldAtUnix int64) ResaleSale {
	return ResaleSale{
		UserID:        userID,
		PurchaseID:    purchaseID,
		OrderID:       orderID,
		CookieID:      "acc1",
		ItemID:        "item-1",
		AmountCents:   18000,
		Quantity:      "1",
		OrderStatus:   "paid",
		Returned:      false,
		SoldAtUnix:    soldAtUnix,
		CreatedAtUnix: soldAtUnix + 1,
		UpdatedAtUnix: soldAtUnix + 2,
	}
}

// seedResaleCandidateOrder 直接写入一条字段齐全的订单事实，createdAt 为订单创建时间文本，
// 用于精确控制候选订单的排序与归属。本方法只写 orders 行：账号行必须由 Cookies.CreateOwned 创建，
// 测试不得直接 INSERT 或 UPDATE cookies 表。
func seedResaleCandidateOrder(t *testing.T, s *Store, orderID, cookieID, itemID, createdAt string) {
	t.Helper()
	// ctx 是测试上下文。
	ctx := context.Background()
	// _, err 保存写入订单事实的数据库错误。
	if _, err := s.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, cookie_id, item_id, buyer_id, amount, quantity, order_status, paid_at, created_at)
		 VALUES (?,?,?,?,?,?,?,?,?)`,
		orderID, cookieID, itemID, "buyer-1", "180.00", "1", "paid", "2026-01-01 00:00:00", createdAt); err != nil {
		t.Fatalf("写入候选订单 %s: %v", orderID, err)
	}
}

// TestResaleSaleCRUDRoundTripAndOrdering 验证销售单写入返回自增主键、逐字段原样往返，
// 且列表按「成交时间倒序、同秒主键倒序」返回稳定次序。
func TestResaleSaleCRUDRoundTripAndOrdering(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是销售单归属用户。
	userID := seedResaleUser(t, s, "sale-crud")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// otherPurchaseID、otherPurchaseErr 保存同用户另一张采购单的主键与写入失败原因；用于验证按采购单过滤。
	otherPurchaseID, otherPurchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if otherPurchaseErr != nil {
		t.Fatalf("写入另一张采购单: %v", otherPurchaseErr)
	}

	// oldest 是成交时间最早的一条销售单。
	oldest := sampleResaleSale(userID, purchaseID, "order-oldest", 1700000100)
	// sameSecondFirst、sameSecondSecond 是成交时间相同、写入顺序不同的两条销售单。
	sameSecondFirst := sampleResaleSale(userID, purchaseID, "order-same-1", 1700000200)
	sameSecondFirst.AmountCents, sameSecondFirst.Quantity, sameSecondFirst.Returned = 99000, "2", true
	// sameSecondSecond 与上一条同秒，用来验证同秒按主键倒序。
	sameSecondSecond := sampleResaleSale(userID, purchaseID, "order-same-2", 1700000200)
	// otherPurchase 是挂在另一张采购单名下的销售单，验证按采购单过滤时不会串入。
	otherPurchase := sampleResaleSale(userID, otherPurchaseID, "order-other-purchase", 1700000300)

	// records 按写入顺序保存待写入的四条销售单。
	records := []ResaleSale{oldest, sameSecondFirst, sameSecondSecond, otherPurchase}
	// ids 按写入顺序保存各销售单主键。
	ids := make([]int64, 0, len(records))
	// record 是当前待写入的销售单。
	for _, record := range records {
		// id、createErr 保存当前销售单主键与写入失败原因。
		id, createErr := s.ResaleSales.Create(ctx, record)
		if createErr != nil || id <= 0 {
			t.Fatalf("写入销售单 %s: id=%d err=%v", record.OrderID, id, createErr)
		}
		ids = append(ids, id)
	}
	// position、id 是当前核对的自增主键下标与主键值。
	for position, id := range ids {
		if position > 0 && id <= ids[position-1] {
			t.Fatalf("自增主键必须随写入顺序递增: %v", ids)
		}
	}

	// index、record 是当前按写入顺序核对的销售单下标与原始值。
	for index, record := range records {
		// want 是补上主键后的写入值，用于逐字段核对读回结果。
		want := record
		want.ID = ids[index]
		// got、getErr 保存按主键读回的销售单与失败原因。
		got, getErr := s.ResaleSales.Get(ctx, userID, ids[index])
		if getErr != nil {
			t.Fatalf("按主键读取销售单 %s: %v", record.OrderID, getErr)
		}
		if *got != want {
			t.Fatalf("按主键读回值与写入值不一致:\n got=%+v\nwant=%+v", *got, want)
		}
		// byOrder、byOrderErr 保存按订单标识读回的销售单与失败原因。
		byOrder, byOrderErr := s.ResaleSales.GetByOrderID(ctx, userID, record.OrderID)
		if byOrderErr != nil || *byOrder != want {
			t.Fatalf("按订单标识读回值与写入值不一致:\n got=%+v\nwant=%+v err=%v", byOrder, want, byOrderErr)
		}
	}

	// list、listErr 保存该用户名下的全部销售单与失败原因。
	list, listErr := s.ResaleSales.List(ctx, userID)
	if listErr != nil || len(list) != 4 {
		t.Fatalf("用户名下应有四条销售单: %+v err=%v", list, listErr)
	}
	// expectedIDs 是按「成交时间倒序、同秒主键倒序」排出的主键次序。
	expectedIDs := []int64{ids[3], ids[2], ids[1], ids[0]}
	// position、expectedID 是当前核对的下标与该下标应命中的主键。
	for position, expectedID := range expectedIDs {
		if list[position].ID != expectedID {
			t.Fatalf("销售单列表次序错误: position=%d got=%d want=%d", position, list[position].ID, expectedID)
		}
	}

	// byPurchase、byPurchaseErr 保存该采购单名下的销售单与失败原因；另一张采购单的记录不得串入。
	byPurchase, byPurchaseErr := s.ResaleSales.ListByPurchase(ctx, userID, purchaseID)
	if byPurchaseErr != nil || len(byPurchase) != 3 {
		t.Fatalf("该采购单应有三条销售单: %+v err=%v", byPurchase, byPurchaseErr)
	}
	// purchaseExpectedIDs 是该采购单名下按同样排序规则应得出的主键次序。
	purchaseExpectedIDs := []int64{ids[2], ids[1], ids[0]}
	// position、expectedID 是当前核对的下标与该下标应命中的主键。
	for position, expectedID := range purchaseExpectedIDs {
		if byPurchase[position].ID != expectedID {
			t.Fatalf("按采购单列表次序错误: position=%d got=%d want=%d", position, byPurchase[position].ID, expectedID)
		}
	}
	// emptyList、emptyListErr 保存采购单不属于该用户时的读取结果与失败原因；必须为空切片而不是报错。
	emptyList, emptyListErr := s.ResaleSales.ListByPurchase(ctx, userID, purchaseID+999999)
	if emptyListErr != nil || len(emptyList) != 0 {
		t.Fatalf("采购单不存在时应返回空切片: %+v err=%v", emptyList, emptyListErr)
	}
}

// TestResaleSaleDuplicateOrderIDIsRejected 验证同一订单标识重复登记由唯一索引拦截并返回 ErrAlreadyExists，
// 跨用户重复登记同一订单同样被拦截；唯一索引是全局的，避免同一笔平台订单被记两次账。
func TestResaleSaleDuplicateOrderIDIsRejected(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、otherID 是两条互不相干的归属用户。
	ownerID, otherID := seedResaleUser(t, s, "sale-dup-owner"), seedResaleUser(t, s, "sale-dup-other")
	// ownerPurchaseID、ownerPurchaseErr 保存归属用户采购单的主键与写入失败原因。
	ownerPurchaseID, ownerPurchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(ownerID))
	if ownerPurchaseErr != nil {
		t.Fatalf("写入归属用户采购单: %v", ownerPurchaseErr)
	}
	// otherPurchaseID、otherPurchaseErr 保存另一用户采购单的主键与写入失败原因。
	otherPurchaseID, otherPurchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(otherID))
	if otherPurchaseErr != nil {
		t.Fatalf("写入另一用户采购单: %v", otherPurchaseErr)
	}

	// firstID、firstErr 保存首次登记的主键与写入失败原因。
	firstID, firstErr := s.ResaleSales.Create(ctx, sampleResaleSale(ownerID, ownerPurchaseID, "order-dup", 1700000100))
	if firstErr != nil || firstID <= 0 {
		t.Fatalf("首次登记应成功: id=%d err=%v", firstID, firstErr)
	}
	// _, sameUserErr 保存同用户重复登记的失败原因；必须命中 ErrAlreadyExists。
	if _, sameUserErr := s.ResaleSales.Create(ctx, sampleResaleSale(ownerID, ownerPurchaseID, "order-dup", 1700000200)); !errors.Is(sameUserErr, ErrAlreadyExists) {
		t.Fatalf("同用户重复登记同一订单必须返回 ErrAlreadyExists: %v", sameUserErr)
	}
	// _, crossUserErr 保存跨用户重复登记的失败原因；唯一索引按订单全局生效，必须同样被拦截。
	if _, crossUserErr := s.ResaleSales.Create(ctx, sampleResaleSale(otherID, otherPurchaseID, "order-dup", 1700000300)); !errors.Is(crossUserErr, ErrAlreadyExists) {
		t.Fatalf("跨用户重复登记同一订单必须返回 ErrAlreadyExists: %v", crossUserErr)
	}

	// list、listErr 保存归属用户名下的销售单与失败原因；两次冲突都不得留下任何记录。
	list, listErr := s.ResaleSales.List(ctx, ownerID)
	if listErr != nil || len(list) != 1 || list[0].ID != firstID || list[0].SoldAtUnix != 1700000100 {
		t.Fatalf("冲突登记不得留下记录或改写首次登记: %+v err=%v", list, listErr)
	}
	// otherList、otherListErr 保存另一用户名下的销售单与失败原因；跨用户冲突不得给另一用户留下记录。
	otherList, otherListErr := s.ResaleSales.List(ctx, otherID)
	if otherListErr != nil || len(otherList) != 0 {
		t.Fatalf("跨用户冲突不得留下记录: %+v err=%v", otherList, otherListErr)
	}
}

// TestResaleSaleIsolatesUsersAndHidesAmounts 验证销售单按用户隔离：跨用户按主键与按订单标识读取都返回 ErrNotFound，
// 且不返回任何记录指针，避免泄漏他人的成交金额。
func TestResaleSaleIsolatesUsersAndHidesAmounts(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、otherID 是两条互不相干的归属用户。
	ownerID, otherID := seedResaleUser(t, s, "sale-owner"), seedResaleUser(t, s, "sale-other")
	// purchaseID、purchaseErr 保存归属用户采购单的主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(ownerID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// saleID、saleErr 保存归属用户销售单的主键与写入失败原因。
	saleID, saleErr := s.ResaleSales.Create(ctx, sampleResaleSale(ownerID, purchaseID, "order-isolated", 1700000100))
	if saleErr != nil {
		t.Fatalf("写入销售单: %v", saleErr)
	}

	// foreign、foreignErr 保存跨用户按主键读取的结果与失败原因。
	foreign, foreignErr := s.ResaleSales.Get(ctx, otherID, saleID)
	if !errors.Is(foreignErr, ErrNotFound) || foreign != nil {
		t.Fatalf("跨用户按主键读取必须返回 ErrNotFound 且不泄漏记录: got=%+v err=%v", foreign, foreignErr)
	}
	// foreignByOrder、foreignByOrderErr 保存跨用户按订单标识读取的结果与失败原因。
	foreignByOrder, foreignByOrderErr := s.ResaleSales.GetByOrderID(ctx, otherID, "order-isolated")
	if !errors.Is(foreignByOrderErr, ErrNotFound) || foreignByOrder != nil {
		t.Fatalf("跨用户按订单标识读取必须返回 ErrNotFound 且不泄漏记录: got=%+v err=%v", foreignByOrder, foreignByOrderErr)
	}
	// missing、missingErr 保存订单标识不存在的读取结果与失败原因。
	missing, missingErr := s.ResaleSales.GetByOrderID(ctx, ownerID, "order-absent")
	if !errors.Is(missingErr, ErrNotFound) || missing != nil {
		t.Fatalf("订单标识不存在必须返回 ErrNotFound: got=%+v err=%v", missing, missingErr)
	}
	// foreignList、foreignListErr 保存另一用户名下的销售单列表与失败原因。
	foreignList, foreignListErr := s.ResaleSales.List(ctx, otherID)
	if foreignListErr != nil || len(foreignList) != 0 {
		t.Fatalf("另一用户名下必须没有销售单: %+v err=%v", foreignList, foreignListErr)
	}
	// foreignByPurchase、foreignByPurchaseErr 保存另一用户按归属用户采购单读取的结果与失败原因。
	foreignByPurchase, foreignByPurchaseErr := s.ResaleSales.ListByPurchase(ctx, otherID, purchaseID)
	if foreignByPurchaseErr != nil || len(foreignByPurchase) != 0 {
		t.Fatalf("跨用户按采购单读取必须为空: %+v err=%v", foreignByPurchase, foreignByPurchaseErr)
	}
	// own、ownErr 保存归属用户自己的读取结果与失败原因；记录必须仍然可读。
	own, ownErr := s.ResaleSales.Get(ctx, ownerID, saleID)
	if ownErr != nil || own == nil || own.AmountCents != 18000 {
		t.Fatalf("归属用户自己的销售单必须可读: got=%+v err=%v", own, ownErr)
	}
}

// TestResaleSaleCandidateOwnershipIsEnforcedInSQL 验证候选订单的归属限制写在同一条 SQL 里：
// 跨用户订单、已逻辑删除订单与不存在订单都读不到，已登记订单按 AlreadyRegistered 标记而不是被隐藏。
func TestResaleSaleCandidateOwnershipIsEnforcedInSQL(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、otherID 是两条互不相干的归属用户。
	ownerID, otherID := seedResaleUser(t, s, "sale-cand-owner"), seedResaleUser(t, s, "sale-cand-other")
	// ownerCookieID、otherCookieID 是两位用户各自的账号标识。
	ownerCookieID, otherCookieID := "cand-owner-acc", "cand-other-acc"
	// ownerCookieErr、otherCookieErr 保存账号创建失败原因；账号行只能经 Cookies.CreateOwned 写入。
	ownerCookieErr := s.Cookies.CreateOwned(ctx, ownerCookieID, "cv=owner", ownerID)
	// otherCookieErr 保存另一用户账号的创建失败原因。
	otherCookieErr := s.Cookies.CreateOwned(ctx, otherCookieID, "cv=other", otherID)
	if ownerCookieErr != nil || otherCookieErr != nil {
		t.Fatalf("创建账号失败: owner=%v other=%v", ownerCookieErr, otherCookieErr)
	}

	// older 是归属用户较早创建的候选订单；newer 是较晚创建的候选订单，用于验证按创建时间倒序。
	seedResaleCandidateOrder(t, s, "cand-older", ownerCookieID, "item-1", "2026-01-01 00:00:00")
	seedResaleCandidateOrder(t, s, "cand-newer", ownerCookieID, "item-1", "2026-01-02 00:00:00")
	// deleted 是稍后被逻辑删除的归属用户订单；它必须从候选里消失。
	seedResaleCandidateOrder(t, s, "cand-deleted", ownerCookieID, "item-1", "2026-01-03 00:00:00")
	// foreign 是另一用户账号下的订单；归属用户不得读到它。
	seedResaleCandidateOrder(t, s, "cand-foreign", otherCookieID, "item-1", "2026-01-04 00:00:00")
	// otherItem 是归属用户账号下其他商品的订单；按上架商品过滤时不得串入。
	seedResaleCandidateOrder(t, s, "cand-other-item", ownerCookieID, "item-2", "2026-01-05 00:00:00")
	// softDeleteErr 保存把 cand-deleted 标记为逻辑删除的失败原因。
	if _, softDeleteErr := s.DB.ExecContext(ctx,
		`UPDATE orders SET deleted_at=CURRENT_TIMESTAMP WHERE order_id=?`, "cand-deleted"); softDeleteErr != nil {
		t.Fatalf("逻辑删除订单: %v", softDeleteErr)
	}
	// purchaseID、purchaseErr 保存归属用户采购单的主键与写入失败原因；销售单外键要求采购单先存在。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(ownerID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// _, registerErr 保存为 cand-newer 登记销售单的失败原因；登记后候选仍须返回并被标记。
	if _, registerErr := s.ResaleSales.Create(ctx, sampleResaleSale(ownerID, purchaseID, "cand-newer", 1700000100)); registerErr != nil {
		t.Fatalf("登记销售单: %v", registerErr)
	}

	// candidates、candidatesErr 保存归属用户按上架账号与上架商品读到的候选订单与失败原因。
	candidates, candidatesErr := s.ResaleSales.ListCandidates(ctx, ownerID, ownerCookieID, "item-1")
	if candidatesErr != nil || len(candidates) != 2 {
		t.Fatalf("候选订单应恰好两条（已登记一条仍须返回）: %+v err=%v", candidates, candidatesErr)
	}
	if candidates[0].OrderID != "cand-newer" || candidates[1].OrderID != "cand-older" {
		t.Fatalf("候选订单必须按创建时间倒序: %+v", candidates)
	}
	if !candidates[0].AlreadyRegistered || candidates[1].AlreadyRegistered {
		t.Fatalf("已登记订单必须被标记而不是隐藏: %+v", candidates)
	}
	if candidates[0].CookieID != ownerCookieID || candidates[0].ItemID != "item-1" ||
		candidates[0].Amount != "180.00" || candidates[0].Quantity != "1" ||
		candidates[0].OrderStatus != "paid" || candidates[0].BuyerID != "buyer-1" ||
		candidates[0].CreatedAt == "" || candidates[0].PaidAt == "" {
		t.Fatalf("候选订单字段读回不符: %+v", candidates[0])
	}

	// foreignCandidates、foreignCandidatesErr 保存另一用户按归属用户账号读取的结果与失败原因。
	foreignCandidates, foreignCandidatesErr := s.ResaleSales.ListCandidates(ctx, otherID, ownerCookieID, "item-1")
	if foreignCandidatesErr != nil || len(foreignCandidates) != 0 {
		t.Fatalf("跨用户候选读取必须为空: %+v err=%v", foreignCandidates, foreignCandidatesErr)
	}
	// ownForeignCandidates、ownForeignCandidatesErr 保存归属用户按他人账号读取的结果与失败原因。
	ownForeignCandidates, ownForeignCandidatesErr := s.ResaleSales.ListCandidates(ctx, ownerID, otherCookieID, "item-1")
	if ownForeignCandidatesErr != nil || len(ownForeignCandidates) != 0 {
		t.Fatalf("按他人账号读取候选必须为空: %+v err=%v", ownForeignCandidates, ownForeignCandidatesErr)
	}

	// own、ownErr 保存归属用户读取自己订单事实的结果与失败原因。
	own, ownErr := s.ResaleSales.GetCandidateOrder(ctx, ownerID, "cand-older")
	if ownErr != nil || own == nil || own.OrderID != "cand-older" || own.Amount != "180.00" {
		t.Fatalf("归属用户必须能读到自己的订单事实: got=%+v err=%v", own, ownErr)
	}
	// foreignOrder、foreignOrderErr 保存跨用户读取他人订单事实的结果与失败原因。
	foreignOrder, foreignOrderErr := s.ResaleSales.GetCandidateOrder(ctx, ownerID, "cand-foreign")
	if !errors.Is(foreignOrderErr, ErrNotFound) || foreignOrder != nil {
		t.Fatalf("跨用户读取订单事实必须返回 ErrNotFound: got=%+v err=%v", foreignOrder, foreignOrderErr)
	}
	// deletedOrder、deletedOrderErr 保存读取已逻辑删除订单的结果与失败原因。
	deletedOrder, deletedOrderErr := s.ResaleSales.GetCandidateOrder(ctx, ownerID, "cand-deleted")
	if !errors.Is(deletedOrderErr, ErrNotFound) || deletedOrder != nil {
		t.Fatalf("已逻辑删除订单必须返回 ErrNotFound: got=%+v err=%v", deletedOrder, deletedOrderErr)
	}
	// absentOrder、absentOrderErr 保存读取不存在订单的结果与失败原因。
	absentOrder, absentOrderErr := s.ResaleSales.GetCandidateOrder(ctx, ownerID, "cand-absent")
	if !errors.Is(absentOrderErr, ErrNotFound) || absentOrder != nil {
		t.Fatalf("不存在的订单必须返回 ErrNotFound: got=%+v err=%v", absentOrder, absentOrderErr)
	}
}

// TestResaleSaleCandidateNullColumnsDoNotBreakScan 验证订单可空文本列为 NULL 时候选读取不报扫描错误：
// 有归属账号的行按空串归一后照常返回，cookie_id 为 NULL 的行因无法与账号关联而读不到。
func TestResaleSaleCandidateNullColumnsDoNotBreakScan(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是候选订单归属用户。
	userID := seedResaleUser(t, s, "sale-cand-null")
	// cookieID 是候选订单关联的账号标识。
	cookieID := "cand-null-acc"
	// cookieErr 保存账号创建失败原因。
	if cookieErr := s.Cookies.CreateOwned(ctx, cookieID, "cv=null", userID); cookieErr != nil {
		t.Fatalf("创建账号: %v", cookieErr)
	}

	// nullableErr 保存写入「可空列全为 NULL」的订单事实的数据库错误。
	if _, nullableErr := s.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, cookie_id, item_id, buyer_id, amount, quantity, order_status, paid_at, created_at)
		 VALUES (?,?,NULL,NULL,NULL,NULL,NULL,NULL,NULL)`, "cand-nullable", cookieID); nullableErr != nil {
		t.Fatalf("写入可空列为 NULL 的订单: %v", nullableErr)
	}
	// orphanErr 保存写入 cookie_id 为 NULL 的订单事实的数据库错误。
	if _, orphanErr := s.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, cookie_id, item_id, amount, quantity, created_at)
		 VALUES (?,NULL,NULL,NULL,NULL,NULL)`, "cand-orphan"); orphanErr != nil {
		t.Fatalf("写入无账号归属的订单: %v", orphanErr)
	}

	// got、gotErr 保存可空列订单的读取结果与失败原因；NULL 必须归一为空串而不是扫描报错。
	got, gotErr := s.ResaleSales.GetCandidateOrder(ctx, userID, "cand-nullable")
	if gotErr != nil || got == nil {
		t.Fatalf("可空列为 NULL 时读取不得报错: got=%+v err=%v", got, gotErr)
	}
	if got.OrderID != "cand-nullable" || got.CookieID != cookieID || got.ItemID != "" || got.Amount != "" ||
		got.Quantity != "" || got.OrderStatus != "" || got.BuyerID != "" || got.PaidAt != "" || got.CreatedAt != "" {
		t.Fatalf("可空列必须归一为空串: %+v", *got)
	}

	// orphan、orphanErr 保存无账号归属订单的读取结果与失败原因；无法关联账号时必须读不到。
	orphan, orphanErr := s.ResaleSales.GetCandidateOrder(ctx, userID, "cand-orphan")
	if !errors.Is(orphanErr, ErrNotFound) || orphan != nil {
		t.Fatalf("无账号归属的订单必须读不到且不报扫描错误: got=%+v err=%v", orphan, orphanErr)
	}
	// candidates、candidatesErr 保存按账号与商品过滤后的候选列表与失败原因；item_id 为 NULL 的行不参与匹配。
	candidates, candidatesErr := s.ResaleSales.ListCandidates(ctx, userID, cookieID, "item-1")
	if candidatesErr != nil || len(candidates) != 0 {
		t.Fatalf("item_id 为 NULL 的订单不应命中按商品过滤的候选: %+v err=%v", candidates, candidatesErr)
	}
}

// TestResaleSaleLiquidityElapsedSeconds 验证流动性明细只纳入「已上架且未退货」的成交，
// 成交早于上架时秒差为 0，且返回的是秒差本身而不做秒到天的除法。
func TestResaleSaleLiquidityElapsedSeconds(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、otherID 是两条互不相干的归属用户。
	ownerID, otherID := seedResaleUser(t, s, "sale-liq-owner"), seedResaleUser(t, s, "sale-liq-other")
	// listedAtUnix 是四张采购单共用的上架时间（Unix 秒），非 0 才会被纳入流动性统计。
	const listedAtUnix = int64(1700000000)

	// createPurchase 写入一张指定类目与上架时间的采购单并返回主键。
	createPurchase := func(userID int64, category string, listedAt int64) int64 {
		// purchase 是本次写入的采购单；类目与上架时间由调用方指定。
		purchase := sampleResalePurchase(userID)
		purchase.Category, purchase.ListedAtUnix = category, listedAt
		// id、err 保存采购单主键与写入失败原因。
		id, err := s.ResalePurchases.Create(ctx, purchase)
		if err != nil {
			t.Fatalf("写入采购单 %s: %v", category, err)
		}
		return id
	}
	// normalPurchaseID 是正常成交的采购单主键；成交时间比上架晚 90000 秒。
	normalPurchaseID := createPurchase(ownerID, "数码", listedAtUnix)
	// earlyPurchaseID 是成交早于上架的采购单主键；秒差必须被 SQL 归零。
	earlyPurchaseID := createPurchase(ownerID, "家电", listedAtUnix)
	// returnedPurchaseID 是已发生卖出退货的采购单主键；退货成交不代表正常周转。
	returnedPurchaseID := createPurchase(ownerID, "服饰", listedAtUnix)
	// unlistedPurchaseID 是上架时间为 0 的历史采购单主键；上架时间缺失的行不得纳入。
	unlistedPurchaseID := createPurchase(ownerID, "图书", 0)
	// sameSecondPurchaseID 是承载两条同秒成交的采购单主键，用于验证同秒按主键倒序。
	sameSecondPurchaseID := createPurchase(ownerID, "玩具", listedAtUnix)
	// foreignPurchaseID 是另一用户名下的采购单主键，用于验证跨用户成交不被纳入。
	foreignPurchaseID := createPurchase(otherID, "乐器", listedAtUnix)

	// normalSale 是成交时间比上架晚 90000 秒的销售单。
	normalSale := sampleResaleSale(ownerID, normalPurchaseID, "liq-normal", listedAtUnix+90000)
	// earlySale 是成交时间早于上架的销售单；SQL 的 ELSE 分支必须把秒差归零。
	earlySale := sampleResaleSale(ownerID, earlyPurchaseID, "liq-early", listedAtUnix-1000)
	// returnedSale 是已标记退货的销售单；不得纳入流动性明细。
	returnedSale := sampleResaleSale(ownerID, returnedPurchaseID, "liq-returned", listedAtUnix+50000)
	returnedSale.Returned = true
	// unlistedSale 是挂在未上架采购单名下的销售单；不得纳入流动性明细。
	unlistedSale := sampleResaleSale(ownerID, unlistedPurchaseID, "liq-unlisted", listedAtUnix+60000)
	// sameSecondFirst、sameSecondSecond 是同秒成交的两条销售单；按主键倒序返回。
	sameSecondFirst := sampleResaleSale(ownerID, sameSecondPurchaseID, "liq-same-1", listedAtUnix+90000)
	// sameSecondSecond 与上一条同秒成交，写入更晚因此主键更大。
	sameSecondSecond := sampleResaleSale(ownerID, sameSecondPurchaseID, "liq-same-2", listedAtUnix+90000)
	// foreignSale 是另一用户名下的销售单；不得出现在归属用户的明细里。
	foreignSale := sampleResaleSale(otherID, foreignPurchaseID, "liq-foreign", listedAtUnix+90000)

	// records 按写入顺序保存待写入的七条销售单。
	records := []ResaleSale{normalSale, earlySale, returnedSale, unlistedSale, sameSecondFirst, sameSecondSecond, foreignSale}
	// ids 按写入顺序保存各销售单主键。
	ids := make([]int64, 0, len(records))
	// record 是当前待写入的销售单。
	for _, record := range records {
		// id、createErr 保存当前销售单主键与写入失败原因。
		id, createErr := s.ResaleSales.Create(ctx, record)
		if createErr != nil {
			t.Fatalf("写入销售单 %s: %v", record.OrderID, createErr)
		}
		ids = append(ids, id)
	}

	// rows、rowsErr 保存归属用户的流动性明细与失败原因。
	rows, rowsErr := s.ResaleSales.ListLiquidityElapsedSeconds(ctx, ownerID)
	if rowsErr != nil {
		t.Fatalf("读取流动性明细: %v", rowsErr)
	}
	// expectedIDs 是按「成交时间倒序、同秒主键倒序」且过滤掉退货与未上架行后的主键次序。
	expectedIDs := []int64{ids[5], ids[4], ids[0], ids[1]}
	if len(rows) != len(expectedIDs) {
		t.Fatalf("流动性明细条数不符: got=%d want=%d rows=%+v", len(rows), len(expectedIDs), rows)
	}
	// position、expectedID 是当前核对的下标与该下标应命中的销售单主键。
	for position, expectedID := range expectedIDs {
		// sale、saleErr 保存按主键读回的销售单与失败原因；用于把明细行对回具体成交。
		sale, saleErr := s.ResaleSales.Get(ctx, ownerID, expectedID)
		if saleErr != nil {
			t.Fatalf("对照明细行时读取销售单 %d: %v", expectedID, saleErr)
		}
		// purchase、purchaseErr 保存该成交对应采购单的读回结果与失败原因。
		purchase, purchaseErr := s.ResalePurchases.Get(ctx, ownerID, sale.PurchaseID)
		if purchaseErr != nil {
			t.Fatalf("对照明细行时读取采购单 %d: %v", sale.PurchaseID, purchaseErr)
		}
		if rows[position].Category != purchase.Category {
			t.Fatalf("明细类目与采购单不一致: position=%d got=%s want=%s", position, rows[position].Category, purchase.Category)
		}
	}
	if rows[0].ElapsedSeconds != 90000 || rows[1].ElapsedSeconds != 90000 || rows[2].ElapsedSeconds != 90000 {
		t.Fatalf("本层只给秒差不做除法：90000 秒必须原样返回: %+v", rows)
	}
	if rows[3].ElapsedSeconds != 0 || rows[3].Category != "家电" {
		t.Fatalf("成交早于上架时秒差必须为 0: %+v", rows[3])
	}
	// foreignRows、foreignRowsErr 保存另一用户的流动性明细与失败原因；只应包含它自己的那一条成交。
	foreignRows, foreignRowsErr := s.ResaleSales.ListLiquidityElapsedSeconds(ctx, otherID)
	if foreignRowsErr != nil || len(foreignRows) != 1 || foreignRows[0].Category != "乐器" {
		t.Fatalf("另一用户流动性明细异常: %+v err=%v", foreignRows, foreignRowsErr)
	}
}

// TestResaleSaleListTruncatesAtHardLimit 验证列表读取超过硬上限时直接截断为 resaleSaleMaxLimit 条而不报错，
// 并且保留的是成交时间最新的一批；被截断的部分由应用层显式标记，本层不得静默丢数据或抛错。
func TestResaleSaleListTruncatesAtHardLimit(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是销售单归属用户。
	userID := seedResaleUser(t, s, "sale-limit")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// total 是本次写入的销售单条数，比硬上限多一条以便观察截断行为。
	total := resaleSaleMaxLimit + 1
	// transaction、beginErr 保存批量写入共用的事务与开启错误。
	transaction, beginErr := s.DB.BeginTx(ctx, nil)
	if beginErr != nil {
		t.Fatalf("开启事务: %v", beginErr)
	}
	// index 是当前写入的销售单序号，从 1 开始让成交时间随之递增。
	for index := 1; index <= total; index++ {
		// orderID 是当前序号对应的订单标识。
		orderID := fmt.Sprintf("sale-limit-%04d", index)
		// _, execErr 保存当前行的写入错误。
		if _, execErr := transaction.ExecContext(ctx,
			`INSERT INTO resale_sales (user_id, purchase_id, order_id, cookie_id, item_id, amount_cents, quantity,
			 order_status, returned, sold_at_unix, created_at_unix, updated_at_unix)
			 VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			userID, purchaseID, orderID, "acc1", "item-1", 18000, "1", "paid", 0,
			int64(1700000000+index), 1700000000, 1700000000); execErr != nil {
			t.Fatalf("写入第 %d 条销售单: %v", index, execErr)
		}
	}
	// commitErr 保存提交批量写入的错误。
	if commitErr := transaction.Commit(); commitErr != nil {
		t.Fatalf("提交批量写入: %v", commitErr)
	}

	// list、listErr 保存列表读取结果与失败原因；超限必须截断而不是报错。
	list, listErr := s.ResaleSales.List(ctx, userID)
	if listErr != nil || len(list) != resaleSaleMaxLimit {
		t.Fatalf("超过硬上限应截断为 %d 条: got=%d err=%v", resaleSaleMaxLimit, len(list), listErr)
	}
	if list[0].OrderID != "sale-limit-0501" {
		t.Fatalf("截断后必须保留成交时间最新的一条: got=%s", list[0].OrderID)
	}
	if list[len(list)-1].OrderID != "sale-limit-0002" {
		t.Fatalf("被截断的必须是最旧的一条: got=%s", list[len(list)-1].OrderID)
	}
}

// TestResaleSaleScanErrorIsNotSwallowed 验证销售单列类型异常时列表读取必须向上报错，
// 不能把扫描失败当成「没有销售单」返回空列表（那会让看板与毛利核算静默少算成交）。
// 本测试只在 SQLite 临时库上注入：列按整数亲和声明但仍会保留无法转换的文本值。
func TestResaleSaleScanErrorIsNotSwallowed(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是销售单归属用户。
	userID := seedResaleUser(t, s, "sale-scan")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// insertErr 保存直接写入异常金额列的数据库错误。
	if _, insertErr := s.DB.ExecContext(ctx,
		`INSERT INTO resale_sales (user_id, purchase_id, order_id, cookie_id, item_id, amount_cents, quantity,
		 order_status, returned, sold_at_unix, created_at_unix, updated_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		userID, purchaseID, "order-scan", "acc1", "item-1", "not-a-number", "1", "paid", 0,
		1700000100, 1700000101, 1700000102); insertErr != nil {
		t.Fatalf("写入异常金额列: %v", insertErr)
	}

	// list、listErr 保存列表读取的结果与失败原因；扫描失败必须报错而不是返回空列表。
	list, listErr := s.ResaleSales.List(ctx, userID)
	if listErr == nil || list != nil {
		t.Fatalf("金额列类型异常时列表读取必须报错: list=%+v err=%v", list, listErr)
	}
	// byPurchase、byPurchaseErr 保存按采购单读取的结果与失败原因；同样必须报错。
	byPurchase, byPurchaseErr := s.ResaleSales.ListByPurchase(ctx, userID, purchaseID)
	if byPurchaseErr == nil || byPurchase != nil {
		t.Fatalf("金额列类型异常时按采购单读取必须报错: list=%+v err=%v", byPurchase, byPurchaseErr)
	}
	// got、gotErr 保存单条读取的结果与失败原因；扫描失败不得伪装成 ErrNotFound。
	got, gotErr := s.ResaleSales.GetByOrderID(ctx, userID, "order-scan")
	if gotErr == nil || errors.Is(gotErr, ErrNotFound) || got != nil {
		t.Fatalf("金额列类型异常时单条读取必须返回真实错误: got=%+v err=%v", got, gotErr)
	}
}

// TestResaleSaleMissingTableSurfacesErrors 验证销售单表不可用时全部读写方法都返回真实错误：
// 单条读取不得伪装成 ErrNotFound，写入不得返回 0 主键却报成功，候选读取不得把故障吞成空列表。
func TestResaleSaleMissingTableSurfacesErrors(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是销售单归属用户。
	userID := seedResaleUser(t, s, "sale-missing-table")
	// cookieID 是候选订单关联的账号标识。
	cookieID := "sale-missing-acc"
	// cookieErr 保存账号创建失败原因。
	if cookieErr := s.Cookies.CreateOwned(ctx, cookieID, "cv=missing", userID); cookieErr != nil {
		t.Fatalf("创建账号: %v", cookieErr)
	}
	seedResaleCandidateOrder(t, s, "cand-missing", cookieID, "item-1", "2026-01-01 00:00:00")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// dropErr 保存删除销售单表以注入故障的数据库错误。
	if _, dropErr := s.DB.ExecContext(ctx, `DROP TABLE resale_sales`); dropErr != nil {
		t.Fatalf("注入故障失败: %v", dropErr)
	}

	// list、listErr 保存列表读取的结果与失败原因。
	list, listErr := s.ResaleSales.List(ctx, userID)
	if listErr == nil || list != nil {
		t.Fatalf("销售单表缺失时列表读取必须报错: list=%+v err=%v", list, listErr)
	}
	// byPurchase、byPurchaseErr 保存按采购单读取的结果与失败原因。
	byPurchase, byPurchaseErr := s.ResaleSales.ListByPurchase(ctx, userID, purchaseID)
	if byPurchaseErr == nil || byPurchase != nil {
		t.Fatalf("销售单表缺失时按采购单读取必须报错: list=%+v err=%v", byPurchase, byPurchaseErr)
	}
	// got、gotErr 保存按主键读取的结果与失败原因；表缺失是真实故障，不能伪装成 ErrNotFound。
	got, gotErr := s.ResaleSales.Get(ctx, userID, 1)
	if gotErr == nil || errors.Is(gotErr, ErrNotFound) || got != nil {
		t.Fatalf("销售单表缺失时按主键读取必须返回真实错误: got=%+v err=%v", got, gotErr)
	}
	// byOrder、byOrderErr 保存按订单标识读取的结果与失败原因。
	byOrder, byOrderErr := s.ResaleSales.GetByOrderID(ctx, userID, "order-any")
	if byOrderErr == nil || errors.Is(byOrderErr, ErrNotFound) || byOrder != nil {
		t.Fatalf("销售单表缺失时按订单标识读取必须返回真实错误: got=%+v err=%v", byOrder, byOrderErr)
	}
	// id、createErr 保存写入的主键与失败原因；失败时不得返回 0 主键却报成功。
	id, createErr := s.ResaleSales.Create(ctx, sampleResaleSale(userID, purchaseID, "order-missing", 1700000100))
	if createErr == nil || id != 0 {
		t.Fatalf("销售单表缺失时写入必须报错且不返回主键: id=%d err=%v", id, createErr)
	}
	// candidates、candidatesErr 保存候选读取的结果与失败原因；已登记标记子查询失败不得吞成空列表。
	candidates, candidatesErr := s.ResaleSales.ListCandidates(ctx, userID, cookieID, "item-1")
	if candidatesErr == nil || candidates != nil {
		t.Fatalf("销售单表缺失时候选读取必须报错: list=%+v err=%v", candidates, candidatesErr)
	}
	// liquidity、liquidityErr 保存流动性明细读取的结果与失败原因。
	liquidity, liquidityErr := s.ResaleSales.ListLiquidityElapsedSeconds(ctx, userID)
	if liquidityErr == nil || liquidity != nil {
		t.Fatalf("销售单表缺失时流动性明细读取必须报错: rows=%+v err=%v", liquidity, liquidityErr)
	}
	// candidate、candidateErr 保存单条订单事实读取的结果与失败原因；它不依赖销售单表，必须仍然可读。
	candidate, candidateErr := s.ResaleSales.GetCandidateOrder(ctx, userID, "cand-missing")
	if candidateErr != nil || candidate == nil || candidate.OrderID != "cand-missing" {
		t.Fatalf("订单事实读取不依赖销售单表，必须仍然可读: got=%+v err=%v", candidate, candidateErr)
	}
}
