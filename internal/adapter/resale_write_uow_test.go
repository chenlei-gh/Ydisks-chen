package adapter

import (
	"context"
	"errors"
	"fmt"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// TestResaleWriteUnitOfWorkRejectsUninitializedUnit 验证未装配、空指针与空工作函数都被明确拒绝，
// 不允许静默成功，也不允许在依赖缺失时开启事务或执行回调。
func TestResaleWriteUnitOfWorkRejectsUninitializedUnit(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// called 记录工作函数是否被执行；未初始化路径绝不允许执行回调。
	called := false
	// work 是本测试共用的工作函数；它被调用即表示守卫失效。
	work := func(resaleapp.ResaleWriter) error {
		called = true
		return nil
	}
	// cases 是「名称、事务实例」组合，覆盖空指针、空 store 与缺失表入口三种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// unit 是待测事务实例。
		unit *ResaleWriteUnitOfWork
	}{
		{name: "空指针事务", unit: nil},
		{name: "空 store", unit: NewResaleWriteUnitOfWork(nil)},
		{name: "store 缺少表入口", unit: NewResaleWriteUnitOfWork(&db.Store{})},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// txErr 保存调用 WithTransaction 的返回值；必须报错且不执行回调。
			if txErr := testCase.unit.WithTransaction(ctx, work); txErr == nil {
				t.Fatal("未初始化的事务必须返回错误")
			}
		})
	}
	if called {
		t.Fatal("未初始化路径不得执行工作函数")
	}

	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// unit 是已装配的事务实例。
	unit := NewResaleWriteUnitOfWork(store)
	// nilWorkErr 保存工作函数为 nil 时的返回值。
	nilWorkErr := unit.WithTransaction(ctx, nil)
	if nilWorkErr == nil {
		t.Fatal("工作函数为 nil 时必须返回错误")
	}
	if called {
		t.Fatal("工作函数为 nil 时不得执行任何回调")
	}
}

