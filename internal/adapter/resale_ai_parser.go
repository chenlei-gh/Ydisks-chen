package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/netguard"
)

const (
	// MaxResaleAIResponseBytes 是选品解析允许读取的最大响应体（1 MiB），避免管理员配置的端点耗尽内存。
	MaxResaleAIResponseBytes = 1 << 20
	// ResaleAIParserMaxTokens 限制单次解析生成的 token 上限；结构化字段很短，超出即说明模型在复述原文。
	ResaleAIParserMaxTokens = 800
	// ResaleAIParserMaxInputRunes 限制送入模型的原文长度，防止超长粘贴放大费用；被截断时必须提示人工核对后半段。
	ResaleAIParserMaxInputRunes = 6000
	// ResaleAIParserTimeout 是单次解析的端到端超时；使用者录入候选时同步等待，不能无限挂起。
	ResaleAIParserTimeout = 30 * time.Second

	// maxResaleShortFieldRunes 是类目、品牌、型号与商品 ID 的字符上限，与采购台账列宽保持一致。
	maxResaleShortFieldRunes = 128
	// maxResaleDetailRunes 是成色摘录与配件清单的字符上限，与采购台账备注列宽保持一致。
	maxResaleDetailRunes = 2000
	// maxResaleURLRunes 是商品链接的字符上限，与采购台账链接列宽保持一致。
	maxResaleURLRunes = 1024
	// maxResaleNotes 是待人工核对提示的条数上限，避免模型把提示当成正文倾倒。
	maxResaleNotes = 20
	// maxResaleHintRunes 是单条待人工核对提示的字符上限。
	maxResaleHintRunes = 200
	// maxResalePriceCents 是可接受的单件价格上限（一亿元），超过视为模型幻觉而不是真实报价。
	maxResalePriceCents = int64(10_000_000_000)

	// confidenceHigh 是模型对字段有原文直接依据时的置信标记。
	confidenceHigh = "high"
	// confidenceMedium 是模型依据上下文推断时的置信标记。
	confidenceMedium = "medium"
	// confidenceLow 是模型不确定或无法识别时的置信标记；低置信必须人工核对。
	confidenceLow = "low"

	// fieldAskPrice 是要价字段名，用于写入置信标记。
	fieldAskPrice = "askPriceYuan"
	// fieldAskShipping 是运费字段名，用于写入置信标记。
	fieldAskShipping = "askShippingYuan"
)

// resaleAssertionKeywords 是模型提示中不允许出现的主观断言片段。
// 命中即整条丢弃并改写为中性提示，避免把「正品」「成色良好」这类结论展示给使用者；condition 字段是原文摘录，不受此规则约束。
var resaleAssertionKeywords = []string{
	"正品", "假的", "高仿", "假货", "保证真", "支持鉴定",
	"成色良好", "成色极佳", "九九新", "九五新", "全新未拆", "无瑕疵", "无暗病",
}

// resaleParseSystemPrompt 是选品解析的系统提示词。
// 三条边界不可删改：只做结构化提取、不判断真伪、不判断真实成色；不确定必须标 low 并提示人工核对。
const resaleParseSystemPrompt = `你是二手交易选品助手。用户会粘贴一段卖家的商品标题、描述、聊天记录或截图文字（可能很乱）。
你的唯一任务是把文本里的信息提取成结构化字段，只输出一个 JSON 对象，不要输出任何解释、前后缀或代码块标记。

输出字段（全部必须出现，无法识别时用空串、false 或 0）：
- category：商品类目（字符串）
- brand：品牌（字符串）
- model：型号（字符串）
- condition：成色，必须逐字摘录原文措辞（字符串）
- accessories：配件清单（字符串）
- freeShipping：是否包邮（布尔）
- askPriceYuan：卖家要价，单位元（字符串，如 "199"、"199.50"）
- askShippingYuan：卖家收取的运费，单位元（字符串；包邮或未提及填空串）
- sourceItemID：文本中出现的商品 ID（字符串）
- sourceURL：文本中出现的商品链接（字符串）
- confidence：对象，键为上述字段名，值为 "high"、"medium" 或 "low"
- notes：字符串数组，给出待人工核对的提示

硬性边界：
1. 只做结构化提取与算术，不判断商品真伪，不得给出"正品""假的"这类结论。
2. 不判断真实成色，condition 只能摘录原文措辞，不得改写为"成色良好""九九新"等评价。
3. 任何不确定、缺失或需要外部信息才能确认的字段，confidence 必须标为 "low"，并在 notes 里用"待人工核对"的口吻写明原因。
4. 提示只能要求人工核对，不得替代验货，也不得断言卖家描述属实。`

// AIConfigReader 是 AI 连接配置读取端口，由本适配器（消费者）定义并保持最小。
type AIConfigReader interface {
	// AIConfig 返回该用户当前生效的 API 地址、密钥与模型名；密钥只用于请求头，禁止写入日志、错误信息或返回值。
	// userID 是发起解析的用户：AI API Key 属于敏感设置，实现方只能按该用户身份走带访问审计的受控读取，
	// 不得绕过审计直接读明文；userID 无效时必须返回错误而不是回退到其他用户的配置。
	AIConfig(ctx context.Context, userID int64) (baseURL, apiKey, model string, err error)
}

