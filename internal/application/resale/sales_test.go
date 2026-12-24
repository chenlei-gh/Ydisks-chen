package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// saleFixture 聚合销售单服务测试所需的内存依赖。
type saleFixture struct {
	// service 是待测服务，now 已替换为确定性时钟。
	service *SaleService
	// sales 是内存销售单仓储，同时承载候选订单事实。
	sales *fakeSaleRepository
	// purchases 是内存采购单仓储。
	purchases *fakePurchaseRepository
	// returns 是内存退货仓储；写入事务需要它才能完整回滚。
	returns *fakeReturnRepository
	// writer 是内存版跨仓储写入事务。
	writer *fakeResaleWriter
}

// newSaleFixture 构造销售单夹具，并预置一条已上架采购单与一条可登记的候选订单。
func newSaleFixture(t *testing.T) saleFixture {
	t.Helper()
	// purchases、sales、returns 是三个内存仓储替身。
	purchases, sales, returns := newFakePurchaseRepository(), newFakeSaleRepository(), newFakeReturnRepository()
	// writer 是把三个仓储绑进同一事务的内存写入器。
	writer := newFakeResaleWriter(sales, returns, purchases)
	// service、err 保存 NewSaleService 的返回结果与失败原因。
	service, err := NewSaleService(sales, purchases, writer)
	if err != nil {
		t.Fatalf("NewSaleService: %v", err)
	}
	// now 固定为 fixedNowUnix，让创建时间、更新时间和缺省成交时间可断言。
	service.now = func() int64 { return fixedNowUnix }
	purchases.purchases[1] = listedPurchase(1)
	sales.orders["order-1"] = paidCandidate("order-1")
	return saleFixture{service: service, sales: sales, purchases: purchases, returns: returns, writer: writer}
}

// listedPurchase 返回一条已上架的采购单；上架连接键固定为 acc-1 与 item-1。
func listedPurchase(id int64) Purchase {
	return Purchase{
		ID: id, UserID: 1, Title: "二手显示器", Category: "数码",
		BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 800,
		Status: "listed", ListedCookieID: "acc-1", ListedItemID: "item-1",
		BoughtAtUnix: fixedNowUnix - secondsPerDay, ListedAtUnix: fixedNowUnix - 3600,
	}
}

// paidCandidate 返回一条已付款、金额可解析的候选订单事实。
func paidCandidate(orderID string) SaleCandidate {
	return SaleCandidate{
		OrderID: orderID, CookieID: "acc-1", ItemID: "item-1",
		Amount: "200.00", AmountCents: 20000, AmountValid: true,
		Quantity: "1", OrderStatus: "pending_ship", BuyerID: "buyer-1",
	}
}

// requireValidationError 断言错误是输入校验失败；不是时终止当前子测试。
func requireValidationError(t *testing.T, err error, label string) {
	t.Helper()
	// validationErr 是断言用的校验错误接收变量。
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("%s 必须返回输入校验错误: err=%v", label, err)
	}
}

// requireNoWrites 断言失败的登记没有写入任何数据：四个窄写入方法都不得被调用。
func requireNoWrites(t *testing.T, writer *fakeResaleWriter, label string) {
	t.Helper()
	if writer.createSaleCalls != 0 || writer.updateStatusCalls != 0 ||
		writer.createReturnCalls != 0 || writer.markReturnedCalls != 0 {
		t.Fatalf("%s 不得写入任何数据: sale=%d status=%d return=%d mark=%d", label,
			writer.createSaleCalls, writer.updateStatusCalls, writer.createReturnCalls, writer.markReturnedCalls)
	}
}

