package resale

import (
	"context"
	"errors"
	"strings"
)

// 快递面单 OCR 的文本上限与固定核对提示。
// OCR 结果只回填物流表单草稿：不读写订单、不改 physical_shipment_gate 门禁、不自动确认发货。
const (
	// maxVisionTrackingNoRunes 是运单号建议的字符上限，覆盖常见快递单号长度并留出人工修正空间。
	maxVisionTrackingNoRunes = 64
	// maxVisionCarrierRunes 是承运商建议的字符上限，与物流公司名称列宽保持同一量级。
	maxVisionCarrierRunes = 128
	// ocrConfirmationNote 是强制追加的核对提示：OCR 结果永远只是表单建议，提交仍由使用者确认。
	ocrConfirmationNote = "以上为面单识别建议，请人工核对单号与承运商后点击提交"
)

// ShippingLabelOCR 是模型对快递面单或揽收截图给出的识别建议。
// 本结构只承载单号与承运商文本及置信标记，不代表任何物流提交事实，也不解除任何发货门禁。
type ShippingLabelOCR struct {
	// TrackingNo 是识别出的运单号建议；无法识别时为空串，必须人工抄录。
	TrackingNo string
	// Carrier 是识别出的承运商建议；无法识别时为空串，由使用者选择。
	Carrier string
	// Confidence 是字段名到置信度的映射，取值只能是 high、medium、low；缺省视为 low。
	Confidence map[string]string
	// Notes 是待人工核对的提示，包含图像清晰度与不确定项。
	Notes []string
	// IsSuggestion 恒为 true，表示这是表单建议而不是已提交的发货事实；服务层会强制置真。
	IsSuggestion bool
}

// ShippingLabelOCRParser 是快递面单 OCR 的模型端口，由本包（消费者）定义。
// 实现方只负责把面单图片交给管理员配置的视觉模型并归一化为运单号与承运商建议，
// 不得读写订单、不得确认发货、不得修改物理发货门禁。
type ShippingLabelOCRParser interface {
	// RecognizeShippingLabel 返回面单图片的运单号与承运商建议；images 必须非空且已通过 MIME 白名单校验。
	// userID 用于按该用户身份受控读取敏感 AI 配置并留下访问审计。
	RecognizeShippingLabel(ctx context.Context, userID int64, images []VisionImage) (ShippingLabelOCR, error)
}

// ShippingLabelOCRService 编排快递面单 OCR：校验并读取图片、调用 OCR 端口、强制建议标记与核对提示。
//
// 边界说明：
//  1. 本服务不持有订单仓储，也不读写任何订单或物流记录，只返回可回填表单草稿的建议。
//  2. 不修改 physical_shipment_gate，不自动确认发货；使用者核对后仍需走既有保存流程提交。
//  3. 图片读取与模型调用按调用方顺序逐张、单次执行，不重试、不并发、不缓存图片字节。
type ShippingLabelOCRService struct {
	// images 按用户归属读取图片库字节。
	images VisionImageSource
	// parser 调用视觉模型并归一化面单识别建议。
	parser ShippingLabelOCRParser
}

// NewShippingLabelOCRService 构造快递面单 OCR 服务并校验必需端口。
// images 与 parser 任一为 nil 都返回错误，避免半构造对象被使用。
func NewShippingLabelOCRService(images VisionImageSource, parser ShippingLabelOCRParser) (*ShippingLabelOCRService, error) {
	if images == nil || parser == nil {
		return nil, errors.New("面单 OCR 依赖端口不能为空")
	}
	return &ShippingLabelOCRService{images: images, parser: parser}, nil
}

// RecognizeShippingLabel 识别给定图片中的运单号与承运商建议。
// 校验顺序固定：先归一化图片主键（空或超限返回 ValidationError），再逐张读取并校验图片内容，最后调用 OCR 端口。
// 本方法不读写订单、不改门禁；返回值恒满足 IsSuggestion=true 且 Notes 含人工核对提示。
func (s *ShippingLabelOCRService) RecognizeShippingLabel(ctx context.Context, userID int64, imageIDs []int64) (ShippingLabelOCR, error) {
	if s == nil || s.images == nil || s.parser == nil {
		return ShippingLabelOCR{}, errors.New("面单 OCR 服务未初始化")
	}
	// normalizedIDs、idsErr 保存归一化后的图片主键与校验失败原因。
	normalizedIDs, idsErr := normalizeVisionImageIDs(imageIDs, "面单图片")
	if idsErr != nil {
		return ShippingLabelOCR{}, idsErr
	}
	// loadedImages、loadErr 保存按主键顺序读取的图片与读取失败原因。
	loadedImages, loadErr := loadVisionImages(ctx, s.images, userID, normalizedIDs)
	if loadErr != nil {
		return ShippingLabelOCR{}, loadErr
	}
	// result、parseErr 保存 OCR 端口的识别建议与失败原因。
	result, parseErr := s.parser.RecognizeShippingLabel(ctx, userID, loadedImages)
	if parseErr != nil {
		return ShippingLabelOCR{}, parseErr
	}
	return normalizeShippingLabelOCR(result), nil
}

// normalizeShippingLabelOCR 收敛模型返回的面单识别建议：字段裁剪、置信标记收敛、提示去断言并强制标记建议。
// 无论模型返回什么，IsSuggestion 都必须为 true，且必须包含人工核对提示。
// result 是 OCR 端口返回的原始建议；返回值是可直接回填表单草稿的建议。
func normalizeShippingLabelOCR(result ShippingLabelOCR) ShippingLabelOCR {
	// normalized 是逐字段收敛后的面单建议；不包含任何已提交或已确认字段。
	normalized := ShippingLabelOCR{
		TrackingNo:   clipVisionRunes(strings.TrimSpace(result.TrackingNo), maxVisionTrackingNoRunes),
		Carrier:      clipVisionRunes(strings.TrimSpace(result.Carrier), maxVisionCarrierRunes),
		Confidence:   normalizeVisionConfidence(result.Confidence),
		Notes:        normalizeVisionNotes(result.Notes),
		IsSuggestion: true,
	}
	normalized.Notes = appendVisionNote(normalized.Notes, ocrConfirmationNote)
	return normalized
}
