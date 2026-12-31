package adapter

import (
	"context"
	"errors"
	"net/http"
	"strings"

	resaleapp "xianyu-go/internal/application/resale"
)

// 快递面单 OCR 的固定取值与字段上限。
// 面单识别只做文本提取，输出字段很短，生成上限比视觉解析更小；字段上限与列宽及应用层收敛口径一致。
const (
	// ResaleAIOcrParserMaxTokens 限制单次面单识别生成的 token 上限；只输出运单号、承运商与提示。
	ResaleAIOcrParserMaxTokens = 512
	// maxResaleOcrTrackingNoRunes 是运单号建议的字符上限，与应用层面单建议的运单号裁剪口径保持一致。
	maxResaleOcrTrackingNoRunes = 64
	// maxResaleOcrCarrierRunes 是承运商建议的字符上限，与应用层面单建议的承运商裁剪口径保持一致。
	maxResaleOcrCarrierRunes = 128
)

// resaleShippingLabelOCRSystemPrompt 是快递面单识别（OCR）的系统提示词。
// 边界不可删改：只提取单号与承运商，不确认发货、不读写订单、不修改发货门禁；无法辨认必须留空并提示人工核对。
const resaleShippingLabelOCRSystemPrompt = `你是快递面单识别助手。用户会提供一张或多张快递面单、电子面单或揽收截图。
你的唯一任务是从图片中提取运单号与承运商名称，只输出一个 JSON 对象，不要输出任何解释、前后缀或代码块标记。

输出字段（全部必须出现，无法识别时用空串或空数组）：
- trackingNo：运单号（字符串，只保留数字与字母，不要包含空格、连字符或其他符号）
- carrier：承运商名称（字符串，如"顺丰""中通""圆通""韵达""申通""京东""极兔"）
- confidence：对象，键为 trackingNo 与 carrier，值为 "high"、"medium" 或 "low"
- notes：字符串数组，给出待人工核对的提示

硬性边界：
1. 只提取图片中可见的运单号与承运商文本，不推测、不编造图片中不存在的单号。
2. 不确认发货，不判断订单状态，不读写订单，也不代替使用者提交任何物流信息。
3. 图片模糊、遮挡、截断或无法辨认时对应字段留空，confidence 必须标为 "low"，并在 notes 里用"待人工核对"的口吻写明原因。
4. 所有结果都只是表单建议，必须由使用者人工核对后自行提交。`

// resaleShippingLabelOCrPayload 是面单识别要求模型输出的 JSON 形状。
// 只包含运单号、承运商、置信标记与提示，不包含任何订单状态或发货确认字段。
type resaleShippingLabelOCrPayload struct {
	// TrackingNo 是模型识别出的运单号文本。
	TrackingNo string `json:"trackingNo"`
	// Carrier 是模型识别出的承运商名称。
	Carrier string `json:"carrier"`
	// Confidence 是字段名到置信标记的映射。
	Confidence map[string]string `json:"confidence"`
	// Notes 是模型给出的待人工核对提示。
	Notes []string `json:"notes"`
}

// ResaleAIOcrParser 通过管理员配置的视觉模型完成快递面单 OCR。
// 本适配器只做文本提取与归一化，不读写订单、不确认发货、不改 physical_shipment_gate 门禁；
// 视觉配置（ai_vision_model）缺失时明确失败且不回退纯文本模型。
type ResaleAIOcrParser struct {
	// newHTTPClient 允许测试替换端点客户端；生产使用受信任端点策略。
	newHTTPClient func(baseURL string) (*http.Client, error)
	// config 读取 AI 端点、密钥与视觉模型名；生产从系统设置读取，审计资源名为 resale_ocr。
	config AIConfigReader
	// maxTokens 限制单次面单识别生成的 token 上限。
	maxTokens int
	// recorder 追加转卖 AI 用量摘要；nil 表示不记账，识别行为与未接入记账时逐字一致。
	// 记账是纯旁路：写入失败只丢弃该错误，绝不把一次成功的调用翻成错误返回。
	recorder ResaleAIUsageRecorder
	// budgetGate 在模型请求前预留并在请求返回后结算用户预算；nil 表示不受限。
	budgetGate *ResaleAIBudgetGate
}

// NewResaleAIOcrParser 构造面单识别适配器；config 为 nil 时立即返回错误，避免半构造对象被使用。
// 生产使用 netguard 受信任端点策略：地址由管理员配置并负责，出站仍受统一超时与响应体上限约束。
func NewResaleAIOcrParser(config AIConfigReader) (*ResaleAIOcrParser, error) {
	if config == nil {
		return nil, errors.New("面单识别依赖 AI 配置读取端口不能为空")
	}
	return &ResaleAIOcrParser{
		newHTTPClient: newResaleVisionHTTPClient,
		config:        config,
		maxTokens:     ResaleAIOcrParserMaxTokens,
	}, nil
}

