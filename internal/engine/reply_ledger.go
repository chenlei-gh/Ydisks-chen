package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"time"

	"xianyu-go/internal/db"
)

const (
	// ReplySourceWS 表示来自实时 WebSocket 推送的入站消息回复触发。
	ReplySourceWS = "ws"
	// ReplySourceBackfill 表示来自断线重连或休眠恢复补偿扫描的入站消息回复触发。
	ReplySourceBackfill = "backfill"

	// replyLedgerStaleProcessingWindow 控制卡死 processing 记录允许被重新接管的最短陈旧时间。
	replyLedgerStaleProcessingWindow = 3 * time.Minute
	// replyLedgerCloseTimeout 限制回复终态写入账本的最长收尾时间，防止阻塞主链路。
	replyLedgerCloseTimeout = 5 * time.Second
)

// errReplySuperseded 表示当前回复批次在发送前被更新的买家消息或人工回复替代。
var errReplySuperseded = errors.New("回复批次已被更新的消息或人工回复替代")

// errReplyConnUnavailable 表示补偿回复发送前账号 WebSocket 连接已不可用。
var errReplyConnUnavailable = errors.New("账号 WebSocket 连接已断开，中止补偿回复发送")

// ReplyLedgerStore 定义回复服务使用的最小持久化消息处理账本契约。
// *db.RecoveryStore 直接满足该接口；测试可注入替身以模拟并发抢占与不确定终态。
type ReplyLedgerStore interface {
	// ClaimMessagesForReply 在单事务内原子领取一批入站消息的回复处理权。
	ClaimMessagesForReply(ctx context.Context, cookieID, chatID, itemID, senderID, source, batchKey string, messages []db.ReplyLedgerMessage, nowUnix, staleProcessingBeforeUnix int64) ([]string, bool, error)
	// MarkBatchSending 在调用平台发送前将本批账本推进为 sending。
	MarkBatchSending(ctx context.Context, cookieID, batchKey string, nowUnix int64) error
	// MarkBatchStatus 将本批账本收口为 sent / skipped / superseded / failed / uncertain / needs_review。
	MarkBatchStatus(ctx context.Context, cookieID, batchKey, status, errorKind string, nowUnix int64) error
	// HasNewerMessageInSession 判断指定会话在给定毫秒时间戳之后是否存在更新的指定方向消息。
	HasNewerMessageInSession(ctx context.Context, cookieID, chatID, direction string, afterSentAtMs int64, excludeKeys []string) (bool, error)
}

// replyLedgerContext 保存单次 HandleWithSource 周期内的账本批次元数据。
type replyLedgerContext struct {
	// source 记录本次触发来源（ws 或 backfill）。
	source string
	// batchKey 是本批入站消息在账本中的共享批次键。
	batchKey string
	// messageKeys 保存本批实际领取到的消息幂等键列表。
	messageKeys []string
	// maxSentAtMs 保存本批消息中的最大发送毫秒时间戳，供锁内复核更新消息。
	maxSentAtMs int64
}

// active 判断当前执行是否启用了账本批次追踪。
func (c replyLedgerContext) active() bool {
	return strings.TrimSpace(c.batchKey) != "" && len(c.messageKeys) > 0
}

// ledgerMessagesFromChatMessage 提取单条或聚合消息中的稳定消息键列表与最大时间戳。
// 严禁回退到消息正文生成键，缺失稳定消息 ID 时返回空切片以交给调用方保守跳过账本。
func ledgerMessagesFromChatMessage(m ChatMessage) ([]db.ReplyLedgerMessage, int64) {
	// entries 收集本轮投递涉及的唯一稳定消息键。
	entries := make([]db.ReplyLedgerMessage, 0, max(1, len(m.Parts)))
	// seen 防止聚合切片内出现重复消息 ID。
	seen := make(map[string]struct{}, max(1, len(m.Parts)))
	// maxSentAt 记录本批消息的最大平台或观测时间戳（毫秒）。
	maxSentAt := m.ObservedAt
	// addEntry 过滤空白与重复键并更新最大时间戳。
	addEntry := func(messageID string, sentAtMs int64) {
		// key 去除首尾空白。
		key := strings.TrimSpace(messageID)
		if key == "" {
			return
		}
		// duplicated 表示该消息键已在当前批次去重集合中。
		if _, duplicated := seen[key]; duplicated {
			return
		}
		seen[key] = struct{}{}
		if sentAtMs > maxSentAt {
			maxSentAt = sentAtMs
		}
		entries = append(entries, db.ReplyLedgerMessage{MessageKey: key, SentAtMs: sentAtMs})
	}
	if len(m.Parts) > 0 {
		// part 是聚合窗口内的单条买家消息明细。
		for _, part := range m.Parts {
			addEntry(part.MessageID, part.ObservedAt)
		}
	}
	if len(entries) == 0 {
		addEntry(m.MessageID, m.ObservedAt)
	}
	return entries, maxSentAt
}

