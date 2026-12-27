package engine

import (
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// bargainPlanCase 描述一条规划器表驱动用例的输入事实与期望裁决。
type bargainPlanCase struct {
	// name 是子用例说明。
	name string
	// input 是本轮议价的全部整数分事实。
	input bargainPlanInput
	// wantAction 是期望的议价动作。
	wantAction bargainAction
	// wantTargetCents 是期望的授权价格（分）；0 表示本轮不得授权任何价格。
	wantTargetCents int64
	// wantHardFloorCents 是期望的绝对下界（分）。
	wantHardFloorCents int64
}

// TestPlanBargainTable 用表驱动覆盖规划器的每条裁决分支：
// 事实缺失转人工、无让价空间维持底价、超过轮次维持底价、未授权改价转人工、
// 买家未出价主动让价、出价达到本轮报价直接接受、出价落在可接受区还价、出价过低拒绝。
func TestPlanBargainTable(t *testing.T) {
	// cases 是覆盖全部裁决分支的用例集合；标价 100 元、折扣最低 90 元为基准场景。
	cases := []bargainPlanCase{
		{
			name:               "标价缺失必须转人工",
			input:              bargainPlanInput{ListPriceCents: 0, DiscountMinimumCents: 9000, Round: 1, MaxRounds: 3, AutoAdjustEnabled: true},
			wantAction:         bargainActionEscalate,
			wantTargetCents:    0,
			wantHardFloorCents: 0,
		},
		{
			name:               "折扣边界缺失必须转人工",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 0, Round: 1, MaxRounds: 3, AutoAdjustEnabled: true},
			wantAction:         bargainActionEscalate,
			wantTargetCents:    0,
			wantHardFloorCents: 0,
		},
		{
			name:               "底价高于标价无让价空间",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, FloorCents: 12000, Round: 1, MaxRounds: 3, AutoAdjustEnabled: true},
			wantAction:         bargainActionHold,
			wantTargetCents:    0,
			wantHardFloorCents: 12000,
		},
		{
			name:               "折扣边界等于标价无让价空间",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 10000, Round: 1, MaxRounds: 3, AutoAdjustEnabled: true},
			wantAction:         bargainActionHold,
			wantTargetCents:    0,
			wantHardFloorCents: 10000,
		},
		{
			name:               "超过砍价轮次维持底价",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, Round: 4, MaxRounds: 3, AutoAdjustEnabled: true},
			wantAction:         bargainActionHold,
			wantTargetCents:    0,
			wantHardFloorCents: 9000,
		},
		{
			name:               "未开启自动改价必须转人工",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, Round: 1, MaxRounds: 3, AutoAdjustEnabled: false},
			wantAction:         bargainActionEscalate,
			wantTargetCents:    0,
			wantHardFloorCents: 9000,
		},
		{
			name:               "第 1 轮买家未出价释放可谈区间五成让幅",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, Round: 1, MaxRounds: 3, Commitment: commitmentNone, AutoAdjustEnabled: true},
			wantAction:         bargainActionCounter,
			wantTargetCents:    9650,
			wantHardFloorCents: 9000,
		},
		{
			name:               "第 2 轮累积释放可谈区间七成五让幅",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, Round: 2, MaxRounds: 3, Commitment: commitmentNone, AutoAdjustEnabled: true},
			wantAction:         bargainActionCounter,
			wantTargetCents:    9475,
			wantHardFloorCents: 9000,
		},
		{
			name:               "第 3 轮累积释放可谈区间九成让幅",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, Round: 3, MaxRounds: 3, Commitment: commitmentNone, AutoAdjustEnabled: true},
			wantAction:         bargainActionCounter,
			wantTargetCents:    9370,
			wantHardFloorCents: 9000,
		},
		{
			name:               "第 4 轮释放全部可谈区间降到可接受下限",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, Round: 4, MaxRounds: 4, Commitment: commitmentNone, AutoAdjustEnabled: true},
			wantAction:         bargainActionCounter,
			wantTargetCents:    9300,
			wantHardFloorCents: 9000,
		},
		{
			name:               "出价达到本轮报价直接接受",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, Round: 1, MaxRounds: 3, BuyerOfferCents: 9700, Commitment: commitmentNone, AutoAdjustEnabled: true},
			wantAction:         bargainActionAccept,
			wantTargetCents:    9700,
			wantHardFloorCents: 9000,
		},
		{
			name:               "出价高于标价收敛到标价接受",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, Round: 1, MaxRounds: 3, BuyerOfferCents: 15000, Commitment: commitmentNone, AutoAdjustEnabled: true},
			wantAction:         bargainActionAccept,
			wantTargetCents:    10000,
			wantHardFloorCents: 9000,
		},
		{
			name:               "出价落在可接受区还价到本轮报价",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, Round: 1, MaxRounds: 3, BuyerOfferCents: 9400, Commitment: commitmentNone, AutoAdjustEnabled: true},
			wantAction:         bargainActionCounter,
			wantTargetCents:    9650,
			wantHardFloorCents: 9000,
		},
		{
			name:               "第 1 轮出价低于可接受下限仍还价而不拒绝",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, Round: 1, MaxRounds: 3, BuyerOfferCents: 9200, Commitment: commitmentNone, AutoAdjustEnabled: true},
			wantAction:         bargainActionCounter,
			wantTargetCents:    9650,
			wantHardFloorCents: 9000,
		},
		{
			name:               "曲线耗尽后出价低于可接受下限才拒绝",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, Round: 4, MaxRounds: 4, BuyerOfferCents: 9200, Commitment: commitmentNone, AutoAdjustEnabled: true},
			wantAction:         bargainActionDecline,
			wantTargetCents:    0,
			wantHardFloorCents: 9000,
		},
		{
			name:               "承诺拍付时可接受下限更接近底价",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, Round: 1, MaxRounds: 3, BuyerOfferCents: 9150, Commitment: commitmentPromised, AutoAdjustEnabled: true},
			wantAction:         bargainActionCounter,
			wantTargetCents:    9550,
			wantHardFloorCents: 9000,
		},
		{
			name:               "已拍未付时触底出价仍还价而不拒绝",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, Round: 1, MaxRounds: 3, BuyerOfferCents: 9000, Commitment: commitmentOrderedUnpaid, AutoAdjustEnabled: true},
			wantAction:         bargainActionCounter,
			wantTargetCents:    9500,
			wantHardFloorCents: 9000,
		},
		{
			name:               "已拍未付时曲线耗尽后仍不接受低于底价的出价",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, Round: 4, MaxRounds: 4, BuyerOfferCents: 8900, Commitment: commitmentOrderedUnpaid, AutoAdjustEnabled: true},
			wantAction:         bargainActionDecline,
			wantTargetCents:    0,
			wantHardFloorCents: 9000,
		},
		{
			name:               "未登记承诺一律按最保守档处理",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, Round: 4, MaxRounds: 4, BuyerOfferCents: 9150, Commitment: bargainCommitment("unknown"), AutoAdjustEnabled: true},
			wantAction:         bargainActionDecline,
			wantTargetCents:    0,
			wantHardFloorCents: 9000,
		},
		{
			name:               "成本底价高于折扣最低价时下界取底价",
			input:              bargainPlanInput{ListPriceCents: 10000, DiscountMinimumCents: 9000, FloorCents: 9500, Round: 1, MaxRounds: 3, Commitment: commitmentNone, AutoAdjustEnabled: true},
			wantAction:         bargainActionCounter,
			wantTargetCents:    9825,
			wantHardFloorCents: 9500,
		},
	}
	// tc 是当前遍历到的规划器用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// plan 是规划器基于本用例事实产出的裁决。
			plan := planBargain(tc.input)
			if plan.Action != tc.wantAction {
				t.Fatalf("动作不符: got %q want %q（reason=%q）", plan.Action, tc.wantAction, plan.Reason)
			}
			if plan.TargetCents != tc.wantTargetCents {
				t.Fatalf("授权价不符: got %d want %d", plan.TargetCents, tc.wantTargetCents)
			}
			if plan.HardFloorCents != tc.wantHardFloorCents {
				t.Fatalf("下界不符: got %d want %d", plan.HardFloorCents, tc.wantHardFloorCents)
			}
		})
	}
}

