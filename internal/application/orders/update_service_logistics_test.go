package orders

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestUpdateServiceWritesNormalizedLogisticsFields 验证显式提供的快递单号与承运商去除首尾空白后以非 nil 指针补丁写入。
func TestUpdateServiceWritesNormalizedLogisticsFields(t *testing.T) {
	// repository 保存归属当前用户的内存订单，用于进入事务写入路径。
	repository := &updateRepositoryFake{order: &Order{OrderID: "order-1", CookieID: "cookie-1", ItemID: "item-1"}, owned: true}
	// service 保存待测试的订单更新服务。
	service := NewUpdateService(repository)
	// updateErr 保存更新结果；物流两列必须写入而不是被当作未提供丢弃。
	if updateErr := service.Update(context.Background(), 7, "order-1", UpdateRequest{
		TrackingNo: stringPointer("  SF1234567890  "), Carrier: stringPointer("  顺丰  "),
	}); updateErr != nil {
		t.Fatalf("更新物流字段失败: %v", updateErr)
	}
	if repository.writer == nil {
		t.Fatal("物流字段更新未进入事务写入")
	}
	// patch 保存事务写入器收到的订单补丁。
	patch := repository.writer.patch
	if patch.TrackingNo == nil || *patch.TrackingNo != "SF1234567890" {
		t.Fatalf("快递单号未去空白写入: %v", patch.TrackingNo)
	}
	if patch.Carrier == nil || *patch.Carrier != "顺丰" {
		t.Fatalf("承运商未去空白写入: %v", patch.Carrier)
	}
}

// TestUpdateServiceKeepsLogisticsFieldsWhenAbsent 验证未携带物流字段的请求把补丁两列保持为 nil，
// 让持久化层跳过这两列而不是静默清空已填单号。
//
// 这是本批修复的核心回归：修复前应用层无条件取地址写入空串，任何只改金额的更新都会抹掉单号。
func TestUpdateServiceKeepsLogisticsFieldsWhenAbsent(t *testing.T) {
	// repository 保存归属当前用户的内存订单。
	repository := &updateRepositoryFake{order: &Order{OrderID: "order-1", CookieID: "cookie-1", ItemID: "item-1"}, owned: true}
	// service 保存待测试的订单更新服务。
	service := NewUpdateService(repository)
	// updateErr 保存仅更新其他字段时的结果。
	if updateErr := service.Update(context.Background(), 7, "order-1", UpdateRequest{Amount: stringPointer("12.34")}); updateErr != nil {
		t.Fatalf("只改金额的更新失败: %v", updateErr)
	}
	// patch 保存事务写入器收到的订单补丁，两列必须保持 nil。
	patch := repository.writer.patch
	if patch.TrackingNo != nil {
		t.Fatalf("未提供快递单号时补丁必须为 nil，实际为 %q", *patch.TrackingNo)
	}
	if patch.Carrier != nil {
		t.Fatalf("未提供承运商时补丁必须为 nil，实际为 %q", *patch.Carrier)
	}
	if patch.Amount == nil || *patch.Amount != "12.34" {
		t.Fatalf("金额补丁未按预期写入: %v", patch.Amount)
	}
}

// TestUpdateServiceClearsLogisticsFieldsWithExplicitEmptyString 验证显式传入空串时仍然按清空写入，
// 保证「未提供」与「显式清空」两种语义在应用层可区分。
func TestUpdateServiceClearsLogisticsFieldsWithExplicitEmptyString(t *testing.T) {
	// repository 保存归属当前用户的内存订单。
	repository := &updateRepositoryFake{order: &Order{OrderID: "order-1", CookieID: "cookie-1", ItemID: "item-1"}, owned: true}
	// service 保存待测试的订单更新服务。
	service := NewUpdateService(repository)
	// updateErr 保存显式清空物流字段时的结果。
	if updateErr := service.Update(context.Background(), 7, "order-1", UpdateRequest{
		TrackingNo: stringPointer("   "), Carrier: stringPointer(""),
	}); updateErr != nil {
		t.Fatalf("显式清空物流字段失败: %v", updateErr)
	}
	// patch 保存事务写入器收到的订单补丁，两列必须是非 nil 的空串指针。
	patch := repository.writer.patch
	if patch.TrackingNo == nil || *patch.TrackingNo != "" {
		t.Fatalf("快递单号应显式清空: %v", patch.TrackingNo)
	}
	if patch.Carrier == nil || *patch.Carrier != "" {
		t.Fatalf("承运商应显式清空: %v", patch.Carrier)
	}
}

