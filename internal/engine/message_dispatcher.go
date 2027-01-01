package engine

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/logging"
)

// messageDispatcher 负责 WebSocket 消息的事实解析、去重、聚合窗口、出站回显观察和串行投递。
// 各锁只保护本组件字段；持锁时不执行 handler、回复服务或数据库 I/O。
// messageDispatcher 用于本次流程后续判断的消息Dispatcher
type messageDispatcher struct {
	// dedupMu 保护 processed 去重时间表。
	dedupMu sync.Mutex
	// processed 保存最近已处理消息的稳定 ID 和时间。
	processed map[string]time.Time
	// debounceMu 保护 debounceTimers 聚合窗口表及其 in-flight 守卫。
	debounceMu sync.Mutex
	// debounceTimers 保存每个聊天会话当前的聚合窗口句柄。
	debounceTimers map[string]*debounceEntry
	// stopped 标记分发器已停止；置位后新调度只丢弃缓冲不再投递，stop 可重复调用。
	stopped bool
	// sem 限制同时执行的消息处理任务数量。
	sem chan struct{}
	// cookieID 是消息所属账号标识。
	cookieID string
	// currentCookie 返回当前账号 Cookie 快照，不在本组件中持有凭证。
	currentCookie func() string
	// currentHandler 返回最新的系统事件和聊天旁路处理器。
	currentHandler func() Handler
	// observeOutgoing 将账号自身回显交给账号级发送确认器；回调不得执行不可控外部 I/O。
	observeOutgoing func(OutgoingChatMessage)
	// reply 负责卖家侧自动回复链，可能为空。
	reply *ReplyService
	// buyerAssistant 负责独立买家侧 AI 采购助手，仅在会话角色为 buyer 且显式开启时响应，可能为空。
	buyerAssistant BuyerAssistantHandler
	// logger 记录消息分发和防抖错误。
	logger *slog.Logger
	// beginTask 登记账号生命周期任务，并返回该任务唯一的释放函数。
	beginTask func() (context.Context, func(), bool)
	// recordMessage 更新账号最近收消息时间。
	recordMessage func(time.Time)
	// classifySelfEcho 把一条自身回显归类为本进程 local/automation 或 external；nil 时一律视为 external。
	// 它由 Account 在构造期绑定到 outgoing 共享的登记表，只做内存查询，不执行 I/O。
	classifySelfEcho func(chatID, text string) string
}

// messageDispatcherConfig 描述消息分发组件所需的窄依赖。
type messageDispatcherConfig struct {
	// CookieID 是消息所属账号标识。
	CookieID string
	// CurrentCookie 返回当前 Cookie 快照。
	CurrentCookie func() string
	// CurrentHandler 返回最新的系统事件和聊天旁路处理器。
	CurrentHandler func() Handler
	// ObserveOutgoing 接收账号自身 WebSocket 回显，供自动化发送确认使用。
	ObserveOutgoing func(OutgoingChatMessage)
	// Reply 是卖家侧自动回复服务。
	Reply *ReplyService
	// BuyerAssistant 是买家侧 AI 采购助手入口；nil 时不启用采购跟进。
	BuyerAssistant BuyerAssistantHandler
	// Logger 记录分发过程中的错误和诊断信息。
	Logger *slog.Logger
	// BeginTask 登记账号生命周期任务，并返回该任务唯一的释放函数。
	BeginTask func() (context.Context, func(), bool)
	// RecordMessage 更新最近收到消息时间。
	RecordMessage func(time.Time)
}

