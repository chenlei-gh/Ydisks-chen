package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/protocol"
)

// 买家侧 AI 采购助手哨兵错误与内存标记窗口常量。
var (
	// ErrReplyRiskBlocked 表示回复在平台发送阶段被风控或明确拒绝，采购助手必须停止跟进并等待人工核查。
	ErrReplyRiskBlocked = errors.New("回复触发平台风控或明确拒绝")
	// errBuyerAssistantStale 表示在会话发送锁内复核时发现配置已暂停、被接管或代数已变，丢弃过期回复。
	errBuyerAssistantStale = errors.New("采购助手状态已变更，丢弃过期回复")
	// errBuyerAssistantAIConfigMissing 表示全局模型 API Key 未配置，无法调用采购助手模型。
	errBuyerAssistantAIConfigMissing = errors.New("未配置 AI API Key")
)

// buyerAssistantRecentAIWindow 是识别本进程 AI 回显的内存时间窗口；窗口外的同文本视为人工发送。
const buyerAssistantRecentAIWindow = 60 * time.Second

// BuyerAssistantHandler 是消息分发器调用的买家侧 AI 采购助手入口，与卖家 ReplyService 完全隔离。
type BuyerAssistantHandler interface {
	// HandleIncoming 处理一条已落库的入站消息；ctx 为账号生命周期上下文，m 为聚合后的入站消息，返回错误仅供日志分类。
	HandleIncoming(ctx context.Context, m ChatMessage) error
	// HandleExternalOutgoing 观察账号自身出站回显；ctx 为账号生命周期上下文，m 为出站摘要，匹配本进程 AI 已发文本时不暂停。
	HandleExternalOutgoing(ctx context.Context, m OutgoingChatMessage)
}

// BuyerAssistantNotifier 发送采购助手暂停、转人工或完成通知；调用方保证标题、正文和幂等键均不含预算数字。
type BuyerAssistantNotifier interface {
	// NotifyBuyerAssistant 投递一条采购助手事件；accountID 为账号标识，kind 为事件分类，title/body 为已脱敏文案，idempotencyKey 为去重键。
	NotifyBuyerAssistant(ctx context.Context, accountID, kind, title, body, idempotencyKey string)
}

// BuyerAssistantDelivery 定义采购助手通过聊天应用会话锁发送核验后纯文字的能力。
type BuyerAssistantDelivery interface {
	// SendVerifiedText 在会话操作锁内先执行 verify 再发送 message.Text；返回平台确认、未知结果标记及发送错误。
	SendVerifiedText(ctx context.Context, message ReplyMessage, verify func(context.Context) error) (ReplySendResult, error)
}

// buyerAssistantSentMark 记录一条已由本进程发出的 AI 文本摘要，用于在回显到达时一次性消费。
type buyerAssistantSentMark struct {
	// text 是去除首尾空白后的已发文本，仅存内存、不持久化。
	text string
	// sentAt 是本进程登记该文本的本地时间，用于窗口过期清理。
	sentAt time.Time
}

// noopBuyerAssistantNotifier 在未装配通知器时提供安全的空实现。
type noopBuyerAssistantNotifier struct{}

// NotifyBuyerAssistant 空实现满足 BuyerAssistantNotifier 接口，不产生外部副作用。
func (noopBuyerAssistantNotifier) NotifyBuyerAssistant(context.Context, string, string, string, string, string) {
}

// BuyerAssistant 是独立买家侧 AI 采购助手：独立 Prompt、独立持久化记忆、独立状态机与预算本地安全阀。
// 仅当会话角色为 buyer 且存在 active 未过期配置时才推进；预算分值绝不进入模型 Prompt、日志或通知。
type BuyerAssistant struct {
	// cookieID 是当前运行时账号标识，所有数据库查询均按该账号隔离。
	cookieID string
	// store 提供采购助手配置、会话身份、消息历史与全局模型设置读取。
	store *db.Store
	// currentCookie 返回当前账号 Cookie 快照，仅用于提取自身 unb 识别对端身份。
	currentCookie func() string
	// delivery 提供在会话发送锁内先复核再发送的窄发送端口。
	delivery BuyerAssistantDelivery
	// notifier 发送脱敏后的状态变更通知；nil 时替换为空实现。
	notifier BuyerAssistantNotifier
	// logger 记录不含预算数字、消息正文或错误原文的分类日志。
	logger *slog.Logger
	// nowFunc 返回当前本地时间，测试可注入固定时钟。
	nowFunc func() time.Time
	// mu 只保护 recentAI 内存表；持锁期间绝不执行数据库、网络、通知或发送 I/O。
	mu sync.Mutex
	// recentAI 按 cookieID 与会话键保存近 60 秒内本进程发出的 AI 文本，供回显一次性匹配。
	recentAI map[string][]buyerAssistantSentMark
}

