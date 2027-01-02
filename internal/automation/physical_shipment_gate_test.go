package automation

import (
	"context"
	"errors"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// physicalGateProbe 记录发货单号门禁发出的人工处理通知，用于断言拦下时的动作名、原因和幂等键。
type physicalGateProbe struct {
	// calls 保存人工处理通知被调用的次数。
	calls int
	// action、reason、idempotencyKey 保存最后一次通知的动作名、原因和幂等键。
	action, reason, idempotencyKey string
	// contextCanceled 记录通知入队上下文是否已被取消；门禁通知必须在独立预算内完成。
	contextCanceled bool
}

// NotifyManualIntervention 记录发货单号门禁的人工处理通知参数。
func (p *physicalGateProbe) NotifyManualIntervention(ctx context.Context, _, _, _, _, _, action, reason, _, idempotencyKey string) {
	p.calls++
	p.action = action
	p.reason = reason
	p.idempotencyKey = idempotencyKey
	p.contextCanceled = ctx.Err() != nil
}

// NotifyAutomationRun 满足 Notifier 接口的兼容入口；门禁通知不经过该入口，调用次数应始终为零。
func (p *physicalGateProbe) NotifyAutomationRun(context.Context, int64, string, string, string, string, string, string) {
	p.calls++
}

// physicalGateFixture 保存发货单号门禁测试共用的数据库、账号和采购单事实。
type physicalGateFixture struct {
	// store 是门禁读取订单与采购单事实的测试数据库。
	store *db.Store
	// userID 是采购单归属用户的主键。
	userID int64
	// probe 记录门禁发出的人工处理通知。
	probe *physicalGateProbe
	// mtop 是记录确认发货调用次数的内存协议客户端。
	mtop *fakeMTop
}

// newPhysicalGateFixture 构造开启自动确认发货的账号、已上架的转卖采购单和注入探针的自动化中心。
func newPhysicalGateFixture(t *testing.T) (*physicalGateFixture, *Center, func()) {
	t.Helper()
	// store、cleanup 保存测试数据库及其清理函数。
	store, cleanup := newAutomationTestStore(t)
	// ctx 是夹具写入事实共用的上下文。
	ctx := context.Background()
	// admin 是采购单归属用户。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		cleanup()
		t.Fatalf("读取夹具用户失败: %v", adminErr)
	}
	// probe 保存门禁通知探针。
	probe := &physicalGateProbe{}
	// mtopClient 保存记录平台确认发货调用次数的内存协议客户端。
	mtopClient := &fakeMTop{consignOk: true, consignRet: []string{"SUCCESS::调用成功"}}
	// center 是注入探针通知器与内存协议客户端的自动化中心。
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{
		MTop:     mtopClient,
		Notifier: probe,
	})
	// fixture 汇总夹具事实供各测试复用。
	fixture := &physicalGateFixture{store: store, userID: admin.ID, probe: probe, mtop: mtopClient}
	return fixture, center, cleanup
}

// seedPhysicalListedPurchase 写入一条已上架的转卖采购单，使指定账号下的指定商品被判定为转卖实物。
func seedPhysicalListedPurchase(t *testing.T, fixture *physicalGateFixture, cookieID, itemID string) int64 {
	t.Helper()
	// purchaseID 是新采购单主键；createErr 是写入错误。
	purchaseID, createErr := fixture.store.ResalePurchases.Create(context.Background(), db.ResalePurchase{
		UserID:          fixture.userID,
		SourceItemID:    "source-" + itemID,
		Title:           "转卖实物 " + itemID,
		BuyPriceCents:   10000,
		FloorPriceCents: 12000,
		Status:          "listed",
		ListedCookieID:  cookieID,
		ListedItemID:    itemID,
	})
	if createErr != nil {
		t.Fatalf("写入转卖采购单失败: %v", createErr)
	}
	return purchaseID
}

// seedPhysicalGateOrder 写入一条待发货订单；trackingNo 为空串表示尚未登记快递单号。
func seedPhysicalGateOrder(t *testing.T, fixture *physicalGateFixture, orderID, cookieID, itemID, trackingNo string) {
	t.Helper()
	// ctx 是订单事实写入共用的上下文。
	ctx := context.Background()
	// upsertErr 保存订单占位写入错误。
	if upsertErr := fixture.store.Orders.Upsert(ctx, orderID, db.OrderUpsertOpts{
		CookieID: cookieID, ItemID: itemID, BuyerID: "buyer", ChatID: "chat",
		OrderStatus: "pending_ship", Quantity: "1", Amount: "199.00",
	}); upsertErr != nil {
		t.Fatalf("写入订单事实失败: %v", upsertErr)
	}
	if trackingNo == "" {
		return
	}
	// patchErr 保存快递单号写入错误；指针形式区分「未提供」与「显式清空」。
	if patchErr := fixture.store.Orders.Patch(ctx, orderID, db.OrderPatch{TrackingNo: &trackingNo}); patchErr != nil {
		t.Fatalf("写入快递单号失败: %v", patchErr)
	}
}

