package adapter

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	resaleapp "xianyu-go/internal/application/resale"
)

// 视觉链路解析器的固定取值与字段上限。
// 生成上限与输入上限沿用选品解析同一量级：多模态只做结构化提取，输出字段很短，超限即说明模型在复述原文。
const (
	// ResaleAIVisionParserMaxTokens 限制单次视觉解析生成的 token 上限；覆盖候选结构化输出与验货预填建议。
	ResaleAIVisionParserMaxTokens = 800
	// ResaleAIVisionParserMaxInputRunes 限制送入模型的文字说明长度，防止超长粘贴放大费用；被截断时必须提示人工核对后半段。
	ResaleAIVisionParserMaxInputRunes = 6000
	// maxResaleVisionLongFieldRunes 是外观、疑似瑕疵与配件建议的字符上限，与验货对应列宽及应用层收敛口径保持一致。
	maxResaleVisionLongFieldRunes = 2000
	// maxResaleVisionSerialNoRunes 是序列号建议的字符上限，与序列号列宽及应用层收敛口径保持一致。
	maxResaleVisionSerialNoRunes = 128
)

// resaleVisionCandidateSystemPrompt 是多模态选品解析的系统提示词。
// 边界与纯文本解析逐字一致：只做结构化提取、不判断真伪、不判断真实成色；图片只作辅助，不确定必须标 low 并提示人工核对。
const resaleVisionCandidateSystemPrompt = `你是二手交易选品助手。用户会提供一段文字（卖家的商品标题、描述、聊天记录或截图文字，可能很乱），以及若干张商品实拍图或卖家截图（可能只有文字没有图片，也可能只有图片没有文字）。
你的唯一任务是把文字与图片里的信息提取成结构化字段，只输出一个 JSON 对象，不要输出任何解释、前后缀或代码块标记。

输出字段（全部必须出现，无法识别时用空串、false 或 0）：
- category：商品类目（字符串）
- brand：品牌（字符串）
- model：型号（字符串）
- condition：成色，必须逐字摘录原文或图中措辞（字符串）
- accessories：配件清单（字符串）
- freeShipping：是否包邮（布尔）
- askPriceYuan：卖家要价，单位元（字符串，如 "199"、"199.50"）
- askShippingYuan：卖家收取的运费，单位元（字符串；包邮或未提及填空串）
- sourceItemID：文字或图片中出现的商品 ID（字符串）
- sourceURL：文字或图片中出现的商品链接（字符串）
- confidence：对象，键为上述字段名，值为 "high"、"medium" 或 "low"
- notes：字符串数组，给出待人工核对的提示

硬性边界：
1. 只做结构化提取与算术，不判断商品真伪，不得给出"正品""假的"这类结论。
2. 不判断真实成色，condition 只能摘录原文或图中措辞，不得改写为"成色良好""九九新"等评价。
3. 图片只作辅助：图中看不清、拍不全或与其他输入冲突的字段一律留空，confidence 必须标为 "low"，并在 notes 里用"待人工核对"的口吻写明原因。
4. 任何不确定、缺失或需要外部信息才能确认的字段，confidence 必须标为 "low"，并在 notes 里用"待人工核对"的口吻写明原因。
5. 提示只能要求人工核对，不得替代验货，也不得断言卖家描述属实。`

// resaleVisionInspectionPrompt 是验货视觉预填的系统提示词。
// 四条边界不可删改：只描述画面可见、不判断真伪、不判断真实成色、不给出通过或不通过的验货结论。
const resaleVisionInspectionPrompt = `你是二手商品验货实拍图的视觉预填助手。用户会提供收货验货时拍摄的一张或多张实拍图。
你的唯一任务是描述画面里看得到的内容，作为人工验货的核对清单，只输出一个 JSON 对象，不要输出任何解释、前后缀或代码块标记。

输出字段（全部必须出现，无法辨认时用空串或空数组）：
- appearance：外观描述（字符串，只描述画面中可见的外观）
- suspectedDefects：疑似瑕疵清单（字符串，只列出画面中可见的划痕、磕碰、污渍等）
- accessories：画面中可见的配件清单（字符串）
- serialNo：画面中可辨认的序列号（字符串；无法辨认填空串）
- confidence：对象，键为上述字段名，值为 "high"、"medium" 或 "low"
- notes：字符串数组，给出待人工核对的提示

硬性边界：
1. 只描述画面中看得到的内容，不判断商品真伪，不得给出"正品""假的"这类结论。
2. 不判断真实成色，不得给出"成色良好""九九新"等评价。
3. 不得给出验货通过或不通过的结论，也不得评价硬件性能、使用寿命或真伪；最终结论必须由使用者人工核对后提交。
4. 图片看不清、拍不全或无法辨认的字段一律留空，confidence 必须标为 "low"，并在 notes 里用"待人工核对"的口吻写明原因。`

