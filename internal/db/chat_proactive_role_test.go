package db

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newProactiveRoleTestStore 创建带用户与账号行的隔离 SQLite 仓储，满足 chat_sessions 对 cookies 的外键依赖。
func newProactiveRoleTestStore(t *testing.T) *Store {
	t.Helper()
	// database、openErr 分别是隔离 SQLite 连接及打开失败原因。
	database, _, openErr := Open(context.Background(), filepath.Join(t.TempDir(), "proactive-role.db"))
	if openErr != nil {
		t.Fatalf("Open: %v", openErr)
	}
	t.Cleanup(func() { _ = database.Close() })
	// store 是本轮主动开聊角色测试共享的仓储聚合。
	store := NewStore(database, DialectSQLite)
	// ctx 控制测试数据准备查询。
	ctx := context.Background()
	// err 保存创建主动开聊测试所有者用户时的数据库写入失败原因。
	if _, err := store.Users.Create(ctx, "proactive-owner", "proactive@example.test", "test-password-123"); err != nil {
		t.Fatalf("创建用户: %v", err)
	}
	// owner、err 分别保存测试用户记录与查询失败原因。
	owner, err := store.Users.GetByUsername(ctx, "proactive-owner")
	if err != nil {
		t.Fatalf("读取用户: %v", err)
	}
	// err 保存写入主动开聊测试账号行时的失败原因，该行满足会话外键依赖。
	if err := store.Cookies.Save(ctx, "pr-acc", "unb=10001", owner.ID); err != nil {
		t.Fatalf("保存账号: %v", err)
	}
	return store
}

// proactiveRoleRow 保存 chat_sessions 中与主动开聊角色保持相关的列快照。
type proactiveRoleRow struct {
	// accountRole 是当前账号在会话中的角色。
	accountRole string
	// autoReplyMode 是会话自动回复模式。
	autoReplyMode string
	// roleSource 是角色证据来源。
	roleSource string
	// roleItemID 是角色结论绑定的商品标识。
	roleItemID string
	// sellerUserID 是已确认的卖家平台标识。
	sellerUserID string
	// buyerUserID 是已确认的买家平台标识。
	buyerUserID string
	// buyerID 是历史对端标识列。
	buyerID string
	// buyerName 是对端昵称，用于验证标记不清空已有展示字段。
	buyerName string
	// itemTitle 是会话商品标题，用于验证标记不清空已有展示字段。
	itemTitle string
	// lastMessage 是会话最后一条消息摘要，用于验证标记不清空已有展示字段。
	lastMessage string
}

// loadProactiveRoleRow 读取指定会话的角色与摘要列，供断言主动开聊标记在后续同步中保持不变。
func loadProactiveRoleRow(t *testing.T, store *Store, chatID string) proactiveRoleRow {
	t.Helper()
	// row 保存当前会话的列快照。
	var row proactiveRoleRow
	// err 保存会话角色列查询失败原因。
	err := store.DB.QueryRowContext(context.Background(), `SELECT account_role,auto_reply_mode,role_source,role_item_id,seller_user_id,buyer_user_id,buyer_id,buyer_name,item_title,last_message
		FROM chat_sessions WHERE cookie_id='pr-acc' AND chat_id=?`, chatID).
		Scan(&row.accountRole, &row.autoReplyMode, &row.roleSource, &row.roleItemID, &row.sellerUserID, &row.buyerUserID, &row.buyerID, &row.buyerName, &row.itemTitle, &row.lastMessage)
	if err != nil {
		t.Fatalf("读取会话角色 %s: %v", chatID, err)
	}
	return row
}

// assertProactiveBuyerRole 断言会话保持主动开聊写入的 buyer/manual/proactive_outreach 角色事实。
func assertProactiveBuyerRole(t *testing.T, row proactiveRoleRow, stage string) {
	t.Helper()
	if row.accountRole != "buyer" || row.autoReplyMode != "manual" || row.roleSource != "proactive_outreach" || row.roleItemID != "item-1" {
		t.Fatalf("%s 角色被改写: role=%q mode=%q source=%q roleItem=%q", stage, row.accountRole, row.autoReplyMode, row.roleSource, row.roleItemID)
	}
	if row.sellerUserID != "seller-9" || row.buyerUserID != "10001" || row.buyerID != "seller-9" {
		t.Fatalf("%s 身份被改写: seller=%q buyerUser=%q peer=%q", stage, row.sellerUserID, row.buyerUserID, row.buyerID)
	}
}

