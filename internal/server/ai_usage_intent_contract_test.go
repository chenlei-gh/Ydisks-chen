package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// TestAIUsageHandlerReturnsIntentTaskType 验证 intent 任务类型的用量能通过真实用量查询接口读出，且响应符合 OpenAPI 响应契约。
func TestAIUsageHandlerReturnsIntentTaskType(t *testing.T) {
	// srv、store、cleanup 是带管理员和 acc1 账号的 HTTP 测试服务。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是当前测试使用的完整路由树，成功的版本化响应会额外做 OpenAPI 契约校验。
	handler := contractRecordingHandler(t, srv.Router())
	// sessionCookie 是管理员登录后得到的认证会话。
	sessionCookie := loginHelper(t, handler)
	// ctx 是写入 intent 用量夹具使用的上下文。
	ctx := context.Background()
	// today 是 intent 用量夹具所属的 UTC 日期。
	today := time.Now().UTC().Format("2006-01-02")
	// recordErr 是写入意图提取用量记录的错误；该记录代表意图提取与异常分诊共用的模型调用。
	recordErr := store.AIUsage.Record(ctx, db.AIUsageRecord{CookieID: "acc1", Provider: "openai", Model: "gpt", TaskType: "intent", PromptTokens: 80, CompletionTokens: 20, TotalTokens: 100, DurationMS: 120, Status: "success"})
	if recordErr != nil {
		t.Fatal(recordErr)
	}
	// recordErr 是写入会话异常分诊失败用量记录的错误，用于验证 intent 分组同时统计失败次数。
	recordErr = store.AIUsage.Record(ctx, db.AIUsageRecord{CookieID: "acc1", Provider: "openai", Model: "gpt", TaskType: "intent", PromptTokens: 20, CompletionTokens: 0, TotalTokens: 20, DurationMS: 40, Status: "failed", ErrorKind: "timeout"})
	if recordErr != nil {
		t.Fatal(recordErr)
	}
	// req 是显式指定当天日期范围的用量查询请求。
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/ai-usage?start_date="+today+"&end_date="+today, nil)
	req.AddCookie(sessionCookie)
	// recorder 是捕获用量响应的记录器。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("intent usage status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	// response 是用量查询具名响应 DTO。
	var response aiUsageReportResponse
	// decodeErr 是用量响应 JSON 反序列化失败的原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &response); decodeErr != nil {
		t.Fatalf("decode intent usage response: %v", decodeErr)
	}
	if len(response.Items) != 1 {
		t.Fatalf("intent usage must expose exactly one group: %+v", response.Items)
	}
	// item 是查询接口返回的 intent 用量明细。
	item := response.Items[0]
	if item.TaskType != "intent" || item.Model != "gpt" || item.Date != today {
		t.Fatalf("intent usage item mismatch: %+v", item)
	}
	if item.Calls != 2 || item.FailedCalls != 1 || item.PromptTokens != 100 || item.CompletionTokens != 20 || item.TotalTokens != 120 || item.DurationMS != 160 {
		t.Fatalf("intent usage aggregation mismatch: %+v", item)
	}
	if response.Totals.Calls != 2 || response.Totals.FailedCalls != 1 || response.Totals.TotalTokens != 120 {
		t.Fatalf("intent usage totals mismatch: %+v", response.Totals)
	}
}

// TestAIUsageHandlerOmitsRejectedIntentTaskType 验证非法任务类型无法落库，用量查询接口因此不会返回任何 intent 之外的分组。
func TestAIUsageHandlerOmitsRejectedIntentTaskType(t *testing.T) {
	// srv、store、cleanup 是带管理员和 acc1 账号的 HTTP 测试服务。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是当前测试使用的完整路由树。
	handler := contractRecordingHandler(t, srv.Router())
	// sessionCookie 是管理员登录后得到的认证会话。
	sessionCookie := loginHelper(t, handler)
	// ctx 是写入拒绝夹具使用的上下文。
	ctx := context.Background()
	// today 是查询使用的 UTC 日期。
	today := time.Now().UTC().Format("2006-01-02")
	// rejectedErr 是非法任务类型写入账本时必须返回的错误；nil 说明白名单被意外放宽。
	if rejectedErr := store.AIUsage.Record(ctx, db.AIUsageRecord{CookieID: "acc1", Provider: "openai", Model: "gpt", TaskType: "intent-extract", PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, DurationMS: 30, Status: "success"}); rejectedErr == nil {
		t.Fatal("非白名单任务类型必须被拒绝")
	}
	// req 是显式指定当天日期范围的用量查询请求。
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/ai-usage?start_date="+today+"&end_date="+today, nil)
	req.AddCookie(sessionCookie)
	// recorder 是捕获用量响应的记录器。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("usage status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	// response 是用量查询具名响应 DTO。
	var response aiUsageReportResponse
	// decodeErr 是用量响应 JSON 反序列化失败的原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &response); decodeErr != nil {
		t.Fatalf("decode usage response: %v", decodeErr)
	}
	if len(response.Items) != 0 || response.Totals.Calls != 0 {
		t.Fatalf("被拒绝的任务类型不得出现在用量查询结果: items=%+v totals=%+v", response.Items, response.Totals)
	}
}
