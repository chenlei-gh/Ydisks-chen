package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// resaleStaleSummaryFixture 是一份脱敏的调价说明输入，金额均为分。
func resaleStaleSummaryFixture() resaleapp.StaleSummaryPrompt {
	return resaleapp.StaleSummaryPrompt{
		ReferencePriceCents: 18000,
		AfterDays:           []int{7, 14, 30},
		RungPricesCents:     []int64{16200, 15300, 14400},
		AllowedPricesCents:  []int64{18000, 16200, 15300, 14400},
		SampleCount:         12,
		PressureDays:        9,
		BuyerMaxOfferCents:  14000,
		BuyerQuestions:      []string{"有发票吗", "电池健康度多少"},
		Mode:                "ladder_v1",
	}
}

// resaleCopyFixture 是一份换题文案输入，覆盖全部字段。
func resaleCopyFixture() resaleapp.CopyPrompt {
	return resaleapp.CopyPrompt{
		CurrentTitle:       "iPhone 13 128G 星光色",
		CurrentDescription: "国行在保，电池 89%",
		SyncedFacts:        "双卡双待，无拆修",
		Category:           "手机",
		ConditionNote:      "95 新",
		Accessories:        "原装充电器、数据线",
		SerialNo:           "F2LXYZ000",
		Unboxed:            true,
		FlawNote:           "边框有细微划痕，屏幕左上角有一处压伤",
		BuyerQuestions:     []string{"有发票吗", "支持验机吗"},
	}
}

// TestBuildResaleStaleSummaryPromptExcludesCostLabels 验证调价说明提示词只包含白名单金额与档位事实，
// 不得出现底价、成本、买入价、利润等内部价格标签，也不得把买家最高出价以外的不相关金额带进去。
func TestBuildResaleStaleSummaryPromptExcludesCostLabels(t *testing.T) {
	// prompt 是拼装后的调价说明用户消息。
	prompt := BuildResaleStaleSummaryPrompt(resaleStaleSummaryFixture())
	// forbidden 是提示词中绝不允许出现的内部价格标签。
	for _, forbidden := range []string{"底价", "成本", "买入价", "利润", "FloorPrice", "BuyPrice"} {
		if strings.Contains(prompt, forbidden) {
			t.Fatalf("调价说明提示词不得包含内部价格标签 %q: %q", forbidden, prompt)
		}
	}
	// wantContains 是提示词必须包含的事实片段。
	for _, want := range []string{"180", "162", "7 天", "30 天", "压货", "12", "140", "有发票吗", "ladder_v1"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("调价说明提示词必须包含事实 %q: %q", want, prompt)
		}
	}
}

// TestBuildResaleCopyPromptIncludesFacts 验证换题提示词包含全部给定事实，空字段整段省略。
func TestBuildResaleCopyPromptIncludesFacts(t *testing.T) {
	// prompt 是覆盖全部字段的换题用户消息。
	prompt := BuildResaleCopyPrompt(resaleCopyFixture())
	// wantContains 是提示词必须包含的事实片段。
	for _, want := range []string{"iPhone 13", "国行在保", "双卡双待", "手机", "95 新", "原装充电器", "F2LXYZ000", "已拆封", "压伤", "支持验机吗"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("换题提示词必须包含事实 %q: %q", want, prompt)
		}
	}
	// empty 是各字段为空的输入；除拆封状态外不应输出任何带空值的标签行。
	empty := BuildResaleCopyPrompt(resaleapp.CopyPrompt{})
	if !strings.Contains(empty, "未拆封") {
		t.Fatalf("拆封状态必须始终给出: %q", empty)
	}
	if strings.Contains(empty, "当前标题：\n") || strings.Contains(empty, "瑕疵说明") || strings.Contains(empty, "买家常见提问") {
		t.Fatalf("空字段必须整段省略: %q", empty)
	}
}