// NewResaleAIOcrParserWithRecorder 构造带用量记账的面单识别适配器。
// config 与 recorder 任一为 nil 时立即返回错误，避免半构造对象被使用。
// 内部先走 NewResaleAIOcrParser 再装 recorder，保证两条构造路径的默认值完全一致。
func NewResaleAIOcrParserWithRecorder(config AIConfigReader, recorder ResaleAIUsageRecorder) (*ResaleAIOcrParser, error) {
	if recorder == nil {
		return nil, errors.New("面单识别依赖 AI 用量记账端口不能为空")
	}
	// parser、constructErr 保存基础解析器的构造结果与失败原因；失败时原样上抛，不在这里改写错误文本。
	parser, constructErr := NewResaleAIOcrParser(config)
	if constructErr != nil {
		return nil, constructErr
	}
	parser.recorder = recorder
	return parser, nil
}

// effectiveMaxTokens 返回本次面单识别生效的生成上限；字段非正时回落到生产默认值，避免零值结构体发出非法请求。
func (p *ResaleAIOcrParser) effectiveMaxTokens() int {
	if p.maxTokens <= 0 {
		return ResaleAIOcrParserMaxTokens
	}
	return p.maxTokens
}

// RecognizeShippingLabel 返回面单图片的运单号与承运商建议；images 为空时返回应用层 ValidationError。
// userID 是发起识别的用户，只用于按该用户身份受控读取敏感 AI 配置并留下访问审计，不参与任何业务判断。
// 本方法不读写订单、不改发货门禁、不确认发货；返回值恒视为表单建议，最终提交须由使用者核对后完成。
// 未配置视觉模型或调用失败时返回错误，由应用层映射 502；任何错误信息都不包含 API 密钥、图片字节或模型原文。
func (p *ResaleAIOcrParser) RecognizeShippingLabel(ctx context.Context, userID int64, images []resaleapp.VisionImage) (resaleapp.ShippingLabelOCR, error) {
	if p == nil || p.config == nil || p.newHTTPClient == nil {
		// 未装配不记账：此时既没有使用者归属也没有模型名，记账只会产生一条无法统计的废行。
		return resaleapp.ShippingLabelOCR{}, errors.New("面单识别适配器未初始化")
	}
	if len(images) == 0 {
		// 空图片列表是输入校验失败，发生在读取配置之前，不记账也不发请求。
		return resaleapp.ShippingLabelOCR{}, &resaleapp.ValidationError{Message: "面单图片至少提供一张"}
	}
	// imageErr 是图片数量、字节与 MIME 校验的失败原因；校验发生在配置读取之前，不记账。
	if imageErr := validateResaleVisionImages(images); imageErr != nil {
		// 图片校验失败发生在配置读取之前，不记账也不发请求。
		return resaleapp.ShippingLabelOCR{}, imageErr
	}
	// outcome、callErr 保存已完成请求与正文提取的调用结果及失败原因；配置与请求失败已在此记账。
	outcome, callErr := executeResaleVisionCall(ctx, p.newHTTPClient, p.config, p.recorder, recordResaleAIOcrUsage, userID, "面单识别", resaleVisionCallInput{
		systemPrompt: resaleShippingLabelOCRSystemPrompt,
		images:       images,
		maxTokens:    p.effectiveMaxTokens(),
	}, p.budgetGate)
	if callErr != nil {
		return resaleapp.ShippingLabelOCR{}, callErr
	}
	// payload 保存解析后的面单识别载荷；模型正文不是结构化字段属于解码失败，token 按 0 记账以保持失败口径一致。
	var payload resaleShippingLabelOCrPayload
	// decodeErr 是模型正文解析为面单载荷的失败原因；解析失败按 0 token 记解码失败。
	if decodeErr := decodeResaleVisionJSON(outcome.content, &payload); decodeErr != nil {
		recordResaleAIOcrUsage(ctx, p.recorder, userID, outcome.normalizedURL, outcome.normalizedModel, resaleAIChatUsage{}, outcome.durationMS, resaleAIErrorKindDecode)
		return resaleapp.ShippingLabelOCR{}, decodeErr
	}
	// 成功记账：errorKind 传空串即表示成功，token 取自上游用量（上游未返回 usage 时三项均为 0）。
	recordResaleAIOcrUsage(ctx, p.recorder, userID, outcome.normalizedURL, outcome.normalizedModel, outcome.usage, outcome.durationMS, "")
	return normalizeResaleShippingLabelOCR(payload), nil
}

// normalizeResaleShippingLabelOCR 把模型载荷归一为应用层面单建议：字段裁剪、置信收敛、提示去断言并强制标记建议。
// 返回结构不含任何订单状态或发货确认字段，且 IsSuggestion 恒为 true；最终人工核对提示由应用层服务追加。
func normalizeResaleShippingLabelOCR(payload resaleShippingLabelOCrPayload) resaleapp.ShippingLabelOCR {
	return resaleapp.ShippingLabelOCR{
		TrackingNo:   clipResaleField(strings.TrimSpace(payload.TrackingNo), maxResaleOcrTrackingNoRunes),
		Carrier:      clipResaleField(strings.TrimSpace(payload.Carrier), maxResaleOcrCarrierRunes),
		Confidence:   normalizeResaleConfidence(payload.Confidence),
		Notes:        normalizeResaleNotes(payload.Notes),
		IsSuggestion: true,
	}
}

// 编译期确认面单识别适配器满足应用层定义的面单 OCR 端口。
var _ resaleapp.ShippingLabelOCRParser = (*ResaleAIOcrParser)(nil)
