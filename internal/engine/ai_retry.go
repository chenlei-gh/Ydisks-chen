package engine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// aiRetryTransport 在单次 AI 请求的总上下文期限内最多重试一次瞬时失败。
type aiRetryTransport struct {
	base http.RoundTripper
}

// aiNoRetryKey 是 context 中标记「本次请求禁止传输层重试」的私有键类型，避免与其他包的键冲突。
type aiNoRetryKey struct{}

// withAINoRetry 标记本次模型请求禁止传输层重试。
//
// 它存在的唯一原因是硬上限必须在传输层强制：意图提取的 intentCallsPerAggregation 上限为 1，
// 而预算钩子在账号四项上限全为 0 时返回 nil（账号完全不受限），此时只剩本标记能保证
// 一次聚合回复的意图提取最多发出 1 次 HTTP 尝试，而不是「1 次调用 × 最多 1 次重试 = 2 次尝试」。
// ctx 是本次模型请求的上下文；返回值是带禁止重试标记的派生上下文。
func withAINoRetry(ctx context.Context) context.Context {
	return context.WithValue(ctx, aiNoRetryKey{}, true)
}

// aiNoRetryFromContext 判断本次请求是否被禁止传输层重试；ctx 是模型请求的上下文。
func aiNoRetryFromContext(ctx context.Context) bool {
	// noRetry 是 context 中可能存在的禁止重试标记；缺失时按允许重试处理，保持既有行为不变。
	noRetry, _ := ctx.Value(aiNoRetryKey{}).(bool)
	return noRetry
}

// RoundTrip 仅重试可安全重放的请求体，并保留原始响应供 SDK 正常解析。
// 每一次实际发出的请求（含重试）都先经过 context 中的预算钩子预留，重试无法绕过预算硬上限。
func (t *aiRetryTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	// 意图提取等带硬上限的调用禁止重试：一次调用必须严格对应一次 HTTP 尝试，
	// 否则调用侧的次数上限会被传输层的透明重试悄悄放大。
	if aiNoRetryFromContext(request.Context()) {
		return wrapAIBudgetAttempt(request.Context(), t.base, request)
	}
	// response、requestErr 保存首次传输得到的响应或网络错误。
	response, requestErr := wrapAIBudgetAttempt(request.Context(), t.base, request)
	// contextErr 表示首次传输期间用户是否已取消或触发总请求 deadline。
	if contextErr := request.Context().Err(); contextErr != nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		return nil, contextErr
	}
	if !isRetryableAIResponse(response, requestErr) {
		return response, requestErr
	}
	if response != nil && response.StatusCode == http.StatusTooManyRequests && isAIQuotaFailure(response) {
		return response, requestErr
	}
	if request.GetBody == nil {
		return response, requestErr
	}

	// retryBody 是重新创建的请求体，避免重试时发送已读完的 body。
	retryBody, bodyErr := request.GetBody()
	if bodyErr != nil {
		return response, requestErr
	}
	// delay 是按 Retry-After 或短退避策略计算的等待时间。
	delay := aiRetryDelay(response)
	// deadline 是原始 AI 请求的总时限；剩余时间不足时保留原响应，不再等待重试。
	if deadline, hasDeadline := request.Context().Deadline(); hasDeadline && time.Until(deadline) <= delay {
		return response, requestErr
	}
	// waitErr 表示等待退避期间是否收到取消或 deadline 信号。
	if waitErr := waitForAIRetry(request.Context(), delay); waitErr != nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		return nil, waitErr
	}
	// originalBody 保存首次响应的完整内容；重试被预算阻止时需用它重建可读的响应供 SDK 解析。
	var originalBody []byte
	if response != nil && response.Body != nil {
		originalBody, _ = io.ReadAll(response.Body)
		_ = response.Body.Close()
	}

	// retryRequest 复制原请求的 headers、URL 和 context，仅替换可重放的 body。
	retryRequest := request.Clone(request.Context())
	retryRequest.Body = retryBody
	// retryResponse 是重试请求得到的 HTTP 响应；重试被预算阻止或传输失败时为 nil。
	// retryErr 是重试请求的传输错误，或重试被预算上限拒绝时返回的 errAIBudgetExceeded。
	retryResponse, retryErr := wrapAIBudgetAttempt(retryRequest.Context(), t.base, retryRequest)
	// 重试被预算阻止时，首次响应仍是真实到达的上游结果，必须原样返回供 SDK 解析；
	// 若把预算错误直接抛出，会被上层误判为“请求前预算耗尽”而静默降级，掩盖真实的服务端失败。
	if errors.Is(retryErr, errAIBudgetExceeded) {
		if response != nil {
			response.Body = io.NopCloser(bytes.NewReader(originalBody))
		}
		return response, requestErr
	}
	return retryResponse, retryErr
}

