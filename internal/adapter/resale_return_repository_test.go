package adapter

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// adapterSampleReturn 返回一条字段齐全的应用层退货记录；主键与销售单主键由调用方按需补齐。
// SaleID 为 0 表示买入退款：买入退款没有销售单，本列在迁移中刻意不加外键。
func adapterSampleReturn(userID, purchaseID, saleID int64, kind string, occurredAtUnix int64) resaleapp.Return {
	return resaleapp.Return{
		UserID: userID, PurchaseID: purchaseID, SaleID: saleID, Kind: kind,
		Responsibility: "seller", RefundCents: 18000, ActualLossCents: 1200,
		Note: "买家收到后以描述不符申请退货", OccurredAtUnix: occurredAtUnix, CreatedAtUnix: occurredAtUnix + 1,
	}
}

// adapterSampleReturnRow 返回一条字段齐全的数据库退货记录行，用于准备读取测试的夹具。
func adapterSampleReturnRow(userID, purchaseID, saleID int64, kind string, occurredAtUnix int64) db.ResaleReturn {
	return db.ResaleReturn{
		UserID: userID, PurchaseID: purchaseID, SaleID: saleID, Kind: kind,
		Responsibility: "seller", RefundCents: 18000, ActualLossCents: 1200,
		Note: "买家收到后以描述不符申请退货", OccurredAtUnix: occurredAtUnix, CreatedAtUnix: occurredAtUnix + 1,
	}
}

// adapterSeedReturn 直接写入一条退货记录并返回主键；本方法绕过应用层与适配器写入路径，只用于准备读取夹具。
func adapterSeedReturn(t *testing.T, store *db.Store, row db.ResaleReturn) int64 {
	t.Helper()
	// returnID、createErr 保存新退货记录主键与写入失败原因。
	returnID, createErr := store.ResaleReturns.Create(context.Background(), row)
	if createErr != nil || returnID == 0 {
		t.Fatalf("写入退货记录失败: id=%d err=%v", returnID, createErr)
	}
	return returnID
}

// requireResaleReturnEqual 断言一条应用层退货记录与期望值逐字段一致；差异即表示往返丢字段或次序错乱。
func requireResaleReturnEqual(t *testing.T, got, want resaleapp.Return) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("退货记录与期望值不一致:\n got=%+v\nwant=%+v", got, want)
	}
}

// TestResaleReturnModelAndRowRoundTrip 验证应用退货记录与数据库行之间的双向转换逐字段一致：
// 金额单位保持为分、实际损失原样透传不重算，取值合法性由应用层校验、本适配器不解释。
func TestResaleReturnModelAndRowRoundTrip(t *testing.T) {
	// cases 是「退货类型、销售单主键」组合，覆盖卖出退货与买入退款两条分支。
	cases := []struct {
		// name 是子测试名称。
		name string
		// kind 是退货类型。
		kind string
		// saleID 是销售单主键；买入退款恒为 0。
		saleID int64
	}{
		{name: "卖出退货指向销售单", kind: "sell_return", saleID: 55},
		{name: "买入退款没有销售单", kind: "buy_refund", saleID: 0},
	}
	// testCase 是当前遍历的往返组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// want 是待往返的应用退货记录；主键补齐以核对主键同样透传。
			want := adapterSampleReturn(7, 11, testCase.saleID, testCase.kind, 1700000100)
			want.ID = 42
			// row 是转换出的数据库退货记录行。
			row := resaleReturnRow(want)
			// got 是从数据库行转回的应用退货记录。
			got := resaleReturnModel(row)
			requireResaleReturnEqual(t, got, want)
			if row.ActualLossCents != want.ActualLossCents || row.RefundCents != want.RefundCents || row.SaleID != testCase.saleID {
				t.Fatalf("金额与销售单主键必须原样透传: %+v", row)
			}
			// backRow 是从应用模型再次转回的数据库行；两次转换必须收敛回同一行。
			backRow := resaleReturnRow(got)
			if !reflect.DeepEqual(backRow, row) {
				t.Fatalf("双向转换必须收敛:\n got=%+v\nwant=%+v", backRow, row)
			}
		})
	}
}

