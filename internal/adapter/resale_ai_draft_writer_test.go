package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
)

// newTestResaleAIDraftWriter 构造注入了测试端点客户端与内存配置的上架写稿器。
// fake 为 nil 时不注入客户端，clientErr 非空时让客户端构造失败，用于覆盖端点策略拒绝的分支。
func newTestResaleAIDraftWriter(t *testing.T, fake *resaleAITestServer, config *fakeResaleAIConfig, clientErr error) *ResaleAIDraftWriter {
	t.Helper()
	// writer、err 保存构造结果与失败原因。
	writer, err := NewResaleAIDraftWriter(config)
	if err != nil {
		t.Fatalf("NewResaleAIDraftWriter: %v", err)
	}
	writer.newHTTPClient = func(string) (*http.Client, error) {
		if clientErr != nil {
			return nil, clientErr
		}
		return fake.server.Client(), nil
	}
	if fake != nil {
		config.mu.Lock()
		config.baseURL = fake.server.URL
		config.mu.Unlock()
	}
	return writer
}

// adapterSampleDraftWriteInput 返回一份字段齐全的上架写稿事实清单。
// 事实文本刻意包含「九九新」这个主观断言词，用于验证它作为原文摘录是合法的。
func adapterSampleDraftWriteInput() resaleapp.DraftWriteInput {
	return resaleapp.DraftWriteInput{
		PurchaseTitle: "某品牌 X1 二手显示器",
		Category:      "电脑整机",
		ConditionNote: "九九新，仅拆封",
		Accessories:   "原装盒、电源线",
		SerialNo:      "SN-0001",
		FlawNote:      "边框有一处磕碰",
		Unboxed:       true,
	}
}

// resaleAIDraftReply 把标题与描述包成写稿器期望的模型输出 JSON。
func resaleAIDraftReply(title, description string) string {
	// encoded、marshalErr 保存编码后的载荷与编码失败原因。
	encoded, marshalErr := json.Marshal(resaleAIDraftPayload{Title: title, Description: description})
	if marshalErr != nil {
		return "{}"
	}
	return string(encoded)
}

// TestNewResaleAIDraftWriterRejectsNilConfig 验证必需端口缺失时构造失败，避免半构造对象被使用。
func TestNewResaleAIDraftWriterRejectsNilConfig(t *testing.T) {
	// writer、err 保存构造结果与失败原因。
	writer, err := NewResaleAIDraftWriter(nil)
	if err == nil || writer != nil {
		t.Fatalf("配置端口缺失必须失败，got writer=%v err=%v", writer, err)
	}
}

// TestResaleAIDraftWriterRejectsUninitialized 验证空指针、缺失配置端口与缺失客户端工厂都拒绝，不发出任何请求。
func TestResaleAIDraftWriterRejectsUninitialized(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// nilWriter 是未构造的适配器，方法必须在空指针上安全拒绝。
	var nilWriter *ResaleAIDraftWriter
	// cases 是「名称、写稿器实例」组合，覆盖空指针、缺配置端口与缺客户端工厂三种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// writer 是待测写稿器实例。
		writer *ResaleAIDraftWriter
	}{
		{name: "空指针写稿器", writer: nilWriter},
		{name: "缺配置端口", writer: &ResaleAIDraftWriter{newHTTPClient: func(string) (*http.Client, error) { return nil, nil }}},
		{name: "缺客户端工厂", writer: &ResaleAIDraftWriter{config: &fakeResaleAIConfig{}}},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// result、writeErr 保存写稿结果与失败原因。
			result, writeErr := testCase.writer.WriteDraft(ctx, testResaleUserID, adapterSampleDraftWriteInput())
			if writeErr == nil || result.Title != "" || result.Description != "" {
				t.Fatalf("未装配必须拒绝，got result=%+v err=%v", result, writeErr)
			}
		})
	}
}

