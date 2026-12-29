package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	readinessapp "xianyu-go/internal/application/readiness"
	"xianyu-go/internal/db"
)

// readinessDrafterTestUserID 是草拟适配器测试使用的发起用户主键；密钥读取必须按该身份留审计。
const readinessDrafterTestUserID int64 = 77

// readinessDrafterTestAPIKey 是测试专用的占位密钥，不对应任何真实服务凭证；只用于确认它被写进请求头而不外泄。
const readinessDrafterTestAPIKey = "readiness-drafter-test-secret"

// readinessDrafterTestModel 是测试专用的占位模型名。
const readinessDrafterTestModel = "readiness-drafter-test-model"

// readinessDrafterTestCategory 是草拟适配器测试使用的占位主营品类。
const readinessDrafterTestCategory = "  数码配件  "

// readinessDrafterTestSecret 是配置读取测试专用的占位密钥值，用来验证审计与错误都不落秘密。
const readinessDrafterTestSecret = "readiness-drafter-config-secret"

// readinessDrafterTestCiphertext 是测试专用的伪造密文，用来触发「已加密但缺少数据密钥」的受控读取失败。
const readinessDrafterTestCiphertext = "enc:v1:not-a-real-readiness-ciphertext"

// readinessShopDraftFullJSON 是一份覆盖全部归一分支的模型输出样例：
// 含空白关键词、空白回复、空白模板名称、非法变量模板、首尾空白字段与合法图片令牌，
// 用来一次断言丢弃规则、裁剪规则与变量语法校验都按预期生效。
const readinessShopDraftFullJSON = `{
  "keywords": [
    {"keyword": "包邮吗", "reply": "是否包邮以商品页标注为准。"},
    {"keyword": "   ", "reply": "关键词为空白必须整条丢弃"},
    {"keyword": "有货吗", "reply": "   "}
  ],
  "default_reply": "  您好，消息已收到，我会尽快回复。  ",
  "delivery_templates": [
    {"name": "  常规发货说明  ", "messages": ["  订单已确认，商品会尽快发出。  ", "   ", "{{library_image:12}}"]},
    {"name": "", "messages": ["名称为空白的模板必须丢弃"]},
    {"name": "非法变量模板", "messages": ["{{unknown_var}}"]}
  ],
  "shop_rules": "  议价请在订单页沟通，不承诺站外优惠。  "
}`

// newReadinessShopContentDrafter 构造注入了本地替身端点与内存配置的店铺话术草拟适配器。
// fake 是本地替身端点，测试用它的请求计数与请求快照做断言；config 是内存配置端口；
// clientErr 非空时让端点客户端构造失败，用于覆盖受信任端点策略拒绝出站的分支；返回值是可直接调用的草拟适配器。
func newReadinessShopContentDrafter(t *testing.T, fake *resaleAITestServer, config *fakeResaleAIConfig, clientErr error) *ReadinessShopContentDrafter {
	t.Helper()
	// drafter、err 保存构造结果与失败原因。
	drafter, err := NewReadinessShopContentDrafter(config)
	if err != nil {
		t.Fatalf("NewReadinessShopContentDrafter: %v", err)
	}
	drafter.newHTTPClient = func(string) (*http.Client, error) {
		if clientErr != nil {
			return nil, clientErr
		}
		return fake.server.Client(), nil
	}
	config.mu.Lock()
	config.baseURL = fake.server.URL
	config.mu.Unlock()
	return drafter
}

// TestNewReadinessShopContentDrafterRejectsNilConfig 验证必需端口缺失时构造失败，避免半构造对象被使用。
func TestNewReadinessShopContentDrafterRejectsNilConfig(t *testing.T) {
	// drafter、err 保存构造结果与失败原因。
	drafter, err := NewReadinessShopContentDrafter(nil)
	if err == nil || drafter != nil {
		t.Fatalf("配置端口缺失必须构造失败，got drafter=%v err=%v", drafter, err)
	}
}

// TestNewReadinessShopContentDrafterFromStoreRejectsNilStore 验证缺少数据库入口时构造失败。
func TestNewReadinessShopContentDrafterFromStoreRejectsNilStore(t *testing.T) {
	// drafter、err 保存构造结果与失败原因。
	drafter, err := NewReadinessShopContentDrafterFromStore(nil)
	if err == nil || drafter != nil {
		t.Fatalf("缺少 Store 必须构造失败，got drafter=%v err=%v", drafter, err)
	}
}

// TestNewReadinessShopContentDrafterFromStoreAssemblesReader 验证按数据库装配时使用店铺话术草拟专用的配置读取器与生产默认上限。
func TestNewReadinessShopContentDrafterFromStoreAssemblesReader(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// drafter、err 保存构造结果与失败原因。
	drafter, err := NewReadinessShopContentDrafterFromStore(store)
	if err != nil || drafter == nil {
		t.Fatalf("按数据库装配必须成功，got drafter=%v err=%v", drafter, err)
	}
	// reader、isReader 保存配置端口的类型断言结果；草拟必须使用独立审计资源名的读取器而不是复用选品解析的读取器。
	reader, isReader := drafter.config.(*ReadinessAIConfigReader)
	if !isReader || reader.settings == nil {
		t.Fatalf("必须装配店铺话术草拟专用配置读取器，got %T", drafter.config)
	}
	if drafter.newHTTPClient == nil {
		t.Fatal("必须装配受信任端点客户端工厂")
	}
	if drafter.maxTokens != ReadinessDraftMaxTokens || drafter.maxCategoryRunes != ReadinessDraftMaxCategoryRunes {
		t.Fatalf("必须使用生产默认上限，got maxTokens=%d maxCategoryRunes=%d", drafter.maxTokens, drafter.maxCategoryRunes)
	}
}

// TestReadinessShopContentDrafterRejectsUninitialized 验证空指针、缺失配置端口与缺失客户端工厂都拒绝且不发请求。
func TestReadinessShopContentDrafterRejectsUninitialized(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// fake 是用于统计请求数的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(readinessShopDraftFullJSON))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: readinessDrafterTestAPIKey, model: readinessDrafterTestModel}
	// nilDrafter 是未构造的适配器，方法必须在空指针上安全拒绝。
	var nilDrafter *ReadinessShopContentDrafter
	// missingClient 是缺客户端工厂的半构造对象。
	missingClient := &ReadinessShopContentDrafter{config: config}
	// missingConfig 是缺配置端口的半构造对象。
	missingConfig := &ReadinessShopContentDrafter{newHTTPClient: func(string) (*http.Client, error) { return fake.server.Client(), nil }}
	// cases 是「名称、草拟器实例」组合，覆盖三种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// drafter 是待测草拟器实例。
		drafter *ReadinessShopContentDrafter
	}{
		{name: "空指针适配器", drafter: nilDrafter},
		{name: "缺少客户端工厂", drafter: missingClient},
		{name: "缺少配置端口", drafter: missingConfig},
	}
	// current 是当前遍历的未装配组合。
	for _, current := range cases {
		// current 保存当前子测试独占的用例副本。
		current := current
		t.Run(current.name, func(t *testing.T) {
			// suggestion、draftErr 保存草拟结果与失败原因。
			suggestion, draftErr := current.drafter.DraftShopContent(ctx, readinessDrafterTestUserID, readinessDrafterTestCategory)
			if draftErr == nil || !strings.Contains(draftErr.Error(), "店铺话术草拟适配器未初始化") {
				t.Fatalf("未装配必须拒绝，got suggestion=%+v err=%v", suggestion, draftErr)
			}
			if len(suggestion.Keywords) != 0 || suggestion.DefaultReply != "" || suggestion.ShopRules != "" || len(suggestion.DeliveryTemplates) != 0 {
				t.Fatalf("拒绝时不得返回任何建议: %+v", suggestion)
			}
		})
	}
	if fake.requestCount() != 0 {
		t.Fatalf("未装配时不得发出请求，got %d", fake.requestCount())
	}
}

