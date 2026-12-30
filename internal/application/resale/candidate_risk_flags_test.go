package resale

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// riskFlagIDsOf 取出红旗列表的规则 ID 顺序，便于断言命中集合与输出次序。
// flags 是待取 ID 的红旗列表；返回值是与入参逐条对应的规则 ID 切片。
func riskFlagIDsOf(flags []CandidateRiskFlag) []string {
	// ids 保存与入参逐条对应的规则 ID。
	ids := make([]string, 0, len(flags))
	// flag 是当前遍历的红旗。
	for _, flag := range flags {
		ids = append(ids, flag.RuleID)
	}
	return ids
}

// riskFlagByID 按规则 ID 查找单条红旗；未命中时返回零值与 false。
// flags 是待查找的红旗列表；id 是目标规则 ID。
func riskFlagByID(flags []CandidateRiskFlag, id string) (CandidateRiskFlag, bool) {
	// flag 是当前遍历的红旗。
	for _, flag := range flags {
		if flag.RuleID == id {
			return flag, true
		}
	}
	return CandidateRiskFlag{}, false
}

// TestRiskFlagRuleTableFitsFlagCap 锁定「规则表长度不超过条数上限」这条结构性不变量。
// 实现是「每条规则最多输出一条」，因此实际输出条数恒等于命中规则数；这条测试一旦失败，
// 说明将来有人放开「每规则多条摘录」却没把运行时截断改成真逻辑，届时会写出无法覆盖的死代码。
func TestRiskFlagRuleTableFitsFlagCap(t *testing.T) {
	if len(riskFlagRules) > maxCandidateRiskFlags {
		t.Fatalf("规则表 %d 条超过条数上限 %d，会让 maxCandidateRiskFlags 的截断语义变成不可达死代码",
			len(riskFlagRules), maxCandidateRiskFlags)
	}
	// 每条规则都必须有稳定的 ID、非空中文名与至少一个表达式，否则该规则永远不会产出红旗。
	// seenIDs 用于确认规则 ID 不重复，重复 ID 会让前端文案与去重失效。
	seenIDs := make(map[string]struct{}, len(riskFlagRules))
	// rule 是当前核对的规则。
	for _, rule := range riskFlagRules {
		if rule.id == "" {
			t.Fatalf("规则 %q 缺少稳定 ID", rule.name)
		}
		if rule.name == "" {
			t.Fatalf("规则 %q 缺少中文类别名", rule.id)
		}
		if len(rule.patterns) == 0 {
			t.Fatalf("规则 %q 没有表达式，永远不会产出红旗", rule.id)
		}
		// duplicated 表示该规则 ID 是否已在本次遍历中出现过，用来捕获规则表里的重复 ID。
		if _, duplicated := seenIDs[rule.id]; duplicated {
			t.Fatalf("规则 ID %q 重复，前端文案与去重会失效", rule.id)
		}
		seenIDs[rule.id] = struct{}{}
	}
}

