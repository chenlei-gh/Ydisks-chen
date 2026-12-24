package adapter

import (
	"context"
	"testing"

	itemapp "xianyu-go/internal/application/items"
	"xianyu-go/internal/xianyu/mtop"
)

// TestItemPublishPortForwardsVirtualFlag 验证单商品发布端口把应用层 Virtual 标记原样透传给平台发布请求：
// 既有虚拟商品发布必须继续提交 true，转卖上架草稿的实物发布必须提交 false，零值不得被适配器改写为 true。
func TestItemPublishPortForwardsVirtualFlag(t *testing.T) {
	// cases 保存每个待验证的商品类型场景及其期望的平台请求标记。
	cases := []struct {
		// name 是子测试名称，说明当前覆盖的商品类型来源。
		name string
		// input 是应用层发布输入，其中 Virtual 字段决定平台请求的商品类型。
		input itemapp.PublishInput
		// wantVirtual 是平台发布请求中应观察到的商品类型标记。
		wantVirtual bool
	}{
		{
			name:        "虚拟商品显式开启",
			input:       itemapp.PublishInput{UserID: 1, CookieID: "cid", Title: "虚拟商品", PriceCents: 100, Quantity: 1, Virtual: true},
			wantVirtual: true,
		},
		{
			name: "转卖草稿实物商品",
			input: itemapp.PublishInput{
				UserID: 1, CookieID: "cid", Title: "实物商品", PriceCents: 100, Quantity: 1, Virtual: false,
				Location: &itemapp.Location{Area: "西湖区", City: "杭州市", DivisionID: "330106", Longitude: 120.1551, Latitude: 30.2741, Province: "浙江省"},
			},
			wantVirtual: false,
		},
		{
			name:        "零值保持实物",
			input:       itemapp.PublishInput{UserID: 1, CookieID: "cid", Title: "零值商品", PriceCents: 100, Quantity: 1},
			wantVirtual: false,
		},
	}
	// scenario 是当前待验证的商品类型场景。
	for _, scenario := range cases {
		// 子测试闭包使用独立存储和平台替身，验证该场景下平台请求收到的商品类型标记。
		t.Run(scenario.name, func(t *testing.T) {
			// store、cleanup 保存本次子测试使用的独立 SQLite 存储及清理函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// receivedVirtual 保存平台替身实际收到的商品类型标记。
			var receivedVirtual bool
			// receivedCalls 保存平台发布方法被调用的次数，用于确认适配器没有额外重放。
			receivedCalls := 0
			// client 是记录平台请求商品类型并返回固定结果的发布替身。
			client := itemPublishClientStub{publish: func(_ context.Context, _ string, request mtop.PublishItemRequest) (*mtop.PublishItemResult, error) {
				receivedCalls++
				receivedVirtual = request.Virtual
				return &mtop.PublishItemResult{ItemID: "virtual-flag-item", Title: request.Title}, nil
			}}
			// port 是绑定本次子测试存储与平台替身的单商品发布端口。
			port := NewItemPublishPort(store, func() mtop.Client { return client }, nil, nil, nil)
			// outcome、publishErr 保存本次发布的应用层结果及错误。
			outcome, publishErr := port.Publish(context.Background(), scenario.input)
			if publishErr != nil || outcome.Result == nil {
				t.Fatalf("发布调用失败: outcome=%+v err=%v", outcome, publishErr)
			}
			if receivedCalls != 1 {
				t.Fatalf("平台发布调用次数异常: %d", receivedCalls)
			}
			if receivedVirtual != scenario.wantVirtual {
				t.Fatalf("平台请求商品类型标记未透传: got=%v want=%v", receivedVirtual, scenario.wantVirtual)
			}
		})
	}
}