// TestReadinessShopContentDrafterSkipsRequestWhenConfigIncomplete 验证缺密钥、缺模型或缺地址时直接失败且不发请求。
func TestReadinessShopContentDrafterSkipsRequestWhenConfigIncomplete(t *testing.T) {
	// missingCase 描述一种连接配置缺失组合。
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
	// cases 覆盖缺密钥、缺模型、两者都缺与缺地址四种组合。
	cases := []missingCase{
		{name: "缺密钥", apiKey: "", model: readinessDrafterTestModel, wantErr: "未配置 AI API Key 或模型"},
		{name: "缺模型", apiKey: readinessDrafterTestAPIKey, model: "", wantErr: "未配置 AI API Key 或模型"},
		{name: "两者都缺", apiKey: "  ", model: "  ", wantErr: "未配置 AI API Key 或模型"},
		{name: "缺地址", apiKey: readinessDrafterTestAPIKey, model: readinessDrafterTestModel, baseURL: " ", wantErr: "未配置 AI API 地址"},
	}
	// current 是当前遍历的配置缺失组合。
	for _, current := range cases {
		// current 保存当前子测试独占的用例副本。
		current := current
		t.Run(current.name, func(t *testing.T) {
			// fake 是用于统计请求数的本地替身。
			fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(readinessShopDraftFullJSON))
			// config 是按用例裁剪后的内存配置。
			config := &fakeResaleAIConfig{apiKey: current.apiKey, model: current.model}
			// drafter 是注入了替身客户端的草拟适配器。
			drafter := newReadinessShopContentDrafter(t, fake, config, nil)
			if current.baseURL != "" {
				config.mu.Lock()
				config.baseURL = current.baseURL
				config.mu.Unlock()
			}

			// suggestion、draftErr 保存草拟结果与失败原因。
			suggestion, draftErr := drafter.DraftShopContent(context.Background(), readinessDrafterTestUserID, readinessDrafterTestCategory)
			if draftErr == nil || !strings.Contains(draftErr.Error(), current.wantErr) {
				t.Fatalf("必须返回含 %q 的错误，got suggestion=%+v err=%v", current.wantErr, suggestion, draftErr)
			}
			if len(suggestion.Keywords) != 0 || suggestion.DefaultReply != "" || suggestion.ShopRules != "" {
				t.Fatalf("失败时不得返回任何建议: %+v", suggestion)
			}
			if fake.requestCount() != 0 {
				t.Fatalf("配置缺失时不得发出请求，got %d", fake.requestCount())
			}
			if strings.Contains(draftErr.Error(), readinessDrafterTestAPIKey) {
				t.Fatalf("错误信息不得包含密钥: %v", draftErr)
			}
		})
	}
}

// TestReadinessShopContentDrafterPropagatesConfigError 验证配置读取失败时直接失败且不发请求，且错误不回显底层原因。
func TestReadinessShopContentDrafterPropagatesConfigError(t *testing.T) {
	// fake 是用于统计请求数的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(readinessShopDraftFullJSON))
	// config 是读取失败的内存配置；底层原因刻意带敏感形状，验证它不会被回显。
	config := &fakeResaleAIConfig{err: errors.New("底层读取失败: https://secret.example.test/v1")}
	// drafter 是注入了替身客户端的草拟适配器。
	drafter := newReadinessShopContentDrafter(t, fake, config, nil)

	// suggestion、draftErr 保存草拟结果与失败原因。
	suggestion, draftErr := drafter.DraftShopContent(context.Background(), readinessDrafterTestUserID, readinessDrafterTestCategory)
	if draftErr == nil || draftErr.Error() != "读取 AI 配置失败，无法草拟店铺话术" {
		t.Fatalf("配置读取失败必须落固定文案，got suggestion=%+v err=%v", suggestion, draftErr)
	}
	if strings.Contains(draftErr.Error(), "secret.example.test") {
		t.Fatalf("错误信息不得回显底层原因: %v", draftErr)
	}
	if fake.requestCount() != 0 {
		t.Fatalf("配置读取失败时不得发出请求，got %d", fake.requestCount())
	}
}

// TestReadinessShopContentDrafterRejectsUntrustedEndpoint 验证受信任端点策略拒绝出站时返回错误且不发请求。
func TestReadinessShopContentDrafterRejectsUntrustedEndpoint(t *testing.T) {
	// fake 是用于统计请求数的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(readinessShopDraftFullJSON))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: readinessDrafterTestAPIKey, model: readinessDrafterTestModel}
	// clientErr 是受信任端点策略拒绝的原因。
	clientErr := errors.New("地址不在受信任端点范围内")
	// drafter 是注入了会拒绝构造客户端的草拟适配器。
	drafter := newReadinessShopContentDrafter(t, fake, config, clientErr)

	// suggestion、draftErr 保存草拟结果与失败原因。
	suggestion, draftErr := drafter.DraftShopContent(context.Background(), readinessDrafterTestUserID, readinessDrafterTestCategory)
	if draftErr == nil || !strings.Contains(draftErr.Error(), "AI API 地址无效") || len(suggestion.Keywords) != 0 {
		t.Fatalf("端点策略拒绝必须返回错误，got suggestion=%+v err=%v", suggestion, draftErr)
	}
	if fake.requestCount() != 0 {
		t.Fatalf("端点策略拒绝时不得发出请求，got %d", fake.requestCount())
	}
}

