package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestParseBuyerIntentPayload 验证意图 JSON 解析：合法载荷归一化，代码块围栏被剥离，
// 空输出、非法 JSON、非法意图类别一律判为解析失败并交由调用方走确定性回退。
func TestParseBuyerIntentPayload(t *testing.T) {
	// cases 每项描述一段模型原始输出、期望是否解析成功与期望的归一化结果。
	cases := []struct {
		// name 是子用例说明。
		name string
		// raw 是模型原始输出。
		raw string
		// wantOK 表示期望是否解析成功。
		wantOK bool
		// wantIntent 是期望的意图类别；wantOK 为假时忽略。
		wantIntent buyerIntent
		// wantOfferCents 是期望的明确出价（分）；0 表示没有出价。
		wantOfferCents int64
		// wantCommitment 是期望的承诺强度。
		wantCommitment bargainCommitment
	}{
		{"合法砍价意图", `{"intent":"bargain","offer_yuan":85.5,"commitment":"none"}`, true, intentBargain, 8550, commitmentNone},
		{"合法已拍未付意图", `{"intent":"ordered_unpaid","offer_yuan":0,"commitment":"ordered_unpaid"}`, true, intentOrderedUnpaid, 0, commitmentOrderedUnpaid},
		{"代码块围栏被剥离", "```json\n{\"intent\":\"shipping\",\"offer_yuan\":0,\"commitment\":\"none\"}\n```", true, intentShipping, 0, commitmentNone},
		{"无围栏的普通围栏被剥离", "```\n{\"intent\":\"defect\",\"offer_yuan\":0,\"commitment\":\"promised\"}\n```", true, intentDefect, 0, commitmentPromised},
		{"意图大小写与空白被归一化", `{"intent":"  DISPUTE  ","offer_yuan":0,"commitment":"none"}`, true, intentDispute, 0, commitmentNone},
		{"非法承诺取值归一到最保守档", `{"intent":"bargain","offer_yuan":0,"commitment":"whatever"}`, true, intentBargain, 0, commitmentNone},
		{"负出价按没有出价处理", `{"intent":"bargain","offer_yuan":-5,"commitment":"none"}`, true, intentBargain, 0, commitmentNone},
		{"零出价按没有出价处理", `{"intent":"bargain","offer_yuan":0,"commitment":"none"}`, true, intentBargain, 0, commitmentNone},
		{"空输出解析失败", "   ", false, "", 0, ""},
		{"非法 JSON 解析失败", `{"intent":`, false, "", 0, ""},
		{"非法意图类别解析失败", `{"intent":"unknown","offer_yuan":0,"commitment":"none"}`, false, "", 0, ""},
		{"缺失意图字段解析失败", `{"offer_yuan":10,"commitment":"none"}`, false, "", 0, ""},
	}
	// tc 是当前遍历到的解析用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// result、ok 分别是解析后的意图结果与解析是否成功。
			result, ok := parseBuyerIntentPayload(tc.raw)
			if ok != tc.wantOK {
				t.Fatalf("解析成败不符: got %v want %v（result=%+v）", ok, tc.wantOK, result)
			}
			if !tc.wantOK {
				return
			}
			if result.Intent != tc.wantIntent {
				t.Fatalf("意图类别不符: got %q want %q", result.Intent, tc.wantIntent)
			}
			if result.OfferCents != tc.wantOfferCents {
				t.Fatalf("出价不符: got %d want %d", result.OfferCents, tc.wantOfferCents)
			}
			if result.Commitment != tc.wantCommitment {
				t.Fatalf("承诺强度不符: got %q want %q", result.Commitment, tc.wantCommitment)
			}
			if result.Degraded {
				t.Fatalf("模型解析成功不得标记为降级: %+v", result)
			}
		})
	}
}