// TestResaleAIDraftWriterWritesGroundedDraft 验证正常写稿流程：请求形状正确、密钥只在请求头、结果经过落地校验后返回。
func TestResaleAIDraftWriterWritesGroundedDraft(t *testing.T) {
	// fake 是返回合法写稿的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIDraftReply(
		"某品牌 X1 二手显示器 九九新", "九九新，仅拆封。配件：原装盒、电源线。序列号：SN-0001。瑕疵：边框有一处磕碰。")))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// writer 是注入了替身客户端的写稿器。
	writer := newTestResaleAIDraftWriter(t, fake, config, nil)

	// result、writeErr 保存写稿结果与失败原因。
	result, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, adapterSampleDraftWriteInput())
	if writeErr != nil {
		t.Fatalf("WriteDraft: %v", writeErr)
	}
	if result.Title != "某品牌 X1 二手显示器 九九新" {
		t.Fatalf("标题必须原样返回: %q", result.Title)
	}
	if !strings.Contains(result.Description, "边框有一处磕碰") || !strings.Contains(result.Description, "SN-0001") {
		t.Fatalf("描述必须保留瑕疵与序列号原文: %q", result.Description)
	}

	// captured 是替身收到的请求快照。
	captured := fake.lastRequest()
	if captured.method != http.MethodPost || captured.path != "/chat/completions" {
		t.Fatalf("请求方法与路径必须正确: method=%q path=%q", captured.method, captured.path)
	}
	if captured.authorization != "Bearer "+testResaleAPIKey {
		t.Fatalf("密钥必须只出现在请求头")
	}
	// sent 保存解码后的请求载荷。
	var sent resaleAIChatRequest
	// decodeErr 表示替身收到的正文无法解码；出现即说明请求构造有误。
	if decodeErr := json.Unmarshal(captured.body, &sent); decodeErr != nil {
		t.Fatalf("请求正文无法解码: %v", decodeErr)
	}
	if sent.Model != testResaleModel || sent.MaxTokens != ResaleAIDraftWriterMaxTokens || sent.Temperature != 0 {
		t.Fatalf("请求载荷必须使用写稿上限: %+v", sent)
	}
	if len(sent.Messages) != 2 || sent.Messages[0].Role != "system" || sent.Messages[0].Content != resaleDraftSystemPrompt {
		t.Fatalf("系统提示词必须完整送出: %+v", sent.Messages)
	}
	// userContent 是实际送入模型的事实清单。
	userContent := sent.Messages[1].Content
	// fact、wantFragment 保存当前事实字段与期望出现的清单片段。
	for fact, wantFragment := range map[string]string{
		"买入标题":   "某品牌 X1 二手显示器",
		"类目":     "电脑整机",
		"成色备注原文": "九九新，仅拆封",
		"配件清单原文": "原装盒、电源线",
		"序列号":    "SN-0001",
		"瑕疵说明原文": "边框有一处磕碰",
		"拆封状态":   "到货时已拆封",
	} {
		if !strings.Contains(userContent, fact+"："+wantFragment) {
			t.Fatalf("事实清单必须逐项标注并原文送出: 缺少 %q 段落, content=%q", fact, userContent)
		}
	}
	config.mu.Lock()
	// gotUserID、calls 保存写稿器实际传给配置端口的用户主键与调用次数；读取必须在锁内完成。
	gotUserID, calls := config.gotUserID, config.calls
	config.mu.Unlock()
	if calls != 1 || gotUserID != testResaleUserID {
		t.Fatalf("配置必须按发起用户身份读取一次: calls=%d userID=%d", calls, gotUserID)
	}
}

// TestResaleAIDraftWriterMarksMissingFactsExplicitly 验证空字段显式写「未提供」而不是省略，
// 省略会让模型以为该事实不存在并据此编造内容。
func TestResaleAIDraftWriterMarksMissingFactsExplicitly(t *testing.T) {
	// fake 是返回合法写稿的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIDraftReply("二手显示器", "自用，配件未提供。")))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// writer 是注入了替身客户端的写稿器。
	writer := newTestResaleAIDraftWriter(t, fake, config, nil)
	// input 是配件、序列号与瑕疵都为空的写稿事实清单。
	input := adapterSampleDraftWriteInput()
	input.Accessories = "   "
	input.SerialNo = ""
	input.FlawNote = ""
	input.Unboxed = false

	// result、writeErr 保存写稿结果与失败原因。
	result, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, input)
	if writeErr != nil {
		t.Fatalf("WriteDraft: %v", writeErr)
	}
	if result.Title != "二手显示器" {
		t.Fatalf("标题必须原样返回: %q", result.Title)
	}
	// sent 保存解码后的请求载荷。
	var sent resaleAIChatRequest
	// decodeErr 表示替身收到的正文无法解码；出现即说明请求构造有误。
	if decodeErr := json.Unmarshal(fake.lastRequest().body, &sent); decodeErr != nil {
		t.Fatalf("请求正文无法解码: %v", decodeErr)
	}
	// userContent 是实际送入模型的事实清单。
	userContent := sent.Messages[1].Content
	// label 是当前必须显式标注「未提供」的清单段落。
	for _, label := range []string{"配件清单原文：未提供", "序列号：未提供", "瑕疵说明原文：未提供", "拆封状态：到货时原封未拆"} {
		if !strings.Contains(userContent, label) {
			t.Fatalf("空字段必须显式标注，缺少 %q: content=%q", label, userContent)
		}
	}
}

