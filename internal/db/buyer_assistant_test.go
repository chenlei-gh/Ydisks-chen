package db

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newBuyerAssistantTestStore 创建带用户、账号和两个会话的隔离 SQLite 仓储，分别覆盖 buyer 与 seller 角色。
func newBuyerAssistantTestStore(t *testing.T) (*Store, int64) {
	t.Helper()
	// database、openErr 分别是隔离 SQLite 连接及打开失败原因。
	database, _, openErr := Open(context.Background(), filepath.Join(t.TempDir(), "buyer-assistant.db"))
	if openErr != nil {
		t.Fatalf("Open: %v", openErr)
	}
	t.Cleanup(func() { _ = database.Close() })
	// store 是本轮 DB 测试共享的仓储聚合。
	store := NewStore(database, DialectSQLite)
	if store.BuyerAssistant == nil {
		t.Fatal("Store.BuyerAssistant 未注册")
	}
	// ctx 控制测试数据准备查询。
	ctx := context.Background()
	// err 保存创建采购助手配置所有者用户时的数据库写入失败原因。
	if _, err := store.Users.Create(ctx, "buyer-ai-owner", "buyer-ai@example.test", "test-password-123"); err != nil {
		t.Fatalf("创建用户: %v", err)
	}
	// owner、err 保存测试用户记录与查询结果。
	owner, err := store.Users.GetByUsername(ctx, "buyer-ai-owner")
	if err != nil {
		t.Fatalf("读取用户: %v", err)
	}
	// err 保存写入采购助手测试账号行时的失败原因，该行满足会话外键依赖。
	if err := store.Cookies.Save(ctx, "ba-acc", "unb=10001", owner.ID); err != nil {
		t.Fatalf("保存账号: %v", err)
	}
	// seeds 按目标角色构造 buyer 与 seller 两个会话。
	seeds := []struct {
		chatID string
		role   string
		peer   string
		seller string
	}{{"chat-buyer", "buyer", "seller-9", "seller-9"}, {"chat-seller", "seller", "buyer-8", "10001"}}
	// seed 是当前待写入的会话种子，包含会话标识、账号角色、对端与卖家标识。
	for _, seed := range seeds {
		// upsertErr 保存会话壳写入失败原因。
		upsertErr := store.Chats.UpsertSession(ctx, ChatSession{
			CookieID: "ba-acc", ChatID: seed.chatID, BuyerID: seed.peer, ItemID: "item-1", ItemTitle: "测试商品",
		})
		if upsertErr != nil {
			t.Fatalf("UpsertSession: %v", upsertErr)
		}
		// updateErr 直接写入角色与接管模式，模拟主动开聊或既有会话已确认的持久化事实。
		_, updateErr := database.ExecContext(ctx, `UPDATE chat_sessions SET account_role=?,seller_user_id=?,auto_reply_mode='manual' WHERE cookie_id='ba-acc' AND chat_id=?`, seed.role, seed.seller, seed.chatID)
		if updateErr != nil {
			t.Fatalf("设置会话角色: %v", updateErr)
		}
	}
	return store, owner.ID
}

// buyerAssistantBaseInput 返回合法的开启配置，供各用例按需覆盖字段。
func buyerAssistantBaseInput(userID int64, chatID string) BuyerAssistantSaveInput {
	return BuyerAssistantSaveInput{
		UserID: userID, CookieID: "ba-acc", ChatID: chatID, ItemID: "item-1", PeerUserID: "seller-9",
		GoalPrompt: "确认成色与到手价", FocusPoints: "是否有划痕", BudgetCents: 150000,
		AllowInquiry: true, AllowOffer: false, MaxRounds: 2, MinIntervalMS: 0, TTLHours: 2,
	}
}