// TestPhysicalShipmentGateBlocksListedOrderWithoutTrackingNo 验证已上架转卖实物订单未登记快递单号时被拦下，且不触碰平台接口。
func TestPhysicalShipmentGateBlocksListedOrderWithoutTrackingNo(t *testing.T) {
	// fixture、center、cleanup 保存门禁夹具、自动化中心及清理函数。
	fixture, center, cleanup := newPhysicalGateFixture(t)
	defer cleanup()
	// ctx 是确认发货共用的上下文。
	ctx := context.Background()
	seedPhysicalListedPurchase(t, fixture, "cid", "physical-item")
	seedPhysicalGateOrder(t, fixture, "gate-blocked", "cid", "physical-item", "")
	// gateErr 保存门禁拦下结果；必须包装 errActionNotPerformed 表示外部动作确定未执行。
	gateErr := center.confirmShipment(ctx, Task{AccountID: "cid", OrderID: "gate-blocked", ItemID: "physical-item"})
	if !errors.Is(gateErr, errActionNotPerformed) {
		t.Fatalf("未登记单号的实物订单应被拦下: %v", gateErr)
	}
	if !strings.Contains(gateErr.Error(), "尚未登记快递单号") {
		t.Fatalf("拦下原因应说明缺少快递单号: %v", gateErr)
	}
	// 拦下时不得调用平台确认发货接口。
	if fixture.mtop.consignCalls != 0 {
		t.Fatalf("门禁拦下后不得调用平台确认发货: calls=%d", fixture.mtop.consignCalls)
	}
	// order、orderErr 保存拦下后的订单事实；订单状态必须保持待发货不变。
	order, orderErr := fixture.store.Orders.Get(ctx, "gate-blocked")
	if orderErr != nil {
		t.Fatalf("读取订单事实失败: %v", orderErr)
	}
	if order.OrderStatus != "pending_ship" || order.SystemShipped {
		t.Fatalf("拦下不得修改订单状态: status=%q system_shipped=%v", order.OrderStatus, order.SystemShipped)
	}
	// 拦下必须发送一次人工处理通知，且幂等键由账号与订单号稳定构成。
	if fixture.probe.calls != 1 {
		t.Fatalf("拦下应发送一次人工处理通知: calls=%d", fixture.probe.calls)
	}
	if fixture.probe.action != physicalShipmentGateAction {
		t.Fatalf("通知动作名错误: %q", fixture.probe.action)
	}
	if fixture.probe.idempotencyKey != "physical-tracking:cid:gate-blocked" {
		t.Fatalf("通知幂等键必须稳定且不含随机值: %q", fixture.probe.idempotencyKey)
	}
	if fixture.probe.contextCanceled {
		t.Fatal("门禁通知必须使用独立补偿上下文，不得被动作上下文取消")
	}
}

// TestPhysicalShipmentGateBlocksListedOrderWithTrackingNo 验证尚未接入实物物流发货接口前，即使已登记快递单号也必须拦下，避免误调虚拟发货 consign.dummy。
func TestPhysicalShipmentGateBlocksListedOrderWithTrackingNo(t *testing.T) {
	// fixture、center、cleanup 保存门禁夹具、自动化中心及清理函数。
	fixture, center, cleanup := newPhysicalGateFixture(t)
	defer cleanup()
	// ctx 是确认发货共用的上下文。
	ctx := context.Background()
	seedPhysicalListedPurchase(t, fixture, "cid", "physical-item")
	seedPhysicalGateOrder(t, fixture, "gate-blocked-with-tracking", "cid", "physical-item", "SF1234567890")
	// gateErr 保存门禁拦下结果；必须包装 errActionNotPerformed 表示未调用虚拟发货接口。
	gateErr := center.confirmShipment(ctx, Task{AccountID: "cid", OrderID: "gate-blocked-with-tracking", ItemID: "physical-item"})
	if !errors.Is(gateErr, errActionNotPerformed) {
		t.Fatalf("未接入实物物流接口前，已登记单号的实物订单也应被拦下: %v", gateErr)
	}
	if !strings.Contains(gateErr.Error(), "暂未接入实物物流发货接口") {
		t.Fatalf("拦下原因应说明尚未接入实物物流发货接口: %v", gateErr)
	}
	if fixture.mtop.consignCalls != 0 {
		t.Fatalf("拦下后不得调用虚拟确认发货接口: calls=%d", fixture.mtop.consignCalls)
	}
	if fixture.probe.calls != 1 {
		t.Fatalf("拦下应发送一次人工处理通知: calls=%d", fixture.probe.calls)
	}
	// order、orderErr 保存拦下后的订单事实；状态必须保持 pending_ship 不变。
	order, orderErr := fixture.store.Orders.Get(ctx, "gate-blocked-with-tracking")
	if orderErr != nil || order.SystemShipped || order.OrderStatus != "pending_ship" {
		t.Fatalf("拦下不得写入发货事实: order=%+v err=%v", order, orderErr)
	}
}

