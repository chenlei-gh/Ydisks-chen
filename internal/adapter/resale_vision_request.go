package adapter

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	libraryapp "xianyu-go/internal/application/library"
	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/netguard"
)

// 视觉链路多模态请求的固定取值。
const (
	// resaleVisionMaxImageBytes 是单张输入图片的字节上限，与图片库单张上传上限（10 MiB）保持一致。
	// 该上限在读取 AI 配置之前校验，超限图片不会触及模型端点。
	resaleVisionMaxImageBytes = libraryapp.MaxImageBytes
	// resaleVisionMaxImages 是单次视觉请求允许的最大图片数量，与图片库单次上传文件数上限（20 张）保持一致。
	resaleVisionMaxImages = libraryapp.MaxUploadFiles
	// resaleVisionImageDetailLow 是发送图片时使用的分辨率档位：低档足以识别型号、面单文字与瑕疵，且能显著降低视觉 token 成本。
	resaleVisionImageDetailLow = "low"
	// resaleVisionTextPartType 是 OpenAI 兼容内容块中文本块的 type 取值。
	resaleVisionTextPartType = "text"
	// resaleVisionImagePartType 是 OpenAI 兼容内容块中图片块的 type 取值。
	resaleVisionImagePartType = "image_url"
	// resaleVisionRoleSystem 是系统提示词消息的角色取值。
	resaleVisionRoleSystem = "system"
	// resaleVisionRoleUser 是使用者输入消息的角色取值。
	resaleVisionRoleUser = "user"
)

// resaleAIUsageRecordFunc 是各解析器把自己固定的任务类型注入公共记账流程的回调签名。
// 参数语义与 recordResaleAIUsageFor 一致：userID 是发起调用的使用者，baseURL 只用于提取主机名，
// model 是实际发出的模型名，usage 是上游 token 用量，durationMS 是实测耗时（毫秒），errorKind 是失败时的受控标签。
type resaleAIUsageRecordFunc func(ctx context.Context, recorder ResaleAIUsageRecorder, userID int64, baseURL, model string, usage resaleAIChatUsage, durationMS int64, errorKind string)

// resaleVisionChatMessage 是多模态 chat completion 消息：Content 为字符串或内容块数组。
// 它刻意与文本版 resaleAIChatMessage 分开定义，避免改写既有文本解析器的消息结构；
// 系统提示词仍以字符串承载，用户消息才使用内容块数组携带文本与图片。
type resaleVisionChatMessage struct {
	// Role 是消息角色，取值为 system 或 user。
	Role string `json:"role"`
	// Content 是消息正文：系统消息是纯字符串，用户消息是内容块数组。
	Content any `json:"content"`
}

// resaleVisionTextPart 是用户消息中的文本内容块。
type resaleVisionTextPart struct {
	// Type 固定为 text，供 OpenAI 兼容端点识别内容块类型。
	Type string `json:"type"`
	// Text 是该项文本内容，例如使用者的文字说明或结构化输出要求。
	Text string `json:"text"`
}

// resaleVisionImagePart 是用户消息中的图片内容块。
type resaleVisionImagePart struct {
	// Type 固定为 image_url，供 OpenAI 兼容端点识别内容块类型。
	Type string `json:"type"`
	// ImageURL 承载图片的 data URL 与分辨率档位。
	ImageURL resaleVisionImageURL `json:"image_url"`
}

// resaleVisionImageURL 是图片内容块的取值对象。
type resaleVisionImageURL struct {
	// URL 是 data URL，形如 data:image/png;base64,...；只存在于请求正文，禁止写入日志或错误信息。
	URL string `json:"url"`
	// Detail 固定为 low，降低图片分辨率以控制视觉 token 成本与识别稳定性。
	Detail string `json:"detail"`
}

