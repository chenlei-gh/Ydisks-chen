package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// returnFixture 聚合退货对账服务测试所需的内存依赖。
type returnFixture struct {
	// service 是待测服务，now 已替换为确定性时钟。
	service *ReturnService
	// sales 是内存销售单仓储。
	sales *fakeSaleRepository
	// returns 是内存退货仓储。
	returns *fakeReturnRepository
	// purchases 是内存采购单仓储。
	purchases *fakePurchaseRepository
	// writer 是内存版跨仓储写入事务。
	writer *fakeResaleWriter
}

// newReturnFixture 构造退货夹具，并预置一条已售采购单与它名下的一条未退货销售单。
func newReturnFixture(t *testing.T) returnFixture {
	t.Helper()
	// purchases、sales、returns 是三个内存仓储替身。
	purchases, sales, returns := newFakePurchaseRepository(), newFakeSaleRepository(), newFakeReturnRepository()
	// writer 是把三个仓储绑进同一事务的内存写入器。
	writer := newFakeResaleWriter(sales, returns, purchases)
	// service、err 保存 NewReturnService 的返回结果与失败原因。
	service, err := NewReturnService(returns, purchases, sales, writer)
	if err != nil {
		t.Fatalf("NewReturnService: %v", err)
	}
	// now 固定为 fixedNowUnix，让创建时间与缺省发生时间可断言。
	service.now = func() int64 { return fixedNowUnix }
	// purchase 是已售出的采购单；买入退款要求的状态边从它出发。
	purchase := listedPurchase(1)
	purchase.Status = "sold"
	purchases.purchases[1] = purchase
	// sale 是该采购单名下尚未退货的销售单。
	sales.sales[1] = Sale{
		ID: 1, UserID: 1, PurchaseID: 1, OrderID: "order-1", CookieID: "acc-1", ItemID: "item-1",
		AmountCents: 20000, Quantity: "1", OrderStatus: "completed",
		SoldAtUnix: fixedNowUnix - secondsPerDay, CreatedAtUnix: fixedNowUnix - secondsPerDay, UpdatedAtUnix: fixedNowUnix - secondsPerDay,
	}
	return returnFixture{service: service, sales: sales, returns: returns, purchases: purchases, writer: writer}
}

// validSellReturn 返回一条可通过校验的卖出退货输入。
func validSellReturn() Return {
	return Return{
		SaleID: 1, Kind: "  sell_return  ", Responsibility: "  seller  ",
		RefundCents: 20000, ActualLossCents: 3500, Note: "  买家收到货有划痕  ",
		OccurredAtUnix: fixedNowUnix - 100,
	}
}

// validBuyRefund 返回一条可通过校验的买入退款输入。
func validBuyRefund() Return {
	return Return{
		Kind: "buy_refund", Responsibility: "buyer",
		RefundCents: 10500, ActualLossCents: 500, Note: "卖家同意退款",
		OccurredAtUnix: fixedNowUnix - 100,
	}
}