// TestResaleAIDraftWriterToleratesWrappedJSON 验证模型把 JSON 包在代码块或前后解释文字里时仍能解析。
func TestResaleAIDraftWriterToleratesWrappedJSON(t *testing.T) {
	// wrapCase 描述一种模型输出包裹形态。
	type wrapCase struct {
		// name 是子测试名称。
		name string
		// content 是模型正文。
		content string
	}
	// cases 覆盖代码块包裹、前后解释文字与多余空行三种形态。
	cases := []wrapCase{
		{name: "代码块包裹", content: "```json\n" + resaleAIDraftReply("二手显示器", "自用一年") + "\n```"},
		{name: "前后解释文字", content: "好的，文案如下：\n" + resaleAIDraftReply("二手显示器", "自用一年") + "\n以上。"},
		{name: "多余空行", content: "\n\n" + resaleAIDraftReply("二手显示器", "自用一年") + "\n\n"},
	}
	// current 是当前子测试用例。
	for _, current := range cases {
		// current 保存当前子测试独占的用例副本。
		current := current
		t.Run(current.name, func(t *testing.T) {
			// fake 是返回该包裹形态的本地替身。
			fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(current.content))
			// config 是指向该替身的内存配置。
			config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
			// writer 是注入了替身客户端的写稿器。
			writer := newTestResaleAIDraftWriter(t, fake, config, nil)

			// result、writeErr 保存写稿结果与失败原因。
			result, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, adapterSampleDraftWriteInput())
			if writeErr != nil {
				t.Fatalf("包裹形态必须容错: %v", writeErr)
			}
			if result.Title != "二手显示器" || result.Description != "自用一年" {
				t.Fatalf("解析结果必须正确: %+v", result)
			}
		})
	}
}

// TestResaleAIDraftWriterRejectsUnparsableReply 验证模型回复无法解析、缺少标题或提取不到正文时返回错误，
// 由应用层降级为确定性模板；错误信息不得包含模型原文。
func TestResaleAIDraftWriterRejectsUnparsableReply(t *testing.T) {
	// badCase 描述一种不可接受的模型回复。
	type badCase struct {
		// name 是子测试名称。
		name string
		// response 是替身返回的响应正文。
		response string
		// wantErr 是期望错误中出现的片段。
		wantErr string
	}
	// secretText 是一段不应出现在错误信息里的模型原文。
	secretText := "模型原文里的敏感内容"
	// cases 覆盖正文不是 JSON、没有候选、标题缺失与完全无法解析四种情形。
	cases := []badCase{
		{name: "响应不是 JSON", response: secretText, wantErr: "提取写稿回复失败"},
		{name: "没有候选", response: `{"choices":[]}`, wantErr: "提取写稿回复失败"},
		{name: "标题缺失", response: resaleAIChatReply(resaleAIDraftReply("   ", "自用一年")), wantErr: "缺少标题"},
		{name: "正文无法解析", response: resaleAIChatReply(secretText + " {" + secretText), wantErr: "无法解析"},
	}
	// current 是当前子测试用例。
	for _, current := range cases {
		// current 保存当前子测试独占的用例副本。
		current := current
		t.Run(current.name, func(t *testing.T) {
			// fake 是返回该回复的本地替身。
			fake := newResaleAITestServer(t, http.StatusOK, current.response)
			// config 是指向该替身的内存配置。
			config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
			// writer 是注入了替身客户端的写稿器。
			writer := newTestResaleAIDraftWriter(t, fake, config, nil)

			// result、writeErr 保存写稿结果与失败原因。
			result, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, adapterSampleDraftWriteInput())
			if writeErr == nil || !strings.Contains(writeErr.Error(), current.wantErr) {
				t.Fatalf("必须返回含 %q 的错误，got result=%+v err=%v", current.wantErr, result, writeErr)
			}
			if result.Title != "" || result.Description != "" {
				t.Fatalf("失败时不得返回任何文案: %+v", result)
			}
			if strings.Contains(writeErr.Error(), secretText) {
				t.Fatalf("错误信息不得包含模型原文: %v", writeErr)
			}
		})
	}
}