// TestRegisterSaleWritesSaleAndMarksPurchaseSold 验证登记成交的完整落库：
// 销售单字段一律取订单事实而不是调用方输入，采购单在同一个事务内改为已售。
func TestRegisterSaleWritesSaleAndMarksPurchaseSold(t *testing.T) {
	// fixture 是本次测试的销售单夹具。
	fixture := newSaleFixture(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// input 刻意填入与订单事实不同的归属、金额、数量与状态：这些列一律不得被调用方覆盖。
	input := Sale{
		UserID: 99, PurchaseID: 999, OrderID: "  order-1  ",
		CookieID: "acc-other", ItemID: "item-other",
		AmountCents: 1, Quantity: "99", OrderStatus: "cancelled",
		SoldAtUnix: fixedNowUnix - 100,
	}
	// sale、err 保存登记结果与失败原因。
	sale, err := fixture.service.RegisterSale(ctx, 1, 1, input)
	if err != nil {
		t.Fatalf("RegisterSale: %v", err)
	}
	// want 是按订单事实与调用参数推出的期望销售单。
	want := Sale{
		ID: 1, UserID: 1, PurchaseID: 1, OrderID: "order-1",
		CookieID: "acc-1", ItemID: "item-1", AmountCents: 20000, Quantity: "1",
		OrderStatus: "pending_ship", Returned: false,
		SoldAtUnix: fixedNowUnix - 100, CreatedAtUnix: fixedNowUnix, UpdatedAtUnix: fixedNowUnix,
	}
	if sale != want {
		t.Fatalf("登记结果异常: got=%+v want=%+v", sale, want)
	}
	if fixture.sales.sales[sale.ID] != want {
		t.Fatalf("销售单必须原样落库: got=%+v want=%+v", fixture.sales.sales[sale.ID], want)
	}
	if fixture.writer.createSaleCalls != 1 || fixture.writer.updateStatusCalls != 1 {
		t.Fatalf("必须写入一条销售单并改一次采购单状态: sale=%d status=%d",
			fixture.writer.createSaleCalls, fixture.writer.updateStatusCalls)
	}
	if fixture.writer.gotPurchaseStatus != "sold" {
		t.Fatalf("采购单必须改为已售: got=%q", fixture.writer.gotPurchaseStatus)
	}
	if fixture.purchases.purchases[1].Status != "sold" {
		t.Fatalf("采购单状态必须落库为已售: got=%q", fixture.purchases.purchases[1].Status)
	}
}

// TestRegisterSaleDefaultsSoldAtToNow 验证成交时间缺省取服务当前时间：
// 平台时间文本格式未实测，成交时间只能由调用方显式传入或取当前时间。
func TestRegisterSaleDefaultsSoldAtToNow(t *testing.T) {
	// fixture 是本次测试的销售单夹具。
	fixture := newSaleFixture(t)
	// sale、err 保存登记结果与失败原因；成交时间传 0 表示未填写。
	sale, err := fixture.service.RegisterSale(context.Background(), 1, 1, Sale{OrderID: "order-1"})
	if err != nil {
		t.Fatalf("RegisterSale: %v", err)
	}
	if sale.SoldAtUnix != fixedNowUnix {
		t.Fatalf("成交时间缺省必须取当前时间: got=%d want=%d", sale.SoldAtUnix, fixedNowUnix)
	}
}

// TestRegisterSaleAcceptsPaidOrderStatuses 验证已付款及以后的订单状态都允许登记成交。
func TestRegisterSaleAcceptsPaidOrderStatuses(t *testing.T) {
	// cases 是白名单内的四个归一后订单状态。
	cases := []string{"pending_ship", "shipped", "completed", "refunding"}
	// status 是当前遍历的订单状态。
	for _, status := range cases {
		t.Run(status, func(t *testing.T) {
			// fixture 是本次子测试的夹具；每个状态都要独立登记，避免上一个子测试把采购单改成已售。
			fixture := newSaleFixture(t)
			// candidate 是本次登记使用的订单事实，状态替换为当前子测试的状态。
			candidate := paidCandidate("order-1")
			candidate.OrderStatus = status
			fixture.sales.orders["order-1"] = candidate
			// sale、err 保存登记结果与失败原因。
			sale, err := fixture.service.RegisterSale(context.Background(), 1, 1, Sale{OrderID: "order-1"})
			if err != nil || sale.OrderStatus != status {
				t.Fatalf("白名单状态必须放行: status=%s sale=%+v err=%v", status, sale, err)
			}
		})
	}
}

// TestRegisterSaleRejectsUnpaidAndUnrecognizedStatuses 验证未付款与已取消返回 ErrOrderNotPaid，
// 无法识别或未归一的取值返回输入校验错误；两种失败都不得写入任何数据。
func TestRegisterSaleRejectsUnpaidAndUnrecognizedStatuses(t *testing.T) {
	// cases 是「状态、是否为明确的业务事实冲突」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// status 是订单状态原文；应用层只比较归一后的文本，不解释平台状态码。
		status string
		// notPaid 表示该状态是否必须返回 ErrOrderNotPaid。
		notPaid bool
	}{
		{name: "未付款", status: "processing", notPaid: true},
		{name: "已取消", status: "cancelled", notPaid: true},
		{name: "未知状态", status: "unknown", notPaid: false},
		{name: "空状态", status: "", notPaid: false},
		{name: "平台状态码未归一", status: "20", notPaid: false},
		{name: "大小写未归一", status: "PENDING_SHIP", notPaid: false},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newSaleFixture(t)
			// candidate 是本次登记使用的订单事实，状态替换为当前子测试的状态。
			candidate := paidCandidate("order-1")
			candidate.OrderStatus = testCase.status
			fixture.sales.orders["order-1"] = candidate
			// _, err 保存登记的失败原因。
			_, err := fixture.service.RegisterSale(context.Background(), 1, 1, Sale{OrderID: "order-1"})
			if testCase.notPaid {
				if !errors.Is(err, ErrOrderNotPaid) {
					t.Fatalf("未付款与已取消必须返回 ErrOrderNotPaid: status=%q err=%v", testCase.status, err)
				}
			} else {
				requireValidationError(t, err, "无法识别的订单状态")
			}
			requireNoWrites(t, fixture.writer, "订单状态校验失败")
			if fixture.purchases.purchases[1].Status != "listed" {
				t.Fatalf("采购单状态必须保持已上架: got=%q", fixture.purchases.purchases[1].Status)
			}
		})
	}
}