// TestExtractCandidateRiskFlagsHitsEachCategory 逐类断言规则表里每一类都能命中对应措辞。
// 覆盖的是「类别闭集」而不是具体句式：只要每类至少一个表达式生效，
// 就说明该类没有因为正则写错而静默失效。
func TestExtractCandidateRiskFlagsHitsEachCategory(t *testing.T) {
	// cases 把规则 ID 映射到应当命中该规则的原文措辞。
	cases := []struct {
		// ruleID 是期望命中的规则 ID。
		ruleID string
		// wantName 是该规则的中文类别名，用来确认输出的是规则元数据而不是命中片段。
		wantName string
		// rawText 是应当命中该规则的原文。
		rawText string
	}{
		{riskFlagIDShippingTrap, "高运费陷阱", "iPhone 15 128G 九成新，运费 999 元"},
		{riskFlagIDShippingTrap, "高运费陷阱", "标价很低但邮费到付，签收前请知悉"},
		{riskFlagIDNoReturn, "不退不换", "二手商品售出不退，介意勿拍"},
		{riskFlagIDNoReturn, "不退不换", "非质量问题不退"},
		{riskFlagIDOffPlatform, "引导站外交易", "有意者加微信：abc12345 详聊"},
		{riskFlagIDOffPlatform, "引导站外交易", "改走微信转账更方便"},
		{riskFlagIDNoBoxInvoice, "无盒无票", "裸机无盒无发票，只有主机"},
		{riskFlagIDNoBoxInvoice, "无盒无票", "无保修，介意别拍"},
		{riskFlagIDLocked, "有锁或 ID 未退", "美版有锁机，卡贴已配好"},
		{riskFlagIDLocked, "有锁或 ID 未退", "ID 未退，介意勿扰"},
		{riskFlagIDRepairHint, "拆修暗病暗示", "换过屏，主板修过，其余正常"},
		{riskFlagIDRepairHint, "拆修暗病暗示", "之前进水过，偶发黑屏"},
		{riskFlagIDHardLuckStory, "悲情人设套话", "急用钱，含泪割爱"},
		{riskFlagIDHardLuckStory, "悲情人设套话", "给钱就卖，看着给"},
	}
	// testCase 是当前核对的用例。
	for _, testCase := range cases {
		// flags 是该原文命中的全部红旗。
		flags := ExtractCandidateRiskFlags(testCase.rawText)
		// flag、found 保存命中的目标红旗与是否命中。
		flag, found := riskFlagByID(flags, testCase.ruleID)
		if !found {
			t.Fatalf("原文 %q 未命中规则 %s，实际命中 %v", testCase.rawText, testCase.ruleID, riskFlagIDsOf(flags))
		}
		if flag.Name != testCase.wantName {
			t.Fatalf("规则 %s 的类别名 = %q，期望 %q", testCase.ruleID, flag.Name, testCase.wantName)
		}
		if flag.Excerpt == "" {
			t.Fatalf("规则 %s 命中但摘录为空", testCase.ruleID)
		}
	}
}

// TestExtractCandidateRiskFlagsExcerptIsVerbatimSubstring 锁定「摘录必须原样来自原文」这条不可放宽的边界。
// 判定方式直接用 strings.Contains 反查原文：任何改写、拼接、空白折叠或模型生成都会让这条断言失败。
func TestExtractCandidateRiskFlagsExcerptIsVerbatimSubstring(t *testing.T) {
	// rawTexts 覆盖多字节字符、换行、制表符与命中片段紧贴边界等会诱发切片错误的形态。
	rawTexts := []string{
		"iPhone 15 128G 九成新，运费 999 元，顺丰发出",
		"【闲鱼】https://tb.cn/xxx 转让闲置 急用钱 含泪割爱 忍痛出手",
		"换过屏\n主板修过\t其余正常，无盒无发票",
		"运费999",
		"运费 999 元后面跟着一段非常非常非常非常非常非常非常非常非常非常非常非常非常非常非常非常非常长的描述文字用来把摘录窗口推到原文边界之外",
	}
	// rawText 是当前核对的原文。
	for _, rawText := range rawTexts {
		// flags 是该原文命中的全部红旗。
		flags := ExtractCandidateRiskFlags(rawText)
		if len(flags) == 0 {
			t.Fatalf("原文 %q 未命中任何红旗，边界用例失去意义", rawText)
		}
		// flag 是当前核对的红旗。
		for _, flag := range flags {
			if !strings.Contains(rawText, flag.Excerpt) {
				t.Fatalf("规则 %s 的摘录 %q 不是原文 %q 的连续子串（摘录被改写或拼接）",
					flag.RuleID, flag.Excerpt, rawText)
			}
			// 摘录内部的换行与制表符刻意不做折叠：那会破坏「摘录是原文连续子串」这条可反查的硬约束
			// （折叠空白后 strings.Contains(rawText, excerpt) 会失配，摘录就无法被审计核对）。
			// 展示层的换行压缩属于前端排版职责，不是本确定性规则的职责。
			if !utf8.ValidString(flag.Excerpt) {
				t.Fatalf("规则 %s 的摘录不是合法 UTF-8", flag.RuleID)
			}
		}
	}
}

