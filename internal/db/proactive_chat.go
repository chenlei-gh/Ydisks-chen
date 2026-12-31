package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
)

const (
	// ProactiveChatStatusReserved 表示已占用频控配额、正在执行会话复用/创建或首条消息发送。
	ProactiveChatStatusReserved = "reserved"
	// ProactiveChatStatusSent 表示已通过新建会话成功发送首条消息。
	ProactiveChatStatusSent = "sent"
	// ProactiveChatStatusReused 表示命中本地已有会话并成功发送首条消息。
	ProactiveChatStatusReused = "reused"
	// ProactiveChatStatusBlockedRisk 表示遭遇平台风控、会话失效或 4xx，触发账号级熔断窗口。
	ProactiveChatStatusBlockedRisk = "blocked_risk"
	// ProactiveChatStatusFailed 表示明确失败（未确认到达平台），不自动重试。
	ProactiveChatStatusFailed = "failed"
	// ProactiveChatStatusUncertain 表示请求可能已到达平台但结果不确定，禁止自动重放。
	ProactiveChatStatusUncertain = "uncertain"

	// ProactiveChatDefaultCooldownSeconds 是同账号两次主动开聊之间的默认最小冷却间隔（秒）。
	ProactiveChatDefaultCooldownSeconds int64 = 60
	// ProactiveChatDefaultMaxPerHour 是同账号滚动 1 小时内的默认主动开聊上限。
	ProactiveChatDefaultMaxPerHour = 5
	// ProactiveChatDefaultMaxPerDay 是同账号滚动 24 小时内的默认主动开聊上限。
	ProactiveChatDefaultMaxPerDay = 20
	// ProactiveChatRiskCooldownSeconds 是触发风控熔断后暂停该账号主动开聊的默认窗口（秒，24 小时）。
	ProactiveChatRiskCooldownSeconds int64 = 24 * 60 * 60
)

var (
	// ErrProactiveChatDuplicate 表示同账号对同一商品与卖家已经发起过主动开聊或存在未收口记录。
	ErrProactiveChatDuplicate = errors.New("同一商品与卖家已发起过主动开聊")
	// ErrProactiveChatCooldown 表示距离同账号上次主动开聊未满最小冷却间隔。
	ErrProactiveChatCooldown = errors.New("主动开聊处于冷却间隔内")
	// ErrProactiveChatHourlyLimit 表示同账号已达到每小时主动开聊上限。
	ErrProactiveChatHourlyLimit = errors.New("已达到每小时主动开聊上限")
	// ErrProactiveChatDailyLimit 表示同账号已达到每日主动开聊上限。
	ErrProactiveChatDailyLimit = errors.New("已达到每日主动开聊上限")
	// ErrProactiveChatRiskBlocked 表示同账号近期触发过风控/会话失效熔断，暂不允许主动开聊。
	ErrProactiveChatRiskBlocked = errors.New("账号主动开聊已因风控或会话失效熔断")
)