// resaleVisionInspectionPayload 是验货视觉预填要求模型输出的 JSON 形状。
// 只包含建议文本与置信标记，不含任何通过或不通过的结论字段，模型无法通过结构字段伪造验货结论。
type resaleVisionInspectionPayload struct {
	// Appearance 是模型给出的外观描述建议。
	Appearance string `json:"appearance"`
	// SuspectedDefects 是模型给出的疑似瑕疵清单建议。
	SuspectedDefects string `json:"suspectedDefects"`
	// Accessories 是模型给出的画面可见配件清单建议。
	Accessories string `json:"accessories"`
	// SerialNo 是模型辨认出的序列号建议。
	SerialNo string `json:"serialNo"`
	// Confidence 是字段名到置信标记的映射。
	Confidence map[string]string `json:"confidence"`
	// Notes 是模型给出的待人工核对提示。
	Notes []string `json:"notes"`
}

// ResaleAIVisionParser 通过管理员配置的视觉模型完成多模态选品解析与验货视觉预填。
// 本适配器只做结构化提取与归一化，不判断真伪、不判断真实成色、不写库、不改验货门禁、不返回通过结论；
// 视觉配置（ai_vision_model）缺失时明确失败，由应用层降级为纯文本或人工流程。
type ResaleAIVisionParser struct {
	// newHTTPClient 允许测试替换端点客户端；生产使用受信任端点策略。
	newHTTPClient func(baseURL string) (*http.Client, error)
	// config 读取 AI 端点、密钥与视觉模型名；生产从系统设置读取，审计资源名为 resale_vision。
	config AIConfigReader
	// maxTokens 限制单次视觉解析生成的 token 上限。
	maxTokens int
	// maxInputRunes 限制送入模型的文字说明长度，防止超长输入放大费用。
	maxInputRunes int
	// recorder 追加转卖 AI 用量摘要；nil 表示不记账，解析行为与未接入记账时逐字一致。
	// 记账是纯旁路：写入失败只丢弃该错误，绝不把一次成功的调用翻成错误返回。
	recorder ResaleAIUsageRecorder
	// budgetGate 在模型请求前预留并在请求返回后结算用户预算；nil 表示不受限。
	budgetGate *ResaleAIBudgetGate
}

// NewResaleAIVisionParser 构造视觉链路解析适配器；config 为 nil 时立即返回错误，避免半构造对象被使用。
// 生产使用 netguard 受信任端点策略：地址由管理员配置并负责，出站仍受统一超时与响应体上限约束。
func NewResaleAIVisionParser(config AIConfigReader) (*ResaleAIVisionParser, error) {
	if config == nil {
		return nil, errors.New("视觉解析依赖 AI 配置读取端口不能为空")
	}
	return &ResaleAIVisionParser{
		newHTTPClient: newResaleVisionHTTPClient,
		config:        config,
		maxTokens:     ResaleAIVisionParserMaxTokens,
		maxInputRunes: ResaleAIVisionParserMaxInputRunes,
	}, nil
}

// NewResaleAIVisionParserWithRecorder 构造带用量记账的视觉链路解析适配器。
// config 与 recorder 任一为 nil 时立即返回错误，避免半构造对象被使用。
// 内部先走 NewResaleAIVisionParser 再装 recorder，保证两条构造路径的默认值完全一致。
func NewResaleAIVisionParserWithRecorder(config AIConfigReader, recorder ResaleAIUsageRecorder) (*ResaleAIVisionParser, error) {
	if recorder == nil {
		return nil, errors.New("视觉解析依赖 AI 用量记账端口不能为空")
	}
	// parser、constructErr 保存基础解析器的构造结果与失败原因；失败时原样上抛，不在这里改写错误文本。
	parser, constructErr := NewResaleAIVisionParser(config)
	if constructErr != nil {
		return nil, constructErr
	}
	parser.recorder = recorder
	return parser, nil
}

