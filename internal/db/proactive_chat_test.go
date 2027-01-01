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

// TestProactiveChatQuotaCheckRiskBlockAndNormalization 验证前置预检、风控落库熔断、平台拒绝计入配额及 @goofish 归一化。
func TestProactiveChatQuotaCheckRiskBlockAndNormalization(t *testing.T) {
	// ctx 是本次测试的数据库操作上下文。
	ctx := context.Background()
	// database、dialect、err 是打开并迁移后的临时 SQLite 数据库连接与方言。
	database, dialect, err := Open(ctx, filepath.Join(t.TempDir(), "proactive_quota.db"))
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	defer database.Close()
	// store 是绑定临时 SQLite 数据库的仓储入口。
	store := NewStore(database, dialect)
	// baseUnix 是固定的基准测试时间（Unix 秒）。
	baseUnix := int64(1700100000)

	// checkErr 确认空库时 CheckQuota 放行。
	if checkErr := store.ProactiveChat.CheckQuota(ctx, "acc-q", baseUnix, ProactiveChatPolicy{}); checkErr != nil {
		t.Fatalf("空库前置预检应放行，实际: %v", checkErr)
	}

	// localFail、localErr 创建一条本地离线失败记录，验证其不占用冷却/小时/日配额。
	localFail, localErr := store.ProactiveChat.Reserve(ctx, ProactiveChatReserveInput{
		UserID: 1, CookieID: "acc-q", ItemID: "item-local", SellerID: "seller-local@goofish",
		RequestKey: "req-local", NowUnix: baseUnix,
	})
	if localErr != nil || localFail.Record.SellerID != "seller-local" {
		t.Fatalf("预留应归一化 @goofish 并成功: res=%+v err=%v", localFail, localErr)
	}
	// markLocalErr 将该记录更新为本地离线失败。
	if markLocalErr := store.ProactiveChat.UpdateStatus(ctx, localFail.Record.ID, ProactiveChatStatusFailed, "", "", "account_offline", baseUnix+1); markLocalErr != nil {
		t.Fatalf("标记本地离线失败异常: %v", markLocalErr)
	}
	// afterLocalErr 验证本地离线失败不会触发冷却拦截。
	if afterLocalErr := store.ProactiveChat.CheckQuota(ctx, "acc-q", baseUnix+2, ProactiveChatPolicy{}); afterLocalErr != nil {
		t.Fatalf("本地离线失败不应计入配额，实际: %v", afterLocalErr)
	}

	// rejected、rejErr 创建一条被平台明确拒绝的记录，验证其计入冷却配额。
	rejected, rejErr := store.ProactiveChat.Reserve(ctx, ProactiveChatReserveInput{
		UserID: 1, CookieID: "acc-q", ItemID: "item-rej", SellerID: "seller-rej@GOOFISH",
		RequestKey: "req-rej", NowUnix: baseUnix + 5,
	})
	if rejErr != nil || rejected.Record.SellerID != "seller-rej" {
		t.Fatalf("预留应大小写不敏感归一化 @GOOFISH: res=%+v err=%v", rejected, rejErr)
	}
	// markRejErr 将该记录标记为平台明确拒绝。
	if markRejErr := store.ProactiveChat.UpdateStatus(ctx, rejected.Record.ID, ProactiveChatStatusFailed, "cid-rej@goofish", "", ProactiveChatErrorPlatformRejected, baseUnix+6); markRejErr != nil {
		t.Fatalf("标记平台拒绝状态异常: %v", markRejErr)
	}
	// loadedRej、loadRejErr 验证会话 ID 中的 @goofish 也被归一化。
	loadedRej, loadRejErr := store.ProactiveChat.GetByRequestKey(ctx, 1, "req-rej")
	if loadRejErr != nil || loadedRej.ChatID != "cid-rej" {
		t.Fatalf("期望 ChatID 已归一化为 cid-rej: rec=%+v err=%v", loadedRej, loadRejErr)
	}
	// cooldownErr 验证 platform_rejected 会触发账号冷却拦截。
	if cooldownErr := store.ProactiveChat.CheckQuota(ctx, "acc-q", baseUnix+10, ProactiveChatPolicy{}); !errors.Is(cooldownErr, ErrProactiveChatCooldown) {
		t.Fatalf("platform_rejected 应计入冷却配额，实际: %v", cooldownErr)
	}

	// busy 是独立的拥堵记录，用于核对跨仓储实例剩余时间和到期边界。
	busy := ProactiveChatRiskBlockInput{UserID: 1, CookieID: "acc-q", ItemID: "item-busy", RequestKey: "req-busy", ErrorKind: "detail_busy", NowUnix: baseUnix + 15}
	// saveErr 验证冷却写入成功后再重建仓储。
	if _, saveErr := store.ProactiveChat.RecordRiskBlock(ctx, busy); saveErr != nil {
		t.Fatal(saveErr)
	}
	// reopened 不共享原仓储内存，所有期限必须来自数据库。
	reopened := NewStore(database, dialect).ProactiveChat
	// block 用于检查最晚到期记录的类型和剩余秒数。
	var block *ProactiveChatBlock
	// beforeErr 对应到期前一秒的预检。
	if beforeErr := reopened.CheckQuota(ctx, "acc-q", baseUnix+314, ProactiveChatPolicy{}); !errors.As(beforeErr, &block) || block.Kind != "detail_busy" || block.Seconds != 1 {
		t.Fatal("短冷却倒计时错误")
	}
	// afterErr 验证到期不多拦截一秒。
	if afterErr := reopened.CheckQuota(ctx, "acc-q", baseUnix+315, ProactiveChatPolicy{}); afterErr != nil {
		t.Fatal(afterErr)
	}
	// riskRec、riskErr 验证前置风控通过 RecordRiskBlock 立即落库熔断。
	riskRec, riskErr := store.ProactiveChat.RecordRiskBlock(ctx, ProactiveChatRiskBlockInput{
		UserID: 1, CookieID: "acc-q", ItemID: "item-risk", SellerID: "seller-risk@goofish",
		RequestKey: "req-risk", ErrorKind: "risk_verification", NowUnix: baseUnix + 20,
	})
	if riskErr != nil || riskRec.Status != ProactiveChatStatusBlockedRisk || riskRec.SellerID != "seller-risk" {
		t.Fatalf("RecordRiskBlock 落库异常: rec=%+v err=%v", riskRec, riskErr)
	}
	// blockedErr 验证熔断记录写入后 CheckQuota 立即返回风控熔断。
	if blockedErr := store.ProactiveChat.CheckQuota(ctx, "acc-q", baseUnix+25, ProactiveChatPolicy{}); !errors.Is(blockedErr, ErrProactiveChatRiskBlocked) {
		t.Fatalf("期望 CheckQuota 返回风控熔断，实际: %v", blockedErr)
	}
	// mixedErr 验证短冷却与安全验证并存时仍按完整期限阻断。
	if mixedErr := reopened.CheckQuota(ctx, "acc-q", baseUnix+25, ProactiveChatPolicy{}); !errors.As(mixedErr, &block) || block.Kind != "risk_verification" || block.Seconds != 86395 {
		t.Fatal("安全验证熔断期限错误")
	}
	busy.RequestKey, busy.ItemID = "req-risk", "item-risk"
	// conflictErr 防止并发响应把已经生效的验证阻断改成短冷却。
	if _, conflictErr := store.ProactiveChat.RecordRiskBlock(ctx, busy); !errors.Is(conflictErr, ErrProactiveChatDuplicate) {
		t.Fatal("短冷却不能覆盖安全验证")
	}
	// updatedRisk、updateRiskErr 验证相同 user_id + request_key 会更新既有熔断记录而非冲突失败。
	updatedRisk, updateRiskErr := store.ProactiveChat.RecordRiskBlock(ctx, ProactiveChatRiskBlockInput{
		UserID: 1, CookieID: "acc-q", ItemID: "item-risk", SellerID: "seller-risk",
		RequestKey: "req-risk", ErrorKind: "session_expired", NowUnix: baseUnix + 30,
	})
	if updateRiskErr != nil || updatedRisk.ID != riskRec.ID || updatedRisk.ErrorKind != "session_expired" {
		t.Fatalf("同 request_key 更新熔断记录异常: rec=%+v err=%v", updatedRisk, updateRiskErr)
	}
}