// staleTextAIServer 启动一个 OpenAI 兼容的本地替身服务器，并记录每次请求的关键事实。
// handler 用于自定义响应；返回值是服务器与请求记录器。测试结束时必须调用 server.Close。
func staleTextAIServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, request resaleAIChatRequest)) (*httptest.Server, *staleTextAIRequests) {
	t.Helper()
	// requests 记录到达的请求事实。
	requests := &staleTextAIRequests{}
	// server 是绑定回环地址的替身服务器；回环地址不受出站策略限制。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// request 是解析后的对话请求体；解析失败直接返回 400。
		var request resaleAIChatRequest
		// decodeErr 表示请求体不是合法 JSON。
		if decodeErr := json.NewDecoder(r.Body).Decode(&request); decodeErr != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		requests.add(r, request)
		handler(w, r, request)
	}))
	t.Cleanup(server.Close)
	return server, requests
}

// staleTextAIRequests 是替身服务器收到的请求记录；处理器与测试主协程并发访问，全部字段受互斥保护。
type staleTextAIRequests struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// count 是收到的请求总数，用于断言单次调用不重试。
	count int
	// paths 是各请求的路径，用于断言端点拼接。
	paths []string
	// authorizations 是各请求的 Authorization 头，用于断言密钥只出现在请求头。
	authorizations []string
	// bodies 是各请求的解析后请求体。
	bodies []resaleAIChatRequest
}

// add 追加一条请求记录。
func (r *staleTextAIRequests) add(httpRequest *http.Request, request resaleAIChatRequest) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.count++
	r.paths = append(r.paths, httpRequest.URL.Path)
	r.authorizations = append(r.authorizations, httpRequest.Header.Get("Authorization"))
	r.bodies = append(r.bodies, request)
}

// snapshot 返回请求记录的副本，与内部切片解耦。
func (r *staleTextAIRequests) snapshot() (int, []string, []string, []resaleAIChatRequest) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// paths 是各请求路径的副本。
	paths := append([]string(nil), r.paths...)
	// authorizations 是各请求 Authorization 头的副本。
	authorizations := append([]string(nil), r.authorizations...)
	// bodies 是各请求体的副本。
	bodies := append([]resaleAIChatRequest(nil), r.bodies...)
	return r.count, paths, authorizations, bodies
}

// staleTextAIClientFactory 返回把请求导向指定服务器的出站客户端工厂，忽略基础地址。
// server 是替身服务器；返回值是注入给适配器的工厂。
func staleTextAIClientFactory(server *httptest.Server) func(string) (*http.Client, error) {
	return func(string) (*http.Client, error) {
		return server.Client(), nil
	}
}

// writeStaleTextAIContent 按固定 OpenAI 兼容形状写出一条模型回复。
// w 是响应写入器；content 是模型正文；promptTokens、completionTokens 是用量字段。
func writeStaleTextAIContent(w http.ResponseWriter, content string, promptTokens, completionTokens int) {
	w.Header().Set("Content-Type", "application/json")
	// encodeErr 保存编码失败原因；固定结构不会失败，失败即测试基础设施故障。
	if encodeErr := json.NewEncoder(w).Encode(map[string]any{
		"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": content}}},
		"usage":   map[string]any{"prompt_tokens": promptTokens, "completion_tokens": completionTokens, "total_tokens": promptTokens + completionTokens},
	}); encodeErr != nil {
		http.Error(w, "encode failed", http.StatusInternalServerError)
	}
}

// newStaleTextAI 构造注入替身服务器的文本模型适配器。
// server 是替身服务器；config 是配置替身；recorder 是记账替身；返回值是待测适配器。
func newStaleTextAI(server *httptest.Server, config AIConfigReader, recorder ResaleAIUsageRecorder) *ResaleStaleTextAI {
	return NewResaleStaleTextAIWithClientFactory(config, recorder, staleTextAIClientFactory(server))
}

