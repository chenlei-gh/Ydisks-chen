package chat

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fakeProactiveRepo 实现主动开聊测试所需的最小归属查询仓储。
type fakeProactiveRepo struct {
	owned bool
}

// ListMessages 返回空消息列表。
func (f fakeProactiveRepo) ListMessages(context.Context, int64, string, string, int64, int) ([]Message, error) {
	return nil, nil
}

// ListSessions 返回空会话列表。
func (f fakeProactiveRepo) ListSessions(context.Context, int64, string, int) ([]Session, error) {
	return nil, nil
}

// ListSessionPage 返回空分页结果。
func (f fakeProactiveRepo) ListSessionPage(context.Context, int64, string, *SessionCursor, int) (SessionPage, error) {
	return SessionPage{}, nil
}

// DeleteEmptySessions 在测试中不做任何操作。
func (f fakeProactiveRepo) DeleteEmptySessions(context.Context, string) error { return nil }

// UpdateSessionIdentity 在测试中不做任何操作。
func (f fakeProactiveRepo) UpdateSessionIdentity(context.Context, string, string, string, string, string) error {
	return nil
}

// ExistsOwned 返回测试预设的账号归属状态。
func (f fakeProactiveRepo) ExistsOwned(context.Context, int64, string) (bool, error) {
	return f.owned, nil
}

// MarkRead 在测试中不做任何操作。
func (f fakeProactiveRepo) MarkRead(context.Context, int64, string, string) error { return nil }

// fakeProactiveOutgoing 记录创建与状态更新调用。
type fakeProactiveOutgoing struct {
	created     int
	aiContext   int
	statuses    []string
	lastSession Session
}

// CreateOutgoing 返回状态为 sending 的模拟消息。
func (f *fakeProactiveOutgoing) CreateOutgoing(_ context.Context, session Session, text string) (Message, error) {
	f.created++
	f.lastSession = session
	return Message{AccountID: session.AccountID, ChatID: session.ChatID, MessageKey: "msg-1", Content: text, Status: "sending"}, nil
}

// CreateOutgoingMedia 返回模拟媒体消息。
func (f *fakeProactiveOutgoing) CreateOutgoingMedia(_ context.Context, session Session, messageType, content string) (Message, error) {
	return Message{AccountID: session.AccountID, ChatID: session.ChatID, MessageKey: "msg-m", MessageType: messageType, Content: content, Status: "sending"}, nil
}

// SetOutgoingStatus 记录更新后的状态。
func (f *fakeProactiveOutgoing) SetOutgoingStatus(_ context.Context, accountID, key, status string) (Message, error) {
	f.statuses = append(f.statuses, status)
	return Message{AccountID: accountID, MessageKey: key, Status: status}, nil
}

// RecordManualAIContext 统计是否错误地污染了 AI 上下文。
func (f *fakeProactiveOutgoing) RecordManualAIContext(context.Context, Session, string) error {
	f.aiContext++
	return nil
}

// fakeProactiveSender 模拟在线账号发送器。
type fakeProactiveSender struct {
	err  error
	sent int
}

// SendText 记录发送调用并返回预设错误。
func (f *fakeProactiveSender) SendText(context.Context, string, string, string, string) error {
	f.sent++
	return f.err
}

// SendImage 返回 nil。
func (f *fakeProactiveSender) SendImage(context.Context, string, string, string, int64, int, int, string) error {
	return nil
}

// fakeProactiveSenderProvider 返回固定在线发送器。
type fakeProactiveSenderProvider struct {
	sender Sender
}

// Sender 返回测试发送器。
func (p fakeProactiveSenderProvider) Sender(string) (Sender, bool) {
	return p.sender, p.sender != nil
}

// fakeSellerReader 模拟按需读取商品卖家 ID。
type fakeSellerReader struct {
	sellerID string
	err      error
	calls    int
}

// FetchSellerID 计数并返回预设卖家 ID 或错误。
func (f *fakeSellerReader) FetchSellerID(context.Context, string, string) (string, error) {
	f.calls++
	return f.sellerID, f.err
}

// fakeExistingFinder 模拟本地已有会话查重。
type fakeExistingFinder struct {
	session Session
	found   bool
}

// FindExistingSessionByPeerAndItem 返回预设会话命中结果。
func (f fakeExistingFinder) FindExistingSessionByPeerAndItem(context.Context, int64, string, string, string) (Session, bool, error) {
	if !f.found {
		return Session{}, false, ErrProactiveRecordNotFound
	}
	return f.session, true, nil
}

// fakeSessionCreator 模拟新建闲鱼会话端口。
type fakeSessionCreator struct {
	chatID string
	err    error
	calls  int
}

// CreateSession 计数并返回预设会话 ID 或错误。
func (f *fakeSessionCreator) CreateSession(context.Context, string, string, string) (string, error) {
	f.calls++
	return f.chatID, f.err
}

// fakeSelfUserReader 模拟读取当前执行账号自身非敏感平台用户 ID。
type fakeSelfUserReader struct {
	userID string
	err    error
}

// ReadSelfPlatformUserID 返回预设的账号自身平台用户 ID 或错误。
func (f fakeSelfUserReader) ReadSelfPlatformUserID(context.Context, string) (string, error) {
	return f.userID, f.err
}

// fakeProactiveStore 模拟内存中的主动开聊持久化仓储。
type fakeProactiveStore struct {
	records       map[string]ProactiveOutreachRecord
	reserves      int
	checkQuotaErr error
	// updateErr 模拟预留后无法写入阻断状态的数据库故障。
	updateErr  error
	riskBlocks []ProactiveOutreachRiskBlockInput
	last       ProactiveOutreachRecord
}

// CheckQuota 模拟调用平台前的前置风控熔断与频控只读检查。
func (s *fakeProactiveStore) CheckQuota(context.Context, string, int64) error {
	return s.checkQuotaErr
}

// RecordRiskBlock 模拟前置阶段命中风控时立刻落库 blocked_risk 记录。
func (s *fakeProactiveStore) RecordRiskBlock(_ context.Context, input ProactiveOutreachRiskBlockInput) (ProactiveOutreachRecord, error) {
	s.riskBlocks = append(s.riskBlocks, input)
	// rec 是模拟持久化的风控熔断记录。
	rec := ProactiveOutreachRecord{
		ID: int64(len(s.records) + 1), UserID: input.UserID, AccountID: input.AccountID,
		ItemID: input.ItemID, SellerID: normalizeGoofishID(input.SellerID),
		RequestKey: input.RequestKey, Status: ProactiveStatusBlockedRisk,
		ErrorKind: input.ErrorKind, CreatedAtUnix: input.NowUnix, UpdatedAtUnix: input.NowUnix,
	}
	s.records[input.RequestKey] = rec
	s.last = rec
	return rec, nil
}