// markVirtualItemPostageNone 在测试数据库中把指定商品标记为「无需邮寄」(none)，以通过严格安全实物发货门禁。
func markVirtualItemPostageNone(t *testing.T, store *db.Store, cookieID, itemID string) {
	t.Helper()
	// err 保存测试商品写入结果；使用 Upsert 兼容重复调用且保留已有商品信息。
	if err := store.Items.Upsert(context.Background(), &db.ItemInfoRow{
		CookieID:    cookieID,
		ItemID:      itemID,
		ItemTitle:   "测试虚拟商品",
		ItemPrice:   "9.90",
		PostageMode: "none",
	}); err != nil {
		t.Fatalf("标记测试虚拟商品为无需邮寄失败(%s/%s): %v", cookieID, itemID, err)
	}
}

// seedConfirmableVirtualOrder 写入满足严格门禁前置条件的虚拟商品与本地待发货订单，供验证确认发货下游行为的测试复用。
func seedConfirmableVirtualOrder(t *testing.T, store *db.Store, cookieID, orderID, itemID string) {
	t.Helper()
	markVirtualItemPostageNone(t, store, cookieID, itemID)
	// upsertErr 保存测试订单占位写入错误。
	if upsertErr := store.Orders.Upsert(context.Background(), orderID, db.OrderUpsertOpts{
		CookieID: cookieID, ItemID: itemID, BuyerID: "buyer", ChatID: "chat", OrderStatus: "pending_ship",
	}); upsertErr != nil {
		t.Fatalf("写入测试虚拟订单失败(%s/%s): %v", cookieID, orderID, upsertErr)
	}
}

// TestPhysicalShipmentGateKeepsVirtualOrderUnchanged 验证未关联转卖采购单且已标记无需邮寄的虚拟卡密订单完全不受门禁影响。
func TestPhysicalShipmentGateKeepsVirtualOrderUnchanged(t *testing.T) {
	// fixture、center、cleanup 保存门禁夹具、自动化中心及清理函数。
	fixture, center, cleanup := newPhysicalGateFixture(t)
	defer cleanup()
	// ctx 是确认发货共用的上下文。
	ctx := context.Background()
	seedPhysicalListedPurchase(t, fixture, "cid", "physical-item")
	markVirtualItemPostageNone(t, fixture.store, "cid", "virtual-item")
	seedPhysicalGateOrder(t, fixture, "virtual-order", "cid", "virtual-item", "")
	// confirmErr 保存虚拟订单确认发货结果；未命中采购单且已标记无需邮寄必须直接放行。
	if confirmErr := center.confirmShipment(ctx, Task{AccountID: "cid", OrderID: "virtual-order", ItemID: "virtual-item"}); confirmErr != nil {
		t.Fatalf("已标记无需邮寄的虚拟卡密订单不得受门禁影响: %v", confirmErr)
	}
	if fixture.mtop.consignCalls != 1 {
		t.Fatalf("虚拟订单应调用一次平台确认发货: calls=%d", fixture.mtop.consignCalls)
	}
	if fixture.probe.calls != 0 {
		t.Fatalf("虚拟订单不得发送人工处理通知: calls=%d", fixture.probe.calls)
	}
}

