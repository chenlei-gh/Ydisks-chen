package db

import (
	"context"
	"fmt"
	"testing"
)

// TestResaleDailyBriefStoreCompleteAndFailGuards 验证完成/失败状态守卫与通知回写：succeeded 不被覆盖、非 running 完成报错。
func TestResaleDailyBriefStoreCompleteAndFailGuards(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid 是归属用户。
	uid := seedResaleUser(t, s, "brief-complete-owner")
	// now 是统一时间基准。
	now := int64(1_700_000_000)
	// 先认领一条 running 行作为完成/失败守卫的操作对象。
	run, claimed, err := s.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, uid, "daily:complete", "2026-12-30", now)
	if err != nil || !claimed {
		t.Fatalf("前置认领失败: claimed=%v err=%v", claimed, err)
	}
	// 完成 running 行：写入正文与窗口并置 succeeded。
	if completeErr := s.ResaleDailyBrief.CompleteBriefRun(ctx, run.ID, "标题", "正文", "ai", "点评", `{"k":1}`, now-86400, now, now-7*86400, now, now+10); completeErr != nil {
		t.Fatalf("完成 running 行: %v", completeErr)
	}
	// done 是完成后的落库行。
	done := getBriefRunByID(t, s, run.ID)
	if done.Status != BriefRunStatusSucceeded || done.Title != "标题" || done.Body != "正文" || done.TextSource != "ai" || done.AINote != "点评" || done.MetricsJSON != `{"k":1}` {
		t.Fatalf("完成字段不符: %+v", done)
	}
	if done.WindowStartUnix != now-86400 || done.WindowEndUnix != now || done.SevenDayStartUnix != now-7*86400 || done.SevenDayEndUnix != now || done.FinishedAtUnix != now+10 || done.ErrorKind != "" {
		t.Fatalf("完成窗口/时间字段不符: %+v", done)
	}
	// 对已成功行调 FailBriefRun 不覆盖 succeeded，且不报错。
	if failErr := s.ResaleDailyBrief.FailBriefRun(ctx, run.ID, "store_error", now+20); failErr != nil {
		t.Fatalf("已成功行 FailBriefRun 应静默: %v", failErr)
	}
	// afterFail 确认 succeeded 未被覆盖。
	afterFail := getBriefRunByID(t, s, run.ID)
	if afterFail.Status != BriefRunStatusSucceeded || afterFail.ErrorKind != "" {
		t.Fatalf("FailBriefRun 覆盖了已成功行: %+v", afterFail)
	}
	// 对非 running 行调 CompleteBriefRun 必须返回错误。
	if completeErr := s.ResaleDailyBrief.CompleteBriefRun(ctx, run.ID, "x", "x", "rule", "", "{}", 0, 0, 0, 0, now+30); completeErr == nil {
		t.Fatalf("对已成功行 CompleteBriefRun 应报错")
	}
	// 通知回写：channel_count 与 notified 落库。
	if notifyErr := s.ResaleDailyBrief.UpdateBriefRunNotification(ctx, run.ID, 3, true, now+40); notifyErr != nil {
		t.Fatalf("通知回写: %v", notifyErr)
	}
	// afterNotify 确认通知字段。
	afterNotify := getBriefRunByID(t, s, run.ID)
	if afterNotify.ChannelCount != 3 || !afterNotify.Notified || afterNotify.UpdatedAtUnix != now+40 {
		t.Fatalf("通知回写字段不符: %+v", afterNotify)
	}
}

// TestResaleDailyBriefStoreFailRunningRow 验证 running 行可标记失败，失败后完成报错、再次失败静默。
func TestResaleDailyBriefStoreFailRunningRow(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid 是归属用户。
	uid := seedResaleUser(t, s, "brief-fail-owner")
	// now 是统一时间基准。
	now := int64(1_700_000_000)
	// 认领一条 running 行。
	run, claimed, err := s.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, uid, "daily:fail", "2026-12-30", now)
	if err != nil || !claimed {
		t.Fatalf("前置认领失败: claimed=%v err=%v", claimed, err)
	}
	// 标记失败：写入错误标签与结束时间。
	if failErr := s.ResaleDailyBrief.FailBriefRun(ctx, run.ID, "timeout", now+5); failErr != nil {
		t.Fatalf("标记失败: %v", failErr)
	}
	// failed 是失败后的落库行。
	failed := getBriefRunByID(t, s, run.ID)
	if failed.Status != BriefRunStatusFailed || failed.ErrorKind != "timeout" || failed.FinishedAtUnix != now+5 {
		t.Fatalf("失败字段不符: %+v", failed)
	}
	// 对 failed 行 CompleteBriefRun 报错（非 running）。
	if completeErr := s.ResaleDailyBrief.CompleteBriefRun(ctx, run.ID, "x", "x", "rule", "", "{}", 0, 0, 0, 0, now+6); completeErr == nil {
		t.Fatalf("对 failed 行 CompleteBriefRun 应报错")
	}
	// 对 failed 行再次 FailBriefRun 静默（0 行命中），状态保持 failed。
	if failErr := s.ResaleDailyBrief.FailBriefRun(ctx, run.ID, "other", now+7); failErr != nil {
		t.Fatalf("对 failed 行再次失败应静默: %v", failErr)
	}
	// stillFailed 确认状态未被二次失败改写。
	stillFailed := getBriefRunByID(t, s, run.ID)
	if stillFailed.Status != BriefRunStatusFailed || stillFailed.ErrorKind != "timeout" {
		t.Fatalf("二次失败改写了状态: %+v", stillFailed)
	}
}

