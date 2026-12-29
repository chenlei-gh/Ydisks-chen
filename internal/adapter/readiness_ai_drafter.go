package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	readinessapp "xianyu-go/internal/application/readiness"
	"xianyu-go/internal/db"
	"xianyu-go/internal/deliverytemplate"
	"xianyu-go/internal/netguard"
)

// 开卖就绪草拟使用的系统设置键名；地址与模型名是普通设置，密钥属于数据库维护的敏感白名单。
const (
	// readinessDraftAIURLSettingKey 是 OpenAI 兼容端点地址的系统设置键。
	readinessDraftAIURLSettingKey = "ai_api_url"
	// readinessDraftAIModelSettingKey 是模型名称的系统设置键。
	readinessDraftAIModelSettingKey = "ai_model"
	// readinessDraftAIKeySettingKey 是 AI API 密钥的系统设置键，属于敏感设置。
	readinessDraftAIKeySettingKey = "ai_api_key"
	// readinessDraftAIAuditAction 是读取密钥时写入审计的动作类型，与既有 AI 用例保持同一语义。
	readinessDraftAIAuditAction = "settings.use"
	// readinessDraftAIAuditResource 是读取密钥时写入审计的资源名。
	// 必须与选品解析、上架写稿的审计资源名区分开：三者共用同一把密钥但用途不同，
	// 审计上必须能分辨「谁在什么时候为哪个用途取用了密钥」，否则事后无法定位泄露面。
	readinessDraftAIAuditResource = "readiness_shop_draft"
)

// 草拟一次调用的生成上限、输入上限与结果上限；改动任何一项都会改变草拟结果的可写入性。
const (
	// ReadinessDraftMaxTokens 限制单次草拟生成的 token 上限；四类建议合计约三千字符，一千六百 token 足以承载。
	ReadinessDraftMaxTokens = 1600
	// ReadinessDraftMaxCategoryRunes 限制送入模型的主营品类长度，防止超长输入放大费用。
	ReadinessDraftMaxCategoryRunes = 128
	// ReadinessDraftTimeout 是单次草拟的端到端超时；草拟是使用者同步等待的操作，不能无限挂起。
	ReadinessDraftTimeout = 45 * time.Second

	// maxReadinessDraftKeywords 是草拟关键词的条数上限，避免模型把建议当成正文倾倒。
	maxReadinessDraftKeywords = 20
	// maxReadinessDraftTemplates 是草拟发货模板的套数上限。
	maxReadinessDraftTemplates = 5
	// maxReadinessDraftTemplateMessages 是单套模板的消息条数上限。
	maxReadinessDraftTemplateMessages = 10
	// maxReadinessDraftKeywordRunes 是单条关键词的字符上限，与关键词表列宽保持一致。
	maxReadinessDraftKeywordRunes = 200
	// maxReadinessDraftReplyRunes 是单条关键词回复的字符上限。
	maxReadinessDraftReplyRunes = 2000
	// maxReadinessDraftDefaultReplyRunes 是草拟默认回复的字符上限。
	maxReadinessDraftDefaultReplyRunes = 2000
	// maxReadinessDraftShopRulesRunes 是草拟店铺规则的字符上限。
	maxReadinessDraftShopRulesRunes = 4000
	// maxReadinessDraftTemplateNameRunes 是草拟模板名称的字符上限。
	maxReadinessDraftTemplateNameRunes = 128
	// maxReadinessDraftTemplateMessageRunes 是草拟模板单条消息的字符上限。
	maxReadinessDraftTemplateMessageRunes = 2000
)