// TestResaleReturnRepositoryRejectsUninitializedStore 验证未装配或空指针时所有方法都拒绝，不触碰数据库。
func TestResaleReturnRepositoryRejectsUninitializedStore(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// cases 是「名称、仓储实例」组合，覆盖空指针、空 store 与缺失表入口三种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// repository 是待测仓储实例。
		repository *ResaleReturnRepository
	}{
		{name: "空指针仓储", repository: nil},
		{name: "空 store", repository: NewResaleReturnRepository(nil)},
		{name: "store 缺少表入口", repository: NewResaleReturnRepository(&db.Store{})},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// repository 是当前待测仓储。
			repository := testCase.repository
			// byPurchase、byPurchaseErr 保存按采购单读取的结果与失败原因。
			if byPurchase, byPurchaseErr := repository.ListByPurchase(ctx, 1, 1); byPurchaseErr == nil || byPurchase != nil {
				t.Fatalf("ListByPurchase 应拒绝，got %+v err=%v", byPurchase, byPurchaseErr)
			}
			// byUser、byUserErr 保存按用户读取的结果与失败原因。
			if byUser, byUserErr := repository.ListByUser(ctx, 1); byUserErr == nil || byUser != nil {
				t.Fatalf("ListByUser 应拒绝，got %+v err=%v", byUser, byUserErr)
			}
			// got、getErr 保存按主键读取的结果与失败原因。
			if got, getErr := repository.Get(ctx, 1, 1); getErr == nil || got.ID != 0 {
				t.Fatalf("Get 应拒绝，got %+v err=%v", got, getErr)
			}
		})
	}
}

