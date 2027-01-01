package db

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestAISalesStateStoreLifecycle 验证会话销售记忆的读取未命中、版本递增写入、创建时间保留与空 JSON 归一。
func TestAISalesStateStoreLifecycle(t *testing.T) {
	// store 是已完成全量迁移的临时 SQLite 仓储；cleanup 负责关闭底层连接池。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 控制本用例全部数据库读写。
	ctx := context.Background()
	// _, missingErr 验证未写入时按唯一键查询返回 ErrNotFound。
	_, missingErr := store.AISalesState.Get(ctx, "cid", "chat-1", "item-1")
	if !errors.Is(missingErr, ErrNotFound) {
		t.Fatalf("未命中应返回 ErrNotFound，实际 %v", missingErr)
	}
	// initial 是不带可选 JSON 文本的首轮记忆，验证空串自动落为 []。
	initial := AISalesSessionState{CookieID: "cid", ChatID: "chat-1", ItemID: "item-1", Stage: "inquiry", Summary: "初次询价"}
	// upsertInitialErr 保存首次写入会话销售记忆的持久化结果。
	upsertInitialErr := store.AISalesState.Upsert(ctx, initial)
	if upsertInitialErr != nil {
		t.Fatalf("首次写入失败: %v", upsertInitialErr)
	}
	// created 保存首次落库后的记忆行，供后续校验版本与创建时间。
	created, err := store.AISalesState.Get(ctx, "cid", "chat-1", "item-1")
	if err != nil {
		t.Fatalf("读取首次记忆失败: %v", err)
	}
	if created.Version != 1 || created.CreatedAtUnix <= 0 || created.UpdatedAtUnix <= 0 {
		t.Fatalf("首次写入版本与时间戳异常: %+v", created)
	}
	if created.BuyerNeedsJSON != "[]" || created.ConcernsJSON != "[]" || created.UnresolvedQuestionsJSON != "[]" || created.ConfirmedFactsJSON != "[]" {
		t.Fatalf("空列表字段必须归一为 []: %+v", created)
	}
	// updated 携带旧版本号再次写入，验证版本递增且创建时间不被覆盖。
	updated := *created
	updated.BuyerNeedsJSON = NormalizeAISalesStringList([]string{"想买来送礼"})
	updated.LastBuyerOfferCents = 8800
	updated.Summary = "买家预算约 90 元"
	// upsertUpdatedErr 保存第二次更新会话销售记忆的持久化结果。
	upsertUpdatedErr := store.AISalesState.Upsert(ctx, updated)
	if upsertUpdatedErr != nil {
		t.Fatalf("更新记忆失败: %v", upsertUpdatedErr)
	}
	// reloaded 保存更新后的最新记忆。
	reloaded, err := store.AISalesState.Get(ctx, "cid", "chat-1", "item-1")
	if err != nil {
		t.Fatalf("重新读取记忆失败: %v", err)
	}
	if reloaded.Version != 2 || reloaded.CreatedAtUnix != created.CreatedAtUnix || reloaded.LastBuyerOfferCents != 8800 {
		t.Fatalf("更新后版本、创建时间或出价异常: %+v", reloaded)
	}
}

// TestAISalesStringListHelpers 验证列表 JSON 序列化与容错解析对 nil、空串和脏数据的处理。
func TestAISalesStringListHelpers(t *testing.T) {
	if NormalizeAISalesStringList(nil) != "[]" {
		t.Fatal("nil 切片应编码为 []")
	}
	// encoded 是正常字符串切片的编码结果。
	encoded := NormalizeAISalesStringList([]string{"成色", "发货"})
	// parsed 是反序列化回读的结果。
	parsed := ParseAISalesStringList(encoded)
	if len(parsed) != 2 || parsed[0] != "成色" || parsed[1] != "发货" {
		t.Fatalf("往返结果不一致: %v", parsed)
	}
	// raw 是各类非法或空输入样本。
	for _, raw := range []string{"", "   ", "null", "{broken", `{"a":1}`} {
		// got 是容错解析输出，必须为非 nil 空切片。
		got := ParseAISalesStringList(raw)
		if got == nil || len(got) != 0 {
			t.Fatalf("非法输入 %q 应返回非 nil 空切片，实际 %#v", raw, got)
		}
	}
}