// TestReadinessShopContentDrafterDraftsShopContent 验证一次调用产出归一后的四类建议，
// 并且请求形状、系统提示词边界、密钥只进请求头、按发起用户读取配置四项约束都成立。
func TestReadinessShopContentDrafterDraftsShopContent(t *testing.T) {
	// fake 是返回字段齐全响应的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(readinessShopDraftFullJSON))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: readinessDrafterTestAPIKey, model: readinessDrafterTestModel}
	// drafter 是注入了替身客户端的草拟适配器。
	drafter := newReadinessShopContentDrafter(t, fake, config, nil)

	// suggestion、draftErr 保存草拟结果与失败原因。
	suggestion, draftErr := drafter.DraftShopContent(context.Background(), readinessDrafterTestUserID, readinessDrafterTestCategory)
	if draftErr != nil {
		t.Fatalf("DraftShopContent: %v", draftErr)
	}
	if config.calls != 1 || config.gotUserID != readinessDrafterTestUserID {
		t.Fatalf("配置端口必须按发起用户读一次，got calls=%d userID=%d", config.calls, config.gotUserID)
	}
	if len(suggestion.Keywords) != 1 || suggestion.Keywords[0].Keyword != "包邮吗" ||
		suggestion.Keywords[0].Reply != "是否包邮以商品页标注为准。" {
		t.Fatalf("关键词建议必须丢弃空白条目并保留合法条目: %+v", suggestion.Keywords)
	}
	if suggestion.DefaultReply != "您好，消息已收到，我会尽快回复。" {
		t.Fatalf("默认回复必须去除首尾空白: %q", suggestion.DefaultReply)
	}
	if suggestion.ShopRules != "议价请在订单页沟通，不承诺站外优惠。" {
		t.Fatalf("店铺规则必须去除首尾空白: %q", suggestion.ShopRules)
	}
	if len(suggestion.DeliveryTemplates) != 1 {
		t.Fatalf("发货模板必须丢弃空白名称与非法变量模板: %+v", suggestion.DeliveryTemplates)
	}
	// template 是唯一通过校验的模板建议。
	template := suggestion.DeliveryTemplates[0]
	if template.Name != "常规发货说明" || len(template.Messages) != 2 {
		t.Fatalf("模板名称与消息条数不符: %+v", template)
	}
	if template.Messages[0] != "订单已确认，商品会尽快发出。" || template.Messages[1] != "{{library_image:12}}" {
		t.Fatalf("模板消息必须去除空白条目并保留图片令牌: %+v", template.Messages)
	}
	if fake.requestCount() != 1 {
		t.Fatalf("一次草拟只能发出一次请求，got %d", fake.requestCount())
	}

	// captured 是替身收到的请求快照，用于确认请求形状与密钥位置。
	captured := fake.lastRequest()
	if captured.method != http.MethodPost || captured.path != "/chat/completions" {
		t.Fatalf("请求路径不符: %s %s", captured.method, captured.path)
	}
	if captured.authorization != "Bearer "+readinessDrafterTestAPIKey {
		t.Fatalf("密钥必须出现在请求头: %q", captured.authorization)
	}
	if strings.Contains(string(captured.body), readinessDrafterTestAPIKey) {
		t.Fatalf("请求正文不得包含密钥")
	}
	// sent 保存解码后的请求载荷，用于确认生成上限、温度与提示词边界。
	var sent resaleAIChatRequest
	// decodeErr 表示替身收到的正文不是草拟适配器发出的 JSON 请求；出现即说明请求构造有误。
	decodeErr := json.Unmarshal(captured.body, &sent)
	if decodeErr != nil {
		t.Fatalf("请求正文无法解码: %v", decodeErr)
	}
	if sent.Temperature != 0 || sent.MaxTokens != ReadinessDraftMaxTokens || sent.Model != readinessDrafterTestModel {
		t.Fatalf("请求参数不符: %+v", sent)
	}
	if len(sent.Messages) != 2 || sent.Messages[0].Role != "system" || sent.Messages[1].Role != "user" {
		t.Fatalf("消息数组不符: %+v", sent.Messages)
	}
	// systemPrompt 是实际发出的系统提示词，用于确认五条硬性边界没有被删改。
	systemPrompt := sent.Messages[0].Content
	// boundary 是当前待确认是否仍然存在于提示词中的硬性边界片段。
	for _, boundary := range []string{"只给建议", "不得编造库存", "不得输出任何账号凭证", "不得使用双大括号变量"} {
		if !strings.Contains(systemPrompt, boundary) {
			t.Fatalf("系统提示词缺少边界 %q", boundary)
		}
	}
	if sent.Messages[1].Content != "主营品类：数码配件" {
		t.Fatalf("送入模型的品类文本不符: %q", sent.Messages[1].Content)
	}
}

// TestReadinessShopContentDrafterToleratesWrappedJSON 验证代码块包裹与前后解释文字都能被容错解码。
func TestReadinessShopContentDrafterToleratesWrappedJSON(t *testing.T) {
	// wrappedCase 描述一种被额外文字包裹的模型回复。
	type wrappedCase struct {
		// name 是子测试名称。
		name string
		// content 是模型回复正文。
		content string
	}
	// cases 覆盖代码块包裹、前后解释文字与纯 JSON 三种形态。
	cases := []wrappedCase{
		{name: "代码块包裹", content: "```json\n" + readinessShopDraftFullJSON + "\n```"},
		{name: "前后解释文字", content: "好的，建议如下：\n" + readinessShopDraftFullJSON + "\n以上仅供参考。"},
		{name: "纯 JSON", content: readinessShopDraftFullJSON},
	}
	// current 是当前遍历的包裹形态。
	for _, current := range cases {
		// current 保存当前子测试独占的用例副本。
		current := current
		t.Run(current.name, func(t *testing.T) {
			// fake 是返回该形态回复的本地替身。
			fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(current.content))
			// config 是指向该替身的内存配置。
			config := &fakeResaleAIConfig{apiKey: readinessDrafterTestAPIKey, model: readinessDrafterTestModel}
			// drafter 是注入了替身客户端的草拟适配器。
			drafter := newReadinessShopContentDrafter(t, fake, config, nil)

			// suggestion、draftErr 保存草拟结果与失败原因。
			suggestion, draftErr := drafter.DraftShopContent(context.Background(), readinessDrafterTestUserID, readinessDrafterTestCategory)
			if draftErr != nil {
				t.Fatalf("包裹形态必须容错解码: %v", draftErr)
			}
			if len(suggestion.Keywords) != 1 || suggestion.DefaultReply == "" || suggestion.ShopRules == "" {
				t.Fatalf("容错解码后必须拿到完整建议: %+v", suggestion)
			}
		})
	}
}

// TestReadinessShopContentDrafterRejectsNon2xxWithoutLeaking 验证非 2xx 响应返回带状态码的错误，且不回显远端正文与密钥。
func TestReadinessShopContentDrafterRejectsNon2xxWithoutLeaking(t *testing.T) {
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
	// current 是当前遍历的非成功状态码。
	for _, current := range cases {
		// current 保存当前子测试独占的用例副本。
		current := current
		t.Run(current.name, func(t *testing.T) {
			// fake 是返回该状态码与上游正文的本地替身。
			fake := newResaleAITestServer(t, current.status, upstreamText)
			// config 是指向该替身的内存配置。
			config := &fakeResaleAIConfig{apiKey: readinessDrafterTestAPIKey, model: readinessDrafterTestModel}
			// drafter 是注入了替身客户端的草拟适配器。
			drafter := newReadinessShopContentDrafter(t, fake, config, nil)

			// suggestion、draftErr 保存草拟结果与失败原因。
			suggestion, draftErr := drafter.DraftShopContent(context.Background(), readinessDrafterTestUserID, readinessDrafterTestCategory)
			if draftErr == nil || !strings.Contains(draftErr.Error(), fmt.Sprintf("HTTP %d", current.status)) {
				t.Fatalf("非 2xx 必须返回带状态码的错误，got suggestion=%+v err=%v", suggestion, draftErr)
			}
			if len(suggestion.Keywords) != 0 || suggestion.DefaultReply != "" || suggestion.ShopRules != "" {
				t.Fatalf("失败时不得返回任何建议: %+v", suggestion)
			}
			if strings.Contains(draftErr.Error(), upstreamText) {
				t.Fatalf("错误信息不得回显远端正文: %v", draftErr)
			}
			if strings.Contains(draftErr.Error(), readinessDrafterTestAPIKey) {
				t.Fatalf("错误信息不得包含密钥: %v", draftErr)
			}
		})
	}
}

