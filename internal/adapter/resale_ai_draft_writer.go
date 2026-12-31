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

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/netguard"
)

const (
	// ResaleAIDraftWriterMaxTokens 限制单次写稿生成的 token 上限；标题加描述的最坏长度约五千字符，
	// 八百 token 不足以承载完整描述，一千二百 token 能在不放开滥用空间的前提下覆盖合法文案。
	ResaleAIDraftWriterMaxTokens = 1200
	// ResaleAIDraftWriterMaxInputRunes 限制送入模型的采购事实总长度。
	// 各字段在应用层已有独立上限（标题 255、类目 128、成色备注 2000、配件 2000、序列号 128、瑕疵 2000），
	// 合计约六千五百字符；此处取八千作为硬上限，超过即视为输入异常并降级为确定性模板，而不是截断后继续写稿——
	// 截断会让写稿摘录到不完整的瑕疵说明，比不用 AI 更危险。
	ResaleAIDraftWriterMaxInputRunes = 8000
	// ResaleAIDraftWriterTimeout 是单次写稿的端到端超时；草稿生成是使用者同步等待的操作，不能无限挂起。
	ResaleAIDraftWriterTimeout = 30 * time.Second

	// maxResaleDraftTitleRunes 是写稿标题的字符上限，与应用层草稿标题上限一致。
	// 超长不截断而是整体失败：被截断的标题会变成半句话，发布出去比退回确定性模板更糟。
	maxResaleDraftTitleRunes = 255
	// maxResaleDraftDescriptionRunes 是写稿描述的字符上限，与应用层草稿描述上限一致。
	maxResaleDraftDescriptionRunes = 5000
)

// resaleDraftSystemPrompt 是上架写稿的系统提示词。
// 六条硬性边界不可删改：只摘录输入原文、不判断真伪、不判断真实成色、瑕疵如实完整保留、序列号按原文保留、不得补充输入外信息；
// 写稿结果会直接进入待发布草稿，任何被模型「美化」过的措辞都会变成对买家的承诺。
const resaleDraftSystemPrompt = `你是二手交易上架文案助手。用户会给你一份采购与验货的事实清单（买入标题、类目、成色备注原文、配件清单、序列号、瑕疵说明、是否已拆封）。
你的唯一任务是把这些事实整理成上架标题与描述，只输出一个 JSON 对象，不要输出任何解释、前后缀或代码块标记。

输出字段（全部必须出现）：
- title：上架标题（字符串）
- description：上架描述（字符串，可以多行）

硬性边界：
1. 只能摘录输入里出现过的原文措辞，不得改写、不得升级、不得补充输入里没有的信息。
2. 不判断商品真伪，不得给出"正品""假的"这类结论。
3. 不判断真实成色，不得把成色备注改写成"成色良好""九九新"等评价。
4. 瑕疵说明必须如实完整保留，不得淡化、不得省略、不得改用委婉说法。
5. 序列号必须按原文保留，供买家核对与后续售后使用。
6. 输入里没有的事实（如保修、来源、购买渠道）一律不得出现。`

// resaleAIDraftPayload 是模型被要求输出的 JSON 形状。
// 只包含标题与描述两个字段：草稿表没有提示列，任何「待人工核对」提示都无处存放，
// 让模型输出提示只会诱导它把提示混进描述，反而污染上架文案。
type resaleAIDraftPayload struct {
	// Title 是模型给出的上架标题。
	Title string `json:"title"`
	// Description 是模型给出的上架描述。
	Description string `json:"description"`
}

// ResaleAIDraftWriter 通过管理员配置的 OpenAI 兼容端点把采购与验货事实整理成上架标题与描述。
// 本适配器只做原文摘录式整理，不判断真伪、不判断真实成色、不生成主观断言；
// 写稿失败时由应用层降级为确定性模板，因此本适配器的所有错误都属于「可降级」而不是「可展示」。
type ResaleAIDraftWriter struct {
	// newHTTPClient 允许测试替换端点客户端；生产使用受信任端点策略。
	newHTTPClient func(baseURL string) (*http.Client, error)
	// config 读取 AI 端点、密钥与模型；生产从系统设置读取，审计资源名与选品解析区分。
	config AIConfigReader
	// maxTokens 限制单次写稿生成的 token 上限。
	maxTokens int
	// maxInputRunes 限制送入模型的采购事实总长度。
	maxInputRunes int
	// recorder 追加转卖 AI 用量摘要；nil 表示不记账，写稿行为与未接入记账时逐字一致。
	// 记账是纯旁路：写入失败只丢弃该错误，绝不把一次成功的写稿翻成错误返回。
	recorder ResaleAIUsageRecorder
	// budgetGate 在模型请求前预留并在请求返回后结算用户预算；nil 表示不受限。
	budgetGate *ResaleAIBudgetGate
}

