package db

import (
	"context"
	"errors"
	"strings"
)

// errAIReplyNotReady 表示 AIReply 或其底层数据库句柄尚未装配，无法写入会话历史。
var errAIReplyNotReady = errors.New("AI 会话历史存储未初始化")

// SellerMobileReplyIntent 是卖家在官方手机客户端发出的人工文字回复写入 ai_conversations 时使用的 intent 标记。
// 它与 manual_reply（Web 端人工回复）、chat/bargain（AI 自动回复配对写入）互斥，供后续按来源区分历史。
const SellerMobileReplyIntent = "seller_mobile_reply"

// AutomationReplyIntent 是本进程自动化出站消息的安全摘要写入 ai_conversations 时使用的 intent 标记。
// 该标记的行永远只含固定摘要，不含任何消息原文。
const AutomationReplyIntent = "automation_summary"

// AutomationReplySummary 是自动化出站消息写入 ai_conversations 时使用的固定安全摘要。
// 自动化发卡或发货模板的原文可能包含卡密等敏感内容，只能写入该不含任何原文片段的摘要。
const AutomationReplySummary = "[自动化消息已发送]"

// SellerOutgoingRole 是 ai_conversations 中承载卖家侧出站记录的 role 值；与 AI 自动回复一致使用 assistant，
// 保证 ConversationHistory 按 role 读取时仍把它们视为卖家侧发言。
const SellerOutgoingRole = "assistant"

// AddSellerMobileConversation 追加一条卖家在官方手机客户端发出的人工文字回复到 ai_conversations。
// ctx 控制持久化生命周期；cookieID 是账号标识；chatID 是平台会话标识；buyerID 是平台侧买家标识（不是本地用户主键）；
// itemID 是会话绑定的商品标识；content 是已确认非敏感的人工回复正文。返回数据库写入错误。
// 本方法不读取或写入任何凭证，也不判断消息来源；来源判定和角色保护由调用方在写入前完成。
func (a *AIReply) AddSellerMobileConversation(ctx context.Context, cookieID, chatID, buyerID, itemID, content string) error {
	if a == nil || a.DB == nil {
		return errAIReplyNotReady
	}
	// normalizedContent 去除首尾空白后作为历史正文；空内容由调用方提前拦截，此处不再重复判断。
	normalizedContent := strings.TrimSpace(content)
	return a.AddConversation(ctx, cookieID, chatID, buyerID, itemID, AIConversationMessage{
		Role: SellerOutgoingRole, Content: normalizedContent, Intent: SellerMobileReplyIntent,
	})
}

// AddAutomationConversationSummary 追加一条自动化出站消息的安全摘要到 ai_conversations。
// 本方法绝不接收或写入消息原文，固定写入 AutomationReplySummary，避免卡密、发货模板等敏感片段进入 AI 上下文。
// ctx 控制持久化生命周期；cookieID、chatID、buyerID、itemID 含义同 AddSellerMobileConversation。返回数据库写入错误。
func (a *AIReply) AddAutomationConversationSummary(ctx context.Context, cookieID, chatID, buyerID, itemID string) error {
	if a == nil || a.DB == nil {
		return errAIReplyNotReady
	}
	return a.AddConversation(ctx, cookieID, chatID, buyerID, itemID, AIConversationMessage{
		Role: SellerOutgoingRole, Content: AutomationReplySummary, Intent: AutomationReplyIntent,
	})
}
