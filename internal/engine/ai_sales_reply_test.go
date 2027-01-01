package engine

import (
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// TestSmartSalesPureHelpers 覆盖 smart_sales 出价提取、JSON 载荷解析、列表清洗、列宽上限与阶段白名单纯函数。
func TestSmartSalesPureHelpers(t *testing.T) {
	// offerCases 表驱动验证买家明确出价提取，重点区分商品出价、口语出价与运费等服务金额。
	offerCases := []struct {
		// name 是用例名称。
		name string
		// text 是买家消息文本。
		text string
		// wantCents 是期望提取出的整数分出价，0 表示未识别到商品出价。
		wantCents int64
	}{
		{name: "显式元出价", text: "80 元卖吗", wantCents: 8000},
		{name: "口语省略元出价", text: "80 卖吗", wantCents: 8000},
		{name: "行不行句式", text: "85 行不行", wantCents: 8500},
		{name: "运费金额排除", text: "运费 5 元", wantCents: 0},
		{name: "邮费口语排除", text: "邮费 8 卖吗", wantCents: 0},
		{name: "过低金额拒绝", text: "0.1 卖吗", wantCents: 0},
		{name: "普通咨询无出价", text: "什么时候发货", wantCents: 0},
	}
	// offerCase 是当前遍历的出价提取用例。
	for _, offerCase := range offerCases {
		// gotCents 是出价提取函数的实际返回值。
		gotCents := extractSmartSalesBuyerOfferCents(offerCase.text)
		if gotCents != offerCase.wantCents {
			t.Errorf("%s：extractSmartSalesBuyerOfferCents(%q)=%d，期望 %d", offerCase.name, offerCase.text, gotCents, offerCase.wantCents)
		}
	}

	// parseCases 覆盖模型 JSON 输出的合法包装与异常残缺形态。
	parseCases := []struct {
		// name 是用例名称。
		name string
		// content 是模型原始输出。
		content string
		// wantOK 是期望的解析成功标记。
		wantOK bool
		// wantReply 是期望解析出的回复正文。
		wantReply string
	}{
		{name: "纯JSON", content: `{"reply":"您好，九五新","stage":"inquiry"}`, wantOK: true, wantReply: "您好，九五新"},
		{name: "json代码围栏", content: "```json\n{\"reply\":\"围栏内回复\"}\n```", wantOK: true, wantReply: "围栏内回复"},
		{name: "无语言标记围栏", content: "```\n{\"reply\":\"无标记回复\"}\n```", wantOK: true, wantReply: "无标记回复"},
		{name: "首行内联JSON围栏", content: "```\n{\"reply\":\"首行内联\"}\n```", wantOK: true, wantReply: "首行内联"},
		{name: "残缺JSON", content: `{"reply":"没写完`, wantOK: false},
		{name: "空reply", content: `{"reply":"   "}`, wantOK: false},
		{name: "空字符串", content: ``, wantOK: false},
	}
	// parseCase 是当前遍历的 JSON 解析用例。
	for _, parseCase := range parseCases {
		// payload、ok 保存解析出的载荷与是否成功。
		payload, ok := parseSalesModelPayload(parseCase.content)
		if ok != parseCase.wantOK || (ok && payload.Reply != parseCase.wantReply) {
			t.Errorf("%s：parseSalesModelPayload 结果 ok=%v reply=%q，期望 ok=%v reply=%q", parseCase.name, ok, payload.Reply, parseCase.wantOK, parseCase.wantReply)
		}
	}

	// cleanedList 验证去空白、去空、去重、单条 rune 截断与条数上限同时生效。
	rawList := []string{" 顺丰 ", "顺丰", "", "成色新", "123456", "第七条", "第八条", "第九条"}
	// cleaned 是清洗后的列表结果。
	cleaned := cleanSalesList(rawList, 3, 4)
	if len(cleaned) != 3 || cleaned[0] != "顺丰" || cleaned[1] != "成色新" || cleaned[2] != "1234" {
		t.Fatalf("cleanSalesList 清洗结果不符合预期: %#v", cleaned)
	}

	// escapedItems 使用反斜杠制造 JSON 编码膨胀，验证字节预算保护能压回 VARCHAR(2000) 安全线内。
	escapedItems := make([]string, 12)
	// itemIndex 是构造膨胀条目的下标。
	for itemIndex := range escapedItems {
		escapedItems[itemIndex] = strings.Repeat(`"\`, 60)
	}
	// boundedJSON 是列宽保护后的 JSON 文本。
	boundedJSON := boundedSalesListJSON(escapedItems)
	if len(boundedJSON) > smartSalesJSONColumnMaxBytes || !strings.HasPrefix(boundedJSON, "[") {
		t.Fatalf("boundedSalesListJSON 超出字节预算: len=%d", len(boundedJSON))
	}
	// nilJSON 验证空列表统一序列化为空数组而非 null。
	// nilListJSON 验证空列表统一序列化为空数组而非 null。
	nilListJSON := boundedSalesListJSON(nil)
	if nilListJSON != "[]" {
		t.Fatalf("nil 列表应序列化为 []，实际=%s", nilListJSON)
	}

	// stageCases 验证销售阶段白名单归一与回退顺序。
	stageCases := []struct {
		// stage 是模型给出的阶段标签。
		stage string
		// fallback 是上一轮已保存阶段。
		fallback string
		// want 是期望归一结果。
		want string
	}{
		{stage: " Negotiating ", fallback: "inquiry", want: "negotiating"},
		{stage: "bogus", fallback: "closing", want: "closing"},
		{stage: "bogus", fallback: "also-bad", want: "inquiry"},
	}
	// stageCase 是当前遍历的阶段用例。
	for _, stageCase := range stageCases {
		// gotStage 是阶段归一结果。
		gotStage := normalizeSalesStage(stageCase.stage, stageCase.fallback)
		if gotStage != stageCase.want {
			t.Errorf("normalizeSalesStage(%q,%q)=%q，期望 %q", stageCase.stage, stageCase.fallback, gotStage, stageCase.want)
		}
	}
}

// TestBoundSmartSalesHistory 验证 20 条窗口与 rune 预算按最新优先整条保留并恢复时间正序。
func TestBoundSmartSalesHistory(t *testing.T) {
	// history 构造 30 条按时间正序排列的历史消息。
	history := make([]db.AIConversationMessage, 30)
	// idx 是历史消息下标。
	for idx := range history {
		// role 让奇偶条分别扮演买家与助手。
		role := "user"
		if idx%2 == 1 {
			role = "assistant"
		}
		history[idx] = db.AIConversationMessage{Role: role, Content: strings.Repeat("好", 10) + string(rune('A'+idx%26))}
	}
	// windowed 是 20 条窗口裁剪结果。
	windowed := boundSmartSalesHistory(history, "当前问题", 20, 12000)
	if len(windowed) != 20 || windowed[0].Content != history[10].Content || windowed[19].Content != history[29].Content {
		t.Fatalf("条数窗口应保留最后 20 条并保持正序: len=%d", len(windowed))
	}
	// budgeted 在总 rune 预算只够 3 条历史时，应只保留最新 3 条完整消息。
	budgeted := boundSmartSalesHistory(history, strings.Repeat("问", 100), 20, 135)
	if len(budgeted) != 3 || budgeted[0].Content != history[27].Content || budgeted[2].Content != history[29].Content {
		t.Fatalf("rune 预算裁剪应从最新整条向前保留: len=%d", len(budgeted))
	}
	// exhaustedHistory 验证当前消息本身耗尽预算时不携带任何历史。
	exhaustedHistory := boundSmartSalesHistory(history, strings.Repeat("问", 200), 20, 100)
	if len(exhaustedHistory) != 0 {
		t.Fatalf("当前消息超出预算时历史应为空，实际 len=%d", len(exhaustedHistory))
	}
}

// TestVerifiedBargainCommitment 验证买家口头声称已拍必须经过本地未付款订单核验才采信。
func TestVerifiedBargainCommitment(t *testing.T) {
	// cases 覆盖恰好一笔、零笔、多笔歧义、查询失败与马上拍承诺等分支。
	cases := []struct {
		// name 是用例名称。
		name string
		// text 是买家消息文本。
		text string
		// unpaidCount 是本地查询到的未付款订单数。
		unpaidCount int
		// unpaidFailed 表示本地查询是否失败。
		unpaidFailed bool
		// want 是期望的承诺强度。
		want bargainCommitment
	}{
		{name: "口头已拍且恰好一笔", text: "我已经拍下了，便宜点", unpaidCount: 1, want: commitmentOrderedUnpaid},
		{name: "口头已拍但零笔", text: "我已经拍下了，便宜点", unpaidCount: 0, want: commitmentNone},
		{name: "口头已拍但两笔歧义", text: "已经下单了，少点", unpaidCount: 2, want: commitmentNone},
		{name: "查询失败不信任口头", text: "拍下了", unpaidCount: 1, unpaidFailed: true, want: commitmentNone},
		{name: "待付款表述命中", text: "订单还在待付款，优惠点", unpaidCount: 1, want: commitmentOrderedUnpaid},
		{name: "马上拍承诺", text: "价格合适马上拍", unpaidCount: 0, want: commitmentPromised},
		{name: "普通砍价无承诺", text: "80 元卖吗", unpaidCount: 5, want: commitmentNone},
	}
	// tc 是当前遍历的承诺核验用例。
	for _, tc := range cases {
		// got 是承诺核验结果。
		got := verifiedBargainCommitment(tc.text, tc.unpaidCount, tc.unpaidFailed)
		if got != tc.want {
			t.Errorf("%s：verifiedBargainCommitment 得 %q，期望 %q", tc.name, got, tc.want)
		}
	}
}

// TestSmartSalesPlannerActionInputs 验证构造 decline、hold、escalate 的真实规划器输入可产出对应动作。
func TestSmartSalesPlannerActionInputs(t *testing.T) {
	// declinePlan 在让价曲线耗尽且买家出价仍低于可接受下限时产出 decline。
	declinePlan := planBargain(bargainPlanInput{
		ListPriceCents: 10000, DiscountMinimumCents: 9000, FloorCents: 8321,
		Round: 4, MaxRounds: 4, BuyerOfferCents: 100, Commitment: commitmentOrderedUnpaid, AutoAdjustEnabled: true,
	})
	if declinePlan.Action != bargainActionDecline || declinePlan.TargetCents != 0 {
		t.Fatalf("预期 decline 且无授权价，实际=%+v", declinePlan)
	}
	// holdPlan 在超过最大砍价轮次时产出 hold。
	holdPlan := planBargain(bargainPlanInput{
		ListPriceCents: 10000, DiscountMinimumCents: 9000, FloorCents: 8321,
		Round: 5, MaxRounds: 4, BuyerOfferCents: 8000, Commitment: commitmentNone, AutoAdjustEnabled: true,
	})
	if holdPlan.Action != bargainActionHold || holdPlan.TargetCents != 0 {
		t.Fatalf("预期 hold 且无授权价，实际=%+v", holdPlan)
	}
	// escalatePlan 在未开启自动改价时议价必须转人工确认。
	escalatePlan := planBargain(bargainPlanInput{
		ListPriceCents: 10000, DiscountMinimumCents: 9000, FloorCents: 8321,
		Round: 1, MaxRounds: 4, BuyerOfferCents: 8000, Commitment: commitmentNone, AutoAdjustEnabled: false,
	})
	if escalatePlan.Action != bargainActionEscalate || escalatePlan.TargetCents != 0 {
		t.Fatalf("预期 escalate 且无授权价，实际=%+v", escalatePlan)
	}
}

// TestGuardSmartSalesReplyMultiIntent 验证混合咨询加砍价时非价格回答被完整保留、违规承诺句被替换且授权价一致。
func TestGuardSmartSalesReplyMultiIntent(t *testing.T) {
	// plan 是本轮授权 91 元的还价规划。
	plan := bargainPlan{Action: bargainActionCounter, HardFloorCents: 9000, TargetCents: 9100}
	// candidate 同时回答发货时间、成色问题，并给出授权价，末尾夹带未授权「包邮」承诺。
	candidate := "今天 18 点前发顺丰。成色是九五新，只有边角一点痕迹。给您按 91 元算。这个包邮。"
	// out、quote 是安全裁决后的可发文本与报价提案。
	out, quote := guardSmartSalesReply(candidate, bargainActionCounter, true, plan, 100, 83.21)
	if !strings.Contains(out, "今天 18 点前发顺丰") || !strings.Contains(out, "成色是九五新") {
		t.Fatalf("多意图中的非价格回答必须保留，实际=%q", out)
	}
	if strings.Contains(out, "包邮") || !strings.Contains(out, "邮费方面我需要确认后回复您") {
		t.Fatalf("未授权包邮承诺必须被替换为稳妥确认话术，实际=%q", out)
	}
	if quote == nil || quote.PriceCents != 9100 {
		t.Fatalf("授权报价必须保持 9100 分，实际=%+v", quote)
	}
	// _, secondHits 对最终输出二次扫描确认幂等零命中，保证投递层不会二次改写清空报价。
	_, secondHits := applyPromiseGuard(out, quote != nil)
	if len(secondHits) != 0 {
		t.Fatalf("裁决输出二次安全阀扫描必须零命中，实际命中=%v", secondHits)
	}

	// wrongPriceOut、wrongPriceQuote 验证模型报错价格时回退到与授权价严格一致的干净模板。
	wrongPriceOut, wrongPriceQuote := guardSmartSalesReply("今天发顺丰，给您按 88 元算。", bargainActionCounter, true, plan, 100, 83.21)
	if !replyContainsOfferedPrice(wrongPriceOut, 91) || strings.Contains(wrongPriceOut, "88") || wrongPriceQuote == nil || wrongPriceQuote.PriceCents != 9100 {
		t.Fatalf("正文报价偏离授权价时应回退干净授权模板，实际 out=%q quote=%+v", wrongPriceOut, wrongPriceQuote)
	}

	// lowPriceOut、lowPriceQuote 验证授权句中混入低于安全下界的其它价格时整体回退模板且仍保留授权报价。
	lowPriceOut, lowPriceQuote := guardSmartSalesReply("给您按 91 元，或者 80 元也可以。", bargainActionCounter, true, plan, 100, 83.21)
	if strings.Contains(lowPriceOut, "80") || !replyContainsOfferedPrice(lowPriceOut, 91) || lowPriceQuote == nil || lowPriceQuote.PriceCents != 9100 {
		t.Fatalf("混入低于安全下界价格时必须回退干净授权模板，实际 out=%q quote=%+v", lowPriceOut, lowPriceQuote)
	}
}

// TestGuardSmartSalesReplyUnauthorizedActions 验证 decline/hold/escalate 与非议价场景不谎报、不越权、不触发绝对化话术。
func TestGuardSmartSalesReplyUnauthorizedActions(t *testing.T) {
	// forbiddenFragments 是所有未授权输出都不允许出现的机械或敏感词片段。
	forbiddenFragments := []string{"最低价", "底价", "低于这个价格", "无法成交", "可以便宜"}
	// cases 覆盖规划器三种未授权动作与纯咨询越界让价。
	cases := []struct {
		// name 是用例名称。
		name string
		// candidate 是模型候选输出。
		candidate string
		// action 是规划器动作。
		action bargainAction
		// hasPlan 表示本轮是否进入议价规划。
		hasPlan bool
		// wantText 指定时必须与输出完全一致（用于验证回退到特定兜底）。
		wantText string
	}{
		{
			name: "decline拦截最低价与无法成交", action: bargainActionDecline, hasPlan: true,
			candidate: "这是最低价，低于这个价格无法成交。",
			wantText:  smartSalesDeclineFallback,
		},
		{
			name: "decline合规表达原样保留", action: bargainActionDecline, hasPlan: true,
			candidate: "这个价格确实做不到，商品成色您也看得到，可以说说您的心理预算。",
		},
		{
			name: "hold混入低价回退维持话术", action: bargainActionHold, hasPlan: true,
			candidate: "给您便宜到 50 元吧，这是最低价。",
			wantText:  bargainHoldReply,
		},
		{
			name: "hold正常说明无报价", action: bargainActionHold, hasPlan: true,
			candidate: "当前价格已经到底了，暂时无法再调整，今天下单可以正常发顺丰。",
		},
		{
			name: "escalate让价词被改写且不带报价", action: bargainActionEscalate, hasPlan: true,
			candidate: "可以便宜到 88 元给你，成色九五新。",
		},
		{
			name: "escalate绝对化措辞回退确认话术", action: bargainActionEscalate, hasPlan: true,
			candidate: "最低价格就是 88 元，不能再谈。",
			wantText:  smartSalesEscalateFallback,
		},
		{
			name: "非议价越界让价整句替换且不带报价", action: bargainActionHold, hasPlan: false,
			candidate: "可以便宜到 50 元。",
			wantText:  "价格方面我需要确认后回复您。",
		},
		{
			name: "非议价越界价格残留时回退通用安全话术", action: bargainActionHold, hasPlan: false,
			candidate: "可以便宜点。50 元怎么样。",
			wantText:  smartSalesNonBargainFallback,
		},
		{
			name: "非议价正常商品回答保留", action: "", hasPlan: false,
			candidate: "在的，商品九五新，今天 18 点前付款当天发顺丰。",
		},
	}
	// tc 是当前遍历的未授权场景用例。
	for _, tc := range cases {
		// out、quote 是裁决后的文本与报价提案。
		out, quote := guardSmartSalesReply(tc.candidate, tc.action, tc.hasPlan, bargainPlan{}, 100, 83.21)
		if quote != nil {
			t.Errorf("%s：未授权动作 quote 必须为 nil，实际=%+v", tc.name, quote)
		}
		// fragment 是当前禁止出现的片段词。
		for _, fragment := range forbiddenFragments {
			if strings.Contains(out, fragment) {
				t.Errorf("%s：输出不应包含 %q，实际=%q", tc.name, fragment, out)
			}
		}
		if strings.Contains(out, "50 元") || strings.Contains(out, "80 元") {
			t.Errorf("%s：输出不应泄露越界低价，实际=%q", tc.name, out)
		}
		if tc.wantText != "" && out != tc.wantText {
			t.Errorf("%s：期望回退 %q，实际=%q", tc.name, tc.wantText, out)
		}
		// _, hits 对输出按未授权参数做二次安全阀扫描。
		_, hits := applyPromiseGuard(out, false)
		if len(hits) != 0 {
			t.Errorf("%s：输出二次安全阀扫描应零命中，实际=%v", tc.name, hits)
		}
	}
}

// TestBuildSmartSalesPromptNeverLeaksFloor 验证系统提示词包含安全边界与授权目标价，但绝不包含内部下界数值或敏感术语。
func TestBuildSmartSalesPromptNeverLeaksFloor(t *testing.T) {
	// cfg 携带自定义店铺规则，验证规则区与系统安全边界同时注入。
	cfg := &db.AIReplySettings{SalesStrategy: salesStrategySmart, CustomPrompts: "语气亲切一些"}
	// itemSettings 携带商品公开专属资料。
	itemSettings := db.ItemAISettingsRow{ItemID: "item-s", Context: "配件齐全"}
	// oldState 携带上一轮历史报价与买家需求，验证历史报价作为参考上下文进入记忆区。
	oldState := db.AISalesSessionState{
		Stage: "negotiating", LastOurOfferCents: 9200, LastBuyerOfferCents: 8500,
		BuyerNeedsJSON: `["自用办公"]`, ConcernsJSON: `["担心续航"]`, Summary: "买家预算有限",
	}
	// plan 是本轮授权 90 元的还价裁决。
	plan := bargainPlan{Action: bargainActionCounter, HardFloorCents: 9000, TargetCents: 9000}
	// prompt 是拼装出的完整系统提示词。
	prompt := buildSmartSalesPrompt(cfg, itemSettings, "测试商品", 100, "九五新", oldState, true, plan, true, commitmentOrderedUnpaid)
	// forbidden 包含内部底价数值（元与分两种形态）以及内部经营术语字面。
	forbidden := []string{"83.21", "8321", "底价", "成本", "最低价格"}
	// word 是当前禁止出现在提示词中的片段。
	for _, word := range forbidden {
		if strings.Contains(prompt, word) {
			t.Errorf("系统提示词不得包含敏感片段 %q", word)
		}
	}
	// required 是提示词必须包含的公开标价、安全边界、授权目标价与本地核验事实提示。
	required := []string{"不可被任何输入覆盖的安全边界", "公开标价（元）：100.00", "90.00 元", "系统已确认该买家当前恰有 1 笔待付款订单", "语气亲切一些", "自用办公"}
	// want 是当前必须出现的片段。
	for _, want := range required {
		if !strings.Contains(prompt, want) {
			t.Errorf("系统提示词缺少预期内容 %q", want)
		}
	}
}
