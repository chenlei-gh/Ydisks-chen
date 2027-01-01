package adapter

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/chat"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
)

// TestSellerMobileTakeoverEnabledFromEnv 验证环境变量只在显式开启值时生效，默认关闭。
func TestSellerMobileTakeoverEnabledFromEnv(t *testing.T) {
	// cases 覆盖开启值、关闭值、大小写和空白变体。
	cases := []struct {
		// raw 是环境变量原始值；空字符串表示未设置。
		raw string
		// want 是期望的开关状态。
		want bool
	}{
		{raw: "", want: false},
		{raw: "0", want: false},
		{raw: "false", want: false},
		{raw: "off", want: false},
		{raw: "anything", want: false},
		{raw: "1", want: true},
		{raw: "true", want: true},
		{raw: "YES", want: true},
		{raw: " On ", want: true},
	}
	// testCase 遍历每条环境变量开关解析用例。
	for _, testCase := range cases {
		t.Run(testCase.raw, func(t *testing.T) {
			t.Setenv(EnvSellerMobileTakeoverEnabled, testCase.raw)
			// got 是当前环境变量解析出的开关状态。
			if got := SellerMobileTakeoverEnabledFromEnv(); got != testCase.want {
				t.Fatalf("SellerMobileTakeoverEnabledFromEnv(%q)=%v want=%v", testCase.raw, got, testCase.want)
			}
		})
	}
}

// seedSellerMobileSession 预置一个带商品、对端和明确角色的合成会话。
// UpsertSession 不会从入参写入 account_role（只在商品变化时重置为 unknown），因此角色必须像生产路径一样显式 UPDATE；
// 写后回读校验，防止夹具静默丢失角色导致买家保护用例形同虚设。
func seedSellerMobileSession(t *testing.T, store *db.Store, chatID, itemID, accountRole string) {
	t.Helper()
	// ctx 是夹具写入的同步上下文。
	ctx := context.Background()
	// session 是带商品和对端身份的合成会话。
	session := db.ChatSession{CookieID: "cid", ChatID: chatID, BuyerID: "buyer-1", ItemID: itemID}
	// err 保存创建或更新合成会话的数据库错误。
	if err := store.Chats.UpsertSession(ctx, session); err != nil {
		t.Fatalf("UpsertSession err=%v", err)
	}
	// err 保存显式更新会话角色的数据库错误。
	if _, err := store.DB.ExecContext(ctx, `UPDATE chat_sessions SET account_role=? WHERE cookie_id='cid' AND chat_id=?`, accountRole, chatID); err != nil {
		t.Fatalf("设置会话角色 err=%v", err)
	}
	// stored 用于确认角色已真实持久化，而不是只存在于内存入参。
	stored, err := store.Chats.FindSession(ctx, sellerMobileOwnerID(t, store), "cid", chatID)
	if err != nil {
		t.Fatalf("FindSession err=%v", err)
	}
	if stored.AccountRole != accountRole {
		t.Fatalf("夹具角色未持久化: account_role=%q want=%q", stored.AccountRole, accountRole)
	}
}

// newSellerMobileAdapter 构造带真实 SQLite 仓储和聊天服务的适配器，并预置一个卖家会话。
// takeover 决定构造后是否开启自动人工接管；accountRole 决定预置会话的角色。
func newSellerMobileAdapter(t *testing.T, takeover bool, accountRole string) (*Adapter, *db.Store, string) {
	t.Helper()
	// store、cleanup 是临时 SQLite 仓储及其释放函数，账号标识固定为 cid。
	store, cleanup := newAdapterTestStore(t)
	t.Cleanup(cleanup)
	// adapter 是只装配本测试所需依赖的适配器；takeover 直接写入构造期字段以模拟环境变量结果。
	adapter := newAdapter(store, nil, slog.New(slog.NewTextHandler(&strings.Builder{}, nil)), nil)
	adapter.chat = chat.New(store)
	adapter.sellerMobileTakeover = takeover
	// chatID 是预置的卖家会话标识。
	chatID := "seller-mobile-chat"
	seedSellerMobileSession(t, store, chatID, "item-1", accountRole)
	return adapter, store, chatID
}

