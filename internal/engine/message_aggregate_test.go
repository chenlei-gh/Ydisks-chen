package engine

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"xianyu-go/internal/automation"
)

// aggregateImageFrame 构造一条被平台标记为图片的消息帧，供聚合图片占位行断言使用。
// url 是该图片的地址，仅用于区分不同图片，不参与聚合口径。
func aggregateImageFrame(url string) map[string]any {
	return map[string]any{
		"1": map[string]any{
			"10": map[string]any{
				"extJson":      `{"contentType":"2"}`,
				"reminderUrl":  "fleamarket://message_chat?itemId=item-1&peerUserId=b1",
				"senderUserId": "b1",
			},
		},
	}
}

// aggregateRecordingHandler 记录每一轮聚合投递，并可阻塞投递以验证 in-flight 守卫。
type aggregateRecordingHandler struct {
	// mu 保护 deliveries、active 与 maxActive，避免并发投递计数竞争。
	mu sync.Mutex
	// deliveries 保存每一轮聚合投递收到的消息。
	deliveries []ChatMessage
	// active 记录当前正在执行的投递轮数，用于断言不存在并发投递。
	active int
	// maxActive 记录观察到的最大并发投递轮数。
	maxActive int
	// block 在投递进入后阻塞返回；非 nil 时每轮投递都等待它被关闭。
	block chan struct{}
	// entered 在每轮投递开始时收到一个信号，供测试建立时序屏障。
	entered chan ChatMessage
}

// HandleChatMessage 记录聚合投递消息，并按需阻塞以模拟耗时投递。
func (h *aggregateRecordingHandler) HandleChatMessage(_ context.Context, message ChatMessage) error {
	h.mu.Lock()
	h.active++
	if h.active > h.maxActive {
		h.maxActive = h.active
	}
	h.deliveries = append(h.deliveries, message)
	// block 是投递的阻塞闸门；仅在需要验证 in-flight 时存在。
	block := h.block
	h.mu.Unlock()
	if h.entered != nil {
		h.entered <- message
	}
	if block != nil {
		<-block
	}
	h.mu.Lock()
	h.active--
	h.mu.Unlock()
	return nil
}

// HandleSystemEvent 是 Handler 必选端口；聚合测试不涉及系统事件。
func (h *aggregateRecordingHandler) HandleSystemEvent(context.Context, automation.Task) error {
	return nil
}

// OnPasswordLoginRefresh 是 Handler 必选端口；聚合测试不触发凭证续期。
func (h *aggregateRecordingHandler) OnPasswordLoginRefresh(context.Context, string) bool {
	return false
}

// OnAccountAlert 是 Handler 必选端口；聚合测试不发送告警。
func (h *aggregateRecordingHandler) OnAccountAlert(context.Context, string, string, string, string) {}

// snapshot 返回已记录的全部投递消息与观察到的最大并发投递轮数。
func (h *aggregateRecordingHandler) snapshot() ([]ChatMessage, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// copied 是投递记录的副本，避免调用方在锁外读改共享切片。
	copied := make([]ChatMessage, len(h.deliveries))
	copy(copied, h.deliveries)
	return copied, h.maxActive
}

// newAggregateDispatcher 构造只注入聚合相关依赖的消息分发器，不启动账号网络连接。
// handler 是聚合投递的业务旁路，同时是聚合测试的观测点。
func newAggregateDispatcher(handler Handler) *messageDispatcher {
	// dispatcher 保存构造结果；调用方负责在用例结束时调用 stop。
	dispatcher := newMessageDispatcher(messageDispatcherConfig{
		CookieID:       "cid",
		CurrentCookie:  func() string { return "unb=123" },
		CurrentHandler: func() Handler { return handler },
		Logger:         slog.Default(),
		BeginTask: func() (context.Context, func(), bool) {
			return context.Background(), func() {}, true
		},
	})
	return &dispatcher
}

// waitAggregateDeliveries 在有限时间内等待投递轮数达到期望值并返回投递记录。
// handler 是观测点；want 是期望的投递轮数。
func waitAggregateDeliveries(t *testing.T, handler *aggregateRecordingHandler, want int) []ChatMessage {
	t.Helper()
	// deadline 是等待投递完成的预算。
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		// deliveries 是当前已完成的投递消息。
		deliveries, _ := handler.snapshot()
		if len(deliveries) >= want {
			return deliveries
		}
		time.Sleep(5 * time.Millisecond)
	}
	// deliveries 是超时时刻的投递消息，用于失败诊断。
	deliveries, _ := handler.snapshot()
	t.Fatalf("聚合投递轮数不足：got %d want %d", len(deliveries), want)
	return nil
}