// TestResaleAIDraftWriterRejectsOversizedOutput 验证标题或描述超长时整体失败而不是截断：
// 被截断的标题会变成半句话，发布出去比退回确定性模板更糟。
func TestResaleAIDraftWriterRejectsOversizedOutput(t *testing.T) {
	// overCase 描述一种超长输出形态。
	type overCase struct {
		// name 是子测试名称。
		name string
		// title 是模型给出的标题。
		title string
		// description 是模型给出的描述。
		description string
		// wantErr 是期望错误中出现的片段。
		wantErr string
	}
	// cases 覆盖标题超长与描述超长两种情形。
	cases := []overCase{
		{
			name: "标题超长", title: strings.Repeat("字", maxResaleDraftTitleRunes+1), description: "自用一年",
			wantErr: "标题超过",
		},
		{
			name: "描述超长", title: "二手显示器", description: strings.Repeat("字", maxResaleDraftDescriptionRunes+1),
			wantErr: "描述超过",
		},
	}
	// current 是当前子测试用例。
	for _, current := range cases {
		// current 保存当前子测试独占的用例副本。
		current := current
		t.Run(current.name, func(t *testing.T) {
			// fake 是返回超长文案的本地替身。
			fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIDraftReply(current.title, current.description)))
			// config 是指向该替身的内存配置。
			config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
			// writer 是注入了替身客户端的写稿器。
			writer := newTestResaleAIDraftWriter(t, fake, config, nil)

			// result、writeErr 保存写稿结果与失败原因。
			result, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, adapterSampleDraftWriteInput())
			if writeErr == nil || !strings.Contains(writeErr.Error(), current.wantErr) {
				t.Fatalf("超长必须整体失败，got result 长度=%d/%d err=%v", len(result.Title), len(result.Description), writeErr)
			}
			if result.Title != "" || result.Description != "" {
				t.Fatalf("超长时不得返回截断后的文案: %+v", result)
			}
		})
	}
}

// TestResaleAIDraftWriterRejectsOversizedInput 验证采购事实总长度超限时返回错误而不是截断后继续写稿：
// 截断会让写稿摘录到不完整的瑕疵说明，比不用 AI 更危险；超限时也不得发出请求。
func TestResaleAIDraftWriterRejectsOversizedInput(t *testing.T) {
	// fake 是用于统计请求数的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIDraftReply("二手显示器", "自用一年")))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// writer 是注入了替身客户端的写稿器。
	writer := newTestResaleAIDraftWriter(t, fake, config, nil)
	// limit 是本次测试使用的输入上限，刻意调小以便构造超长输入。
	limit := 64
	writer.maxInputRunes = limit
	// input 是瑕疵说明超出输入上限的写稿事实清单。
	input := adapterSampleDraftWriteInput()
	input.FlawNote = strings.Repeat("瑕", limit*3)

	// result、writeErr 保存写稿结果与失败原因。
	result, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, input)
	if writeErr == nil || !strings.Contains(writeErr.Error(), "超过") {
		t.Fatalf("超长输入必须返回错误，got result=%+v err=%v", result, writeErr)
	}
	if fake.requestCount() != 0 {
		t.Fatalf("输入超限时不得发出请求，got %d", fake.requestCount())
	}
}