// NewResaleAIDraftWriter 构造上架写稿适配器；config 为 nil 时立即返回错误，避免半构造对象被使用。
// 生产使用 netguard 受信任端点策略：地址由管理员配置并负责，出站仍受统一超时与响应体上限约束。
func NewResaleAIDraftWriter(config AIConfigReader) (*ResaleAIDraftWriter, error) {
	if config == nil {
		return nil, errors.New("上架写稿依赖 AI 配置读取端口不能为空")
	}
	return &ResaleAIDraftWriter{
		newHTTPClient: func(baseURL string) (*http.Client, error) {
			return netguard.ConfiguredEndpointHTTPClient(baseURL, ResaleAIDraftWriterTimeout)
		},
		config:        config,
		maxTokens:     ResaleAIDraftWriterMaxTokens,
		maxInputRunes: ResaleAIDraftWriterMaxInputRunes,
	}, nil
}

// NewResaleAIDraftWriterWithRecorder 构造带用量记账的上架写稿适配器。
// config 与 recorder 任一为 nil 时立即返回错误，避免半构造对象被使用。
// 内部先走 NewResaleAIDraftWriter 再装 recorder，保证两条构造路径的默认值完全一致。
func NewResaleAIDraftWriterWithRecorder(config AIConfigReader, recorder ResaleAIUsageRecorder) (*ResaleAIDraftWriter, error) {
	if recorder == nil {
		return nil, errors.New("上架写稿依赖 AI 用量记账端口不能为空")
	}
	// writer、constructErr 保存基础写稿器的构造结果与失败原因；失败时原样上抛，不在这里改写错误文本。
	writer, constructErr := NewResaleAIDraftWriter(config)
	if constructErr != nil {
		return nil, constructErr
	}
	writer.recorder = recorder
	return writer, nil
}

// effectiveLimits 返回本次写稿生效的生成上限与输入上限；字段非正时回落到生产默认值，避免零值结构体发出非法请求。
func (w *ResaleAIDraftWriter) effectiveLimits() (int, int) {
	// maxTokens、maxInputRunes 先取字段值，再按需回落到默认上限。
	maxTokens, maxInputRunes := w.maxTokens, w.maxInputRunes
	if maxTokens <= 0 {
		maxTokens = ResaleAIDraftWriterMaxTokens
	}
	if maxInputRunes <= 0 {
		maxInputRunes = ResaleAIDraftWriterMaxInputRunes
	}
	return maxTokens, maxInputRunes
}