// TestRegisterSaleRequiresMatchingConnectionKeys 验证订单必须属于该采购单的上架账号与商品：
// 连接键不等就是登记到别的账号或商品上，必须拒绝且不写入任何数据。
func TestRegisterSaleRequiresMatchingConnectionKeys(t *testing.T) {
	// cases 是「订单账号、订单商品」四种与采购单上架信息不等的组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// cookieID 是订单所属账号标识。
		cookieID string
		// itemID 是订单商品标识。
		itemID string
	}{
		{name: "账号不同", cookieID: "acc-2", itemID: "item-1"},
		{name: "商品不同", cookieID: "acc-1", itemID: "item-2"},
		{name: "账号与商品都不同", cookieID: "acc-2", itemID: "item-2"},
		{name: "账号为空", cookieID: "", itemID: "item-1"},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newSaleFixture(t)
			// candidate 是本次登记使用的订单事实，连接键替换为当前子测试的组合。
			candidate := paidCandidate("order-1")
			candidate.CookieID, candidate.ItemID = testCase.cookieID, testCase.itemID
			fixture.sales.orders["order-1"] = candidate
			// _, err 保存登记的失败原因。
			_, err := fixture.service.RegisterSale(context.Background(), 1, 1, Sale{OrderID: "order-1"})
			requireValidationError(t, err, "连接键不等")
			requireNoWrites(t, fixture.writer, "连接键不等")
		})
	}
}

// TestRegisterSaleRejectsUnparsableAmount 验证金额解析失败必须拒绝登记：
// 静默当 0 会算出虚高毛利，让看板给出错误结论。
func TestRegisterSaleRejectsUnparsableAmount(t *testing.T) {
	// fixture 是本次测试的销售单夹具。
	fixture := newSaleFixture(t)
	// candidate 是金额无法解析的订单事实；AmountValid 为 false 时 AmountCents 恒为 0。
	candidate := paidCandidate("order-1")
	candidate.Amount, candidate.AmountCents, candidate.AmountValid = "面议", 0, false
	fixture.sales.orders["order-1"] = candidate
	// _, err 保存登记的失败原因。
	_, err := fixture.service.RegisterSale(context.Background(), 1, 1, Sale{OrderID: "order-1"})
	requireValidationError(t, err, "金额无法解析")
	requireNoWrites(t, fixture.writer, "金额无法解析")
}

// TestRegisterSaleRejectsDuplicateOrder 验证同一订单重复登记由唯一索引拦截：
// 应用层不做先查后插，冲突必须以 ErrSaleAlreadyExists 原样返回，且整笔事务回滚。
func TestRegisterSaleRejectsDuplicateOrder(t *testing.T) {
	// fixture 是本次测试的销售单夹具。
	fixture := newSaleFixture(t)
	// existing 是已存在的销售单：同一订单已被登记过，模拟唯一索引冲突。
	existing := Sale{ID: 1, UserID: 1, PurchaseID: 2, OrderID: "order-1", AmountCents: 20000, SoldAtUnix: fixedNowUnix - 999}
	fixture.sales.sales[existing.ID] = existing
	// _, err 保存登记的失败原因。
	_, err := fixture.service.RegisterSale(context.Background(), 1, 1, Sale{OrderID: "order-1"})
	if !errors.Is(err, ErrSaleAlreadyExists) {
		t.Fatalf("重复登记必须返回 ErrSaleAlreadyExists: err=%v", err)
	}
	if fixture.writer.createSaleCalls != 1 || fixture.writer.updateStatusCalls != 0 {
		t.Fatalf("冲突必须发生在销售单写入阶段: sale=%d status=%d",
			fixture.writer.createSaleCalls, fixture.writer.updateStatusCalls)
	}
	if len(fixture.sales.sales) != 1 {
		t.Fatalf("冲突不得留下第二条销售单: got=%d", len(fixture.sales.sales))
	}
	if fixture.purchases.purchases[1].Status != "listed" {
		t.Fatalf("冲突回滚后采购单必须保持已上架: got=%q", fixture.purchases.purchases[1].Status)
	}
}