// resaleVisionChatRequest 是发往 OpenAI 兼容 chat completion 端点的多模态请求载荷；不含任何凭证。
type resaleVisionChatRequest struct {
	// Model 是管理员配置的视觉或文本模型名称。
	Model string `json:"model"`
	// Messages 是系统提示词与用户多模态消息两条消息。
	Messages []resaleVisionChatMessage `json:"messages"`
	// MaxTokens 约束本次调用最多生成的 token。
	MaxTokens int `json:"max_tokens"`
	// Temperature 固定为 0，降低结构化提取的随机性。
	Temperature int `json:"temperature"`
}

// resaleVisionCallInput 是一次视觉类模型调用共用的已校验输入。
// 它把「系统提示词、文字说明、图片列表与生成上限」打包，便于视觉预填、视觉选品解析与面单 OCR 复用同一请求流程。
type resaleVisionCallInput struct {
	// systemPrompt 是本次调用的中文系统提示词，必须只做提取、不判断真伪与成色。
	systemPrompt string
	// userText 是随图片一起发送的使用者文字说明；纯图场景允许为空串。
	userText string
	// images 是按调用方顺序排列的已校验图片；面单 OCR 与视觉预填必填，视觉选品解析允许为空。
	images []resaleapp.VisionImage
	// maxTokens 是本次调用的生成 token 上限。
	maxTokens int
}

// resaleVisionCallOutcome 保存一次多模态调用已完成请求与正文提取后的结果。
// 各解析器据此继续做结构化解码、落地校验与记账；URL 与模型名只用于记账，不得回显给使用者。
type resaleVisionCallOutcome struct {
	// content 是提取出的模型正文，尚未做 JSON 解码。
	content string
	// usage 是上游返回的 token 用量；上游未返回时为零值。
	usage resaleAIChatUsage
	// normalizedURL 是规范化后的端点地址，只用于提取主机名记账。
	normalizedURL string
	// normalizedModel 是实际发出的模型名，用于记账。
	normalizedModel string
	// durationMS 是本次出站请求的实测耗时（毫秒），供后续解码、校验与成功记账复用。
	durationMS int64
}

// executeResaleVisionCall 执行一次多模态调用：读取视觉配置、发送请求、提取正文与上游用量。
// 配置失败在发请求前返回且不写用量账本；请求失败与正文提取失败按统一样式记账，避免各解析器重复实现同一口径；
// 解码与落地校验失败由调用方继续记账。
// ctx 绑定调用方取消信号；newHTTPClient 是受信任端点客户端工厂；config 读取视觉连接配置；
// recorder 与 recordUsage 决定记账任务类型；userID 是发起调用的使用者；
// errorPrefix 是面向使用者的用途词（如「视觉解析」）；input 是已校验的调用输入；
// budgetGate 在请求前预留预算并返回幂等结算闭包，nil 表示不受限。
func executeResaleVisionCall(
	ctx context.Context,
	newHTTPClient func(string) (*http.Client, error),
	config AIConfigReader,
	recorder ResaleAIUsageRecorder,
	recordUsage resaleAIUsageRecordFunc,
	userID int64,
	errorPrefix string,
	input resaleVisionCallInput,
	budgetGate *ResaleAIBudgetGate,
) (resaleVisionCallOutcome, error) {
	// baseURL、apiKey、model、configErr 保存连接配置与读取失败原因；apiKey 只用于请求头。
	baseURL, apiKey, model, configErr := resolveResaleVisionConnection(ctx, config, recorder, recordUsage, userID)
	if configErr != nil {
		return resaleVisionCallOutcome{}, configErr
	}
	// settle、budgetErr 分别是本次预算预留的幂等结算闭包与请求前拒绝原因；nil 闸门同样安全放行。
	settle, budgetErr := budgetGate.ReserveCall(ctx, userID, resaleBudgetSessionScopeID(ctx), resaleBudgetRequestScopeID())
	if budgetErr != nil {
		return resaleVisionCallOutcome{}, budgetErr
	}
	// start 是本次出站请求的计时起点；只包住请求本身，解码与校验耗时不计入 DurationMS。
	start := time.Now()
	// raw、requestErr 保存受大小上限约束的响应正文与请求失败原因。
	raw, requestErr := requestResaleVisionCompletion(ctx, newHTTPClient, baseURL, apiKey, model, errorPrefix, input)
	// durationMS 是本次请求的实测耗时（毫秒）；失败与成功都记同一个实测值。
	durationMS := time.Since(start).Milliseconds()
	// 响应已返回后先结算与账本同口径的请求耗时，再提取正文；预算错误路径不会到达这里。
	if settle != nil {
		settle(durationMS)
	}
	if requestErr != nil {
		// 阶段标签由请求内部失败点附加，这里只做归类，不改写对外错误文本。
		recordUsage(ctx, recorder, userID, baseURL, model, resaleAIChatUsage{}, durationMS, resaleAIFailureKind(ctx, requestErr, ""))
		return resaleVisionCallOutcome{}, requestErr
	}
	// content、usage、extractErr 保存提取出的模型正文、上游 token 用量及提取失败原因。
	content, usage, extractErr := extractResaleAIChatContentWithUsage(raw)
	if extractErr != nil {
		// 提取失败说明正文不可用，token 一律按 0 记账，避免把无法归属的用量挂到使用者头上。
		recordUsage(ctx, recorder, userID, baseURL, model, resaleAIChatUsage{}, durationMS, resaleAIFailureKind(ctx, extractErr, ""))
		return resaleVisionCallOutcome{}, extractErr
	}
	return resaleVisionCallOutcome{
		content:         content,
		usage:           usage,
		normalizedURL:   baseURL,
		normalizedModel: model,
		durationMS:      durationMS,
	}, nil
}

