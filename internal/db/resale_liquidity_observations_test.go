package db

import (
	"context"
	"testing"
)

// b13SeedLiquidityPurchase 写入一条采购单并返回其主键，供流动性观测用例精确控制状态与上架时间。
// status、category、listedAtUnix 与 updatedAtUnix 由调用方指定，其余字段使用固定占位值。
func b13SeedLiquidityPurchase(t *testing.T, store *Store, userID int64, status, category string, listedAtUnix, updatedAtUnix int64) int64 {
	t.Helper()
	// ctx 是本辅助函数使用的非取消上下文。
	ctx := context.Background()
	// purchase 是本条采购单的写入内容；上架时间与状态决定它是否进入观测集合。
	purchase := sampleResalePurchase(userID)
	purchase.Status = status
	purchase.Category = category
	purchase.ListedAtUnix = listedAtUnix
	purchase.UpdatedAtUnix = updatedAtUnix
	// id、createErr 保存新建采购单主键与写入错误。
	id, createErr := store.ResalePurchases.Create(ctx, purchase)
	if createErr != nil {
		t.Fatalf("写入采购单失败: %v", createErr)
	}
	return id
}

// b13SeedLiquiditySale 为指定采购单写入一条销售单；returned 决定它是否计入真实成交观测。
func b13SeedLiquiditySale(t *testing.T, store *Store, userID, purchaseID int64, orderID string, soldAtUnix int64, returned bool) {
	t.Helper()
	// ctx 是本辅助函数使用的非取消上下文。
	ctx := context.Background()
	// sale 是本条销售单的写入内容；成交时间与退货标记决定它是否进入观测集合。
	sale := sampleResaleSale(userID, purchaseID, orderID, soldAtUnix)
	sale.Returned = returned
	// _, createErr 保存新建销售单主键与写入错误。
	if _, createErr := store.ResaleSales.Create(ctx, sale); createErr != nil {
		t.Fatalf("写入销售单失败: %v", createErr)
	}
}