// GetByRequestKey 按幂等键读取记录。
func (s *fakeProactiveStore) GetByRequestKey(_ context.Context, _ int64, key string) (ProactiveOutreachRecord, error) {
	// rec、ok 是内存记录查找结果。
	rec, ok := s.records[key]
	if !ok {
		return ProactiveOutreachRecord{}, ErrProactiveRecordNotFound
	}
	return rec, nil
}

// Reserve 模拟原子预留。
func (s *fakeProactiveStore) Reserve(_ context.Context, input ProactiveOutreachReserveInput) (ProactiveOutreachRecord, bool, error) {
	s.reserves++
	// rec、ok 保存按幂等键查找既有模拟记录的结果。
	if rec, ok := s.records[input.RequestKey]; ok {
		return rec, true, nil
	}
	// rec 是新建的 reserved 占位记录。
	rec := ProactiveOutreachRecord{
		ID: int64(s.reserves), UserID: input.UserID, AccountID: input.AccountID,
		ItemID: input.ItemID, SellerID: input.SellerID, RequestKey: input.RequestKey,
		Status: ProactiveStatusReserved, CreatedAtUnix: input.NowUnix, UpdatedAtUnix: input.NowUnix,
	}
	s.records[input.RequestKey] = rec
	s.last = rec
	return rec, false, nil
}

// UpdateStatus 更新模拟记录状态。
func (s *fakeProactiveStore) UpdateStatus(_ context.Context, id int64, status, chatID, messageKey, errorKind string, nowUnix int64) error {
	if s.updateErr != nil {
		return s.updateErr
	}
	for key /* rec 是当前遍历的记录。 */, rec := range s.records {
		if rec.ID == id {
			rec.Status = status
			if chatID != "" {
				rec.ChatID = chatID
			}
			if messageKey != "" {
				rec.MessageKey = messageKey
			}
			rec.ErrorKind = errorKind
			rec.UpdatedAtUnix = nowUnix
			s.records[key] = rec
			s.last = rec
		}
	}
	return nil
}

// TestStartProactiveChatNoCreatorSkipsQuota 验证未命中已有会话且无 SessionCreator 时返回 503 且不占配额。
func TestStartProactiveChatNoCreatorSkipsQuota(t *testing.T) {
	// store 是本用例使用的模拟持久化仓储。
	store := &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}}
	// seller 是模拟按需商品详情读取器。
	seller := &fakeSellerReader{sellerID: "seller-1"}
	// outgoing 是模拟本地外发消息仓储。
	outgoing := &fakeProactiveOutgoing{}
	// sender 是模拟平台消息发送器。
	sender := &fakeProactiveSender{}
	// service 挂载空 SessionCreator。
	service := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, outgoing, fakeProactiveSenderProvider{sender: sender}, nil),
		ProactiveChatConfig{
			Store: store, SellerReader: seller, ExistingSessions: fakeExistingFinder{}, SessionCreator: nil,
			Now: func() time.Time { return time.Unix(1700000000, 0) },
		},
	)
	// err 是主动开聊返回的预期不可用错误。
	_, err := service.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-1", RequestKey: "req-1", Text: "您好，请问还在吗",
	})
	if !errors.Is(err, ErrSessionCreatorUnavailable) {
		t.Fatalf("期望 ErrSessionCreatorUnavailable，实际: %v", err)
	}
	if store.reserves != 0 || sender.sent != 0 || seller.calls != 1 {
		t.Fatalf("不应占用配额或发信: reserves=%d sent=%d sellerCalls=%d", store.reserves, sender.sent, seller.calls)
	}
}

// TestStartProactiveChatReusesExistingAndSkipsAIContext 验证命中本地会话时复用发信且不污染 AI 上下文。
func TestStartProactiveChatReusesExistingAndSkipsAIContext(t *testing.T) {
	// store 是本用例使用的模拟持久化仓储。
	store := &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}}
	// seller 是模拟按需商品详情读取器。
	seller := &fakeSellerReader{sellerID: "seller-1"}
	// outgoing 是模拟本地外发消息仓储。
	outgoing := &fakeProactiveOutgoing{}
	// sender 是模拟平台消息发送器。
	sender := &fakeProactiveSender{}
	// service 装配本地已有会话复用，无 SessionCreator。
	service := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, outgoing, fakeProactiveSenderProvider{sender: sender}, nil),
		ProactiveChatConfig{
			Store: store, SellerReader: seller,
			ExistingSessions: fakeExistingFinder{found: true, session: Session{AccountID: "acc-1", ChatID: "cid-existing", PeerUserID: "seller-1", ItemID: "item-1"}},
			SessionCreator:   nil,
			Now:              func() time.Time { return time.Unix(1700000000, 0) },
		},
	)
	// result、err 是首次复用发送结果。
	result, err := service.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-1", RequestKey: "req-reuse", Text: "你好",
	})
	if err != nil || !result.Reused || result.Record.Status != ProactiveStatusReused || result.Record.ChatID != "cid-existing" {
		t.Fatalf("期望复用已有会话发送成功: result=%+v err=%v", result, err)
	}
	if outgoing.aiContext != 0 {
		t.Fatalf("主动开聊不得写入买家自动回复 AI 上下文: %d", outgoing.aiContext)
	}
	// replay、replayErr 验证相同幂等键直接回放，不再次读商品或发信。
	replay, replayErr := service.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-1", RequestKey: "req-reuse", Text: "你好",
	})
	if replayErr != nil || !replay.IdempotentReplay || seller.calls != 1 || sender.sent != 1 {
		t.Fatalf("幂等回放异常: replay=%+v err=%v sellerCalls=%d sent=%d", replay, replayErr, seller.calls, sender.sent)
	}
}

