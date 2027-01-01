package engine

import (
	"context"
	"strings"
	"testing"
)

// TestPersistAIExchangeStoresGuardedText 验证落库文本与实际发送文本一致：
// 模型输出含未经授权的承诺时，ai_conversations 里的 assistant 内容必须是承诺安全阀改写后的安全话术，
// 而不是模型原文。历史若记原文，模型会在后续轮次读到自己从未发出的承诺，并据此认为已经让过价而继续让价。
func TestPersistAIExchangeStoresGuardedText(t *testing.T) {
	// replier、ctx 是模型固定返回「可以便宜」承诺话术的砍价回复器及其上下文；
	// 账号关闭自动改价，因此 Reply 阶段统一转人工确认，persistAIExchange 仍负责对直接传入的原文做安全阀兜底。
	replier, ctx := setupBargainAI(t, "可以便宜一点，95 元吧。", false)
	// result 是本次回复结果；关闭自动改价时 Reply 不得返回未经授权的「可以便宜」承诺。
	result, err := replier.Reply(ctx, chatMsg("能便宜点吗", "item-b", "chat-persist-guard"))
	if err != nil || result == nil {
		t.Fatalf("回复必须成功：result=%+v err=%v", result, err)
	}
	if strings.Contains(result.Text, "可以便宜") || !strings.Contains(result.Text, "改价需要人工确认") {
		t.Fatalf("关闭自动改价时 Reply 应统一转人工确认且不含承诺词，实际=%q", result.Text)
	}
	// 未经平台确认发送成功前，历史表必须保持为空，避免模型读到自己从未发出的承诺。
	beforeSend, beforeErr := replier.store.AIReply.ConversationHistory(ctx, "cid", "chat-persist-guard", "item-b", 10)
	if beforeErr != nil || len(beforeSend) != 0 {
		t.Fatalf("未发送确认前不得落库历史：len=%d err=%v", len(beforeSend), beforeErr)
	}
	if result.aiCommit == nil {
		t.Fatal("回复结果必须携带发送成功后的提交回调")
	}
	// rawReply 是直接传入 persistAIExchange 的未改写承诺原文；sent 是预期改写后的安全文本。
	rawReply := "可以便宜一点，95 元吧。"
	// sent 是改写后的安全文本，sentHits 是命中的承诺类别列表。
	sent, sentHits := applyPromiseGuard(rawReply, false)
	if len(sentHits) == 0 {
		t.Fatalf("模型原文应命中价格类承诺，实际命中=%v", sentHits)
	}
	// commitErr 验证 persistAIExchange 内部幂等安全阀仍会把未改写原文替换为安全话术落库。
	commitErr := replier.persistAIExchange(ctx, chatMsg("能便宜点吗", "item-b", "chat-persist-guard"), rawReply, false, 1, true)
	if commitErr != nil {
		t.Fatalf("发送成功后提交历史失败：%v", commitErr)
	}
	// history 是发送成功提交后落库的会话历史，按时间正序排列；本轮应写入买家消息与助手回复各一条。
	history, historyErr := replier.store.AIReply.ConversationHistory(ctx, "cid", "chat-persist-guard", "item-b", 10)
	if historyErr != nil || len(history) != 2 {
		t.Fatalf("本轮提交后必须写入两条历史：len=%d err=%v", len(history), historyErr)
	}
	// stored 是落库的助手回复；它必须等于实际发出的安全文本而不是模型原文。
	stored := history[1].Content
	if history[1].Role != "assistant" {
		t.Fatalf("第二条历史必须是助手回复，实际角色=%q", history[1].Role)
	}
	if strings.Contains(stored, "可以便宜") {
		t.Fatalf("落库文本不得保留未发出的承诺词，实际=%q", stored)
	}
	if stored != sent {
		t.Fatalf("发送文本与落库文本必须一致：发送=%q 落库=%q", sent, stored)
	}
}

