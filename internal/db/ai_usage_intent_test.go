package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestAIUsageRecordAcceptsIntentTaskType 验证 intent 任务类型可以写入用量账本，并在日聚合查询中与 text 分组独立读出。
func TestAIUsageRecordAcceptsIntentTaskType(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本次 intent 用量测试使用的请求上下文。
			ctx := context.Background()
			// suffix 保证每个方言测试创建的用户和账号标识唯一。
			suffix := fmt.Sprintf("%d", time.Now().UnixNano())
			// ownerName 是拥有 intent 用量记录的测试用户名称。
			ownerName := target.name + "_intent_owner_" + suffix
			// created 和 err 分别保存测试用户是否创建成功及创建错误。
			if created, err := target.store.Users.Create(ctx, ownerName, ownerName+"@example.invalid", "test-password"); err != nil || !created {
				t.Fatalf("create intent usage owner: created=%v err=%v", created, err)
			}
			// owner 和 err 分别保存用量所属用户及用户查询错误。
			owner, err := target.store.Users.GetByUsername(ctx, ownerName)
			if err != nil {
				t.Fatal(err)
			}
			// ownerCookie 是当前用户拥有的模型调用账号标识。
			ownerCookie := "intent_owner_" + suffix
			// err 是创建 intent 用量所属账号时返回的数据库错误。
			if err := target.store.Cookies.Save(ctx, ownerCookie, "test-cookie", owner.ID); err != nil {
				t.Fatal(err)
			}
			// intentRecord 是意图提取与会话异常分诊共用的一次成功模型请求用量。
			intentRecord := AIUsageRecord{
				CookieID: ownerCookie, Provider: "api.example.com", Model: "model-intent", TaskType: "intent",
				PromptTokens: 60, CompletionTokens: 15, TotalTokens: 75, DurationMS: 210, Status: "success",
			}
			// err 是写入第一条 intent 用量记录时返回的数据库错误。
			if err := target.store.AIUsage.Record(ctx, intentRecord); err != nil {
				t.Fatalf("record intent usage: %v", err)
			}
			// triageRecord 是会话异常分诊在同一模型下第二次 intent 调用，用于验证同类型记录只累加而不新建分组。
			triageRecord := AIUsageRecord{
				CookieID: ownerCookie, Provider: "api.example.com", Model: "model-intent", TaskType: "intent",
				PromptTokens: 40, CompletionTokens: 0, TotalTokens: 40, DurationMS: 90, Status: "failed", ErrorKind: "timeout",
			}
			// err 是写入第二条 intent 用量记录时返回的数据库错误。
			if err := target.store.AIUsage.Record(ctx, triageRecord); err != nil {
				t.Fatalf("record intent triage usage: %v", err)
			}
			// textRecord 是同一账号同一模型的文本任务用量，用于验证 intent 不会被合并进 text 分组。
			textRecord := AIUsageRecord{
				CookieID: ownerCookie, Provider: "api.example.com", Model: "model-intent", TaskType: "text",
				PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, DurationMS: 30, Status: "success",
			}
			// err 是写入文本任务用量记录时返回的数据库错误。
			if err := target.store.AIUsage.Record(ctx, textRecord); err != nil {
				t.Fatalf("record text usage: %v", err)
			}
			// today 是按 UTC 生成的用量日期，与账本写入时采用的时区保持一致。
			today := time.Now().UTC().Format("2006-01-02")
			// summaries 和 err 分别保存当前用户的日用量汇总及查询错误。
			summaries, err := target.store.AIUsage.DailySummaryForUser(ctx, owner.ID, today, today)
			if err != nil {
				t.Fatalf("query intent daily usage: %v", err)
			}
			if len(summaries) != 2 {
				t.Fatalf("expected intent and text groups, got %+v", summaries)
			}
			// sawIntent、sawText 分别标记结果中是否出现 intent 与 text 任务分组。
			var sawIntent, sawText bool
			// summary 是当前正在核对的模型任务分组用量。
			for _, summary := range summaries {
				switch summary.TaskType {
				case "intent":
					sawIntent = true
					if summary.Calls != 2 || summary.FailedCalls != 1 || summary.PromptTokens != 100 || summary.CompletionTokens != 15 || summary.TotalTokens != 115 || summary.DurationMS != 300 {
						t.Fatalf("intent usage mismatch: %+v", summary)
					}
				case "text":
					sawText = true
					if summary.Calls != 1 || summary.FailedCalls != 0 || summary.TotalTokens != 15 {
						t.Fatalf("text usage mismatch: %+v", summary)
					}
				default:
					t.Fatalf("unexpected task type: %+v", summary)
				}
			}
			if !sawIntent || !sawText {
				t.Fatalf("missing intent or text usage: %+v", summaries)
			}
		})
	}
}