// 编译期断言 BuyerAssistant 实现消息分发器所需的采购助手入口接口。
var _ BuyerAssistantHandler = (*BuyerAssistant)(nil)

// NewBuyerAssistant 构造独立买家侧采购助手；logger 与 notifier 为空时使用安全默认值。
// cookieID 为所属账号，store 为持久化入口，currentCookie 为当前 Cookie 读取函数，delivery 为核验发送端口，notifier 为脱敏通知端口。
func NewBuyerAssistant(cookieID string, store *db.Store, currentCookie func() string, delivery BuyerAssistantDelivery, notifier BuyerAssistantNotifier, logger *slog.Logger) *BuyerAssistant {
	if logger == nil {
		logger = slog.Default()
	}
	if notifier == nil {
		notifier = noopBuyerAssistantNotifier{}
	}
	if currentCookie == nil {
		currentCookie = func() string { return "" }
	}
	return &BuyerAssistant{
		cookieID:      strings.TrimSpace(cookieID),
		store:         store,
		currentCookie: currentCookie,
		delivery:      delivery,
		notifier:      notifier,
		logger:        logger.With("subsys", "buyer_assistant", "account", strings.TrimSpace(cookieID)),
		nowFunc:       time.Now,
		recentAI:      make(map[string][]buyerAssistantSentMark),
	}
}

// HandleIncoming 处理一条入站消息：校验买家角色与 active 状态、认领入站幂等键、最小间隔节流、调用模型并执行安全阀与核验发送。
// ctx 为账号生命周期上下文；m 为已完成本地落库的入站聚合消息。任何不满足开启条件或外部错误均转化为暂停/跳过，不阻断分发器。
func (b *BuyerAssistant) HandleIncoming(ctx context.Context, m ChatMessage) error {
	if b == nil || b.store == nil || b.store.BuyerAssistant == nil || b.delivery == nil {
		return nil
	}
	// chatID 是去除协议后缀的目标会话标识；为空时无法定位采购配置。
	chatID := normalizeBuyerID(m.ChatID)
	if chatID == "" {
		return nil
	}
	// sessionCtx 和 ctxErr 读取会话角色事实；非买家会话或缺会话记录一律跳过。
	sessionCtx, ctxErr := b.store.BuyerAssistant.SessionContext(ctx, b.cookieID, chatID)
	if ctxErr != nil {
		if !errors.Is(ctxErr, db.ErrNotFound) {
			b.logger.Warn("读取采购助手会话角色失败", "chat_id", chatID)
		}
		return nil
	}
	if sessionCtx.AccountRole != "buyer" {
		return nil
	}
	// cfg 和 cfgErr 读取当前会话的采购助手配置。
	cfg, cfgErr := b.store.BuyerAssistant.Get(ctx, b.cookieID, chatID)
	if cfgErr != nil {
		if !errors.Is(cfgErr, db.ErrNotFound) {
			b.loggerWarnSafe("读取采购助手配置失败", "chat_id", chatID)
		}
		return nil
	}
	if cfg.Status != db.BuyerAssistantStatusActive {
		return nil
	}
	// now 是本轮决策的统一时间基准，避免多次取时钟造成过期边界抖动。
	now := b.nowFunc()
	if cfg.ExpiresAtUnix <= now.Unix() {
		b.pauseAndNotify(ctx, chatID, "expired", "采购跟进已超过有效期，已暂停", "采购助手跟进有效期已结束", cfg)
		return nil
	}
	// peerID 为解析出的对端卖家标识；拿不到时暂停并通知，绝不向空接收人发送。
	peerID := b.resolveBuyerPeerID(m, cfg, sessionCtx)
	if peerID == "" {
		b.pauseAndNotify(ctx, chatID, "peer_missing", "未能确认卖家用户标识，已暂停采购助手", "未能确认会话对端卖家标识，请人工核对后处理", cfg)
		return nil
	}
	if cfg.UsedRounds >= cfg.MaxRounds {
		b.finishAndNotify(ctx, chatID, db.BuyerAssistantStatusCompleted, "max_rounds_reached", "已用完本轮跟进配额", "已达到最大自动跟进轮次，本轮采购跟进完成", cfg)
		return nil
	}
	// inboundKey 是当前聚合入站的稳定幂等键，用于阻止平台重投或重连补发触发重复回复。
	inboundKey := buyerAssistantInboundKey(chatID, m)
	// claimed 原子登记本轮入站键并复核 active、代数、有效期与轮次配额。
	claimed, claimErr := b.store.BuyerAssistant.ClaimBuyerAssistantInbound(ctx, b.cookieID, chatID, inboundKey, cfg.Generation, now.Unix())
	if claimErr != nil {
		b.logger.Warn("认领采购助手入站消息失败", "chat_id", chatID)
		return nil
	}
	if !claimed {
		return nil
	}
	// generation 固定本轮认领时的配置代数，模型返回和发送前均按该代数复核。
	generation := cfg.Generation
	if !b.waitBuyerAssistantInterval(ctx, chatID, cfg, generation) {
		return nil
	}
	// decision 和 decideErr 保存模型结构化决策；失败按具体类型映射暂停原因。
	decision, decideErr := b.requestBuyerAssistantCompletion(ctx, m, cfg, sessionCtx)
	if decideErr != nil {
		if ctx.Err() != nil {
			return nil
		}
		b.handleDecisionError(ctx, chatID, decideErr, cfg)
		return nil
	}
	return b.applyBuyerAssistantDecision(ctx, chatID, peerID, inboundKey, generation, cfg, decision, now)
}

