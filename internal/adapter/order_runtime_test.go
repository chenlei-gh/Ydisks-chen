package adapter

import (
	"context"
	"errors"
	"testing"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// orderRuntimeAutomationFake 是订单运行时测试使用的自动化能力替身。
type orderRuntimeAutomationFake struct {
	// calls 记录自动化完整发货调用次数。
	calls int
}

// ManualFullDelivery 返回固定发送数量，验证 adapter 的订单模型转换回调。
func (f *orderRuntimeAutomationFake) ManualFullDelivery(context.Context, *db.Order) (int, error) {
	f.calls++
	return 2, nil
}

// orderRuntimeNotifierFake 是订单运行时测试使用的通知能力替身。
type orderRuntimeNotifierFake struct {
	// calls 记录发货通知调用次数。
	calls int
}

// NotifyDelivery 记录一次发货通知调用。
func (f *orderRuntimeNotifierFake) NotifyDelivery(string, string, string, string, string, string) {
	f.calls++
}

// orderRuntimeMTopFake 是订单运行时测试使用的平台客户端替身。
type orderRuntimeMTopFake struct {
	// consign 保存确认发货调用结果函数。
	consign func(context.Context, string, string) (bool, []string, string, error)
	// consignCalls 记录确认发货调用次数。
	consignCalls int
}

// FetchUserProfile 满足基础 MTOP 客户端接口但不参与订单测试。
func (f *orderRuntimeMTopFake) FetchUserProfile(context.Context, string) (*mtop.UserProfileResult, error) {
	return nil, errors.New("订单测试未预期资料请求")
}

// ConsignContext 返回测试预置的确认发货结果。
func (f *orderRuntimeMTopFake) ConsignContext(ctx context.Context, cookies, orderID string) (bool, []string, string, error) {
	f.consignCalls++
	if f.consign == nil {
		return false, nil, "", errors.New("订单测试未配置确认发货结果")
	}
	return f.consign(ctx, cookies, orderID)
}

// AdjustOrderPriceContext 满足基础 MTOP 客户端接口但不参与订单测试。
func (f *orderRuntimeMTopFake) AdjustOrderPriceContext(context.Context, string, string, int64) (bool, []string, string, error) {
	return false, nil, "", errors.New("订单测试未预期改价请求")
}

// FetchItemsPage 满足基础 MTOP 客户端接口但不参与订单测试。
func (f *orderRuntimeMTopFake) FetchItemsPage(context.Context, string, int, int) (*mtop.ItemListResult, error) {
	return nil, errors.New("订单测试未预期商品分页请求")
}

// FetchAllItems 满足基础 MTOP 客户端接口但不参与订单测试。
func (f *orderRuntimeMTopFake) FetchAllItems(context.Context, string, int, int) (*mtop.ItemListResult, error) {
	return nil, errors.New("订单测试未预期商品列表请求")
}

// PublishItem 满足基础 MTOP 客户端接口但不参与订单测试。
func (f *orderRuntimeMTopFake) PublishItem(context.Context, string, mtop.PublishItemRequest) (*mtop.PublishItemResult, error) {
	return nil, errors.New("订单测试未预期商品发布请求")
}

// RefreshTokenWithDeviceIDContext 满足基础 MTOP 客户端接口但不参与订单测试。
func (f *orderRuntimeMTopFake) RefreshTokenWithDeviceIDContext(context.Context, string, string) (*mtop.RefreshResult, error) {
	return nil, errors.New("订单测试未预期令牌请求")
}

// TestNewOrderRuntimeHooksUsesTypedOptionalServices 验证订单运行时依赖由 adapter typed port 统一转换并安全处理空依赖。
func TestNewOrderRuntimeHooksUsesTypedOptionalServices(t *testing.T) {
	// emptyHooks 保存缺少可选服务时的回调集合。
	emptyHooks := NewOrderRuntimeHooks(nil, nil, nil, nil, nil, nil)
	if emptyHooks.AutomationReady() || emptyHooks.ClientAvailable() || emptyHooks.AccountRunning("missing") {
		t.Fatal("空依赖不应报告订单运行时能力可用")
	}
	// err 保存空自动化能力执行完整发货时返回的初始化错误。
	if _, err := emptyHooks.ManualFullDelivery(context.Background(), &orderapp.Order{}); err == nil {
		t.Fatal("空自动化依赖应返回错误")
	}
	emptyHooks.NotifyDelivery("cookie", "buyer", "item", "chat", "message")

	// automation、notifier 保存 typed port 测试替身。
	automation := &orderRuntimeAutomationFake{}
	// notifier 保存记录通知调用次数的 typed port 测试替身。
	notifier := &orderRuntimeNotifierFake{}
	// hooks 保存已装配可选服务的订单运行时回调集合。
	hooks := NewOrderRuntimeHooks(nil, nil, automation, notifier, nil, nil)
	if hooks.AutomationReady() {
		t.Fatal("缺少账号 Manager 时不应报告完整自动化已就绪")
	}
	// sent、err 保存完整发货回调的发送数量和执行错误。
	if sent, err := hooks.ManualFullDelivery(context.Background(), &orderapp.Order{OrderID: "order-1"}); err != nil || sent != 2 || automation.calls != 1 {
		t.Fatalf("自动化回调未正确转发: sent=%d err=%v calls=%d", sent, err, automation.calls)
	}
	hooks.NotifyDelivery("cookie", "buyer", "item", "chat", "message")
	if notifier.calls != 1 {
		t.Fatalf("通知回调次数=%d，期望 1", notifier.calls)
	}
}

// seedConfirmableVirtualOrder 写入满足统一实物门禁的虚拟商品（postage_mode=none）与待发货订单夹具。
// 参数 cookieID、orderID、itemID 分别指定订单归属账号、订单号和商品 ID。
func seedConfirmableVirtualOrder(t *testing.T, store *db.Store, cookieID, orderID, itemID string) {
	t.Helper()
	// ctx 是夹具写入共用的后台上下文。
	ctx := context.Background()
	// itemErr 保存测试虚拟商品写入错误。
	if itemErr := store.Items.Upsert(ctx, &db.ItemInfoRow{
		CookieID:    cookieID,
		ItemID:      itemID,
		ItemTitle:   "测试虚拟商品",
		ItemPrice:   "9.90",
		PostageMode: "none",
	}); itemErr != nil {
		t.Fatalf("写入测试虚拟商品失败(%s/%s): %v", cookieID, itemID, itemErr)
	}
	// orderErr 保存测试待发货订单写入错误。
	if orderErr := store.Orders.Upsert(ctx, orderID, db.OrderUpsertOpts{
		CookieID:    cookieID,
		ItemID:      itemID,
		BuyerID:     "buyer-test",
		ChatID:      "chat-test",
		OrderStatus: "pending_ship",
		Quantity:    "1",
		Amount:      "9.90",
	}); orderErr != nil {
		t.Fatalf("写入测试订单失败(%s/%s): %v", cookieID, orderID, orderErr)
	}
}

// TestOrderRuntimeConfirmShipmentPersistsCookie 验证确认发货成功会写回平台返回的新 Cookie。
func TestOrderRuntimeConfirmShipmentPersistsCookie(t *testing.T) {
	// store、cleanup 保存测试数据库和资源清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	seedConfirmableVirtualOrder(t, store, "cid", "order-1", "item-virtual-1")
	// client 保存返回成功及新 Cookie 的平台客户端替身。
	client := &orderRuntimeMTopFake{consign: func(context.Context, string, string) (bool, []string, string, error) {
		return true, []string{"SUCCESS"}, "sid=new", nil
	}}
	// runtime 保存绑定数据库和平台客户端的订单运行时适配器。
	runtime := NewOrderRuntime(store, OrderRuntimeHooks{Client: func() mtop.Client { return client }, ClientAvailable: func() bool { return true }}, nil, nil)
	// result 保存确认发货的应用层结果。
	result := runtime.ConfirmShipment(context.Background(), "cid", "order-1", 1)
	if !result.Success || result.Err != nil || result.RuntimeCookie != "sid=new" || !result.RuntimeCookieChanged {
		t.Fatalf("确认发货结果异常: %+v", result)
	}
	// savedCookie 保存凭证适配器写回数据库的 Cookie。
	savedCookie, savedErr := store.Cookies.GetValue(context.Background(), "cid")
	if savedErr != nil || savedCookie != "sid=new" {
		t.Fatalf("Cookie 写回异常: value=%q err=%v", savedCookie, savedErr)
	}
}

// TestOrderRuntimeConfirmShipmentPropagatesPlatformError 验证平台错误会透传且不会伪造成功。
func TestOrderRuntimeConfirmShipmentPropagatesPlatformError(t *testing.T) {
	// store、cleanup 保存测试数据库和资源清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	seedConfirmableVirtualOrder(t, store, "cid", "order-1", "item-virtual-1")
	// expectedErr 保存平台确认发货错误。
	expectedErr := errors.New("平台确认发货失败")
	// client 保存返回平台错误的客户端替身。
	client := &orderRuntimeMTopFake{consign: func(context.Context, string, string) (bool, []string, string, error) {
		return false, []string{"FAIL"}, "", expectedErr
	}}
	// runtime 保存订单运行时适配器。
	runtime := NewOrderRuntime(store, OrderRuntimeHooks{Client: func() mtop.Client { return client }, ClientAvailable: func() bool { return true }}, nil, nil)
	// result 保存平台错误对应的应用层结果。
	result := runtime.ConfirmShipment(context.Background(), "cid", "order-1", 1)
	if result.Success || !errors.Is(result.Err, expectedErr) || client.consignCalls != 1 {
		t.Fatalf("平台错误未正确透传: result=%+v calls=%d", result, client.consignCalls)
	}
}

// TestOrderRuntimeConfirmShipmentRejectsOtherOwner 验证跨用户确认发货会在平台调用前拒绝。
func TestOrderRuntimeConfirmShipmentRejectsOtherOwner(t *testing.T) {
	// store、cleanup 保存测试数据库和资源清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// client 保存用于确认平台未被调用的客户端替身。
	client := &orderRuntimeMTopFake{consign: func(context.Context, string, string) (bool, []string, string, error) {
		return true, nil, "sid=unexpected", nil
	}}
	// runtime 保存订单运行时适配器。
	runtime := NewOrderRuntime(store, OrderRuntimeHooks{Client: func() mtop.Client { return client }, ClientAvailable: func() bool { return true }}, nil, nil)
	// result 保存跨用户请求的应用层结果。
	result := runtime.ConfirmShipment(context.Background(), "cid", "order-1", 999)
	if !errors.Is(result.Err, orderapp.ErrForbidden) || client.consignCalls != 0 {
		t.Fatalf("跨用户请求未被拒绝: result=%+v calls=%d", result, client.consignCalls)
	}
}

// TestOrderRuntimeConfirmShipmentHonorsCancellation 验证请求取消会传入平台调用并返回取消错误。
func TestOrderRuntimeConfirmShipmentHonorsCancellation(t *testing.T) {
	// store、cleanup 保存测试数据库和资源清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	seedConfirmableVirtualOrder(t, store, "cid", "order-1", "item-virtual-1")
	// client 保存检查 Context 取消状态的客户端替身。
	client := &orderRuntimeMTopFake{consign: func(ctx context.Context, _, _ string) (bool, []string, string, error) {
		return false, nil, "", ctx.Err()
	}}
	// runtime 保存订单运行时适配器。
	runtime := NewOrderRuntime(store, OrderRuntimeHooks{Client: func() mtop.Client { return client }, ClientAvailable: func() bool { return true }}, nil, nil)
	// ctx 保存已经取消的订单请求上下文。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// result 保存取消请求对应的应用层结果。
	result := runtime.ConfirmShipment(ctx, "cid", "order-1", 1)
	if !errors.Is(result.Err, context.Canceled) {
		t.Fatalf("取消错误未透传: %+v", result)
	}
}

// TestOrderRuntimeConfirmShipmentVirtualGate 验证手动确认发货入口复用统一实物门禁，严防误调 consign.dummy。
func TestOrderRuntimeConfirmShipmentVirtualGate(t *testing.T) {
	// cases 定义需要验证拦截与放行的订单与商品场景集合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// seed 写入该场景对应的本地订单、商品与转卖采购单夹具。
		seed func(t *testing.T, store *db.Store)
		// wantBlocked 指示是否期望在调用平台接口前被门禁拦下。
		wantBlocked bool
	}{
		{
			name:        "missing_order",
			seed:        func(*testing.T, *db.Store) {},
			wantBlocked: true,
		},
		{
			name: "missing_item",
			seed: func(t *testing.T, store *db.Store) {
				// err 保存写入无商品记录订单的结果。
				if err := store.Orders.Upsert(context.Background(), "order-gate", db.OrderUpsertOpts{
					CookieID: "cid", ItemID: "item-missing", BuyerID: "b1", ChatID: "c1", OrderStatus: "pending_ship",
				}); err != nil {
					t.Fatalf("写入订单失败: %v", err)
				}
			},
			wantBlocked: true,
		},
		{
			name: "empty_postage_mode",
			seed: func(t *testing.T, store *db.Store) {
				// ctx 是夹具写入共用的上下文。
				ctx := context.Background()
				// err 保存写入未标记邮费模式商品的错误。
				if err := store.Items.Upsert(ctx, &db.ItemInfoRow{CookieID: "cid", ItemID: "item-empty", ItemTitle: "未标记商品", PostageMode: ""}); err != nil {
					t.Fatalf("写入商品失败: %v", err)
				}
				// err 保存写入未标记商品测试订单的错误。
				if err := store.Orders.Upsert(ctx, "order-gate", db.OrderUpsertOpts{
					CookieID: "cid", ItemID: "item-empty", BuyerID: "b1", ChatID: "c1", OrderStatus: "pending_ship",
				}); err != nil {
					t.Fatalf("写入订单失败: %v", err)
				}
			},
			wantBlocked: true,
		},
		{
			name: "free_shipping_physical_mode",
			seed: func(t *testing.T, store *db.Store) {
				// ctx 是夹具写入共用的上下文。
				ctx := context.Background()
				// err 保存写入包邮实物商品的错误。
				if err := store.Items.Upsert(ctx, &db.ItemInfoRow{CookieID: "cid", ItemID: "item-free", ItemTitle: "包邮实物", PostageMode: "free"}); err != nil {
					t.Fatalf("写入商品失败: %v", err)
				}
				// err 保存写入包邮实物测试订单的错误。
				if err := store.Orders.Upsert(ctx, "order-gate", db.OrderUpsertOpts{
					CookieID: "cid", ItemID: "item-free", BuyerID: "b1", ChatID: "c1", OrderStatus: "pending_ship",
				}); err != nil {
					t.Fatalf("写入订单失败: %v", err)
				}
			},
			wantBlocked: true,
		},
		{
			name: "resale_physical_without_tracking",
			seed: func(t *testing.T, store *db.Store) {
				// ctx 是夹具写入共用的上下文。
				ctx := context.Background()
				// admin 是转卖采购单归属用户。
				admin, err := store.Users.GetByUsername(ctx, "admin")
				if err != nil {
					t.Fatalf("读取测试用户失败: %v", err)
				}
				// err 保存创建转卖实物采购单的错误。
				if _, err := store.ResalePurchases.Create(ctx, db.ResalePurchase{
					UserID: admin.ID, SourceItemID: "src-1", Title: "转卖实物", BuyPriceCents: 1000, FloorPriceCents: 1200,
					Status: "listed", ListedCookieID: "cid", ListedItemID: "item-resale",
				}); err != nil {
					t.Fatalf("写入转卖采购单失败: %v", err)
				}
				seedConfirmableVirtualOrder(t, store, "cid", "order-gate", "item-resale")
			},
			wantBlocked: true,
		},
		{
			name: "resale_physical_with_tracking",
			seed: func(t *testing.T, store *db.Store) {
				// ctx 是夹具写入共用的上下文。
				ctx := context.Background()
				// admin 是转卖采购单归属用户。
				admin, err := store.Users.GetByUsername(ctx, "admin")
				if err != nil {
					t.Fatalf("读取测试用户失败: %v", err)
				}
				// err 保存创建已登记单号转卖实物采购单的错误。
				if _, err := store.ResalePurchases.Create(ctx, db.ResalePurchase{
					UserID: admin.ID, SourceItemID: "src-2", Title: "转卖实物已填单号", BuyPriceCents: 1000, FloorPriceCents: 1200,
					Status: "listed", ListedCookieID: "cid", ListedItemID: "item-resale-t",
				}); err != nil {
					t.Fatalf("写入转卖采购单失败: %v", err)
				}
				seedConfirmableVirtualOrder(t, store, "cid", "order-gate", "item-resale-t")
				// tracking 保存模拟登记的快递单号。
				tracking := "SF9876543210"
				// err 保存写入快递单号的结果。
				if err := store.Orders.Patch(ctx, "order-gate", db.OrderPatch{TrackingNo: &tracking}); err != nil {
					t.Fatalf("写入快递单号失败: %v", err)
				}
			},
			wantBlocked: true,
		},
		{
			name: "mismatched_order_cookie_id",
			seed: func(t *testing.T, store *db.Store) {
				// ctx 是写入另一账号及跨账号订单夹具共用的上下文。
				ctx := context.Background()
				// admin 是两个测试账号共用的归属用户。
				admin, err := store.Users.GetByUsername(ctx, "admin")
				if err != nil {
					t.Fatalf("读取测试用户失败: %v", err)
				}
				// err 保存写入跨账号夹具账号凭证的结果。
				if err := store.Cookies.Save(ctx, "other-cid", "unb=2; _m_h5_tk=tk2;", admin.ID); err != nil {
					t.Fatalf("写入另一测试账号失败: %v", err)
				}
				seedConfirmableVirtualOrder(t, store, "other-cid", "order-gate", "item-virtual-other")
			},
			wantBlocked: true,
		},
		{
			name: "virtual_postage_none_allowed",
			seed: func(t *testing.T, store *db.Store) {
				seedConfirmableVirtualOrder(t, store, "cid", "order-gate", "item-virtual-ok")
			},
			wantBlocked: false,
		},
	}
	// tc 表示当前执行的手工确认发货门禁场景。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// store、cleanup 保存隔离测试数据库及其清理函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			tc.seed(t, store)
			// client 记录平台虚拟确认发货接口是否被调用。
			client := &orderRuntimeMTopFake{consign: func(context.Context, string, string) (bool, []string, string, error) {
				return true, []string{"SUCCESS"}, "", nil
			}}
			// runtime 保存待测试的订单运行时适配器。
			runtime := NewOrderRuntime(store, OrderRuntimeHooks{Client: func() mtop.Client { return client }, ClientAvailable: func() bool { return true }}, nil, nil)
			// result 保存确认发货调用返回的结果。
			result := runtime.ConfirmShipment(context.Background(), "cid", "order-gate", 1)
			if tc.wantBlocked {
				if result.Success || !errors.Is(result.Err, automation.ErrVirtualShipmentBlocked) || client.consignCalls != 0 {
					t.Fatalf("期望被门禁拦下且不调平台接口: result=%+v calls=%d", result, client.consignCalls)
				}
				return
			}
			if !result.Success || result.Err != nil || client.consignCalls != 1 {
				t.Fatalf("期望虚拟商品放行并调用一次平台接口: result=%+v calls=%d", result, client.consignCalls)
			}
		})
	}
}

// 确保测试平台替身覆盖订单运行时依赖的基础客户端接口。
var _ mtop.Client = (*orderRuntimeMTopFake)(nil)
