package db

import (
	"context"
	"errors"
	"strings"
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

// TestMultiDB_ResaleMarketSamples 在可用方言上验证行情样本（迁移 00066）的整批替换、
// 按主键读取、包邮布尔列往返与统计口径。
// 重点验证 PostgreSQL 的 free_shipping 原生 BOOLEAN 列：SQLite 与 MySQL 用整数 0/1，
// 仓储层按 bool 绑定与扫描，只有真机跑过 PostgreSQL 才能确认驱动转换没有分叉。
// MySQL/PostgreSQL 目标由环境变量提供；未提供时只跑 SQLite，不能据此宣称外部方言实测通过。
func TestMultiDB_ResaleMarketSamples(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// ownerID、otherID 是两条互不相干的归属用户。
			ownerID, otherID := seedTargetUser(t, target.store, "market-owner"), seedTargetUser(t, target.store, "market-other")

			// freeShipped 是包邮样本：包邮标记为真、运费为 0。
			freeShipped := sampleResaleMarketSample("显卡", 200, 20000)
			freeShipped.FreeShipping = true
			freeShipped.ShippingCents = 0
			freeShipped.ItemID = "item-free"
			// paid 是运费已知且不包邮的样本。
			paid := sampleResaleMarketSample("显卡", 100, 10000)
			paid.FreeShipping = false
			paid.ShippingCents = 1200
			paid.ItemID = "item-paid"
			// first 是第一次搜索写入的两条样本。
			first := []ResaleMarketSample{paid, freeShipped}
			// writtenFirst、firstErr 保存首次写入返回的新样本主键与失败原因。
			writtenFirst, firstErr := target.store.ResaleMarket.ReplaceKeywordSamples(ctx, ownerID, "显卡", first)
			if firstErr != nil || len(writtenFirst) != 2 {
				t.Fatalf("首次写入: ids=%v err=%v", writtenFirst, firstErr)
			}
			// 主键必须按入参顺序与样本一一对应且互不相同：调用方靠返回顺序把搜索响应里的样本对齐到库内行。
			if writtenFirst[0] <= 0 || writtenFirst[1] <= 0 || writtenFirst[0] == writtenFirst[1] {
				t.Fatalf("自增主键必须返回互不相同的正值: ids=%v", writtenFirst)
			}
			// returnedIDErr 保存按返回主键读取单条样本的错误；三种方言的 RETURNING 与 LastInsertId 都必须给出可用主键。
			if _, returnedIDErr := target.store.ResaleMarket.Get(ctx, ownerID, writtenFirst[0]); returnedIDErr != nil {
				t.Fatalf("按返回主键读取第 1 条: %v", returnedIDErr)
			}

			// listed、listErr 保存按采样时间倒序的样本列表与失败原因。
			listed, listErr := target.store.ResaleMarket.ListByKeyword(ctx, ownerID, "显卡", 0)
			if listErr != nil || len(listed) != 2 || listed[0].ItemID != "item-free" || listed[1].ItemID != "item-paid" {
				t.Fatalf("样本列表次序异常: %+v err=%v", listed, listErr)
			}
			// index、want 是当前按倒序核对的下标与期望样本。
			for index, want := range []ResaleMarketSample{freeShipped, paid} {
				// got、getErr 保存按主键读回的样本与失败原因；主键只能从库里取。
				got, getErr := target.store.ResaleMarket.Get(ctx, ownerID, listed[index].ID)
				if getErr != nil {
					t.Fatalf("Get 第 %d 条: %v", index, getErr)
				}
				// expected 是写入值补上主键与归属后的期望结果。
				expected := want
				expected.ID = listed[index].ID
				expected.UserID = ownerID
				expected.Keyword = "显卡"
				if *got != expected {
					t.Fatalf("第 %d 条样本读回不符（包邮布尔列必须逐值往返）:\n got=%+v\nwant=%+v", index, *got, expected)
				}
				if got.FreeShipping != want.FreeShipping {
					t.Fatalf("第 %d 条包邮标记往返错误: got=%v want=%v", index, got.FreeShipping, want.FreeShipping)
				}
			}
			// missing、missingErr 保存不存在主键的读取结果与失败原因。
			if missing, missingErr := target.store.ResaleMarket.Get(ctx, ownerID, 404); !errors.Is(missingErr, ErrNotFound) || missing != nil {
				t.Fatalf("不存在主键必须返回 ErrNotFound: got=%+v err=%v", missing, missingErr)
			}
			// foreign、foreignErr 保存跨用户读取结果与失败原因；必须与不存在完全同形。
			if foreign, foreignErr := target.store.ResaleMarket.Get(ctx, otherID, listed[0].ID); !errors.Is(foreignErr, ErrNotFound) || foreign != nil {
				t.Fatalf("跨用户读取必须返回 ErrNotFound: got=%+v err=%v", foreign, foreignErr)
			}

			// stats、statsErr 保存按关键词聚合的行情统计与失败原因；包邮占比必须与样本一致。
			stats, statsErr := target.store.ResaleMarket.StatsByKeyword(ctx, ownerID, "显卡")
			if statsErr != nil || stats.SampleCount != 2 || stats.MedianPriceCents != 15000 ||
				stats.MinPriceCents != 10000 || stats.MaxPriceCents != 20000 || stats.FreeShippingRateBps != 5000 {
				t.Fatalf("行情统计异常（包邮占比依赖布尔列聚合）: %+v err=%v", stats, statsErr)
			}
			// categories、categoriesErr 保存去重类目列表与失败原因。
			categories, categoriesErr := target.store.ResaleMarket.ListCategories(ctx, ownerID)
			if categoriesErr != nil || len(categories) != 1 || categories[0] != "数码" {
				t.Fatalf("类目列表异常: %v err=%v", categories, categoriesErr)
			}

			// cleared、clearedErr 保存清空该关键词后返回的主键列表与失败原因。
			cleared, clearedErr := target.store.ResaleMarket.ReplaceKeywordSamples(ctx, ownerID, "显卡", nil)
			if clearedErr != nil || len(cleared) != 0 {
				t.Fatalf("清空该关键词样本: ids=%v err=%v", cleared, clearedErr)
			}
			// afterClear、afterClearErr 保存清空后的列表与失败原因。
			afterClear, afterClearErr := target.store.ResaleMarket.ListByKeyword(ctx, ownerID, "显卡", 0)
			if afterClearErr != nil || len(afterClear) != 0 {
				t.Fatalf("清空后列表必须为空: %+v err=%v", afterClear, afterClearErr)
			}
		})
	}
}