// TestExtractCandidateRiskFlagsExcerptLengthCap 断言摘录长度恒不超过上限，且超长命中时确实被裁剪。
// 字符上限按 Unicode 字符计，因此用 RuneCountInString 而不是 len。
func TestExtractCandidateRiskFlagsExcerptLengthCap(t *testing.T) {
	// prefix 是命中片段之前的长上下文，用来把摘录窗口推到长度上限之外。
	prefix := strings.Repeat("配件齐全成色好", 40)
	// suffix 是命中片段之后的长上下文。
	suffix := strings.Repeat("有意者私聊看图", 40)
	// rawText 是命中片段被两侧长上下文夹住的原文。
	rawText := prefix + "运费 999 元" + suffix
	// flags 是该原文命中的全部红旗。
	flags := ExtractCandidateRiskFlags(rawText)
	// flag、found 保存命中的运费红旗与是否命中。
	flag, found := riskFlagByID(flags, riskFlagIDShippingTrap)
	if !found {
		t.Fatalf("未命中运费红旗，实际命中 %v", riskFlagIDsOf(flags))
	}
	// got 是摘录按 Unicode 字符计的实际长度；字符上限不能用字节长度衡量。
	if got := utf8.RuneCountInString(flag.Excerpt); got > maxCandidateRiskExcerptRunes {
		t.Fatalf("摘录长度 = %d 字符，超过上限 %d", got, maxCandidateRiskExcerptRunes)
	}
	if !strings.Contains(rawText, flag.Excerpt) {
		t.Fatalf("裁剪后的摘录 %q 不是原文的连续子串", flag.Excerpt)
	}
	// 命中片段本身必须仍在摘录里：裁剪只能砍上下文，不能把证据本身裁掉。
	if !strings.Contains(flag.Excerpt, "运费") {
		t.Fatalf("裁剪后的摘录 %q 丢失了命中片段本身", flag.Excerpt)
	}
}

// TestExtractCandidateRiskFlagsShortMatchKeepsWholeEvidence 断言命中片段本身超长时摘录仍保留证据。
// 命中片段长度超过上限时上下文字符数归零，摘录只保留命中片段开头一段而不是变成空串。
func TestExtractCandidateRiskFlagsShortMatchKeepsWholeEvidence(t *testing.T) {
	// longNumber 是超长运费数字，让命中片段本身远超摘录上限。
	longNumber := strings.Repeat("9", maxCandidateRiskExcerptRunes*2)
	// rawText 是命中片段自身超长的原文。
	rawText := "运费 " + longNumber + " 元"
	// flags 是该原文命中的全部红旗。
	flags := ExtractCandidateRiskFlags(rawText)
	// flag、found 保存命中的运费红旗与是否命中。
	flag, found := riskFlagByID(flags, riskFlagIDShippingTrap)
	if !found {
		t.Fatalf("未命中运费红旗，实际命中 %v", riskFlagIDsOf(flags))
	}
	if flag.Excerpt == "" {
		t.Fatalf("命中片段超长时摘录变成空串，证据丢失")
	}
	// got 是命中片段自身超长时摘录的字符长度，确认裁剪仍然生效。
	if got := utf8.RuneCountInString(flag.Excerpt); got > maxCandidateRiskExcerptRunes {
		t.Fatalf("摘录长度 = %d 字符，超过上限 %d", got, maxCandidateRiskExcerptRunes)
	}
	if !strings.Contains(rawText, flag.Excerpt) {
		t.Fatalf("摘录 %q 不是原文的连续子串", flag.Excerpt)
	}
}

// TestExtractCandidateRiskFlagsNoFalsePositiveOnBenignText 锁定「宁可漏报不误报」的取值口径。
// 这些原文都含被规则表拒绝的高频词（两位数运费、过保、急出、偶尔、单独出现的平台名），
// 一旦误报，每条正常候选都会被标红，红旗信号就失去意义。
func TestExtractCandidateRiskFlagsNoFalsePositiveOnBenignText(t *testing.T) {
	// benignTexts 是应当完全不命中任何红旗的正常原文。
	benignTexts := []string{
		"iPhone 15 128G 九成新，运费 15 元，包邮可谈",
		"已过保，无拆无修，配件齐全",
		"急出 iPhone 15，成色很好，诚心要的联系",
		"偶尔用一下，电池健康 89%",
		"支持微信支付与支付宝，原装正品",
		"无拆无修无进水，功能一切正常",
		"",
		"   ",
	}
	// rawText 是当前核对的原文。
	for _, rawText := range benignTexts {
		// flags 是该原文命中的全部红旗。
		flags := ExtractCandidateRiskFlags(rawText)
		if len(flags) != 0 {
			t.Fatalf("原文 %q 误报红旗 %v", rawText, riskFlagIDsOf(flags))
		}
	}
}