// TestRegisterSaleOrderIDLengthBoundary 验证订单标识长度边界：
// 恰好达到上限放行，超出一个字符即拒绝，且拒绝时不得写入任何数据。
func TestRegisterSaleOrderIDLengthBoundary(t *testing.T) {
	// fixture 是本次测试的销售单夹具。
	fixture := newSaleFixture(t)
	// maxID 是恰好达到上限的订单标识。
	maxID := strings.Repeat("订", maxOrderIDRunes)
	fixture.sales.orders[maxID] = paidCandidate(maxID)
	// sale、err 保存登记结果与失败原因。
	sale, err := fixture.service.RegisterSale(context.Background(), 1, 1, Sale{OrderID: maxID})
	if err != nil || sale.OrderID != maxID {
		t.Fatalf("恰好达到上限必须放行: sale=%+v err=%v", sale, err)
	}
	// overFixture 是验证超长标识的独立夹具；上一次登记已把采购单改成已售。
	overFixture := newSaleFixture(t)
	// overID 是超出上限一个字符的订单标识。
	overID := strings.Repeat("订", maxOrderIDRunes+1)
	overFixture.sales.orders[overID] = paidCandidate(overID)
	// _, overErr 保存超长标识登记的失败原因。
	_, overErr := overFixture.service.RegisterSale(context.Background(), 1, 1, Sale{OrderID: overID})
	requireValidationError(t, overErr, "订单标识超长")
	requireNoWrites(t, overFixture.writer, "订单标识超长")
}

// TestRegisterSaleRejectsInvalidInput 验证订单标识与成交时间的输入校验：
// 空白标识无法与订单对应，超长标识超出列宽，负数成交时间是无效时间。
func TestRegisterSaleRejectsInvalidInput(t *testing.T) {
	// cases 是「名称、待登记输入」四种非法输入组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// input 是本次登记的输入。
		input Sale
	}{
		{name: "订单标识为空", input: Sale{OrderID: ""}},
		{name: "订单标识只有空白", input: Sale{OrderID: "   "}},
		{name: "订单标识超长", input: Sale{OrderID: strings.Repeat("订", maxOrderIDRunes+1)}},
		{name: "成交时间为负", input: Sale{OrderID: "order-1", SoldAtUnix: -1}},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newSaleFixture(t)
			// _, err 保存登记的失败原因。
			_, err := fixture.service.RegisterSale(context.Background(), 1, 1, testCase.input)
			requireValidationError(t, err, testCase.name)
			requireNoWrites(t, fixture.writer, testCase.name)
		})
	}
}

// TestRegisterSaleRequiresListedPurchase 验证只有已上架的采购单才能登记成交：
// 未上架的采购单没有连接键，登记上去的成交无法与货对应。
func TestRegisterSaleRequiresListedPurchase(t *testing.T) {
	// cases 是采购单除已上架以外的五个合法状态。
	cases := []string{"pending_inspect", "inspected", "sold", "returned", "abandoned"}
	// status 是当前遍历的采购单状态。
	for _, status := range cases {
		t.Run(status, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newSaleFixture(t)
			// purchase 是把状态替换为当前子测试状态后的采购单。
			purchase := fixture.purchases.purchases[1]
			purchase.Status = status
			fixture.purchases.purchases[1] = purchase
			// _, err 保存登记的失败原因。
			_, err := fixture.service.RegisterSale(context.Background(), 1, 1, Sale{OrderID: "order-1"})
			requireValidationError(t, err, "采购单未上架")
			requireNoWrites(t, fixture.writer, "采购单未上架")
			if len(fixture.sales.sales) != 0 {
				t.Fatalf("不得留下销售单: got=%d", len(fixture.sales.sales))
			}
		})
	}
}