// TestBuyerAssistantSaveAndMemory 验证开启、默认保留记忆、显式重置进度与超长文本截断。
func TestBuyerAssistantSaveAndMemory(t *testing.T) {
	// store、userID 是隔离仓储与所有者标识。
	store, userID := newBuyerAssistantTestStore(t)
	// ctx、cancel 限制测试整体运行时间。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// now 固定测试时间戳，便于断言过期与顺延。
	now := time.Now().Unix()
	// created 保存首次开启后的持久化配置。
	created, err := store.BuyerAssistant.SaveActive(ctx, buyerAssistantBaseInput(userID, "chat-buyer"))
	if err != nil {
		t.Fatalf("SaveActive: %v", err)
	}
	if created.Status != BuyerAssistantStatusActive || created.Generation != 1 || created.AllowOffer || !created.AllowInquiry ||
		created.ExpiresAtUnix != now+2*3600 || created.ConfirmedFactsJSON != "[]" {
		t.Fatalf("unexpected initial config: %+v", created)
	}
	// err 保存首次写入确认事实、报价与入站幂等键时的更新失败原因。
	if err := store.BuyerAssistant.UpdateBuyerAssistantFacts(ctx, "ba-acc", "chat-buyer", created.Generation, []string{"无拆修", "箱说全"}, 139900, "已报价", "in-1", now); err != nil {
		t.Fatalf("UpdateBuyerAssistantFacts: %v", err)
	}
	// secondInput 调整目标且不重置进度，验证 facts/报价/已用轮次保留而代数递增。
	secondInput := buyerAssistantBaseInput(userID, "chat-buyer")
	secondInput.GoalPrompt = "  " + strings.Repeat("目", 1100) + "  "
	secondInput.NowUnix = now + 10
	// updated、err 保存调整目标且保留记忆后的最新配置行与写入失败原因。
	updated, err := store.BuyerAssistant.SaveActive(ctx, secondInput)
	if err != nil {
		t.Fatalf("SaveActive second: %v", err)
	}
	if updated.Generation != 2 || updated.Status != BuyerAssistantStatusActive || len([]rune(updated.GoalPrompt)) != 1000 ||
		!strings.Contains(updated.ConfirmedFactsJSON, "无拆修") || updated.QuotedPriceCents != 139900 {
		t.Fatalf("progress was not preserved as expected: %+v", updated)
	}
	// resetInput 显式开启新轮次，验证进度清空。
	resetInput := buyerAssistantBaseInput(userID, "chat-buyer")
	resetInput.ResetProgress = true
	resetInput.NowUnix = now + 20
	// reset、err 保存显式重置进度后的配置行与写入失败原因。
	reset, err := store.BuyerAssistant.SaveActive(ctx, resetInput)
	if err != nil {
		t.Fatalf("SaveActive reset: %v", err)
	}
	if reset.Generation != 3 || reset.ConfirmedFactsJSON != "[]" || reset.QuotedPriceCents != 0 || reset.UsedRounds != 0 {
		t.Fatalf("reset progress failed: %+v", reset)
	}
	// err 保存查询不存在会话时的返回值，预期为 ErrNotFound。
	if _, err := store.BuyerAssistant.Get(ctx, "ba-acc", "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing Get error = %v, want ErrNotFound", err)
	}
}

