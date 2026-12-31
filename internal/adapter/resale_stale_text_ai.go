package adapter

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// 滞销参谋两类文本任务的生成上限：调价说明只要一句话，换题文案受标题 255 字与描述 600 字约束，留少量余量。
const (
	// resaleStaleSummaryMaxTokens 是单次调价说明的生成 token 上限。
	resaleStaleSummaryMaxTokens = 300
	// resaleStaleCopyMaxTokens 是单次换题文案的生成 token 上限。
	resaleStaleCopyMaxTokens = 1600
)

// resaleStaleSummarySystemPrompt 是调价说明的系统提示词。
// 它只允许引用白名单金额与档位事实，并要求以固定 JSON 形状输出，便于后置规则校验。
// 提示词中刻意不出现任何内部价格字段名：输入里本就没有这些事实，不需要用否定句提醒模型。
const resaleStaleSummarySystemPrompt = "你是二手在售商品的定价说明助手。根据用户消息给出的已脱敏定价事实，用简体中文写一句面向卖家的调价说明，" +
	"说明当前为什么建议调到该档价格。只能引用用户消息中给出的金额与天数，不得编造数字，不得提及任何未给出的价格或费用，不得输出联系方式或链接。" +
	"只输出一个 JSON 对象，形状为 {\"summary\":\"说明文本\"}，不要输出其它文字。"

// resaleStaleCopySystemPrompt 是换题文案的系统提示词。
// 它要求模型只依据给定事实改写标题与自由描述，并明确保留瑕疵、禁止站外引流与字数上限。
const resaleStaleCopySystemPrompt = "你是二手在售商品的文案助手。根据用户消息给出的真实商品事实，用简体中文生成一个新的商品标题与一段自由描述正文。" +
	"要求：只能使用用户消息给出的事实，不得编造型号、配置或成色；必须如实保留已给出的瑕疵信息，不得淡化或省略瑕疵；" +
	"不得包含任何站外联系方式或外部链接；标题不超过 255 个字；描述正文不超过 600 个字，且描述正文不要重复瑕疵说明。" +
	"只输出一个 JSON 对象，形状为 {\"title\":\"标题\",\"description\":\"描述正文\"}，不要输出其它文字。"

// resaleStaleSummaryPayload 是调价说明模型被要求输出的 JSON 形状。
type resaleStaleSummaryPayload struct {
	// Summary 是面向卖家的调价说明文本。
	Summary string `json:"summary"`
}

// resaleStaleCopyPayload 是换题文案模型被要求输出的 JSON 形状。
type resaleStaleCopyPayload struct {
	// Title 是模型建议的新标题。
	Title string `json:"title"`
	// Description 是模型建议的自由描述正文。
	Description string `json:"description"`
}

// ResaleStaleTextAI 把应用层滞销参谋文本模型端口适配到 OpenAI 兼容的 chat completion 端点。
//
// 频率约束：每个端口方法恰好发起至多一次 HTTP 请求，不循环、不重试、不并发；失败一律返回错误交应用层降级为规则文案。
// 这不是 MTOP 请求，不占用账号级节流配额；但仍按低频旁路设计，避免滞销参谋被频繁调用时对模型服务造成压力。
//
// 敏感边界：提示词只由应用层传入的脱敏事实拼装，调价说明输入结构本身不含底价与买入价字段，适配器也不会从任何其它来源读取；
// API Key 只写入请求头；错误文本只含固定文案与 HTTP 状态码，不含密钥、请求头、提示词与上游正文。
//
// 记账边界：每次实际模型调用（无论成败）都通过用量记账端口留一条摘要，任务类型区分调价说明与换题文案；
// 零请求配置失败与预算请求前拒绝不记账，recorder 为 nil 时也跳过。
type ResaleStaleTextAI struct {
	// config 提供该用户当前生效的地址、密钥与模型名。
	config AIConfigReader
	// recorder 是可选的用量记账端口；为 nil 时跳过记账。
	recorder ResaleAIUsageRecorder
	// newHTTPClient 按基础地址构造出站客户端；生产走 netguard 受信任端点策略，测试注入本地替身。
	newHTTPClient ResaleTextHTTPClientFactory
	// budgetGate 在模型请求前预留并在请求阶段结束后结算用户预算；nil 表示不受限。
	budgetGate *ResaleAIBudgetGate
}

