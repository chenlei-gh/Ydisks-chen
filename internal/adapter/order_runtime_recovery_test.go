package adapter

import (
	"context"
	"errors"
	"testing"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/xianyu/mtop"
)

// TestOrderRuntimeFetchSoldOrdersFirstPageOnlyRequestsOnePage 验证单页恢复模式只请求第 1 页、标记后台节流且强制返回 PartialSnapshot。
func TestOrderRuntimeFetchSoldOrdersFirstPageOnlyRequestsOnePage(t *testing.T) {
	// calls 记录平台接口调用次数。
	calls := 0
	// fake 返回 NextPage=true 模拟多页结果，用于断言不会请求第 2 页。
	fake := &soldRuntimePageFake{
		orderRuntimeMTopFake: &orderRuntimeMTopFake{},
		fetch: func(_ context.Context, _ string, pageNumber, pageSize int) (*mtop.SoldOrdersPage, error) {
			calls++
			if pageNumber != 1 || pageSize != 30 {
				t.Fatalf("意外的分页参数: page=%d size=%d", pageNumber, pageSize)
			}
			return &mtop.SoldOrdersPage{
				NextPage: true,
				Items:    []mtop.SoldOrder{{OrderID: "order-1", BuyerID: "buyer-1", ItemID: "item-1"}},
			}, nil
		},
	}
	// runtime 使用测试桩构造订单运行时。
	runtime := NewOrderRuntime(nil, OrderRuntimeHooks{Client: func() mtop.Client { return fake }}, nil, nil)
	// result、err 保存单页恢复抓取结果。
	result, err := runtime.FetchSoldOrdersFirstPage(context.Background(), &orderapp.PlatformRuntimeData{Value: "unb=101; sid=fixture"})
	if err != nil {
		t.Fatalf("单页抓取失败: %v", err)
	}
	if calls != 1 {
		t.Fatalf("期望只请求第 1 页，实际请求 %d 次", calls)
	}
	if !result.PartialSnapshot {
		t.Fatal("单页恢复结果必须强制标记 PartialSnapshot=true")
	}
	if len(result.Orders) != 1 || result.Orders[0].OrderID != "order-1" {
		t.Fatalf("返回订单不符合预期: %+v", result.Orders)
	}
}

// TestOrderRuntimeFetchSoldOrdersFirstPageStopsOnRiskError 验证单页抓取遇风控错误立即返回且不重试。
func TestOrderRuntimeFetchSoldOrdersFirstPageStopsOnRiskError(t *testing.T) {
	// calls 记录调用次数。
	calls := 0
	// riskErr 模拟平台风控错误。
	riskErr := errors.New("RGV587_ERROR::risk check")
	// fake 直接返回风控错误。
	fake := &soldRuntimePageFake{
		orderRuntimeMTopFake: &orderRuntimeMTopFake{},
		fetch: func(_ context.Context, _ string, _, _ int) (*mtop.SoldOrdersPage, error) {
			calls++
			return nil, riskErr
		},
	}
	// runtime 使用测试桩构造订单运行时。
	runtime := NewOrderRuntime(nil, OrderRuntimeHooks{Client: func() mtop.Client { return fake }}, nil, nil)
	// _, err 验证错误原样传播且只请求一次。
	if _, err := runtime.FetchSoldOrdersFirstPage(context.Background(), &orderapp.PlatformRuntimeData{Value: "unb=101"}); !errors.Is(err, riskErr) {
		t.Fatalf("期望返回风控错误，实际得到 %v", err)
	}
	if calls != 1 {
		t.Fatalf("遇风控后不得重试，实际请求 %d 次", calls)
	}
}
