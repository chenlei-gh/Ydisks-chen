package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// stubFloorReader 是冻结底价端口的确定性替身：按商品标识返回预设底价（分）或预设错误，
// 不访问数据库，用于验证议价下界只经端口读取、且底价不进入任何提示词区域。
type stubFloorReader struct {
	// centsByItem 保存商品标识到冻结底价（分）的映射；未登记的商品返回 ErrNoFloor。
	centsByItem map[string]int64
	// errByItem 保存商品标识到读取失败原因的映射；优先于 centsByItem。
	errByItem map[string]error
	// calls 记录端口被调用的次数，用于断言底价不生效时不得发起多余查询。
	calls int
}

// FloorByListedItem 实现 FloorReader；未登记的商品视为没有关联采购单。
// ctx 是调用方的取消边界；cookieID、itemID 分别是上架账号与平台商品标识。
func (s *stubFloorReader) FloorByListedItem(_ context.Context, _, itemID string) (int64, error) {
	s.calls++
	// err、ok 分别是该商品预设的读取失败原因与是否命中失败映射；失败映射优先于底价映射，
	// 用于验证装配缺陷不会被伪装成「没有关联采购单」。
	if err, ok := s.errByItem[itemID]; ok {
		return 0, err
	}
	// cents、ok 分别是该商品预设的冻结底价（单位：整数分）与是否命中底价映射；
	// 端口原样透传，不做任何算术换算，保证 engine 侧下界口径与台账一致。
	if cents, ok := s.centsByItem[itemID]; ok {
		return cents, nil
	}
	return 0, ErrNoFloor
}

// setupResaleFloorAI 创建启用 AI 议价、折扣上限为 10% 且最多让 20 元的测试账号，
// 并把冻结底价端口替身注入回复器。账号下预置一个标价 100 元的商品 item-floor，
// modelReply 是本地模型服务固定返回的议价回复，floors 是本次测试使用的底价替身。
func setupResaleFloorAI(t *testing.T, modelReply string, floors FloorReader) *AIReplierImpl {
	t.Helper()
	// store、cleanup 是隔离数据库及其释放函数。
	store, cleanup := newAIStore(t)
	t.Cleanup(cleanup)
	// ctx 是测试配置阶段使用的上下文。
	ctx := context.Background()
	// server 是返回固定议价回复的本地模型服务。
	server := mockOpenAIServer(t, 0, modelReply)
	// err 保存写入账号 AI 议价配置时的数据库错误。
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO ai_reply_settings
		(cookie_id,ai_enabled,auto_adjust_price_enabled,max_discount_percent,max_discount_amount,max_bargain_rounds,custom_prompts)
		VALUES ('cid',1,1,10,20,3,'')`); err != nil {
		t.Fatal(err)
	}
	// err 保存写入标价 100 元测试商品时的数据库错误。
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO item_info
		(cookie_id,item_id,item_title,item_price,item_description) VALUES ('cid','item-floor','商品','100','描述')`); err != nil {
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
	return NewAIReplier("cid", store, nil, floors)
}

// TestAIReplyCostFloorBlocksOfferBelowFloor 验证冻结底价高于折扣最低价时，跌破底价的报价被拦截并按底价回话。
func TestAIReplyCostFloorBlocksOfferBelowFloor(t *testing.T) {
	// floors 是仅对 item-floor 登记 9500 分冻结底价的端口替身。
	floors := &stubFloorReader{centsByItem: map[string]int64{"item-floor": 9500}}
	// replier 是已注入底价端口的回复器；折扣最低价 90 元，冻结底价 95 元，最终下界必须取 95 元。
	replier := setupResaleFloorAI(t, "可以，92 元成交。 [[AUTO_PRICE:92.00]]", floors)
	// ctx 是议价调用使用的上下文。
	ctx := context.Background()

	// result、err 是底价生效后的议价回复与调用错误。
	result, err := replier.Reply(ctx, chatMsg("能便宜点吗", "item-floor", "chat-floor"))
	if err != nil || result == nil {
		t.Fatalf("底价议价回复失败: result=%+v err=%v", result, err)
	}
	if !strings.Contains(result.Text, "95.00 元") || strings.Contains(result.Text, "AUTO_PRICE") {
		t.Fatalf("跌破底价的报价应被替换为底价话术: %q", result.Text)
	}
	if result.AutoPriceQuote == nil || result.AutoPriceQuote.PriceCents != 9500 {
		t.Fatalf("自动改价提案应等于底价 9500 分: %+v", result.AutoPriceQuote)
	}
}

