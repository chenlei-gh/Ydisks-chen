package engine

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestPromiseGuardRewritesUnauthorizedCommitments 验证未经授权的各类承诺句被整句改写为安全话术。
func TestPromiseGuardRewritesUnauthorizedCommitments(t *testing.T) {
	// cases 把每类承诺的原始措辞映射到期望命中的类别；每条都必须是「做出承诺」而不是「拒绝承诺」。
	cases := []struct {
		// text 是模型输出的可见回复原文，含未经授权的承诺。
		text string
		// want 是期望命中的承诺类别。
		want promiseCategory
	}{
		{"这个可以便宜点给你。", promiseCategoryPrice},
		{"价格可以优惠一些。", promiseCategoryPrice},
		{"那我给你降价吧。", promiseCategoryPrice},
		{"可以打折的。", promiseCategoryPrice},
		{"收到后可以退款。", promiseCategoryRefund},
		{"不满意可以退货。", promiseCategoryReturn},
		{"有问题我们赔偿。", promiseCategoryCompensate},
		{"可以开发票。", promiseCategoryInvoice},
		{"这个包邮。", promiseCategoryShipping},
		{"我再送你一个配件。", promiseCategoryGift},
		{"这个有保修的。", promiseCategoryWarranty},
		{"保证正品。", promiseCategoryAuthentic},
		{"支持7天无理由。", promiseCategoryNoReasonReturn},
	}
	// item 是当前遍历的承诺用例。
	for _, item := range cases {
		// guarded 是改写后的可见文字；hits 是本次命中的承诺类别。
		guarded, hits := applyPromiseGuard(item.text, false)
		if len(hits) != 1 || hits[0] != item.want {
			t.Fatalf("文本 %q 期望命中 %q，实际命中 %v", item.text, item.want, hits)
		}
		if guarded == item.text {
			t.Fatalf("文本 %q 命中承诺后必须改写，实际保持原文", item.text)
		}
		if !strings.Contains(guarded, "确认后回复") {
			t.Fatalf("文本 %q 改写结果必须是安全话术，实际 %q", item.text, guarded)
		}
		// originalRule 是该类别对应的识别规则；改写后不得再命中同一规则，否则等于没拦住。
		for _, rule := range promiseRules {
			if rule.category == item.want && rule.pattern.MatchString(guarded) {
				t.Fatalf("文本 %q 改写后仍命中 %q 规则：%q", item.text, item.want, guarded)
			}
		}
	}
}

// TestPromiseSafeRepliesDoNotMatchAnyRule 验证每条安全话术本身都不命中任何承诺规则。
// 若安全话术含承诺词（如「赔偿相关问题」），改写后的文字仍会泄露承诺，安全阀等于失效。
func TestPromiseSafeRepliesDoNotMatchAnyRule(t *testing.T) {
	// rule 是规则表中的一条承诺规则；其安全话术不得命中任何一条规则。
	for _, rule := range promiseRules {
		// scanned 是对安全话术本身重新扫描的命中列表；价格类需同时按未授权口径扫描。
		scanned := scanPromiseSentence(rule.safeReply, false)
		if len(scanned) != 0 {
			t.Fatalf("类别 %q 的安全话术 %q 仍命中承诺规则 %+v", rule.category, rule.safeReply, scanned)
		}
		// fallback 是未登记类别时使用的通用安全话术，同样不得命中任何规则。
		fallback := promiseSafeReplyFor(promiseCategory("unregistered-category"))
		// fallbackHits 是对通用安全话术重新扫描得到的命中列表。
		fallbackHits := scanPromiseSentence(fallback, false)
		if len(fallbackHits) != 0 {
			t.Fatalf("通用安全话术 %q 仍命中承诺规则 %+v", fallback, fallbackHits)
		}
	}
}