// TestResaleAIDraftWriterEnforcesAssertionGrounding 验证断言落地校验：
// 原文里出现过的断言词是合法摘录，原文里没有的断言词必须整体拒绝。
func TestResaleAIDraftWriterEnforcesAssertionGrounding(t *testing.T) {
	// groundingCase 描述一种断言落地组合。
	type groundingCase struct {
		// name 是子测试名称。
		name string
		// title 是模型给出的标题。
		title string
		// description 是模型给出的描述。
		description string
		// wantErr 是期望错误中出现的片段；为空表示必须成功。
		wantErr string
	}
	// cases 覆盖合法摘录、标题自造断言、描述自造断言三种组合。
	cases := []groundingCase{
		{name: "原文摘录九九新", title: "某品牌 X1 九九新", description: "九九新，仅拆封。", wantErr: ""},
		{name: "标题自造正品", title: "正品 某品牌 X1", description: "自用一年。", wantErr: "标题含原文没有的主观断言"},
		{name: "描述自造无瑕疵", title: "某品牌 X1", description: "无瑕疵，放心购买。", wantErr: "描述含原文没有的主观断言"},
	}
	// current 是当前子测试用例。
	for _, current := range cases {
		// current 保存当前子测试独占的用例副本。
		current := current
		t.Run(current.name, func(t *testing.T) {
			// fake 是返回该文案的本地替身。
			fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIDraftReply(current.title, current.description)))
			// config 是指向该替身的内存配置。
			config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
			// writer 是注入了替身客户端的写稿器。
			writer := newTestResaleAIDraftWriter(t, fake, config, nil)

			// result、writeErr 保存写稿结果与失败原因。
			result, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, adapterSampleDraftWriteInput())
			if current.wantErr == "" {
				if writeErr != nil {
					t.Fatalf("原文摘录必须通过校验: %v", writeErr)
				}
				if result.Title != current.title || result.Description != current.description {
					t.Fatalf("必须原样返回文案: %+v", result)
				}
				return
			}
			if writeErr == nil || !strings.Contains(writeErr.Error(), current.wantErr) {
				t.Fatalf("必须返回含 %q 的错误，got result=%+v err=%v", current.wantErr, result, writeErr)
			}
			if result.Title != "" || result.Description != "" {
				t.Fatalf("拒绝时不得返回任何文案: %+v", result)
			}
		})
	}
}

// TestResaleAIDraftWriterSkipsRequestWhenConfigIncomplete 验证配置缺失时直接失败且不发请求。
func TestResaleAIDraftWriterSkipsRequestWhenConfigIncomplete(t *testing.T) {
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
		// current 保存当前子测试独占的用例副本。
		current := current
		t.Run(current.name, func(t *testing.T) {
			// fake 是用于统计请求数的本地替身。
			fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIDraftReply("二手显示器", "自用一年")))
			// config 是按用例裁剪后的内存配置。
			config := &fakeResaleAIConfig{apiKey: current.apiKey, model: current.model}
			// writer 是注入了替身客户端的写稿器。
			writer := newTestResaleAIDraftWriter(t, fake, config, nil)
			if current.baseURL != "" {
				config.mu.Lock()
				config.baseURL = current.baseURL
				config.mu.Unlock()
			}

			// result、writeErr 保存写稿结果与失败原因。
			result, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, adapterSampleDraftWriteInput())
			if writeErr == nil || !strings.Contains(writeErr.Error(), current.wantErr) {
				t.Fatalf("必须返回含 %q 的错误，got result=%+v err=%v", current.wantErr, result, writeErr)
			}
			if fake.requestCount() != 0 {
				t.Fatalf("配置缺失时不得发出请求，got %d", fake.requestCount())
			}
		})
	}
}

// TestResaleAIDraftWriterPropagatesConfigError 验证配置读取失败时返回错误且不发出请求。
func TestResaleAIDraftWriterPropagatesConfigError(t *testing.T) {
	// fake 是用于统计请求数的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIDraftReply("二手显示器", "自用一年")))
	// config 是读取失败的内存配置。
	config := &fakeResaleAIConfig{err: errors.New("系统设置不可用")}
	// writer 是注入了替身客户端的写稿器。
	writer := newTestResaleAIDraftWriter(t, fake, config, nil)

	// result、writeErr 保存写稿结果与失败原因。
	result, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, adapterSampleDraftWriteInput())
	if writeErr == nil || !strings.Contains(writeErr.Error(), "读取 AI 配置失败") {
		t.Fatalf("必须返回配置读取失败错误，got result=%+v err=%v", result, writeErr)
	}
	if fake.requestCount() != 0 {
		t.Fatalf("配置读取失败时不得发出请求，got %d", fake.requestCount())
	}
}

// TestResaleAIDraftWriterRejectsUntrustedEndpoint 验证出站客户端构造失败时返回错误且不发出请求。
func TestResaleAIDraftWriterRejectsUntrustedEndpoint(t *testing.T) {
	// fake 是用于统计请求数的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIDraftReply("二手显示器", "自用一年")))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// clientErr 是受信任端点策略拒绝的原因。
	clientErr := errors.New("地址不在受信任端点范围内")
	// writer 是注入了会拒绝构造客户端的写稿器。
	writer := newTestResaleAIDraftWriter(t, fake, config, clientErr)

	// result、writeErr 保存写稿结果与失败原因。
	result, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, adapterSampleDraftWriteInput())
	if writeErr == nil || !strings.Contains(writeErr.Error(), "AI API 地址无效") || result.Title != "" {
		t.Fatalf("端点策略拒绝必须返回错误，got result=%+v err=%v", result, writeErr)
	}
	if fake.requestCount() != 0 {
		t.Fatalf("端点策略拒绝时不得发出请求，got %d", fake.requestCount())
	}
}

