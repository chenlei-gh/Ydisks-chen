package db

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// TestProactiveChatReserveAndRateLimits 验证幂等键、目标防重、冷却、小时/日上限与风控熔断行为。
func TestProactiveChatReserveAndRateLimits(t *testing.T) {
	// ctx 是本次测试的数据库操作上下文。
	ctx := context.Background()
	// database、dialect、err 是打开并迁移后的临时 SQLite 数据库连接与方言。
	database, dialect, err := Open(ctx, filepath.Join(t.TempDir(), "proactive.db"))
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	defer database.Close()
	// store 是绑定临时 SQLite 数据库的仓储入口。
	store := NewStore(database, dialect)
	// policy 是便于快速覆盖全部阈值的测试频控策略。
	policy := ProactiveChatPolicy{CooldownSeconds: 60, MaxPerHour: 2, MaxPerDay: 3, RiskCooldownSeconds: 3600}
	// baseUnix 是固定的基准测试时间（Unix 秒）。
	baseUnix := int64(1700000000)

	// first、reserveErr 是首次预留结果及错误。
	first, reserveErr := store.ProactiveChat.Reserve(ctx, ProactiveChatReserveInput{
		UserID: 1, CookieID: "acc-1", ItemID: "item-1", SellerID: "seller-1",
		RequestKey: "req-1", NowUnix: baseUnix, Policy: policy,
	})
	if reserveErr != nil || first.Existing || first.Record.ID <= 0 || first.Record.Status != ProactiveChatStatusReserved {
		t.Fatalf("首次预留应成功: result=%+v err=%v", first, reserveErr)
	}

	// replay、replayErr 验证相同 request_key 返回 Existing=true 且不占用新配额。
	replay, replayErr := store.ProactiveChat.Reserve(ctx, ProactiveChatReserveInput{
		UserID: 1, CookieID: "acc-1", ItemID: "item-1", SellerID: "seller-1",
		RequestKey: "req-1", NowUnix: baseUnix + 1, Policy: policy,
	})
	if replayErr != nil || !replay.Existing || replay.Record.ID != first.Record.ID {
		t.Fatalf("幂等重放应返回既有记录: result=%+v err=%v", replay, replayErr)
	}

	// dupErr 验证同账号同商品同卖家即使换 request_key 也拒绝重复开聊。
	if _, dupErr := store.ProactiveChat.Reserve(ctx, ProactiveChatReserveInput{
		UserID: 1, CookieID: "acc-1", ItemID: "item-1", SellerID: "seller-1",
		RequestKey: "req-dup", NowUnix: baseUnix + 120, Policy: policy,
	}); !errors.Is(dupErr, ErrProactiveChatDuplicate) {
		t.Fatalf("期望目标防重错误，实际: %v", dupErr)
	}

	// cooldownErr 验证冷却窗口内拒绝发起新的主动开聊。
	if _, cooldownErr := store.ProactiveChat.Reserve(ctx, ProactiveChatReserveInput{
		UserID: 1, CookieID: "acc-1", ItemID: "item-2", SellerID: "seller-2",
		RequestKey: "req-2", NowUnix: baseUnix + 30, Policy: policy,
	}); !errors.Is(cooldownErr, ErrProactiveChatCooldown) {
		t.Fatalf("期望冷却间隔错误，实际: %v", cooldownErr)
	}

	// second、secondErr 是冷却期满后第二次预留结果。
	second, secondErr := store.ProactiveChat.Reserve(ctx, ProactiveChatReserveInput{
		UserID: 1, CookieID: "acc-1", ItemID: "item-2", SellerID: "seller-2",
		RequestKey: "req-2", NowUnix: baseUnix + 60, Policy: policy,
	})
	if secondErr != nil || second.Existing {
		t.Fatalf("冷却期满后预留应成功: result=%+v err=%v", second, secondErr)
	}

	// hourErr 验证滚动 1 小时内达到上限后被拒绝。
	if _, hourErr := store.ProactiveChat.Reserve(ctx, ProactiveChatReserveInput{
		UserID: 1, CookieID: "acc-1", ItemID: "item-3", SellerID: "seller-3",
		RequestKey: "req-3", NowUnix: baseUnix + 120, Policy: policy,
	}); !errors.Is(hourErr, ErrProactiveChatHourlyLimit) {
		t.Fatalf("期望每小时上限错误，实际: %v", hourErr)
	}

	// third、thirdErr 验证跨过 1 小时窗口后可发起第 3 次（当日最后一次）。
	third, thirdErr := store.ProactiveChat.Reserve(ctx, ProactiveChatReserveInput{
		UserID: 1, CookieID: "acc-1", ItemID: "item-3", SellerID: "seller-3",
		RequestKey: "req-3", NowUnix: baseUnix + 3601, Policy: policy,
	})
	if thirdErr != nil || third.Existing {
		t.Fatalf("跨过小时窗口后预留应成功: result=%+v err=%v", third, thirdErr)
	}

	// dayErr 验证滚动 24 小时内达到上限后被拒绝。
	if _, dayErr := store.ProactiveChat.Reserve(ctx, ProactiveChatReserveInput{
		UserID: 1, CookieID: "acc-1", ItemID: "item-4", SellerID: "seller-4",
		RequestKey: "req-4", NowUnix: baseUnix + 7200, Policy: policy,
	}); !errors.Is(dayErr, ErrProactiveChatDailyLimit) {
		t.Fatalf("期望每日上限错误，实际: %v", dayErr)
	}

	// updateErr 把第 3 条标记为风控熔断并验证冷却窗口内阻断、窗口后放行。
	if updateErr := store.ProactiveChat.UpdateStatus(ctx, third.Record.ID, ProactiveChatStatusBlockedRisk, "", "", "risk_verification", baseUnix+3605); updateErr != nil {
		t.Fatalf("更新熔断状态失败: %v", updateErr)
	}
	// riskErr 验证风控熔断期间拒绝一切新的预留。
	if _, riskErr := store.ProactiveChat.Reserve(ctx, ProactiveChatReserveInput{
		UserID: 1, CookieID: "acc-1", ItemID: "item-5", SellerID: "seller-5",
		RequestKey: "req-5", NowUnix: baseUnix + 4000, Policy: policy,
	}); !errors.Is(riskErr, ErrProactiveChatRiskBlocked) {
		t.Fatalf("期望风控熔断错误，实际: %v", riskErr)
	}
	// loaded、loadErr 验证 GetByRequestKey 返回最新熔断状态。
	loaded, loadErr := store.ProactiveChat.GetByRequestKey(ctx, 1, "req-3")
	if loadErr != nil || loaded.Status != ProactiveChatStatusBlockedRisk || loaded.ErrorKind != "risk_verification" {
		t.Fatalf("读取更新后记录异常: record=%+v err=%v", loaded, loadErr)
	}
}