// TestIsKnownBuyerIntent 验证意图类别白名单：登记的八类通过，其余一律拒绝。
func TestIsKnownBuyerIntent(t *testing.T) {
	// known 是本文件登记的全部八类意图。
	known := []buyerIntent{intentInquiry, intentBargain, intentDefect, intentShipping, intentOrderedUnpaid, intentDispute, intentOffPlatform, intentChat}
	// intent 是当前待校验的意图类别。
	for _, intent := range known {
		if !isKnownBuyerIntent(intent) {
			t.Fatalf("已登记意图必须通过白名单: %q", intent)
		}
	}
	// unknown 是白名单之外的意图类别。
	for _, unknown := range []buyerIntent{"", "unknown", "BARGAIN", "refund"} {
		if isKnownBuyerIntent(unknown) {
			t.Fatalf("白名单之外意图必须拒绝: %q", unknown)
		}
	}
}

// TestNormalizeCommitment 验证承诺强度归一化：仅登记的两档通过，其余一律按最保守档处理。
func TestNormalizeCommitment(t *testing.T) {
	// cases 每项描述一段原始承诺字符串与期望归一化结果。
	cases := []struct {
		// raw 是模型返回的原始承诺字符串。
		raw string
		// want 是期望归一化后的承诺强度。
		want bargainCommitment
	}{
		{"promised", commitmentPromised},
		{"  PROMISED  ", commitmentPromised},
		{"ordered_unpaid", commitmentOrderedUnpaid},
		{"  Ordered_Unpaid ", commitmentOrderedUnpaid},
		{"none", commitmentNone},
		{"", commitmentNone},
		{"whatever", commitmentNone},
	}
	// tc 是当前遍历到的归一化用例。
	for _, tc := range cases {
		// got 是归一化后的承诺强度。
		if got := normalizeCommitment(tc.raw); got != tc.want {
			t.Fatalf("normalizeCommitment(%q)=%q want %q", tc.raw, got, tc.want)
		}
	}
}

// TestFallbackBuyerIntentIsDeterministic 验证确定性回退：议价判定与出价提取都沿用既有正则，
// 且与接入意图提取之前的口径逐字节一致。
func TestFallbackBuyerIntentIsDeterministic(t *testing.T) {
	// cases 每项描述一条买家消息、期望意图类别与期望出价（分）。
	cases := []struct {
		// name 是子用例说明。
		name string
		// text 是买家消息文本。
		text string
		// wantIntent 是期望的回退意图类别。
		wantIntent buyerIntent
		// wantOfferCents 是期望的明确出价（分）。
		wantOfferCents int64
	}{
		{"议价消息回退为砍价", "能便宜点吗", intentBargain, 0},
		{"带出价的议价消息", "80元能卖吗", intentBargain, 8000},
		{"普通咨询回退为闲聊", "什么时候发货", intentChat, 0},
		{"运费金额不视为议价", "邮费 8 块可以发吗", intentChat, 0},
	}
	// tc 是当前遍历到的回退用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// result 是确定性回退结果。
			result := fallbackBuyerIntent(tc.text)
			if result.Intent != tc.wantIntent {
				t.Fatalf("回退意图不符: got %q want %q", result.Intent, tc.wantIntent)
			}
			if result.OfferCents != tc.wantOfferCents {
				t.Fatalf("回退出价不符: got %d want %d", result.OfferCents, tc.wantOfferCents)
			}
			if result.Commitment != commitmentNone {
				t.Fatalf("回退承诺必须是最保守档: %q", result.Commitment)
			}
			if !result.Degraded {
				t.Fatalf("回退结果必须标记为降级: %+v", result)
			}
			// 议价判定必须与既有正则逐字节一致。
			if (result.Intent == intentBargain) != isBargainMessageText(tc.text) {
				t.Fatalf("回退议价判定必须与既有正则一致: %q", tc.text)
			}
			// 出价提取必须与既有正则逐字节一致。
			if result.OfferCents != lowestBuyerOfferCents(tc.text) {
				t.Fatalf("回退出价必须与既有正则一致: %q", tc.text)
			}
		})
	}
}