// ResaleAIParser 通过管理员配置的 OpenAI 兼容端点把粘贴文本解析为结构化候选。
// 本适配器只做结构化提取与归一化，不判断真伪、不判断真实成色、不替代验货。
type ResaleAIParser struct {
	// newHTTPClient 允许测试替换端点客户端；生产使用受信任端点策略。
	newHTTPClient func(baseURL string) (*http.Client, error)
	// config 读取 AI 端点、密钥与模型；生产从系统设置读取。
	config AIConfigReader
	// maxTokens 限制单次解析生成的 token 上限。
	maxTokens int
	// maxInputRunes 限制送入模型的原文长度，防止超长输入放大费用。
	maxInputRunes int
	// recorder 追加转卖 AI 用量摘要；nil 表示不记账，解析行为与未接入记账时逐字一致。
	// 记账是纯旁路：写入失败只丢弃该错误，绝不把一次成功的解析翻成错误返回。
	recorder ResaleAIUsageRecorder
	// budgetGate 在模型请求前预留并在请求返回后结算用户预算；nil 表示不受限。
	budgetGate *ResaleAIBudgetGate
}

// resaleAIChatRequest 是发往 OpenAI 兼容 chat completion 端点的请求载荷；不含任何凭证。
type resaleAIChatRequest struct {
	// Model 是管理员配置的模型名称。
	Model string `json:"model"`
	// Messages 是系统提示词与用户原文两条消息。
	Messages []resaleAIChatMessage `json:"messages"`
	// MaxTokens 约束本次解析最多生成的 token。
	MaxTokens int `json:"max_tokens"`
	// Temperature 固定为 0，降低结构化提取的随机性。
	Temperature int `json:"temperature"`
}

// resaleAIChatMessage 是 chat completion 消息数组中的单条消息。
type resaleAIChatMessage struct {
	// Role 是消息角色，取值为 system 或 user。
	Role string `json:"role"`
	// Content 是消息正文；用户消息只包含粘贴原文，不含凭证。
	Content string `json:"content"`
}

// resaleAIChatResponse 是解析需要读取的最小 OpenAI 兼容响应形状。
type resaleAIChatResponse struct {
	// Choices 保存服务端给出的候选完成结果。
	Choices []resaleAIChatChoice `json:"choices"`
	// Usage 保存上游返回的 token 用量；上游未返回时为 nil，此时各 token 计数按 0 记账。
	Usage *resaleAIChatUsage `json:"usage"`
}

// resaleAIChatUsage 是上游 chat completion 响应里的 token 用量块；字段名保持上游原样，不改名。
// 上游未返回 usage 字段时整个指针为 nil，记账侧据此把三项 token 都按 0 处理，不把缺失当成异常。
type resaleAIChatUsage struct {
	// PromptTokens 是本次请求消耗的输入 token 数（单位：token）；上游字段缺失时按 0 记账。
	PromptTokens int `json:"prompt_tokens"`
	// CompletionTokens 是本次请求生成的输出 token 数（单位：token）；上游字段缺失时按 0 记账。
	CompletionTokens int `json:"completion_tokens"`
	// TotalTokens 是输入与输出 token 的合计（单位：token）；上游字段缺失时按 0 记账。
	TotalTokens int `json:"total_tokens"`
}

// resaleAIChatChoice 是候选完成结果，兼容 chat message 与旧式 text 响应。
type resaleAIChatChoice struct {
	// Message 保存 chat completion 的结构化回复。
	Message resaleAIChatMessageContent `json:"message"`
	// Text 保存少数兼容服务仍使用的扁平回复文本。
	Text string `json:"text"`
}

// resaleAIChatMessageContent 保存模型回复正文；正文可能是字符串或内容块数组。
type resaleAIChatMessageContent struct {
	// Content 是模型回复正文，形状不固定，交给提取函数归一。
	Content json.RawMessage `json:"content"`
}

// resaleAICandidatePayload 是模型被要求输出的 JSON 形状；价格按元承载，保留原始字面量避免浮点丢精度。
type resaleAICandidatePayload struct {
	// Category 是类目文本。
	Category string `json:"category"`
	// Brand 是品牌文本。
	Brand string `json:"brand"`
	// Model 是型号文本。
	Model string `json:"model"`
	// Condition 是成色原文摘录。
	Condition string `json:"condition"`
	// Accessories 是配件清单。
	Accessories string `json:"accessories"`
	// FreeShipping 是包邮标记；模型偶尔返回字符串，用原始消息兼容两种形状。
	FreeShipping json.RawMessage `json:"freeShipping"`
	// AskPriceYuan 是卖家要价，单位为元；可能是字符串或数字。
	AskPriceYuan json.RawMessage `json:"askPriceYuan"`
	// AskShippingYuan 是卖家运费，单位为元；可能是字符串或数字。
	AskShippingYuan json.RawMessage `json:"askShippingYuan"`
	// SourceItemID 是文本中出现的商品 ID。
	SourceItemID string `json:"sourceItemID"`
	// SourceURL 是文本中出现的商品链接。
	SourceURL string `json:"sourceURL"`
	// Confidence 是字段名到置信标记的映射。
	Confidence map[string]string `json:"confidence"`
	// Notes 是模型给出的待人工核对提示。
	Notes []string `json:"notes"`
}