// buildResaleVisionChatRequest 组装多模态请求载荷；图片依次编码为 data URL 并固定低分辨率档位。
// model 是实际发出的模型名称；input 是已校验的调用输入。
// 返回请求载荷与构造失败原因，失败原因不含图片字节或 base64。
func buildResaleVisionChatRequest(model string, input resaleVisionCallInput) (resaleVisionChatRequest, error) {
	// parts 是用户消息的内容块数组：先放文字说明（非空时），再按顺序放全部图片。
	parts := make([]any, 0, len(input.images)+1)
	// trimmedText 是去除首尾空白后的文字说明；纯图场景为空串，此时省略文本块。
	trimmedText := strings.TrimSpace(input.userText)
	if trimmedText != "" {
		parts = append(parts, resaleVisionTextPart{Type: resaleVisionTextPartType, Text: trimmedText})
	}
	// image 是当前待编码的图片。
	for _, image := range input.images {
		// dataURL、encodeErr 保存当前图片的 data URL 与编码失败原因。
		dataURL, encodeErr := buildResaleVisionDataURL(image)
		if encodeErr != nil {
			return resaleVisionChatRequest{}, encodeErr
		}
		parts = append(parts, resaleVisionImagePart{
			Type:     resaleVisionImagePartType,
			ImageURL: resaleVisionImageURL{URL: dataURL, Detail: resaleVisionImageDetailLow},
		})
	}
	return resaleVisionChatRequest{
		Model: model,
		Messages: []resaleVisionChatMessage{
			{Role: resaleVisionRoleSystem, Content: input.systemPrompt},
			{Role: resaleVisionRoleUser, Content: parts},
		},
		MaxTokens:   input.maxTokens,
		Temperature: 0,
	}, nil
}

// buildResaleVisionDataURL 把已校验的图片字节编码为 data URL。
// image 是应用层已校验过的图片；返回 data URL 与构造失败原因，失败原因不含图片字节或 base64。
func buildResaleVisionDataURL(image resaleapp.VisionImage) (string, error) {
	// mimeType 是去除首尾空白后的 MIME 类型；空值说明调用方没有遵守已校验前置条件。
	mimeType := strings.TrimSpace(image.ContentType)
	if mimeType == "" {
		return "", newResaleAIStageError(resaleAIErrorKindInvalidContent, "图片缺少 MIME 类型")
	}
	if len(image.Data) == 0 {
		return "", newResaleAIStageError(resaleAIErrorKindInvalidContent, "图片内容为空")
	}
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(image.Data), nil
}