// ProactiveChatRecord 是一条主动开聊的持久化审计与频控记录。
// 绝不保存消息正文、Cookie、Token 或任何秘密值，只保存非敏感标识、状态和分类错误码。
type ProactiveChatRecord struct {
	// ID 是数据库自增主键，写入前为 0。
	ID int64
	// UserID 是发起请求的管理用户标识，用于幂等键与租户隔离。
	UserID int64
	// CookieID 是执行主动开聊的账号标识。
	CookieID string
	// ItemID 是目标商品标识。
	ItemID string
	// SellerID 是目标卖家平台标识。
	SellerID string
	// ChatID 是复用或新建的平台会话标识；未取得会话时为空。
	ChatID string
	// RequestKey 是调用方提供的幂等键，与 UserID 构成唯一约束。
	RequestKey string
	// Status 是记录状态，取值为本包 ProactiveChatStatus* 常量。
	Status string
	// MessageKey 是本地外发消息幂等键；未创建消息时为空。
	MessageKey string
	// ErrorKind 是非敏感的分类错误标识；成功时为空。
	ErrorKind string
	// CreatedAtUnix 是记录创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是记录最后更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// ProactiveChatPolicy 定义单次预留配额时使用的账号级频控与熔断参数。
type ProactiveChatPolicy struct {
	// CooldownSeconds 是同账号两次主动开聊之间的最小间隔秒数；非正数使用默认值。
	CooldownSeconds int64
	// MaxPerHour 是同账号滚动 1 小时内的最大主动开聊次数；非正数使用默认值。
	MaxPerHour int
	// MaxPerDay 是同账号滚动 24 小时内的最大主动开聊次数；非正数使用默认值。
	MaxPerDay int
	// RiskCooldownSeconds 是触发风控熔断后的暂停秒数；非正数使用默认值。
	RiskCooldownSeconds int64
}

// normalized 返回补全默认值后的频控策略。
func (p ProactiveChatPolicy) normalized() ProactiveChatPolicy {
	if p.CooldownSeconds <= 0 {
		p.CooldownSeconds = ProactiveChatDefaultCooldownSeconds
	}
	if p.MaxPerHour <= 0 {
		p.MaxPerHour = ProactiveChatDefaultMaxPerHour
	}
	if p.MaxPerDay <= 0 {
		p.MaxPerDay = ProactiveChatDefaultMaxPerDay
	}
	if p.RiskCooldownSeconds <= 0 {
		p.RiskCooldownSeconds = ProactiveChatRiskCooldownSeconds
	}
	return p
}

// ProactiveChatReserveInput 是原子预留一次主动开聊配额的输入。
type ProactiveChatReserveInput struct {
	// UserID 是发起请求的管理用户标识。
	UserID int64
	// CookieID 是执行主动开聊的账号标识。
	CookieID string
	// ItemID 是目标商品标识。
	ItemID string
	// SellerID 是目标卖家平台标识。
	SellerID string
	// RequestKey 是调用方提供的幂等键。
	RequestKey string
	// NowUnix 是当前时间戳（Unix 秒），由应用层时钟注入。
	NowUnix int64
	// Policy 是本次预留生效的频控与熔断策略。
	Policy ProactiveChatPolicy
}

// ProactiveChatReserveResult 是原子预留的结果。
type ProactiveChatReserveResult struct {
	// Record 是命中幂等或新创建的持久化记录。
	Record ProactiveChatRecord
	// Existing 为 true 表示命中了既有 request_key 幂等记录，调用方不得重复发送平台消息。
	Existing bool
}

// ProactiveChatOutreach 提供主动开聊审计记录的幂等预留、频控熔断与状态更新仓储。
// reserveMu 仅串行化本进程内的 Reserve 短数据库事务，避免并发预留在同毫秒窗口突破配额；绝不在持锁期间执行外部 I/O。
type ProactiveChatOutreach struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言，用于统一自增主键获取。
	Dialect Dialect
	// reserveMu 保护本进程内的原子预留事务。
	reserveMu sync.Mutex
}

// proactiveChatColumns 是统一的查询列清单，顺序与 scanProactiveChatRecord 严格一致。
const proactiveChatColumns = `id,user_id,cookie_id,item_id,seller_id,chat_id,request_key,status,message_key,error_kind,created_at_unix,updated_at_unix`

// scanProactiveChatRecord 把单行查询结果扫描为 ProactiveChatRecord。
func scanProactiveChatRecord(scanner interface{ Scan(...any) error }) (ProactiveChatRecord, error) {
	// record 保存当前扫描出的主动开聊记录。
	var record ProactiveChatRecord
	// err 保存扫描该行时遇到的列类型或空值错误。
	err := scanner.Scan(&record.ID, &record.UserID, &record.CookieID, &record.ItemID,
		&record.SellerID, &record.ChatID, &record.RequestKey, &record.Status,
		&record.MessageKey, &record.ErrorKind, &record.CreatedAtUnix, &record.UpdatedAtUnix)
	return record, err
}

