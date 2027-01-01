// reply.go 四级回复引擎：API → 关键词 → AI → 默认回复。
// 实现关键词回复、默认回复和 AI 回复的调度。
//
// Phase 3 实现：关键词（含商品ID优先+变量替换+空回复标记）、默认回复（指定商品优先+reply_once+变量替换）。
// API 回复（调外部 /xianyu/reply 接口）和 AI 回复（OpenAI 兼容）留接口注入。

package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/keywordmatch"
	"xianyu-go/internal/xianyu/ws"
)

// ReplyResult 回复结果。
type ReplyResult struct {
	Text     string // 文本回复（可空）
	ImageURL string // 图片回复（可空）
	// LibraryImageID 是图片库图片主键（0 表示未使用）；与 ImageURL 互斥，发送时由聊天应用读取字节并走统一上传链路。
	LibraryImageID int64
	Source         string // 回复来源：API/关键词/AI/默认
	Skip           bool   // true 表示匹配到空回复，不发送任何内容
	ReplyOnce      bool   // 默认回复与商品首次回复使用，发送状态由 Handle 持久化
	// onceRecords 是 ReplyOnce 回复使用的投递记录仓储；为空时使用账号默认回复记录。
	onceRecords onceRecordStore
	// AutoPriceQuote 是 AI 已明确承诺且通过价格边界校验的可执行报价。
	AutoPriceQuote *AIPriceQuoteProposal
	// aiCommit 仅在平台确认文字发送成功后由投递层调用，落库实际发出的文本并更新会话销售记忆；
	// 未发送、发送失败或结果不确定时绝不调用，避免 AI 把从未发出的承诺当成已发生事实。
	aiCommit func(ctx context.Context, deliveredText string, quote *AIPriceQuoteProposal) error
}

// hasImage 判断回复是否携带图片（URL 或图片库图片），用于一次性投递记录的分段领取。
func (r *ReplyResult) hasImage() bool {
	return r.ImageURL != "" || r.LibraryImageID > 0
}

// onceRecordStore 是“每个会话只投递一次”回复的持久化端口，由账号默认回复和商品首次回复各自实现。
type onceRecordStore interface {
	// ClaimRecord 原子领取投递权；返回的记录携带已成功的分段。
	ClaimRecord(ctx context.Context, cookieID, chatID string, needsText, needsImage bool) (db.DefaultReplyRecord, bool, error)
	// MarkPartSent 标记 text 或 image 分段已被平台确认。
	MarkPartSent(ctx context.Context, cookieID, chatID, part string) error
	// MarkRecordSent 标记完整回复投递完成。
	MarkRecordSent(ctx context.Context, cookieID, chatID string) error
	// MarkRecordFailed 标记确定未送达，允许后续重试。
	MarkRecordFailed(ctx context.Context, cookieID, chatID, message string) error
	// MarkRecordUncertain 隔离结果不确定的投递，禁止自动重发。
	MarkRecordUncertain(ctx context.Context, cookieID, chatID, message string) error
}

// AIPriceQuoteProposal 是等待回复发送成功后绑定到会话的 AI 报价。
type AIPriceQuoteProposal struct {
	// PriceCents 是以分为单位的单件成交报价；订单执行时按已知购买数量折算总价。
	PriceCents int64
}

// aiQuoteValidity 是 AI 报价从成功发送开始允许自动应用到新订单的时长。
const aiQuoteValidity = 30 * time.Minute

// aiReplySource 标记回复来源为 AI；承诺安全阀只扫描该来源，也是报价落库的来源判定。
const aiReplySource = "AI"

// replyRecordPersistTimeout 是发送结果不确定时写入隔离状态或回复历史落库允许使用的最长时间。
const replyRecordPersistTimeout = 5 * time.Second

// errReplyGateClosed 表示 AI 回复在会话发送锁内最终复核时发现人工已接管，需静默取消且不记为发送失败。
var errReplyGateClosed = errors.New("会话已切换人工接管，取消本次 AI 自动回复")

// APIReplier 外部 API 回复（优先级1）。返回 nil 表示无回复。
type APIReplier interface {
	Reply(ctx context.Context, m ChatMessage) (*ReplyResult, error)
}

// AIReplier AI 回复（优先级3）。返回 nil 表示无回复。
type AIReplier interface {
	Reply(ctx context.Context, m ChatMessage) (*ReplyResult, error)
}

// ReplyMessage 是引擎生成并交给聊天应用的一条完整回复消息。
type ReplyMessage struct {
	// AccountID 是回复所属账号标识。
	AccountID string
	// ChatID 是目标聊天会话标识。
	ChatID string
	// ToUserID 是回复接收方的平台用户标识。
	ToUserID string
	// Text 是可选的文字回复。
	Text string
	// ImageURL 是可选的来源图片地址；上传和尺寸处理由聊天应用完成。
	ImageURL string
	// LibraryImageID 是可选的图片库图片主键；与 ImageURL 互斥，读取、上传和尺寸处理由聊天应用完成。
	LibraryImageID int64
}

