package recovery

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fakeStore 是应用服务单测使用的内存桩存储。
type fakeStore struct {
	// belongs 控制账号归属校验返回值。
	belongs bool
	// overviewAccounts 控制概览返回的账号列表。
	overviewAccounts []AccountOverview
	// overviewSummary 控制概览返回的汇总计数。
	overviewSummary LedgerSummary
	// ledgerEntries 控制账本明细返回列表。
	ledgerEntries []LedgerEntry
	// lastStatusFilter 记录最近一次列表查询的状态筛选词。
	lastStatusFilter string
	// lastLimit 记录最近一次列表查询的条数上限。
	lastLimit int
	// lastResolveStatus 记录最近一次核对写入的目标状态。
	lastResolveStatus string
	// lastResolveKind 记录最近一次核对写入的脱敏结论码。
	lastResolveKind string
	// resolveErr 控制核对操作返回的错误。
	resolveErr error
	// storeErr 控制查询操作返回的错误。
	storeErr error
}

// AccountBelongsToUser 返回桩配置的账号归属结果。
func (f *fakeStore) AccountBelongsToUser(_ context.Context, _ int64, _ bool, _ string) (bool, error) {
	if f.storeErr != nil {
		return false, f.storeErr
	}
	return f.belongs, nil
}

// ListOverviewForUser 返回桩配置的概览结果。
func (f *fakeStore) ListOverviewForUser(_ context.Context, _ int64, _ bool, _ string) ([]AccountOverview, LedgerSummary, error) {
	if f.storeErr != nil {
		return nil, LedgerSummary{}, f.storeErr
	}
	return f.overviewAccounts, f.overviewSummary, nil
}

// ListLedgerEntriesForUser 记录查询参数并返回桩账本列表。
func (f *fakeStore) ListLedgerEntriesForUser(_ context.Context, _ int64, _ bool, _, status string, limit int) ([]LedgerEntry, error) {
	f.lastStatusFilter = status
	f.lastLimit = limit
	if f.storeErr != nil {
		return nil, f.storeErr
	}
	return f.ledgerEntries, nil
}

// ResolveLedgerEntryForUser 记录目标状态并返回桩更新结果。
func (f *fakeStore) ResolveLedgerEntryForUser(_ context.Context, _ int64, _ bool, entryID int64, nextStatus, errorKind string, nowUnix int64) (LedgerEntry, error) {
	f.lastResolveStatus = nextStatus
	f.lastResolveKind = errorKind
	if f.resolveErr != nil {
		return LedgerEntry{}, f.resolveErr
	}
	return LedgerEntry{
		ID:            entryID,
		Status:        nextStatus,
		ErrorKind:     errorKind,
		UpdatedAtUnix: nowUnix,
	}, nil
}

// fakeTriggerer 是应用服务单测使用的恢复触发器桩实现。
type fakeTriggerer struct {
	// enabled 控制调度器启用状态。
	enabled bool
	// status 控制 ScheduleManual 返回的状态。
	status string
	// retryAfter 控制冷却剩余秒数。
	retryAfter int64
	// lastAccount 记录最近触发的账号 ID。
	lastAccount string
}

// IsEnabled 返回桩配置的启用标志。
func (f *fakeTriggerer) IsEnabled() bool {
	return f.enabled
}

// ScheduleManual 记录触发账号并返回桩状态。
func (f *fakeTriggerer) ScheduleManual(accountID string) (string, int64) {
	f.lastAccount = accountID
	return f.status, f.retryAfter
}

// TestRecoveryServiceOverviewAndLedgerValidation 验证概览组装、状态白名单校验与条数钳位。
func TestRecoveryServiceOverviewAndLedgerValidation(t *testing.T) {
	// _, nilErr 验证缺少 store 时拒绝构造。
	if _, nilErr := NewService(nil, nil); nilErr == nil {
		t.Fatal("期望 store 为 nil 时 NewService 返回错误")
	}
	// store 构造内存桩存储。
	store := &fakeStore{
		overviewSummary: LedgerSummary{Total: 3, NeedsReview: 1},
	}
	// trig 构造已启用调度器桩。
	trig := &fakeTriggerer{enabled: true}
	// svc 创建待测服务。
	svc, err := NewService(store, trig)
	if err != nil {
		t.Fatalf("创建恢复服务失败: %v", err)
	}
	// overview 获取概览响应。
	overview, overviewErr := svc.GetOverview(context.Background(), Caller{UserID: 1}, " acc-1 ")
	if overviewErr != nil {
		t.Fatalf("获取恢复概览失败: %v", overviewErr)
	}
	if !overview.SchedulerEnabled || len(overview.Accounts) != 0 || overview.Summary.Total != 3 {
		t.Fatalf("概览结果不符合预期: %+v", overview)
	}
	// _, badFilterErr 验证非法状态筛选被拒绝。
	if _, badFilterErr := svc.ListLedgerEntries(context.Background(), Caller{UserID: 1}, LedgerFilter{Status: "unknown_status"}); !errors.Is(badFilterErr, ErrInvalidInput) {
		t.Fatalf("期望非法状态返回 ErrInvalidInput，实际 %v", badFilterErr)
	}
	// entries 验证默认条数与上限钳位。
	entries, listErr := svc.ListLedgerEntries(context.Background(), Caller{UserID: 1}, LedgerFilter{Status: "attention", Limit: 999})
	if listErr != nil || entries == nil || store.lastLimit != maxLedgerLimit || store.lastStatusFilter != "attention" {
		t.Fatalf("账本列表钳位不符合预期: len=%d limit=%d status=%s err=%v", len(entries), store.lastLimit, store.lastStatusFilter, listErr)
	}
}

