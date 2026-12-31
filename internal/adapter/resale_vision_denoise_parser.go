package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	resaleapp "xianyu-go/internal/application/resale"
)

// 行情样本去噪的固定取值与字段上限。
const (
	// ResaleAIDenoiseParserMaxTokens 限制单次行情去噪生成的 token 上限；每条样本约 20 token，30 条样本足够输出全部判定。
	ResaleAIDenoiseParserMaxTokens = 1200
	// maxResaleDenoiseReasonRunes 是单条剔除理由的字符上限，与提示中的中文理由长度相称。
	maxResaleDenoiseReasonRunes = 200
	// maxResaleDenoiseTitleRunes 是单条样本标题、成色与关键词在提示行内的字符上限，防止超长标题撑爆单次输入。
	maxResaleDenoiseTitleRunes = 120
)

// resaleDenoisePayload 支持模型给出的逐条判定数组；空数组或缺失时由落地校验拒绝，绝不当作全部保留。
// 单独包装一层是为了让解码失败与落地校验错误都能明确指向 verdicts 字段。
type resaleDenoisePayload struct {
	// Verdicts 是模型给出的逐条样本去噪判定。
	Verdicts []resaleDenoiseVerdict `json:"verdicts"`
}

// resaleDenoiseVerdict 是模型对单条行情样本的判定；SampleID 与 Keep 用 RawMessage 兼容数字/字符串与布尔/字符串形状。
type resaleDenoiseVerdict struct {
	// SampleID 是模型回填的样本主键，必须与入参样本逐条对应，禁止伪造或遗漏。
	SampleID json.RawMessage `json:"sampleId"`
	// Keep 是模型给出的保留标记；兼容布尔值与「保留/剔除」这类字符串，无法识别时直接拒绝。
	Keep json.RawMessage `json:"keep"`
	// Reason 是模型给出的中文剔除理由；为空时按 Keep 补默认中文理由。
	Reason string `json:"reason"`
}

// resaleDenoiseSystemPrompt 是行情样本去噪的系统提示词。
// 只做逐条保留或剔除判断并给出中文理由，不编造样本、不改写样本、不计算价格；样本 ID 只能原样取自入参。
const resaleDenoiseSystemPrompt = `你是二手交易行情样本去噪助手。用户会提供一批已抓取的行情样本，每条样本包含 id、标题、价格、运费、包邮标记、成色、想要人数与已售数量。
你的唯一任务是逐条判断该样本是否应作为有效行情样本保留，只输出一个 JSON 对象，不要输出任何解释、前后缀或代码块标记。

输出字段：
- verdicts：数组，每个元素包含 sampleId、keep、reason 三个字段：
  - sampleId：数字，必须原样取自入参样本的 id，不得伪造、不得遗漏、不得重复
  - keep：布尔，true 表示保留为有效行情样本，false 表示作为噪声剔除
  - reason：字符串，中文理由，keep=false 时写明噪声类别

必须剔除的噪声类别：
- 配件：只卖配件、保护壳、贴膜、充电器、数据线、支架等非主机商品
- 壳膜：标题或成色写明仅售壳膜或模型壳
- 坏机：标明坏机、不开机、进水、碎屏、爆屏、换屏、主板故障等故障机
- 锁机：标明有锁、ID 锁、监管锁、账号锁、无法退 ID 等受限设备
- 求购贴：求购、回收、急收、收购、求一台这类非在售信息
- 不匹配配置：标题配置与关键词明显不符或明显是其他容量、版本、型号
- 缺价：价格缺失或明显不是有效价格

硬性边界：
1. 每条入参样本必须恰好对应一条 verdict，sampleId 必须与入参 id 完全一致；不得遗漏、不得重复、不得编造不存在的 id。
2. reason 必须使用中文，keep=true 时可以为空或写保留理由。
3. 只做分类判断，不推测真实成交价，不修改样本内容，不依赖外部信息。`

