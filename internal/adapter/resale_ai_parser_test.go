package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
)

// testResaleAPIKey 是测试专用的占位密钥，不对应任何真实服务凭证；仅用于确认请求头被正确填充。
const testResaleAPIKey = "test-resale-secret"

// testResaleModel 是测试专用的占位模型名。
const testResaleModel = "test-model"

// testResaleUserID 是测试专用的发起用户主键；解析器必须把它原样传给配置读取端口，测试用断言校验该透传。
const testResaleUserID int64 = 42

// fakeResaleAIConfig 是内存版 AI 配置读取端口，用于在不触碰系统设置的情况下驱动解析器。
type fakeResaleAIConfig struct {
	// mu 保护全部字段；httptest 处理器与测试主协程会并发访问。
	mu sync.Mutex
	// baseURL 是当前生效的 API 地址。
	baseURL string
	// apiKey 是当前生效的密钥；为空表示未配置。
	apiKey string
	// model 是当前生效的模型名；为空表示未配置。
	model string
	// err 非空时 AIConfig 返回该错误，模拟系统设置读取失败。
	err error
	// calls 记录 AIConfig 被调用的次数。
	calls int
	// gotUserID 记录最近一次收到的发起用户主键，用于验证解析器按录入者身份读取敏感配置。
	gotUserID int64
}

// AIConfig 返回预设连接配置并记录收到的发起用户主键；密钥只用于请求头，测试断言不得把它写入错误信息。
func (f *fakeResaleAIConfig) AIConfig(_ context.Context, userID int64) (string, string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.gotUserID = userID
	if f.err != nil {
		return "", "", "", f.err
	}
	return f.baseURL, f.apiKey, f.model, nil
}

// resaleAICapturedRequest 记录测试端点收到的请求快照，用于断言请求形状与未发出请求。
type resaleAICapturedRequest struct {
	// method 是收到的 HTTP 方法。
	method string
	// path 是收到的请求路径。
	path string
	// authorization 是收到的认证头，用于确认密钥只出现在请求头。
	authorization string
	// body 是收到的请求正文原始字节。
	body []byte
}

// resaleAITestServer 是替换受信任端点策略的本地 OpenAI 兼容替身。
type resaleAITestServer struct {
	// server 是本地 HTTP 端点。
	server *httptest.Server
	// mu 保护全部字段；处理器与测试主协程会并发访问。
	mu sync.Mutex
	// status 是处理器返回的 HTTP 状态码。
	status int
	// response 是处理器返回的响应正文。
	response string
	// requests 按到达顺序保存请求快照。
	requests []resaleAICapturedRequest
}

// newResaleAITestServer 启动本地替身端点；status 为 0 时返回 200。
func newResaleAITestServer(t *testing.T, status int, response string) *resaleAITestServer {
	t.Helper()
	// fake 是待返回给测试的替身句柄；处理器闭包通过它读写状态。
	fake := &resaleAITestServer{status: status, response: response}
	if fake.status == 0 {
		fake.status = http.StatusOK
	}
	fake.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		// captured 是本次请求的快照；读取正文失败不影响替身继续响应。
		captured := resaleAICapturedRequest{
			method:        request.Method,
			path:          request.URL.Path,
			authorization: request.Header.Get("Authorization"),
		}
		if request.Body != nil {
			captured.body, _ = io.ReadAll(request.Body)
		}
		fake.mu.Lock()
		fake.requests = append(fake.requests, captured)
		// status、body 是本次响应使用的内容；在锁内取快照避免与测试主协程改写竞争。
		status, body := fake.status, fake.response
		fake.mu.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(status)
		// 写响应失败只说明客户端提前断开，测试断言不依赖它。
		_, _ = writer.Write([]byte(body))
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

// requestCount 返回替身已收到的请求数，用于断言配置缺失时完全没有出站调用。
func (f *resaleAITestServer) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

// lastRequest 返回最近一次请求快照；没有请求时返回零值快照。
func (f *resaleAITestServer) lastRequest() resaleAICapturedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return resaleAICapturedRequest{}
	}
	return f.requests[len(f.requests)-1]
}

// newTestResaleAIParser 构造注入了测试端点客户端与内存配置的解析器。
func newTestResaleAIParser(t *testing.T, fake *resaleAITestServer, config *fakeResaleAIConfig) *ResaleAIParser {
	t.Helper()
	// parser、err 保存构造结果与失败原因。
	parser, err := NewResaleAIParser(config)
	if err != nil {
		t.Fatalf("NewResaleAIParser: %v", err)
	}
	// baseURL 是本地替身地址；解析器会把客户端工厂当作受信任端点策略的替身。
	baseURL := ""
	if fake != nil {
		baseURL = fake.server.URL
	}
	parser.newHTTPClient = func(string) (*http.Client, error) { return fake.server.Client(), nil }
	config.mu.Lock()
	config.baseURL = baseURL
	config.mu.Unlock()
	return parser
}

