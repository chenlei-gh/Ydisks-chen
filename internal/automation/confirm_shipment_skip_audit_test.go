package automation

import (
	"context"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// TestConfirmShipmentSkippedAuditWhenAutoConsignDisabled 验证自动确认发货关闭时审计明确记录 skipped 而非假成功。
func TestConfirmShipmentSkippedAuditWhenAutoConsignDisabled(t *testing.T) {
	// store、cleanup 分别保存测试数据库仓储与关闭函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 限定本用例内的同步调用。
	ctx := context.Background()
	// admin、adminErr 保存规则所属的测试管理员账号与读取错误。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil || admin == nil {
		t.Fatalf("读取测试管理员失败: %v", adminErr)
	}
	// disabled 表示关闭账号自动确认发货开关。
	disabled := false
	// updateErr 保存关闭自动确认发货开关的错误。
	if _, updateErr := store.Cookies.UpdateSettings(ctx, "cid", db.AccountSettingsUpdate{UserID: admin.ID, AutoConsign: &disabled}); updateErr != nil {
		t.Fatal(updateErr)
	}
	// actions 是含发卡与确认发货的规则动作列表。
	actions := []db.AutomationActionInput{
		catchupCardAction(catchupCard(t, store, admin.ID)),
		{ActionType: ActionConfirmShipment, Enabled: true, SortOrder: 2},
	}
	catchupRule(t, store, admin.ID, "cid", "skip-audit-item", actions)
	// upsertErr 保存写入订单夹具的错误。
	if upsertErr := store.Orders.Upsert(ctx, "skip-audit-order", db.OrderUpsertOpts{
		ItemID: "skip-audit-item", BuyerID: "buyer-1", CookieID: "cid", ChatID: "chat-1",
		OrderStatus: "pending_ship", Quantity: "1", Amount: "9.90", SpecName: "颜色", SpecValue: "黑",
	}); upsertErr != nil {
		t.Fatal(upsertErr)
	}
	// client 记录平台确认发货调用次数，期望为 0。
	client := &fakeMTop{consignOk: true, consignRet: []string{"SUCCESS::调用成功"}}
	// sender 记录发货消息发送结果。
	sender := &testSender{}
	// center 是注入平台替身的自动化中心。
	center := NewWithDependencies(store, testSenderProvider{sender: sender}, nil, CenterDependencies{MTop: client})
	// task 是明确的卖家侧付款事件。
	task := Task{Source: "ws", AccountID: "cid", OrderRole: OrderRoleSeller, TriggerType: TriggerOrderPaid, ChatID: "chat-1", OrderID: "skip-audit-order", ItemID: "skip-audit-item", BuyerID: "buyer-1"}
	// handleErr 保存付款事件处理返回的错误。
	if handleErr := center.HandleTask(ctx, task); handleErr != nil {
		t.Fatalf("付款事件处理失败: %v", handleErr)
	}
	if len(sender.texts) != 1 {
		t.Fatalf("应照常发送一次发货内容: %v", sender.texts)
	}
	if client.consignCalls != 0 {
		t.Fatalf("自动确认发货关闭时不应调用平台确认接口，实际=%d", client.consignCalls)
	}
	// page、listErr 保存该订单的审计事件分页结果及查询错误。
	page, listErr := store.Automation.ListAuditEvents(ctx, db.AutomationAuditQuery{UserID: admin.ID, Search: "skip-audit-order", Limit: 20})
	if listErr != nil {
		t.Fatalf("查询审计事件失败: %v", listErr)
	}
	// foundSkipped 标记是否找到被准确记录为 skipped 的确认发货事件。
	foundSkipped := false
	// event 表示当前检查的单条审计事件。
	for _, event := range page.Events {
		if event.ActionType != ActionConfirmShipment {
			continue
		}
		if event.EventType == auditEventActionSucceeded || event.Status == db.AuditStatusSuccess {
			t.Fatalf("未调用平台确认发货时不应记为成功: %+v", event)
		}
		if event.EventType == auditEventSkipped && event.Status == db.AuditStatusSkipped && strings.Contains(event.Reason, "未开启自动确认发货") {
			foundSkipped = true
		}
	}
	if !foundSkipped {
		t.Fatalf("未找到记录为 skipped 的确认发货审计事件，events=%+v", page.Events)
	}
}