// WriteDraft 为一次上架生成标题与描述。
// userID 是发起写稿的用户，只用于按该用户身份受控读取敏感 AI 配置，不参与任何业务判断。
// 未配置地址、密钥或模型时直接失败且不发请求；模型返回无法解析的内容、超长文案或未落地的主观断言时返回错误，
// 由应用层降级为确定性模板。任何错误信息都不包含 API 密钥，也不包含模型原文。
func (w *ResaleAIDraftWriter) WriteDraft(ctx context.Context, userID int64, input resaleapp.DraftWriteInput) (resaleapp.DraftWriteResult, error) {
	if w == nil || w.config == nil || w.newHTTPClient == nil {
		// 未装配不记账：此时既没有使用者归属也没有模型名，记账只会产生一条无法统计的废行。
		return resaleapp.DraftWriteResult{}, errors.New("上架写稿适配器未初始化")
	}
	// maxTokens、maxInputRunes 是本次写稿生效的生成上限与输入上限。
	maxTokens, maxInputRunes := w.effectiveLimits()
	// userContent、contentErr 保存送入模型的事实清单与构造失败原因。
	userContent, contentErr := buildResaleAIDraftUserContent(input, maxInputRunes)
	if contentErr != nil {
		// 输入超限不记账：它发生在读取 AI 配置之前，没有任何模型名也没有任何模型消耗，属于输入校验而不是模型调用。
		return resaleapp.DraftWriteResult{}, contentErr
	}
	// baseURL、apiKey、model 保存该用户当前生效的连接配置；apiKey 只用于请求头，不进入任何日志与错误。
	baseURL, apiKey, model, configErr := w.config.AIConfig(ctx, userID)
	if configErr != nil {
		// 零请求配置失败按偏离 19 不写用量账本（空模型名在 adapter 记账入口短路），直接返回配置错误。
		recordResaleAIDraftUsage(ctx, w.recorder, userID, "", "", resaleAIChatUsage{}, 0, resaleAIErrorKindConfig)
		return resaleapp.DraftWriteResult{}, fmt.Errorf("读取 AI 配置失败: %w", configErr)
	}
	// normalizedURL 是去掉末尾斜杠的端点地址。
	normalizedURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	// normalizedKey 是去除首尾空白后的密钥。
	normalizedKey := strings.TrimSpace(apiKey)
	// normalizedModel 是去除首尾空白后的模型名称。
	normalizedModel := strings.TrimSpace(model)
	if normalizedKey == "" || normalizedModel == "" {
		// 零请求配置失败按偏离 19 不写用量账本（空模型名在 adapter 记账入口短路），直接返回配置错误。
		recordResaleAIDraftUsage(ctx, w.recorder, userID, "", "", resaleAIChatUsage{}, 0, resaleAIErrorKindConfig)
		return resaleapp.DraftWriteResult{}, errors.New("未配置 AI API Key 或模型")
	}
	if normalizedURL == "" {
		// 零请求配置失败按偏离 19 不写用量账本（空模型名在 adapter 记账入口短路），直接返回配置错误。
		recordResaleAIDraftUsage(ctx, w.recorder, userID, "", "", resaleAIChatUsage{}, 0, resaleAIErrorKindConfig)
		return resaleapp.DraftWriteResult{}, errors.New("未配置 AI API 地址")
	}
	// settle、budgetErr 分别是本次预算预留的幂等结算闭包与请求前拒绝原因；nil 闸门同样安全放行。
	settle, budgetErr := w.budgetGate.ReserveCall(ctx, userID, resaleBudgetSessionScopeID(ctx), resaleBudgetRequestScopeID())
	if budgetErr != nil {
		return resaleapp.DraftWriteResult{}, budgetErr
	}
	// start 是本次出站请求的计时起点。计时只包住 requestCompletion 这一段：
	// 账本字段 DurationMS 的语义是「本次请求从发出到收到响应的耗时」，不含本地配置读取与本地解码；
	// 这样零请求的配置失败天然得到 0，也不需要改 requestCompletion 的签名去影响共用同一形状的其它适配器。
	start := time.Now()
	// raw、requestErr 保存受大小上限约束的模型响应正文与请求失败原因。
	raw, requestErr := w.requestCompletion(ctx, normalizedURL, normalizedKey, normalizedModel, userContent, maxTokens)
	// durationMS 是本次请求的实测耗时（毫秒）；失败与成功都记同一个实测值，失败时 token 一律按 0 记账。
	durationMS := time.Since(start).Milliseconds()
	// 响应已返回后先结算与账本同口径的请求耗时，再提取正文；预算错误路径不会到达这里。
	if settle != nil {
		settle(durationMS)
	}
	if requestErr != nil {
		// 阶段标签由 requestCompletion 内部的失败点附加，这里只做归类，不改写对外错误文本。
		recordResaleAIDraftUsage(ctx, w.recorder, userID, normalizedURL, normalizedModel, resaleAIChatUsage{}, durationMS, resaleAIFailureKind(ctx, requestErr, ""))
		return resaleapp.DraftWriteResult{}, requestErr
	}
	// content、usage、extractErr 保存从响应中提取出的模型正文、上游 token 用量及提取失败原因。
	content, usage, extractErr := extractResaleAIChatContentWithUsage(raw)
	if extractErr != nil {
		// 提取失败说明正文不可用，token 一律按 0 记账，避免把无法归属的用量挂到使用者头上。
		recordResaleAIDraftUsage(ctx, w.recorder, userID, normalizedURL, normalizedModel, resaleAIChatUsage{}, durationMS, resaleAIFailureKind(ctx, extractErr, ""))
		return resaleapp.DraftWriteResult{}, fmt.Errorf("提取写稿回复失败: %w", extractErr)
	}
	// payload、decodeErr 保存解析后的模型 JSON 载荷及解析失败原因。
	payload, decodeErr := decodeResaleAIDraft(content)
	if decodeErr != nil {
		// 模型正文不是上架文案属于解码失败；token 按 0 记账以保持失败口径一致。
		recordResaleAIDraftUsage(ctx, w.recorder, userID, normalizedURL, normalizedModel, resaleAIChatUsage{}, durationMS, resaleAIErrorKindDecode)
		return resaleapp.DraftWriteResult{}, decodeErr
	}
	// result、normalizeErr 保存通过落地校验的写稿结果与校验失败原因。
	result, normalizeErr := normalizeResaleAIDraft(payload, input)
	if normalizeErr != nil {
		// 落地校验拒绝（缺标题、超长、含未落地断言）属于内容不合法，与解码失败区分开以便后续按标签定位。
		recordResaleAIDraftUsage(ctx, w.recorder, userID, normalizedURL, normalizedModel, resaleAIChatUsage{}, durationMS, resaleAIErrorKindInvalidContent)
		return resaleapp.DraftWriteResult{}, normalizeErr
	}
	// 成功记账：errorKind 传空串即表示成功，token 取自上游用量（上游未返回 usage 时三项均为 0）。
	recordResaleAIDraftUsage(ctx, w.recorder, userID, normalizedURL, normalizedModel, usage, durationMS, "")
	return result, nil
}