// TestPhysicalShipmentGateIgnoresTaskItemID 验证门禁只信任本地订单事实的商品标识，任务快照里的过期标识不能绕过门禁。
func TestPhysicalShipmentGateIgnoresTaskItemID(t *testing.T) {
	// fixture、center、cleanup 保存门禁夹具、自动化中心及清理函数。
	fixture, center, cleanup := newPhysicalGateFixture(t)
	defer cleanup()
	// ctx 是确认发货共用的上下文。
	ctx := context.Background()
	seedPhysicalListedPurchase(t, fixture, "cid", "physical-item")
	seedPhysicalGateOrder(t, fixture, "stale-task-item", "cid", "physical-item", "")
	// gateErr 保存门禁拦下结果；任务快照故意携带一个不存在的商品标识。
	gateErr := center.confirmShipment(ctx, Task{AccountID: "cid", OrderID: "stale-task-item", ItemID: "virtual-item"})
	if !errors.Is(gateErr, errActionNotPerformed) {
		t.Fatalf("任务快照的商品标识不得绕过门禁: %v", gateErr)
	}
	if fixture.mtop.consignCalls != 0 {
		t.Fatalf("拦下后不得调用平台确认发货: calls=%d", fixture.mtop.consignCalls)
	}
}

// TestPhysicalShipmentGateBlocksMissingOrderRow 验证本地订单不存在时无法核实是否无需邮寄，门禁必须拦下并发送人工处理通知。
func TestPhysicalShipmentGateBlocksMissingOrderRow(t *testing.T) {
	// fixture、center、cleanup 保存门禁夹具、自动化中心及清理函数。
	fixture, center, cleanup := newPhysicalGateFixture(t)
	defer cleanup()
	// ctx 是确认发货共用的上下文。
	ctx := context.Background()
	seedPhysicalListedPurchase(t, fixture, "cid", "physical-item")
	// confirmErr 保存订单行缺失时的确认发货结果；无法核实时必须拦下。
	confirmErr := center.confirmShipment(ctx, Task{AccountID: "cid", OrderID: "absent-order", ItemID: "physical-item"})
	if !errors.Is(confirmErr, errActionNotPerformed) {
		t.Fatalf("本地订单不存在时门禁必须拦下: %v", confirmErr)
	}
	if !strings.Contains(confirmErr.Error(), "本地订单不存在") {
		t.Fatalf("拦下原因应说明本地订单不存在: %v", confirmErr)
	}
	if fixture.mtop.consignCalls != 0 {
		t.Fatalf("拦下后不得调用平台确认发货: calls=%d", fixture.mtop.consignCalls)
	}
	if fixture.probe.calls != 1 {
		t.Fatalf("拦下后应发送一次人工处理通知: calls=%d", fixture.probe.calls)
	}
}

// TestPhysicalShipmentGateBlocksOnUnreadableOrderFact 验证订单读取失败（数据库故障）时按无法核实拦下并通知，绝不放行。
// 直接调用门禁入口：确认发货前置的账号开关读取也会因数据库关闭而先失败，无法覆盖到门禁本身。
func TestPhysicalShipmentGateBlocksOnUnreadableOrderFact(t *testing.T) {
	// fixture、center、cleanup 保存门禁夹具、自动化中心及清理函数。
	fixture, center, cleanup := newPhysicalGateFixture(t)
	defer cleanup()
	// ctx 是门禁调用共用的上下文。
	ctx := context.Background()
	seedPhysicalListedPurchase(t, fixture, "cid", "physical-item")
	seedPhysicalGateOrder(t, fixture, "unreadable-order", "cid", "physical-item", "SF1234567890")
	// closeErr 保存关闭数据库连接的错误；关闭后订单读取会返回非 ErrNotFound 的基础设施错误。
	if closeErr := fixture.store.DB.Close(); closeErr != nil {
		t.Fatalf("关闭测试数据库失败: %v", closeErr)
	}
	// gateErr 保存门禁拦下结果。
	gateErr := center.actions.ensurePhysicalOrderHasTrackingNo(ctx, Task{AccountID: "cid", OrderID: "unreadable-order"})
	if !errors.Is(gateErr, errActionNotPerformed) {
		t.Fatalf("订单读取失败必须拦下而不是放行: %v", gateErr)
	}
	if !strings.Contains(gateErr.Error(), "读取订单失败") {
		t.Fatalf("拦下原因应说明订单读取失败: %v", gateErr)
	}
	if fixture.probe.calls != 1 {
		t.Fatalf("无法核实时应发送一次人工处理通知: calls=%d", fixture.probe.calls)
	}
	if fixture.mtop.consignCalls != 0 {
		t.Fatalf("拦下后不得调用平台确认发货: calls=%d", fixture.mtop.consignCalls)
	}
}