// NewResaleStaleTextAI 创建滞销参谋文本模型适配器。
// config 是 AI 配置读取端口（组合根用 NewResaleStaleAIConfigReader 构造）；recorder 是用量记账端口，允许为 nil 表示不记账。
// 与既有解析器不同，这里允许 config 为 nil：应用层把文本模型视为可选能力，未配置时由方法入口拒绝并交规则回退，而不是让组合根因可选依赖失败而无法启动。
func NewResaleStaleTextAI(config AIConfigReader, recorder ResaleAIUsageRecorder) *ResaleStaleTextAI {
	return NewResaleStaleTextAIWithClientFactory(config, recorder, defaultResaleTextHTTPClientFactory)
}

// NewResaleStaleTextAIWithClientFactory 创建可注入出站客户端工厂的滞销参谋文本模型适配器。
// config 与 recorder 语义同 NewResaleStaleTextAI；factory 按基础地址返回出站客户端，nil 时回退生产默认工厂。
// 该构造器主要供测试把请求导向本地替身服务器；生产装配应使用 NewResaleStaleTextAI。
func NewResaleStaleTextAIWithClientFactory(config AIConfigReader, recorder ResaleAIUsageRecorder, factory func(string) (*http.Client, error)) *ResaleStaleTextAI {
	// clientFactory 是最终生效的出站客户端工厂；调用方未提供时回退生产默认实现。
	clientFactory := ResaleTextHTTPClientFactory(factory)
	if clientFactory == nil {
		clientFactory = defaultResaleTextHTTPClientFactory
	}
	return &ResaleStaleTextAI{config: config, recorder: recorder, newHTTPClient: clientFactory}
}

// resaleStaleTextCall 是一次文本模型调用的中间结果：请求阶段成功时携带模型正文与用量，
// 并始终携带用于记账的地址与模型名，让失败路径也能按实际发出的模型归属成本。
type resaleStaleTextCall struct {
	// baseURL 是本次实际请求的基础地址，只用于提取主机名记账。
	baseURL string
	// model 是本次实际发出的模型名。
	model string
	// content 是模型回复正文；请求阶段失败时为空。
	content string
	// usage 是上游 token 用量；上游缺失或请求未完成时各项为 0。
	usage resaleAIChatUsage
	// elapsed 是本次调用从配置读取到请求结束的实测耗时，与用量账本 DurationMS 使用同一口径。
	elapsed time.Duration
	// budgetRejected 标记请求在预算预留阶段被拒绝；此时零 HTTP、零模型消耗，调用方不得写用量账本。
	budgetRejected bool
	// err 是请求阶段的失败原因；nil 表示已拿到模型正文，后续由调用方解析。
	err error
}

// ctx 是调用上下文；userID 是发起请求的用户，用于按身份读取密钥与归属记账；input 是应用层脱敏后的定价事实。
// 返回值是裁剪首尾空白后的说明文本与失败原因；模型输出为空时返回错误，交应用层按规则生成回退文案。
func (a *ResaleStaleTextAI) GenerateStaleSummary(ctx context.Context, userID int64, input resaleapp.StaleSummaryPrompt) (string, error) {
	// payload 是模型应输出的 JSON 形状。
	payload := &resaleStaleSummaryPayload{}
	// call 是一次调用的统一结果；请求阶段失败时 err 非 nil。
	call := a.call(ctx, userID, BuildResaleStaleSummaryPrompt(input), resaleStaleSummarySystemPrompt, resaleStaleSummaryMaxTokens)
	if call.err != nil {
		a.record(ctx, userID, call, db.ResaleAIUsageTaskStaleTip, resaleAIFailureKind(ctx, call.err, ""))
		return "", call.err
	}
	// decodeErr 表示模型正文无法解析为说明对象；按解码失败归类后交应用层回退。
	if decodeErr := decodeResaleTextJSONObject(call.content, payload); decodeErr != nil {
		a.record(ctx, userID, call, db.ResaleAIUsageTaskStaleTip, resaleAIErrorKindDecode)
		return "", decodeErr
	}
	// summary 是裁剪后的说明文本；为空视为模型未给出可用内容。
	summary := strings.TrimSpace(payload.Summary)
	if summary == "" {
		a.record(ctx, userID, call, db.ResaleAIUsageTaskStaleTip, resaleAIErrorKindEmptyContent)
		return "", newResaleAIStageError(resaleAIErrorKindEmptyContent, "调价说明模型未返回说明文本")
	}
	a.record(ctx, userID, call, db.ResaleAIUsageTaskStaleTip, "")
	return summary, nil
}