// ReplySendResult 是聊天应用投递完整回复后的分段确认结果。
type ReplySendResult struct {
	// ImageSent 表示图片已由平台确认接收。
	ImageSent bool
	// TextSent 表示文字已由平台确认接收。
	TextSent bool
	// Uncertain 表示平台动作可能已经发生，调用方不得安全重试。
	Uncertain bool
}

// ReplyDelivery 是回复服务使用的完整消息投递端口。
type ReplyDelivery interface {
	// SendReply 发送完整回复；实现方负责复用消息页面的图片上传和文字发送规则。
	SendReply(ctx context.Context, message ReplyMessage) (ReplySendResult, error)
}

// VerifiedReplyDelivery 是可选的会话锁内复核发送端口：在会话操作锁内先调用 verify 再发送纯文字。
// verify 返回 errReplyGateClosed 时实现方必须不创建本地待发消息、不调用平台发送并原样返回该错误。
type VerifiedReplyDelivery interface {
	// SendVerifiedReply 在会话锁内复核通过后发送 message 的文字部分，返回平台确认结果与发送错误。
	SendVerifiedReply(ctx context.Context, message ReplyMessage, verify func(context.Context) error) (ReplySendResult, error)
}

// SmartSalesGate 由具备智能销售策略的 AI 回复器实现，供 ReplyService 在关键词之前判断本轮是否让 AI 优先。
type SmartSalesGate interface {
	// SmartSalesActive 先用不读密钥的策略列查询短路非 smart_sales 账号，仅命中策略时读取本地 AI 配置做门控判断；不调用模型或平台外部接口。
	SmartSalesActive(ctx context.Context, m ChatMessage) bool
}

// ReplyService 单账号回复服务。
type ReplyService struct {
	cookieID string
	store    *db.Store
	api      APIReplier // 可为 nil
	ai       AIReplier  // 可为 nil
	// delivery 是生产自动回复使用的聊天应用完整消息发送端口。
	delivery ReplyDelivery
	logger   *slog.Logger
	// reversePricer 可选：AI 报价确认发送并落库后的反向改价旁路评估器；为空时不启用反向改价旁路。
	reversePricer AIReversePricer
	// beginTask 由账号生命周期提供，用于登记旁路任务并获取随账号停止取消的运行上下文与完成回调。
	beginTask func() (context.Context, func(), bool)
	// replyLedger 可选：入站消息业务处理持久化账本；为空时保留既有无账本行为以兼容旧测试。
	replyLedger ReplyLedgerStore
	// connReady 可选：返回账号当前 WebSocket 连接是否可用于补偿发送；为空时不拦截。
	connReady func() bool
}

// NewReplyService 构造。
func NewReplyService(cookieID string, store *db.Store, delivery ReplyDelivery,
	api APIReplier, ai AIReplier, logger *slog.Logger) *ReplyService {
	return newReplyService(cookieID, store, delivery, api, ai, logger)
}

// newReplyService 统一构造回复解析和完整消息投递依赖。
func newReplyService(cookieID string, store *db.Store, delivery ReplyDelivery, api APIReplier, ai AIReplier, logger *slog.Logger) *ReplyService {
	if logger == nil {
		logger = slog.Default()
	}
	// service 保存统一装配的回复解析、状态存储和消息投递端口。
	service := &ReplyService{
		cookieID: cookieID,
		store:    store,
		api:      api,
		ai:       ai,
		delivery: delivery,
		logger:   logger.With("account", cookieID, "subsys", "reply"),
	}
	return service
}

// Handle 收到一条聊天消息：先尝试商品首次回复，再按四级优先级回复。
// 由 Account 在防抖后调用。返回是否产生了回复。
func (r *ReplyService) Handle(ctx context.Context, m ChatMessage) error {
	return r.HandleWithSource(ctx, m, ReplySourceWS)
}

// HandleWithSource 统一承载实时 WebSocket 推送与重连/休眠补偿两条入口，共享同一持久化账本原子领取与发送前复核。
func (r *ReplyService) HandleWithSource(ctx context.Context, m ChatMessage, source string) error {
	// ledger、proceed、claimErr 尝试原子领取本批消息的回复处理权。
	ledger, proceed, claimErr := r.claimLedgerBatch(ctx, m, source)
	if claimErr != nil {
		return claimErr
	}
	if !proceed {
		return nil
	}
	// 仅在实时 WebSocket 消息到达时触发商品首次回复，避免重连补偿重复发欢迎语。
	if ledger.source != ReplySourceBackfill {
		r.handleItemGreeting(ctx, m)
	}
	// res 用于本次流程后续判断的响应
	res := r.resolve(ctx, m)
	if res == nil {
		r.finishLedgerBatch(ctx, ledger, db.ReplyLedgerStatusSkipped, "no_rule")
		r.logger.DebugContext(ctx, "自动回复未命中任何规则，不回复")
		return nil
	}
	if res.Skip {
		r.finishLedgerBatch(ctx, ledger, db.ReplyLedgerStatusSkipped, "empty_rule")
		r.logger.DebugContext(ctx, "自动回复命中空回复规则，不发送", "reply_source", res.Source)
		return nil
	}
	// started 是投递开始时刻，用于输出一条消息一行的回复决策摘要耗时。
	started := time.Now()
	// err 是本次回复投递失败的原因，非空时不输出成功摘要。
	if err := r.deliverWithLedger(ctx, m, res, ledger); err != nil {
		return err
	}
	r.logger.InfoContext(ctx, "自动回复已发送", "reply_source", res.Source, "duration", time.Since(started).Round(time.Millisecond))
	return nil
}