// TestAddReturnSellReturnMarksSaleWithoutTouchingPurchase 验证卖出退货只标记销售单：
// 货回到我手上可重新上架，采购单状态必须保持已售，退货记录与标记在同一事务内落地。
func TestAddReturnSellReturnMarksSaleWithoutTouchingPurchase(t *testing.T) {
	// fixture 是本次测试的退货夹具。
	fixture := newReturnFixture(t)
	// before 是退货登记前的销售单，用于验证金额与成交时间不被改写。
	before := fixture.sales.sales[1]
	// record、err 保存登记结果与失败原因。
	record, err := fixture.service.AddReturn(context.Background(), 1, 1, validSellReturn())
	if err != nil {
		t.Fatalf("AddReturn: %v", err)
	}
	// want 是补全归属与时间后的期望退货记录；类型、责任方与说明已去除首尾空白。
	want := Return{
		ID: 1, UserID: 1, PurchaseID: 1, SaleID: 1,
		Kind: "sell_return", Responsibility: "seller",
		RefundCents: 20000, ActualLossCents: 3500, Note: "买家收到货有划痕",
		OccurredAtUnix: fixedNowUnix - 100, CreatedAtUnix: fixedNowUnix,
	}
	if record != want {
		t.Fatalf("退货记录异常: got=%+v want=%+v", record, want)
	}
	if fixture.returns.returns[1] != want {
		t.Fatalf("退货记录必须原样落库: got=%+v want=%+v", fixture.returns.returns[1], want)
	}
	// after 是退货登记后的销售单；只有退货标记与更新时间可以变化。
	after := fixture.sales.sales[1]
	if !after.Returned || after.UpdatedAtUnix != fixedNowUnix {
		t.Fatalf("销售单必须标记已退货并刷新更新时间: %+v", after)
	}
	// unchanged 表示除退货标记与更新时间外没有其它字段被改写。
	unchanged := after
	unchanged.Returned, unchanged.UpdatedAtUnix = before.Returned, before.UpdatedAtUnix
	if unchanged != before {
		t.Fatalf("退货不得改写成交事实: before=%+v after=%+v", before, after)
	}
	if fixture.writer.markReturnedCalls != 1 || fixture.writer.updateStatusCalls != 0 {
		t.Fatalf("卖出退货只能标记销售单: mark=%d status=%d",
			fixture.writer.markReturnedCalls, fixture.writer.updateStatusCalls)
	}
	if fixture.purchases.purchases[1].Status != "sold" {
		t.Fatalf("卖出退货不得改采购单状态: got=%q", fixture.purchases.purchases[1].Status)
	}
}

// TestAddReturnBuyRefundMarksPurchaseReturned 验证买入退款把采购单改为已退货：
// 买入退款没有销售单，主键必须保持 0，且不得标记任何销售单。
func TestAddReturnBuyRefundMarksPurchaseReturned(t *testing.T) {
	// fixture 是本次测试的退货夹具。
	fixture := newReturnFixture(t)
	// record、err 保存登记结果与失败原因。
	record, err := fixture.service.AddReturn(context.Background(), 1, 1, validBuyRefund())
	if err != nil {
		t.Fatalf("AddReturn: %v", err)
	}
	if record.ID != 1 || record.SaleID != 0 || record.Kind != "buy_refund" {
		t.Fatalf("买入退款记录异常: %+v", record)
	}
	if fixture.writer.updateStatusCalls != 1 || fixture.writer.gotPurchaseStatus != "returned" {
		t.Fatalf("买入退款必须把采购单改为已退货: calls=%d status=%q",
			fixture.writer.updateStatusCalls, fixture.writer.gotPurchaseStatus)
	}
	if fixture.writer.markReturnedCalls != 0 {
		t.Fatalf("买入退款不得标记销售单: mark=%d", fixture.writer.markReturnedCalls)
	}
	if fixture.purchases.purchases[1].Status != "returned" {
		t.Fatalf("采购单状态必须落库为已退货: got=%q", fixture.purchases.purchases[1].Status)
	}
	if fixture.sales.sales[1].Returned {
		t.Fatalf("买入退款不得改销售单退货标记: %+v", fixture.sales.sales[1])
	}
}

// TestAddReturnDefaultsOccurredAtToNow 验证发生时间缺省取服务当前时间：
// 退货时间是使用者填写的事实，未填写时按写入时间落库。
func TestAddReturnDefaultsOccurredAtToNow(t *testing.T) {
	// fixture 是本次测试的退货夹具。
	fixture := newReturnFixture(t)
	// input 是把发生时间清零的买入退款输入，表示使用者未填写。
	input := validBuyRefund()
	input.OccurredAtUnix = 0
	// record、err 保存登记结果与失败原因。
	record, err := fixture.service.AddReturn(context.Background(), 1, 1, input)
	if err != nil {
		t.Fatalf("AddReturn: %v", err)
	}
	if record.OccurredAtUnix != fixedNowUnix || record.CreatedAtUnix != fixedNowUnix {
		t.Fatalf("发生时间缺省必须取当前时间: occurred=%d created=%d want=%d",
			record.OccurredAtUnix, record.CreatedAtUnix, fixedNowUnix)
	}
}