// TestResaleAIDraftWriterRejectsNon2xxWithoutLeakingKey 验证非 2xx 响应返回错误、不回显远端正文、错误信息不含密钥。
func TestResaleAIDraftWriterRejectsNon2xxWithoutLeakingKey(t *testing.T) {
	// statusCase 描述一种非成功状态码。
	type statusCase struct {
		// name 是子测试名称。
		name string
		// status 是替身返回的 HTTP 状态码。
		status int
	}
	// upstreamText 是上游返回的正文，不得出现在错误信息里。
	upstreamText := "上游错误正文里的敏感内容"
	// cases 覆盖 400、401、429 与 500 四种状态码。
	cases := []statusCase{
		{name: "400", status: http.StatusBadRequest},
		{name: "401", status: http.StatusUnauthorized},
		{name: "429", status: http.StatusTooManyRequests},
		{name: "500", status: http.StatusInternalServerError},
	}
	// current 是当前子测试用例。
	for _, current := range cases {
		// current 保存当前子测试独占的用例副本。
		current := current
		t.Run(current.name, func(t *testing.T) {
			// fake 是返回该状态码与上游正文的本地替身。
			fake := newResaleAITestServer(t, current.status, upstreamText)
			// config 是指向该替身的内存配置。
			config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
			// writer 是注入了替身客户端的写稿器。
			writer := newTestResaleAIDraftWriter(t, fake, config, nil)

			// result、writeErr 保存写稿结果与失败原因。
			result, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, adapterSampleDraftWriteInput())
			if writeErr == nil || !strings.Contains(writeErr.Error(), "AI 写稿请求失败") {
				t.Fatalf("非 2xx 必须返回错误，got result=%+v err=%v", result, writeErr)
			}
			if strings.Contains(writeErr.Error(), upstreamText) {
				t.Fatalf("错误信息不得回显远端正文: %v", writeErr)
			}
			if strings.Contains(writeErr.Error(), testResaleAPIKey) {
				t.Fatalf("错误信息不得包含密钥: %v", writeErr)
			}
		})
	}
}

// TestResaleAIDraftWriterRejectsOversizedResponse 验证响应体超过上限时返回错误而不是截断后继续解析。
func TestResaleAIDraftWriterRejectsOversizedResponse(t *testing.T) {
	// padding 是把响应体撑到上限之外的填充文本。
	padding := strings.Repeat("x", MaxResaleAIResponseBytes+1)
	// fake 是返回超限响应的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, padding)
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// writer 是注入了替身客户端的写稿器。
	writer := newTestResaleAIDraftWriter(t, fake, config, nil)

	// result、writeErr 保存写稿结果与失败原因。
	result, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, adapterSampleDraftWriteInput())
	if writeErr == nil || !strings.Contains(writeErr.Error(), "超过") {
		t.Fatalf("超限响应必须返回错误，got result=%+v err=%v", result, writeErr)
	}
}

// TestResaleAIDraftWriterEffectiveLimits 验证零值上限回落到生产默认值，避免零值结构体发出非法请求。
func TestResaleAIDraftWriterEffectiveLimits(t *testing.T) {
	// cases 是「名称、写稿器实例」组合，覆盖零值与显式值两种情形。
	cases := []struct {
		// name 是子测试名称。
		name string
		// writer 是待测写稿器实例。
		writer *ResaleAIDraftWriter
		// wantTokens 是期望生效的生成上限。
		wantTokens int
		// wantInputRunes 是期望生效的输入上限。
		wantInputRunes int
	}{
		{name: "零值回落", writer: &ResaleAIDraftWriter{}, wantTokens: ResaleAIDraftWriterMaxTokens, wantInputRunes: ResaleAIDraftWriterMaxInputRunes},
		{name: "负值回落", writer: &ResaleAIDraftWriter{maxTokens: -1, maxInputRunes: -1}, wantTokens: ResaleAIDraftWriterMaxTokens, wantInputRunes: ResaleAIDraftWriterMaxInputRunes},
		{name: "显式值生效", writer: &ResaleAIDraftWriter{maxTokens: 100, maxInputRunes: 200}, wantTokens: 100, wantInputRunes: 200},
	}
	// testCase 是当前遍历的上限组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// gotTokens、gotInputRunes 保存生效的生成上限与输入上限。
			gotTokens, gotInputRunes := testCase.writer.effectiveLimits()
			if gotTokens != testCase.wantTokens || gotInputRunes != testCase.wantInputRunes {
				t.Fatalf("生效上限不符: got=%d/%d want=%d/%d", gotTokens, gotInputRunes, testCase.wantTokens, testCase.wantInputRunes)
			}
		})
	}
}