// TestRegisterSalePropagatesNotFoundAndReadErrors 验证归属与存在性校验的确定性失败：
// 采购单不存在或属于别人返回 ErrPurchaseNotFound，订单不存在返回 ErrOrderNotFound，读取故障原样返回。
func TestRegisterSalePropagatesNotFoundAndReadErrors(t *testing.T) {
	// readErr 是模拟的订单读取故障。
	readErr := errors.New("模拟订单读取失败")
	// cases 是「名称、采购单主键、订单标识、是否注入读取故障、期望错误」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// purchaseID 是本次登记的采购单主键。
		purchaseID int64
		// orderID 是本次登记的订单标识。
		orderID string
		// injectReadErr 表示是否注入订单读取故障。
		injectReadErr bool
		// want 是期望原样返回的错误。
		want error
	}{
		{name: "采购单不存在", purchaseID: 404, orderID: "order-1", want: ErrPurchaseNotFound},
		{name: "采购单属于别人", purchaseID: 2, orderID: "order-1", want: ErrPurchaseNotFound},
		{name: "订单不存在", purchaseID: 1, orderID: "order-404", want: ErrOrderNotFound},
		{name: "订单读取故障", purchaseID: 1, orderID: "order-1", injectReadErr: true, want: readErr},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newSaleFixture(t)
			// foreign 是属于用户 2 的采购单，用于验证跨用户读取被拒绝。
			foreign := listedPurchase(2)
			foreign.UserID = 2
			fixture.purchases.purchases[2] = foreign
			if testCase.injectReadErr {
				fixture.sales.candidateErr = readErr
			}
			// _, err 保存登记的失败原因。
			_, err := fixture.service.RegisterSale(context.Background(), 1, testCase.purchaseID, Sale{OrderID: testCase.orderID})
			if !errors.Is(err, testCase.want) {
				t.Fatalf("失败原因必须原样返回: want=%v got=%v", testCase.want, err)
			}
			requireNoWrites(t, fixture.writer, testCase.name)
		})
	}
}

// TestRegisterSaleRollsBackWhenWriteFails 验证跨仓储写入的原子性：
// 任一窄写入失败时整笔事务回滚，不留销售单，采购单状态保持已上架。
func TestRegisterSaleRollsBackWhenWriteFails(t *testing.T) {
	// writeErr 是模拟的写入故障。
	writeErr := errors.New("模拟转卖写入失败")
	// cases 是「名称、是否让销售单写入失败、是否让采购单状态写入失败、期望状态写入次数」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// failCreate 表示是否让销售单写入失败。
		failCreate bool
		// failStatus 表示是否让采购单状态写入失败。
		failStatus bool
		// wantStatusCalls 是期望的采购单状态写入次数。
		wantStatusCalls int
	}{
		{name: "销售单写入失败", failCreate: true, failStatus: false, wantStatusCalls: 0},
		{name: "采购单状态写入失败", failCreate: false, failStatus: true, wantStatusCalls: 1},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newSaleFixture(t)
			if testCase.failCreate {
				fixture.writer.createSaleErr = writeErr
			}
			if testCase.failStatus {
				fixture.writer.updateStatusErr = writeErr
			}
			// _, err 保存登记的失败原因。
			_, err := fixture.service.RegisterSale(context.Background(), 1, 1, Sale{OrderID: "order-1"})
			if !errors.Is(err, writeErr) {
				t.Fatalf("写入故障必须原样返回: err=%v", err)
			}
			if fixture.writer.updateStatusCalls != testCase.wantStatusCalls {
				t.Fatalf("状态写入次数异常: got=%d want=%d", fixture.writer.updateStatusCalls, testCase.wantStatusCalls)
			}
			if len(fixture.sales.sales) != 0 {
				t.Fatalf("回滚后不得留下销售单: got=%d", len(fixture.sales.sales))
			}
			if fixture.purchases.purchases[1].Status != "listed" {
				t.Fatalf("回滚后采购单必须保持已上架: got=%q", fixture.purchases.purchases[1].Status)
			}
		})
	}
}

// TestListSaleCandidatesRequiresConnectionKeys 验证候选订单读取的前置条件：
// 缺少上架连接键就无法反查订单，必须返回校验错误而不是空列表，且不得触达仓储。
func TestListSaleCandidatesRequiresConnectionKeys(t *testing.T) {
	// cases 是「名称、上架账号、上架商品」三种无法反查订单的组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// cookieID 是采购单的上架账号标识。
		cookieID string
		// itemID 是采购单的上架商品标识。
		itemID string
	}{
		{name: "上架账号为空", cookieID: "", itemID: "item-1"},
		{name: "上架商品为空", cookieID: "acc-1", itemID: ""},
		{name: "上架账号只有空白", cookieID: "   ", itemID: "item-1"},
		{name: "上架商品只有空白", cookieID: "acc-1", itemID: "   "},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newSaleFixture(t)
			// purchase 是把连接键替换为当前子测试组合后的采购单。
			purchase := fixture.purchases.purchases[1]
			purchase.ListedCookieID, purchase.ListedItemID = testCase.cookieID, testCase.itemID
			fixture.purchases.purchases[1] = purchase
			// _, err 保存候选读取的失败原因。
			_, err := fixture.service.ListSaleCandidates(context.Background(), 1, 1)
			requireValidationError(t, err, testCase.name)
			if fixture.sales.candidateCalls != 0 {
				t.Fatalf("缺少连接键的采购单不得触达仓储: calls=%d", fixture.sales.candidateCalls)
			}
		})
	}
}