// TestResaleReturnRepositoryListsAndIsolates 验证退货记录按发生时间倒序返回，
// 并按用户与采购单双重隔离：别人的退货记录既列不出也读不到，别的采购单的记录不会混进本采购单。
func TestResaleReturnRepositoryListsAndIsolates(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、purchaseID 是退货记录归属用户与采购单。
	ownerID, purchaseID := seedResaleAdapterPurchase(t, store, "return-list-owner")
	// otherPurchaseID 是同用户另一张采购单的主键，用于验证按采购单过滤。
	otherPurchaseID := adapterSeedListedPurchase(t, store, ownerID, "家电", 0)
	// otherID 是另一个用户的主键，用于验证跨用户隔离。
	otherID := seedResaleAdapterUser(t, store, "return-list-other")
	// otherUserPurchaseID 是另一个用户名下的采购单主键；退货行的用户与采购单必须同属一人，
	// 挂到别人的采购单上会造出生产中不可能出现的数据，让隔离断言失去意义。
	otherUserPurchaseID := adapterSeedListedPurchase(t, store, otherID, "数码", 0)

	// oldest 是发生时间最早的一条退货记录。
	oldest := adapterSampleReturnRow(ownerID, purchaseID, 0, "buy_refund", 1700000100)
	// newest 是发生时间最晚的一条退货记录。
	newest := adapterSampleReturnRow(ownerID, purchaseID, 0, "sell_return", 1700000300)
	// sameSecond 是与 newest 同秒写入的记录；同秒必须按主键倒序保证稳定次序。
	sameSecond := adapterSampleReturnRow(ownerID, purchaseID, 0, "buy_refund", 1700000300)
	// otherPurchaseRow 是同用户另一张采购单下的记录，不得混进本采购单。
	otherPurchaseRow := adapterSampleReturnRow(ownerID, otherPurchaseID, 0, "buy_refund", 1700000400)
	// otherUserRow 是另一个用户名下的记录，不得被本用户看到。
	otherUserRow := adapterSampleReturnRow(otherID, otherUserPurchaseID, 0, "buy_refund", 1700000500)

	// oldestID 是发生时间最早那条记录的主键。
	oldestID := adapterSeedReturn(t, store, oldest)
	// sameSecondID 是与 newest 同秒写入的记录主键；同秒按主键倒序返回，因此它必须先写入。
	sameSecondID := adapterSeedReturn(t, store, sameSecond)
	// newestID 是发生时间最晚那条记录的主键；它后写入，因此必须排在 sameSecond 之前。
	newestID := adapterSeedReturn(t, store, newest)
	adapterSeedReturn(t, store, otherPurchaseRow)
	// otherUserReturnID 是另一个用户记录的主键，用于验证跨用户读取被拒。
	otherUserReturnID := adapterSeedReturn(t, store, otherUserRow)
	oldest.ID, newest.ID, sameSecond.ID = oldestID, newestID, sameSecondID

	// repository 是待测适配器。
	repository := NewResaleReturnRepository(store)
	// byPurchase、byPurchaseErr 保存本采购单的退货列表与失败原因。
	byPurchase, byPurchaseErr := repository.ListByPurchase(ctx, ownerID, purchaseID)
	if byPurchaseErr != nil || len(byPurchase) != 3 {
		t.Fatalf("本采购单应返回三条退货记录: %+v err=%v", byPurchase, byPurchaseErr)
	}
	requireResaleReturnEqual(t, byPurchase[0], resaleReturnModel(newest))
	requireResaleReturnEqual(t, byPurchase[1], resaleReturnModel(sameSecond))
	requireResaleReturnEqual(t, byPurchase[2], resaleReturnModel(oldest))

	// byUser、byUserErr 保存归属用户全部退货记录与失败原因；看板按采购单聚合实际损失时使用。
	byUser, byUserErr := repository.ListByUser(ctx, ownerID)
	if byUserErr != nil || len(byUser) != 4 || byUser[0].PurchaseID != otherPurchaseID {
		t.Fatalf("按用户读取应含本用户全部四条且按发生时间倒序: %+v err=%v", byUser, byUserErr)
	}

	// otherByPurchase、otherByPurchaseErr 保存他人按本采购单过滤的结果与失败原因。
	if otherByPurchase, otherByPurchaseErr := repository.ListByPurchase(ctx, otherID, purchaseID); otherByPurchaseErr != nil || len(otherByPurchase) != 0 {
		t.Fatalf("他人不得列出本采购单的退货记录: %+v err=%v", otherByPurchase, otherByPurchaseErr)
	}
	// otherByUser、otherByUserErr 保存他人按用户读取的结果与失败原因；只能看到自己的那一条。
	otherByUser, otherByUserErr := repository.ListByUser(ctx, otherID)
	if otherByUserErr != nil || len(otherByUser) != 1 || otherByUser[0].ID != otherUserReturnID {
		t.Fatalf("他人只能看到自己的退货记录: %+v err=%v", otherByUser, otherByUserErr)
	}
	// _, otherGetErr 保存他人按主键读取的失败原因；必须是不存在而不是成功。
	if _, otherGetErr := repository.Get(ctx, otherID, oldestID); !errors.Is(otherGetErr, resaleapp.ErrReturnNotFound) {
		t.Fatalf("他人按主键读取必须是 ErrReturnNotFound，got err=%v", otherGetErr)
	}
	// got、gotErr 保存归属用户按主键读取的结果与失败原因。
	got, gotErr := repository.Get(ctx, ownerID, newestID)
	if gotErr != nil || got.ID != newestID || got.Kind != "sell_return" || got.ActualLossCents != 1200 {
		t.Fatalf("归属用户按主键读取口径不符: %+v err=%v", got, gotErr)
	}
}

// TestResaleReturnRepositoryEmptyListsAndNotFound 验证没有退货记录时列表返回空切片而不是 nil，
// 单条读取映射为应用层退货记录不存在——未退货是正常状态，不能与读取失败混淆。
func TestResaleReturnRepositoryEmptyListsAndNotFound(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是尚无任何退货记录的用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "return-empty")
	// repository 是待测适配器。
	repository := NewResaleReturnRepository(store)

	// byPurchase、byPurchaseErr 保存空列表与失败原因。
	byPurchase, byPurchaseErr := repository.ListByPurchase(ctx, userID, purchaseID)
	if byPurchaseErr != nil || byPurchase == nil || len(byPurchase) != 0 {
		t.Fatalf("没有记录时按采购单读取必须返回空切片而不是 nil: %v err=%v", byPurchase, byPurchaseErr)
	}
	// byUser、byUserErr 保存按用户读取的空列表与失败原因。
	byUser, byUserErr := repository.ListByUser(ctx, userID)
	if byUserErr != nil || byUser == nil || len(byUser) != 0 {
		t.Fatalf("没有记录时按用户读取必须返回空切片而不是 nil: %v err=%v", byUser, byUserErr)
	}
	// got、gotErr 保存按不存在主键读取的结果与失败原因。
	got, gotErr := repository.Get(ctx, userID, 999)
	if !errors.Is(gotErr, resaleapp.ErrReturnNotFound) || got.ID != 0 {
		t.Fatalf("不存在的退货记录必须是 ErrReturnNotFound，got %+v err=%v", got, gotErr)
	}
}

