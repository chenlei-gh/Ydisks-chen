package engine

import "testing"

// TestPriceMismatchProductPriceBoundaries 验证公开标价、正授权价、服务费用及异常金额的判定边界。
func TestPriceMismatchProductPriceBoundaries(t *testing.T) {
	// cases 覆盖元/块、货币符号、裸数字让价、同句运费混入和不能精确到分的报价。
	cases := []struct {
		// name 是用例对应的业务场景。
		name string
		// text 是待核验的卖家回复。
		text string
		// listCents 是商品公开标价，单位为分。
		listCents int64
		// authorizedCents 是本轮授权成交价，0 表示未授权让价。
		authorizedCents int64
		// want 表示是否应判定存在不一致的商品报价。
		want bool
	}{
		{name: "普通公开标价", text: "公开标价100元", listCents: 10000, want: false},
		{name: "货币符号授权价", text: "给您￥90", listCents: 10000, authorizedCents: 9000, want: false},
		{name: "块后缀授权价", text: "让到90块", listCents: 10000, authorizedCents: 9000, want: false},
		{name: "最低价裸数字授权价", text: "最低90", listCents: 10000, authorizedCents: 9000, want: false},
		{name: "标价与授权价同时出现", text: "公开标价100元，给您¥90.00元", listCents: 10000, authorizedCents: 9000, want: false},
		{name: "精确零尾数不改变分值", text: "给您90.000元", listCents: 10000, authorizedCents: 9000, want: false},
		{name: "运费在商品报价前", text: "运费12元，给您90元", listCents: 10000, authorizedCents: 9000, want: false},
		{name: "运费在商品报价后", text: "给您90元，另加12元运费", listCents: 10000, authorizedCents: 9000, want: false},
		{name: "运费不遮蔽合法公开标价", text: "运费12元，公开标价100元", listCents: 10000, want: false},
		{name: "只有服务费用", text: "运费12元，邮费8块", listCents: 10000, want: false},
		{name: "服务费用亚分位不参与比较", text: "运费0.001元，商品100元", listCents: 10000, want: false},
		{name: "给您后时长不是价格", text: "给您7天考虑", listCents: 10000, want: false},
		{name: "最低后时长不是价格", text: "最低7天发货", listCents: 10000, want: false},
		{name: "无授权货币符号让价", text: "给您￥88", listCents: 10000, want: true},
		{name: "无授权让到价格", text: "让到88元", listCents: 10000, want: true},
		{name: "无授权最低裸数字", text: "最低88", listCents: 10000, want: true},
		{name: "高于公开标价也不一致", text: "公开标价101元", listCents: 10000, authorizedCents: 9000, want: true},
		{name: "合法报价旁混入另一价格", text: "给您90元，另一款80元", listCents: 10000, authorizedCents: 9000, want: true},
		{name: "运费不能豁免同句越界价", text: "运费12元，给您88元", listCents: 10000, authorizedCents: 9000, want: true},
		{name: "后缀运费不能豁免同句越界价", text: "给您88元，运费12元", listCents: 10000, authorizedCents: 9000, want: true},
		{name: "非零亚分位不能四舍五入放行", text: "售价90.001元", listCents: 10000, authorizedCents: 9000, want: true},
		{name: "带符号金额不能当作授权价", text: "-90元", listCents: 10000, authorizedCents: 9000, want: true},
	}
	// tc 是当前遍历的价格边界用例。
	for _, tc := range cases {
		// got 是纯文本价格扫描得到的实际判定。
		got := priceMismatch(tc.text, tc.listCents, tc.authorizedCents)
		if got != tc.want {
			t.Errorf("%s：priceMismatch(%q, %d, %d)=%v，期望 %v", tc.name, tc.text, tc.listCents, tc.authorizedCents, got, tc.want)
		}
	}
}