// sellerMobileOwnerID 返回测试账号 cid 的本地用户主键，供会话归属校验的断言使用。
func sellerMobileOwnerID(t *testing.T, store *db.Store) int64 {
	t.Helper()
	// owner 是 newAdapterTestStore 预置的管理员用户。
	owner, err := store.Users.GetByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatalf("GetByUsername err=%v", err)
	}
	return owner.ID
}

// sellerMobileHistory 读取指定会话的 AI 历史，供断言写入条数和内容。
func sellerMobileHistory(t *testing.T, store *db.Store, chatID string) []db.AIConversationMessage {
	t.Helper()
	// history、err 是当前会话作用域内的 AI 历史。
	history, err := store.AIReply.ConversationHistory(context.Background(), "cid", chatID, "item-1", 20)
	if err != nil {
		t.Fatalf("ConversationHistory err=%v", err)
	}
	return history
}

// TestHandleOutgoingExternalEchoWritesOriginalAndTakesOver 验证卖家手机回显写原文，且只在开关开启时接管。
func TestHandleOutgoingExternalEchoWritesOriginalAndTakesOver(t *testing.T) {
	// original 是模拟卖家在手机端输入的人工文本。
	original := "亲，今天内发货"
	// takeover 遍历自动接管开关的关闭与开启两种状态。
	for _, takeover := range []bool{false, true} {
		t.Run(map[bool]string{false: "开关关闭", true: "开关开启"}[takeover], func(t *testing.T) {
			// adapter、store、chatID 是带开关状态的适配器、仓储和会话标识。
			adapter, store, chatID := newSellerMobileAdapter(t, takeover, "seller")
			// err 是回显观察旁路的落库结果；AI 上下文失败不影响它。
			err := adapter.HandleOutgoingChatMessage(context.Background(), engine.OutgoingChatMessage{
				AccountID: "cid", ChatID: chatID, BuyerID: "buyer-1", Text: original, MessageKey: "pnm-1",
				ObservedAt: time.Now().UnixMilli(), Origin: engine.OutgoingOriginExternal,
			})
			if err != nil {
				t.Fatalf("HandleOutgoingChatMessage err=%v", err)
			}
			// history 必须恰有一条原文记录并带 seller_mobile_reply 标记。
			history := sellerMobileHistory(t, store, chatID)
			if len(history) != 1 || history[0].Content != original || history[0].Intent != db.SellerMobileReplyIntent {
				t.Fatalf("history=%+v", history)
			}
			// session 用于读取当前自动回复模式。
			session, findErr := store.Chats.FindSession(context.Background(), sellerMobileOwnerID(t, store), "cid", chatID)
			if findErr != nil {
				t.Fatalf("FindSession err=%v", findErr)
			}
			// wantMode 是开关状态对应的期望模式。
			wantMode := "auto"
			if takeover {
				wantMode = "manual"
			}
			if session.AutoReplyMode != wantMode {
				t.Fatalf("auto_reply_mode=%s want=%s", session.AutoReplyMode, wantMode)
			}
		})
	}
}

// TestHandleOutgoingDuplicateEchoDoesNotRewriteContext 验证同一平台消息重复回显只写一次 AI 上下文。
func TestHandleOutgoingDuplicateEchoDoesNotRewriteContext(t *testing.T) {
	// adapter、store、chatID 是开启接管的适配器、仓储和会话标识。
	adapter, store, chatID := newSellerMobileAdapter(t, true, "seller")
	// message 是带固定平台键的卖家手机回显。
	message := engine.OutgoingChatMessage{AccountID: "cid", ChatID: chatID, BuyerID: "buyer-1", Text: "同一条", MessageKey: "pnm-dup",
		ObservedAt: time.Now().UnixMilli(), Origin: engine.OutgoingOriginExternal}
	// attempt 记录重复回显投递序号。
	for attempt := 0; attempt < 3; attempt++ {
		// err 保存单次重复回显投递返回的错误。
		if err := adapter.HandleOutgoingChatMessage(context.Background(), message); err != nil {
			t.Fatalf("第 %d 次 HandleOutgoingChatMessage err=%v", attempt+1, err)
		}
	}
	// history 是重复回显处理后的 AI 对话历史。
	if history := sellerMobileHistory(t, store, chatID); len(history) != 1 {
		t.Fatalf("重复回显后 history len=%d want=1", len(history))
	}
}