// TestResaleDailyBriefStoreCreateManualAndList 验证手动创建补默认、不受每日次数限制，以及列表倒序与默认上限。
func TestResaleDailyBriefStoreCreateManualAndList(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid 是归属用户。
	uid := seedResaleUser(t, s, "brief-manual-owner")
	// now 是统一时间基准。
	now := int64(1_700_000_000)
	// 手动创建：缺省触发来源/正文来源/指标 JSON 补默认，状态强制 running、attempt=1。
	manual, manualErr := s.ResaleDailyBrief.CreateManualBriefRun(ctx, ResaleDailyBriefRun{UserID: uid, RunKey: "manual:abc", RunDate: "2026-12-30", StartedAtUnix: now, CreatedAtUnix: now, UpdatedAtUnix: now})
	if manualErr != nil {
		t.Fatalf("手动创建: %v", manualErr)
	}
	if manual.ID == 0 || manual.Status != BriefRunStatusRunning || manual.AttemptCount != 1 || manual.TriggerSource != "manual" || manual.TextSource != "rule" || manual.MetricsJSON != "{}" {
		t.Fatalf("手动创建默认字段不符: %+v", manual)
	}
	// 手动行不受每日 3 次限制：连续创建 5 条均成功；i 是手动行序号。
	for i := 0; i < 5; i++ {
		// 每条手动行使用独立幂等键，创建失败直接终止。
		if _, err := s.ResaleDailyBrief.CreateManualBriefRun(ctx, ResaleDailyBriefRun{UserID: uid, RunKey: fmt.Sprintf("manual:%d", i), RunDate: "2026-12-30", StartedAtUnix: now, CreatedAtUnix: now, UpdatedAtUnix: now}); err != nil {
			t.Fatalf("批量手动创建 %d: %v", i, err)
		}
	}
	// 倒序列表：最新主键在前，limit=3 生效。
	runs, listErr := s.ResaleDailyBrief.ListBriefRuns(ctx, uid, 3)
	if listErr != nil {
		t.Fatalf("列表: %v", listErr)
	}
	if len(runs) != 3 {
		t.Fatalf("limit=3 应返回 3 行，实际 %d", len(runs))
	}
	if runs[0].ID <= runs[1].ID || runs[1].ID <= runs[2].ID {
		t.Fatalf("列表应按主键倒序: %+v", runs)
	}
	// limit<=0 默认 20；当前共 6 行应全返回且非 nil。
	defaultRuns, defaultErr := s.ResaleDailyBrief.ListBriefRuns(ctx, uid, 0)
	if defaultErr != nil || len(defaultRuns) != 6 {
		t.Fatalf("默认 limit 应返回全部 6 行: len=%d err=%v", len(defaultRuns), defaultErr)
	}
	// 空用户列表非 nil。
	emptyRuns, emptyErr := s.ResaleDailyBrief.ListBriefRuns(ctx, uid+99999, 10)
	if emptyErr != nil || emptyRuns == nil || len(emptyRuns) != 0 {
		t.Fatalf("空列表应非 nil: %#v err=%v", emptyRuns, emptyErr)
	}
}

// TestResaleDailyBriefStoreListLimitCap 验证 runs 列表 limit>50 硬截到 50。
func TestResaleDailyBriefStoreListLimitCap(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid 是归属用户。
	uid := seedResaleUser(t, s, "brief-list-cap-owner")
	// now 是统一时间基准。
	now := int64(1_700_000_000)
	// 造 55 条手动行验证硬上限；i 是行序号。
	for i := 0; i < 55; i++ {
		// 每条使用独立幂等键，创建失败直接终止。
		if _, err := s.ResaleDailyBrief.CreateManualBriefRun(ctx, ResaleDailyBriefRun{UserID: uid, RunKey: fmt.Sprintf("manual:cap:%d", i), RunDate: "2026-12-30", StartedAtUnix: now, CreatedAtUnix: now, UpdatedAtUnix: now}); err != nil {
			t.Fatalf("造数 %d: %v", i, err)
		}
	}
	// capped 对应 limit=999 的硬上限结果。
	capped, err := s.ResaleDailyBrief.ListBriefRuns(ctx, uid, 999)
	if err != nil || len(capped) != 50 {
		t.Fatalf("limit>50 应截 50: len=%d err=%v", len(capped), err)
	}
}
