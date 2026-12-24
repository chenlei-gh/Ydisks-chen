package db

import (
	"context"
	"errors"
	"testing"
)

// TestResaleWriteUnitOfWorkCommitsAtomically 验证销售单、退货记录与采购单状态三件事在同一事务里提交：
// 提交后销售单与退货记录都可读，采购单状态按写入值落地。
func TestResaleWriteUnitOfWorkCommitsAtomically(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是本次事务内的归属用户。
	userID := seedResaleUser(t, s, "uow-commit")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// sale 是本次事务写入的销售单。
	sale := sampleResaleSale(userID, purchaseID, "uow-order-1", 1700000100)
	// record 是本次事务写入的卖出退货记录，指向刚写入的销售单。
	record := sampleResaleReturn(userID, purchaseID, 0, "sell_return", 1700000200)
	// saleID、returnID 保存事务内拿到的主键，供提交后核对。
	var saleID, returnID int64

	// txErr 保存整段事务的错误；成功时三件事必须一起可见。
	txErr := s.ResaleWrites.WithTransaction(ctx, func(transaction *ResaleWriteTransaction) error {
		// createdSaleID、createErr 保存事务内销售单主键与写入失败原因。
		createdSaleID, createErr := transaction.CreateSale(ctx, sale)
		if createErr != nil {
			return createErr
		}
		// returnRecord 是指向事务内销售单的退货记录；sale_id 在提交前先按主键对齐。
		returnRecord := record
		returnRecord.SaleID = createdSaleID
		// createdReturnID、returnErr 保存事务内退货记录主键与写入失败原因。
		createdReturnID, returnErr := transaction.CreateReturn(ctx, returnRecord)
		if returnErr != nil {
			return returnErr
		}
		// markErr 保存标记销售单已退货的失败原因。
		if markErr := transaction.MarkSaleReturned(ctx, userID, purchaseID, createdSaleID, 1700000300); markErr != nil {
			return markErr
		}
		// statusErr 保存改采购单状态的失败原因。
		if statusErr := transaction.UpdatePurchaseStatus(ctx, userID, purchaseID, "returned", 1700000300); statusErr != nil {
			return statusErr
		}
		saleID, returnID = createdSaleID, createdReturnID
		return nil
	})
	if txErr != nil {
		t.Fatalf("事务提交: %v", txErr)
	}

	// gotSale、gotSaleErr 保存提交后读回的销售单与失败原因；退货标记与更新时间必须落地。
	gotSale, gotSaleErr := s.ResaleSales.Get(ctx, userID, saleID)
	if gotSaleErr != nil {
		t.Fatalf("提交后读取销售单: %v", gotSaleErr)
	}
	if !gotSale.Returned || gotSale.UpdatedAtUnix != 1700000300 || gotSale.AmountCents != sale.AmountCents ||
		gotSale.SoldAtUnix != sale.SoldAtUnix {
		t.Fatalf("提交后销售单状态不符: %+v", *gotSale)
	}
	// gotReturn、gotReturnErr 保存提交后读回的退货记录与失败原因。
	gotReturn, gotReturnErr := s.ResaleReturns.Get(ctx, userID, returnID)
	if gotReturnErr != nil {
		t.Fatalf("提交后读取退货记录: %v", gotReturnErr)
	}
	if gotReturn.SaleID != saleID || gotReturn.Kind != "sell_return" || gotReturn.RefundCents != record.RefundCents {
		t.Fatalf("提交后退货记录不符: %+v", *gotReturn)
	}
	// gotPurchase、gotPurchaseErr 保存提交后读回的采购单与失败原因。
	gotPurchase, gotPurchaseErr := s.ResalePurchases.Get(ctx, userID, purchaseID)
	if gotPurchaseErr != nil {
		t.Fatalf("提交后读取采购单: %v", gotPurchaseErr)
	}
	if gotPurchase.Status != "returned" || gotPurchase.UpdatedAtUnix != 1700000300 {
		t.Fatalf("提交后采购单状态不符: %+v", *gotPurchase)
	}
}