// TestAIReplySalesStrategyPersistence 验证 SalesStrategy 在 Upsert/Get/ListForUser/SalesStrategy 中的读写与默认归一。
func TestAIReplySalesStrategyPersistence(t *testing.T) {
	// store 是已完成迁移的临时仓储。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 控制数据库操作生命周期。
	ctx := context.Background()
	// userID 是拥有测试账号的管理员用户主键；cookieID 是对应的账号标识。
	userID, cookieID := seedAccount(t, store)
	// defaultStrategy 验证尚未写入配置行时的默认策略。
	defaultStrategy, err := store.AIReply.SalesStrategy(ctx, cookieID)
	if err != nil || defaultStrategy != "standard" {
		t.Fatalf("无配置行默认策略应为 standard，实际 %q err=%v", defaultStrategy, err)
	}
	// settings 初始不传 SalesStrategy，验证空值落库归一为 standard。
	settings := AIReplySettings{AIEnabled: true, MaxDiscountPercent: 10, MaxDiscountAmount: 20, MaxBargainRounds: 3, AIMode: "full_service"}
	// upsertDefaultErr 保存空策略账号配置的落库结果。
	upsertDefaultErr := store.AIReply.UpsertSettings(ctx, cookieID, settings)
	if upsertDefaultErr != nil {
		t.Fatalf("写入默认策略配置失败: %v", upsertDefaultErr)
	}
	// loaded 保存回读的账号配置。
	loaded, err := store.AIReply.Get(ctx, cookieID)
	if err != nil || loaded.SalesStrategy != "standard" {
		t.Fatalf("空策略应归一为 standard: %+v err=%v", loaded, err)
	}
	// settings 切换为 smart_sales 并附带 APIKey，验证列表接口不回传密钥。
	settings.SalesStrategy = "smart_sales"
	settings.APIKey = "test-secret-key-should-not-leak"
	// upsertSmartErr 保存切换为 smart_sales 策略配置的落库结果。
	upsertSmartErr := store.AIReply.UpsertSettings(ctx, cookieID, settings)
	if upsertSmartErr != nil {
		t.Fatalf("写入 smart_sales 配置失败: %v", upsertSmartErr)
	}
	// strategy 验证轻量列查询直接返回已存策略。
	strategy, err := store.AIReply.SalesStrategy(ctx, cookieID)
	if err != nil || strategy != "smart_sales" {
		t.Fatalf("SalesStrategy 列查询异常: %q err=%v", strategy, err)
	}
	// rows 保存按用户列出的配置，APIKey 必须为空。
	rows, err := store.AIReply.ListForUser(ctx, userID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("ListForUser 异常: len=%d err=%v", len(rows), err)
	}
	if rows[0].SalesStrategy != "smart_sales" || strings.TrimSpace(rows[0].APIKey) != "" {
		t.Fatalf("ListForUser 策略或密钥边界异常: strategy=%q apiKeyLen=%d", rows[0].SalesStrategy, len(rows[0].APIKey))
	}
	// blank 模拟历史空串列值，验证 Get 归一为 standard。
	// _, blankUpdateErr 保存把策略列改为空串的 SQL 执行结果。
	_, blankUpdateErr := store.DB.ExecContext(ctx, `UPDATE ai_reply_settings SET sales_strategy='' WHERE cookie_id=?`, cookieID)
	if blankUpdateErr != nil {
		t.Fatalf("构造空策略列失败: %v", blankUpdateErr)
	}
	// blankRow 保存空串列回读后的配置。
	blankRow, err := store.AIReply.Get(ctx, cookieID)
	if err != nil || blankRow.SalesStrategy != "standard" {
		t.Fatalf("空串列应归一为 standard: %+v err=%v", blankRow, err)
	}
}

// TestChatStoreIsAutoReplyAllowed 验证会话自动回复模式只读复核在无会话行、auto 与 manual 下的返回值。
func TestChatStoreIsAutoReplyAllowed(t *testing.T) {
	// store 是已完成迁移的临时仓储。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 控制数据库读写。
	ctx := context.Background()
	// _, cookieID 是已落库的测试账号标识。
	_, cookieID := seedAccount(t, store)
	// missingAllowed 验证无会话行时默认允许自动回复。
	missingAllowed, err := store.Chats.IsAutoReplyAllowed(ctx, cookieID, "chat-auto")
	if err != nil || !missingAllowed {
		t.Fatalf("无会话行应允许自动回复: allowed=%v err=%v", missingAllowed, err)
	}
	// sessionInsertErr 保存写入默认 auto 会话行的结果。
	sessionInsertErr := store.Chats.UpsertSession(ctx, ChatSession{CookieID: cookieID, ChatID: "chat-auto", BuyerID: "buyer-1"})
	if sessionInsertErr != nil {
		t.Fatalf("写入会话行失败: %v", err)
	}
	// autoAllowed 验证默认 auto 模式返回 true。
	autoAllowed, err := store.Chats.IsAutoReplyAllowed(ctx, cookieID, "chat-auto")
	if err != nil || !autoAllowed {
		t.Fatalf("auto 模式应允许自动回复: allowed=%v err=%v", autoAllowed, err)
	}
	// _, manualUpdateErr 保存把会话切换为人工接管模式的 SQL 执行结果。
	_, manualUpdateErr := store.DB.ExecContext(ctx, `UPDATE chat_sessions SET auto_reply_mode='manual' WHERE cookie_id=? AND chat_id=?`, cookieID, "chat-auto")
	if manualUpdateErr != nil {
		t.Fatalf("切换 manual 模式失败: %v", manualUpdateErr)
	}
	// manualAllowed 验证 manual 模式返回 false 且不报错。
	manualAllowed, err := store.Chats.IsAutoReplyAllowed(ctx, cookieID, "chat-auto")
	if err != nil || manualAllowed {
		t.Fatalf("manual 模式应禁止自动回复: allowed=%v err=%v", manualAllowed, err)
	}
}