// resaleAIChatReply 把模型正文包成 OpenAI 兼容 chat completion 响应。
func resaleAIChatReply(content string) string {
	// encoded、marshalErr 保存编码后的响应正文与编码失败原因。
	encoded, marshalErr := json.Marshal(map[string]any{
		"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": content}}},
	})
	if marshalErr != nil {
		return "{}"
	}
	return string(encoded)
}

// resaleAIFullCandidateJSON 是一份字段齐全的模型输出样例；价格按元承载，含小数与货币符号两种形态。
const resaleAIFullCandidateJSON = `{
  "category": "数码",
  "brand": "某品牌",
  "model": "X1",
  "condition": "卖家称「九九新，仅拆封」",
  "accessories": "原装盒、充电线",
  "freeShipping": true,
  "askPriceYuan": "199.50",
  "askShippingYuan": "",
  "sourceItemID": "item-9",
  "sourceURL": "https://example.test/item/9",
  "confidence": {"category": "high", "condition": "low", "askPriceYuan": "medium"},
  "notes": ["成色措辞待人工核对", "卖家未提供实拍图，待人工核对"]
}`

// TestNewResaleAIParserRejectsNilConfig 验证必需端口缺失时构造失败，避免半构造对象被使用。
func TestNewResaleAIParserRejectsNilConfig(t *testing.T) {
	// parser、err 保存构造结果与失败原因。
	parser, err := NewResaleAIParser(nil)
	if err == nil || parser != nil {
		t.Fatalf("配置端口缺失必须失败，got parser=%v err=%v", parser, err)
	}
}

// TestResaleAIParserParsesStructuredReply 验证正常 JSON 响应被解析为结构化候选，且价格按整数算术从元转分。
func TestResaleAIParserParsesStructuredReply(t *testing.T) {
	// fake 是返回字段齐全响应的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIFullCandidateJSON))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// parser 是注入了替身客户端的解析器。
	parser := newTestResaleAIParser(t, fake, config)

	// parsed、err 保存解析结果与失败原因。
	parsed, err := parser.Parse(context.Background(), testResaleUserID, "卖家标题：某品牌 X1 199.50 包邮")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if config.gotUserID != testResaleUserID {
		t.Fatalf("配置读取端口必须收到发起用户主键 %d，got %d", testResaleUserID, config.gotUserID)
	}
	if parsed.Category != "数码" || parsed.Brand != "某品牌" || parsed.Model != "X1" {
		t.Fatalf("类目品牌型号未解析: %+v", parsed)
	}
	if parsed.Condition != "卖家称「九九新，仅拆封」" || parsed.Accessories != "原装盒、充电线" {
		t.Fatalf("成色与配件未解析: %+v", parsed)
	}
	if parsed.AskPriceCents != 19950 {
		t.Fatalf("要价必须为 19950 分，got %d", parsed.AskPriceCents)
	}
	if !parsed.FreeShipping || parsed.AskShippingCents != 0 {
		t.Fatalf("包邮时运费必须为 0: free=%v shipping=%d", parsed.FreeShipping, parsed.AskShippingCents)
	}
	if parsed.SourceItemID != "item-9" || parsed.SourceURL != "https://example.test/item/9" {
		t.Fatalf("商品 ID 与链接未解析: %+v", parsed)
	}
	if parsed.Confidence["category"] != confidenceHigh || parsed.Confidence["condition"] != confidenceLow ||
		parsed.Confidence[fieldAskPrice] != confidenceMedium {
		t.Fatalf("置信标记未保留: %+v", parsed.Confidence)
	}
	if len(parsed.Notes) != 2 {
		t.Fatalf("模型提示数量不符: %+v", parsed.Notes)
	}
	// captured 是替身收到的请求快照，用于确认请求形状。
	captured := fake.lastRequest()
	if captured.method != http.MethodPost || captured.path != "/chat/completions" {
		t.Fatalf("请求路径不符: %s %s", captured.method, captured.path)
	}
	if captured.authorization != "Bearer "+testResaleAPIKey {
		t.Fatalf("密钥必须出现在请求头: %q", captured.authorization)
	}
	// sent 保存解码后的请求载荷，用于确认温度与提示词边界。
	var sent resaleAIChatRequest
	// decodeErr 表示替身收到的正文不是解析器发出的 JSON 请求；出现即说明请求构造有误。
	decodeErr := json.Unmarshal(captured.body, &sent)
	if decodeErr != nil {
		t.Fatalf("请求正文无法解码: %v", decodeErr)
	}
	if sent.Temperature != 0 || sent.MaxTokens != ResaleAIParserMaxTokens || sent.Model != testResaleModel {
		t.Fatalf("请求参数不符: %+v", sent)
	}
	if len(sent.Messages) != 2 || sent.Messages[0].Role != "system" || sent.Messages[1].Role != "user" {
		t.Fatalf("消息数组不符: %+v", sent.Messages)
	}
	// systemPrompt 是实际发出的系统提示词，用于确认三条边界没有被删改。
	systemPrompt := sent.Messages[0].Content
	// boundary 是当前待确认是否仍然存在于提示词中的硬性边界片段。
	for _, boundary := range []string{"不判断商品真伪", "不判断真实成色", "confidence 必须标为", "待人工核对"} {
		if !strings.Contains(systemPrompt, boundary) {
			t.Fatalf("系统提示词缺少边界 %q", boundary)
		}
	}
}

