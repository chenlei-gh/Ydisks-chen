package db

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// sampleResaleReturn 返回一条字段齐全的退货对账记录，便于逐字段核对读写一致性。
// userID、purchaseID、saleID、kind 与 occurredAtUnix 由调用方指定，其余字段使用固定占位值；
// 金额列单位为分，本层原样读写，既不重算也不覆盖使用者填写值。
func sampleResaleReturn(userID, purchaseID, saleID int64, kind string, occurredAtUnix int64) ResaleReturn {
	return ResaleReturn{
		UserID:          userID,
		PurchaseID:      purchaseID,
		SaleID:          saleID,
		Kind:            kind,
		Responsibility:  "seller",
		RefundCents:     18000,
		ActualLossCents: 1234,
		Note:            "买家退回，外包装破损",
		OccurredAtUnix:  occurredAtUnix,
		CreatedAtUnix:   occurredAtUnix + 1,
	}
}

// TestResaleReturnAppendOnlyRoundTripAndOrdering 验证退货对账按发生时间倒序、同秒按主键倒序返回，
// 金额与文本逐字段原样往返，且同一采购单写入新记录不会覆盖历史记录。
func TestResaleReturnAppendOnlyRoundTripAndOrdering(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是退货记录归属用户。
	userID := seedResaleUser(t, s, "return-append")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}

	// earliest 是发生时间最早的一条买入退款；金额与责任方刻意留零，验证零值原样落库。
	earliest := sampleResaleReturn(userID, purchaseID, 0, "buy_refund", 1700000100)
	earliest.RefundCents, earliest.ActualLossCents, earliest.Responsibility = 0, 0, ""
	// sameSecondFirst 是与下一条同秒发生、但先写入的卖出退货。
	sameSecondFirst := sampleResaleReturn(userID, purchaseID, 11, "sell_return", 1700000200)
	// sameSecondSecond 是后写入的同秒卖出退货；金额与说明刻意换成另一组值，验证同秒次序不靠内容区分。
	sameSecondSecond := sampleResaleReturn(userID, purchaseID, 12, "sell_return", 1700000200)
	sameSecondSecond.RefundCents, sameSecondSecond.ActualLossCents = 99000, 4321
	sameSecondSecond.Note = ""

	// records 按写入顺序保存待写入的三条退货记录。
	records := []ResaleReturn{earliest, sameSecondFirst, sameSecondSecond}
	// ids 按写入顺序保存各记录主键。
	ids := make([]int64, 0, len(records))
	// record 是当前待写入的退货记录。
	for _, record := range records {
		// id、createErr 保存当前记录主键与写入失败原因。
		id, createErr := s.ResaleReturns.Create(ctx, record)
		if createErr != nil || id <= 0 {
			t.Fatalf("写入退货记录: id=%d err=%v", id, createErr)
		}
		ids = append(ids, id)
	}
	if ids[0] >= ids[1] || ids[1] >= ids[2] {
		t.Fatalf("自增主键必须随写入顺序递增: %v", ids)
	}

	// list、listErr 保存该采购单名下的全部退货记录与失败原因。
	list, listErr := s.ResaleReturns.ListByPurchase(ctx, userID, purchaseID)
	if listErr != nil || len(list) != 3 {
		t.Fatalf("该采购单应有三条退货记录: %+v err=%v", list, listErr)
	}
	// expectedIDs 是按「发生时间倒序、同秒主键倒序」排出的主键次序。
	expectedIDs := []int64{ids[2], ids[1], ids[0]}
	// position、expectedID 是当前核对的下标与该下标应命中的主键。
	for position, expectedID := range expectedIDs {
		if list[position].ID != expectedID {
			t.Fatalf("退货列表次序错误: position=%d got=%d want=%d", position, list[position].ID, expectedID)
		}
	}

	// index、record 是当前按写入顺序核对的记录下标与原始值。
	for index, record := range records {
		// want 是补上主键后的写入值，用于逐字段核对读回结果。
		want := record
		want.ID = ids[index]
		// got、getErr 保存读回记录与失败原因。
		got, getErr := s.ResaleReturns.Get(ctx, userID, ids[index])
		if getErr != nil {
			t.Fatalf("读取退货记录 %d: %v", ids[index], getErr)
		}
		if *got != want {
			t.Fatalf("读回值与写入值不一致:\n got=%+v\nwant=%+v", *got, want)
		}
	}

	// byUser、byUserErr 保存该用户名下的全部退货记录与失败原因。
	byUser, byUserErr := s.ResaleReturns.ListByUser(ctx, userID)
	if byUserErr != nil || len(byUser) != 3 || byUser[0].ID != ids[2] {
		t.Fatalf("用户名下退货列表异常: %+v err=%v", byUser, byUserErr)
	}

	// again 是同一销售单主键上的第二次登记；只追加设计要求它新增一行而不是覆盖历史。
	again := sampleResaleReturn(userID, purchaseID, 12, "sell_return", 1700000200)
	again.Note = "第二次登记"
	// againID、againErr 保存第二次登记的主键与写入失败原因。
	againID, againErr := s.ResaleReturns.Create(ctx, again)
	if againErr != nil || againID <= ids[2] {
		t.Fatalf("第二次登记必须新增一行: id=%d err=%v", againID, againErr)
	}
	// afterAgain、afterAgainErr 保存追加后的列表与失败原因。
	afterAgain, afterAgainErr := s.ResaleReturns.ListByPurchase(ctx, userID, purchaseID)
	if afterAgainErr != nil || len(afterAgain) != 4 {
		t.Fatalf("追加后应有四条退货记录: %+v err=%v", afterAgain, afterAgainErr)
	}
	// historic、historicErr 保存第一次登记的读回结果与失败原因；追加不得改写它的金额与说明。
	historic, historicErr := s.ResaleReturns.Get(ctx, userID, ids[2])
	if historicErr != nil || historic.RefundCents != 99000 || historic.ActualLossCents != 4321 || historic.Note != "" {
		t.Fatalf("追加写入不得覆盖历史记录: %+v err=%v", historic, historicErr)
	}
}

