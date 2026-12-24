package db

import (
	"context"
	"errors"
	"testing"
)

// TestMultiDB_ResaleLedger 在 SQLite、MySQL、PostgreSQL 上验证转卖台账的 CRUD、状态过滤排序、
// 上架商品反查底价、成本参数 UPSERT 覆盖与外键级联，覆盖三种方言的自增主键与 UPSERT 语法差异。
func TestMultiDB_ResaleLedger(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// ownerID、otherID 是两条互不相干的归属用户。
			ownerID, otherID := seedTargetUser(t, target.store, "resale-owner"), seedTargetUser(t, target.store, "resale-other")

			// first 是最早买入的待验货记录。
			first := sampleResalePurchase(ownerID)
			first.Title, first.Status, first.BoughtAtUnix, first.ListedItemID = "最早", "pending_inspect", 100, "item-1"
			// second 是买入时间相同的另一条已上架记录。
			second := sampleResalePurchase(ownerID)
			second.Title, second.Status, second.BoughtAtUnix, second.ListedItemID = "同时间", "listed", 200, "item-1"
			// third 是最晚买入的已上架记录。
			third := sampleResalePurchase(ownerID)
			third.Title, third.Status, third.BoughtAtUnix, third.ListedItemID = "最晚", "listed", 300, "item-2"
			// ids 按写入顺序保存三条记录的主键。
			ids := make([]int64, 0, 3)
			// row 是当前遍历的待写入记录。
			for _, row := range []ResalePurchase{first, second, third} {
				// id、err 保存写入结果与失败原因。
				id, err := target.store.ResalePurchases.Create(ctx, row)
				if err != nil || id == 0 {
					t.Fatalf("Create %s: id=%d err=%v", row.Title, id, err)
				}
				ids = append(ids, id)
			}
			if ids[0] == ids[1] || ids[1] == ids[2] {
				t.Fatalf("自增主键必须互不相同: %v", ids)
			}

			// got、getErr 保存读回的第一条记录与失败原因。
			got, getErr := target.store.ResalePurchases.Get(ctx, ownerID, ids[0])
			if getErr != nil {
				t.Fatalf("Get: %v", getErr)
			}
			// want 是写入前的原始值，补上主键后用于逐字段核对。
			want := first
			want.ID = ids[0]
			if *got != want {
				t.Fatalf("读回值与写入值不一致:\n got=%+v\nwant=%+v", *got, want)
			}

			// all、allErr 保存不过滤的列表与失败原因。
			all, allErr := target.store.ResalePurchases.List(ctx, ownerID, "")
			if allErr != nil || len(all) != 3 || all[0].Title != "最晚" || all[1].Title != "同时间" || all[2].Title != "最早" {
				t.Fatalf("列表排序异常: %+v err=%v", all, allErr)
			}
			// listed、listedErr 保存已上架过滤结果与失败原因。
			listed, listedErr := target.store.ResalePurchases.List(ctx, ownerID, "listed")
			if listedErr != nil || len(listed) != 2 || listed[0].Title != "最晚" {
				t.Fatalf("状态过滤异常: %+v err=%v", listed, listedErr)
			}
			// other、otherErr 保存另一用户的列表与失败原因。
			if other, otherErr := target.store.ResalePurchases.List(ctx, otherID, ""); otherErr != nil || len(other) != 0 {
				t.Fatalf("另一用户列表应为空: %+v err=%v", other, otherErr)
			}

			// floorCents、floorErr 保存按上架商品反查的底价与失败原因；item-1 有两条记录，取最新一条。
			floorCents, floorErr := target.store.ResalePurchases.FloorByListedItem(ctx, "acc1", "item-1")
			if floorErr != nil || floorCents != first.FloorPriceCents {
				t.Fatalf("底价反查异常: floor=%d err=%v", floorCents, floorErr)
			}
			// missing、missingErr 保存未命中结果与失败原因。
			if _, missingErr := target.store.ResalePurchases.FloorByListedItem(ctx, "acc1", "item-absent"); !errors.Is(missingErr, ErrNotFound) {
				t.Fatalf("未命中应返回 ErrNotFound，got err=%v", missingErr)
			}

			// update 把第一条记录改为已售出并抬高底价。
			update := want
			update.Status = "sold"
			update.FloorPriceCents = 16631
			update.UpdatedAtUnix = 1700000900
			// updateErr 保存覆盖写入的失败原因。
			if updateErr := target.store.ResalePurchases.Update(ctx, update); updateErr != nil {
				t.Fatalf("Update: %v", updateErr)
			}
			// updated、updatedErr 保存更新后读回结果与失败原因。
			updated, updatedErr := target.store.ResalePurchases.Get(ctx, ownerID, ids[0])
			if updatedErr != nil || *updated != update {
				t.Fatalf("更新后读回值不一致:\n got=%+v\nwant=%+v err=%v", updated, update, updatedErr)
			}
			// foreign 是把归属换成另一用户的更新内容。
			foreign := update
			foreign.UserID = otherID
			// foreignErr 保存跨用户更新的失败原因。
			if foreignErr := target.store.ResalePurchases.Update(ctx, foreign); !errors.Is(foreignErr, ErrNotFound) {
				t.Fatalf("跨用户更新应返回 ErrNotFound，got err=%v", foreignErr)
			}

			// settings 是首次写入的成本参数。
			settings := ResaleCostSettings{
				UserID: ownerID, PlatformFeeBps: 500, ReturnLossBps: 300,
				DefaultSellShippingCents: 800, DefaultTargetProfitCents: 2000, UpdatedAtUnix: 1700000000,
			}
			// upsertErr 保存首次写入成本参数的失败原因。
			if upsertErr := target.store.ResaleCosts.Upsert(ctx, settings); upsertErr != nil {
				t.Fatalf("首次 Upsert: %v", upsertErr)
			}
			// costGot、costErr 保存读回结果与失败原因。
			costGot, costErr := target.store.ResaleCosts.Get(ctx, ownerID)
			if costErr != nil || *costGot != settings {
				t.Fatalf("成本参数读回不符:\n got=%+v\nwant=%+v err=%v", costGot, settings, costErr)
			}
			// overridden 是覆盖写入的新参数。
			overridden := ResaleCostSettings{UserID: ownerID, PlatformFeeBps: 600, UpdatedAtUnix: 1700000900}
			// upsertErr 保存覆盖写入成本参数的失败原因。
			if upsertErr := target.store.ResaleCosts.Upsert(ctx, overridden); upsertErr != nil {
				t.Fatalf("覆盖 Upsert: %v", upsertErr)
			}
			// costAfter、costAfterErr 保存覆盖后读回结果与失败原因。
			costAfter, costAfterErr := target.store.ResaleCosts.Get(ctx, ownerID)
			if costAfterErr != nil || *costAfter != overridden {
				t.Fatalf("覆盖后成本参数读回不符:\n got=%+v\nwant=%+v err=%v", costAfter, overridden, costAfterErr)
			}
			// rowCount、countErr 保存该用户的参数行数，覆盖写入不得产生重复行。
			var rowCount int
			// countErr 保存行数查询错误。
			if countErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_cost_settings WHERE user_id=?`, ownerID).Scan(&rowCount); countErr != nil {
				t.Fatalf("统计参数行数: %v", countErr)
			}
			if rowCount != 1 {
				t.Fatalf("覆盖写入后应只有一行，got %d", rowCount)
			}
			// otherCost、otherCostErr 保存另一用户的读取结果与失败原因。
			if _, otherCostErr := target.store.ResaleCosts.Get(ctx, otherID); !errors.Is(otherCostErr, ErrNotFound) {
				t.Fatalf("另一用户应未设置参数，got err=%v", otherCostErr)
			}

			// deleteErr 保存删除采购单的失败原因。
			if deleteErr := target.store.ResalePurchases.Delete(ctx, ownerID, ids[2]); deleteErr != nil {
				t.Fatalf("Delete: %v", deleteErr)
			}
			// deleted、deletedErr 保存删除后的读取结果与失败原因。
			if _, deletedErr := target.store.ResalePurchases.Get(ctx, ownerID, ids[2]); !errors.Is(deletedErr, ErrNotFound) {
				t.Fatalf("删除后应返回 ErrNotFound，got err=%v", deletedErr)
			}
			// crossDeleteErr 保存跨用户删除的失败原因。
			if crossDeleteErr := target.store.ResalePurchases.Delete(ctx, otherID, ids[0]); !errors.Is(crossDeleteErr, ErrNotFound) {
				t.Fatalf("跨用户删除应返回 ErrNotFound，got err=%v", crossDeleteErr)
			}

			// cascadeErr 保存删除归属用户以触发外键级联的错误。
			if _, cascadeErr := target.store.DB.ExecContext(ctx, `DELETE FROM users WHERE id=?`, ownerID); cascadeErr != nil {
				t.Fatalf("删除用户: %v", cascadeErr)
			}
			// purchaseCount、costCount 保存级联后的残留行数。
			var purchaseCount, costCount int
			// purchaseErr 保存采购单残留计数的查询错误。
			purchaseErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_purchases WHERE user_id=?`, ownerID).Scan(&purchaseCount)
			// costCountErr 保存成本参数残留计数的查询错误。
			costCountErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_cost_settings WHERE user_id=?`, ownerID).Scan(&costCount)
			// 级联清理必须两个表都生效，任一计数查询失败都直接终止。
			if purchaseErr != nil || costCountErr != nil {
				t.Fatalf("统计残留行数失败: purchaseErr=%v costErr=%v", purchaseErr, costCountErr)
			}
			if purchaseCount != 0 || costCount != 0 {
				t.Fatalf("删除用户后应级联清理: purchases=%d costs=%d", purchaseCount, costCount)
			}
		})
	}
}

// seedTargetUser 在指定方言的测试库里创建用户并返回主键。
func seedTargetUser(t *testing.T, s *Store, username string) int64 {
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

// TestMultiDB_ResaleSaleLedger 在可用方言上验证销售单的自增主键、逐字段往返、列表排序、
// 跨用户读取隔离，以及同一订单重复登记被唯一索引拦截。
// MySQL/PostgreSQL 目标由环境变量提供；未提供时只跑 SQLite，不能据此宣称外部方言实测通过。
func TestMultiDB_ResaleSaleLedger(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// ownerID、otherID 是两条互不相干的归属用户。
			ownerID, otherID := seedTargetUser(t, target.store, "sale-owner"), seedTargetUser(t, target.store, "sale-other")
			// purchaseID、purchaseErr 保存归属用户采购单的主键与写入失败原因。
			purchaseID, purchaseErr := target.store.ResalePurchases.Create(ctx, sampleResalePurchase(ownerID))
			if purchaseErr != nil || purchaseID <= 0 {
				t.Fatalf("写入采购单: id=%d err=%v", purchaseID, purchaseErr)
			}
			// otherPurchaseID、otherPurchaseErr 保存另一用户采购单的主键与写入失败原因；用于跨用户重复登记。
			otherPurchaseID, otherPurchaseErr := target.store.ResalePurchases.Create(ctx, sampleResalePurchase(otherID))
			if otherPurchaseErr != nil || otherPurchaseID <= 0 {
				t.Fatalf("写入另一用户采购单: id=%d err=%v", otherPurchaseID, otherPurchaseErr)
			}

			// oldest 是成交时间最早的一条销售单。
			oldest := sampleResaleSale(ownerID, purchaseID, "multidb-sale-oldest", 1700000100)
			// sameSecondFirst 是与下一条同秒成交但先写入的销售单；金额与数量刻意换成另一组值。
			sameSecondFirst := sampleResaleSale(ownerID, purchaseID, "multidb-sale-same-1", 1700000200)
			sameSecondFirst.AmountCents, sameSecondFirst.Quantity = 99000, "2"
			// sameSecondSecond 是后写入的同秒销售单；退货标记用于验证布尔列三方言读写一致。
			sameSecondSecond := sampleResaleSale(ownerID, purchaseID, "multidb-sale-same-2", 1700000200)
			sameSecondSecond.Returned = true
			// records 按写入顺序保存待写入的三条销售单。
			records := []ResaleSale{oldest, sameSecondFirst, sameSecondSecond}
			// ids 按写入顺序保存各销售单主键。
			ids := make([]int64, 0, len(records))
			// record 是当前待写入的销售单。
			for _, record := range records {
				// id、createErr 保存当前销售单主键与写入失败原因。
				id, createErr := target.store.ResaleSales.Create(ctx, record)
				if createErr != nil || id <= 0 {
					t.Fatalf("写入销售单 %s: id=%d err=%v", record.OrderID, id, createErr)
				}
				ids = append(ids, id)
			}
			if ids[0] >= ids[1] || ids[1] >= ids[2] {
				t.Fatalf("自增主键必须随写入顺序递增: %v", ids)
			}

			// index、record 是当前按写入顺序核对的下标与原始值。
			for index, record := range records {
				// want 是补上主键后的写入值，用于逐字段核对读回结果。
				want := record
				want.ID = ids[index]
				// got、getErr 保存按主键读回的销售单与失败原因。
				got, getErr := target.store.ResaleSales.Get(ctx, ownerID, ids[index])
				if getErr != nil || *got != want {
					t.Fatalf("按主键读回销售单 %s 不符:\n got=%+v\nwant=%+v err=%v", record.OrderID, got, want, getErr)
				}
				// byOrder、byOrderErr 保存按订单标识读回的销售单与失败原因。
				byOrder, byOrderErr := target.store.ResaleSales.GetByOrderID(ctx, ownerID, record.OrderID)
				if byOrderErr != nil || *byOrder != want {
					t.Fatalf("按订单标识读回销售单 %s 不符: got=%+v want=%+v err=%v", record.OrderID, byOrder, want, byOrderErr)
				}
			}

			// list、listErr 保存归属用户名下的全部销售单与失败原因。
			list, listErr := target.store.ResaleSales.List(ctx, ownerID)
			if listErr != nil || len(list) != 3 {
				t.Fatalf("归属用户名下应有三条销售单: %+v err=%v", list, listErr)
			}
			if list[0].ID != ids[2] || list[1].ID != ids[1] || list[2].ID != ids[0] {
				t.Fatalf("列表必须按成交时间倒序、同秒主键倒序: %+v", list)
			}
			// byPurchase、byPurchaseErr 保存按采购单过滤的销售单与失败原因。
			byPurchase, byPurchaseErr := target.store.ResaleSales.ListByPurchase(ctx, ownerID, purchaseID)
			if byPurchaseErr != nil || len(byPurchase) != 3 || byPurchase[0].ID != ids[2] {
				t.Fatalf("按采购单读取次序异常: %+v err=%v", byPurchase, byPurchaseErr)
			}

			// foreign、foreignErr 保存跨用户按主键读取的结果与失败原因；不得泄漏成交金额。
			foreign, foreignErr := target.store.ResaleSales.Get(ctx, otherID, ids[0])
			if !errors.Is(foreignErr, ErrNotFound) || foreign != nil {
				t.Fatalf("跨用户按主键读取必须返回 ErrNotFound: got=%+v err=%v", foreign, foreignErr)
			}
			// foreignByOrder、foreignByOrderErr 保存跨用户按订单标识读取的结果与失败原因。
			foreignByOrder, foreignByOrderErr := target.store.ResaleSales.GetByOrderID(ctx, otherID, "multidb-sale-oldest")
			if !errors.Is(foreignByOrderErr, ErrNotFound) || foreignByOrder != nil {
				t.Fatalf("跨用户按订单标识读取必须返回 ErrNotFound: got=%+v err=%v", foreignByOrder, foreignByOrderErr)
			}

			// duplicate、duplicateErr 保存同用户重复登记同一订单的主键与失败原因。
			duplicate, duplicateErr := target.store.ResaleSales.Create(ctx, sampleResaleSale(ownerID, purchaseID, "multidb-sale-oldest", 1700000900))
			if !errors.Is(duplicateErr, ErrAlreadyExists) || duplicate != 0 {
				t.Fatalf("同用户重复登记同一订单必须返回 ErrAlreadyExists: id=%d err=%v", duplicate, duplicateErr)
			}
			// crossDuplicate、crossDuplicateErr 保存跨用户重复登记同一订单的主键与失败原因；唯一索引全局生效。
			crossDuplicate, crossDuplicateErr := target.store.ResaleSales.Create(ctx, sampleResaleSale(otherID, otherPurchaseID, "multidb-sale-oldest", 1700000900))
			if !errors.Is(crossDuplicateErr, ErrAlreadyExists) || crossDuplicate != 0 {
				t.Fatalf("跨用户重复登记同一订单必须返回 ErrAlreadyExists: id=%d err=%v", crossDuplicate, crossDuplicateErr)
			}
			// afterDuplicate、afterDuplicateErr 保存重复登记被拒后的列表与失败原因；不得多出半条记录。
			afterDuplicate, afterDuplicateErr := target.store.ResaleSales.List(ctx, ownerID)
			if afterDuplicateErr != nil || len(afterDuplicate) != 3 {
				t.Fatalf("重复登记被拒后不得留下记录: %+v err=%v", afterDuplicate, afterDuplicateErr)
			}
		})
	}
}

// TestMultiDB_ResaleReturnLedger 在可用方言上验证退货对账的自增主键、金额原样往返、
// 按发生时间倒序的稳定次序、跨用户读取隔离，以及买入退款（sale_id=0）必须能落库。
// MySQL/PostgreSQL 目标由环境变量提供；未提供时只跑 SQLite，不能据此宣称外部方言实测通过。
func TestMultiDB_ResaleReturnLedger(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// ownerID、otherID 是两条互不相干的归属用户。
			ownerID, otherID := seedTargetUser(t, target.store, "return-owner"), seedTargetUser(t, target.store, "return-other")
			// purchaseID、purchaseErr 保存归属用户采购单的主键与写入失败原因。
			purchaseID, purchaseErr := target.store.ResalePurchases.Create(ctx, sampleResalePurchase(ownerID))
			if purchaseErr != nil || purchaseID <= 0 {
				t.Fatalf("写入采购单: id=%d err=%v", purchaseID, purchaseErr)
			}

			// buyRefund 是买入退款：没有销售单可指，sale_id 为 0 且必须能落库（该列刻意不加外键）。
			buyRefund := sampleResaleReturn(ownerID, purchaseID, 0, "buy_refund", 1700000100)
			buyRefund.RefundCents, buyRefund.ActualLossCents = 0, 0
			// sameSecondFirst 是与下一条同秒发生但先写入的卖出退货。
			sameSecondFirst := sampleResaleReturn(ownerID, purchaseID, 11, "sell_return", 1700000200)
			// sameSecondSecond 是后写入的同秒卖出退货；金额与说明刻意换成另一组值，验证同秒次序不靠内容区分。
			sameSecondSecond := sampleResaleReturn(ownerID, purchaseID, 12, "sell_return", 1700000200)
			sameSecondSecond.RefundCents, sameSecondSecond.ActualLossCents = 99000, 4321
			sameSecondSecond.Note = ""
			// records 按写入顺序保存待写入的三条退货记录。
			records := []ResaleReturn{buyRefund, sameSecondFirst, sameSecondSecond}
			// ids 按写入顺序保存各记录主键。
			ids := make([]int64, 0, len(records))
			// record 是当前待写入的退货记录。
			for _, record := range records {
				// id、createErr 保存当前记录主键与写入失败原因。
				id, createErr := target.store.ResaleReturns.Create(ctx, record)
				if createErr != nil || id <= 0 {
					t.Fatalf("写入退货记录 %s: id=%d err=%v", record.Kind, id, createErr)
				}
				ids = append(ids, id)
			}
			if ids[0] >= ids[1] || ids[1] >= ids[2] {
				t.Fatalf("自增主键必须随写入顺序递增: %v", ids)
			}

			// index、record 是当前按写入顺序核对的下标与原始值。
			for index, record := range records {
				// want 是补上主键后的写入值，用于逐字段核对读回结果。
				want := record
				want.ID = ids[index]
				// got、getErr 保存按主键读回的退货记录与失败原因；金额必须原样往返不重算。
				got, getErr := target.store.ResaleReturns.Get(ctx, ownerID, ids[index])
				if getErr != nil || *got != want {
					t.Fatalf("读回退货记录 %s 不符:\n got=%+v\nwant=%+v err=%v", record.Kind, got, want, getErr)
				}
			}

			// byPurchase、byPurchaseErr 保存按采购单读取的退货记录与失败原因。
			byPurchase, byPurchaseErr := target.store.ResaleReturns.ListByPurchase(ctx, ownerID, purchaseID)
			if byPurchaseErr != nil || len(byPurchase) != 3 {
				t.Fatalf("按采购单读取应返回三条: %+v err=%v", byPurchase, byPurchaseErr)
			}
			if byPurchase[0].ID != ids[2] || byPurchase[1].ID != ids[1] || byPurchase[2].ID != ids[0] {
				t.Fatalf("退货列表必须按发生时间倒序、同秒主键倒序: %+v", byPurchase)
			}
			if byPurchase[2].SaleID != 0 || byPurchase[2].Kind != "buy_refund" {
				t.Fatalf("买入退款的 sale_id 必须原样保持 0: %+v", byPurchase[2])
			}
			// byUser、byUserErr 保存按用户读取的退货记录与失败原因。
			byUser, byUserErr := target.store.ResaleReturns.ListByUser(ctx, ownerID)
			if byUserErr != nil || len(byUser) != 3 || byUser[0].ID != ids[2] {
				t.Fatalf("按用户读取次序异常: %+v err=%v", byUser, byUserErr)
			}
			// foreign、foreignErr 保存跨用户按主键读取的结果与失败原因。
			foreign, foreignErr := target.store.ResaleReturns.Get(ctx, otherID, ids[0])
			if !errors.Is(foreignErr, ErrNotFound) || foreign != nil {
				t.Fatalf("跨用户读取退货记录必须返回 ErrNotFound: got=%+v err=%v", foreign, foreignErr)
			}
			// foreignList、foreignListErr 保存另一用户名下的退货记录与失败原因。
			foreignList, foreignListErr := target.store.ResaleReturns.ListByUser(ctx, otherID)
			if foreignListErr != nil || len(foreignList) != 0 {
				t.Fatalf("另一用户名下必须没有退货记录: %+v err=%v", foreignList, foreignListErr)
			}
		})
	}
}

// TestMultiDB_ResaleWriteUnitOfWorkAtomicity 在可用方言上验证转卖写入事务的原子性：
// 工作函数成功时三件事一起提交，工作函数返回错误时销售单、退货记录与采购单状态全部回滚。
// MySQL/PostgreSQL 目标由环境变量提供；未提供时只跑 SQLite，不能据此宣称外部方言实测通过。
func TestMultiDB_ResaleWriteUnitOfWorkAtomicity(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// userID 是本次事务的归属用户。
			userID := seedTargetUser(t, target.store, "uow-owner")
			// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
			purchaseID, purchaseErr := target.store.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
			if purchaseErr != nil || purchaseID <= 0 {
				t.Fatalf("写入采购单: id=%d err=%v", purchaseID, purchaseErr)
			}
			// saleID、returnID 保存提交事务内拿到的主键，供提交后核对。
			var saleID, returnID int64
			// commitErr 保存成功事务的返回值。
			commitErr := target.store.ResaleWrites.WithTransaction(ctx, func(transaction *ResaleWriteTransaction) error {
				// createdSaleID、createErr 保存事务内销售单主键与写入失败原因。
				createdSaleID, createErr := transaction.CreateSale(ctx, sampleResaleSale(userID, purchaseID, "multidb-uow-commit", 1700000100))
				if createErr != nil {
					return createErr
				}
				// record 是指向事务内销售单的卖出退货记录。
				record := sampleResaleReturn(userID, purchaseID, createdSaleID, "sell_return", 1700000200)
				// createdReturnID、returnErr 保存事务内退货记录主键与写入失败原因。
				createdReturnID, returnErr := transaction.CreateReturn(ctx, record)
				if returnErr != nil {
					return returnErr
				}
				// markErr 保存事务内标记销售单已退货的失败原因。
				if markErr := transaction.MarkSaleReturned(ctx, userID, purchaseID, createdSaleID, 1700000300); markErr != nil {
					return markErr
				}
				// statusErr 保存事务内改采购单状态的失败原因。
				if statusErr := transaction.UpdatePurchaseStatus(ctx, userID, purchaseID, "sold", 1700000300); statusErr != nil {
					return statusErr
				}
				saleID, returnID = createdSaleID, createdReturnID
				return nil
			})
			if commitErr != nil {
				t.Fatalf("提交事务: %v", commitErr)
			}
			// committedSale、committedSaleErr 保存提交后的销售单读回结果与失败原因。
			committedSale, committedSaleErr := target.store.ResaleSales.Get(ctx, userID, saleID)
			if committedSaleErr != nil || !committedSale.Returned || committedSale.UpdatedAtUnix != 1700000300 {
				t.Fatalf("提交后销售单必须带退货标记: got=%+v err=%v", committedSale, committedSaleErr)
			}
			// committedReturn、committedReturnErr 保存提交后的退货记录读回结果与失败原因。
			committedReturn, committedReturnErr := target.store.ResaleReturns.Get(ctx, userID, returnID)
			if committedReturnErr != nil || committedReturn.SaleID != saleID {
				t.Fatalf("提交后退货记录必须指向事务内销售单: got=%+v err=%v", committedReturn, committedReturnErr)
			}
			// committedPurchase、committedPurchaseErr 保存提交后的采购单读回结果与失败原因。
			committedPurchase, committedPurchaseErr := target.store.ResalePurchases.Get(ctx, userID, purchaseID)
			if committedPurchaseErr != nil || committedPurchase.Status != "sold" || committedPurchase.UpdatedAtUnix != 1700000300 {
				t.Fatalf("提交后采购单状态必须落地: got=%+v err=%v", committedPurchase, committedPurchaseErr)
			}

			// rollbackErr 是工作函数最后返回的错误，用于强制整段事务回滚。
			rollbackErr := errors.New("模拟业务校验失败")
			// txErr 保存回滚事务的返回值；工作函数错误必须原样传回。
			txErr := target.store.ResaleWrites.WithTransaction(ctx, func(transaction *ResaleWriteTransaction) error {
				// _, createErr 保存事务内写入销售单的失败原因。
				if _, createErr := transaction.CreateSale(ctx, sampleResaleSale(userID, purchaseID, "multidb-uow-rolled", 1700000400)); createErr != nil {
					return createErr
				}
				// _, returnErr 保存事务内写入退货记录的失败原因。
				if _, returnErr := transaction.CreateReturn(ctx, sampleResaleReturn(userID, purchaseID, 0, "buy_refund", 1700000500)); returnErr != nil {
					return returnErr
				}
				// statusErr 保存事务内改采购单状态的失败原因。
				if statusErr := transaction.UpdatePurchaseStatus(ctx, userID, purchaseID, "returned", 1700000600); statusErr != nil {
					return statusErr
				}
				return rollbackErr
			})
			if !errors.Is(txErr, rollbackErr) {
				t.Fatalf("工作函数错误必须原样返回: %v", txErr)
			}
			// sales、salesErr 保存回滚后的销售单列表与失败原因；只应剩提交过的那一条。
			sales, salesErr := target.store.ResaleSales.List(ctx, userID)
			if salesErr != nil || len(sales) != 1 || sales[0].ID != saleID {
				t.Fatalf("回滚后不得留下事务内销售单: %+v err=%v", sales, salesErr)
			}
			// returns、returnsErr 保存回滚后的退货记录列表与失败原因；只应剩提交过的那一条。
			returns, returnsErr := target.store.ResaleReturns.ListByUser(ctx, userID)
			if returnsErr != nil || len(returns) != 1 || returns[0].ID != returnID {
				t.Fatalf("回滚后不得留下事务内退货记录: %+v err=%v", returns, returnsErr)
			}
			// purchase、purchaseErr 保存回滚后的采购单读回结果与失败原因；状态必须保持提交时的值。
			purchase, purchaseErr := target.store.ResalePurchases.Get(ctx, userID, purchaseID)
			if purchaseErr != nil || purchase.Status != "sold" || purchase.UpdatedAtUnix != 1700000300 {
				t.Fatalf("回滚不得改写采购单状态: got=%+v err=%v", purchase, purchaseErr)
			}
		})
	}
}

// TestMultiDB_ResaleSaleLiquiditySeconds 在可用方言上验证流动性明细只纳入已上架且未退货的成交，
// 成交早于上架时秒差归零，且返回的是秒差本身而不做秒到天的除法。
// MySQL/PostgreSQL 目标由环境变量提供；未提供时只跑 SQLite，不能据此宣称外部方言实测通过。
func TestMultiDB_ResaleSaleLiquiditySeconds(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// userID 是成交归属用户。
			userID := seedTargetUser(t, target.store, "liquidity-owner")
			// listedAtUnix 是已上架采购单共用的上架时间（Unix 秒），非 0 才会被纳入流动性统计。
			const listedAtUnix = int64(1700000000)
			// createPurchase 写入一张指定上架时间的采购单并返回主键。
			createPurchase := func(listedAt int64) int64 {
				// purchase 是本次写入的采购单；上架时间由调用方指定。
				purchase := sampleResalePurchase(userID)
				purchase.ListedAtUnix = listedAt
				// id、err 保存采购单主键与写入失败原因。
				id, err := target.store.ResalePurchases.Create(ctx, purchase)
				if err != nil || id <= 0 {
					t.Fatalf("写入采购单: id=%d err=%v", id, err)
				}
				return id
			}
			// normalPurchaseID 是正常成交的采购单主键；成交时间比上架晚 90000 秒。
			normalPurchaseID := createPurchase(listedAtUnix)
			// earlyPurchaseID 是成交早于上架的采购单主键；秒差必须被 SQL 的 ELSE 分支归零。
			earlyPurchaseID := createPurchase(listedAtUnix)
			// returnedPurchaseID 是已发生卖出退货的采购单主键；退货成交不代表正常周转。
			returnedPurchaseID := createPurchase(listedAtUnix)
			// unlistedPurchaseID 是上架时间为 0 的历史采购单主键；上架时间缺失的行不得纳入。
			unlistedPurchaseID := createPurchase(0)

			// normalSale 是成交时间比上架晚 90000 秒的销售单。
			normalSale := sampleResaleSale(userID, normalPurchaseID, "multidb-liq-normal", listedAtUnix+90000)
			// earlySale 是成交时间早于上架的销售单。
			earlySale := sampleResaleSale(userID, earlyPurchaseID, "multidb-liq-early", listedAtUnix-1000)
			// returnedSale 是已标记退货的销售单；不得纳入流动性明细。
			returnedSale := sampleResaleSale(userID, returnedPurchaseID, "multidb-liq-returned", listedAtUnix+50000)
			returnedSale.Returned = true
			// unlistedSale 是挂在未上架采购单名下的销售单；不得纳入流动性明细。
			unlistedSale := sampleResaleSale(userID, unlistedPurchaseID, "multidb-liq-unlisted", listedAtUnix+60000)
			// records 按写入顺序保存待写入的四条销售单。
			records := []ResaleSale{normalSale, earlySale, returnedSale, unlistedSale}
			// record 是当前待写入的销售单。
			for _, record := range records {
				// _, createErr 保存当前销售单的写入失败原因。
				if _, createErr := target.store.ResaleSales.Create(ctx, record); createErr != nil {
					t.Fatalf("写入销售单 %s: %v", record.OrderID, createErr)
				}
			}

			// rows、rowsErr 保存流动性明细与失败原因；明细按成交时间倒序返回。
			rows, rowsErr := target.store.ResaleSales.ListLiquidityElapsedSeconds(ctx, userID)
			if rowsErr != nil || len(rows) != 2 {
				t.Fatalf("流动性明细应恰好两条（退货与未上架被过滤）: %+v err=%v", rows, rowsErr)
			}
			if rows[0].ElapsedSeconds != 90000 {
				t.Fatalf("本层只给秒差不做除法：90000 秒必须原样返回: %+v", rows)
			}
			if rows[1].ElapsedSeconds != 0 {
				t.Fatalf("成交早于上架时秒差必须为 0: %+v", rows[1])
			}
		})
	}
}

// TestMultiDB_ResaleSaleCandidateOwnership 在可用方言上验证候选订单的归属限制写在同一条 SQL 里：
// 跨用户订单与已逻辑删除订单都读不到，已登记订单按 AlreadyRegistered 标记而不是被隐藏。
// MySQL/PostgreSQL 目标由环境变量提供；未提供时只跑 SQLite，不能据此宣称外部方言实测通过。
func TestMultiDB_ResaleSaleCandidateOwnership(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// ownerID、otherID 是两条互不相干的归属用户。
			ownerID, otherID := seedTargetUser(t, target.store, "cand-owner"), seedTargetUser(t, target.store, "cand-other")
			// ownerCookieID、otherCookieID 是两位用户各自的账号标识。
			ownerCookieID, otherCookieID := "multidb-cand-owner-acc", "multidb-cand-other-acc"
			// ownerCookieErr 保存归属用户账号的创建失败原因；账号行只能经 Cookies.CreateOwned 写入。
			ownerCookieErr := target.store.Cookies.CreateOwned(ctx, ownerCookieID, "cv=owner", ownerID)
			// otherCookieErr 保存另一用户账号的创建失败原因。
			otherCookieErr := target.store.Cookies.CreateOwned(ctx, otherCookieID, "cv=other", otherID)
			if ownerCookieErr != nil || otherCookieErr != nil {
				t.Fatalf("创建账号失败: owner=%v other=%v", ownerCookieErr, otherCookieErr)
			}

			// older 是归属用户较早创建的候选订单；newer 是较晚创建的候选订单，用于验证按创建时间倒序。
			seedResaleCandidateOrder(t, target.store, "multidb-cand-older", ownerCookieID, "item-1", "2026-01-01 00:00:00")
			seedResaleCandidateOrder(t, target.store, "multidb-cand-newer", ownerCookieID, "item-1", "2026-01-02 00:00:00")
			// deleted 是稍后被逻辑删除的归属用户订单；它必须从候选里消失。
			seedResaleCandidateOrder(t, target.store, "multidb-cand-deleted", ownerCookieID, "item-1", "2026-01-03 00:00:00")
			// foreign 是另一用户账号下的订单；归属用户不得读到它。
			seedResaleCandidateOrder(t, target.store, "multidb-cand-foreign", otherCookieID, "item-1", "2026-01-04 00:00:00")
			// softDeleted、softDeleteErr 保存逻辑删除订单的结果与失败原因。
			softDeleted, softDeleteErr := target.store.Orders.SoftDelete(ctx, "multidb-cand-deleted")
			if softDeleteErr != nil || !softDeleted {
				t.Fatalf("逻辑删除订单: changed=%v err=%v", softDeleted, softDeleteErr)
			}
			// purchaseID、purchaseErr 保存归属用户采购单的主键与写入失败原因；销售单外键要求采购单先存在。
			purchaseID, purchaseErr := target.store.ResalePurchases.Create(ctx, sampleResalePurchase(ownerID))
			if purchaseErr != nil || purchaseID <= 0 {
				t.Fatalf("写入采购单: id=%d err=%v", purchaseID, purchaseErr)
			}
			// _, registerErr 保存为较晚订单登记销售单的失败原因；登记后候选仍须返回并被标记。
			if _, registerErr := target.store.ResaleSales.Create(ctx, sampleResaleSale(ownerID, purchaseID, "multidb-cand-newer", 1700000100)); registerErr != nil {
				t.Fatalf("登记销售单: %v", registerErr)
			}

			// candidates、candidatesErr 保存归属用户按上架账号与上架商品读到的候选订单与失败原因。
			candidates, candidatesErr := target.store.ResaleSales.ListCandidates(ctx, ownerID, ownerCookieID, "item-1")
			if candidatesErr != nil || len(candidates) != 2 {
				t.Fatalf("候选订单应恰好两条（已登记一条仍须返回）: %+v err=%v", candidates, candidatesErr)
			}
			if candidates[0].OrderID != "multidb-cand-newer" || candidates[1].OrderID != "multidb-cand-older" {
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
			foreignCandidates, foreignCandidatesErr := target.store.ResaleSales.ListCandidates(ctx, otherID, ownerCookieID, "item-1")
			if foreignCandidatesErr != nil || len(foreignCandidates) != 0 {
				t.Fatalf("跨用户候选读取必须为空: %+v err=%v", foreignCandidates, foreignCandidatesErr)
			}
			// own、ownErr 保存归属用户读取自己订单事实的结果与失败原因。
			own, ownErr := target.store.ResaleSales.GetCandidateOrder(ctx, ownerID, "multidb-cand-older")
			if ownErr != nil || own == nil || own.OrderID != "multidb-cand-older" || own.Amount != "180.00" {
				t.Fatalf("归属用户必须能读到自己的订单事实: got=%+v err=%v", own, ownErr)
			}
			// foreignOrder、foreignOrderErr 保存跨用户读取他人订单事实的结果与失败原因。
			foreignOrder, foreignOrderErr := target.store.ResaleSales.GetCandidateOrder(ctx, ownerID, "multidb-cand-foreign")
			if !errors.Is(foreignOrderErr, ErrNotFound) || foreignOrder != nil {
				t.Fatalf("跨用户读取订单事实必须返回 ErrNotFound: got=%+v err=%v", foreignOrder, foreignOrderErr)
			}
			// deletedOrder、deletedOrderErr 保存读取已逻辑删除订单的结果与失败原因。
			deletedOrder, deletedOrderErr := target.store.ResaleSales.GetCandidateOrder(ctx, ownerID, "multidb-cand-deleted")
			if !errors.Is(deletedOrderErr, ErrNotFound) || deletedOrder != nil {
				t.Fatalf("已逻辑删除订单必须返回 ErrNotFound: got=%+v err=%v", deletedOrder, deletedOrderErr)
			}
		})
	}
}