// TestConsumeIntentBudgetEnforcesHardCap 验证聚合内意图提取硬上限由 context 计数器强制：
// 同一聚合内第二次调用必须被拒绝，不依赖调用方是否如实传参。
func TestConsumeIntentBudgetEnforcesHardCap(t *testing.T) {
	// ctx 是挂载了意图计数器的聚合上下文。
	ctx := withIntentBudget(context.Background())
	// allowed 是逐次占用额度的结果；硬上限为 intentCallsPerAggregation。
	for attempt := 1; attempt <= intentCallsPerAggregation; attempt++ {
		if !consumeIntentBudget(ctx) {
			t.Fatalf("第 %d 次调用应在硬上限内被允许", attempt)
		}
	}
	// 超出硬上限后必须拒绝，不因调用方传参而放行。
	if consumeIntentBudget(ctx) {
		t.Fatalf("超出硬上限 %d 后必须拒绝", intentCallsPerAggregation)
	}
	if consumeIntentBudget(ctx) {
		t.Fatalf("超出硬上限后必须持续拒绝")
	}
}

// TestWithIntentBudgetReusesExistingCounter 验证重复挂载计数器时复用已有实例，
// 避免同一聚合被重复挂载导致计数清零而绕过硬上限。
func TestWithIntentBudgetReusesExistingCounter(t *testing.T) {
	// ctx 是首次挂载计数器的上下文。
	ctx := withIntentBudget(context.Background())
	if !consumeIntentBudget(ctx) {
		t.Fatal("首次调用应被允许")
	}
	// reused 是重复挂载后的上下文；必须复用同一计数器。
	reused := withIntentBudget(withIntentBudget(ctx))
	if consumeIntentBudget(reused) {
		t.Fatalf("重复挂载不得清零计数：超出硬上限后必须拒绝")
	}
}

// TestConsumeIntentBudgetWithoutCounterAllows 验证未挂载计数器时按不受限处理，
// 由调用方参数守卫兜底，避免无计数器场景被误拒。
func TestConsumeIntentBudgetWithoutCounterAllows(t *testing.T) {
	if !consumeIntentBudget(context.Background()) {
		t.Fatal("未挂载计数器时必须允许，由调用方参数守卫兜底")
	}
}

// intentProbeServer 返回按顺序吐出若干固定内容的模型服务，并记录请求次数。
// contents 按调用顺序依次返回；用尽后重复最后一个内容。
func intentProbeServer(t *testing.T, contents ...string) (*httptest.Server, *int) {
	t.Helper()
	// calls 记录模型服务被调用的次数。
	calls := new(int)
	// server 是按顺序吐出固定内容的本地模型服务。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// index 是本次调用对应的内容序号，用尽后停在最后一个。
		index := *calls
		*calls++
		if index >= len(contents) {
			index = len(contents) - 1
		}
		w.Header().Set("Content-Type", "application/json")
		// _, _ 忽略编码失败：固定内容必然可编码。
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":` + quoteJSON(contents[index]) + `}}]}`))
	}))
	t.Cleanup(server.Close)
	return server, calls
}

// quoteJSON 把字符串编码为合法的 JSON 字符串字面量（含首尾引号）。
// value 是待编码的原始文本。
func quoteJSON(value string) string {
	// builder 逐字符构造转义后的 JSON 字符串字面量。
	builder := strings.Builder{}
	builder.WriteByte('"')
	// r 是当前遍历到的字符。
	for _, r := range value {
		switch r {
		case '"':
			builder.WriteString(`\"`)
		case '\\':
			builder.WriteString(`\\`)
		case '\n':
			builder.WriteString(`\n`)
		default:
			builder.WriteRune(r)
		}
	}
	builder.WriteByte('"')
	return builder.String()
}