// TestReadinessShopContentDrafterRejectsOversizedResponse 验证响应体超过上限时返回固定文案错误而不是截断后继续解析。
func TestReadinessShopContentDrafterRejectsOversizedResponse(t *testing.T) {
	// padding 是把响应体撑到上限之外的填充文本。
	padding := strings.Repeat("x", MaxResaleAIResponseBytes+1)
	// fake 是返回超限响应的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, padding)
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: readinessDrafterTestAPIKey, model: readinessDrafterTestModel}
	// drafter 是注入了替身客户端的草拟适配器。
	drafter := newReadinessShopContentDrafter(t, fake, config, nil)

	// suggestion、draftErr 保存草拟结果与失败原因。
	suggestion, draftErr := drafter.DraftShopContent(context.Background(), readinessDrafterTestUserID, readinessDrafterTestCategory)
	if draftErr == nil || draftErr.Error() != "读取 AI 草拟店铺话术响应失败" {
		t.Fatalf("超限响应必须落固定文案错误，got suggestion=%+v err=%v", suggestion, draftErr)
	}
}

// TestReadinessShopContentDrafterRejectsUnparsableReply 验证提取不到正文或正文无法解析时返回固定文案错误，且不回显模型原文与密钥。
func TestReadinessShopContentDrafterRejectsUnparsableReply(t *testing.T) {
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
	// cases 覆盖响应不是 JSON、没有候选、正文无对象与对象内不是合法 JSON 四种情形。
	cases := []badCase{
		{name: "响应不是 JSON", response: secretText, wantErr: "提取店铺话术草拟回复失败"},
		{name: "没有候选", response: `{"choices":[]}`, wantErr: "提取店铺话术草拟回复失败"},
		{name: "正文没有对象", response: resaleAIChatReply(secretText), wantErr: "AI 返回内容无法解析为店铺话术建议"},
		{name: "对象内不是合法 JSON", response: resaleAIChatReply(secretText + " {" + secretText + "}"), wantErr: "AI 返回内容无法解析为店铺话术建议"},
	}
	// current 是当前遍历的不可接受回复。
	for _, current := range cases {
		// current 保存当前子测试独占的用例副本。
		current := current
		t.Run(current.name, func(t *testing.T) {
			// fake 是返回该回复的本地替身。
			fake := newResaleAITestServer(t, http.StatusOK, current.response)
			// config 是指向该替身的内存配置。
			config := &fakeResaleAIConfig{apiKey: readinessDrafterTestAPIKey, model: readinessDrafterTestModel}
			// drafter 是注入了替身客户端的草拟适配器。
			drafter := newReadinessShopContentDrafter(t, fake, config, nil)

			// suggestion、draftErr 保存草拟结果与失败原因。
			suggestion, draftErr := drafter.DraftShopContent(context.Background(), readinessDrafterTestUserID, readinessDrafterTestCategory)
			if draftErr == nil || !strings.Contains(draftErr.Error(), current.wantErr) {
				t.Fatalf("必须返回含 %q 的错误，got suggestion=%+v err=%v", current.wantErr, suggestion, draftErr)
			}
			if len(suggestion.Keywords) != 0 || suggestion.DefaultReply != "" || suggestion.ShopRules != "" {
				t.Fatalf("失败时不得返回任何建议: %+v", suggestion)
			}
			if strings.Contains(draftErr.Error(), secretText) {
				t.Fatalf("错误信息不得包含模型原文: %v", draftErr)
			}
			if strings.Contains(draftErr.Error(), readinessDrafterTestAPIKey) {
				t.Fatalf("错误信息不得包含密钥: %v", draftErr)
			}
		})
	}
}

// TestReadinessShopContentDrafterEffectiveLimits 验证生成上限与品类长度上限在零值时回落到生产默认值。
func TestReadinessShopContentDrafterEffectiveLimits(t *testing.T) {
	// zero 是零值结构体，两个上限字段都未设置。
	zero := &ReadinessShopContentDrafter{}
	if zero.effectiveMaxTokens() != ReadinessDraftMaxTokens {
		t.Fatalf("零值生成上限必须回落默认值，got %d", zero.effectiveMaxTokens())
	}
	if zero.effectiveCategoryLimit() != ReadinessDraftMaxCategoryRunes {
		t.Fatalf("零值品类上限必须回落默认值，got %d", zero.effectiveCategoryLimit())
	}
	// negative 是显式写入负数的结构体，负数同样不得变成非法请求参数。
	negative := &ReadinessShopContentDrafter{maxTokens: -1, maxCategoryRunes: -1}
	if negative.effectiveMaxTokens() != ReadinessDraftMaxTokens {
		t.Fatalf("负值生成上限必须回落默认值，got %d", negative.effectiveMaxTokens())
	}
	if negative.effectiveCategoryLimit() != ReadinessDraftMaxCategoryRunes {
		t.Fatalf("负值品类上限必须回落默认值，got %d", negative.effectiveCategoryLimit())
	}
	// custom 是显式写入自定义上限的结构体，自定义值必须原样生效。
	custom := &ReadinessShopContentDrafter{maxTokens: 64, maxCategoryRunes: 8}
	if custom.effectiveMaxTokens() != 64 || custom.effectiveCategoryLimit() != 8 {
		t.Fatalf("自定义上限必须原样生效，got maxTokens=%d maxCategoryRunes=%d", custom.effectiveMaxTokens(), custom.effectiveCategoryLimit())
	}
}

// TestBuildReadinessShopDraftUserContent 验证主营品类文本的构造：空白拒绝、超限拒绝不截断、正常拼接。
func TestBuildReadinessShopDraftUserContent(t *testing.T) {
	// contentCase 描述一种主营品类输入及其期望。
	type contentCase struct {
		// name 是子测试名称。
		name string
		// category 是使用者输入的主营品类。
		category string
		// limit 是本次使用的字符上限。
		limit int
		// wantContent 是期望送入模型的文本。
		wantContent string
		// wantErr 是期望错误中出现的片段；空串表示必须成功。
		wantErr string
	}
	// longCategory 是超出上限的品类文本，由同一字符重复构成，便于断言拒绝而不是截断。
	longCategory := strings.Repeat("货", 9)
	// cases 覆盖空白、仅空白、超限、刚好等于上限、正常与零上限六种情形。
	cases := []contentCase{
		{name: "空串", category: "", limit: 8, wantErr: "主营品类不能为空"},
		{name: "仅空白", category: "   ", limit: 8, wantErr: "主营品类不能为空"},
		{name: "超限", category: longCategory, limit: 8, wantErr: "主营品类超过 8 个字符"},
		{name: "刚好等于上限", category: strings.Repeat("货", 8), limit: 8, wantContent: "主营品类：" + strings.Repeat("货", 8)},
		{name: "正常", category: "  数码配件  ", limit: 8, wantContent: "主营品类：数码配件"},
		{name: "零上限不截断", category: longCategory, limit: 0, wantContent: "主营品类：" + longCategory},
	}
	// current 是当前遍历的品类输入。
	for _, current := range cases {
		// current 保存当前子测试独占的用例副本。
		current := current
		t.Run(current.name, func(t *testing.T) {
			// content、contentErr 保存构造结果与失败原因。
			content, contentErr := buildReadinessShopDraftUserContent(current.category, current.limit)
			if current.wantErr == "" {
				if contentErr != nil || content != current.wantContent {
					t.Fatalf("必须成功构造文本，got content=%q err=%v", content, contentErr)
				}
				return
			}
			if contentErr == nil || !strings.Contains(contentErr.Error(), current.wantErr) {
				t.Fatalf("必须返回含 %q 的错误，got content=%q err=%v", current.wantErr, content, contentErr)
			}
			if content != "" {
				t.Fatalf("拒绝时不得返回截断后的文本: %q", content)
			}
		})
	}
}

