package adapter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // 注册 GIF 解码器：DecodeConfig 只解析头部尺寸，不读取像素数据。
	_ "image/jpeg" // 注册 JPEG 解码器：DecodeConfig 只解析头部尺寸，不读取像素数据。
	_ "image/png"  // 注册 PNG 解码器：DecodeConfig 只解析头部尺寸，不读取像素数据。
	"net/http"
	"strings"

	libraryapp "xianyu-go/internal/application/library"
	resaleapp "xianyu-go/internal/application/resale"
)

// 视觉链路图片校验常量。
// 与图片库上传上限和买家图片解析上限对齐，防止超大图或恶意构造的图片撑爆模型请求与内存。
const (
	// resaleVisionMaxImagePixels 是 PNG/JPEG/GIF 允许的最大像素数（1600 万），对齐买家图片解析的量级。
	resaleVisionMaxImagePixels = int64(16_000_000)
	// resaleVisionImagePNG 是视觉链路允许的 PNG MIME 类型。
	resaleVisionImagePNG = "image/png"
	// resaleVisionImageJPEG 是视觉链路允许的 JPEG MIME 类型。
	resaleVisionImageJPEG = "image/jpeg"
	// resaleVisionImageGIF 是视觉链路允许的 GIF MIME 类型。
	resaleVisionImageGIF = "image/gif"
	// resaleVisionImageWebP 是视觉链路允许的 WebP MIME 类型；标准库没有 WebP 解码器，因此只做 MIME 与字节校验。
	resaleVisionImageWebP = "image/webp"
)

// resaleVisionLibraryImageSource 是图片库服务的窄端口，由本适配器（消费者）定义并保持最小。
// 只声明视觉链路真正用到的那一个方法：上传、删除、引用检查与视觉无关，依赖它们会把无关失败面带进模型链路。
type resaleVisionLibraryImageSource interface {
	// ImageContent 返回图片元数据与字节；图片不存在或不属于该用户时返回 libraryapp.ErrImageNotFound。
	// 字节只用于组装多模态请求，禁止写入日志、错误信息或任何对外输出。
	ImageContent(ctx context.Context, userID, id int64) (libraryapp.Image, []byte, error)
}

// ResaleVisionImageSource 把图片库服务适配为视觉链路的图片读取端口。
//
// 校验边界：
//  1. 图片不存在或不属于当前用户映射为 resaleapp.ErrImageNotFound（传输层据此返回 404）。
//  2. 空字节、超过图片库单张上限、字节嗅探 MIME 不在白名单、或嗅探结果与元数据声明不一致时返回 resaleapp.ValidationError。
//  3. PNG/JPEG/GIF 额外用标准库仅解析头部尺寸并限制像素总数；WebP 因标准库无解码器，只做 MIME 与字节校验。
//  4. 任何错误信息都不回显图片字节、base64 或凭证。
type ResaleVisionImageSource struct {
	// library 提供按用户归属读取图片元数据与字节的能力。
	library resaleVisionLibraryImageSource
}

// NewResaleVisionImageSource 构造视觉链路图片读取适配器；library 为 nil 时立即返回错误，避免半构造对象被使用。
func NewResaleVisionImageSource(library resaleVisionLibraryImageSource) (*ResaleVisionImageSource, error) {
	if library == nil {
		return nil, errors.New("视觉图片读取依赖图片库端口不能为空")
	}
	return &ResaleVisionImageSource{library: library}, nil
}