// setupIntentReplier 创建开启三段式议价开关、折扣上限 10% 且最多让 20 元的测试账号，
// 并把模型服务地址指向给定服务；返回回复器与上下文。
func setupIntentReplier(t *testing.T, serverURL string, floors FloorReader) (*AIReplierImpl, context.Context) {
	t.Helper()
	// store、cleanup 是隔离数据库及其释放函数。
	store, cleanup := newAIStore(t)
	t.Cleanup(cleanup)
	// ctx 是测试配置与议价调用共用的上下文。
	ctx := context.Background()
	// err 保存写入账号 AI 议价配置时的数据库错误。
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO ai_reply_settings
		(cookie_id,ai_enabled,auto_adjust_price_enabled,max_discount_percent,max_discount_amount,max_bargain_rounds,custom_prompts)
		VALUES ('cid',1,1,10,20,3,'')`); err != nil {
		t.Fatal(err)
	}
	// err 保存写入标价 100 元测试商品时的数据库错误。
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO item_info
		(cookie_id,item_id,item_title,item_price,item_description) VALUES ('cid','item-i','商品','100','描述')`); err != nil {
		t.Fatal(err)
	}
	// err 保存模型测试密钥时的错误。
	if err := store.Settings.Set(ctx, "ai_api_key", "sk-test"); err != nil {
		t.Fatal(err)
	}
	// err 保存本地模型服务地址时的错误。
	if err := store.Settings.Set(ctx, "ai_api_url", serverURL); err != nil {
		t.Fatal(err)
	}
	// err 保存三段式议价开关时的错误；开启后走「意图提取 → 规划器 → 话术」。
	if err := store.Settings.Set(ctx, bargainStrategySettingKey, "1"); err != nil {
		t.Fatal(err)
	}
	return NewAIReplier("cid", store, nil, floors), ctx
}

// TestBargainStrategyDisabledKeepsLegacyPath 验证三段式议价开关默认关闭时，
// 回复路径与接入之前逐字节一致：不执行意图提取、不走规划器、模型只被调用一次。
func TestBargainStrategyDisabledKeepsLegacyPath(t *testing.T) {
	// server、calls 是记录调用次数的模型服务。
	server, calls := intentProbeServer(t, "可以，95 元成交。 [[AUTO_PRICE:95.00]]")
	// store、cleanup 是隔离数据库及其释放函数。
	store, cleanup := newAIStore(t)
	t.Cleanup(cleanup)
	// ctx 是测试配置与议价调用共用的上下文。
	ctx := context.Background()
	// err 保存写入账号 AI 议价配置时的数据库错误。
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO ai_reply_settings
		(cookie_id,ai_enabled,auto_adjust_price_enabled,max_discount_percent,max_discount_amount,max_bargain_rounds,custom_prompts)
		VALUES ('cid',1,1,10,20,3,'')`); err != nil {
		t.Fatal(err)
	}
	// err 保存写入标价 100 元测试商品时的数据库错误。
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO item_info
		(cookie_id,item_id,item_title,item_price,item_description) VALUES ('cid','item-i','商品','100','描述')`); err != nil {
		t.Fatal(err)
	}
	// err 保存模型测试密钥时的错误。
	if err := store.Settings.Set(ctx, "ai_api_key", "sk-test"); err != nil {
		t.Fatal(err)
	}
	// err 保存本地模型服务地址时的错误。
	if err := store.Settings.Set(ctx, "ai_api_url", server.URL); err != nil {
		t.Fatal(err)
	}
	// replier 是未开启三段式议价的回复器。
	replier := NewAIReplier("cid", store, nil)

	// 开关缺失时按关闭处理：只有话术生成一次调用，回复沿用模型原文。
	result, err := replier.Reply(ctx, chatMsg("能便宜点吗", "item-i", "chat-legacy"))
	if err != nil || result == nil {
		t.Fatalf("开关关闭时议价回复失败: result=%+v err=%v", result, err)
	}
	if *calls != 1 {
		t.Fatalf("开关关闭时只允许一次模型调用（不得执行意图提取）: calls=%d", *calls)
	}
	if result.Text != "可以，95 元成交。" {
		t.Fatalf("开关关闭时必须沿用模型原文: %q", result.Text)
	}
	if result.AutoPriceQuote == nil || result.AutoPriceQuote.PriceCents != 9500 {
		t.Fatalf("开关关闭时报价提案必须沿用既有规则: %+v", result.AutoPriceQuote)
	}

	// 开关显式取非 "1" 的值时同样按关闭处理。
	if err := store.Settings.Set(ctx, bargainStrategySettingKey, "true"); err != nil {
		t.Fatal(err)
	}
	// second 是显式写入非 "1" 取值后的议价结果。
	second, err := replier.Reply(ctx, chatMsg("能便宜点吗", "item-i", "chat-legacy-2"))
	if err != nil || second == nil || second.Text != "可以，95 元成交。" {
		t.Fatalf("非 \"1\" 取值必须按关闭处理: result=%+v err=%v", second, err)
	}
	if *calls != 2 {
		t.Fatalf("非 \"1\" 取值时只允许一次模型调用: calls=%d", *calls)
	}
}