// TestPhysicalShipmentGateBlocksOrderWithoutItemIdentity 验证订单缺少上架账号或商品标识时无法核实邮费模式，门禁必须拦下并通知。
func TestPhysicalShipmentGateBlocksOrderWithoutItemIdentity(t *testing.T) {
	// fixture、center、cleanup 保存门禁夹具、自动化中心及清理函数。
	fixture, center, cleanup := newPhysicalGateFixture(t)
	defer cleanup()
	// ctx 是确认发货共用的上下文。
	ctx := context.Background()
	seedPhysicalListedPurchase(t, fixture, "cid", "physical-item")
	// upsertErr 保存缺少商品标识的订单写入错误。
	if upsertErr := fixture.store.Orders.Upsert(ctx, "identity-less", db.OrderUpsertOpts{
		CookieID: "cid", BuyerID: "buyer", OrderStatus: "pending_ship",
	}); upsertErr != nil {
		t.Fatalf("写入订单事实失败: %v", upsertErr)
	}
	// confirmErr 保存缺少商品标识时的确认发货结果。
	confirmErr := center.confirmShipment(ctx, Task{AccountID: "cid", OrderID: "identity-less"})
	if !errors.Is(confirmErr, errActionNotPerformed) {
		t.Fatalf("缺少商品标识的订单无法核实邮费模式，门禁必须拦下: %v", confirmErr)
	}
	if !strings.Contains(confirmErr.Error(), "缺少账号或商品标识") {
		t.Fatalf("拦下原因应说明缺少账号或商品标识: %v", confirmErr)
	}
	if fixture.mtop.consignCalls != 0 {
		t.Fatalf("拦下后不得调用平台确认发货: calls=%d", fixture.mtop.consignCalls)
	}
	if fixture.probe.calls != 1 {
		t.Fatalf("拦下后应发送一次人工处理通知: calls=%d", fixture.probe.calls)
	}
}

// TestPhysicalShipmentGateBlocksManualFullDelivery 验证人工「完整发货」(ForceConfirmShipment) 也必须经过实物发货门禁，杜绝误调虚拟确认发货接口。
func TestPhysicalShipmentGateBlocksManualFullDelivery(t *testing.T) {
	// fixture、center、cleanup 保存门禁夹具、自动化中心及清理函数。
	fixture, center, cleanup := newPhysicalGateFixture(t)
	defer cleanup()
	// ctx 是确认发货共用的上下文。
	ctx := context.Background()
	seedPhysicalListedPurchase(t, fixture, "cid", "physical-item")
	seedPhysicalGateOrder(t, fixture, "manual-order", "cid", "physical-item", "")
	// gateErr 保存人工完整发货被门禁拦下的错误；ForceConfirmShipment 不得绕过门禁。
	gateErr := center.confirmShipment(ctx, Task{
		AccountID: "cid", OrderID: "manual-order", ItemID: "physical-item", ForceConfirmShipment: true,
	})
	if !errors.Is(gateErr, errActionNotPerformed) {
		t.Fatalf("人工完整发货不得绕过实物门禁: %v", gateErr)
	}
	if fixture.mtop.consignCalls != 0 {
		t.Fatalf("拦下后不得调用平台确认发货: calls=%d", fixture.mtop.consignCalls)
	}
	if fixture.probe.calls != 1 {
		t.Fatalf("拦下后应发送一次人工处理通知: calls=%d", fixture.probe.calls)
	}
}

// TestPhysicalShipmentGateIdempotencyKeyIsStable 验证同一账号同一订单重复触发门禁时幂等键完全一致，跨订单不互相污染。
func TestPhysicalShipmentGateIdempotencyKeyIsStable(t *testing.T) {
	// fixture、center、cleanup 保存门禁夹具、自动化中心及清理函数。
	fixture, center, cleanup := newPhysicalGateFixture(t)
	defer cleanup()
	// ctx 是确认发货共用的上下文。
	ctx := context.Background()
	seedPhysicalListedPurchase(t, fixture, "cid", "physical-item")
	seedPhysicalGateOrder(t, fixture, "repeat-order", "cid", "physical-item", "")
	seedPhysicalGateOrder(t, fixture, "other-order", "cid", "physical-item", "")
	// firstErr 保存同一订单第一次拦下的错误，用于确认门禁稳定拦下。
	firstErr := center.confirmShipment(ctx, Task{AccountID: "cid", OrderID: "repeat-order"})
	// secondErr 保存同一订单第二次拦下的错误，用于确认重复触发仍然拦下。
	secondErr := center.confirmShipment(ctx, Task{AccountID: "cid", OrderID: "repeat-order"})
	// otherErr 保存另一个订单拦下的错误，用于确认跨订单不互相污染。
	otherErr := center.confirmShipment(ctx, Task{AccountID: "cid", OrderID: "other-order"})
	if !errors.Is(firstErr, errActionNotPerformed) || !errors.Is(secondErr, errActionNotPerformed) || !errors.Is(otherErr, errActionNotPerformed) {
		t.Fatalf("三次拦下都必须是确定未执行: %v / %v / %v", firstErr, secondErr, otherErr)
	}
	if fixture.probe.calls != 3 {
		t.Fatalf("每次拦下都应发出通知，幂等去重由通知链路负责: calls=%d", fixture.probe.calls)
	}
	// repeatKey 是 repeat-order 的预期幂等键。
	repeatKey := physicalShipmentGateKeyPrefix + "cid:repeat-order"
	// otherKey 是 other-order 的预期幂等键。
	otherKey := physicalShipmentGateKeyPrefix + "cid:other-order"
	if repeatKey == otherKey {
		t.Fatal("不同订单的幂等键不得相同")
	}
	if fixture.probe.idempotencyKey != otherKey {
		t.Fatalf("最后一次通知幂等键应为 other-order: %q", fixture.probe.idempotencyKey)
	}
}