// applyBuyerAssistantDecision 清洗模型输出中的预算数字，按 action 分支执行记忆更新、人工接管、终止或核验发送。
func (b *BuyerAssistant) applyBuyerAssistantDecision(ctx context.Context, chatID, peerID, inboundKey string, generation int64, cfg db.BuyerAssistantSession, decision buyerAssistantDecision, now time.Time) error {
	// facts 先逐条清除预算数值再合并，防止确认事实在下一轮拼回 Prompt 时泄露预算。
	facts := make([]string, 0, len(decision.ConfirmedFacts))
	// fact 是模型本轮返回的一条待脱敏确认事实。
	for _, fact := range decision.ConfirmedFacts {
		// safeFact 是去除预算数字后的单条事实文本。
		safeFact := redactBuyerAssistantBudget(fact, cfg.BudgetCents)
		if strings.TrimSpace(safeFact) != "" {
			facts = append(facts, safeFact)
		}
	}
	// mergedFacts 是合并既有记忆后的去重事实列表。
	mergedFacts := db.MergeBuyerAssistantFacts(cfg.ConfirmedFactsJSON, facts)
	// safeSummary 是去除预算数字和首尾空白后的摘要，供暂停说明与后续 Prompt 使用。
	safeSummary := strings.TrimSpace(redactBuyerAssistantBudget(decision.Summary, cfg.BudgetCents))
	if safeSummary == "" {
		safeSummary = "已记录本轮沟通进展"
	}
	// text 是模型拟回复正文；handoff/stop/wait 分支均不会发送该文本。
	text := strings.TrimSpace(decision.ReplyText)
	switch {
	case decision.Action == "handoff" || decision.NeedsHuman:
		b.pauseAndNotifyWithSummary(ctx, chatID, "needs_human", safeSummary, "采购助手判断需要人工介入，已暂停跟进", "需要人工拍板的跟进进展："+safeSummary, cfg)
		return nil
	case decision.Action == "stop":
		b.finishAndNotify(ctx, chatID, db.BuyerAssistantStatusStopped, "ai_stop", safeSummary, "采购助手已按跟进判断终止本轮采购："+safeSummary, cfg)
		return nil
	case decision.Action == "wait" || (text == "" && decision.Action != "completed"):
		// updateErr 仅在代数仍一致且 active 时写入记忆，不增加已用发送轮次。
		if updateErr := b.store.BuyerAssistant.UpdateBuyerAssistantFacts(ctx, b.cookieID, chatID, generation, mergedFacts, decision.QuotedPriceCents, safeSummary, inboundKey, now.Unix()); updateErr != nil {
			b.logger.Warn("保存采购助手事实记忆失败", "chat_id", chatID)
		}
		return nil
	case decision.Action == "completed" && text == "":
		b.finishAndNotify(ctx, chatID, db.BuyerAssistantStatusCompleted, "ai_completed", safeSummary, "采购目标已达成，本轮跟进完成："+safeSummary, cfg)
		return nil
	}
	// reasonCode 是本地安全阀拦截原因；非空时绝不发送模型文本，也不登记 recentAI 回显标记。
	if reasonCode := checkBuyerAssistantSafety(cfg, text, decision); reasonCode != "" {
		b.pauseAndNotifyWithSummary(ctx, chatID, reasonCode, safeSummary, "采购助手回复触发本地安全阀，已暂停并交由人工处理", "安全阀分类："+reasonCode+"，建议前往会话人工处理。", cfg)
		return nil
	}
	return b.sendAndRecord(ctx, chatID, peerID, inboundKey, generation, cfg, decision, mergedFacts, safeSummary, text, now)
}