// NewResaleAIParser 构造选品解析适配器；config 为 nil 时立即返回错误，避免半构造对象被使用。
// 生产使用 netguard 受信任端点策略：地址由管理员配置并负责，出站仍受统一超时与响应体上限约束。
func NewResaleAIParser(config AIConfigReader) (*ResaleAIParser, error) {
	if config == nil {
		return nil, errors.New("选品解析依赖 AI 配置读取端口不能为空")
	}
	return &ResaleAIParser{
		newHTTPClient: func(baseURL string) (*http.Client, error) {
			return netguard.ConfiguredEndpointHTTPClient(baseURL, ResaleAIParserTimeout)
		},
		config:        config,
		maxTokens:     ResaleAIParserMaxTokens,
		maxInputRunes: ResaleAIParserMaxInputRunes,
	}, nil
}

// NewResaleAIParserWithRecorder 构造带用量记账的选品解析适配器。
// config 与 recorder 任一为 nil 时立即返回错误，避免半构造对象被使用。
// 内部先走 NewResaleAIParser 再装 recorder，保证两条构造路径的默认值完全一致。
func NewResaleAIParserWithRecorder(config AIConfigReader, recorder ResaleAIUsageRecorder) (*ResaleAIParser, error) {
	if recorder == nil {
		return nil, errors.New("选品解析依赖 AI 用量记账端口不能为空")
	}
	// parser、constructErr 保存基础解析器的构造结果与失败原因；失败时原样上抛，不在这里改写错误文本。
	parser, constructErr := NewResaleAIParser(config)
	if constructErr != nil {
		return nil, constructErr
	}
	parser.recorder = recorder
	return parser, nil
}

