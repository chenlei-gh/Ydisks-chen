package adapter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
)

// errChatItemDetailUnsupported 表示当前注入的平台客户端未实现按需商品详情只读能力。
var errChatItemDetailUnsupported = errors.New("当前平台客户端不支持商品详情读取")

// ChatItemSellerReader 将 mtop.ItemDetailReader 适配为主动开聊按需获取 SellerID 的端口。
// 凭证读取与乐观写回严格沿用 ResaleMarketSearcher 模式，全程走账号级 MTOP 节流，绝不泄露凭证。
type ChatItemSellerReader struct {
	// store 提供账号凭证锁、读取与乐观写回。
	store *db.Store
	// clientProvider 返回当前可用的平台客户端；生产环境严禁注入绕开节流的 HTTP 客户端。
	clientProvider func() mtop.Client
}

// NewChatItemSellerReader 创建主动开聊按需卖家 ID 读取适配器。
func NewChatItemSellerReader(store *db.Store, clientProvider func() mtop.Client) *ChatItemSellerReader {
	return &ChatItemSellerReader{store: store, clientProvider: clientProvider}
}

// FetchSellerID 按账号与商品标识执行一次受控的详情读取并返回 SellerID。
// 遇到风控或会话失效时映射为 chatapp.ErrProactiveRiskBlocked，由应用层立即中止且不重试。
func (r *ChatItemSellerReader) FetchSellerID(ctx context.Context, accountID, itemID string) (string, error) {
	if r == nil || r.store == nil || r.store.Cookies == nil || r.clientProvider == nil {
		return "", errors.New("商品详情卖家读取适配器未初始化")
	}
	// normalizedAccountID 是去除首尾空白后的账号定位标识。
	normalizedAccountID := strings.TrimSpace(accountID)
	// normalizedItemID 是去除首尾空白后的商品定位标识。
	normalizedItemID := strings.TrimSpace(itemID)
	if normalizedAccountID == "" || normalizedItemID == "" {
		return "", errors.New("账号或商品标识不能为空")
	}
	// client 是当前可用的平台客户端实例。
	client := r.clientProvider()
	if client == nil {
		return "", errors.New("商品详情平台客户端未装配")
	}
	// reader、supported 校验平台客户端是否实现独立的 ItemDetailReader 能力；断言放在读取凭证之前。
	reader, supported := client.(mtop.ItemDetailReader)
	if !supported {
		return "", errChatItemDetailUnsupported
	}
	// unlock 仅保护凭证快照读取，平台 I/O 必须在锁外执行。
	unlock := r.store.LockAccountCredentials(normalizedAccountID)
	// initial、loadErr 保存请求前的平台凭证视图。
	initial, loadErr := r.store.Cookies.GetCookiePlatformRuntimeData(ctx, normalizedAccountID)
	if loadErr != nil {
		unlock()
		return "", fmt.Errorf("读取商品详情账号凭证失败: %w", loadErr)
	}
	if !hasStoredCredential(initial) {
		unlock()
		return "", errors.New("账号凭证不可用")
	}
	// requestContext、session 保存本次请求的 Cookie 会话快照。
	requestContext, session := withCookieSnapshot(ctx, initial)
	unlock()
	// result、fetchErr 执行唯一一次受节流的按需详情读取；绝不在本方法内重试风控或会话失效。
	result, fetchErr := reader.FetchItemDetail(requestContext, initial.Value, normalizedItemID)
	// updatedCookies 仅用于持久化，严禁写入日志、错误或响应。
	updatedCookies := ""
	if result != nil {
		updatedCookies = result.UpdatedCookies
	}
	// persistErr 在锁内复核凭证指纹并按需乐观写回更新后的 Cookie。
	persistErr := r.persistCookies(ctx, initial, session, updatedCookies)
	if fetchErr != nil {
		if mtop.IsRiskVerificationErr(fetchErr) || mtop.IsSessionExpiredErr(fetchErr) {
			// risk 仅使用结构化返回码分类，验证链接、混合错误及未知文案不降级。
			var risk *mtop.RiskVerificationError
			if mtop.IsSessionExpiredErr(fetchErr) {
				return "", &chatapp.ProactiveBlock{Kind: "session_expired", Seconds: db.ProactiveChatRiskCooldownSeconds}
			}
			if persistErr == nil && errors.As(fetchErr, &risk) && risk != nil && risk.VerificationURL == "" && len(risk.Ret) == 1 {
				// code 只允许明确的拥堵提示，不能仅凭 RGV587 判定短暂限流。
				code := strings.TrimRight(strings.TrimSpace(risk.Ret[0]), "！!。")
				switch code {
				case "RGV587_ERROR::SM::哎哟喂,被挤爆啦,请稍后重试",
					"RGV587_ERROR::SM::被挤爆，请稍后重试", "RGV587_ERROR::SM::被挤爆了，请稍后重试", "RGV587_ERROR::被挤爆，请稍后重试":
					return "", &chatapp.ProactiveBlock{Kind: "detail_busy", Seconds: 300}
				}
			}
			return "", chatapp.ErrProactiveRiskBlocked
		}
		if persistErr != nil {
			return "", errors.Join(fetchErr, persistErr)
		}
		return "", fetchErr
	}
	if persistErr != nil {
		return "", persistErr
	}
	if result == nil {
		return "", errors.New("商品详情接口未返回结果")
	}
	return strings.TrimSpace(result.SellerID), nil
}

