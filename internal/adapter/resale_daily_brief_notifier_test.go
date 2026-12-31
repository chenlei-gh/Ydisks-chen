package adapter

import (
	"context"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/notify"
)

// briefNotifierFakeRepo 是简报通知测试专用的通知仓储桩：实现全部 8 个基础 Repository 方法
// 与可选 UserChannels 能力，捕获入队输入以断言幂等键与事件字段，不触达真实投递。
type briefNotifierFakeRepo struct {
	// channels 是 UserChannels 返回的启用渠道行集合。
	channels []db.NotificationChannel
	// enqueued 累计每次 EnqueueOutbox 收到的消息批次。
	enqueued [][]db.NotificationOutboxInput
	// accountCalls 记录 AccountChannels 被调用次数，断言用户级简报绝不走账号渠道查询。
	accountCalls int
}

// AccountChannels 记录调用并返回空切片；用户级简报路径绝不应触达账号渠道查询。
func (f *briefNotifierFakeRepo) AccountChannels(context.Context, string) ([]db.NotificationChannel, error) {
	f.accountCalls++
	return []db.NotificationChannel{}, nil
}

// EnqueueOutbox 捕获入队消息，供测试断言幂等键、事件类型与正文格式。
func (f *briefNotifierFakeRepo) EnqueueOutbox(_ context.Context, messages []db.NotificationOutboxInput) error {
	f.enqueued = append(f.enqueued, append([]db.NotificationOutboxInput(nil), messages...))
	return nil
}

// ClaimOutbox 是接口要求的桩实现；简报测试不消费 outbox。
func (f *briefNotifierFakeRepo) ClaimOutbox(context.Context, string, time.Time, int) ([]db.NotificationOutboxMessage, error) {
	return nil, nil
}

// GetChannel 是接口要求的桩实现。
func (f *briefNotifierFakeRepo) GetChannel(context.Context, int64) (*db.NotificationChannel, error) {
	return nil, nil
}

// CompleteOutbox 是接口要求的桩实现。
func (f *briefNotifierFakeRepo) CompleteOutbox(context.Context, int64, string) (bool, error) {
	return false, nil
}

// MarkOutboxUncertain 是接口要求的桩实现。
func (f *briefNotifierFakeRepo) MarkOutboxUncertain(context.Context, int64, string, string) (bool, error) {
	return false, nil
}

// RetryOutbox 是接口要求的桩实现。
func (f *briefNotifierFakeRepo) RetryOutbox(context.Context, int64, string, string, int64, bool) (bool, error) {
	return false, nil
}

// GetSetting 是接口要求的桩实现。
func (f *briefNotifierFakeRepo) GetSetting(context.Context, string) (string, error) {
	return "", nil
}

// UserChannels 返回配置的模拟渠道行，供用户级入选路径消费。
func (f *briefNotifierFakeRepo) UserChannels(context.Context, int64) ([]db.NotificationChannel, error) {
	return f.channels, nil
}

// TestResaleDailyBriefNotifierNilSafety 验证未装配发送器与 nil 接收者都静默跳过投递并返回 (0, nil)，
// 且构造器在未装配时仍返回非 nil 适配器指针。
func TestResaleDailyBriefNotifierNilSafety(t *testing.T) {
	// ctx 控制通知调用的生命周期。
	ctx := context.Background()
	// notifier 是未装配发送器的适配器，构造器必须仍返回非 nil 指针。
	notifier := NewResaleDailyBriefNotifier(nil)
	if notifier == nil {
		t.Fatalf("未装配发送器时构造器仍必须返回非 nil 适配器")
	}
	// count、notifyErr 是跳过投递时的入选渠道数与失败原因。
	count, notifyErr := notifier.NotifyDailyBrief(ctx, 42, "标题", "正文", "2025-01-01")
	if notifyErr != nil || count != 0 {
		t.Fatalf("未装配发送器必须静默跳过: count=%d err=%v", count, notifyErr)
	}
	// nilReceiver 模拟组合根传入 typed-nil 的极端形态。
	var nilReceiver *ResaleDailyBriefNotifier
	// nilCount、nilErr 是 nil 接收者调用的入选渠道数与失败原因。
	nilCount, nilErr := nilReceiver.NotifyDailyBrief(ctx, 42, "标题", "正文", "2025-01-01")
	if nilErr != nil || nilCount != 0 {
		t.Fatalf("nil 接收者必须静默跳过: count=%d err=%v", nilCount, nilErr)
	}
}