// TestMultiDB_ResaleCandidates 在可用方言上验证选品池候选（迁移 00067）的自增主键、
// 长文本原样往返、筛选结论更新与跨用户隔离。
// 候选原文可能包含中文、标点与卖家公开标识，三方言的字符集与排序规则不同，必须逐字段核对。
// MySQL/PostgreSQL 目标由环境变量提供；未提供时只跑 SQLite，不能据此宣称外部方言实测通过。
func TestMultiDB_ResaleCandidates(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// ownerID、otherID 是两条互不相干的归属用户。
			ownerID, otherID := seedTargetUser(t, target.store, "candidate-owner"), seedTargetUser(t, target.store, "candidate-other")

			// older 是创建时间较早、尚未筛选的候选。
			older := sampleResaleCandidate(ownerID, 100, `{"category":"耳机","brand":"索尼"}`)
			// newer 是创建时间较晚、已给出筛选结论的候选。
			newer := sampleResaleCandidate(ownerID, 200, `{"category":"耳机","brand":"索尼","ask_price":"300"}`)
			newer.Decision = "buy"
			// ids 按写入顺序保存两条候选主键。
			ids := make([]int64, 0, 2)
			// record 是当前遍历的待写入候选。
			for _, record := range []ResaleCandidate{older, newer} {
				// id、createErr 保存当前候选主键与写入失败原因。
				id, createErr := target.store.ResaleCandidates.Create(ctx, record)
				if createErr != nil || id <= 0 {
					t.Fatalf("写入候选: id=%d err=%v", id, createErr)
				}
				ids = append(ids, id)
			}
			if ids[0] >= ids[1] {
				t.Fatalf("自增主键必须随写入顺序递增: %v", ids)
			}

			// index、record 是当前按写入顺序核对的下标与原始值。
			for index, record := range []ResaleCandidate{older, newer} {
				// want 是补上主键后的写入值。
				want := record
				want.ID = ids[index]
				// got、getErr 保存按主键读回的候选与失败原因；原文与解析 JSON 必须逐字往返。
				got, getErr := target.store.ResaleCandidates.Get(ctx, ownerID, ids[index])
				if getErr != nil || *got != want {
					t.Fatalf("读回候选不符:\n got=%+v\nwant=%+v err=%v", got, want, getErr)
				}
			}
			// list、listErr 保存按创建时间倒序的候选列表与失败原因。
			list, listErr := target.store.ResaleCandidates.List(ctx, ownerID)
			if listErr != nil || len(list) != 2 || list[0].ID != ids[1] || list[1].ID != ids[0] {
				t.Fatalf("候选列表次序异常: %+v err=%v", list, listErr)
			}

			// decided 是把较早候选改判为放弃的更新内容。
			decided := older
			decided.ID = ids[0]
			decided.Decision = "pass"
			decided.UpdatedAtUnix = 300
			// updateErr 保存更新筛选结论的失败原因。
			if updateErr := target.store.ResaleCandidates.Update(ctx, decided); updateErr != nil {
				t.Fatalf("更新筛选结论: %v", updateErr)
			}
			// afterUpdate、afterUpdateErr 保存更新后读回结果与失败原因；创建时间必须保持不变。
			afterUpdate, afterUpdateErr := target.store.ResaleCandidates.Get(ctx, ownerID, ids[0])
			if afterUpdateErr != nil || afterUpdate.Decision != "pass" || afterUpdate.CreatedAtUnix != older.CreatedAtUnix {
				t.Fatalf("更新后读回异常: got=%+v err=%v", afterUpdate, afterUpdateErr)
			}
			// foreign、foreignErr 保存跨用户读取结果与失败原因。
			if foreign, foreignErr := target.store.ResaleCandidates.Get(ctx, otherID, ids[0]); !errors.Is(foreignErr, ErrNotFound) || foreign != nil {
				t.Fatalf("跨用户读取必须返回 ErrNotFound: got=%+v err=%v", foreign, foreignErr)
			}
			// foreignList、foreignListErr 保存另一用户的候选列表与失败原因。
			if foreignList, foreignListErr := target.store.ResaleCandidates.List(ctx, otherID); foreignListErr != nil || len(foreignList) != 0 {
				t.Fatalf("另一用户候选列表必须为空: %+v err=%v", foreignList, foreignListErr)
			}

			// deleteErr 保存删除候选的失败原因。
			if deleteErr := target.store.ResaleCandidates.Delete(ctx, ownerID, ids[1]); deleteErr != nil {
				t.Fatalf("删除候选: %v", deleteErr)
			}
			// _, goneErr 保存删除后的读取失败原因；必须命中 ErrNotFound。
			if _, goneErr := target.store.ResaleCandidates.Get(ctx, ownerID, ids[1]); !errors.Is(goneErr, ErrNotFound) {
				t.Fatalf("删除后必须不可读: %v", goneErr)
			}
		})
	}
}