// TestFindExistingSessionByPeerAndItem 验证用户归属隔离、排除卖家角色与 @goofish 后缀兼容查询。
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
	// upsertErr 插入带 @goofish 后缀对端 ID 的历史会话（account_role 默认为 unknown）。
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
	// sellerRoleErr 插入己方作为卖家的同商品会话（经 SaveMessage 持久化角色字段），验证不会误命中主动开聊。
	if _, _, sellerRoleErr := store.Chats.SaveMessage(ctx, ChatSession{
		CookieID: "acc-1", ChatID: "cid-seller", BuyerID: "buyer-55", ItemID: "item-own",
		AccountRole: "seller", BuyerUserID: "buyer-55", SellerUserID: "self-1", RoleItemID: "item-own",
		LastMessage: "在吗", LastMessageAt: 1700000000100,
	}, ChatMessage{
		CookieID: "acc-1", ChatID: "cid-seller", MessageKey: "mk-seller-1",
		Direction: "incoming", SenderID: "buyer-55", MessageType: "text", Content: "在吗",
		Status: "sent", SentAt: 1700000000100,
	}, false); sellerRoleErr != nil {
		t.Fatalf("插入卖家角色会话失败: %v", sellerRoleErr)
	}
	// ownErr 校验己方作为卖家的同商品会话不会被查询为可复用目标。
	if _, ownErr := store.Chats.FindExistingSessionByPeerAndItem(ctx, 7, "acc-1", "self-1", "item-own"); !errors.Is(ownErr, ErrNotFound) {
		t.Fatalf("己方作为卖家的会话不应被复用，实际: %v", ownErr)
	}
	// buyerRoleErr 插入明确标记为 buyer 的主动开聊会话，验证按 seller_user_id 精确命中。
	if _, _, buyerRoleErr := store.Chats.SaveMessage(ctx, ChatSession{
		CookieID: "acc-1", ChatID: "cid-buyer", BuyerID: "target-77", ItemID: "item-buy",
		AccountRole: "buyer", BuyerUserID: "self-1", SellerUserID: "target-77@goofish", RoleItemID: "item-buy",
		RoleSource: "proactive_outreach", AutoReplyMode: "manual",
		LastMessage: "还在吗", LastMessageAt: 1700000000200,
	}, ChatMessage{
		CookieID: "acc-1", ChatID: "cid-buyer", MessageKey: "mk-buyer-1",
		Direction: "outgoing", SenderID: "self-1", MessageType: "text", Content: "还在吗",
		Status: "sent", SentAt: 1700000000200,
	}, false); buyerRoleErr != nil {
		t.Fatalf("插入买家角色会话失败: %v", buyerRoleErr)
	}
	// foundBuyer、findBuyerErr 校验按目标卖家精确命中。
	foundBuyer, findBuyerErr := store.Chats.FindExistingSessionByPeerAndItem(ctx, 7, "acc-1", "target-77", "item-buy")
	if findBuyerErr != nil || foundBuyer == nil || foundBuyer.ChatID != "cid-buyer" {
		t.Fatalf("期望命中 buyer 角色会话: found=%+v err=%v", foundBuyer, findBuyerErr)
	}
	// otherErr 验证不同用户不可越权读取他人会话。
	if _, otherErr := store.Chats.FindExistingSessionByPeerAndItem(ctx, 8, "acc-1", "seller-99", "item-88"); !errors.Is(otherErr, ErrNotFound) {
		t.Fatalf("跨用户查询应返回 ErrNotFound，实际: %v", otherErr)
	}
}