// sendAndRecord 通过聊天应用会话锁发送核验文本，并按平台确认结果更新轮次、处理风控或保留不确定状态。
func (b *BuyerAssistant) sendAndRecord(ctx context.Context, chatID, peerID, inboundKey string, generation int64, cfg db.BuyerAssistantSession, decision buyerAssistantDecision, facts []string, summary, text string, now time.Time) error {
	// verifyFn 在会话发送锁内复核配置仍为同代 active；通过后在锁内登记 recentAI，确保与人工暂停互斥。
	verifyFn := func(vctx context.Context) error {
		// ok 和 verifyErr 保存锁内数据库复核结果。
		ok, verifyErr := b.store.BuyerAssistant.VerifyBuyerAssistantActive(vctx, b.cookieID, chatID, generation, b.nowFunc().Unix())
		if verifyErr != nil || !ok {
			return errBuyerAssistantStale
		}
		b.addRecentAI(chatID, text, b.nowFunc())
		return nil
	}
	// result 和 sendErr 保存平台投递结果及本地状态收口错误。
	result, sendErr := b.delivery.SendVerifiedText(ctx, ReplyMessage{AccountID: b.cookieID, ChatID: chatID, ToUserID: peerID, Text: text}, verifyFn)
	switch {
	case errors.Is(sendErr, errBuyerAssistantStale):
		// 状态在发送前已变更：平台未发出任何内容，清理刚登记或尚未登记的标记后直接丢弃。
		b.removeRecentAI(chatID, text)
		return nil
	case result.Uncertain || (sendErr == nil && !result.TextSent) || (result.TextSent && sendErr != nil):
		// 平台动作可能已发生：保留 recentAI 让随后的自身回显正常消费，避免把采购助手误判为人工接管。
		b.pauseAndNotify(ctx, chatID, "send_uncertain", "消息发送结果不确定，已暂停采购助手", "系统无法确认消息是否已到达平台，已暂停自动回复避免重复发送，请人工核对", cfg)
		return nil
	case errors.Is(sendErr, ErrReplyRiskBlocked):
		b.removeRecentAI(chatID, text)
		b.pauseAndNotify(ctx, chatID, "risk_blocked", "回复触发平台风控或明确拒绝，已暂停跟进", "平台拒绝了本次消息发送，已暂停买家侧采购助手，请稍后人工处理", cfg)
		return nil
	case sendErr != nil:
		b.removeRecentAI(chatID, text)
		b.pauseAndNotify(ctx, chatID, "send_failed", "消息未能发送成功，已暂停采购助手", "消息发送失败，已暂停自动回复等待人工检查会话状态", cfg)
		return nil
	}
	// remaining 表示本次计数后是否仍有剩余自动轮次；completeAfterSend 优先收口为已完成。
	completeAfterSend := decision.Action == "completed"
	// remaining, recordErr 原子递增已用轮次并持久化合并后的记忆。
	remaining, recordErr := b.store.BuyerAssistant.RecordBuyerAssistantSent(ctx, b.cookieID, chatID, generation, facts, decision.QuotedPriceCents, b.nowFunc().UnixMilli(), summary, inboundKey, b.nowFunc().Unix())
	if recordErr != nil {
		b.logger.Warn("记录采购助手已发送轮次失败", "chat_id", chatID)
	}
	// latest 和 latestErr 重读最新状态，仅在仍 active 时推进终态，避免覆盖用户在发送后立刻做出的暂停。
	latest, latestErr := b.store.BuyerAssistant.Get(ctx, b.cookieID, chatID)
	if latestErr != nil || latest.Status != db.BuyerAssistantStatusActive {
		return nil
	}
	if completeAfterSend {
		b.finishAndNotify(ctx, chatID, db.BuyerAssistantStatusCompleted, "ai_completed", summary, "最后一条跟进消息已发送，采购目标已完成："+summary, cfg)
	} else if !remaining && latest.UsedRounds >= latest.MaxRounds {
		b.finishAndNotify(ctx, chatID, db.BuyerAssistantStatusCompleted, "max_rounds_reached", summary, "已完成最后一轮自动跟进，达到轮次上限："+summary, cfg)
	}
	return nil
}