// TestStartProactiveChatCreatorRiskAndUncertain 验证建会风控熔断与发信不确定状态落库。
func TestStartProactiveChatCreatorRiskAndUncertain(t *testing.T) {
	// store 是风控与不确定状态测试共用的模拟仓储。
	store := &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}}
	// creator 是模拟返回风控拦截的会话创建器。
	creator := &fakeSessionCreator{err: &ProactiveBlock{Kind: "session_expired", Seconds: 86400}}
	// block 对应建会触发的首次阻断，不能等下一次请求才返回期限。
	var block *ProactiveBlock
	// outgoing 是模拟本地外发消息仓储。
	outgoing := &fakeProactiveOutgoing{}
	// sender 是模拟平台消息发送器。
	sender := &fakeProactiveSender{}
	// riskService 测试建会遇风控触发熔断。
	riskService := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, outgoing, fakeProactiveSenderProvider{sender: sender}, nil),
		ProactiveChatConfig{
			Store: store, ExistingSessions: fakeExistingFinder{}, SessionCreator: creator,
			Now: func() time.Time { return time.Unix(1700000000, 0) },
		},
	)
	// err 保存建会触发风控时的返回错误。
	if _, err := riskService.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-1", SellerID: "seller-1", RequestKey: "req-risk", Text: "你好",
	}); !errors.Is(err, ErrProactiveRiskBlocked) || store.last.Status != ProactiveStatusBlockedRisk || !errors.As(err, &block) || block.Seconds != 86400 || store.last.ErrorKind != "session_expired" {
		t.Fatalf("期望风控熔断落库: err=%v status=%s", err, store.last.Status)
	}
	// uncertainSender 模拟发信结果不确定。
	uncertainSender := &fakeProactiveSender{err: ErrSendUncertain}
	// okCreator 返回新建会话标识。
	okCreator := &fakeSessionCreator{chatID: "cid-new"}
	// uncertainService 测试发信不确定状态收口。
	uncertainService := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, outgoing, fakeProactiveSenderProvider{sender: uncertainSender}, nil),
		ProactiveChatConfig{
			Store: store, ExistingSessions: fakeExistingFinder{}, SessionCreator: okCreator,
			Now: func() time.Time { return time.Unix(1700000100, 0) },
		},
	)
	// err 保存发信结果不确定时的返回错误。
	if _, err := uncertainService.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-2", SellerID: "seller-2", RequestKey: "req-uncertain", Text: "你好",
	}); !errors.Is(err, ErrSendUncertain) || store.last.Status != ProactiveStatusUncertain {
		t.Fatalf("期望 uncertain 落库: err=%v status=%s", err, store.last.Status)
	}
}

// TestStartProactiveChatPrecheckSkipsSellerLookupAndPersistsRisk 验证熔断/限流前置跳过详情请求且详情风控立刻落库熔断。
func TestStartProactiveChatPrecheckSkipsSellerLookupAndPersistsRisk(t *testing.T) {
	// limitedStore 预设前置预检命中限流。
	limitedStore := &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}, checkQuotaErr: ErrProactiveRateLimited}
	// seller 是统计调用次数的模拟详情读取器。
	seller := &fakeSellerReader{sellerID: "seller-1"}
	// limitedSvc 是已装配模拟仓储与读取器的主动开聊服务。
	limitedSvc := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, &fakeProactiveOutgoing{}, fakeProactiveSenderProvider{sender: &fakeProactiveSender{}}, nil),
		ProactiveChatConfig{
			Store: limitedStore, SellerReader: seller, ExistingSessions: fakeExistingFinder{},
			Now: func() time.Time { return time.Unix(1700000000, 0) },
		},
	)
	// limitedErr 保存命中前置限流预检时的预期返回错误。
	if _, limitedErr := limitedSvc.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-1", RequestKey: "req-limited", Text: "你好",
	}); !errors.Is(limitedErr, ErrProactiveRateLimited) || seller.calls != 0 {
		t.Fatalf("命中限流时应跳过详情请求: err=%v sellerCalls=%d", limitedErr, seller.calls)
	}

	// supplied 模拟已提供目标的请求，账号阻断必须优先于详情与会话操作。
	supplied := StartProactiveChatInput{UserID: 1, AccountID: "acc-1", ItemID: "item-1", SellerID: "seller-1", RequestKey: "req-supplied", Text: "你好"}
	limitedStore.checkQuotaErr = &ProactiveBlock{Kind: "session_expired", Seconds: 42}
	// blockedErr 应完整保留预检倒计时。
	if _, blockedErr := limitedSvc.StartProactiveChat(context.Background(), supplied); blockedErr != limitedStore.checkQuotaErr || seller.calls != 0 {
		t.Fatal("传入卖家时未保留账号阻断")
	}
	limitedStore.checkQuotaErr = nil
	// nextErr 应到达未装配会话端口分支，不能重新查询详情。
	if _, nextErr := limitedSvc.StartProactiveChat(context.Background(), supplied); !errors.Is(nextErr, ErrSessionCreatorUnavailable) || seller.calls != 0 {
		t.Fatal("提供卖家后不应调用详情")
	}
	seller.err = &ProactiveBlock{Kind: "detail_busy", Seconds: 300}
	supplied.SellerID = ""
	// busyErr 对应单次详情拥堵，不应预留发信配额。
	if _, busyErr := limitedSvc.StartProactiveChat(context.Background(), supplied); !errors.Is(busyErr, ErrProactiveRateLimited) || limitedStore.last.ErrorKind != "detail_busy" || seller.calls != 1 || limitedStore.reserves != 0 {
		t.Fatal("详情拥堵应持久化短冷却并停止")
	}
	limitedStore.checkQuotaErr = &ProactiveBlock{Kind: "detail_busy", Seconds: 21}
	// replayErr 应按当前时间返回阻断，不重复读取详情或返回成功。
	if _, replayErr := limitedSvc.StartProactiveChat(context.Background(), supplied); replayErr != limitedStore.checkQuotaErr || seller.calls != 1 {
		t.Fatal("阻断键重放未返回当前阻断")
	}
	limitedStore.checkQuotaErr = nil
	// expiredErr 防止已过期的阻断键被复用或伪报成功。
	if _, expiredErr := limitedSvc.StartProactiveChat(context.Background(), supplied); !errors.Is(expiredErr, ErrProactiveDuplicate) {
		t.Fatal("历史失败记录不应作为成功回放")
	}
	// riskStore 记录详情触发风控时的落库调用。
	riskStore := &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}}
	// riskSeller 模拟详情接口触发风控。
	riskSeller := &fakeSellerReader{err: ErrProactiveRiskBlocked}
	// riskSvc 执行详情风控用例。
	riskSvc := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, &fakeProactiveOutgoing{}, fakeProactiveSenderProvider{sender: &fakeProactiveSender{}}, nil),
		ProactiveChatConfig{
			Store: riskStore, SellerReader: riskSeller, ExistingSessions: fakeExistingFinder{},
			Now: func() time.Time { return time.Unix(1700000000, 0) },
		},
	)
	// detailRiskErr 保存商品详情接口命中风控时返回的风控熔断错误。
	if _, detailRiskErr := riskSvc.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-1", RequestKey: "req-detail-risk", Text: "你好",
	}); !errors.Is(detailRiskErr, ErrProactiveRiskBlocked) {
		t.Fatalf("期望返回 ErrProactiveRiskBlocked，实际: %v", detailRiskErr)
	}
	if len(riskStore.riskBlocks) != 1 || riskStore.last.Status != ProactiveStatusBlockedRisk {
		t.Fatalf("详情风控应立即写入 blocked_risk: blocks=%+v last=%+v", riskStore.riskBlocks, riskStore.last)
	}
}

