package db

import (
	"context"
	"testing"
)

// TestMultiDB_SellerMobileAIContextWritesOriginalAndSummary 验证卖家手机人工回复写原文、自动化摘要只写固定摘要。
func TestMultiDB_SellerMobileAIContextWritesOriginalAndSummary(t *testing.T) {
	// target 是当前可用的隔离数据库，子测试负责释放资源。
	for _, target := range allTestTargets(t) {
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本地仓储调用的同步上下文；store 是当前方言的仓储。
			ctx, store := context.Background(), target.store
			// userID、cookieID 是合成账号归属，不涉及任何真实凭证。
			_, cookieID := seedAccount(t, store)
			// chatID、buyerID、itemID 是 AI 历史作用域的合成标识。
			chatID, buyerID, itemID := "seller-mobile-chat", "buyer-1", "item-1"
			// original 是模拟卖家在手机端输入的人工文本，必须是普通文字而非卡密。
			original := "亲，已经为您备注好了"
			// err 保存写入卖家手机人工回复原文的数据库错误。
			if err := store.AIReply.AddSellerMobileConversation(ctx, cookieID, chatID, buyerID, itemID, "  "+original+"  "); err != nil {
				t.Fatalf("AddSellerMobileConversation err=%v", err)
			}
			// err 保存写入自动化固定安全摘要的数据库错误。
			if err := store.AIReply.AddAutomationConversationSummary(ctx, cookieID, chatID, buyerID, itemID); err != nil {
				t.Fatalf("AddAutomationConversationSummary err=%v", err)
			}
			// history 按写入顺序返回两条记录，供校验 role、intent 和 content。
			history, err := store.AIReply.ConversationHistory(ctx, cookieID, chatID, itemID, 10)
			if err != nil {
				t.Fatalf("ConversationHistory err=%v", err)
			}
			if len(history) != 2 {
				t.Fatalf("history len=%d want=2", len(history))
			}
			// manual 是卖家手机人工回复记录，必须保留去空白后的原文并带 seller_mobile_reply 标记。
			manual := history[0]
			if manual.Role != SellerOutgoingRole || manual.Intent != SellerMobileReplyIntent || manual.Content != original {
				t.Fatalf("人工回复记录=%+v", manual)
			}
			// summary 是自动化记录，内容必须是固定摘要且不得含任何原文片段。
			summary := history[1]
			if summary.Role != SellerOutgoingRole || summary.Intent != AutomationReplyIntent || summary.Content != AutomationReplySummary {
				t.Fatalf("自动化摘要记录=%+v", summary)
			}
		})
	}
}

// TestSellerMobileAIContextRequiresStore 验证未初始化的 AIReply 拒绝写入而不是 panic。
func TestSellerMobileAIContextRequiresStore(t *testing.T) {
	// ctx 是本次调用的同步上下文。
	ctx := context.Background()
	// nilReply 是未装配数据库句柄的仓储替身。
	var nilReply *AIReply
	// err 保存 nil 仓储写入人工回复时返回的校验错误。
	if err := nilReply.AddSellerMobileConversation(ctx, "c", "ch", "b", "i", "text"); err == nil {
		t.Fatal("nil AIReply AddSellerMobileConversation 期望错误")
	}
	// err 保存空仓储写入自动化摘要时返回的校验错误。
	if err := (&AIReply{}).AddAutomationConversationSummary(ctx, "c", "ch", "b", "i"); err == nil {
		t.Fatal("空 AIReply AddAutomationConversationSummary 期望错误")
	}
}
