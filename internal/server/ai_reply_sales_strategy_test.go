package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestAIReplySalesStrategyContractLifecycle 验证对话策略字段在单账号读写、列表与版本化契约中的完整行为：
// 未配置默认 standard；省略字段保留已保存值；显式空串归一为 standard；非法值返回 400 且不覆盖旧值。
func TestAIReplySalesStrategyContractLifecycle(t *testing.T) {
	// srv 是带管理员账号 acc1 的 HTTP 测试服务。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是完整路由树。
	handler := srv.Router()
	// sessionCookie 是管理员登录会话凭证。
	sessionCookie := loginHelper(t, handler)
	// put 向指定路径发送账号 AI 设置更新请求。
	put := func(path, body string) *httptest.ResponseRecorder {
		// request 保存本次 PUT 请求。
		request := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
		request.AddCookie(sessionCookie)
		// recorder 收集本次响应。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}
	// getSettings 从指定路径读取 AI 设置响应 JSON。
	getSettings := func(path string) map[string]any {
		// request 保存本次 GET 请求。
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.AddCookie(sessionCookie)
		// recorder 收集本次响应。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("读取设置失败: %d %s", recorder.Code, recorder.Body.String())
		}
		// value 保存解码后的响应字段。
		var value map[string]any
		// decodeErr 保存响应 JSON 解码错误。
		decodeErr := json.Unmarshal(recorder.Body.Bytes(), &value)
		if decodeErr != nil {
			t.Fatalf("设置响应不是 JSON: %s", recorder.Body.String())
		}
		return value
	}
	// base 是除对话策略外的合法请求字段。
	const base = `"ai_enabled":true,"auto_adjust_price_enabled":false,"max_discount_percent":10,"max_discount_amount":50,"max_bargain_rounds":3,"custom_prompts":"","ai_mode":"full_service"`

	// defaultStrategy 验证未保存配置时返回默认 standard。
	defaultStrategy := getSettings("/ai-reply-settings/acc1")["sales_strategy"]
	if defaultStrategy != "standard" {
		t.Fatalf("未保存配置默认策略应为 standard，got %v", defaultStrategy)
	}
	// saveSmartRec 保存显式写入 smart_sales 策略的 HTTP 响应。
	saveSmartRec := put("/api/v1/settings/ai-reply/acc1", `{`+base+`,"sales_strategy":"smart_sales"}`)
	if saveSmartRec.Code != http.StatusOK {
		t.Fatalf("显式保存 smart_sales 失败: %d %s", saveSmartRec.Code, saveSmartRec.Body.String())
	}
	// savedStrategy 验证单账号版本化读取返回刚保存的 smart_sales。
	savedStrategy := getSettings("/api/v1/settings/ai-reply/acc1")["sales_strategy"]
	if savedStrategy != "smart_sales" {
		t.Fatalf("保存后应读取到 smart_sales，got %v", savedStrategy)
	}
	// list 保存列表接口返回的按账号索引映射。
	list := getSettings("/api/v1/settings/ai-reply")
	// accEntry 保存 acc1 在列表响应中的设置对象。
	accEntry, ok := list["acc1"].(map[string]any)
	if !ok || accEntry["sales_strategy"] != "smart_sales" {
		t.Fatalf("列表接口应返回已保存的 sales_strategy，got %v", list)
	}
	// omitFieldRec 验证兼容旧路径省略 sales_strategy 字段时沿用已保存值。
	omitFieldRec := put("/ai-reply-settings/acc1", `{`+base+`}`)
	if omitFieldRec.Code != http.StatusOK {
		t.Fatalf("省略 sales_strategy 保存失败: %d %s", omitFieldRec.Code, omitFieldRec.Body.String())
	}
	// preservedStrategy 验证省略字段后已保存的 smart_sales 未被重置。
	preservedStrategy := getSettings("/ai-reply-settings/acc1")["sales_strategy"]
	if preservedStrategy != "smart_sales" {
		t.Fatalf("省略字段必须保留已保存的 smart_sales，got %v", preservedStrategy)
	}
	// invalidRec 验证非法策略标签返回 400。
	invalidRec := put("/ai-reply-settings/acc1", `{`+base+`,"sales_strategy":"aggressive"}`)
	if invalidRec.Code != http.StatusBadRequest {
		t.Fatalf("非法策略必须返回 400，got %d %s", invalidRec.Code, invalidRec.Body.String())
	}
	// unchangedStrategy 验证非法请求未覆盖旧策略。
	unchangedStrategy := getSettings("/ai-reply-settings/acc1")["sales_strategy"]
	if unchangedStrategy != "smart_sales" {
		t.Fatalf("非法保存不得改动旧策略，got %v", unchangedStrategy)
	}
	// blankRec 验证显式提交空白字符串时归一为 standard。
	blankRec := put("/ai-reply-settings/acc1", `{`+base+`,"sales_strategy":"  "}`)
	if blankRec.Code != http.StatusOK {
		t.Fatalf("空白策略应归一保存: %d %s", blankRec.Code, blankRec.Body.String())
	}
	// normalizedStrategy 验证空白策略回读后为 standard。
	normalizedStrategy := getSettings("/ai-reply-settings/acc1")["sales_strategy"]
	if normalizedStrategy != "standard" {
		t.Fatalf("空白策略应归一为 standard，got %v", normalizedStrategy)
	}
}
