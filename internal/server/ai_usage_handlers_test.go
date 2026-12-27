package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// TestAIUsageHandlerReturnsAggregatedUsage 验证用量接口返回当前用户的聚合用量、估算费用和查询窗口。
func TestAIUsageHandlerReturnsAggregatedUsage(t *testing.T) {
	// srv、store、cleanup 是带管理员和 acc1 账号的 HTTP 测试服务。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是当前测试使用的完整路由树。
	handler := contractRecordingHandler(t, srv.Router())
	// sessionCookie 是管理员登录后得到的认证会话。
	sessionCookie := loginHelper(t, handler)
	// ctx 是写入用量夹具使用的上下文。
	ctx := context.Background()
	// today 是用量夹具所属的 UTC 日期，确保落在默认查询窗口内。
	today := time.Now().UTC().Format("2006-01-02")
	// startDate、endDate 是显式传入查询接口的日期范围。
	startDate, endDate := today, today
	// recordErr 是写入一条成功用量和一条失败用量的错误。
	recordErr := store.AIUsage.Record(ctx, db.AIUsageRecord{CookieID: "acc1", Provider: "openai", Model: "gpt", TaskType: "text", PromptTokens: 100, CompletionTokens: 50, TotalTokens: 150, DurationMS: 20, Status: "success"})
	if recordErr != nil {
		t.Fatal(recordErr)
	}
	recordErr = store.AIUsage.Record(ctx, db.AIUsageRecord{CookieID: "acc1", Provider: "openai", Model: "gpt", TaskType: "text", PromptTokens: 10, CompletionTokens: 0, TotalTokens: 10, DurationMS: 5, Status: "failed", ErrorKind: "http_error"})
	if recordErr != nil {
		t.Fatal(recordErr)
	}
	// priceErr 是写入输入 Token 单价的错误：2 元/百万 Token，即 2000000 微元，供用量报表计算输入费用。
	if priceErr := store.Settings.Set(ctx, "ai_prompt_price_micros_per_million", "2000000"); priceErr != nil {
		t.Fatal(priceErr)
	}
	// priceErr 是写入输出 Token 单价的错误：8 元/百万 Token，即 8000000 微元，供用量报表计算输出费用。
	if priceErr := store.Settings.Set(ctx, "ai_completion_price_micros_per_million", "8000000"); priceErr != nil {
		t.Fatal(priceErr)
	}

	// req 是带显式日期范围的用量查询请求。
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/ai-usage?start_date="+startDate+"&end_date="+endDate, nil)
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
	// promptCost 是输入费用：110 Token × 2 元/百万 = 220 微元，向下取整。
	// completionCost 是输出费用：50 Token × 8 元/百万 = 400 微元。
	if response.Totals.Calls != 2 || response.Totals.FailedCalls != 1 || response.Totals.PromptTokens != 110 || response.Totals.CompletionTokens != 50 {
		t.Fatalf("usage totals=%+v", response.Totals)
	}
	if response.TotalCost.PromptMicros != 220 || response.TotalCost.CompletionMicros != 400 || response.TotalCost.TotalMicros != 620 {
		t.Fatalf("usage cost=%+v", response.TotalCost)
	}
	if response.StartDate != startDate || response.EndDate != endDate {
		t.Fatalf("usage range=%s..%s", response.StartDate, response.EndDate)
	}
	if len(response.Items) != 1 || response.Items[0].Model != "gpt" || response.Items[0].TaskType != "text" {
		t.Fatalf("usage items=%+v", response.Items)
	}
}

