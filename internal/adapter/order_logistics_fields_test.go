package adapter

import (
	"context"
	"testing"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/db"
)

// TestOrderLogisticsFieldsCrossEveryBoundary 验证快递单号与承运商穿过列表、详情、自动化边界和补丁写入时不丢失。
func TestOrderLogisticsFieldsCrossEveryBoundary(t *testing.T) {
	// databaseRows 保存模拟数据库列表查询返回的两行：一行已填物流信息，一行未填。
	databaseRows := []db.OrderRow{
		{OrderID: "row-1", TrackingNo: "SF1234567890", Carrier: "顺丰"},
		{OrderID: "row-2"},
	}
	// convertedRows 保存适配器转换后的应用层订单行。
	convertedRows := orderRowsFromDB(databaseRows)
	if len(convertedRows) != 2 {
		t.Fatalf("订单行数量异常: got=%d want=2", len(convertedRows))
	}
	if convertedRows[0].TrackingNo != "SF1234567890" || convertedRows[0].Carrier != "顺丰" {
		t.Fatalf("列表行物流字段丢失: %+v", convertedRows[0])
	}
	if convertedRows[1].TrackingNo != "" || convertedRows[1].Carrier != "" {
		t.Fatalf("未填物流的行不应被补值: %+v", convertedRows[1])
	}

	// databaseOrder 保存模拟数据库详情查询返回的订单实体。
	databaseOrder := &db.Order{OrderID: "order-1", TrackingNo: "YT99887766", Carrier: "圆通"}
	// convertedOrder 保存适配器转换后的应用层订单。
	convertedOrder := orderFromDB(databaseOrder)
	if convertedOrder == nil || convertedOrder.TrackingNo != "YT99887766" || convertedOrder.Carrier != "圆通" {
		t.Fatalf("详情物流字段丢失: %+v", convertedOrder)
	}

	// automationOrder 保存传给自动化中心的数据库订单，门禁依赖这两列判断实物订单能否自动确认发货。
	automationOrder := OrderForAutomation(convertedOrder)
	if automationOrder == nil || automationOrder.TrackingNo != "YT99887766" || automationOrder.Carrier != "圆通" {
		t.Fatalf("自动化边界物流字段丢失: %+v", automationOrder)
	}
}

// TestOrderWriterPatchPersistsAndClearsLogisticsFields 验证适配器补丁把物流两列写入数据库，并支持显式清空。
func TestOrderWriterPatchPersistsAndClearsLogisticsFields(t *testing.T) {
	// store、cleanup 保存已迁移的 SQLite Store 及测试结束时关闭连接池的函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 保存本次事务写入和断言使用的上下文。
	ctx := context.Background()
	// owner、ownerErr 保存测试用户及查询错误。
	owner, ownerErr := store.Users.GetByUsername(ctx, "admin")
	if ownerErr != nil {
		t.Fatal(ownerErr)
	}
	// repository 保存只暴露订单应用 Port 的基础设施适配器。
	repository := NewOrderRepository(store)
	// seedErr 保存订单种子写入结果。
	if seedErr := repository.UpsertOrder(ctx, "logistics-order", orderapp.UpsertOptions{CookieID: "cid", ItemID: "item-1", OrderStatus: "pending_ship", Amount: "1.00"}); seedErr != nil {
		t.Fatal(seedErr)
	}
	// trackingNo、carrier 保存待写入的快递单号与承运商。
	trackingNo, carrier := "SF1234567890", "顺丰"
	// writeErr 保存物流补丁写入结果。
	if writeErr := repository.WithTransaction(ctx, func(writer orderapp.Writer) error {
		return writer.PatchOrder(ctx, "logistics-order", orderapp.OrderPatch{TrackingNo: &trackingNo, Carrier: &carrier})
	}); writeErr != nil {
		t.Fatal(writeErr)
	}
	// stored、storedErr 保存补丁后的应用层订单。
	stored, storedErr := repository.GetOrder(ctx, "logistics-order")
	if storedErr != nil {
		t.Fatal(storedErr)
	}
	if stored.TrackingNo != "SF1234567890" || stored.Carrier != "顺丰" {
		t.Fatalf("物流补丁未落库: %+v", stored)
	}

	// cleared 保存显式清空使用的空串。
	cleared := ""
	// clearErr 保存清空补丁写入结果。
	if clearErr := repository.WithTransaction(ctx, func(writer orderapp.Writer) error {
		return writer.PatchOrder(ctx, "logistics-order", orderapp.OrderPatch{TrackingNo: &cleared, Carrier: &cleared})
	}); clearErr != nil {
		t.Fatal(clearErr)
	}
	// afterClear、afterClearErr 保存清空后的应用层订单。
	afterClear, afterClearErr := repository.GetOrder(ctx, "logistics-order")
	if afterClearErr != nil {
		t.Fatal(afterClearErr)
	}
	if afterClear.TrackingNo != "" || afterClear.Carrier != "" {
		t.Fatalf("显式清空未生效: %+v", afterClear)
	}

	// listed、total、listErr 保存列表查询结果，列表行同样必须反映清空后的物流事实。
	listed, total, listErr := repository.ListOrdersForUser(ctx, orderapp.ListFilter{UserID: owner.ID, CookieID: "cid", Limit: 10})
	if listErr != nil || total != 1 || len(listed) != 1 {
		t.Fatalf("列表查询异常: listed=%+v total=%d err=%v", listed, total, listErr)
	}
	if listed[0].TrackingNo != "" || listed[0].Carrier != "" {
		t.Fatalf("列表行未反映清空后的物流事实: %+v", listed[0])
	}
}
