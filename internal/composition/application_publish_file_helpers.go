package composition

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	itemapp "xianyu-go/internal/application/items"
	"xianyu-go/internal/netguard"
)

// readBatchImageFile 从上传目录读取一张受路径边界保护的发布图片。
func readBatchImageFile(uploadDir, reference string) ([]byte, string, string, error) {
	// relativePath 是上传目录内的清理后相对图片路径，绝不允许越界到宿主文件系统。
	relativePath := filepath.Clean(strings.TrimSpace(reference))
	if relativePath == "." || filepath.IsAbs(relativePath) || relativePath == ".." || strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) {
		return nil, "", "", fmt.Errorf("图片路径无效")
	}
	// root、openErr 分别是受限上传目录句柄及其打开错误。
	root, openErr := os.OpenRoot(uploadDir)
	if openErr != nil {
		return nil, "", "", fmt.Errorf("打开图片目录失败")
	}
	defer root.Close()
	// file、fileErr 分别是受目录边界保护的图片文件及其读取错误。
	file, fileErr := root.Open(relativePath)
	if fileErr != nil {
		return nil, "", "", fmt.Errorf("读取图片失败: %s", reference)
	}
	defer file.Close()
	// data、readErr 分别是受 10 MiB 限制的图片字节及其读取错误。
	data, readErr := io.ReadAll(io.LimitReader(file, (10<<20)+1))
	if readErr != nil || len(data) == 0 || len(data) > 10<<20 {
		return nil, "", "", fmt.Errorf("读取图片失败或文件过大: %s", reference)
	}
	// contentType 是按实际字节识别的媒体类型，用于拒绝伪装的非图片文件。
	contentType := http.DetectContentType(data)
	if !strings.HasPrefix(contentType, "image/") {
		return nil, "", "", fmt.Errorf("不是有效图片: %s", reference)
	}
	return data, contentType, filepath.Base(relativePath), nil
}

// downloadImageURL 仅从公网地址下载受大小和媒体类型限制的发布图片。
func downloadImageURL(ctx context.Context, rawURL string) ([]byte, string, error) {
	// request、requestErr 分别是受调用方取消控制的公网图片下载请求及其构造错误。
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if requestErr != nil || (request.URL.Scheme != "http" && request.URL.Scheme != "https") || request.URL.Hostname() == "" {
		return nil, "", fmt.Errorf("图片 URL 无效: %s", rawURL)
	}
	// client 是限制内网访问的公网 HTTP 客户端；response、responseErr 是下载响应及其网络错误。
	client := netguard.ConfiguredHTTPClient(30 * time.Second)
	// response、responseErr 分别是远端图片响应及网络失败；正文必须在本函数返回前关闭。
	response, responseErr := client.Do(request)
	if responseErr != nil {
		return nil, "", fmt.Errorf("下载图片失败: %s", rawURL)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, "", fmt.Errorf("下载图片失败: %s HTTP %d", rawURL, response.StatusCode)
	}
	// data、readErr 分别是受大小限制的远端图片字节及其读取错误。
	data, readErr := io.ReadAll(io.LimitReader(response.Body, (10<<20)+1))
	if readErr != nil || len(data) > 10<<20 {
		return nil, "", fmt.Errorf("读取远程图片失败: %s", rawURL)
	}
	// contentType 是响应声明或字节探测得到的媒体类型。
	contentType := strings.Split(response.Header.Get("Content-Type"), ";")[0]
	if contentType == "" || contentType == "application/octet-stream" {
		contentType = http.DetectContentType(data)
	}
	if !strings.HasPrefix(contentType, "image/") {
		return nil, "", fmt.Errorf("远程文件不是图片: %s", rawURL)
	}
	return data, contentType, nil
}

// publishBatchFailure 将应用层的远端不确定和后置持久化错误转换为稳定批次失败分类。
func publishBatchFailure(err error, batchStatus string) (string, string) {
	// message、failureKind 分别是可展示失败摘要和持久化的稳定失败分类。
	message := err.Error()
	// failureKind 是批次记录使用的稳定失败分类，供后续恢复流程避免误重试。
	failureKind := "publish"
	// uncertainErr、postErr 用于识别远端结果不确定和本地收口失败两种不可自动重试情形。
	var uncertainErr *itemapp.UncertainRemotePublishError
	// postErr 指向远端发布后本地持久化失败的应用错误，结果必须转人工核对。
	var postErr *itemapp.PostPublishError
	if errors.As(err, &uncertainErr) {
		failureKind = "uncertain_remote"
		message += "；远端结果未能可靠落库，禁止自动重试，请人工核对闲鱼商品列表"
	} else if errors.As(err, &postErr) {
		failureKind = "post_publish"
	}
	if batchStatus == "canceled" || batchStatus == "canceling" {
		if failureKind == "uncertain_remote" {
			message = "任务已取消；" + message
		} else {
			message = "任务已取消"
		}
	}
	return message, failureKind
}