// persistCookies 在账号凭证锁内复核指纹并提交基于同一快照产生的 Set-Cookie 更新。
func (r *ChatItemSellerReader) persistCookies(ctx context.Context, initial db.CookiePlatformRuntimeData, session *mtop.CookieSession, updatedCookies string) error {
	// unlock 保护最新凭证复核与条件写回，锁内不含任何外部 I/O。
	unlock := r.store.LockAccountCredentials(initial.ID)
	defer unlock()
	// latest、loadErr 读取当前持久化凭证用于并发指纹比对。
	latest, loadErr := r.store.Cookies.GetCookiePlatformRuntimeData(ctx, initial.ID)
	if loadErr != nil {
		return fmt.Errorf("复核商品详情账号凭证失败: %w", loadErr)
	}
	if latest.UserID != initial.UserID || latest.Value != initial.Value || latest.MetadataJSON != initial.MetadataJSON {
		return errChatCredentialChanged
	}
	if session != nil {
		// value、snapshot、changed 保存 Cookie 会话合并状态；禁止写入日志。
		value, snapshot, changed := session.State()
		if changed {
			// metadata 保留非 Cookie 元数据并仅在权威快照存在时写回。
			metadata := cookierefresh.MetadataWithoutSnapshot(latest.MetadataJSON)
			if snapshot != nil {
				metadata = cookierefresh.MetadataWithSnapshot(latest.MetadataJSON, snapshot)
			}
			// writeErr 保存乐观写回合并后 Cookie 快照时的持久化错误。
			if writeErr := r.store.Cookies.UpdateRenewalCookie(ctx, latest.ID, value, metadata, time.Now().Unix()); writeErr != nil {
				return fmt.Errorf("保存商品详情响应 Cookie: %w", writeErr)
			}
			return nil
		}
		if snapshot != nil {
			return nil
		}
	}
	if strings.TrimSpace(updatedCookies) != "" && updatedCookies != latest.Value {
		// metadata 清除可能过期的快照，避免平面 Cookie 冒充完整 Jar。
		metadata := cookierefresh.MetadataWithoutSnapshot(latest.MetadataJSON)
		// writeErr 保存乐观写回平面 Cookie 时的持久化错误。
		if writeErr := r.store.Cookies.UpdateRenewalCookie(ctx, latest.ID, updatedCookies, metadata, time.Now().Unix()); writeErr != nil {
			return fmt.Errorf("保存商品详情响应 Cookie: %w", writeErr)
		}
	}
	return nil
}

// ChatExistingSessionFinder 将 db.ChatStore 适配为主动开聊本地已有会话查重端口。
type ChatExistingSessionFinder struct {
	// store 提供本地 chat_sessions 只读查询。
	store *db.Store
}

// NewChatExistingSessionFinder 创建本地已有会话查重适配器。
func NewChatExistingSessionFinder(store *db.Store) chatapp.ExistingSessionFinder {
	return ChatExistingSessionFinder{store: store}
}

// ChatAccountSelfReader 从账号持久化凭证中仅提取非敏感平台用户 ID（unb），绝不返回或记录 Cookie/Token。
type ChatAccountSelfReader struct {
	// store 提供账号凭证锁与运行时凭证读取能力。
	store *db.Store
}

// NewChatAccountSelfReader 创建主动开聊防自聊所需的自身平台用户 ID 读取适配器。
func NewChatAccountSelfReader(store *db.Store) *ChatAccountSelfReader {
	return &ChatAccountSelfReader{store: store}
}

