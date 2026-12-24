package server

import (
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
)

// TestNewResaleReturnResponseKeepsFacts 验证退货对账记录的事实字段与金额全部如实转换。
//
// 退货记录是实际净利的唯一损失来源：责任方、退款、实际损失与发生时间任何一项被转换层改写，
// 使用者核对账目时就会得出与系统不同的结论；实际损失必须原样呈现，系统不重算也不覆盖。
func TestNewResaleReturnResponseKeepsFacts(t *testing.T) {
	// record 是带完整事实的卖出退货记录；金额刻意为非整元以验证两位小数格式。
	record := resaleapp.Return{
		ID: 7, PurchaseID: 3, SaleID: 5, Kind: "sell_return", Responsibility: "carrier",
		RefundCents: 1000, ActualLossCents: 1505, Note: "外包装破损导致屏幕划伤",
		OccurredAtUnix: 1700000400, CreatedAtUnix: 1700000401,
	}
	// response 是该退货记录转换出的响应 DTO。
	response := newResaleReturnResponse(record)
	if response.ID != 7 || response.PurchaseID != 3 || response.SaleID != 5 {
		t.Fatalf("退货主键、归属与销售单主键必须原样保留: %+v", response)
	}
	if response.Kind != "sell_return" || response.Responsibility != "carrier" ||
		response.Note != "外包装破损导致屏幕划伤" {
		t.Fatalf("退货类型、责任方与说明必须原样保留: %+v", response)
	}
	if response.Refund != "10.00" || response.ActualLoss != "15.05" {
		t.Fatalf("退款与实际损失必须按分转元并保留两位小数: %q %q", response.Refund, response.ActualLoss)
	}
	if response.OccurredAt != 1700000400 || response.CreatedAt != 1700000401 {
		t.Fatalf("发生时间与写入时间必须原样保留: %+v", response)
	}
}

// TestNewResaleReturnResponseKeepsBuyRefundWithoutSale 验证买入退款没有销售单时 sale_id 仍如实输出 0。
//
// 买入退款刻意不绑定销售单（列上不加外键）；把 0 改成空串或 null 会让前端把「没有销售单」
// 误渲染成「读取失败」，使用者会去刷新页面而不是继续对账。
func TestNewResaleReturnResponseKeepsBuyRefundWithoutSale(t *testing.T) {
	// record 是一条买入退款记录；SaleID 恒为 0。
	record := resaleapp.Return{ID: 8, PurchaseID: 3, SaleID: 0, Kind: "buy_refund", Responsibility: "seller"}
	// response 是该记录转换出的响应 DTO。
	response := newResaleReturnResponse(record)
	if response.SaleID != 0 || response.Kind != "buy_refund" {
		t.Fatalf("买入退款必须保持 sale_id 为 0: %+v", response)
	}
	if response.Refund != "0.00" || response.ActualLoss != "0.00" {
		t.Fatalf("未填写的退款与实际损失必须输出 0.00 而不是空串: %q %q", response.Refund, response.ActualLoss)
	}
}

// TestNewResaleReturnResponseFormatsNegativeAmount 验证负金额按 FormatCents 输出带负号的两位小数。
//
// 应用层当前拒绝负金额，但传输层不假设金额非负：只接受非负的格式化会让将来放宽校验时
// 静默输出错误文本（例如把 -150 分格式化成 "-1.-50"），账目会被读成假数字。
func TestNewResaleReturnResponseFormatsNegativeAmount(t *testing.T) {
	// response 是退款为负的记录转换出的响应 DTO。
	response := newResaleReturnResponse(resaleapp.Return{RefundCents: -1500, ActualLossCents: -5})
	if response.Refund != "-15.00" || response.ActualLoss != "-0.05" {
		t.Fatalf("负金额必须输出带负号的两位小数: %q %q", response.Refund, response.ActualLoss)
	}
}

// TestNewResaleReturnResponsesReturnsEmptyArray 验证 nil 与空切片输入都返回非 nil 的空数组。
//
// 「该采购单还没有退货记录」必须输出 []：输出 null 会让前端把「无需对账」误渲染成「读取失败」。
func TestNewResaleReturnResponsesReturnsEmptyArray(t *testing.T) {
	// fromNil 是 nil 输入转换出的响应切片。
	fromNil := newResaleReturnResponses(nil)
	if fromNil == nil || len(fromNil) != 0 {
		t.Fatalf("nil 输入必须返回非 nil 空数组: %#v", fromNil)
	}
	// fromEmpty 是空切片输入转换出的响应切片。
	fromEmpty := newResaleReturnResponses([]resaleapp.Return{})
	if fromEmpty == nil || len(fromEmpty) != 0 {
		t.Fatalf("空切片输入必须返回非 nil 空数组: %#v", fromEmpty)
	}
}