// TestAIReplyCostFloorBelowDiscountKeepsDiscountBoundary 验证底价低于折扣最低价时最终下界仍由折扣上限决定。
func TestAIReplyCostFloorBelowDiscountKeepsDiscountBoundary(t *testing.T) {
	// floors 是登记 5000 分底价的端口替身；该底价低于折扣最低价 90 元，不得放宽折扣上限。
	floors := &stubFloorReader{centsByItem: map[string]int64{"item-floor": 5000}}
	// replier 是已注入底价端口的回复器。
	replier := setupResaleFloorAI(t, "可以，85 元成交。 [[AUTO_PRICE:85.00]]", floors)
	// ctx 是议价调用使用的上下文。
	ctx := context.Background()

	// result、err 是折扣边界生效后的议价回复与调用错误。
	result, err := replier.Reply(ctx, chatMsg("能便宜点吗", "item-floor", "chat-discount"))
	if err != nil || result == nil {
		t.Fatalf("折扣边界议价回复失败: result=%+v err=%v", result, err)
	}
	if !strings.Contains(result.Text, "90.00 元") {
		t.Fatalf("折扣最低价应继续生效: %q", result.Text)
	}
	if result.AutoPriceQuote == nil || result.AutoPriceQuote.PriceCents != 9000 {
		t.Fatalf("自动改价提案应等于折扣最低价 9000 分: %+v", result.AutoPriceQuote)
	}
}

// TestAIReplyWithoutPurchaseKeepsExistingBoundary 验证没有关联采购单时议价下界与接入底价前完全一致。
func TestAIReplyWithoutPurchaseKeepsExistingBoundary(t *testing.T) {
	// floors 是未登记任何商品的端口替身；底价端口会返回 ErrNoFloor。
	floors := &stubFloorReader{}
	// replier 是已注入空底价端口的回复器。
	replier := setupResaleFloorAI(t, "可以，90 元成交。 [[AUTO_PRICE:90.00]]", floors)
	// ctx 是议价调用使用的上下文。
	ctx := context.Background()

	// result、err 是存量商品在折扣边界上的议价回复与调用错误。
	result, err := replier.Reply(ctx, chatMsg("能便宜点吗", "item-floor", "chat-nofloor"))
	if err != nil || result == nil {
		t.Fatalf("无采购单议价回复失败: result=%+v err=%v", result, err)
	}
	if result.Text != "可以，90 元成交。" {
		t.Fatalf("边界报价不应被拦截: %q", result.Text)
	}
	if result.AutoPriceQuote == nil || result.AutoPriceQuote.PriceCents != 9000 {
		t.Fatalf("无采购单时应保留原自动改价提案: %+v", result.AutoPriceQuote)
	}
}

// TestAIReplyFloorOfOtherItemDoesNotApply 验证其他上架商品的采购单不会收紧当前商品的下界。
func TestAIReplyFloorOfOtherItemDoesNotApply(t *testing.T) {
	// floors 是只对 item-other 登记底价的端口替身；当前商品 item-floor 查不到底价。
	floors := &stubFloorReader{centsByItem: map[string]int64{"item-other": 9900}}
	// replier 是已注入底价端口的回复器。
	replier := setupResaleFloorAI(t, "可以，90 元成交。 [[AUTO_PRICE:90.00]]", floors)
	// ctx 是议价调用使用的上下文。
	ctx := context.Background()

	// result、err 是当前商品在折扣边界上的议价回复与调用错误。
	result, err := replier.Reply(ctx, chatMsg("能便宜点吗", "item-floor", "chat-other"))
	if err != nil || result == nil {
		t.Fatalf("跨商品议价回复失败: result=%+v err=%v", result, err)
	}
	if result.Text != "可以，90 元成交。" || result.AutoPriceQuote == nil || result.AutoPriceQuote.PriceCents != 9000 {
		t.Fatalf("其他商品的底价不应影响当前商品: %+v", result)
	}
}