// TestStartProactiveChatSelfGuardRoleAndNormalization 验证防自聊、复用角色校验、新建 buyer/manual 与 @goofish 归一化。
func TestStartProactiveChatSelfGuardRoleAndNormalization(t *testing.T) {
	// store 是本用例共享模拟仓储。
	store := &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}}
	// outgoing 记录新建会话字段。
	outgoing := &fakeProactiveOutgoing{}
	// sender 模拟发信成功。
	sender := &fakeProactiveSender{}
	// creator 返回带 @goofish 后缀的新建会话 ID。
	creator := &fakeSessionCreator{chatID: "cid-new-1@goofish"}
	// selfSvc 装配自身平台用户 ID 读取器，用于禁止联系自己。
	selfSvc := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, outgoing, fakeProactiveSenderProvider{sender: sender}, nil),
		ProactiveChatConfig{
			Store: store, SelfUserReader: fakeSelfUserReader{userID: "self-9@goofish"},
			ExistingSessions: fakeExistingFinder{}, SessionCreator: creator,
			Now: func() time.Time { return time.Unix(1700000000, 0) },
		},
	)
	// selfErr 保存尝试向自己发起主动开聊时的预期参数拒绝错误。
	if _, selfErr := selfSvc.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-self", SellerID: "self-9", RequestKey: "req-self", Text: "你好",
	}); !errors.Is(selfErr, ErrProactiveInvalid) || creator.calls != 0 || store.reserves != 0 {
		t.Fatalf("联系自己应直接拒绝且不建会/不占配额: err=%v creator=%d reserves=%d", selfErr, creator.calls, store.reserves)
	}

	// sellerRoleSvc 验证复用会话拒绝 account_role=seller 的会话。
	sellerRoleSvc := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, outgoing, fakeProactiveSenderProvider{sender: sender}, nil),
		ProactiveChatConfig{
			Store: store, SelfUserReader: fakeSelfUserReader{userID: "self-9"},
			ExistingSessions: fakeExistingFinder{found: true, session: Session{AccountID: "acc-1", ChatID: "cid-seller", PeerUserID: "seller-77", AccountRole: "seller", ItemID: "item-77"}},
			SessionCreator:   nil,
			Now:              func() time.Time { return time.Unix(1700000000, 0) },
		},
	)
	// roleRejectErr 保存拒绝复用 seller 角色会话后的预期无 SessionCreator 错误。
	if _, roleRejectErr := sellerRoleSvc.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-77", SellerID: "seller-77", RequestKey: "req-role-reject", Text: "你好",
	}); !errors.Is(roleRejectErr, ErrSessionCreatorUnavailable) {
		t.Fatalf("不应复用 seller 角色会话: err=%v", roleRejectErr)
	}

	// newRes、newErr 验证新建会话持久化 buyer/manual 与归一化 ID。
	newRes, newErr := selfSvc.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-buy", SellerID: "seller-88@goofish", RequestKey: "req-new", Text: "你好",
	})
	if newErr != nil || newRes.Record.ChatID != "cid-new-1" || newRes.Record.SellerID != "seller-88" {
		t.Fatalf("新建会话应归一化 @goofish 并成功: res=%+v err=%v", newRes, newErr)
	}
	if outgoing.lastSession.AccountRole != "buyer" || outgoing.lastSession.AutoReplyMode != "manual" ||
		outgoing.lastSession.BuyerUserID != "self-9" || outgoing.lastSession.SellerUserID != "seller-88" ||
		outgoing.lastSession.RoleItemID != "item-buy" || outgoing.lastSession.RoleSource != "proactive_outreach" {
		t.Fatalf("新建会话应显式写入 buyer 与 manual 模式: session=%+v", outgoing.lastSession)
	}
}

// TestStartProactiveChatSendRejectedAndRiskKeepChatID 验证发信被拒计为 platform_rejected、风控落库 blocked_risk 且均保留 ChatID。
func TestStartProactiveChatSendRejectedAndRiskKeepChatID(t *testing.T) {
	// store 是本用例模拟仓储。
	store := &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}}
	// rejectedSvc 模拟平台明确拒绝（非风控 400）。
	rejectedSvc := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, &fakeProactiveOutgoing{}, fakeProactiveSenderProvider{sender: &fakeProactiveSender{err: ErrSendRejected}}, nil),
		ProactiveChatConfig{
			Store: store, ExistingSessions: fakeExistingFinder{}, SessionCreator: &fakeSessionCreator{chatID: "cid-rej-keep"},
			Now: func() time.Time { return time.Unix(1700000000, 0) },
		},
	)
	// rejRes、rejErr 是发信被拒后的返回结果。
	rejRes, rejErr := rejectedSvc.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-rej", SellerID: "seller-rej", RequestKey: "req-rej", Text: "你好",
	})
	if !errors.Is(rejErr, ErrSendRejected) || rejRes.Record.ChatID != "cid-rej-keep" ||
		store.last.Status != ProactiveStatusFailed || store.last.ErrorKind != ProactiveErrorPlatformRejected {
		t.Fatalf("平台拒绝应落库 failed/platform_rejected 并保留 ChatID: res=%+v last=%+v err=%v", rejRes, store.last, rejErr)
	}

	// riskSvc 模拟发信阶段命中风控（如 403/429）。
	riskSvc := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, &fakeProactiveOutgoing{}, fakeProactiveSenderProvider{sender: &fakeProactiveSender{err: errors.Join(ErrSendRejected, ErrProactiveRiskBlocked)}}, nil),
		ProactiveChatConfig{
			Store: store, ExistingSessions: fakeExistingFinder{}, SessionCreator: &fakeSessionCreator{chatID: "cid-risk-keep"},
			Now: func() time.Time { return time.Unix(1700000100, 0) },
		},
	)
	// riskRes、riskErr 是发信风控后的返回结果。
	riskRes, riskErr := riskSvc.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-risk", SellerID: "seller-risk", RequestKey: "req-send-risk", Text: "你好",
	})
	// block 校验首次发信被拒时的结构化原因和冷却时间。
	var block *ProactiveBlock
	if !errors.As(riskErr, &block) || block.Seconds != 86400 || block.Kind != "risk_blocked" ||
		!errors.Is(riskErr, ErrProactiveRiskBlocked) || riskRes.Record.ChatID != "cid-risk-keep" ||
		store.last.Status != ProactiveStatusBlockedRisk {
		t.Fatalf("发信风控应落库 blocked_risk 并保留 ChatID: res=%+v last=%+v err=%v", riskRes, store.last, riskErr)
	}
	store.updateErr = errors.New("模拟写入失败")
	// failed、saveErr 验证写入失败不能误报阻断已生效，也不能丢失会话。
	failed, saveErr := riskSvc.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-save", SellerID: "seller-save", RequestKey: "req-save", Text: "测试",
	})
	if !errors.Is(saveErr, ErrProactiveUnavailable) || failed.Record.ChatID != "cid-risk-keep" || failed.Record.Status == ProactiveStatusBlockedRisk {
		t.Fatal("阻断写入失败未正确反馈")
	}
}

