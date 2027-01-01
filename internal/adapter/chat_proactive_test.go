package adapter

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
	"xianyu-go/internal/xianyu/ws"
)

// fakeMTOPNoDetail 实现 mtop.Client 但刻意不实现 ItemDetailReader。
type fakeMTOPNoDetail struct {
	mtop.Client
}

// fakeMTOPWithDetail 实现 mtop.Client 与 mtop.ItemDetailReader 用于测试适配器接线。
type fakeMTOPWithDetail struct {
	mtop.Client
	result *mtop.ItemDetailResult
	err    error
	calls  int
}

// FetchItemDetail 记录调用并返回预设结果或错误。
func (f *fakeMTOPWithDetail) FetchItemDetail(context.Context, string, string) (*mtop.ItemDetailResult, error) {
	f.calls++
	return f.result, f.err
}

// TestChatItemSellerReaderSuccessAndRiskMapping 验证成功提取卖家 ID、写回 Cookie、风控映射及能力缺失不读凭证。
func TestChatItemSellerReaderSuccessAndRiskMapping(t *testing.T) {
	// ctx 是本次测试上下文。
	ctx := context.Background()
	// database、dialect、openErr 是打开并迁移后的临时 SQLite 连接与方言。
	database, dialect, openErr := db.Open(ctx, filepath.Join(t.TempDir(), "adapter_proactive.db"))
	if openErr != nil {
		t.Fatalf("打开测试数据库失败: %v", openErr)
	}
	defer database.Close()
	// store 是绑定临时 SQLite 数据库的仓储入口。
	store := db.NewStore(database, dialect)
	// userErr 先创建账号所属用户，满足 cookies.user_id 外键约束。
	if _, userErr := store.DB.ExecContext(ctx, `INSERT INTO users (id, username, email, password_hash) VALUES (?, ?, ?, ?)`, int64(1), "adapter-proactive-owner", "adapter-proactive@example.invalid", "hash"); userErr != nil {
		t.Fatalf("插入测试用户失败: %v", userErr)
	}
	// execErr 保存插入测试账号时的数据库错误。
	if _, execErr := store.DB.ExecContext(ctx, `INSERT INTO cookies (id, user_id, value) VALUES (?, ?, ?)`, "acc-1", int64(1), "old_cookie=1"); execErr != nil {
		t.Fatalf("插入测试账号失败: %v", execErr)
	}

	// unsupportedReader 验证未实现 ItemDetailReader 的客户端会立即报错。
	unsupportedReader := NewChatItemSellerReader(store, func() mtop.Client { return fakeMTOPNoDetail{} })
	// err 保存不支持详情能力时的预期错误。
	if _, err := unsupportedReader.FetchSellerID(ctx, "acc-1", "item-1"); err == nil {
		t.Fatalf("期望不支持 ItemDetailReader 时返回错误")
	}

	// okClient 模拟成功返回卖家 ID 与新 Cookie。
	okClient := &fakeMTOPWithDetail{
		result: &mtop.ItemDetailResult{ItemID: "item-1", SellerID: "seller-42", UpdatedCookies: "old_cookie=2"},
	}
	// reader 是被测卖家 ID 读取适配器。
	reader := NewChatItemSellerReader(store, func() mtop.Client { return okClient })
	// sellerID、err 是首次读取返回值。
	sellerID, err := reader.FetchSellerID(ctx, "acc-1", "item-1")
	if err != nil || sellerID != "seller-42" || okClient.calls != 1 {
		t.Fatalf("期望成功读取卖家 ID: sellerID=%q err=%v calls=%d", sellerID, err, okClient.calls)
	}
	// latest、loadErr 复核更新后的 Cookie 已持久化。
	latest, loadErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, "acc-1")
	if loadErr != nil || latest.Value != "old_cookie=2" {
		t.Fatal("期望 Cookie 已乐观写回")
	}

	// riskClient 模拟风控验证错误。
	riskClient := &fakeMTOPWithDetail{
		err: &mtop.RiskVerificationError{API: "mtop.taobao.idle.pc.detail", Ret: []string{"RGV587_ERROR::SM::风控拦截"}},
	}
	// riskReader 验证风控错误被映射为 chatapp.ErrProactiveRiskBlocked 且不泄露 Cookie。
	riskReader := NewChatItemSellerReader(store, func() mtop.Client { return riskClient })
	// busy 模拟仅有拥堵文案的结构化返回。
	busy := &mtop.RiskVerificationError{Ret: []string{"RGV587_ERROR::SM::被挤爆，请稍后重试"}}
	// original 保存原风控样例以继续验证未知风控不降级。
	original := riskClient.err
	riskClient.err = busy
	// busyErr 单一明确拥堵只触发短冷却。
	if _, busyErr := riskReader.FetchSellerID(ctx, "acc-1", "item-busy"); !errors.Is(busyErr, chatapp.ErrProactiveRateLimited) {
		t.Fatal("未区分详情拥堵")
	}
	busy.Ret = []string{"RGV587_ERROR::SM::哎哟喂,被挤爆啦,请稍后重试"}
	// actualErr 用真实文案的标点样式验证纯拥堵只停止本次请求并返回短冷却。
	_, actualErr := riskReader.FetchSellerID(ctx, "acc-1", "item-busy")
	// block 验证调用方收到的原因及秒数，不输出平台原文。
	var block *chatapp.ProactiveBlock
	if !errors.As(actualErr, &block) || block.Kind != "detail_busy" || block.Seconds != 300 || riskClient.calls != 2 {
		t.Fatal("单条明确拥堵应返回 300 秒冷却，且每次只请求一次")
	}
	busy.VerificationURL = "https://example.invalid/verify?private=redaction-marker"
	// verifyErr 有验证链接时即使文案相同也必须长熔断且不回显地址。
	if _, verifyErr := riskReader.FetchSellerID(ctx, "acc-1", "item-check"); !errors.Is(verifyErr, chatapp.ErrProactiveRiskBlocked) || strings.Contains(verifyErr.Error(), "redaction-marker") {
		t.Fatal("验证错误降级或泄露")
	}
	busy.VerificationURL = ""
	busy.Ret = append(busy.Ret, "RGV587_ERROR::SM::安全验证")
	// mixedErr 确认混合错误不会因第一条是拥堵而缩短阻断。
	if _, mixedErr := riskReader.FetchSellerID(ctx, "acc-1", "item-check"); !errors.Is(mixedErr, chatapp.ErrProactiveRiskBlocked) {
		t.Fatal("混合错误不应降级")
	}
	riskClient.err = original
	// riskErr 保存风控验证拦截经适配器映射后的错误。
	if _, riskErr := riskReader.FetchSellerID(ctx, "acc-1", "item-2"); !errors.Is(riskErr, chatapp.ErrProactiveRiskBlocked) || strings.Contains(riskErr.Error(), "old_cookie") {
		t.Fatalf("期望风控映射且无凭证泄露: err=%v", riskErr)
	}
}

