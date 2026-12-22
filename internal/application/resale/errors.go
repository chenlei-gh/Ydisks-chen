// Package resale 提供转卖工作台的采购台账与成本底价用例。
// 底价公式是本包唯一的价格权威：AI 议价只能在其之上收紧折扣边界，不能跌破这里算出的下限。
package resale

import (
	"errors"
)

// ErrPurchaseNotFound 表示采购单不存在或不属于当前用户。
var ErrPurchaseNotFound = errors.New("采购单不存在")

// ValidationError 表示可直接展示给用户的输入校验失败，不含任何敏感信息。
type ValidationError struct {
	// Message 是面向用户的失败原因。
	Message string
}

// Error 返回校验失败原因。
func (e *ValidationError) Error() string { return e.Message }

// invalid 构造一个输入校验错误。
func invalid(message string) error { return &ValidationError{Message: message} }