// newMessageDispatcher 构造消息分发组件并初始化其有界状态。
func newMessageDispatcher(config messageDispatcherConfig) messageDispatcher {
	// logger 用于本次流程后续判断的logger
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	// currentCookie 用于本次流程后续判断的current登录凭证
	currentCookie := config.CurrentCookie
	if currentCookie == nil {
		currentCookie = func() string { return "" }
	}
	// beginTask 用于本次流程后续判断的begin任务
	beginTask := config.BeginTask
	if beginTask == nil {
		// 缺少生命周期登记器时使用受限同步兼容预算，测试构造不能产生长期游离任务。
		beginTask = func() (context.Context, func(), bool) {
			// fallbackCtx 是没有账号 owner 时仅供一次消息分发使用的有限 Context。
			fallbackCtx, fallbackCancel := context.WithTimeout(context.Background(), bootstrapTaskTimeout)
			return fallbackCtx, fallbackCancel, true
		}
	}
	// recordMessage 用于本次流程后续判断的record消息
	recordMessage := config.RecordMessage
	if recordMessage == nil {
		recordMessage = func(time.Time) {}
	}
	// currentHandler 用于本次流程后续判断的currentHandler
	currentHandler := config.CurrentHandler
	if currentHandler == nil {
		currentHandler = func() Handler { return nil }
	}
	// observeOutgoing 保存账号级自身回显观察回调；未注入时保持旧版仅过滤回显语义。
	observeOutgoing := config.ObserveOutgoing
	if observeOutgoing == nil {
		observeOutgoing = func(OutgoingChatMessage) {}
	}
	return messageDispatcher{
		processed:       make(map[string]time.Time),
		debounceTimers:  make(map[string]*debounceEntry),
		sem:             make(chan struct{}, MessageSemaphoreSize),
		cookieID:        config.CookieID,
		currentCookie:   currentCookie,
		currentHandler:  currentHandler,
		observeOutgoing: observeOutgoing,
		reply:           config.Reply,
		buyerAssistant:  config.BuyerAssistant,
		logger:          logger,
		beginTask:       beginTask,
		recordMessage:   recordMessage,
	}
}

// dispatch 接收一条解密消息并安排系统事件或聊天消息处理。
func (d *messageDispatcher) dispatch(decrypted map[string]any) {
	// ctx、finish、ok 分别是当前消息任务的上下文、释放函数与生命周期接纳结果。
	ctx, finish, ok := d.beginTask()
	if !ok {
		return
	}
	d.recordMessage(time.Now())
	// 系统业务事件不能丢弃：并发满时让 WS 读取产生背压，等待处理槽位。
	// 普通聊天仍采用非阻塞限流，避免聊天洪峰拖垮连接。
	// isSystemEvent 用于本次流程后续判断的is系统Event
	isSystemEvent := automation.ExtractTaskFromWS(d.cookieID, d.currentCookie(), decrypted) != nil
	if isSystemEvent {
		select {
		case d.sem <- struct{}{}:
		case <-ctx.Done():
			finish()
			return
		}
		go func() {
			defer finish()
			defer func() { <-d.sem }()
			d.handleMessageContext(ctx, decrypted)
		}()
		return
	}

	select {
	case d.sem <- struct{}{}:
	default:
		finish()
		d.logger.Warn("消息处理并发达上限，丢弃消息", "limit", MessageSemaphoreSize)
		return
	}
	go func() {
		defer finish()
		defer func() { <-d.sem }()
		d.handleMessageContext(ctx, decrypted)
	}()
}

// handleMessage 分类并投递消息，供 Account facade 和测试调用。
func (d *messageDispatcher) handleMessage(decrypted map[string]any) {
	// ctx、finish、accepted 分别是同步分发任务的上下文、释放函数及生命周期接纳结果。
	ctx, finish, accepted := d.beginTask()
	if !accepted {
		return
	}
	defer finish()
	d.handleMessageContext(ctx, decrypted)
}