// TestPersistAIExchangeKeepsAuthorizedText 验证承诺被已授权报价豁免时落库文本保持原文，
// 避免把本应发送的授权让价话术误记成安全话术，导致模型后续轮次丢失真实让价记录。
func TestPersistAIExchangeKeepsAuthorizedText(t *testing.T) {
	// replier、ctx 是模型固定返回承诺话术的砍价回复器；账号开启自动改价，
	// 且模型输出带内部报价标记并与正文一致，因此价格类承诺获得授权豁免。
	replier, ctx := setupBargainAI(t, "可以便宜一点，95 元吧。[[AUTO_PRICE:95.00]]", true)
	// result 是本次回复结果；它必须携带已授权的可执行报价。
	result, err := replier.Reply(ctx, chatMsg("能便宜点吗", "item-b", "chat-persist-authorized"))
	if err != nil || result == nil || result.AutoPriceQuote == nil {
		t.Fatalf("开启自动改价且报价合规时必须产出授权报价：result=%+v err=%v", result, err)
	}
	// 未提交前历史必须为空；模拟平台确认发送成功后调用 aiCommit 落库。
	beforeSend, beforeErr := replier.store.AIReply.ConversationHistory(ctx, "cid", "chat-persist-authorized", "item-b", 10)
	if beforeErr != nil || len(beforeSend) != 0 {
		t.Fatalf("未发送确认前不得落库历史：len=%d err=%v", len(beforeSend), beforeErr)
	}
	if result.aiCommit == nil {
		t.Fatal("回复结果必须携带提交回调")
	}
	// commitErr 保存授权报价原文在发送确认后提交到历史记录的结果。
	commitErr := result.aiCommit(ctx, result.Text, result.AutoPriceQuote)
	if commitErr != nil {
		t.Fatalf("授权回复提交历史失败：%v", commitErr)
	}
	// history 是落库历史；助手内容必须保留原文的承诺词，因为它确实被发送给了买家。
	history, historyErr := replier.store.AIReply.ConversationHistory(ctx, "cid", "chat-persist-authorized", "item-b", 10)
	if historyErr != nil || len(history) != 2 {
		t.Fatalf("本轮必须写入两条历史：len=%d err=%v", len(history), historyErr)
	}
	if !strings.Contains(history[1].Content, "可以便宜") {
		t.Fatalf("授权承诺必须原样落库，实际=%q", history[1].Content)
	}
}

// TestApplyPromiseGuardIsIdempotent 验证承诺安全阀对自身输出幂等：
// 这是「落库前预先改写 + 发送前二次扫描」方案不产生发送与落库分叉的数学前提。
// 第二次扫描必须得到完全相同的文本且不再命中任何类别。
func TestApplyPromiseGuardIsIdempotent(t *testing.T) {
	// cases 覆盖全部承诺类别的原始措辞，以及多类别混合与多句混合文本。
	cases := []string{
		"可以便宜一点。",
		"可以退款。",
		"可以退货。",
		"我们赔偿你。",
		"可以开发票。",
		"这个包邮。",
		"送你一个赠品。",
		"这个有保修。",
		"保证正品。",
		"支持七天无理由退货。",
		"可以便宜一点。这个包邮。我们赔偿你。",
		"价格方面我需要确认后回复您。邮费方面我需要确认后回复您。",
	}
	// text 是当前待验证幂等性的输入文本。
	for _, text := range cases {
		// first、firstHits 是第一次扫描的改写结果与命中类别。
		first, firstHits := applyPromiseGuard(text, false)
		// second、secondHits 是对改写结果再次扫描的输出；必须与第一次完全一致且不再命中。
		second, secondHits := applyPromiseGuard(first, false)
		if len(secondHits) != 0 {
			t.Fatalf("改写结果 %q 再次扫描不得命中承诺，实际命中=%v", first, secondHits)
		}
		if second != first {
			t.Fatalf("安全阀必须对自身输出幂等：输入=%q 一次=%q 二次=%q", text, first, second)
		}
		if len(firstHits) != 0 && first == text {
			t.Fatalf("命中承诺时必须发生改写：输入=%q 命中=%v", text, firstHits)
		}
	}
}