// TestChatAccountSelfReaderRepoAndSessionFinder 验证自身身份提取无泄露、仓储预检/熔断映射与复用会话角色校验。
func TestChatAccountSelfReaderRepoAndSessionFinder(t *testing.T) {
	// ctx 是本次测试上下文。
	ctx := context.Background()
	// database、dialect、openErr 是打开并迁移后的临时 SQLite 连接与方言。
	database, dialect, openErr := db.Open(ctx, filepath.Join(t.TempDir(), "adapter_proactive_extra.db"))
	if openErr != nil {
		t.Fatalf("打开测试数据库失败: %v", openErr)
	}
	defer database.Close()
	// store 是绑定临时 SQLite 数据库的仓储入口。
	store := db.NewStore(database, dialect)
	// userErr 创建测试用户。
	if _, userErr := store.DB.ExecContext(ctx, `INSERT INTO users (id, username, email, password_hash) VALUES (?, ?, ?, ?)`, int64(3), "adapter-extra", "adapter-extra@example.invalid", "hash"); userErr != nil {
		t.Fatalf("插入测试用户失败: %v", userErr)
	}
	// cookieErr 插入包含 unb 的测试凭证（仅合成占位符，严禁使用真实凭证）。
	if _, cookieErr := store.DB.ExecContext(ctx, `INSERT INTO cookies (id, user_id, value) VALUES (?, ?, ?)`, "acc-self", int64(3), "unb=987654@goofish; cookie2=synthetic_secret_placeholder"); cookieErr != nil {
		t.Fatalf("插入测试账号失败: %v", cookieErr)
	}
	// selfReader 是待测自身平台用户 ID 读取器。
	selfReader := NewChatAccountSelfReader(store)
	// selfID、selfErr 读取并归一化 unb。
	selfID, selfErr := selfReader.ReadSelfPlatformUserID(ctx, "acc-self")
	if selfErr != nil || selfID != "987654" {
		t.Fatalf("期望提取并归一化 unb=987654: selfID=%q err=%v", selfID, selfErr)
	}
	// missingCookieErr 插入无 unb 的凭证，验证错误不包含明文占位符。
	if _, missingCookieErr := store.DB.ExecContext(ctx, `INSERT INTO cookies (id, user_id, value) VALUES (?, ?, ?)`, "acc-no-unb", int64(3), "cookie2=secret_no_unb"); missingCookieErr != nil {
		t.Fatalf("插入无 unb 测试账号失败: %v", missingCookieErr)
	}
	// missingUnbErr 保存缺失 unb 凭证时读取自身平台用户 ID 的预期错误。
	if _, missingUnbErr := selfReader.ReadSelfPlatformUserID(ctx, "acc-no-unb"); missingUnbErr == nil || strings.Contains(missingUnbErr.Error(), "secret_no_unb") {
		t.Fatalf("缺失 unb 应报错且不泄露凭证: err=%v", missingUnbErr)
	}

	// repo 是待测主动开聊仓储适配器。
	repo := NewProactiveOutreachRepository(store)
	// baseUnix 是固定测试时间（Unix 秒）。
	baseUnix := int64(1700200000)
	// blockRec、blockErr 通过适配器记录风控熔断。
	blockRec, blockErr := repo.RecordRiskBlock(ctx, chatapp.ProactiveOutreachRiskBlockInput{
		UserID: 3, AccountID: "acc-self", ItemID: "item-r", SellerID: "seller-r@goofish",
		RequestKey: "rk-1", ErrorKind: "risk_verification", NowUnix: baseUnix,
	})
	if blockErr != nil || blockRec.Status != chatapp.ProactiveStatusBlockedRisk || blockRec.SellerID != "seller-r" {
		t.Fatalf("RecordRiskBlock 适配器异常: rec=%+v err=%v", blockRec, blockErr)
	}
	// quotaErr 验证 db.ErrProactiveChatRiskBlocked 映射为 chatapp.ErrProactiveRiskBlocked。
	if quotaErr := repo.CheckQuota(ctx, "acc-self", baseUnix+10); !errors.Is(quotaErr, chatapp.ErrProactiveRiskBlocked) {
		t.Fatalf("期望映射为 chatapp.ErrProactiveRiskBlocked，实际: %v", quotaErr)
	}

	// finder 是待测复用会话查重适配器。
	finder := NewChatExistingSessionFinder(store)
	// upsertSellerErr 通过 SaveMessage 插入 account_role=seller 的会话，验证不会被复用。
	if _, _, upsertSellerErr := store.Chats.SaveMessage(ctx, db.ChatSession{
		CookieID: "acc-self", ChatID: "cid-own@goofish", BuyerID: "buyer-1", ItemID: "item-own",
		AccountRole: "seller", BuyerUserID: "buyer-1", SellerUserID: "987654", RoleItemID: "item-own",
		LastMessage: "hi", LastMessageAt: 1700200000000,
	}, db.ChatMessage{
		CookieID: "acc-self", ChatID: "cid-own@goofish", MessageKey: "mk-own-1",
		Direction: "incoming", SenderID: "buyer-1", MessageType: "text", Content: "hi",
		Status: "sent", SentAt: 1700200000000,
	}, false); upsertSellerErr != nil {
		t.Fatalf("插入卖家会话失败: %v", upsertSellerErr)
	}
	// ownFound、ownErr 校验己方作为卖家的会话不会被主动开聊复用。
	if _, ownFound, ownErr := finder.FindExistingSessionByPeerAndItem(ctx, 3, "acc-self", "987654", "item-own"); ownFound || !errors.Is(ownErr, chatapp.ErrProactiveRecordNotFound) {
		t.Fatalf("不应复用己方作为卖家的会话: found=%v err=%v", ownFound, ownErr)
	}
	// upsertBuyerErr 通过 SaveMessage 插入 account_role=buyer 的会话，验证返回归一化 ChatID 与 PeerUserID。
	if _, _, upsertBuyerErr := store.Chats.SaveMessage(ctx, db.ChatSession{
		CookieID: "acc-self", ChatID: "cid-buy@goofish", BuyerID: "peer-1", ItemID: "item-buy",
		AccountRole: "buyer", BuyerUserID: "987654", SellerUserID: "peer-1@goofish", RoleItemID: "item-buy",
		LastMessage: "hi", LastMessageAt: 1700200000100,
	}, db.ChatMessage{
		CookieID: "acc-self", ChatID: "cid-buy@goofish", MessageKey: "mk-buy-1",
		Direction: "outgoing", SenderID: "987654", MessageType: "text", Content: "hi",
		Status: "sent", SentAt: 1700200000100,
	}, false); upsertBuyerErr != nil {
		t.Fatalf("插入买家会话失败: %v", upsertBuyerErr)
	}
	// foundSession、ok、findErr 校验命中后字段已归一化。
	foundSession, ok, findErr := finder.FindExistingSessionByPeerAndItem(ctx, 3, "acc-self", "peer-1@goofish", "item-buy")
	if findErr != nil || !ok || foundSession.ChatID != "cid-buy" || foundSession.PeerUserID != "peer-1" {
		t.Fatalf("期望命中并归一化 buyer 会话: session=%+v ok=%v err=%v", foundSession, ok, findErr)
	}
}

