package items

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// FingerprintPublishRequest 计算单商品发布请求的稳定内容指纹，供操作账本判断本次调用是否为同一逻辑操作的重试。
// input 是已完成 HTTP 校验的发布输入，其中图片字节只参与 SHA-256 摘要，不会以明文形式进入指纹或账本；
// 返回值是规范化请求 JSON 的 SHA-256 小写十六进制字符串，规范化序列化失败时返回空字符串和包装后的错误。
// 规范化结构体的字段集合、顺序和类型是对已上线指纹的冻结契约：禁止加入 Virtual、UserID、OperationID、
// RequestFingerprint 等字段，否则处于 prepared 状态的在飞操作重试时会与已持久化指纹不一致，
// 并被账本判定为 ErrPublishOperationFingerprintMismatch。
func FingerprintPublishRequest(input PublishInput) (string, error) {
	// imageHashes 保存商品主图的摘要串，使用空切片而不是 nil，使无图片输入仍序列化为 [] 而非 null。
	imageHashes := make([]string, 0, len(input.Images))
	// image 是当前参与主图指纹计算的应用层图片，Data 只在本函数内参与摘要。
	for _, image := range input.Images {
		// digest 保存当前主图二进制内容的 SHA-256 摘要。
		digest := sha256.Sum256(image.Data)
		imageHashes = append(imageHashes, image.Filename+"|"+image.ContentType+"|"+hex.EncodeToString(digest[:]))
	}
	// specImageHashes 保存规格值图片的摘要串，下标与 PublishInput.Specs 中的 ImageIndex 引用保持一致。
	specImageHashes := make([]string, 0, len(input.SpecImages))
	// image 是当前参与规格图片指纹计算的应用层图片，Data 只在本函数内参与摘要。
	for _, image := range input.SpecImages {
		// digest 保存当前规格图片二进制内容的 SHA-256 摘要。
		digest := sha256.Sum256(image.Data)
		specImageHashes = append(specImageHashes, image.Filename+"|"+image.ContentType+"|"+hex.EncodeToString(digest[:]))
	}
	// canonical 保存参与指纹计算的规范化请求字段；字段集合、顺序与类型构成已上线指纹的冻结契约。
	canonical := struct {
		// CookieID 是执行发布的账号标识，不同账号的相同内容必须得到不同指纹。
		CookieID string
		// Title 是商品标题。
		Title string
		// Description 是商品描述。
		Description string
		// PriceCents 是商品售价，单位为分。
		PriceCents int64
		// OriginalPriceCents 是商品原价，单位为分。
		OriginalPriceCents int64
		// Quantity 是商品库存数量。
		Quantity int
		// PostageMode 是邮费模式，例如 free 或 fixed。
		PostageMode string
		// PostageCents 是邮费金额，单位为分。
		PostageCents int64
		// Location 是可选发货地；为空时序列化为 null，与迁移前实现保持一致。
		Location *Location
		// Category 是人工指定的类目；为空时序列化为 null，由平台推荐兜底。
		Category *PublishCategory
		// Images 保存主图摘要串，元素格式为「文件名|内容类型|内容 SHA-256 十六进制」。
		Images []string
		// Specs 是规格维度列表，携带其自身的 JSON 标签参与序列化。
		Specs []PublishSpec
		// SKUs 是规格组合列表，携带其自身的 JSON 标签参与序列化。
		SKUs []PublishSKU
		// SpecImages 保存规格值图片摘要串，元素格式与 Images 一致。
		SpecImages []string
	}{
		CookieID: input.CookieID, Title: input.Title, Description: input.Description,
		PriceCents: input.PriceCents, OriginalPriceCents: input.OriginalPriceCents,
		Quantity: input.Quantity, PostageMode: input.PostageMode, PostageCents: input.PostageCents,
		Location: input.Location, Category: input.Category, Images: imageHashes,
		Specs: input.Specs, SKUs: input.SKUs, SpecImages: specImageHashes,
	}
	// encoded、err 保存规范化请求的 JSON 字节和序列化错误；出现错误说明输入含不可序列化数值。
	encoded, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("规范化商品发布请求失败: %w", err)
	}
	// fingerprint 保存规范化请求 JSON 的 SHA-256 摘要，是账本比对的唯一内容依据。
	fingerprint := sha256.Sum256(encoded)
	return hex.EncodeToString(fingerprint[:]), nil
}