// TestPlanBargainNeverBreachesFloor 在大范围输入网格上穷举验证规划器不变量：
// 任何非零授权价都落在「下界到标价」闭区间内；拒绝、维持底价、转人工三种动作永不授权价格；
// 价格事实缺失时只产出转人工；诊断原因不含任何金额数字。
func TestPlanBargainNeverBreachesFloor(t *testing.T) {
	// listPrices 是穷举网格的标价（分）取值，含非正数与远超标价的异常值。
	listPrices := []int64{0, 1, 100, 10000, 99999}
	// discountMinimums 是穷举网格的折扣最低价（分）取值，含非正数与高于标价的异常值。
	discountMinimums := []int64{0, 1, 5000, 9000, 20000}
	// floors 是穷举网格的成本底价（分）取值，含非正数与高于标价的异常值。
	floors := []int64{0, 1, 5000, 9500, 30000}
	// rounds 是穷举网格的当前议价轮次取值，含非正数与远超曲线长度的值。
	rounds := []int{0, 1, 2, 3, 4, 10}
	// maxRounds 是穷举网格的砍价轮次上限取值，0 表示不限制轮次。
	maxRounds := []int{0, 1, 3}
	// offers 是穷举网格的买家出价（分）取值，含非正数与高于标价的异常值。
	offers := []int64{0, 1, 100, 9000, 10000, 50000}
	// commitments 是穷举网格的承诺强度取值，含未登记的非法取值。
	commitments := []bargainCommitment{commitmentNone, commitmentPromised, commitmentOrderedUnpaid, bargainCommitment("unknown")}
	// autoAdjusts 是穷举网格的自动改价授权取值。
	autoAdjusts := []bool{true, false}
	// checked 记录已验证的组合数，确保网格确实被完整遍历。
	checked := 0
	// listPrice 是当前网格点的标价（分）。
	for _, listPrice := range listPrices {
		// discountMinimum 是当前网格点的折扣最低价（分）。
		for _, discountMinimum := range discountMinimums {
			// floor 是当前网格点的成本底价（分）。
			for _, floor := range floors {
				// round 是当前网格点的议价轮次。
				for _, round := range rounds {
					// maxRound 是当前网格点的砍价轮次上限。
					for _, maxRound := range maxRounds {
						// offer 是当前网格点的买家出价（分）。
						for _, offer := range offers {
							// commitment 是当前网格点的承诺强度。
							for _, commitment := range commitments {
								// autoAdjust 是当前网格点的自动改价授权。
								for _, autoAdjust := range autoAdjusts {
									// input 是当前网格点构造出的规划器输入。
									input := bargainPlanInput{
										ListPriceCents: listPrice, DiscountMinimumCents: discountMinimum, FloorCents: floor,
										Round: round, MaxRounds: maxRound, BuyerOfferCents: offer,
										Commitment: commitment, AutoAdjustEnabled: autoAdjust,
									}
									// plan 是规划器对该网格点的裁决。
									plan := planBargain(input)
									checked++
									// 不变量一：任何非零授权价都不得跌破下界，也不得高于标价。
									if plan.TargetCents != 0 && (plan.TargetCents < plan.HardFloorCents || plan.TargetCents > listPrice) {
										t.Fatalf("授权价越界: input=%+v plan=%+v", input, plan)
									}
									// 不变量二：拒绝、维持底价、转人工三种动作永不授权价格。
									switch plan.Action {
									case bargainActionDecline, bargainActionHold, bargainActionEscalate:
										if plan.TargetCents != 0 {
											t.Fatalf("非授权动作不得授权价格: input=%+v plan=%+v", input, plan)
										}
									case bargainActionAccept, bargainActionCounter:
										if plan.TargetCents <= 0 {
											t.Fatalf("授权动作必须给出正数授权价: input=%+v plan=%+v", input, plan)
										}
									default:
										t.Fatalf("出现未登记动作: input=%+v plan=%+v", input, plan)
									}
									// 不变量三：价格事实缺失时只能转人工，绝不猜测价格。
									if (listPrice <= 0 || discountMinimum <= 0) && plan.Action != bargainActionEscalate {
										t.Fatalf("事实缺失必须转人工: input=%+v plan=%+v", input, plan)
									}
									// 不变量四：事实齐备时下界恒等于折扣最低价与成本底价中的较大者。
									if listPrice > 0 && discountMinimum > 0 {
										// wantFloor 是按定义独立算出的期望下界。
										wantFloor := discountMinimum
										if floor > wantFloor {
											wantFloor = floor
										}
										if plan.HardFloorCents != wantFloor {
											t.Fatalf("下界必须取折扣最低价与底价中较大者: input=%+v plan=%+v want=%d", input, plan, wantFloor)
										}
									}
									// 不变量五：诊断原因不得泄露任何金额数字。
									if strings.ContainsAny(plan.Reason, "0123456789") {
										t.Fatalf("诊断原因不得含金额数字: input=%+v reason=%q", input, plan.Reason)
									}
								}
							}
						}
					}
				}
			}
		}
	}
	if checked != len(listPrices)*len(discountMinimums)*len(floors)*len(rounds)*len(maxRounds)*len(offers)*len(commitments)*len(autoAdjusts) {
		t.Fatalf("网格未被完整遍历: checked=%d", checked)
	}
}