// requestCompletion 发送一次 chat completion 请求并返回受限读取后的响应正文；密钥只出现在请求头。
// ctx 绑定调用方取消信号，userContent 是已通过长度校验的事实清单，maxTokens 是本次生成上限。
// 返回的错误都带受控阶段标签，供用量记账归类；Error() 文本与引入标签之前逐字一致。
func (w *ResaleAIDraftWriter) requestCompletion(ctx context.Context, baseURL, apiKey, model, userContent string, maxTokens int) ([]byte, error) {
	// client 是经过地址校验的出站客户端。
	client, clientErr := w.newHTTPClient(baseURL)
	if clientErr != nil {
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, fmt.Errorf("AI API 地址无效: %w", clientErr))
	}
	// body、marshalErr 保存 JSON 编码后的请求正文及编码失败原因。
	body, marshalErr := json.Marshal(resaleAIChatRequest{
		Model:       model,
		Messages:    []resaleAIChatMessage{{Role: "system", Content: resaleDraftSystemPrompt}, {Role: "user", Content: userContent}},
		MaxTokens:   maxTokens,
		Temperature: 0,
	})
	if marshalErr != nil {
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, fmt.Errorf("构造写稿请求失败: %w", marshalErr))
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
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, fmt.Errorf("调用 AI 写稿失败: %w", doErr))
	}
	defer response.Body.Close()
	// raw 是限制大小后读取的响应正文。
	raw, readErr := readResaleAIResponseBody(response.Body)
	if readErr != nil {
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, fmt.Errorf("读取 AI 写稿响应失败: %w", readErr))
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		// 远端正文不回显给调用方，避免把上游返回的敏感内容带进草稿生成链路。
		return nil, newResaleAIStageError(resaleAIErrorKindHTTPStatus, fmt.Sprintf("AI 写稿请求失败: HTTP %d", response.StatusCode))
	}
	return raw, nil
}

// buildResaleAIDraftUserContent 把采购与验货事实拼成送入模型的清单文本。
// 清单逐项标注字段含义，让模型只能摘录而无法自行推断；空字段显式写「未提供」而不是省略，
// 省略会让模型以为该事实不存在并据此编造内容。
// 任何文本字段都不含账号凭证；总长度超限时返回错误而不是截断（截断会丢瑕疵说明）。
// input 是写稿端口输入；maxInputRunes 是输入总长度上限；返回值是清单文本与构造失败原因。
func buildResaleAIDraftUserContent(input resaleapp.DraftWriteInput, maxInputRunes int) (string, error) {
	// unboxedText 是拆封状态的事实文本；这是客观事实记录，不属于主观断言。
	unboxedText := "到货时原封未拆"
	if input.Unboxed {
		unboxedText = "到货时已拆封"
	}
	// lines 保存清单的各个段落，按固定顺序拼接。
	lines := []string{
		"买入标题：" + resaleAIDraftFact(input.PurchaseTitle),
		"类目：" + resaleAIDraftFact(input.Category),
		"成色备注原文：" + resaleAIDraftFact(input.ConditionNote),
		"配件清单原文：" + resaleAIDraftFact(input.Accessories),
		"序列号：" + resaleAIDraftFact(input.SerialNo),
		"瑕疵说明原文：" + resaleAIDraftFact(input.FlawNote),
		"拆封状态：" + unboxedText,
	}
	// content 是拼接后的清单文本。
	content := strings.Join(lines, "\n")
	// _, truncated 保存长度判断结果；这里只关心是否超限。
	_, truncated := clipResaleRunes(content, maxInputRunes)
	if truncated {
		return "", fmt.Errorf("采购与验货事实总长度超过 %d 个字符，无法写稿", maxInputRunes)
	}
	return content, nil
}

// resaleAIDraftFact 把一个事实字段归一为清单里的文本：去除首尾空白，空值统一写「未提供」。
// text 是原始事实字段；返回值是可安全拼入清单的文本。
func resaleAIDraftFact(text string) string {
	// trimmed 是去除首尾空白后的字段文本。
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "未提供"
	}
	return trimmed
}