// TestMultiDB_ResaleCandidateFloor 在可用方言上验证回收底价两列（迁移 00071）的读写往返、
// 窄更新与整结构覆盖写回的隔离、跨用户拒绝，以及 MySQL VARCHAR(64) 与另两方言 TEXT 的长度口径一致。
// MySQL/PostgreSQL 目标由环境变量提供；未提供时只跑 SQLite，不能据此宣称外部方言实测通过。
func TestMultiDB_ResaleCandidateFloor(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// ownerID、otherID 是候选归属用户与另一个用户。
			ownerID, otherID := seedTargetUser(t, target.store, "floor-owner"), seedTargetUser(t, target.store, "floor-other")
			// candidate 是尚未录入回收底价的新候选。
			candidate := sampleResaleCandidate(ownerID, 100, `{"category":"耳机"}`)
			// id、createErr 保存候选主键与写入失败原因。
			id, createErr := target.store.ResaleCandidates.Create(ctx, candidate)
			if createErr != nil || id <= 0 {
				t.Fatalf("写入候选: id=%d err=%v", id, createErr)
			}
			// fresh、freshErr 保存新建后读回的候选与失败原因。
			fresh, freshErr := target.store.ResaleCandidates.Get(ctx, ownerID, id)
			if freshErr != nil {
				t.Fatalf("读取新候选: %v", freshErr)
			}
			// 未录入必须读成零值而不是报错：两列都是 NOT NULL DEFAULT，MySQL 的 VARCHAR(64) 默认值也必须归一化为空串。
			if fresh.ResaleFloorCents != 0 || fresh.ResaleFloorSource != "" {
				t.Fatalf("未录入回收底价必须为零值: %+v", *fresh)
			}

			// floorErr 保存窄更新录入回收底价的失败原因。
			if floorErr := target.store.ResaleCandidates.UpdateResaleFloor(ctx, ownerID, id, 8800, "爱回收参考价", 200); floorErr != nil {
				t.Fatalf("录入回收底价: %v", floorErr)
			}
			// got、gotErr 保存录入后读回的候选与失败原因。
			got, gotErr := target.store.ResaleCandidates.Get(ctx, ownerID, id)
			if gotErr != nil || got.ResaleFloorCents != 8800 || got.ResaleFloorSource != "爱回收参考价" || got.UpdatedAtUnix != 200 {
				t.Fatalf("回收底价未原样落库: got=%+v err=%v", got, gotErr)
			}

			// stale 是模拟「读到底价之后、覆盖写回之前底价已被别处改掉」的整结构写回：
			// 故意带着与库内不一致的底价值，Update 必须完全忽略这两列，否则底价会被静默清零或改写。
			stale := candidate
			stale.ID = id
			stale.Decision = "watch"
			stale.ResaleFloorCents = 1
			stale.ResaleFloorSource = "不应被写入"
			stale.UpdatedAtUnix = 300
			// updateErr 保存整结构覆盖写回的失败原因。
			if updateErr := target.store.ResaleCandidates.Update(ctx, stale); updateErr != nil {
				t.Fatalf("整结构覆盖写回: %v", updateErr)
			}
			// afterUpdate、afterUpdateErr 保存覆盖写回后读回的候选与失败原因。
			afterUpdate, afterUpdateErr := target.store.ResaleCandidates.Get(ctx, ownerID, id)
			if afterUpdateErr != nil {
				t.Fatalf("覆盖写回后读取: %v", afterUpdateErr)
			}
			// 底价两列必须原样保留；Update 自身该写的字段也必须生效，避免测试因 Update 完全失效而假通过。
			if afterUpdate.ResaleFloorCents != 8800 || afterUpdate.ResaleFloorSource != "爱回收参考价" {
				t.Fatalf("整结构覆盖写回不得清空或改写回收底价: %+v", *afterUpdate)
			}
			if afterUpdate.Decision != "watch" || afterUpdate.UpdatedAtUnix != 300 || afterUpdate.CreatedAtUnix != 100 {
				t.Fatalf("Update 自身写入未生效: %+v", *afterUpdate)
			}

			// longSource 是恰好 64 个字符的来源说明；三方言长度口径必须一致，应用层裁剪上限必须能原样落库。
			longSource := strings.Repeat("源", 64)
			// longErr 保存写入 64 字符来源说明的失败原因。
			if longErr := target.store.ResaleCandidates.UpdateResaleFloor(ctx, ownerID, id, 9900, longSource, 400); longErr != nil {
				t.Fatalf("写入 64 字符来源说明: %v", longErr)
			}
			// longGot、longGetErr 保存写入后读回的候选与失败原因。
			longGot, longGetErr := target.store.ResaleCandidates.Get(ctx, ownerID, id)
			if longGetErr != nil || longGot.ResaleFloorSource != longSource {
				t.Fatalf("64 字符来源说明必须原样往返（MySQL VARCHAR(64) 与 TEXT 口径必须一致）: got=%+v err=%v", longGot, longGetErr)
			}

			// clearErr 保存清空底价的失败原因。
			if clearErr := target.store.ResaleCandidates.UpdateResaleFloor(ctx, ownerID, id, 0, "", 500); clearErr != nil {
				t.Fatalf("清空回收底价: %v", clearErr)
			}
			// cleared、clearedErr 保存清空后读回的候选与失败原因。
			cleared, clearedErr := target.store.ResaleCandidates.Get(ctx, ownerID, id)
			if clearedErr != nil || cleared.ResaleFloorCents != 0 || cleared.ResaleFloorSource != "" {
				t.Fatalf("清空后两列必须归零: got=%+v err=%v", cleared, clearedErr)
			}

			// foreignErr 保存跨用户窄更新的失败原因；必须为 ErrNotFound，避免泄漏他人候选是否存在。
			foreignErr := target.store.ResaleCandidates.UpdateResaleFloor(ctx, otherID, id, 500, "来源", 600)
			// missingErr 保存更新不存在候选的失败原因；必须与跨用户同为 ErrNotFound，两者不区分。
			missingErr := target.store.ResaleCandidates.UpdateResaleFloor(ctx, ownerID, 999999, 500, "来源", 600)
			if !errors.Is(foreignErr, ErrNotFound) || !errors.Is(missingErr, ErrNotFound) {
				t.Fatalf("跨用户与不存在必须同为 ErrNotFound: foreign=%v missing=%v", foreignErr, missingErr)
			}
		})
	}
}