// TestResaleAIParserPriceShapes 验证整数、小数、带货币符号与数字形状的价格都按整数算术转分。
func TestResaleAIParserPriceShapes(t *testing.T) {
	// priceCase 描述一种价格形态及其期望的分值。
	type priceCase struct {
		// name 是子测试名称。
		name string
		// askPriceField 是模型输出中 askPriceYuan 的 JSON 字面量。
		askPriceField string
		// askShippingField 是模型输出中 askShippingYuan 的 JSON 字面量。
		askShippingField string
		// wantAskCents 是期望的要价，单位为分。
		wantAskCents int64
		// wantShippingCents 是期望的运费，单位为分。
		wantShippingCents int64
		// wantAskConfidence 是期望的要价置信标记。
		wantAskConfidence string
	}
	// cases 覆盖整数元、两位小数、一位小数、带货币符号、千分位与数字形状。
	cases := []priceCase{
		{name: "整数元", askPriceField: `"199"`, askShippingField: `"12"`, wantAskCents: 19900, wantShippingCents: 1200, wantAskConfidence: confidenceHigh},
		{name: "两位小数", askPriceField: `"199.50"`, askShippingField: `"0.01"`, wantAskCents: 19950, wantShippingCents: 1, wantAskConfidence: confidenceHigh},
		{name: "一位小数", askPriceField: `"199.5"`, askShippingField: `""`, wantAskCents: 19950, wantShippingCents: 0, wantAskConfidence: confidenceHigh},
		{name: "带货币符号", askPriceField: `"¥199"`, askShippingField: `"￥8.5"`, wantAskCents: 19900, wantShippingCents: 850, wantAskConfidence: confidenceHigh},
		{name: "千分位与元后缀", askPriceField: `"1,299元"`, askShippingField: `"0"`, wantAskCents: 129900, wantShippingCents: 0, wantAskConfidence: confidenceHigh},
		{name: "数字形状", askPriceField: `199.5`, askShippingField: `12`, wantAskCents: 19950, wantShippingCents: 1200, wantAskConfidence: confidenceHigh},
		{name: "无法识别", askPriceField: `"面议"`, askShippingField: `"待定"`, wantAskCents: 0, wantShippingCents: 0, wantAskConfidence: confidenceLow},
		{name: "超过两位有效小数", askPriceField: `"199.555"`, askShippingField: `"12"`, wantAskCents: 0, wantShippingCents: 1200, wantAskConfidence: confidenceLow},
	}
	// current 是当前子测试用例。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// reply 是按当前用例拼出的模型输出。
			reply := fmt.Sprintf(`{"askPriceYuan":%s,"askShippingYuan":%s,"freeShipping":false,"confidence":{"askPriceYuan":"high"}}`,
				current.askPriceField, current.askShippingField)
			// fake 是返回该输出的本地替身。
			fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(reply))
			// config 是指向该替身的内存配置。
			config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
			// parser 是注入了替身客户端的解析器。
			parser := newTestResaleAIParser(t, fake, config)

			// parsed、err 保存解析结果与失败原因。
			parsed, err := parser.Parse(context.Background(), testResaleUserID, "卖家说要价见聊天记录")
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if parsed.AskPriceCents != current.wantAskCents || parsed.AskShippingCents != current.wantShippingCents {
				t.Fatalf("金额不符: ask=%d shipping=%d want ask=%d shipping=%d",
					parsed.AskPriceCents, parsed.AskShippingCents, current.wantAskCents, current.wantShippingCents)
			}
			if parsed.Confidence[fieldAskPrice] != current.wantAskConfidence {
				t.Fatalf("要价置信标记不符: got %q want %q", parsed.Confidence[fieldAskPrice], current.wantAskConfidence)
			}
			if current.wantAskConfidence == confidenceLow && len(parsed.Notes) == 0 {
				t.Fatal("价格无法识别时必须留下待人工核对提示")
			}
		})
	}
}