// effectiveLimits 返回本次视觉解析生效的生成上限与输入上限；字段非正时回落到生产默认值，避免零值结构体发出非法请求。
func (p *ResaleAIVisionParser) effectiveLimits() (int, int) {
	// maxTokens、maxInputRunes 先取字段值，再按需回落到默认上限。
	maxTokens, maxInputRunes := p.maxTokens, p.maxInputRunes
	if maxTokens <= 0 {
		maxTokens = ResaleAIVisionParserMaxTokens
	}
	if maxInputRunes <= 0 {
		maxInputRunes = ResaleAIVisionParserMaxInputRunes
	}
	return maxTokens, maxInputRunes
}

// ParseCandidate 把原文与图片解析为结构化候选；原文去除首尾空白后为空且没有任何图片时返回应用层 ValidationError。
// userID 是发起解析的用户，只用于按该用户身份受控读取敏感 AI 配置并留下访问审计，不参与任何业务判断。
// 纯文本路径允许 images 为空，纯图路径允许 rawText 为空；图片数量、字节与 MIME 在读取配置前校验，失败不记账。
// 未配置视觉模型或调用失败时返回错误，由应用层降级为纯文本解析；任何错误信息都不包含 API 密钥、图片字节或模型原文。
func (p *ResaleAIVisionParser) ParseCandidate(ctx context.Context, userID int64, rawText string, images []resaleapp.VisionImage) (resaleapp.ParsedCandidate, error) {
	if p == nil || p.config == nil || p.newHTTPClient == nil {
		// 未装配不记账：此时既没有使用者归属也没有模型名，记账只会产生一条无法统计的废行。
		return resaleapp.ParsedCandidate{}, errors.New("视觉解析适配器未初始化")
	}
	// trimmed 是去除首尾空白后的原文；空白文本配合空图片列表不消耗模型额度。
	trimmed := strings.TrimSpace(rawText)
	if trimmed == "" && len(images) == 0 {
		// 文本与图片都为空的输入校验失败不记账：调用方连配置都没走到，没有任何模型消耗。
		return resaleapp.ParsedCandidate{}, &resaleapp.ValidationError{Message: "候选文本或图片至少提供一项"}
	}
	// imageErr 是图片数量、字节与 MIME 校验的失败原因；校验发生在配置读取之前，不记账。
	if imageErr := validateResaleVisionImages(images); imageErr != nil {
		// 图片校验失败发生在配置读取之前，不记账也不发请求。
		return resaleapp.ParsedCandidate{}, imageErr
	}
	// maxTokens、maxInputRunes 是本次解析生效的生成上限与输入上限。
	maxTokens, maxInputRunes := p.effectiveLimits()
	// userText、truncated 保存裁剪到长度上限后的文字说明与是否发生截断。
	userText, truncated := clipResaleRunes(trimmed, maxInputRunes)
	if truncated {
		userText = userText + fmt.Sprintf("\n\n（原文过长，以上仅为前 %d 个字符）", maxInputRunes)
	}
	// outcome、callErr 保存已完成请求与正文提取的调用结果及失败原因；配置与请求失败已在此记账。
	outcome, callErr := executeResaleVisionCall(ctx, p.newHTTPClient, p.config, p.recorder, recordResaleAIVisionUsage, userID, "视觉解析", resaleVisionCallInput{
		systemPrompt: resaleVisionCandidateSystemPrompt,
		userText:     userText,
		images:       images,
		maxTokens:    maxTokens,
	}, p.budgetGate)
	if callErr != nil {
		return resaleapp.ParsedCandidate{}, callErr
	}
	// payload 保存解析后的候选载荷；模型正文不是结构化字段属于解码失败，token 按 0 记账以保持失败口径一致。
	var payload resaleAICandidatePayload
	// decodeErr 是模型正文解析为候选载荷的失败原因；解析失败按 0 token 记解码失败。
	if decodeErr := decodeResaleVisionJSON(outcome.content, &payload); decodeErr != nil {
		recordResaleAIVisionUsage(ctx, p.recorder, userID, outcome.normalizedURL, outcome.normalizedModel, resaleAIChatUsage{}, outcome.durationMS, resaleAIErrorKindDecode)
		return resaleapp.ParsedCandidate{}, decodeErr
	}
	// 成功记账：errorKind 传空串即表示成功，token 取自上游用量（上游未返回 usage 时三项均为 0）。
	recordResaleAIVisionUsage(ctx, p.recorder, userID, outcome.normalizedURL, outcome.normalizedModel, outcome.usage, outcome.durationMS, "")
	return normalizeResaleCandidate(payload, trimmed, maxInputRunes), nil
}