// TestAIUsageRecordRejectsTaskTypeOutsideWhitelist 验证任务类型与状态白名单之外的值仍被拒绝，且不会留下任何账本记录。
func TestAIUsageRecordRejectsTaskTypeOutsideWhitelist(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本次白名单拒绝测试使用的请求上下文。
			ctx := context.Background()
			// suffix 保证每个方言测试创建的用户和账号标识唯一。
			suffix := fmt.Sprintf("%d", time.Now().UnixNano())
			// ownerName 是用于验证拒绝路径的测试用户名称。
			ownerName := target.name + "_reject_owner_" + suffix
			// created 和 err 分别保存测试用户是否创建成功及创建错误。
			if created, err := target.store.Users.Create(ctx, ownerName, ownerName+"@example.invalid", "test-password"); err != nil || !created {
				t.Fatalf("create reject owner: created=%v err=%v", created, err)
			}
			// owner 和 err 分别保存用量所属用户及用户查询错误。
			owner, err := target.store.Users.GetByUsername(ctx, ownerName)
			if err != nil {
				t.Fatal(err)
			}
			// ownerCookie 是当前用户拥有的模型调用账号标识。
			ownerCookie := "reject_owner_" + suffix
			// err 是创建拒绝测试账号时返回的数据库错误。
			if err := target.store.Cookies.Save(ctx, ownerCookie, "test-cookie", owner.ID); err != nil {
				t.Fatal(err)
			}
			// cases 是必须被拒绝的用量记录：任务类型白名单之外的值以及状态白名单之外的值都不得落库。
			cases := []struct {
				// name 是失败输出使用的场景名称。
				name string
				// record 是本次提交给账本并预期被拒绝的用量记录。
				record AIUsageRecord
			}{
				{name: "unknown-task-type", record: AIUsageRecord{CookieID: ownerCookie, Model: "model-intent", TaskType: "audio", Status: "success"}},
				{name: "uppercase-task-type", record: AIUsageRecord{CookieID: ownerCookie, Model: "model-intent", TaskType: "Intent", Status: "success"}},
				{name: "task-type-with-suffix", record: AIUsageRecord{CookieID: ownerCookie, Model: "model-intent", TaskType: "intent-extract", Status: "success"}},
				{name: "empty-task-type", record: AIUsageRecord{CookieID: ownerCookie, Model: "model-intent", TaskType: "", Status: "success"}},
				{name: "intent-with-unknown-status", record: AIUsageRecord{CookieID: ownerCookie, Model: "model-intent", TaskType: "intent", Status: "pending"}},
			}
			// testCase 是当前遍历的拒绝场景。
			for _, testCase := range cases {
				// recordErr 是当前场景写入账本时返回的错误；nil 说明白名单被意外放宽。
				if recordErr := target.store.AIUsage.Record(ctx, testCase.record); recordErr == nil {
					t.Fatalf("%s: 非白名单取值必须被拒绝", testCase.name)
				}
			}
			// remaining 是全部拒绝场景结束后该账号仍应为零的账本记录行数。
			var remaining int
			// err 是检查拒绝后残留账本记录时返回的数据库错误。
			if err := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_usage_records WHERE cookie_id=?`, ownerCookie).Scan(&remaining); err != nil {
				t.Fatal(err)
			}
			if remaining != 0 {
				t.Fatalf("rejected usage must not be persisted, got %d rows", remaining)
			}
		})
	}
}