// TestNewResaleReturnResponsesPreservesOrder 验证多条退货记录按入参顺序转换且逐条换算金额。
//
// 顺序即退货时间线；转换层重排会让使用者把最早与最近的退货搞混。
func TestNewResaleReturnResponsesPreservesOrder(t *testing.T) {
	// records 是按入参顺序排列的两条退货记录。
	records := []resaleapp.Return{
		{ID: 1, Kind: "sell_return", RefundCents: 100},
		{ID: 2, Kind: "buy_refund", RefundCents: 250},
	}
	// responses 是转换出的响应切片。
	responses := newResaleReturnResponses(records)
	if len(responses) != 2 || responses[0].ID != 1 || responses[1].ID != 2 {
		t.Fatalf("退货记录必须按入参顺序转换: %+v", responses)
	}
	if responses[0].Refund != "1.00" || responses[1].Refund != "2.50" {
		t.Fatalf("每条退货的金额必须逐条换算: %q %q", responses[0].Refund, responses[1].Refund)
	}
}

// TestResaleReturnRequestToReturnPassesFieldsThrough 验证退货请求转换只做金额解析，其余字段直通不校验。
//
// 拒绝规则必须只有一处：退货类型、责任方取值、金额非负、说明长度与销售单主键一致性全部由应用层校验。
// 传输层提前裁剪或提前拒绝，会让应用层被单独调用时（兜底任务、未来的非 HTTP 入口）失去同一套约束。
func TestResaleReturnRequestToReturnPassesFieldsThrough(t *testing.T) {
	// req 是携带非法取值与首尾空白的退货请求，用于验证转换层不做任何清洗与取值校验。
	req := resaleReturnRequest{
		SaleID: -1, Kind: "  unknown_kind  ", Responsibility: "  nobody  ",
		Refund: "10.00", ActualLoss: "15.00", Note: "  说明  ", OccurredAt: -5,
	}
	// record 是转换出的应用层退货记录；err 保存金额解析的失败原因。
	record, err := req.toReturn(9, 4)
	if err != nil {
		t.Fatalf("合法金额不得返回解析错误: %v", err)
	}
	if record.UserID != 9 || record.PurchaseID != 4 {
		t.Fatalf("归属用户与采购单主键必须来自 handler 参数: %+v", record)
	}
	if record.SaleID != -1 || record.Kind != "  unknown_kind  " || record.Responsibility != "  nobody  " ||
		record.Note != "  说明  " || record.OccurredAtUnix != -5 {
		t.Fatalf("转换层不得裁剪文本或改写取值: %+v", record)
	}
	if record.RefundCents != 1000 || record.ActualLossCents != 1500 {
		t.Fatalf("金额必须按元解析为分: %+v", record)
	}
	// 主键与创建时间由应用层写入，转换层不得凭空产生。
	if record.ID != 0 || record.CreatedAtUnix != 0 {
		t.Fatalf("转换层不得生成主键或创建时间: %+v", record)
	}
}

// TestResaleReturnRequestToReturnTreatsEmptyAmountsAsZero 验证空串金额按 0 处理而不是报错。
//
// 退款与实际损失都允许不填（空串表示未填写）；把空串当格式错误会让使用者必须填一个 0 才能提交。
func TestResaleReturnRequestToReturnTreatsEmptyAmountsAsZero(t *testing.T) {
	// record 是空串金额转换出的退货记录；err 保存解析失败原因。
	record, err := resaleReturnRequest{Refund: "", ActualLoss: "  "}.toReturn(9, 4)
	if err != nil {
		t.Fatalf("空串金额必须按 0 处理而不是报错: %v", err)
	}
	if record.RefundCents != 0 || record.ActualLossCents != 0 {
		t.Fatalf("空串金额必须解析为 0 分: %+v", record)
	}
}

// TestResaleReturnRequestToReturnRejectsMalformedAmounts 验证金额格式错误时返回面向用户的固定文案且不产生半成品记录。
//
// 金额不可解析时必须整体拒绝：只解析其中一个金额就返回记录，会让应用层读到退款为 0 的假事实。
// 错误文案必须是「金额格式错误」而不是解析库原文，前端直接展示它，不能泄露内部实现细节。
func TestResaleReturnRequestToReturnRejectsMalformedAmounts(t *testing.T) {
	// cases 是各种非法金额输入；每一项都必须被整体拒绝。
	cases := []struct {
		// name 是失败输出使用的稳定用例名称。
		name string
		// refund 是请求中的退款金额文本。
		refund string
		// actualLoss 是请求中的实际损失金额文本。
		actualLoss string
	}{
		{name: "refund-not-a-number", refund: "abc", actualLoss: "1.00"},
		{name: "actual-loss-not-a-number", refund: "1.00", actualLoss: "十元"},
		{name: "refund-three-decimals", refund: "1.000", actualLoss: "0.00"},
		{name: "actual-loss-three-decimals", refund: "0.00", actualLoss: "2.999"},
		{name: "refund-two-dots", refund: "1.2.3", actualLoss: "0.00"},
	}
	// testCase 是当前待验证的非法金额输入。
	for _, testCase := range cases {
		// testCase 保存当前用例实例，子测试名称与输入必须保持同一实例。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// record 是转换结果；err 保存转换失败原因。
			record, err := resaleReturnRequest{Refund: testCase.refund, ActualLoss: testCase.actualLoss}.toReturn(9, 4)
			if err == nil || err.Error() != "金额格式错误" {
				t.Fatalf("非法金额必须返回「金额格式错误」: err=%v", err)
			}
			if record.UserID != 0 || record.PurchaseID != 0 || record.RefundCents != 0 || record.ActualLossCents != 0 {
				t.Fatalf("转换失败时不得返回半成品记录: %+v", record)
			}
		})
	}
}