// TestAddReturnRejectsDuplicateSellReturn 验证同一销售单只能登记一次卖出退货：
// 重复登记会让同一笔损失在实际净利里被扣两次，必须在写事务之前拒绝。
func TestAddReturnRejectsDuplicateSellReturn(t *testing.T) {
	// fixture 是本次测试的退货夹具。
	fixture := newReturnFixture(t)
	// first、firstErr 保存首次登记的结果与失败原因。
	first, firstErr := fixture.service.AddReturn(context.Background(), 1, 1, validSellReturn())
	if firstErr != nil {
		t.Fatalf("首次登记必须成功: %v", firstErr)
	}
	// callsBefore 是首次登记后的写入计数，用于确认重复登记不再写入。
	callsBefore := fixture.writer.createReturnCalls + fixture.writer.markReturnedCalls
	// second 是另一条责任方的重复登记；销售单已退货，必须被拒绝。
	second := validSellReturn()
	second.Responsibility = "carrier"
	second.ActualLossCents = 9999
	// _, err 保存重复登记的失败原因。
	_, err := fixture.service.AddReturn(context.Background(), 1, 1, second)
	requireValidationError(t, err, "重复登记卖出退货")
	if fixture.writer.createReturnCalls+fixture.writer.markReturnedCalls != callsBefore {
		t.Fatalf("重复登记不得写入任何数据: before=%d now=%d", callsBefore,
			fixture.writer.createReturnCalls+fixture.writer.markReturnedCalls)
	}
	if len(fixture.returns.returns) != 1 {
		t.Fatalf("重复登记不得留下第二条退货记录: got=%d", len(fixture.returns.returns))
	}
	if fixture.returns.returns[first.ID].ActualLossCents != 3500 {
		t.Fatalf("首次记录的实际损失不得被改写: %+v", fixture.returns.returns[first.ID])
	}
}

// TestAddReturnBuyRefundRequiresSoldPurchase 验证买入退款要求采购单当前为已售：
// 这是「已售 → 已退货」这条唯一状态边的起点，其它状态一律拒绝且不写入任何数据。
func TestAddReturnBuyRefundRequiresSoldPurchase(t *testing.T) {
	// cases 是采购单除已售以外的五个合法状态。
	cases := []string{"pending_inspect", "inspected", "listed", "returned", "abandoned"}
	// status 是当前遍历的采购单状态。
	for _, status := range cases {
		t.Run(status, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newReturnFixture(t)
			// purchase 是把状态替换为当前子测试状态后的采购单。
			purchase := fixture.purchases.purchases[1]
			purchase.Status = status
			fixture.purchases.purchases[1] = purchase
			// _, err 保存登记的失败原因。
			_, err := fixture.service.AddReturn(context.Background(), 1, 1, validBuyRefund())
			requireValidationError(t, err, "买入退款要求已售采购单")
			requireNoWrites(t, fixture.writer, "买入退款要求已售采购单")
			if fixture.purchases.purchases[1].Status != status {
				t.Fatalf("采购单状态必须保持不变: got=%q want=%q", fixture.purchases.purchases[1].Status, status)
			}
		})
	}
}

// TestAddReturnSaleIDConsistency 验证销售单主键与退货类型的对应关系：
// 卖出退货必须指向具体销售单，买入退款的主键必须为 0（列类型为整数，刻意不加外键）。
func TestAddReturnSaleIDConsistency(t *testing.T) {
	// cases 是「名称、退货类型、销售单主键」四种不自洽的组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// kind 是退货类型。
		kind string
		// saleID 是销售单主键。
		saleID int64
	}{
		{name: "卖出退货未指定销售单", kind: "sell_return", saleID: 0},
		{name: "卖出退货销售单为负", kind: "sell_return", saleID: -1},
		{name: "买入退款指定了销售单", kind: "buy_refund", saleID: 1},
		{name: "买入退款销售单为负", kind: "buy_refund", saleID: -1},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newReturnFixture(t)
			// input 是把类型与销售单主键替换为当前子测试组合后的输入。
			input := validSellReturn()
			input.Kind, input.SaleID = testCase.kind, testCase.saleID
			// _, err 保存登记的失败原因。
			_, err := fixture.service.AddReturn(context.Background(), 1, 1, input)
			requireValidationError(t, err, testCase.name)
			requireNoWrites(t, fixture.writer, testCase.name)
		})
	}
}