// handleMessageContext 将系统事件和聊天消息分别交给对应业务链。
func (d *messageDispatcher) handleMessageContext(ctx context.Context, decrypted map[string]any) {
	// 每条消息的处理链都带账号标识，系统事件分支再补充订单与触发类型，聊天分支由回复链补充 chat_id。
	ctx = logging.With(ctx, slog.String("account", d.cookieID))
	// observedAt 在分类和防抖之前固定消息的本地接纳顺序，后续数据库写入延迟不会改变它与删除动作的先后关系。
	observedAt := time.Now().UTC().UnixMilli()
	// receipt、ok 保存解析出的平台已读回执及是否命中已读事件格式。
	if receipt, ok := extractMessageReadEvent(decrypted); ok {
		receipt.AccountID = d.cookieID
		// handler 保存当前可选处理器；旧集成不实现回执端口时保持兼容。
		if handler := d.currentHandler(); handler != nil {
			// reader 是可消费已读回执的可选端口；supported 表示当前集成实现了该端口。
			if reader, supported := handler.(MessageReadHandler); supported {
				// err 保存回执持久化错误；失败不应中断 WebSocket 接收循环。
				if err := reader.HandleMessageRead(ctx, receipt); err != nil {
					d.logger.WarnContext(ctx, "处理聊天已读回执失败", "err", err, "message_id", receipt.MessageID)
				}
			}
		}
		return
	}
	// 系统卡片和平台通知优先进入自动化中心，永远不进入 AI 回复范围。
	if task := automation.ExtractTaskFromWS(d.cookieID, d.currentCookie(), decrypted); task != nil {
		ctx = logging.With(ctx, slog.String("order_id", task.OrderID), slog.String("trigger", task.TriggerType))
		if // handler 用于本次流程后续判断的handler
		handler := d.currentHandler(); handler != nil {
			if // err 用于本次流程后续判断的err
			err := handler.HandleSystemEvent(ctx, *task); err != nil {
				d.logger.ErrorContext(ctx, "处理系统自动化事件失败", "err", err)
			}
		}
		return
	}
	// ownEcho 保存当前账号从官方客户端发出后回显的消息；它必须实时落库，但绝不能进入自动回复防抖链。
	if ownEcho := extractOwnWebSocketEcho(decrypted, d.cookieID, d.currentCookie()); ownEcho != nil {
		ownEcho.ObservedAt = observedAt
		// 来源分类必须在任何旁路之前完成：命中本进程近期发送则为 local/automation，否则为 external（卖家手机等外部客户端）。
		// 分类只查询内存登记表，不持引擎锁，不执行 I/O，避免与发送路径的死锁。
		ownEcho.Origin = d.classifyOwnEcho(ownEcho)
		// observeOutgoing 先于业务旁路执行，确保等待中的自动化发送不受数据库写入延迟影响。
		d.observeOutgoing(*ownEcho)
		if d.buyerAssistant != nil {
			// 采购助手只读取会话角色与采购状态；非 active 或非本进程 AI 回显不匹配的会话不会被改写。
			d.buyerAssistant.HandleExternalOutgoing(ctx, *ownEcho)
		}
		// handler 保存当前可选业务处理器；旧集成未实现出站观察能力时保持原有仅过滤语义。
		if handler := d.currentHandler(); handler != nil {
			// observer、supported 保存出站观察接口及其实现判断，避免扩大基础 Handler 的必选职责。
			if observer, supported := handler.(outgoingChatHandler); supported {
				// err 保存自身回显持久化或实时发布失败；失败不应影响 WebSocket 接收循环或误触发自动回复。
				if err := observer.HandleOutgoingChatMessage(ctx, *ownEcho); err != nil {
					d.logger.WarnContext(ctx, "处理官方客户端出站消息回显失败", "err", err, "chat_id", ownEcho.ChatID)
				}
			}
		}
		return
	}

	// chat 用于本次流程后续判断的聊天
	chat := extractChatMessage(decrypted, d.cookieID, d.currentCookie())
	if chat != nil && (chat.Text != "" || isBuyerImageMessage(*chat)) {
		chat.ObservedAt = observedAt
		if !d.markAndCheckDedup(decrypted, chat) {
			return
		}
		d.scheduleDebouncedReply(*chat)
	}
}