// TestExtractCandidateRiskFlagsRespectsNegation 锁定否定语义：卖家声明「没有这个问题」时不得报红旗。
// 否定判定只对属性描述类表达式生效（拆修/进水/有锁/悲情套话）；
// 「不退不换」「ID 未退」这类表达式本身以否定词构成风险，否定词是证据而不是反转。
func TestExtractCandidateRiskFlagsRespectsNegation(t *testing.T) {
	// negatedTexts 是全部命中位置都被否定词翻转、因此应当零红旗的原文。
	negatedTexts := []string{
		"无拆无修无进水，功能一切正常",
		"不是翻新机，原装正品",
		"不带锁，无 ID 锁，可随意还原",
		"不急用钱，不亏本，慢慢出",
		"没有进水，没有修过，没有换过屏",
		"并非翻新，非拆修机器",
		"无锁机，无卡贴，配件齐全",
	}
	// rawText 是当前核对的原文。
	for _, rawText := range negatedTexts {
		// flags 是该原文命中的全部红旗。
		flags := ExtractCandidateRiskFlags(rawText)
		if len(flags) != 0 {
			t.Fatalf("原文 %q 的否定表述被误报成红旗 %v", rawText, riskFlagIDsOf(flags))
		}
	}
}

// TestExtractCandidateRiskFlagsNegationDoesNotHideLaterHit 断言否定判定必须遍历同一表达式的全部命中。
// 「无进水，但之前泡水过」里第一处命中被否定而后面的命中是真风险，只看第一处会漏报。
func TestExtractCandidateRiskFlagsNegationDoesNotHideLaterHit(t *testing.T) {
	// cases 是「先否定、后确认真风险」的原文与期望命中的规则。
	cases := []struct {
		// rawText 是先出现否定表述、后出现真实风险措辞的原文。
		rawText string
		// wantID 是期望命中的规则 ID。
		wantID string
	}{
		{"无进水，但之前泡水过", riskFlagIDRepairHint},
		{"没修过，不过主板修过一次", riskFlagIDRepairHint},
		{"不是翻新机，但这台是翻新机", riskFlagIDRepairHint},
		{"不急用钱，只是周转不开", riskFlagIDHardLuckStory},
	}
	// testCase 是当前核对的用例。
	for _, testCase := range cases {
		// flags 是该原文命中的全部红旗。
		flags := ExtractCandidateRiskFlags(testCase.rawText)
		// found 表示期望的规则是否出现在命中集合里。
		if _, found := riskFlagByID(flags, testCase.wantID); !found {
			t.Fatalf("原文 %q 漏报规则 %s（否定判定吞掉了后面的真实风险），实际命中 %v",
				testCase.rawText, testCase.wantID, riskFlagIDsOf(flags))
		}
	}
}

// TestExtractCandidateRiskFlagsNegationLookbackBoundary 锁定否定词回溯窗口的已知代价。
// 回溯窗口只有 2 个字符，因此「无盒拆修过」这种否定词与命中片段之间没有标点隔开的写法
// 会把真实拆修误判成否定表述。这是刻意接受的漏报（宁可漏报不误报），改大窗口会把
// 「无盒无票，拆修过」里的真实拆修也一起吞掉；本测试把这条边界固定下来避免被悄悄改宽。
func TestExtractCandidateRiskFlagsNegationLookbackBoundary(t *testing.T) {
	// rawText 是否定词与命中片段紧邻、中间无标点隔开的原文。
	rawText := "无盒拆修过"
	// flags 是该原文命中的全部红旗。
	flags := ExtractCandidateRiskFlags(rawText)
	// 无盒必须照常命中：它的表达式本身以否定词构成风险，不受否定判定影响。
	if _, found := riskFlagByID(flags, riskFlagIDNoBoxInvoice); !found {
		t.Fatalf("原文 %q 漏报无盒无票，实际命中 %v", rawText, riskFlagIDsOf(flags))
	}
	// 拆修被紧邻的「无」否定，属已接受的漏报；一旦这里开始命中，说明回溯窗口被改宽。
	if _, found := riskFlagByID(flags, riskFlagIDRepairHint); found {
		t.Fatalf("原文 %q 的拆修命中了否定窗口之外的语义，回溯窗口已被改宽，误报面会随之扩大", rawText)
	}
}