// TestDecodeReadinessShopDraft 验证草拟载荷解码：直接解析、子串容错解析与无法解析三种路径。
func TestDecodeReadinessShopDraft(t *testing.T) {
	// decodeCase 描述一种模型正文及其期望。
	type decodeCase struct {
		// name 是子测试名称。
		name string
		// content 是模型回复正文。
		content string
		// wantOK 表示是否必须解析成功。
		wantOK bool
	}
	// cases 覆盖纯 JSON、代码块包裹、前后解释文字、无对象与对象内非法 JSON 五种情形。
	cases := []decodeCase{
		{name: "纯 JSON", content: `{"default_reply":"你好","shop_rules":"规则"}`, wantOK: true},
		{name: "代码块包裹", content: "```json\n{\"default_reply\":\"你好\"}\n```", wantOK: true},
		{name: "前后解释文字", content: "建议如下：{\"default_reply\":\"你好\"} 以上仅供参考", wantOK: true},
		{name: "无对象", content: "没有任何对象", wantOK: false},
		{name: "对象内非法 JSON", content: "前缀 {不是合法 JSON} 后缀", wantOK: false},
	}
	// current 是当前遍历的模型正文。
	for _, current := range cases {
		// current 保存当前子测试独占的用例副本。
		current := current
		t.Run(current.name, func(t *testing.T) {
			// payload、decodeErr 保存解析结果与失败原因。
			payload, decodeErr := decodeReadinessShopDraft(current.content)
			if current.wantOK {
				if decodeErr != nil {
					t.Fatalf("必须解析成功: %v", decodeErr)
				}
				if payload.DefaultReply == "" {
					t.Fatalf("解析结果必须保留字段: %+v", payload)
				}
				return
			}
			if decodeErr == nil || decodeErr.Error() != "AI 返回内容无法解析为店铺话术建议" {
				t.Fatalf("必须落固定文案错误，got payload=%+v err=%v", payload, decodeErr)
			}
			if payload.DefaultReply != "" || payload.ShopRules != "" || len(payload.Keywords) != 0 || len(payload.DeliveryTemplates) != 0 {
				t.Fatalf("失败时不得返回任何字段: %+v", payload)
			}
		})
	}
}

// TestNormalizeReadinessShopDraft 验证草拟结果归一：条数上限、字段裁剪、空白丢弃、非法模板丢弃与全空拒绝。
func TestNormalizeReadinessShopDraft(t *testing.T) {
	// longKeyword 是超过关键词上限的文本。
	longKeyword := strings.Repeat("词", maxReadinessDraftKeywordRunes+10)
	// longReply 是超过关键词回复上限的文本。
	longReply := strings.Repeat("复", maxReadinessDraftReplyRunes+10)
	// longDefaultReply 是超过默认回复上限的文本。
	longDefaultReply := strings.Repeat("默", maxReadinessDraftDefaultReplyRunes+10)
	// longShopRules 是超过店铺规则上限的文本。
	longShopRules := strings.Repeat("规", maxReadinessDraftShopRulesRunes+10)
	// payload 是同时触发条数上限、裁剪与丢弃规则的模型载荷。
	payload := readinessShopDraftPayload{
		Keywords: []readinessShopDraftKeyword{
			{Keyword: longKeyword, Reply: longReply},
			{Keyword: "  ", Reply: "空白关键词"},
			{Keyword: "有货吗", Reply: "  "},
			{Keyword: "  包邮吗  ", Reply: "  以商品页为准  "},
		},
		DefaultReply:      "  " + longDefaultReply + "  ",
		ShopRules:         "  " + longShopRules + "  ",
		DeliveryTemplates: []readinessShopDraftTemplate{{Name: "  常规  ", Messages: []string{" 第一条 ", "  ", "第二条"}}},
	}

	// suggestion、normalizeErr 保存归一结果与失败原因。
	suggestion, normalizeErr := normalizeReadinessShopDraft(payload)
	if normalizeErr != nil {
		t.Fatalf("normalizeReadinessShopDraft: %v", normalizeErr)
	}
	if suggestion.Keywords == nil || suggestion.DeliveryTemplates == nil {
		t.Fatal("两类切片必须初始化为非 nil，避免序列化为 null")
	}
	if len(suggestion.Keywords) != 2 {
		t.Fatalf("必须丢弃空白条目并保留两条合法建议: %+v", suggestion.Keywords)
	}
	if len([]rune(suggestion.Keywords[0].Keyword)) != maxReadinessDraftKeywordRunes {
		t.Fatalf("关键词必须裁剪到 %d 字符，got %d", maxReadinessDraftKeywordRunes, len([]rune(suggestion.Keywords[0].Keyword)))
	}
	if len([]rune(suggestion.Keywords[0].Reply)) != maxReadinessDraftReplyRunes {
		t.Fatalf("关键词回复必须裁剪到 %d 字符，got %d", maxReadinessDraftReplyRunes, len([]rune(suggestion.Keywords[0].Reply)))
	}
	if suggestion.Keywords[1].Keyword != "包邮吗" || suggestion.Keywords[1].Reply != "以商品页为准" {
		t.Fatalf("合法条目必须去除首尾空白: %+v", suggestion.Keywords[1])
	}
	if len([]rune(suggestion.DefaultReply)) != maxReadinessDraftDefaultReplyRunes {
		t.Fatalf("默认回复必须裁剪到 %d 字符，got %d", maxReadinessDraftDefaultReplyRunes, len([]rune(suggestion.DefaultReply)))
	}
	if len([]rune(suggestion.ShopRules)) != maxReadinessDraftShopRulesRunes {
		t.Fatalf("店铺规则必须裁剪到 %d 字符，got %d", maxReadinessDraftShopRulesRunes, len([]rune(suggestion.ShopRules)))
	}
	if len(suggestion.DeliveryTemplates) != 1 || len(suggestion.DeliveryTemplates[0].Messages) != 2 {
		t.Fatalf("模板消息必须丢弃空白条目: %+v", suggestion.DeliveryTemplates)
	}

	// overflowKeywords 是超过关键词条数上限的载荷。
	overflowKeywords := readinessShopDraftPayload{Keywords: make([]readinessShopDraftKeyword, 0, maxReadinessDraftKeywords+5)}
	// index 是当前填充的关键词序号。
	for index := 0; index < maxReadinessDraftKeywords+5; index++ {
		overflowKeywords.Keywords = append(overflowKeywords.Keywords, readinessShopDraftKeyword{
			Keyword: fmt.Sprintf("关键词%d", index), Reply: "统一回复",
		})
	}
	// keywordLimited、keywordErr 保存条数上限归一结果与失败原因。
	keywordLimited, keywordErr := normalizeReadinessShopDraft(overflowKeywords)
	if keywordErr != nil || len(keywordLimited.Keywords) != maxReadinessDraftKeywords {
		t.Fatalf("关键词必须收敛到 %d 条，got %d err=%v", maxReadinessDraftKeywords, len(keywordLimited.Keywords), keywordErr)
	}

	// overflowTemplates 是超过模板套数上限的载荷。
	overflowTemplates := readinessShopDraftPayload{DeliveryTemplates: make([]readinessShopDraftTemplate, 0, maxReadinessDraftTemplates+3)}
	// index 是当前填充的模板序号。
	for index := 0; index < maxReadinessDraftTemplates+3; index++ {
		overflowTemplates.DeliveryTemplates = append(overflowTemplates.DeliveryTemplates, readinessShopDraftTemplate{
			Name: fmt.Sprintf("模板%d", index), Messages: []string{"唯一一条消息"},
		})
	}
	// templateLimited、templateErr 保存套数上限归一结果与失败原因。
	templateLimited, templateErr := normalizeReadinessShopDraft(overflowTemplates)
	if templateErr != nil || len(templateLimited.DeliveryTemplates) != maxReadinessDraftTemplates {
		t.Fatalf("模板必须收敛到 %d 套，got %d err=%v", maxReadinessDraftTemplates, len(templateLimited.DeliveryTemplates), templateErr)
	}

	// emptyPayload 是四类建议全空的载荷；全空必须被拒绝而不是返回空建议。
	emptyPayload := readinessShopDraftPayload{
		Keywords:          []readinessShopDraftKeyword{{Keyword: "  ", Reply: "  "}},
		DeliveryTemplates: []readinessShopDraftTemplate{{Name: "  ", Messages: []string{"  "}}},
		DefaultReply:      "   ",
		ShopRules:         "   ",
	}
	// emptySuggestion、emptyErr 保存全空载荷的归一结果与失败原因。
	emptySuggestion, emptyErr := normalizeReadinessShopDraft(emptyPayload)
	if emptyErr == nil || emptyErr.Error() != "AI 未给出可用的店铺话术建议" {
		t.Fatalf("全空必须落固定文案错误，got suggestion=%+v err=%v", emptySuggestion, emptyErr)
	}
	if len(emptySuggestion.Keywords) != 0 || len(emptySuggestion.DeliveryTemplates) != 0 ||
		emptySuggestion.DefaultReply != "" || emptySuggestion.ShopRules != "" {
		t.Fatalf("拒绝时不得返回任何建议: %+v", emptySuggestion)
	}
}

