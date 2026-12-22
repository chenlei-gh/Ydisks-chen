package engine

import (
	"context"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// setupResaleFloorAI 创建启用 AI 议价、折扣上限为 10% 且最多让 20 元的测试账号。
// 账号下预置一个标价 100 元的商品 item-floor，modelReply 是本地模型服务固定返回的议价回复。
func setupResaleFloorAI(t *testing.T, modelReply string) (*AIReplierImpl, *db.Store) {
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
	return NewAIReplier("cid", store, nil), store
}

// seedResaleFloorPurchase 为指定上架商品写入一条冻结底价的采购单，返回采购单主键。
func seedResaleFloorPurchase(t *testing.T, store *db.Store, itemID string, floorCents int64) int64 {
	t.Helper()
	// ctx 是采购单写入使用的上下文。
	ctx := context.Background()
	// ownerID、ownerErr 保存上架账号所属用户主键与查询错误。
	ownerID, ownerErr := store.Cookies.GetOwnerID(ctx, "cid")
	if ownerErr != nil {
		t.Fatalf("读取账号所有者失败: %v", ownerErr)
	}
	// id、err 保存新采购单主键与写入错误。
	id, err := store.ResalePurchases.Create(ctx, db.ResalePurchase{
		UserID: ownerID, Title: "二手显示器", Status: "listed",
		BuyPriceCents: 8000, FloorPriceCents: floorCents,
		ListedCookieID: "cid", ListedItemID: itemID,
	})
	if err != nil {
		t.Fatalf("写入采购单失败: %v", err)
	}
	return id
}

// TestAIReplyCostFloorBlocksOfferBelowFloor 验证冻结底价高于折扣最低价时，跌破底价的报价被拦截并按底价回话。
func TestAIReplyCostFloorBlocksOfferBelowFloor(t *testing.T) {
	// replier、store 是已配置完成的回复器与隔离数据库。
	replier, store := setupResaleFloorAI(t, "可以，92 元成交。 [[AUTO_PRICE:92.00]]")
	// ctx 是议价调用使用的上下文。
	ctx := context.Background()
	// 折扣最低价 90 元，冻结底价 95 元，最终下界必须取 95 元。
	seedResaleFloorPurchase(t, store, "item-floor", 9500)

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
	// replier、store 是已配置完成的回复器与隔离数据库。
	replier, store := setupResaleFloorAI(t, "可以，85 元成交。 [[AUTO_PRICE:85.00]]")
	// ctx 是议价调用使用的上下文。
	ctx := context.Background()
	// 冻结底价 50 元低于折扣最低价 90 元，底价不得放宽折扣上限。
	seedResaleFloorPurchase(t, store, "item-floor", 5000)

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
	// replier 是未写入任何采购单的回复器。
	replier, _ := setupResaleFloorAI(t, "可以，90 元成交。 [[AUTO_PRICE:90.00]]")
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
	// replier、store 是已配置完成的回复器与隔离数据库。
	replier, store := setupResaleFloorAI(t, "可以，90 元成交。 [[AUTO_PRICE:90.00]]")
	// ctx 是议价调用使用的上下文。
	ctx := context.Background()
	// 采购单挂在另一商品上，当前商品查不到底价。
	seedResaleFloorPurchase(t, store, "item-other", 9900)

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
	// replier、store 是已配置完成的回复器与隔离数据库。
	replier, store := setupResaleFloorAI(t, "可以，96 元成交。 [[AUTO_PRICE:96.00]]")
	// ctx 是议价调用使用的上下文。
	ctx := context.Background()
	// 冻结底价 120 元高于标价 100 元，任何让价都会亏损。
	seedResaleFloorPurchase(t, store, "item-floor", 12000)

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

// TestAICostFloorPriceEdgeCases 验证底价读取在缺依赖、空标识、未命中、零底价和读取失败时都返回 0。
func TestAICostFloorPriceEdgeCases(t *testing.T) {
	// store、cleanup 是隔离数据库及其释放函数。
	store, cleanup := newAIStore(t)
	defer cleanup()
	// ctx 是底价读取使用的上下文。
	ctx := context.Background()
	// replier 是绑定测试账号的回复器。
	replier := NewAIReplier("cid", store, nil)

	// got 是没有关联采购单时的底价读取结果，底价必须不生效。
	if got := replier.costFloorPrice(ctx, "item-floor"); got != 0 {
		t.Fatalf("未命中采购单应返回 0: %v", got)
	}
	// got 是空商品标识时的底价读取结果，不应查询数据库。
	if got := replier.costFloorPrice(ctx, ""); got != 0 {
		t.Fatalf("空商品标识应返回 0: %v", got)
	}
	// nilStore 是缺少转卖仓储的退化 store，用于验证依赖缺失时不收紧下界。
	nilStore := &db.Store{}
	// got 是依赖缺失时的底价读取结果。
	if got := NewAIReplier("cid", nilStore, nil).costFloorPrice(ctx, "item-floor"); got != 0 {
		t.Fatalf("缺少转卖仓储应返回 0: %v", got)
	}

	// 零底价采购单不得把下界压到 0 元。
	seedResaleFloorPurchase(t, store, "item-zero", 0)
	// got 是底价为零时的读取结果。
	if got := replier.costFloorPrice(ctx, "item-zero"); got != 0 {
		t.Fatalf("零底价应返回 0: %v", got)
	}
	// 正常底价必须换算为元金额。
	seedResaleFloorPurchase(t, store, "item-ok", 14433)
	// got 是正常底价的元金额换算结果。
	if got := replier.costFloorPrice(ctx, "item-ok"); got != 144.33 {
		t.Fatalf("底价换算异常: %v", got)
	}

	// err 保存删除采购台账表时的数据库错误，用于制造读取失败。
	if _, err := store.DB.ExecContext(ctx, `DROP TABLE resale_purchases`); err != nil {
		t.Fatal(err)
	}
	// got 是台账读取失败时的底价读取结果，必须退回折扣边界而不是报错。
	if got := replier.costFloorPrice(ctx, "item-ok"); got != 0 {
		t.Fatalf("读取失败应返回 0: %v", got)
	}
}