// TestResaleWriteUnitOfWorkCommitsAtomically 验证应用层只看到 ResaleWriter 窄接口，
// 且销售单、退货记录与采购单状态三件事在同一事务里提交：提交后全部可见且取值与写入一致。
func TestResaleWriteUnitOfWorkCommitsAtomically(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是本次事务内的归属用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "uow-commit")
	// sale 是本次事务写入的销售单。
	sale := adapterSampleSale(userID, purchaseID, "uow-order-commit", 1700000100)
	// record 是本次事务写入的卖出退货记录；sale_id 在提交前按事务内主键对齐。
	record := adapterSampleReturn(userID, purchaseID, 0, "sell_return", 1700000200)
	// saleID、returnID 保存事务内拿到的主键，供提交后核对。
	var saleID, returnID int64

	// txErr 保存整段事务的错误；成功时三件事必须一起可见。
	txErr := NewResaleWriteUnitOfWork(store).WithTransaction(ctx, func(writer resaleapp.ResaleWriter) error {
		// createdSaleID、createErr 保存事务内销售单主键与写入失败原因。
		createdSaleID, createErr := writer.CreateSale(ctx, sale)
		if createErr != nil {
			return createErr
		}
		// returnRecord 是指向事务内销售单的退货记录。
		returnRecord := record
		returnRecord.SaleID = createdSaleID
		// createdReturnID、returnErr 保存事务内退货记录主键与写入失败原因。
		createdReturnID, returnErr := writer.CreateReturn(ctx, returnRecord)
		if returnErr != nil {
			return returnErr
		}
		// markErr 保存标记销售单已退货的失败原因。
		if markErr := writer.MarkSaleReturned(ctx, userID, purchaseID, createdSaleID, 1700000300); markErr != nil {
			return markErr
		}
		// statusErr 保存改采购单状态的失败原因。
		if statusErr := writer.UpdatePurchaseStatus(ctx, userID, purchaseID, "returned", 1700000300); statusErr != nil {
			return statusErr
		}
		saleID, returnID = createdSaleID, createdReturnID
		return nil
	})
	if txErr != nil {
		t.Fatalf("事务提交: %v", txErr)
	}

	// gotSale、gotSaleErr 保存提交后读回的销售单与失败原因；退货标记与更新时间必须落地。
	gotSale, gotSaleErr := NewResaleSaleRepository(store).Get(ctx, userID, saleID)
	if gotSaleErr != nil {
		t.Fatalf("提交后读取销售单: %v", gotSaleErr)
	}
	if !gotSale.Returned || gotSale.UpdatedAtUnix != 1700000300 || gotSale.AmountCents != sale.AmountCents ||
		gotSale.SoldAtUnix != sale.SoldAtUnix || gotSale.OrderID != sale.OrderID {
		t.Fatalf("提交后销售单状态不符: %+v", gotSale)
	}
	// gotReturn、gotReturnErr 保存提交后退货记录的读回结果与失败原因。
	gotReturn, gotReturnErr := NewResaleReturnRepository(store).Get(ctx, userID, returnID)
	if gotReturnErr != nil {
		t.Fatalf("提交后读取退货记录: %v", gotReturnErr)
	}
	if gotReturn.SaleID != saleID || gotReturn.Kind != "sell_return" || gotReturn.ActualLossCents != record.ActualLossCents {
		t.Fatalf("提交后退货记录不符: %+v", gotReturn)
	}
	// gotPurchase、gotPurchaseErr 保存提交后采购单的读回结果与失败原因；只改状态与更新时间。
	gotPurchase, gotPurchaseErr := NewResaleRepository(store).Get(ctx, userID, purchaseID)
	if gotPurchaseErr != nil {
		t.Fatalf("提交后读取采购单: %v", gotPurchaseErr)
	}
	if gotPurchase.Status != "returned" || gotPurchase.UpdatedAtUnix != 1700000300 {
		t.Fatalf("提交后采购单状态不符: %+v", gotPurchase)
	}
}

