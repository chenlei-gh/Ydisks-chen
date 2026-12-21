package engine

import (
	"net/http"
	"time"
)

// init 把 AI 模型 HTTP 客户端替换为允许访问 httptest 环回地址的测试版本。
// 测试客户端仍包裹 aiRetryTransport，保证有限重试和调用预算钩子在单测中与生产路径一致地生效。
func init() {
	// base 是允许连接环回地址的默认传输；生产构造器仍使用 netguard 的公网校验。
	base := http.DefaultTransport
	newAIHTTPClient = func(string) (*http.Client, error) {
		return &http.Client{Transport: &aiRetryTransport{base: base}, Timeout: 30 * time.Second}, nil
	}
}