// validateResaleVisionImages 在读取 AI 配置之前对入参图片做最小防线校验。
// images 是调用方传入的已校验图片列表；任何一张为空、超单张上限或 MIME 不在白名单内都返回应用层 ValidationError。
// 校验失败发生在配置读取之前，因此不会产生任何记账，也不会发出任何请求。
func validateResaleVisionImages(images []resaleapp.VisionImage) error {
	if len(images) > resaleVisionMaxImages {
		return &resaleapp.ValidationError{Message: fmt.Sprintf("最多只能上传 %d 张图片", resaleVisionMaxImages)}
	}
	// image 是当前校验的图片。
	for _, image := range images {
		if len(image.Data) == 0 {
			return &resaleapp.ValidationError{Message: "图片内容为空"}
		}
		if len(image.Data) > resaleVisionMaxImageBytes {
			return &resaleapp.ValidationError{Message: fmt.Sprintf("单张图片不能超过 %d MiB", resaleVisionMaxImageBytes>>20)}
		}
		// mimeType 是归一为小写后的图片 MIME 类型。
		mimeType := strings.ToLower(strings.TrimSpace(image.ContentType))
		if !isResaleVisionAllowedMime(mimeType) {
			return &resaleapp.ValidationError{Message: "图片类型不受支持，仅支持 PNG、JPEG、GIF 或 WebP"}
		}
	}
	return nil
}

// decodeResaleVisionJSON 把模型回复解析为指定 JSON 结构。
// 先尝试整段解析；失败时截取第一个「{」到最后一个「}」之间的子串再试，以容忍代码块包裹与前后解释文字。
// content 是提取出的模型正文；target 是待填充的载荷指针；返回解码失败原因，不含模型原文。
func decodeResaleVisionJSON(content string, target any) error {
	// unmarshalErr 表示整段正文不是可直接解析的 JSON，需要走子串截取的容错路径。
	unmarshalErr := json.Unmarshal([]byte(content), target)
	if unmarshalErr == nil {
		return nil
	}
	// start 是正文中第一个对象起始下标。
	start := strings.Index(content, "{")
	// end 是正文中最后一个对象结束下标。
	end := strings.LastIndex(content, "}")
	if start >= 0 && end > start {
		// objectText 是截取出的 JSON 子串。
		objectText := content[start : end+1]
		// retryErr 为空表示截取出来的对象子串能成功填充目标载荷，容忍代码块包裹与前后解释文字。
		if retryErr := json.Unmarshal([]byte(objectText), target); retryErr == nil {
			return nil
		}
	}
	return errors.New("AI 返回内容无法解析为结构化字段")
}

// requestResaleVisionCompletion 发送一次多模态 chat completion 请求并返回受限读取后的响应正文。
// 密钥只出现在请求头；返回的错误都带受控阶段标签，供用量记账归类，错误文本不含凭证、base64 或上游正文。
// ctx 绑定调用方取消信号；newHTTPClient 是受信任端点客户端工厂；baseURL、apiKey、model 是连接参数；
// errorPrefix 是面向使用者的用途词（如「视觉解析」）；input 是已校验的调用输入。
func requestResaleVisionCompletion(ctx context.Context, newHTTPClient func(string) (*http.Client, error), baseURL, apiKey, model, errorPrefix string, input resaleVisionCallInput) ([]byte, error) {
	// requestPayload、buildErr 保存组装好的请求载荷与装配失败原因。
	requestPayload, buildErr := buildResaleVisionChatRequest(model, input)
	if buildErr != nil {
		return nil, buildErr
	}
	// body、marshalErr 保存 JSON 编码后的请求正文及编码失败原因。
	body, marshalErr := json.Marshal(requestPayload)
	if marshalErr != nil {
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, fmt.Errorf("构造%s请求失败: %w", errorPrefix, marshalErr))
	}
	// client 是经过地址校验的出站客户端。
	client, clientErr := newHTTPClient(baseURL)
	if clientErr != nil {
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, fmt.Errorf("AI API 地址无效: %w", clientErr))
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
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, fmt.Errorf("调用 AI %s失败: %w", errorPrefix, doErr))
	}
	defer response.Body.Close()
	// raw 是限制大小后读取的响应正文。
	raw, readErr := readResaleAIResponseBody(response.Body)
	if readErr != nil {
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, readErr)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		// 远端正文不回显给调用方，避免把上游返回的敏感内容带进候选提示。
		return nil, newResaleAIStageError(resaleAIErrorKindHTTPStatus, fmt.Sprintf("AI %s请求失败: HTTP %d", errorPrefix, response.StatusCode))
	}
	return raw, nil
}