// TestResaleWriteUnitOfWorkRollsBackOnWorkError 验证工作函数返回错误时全部写入原子回滚：
// 不得留下销售单、不得留下退货记录、不得改掉采购单状态，也不得把事务开始前已提交的退货位改掉。
func TestResaleWriteUnitOfWorkRollsBackOnWorkError(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是本次事务内的归属用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "uow-rollback")
	// existingSaleID 是事务开始前就已提交的销售单主键；回滚不得误伤它。
	existingSaleID := adapterSeedSale(t, store, adapterSampleSaleRow(userID, purchaseID, "uow-order-existing", 1700000050))
	// workErr 是工作函数最后返回的错误，用于强制整段事务回滚。
	workErr := errors.New("模拟业务校验失败")

	// txErr 保存 WithTransaction 的返回值；它必须把 workErr 原样传回给调用方。
	txErr := NewResaleWriteUnitOfWork(store).WithTransaction(ctx, func(writer resaleapp.ResaleWriter) error {
		// _, createErr 保存事务内写入销售单的失败原因。
		if _, createErr := writer.CreateSale(ctx, adapterSampleSale(userID, purchaseID, "uow-order-rolled", 1700000100)); createErr != nil {
			return createErr
		}
		// _, returnErr 保存事务内写入退货记录的失败原因。
		if _, returnErr := writer.CreateReturn(ctx, adapterSampleReturn(userID, purchaseID, existingSaleID, "sell_return", 1700000200)); returnErr != nil {
			return returnErr
		}
		// markErr 保存事务内标记历史销售单已退货的失败原因；回滚后该标记必须消失。
		if markErr := writer.MarkSaleReturned(ctx, userID, purchaseID, existingSaleID, 1700000300); markErr != nil {
			return markErr
		}
		// statusErr 保存事务内改采购单状态的失败原因。
		if statusErr := writer.UpdatePurchaseStatus(ctx, userID, purchaseID, "sold", 1700000300); statusErr != nil {
			return statusErr
		}
		return workErr
	})
	if !errors.Is(txErr, workErr) {
		t.Fatalf("工作函数错误必须原样返回: %v", txErr)
	}

	// saleRepository 是提交后核对销售单用的读取适配器。
	saleRepository := NewResaleSaleRepository(store)
	// returnRepository 是提交后核对退货记录用的读取适配器。
	returnRepository := NewResaleReturnRepository(store)
	// sales、salesErr 保存回滚后的销售单列表与失败原因；只应剩事务外那一条。
	sales, salesErr := saleRepository.List(ctx, userID)
	if salesErr != nil || len(sales) != 1 || sales[0].ID != existingSaleID {
		t.Fatalf("回滚后不得留下事务内销售单: %+v err=%v", sales, salesErr)
	}
	// existingSale、existingSaleErr 保存事务外销售单的读回结果与失败原因；退货标记与更新时间必须保持原样。
	existingSale, existingSaleErr := saleRepository.Get(ctx, userID, existingSaleID)
	if existingSaleErr != nil {
		t.Fatalf("读取事务外销售单: %v", existingSaleErr)
	}
	if existingSale.Returned || existingSale.UpdatedAtUnix != 1700000052 {
		t.Fatalf("回滚不得改写事务外销售单: %+v", existingSale)
	}
	// records、recordsErr 保存回滚后的退货记录列表与失败原因；必须为空。
	records, recordsErr := returnRepository.ListByUser(ctx, userID)
	if recordsErr != nil || len(records) != 0 {
		t.Fatalf("回滚后不得留下退货记录: %+v err=%v", records, recordsErr)
	}
	// purchase、purchaseErr 保存回滚后的采购单读回结果与失败原因；状态与更新时间必须保持写入前原样。
	purchase, purchaseErr := NewResaleRepository(store).Get(ctx, userID, purchaseID)
	if purchaseErr != nil {
		t.Fatalf("读取采购单: %v", purchaseErr)
	}
	if purchase.Status != "pending_inspect" || purchase.UpdatedAtUnix != 1700000200 {
		t.Fatalf("回滚后采购单状态必须不变: %+v", purchase)
	}
}

// TestResaleWriteUnitOfWorkMapsDuplicateOrderToConflict 验证同一订单重复登记被映射为应用层冲突，
// 且整段事务回滚：不得留下半条销售单，也不得改掉采购单状态。
func TestResaleWriteUnitOfWorkMapsDuplicateOrderToConflict(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是本次事务内的归属用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "uow-duplicate")
	// existingSaleID 是事务外预先登记同一订单的销售单主键。
	existingSaleID := adapterSeedSale(t, store, adapterSampleSaleRow(userID, purchaseID, "uow-order-dup", 1700000050))

	// txErr 保存 WithTransaction 的返回值；事务内冲突必须以应用层冲突错误传回。
	txErr := NewResaleWriteUnitOfWork(store).WithTransaction(ctx, func(writer resaleapp.ResaleWriter) error {
		// createdID、createErr 保存事务内重复登记的主键与失败原因；工作函数必须把它继续向上返回。
		createdID, createErr := writer.CreateSale(ctx, adapterSampleSale(userID, purchaseID, "uow-order-dup", 1700000100))
		if createErr != nil {
			if createdID != 0 {
				t.Fatalf("冲突时不得返回主键: %d", createdID)
			}
			return createErr
		}
		// statusErr 保存事务内改采购单状态的失败原因。
		return writer.UpdatePurchaseStatus(ctx, userID, purchaseID, "sold", 1700000300)
	})
	if !errors.Is(txErr, resaleapp.ErrSaleAlreadyExists) {
		t.Fatalf("事务内重复登记必须是 ErrSaleAlreadyExists: %v", txErr)
	}

	// sales、salesErr 保存回滚后的销售单列表与失败原因；只应剩事务外那一条且成交时间不被改写。
	sales, salesErr := NewResaleSaleRepository(store).List(ctx, userID)
	if salesErr != nil || len(sales) != 1 || sales[0].ID != existingSaleID || sales[0].SoldAtUnix != 1700000050 {
		t.Fatalf("冲突回滚后不得留下半条销售单: %+v err=%v", sales, salesErr)
	}
	// purchase、purchaseErr 保存回滚后的采购单读回结果与失败原因；状态必须保持写入前原样。
	purchase, purchaseErr := NewResaleRepository(store).Get(ctx, userID, purchaseID)
	if purchaseErr != nil {
		t.Fatalf("读取采购单: %v", purchaseErr)
	}
	if purchase.Status != "pending_inspect" {
		t.Fatalf("冲突回滚后采购单状态必须不变: %+v", purchase)
	}
}

