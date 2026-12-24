package server

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"

	itemapp "xianyu-go/internal/application/items"
)

// newSinglePublishOperationID 为未升级的旧客户端生成一次性兼容标识；新版客户端应持久化并复用自己的 ID。
func newSinglePublishOperationID() (string, error) {
	// random 保存本次操作 ID 的密码学随机字节。
	var random [16]byte
	// err 保存生成随机操作 ID 时的系统随机源错误。
	if _, err := rand.Read(random[:]); err != nil {
		return "", fmt.Errorf("生成商品发布操作 ID 失败: %w", err)
	}
	return hex.EncodeToString(random[:]), nil
}

// fingerprintSinglePublishRequest 对商品字段、规格和图片内容摘要计算服务端请求指纹。
// input 是已完成 HTTP 校验的单商品发布输入；返回值是规范化请求的 SHA-256 十六进制指纹，
// 规范化序列化失败时返回空字符串和错误。
// 本函数只保留 transport 层的调用入口，规范化字段集合与哈希算法由应用层
// itemapp.FingerprintPublishRequest 单点维护，避免 transport 层与应用层算出不同指纹。
func fingerprintSinglePublishRequest(input itemapp.PublishInput) (string, error) {
	return itemapp.FingerprintPublishRequest(input)
}