// TestSaveMessagePersistsProactiveBuyerRoleAndManualMode 验证 SaveMessage 新建会话持久化 buyer 角色与 manual 模式且不被后续更新清空。
func TestSaveMessagePersistsProactiveBuyerRoleAndManualMode(t *testing.T) {
	// ctx 是本次测试的数据库操作上下文。
	ctx := context.Background()
	// database、dialect、err 是打开并迁移后的临时 SQLite 数据库连接与方言。
	database, dialect, err := Open(ctx, filepath.Join(t.TempDir(), "save_msg_role.db"))
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	defer database.Close()
	// store 是绑定临时 SQLite 数据库的仓储入口。
	store := NewStore(database, dialect)
	// userErr 创建测试用户。
	if _, userErr := store.DB.ExecContext(ctx, `INSERT INTO users (id, username, email, password_hash) VALUES (?, ?, ?, ?)`, int64(9), "role-owner", "role@example.invalid", "hash"); userErr != nil {
		t.Fatalf("插入测试用户失败: %v", userErr)
	}
	// cookieErr 创建测试账号。
	if _, cookieErr := store.DB.ExecContext(ctx, `INSERT INTO cookies (id, user_id, value) VALUES (?, ?, ?)`, "acc-role", int64(9), "dummy"); cookieErr != nil {
		t.Fatalf("插入测试账号失败: %v", cookieErr)
	}
	// session 是主动开聊新建的买家会话元数据。
	session := ChatSession{
		CookieID: "acc-role", ChatID: "cid-proactive-1", BuyerID: "seller-42", ItemID: "item-42",
		AccountRole: "buyer", BuyerUserID: "self-9", SellerUserID: "seller-42",
		RoleItemID: "item-42", RoleSource: "proactive_outreach", AutoReplyMode: "manual",
		LastMessage: "你好", LastMessageAt: 1700000001000,
	}
	// firstMsg 是首条主动开聊外发消息。
	firstMsg := ChatMessage{
		CookieID: "acc-role", ChatID: "cid-proactive-1", MessageKey: "mk-1",
		Direction: "outgoing", SenderID: "self-9", MessageType: "text", Content: "你好",
		Status: "sending", SentAt: 1700000001000,
	}
	// saveErr 执行首次落库。
	if _, _, saveErr := store.Chats.SaveMessage(ctx, session, firstMsg, false); saveErr != nil {
		t.Fatalf("首次 SaveMessage 失败: %v", saveErr)
	}
	// sessions、listErr 读取持久化后的会话列表并校验字段。
	sessions, listErr := store.Chats.ListSessions(ctx, 9, "acc-role", 10)
	if listErr != nil || len(sessions) != 1 {
		t.Fatalf("读取新建会话失败: sessions=%+v err=%v", sessions, listErr)
	}
	// loaded 是新建会话的持久化快照。
	loaded := sessions[0]
	if loaded.AccountRole != "buyer" || loaded.AutoReplyMode != "manual" ||
		loaded.BuyerUserID != "self-9" || loaded.SellerUserID != "seller-42" ||
		loaded.RoleItemID != "item-42" || loaded.RoleSource != "proactive_outreach" {
		t.Fatalf("新建会话角色或模式未按预期持久化: %+v", loaded)
	}
	// secondMsg 是同一商品下的卖家回复，验证不会重置 role_item_id/account_role/auto_reply_mode。
	secondMsg := ChatMessage{
		CookieID: "acc-role", ChatID: "cid-proactive-1", MessageKey: "mk-2",
		Direction: "incoming", SenderID: "seller-42", MessageType: "text", Content: "在的",
		Status: "sent", SentAt: 1700000002000,
	}
	// secondErr 保存同商品续聊消息落库时的数据库错误。
	if _, _, secondErr := store.Chats.SaveMessage(ctx, ChatSession{
		CookieID: "acc-role", ChatID: "cid-proactive-1", BuyerID: "seller-42", ItemID: "item-42",
		LastMessage: "在的", LastMessageAt: 1700000002000,
	}, secondMsg, true); secondErr != nil {
		t.Fatalf("同商品续聊 SaveMessage 失败: %v", secondErr)
	}
	// afterSessions、afterErr 校验后续同商品消息后字段仍保持不变。
	afterSessions, afterErr := store.Chats.ListSessions(ctx, 9, "acc-role", 10)
	if afterErr != nil || len(afterSessions) != 1 {
		t.Fatalf("复读会话失败: sessions=%+v err=%v", afterSessions, afterErr)
	}
	// after 是同商品续聊后的会话快照。
	after := afterSessions[0]
	if after.AccountRole != "buyer" || after.AutoReplyMode != "manual" || after.RoleSource != "proactive_outreach" {
		t.Fatalf("同商品续聊不应清空主动开聊角色与模式: %+v", after)
	}
}