// PrefillInspection 根据实拍图返回验货预填建议；images 为空时返回应用层 ValidationError。
// userID 是发起请求的用户，只用于按该用户身份受控读取敏感 AI 配置并留下访问审计，不参与任何业务判断。
// 本方法不写库、不改验货门禁、不返回通过或不通过的结论；返回值恒为预填建议，最终结论须由使用者人工提交。
func (p *ResaleAIVisionParser) PrefillInspection(ctx context.Context, userID int64, images []resaleapp.VisionImage) (resaleapp.InspectionVisionPrefill, error) {
	if p == nil || p.config == nil || p.newHTTPClient == nil {
		// 未装配不记账：既没有使用者归属也没有模型名，记账只会产生无法统计的废行。
		return resaleapp.InspectionVisionPrefill{}, errors.New("视觉预填适配器未初始化")
	}
	if len(images) == 0 {
		// 空图片列表是输入校验失败，发生在读取配置之前，不记账也不发请求。
		return resaleapp.InspectionVisionPrefill{}, &resaleapp.ValidationError{Message: "验货图片至少提供一张"}
	}
	// imageErr 是图片数量、字节与 MIME 校验的失败原因；校验发生在配置读取之前，不记账。
	if imageErr := validateResaleVisionImages(images); imageErr != nil {
		// 图片校验失败发生在配置读取之前，不记账也不发请求。
		return resaleapp.InspectionVisionPrefill{}, imageErr
	}
	// maxTokens、_ 保存本次预填生效的生成上限；预填不使用文字说明，因此忽略输入长度上限。
	maxTokens, _ := p.effectiveLimits()
	// outcome、callErr 保存已完成请求与正文提取的调用结果及失败原因；配置与请求失败已在此记账。
	outcome, callErr := executeResaleVisionCall(ctx, p.newHTTPClient, p.config, p.recorder, recordResaleAIVisionUsage, userID, "视觉预填", resaleVisionCallInput{
		systemPrompt: resaleVisionInspectionPrompt,
		images:       images,
		maxTokens:    maxTokens,
	}, p.budgetGate)
	if callErr != nil {
		return resaleapp.InspectionVisionPrefill{}, callErr
	}
	// payload 保存解析后的预填载荷；模型正文不是结构化字段属于解码失败，token 按 0 记账以保持失败口径一致。
	var payload resaleVisionInspectionPayload
	// decodeErr 是模型正文解析为预填载荷的失败原因；解析失败按 0 token 记解码失败。
	if decodeErr := decodeResaleVisionJSON(outcome.content, &payload); decodeErr != nil {
		recordResaleAIVisionUsage(ctx, p.recorder, userID, outcome.normalizedURL, outcome.normalizedModel, resaleAIChatUsage{}, outcome.durationMS, resaleAIErrorKindDecode)
		return resaleapp.InspectionVisionPrefill{}, decodeErr
	}
	// 成功记账：errorKind 传空串即表示成功，token 取自上游用量（上游未返回 usage 时三项均为 0）。
	recordResaleAIVisionUsage(ctx, p.recorder, userID, outcome.normalizedURL, outcome.normalizedModel, outcome.usage, outcome.durationMS, "")
	return normalizeResaleVisionInspection(payload), nil
}

// normalizeResaleVisionInspection 把模型载荷归一为应用层验货预填建议：字段裁剪、置信收敛、提示去断言并强制标记建议。
// 返回结构不含任何结论字段，且 IsPrefillSuggestion 恒为 true；最终的人工核对提示由应用层服务追加。
func normalizeResaleVisionInspection(payload resaleVisionInspectionPayload) resaleapp.InspectionVisionPrefill {
	return resaleapp.InspectionVisionPrefill{
		Appearance:          clipResaleField(strings.TrimSpace(payload.Appearance), maxResaleVisionLongFieldRunes),
		SuspectedDefects:    clipResaleField(strings.TrimSpace(payload.SuspectedDefects), maxResaleVisionLongFieldRunes),
		Accessories:         clipResaleField(strings.TrimSpace(payload.Accessories), maxResaleVisionLongFieldRunes),
		SerialNo:            clipResaleField(strings.TrimSpace(payload.SerialNo), maxResaleVisionSerialNoRunes),
		Confidence:          normalizeResaleConfidence(payload.Confidence),
		Notes:               normalizeResaleNotes(payload.Notes),
		IsPrefillSuggestion: true,
	}
}
