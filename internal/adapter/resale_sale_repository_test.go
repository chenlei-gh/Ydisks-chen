package adapter

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// adapterOrderSeed 是一条待写入本地订单表的订单事实；只描述 orders 行，账号行必须另由 Cookies.CreateOwned 创建。
type adapterOrderSeed struct {
	// OrderID 是订单标识。
	OrderID string
	// CookieID 是订单所属账号标识。
	CookieID string
	// ItemID 是订单商品标识。
	ItemID string
	// BuyerID 是买家标识，只作人工核对。
	BuyerID string
	// Amount 是订单金额原文，可能带货币符号与千位分隔符。
	Amount string
	// Quantity 是订单数量原文。
	Quantity string
	// OrderStatus 是订单状态原文，可能是数字码或文本。
	OrderStatus string
	// PaidAt 是付款时间原文。
	PaidAt string
	// CreatedAt 是订单创建时间文本，用于稳定候选排序。
	CreatedAt string
}

// adapterSeedOrder 直接写入一条订单事实，用于精确控制候选订单的金额、状态与归属。
// 本方法只写 orders 行：账号行必须由 Cookies.CreateOwned 创建，测试不得直接 INSERT 或 UPDATE cookies 表。
func adapterSeedOrder(t *testing.T, store *db.Store, seed adapterOrderSeed) {
	t.Helper()
	// ctx 是测试上下文。
	ctx := context.Background()
	// _, execErr 保存写入订单事实的数据库错误。
	if _, execErr := store.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, cookie_id, item_id, buyer_id, amount, quantity, order_status, paid_at, created_at)
		 VALUES (?,?,?,?,?,?,?,?,?)`,
		seed.OrderID, seed.CookieID, seed.ItemID, seed.BuyerID, seed.Amount, seed.Quantity,
		seed.OrderStatus, seed.PaidAt, seed.CreatedAt); execErr != nil {
		t.Fatalf("写入订单 %s 失败: %v", seed.OrderID, execErr)
	}
}

// adapterSeedOwnedCookie 创建一个归属指定用户的账号行；账号行只能经 Cookies.CreateOwned 写入。
func adapterSeedOwnedCookie(t *testing.T, store *db.Store, cookieID string, userID int64) {
	t.Helper()
	// ctx 是测试上下文。
	ctx := context.Background()
	// cookieErr 保存账号创建失败原因。
	if cookieErr := store.Cookies.CreateOwned(ctx, cookieID, "cv="+cookieID, userID); cookieErr != nil {
		t.Fatalf("创建账号 %s 失败: %v", cookieID, cookieErr)
	}
}

// adapterSeedListedPurchase 写入一张带类目与上架时间的采购单并返回主键。
// 上架时间非 0 才会被纳入流动性统计；上架时间为 0 表示未上架或迁移前上架的历史行。
func adapterSeedListedPurchase(t *testing.T, store *db.Store, userID int64, category string, listedAtUnix int64) int64 {
	t.Helper()
	// purchase 是本次写入的采购单；类目与上架时间由调用方指定。
	purchase := adapterSamplePurchase(userID)
	purchase.Category, purchase.ListedAtUnix = category, listedAtUnix
	// purchaseID、createErr 保存新采购单主键与写入失败原因。
	purchaseID, createErr := NewResaleRepository(store).Create(context.Background(), purchase)
	if createErr != nil || purchaseID == 0 {
		t.Fatalf("写入采购单失败: id=%d err=%v", purchaseID, createErr)
	}
	return purchaseID
}

// adapterSampleSale 返回一条字段齐全的应用层销售单；主键由调用方按需补齐。
func adapterSampleSale(userID, purchaseID int64, orderID string, soldAtUnix int64) resaleapp.Sale {
	return resaleapp.Sale{
		UserID: userID, PurchaseID: purchaseID, OrderID: orderID,
		CookieID: "acc1", ItemID: "item-1", AmountCents: 18000, Quantity: "2",
		OrderStatus: "pending_ship", Returned: false,
		SoldAtUnix: soldAtUnix, CreatedAtUnix: soldAtUnix + 1, UpdatedAtUnix: soldAtUnix + 2,
	}
}

// adapterSampleSaleRow 返回一条字段齐全的数据库销售单行，用于准备读取测试的夹具。
func adapterSampleSaleRow(userID, purchaseID int64, orderID string, soldAtUnix int64) db.ResaleSale {
	return db.ResaleSale{
		UserID: userID, PurchaseID: purchaseID, OrderID: orderID,
		CookieID: "acc1", ItemID: "item-1", AmountCents: 18000, Quantity: "2",
		OrderStatus: "pending_ship", Returned: false,
		SoldAtUnix: soldAtUnix, CreatedAtUnix: soldAtUnix + 1, UpdatedAtUnix: soldAtUnix + 2,
	}
}

// adapterSeedSale 直接写入一条销售单并返回主键；本方法绕过应用层与适配器写入路径，只用于准备读取夹具。
func adapterSeedSale(t *testing.T, store *db.Store, row db.ResaleSale) int64 {
	t.Helper()
	// saleID、createErr 保存新销售单主键与写入失败原因。
	saleID, createErr := store.ResaleSales.Create(context.Background(), row)
	if createErr != nil || saleID == 0 {
		t.Fatalf("写入销售单 %s 失败: id=%d err=%v", row.OrderID, saleID, createErr)
	}
	return saleID
}

// requireResaleSaleEqual 断言一条应用层销售单与期望值逐字段一致；差异即表示往返丢字段或次序错乱。
func requireResaleSaleEqual(t *testing.T, got, want resaleapp.Sale) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("销售单与期望值不一致:\n got=%+v\nwant=%+v", got, want)
	}
}

// TestResaleAmountCentsFromYuanBoundaries 验证「元 → 分」整数换算的全部边界口径：
// 空串与不可解析文本不得当 0 元成交，超出「分」精度的小数必须拒绝而不是截断或舍入，
// 溢出必须拒绝而不是回绕成负金额——成交金额一旦被静默改动，毛利就会成为假账。
func TestResaleAmountCentsFromYuanBoundaries(t *testing.T) {
	// cases 是「归一后的元文本、期望分金额、期望换算是否成功」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// normalizedYuan 是归一后的十进制「元」文本。
		normalizedYuan string
		// wantCents 是期望换算出的「分」金额；换算失败时恒为 0。
		wantCents int64
		// wantOK 是期望换算是否成功。
		wantOK bool
	}{
		{name: "空串不是可解析金额", normalizedYuan: "", wantCents: 0, wantOK: false},
		{name: "整数元", normalizedYuan: "1299", wantCents: 129900, wantOK: true},
		{name: "一位小数表示角", normalizedYuan: "1299.5", wantCents: 129950, wantOK: true},
		{name: "两位小数表示分", normalizedYuan: "1299.05", wantCents: 129905, wantOK: true},
		{name: "零元", normalizedYuan: "0", wantCents: 0, wantOK: true},
		{name: "尾随小数点按整元", normalizedYuan: "5.", wantCents: 500, wantOK: true},
		{name: "三位小数超出分精度", normalizedYuan: "1299.005", wantCents: 0, wantOK: false},
		{name: "四位小数超出分精度", normalizedYuan: "1299.0050", wantCents: 0, wantOK: false},
		{name: "负号不是数字", normalizedYuan: "-1", wantCents: 0, wantOK: false},
		{name: "缺整数位", normalizedYuan: ".5", wantCents: 0, wantOK: false},
		{name: "多个小数点", normalizedYuan: "1.2.3", wantCents: 0, wantOK: false},
		{name: "整数位含非数字", normalizedYuan: "12a", wantCents: 0, wantOK: false},
		{name: "小数位含非数字", normalizedYuan: "1.2a", wantCents: 0, wantOK: false},
		{name: "恰好不溢出", normalizedYuan: "92233720368547758.07", wantCents: math.MaxInt64, wantOK: true},
		{name: "小数位导致溢出", normalizedYuan: "92233720368547758.08", wantCents: 0, wantOK: false},
		{name: "整数位溢出", normalizedYuan: "99999999999999999999", wantCents: 0, wantOK: false},
	}
	// testCase 是当前遍历的换算边界组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// gotCents、gotOK 保存实际换算出的「分」金额与换算是否成功。
			gotCents, gotOK := resaleAmountCentsFromYuan(testCase.normalizedYuan)
			if gotOK != testCase.wantOK || gotCents != testCase.wantCents {
				t.Fatalf("换算 %q 期望 (%d,%v)，got (%d,%v)",
					testCase.normalizedYuan, testCase.wantCents, testCase.wantOK, gotCents, gotOK)
			}
		})
	}
}

// TestResaleSaleCandidateModelAmountAndStatus 验证候选订单模型的金额与状态口径：
// 金额解析失败只把该行标记为不可登记且金额恒为 0，绝不出现「有效但为 0」；
// 金额原文原样保留供展示；订单状态必须走归一，空状态归一为 unknown 而不是空串，数字码必须归一为文本。
func TestResaleSaleCandidateModelAmountAndStatus(t *testing.T) {
	// cases 是「数据库候选行、期望分金额、期望金额有效性、期望归一状态」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// amount 是订单金额原文。
		amount string
		// orderStatus 是订单状态原文。
		orderStatus string
		// wantCents 是期望的「分」金额；不可解析时恒为 0。
		wantCents int64
		// wantValid 是期望的金额有效性。
		wantValid bool
		// wantStatus 是期望的归一后订单状态。
		wantStatus string
	}{
		{name: "带货币符号与千位分隔符", amount: "¥1,299.50", orderStatus: "2", wantCents: 129950, wantValid: true, wantStatus: "pending_ship"},
		{name: "空金额不得当零元成交", amount: "", orderStatus: "", wantCents: 0, wantValid: false, wantStatus: "unknown"},
		{name: "超出分精度不可登记", amount: "1299.005", orderStatus: "shipped", wantCents: 0, wantValid: false, wantStatus: "shipped"},
		{name: "归一失败不可登记", amount: "abc", orderStatus: "3", wantCents: 0, wantValid: false, wantStatus: "shipped"},
		{name: "退款中数字码归一", amount: "10", orderStatus: "5", wantCents: 1000, wantValid: true, wantStatus: "refunding"},
		{name: "未知状态原样保留", amount: "0", orderStatus: "custom_stage", wantCents: 0, wantValid: true, wantStatus: "custom_stage"},
	}
	// testCase 是当前遍历的候选转换组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// row 是待转换的数据库候选订单行；除金额与状态外的字段用于核对原样透传。
			row := db.ResaleSaleCandidate{
				OrderID: "order-1", CookieID: "acc1", ItemID: "item-1", Amount: testCase.amount,
				Quantity: "3", OrderStatus: testCase.orderStatus, BuyerID: "buyer-9",
				CreatedAt: "2026-01-01 00:00:00", PaidAt: "2026-01-02 00:00:00", AlreadyRegistered: true,
			}
			// got 是转换出的应用候选模型；金额解析失败不得返回错误。
			got := resaleSaleCandidateModel(row)
			if got.AmountValid != testCase.wantValid || got.AmountCents != testCase.wantCents {
				t.Fatalf("金额口径不符: 期望 valid=%v cents=%d，got valid=%v cents=%d",
					testCase.wantValid, testCase.wantCents, got.AmountValid, got.AmountCents)
			}
			if got.OrderStatus != testCase.wantStatus {
				t.Fatalf("状态归一不符: 期望 %q，got %q", testCase.wantStatus, got.OrderStatus)
			}
			if got.Amount != testCase.amount || got.OrderID != row.OrderID || got.CookieID != row.CookieID ||
				got.ItemID != row.ItemID || got.Quantity != row.Quantity || got.BuyerID != row.BuyerID ||
				got.CreatedAt != row.CreatedAt || got.PaidAt != row.PaidAt || !got.AlreadyRegistered {
				t.Fatalf("除金额与状态外的字段必须原样透传: %+v", got)
			}
		})
	}
}

// TestResaleSaleModelAndRowRoundTrip 验证应用销售单与数据库行之间的双向转换逐字段一致，
// 金额单位保持为分、不做任何换算，订单状态原样透传不重新归一。
func TestResaleSaleModelAndRowRoundTrip(t *testing.T) {
	// want 是待往返的应用销售单；退货标记为 true 以确认布尔列不会被转换丢掉。
	want := adapterSampleSale(7, 11, "order-roundtrip", 1700000100)
	want.ID = 42
	want.Returned = true
	// row 是转换出的数据库销售单行。
	row := resaleSaleRow(want)
	// got 是从数据库行转回的应用销售单。
	got := resaleSaleModel(row)
	requireResaleSaleEqual(t, got, want)
	if row.AmountCents != want.AmountCents || row.OrderStatus != want.OrderStatus {
		t.Fatalf("金额与状态必须原样透传: %+v", row)
	}
	// backRow 是从应用模型再次转回的数据库行；两次转换必须收敛回同一行。
	backRow := resaleSaleRow(got)
	if !reflect.DeepEqual(backRow, row) {
		t.Fatalf("双向转换必须收敛:\n got=%+v\nwant=%+v", backRow, row)
	}
}

// TestResaleSaleRepositoryRejectsUninitializedStore 验证未装配或空指针时所有方法都拒绝，不触碰数据库。
func TestResaleSaleRepositoryRejectsUninitializedStore(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// cases 是「名称、仓储实例」组合，覆盖空指针、空 store 与缺失表入口三种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// repository 是待测仓储实例。
		repository *ResaleSaleRepository
	}{
		{name: "空指针仓储", repository: nil},
		{name: "空 store", repository: NewResaleSaleRepository(nil)},
		{name: "store 缺少表入口", repository: NewResaleSaleRepository(&db.Store{})},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// repository 是当前待测仓储。
			repository := testCase.repository
			// candidates、candidatesErr 保存候选列表结果与失败原因。
			if candidates, candidatesErr := repository.ListCandidates(ctx, 1, "acc1", "item-1"); candidatesErr == nil || candidates != nil {
				t.Fatalf("ListCandidates 应拒绝，got %+v err=%v", candidates, candidatesErr)
			}
			// candidate、candidateErr 保存单条订单事实与失败原因。
			if candidate, candidateErr := repository.GetCandidateOrder(ctx, 1, "order-1"); candidateErr == nil || candidate.OrderID != "" {
				t.Fatalf("GetCandidateOrder 应拒绝，got %+v err=%v", candidate, candidateErr)
			}
			// sales、salesErr 保存销售单列表结果与失败原因。
			if sales, salesErr := repository.List(ctx, 1); salesErr == nil || sales != nil {
				t.Fatalf("List 应拒绝，got %+v err=%v", sales, salesErr)
			}
			// byPurchase、byPurchaseErr 保存按采购单读取的结果与失败原因。
			if byPurchase, byPurchaseErr := repository.ListByPurchase(ctx, 1, 1); byPurchaseErr == nil || byPurchase != nil {
				t.Fatalf("ListByPurchase 应拒绝，got %+v err=%v", byPurchase, byPurchaseErr)
			}
			// got、getErr 保存按主键读取的结果与失败原因。
			if got, getErr := repository.Get(ctx, 1, 1); getErr == nil || got.ID != 0 {
				t.Fatalf("Get 应拒绝，got %+v err=%v", got, getErr)
			}
			// byOrder、byOrderErr 保存按订单标识读取的结果与失败原因。
			if byOrder, byOrderErr := repository.GetByOrderID(ctx, 1, "order-1"); byOrderErr == nil || byOrder.ID != 0 {
				t.Fatalf("GetByOrderID 应拒绝，got %+v err=%v", byOrder, byOrderErr)
			}
			// liquidity、liquidityErr 保存流动性明细结果与失败原因。
			if liquidity, liquidityErr := repository.ListLiquidityElapsedSeconds(ctx, 1); liquidityErr == nil || liquidity != nil {
				t.Fatalf("ListLiquidityElapsedSeconds 应拒绝，got %+v err=%v", liquidity, liquidityErr)
			}
		})
	}
}

// TestResaleSaleRepositoryListsCandidatesWithoutFailingOnDirtyRows 验证候选列表按上架账号与上架商品过滤、
// 已登记的订单仍然返回并标 AlreadyRegistered（前端据此禁用而不是隐藏），
// 且一条金额不可解析的脏订单不会让整张列表不可用；别人的账号与别的商品都不得命中。
func TestResaleSaleRepositoryListsCandidatesWithoutFailingOnDirtyRows(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是候选归属用户。
	userID := seedResaleAdapterUser(t, store, "sale-cand-list")
	// otherID 是另一个用户的主键，用于验证跨账号候选不命中。
	otherID := seedResaleAdapterUser(t, store, "sale-cand-other")
	adapterSeedOwnedCookie(t, store, "sale-cand-acc", userID)
	adapterSeedOwnedCookie(t, store, "sale-cand-acc-other", otherID)

	// okOrder 是金额可解析的候选订单。
	adapterSeedOrder(t, store, adapterOrderSeed{
		OrderID: "cand-ok", CookieID: "sale-cand-acc", ItemID: "item-1", BuyerID: "buyer-1",
		Amount: "¥180.00", Quantity: "1", OrderStatus: "2",
		PaidAt: "2026-01-01 00:00:00", CreatedAt: "2026-01-01 00:00:00",
	})
	// dirtyOrder 是金额超出「分」精度、不可登记的脏候选订单。
	adapterSeedOrder(t, store, adapterOrderSeed{
		OrderID: "cand-dirty", CookieID: "sale-cand-acc", ItemID: "item-1", BuyerID: "buyer-2",
		Amount: "1299.005", Quantity: "1", OrderStatus: "3",
		PaidAt: "2026-01-02 00:00:00", CreatedAt: "2026-01-02 00:00:00",
	})
	// registeredOrder 是已登记过销售单的候选订单。
	adapterSeedOrder(t, store, adapterOrderSeed{
		OrderID: "cand-registered", CookieID: "sale-cand-acc", ItemID: "item-1", BuyerID: "buyer-3",
		Amount: "200.00", Quantity: "1", OrderStatus: "4",
		PaidAt: "2026-01-03 00:00:00", CreatedAt: "2026-01-03 00:00:00",
	})
	// otherItemOrder 是同账号但不同商品的订单，不得命中本次候选。
	adapterSeedOrder(t, store, adapterOrderSeed{
		OrderID: "cand-other-item", CookieID: "sale-cand-acc", ItemID: "item-2",
		Amount: "50.00", OrderStatus: "2", CreatedAt: "2026-01-04 00:00:00",
	})
	// otherAccountOrder 是别的账号下的同商品订单，不得命中本次候选。
	adapterSeedOrder(t, store, adapterOrderSeed{
		OrderID: "cand-other-acc", CookieID: "sale-cand-acc-other", ItemID: "item-1",
		Amount: "50.00", OrderStatus: "2", CreatedAt: "2026-01-05 00:00:00",
	})
	// purchaseID 是已登记候选对应的采购单主键。
	purchaseID := adapterSeedListedPurchase(t, store, userID, "数码", 0)
	adapterSeedSale(t, store, adapterSampleSaleRow(userID, purchaseID, "cand-registered", 1700000100))

	// repository 是待测适配器。
	repository := NewResaleSaleRepository(store)
	// candidates、candidatesErr 保存候选列表与失败原因；按创建时间倒序排列。
	candidates, candidatesErr := repository.ListCandidates(ctx, userID, "sale-cand-acc", "item-1")
	if candidatesErr != nil || len(candidates) != 3 {
		t.Fatalf("候选列表应返回三条: %+v err=%v", candidates, candidatesErr)
	}
	if candidates[0].OrderID != "cand-registered" || !candidates[0].AlreadyRegistered {
		t.Fatalf("已登记的订单必须返回并标 AlreadyRegistered: %+v", candidates[0])
	}
	if candidates[1].OrderID != "cand-dirty" || candidates[1].AmountValid || candidates[1].AmountCents != 0 ||
		candidates[1].Amount != "1299.005" {
		t.Fatalf("脏金额订单必须标记不可登记且保留原文: %+v", candidates[1])
	}
	if candidates[2].OrderID != "cand-ok" || !candidates[2].AmountValid || candidates[2].AmountCents != 18000 ||
		candidates[2].OrderStatus != "pending_ship" || candidates[2].AlreadyRegistered {
		t.Fatalf("可解析金额的候选口径不符: %+v", candidates[2])
	}

	// order、orderErr 保存单条订单事实读取结果与失败原因；它与列表共用同一份转换口径。
	order, orderErr := repository.GetCandidateOrder(ctx, userID, "cand-dirty")
	if orderErr != nil || order.AmountValid || order.AmountCents != 0 || order.OrderStatus != "shipped" {
		t.Fatalf("单条订单事实必须与列表口径一致: %+v err=%v", order, orderErr)
	}
	// emptyCandidates、emptyCandidatesErr 保存无候选时的结果与失败原因；必须是空切片而不是 nil。
	emptyCandidates, emptyCandidatesErr := repository.ListCandidates(ctx, userID, "sale-cand-acc", "item-absent")
	if emptyCandidatesErr != nil || emptyCandidates == nil || len(emptyCandidates) != 0 {
		t.Fatalf("没有候选时必须返回空切片而不是 nil: %v err=%v", emptyCandidates, emptyCandidatesErr)
	}
}

// TestResaleSaleRepositoryIsolatesUsers 验证销售单读取按用户隔离：别人的销售单既列不出也读不到，
// 按采购单过滤时同样不会返回别人的成交金额。
func TestResaleSaleRepositoryIsolatesUsers(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、purchaseID 是销售单归属用户与采购单。
	ownerID, purchaseID := seedResaleAdapterPurchase(t, store, "sale-isolate-owner")
	// otherID 是另一个用户的主键，用于验证跨用户隔离。
	otherID := seedResaleAdapterUser(t, store, "sale-isolate-other")
	// otherPurchaseID 是另一个用户名下的采购单主键。
	otherPurchaseID := adapterSeedListedPurchase(t, store, otherID, "数码", 0)
	// saleID 是归属用户的一条销售单主键。
	saleID := adapterSeedSale(t, store, adapterSampleSaleRow(ownerID, purchaseID, "order-isolate", 1700000100))
	// repository 是待测适配器。
	repository := NewResaleSaleRepository(store)

	// ownerSales、ownerSalesErr 保存归属用户视角下的列表与失败原因。
	ownerSales, ownerSalesErr := repository.List(ctx, ownerID)
	if ownerSalesErr != nil || len(ownerSales) != 1 || ownerSales[0].ID != saleID {
		t.Fatalf("归属用户应看到自己的销售单: %+v err=%v", ownerSales, ownerSalesErr)
	}
	// otherSales、otherSalesErr 保存他人视角下的列表与失败原因。
	if otherSales, otherSalesErr := repository.List(ctx, otherID); otherSalesErr != nil || otherSales == nil || len(otherSales) != 0 {
		t.Fatalf("他人不得列出本用户的销售单: %+v err=%v", otherSales, otherSalesErr)
	}
	// otherByPurchase、otherByPurchaseErr 保存他人按本采购单过滤的结果与失败原因。
	if otherByPurchase, otherByPurchaseErr := repository.ListByPurchase(ctx, otherID, purchaseID); otherByPurchaseErr != nil || len(otherByPurchase) != 0 {
		t.Fatalf("他人按本采购单过滤不得命中: %+v err=%v", otherByPurchase, otherByPurchaseErr)
	}
	// otherOwnPurchase、otherOwnPurchaseErr 保存他人按自己采购单过滤的结果与失败原因。
	if otherOwnPurchase, otherOwnPurchaseErr := repository.ListByPurchase(ctx, otherID, otherPurchaseID); otherOwnPurchaseErr != nil || len(otherOwnPurchase) != 0 {
		t.Fatalf("他人自己的采购单尚无成交，应为空: %+v err=%v", otherOwnPurchase, otherOwnPurchaseErr)
	}
	// _, otherGetErr 保存他人按主键读取的失败原因；必须是不存在而不是成功。
	if _, otherGetErr := repository.Get(ctx, otherID, saleID); !errors.Is(otherGetErr, resaleapp.ErrSaleNotFound) {
		t.Fatalf("他人按主键读取必须是 ErrSaleNotFound，got err=%v", otherGetErr)
	}
	// _, otherOrderErr 保存他人按订单标识读取的失败原因。
	if _, otherOrderErr := repository.GetByOrderID(ctx, otherID, "order-isolate"); !errors.Is(otherOrderErr, resaleapp.ErrSaleNotFound) {
		t.Fatalf("他人按订单标识读取必须是 ErrSaleNotFound，got err=%v", otherOrderErr)
	}
	// ownerByPurchase、ownerByPurchaseErr 保存归属用户按采购单读取的结果与失败原因。
	ownerByPurchase, ownerByPurchaseErr := repository.ListByPurchase(ctx, ownerID, purchaseID)
	if ownerByPurchaseErr != nil || len(ownerByPurchase) != 1 || ownerByPurchase[0].AmountCents != 18000 {
		t.Fatalf("归属用户按采购单读取应命中自己的成交: %+v err=%v", ownerByPurchase, ownerByPurchaseErr)
	}
}

// TestResaleSaleRepositoryMapsNotFoundAndPropagatesFailures 验证不存在被映射为应用层语义错误，
// 而基础设施故障必须原样传播：把连接失败误映射成「不存在」会让上层按不存在去重新登记。
func TestResaleSaleRepositoryMapsNotFoundAndPropagatesFailures(t *testing.T) {
	// store、cleanup 是临时库与清理函数；本用例会提前调用 cleanup 关闭数据库。
	store, cleanup := newAdapterTestStore(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是销售单归属用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "sale-missing")
	adapterSeedOwnedCookie(t, store, "sale-missing-acc", userID)
	adapterSeedOrder(t, store, adapterOrderSeed{
		OrderID: "cand-missing", CookieID: "sale-missing-acc", ItemID: "item-1",
		Amount: "180.00", OrderStatus: "2", CreatedAt: "2026-01-01 00:00:00",
	})
	// saleID 是本用例读取的销售单主键。
	saleID := adapterSeedSale(t, store, adapterSampleSaleRow(userID, purchaseID, "order-missing", 1700000100))
	// repository 是待测适配器。
	repository := NewResaleSaleRepository(store)

	// _, absentGetErr 保存按不存在主键读取的失败原因。
	if _, absentGetErr := repository.Get(ctx, userID, saleID+999); !errors.Is(absentGetErr, resaleapp.ErrSaleNotFound) {
		t.Fatalf("不存在的销售单必须是 ErrSaleNotFound，got err=%v", absentGetErr)
	}
	// _, absentOrderErr 保存按不存在订单标识读取的失败原因。
	if _, absentOrderErr := repository.GetByOrderID(ctx, userID, "order-absent"); !errors.Is(absentOrderErr, resaleapp.ErrSaleNotFound) {
		t.Fatalf("未登记的订单必须是 ErrSaleNotFound，got err=%v", absentOrderErr)
	}
	// _, absentCandidateErr 保存按不存在订单读取候选事实的失败原因。
	if _, absentCandidateErr := repository.GetCandidateOrder(ctx, userID, "cand-absent"); !errors.Is(absentCandidateErr, resaleapp.ErrOrderNotFound) {
		t.Fatalf("不存在的订单必须是 ErrOrderNotFound，got err=%v", absentCandidateErr)
	}
	// got、gotErr 保存本用例销售单的读取结果与失败原因。
	got, gotErr := repository.Get(ctx, userID, saleID)
	if gotErr != nil || got.OrderID != "order-missing" {
		t.Fatalf("已存在的销售单必须可读: %+v err=%v", got, gotErr)
	}
	// byOrder、byOrderErr 保存按订单标识读取的结果与失败原因；登记路径靠它核对同一订单是否已登记。
	byOrder, byOrderErr := repository.GetByOrderID(ctx, userID, "order-missing")
	if byOrderErr != nil || byOrder.ID != saleID || byOrder.OrderID != "order-missing" || byOrder.AmountCents != 18000 {
		t.Fatalf("已登记的订单必须能按订单标识读回: %+v err=%v", byOrder, byOrderErr)
	}

	// 提前关闭数据库，使后续调用全部命中连接错误。
	cleanup()

	// candidates、candidatesErr 保存关闭后候选列表的结果与失败原因；故障不得吞成空列表。
	if candidates, candidatesErr := repository.ListCandidates(ctx, userID, "sale-missing-acc", "item-1"); candidatesErr == nil || candidates != nil {
		t.Fatalf("关闭后 ListCandidates 应报错，got %+v err=%v", candidates, candidatesErr)
	}
	// sales、salesErr 保存关闭后销售单列表的结果与失败原因。
	if sales, salesErr := repository.List(ctx, userID); salesErr == nil || sales != nil {
		t.Fatalf("关闭后 List 应报错，got %+v err=%v", sales, salesErr)
	}
	// byPurchase、byPurchaseErr 保存关闭后按采购单读取的结果与失败原因。
	if byPurchase, byPurchaseErr := repository.ListByPurchase(ctx, userID, purchaseID); byPurchaseErr == nil || byPurchase != nil {
		t.Fatalf("关闭后 ListByPurchase 应报错，got %+v err=%v", byPurchase, byPurchaseErr)
	}
	// closedGot、closedGetErr 保存关闭后按主键读取的结果与失败原因；连接错误不得被误映射成「不存在」。
	closedGot, closedGetErr := repository.Get(ctx, userID, saleID)
	if closedGetErr == nil || errors.Is(closedGetErr, resaleapp.ErrSaleNotFound) || closedGot.ID != 0 {
		t.Fatalf("关闭后 Get 应传播原始错误，got %+v err=%v", closedGot, closedGetErr)
	}
	// closedByOrder、closedByOrderErr 保存关闭后按订单标识读取的结果与失败原因。
	closedByOrder, closedByOrderErr := repository.GetByOrderID(ctx, userID, "order-missing")
	if closedByOrderErr == nil || errors.Is(closedByOrderErr, resaleapp.ErrSaleNotFound) || closedByOrder.ID != 0 {
		t.Fatalf("关闭后 GetByOrderID 应传播原始错误，got %+v err=%v", closedByOrder, closedByOrderErr)
	}
	// closedCandidate、closedCandidateErr 保存关闭后单条订单事实读取的结果与失败原因。
	closedCandidate, closedCandidateErr := repository.GetCandidateOrder(ctx, userID, "cand-missing")
	if closedCandidateErr == nil || errors.Is(closedCandidateErr, resaleapp.ErrOrderNotFound) || closedCandidate.OrderID != "" {
		t.Fatalf("关闭后 GetCandidateOrder 应传播原始错误，got %+v err=%v", closedCandidate, closedCandidateErr)
	}
	// liquidity、liquidityErr 保存关闭后流动性明细读取的结果与失败原因。
	if liquidity, liquidityErr := repository.ListLiquidityElapsedSeconds(ctx, userID); liquidityErr == nil || liquidity != nil {
		t.Fatalf("关闭后 ListLiquidityElapsedSeconds 应报错，got %+v err=%v", liquidity, liquidityErr)
	}
}

// TestResaleSaleRepositoryLiquidityElapsedSeconds 验证流动性明细只出秒差、不做秒到天换算，
// 只纳入「已上架且未退货」的成交，成交早于上架时秒差为 0，且没有数据时返回空切片而不是 nil。
func TestResaleSaleRepositoryLiquidityElapsedSeconds(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID 是耗时明细归属用户。
	ownerID := seedResaleAdapterUser(t, store, "sale-liq-owner")
	// otherID 是另一个用户的主键，用于验证明细按用户隔离。
	otherID := seedResaleAdapterUser(t, store, "sale-liq-other")
	// listedAtUnix 是采购单共用的上架时间（Unix 秒），非 0 才会被纳入流动性统计。
	const listedAtUnix = int64(1700000000)
	// threeDaysSeconds 是三天对应的秒数；本层必须原样返回秒差而不是换算成 3。
	const threeDaysSeconds = int64(3 * 24 * 60 * 60)

	// normalPurchaseID 是正常成交的采购单主键。
	normalPurchaseID := adapterSeedListedPurchase(t, store, ownerID, "数码", listedAtUnix)
	// earlyPurchaseID 是成交早于上架的采购单主键。
	earlyPurchaseID := adapterSeedListedPurchase(t, store, ownerID, "数码", listedAtUnix)
	// returnedPurchaseID 是已退货成交的采购单主键；退货的成交不代表正常周转。
	returnedPurchaseID := adapterSeedListedPurchase(t, store, ownerID, "家电", listedAtUnix)
	// unlistedPurchaseID 是上架时间为 0 的采购单主键；历史行天数不可信，不得纳入。
	unlistedPurchaseID := adapterSeedListedPurchase(t, store, ownerID, "家电", 0)
	// otherPurchaseID 是另一个用户名下的采购单主键。
	otherPurchaseID := adapterSeedListedPurchase(t, store, otherID, "数码", listedAtUnix)

	adapterSeedSale(t, store, adapterSampleSaleRow(ownerID, normalPurchaseID, "order-normal", listedAtUnix+threeDaysSeconds))
	adapterSeedSale(t, store, adapterSampleSaleRow(ownerID, earlyPurchaseID, "order-early", listedAtUnix-500))
	// returnedRow 是已退货的销售单行；毛利与流动性口径都只统计未退货的成交。
	returnedRow := adapterSampleSaleRow(ownerID, returnedPurchaseID, "order-returned", listedAtUnix+100)
	returnedRow.Returned = true
	adapterSeedSale(t, store, returnedRow)
	adapterSeedSale(t, store, adapterSampleSaleRow(ownerID, unlistedPurchaseID, "order-unlisted", listedAtUnix+100))
	adapterSeedSale(t, store, adapterSampleSaleRow(otherID, otherPurchaseID, "order-other", listedAtUnix+100))

	// repository 是待测适配器。
	repository := NewResaleSaleRepository(store)
	// rows、rowsErr 保存归属用户的耗时明细与失败原因；按成交时间倒序排列。
	rows, rowsErr := repository.ListLiquidityElapsedSeconds(ctx, ownerID)
	if rowsErr != nil || len(rows) != 2 {
		t.Fatalf("只应纳入已上架且未退货的两条成交: %+v err=%v", rows, rowsErr)
	}
	if rows[0].Category != "数码" || rows[0].ElapsedSeconds != threeDaysSeconds {
		t.Fatalf("本层必须返回秒差本身而不是天数: %+v", rows[0])
	}
	if rows[1].Category != "数码" || rows[1].ElapsedSeconds != 0 {
		t.Fatalf("成交早于上架时秒差必须为 0: %+v", rows[1])
	}

	// otherRows、otherRowsErr 保存他人视角下的耗时明细与失败原因。
	otherRows, otherRowsErr := repository.ListLiquidityElapsedSeconds(ctx, otherID)
	if otherRowsErr != nil || len(otherRows) != 1 || otherRows[0].ElapsedSeconds != 100 {
		t.Fatalf("他人明细必须只含自己的成交: %+v err=%v", otherRows, otherRowsErr)
	}

	// emptyID 是没有任何成交的用户主键。
	emptyID := seedResaleAdapterUser(t, store, "sale-liq-empty")
	// emptyRows、emptyRowsErr 保存无数据时的明细与失败原因；必须是空切片而不是 nil。
	emptyRows, emptyRowsErr := repository.ListLiquidityElapsedSeconds(ctx, emptyID)
	if emptyRowsErr != nil || emptyRows == nil || len(emptyRows) != 0 {
		t.Fatalf("没有已售数据时必须返回空切片而不是 nil: %v err=%v", emptyRows, emptyRowsErr)
	}
}

// TestMapResaleSaleAndOrderErrors 验证错误映射只转换数据库不存在错误（含被包装的），
// 其余错误原样返回：基础设施故障一旦被误判成「不存在」，上层就会按不存在去重新登记。
func TestMapResaleSaleAndOrderErrors(t *testing.T) {
	// infrastructureErr 是包装后的基础设施错误；映射不得把它判成「不存在」。
	infrastructureErr := fmt.Errorf("读取失败: %w", errors.New("sql: database is closed"))
	// wrappedNotFound 是包装后的数据库不存在错误；errors.Is 必须仍然命中。
	wrappedNotFound := fmt.Errorf("读取失败: %w", db.ErrNotFound)

	// saleNotFound 保存销售单不存在映射的结果。
	saleNotFound := mapResaleSaleError(db.ErrNotFound)
	if !errors.Is(saleNotFound, resaleapp.ErrSaleNotFound) {
		t.Fatalf("销售单不存在必须映射为 ErrSaleNotFound，got %v", saleNotFound)
	}
	// wrappedSaleNotFound 保存包装后不存在映射的结果。
	wrappedSaleNotFound := mapResaleSaleError(wrappedNotFound)
	if !errors.Is(wrappedSaleNotFound, resaleapp.ErrSaleNotFound) {
		t.Fatalf("包装后的不存在必须仍然映射，got %v", wrappedSaleNotFound)
	}
	// salePropagated 保存基础设施错误映射的结果；必须原样返回。
	salePropagated := mapResaleSaleError(infrastructureErr)
	if !errors.Is(salePropagated, infrastructureErr) || errors.Is(salePropagated, resaleapp.ErrSaleNotFound) {
		t.Fatalf("基础设施错误必须原样返回，got %v", salePropagated)
	}

	// orderNotFound 保存订单不存在映射的结果。
	orderNotFound := mapResaleOrderError(db.ErrNotFound)
	if !errors.Is(orderNotFound, resaleapp.ErrOrderNotFound) {
		t.Fatalf("订单不存在必须映射为 ErrOrderNotFound，got %v", orderNotFound)
	}
	// wrappedOrderNotFound 保存包装后不存在映射的结果。
	wrappedOrderNotFound := mapResaleOrderError(wrappedNotFound)
	if !errors.Is(wrappedOrderNotFound, resaleapp.ErrOrderNotFound) {
		t.Fatalf("包装后的不存在必须仍然映射，got %v", wrappedOrderNotFound)
	}
	// orderPropagated 保存基础设施错误映射的结果；必须原样返回。
	orderPropagated := mapResaleOrderError(infrastructureErr)
	if !errors.Is(orderPropagated, infrastructureErr) || errors.Is(orderPropagated, resaleapp.ErrOrderNotFound) {
		t.Fatalf("基础设施错误必须原样返回，got %v", orderPropagated)
	}
}