// TestListSaleCandidatesIgnoresPurchaseStatus 验证候选读取不校验采购单状态：
// 带齐连接键的采购单无论处于哪个状态都必须如实列出候选并标记已登记，
// 「能否登记成交」由 RegisterSale 按状态严格判定，候选读取不得提前隐藏订单。
func TestListSaleCandidatesIgnoresPurchaseStatus(t *testing.T) {
	// cases 是采购单的六个合法状态。
	cases := []string{"pending_inspect", "inspected", "listed", "sold", "returned", "abandoned"}
	// status 是当前遍历的采购单状态。
	for _, status := range cases {
		t.Run(status, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newSaleFixture(t)
			// purchase 是把状态替换为当前子测试状态后的采购单；连接键保持齐备。
			purchase := fixture.purchases.purchases[1]
			purchase.Status = status
			fixture.purchases.purchases[1] = purchase
			// registered 是订单 order-1 已登记的销售单；候选必须标为已登记而不是被隐藏。
			registered := Sale{ID: 1, UserID: 1, PurchaseID: 1, OrderID: "order-1", SoldAtUnix: fixedNowUnix - 100}
			fixture.sales.sales[registered.ID] = registered
			// candidates、err 保存候选列表与失败原因。
			candidates, err := fixture.service.ListSaleCandidates(context.Background(), 1, 1)
			if err != nil {
				t.Fatalf("带齐连接键的采购单必须能读候选: status=%s err=%v", status, err)
			}
			if len(candidates) != 1 || candidates[0].OrderID != "order-1" || !candidates[0].AlreadyRegistered {
				t.Fatalf("候选必须如实列出并标记已登记: status=%s candidates=%+v", status, candidates)
			}
		})
	}
}

// TestListSaleCandidatesPassesTrimmedKeysAndMarksRegistered 验证候选读取按上架连接键反查订单：
// 连接键去除首尾空白后传给仓储，已登记过的订单必须被标记而不是被隐藏。
func TestListSaleCandidatesPassesTrimmedKeysAndMarksRegistered(t *testing.T) {
	// fixture 是本次测试的销售单夹具。
	fixture := newSaleFixture(t)
	// purchase 是带首尾空白的上架连接键；仓储收到的必须是去除空白后的值。
	purchase := fixture.purchases.purchases[1]
	purchase.ListedCookieID, purchase.ListedItemID = "  acc-1  ", "  item-1  "
	fixture.purchases.purchases[1] = purchase
	// registered 是订单 order-1 已登记的销售单；候选列表必须据此标记而不是隐藏该订单。
	registered := Sale{ID: 1, UserID: 1, PurchaseID: 1, OrderID: "order-1", SoldAtUnix: fixedNowUnix - 100}
	fixture.sales.sales[registered.ID] = registered
	fixture.sales.orders["order-2"] = paidCandidate("order-2")
	// other 是连接键不匹配的订单，不得出现在候选列表里。
	other := paidCandidate("order-3")
	other.ItemID = "item-2"
	fixture.sales.orders["order-3"] = other
	// candidates、err 保存候选列表与失败原因。
	candidates, err := fixture.service.ListSaleCandidates(context.Background(), 1, 1)
	if err != nil {
		t.Fatalf("ListSaleCandidates: %v", err)
	}
	if fixture.sales.gotCandidateCookieID != "acc-1" || fixture.sales.gotCandidateItemID != "item-1" {
		t.Fatalf("连接键必须去除首尾空白: cookie=%q item=%q",
			fixture.sales.gotCandidateCookieID, fixture.sales.gotCandidateItemID)
	}
	if len(candidates) != 2 {
		t.Fatalf("候选列表必须包含两条连接键匹配的订单: got=%d %+v", len(candidates), candidates)
	}
	// byOrder 按订单标识索引候选，便于断言登记标记。
	byOrder := make(map[string]SaleCandidate, len(candidates))
	// candidate 是当前遍历的候选订单。
	for _, candidate := range candidates {
		byOrder[candidate.OrderID] = candidate
	}
	if !byOrder["order-1"].AlreadyRegistered {
		t.Fatalf("已登记的订单必须被标记: %+v", byOrder["order-1"])
	}
	if byOrder["order-2"].AlreadyRegistered {
		t.Fatalf("未登记的订单不得被标记: %+v", byOrder["order-2"])
	}
	// _, exists 保存连接键不匹配的订单是否出现在候选列表里；必须为不存在。
	if _, exists := byOrder["order-3"]; exists {
		t.Fatalf("连接键不匹配的订单不得出现在候选列表: %+v", byOrder["order-3"])
	}
}