// TestResaleReturnRepositoryPropagatesDatabaseErrors 验证数据库关闭后错误原样传播，
// 不被映射成「没有退货记录」——否则毛利看板会把读取故障当成零损失。
func TestResaleReturnRepositoryPropagatesDatabaseErrors(t *testing.T) {
	// store、cleanup 是临时库与清理函数；本用例会提前调用 cleanup 关闭数据库。
	store, cleanup := newAdapterTestStore(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是退货记录归属用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "return-closed")
	// returnID 是本用例读取的退货记录主键。
	returnID := adapterSeedReturn(t, store, adapterSampleReturnRow(userID, purchaseID, 0, "buy_refund", 1700000100))
	// repository 是待测适配器。
	repository := NewResaleReturnRepository(store)
	// got、gotErr 保存关闭前的读取结果与失败原因。
	got, gotErr := repository.Get(ctx, userID, returnID)
	if gotErr != nil || got.ID != returnID {
		t.Fatalf("关闭前必须可读: %+v err=%v", got, gotErr)
	}

	// 提前关闭数据库，使后续调用全部命中连接错误。
	cleanup()

	// byPurchase、byPurchaseErr 保存关闭后按采购单读取的结果与失败原因；故障不得吞成空列表。
	if byPurchase, byPurchaseErr := repository.ListByPurchase(ctx, userID, purchaseID); byPurchaseErr == nil || byPurchase != nil {
		t.Fatalf("关闭后 ListByPurchase 应报错，got %+v err=%v", byPurchase, byPurchaseErr)
	}
	// byUser、byUserErr 保存关闭后按用户读取的结果与失败原因。
	if byUser, byUserErr := repository.ListByUser(ctx, userID); byUserErr == nil || byUser != nil {
		t.Fatalf("关闭后 ListByUser 应报错，got %+v err=%v", byUser, byUserErr)
	}
	// closedGot、closedGetErr 保存关闭后按主键读取的结果与失败原因；连接错误不得被误映射成「不存在」。
	closedGot, closedGetErr := repository.Get(ctx, userID, returnID)
	if closedGetErr == nil || errors.Is(closedGetErr, resaleapp.ErrReturnNotFound) || closedGot.ID != 0 {
		t.Fatalf("关闭后 Get 应传播原始错误，got %+v err=%v", closedGot, closedGetErr)
	}
}

// TestMapResaleReturnError 验证错误映射只转换数据库不存在错误（含被包装的），
// 其余错误原样返回：基础设施故障一旦被误判成「不存在」，毛利看板就会把故障当成零损失。
func TestMapResaleReturnError(t *testing.T) {
	// infrastructureErr 是包装后的基础设施错误；映射不得把它判成「不存在」。
	infrastructureErr := fmt.Errorf("读取失败: %w", errors.New("sql: database is closed"))
	// wrappedNotFound 是包装后的数据库不存在错误；errors.Is 必须仍然命中。
	wrappedNotFound := fmt.Errorf("读取失败: %w", db.ErrNotFound)

	// notFound 保存不存在映射的结果。
	notFound := mapResaleReturnError(db.ErrNotFound)
	if !errors.Is(notFound, resaleapp.ErrReturnNotFound) {
		t.Fatalf("退货记录不存在必须映射为 ErrReturnNotFound，got %v", notFound)
	}
	// wrapped 保存包装后不存在映射的结果。
	wrapped := mapResaleReturnError(wrappedNotFound)
	if !errors.Is(wrapped, resaleapp.ErrReturnNotFound) {
		t.Fatalf("包装后的不存在必须仍然映射，got %v", wrapped)
	}
	// propagated 保存基础设施错误映射的结果；必须原样返回。
	propagated := mapResaleReturnError(infrastructureErr)
	if !errors.Is(propagated, infrastructureErr) || errors.Is(propagated, resaleapp.ErrReturnNotFound) {
		t.Fatalf("基础设施错误必须原样返回，got %v", propagated)
	}
}