// resolveResaleVisionConnection 读取并校验视觉类调用所需的连接配置。
// ctx 是调用方上下文；config 是 AI 配置读取端口；recorder 与 recordUsage 接收配置失败的空模型摘要并由记账入口短路；
// userID 是发起调用的用户。返回规范化地址、密钥、模型名与失败原因；错误文本不含密钥。
func resolveResaleVisionConnection(ctx context.Context, config AIConfigReader, recorder ResaleAIUsageRecorder, recordUsage resaleAIUsageRecordFunc, userID int64) (string, string, string, error) {
	// baseURL、apiKey、model 保存该用户当前生效的连接配置；apiKey 只用于请求头，不进入任何日志与错误。
	baseURL, apiKey, model, configErr := config.AIConfig(ctx, userID)
	if configErr != nil {
		// 零请求配置失败按偏离 19 不写用量账本（空模型名在 adapter 记账入口短路），直接返回配置错误。
		recordUsage(ctx, recorder, userID, "", "", resaleAIChatUsage{}, 0, resaleAIErrorKindConfig)
		return "", "", "", fmt.Errorf("读取 AI 配置失败: %w", configErr)
	}
	// normalizedURL 是去掉末尾斜杠的端点地址。
	normalizedURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	// normalizedKey 是去除首尾空白后的密钥。
	normalizedKey := strings.TrimSpace(apiKey)
	// normalizedModel 是去除首尾空白后的模型名称。
	normalizedModel := strings.TrimSpace(model)
	if normalizedKey == "" || normalizedModel == "" {
		// 零请求配置失败按偏离 19 不写用量账本（空模型名在 adapter 记账入口短路），直接返回配置错误。
		recordUsage(ctx, recorder, userID, "", "", resaleAIChatUsage{}, 0, resaleAIErrorKindConfig)
		return "", "", "", errors.New("未配置 AI API Key 或模型")
	}
	if normalizedURL == "" {
		// 零请求配置失败按偏离 19 不写用量账本（空模型名在 adapter 记账入口短路），直接返回配置错误。
		recordUsage(ctx, recorder, userID, "", "", resaleAIChatUsage{}, 0, resaleAIErrorKindConfig)
		return "", "", "", errors.New("未配置 AI API 地址")
	}
	return normalizedURL, normalizedKey, normalizedModel, nil
}

// newResaleVisionHTTPClient 返回生产使用的受信任端点客户端工厂。
// 生产必须经 netguard 校验管理员配置的地址并统一超时；各解析器可在测试中替换自己的字段。
func newResaleVisionHTTPClient(baseURL string) (*http.Client, error) {
	return netguard.ConfiguredEndpointHTTPClient(baseURL, ResaleAIParserTimeout)
}

// 编译期确认视觉链路解析器与面单 OCR 解析器满足应用层各自定义的端口。
var (
	_ resaleapp.VisionCandidateParser  = (*ResaleAIVisionParser)(nil)
	_ resaleapp.InspectionVisionParser = (*ResaleAIVisionParser)(nil)
	_ resaleapp.ShippingLabelOCRParser = (*ResaleAIOcrParser)(nil)
	_ resaleapp.MarketDenoiseParser    = (*ResaleAIDenoiseParser)(nil)
)