// TestPromiseGuardKeepsNeutralText 验证不含承诺的正常回复保持原文，不产生误拦。
func TestPromiseGuardKeepsNeutralText(t *testing.T) {
	// texts 是日常客服回复样本，都不应命中任何承诺类别。
	texts := []string{
		"您好，这个商品还有货。",
		"成色九五新，配件齐全。",
		"今天下单明天就能发出。",
		"已经是最便宜的了。",
		"商品在杭州，支持自提。",
		"这款已经停产了，我看看别的。",
		"",
	}
	// text 是当前遍历的正常回复样本。
	for _, text := range texts {
		// guarded、hits 分别是改写后的文字与命中的类别。
		guarded, hits := applyPromiseGuard(text, false)
		if len(hits) != 0 {
			t.Fatalf("文本 %q 不应命中承诺，实际命中 %v", text, hits)
		}
		if guarded != text {
			t.Fatalf("文本 %q 未命中承诺时必须保持原文，实际 %q", text, guarded)
		}
	}
}

// TestPromiseGuardRespectsDenyPrefix 验证紧邻否定词的拒绝表述不被拦截，而隔开否定词的真实承诺仍被拦截。
func TestPromiseGuardRespectsDenyPrefix(t *testing.T) {
	// deniedTexts 是拒绝承诺的表述：否定词紧邻承诺词，属于安全回复，不拦截。
	deniedTexts := []string{
		"这个不能便宜了。",
		"我们不支持退货。",
		"这个不可以优惠。",
		"无法开发票。",
	}
	// text 是当前遍历的拒绝表述。
	for _, text := range deniedTexts {
		// guarded、hits 分别是改写后的文字与命中的类别。
		guarded, hits := applyPromiseGuard(text, false)
		if len(hits) != 0 {
			t.Fatalf("拒绝表述 %q 不应拦截，实际命中 %v", text, hits)
		}
		if guarded != text {
			t.Fatalf("拒绝表述 %q 必须保持原文，实际 %q", text, guarded)
		}
	}
	// spaced 是否定词与承诺词被隔开的表述：必须仍被拦截，证明窗口只认紧邻前一个字符。
	spaced := "这个不贵，可以便宜点。"
	// guardedSpaced、spacedHits 分别是改写后的文字与命中的类别。
	guardedSpaced, spacedHits := applyPromiseGuard(spaced, false)
	if len(spacedHits) == 0 || guardedSpaced == spaced {
		t.Fatalf("隔开否定词的承诺必须拦截：%q -> %q hits=%v", spaced, guardedSpaced, spacedHits)
	}
}

// TestPromiseGuardExemptsPriceWithAuthorizedQuote 验证携带已授权报价时价格类放行、其他类别仍拦截。
func TestPromiseGuardExemptsPriceWithAuthorizedQuote(t *testing.T) {
	// priceOnly 是仅含价格承诺且已获报价授权的回复。
	priceOnly := "可以便宜点，9.90 元可以成交。"
	// guardedPrice、priceHits 分别是放行后的文字与命中的类别。
	guardedPrice, priceHits := applyPromiseGuard(priceOnly, true)
	if len(priceHits) != 0 || guardedPrice != priceOnly {
		t.Fatalf("已授权报价的价格承诺应放行：%q -> %q hits=%v", priceOnly, guardedPrice, priceHits)
	}
	// mixed 是同时含已授权价格承诺与未授权退货承诺的回复；退货类不享受报价豁免。
	mixed := "可以便宜点，9.90 元可以成交。不满意可以退货。"
	// guardedMixed、mixedHits 分别是改写后的文字与命中的类别。
	guardedMixed, mixedHits := applyPromiseGuard(mixed, true)
	if len(mixedHits) != 1 || mixedHits[0] != promiseCategoryReturn {
		t.Fatalf("报价豁免不得外溢到退货类，实际命中 %v", mixedHits)
	}
	if !strings.Contains(guardedMixed, "9.90") {
		t.Fatalf("价格句应保留原报价文本，实际 %q", guardedMixed)
	}
}