// TestResaleAIDraftWriterBuildsFactListWithinLimit 验证事实清单构造器在上限内返回完整文本、超限时返回错误。
func TestResaleAIDraftWriterBuildsFactListWithinLimit(t *testing.T) {
	// content、contentErr 保存上限内的事实清单与失败原因。
	content, contentErr := buildResaleAIDraftUserContent(adapterSampleDraftWriteInput(), ResaleAIDraftWriterMaxInputRunes)
	if contentErr != nil {
		t.Fatalf("上限内不得报错: %v", contentErr)
	}
	// lineCount 保存清单行数；七个事实字段必须各占一行。
	if lineCount := strings.Count(content, "\n") + 1; lineCount != 7 {
		t.Fatalf("事实清单必须逐项成行，got %d 行: %q", lineCount, content)
	}
	// _, oversizeErr 保存把上限压到极小后的失败原因。
	if _, oversizeErr := buildResaleAIDraftUserContent(adapterSampleDraftWriteInput(), 8); oversizeErr == nil {
		t.Fatal("超限必须返回错误而不是截断")
	}
}

// TestResaleAIDraftWriterDecodesReplyShapes 验证写稿载荷解析器对整段 JSON、包裹形态与不可解析文本的处理。
func TestResaleAIDraftWriterDecodesReplyShapes(t *testing.T) {
	// payload、decodeErr 保存整段 JSON 的解析结果与失败原因。
	payload, decodeErr := decodeResaleAIDraft(resaleAIDraftReply("二手显示器", "自用一年"))
	if decodeErr != nil || payload.Title != "二手显示器" || payload.Description != "自用一年" {
		t.Fatalf("整段 JSON 必须直接解析: payload=%+v err=%v", payload, decodeErr)
	}
	// wrapped、wrappedErr 保存包裹形态的解析结果与失败原因。
	wrapped, wrappedErr := decodeResaleAIDraft("```json\n" + resaleAIDraftReply("二手显示器", "自用一年") + "\n```")
	if wrappedErr != nil || wrapped.Title != "二手显示器" {
		t.Fatalf("包裹形态必须容错: payload=%+v err=%v", wrapped, wrappedErr)
	}
	// _, brokenErr 保存完全不可解析文本的失败原因。
	if _, brokenErr := decodeResaleAIDraft("没有任何 JSON 结构"); brokenErr == nil {
		t.Fatal("不可解析文本必须报错")
	}
}

// TestResaleAIDraftWriterGroundingSourcesExcludeState 验证落地校验的原文来源只包含六项事实文本，
// 拆封状态是客观事实记录，不参与主观断言的落地判断。
func TestResaleAIDraftWriterGroundingSourcesExcludeState(t *testing.T) {
	// input 是带拆封状态的写稿事实清单。
	input := adapterSampleDraftWriteInput()
	// sources 是落地校验使用的原文来源集合。
	sources := resaleAIDraftGroundingSources(input)
	if len(sources) != 6 {
		t.Fatalf("落地来源必须是六项事实文本，got %d", len(sources))
	}
	if resaleDraftHasUngroundedAssertion("到货时已拆封", sources) {
		t.Fatal("拆封状态是客观事实，不得被当成未落地断言")
	}
	if !resaleDraftHasUngroundedAssertion("保证真", sources) {
		t.Fatal("原文没有的断言必须被识别为未落地")
	}
	if resaleDraftHasUngroundedAssertion("九九新，仅拆封", sources) {
		t.Fatal("原文出现过的断言必须视为合法摘录")
	}
	if resaleDraftHasUngroundedAssertion("自用一年，配件齐全", sources) {
		t.Fatal("不含断言词的文案必须通过")
	}
}