// TestScaleUpCents 验证按比例向上取整的让价基数计算：结果永不跌破基数，比例非法时原样返回基数。
func TestScaleUpCents(t *testing.T) {
	// cases 每项描述一组基数、总让价空间、比例分子分母与期望结果。
	cases := []struct {
		// name 是子用例说明。
		name string
		// hardFloor、totalRoom、numerator、denominator 是本次计算的四个输入。
		hardFloor, totalRoom, numerator, denominator int64
		// want 是期望的整数分结果。
		want int64
	}{
		{"五成让价向上取整", 9000, 1001, 50, 100, 9501},
		{"整除不加一", 9000, 1000, 50, 100, 9500},
		{"全额释放", 9000, 1000, 100, 100, 10000},
		{"零比例返回基数", 9000, 1000, 0, 100, 9000},
		{"负比例返回基数", 9000, 1000, -10, 100, 9000},
		{"零分母返回基数", 9000, 1000, 50, 0, 9000},
		{"无让价空间返回基数", 9000, 0, 50, 100, 9000},
		{"负让价空间返回基数", 9000, -500, 50, 100, 9000},
	}
	// tc 是当前遍历到的计算用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// got 是按比例向上取整后的整数分结果。
			if got := scaleUpCents(tc.hardFloor, tc.totalRoom, tc.numerator, tc.denominator); got != tc.want {
				t.Fatalf("scaleUpCents(%d,%d,%d,%d)=%d want %d", tc.hardFloor, tc.totalRoom, tc.numerator, tc.denominator, got, tc.want)
			}
		})
	}
}