// TestUpdateServiceLogisticsFieldLengthBoundary 验证单号与承运商按字符数限制在 64 以内，超长在进入事务前被拒绝。
func TestUpdateServiceLogisticsFieldLengthBoundary(t *testing.T) {
	// cases 保存长度边界样例；request 是待校验的更新请求，wantErr 表示是否应被拒绝。
	cases := []struct {
		// name 是当前边界场景的可读名称。
		name string
		// request 是待校验的更新请求。
		request UpdateRequest
		// wantErr 表示该场景是否应返回字段校验错误。
		wantErr bool
	}{
		{name: "单号恰好 64 字符", request: UpdateRequest{TrackingNo: stringPointer(strings.Repeat("9", 64))}},
		{name: "单号 65 字符", request: UpdateRequest{TrackingNo: stringPointer(strings.Repeat("9", 65))}, wantErr: true},
		{name: "承运商恰好 64 字符", request: UpdateRequest{Carrier: stringPointer(strings.Repeat("顺", 64))}},
		{name: "承运商 65 字符", request: UpdateRequest{Carrier: stringPointer(strings.Repeat("顺", 65))}, wantErr: true},
		{name: "首尾空白不计入长度", request: UpdateRequest{TrackingNo: stringPointer("  " + strings.Repeat("9", 64) + "  ")}},
		{name: "未提供物流字段不做长度校验", request: UpdateRequest{}},
	}
	// testCase 表示当前长度边界场景。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// repository 保存归属当前用户的内存订单。
			repository := &updateRepositoryFake{order: &Order{OrderID: "order-1", CookieID: "cookie-1", ItemID: "item-1"}, owned: true}
			// service 保存待测试的订单更新服务。
			service := NewUpdateService(repository)
			// updateErr 保存当前场景的更新结果。
			updateErr := service.Update(context.Background(), 7, "order-1", testCase.request)
			// validationErr 保存可识别的字段校验错误。
			var validationErr *ValidationError
			if testCase.wantErr {
				if !errors.As(updateErr, &validationErr) {
					t.Fatalf("超长输入应返回字段校验错误: %v", updateErr)
				}
				if repository.writer != nil {
					t.Fatal("超长输入不应进入事务写入")
				}
				return
			}
			if updateErr != nil {
				t.Fatalf("合法长度不应被拒绝: %v", updateErr)
			}
		})
	}
}

// TestUpdateServiceLogisticsErrorOmitsUserInput 验证超长错误信息不回显用户输入原文，避免把单号写入日志或响应。
func TestUpdateServiceLogisticsErrorOmitsUserInput(t *testing.T) {
	// raw 是超过列宽的敏感单号文本，错误信息中不得出现其任何片段。
	raw := strings.Repeat("SECRET", 20)
	// repository 保存归属当前用户的内存订单。
	repository := &updateRepositoryFake{order: &Order{OrderID: "order-1", CookieID: "cookie-1", ItemID: "item-1"}, owned: true}
	// service 保存待测试的订单更新服务。
	service := NewUpdateService(repository)
	// updateErr 保存超长单号的更新结果。
	updateErr := service.Update(context.Background(), 7, "order-1", UpdateRequest{TrackingNo: stringPointer(raw)})
	if updateErr == nil {
		t.Fatal("超长单号应被拒绝")
	}
	if strings.Contains(updateErr.Error(), "SECRET") {
		t.Fatalf("错误信息回显了用户输入: %v", updateErr)
	}
	if !strings.Contains(updateErr.Error(), "快递单号") {
		t.Fatalf("错误信息未说明被拒绝的字段: %v", updateErr)
	}
}

// TestNormalizeOrderLogisticsFieldsRejectsNilRequest 验证归一化函数对空请求指针保持失败语义。
func TestNormalizeOrderLogisticsFieldsRejectsNilRequest(t *testing.T) {
	// request 是未初始化的请求指针，调用方必须先保证请求存在。
	var request *UpdateRequest
	if normalizeOrderLogisticsFields(request) == nil {
		t.Fatal("空请求指针应返回字段校验错误")
	}
}

// TestNormalizeOrderLogisticsFieldsKeepsNilPointers 验证字段指针为 nil 时既不被改写也不被校验，
// 保证「未提供」语义在归一化阶段就与「显式清空」分开。
func TestNormalizeOrderLogisticsFieldsKeepsNilPointers(t *testing.T) {
	// request 是两列都未提供的更新请求。
	request := &UpdateRequest{}
	// err 保存归一化校验结果；两列都未提供时必须放行，否则部分更新会被误判为非法。
	if err := normalizeOrderLogisticsFields(request); err != nil {
		t.Fatalf("未提供物流字段不应报错: %v", err)
	}
	if request.TrackingNo != nil || request.Carrier != nil {
		t.Fatalf("未提供的字段指针不得被改写: tracking=%v carrier=%v", request.TrackingNo, request.Carrier)
	}
}