// TestExtractCandidateRiskFlagsNegationDoesNotApplyToSelfNegatingRules 断言否定判定不覆盖自否定规则。
// 这些表达式里的否定词就是风险本身，若被前置否定词翻转，「不退不换」「ID 未退」就会被漏报。
func TestExtractCandidateRiskFlagsNegationDoesNotApplyToSelfNegatingRules(t *testing.T) {
	// cases 是自否定规则原文与其期望命中的规则 ID。
	cases := []struct {
		// rawText 是命中片段自身以否定词构成的原文。
		rawText string
		// wantID 是期望命中的规则 ID。
		wantID string
	}{
		{"绝对不退不换，无拆无修", riskFlagIDNoReturn},
		{"非质量问题不退，配件齐全", riskFlagIDNoReturn},
		{"ID 未退，其余功能正常", riskFlagIDLocked},
		{"无盒无发票，无拆无修", riskFlagIDNoBoxInvoice},
		{"无法开机，充不进电，无拆无修", riskFlagIDRepairHint},
	}
	// testCase 是当前核对的用例。
	for _, testCase := range cases {
		// flags 是该原文命中的全部红旗。
		flags := ExtractCandidateRiskFlags(testCase.rawText)
		// found 表示自否定规则是否出现在命中集合里。
		if _, found := riskFlagByID(flags, testCase.wantID); !found {
			t.Fatalf("原文 %q 漏报自否定规则 %s，实际命中 %v", testCase.rawText, testCase.wantID, riskFlagIDsOf(flags))
		}
	}
}

// TestExtractCandidateRiskFlagsEmptyIsNonNil 断言无红旗时返回空切片而不是 nil。
// nil 会让传输层序列化成 null，违反「空为 []」的响应契约。
func TestExtractCandidateRiskFlagsEmptyIsNonNil(t *testing.T) {
	// flags 是空原文命中的红旗。
	flags := ExtractCandidateRiskFlags("功能一切正常，无拆无修")
	if flags == nil {
		t.Fatalf("无红旗时返回 nil，会序列化成 null 而不是 []")
	}
	if len(flags) != 0 {
		t.Fatalf("无红旗时命中 %v", riskFlagIDsOf(flags))
	}
}

// TestExtractCandidateRiskFlagsOrderFollowsRuleTable 断言输出顺序恒等于规则表顺序。
// 规则表把「交易安全类」排在「成色描述类」之前，前端按返回顺序展示，
// 顺序漂移会让使用者先看到成色描述而忽略更重要的交易安全提醒。
func TestExtractCandidateRiskFlagsOrderFollowsRuleTable(t *testing.T) {
	// rawText 刻意按与规则表相反的书写顺序命中多条规则。
	rawText := "急用钱含泪割爱，换过屏，ID 未退，无盒无发票，运费 999 元，售出不退，加微信：abc12345"
	// flags 是该原文命中的全部红旗。
	flags := ExtractCandidateRiskFlags(rawText)
	// ids 是实际输出的规则 ID 顺序。
	ids := riskFlagIDsOf(flags)
	// wantOrder 是规则表定义的期望顺序，只保留本次实际命中的规则。
	wantOrder := make([]string, 0, len(flags))
	// rule 是当前核对的规则表条目。
	for _, rule := range riskFlagRules {
		// found 表示该规则是否在本次命中集合里，用来按规则表顺序重建期望输出。
		if _, found := riskFlagByID(flags, rule.id); found {
			wantOrder = append(wantOrder, rule.id)
		}
	}
	if len(ids) != len(wantOrder) {
		t.Fatalf("命中 %d 条（%v），期望 %d 条（%v）", len(ids), ids, len(wantOrder), wantOrder)
	}
	// index 是当前核对的输出位置。
	for index := range ids {
		if ids[index] != wantOrder[index] {
			t.Fatalf("输出顺序 = %v，期望 %v", ids, wantOrder)
		}
	}
	// 命中多条时必须确实按规则表优先级排序，而不是按原文书写顺序。
	if ids[0] != riskFlagIDShippingTrap {
		t.Fatalf("首条 = %s，期望按规则表顺序以交易安全类 %s 开头", ids[0], riskFlagIDShippingTrap)
	}
}

