package resale

import (
	"context"
	"errors"
	"strings"
)

// 验货视觉预填的文本上限与固定核对提示。
// 预填结果只作为使用者核对清单：不写库、不改门禁、不自动通过，最终结论仍由 AddInspection 提交。
const (
	// maxVisionAppearanceRunes 是外观建议的字符上限，与验货瑕疵说明列宽保持同一量级。
	maxVisionAppearanceRunes = 2000
	// maxVisionDefectsRunes 是疑似瑕疵清单的字符上限，与验货瑕疵说明列宽保持同一量级。
	maxVisionDefectsRunes = 2000
	// maxVisionAccessoriesRunes 是配件建议的字符上限，与验货配件列宽保持一致。
	maxVisionAccessoriesRunes = 2000
	// maxVisionSerialNoRunes 是序列号建议的字符上限，与验货序列号列宽保持一致。
	maxVisionSerialNoRunes = 128
	// maxVisionNotes 是视觉预填提示的条数上限，避免模型把提示当成正文倾倒。
	maxVisionNotes = 20
	// maxVisionNoteRunes 是单条视觉预填提示的字符上限。
	maxVisionNoteRunes = 200
	// visionPrefillConfirmationNote 是强制追加的核对提示：预填建议永远不等于验货结论。
	visionPrefillConfirmationNote = "以上为视觉预填建议，非验货结论，最终通过或不通过须人工核对后提交"

	// visionConfidenceHigh 表示模型对字段有画面直接依据时的置信标记。
	visionConfidenceHigh = "high"
	// visionConfidenceMedium 表示模型依据画面上下文推断时的置信标记。
	visionConfidenceMedium = "medium"
	// visionConfidenceLow 表示模型不确定或无法辨认时的置信标记；低置信必须人工核对。
	visionConfidenceLow = "low"
)

// visionAssertionKeywords 是模型提示中不允许出现的主观断言片段。
// 与选品解析保持同一份中文断言表：命中即整条丢弃并改写为中性提示，
// 避免把「正品」「成色良好」这类结论展示给使用者；建议文本字段是画面描述，不受此规则约束。
var visionAssertionKeywords = []string{
	"正品", "假的", "高仿", "假货", "保证真", "支持鉴定",
	"成色良好", "成色极佳", "九九新", "九五新", "全新未拆", "无瑕疵", "无暗病",
}

// InspectionVisionPrefill 是模型对实拍图给出的验货预填建议。
// 本结构只承载建议文本与置信标记，不包含任何通过/不通过的结论字段：
// 结论只能由使用者核对实物后通过 AddInspection 提交，视觉结果不得替代硬件检测。
type InspectionVisionPrefill struct {
	// Appearance 是外观描述建议，只描述可见外观，不对真实成色下结论。
	Appearance string
	// SuspectedDefects 是疑似瑕疵清单建议，供使用者逐项核对实物。
	SuspectedDefects string
	// Accessories 是画面中可见的配件清单建议，供与采购台账比对。
	Accessories string
	// SerialNo 是画面中可辨认的序列号建议；无法辨认时为空串，必须人工抄录。
	SerialNo string
	// Confidence 是字段名到置信度的映射，取值只能是 high、medium、low；缺省视为 low。
	Confidence map[string]string
	// Notes 是待人工核对的提示，包含视觉局限与不确定项。
	Notes []string
	// IsPrefillSuggestion 恒为 true，表示这是预填建议而不是验货结论；服务层会强制置真。
	IsPrefillSuggestion bool
}

// InspectionVisionParser 是验货视觉预填的模型端口，由本包（消费者）定义。
// 实现方只负责把已校验的实拍图交给管理员配置的视觉模型并归一化为预填建议，
// 不得写库、不得改验货门禁、不得返回通过或不通过的结论。
type InspectionVisionParser interface {
	// PrefillInspection 返回该用户名下实拍图的验货预填建议；images 必须非空且已通过 MIME 白名单校验。
	// userID 用于按该用户身份受控读取敏感 AI 配置并留下访问审计。
	PrefillInspection(ctx context.Context, userID int64, images []VisionImage) (InspectionVisionPrefill, error)
}