// handleItemGreeting 在会话首条命中商品规则的消息上发送一次商品首次回复。
// 规则、记录读取或发送失败都只记录日志；一次性记录保证每个会话最多触发一次。
func (r *ReplyService) handleItemGreeting(ctx context.Context, m ChatMessage) {
	if m.ItemID == "" || m.ChatID == "" || r.delivery == nil || r.store == nil || r.store.ItemGreetings == nil {
		return
	}
	// rule、err 保存覆盖当前商品的已启用规则；未配置时直接返回。
	rule, err := r.store.ItemGreetings.FindEnabledForItem(ctx, r.cookieID, m.ItemID)
	if errors.Is(err, db.ErrNotFound) {
		return
	}
	if err != nil {
		r.logger.ErrorContext(ctx, "读取商品首次回复规则失败", "err", err)
		return
	}
	// res 保存首次回复内容，使用商品首次回复专属的一次性记录。
	res := &ReplyResult{Source: "商品首次回复", ReplyOnce: true, onceRecords: r.store.ItemGreetings}
	if strings.TrimSpace(rule.ReplyContent) != "" {
		res.Text = formatReplyWithItem(rule.ReplyContent, m)
	}
	if strings.TrimSpace(rule.ReplyImageURL) != "" {
		res.ImageURL = rule.ReplyImageURL
	}
	res.LibraryImageID = rule.ReplyLibraryImageID
	if res.Text == "" && res.ImageURL == "" && res.LibraryImageID == 0 {
		return
	}
	// deliverErr 保存首次回复投递错误，仅记录日志不阻断后续回复。
	if deliverErr := r.deliver(ctx, m, res); deliverErr != nil {
		r.logger.ErrorContext(ctx, "商品首次回复发送失败", "err", deliverErr)
	}
}

// deliver 发送一条已解析的回复：图片优先，文本随后。ReplyOnce 回复使用持久化分段状态，
// 失败时只重试尚未成功的部分。
func (r *ReplyService) deliver(ctx context.Context, m ChatMessage, res *ReplyResult) error {
	return r.deliverWithLedger(ctx, m, res, replyLedgerContext{})
}

// deliverWithLedger 在执行投递时同步推进账本状态机，确保发送前复核与终态收口一致。
func (r *ReplyService) deliverWithLedger(ctx context.Context, m ChatMessage, res *ReplyResult, ledger replyLedgerContext) error {
	if r.delivery == nil {
		r.finishLedgerBatch(ctx, ledger, db.ReplyLedgerStatusSkipped, "no_delivery")
		return nil
	}
	// 自动回复必须在最终投递前从持久化会话行领取资格；没有 chat_id 时不存在可切换的会话级人工模式。
	if r.store == nil || r.store.Chats == nil {
		r.finishLedgerBatch(ctx, ledger, db.ReplyLedgerStatusSkipped, "no_chat_store")
		return nil
	}
	if strings.TrimSpace(m.ChatID) != "" {
		// claimed 和 claimErr 决定当前自动回复能否通过持久化人工接管闸门。
		claimed, claimErr := r.store.Chats.ClaimAutoReply(ctx, r.cookieID, m.ChatID)
		if claimErr != nil {
			r.finishLedgerBatch(ctx, ledger, db.ReplyLedgerStatusFailed, "claim_chat_failed")
			return fmt.Errorf("领取会话自动回复资格: %w", claimErr)
		}
		if !claimed {
			r.finishLedgerBatch(ctx, ledger, db.ReplyLedgerStatusSkipped, "manual_takeover")
			r.logger.DebugContext(ctx, "会话已由人工接管，跳过自动回复", "chat_id", m.ChatID)
			return nil
		}
	}
	// record 用于本次流程后续判断的record
	record := db.DefaultReplyRecord{}
	if res.ReplyOnce && m.ChatID != "" {
		// claimed 用于本次流程后续判断的claimed
		var claimed bool
		// err 用于本次流程后续判断的err
		var err error
		record, claimed, err = r.records(res).ClaimRecord(ctx, r.cookieID, m.ChatID, res.Text != "", res.hasImage())
		if err != nil {
			r.finishLedgerBatch(ctx, ledger, db.ReplyLedgerStatusFailed, "claim_once_failed")
			return fmt.Errorf("领取%s回复发送任务: %w", res.Source, err)
		}
		if !claimed {
			r.finishLedgerBatch(ctx, ledger, db.ReplyLedgerStatusSkipped, "already_replied")
			return nil
		}
	}
	return r.handleWithDeliveryAndLedger(ctx, m, res, record, ledger)
}