// TestResaleWriteUnitOfWorkRollsBackOnWorkError 验证工作函数返回错误时全部写入一起回滚：
// 不得留下销售单、不得留下退货记录、不得改掉采购单状态，也不得把已标记的退货位改掉。
func TestResaleWriteUnitOfWorkRollsBackOnWorkError(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是本次事务内的归属用户。
	userID := seedResaleUser(t, s, "uow-rollback")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// existingSaleID、existingSaleErr 保存事务外预先写入的销售单主键与写入失败原因；
	// 它用于验证回滚不会误伤事务开始前就已提交的历史事实。
	existingSaleID, existingSaleErr := s.ResaleSales.Create(ctx, sampleResaleSale(userID, purchaseID, "uow-order-existing", 1700000050))
	if existingSaleErr != nil {
		t.Fatalf("写入事务外销售单: %v", existingSaleErr)
	}
	// workErr 是工作函数最后返回的错误，用于强制整段事务回滚。
	workErr := errors.New("模拟业务校验失败")

	// txErr 保存 WithTransaction 的返回值；它必须把 workErr 原样传回给调用方。
	txErr := s.ResaleWrites.WithTransaction(ctx, func(transaction *ResaleWriteTransaction) error {
		// _, createErr 保存事务内写入销售单的失败原因。
		if _, createErr := transaction.CreateSale(ctx, sampleResaleSale(userID, purchaseID, "uow-order-rolled", 1700000100)); createErr != nil {
			return createErr
		}
		// _, returnErr 保存事务内写入退货记录的失败原因。
		if _, returnErr := transaction.CreateReturn(ctx, sampleResaleReturn(userID, purchaseID, existingSaleID, "sell_return", 1700000200)); returnErr != nil {
			return returnErr
		}
		// markErr 保存事务内标记历史销售单已退货的失败原因；回滚后该标记必须消失。
		if markErr := transaction.MarkSaleReturned(ctx, userID, purchaseID, existingSaleID, 1700000300); markErr != nil {
			return markErr
		}
		// statusErr 保存事务内改采购单状态的失败原因。
		if statusErr := transaction.UpdatePurchaseStatus(ctx, userID, purchaseID, "sold", 1700000300); statusErr != nil {
			return statusErr
		}
		return workErr
	})
	if !errors.Is(txErr, workErr) {
		t.Fatalf("工作函数错误必须原样返回: %v", txErr)
	}

	// sales、salesErr 保存回滚后的销售单列表与失败原因；只应剩事务外那一条。
	sales, salesErr := s.ResaleSales.List(ctx, userID)
	if salesErr != nil || len(sales) != 1 || sales[0].ID != existingSaleID {
		t.Fatalf("回滚后不得留下事务内销售单: %+v err=%v", sales, salesErr)
	}
	// existingSale、existingSaleErr 保存事务外销售单的读回结果与失败原因；退货标记与更新时间必须保持原样。
	existingSale, existingSaleErr := s.ResaleSales.Get(ctx, userID, existingSaleID)
	if existingSaleErr != nil {
		t.Fatalf("读取事务外销售单: %v", existingSaleErr)
	}
	if existingSale.Returned || existingSale.UpdatedAtUnix != 1700000052 {
		t.Fatalf("回滚不得改写事务外销售单: %+v", *existingSale)
	}
	// returns、returnsErr 保存回滚后的退货记录列表与失败原因；必须为空。
	returns, returnsErr := s.ResaleReturns.ListByUser(ctx, userID)
	if returnsErr != nil || len(returns) != 0 {
		t.Fatalf("回滚后不得留下退货记录: %+v err=%v", returns, returnsErr)
	}
	// purchase、purchaseErr 保存回滚后的采购单读回结果与失败原因；状态与更新时间必须保持写入前原样。
	purchase, purchaseErr := s.ResalePurchases.Get(ctx, userID, purchaseID)
	if purchaseErr != nil {
		t.Fatalf("读取采购单: %v", purchaseErr)
	}
	if purchase.Status != "pending_inspect" || purchase.UpdatedAtUnix != 1700000200 {
		t.Fatalf("回滚后采购单状态必须不变: %+v", *purchase)
	}
}

