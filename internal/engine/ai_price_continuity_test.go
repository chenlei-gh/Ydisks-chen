package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// TestPriceFollowUpRecognizedAsBargain 验证各类改价追问均被识别为价格相关意图，避免落入普通咨询的禁止优惠分支。
func TestPriceFollowUpRecognizedAsBargain(t *testing.T) {
	// texts 覆盖用户要求的典型改价追问与常规无关咨询对照组。
	texts := []struct {
		// input 是模拟买家发送的原始消息。
		input string
		// want 表示是否应识别为价格相关消息。
		want bool
	}{
		{input: "改价", want: true},
		{input: "改一下价格", want: true},
		{input: "帮我改价", want: true},
		{input: "可以，我拍好你改一下价格 可以吗？", want: true},
		{input: "拍下改价吗", want: true},
		{input: "怎么改价", want: true},
		{input: "什么时候发货", want: false},
		{input: "在吗", want: false},
	}
	// tc 遍历每条识别用例。
	for _, tc := range texts {
		// got 保存实际识别结果。
		if got := isBargainMessageText(tc.input); got != tc.want {
			t.Errorf("isBargainMessageText(%q) = %v，期望 %v", tc.input, got, tc.want)
		}
	}
}

// TestSellerPriceContinuityMultiRound 验证 standard 与 smart_sales 在完整多轮议价中的口径一致性：
// 第 1 轮报价 → 第 2 轮改价追问不消耗轮次且维持报价 → 超出 max_bargain_rounds 仍维持有效报价且不延长有效期 → 过期后不再沿用。
func TestSellerPriceContinuityMultiRound(t *testing.T) {
	// strategies 遍历两种卖家对话策略，验证共享报价继承逻辑一致。
	strategies := []string{"standard", salesStrategySmart}
	// strategy 是当前测试的策略标识。
	for _, strategy := range strategies {
		t.Run(strategy, func(t *testing.T) {
			// store 与 cleanup 是隔离的临时 SQLite 测试仓储。
			store, cleanup := newAIStore(t)
			defer cleanup()
			// ctx 是测试共用的上下文。
			ctx := context.Background()
			// srv 返回同时含价格句与商品答复的模型输出；smart_sales 兼容 JSON 响应。
			body := "价格方面我需要确认。成色九五新，今天发顺丰。"
			if strategy == salesStrategySmart {
				body = `{"reply":"给您 99 元。成色九五新，今天发顺丰。","stage":"negotiating"}`
			}
			// srv 模拟本地 OpenAI 接口。
			srv := mockOpenAIServer(t, 0, body)
			// err 保存写入测试账号 AI 设置的数据库错误。
			if _, err := store.DB.ExecContext(ctx, `INSERT INTO ai_reply_settings
				(cookie_id,ai_enabled,auto_adjust_price_enabled,max_discount_percent,max_discount_amount,max_bargain_rounds,custom_prompts,ai_mode,sales_strategy)
				VALUES ('cid',1,1,10,20,2,'','full_service',?)`, strategy); err != nil {
				t.Fatal(err)
			}
			// err 保存写入测试商品的数据库错误。
			if _, err := store.DB.ExecContext(ctx, `INSERT INTO item_info
				(cookie_id,item_id,item_title,item_price,item_description) VALUES ('cid','item-c','相机','100','九五新')`); err != nil {
				t.Fatal(err)
			}
			// err 保存写入测试模型密钥配置的错误。
			if err := store.Settings.Set(ctx, "ai_api_key", "sk-test"); err != nil {
				t.Fatal(err)
			}
			// err 保存写入本地模拟模型地址配置的错误。
			if err := store.Settings.Set(ctx, "ai_api_url", srv.URL); err != nil {
				t.Fatal(err)
			}
			// expiresAt 是第 1 轮报价的固定过期时间（Unix 秒），后续复述不得将其延长。
			expiresAt := time.Now().UTC().Add(30 * time.Minute).Unix()
			// err 保存插入初始待确认报价的数据库错误。
			if err := store.AIReply.ReplacePendingQuote(ctx, db.AIBargainQuote{
				CookieID: "cid", ChatID: "chat-c", BuyerID: "buyer-c", ItemID: "item-c", PriceCents: 9500,
			}, expiresAt); err != nil {
				t.Fatal(err)
			}
			// seededHistory 模拟第 1 轮已完成的议价记录（bargain_count=1）。
			if err := store.AIReply.AddConversationExchange(ctx, "cid", "chat-c", "buyer-c", "item-c",
				db.AIConversationMessage{Role: "user", Content: "能便宜点吗？", Intent: "bargain", BargainCount: 1},
				db.AIConversationMessage{Role: "assistant", Content: "给您按 95.00 元算。", Intent: "reply", BargainCount: 1},
			); err != nil {
				t.Fatal(err)
			}
			// replier 是当前策略下的回复器实例。
			replier := NewAIReplier("cid", store, nil)
			// 第 2 轮：买家追问改价，应沿用 95.00 元、保留商品答复、不产生新改价提案、不增加议价轮次。
			followMsg := ChatMessage{AccountID: "cid", ChatID: "chat-c", SenderUserID: "buyer-c", ItemID: "item-c", Text: "可以，我拍好你改一下价格 可以吗？"}
			// round2 是第 2 轮回复结果。
			round2, err := replier.Reply(ctx, followMsg)
			if err != nil || round2 == nil {
				t.Fatalf("第 2 轮回复失败: result=%+v err=%v", round2, err)
			}
			if !strings.Contains(round2.Text, "95.00 元") || !strings.Contains(round2.Text, "成色九五新") {
				t.Fatalf("第 2 轮应维持 95.00 元并保留非价格答复: %q", round2.Text)
			}
			if strings.Contains(round2.Text, "不再优惠") || strings.Contains(round2.Text, "人工确认") {
				t.Fatalf("第 2 轮不得推翻前文报价: %q", round2.Text)
			}
			if round2.AutoPriceQuote != nil {
				t.Fatalf("复述历史报价不得创建新的改价提案: %+v", round2.AutoPriceQuote)
			}
			// err 保存第 2 轮发送确认后提交对话历史的错误。
			if err := round2.aiCommit(ctx, round2.Text, round2.AutoPriceQuote); err != nil {
				t.Fatal(err)
			}
			// count 保存第 2 轮改价追问后的累计议价轮次，必须仍为 1。
			if count, countErr := store.AIReply.CurrentBargainCount(ctx, "cid", "chat-c", "item-c"); countErr != nil || count != 1 {
				t.Fatalf("改价追问不应消耗议价轮次: count=%d err=%v", count, countErr)
			}
			// 模拟已超过 max_bargain_rounds=2（注入 bargain_count=3 的历史记录）。
			if err := store.AIReply.AddConversationExchange(ctx, "cid", "chat-c", "buyer-c", "item-c",
				db.AIConversationMessage{Role: "user", Content: "再便宜点", Intent: "bargain", BargainCount: 3},
				db.AIConversationMessage{Role: "assistant", Content: "还是按之前说的 95.00 元。", Intent: "reply", BargainCount: 3},
			); err != nil {
				t.Fatal(err)
			}
			// round4 是第 4 轮超轮次继续问价的回复结果。
			round4, err := replier.Reply(ctx, ChatMessage{AccountID: "cid", ChatID: "chat-c", SenderUserID: "buyer-c", ItemID: "item-c", Text: "真的不能再便宜点了吗"})
			if err != nil || round4 == nil {
				t.Fatalf("第 4 轮回复失败: result=%+v err=%v", round4, err)
			}
			if !strings.Contains(round4.Text, "95.00 元") || strings.Contains(round4.Text, "不再优惠") {
				t.Fatalf("超轮次但报价仍有效时必须维持 95.00 元: %q", round4.Text)
			}
			// storedExpires 保存数据库中的原始过期时间，复述不得延长它。
			var storedExpires int64
			// err 保存读取当前待确认报价过期时间的数据库错误。
			if err := store.DB.QueryRowContext(ctx, `SELECT expires_at FROM ai_bargain_quotes WHERE cookie_id='cid' AND chat_id='chat-c' AND status='pending'`).Scan(&storedExpires); err != nil {
				t.Fatal(err)
			}
			if storedExpires != expiresAt {
				t.Fatalf("复述报价不得续期: got=%d want=%d", storedExpires, expiresAt)
			}
			// 将报价置为已过期，验证后续问价不再沿用过期报价。
			if _, err := store.DB.ExecContext(ctx, `UPDATE ai_bargain_quotes SET expires_at=? WHERE cookie_id='cid' AND chat_id='chat-c'`, time.Now().UTC().Add(-time.Minute).Unix()); err != nil {
				t.Fatal(err)
			}
			// expiredRes 是报价过期后再次问价的回复结果。
			expiredRes, err := replier.Reply(ctx, ChatMessage{AccountID: "cid", ChatID: "chat-c", SenderUserID: "buyer-c", ItemID: "item-c", Text: "能便宜点吗"})
			if err != nil || expiredRes == nil {
				t.Fatalf("过期后回复失败: result=%+v err=%v", expiredRes, err)
			}
			if strings.Contains(expiredRes.Text, "95.00 元") {
				t.Fatalf("已过期报价不得再被当作有效承诺复述: %q", expiredRes.Text)
			}
		})
	}
}