// readinessShopDraftSystemPrompt 是店铺话术草拟的系统提示词。
// 五条硬性边界不可删改：只输出建议、不承诺平台外事实、不编造库存与售后政策、
// 不得包含任何账号凭证或联系方式以外的隐私、发货模板必须能被既有变量语法解析。
// 草拟结果会被人逐条勾选后写入真实店铺配置，任何被模型「编造」出来的承诺都会变成对买家的答复。
const readinessShopDraftSystemPrompt = `你是二手交易店铺话术助手。使用者会给出自己的主营品类，你只输出一个 JSON 对象，不要输出任何解释、前后缀或代码块标记。

输出字段（全部必须出现）：
- keywords：数组，每项是 {"keyword":"触发关键词","reply":"回复内容"}，给出买家最常问的若干条
- default_reply：字符串，买家发来无法归类消息时的默认回复
- delivery_templates：数组，每项是 {"name":"模板名称","messages":["按顺序发送的消息"]}，给出常用发货说明模板
- shop_rules：字符串，店铺的客服规则与回复口径

硬性边界：
1. 只给建议，不得声称已经写入任何配置。
2. 不得编造库存、发货时效、保修政策、平台规则等使用者没有提供的事实；不确定的一律写成中性表述。
3. 不得编造价格、优惠、赠品与联系方式；除「请在订单页沟通」这类中性引导外不要引导站外交易。
4. 不得输出任何账号凭证、Cookie、密钥、密码或买家隐私。
5. 发货模板的每条消息必须是纯文本，不得使用双大括号变量，除非使用者明确要求。`

// readinessShopDraftPayload 是模型被要求输出的 JSON 形状。
// 它只承载四类建议，不含任何既有配置事实：既有默认回复与店铺规则由应用层单独读取后合并。
type readinessShopDraftPayload struct {
	// Keywords 是模型给出的关键词回复建议。
	Keywords []readinessShopDraftKeyword `json:"keywords"`
	// DefaultReply 是模型给出的默认回复建议。
	DefaultReply string `json:"default_reply"`
	// DeliveryTemplates 是模型给出的发货模板建议。
	DeliveryTemplates []readinessShopDraftTemplate `json:"delivery_templates"`
	// ShopRules 是模型给出的店铺规则建议。
	ShopRules string `json:"shop_rules"`
}

// readinessShopDraftKeyword 是模型给出的单条关键词回复建议。
type readinessShopDraftKeyword struct {
	// Keyword 是触发关键词。
	Keyword string `json:"keyword"`
	// Reply 是建议回复内容。
	Reply string `json:"reply"`
}

// readinessShopDraftTemplate 是模型给出的单套发货模板建议。
type readinessShopDraftTemplate struct {
	// Name 是模板名称。
	Name string `json:"name"`
	// Messages 是按顺序发送的消息内容。
	Messages []string `json:"messages"`
}

// ReadinessAIConfigReader 把系统设置适配为店铺话术草拟所需的 AI 连接配置端口。
//
// 与选品解析、上架写稿的配置读取器刻意分成独立类型：连接参数完全共用同一组系统设置，
// 但审计资源名不同；共用一个类型会让「用途」在类型层面不可区分，后续维护容易把审计混成一条。
//
// 敏感边界：密钥只通过带访问审计的受控读取取得，只用于构造请求头；
// 任何日志、错误信息与返回值之外的输出都不包含密钥值。userID 无效时必须拒绝，不得回退到其他用户的配置。
type ReadinessAIConfigReader struct {
	// settings 提供普通设置读取与敏感设置受控读取能力。
	settings *SettingsRepository
}

// NewReadinessAIConfigReader 创建店铺话术草拟的 AI 配置读取适配器。
// settings 缺失时仍会构造成功，由 AIConfig 在入口处拒绝，避免半构造对象被误用。
func NewReadinessAIConfigReader(settings *SettingsRepository) *ReadinessAIConfigReader {
	return &ReadinessAIConfigReader{settings: settings}
}