// TestResaleWriteUnitOfWorkRollsBackOnDuplicateOrder 验证事务内重复登记同一订单时，
// 唯一索引冲突必须让整段事务回滚：不得留下半条销售单，也不得改掉采购单状态。
func TestResaleWriteUnitOfWorkRollsBackOnDuplicateOrder(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是本次事务内的归属用户。
	userID := seedResaleUser(t, s, "uow-duplicate")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// _, existingErr 保存事务外预先登记同一订单的失败原因。
	if _, existingErr := s.ResaleSales.Create(ctx, sampleResaleSale(userID, purchaseID, "uow-order-dup", 1700000050)); existingErr != nil {
		t.Fatalf("写入事务外销售单: %v", existingErr)
	}

	// txErr 保存 WithTransaction 的返回值；事务内冲突必须以 ErrAlreadyExists 传回。
	txErr := s.ResaleWrites.WithTransaction(ctx, func(transaction *ResaleWriteTransaction) error {
		// _, createErr 保存事务内重复登记的失败原因；工作函数必须把它继续向上返回。
		if _, createErr := transaction.CreateSale(ctx, sampleResaleSale(userID, purchaseID, "uow-order-dup", 1700000100)); createErr != nil {
			return createErr
		}
		// statusErr 保存事务内改采购单状态的失败原因。
		return transaction.UpdatePurchaseStatus(ctx, userID, purchaseID, "sold", 1700000300)
	})
	if !errors.Is(txErr, ErrAlreadyExists) {
		t.Fatalf("事务内重复登记必须返回 ErrAlreadyExists: %v", txErr)
	}

	// sales、salesErr 保存回滚后的销售单列表与失败原因；只应剩事务外那一条且成交时间不被改写。
	sales, salesErr := s.ResaleSales.List(ctx, userID)
	if salesErr != nil || len(sales) != 1 || sales[0].OrderID != "uow-order-dup" || sales[0].SoldAtUnix != 1700000050 {
		t.Fatalf("冲突回滚后不得留下半条销售单: %+v err=%v", sales, salesErr)
	}
	// purchase、purchaseErr 保存回滚后的采购单读回结果与失败原因；状态必须保持写入前原样。
	purchase, purchaseErr := s.ResalePurchases.Get(ctx, userID, purchaseID)
	if purchaseErr != nil {
		t.Fatalf("读取采购单: %v", purchaseErr)
	}
	if purchase.Status != "pending_inspect" {
		t.Fatalf("冲突回滚后采购单状态必须不变: %+v", *purchase)
	}
}