// TestBuyerAssistantClaimPauseResumeAndRounds 验证入站认领幂等、人工暂停代数幂等、轮次上限与恢复顺延。
func TestBuyerAssistantClaimPauseResumeAndRounds(t *testing.T) {
	// store、userID 是隔离仓储与所有者标识。
	store, userID := newBuyerAssistantTestStore(t)
	// ctx 是测试操作上下文。
	ctx := context.Background()
	// now 是测试基准 Unix 秒。
	now := time.Now().Unix()
	// input 配置最大 2 轮。
	input := buyerAssistantBaseInput(userID, "chat-buyer")
	input.NowUnix = now
	// cfg 保存初始开启配置。
	cfg, err := store.BuyerAssistant.SaveActive(ctx, input)
	if err != nil {
		t.Fatalf("SaveActive: %v", err)
	}
	// firstClaim 验证首次认领成功。
	firstClaim, err := store.BuyerAssistant.ClaimBuyerAssistantInbound(ctx, "ba-acc", "chat-buyer", "msg-1", cfg.Generation, now)
	if err != nil || !firstClaim {
		t.Fatalf("first claim = %v, %v", firstClaim, err)
	}
	// duplicateClaim 验证相同入站键不能重复触发模型。
	duplicateClaim, err := store.BuyerAssistant.ClaimBuyerAssistantInbound(ctx, "ba-acc", "chat-buyer", "msg-1", cfg.Generation, now)
	if err != nil || duplicateClaim {
		t.Fatalf("duplicate claim = %v, %v", duplicateClaim, err)
	}
	// verified 验证认领后仍处于 active 且代数一致。
	verified, err := store.BuyerAssistant.VerifyBuyerAssistantActive(ctx, "ba-acc", "chat-buyer", cfg.Generation, now)
	if err != nil || !verified {
		t.Fatalf("verify active = %v, %v", verified, err)
	}

	// 第一次人工暂停递增代数，第二次相同原因暂停不重复递增。
	// err 保存第一次人工接管暂停写入的失败原因。
	if _, err := store.BuyerAssistant.PauseBuyerAssistantManual(ctx, "ba-acc", "chat-buyer", "manual_takeover", now+1); err != nil {
		t.Fatalf("PauseBuyerAssistantManual: %v", err)
	}
	// afterFirstPause 是第一次人工暂停后的配置行，用于核对代数只递增一次。
	afterFirstPause, _ := store.BuyerAssistant.Get(ctx, "ba-acc", "chat-buyer")
	// err 保存重复人工接管暂停写入的失败原因。
	if _, err := store.BuyerAssistant.PauseBuyerAssistantManual(ctx, "ba-acc", "chat-buyer", "manual_takeover", now+2); err != nil {
		t.Fatalf("PauseBuyerAssistantManual repeat: %v", err)
	}
	// afterSecondPause 是重复暂停后的配置行，用于核对代数保持不变。
	afterSecondPause, _ := store.BuyerAssistant.Get(ctx, "ba-acc", "chat-buyer")
	if afterFirstPause.Generation != cfg.Generation+1 || afterSecondPause.Generation != afterFirstPause.Generation || afterSecondPause.Status != BuyerAssistantStatusPaused {
		t.Fatalf("manual pause generation not idempotent: first=%d second=%d", afterFirstPause.Generation, afterSecondPause.Generation)
	}
	// 旧代数不能被恢复或认领绕过。
	staleClaim, _ := store.BuyerAssistant.ClaimBuyerAssistantInbound(ctx, "ba-acc", "chat-buyer", "msg-2", cfg.Generation, now+3)
	if staleClaim {
		t.Fatal("stale generation must not claim inbound")
	}

	// 过期后恢复应顺延有效期并保留已确认事实。
	// err 保存暂停期间写入确认事实的返回值；该方法仅限 active，暂停期间返回成功但不改写。
	if err := store.BuyerAssistant.UpdateBuyerAssistantFacts(ctx, "ba-acc", "chat-buyer", afterSecondPause.Generation, []string{"顺丰包邮"}, 0, "等待确认", "msg-2", now+4); err != nil {
		// 注意 UpdateBuyerAssistantFacts 仅限 active，暂停期间返回成功但不改写，随后恢复验证。
		t.Fatalf("UpdateBuyerAssistantFacts: %v", err)
	}
	// err 保存直接把配置改成已过期的夹具写入失败原因。
	if _, err := store.BuyerAssistant.DB.ExecContext(ctx, `UPDATE buyer_assistant_sessions SET expires_at_unix=?,confirmed_facts_json='["无暗病"]',status='paused' WHERE cookie_id='ba-acc' AND chat_id='chat-buyer'`, now-10); err != nil {
		t.Fatalf("expire fixture: %v", err)
	}
	// resumed 保存过期配置的恢复结果。
	resumed, err := store.BuyerAssistant.ResumeBuyerAssistant(ctx, "ba-acc", "chat-buyer", 3, now+5)
	if err != nil || !resumed {
		t.Fatalf("ResumeBuyerAssistant = %v, %v", resumed, err)
	}
	// resumedCfg 是恢复后的配置行，用于核对有效期顺延与事实保留。
	resumedCfg, _ := store.BuyerAssistant.Get(ctx, "ba-acc", "chat-buyer")
	if resumedCfg.Status != BuyerAssistantStatusActive || resumedCfg.ExpiresAtUnix != now+5+3*3600 || !strings.Contains(resumedCfg.ConfirmedFactsJSON, "无暗病") {
		t.Fatalf("resume did not extend expiry or preserve facts: %+v", resumedCfg)
	}

	// 两轮发送成功后必须达到 max_rounds 并返回 hasRemaining=false；第 3 次不得超写。
	for round := 1; round <= 2; round++ {
		// remaining 保存本轮成功发送后是否仍有剩余轮次。
		remaining, sendErr := store.BuyerAssistant.RecordBuyerAssistantSent(ctx, "ba-acc", "chat-buyer", resumedCfg.Generation, []string{"无暗病"}, 138800, int64(now)*1000+int64(round), "第几轮", "k", now+int64(round)*10)
		if sendErr != nil {
			t.Fatalf("RecordBuyerAssistantSent round %d: %v", round, sendErr)
		}
		if remaining != (round < 2) {
			t.Fatalf("round %d remaining=%v", round, remaining)
		}
	}
	// extraRemaining、err 保存轮次耗尽后再次登记发送时的返回值，预期无剩余轮次。
	extraRemaining, err := store.BuyerAssistant.RecordBuyerAssistantSent(ctx, "ba-acc", "chat-buyer", resumedCfg.Generation, nil, 0, 0, "", "", now+100)
	if err != nil || extraRemaining {
		t.Fatalf("extra send remaining=%v err=%v", extraRemaining, err)
	}
	// exhaustedCfg 是轮次用尽后的配置行，用于核对已用轮次不超过上限。
	exhaustedCfg, _ := store.BuyerAssistant.Get(ctx, "ba-acc", "chat-buyer")
	if exhaustedCfg.UsedRounds != 2 {
		t.Fatalf("used_rounds=%d want 2", exhaustedCfg.UsedRounds)
	}
	// 轮次已满时入站认领也必须拒绝。
	if claimed, _ := store.BuyerAssistant.ClaimBuyerAssistantInbound(ctx, "ba-acc", "chat-buyer", "msg-after-cap", exhaustedCfg.Generation, now+200); claimed {
		t.Fatal("claim must fail after max_rounds reached")
	}

	// Finish 终态不允许被普通 Pause 或 Resume 覆盖。
	// err 保存收口为 stopped 终态时的写入失败原因。
	if _, err := store.BuyerAssistant.FinishBuyerAssistant(ctx, "ba-acc", "chat-buyer", "stopped", "ai_stop", "结束跟进", "done-1", now+300); err != nil {
		t.Fatalf("FinishBuyerAssistant: %v", err)
	}
	// err 保存对终态配置再次人工暂停时的返回值，预期不报错且不改写状态。
	if _, err := store.BuyerAssistant.PauseBuyerAssistantManual(ctx, "ba-acc", "chat-buyer", "manual_takeover", now+301); err != nil {
		t.Fatalf("Pause on terminal: %v", err)
	}
	// ok 表示终态配置是否被错误恢复，预期为 false。
	if ok, _ := store.BuyerAssistant.ResumeBuyerAssistant(ctx, "ba-acc", "chat-buyer", 1, now+302); ok {
		t.Fatal("stopped config must not be resumed without explicit save")
	}
	// finalCfg 是最终配置行，用于核对终态与摘要未被覆盖。
	finalCfg, _ := store.BuyerAssistant.Get(ctx, "ba-acc", "chat-buyer")
	if finalCfg.Status != BuyerAssistantStatusStopped || finalCfg.Summary != "结束跟进" {
		t.Fatalf("terminal state overwritten: %+v", finalCfg)
	}
}