// ownEchoHistoryReplayWindow 限定自身回显被视为“实时新消息”的平台创建时间窗口。
// 平台记录的创建时间早于当前时间超过该窗口时，视为重连或同步重复到达的历史回显，不得触发上下文写入或接管。
const ownEchoHistoryReplayWindow = 2 * time.Minute

// classifyOwnEcho 返回自身回显的来源分类；未注入分类回调或非文本回显时按 external 兼容处理。
// ownEcho 是已解析的自身回显；图片和商品卡片没有可靠的本进程登记，统一归为 external，由下游按类型决定是否处理。
// 平台创建时间早于当前时间超过 ownEchoHistoryReplayWindow 的回显统一归为 history_replay，优先级高于其他分类。
func (d *messageDispatcher) classifyOwnEcho(ownEcho *OutgoingChatMessage) string {
	if d == nil || ownEcho == nil {
		return OutgoingOriginExternal
	}
	// 平台创建时间存在且明显过旧时直接判为历史回放，避免重连后重放的旧消息被误当成卖家手机新消息。
	if ownEcho.PlatformCreatedAt > 0 && time.Now().UnixMilli()-ownEcho.PlatformCreatedAt > ownEchoHistoryReplayWindow.Milliseconds() {
		return OutgoingOriginHistoryReplay
	}
	if d.classifySelfEcho == nil {
		return OutgoingOriginExternal
	}
	// msgType 为空时兼容历史纯文本回显。
	msgType := strings.TrimSpace(ownEcho.MessageType)
	if msgType == "" {
		msgType = "text"
	}
	if msgType != "text" {
		return OutgoingOriginExternal
	}
	return d.classifySelfEcho(ownEcho.ChatID, outgoingEchoContent(*ownEcho))
}

// markAndCheckDedup 提取消息 ID，检查有效期内是否已经处理。
func (d *messageDispatcher) markAndCheckDedup(decrypted map[string]any, chat *ChatMessage) bool {
	// msgID 用于本次流程后续判断的msgID
	msgID := extractMessageID(decrypted)
	if msgID == "" {
		// 备用标识：chat_id + text + create_time。
		createTime := "0"
		if // m1、ok 用于本次流程后续判断的m1、ok
		m1, ok := decrypted["1"].(map[string]any); ok {
			if // t、ok 用于本次流程后续判断的t、ok
			t, ok := m1["5"]; ok {
				createTime = toString(t)
			}
		}
		msgID = chat.ChatID + "_" + chat.Text + "_" + createTime
	}

	d.dedupMu.Lock()
	defer d.dedupMu.Unlock()
	// now 用于本次流程后续判断的now
	now := time.Now()
	if // last、ok 用于本次流程后续判断的last、ok
	last, ok := d.processed[msgID]; ok {
		if now.Sub(last) < MessageExpireTime {
			d.logger.Debug("消息已处理过，跳过", "msg_id", truncID(msgID))
			return false
		}
	}
	d.processed[msgID] = now
	if len(d.processed) > ProcessedIDsMaxSize {
		d.cleanupDedupLocked(now)
	}
	return true
}

// cleanupDedupLocked 清理过期去重记录，并在仍超限时删除最旧的一半。
func (d *messageDispatcher) cleanupDedupLocked(now time.Time) {
	// id、timestamp 表示当前遍历过程中的id、timestamp
	for id, timestamp := range d.processed {
		if now.Sub(timestamp) > MessageExpireTime {
			delete(d.processed, id)
		}
	}
	if len(d.processed) <= ProcessedIDsMaxSize {
		return
	}
	// entry 是按时间排序的去重记录临时项。
	type entry struct {
		id string
		at time.Time
	}
	// entries 用于本次流程后续判断的entries
	entries := make([]entry, 0, len(d.processed))
	// id、timestamp 表示当前遍历过程中的id、timestamp
	for id, timestamp := range d.processed {
		entries = append(entries, entry{id: id, at: timestamp})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].at.Before(entries[j].at) })
	// remove 用于本次流程后续判断的remove
	remove := len(entries) / 2
	for // i 用于本次流程后续判断的i
	i := 0; i < remove; i++ {
		delete(d.processed, entries[i].id)
	}
}