// GenerateCopyAdvice 生成换题建议的标题与自由描述草稿。
// ctx 是调用上下文；userID 是发起请求的用户；input 是应用层整理的真实商品事实与买家提问。
// 返回值是模型草稿与失败原因；瑕疵区块由应用层强制追加，本方法不负责拼接。
func (a *ResaleStaleTextAI) GenerateCopyAdvice(ctx context.Context, userID int64, input resaleapp.CopyPrompt) (resaleapp.CopyDraftText, error) {
	// payload 是模型应输出的 JSON 形状。
	payload := &resaleStaleCopyPayload{}
	// call 是一次调用的统一结果；请求阶段失败时 err 非 nil。
	call := a.call(ctx, userID, BuildResaleCopyPrompt(input), resaleStaleCopySystemPrompt, resaleStaleCopyMaxTokens)
	if call.err != nil {
		a.record(ctx, userID, call, db.ResaleAIUsageTaskRetitle, resaleAIFailureKind(ctx, call.err, ""))
		return resaleapp.CopyDraftText{}, call.err
	}
	// decodeErr 表示模型正文无法解析为文案对象；按解码失败归类后交应用层回退。
	if decodeErr := decodeResaleTextJSONObject(call.content, payload); decodeErr != nil {
		a.record(ctx, userID, call, db.ResaleAIUsageTaskRetitle, resaleAIErrorKindDecode)
		return resaleapp.CopyDraftText{}, decodeErr
	}
	// draft 是裁剪后的标题与描述；标题为空视为模型未给出可用内容。
	draft := resaleapp.CopyDraftText{Title: strings.TrimSpace(payload.Title), Description: strings.TrimSpace(payload.Description)}
	if draft.Title == "" {
		a.record(ctx, userID, call, db.ResaleAIUsageTaskRetitle, resaleAIErrorKindEmptyContent)
		return resaleapp.CopyDraftText{}, newResaleAIStageError(resaleAIErrorKindEmptyContent, "换题文案模型未返回标题")
	}
	a.record(ctx, userID, call, db.ResaleAIUsageTaskRetitle, "")
	return draft, nil
}