// TestResaleStaleTextAISummarySuccess 验证调价说明成功路径：恰好一次请求、温度为 0、提示词不含内部价格标签、
// 模型正文被解析、按调价说明任务类型记账且错误标签为空。
func TestResaleStaleTextAISummarySuccess(t *testing.T) {
	// server、requests 是替身服务器与请求记录器；模型回复一段带解释文字的 JSON。
	server, requests := staleTextAIServer(t, func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
		writeStaleTextAIContent(w, "好的，以下是说明：{\"summary\":\"已压货 9 天，参考价 180 元，建议降到 162 元加快出手。\"}", 120, 40)
	})
	// config 是配置齐全的替身；地址指向替身服务器的 /v1 前缀，验证端点拼接在真实请求上生效。
	config := &fakeResaleAIConfig{baseURL: server.URL + "/v1", apiKey: "test-key", model: "qwen-light"}
	// recorder 是记账替身。
	recorder := &fakeResaleAIUsageRecorder{}
	// textAI 是待测适配器。
	textAI := newStaleTextAI(server, config, recorder)

	// summary、generateErr 是调价说明与失败原因。
	summary, generateErr := textAI.GenerateStaleSummary(context.Background(), testResaleUserID, resaleStaleSummaryFixture())
	if generateErr != nil {
		t.Fatalf("GenerateStaleSummary: %v", generateErr)
	}
	if summary != "已压货 9 天，参考价 180 元，建议降到 162 元加快出手。" {
		t.Fatalf("说明文本必须取自模型 JSON 并裁剪空白，got %q", summary)
	}
	// count、paths、authorizations、bodies 是请求记录快照。
	count, paths, authorizations, bodies := requests.snapshot()
	if count != 1 {
		t.Fatalf("单次调用必须恰好一次请求，got %d", count)
	}
	if paths[0] != "/v1/chat/completions" {
		t.Fatalf("必须拼成 chat/completions 端点，got %q", paths[0])
	}
	if authorizations[0] != "Bearer test-key" {
		t.Fatalf("密钥必须以 Bearer 形式写入请求头，got %q", authorizations[0])
	}
	if bodies[0].Temperature != 0 || bodies[0].Model != "qwen-light" {
		t.Fatalf("温度必须为 0 且模型名来自配置，got %+v", bodies[0])
	}
	// userContent 是用户消息正文，用于确认不含内部价格标签。
	userContent := bodies[0].Messages[1].Content
	// forbidden 是当前遍历的禁止标签。
	for _, forbidden := range []string{"底价", "成本", "买入价", "利润"} {
		if strings.Contains(userContent, forbidden) || strings.Contains(bodies[0].Messages[0].Content, forbidden) {
			t.Fatalf("调价说明提示词不得包含内部价格标签 %q", forbidden)
		}
	}
	// record 是唯一一条记账记录。
	record := recorder.only(t)
	if record.TaskType != db.ResaleAIUsageTaskStaleTip || record.ErrorKind != "" || record.Status != "success" {
		t.Fatalf("调价说明必须按 stale_tip 任务类型记成功账，got %+v", record)
	}
	if record.PromptTokens != 120 || record.CompletionTokens != 40 || record.TotalTokens != 160 {
		t.Fatalf("token 用量必须取自上游，got %+v", record)
	}
	// parsed、parseErr 是替身服务器地址的解析结果；记账只按主机名归属，不含端口。
	parsed, parseErr := url.Parse(server.URL)
	if parseErr != nil {
		t.Fatalf("解析替身服务器地址失败: %v", parseErr)
	}
	if record.Model != "qwen-light" || record.Provider != parsed.Hostname() {
		t.Fatalf("记账必须记录实际模型与主机名，got %+v", record)
	}
}