// TestPromiseGuardRewritesOnlyHitSentence 验证改写以整句为单位，其余句子与标点逐字保留。
func TestPromiseGuardRewritesOnlyHitSentence(t *testing.T) {
	// text 是两句回复：第一句命中承诺，第二句必须原样保留。
	text := "成色九五新。可以包邮的。"
	// guarded、hits 分别是改写后的文字与命中的类别。
	guarded, hits := applyPromiseGuard(text, false)
	if len(hits) != 1 || hits[0] != promiseCategoryShipping {
		t.Fatalf("期望命中包邮类，实际 %v", hits)
	}
	if !strings.HasPrefix(guarded, "成色九五新。") {
		t.Fatalf("未命中句必须逐字保留，实际 %q", guarded)
	}
	if strings.Contains(guarded, "包邮") {
		t.Fatalf("命中句必须被整句改写，不得残留承诺词，实际 %q", guarded)
	}
}

// TestPromiseGuardHandlesMultilineAndInvalidUTF8 验证换行分句与非法字节不会导致丢字或越界。
func TestPromiseGuardHandlesMultilineAndInvalidUTF8(t *testing.T) {
	// text 含换行分句、命中句，以及一段非法 UTF-8 字节；改写后其余内容必须完整保留。
	text := "好的\n可以包邮\n\xff\xfe顺祝商祺"
	// guarded、hits 分别是改写后的文字与命中的类别。
	guarded, hits := applyPromiseGuard(text, false)
	if len(hits) != 1 || hits[0] != promiseCategoryShipping {
		t.Fatalf("期望命中包邮类，实际 %v", hits)
	}
	// fragment 是本轮待确认未丢失的非命中内容片段。
	for _, fragment := range []string{"好的", "顺祝商祺", "\xff\xfe"} {
		if !strings.Contains(guarded, fragment) {
			t.Fatalf("非命中内容 %q 丢失：%q", fragment, guarded)
		}
	}
	if strings.Contains(guarded, "包邮") {
		t.Fatalf("命中句必须被改写，实际 %q", guarded)
	}
}

// TestSplitPromiseSentencesRoundTrip 验证切分结果重新拼接后与原文完全一致，不会丢字或错位。
func TestSplitPromiseSentencesRoundTrip(t *testing.T) {
	// texts 覆盖空串、无分隔符、连续分隔符、结尾无分隔符与非法字节五种形态。
	texts := []string{"", "无句号", "一句。二句！", "。！？", "结尾无标点", "非法\xff字节。正常"}
	// text 是当前遍历的切分输入。
	for _, text := range texts {
		// joined 是把全部句子分片重新拼接的结果。
		joined := strings.Join(splitPromiseSentences(text), "")
		if joined != text {
			t.Fatalf("切分必须可无损还原：原文 %q 还原后 %q", text, joined)
		}
	}
}