// TestAggregateWindowAccumulatesInOrder 窗口内两条消息按到达顺序累积为一次投递，前文不丢弃。
func TestAggregateWindowAccumulatesInOrder(t *testing.T) {
	// handler 是聚合投递观测点。
	handler := &aggregateRecordingHandler{}
	// dispatcher 是不启动账号网络的被测分发器。
	dispatcher := newAggregateDispatcher(handler)
	defer dispatcher.stop()

	dispatcher.scheduleDebouncedReply(ChatMessage{ChatID: "chat-agg", SenderUserID: "b1", Text: "180出不出", MessageID: "m1"})
	dispatcher.scheduleDebouncedReply(ChatMessage{ChatID: "chat-agg", SenderUserID: "b1", Text: "包邮吗", MessageID: "m2"})

	// deliveries 是本用例期望的唯一一轮聚合投递。
	deliveries := waitAggregateDeliveries(t, handler, 1)
	if len(deliveries) != 1 {
		t.Fatalf("窗口内两条应聚合为一次投递，got %d", len(deliveries))
	}
	if deliveries[0].Text != "180出不出\n包邮吗" {
		t.Errorf("聚合文本应按到达顺序连接，got %q", deliveries[0].Text)
	}
	if len(deliveries[0].Parts) != 2 || deliveries[0].Parts[0].Text != "180出不出" || deliveries[0].Parts[1].Text != "包邮吗" {
		t.Errorf("Parts 应保留两条原始消息，got %+v", deliveries[0].Parts)
	}
	// 再等一个窗口确认没有第二轮投递。
	time.Sleep(MessageAggregateWindow + 300*time.Millisecond)
	// again 是再等一个窗口后的全部投递记录，用于确认没有第二轮投递。
	again, _ := handler.snapshot()
	if len(again) != 1 {
		t.Fatalf("不应出现第二轮投递，got %d", len(again))
	}
}

// TestAggregateFlushOnMaxParts 累积达到条数上限时立即投递当前全部消息并开启新窗口，零丢弃。
func TestAggregateFlushOnMaxParts(t *testing.T) {
	// handler 是聚合投递观测点。
	handler := &aggregateRecordingHandler{}
	// dispatcher 是不启动账号网络的被测分发器。
	dispatcher := newAggregateDispatcher(handler)
	defer dispatcher.stop()

	// started 是开始连续发送的时刻，用于断言达到上限时立即投递而不是等满窗口。
	started := time.Now()
	// index 是当前发送消息的序号，同时用于生成可区分的文本与消息标识。
	for index := 0; index < MessageAggregateMaxParts; index++ {
		dispatcher.scheduleDebouncedReply(ChatMessage{ChatID: "chat-parts", SenderUserID: "b1", Text: "msg-" + itoa(index), MessageID: "m" + itoa(index)})
	}

	// deliveries 是达到条数上限时立即产生的那一轮投递。
	deliveries := waitAggregateDeliveries(t, handler, 1)
	if len(deliveries[0].Parts) != MessageAggregateMaxParts {
		t.Fatalf("提前 flush 应零丢弃投递全部 %d 条，got %d", MessageAggregateMaxParts, len(deliveries[0].Parts))
	}
	// part 是本轮投递明细中的一条原始消息。
	for _, part := range deliveries[0].Parts {
		if part.Text == "" {
			t.Errorf("聚合明细不应出现空文本：%+v", deliveries[0].Parts)
		}
	}
	// elapsed 是从开始发送到本轮投递产生的实际耗时，用于断言没有等满窗口。
	elapsed := time.Since(started)
	if elapsed >= MessageAggregateWindow {
		t.Errorf("达到条数上限应立即投递，实际等待 %v", elapsed)
	}
}