// TestResaleStaleTextAICopySuccess 验证换题文案成功路径：提示词含全部事实与约束、模型 JSON 被解析、按换题任务类型记账。
func TestResaleStaleTextAICopySuccess(t *testing.T) {
	// server、requests 是替身服务器与请求记录器；模型回复纯 JSON。
	server, requests := staleTextAIServer(t, func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
		writeStaleTextAIContent(w, `{"title":"iPhone 13 128G 星光色 95新","description":"国行在保，双卡双待，配件齐全。"}`, 200, 60)
	})
	// config 是配置齐全的替身；地址指向替身服务器。
	config := &fakeResaleAIConfig{baseURL: server.URL + "/v1", apiKey: "test-key", model: "qwen-light"}
	// recorder 是记账替身。
	recorder := &fakeResaleAIUsageRecorder{}
	// textAI 是待测适配器。
	textAI := newStaleTextAI(server, config, recorder)

	// draft、generateErr 是换题草稿与失败原因。
	draft, generateErr := textAI.GenerateCopyAdvice(context.Background(), testResaleUserID, resaleCopyFixture())
	if generateErr != nil {
		t.Fatalf("GenerateCopyAdvice: %v", generateErr)
	}
	if draft.Title != "iPhone 13 128G 星光色 95新" || draft.Description != "国行在保，双卡双待，配件齐全。" {
		t.Fatalf("标题与描述必须取自模型 JSON，got %+v", draft)
	}
	// count、_、authorizations、bodies 是请求记录快照。
	count, _, authorizations, bodies := requests.snapshot()
	if count != 1 {
		t.Fatalf("单次调用必须恰好一次请求，got %d", count)
	}
	if authorizations[0] != "Bearer test-key" {
		t.Fatalf("密钥必须以 Bearer 形式写入请求头，got %q", authorizations[0])
	}
	// systemPrompt、userContent 分别是系统提示词与用户消息。
	systemPrompt, userContent := bodies[0].Messages[0].Content, bodies[0].Messages[1].Content
	// want 是当前遍历的必含约束。
	for _, want := range []string{"不得淡化", "站外联系方式", "255", "600"} {
		if !strings.Contains(systemPrompt, want) {
			t.Fatalf("系统提示词必须包含约束 %q: %q", want, systemPrompt)
		}
	}
	// fact 是当前遍历的必含事实片段。
	for _, fact := range []string{"压伤", "F2LXYZ000", "已拆封"} {
		if !strings.Contains(userContent, fact) {
			t.Fatalf("用户消息必须包含事实 %q: %q", fact, userContent)
		}
	}
	// record 是唯一一条记账记录。
	record := recorder.only(t)
	if record.TaskType != db.ResaleAIUsageTaskRetitle || record.ErrorKind != "" {
		t.Fatalf("换题文案必须按 retitle 任务类型记成功账，got %+v", record)
	}
}

// TestResaleStaleTextAIUnconfiguredMakesNoRequest 验证配置缺失时在发请求前返回错误并记 config 失败账，零 HTTP 请求。
func TestResaleStaleTextAIUnconfiguredMakesNoRequest(t *testing.T) {
	// cases 是「名称、配置」组合，覆盖地址、密钥、模型各自缺失与配置读取失败。
	cases := []struct {
		// name 是子测试名称。
		name string
		// config 是按用例构造的配置替身。
		config *fakeResaleAIConfig
	}{
		{name: "地址缺失", config: &fakeResaleAIConfig{apiKey: "k", model: "m"}},
		{name: "密钥缺失", config: &fakeResaleAIConfig{baseURL: "https://ai.example.test", model: "m"}},
		{name: "模型缺失", config: &fakeResaleAIConfig{baseURL: "https://ai.example.test", apiKey: "k"}},
		{name: "配置读取失败", config: &fakeResaleAIConfig{baseURL: "https://ai.example.test", apiKey: "k", model: "m", err: errors.New("settings unavailable")}},
	}
	// testCase 是当前遍历的配置组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// server、requests 是替身服务器与请求记录器；任何到达的请求都是违规。
			server, requests := staleTextAIServer(t, func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
				writeStaleTextAIContent(w, `{"summary":"x"}`, 1, 1)
			})
			// recorder 是记账替身。
			recorder := &fakeResaleAIUsageRecorder{}
			// textAI 是待测适配器。
			textAI := newStaleTextAI(server, testCase.config, recorder)

			// _、summaryErr 是调价说明结果与失败原因。
			_, summaryErr := textAI.GenerateStaleSummary(context.Background(), testResaleUserID, resaleStaleSummaryFixture())
			if summaryErr == nil {
				t.Fatalf("配置缺失必须返回错误")
			}
			// _、copyErr 是换题结果与失败原因。
			_, copyErr := textAI.GenerateCopyAdvice(context.Background(), testResaleUserID, resaleCopyFixture())
			if copyErr == nil {
				t.Fatalf("配置缺失必须返回错误")
			}
			// count 是请求总数，必须为 0。
			count, _, _, _ := requests.snapshot()
			if count != 0 {
				t.Fatalf("配置缺失时不得发出任何 HTTP 请求，got %d", count)
			}
			// records 是两条失败记账：一次调价说明、一次换题。
			records := recorder.snapshot()
			if len(records) != 2 {
				t.Fatalf("两次失败调用必须各记一条账，got %d", len(records))
			}
			if records[0].TaskType != db.ResaleAIUsageTaskStaleTip || records[0].ErrorKind != resaleAIErrorKindConfig || records[0].Status != "failed" {
				t.Fatalf("调价说明配置失败必须记 config 失败账，got %+v", records[0])
			}
			if records[1].TaskType != db.ResaleAIUsageTaskRetitle || records[1].ErrorKind != resaleAIErrorKindConfig {
				t.Fatalf("换题配置失败必须记 config 失败账，got %+v", records[1])
			}
		})
	}
}