// TestAIReplyCostFloorAboveListingPriceRefusesDiscount 验证底价高于商品标价时直接拒绝任何让价且不产生改价提案。
func TestAIReplyCostFloorAboveListingPriceRefusesDiscount(t *testing.T) {
	// floors 是登记 12000 分底价的端口替身；该底价高于标价 100 元，任何让价都会亏损。
	floors := &stubFloorReader{centsByItem: map[string]int64{"item-floor": 12000}}
	// replier 是已注入底价端口的回复器。
	replier := setupResaleFloorAI(t, "可以，96 元成交。 [[AUTO_PRICE:96.00]]", floors)
	// ctx 是议价调用使用的上下文。
	ctx := context.Background()

	// result、err 是底价高于标价时的议价回复与调用错误。
	result, err := replier.Reply(ctx, chatMsg("能便宜点吗", "item-floor", "chat-above"))
	if err != nil || result == nil {
		t.Fatalf("底价高于标价的议价回复失败: result=%+v err=%v", result, err)
	}
	if !strings.Contains(result.Text, "已经是最低价") {
		t.Fatalf("底价高于标价时应拒绝让价: %q", result.Text)
	}
	if result.AutoPriceQuote != nil {
		t.Fatalf("底价高于标价时不得产生改价提案: %+v", result.AutoPriceQuote)
	}
}

// TestAICostFloorCentsEdgeCases 验证底价端口在未注入、空标识、未命中、零底价、读取失败和正常命中时的语义。
func TestAICostFloorCentsEdgeCases(t *testing.T) {
	// store、cleanup 是隔离数据库及其释放函数。
	store, cleanup := newAIStore(t)
	defer cleanup()
	// ctx 是底价读取使用的上下文。
	ctx := context.Background()
	// floors 是覆盖未命中、零底价、读取失败与正常命中的端口替身。
	floors := &stubFloorReader{
		centsByItem: map[string]int64{"item-zero": 0, "item-ok": 14433},
		errByItem:   map[string]error{"item-broken": errors.New("台账读取失败")},
	}
	// replier 是绑定测试账号并注入底价端口的回复器。
	replier := NewAIReplier("cid", store, nil, floors)

	// gotCents、gotFound 是未命中关联采购单时的读取结果，底价必须不生效。
	if gotCents, gotFound := replier.costFloorCents(ctx, "item-missing"); gotCents != 0 || gotFound {
		t.Fatalf("未命中采购单应返回 0,false: %d,%v", gotCents, gotFound)
	}
	// callsBeforeEmpty 是读取空商品标识之前的端口调用次数。
	callsBeforeEmpty := floors.calls
	// gotCents、gotFound 是空商品标识时的读取结果，不应查询端口。
	if gotCents, gotFound := replier.costFloorCents(ctx, ""); gotCents != 0 || gotFound {
		t.Fatalf("空商品标识应返回 0,false: %d,%v", gotCents, gotFound)
	}
	if floors.calls != callsBeforeEmpty {
		t.Fatalf("空商品标识不得查询底价端口: %d -> %d", callsBeforeEmpty, floors.calls)
	}
	// gotCents、gotFound 是底价为零时的读取结果；零底价不得把下界压到 0 元。
	if gotCents, gotFound := replier.costFloorCents(ctx, "item-zero"); gotCents != 0 || gotFound {
		t.Fatalf("零底价应返回 0,false: %d,%v", gotCents, gotFound)
	}
	// gotCents、gotFound 是读取失败时的结果，必须退回折扣边界而不是报错。
	if gotCents, gotFound := replier.costFloorCents(ctx, "item-broken"); gotCents != 0 || gotFound {
		t.Fatalf("读取失败应返回 0,false: %d,%v", gotCents, gotFound)
	}
	// gotCents、gotFound 是正常底价的读取结果，单位必须是整数分且原样透传端口取值。
	if gotCents, gotFound := replier.costFloorCents(ctx, "item-ok"); gotCents != 14433 || !gotFound {
		t.Fatalf("正常底价应以分返回 14433: %d,%v", gotCents, gotFound)
	}

	// noFloorReplier 是未注入底价端口的回复器，用于验证未装配时保持接入底价前的行为。
	noFloorReplier := NewAIReplier("cid", store, nil)
	// gotCents、gotFound 是未装配端口时的读取结果。
	if gotCents, gotFound := noFloorReplier.costFloorCents(ctx, "item-ok"); gotCents != 0 || gotFound {
		t.Fatalf("未注入底价端口应返回 0,false: %d,%v", gotCents, gotFound)
	}
}

