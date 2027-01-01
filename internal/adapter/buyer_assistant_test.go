package adapter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
	"xianyu-go/internal/notify"
)

// insertBuyerAssistantWebhookChannel 在 adapter 测试库中插入一个接收全部事件的 webhook 渠道并绑定到账号。
func insertBuyerAssistantWebhookChannel(t *testing.T, store *db.Store, accountID string) int64 {
	t.Helper()
	// res、err 保存渠道插入结果与失败原因。
	res, err := store.DB.ExecContext(context.Background(),
		`INSERT INTO notification_channels (name,type,config,enabled,user_id) VALUES (?,?,?,1,1)`,
		"采购助手-webhook", "webhook", `{"webhook_url":"https://hook.example.test/buyer"}`)
	if err != nil {
		t.Fatalf("插入渠道: %v", err)
	}
	// channelID 是新建渠道主键。
	channelID, _ := res.LastInsertId()
	// bindErr 保存渠道与账号绑定失败原因。
	if _, bindErr := store.DB.ExecContext(context.Background(),
		`INSERT INTO message_notifications (cookie_id,channel_id,enabled) VALUES (?,?,1)`, accountID, channelID); bindErr != nil {
		t.Fatalf("绑定渠道: %v", bindErr)
	}
	return channelID
}

// loadBuyerAssistantOutbox 读取 outbox 全部行的事件类型、正文与幂等键。
func loadBuyerAssistantOutbox(t *testing.T, store *db.Store) []buyerAssistantOutboxRow {
	t.Helper()
	// rows、err 保存 outbox 查询游标与查询错误。
	rows, err := store.DB.QueryContext(context.Background(), `SELECT event_type,body,idempotency_key FROM notification_outbox ORDER BY id`)
	if err != nil {
		t.Fatalf("查询 outbox: %v", err)
	}
	defer rows.Close()
	// items 保存扫描出的 outbox 行。
	var items []buyerAssistantOutboxRow
	// 逐行扫描 outbox 游标，直到所有记录读取完毕。
	for rows.Next() {
		// row 是当前扫描出的 outbox 行。
		var row buyerAssistantOutboxRow
		// scanErr 保存当前行的字段扫描错误。
		if scanErr := rows.Scan(&row.eventType, &row.body, &row.idempotencyKey); scanErr != nil {
			t.Fatalf("扫描 outbox: %v", scanErr)
		}
		items = append(items, row)
	}
	return items
}

// buyerAssistantOutboxRow 保存采购助手通知写入 outbox 后用于断言的非敏感列。
type buyerAssistantOutboxRow struct {
	// eventType 是 outbox 记录的实际入队事件类别。
	eventType string
	// body 是格式化后的通知正文。
	body string
	// idempotencyKey 是业务幂等键。
	idempotencyKey string
}

// TestBuyerAssistantNotifierMapsKindToEventAndLevel 验证采购助手事件类别映射为正确的订阅类型与级别并写入 outbox。
func TestBuyerAssistantNotifierMapsKindToEventAndLevel(t *testing.T) {
	// store、cleanup 是预置账号行的 adapter 测试仓储。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	insertBuyerAssistantWebhookChannel(t, store, "cid")
	// notifier 是绑定测试账号的真实通知器。
	notifier := notify.New("cid", store, nilLoggerForAdapter())
	// adapter 是待测的采购助手通知适配器。
	adapter := NewBuyerAssistantNotifier(notifier)
	// cases 列出事件类别、预期事件类型与预期级别。
	cases := []struct {
		// kind 是引擎侧事件类别。
		kind string
		// wantEvent 是预期写入的订阅事件类型。
		wantEvent string
		// wantLevelText 是预期出现在正文中的级别文本。
		wantLevelText string
	}{
		{"completed", notify.EventDeliveryResult, "提示"},
		{"risk_blocked", notify.EventManualInterventionRequired, "严重"},
		{"needs_human", notify.EventManualInterventionRequired, "警告"},
	}
	// c 是当前待验证的事件类别。
	for _, c := range cases {
		adapter.NotifyBuyerAssistant(context.Background(), "cid", c.kind, "采购助手状态更新", "卖家已确认成色", "buyer-adapter-key-"+c.kind)
	}
	// rows 保存写入后的 outbox 行。
	rows := loadBuyerAssistantOutbox(t, store)
	if len(rows) != len(cases) {
		t.Fatalf("应写入 %d 行，实际 %d", len(cases), len(rows))
	}
	// i、row 是当前核对的下标与 outbox 行。
	for i, row := range rows {
		if row.eventType != cases[i].wantEvent || !strings.Contains(row.body, cases[i].wantLevelText) {
			t.Fatalf("第 %d 行映射错误: event=%q body=%q", i, row.eventType, row.body)
		}
		if strings.Contains(row.body, "150000") {
			t.Fatalf("正文不应包含预算数字: %q", row.body)
		}
	}
}