// buildReplyBatchKey 基于来源、会话与排序后的消息键生成确定性批次标识，不包含正文或凭据。
func buildReplyBatchKey(source, chatID string, messages []db.ReplyLedgerMessage) string {
	// keys 保存排序后的稳定消息键。
	keys := make([]string, 0, len(messages))
	// msg 是待提取键的账本消息项。
	for _, msg := range messages {
		// trimmed 去除首尾空白。
		trimmed := strings.TrimSpace(msg.MessageKey)
		if trimmed != "" {
			keys = append(keys, trimmed)
		}
	}
	sort.Strings(keys)
	// hasher 计算短摘要以保持数据库列宽可控且不含业务明文。
	hasher := sha256.New()
	hasher.Write([]byte(strings.TrimSpace(source)))
	hasher.Write([]byte("|"))
	hasher.Write([]byte(strings.TrimSpace(chatID)))
	hasher.Write([]byte("|"))
	hasher.Write([]byte(strings.Join(keys, ",")))
	// digest 保存完整哈希字节。
	digest := hasher.Sum(nil)
	return "rb_" + hex.EncodeToString(digest[:12])
}

// claimLedgerBatch 在真正生成或发送回复前尝试原子领取账本处理权。
// 未装配账本或缺乏会话/消息 ID 时返回空上下文并放行以兼容既有测试路径。
func (r *ReplyService) claimLedgerBatch(ctx context.Context, m ChatMessage, source string) (replyLedgerContext, bool, error) {
	if r.replyLedger == nil || strings.TrimSpace(m.ChatID) == "" {
		return replyLedgerContext{source: source}, true, nil
	}
	// normalizedSource 规整触发来源默认值。
	normalizedSource := strings.TrimSpace(source)
	if normalizedSource == "" {
		normalizedSource = ReplySourceWS
	}
	// entries 与 maxSentAt 提取本轮消息稳定标识。
	entries, maxSentAt := ledgerMessagesFromChatMessage(m)
	if len(entries) == 0 {
		return replyLedgerContext{source: normalizedSource}, true, nil
	}
	// batchKey 是本轮尝试的唯一批次键。
	batchKey := buildReplyBatchKey(normalizedSource, m.ChatID, entries)
	// nowUnix 与 staleBefore 控制领取时间与超时 processing 重领边界。
	// nowUnix 是当前 UTC Unix 秒时间戳。
	nowUnix := time.Now().UTC().Unix()
	// staleBefore 是允许崩溃恢复重领的过期 processing 截止时间（Unix 秒）。
	staleBefore := nowUnix - int64(replyLedgerStaleProcessingWindow/time.Second)
	// claimedKeys、claimed、claimErr 执行单事务原子领取。
	claimedKeys, claimed, claimErr := r.replyLedger.ClaimMessagesForReply(
		ctx, r.cookieID, m.ChatID, m.ItemID, m.SenderUserID, normalizedSource, batchKey, entries, nowUnix, staleBefore,
	)
	if claimErr != nil {
		return replyLedgerContext{source: normalizedSource}, false, claimErr
	}
	if !claimed {
		r.logger.DebugContext(ctx, "回复账本已存在处理中、终态或不确定记录，跳过本次触发", "chat_id", m.ChatID, "source", normalizedSource, "message_count", len(entries))
		return replyLedgerContext{source: normalizedSource}, false, nil
	}
	return replyLedgerContext{
		source:      normalizedSource,
		batchKey:    batchKey,
		messageKeys: claimedKeys,
		maxSentAtMs: maxSentAt,
	}, true, nil
}