// TestSellerFixedPriceAndDisabledAutoAdjustParity 验证 standard 与 smart_sales 在一口价与关闭自动改价模式下口径一致。
func TestSellerFixedPriceAndDisabledAutoAdjustParity(t *testing.T) {
	// cases 覆盖两种策略 ×（一口价、关闭自动改价）×（砍价词、改价词）。
	cases := []struct {
		// name 是用例名称。
		name string
		// strategy 是对话策略。
		strategy string
		// autoAdjust 表示是否开启自动改价。
		autoAdjust int
		// maxPercent、maxAmount 是折扣上限。
		maxPercent int
		maxAmount  int
		// userText 是买家消息。
		userText string
		// wantPhrase 是期望出现的统一口径片段。
		wantPhrase string
	}{
		{name: "standard一口价砍价", strategy: "standard", autoAdjust: 1, maxPercent: 0, maxAmount: 0, userText: "能便宜点吗", wantPhrase: "一口价"},
		{name: "smart一口价改价", strategy: salesStrategySmart, autoAdjust: 1, maxPercent: 0, maxAmount: 0, userText: "拍好帮我改价", wantPhrase: "一口价"},
		{name: "standard关闭改价砍价", strategy: "standard", autoAdjust: 0, maxPercent: 10, maxAmount: 20, userText: "能便宜点吗", wantPhrase: "人工确认"},
		{name: "smart关闭改价改价", strategy: salesStrategySmart, autoAdjust: 0, maxPercent: 10, maxAmount: 20, userText: "拍好你改一下价格", wantPhrase: "人工确认"},
	}
	// tc 遍历每种组合。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// store、cleanup 是隔离测试数据库。
			store, cleanup := newAIStore(t)
			defer cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// modelBody 故意给出未经授权的 88 元低价，验证两种策略都拦住。
			modelBody := "给您￥88，明天发货。"
			if tc.strategy == salesStrategySmart {
				modelBody = `{"reply":"给您￥88，明天发货。","stage":"negotiating"}`
			}
			// srv 模拟本地模型接口。
			srv := mockOpenAIServer(t, 0, modelBody)
			// err 保存写入当前用例 AI 设置的数据库错误。
			if _, err := store.DB.ExecContext(ctx, `INSERT INTO ai_reply_settings
				(cookie_id,ai_enabled,auto_adjust_price_enabled,max_discount_percent,max_discount_amount,max_bargain_rounds,custom_prompts,ai_mode,sales_strategy)
				VALUES ('cid',1,?,?,?,3,'','full_service',?)`, tc.autoAdjust, tc.maxPercent, tc.maxAmount, tc.strategy); err != nil {
				t.Fatal(err)
			}
			// err 保存写入测试商品的数据库错误。
			if _, err := store.DB.ExecContext(ctx, `INSERT INTO item_info
				(cookie_id,item_id,item_title,item_price,item_description) VALUES ('cid','item-p','耳机','100','全新')`); err != nil {
				t.Fatal(err)
			}
			// err 保存写入测试模型密钥配置的错误。
			if err := store.Settings.Set(ctx, "ai_api_key", "sk-test"); err != nil {
				t.Fatal(err)
			}
			// err 保存写入模拟模型地址配置的错误。
			if err := store.Settings.Set(ctx, "ai_api_url", srv.URL); err != nil {
				t.Fatal(err)
			}
			// res 是最终回复结果。
			res, err := NewAIReplier("cid", store, nil).Reply(ctx, ChatMessage{AccountID: "cid", ChatID: "chat-p", SenderUserID: "buyer-p", ItemID: "item-p", Text: tc.userText})
			if err != nil || res == nil {
				t.Fatalf("Reply 失败: res=%+v err=%v", res, err)
			}
			if !strings.Contains(res.Text, tc.wantPhrase) {
				t.Fatalf("期望包含 %q，实际=%q", tc.wantPhrase, res.Text)
			}
			if strings.Contains(res.Text, "88") || res.AutoPriceQuote != nil {
				t.Fatalf("未授权低价不得放出且不得带提案: res=%+v", res)
			}
		})
	}
}