// InspectionVisionService 编排验货视觉预填：校验采购单归属、读取并校验实拍图、调用视觉端口。
//
// 边界说明：
//  1. 不写任何数据库表、不修改验货门禁、不自动提交 AddInspection，也不生成通过结论。
//  2. 所有返回值都显式标记为预填建议，并追加人工核对提示；上游失败原样上抛，由传输层映射 502。
//  3. 图片读取与模型调用按调用方顺序逐张、单次执行，不重试、不并发、不缓存图片字节。
type InspectionVisionService struct {
	// purchases 校验采购单归属，防止为不存在的采购单生成预填建议。
	purchases PurchaseRepository
	// images 按用户归属读取图片库字节。
	images VisionImageSource
	// parser 调用视觉模型并归一化预填建议。
	parser InspectionVisionParser
}

// NewInspectionVisionService 构造验货视觉预填服务并校验必需端口。
// purchases、images 与 parser 任一为 nil 都返回错误，避免半构造对象被使用。
func NewInspectionVisionService(purchases PurchaseRepository, images VisionImageSource, parser InspectionVisionParser) (*InspectionVisionService, error) {
	if purchases == nil || images == nil || parser == nil {
		return nil, errors.New("验货视觉预填依赖端口不能为空")
	}
	return &InspectionVisionService{purchases: purchases, images: images, parser: parser}, nil
}

// PrefillInspection 为指定采购单生成验货视觉预填建议。
// 校验顺序固定：先校验采购单归属（不存在或不属于该用户返回 ErrPurchaseNotFound），
// 再归一化图片主键（空或超限返回 ValidationError），再逐张读取并校验图片内容，最后调用视觉端口。
// 本方法不写库、不改门禁；返回值恒满足 IsPrefillSuggestion=true 且 Notes 含人工核对提示。
func (s *InspectionVisionService) PrefillInspection(ctx context.Context, userID, purchaseID int64, imageIDs []int64) (InspectionVisionPrefill, error) {
	if s == nil || s.purchases == nil || s.images == nil || s.parser == nil {
		return InspectionVisionPrefill{}, errors.New("验货视觉预填服务未初始化")
	}
	// _, purchaseErr 保存采购单归属校验的失败原因；采购单必须先存在才能为其预填。
	if _, purchaseErr := s.purchases.Get(ctx, userID, purchaseID); purchaseErr != nil {
		return InspectionVisionPrefill{}, purchaseErr
	}
	// normalizedIDs、idsErr 保存归一化后的图片主键与校验失败原因。
	normalizedIDs, idsErr := normalizeVisionImageIDs(imageIDs, "验货图片")
	if idsErr != nil {
		return InspectionVisionPrefill{}, idsErr
	}
	// loadedImages、loadErr 保存按主键顺序读取的图片与读取失败原因。
	loadedImages, loadErr := loadVisionImages(ctx, s.images, userID, normalizedIDs)
	if loadErr != nil {
		return InspectionVisionPrefill{}, loadErr
	}
	// prefill、parseErr 保存视觉端口的预填建议与失败原因。
	prefill, parseErr := s.parser.PrefillInspection(ctx, userID, loadedImages)
	if parseErr != nil {
		return InspectionVisionPrefill{}, parseErr
	}
	return normalizeInspectionVisionPrefill(prefill), nil
}

