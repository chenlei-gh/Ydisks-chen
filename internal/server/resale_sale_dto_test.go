package server

import (
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
)

// TestNewResaleSaleCandidateResponseKeepsOrderFacts 验证候选订单的订单原文全部原样转换，且金额按分转元。
//
// 候选是人工核对「这条订单是不是这一单采购的转卖成交」的唯一依据：连接键、买家、金额原文、数量与状态
// 任何一项被转换层改写，使用者就会把订单核对到别的采购单上；金额换算必须走 FormatCents，
// 因为订单金额可能为负（平台给出负金额），centsDecimal 对负数会输出错误文本。
func TestNewResaleSaleCandidateResponseKeepsOrderFacts(t *testing.T) {
	// candidate 是带完整订单事实的候选；金额原文刻意带货币符号、状态原文为平台数字码以验证不做清洗。
	candidate := resaleapp.SaleCandidate{
		OrderID: "ord-1", CookieID: "acc1", ItemID: "item-x",
		Amount: "¥180.00", AmountCents: 18000, AmountValid: true,
		Quantity: "2", OrderStatus: "pending_ship", BuyerID: "buyer-1",
		CreatedAt: "2026-06-28 10:00:00", PaidAt: "2026-06-28 10:05:00",
		AlreadyRegistered: true,
	}
	// response 是该候选转换出的响应 DTO。
	response := newResaleSaleCandidateResponse(candidate)
	if response.OrderID != "ord-1" || response.CookieID != "acc1" || response.ItemID != "item-x" ||
		response.BuyerID != "buyer-1" {
		t.Fatalf("候选连接键与买家必须原样保留: %+v", response)
	}
	if response.Amount != "¥180.00" || response.Quantity != "2" || response.OrderStatus != "pending_ship" ||
		response.CreatedAt != "2026-06-28 10:00:00" || response.PaidAt != "2026-06-28 10:05:00" {
		t.Fatalf("订单原文必须原样保留不得清洗: %+v", response)
	}
	if response.AmountPrice != "180.00" || !response.AmountValid || !response.AlreadyRegistered {
		t.Fatalf("金额换算、有效性与已登记标记必须如实转换: %+v", response)
	}
}

// TestNewResaleSaleCandidateResponseKeepsInvalidAmount 验证金额不可解析的候选仍被转换且明确标为不可用。
//
// 金额不可解析的候选必须保留在列表里并标记 amount_valid=false：隐藏它会让使用者以为订单丢了，
// 而把换算金额当成 0 又会让毛利核算读到假账，因此转换层只能如实呈现「金额原文 + 不可用」。
func TestNewResaleSaleCandidateResponseKeepsInvalidAmount(t *testing.T) {
	// candidate 是金额原文无法解析的候选；AmountCents 由适配器保证为 0。
	candidate := resaleapp.SaleCandidate{OrderID: "ord-2", Amount: "面议", AmountCents: 0, AmountValid: false}
	// response 是该候选转换出的响应 DTO。
	response := newResaleSaleCandidateResponse(candidate)
	if response.Amount != "面议" || response.AmountValid {
		t.Fatalf("金额原文与不可用标记必须如实呈现: %+v", response)
	}
	if response.AmountPrice != "0.00" {
		t.Fatalf("金额不可解析时换算金额必须是 0.00: %q", response.AmountPrice)
	}
}

// TestNewResaleSaleCandidateResponseFormatsNegativeAmount 验证负金额候选按 FormatCents 输出带负号的两位小数。
//
// 平台可能给出负金额订单；一旦传输层改用只接受非负的格式化，看板会显示成错误文本或被截断成 0，
// 使用者会把亏损单误读成持平单。
func TestNewResaleSaleCandidateResponseFormatsNegativeAmount(t *testing.T) {
	// response 是金额为负的候选转换出的响应 DTO。
	response := newResaleSaleCandidateResponse(resaleapp.SaleCandidate{AmountCents: -1500, AmountValid: true})
	if response.AmountPrice != "-15.00" {
		t.Fatalf("负金额必须输出带负号的两位小数: %q", response.AmountPrice)
	}
}

// TestNewResaleSaleCandidateResponsesReturnsEmptyArray 验证 nil 与空切片输入都返回非 nil 的空数组。
//
// 「该采购单还没有可登记的成交」必须输出 []：输出 null 会让前端把「暂无成交」误渲染成「读取失败」。
func TestNewResaleSaleCandidateResponsesReturnsEmptyArray(t *testing.T) {
	// fromNil 是 nil 输入转换出的响应切片。
	fromNil := newResaleSaleCandidateResponses(nil)
	if fromNil == nil || len(fromNil) != 0 {
		t.Fatalf("nil 输入必须返回非 nil 空数组: %#v", fromNil)
	}
	// fromEmpty 是空切片输入转换出的响应切片。
	fromEmpty := newResaleSaleCandidateResponses([]resaleapp.SaleCandidate{})
	if fromEmpty == nil || len(fromEmpty) != 0 {
		t.Fatalf("空切片输入必须返回非 nil 空数组: %#v", fromEmpty)
	}
}