// TestAIUsageHandlerDefaultsRangeAndReturnsEmptyArray 验证不传日期时使用默认窗口，且无数据时 items 为空数组而非 null。
func TestAIUsageHandlerDefaultsRangeAndReturnsEmptyArray(t *testing.T) {
	// srv、_、cleanup 是不写用量夹具的 HTTP 测试服务。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是当前测试使用的完整路由树。
	handler := contractRecordingHandler(t, srv.Router())
	// sessionCookie 是管理员登录后得到的认证会话。
	sessionCookie := loginHelper(t, handler)
	// req 是不带日期参数的用量查询请求。
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/ai-usage", nil)
	req.AddCookie(sessionCookie)
	// recorder 是捕获用量响应的记录器。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("usage status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	// body 是原始响应文本，用于断言 items 是 JSON 数组而不是 null。
	body := recorder.Body.String()
	if !strings.Contains(body, `"items":[]`) {
		t.Fatalf("empty usage must serialize items as []: %s", body)
	}
	// response 是用量查询具名响应 DTO。
	var response aiUsageReportResponse
	// decodeErr 是用量响应 JSON 反序列化失败的原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &response); decodeErr != nil {
		t.Fatalf("decode usage response: %v", decodeErr)
	}
	// expectedStart 是默认窗口（最近 7 天含今天）的起始日期。
	expectedStart := time.Now().UTC().AddDate(0, 0, -6).Format("2006-01-02")
	if response.StartDate != expectedStart || response.EndDate != time.Now().UTC().Format("2006-01-02") {
		t.Fatalf("default range=%s..%s", response.StartDate, response.EndDate)
	}
	if response.Items == nil || len(response.Items) != 0 {
		t.Fatalf("empty usage items must be non-nil empty slice: %+v", response.Items)
	}
}

// TestAIUsageHandlerRejectsUnauthenticatedAndInvalidRange 验证未登录返回 401，日期格式错误或跨度过大返回 400。
func TestAIUsageHandlerRejectsUnauthenticatedAndInvalidRange(t *testing.T) {
	// srv、_、cleanup 是 HTTP 测试服务。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是当前测试使用的完整路由树。
	handler := contractRecordingHandler(t, srv.Router())
	// sessionCookie 是管理员登录后得到的认证会话。
	sessionCookie := loginHelper(t, handler)
	// anonymousRecorder 是未携带会话的请求记录器。
	anonymousRecorder := httptest.NewRecorder()
	handler.ServeHTTP(anonymousRecorder, httptest.NewRequest(http.MethodGet, "/api/v1/settings/ai-usage", nil))
	if anonymousRecorder.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous usage status=%d body=%s", anonymousRecorder.Code, anonymousRecorder.Body.String())
	}
	// cases 是应当被拒绝的日期参数组合。
	cases := []struct {
		// name 是失败输出使用的场景名称。
		name string
		// query 是原始查询串。
		query string
	}{
		{name: "bad-format", query: "start_date=2026-13-01&end_date=2026-13-02"},
		{name: "start-after-end", query: "start_date=2026-02-01&end_date=2026-01-01"},
		{name: "range-too-wide", query: "start_date=2024-01-01&end_date=2026-01-01"},
	}
	// testCase 是当前遍历的非法日期场景。
	for _, testCase := range cases {
		// req 是携带会话但日期非法的用量查询请求。
		req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/ai-usage?"+testCase.query, nil)
		req.AddCookie(sessionCookie)
		// recorder 是捕获拒绝响应的记录器。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s: status=%d body=%s", testCase.name, recorder.Code, recorder.Body.String())
		}
	}
}