// records 返回回复使用的一次性投递记录仓储；未指定时为账号默认回复记录。
func (r *ReplyService) records(res *ReplyResult) onceRecordStore {
	if res.onceRecords != nil {
		return res.onceRecords
	}
	return r.store.DefaultReps
}

// handleWithDelivery 把完整回复交给聊天应用，并把其分段结果同步到 reply_once 状态。
func (r *ReplyService) handleWithDelivery(ctx context.Context, m ChatMessage, res *ReplyResult, record db.DefaultReplyRecord) error {
	return r.handleWithDeliveryAndLedger(ctx, m, res, record, replyLedgerContext{})
}

// dispatchVerifiedReply 在具备会话锁内复核能力时于锁内复核并推进 sending，否则在发送前串行执行一次相同复核。
func (r *ReplyService) dispatchVerifiedReply(ctx context.Context, m ChatMessage, res *ReplyResult, message ReplyMessage, ledger replyLedgerContext) (ReplySendResult, error) {
	// verifiedDelivery 保存投递端可选的会话锁内复核能力。
	verifiedDelivery, canVerify := r.delivery.(VerifiedReplyDelivery)
	// needLockGate 判断当前纯文字 AI 或账本回复是否应走会话锁内复核入口。
	needLockGate := canVerify && (res.Source == aiReplySource || ledger.active()) && strings.TrimSpace(message.Text) != "" && message.ImageURL == "" && message.LibraryImageID == 0 && m.ChatID != "" && r.store != nil && r.store.Chats != nil
	if needLockGate {
		// verifyReplyGate 是会话锁内的复核回调：复核人工接管、新己方回复、新买家消息与补偿连接状态并推进 sending。
		verifyReplyGate := func(vctx context.Context) error {
			// gateErr 保存发送前四重复核结果。
			if gateErr := r.verifyBeforeReplySend(vctx, m, ledger); gateErr != nil {
				return gateErr
			}
			return r.markLedgerBatchSending(vctx, ledger)
		}
		return verifiedDelivery.SendVerifiedReply(ctx, message, verifyReplyGate)
	}
	if ledger.active() {
		// gateErr 保存非锁内复核路径的发送前拦截原因或持久化推进错误。
		if gateErr := r.verifyBeforeReplySend(ctx, m, ledger); gateErr != nil {
			return ReplySendResult{}, gateErr
		}
		// markErr 保存推进账本为 sending 时的写入错误。
		if markErr := r.markLedgerBatchSending(ctx, ledger); markErr != nil {
			return ReplySendResult{}, markErr
		}
	}
	return r.delivery.SendReply(ctx, message)
}