// TestNewResaleSaleCandidateResponsesPreservesOrder 验证多条候选按入参顺序转换且逐条换算金额。
//
// 候选顺序即成交时间线；转换层重排会让使用者把最早与最新的成交搞混。
func TestNewResaleSaleCandidateResponsesPreservesOrder(t *testing.T) {
	// candidates 是按入参顺序排列的两条候选；金额分别为正与负以验证逐条换算。
	candidates := []resaleapp.SaleCandidate{
		{OrderID: "ord-a", AmountCents: 100, AmountValid: true},
		{OrderID: "ord-b", AmountCents: -250, AmountValid: true},
	}
	// responses 是转换出的响应切片。
	responses := newResaleSaleCandidateResponses(candidates)
	if len(responses) != 2 || responses[0].OrderID != "ord-a" || responses[1].OrderID != "ord-b" {
		t.Fatalf("候选必须按入参顺序转换: %+v", responses)
	}
	if responses[0].AmountPrice != "1.00" || responses[1].AmountPrice != "-2.50" {
		t.Fatalf("每条候选的金额必须逐条换算: %q %q", responses[0].AmountPrice, responses[1].AmountPrice)
	}
}

// TestNewResaleSaleResponseKeepsFacts 验证销售单的成交事实与时间戳原样转换，且金额按分转元。
//
// 销售单是毛利核算的唯一成交来源：订单标识、连接键、数量、状态与退货标记任何一项被转换层改写，
// 看板上的毛利就会与实际成交对不上。
func TestNewResaleSaleResponseKeepsFacts(t *testing.T) {
	// sale 是带完整成交事实的销售单；退货标记刻意为 true 以验证如实转换。
	sale := resaleapp.Sale{
		ID: 7, PurchaseID: 3, OrderID: "ord-1", CookieID: "acc1", ItemID: "item-x",
		AmountCents: 18000, Quantity: "1", OrderStatus: "pending_ship", Returned: true,
		SoldAtUnix: 1700000200, CreatedAtUnix: 1700000201, UpdatedAtUnix: 1700000202,
	}
	// response 是该销售单转换出的响应 DTO。
	response := newResaleSaleResponse(sale)
	if response.ID != 7 || response.PurchaseID != 3 || response.OrderID != "ord-1" ||
		response.CookieID != "acc1" || response.ItemID != "item-x" {
		t.Fatalf("销售单主键、归属与连接键必须原样保留: %+v", response)
	}
	if response.Amount != "180.00" || response.Quantity != "1" || response.OrderStatus != "pending_ship" ||
		!response.Returned {
		t.Fatalf("成交金额、数量、状态与退货标记必须如实转换: %+v", response)
	}
	if response.SoldAt != 1700000200 || response.CreatedAt != 1700000201 || response.UpdatedAt != 1700000202 {
		t.Fatalf("成交、创建与更新时间必须原样保留: %+v", response)
	}
}

// TestNewResaleSaleResponsesReturnsEmptyArray 验证 nil 与空切片输入都返回非 nil 的空数组。
//
// 「该用户还没有登记过成交」必须输出 []，否则前端会把空账期误渲染成读取失败。
func TestNewResaleSaleResponsesReturnsEmptyArray(t *testing.T) {
	// fromNil 是 nil 输入转换出的响应切片。
	fromNil := newResaleSaleResponses(nil)
	if fromNil == nil || len(fromNil) != 0 {
		t.Fatalf("nil 输入必须返回非 nil 空数组: %#v", fromNil)
	}
	// fromEmpty 是空切片输入转换出的响应切片。
	fromEmpty := newResaleSaleResponses([]resaleapp.Sale{})
	if fromEmpty == nil || len(fromEmpty) != 0 {
		t.Fatalf("空切片输入必须返回非 nil 空数组: %#v", fromEmpty)
	}
}

// TestResaleSaleRequestToSalePassesFieldsThrough 验证成交登记请求转换只做字段直通，不做任何校验。
//
// 拒绝规则必须只有一处：订单标识长度、订单存在性、连接键一致性与订单状态白名单全部由应用层校验。
// 传输层提前裁剪或提前拒绝，会让应用层被单独调用时（兜底任务、未来的非 HTTP 入口）失去同一套约束。
func TestResaleSaleRequestToSalePassesFieldsThrough(t *testing.T) {
	// req 是携带空白与超长订单标识的登记请求，用于验证转换层不做任何清洗与长度校验。
	req := resaleSaleRequest{OrderID: "  ord-1  ", SoldAt: -5}
	// sale 是转换出的应用层销售单；归属用户与采购单主键只能来自 handler 传入的会话与路径。
	sale := req.toSale(9, 4)
	if sale.UserID != 9 || sale.PurchaseID != 4 {
		t.Fatalf("归属用户与采购单主键必须来自 handler 参数: %+v", sale)
	}
	if sale.OrderID != "  ord-1  " || sale.SoldAtUnix != -5 {
		t.Fatalf("转换层不得裁剪文本或改写成交时间: %+v", sale)
	}
	// 成交金额、数量、状态与连接键必须由应用层从订单事实读取，转换层不得凭空产生。
	if sale.AmountCents != 0 || sale.Quantity != "" || sale.OrderStatus != "" ||
		sale.CookieID != "" || sale.ItemID != "" {
		t.Fatalf("转换层不得凭空产生成交事实: %+v", sale)
	}
	// 主键、创建时间与更新时间由应用层写入，转换层不得生成。
	if sale.ID != 0 || sale.CreatedAtUnix != 0 || sale.UpdatedAtUnix != 0 || sale.Returned {
		t.Fatalf("转换层不得生成主键、时间戳或退货标记: %+v", sale)
	}
}