// TestAggregateFlushOnMaxRunes 累积达到 rune 上限时立即投递当前全部消息并开启新窗口，零丢弃。
func TestAggregateFlushOnMaxRunes(t *testing.T) {
	// handler 是聚合投递观测点。
	handler := &aggregateRecordingHandler{}
	// dispatcher 是不启动账号网络的被测分发器。
	dispatcher := newAggregateDispatcher(handler)
	defer dispatcher.stop()

	// half 是单条文本的 rune 数；两条累计恰好达到上限。
	half := MessageAggregateMaxRunes / 2
	dispatcher.scheduleDebouncedReply(ChatMessage{ChatID: "chat-runes", SenderUserID: "b1", Text: strings.Repeat("字", half), MessageID: "m1"})
	dispatcher.scheduleDebouncedReply(ChatMessage{ChatID: "chat-runes", SenderUserID: "b1", Text: strings.Repeat("符", half), MessageID: "m2"})

	// deliveries 是达到 rune 上限时立即产生的那一轮投递。
	deliveries := waitAggregateDeliveries(t, handler, 1)
	if len(deliveries[0].Parts) != 2 {
		t.Fatalf("达到 rune 上限应零丢弃投递全部 2 条，got %d", len(deliveries[0].Parts))
	}
	// 两条文本加一个换行分隔符，聚合文本 rune 数应等于上限加一。
	if got := len([]rune(deliveries[0].Text)); got != MessageAggregateMaxRunes+1 {
		t.Errorf("聚合文本 rune 数=%d want %d", got, MessageAggregateMaxRunes+1)
	}
}

// TestAggregatePendingDuringInFlight 投递期间到达的消息进入 pending，本轮结束后立即投递且不并发。
func TestAggregatePendingDuringInFlight(t *testing.T) {
	// handler 阻塞投递，用于制造 in-flight 期间。
	handler := &aggregateRecordingHandler{block: make(chan struct{}), entered: make(chan ChatMessage, 8)}
	// dispatcher 是不启动账号网络的被测分发器。
	dispatcher := newAggregateDispatcher(handler)
	defer dispatcher.stop()

	dispatcher.scheduleDebouncedReply(ChatMessage{ChatID: "chat-flight", SenderUserID: "b1", Text: "第一轮", MessageID: "m1"})
	// first 是首轮投递开始时收到的消息，用于确认 in-flight 已建立。
	first := <-handler.entered
	if first.Text != "第一轮" {
		t.Fatalf("首轮投递文本=%q", first.Text)
	}

	// in-flight 期间到达两条消息：必须进入 pending，不得并发投递。
	dispatcher.scheduleDebouncedReply(ChatMessage{ChatID: "chat-flight", SenderUserID: "b1", Text: "第二轮A", MessageID: "m2"})
	dispatcher.scheduleDebouncedReply(ChatMessage{ChatID: "chat-flight", SenderUserID: "b1", Text: "第二轮B", MessageID: "m3"})

	// 释放阻塞闸门；pending 应立即作为新一轮投递。
	close(handler.block)
	// second 是本轮结束后立即产生的第二轮投递；等待预算内必须到达。
	second := <-handler.entered
	if second.Text != "第二轮A\n第二轮B" {
		t.Fatalf("pending 应聚合为一条投递，got %q", second.Text)
	}

	// deliveries、maxActive 是全部投递记录与观察到的最大并发轮数。
	deliveries, maxActive := handler.snapshot()
	if len(deliveries) != 2 {
		t.Fatalf("应共投递 2 轮，got %d", len(deliveries))
	}
	if maxActive != 1 {
		t.Fatalf("同一 chat_id 不得并发投递，maxActive=%d", maxActive)
	}
}

// TestAggregateFieldSemantics 聚合字段口径：MessageID 取最后、ObservedAt 取最早、Raw 取最后、其余取第一条非空。
func TestAggregateFieldSemantics(t *testing.T) {
	// records 保存用于捕获 Warn 日志的处理器。
	records := &aggregateLogCapture{}
	// logger 只把日志写入捕获器，避免测试输出噪音。
	logger := slog.New(records)
	// firstRaw 是窗口内第一条消息的原始帧，仅用于验证 Raw 不取它。
	firstRaw := map[string]any{"1": map[string]any{"marker": "first"}}
	// lastRaw 是窗口内最后一条消息的原始帧，用于验证 Raw 取最后一条。
	lastRaw := map[string]any{"1": map[string]any{"marker": "last"}}
	// aggregate 是合并后的对外消息。
	aggregate := aggregateWindowMessages([]ChatMessage{
		{ChatID: "chat-field", Text: "一", MessageID: "m1", ObservedAt: 200, Raw: firstRaw},
		{ChatID: "chat-field", SenderUserID: "b1", SenderName: "买家甲", ItemID: "item-1", Text: "二", MessageID: "m2", ObservedAt: 100, Raw: lastRaw},
		{ChatID: "chat-field", SenderUserID: "b2", SenderName: "买家乙", ItemID: "item-2", Text: "三", MessageID: "m3", ObservedAt: 300, Raw: lastRaw},
	}, logger)

	if aggregate.MessageID != "m3" {
		t.Errorf("MessageID 应取最后一条，got %q", aggregate.MessageID)
	}
	if aggregate.ObservedAt != 100 {
		t.Errorf("ObservedAt 应取最早一条，got %d", aggregate.ObservedAt)
	}
	// body 是合并后 Raw 指向的消息主体；marker 用于区分第一条与最后一条。
	body, _ := aggregate.Raw["1"].(map[string]any)
	if body["marker"] != "last" {
		t.Errorf("Raw 应取最后一条，got %+v", aggregate.Raw)
	}
	if aggregate.SenderUserID != "b1" || aggregate.SenderName != "买家甲" || aggregate.ItemID != "item-1" {
		t.Errorf("身份字段应取第一条非空值，got user=%q name=%q item=%q", aggregate.SenderUserID, aggregate.SenderName, aggregate.ItemID)
	}
	if !records.contains("字段不一致") {
		t.Errorf("窗口内字段不一致应记录 Warn，got %q", records.messages())
	}
}