// TestResaleAIParserToleratesWrappedJSON 验证模型把 JSON 包在代码块或前后带解释文字时仍能解析。
func TestResaleAIParserToleratesWrappedJSON(t *testing.T) {
	// wrapCase 描述一种模型常见的包裹形态。
	type wrapCase struct {
		// name 是子测试名称。
		name string
		// content 是模型回复正文。
		content string
	}
	// cases 覆盖代码块、前后解释文字与首尾空白。
	cases := []wrapCase{
		{name: "json 代码块", content: "```json\n" + resaleAIFullCandidateJSON + "\n```"},
		{name: "无语言标记代码块", content: "```\n" + resaleAIFullCandidateJSON + "\n```"},
		{name: "前后解释文字", content: "好的，解析结果如下：\n" + resaleAIFullCandidateJSON + "\n以上，请人工核对。"},
		{name: "首尾空白", content: "   \n\t" + resaleAIFullCandidateJSON + "  \n"},
	}
	// current 是当前子测试用例。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// fake 是返回该包裹形态的本地替身。
			fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(current.content))
			// config 是指向该替身的内存配置。
			config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
			// parser 是注入了替身客户端的解析器。
			parser := newTestResaleAIParser(t, fake, config)

			// parsed、err 保存解析结果与失败原因。
			parsed, err := parser.Parse(context.Background(), testResaleUserID, "一坨粘贴文本")
			if err != nil {
				t.Fatalf("包裹形态 %q 必须可解析: %v", current.name, err)
			}
			if parsed.AskPriceCents != 19950 || parsed.Category != "数码" {
				t.Fatalf("包裹形态 %q 解析结果不符: %+v", current.name, parsed)
			}
		})
	}
}

// TestResaleAIParserRejectsUnparsableReply 验证模型正文不是 JSON 时返回明确错误，由应用层降级为人工填写。
func TestResaleAIParserRejectsUnparsableReply(t *testing.T) {
	// badCase 描述一种无法解析的模型正文或响应形状。
	type badCase struct {
		// name 是子测试名称。
		name string
		// response 是替身返回的完整响应正文。
		response string
		// wantErr 是期望错误中出现的片段。
		wantErr string
	}
	// cases 覆盖正文非 JSON、正文 JSON 但不是对象、响应非 JSON、缺少候选与缺少正文。
	cases := []badCase{
		{name: "正文不是 JSON", response: resaleAIChatReply("抱歉，我无法理解这段文本。"), wantErr: "无法解析为结构化字段"},
		{name: "正文是 JSON 数组", response: resaleAIChatReply("[1,2,3]"), wantErr: "无法解析为结构化字段"},
		{name: "正文是残缺 JSON", response: resaleAIChatReply(`{"category":"数码"`), wantErr: "无法解析为结构化字段"},
		{name: "响应不是 JSON", response: "<html>bad gateway</html>", wantErr: "不是合法的 JSON"},
		{name: "没有候选", response: `{"choices":[]}`, wantErr: "没有返回任何候选内容"},
		{name: "没有正文", response: `{"choices":[{"message":{"role":"assistant","content":""}}]}`, wantErr: "没有可解析的正文"},
	}
	// current 是当前子测试用例。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// fake 是返回该异常响应的本地替身。
			fake := newResaleAITestServer(t, http.StatusOK, current.response)
			// config 是指向该替身的内存配置。
			config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
			// parser 是注入了替身客户端的解析器。
			parser := newTestResaleAIParser(t, fake, config)

			// parsed、err 保存解析结果与失败原因。
			parsed, err := parser.Parse(context.Background(), testResaleUserID, "一坨粘贴文本")
			if err == nil || !strings.Contains(err.Error(), current.wantErr) {
				t.Fatalf("必须返回含 %q 的错误，got parsed=%+v err=%v", current.wantErr, parsed, err)
			}
		})
	}
}