// HandleExternalOutgoing 处理账号自身 WebSocket 回显：仅在配置仍处于 active 时判断是消费 recentAI 还是人工接管。
// ctx 为账号生命周期上下文；m 为已去协议后缀会话号的自身出站消息摘要。
func (b *BuyerAssistant) HandleExternalOutgoing(ctx context.Context, m OutgoingChatMessage) {
	if b == nil || b.store == nil || b.store.BuyerAssistant == nil {
		return
	}
	// chatID 是归一化后的会话标识。
	chatID := normalizeBuyerID(m.ChatID)
	if chatID == "" {
		return
	}
	// cfg 和 cfgErr 先读取当前配置；非 active 状态（含 send_uncertain、风控暂停等）绝不改写为 manual_takeover。
	cfg, cfgErr := b.store.BuyerAssistant.Get(ctx, b.cookieID, chatID)
	if cfgErr != nil || cfg.Status != db.BuyerAssistantStatusActive {
		return
	}
	// msgType 为空时兼容历史纯文本回显。
	msgType := strings.TrimSpace(m.MessageType)
	if msgType == "" {
		msgType = "text"
	}
	if msgType != "text" {
		b.pauseExternalOutgoingManual(ctx, chatID, cfg)
		return
	}
	// text 优先取 Text，空时回退非敏感展示正文 Content。
	text := m.Text
	if strings.TrimSpace(text) == "" {
		text = m.Content
	}
	if b.consumeRecentAI(chatID, text, b.nowFunc()) {
		return
	}
	b.pauseExternalOutgoingManual(ctx, chatID, cfg)
}

// pauseExternalOutgoingManual 在确认外部发送并非本进程 AI 回显后执行人工接管暂停，并仅在首次变更时通知。
func (b *BuyerAssistant) pauseExternalOutgoingManual(ctx context.Context, chatID string, cfg db.BuyerAssistantSession) {
	// changed 和 err 保存 manual_takeover 暂停写入结果；并发重复回显不会重复通知。
	changed, err := b.store.BuyerAssistant.PauseBuyerAssistantManual(ctx, b.cookieID, chatID, "manual_takeover", b.nowFunc().Unix())
	if err != nil {
		b.logger.Warn("保存采购助手人工接管暂停失败", "chat_id", chatID)
		return
	}
	if changed {
		b.notify(ctx, "manual_takeover", "采购助手已切换为人工接管", "检测到会话中有本进程外的出站消息，已自动暂停采购助手", chatID, "manual:"+cfg.LastInboundKey+":"+timeKey(b.nowFunc()))
	}
}