// TestMarkProactiveBuyerSessionCreatesShellAndSurvivesSync 验证会话行不存在时先建壳行，并在不同商品标识的 UpsertSession 与入站/出站 SaveMessage 后保持买家角色。
func TestMarkProactiveBuyerSessionCreatesShellAndSurvivesSync(t *testing.T) {
	// store 是预置账号行的隔离仓储。
	store := newProactiveRoleTestStore(t)
	// ctx、cancel 限制测试整体运行时间。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// err 保存对不存在会话写入主动开聊角色的失败原因。
	if err := store.Chats.MarkProactiveBuyerSession(ctx, "pr-acc", "chat-new", "item-1", "10001", "seller-9", "seller-9"); err != nil {
		t.Fatalf("MarkProactiveBuyerSession: %v", err)
	}
	assertProactiveBuyerRole(t, loadProactiveRoleRow(t, store, "chat-new"), "壳行建立后")

	// markErr 保存再次以不同商品标识与空对端标识调用标记方法时的失败原因，用于验证空 peerUserID 回退 sellerUserID。
	markErr := store.Chats.MarkProactiveBuyerSession(ctx, "pr-acc", "chat-peer-fallback", "item-1", "10001", "seller-9", "")
	if markErr != nil {
		t.Fatalf("空对端标识回退: %v", markErr)
	}
	// fallbackRow 保存仅提供卖家标识时建立的会话快照。
	fallbackRow := loadProactiveRoleRow(t, store, "chat-peer-fallback")
	if fallbackRow.buyerID != "seller-9" {
		t.Fatalf("空 peerUserID 应回退为 sellerUserID，实际 peer=%q", fallbackRow.buyerID)
	}

	// upsertErr 保存以不同商品标识同步会话摘要时的失败原因。
	upsertErr := store.Chats.UpsertSession(ctx, ChatSession{
		CookieID: "pr-acc", ChatID: "chat-new", BuyerID: "seller-9", BuyerName: "卖家小九", ItemID: "item-other",
		ItemTitle: "另一个商品", LastMessage: "你好，还在吗", LastMessageAt: time.Now().UTC().UnixMilli(),
	})
	if upsertErr != nil {
		t.Fatalf("UpsertSession(item-other): %v", upsertErr)
	}
	assertProactiveBuyerRole(t, loadProactiveRoleRow(t, store, "chat-new"), "不同商品 UpsertSession 后")

	// emptyItemErr 保存以空商品标识同步会话时的失败原因。
	emptyItemErr := store.Chats.UpsertSession(ctx, ChatSession{CookieID: "pr-acc", ChatID: "chat-new", ItemID: ""})
	if emptyItemErr != nil {
		t.Fatalf("UpsertSession(空商品): %v", emptyItemErr)
	}
	assertProactiveBuyerRole(t, loadProactiveRoleRow(t, store, "chat-new"), "空商品 UpsertSession 后")

	// incomingSession 是携带另一商品标识的入站消息所属会话。
	incomingSession := ChatSession{CookieID: "pr-acc", ChatID: "chat-new", BuyerID: "seller-9", ItemID: "item-sync-in", ItemTitle: "同步商品"}
	// incoming、created、saveErr 分别保存入站消息落库结果、是否新建与失败原因。
	incoming, created, saveErr := store.Chats.SaveMessage(ctx, incomingSession, ChatMessage{
		CookieID: "pr-acc", ChatID: "chat-new", MessageKey: "msg-in-1", Direction: "incoming", MessageType: "text", Content: "在的", SentAt: time.Now().UTC().UnixMilli(),
	}, true)
	if saveErr != nil {
		t.Fatalf("SaveMessage(入站): %v", saveErr)
	}
	if !created || incoming == nil || incoming.ID == 0 {
		t.Fatalf("入站消息应新建落库，created=%v", created)
	}
	assertProactiveBuyerRole(t, loadProactiveRoleRow(t, store, "chat-new"), "入站 SaveMessage 后")

	// outgoingSession 是携带空商品标识的出站消息所属会话。
	outgoingSession := ChatSession{CookieID: "pr-acc", ChatID: "chat-new", BuyerID: "seller-9", ItemID: ""}
	// outgoing、outCreated、outErr 分别保存出站消息落库结果、是否新建与失败原因。
	outgoing, outCreated, outErr := store.Chats.SaveMessage(ctx, outgoingSession, ChatMessage{
		CookieID: "pr-acc", ChatID: "chat-new", MessageKey: "msg-out-1", Direction: "outgoing", MessageType: "text", Content: "想了解一下成色", SentAt: time.Now().UTC().UnixMilli(),
	}, false)
	if outErr != nil {
		t.Fatalf("SaveMessage(出站): %v", outErr)
	}
	if !outCreated || outgoing == nil || outgoing.ID == 0 {
		t.Fatalf("出站消息应新建落库，created=%v", outCreated)
	}
	assertProactiveBuyerRole(t, loadProactiveRoleRow(t, store, "chat-new"), "出站 SaveMessage 后")

	// sessionCtx 保存通过采购助手仓储读取的会话身份摘要，验证与 SQL 快照一致。
	sessionCtx, ctxErr := store.BuyerAssistant.SessionContext(ctx, "pr-acc", "chat-new")
	if ctxErr != nil {
		t.Fatalf("SessionContext: %v", ctxErr)
	}
	if sessionCtx.AccountRole != "buyer" || sessionCtx.AutoReplyMode != "manual" || sessionCtx.SellerUserID != "seller-9" || sessionCtx.BuyerUserID != "10001" || sessionCtx.PeerUserID != "seller-9" {
		t.Fatalf("SessionContext 角色不一致: %+v", sessionCtx)
	}
}