// TestBuyerAssistantNotifierDeduplicatesAndToleratesNil 验证同幂等键不重复入队且 nil 通知器不 panic。
func TestBuyerAssistantNotifierDeduplicatesAndToleratesNil(t *testing.T) {
	// store、cleanup 是预置账号行的 adapter 测试仓储。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	insertBuyerAssistantWebhookChannel(t, store, "cid")
	// notifier 是绑定测试账号的真实通知器。
	notifier := notify.New("cid", store, nilLoggerForAdapter())
	// adapter 是待测的采购助手通知适配器。
	adapter := NewBuyerAssistantNotifier(notifier)
	adapter.NotifyBuyerAssistant(context.Background(), "cid", "completed", "采购完成", "已按目标完成沟通", "buyer-adapter-dedupe")
	adapter.NotifyBuyerAssistant(context.Background(), "cid", "completed", "采购完成", "已按目标完成沟通", "buyer-adapter-dedupe")
	// rows 保存两次同键调用后的 outbox 行。
	rows := loadBuyerAssistantOutbox(t, store)
	if len(rows) != 1 || rows[0].idempotencyKey != "buyer-adapter-dedupe" {
		t.Fatalf("同幂等键不应重复入队: %+v", rows)
	}
	// nilAdapter 是未装配通知器的适配器，调用不得 panic。
	nilAdapter := NewBuyerAssistantNotifier(nil)
	nilAdapter.NotifyBuyerAssistant(context.Background(), "cid", "completed", "标题", "正文", "buyer-adapter-nil")
	// count 保存 nil 通知器调用后的 outbox 行数；应与之前保持一致。
	if count := len(loadBuyerAssistantOutbox(t, store)); count != 1 {
		t.Fatalf("nil 通知器不应写入 outbox，实际 %d 行", count)
	}
}

// nilLoggerForAdapter 返回丢弃输出的日志器，避免 adapter 测试产生日志噪声。
func nilLoggerForAdapter() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// TestChatReplyDeliverySendVerifiedTextMapsRiskBlocked 验证 verify 返回风控拒绝时映射为 engine 风控哨兵。
func TestChatReplyDeliverySendVerifiedTextMapsRiskBlocked(t *testing.T) {
	// outgoing 是记录外发消息创建次数的仓储替身。
	outgoing := &adapterBuyerAssistantOutgoing{}
	// sender 是记录平台发送次数的发送器替身。
	sender := &adapterBuyerAssistantSender{}
	// service 是装配外发与发送器的聊天应用服务。
	service := chatapp.NewWithSending(nil, outgoing, adapterBuyerAssistantSenderProvider{sender: sender}, nil)
	// delivery 是待测的聊天回复投递端口。
	delivery := NewChatReplyDelivery(service)
	// verified 是投递端口的核验后文字发送窄能力，采购助手运行时依赖该能力。
	verified, ok := delivery.(engine.BuyerAssistantDelivery)
	if !ok {
		t.Fatal("chatReplyDelivery 应实现 engine.BuyerAssistantDelivery")
	}
	// riskErr 是 verify 返回的风控拒绝错误。
	riskErr := fmt.Errorf("%w: platform rejected", chatapp.ErrProactiveRiskBlocked)
	// _, err 保存风控拒绝时的发送结果。
	_, err := verified.SendVerifiedText(context.Background(), engine.ReplyMessage{AccountID: "cid", ChatID: "chat-1", ToUserID: "seller-9", Text: "AI 跟进"}, func(context.Context) error { return riskErr })
	if !errors.Is(err, engine.ErrReplyRiskBlocked) {
		t.Fatalf("风控拒绝应映射为 ErrReplyRiskBlocked，实际 %v", err)
	}
	// rejectedErr 是 verify 返回的普通拒绝错误。
	rejectedErr := fmt.Errorf("%w: 4xx", chatapp.ErrSendRejected)
	// _, rejected 保存普通拒绝时的发送结果。
	if _, rejected := verified.SendVerifiedText(context.Background(), engine.ReplyMessage{AccountID: "cid", ChatID: "chat-1", ToUserID: "seller-9", Text: "AI 跟进"}, func(context.Context) error { return rejectedErr }); !errors.Is(rejected, engine.ErrReplyRiskBlocked) {
		t.Fatalf("普通拒绝也应映射为 ErrReplyRiskBlocked，实际 %v", rejected)
	}
	if outgoing.created != 0 || sender.sent != 0 {
		t.Fatalf("verify 失败不应建消息或发信: created=%d sent=%d", outgoing.created, sender.sent)
	}
}