// handleWithDeliveryAndLedger 在调用平台发送前执行四重复核与 sending 标记，并在结束后收口账本状态。
func (r *ReplyService) handleWithDeliveryAndLedger(ctx context.Context, m ChatMessage, res *ReplyResult, record db.DefaultReplyRecord, ledger replyLedgerContext) error {
	// sendText、sendQuote 是本次真正交给聊天应用的可见文字与可执行报价；
	// 只用局部变量保存，不改写调用方传入的 res，避免与复用同一结果指针的调用方产生别名副作用。
	sendText, sendQuote := res.Text, res.AutoPriceQuote
	if res.Source == aiReplySource {
		// guardText、guardHits 是承诺安全阀改写后的可见文字与本次命中的承诺类别。
		// 仅 AI 来源采用改写结果；使用者自己撰写的 API/关键词/默认回复不拦截，以免覆盖使用者意愿。
		guardText, guardHits := applyPromiseGuard(sendText, sendQuote != nil)
		if len(guardHits) > 0 {
			r.logger.WarnContext(ctx, "AI 回复命中承诺安全阀，已改写为安全话术", "chat_id", m.ChatID, "item_id", m.ItemID, "categories", guardHits)
			// 可见文字已不再包含原报价，必须同时作废可执行报价，避免改价与文字不一致。
			sendText, sendQuote = guardText, nil
		}
	}
	// message 保存本次仍需发送的完整回复；已成功的 reply_once 分段会被剔除。
	message := ReplyMessage{AccountID: r.cookieID, ChatID: m.ChatID, ToUserID: m.SenderUserID, Text: sendText, ImageURL: res.ImageURL, LibraryImageID: res.LibraryImageID}
	if record.ImageSent {
		message.ImageURL = ""
		message.LibraryImageID = 0
	}
	if record.TextSent {
		message.Text = ""
	}
	if strings.TrimSpace(message.Text) == "" && strings.TrimSpace(message.ImageURL) == "" && message.LibraryImageID == 0 {
		r.finishLedgerBatch(ctx, ledger, db.ReplyLedgerStatusSkipped, "empty_message")
		return nil
	}
	// sent、sendErr 保存消息投递确认结果与发送或复核拦截错误。
	sent, sendErr := r.dispatchVerifiedReply(ctx, m, res, message, ledger)
	if sent.ImageSent && !record.ImageSent && res.ReplyOnce && m.ChatID != "" {
		// markErr 保存图片分段状态持久化结果。
		if markErr := r.records(res).MarkPartSent(ctx, r.cookieID, m.ChatID, "image"); markErr != nil {
			r.markReplyUncertain(ctx, res, m, markErr)
			return markErr
		}
	}
	if sent.TextSent && !record.TextSent && res.ReplyOnce && m.ChatID != "" {
		// markErr 保存文字分段状态持久化结果。
		if markErr := r.records(res).MarkPartSent(ctx, r.cookieID, m.ChatID, "text"); markErr != nil {
			r.markReplyUncertain(ctx, res, m, markErr)
			return markErr
		}
	}
	if sendErr != nil {
		if errors.Is(sendErr, errReplyGateClosed) {
			r.finishLedgerBatch(ctx, ledger, db.ReplyLedgerStatusSkipped, "manual_takeover")
			r.logger.DebugContext(ctx, "会话已切换人工接管，取消本次 AI 自动回复", "chat_id", m.ChatID)
			return nil
		}
		if errors.Is(sendErr, errReplySuperseded) {
			r.finishLedgerBatch(ctx, ledger, db.ReplyLedgerStatusSuperseded, "superseded")
			r.logger.DebugContext(ctx, "发送前检测到更新的消息或人工回复，取消过期批次", "chat_id", m.ChatID)
			return nil
		}
		if errors.Is(sendErr, errReplyConnUnavailable) {
			r.finishLedgerBatch(ctx, ledger, db.ReplyLedgerStatusFailed, "conn_unavailable")
			r.logger.DebugContext(ctx, "补偿发送前 WebSocket 连接已断开，留待下次重连", "chat_id", m.ChatID)
			return sendErr
		}
		r.logger.ErrorContext(ctx, "通过聊天应用发送回复失败", "err", sendErr)
		if sent.Uncertain {
			r.finishLedgerBatch(ctx, ledger, db.ReplyLedgerStatusUncertain, classifyLedgerErrorKind(sendErr))
			r.markReplyUncertain(ctx, res, m, sendErr)
			return sendErr
		}
		r.finishLedgerBatch(ctx, ledger, db.ReplyLedgerStatusFailed, classifyLedgerErrorKind(sendErr))
		// persistErr 保存确定未发送状态写入错误。
		if persistErr := r.markReplyFailure(ctx, res, m, sendErr); persistErr != nil {
			return errors.Join(sendErr, persistErr)
		}
		return sendErr
	}
	r.finishLedgerBatch(ctx, ledger, db.ReplyLedgerStatusSent, "")
	// 平台已确认文字发送成功后才落库对话历史与销售记忆；
	// 落库失败只记错误日志不向上返回可重试错误，避免对买家重复发送第二条消息。
	if sent.TextSent {
		r.recordDefaultReplyContext(ctx, m, res.Source, sendText)
	}
	if sent.TextSent && res.aiCommit != nil {
		// persistCtx 与 cancel 使落库不受发送后上下文取消影响，同时受固定超时上限约束。
		persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), replyRecordPersistTimeout)
		// commitErr 保存平台确认文字发送成功后落库对话历史与销售记忆的结果。
		commitErr := res.aiCommit(persistCtx, sendText, sendQuote)
		cancel()
		if commitErr != nil {
			r.logger.ErrorContext(ctx, "AI 回复已确认发送但历史或销售记忆落库失败", "chat_id", m.ChatID, "item_id", m.ItemID, "err", commitErr)
		}
	}
	if sent.TextSent && res.Source == aiReplySource && sendQuote != nil && m.ChatID != "" && m.SenderUserID != "" && m.ItemID != "" {
		// quote 保存完整回复文字已确认后才允许执行的 AI 报价。
		quote := db.AIBargainQuote{CookieID: r.cookieID, ChatID: m.ChatID, BuyerID: m.SenderUserID, ItemID: m.ItemID, PriceCents: sendQuote.PriceCents}
		// expiresAt 保存固定 30 分钟报价有效期的 Unix 秒时间。
		expiresAt := time.Now().UTC().Add(aiQuoteValidity).Unix()
		// quoteErr 保存已发送报价写入失败原因。
		if quoteErr := r.store.AIReply.ReplacePendingQuote(ctx, quote, expiresAt); quoteErr != nil {
			return fmt.Errorf("保存已发送的 AI 自动改价报价: %w", quoteErr)
		}
		// 报价已确认发送并落库后才异步触发反向改价旁路；评估结果与错误不影响本次已完成的回复。
		r.triggerAIReversePricing(m)
	}
	if res.ReplyOnce && m.ChatID != "" {
		// recordErr 保存完整回复记录收口结果。
		if recordErr := r.records(res).MarkRecordSent(ctx, r.cookieID, m.ChatID); recordErr != nil {
			r.markReplyUncertain(ctx, res, m, recordErr)
			return recordErr
		}
	}
	return nil
}