// TestExtractCandidateRiskFlagsOnePerRule 断言同一规则内多条表达式同时命中时只输出一条。
// 同规则重复输出会让使用者在列表里看到同一类风险被反复提醒。
func TestExtractCandidateRiskFlagsOnePerRule(t *testing.T) {
	// rawText 同时命中运费规则的多个表达式。
	rawText := "运费 999 元，邮费 888 元，运费到付，邮费另计"
	// flags 是该原文命中的全部红旗。
	flags := ExtractCandidateRiskFlags(rawText)
	// count 是运费规则被输出的次数。
	count := 0
	// flag 是当前遍历的红旗。
	for _, flag := range flags {
		if flag.RuleID == riskFlagIDShippingTrap {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("运费规则输出 %d 条，期望恰好 1 条", count)
	}
}

// TestExtractCandidateRiskFlagsIndependentOfParser 断言红旗计算不依赖任何解析端口。
// 红旗必须独立于 AI 成败：未配置模型时使用者仍应看到避坑提醒，
// 因此本函数签名里刻意没有 parser，本测试锁定这一结构事实而不是行为巧合。
func TestExtractCandidateRiskFlagsIndependentOfParser(t *testing.T) {
	// rawText 是必然命中多条规则的原文。
	rawText := "运费 999 元，售出不退，急用钱"
	// first 是第一次调用的结果。
	first := ExtractCandidateRiskFlags(rawText)
	// second 是第二次独立调用的结果，用来确认本函数没有跨调用可变状态（缓存、计数器或全局开关）。
	second := ExtractCandidateRiskFlags(rawText)
	if len(first) == 0 || len(first) != len(second) {
		t.Fatalf("两次调用条数不一致：%d 与 %d", len(first), len(second))
	}
	// index 是当前核对的输出位置。
	for index := range first {
		if first[index] != second[index] {
			t.Fatalf("第 %d 条两次调用结果不一致：%+v 与 %+v", index, first[index], second[index])
		}
	}
}

// TestExtractCandidateRiskFlagsTruncatesOverlongInput 断言超长原文会被裁剪到扫描上限后仍能命中前缀红旗。
// 生产路径的原文已由 normalizeCandidateRawText 限制在同一上限内，但本函数是对外纯函数，
// 必须对未归一化入参也能在可预期时间内返回，且裁剪不得让前缀里的红旗丢失。
func TestExtractCandidateRiskFlagsTruncatesOverlongInput(t *testing.T) {
	// prefix 是位于扫描上限之内的红旗措辞。
	prefix := "运费 999 元"
	// filler 是把原文撑到超过扫描上限的填充文本，本身不含任何红旗措辞。
	filler := strings.Repeat("配件齐全成色好", maxCandidateRawTextRunes)
	// rawText 是前缀带红旗、整体远超上限的原文。
	rawText := prefix + filler
	if utf8.RuneCountInString(rawText) <= maxCandidateRawTextRunes {
		t.Fatalf("测试前置不成立：原文长度 %d 未超过扫描上限 %d", utf8.RuneCountInString(rawText), maxCandidateRawTextRunes)
	}
	// flags 是该原文命中的全部红旗。
	flags := ExtractCandidateRiskFlags(rawText)
	// found 表示前缀里的运费红旗是否在裁剪后仍然命中。
	if _, found := riskFlagByID(flags, riskFlagIDShippingTrap); !found {
		t.Fatalf("裁剪后前缀红旗丢失，实际命中 %v", riskFlagIDsOf(flags))
	}
}

// TestExcerptAroundKeepsMultibyteBoundaries 断言摘录窗口永远不切在多字节字符中间。
// 窗口全程在字符空间计算，因此摘录必然是合法 UTF-8；一旦有人改成字节切片就会在这里暴露。
func TestExcerptAroundKeepsMultibyteBoundaries(t *testing.T) {
	// rawText 是全部由多字节字符构成、命中片段靠近中间的原文。
	rawText := strings.Repeat("运费陷阱请注意", 30) + "运费 999 元" + strings.Repeat("顺丰包邮当天发", 30)
	// flags 是该原文命中的全部红旗。
	flags := ExtractCandidateRiskFlags(rawText)
	// flag 是当前核对的红旗。
	for _, flag := range flags {
		if !utf8.ValidString(flag.Excerpt) {
			t.Fatalf("规则 %s 的摘录不是合法 UTF-8，说明窗口切在了多字节字符中间", flag.RuleID)
		}
		if !strings.Contains(rawText, flag.Excerpt) {
			t.Fatalf("规则 %s 的摘录 %q 不是原文的连续子串", flag.RuleID, flag.Excerpt)
		}
	}
}