// TestResaleStaleTextAINilConfigDegrades 验证配置端口未装配时两个方法都安全返回错误而不是 panic。
func TestResaleStaleTextAINilConfigDegrades(t *testing.T) {
	// textAI 是未注入配置端口的适配器；构造器允许 config 为 nil。
	textAI := NewResaleStaleTextAI(nil, nil)
	// summaryErr 是调价说明失败原因。
	if _, summaryErr := textAI.GenerateStaleSummary(context.Background(), 1, resaleStaleSummaryFixture()); summaryErr == nil {
		t.Fatalf("配置端口未装配必须返回错误")
	}
	// copyErr 是换题失败原因。
	if _, copyErr := textAI.GenerateCopyAdvice(context.Background(), 1, resaleCopyFixture()); copyErr == nil {
		t.Fatalf("配置端口未装配必须返回错误")
	}
}

// TestResaleStaleTextAIHTTPFailureNoRetry 验证非 2xx 响应只返回含状态码的安全错误、不重试、不泄露密钥，并按状态码类别记账。
func TestResaleStaleTextAIHTTPFailureNoRetry(t *testing.T) {
	// server、requests 是替身服务器与请求记录器；始终返回 500 与一段不该回显的正文。
	server, requests := staleTextAIServer(t, func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
		http.Error(w, "upstream secret detail", http.StatusInternalServerError)
	})
	// recorder 是记账替身。
	recorder := &fakeResaleAIUsageRecorder{}
	// textAI 是待测适配器；地址指向替身服务器，密钥故意用可识别值，用来确认它不进错误文本。
	textAI := newStaleTextAI(server, &fakeResaleAIConfig{baseURL: server.URL, apiKey: "secret-key-value", model: "m"}, recorder)

	// summaryErr 是调价说明失败原因。
	_, summaryErr := textAI.GenerateStaleSummary(context.Background(), testResaleUserID, resaleStaleSummaryFixture())
	if summaryErr == nil {
		t.Fatalf("非 2xx 必须返回错误")
	}
	if !strings.Contains(summaryErr.Error(), "HTTP 500") {
		t.Fatalf("错误必须含状态码，got %v", summaryErr)
	}
	if strings.Contains(summaryErr.Error(), "secret-key-value") || strings.Contains(summaryErr.Error(), "upstream secret detail") {
		t.Fatalf("错误不得泄露密钥或上游正文，got %v", summaryErr)
	}
	// count 是请求总数，必须为 1。
	count, _, _, _ := requests.snapshot()
	if count != 1 {
		t.Fatalf("失败不得重试，got %d 次请求", count)
	}
	// record 是唯一一条记账记录。
	record := recorder.only(t)
	if record.ErrorKind != resaleAIErrorKindHTTPStatus || record.Status != "failed" {
		t.Fatalf("非 2xx 必须按 http_status 记失败账，got %+v", record)
	}
}