// TestPhysicalShipmentGateBlocksWhenStorageMissing 验证仓储未初始化时按无法核实拦下，且通知闭包缺失时只拦下不 panic。
func TestPhysicalShipmentGateBlocksWhenStorageMissing(t *testing.T) {
	// ctx 是门禁调用共用的上下文。
	ctx := context.Background()
	// task 保存一个带订单号的最小发货任务。
	task := Task{AccountID: "cid", OrderID: "no-storage-order"}
	// cases 保存仓储缺失与通知闭包缺失的组合；执行器必须以指针传递，避免复制内含同步原语的结构体。
	cases := []struct {
		// name 是子测试名称。
		name string
		// executor 是待验证的动作执行器指针。
		executor *automationActionExecutor
	}{
		{name: "仓储整体缺失", executor: &automationActionExecutor{}},
		{name: "订单仓储缺失", executor: &automationActionExecutor{store: &db.Store{}}},
		{name: "采购单仓储缺失", executor: &automationActionExecutor{store: &db.Store{Orders: &db.Orders{}}}},
		{name: "商品仓储缺失", executor: &automationActionExecutor{store: &db.Store{Orders: &db.Orders{}, ResalePurchases: &db.ResalePurchases{}}}},
	}
	// caseItem 保存当前子测试的名称与执行器。
	for _, caseItem := range cases {
		// caseErr 保存门禁拦下结果；通知闭包为零值，必须只拦下不 panic。
		caseErr := caseItem.executor.ensurePhysicalOrderHasTrackingNo(ctx, task)
		if !errors.Is(caseErr, errActionNotPerformed) {
			t.Fatalf("%s 应拦下而不是放行: %v", caseItem.name, caseErr)
		}
		if !strings.Contains(caseErr.Error(), "仓储未初始化") {
			t.Fatalf("%s 拦下原因应说明仓储未初始化: %v", caseItem.name, caseErr)
		}
	}
}

// TestPhysicalShipmentGateTreatsBlankTrackingNoAsMissing 验证只含空白字符的快递单号视为尚未登记。
func TestPhysicalShipmentGateTreatsBlankTrackingNoAsMissing(t *testing.T) {
	// fixture、center、cleanup 保存门禁夹具、自动化中心及清理函数。
	fixture, center, cleanup := newPhysicalGateFixture(t)
	defer cleanup()
	// ctx 是确认发货共用的上下文。
	ctx := context.Background()
	seedPhysicalListedPurchase(t, fixture, "cid", "physical-item")
	seedPhysicalGateOrder(t, fixture, "blank-tracking", "cid", "physical-item", "   ")
	// gateErr 保存门禁拦下结果。
	gateErr := center.confirmShipment(ctx, Task{AccountID: "cid", OrderID: "blank-tracking"})
	if !errors.Is(gateErr, errActionNotPerformed) {
		t.Fatalf("空白快递单号应视为尚未登记: %v", gateErr)
	}
	if fixture.mtop.consignCalls != 0 {
		t.Fatalf("拦下后不得调用平台确认发货: calls=%d", fixture.mtop.consignCalls)
	}
}