// TestResaleAIParserRejectsNon2xxWithoutLeakingKey 验证非 2xx 响应返回错误，且错误信息不泄露密钥。
func TestResaleAIParserRejectsNon2xxWithoutLeakingKey(t *testing.T) {
	// statusCase 描述一种失败状态码。
	type statusCase struct {
		// name 是子测试名称。
		name string
		// status 是替身返回的 HTTP 状态码。
		status int
	}
	// cases 覆盖鉴权失败、限流与上游故障。
	cases := []statusCase{
		{name: "401", status: http.StatusUnauthorized},
		{name: "429", status: http.StatusTooManyRequests},
		{name: "500", status: http.StatusInternalServerError},
	}
	// current 是当前子测试用例。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// fake 是返回该状态码并回显密钥的本地替身；回显用于确认上游正文不会进入错误信息。
			fake := newResaleAITestServer(t, current.status, `{"error":{"message":"invalid key sk-live-should-not-leak"}}`)
			// config 是指向该替身的内存配置。
			config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
			// parser 是注入了替身客户端的解析器。
			parser := newTestResaleAIParser(t, fake, config)

			// parsed、err 保存解析结果与失败原因。
			parsed, err := parser.Parse(context.Background(), testResaleUserID, "一坨粘贴文本")
			if err == nil {
				t.Fatalf("HTTP %d 必须返回错误，got %+v", current.status, parsed)
			}
			if !strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", current.status)) {
				t.Fatalf("错误必须带状态码: %v", err)
			}
			if strings.Contains(err.Error(), "sk-") || strings.Contains(err.Error(), testResaleAPIKey) {
				t.Fatalf("错误信息泄露了密钥: %v", err)
			}
			if fake.requestCount() != 1 {
				t.Fatalf("失败请求只允许发出一次，got %d", fake.requestCount())
			}
		})
	}
}

// TestResaleAIParserSkipsRequestWhenConfigIncomplete 验证密钥或模型缺失时直接失败且完全不发出请求。
func TestResaleAIParserSkipsRequestWhenConfigIncomplete(t *testing.T) {
	// missingCase 描述一种配置缺失组合。
	type missingCase struct {
		// name 是子测试名称。
		name string
		// apiKey 是配置中的密钥。
		apiKey string
		// model 是配置中的模型名。
		model string
		// baseURL 是配置中的 API 地址；空串表示沿用替身地址。
		baseURL string
		// wantErr 是期望错误中出现的片段。
		wantErr string
	}
	// cases 覆盖密钥缺失、模型缺失、两者都缺与地址缺失。
	cases := []missingCase{
		{name: "缺密钥", apiKey: "", model: testResaleModel, wantErr: "未配置 AI API Key 或模型"},
		{name: "缺模型", apiKey: testResaleAPIKey, model: "", wantErr: "未配置 AI API Key 或模型"},
		{name: "两者都缺", apiKey: "  ", model: "  ", wantErr: "未配置 AI API Key 或模型"},
		{name: "缺地址", apiKey: testResaleAPIKey, model: testResaleModel, baseURL: " ", wantErr: "未配置 AI API 地址"},
	}
	// current 是当前子测试用例。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// fake 是用于统计请求数的本地替身。
			fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIFullCandidateJSON))
			// config 是按用例裁剪后的内存配置。
			config := &fakeResaleAIConfig{apiKey: current.apiKey, model: current.model}
			// parser 是注入了替身客户端的解析器。
			parser := newTestResaleAIParser(t, fake, config)
			if current.baseURL != "" {
				config.mu.Lock()
				config.baseURL = current.baseURL
				config.mu.Unlock()
			}

			// parsed、err 保存解析结果与失败原因。
			parsed, err := parser.Parse(context.Background(), testResaleUserID, "一坨粘贴文本")
			if err == nil || !strings.Contains(err.Error(), current.wantErr) {
				t.Fatalf("必须返回含 %q 的错误，got parsed=%+v err=%v", current.wantErr, parsed, err)
			}
			if fake.requestCount() != 0 {
				t.Fatalf("配置缺失时不得发出请求，got %d", fake.requestCount())
			}
		})
	}
}

// TestResaleAIParserPropagatesConfigError 验证配置读取失败时返回错误且不发出请求。
func TestResaleAIParserPropagatesConfigError(t *testing.T) {
	// fake 是用于统计请求数的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIFullCandidateJSON))
	// config 是读取失败的内存配置。
	config := &fakeResaleAIConfig{err: errors.New("系统设置不可用")}
	// parser 是注入了替身客户端的解析器。
	parser := newTestResaleAIParser(t, fake, config)

	// parsed、err 保存解析结果与失败原因。
	parsed, err := parser.Parse(context.Background(), testResaleUserID, "一坨粘贴文本")
	if err == nil || !strings.Contains(err.Error(), "读取 AI 配置失败") {
		t.Fatalf("必须返回配置读取失败错误，got parsed=%+v err=%v", parsed, err)
	}
	if fake.requestCount() != 0 {
		t.Fatalf("配置读取失败时不得发出请求，got %d", fake.requestCount())
	}
}