// markLedgerBatchSending 在真正调用外部发送端口前将账本状态推进为 sending。
func (r *ReplyService) markLedgerBatchSending(ctx context.Context, ledger replyLedgerContext) error {
	if r.replyLedger == nil || !ledger.active() {
		return nil
	}
	// writeCtx 与 cancel 保证状态写入不因上游瞬时取消而遗留不一致。
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), replyLedgerCloseTimeout)
	defer cancel()
	return r.replyLedger.MarkBatchSending(writeCtx, r.cookieID, ledger.batchKey, time.Now().UTC().Unix())
}

// finishLedgerBatch 将当前批次收口为目标终态，写入失败只记录脱敏告警而不覆盖主流程结果。
func (r *ReplyService) finishLedgerBatch(ctx context.Context, ledger replyLedgerContext, status, errorKind string) {
	if r.replyLedger == nil || !ledger.active() {
		return
	}
	// writeCtx 与 cancel 保证即便请求上下文已取消，也能尝试完成终态收口。
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), replyLedgerCloseTimeout)
	defer cancel()
	// markErr 保存账本终态写入错误。
	if markErr := r.replyLedger.MarkBatchStatus(writeCtx, r.cookieID, ledger.batchKey, status, errorKind, time.Now().UTC().Unix()); markErr != nil {
		r.logger.WarnContext(writeCtx, "收口回复账本状态失败", "chat_id", r.cookieID, "status", status, "err", markErr)
	}
}

// verifyBeforeReplySend 在投递端的会话锁内执行发送前四重复核：
// 1. 会话仍处于自动回复模式（未人工接管）；
// 2. 无更新的己方回复（防止抢在手机 App 人工回复后插话）；
// 3. 无更新的买家追问（防止过期批次先到后回错顺序）；
// 4. 补偿来源下当前 WebSocket 连接仍有效。
func (r *ReplyService) verifyBeforeReplySend(ctx context.Context, m ChatMessage, ledger replyLedgerContext) error {
	if r.store != nil && r.store.Chats != nil && strings.TrimSpace(m.ChatID) != "" {
		// allowed 与 verifyErr 读取会话当前人工接管开关。
		allowed, verifyErr := r.store.Chats.IsAutoReplyAllowed(ctx, r.cookieID, m.ChatID)
		if verifyErr != nil {
			return verifyErr
		}
		if !allowed {
			return errReplyGateClosed
		}
	}
	if ledger.source == ReplySourceBackfill && r.connReady != nil && !r.connReady() {
		return errReplyConnUnavailable
	}
	if r.replyLedger != nil && ledger.active() && ledger.maxSentAtMs > 0 {
		// hasOutgoing 与 outErr 检查本批之后是否已有更新的己方回复。
		hasOutgoing, outErr := r.replyLedger.HasNewerMessageInSession(ctx, r.cookieID, m.ChatID, "outgoing", ledger.maxSentAtMs, ledger.messageKeys)
		if outErr != nil {
			return outErr
		}
		if hasOutgoing {
			return errReplySuperseded
		}
		// hasIncoming 与 inErr 检查本批之后是否已有更新的买家消息。
		hasIncoming, inErr := r.replyLedger.HasNewerMessageInSession(ctx, r.cookieID, m.ChatID, "incoming", ledger.maxSentAtMs, ledger.messageKeys)
		if inErr != nil {
			return inErr
		}
		if hasIncoming {
			return errReplySuperseded
		}
	}
	return nil
}

// classifyLedgerErrorKind 将发送错误归类为不含明文或凭据的短状态码。
func classifyLedgerErrorKind(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, errReplyGateClosed) {
		return "manual_takeover"
	}
	if errors.Is(err, errReplySuperseded) {
		return "superseded"
	}
	if errors.Is(err, errReplyConnUnavailable) {
		return "conn_unavailable"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return "send_failed"
}