// proactiveMarkerRepo 在主动开聊归属仓储基础上实现买家角色持久化端口，记录标记入参或返回预设错误。
type proactiveMarkerRepo struct {
	// fakeProactiveRepo 提供账号归属与基础会话仓储能力。
	*fakeProactiveRepo
	// marked 按调用顺序保存角色标记收到的会话。
	marked []Session
	// markErr 是角色标记需要返回的错误。
	markErr error
}

// MarkProactiveBuyerSession 记录待持久化的会话角色字段并返回预设错误。
func (r *proactiveMarkerRepo) MarkProactiveBuyerSession(_ context.Context, session Session) error {
	r.marked = append(r.marked, session)
	return r.markErr
}

// newProactiveMarkerService 构造带角色标记仓储、内存主动开聊仓储与在线发送器的聊天应用服务。
func newProactiveMarkerService(repo *proactiveMarkerRepo, store *fakeProactiveStore, outgoing *fakeProactiveOutgoing, sender *fakeProactiveSender, cfg ProactiveChatConfig) *Service {
	cfg.Store = store
	return WithProactiveChat(
		NewWithSending(repo, outgoing, fakeProactiveSenderProvider{sender: sender}, nil),
		cfg,
	)
}

// assertProactiveMarkerSession 断言角色标记与外发仓储收到的会话均为 buyer/manual/proactive_outreach 且身份字段一致。
func assertProactiveMarkerSession(t *testing.T, session Session, stage string) {
	t.Helper()
	if session.AccountRole != "buyer" || session.AutoReplyMode != "manual" || session.RoleSource != "proactive_outreach" {
		t.Fatalf("%s 角色字段错误: role=%q mode=%q source=%q", stage, session.AccountRole, session.AutoReplyMode, session.RoleSource)
	}
	if session.RoleItemID != "item-1" || session.SellerUserID != "seller-9" || session.PeerUserID != "seller-9" || session.BuyerUserID != "10001" {
		t.Fatalf("%s 身份字段错误: roleItem=%q seller=%q peer=%q buyer=%q", stage, session.RoleItemID, session.SellerUserID, session.PeerUserID, session.BuyerUserID)
	}
}

// TestStartProactiveChatMarksExistingSessionAsBuyerManual 验证复用已有 unknown/auto 会话时先持久化买家角色与人工模式再发信。
func TestStartProactiveChatMarksExistingSessionAsBuyerManual(t *testing.T) {
	// repo 是带角色标记能力的归属仓储替身。
	repo := &proactiveMarkerRepo{fakeProactiveRepo: &fakeProactiveRepo{owned: true}}
	// store、outgoing、sender 是内存主动开聊仓储、外发仓储与平台发送器替身。
	store, outgoing, sender := &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}}, &fakeProactiveOutgoing{}, &fakeProactiveSender{}
	// service 复用本地已有会话并提供账号自身平台用户 ID。
	service := newProactiveMarkerService(repo, store, outgoing, sender, ProactiveChatConfig{
		SellerReader:     &fakeSellerReader{sellerID: "seller-9"},
		SelfUserReader:   fakeSelfUserReader{userID: "10001"},
		ExistingSessions: fakeExistingFinder{found: true, session: Session{AccountID: "acc-1", ChatID: "cid-existing", PeerUserID: "seller-9", ItemID: "item-1", AccountRole: "unknown", AutoReplyMode: "auto"}},
		Now:              func() time.Time { return time.Unix(1700000000, 0) },
	})
	// result、err 保存复用已有会话的主动开聊结果。
	result, err := service.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-1", RequestKey: "req-mark-existing", Text: "你好，请问还在吗",
	})
	if err != nil || !result.Reused || result.Record.Status != ProactiveStatusReused {
		t.Fatalf("复用已有会话应成功: result=%+v err=%v", result, err)
	}
	if len(repo.marked) != 1 {
		t.Fatalf("应恰好标记一次买家角色，实际 %d", len(repo.marked))
	}
	assertProactiveMarkerSession(t, repo.marked[0], "已有会话标记")
	if outgoing.created != 1 || sender.sent != 1 {
		t.Fatalf("标记后应发送一条消息: created=%d sent=%d", outgoing.created, sender.sent)
	}
	assertProactiveMarkerSession(t, outgoing.lastSession, "外发仓储收到的会话")
	if outgoing.aiContext != 0 {
		t.Fatalf("主动开聊不得写入 AI 上下文: %d", outgoing.aiContext)
	}
}

// TestStartProactiveChatMarksCreatedSessionWithoutGoofishSuffix 验证新建会话路径下去掉平台后缀后再标记角色并发信。
func TestStartProactiveChatMarksCreatedSessionWithoutGoofishSuffix(t *testing.T) {
	// repo 是带角色标记能力的归属仓储替身。
	repo := &proactiveMarkerRepo{fakeProactiveRepo: &fakeProactiveRepo{owned: true}}
	// store、outgoing、sender 是内存主动开聊仓储、外发仓储与平台发送器替身。
	store, outgoing, sender := &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}}, &fakeProactiveOutgoing{}, &fakeProactiveSender{}
	// service 不命中已有会话，由 SessionCreator 返回带平台后缀的新会话标识。
	service := newProactiveMarkerService(repo, store, outgoing, sender, ProactiveChatConfig{
		SellerReader:     &fakeSellerReader{sellerID: "seller-9"},
		SelfUserReader:   fakeSelfUserReader{userID: "10001@goofish"},
		ExistingSessions: fakeExistingFinder{},
		SessionCreator:   &fakeSessionCreator{chatID: "chat-123@goofish"},
		Now:              func() time.Time { return time.Unix(1700000000, 0) },
	})
	// result、err 保存新建会话的主动开聊结果。
	result, err := service.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-1", RequestKey: "req-mark-created", Text: "你好",
	})
	if err != nil || result.Reused || result.Record.Status != ProactiveStatusSent || result.Record.ChatID != "chat-123" {
		t.Fatalf("新建会话应成功且记录去掉后缀: result=%+v err=%v", result, err)
	}
	if len(repo.marked) != 1 || repo.marked[0].ChatID != "chat-123" {
		t.Fatalf("标记会话应去掉 @goofish 后缀: marked=%+v", repo.marked)
	}
	assertProactiveMarkerSession(t, repo.marked[0], "新建会话标记")
	if outgoing.created != 1 || outgoing.lastSession.ChatID != "chat-123" {
		t.Fatalf("外发会话应去掉后缀: created=%d session=%+v", outgoing.created, outgoing.lastSession)
	}
	assertProactiveMarkerSession(t, outgoing.lastSession, "新建会话外发")
}