// TestPromiseGuardNewPriceFormatsAndNegations 交叉验证新增价格格式拦截、否定前缀放行及历史报价复述边界。
func TestPromiseGuardNewPriceFormatsAndNegations(t *testing.T) {
	// blocked 列出未授权下必须拦截的让价表达式。
	for _, text := range []string{"给您￥88。", "让到88元。"} {
		// _, hits 是承诺安全阀命中类别。
		_, hits := applyPromiseGuard(text, false)
		if len(hits) == 0 {
			t.Errorf("未授权下应拦截 %q，实际未命中", text)
		}
		if !priceMismatch(text, 10000, 0) {
			t.Errorf("priceMismatch 应拦截 %q", text)
		}
	}
	// allowed 列出包含否定前缀、必须原样放行的拒绝承诺表达。
	for _, text := range []string{"暂不支持降价。", "不支持优惠。", "不支持7天无理由。"} {
		// out、hits 是经过安全阀后的输出与命中类别。
		out, hits := applyPromiseGuard(text, false)
		if len(hits) != 0 || out != text {
			t.Errorf("否定表述 %q 应原样放行，实际 out=%q hits=%v", text, out, hits)
		}
	}
	// 复述已批准的 95.00 元放行，但同场景其他未经授权的 88.00 元仍被拦截。
	if priceMismatch("还是按之前说的 95.00 元。", 10000, 9500) {
		t.Error("合法历史报价 95.00 元应被放行")
	}
	if !priceMismatch("给您 88.00 元。", 10000, 9500) {
		t.Error("未经授权的 88.00 元不得因存在 95.00 历史报价而被放行")
	}
}