// recordDefaultReplyContext 在默认兜底回复确认发出后把正文追加到 AI 对话历史，失败只记录日志不触发重发。
func (r *ReplyService) recordDefaultReplyContext(ctx context.Context, m ChatMessage, source, sendText string) {
	if source != "默认" || r.store == nil || r.store.AIReply == nil || m.ChatID == "" || m.SenderUserID == "" || m.ItemID == "" {
		return
	}
	// recordCtx、cancel 仅为已确认的兜底消息追加上下文，不因历史失败重发。
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), replyRecordPersistTimeout)
	defer cancel()
	// recordErr 只影响对话历史，不改变平台已确认的发送状态。
	if recordErr := r.store.AIReply.AddConversation(recordCtx, r.cookieID, m.ChatID, m.SenderUserID, m.ItemID, db.AIConversationMessage{Role: "assistant", Content: sendText, Intent: "default_reply"}); recordErr != nil {
		r.logger.WarnContext(ctx, "默认回复已发送但未能追加对话历史")
	}
}

// markReplyFailure 持久化确定未发送的默认回复失败状态，并反馈状态写入错误。
func (r *ReplyService) markReplyFailure(ctx context.Context, res *ReplyResult, m ChatMessage, sendErr error) error {
	if res.ReplyOnce && m.ChatID != "" {
		// transportErr 只接受聊天传输层明确声明的未知发送结果；普通本地错误仍允许重试。
		var transportErr *ws.SendError
		if errors.As(sendErr, &transportErr) && ws.SendResultKind(sendErr) == ws.SendUncertain {
			r.markReplyUncertain(ctx, res, m, sendErr)
			return nil
		}
		// persistCtx 使用独立的短超时，保证发送方取消上下文不会遗留不可领取的 sending 状态。
		persistCtx, cancel := context.WithTimeout(context.Background(), replyRecordPersistTimeout)
		defer cancel()
		// persistErr 保存确定未发送状态写入结果。
		if persistErr := r.records(res).MarkRecordFailed(persistCtx, r.cookieID, m.ChatID, sendErr.Error()); persistErr != nil {
			return fmt.Errorf("保存默认回复失败状态: %w", persistErr)
		}
	}
	return nil
}

// markReplyUncertain 在消息已经可能送达后本地状态写入失败时隔离一次性默认回复。
func (r *ReplyService) markReplyUncertain(ctx context.Context, res *ReplyResult, m ChatMessage, cause error) {
	if res.ReplyOnce && m.ChatID != "" {
		// persistCtx 让取消的发送上下文不会阻止未知结果进入隔离状态。
		persistCtx, cancel := context.WithTimeout(context.Background(), replyRecordPersistTimeout)
		defer cancel()
		// persistErr 保存未知投递结果隔离失败，便于运维发现无法持久化的人工核对状态。
		if persistErr := r.records(res).MarkRecordUncertain(persistCtx, r.cookieID, m.ChatID, cause.Error()); persistErr != nil {
			r.logger.ErrorContext(ctx, "隔离未知默认回复结果失败", "err", persistErr)
		}
	}
}

// resolve 按优先级确定回复内容（不发送）。
func (r *ReplyService) resolve(ctx context.Context, m ChatMessage) *ReplyResult {
	// 优先级1：API 回复。
	if r.api != nil {
		if // res、err 用于本次流程后续判断的res、err
		res, err := r.api.Reply(ctx, m); err != nil {
			r.logger.ErrorContext(ctx, "API 回复失败", "err", err)
		} else if res != nil {
			res.Source = "API"
			return res
		}
	}

	// smart_sales 生效且本轮属于 AI 工作模式范围时，普通关键词让位给 AI（显式 Skip 静默规则仍最优先）。
	if smartRes, handled := r.resolveSmartSales(ctx, m); handled {
		return smartRes
	}

	// 优先级2：关键词匹配。
	if res := r.keywordReply(ctx, m); res != nil {
		return res
	}

	// 优先级3：AI 回复。
	if r.ai != nil {
		if // res、err 用于本次流程后续判断的res、err
		res, err := r.ai.Reply(ctx, m); err != nil {
			r.logger.ErrorContext(ctx, "AI 回复失败", "err", err)
		} else if res != nil {
			res.Source = aiReplySource
			return res
		}
	}

	// 优先级4：默认回复。
	return r.defaultReply(ctx, m)
}

// keywordReply 关键词匹配。返回 nil 表示无匹配；
// 返回 Skip=true 表示匹配到空回复（不发送）。
// 移植自 get_keyword_reply：商品ID关键词优先 → 通用关键词。
// keywordReply 封装关键词回复业务协调。
func (r *ReplyService) keywordReply(ctx context.Context, m ChatMessage) *ReplyResult {
	// kws、err 保存当前账号的关键词规则及数据库读取错误。
	kws, err := r.store.Keywords.AllWithType(ctx, r.cookieID)
	if err != nil || len(kws) == 0 {
		return nil
	}

	// 1. 商品ID关键词优先；一条规则可关联多个商品，且关键词中的任一候选词命中即可。
	if m.ItemID != "" {
		// kw 表示当前遍历过程中的关键词规则。
		for _, kw := range kws {
			if containsItemID(kw.ItemID, m.ItemID) && r.keywordMatches(kw, m.Text) {
				return r.keywordResult(kw, m)
			}
		}
	}
	// 2. 通用关键词（无 item_id）。
	// kw 表示当前遍历过程中的账号级关键词规则。
	for _, kw := range kws {
		if kw.ItemID == "" && r.keywordMatches(kw, m.Text) {
			return r.keywordResult(kw, m)
		}
	}
	return nil
}