// TestNormalizeReadinessDraftTemplate 验证单套发货模板建议的名称、消息与变量语法校验。
func TestNormalizeReadinessDraftTemplate(t *testing.T) {
	// templateCase 描述一种模板建议及其期望。
	type templateCase struct {
		// name 是子测试名称。
		name string
		// template 是模型给出的模板建议。
		template readinessShopDraftTemplate
		// wantErr 是期望错误中出现的片段；空串表示必须成功。
		wantErr string
		// wantMessages 是期望保留的消息条数；仅成功时校验。
		wantMessages int
	}
	// longName 是超过模板名称上限的文本。
	longName := strings.Repeat("名", maxReadinessDraftTemplateNameRunes+10)
	// overflowMessages 是超过消息条数上限的消息切片。
	overflowMessages := make([]string, 0, maxReadinessDraftTemplateMessages+5)
	// index 是当前填充的消息序号。
	for index := 0; index < maxReadinessDraftTemplateMessages+5; index++ {
		overflowMessages = append(overflowMessages, fmt.Sprintf("第%d条消息", index))
	}
	// cases 覆盖名称空白、消息全空白、非法变量、未闭合变量、合法图片令牌、合法内置变量、名称裁剪与条数上限八种情形。
	cases := []templateCase{
		{name: "名称空白", template: readinessShopDraftTemplate{Name: "   ", Messages: []string{"消息"}}, wantErr: "发货模板名称不能为空"},
		{name: "消息全空白", template: readinessShopDraftTemplate{Name: "模板", Messages: []string{"   ", ""}}, wantErr: "发货模板至少需要一条消息"},
		{name: "非法变量", template: readinessShopDraftTemplate{Name: "模板", Messages: []string{"{{unknown_var}}"}}, wantErr: "包含非法变量"},
		{name: "未闭合变量", template: readinessShopDraftTemplate{Name: "模板", Messages: []string{"{{buyer_nickname"}}, wantErr: "包含未闭合变量"},
		{name: "合法图片令牌", template: readinessShopDraftTemplate{Name: "模板", Messages: []string{"{{library_image:12}}"}}, wantMessages: 1},
		{name: "合法内置变量", template: readinessShopDraftTemplate{Name: "模板", Messages: []string{"订单 {{order_id}} 已确认"}}, wantMessages: 1},
		{name: "名称裁剪", template: readinessShopDraftTemplate{Name: longName, Messages: []string{"消息"}}, wantMessages: 1},
		{name: "消息条数上限", template: readinessShopDraftTemplate{Name: "模板", Messages: overflowMessages}, wantMessages: maxReadinessDraftTemplateMessages},
	}
	// current 是当前遍历的模板建议。
	for _, current := range cases {
		// current 保存当前子测试独占的用例副本。
		current := current
		t.Run(current.name, func(t *testing.T) {
			// normalized、normalizeErr 保存归一结果与失败原因。
			normalized, normalizeErr := normalizeReadinessDraftTemplate(current.template)
			if current.wantErr != "" {
				if normalizeErr == nil || !strings.Contains(normalizeErr.Error(), current.wantErr) {
					t.Fatalf("必须返回含 %q 的错误，got normalized=%+v err=%v", current.wantErr, normalized, normalizeErr)
				}
				if normalized.Name != "" || len(normalized.Messages) != 0 {
					t.Fatalf("拒绝时不得返回任何模板内容: %+v", normalized)
				}
				return
			}
			if normalizeErr != nil {
				t.Fatalf("合法模板必须通过校验: %v", normalizeErr)
			}
			if len(normalized.Messages) != current.wantMessages {
				t.Fatalf("消息条数不符，want %d got %d", current.wantMessages, len(normalized.Messages))
			}
			if len([]rune(normalized.Name)) > maxReadinessDraftTemplateNameRunes {
				t.Fatalf("模板名称必须裁剪到 %d 字符，got %d", maxReadinessDraftTemplateNameRunes, len([]rune(normalized.Name)))
			}
		})
	}
}