// TestPhysicalShipmentGateBlocksOnUnreadablePurchaseFact 验证转卖采购单查询失败时按无法核实拦下并通知，绝不放行。
// 订单已登记快递单号且订单读取正常：只有采购单存在性查询报错才能进入该分支，
// 否则门禁会在「订单读取失败」分支就被拦下，无法证明采购单查询错误也被拦住。
func TestPhysicalShipmentGateBlocksOnUnreadablePurchaseFact(t *testing.T) {
	// fixture、center、cleanup 保存门禁夹具、自动化中心及清理函数。
	fixture, center, cleanup := newPhysicalGateFixture(t)
	defer cleanup()
	// ctx 是门禁调用共用的上下文。
	ctx := context.Background()
	seedPhysicalListedPurchase(t, fixture, "cid", "physical-item")
	seedPhysicalGateOrder(t, fixture, "unreadable-purchase", "cid", "physical-item", "SF1234567890")
	// 丢弃采购单表使存在性查询返回基础设施错误；订单表保持可读，因此门禁能读到已登记的单号。
	execGapSQL(t, fixture.store, `DROP TABLE resale_purchases`)
	// gateErr 保存门禁拦下结果。
	gateErr := center.actions.ensurePhysicalOrderHasTrackingNo(ctx, Task{AccountID: "cid", OrderID: "unreadable-purchase"})
	if !errors.Is(gateErr, errActionNotPerformed) {
		t.Fatalf("采购单查询失败必须拦下而不是放行: %v", gateErr)
	}
	if !strings.Contains(gateErr.Error(), "查询转卖采购单失败") {
		t.Fatalf("拦下原因应说明采购单查询失败: %v", gateErr)
	}
	if fixture.probe.calls != 1 {
		t.Fatalf("无法核实时应发送一次人工处理通知: calls=%d", fixture.probe.calls)
	}
	if fixture.mtop.consignCalls != 0 {
		t.Fatalf("拦下后不得调用平台确认发货: calls=%d", fixture.mtop.consignCalls)
	}
}

// TestPhysicalShipmentGateStrictItemPostageMode 验证普通商品未关联转卖采购单时，只有本地明确标记 postage_mode="none" 才放行。
func TestPhysicalShipmentGateStrictItemPostageMode(t *testing.T) {
	// cases 描述待验证的邮费模式及期望拦下提示关键词。
	cases := []struct {
		// name 是子测试名称。
		name string
		// seedItem 表示是否写入本地商品记录。
		seedItem bool
		// postageMode 是写入本地商品的邮费模式。
		postageMode string
		// wantAllow 表示是否期望放行确认发货。
		wantAllow bool
		// wantSubstr 是拦下时错误信息必须包含的关键词。
		wantSubstr string
	}{
		{name: "本地商品不存在", seedItem: false, wantAllow: false, wantSubstr: "本地商品不存在"},
		{name: "邮费模式未标记", seedItem: true, postageMode: "", wantAllow: false, wantSubstr: "未标记邮费模式"},
		{name: "包邮商品拦下", seedItem: true, postageMode: "free", wantAllow: false, wantSubstr: "free"},
		{name: "固定邮费商品拦下", seedItem: true, postageMode: "fixed", wantAllow: false, wantSubstr: "fixed"},
		{name: "按距离计费商品拦下", seedItem: true, postageMode: "distance", wantAllow: false, wantSubstr: "distance"},
		{name: "无需邮寄虚拟商品放行", seedItem: true, postageMode: "none", wantAllow: true},
	}
	// caseItem 保存当前待验证用例。
	for _, caseItem := range cases {
		t.Run(caseItem.name, func(t *testing.T) {
			// fixture、center、cleanup 保存当前子测试的独立夹具。
			fixture, center, cleanup := newPhysicalGateFixture(t)
			defer cleanup()
			// ctx 是门禁测试共用上下文。
			ctx := context.Background()
			// itemID 是本子测试使用的平台商品标识。
			itemID := "item-" + caseItem.postageMode
			// orderID 是本子测试使用的订单标识。
			orderID := "order-" + caseItem.postageMode
			if caseItem.seedItem {
				// upsertErr 保存测试商品夹具的写入结果。
				if upsertErr := fixture.store.Items.Upsert(ctx, &db.ItemInfoRow{
					CookieID:    "cid",
					ItemID:      itemID,
					ItemTitle:   caseItem.name,
					ItemPrice:   "10.00",
					PostageMode: caseItem.postageMode,
				}); upsertErr != nil {
					t.Fatalf("写入测试商品失败: %v", upsertErr)
				}
			}
			seedPhysicalGateOrder(t, fixture, orderID, "cid", itemID, "")
			// confirmErr 保存确认发货结果。
			confirmErr := center.confirmShipment(ctx, Task{AccountID: "cid", OrderID: orderID, ItemID: itemID})
			if caseItem.wantAllow {
				if confirmErr != nil {
					t.Fatalf("无需邮寄商品应放行确认发货: %v", confirmErr)
				}
				if fixture.mtop.consignCalls != 1 || fixture.probe.calls != 0 {
					t.Fatalf("放行后应调一次确认发货且不发人工通知: consign=%d notify=%d", fixture.mtop.consignCalls, fixture.probe.calls)
				}
				return
			}
			if !errors.Is(confirmErr, errActionNotPerformed) {
				t.Fatalf("非无需邮寄商品必须拦下: %v", confirmErr)
			}
			if !strings.Contains(confirmErr.Error(), caseItem.wantSubstr) {
				t.Fatalf("拦下原因缺少预期关键词 %q: %v", caseItem.wantSubstr, confirmErr)
			}
			if fixture.mtop.consignCalls != 0 || fixture.probe.calls != 1 {
				t.Fatalf("拦下后不得调确认发货且应发一次人工通知: consign=%d notify=%d", fixture.mtop.consignCalls, fixture.probe.calls)
			}
		})
	}
}