// TestFindExistingSessionByPeerAndItem 验证用户归属隔离与 @goofish 后缀兼容查询。
func TestFindExistingSessionByPeerAndItem(t *testing.T) {
	// ctx 是本次测试的数据库操作上下文。
	ctx := context.Background()
	// database、dialect、err 是打开并迁移后的临时 SQLite 数据库连接与方言。
	database, dialect, err := Open(ctx, filepath.Join(t.TempDir(), "chat_lookup.db"))
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	defer database.Close()
	// store 是绑定临时 SQLite 数据库的仓储入口。
	store := NewStore(database, dialect)
	// userErr 先创建账号所属用户，满足 cookies.user_id 外键约束。
	if _, userErr := store.DB.ExecContext(ctx, `INSERT INTO users (id, username, email, password_hash) VALUES (?, ?, ?, ?)`, int64(7), "proactive-owner", "proactive@example.invalid", "hash"); userErr != nil {
		t.Fatalf("插入测试用户失败: %v", userErr)
	}
	// execErr 插入所属用户与测试账号记录（非敏感元数据）。
	if _, execErr := store.DB.ExecContext(ctx, `INSERT INTO cookies (id, user_id, value) VALUES (?, ?, ?)`, "acc-1", int64(7), "dummy"); execErr != nil {
		t.Fatalf("插入测试账号失败: %v", execErr)
	}
	// upsertErr 插入带 @goofish 后缀对端 ID 的会话。
	if upsertErr := store.Chats.UpsertSession(ctx, ChatSession{
		CookieID: "acc-1", ChatID: "cid-100", BuyerID: "seller-99@goofish", ItemID: "item-88",
		ItemTitle: "测试商品", LastMessage: "你好", LastMessageAt: 1700000000000,
	}); upsertErr != nil {
		t.Fatalf("插入测试会话失败: %v", upsertErr)
	}
	// found、findErr 用裸 seller ID 查询应命中会话。
	found, findErr := store.Chats.FindExistingSessionByPeerAndItem(ctx, 7, "acc-1", "seller-99", "item-88")
	if findErr != nil || found == nil || found.ChatID != "cid-100" {
		t.Fatalf("期望命中既有会话: found=%+v err=%v", found, findErr)
	}
	// otherErr 验证不同用户不可越权读取他人会话。
	if _, otherErr := store.Chats.FindExistingSessionByPeerAndItem(ctx, 8, "acc-1", "seller-99", "item-88"); !errors.Is(otherErr, ErrNotFound) {
		t.Fatalf("跨用户查询应返回 ErrNotFound，实际: %v", otherErr)
	}
}