// TestChatReplyDeliverySendVerifiedTextPlainErrorAndNilService 验证普通发送错误不映射为风控，nil 服务返回不可用。
func TestChatReplyDeliverySendVerifiedTextPlainErrorAndNilService(t *testing.T) {
	// outgoing 是记录外发消息创建次数的仓储替身。
	outgoing := &adapterBuyerAssistantOutgoing{}
	// sender 是返回普通错误的发送器替身。
	sender := &adapterBuyerAssistantSender{err: errors.New("network dropped")}
	// service 是装配外发与发送器的聊天应用服务。
	service := chatapp.NewWithSending(nil, outgoing, adapterBuyerAssistantSenderProvider{sender: sender}, nil)
	// delivery 是待测的聊天回复投递端口。
	delivery := NewChatReplyDelivery(service)
	// verified 是投递端口的核验后文字发送窄能力。
	verified := delivery.(engine.BuyerAssistantDelivery)
	// _, err 保存普通平台错误时的发送结果。
	_, err := verified.SendVerifiedText(context.Background(), engine.ReplyMessage{AccountID: "cid", ChatID: "chat-1", ToUserID: "seller-9", Text: "AI 跟进"}, nil)
	if err == nil || errors.Is(err, engine.ErrReplyRiskBlocked) {
		t.Fatalf("普通发送错误不应映射为 ErrReplyRiskBlocked，实际 %v", err)
	}
	// nilDelivery 是未装配服务的投递端口。
	nilDelivery := NewChatReplyDelivery(nil).(engine.BuyerAssistantDelivery)
	// _, nilErr 保存 nil 服务时的发送结果。
	if _, nilErr := nilDelivery.SendVerifiedText(context.Background(), engine.ReplyMessage{AccountID: "cid", ChatID: "chat-1", ToUserID: "seller-9", Text: "AI 跟进"}, nil); !errors.Is(nilErr, chatapp.ErrUnavailable) {
		t.Fatalf("nil 服务应返回 ErrUnavailable，实际 %v", nilErr)
	}
}

// adapterBuyerAssistantOutgoing 是 adapter 发送测试使用的外发仓储替身，记录创建次数。
type adapterBuyerAssistantOutgoing struct {
	// created 记录外发消息创建次数。
	created int
}

// CreateOutgoing 创建测试文字消息并递增计数。
func (o *adapterBuyerAssistantOutgoing) CreateOutgoing(_ context.Context, session chatapp.Session, _ string) (chatapp.Message, error) {
	o.created++
	return chatapp.Message{ID: 1, AccountID: session.AccountID, ChatID: session.ChatID, MessageKey: "adapter-local-1", Status: "sending"}, nil
}

// CreateOutgoingMedia 创建测试媒体消息。
func (o *adapterBuyerAssistantOutgoing) CreateOutgoingMedia(_ context.Context, session chatapp.Session, messageType, content string) (chatapp.Message, error) {
	return chatapp.Message{ID: 2, AccountID: session.AccountID, ChatID: session.ChatID, MessageKey: "adapter-local-m", MessageType: messageType, Content: content, Status: "sending"}, nil
}

// SetOutgoingStatus 返回带更新状态的当前消息。
func (o *adapterBuyerAssistantOutgoing) SetOutgoingStatus(_ context.Context, _, key, status string) (chatapp.Message, error) {
	return chatapp.Message{MessageKey: key, Status: status}, nil
}