// TestAddReturnSellReturnRequiresOwnSale 验证卖出退货指向的销售单归属：
// 销售单不存在或属于别人返回 ErrSaleNotFound，指向别的采购单返回校验错误，两种失败都不写入任何数据。
func TestAddReturnSellReturnRequiresOwnSale(t *testing.T) {
	// cases 是「名称、销售单主键、期望错误」四种归属不成立的组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// saleID 是卖出退货指向的销售单主键。
		saleID int64
		// want 是期望原样返回的错误；为 nil 时必须是输入校验错误。
		want error
	}{
		{name: "销售单不存在", saleID: 404, want: ErrSaleNotFound},
		{name: "销售单属于别人", saleID: 2, want: ErrSaleNotFound},
		{name: "销售单属于别的采购单", saleID: 3, want: nil},
		{name: "销售单属于已删除的采购单", saleID: 4, want: nil},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newReturnFixture(t)
			// foreign 是属于用户 2 的销售单，用于验证跨用户读取被拒绝。
			fixture.sales.sales[2] = Sale{ID: 2, UserID: 2, PurchaseID: 1, OrderID: "order-2", SoldAtUnix: fixedNowUnix - 200}
			// otherPurchase 是属于用户 1 的另一条采购单；销售单 3 挂在它名下。
			otherPurchase := listedPurchase(9)
			otherPurchase.Status = "sold"
			fixture.purchases.purchases[9] = otherPurchase
			fixture.sales.sales[3] = Sale{ID: 3, UserID: 1, PurchaseID: 9, OrderID: "order-3", SoldAtUnix: fixedNowUnix - 300}
			// orphan 是挂在已不存在的采购单 777 名下的销售单；读不到采购单也不得当作归属成立。
			fixture.sales.sales[4] = Sale{ID: 4, UserID: 1, PurchaseID: 777, OrderID: "order-4", SoldAtUnix: fixedNowUnix - 400}
			// input 是把销售单主键替换为当前子测试值后的输入。
			input := validSellReturn()
			input.SaleID = testCase.saleID
			// _, err 保存登记的失败原因。
			_, err := fixture.service.AddReturn(context.Background(), 1, 1, input)
			if testCase.want != nil {
				if !errors.Is(err, testCase.want) {
					t.Fatalf("失败原因必须原样返回: want=%v got=%v", testCase.want, err)
				}
			} else {
				requireValidationError(t, err, testCase.name)
			}
			requireNoWrites(t, fixture.writer, testCase.name)
		})
	}
}

// TestAddReturnRejectsInvalidFieldValues 验证退货记录取值、金额、说明长度与发生时间的输入校验：
// 任何一项非法都必须拒绝且不写入任何数据，避免把非法事实写进毛利核算。
func TestAddReturnRejectsInvalidFieldValues(t *testing.T) {
	// cases 是「名称、字段改写函数」各种非法输入组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// mutate 把合法输入改写成非法输入。
		mutate func(input *Return)
	}{
		{name: "退货类型为空", mutate: func(input *Return) { input.Kind = "" }},
		{name: "退货类型非法", mutate: func(input *Return) { input.Kind = "exchange" }},
		{name: "退货类型大小写不同", mutate: func(input *Return) { input.Kind = "SELL_RETURN" }},
		{name: "责任方为空", mutate: func(input *Return) { input.Responsibility = "" }},
		{name: "责任方非法", mutate: func(input *Return) { input.Responsibility = "unknown" }},
		{name: "退款金额为负", mutate: func(input *Return) { input.RefundCents = -1 }},
		{name: "实际损失为负", mutate: func(input *Return) { input.ActualLossCents = -1 }},
		{name: "发生时间为负", mutate: func(input *Return) { input.OccurredAtUnix = -1 }},
		{name: "退货说明超长", mutate: func(input *Return) { input.Note = strings.Repeat("说", maxNoteRunes+1) }},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newReturnFixture(t)
			// input 是本次校验使用的输入，先取合法值再按子测试改写。
			input := validSellReturn()
			testCase.mutate(&input)
			// _, err 保存登记的失败原因。
			_, err := fixture.service.AddReturn(context.Background(), 1, 1, input)
			requireValidationError(t, err, testCase.name)
			requireNoWrites(t, fixture.writer, testCase.name)
		})
	}
}