// TestStartProactiveChatMarkerFailureSkipsSendAndPersistsFailed 验证角色标记失败时不发信、不建外发消息并回写 session_role_save_failed 终态。
func TestStartProactiveChatMarkerFailureSkipsSendAndPersistsFailed(t *testing.T) {
	// markErr 是角色标记失败原因。
	markErr := errors.New("role write failed")
	// repo 是角色标记失败的归属仓储替身。
	repo := &proactiveMarkerRepo{fakeProactiveRepo: &fakeProactiveRepo{owned: true}, markErr: markErr}
	// store、outgoing、sender 是内存主动开聊仓储、外发仓储与平台发送器替身。
	store, outgoing, sender := &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}}, &fakeProactiveOutgoing{}, &fakeProactiveSender{}
	// service 复用本地已有会话，使标记失败发生在建会之后、发信之前。
	service := newProactiveMarkerService(repo, store, outgoing, sender, ProactiveChatConfig{
		SellerReader:     &fakeSellerReader{sellerID: "seller-9"},
		SelfUserReader:   fakeSelfUserReader{userID: "10001"},
		ExistingSessions: fakeExistingFinder{found: true, session: Session{AccountID: "acc-1", ChatID: "cid-mark-fail", PeerUserID: "seller-9", ItemID: "item-1"}},
		Now:              func() time.Time { return time.Unix(1700000000, 0) },
	})
	// result、err 保存角色标记失败时的主动开聊结果。
	result, err := service.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-1", RequestKey: "req-mark-fail", Text: "你好",
	})
	if !errors.Is(err, ErrSessionUnavailable) {
		t.Fatalf("标记失败应返回 ErrSessionUnavailable，实际 %v", err)
	}
	if len(repo.marked) != 1 || outgoing.created != 0 || sender.sent != 0 || len(outgoing.statuses) != 0 {
		t.Fatalf("标记失败不得建外发消息或发信: marked=%d created=%d sent=%d statuses=%v", len(repo.marked), outgoing.created, sender.sent, outgoing.statuses)
	}
	if result.Record.Status != ProactiveStatusFailed || result.Record.ErrorKind != "session_role_save_failed" || result.Record.ChatID != "cid-mark-fail" {
		t.Fatalf("返回记录终态错误: %+v", result.Record)
	}
	if store.last.Status != ProactiveStatusFailed || store.last.ErrorKind != "session_role_save_failed" || store.last.ChatID != "cid-mark-fail" {
		t.Fatalf("持久化记录终态错误: %+v", store.last)
	}
}

// fakeSellerPageReader 模拟详情接口短暂限流时的浏览器商品页卖家读取器。
type fakeSellerPageReader struct {
	// sellerID 是预设解析得到的卖家标识。
	sellerID string
	// err 是预设的浏览器解析错误。
	err error
	// calls 统计浏览器回退被调用的次数。
	calls int
}

// ReadSellerIDFromItemPage 计数并返回预设卖家标识或错误。
func (f *fakeSellerPageReader) ReadSellerIDFromItemPage(context.Context, string, string) (string, error) {
	f.calls++
	return f.sellerID, f.err
}

// fakeProactiveBlockClearerStore 在 fakeProactiveStore 上实现管理员解除熔断接口。
type fakeProactiveBlockClearerStore struct {
	// fakeProactiveStore 提供常规主动开聊仓储能力。
	*fakeProactiveStore
	// clearedCount 是预设解除条数。
	clearedCount int64
	// clearErr 是预设解除错误。
	clearErr error
	// lastClearedAccount 记录最后一次解除熔断的账号标识。
	lastClearedAccount string
	// auditOperatorID 记录最后一次审计写入的操作者 ID。
	auditOperatorID int64
	// auditAccountID 记录最后一次审计写入的目标账号标识。
	auditAccountID string
	// auditClearedCount 记录最后一次审计写入的解除条数。
	auditClearedCount int64
	// auditNowUnix 记录最后一次审计写入的 Unix 秒时间戳。
	auditNowUnix int64
	// auditItems 保存预设返回的审计记录列表。
	auditItems []ProactiveRiskBlockAuditRecord
	// auditListErr 保存预设返回的审计查询错误。
	auditListErr error
	// lastAuditAccount 记录最后一次审计查询的账号标识。
	lastAuditAccount string
	// lastAuditLimit 记录最后一次审计查询的条数上限。
	lastAuditLimit int
}

// ClearRiskBlock 记录账号标识并返回预设结果。
func (s *fakeProactiveBlockClearerStore) ClearRiskBlock(_ context.Context, accountID string, _ int64) (int64, error) {
	s.lastClearedAccount = accountID
	return s.clearedCount, s.clearErr
}

// AppendRiskBlockResetAudit 记录审计字段，用于断言服务层转发参数。
func (s *fakeProactiveBlockClearerStore) AppendRiskBlockResetAudit(_ context.Context, operatorUserID int64, accountID string, clearedCount, nowUnix int64) error {
	s.auditOperatorID = operatorUserID
	s.auditAccountID = accountID
	s.auditClearedCount = clearedCount
	s.auditNowUnix = nowUnix
	return nil
}

// ListRiskBlockResetAudits 记录查询参数并返回预设的审计记录或错误。
func (s *fakeProactiveBlockClearerStore) ListRiskBlockResetAudits(_ context.Context, accountID string, limit int) ([]ProactiveRiskBlockAuditRecord, error) {
	s.lastAuditAccount = accountID
	s.lastAuditLimit = limit
	if s.auditListErr != nil {
		return nil, s.auditListErr
	}
	return s.auditItems, nil
}

