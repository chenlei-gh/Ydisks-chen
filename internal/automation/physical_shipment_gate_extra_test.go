package automation

import (
	"context"
	"strings"
	"testing"
)

// TestVirtualShipmentBlockReasonCoversAccountMismatchAndDropshipEdges 覆盖归属不一致与直发单号/查询异常分支。
func TestVirtualShipmentBlockReasonCoversAccountMismatchAndDropshipEdges(t *testing.T) {
	// fixture、center、cleanup 保存门禁夹具、自动化中心及清理函数；此处直接使用 store 调用纯查询门禁。
	fixture, _, cleanup := newPhysicalGateFixture(t)
	defer cleanup()
	// ctx 是门禁查询共用的上下文。
	ctx := context.Background()

	// 账号归属不一致时必须在查询外部事实前拦下。
	seedPhysicalGateOrder(t, fixture, "gate-mismatch-owner", "cid", "item-plain", "")
	// mismatchReason 保存请求账号与订单账号不一致时的拦截原因。
	mismatchReason := VirtualShipmentBlockReason(ctx, fixture.store, "other-cid", "gate-mismatch-owner")
	if !strings.Contains(mismatchReason, "订单账号与当前请求账号不一致") {
		t.Fatalf("账号归属不一致必须拦下并说明原因，实际: %s", mismatchReason)
	}

	// 启用中直发映射已登记运单号时，因未接入实物发货接口仍须拦下且文案不同。
	seedPhysicalGateOrder(t, fixture, "gate-ds-with-tracking", "cid", "item-ds-tracked", "YT1234567890")
	execGapSQL(t, fixture.store, `INSERT INTO item_info (cookie_id, item_id, item_title, postage_mode) VALUES ('cid', 'item-ds-tracked', '直发已录单号测试品', 'none')`)
	execGapSQL(t, fixture.store, `INSERT INTO resale_dropship_listings (user_id, offer_id, cookie_id, item_id, enabled) VALUES (1, 1, 'cid', 'item-ds-tracked', 1)`)
	// trackedReason 保存已登记运单号的直发订单拦截原因。
	trackedReason := VirtualShipmentBlockReason(ctx, fixture.store, "cid", "gate-ds-with-tracking")
	if !strings.Contains(trackedReason, "厂家直发订单暂未接入真实实物物流发货接口") {
		t.Fatalf("直发订单有单号但未接实物接口仍须拦下，实际: %s", trackedReason)
	}

	// 丢弃直发映射表触发非哨兵读取错误，验证门禁「无法核实即拦截」。
	execGapSQL(t, fixture.store, `DROP TABLE resale_dropship_listings`)
	// unreadableReason 保存直发映射表不可读时的拦截原因。
	unreadableReason := VirtualShipmentBlockReason(ctx, fixture.store, "cid", "gate-ds-with-tracking")
	if !strings.Contains(unreadableReason, "查询直发映射失败") {
		t.Fatalf("直发映射查询失败必须按无法核实拦下，实际: %s", unreadableReason)
	}
}