// TestProactiveChatClearRiskBlock 验证管理员解除熔断仅清理目标账号的 blocked_risk 记录且不影响正常外联记录或其他账号。
func TestProactiveChatClearRiskBlock(t *testing.T) {
	// ctx 是本次测试的数据库操作上下文。
	ctx := context.Background()
	// database、dialect、err 是打开并迁移后的临时 SQLite 数据库连接与方言。
	database, dialect, err := Open(ctx, filepath.Join(t.TempDir(), "clear_risk.db"))
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	defer database.Close()
	// store 是绑定临时 SQLite 数据库的仓储入口。
	store := NewStore(database, dialect)
	// baseUnix 是固定基准时间戳（Unix 秒）。
	baseUnix := int64(1700200000)

	// invalidErr 验证空账号标识会被拒绝。
	if _, invalidErr := store.ProactiveChat.ClearRiskBlock(ctx, "   ", baseUnix); invalidErr == nil {
		t.Fatalf("期望空账号返回错误，实际 nil")
	}

	// normalRec、normalErr 写入一条正常已发送记录，解除熔断时必须保留。
	normalRec, normalErr := store.ProactiveChat.Reserve(ctx, ProactiveChatReserveInput{
		UserID: 1, CookieID: "acc-target", ItemID: "item-normal", SellerID: "seller-normal",
		RequestKey: "req-normal", NowUnix: baseUnix,
	})
	if normalErr != nil {
		t.Fatalf("创建正常记录失败: %v", normalErr)
	}
	// sentErr 将正常记录置为已发送状态。
	if sentErr := store.ProactiveChat.UpdateStatus(ctx, normalRec.Record.ID, ProactiveChatStatusSent, "cid-normal", "mk-normal", "", baseUnix+1); sentErr != nil {
		t.Fatalf("更新正常记录状态失败: %v", sentErr)
	}
	// riskRec、riskErr 写入目标账号的 blocked_risk 熔断记录。
	riskRec, riskErr := store.ProactiveChat.RecordRiskBlock(ctx, ProactiveChatRiskBlockInput{
		UserID: 1, CookieID: "acc-target", ItemID: "item-risk", SellerID: "seller-risk",
		RequestKey: "req-risk", ErrorKind: "risk_verification", NowUnix: baseUnix + 2,
	})
	if riskErr != nil {
		t.Fatalf("写入目标账号熔断记录失败: %v", riskErr)
	}
	// otherRiskRec、otherRiskErr 写入另一账号的熔断记录，确保不会被误清。
	otherRiskRec, otherRiskErr := store.ProactiveChat.RecordRiskBlock(ctx, ProactiveChatRiskBlockInput{
		UserID: 1, CookieID: "acc-other", ItemID: "item-other-risk", SellerID: "seller-other",
		RequestKey: "req-other-risk", ErrorKind: "risk_verification", NowUnix: baseUnix + 2,
	})
	if otherRiskErr != nil {
		t.Fatalf("写入其他账号熔断记录失败: %v", otherRiskErr)
	}

	// cleared、clearErr 执行管理员解除目标账号熔断操作。
	cleared, clearErr := store.ProactiveChat.ClearRiskBlock(ctx, "acc-target", baseUnix+10)
	if clearErr != nil || cleared != 1 {
		t.Fatalf("期望仅解除 1 条熔断记录: cleared=%d err=%v", cleared, clearErr)
	}
	// afterClearErr 验证目标账号不再被熔断拦截（仍遵循正常短冷却）。
	if afterClearErr := store.ProactiveChat.CheckQuota(ctx, "acc-target", baseUnix+10, ProactiveChatPolicy{CooldownSeconds: 1}); !errors.Is(afterClearErr, nil) && errors.Is(afterClearErr, ErrProactiveChatRiskBlocked) {
		t.Fatalf("解除后目标账号不应再触发风控熔断: %v", afterClearErr)
	}
	// normalAfter、normalAfterErr 验证正常记录未被修改。
	normalAfter, normalAfterErr := store.ProactiveChat.GetByRequestKey(ctx, 1, "req-normal")
	if normalAfterErr != nil || normalAfter.ID != normalRec.Record.ID || normalAfter.Status != ProactiveChatStatusSent {
		t.Fatalf("正常外联记录应保持 sent: rec=%+v err=%v", normalAfter, normalAfterErr)
	}
	// riskAfter、riskAfterErr 验证熔断记录已转为 risk_cleared 且写入解除原因。
	riskAfter, riskAfterErr := store.ProactiveChat.GetByRequestKey(ctx, 1, "req-risk")
	if riskAfterErr != nil || riskAfter.ID != riskRec.ID || riskAfter.Status != ProactiveChatStatusRiskCleared || riskAfter.ErrorKind != ProactiveChatErrorClearedByAdmin {
		t.Fatalf("熔断记录应更新为 risk_cleared: rec=%+v err=%v", riskAfter, riskAfterErr)
	}
	// otherAfter、otherAfterErr 验证其他账号熔断记录不受影响。
	otherAfter, otherAfterErr := store.ProactiveChat.GetByRequestKey(ctx, 1, "req-other-risk")
	if otherAfterErr != nil || otherAfter.ID != otherRiskRec.ID || otherAfter.Status != ProactiveChatStatusBlockedRisk {
		t.Fatalf("其他账号熔断记录不应受影响: rec=%+v err=%v", otherAfter, otherAfterErr)
	}
	// secondCleared、secondClearErr 验证重复解除具有幂等性并返回 0。
	secondCleared, secondClearErr := store.ProactiveChat.ClearRiskBlock(ctx, "acc-target", baseUnix+20)
	if secondClearErr != nil || secondCleared != 0 {
		t.Fatalf("重复解除应返回 0: cleared=%d err=%v", secondCleared, secondClearErr)
	}
}