// TestResaleStaleTextAIDecodeFailures 验证模型正文无法解析为对象、说明为空、缺标题三种情况分别按受控标签记账并返回错误。
func TestResaleStaleTextAIDecodeFailures(t *testing.T) {
	// cases 是「名称、模型正文、是否换题、期望标签」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// content 是模型回复正文。
		content string
		// copy 为 true 时调用换题入口。
		copy bool
		// wantKind 是期望的失败标签。
		wantKind string
	}{
		{name: "正文不含 JSON 对象", content: "抱歉，我无法处理。", wantKind: resaleAIErrorKindDecode},
		{name: "正文 JSON 损坏", content: "{\"summary\": \"缺少右花括号", wantKind: resaleAIErrorKindDecode},
		{name: "说明为空", content: "{\"summary\":\"   \"}", wantKind: resaleAIErrorKindEmptyContent},
		{name: "换题缺标题", content: "{\"title\":\"\",\"description\":\"有描述\"}", copy: true, wantKind: resaleAIErrorKindEmptyContent},
	}
	// testCase 是当前遍历的失败组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// server、_ 是替身服务器与请求记录器。
			server, _ := staleTextAIServer(t, func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
				writeStaleTextAIContent(w, testCase.content, 10, 5)
			})
			// recorder 是记账替身。
			recorder := &fakeResaleAIUsageRecorder{}
			// textAI 是待测适配器；地址指向替身服务器。
			textAI := newStaleTextAI(server, &fakeResaleAIConfig{baseURL: server.URL, apiKey: "k", model: "m"}, recorder)

			// generateErr 是对应入口的失败原因。
			var generateErr error
			if testCase.copy {
				_, generateErr = textAI.GenerateCopyAdvice(context.Background(), testResaleUserID, resaleCopyFixture())
			} else {
				_, generateErr = textAI.GenerateStaleSummary(context.Background(), testResaleUserID, resaleStaleSummaryFixture())
			}
			if generateErr == nil {
				t.Fatalf("解析失败必须返回错误")
			}
			// record 是唯一一条记账记录；解码失败时上游用量仍要如实记账。
			record := recorder.only(t)
			if record.ErrorKind != testCase.wantKind || record.Status != "failed" {
				t.Fatalf("失败标签不符: got %+v want %s", record, testCase.wantKind)
			}
			if record.PromptTokens != 10 || record.CompletionTokens != 5 {
				t.Fatalf("解析失败仍须记录上游用量，got %+v", record)
			}
		})
	}
}

// TestResaleStaleTextAIEncodedJSONAccepted 验证首尾夹带解释文字的 JSON 正文能被正确定位并解析。
func TestDecodeResaleTextJSONObject(t *testing.T) {
	// out 是解码目标。
	var out resaleStaleSummaryPayload
	// decodeErr 是解码结果。
	if decodeErr := decodeResaleTextJSONObject("根据您的要求：{\"summary\":\"建议降价\"}。以上供参考。", &out); decodeErr != nil {
		t.Fatalf("夹带解释文字的 JSON 必须可解析: %v", decodeErr)
	}
	if out.Summary != "建议降价" {
		t.Fatalf("说明文本不符，got %q", out.Summary)
	}
	// nested 是含嵌套对象的正文；必须截取到最外层右花括号。
	var nested resaleStaleSummaryPayload
	// nestedErr 是含嵌套花括号的正文的解码结果；必须成功且截取到最外层右花括号。
	if nestedErr := decodeResaleTextJSONObject("x {\"summary\":\"a {b} c\"} y", &nested); nestedErr != nil || nested.Summary != "a {b} c" {
		t.Fatalf("嵌套花括号必须正确截取，got %q err %v", nested.Summary, nestedErr)
	}
	// missingErr 是没有对象边界的解码结果，必须报错。
	missingErr := decodeResaleTextJSONObject("没有对象", &out)
	if missingErr == nil || resaleAIFailureKind(context.Background(), missingErr, "") != resaleAIErrorKindDecode {
		t.Fatalf("不含 JSON 对象必须按 decode 报错，got %v", missingErr)
	}
	// brokenErr 是对象损坏的解码结果，必须报错。
	brokenErr := decodeResaleTextJSONObject("{\"summary\": 1,}", &out)
	if brokenErr == nil || resaleAIFailureKind(context.Background(), brokenErr, "") != resaleAIErrorKindDecode {
		t.Fatalf("损坏的 JSON 必须按 decode 报错，got %v", brokenErr)
	}
	// reversedErr 是边界倒置的解码结果，必须报错。
	reversedErr := decodeResaleTextJSONObject("} {", &out)
	if reversedErr == nil {
		t.Fatalf("边界倒置必须报错")
	}
}

// TestResaleTextCompletionURL 验证端点拼接不重复 /chat/completions 并裁剪末尾斜杠。
func TestResaleTextCompletionURL(t *testing.T) {
	// cases 是「输入、期望输出」组合。
	cases := map[string]string{
		"https://ai.example.test/v1":                   "https://ai.example.test/v1/chat/completions",
		"  https://ai.example.test/v1/  ":              "https://ai.example.test/v1/chat/completions",
		"https://ai.example.test/v1/chat/completions":  "https://ai.example.test/v1/chat/completions",
		"https://ai.example.test/v1/chat/completions/": "https://ai.example.test/v1/chat/completions",
	}
	// input 是基础地址，want 是期望端点。
	for input, want := range cases {
		// got 是实际拼出的端点。
		if got := resaleTextCompletionURL(input); got != want {
			t.Fatalf("端点拼接不符: input %q got %q want %q", input, got, want)
		}
	}
}