// ReadSelfPlatformUserID 返回指定执行账号自身的非敏感平台用户标识（已去除 @goofish 后缀）。
func (r *ChatAccountSelfReader) ReadSelfPlatformUserID(ctx context.Context, accountID string) (string, error) {
	if r == nil || r.store == nil || r.store.Cookies == nil {
		return "", errors.New("账号自身身份读取适配器未初始化")
	}
	// normalizedAccountID 是去除首尾空白后的账号定位标识。
	normalizedAccountID := strings.TrimSpace(accountID)
	if normalizedAccountID == "" {
		return "", errors.New("账号标识不能为空")
	}
	// unlock 仅保护凭证快照读取，锁内不含外部 I/O。
	unlock := r.store.LockAccountCredentials(normalizedAccountID)
	// runtimeData、loadErr 保存仅用于提取 unb 的凭证视图，绝不外传明文凭证。
	runtimeData, loadErr := r.store.Cookies.GetCookiePlatformRuntimeData(ctx, normalizedAccountID)
	unlock()
	if loadErr != nil {
		return "", fmt.Errorf("读取账号自身身份失败: %w", loadErr)
	}
	if !hasStoredCredential(runtimeData) {
		return "", errors.New("账号凭证不可用")
	}
	// selfUserID 是从 Cookie 中提取并归一化后的非敏感平台用户标识。
	selfUserID := normalizeProactiveAdapterGoofishID(AccountIDFromCookie(runtimeData.Value))
	if selfUserID == "" {
		return "", errors.New("未从账号凭证中解析出平台用户标识")
	}
	return selfUserID, nil
}

// normalizeProactiveAdapterGoofishID 去除平台用户或会话标识末尾的 @goofish 后缀。
func normalizeProactiveAdapterGoofishID(raw string) string {
	// trimmed 是去除首尾空白后的原始标识。
	trimmed := strings.TrimSpace(raw)
	// lower 是用于大小写不敏感后缀判断的小写副本。
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, "@goofish") {
		return strings.TrimSpace(trimmed[:len(trimmed)-len("@goofish")])
	}
	return trimmed
}

// FindExistingSessionByPeerAndItem 查询同用户账号下匹配卖家和商品的已有会话。
// 额外校验账号角色不为 seller 且对端用户 ID 精确等于目标卖家，防止复用自己商品下的买家会话。
func (f ChatExistingSessionFinder) FindExistingSessionByPeerAndItem(ctx context.Context, userID int64, accountID, peerUserID, itemID string) (chatapp.Session, bool, error) {
	if f.store == nil || f.store.Chats == nil {
		return chatapp.Session{}, false, chatapp.ErrProactiveRecordNotFound
	}
	// expectedPeer 是归一化后的目标卖家标识。
	expectedPeer := normalizeProactiveAdapterGoofishID(peerUserID)
	if expectedPeer == "" {
		return chatapp.Session{}, false, chatapp.ErrProactiveRecordNotFound
	}
	// found、err 是本地会话查询结果。
	found, err := f.store.Chats.FindExistingSessionByPeerAndItem(ctx, userID, accountID, expectedPeer, itemID)
	if errors.Is(err, db.ErrNotFound) {
		return chatapp.Session{}, false, chatapp.ErrProactiveRecordNotFound
	}
	if err != nil {
		return chatapp.Session{}, false, err
	}
	if found == nil || strings.TrimSpace(found.ChatID) == "" {
		return chatapp.Session{}, false, chatapp.ErrProactiveRecordNotFound
	}
	// 严禁把己方作为卖家的会话误当作主动开聊的目标卖家会话。
	if strings.EqualFold(strings.TrimSpace(found.AccountRole), "seller") {
		return chatapp.Session{}, false, chatapp.ErrProactiveRecordNotFound
	}
	// peer 优先取明确记录的卖家用户 ID，缺失时再回退历史会话的 BuyerID 字段。
	peer := normalizeProactiveAdapterGoofishID(found.SellerUserID)
	if peer == "" {
		peer = normalizeProactiveAdapterGoofishID(found.BuyerID)
	}
	if peer == "" || peer != expectedPeer {
		return chatapp.Session{}, false, chatapp.ErrProactiveRecordNotFound
	}
	// chatID 是归一化后的会话标识，避免带 @goofish 后缀导致会话分裂。
	chatID := normalizeProactiveAdapterGoofishID(found.ChatID)
	return chatapp.Session{
		AccountID: found.CookieID, ChatID: chatID, PeerUserID: peer,
		PeerName: found.BuyerName, PeerAvatar: found.BuyerAvatar,
		AccountRole: found.AccountRole, AutoReplyMode: found.AutoReplyMode,
		BuyerUserID: found.BuyerUserID, SellerUserID: found.SellerUserID,
		RoleItemID: found.RoleItemID, RoleSource: found.RoleSource,
		ItemID: found.ItemID, ItemTitle: found.ItemTitle, ItemImageURL: found.ItemImageURL,
		LastMessage: found.LastMessage, LastMessageAt: found.LastMessageAt, UnreadCount: found.UnreadCount,
	}, true, nil
}