// TestResaleWriteUnitOfWorkRejectsUninitializedUnit 验证未初始化的写入事务与缺失的工作函数都被明确拒绝，
// 不允许静默成功，也不允许在依赖缺失时开启事务。
func TestResaleWriteUnitOfWorkRejectsUninitializedUnit(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// work 是本测试共用的空工作函数；它不该被任何未初始化的事务执行。
	work := func(*ResaleWriteTransaction) error { return nil }

	// nilUnit 是调用方漏传实例时的情形。
	var nilUnit *ResaleWriteUnitOfWork
	// nilUnitErr 保存在空实例上调用 WithTransaction 的返回值。
	nilUnitErr := nilUnit.WithTransaction(ctx, work)
	if nilUnitErr == nil {
		t.Fatal("空实例必须返回初始化错误")
	}
	// missingDependencies 保存每种依赖单独缺失时构造的写入事务。
	missingDependencies := map[string]*ResaleWriteUnitOfWork{
		"database":  newResaleWriteUnitOfWork(nil, s.ResaleSales, s.ResaleReturns, s.ResalePurchases),
		"sales":     newResaleWriteUnitOfWork(s.DB, nil, s.ResaleReturns, s.ResalePurchases),
		"returns":   newResaleWriteUnitOfWork(s.DB, s.ResaleSales, nil, s.ResalePurchases),
		"purchases": newResaleWriteUnitOfWork(s.DB, s.ResaleSales, s.ResaleReturns, nil),
	}
	// name、unit 是当前待核对的缺失依赖名称与对应实例。
	for name, unit := range missingDependencies {
		// err 保存该实例调用 WithTransaction 的返回值；缺失任何依赖都必须报初始化错误。
		if err := unit.WithTransaction(ctx, work); err == nil {
			t.Fatalf("依赖 %s 缺失时必须返回初始化错误", name)
		}
	}
	// nilWorkErr 保存工作函数为 nil 时的返回值。
	nilWorkErr := s.ResaleWrites.WithTransaction(ctx, nil)
	if nilWorkErr == nil {
		t.Fatal("工作函数为 nil 时必须返回错误")
	}

	// nilTransaction 是调用方漏传事务对象的情形。
	var nilTransaction *ResaleWriteTransaction
	// _, nilTxSaleErr 保存空事务上写入销售单的返回值。
	if _, nilTxSaleErr := nilTransaction.CreateSale(ctx, sampleResaleSale(1, 1, "uow-nil", 1)); nilTxSaleErr == nil {
		t.Fatal("空事务上写入销售单必须返回初始化错误")
	}
	// nilTxMarkErr 保存空事务上标记退货的返回值。
	if nilTxMarkErr := nilTransaction.MarkSaleReturned(ctx, 1, 1, 1, 1); nilTxMarkErr == nil {
		t.Fatal("空事务上标记退货必须返回初始化错误")
	}
	// _, nilTxReturnErr 保存空事务上写入退货记录的返回值。
	if _, nilTxReturnErr := nilTransaction.CreateReturn(ctx, sampleResaleReturn(1, 1, 0, "buy_refund", 1)); nilTxReturnErr == nil {
		t.Fatal("空事务上写入退货记录必须返回初始化错误")
	}
	// nilTxStatusErr 保存空事务上改采购单状态的返回值。
	if nilTxStatusErr := nilTransaction.UpdatePurchaseStatus(ctx, 1, 1, "listed", 1); nilTxStatusErr == nil {
		t.Fatal("空事务上改采购单状态必须返回初始化错误")
	}

	// zeroTransaction 是事务字段全为零值的情形；四个窄写入方法都必须拒绝。
	zeroTransaction := &ResaleWriteTransaction{}
	// _, zeroSaleErr 保存零值事务上写入销售单的返回值。
	if _, zeroSaleErr := zeroTransaction.CreateSale(ctx, sampleResaleSale(1, 1, "uow-zero", 1)); zeroSaleErr == nil {
		t.Fatal("零值事务上写入销售单必须返回初始化错误")
	}
	// zeroMarkErr 保存零值事务上标记退货的返回值。
	if zeroMarkErr := zeroTransaction.MarkSaleReturned(ctx, 1, 1, 1, 1); zeroMarkErr == nil {
		t.Fatal("零值事务上标记退货必须返回初始化错误")
	}
	// _, zeroReturnErr 保存零值事务上写入退货记录的返回值。
	if _, zeroReturnErr := zeroTransaction.CreateReturn(ctx, sampleResaleReturn(1, 1, 0, "buy_refund", 1)); zeroReturnErr == nil {
		t.Fatal("零值事务上写入退货记录必须返回初始化错误")
	}
	// zeroStatusErr 保存零值事务上改采购单状态的返回值。
	if zeroStatusErr := zeroTransaction.UpdatePurchaseStatus(ctx, 1, 1, "listed", 1); zeroStatusErr == nil {
		t.Fatal("零值事务上改采购单状态必须返回初始化错误")
	}
}