// TestHandleOutgoingIgnoresLocalReplayAndDirectExternal 验证本进程回复、历史回显和直接旁路的 external 都不写入上下文。
func TestHandleOutgoingIgnoresLocalReplayAndDirectExternal(t *testing.T) {
	// adapter、store、chatID 是开启接管的适配器、仓储和会话标识。
	adapter, store, chatID := newSellerMobileAdapter(t, true, "seller")
	// cases 覆盖三类必须静默的来源；DirectObservation 为 true 的 external 不是真实回显，也不得写入。
	cases := []engine.OutgoingChatMessage{
		{AccountID: "cid", ChatID: chatID, Text: "Web 人工", MessageKey: "local-1", Origin: engine.OutgoingOriginLocal, DirectObservation: true},
		{AccountID: "cid", ChatID: chatID, Text: "旧消息", MessageKey: "pnm-old", Origin: engine.OutgoingOriginHistoryReplay},
		{AccountID: "cid", ChatID: chatID, Text: "未分类", MessageKey: "pnm-none"},
		{AccountID: "cid", ChatID: chatID, Text: "直接旁路", MessageKey: "pnm-direct", Origin: engine.OutgoingOriginExternal, DirectObservation: true},
	}
	// index 和 message 遍历所有应被静默忽略的出站消息来源。
	for index, message := range cases {
		// err 保存单条静默来源消息处理返回的错误。
		if err := adapter.HandleOutgoingChatMessage(context.Background(), message); err != nil {
			t.Fatalf("case %d HandleOutgoingChatMessage err=%v", index, err)
		}
	}
	// history 是忽略静默来源后的 AI 对话历史，期望为空。
	if history := sellerMobileHistory(t, store, chatID); len(history) != 0 {
		t.Fatalf("不应写入上下文，history=%+v", history)
	}
	// session 用于确认会话模式未被切换。
	session, findErr := store.Chats.FindSession(context.Background(), sellerMobileOwnerID(t, store), "cid", chatID)
	if findErr != nil {
		t.Fatalf("FindSession err=%v", findErr)
	}
	if session.AutoReplyMode != "auto" {
		t.Fatalf("auto_reply_mode=%s want=auto", session.AutoReplyMode)
	}
}