// TestResaleWriteUnitOfWorkConditionalWritesReportNotFound 验证两个条件写入在命中 0 行时都被映射为
// 对应端口语义的应用层不存在错误，不允许静默成功：跨用户、错采购单与不存在的记录都必须被识别出来。
func TestResaleWriteUnitOfWorkConditionalWritesReportNotFound(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、purchaseID 是归属用户与采购单。
	ownerID, purchaseID := seedResaleAdapterPurchase(t, store, "uow-cond-owner")
	// otherID 是另一个用户的主键，用于验证跨用户隔离。
	otherID := seedResaleAdapterUser(t, store, "uow-cond-other")
	// otherPurchaseID 是另一个用户名下的采购单主键。
	otherPurchaseID := adapterSeedListedPurchase(t, store, otherID, "数码", 0)
	// saleID 是归属用户的一条销售单主键。
	saleID := adapterSeedSale(t, store, adapterSampleSaleRow(ownerID, purchaseID, "uow-order-cond", 1700000100))
	// unit 是待测事务实例。
	unit := NewResaleWriteUnitOfWork(store)

	// cases 是「名称、归属用户、采购单主键、销售单主键」组合，覆盖三种必须被判为不存在的情形。
	cases := []struct {
		// name 是子测试名称。
		name string
		// userID 是条件写入使用的归属用户。
		userID int64
		// purchaseID 是条件写入使用的采购单主键。
		purchaseID int64
		// saleID 是条件写入使用的销售单主键。
		saleID int64
	}{
		{name: "跨用户标记退货", userID: otherID, purchaseID: purchaseID, saleID: saleID},
		{name: "错采购单标记退货", userID: ownerID, purchaseID: otherPurchaseID, saleID: saleID},
		{name: "不存在的销售单", userID: ownerID, purchaseID: purchaseID, saleID: saleID + 999},
	}
	// testCase 是当前遍历的条件写入组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// txErr 保存该组合下标记退货的返回值；命中 0 行必须转成销售单不存在。
			txErr := unit.WithTransaction(ctx, func(writer resaleapp.ResaleWriter) error {
				return writer.MarkSaleReturned(ctx, testCase.userID, testCase.purchaseID, testCase.saleID, 1700000300)
			})
			if !errors.Is(txErr, resaleapp.ErrSaleNotFound) {
				t.Fatalf("命中 0 行必须返回 ErrSaleNotFound，got err=%v", txErr)
			}
		})
	}

	// absentPurchaseErr 保存按不存在的采购单改状态的返回值；必须转成采购单不存在。
	absentPurchaseErr := unit.WithTransaction(ctx, func(writer resaleapp.ResaleWriter) error {
		return writer.UpdatePurchaseStatus(ctx, ownerID, purchaseID+999, "sold", 1700000300)
	})
	if !errors.Is(absentPurchaseErr, resaleapp.ErrPurchaseNotFound) {
		t.Fatalf("不存在的采购单必须是 ErrPurchaseNotFound，got err=%v", absentPurchaseErr)
	}
	// crossUserPurchaseErr 保存跨用户改采购单状态的返回值；必须转成采购单不存在而不是静默成功。
	crossUserPurchaseErr := unit.WithTransaction(ctx, func(writer resaleapp.ResaleWriter) error {
		return writer.UpdatePurchaseStatus(ctx, otherID, purchaseID, "sold", 1700000300)
	})
	if !errors.Is(crossUserPurchaseErr, resaleapp.ErrPurchaseNotFound) {
		t.Fatalf("跨用户改状态必须是 ErrPurchaseNotFound，got err=%v", crossUserPurchaseErr)
	}

	// unchangedSale、unchangedSaleErr 保存全部失败写入后读回的销售单与失败原因；失败路径不得改写任何事实。
	unchangedSale, unchangedSaleErr := NewResaleSaleRepository(store).Get(ctx, ownerID, saleID)
	if unchangedSaleErr != nil || unchangedSale.Returned || unchangedSale.UpdatedAtUnix != 1700000102 {
		t.Fatalf("失败的条件写入不得改写销售单: %+v err=%v", unchangedSale, unchangedSaleErr)
	}
}