// TestResaleWriteUnitOfWorkConditionalWritesReportNotFound 验证两个条件写入在影响 0 行时都返回 ErrNotFound，
// 不允许静默成功：跨用户、错采购单与不存在的记录都必须被识别出来。
func TestResaleWriteUnitOfWorkConditionalWritesReportNotFound(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、otherID 是两条互不相干的归属用户。
	ownerID, otherID := seedResaleUser(t, s, "uow-cond-owner"), seedResaleUser(t, s, "uow-cond-other")
	// purchaseID、purchaseErr 保存归属用户采购单的主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(ownerID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// otherPurchaseID、otherPurchaseErr 保存另一用户采购单的主键与写入失败原因。
	otherPurchaseID, otherPurchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(otherID))
	if otherPurchaseErr != nil {
		t.Fatalf("写入另一用户采购单: %v", otherPurchaseErr)
	}
	// saleID、saleErr 保存归属用户销售单的主键与写入失败原因。
	saleID, saleErr := s.ResaleSales.Create(ctx, sampleResaleSale(ownerID, purchaseID, "uow-cond-order", 1700000100))
	if saleErr != nil {
		t.Fatalf("写入销售单: %v", saleErr)
	}

	// cases 保存每个条件写入守卫不匹配的场景；want 表达该场景必须命中的错误。
	cases := []struct {
		// name 是子测试名称。
		name string
		// run 执行一次条件写入并返回其错误。
		run func(transaction *ResaleWriteTransaction) error
		// want 是该场景必须命中的错误哨兵。
		want error
	}{
		{
			name: "标记退货时用户不匹配",
			run: func(transaction *ResaleWriteTransaction) error {
				return transaction.MarkSaleReturned(ctx, otherID, purchaseID, saleID, 1700000300)
			},
			want: ErrNotFound,
		},
		{
			name: "标记退货时采购单不匹配",
			run: func(transaction *ResaleWriteTransaction) error {
				return transaction.MarkSaleReturned(ctx, ownerID, otherPurchaseID, saleID, 1700000300)
			},
			want: ErrNotFound,
		},
		{
			name: "标记退货时销售单不存在",
			run: func(transaction *ResaleWriteTransaction) error {
				return transaction.MarkSaleReturned(ctx, ownerID, purchaseID, saleID+999999, 1700000300)
			},
			want: ErrNotFound,
		},
		{
			name: "改采购单状态时用户不匹配",
			run: func(transaction *ResaleWriteTransaction) error {
				return transaction.UpdatePurchaseStatus(ctx, otherID, purchaseID, "sold", 1700000300)
			},
			want: ErrNotFound,
		},
		{
			name: "改采购单状态时采购单不存在",
			run: func(transaction *ResaleWriteTransaction) error {
				return transaction.UpdatePurchaseStatus(ctx, ownerID, purchaseID+999999, "sold", 1700000300)
			},
			want: ErrNotFound,
		},
	}
	// testCase 是当前待执行的守卫不匹配场景。
	for _, testCase := range cases {
		// testCase 保存当前子测试闭包独占的场景副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// txErr 保存该场景的写入结果；守卫不匹配时必须命中场景声明的错误哨兵。
			txErr := s.ResaleWrites.WithTransaction(ctx, func(transaction *ResaleWriteTransaction) error {
				return testCase.run(transaction)
			})
			if !errors.Is(txErr, testCase.want) {
				t.Fatalf("条件写入影响 0 行必须返回 %v: got %v", testCase.want, txErr)
			}
		})
	}

	// sale、saleErr 保存守卫不匹配后的销售单读回结果与失败原因；退货标记不得被任何失败场景改写。
	sale, saleErr := s.ResaleSales.Get(ctx, ownerID, saleID)
	if saleErr != nil || sale.Returned || sale.UpdatedAtUnix != 1700000102 {
		t.Fatalf("失败的标记退货不得改写销售单: %+v err=%v", sale, saleErr)
	}
	// purchase、purchaseErr 保存守卫不匹配后的采购单读回结果与失败原因；状态不得被任何失败场景改写。
	purchase, purchaseErr := s.ResalePurchases.Get(ctx, ownerID, purchaseID)
	if purchaseErr != nil || purchase.Status != "pending_inspect" || purchase.UpdatedAtUnix != 1700000200 {
		t.Fatalf("失败的改状态不得改写采购单: %+v err=%v", purchase, purchaseErr)
	}
}