// TestResaleDailyBriefNotifierFakeChannelEnqueue 验证单渠道入选时的事件类型、幂等键、正文格式，
// 并断言用户级简报绝不查询账号渠道。
func TestResaleDailyBriefNotifierFakeChannelEnqueue(t *testing.T) {
	// ctx 控制通知调用的生命周期。
	ctx := context.Background()
	// repo 是配置了一个订阅简报事件渠道的桩仓储。
	repo := &briefNotifierFakeRepo{channels: []db.NotificationChannel{
		{ID: 7, Name: "简报渠道", Type: "webhook", EventTypes: "resale_daily_brief", UserID: 42},
	}}
	// briefNotifier 是被测适配器，底层使用桩仓储构造的通知器。
	briefNotifier := NewResaleDailyBriefNotifier(notify.NewWithRepository("cid", repo, nil))
	// count、notifyErr 是入选渠道数与入队失败原因。
	count, notifyErr := briefNotifier.NotifyDailyBrief(ctx, 42, "今日经营简报", "正文内容", "2025-01-01")
	if notifyErr != nil {
		t.Fatalf("简报通知入队失败: %v", notifyErr)
	}
	if count != 1 {
		t.Fatalf("单渠道入选应返回 1，实际 %d", count)
	}
	if repo.accountCalls != 0 {
		t.Fatalf("用户级简报绝不调用账号渠道查询，实际 %d 次", repo.accountCalls)
	}
	if len(repo.enqueued) != 1 || len(repo.enqueued[0]) != 1 {
		t.Fatalf("应恰好入队一批一条消息: %#v", repo.enqueued)
	}
	// message 是捕获的 outbox 输入，用于核对事件类型、幂等键与正文。
	message := repo.enqueued[0][0]
	if message.ChannelID != 7 {
		t.Fatalf("消息必须发往入选渠道 7，实际 %d", message.ChannelID)
	}
	if message.EventType != "resale_daily_brief" {
		t.Fatalf("事件类型必须是 resale_daily_brief，实际 %q", message.EventType)
	}
	if message.IdempotencyKey != "daily_brief:2025-01-01" {
		t.Fatalf("幂等键必须是 daily_brief:<runKey>，实际 %q", message.IdempotencyKey)
	}
	if !strings.HasPrefix(message.Body, "【转卖每日简报】 今日经营简报") {
		t.Fatalf("正文首行必须携带简报标签与标题，实际 %q", message.Body)
	}
	if strings.Contains(message.Body, "账号:") {
		t.Fatalf("用户级简报正文不得携带账号行: %q", message.Body)
	}
	if !strings.Contains(message.Body, "正文内容") {
		t.Fatalf("正文必须包含简报内容: %q", message.Body)
	}
}

// TestResaleDailyBriefNotifierNoChannels 验证没有启用渠道时返回 (0, nil) 且不入队任何消息。
func TestResaleDailyBriefNotifierNoChannels(t *testing.T) {
	// ctx 控制通知调用的生命周期。
	ctx := context.Background()
	// repo 是没有配置任何渠道的桩仓储。
	repo := &briefNotifierFakeRepo{}
	// briefNotifier 是被测适配器。
	briefNotifier := NewResaleDailyBriefNotifier(notify.NewWithRepository("cid", repo, nil))
	// count、notifyErr 是无渠道时的入选渠道数与失败原因。
	count, notifyErr := briefNotifier.NotifyDailyBrief(ctx, 42, "标题", "正文", "run-x")
	if notifyErr != nil || count != 0 {
		t.Fatalf("无渠道必须返回 (0, nil): count=%d err=%v", count, notifyErr)
	}
	if len(repo.enqueued) != 0 {
		t.Fatalf("无渠道时不得入队任何消息: %#v", repo.enqueued)
	}
}

