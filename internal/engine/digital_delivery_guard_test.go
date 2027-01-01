package engine

import (
	"strings"
	"testing"
)

// TestIsDigitalDeliveryItem 验证电子/虚拟商品识别的精确边界与实物关键词排除。
func TestIsDigitalDeliveryItem(t *testing.T) {
	// cases 覆盖电子文档、PDF、网盘、无需邮寄、普通实物与混合标题。
	cases := []struct {
		// name 是子用例名称。
		name string
		// title 是商品标题。
		title string
		// desc 是商品描述。
		desc string
		// ctx 是人工补充资料。
		ctx string
		// want 是期望判定结果。
		want bool
	}{
		{name: "电子资料网盘", title: "考研英语电子资料", desc: "百度网盘发货", want: true},
		{name: "PDF无需邮寄", title: "教程PDF", desc: "无需邮寄，自动发货", want: true},
		{name: "卡密兑换码", title: "软件授权码", desc: "拍下发卡密", want: true},
		{name: "二手实物相机", title: "微单相机九成新", desc: "原盒配件齐全，发顺丰", want: false},
		{name: "普通商品无特征词", title: "商品", desc: "描述", want: false},
		{name: "实物附赠电子资料仍按实物", title: "平板实物成色好", desc: "附赠PDF教程", want: false},
	}
	// tc 是当前待检查的测试用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// got 保存当前用例的虚拟商品识别结果。
			if got := isDigitalDeliveryItem(tc.title, tc.desc, tc.ctx); got != tc.want {
				t.Fatalf("isDigitalDeliveryItem(%q,%q,%q)=%v want %v", tc.title, tc.desc, tc.ctx, got, tc.want)
			}
		})
	}
}

// TestGuardDigitalDeliveryReply 验证虚拟商品回复拦截不当地址索要/快递承诺，同时放行否定说明。
func TestGuardDigitalDeliveryReply(t *testing.T) {
	// cases 覆盖拦截改写、否定放行与混合句子保留。
	cases := []struct {
		// name 是子用例名称。
		name string
		// input 是模型候选回复。
		input string
		// wantHit 表示是否期望发生改写。
		wantHit bool
		// wantContains 表示改写后必须包含的关键短语。
		wantContains string
		// wantNotContains 表示改写后不得残留的不当表达。
		wantNotContains string
	}{
		{name: "索要收货地址被拦截", input: "拍下后发一下收货地址，我马上处理。", wantHit: true, wantContains: "无需收货地址和快递", wantNotContains: "发一下收货地址"},
		{name: "承诺发快递被拦截", input: "今天给您安排发快递。", wantHit: true, wantContains: "无需收货地址和快递", wantNotContains: "安排发快递"},
		{name: "正确解释无需地址放行", input: "这是电子文档，不需要收货地址，也不用发快递。", wantHit: false, wantContains: "不需要收货地址"},
		{name: "混合句仅改写不当句", input: "在的，资料是完整版。麻烦填一下地址。", wantHit: true, wantContains: "在的，资料是完整版", wantNotContains: "填一下地址"},
	}
	// tc 是当前待检查的测试用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// got、hit 保存安全阀输出与是否发生改写。
			got, hit := guardDigitalDeliveryReply(tc.input)
			if hit != tc.wantHit {
				t.Fatalf("guardDigitalDeliveryReply(%q) hit=%v want %v got=%q", tc.input, hit, tc.wantHit, got)
			}
			if tc.wantContains != "" && !strings.Contains(got, tc.wantContains) {
				t.Fatalf("回复=%q 应包含 %q", got, tc.wantContains)
			}
			if tc.wantNotContains != "" && strings.Contains(got, tc.wantNotContains) {
				t.Fatalf("回复=%q 不应包含 %q", got, tc.wantNotContains)
			}
		})
	}
}
