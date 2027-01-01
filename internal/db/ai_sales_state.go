package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// AISalesSessionState 保存卖家侧智能销售在一个买家会话中已确认的持久记忆。
// 四个列表字段以 JSON 文本存储于 VARCHAR(2000) 列，调用方负责条数与 rune 上限截断；
// 本结构绝不保存底价、密钥、Cookie 或订单隐私明细。
type AISalesSessionState struct {
	// CookieID 是卖家账号标识。
	CookieID string
	// ChatID 是买家会话标识。
	ChatID string
	// ItemID 是对话聚焦的商品标识；空串表示跨商品的一般咨询。
	ItemID string
	// Stage 是销售阶段标签（如 inquiry、negotiating、closing、aftercare），由模型归纳、引擎白名单收敛。
	Stage string
	// BuyerNeedsJSON 是买家已表达需求列表的 JSON 数组文本。
	BuyerNeedsJSON string
	// ConcernsJSON 是买家顾虑列表的 JSON 数组文本。
	ConcernsJSON string
	// UnresolvedQuestionsJSON 是买家尚未得到解答的问题列表 JSON 数组文本。
	UnresolvedQuestionsJSON string
	// ConfirmedFactsJSON 是双方已确认的客观事实列表 JSON 数组文本。
	ConfirmedFactsJSON string
	// LastBuyerOfferCents 是买家最近一次明确出价（整数分），0 表示尚无出价。
	LastBuyerOfferCents int64
	// LastOurOfferCents 是我方最近一次已实际发出且获授权的价格（整数分），0 表示尚未报价。
	LastOurOfferCents int64
	// Summary 是对更早对话的简短摘要，用于长会话不丢失背景。
	Summary string
	// Version 是状态版本号，每次更新递增，用于观测记忆演进。
	Version int64
	// CreatedAtUnix 是首次创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是最近一次更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// AISalesStateStore 是 ai_sales_session_states 表的仓储，仅依赖本地 SQL，零 MTOP 请求。
type AISalesStateStore struct {
	// DB 是底层数据库连接池。
	DB *sql.DB
	// Dialect 用于生成跨方言 upsert 语句。
	Dialect Dialect
}

// NormalizeAISalesStringList 把列表编码为紧凑 JSON 数组字符串，nil 切片统一编码为 "[]"。
// values 是待序列化的字符串列表；返回值可直接写入 VARCHAR(2000) 列。
func NormalizeAISalesStringList(values []string) string {
	if values == nil {
		values = []string{}
	}
	// encoded 保存序列化后的 JSON 文本；字符串切片序列化不会失败。
	encoded, err := json.Marshal(values)
	if err != nil {
		return "[]"
	}
	return string(encoded)
}

// ParseAISalesStringList 解析 JSON 字符串数组；空串、NULL 或非法 JSON 一律回退为空切片而不报错，
// 避免历史脏数据阻断买家正常回复。
// raw 是数据库中的 JSON 文本；返回值是非 nil 的字符串切片。
func ParseAISalesStringList(raw string) []string {
	// values 保存解析出的字符串列表。
	var values []string
	// unmarshalErr 保存 JSON 列表文本的反序列化错误；解析失败按空列表返回。
	unmarshalErr := json.Unmarshal([]byte(raw), &values)
	if unmarshalErr != nil || values == nil {
		return []string{}
	}
	return values
}

// Get 读取指定账号、会话与商品维度的销售记忆；不存在时返回 ErrNotFound。
// ctx 是取消边界；cookieID、chatID、itemID 定位唯一记忆行。
func (s *AISalesStateStore) Get(ctx context.Context, cookieID, chatID, itemID string) (*AISalesSessionState, error) {
	// state 保存扫描出的记忆行。
	state := &AISalesSessionState{}
	// err 保存查询与扫描结果；无行映射为 ErrNotFound。
	err := s.DB.QueryRowContext(ctx, `SELECT cookie_id, chat_id, item_id, stage, buyer_needs_json, concerns_json,
		unresolved_questions_json, confirmed_facts_json, last_buyer_offer_cents, last_our_offer_cents,
		summary, version, created_at_unix, updated_at_unix
		FROM ai_sales_session_states WHERE cookie_id=? AND chat_id=? AND item_id=?`, cookieID, chatID, itemID).Scan(
		&state.CookieID, &state.ChatID, &state.ItemID, &state.Stage, &state.BuyerNeedsJSON, &state.ConcernsJSON,
		&state.UnresolvedQuestionsJSON, &state.ConfirmedFactsJSON, &state.LastBuyerOfferCents, &state.LastOurOfferCents,
		&state.Summary, &state.Version, &state.CreatedAtUnix, &state.UpdatedAtUnix)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return state, nil
}

// Upsert 按 (cookie_id, chat_id, item_id) 幂等写入或覆盖会话销售记忆。
// state 中的四个 *_json 字段为空串时自动归一为 "[]"；created_at_unix 为 0 时取当前 UTC Unix 秒，
// updated_at_unix 始终刷新为当前 UTC Unix 秒。
func (s *AISalesStateStore) Upsert(ctx context.Context, state AISalesSessionState) error {
	// now 是本次写入使用的 UTC Unix 秒时间戳。
	now := time.Now().UTC().Unix()
	// createdAt 保留首次写入时间；调用方传入 0 时使用当前时间。
	createdAt := state.CreatedAtUnix
	if createdAt <= 0 {
		createdAt = now
	}
	// version 保证版本号从 1 起步，调用方传入已有版本时递增以反映更新次数。
	version := state.Version + 1
	if version <= 1 {
		version = 1
	}
	// args 顺序与下方 INSERT 列严格一一对应，共 14 个业务列 + created_at_unix 占位。
	_, err := s.DB.ExecContext(ctx, `INSERT INTO ai_sales_session_states
		(cookie_id, chat_id, item_id, stage, buyer_needs_json, concerns_json, unresolved_questions_json,
		 confirmed_facts_json, last_buyer_offer_cents, last_our_offer_cents, summary, version, created_at_unix, updated_at_unix)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`+dialectUpsert(s.Dialect, []string{"cookie_id", "chat_id", "item_id"}, map[string]string{
		"stage":                     "EXCLUDED.stage",
		"buyer_needs_json":          "EXCLUDED.buyer_needs_json",
		"concerns_json":             "EXCLUDED.concerns_json",
		"unresolved_questions_json": "EXCLUDED.unresolved_questions_json",
		"confirmed_facts_json":      "EXCLUDED.confirmed_facts_json",
		"last_buyer_offer_cents":    "EXCLUDED.last_buyer_offer_cents",
		"last_our_offer_cents":      "EXCLUDED.last_our_offer_cents",
		"summary":                   "EXCLUDED.summary",
		"version":                   "EXCLUDED.version",
		"updated_at_unix":           "EXCLUDED.updated_at_unix",
	}),
		state.CookieID, state.ChatID, state.ItemID, state.Stage,
		normalizeAIStateJSON(state.BuyerNeedsJSON), normalizeAIStateJSON(state.ConcernsJSON),
		normalizeAIStateJSON(state.UnresolvedQuestionsJSON), normalizeAIStateJSON(state.ConfirmedFactsJSON),
		state.LastBuyerOfferCents, state.LastOurOfferCents, state.Summary, version, createdAt, now)
	return err
}

// normalizeAIStateJSON 把空白的 JSON 列输入归一为 "[]"，避免 VARCHAR(2000) 非空列写入空串语义歧义。
// raw 是调用方传入的 JSON 文本。
func normalizeAIStateJSON(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return "[]"
	}
	return raw
}