// TestClassifyChatPlatformErrorPreservesChainAndRiskCodes 验证发送错误分类保留原错误链并准确识别风控状态码。
func TestClassifyChatPlatformErrorPreservesChainAndRiskCodes(t *testing.T) {
	// riskCodes 列出必须触发主动开聊风控熔断的平台 HTTP 状态码。
	riskCodes := []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests}
	// code 是当前验证的 HTTP 状态码。
	for _, code := range riskCodes {
		// rawErr 模拟协调器包装后的平台明确拒绝错误。
		rawErr := fmt.Errorf("%w: %w", automation.ErrMessageNotSent, &ws.SendError{
			Code: code, Kind: ws.SendRejected, Err: errors.New("blocked"),
		})
		// classified 是适配器分类后的错误链。
		classified := classifyChatPlatformError(rawErr)
		// parsedErr 接收从错误链提取的平台发送错误。
		var parsedErr *ws.SendError
		if !errors.Is(classified, automation.ErrMessageNotSent) ||
			!errors.As(classified, &parsedErr) ||
			!errors.Is(classified, chatapp.ErrSendRejected) ||
			!errors.Is(classified, chatapp.ErrProactiveRiskBlocked) {
			t.Fatalf("状态码 %d 应保留原错误链并同时标记 ErrSendRejected 与 ErrProactiveRiskBlocked: %v", code, classified)
		}
	}

	// badReqErr 模拟普通 400 拒绝：计入频控，但不触发 24 小时风控熔断。
	badReqErr := fmt.Errorf("%w: %w", automation.ErrMessageNotSent, &ws.SendError{
		Code: http.StatusBadRequest, Kind: ws.SendRejected, Err: errors.New("bad_request"),
	})
	// badReqClassified 是 400 错误分类结果。
	badReqClassified := classifyChatPlatformError(badReqErr)
	// parsedBadReq 接收提取的 *ws.SendError。
	var parsedBadReq *ws.SendError
	if !errors.Is(badReqClassified, automation.ErrMessageNotSent) ||
		!errors.As(badReqClassified, &parsedBadReq) ||
		!errors.Is(badReqClassified, chatapp.ErrSendRejected) ||
		errors.Is(badReqClassified, chatapp.ErrProactiveRiskBlocked) {
		t.Fatalf("400 错误应仅标记 ErrSendRejected 而不触发熔断: %v", badReqClassified)
	}

	// uncertainRaw 模拟平台结果不确定错误。
	uncertainRaw := &ws.SendError{Code: 500, Kind: ws.SendUncertain, Err: errors.New("timeout")}
	// uncertainClassified 是不确定错误分类结果。
	uncertainClassified := classifyChatPlatformError(uncertainRaw)
	// parsedUncertain 接收提取的 *ws.SendError。
	var parsedUncertain *ws.SendError
	if !errors.Is(uncertainClassified, chatapp.ErrSendUncertain) || !errors.As(uncertainClassified, &parsedUncertain) {
		t.Fatalf("SendUncertain 应同时保留 ErrSendUncertain 与 *ws.SendError: %v", uncertainClassified)
	}
}