// ProactiveOutreachRepository 将 db.ProactiveChatOutreach 适配为聊天应用层端口。
type ProactiveOutreachRepository struct {
	// store 保存共享数据库聚合入口。
	store *db.Store
}

// NewProactiveOutreachRepository 创建主动开聊持久化仓储适配器。
func NewProactiveOutreachRepository(store *db.Store) chatapp.ProactiveOutreachStore {
	if store == nil || store.ProactiveChat == nil {
		return nil
	}
	return ProactiveOutreachRepository{store: store}
}

// GetByRequestKey 按用户归属和幂等键查询既有记录。
func (r ProactiveOutreachRepository) GetByRequestKey(ctx context.Context, userID int64, requestKey string) (chatapp.ProactiveOutreachRecord, error) {
	// rec、err 保存数据库查询结果。
	rec, err := r.store.ProactiveChat.GetByRequestKey(ctx, userID, requestKey)
	if errors.Is(err, db.ErrNotFound) {
		return chatapp.ProactiveOutreachRecord{}, chatapp.ErrProactiveRecordNotFound
	}
	if err != nil {
		return chatapp.ProactiveOutreachRecord{}, err
	}
	return toProactiveChatAppRecord(rec), nil
}

// CheckQuota 在调用任何平台接口前只读检查账号级风控熔断和冷却/小时/日限流。
func (r ProactiveOutreachRepository) CheckQuota(ctx context.Context, accountID string, nowUnix int64) error {
	// err 保存数据库只读预检结果。
	err := r.store.ProactiveChat.CheckQuota(ctx, accountID, nowUnix, db.ProactiveChatPolicy{})
	if err != nil {
		return mapProactiveQuotaError(err)
	}
	return nil
}

// RecordRiskBlock 在详情等前置阶段触发风控时立刻写入 blocked_risk 熔断记录。
func (r ProactiveOutreachRepository) RecordRiskBlock(ctx context.Context, input chatapp.ProactiveOutreachRiskBlockInput) (chatapp.ProactiveOutreachRecord, error) {
	// rec、err 保存数据库落库熔断记录结果。
	rec, err := r.store.ProactiveChat.RecordRiskBlock(ctx, db.ProactiveChatRiskBlockInput{
		UserID: input.UserID, CookieID: input.AccountID, ItemID: input.ItemID,
		SellerID: input.SellerID, RequestKey: input.RequestKey, ErrorKind: input.ErrorKind, NowUnix: input.NowUnix,
	})
	if err != nil {
		return chatapp.ProactiveOutreachRecord{}, err
	}
	return toProactiveChatAppRecord(rec), nil
}

// Reserve 原子预留主动开聊配额，并把数据库频控/熔断错误映射为应用层哨兵错误。
func (r ProactiveOutreachRepository) Reserve(ctx context.Context, input chatapp.ProactiveOutreachReserveInput) (chatapp.ProactiveOutreachRecord, bool, error) {
	// res、err 保存单事务预留结果。
	res, err := r.store.ProactiveChat.Reserve(ctx, db.ProactiveChatReserveInput{
		UserID: input.UserID, CookieID: input.AccountID, ItemID: input.ItemID,
		SellerID: input.SellerID, RequestKey: input.RequestKey, NowUnix: input.NowUnix,
	})
	if err != nil {
		return chatapp.ProactiveOutreachRecord{}, false, mapProactiveQuotaError(err)
	}
	return toProactiveChatAppRecord(res.Record), res.Existing, nil
}