// TestStartProactiveChatDetailBusyFallbackAndEscalate 验证 detail_busy 回退浏览器解析卖家、失败保持短冷却、命中真风控升级 24h 熔断及熔断期间不触发回退。
func TestStartProactiveChatDetailBusyFallbackAndEscalate(t *testing.T) {
	// nowFn 固定测试时钟。
	nowFn := func() time.Time { return time.Unix(1700000000, 0) }
	// storeOk 模拟正常未熔断仓储。
	storeOk := &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}}
	// pageOk 模拟浏览器成功提取带 @goofish 后缀的卖家 ID。
	pageOk := &fakeSellerPageReader{sellerID: "seller-from-page@goofish"}
	// svcOk 装配 detail_busy 详情读取器与成功回退页面读取器。
	svcOk := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, &fakeProactiveOutgoing{}, fakeProactiveSenderProvider{sender: &fakeProactiveSender{}}, nil),
		ProactiveChatConfig{
			Store:            storeOk,
			SellerReader:     &fakeSellerReader{err: &ProactiveBlock{Kind: "detail_busy", Seconds: 300}},
			SellerPageReader: pageOk,
			ExistingSessions: fakeExistingFinder{},
			SessionCreator:   &fakeSessionCreator{chatID: "cid-fallback-1"},
			Now:              nowFn,
		},
	)
	// resOk、errOk 验证回退成功后能继续建会并发送首条消息，且不写入阻断记录。
	resOk, errOk := svcOk.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-busy-ok", RequestKey: "req-busy-ok", Text: "你好",
	})
	if errOk != nil || pageOk.calls != 1 || resOk.Record.SellerID != "seller-from-page" || len(storeOk.riskBlocks) != 0 {
		t.Fatalf("detail_busy 回退成功应继续开聊: res=%+v err=%v pageCalls=%d blocks=%+v", resOk, errOk, pageOk.calls, storeOk.riskBlocks)
	}

	// storeFail 模拟回退无结果的仓储。
	storeFail := &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}}
	// pageEmpty 模拟浏览器未能提取到卖家 ID。
	pageEmpty := &fakeSellerPageReader{sellerID: ""}
	// svcFail 执行回退失败保持短冷却用例。
	svcFail := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, &fakeProactiveOutgoing{}, fakeProactiveSenderProvider{sender: &fakeProactiveSender{}}, nil),
		ProactiveChatConfig{
			Store:            storeFail,
			SellerReader:     &fakeSellerReader{err: &ProactiveBlock{Kind: "detail_busy", Seconds: 300}},
			SellerPageReader: pageEmpty,
			ExistingSessions: fakeExistingFinder{},
			Now:              nowFn,
		},
	)
	// failBlock 用于断言保持 detail_busy 短冷却。
	var failBlock *ProactiveBlock
	// failErr 保存回退未拿到卖家时的返回错误。
	_, failErr := svcFail.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-busy-empty", RequestKey: "req-busy-empty", Text: "你好",
	})
	if !errors.As(failErr, &failBlock) || failBlock.Kind != "detail_busy" || failBlock.Seconds != 300 || storeFail.last.ErrorKind != "detail_busy" {
		t.Fatalf("回退未提取到卖家应保持 detail_busy 短冷却: err=%v last=%+v", failErr, storeFail.last)
	}

	// storeEscalate 模拟回退遇到真实风控时的仓储。
	storeEscalate := &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}}
	// pageRisk 模拟浏览器回退遇到安全验证风控。
	pageRisk := &fakeSellerPageReader{err: ErrProactiveRiskBlocked}
	// svcEscalate 执行升级 24h 熔断用例。
	svcEscalate := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, &fakeProactiveOutgoing{}, fakeProactiveSenderProvider{sender: &fakeProactiveSender{}}, nil),
		ProactiveChatConfig{
			Store:            storeEscalate,
			SellerReader:     &fakeSellerReader{err: &ProactiveBlock{Kind: "detail_busy", Seconds: 300}},
			SellerPageReader: pageRisk,
			ExistingSessions: fakeExistingFinder{},
			Now:              nowFn,
		},
	)
	// escBlock 用于断言升级为 86400s 熔断。
	var escBlock *ProactiveBlock
	// escErr 保存升级熔断时的返回错误。
	_, escErr := svcEscalate.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-busy-risk", RequestKey: "req-busy-risk", Text: "你好",
	})
	if !errors.As(escErr, &escBlock) || escBlock.Seconds != 86400 || storeEscalate.last.ErrorKind != "risk_blocked" {
		t.Fatalf("回退遇真实风控应升级为 24h 熔断: err=%v last=%+v", escErr, storeEscalate.last)
	}

	// storeBlocked 模拟账号已处于熔断窗口。
	storeBlocked := &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}, checkQuotaErr: &ProactiveBlock{Kind: "risk_blocked", Seconds: 600}}
	// pageBlocked 断言熔断期间绝不调用浏览器回退。
	pageBlocked := &fakeSellerPageReader{sellerID: "seller-never"}
	// svcBlocked 执行熔断拦截用例。
	svcBlocked := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, &fakeProactiveOutgoing{}, fakeProactiveSenderProvider{sender: &fakeProactiveSender{}}, nil),
		ProactiveChatConfig{
			Store:            storeBlocked,
			SellerReader:     &fakeSellerReader{err: &ProactiveBlock{Kind: "detail_busy", Seconds: 300}},
			SellerPageReader: pageBlocked,
			ExistingSessions: fakeExistingFinder{},
			Now:              nowFn,
		},
	)
	// blockedErr 保存已熔断时的返回错误。
	if _, blockedErr := svcBlocked.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-blocked", RequestKey: "req-blocked", Text: "你好",
	}); !errors.Is(blockedErr, ErrProactiveRiskBlocked) || pageBlocked.calls != 0 {
		t.Fatalf("已生效熔断期间不应触发浏览器回退: err=%v pageCalls=%d", blockedErr, pageBlocked.calls)
	}
}

// TestClearProactiveRiskBlock 验证解除熔断的参数校验、能力缺失检测及正常转发。
func TestClearProactiveRiskBlock(t *testing.T) {
	// unavailSvc 未装配支持 ClearRiskBlock 的仓储。
	unavailSvc := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, &fakeProactiveOutgoing{}, fakeProactiveSenderProvider{sender: &fakeProactiveSender{}}, nil),
		ProactiveChatConfig{Store: &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}}},
	)
	// err 接收仓储未实现解除接口时返回的不可用错误。
	if _, err := unavailSvc.ClearProactiveRiskBlock(context.Background(), "acc-1"); !errors.Is(err, ErrProactiveUnavailable) {
		t.Fatalf("未支持解除能力时应返回 ErrProactiveUnavailable，实际: %v", err)
	}

	// clearerStore 实现 ProactiveBlockClearer。
	clearerStore := &fakeProactiveBlockClearerStore{
		fakeProactiveStore: &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}},
		clearedCount:       2,
	}
	// svc 装配可解除熔断的仓储。
	svc := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, &fakeProactiveOutgoing{}, fakeProactiveSenderProvider{sender: &fakeProactiveSender{}}, nil),
		ProactiveChatConfig{Store: clearerStore},
	)
	// err 接收空白账号参数触发的无效参数错误。
	if _, err := svc.ClearProactiveRiskBlock(context.Background(), "   "); !errors.Is(err, ErrProactiveInvalid) {
		t.Fatalf("空账号应返回 ErrProactiveInvalid，实际: %v", err)
	}
	// cleared、err 执行正常解除熔断。
	cleared, err := svc.ClearProactiveRiskBlock(context.Background(), " acc-reset ")
	if err != nil || cleared != 2 || clearerStore.lastClearedAccount != "acc-reset" {
		t.Fatalf("解除熔断转发异常: cleared=%d account=%q err=%v", cleared, clearerStore.lastClearedAccount, err)
	}
	// unavailAuditErr 校验底层未实现审计端口时返回不可用错误。
	if unavailAuditErr := unavailSvc.RecordProactiveRiskBlockResetAudit(context.Background(), 7, "acc-1", 1); !errors.Is(unavailAuditErr, ErrProactiveUnavailable) {
		t.Fatalf("未支持审计端口应返回 ErrProactiveUnavailable，实际: %v", unavailAuditErr)
	}
	// invalidAuditErr 校验空账号参数被拒绝。
	if invalidAuditErr := svc.RecordProactiveRiskBlockResetAudit(context.Background(), 7, "   ", 1); !errors.Is(invalidAuditErr, ErrProactiveInvalid) {
		t.Fatalf("空账号审计写入应返回 ErrProactiveInvalid，实际: %v", invalidAuditErr)
	}
	// auditErr 保存正常审计写入的错误。
	if auditErr := svc.RecordProactiveRiskBlockResetAudit(context.Background(), 42, " acc-reset ", 2); auditErr != nil {
		t.Fatalf("正常审计写入失败: %v", auditErr)
	}
	if clearerStore.auditOperatorID != 42 || clearerStore.auditAccountID != "acc-reset" || clearerStore.auditClearedCount != 2 || clearerStore.auditNowUnix <= 0 {
		t.Fatalf("审计参数转发异常: op=%d account=%q count=%d now=%d", clearerStore.auditOperatorID, clearerStore.auditAccountID, clearerStore.auditClearedCount, clearerStore.auditNowUnix)
	}
}