// TestBargainStrategyEnabledUsesPlanner 验证开关开启后走「意图提取 → 规划器 → 确定性话术」：
// 授权价由规划器裁决，模型话术不被采用，且同一聚合最多两次模型调用。
func TestBargainStrategyEnabledUsesPlanner(t *testing.T) {
	// server、calls 是先返回意图 JSON、再返回不应被采用的模型话术的本地服务。
	server, calls := intentProbeServer(t,
		`{"intent":"bargain","offer_yuan":0,"commitment":"none"}`,
		"这句话不应被采用。",
	)
	// replier、ctx 是已开启三段式议价的回复器与上下文。
	replier, ctx := setupIntentReplier(t, server.URL, nil)

	// result 是三段式议价产出的回复；可见价格必须由规划器裁决。
	result, err := replier.Reply(ctx, chatMsg("能便宜点吗", "item-i", "chat-plan"))
	if err != nil || result == nil {
		t.Fatalf("三段式议价失败: result=%+v err=%v", result, err)
	}
	// 标价 100 元、折扣最低 90 元、无承诺：可接受下限 93 元，第 1 轮报价 96.50 元。
	if result.Text != bargainTargetReply(9650) {
		t.Fatalf("可见话术必须由规划器确定性产出: %q", result.Text)
	}
	if result.AutoPriceQuote == nil || result.AutoPriceQuote.PriceCents != 9650 {
		t.Fatalf("报价提案必须等于规划器授权价: %+v", result.AutoPriceQuote)
	}
	if *calls != 1 {
		t.Fatalf("规划器产出话术时不应再调用话术模型: calls=%d", *calls)
	}
}

// TestBargainStrategyAcceptsBuyerOffer 验证开关开启且买家出价达到本轮报价时直接接受买家出价。
func TestBargainStrategyAcceptsBuyerOffer(t *testing.T) {
	// server、calls 是返回「已拍未付、出价 97 元」意图的本地服务。
	server, _ := intentProbeServer(t, `{"intent":"ordered_unpaid","offer_yuan":97,"commitment":"ordered_unpaid"}`)
	// replier、ctx 是已开启三段式议价的回复器与上下文。
	replier, ctx := setupIntentReplier(t, server.URL, nil)

	// result 是三段式议价产出的回复；买家出价 97 元不低于本轮报价 95 元，应直接接受。
	result, err := replier.Reply(ctx, chatMsg("我已经拍下了，97 元可以吗", "item-i", "chat-accept"))
	if err != nil || result == nil {
		t.Fatalf("三段式议价失败: result=%+v err=%v", result, err)
	}
	if result.AutoPriceQuote == nil || result.AutoPriceQuote.PriceCents != 9700 {
		t.Fatalf("出价达到本轮报价时必须接受买家出价: %+v", result.AutoPriceQuote)
	}
}

// TestBargainStrategyIntentFailureFallsBackToRegex 验证意图提取失败时确定性回退到正则判定，
// 议价仍按规划器裁决成交，绝不因意图提取失败阻断成交。
func TestBargainStrategyIntentFailureFallsBackToRegex(t *testing.T) {
	// server、calls 是返回无法解析内容的本地服务。
	server, _ := intentProbeServer(t, "这不是 JSON")
	// replier、ctx 是已开启三段式议价的回复器与上下文。
	replier, ctx := setupIntentReplier(t, server.URL, nil)

	// result 是意图提取失败后的回复；正则判定仍为议价，规划器按未出价处理。
	result, err := replier.Reply(ctx, chatMsg("能便宜点吗", "item-i", "chat-fallback"))
	if err != nil || result == nil {
		t.Fatalf("意图提取失败不得阻断成交: result=%+v err=%v", result, err)
	}
	if result.Text != bargainTargetReply(9650) {
		t.Fatalf("回退后必须由规划器产出确定性话术: %q", result.Text)
	}
}