// TestResaleWriteUnitOfWorkMarkSaleReturnedKeepsHistory 验证标记退货只改写 returned 与 updated_at_unix：
// 成交金额、成交时间、数量、订单状态与创建时间都是历史事实，退货不得改写。
func TestResaleWriteUnitOfWorkMarkSaleReturnedKeepsHistory(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是销售单归属用户。
	userID := seedResaleUser(t, s, "uow-mark-history")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// before 是标记退货前的销售单原文。
	before := sampleResaleSale(userID, purchaseID, "uow-mark-order", 1700000100)
	before.AmountCents, before.Quantity, before.OrderStatus = 27777, "3", "shipped"
	// saleID、saleErr 保存销售单主键与写入失败原因。
	saleID, saleErr := s.ResaleSales.Create(ctx, before)
	if saleErr != nil {
		t.Fatalf("写入销售单: %v", saleErr)
	}

	// txErr 保存标记退货事务的返回值。
	txErr := s.ResaleWrites.WithTransaction(ctx, func(transaction *ResaleWriteTransaction) error {
		return transaction.MarkSaleReturned(ctx, userID, purchaseID, saleID, 1700000900)
	})
	if txErr != nil {
		t.Fatalf("标记退货: %v", txErr)
	}

	// after、afterErr 保存标记后的销售单读回结果与失败原因。
	after, afterErr := s.ResaleSales.Get(ctx, userID, saleID)
	if afterErr != nil {
		t.Fatalf("读取标记后的销售单: %v", afterErr)
	}
	if !after.Returned || after.UpdatedAtUnix != 1700000900 {
		t.Fatalf("标记退货必须改写 returned 与更新时间: %+v", *after)
	}
	if after.AmountCents != before.AmountCents || after.SoldAtUnix != before.SoldAtUnix ||
		after.Quantity != before.Quantity || after.OrderStatus != before.OrderStatus ||
		after.CreatedAtUnix != before.CreatedAtUnix || after.OrderID != before.OrderID ||
		after.CookieID != before.CookieID || after.ItemID != before.ItemID || after.PurchaseID != before.PurchaseID {
		t.Fatalf("标记退货不得改写成交金额与成交时间等历史事实:\n got=%+v\nwant=%+v", *after, before)
	}
}

// TestResaleWriteUnitOfWorkUpdatePurchaseStatusKeepsAmounts 验证改采购单状态只改写 status 与 updated_at_unix：
// 冻结底价与上架时间都是不可顺带改写的事实，状态流转不得覆盖它们。
func TestResaleWriteUnitOfWorkUpdatePurchaseStatusKeepsAmounts(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是采购单归属用户。
	userID := seedResaleUser(t, s, "uow-status-amounts")
	// before 是改状态前的采购单原文；上架时间刻意非 0，冻结底价刻意取非默认值。
	before := sampleResalePurchase(userID)
	before.ListedAtUnix, before.FloorPriceCents, before.Status = 1700000050, 16631, "listed"
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, before)
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}

	// txErr 保存改状态事务的返回值。
	txErr := s.ResaleWrites.WithTransaction(ctx, func(transaction *ResaleWriteTransaction) error {
		return transaction.UpdatePurchaseStatus(ctx, userID, purchaseID, "sold", 1700000900)
	})
	if txErr != nil {
		t.Fatalf("改采购单状态: %v", txErr)
	}

	// after、afterErr 保存改状态后的采购单读回结果与失败原因。
	after, afterErr := s.ResalePurchases.Get(ctx, userID, purchaseID)
	if afterErr != nil {
		t.Fatalf("读取改状态后的采购单: %v", afterErr)
	}
	if after.Status != "sold" || after.UpdatedAtUnix != 1700000900 {
		t.Fatalf("改状态必须改写 status 与更新时间: %+v", *after)
	}
	if after.FloorPriceCents != before.FloorPriceCents || after.ListedAtUnix != before.ListedAtUnix {
		t.Fatalf("改状态不得覆盖冻结底价与上架时间:\n got=%+v\nwant=%+v", *after, before)
	}
	// want 是除状态与更新时间外必须保持不变的写入前原文。
	want := before
	want.ID, want.Status, want.UpdatedAtUnix = purchaseID, "sold", 1700000900
	if *after != want {
		t.Fatalf("改状态只能改写状态与更新时间:\n got=%+v\nwant=%+v", *after, want)
	}
}

// TestResaleWriteUnitOfWorkMissingTableSurfacesError 验证事务内的缺表故障不被吞掉：
// 条件写入遇到采购单表缺失时必须返回真实数据库错误，而不是 ErrNotFound 或 nil。
// 本用例单独占用一个临时库：删除采购单表会连带清空引用它的销售单与退货子行，
// 因此缺表路径不能与「事务外销售单必须留存」的断言共用同一个库。
func TestResaleWriteUnitOfWorkMissingTableSurfacesError(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是本次事务内的归属用户。
	userID := seedResaleUser(t, s, "uow-missing-table")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}
	// dropErr 保存删除采购单表以注入故障的数据库错误。
	if _, dropErr := s.DB.ExecContext(ctx, `DROP TABLE resale_purchases`); dropErr != nil {
		t.Fatalf("注入故障失败: %v", dropErr)
	}

	// txErr 保存事务内遇到缺表时的返回值；故障必须向上传播。
	txErr := s.ResaleWrites.WithTransaction(ctx, func(transaction *ResaleWriteTransaction) error {
		return transaction.UpdatePurchaseStatus(ctx, userID, purchaseID, "sold", 1700000300)
	})
	if txErr == nil || errors.Is(txErr, ErrNotFound) {
		t.Fatalf("采购单表缺失时改状态必须返回真实错误: %v", txErr)
	}
}