// TestListProactiveRiskBlockResetAudits 验证审计查询的参数校验、能力缺失检测、limit 规范化及正常转发。
func TestListProactiveRiskBlockResetAudits(t *testing.T) {
	// unavailSvc 未装配支持 ListRiskBlockResetAudits 的仓储。
	unavailSvc := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, &fakeProactiveOutgoing{}, fakeProactiveSenderProvider{sender: &fakeProactiveSender{}}, nil),
		ProactiveChatConfig{Store: &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}}},
	)
	// unavailErr 接收未实现审计读取能力时返回的错误。
	if _, unavailErr := unavailSvc.ListProactiveRiskBlockResetAudits(context.Background(), "acc-1", 10); !errors.Is(unavailErr, ErrProactiveUnavailable) {
		t.Fatalf("未支持审计查询时应返回 ErrProactiveUnavailable，实际: %v", unavailErr)
	}

	// clearerStore 实现 ProactiveRiskBlockAuditReader。
	clearerStore := &fakeProactiveBlockClearerStore{
		fakeProactiveStore: &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}},
		auditItems: []ProactiveRiskBlockAuditRecord{
			{ID: 3, AccountID: "acc-audit", OperatorUserID: 9, ClearedCount: 1, CreatedAtUnix: 1700300000},
		},
	}
	// svc 装配支持审计查询的仓储。
	svc := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, &fakeProactiveOutgoing{}, fakeProactiveSenderProvider{sender: &fakeProactiveSender{}}, nil),
		ProactiveChatConfig{Store: clearerStore},
	)
	// invalidErr 校验空账号参数被拒绝。
	if _, invalidErr := svc.ListProactiveRiskBlockResetAudits(context.Background(), "  ", 10); !errors.Is(invalidErr, ErrProactiveInvalid) {
		t.Fatalf("空账号查询审计应返回 ErrProactiveInvalid，实际: %v", invalidErr)
	}
	// items、err 验证 limit <= 0 时默认按 50 规范化并修剪账号空白。
	items, err := svc.ListProactiveRiskBlockResetAudits(context.Background(), " acc-audit ", 0)
	if err != nil || len(items) != 1 || clearerStore.lastAuditAccount != "acc-audit" || clearerStore.lastAuditLimit != 50 {
		t.Fatalf("审计查询默认 limit 规范化异常: items=%+v account=%q limit=%d err=%v", items, clearerStore.lastAuditAccount, clearerStore.lastAuditLimit, err)
	}
	// cappedItems、cappedErr 验证 limit > 200 时回退为默认值 50。
	cappedItems, cappedErr := svc.ListProactiveRiskBlockResetAudits(context.Background(), "acc-audit", 999)
	if cappedErr != nil || len(cappedItems) != 1 || clearerStore.lastAuditLimit != 50 {
		t.Fatalf("审计查询越界回退异常: items=%+v limit=%d err=%v", cappedItems, clearerStore.lastAuditLimit, cappedErr)
	}
	// explicitItems、explicitErr 验证合法 limit 值原样透传。
	explicitItems, explicitErr := svc.ListProactiveRiskBlockResetAudits(context.Background(), "acc-audit", 10)
	if explicitErr != nil || len(explicitItems) != 1 || clearerStore.lastAuditLimit != 10 {
		t.Fatalf("审计查询合法 limit 透传异常: items=%+v limit=%d err=%v", explicitItems, clearerStore.lastAuditLimit, explicitErr)
	}
}

// TestStartProactiveChatRefreshesNowUnixBeforeReserve 验证卖家解析耗时推进时钟后，Reserve 使用刷新后的时间戳。
func TestStartProactiveChatRefreshesNowUnixBeforeReserve(t *testing.T) {
	// clockNow 记录模拟时钟基准秒数。
	clockNow := int64(1700500000)
	// store 保存模拟主动开聊仓储。
	store := &fakeProactiveStore{records: map[string]ProactiveOutreachRecord{}}
	// reader 在解析卖家阶段模拟耗时的浏览器回退流程。
	reader := &fakeSellerPageReader{sellerID: "seller-fresh"}
	// nowCalls 统计时钟调用次数，第二次及以后模拟回退耗时 45 秒。
	nowCalls := 0
	// advancingClock 在前置检查与 Reserve 之间推进 45 秒。
	advancingClock := func() time.Time {
		nowCalls++
		if nowCalls >= 2 {
			return time.Unix(clockNow+45, 0)
		}
		return time.Unix(clockNow, 0)
	}
	// svc 装配带推进时钟、detail_busy 回退与可用会话创建器的服务。
	svc := WithProactiveChat(
		NewWithSending(fakeProactiveRepo{owned: true}, &fakeProactiveOutgoing{}, fakeProactiveSenderProvider{sender: &fakeProactiveSender{}}, nil),
		ProactiveChatConfig{
			Store:            store,
			SellerReader:     &fakeSellerReader{err: &ProactiveBlock{Kind: "detail_busy", Seconds: 300}},
			SellerPageReader: reader,
			ExistingSessions: fakeExistingFinder{},
			SessionCreator:   &fakeSessionCreator{chatID: "chat-fresh"},
			Now:              advancingClock,
		},
	)
	// res、err 触发主动开聊流程。
	res, err := svc.StartProactiveChat(context.Background(), StartProactiveChatInput{
		UserID: 1, AccountID: "acc-1", ItemID: "item-1", RequestKey: "req-fresh-now", Text: "hello",
	})
	if err != nil {
		t.Fatalf("期望成功发起主动开聊，实际错误: %v", err)
	}
	if res.Record.CreatedAtUnix != clockNow+45 {
		t.Fatalf("期望 Reserve 使用刷新后的时间戳 %d，实际 %d", clockNow+45, res.Record.CreatedAtUnix)
	}
}
