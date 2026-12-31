package notify

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// fakeUserChannelsRepo 显式实现全部 8 个 Repository 方法及可选 UserChannels 能力。
type fakeUserChannelsRepo struct {
	// channels 是 UserChannels 返回的模拟渠道行集合。
	channels []db.NotificationChannel
	// channelsErr 是 UserChannels 返回的模拟错误。
	channelsErr error
	// enqueued 累计每次 EnqueueOutbox 收到的消息批次。
	enqueued [][]db.NotificationOutboxInput
	// enqueueErr 是 EnqueueOutbox 返回的模拟错误。
	enqueueErr error
	// accountCalls 记录 AccountChannels 被调用次数，确保用户级通知不走账号渠道。
	accountCalls int
}

// AccountChannels 记录调用并返回空切片，验证用户级路径绝不调用账号渠道查询。
func (f *fakeUserChannelsRepo) AccountChannels(context.Context, string) ([]db.NotificationChannel, error) {
	f.accountCalls++
	return []db.NotificationChannel{}, nil
}

// EnqueueOutbox 记录入队消息并返回配置的模拟错误。
func (f *fakeUserChannelsRepo) EnqueueOutbox(_ context.Context, messages []db.NotificationOutboxInput) error {
	f.enqueued = append(f.enqueued, append([]db.NotificationOutboxInput(nil), messages...))
	return f.enqueueErr
}

// ClaimOutbox 是接口要求的桩实现。
func (f *fakeUserChannelsRepo) ClaimOutbox(context.Context, string, time.Time, int) ([]db.NotificationOutboxMessage, error) {
	return nil, nil
}

// GetChannel 是接口要求的桩实现。
func (f *fakeUserChannelsRepo) GetChannel(context.Context, int64) (*db.NotificationChannel, error) {
	return nil, nil
}

// CompleteOutbox 是接口要求的桩实现。
func (f *fakeUserChannelsRepo) CompleteOutbox(context.Context, int64, string) (bool, error) {
	return false, nil
}

// MarkOutboxUncertain 是接口要求的桩实现。
func (f *fakeUserChannelsRepo) MarkOutboxUncertain(context.Context, int64, string, string) (bool, error) {
	return false, nil
}

// RetryOutbox 是接口要求的桩实现。
func (f *fakeUserChannelsRepo) RetryOutbox(context.Context, int64, string, string, int64, bool) (bool, error) {
	return false, nil
}

// GetSetting 是接口要求的桩实现。
func (f *fakeUserChannelsRepo) GetSetting(context.Context, string) (string, error) {
	return "", nil
}

// UserChannels 返回配置的模拟渠道行。
func (f *fakeUserChannelsRepo) UserChannels(context.Context, int64) ([]db.NotificationChannel, error) {
	return f.channels, f.channelsErr
}

// fakeBaseRepoOnly 仅实现 8 方法基础接口，不包含 UserChannels 可选能力。
type fakeBaseRepoOnly struct {
	// base 复用基础桩方法实现。
	base fakeUserChannelsRepo
}

// AccountChannels 委托基础桩。
func (f *fakeBaseRepoOnly) AccountChannels(ctx context.Context, cookieID string) ([]db.NotificationChannel, error) {
	return f.base.AccountChannels(ctx, cookieID)
}

// EnqueueOutbox 委托基础桩并记录调用。
func (f *fakeBaseRepoOnly) EnqueueOutbox(ctx context.Context, messages []db.NotificationOutboxInput) error {
	return f.base.EnqueueOutbox(ctx, messages)
}

// ClaimOutbox 委托基础桩。
func (f *fakeBaseRepoOnly) ClaimOutbox(ctx context.Context, token string, now time.Time, limit int) ([]db.NotificationOutboxMessage, error) {
	return f.base.ClaimOutbox(ctx, token, now, limit)
}

// GetChannel 委托基础桩。
func (f *fakeBaseRepoOnly) GetChannel(ctx context.Context, channelID int64) (*db.NotificationChannel, error) {
	return f.base.GetChannel(ctx, channelID)
}

// CompleteOutbox 委托基础桩。
func (f *fakeBaseRepoOnly) CompleteOutbox(ctx context.Context, id int64, token string) (bool, error) {
	return f.base.CompleteOutbox(ctx, id, token)
}

// MarkOutboxUncertain 委托基础桩。
func (f *fakeBaseRepoOnly) MarkOutboxUncertain(ctx context.Context, id int64, token, msg string) (bool, error) {
	return f.base.MarkOutboxUncertain(ctx, id, token, msg)
}