// Parse 把整段粘贴文本解析为结构化候选；rawText 去除首尾空白后为空时返回应用层 ValidationError。
// userID 是发起解析的用户，只用于按该用户身份受控读取敏感 AI 配置，不参与任何业务判断。
// 未配置地址、密钥或模型时直接失败且不发请求；模型返回无法解析的内容时返回错误，由应用层降级为人工填写。
// 任何错误信息都不包含 API 密钥。
func (p *ResaleAIParser) Parse(ctx context.Context, userID int64, rawText string) (resaleapp.ParsedCandidate, error) {
	if p == nil || p.config == nil || p.newHTTPClient == nil {
		// 未装配不记账：此时既没有使用者归属也没有模型名，记账只会产生一条无法统计的废行。
		return resaleapp.ParsedCandidate{}, errors.New("选品解析适配器未初始化")
	}
	// trimmed 是去除首尾空白后的原文；空白文本不消耗模型额度。
	trimmed := strings.TrimSpace(rawText)
	if trimmed == "" {
		// 空白原文不记账：调用方连配置都没走到，没有模型名也没有任何模型消耗，属于输入校验而不是模型调用。
		return resaleapp.ParsedCandidate{}, &resaleapp.ValidationError{Message: "候选文本不能为空"}
	}
	// baseURL、apiKey、model 保存该用户当前生效的连接配置；apiKey 只用于请求头，不进入任何日志与错误。
	baseURL, apiKey, model, configErr := p.config.AIConfig(ctx, userID)
	if configErr != nil {
		// 零请求配置失败按偏离 19 不写用量账本（空模型名在 adapter 记账入口短路），直接返回配置错误。
		recordResaleAIParseUsage(ctx, p.recorder, userID, "", "", resaleAIChatUsage{}, 0, resaleAIErrorKindConfig)
		return resaleapp.ParsedCandidate{}, fmt.Errorf("读取 AI 配置失败: %w", configErr)
	}
	// normalizedURL 是去掉末尾斜杠的端点地址。
	normalizedURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	// normalizedKey 是去除首尾空白后的密钥。
	normalizedKey := strings.TrimSpace(apiKey)
	// normalizedModel 是去除首尾空白后的模型名称。
	normalizedModel := strings.TrimSpace(model)
	if normalizedKey == "" || normalizedModel == "" {
		// 零请求配置失败按偏离 19 不写用量账本（空模型名在 adapter 记账入口短路），直接返回配置错误。
		recordResaleAIParseUsage(ctx, p.recorder, userID, "", "", resaleAIChatUsage{}, 0, resaleAIErrorKindConfig)
		return resaleapp.ParsedCandidate{}, errors.New("未配置 AI API Key 或模型")
	}
	if normalizedURL == "" {
		// 零请求配置失败按偏离 19 不写用量账本（空模型名在 adapter 记账入口短路），直接返回配置错误。
		recordResaleAIParseUsage(ctx, p.recorder, userID, "", "", resaleAIChatUsage{}, 0, resaleAIErrorKindConfig)
		return resaleapp.ParsedCandidate{}, errors.New("未配置 AI API 地址")
	}
	// settle、budgetErr 分别是本次预算预留的幂等结算闭包与请求前拒绝原因；nil 闸门同样安全放行。
	settle, budgetErr := p.budgetGate.ReserveCall(ctx, userID, resaleBudgetSessionScopeID(ctx), resaleBudgetRequestScopeID())
	if budgetErr != nil {
		return resaleapp.ParsedCandidate{}, budgetErr
	}
	// maxTokens、maxInputRunes 是本次解析生效的生成上限与输入上限。
	maxTokens, maxInputRunes := p.effectiveLimits()
	// start 是本次出站请求的计时起点。计时只包住 requestCompletion 这一段：
	// 账本字段 DurationMS 的语义是「本次请求从发出到收到响应的耗时」，不含本地配置读取与本地解码；
	// 这样零请求的配置失败天然得到 0，也不需要改 requestCompletion 的签名去影响共用同一形状的其它适配器。
	start := time.Now()
	// raw 是受大小上限约束的模型响应正文。
	raw, requestErr := p.requestCompletion(ctx, normalizedURL, normalizedKey, normalizedModel, trimmed, maxTokens, maxInputRunes)
	// durationMS 是本次请求的实测耗时（毫秒）；失败与成功都记同一个实测值，失败时 token 一律按 0 记账。
	durationMS := time.Since(start).Milliseconds()
	// 响应已返回后先结算与账本同口径的请求耗时，再提取正文；预算错误路径不会到达这里。
	if settle != nil {
		settle(durationMS)
	}
	if requestErr != nil {
		// 阶段标签由 requestCompletion 内部的失败点附加，这里只做归类，不改写对外错误文本。
		recordResaleAIParseUsage(ctx, p.recorder, userID, normalizedURL, normalizedModel, resaleAIChatUsage{}, durationMS, resaleAIFailureKind(ctx, requestErr, ""))
		return resaleapp.ParsedCandidate{}, requestErr
	}
	// content、usage、extractErr 保存从响应中提取出的模型正文、上游 token 用量及提取失败原因。
	content, usage, extractErr := extractResaleAIChatContentWithUsage(raw)
	if extractErr != nil {
		// 提取失败说明正文不可用，token 一律按 0 记账，避免把无法归属的用量挂到使用者头上。
		recordResaleAIParseUsage(ctx, p.recorder, userID, normalizedURL, normalizedModel, resaleAIChatUsage{}, durationMS, resaleAIFailureKind(ctx, extractErr, ""))
		return resaleapp.ParsedCandidate{}, extractErr
	}
	// payload、decodeErr 保存解析后的模型 JSON 载荷及解析失败原因。
	payload, decodeErr := decodeResaleAICandidate(content)
	if decodeErr != nil {
		// 模型正文不是结构化字段属于解码失败；上游已返回的 token 用量已消耗，仍按 0 记账以保持失败口径一致。
		recordResaleAIParseUsage(ctx, p.recorder, userID, normalizedURL, normalizedModel, resaleAIChatUsage{}, durationMS, resaleAIErrorKindDecode)
		return resaleapp.ParsedCandidate{}, decodeErr
	}
	// 成功记账：errorKind 传空串即表示成功，token 取自上游用量（上游未返回 usage 时三项均为 0）。
	recordResaleAIParseUsage(ctx, p.recorder, userID, normalizedURL, normalizedModel, usage, durationMS, "")
	return normalizeResaleCandidate(payload, trimmed, maxInputRunes), nil
}

// effectiveLimits 返回本次解析生效的生成上限与输入上限；字段非正时回落到生产默认值，避免零值结构体发出非法请求。
func (p *ResaleAIParser) effectiveLimits() (int, int) {
	// maxTokens、maxInputRunes 先取字段值，再按需回落到默认上限。
	maxTokens, maxInputRunes := p.maxTokens, p.maxInputRunes
	if maxTokens <= 0 {
		maxTokens = ResaleAIParserMaxTokens
	}
	if maxInputRunes <= 0 {
		maxInputRunes = ResaleAIParserMaxInputRunes
	}
	return maxTokens, maxInputRunes
}