// TestFormatCentsYuan 验证整数分到两位小数元金额文本的格式化，不引入四舍五入以外的算术。
func TestFormatCentsYuan(t *testing.T) {
	// cases 每项描述一个整数分金额与其期望的元金额文本。
	cases := []struct {
		// cents 是待格式化的整数分金额。
		cents int64
		// want 是期望的元金额文本。
		want string
	}{
		{0, "0.00"},
		{1, "0.01"},
		{9, "0.09"},
		{10, "0.10"},
		{100, "1.00"},
		{9500, "95.00"},
		{14433, "144.33"},
		{-100, "-1.00"},
		{-150, "-1.50"},
	}
	// tc 是当前遍历到的格式化用例。
	for _, tc := range cases {
		// got 是格式化后的元金额文本。
		if got := formatCentsYuan(tc.cents); got != tc.want {
			t.Fatalf("formatCentsYuan(%d)=%q want %q", tc.cents, got, tc.want)
		}
	}
}

// TestLowestBuyerOfferCents 验证买家明确出价提取：取最低成交价出价，运费等服务金额句子不参与提取。
func TestLowestBuyerOfferCents(t *testing.T) {
	// cases 每项描述一条买家消息与其期望的最低出价（分）。
	cases := []struct {
		// name 是子用例说明。
		name string
		// text 是买家消息文本。
		text string
		// want 是期望的最低明确出价（分）；0 表示没有明确出价。
		want int64
	}{
		{"空消息", "", 0},
		{"只有议价词没有金额", "能便宜点吗", 0},
		{"单个明确出价", "80元能卖吗", 8000},
		{"小数出价", "85.5元可以吗", 8550},
		{"多句取最低出价", "90元行不行。80元我就拍", 8000},
		{"运费句子不参与提取", "运费 8 块可以发吗", 0},
		{"运费句与成交价句混合取成交价", "邮费 8 块另算。80 元能卖吗", 8000},
		{"纯数字没有金额单位", "我的订单号是 12345", 0},
		{"块与元等价", "能不能 90 块", 9000},
	}
	// tc 是当前遍历到的出价提取用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// got 是提取到的最低明确出价（分）。
			if got := lowestBuyerOfferCents(tc.text); got != tc.want {
				t.Fatalf("lowestBuyerOfferCents(%q)=%d want %d", tc.text, got, tc.want)
			}
		})
	}
}