// ResaleAIDenoiseParser 通过管理员配置的文本模型完成行情样本 AI 去噪。
// 本适配器只读调用方传入的已落库样本，不发起平台请求、不改写样本、不落库；
// 模型失败或输入非法时返回错误，由应用层走确定性规则降级。
type ResaleAIDenoiseParser struct {
	// newHTTPClient 允许测试替换端点客户端；生产使用受信任端点策略。
	newHTTPClient func(baseURL string) (*http.Client, error)
	// config 读取 AI 端点、密钥与模型名；生产从系统设置读取，审计资源名为 resale_market_denoise。
	config AIConfigReader
	// maxTokens 限制单次去噪生成的 token 上限。
	maxTokens int
	// recorder 追加转卖 AI 用量摘要；nil 表示不记账，去噪行为与未接入记账时逐字一致。
	// 记账是纯旁路：写入失败只丢弃该错误，绝不把一次成功的去噪翻成错误返回。
	recorder ResaleAIUsageRecorder
	// budgetGate 在模型请求前预留并在请求返回后结算用户预算；nil 表示不受限。
	budgetGate *ResaleAIBudgetGate
}

// NewResaleAIDenoiseParser 构造行情去噪适配器；config 为 nil 时立即返回错误，避免半构造对象被使用。
// 生产使用 netguard 受信任端点策略：地址由管理员配置并负责，出站仍受统一超时与响应体上限约束。
func NewResaleAIDenoiseParser(config AIConfigReader) (*ResaleAIDenoiseParser, error) {
	if config == nil {
		return nil, errors.New("行情去噪依赖 AI 配置读取端口不能为空")
	}
	return &ResaleAIDenoiseParser{
		newHTTPClient: newResaleVisionHTTPClient,
		config:        config,
		maxTokens:     ResaleAIDenoiseParserMaxTokens,
	}, nil
}

// NewResaleAIDenoiseParserWithRecorder 构造带用量记账的行情去噪适配器。
// config 与 recorder 任一为 nil 时立即返回错误，避免半构造对象被使用。
// 内部先走 NewResaleAIDenoiseParser 再装 recorder，保证两条构造路径的默认值完全一致。
func NewResaleAIDenoiseParserWithRecorder(config AIConfigReader, recorder ResaleAIUsageRecorder) (*ResaleAIDenoiseParser, error) {
	if recorder == nil {
		return nil, errors.New("行情去噪依赖 AI 用量记账端口不能为空")
	}
	// parser、constructErr 保存基础解析器的构造结果与失败原因；失败时原样上抛，不在这里改写错误文本。
	parser, constructErr := NewResaleAIDenoiseParser(config)
	if constructErr != nil {
		return nil, constructErr
	}
	parser.recorder = recorder
	return parser, nil
}

// effectiveMaxTokens 返回本次行情去噪生效的生成上限；字段非正时回落到生产默认值，避免零值结构体发出非法请求。
func (p *ResaleAIDenoiseParser) effectiveMaxTokens() int {
	if p.maxTokens <= 0 {
		return ResaleAIDenoiseParserMaxTokens
	}
	return p.maxTokens
}