// TestResaleReturnIsolatesUsersAndPurchases 验证退货记录按用户与采购单双重隔离：
// 跨用户读取一律返回 ErrNotFound 且不泄漏金额，跨归属列表返回空切片而不是他人记录。
func TestResaleReturnIsolatesUsersAndPurchases(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、otherID 是两条互不相干的归属用户。
	ownerID, otherID := seedResaleUser(t, s, "return-owner"), seedResaleUser(t, s, "return-other")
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
	// returnID、returnErr 保存归属用户退货记录的主键与写入失败原因。
	returnID, returnErr := s.ResaleReturns.Create(ctx, sampleResaleReturn(ownerID, ownerPurchaseID, 0, "buy_refund", 1700000100))
	if returnErr != nil {
		t.Fatalf("写入退货记录: %v", returnErr)
	}

	// foreign、foreignErr 保存跨用户单条读取的结果与失败原因；必须命中 ErrNotFound 且不返回任何金额。
	foreign, foreignErr := s.ResaleReturns.Get(ctx, otherID, returnID)
	if !errors.Is(foreignErr, ErrNotFound) || foreign != nil {
		t.Fatalf("跨用户读取必须返回 ErrNotFound 且不泄漏记录: got=%+v err=%v", foreign, foreignErr)
	}
	// missing、missingErr 保存主键不存在的读取结果与失败原因。
	missing, missingErr := s.ResaleReturns.Get(ctx, ownerID, returnID+100000)
	if !errors.Is(missingErr, ErrNotFound) || missing != nil {
		t.Fatalf("主键不存在必须返回 ErrNotFound: got=%+v err=%v", missing, missingErr)
	}

	// foreignList、foreignListErr 保存跨用户按采购单读取的结果与失败原因。
	foreignList, foreignListErr := s.ResaleReturns.ListByPurchase(ctx, otherID, ownerPurchaseID)
	if foreignListErr != nil || len(foreignList) != 0 {
		t.Fatalf("跨用户按采购单读取必须为空: %+v err=%v", foreignList, foreignListErr)
	}
	// wrongPurchaseList、wrongPurchaseErr 保存用户正确但采购单不匹配的读取结果与失败原因。
	wrongPurchaseList, wrongPurchaseErr := s.ResaleReturns.ListByPurchase(ctx, ownerID, otherPurchaseID)
	if wrongPurchaseErr != nil || len(wrongPurchaseList) != 0 {
		t.Fatalf("采购单不匹配必须为空: %+v err=%v", wrongPurchaseList, wrongPurchaseErr)
	}
	// otherUserList、otherUserErr 保存另一用户名下的全部退货记录与失败原因。
	otherUserList, otherUserErr := s.ResaleReturns.ListByUser(ctx, otherID)
	if otherUserErr != nil || len(otherUserList) != 0 {
		t.Fatalf("另一用户名下必须没有退货记录: %+v err=%v", otherUserList, otherUserErr)
	}
	// ownList、ownListErr 保存归属用户自己的读取结果与失败原因；记录必须仍然可读。
	ownList, ownListErr := s.ResaleReturns.ListByPurchase(ctx, ownerID, ownerPurchaseID)
	if ownListErr != nil || len(ownList) != 1 || ownList[0].ID != returnID {
		t.Fatalf("归属用户自己的退货记录必须可读: %+v err=%v", ownList, ownListErr)
	}
}