// TestDefaultReplyPersistsToAIConversation 验证默认兜底回复成功发出后会写入 ai_conversations，避免 AI 失去上下文。
func TestDefaultReplyPersistsToAIConversation(t *testing.T) {
	// env、ctx 是复用 smartSalesTestEnv 的隔离测试环境。
	env, ctx := newSmartSalesTestEnv(t, 10, 20, 0)
	// res 是默认兜底回复结果。
	res := &ReplyResult{Source: "默认", Text: "您好，现在不方便回复，稍后联系您。"}
	// msg 是触发默认回复的买家消息。
	msg := smartSalesMessage("chat-def", "buyer-def", "在吗")
	// err 保存执行默认回复投递与落库的错误。
	if err := env.service.handleWithDelivery(ctx, msg, res, db.DefaultReplyRecord{}); err != nil {
		t.Fatalf("handleWithDelivery 失败: %v", err)
	}
	// history 是应包含该默认兜底回复的对话历史。
	history, err := env.store.AIReply.ConversationHistory(ctx, "cid", "chat-def", "item-s", 10)
	if err != nil || len(history) != 1 {
		t.Fatalf("默认回复应写入 1 条对话历史: len=%d err=%v", len(history), err)
	}
	if history[0].Role != "assistant" || history[0].Intent != "default_reply" || history[0].Content != res.Text {
		t.Fatalf("默认回复历史内容异常: %+v", history[0])
	}
}