// requestCompletion 发送一次 chat completion 请求并返回受限读取后的响应正文；密钥只出现在请求头。
// 返回的错误都带受控阶段标签，供用量记账归类；Error() 文本与引入标签之前逐字一致。
func (p *ResaleAIParser) requestCompletion(ctx context.Context, baseURL, apiKey, model, rawText string, maxTokens, maxInputRunes int) ([]byte, error) {
	// client 是经过地址校验的出站客户端。
	client, clientErr := p.newHTTPClient(baseURL)
	if clientErr != nil {
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, fmt.Errorf("AI API 地址无效: %w", clientErr))
	}
	// input、truncated 保存裁剪到长度上限后的原文与是否发生截断。
	input, truncated := clipResaleRunes(rawText, maxInputRunes)
	// content 是真正发给模型的用户消息。
	content := input
	if truncated {
		content = input + fmt.Sprintf("\n\n（原文过长，以上仅为前 %d 个字符）", maxInputRunes)
	}
	// body、marshalErr 保存 JSON 编码后的请求正文及编码失败原因。
	body, marshalErr := json.Marshal(resaleAIChatRequest{
		Model:       model,
		Messages:    []resaleAIChatMessage{{Role: "system", Content: resaleParseSystemPrompt}, {Role: "user", Content: content}},
		MaxTokens:   maxTokens,
		Temperature: 0,
	})
	if marshalErr != nil {
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, fmt.Errorf("构造解析请求失败: %w", marshalErr))
	}
	// request、requestErr 保存绑定调用方取消信号的 HTTP 请求及其创建错误。
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/chat/completions", bytes.NewReader(body))
	if requestErr != nil {
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, requestErr)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	// 密钥只写入请求头，禁止出现在日志、错误信息与返回值中。
	request.Header.Set("Authorization", "Bearer "+apiKey)
	// response、doErr 保存远端响应及连接、取消或超时错误。
	response, doErr := client.Do(request)
	if doErr != nil {
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, fmt.Errorf("调用 AI 解析失败: %w", doErr))
	}
	defer response.Body.Close()
	// raw 是限制大小后读取的响应正文。
	raw, readErr := readResaleAIResponseBody(response.Body)
	if readErr != nil {
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, readErr)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		// 远端正文不回显给调用方，避免把上游返回的敏感内容带进候选提示。
		return nil, newResaleAIStageError(resaleAIErrorKindHTTPStatus, fmt.Sprintf("AI 解析请求失败: HTTP %d", response.StatusCode))
	}
	return raw, nil
}

// readResaleAIResponseBody 读取并限制远端解析响应大小，超过上限时返回错误而不是截断后继续解析。
func readResaleAIResponseBody(reader io.Reader) ([]byte, error) {
	// raw 是限制大小后读取的响应正文；多读一个字节用于判断是否超限。
	raw, err := io.ReadAll(io.LimitReader(reader, MaxResaleAIResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取 AI 解析响应失败: %w", err)
	}
	if len(raw) > MaxResaleAIResponseBytes {
		return nil, fmt.Errorf("AI 解析响应超过 %d MiB", MaxResaleAIResponseBytes>>20)
	}
	return raw, nil
}

// extractResaleAIChatContent 从 OpenAI 兼容响应中提取模型回复文本，兼容字符串、内容块数组与旧式 text。
// 签名与行为保持不变：用量记账走 extractResaleAIChatContentWithUsage，本函数只做薄封装并丢弃用量。
func extractResaleAIChatContent(raw []byte) (string, error) {
	// content、_、extractErr 分别是模型正文、被丢弃的上游用量与提取失败原因。
	content, _, extractErr := extractResaleAIChatContentWithUsage(raw)
	return content, extractErr
}

// extractResaleAIChatContentWithUsage 在单次解码里同时取回模型正文与上游 token 用量。
// raw 是受大小上限约束的响应正文；返回的正文与 extractResaleAIChatContent 逐字一致，
// 用量在提取失败时返回零值（上游可能根本没给 usage），失败原因带受控阶段标签供记账归类。
func extractResaleAIChatContentWithUsage(raw []byte) (string, resaleAIChatUsage, error) {
	// payload 保存解析后的兼容响应。
	var payload resaleAIChatResponse
	// decodeErr 表示响应正文不是合法 JSON；此时无法判断远端是否真的返回了候选内容。
	decodeErr := json.Unmarshal(raw, &payload)
	if decodeErr != nil {
		return "", resaleAIChatUsage{}, newResaleAIStageError(resaleAIErrorKindDecode, "AI 解析响应不是合法的 JSON")
	}
	// usage 是上游返回的 token 用量；上游未返回 usage 字段时为 nil，按零值记账而不是当成异常。
	var usage resaleAIChatUsage
	if payload.Usage != nil {
		usage = *payload.Usage
	}
	if len(payload.Choices) == 0 {
		return "", resaleAIChatUsage{}, newResaleAIStageError(resaleAIErrorKindEmptyContent, "AI 解析响应没有返回任何候选内容")
	}
	// choice 是首个候选结果；结构化提取只需要一个答案。
	choice := payload.Choices[0]
	// content 是首个候选中可用的正文。
	content := extractResaleAIMessageText(choice.Message.Content)
	if content != "" {
		return content, usage, nil
	}
	if strings.TrimSpace(choice.Text) != "" {
		return strings.TrimSpace(choice.Text), usage, nil
	}
	return "", resaleAIChatUsage{}, newResaleAIStageError(resaleAIErrorKindEmptyContent, "AI 解析响应没有可解析的正文")
}

// extractResaleAIMessageText 从字符串或内容块数组中提取文本；未知形状按空文本处理。
func extractResaleAIMessageText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	// text 保存字符串形状 content 的解析结果。
	var text string
	// stringErr 表示 content 不是纯字符串，需要继续按内容块数组解析。
	if stringErr := json.Unmarshal(raw, &text); stringErr == nil {
		return strings.TrimSpace(text)
	}
	// blocks 保存内容块数组形状，兼容多模态服务中的 text 字段。
	var blocks []struct {
		// Text 是当前内容块可展示的文本字段。
		Text string `json:"text"`
	}
	// blocksErr 表示 content 既不是字符串也不是内容块数组；未知形状按空文本处理。
	blocksErr := json.Unmarshal(raw, &blocks)
	if blocksErr != nil {
		return ""
	}
	// texts 保存所有非空文本块，按原顺序拼接避免丢失分段内容。
	texts := make([]string, 0, len(blocks))
	// block 是当前正在提取文本的内容块。
	for _, block := range blocks {
		// blockText 是当前内容块去除首尾空白后的文本。
		if blockText := strings.TrimSpace(block.Text); blockText != "" {
			texts = append(texts, blockText)
		}
	}
	return strings.Join(texts, "\n")
}