// TestPhysicalShipmentGateBlocksOnUnreadableItemFact 验证读取本地商品失败时按无法核实拦下并通知，绝不放行。
func TestPhysicalShipmentGateBlocksOnUnreadableItemFact(t *testing.T) {
	// fixture、center、cleanup 保存门禁夹具、自动化中心及清理函数。
	fixture, center, cleanup := newPhysicalGateFixture(t)
	defer cleanup()
	// ctx 是门禁调用共用的上下文。
	ctx := context.Background()
	seedPhysicalGateOrder(t, fixture, "unreadable-item", "cid", "item-x", "")
	// 丢弃商品表使 Items.Get 返回基础设施错误，验证无法核实时绝不放行。
	execGapSQL(t, fixture.store, `DROP TABLE item_info`)
	// gateErr 保存门禁拦下结果。
	gateErr := center.actions.ensurePhysicalOrderHasTrackingNo(ctx, Task{AccountID: "cid", OrderID: "unreadable-item"})
	if !errors.Is(gateErr, errActionNotPerformed) {
		t.Fatalf("读取本地商品失败必须拦下: %v", gateErr)
	}
	if !strings.Contains(gateErr.Error(), "读取本地商品失败") {
		t.Fatalf("拦下原因应说明读取本地商品失败: %v", gateErr)
	}
	if fixture.probe.calls != 1 || fixture.mtop.consignCalls != 0 {
		t.Fatalf("拦下后应通知一次且不调确认发货: notify=%d consign=%d", fixture.probe.calls, fixture.mtop.consignCalls)
	}
}

// TestPhysicalShipmentGateBlocksEnabledDropshipListingEvenWhenPostageNone 验证启用中直发映射即使误标无需邮寄也被拦截。
func TestPhysicalShipmentGateBlocksEnabledDropshipListingEvenWhenPostageNone(t *testing.T) {
	// fixture、center、cleanup 保存门禁夹具、自动化中心及清理函数。
	fixture, center, cleanup := newPhysicalGateFixture(t)
	defer cleanup()
	// ctx 是门禁调用共用的上下文。
	ctx := context.Background()
	seedPhysicalGateOrder(t, fixture, "dropship-ord-1", "cid", "item-ds", "")
	// 先把本地商品标记为无需邮寄 none，确认没有直发映射前会放行。
	execGapSQL(t, fixture.store, `INSERT INTO item_info (cookie_id, item_id, item_title, postage_mode) VALUES ('cid', 'item-ds', '直发测试品', 'none')`)
	// reason 是门禁拦截或人工核查原因文本。
	if reason := VirtualShipmentBlockReason(ctx, fixture.store, "cid", "dropship-ord-1"); reason != "" {
		t.Fatalf("未绑定直发映射的无需邮寄商品应放行，实际拦下: %s", reason)
	}
	// 绑定启用中的直发映射，即使 postage_mode=none 也必须拦下。
	execGapSQL(t, fixture.store, `INSERT INTO resale_dropship_listings (user_id, offer_id, cookie_id, item_id, enabled) VALUES (1, 1, 'cid', 'item-ds', 1)`)
	// gateErr 保存门禁拦下错误。
	gateErr := center.actions.ensurePhysicalOrderHasTrackingNo(ctx, Task{AccountID: "cid", OrderID: "dropship-ord-1"})
	if !errors.Is(gateErr, errActionNotPerformed) || !strings.Contains(gateErr.Error(), "厂家直发") {
		t.Fatalf("启用中直发映射必须拦下并标明原因，实际: %v", gateErr)
	}
	if fixture.mtop.consignCalls != 0 || fixture.probe.calls != 1 {
		t.Fatalf("拦下后不得调虚拟确认发货且应发一次通知: consign=%d notify=%d", fixture.mtop.consignCalls, fixture.probe.calls)
	}
}