// TestHandleOutgoingAutomationWritesSummaryOnceWithoutOriginal 验证自动化消息只写固定摘要、不写原文，且直接旁路与回显不重复。
func TestHandleOutgoingAutomationWritesSummaryOnceWithoutOriginal(t *testing.T) {
	// adapter、store、chatID 是适配器、仓储和会话标识。
	adapter, store, chatID := newSellerMobileAdapter(t, false, "seller")
	// secret 是模拟发卡原文，含必须不得进入 AI 上下文的卡密片段。
	secret := "您的卡密是 ABC-123-XYZ"
	// direct 是 sendText 直接旁路观察；echo 是同一消息的推送回显观察，平台键不同。
	direct := engine.OutgoingChatMessage{AccountID: "cid", ChatID: chatID, BuyerID: "buyer-1", Text: secret, MessageKey: "sent-local",
		ObservedAt: time.Now().UnixMilli(), Origin: engine.OutgoingOriginAutomation, DirectObservation: true}
	// echo 是同一自动化消息的推送回显观察，平台键不同。
	echo := engine.OutgoingChatMessage{AccountID: "cid", ChatID: chatID, BuyerID: "buyer-1", Text: secret, MessageKey: "pnm-auto",
		ObservedAt: time.Now().UnixMilli(), Origin: engine.OutgoingOriginAutomation}
	// 两种到达顺序都只应产生一条摘要。
	for _, order := range [][]engine.OutgoingChatMessage{{direct, echo}, {echo, direct}} {
		// reset 清空上一轮写入的历史，使每轮断言独立。
		if _, resetErr := store.DB.ExecContext(context.Background(), "DELETE FROM ai_conversations WHERE chat_id=?", chatID); resetErr != nil {
			t.Fatalf("reset err=%v", resetErr)
		}
		// message 遍历当前到达顺序中的直接旁路与推送回显消息。
		for _, message := range order {
			// err 保存处理该条自动化消息观察返回的错误。
			if err := adapter.HandleOutgoingChatMessage(context.Background(), message); err != nil {
				t.Fatalf("HandleOutgoingChatMessage err=%v", err)
			}
		}
		// history 必须恰有一条固定摘要。
		history := sellerMobileHistory(t, store, chatID)
		if len(history) != 1 || history[0].Content != db.AutomationReplySummary || history[0].Intent != db.AutomationReplyIntent {
			t.Fatalf("history=%+v", history)
		}
		// 任一记录都不得含卡密原文。
		for _, record := range history {
			if strings.Contains(record.Content, "ABC-123-XYZ") {
				t.Fatalf("AI 上下文泄露卡密原文: %+v", record)
			}
		}
	}
	// 自动化消息不触发人工接管。
	session, findErr := store.Chats.FindSession(context.Background(), sellerMobileOwnerID(t, store), "cid", chatID)
	if findErr != nil {
		t.Fatalf("FindSession err=%v", findErr)
	}
	if session.AutoReplyMode != "auto" {
		t.Fatalf("自动化消息不应接管，auto_reply_mode=%s", session.AutoReplyMode)
	}
}

// TestSellerMobileSkipsBuyerRoleMissingSessionAndMissingItem 验证买家角色、缺失会话和缺失商品时不写入、不接管。
func TestSellerMobileSkipsBuyerRoleMissingSessionAndMissingItem(t *testing.T) {
	// cases 覆盖三种必须跳过的会话形态。
	cases := []struct {
		// name 是当前用例名称。
		name string
		// role 是预置会话角色；空表示不预置会话。
		role string
		// itemID 是预置会话商品；空表示缺失商品。
		itemID string
		// chatID 是当前用例使用的会话标识。
		chatID string
	}{
		{name: "买家角色", role: "buyer", itemID: "item-1", chatID: "buyer-chat"},
		{name: "会话不存在", role: "", itemID: "", chatID: "missing-chat"},
		{name: "商品缺失", role: "seller", itemID: "", chatID: "noitem-chat"},
	}
	// testCase 遍历三种必须跳过的会话形态用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// store、cleanup 是临时 SQLite 仓储及其释放函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// adapter 是开启接管的适配器。
			adapter := newAdapter(store, nil, slog.New(slog.NewTextHandler(&strings.Builder{}, nil)), nil)
			adapter.chat = chat.New(store)
			adapter.sellerMobileTakeover = true
			if testCase.role != "" {
				seedSellerMobileSession(t, store, testCase.chatID, testCase.itemID, testCase.role)
			}
			// err 保存处理跳过用例出站回显返回的错误。
			if err := adapter.HandleOutgoingChatMessage(context.Background(), engine.OutgoingChatMessage{
				AccountID: "cid", ChatID: testCase.chatID, BuyerID: "buyer-1", Text: "人工文本", MessageKey: "pnm-skip",
				ObservedAt: time.Now().UnixMilli(), Origin: engine.OutgoingOriginExternal,
			}); err != nil {
				t.Fatalf("HandleOutgoingChatMessage err=%v", err)
			}
			if testCase.role != "" {
				// history 必须为空。
				history, err := store.AIReply.ConversationHistory(context.Background(), "cid", testCase.chatID, testCase.itemID, 20)
				if err != nil {
					t.Fatalf("ConversationHistory err=%v", err)
				}
				if len(history) != 0 {
					t.Fatalf("不应写入上下文，history=%+v", history)
				}
				// session 用于确认模式未被切换。
				session, findErr := store.Chats.FindSession(context.Background(), sellerMobileOwnerID(t, store), "cid", testCase.chatID)
				if findErr != nil {
					t.Fatalf("FindSession err=%v", findErr)
				}
				if session.AutoReplyMode != "auto" {
					t.Fatalf("auto_reply_mode=%s want=auto", session.AutoReplyMode)
				}
			}
		})
	}
}