// TestMarkProactiveBuyerSessionKeepsExistingSummary 验证已存在普通会话被标记为买家角色后，对端昵称、商品标题与消息摘要不被清空。
func TestMarkProactiveBuyerSessionKeepsExistingSummary(t *testing.T) {
	// store 是预置账号行的隔离仓储。
	store := newProactiveRoleTestStore(t)
	// ctx、cancel 限制测试整体运行时间。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// seedErr 保存建立普通未知角色会话时的失败原因，该会话带有昵称、标题与摘要。
	seedErr := store.Chats.UpsertSession(ctx, ChatSession{
		CookieID: "pr-acc", ChatID: "chat-existing", BuyerID: "seller-9", BuyerName: "卖家小九", ItemID: "item-1", ItemTitle: "九成新键盘",
		LastMessage: "上次聊到价格", LastMessageAt: time.Now().UTC().UnixMilli(),
	})
	if seedErr != nil {
		t.Fatalf("UpsertSession(seed): %v", seedErr)
	}
	// before 保存标记前的会话快照，确认初始角色为 unknown 且来源为空。
	before := loadProactiveRoleRow(t, store, "chat-existing")
	if before.accountRole != "unknown" || before.roleSource != "" {
		t.Fatalf("初始角色应为 unknown 且来源为空，实际 %+v", before)
	}

	// err 保存把已有会话标记为主动开聊买家角色的失败原因。
	if err := store.Chats.MarkProactiveBuyerSession(ctx, "pr-acc", "chat-existing", "item-1", "10001", "seller-9", "seller-9"); err != nil {
		t.Fatalf("MarkProactiveBuyerSession: %v", err)
	}
	// after 保存标记后的会话快照。
	after := loadProactiveRoleRow(t, store, "chat-existing")
	assertProactiveBuyerRole(t, after, "已有会话标记后")
	if after.buyerName != "卖家小九" || after.itemTitle != "九成新键盘" || after.lastMessage != "上次聊到价格" {
		t.Fatalf("标记不应清空昵称/标题/摘要，实际 name=%q title=%q last=%q", after.buyerName, after.itemTitle, after.lastMessage)
	}

	// markEmptyItemErr 保存以空商品标识再次标记时的失败原因，验证 role_item_id 保留原值。
	markEmptyItemErr := store.Chats.MarkProactiveBuyerSession(ctx, "pr-acc", "chat-existing", "", "10001", "seller-9", "seller-9")
	if markEmptyItemErr != nil {
		t.Fatalf("空商品标记: %v", markEmptyItemErr)
	}
	// emptyItemRow 保存空商品标记后的会话快照，角色商品不应被清空。
	emptyItemRow := loadProactiveRoleRow(t, store, "chat-existing")
	if emptyItemRow.roleItemID != "item-1" {
		t.Fatalf("空商品标记不应清空 role_item_id，实际 %q", emptyItemRow.roleItemID)
	}
}