// TestContainsProductPriceExact 验证目标分值必须来自商品报价且能精确换算，服务费用和近似值均不匹配。
func TestContainsProductPriceExact(t *testing.T) {
	// cases 每项给出候选文本、目标分值及是否应精确命中。
	cases := []struct {
		// name 是用例对应的格式或排除场景。
		name string
		// text 是待扫描的卖家回复。
		text string
		// cents 是要查找的目标商品价格，单位为分。
		cents int64
		// want 表示是否存在该精确商品报价。
		want bool
	}{
		{name: "元后缀", text: "90元", cents: 9000, want: true},
		{name: "块后缀", text: "90块", cents: 9000, want: true},
		{name: "货币符号两位小数", text: "￥90.00", cents: 9000, want: true},
		{name: "最低价裸数字", text: "最低90", cents: 9000, want: true},
		{name: "让到小数价格", text: "让到 90.0 元", cents: 9000, want: true},
		{name: "额外零位仍精确", text: "90.010元", cents: 9001, want: true},
		{name: "非零亚分位不匹配", text: "90.001元", cents: 9000, want: false},
		{name: "接近目标不得近似匹配", text: "90.009元", cents: 9000, want: false},
		{name: "其它商品价格不匹配", text: "91元", cents: 9000, want: false},
		{name: "服务费用同额不匹配", text: "运费90元", cents: 9000, want: false},
		{name: "同句商品报价可以匹配", text: "运费10元，给您90元", cents: 9000, want: true},
		{name: "时长不匹配价格", text: "给您7天", cents: 700, want: false},
		{name: "零元可精确匹配", text: "0元", cents: 0, want: true},
		{name: "负号文本不匹配正值", text: "-90元", cents: 9000, want: false},
		{name: "负目标直接拒绝", text: "90元", cents: -1, want: false},
	}
	// tc 是当前遍历的精确报价用例。
	for _, tc := range cases {
		// got 表示文本中是否找到与目标完全相等的非服务报价。
		got := containsProductPrice(tc.text, tc.cents)
		if got != tc.want {
			t.Errorf("%s：containsProductPrice(%q, %d)=%v，期望 %v", tc.name, tc.text, tc.cents, got, tc.want)
		}
	}
}

// TestPromiseGuardRecognizesExplicitSellerPrices 验证无授权明确让价被拦截，而已授权报价仍按原规则豁免。
func TestPromiseGuardRecognizesExplicitSellerPrices(t *testing.T) {
	// texts 覆盖货币符号、元/块后缀及句末裸数字等明确让价表达。
	texts := []string{
		"给您￥88。",
		"让到88元。",
		"最低88",
		"给您按 88 元算。",
		"给你88块。",
		"优惠到88元。",
	}
	// text 是当前待扫描的明确让价表达。
	for _, text := range texts {
		// guarded、hits 是无授权报价时的改写文字和命中类别。
		guarded, hits := applyPromiseGuard(text, false)
		if len(hits) != 1 || hits[0] != promiseCategoryPrice || guarded == text {
			t.Errorf("无授权明确让价必须改写：text=%q guarded=%q hits=%v", text, guarded, hits)
		}
		// authorizedGuarded、authorizedHits 是同一文本携带授权报价时的扫描结果。
		authorizedGuarded, authorizedHits := applyPromiseGuard(text, true)
		if len(authorizedHits) != 0 || authorizedGuarded != text {
			t.Errorf("已授权报价应保持原文：text=%q guarded=%q hits=%v", text, authorizedGuarded, authorizedHits)
		}
	}
}

// TestPromiseGuardKeepsPublicPricesAndNegations 验证普通公开标价、非价格数字及紧邻否定承诺不误拦。
func TestPromiseGuardKeepsPublicPricesAndNegations(t *testing.T) {
	// neutralTexts 是不构成让价或售后承诺的正常描述。
	neutralTexts := []string{
		"公开标价100元。",
		"商品目前售价￥100，运费另算。",
		"这款100块，页面价格为准。",
		"给您7天考虑。",
		"最低7天发货。",
		"公开标价100元，给您7天考虑。",
	}
	// text 是当前应保持原样的普通描述。
	for _, text := range neutralTexts {
		// guarded、hits 是安全阀扫描后的文字和承诺类别。
		guarded, hits := applyPromiseGuard(text, false)
		if len(hits) != 0 || guarded != text {
			t.Errorf("普通描述不得误拦：text=%q guarded=%q hits=%v", text, guarded, hits)
		}
	}
	// deniedTexts 是不支持或暂不支持的明确拒绝表述，不能因支持类关键词被误拦。
	deniedTexts := []string{
		"不支持降价。",
		"暂不支持降价优惠。",
		"不支持7天无理由。",
		"暂不支持七天无理由退货。",
		"不支持无理由退货。",
		"暂不支持给您￥88。",
		"不支持让到88元。",
	}
	// text 是当前应保持原样的拒绝承诺表述。
	for _, text := range deniedTexts {
		// guarded、hits 是安全阀对否定表述的扫描结果。
		guarded, hits := applyPromiseGuard(text, false)
		if len(hits) != 0 || guarded != text {
			t.Errorf("否定承诺不得误拦：text=%q guarded=%q hits=%v", text, guarded, hits)
		}
	}
}