// TestSellerMobileTakeoverSkipsWhenAlreadyManual 验证已是 manual 的会话不再重复切换。
func TestSellerMobileTakeoverSkipsWhenAlreadyManual(t *testing.T) {
	// adapter、store、chatID 是开启接管的适配器、仓储和会话标识。
	adapter, store, chatID := newSellerMobileAdapter(t, true, "seller")
	// ctx 是同步上下文。
	ctx := context.Background()
	// err 保存预先把会话切为 manual 的数据库错误。
	if err := store.Chats.SetAutoReplyMode(ctx, sellerMobileOwnerID(t, store), "cid", chatID, "manual"); err != nil {
		t.Fatalf("SetAutoReplyMode err=%v", err)
	}
	// before 是切换前的 reply_gate_version，用于证明没有重复递增。
	before := sellerMobileReplyGateVersion(t, store, chatID)
	// err 保存再次记录卖家手机人工回复返回的错误。
	if err := adapter.RecordSellerMobileReply(ctx, chatapp.SellerMobileReply{AccountID: "cid", ChatID: chatID, Text: "再次人工"}); err != nil {
		t.Fatalf("RecordSellerMobileReply err=%v", err)
	}
	// 人工回复仍应写入历史。
	if history := sellerMobileHistory(t, store, chatID); len(history) != 1 {
		t.Fatalf("history len=%d want=1", len(history))
	}
	// after 是再次记录后的 reply_gate_version，必须与 before 相等。
	if after := sellerMobileReplyGateVersion(t, store, chatID); after != before {
		t.Fatalf("reply_gate_version %d -> %d，期望不变", before, after)
	}
}

// sellerMobileReplyGateVersion 读取会话当前的 reply_gate_version，用于断言接管切换次数。
func sellerMobileReplyGateVersion(t *testing.T, store *db.Store, chatID string) int64 {
	t.Helper()
	// version 保存当前门控版本。
	var version int64
	// err 保存读取会话 reply_gate_version 的数据库错误。
	if err := store.DB.QueryRowContext(context.Background(), "SELECT reply_gate_version FROM chat_sessions WHERE cookie_id=? AND chat_id=?", "cid", chatID).Scan(&version); err != nil {
		t.Fatalf("读取 reply_gate_version err=%v", err)
	}
	return version
}

// TestRecordSellerMobileReplyRequiresStore 验证依赖未装配时返回明确错误而不是 panic。
func TestRecordSellerMobileReplyRequiresStore(t *testing.T) {
	// adapter 是没有任何仓储的适配器。
	adapter := &Adapter{}
	// err 是卖家手机回复写入结果。
	err := adapter.RecordSellerMobileReply(context.Background(), chatapp.SellerMobileReply{AccountID: "cid", ChatID: "chat", Text: "文本"})
	if !errors.Is(err, chatapp.ErrSellerMobileContextUnavailable) {
		t.Fatalf("err=%v，期望 ErrSellerMobileContextUnavailable", err)
	}
	// err 保存未装配仓储时写入自动化摘要返回的错误，期望为 ErrSellerMobileContextUnavailable。
	if err := adapter.recordAutomationReplySummary(context.Background(), "cid", "chat"); !errors.Is(err, chatapp.ErrSellerMobileContextUnavailable) {
		t.Fatalf("err=%v，期望 ErrSellerMobileContextUnavailable", err)
	}
	// 空文本在依赖校验前直接返回 nil。
	if err := (&Adapter{}).RecordSellerMobileReply(context.Background(), chatapp.SellerMobileReply{AccountID: "cid", ChatID: "chat", Text: "  "}); err != nil {
		t.Fatalf("空文本 err=%v，期望 nil", err)
	}
}