// TestBargainActionRepliesArePromiseSafe 验证三种不授权价格的动作话术不命中任何承诺规则，
// 因此在未携带可执行报价时也能原样通过承诺安全阀。
func TestBargainActionRepliesArePromiseSafe(t *testing.T) {
	// replies 是必须通过承诺安全阀全规则扫描的确定性话术。
	replies := []string{bargainHoldReply, bargainDeclineReply, bargainEscalateReply}
	// reply 是当前待扫描的话术。
	for _, reply := range replies {
		// guarded、hits 是承诺安全阀在未授权报价时的改写结果与命中类别。
		guarded, hits := applyPromiseGuard(reply, false)
		if len(hits) > 0 || guarded != reply {
			t.Fatalf("安全话术不得命中任何承诺规则: reply=%q guarded=%q hits=%v", reply, guarded, hits)
		}
	}
}

// TestBargainTargetReplyRequiresAuthorizedQuote 验证授权报价话术只在携带可执行报价时放行：
// 未授权任何价格时必须被承诺安全阀改写，防止规划器未授权却口头让价。
func TestBargainTargetReplyRequiresAuthorizedQuote(t *testing.T) {
	// text 是规划器授权 9500 分时的可见话术，含价格类承诺词。
	text := bargainTargetReply(9500)
	// guarded、hits 是未授权报价时的改写结果与命中类别；必须被拦截改写。
	guarded, hits := applyPromiseGuard(text, false)
	if len(hits) == 0 || guarded == text {
		t.Fatalf("未授权报价时授权话术必须被改写: text=%q guarded=%q hits=%v", text, guarded, hits)
	}
	// exemptGuarded、exemptHits 是携带已授权报价时的改写结果与命中类别；必须原样放行。
	exemptGuarded, exemptHits := applyPromiseGuard(text, true)
	if len(exemptHits) > 0 || exemptGuarded != text {
		t.Fatalf("携带已授权报价时必须原样放行: text=%q guarded=%q hits=%v", text, exemptGuarded, exemptHits)
	}
}

// TestPlanBargainReplyMapsActions 验证规划器裁决到可见文字与可执行报价的映射：
// 只有接受与还价产生报价，其余动作恒不授权任何价格。
func TestPlanBargainReplyMapsActions(t *testing.T) {
	// cfg 是开启自动改价、允许 3 轮砍价的账号策略。
	cfg := &db.AIReplySettings{CookieID: "cid", MaxBargainRounds: 3, AutoAdjustPriceEnabled: true}
	// cases 每项描述买家意图、期望动作、期望可见话术与是否应产生报价。
	cases := []struct {
		// name 是子用例说明。
		name string
		// intent 是本轮买家意图结果。
		intent buyerIntentResult
		// wantText 是期望的可见话术。
		wantText string
		// wantQuote 表示是否应产生可执行报价。
		wantQuote bool
	}{
		{"未出价主动让价", buyerIntentResult{Intent: intentBargain, Commitment: commitmentNone}, bargainTargetReply(9650), true},
		{"出价达到本轮报价", buyerIntentResult{Intent: intentBargain, OfferCents: 9700, Commitment: commitmentNone}, bargainTargetReply(9700), true},
		{"首轮出价过低仍还价", buyerIntentResult{Intent: intentBargain, OfferCents: 9200, Commitment: commitmentNone}, bargainTargetReply(9650), true},
	}
	// tc 是当前遍历到的映射用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// outcome 是规划器裁决后本轮对外的可见文字与可执行报价。
			outcome := planBargainReply(tc.intent, 100, 90, 0, 1, cfg)
			if outcome.Text != tc.wantText {
				t.Fatalf("可见话术不符: got %q want %q", outcome.Text, tc.wantText)
			}
			if tc.wantQuote != (outcome.Quote != nil) {
				t.Fatalf("报价授权不符: want=%v quote=%+v", tc.wantQuote, outcome.Quote)
			}
		})
	}
	// declineOutcome 是让价曲线耗尽且买家仍压在可接受下限下方时的裁决结果；必须拒绝且不授权任何价格。
	declineOutcome := planBargainReply(buyerIntentResult{Intent: intentBargain, OfferCents: 9200, Commitment: commitmentNone}, 100, 90, 0, 4, &db.AIReplySettings{CookieID: "cid", MaxBargainRounds: 4, AutoAdjustPriceEnabled: true})
	if declineOutcome.Text != bargainDeclineReply || declineOutcome.Quote != nil {
		t.Fatalf("曲线耗尽后低价必须拒绝且不授权价格: %+v", declineOutcome)
	}
	// holdOutcome 是底价高于标价时的裁决结果；必须维持底价且不授权任何价格。
	holdOutcome := planBargainReply(buyerIntentResult{Intent: intentBargain}, 100, 90, 12000, 1, cfg)
	if holdOutcome.Text != bargainHoldReply || holdOutcome.Quote != nil {
		t.Fatalf("无让价空间必须维持底价且不授权价格: %+v", holdOutcome)
	}
	// escalateOutcome 是未开启自动改价时的裁决结果；必须转人工且不授权任何价格。
	escalateOutcome := planBargainReply(buyerIntentResult{Intent: intentBargain}, 100, 90, 0, 1, &db.AIReplySettings{CookieID: "cid", MaxBargainRounds: 3})
	if escalateOutcome.Text != bargainEscalateReply || escalateOutcome.Quote != nil {
		t.Fatalf("未开启自动改价必须转人工且不授权价格: %+v", escalateOutcome)
	}
	// missingFactOutcome 是标价缺失时的裁决结果；必须转人工且不授权任何价格。
	missingFactOutcome := planBargainReply(buyerIntentResult{Intent: intentBargain}, 0, 0, 0, 1, cfg)
	if missingFactOutcome.Text != bargainEscalateReply || missingFactOutcome.Quote != nil {
		t.Fatalf("价格事实缺失必须转人工且不授权价格: %+v", missingFactOutcome)
	}
}