// TestMultiDB_ResaleInspectionAndDraft 在可用方言上验证验货记录与上架草稿（迁移 00068）的
// 追加式写入、拆封布尔列往返、写稿降级原因往返与跨用户隔离。
// 拆封列三方言都是整数 0/1（boolToInt），与 00066 的原生 BOOLEAN 口径刻意不同，
// 这里必须确认两种布尔写法在同一批测试里都不出错。
// MySQL/PostgreSQL 目标由环境变量提供；未提供时只跑 SQLite，不能据此宣称外部方言实测通过。
func TestMultiDB_ResaleInspectionAndDraft(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// ownerID、otherID 是两条互不相干的归属用户。
			ownerID, otherID := seedTargetUser(t, target.store, "inspect-owner"), seedTargetUser(t, target.store, "inspect-other")
			// purchaseID、purchaseErr 保存归属用户采购单的主键与写入失败原因；验货与草稿都以外键指向它。
			purchaseID, purchaseErr := target.store.ResalePurchases.Create(ctx, sampleResalePurchase(ownerID))
			if purchaseErr != nil || purchaseID <= 0 {
				t.Fatalf("写入采购单: id=%d err=%v", purchaseID, purchaseErr)
			}

			// unboxed 是已拆封的第一次验货；sealed 是原封未拆的第二次验货，用于验证追加式写入与最新一条读取。
			unboxed := sampleResaleInspection(ownerID, purchaseID, "fail", 100)
			unboxed.Unboxed = true
			// sealed 是第二次验货，结论为通过且未拆封。
			sealed := sampleResaleInspection(ownerID, purchaseID, "pass", 200)
			sealed.Unboxed = false
			// inspectionIDs 按写入顺序保存两条验货记录主键。
			inspectionIDs := make([]int64, 0, 2)
			// record 是当前遍历的待写入验货记录。
			for _, record := range []ResaleInspection{unboxed, sealed} {
				// id、createErr 保存当前验货记录主键与写入失败原因。
				id, createErr := target.store.ResaleInspections.Create(ctx, record)
				if createErr != nil || id <= 0 {
					t.Fatalf("写入验货记录: id=%d err=%v", id, createErr)
				}
				inspectionIDs = append(inspectionIDs, id)
			}
			// inspections、inspectionsErr 保存按主键升序的验货记录与失败原因。
			inspections, inspectionsErr := target.store.ResaleInspections.List(ctx, ownerID, purchaseID)
			if inspectionsErr != nil || len(inspections) != 2 {
				t.Fatalf("验货记录列表异常: %+v err=%v", inspections, inspectionsErr)
			}
			// index、record 是当前按写入顺序核对的下标与原始值。
			for index, record := range []ResaleInspection{unboxed, sealed} {
				// want 是补上主键后的写入值。
				want := record
				want.ID = inspectionIDs[index]
				if inspections[index] != want {
					t.Fatalf("第 %d 条验货记录读回不符（拆封布尔列必须逐值往返）:\n got=%+v\nwant=%+v", index, inspections[index], want)
				}
			}
			// latest、latestErr 保存最新一条验货记录与失败原因；必须是第二次写入的那条。
			latest, latestErr := target.store.ResaleInspections.Latest(ctx, ownerID, purchaseID)
			if latestErr != nil || latest.ID != inspectionIDs[1] || latest.Result != "pass" || latest.Unboxed {
				t.Fatalf("最新验货记录异常: got=%+v err=%v", latest, latestErr)
			}

			// degraded 是带写稿降级原因的草稿；原因含中文与标点，必须逐字往返。
			degraded := sampleResaleDraft(ownerID, purchaseID, 300)
			degraded.WriteDegradedReason = "AI 未配置：标题与描述来自调用方兜底，不是 AI 生成。"
			// draftID、draftErr 保存草稿主键与写入失败原因。
			draftID, draftErr := target.store.ResaleDrafts.Create(ctx, degraded)
			if draftErr != nil || draftID <= 0 {
				t.Fatalf("写入草稿: id=%d err=%v", draftID, draftErr)
			}
			// gotDraft、gotDraftErr 保存读回的草稿与失败原因。
			gotDraft, gotDraftErr := target.store.ResaleDrafts.Get(ctx, ownerID, draftID)
			if gotDraftErr != nil {
				t.Fatalf("Get 草稿: %v", gotDraftErr)
			}
			// wantDraft 是补上主键后的写入值。
			wantDraft := degraded
			wantDraft.ID = draftID
			if *gotDraft != wantDraft {
				t.Fatalf("草稿读回不符（降级原因必须逐字往返）:\n got=%+v\nwant=%+v", *gotDraft, wantDraft)
			}

			// published 是把草稿标记为已上架并清空降级原因的更新内容。
			published := *gotDraft
			published.Status = "published"
			published.PublishedItemID = "item-9"
			published.PublishedItemURL = "https://example.test/item/9"
			published.WriteDegradedReason = ""
			published.UpdatedAtUnix = 400
			// updateErr 保存更新草稿的失败原因。
			if updateErr := target.store.ResaleDrafts.Update(ctx, published); updateErr != nil {
				t.Fatalf("更新草稿: %v", updateErr)
			}
			// afterUpdate、afterUpdateErr 保存更新后读回结果与失败原因。
			afterUpdate, afterUpdateErr := target.store.ResaleDrafts.Get(ctx, ownerID, draftID)
			if afterUpdateErr != nil || *afterUpdate != published {
				t.Fatalf("更新后草稿读回不符:\n got=%+v\nwant=%+v err=%v", afterUpdate, published, afterUpdateErr)
			}

			// 下架时间只能由下架成功路径写入；已上架阶段必须保持 0，因此这里先核对上一阶段读回的值确实为 0。
			if afterUpdate.DelistedAtUnix != 0 {
				t.Fatalf("未下架的草稿下架时间必须为 0: %+v", *afterUpdate)
			}
			// delisted 是把草稿标记为已下架并写入下架时间的更新内容。
			delisted := *afterUpdate
			delisted.Status = "delisted"
			delisted.DelistedAtUnix = 500
			delisted.UpdatedAtUnix = 500
			// delistUpdateErr 保存写入下架事实的失败原因。
			if delistUpdateErr := target.store.ResaleDrafts.Update(ctx, delisted); delistUpdateErr != nil {
				t.Fatalf("写入下架事实: %v", delistUpdateErr)
			}
			// afterDelist、afterDelistErr 保存下架后读回结果与失败原因；整结构体相等才能证明下架时间逐值往返。
			afterDelist, afterDelistErr := target.store.ResaleDrafts.Get(ctx, ownerID, draftID)
			if afterDelistErr != nil || *afterDelist != delisted {
				t.Fatalf("下架后草稿读回不符（下架时间必须逐值往返）:\n got=%+v\nwant=%+v err=%v", afterDelist, delisted, afterDelistErr)
			}
			// foreignDraft、foreignDraftErr 保存跨用户读取草稿的结果与失败原因。
			if foreignDraft, foreignDraftErr := target.store.ResaleDrafts.Get(ctx, otherID, draftID); !errors.Is(foreignDraftErr, ErrNotFound) || foreignDraft != nil {
				t.Fatalf("跨用户读取草稿必须返回 ErrNotFound: got=%+v err=%v", foreignDraft, foreignDraftErr)
			}
			// foreignInspections、foreignInspectionsErr 保存跨用户读取验货记录的结果与失败原因。
			if foreignInspections, foreignErr := target.store.ResaleInspections.List(ctx, otherID, purchaseID); foreignErr != nil || len(foreignInspections) != 0 {
				t.Fatalf("跨用户读取验货记录必须为空: %+v err=%v", foreignInspections, foreignErr)
			}
		})
	}
}