// TestResaleWriteUnitOfWorkPropagatesClosedDatabase 验证数据库关闭后 WithTransaction 原样传播连接错误且不执行回调；
// 零值事务写入器的初始化错误也不得被误映射成「不存在」或「订单已登记」等业务状态。
func TestResaleWriteUnitOfWorkPropagatesClosedDatabase(t *testing.T) {
	// store、cleanup 是临时库与清理函数；本用例会提前调用 cleanup 关闭数据库。
	store, cleanup := newAdapterTestStore(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是归属用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "uow-closed")
	// saleID 是本用例读取的销售单主键。
	saleID := adapterSeedSale(t, store, adapterSampleSaleRow(userID, purchaseID, "uow-order-closed", 1700000100))
	// unit 是待测事务实例。
	unit := NewResaleWriteUnitOfWork(store)

	// 提前关闭数据库，使后续调用全部命中连接错误。
	cleanup()

	// beginErr 保存开启事务的返回值；连接失败必须原样返回，不得执行回调。
	beginErr := unit.WithTransaction(ctx, func(resaleapp.ResaleWriter) error {
		t.Fatal("连接失败时不得执行工作函数")
		return nil
	})
	if beginErr == nil || errors.Is(beginErr, resaleapp.ErrSaleNotFound) || errors.Is(beginErr, resaleapp.ErrSaleAlreadyExists) {
		t.Fatalf("连接失败必须原样返回: %v", beginErr)
	}

	// zeroWriter 是未持有事务的零值写入器；四个窄写入方法都必须拒绝且不得被误映射成业务状态。
	zeroWriter := resaleTransactionWriter{}
	// _, saleErr 保存零值写入器写入销售单的返回值。
	if _, saleErr := zeroWriter.CreateSale(ctx, adapterSampleSale(userID, purchaseID, "uow-order-zero", 1)); saleErr == nil ||
		errors.Is(saleErr, resaleapp.ErrSaleNotFound) || errors.Is(saleErr, resaleapp.ErrSaleAlreadyExists) {
		t.Fatalf("零值事务写入销售单必须返回真实错误: %v", saleErr)
	}
	// markErr 保存零值写入器标记退货的返回值；不得被误映射成销售单不存在。
	if markErr := zeroWriter.MarkSaleReturned(ctx, userID, purchaseID, saleID, 1700000300); markErr == nil ||
		errors.Is(markErr, resaleapp.ErrSaleNotFound) {
		t.Fatalf("零值事务标记退货必须返回真实错误: %v", markErr)
	}
	// statusErr 保存零值写入器改采购单状态的返回值；不得被误映射成采购单不存在。
	if statusErr := zeroWriter.UpdatePurchaseStatus(ctx, userID, purchaseID, "sold", 1700000300); statusErr == nil ||
		errors.Is(statusErr, resaleapp.ErrPurchaseNotFound) {
		t.Fatalf("零值事务改采购单状态必须返回真实错误: %v", statusErr)
	}
	// _, returnErr 保存零值写入器写入退货记录的返回值；本方法不做任何映射，必须原样返回。
	if _, returnErr := zeroWriter.CreateReturn(ctx, adapterSampleReturn(userID, purchaseID, 0, "buy_refund", 1)); returnErr == nil {
		t.Fatal("零值事务写入退货记录必须报错")
	}
}