// decodeResaleAICandidate 把模型回复解析为候选载荷。
// 先尝试整段解析；失败时截取第一个「{」到最后一个「}」之间的子串再试，以容忍代码块包裹与前后解释文字。
func decodeResaleAICandidate(content string) (resaleAICandidatePayload, error) {
	// payload 保存最终解析成功的载荷。
	var payload resaleAICandidatePayload
	// unmarshalErr 表示整段正文不是可直接解析的 JSON，需要走子串截取的容错路径。
	unmarshalErr := json.Unmarshal([]byte(content), &payload)
	if unmarshalErr == nil {
		return payload, nil
	}
	// start 是正文中第一个对象起始下标。
	start := strings.Index(content, "{")
	// end 是正文中最后一个对象结束下标。
	end := strings.LastIndex(content, "}")
	if start >= 0 && end > start {
		// objectText 是截取出的候选 JSON 子串。
		objectText := content[start : end+1]
		// retryErr 表示截取出的子串仍不是合法 JSON；此时放弃解析并交由应用层降级为人工填写。
		retryErr := json.Unmarshal([]byte(objectText), &payload)
		if retryErr == nil {
			return payload, nil
		}
	}
	return resaleAICandidatePayload{}, errors.New("AI 返回内容无法解析为结构化字段")
}

// normalizeResaleCandidate 把模型载荷归一为应用层候选：价格转分、置信标记收敛、字段裁剪、提示条数与长度收敛。
// rawText 与 maxInputRunes 只用于判断原文是否被截断送入模型，截断必须留下人工核对提示。
func normalizeResaleCandidate(payload resaleAICandidatePayload, rawText string, maxInputRunes int) resaleapp.ParsedCandidate {
	// notes 保存待人工核对提示，先写模型提示，再补本地确定性提示。
	notes := normalizeResaleNotes(payload.Notes)
	// askPriceCents、askPriceOK 保存要价与是否成功解析为分。
	askPriceCents, askPriceOK := parseResaleYuanToCents(payload.AskPriceYuan)
	// rawShippingCents、askShippingOK 保存模型给出的运费与是否成功解析为分。
	rawShippingCents, askShippingOK := parseResaleYuanToCents(payload.AskShippingYuan)
	// confidence 是字段名到置信标记的映射，非法值统一收敛为 low。
	confidence := normalizeResaleConfidence(payload.Confidence)
	// freeShipping 是归一后的包邮标记；无法识别时保守取 false，不当作包邮。
	freeShipping := normalizeResaleBool(payload.FreeShipping)
	// askShippingCents 是履行「包邮时运费为 0」契约后的运费，单位为分。
	askShippingCents := normalizeResaleFreeShippingFlag(freeShipping, rawShippingCents)
	if !askPriceOK || askPriceCents == 0 {
		confidence[fieldAskPrice] = confidenceLow
		notes = appendResaleNote(notes, "要价为零或无法识别，待人工核对")
	}
	if !askShippingOK && !freeShipping {
		confidence[fieldAskShipping] = confidenceLow
		notes = appendResaleNote(notes, "运费无法识别，待人工核对")
	}
	if resaleInputWillTruncate(rawText, maxInputRunes) {
		notes = appendResaleNote(notes, "原文过长已截断送入模型，待人工核对后半段")
	}
	return resaleapp.ParsedCandidate{
		Category:         clipResaleField(strings.TrimSpace(payload.Category), maxResaleShortFieldRunes),
		Brand:            clipResaleField(strings.TrimSpace(payload.Brand), maxResaleShortFieldRunes),
		Model:            clipResaleField(strings.TrimSpace(payload.Model), maxResaleShortFieldRunes),
		Condition:        clipResaleField(strings.TrimSpace(payload.Condition), maxResaleDetailRunes),
		Accessories:      clipResaleField(strings.TrimSpace(payload.Accessories), maxResaleDetailRunes),
		FreeShipping:     freeShipping,
		AskPriceCents:    askPriceCents,
		AskShippingCents: askShippingCents,
		SourceItemID:     clipResaleField(strings.TrimSpace(payload.SourceItemID), maxResaleShortFieldRunes),
		SourceURL:        clipResaleField(strings.TrimSpace(payload.SourceURL), maxResaleURLRunes),
		Confidence:       confidence,
		Notes:            notes,
	}
}