// waitBuyerAssistantInterval 按最小发送间隔执行可取消等待，醒来后复核配置代数与 active 状态。
func (b *BuyerAssistant) waitBuyerAssistantInterval(ctx context.Context, chatID string, cfg db.BuyerAssistantSession, generation int64) bool {
	if cfg.MinIntervalMS <= 0 || cfg.LastReplyAtMS <= 0 {
		return ctx.Err() == nil
	}
	// waitMS 是距离上一次成功回复尚需等待的毫秒数；非正数表示无需节流。
	waitMS := int64(cfg.MinIntervalMS) - (b.nowFunc().UnixMilli() - cfg.LastReplyAtMS)
	if waitMS > 0 {
		// timer 为本次节流定时器，函数返回前必须 Stop 释放。
		timer := time.NewTimer(time.Duration(waitMS) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
		}
	}
	// latest 复核节流期间没有发生人工接管、停止或重新保存。
	latest, err := b.store.BuyerAssistant.Get(ctx, b.cookieID, chatID)
	return err == nil && latest.Status == db.BuyerAssistantStatusActive && latest.Generation == generation && latest.ExpiresAtUnix > b.nowFunc().Unix()
}

// handleDecisionError 把模型调用错误映射为固定暂停原因并发送脱敏通知，绝不把底层错误原文写入日志或通知。
func (b *BuyerAssistant) handleDecisionError(ctx context.Context, chatID string, decideErr error, cfg db.BuyerAssistantSession) {
	switch {
	case errors.Is(decideErr, errBuyerAssistantAIConfigMissing):
		b.pauseAndNotify(ctx, chatID, "ai_config_missing", "未配置 AI 模型 API Key，采购助手已暂停", "请先在系统设置中配置 AI 模型服务后再恢复采购助手", cfg)
	case errors.Is(decideErr, errAIBudgetExceeded):
		b.pauseAndNotify(ctx, chatID, "ai_budget", "AI 调用预算已达上限，采购助手已暂停", "模型调用触达账号预算上限，本次不再重试，请人工决定是否继续跟进", cfg)
	default:
		b.logger.Warn("采购助手模型决策失败", "chat_id", chatID)
		b.pauseAndNotify(ctx, chatID, "ai_error", "AI 采购助手模型调用异常，已暂停跟进", "模型服务暂不可用或返回格式不符合要求，已自动暂停并等待人工处理", cfg)
	}
}

// resolveBuyerPeerID 按优先级解析对端卖家 ID，并排除空值与当前账号自身平台 unb。
func (b *BuyerAssistant) resolveBuyerPeerID(m ChatMessage, cfg db.BuyerAssistantSession, sessionCtx db.BuyerAssistantSessionContext) string {
	// selfIDs 收集本账号已知的平台用户 ID，防止误把消息发给自己。
	selfIDs := map[string]bool{}
	// cookieRaw 优先取运行时最新 Cookie，空时回退入站携带的 Cookie 快照。
	cookieRaw := b.currentCookie()
	if strings.TrimSpace(cookieRaw) == "" {
		cookieRaw = m.CookieStr
	}
	// unb 是从 Cookie 快照解析出的自身平台用户 ID，非空时加入自身排除集合。
	if unb := normalizeBuyerID(protocol.TransCookies(cookieRaw)["unb"]); unb != "" {
		selfIDs[unb] = true
	}
	// candidates 按会话绑定对端、会话卖家列、采购配置对端、入站发送者顺序排列。
	candidates := []string{sessionCtx.PeerUserID, sessionCtx.SellerUserID, cfg.PeerUserID, m.SenderUserID}
	// candidate 是当前待校验的对端候选标识。
	for _, candidate := range candidates {
		// normalized 是去除空白与 @goofish 后缀后的候选对端标识。
		normalized := normalizeBuyerID(candidate)
		if normalized != "" && !selfIDs[normalized] {
			return normalized
		}
	}
	return ""
}

// pauseAndNotify 以默认跟进摘要写入暂停状态，且仅在本次实际改变状态时发送去重通知。
func (b *BuyerAssistant) pauseAndNotify(ctx context.Context, chatID, reason, title, body string, cfg db.BuyerAssistantSession) {
	b.pauseAndNotifyWithSummary(ctx, chatID, reason, cfg.Summary, title, body, cfg)
}