// TestRecoveryServiceResolveActions 验证三种核对动作映射及错误透传。
func TestRecoveryServiceResolveActions(t *testing.T) {
	// store 构造内存桩存储。
	store := &fakeStore{}
	// svc 创建待测服务并固定时钟。
	svc, err := NewService(store, nil)
	if err != nil {
		t.Fatalf("创建恢复服务失败: %v", err)
	}
	svc.now = func() time.Time { return time.Unix(1234, 0) }
	// cases 定义动作到目标状态与原因码的映射表。
	cases := []struct {
		// action 是请求核对动作。
		action string
		// wantStatus 是期望落库状态。
		wantStatus string
		// wantKind 是期望脱敏原因码。
		wantKind string
	}{
		{ResolutionMarkSent, LedgerStatusSent, "manual_sent"},
		{ResolutionMarkSkipped, LedgerStatusSkipped, "manual_skipped"},
		{ResolutionAllowRetry, LedgerStatusPending, "manual_retry_allowed"},
	}
	// tc 逐条验证动作映射。
	for _, tc := range cases {
		// updated 保存核对结果。
		updated, resolveErr := svc.ResolveLedgerEntry(context.Background(), Caller{UserID: 1}, 10, tc.action)
		if resolveErr != nil {
			t.Fatalf("核对动作 %s 失败: %v", tc.action, resolveErr)
		}
		if updated.Status != tc.wantStatus || updated.ErrorKind != tc.wantKind || updated.UpdatedAtUnix != 1234 {
			t.Fatalf("动作 %s 结果不匹配: %+v", tc.action, updated)
		}
	}
	// _, badIDErr 验证无效记录 ID 被拒绝。
	if _, badIDErr := svc.ResolveLedgerEntry(context.Background(), Caller{UserID: 1}, 0, ResolutionMarkSent); !errors.Is(badIDErr, ErrInvalidInput) {
		t.Fatalf("期望 entryID=0 返回 ErrInvalidInput，实际 %v", badIDErr)
	}
	// _, badActionErr 验证非法核对动作被拒绝。
	if _, badActionErr := svc.ResolveLedgerEntry(context.Background(), Caller{UserID: 1}, 1, "delete_all"); !errors.Is(badActionErr, ErrInvalidInput) {
		t.Fatalf("期望非法动作返回 ErrInvalidInput，实际 %v", badActionErr)
	}
	store.resolveErr = ErrConflict
	// _, conflictErr 验证状态冲突原样透传。
	if _, conflictErr := svc.ResolveLedgerEntry(context.Background(), Caller{UserID: 1}, 1, ResolutionMarkSent); !errors.Is(conflictErr, ErrConflict) {
		t.Fatalf("期望透传 ErrConflict，实际 %v", conflictErr)
	}
}

// TestRecoveryServiceTriggerAccountRecovery 验证账号归属校验、未启用降级以及冷却/运行中反馈。
func TestRecoveryServiceTriggerAccountRecovery(t *testing.T) {
	// store 构造内存桩存储。
	store := &fakeStore{belongs: false}
	// trig 构造可配置触发器桩。
	trig := &fakeTriggerer{enabled: true, status: TriggerStatusCooldown, retryAfter: 18}
	// svc 创建待测服务。
	svc, err := NewService(store, trig)
	if err != nil {
		t.Fatalf("创建恢复服务失败: %v", err)
	}
	// _, emptyErr 验证空账号参数报错。
	if _, emptyErr := svc.TriggerAccountRecovery(context.Background(), Caller{UserID: 1}, "  "); !errors.Is(emptyErr, ErrInvalidInput) {
		t.Fatalf("期望空账号返回 ErrInvalidInput，实际 %v", emptyErr)
	}
	// _, notFoundErr 验证无权或不存在账号返回 ErrNotFound。
	if _, notFoundErr := svc.TriggerAccountRecovery(context.Background(), Caller{UserID: 1}, "acc-other"); !errors.Is(notFoundErr, ErrNotFound) {
		t.Fatalf("期望无权账号返回 ErrNotFound，实际 %v", notFoundErr)
	}
	store.belongs = true
	// res 验证冷却期反馈完整返回。
	res, trigErr := svc.TriggerAccountRecovery(context.Background(), Caller{UserID: 1}, " acc-1 ")
	if trigErr != nil {
		t.Fatalf("触发冷却账号不应报错: %v", trigErr)
	}
	if res.AccountID != "acc-1" || res.Status != TriggerStatusCooldown || res.RetryAfterSeconds != 18 || trig.lastAccount != "acc-1" {
		t.Fatalf("冷却触发反馈不符合预期: %+v", res)
	}
	trig.enabled = false
	// _, disabledErr 验证未启用调度器返回 ErrUnavailable。
	if _, disabledErr := svc.TriggerAccountRecovery(context.Background(), Caller{UserID: 1}, "acc-1"); !errors.Is(disabledErr, ErrUnavailable) {
		t.Fatalf("期望未启用调度器返回 ErrUnavailable，实际 %v", disabledErr)
	}
	trig.enabled = true
	trig.status = TriggerStatusDisabled
	// _, runtimeDisabledErr 验证运行期已关闭同样返回 ErrUnavailable。
	if _, runtimeDisabledErr := svc.TriggerAccountRecovery(context.Background(), Caller{UserID: 1}, "acc-1"); !errors.Is(runtimeDisabledErr, ErrUnavailable) {
		t.Fatalf("期望 ScheduleManual 返回 disabled 时映射为 ErrUnavailable，实际 %v", runtimeDisabledErr)
	}
}