// TestMultiDB_ResalePipelineColumns 在可用方言上验证第五批迁移（00070）新增的六列：
// 采购单来源候选主键、草稿写稿降级原因、四张筛选关键词表与两个金额护栏。
// 四张关键词表在 MySQL 上是 TEXT NULL（MySQL 不允许 TEXT 带默认值），读路径必须靠 COALESCE 归一化为空串，
// 否则整结构体相等比较会失败；只有真机跑过三方言才能确认这条归一化在每个驱动上都成立。
// MySQL/PostgreSQL 目标由环境变量提供；未提供时只跑 SQLite，不能据此宣称外部方言实测通过。
func TestMultiDB_ResalePipelineColumns(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// ownerID 是本次验证的归属用户。
			ownerID := seedTargetUser(t, target.store, "pipeline-owner")

			// fromCandidate 是带来源候选主键的采购单；主键故意指向不存在的候选，验证不建外键。
			fromCandidate := sampleResalePurchase(ownerID)
			fromCandidate.CandidateID = 4242
			// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
			purchaseID, purchaseErr := target.store.ResalePurchases.Create(ctx, fromCandidate)
			if purchaseErr != nil || purchaseID <= 0 {
				t.Fatalf("写入采购单: id=%d err=%v", purchaseID, purchaseErr)
			}
			// gotPurchase、gotPurchaseErr 保存读回的采购单与失败原因。
			gotPurchase, gotPurchaseErr := target.store.ResalePurchases.Get(ctx, ownerID, purchaseID)
			if gotPurchaseErr != nil {
				t.Fatalf("Get 采购单: %v", gotPurchaseErr)
			}
			// wantPurchase 是补上主键后的写入值。
			wantPurchase := fromCandidate
			wantPurchase.ID = purchaseID
			if *gotPurchase != wantPurchase || gotPurchase.CandidateID != 4242 {
				t.Fatalf("来源候选主键读回不符:\n got=%+v\nwant=%+v", *gotPurchase, wantPurchase)
			}
			// manual 是手工采购单；来源候选为 0 且必须能落库（该列刻意不加外键）。
			manual := sampleResalePurchase(ownerID)
			manual.Title = "手工采购单"
			// manualID、manualErr 保存手工采购单主键与写入失败原因。
			manualID, manualErr := target.store.ResalePurchases.Create(ctx, manual)
			if manualErr != nil || manualID <= 0 {
				t.Fatalf("手工采购单必须能落库: id=%d err=%v", manualID, manualErr)
			}
			// gotManual、gotManualErr 保存手工采购单读回结果与失败原因。
			gotManual, gotManualErr := target.store.ResalePurchases.Get(ctx, ownerID, manualID)
			if gotManualErr != nil || gotManual.CandidateID != 0 {
				t.Fatalf("手工采购单来源候选必须为 0: got=%+v err=%v", gotManual, gotManualErr)
			}

			// full 是四张关键词表与两个金额护栏全部非零的成本参数。
			full := ResaleCostSettings{
				UserID: ownerID, PlatformFeeBps: 500, ReturnLossBps: 300,
				DefaultSellShippingCents: 800, DefaultTargetProfitCents: 2000, PressureDays: 30,
				AllowedCategoriesJSON:   `["数码","耳机"]`,
				BannedBrandKeywordsJSON: `["高仿","翻新"]`,
				RequireQualifiedJSON:    `["国行","在保"]`,
				VirtualKeywordsJSON:     `["卡密","点卡"]`,
				MaxBuyPriceCents:        50000,
				MinProfitCents:          3000,
				UpdatedAtUnix:           1700000000,
			}
			// upsertErr 保存首次写入成本参数的失败原因。
			if upsertErr := target.store.ResaleCosts.Upsert(ctx, full); upsertErr != nil {
				t.Fatalf("首次 Upsert: %v", upsertErr)
			}
			// gotCost、gotCostErr 保存读回结果与失败原因。
			gotCost, gotCostErr := target.store.ResaleCosts.Get(ctx, ownerID)
			if gotCostErr != nil || *gotCost != full {
				t.Fatalf("筛选规则读回不符（MySQL TEXT NULL 必须归一化为空串）:\n got=%+v\nwant=%+v err=%v", gotCost, full, gotCostErr)
			}
			// empty 是把四张表与两个金额护栏全部清零的参数。
			empty := ResaleCostSettings{UserID: ownerID, UpdatedAtUnix: 1700000900}
			// upsertErr 保存覆盖写入的失败原因。
			if upsertErr := target.store.ResaleCosts.Upsert(ctx, empty); upsertErr != nil {
				t.Fatalf("覆盖 Upsert: %v", upsertErr)
			}
			// afterEmpty、afterEmptyErr 保存清零后读回结果与失败原因。
			afterEmpty, afterEmptyErr := target.store.ResaleCosts.Get(ctx, ownerID)
			if afterEmptyErr != nil || *afterEmpty != empty {
				t.Fatalf("清零后读回不符:\n got=%+v\nwant=%+v err=%v", afterEmpty, empty, afterEmptyErr)
			}

			// degraded 是带写稿降级原因的草稿。
			degraded := sampleResaleDraft(ownerID, purchaseID, 300)
			degraded.WriteDegradedReason = "AI 写稿失败：上游返回超时"
			// draftID、draftErr 保存草稿主键与写入失败原因。
			draftID, draftErr := target.store.ResaleDrafts.Create(ctx, degraded)
			if draftErr != nil || draftID <= 0 {
				t.Fatalf("写入草稿: id=%d err=%v", draftID, draftErr)
			}
			// gotDraft、gotDraftErr 保存读回的草稿与失败原因。
			gotDraft, gotDraftErr := target.store.ResaleDrafts.Get(ctx, ownerID, draftID)
			if gotDraftErr != nil {
				t.Fatalf("Get 草稿: %v", gotDraftErr)
			}
			// wantDraft 是补上主键后的写入值。
			wantDraft := degraded
			wantDraft.ID = draftID
			if *gotDraft != wantDraft {
				t.Fatalf("降级原因读回不符:\n got=%+v\nwant=%+v", *gotDraft, wantDraft)
			}

			// plainDraft 是不带降级原因的草稿；MySQL 的 VARCHAR(1024) 默认值必须让未写入时读回空串。
			plainDraft := sampleResaleDraft(ownerID, purchaseID, 400)
			// plainID、plainErr 保存无降级原因草稿主键与写入失败原因。
			plainID, plainErr := target.store.ResaleDrafts.Create(ctx, plainDraft)
			if plainErr != nil || plainID <= 0 {
				t.Fatalf("写入无降级原因草稿: id=%d err=%v", plainID, plainErr)
			}
			// gotPlain、gotPlainErr 保存无降级原因草稿读回结果与失败原因。
			gotPlain, gotPlainErr := target.store.ResaleDrafts.Get(ctx, ownerID, plainID)
			if gotPlainErr != nil || gotPlain.WriteDegradedReason != "" {
				t.Fatalf("未降级草稿必须读回空串: got=%+v err=%v", gotPlain, gotPlainErr)
			}
		})
	}
}