// TestB13ListLiquidityObservationsSplitsSoldAndCensored 验证真实成交与右删失观测的口径：
// 已售未退货计入非删失，已退货不计入，listed 与 abandoned 计入删失，其他用户数据不混入。
func TestB13ListLiquidityObservationsSplitsSoldAndCensored(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// userID 是观测归属用户。
	userID := seedResaleUser(t, store, "b13-liquidity-owner")
	// otherID 是另一个互不相关的用户，用于验证数据不混入。
	otherID := seedResaleUser(t, store, "b13-liquidity-other")
	// nowUnix 是右删失观测的观测时点。
	nowUnix := int64(1700005000)

	// soldPurchaseID 是已售未退货的采购单；上架到成交相隔 1000 秒。
	soldPurchaseID := b13SeedLiquidityPurchase(t, store, userID, "sold", "数码", 1700000000, 1700001000)
	b13SeedLiquiditySale(t, store, userID, soldPurchaseID, "b13-liquidity-sold", 1700001000, false)
	// returnedPurchaseID 是已售但退货的采购单；退货成交不代表正常周转，不得计入。
	returnedPurchaseID := b13SeedLiquidityPurchase(t, store, userID, "returned", "数码", 1700000000, 1700002000)
	b13SeedLiquiditySale(t, store, userID, returnedPurchaseID, "b13-liquidity-returned", 1700002000, true)
	// listedPurchaseID 是仍在架上的采购单；耗时取观测时点减上架时间。
	b13SeedLiquidityPurchase(t, store, userID, "listed", "服饰", 1700001000, 1700001500)
	// abandonedPurchaseID 是已放弃的采购单；耗时取最后更新时间减上架时间。
	b13SeedLiquidityPurchase(t, store, userID, "abandoned", "服饰", 1700002000, 1700002600)
	// unlistedPurchaseID 是从未上架的采购单；上架时间为 0，不得计入。
	b13SeedLiquidityPurchase(t, store, userID, "pending_inspect", "服饰", 0, 1700002600)
	// foreignPurchaseID 是另一用户的在架采购单，不得混入。
	b13SeedLiquidityPurchase(t, store, otherID, "listed", "家电", 1700001000, 1700001500)

	// observations、err 保存合并后的观测集合与查询错误。
	observations, err := store.ResaleSales.ListLiquidityObservations(ctx, userID, nowUnix)
	if err != nil {
		t.Fatalf("读取流动性观测失败: %v", err)
	}
	if observations == nil {
		t.Fatal("观测集合必须非 nil")
	}
	if len(observations) != 3 {
		t.Fatalf("应返回三条观测（一条真实成交 + 两条右删失），实际=%d 内容=%+v", len(observations), observations)
	}

	// uncensored 保存真实成交观测；必须恰好一条且不是删失。
	uncensored := []ResaleSaleLiquidityObservation{}
	// censored 保存右删失观测。
	censored := []ResaleSaleLiquidityObservation{}
	// observation 是当前分类的观测。
	for _, observation := range observations {
		if observation.Censored {
			censored = append(censored, observation)
			continue
		}
		uncensored = append(uncensored, observation)
	}
	if len(uncensored) != 1 {
		t.Fatalf("真实成交观测应恰好一条，实际=%+v", uncensored)
	}
	if uncensored[0].Category != "数码" || uncensored[0].ElapsedSeconds != 1000 {
		t.Fatalf("真实成交观测口径错误: %+v", uncensored[0])
	}
	if len(censored) != 2 {
		t.Fatalf("右删失观测应恰好两条，实际=%+v", censored)
	}
	// listedObservation、abandonedObservation 分别保存两条右删失观测；分类按类目与耗时区分。
	// listedElapsed、abandonedElapsed 分别保存两条右删失观测的耗时，用于断言两种口径。
	listedElapsed, abandonedElapsed := int64(-1), int64(-1)
	// item 是当前遍历到的右删失观测。
	for _, item := range censored {
		if item.Category != "服饰" {
			t.Fatalf("右删失观测不应混入其他类目或其他用户: %+v", item)
		}
		switch item.ElapsedSeconds {
		case nowUnix - 1700001000:
			listedElapsed = item.ElapsedSeconds
		case 1700002600 - 1700002000:
			abandonedElapsed = item.ElapsedSeconds
		default:
			t.Fatalf("右删失观测耗时口径未知: %+v", item)
		}
	}
	if listedElapsed != 4000 {
		t.Fatalf("listed 观测应取观测时点减上架时间，期望=4000 实际=%d", listedElapsed)
	}
	if abandonedElapsed != 600 {
		t.Fatalf("abandoned 观测应取最后更新时间减上架时间，期望=600 实际=%d", abandonedElapsed)
	}
}

// TestB13ListLiquidityObservationsReturnsNonNilWhenEmpty 验证没有任何可用观测时返回非 nil 空切片。
func TestB13ListLiquidityObservationsReturnsNonNilWhenEmpty(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// userID 是没有任何采购单与销售单的用户。
	userID := seedResaleUser(t, store, "b13-liquidity-empty")

	// observations、err 保存空结果与查询错误。
	observations, err := store.ResaleSales.ListLiquidityObservations(ctx, userID, 1700005000)
	if err != nil {
		t.Fatalf("读取流动性观测失败: %v", err)
	}
	if observations == nil || len(observations) != 0 {
		t.Fatalf("空结果必须是非 nil 空切片: observations=%#v", observations)
	}
}

// TestB13ListLiquidityObservationsClampsNegativeElapsed 验证成交时间早于上架时间时耗时取 0 而不是负数。
func TestB13ListLiquidityObservationsClampsNegativeElapsed(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// userID 是观测归属用户。
	userID := seedResaleUser(t, store, "b13-liquidity-clamp")
	// purchaseID 是上架时间晚于成交时间的异常采购单。
	purchaseID := b13SeedLiquidityPurchase(t, store, userID, "sold", "数码", 1700002000, 1700002100)
	b13SeedLiquiditySale(t, store, userID, purchaseID, "b13-liquidity-clamp", 1700001000, false)

	// observations、err 保存观测集合与查询错误。
	observations, err := store.ResaleSales.ListLiquidityObservations(ctx, userID, 1700005000)
	if err != nil {
		t.Fatalf("读取流动性观测失败: %v", err)
	}
	if len(observations) != 1 || observations[0].ElapsedSeconds != 0 || observations[0].Censored {
		t.Fatalf("异常时间戳应取 0 且保持非删失: %+v", observations)
	}
}