// TestResaleStaleTextAIClientFactoryFailure 验证出站客户端构造失败时按 request_error 记账且不发出请求。
func TestResaleStaleTextAIClientFactoryFailure(t *testing.T) {
	// recorder 是记账替身。
	recorder := &fakeResaleAIUsageRecorder{}
	// textAI 是注入失败工厂的适配器。
	textAI := NewResaleStaleTextAIWithClientFactory(&fakeResaleAIConfig{baseURL: "https://ai.example.test", apiKey: "k", model: "m"}, recorder, func(string) (*http.Client, error) {
		return nil, errors.New("blocked endpoint")
	})

	// summaryErr 是调价说明失败原因。
	_, summaryErr := textAI.GenerateStaleSummary(context.Background(), testResaleUserID, resaleStaleSummaryFixture())
	if summaryErr == nil {
		t.Fatalf("客户端构造失败必须返回错误")
	}
	if strings.Contains(summaryErr.Error(), "blocked endpoint") {
		t.Fatalf("错误不得回显地址校验原始文本，got %v", summaryErr)
	}
	// record 是唯一一条记账记录。
	record := recorder.only(t)
	if record.ErrorKind != resaleAIErrorKindRequestError {
		t.Fatalf("客户端构造失败必须按 request_error 记账，got %+v", record)
	}
	// nilFactoryTextAI 是 factory 传 nil 的适配器；必须回退生产默认工厂而不是 panic。
	nilFactoryTextAI := NewResaleStaleTextAIWithClientFactory(&fakeResaleAIConfig{baseURL: "http://127.0.0.1:1", apiKey: "k", model: "m"}, nil, nil)
	if nilFactoryTextAI == nil || nilFactoryTextAI.newHTTPClient == nil {
		t.Fatalf("factory 为 nil 时必须回退生产默认工厂")
	}
}

// TestResaleStaleTextAICancelled 验证调用方取消后请求中断、按 cancelled 记账且不重试。
func TestResaleStaleTextAICancelled(t *testing.T) {
	// server、requests 是替身服务器与请求记录器；处理器发出到达信号后等待请求上下文结束。
	// arrived 在请求到达时关闭，用于确保取消发生在请求进行中而不是请求前。
	arrived := make(chan struct{})
	// server 是替身服务器；requests 是请求记录器。
	server, requests := staleTextAIServer(t, func(_ http.ResponseWriter, r *http.Request, _ resaleAIChatRequest) {
		close(arrived)
		<-r.Context().Done()
	})
	// recorder 是记账替身。
	recorder := &fakeResaleAIUsageRecorder{}
	// textAI 是待测适配器；地址指向替身服务器。
	textAI := newStaleTextAI(server, &fakeResaleAIConfig{baseURL: server.URL, apiKey: "k", model: "m"}, recorder)
	// ctx、cancel 是可取消的调用上下文。
	ctx, cancel := context.WithCancel(context.Background())

	// done 是调用结束信号；cancelErr 是调用失败原因。
	done := make(chan error, 1)
	go func() {
		// _、generateErr 是调价说明结果与失败原因。
		_, generateErr := textAI.GenerateStaleSummary(ctx, testResaleUserID, resaleStaleSummaryFixture())
		done <- generateErr
	}()
	// 等待请求确实到达后再取消，确保覆盖的是「请求进行中被取消」而不是「请求前已取消」。
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatalf("请求未在超时前到达替身服务器")
	}
	cancel()
	select {
	// cancelErr 是取消后调用返回的失败原因。
	case cancelErr := <-done:
		if cancelErr == nil {
			t.Fatalf("取消后必须返回错误")
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("取消后调用必须在超时前返回")
	}
	// count 是请求总数，必须为 1。
	count, _, _, _ := requests.snapshot()
	if count != 1 {
		t.Fatalf("取消不得触发重试，got %d", count)
	}
	// record 是唯一一条记账记录。
	record := recorder.only(t)
	if record.ErrorKind != resaleAIErrorKindCancelled {
		t.Fatalf("取消必须按 cancelled 记账，got %+v", record)
	}
}