// parseResaleYuanToCents 把「元」价格解析为「分」，全程整数算术，不使用浮点。
// 允许字符串或数字形状；无法识别时返回 0 与 false，调用方据此把置信标记降为 low。
func parseResaleYuanToCents(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	// text 保存字符串形状的价格文本。
	var text string
	// stringErr 表示价格不是字符串形状，需要按数字形状再试一次。
	if stringErr := json.Unmarshal(raw, &text); stringErr == nil {
		return parseResaleYuanText(text)
	}
	// number 保存数字形状的价格原始字面量，避免浮点转换丢精度。
	var number json.Number
	// numberErr 表示价格既不是字符串也不是数字。
	if numberErr := json.Unmarshal(raw, &number); numberErr != nil {
		return 0, false
	}
	return parseResaleYuanText(number.String())
}

// parseResaleYuanText 把「元」文本解析为「分」；支持纯整数、两位以内小数、¥ 与 ￥ 前缀、千分位逗号与「元」后缀。
// 整数部分或小数部分缺位（形如「.5」「199.」「.」）一律视为畸形输入直接拒绝：按 0 补齐会把「.」静默当成有效报价 0 元。
func parseResaleYuanText(text string) (int64, bool) {
	// cleaned 是去掉货币符号、空格、千分位逗号与「元」后缀后的价格文本。
	cleaned := strings.NewReplacer("¥", "", "￥", "", ",", "", " ", "", "元", "").Replace(strings.TrimSpace(text))
	if cleaned == "" {
		return 0, false
	}
	// dotIndex 是小数点位置；没有小数点时为 -1。
	dotIndex := strings.Index(cleaned, ".")
	// integerPart、fractionPart 分别是拆分出的整数部分与小数部分文本。
	integerPart, fractionPart := cleaned, ""
	if dotIndex >= 0 {
		integerPart, fractionPart = cleaned[:dotIndex], cleaned[dotIndex+1:]
	}
	// 小数点后必须有数字：补零会把「199.」静默变成有效报价 199 元。
	// 整数部分缺位（形如「.5」）由 parseResaleDigits 对空串报错拦下，这里只需守小数侧。
	if dotIndex >= 0 && fractionPart == "" {
		return 0, false
	}
	// wholeYuan 是整数部分的金额，单位为元。
	wholeYuan, wholeErr := parseResaleDigits(integerPart)
	if wholeErr != nil || !resaleFractionFitsCents(fractionPart) {
		return 0, false
	}
	// centsPart 是补齐两位小数后的小数部分金额，单位为分。
	centsPart, centsErr := parseResaleDigits(padResaleFraction(fractionPart))
	if centsErr != nil {
		return 0, false
	}
	// cents 是最终金额，单位为分；超出上限视为模型幻觉直接拒绝。
	cents := wholeYuan*100 + centsPart
	if cents > maxResalePriceCents {
		return 0, false
	}
	return cents, true
}

// parseResaleDigits 把纯数字文本解析为非负整数；空串、含非数字字符或超出上限时返回错误。
// 空串必须报错而不是当成 0：小数点两侧缺位（形如「.5」「199.」「.」）按 0 补齐会把畸形文本静默变成有效报价，
// 让「.」得到 0 元、「.5」得到 5 角；调用方拿不到价格时会把置信标记降为 low 并提示人工核对。
func parseResaleDigits(digits string) (int64, error) {
	if digits == "" {
		return 0, errors.New("价格缺少数字")
	}
	// total 累加已解析的数字。
	var total int64
	// character 是当前遍历的数字字符。
	for _, character := range digits {
		if character < '0' || character > '9' {
			return 0, fmt.Errorf("价格含非数字字符 %q", character)
		}
		total = total*10 + int64(character-'0')
		if total > maxResalePriceCents {
			return 0, errors.New("价格超出可接受上限")
		}
	}
	return total, nil
}

// padResaleFraction 把小数部分截到两位并补齐，使「199.5」与「199.50」都得到 50 分。
func padResaleFraction(fraction string) string {
	// padded 是截断到两位后补齐的小数文本。
	padded := fraction
	if len(padded) > 2 {
		padded = padded[:2]
	}
	for len(padded) < 2 {
		padded += "0"
	}
	return padded
}

// resaleFractionFitsCents 判断小数部分能否无损表示为分：第三位起只能为 0，否则拒绝而不是静默丢精度。
func resaleFractionFitsCents(fraction string) bool {
	if len(fraction) <= 2 {
		return true
	}
	// extra 保存小数第三位起的全部字符。
	extra := fraction[2:]
	// character 是当前遍历的多余数字。
	for _, character := range extra {
		if character != '0' {
			return false
		}
	}
	return true
}