// TestResaleAIParserClipsOversizedInput 验证超长原文被裁剪后送入模型，并留下后半段待人工核对的提示。
func TestResaleAIParserClipsOversizedInput(t *testing.T) {
	// fake 是返回字段齐全响应的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIFullCandidateJSON))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// parser 是注入了替身客户端的解析器。
	parser := newTestResaleAIParser(t, fake, config)
	// limit 是本次测试使用的输入上限，刻意调小以便构造超长输入。
	limit := 32
	parser.maxInputRunes = limit
	// rawText 是超出输入上限的原文，由同一字符重复构成，便于断言截断位置。
	rawText := strings.Repeat("货", limit*3)

	// parsed、err 保存解析结果与失败原因。
	parsed, err := parser.Parse(context.Background(), testResaleUserID, rawText)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// captured 是替身收到的请求快照。
	captured := fake.lastRequest()
	// sent 保存解码后的请求载荷，用于断言实际送入模型的原文长度。
	var sent resaleAIChatRequest
	// decodeErr 表示替身收到的正文无法解码；出现即说明请求构造有误。
	decodeErr := json.Unmarshal(captured.body, &sent)
	if decodeErr != nil {
		t.Fatalf("请求正文无法解码: %v", decodeErr)
	}
	// userContent 是实际送入模型的原文。
	userContent := sent.Messages[1].Content
	if strings.Count(userContent, "货") != limit {
		t.Fatalf("送入模型的原文必须裁剪到 %d 个字符，got %d", limit, strings.Count(userContent, "货"))
	}
	if !strings.Contains(userContent, "原文过长") {
		t.Fatalf("截断时必须向模型说明: %q", userContent)
	}
	// found 记录是否出现截断提示。
	found := false
	// note 是当前遍历的待人工核对提示。
	for _, note := range parsed.Notes {
		if strings.Contains(note, "原文过长已截断") && strings.Contains(note, "待人工核对") {
			found = true
		}
	}
	if !found {
		t.Fatalf("截断必须留下待人工核对提示: %+v", parsed.Notes)
	}
}

// TestResaleAIParserRejectsOversizedResponse 验证响应体超过上限时返回错误而不是截断后继续解析。
func TestResaleAIParserRejectsOversizedResponse(t *testing.T) {
	// padding 是把响应体撑到上限之外的填充文本。
	padding := strings.Repeat("x", MaxResaleAIResponseBytes+1)
	// fake 是返回超限响应的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, padding)
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// parser 是注入了替身客户端的解析器。
	parser := newTestResaleAIParser(t, fake, config)

	// parsed、err 保存解析结果与失败原因。
	parsed, err := parser.Parse(context.Background(), testResaleUserID, "一坨粘贴文本")
	if err == nil || !strings.Contains(err.Error(), "超过") {
		t.Fatalf("超限响应必须返回错误，got parsed=%+v err=%v", parsed, err)
	}
}

// TestResaleAIParserNormalizesConfidenceAndNotes 验证非法置信标记归为 low、主观断言提示被丢弃且字段长度被裁剪。
func TestResaleAIParserNormalizesConfidenceAndNotes(t *testing.T) {
	// longText 是超过短字段上限的文本。
	longText := strings.Repeat("字", maxResaleShortFieldRunes+50)
	// longNote 是超过单条提示上限的文本。
	longNote := strings.Repeat("核", maxResaleHintRunes+50)
	// reply 是同时包含非法置信标记、主观断言提示与超长字段的模型输出。
	reply := fmt.Sprintf(`{
  "category": %q,
  "brand": "",
  "condition": %q,
  "freeShipping": "是",
  "askPriceYuan": "",
  "askShippingYuan": "15",
  "confidence": {"category": "VERY_HIGH", "brand": "medium", "condition": "", "askPriceYuan": "high"},
  "notes": ["经判断为正品", "成色良好，可放心购买", %q, "   ", "配件以实物为准，待人工核对"]
}`, longText, strings.Repeat("摘", maxResaleDetailRunes+10), longNote)
	// fake 是返回该输出的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(reply))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// parser 是注入了替身客户端的解析器。
	parser := newTestResaleAIParser(t, fake, config)

	// parsed、err 保存解析结果与失败原因。
	parsed, err := parser.Parse(context.Background(), testResaleUserID, "卖家说配件齐全，包邮")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if parsed.Confidence["category"] != confidenceLow {
		t.Fatalf("非法置信标记必须归为 low: %+v", parsed.Confidence)
	}
	if parsed.Confidence["brand"] != confidenceMedium || parsed.Confidence["condition"] != confidenceLow {
		t.Fatalf("合法置信标记必须保留: %+v", parsed.Confidence)
	}
	if parsed.Confidence[fieldAskPrice] != confidenceLow {
		t.Fatalf("要价缺失必须降为 low: %+v", parsed.Confidence)
	}
	if len([]rune(parsed.Category)) != maxResaleShortFieldRunes {
		t.Fatalf("类目必须裁剪到 %d 字符，got %d", maxResaleShortFieldRunes, len([]rune(parsed.Category)))
	}
	if len([]rune(parsed.Condition)) != maxResaleDetailRunes {
		t.Fatalf("成色必须裁剪到 %d 字符，got %d", maxResaleDetailRunes, len([]rune(parsed.Condition)))
	}
	if !parsed.FreeShipping {
		t.Fatal("布尔样式字符串必须被识别为包邮")
	}
	if parsed.AskShippingCents != 0 {
		t.Fatalf("包邮时运费必须为 0，got %d", parsed.AskShippingCents)
	}
	// note 是当前遍历的待人工核对提示。
	for _, note := range parsed.Notes {
		if strings.Contains(note, "正品") || strings.Contains(note, "成色良好") {
			t.Fatalf("主观断言提示必须被丢弃: %q", note)
		}
		if len([]rune(note)) > maxResaleHintRunes {
			t.Fatalf("单条提示必须裁剪到 %d 字符，got %d", maxResaleHintRunes, len([]rune(note)))
		}
	}
	if len(parsed.Notes) > maxResaleNotes {
		t.Fatalf("提示条数必须不超过 %d，got %d", maxResaleNotes, len(parsed.Notes))
	}
	// dropped 记录是否出现「已忽略主观判断」的替代提示。
	dropped := false
	// current 是当前遍历的待人工核对提示。
	for _, current := range parsed.Notes {
		if strings.Contains(current, "模型提示含主观判断") {
			dropped = true
		}
	}
	if !dropped {
		t.Fatalf("丢弃主观断言后必须留下中性提示: %+v", parsed.Notes)
	}
}