// RetryOutbox 委托基础桩。
func (f *fakeBaseRepoOnly) RetryOutbox(ctx context.Context, id int64, token, msg string, next int64, permanent bool) (bool, error) {
	return f.base.RetryOutbox(ctx, id, token, msg, next, permanent)
}

// GetSetting 委托基础桩。
func (f *fakeBaseRepoOnly) GetSetting(ctx context.Context, key string) (string, error) {
	return f.base.GetSetting(ctx, key)
}

// TestNotifyUserEventToOutboxRejectsEmptyIdempotencyKey 是变异 3 聚焦测试：空或纯空白幂等键必须拒绝且 0 次入队。
func TestNotifyUserEventToOutboxRejectsEmptyIdempotencyKey(t *testing.T) {
	// ctx 是测试调用上下文。
	ctx := context.Background()
	// repo 是记录入队次数的模拟仓储。
	repo := &fakeUserChannelsRepo{channels: []db.NotificationChannel{{ID: 11, EventTypes: "resale_daily_brief"}}}
	// notifier 使用模拟仓储构造。
	notifier := NewWithRepository("", repo, nil)
	// badKey 覆盖空串与纯空白两类非法幂等键。
	for _, badKey := range []string{"", "   ", "\t\n"} {
		// count、err 是拒绝路径的返回条数与错误。
		count, err := notifier.NotifyUserEventToOutbox(ctx, 7, NotificationEvent{Type: EventResaleDailyBrief, Title: "简报"}, badKey)
		if err == nil || count != 0 {
			t.Fatalf("幂等键 %q 必须返回非 nil error 与 0 条数，实际 count=%d err=%v", badKey, count, err)
		}
	}
	if len(repo.enqueued) != 0 {
		t.Fatalf("空幂等键不得调用 EnqueueOutbox，实际调用 %d 次", len(repo.enqueued))
	}
}

// TestNotifyUserEventToOutboxGuardsAndFallbacks 验证非法 userID、仓储能力缺失与事件订阅回退隔离。
func TestNotifyUserEventToOutboxGuardsAndFallbacks(t *testing.T) {
	// ctx 是测试调用上下文。
	ctx := context.Background()
	// 有效幂等键避免被前置守卫拦截。
	const key = "daily_brief:daily:2026-12-31"

	// repoInvalidUser 是搭配非法 userID 测试的模拟仓储。
	repoInvalidUser := &fakeUserChannelsRepo{channels: []db.NotificationChannel{{ID: 1, EventTypes: ""}}}
	// notifierInvalidUser 用于验证 userID<=0 拒绝且 0 入队。
	notifierInvalidUser := NewWithRepository("", repoInvalidUser, nil)
	// count、err 分别接收非法 userID 调用的返回条数与错误。
	if count, err := notifierInvalidUser.NotifyUserEventToOutbox(ctx, 0, NotificationEvent{Type: EventResaleDailyBrief}, key); err == nil || count != 0 || len(repoInvalidUser.enqueued) != 0 {
		t.Fatalf("userID<=0 应拒绝且 0 入队: count=%d err=%v", count, err)
	}

	// baseRepo 仅实现基础 8 方法接口，不具备 UserChannels 能力。
	baseRepo := &fakeBaseRepoOnly{}
	// notifierBase 验证缺少可选接口时不降级到账号查询。
	notifierBase := NewWithRepository("", baseRepo, nil)
	// 断言缺少 userChannelsRepository 能力时返回错误且 0 入队。
	if count, err := notifierBase.NotifyUserEventToOutbox(ctx, 7, NotificationEvent{Type: EventResaleDailyBrief}, key); err == nil || count != 0 || len(baseRepo.base.enqueued) != 0 {
		t.Fatalf("不支持 UserChannels 的仓储应拒绝: count=%d err=%v", count, err)
	}

	// nil notifier 调用应返回非 nil 错误而不可 panic。
	var nilNotifier *Notifier
	// nilNotifierErr 接收 nil notifier 调用的错误返回。
	if _, nilNotifierErr := nilNotifier.NotifyUserEventToOutbox(ctx, 7, NotificationEvent{Type: EventResaleDailyBrief}, key); nilNotifierErr == nil {
		t.Fatal("nil notifier 必须返回错误")
	}
	// queryFailed 模拟 UserChannels 查询数据库失败。
	queryFailed := &fakeUserChannelsRepo{channelsErr: errors.New("db unavailable")}
	// 查询失败应向上返回错误且不入队。
	if _, queryErr := NewWithRepository("", queryFailed, nil).NotifyUserEventToOutbox(ctx, 7, NotificationEvent{Type: EventResaleDailyBrief}, key); queryErr == nil || len(queryFailed.enqueued) != 0 {
		t.Fatalf("渠道查询失败应向上返回错误且不入队: err=%v", queryErr)
	}

	// repoFallback 只订阅 delivery_result，用于验证不回退放行 resale_daily_brief。
	repoFallback := &fakeUserChannelsRepo{channels: []db.NotificationChannel{
		{ID: 21, EventTypes: EventDeliveryResult},
		{ID: 22, EventTypes: `["delivery_result"]`},
	}}
	// count、err 接收仅订阅交易类别时的简报入队结果。
	count, err := NewWithRepository("", repoFallback, nil).NotifyUserEventToOutbox(ctx, 7, NotificationEvent{
		Type: EventResaleDailyBrief, Title: "统计日 2026-12-31", SubscriptionFallbackTypes: []string{EventDeliveryResult},
	}, key)
	if err != nil || count != 0 || len(repoFallback.enqueued) != 0 {
		t.Fatalf("delivery_result 订阅不得回退放行简报: count=%d err=%v", count, err)
	}
}