// TestBuyerAssistantSessionContextAndRecentMessages 验证会话上下文、消息正序、limit 及事实合并上限。
func TestBuyerAssistantSessionContextAndRecentMessages(t *testing.T) {
	// store、_ 是隔离仓储。
	store, _ := newBuyerAssistantTestStore(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// sessionCtx 读取 buyer 会话身份。
	sessionCtx, err := store.BuyerAssistant.SessionContext(ctx, "ba-acc", "chat-buyer")
	if err != nil {
		t.Fatalf("SessionContext: %v", err)
	}
	if sessionCtx.AccountRole != "buyer" || sessionCtx.SellerUserID != "seller-9" || sessionCtx.AutoReplyMode != "manual" {
		t.Fatalf("unexpected session context: %+v", sessionCtx)
	}
	// _, err 保存读取不存在会话身份时的结果；必须返回 ErrNotFound。
	if _, err := store.BuyerAssistant.SessionContext(ctx, "ba-acc", "absent"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SessionContext missing err=%v", err)
	}
	// baseSession 是消息写入所需的会话主键快照。
	baseSession := ChatSession{CookieID: "ba-acc", ChatID: "chat-buyer", ItemID: "item-1"}
	// i 是当前待写入消息的序号，用于交替方向和构造唯一幂等键。
	for i := 0; i < 25; i++ {
		// direction 交替构造双方消息。
		direction := "incoming"
		if i%2 == 1 {
			direction = "outgoing"
		}
		// saveErr 保存第 i 条消息写入失败原因。
		_, _, saveErr := store.Chats.SaveMessage(ctx, baseSession, ChatMessage{
			CookieID: "ba-acc", ChatID: "chat-buyer", MessageKey: "m-" + string(rune('a'+i)), Direction: direction,
			MessageType: "text", Content: "内容-" + string(rune('a'+i)), SentAt: int64(1000 + i),
		}, false)
		if saveErr != nil {
			t.Fatalf("SaveMessage %d: %v", i, saveErr)
		}
	}
	// recent 验证默认取 20 条并按时间正序返回。
	recent, err := store.BuyerAssistant.RecentMessages(ctx, "ba-acc", "chat-buyer", 0)
	if err != nil {
		t.Fatalf("RecentMessages: %v", err)
	}
	if len(recent) != 20 || recent[0].Content != "内容-f" || recent[19].Content != "内容-y" {
		t.Fatalf("recent messages order/limit wrong: len=%d first=%q last=%q", len(recent), recent[0].Content, recent[len(recent)-1].Content)
	}
	// merged 验证空白过滤与存量去重。
	merged := MergeBuyerAssistantFacts(`["A","B"]`, []string{" B ", "", "C", "D"})
	if strings.Join(merged, ",") != "A,B,C,D" {
		t.Fatalf("MergeBuyerAssistantFacts = %v", merged)
	}
	// batch 构造 40 条不同事实验证 30 条上限。
	batch := make([]string, 40)
	// idx 是当前待填充的事实下标。
	for idx := range batch {
		batch[idx] = "事实" + string(rune('a'+idx))
	}
	// capped 是合并后的结果，预期被截断到 30 条。
	if capped := MergeBuyerAssistantFacts("[]", batch); len(capped) != 30 {
		t.Fatalf("facts cap len=%d want 30", len(capped))
	}
}