// TestBargainStrategyNeverLeaksFloorIntoRequest 验证开启三段式议价后，成本底价与授权价
// 都不会出现在发往模型的任何请求正文里。
func TestBargainStrategyNeverLeaksFloorIntoRequest(t *testing.T) {
	// server、calls 是记录请求正文并返回固定意图的本地服务。
	server, _ := intentProbeServer(t, `{"intent":"bargain","offer_yuan":0,"commitment":"none"}`)
	// lastBody 保存最后一次请求正文。
	lastBody := new(string)
	// probe 是记录请求正文的本地服务。
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// buf 是本次请求正文的完整字节。
		buf := make([]byte, 1<<16)
		// n 是实际读取的字节数。
		n, _ := r.Body.Read(buf)
		*lastBody = string(buf[:n])
		w.Header().Set("Content-Type", "application/json")
		// _, _ 忽略编码失败：固定内容必然可编码。
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"{\"intent\":\"bargain\",\"offer_yuan\":0,\"commitment\":\"none\"}"}}]}`))
	}))
	t.Cleanup(probe.Close)
	_ = server

	// floors 是登记 8750 分冻结底价的端口替身。
	floors := &stubFloorReader{centsByItem: map[string]int64{"item-i": 8750}}
	// replier、ctx 是已开启三段式议价并注入底价端口的回复器与上下文。
	replier, ctx := setupIntentReplier(t, probe.URL, floors)

	// result 是注入底价后的议价回复；底价 87.50 元低于折扣最低价 90 元，下界仍为 90 元。
	result, err := replier.Reply(ctx, chatMsg("能便宜点吗", "item-i", "chat-leak"))
	if err != nil || result == nil {
		t.Fatalf("注入底价后的议价失败: result=%+v err=%v", result, err)
	}
	// leaked 是逐个检查的底价泄露特征词；命中任一即说明底价金额或成本语义进入了模型请求。
	for _, leaked := range []string{"87.50", "8750", "底价", "成本"} {
		if strings.Contains(*lastBody, leaked) {
			t.Fatalf("底价相关信息不得进入模型请求: 命中 %q，正文=%s", leaked, *lastBody)
		}
	}
	// 授权价同样不得出现在意图提取请求里：意图提取只需要理解买家，不应知道卖方授权价。
	for _, leaked := range []string{"96.50", "9650"} {
		if strings.Contains(*lastBody, leaked) {
			t.Fatalf("授权价不得进入模型请求: 命中 %q，正文=%s", leaked, *lastBody)
		}
	}
}

// TestExtractBuyerIntentRespectsAlreadyUsedGuard 验证调用方参数守卫：alreadyUsed 已达硬上限时
// 不发出任何模型请求，直接走确定性回退。
func TestExtractBuyerIntentRespectsAlreadyUsedGuard(t *testing.T) {
	// server、calls 是记录调用次数的本地模型服务。
	server, calls := intentProbeServer(t, `{"intent":"bargain","offer_yuan":0,"commitment":"none"}`)
	// replier、ctx 是已开启三段式议价的回复器与上下文。
	replier, ctx := setupIntentReplier(t, server.URL, nil)
	// aiCfg 是模型连接配置。
	aiCfg, err := replier.globalAIConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// cfg 是账号 AI 议价配置。
	cfg, err := replier.store.AIReply.Get(ctx, "cid")
	if err != nil {
		t.Fatal(err)
	}

	// result 是已达硬上限时的结果；必须回退且不发出任何模型请求。
	result := replier.extractBuyerIntent(ctx, chatMsg("能便宜点吗", "item-i", "chat-guard"), aiCfg, cfg, intentCallsPerAggregation)
	if *calls != 0 {
		t.Fatalf("已达硬上限时不得发出模型请求: calls=%d", *calls)
	}
	if !result.Degraded || result.Intent != intentBargain {
		t.Fatalf("已达硬上限时必须确定性回退: %+v", result)
	}
}