// TestAddReturnNoteLengthBoundary 验证退货说明长度边界：
// 恰好达到上限放行，超出一个字符即拒绝。
func TestAddReturnNoteLengthBoundary(t *testing.T) {
	// fixture 是本次测试的退货夹具。
	fixture := newReturnFixture(t)
	// maxNote 是恰好达到上限的退货说明。
	maxNote := strings.Repeat("说", maxNoteRunes)
	// input 是把说明替换为上限长度的卖出退货输入。
	input := validSellReturn()
	input.Note = maxNote
	// record、err 保存登记结果与失败原因。
	record, err := fixture.service.AddReturn(context.Background(), 1, 1, input)
	if err != nil || record.Note != maxNote {
		t.Fatalf("恰好达到上限必须放行: err=%v noteLen=%d", err, len(record.Note))
	}
	// overFixture 是验证超长说明的独立夹具；上一次登记已把销售单标记为已退货。
	overFixture := newReturnFixture(t)
	// overInput 是把说明替换为超长文本的买入退款输入。
	overInput := validBuyRefund()
	overInput.Note = strings.Repeat("说", maxNoteRunes+1)
	// _, overErr 保存超长说明登记的失败原因。
	_, overErr := overFixture.service.AddReturn(context.Background(), 1, 1, overInput)
	requireValidationError(t, overErr, "退货说明超长")
	requireNoWrites(t, overFixture.writer, "退货说明超长")
}

// TestAddReturnRollsBackWhenWriteFails 验证跨仓储写入的原子性：
// 任一窄写入失败时整笔事务回滚，不留退货记录，也不改任何状态。
func TestAddReturnRollsBackWhenWriteFails(t *testing.T) {
	// writeErr 是模拟的写入故障。
	writeErr := errors.New("模拟转卖写入失败")
	// cases 是「名称、退货类型、是否让退货记录写入失败、是否让状态同步失败」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// kind 是退货类型。
		kind string
		// failCreate 表示是否让退货记录写入失败。
		failCreate bool
		// failMark 表示是否让销售单标记失败。
		failMark bool
		// failStatus 表示是否让采购单状态写入失败。
		failStatus bool
	}{
		{name: "卖出退货记录写入失败", kind: "sell_return", failCreate: true},
		{name: "卖出退货标记失败", kind: "sell_return", failMark: true},
		{name: "买入退款记录写入失败", kind: "buy_refund", failCreate: true},
		{name: "买入退款状态写入失败", kind: "buy_refund", failStatus: true},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本次子测试的夹具。
			fixture := newReturnFixture(t)
			if testCase.failCreate {
				fixture.writer.createReturnErr = writeErr
			}
			if testCase.failMark {
				fixture.writer.markReturnedErr = writeErr
			}
			if testCase.failStatus {
				fixture.writer.updateStatusErr = writeErr
			}
			// input 是按子测试退货类型选取的合法输入。
			input := validSellReturn()
			if testCase.kind == "buy_refund" {
				input = validBuyRefund()
			}
			// _, err 保存登记的失败原因。
			_, err := fixture.service.AddReturn(context.Background(), 1, 1, input)
			if !errors.Is(err, writeErr) {
				t.Fatalf("写入故障必须原样返回: err=%v", err)
			}
			if len(fixture.returns.returns) != 0 {
				t.Fatalf("回滚后不得留下退货记录: got=%d", len(fixture.returns.returns))
			}
			if fixture.sales.sales[1].Returned {
				t.Fatalf("回滚后销售单退货标记必须保持未退货: %+v", fixture.sales.sales[1])
			}
			if fixture.purchases.purchases[1].Status != "sold" {
				t.Fatalf("回滚后采购单状态必须保持已售: got=%q", fixture.purchases.purchases[1].Status)
			}
		})
	}
}