// TestResaleAIParserRejectsBlankInput 验证空白原文返回应用层校验错误，且不消耗模型额度。
func TestResaleAIParserRejectsBlankInput(t *testing.T) {
	// fake 是用于统计请求数的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIFullCandidateJSON))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// parser 是注入了替身客户端的解析器。
	parser := newTestResaleAIParser(t, fake, config)

	// parsed、err 保存解析结果与失败原因。
	parsed, err := parser.Parse(context.Background(), testResaleUserID, "   \n\t  ")
	if err == nil {
		t.Fatalf("空白原文必须返回校验错误，got %+v", parsed)
	}
	// validationErr 表示该错误是否为应用层校验错误。
	var validationErr *resaleapp.ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("必须返回应用层 ValidationError，got %T", err)
	}
	if fake.requestCount() != 0 || config.calls != 0 {
		t.Fatalf("空白原文不得触达配置与模型，got requests=%d configCalls=%d", fake.requestCount(), config.calls)
	}
}

// TestResaleAIParserRejectsUninitializedAdapter 验证零值与 nil 解析器返回错误而不是 panic。
func TestResaleAIParserRejectsUninitializedAdapter(t *testing.T) {
	// zero 是未注入任何依赖的零值解析器。
	zero := &ResaleAIParser{}
	// parsed、err 保存零值解析器的解析结果与失败原因。
	parsed, err := zero.Parse(context.Background(), testResaleUserID, "一坨粘贴文本")
	if err == nil || !strings.Contains(err.Error(), "未初始化") {
		t.Fatalf("零值解析器必须返回未初始化错误，got parsed=%+v err=%v", parsed, err)
	}
	// nilParser 是未构造的解析器指针。
	var nilParser *ResaleAIParser
	// nilParsed、nilErr 保存 nil 解析器的解析结果与失败原因。
	nilParsed, nilErr := nilParser.Parse(context.Background(), testResaleUserID, "一坨粘贴文本")
	if nilErr == nil || !strings.Contains(nilErr.Error(), "未初始化") {
		t.Fatalf("nil 解析器必须返回未初始化错误，got parsed=%+v err=%v", nilParsed, nilErr)
	}
}

// TestResaleAIParserExtractsContentBlockShapes 验证内容块数组与旧式 text 响应都能提取出模型正文。
func TestResaleAIParserExtractsContentBlockShapes(t *testing.T) {
	// shapeCase 描述一种响应形状。
	type shapeCase struct {
		// name 是子测试名称。
		name string
		// response 是替身返回的完整响应正文。
		response string
	}
	// cases 覆盖内容块数组与旧式 text 字段。
	cases := []shapeCase{
		{name: "内容块数组", response: `{"choices":[{"message":{"content":[{"type":"text","text":` + mustJSONString(resaleAIFullCandidateJSON) + `}]}}]}`},
		{name: "旧式 text", response: `{"choices":[{"text":` + mustJSONString(resaleAIFullCandidateJSON) + `}]}`},
	}
	// current 是当前子测试用例。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// fake 是返回该形状的本地替身。
			fake := newResaleAITestServer(t, http.StatusOK, current.response)
			// config 是指向该替身的内存配置。
			config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
			// parser 是注入了替身客户端的解析器。
			parser := newTestResaleAIParser(t, fake, config)

			// parsed、err 保存解析结果与失败原因。
			parsed, err := parser.Parse(context.Background(), testResaleUserID, "一坨粘贴文本")
			if err != nil {
				t.Fatalf("形状 %q 必须可解析: %v", current.name, err)
			}
			if parsed.AskPriceCents != 19950 || parsed.Category != "数码" {
				t.Fatalf("形状 %q 解析结果不符: %+v", current.name, parsed)
			}
		})
	}
}

