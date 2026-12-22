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