// TestResaleWriteUnitOfWorkMissingTablesSurfaceRealErrors 验证表不可用时事务内写入返回真实错误，
// 不被映射成「销售单不存在」「采购单不存在」或「订单已登记」——
// 条件写入命中 0 行才是「不存在」，表缺失是基础设施故障，两者必须能被上层区分。
func TestResaleWriteUnitOfWorkMissingTablesSurfaceRealErrors(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是归属用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "uow-missing-table")
	// saleID 是删除表之前预先写入的销售单主键。
	saleID := adapterSeedSale(t, store, adapterSampleSaleRow(userID, purchaseID, "uow-order-missing", 1700000100))
	// unit 是待测事务实例。
	unit := NewResaleWriteUnitOfWork(store)
	// _, dropSalesErr 保存删除销售单表以注入故障的数据库错误。
	if _, dropSalesErr := store.DB.ExecContext(ctx, `DROP TABLE resale_sales`); dropSalesErr != nil {
		t.Fatalf("注入销售单表缺失失败: %v", dropSalesErr)
	}

	// txErr 保存整段事务的返回值；表缺失必须以真实错误传回而不是被映射成业务状态。
	txErr := unit.WithTransaction(ctx, func(writer resaleapp.ResaleWriter) error {
		// _, createErr 保存事务内写入销售单的失败原因。
		createdID, createErr := writer.CreateSale(ctx, adapterSampleSale(userID, purchaseID, "uow-order-new", 1700000200))
		if createErr == nil || createdID != 0 {
			t.Fatalf("销售单表缺失时写入必须报错且不返回主键: id=%d err=%v", createdID, createErr)
		}
		if errors.Is(createErr, resaleapp.ErrSaleNotFound) || errors.Is(createErr, resaleapp.ErrSaleAlreadyExists) {
			t.Fatalf("表缺失不得被误映射成业务状态: %v", createErr)
		}
		// markErr 保存事务内标记退货的失败原因；表缺失必须与「命中 0 行」区分开。
		markErr := writer.MarkSaleReturned(ctx, userID, purchaseID, saleID, 1700000300)
		if markErr == nil || errors.Is(markErr, resaleapp.ErrSaleNotFound) {
			t.Fatalf("表缺失时标记退货必须返回真实错误: %v", markErr)
		}
		return createErr
	})
	if txErr == nil || errors.Is(txErr, resaleapp.ErrSaleNotFound) || errors.Is(txErr, resaleapp.ErrSaleAlreadyExists) {
		t.Fatalf("表缺失必须以真实错误结束事务: %v", txErr)
	}

	// _, dropReturnsErr 保存删除退货表以注入故障的数据库错误。
	if _, dropReturnsErr := store.DB.ExecContext(ctx, `DROP TABLE resale_returns`); dropReturnsErr != nil {
		t.Fatalf("注入退货表缺失失败: %v", dropReturnsErr)
	}
	// returnTxErr 保存退货表缺失时事务的返回值；写入退货记录不做任何映射，必须原样返回。
	returnTxErr := unit.WithTransaction(ctx, func(writer resaleapp.ResaleWriter) error {
		// _, returnErr 保存事务内写入退货记录的失败原因。
		if _, returnErr := writer.CreateReturn(ctx, adapterSampleReturn(userID, purchaseID, 0, "buy_refund", 1700000200)); returnErr == nil {
			t.Fatal("退货表缺失时写入必须报错")
		}
		return nil
	})
	if returnTxErr != nil {
		t.Fatalf("退货表缺失时工作函数返回 nil，事务本身应提交: %v", returnTxErr)
	}
}