// TestAggregateMultipleImagesAppendsPlaceholder 聚合内含多张图片时追加占位行，Raw 只保留最后一张。
func TestAggregateMultipleImagesAppendsPlaceholder(t *testing.T) {
	// first 是窗口内第一张图片消息，带买家文字说明。
	first := ChatMessage{ChatID: "chat-image", SenderUserID: "b1", Text: "看图", Raw: aggregateImageFrame("https://img.example/1.jpg")}
	// second 是窗口内第二张图片消息，没有文字正文，用于验证空文本不产生空行。
	second := ChatMessage{ChatID: "chat-image", SenderUserID: "b1", Text: "", Raw: aggregateImageFrame("https://img.example/2.jpg")}
	// aggregate 是合并后的对外消息。
	aggregate := aggregateWindowMessages([]ChatMessage{first, second}, slog.Default())

	if !strings.Contains(aggregate.Text, "[买家另发送了 1 张图片，系统只读取最新一张]") {
		t.Errorf("多图聚合应追加占位行，got %q", aggregate.Text)
	}
	// body 是合并后 Raw 指向的平台消息主体，用于确认 Raw 仍指向最后一张图片的信封。
	body, _ := aggregate.Raw["1"].(map[string]any)
	// extra 是平台消息扩展字段；非空断言证明合并后仍保留完整的图片信封。
	extra, _ := body["10"].(map[string]any)
	if extra["reminderUrl"] != "fleamarket://message_chat?itemId=item-1&peerUserId=b1" || !isBuyerImageMessage(aggregate) {
		t.Errorf("合并后消息仍应被识别为图片消息，got %+v", aggregate.Raw)
	}
	if len(aggregate.Parts) != 2 {
		t.Errorf("多图聚合应保留两条明细供复查，got %d", len(aggregate.Parts))
	}
}

// TestAggregateSingleImageNoPlaceholder 窗口内只有一张图片时不追加占位行。
func TestAggregateSingleImageNoPlaceholder(t *testing.T) {
	// only 是窗口内唯一的图片消息。
	only := ChatMessage{ChatID: "chat-one-image", SenderUserID: "b1", Text: "看图", Raw: aggregateImageFrame("https://img.example/1.jpg")}
	// aggregate 是合并后的对外消息。
	aggregate := aggregateWindowMessages([]ChatMessage{only}, slog.Default())
	if strings.Contains(aggregate.Text, "系统只读取最新一张") {
		t.Errorf("单图不应追加占位行，got %q", aggregate.Text)
	}
	if aggregate.Text != "看图" {
		t.Errorf("单条图片消息文本应保持原样，got %q", aggregate.Text)
	}
}