// TestProactiveOutreachRepositoryClearRiskBlock 验证适配器转发解除熔断并处理未装配仓储及无效参数错误。
func TestProactiveOutreachRepositoryClearRiskBlock(t *testing.T) {
	// ctx 是数据库操作上下文。
	ctx := context.Background()
	// emptyRepo 模拟未注入底层仓储时的适配器。
	emptyRepo := ProactiveOutreachRepository{}
	// err 接收空仓储解除熔断时返回的不可用错误。
	if _, err := emptyRepo.ClearRiskBlock(ctx, "acc-1", 1700200000); !errors.Is(err, chatapp.ErrProactiveUnavailable) {
		t.Fatalf("空仓储应返回 ErrProactiveUnavailable，实际: %v", err)
	}
	// database、dialect、err 创建临时 SQLite 测试库。
	database, dialect, err := db.Open(ctx, filepath.Join(t.TempDir(), "adapter_clear_risk.db"))
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	defer database.Close()
	// store 是绑定临时库的仓储。
	store := db.NewStore(database, dialect)
	// repo 是待测试的主动开聊适配器仓储。
	repo := ProactiveOutreachRepository{store: store}
	// invErr 接收空白账号参数触发的校验错误。
	if _, invErr := repo.ClearRiskBlock(ctx, "   ", 1700200000); invErr == nil {
		t.Fatalf("空账号标识应返回错误，实际 nil")
	}
	// riskErr 预先写入一条熔断记录。
	if _, riskErr := store.ProactiveChat.RecordRiskBlock(ctx, db.ProactiveChatRiskBlockInput{
		UserID: 1, CookieID: "acc-clear", ItemID: "item-1", SellerID: "seller-1",
		RequestKey: "req-clear", ErrorKind: "risk_verification", NowUnix: 1700200000,
	}); riskErr != nil {
		t.Fatalf("写入测试熔断记录失败: %v", riskErr)
	}
	// cleared、clearErr 执行适配器解除熔断。
	cleared, clearErr := repo.ClearRiskBlock(ctx, "acc-clear", 1700200010)
	if clearErr != nil || cleared != 1 {
		t.Fatalf("期望解除 1 条熔断记录: cleared=%d err=%v", cleared, clearErr)
	}
	// unavailAuditErr 验证空仓储写入审计返回 ErrProactiveUnavailable。
	if unavailAuditErr := emptyRepo.AppendRiskBlockResetAudit(ctx, 1, "acc-1", 1, 1700200010); !errors.Is(unavailAuditErr, chatapp.ErrProactiveUnavailable) {
		t.Fatalf("空仓储写入审计应返回 ErrProactiveUnavailable，实际: %v", unavailAuditErr)
	}
	// auditErr 保存适配器转发写入解除熔断审计的错误。
	if auditErr := repo.AppendRiskBlockResetAudit(ctx, 12, "acc-clear", cleared, 1700200015); auditErr != nil {
		t.Fatalf("适配器写入解除熔断审计失败: %v", auditErr)
	}
	// audits、listErr 核对落库审计字段。
	audits, listErr := store.ProactiveChat.ListRiskBlockResetAudits(ctx, "acc-clear", 5)
	if listErr != nil || len(audits) != 1 || audits[0].OperatorUserID != 12 || audits[0].ClearedCount != 1 {
		t.Fatalf("落库审计不符合预期: audits=%+v err=%v", audits, listErr)
	}
	// unavailListErr 验证空仓储查询审计返回 ErrProactiveUnavailable。
	if _, unavailListErr := emptyRepo.ListRiskBlockResetAudits(ctx, "acc-1", 5); !errors.Is(unavailListErr, chatapp.ErrProactiveUnavailable) {
		t.Fatalf("空仓储查询审计应返回 ErrProactiveUnavailable，实际: %v", unavailListErr)
	}
	// repoAudits、repoListErr 验证适配器查询审计字段映射。
	repoAudits, repoListErr := repo.ListRiskBlockResetAudits(ctx, "acc-clear", 5)
	if repoListErr != nil || len(repoAudits) != 1 || repoAudits[0].AccountID != "acc-clear" || repoAudits[0].OperatorUserID != 12 || repoAudits[0].ClearedCount != 1 || repoAudits[0].CreatedAtUnix != 1700200015 {
		t.Fatalf("适配器查询审计不符合预期: audits=%+v err=%v", repoAudits, repoListErr)
	}
}