// TestResaleDailyBriefNotifierOutboxIdempotency 用真实临时 SQLite 验证重复 runKey 不新增 outbox 行、
// 返回值恒为入选渠道数（已受理语义而非新增行数），新 runKey 正常新增一行。
// 去重断言采用 ClaimOutbox 两轮领取法：首轮领取置 30 秒租约，重复幂等键不产生可领取新行。
func TestResaleDailyBriefNotifierOutboxIdempotency(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 控制造数与通知调用的生命周期。
	ctx := context.Background()
	// userID 是简报归属的本地用户。
	userID := seedResaleAdapterUser(t, store, "brief-notify-user")
	// cookieID 是归属该用户的闲鱼账号，用于建立通知绑定。
	cookieID := "brief-notify-cookie"
	// ownErr 是创建账号归属行的失败原因。
	ownErr := store.Cookies.CreateOwned(ctx, cookieID, "cookie-value", userID)
	if ownErr != nil {
		t.Fatalf("创建账号归属失败: %v", ownErr)
	}
	// channelID、channelErr 是订阅简报事件的渠道主键与创建失败原因。
	channelID, channelErr := store.Notifications.CreateChannel(ctx, &db.NotificationChannelRow{
		Name: "简报渠道", Type: "webhook", Config: "{}", EventTypes: "resale_daily_brief", Enabled: true, UserID: userID,
	})
	if channelErr != nil {
		t.Fatalf("创建通知渠道失败: %v", channelErr)
	}
	// bindErr 是启用账号-渠道绑定的失败原因。
	bindErr := store.Notifications.SetSingleBinding(ctx, cookieID, channelID, true)
	if bindErr != nil {
		t.Fatalf("绑定通知渠道失败: %v", bindErr)
	}
	// briefNotifier 是被测适配器，底层使用真实数据库通知仓储；不启动 outbox worker，避免与测试领取竞争。
	briefNotifier := NewResaleDailyBriefNotifier(notify.New(cookieID, store, nil))
	// firstCount、firstErr 是首次投递简报的入选渠道数与失败原因。
	firstCount, firstErr := briefNotifier.NotifyDailyBrief(ctx, userID, "今日经营简报", "正文内容", "2025-01-01")
	if firstErr != nil || firstCount != 1 {
		t.Fatalf("首次投递应入选 1 个渠道: count=%d err=%v", firstCount, firstErr)
	}
	// firstClaim、firstClaimErr 是首轮领取的消息与失败原因；领取会置 30 秒租约，后续轮次不会重复领到。
	firstClaim, firstClaimErr := store.Notifications.ClaimOutbox(ctx, "brief-token-1", time.Now(), 10)
	if firstClaimErr != nil {
		t.Fatalf("首轮领取 outbox 失败: %v", firstClaimErr)
	}
	if len(firstClaim) != 1 {
		t.Fatalf("首次投递应恰好入队 1 行，实际领取 %d 行", len(firstClaim))
	}
	if firstClaim[0].EventType != "resale_daily_brief" {
		t.Fatalf("outbox 事件类型必须是 resale_daily_brief，实际 %q", firstClaim[0].EventType)
	}
	// repeatCount、repeatErr 是同 runKey 重复投递的入选渠道数与失败原因；
	// 返回值是已受理语义（仍为渠道数 1），不是新增行数 0。
	repeatCount, repeatErr := briefNotifier.NotifyDailyBrief(ctx, userID, "今日经营简报", "正文内容", "2025-01-01")
	if repeatErr != nil || repeatCount != 1 {
		t.Fatalf("重复投递返回值应仍为入选渠道数 1: count=%d err=%v", repeatCount, repeatErr)
	}
	// secondClaim、secondClaimErr 是第二轮领取的消息与失败原因；重复幂等键不得产生可领取新行。
	secondClaim, secondClaimErr := store.Notifications.ClaimOutbox(ctx, "brief-token-2", time.Now(), 10)
	if secondClaimErr != nil {
		t.Fatalf("第二轮领取 outbox 失败: %v", secondClaimErr)
	}
	if len(secondClaim) != 0 {
		t.Fatalf("重复 runKey 不得新增 outbox 行，实际领取 %d 行", len(secondClaim))
	}
	// thirdCount、thirdErr 是新 runKey 投递的入选渠道数与失败原因。
	thirdCount, thirdErr := briefNotifier.NotifyDailyBrief(ctx, userID, "次日经营简报", "次日正文", "2025-01-02")
	if thirdErr != nil || thirdCount != 1 {
		t.Fatalf("新 runKey 投递应入选 1 个渠道: count=%d err=%v", thirdCount, thirdErr)
	}
	// thirdClaim、thirdClaimErr 是第三轮领取的消息与失败原因；新 runKey 必须新增一行。
	thirdClaim, thirdClaimErr := store.Notifications.ClaimOutbox(ctx, "brief-token-3", time.Now(), 10)
	if thirdClaimErr != nil {
		t.Fatalf("第三轮领取 outbox 失败: %v", thirdClaimErr)
	}
	if len(thirdClaim) != 1 {
		t.Fatalf("新 runKey 应新增 1 行 outbox，实际领取 %d 行", len(thirdClaim))
	}
}
