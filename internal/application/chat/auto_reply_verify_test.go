package chat

import (
	"context"
	"errors"
	"testing"
)

// TestSendVerifiedAutoReplyTextVerifyFailureHasNoSideEffects 验证卖家 AI 自动回复在 verify 失败时不建本地消息、不发平台、不触发人工暂停或人工上下文记录。
func TestSendVerifiedAutoReplyTextVerifyFailureHasNoSideEffects(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// repo、outgoing、sender 是发送用例的仓储、外发与平台发送替身。
	repo, outgoing, sender := newBuyerAssistantRepo("seller"), newBuyerAssistantOutgoing(), &sendSender{}
	// service 是卖家自动回复发送使用的聊天应用服务。
	service := buyerAssistantSendingService(repo, outgoing, sender)
	// verifyErr 是复核发现人工已接管时返回的哨兵错误。
	verifyErr := errors.New("manual takeover before send")
	// _, err 保存 verify 失败时的发送结果。
	_, err := service.SendVerifiedAutoReplyText(ctx, OutgoingInput{Session: repo.session, Text: "卖家 AI 回复"}, func(context.Context) error { return verifyErr })
	if !errors.Is(err, verifyErr) {
		t.Fatalf("应原样返回 verify 哨兵错误，实际 %v", err)
	}
	if len(sender.calls) != 0 || outgoing.message.MessageKey != "" || len(outgoing.statuses) != 0 || repo.manualPauseCalls != 0 || len(outgoing.manualRecords) != 0 {
		t.Fatalf("verify 失败不应产生任何副作用: sender=%d message=%+v statuses=%v pause=%d manual=%v", len(sender.calls), outgoing.message, outgoing.statuses, repo.manualPauseCalls, outgoing.manualRecords)
	}
}

// TestSendVerifiedAutoReplyTextSucceedsWithoutManualPause 验证 verify 为 nil 或通过时正常发送，且不触发人工暂停、不记录人工上下文。
func TestSendVerifiedAutoReplyTextSucceedsWithoutManualPause(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// repo、outgoing、sender 是发送用例的仓储、外发与平台发送替身。
	repo, outgoing, sender := newBuyerAssistantRepo("seller"), newBuyerAssistantOutgoing(), &sendSender{}
	// service 是卖家自动回复发送使用的聊天应用服务。
	service := buyerAssistantSendingService(repo, outgoing, sender)
	// message、err 保存 nil verify 时的发送结果。
	message, err := service.SendVerifiedAutoReplyText(ctx, OutgoingInput{Session: repo.session, Text: "第一条回复"}, nil)
	if err != nil || message == nil || message.Status != "sent" {
		t.Fatalf("nil verify 应正常发送: message=%+v err=%v", message, err)
	}
	// verifyCalled 记录非空 verify 是否在会话锁内被调用。
	verifyCalled := false
	// verifiedMessage、verifiedErr 保存 verify 通过时的发送结果。
	verifiedMessage, verifiedErr := service.SendVerifiedAutoReplyText(ctx, OutgoingInput{Session: repo.session, Text: "第二条回复"}, func(context.Context) error {
		verifyCalled = true
		return nil
	})
	if verifiedErr != nil || verifiedMessage == nil || verifiedMessage.Status != "sent" || !verifyCalled {
		t.Fatalf("verify 通过应正常发送: message=%+v err=%v called=%v", verifiedMessage, verifiedErr, verifyCalled)
	}
	if len(sender.calls) != 2 || repo.manualPauseCalls != 0 || len(outgoing.manualRecords) != 0 {
		t.Fatalf("AI 自动回复不应触发人工暂停或写入人工上下文: sender=%d pause=%d manual=%v", len(sender.calls), repo.manualPauseCalls, outgoing.manualRecords)
	}
}