// normalizeResaleBool 把模型给出的布尔或布尔样式字符串归一为 bool；无法识别时为 false（保守，不当作包邮）。
func normalizeResaleBool(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	// value 保存布尔形状的解析结果。
	var value bool
	// boolErr 表示字段不是布尔形状，需要按字符串形状再试一次。
	if boolErr := json.Unmarshal(raw, &value); boolErr == nil {
		return value
	}
	// text 保存字符串形状的解析结果。
	var text string
	// textErr 表示字段既不是布尔也不是字符串。
	if textErr := json.Unmarshal(raw, &text); textErr != nil {
		return false
	}
	// normalized 是去除首尾空白并转小写后的文本。
	normalized := strings.ToLower(strings.TrimSpace(text))
	switch normalized {
	case "true", "yes", "1", "是", "包邮":
		return true
	default:
		return false
	}
}

// normalizeResaleFreeShippingFlag 在包邮为真时把运费强制置 0，履行「包邮或无法识别时运费为 0」的契约。
func normalizeResaleFreeShippingFlag(freeShipping bool, askShippingCents int64) int64 {
	if freeShipping {
		return 0
	}
	return askShippingCents
}

// normalizeResaleConfidence 收敛置信标记：只有 high 与 medium 原样保留，其他一律归为 low。
func normalizeResaleConfidence(raw map[string]string) map[string]string {
	// normalized 保存收敛后的置信标记；空输入返回空 map，避免向应用层传 nil。
	normalized := make(map[string]string, len(raw))
	// field、level 分别是当前遍历的字段名与模型给出的置信标记。
	for field, level := range raw {
		// key 是去除首尾空白后的字段名。
		key := strings.TrimSpace(field)
		if key == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(level)) {
		case confidenceHigh:
			normalized[key] = confidenceHigh
		case confidenceMedium:
			normalized[key] = confidenceMedium
		default:
			normalized[key] = confidenceLow
		}
	}
	return normalized
}

// normalizeResaleNotes 收敛模型提示：丢弃空提示与含主观断言的提示、裁剪单条长度并限制总条数。
// 命中主观断言时改写为一条中性提示，保证使用者看到的永远是需要人工核对的口吻。
func normalizeResaleNotes(raw []string) []string {
	// notes 保存收敛后的提示，容量按上限预留。
	notes := make([]string, 0, maxResaleNotes)
	// droppedAssertion 记录是否丢弃过含主观断言的模型提示。
	droppedAssertion := false
	// note 是当前遍历的模型提示原文。
	for _, note := range raw {
		if len(notes) >= maxResaleNotes {
			break
		}
		// trimmed 是去除首尾空白后的提示。
		trimmed := strings.TrimSpace(note)
		if trimmed == "" {
			continue
		}
		if resaleNoteHasAssertion(trimmed) {
			droppedAssertion = true
			continue
		}
		notes = append(notes, clipResaleField(trimmed, maxResaleHintRunes))
	}
	if droppedAssertion {
		notes = appendResaleNote(notes, "模型提示含主观判断，已忽略，待人工核对")
	}
	return notes
}

// appendResaleNote 在未达条数上限时追加一条本地提示；已满时丢弃，保证总数不超上限。
func appendResaleNote(notes []string, note string) []string {
	if len(notes) >= maxResaleNotes {
		return notes
	}
	return append(notes, clipResaleField(note, maxResaleHintRunes))
}

// resaleNoteHasAssertion 判断提示是否包含不允许出现的主观断言片段。
func resaleNoteHasAssertion(note string) bool {
	// keyword 是当前比对的主观断言片段。
	for _, keyword := range resaleAssertionKeywords {
		if strings.Contains(note, keyword) {
			return true
		}
	}
	return false
}

// resaleInputWillTruncate 判断原文是否会超过送入模型的长度上限。
func resaleInputWillTruncate(rawText string, limit int) bool {
	// _, truncated 保存裁剪判断结果；这里只关心是否发生截断。
	_, truncated := clipResaleRunes(rawText, limit)
	return truncated
}

// clipResaleField 按字符上限裁剪单值字段；调用方只关心收敛后的文本，不需要知道是否被裁剪。
func clipResaleField(value string, limit int) string {
	// clipped 保存裁剪后的文本；truncated 表示是否发生裁剪，字段裁剪不改变契约故不回传。
	clipped, _ := clipResaleRunes(value, limit)
	return clipped
}

// clipResaleRunes 按 Unicode 字符截断文本，返回截断结果与是否发生截断；limit 非正时不截断。
func clipResaleRunes(value string, limit int) (string, bool) {
	if limit <= 0 {
		return value, false
	}
	// runes 是按字符边界切分的文本序列。
	runes := []rune(value)
	if len(runes) <= limit {
		return value, false
	}
	return string(runes[:limit]), true
}

// 编译期确认适配器满足应用层端口。
var _ resaleapp.CandidateParser = (*ResaleAIParser)(nil)