// TestMultiDB_ResaleRepriceEvents 在可用方言上验证改价审计事件的自增主键、逐字段往返、
// 「是否联系过平台」布尔列的三方言归一、频率统计的账号隔离与窗口起点边界，
// 以及审计列表的倒序、limit 生效与跨用户隔离。
// 取主键统一走仓库既有的 insertReturningID（方言由组合根注入），因此这里同时覆盖 PostgreSQL 的
// INSERT ... RETURNING 与 SQLite/MySQL 的 Result.LastInsertId 两条路径；
// 布尔列在 SQLite 是 INTEGER 0/1、MySQL 是 TINYINT(1)、PostgreSQL 是原生 BOOLEAN，
// 三者都必须归一为同一个 Go bool，否则频率统计会数错方向。
// MySQL/PostgreSQL 目标由环境变量提供；未提供时只跑 SQLite，不能据此宣称外部方言实测通过。
func TestMultiDB_ResaleRepriceEvents(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// ownerID、otherID 是两条互不相干的归属用户，用于验证列表的跨用户隔离。
			ownerID, otherID := seedTargetUser(t, target.store, "reprice-owner"), seedTargetUser(t, target.store, "reprice-other")
			// events 是改价审计仓储；方言取自当前测试目标，与其它仓储共用同一条取主键路径。
			events := &ResaleRepriceEvents{DB: target.store.DB, Dialect: target.dialect}

			// applied 是最早的联系事件，早于统计窗口起点。
			applied := sampleResaleRepriceEvent(ownerID, "acc1", 1700000100, "applied", true)
			// onBoundary 是恰好落在统计窗口起点上的联系事件；漏计它会让单日上限被突破。
			onBoundary := sampleResaleRepriceEvent(ownerID, "acc1", 1700000200, "rejected", true)
			// skipped 是被本地闸门拦下的事件，零平台请求，因此不得计入任何频率统计。
			skipped := sampleResaleRepriceEvent(ownerID, "acc1", 1700000300, "skipped", false)
			// foreign 是另一个用户名下的事件，用来证明列表不跨用户泄漏。
			foreign := sampleResaleRepriceEvent(otherID, "acc9", 1700000900, "applied", true)

			// storedApplied、appliedErr 保存第一条事件的写入结果与失败原因。
			storedApplied, appliedErr := events.Append(ctx, applied)
			if appliedErr != nil || storedApplied.ID <= 0 {
				t.Fatalf("追加联系事件必须返回自增主键: id=%d err=%v", storedApplied.ID, appliedErr)
			}
			// storedOnBoundary、onBoundaryErr 保存窗口边界事件的写入结果与失败原因。
			storedOnBoundary, onBoundaryErr := events.Append(ctx, onBoundary)
			if onBoundaryErr != nil || storedOnBoundary.ID <= storedApplied.ID {
				t.Fatalf("自增主键必须递增: id=%d prev=%d err=%v", storedOnBoundary.ID, storedApplied.ID, onBoundaryErr)
			}
			// storedSkipped、skippedErr 保存被拦下事件的写入结果与失败原因。
			storedSkipped, skippedErr := events.Append(ctx, skipped)
			if skippedErr != nil || storedSkipped.ID <= storedOnBoundary.ID {
				t.Fatalf("自增主键必须递增: id=%d prev=%d err=%v", storedSkipped.ID, storedOnBoundary.ID, skippedErr)
			}
			// storedForeign、foreignErr 保存另一个用户事件的写入结果与失败原因。
			storedForeign, foreignErr := events.Append(ctx, foreign)
			if foreignErr != nil || storedForeign.ID <= storedSkipped.ID {
				t.Fatalf("自增主键必须递增: id=%d prev=%d err=%v", storedForeign.ID, storedSkipped.ID, foreignErr)
			}

			// list、listErr 保存用户名下按时间倒序读回的事件与失败原因。
			list, listErr := events.ListByUser(ctx, ownerID, 10)
			if listErr != nil || len(list) != 3 {
				t.Fatalf("用户名下应有三条事件: %+v err=%v", list, listErr)
			}
			if list[0].ID != storedSkipped.ID || list[1].ID != storedOnBoundary.ID || list[2].ID != storedApplied.ID {
				t.Fatalf("列表必须按事件时间倒序: %+v", list)
			}
			// wantApplied、wantOnBoundary、wantSkipped 是补上主键后的写入值，用于逐字段核对。
			wantApplied, wantOnBoundary, wantSkipped := applied, onBoundary, skipped
			wantApplied.ID, wantOnBoundary.ID, wantSkipped.ID = storedApplied.ID, storedOnBoundary.ID, storedSkipped.ID
			if list[2] != wantApplied || list[1] != wantOnBoundary || list[0] != wantSkipped {
				t.Fatalf("读回值与写入值不一致:\n newest=%+v\nmiddle=%+v\noldest=%+v", list[0], list[1], list[2])
			}
			// 布尔列必须在三方言下都归一为 Go bool：被拦下的事件读回 false，其余两条读回 true。
			if list[0].PlatformContacted || !list[1].PlatformContacted || !list[2].PlatformContacted {
				t.Fatalf("布尔列往返错误: skipped=%v onBoundary=%v applied=%v",
					list[0].PlatformContacted, list[1].PlatformContacted, list[2].PlatformContacted)
			}
			// listed 是当前遍历的事件；任何一条都不属于另一个用户，也不带另一个账号。
			for _, listed := range list {
				if listed.UserID != ownerID || listed.CookieID == "acc9" {
					t.Fatalf("跨用户泄漏: %+v", listed)
				}
			}

			// total、totalErr 保存账号全窗口内的平台联系次数与失败原因；只应计入两条真正联系的事件。
			total, totalErr := events.CountPlatformContactsSince(ctx, "acc1", 0)
			if totalErr != nil || total != 2 {
				t.Fatalf("只应统计真正联系过平台的两条事件: total=%d err=%v", total, totalErr)
			}
			// windowTotal、windowTotalErr 保存以边界事件时间为起点的统计结果与失败原因；
			// 恰好落在起点上的联系必须计入，早于起点的联系不得计入。
			windowTotal, windowTotalErr := events.CountPlatformContactsSince(ctx, "acc1", 1700000200)
			if windowTotalErr != nil || windowTotal != 1 {
				t.Fatalf("窗口起点边界必须计入且早于起点的不计入: total=%d err=%v", windowTotal, windowTotalErr)
			}
			// otherTotal、otherTotalErr 保存另一个账号的联系次数与失败原因；频率闸门是账号级的。
			otherTotal, otherTotalErr := events.CountPlatformContactsSince(ctx, "acc9", 0)
			if otherTotalErr != nil || otherTotal != 1 {
				t.Fatalf("账号隔离错误: total=%d err=%v", otherTotal, otherTotalErr)
			}
			// last、lastErr 保存账号最近一次真正联系平台的时间与失败原因；
			// 更晚的被拦下事件不得充当联系事实，否则会把永久熔断悄悄复位。
			last, lastErr := events.LastPlatformContactAt(ctx, "acc1")
			if lastErr != nil || last != 1700000200 {
				t.Fatalf("必须返回最大的真正联系时间: last=%d err=%v", last, lastErr)
			}
			// unknownLast、unknownLastErr 保存从未联系过的账号的最近联系时间与失败原因；
			// 0 表示「没有联系事实」而不等于 1970 年。
			unknownLast, unknownLastErr := events.LastPlatformContactAt(ctx, "acc-none")
			if unknownLastErr != nil || unknownLast != 0 {
				t.Fatalf("无联系事实必须返回 0: last=%d err=%v", unknownLast, unknownLastErr)
			}
			// limited、limitedErr 保存 limit 生效后的结果与失败原因；截断必须保留最新事件。
			limited, limitedErr := events.ListByUser(ctx, ownerID, 2)
			if limitedErr != nil || len(limited) != 2 || limited[0].ID != storedSkipped.ID {
				t.Fatalf("limit 必须生效且保留最新事件: %+v err=%v", limited, limitedErr)
			}
			// otherList、otherListErr 保存另一个用户名下的事件与失败原因。
			otherList, otherListErr := events.ListByUser(ctx, otherID, 10)
			if otherListErr != nil || len(otherList) != 1 || otherList[0].CookieID != "acc9" {
				t.Fatalf("另一个用户名下应只有它自己的事件: %+v err=%v", otherList, otherListErr)
			}
			// zeroUser、zeroUserErr 保存用户标识为 0 时的列表与失败原因；
			// 非正标识不是任何真实用户的主键，必须短路成空切片而不是误读全表。
			zeroUser, zeroUserErr := events.ListByUser(ctx, 0, 10)
			if zeroUserErr != nil || len(zeroUser) != 0 || zeroUser == nil {
				t.Fatalf("用户标识为 0 必须返回空切片且不报错: %+v err=%v", zeroUser, zeroUserErr)
			}
		})
	}
}
