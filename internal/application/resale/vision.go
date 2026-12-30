package resale

import (
	"context"
	"errors"
	"fmt"
)

// 视觉链路的公共输入约束。
// 图片数量与主键上限复用验货常量，保证「验货录入」与「视觉预填/面单 OCR」使用同一套图片库口径。
const (
	// visionImageMimePNG 是视觉链路允许的 PNG MIME 类型。
	visionImageMimePNG = "image/png"
	// visionImageMimeJPEG 是视觉链路允许的 JPEG MIME 类型。
	visionImageMimeJPEG = "image/jpeg"
	// visionImageMimeGIF 是视觉链路允许的 GIF MIME 类型。
	visionImageMimeGIF = "image/gif"
	// visionImageMimeWebP 是视觉链路允许的 WebP MIME 类型。
	visionImageMimeWebP = "image/webp"
	// visionImageMaxBytes 是单张输入图片的字节上限，与图片库单张上传上限（10 MiB）对齐。
	visionImageMaxBytes = 10 << 20
)

// ErrImageNotFound 表示图片不存在或不属于当前用户。
// 由图片读取适配器在底层返回「图片不存在」时映射过来，传输层据此返回 404 而不是默认 500。
var ErrImageNotFound = errors.New("图片不存在")

// VisionImage 是一次视觉调用中单张输入图片的应用层表示。
// 字节只用于构造多模态请求，禁止写入日志、错误信息或任何对外输出。
type VisionImage struct {
	// ContentType 是经过字节嗅探与元数据一致性校验后的 MIME 类型，只能是 PNG、JPEG、GIF 或 WebP。
	ContentType string
	// Data 是图片原始字节；可能较大，只在上传请求的短暂生命周期内持有。
	Data []byte
}

// VisionImageSource 是按用户归属读取图片库字节的窄消费者端口。
// 实现方负责把图片库的「不存在或不属于该用户」映射成 ErrImageNotFound，
// 把空字节、超限、MIME 不在白名单或字节与声明不一致映射成 ValidationError。
type VisionImageSource interface {
	// ImageContent 返回该用户名下单张图片的已校验内容。
	// 图片不存在或不属于该用户时返回 ErrImageNotFound；内容非法时返回 ValidationError。
	// 实现方不得在错误信息中回显图片字节、base64 或任何凭证。
	ImageContent(ctx context.Context, userID, imageID int64) (VisionImage, error)
}

// VisionCandidateParser 是多模态选品解析端口，由本包（消费者）定义。
// 实现方只负责把粘贴原文与实拍图交给管理员配置的视觉模型并归一化为 ParsedCandidate，
// 不得判断商品真伪或真实成色；未配置视觉模型或调用失败时由应用层降级为纯文本解析。
type VisionCandidateParser interface {
	// ParseCandidate 把原文与图片解析为结构化候选；rawText 去除首尾空白后为空且 images 也为空时返回 ValidationError。
	// images 允许为空，表示纯文本路径；rawText 允许为空，表示纯图路径；userID 用于按该用户身份受控读取敏感 AI 配置并留审计。
	ParseCandidate(ctx context.Context, userID int64, rawText string, images []VisionImage) (ParsedCandidate, error)
}

// normalizeVisionImageIDs 归一化并校验图片主键列表，要求至少一张图。
// 空列表、超过数量上限、非正或超上限主键都返回 ValidationError；label 是面向用户的图片类别名称。
// 主键去重与上限复用验货录入口径，保证「视觉预填/面单 OCR」与「验货录入」对同一组图片给出一致判断。
func normalizeVisionImageIDs(input []int64, label string) ([]int64, error) {
	// imageIDs、validationErr 保存去重后的图片主键集合与校验失败原因。
	imageIDs, validationErr := normalizeImageIDs(input, label)
	if validationErr != nil {
		return nil, validationErr
	}
	if len(imageIDs) == 0 {
		return nil, invalid(label + "至少提供一张图片")
	}
	return imageIDs, nil
}

// loadVisionImages 按图片主键顺序逐张读取并校验图片内容。
// imageIDs 必须已经通过 normalizeVisionImageIDs 或 normalizeImageIDs 校验。
// source 为 nil 时明确拒绝而不是静默跳过；任何一张读取失败都整体失败，不丢图降级后假装成功。
// 返回与入参顺序一致的已校验图片列表与失败原因；错误保留底层哨兵（例如 ErrImageNotFound）与 ValidationError 类型。
func loadVisionImages(ctx context.Context, source VisionImageSource, userID int64, imageIDs []int64) ([]VisionImage, error) {
	if source == nil {
		return nil, errors.New("视觉图片读取端口未初始化")
	}
	// images 保存按主键顺序读取到的图片，容量按入参数量预留。
	images := make([]VisionImage, 0, len(imageIDs))
	// imageID 是当前待读取的图片库主键。
	for _, imageID := range imageIDs {
		// image、readErr 保存单张图片内容与读取失败原因。
		image, readErr := source.ImageContent(ctx, userID, imageID)
		if readErr != nil {
			return nil, readErr
		}
		// 应用层再做一次最小防线：空字节与超过单张上限的图片绝不送入模型请求，适配器应已拦截。
		if len(image.Data) == 0 {
			return nil, invalid("图片内容为空")
		}
		if len(image.Data) > visionImageMaxBytes {
			return nil, invalid(fmt.Sprintf("单张图片不能超过 %d MiB", visionImageMaxBytes>>20))
		}
		// 应用层再确认一次 MIME 白名单：适配器已用字节嗅探归一，这里拦截未实现的端口实现或异常 MIME，
		// 避免把不受支持的图片类型拼进多模态请求后由上游返回难以理解的错误。
		if !validVisionImageMimeType(image.ContentType) {
			return nil, invalid("图片类型不受支持，仅支持 PNG、JPEG、GIF 或 WebP")
		}
		images = append(images, image)
	}
	return images, nil
}

// validVisionImageMimeType 判断 MIME 类型是否在视觉链路白名单内。
// mimeType 应已由适配器通过字节嗅探归一化。
func validVisionImageMimeType(mimeType string) bool {
	switch mimeType {
	case visionImageMimePNG, visionImageMimeJPEG, visionImageMimeGIF, visionImageMimeWebP:
		return true
	default:
		return false
	}
}