// TestReadinessAIConfigReaderReturnsConfiguredValues 验证配置齐全时返回裁剪后的三项连接参数，
// 且密钥读取按店铺话术草拟用途留下不含秘密值的审计。
func TestReadinessAIConfigReaderReturnsConfiguredValues(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起草拟的用户主键，密钥必须按该身份留审计。
	userID := seedResaleAdapterUser(t, store, "readiness-draft-ai-config")
	// repository 是写入管理员设置用的设置适配器。
	repository := NewSettingsRepository(store)
	// urlErr 保存写入端点地址的失败原因；地址故意带首尾空白，验证适配器裁剪后再交给草拟适配器。
	if urlErr := repository.SetSystem(ctx, "ai_api_url", "  https://ai.example.test/v1  "); urlErr != nil {
		t.Fatalf("写入 AI API 地址失败: %v", urlErr)
	}
	// modelErr 保存写入模型名称的失败原因；模型名同样带首尾空白。
	if modelErr := repository.SetSystem(ctx, "ai_model", "  qwen-draft  "); modelErr != nil {
		t.Fatalf("写入 AI 模型名称失败: %v", modelErr)
	}
	// keyErr 保存写入密钥的失败原因；密钥按敏感设置存储，只有受控读取能拿到明文。
	if keyErr := repository.SetSystem(ctx, "ai_api_key", readinessDrafterTestSecret); keyErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
	}
	// reader 是待测配置读取适配器。
	reader := NewReadinessAIConfigReader(repository)

	// baseURL、apiKey、model、readErr 保存连接配置与失败原因。
	baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
	if readErr != nil {
		t.Fatalf("AIConfig: %v", readErr)
	}
	if baseURL != "https://ai.example.test/v1" || model != "qwen-draft" {
		t.Fatalf("地址与模型名必须裁剪首尾空白: baseURL=%q model=%q", baseURL, model)
	}
	if apiKey != readinessDrafterTestSecret {
		t.Fatalf("密钥必须按原值交给草拟适配器构造请求头")
	}
	// records、listErr 保存该用户的敏感访问审计记录与查询错误。
	records, listErr := store.SecurityAudit.ListByUser(ctx, userID, 10)
	if listErr != nil {
		t.Fatalf("读取访问审计失败: %v", listErr)
	}
	if len(records) != 1 {
		t.Fatalf("一次受控读取必须只留一条审计，got %d", len(records))
	}
	// audit 是本次密钥读取留下的审计记录。
	audit := records[0]
	if audit.Action != readinessDraftAIAuditAction || audit.Resource != readinessDraftAIAuditResource ||
		len(audit.Keys) != 1 || audit.Keys[0] != "ai_api_key" {
		t.Fatalf("审计上下文必须标识店铺话术草拟用途: %+v", audit)
	}
	// rawKeys 是审计表中保存的键名原始 JSON，用来确认密钥值没有落进审计存储。
	var rawKeys string
	// scanErr 保存读取审计键名 JSON 的失败原因。
	if scanErr := store.DB.QueryRowContext(ctx, `SELECT keys_json FROM security_audit_logs WHERE id=?`, audit.ID).Scan(&rawKeys); scanErr != nil {
		t.Fatalf("读取审计键名失败: %v", scanErr)
	}
	if strings.Contains(rawKeys, readinessDrafterTestSecret) {
		t.Fatalf("审计记录不得包含密钥值")
	}
}

// TestReadinessAIConfigReaderReturnsEmptyForUnconfigured 验证未配置时三项参数都返回空串，且密钥读取仍要留用途审计。
func TestReadinessAIConfigReaderReturnsEmptyForUnconfigured(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起草拟的用户主键。
	userID := seedResaleAdapterUser(t, store, "readiness-draft-ai-unconfigured")
	// deleteErr 保存清除默认 AI 设置行的失败原因；清空后三项配置都必须表现为「未配置」。
	if _, deleteErr := store.DB.ExecContext(ctx, `DELETE FROM system_settings WHERE key IN ('ai_api_url','ai_model','ai_api_key')`); deleteErr != nil {
		t.Fatalf("清除默认 AI 设置失败: %v", deleteErr)
	}
	// reader 是待测配置读取适配器。
	reader := NewReadinessAIConfigReader(NewSettingsRepository(store))

	// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
	baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
	if readErr != nil {
		t.Fatalf("未配置不应报错，由草拟适配器给出提示: %v", readErr)
	}
	if baseURL != "" || apiKey != "" || model != "" {
		t.Fatalf("未配置时三项参数都必须为空串: baseURL=%q model=%q keyPresent=%t", baseURL, model, apiKey != "")
	}
	// records、listErr 保存该用户的敏感访问审计记录与查询错误。
	records, listErr := store.SecurityAudit.ListByUser(ctx, userID, 10)
	if listErr != nil {
		t.Fatalf("读取访问审计失败: %v", listErr)
	}
	if len(records) != 1 || records[0].Resource != readinessDraftAIAuditResource {
		t.Fatalf("读取密钥无论是否配置都必须留用途审计: %+v", records)
	}
}