// pauseAndNotifyWithSummary 写入带指定摘要的非终态暂停并发送幂等通知；已完成或已停止状态不会被覆盖。
// 注意 last_inbound_key 传空以保留 ClaimBuyerAssistantInbound 已写入的最新入站键，绝不回退为旧 cfg.LastInboundKey。
func (b *BuyerAssistant) pauseAndNotifyWithSummary(ctx context.Context, chatID, reason, summary, title, body string, _ db.BuyerAssistantSession) {
	// changed 和 err 保存暂停状态写入结果；通知只在状态真实变更时发出，避免重复刷告警。
	changed, err := b.store.BuyerAssistant.PauseBuyerAssistantState(ctx, b.cookieID, chatID, reason, summary, "", b.nowFunc().Unix())
	if err != nil {
		b.logger.Warn("保存采购助手暂停状态失败", "chat_id", chatID)
		return
	}
	if changed {
		b.notify(ctx, reason, title, body, chatID, reason+":"+timeKey(b.nowFunc()))
	}
}

// finishAndNotify 把配置推进到指定终态（completed 或 stopped）并在首次变更时发送通知；last_inbound_key 传空保留已认领键。
func (b *BuyerAssistant) finishAndNotify(ctx context.Context, chatID, status, reason, persistSummary, body string, _ db.BuyerAssistantSession) {
	// title 按终态类型选择固定文案，不拼接模型原文或预算数字。
	title := "采购助手跟进已完成"
	if status == db.BuyerAssistantStatusStopped {
		title = "采购助手跟进已终止"
	}
	// changed 和 err 保存终态写入结果；终态不递增 generation，依靠 status 拦截后续入站。
	changed, err := b.store.BuyerAssistant.FinishBuyerAssistant(ctx, b.cookieID, chatID, status, reason, persistSummary, "", b.nowFunc().Unix())
	if err != nil {
		b.logger.Warn("保存采购助手终态失败", "chat_id", chatID)
		return
	}
	if changed {
		// kind 是终态通知分类码：完成为 completed，终止为 stopped。
		kind := "completed"
		if status == db.BuyerAssistantStatusStopped {
			kind = "stopped"
		}
		b.notify(ctx, kind, title, body, chatID, status+":"+reason+":"+timeKey(b.nowFunc()))
	}
}

// notify 统一封装脱敏通知投递；幂等键只对安全元数据做哈希，绝不包含预算数字或消息正文。
func (b *BuyerAssistant) notify(ctx context.Context, kind, title, body, chatID, suffix string) {
	// digest 输入只包含固定分类、会话哈希和状态变化时间桶，不包含预算或对话原文。
	sum := sha256.Sum256([]byte(kind + "\x00" + chatID + "\x00" + suffix))
	// idempotencyKey 会进入 outbox 与运行日志，因此严格限制为纯哈希字符串。
	idempotencyKey := "ba:" + kind + ":" + hex.EncodeToString(sum[:12])
	// safeCtx 在账号停止取消时仍给 outbox 本地入队保留短暂窗口。
	safeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	b.notifier.NotifyBuyerAssistant(safeCtx, b.cookieID, kind, title, body, idempotencyKey)
}

// loggerWarnSafe 提供统一的脱敏告警入口，不接收底层 error 对象。
func (b *BuyerAssistant) loggerWarnSafe(message string, args ...any) {
	if b.logger != nil {
		b.logger.Warn(message, args...)
	}
}

// addRecentAI 在 verify 通过后登记本进程即将发送的文本，供随后到达的 WebSocket 自身回显匹配。
func (b *BuyerAssistant) addRecentAI(chatID, text string, now time.Time) {
	// key 以账号和会话联合定位，防止跨会话同文本误消费。
	key := b.cookieID + "\x00" + chatID
	b.mu.Lock()
	defer b.mu.Unlock()
	b.recentAI[key] = append(b.recentAI[key], buyerAssistantSentMark{text: strings.TrimSpace(text), sentAt: now})
}