// scheduleDebouncedReply 把买家消息累积进该会话的聚合窗口：窗口内连发的多条消息按到达顺序累积，
// 停止输入 MessageAggregateWindow 后统一投递一次；累积达到条数或 rune 上限时立即投递当前全部累积并开启新窗口。
// chat 是已通过去重的单条买家消息；本方法只在锁内做纯内存累积与字段合并，投递一律在锁外进行。
func (d *messageDispatcher) scheduleDebouncedReply(chat ChatMessage) {
	d.debounceMu.Lock()
	// entry 是该会话当前的聚合窗口；不存在时新建，保证 in-flight 守卫按 chat_id 粒度生效。
	entry, ok := d.debounceTimers[chat.ChatID]
	if !ok {
		entry = &debounceEntry{}
		d.debounceTimers[chat.ChatID] = entry
	}
	// 上一轮投递尚未结束：只能继续累积进 pending，禁止并发投递，也不重置为新窗口。
	if entry.flushing {
		entry.pending = append(entry.pending, chat)
		d.debounceMu.Unlock()
		return
	}
	entry.messages = append(entry.messages, chat)
	// 已停止的分发器不再投递：直接清空缓冲并回收窗口，避免账号停止后产生新的投递任务。
	if d.stopped {
		entry.messages = nil
		delete(d.debounceTimers, chat.ChatID)
		d.debounceMu.Unlock()
		return
	}
	// 超限立即投递当前累积的全部消息并开启新窗口，绝不丢弃最旧、绝不整体拒绝。
	if len(entry.messages) >= MessageAggregateMaxParts || windowRuneCount(entry.messages) >= MessageAggregateMaxRunes {
		// batch 是本轮立即投递的全部累积消息；合并后必须把窗口清空以开启新窗口。
		batch := entry.messages
		entry.messages = nil
		// aggregate 是合并后的单条对外投递消息，在锁内完成纯内存字段合并。
		aggregate := d.beginAggregateFlushLocked(entry, batch)
		d.debounceMu.Unlock()
		go d.deliverAggregate(entry, aggregate.ChatID, aggregate)
		return
	}
	// 重新计时：买家仍在连发时推迟投递，把后续消息纳入同一窗口。
	if entry.timer != nil {
		entry.timer.Stop()
	}
	// deadline 是本窗口的代数标记，用于让已被新窗口取代的旧定时器回调放弃投递。
	deadline := time.Now()
	entry.deadline = deadline
	entry.timer = time.AfterFunc(MessageAggregateWindow, func() {
		d.onAggregateWindowElapsed(entry, deadline)
	})
	d.debounceMu.Unlock()
}

// onAggregateWindowElapsed 在聚合窗口到期时把窗口内累积的消息整体取出并投递。
// entry 是窗口所属的会话状态；deadline 是回调创建时的窗口代数，不匹配时说明窗口已被新消息重置。
func (d *messageDispatcher) onAggregateWindowElapsed(entry *debounceEntry, deadline time.Time) {
	d.debounceMu.Lock()
	if entry.deadline != deadline || entry.flushing || len(entry.messages) == 0 {
		d.debounceMu.Unlock()
		return
	}
	// batch 是本窗口累积的全部消息；取出后立即清空窗口，避免同一批消息被重复投递。
	batch := entry.messages
	entry.messages = nil
	// aggregate 是合并后的单条对外投递消息，在锁内完成纯内存字段合并。
	aggregate := d.beginAggregateFlushLocked(entry, batch)
	d.debounceMu.Unlock()
	d.deliverAggregate(entry, aggregate.ChatID, aggregate)
}