// keywordMatches 判断一条规则的多个表达式是否命中消息文本。
// contains 模式保持历史大小写不敏感的字面包含语义；regexp 模式使用 Go/RE2，
// 单个遗留非法表达式只记录并跳过，不影响同一规则的其他表达式或后续降级。
func (r *ReplyService) keywordMatches(kw db.Keyword, text string) bool {
	// expressions 保存兼容数据库行转换出的匹配表达式集合。
	expressions := kw.Expressions
	if len(expressions) == 0 && strings.TrimSpace(kw.Keyword) != "" {
		expressions = []string{kw.Keyword}
	}
	// matched、invalidIndexes、unknownMode 保存纯匹配结果和需要对外记录的稳定诊断。
	matched, invalidIndexes, unknownMode := matchKeywordExpressions(expressions, kw.MatchType, text)
	// logger 保存带账号上下文的诊断日志端口；正常构造路径总会提供该端口。
	logger := r.logger
	if logger == nil {
		logger = slog.Default().With("account", r.cookieID, "subsys", "reply")
	}
	// expressionIndex 表示发生编译失败的表达式零基位置。
	for _, expressionIndex := range invalidIndexes {
		// errorType 只记录稳定的诊断类别，避免把表达式正文和底层编译文本写入日志。
		errorType := "regexp_compile"
		logger.Warn("关键词正则编译失败，已跳过", "expression_index", expressionIndex, "error_type", errorType)
	}
	if unknownMode {
		// errorType 只标识未知匹配模式，不记录调用方传入的原始模式文本。
		errorType := "unknown_match_type"
		logger.Warn("关键词匹配模式未知，已跳过", "error_type", errorType)
	}
	return matched
}

// matchKeywordExpressions 对表达式集合执行无副作用的 OR 匹配。
// expressions 是规则表达式，matchType 是规范或历史匹配模式，text 是待匹配消息；返回命中结果、非法正则的零基位置和未知模式标记。
func matchKeywordExpressions(expressions []string, matchType, text string) (bool, []int, bool) {
	// normalizedMatchType 保存兼容历史模式后的匹配模式。
	normalizedMatchType := strings.ToLower(strings.TrimSpace(matchType))
	if normalizedMatchType == "" || normalizedMatchType == "fuzzy" || normalizedMatchType == "exact" {
		normalizedMatchType = "contains"
	}
	if normalizedMatchType != "contains" && normalizedMatchType != "regexp" {
		return false, nil, true
	}
	// invalidIndexes 保存编译失败但不阻断同规则其他表达式的零基位置。
	invalidIndexes := make([]int, 0)
	// expressionIndex、rawExpression 表示当前遍历的表达式位置和原始文本。
	for expressionIndex, rawExpression := range expressions {
		// expression 是去除边界空白后的匹配表达式。
		expression := strings.TrimSpace(rawExpression)
		if expression == "" {
			continue
		}
		if normalizedMatchType == "regexp" {
			// compiled、compileErr 保存与保存时校验共用的默认忽略大小写正则及编译错误，已编译结果带缓存。
			compiled, compileErr := keywordmatch.CompileExpression(expression)
			if compileErr != nil {
				invalidIndexes = append(invalidIndexes, expressionIndex)
				continue
			}
			if compiled.MatchString(text) {
				return true, invalidIndexes, false
			}
			continue
		}
		if keywordMatches(strings.ToLower(text), expression) {
			return true, invalidIndexes, false
		}
	}
	return false, invalidIndexes, false
}

// keywordMatches 判断已小写化的买家消息 messageLower 是否包含 contains 模式表达式 rawKeyword 中的任一候选词。
// 表达式可使用 |、中英文逗号、顿号或换行分隔候选词；空片段会被忽略，以保持历史单关键词规则不变。
// regexp 模式不经过此函数：其中的 | 是正则分支，不做拆分。
func keywordMatches(messageLower, rawKeyword string) bool {
	// term 表示由规则分隔符拆出的单个候选关键词。
	for _, term := range strings.FieldsFunc(rawKeyword, isKeywordTermSeparator) {
		// normalizedTerm 去除候选词首尾空白后参与不区分大小写的包含匹配。
		normalizedTerm := strings.TrimSpace(term)
		if normalizedTerm != "" && strings.Contains(messageLower, strings.ToLower(normalizedTerm)) {
			return true
		}
	}
	return false
}

// isKeywordTermSeparator 判断字符 separator 是否是关键词规则中表达 OR 语义的分隔符。
func isKeywordTermSeparator(separator rune) bool {
	return separator == '|' || separator == ',' || separator == '，' || separator == '、' || separator == '\n' || separator == '\r'
}