// TestReadinessAIConfigReaderRejectsInvalidUser 验证无效用户身份一律拒绝，既不回退其他用户配置也不留审计。
func TestReadinessAIConfigReaderRejectsInvalidUser(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// reader 是待测配置读取适配器。
	reader := NewReadinessAIConfigReader(NewSettingsRepository(store))
	// userIDs 是必须被拒绝的非法用户身份，覆盖零值与负数。
	userIDs := []int64{0, -1}

	// userID 是当前待验证的非法用户身份。
	for _, userID := range userIDs {
		// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
		baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
		if readErr == nil || readErr.Error() != "读取 AI 配置需要有效的用户身份" {
			t.Fatalf("非法用户身份必须拒绝: userID=%d got baseURL=%q model=%q keyPresent=%t err=%v", userID, baseURL, model, apiKey != "", readErr)
		}
		if baseURL != "" || apiKey != "" || model != "" {
			t.Fatalf("拒绝时不得返回任何配置: userID=%d", userID)
		}
	}
	// auditCount 保存审计表中的记录总数，用来确认非法身份没有留下任何秘密访问痕迹。
	var auditCount int
	// countErr 保存统计审计记录数的失败原因。
	if countErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_audit_logs`).Scan(&auditCount); countErr != nil {
		t.Fatalf("统计审计记录失败: %v", countErr)
	}
	if auditCount != 0 {
		t.Fatalf("非法身份不得留下审计记录，got %d", auditCount)
	}
}

// TestReadinessAIConfigReaderRejectsUninitialized 验证空指针、缺失设置仓储与未装配数据库都拒绝，不触碰数据库。
func TestReadinessAIConfigReaderRejectsUninitialized(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// nilReader 是未构造的适配器，方法必须在空指针上安全拒绝。
	var nilReader *ReadinessAIConfigReader
	// cases 是「名称、读取器实例、期望拒绝文案」组合，覆盖四种未装配状态。
	//
	// 前两种由读取器自己的装配校验拒绝；后两种的读取器已完整装配，拒绝发生在设置仓储内部：
	// 读取器只校验自己的 settings 字段，与 ResaleAIConfigReader / ResaleAIDraftConfigReader 约定一致，
	// 仓储层未装配由仓储层自己的校验拒绝。两种路径都必须在触碰数据库之前返回，且不返回任何配置。
	cases := []struct {
		// name 是子测试名称。
		name string
		// reader 是待测读取器实例。
		reader *ReadinessAIConfigReader
		// wantErr 是该状态必须逐字返回的拒绝文案。
		wantErr string
	}{
		{name: "空指针适配器", reader: nilReader, wantErr: "店铺话术草拟 AI 配置读取适配器未初始化"},
		{name: "缺少设置仓储", reader: NewReadinessAIConfigReader(nil), wantErr: "店铺话术草拟 AI 配置读取适配器未初始化"},
		{name: "缺少数据库入口", reader: NewReadinessAIConfigReader(NewSettingsRepository(nil)), wantErr: "读取 AI API 地址失败: 设置数据库适配器未初始化"},
		{name: "数据库入口未装配", reader: NewReadinessAIConfigReader(NewSettingsRepository(&db.Store{})), wantErr: "读取 AI API 地址失败: 设置数据库适配器未初始化"},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
			baseURL, apiKey, model, readErr := testCase.reader.AIConfig(ctx, 1)
			if readErr == nil || readErr.Error() != testCase.wantErr {
				t.Fatalf("未装配必须拒绝，got baseURL=%q model=%q keyPresent=%t err=%v want=%q", baseURL, model, apiKey != "", readErr, testCase.wantErr)
			}
			if baseURL != "" || apiKey != "" || model != "" {
				t.Fatalf("拒绝时不得返回任何配置")
			}
		})
	}
}

// TestReadinessAIConfigReaderPropagatesPlainSettingFailure 验证地址或模型读取失败时立即返回错误，且不读取密钥、不留审计。
func TestReadinessAIConfigReaderPropagatesPlainSettingFailure(t *testing.T) {
	// failureCase 描述一种普通设置读取失败的形状。
	type failureCase struct {
		// name 是子测试名称。
		name string
		// username 是本次子测试创建的用户名。
		username string
		// values 是重建设置表后写入的行；nil 值会让该键读取在扫描阶段确定性失败。
		values map[string]*string
		// wantErr 是期望错误中出现的片段。
		wantErr string
	}
	// cases 覆盖地址读取失败与模型读取失败两种形状。
	cases := []failureCase{
		{
			name: "地址读取失败", username: "readiness-draft-ai-address-failure",
			values:  map[string]*string{"ai_api_url": nil, "ai_model": resaleAISettingText("qwen-draft")},
			wantErr: "读取 AI API 地址失败",
		},
		{
			name: "模型读取失败", username: "readiness-draft-ai-model-failure",
			values:  map[string]*string{"ai_api_url": resaleAISettingText("https://ai.example.test/v1"), "ai_model": nil},
			wantErr: "读取 AI 模型名称失败",
		},
	}
	// current 是当前遍历的读取失败形状。
	for _, current := range cases {
		// current 保存当前子测试独占的用例副本。
		current := current
		t.Run(current.name, func(t *testing.T) {
			// store、cleanup 是测试数据库及其关闭函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// userID 是发起草拟的用户主键。
			userID := seedResaleAdapterUser(t, store, current.username)
			// 把目标行写成空值，使对应普通设置读取在扫描阶段确定性失败。
			seedResaleAISettingsShape(t, store, current.values)
			// reader 是待测配置读取适配器。
			reader := NewReadinessAIConfigReader(NewSettingsRepository(store))

			// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
			baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
			if readErr == nil || !strings.Contains(readErr.Error(), current.wantErr) {
				t.Fatalf("读取失败必须明确返回，got baseURL=%q model=%q keyPresent=%t err=%v", baseURL, model, apiKey != "", readErr)
			}
			if baseURL != "" || apiKey != "" || model != "" {
				t.Fatalf("失败时不得返回任何配置")
			}
			// auditCount 保存审计表中的记录总数；普通设置读取失败时不得触碰密钥。
			var auditCount int
			// countErr 保存统计审计记录数的失败原因。
			if countErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_audit_logs`).Scan(&auditCount); countErr != nil {
				t.Fatalf("统计审计记录失败: %v", countErr)
			}
			if auditCount != 0 {
				t.Fatalf("普通设置读取失败时不得读取密钥，got 审计 %d 条", auditCount)
			}
		})
	}
}

// TestReadinessAIConfigReaderPropagatesSecretFailureWithoutLeaking 验证密钥读取失败时错误已包装但不含任何密文片段，且失败前审计已经写入。
func TestReadinessAIConfigReaderPropagatesSecretFailureWithoutLeaking(t *testing.T) {
	// 清空数据密钥，使伪造密文在解密阶段确定性失败。
	t.Setenv("XIANYU_DATA_KEY", "")
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起草拟的用户主键。
	userID := seedResaleAdapterUser(t, store, "readiness-draft-ai-secret-failure")
	// ciphertextErr 保存把密钥行改成伪造密文的失败原因。
	if _, ciphertextErr := store.DB.ExecContext(ctx, `UPDATE system_settings SET value=? WHERE key='ai_api_key'`, readinessDrafterTestCiphertext); ciphertextErr != nil {
		t.Fatalf("写入伪造密文失败: %v", ciphertextErr)
	}
	// reader 是待测配置读取适配器。
	reader := NewReadinessAIConfigReader(NewSettingsRepository(store))

	// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
	baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
	if readErr == nil || !strings.Contains(readErr.Error(), "读取 AI API 密钥失败") {
		t.Fatalf("密钥读取失败必须明确返回，got baseURL=%q model=%q keyPresent=%t err=%v", baseURL, model, apiKey != "", readErr)
	}
	if strings.Contains(readErr.Error(), readinessDrafterTestCiphertext) || strings.Contains(readErr.Error(), "enc:v1:") {
		t.Fatalf("错误信息不得包含密钥密文: %v", readErr)
	}
	if baseURL != "" || apiKey != "" || model != "" {
		t.Fatalf("失败时不得返回任何配置")
	}
	// records、listErr 保存该用户的敏感访问审计记录与查询错误；读取失败前审计必须已经落盘。
	records, listErr := store.SecurityAudit.ListByUser(ctx, userID, 10)
	if listErr != nil {
		t.Fatalf("读取访问审计失败: %v", listErr)
	}
	if len(records) != 1 || records[0].Resource != readinessDraftAIAuditResource {
		t.Fatalf("密钥读取失败前必须已经留下用途审计: %+v", records)
	}
}

// TestReadinessAIConfigReaderRejectsMissingAudit 验证审计存储不可用时拒绝读取密钥，避免出现未留痕的秘密访问。
func TestReadinessAIConfigReaderRejectsMissingAudit(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起草拟的用户主键。
	userID := seedResaleAdapterUser(t, store, "readiness-draft-ai-audit-missing")
	// keyErr 保存写入密钥的失败原因；密钥存在才能证明拒绝原因来自审计缺失而不是未配置。
	if keyErr := NewSettingsRepository(store).SetSystem(ctx, "ai_api_key", readinessDrafterTestSecret); keyErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
	}
	// 把审计存储换成没有数据库连接的实例，模拟审计写入失败。
	store.SecurityAudit = &db.SecurityAuditLogs{}
	// reader 是待测配置读取适配器。
	reader := NewReadinessAIConfigReader(NewSettingsRepository(store))

	// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
	baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
	if readErr == nil || !strings.Contains(readErr.Error(), "读取 AI API 密钥失败") {
		t.Fatalf("审计不可用时必须拒绝读取密钥，got baseURL=%q model=%q keyPresent=%t err=%v", baseURL, model, apiKey != "", readErr)
	}
	if baseURL != "" || apiKey != "" || model != "" {
		t.Fatalf("拒绝时不得返回任何配置")
	}
	if strings.Contains(readErr.Error(), readinessDrafterTestSecret) {
		t.Fatalf("错误信息不得包含密钥值: %v", readErr)
	}
}

// 编译期确认本文件引用的应用层建议模型仍是草拟端口的返回形状，避免模型改名后测试静默失配。
var _ = readinessapp.DraftSuggestion{}
