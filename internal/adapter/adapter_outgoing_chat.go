package adapter

import (
	"context"
	"strings"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
)

// HandleOutgoingChatMessage 将成功的人工、自动化或跨端出站消息作为旁路观察落库；本方法不参与平台投递。
// 落库后按引擎给出的来源分类决定是否补充卖家侧 AI 上下文；AI 上下文失败只告警，不改变落库结果。
func (a *Adapter) HandleOutgoingChatMessage(ctx context.Context, message engine.OutgoingChatMessage) error {
	if a.chat == nil {
		return nil
	}
	// messageType 和 content 将新的富消息观察与历史文本字段兼容转换。
	messageType, content := strings.TrimSpace(message.MessageType), strings.TrimSpace(message.Content)
	if messageType == "" {
		messageType = "text"
	}
	if content == "" {
		content = message.Text
	}
	// stored、inserted、err 是出站消息状态收口或幂等新增的结果；inserted 为 false 表示同一键已被记录过。
	stored, inserted, err := a.chat.RecordOutgoingMessageSentObserved(ctx, db.ChatSession{CookieID: message.AccountID, ChatID: message.ChatID,
		BuyerID: message.BuyerID}, message.MessageKey, messageType, content, message.ObservedAt)
	if err != nil {
		return err
	}
	// 落库结果未返回有效记录时不尝试补充上下文，避免用空会话事实写入历史。
	if stored == nil {
		return nil
	}
	a.recordSellerSideContext(ctx, message, inserted)
	return nil
}

// recordSellerSideContext 按来源分类为一条已落库的出站消息补充卖家侧 AI 上下文。
// 只有三类来源会被处理：
//   - external 且来自回显观察且本次为新插入：视为卖家手机人工消息，写原文并按开关接管；
//   - automation 且来自本进程直接旁路：写固定安全摘要，不写原文；
//   - 其余（local、history_replay、未分类、重复回显）：不写入、不接管。
//
// 同一条本进程消息会被直接旁路和推送回显各观察一次；自动化摘要只在直接旁路那次写入，避免重复。
func (a *Adapter) recordSellerSideContext(ctx context.Context, message engine.OutgoingChatMessage, inserted bool) {
	switch message.Origin {
	case engine.OutgoingOriginExternal:
		if message.DirectObservation || !inserted {
			return
		}
		// err 保存写入卖家手机人工上下文或触发接管的错误。
		if err := a.RecordSellerMobileReply(ctx, chatapp.SellerMobileReply{
			AccountID: message.AccountID, ChatID: message.ChatID, BuyerID: message.BuyerID,
			Text: message.Text, MessageKey: message.MessageKey,
		}); err != nil {
			a.logSellerMobileContextFailure(message.AccountID, message.ChatID, err)
		}
	case engine.OutgoingOriginAutomation:
		if !message.DirectObservation {
			return
		}
		// err 保存写入自动化消息固定安全摘要的错误。
		if err := a.recordAutomationReplySummary(ctx, message.AccountID, message.ChatID); err != nil {
			a.logAutomationSummaryFailure(message.AccountID, message.ChatID, err)
		}
	default:
		// local、history_replay 和未分类来源已有独立历史路径或明确禁止写入，这里保持静默。
	}
}