// adapterBuyerAssistantSender 是 adapter 发送测试使用的平台发送器替身。
type adapterBuyerAssistantSender struct {
	// err 是平台发送需要返回的错误。
	err error
	// sent 记录平台发送次数。
	sent int
}

// SendText 递增计数并返回预设错误。
func (s *adapterBuyerAssistantSender) SendText(context.Context, string, string, string, string) error {
	s.sent++
	return s.err
}

// SendImage 返回预设错误。
func (s *adapterBuyerAssistantSender) SendImage(context.Context, string, string, string, int64, int, int, string) error {
	return s.err
}

// adapterBuyerAssistantSenderProvider 是 adapter 发送测试使用的固定发送器提供方。
type adapterBuyerAssistantSenderProvider struct {
	// sender 是固定返回的发送器。
	sender chatapp.Sender
}

// Sender 返回固定发送器或模拟离线。
func (p adapterBuyerAssistantSenderProvider) Sender(string) (chatapp.Sender, bool) {
	return p.sender, p.sender != nil
}

// TestChatRepositoryBuyerAssistantHappyPath 验证 chatRepository 对真实 store 完成读取、开启、暂停、恢复与人工暂停。
func TestChatRepositoryBuyerAssistantHappyPath(t *testing.T) {
	// store、cleanup 是预置账号行的 adapter 测试仓储。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// seedErr 保存建立买家会话壳行时的失败原因，采购助手配置依赖会话存在。
	seedErr := store.Chats.UpsertSession(ctx, db.ChatSession{CookieID: "cid", ChatID: "chat-buyer", BuyerID: "seller-9", ItemID: "item-1"})
	if seedErr != nil {
		t.Fatalf("UpsertSession: %v", seedErr)
	}
	// repo 是待测的聊天仓储适配器。
	repo := chatRepository{store: store}

	// _, notConfiguredErr 保存未配置时的读取结果。
	if _, notConfiguredErr := repo.GetBuyerAssistant(ctx, "cid", "chat-buyer"); !errors.Is(notConfiguredErr, chatapp.ErrBuyerAssistantNotConfigured) {
		t.Fatalf("未配置应返回 ErrBuyerAssistantNotConfigured，实际 %v", notConfiguredErr)
	}
	// saved、saveErr 保存开启配置后的结果。
	saved, saveErr := repo.SaveBuyerAssistantActive(ctx, 1, chatapp.BuyerAssistantConfig{
		AccountID: "cid", ChatID: "chat-buyer", ItemID: "item-1", PeerUserID: "seller-9", GoalPrompt: "确认成色", BudgetCents: 150000, MaxRounds: 3, MinIntervalMS: 1000,
	}, false, 24)
	if saveErr != nil || saved.Status != "active" || saved.ConfirmedFacts == nil {
		t.Fatalf("开启配置应成功: saved=%+v err=%v", saved, saveErr)
	}
	// fetched、getErr 保存开启后的读取结果。
	fetched, getErr := repo.GetBuyerAssistant(ctx, "cid", "chat-buyer")
	if getErr != nil || fetched.Status != "active" || fetched.BudgetCents != 150000 {
		t.Fatalf("开启后应可读取: fetched=%+v err=%v", fetched, getErr)
	}
	// paused、pauseErr 保存用户暂停结果。
	paused, pauseErr := repo.SetBuyerAssistantPaused(ctx, "cid", "chat-buyer", "user_pause")
	if pauseErr != nil || !paused {
		t.Fatalf("暂停应命中: paused=%v err=%v", paused, pauseErr)
	}
	// resumed、resumeErr 保存恢复结果。
	resumed, resumeErr := repo.ResumeBuyerAssistantConfig(ctx, "cid", "chat-buyer", 24)
	if resumeErr != nil || !resumed {
		t.Fatalf("恢复应命中: resumed=%v err=%v", resumed, resumeErr)
	}
	// manualErr 保存人工暂停结果。
	if manualErr := repo.PauseBuyerAssistantManual(ctx, "cid", "chat-buyer"); manualErr != nil {
		t.Fatalf("人工暂停应成功: %v", manualErr)
	}
	// afterManual 保存人工暂停后的配置，原因应为 manual_takeover。
	afterManual, afterManualErr := repo.GetBuyerAssistant(ctx, "cid", "chat-buyer")
	if afterManualErr != nil || afterManual.Status != "paused" || afterManual.PauseReason != "manual_takeover" {
		t.Fatalf("人工暂停后状态错误: cfg=%+v err=%v", afterManual, afterManualErr)
	}
	// markErr 保存主动开聊角色标记结果。
	if markErr := repo.MarkProactiveBuyerSession(ctx, chatapp.Session{AccountID: "cid", ChatID: "chat-buyer", ItemID: "item-1", BuyerUserID: "10001", SellerUserID: "seller-9", PeerUserID: "seller-9"}); markErr != nil {
		t.Fatalf("主动开聊标记应成功: %v", markErr)
	}
	// sessionCtx 保存标记后的会话身份。
	sessionCtx, ctxErr := store.BuyerAssistant.SessionContext(ctx, "cid", "chat-buyer")
	if ctxErr != nil || sessionCtx.AccountRole != "buyer" || sessionCtx.AutoReplyMode != "manual" {
		t.Fatalf("标记后角色错误: ctx=%+v err=%v", sessionCtx, ctxErr)
	}
}