// TestProactiveChatRiskBlockAudit 验证解除熔断操作审计写入、倒序查询、账号隔离与空账号拒绝。
func TestProactiveChatRiskBlockAudit(t *testing.T) {
	// ctx 是数据库操作上下文。
	ctx := context.Background()
	// database、dialect、err 打开并迁移临时 SQLite 测试库。
	database, dialect, err := Open(ctx, filepath.Join(t.TempDir(), "risk_audit.db"))
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	defer database.Close()
	// store 是绑定临时 SQLite 数据库的仓储入口。
	store := NewStore(database, dialect)
	// emptyWriteErr 保存空账号写入审计时返回的校验错误。
	if emptyWriteErr := store.ProactiveChat.AppendRiskBlockResetAudit(ctx, 1, "   ", 1, 1700300000); emptyWriteErr == nil {
		t.Fatalf("空账号写入审计应返回错误")
	}
	// emptyListErr 保存空账号查询审计时返回的校验错误。
	if _, emptyListErr := store.ProactiveChat.ListRiskBlockResetAudits(ctx, "   ", 10); emptyListErr == nil {
		t.Fatalf("空账号查询审计应返回错误")
	}
	// firstErr 保存写入首条审计时的错误。
	if firstErr := store.ProactiveChat.AppendRiskBlockResetAudit(ctx, 7, "acc-a", 2, 1700300010); firstErr != nil {
		t.Fatalf("写入首条审计失败: %v", firstErr)
	}
	// secondErr 保存写入第二条审计时的错误。
	if secondErr := store.ProactiveChat.AppendRiskBlockResetAudit(ctx, 9, "acc-a", 0, 1700300020); secondErr != nil {
		t.Fatalf("写入第二条审计失败: %v", secondErr)
	}
	// otherErr 保存写入其他账号审计时的错误。
	if otherErr := store.ProactiveChat.AppendRiskBlockResetAudit(ctx, 8, "acc-b", 1, 1700300030); otherErr != nil {
		t.Fatalf("写入其他账号审计失败: %v", otherErr)
	}
	// listA、listErr 查询目标账号倒序审计记录。
	listA, listErr := store.ProactiveChat.ListRiskBlockResetAudits(ctx, "acc-a", 0)
	if listErr != nil || len(listA) != 2 {
		t.Fatalf("期望返回 acc-a 的 2 条审计: len=%d err=%v", len(listA), listErr)
	}
	if listA[0].OperatorUserID != 9 || listA[0].ClearedCount != 0 || listA[0].CreatedAtUnix != 1700300020 {
		t.Fatalf("首条倒序审计不符: %+v", listA[0])
	}
	if listA[1].OperatorUserID != 7 || listA[1].ClearedCount != 2 || listA[1].CreatedAtUnix != 1700300010 {
		t.Fatalf("第二条倒序审计不符: %+v", listA[1])
	}
}