// TestResaleWriteUnitOfWorkCanceledContextNeverCommits 验证已取消的上下文永远不会让事务提交：
// 无论取消发生在开启事务之前还是事务执行途中，事务内写入的销售单都不得落库，
// 事务开始前就已提交的历史事实必须原样保留。
func TestResaleWriteUnitOfWorkCanceledContextNeverCommits(t *testing.T) {
	// cases 保存两种取消时机；cancelWhen 决定取消发生在事务开启之前还是工作函数之内。
	cases := []struct {
		// name 是子测试名称。
		name string
		// cancelInsideWork 为真时在工作函数写完销售单之后再取消上下文，用来覆盖提交失败分支。
		cancelInsideWork bool
	}{
		{name: "开启事务前已取消", cancelInsideWork: false},
		{name: "事务执行途中取消", cancelInsideWork: true},
	}
	// testCase 是当前待执行的取消时机场景。
	for _, testCase := range cases {
		// testCase 保存当前子测试闭包独占的场景副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// s、cleanup 是子测试独占的临时库与清理函数；两个场景必须互不干扰。
			s, cleanup := newTestDB(t)
			defer cleanup()
			// ctx 是建数与读回使用的测试上下文，不参与取消。
			ctx := context.Background()
			// userID 是本次事务内的归属用户。
			userID := seedResaleUser(t, s, "uow-canceled-"+testCase.name)
			// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
			purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
			if purchaseErr != nil {
				t.Fatalf("写入采购单: %v", purchaseErr)
			}
			// existingSaleID、existingSaleErr 保存事务外预先写入的销售单主键与写入失败原因；
			// 取消的事务不得波及这条已提交的历史事实。
			existingSaleID, existingSaleErr := s.ResaleSales.Create(ctx, sampleResaleSale(userID, purchaseID, "uow-canceled-existing", 1700000050))
			if existingSaleErr != nil {
				t.Fatalf("写入事务外销售单: %v", existingSaleErr)
			}

			// cancelCtx、cancel 是本次事务绑定的可取消上下文及其取消函数；defer 保证子测试结束时释放。
			cancelCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			if !testCase.cancelInsideWork {
				cancel()
			}
			// txErr 保存带取消上下文的事务返回值；取消后事务必须失败而不是提交。
			txErr := s.ResaleWrites.WithTransaction(cancelCtx, func(transaction *ResaleWriteTransaction) error {
				// _, createErr 保存事务内写入销售单的失败原因。
				if _, createErr := transaction.CreateSale(cancelCtx, sampleResaleSale(userID, purchaseID, "uow-canceled-order", 1700000200)); createErr != nil {
					return createErr
				}
				if testCase.cancelInsideWork {
					cancel()
				}
				return nil
			})
			if txErr == nil {
				t.Fatal("已取消的上下文必须让事务失败")
			}
			// sales、salesErr 保存取消事务后的销售单列表与失败原因；只应剩事务外那一条。
			sales, salesErr := s.ResaleSales.List(ctx, userID)
			if salesErr != nil || len(sales) != 1 || sales[0].ID != existingSaleID {
				t.Fatalf("取消的事务不得留下销售单: %+v err=%v", sales, salesErr)
			}
			// purchase、purchaseErr 保存取消事务后的采购单读回结果与失败原因；状态必须保持写入前原样。
			purchase, purchaseErr := s.ResalePurchases.Get(ctx, userID, purchaseID)
			if purchaseErr != nil || purchase.Status != "pending_inspect" {
				t.Fatalf("取消的事务不得改写采购单状态: %+v err=%v", purchase, purchaseErr)
			}
		})
	}
}
