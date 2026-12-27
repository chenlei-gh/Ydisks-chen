// Package resale 提供转卖工作台的采购台账与成本底价用例。
// 底价公式是本包唯一的价格权威：AI 议价只能在其之上收紧折扣边界，不能跌破这里算出的下限。
package resale

import (
	"errors"
	"fmt"
)

// ErrPurchaseNotFound 表示采购单不存在或不属于当前用户。
var ErrPurchaseNotFound = errors.New("采购单不存在")

// ErrSaleNotFound 表示销售单不存在或不属于当前用户。
var ErrSaleNotFound = errors.New("销售单不存在")

// ErrReturnNotFound 表示退货记录不存在或不属于当前用户。
var ErrReturnNotFound = errors.New("退货记录不存在")

// ErrOrderNotFound 表示订单在本地订单表中不存在、已逻辑删除或不属于当前用户。
// 归属由仓储在 SQL 内限制，本包不做「先查归属再读订单」的两步查询。
var ErrOrderNotFound = errors.New("订单不存在")

// ErrSaleAlreadyExists 表示同一订单已登记过销售单。
// 该冲突由 order_id 唯一索引拦截后由仓储转成，本包不做先查后插（那会留下竞态窗口）。
var ErrSaleAlreadyExists = errors.New("该订单已登记过销售单")

// ErrOrderNotPaid 表示订单状态与登记要求冲突：未付款或已取消的订单不能登记为成交。
// 与 ValidationError 区分是因为两者状态码不同：这是业务事实冲突（409），不是输入格式问题（400）。
var ErrOrderNotPaid = errors.New("订单未付款或已取消，不能登记成交")

// ValidationError 表示可直接展示给用户的输入校验失败，不含任何敏感信息。
type ValidationError struct {
	// Message 是面向用户的失败原因。
	Message string
}

// Error 返回校验失败原因。
func (e *ValidationError) Error() string { return e.Message }

// invalid 构造一个输入校验错误。
func invalid(message string) error { return &ValidationError{Message: message} }

// ErrRepriceLocalGate 表示改价在平台侧本地闸门被拦下，平台零写请求，价格未变。
//
// 它与应用层自己的本地闸门（底价、频率、熔断）必须严格区分：应用层闸门意味着改价端口从未被调用，
// 而本哨兵意味着端口已被调用、平台快照也已读到，只是平台层在发出写请求之前自行拒绝。
// 两者对使用者的建议不同：前者只需要修正输入，后者说明商品本身不满足平台层放行条件。
// 它同样不得与 ErrRepriceUncertain 混淆：本哨兵可证明平台未收到写请求，允许修正后再次尝试。
var ErrRepriceLocalGate = errors.New("改价在平台侧本地闸门被拦下，平台零写请求")

// RepriceLocalGateKind 是平台侧本地闸门的类型闭集。
// 闭集取值让传输层能按类型渲染固定中文文案，而不是回显平台原始错误文本：
// 平台错误文本可能含平台内部返回码与响应片段，回显它既可能泄露内部标识，也会让使用者误以为重试就能成功。
type RepriceLocalGateKind string

// 平台侧本地闸门类型常量：四个取值与平台层的四道快照闸门一一对应，不得增删而不改适配器映射。
const (
	// RepriceGateVirtualCategory 表示无法确认商品属于实物类目；虚拟类目改价无实测证据，平台可能直接拦下。
	RepriceGateVirtualCategory RepriceLocalGateKind = "virtual_category"
	// RepriceGateMultiSKU 表示商品是多规格商品；逐行改写规格价格存在部分改写损坏挂牌的风险。
	RepriceGateMultiSKU RepriceLocalGateKind = "multi_sku"
	// RepriceGateNotOnSale 表示商品当前不是在售状态；编辑请求带发布语义，提交会把已下架商品重新上架。
	RepriceGateNotOnSale RepriceLocalGateKind = "not_on_sale"
	// RepriceGateNotDecrease 表示平台当前售价不高于改价目标；本链路只做降价，涨价绝不允许真实发生。
	RepriceGateNotDecrease RepriceLocalGateKind = "not_decrease"
)

// Label 返回闸门类型的固定中文说明。
// 未知取值退回通用说明而不是原样返回类型字符串：类型字符串是内部标识，不应该出现在使用者可见的文案里。
func (k RepriceLocalGateKind) Label() string {
	switch k {
	case RepriceGateVirtualCategory:
		return "无法确认为实物类目"
	case RepriceGateMultiSKU:
		return "多规格商品不支持在售改价"
	case RepriceGateNotOnSale:
		return "商品当前不是在售状态"
	case RepriceGateNotDecrease:
		return "平台当前售价不高于改价目标，本批只做降价"
	default:
		return "平台侧本地闸门拦下改价"
	}
}

// RepriceLocalGateError 是一次改价在平台侧本地闸门被拦下时的应用层事实。
//
// 为什么需要独立类型：平台层零写请求路径原本只返回哨兵，已读到的平台快照售价随结果一起被丢弃，
// 应用层只能把审计里的改前价记成 0。本类型把「改价前平台实际售价」这条已确认的事实带过端口边界，
// 让审计能如实记录它；平台未给出快照售价时该字段为 0，表示未取得而不是零元。
//
// 敏感边界：Detail 只允许放适配器从平台层固定常量里取出的安全文本，
// 绝不允许放平台返回的字段原值（例如在售状态文本），因为它会随错误链传到传输层并被回显给使用者。
type RepriceLocalGateError struct {
	// Kind 是闸门类型闭集取值，决定使用者看到的固定中文说明。
	Kind RepriceLocalGateKind
	// BeforePriceCents 是写请求发出前平台快照里的实际售价，单位为分；平台未给出时为 0。
	// 平台层保证写请求未发出，因此它就是本次尝试之前平台上的实际售价，可以如实记入审计。
	BeforePriceCents int64
	// Detail 是可安全对外展示的补充说明，只允许平台层固定常量文本；无补充说明时为空串。
	Detail string
}

// Error 返回面向使用者的安全中文原因；它只包含闸门类型说明与安全补充说明，不含平台字段原值。
func (e *RepriceLocalGateError) Error() string {
	// label 是闸门类型的固定中文说明。
	label := e.Kind.Label()
	if e.Detail == "" {
		return fmt.Sprintf("平台侧本地闸门拦下改价（平台零写请求，价格未变）：%s", label)
	}
	return fmt.Sprintf("平台侧本地闸门拦下改价（平台零写请求，价格未变）：%s；%s", label, e.Detail)
}