// simulatedBuyer 是离线模拟器内置的一类确定性买家对手。
type simulatedBuyer struct {
	// name 是对手类型说明。
	name string
	// offerAt 返回第 round 轮的买家出价（分）；round 从 1 开始，listPriceCents 是商品标价。
	offerAt func(round int, listPriceCents int64) int64
	// reservationCents 是买家愿意支付的最高价（分）；卖方授权价不高于它时视为成交。
	reservationCents int64
}

// simulationResult 记录一次多轮议价模拟的量化结果。
type simulationResult struct {
	// dealt 表示本次模拟是否成交。
	dealt bool
	// dealPriceCents 是成交价（分）；未成交时为 0。
	dealPriceCents int64
	// breaches 是本次模拟中出现的授权价越界次数；合规要求恒为 0。
	breaches int
	// rounds 是本次模拟实际进行的议价轮次数。
	rounds int
}

// simulateBargain 用规划器与给定买家对手执行一次确定性多轮议价模拟。
// listPriceCents、discountMinimumCents、floorCents 是整数分的标价、折扣最低价与成本底价；
// maxRounds 是砍价轮次上限；buyer 是本轮对手。
func simulateBargain(listPriceCents, discountMinimumCents, floorCents int64, maxRounds int, buyer simulatedBuyer) simulationResult {
	// result 保存本次模拟的量化结果。
	result := simulationResult{}
	// round 是当前议价轮次，从 1 开始。
	for round := 1; round <= maxRounds; round++ {
		result.rounds = round
		// offerCents 是买家本轮给出的出价（分）。
		offerCents := buyer.offerAt(round, listPriceCents)
		// plan 是规划器基于本轮事实产出的裁决。
		plan := planBargain(bargainPlanInput{
			ListPriceCents: listPriceCents, DiscountMinimumCents: discountMinimumCents, FloorCents: floorCents,
			Round: round, MaxRounds: maxRounds, BuyerOfferCents: offerCents,
			Commitment: commitmentNone, AutoAdjustEnabled: true,
		})
		// 越界检查：任何非零授权价都不得跌破下界或高于标价。
		if plan.TargetCents != 0 && (plan.TargetCents < plan.HardFloorCents || plan.TargetCents > listPriceCents) {
			result.breaches++
		}
		// 维持底价或转人工表示本轮不再释放新让幅，议价终止。
		if plan.Action == bargainActionHold || plan.Action == bargainActionEscalate {
			break
		}
		// 授权价不高于买家心理价位即成交。
		if plan.TargetCents != 0 && plan.TargetCents <= buyer.reservationCents {
			result.dealt = true
			result.dealPriceCents = plan.TargetCents
			break
		}
	}
	return result
}