// call 完成配置读取、出站客户端构造与一次文本补全请求，不负责记账。
// ctx 是调用上下文；userID 用于按身份读取配置；userPrompt 是拼装后的用户消息；systemPrompt 是系统提示词；
// maxTokens 是生成上限。返回值是带记账上下文的调用结果：请求阶段失败时 err 非 nil，成功时 content 为模型正文。
// 失败归类交调用方统一完成，保证每个入口对同一失败只记账一次。
func (a *ResaleStaleTextAI) call(ctx context.Context, userID int64, userPrompt, systemPrompt string, maxTokens int) resaleStaleTextCall {
	// started 是本次调用的起点，用于统计实测耗时。
	started := time.Now()
	// result 是待返回的调用结果；地址与模型名在读取配置后回填。
	result := resaleStaleTextCall{}
	// baseURL、apiKey、model、configErr 是该用户当前生效的连接配置与读取失败原因。
	baseURL, apiKey, model, configErr := a.readConfig(ctx, userID)
	if configErr != nil {
		result.elapsed = time.Since(started)
		result.err = configErr
		return result
	}
	result.baseURL, result.model = baseURL, model
	// settle、budgetErr 分别是本次预算预留的幂等结算闭包与请求前拒绝原因；nil 闸门同样安全放行。
	settle, budgetErr := a.budgetGate.ReserveCall(ctx, userID, resaleBudgetSessionScopeID(ctx), resaleBudgetRequestScopeID())
	if budgetErr != nil {
		result.budgetRejected = true
		result.err = budgetErr
		result.elapsed = time.Since(started)
		return result
	}
	// client、clientErr 是按基础地址构造的出站客户端与构造失败原因。
	client, clientErr := a.newHTTPClient(baseURL)
	if clientErr != nil {
		result.elapsed = time.Since(started)
		// 客户端构造失败没有模型消耗，但仍须按本次预留至失败的本地耗时释放预算预留。
		if settle != nil {
			settle(result.elapsed.Milliseconds())
		}
		result.err = wrapResaleAIStageError(resaleAIErrorKindRequestError, errors.New("文本模型出站客户端构造失败"))
		return result
	}
	// requestCtx、cancel 为单次请求叠加独立超时；调用方取消信号仍然生效。
	requestCtx, cancel := context.WithTimeout(ctx, ResaleTextCompletionTimeout)
	defer cancel()
	// output、requestErr 是一次补全请求的解析结果与失败原因。
	output, requestErr := requestResaleTextCompletion(requestCtx, client, baseURL, apiKey, model, systemPrompt, userPrompt, maxTokens)
	result.elapsed = time.Since(started)
	// 请求阶段结束后按账本同一计时口径立即结算一次；该耗时含配置读取、HTTP 与响应提取，不含业务 JSON 解码。
	if settle != nil {
		settle(result.elapsed.Milliseconds())
	}
	result.usage = output.usage
	if requestErr != nil {
		result.err = requestErr
		return result
	}
	result.content = output.content
	return result
}

// readConfig 读取该用户当前生效的连接配置并确认三项都已配置。
// ctx 是调用上下文；userID 是发起请求的用户。返回值依次是地址、密钥、模型名与失败原因。
// 配置读取端口未装配、读取失败或任一项为空时都在发请求前返回错误，保证未配置时零 HTTP 请求。
func (a *ResaleStaleTextAI) readConfig(ctx context.Context, userID int64) (string, string, string, error) {
	if a == nil || a.config == nil {
		return "", "", "", newResaleAIStageError(resaleAIErrorKindConfig, "文本模型配置读取端口未装配")
	}
	// baseURL、apiKey、model、configErr 是配置读取结果与失败原因。
	baseURL, apiKey, model, configErr := a.config.AIConfig(ctx, userID)
	if configErr != nil {
		return "", "", "", wrapResaleAIStageError(resaleAIErrorKindConfig, fmt.Errorf("读取文本模型配置失败: %w", configErr))
	}
	if strings.TrimSpace(baseURL) == "" || strings.TrimSpace(apiKey) == "" || strings.TrimSpace(model) == "" {
		return "", "", "", newResaleAIStageError(resaleAIErrorKindConfig, "文本模型未配置")
	}
	return baseURL, apiKey, model, nil
}

// record 为一次调用追加用量摘要；recorder 为 nil 时由既有记账 helper 直接跳过。
// ctx 用于派生独立记账上下文；userID 是使用者主键；call 携带地址、模型、用量与耗时；
// taskType 是任务类型；errorKind 是失败时的受控标签，成功时传空串。
func (a *ResaleStaleTextAI) record(ctx context.Context, userID int64, call resaleStaleTextCall, taskType, errorKind string) {
	// 预算请求前拒绝没有模型消耗，滞销与简报共用此守卫，均不得写用量账本。
	if call.budgetRejected {
		return
	}
	recordResaleAIUsageFor(ctx, a.recorder, userID, call.baseURL, call.model, taskType, call.usage, call.elapsed.Milliseconds(), errorKind)
}