// isRetryableAIResponse 只允许网络瞬时错误及明确的临时服务端状态进入一次重试。
func isRetryableAIResponse(response *http.Response, requestErr error) bool {
	if requestErr != nil {
		if errors.Is(requestErr, context.Canceled) || errors.Is(requestErr, context.DeadlineExceeded) {
			return false
		}
		// networkErr 表示底层连接层报告的可恢复网络错误。
		var networkErr net.Error
		return errors.As(requestErr, &networkErr) || errors.Is(requestErr, io.EOF) || errors.Is(requestErr, io.ErrUnexpectedEOF)
	}
	if response == nil {
		return false
	}
	switch response.StatusCode {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

// isAIQuotaFailure 检查 429 响应中的明确额度/账单错误，避免对不可恢复问题重复计费。
func isAIQuotaFailure(response *http.Response) bool {
	if response == nil || response.Body == nil {
		return false
	}
	// originalBody 是 SDK 后续仍需读取的完整响应体。
	originalBody := response.Body
	// preview 只读取有限长度用于识别额度错误，剩余字节仍保留给 SDK。
	preview, _ := io.ReadAll(io.LimitReader(originalBody, 64*1024))
	response.Body = struct {
		io.Reader
		io.Closer
	}{Reader: io.MultiReader(bytes.NewReader(preview), originalBody), Closer: originalBody}
	// message 是错误响应的小写文本，仅用于匹配明确的额度错误标记。
	message := strings.ToLower(string(preview))
	// marker 是需要阻止重试的额度或账单错误代码。
	for _, marker := range []string{"insufficient_quota", "billing_hard_limit_reached", "quota_exceeded", "billing_not_active", "exceeded your current quota"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

// aiRetryDelay 返回 Retry-After 指定的等待时间；缺少或无效时使用短退避。
func aiRetryDelay(response *http.Response) time.Duration {
	if response == nil {
		return 250 * time.Millisecond
	}
	return aiRetryDelayAt(response.Header.Get("Retry-After"), time.Now())
}

// aiRetryDelayAt 以给定时钟解析 Retry-After，便于确定性测试秒数和 HTTP 日期。
func aiRetryDelayAt(value string, now time.Time) time.Duration {
	// fallbackDelay 是服务端未提供 Retry-After 时使用的短等待时间。
	const fallbackDelay = 250 * time.Millisecond
	value = strings.TrimSpace(value)
	if value == "" {
		return fallbackDelay
	}
	// seconds、parseErr 保存 Retry-After 的整数秒数及解析错误。
	seconds, parseErr := strconv.ParseInt(value, 10, 64)
	if parseErr == nil && seconds >= 0 {
		// maxSeconds 防止异常大的 Retry-After 数值导致 duration 溢出。
		const maxSeconds = int64((1<<63 - 1) / int64(time.Second))
		if seconds > maxSeconds {
			return time.Duration(1<<63 - 1)
		}
		return time.Duration(seconds) * time.Second
	}
	// retryAt、dateErr 保存 Retry-After 的 HTTP 日期及解析错误。
	retryAt, dateErr := http.ParseTime(value)
	if dateErr == nil {
		// delay 是服务端指定重试时间相对当前时钟的间隔。
		delay := retryAt.Sub(now)
		if delay > 0 {
			return delay
		}
		return 0
	}
	return fallbackDelay
}

// waitForAIRetry 等待重试窗口，同时立即响应用户取消或总请求 deadline。
func waitForAIRetry(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	// timer 在等待结束或上下文取消时释放。
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}