// TestMarkProactiveBuyerSessionRejectsInvalidInput 验证空账号/会话标识、未初始化仓储与不存在账号时拒绝写入角色。
func TestMarkProactiveBuyerSessionRejectsInvalidInput(t *testing.T) {
	// store 是预置账号行的隔离仓储。
	store := newProactiveRoleTestStore(t)
	// ctx、cancel 限制测试整体运行时间。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// cases 列出应被拒绝的空白标识组合。
	cases := []struct {
		// name 是当前用例名称。
		name string
		// cookieID 是账号标识入参。
		cookieID string
		// chatID 是会话标识入参。
		chatID string
	}{{"空账号", "", "chat-x"}, {"空会话", "pr-acc", ""}, {"纯空白账号", "   ", "chat-x"}, {"纯空白会话", "pr-acc", "  \t "}}
	// c 是当前待验证的空白标识组合。
	for _, c := range cases {
		// err 保存空白标识调用标记方法时的返回值。
		err := store.Chats.MarkProactiveBuyerSession(ctx, c.cookieID, c.chatID, "item-1", "10001", "seller-9", "seller-9")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s 应返回 ErrNotFound，实际 %v", c.name, err)
		}
	}

	// nilStore 是未初始化的聊天仓储，用于验证 nil 接收者安全返回。
	var nilStore *ChatStore
	// nilStoreErr 保存 nil 仓储调用标记方法时的返回值。
	nilStoreErr := nilStore.MarkProactiveBuyerSession(ctx, "pr-acc", "chat-x", "item-1", "10001", "seller-9", "seller-9")
	if !errors.Is(nilStoreErr, ErrNotFound) {
		t.Fatalf("nil 仓储应返回 ErrNotFound，实际 %v", nilStoreErr)
	}
	// nilDBErr 保存数据库句柄为空时调用标记方法时的返回值。
	nilDBErr := (&ChatStore{DB: nil}).MarkProactiveBuyerSession(ctx, "pr-acc", "chat-x", "item-1", "10001", "seller-9", "seller-9")
	if !errors.Is(nilDBErr, ErrNotFound) {
		t.Fatalf("nil DB 应返回 ErrNotFound，实际 %v", nilDBErr)
	}

	// fkErr 保存对不存在账号写入主动开聊角色时的失败原因，外键约束应使其非空。
	fkErr := store.Chats.MarkProactiveBuyerSession(ctx, "missing-acc", "chat-x", "item-1", "10001", "seller-9", "seller-9")
	if fkErr == nil {
		t.Fatal("不存在的 cookie_id 应触发外键错误")
	}
	// count 保存不存在账号下意外写入的会话行数，必须为 0。
	var count int
	// countErr 保存会话行数统计失败原因。
	countErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM chat_sessions WHERE cookie_id='missing-acc'`).Scan(&count)
	if countErr != nil {
		t.Fatalf("统计会话: %v", countErr)
	}
	if count != 0 {
		t.Fatalf("不存在的账号不应留下会话行，实际 %d 条", count)
	}
}

// TestMarkProactiveBuyerSessionNormalizesIdentifiers 验证账号、会话与身份标识的首尾空白在写入前被归一化。
func TestMarkProactiveBuyerSessionNormalizesIdentifiers(t *testing.T) {
	// store 是预置账号行的隔离仓储。
	store := newProactiveRoleTestStore(t)
	// ctx、cancel 限制测试整体运行时间。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// err 保存带首尾空白的标识调用标记方法时的失败原因。
	err := store.Chats.MarkProactiveBuyerSession(ctx, " pr-acc ", " chat-trim ", " item-1 ", " 10001 ", " seller-9 ", " seller-9 ")
	if err != nil {
		t.Fatalf("MarkProactiveBuyerSession: %v", err)
	}
	// row 保存归一化标识写入后的会话快照。
	row := loadProactiveRoleRow(t, store, "chat-trim")
	assertProactiveBuyerRole(t, row, "空白归一化后")
	if strings.TrimSpace(row.roleItemID) != row.roleItemID {
		t.Fatalf("role_item_id 应已去除空白，实际 %q", row.roleItemID)
	}
}