// GetByRequestKey 按用户归属与幂等键读取既有记录；不存在时返回 ErrNotFound。
func (r *ProactiveChatOutreach) GetByRequestKey(ctx context.Context, userID int64, requestKey string) (ProactiveChatRecord, error) {
	if r == nil || r.DB == nil {
		return ProactiveChatRecord{}, errors.New("主动开聊仓储未初始化")
	}
	// normalizedKey 是去除首尾空白后的幂等键。
	normalizedKey := strings.TrimSpace(requestKey)
	if userID <= 0 || normalizedKey == "" {
		return ProactiveChatRecord{}, ErrNotFound
	}
	// record、err 保存按唯一键读取的记录与查询错误。
	record, err := scanProactiveChatRecord(r.DB.QueryRowContext(ctx,
		`SELECT `+proactiveChatColumns+` FROM proactive_chat_outreach WHERE user_id=? AND request_key=?`,
		userID, normalizedKey))
	if errors.Is(err, sql.ErrNoRows) {
		return ProactiveChatRecord{}, ErrNotFound
	}
	return record, err
}

// Reserve 在单个事务内校验幂等键、风控熔断、同目标防重、冷却间隔与小时/日上限，并写入 reserved 占位。
func (r *ProactiveChatOutreach) Reserve(ctx context.Context, input ProactiveChatReserveInput) (ProactiveChatReserveResult, error) {
	if r == nil || r.DB == nil {
		return ProactiveChatReserveResult{}, errors.New("主动开聊仓储未初始化")
	}
	// cookieID 是去除首尾空白后的账号标识。
	cookieID := strings.TrimSpace(input.CookieID)
	// itemID 是去除首尾空白后的商品标识。
	itemID := strings.TrimSpace(input.ItemID)
	// sellerID 是去除首尾空白后的卖家标识。
	sellerID := strings.TrimSpace(input.SellerID)
	// requestKey 是去除首尾空白后的幂等键。
	requestKey := strings.TrimSpace(input.RequestKey)
	if input.UserID <= 0 || cookieID == "" || itemID == "" || sellerID == "" || requestKey == "" || input.NowUnix <= 0 {
		return ProactiveChatReserveResult{}, errors.New("主动开聊预留参数无效")
	}
	// policy 是补全默认值后的频控策略。
	policy := input.Policy.normalized()
	r.reserveMu.Lock()
	defer r.reserveMu.Unlock()
	// tx、beginErr 保存本次原子预留的数据库事务及创建错误。
	tx, beginErr := r.DB.BeginTx(ctx, nil)
	if beginErr != nil {
		return ProactiveChatReserveResult{}, fmt.Errorf("开启主动开聊预留事务失败: %w", beginErr)
	}
	defer func() { _ = tx.Rollback() }()
	// existing、existingErr 检查是否命中既有 request_key 幂等记录。
	existing, existingErr := scanProactiveChatRecord(tx.QueryRowContext(ctx,
		`SELECT `+proactiveChatColumns+` FROM proactive_chat_outreach WHERE user_id=? AND request_key=?`,
		input.UserID, requestKey))
	if existingErr == nil {
		return ProactiveChatReserveResult{Record: existing, Existing: true}, nil
	}
	if !errors.Is(existingErr, sql.ErrNoRows) {
		return ProactiveChatReserveResult{}, fmt.Errorf("查询主动开聊幂等记录失败: %w", existingErr)
	}
	// riskSinceUnix 是熔断检查窗口起点（Unix 秒）。
	riskSinceUnix := input.NowUnix - policy.RiskCooldownSeconds
	// riskCount 保存窗口内触发风控或会话失效熔断的记录数。
	var riskCount int
	// scanErr 保存风控熔断计数查询的扫描错误。
	if scanErr := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM proactive_chat_outreach WHERE cookie_id=? AND status=? AND updated_at_unix>=?`,
		cookieID, ProactiveChatStatusBlockedRisk, riskSinceUnix).Scan(&riskCount); scanErr != nil {
		return ProactiveChatReserveResult{}, fmt.Errorf("检查主动开聊风控熔断失败: %w", scanErr)
	}
	if riskCount > 0 {
		return ProactiveChatReserveResult{}, ErrProactiveChatRiskBlocked
	}
	// duplicateCount 保存同账号同商品同卖家的活跃或已发出记录数。
	var duplicateCount int
	// scanErr 保存同目标防重计数查询的扫描错误。
	if scanErr := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM proactive_chat_outreach
		 WHERE cookie_id=? AND item_id=? AND seller_id=? AND status IN (?,?,?,?)`,
		cookieID, itemID, sellerID,
		ProactiveChatStatusReserved, ProactiveChatStatusSent, ProactiveChatStatusReused, ProactiveChatStatusUncertain).Scan(&duplicateCount); scanErr != nil {
		return ProactiveChatReserveResult{}, fmt.Errorf("检查主动开聊目标防重失败: %w", scanErr)
	}
	if duplicateCount > 0 {
		return ProactiveChatReserveResult{}, ErrProactiveChatDuplicate
	}
	// latestCreated 保存同账号最近一次占用配额的主动开聊时间（Unix 秒）。
	var latestCreated sql.NullInt64
	// scanErr 保存最近一次主动开聊时间查询的扫描错误。
	if scanErr := tx.QueryRowContext(ctx,
		`SELECT MAX(created_at_unix) FROM proactive_chat_outreach
		 WHERE cookie_id=? AND status IN (?,?,?,?)`,
		cookieID,
		ProactiveChatStatusReserved, ProactiveChatStatusSent, ProactiveChatStatusReused, ProactiveChatStatusUncertain).Scan(&latestCreated); scanErr != nil {
		return ProactiveChatReserveResult{}, fmt.Errorf("检查主动开聊冷却间隔失败: %w", scanErr)
	}
	if latestCreated.Valid && input.NowUnix-latestCreated.Int64 < policy.CooldownSeconds {
		return ProactiveChatReserveResult{}, ErrProactiveChatCooldown
	}
	// hourCount 保存滚动 1 小时内占用配额的主动开聊次数。
	var hourCount int
	// scanErr 保存滚动 1 小时配额计数查询的扫描错误。
	if scanErr := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM proactive_chat_outreach
		 WHERE cookie_id=? AND created_at_unix>=? AND status IN (?,?,?,?)`,
		cookieID, input.NowUnix-3600,
		ProactiveChatStatusReserved, ProactiveChatStatusSent, ProactiveChatStatusReused, ProactiveChatStatusUncertain).Scan(&hourCount); scanErr != nil {
		return ProactiveChatReserveResult{}, fmt.Errorf("检查主动开聊每小时上限失败: %w", scanErr)
	}
	if hourCount >= policy.MaxPerHour {
		return ProactiveChatReserveResult{}, ErrProactiveChatHourlyLimit
	}
	// dayCount 保存滚动 24 小时内占用配额的主动开聊次数。
	var dayCount int
	// scanErr 保存滚动 24 小时配额计数查询的扫描错误。
	if scanErr := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM proactive_chat_outreach
		 WHERE cookie_id=? AND created_at_unix>=? AND status IN (?,?,?,?)`,
		cookieID, input.NowUnix-86400,
		ProactiveChatStatusReserved, ProactiveChatStatusSent, ProactiveChatStatusReused, ProactiveChatStatusUncertain).Scan(&dayCount); scanErr != nil {
		return ProactiveChatReserveResult{}, fmt.Errorf("检查主动开聊每日上限失败: %w", scanErr)
	}
	if dayCount >= policy.MaxPerDay {
		return ProactiveChatReserveResult{}, ErrProactiveChatDailyLimit
	}
	// id、insertErr 保存新建 reserved 占位记录的自增主键及写入错误。
	id, insertErr := insertReturningID(ctx, tx, r.Dialect,
		`INSERT INTO proactive_chat_outreach
		 (user_id,cookie_id,item_id,seller_id,chat_id,request_key,status,message_key,error_kind,created_at_unix,updated_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		input.UserID, cookieID, itemID, sellerID, "", requestKey,
		ProactiveChatStatusReserved, "", "", input.NowUnix, input.NowUnix)
	if insertErr != nil {
		return ProactiveChatReserveResult{}, fmt.Errorf("写入主动开聊预留记录失败: %w", insertErr)
	}
	// commitErr 保存预留事务提交结果。
	if commitErr := tx.Commit(); commitErr != nil {
		return ProactiveChatReserveResult{}, fmt.Errorf("提交主动开聊预留事务失败: %w", commitErr)
	}
	return ProactiveChatReserveResult{
		Record: ProactiveChatRecord{
			ID: id, UserID: input.UserID, CookieID: cookieID, ItemID: itemID, SellerID: sellerID,
			RequestKey: requestKey, Status: ProactiveChatStatusReserved,
			CreatedAtUnix: input.NowUnix, UpdatedAtUnix: input.NowUnix,
		},
		Existing: false,
	}, nil
}

// UpdateStatus 回写主动开聊记录的终态、会话标识、外发消息幂等键和分类错误标识。
func (r *ProactiveChatOutreach) UpdateStatus(ctx context.Context, id int64, status, chatID, messageKey, errorKind string, nowUnix int64) error {
	if r == nil || r.DB == nil {
		return errors.New("主动开聊仓储未初始化")
	}
	if id <= 0 || strings.TrimSpace(status) == "" {
		return errors.New("主动开聊状态更新参数无效")
	}
	// err 保存状态收口 SQL 的执行结果。
	_, err := r.DB.ExecContext(ctx,
		`UPDATE proactive_chat_outreach
		 SET status=?, chat_id=CASE WHEN ?<>'' THEN ? ELSE chat_id END,
		     message_key=CASE WHEN ?<>'' THEN ? ELSE message_key END,
		     error_kind=?, updated_at_unix=?
		 WHERE id=?`,
		strings.TrimSpace(status), strings.TrimSpace(chatID), strings.TrimSpace(chatID),
		strings.TrimSpace(messageKey), strings.TrimSpace(messageKey),
		strings.TrimSpace(errorKind), nowUnix, id)
	if err != nil {
		return fmt.Errorf("更新主动开聊状态失败: %w", err)
	}
	return nil
}

// FindExistingSessionByPeerAndItem 按用户归属、账号、对端卖家 ID 与商品 ID 查询已有非空会话。
// 同时兼容裸平台 ID 与带 @goofish 后缀的历史标识；未命中时返回 ErrNotFound。
func (s *ChatStore) FindExistingSessionByPeerAndItem(ctx context.Context, userID int64, cookieID, peerUserID, itemID string) (*ChatSession, error) {
	if s == nil || s.DB == nil {
		return nil, errors.New("聊天存储未初始化")
	}
	// accountID 是去除首尾空白后的账号定位标识。
	accountID := strings.TrimSpace(cookieID)
	// normalizedPeer 是去除空白与 @goofish 协议后缀后的对端卖家标识。
	normalizedPeer := strings.TrimSuffix(strings.TrimSpace(peerUserID), "@goofish")
	// productID 是去除首尾空白后的商品定位标识。
	productID := strings.TrimSpace(itemID)
	if userID <= 0 || accountID == "" || normalizedPeer == "" || productID == "" {
		return nil, ErrNotFound
	}
	// peerWithSuffix 是携带 @goofish 后缀的对端标识变体，用于兼容历史会话列格式。
	peerWithSuffix := normalizedPeer + "@goofish"
	// session 保存从数据库扫描出的非敏感会话摘要。
	var session ChatSession
	// err 保存按归属、对端和商品条件查询最近会话的错误。
	err := s.DB.QueryRowContext(ctx, `SELECT cs.cookie_id,cs.chat_id,cs.buyer_id,cs.buyer_name,cs.buyer_avatar_url,
		cs.item_id,cs.item_title,cs.item_image_url,cs.last_message,cs.last_message_at,cs.unread_count,
		cs.account_role,cs.buyer_user_id,cs.seller_user_id,cs.role_item_id,cs.role_source,cs.auto_reply_mode
		FROM chat_sessions cs JOIN cookies c ON c.id=cs.cookie_id
		WHERE c.user_id=? AND cs.cookie_id=? AND cs.item_id=? AND TRIM(cs.chat_id)<>''
			AND (cs.buyer_id IN (?,?) OR cs.seller_user_id IN (?,?))
		ORDER BY cs.last_message_at DESC,cs.updated_at DESC LIMIT 1`,
		userID, accountID, productID, normalizedPeer, peerWithSuffix, normalizedPeer, peerWithSuffix).
		Scan(&session.CookieID, &session.ChatID, &session.BuyerID, &session.BuyerName, &session.BuyerAvatar,
			&session.ItemID, &session.ItemTitle, &session.ItemImageURL, &session.LastMessage, &session.LastMessageAt, &session.UnreadCount,
			&session.AccountRole, &session.BuyerUserID, &session.SellerUserID, &session.RoleItemID, &session.RoleSource, &session.AutoReplyMode)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &session, nil
}