// beginAggregateFlushLocked 标记该会话进入 in-flight 状态并合并本轮累积消息。
// 调用方必须持有 debounceMu；entry 是会话状态，batch 是本轮要投递的全部累积消息。
// 返回值是合并后的单条对外消息，其字段口径由 aggregateWindowMessages 决定。
func (d *messageDispatcher) beginAggregateFlushLocked(entry *debounceEntry, batch []ChatMessage) ChatMessage {
	if entry.timer != nil {
		entry.timer.Stop()
		entry.timer = nil
	}
	// 清零代数：任何仍在排队的旧定时器回调都必须因代数不匹配而放弃投递。
	entry.deadline = time.Time{}
	entry.flushing = true
	return aggregateWindowMessages(batch, d.logger)
}

// deliverAggregate 在锁外投递一轮聚合消息，并在本轮结束后按需立即以 pending 开启下一轮。
// entry 是会话状态，chatID 用于核对 map 中的窗口归属；aggregate 是本轮已合并的对外消息。
// 投递期间不得持有 debounceMu，handler、回复服务与数据库 I/O 均在本方法内执行。
func (d *messageDispatcher) deliverAggregate(entry *debounceEntry, chatID string, aggregate ChatMessage) {
	for {
		// accepted 表示本轮是否被账号生命周期接纳；拒绝时账号正在停止，不得无限重放。
		accepted := d.deliverAggregateRound(chatID, aggregate)
		if !accepted {
			d.abandonAggregateFlush(entry, chatID)
			return
		}
		// next 是本轮结束后 pending 中立即可投递的下一批合并消息；hasNext 表示是否仍需继续投递。
		next, hasNext := d.settleAggregateFlush(entry, chatID)
		if !hasNext {
			return
		}
		aggregate = next
	}
}

// deliverAggregateRound 执行单轮投递：业务旁路与自动回复链都在锁外进行。
// chatID 是会话标识，aggregate 是本轮合并后的对外消息；返回值表示本轮是否被账号生命周期接纳。
func (d *messageDispatcher) deliverAggregateRound(chatID string, aggregate ChatMessage) bool {
	// ctx、finish、ok 分别是本轮投递任务的上下文、释放函数及生命周期接纳结果。
	ctx, finish, ok := d.beginTask()
	if !ok {
		// 生命周期拒绝说明账号正在停止：本轮消息不再重放，避免对已停止账号产生无限重试。
		d.logger.Warn("聚合投递被账号生命周期拒绝", "chat_id", chatID, "parts", len(aggregate.Parts))
		return false
	}
	defer finish()
	// 聚合回复链路的日志统一带账号与会话，回复决策与发送失败无需再逐条补参。
	ctx = logging.With(ctx, slog.String("account", d.cookieID), slog.String("chat_id", chatID), slog.String("item_id", aggregate.ItemID))
	// handler 保存当前可选业务处理器；旧集成不实现聊天旁路时保持兼容。
	handler := d.currentHandler()
	if handler != nil {
		// err 保存聊天旁路处理错误；失败时本轮不再进入自动回复链，避免基于未落库事实回复。
		if err := handler.HandleChatMessage(ctx, aggregate); err != nil {
			d.logger.ErrorContext(ctx, "处理聊天消息失败", "err", err)
			return true
		}
	}
	if d.reply != nil && d.canAutoReply(ctx, aggregate) {
		// err 保存自动回复链错误；失败仅记录日志，不影响下一轮聚合。
		if err := d.reply.Handle(ctx, aggregate); err != nil {
			d.logger.ErrorContext(ctx, "处理自动回复失败", "err", err)
		}
	} else if d.buyerAssistant != nil {
		// 双身份互斥：只有未进入卖家自动回复链的消息才交给买家采购助手，且其内部仍会复核 account_role='buyer'。
		if err := d.buyerAssistant.HandleIncoming(ctx, aggregate); err != nil {
			d.logger.Warn("买家采购助手处理入站失败", "chat_id", chatID)
		}
	}
	return true
}