// TestResaleReturnStoreHasNoUpdateOrDelete 锁定退货对账「只追加」的仓储边界：
// 覆盖或删除会让毛利核算读到被改写的历史，因此仓储刻意不提供任何改写与删除方法。
func TestResaleReturnStoreHasNoUpdateOrDelete(t *testing.T) {
	// storeType 是退货仓储的指针类型，用于枚举其导出的写入方法集合。
	storeType := reflect.TypeOf(&ResaleReturns{})
	// forbidden 是设计刻意不提供的方法名；一旦有人补上，本测试会立刻失败并要求重新评审。
	forbidden := []string{"Update", "UpdateTx", "Delete", "DeleteTx", "Save"}
	// name 是当前待核对的方法名。
	for _, name := range forbidden {
		// method、exists 保存按名称查到的方法与是否命中。
		method, exists := storeType.MethodByName(name)
		if exists {
			t.Fatalf("退货对账必须保持只追加：不得提供 %s 方法（%v）", name, method.Type)
		}
	}
}

// TestResaleReturnCascadeOnPurchaseAndUserDelete 验证采购单或归属用户被删除时退货记录级联清理，
// 避免留下指向已消失采购单的对账事实。
func TestResaleReturnCascadeOnPurchaseAndUserDelete(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是退货记录归属用户。
	userID := seedResaleUser(t, s, "return-cascade")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// returnID、returnErr 保存退货记录主键与写入失败原因。
	returnID, returnErr := s.ResaleReturns.Create(ctx, sampleResaleReturn(userID, purchaseID, 0, "buy_refund", 1700000100))
	if returnErr != nil {
		t.Fatalf("写入退货记录: %v", returnErr)
	}

	// deleteErr 保存直接删除采购单行以触发外键级联的错误。
	if _, deleteErr := s.DB.ExecContext(ctx, `DELETE FROM resale_purchases WHERE id=?`, purchaseID); deleteErr != nil {
		t.Fatalf("删除采购单: %v", deleteErr)
	}
	// purchaseCascadeCount、purchaseCascadeErr 保存删除采购单后的残留行数与查询错误。
	var purchaseCascadeCount int
	// purchaseCascadeErr 保存残留计数的查询错误。
	purchaseCascadeErr := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_returns WHERE id=?`, returnID).Scan(&purchaseCascadeCount)
	if purchaseCascadeErr != nil || purchaseCascadeCount != 0 {
		t.Fatalf("删除采购单后退货记录应级联清理: count=%d err=%v", purchaseCascadeCount, purchaseCascadeErr)
	}

	// secondUserID 是级联验证的第二位归属用户。
	secondUserID := seedResaleUser(t, s, "return-cascade-user")
	// secondPurchaseID、secondPurchaseErr 保存第二位用户采购单的主键与写入失败原因。
	secondPurchaseID, secondPurchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(secondUserID))
	if secondPurchaseErr != nil {
		t.Fatalf("写入第二位用户采购单: %v", secondPurchaseErr)
	}
	// secondReturnID、secondReturnErr 保存第二位用户退货记录的主键与写入失败原因。
	secondReturnID, secondReturnErr := s.ResaleReturns.Create(ctx, sampleResaleReturn(secondUserID, secondPurchaseID, 0, "buy_refund", 1700000200))
	if secondReturnErr != nil {
		t.Fatalf("写入第二位用户退货记录: %v", secondReturnErr)
	}
	// userDeleteErr 保存删除归属用户以触发外键级联的错误。
	if _, userDeleteErr := s.DB.ExecContext(ctx, `DELETE FROM users WHERE id=?`, secondUserID); userDeleteErr != nil {
		t.Fatalf("删除归属用户: %v", userDeleteErr)
	}
	// userCascadeCount、userCascadeErr 保存删除用户后的残留行数与查询错误。
	var userCascadeCount int
	// userCascadeErr 保存残留计数的查询错误。
	userCascadeErr := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_returns WHERE id=?`, secondReturnID).Scan(&userCascadeCount)
	if userCascadeErr != nil || userCascadeCount != 0 {
		t.Fatalf("删除归属用户后退货记录应级联清理: count=%d err=%v", userCascadeCount, userCascadeErr)
	}
}