// TestPersistAIExchangeSkipsWithoutIdentifiers 验证缺少会话或商品标识时不落库，
// 与既有行为一致：没有会话维度的历史无法被后续轮次读取，写入只会污染其他会话。
func TestPersistAIExchangeSkipsWithoutIdentifiers(t *testing.T) {
	// replier、ctx 是标准砍价回复器及其上下文。
	replier, ctx := setupBargainAI(t, "这个商品还有货。", false)
	// missingChat 是缺少会话标识的消息；落库必须直接跳过且不报错。
	if err := replier.persistAIExchange(ctx, chatMsg("能便宜点吗", "item-b", ""), "回复", false, 1, true); err != nil {
		t.Fatalf("缺少会话标识时不得报错：%v", err)
	}
	// missingItem 是缺少商品标识的消息；落库同样必须跳过。
	if err := replier.persistAIExchange(ctx, chatMsg("能便宜点吗", "", "chat-no-item"), "回复", false, 1, true); err != nil {
		t.Fatalf("缺少商品标识时不得报错：%v", err)
	}
	// history 是会话维度历史；两个标识缺失的消息都不得写入任何行。
	history, historyErr := replier.store.AIReply.ConversationHistory(ctx, "cid", "chat-no-item", "", 10)
	if historyErr != nil || len(history) != 0 {
		t.Fatalf("标识缺失时不得写入历史：len=%d err=%v", len(history), historyErr)
	}
}

// TestPersistAIExchangeRecordsBargainIntent 验证议价轮与普通咨询的意图标记区分正确，
// 意图标记决定后续轮次读取历史时的议价轮次累计口径。
func TestPersistAIExchangeRecordsBargainIntent(t *testing.T) {
	// replier、ctx 是标准砍价回复器及其上下文。
	replier, ctx := setupBargainAI(t, "这个商品还有货。", false)
	// bargainErr 保存议价轮落库的错误。
	if bargainErr := replier.persistAIExchange(ctx, chatMsg("能便宜点吗", "item-b", "chat-intent"), "回复", false, 2, true); bargainErr != nil {
		t.Fatalf("议价轮落库失败：%v", bargainErr)
	}
	// chatErr 保存普通咨询落库的错误。
	if chatErr := replier.persistAIExchange(ctx, chatMsg("什么时候发货", "item-b", "chat-intent"), "回复", false, 0, false); chatErr != nil {
		t.Fatalf("普通咨询落库失败：%v", chatErr)
	}
	// history 是按时间正序排列的四条历史。
	history, historyErr := replier.store.AIReply.ConversationHistory(ctx, "cid", "chat-intent", "item-b", 10)
	if historyErr != nil || len(history) != 4 {
		t.Fatalf("两轮交换必须写入四条历史：len=%d err=%v", len(history), historyErr)
	}
	// intents 保存每条历史记录的意图标记，用于逐条核对口径。
	intents := []string{history[0].Intent, history[1].Intent, history[2].Intent, history[3].Intent}
	// want 是期望的意图序列：议价轮的买家与助手、再普通咨询的买家与助手。
	want := []string{"bargain", "reply", "chat", "reply"}
	// i 是当前比对的意图序号。
	for i := range want {
		if intents[i] != want[i] {
			t.Fatalf("第 %d 条历史意图应为 %q，实际=%q", i, want[i], intents[i])
		}
	}
	if history[0].BargainCount != 2 || history[2].BargainCount != 0 {
		t.Fatalf("议价轮次记录异常：议价=%d 普通=%d", history[0].BargainCount, history[2].BargainCount)
	}
}

// TestPersistAIExchangeContextCancelled 验证落库失败时错误必须上抛，
// 由上层降级到默认回复，而不是静默丢弃本轮历史让模型在下一轮丢失上下文。
func TestPersistAIExchangeContextCancelled(t *testing.T) {
	// replier、_ 是标准砍价回复器；ctx 来自已被取消的父上下文。
	replier, _ := setupBargainAI(t, "这个商品还有货。", false)
	// ctx、cancel 是已取消的上下文及其释放责任。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// err 必须非空；上层据此降级到默认回复。
	if err := replier.persistAIExchange(ctx, chatMsg("能便宜点吗", "item-b", "chat-cancelled"), "回复", false, 1, true); err == nil {
		t.Fatal("上下文已取消时落库必须返回错误")
	}
}