// TestAddReturnPropagatesPurchaseNotFound 验证采购单不存在或属于别人时返回 ErrPurchaseNotFound，
// 且不写入任何数据：读不到采购单就不允许把退货挂到它名下。
func TestAddReturnPropagatesPurchaseNotFound(t *testing.T) {
	// fixture 是本次测试的退货夹具。
	fixture := newReturnFixture(t)
	// foreign 是属于用户 2 的采购单，用于验证跨用户读取被拒绝。
	foreign := listedPurchase(2)
	foreign.UserID, foreign.Status = 2, "sold"
	fixture.purchases.purchases[2] = foreign
	// cases 是「采购单主键」两种归属不成立的组合。
	cases := []int64{404, 2}
	// purchaseID 是当前遍历的采购单主键。
	for _, purchaseID := range cases {
		// _, err 保存登记的失败原因。
		_, err := fixture.service.AddReturn(context.Background(), 1, purchaseID, validSellReturn())
		if !errors.Is(err, ErrPurchaseNotFound) {
			t.Fatalf("采购单归属不成立必须返回 ErrPurchaseNotFound: id=%d err=%v", purchaseID, err)
		}
	}
	requireNoWrites(t, fixture.writer, "采购单归属不成立")
}

// TestListReturns 验证退货列表的归属校验、排序与空列表形态：
// 采购单不存在或属于别人返回 ErrPurchaseNotFound；没有退货时必须返回空切片而不是 nil。
func TestListReturns(t *testing.T) {
	// fixture 是本次测试的退货夹具。
	fixture := newReturnFixture(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	fixture.returns.returns[1] = Return{ID: 1, UserID: 1, PurchaseID: 1, Kind: "sell_return", OccurredAtUnix: 100}
	fixture.returns.returns[2] = Return{ID: 2, UserID: 1, PurchaseID: 1, Kind: "buy_refund", OccurredAtUnix: 200}
	fixture.returns.returns[3] = Return{ID: 3, UserID: 1, PurchaseID: 2, Kind: "sell_return", OccurredAtUnix: 150}
	fixture.returns.returns[4] = Return{ID: 4, UserID: 2, PurchaseID: 1, Kind: "sell_return", OccurredAtUnix: 300}
	fixture.purchases.purchases[2] = listedPurchase(2)
	// emptyPurchase 是存在但名下没有任何退货记录的采购单；用于验证空列表形态。
	emptyPurchase := listedPurchase(3)
	emptyPurchase.Status = "listed"
	fixture.purchases.purchases[3] = emptyPurchase
	// records、err 保存采购单 1 名下的退货记录与失败原因。
	records, err := fixture.service.ListReturns(ctx, 1, 1)
	if err != nil || len(records) != 2 || records[0].ID != 2 || records[1].ID != 1 {
		t.Fatalf("退货记录必须按发生时间倒序且只含本人: %+v err=%v", records, err)
	}
	// second、secondErr 保存采购单 2 名下的退货记录与失败原因。
	second, secondErr := fixture.service.ListReturns(ctx, 1, 2)
	if secondErr != nil || len(second) != 1 || second[0].ID != 3 {
		t.Fatalf("采购单 2 名下必须只有一条退货记录: %+v err=%v", second, secondErr)
	}
	// empty、emptyErr 保存没有任何退货记录的采购单结果与失败原因。
	empty, emptyErr := fixture.service.ListReturns(ctx, 1, 3)
	if emptyErr != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("没有退货记录时必须返回空切片而不是 nil: %+v err=%v", empty, emptyErr)
	}
	// _, missingErr 保存读取不存在采购单的失败原因。
	_, missingErr := fixture.service.ListReturns(ctx, 1, 404)
	if !errors.Is(missingErr, ErrPurchaseNotFound) {
		t.Fatalf("不存在的采购单必须返回 ErrPurchaseNotFound: %v", missingErr)
	}
	// _, foreignErr 保存跨用户读取采购单 1 的失败原因。
	_, foreignErr := fixture.service.ListReturns(ctx, 2, 1)
	if !errors.Is(foreignErr, ErrPurchaseNotFound) {
		t.Fatalf("跨用户读取必须返回 ErrPurchaseNotFound: %v", foreignErr)
	}
	// listErr 是模拟的退货列表读取故障。
	listErr := errors.New("模拟退货列表读取失败")
	fixture.returns.listErr = listErr
	// _, propagateErr 保存故障传播后的失败原因。
	_, propagateErr := fixture.service.ListReturns(ctx, 1, 1)
	if !errors.Is(propagateErr, listErr) {
		t.Fatalf("退货列表读取故障必须原样返回: %v", propagateErr)
	}
}

