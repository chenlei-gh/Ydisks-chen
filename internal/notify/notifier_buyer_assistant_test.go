package notify

import (
	"context"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// buyerAssistantOutboxRow 保存采购助手通知写入 outbox 后用于断言的非敏感列。
type buyerAssistantOutboxRow struct {
	// eventType 是 outbox 记录的实际入队事件类别。
	eventType string
	// body 是格式化后的通知正文。
	body string
	// idempotencyKey 是业务幂等键。
	idempotencyKey string
}

// countBuyerAssistantOutbox 返回当前 outbox 总行数，用于断言幂等去重与空键跳过。
func countBuyerAssistantOutbox(t *testing.T, s *db.Store) int {
	t.Helper()
	// count 保存 outbox 行数统计结果。
	var count int
	// err 保存行数统计失败原因。
	err := s.DB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM notification_outbox`).Scan(&count)
	if err != nil {
		t.Fatalf("统计 outbox: %v", err)
	}
	return count
}

// loadBuyerAssistantOutboxRows 读取 outbox 全部行的事件类型、正文与幂等键。
func loadBuyerAssistantOutboxRows(t *testing.T, s *db.Store) []buyerAssistantOutboxRow {
	t.Helper()
	// rows、err 保存 outbox 查询游标与查询错误。
	rows, err := s.DB.QueryContext(context.Background(), `SELECT event_type,body,idempotency_key FROM notification_outbox ORDER BY id`)
	if err != nil {
		t.Fatalf("查询 outbox: %v", err)
	}
	defer rows.Close()
	// items 保存扫描出的 outbox 行。
	var items []buyerAssistantOutboxRow
	// 逐行扫描 outbox 游标，直到所有记录读取完毕。
	for rows.Next() {
		// row 是当前扫描出的 outbox 行。
		var row buyerAssistantOutboxRow
		// scanErr 保存当前行的字段扫描错误。
		if scanErr := rows.Scan(&row.eventType, &row.body, &row.idempotencyKey); scanErr != nil {
			t.Fatalf("扫描 outbox: %v", scanErr)
		}
		items = append(items, row)
	}
	// rowsNextErr 保存游标遍历结束后的延迟错误。
	if rowsNextErr := rows.Err(); rowsNextErr != nil {
		t.Fatalf("遍历 outbox: %v", rowsNextErr)
	}
	return items
}

// TestNotifyAccountEventToOutboxNilNotifierDoesNotPanic 验证 nil 通知器调用 outbox 入队不 panic。
func TestNotifyAccountEventToOutboxNilNotifierDoesNotPanic(t *testing.T) {
	// n 是未初始化的通知器。
	var n *Notifier
	n.NotifyAccountEventToOutbox(context.Background(), NotificationEvent{AccountID: "cid", Type: EventDeliveryResult, Title: "标题"}, "buyer-key-nil")
}

// TestNotifyAccountEventToOutboxSkipsBlankIdempotencyKey 验证空或纯空白幂等键不写入 outbox。
func TestNotifyAccountEventToOutboxSkipsBlankIdempotencyKey(t *testing.T) {
	// s、cleanup 是预置账号行的隔离通知仓储。
	s, cleanup := newNotifyStoreBare(t)
	defer cleanup()
	addWebhookChannel(t, s, "cid", "采购助手渠道", "https://hook.example.test/buyer")
	// n 是绑定测试账号的通知器。
	n := New("cid", s, nilLogger())
	// keys 列出应被跳过的幂等键。
	for _, key := range []string{"", "   ", "\t "} {
		n.NotifyAccountEventToOutbox(context.Background(), NotificationEvent{AccountID: "cid", Type: EventDeliveryResult, Level: "info", Title: "采购完成", Body: "已按目标完成"}, key)
	}
	// count 保存空幂等键调用后的 outbox 行数；必须保持为 0。
	// count 保存空幂等键调用后的 outbox 行数；必须保持为 0。
	if count := countBuyerAssistantOutbox(t, s); count != 0 {
		t.Fatalf("空幂等键不应写入 outbox，实际 %d 行", count)
	}
}

// TestNotifyAccountEventToOutboxWritesOnceAndDeduplicates 验证正常写入一行、正文不含预算数字，且同键（含首尾空白归一化）不重复入队。
func TestNotifyAccountEventToOutboxWritesOnceAndDeduplicates(t *testing.T) {
	// s、cleanup 是预置账号行的隔离通知仓储。
	s, cleanup := newNotifyStoreBare(t)
	defer cleanup()
	addWebhookChannel(t, s, "cid", "采购助手渠道", "https://hook.example.test/buyer")
	// n 是绑定测试账号的通知器。
	n := New("cid", s, nilLogger())
	// ev 是不含预算数字的采购完成事件。
	ev := NotificationEvent{AccountID: "cid", Type: EventDeliveryResult, Level: "info", Title: "采购助手已完成沟通", Body: "卖家已确认商品成色与发货方式"}
	n.NotifyAccountEventToOutbox(context.Background(), ev, "buyer-key-1")
	// count 保存首次写入后的 outbox 行数；正常写入应恰好产生 1 行。
	if count := countBuyerAssistantOutbox(t, s); count != 1 {
		t.Fatalf("首次写入应产生 1 行，实际 %d", count)
	}
	// rows 保存首次写入后的 outbox 行。
	rows := loadBuyerAssistantOutboxRows(t, s)
	if rows[0].eventType != EventDeliveryResult || rows[0].idempotencyKey != "buyer-key-1" {
		t.Fatalf("outbox 行字段错误: %+v", rows[0])
	}
	if !strings.Contains(rows[0].body, "卖家已确认商品成色与发货方式") {
		t.Fatalf("正文应包含事件内容: %q", rows[0].body)
	}
	if strings.Contains(rows[0].body, "150000") {
		t.Fatalf("正文不应包含预算数字: %q", rows[0].body)
	}

	n.NotifyAccountEventToOutbox(context.Background(), ev, "buyer-key-1")
	n.NotifyAccountEventToOutbox(context.Background(), ev, " buyer-key-1 ")
	// count 保存同键重复调用后的 outbox 行数；幂等去重应使其保持为 1。
	if count := countBuyerAssistantOutbox(t, s); count != 1 {
		t.Fatalf("同幂等键重复调用不应新增行，实际 %d", count)
	}
}

// TestNotifyAccountEventToOutboxSkipsWhenNoEligibleChannel 验证账号没有匹配订阅渠道时不写入 outbox。
func TestNotifyAccountEventToOutboxSkipsWhenNoEligibleChannel(t *testing.T) {
	// s、cleanup 是预置账号行的隔离通知仓储。
	s, cleanup := newNotifyStoreBare(t)
	defer cleanup()
	// n 是没有任何渠道绑定的通知器。
	n := New("cid", s, nilLogger())
	n.NotifyAccountEventToOutbox(context.Background(), NotificationEvent{AccountID: "cid", Type: EventManualInterventionRequired, Level: "warning", Title: "需要人工处理"}, "buyer-key-no-channel")
	// count 保存空幂等键调用后的 outbox 行数；必须保持为 0。
	// count 保存无匹配渠道调用后的 outbox 行数；没有订阅渠道时必须为 0。
	if count := countBuyerAssistantOutbox(t, s); count != 0 {
		t.Fatalf("无匹配渠道时不应写入 outbox，实际 %d", count)
	}
}