// AIConfig 返回该用户当前生效的 API 地址、密钥与模型名。
// 返回值依次为端点地址、API 密钥、模型名与失败原因；密钥禁止写入日志、错误信息或任何对外输出。
// ctx 绑定调用方取消信号；userID 是发起草拟的用户，密钥读取要按该用户身份留审计。
func (r *ReadinessAIConfigReader) AIConfig(ctx context.Context, userID int64) (string, string, string, error) {
	// validateErr 保存装配校验的失败原因。
	if validateErr := r.validate(); validateErr != nil {
		return "", "", "", validateErr
	}
	if userID <= 0 {
		return "", "", "", errors.New("读取 AI 配置需要有效的用户身份")
	}
	// baseURL、urlErr 保存端点地址与读取失败原因。
	baseURL, urlErr := r.settings.GetSystem(ctx, readinessDraftAIURLSettingKey)
	if urlErr != nil {
		return "", "", "", fmt.Errorf("读取 AI API 地址失败: %w", urlErr)
	}
	// model、modelErr 保存模型名称与读取失败原因。
	model, modelErr := r.settings.GetSystem(ctx, readinessDraftAIModelSettingKey)
	if modelErr != nil {
		return "", "", "", fmt.Errorf("读取 AI 模型名称失败: %w", modelErr)
	}
	// apiKey、keyErr 保存受控读取到的密钥与失败原因；受控读取只返回审计、白名单与解密错误，不含密钥值。
	apiKey, keyErr := r.settings.ReadSensitiveSystem(ctx, userID, readinessDraftAIKeySettingKey, readinessDraftAIAuditAction, readinessDraftAIAuditResource)
	if keyErr != nil {
		return "", "", "", fmt.Errorf("读取 AI API 密钥失败: %w", keyErr)
	}
	return strings.TrimSpace(baseURL), apiKey, strings.TrimSpace(model), nil
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
func (r *ReadinessAIConfigReader) validate() error {
	if r == nil || r.settings == nil {
		return errors.New("店铺话术草拟 AI 配置读取适配器未初始化")
	}
	return nil
}

// ReadinessShopContentDrafter 通过管理员配置的 OpenAI 兼容端点按主营品类草拟四类店铺话术建议。
// 本适配器只返回建议，绝不写入任何配置；写入必须由使用者逐条勾选后调用既有写入端点完成。
// 所有错误都不回显模型原文与上游报错正文，避免把远端内容带进调用链。
type ReadinessShopContentDrafter struct {
	// newHTTPClient 允许测试替换端点客户端；生产使用受信任端点策略。
	newHTTPClient func(baseURL string) (*http.Client, error)
	// config 读取 AI 端点、密钥与模型；生产从系统设置读取，审计资源名与其它 AI 用例区分。
	config AIConfigReader
	// maxTokens 限制单次草拟生成的 token 上限。
	maxTokens int
	// maxCategoryRunes 限制送入模型的主营品类长度。
	maxCategoryRunes int
}

// NewReadinessShopContentDrafter 构造店铺话术草拟适配器；config 为 nil 时立即返回错误，避免半构造对象被使用。
// 生产使用 netguard 受信任端点策略：地址由管理员配置并负责，出站仍受统一超时与响应体上限约束。
func NewReadinessShopContentDrafter(config AIConfigReader) (*ReadinessShopContentDrafter, error) {
	if config == nil {
		return nil, errors.New("店铺话术草拟依赖 AI 配置读取端口不能为空")
	}
	return &ReadinessShopContentDrafter{
		newHTTPClient: func(baseURL string) (*http.Client, error) {
			return netguard.ConfiguredEndpointHTTPClient(baseURL, ReadinessDraftTimeout)
		},
		config:           config,
		maxTokens:        ReadinessDraftMaxTokens,
		maxCategoryRunes: ReadinessDraftMaxCategoryRunes,
	}, nil
}

// DraftShopContent 按主营品类调用一次模型生成关键词、默认回复、发货模板与店铺规则建议。
// ctx 绑定调用方取消信号；userID 是发起草拟的用户，只用于按该用户身份受控读取敏感 AI 配置；
// category 是使用者输入的主营品类；返回值是归一后的四类建议。
// 未配置地址、密钥或模型时直接失败且不发请求；模型返回无法解析的内容或结果未通过归一校验时返回错误。
func (d *ReadinessShopContentDrafter) DraftShopContent(ctx context.Context, userID int64, category string) (readinessapp.DraftSuggestion, error) {
	if d == nil || d.config == nil || d.newHTTPClient == nil {
		return readinessapp.DraftSuggestion{}, errors.New("店铺话术草拟适配器未初始化")
	}
	// userContent 是送入模型的主营品类文本；超长时直接拒绝而不是截断，截断会让草拟针对错误品类。
	userContent, contentErr := buildReadinessShopDraftUserContent(category, d.effectiveCategoryLimit())
	if contentErr != nil {
		return readinessapp.DraftSuggestion{}, contentErr
	}
	// baseURL、apiKey、model 保存该用户当前生效的连接配置；apiKey 只用于请求头，不进入任何日志与错误。
	baseURL, apiKey, model, configErr := d.config.AIConfig(ctx, userID)
	if configErr != nil {
		return readinessapp.DraftSuggestion{}, errors.New("读取 AI 配置失败，无法草拟店铺话术")
	}
	// normalizedURL 是去掉末尾斜杠的端点地址。
	normalizedURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	// normalizedKey 是去除首尾空白后的密钥。
	normalizedKey := strings.TrimSpace(apiKey)
	// normalizedModel 是去除首尾空白后的模型名称。
	normalizedModel := strings.TrimSpace(model)
	if normalizedKey == "" || normalizedModel == "" {
		return readinessapp.DraftSuggestion{}, errors.New("未配置 AI API Key 或模型，无法草拟店铺话术")
	}
	if normalizedURL == "" {
		return readinessapp.DraftSuggestion{}, errors.New("未配置 AI API 地址，无法草拟店铺话术")
	}
	// raw、requestErr 保存受大小上限约束的模型响应正文与请求失败原因。
	raw, requestErr := d.requestCompletion(ctx, normalizedURL, normalizedKey, normalizedModel, userContent, d.effectiveMaxTokens())
	if requestErr != nil {
		return readinessapp.DraftSuggestion{}, requestErr
	}
	// content、extractErr 保存从响应中提取出的模型正文及提取失败原因。
	content, extractErr := extractResaleAIChatContent(raw)
	if extractErr != nil {
		return readinessapp.DraftSuggestion{}, errors.New("提取店铺话术草拟回复失败")
	}
	// payload、decodeErr 保存解析后的模型 JSON 载荷及解析失败原因。
	payload, decodeErr := decodeReadinessShopDraft(content)
	if decodeErr != nil {
		return readinessapp.DraftSuggestion{}, decodeErr
	}
	return normalizeReadinessShopDraft(payload)
}

// effectiveMaxTokens 返回本次草拟生效的生成上限；字段非正时回落到生产默认值，避免零值结构体发出非法请求。
func (d *ReadinessShopContentDrafter) effectiveMaxTokens() int {
	if d.maxTokens <= 0 {
		return ReadinessDraftMaxTokens
	}
	return d.maxTokens
}

// effectiveCategoryLimit 返回本次草拟生效的主营品类长度上限；字段非正时回落到生产默认值。
func (d *ReadinessShopContentDrafter) effectiveCategoryLimit() int {
	if d.maxCategoryRunes <= 0 {
		return ReadinessDraftMaxCategoryRunes
	}
	return d.maxCategoryRunes
}

// requestCompletion 发送一次 chat completion 请求并返回受限读取后的响应正文；密钥只出现在请求头。
// ctx 绑定调用方取消信号；baseURL、apiKey、model 是已归一的连接参数；userContent 是主营品类文本；
// maxTokens 是本次生成上限；返回值是受大小上限约束的响应正文。
func (d *ReadinessShopContentDrafter) requestCompletion(ctx context.Context, baseURL, apiKey, model, userContent string, maxTokens int) ([]byte, error) {
	// client 是经过地址校验的出站客户端。
	client, clientErr := d.newHTTPClient(baseURL)
	if clientErr != nil {
		return nil, errors.New("AI API 地址无效，无法草拟店铺话术")
	}
	// body、marshalErr 保存 JSON 编码后的请求正文及编码失败原因。
	body, marshalErr := json.Marshal(resaleAIChatRequest{
		Model:       model,
		Messages:    []resaleAIChatMessage{{Role: "system", Content: readinessShopDraftSystemPrompt}, {Role: "user", Content: userContent}},
		MaxTokens:   maxTokens,
		Temperature: 0,
	})
	if marshalErr != nil {
		return nil, errors.New("构造店铺话术草拟请求失败")
	}
	// request、requestErr 保存绑定调用方取消信号的 HTTP 请求及其创建错误。
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/chat/completions", bytes.NewReader(body))
	if requestErr != nil {
		return nil, errors.New("构造店铺话术草拟请求失败")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	// 密钥只写入请求头，禁止出现在日志、错误信息与返回值中。
	request.Header.Set("Authorization", "Bearer "+apiKey)
	// response、doErr 保存远端响应及连接、取消或超时错误。
	response, doErr := client.Do(request)
	if doErr != nil {
		return nil, errors.New("调用 AI 草拟店铺话术失败")
	}
	defer response.Body.Close()
	// raw 是限制大小后读取的响应正文。
	raw, readErr := readResaleAIResponseBody(response.Body)
	if readErr != nil {
		return nil, errors.New("读取 AI 草拟店铺话术响应失败")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		// 远端正文不回显给调用方，避免把上游返回的敏感内容带进草拟链路。
		return nil, fmt.Errorf("AI 草拟店铺话术请求失败: HTTP %d", response.StatusCode)
	}
	return raw, nil
}

// buildReadinessShopDraftUserContent 把主营品类拼成送入模型的文本。
// 品类是使用者输入的自由文本，因此这里显式标注字段含义，让模型只能围绕该品类给建议。
// 超长时返回错误而不是截断：截断后的品类会让草拟结果与使用者实际经营品类不符。
// category 是使用者输入的主营品类；limit 是字符上限；返回值是送入模型的文本与构造失败原因。
func buildReadinessShopDraftUserContent(category string, limit int) (string, error) {
	// trimmed 是去除首尾空白后的主营品类文本。
	trimmed := strings.TrimSpace(category)
	if trimmed == "" {
		return "", errors.New("主营品类不能为空")
	}
	// _, truncated 保存长度判断结果；这里只关心是否超限。
	if _, truncated := clipResaleRunes(trimmed, limit); truncated {
		return "", fmt.Errorf("主营品类超过 %d 个字符，无法草拟店铺话术", limit)
	}
	return "主营品类：" + trimmed, nil
}

// decodeReadinessShopDraft 把模型回复解析为草拟载荷。
// 先尝试整段解析；失败时截取第一个「{」到最后一个「}」之间的子串再试，以容忍代码块包裹与前后解释文字。
// content 是模型回复正文；返回值是解析成功的载荷与解析失败原因。
func decodeReadinessShopDraft(content string) (readinessShopDraftPayload, error) {
	// payload 保存最终解析成功的载荷。
	var payload readinessShopDraftPayload
	// unmarshalErr 表示整段正文不是可直接解析的 JSON，需要走子串截取的容错路径。
	if unmarshalErr := json.Unmarshal([]byte(content), &payload); unmarshalErr == nil {
		return payload, nil
	}
	// start 是正文中第一个对象起始下标。
	start := strings.Index(content, "{")
	// end 是正文中最后一个对象结束下标。
	end := strings.LastIndex(content, "}")
	if start >= 0 && end > start {
		// objectText 是截取出的草拟 JSON 子串。
		objectText := content[start : end+1]
		// retryErr 表示截取出的子串仍不是合法 JSON；此时放弃解析并返回固定文案。
		if retryErr := json.Unmarshal([]byte(objectText), &payload); retryErr == nil {
			return payload, nil
		}
	}
	return readinessShopDraftPayload{}, errors.New("AI 返回内容无法解析为店铺话术建议")
}

// normalizeReadinessShopDraft 校验并归一模型草拟结果：条数与长度受上限约束，
// 丢弃空白条目，模板必须能被既有发货模板变量语法解析。
// 任何无法被既有写入端点接受的条目都在这里丢弃而不是交给前端，避免使用者勾选后写入失败。
// payload 是模型载荷；返回值是归一后的四类建议与校验失败原因。
func normalizeReadinessShopDraft(payload readinessShopDraftPayload) (readinessapp.DraftSuggestion, error) {
	// suggestion 是归一后的草拟建议；四类结果都以空切片初始化，避免序列化为 null。
	suggestion := readinessapp.DraftSuggestion{
		Keywords:          make([]readinessapp.DraftKeyword, 0, len(payload.Keywords)),
		DeliveryTemplates: make([]readinessapp.DraftDeliveryTemplate, 0, len(payload.DeliveryTemplates)),
		DefaultReply:      clipResaleField(strings.TrimSpace(payload.DefaultReply), maxReadinessDraftDefaultReplyRunes),
		ShopRules:         clipResaleField(strings.TrimSpace(payload.ShopRules), maxReadinessDraftShopRulesRunes),
	}
	// keyword 是当前处理的模型关键词建议。
	for _, keyword := range payload.Keywords {
		if len(suggestion.Keywords) >= maxReadinessDraftKeywords {
			break
		}
		// trigger 是裁剪到上限并去除首尾空白后的触发关键词；空白条目会被丢弃而不是原样交给前端。
		trigger := strings.TrimSpace(clipResaleField(keyword.Keyword, maxReadinessDraftKeywordRunes))
		// reply 是裁剪到上限并去除首尾空白后的建议回复内容；它必须与触发关键词同时非空才保留该条建议。
		reply := strings.TrimSpace(clipResaleField(keyword.Reply, maxReadinessDraftReplyRunes))
		if trigger == "" || reply == "" {
			continue
		}
		suggestion.Keywords = append(suggestion.Keywords, readinessapp.DraftKeyword{Keyword: trigger, Reply: reply})
	}
	// template 是当前处理的模型发货模板建议。
	for _, template := range payload.DeliveryTemplates {
		if len(suggestion.DeliveryTemplates) >= maxReadinessDraftTemplates {
			break
		}
		// normalized 是通过名称、消息条数与变量语法校验的模板建议；不合法的模板直接丢弃。
		normalized, templateErr := normalizeReadinessDraftTemplate(template)
		if templateErr != nil {
			continue
		}
		suggestion.DeliveryTemplates = append(suggestion.DeliveryTemplates, normalized)
	}
	if len(suggestion.Keywords) == 0 && suggestion.DefaultReply == "" && len(suggestion.DeliveryTemplates) == 0 && suggestion.ShopRules == "" {
		return readinessapp.DraftSuggestion{}, errors.New("AI 未给出可用的店铺话术建议")
	}
	return suggestion, nil
}

// normalizeReadinessDraftTemplate 校验并归一单套发货模板建议。
// 模板必须能被既有发货模板变量语法解析：不能解析的建议一旦被勾选写入就会直接失败，
// 因此在草拟阶段就丢弃，而不是把写入失败留给使用者。
// template 是模型给出的模板建议；返回值是归一后的模板与校验失败原因。
func normalizeReadinessDraftTemplate(template readinessShopDraftTemplate) (readinessapp.DraftDeliveryTemplate, error) {
	// name 是去除首尾空白并裁剪到上限的模板名称。
	name := strings.TrimSpace(clipResaleField(template.Name, maxReadinessDraftTemplateNameRunes))
	if name == "" {
		return readinessapp.DraftDeliveryTemplate{}, errors.New("发货模板名称不能为空")
	}
	// messages 保存去除首尾空白、裁剪到上限且不超过条数上限的消息内容，保持模型给出的发送顺序。
	messages := make([]string, 0, len(template.Messages))
	// message 是当前处理的模板消息内容。
	for _, message := range template.Messages {
		if len(messages) >= maxReadinessDraftTemplateMessages {
			break
		}
		// trimmed 是去除首尾空白并裁剪到上限后的消息内容。
		trimmed := strings.TrimSpace(clipResaleField(message, maxReadinessDraftTemplateMessageRunes))
		if trimmed == "" {
			continue
		}
		messages = append(messages, trimmed)
	}
	if len(messages) == 0 {
		return readinessapp.DraftDeliveryTemplate{}, errors.New("发货模板至少需要一条消息")
	}
	// _, parseErr 保存既有变量语法的解析结果；解析失败说明该建议无法被写入端点接受。
	if _, parseErr := deliverytemplate.Parse(messages); parseErr != nil {
		return readinessapp.DraftDeliveryTemplate{}, parseErr
	}
	return readinessapp.DraftDeliveryTemplate{Name: name, Messages: messages}, nil
}

// NewReadinessShopContentDrafterFromStore 用数据库设置仓储构造店铺话术草拟适配器。
// 该构造函数供组合根直接调用：审计资源名固定为店铺话术草拟，不与其它 AI 用例混用。
// store 是数据库聚合入口；返回值是草拟适配器与构造失败原因。
func NewReadinessShopContentDrafterFromStore(store *db.Store) (*ReadinessShopContentDrafter, error) {
	if store == nil {
		return nil, errors.New("店铺话术草拟依赖 Store 不能为空")
	}
	return NewReadinessShopContentDrafter(NewReadinessAIConfigReader(NewSettingsRepository(store)))
}

// 编译期确认适配器满足应用层端口与本包配置读取端口。
var (
	_ readinessapp.ShopContentDrafterPort = (*ReadinessShopContentDrafter)(nil)
	_ AIConfigReader                      = (*ReadinessAIConfigReader)(nil)
)
