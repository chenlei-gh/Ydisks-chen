package db

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// PauseBuyerAssistantManual 把指定会话非终态的采购助手配置切为人工接管暂停。
// 只有当前仍处于可推进状态（active 或非 manual_takeover 的 paused）时才递增 generation，保证重复回显幂等且不刷代数。
// 返回 changed 表示本次调用是否实际改写了配置行。
func (s *BuyerAssistantStore) PauseBuyerAssistantManual(ctx context.Context, cookieID, chatID, reason string, nowUnix int64) (changed bool, err error) {
	if s == nil || s.DB == nil {
		return false, nil
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	// normalizedReason 把空原因归一为 manual_takeover。
	normalizedReason := strings.TrimSpace(reason)
	if normalizedReason == "" {
		normalizedReason = "manual_takeover"
	}
	// result 保存条件 UPDATE 的影响行数；命中非终态且尚未处于同原因暂停的行才递增 generation。
	result, execErr := s.DB.ExecContext(ctx, `UPDATE buyer_assistant_sessions
		SET status='paused', pause_reason=?, generation=generation+1, updated_at_unix=?
		WHERE cookie_id=? AND chat_id=? AND status NOT IN ('completed','stopped')
		  AND NOT (status='paused' AND pause_reason=?)`,
		clampRunes(normalizedReason, 64), nowUnix, strings.TrimSpace(cookieID), strings.TrimSpace(chatID), clampRunes(normalizedReason, 64))
	if execErr != nil {
		return false, execErr
	}
	// affected 是本次 UPDATE 实际修改的行数。
	affected, rowsErr := result.RowsAffected()
	if rowsErr != nil {
		return false, rowsErr
	}
	return affected > 0, nil
}

// PauseBuyerAssistantState 把指定会话的采购助手切到非人工接管的指定暂停原因，并递增 generation 作废旧在途决策。
// 同时写入可选的摘要与最后入站幂等键；已完成或已停止的配置不会被重新改成 paused。
func (s *BuyerAssistantStore) PauseBuyerAssistantState(ctx context.Context, cookieID, chatID, reason, summary, lastInboundKey string, nowUnix int64) (bool, error) {
	return s.updateBuyerAssistantTerminalOrPause(ctx, cookieID, chatID, "paused", reason, summary, lastInboundKey, nowUnix, true)
}

// FinishBuyerAssistant 把采购助手推进到 completed 或 stopped 终态并持久化摘要与最后入站键。
func (s *BuyerAssistantStore) FinishBuyerAssistant(ctx context.Context, cookieID, chatID, status, reason, summary, lastInboundKey string, nowUnix int64) (bool, error) {
	if status != BuyerAssistantStatusCompleted && status != BuyerAssistantStatusStopped {
		status = BuyerAssistantStatusCompleted
	}
	return s.updateBuyerAssistantTerminalOrPause(ctx, cookieID, chatID, status, reason, summary, lastInboundKey, nowUnix, false)
}

// updateBuyerAssistantTerminalOrPause 执行带终态保护的暂停/收口 UPDATE，并按需递增 generation。
func (s *BuyerAssistantStore) updateBuyerAssistantTerminalOrPause(ctx context.Context, cookieID, chatID, status, reason, summary, lastInboundKey string, nowUnix int64, bumpGeneration bool) (bool, error) {
	if s == nil || s.DB == nil {
		return false, nil
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	// generationExpr 按状态语义决定是否递增代数；发送失败或人工暂停后必须作废仍在返回途中的旧决策。
	generationExpr := "generation"
	if bumpGeneration {
		generationExpr = "generation+1"
	}
	// query 只更新非终态行，避免迟到的模型回包覆盖用户已经显式停止的状态。
	query := `UPDATE buyer_assistant_sessions
		SET status=?, pause_reason=?, summary=CASE WHEN ?<>'' THEN ? ELSE summary END,
		    last_inbound_key=CASE WHEN ?<>'' THEN ? ELSE last_inbound_key END,
		    generation=` + generationExpr + `, updated_at_unix=?
		WHERE cookie_id=? AND chat_id=? AND status NOT IN ('completed','stopped')`
	// boundedSummary 按字符数截断摘要，避免 MySQL/PG 超长 VARCHAR 报错。
	boundedSummary := clampRunes(summary, 2000)
	// result 保存 UPDATE 执行结果。
	result, execErr := s.DB.ExecContext(ctx, query, status, clampRunes(reason, 64), boundedSummary, boundedSummary,
		strings.TrimSpace(lastInboundKey), strings.TrimSpace(lastInboundKey), nowUnix, strings.TrimSpace(cookieID), strings.TrimSpace(chatID))
	if execErr != nil {
		return false, execErr
	}
	// affected 是实际更新的行数。
	affected, rowsErr := result.RowsAffected()
	return affected > 0, rowsErr
}

// ClaimBuyerAssistantInbound 在发起模型调用前原子登记本轮入站幂等键并复核 active、代数、有效期与轮次上限。
// 命中相同 last_inbound_key 或状态已非 active 时返回 false，防止同一入站消息在重连或重复投递时重复触发模型。
func (s *BuyerAssistantStore) ClaimBuyerAssistantInbound(ctx context.Context, cookieID, chatID, inboundKey string, generation int64, nowUnix int64) (bool, error) {
	if s == nil || s.DB == nil {
		return false, nil
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	// result 保存条件认领 UPDATE 结果：只有仍处于 active、代数一致、未过期、键未处理且未超轮次的配置才能认领。
	result, execErr := s.DB.ExecContext(ctx, `UPDATE buyer_assistant_sessions
		SET last_inbound_key=?, updated_at_unix=?
		WHERE cookie_id=? AND chat_id=? AND status='active' AND generation=? AND expires_at_unix>? AND last_inbound_key<>? AND used_rounds<max_rounds`,
		clampRunes(inboundKey, 128), nowUnix, strings.TrimSpace(cookieID), strings.TrimSpace(chatID), generation, nowUnix, clampRunes(inboundKey, 128))
	if execErr != nil {
		return false, execErr
	}
	// affected 是认领成功的行数。
	affected, rowsErr := result.RowsAffected()
	return affected > 0, rowsErr
}

// VerifyBuyerAssistantActive 在发送前会话锁内原子复核配置仍为 active、代数未变且未过期。
// 该校验在 chatapp 的 sessionOperations 锁内调用，人工 Web 发送必须先释放同一把锁后才能改写状态。
func (s *BuyerAssistantStore) VerifyBuyerAssistantActive(ctx context.Context, cookieID, chatID string, generation int64, nowUnix int64) (bool, error) {
	if s == nil || s.DB == nil {
		return false, nil
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	// activeCount 保存仍满足发送条件的行数。
	var activeCount int
	// queryErr 保存计数查询失败原因。
	queryErr := s.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM buyer_assistant_sessions
		WHERE cookie_id=? AND chat_id=? AND status='active' AND generation=? AND expires_at_unix>?`,
		strings.TrimSpace(cookieID), strings.TrimSpace(chatID), generation, nowUnix).Scan(&activeCount)
	if queryErr != nil {
		return false, queryErr
	}
	return activeCount > 0, nil
}

// ResumeBuyerAssistant 恢复已暂停且配置仍存在的采购助手；过期配置顺延一个新的有效期，保留已有事实记忆并递增 generation。
func (s *BuyerAssistantStore) ResumeBuyerAssistant(ctx context.Context, cookieID, chatID string, ttlHours int, nowUnix int64) (bool, error) {
	if s == nil || s.DB == nil {
		return false, nil
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	if ttlHours <= 0 {
		ttlHours = 24
	}
	// result 仅允许 paused 状态恢复，completed/stopped 需要用户重新显式 save。
	result, execErr := s.DB.ExecContext(ctx, `UPDATE buyer_assistant_sessions
		SET status='active', pause_reason='', expires_at_unix=CASE WHEN expires_at_unix<? THEN ? ELSE expires_at_unix END,
		    generation=generation+1, updated_at_unix=?
		WHERE cookie_id=? AND chat_id=? AND status='paused'`,
		nowUnix, nowUnix+int64(ttlHours)*3600, nowUnix, strings.TrimSpace(cookieID), strings.TrimSpace(chatID))
	if execErr != nil {
		return false, execErr
	}
	// affected 是恢复成功的行数。
	affected, rowsErr := result.RowsAffected()
	return affected > 0, rowsErr
}

// UpdateBuyerAssistantFacts 在非发送类终态（如 wait）下持久化合并后的确认事实、报价、摘要与最后入站键。
func (s *BuyerAssistantStore) UpdateBuyerAssistantFacts(ctx context.Context, cookieID, chatID string, generation int64, facts []string, quotedPriceCents int64, summary, lastInboundKey string, nowUnix int64) error {
	if s == nil || s.DB == nil {
		return nil
	}
	// factsJSON 是程序侧去重后的字符串数组 JSON，不包含预算数字。
	factsJSON, marshalErr := json.Marshal(facts)
	if marshalErr != nil {
		factsJSON = []byte("[]")
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	// updateQuery 仅在配置仍 active 且代数未变时写入记忆，防止覆盖人工接管后的状态。
	_, execErr := s.DB.ExecContext(ctx, `UPDATE buyer_assistant_sessions
		SET confirmed_facts_json=?, quoted_price_cents=CASE WHEN ?>0 THEN ? ELSE quoted_price_cents END,
		    summary=?, last_inbound_key=?, updated_at_unix=?
		WHERE cookie_id=? AND chat_id=? AND status='active' AND generation=?`,
		string(factsJSON), quotedPriceCents, quotedPriceCents, clampRunes(summary, 2000), clampRunes(lastInboundKey, 128), nowUnix,
		strings.TrimSpace(cookieID), strings.TrimSpace(chatID), generation)
	return execErr
}

// RecordBuyerAssistantSent 在 AI 消息被平台确认发送成功后原子递增已用轮次并更新事实摘要。
// 条件 UPDATE 保证 used_rounds < max_rounds；返回值表示是否仍有剩余轮次可继续跟进。
func (s *BuyerAssistantStore) RecordBuyerAssistantSent(ctx context.Context, cookieID, chatID string, generation int64, facts []string, quotedPriceCents int64, lastReplyAtMS int64, summary, lastInboundKey string, nowUnix int64) (hasRemaining bool, err error) {
	if s == nil || s.DB == nil {
		return false, nil
	}
	// factsJSON 是本轮合并去重后的确认事实。
	factsJSON, _ := json.Marshal(facts)
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	// result 只在代数一致、仍 active 且未超轮次时递增已用轮次。
	result, execErr := s.DB.ExecContext(ctx, `UPDATE buyer_assistant_sessions
		SET used_rounds=used_rounds+1, confirmed_facts_json=?,
		    quoted_price_cents=CASE WHEN ?>0 THEN ? ELSE quoted_price_cents END,
		    summary=?, last_inbound_key=?, last_reply_at_ms=?, updated_at_unix=?
		WHERE cookie_id=? AND chat_id=? AND status='active' AND generation=? AND used_rounds<max_rounds`,
		string(factsJSON), quotedPriceCents, quotedPriceCents, clampRunes(summary, 2000), clampRunes(lastInboundKey, 128),
		lastReplyAtMS, nowUnix, strings.TrimSpace(cookieID), strings.TrimSpace(chatID), generation)
	if execErr != nil {
		return false, execErr
	}
	// affected 为 0 说明发送期间发生人工接管或轮次耗尽，剩余轮次视为 0。
	affected, rowsErr := result.RowsAffected()
	if rowsErr != nil || affected == 0 {
		return false, rowsErr
	}
	// updated 是递增后的最新行，用于判断是否恰好用完本轮配额。
	updated, getErr := s.Get(ctx, cookieID, chatID)
	if getErr != nil {
		return false, getErr
	}
	return updated.UsedRounds < updated.MaxRounds && updated.Status == BuyerAssistantStatusActive, nil
}

// MergeBuyerAssistantFacts 合并已确认事实字符串，忽略空白并去重，最多保留 30 条以防上下文无限膨胀。
func MergeBuyerAssistantFacts(existingJSON string, incoming []string) []string {
	// merged 保存按原有顺序排列的去重事实。
	merged := make([]string, 0, 30)
	// seen 记录已出现的规范化事实文本。
	seen := make(map[string]bool)
	// appendUnique 把单条非空且未出现的事实追加到合并列表。
	appendUnique := func(raw string) {
		// text 是去除首尾空白并截断到 120 字符内的事实文本，确保 30 条连同 JSON 引号逗号也不超 VARCHAR(4000) 列容量。
		text := clampRunes(raw, 120)
		if text == "" || seen[text] || len(merged) >= 30 {
			return
		}
		seen[text] = true
		merged = append(merged, text)
	}
	// previous 是数据库中既有的 JSON 数组。
	var previous []string
	if json.Unmarshal([]byte(existingJSON), &previous) == nil {
		// item 是数据库中已持久化的一条历史确认事实，按原顺序优先进入合并结果。
		for _, item := range previous {
			appendUnique(item)
		}
	}
	// item 是本轮模型新识别出的一条待合并确认事实。
	for _, item := range incoming {
		appendUnique(item)
	}
	return merged
}