// TestResaleReturnScanErrorIsNotSwallowed 验证退货记录列类型异常时列表读取必须向上报错，
// 不能把扫描失败当成「没有退货」返回空列表（那会让毛利核算静默少算损失）。
// 本测试只在 SQLite 临时库上注入：列按整数亲和声明但仍会保留无法转换的文本值。
func TestResaleReturnScanErrorIsNotSwallowed(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是退货记录归属用户。
	userID := seedResaleUser(t, s, "return-scan")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// insertErr 保存直接写入异常金额列的数据库错误。
	if _, insertErr := s.DB.ExecContext(ctx,
		`INSERT INTO resale_returns (user_id, purchase_id, sale_id, kind, responsibility, refund_cents,
		 actual_loss_cents, note, occurred_at_unix, created_at_unix) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		userID, purchaseID, 0, "sell_return", "seller", "not-a-number", 0, "金额列类型异常", 1700000100, 1700000101); insertErr != nil {
		t.Fatalf("写入异常金额列: %v", insertErr)
	}

	// list、listErr 保存按采购单读取的结果与失败原因；扫描失败必须报错而不是返回空列表。
	list, listErr := s.ResaleReturns.ListByPurchase(ctx, userID, purchaseID)
	if listErr == nil || list != nil {
		t.Fatalf("金额列类型异常时按采购单读取必须报错: list=%+v err=%v", list, listErr)
	}
	// byUser、byUserErr 保存按用户读取的结果与失败原因；同样必须报错。
	byUser, byUserErr := s.ResaleReturns.ListByUser(ctx, userID)
	if byUserErr == nil || byUser != nil {
		t.Fatalf("金额列类型异常时按用户读取必须报错: list=%+v err=%v", byUser, byUserErr)
	}
}

// TestResaleReturnMissingTableSurfacesErrors 验证退货表不可用时全部读写方法都返回真实错误：
// 单条读取不得伪装成 ErrNotFound，写入不得返回 0 主键却报成功。
func TestResaleReturnMissingTableSurfacesErrors(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是退货记录归属用户。
	userID := seedResaleUser(t, s, "return-missing-table")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// dropErr 保存删除退货表以注入故障的数据库错误。
	if _, dropErr := s.DB.ExecContext(ctx, `DROP TABLE resale_returns`); dropErr != nil {
		t.Fatalf("注入故障失败: %v", dropErr)
	}

	// byPurchase、byPurchaseErr 保存按采购单读取的结果与失败原因。
	byPurchase, byPurchaseErr := s.ResaleReturns.ListByPurchase(ctx, userID, purchaseID)
	if byPurchaseErr == nil || byPurchase != nil {
		t.Fatalf("退货表缺失时按采购单读取必须报错: list=%+v err=%v", byPurchase, byPurchaseErr)
	}
	// byUser、byUserErr 保存按用户读取的结果与失败原因。
	byUser, byUserErr := s.ResaleReturns.ListByUser(ctx, userID)
	if byUserErr == nil || byUser != nil {
		t.Fatalf("退货表缺失时按用户读取必须报错: list=%+v err=%v", byUser, byUserErr)
	}
	// got、getErr 保存单条读取的结果与失败原因；表缺失是真实故障，不能伪装成 ErrNotFound。
	got, getErr := s.ResaleReturns.Get(ctx, userID, 1)
	if getErr == nil || errors.Is(getErr, ErrNotFound) || got != nil {
		t.Fatalf("退货表缺失时单条读取必须返回真实错误: got=%+v err=%v", got, getErr)
	}
	// id、createErr 保存写入的主键与失败原因；失败时不得返回 0 主键却报成功。
	id, createErr := s.ResaleReturns.Create(ctx, sampleResaleReturn(userID, purchaseID, 0, "buy_refund", 1700000100))
	if createErr == nil || id != 0 {
		t.Fatalf("退货表缺失时写入必须报错且不返回主键: id=%d err=%v", id, createErr)
	}
}