// ImageContent 按用户归属读取单张图片并完成 MIME、字节与像素校验。
// 返回值经过校验后只可能带有 PNG、JPEG、GIF 或 WebP 四种 MIME 之一；
// 图片不存在或不属于该用户时返回 resaleapp.ErrImageNotFound；内容非法时返回 resaleapp.ValidationError。
func (s *ResaleVisionImageSource) ImageContent(ctx context.Context, userID, imageID int64) (resaleapp.VisionImage, error) {
	if s == nil || s.library == nil {
		return resaleapp.VisionImage{}, errors.New("视觉图片读取适配器未初始化")
	}
	// meta、data、readErr 保存图片元数据、字节与读取失败原因。
	meta, data, readErr := s.library.ImageContent(ctx, userID, imageID)
	if readErr != nil {
		if errors.Is(readErr, libraryapp.ErrImageNotFound) {
			return resaleapp.VisionImage{}, resaleapp.ErrImageNotFound
		}
		return resaleapp.VisionImage{}, fmt.Errorf("读取视觉图片失败: %w", readErr)
	}
	// data 是图片原始字节；先做零字节与大小上限校验，再进入类型嗅探与像素解析。
	if len(data) == 0 {
		return resaleapp.VisionImage{}, &resaleapp.ValidationError{Message: "图片内容为空"}
	}
	if len(data) > libraryapp.MaxImageBytes {
		return resaleapp.VisionImage{}, &resaleapp.ValidationError{Message: fmt.Sprintf("单张图片不能超过 %d MiB", libraryapp.MaxImageBytes>>20)}
	}
	// detected 是实际字节嗅探出的 MIME 类型；以字节为准，不信任客户端或元数据声明的类型。
	detected := normalizeResaleVisionDetectedMime(http.DetectContentType(data))
	if detected == "" {
		return resaleapp.VisionImage{}, &resaleapp.ValidationError{Message: "图片内容为空"}
	}
	if !isResaleVisionAllowedMime(detected) {
		return resaleapp.VisionImage{}, &resaleapp.ValidationError{Message: "图片类型不受支持，仅支持 PNG、JPEG、GIF 或 WebP"}
	}
	// declared 是图片库入库时记录的内容类型；必须与实际字节一致，防止伪造扩展名或元数据缺失。
	declared := strings.ToLower(strings.TrimSpace(meta.ContentType))
	if declared != detected {
		return resaleapp.VisionImage{}, &resaleapp.ValidationError{Message: "图片类型与内容不一致"}
	}
	if detected != resaleVisionImageWebP {
		// config、format、decodeErr 保存仅解析头部得到的图片尺寸、命中的解码格式名与解析失败原因。
		config, format, decodeErr := image.DecodeConfig(bytes.NewReader(data))
		// format 是命中的标准库解码格式名；这里只用于确认解码器已识别图片头部，不影响 MIME 判断。
		_ = format
		if decodeErr != nil {
			return resaleapp.VisionImage{}, &resaleapp.ValidationError{Message: "图片内容无法解析"}
		}
		if config.Width <= 0 || config.Height <= 0 {
			return resaleapp.VisionImage{}, &resaleapp.ValidationError{Message: "图片尺寸无效"}
		}
		if int64(config.Width)*int64(config.Height) > resaleVisionMaxImagePixels {
			return resaleapp.VisionImage{}, &resaleapp.ValidationError{Message: fmt.Sprintf("图片像素不能超过 %d 万", resaleVisionMaxImagePixels/10000)}
		}
	}
	return resaleapp.VisionImage{ContentType: detected, Data: data}, nil
}

// normalizeResaleVisionDetectedMime 把 http.DetectContentType 的结果归一为不含参数的标准 MIME。
// detected 是嗅探结果；空输入返回空串，带参数的类型截取分号前部分并转小写。
func normalizeResaleVisionDetectedMime(detected string) string {
	// trimmed 是去除首尾空白后的嗅探结果。
	trimmed := strings.TrimSpace(detected)
	if trimmed == "" {
		return ""
	}
	// index 是分号参数的起始下标；为负表示嗅探结果不带参数。
	if index := strings.IndexByte(trimmed, ';'); index >= 0 {
		trimmed = trimmed[:index]
	}
	return strings.ToLower(strings.TrimSpace(trimmed))
}

// isResaleVisionAllowedMime 判断 MIME 是否属于视觉链路允许的四种类型。
// mimeType 是已归一的标准 MIME；只有 PNG、JPEG、GIF 与 WebP 返回 true。
func isResaleVisionAllowedMime(mimeType string) bool {
	switch mimeType {
	case resaleVisionImagePNG, resaleVisionImageJPEG, resaleVisionImageGIF, resaleVisionImageWebP:
		return true
	default:
		return false
	}
}

// 编译期确认适配器满足视觉链路定义的图片读取端口。
var _ resaleapp.VisionImageSource = (*ResaleVisionImageSource)(nil)