// abandonAggregateFlush 在生命周期拒绝投递时在锁内收尾：清空该会话的 pending 与 in-flight 守卫，
// 并在窗口仍属于本 entry 时回收它，避免会话永久卡在不可投递状态。
// entry 是会话状态，chatID 用于核对 map 中的窗口归属；本方法只做纯内存清理，不触发任何投递。
func (d *messageDispatcher) abandonAggregateFlush(entry *debounceEntry, chatID string) {
	d.debounceMu.Lock()
	defer d.debounceMu.Unlock()
	if len(entry.pending) > 0 {
		// 账号正在停止且无法投递：记录被放弃的消息条数，不记录正文，避免泄露买家内容。
		d.logger.Warn("账号停止时放弃未投递的聚合缓冲", "chat_id", chatID, "dropped", len(entry.pending))
	}
	entry.pending = nil
	entry.messages = nil
	entry.flushing = false
	if entry.timer != nil {
		entry.timer.Stop()
		entry.timer = nil
	}
	entry.deadline = time.Time{}
	// current 是 map 中该会话当前的窗口；只有仍指向本 entry 时才回收，避免误删 stop 之后重建的窗口。
	if current, ok := d.debounceTimers[chatID]; ok && current == entry {
		delete(d.debounceTimers, chatID)
	}
}

// settleAggregateFlush 在锁内结束本轮投递：pending 非空时按聚合上限切出下一批并保持 in-flight 守卫，
// 否则清除守卫并在窗口仍属于本 entry 时回收它。
// entry 是会话状态，chatID 用于核对 map 中的窗口归属；返回值是下一批合并消息与是否仍需继续投递。
func (d *messageDispatcher) settleAggregateFlush(entry *debounceEntry, chatID string) (ChatMessage, bool) {
	d.debounceMu.Lock()
	defer d.debounceMu.Unlock()
	// current 是 map 中该会话当前的窗口；stop 会重建整张表，因此不再指向本 entry 说明账号已停止。
	current, stillOwned := d.debounceTimers[chatID]
	if !stillOwned || current != entry {
		// stop 之后不得再从 pending 起新轮次投递：清空缓冲并解除守卫，本轮到此为止。
		entry.pending = nil
		entry.messages = nil
		entry.flushing = false
		return ChatMessage{}, false
	}
	if len(entry.pending) > 0 {
		// batch 是 pending 中满足条数与 rune 上限的最长前缀；剩余部分留给再下一轮，绝不丢弃。
		batch := takeAggregateBatch(entry.pending)
		entry.pending = entry.pending[len(batch):]
		// 保持 in-flight 守卫：本轮未结束前新到达的消息继续进入 pending，禁止并发投递。
		entry.flushing = true
		return aggregateWindowMessages(batch, d.logger), true
	}
	entry.flushing = false
	// 走到这里说明 map 仍指向本 entry，可以安全回收。
	delete(d.debounceTimers, chatID)
	return ChatMessage{}, false
}

// stop 取消所有聚合定时器并清空未投递的累积与 pending 缓冲，不持锁等待回调任务；
// pending 在 stop 时必须一并清空且不得触发投递；回调任务由 Account lifecycle 等待。
// stop 可重复调用；停止后的调度只累积不投递，避免账号停止后仍产生新的投递任务。
func (d *messageDispatcher) stop() {
	d.debounceMu.Lock()
	defer d.debounceMu.Unlock()
	d.stopped = true
	// entry 表示当前遍历过程中的一个会话聚合窗口。
	for _, entry := range d.debounceTimers {
		if entry.timer != nil {
			entry.timer.Stop()
			entry.timer = nil
		}
		// 清零代数让仍在排队的旧定时器回调放弃投递；清空缓冲保证 stop 之后不再触发任何投递。
		entry.deadline = time.Time{}
		entry.messages = nil
		entry.pending = nil
	}
	d.debounceTimers = make(map[string]*debounceEntry)
}