// mustJSONString 把文本编码为 JSON 字符串字面量；编码失败在测试中不可接受，因此直接终止。
func mustJSONString(text string) string {
	// encoded、err 保存编码结果与失败原因。
	encoded, err := json.Marshal(text)
	if err != nil {
		panic(fmt.Sprintf("编码测试字符串失败: %v", err))
	}
	return string(encoded)
}

// TestParseResaleYuanTextRejectsMalformedInput 覆盖价格文本解析的边界，防止畸形输入被静默当成有效报价。
func TestParseResaleYuanTextRejectsMalformedInput(t *testing.T) {
	// malformedCase 描述一种应当被拒绝的价格文本。
	type malformedCase struct {
		// name 是子测试名称。
		name string
		// text 是待解析的价格文本。
		text string
	}
	// cases 覆盖空串、负号、多小数点、非数字、小数点两侧缺位、溢出与小数第三位非零。
	cases := []malformedCase{
		{name: "空串", text: ""},
		{name: "仅符号", text: "¥"},
		{name: "负数", text: "-199"},
		{name: "多小数点", text: "19.9.9"},
		{name: "含字母", text: "199a"},
		{name: "小数点开头", text: ".5"},
		{name: "小数点结尾", text: "199."},
		{name: "仅小数点", text: "."},
		{name: "溢出", text: "99999999999999999999"},
		{name: "小数第三位非零", text: "199.555"},
	}
	// current 是当前子测试用例。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// cents、ok 保存解析出的分值与是否成功。
			cents, ok := parseResaleYuanText(current.text)
			if ok || cents != 0 {
				t.Fatalf("畸形价格 %q 必须被拒绝，got cents=%d ok=%v", current.text, cents, ok)
			}
		})
	}
}

// TestParseResaleYuanTextAcceptsValidShapes 锁定合法价格形状不被误拒：畸形输入收紧后，合法的
// 整数元、一位与两位小数、货币符号、千分位与「元」后缀必须仍然按整数算术得到正确的分值。
func TestParseResaleYuanTextAcceptsValidShapes(t *testing.T) {
	// validCase 描述一种合法价格文本及其期望分值。
	type validCase struct {
		// name 是子测试名称。
		name string
		// text 是待解析的价格文本。
		text string
		// wantCents 是期望的分值。
		wantCents int64
	}
	// cases 覆盖整数元、两位小数、一位小数、货币符号、千分位与「元」后缀。
	cases := []validCase{
		{name: "整数元", text: "199", wantCents: 19900},
		{name: "两位小数", text: "199.50", wantCents: 19950},
		{name: "一位小数", text: "199.5", wantCents: 19950},
		{name: "带货币符号", text: "¥199", wantCents: 19900},
		{name: "全角货币符号", text: "￥8.5", wantCents: 850},
		{name: "千分位与元后缀", text: "1,299元", wantCents: 129900},
		{name: "零元", text: "0", wantCents: 0},
		{name: "零元带小数", text: "0.01", wantCents: 1},
		{name: "小数第三位为零", text: "199.500", wantCents: 19950},
	}
	// current 是当前子测试用例。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// cents、ok 保存解析出的分值与是否成功。
			cents, ok := parseResaleYuanText(current.text)
			if !ok || cents != current.wantCents {
				t.Fatalf("合法价格 %q 必须解析为 %d 分，got cents=%d ok=%v", current.text, current.wantCents, cents, ok)
			}
		})
	}
}

// TestParseResaleDigitsRejectsEmpty 锁定数字段解析对空串报错而不是当成 0：
// 空串当 0 会让小数点缺位的畸形文本变成看似有效的报价。
func TestParseResaleDigitsRejectsEmpty(t *testing.T) {
	// total、err 保存空串的解析结果与失败原因。
	total, err := parseResaleDigits("")
	if err == nil || total != 0 {
		t.Fatalf("空数字段必须报错，got total=%d err=%v", total, err)
	}
}