// TestMapResaleWriteError 验证写入错误映射只转换数据库不存在与唯一冲突两类可识别业务状态（含被包装的），
// 其余错误原样返回：基础设施故障一旦被误判成「不存在」或「已登记」，上层就会重新登记或把故障当冲突提示。
func TestMapResaleWriteError(t *testing.T) {
	// infrastructureErr 是包装后的基础设施错误；映射不得把它判成不存在或冲突。
	infrastructureErr := fmt.Errorf("写入失败: %w", errors.New("sql: database is closed"))
	// wrappedNotFound 是包装后的数据库不存在错误；errors.Is 必须仍然命中。
	wrappedNotFound := fmt.Errorf("写入失败: %w", db.ErrNotFound)
	// wrappedAlreadyExists 是包装后的唯一冲突错误。
	wrappedAlreadyExists := fmt.Errorf("写入失败: %w", db.ErrAlreadyExists)

	// saleNotFound 保存销售单不存在映射的结果。
	saleNotFound := mapResaleWriteError(db.ErrNotFound, resaleapp.ErrSaleNotFound)
	if !errors.Is(saleNotFound, resaleapp.ErrSaleNotFound) {
		t.Fatalf("销售单不存在必须映射为 ErrSaleNotFound，got %v", saleNotFound)
	}
	// purchaseNotFound 保存采购单不存在映射的结果；notFound 参数决定各自的端口语义。
	purchaseNotFound := mapResaleWriteError(db.ErrNotFound, resaleapp.ErrPurchaseNotFound)
	if !errors.Is(purchaseNotFound, resaleapp.ErrPurchaseNotFound) {
		t.Fatalf("采购单不存在必须映射为 ErrPurchaseNotFound，got %v", purchaseNotFound)
	}
	// wrappedSaleNotFound 保存包装后不存在映射的结果。
	wrappedSaleNotFound := mapResaleWriteError(wrappedNotFound, resaleapp.ErrSaleNotFound)
	if !errors.Is(wrappedSaleNotFound, resaleapp.ErrSaleNotFound) {
		t.Fatalf("包装后的不存在必须仍然映射，got %v", wrappedSaleNotFound)
	}
	// alreadyExists 保存唯一冲突映射的结果；只可能来自销售单的订单标识唯一索引。
	alreadyExists := mapResaleWriteError(db.ErrAlreadyExists, resaleapp.ErrSaleNotFound)
	if !errors.Is(alreadyExists, resaleapp.ErrSaleAlreadyExists) {
		t.Fatalf("唯一冲突必须映射为 ErrSaleAlreadyExists，got %v", alreadyExists)
	}
	// wrappedExists 保存包装后唯一冲突映射的结果；即使 notFound 参数是采购单哨兵也必须映射为冲突。
	wrappedExists := mapResaleWriteError(wrappedAlreadyExists, resaleapp.ErrPurchaseNotFound)
	if !errors.Is(wrappedExists, resaleapp.ErrSaleAlreadyExists) {
		t.Fatalf("包装后的唯一冲突必须仍然映射，got %v", wrappedExists)
	}
	// propagated 保存基础设施错误映射的结果；必须原样返回而不是判成不存在或冲突。
	propagated := mapResaleWriteError(infrastructureErr, resaleapp.ErrSaleNotFound)
	if !errors.Is(propagated, infrastructureErr) || errors.Is(propagated, resaleapp.ErrSaleNotFound) ||
		errors.Is(propagated, resaleapp.ErrSaleAlreadyExists) {
		t.Fatalf("基础设施错误必须原样返回，got %v", propagated)
	}
}