// TestListSaleCandidatesPropagatesReadErrors 验证候选读取的两处故障都原样返回：
// 采购单读不到时不得用空列表掩盖，仓储读取失败时不得静默当成「没有候选订单」。
func TestListSaleCandidatesPropagatesReadErrors(t *testing.T) {
	// readErr 是模拟的读取故障。
	readErr := errors.New("模拟候选读取失败")
	// cases 是「名称、是否注入仓储故障、是否读取不存在的采购单」两种组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// injectRepoErr 表示是否注入候选仓储读取故障。
		injectRepoErr bool
		// purchaseID 是本次读取的采购单主键。
		purchaseID int64
	}{
		{name: "候选仓储读取失败", injectRepoErr: true, purchaseID: 1},
		{name: "采购单读取失败", injectRepoErr: false, purchaseID: 404},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newSaleFixture(t)
			if testCase.injectRepoErr {
				fixture.sales.candidatesErr = readErr
			} else {
				fixture.purchases.getErr = readErr
			}
			// _, err 保存候选读取的失败原因。
			_, err := fixture.service.ListSaleCandidates(context.Background(), 1, testCase.purchaseID)
			if !errors.Is(err, readErr) {
				t.Fatalf("读取故障必须原样返回: want=%v got=%v", readErr, err)
			}
		})
	}
}

// TestNewSaleServiceDefaultsClockToSystemTime 验证默认时钟取系统时间：
// 不替换 now 的服务写入的创建时间必须落在调用前后之间，不能是零值或常量。
func TestNewSaleServiceDefaultsClockToSystemTime(t *testing.T) {
	// purchases、sales、returns 是三个内存仓储替身。
	purchases, sales, returns := newFakePurchaseRepository(), newFakeSaleRepository(), newFakeReturnRepository()
	// writer 是把三个仓储绑进同一事务的内存写入器。
	writer := newFakeResaleWriter(sales, returns, purchases)
	// service、err 保存 NewSaleService 的返回结果与失败原因；刻意不替换 now。
	service, err := NewSaleService(sales, purchases, writer)
	if err != nil {
		t.Fatalf("NewSaleService: %v", err)
	}
	// beforeUnix 是登记之前的系统时间（Unix 秒）。
	beforeUnix := time.Now().Unix()
	purchases.purchases[1] = listedPurchase(1)
	sales.orders["order-1"] = paidCandidate("order-1")
	// sale、registerErr 保存登记结果与失败原因。
	sale, registerErr := service.RegisterSale(context.Background(), 1, 1, Sale{OrderID: "order-1"})
	if registerErr != nil {
		t.Fatalf("RegisterSale: %v", registerErr)
	}
	// afterUnix 是登记之后的系统时间（Unix 秒）。
	afterUnix := time.Now().Unix()
	if sale.CreatedAtUnix < beforeUnix || sale.CreatedAtUnix > afterUnix {
		t.Fatalf("默认时钟必须取系统时间: created=%d before=%d after=%d", sale.CreatedAtUnix, beforeUnix, afterUnix)
	}
	if sale.SoldAtUnix != sale.CreatedAtUnix {
		t.Fatalf("成交时间缺省必须与创建时间同一时间戳: sold=%d created=%d", sale.SoldAtUnix, sale.CreatedAtUnix)
	}
}