// TestChatRepositoryBuyerAssistantUninitializedStore 验证未装配 BuyerAssistant 存储时各方法返回会话不可用，人工暂停安全返回 nil。
func TestChatRepositoryBuyerAssistantUninitializedStore(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// repo 是未装配 BuyerAssistant 存储的聊天仓储适配器。
	repo := chatRepository{store: &db.Store{}}
	// nilRepo 是数据库句柄为空的聊天仓储适配器。
	nilRepo := chatRepository{}
	// cases 列出应返回 ErrSessionUnavailable 的方法调用。
	cases := []struct {
		// name 是当前方法名称。
		name string
		// call 执行待测方法并返回错误。
		// call 执行待测方法并返回错误。
		call func() error
	}{
		{"GetBuyerAssistant", func() error {
			// err 保存未初始化存储读取配置的返回值。
			_, err := repo.GetBuyerAssistant(ctx, "cid", "chat-1")
			return err
		}},
		{"SaveBuyerAssistantActive", func() error {
			// err 保存未初始化存储写入配置的返回值。
			_, err := repo.SaveBuyerAssistantActive(ctx, 1, chatapp.BuyerAssistantConfig{}, false, 24)
			return err
		}},
		{"SetBuyerAssistantPaused", func() error {
			// err 保存未初始化存储暂停配置的返回值。
			_, err := repo.SetBuyerAssistantPaused(ctx, "cid", "chat-1", "user_pause")
			return err
		}},
		{"ResumeBuyerAssistantConfig", func() error {
			// err 保存未初始化存储恢复配置的返回值。
			_, err := repo.ResumeBuyerAssistantConfig(ctx, "cid", "chat-1", 24)
			return err
		}},
		{"MarkProactiveBuyerSession", func() error {
			return repo.MarkProactiveBuyerSession(ctx, chatapp.Session{AccountID: "cid", ChatID: "chat-1"})
		}},
		{"nil GetBuyerAssistant", func() error {
			// err 保存 nil 仓储读取配置的返回值。
			_, err := nilRepo.GetBuyerAssistant(ctx, "cid", "chat-1")
			return err
		}},
		{"nil MarkProactiveBuyerSession", func() error {
			return nilRepo.MarkProactiveBuyerSession(ctx, chatapp.Session{AccountID: "cid", ChatID: "chat-1"})
		}},
	}
	// c 是当前待验证的方法调用。
	for _, c := range cases {
		// err 保存当前方法返回值。
		if err := c.call(); !errors.Is(err, chatapp.ErrSessionUnavailable) {
			t.Fatalf("%s 应返回 ErrSessionUnavailable，实际 %v", c.name, err)
		}
	}
	// 人工暂停在未初始化时按设计返回 nil，避免阻断人工发送。
	// manualErr 保存未初始化存储人工暂停的返回值，应为 nil。
	if manualErr := repo.PauseBuyerAssistantManual(ctx, "cid", "chat-1"); manualErr != nil {
		t.Fatalf("未初始化时人工暂停应返回 nil，实际 %v", manualErr)
	}
	// nilManualErr 保存 nil 仓储人工暂停的返回值，应为 nil。
	if nilManualErr := nilRepo.PauseBuyerAssistantManual(ctx, "cid", "chat-1"); nilManualErr != nil {
		t.Fatalf("nil 仓储人工暂停应返回 nil，实际 %v", nilManualErr)
	}
}