// DenoiseSamples 返回与入参样本逐条对应的保留或剔除判定；samples 为空或超过单批上限时返回 ValidationError。
// userID 是发起去噪的用户，只用于按该用户身份受控读取敏感 AI 配置并留下访问审计，不参与任何业务判断。
// 本方法只读已传入的本地样本，不发平台请求、不改写样本、不落库；模型返回缺项、重复或未知 id 时返回非法内容错误。
// 任何错误信息都不包含 API 密钥、提示词、样本原文或模型正文。
func (p *ResaleAIDenoiseParser) DenoiseSamples(ctx context.Context, userID int64, samples []resaleapp.MarketSample) ([]resaleapp.MarketSampleVerdict, error) {
	if p == nil || p.config == nil || p.newHTTPClient == nil {
		// 未装配不记账：此时既没有使用者归属也没有模型名，记账只会产生一条无法统计的废行。
		return nil, errors.New("行情去噪适配器未初始化")
	}
	if len(samples) == 0 {
		// 空样本列表是输入校验失败，发生在读取配置之前，不记账也不发请求。
		return nil, &resaleapp.ValidationError{Message: "行情样本至少提供一条"}
	}
	if len(samples) > resaleapp.MaxMarketDenoiseSamples {
		// 超单批上限同样是输入校验失败，绝不循环补样本或二次抓取；发生在读取配置之前，不记账也不发请求。
		return nil, &resaleapp.ValidationError{Message: fmt.Sprintf("单次行情去噪最多 %d 条样本", resaleapp.MaxMarketDenoiseSamples)}
	}
	// userText 是喂给模型的样本清单；只包含用于判断噪声的非敏感字段。
	userText := buildResaleDenoiseUserText(samples)
	// outcome、callErr 保存已完成请求与正文提取的调用结果及失败原因；配置与请求失败已在此记账。
	outcome, callErr := executeResaleVisionCall(ctx, p.newHTTPClient, p.config, p.recorder, recordResaleAIDenoiseUsage, userID, "行情去噪", resaleVisionCallInput{
		systemPrompt: resaleDenoiseSystemPrompt,
		userText:     userText,
		maxTokens:    p.effectiveMaxTokens(),
	}, p.budgetGate)
	if callErr != nil {
		return nil, callErr
	}
	// payload 保存解析后的去噪载荷；模型正文不是结构化字段属于解码失败，token 按 0 记账以保持失败口径一致。
	var payload resaleDenoisePayload
	// decodeErr 是模型正文解析为去噪载荷的失败原因；解析失败按 0 token 记解码失败。
	if decodeErr := decodeResaleVisionJSON(outcome.content, &payload); decodeErr != nil {
		recordResaleAIDenoiseUsage(ctx, p.recorder, userID, outcome.normalizedURL, outcome.normalizedModel, resaleAIChatUsage{}, outcome.durationMS, resaleAIErrorKindDecode)
		return nil, decodeErr
	}
	// verdicts、normalizeErr 保存通过落地校验的逐条判定与校验失败原因。
	verdicts, normalizeErr := normalizeResaleDenoiseVerdicts(payload.Verdicts, samples)
	if normalizeErr != nil {
		// 落地校验拒绝（缺项、重复、未知 id 或字段形状非法）属于内容不合法，与解码失败区分开。
		recordResaleAIDenoiseUsage(ctx, p.recorder, userID, outcome.normalizedURL, outcome.normalizedModel, resaleAIChatUsage{}, outcome.durationMS, resaleAIErrorKindInvalidContent)
		return nil, normalizeErr
	}
	// 成功记账：errorKind 传空串即表示成功，token 取自上游用量（上游未返回 usage 时三项均为 0）。
	recordResaleAIDenoiseUsage(ctx, p.recorder, userID, outcome.normalizedURL, outcome.normalizedModel, outcome.usage, outcome.durationMS, "")
	return verdicts, nil
}

// buildResaleDenoiseUserText 构造喂给模型的行情样本清单；只包含可用于噪声判定的非敏感字段。
// samples 是已通过数量与内容校验的样本列表；返回按入参顺序排列的逐行文本。
func buildResaleDenoiseUserText(samples []resaleapp.MarketSample) string {
	// lines 保存每条样本对应的格式化文本行。
	lines := make([]string, 0, len(samples))
	// sample 是当前遍历的行情样本。
	for _, sample := range samples {
		lines = append(lines, resaleDenoiseSampleLine(sample))
	}
	return "请逐条判断以下行情样本（每行一条，id 即 sampleId）：\n" + strings.Join(lines, "\n") + "\n请输出 verdicts 数组，sampleId 必须与上面每行的 id 完全一致。"
}

// resaleDenoiseSampleLine 把单条行情样本格式化为喂给模型的纯文本行，只包含可用于判断噪声的非敏感字段。
// sample 是已落库样本；行内不包含卖家标识、详情地址、图片地址或任何凭证。
// 返回值形如「id=123 title=... priceYuan=199 shippingYuan=0 freeShipping=true condition=... want=1 sold=0 keyword=...」。
func resaleDenoiseSampleLine(sample resaleapp.MarketSample) string {
	// priceYuan 是样本在售价换算为元的文本；0 表示平台未给出价格。
	priceYuan := formatResaleYuanCents(sample.PriceCents)
	// shippingYuan 是样本运费换算为元的文本。
	shippingYuan := formatResaleYuanCents(sample.ShippingCents)
	return fmt.Sprintf(
		"id=%d title=%s priceYuan=%s shippingYuan=%s freeShipping=%t condition=%s want=%d sold=%d keyword=%s",
		sample.ID,
		singleLineResaleText(sample.Title),
		priceYuan,
		shippingYuan,
		sample.FreeShipping,
		singleLineResaleText(sample.ConditionText),
		sample.WantCount,
		sample.SoldCount,
		singleLineResaleText(sample.Keyword),
	)
}