// normalizeInspectionVisionPrefill 收敛模型返回的预填建议：字段裁剪、置信标记收敛、提示去断言并强制标记建议。
// 无论模型返回什么，IsPrefillSuggestion 都必须为 true，且必须包含人工核对提示。
// prefill 是模型端口返回的原始建议；返回值是可直接展示给使用者的预填建议。
func normalizeInspectionVisionPrefill(prefill InspectionVisionPrefill) InspectionVisionPrefill {
	// normalized 是逐字段收敛后的预填建议；结论字段不存在，因此不可能被模型伪造为通过。
	normalized := InspectionVisionPrefill{
		Appearance:          clipVisionRunes(strings.TrimSpace(prefill.Appearance), maxVisionAppearanceRunes),
		SuspectedDefects:    clipVisionRunes(strings.TrimSpace(prefill.SuspectedDefects), maxVisionDefectsRunes),
		Accessories:         clipVisionRunes(strings.TrimSpace(prefill.Accessories), maxVisionAccessoriesRunes),
		SerialNo:            clipVisionRunes(strings.TrimSpace(prefill.SerialNo), maxVisionSerialNoRunes),
		Confidence:          normalizeVisionConfidence(prefill.Confidence),
		Notes:               normalizeVisionNotes(prefill.Notes),
		IsPrefillSuggestion: true,
	}
	normalized.Notes = appendVisionNote(normalized.Notes, visionPrefillConfirmationNote)
	return normalized
}

// normalizeVisionConfidence 收敛置信标记：只有 high 与 medium 原样保留，其他一律归为 low。
// raw 是模型返回的字段名到置信标记映射；空输入返回空 map，避免向调用方传 nil。
func normalizeVisionConfidence(raw map[string]string) map[string]string {
	// normalized 保存收敛后的置信标记。
	normalized := make(map[string]string, len(raw))
	// field、level 分别是当前遍历的字段名与模型给出的置信标记。
	for field, level := range raw {
		// key 是去除首尾空白后的字段名。
		key := strings.TrimSpace(field)
		if key == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(level)) {
		case visionConfidenceHigh:
			normalized[key] = visionConfidenceHigh
		case visionConfidenceMedium:
			normalized[key] = visionConfidenceMedium
		default:
			normalized[key] = visionConfidenceLow
		}
	}
	return normalized
}

// normalizeVisionNotes 收敛模型提示：丢弃空提示与含主观断言的提示、裁剪单条长度并限制总条数。
// 命中主观断言时改写为一条中性提示，保证使用者看到的永远是需要人工核对的口吻。
// raw 是模型返回的提示列表；返回值是收敛后的提示列表。
func normalizeVisionNotes(raw []string) []string {
	// notes 保存收敛后的提示，容量按上限预留。
	notes := make([]string, 0, maxVisionNotes)
	// droppedAssertion 记录是否丢弃过含主观断言的模型提示。
	droppedAssertion := false
	// note 是当前遍历的模型提示原文。
	for _, note := range raw {
		if len(notes) >= maxVisionNotes {
			break
		}
		// trimmed 是去除首尾空白后的提示。
		trimmed := strings.TrimSpace(note)
		if trimmed == "" {
			continue
		}
		if visionNoteHasAssertion(trimmed) {
			droppedAssertion = true
			continue
		}
		notes = append(notes, clipVisionRunes(trimmed, maxVisionNoteRunes))
	}
	if droppedAssertion {
		notes = appendVisionNote(notes, "模型提示含主观判断，已忽略，待人工核对")
	}
	return notes
}

// appendVisionNote 在未达条数上限时追加一条本地提示；已满时丢弃，保证总数不超上限。
// notes 是已有提示列表；note 是待追加提示；返回值是追加后的提示列表。
func appendVisionNote(notes []string, note string) []string {
	if len(notes) >= maxVisionNotes {
		return notes
	}
	return append(notes, clipVisionRunes(note, maxVisionNoteRunes))
}

// visionNoteHasAssertion 判断提示是否包含不允许出现的主观断言片段。
// note 是待检查提示；命中任一断言关键词时返回 true，调用方据此丢弃或改写该提示。
func visionNoteHasAssertion(note string) bool {
	// keyword 是当前比对的主观断言片段。
	for _, keyword := range visionAssertionKeywords {
		if strings.Contains(note, keyword) {
			return true
		}
	}
	return false
}

// clipVisionRunes 按 Unicode 字符截断文本，避免外部文本切出半个多字节字符。
// value 是待裁剪文本；limit 是字符上限，非正时不截断；返回值是裁剪后的文本。
func clipVisionRunes(value string, limit int) string {
	if limit <= 0 {
		return value
	}
	// runes 是按字符边界切分的文本序列。
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
