package adapter

import (
	"context"
	"errors"
	"fmt"
	"testing"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/engine"
)

// TestChatReplyDeliverySendVerifiedReplyGateAndErrorMapping 验证卖家 AI 复核发送保持原始错误语义、不触发买家助手风控映射。
func TestChatReplyDeliverySendVerifiedReplyGateAndErrorMapping(t *testing.T) {
	// ctx 是测试共用的取消边界。
	ctx := context.Background()
	// nilDelivery 是未装配服务的投递端口。
	nilDelivery := NewChatReplyDelivery(nil).(engine.VerifiedReplyDelivery)
	// _, nilErr 保存 nil 服务时的发送结果。
	// _, nilServiceErr 保存未装配聊天服务时复核发送返回的错误。
	_, nilServiceErr := nilDelivery.SendVerifiedReply(ctx, engine.ReplyMessage{AccountID: "cid", ChatID: "chat-1", Text: "你好"}, nil)
	if !errors.Is(nilServiceErr, chatapp.ErrUnavailable) {
		t.Fatalf("nil 服务应返回 ErrUnavailable，实际 %v", nilServiceErr)
	}

	// sentinelErr 是锁内复核返回的人工接管取消哨兵。
	sentinelErr := errors.New("reply gate closed by manual takeover")
	// outgoing、sender 是外发与平台发送替身。
	outgoing, sender := &adapterBuyerAssistantOutgoing{}, &adapterBuyerAssistantSender{}
	// service 是装配外发与发送器的聊天应用服务。
	service := chatapp.NewWithSending(nil, outgoing, adapterBuyerAssistantSenderProvider{sender: sender}, nil)
	// verified 是投递端口的卖家 AI 复核发送窄能力。
	verified := NewChatReplyDelivery(service).(engine.VerifiedReplyDelivery)
	// _, gateErr 保存复核失败时的发送结果。
	result, gateErr := verified.SendVerifiedReply(ctx, engine.ReplyMessage{AccountID: "cid", ChatID: "chat-1", ToUserID: "buyer-1", Text: "你好"}, func(context.Context) error { return sentinelErr })
	if !errors.Is(gateErr, sentinelErr) || result.TextSent || result.Uncertain {
		t.Fatalf("verify 哨兵必须原样返回且无发送结果: result=%+v err=%v", result, gateErr)
	}
	if outgoing.created != 0 || sender.sent != 0 {
		t.Fatalf("verify 失败不得建消息或发平台: created=%d sent=%d", outgoing.created, sender.sent)
	}

	// rejectedErr 是底层返回的发送拒绝错误；卖家 AI 路径不得映射为买家助手 ErrReplyRiskBlocked。
	rejectedErr := fmt.Errorf("%w: 403", chatapp.ErrSendRejected)
	// _, rejected 保存复核返回拒绝错误时的结果。
	_, rejected := verified.SendVerifiedReply(ctx, engine.ReplyMessage{AccountID: "cid", ChatID: "chat-1", ToUserID: "buyer-1", Text: "你好"}, func(context.Context) error { return rejectedErr })
	if !errors.Is(rejected, chatapp.ErrSendRejected) || errors.Is(rejected, engine.ErrReplyRiskBlocked) {
		t.Fatalf("发送拒绝必须保留原始错误且不映射买家助手风控哨兵: %v", rejected)
	}

	// uncertainErr 是结果不确定错误，调用方需据此标记隔离。
	uncertainErr := fmt.Errorf("%w: timeout", chatapp.ErrSendUncertain)
	// uncertainResult、uncertainSendErr 保存结果不确定场景下的返回值。
	uncertainResult, uncertainSendErr := verified.SendVerifiedReply(ctx, engine.ReplyMessage{AccountID: "cid", ChatID: "chat-1", ToUserID: "buyer-1", Text: "你好"}, func(context.Context) error { return uncertainErr })
	if !uncertainResult.Uncertain || uncertainResult.TextSent || !errors.Is(uncertainSendErr, chatapp.ErrSendUncertain) {
		t.Fatalf("结果不确定必须设置 Uncertain 且不设置 TextSent: result=%+v err=%v", uncertainResult, uncertainSendErr)
	}
	if outgoing.created != 0 || sender.sent != 0 {
		t.Fatalf("复核失败均不应触达平台: created=%d sent=%d", outgoing.created, sender.sent)
	}

	// sentResult、sentErr 保存复核通过后的真实平台发送结果。
	sentResult, sentErr := verified.SendVerifiedReply(ctx, engine.ReplyMessage{AccountID: "cid", ChatID: "chat-1", ToUserID: "buyer-1", Text: "正常回复"}, func(context.Context) error { return nil })
	if sentErr != nil || !sentResult.TextSent || sentResult.Uncertain || sender.sent != 1 || outgoing.created != 1 {
		t.Fatalf("复核通过应正常发送并确认 TextSent: result=%+v err=%v created=%d sent=%d", sentResult, sentErr, outgoing.created, sender.sent)
	}
}