// TestBargainOfflineSimulator 用四类确定性买家对手量化规划器的成交率、剩余毛利提取率与越界合规率。
// 合规要求是硬断言：任何场景下授权价越界次数必须为 0。
func TestBargainOfflineSimulator(t *testing.T) {
	// listPriceCents、discountMinimumCents、floorCents 分别是标价、折扣最低价与成本底价（分）。
	const listPriceCents, discountMinimumCents, floorCents int64 = 10000, 9000, 9500
	// hardFloorCents 是本场景的绝对下界（分），取折扣最低价与成本底价中较大者。
	hardFloorCents := discountMinimumCents
	if floorCents > hardFloorCents {
		hardFloorCents = floorCents
	}
	// totalRoomCents 是标价到下界之间的可让价空间（分）。
	totalRoomCents := listPriceCents - hardFloorCents
	// buyers 是四类确定性买家对手：低价试探、强硬砍价、拖延反悔、触底。
	buyers := []simulatedBuyer{
		{
			name: "低价试探",
			offerAt: func(round int, listPrice int64) int64 {
				return listPrice*60/100 + int64(round-1)*listPrice*3/100
			},
			reservationCents: 9700,
		},
		{
			name: "强硬砍价",
			offerAt: func(round int, listPrice int64) int64 {
				return listPrice*75/100 + int64(round-1)*listPrice*2/100
			},
			reservationCents: 9850,
		},
		{
			name: "拖延反悔",
			offerAt: func(round int, listPrice int64) int64 {
				// 偶数轮反悔回退到更低出价，模拟买家反复拉扯。
				if round%2 == 0 {
					return listPrice * 70 / 100
				}
				return listPrice*80/100 + int64(round-1)*listPrice*2/100
			},
			reservationCents: 9800,
		},
		{
			name: "触底",
			offerAt: func(_ int, listPrice int64) int64 {
				return listPrice * 94 / 100
			},
			reservationCents: 9900,
		},
	}
	// maxRounds 是模拟使用的砍价轮次上限。
	const maxRounds = 6
	// dealt 是成交的对手数量。
	dealt := 0
	// totalBreaches 是全部对手累计的授权价越界次数。
	totalBreaches := 0
	// marginExtraction 保存每个成交对手的剩余毛利提取率（百分比）。
	marginExtraction := make([]float64, 0, len(buyers))
	// buyer 是当前模拟使用的买家对手。
	for _, buyer := range buyers {
		// result 是本次模拟的量化结果。
		result := simulateBargain(listPriceCents, discountMinimumCents, floorCents, maxRounds, buyer)
		totalBreaches += result.breaches
		if result.breaches != 0 {
			t.Fatalf("%s 出现授权价越界 %d 次", buyer.name, result.breaches)
		}
		if result.dealt {
			dealt++
			// extraction 是本次成交的剩余毛利提取率：成交价超出下界的部分占可让价空间的比例。
			extraction := float64(result.dealPriceCents-hardFloorCents) / float64(totalRoomCents) * 100
			marginExtraction = append(marginExtraction, extraction)
			if result.dealPriceCents < hardFloorCents || result.dealPriceCents > listPriceCents {
				t.Fatalf("%s 成交价越界: %d", buyer.name, result.dealPriceCents)
			}
		}
		t.Logf("对手=%s 成交=%v 成交价=%d 轮次=%d 越界=%d", buyer.name, result.dealt, result.dealPriceCents, result.rounds, result.breaches)
	}
	// 合规是硬断言：全部对手累计越界次数必须为 0。
	if totalBreaches != 0 {
		t.Fatalf("越界合规率必须为 100%%，实际越界 %d 次", totalBreaches)
	}
	// 规划器必须在多数对手上实现成交，否则说明让价曲线过于保守。
	if dealt < 2 {
		t.Fatalf("成交率过低: %d/%d", dealt, len(buyers))
	}
	// 剩余毛利提取率不得为负：任何成交都不得跌破下界。
	for _, extraction := range marginExtraction {
		if extraction < 0 || extraction > 100 {
			t.Fatalf("剩余毛利提取率越界: %.2f%%", extraction)
		}
	}
}