// removeRecentAI 在确认未发出平台或明确失败时移除匹配文本标记，避免后续人工同文本被误当成 AI 回显。
func (b *BuyerAssistant) removeRecentAI(chatID, text string) {
	// key 与 addRecentAI 保持一致的联合键。
	key := b.cookieID + "\x00" + chatID
	b.mu.Lock()
	defer b.mu.Unlock()
	// list 是清理过期项后的现存标记切片。
	list := b.pruneRecentLocked(key, b.nowFunc())
	// remaining 保存移除目标文本后的标记。
	remaining := make([]buyerAssistantSentMark, 0, len(list))
	// removed 记录是否已移除一条目标文本标记，保证只删最早登记的一条。
	removed := false
	// mark 是遍历到的候选已发文本标记。
	for _, mark := range list {
		if !removed && mark.text == strings.TrimSpace(text) {
			removed = true
			continue
		}
		remaining = append(remaining, mark)
	}
	if len(remaining) == 0 {
		delete(b.recentAI, key)
		return
	}
	b.recentAI[key] = remaining
}

// consumeRecentAI 命中窗口内本进程发送的文本标记时消费一条并返回 true；未命中返回 false。
func (b *BuyerAssistant) consumeRecentAI(chatID, text string, now time.Time) bool {
	// key 与 addRecentAI 使用同一作用域。
	key := b.cookieID + "\x00" + chatID
	b.mu.Lock()
	defer b.mu.Unlock()
	// list 先剔除超过 60 秒窗口的陈旧标记。
	list := b.pruneRecentLocked(key, now)
	// i 是候选标记下标，mark 是当前遍历到的候选已发文本标记。
	for i, mark := range list {
		if mark.text == strings.TrimSpace(text) {
			// 命中后从切片中移除该标记，同一条 AI 消息只消费一次回显。
			b.recentAI[key] = append(list[:i], list[i+1:]...)
			return true
		}
	}
	if len(list) == 0 {
		delete(b.recentAI, key)
	} else {
		b.recentAI[key] = list
	}
	return false
}

// pruneRecentLocked 返回剔除过期标记后的切片；调用方必须持有 b.mu。
func (b *BuyerAssistant) pruneRecentLocked(key string, now time.Time) []buyerAssistantSentMark {
	// list 是当前会话保存的标记列表。
	list := b.recentAI[key]
	// kept 保存仍在窗口内的标记。
	kept := make([]buyerAssistantSentMark, 0, len(list))
	// mark 是当前待检查过期时间的已发文本标记。
	for _, mark := range list {
		if now.Sub(mark.sentAt) <= buyerAssistantRecentAIWindow {
			kept = append(kept, mark)
		}
	}
	return kept
}

// normalizeBuyerID 去除平台标识首尾空白及大小写不敏感的 @goofish 后缀。
func normalizeBuyerID(raw string) string {
	// trimmed 是去除首尾空白后的字符串。
	trimmed := strings.TrimSpace(raw)
	if strings.HasSuffix(strings.ToLower(trimmed), "@goofish") {
		return strings.TrimSpace(trimmed[:len(trimmed)-len("@goofish")])
	}
	return trimmed
}

// buyerAssistantInboundKey 优先取聚合明细最后一个非空消息 ID，其次入站 MessageID，最后按会话+时间+正文哈希兜底。
func buyerAssistantInboundKey(chatID string, m ChatMessage) string {
	// key 保存候选消息唯一标识。
	key := ""
	// part 是聚合明细中的一条原始入站消息片段。
	for _, part := range m.Parts {
		if strings.TrimSpace(part.MessageID) != "" {
			key = strings.TrimSpace(part.MessageID)
		}
	}
	if key == "" {
		key = strings.TrimSpace(m.MessageID)
	}
	if key == "" {
		// sum 是会话号与入站正文的联合哈希，仅在缺失消息 ID 时兜底生成稳定幂等键。
		sum := sha256.Sum256([]byte(chatID + "\x00" + strings.TrimSpace(m.Text)))
		key = "h:" + hex.EncodeToString(sum[:16])
	}
	// runes 限制幂等键长度不超过数据库 VARCHAR(128) 约束。
	runes := []rune(key)
	if len(runes) > 128 {
		runes = runes[:128]
	}
	return string(runes)
}

// timeKey 返回本地时间的 Unix 毫秒十进制字符串，用于同一状态原因的多次独立暂停生成不同通知键。
func timeKey(now time.Time) string {
	return strconv.FormatInt(now.UnixMilli(), 10)
}