// decodeResaleAIDraft 把模型回复解析为写稿载荷。
// 先尝试整段解析；失败时截取第一个「{」到最后一个「}」之间的子串再试，以容忍代码块包裹与前后解释文字。
func decodeResaleAIDraft(content string) (resaleAIDraftPayload, error) {
	// payload 保存最终解析成功的载荷。
	var payload resaleAIDraftPayload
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
		// objectText 是截取出的写稿 JSON 子串。
		objectText := content[start : end+1]
		// retryErr 表示截取出的子串仍不是合法 JSON；此时放弃解析并交由应用层降级为确定性模板。
		retryErr := json.Unmarshal([]byte(objectText), &payload)
		if retryErr == nil {
			return payload, nil
		}
	}
	return resaleAIDraftPayload{}, errors.New("AI 返回内容无法解析为上架文案")
}

// resaleAIDraftGroundingSources 返回写稿结果中「允许被摘录」的原文来源集合。
// 断言落地校验靠它区分「摘录」与「模型自造」：某个断言片段只要在这些原文里出现过就是合法摘录，
// 没出现过就说明是模型自己生成的，必须整体拒绝。
func resaleAIDraftGroundingSources(input resaleapp.DraftWriteInput) []string {
	return []string{
		input.PurchaseTitle, input.Category, input.ConditionNote,
		input.Accessories, input.SerialNo, input.FlawNote,
	}
}

// resaleDraftHasUngroundedAssertion 判断文案中是否存在未在原文里出现过的主观断言片段。
// 与选品解析的提示过滤不同：写稿的标题与描述本来就该摘录原文，因此不能一见断言词就丢弃，
// 否则采购备注里合法的「九九新」原文会被误杀；这里只拒绝模型凭空生成的断言。
func resaleDraftHasUngroundedAssertion(text string, sources []string) bool {
	// keyword 是当前比对的主观断言片段。
	for _, keyword := range resaleAssertionKeywords {
		if !strings.Contains(text, keyword) {
			continue
		}
		// grounded 表示该断言片段是否在原文里出现过。
		grounded := false
		// source 是当前比对的原文来源。
		for _, source := range sources {
			if strings.Contains(source, keyword) {
				grounded = true
				break
			}
		}
		if !grounded {
			return true
		}
	}
	return false
}

// normalizeResaleAIDraft 校验并归一模型写稿结果：标题必填、长度不得超限、断言必须能在原文里落地。
// 任何一项不满足都返回错误而不是勉强放行：写稿结果会进入待发布草稿，放行有问题的文案等于把模型幻觉挂到商品页上。
// payload 是模型载荷；input 是写稿端口输入，用于断言落地校验；返回值是写稿结果与校验失败原因。
func normalizeResaleAIDraft(payload resaleAIDraftPayload, input resaleapp.DraftWriteInput) (resaleapp.DraftWriteResult, error) {
	// title、description 是去除首尾空白后的标题与描述。
	title, description := strings.TrimSpace(payload.Title), strings.TrimSpace(payload.Description)
	if title == "" {
		return resaleapp.DraftWriteResult{}, errors.New("AI 写稿结果缺少标题")
	}
	// _, titleTruncated 保存标题长度判断结果；这里只关心是否超限。
	_, titleTruncated := clipResaleRunes(title, maxResaleDraftTitleRunes)
	if titleTruncated {
		return resaleapp.DraftWriteResult{}, fmt.Errorf("AI 写稿标题超过 %d 个字符", maxResaleDraftTitleRunes)
	}
	// _, descriptionTruncated 保存描述长度判断结果；这里只关心是否超限。
	_, descriptionTruncated := clipResaleRunes(description, maxResaleDraftDescriptionRunes)
	if descriptionTruncated {
		return resaleapp.DraftWriteResult{}, fmt.Errorf("AI 写稿描述超过 %d 个字符", maxResaleDraftDescriptionRunes)
	}
	// sources 是断言落地校验使用的原文来源集合。
	sources := resaleAIDraftGroundingSources(input)
	if resaleDraftHasUngroundedAssertion(title, sources) {
		return resaleapp.DraftWriteResult{}, errors.New("AI 写稿标题含原文没有的主观断言")
	}
	if resaleDraftHasUngroundedAssertion(description, sources) {
		return resaleapp.DraftWriteResult{}, errors.New("AI 写稿描述含原文没有的主观断言")
	}
	return resaleapp.DraftWriteResult{Title: title, Description: description}, nil
}

// 编译期确认适配器满足应用层端口。
var _ resaleapp.DraftWriter = (*ResaleAIDraftWriter)(nil)