// TestAIReplySettingsBudgetFieldsRoundTrip 验证四个预算字段可以保存、读取，且旧客户端省略它们时保留旧值。
func TestAIReplySettingsBudgetFieldsRoundTrip(t *testing.T) {
	// srv、store、cleanup 是带管理员和 acc1 账号的 HTTP 测试服务。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是当前测试使用的完整路由树。
	handler := contractRecordingHandler(t, srv.Router())
	// sessionCookie 是管理员登录后得到的认证会话。
	sessionCookie := loginHelper(t, handler)
	// updateReq 是同时提交四项预算的更新请求。
	updateReq := httptest.NewRequest(http.MethodPut, "/api/v1/settings/ai-reply/acc1", strings.NewReader(`{"ai_enabled":true,"max_discount_percent":10,"max_discount_amount":100,"max_bargain_rounds":3,"max_calls_per_chat":5,"max_calls_per_message":1,"max_duration_ms_per_chat":60000,"max_duration_ms_per_message":15000}`))
	updateReq.AddCookie(sessionCookie)
	// updateRecorder 是捕获更新响应的记录器。
	updateRecorder := httptest.NewRecorder()
	handler.ServeHTTP(updateRecorder, updateReq)
	if updateRecorder.Code != http.StatusOK {
		t.Fatalf("update status=%d body=%s", updateRecorder.Code, updateRecorder.Body.String())
	}
	// getReq 是读取 acc1 AI 设置的请求。
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/settings/ai-reply/acc1", nil)
	getReq.AddCookie(sessionCookie)
	// getRecorder 是捕获读取响应的记录器。
	getRecorder := httptest.NewRecorder()
	handler.ServeHTTP(getRecorder, getReq)
	// settings 是读取并反序列化后的 AI 设置 DTO。
	var settings aiReplySettingsResponse
	// decodeErr 是读取响应 JSON 反序列化失败的原因。
	if decodeErr := json.Unmarshal(getRecorder.Body.Bytes(), &settings); decodeErr != nil {
		t.Fatalf("decode settings: %v", decodeErr)
	}
	if settings.MaxCallsPerChat != 5 || settings.MaxCallsPerMessage != 1 || settings.MaxDurationMSPerChat != 60000 || settings.MaxDurationMSPerMessage != 15000 {
		t.Fatalf("budget fields not round-tripped: %+v", settings)
	}
	// 旧客户端未提交反向改价字段时，首次保存的账号必须默认关闭，不得因缺省而意外开启。
	if settings.ReversePriceEnabled {
		t.Fatalf("省略反向改价字段的新账号必须默认关闭: %+v", settings)
	}
	// legacyReq 是旧客户端不含预算字段的更新请求，必须保留已保存的预算。
	legacyReq := httptest.NewRequest(http.MethodPut, "/api/v1/settings/ai-reply/acc1", strings.NewReader(`{"ai_enabled":true,"max_discount_percent":15,"max_discount_amount":100,"max_bargain_rounds":3}`))
	legacyReq.AddCookie(sessionCookie)
	// legacyRecorder 是捕获旧客户端更新响应的记录器。
	legacyRecorder := httptest.NewRecorder()
	handler.ServeHTTP(legacyRecorder, legacyReq)
	if legacyRecorder.Code != http.StatusOK {
		t.Fatalf("legacy update status=%d body=%s", legacyRecorder.Code, legacyRecorder.Body.String())
	}
	// stored 是直接从仓储读取的账号设置，用于验证预算未被旧客户端清零。
	stored, storedErr := store.AIReply.Get(context.Background(), "acc1")
	if storedErr != nil {
		t.Fatal(storedErr)
	}
	if stored.MaxCallsPerChat != 5 || stored.MaxCallsPerMessage != 1 || stored.MaxDurationMSPerChat != 60000 || stored.MaxDurationMSPerMessage != 15000 {
		t.Fatalf("legacy client must preserve budget: %+v", stored)
	}
	// negativeReq 是提交负数预算的更新请求，必须被拒绝。
	negativeReq := httptest.NewRequest(http.MethodPut, "/api/v1/settings/ai-reply/acc1", strings.NewReader(`{"ai_enabled":true,"max_discount_percent":10,"max_discount_amount":100,"max_bargain_rounds":3,"max_calls_per_chat":-1}`))
	negativeReq.AddCookie(sessionCookie)
	// negativeRecorder 是捕获负数预算响应的记录器。
	negativeRecorder := httptest.NewRecorder()
	handler.ServeHTTP(negativeRecorder, negativeReq)
	if negativeRecorder.Code != http.StatusBadRequest {
		t.Fatalf("negative budget status=%d body=%s", negativeRecorder.Code, negativeRecorder.Body.String())
	}
}
