package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"xianyu-go/internal/adapter/sourcing/alibaba1688"
)

// TestRunCLISuccessAndNoSecretLeak 验证探测 CLI 输出脱敏 JSON 且绝不泄露凭据。
func TestRunCLISuccessAndNoSecretLeak(t *testing.T) {
	// secretSentinel 与 tokenSentinel 用于检测输出中是否残留凭据。
	const (
		secretSentinel = "probe-secret-must-not-appear"
		tokenSentinel  = "probe-token-must-not-appear"
	)
	// srv 模拟只读商品查询成功响应。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// err 保存解析测试服务收到的表单请求时的错误。
		if err := r.ParseForm(); err != nil {
			t.Errorf("解析请求表单失败: %v", err)
		}
		// id 保存本次探测的商品 ID。
		id := r.Form.Get("productID")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"productInfo":{"productID":"` + id + `","subject":"测试商品","referencePrice":"12.00"}}`))
	}))
	defer srv.Close()

	// stdout 与 stderr 捕获 CLI 输出以便断言脱敏性。
	var stdout, stderr bytes.Buffer
	// cfg 使用离线测试客户端和短节流间隔。
	cfg := alibaba1688.Config{
		AppKey:      "probe-key",
		AppSecret:   secretSentinel,
		AccessToken: tokenSentinel,
		GatewayURL:  srv.URL,
		MinInterval: time.Millisecond,
		HTTPClient:  srv.Client(),
	}
	// code 保存 CLI 退出码。
	code := runCLI([]string{"-items", "111,222,111"}, func(string) string { return "" }, &stdout, &stderr, &cfg)
	if code != 0 {
		t.Fatalf("预期退出码 0，实际 %d，stderr=%s", code, stderr.String())
	}
	// combined 保存全部输出内容。
	combined := stdout.String() + stderr.String()
	if strings.Contains(combined, secretSentinel) || strings.Contains(combined, tokenSentinel) {
		t.Fatalf("CLI 输出泄露凭据: %s", combined)
	}
	// report 验证去重后的请求数量与成功数。
	var report probeReport
	// err 保存反序列化探测汇总报告 JSON 时的错误。
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("解析输出 JSON 失败: %v", err)
	}
	if report.TotalRequested != 2 || report.Executed != 2 || report.Succeeded != 2 || report.Aborted {
		t.Fatalf("探测统计异常: %+v", report)
	}
}

// TestRunCLIAbortsOnRateLimit 验证首批请求命中限流时 CLI 立即终止后续探测。
func TestRunCLIAbortsOnRateLimit(t *testing.T) {
	// hits 记录上游实际收到的请求次数。
	var hits atomic.Int32
	// srv 在首次调用即返回限流错误，后续若继续调用将导致断言失败。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error_code":"GW_FLOW_LIMIT","error_message":"raw-secret-limit-body"}`))
	}))
	defer srv.Close()

	// stdout 与 stderr 捕获输出。
	var stdout, stderr bytes.Buffer
	// cfg 指向限流测试服务。
	cfg := alibaba1688.Config{
		AppKey:      "probe-key",
		AppSecret:   "probe-secret",
		AccessToken: "probe-token",
		GatewayURL:  srv.URL,
		MinInterval: time.Millisecond,
		HTTPClient:  srv.Client(),
		Sleep:       func(_ context.Context, _ time.Duration) error { return nil },
	}
	// code 预期为非 0。
	code := runCLI([]string{"-items", "101,102,103"}, func(string) string { return "" }, &stdout, &stderr, &cfg)
	if code == 0 {
		t.Fatal("触发限流时预期非 0 退出码")
	}
	if hits.Load() != 1 {
		t.Fatalf("命中限流后应立即中止批次，实际请求 %d 次", hits.Load())
	}
	// report 验证终止标记和原因。
	var report probeReport
	// err 保存反序列化限流中止报告 JSON 时的错误。
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("解析输出 JSON 失败: %v", err)
	}
	if !report.Aborted || report.AbortReason != alibaba1688.ErrKindRateLimited || report.Executed != 1 {
		t.Fatalf("中止报告异常: %+v", report)
	}
	if strings.Contains(stdout.String(), "raw-secret-limit-body") {
		t.Fatalf("报告泄露了原始上游响应正文: %s", stdout.String())
	}
}

// TestParseProbeConfigLimitsAndEnv 验证商品数量硬上限与仅从环境变量读取凭据。
func TestParseProbeConfigLimitsAndEnv(t *testing.T) {
	// envMap 模拟最小环境变量集合。
	envMap := map[string]string{
		"ALIBABA1688_APP_KEY":      "env-key",
		"ALIBABA1688_APP_SECRET":   "env-secret",
		"ALIBABA1688_ACCESS_TOKEN": "env-token",
	}
	// getenv 按测试映射返回环境变量值。
	getenv := func(k string) string { return envMap[k] }
	// err 保存超限商品列表解析预期产生的校验错误。
	if _, err := parseProbeConfig([]string{"-items", "1,2,3,4,5,6"}, getenv, nil); err == nil {
		t.Fatal("超过 5 个商品 ID 应被硬上限拒绝")
	}
	// err 保存空商品列表解析预期产生的校验错误。
	if _, err := parseProbeConfig([]string{"-items", " , "}, getenv, nil); err == nil {
		t.Fatal("空商品列表应被拒绝")
	}
	// cfg 验证三要素环境变量正确注入。
	cfg, err := parseProbeConfig([]string{"-items", "1,2"}, getenv, nil)
	if err != nil {
		t.Fatalf("解析合法配置失败: %v", err)
	}
	if cfg.clientCfg.AppKey != "env-key" || cfg.clientCfg.AppSecret != "env-secret" || cfg.clientCfg.AccessToken != "env-token" {
		t.Fatalf("环境变量映射不符")
	}
}