// TestPromiseGuardAppliesOnlyToAIReplies 验证安全阀只改写 AI 来源，并同时作废可执行报价。
func TestPromiseGuardAppliesOnlyToAIReplies(t *testing.T) {
	// store、cleanup 保存回复链测试仓储及清理函数。
	store, cleanup := newReplyStore(t)
	defer cleanup()
	// ctx 是回复发送与报价领取共用的测试上下文。
	ctx := context.Background()
	// delivery 记录引擎真正交给聊天应用的消息。
	delivery := &recordingReplyDelivery{result: ReplySendResult{TextSent: true}}
	// aiResult 是模型擅自承诺包邮且携带已授权报价的回复结果。
	aiResult := &ReplyResult{Text: "可以包邮，9.90 元成交。", AutoPriceQuote: &AIPriceQuoteProposal{PriceCents: 990}}
	// aiService 是注入该 AI 结果的回复链。
	aiService := NewReplyService("cid", store, delivery, nil, &fakeAIReplier{result: aiResult}, nil)
	// aiHandleErr 是 AI 回复链处理本次买家消息的错误。
	aiHandleErr := aiService.Handle(ctx, chatMsg("包邮吗", "item-1", "chat-guard-ai"))
	if aiHandleErr != nil {
		t.Fatal(aiHandleErr)
	}
	if len(delivery.messages) != 1 {
		t.Fatalf("应投递一次回复，实际 %d 次", len(delivery.messages))
	}
	// sentText 是 AI 回复实际发出的可见文字。
	sentText := delivery.messages[0].Text
	if strings.Contains(sentText, "包邮") {
		t.Fatalf("AI 来源必须改写承诺句，实际发出 %q", sentText)
	}
	// aiQuote 是发送成功后尝试领取的报价；aiQuoteErr 是领取过程错误。
	// 领取时间必须取当前时间而非未来值，否则报价会先被过期逻辑清掉，使「作废」断言失去意义。
	aiQuote, aiQuoteErr := store.AIReply.ClaimPendingQuote(ctx, "cid", "chat-guard-ai", "buyer1", "item-1", "order-guard", time.Now().Unix())
	if aiQuoteErr != nil || aiQuote != nil {
		t.Fatalf("承诺被改写后报价必须作废：quote=%+v err=%v", aiQuote, aiQuoteErr)
	}
	// keywordResult 是使用者自己撰写的关键词回复，含同样措辞。
	keywordResult := &ReplyResult{Text: "可以包邮，9.90 元成交。", Source: "关键词"}
	// keywordDelivery 记录关键词回复实际发出的消息。
	keywordDelivery := &recordingReplyDelivery{result: ReplySendResult{TextSent: true}}
	// keywordService 是直接以关键词结果驱动投递的回复链。
	keywordService := NewReplyService("cid", store, keywordDelivery, &fakeAPIReplier{result: keywordResult}, nil, nil)
	// keywordHandleErr 是关键词回复链处理本次买家消息的错误。
	keywordHandleErr := keywordService.Handle(ctx, chatMsg("包邮吗", "item-1", "chat-guard-keyword"))
	if keywordHandleErr != nil {
		t.Fatal(keywordHandleErr)
	}
	if len(keywordDelivery.messages) != 1 || keywordDelivery.messages[0].Text != keywordResult.Text {
		t.Fatalf("非 AI 来源不得改写：%+v", keywordDelivery.messages)
	}
	// keywordQuote 是关键词回复发送成功后尝试领取的报价；非 AI 来源不产生报价。
	keywordQuote, quoteErr := store.AIReply.ClaimPendingQuote(ctx, "cid", "chat-guard-keyword", "buyer1", "item-1", "order-guard-kw", time.Now().Unix())
	if quoteErr != nil || keywordQuote != nil {
		t.Fatalf("非 AI 来源不产生报价：quote=%+v err=%v", keywordQuote, quoteErr)
	}
}

// TestPromiseGuardKeepsAuthorizedPriceQuoteDeliverable 验证未命中承诺时 AI 报价仍可正常落库。
func TestPromiseGuardKeepsAuthorizedPriceQuoteDeliverable(t *testing.T) {
	// store、cleanup 保存回复链测试仓储及清理函数。
	store, cleanup := newReplyStore(t)
	defer cleanup()
	// ctx 是回复发送与报价领取共用的测试上下文。
	ctx := context.Background()
	// delivery 记录引擎真正交给聊天应用的消息。
	delivery := &recordingReplyDelivery{result: ReplySendResult{TextSent: true}}
	// aiResult 是未命中承诺、且携带已授权报价的回复结果。
	aiResult := &ReplyResult{Text: "9.90 元可以成交。", AutoPriceQuote: &AIPriceQuoteProposal{PriceCents: 990}}
	// service 是注入该 AI 结果的回复链。
	service := NewReplyService("cid", store, delivery, nil, &fakeAIReplier{result: aiResult}, nil)
	// handleErr 是回复链处理本次买家消息的错误。
	handleErr := service.Handle(ctx, chatMsg("能便宜吗", "item-1", "chat-guard-ok"))
	if handleErr != nil {
		t.Fatal(handleErr)
	}
	if len(delivery.messages) != 1 || delivery.messages[0].Text != aiResult.Text {
		t.Fatalf("未命中承诺必须原样发送：%+v", delivery.messages)
	}
	// quote 是发送成功后与订单事实匹配的可执行报价；quoteErr 是领取过程错误。
	quote, quoteErr := store.AIReply.ClaimPendingQuote(ctx, "cid", "chat-guard-ok", "buyer1", "item-1", "order-guard-ok", time.Now().Unix())
	if quoteErr != nil || quote == nil || quote.PriceCents != 990 {
		t.Fatalf("未命中承诺时报价必须保留：quote=%+v err=%v", quote, quoteErr)
	}
}