// TestNotifyUserEventToOutboxDeduplicatesAndSubscribes 验证按渠道去重入选、跨行回退与显式订阅入队格式。
func TestNotifyUserEventToOutboxDeduplicatesAndSubscribes(t *testing.T) {
	// ctx 是测试调用上下文。
	ctx := context.Background()
	// repo 预置：渠道 31 两行同 ID（首个订阅允许、第二个也允许，只入选一次）；
	// 渠道 32 首行不允许/格式坏、第二行显式允许，验证未入选行不提前占去重位；
	// 渠道 33 空 event_types 按既有语义收全部；渠道 34 仅 delivery_result 不入选。
	repo := &fakeUserChannelsRepo{channels: []db.NotificationChannel{
		{ID: 31, EventTypes: "resale_daily_brief"},
		{ID: 31, EventTypes: "resale_daily_brief"},
		{ID: 32, EventTypes: "account_offline"},
		{ID: 32, EventTypes: "resale_daily_brief"},
		{ID: 35, EventTypes: "[invalid-json"},
		{ID: 35, EventTypes: "resale_daily_brief"},
		{ID: 33, EventTypes: ""},
		{ID: 34, EventTypes: "delivery_result"},
	}}
	// now 是固定事件时间用于核对格式化正文。
	now := time.Date(2026, 12, 31, 9, 0, 0, 0, time.FixedZone("CST", 8*3600))
	// notifier 使用多绑定渠道模拟仓储构造。
	notifier := NewWithRepository("", repo, nil)
	// constKey 是非空业务幂等键。
	const constKey = "daily_brief:daily:2026-12-31"
	// count、err 接收多渠道去重与订阅过滤后的入队结果。
	count, err := notifier.NotifyUserEventToOutbox(ctx, 7, NotificationEvent{
		Type: EventResaleDailyBrief, Level: "info", AccountID: "should-be-cleared", Title: "统计日 2026-12-31", Body: "正文内容", Time: now,
	}, constKey)
	if err != nil || count != 4 {
		t.Fatalf("期望入选 4 个渠道，实际 count=%d err=%v", count, err)
	}
	if len(repo.enqueued) != 1 || len(repo.enqueued[0]) != 4 {
		t.Fatalf("期望恰好一次 EnqueueOutbox 且含 4 条消息: %+v", repo.enqueued)
	}
	// seenChannel 再次校验入队渠道 ID 集合与顺序。
	seenChannel := map[int64]bool{}
	// msg 是单条待核对 outbox 输入。
	for _, msg := range repo.enqueued[0] {
		if msg.IdempotencyKey != constKey || msg.EventType != EventResaleDailyBrief {
			t.Fatalf("幂等键或事件类型不符: %+v", msg)
		}
		if !strings.HasPrefix(msg.Body, "【转卖每日简报】 统计日 2026-12-31") || strings.Contains(msg.Body, "账号:") {
			t.Fatalf("通知正文格式不符（应含标签与标题且不含账号行）: %q", msg.Body)
		}
		if seenChannel[msg.ChannelID] {
			t.Fatalf("渠道 %d 被重复入队", msg.ChannelID)
		}
		seenChannel[msg.ChannelID] = true
	}
	if repo.accountCalls != 0 {
		t.Fatalf("用户级通知不应调用 AccountChannels，实际 %d 次", repo.accountCalls)
	}
}