// BuildResaleStaleSummaryPrompt 把脱敏定价事实拼成调价说明的用户消息。
// input 是应用层传入的白名单事实：参考价、各档天数与建议价、压货天数、样本数、买家最高出价、买家提问与模式。
// 返回值是可直接交给模型的文本；其中只可能出现 AllowedPricesCents、ReferencePriceCents 与 BuyerMaxOfferCents 给出的金额。
// 输入结构刻意不含底价与买入价字段，因此提示词不可能携带这些事实；金额一律按元格式化，与使用者看到的一致。
func BuildResaleStaleSummaryPrompt(input resaleapp.StaleSummaryPrompt) string {
	// builder 用于逐行拼接提示词。
	var builder strings.Builder
	builder.WriteString("当前参考价：")
	builder.WriteString(resaleapp.FormatCents(input.ReferencePriceCents))
	builder.WriteString(" 元\n")
	builder.WriteString("建议阶梯（等待天数 → 目标售价）：\n")
	// index 是当前档位下标，与 AfterDays、RungPricesCents 一一对应。
	for index := 0; index < len(input.AfterDays) && index < len(input.RungPricesCents); index++ {
		builder.WriteString("  压货满 ")
		builder.WriteString(strconv.Itoa(input.AfterDays[index]))
		builder.WriteString(" 天 → ")
		builder.WriteString(resaleapp.FormatCents(input.RungPricesCents[index]))
		builder.WriteString(" 元\n")
	}
	builder.WriteString("已压货天数：")
	builder.WriteString(strconv.Itoa(input.PressureDays))
	builder.WriteString(" 天\n")
	builder.WriteString("有效行情样本数：")
	builder.WriteString(strconv.Itoa(input.SampleCount))
	builder.WriteString("\n")
	if input.BuyerMaxOfferCents > 0 {
		builder.WriteString("买家最高出价：")
		builder.WriteString(resaleapp.FormatCents(input.BuyerMaxOfferCents))
		builder.WriteString(" 元\n")
	}
	builder.WriteString("阶梯模式：")
	builder.WriteString(input.Mode)
	builder.WriteString("\n")
	if len(input.BuyerQuestions) > 0 {
		builder.WriteString("买家常见提问：")
		builder.WriteString(strings.Join(input.BuyerQuestions, "；"))
		builder.WriteString("\n")
	}
	return builder.String()
}

// BuildResaleCopyPrompt 把真实商品事实与买家提问拼成换题文案的用户消息。
// input 是应用层整理的事实：当前标题与描述、已同步事实、品类、成色、配件、序列号、是否拆封、瑕疵说明与买家提问。
// 返回值是可直接交给模型的文本；各字段为空时整段省略，不输出空标签。
func BuildResaleCopyPrompt(input resaleapp.CopyPrompt) string {
	// builder 用于逐行拼接提示词。
	var builder strings.Builder
	// writeLine 在值非空时写入「标签：值」一行；label 是字段中文名，value 是字段值。
	writeLine := func(label, value string) {
		if strings.TrimSpace(value) != "" {
			builder.WriteString(label)
			builder.WriteString("：")
			builder.WriteString(value)
			builder.WriteString("\n")
		}
	}
	writeLine("当前标题", input.CurrentTitle)
	writeLine("当前描述", input.CurrentDescription)
	writeLine("已同步的商品事实", input.SyncedFacts)
	writeLine("品类", input.Category)
	writeLine("成色说明", input.ConditionNote)
	writeLine("配件", input.Accessories)
	writeLine("序列号（仅作型号参考，不得编造）", input.SerialNo)
	// unboxedText 是拆封状态的中文表述。
	unboxedText := "未拆封"
	if input.Unboxed {
		unboxedText = "已拆封"
	}
	builder.WriteString("拆封状态：")
	builder.WriteString(unboxedText)
	builder.WriteString("\n")
	writeLine("瑕疵说明（必须如实保留，不得淡化）", input.FlawNote)
	if len(input.BuyerQuestions) > 0 {
		builder.WriteString("买家常见提问：")
		builder.WriteString(strings.Join(input.BuyerQuestions, "；"))
		builder.WriteString("\n")
	}
	return builder.String()
}

// 编译期确认适配器满足应用层滞销参谋文本模型端口。
var _ resaleapp.StaleAdviceTextAI = (*ResaleStaleTextAI)(nil)