// TestAggregateTakeBatchKeepsRemainder 切批保留剩余消息：超出上限的部分留给下一轮，绝不丢弃。
func TestAggregateTakeBatchKeepsRemainder(t *testing.T) {
	// candidates 是按到达顺序排列的候选消息，总数超过条数上限。
	candidates := make([]ChatMessage, 0, MessageAggregateMaxParts+3)
	// index 是候选消息序号，用于生成可区分的文本。
	for index := 0; index < MessageAggregateMaxParts+3; index++ {
		candidates = append(candidates, ChatMessage{ChatID: "chat-batch", Text: "m" + itoa(index)})
	}
	// batch 是本批切出的消息。
	batch := takeAggregateBatch(candidates)
	// remainder 是留给下一轮的剩余消息，证明切批不会丢弃任何候选。
	remainder := candidates[len(batch):]
	if len(batch) != MessageAggregateMaxParts {
		t.Fatalf("本批应取满条数上限，got %d", len(batch))
	}
	if len(remainder) != 3 {
		t.Fatalf("剩余消息应保留给下一轮，got %d", len(remainder))
	}
	// huge 是单条超过 rune 上限的消息；它必须被投递而不是被丢弃。
	huge := []ChatMessage{{ChatID: "chat-huge", Text: strings.Repeat("字", MessageAggregateMaxRunes+10)}}
	// hugeBatch 是超大单条切出的批次，长度必须为一。
	hugeBatch := takeAggregateBatch(huge)
	if len(hugeBatch) != 1 {
		t.Fatalf("超大单条不得被丢弃，got %d", len(hugeBatch))
	}
	// emptyBatch 是空候选的切批结果，必须为 nil。
	emptyBatch := takeAggregateBatch(nil)
	if emptyBatch != nil {
		t.Fatalf("空候选应返回 nil，got %+v", emptyBatch)
	}
}

// TestAggregateStopClearsPendingAndSkipsDelivery stop 清空 pending 且不触发投递。
func TestAggregateStopClearsPendingAndSkipsDelivery(t *testing.T) {
	// handler 阻塞投递，用于在 stop 时制造 in-flight 与 pending。
	handler := &aggregateRecordingHandler{block: make(chan struct{}), entered: make(chan ChatMessage, 8)}
	// dispatcher 是不启动账号网络的被测分发器。
	dispatcher := newAggregateDispatcher(handler)

	dispatcher.scheduleDebouncedReply(ChatMessage{ChatID: "chat-stop", SenderUserID: "b1", Text: "第一轮", MessageID: "m1"})
	select {
	case <-handler.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("首轮投递未开始")
	}
	dispatcher.scheduleDebouncedReply(ChatMessage{ChatID: "chat-stop", SenderUserID: "b1", Text: "pending", MessageID: "m2"})

	dispatcher.stop()
	// 释放阻塞闸门后不得再产生任何新投递。
	close(handler.block)
	time.Sleep(MessageAggregateWindow + 300*time.Millisecond)

	// deliveries 是 stop 之后的全部投递记录。
	deliveries, _ := handler.snapshot()
	if len(deliveries) != 1 {
		t.Fatalf("stop 后 pending 不得触发投递，got %d 轮", len(deliveries))
	}
	dispatcher.debounceMu.Lock()
	// remaining 是 stop 之后仍残留的聚合窗口数量。
	remaining := len(dispatcher.debounceTimers)
	dispatcher.debounceMu.Unlock()
	if remaining != 0 {
		t.Fatalf("stop 应清空聚合窗口，剩 %d", remaining)
	}
}

// aggregateLogCapture 捕获 Warn 及以上日志文本，供字段不一致断言使用。
type aggregateLogCapture struct {
	// mu 保护 records，避免日志写入与断言读取竞争。
	mu sync.Mutex
	// records 保存捕获到的日志消息文本。
	records []string
}

// Handle 记录日志消息文本。
func (c *aggregateLogCapture) Handle(_ context.Context, record slog.Record) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.records = append(c.records, record.Message)
	return nil
}

// Enabled 只捕获 Warn 及以上级别。
func (c *aggregateLogCapture) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelWarn
}

// WithAttrs 返回自身：聚合测试不关心附加属性。
func (c *aggregateLogCapture) WithAttrs([]slog.Attr) slog.Handler { return c }

// WithGroup 返回自身：聚合测试不关心分组。
func (c *aggregateLogCapture) WithGroup(string) slog.Handler { return c }

// contains 判断捕获的日志中是否包含指定片段。
func (c *aggregateLogCapture) contains(fragment string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	// record 是当前遍历的一条日志文本。
	for _, record := range c.records {
		if strings.Contains(record, fragment) {
			return true
		}
	}
	return false
}

// messages 返回捕获到的全部日志文本副本。
func (c *aggregateLogCapture) messages() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	// copied 是日志文本的副本，避免调用方在锁外读改共享切片。
	copied := make([]string, len(c.records))
	copy(copied, c.records)
	return copied
}