// TestAICostFloorNeverEntersPrompt 验证底价数值永远不会出现在任何提示词区域：
// 底价只参与下界计算，买家无法通过对话或商品资料套出成本。
func TestAICostFloorNeverEntersPrompt(t *testing.T) {
	// floors 是登记 8750 分底价的端口替身。
	floors := &stubFloorReader{centsByItem: map[string]int64{"item-floor": 8750}}
	// replier 是已注入底价端口的回复器。
	replier := setupResaleFloorAI(t, "可以，90 元成交。 [[AUTO_PRICE:90.00]]", floors)
	// ctx 是议价调用使用的上下文。
	ctx := context.Background()

	// result、err 是底价生效但报价未越界时的议价回复与调用错误。
	result, err := replier.Reply(ctx, chatMsg("能便宜点吗", "item-floor", "chat-leak"))
	if err != nil || result == nil {
		t.Fatalf("议价回复失败: result=%+v err=%v", result, err)
	}
	// prompt 是本次回复实际使用的系统提示词；底价不得出现在其中任何位置。
	prompt := buildSystemPrompt("", "商品", 100, "描述", "", "", 10, 20, 3, 1, true, "bargain_only", true)
	// leaked 是逐个检查的底价泄露特征词；命中任一即说明底价金额或成本语义进入了系统提示词。
	for _, leaked := range []string{"87.50", "8750", "底价", "成本"} {
		if strings.Contains(prompt, leaked) {
			t.Fatalf("底价相关信息不得进入提示词: %q 命中 %q", prompt, leaked)
		}
	}
	if !strings.Contains(result.Text, "90") {
		t.Fatalf("未越界报价应原样保留: %q", result.Text)
	}
}

// TestAIFloorReaderNilInterfaceKeepsBoundary 验证显式传入 nil 端口时保持未装配状态，
// 不会因为接口零值导致 panic 或误收紧下界。
func TestAIFloorReaderNilInterfaceKeepsBoundary(t *testing.T) {
	// store、cleanup 是隔离数据库及其释放函数。
	store, cleanup := newAIStore(t)
	defer cleanup()
	// ctx 是底价读取使用的上下文。
	ctx := context.Background()
	// replier 是显式传入 nil 底价端口的回复器。
	replier := NewAIReplier("cid", store, nil, nil)
	if replier.floors != nil {
		t.Fatal("显式传入 nil 端口时不得装配底价能力")
	}
	// gotCents、gotFound 是未装配端口时的读取结果。
	if gotCents, gotFound := replier.costFloorCents(ctx, "item-floor"); gotCents != 0 || gotFound {
		t.Fatalf("nil 端口应返回 0,false: %d,%v", gotCents, gotFound)
	}
}