// formatResaleYuanCents 把以分为单位的金额格式化为元文本；负值按 0 处理，避免把异常样本喂成负数。
// cents 是金额（分）；返回值是去掉多余小数位的元文本。
func formatResaleYuanCents(cents int64) string {
	if cents <= 0 {
		return "0"
	}
	// whole 是整数部分的元数。
	whole := cents / 100
	// fraction 是小数部分的分数（0–99）。
	fraction := cents % 100
	if fraction == 0 {
		return fmt.Sprintf("%d", whole)
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%d.%02d", whole, fraction), "0"), ".")
}

// singleLineResaleText 把单行展示文本中的换行与制表符替换为空格并裁剪长度，避免提示词里出现注入式换行。
// value 是原始文本；返回值是去除空白控制字符后的单行文本。
func singleLineResaleText(value string) string {
	// cleaned 保存替换换行与制表符后的文本。
	cleaned := strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(strings.TrimSpace(value))
	// clipped 是裁剪后的单行文本；这里只关心长度，不关心是否被裁剪。
	clipped, _ := clipResaleRunes(cleaned, maxResaleDenoiseTitleRunes)
	return clipped
}

// normalizeResaleDenoiseVerdicts 把模型判定收敛为与入参样本顺序一致的列表，并校验逐条对应关系。
// raw 是模型返回的判定列表；samples 是本次入参样本。
// 缺项、重复、未知 id、无法解析的 sampleId/keep 都返回带 invalid_content 阶段标签的错误，绝不猜测默认值。
// reason 按字符上限裁剪；为空时按 keep 补默认中文理由。
func normalizeResaleDenoiseVerdicts(raw []resaleDenoiseVerdict, samples []resaleapp.MarketSample) ([]resaleapp.MarketSampleVerdict, error) {
	if len(raw) == 0 {
		return nil, newResaleAIStageError(resaleAIErrorKindInvalidContent, "行情去噪判定缺少 verdicts")
	}
	// byID 保存模型判定按样本主键索引后的结果；重复 id 会被下面直接拒绝。
	byID := make(map[int64]resaleapp.MarketSampleVerdict, len(raw))
	// verdict 是当前遍历的模型判定。
	for _, verdict := range raw {
		// sampleID、idErr 保存解析出的样本主键与解析失败原因。
		sampleID, idErr := parseResaleDenoiseSampleID(verdict.SampleID)
		if idErr != nil {
			return nil, idErr
		}
		// duplicated 表示该 sampleId 已在前面出现过，重复判定直接拒绝而不覆盖前一条。
		if _, duplicated := byID[sampleID]; duplicated {
			return nil, newResaleAIStageError(resaleAIErrorKindInvalidContent, "行情去噪判定存在重复的 sampleId")
		}
		// keep、keepErr 保存解析出的保留标记与解析失败原因。
		keep, keepErr := parseResaleDenoiseKeep(verdict.Keep)
		if keepErr != nil {
			return nil, keepErr
		}
		// reason 是裁剪后的中文理由；为空时按保留/剔除补默认理由。
		reason := clipResaleField(strings.TrimSpace(verdict.Reason), maxResaleDenoiseReasonRunes)
		if reason == "" {
			if keep {
				reason = "保留"
			} else {
				reason = "剔除"
			}
		}
		byID[sampleID] = resaleapp.MarketSampleVerdict{SampleID: sampleID, Keep: keep, Reason: reason}
	}
	if len(byID) != len(samples) {
		return nil, newResaleAIStageError(resaleAIErrorKindInvalidContent, "行情去噪判定与入参样本数量不一致")
	}
	// result 保存按入参样本顺序排列的判定，保证调用方按下标一一对应。
	result := make([]resaleapp.MarketSampleVerdict, 0, len(samples))
	// sample 是当前遍历的入参样本。
	for _, sample := range samples {
		// verdict、exists 保存该样本对应的判定与是否存在。
		verdict, exists := byID[sample.ID]
		if !exists {
			return nil, newResaleAIStageError(resaleAIErrorKindInvalidContent, "行情去噪判定缺少入参样本")
		}
		result = append(result, verdict)
	}
	return result, nil
}

// parseResaleDenoiseSampleID 解析模型给出的 sampleId：兼容 JSON 数字与数字字符串，其他形状一律拒绝。
// raw 是模型给出的原始字段值；返回值是样本主键与解析失败原因，失败原因带 invalid_content 阶段标签。
func parseResaleDenoiseSampleID(raw json.RawMessage) (int64, error) {
	if len(raw) == 0 {
		return 0, newResaleAIStageError(resaleAIErrorKindInvalidContent, "行情去噪判定缺少 sampleId")
	}
	// numericID 保存数字形状的解析结果。
	var numericID int64
	// numericErr 为空表示字段形状是 JSON 数字，直接走数字分支。
	if numericErr := json.Unmarshal(raw, &numericID); numericErr == nil {
		if numericID <= 0 {
			return 0, newResaleAIStageError(resaleAIErrorKindInvalidContent, "行情去噪判定的 sampleId 无效")
		}
		return numericID, nil
	}
	// textID 保存字符串形状的解析结果。
	var textID string
	// textErr 非空表示字段既不是数字也不是字符串，只能判为无法解析。
	if textErr := json.Unmarshal(raw, &textID); textErr != nil {
		return 0, newResaleAIStageError(resaleAIErrorKindInvalidContent, "行情去噪判定的 sampleId 无法解析")
	}
	// trimmedID 是去除首尾空白后的数字字符串。
	trimmedID := strings.TrimSpace(textID)
	if trimmedID == "" {
		return 0, newResaleAIStageError(resaleAIErrorKindInvalidContent, "行情去噪判定的 sampleId 为空")
	}
	// numericID 保存字符串解析为数字后的结果。
	if numericErr := json.Unmarshal([]byte(trimmedID), &numericID); numericErr != nil || numericID <= 0 {
		return 0, newResaleAIStageError(resaleAIErrorKindInvalidContent, "行情去噪判定的 sampleId 无法解析")
	}
	return numericID, nil
}

// parseResaleDenoiseKeep 解析模型给出的 keep：兼容 JSON 布尔与常见中文/英文布尔文本，其他形状一律拒绝。
// raw 是模型给出的原始字段值；返回值是保留标记与解析失败原因，失败原因带 invalid_content 阶段标签。
func parseResaleDenoiseKeep(raw json.RawMessage) (bool, error) {
	if len(raw) == 0 {
		return false, newResaleAIStageError(resaleAIErrorKindInvalidContent, "行情去噪判定缺少 keep")
	}
	// flag 保存布尔形状的解析结果。
	var flag bool
	// boolErr 为空表示字段形状是 JSON 布尔，直接采信该布尔值。
	if boolErr := json.Unmarshal(raw, &flag); boolErr == nil {
		return flag, nil
	}
	// text 保存字符串形状的解析结果。
	var text string
	// textErr 非空表示字段既不是布尔也不是字符串，只能判为无法解析。
	if textErr := json.Unmarshal(raw, &text); textErr != nil {
		return false, newResaleAIStageError(resaleAIErrorKindInvalidContent, "行情去噪判定的 keep 无法解析")
	}
	// normalized 是去除首尾空白并转小写后的文本。
	normalized := strings.ToLower(strings.TrimSpace(text))
	switch normalized {
	case "true", "yes", "1", "是", "保留", "keep":
		return true, nil
	case "false", "no", "0", "否", "剔除", "drop":
		return false, nil
	default:
		return false, newResaleAIStageError(resaleAIErrorKindInvalidContent, "行情去噪判定的 keep 无法解析")
	}
}

// 编译期确认行情去噪适配器满足应用层定义的去噪端口。
var _ resaleapp.MarketDenoiseParser = (*ResaleAIDenoiseParser)(nil)
