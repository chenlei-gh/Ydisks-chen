package browser

import (
	"testing"
)

// TestIsProactiveOrderPageURL 验证下单、购买及确认订单路由均会被识别为非聊天页并快速中止。
func TestIsProactiveOrderPageURL(t *testing.T) {
	// cases 覆盖标准路径、hash 路由与正常聊天/商品页对照。
	cases := []struct {
		// name 是当前测试用例描述。
		name string
		// rawURL 是待判定的地址。
		rawURL string
		// want 期望的判定结果。
		want bool
	}{
		{name: "create-order路径", rawURL: "https://www.goofish.com/create-order?itemId=123", want: true},
		{name: "order/create路径", rawURL: "https://www.goofish.com/order/create?id=123", want: true},
		{name: "order/confirm路径", rawURL: "https://www.goofish.com/order/confirm", want: true},
		{name: "confirm-order路径", rawURL: "https://www.goofish.com/confirm-order", want: true},
		{name: "buy前缀路径", rawURL: "https://www.goofish.com/buy/123", want: true},
		{name: "buy根路径", rawURL: "https://www.goofish.com/buy", want: true},
		{name: "order根路径", rawURL: "https://www.goofish.com/order", want: true},
		{name: "confirm根路径", rawURL: "https://www.goofish.com/confirm", want: true},
		{name: "hash下单路由", rawURL: "https://www.goofish.com/#/create-order?id=123", want: true},
		{name: "正常聊天页", rawURL: "https://www.goofish.com/im?cid=123456", want: false},
		{name: "正常商品页", rawURL: "https://www.goofish.com/item?id=123456", want: false},
		{name: "非法URL", rawURL: "://bad-url", want: false},
	}
	// tc 遍历每条判定样例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// got 是实际路由判定结果。
			got := isProactiveOrderPageURL(tc.rawURL)
			if got != tc.want {
				t.Fatalf("isProactiveOrderPageURL(%q) = %v，期望 %v", tc.rawURL, got, tc.want)
			}
		})
	}
}

// TestExtractSellerIDHelpers 验证 URL、JSON（字符串/数字/嵌套）与 HTML 兜底提取卖家 ID 及非法值过滤。
func TestExtractSellerIDHelpers(t *testing.T) {
	// got 验证 URL 编码后的 @goofish 后缀 userId 被正确归一化。
	if got := ExtractSellerIDFromURL("https://www.goofish.com/personal?userId=123456789%40goofish"); got != "123456789" {
		t.Fatalf("URL userId 提取异常: %q", got)
	}
	// got 验证下划线风格 seller_id 查询参数可被提取。
	if got := ExtractSellerIDFromURL("https://www.goofish.com/item?seller_id=987654321"); got != "987654321" {
		t.Fatalf("URL seller_id 提取异常: %q", got)
	}
	// got 验证非数字卖家标识会被拒绝并返回空串。
	if got := ExtractSellerIDFromURL("https://www.goofish.com/item?sellerId=abc"); got != "" {
		t.Fatalf("非法 URL sellerId 应返回空串，实际: %q", got)
	}

	// jsonPayload 模拟多层嵌套且数字/字符串混合的商品详情响应。
	jsonPayload := []byte(`{"data":{"itemDO":{"info":{"sellerUserId":"2233445566@goofish"}}}}`)
	// got 接收嵌套对象中归一化后的卖家 ID。
	if got := ExtractSellerIDFromJSON(jsonPayload); got != "2233445566" {
		t.Fatalf("JSON 嵌套 sellerUserId 提取异常: %q", got)
	}
	// numPayload 验证浮点数字形式的大整数卖家 ID。
	numPayload := []byte(`{"data":{"sellerId":3344556677}}`)
	// got 接收 JSON 数值形式转换后的卖家 ID 字符串。
	if got := ExtractSellerIDFromJSON(numPayload); got != "3344556677" {
		t.Fatalf("JSON 数字 sellerId 提取异常: %q", got)
	}
	// badJSON 验证畸形 JSON 安全返回空串。
	if badJSON := ExtractSellerIDFromJSON([]byte(`{invalid`)); badJSON != "" {
		t.Fatalf("畸形 JSON 应返回空串，实际: %q", badJSON)
	}

	// htmlSnippet 模拟内嵌脚本字段。
	htmlSnippet := `<script>window.__INITIAL_STATE__ = {"seller_user_id":"4455667788"};</script>`
	// got 接收内嵌脚本中正则提取出的卖家 ID。
	if got := ExtractSellerIDFromHTML(htmlSnippet); got != "4455667788" {
		t.Fatalf("HTML seller_user_id 提取异常: %q", got)
	}
	// got 验证不含目标字段的 HTML 返回空串。
	if got := ExtractSellerIDFromHTML(`<div>no seller here</div>`); got != "" {
		t.Fatalf("不含卖家字段的 HTML 应返回空串，实际: %q", got)
	}
	// got 验证空 HTML 输入安全返回空串。
	if got := ExtractSellerIDFromHTML(""); got != "" {
		t.Fatalf("空 HTML 应返回空串，实际: %q", got)
	}
}