// TestListSalesAndListSalesByPurchase 验证销售单列表的归属与排序：
// 按成交时间倒序，跨用户读取采购单名下的销售单必须返回 ErrPurchaseNotFound。
func TestListSalesAndListSalesByPurchase(t *testing.T) {
	// fixture 是本次测试的销售单夹具。
	fixture := newSaleFixture(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	fixture.purchases.purchases[2] = listedPurchase(2)
	fixture.sales.sales[1] = Sale{ID: 1, UserID: 1, PurchaseID: 1, OrderID: "o1", SoldAtUnix: 100}
	fixture.sales.sales[2] = Sale{ID: 2, UserID: 1, PurchaseID: 1, OrderID: "o2", SoldAtUnix: 200}
	fixture.sales.sales[3] = Sale{ID: 3, UserID: 1, PurchaseID: 2, OrderID: "o3", SoldAtUnix: 150}
	fixture.sales.sales[4] = Sale{ID: 4, UserID: 2, PurchaseID: 9, OrderID: "o4", SoldAtUnix: 300}
	// sales、err 保存用户 1 的销售单列表与失败原因。
	sales, err := fixture.service.ListSales(ctx, 1)
	if err != nil {
		t.Fatalf("ListSales: %v", err)
	}
	if len(sales) != 3 || sales[0].ID != 2 || sales[1].ID != 3 || sales[2].ID != 1 {
		t.Fatalf("销售单必须按成交时间倒序且只含本人: %+v", sales)
	}
	// otherSales、otherErr 保存用户 2 的销售单列表与失败原因。
	otherSales, otherErr := fixture.service.ListSales(ctx, 2)
	if otherErr != nil || len(otherSales) != 1 || otherSales[0].ID != 4 {
		t.Fatalf("销售单必须按用户隔离: %+v err=%v", otherSales, otherErr)
	}
	// emptySales、emptyErr 保存没有任何销售单的用户列表与失败原因。
	emptySales, emptyErr := fixture.service.ListSales(ctx, 999)
	if emptyErr != nil || emptySales == nil || len(emptySales) != 0 {
		t.Fatalf("没有销售单时必须返回空切片而不是 nil: %+v err=%v", emptySales, emptyErr)
	}
	// byPurchase、byPurchaseErr 保存采购单 1 名下的销售单与失败原因。
	byPurchase, byPurchaseErr := fixture.service.ListSalesByPurchase(ctx, 1, 1)
	if byPurchaseErr != nil || len(byPurchase) != 2 || byPurchase[0].ID != 2 || byPurchase[1].ID != 1 {
		t.Fatalf("采购单名下的销售单必须按成交时间倒序: %+v err=%v", byPurchase, byPurchaseErr)
	}
	// secondPurchase、secondErr 保存采购单 2 名下的销售单与失败原因。
	secondPurchase, secondErr := fixture.service.ListSalesByPurchase(ctx, 1, 2)
	if secondErr != nil || len(secondPurchase) != 1 || secondPurchase[0].ID != 3 {
		t.Fatalf("采购单 2 名下必须只有一条销售单: %+v err=%v", secondPurchase, secondErr)
	}
	// _, missingErr 保存读取不存在采购单的失败原因。
	_, missingErr := fixture.service.ListSalesByPurchase(ctx, 1, 404)
	if !errors.Is(missingErr, ErrPurchaseNotFound) {
		t.Fatalf("不存在的采购单必须返回 ErrPurchaseNotFound: %v", missingErr)
	}
	// _, foreignErr 保存跨用户读取采购单 1 的失败原因。
	_, foreignErr := fixture.service.ListSalesByPurchase(ctx, 2, 1)
	if !errors.Is(foreignErr, ErrPurchaseNotFound) {
		t.Fatalf("跨用户读取必须返回 ErrPurchaseNotFound: %v", foreignErr)
	}
	// listReadErr 是模拟的销售单列表读取故障。
	listReadErr := errors.New("模拟销售单列表读取失败")
	fixture.sales.listErr = listReadErr
	// _, propagateErr 保存故障传播后的失败原因。
	_, propagateErr := fixture.service.ListSales(ctx, 1)
	if !errors.Is(propagateErr, listReadErr) {
		t.Fatalf("销售单列表读取故障必须原样返回: %v", propagateErr)
	}
}

// TestNewSaleServiceRejectsNilPorts 验证必需端口缺失时构造失败，避免半构造对象被使用。
func TestNewSaleServiceRejectsNilPorts(t *testing.T) {
	// cases 是「销售单端口、采购单端口、写入事务端口」三种缺失组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// sales 是待传入的销售单端口。
		sales SaleRepository
		// purchases 是待传入的采购单端口。
		purchases PurchaseRepository
		// writes 是待传入的写入事务端口。
		writes ResaleUnitOfWork
	}{
		{name: "缺少销售单端口", sales: nil, purchases: newFakePurchaseRepository(), writes: newFakeResaleWriter(newFakeSaleRepository(), newFakeReturnRepository(), newFakePurchaseRepository())},
		{name: "缺少采购单端口", sales: newFakeSaleRepository(), purchases: nil, writes: newFakeResaleWriter(newFakeSaleRepository(), newFakeReturnRepository(), newFakePurchaseRepository())},
		{name: "缺少写入事务端口", sales: newFakeSaleRepository(), purchases: newFakePurchaseRepository(), writes: nil},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// service、err 保存构造结果与失败原因。
			service, err := NewSaleService(testCase.sales, testCase.purchases, testCase.writes)
			if err == nil || service != nil {
				t.Fatalf("端口缺失必须构造失败: service=%+v err=%v", service, err)
			}
		})
	}
}
