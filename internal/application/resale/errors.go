// Package resale 提供转卖工作台的采购台账与成本底价用例。
// 底价公式是本包唯一的价格权威：AI 议价只能在其之上收紧折扣边界，不能跌破这里算出的下限。
package resale

import (
	"errors"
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