// containsItemID 判断规则的商品范围字段是否覆盖目标商品标识。
// 字段为逗号分隔的商品集合时命中任一元素即视为覆盖；空字段不会匹配任何商品。
// 引擎直接读取持久化字段，故分隔符必须与关键词应用服务的存储约定保持一致。
func containsItemID(rawItemIDs string, target string) bool {
	// itemID 表示规则商品范围中的单个商品标识。
	for _, itemID := range strings.Split(rawItemIDs, ",") {
		if strings.TrimSpace(itemID) == target {
			return true
		}
	}
	return false
}

// keywordResult 封装关键词结果业务协调。
func (r *ReplyService) keywordResult(kw db.Keyword, m ChatMessage) *ReplyResult {
	if kw.Type == "image" && (kw.ImageURL != "" || kw.LibraryImageID > 0) {
		return &ReplyResult{ImageURL: kw.ImageURL, LibraryImageID: kw.LibraryImageID, Source: "关键词"}
	}
	if strings.TrimSpace(kw.Reply) == "" {
		return &ReplyResult{Skip: true, Source: "关键词"} // EMPTY_REPLY
	}
	return &ReplyResult{Text: formatReply(kw.Reply, m), Source: "关键词"}
}

// defaultReply 默认回复。移植自 get_default_reply：
// 指定商品回复优先 → 账号默认回复（reply_once 防重复 + 变量替换）。
// defaultReply 封装default回复业务协调。
func (r *ReplyService) defaultReply(ctx context.Context, m ChatMessage) *ReplyResult {
	// 1. 指定商品回复。
	if m.ItemID != "" {
		if // ir、err 用于本次流程后续判断的ir、err
		ir, err := r.store.ItemReps.Get(ctx, r.cookieID, m.ItemID); err == nil && ir != nil && strings.TrimSpace(ir.ReplyContent) != "" {
			return &ReplyResult{Text: formatReplyWithItem(ir.ReplyContent, m), Source: "默认"}
		}
	}
	// 2. 账号默认回复。
	dr, err := r.store.DefaultReps.Get(ctx, r.cookieID)
	if err != nil || dr == nil || !dr.Enabled {
		return nil
	}
	// 文字和图片都为空 → 空回复标记。
	if strings.TrimSpace(dr.ReplyContent) == "" && strings.TrimSpace(dr.ReplyImageURL) == "" && dr.ReplyLibraryImageID == 0 {
		return &ReplyResult{Skip: true, Source: "默认"}
	}
	// res 用于本次流程后续判断的响应
	// 商品首次回复已触发的会话不再发送账号级“仅回复一次”的默认回复，商品级覆盖账号级。
	if dr.ReplyOnce && r.itemGreetingTriggered(ctx, m) {
		return nil
	}
	// res 保存账号默认回复的待发送内容及一次性投递标记。
	res := &ReplyResult{Source: "默认", ReplyOnce: dr.ReplyOnce}
	if strings.TrimSpace(dr.ReplyContent) != "" {
		res.Text = formatReply(dr.ReplyContent, m)
	}
	if strings.TrimSpace(dr.ReplyImageURL) != "" {
		res.ImageURL = dr.ReplyImageURL
	}
	res.LibraryImageID = dr.ReplyLibraryImageID
	return res
}

// itemGreetingTriggered 判断当前会话是否已有商品首次回复记录；读取失败时按未触发处理，保持默认回复可用。
func (r *ReplyService) itemGreetingTriggered(ctx context.Context, m ChatMessage) bool {
	if m.ChatID == "" || r.store.ItemGreetings == nil {
		return false
	}
	// triggered、err 保存会话是否已触发商品首次回复及读取错误。
	triggered, err := r.store.ItemGreetings.HasRecord(ctx, r.cookieID, m.ChatID)
	if err != nil {
		r.logger.ErrorContext(ctx, "读取商品首次回复记录失败", "err", err)
		return false
	}
	return triggered
}

// formatReply 变量替换：{send_user_name} {send_user_id} {send_message}。
// 替换回复模板变量；若替换出错则返回原文。
// formatReply 封装format回复业务协调。
func formatReply(template string, m ChatMessage) string {
	return safeFormat(template, map[string]string{
		"send_user_name": m.SenderName,
		"send_user_id":   m.SenderUserID,
		"send_message":   m.Text,
	})
}

// formatReplyWithItem 含 {item_id} 变量。
func formatReplyWithItem(template string, m ChatMessage) string {
	return safeFormat(template, map[string]string{
		"send_user_name": m.SenderName,
		"send_user_id":   m.SenderUserID,
		"send_message":   m.Text,
		"item_id":        m.ItemID,
	})
}

// safeFormat 实现命名占位符替换。
func safeFormat(template string, vars map[string]string) string {
	// out 用于本次流程后续判断的out
	out := template
	// k、v 表示当前遍历过程中的k、v
	for k, v := range vars {
		out = strings.ReplaceAll(out, "{"+k+"}", v)
	}
	return out
}
