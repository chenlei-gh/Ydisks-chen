package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// 买家侧 AI 采购助手配置状态常量；仅 active 状态允许模型决策后自动发送消息。
const (
	// BuyerAssistantStatusActive 表示采购助手正在显式开启的跟进有效期内。
	BuyerAssistantStatusActive = "active"
	// BuyerAssistantStatusPaused 表示采购助手已暂停，等待人工恢复或调整目标。
	BuyerAssistantStatusPaused = "paused"
	// BuyerAssistantStatusCompleted 表示跟进目标已达成或轮次已耗尽并收口。
	BuyerAssistantStatusCompleted = "completed"
	// BuyerAssistantStatusStopped 表示买家助手已被用户或模型明确终止。
	BuyerAssistantStatusStopped = "stopped"
)

// BuyerAssistantSession 是按账号和会话隔离的买家侧采购助手持久化配置与跟进状态。
// BudgetCents 仅保存在数据库与本地安全阀中，严禁写入模型 Prompt、日志或通知正文。
type BuyerAssistantSession struct {
	// ID 是数据库自增主键。
	ID int64
	// UserID 是开启该助手的本地用户标识。
	UserID int64
	// CookieID 是执行采购跟进的闲鱼账号标识。
	CookieID string
	// ChatID 是平台会话标识（已去除协议后缀）。
	ChatID string
	// ItemID 是开启时绑定的目标商品标识。
	ItemID string
	// PeerUserID 是开启时记录的会话对端平台用户标识，通常为卖家。
	PeerUserID string
	// Status 是生命周期状态：active、paused、completed 或 stopped。
	Status string
	// PauseReason 是暂停或停止的机器可读原因，例如 manual_takeover 或 risk_blocked。
	PauseReason string
	// GoalPrompt 是用户填写的采购跟进目标。
	GoalPrompt string
	// FocusPoints 是用户希望重点确认的商品细节或交易条件。
	FocusPoints string
	// BudgetCents 是心理最高预算，单位为分；0 表示不设预算上限。
	BudgetCents int64
	// AllowInquiry 允许助手主动询问商品细节。
	AllowInquiry bool
	// AllowOffer 允许助手在预算内主动出价；关闭时模型出价会被安全阀拦截。
	AllowOffer bool
	// MaxRounds 是单个有效期内允许 AI 实际发出的最大文字轮次。
	MaxRounds int
	// UsedRounds 是已经成功发到平台的 AI 文字轮次。
	UsedRounds int
	// MinIntervalMS 是两次 AI 自动回复之间允许的最小间隔，单位毫秒。
	MinIntervalMS int
	// ExpiresAtUnix 是本次开启有效期的截止 Unix 秒时间戳。
	ExpiresAtUnix int64
	// QuotedPriceCents 是最近一次从卖家回复中确认的报价，单位为分；0 表示尚未报价。
	QuotedPriceCents int64
	// ConfirmedFactsJSON 是程序侧合并去重后的已确认商品事实 JSON 数组。
	ConfirmedFactsJSON string
	// Summary 是最近一次收口或暂停时保存的跟进摘要。
	Summary string
	// LastInboundKey 是最近一次已处理到终态的入站消息幂等键。
	LastInboundKey string
	// LastReplyAtMS 是最近一次 AI 消息确认发送成功的 Unix 毫秒时间戳。
	LastReplyAtMS int64
	// Generation 是配置代数；每次开启、恢复或人工接管递增，用于作废在途模型决策。
	Generation int64
	// CreatedAtUnix 是首次创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是最近持久化更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// BuyerAssistantSaveInput 是显式开启或更新采购助手配置的持久化入参。
type BuyerAssistantSaveInput struct {
	// UserID 是操作者的本地用户标识。
	UserID int64
	// CookieID 是执行账号标识。
	CookieID string
	// ChatID 是目标会话标识。
	ChatID string
	// ItemID 是关联商品标识。
	ItemID string
	// PeerUserID 是目标卖家或对端平台标识。
	PeerUserID string
	// GoalPrompt 是用户配置的跟进目标。
	GoalPrompt string
	// FocusPoints 是用户配置的关注点。
	FocusPoints string
	// BudgetCents 是心理最高预算（分）。
	BudgetCents int64
	// AllowInquiry 是否允许询问细节。
	AllowInquiry bool
	// AllowOffer 是否允许预算内主动报价。
	AllowOffer bool
	// MaxRounds 是最大自动文字轮次。
	MaxRounds int
	// MinIntervalMS 是最小发送间隔（毫秒）。
	MinIntervalMS int
	// TTLHours 是本次开启后的有效期小时数。
	TTLHours int
	// ResetProgress 为真时清空已有确认事实、报价与已用轮次，开始新一轮跟进。
	ResetProgress bool
	// NowUnix 是本次写入采用的服务端 Unix 秒时间。
	NowUnix int64
}

// BuyerAssistantSessionContext 是从 chat_sessions 直接读取的会话身份事实，不受商品 role_item_id 绑定限制。
type BuyerAssistantSessionContext struct {
	// AccountRole 是会话持久化角色：buyer、seller 或 unknown。
	AccountRole string
	// PeerUserID 是会话对端用户标识（chat_sessions.buyer_id 历史列）。
	PeerUserID string
	// BuyerUserID 是已确认的买家平台标识。
	BuyerUserID string
	// SellerUserID 是已确认的卖家平台标识。
	SellerUserID string
	// ItemID 是会话当前关联商品标识。
	ItemID string
	// ItemTitle 是会话当前关联商品标题。
	ItemTitle string
	// AutoReplyMode 是会话回复模式（auto 或 manual）。
	AutoReplyMode string
}

// BuyerAssistantStore 负责买家侧 AI 采购助手配置表的读写；所有 SQL 集中在 internal/db。
type BuyerAssistantStore struct {
	// DB 是数据库连接池。
	DB *sql.DB
	// Dialect 标识当前数据库方言，用于生成可移植 UPSERT 子句。
	Dialect Dialect
}

// buyerAssistantSelectColumns 固定采购助手单行查询的列顺序，供所有读取入口共用扫描逻辑。
const buyerAssistantSelectColumns = `id,user_id,cookie_id,chat_id,item_id,peer_user_id,status,pause_reason,goal_prompt,focus_points,budget_cents,allow_inquiry,allow_offer,max_rounds,used_rounds,min_interval_ms,expires_at_unix,quoted_price_cents,confirmed_facts_json,summary,last_inbound_key,last_reply_at_ms,generation,created_at_unix,updated_at_unix`

// scanBuyerAssistantSession 把单行查询扫描为结构化配置并还原布尔列。
// row 支持 *sql.Row 或 *sql.Rows；扫描失败原样返回底层错误。
func scanBuyerAssistantSession(row interface{ Scan(...any) error }) (BuyerAssistantSession, error) {
	// cfg 保存扫描出的采购助手配置。
	var cfg BuyerAssistantSession
	// allowInquiry、allowOffer 是数据库整数布尔列的扫描容器。
	var allowInquiry, allowOffer int
	// scanErr 保存整行字段扫描失败原因。
	scanErr := row.Scan(&cfg.ID, &cfg.UserID, &cfg.CookieID, &cfg.ChatID, &cfg.ItemID, &cfg.PeerUserID,
		&cfg.Status, &cfg.PauseReason, &cfg.GoalPrompt, &cfg.FocusPoints, &cfg.BudgetCents,
		&allowInquiry, &allowOffer, &cfg.MaxRounds, &cfg.UsedRounds, &cfg.MinIntervalMS,
		&cfg.ExpiresAtUnix, &cfg.QuotedPriceCents, &cfg.ConfirmedFactsJSON, &cfg.Summary,
		&cfg.LastInboundKey, &cfg.LastReplyAtMS, &cfg.Generation, &cfg.CreatedAtUnix, &cfg.UpdatedAtUnix)
	if scanErr != nil {
		return BuyerAssistantSession{}, scanErr
	}
	cfg.AllowInquiry = allowInquiry != 0
	cfg.AllowOffer = allowOffer != 0
	return cfg, nil
}

// Get 读取指定账号和会话的采购助手配置；未配置时返回 ErrNotFound。
func (s *BuyerAssistantStore) Get(ctx context.Context, cookieID, chatID string) (BuyerAssistantSession, error) {
	if s == nil || s.DB == nil {
		return BuyerAssistantSession{}, errors.New("采购助手存储未初始化")
	}
	// cfg 保存按会话精确查询到的配置。
	cfg, err := scanBuyerAssistantSession(s.DB.QueryRowContext(ctx,
		`SELECT `+buyerAssistantSelectColumns+` FROM buyer_assistant_sessions WHERE cookie_id=? AND chat_id=?`,
		strings.TrimSpace(cookieID), strings.TrimSpace(chatID)))
	if errors.Is(err, sql.ErrNoRows) {
		return BuyerAssistantSession{}, ErrNotFound
	}
	if err != nil {
		return BuyerAssistantSession{}, err
	}
	return cfg, nil
}

// SaveActive 显式开启或更新采购助手配置并返回最新持久化行。
// 默认保留已确认事实、报价与已用轮次（用户调整目标时不丢记忆），仅 ResetProgress 为真时重置进度；
// 每次保存都会递增 generation，使正在执行中的旧模型决策失效。
func (s *BuyerAssistantStore) SaveActive(ctx context.Context, input BuyerAssistantSaveInput) (BuyerAssistantSession, error) {
	if s == nil || s.DB == nil {
		return BuyerAssistantSession{}, errors.New("采购助手存储未初始化")
	}
	// now 是未显式传入时间时使用的当前 Unix 秒。
	now := input.NowUnix
	if now <= 0 {
		now = time.Now().Unix()
	}
	// ttlHours 保证有效期为正数，非法值回退到 24 小时。
	ttlHours := input.TTLHours
	if ttlHours <= 0 {
		ttlHours = 24
	}
	// maxRounds 是合法化后的最大自动轮次。
	maxRounds := input.MaxRounds
	if maxRounds <= 0 {
		maxRounds = 8
	}
	// minInterval 是合法化后的最小发送间隔（毫秒）。
	minInterval := input.MinIntervalMS
	if minInterval < 0 {
		minInterval = 0
	}
	// allowInquiry、allowOffer 把布尔开关编码为三方言一致的整数。
	allowInquiry, allowOffer := 0, 0
	if input.AllowInquiry {
		allowInquiry = 1
	}
	if input.AllowOffer {
		allowOffer = 1
	}
	// assignments 定义冲突更新列；未开启 reset_progress 时以原列表达式保留记忆与轮次。
	assignments := map[string]string{
		"user_id": "EXCLUDED.user_id", "item_id": "EXCLUDED.item_id", "peer_user_id": "EXCLUDED.peer_user_id",
		"status": "'active'", "pause_reason": "''", "goal_prompt": "EXCLUDED.goal_prompt", "focus_points": "EXCLUDED.focus_points",
		"budget_cents": "EXCLUDED.budget_cents", "allow_inquiry": "EXCLUDED.allow_inquiry", "allow_offer": "EXCLUDED.allow_offer",
		"max_rounds": "EXCLUDED.max_rounds", "min_interval_ms": "EXCLUDED.min_interval_ms", "expires_at_unix": "EXCLUDED.expires_at_unix",
		"generation": "generation+1", "updated_at_unix": "EXCLUDED.updated_at_unix",
	}
	if input.ResetProgress {
		assignments["used_rounds"] = "0"
		assignments["confirmed_facts_json"] = "'[]'"
		assignments["quoted_price_cents"] = "0"
		assignments["summary"] = "''"
	}
	// insertSQL 是三方言 UPSERT 语句，唯一冲突键为 (cookie_id, chat_id)。
	insertSQL := `INSERT INTO buyer_assistant_sessions
		(user_id,cookie_id,chat_id,item_id,peer_user_id,status,pause_reason,goal_prompt,focus_points,budget_cents,allow_inquiry,allow_offer,max_rounds,min_interval_ms,expires_at_unix,generation,created_at_unix,updated_at_unix)
		VALUES(?,?,?,?,?,'active','',?,?,?,?,?,?,?,?,1,?,?)` +
		dialectUpsert(s.Dialect, []string{"cookie_id", "chat_id"}, assignments)
	// execErr 保存配置 UPSERT 执行失败原因。
	_, execErr := s.DB.ExecContext(ctx, insertSQL,
		input.UserID, strings.TrimSpace(input.CookieID), strings.TrimSpace(input.ChatID), strings.TrimSpace(input.ItemID), strings.TrimSpace(input.PeerUserID),
		clampRunes(input.GoalPrompt, 1000), clampRunes(input.FocusPoints, 1000), input.BudgetCents, allowInquiry, allowOffer,
		maxRounds, minInterval, now+int64(ttlHours)*3600, now, now)
	if execErr != nil {
		return BuyerAssistantSession{}, execErr
	}
	return s.Get(ctx, input.CookieID, input.ChatID)
}

// clampRunes 按 Unicode 字符数截断字符串并去除首尾空白，保证三方言 VARCHAR 列不因超长拒绝写入。
// value 是待写入文本，maxRunes 是最大字符数；返回值不含首尾空白且字符数不超过 maxRunes。
func clampRunes(value string, maxRunes int) string {
	// trimmed 是去除首尾空白后的 Unicode 字符切片。
	trimmed := []rune(strings.TrimSpace(value))
	if maxRunes > 0 && len(trimmed) > maxRunes {
		trimmed = trimmed[:maxRunes]
	}
	return string(trimmed)
}

// SessionContext 直接按 (cookie_id, chat_id) 读取会话角色与对端身份，不要求入站消息携带相同 item_id。
func (s *BuyerAssistantStore) SessionContext(ctx context.Context, cookieID, chatID string) (BuyerAssistantSessionContext, error) {
	if s == nil || s.DB == nil {
		return BuyerAssistantSessionContext{}, errors.New("采购助手存储未初始化")
	}
	// out 保存从 chat_sessions 读取的会话身份摘要。
	var out BuyerAssistantSessionContext
	// queryErr 保存查询失败原因。
	queryErr := s.DB.QueryRowContext(ctx, `SELECT account_role,buyer_id,buyer_user_id,seller_user_id,item_id,item_title,auto_reply_mode
		FROM chat_sessions WHERE cookie_id=? AND chat_id=?`, strings.TrimSpace(cookieID), strings.TrimSpace(chatID)).
		Scan(&out.AccountRole, &out.PeerUserID, &out.BuyerUserID, &out.SellerUserID, &out.ItemID, &out.ItemTitle, &out.AutoReplyMode)
	if errors.Is(queryErr, sql.ErrNoRows) {
		return BuyerAssistantSessionContext{}, ErrNotFound
	}
	if queryErr != nil {
		return BuyerAssistantSessionContext{}, queryErr
	}
	return out, nil
}

// RecentMessages 返回指定会话最近 limit 条消息（按时间正序），供买家助手构造独立上下文。
func (s *BuyerAssistantStore) RecentMessages(ctx context.Context, cookieID, chatID string, limit int) ([]ChatMessage, error) {
	if s == nil || s.DB == nil {
		return nil, errors.New("采购助手存储未初始化")
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	// rows 保存按时间倒序取出的最近消息游标。
	rows, queryErr := s.DB.QueryContext(ctx, `SELECT id,cookie_id,chat_id,message_key,direction,sender_id,sender_name,message_type,content,sent_at
		FROM chat_messages WHERE cookie_id=? AND chat_id=? ORDER BY sent_at DESC,id DESC LIMIT ?`,
		strings.TrimSpace(cookieID), strings.TrimSpace(chatID), limit)
	if queryErr != nil {
		return nil, queryErr
	}
	defer rows.Close()
	// items 保存倒序读取的消息，稍后整体翻转为正序。
	var items []ChatMessage
	// scanRowErr 保存游标遍历中的单行扫描错误。
	for rows.Next() {
		// msg 保存当前扫描出的单条消息。
		var msg ChatMessage
		// scanErr 保存当前消息行的字段扫描错误。
		if scanErr := rows.Scan(&msg.ID, &msg.CookieID, &msg.ChatID, &msg.MessageKey, &msg.Direction, &msg.SenderID, &msg.SenderName, &msg.MessageType, &msg.Content, &msg.SentAt); scanErr != nil {
			return nil, scanErr
		}
		items = append(items, msg)
	}
	// rowsErr 保存消息游标遍历结束后数据库返回的延迟错误；非空时放弃本批结果。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	// 反转为时间正序，使模型按对话发生顺序阅读。
	for left, right := 0, len(items)-1; left < right; left, right = left+1, right-1 {
		items[left], items[right] = items[right], items[left]
	}
	return items, nil
}