// TestNewReturnServiceRejectsNilPorts 验证必需端口缺失时构造失败，避免半构造对象被使用。
func TestNewReturnServiceRejectsNilPorts(t *testing.T) {
	// writer 是供完整组合使用的内存写入器。
	writer := newFakeResaleWriter(newFakeSaleRepository(), newFakeReturnRepository(), newFakePurchaseRepository())
	// cases 是「退货端口、采购单端口、销售单端口、写入事务端口」四种缺失组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// repo 是待传入的退货端口。
		repo ReturnRepository
		// purchases 是待传入的采购单端口。
		purchases PurchaseRepository
		// sales 是待传入的销售单端口。
		sales SaleRepository
		// writes 是待传入的写入事务端口。
		writes ResaleUnitOfWork
	}{
		{name: "缺少退货端口", repo: nil, purchases: newFakePurchaseRepository(), sales: newFakeSaleRepository(), writes: writer},
		{name: "缺少采购单端口", repo: newFakeReturnRepository(), purchases: nil, sales: newFakeSaleRepository(), writes: writer},
		{name: "缺少销售单端口", repo: newFakeReturnRepository(), purchases: newFakePurchaseRepository(), sales: nil, writes: writer},
		{name: "缺少写入事务端口", repo: newFakeReturnRepository(), purchases: newFakePurchaseRepository(), sales: newFakeSaleRepository(), writes: nil},
	}
	// testCase 是当前遍历的组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// service、err 保存构造结果与失败原因。
			service, err := NewReturnService(testCase.repo, testCase.purchases, testCase.sales, testCase.writes)
			if err == nil || service != nil {
				t.Fatalf("端口缺失必须构造失败: service=%+v err=%v", service, err)
			}
		})
	}
}

// TestNewReturnServiceDefaultsClockToSystemTime 验证默认时钟取系统时间：
// 不替换 now 的服务写入的创建时间必须落在调用前后之间，不能是零值或常量。
func TestNewReturnServiceDefaultsClockToSystemTime(t *testing.T) {
	// purchases、sales、returns 是三个内存仓储替身。
	purchases, sales, returns := newFakePurchaseRepository(), newFakeSaleRepository(), newFakeReturnRepository()
	// writer 是把三个仓储绑进同一事务的内存写入器。
	writer := newFakeResaleWriter(sales, returns, purchases)
	// service、err 保存 NewReturnService 的返回结果与失败原因；刻意不替换 now。
	service, err := NewReturnService(returns, purchases, sales, writer)
	if err != nil {
		t.Fatalf("NewReturnService: %v", err)
	}
	// purchase 是已售出的采购单；买入退款要求的状态边从它出发。
	purchase := listedPurchase(1)
	purchase.Status = "sold"
	purchases.purchases[1] = purchase
	// beforeUnix 是登记之前的系统时间（Unix 秒）。
	beforeUnix := time.Now().Unix()
	// record、addErr 保存登记结果与失败原因。
	record, addErr := service.AddReturn(context.Background(), 1, 1, validBuyRefund())
	if addErr != nil {
		t.Fatalf("AddReturn: %v", addErr)
	}
	// afterUnix 是登记之后的系统时间（Unix 秒）。
	afterUnix := time.Now().Unix()
	if record.CreatedAtUnix < beforeUnix || record.CreatedAtUnix > afterUnix {
		t.Fatalf("默认时钟必须取系统时间: created=%d before=%d after=%d", record.CreatedAtUnix, beforeUnix, afterUnix)
	}
}