// mapProactiveQuotaError 将数据库层主动开聊防重、熔断和频控错误统一映射为应用层哨兵错误。
func mapProactiveQuotaError(err error) error {
	switch {
	case errors.Is(err, db.ErrProactiveChatDuplicate):
		return fmt.Errorf("%w: %v", chatapp.ErrProactiveDuplicate, err)
	case errors.Is(err, db.ErrProactiveChatRiskBlocked):
		// block 的原始分类可能来自历史数据，禁止直接回显。
		var block *db.ProactiveChatBlock
		if !errors.As(err, &block) {
			return chatapp.ErrProactiveRiskBlocked
		}
		// kind 仅放行受控业务分类。
		kind := "risk_blocked"
		switch block.Kind {
		case "detail_busy", "session_expired", "item_detail_risk_blocked", "risk_verification":
			kind = block.Kind
		}
		return &chatapp.ProactiveBlock{Kind: kind, Seconds: block.Seconds}
	case errors.Is(err, db.ErrProactiveChatCooldown),
		errors.Is(err, db.ErrProactiveChatHourlyLimit),
		errors.Is(err, db.ErrProactiveChatDailyLimit):
		return fmt.Errorf("%w: %v", chatapp.ErrProactiveRateLimited, err)
	default:
		return err
	}
}

// UpdateStatus 回写主动开聊记录状态。
func (r ProactiveOutreachRepository) UpdateStatus(ctx context.Context, id int64, status, chatID, messageKey, errorKind string, nowUnix int64) error {
	return r.store.ProactiveChat.UpdateStatus(ctx, id, status, chatID, messageKey, errorKind, nowUnix)
}

// ClearRiskBlock 仅将指定账号处于 blocked_risk 状态的记录标记为已解除，不影响正常发送与配额记录。
func (r ProactiveOutreachRepository) ClearRiskBlock(ctx context.Context, accountID string, nowUnix int64) (int64, error) {
	if r.store == nil || r.store.ProactiveChat == nil {
		return 0, chatapp.ErrProactiveUnavailable
	}
	return r.store.ProactiveChat.ClearRiskBlock(ctx, accountID, nowUnix)
}

// AppendRiskBlockResetAudit 将管理员解除主动开聊熔断的操作追加到数据库审计表。
func (r ProactiveOutreachRepository) AppendRiskBlockResetAudit(ctx context.Context, operatorUserID int64, accountID string, clearedCount, nowUnix int64) error {
	if r.store == nil || r.store.ProactiveChat == nil {
		return chatapp.ErrProactiveUnavailable
	}
	return r.store.ProactiveChat.AppendRiskBlockResetAudit(ctx, operatorUserID, accountID, clearedCount, nowUnix)
}

// ListRiskBlockResetAudits 按时间倒序查询指定账号最近的解除熔断操作审计记录。
func (r ProactiveOutreachRepository) ListRiskBlockResetAudits(ctx context.Context, accountID string, limit int) ([]chatapp.ProactiveRiskBlockAuditRecord, error) {
	if r.store == nil || r.store.ProactiveChat == nil {
		return nil, chatapp.ErrProactiveUnavailable
	}
	// rows、err 读取数据库审计记录。
	rows, err := r.store.ProactiveChat.ListRiskBlockResetAudits(ctx, accountID, limit)
	if err != nil {
		return nil, err
	}
	// out 保存转换后的应用层非敏感审计列表。
	out := make([]chatapp.ProactiveRiskBlockAuditRecord, 0, len(rows))
	// row 是单条数据库审计记录。
	for _, row := range rows {
		out = append(out, chatapp.ProactiveRiskBlockAuditRecord{
			ID:             row.ID,
			OperatorUserID: row.OperatorUserID,
			AccountID:      row.CookieID,
			ClearedCount:   row.ClearedCount,
			CreatedAtUnix:  row.CreatedAtUnix,
		})
	}
	return out, nil
}

// toProactiveChatAppRecord 将数据库记录转换为非敏感应用层模型。
func toProactiveChatAppRecord(rec db.ProactiveChatRecord) chatapp.ProactiveOutreachRecord {
	return chatapp.ProactiveOutreachRecord{
		ID: rec.ID, UserID: rec.UserID, AccountID: rec.CookieID, ItemID: rec.ItemID,
		SellerID: rec.SellerID, ChatID: rec.ChatID, RequestKey: rec.RequestKey,
		Status: rec.Status, MessageKey: rec.MessageKey, ErrorKind: rec.ErrorKind,
		CreatedAtUnix: rec.CreatedAtUnix, UpdatedAtUnix: rec.UpdatedAtUnix,
	}
}

// 编译期验证适配器满足应用层端口。
var _ chatapp.SellerItemDetailReader = (*ChatItemSellerReader)(nil)
var _ chatapp.SelfPlatformUserReader = (*ChatAccountSelfReader)(nil)
var _ chatapp.ProactiveOutreachStore = ProactiveOutreachRepository{}
var _ chatapp.ProactiveBlockClearer = ProactiveOutreachRepository{}
