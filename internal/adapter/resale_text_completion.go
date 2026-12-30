package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"xianyu-go/internal/netguard"
)

// ResaleTextCompletionTimeout 是单次文本补全请求的总预算（含连接、发送、响应读取）。
// 滞销参谋是低频、可降级的旁路能力，超时后由应用层降级为规则文案，绝不重试。
const ResaleTextCompletionTimeout = 30 * time.Second

// ResaleTextHTTPClientFactory 按模型服务基础地址构造出站 HTTP 客户端。
// 生产装配用 netguard.ConfiguredEndpointHTTPClient 校验管理员配置的地址并套用统一出站策略；测试用它注入指向本地替身服务器的客户端。
type ResaleTextHTTPClientFactory func(baseURL string) (*http.Client, error)

// defaultResaleTextHTTPClientFactory 是生产默认的出站客户端工厂。
// 地址由管理员配置并负责，出站仍受统一超时与响应体上限约束；构造失败时把地址格式问题原样返回给调用点归类。
func defaultResaleTextHTTPClientFactory(baseURL string) (*http.Client, error) {
	return netguard.ConfiguredEndpointHTTPClient(baseURL, ResaleTextCompletionTimeout)
}

// resaleTextCompletionURL 把基础地址拼成 OpenAI 兼容的 chat completion 端点。
// baseURL 是管理员配置的基础地址；返回值是完整请求地址。基础地址已以 /chat/completions 结尾时不重复拼接。
func resaleTextCompletionURL(baseURL string) string {
	// trimmed 是去除首尾空白与末尾斜杠后的基础地址。
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(trimmed, "/chat/completions") {
		return trimmed
	}
	return trimmed + "/chat/completions"
}

// resaleTextCompletion 发起恰好一次 OpenAI 兼容的 chat completion 请求并返回限制大小后的响应正文。
//
// ctx 是调用方上下文，取消或超时会中断请求；client 是出站客户端；baseURL 是基础地址；apiKey 只写入请求头；
// model 是实际发出的模型名；systemPrompt 与 userContent 分别是系统提示词与用户消息正文；
// maxTokens 约束本次最多生成的 token 数，≤0 时不携带该字段。
//
// 本函数不循环、不重试、不并发：单次请求失败即返回错误，由调用方决定是否记账并降级。
// 返回值依次是原始响应正文与失败原因；非 2xx 状态码只返回含状态码的安全错误，远端正文一律不回显。
// 所有错误都带受控阶段标签，供用量记账归类；错误文本不含 API Key、请求头与提示词。
func resaleTextCompletion(ctx context.Context, client *http.Client, baseURL, apiKey, model, systemPrompt, userContent string, maxTokens int) ([]byte, error) {
	if client == nil {
		return nil, newResaleAIStageError(resaleAIErrorKindRequestError, "文本模型出站客户端未构造")
	}
	// request 是 OpenAI 兼容的对话补全请求体；温度固定为 0 以降低结构化输出的随机性。
	request := resaleAIChatRequest{
		Model:       model,
		Messages:    []resaleAIChatMessage{{Role: "system", Content: systemPrompt}, {Role: "user", Content: userContent}},
		Temperature: 0,
		MaxTokens:   maxTokens,
	}
	// body、marshalErr 保存 JSON 编码后的请求正文及编码失败原因。
	body, marshalErr := json.Marshal(request)
	if marshalErr != nil {
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, fmt.Errorf("构造文本补全请求失败: %w", marshalErr))
	}
	// httpRequest、requestErr 保存绑定调用方取消信号的 HTTP 请求及其创建错误。
	httpRequest, requestErr := http.NewRequestWithContext(ctx, http.MethodPost, resaleTextCompletionURL(baseURL), bytes.NewReader(body))
	if requestErr != nil {
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, fmt.Errorf("构造文本补全请求失败: %w", requestErr))
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Accept", "application/json")
	// 密钥只写入请求头，禁止出现在日志、错误信息与返回值中。
	httpRequest.Header.Set("Authorization", "Bearer "+apiKey)
	// response、doErr 保存远端响应及连接、取消或超时错误。
	response, doErr := client.Do(httpRequest)
	if doErr != nil {
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, fmt.Errorf("调用文本模型失败: %w", doErr))
	}
	defer response.Body.Close()
	// raw 是限制大小后读取的响应正文。
	raw, readErr := readResaleAIResponseBody(response.Body)
	if readErr != nil {
		return nil, wrapResaleAIStageError(resaleAIErrorKindRequestError, fmt.Errorf("读取文本模型响应失败: %w", readErr))
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		// 远端正文不回显给调用方，避免把上游返回的敏感内容带进错误与日志。
		return nil, newResaleAIStageError(resaleAIErrorKindHTTPStatus, fmt.Sprintf("文本模型请求失败: HTTP %d", response.StatusCode))
	}
	return raw, nil
}

// resaleTextCompletionOutput 是文本补全调用的统一返回：模型回复正文与上游 token 用量。
type resaleTextCompletionOutput struct {
	// content 是模型回复正文（已提取 choices[0].message.content，未裁剪首尾空白）。
	content string
	// usage 是上游返回的 token 用量；上游缺失时各项为 0。
	usage resaleAIChatUsage
}

// requestResaleTextCompletion 完成一次文本补全并把响应解析为模型正文与用量。
// 参数语义与 resaleTextCompletion 一致；返回值是解析后的输出与失败原因。
// 响应不是合法 JSON、没有候选或候选没有正文时都返回带受控标签的错误，调用方据此按空内容或解码失败记账。
func requestResaleTextCompletion(ctx context.Context, client *http.Client, baseURL, apiKey, model, systemPrompt, userContent string, maxTokens int) (resaleTextCompletionOutput, error) {
	// raw、requestErr 保存原始响应正文与请求阶段失败原因。
	raw, requestErr := resaleTextCompletion(ctx, client, baseURL, apiKey, model, systemPrompt, userContent, maxTokens)
	if requestErr != nil {
		return resaleTextCompletionOutput{}, requestErr
	}
	// content、usage、extractErr 分别是模型正文、token 用量与响应解析失败原因。
	content, usage, extractErr := extractResaleAIChatContentWithUsage(raw)
	if extractErr != nil {
		return resaleTextCompletionOutput{usage: usage}, extractErr
	}
	if strings.TrimSpace(content) == "" {
		return resaleTextCompletionOutput{usage: usage}, newResaleAIStageError(resaleAIErrorKindEmptyContent, "文本模型未返回正文")
	}
	return resaleTextCompletionOutput{content: content, usage: usage}, nil
}

// decodeResaleTextJSONObject 从模型正文中提取一个 JSON 对象并解码到 out。
// content 是模型回复正文；out 是解码目标，必须是可寻址的指针。
// 支持两种形态：正文本身就是 JSON 对象；正文前后夹带解释文字时截取第一个 `{` 到最后一个 `}` 之间的子串。
// 找不到对象边界、子串不是合法 JSON 或多余内容破坏了对象结构时返回解码失败，绝不猜测字段值。
func decodeResaleTextJSONObject(content string, out any) error {
	// start、end 分别是第一个左花括号与最后一个右花括号的位置。
	start := strings.IndexByte(content, '{')
	// end 是最后一个右花括号的位置；任一缺失即无法定位对象边界。
	end := strings.LastIndexByte(content, '}')
	if start < 0 || end < start {
		return newResaleAIStageError(resaleAIErrorKindDecode, "文本模型正文不含 JSON 对象")
	}
	// decodeErr 表示子串不是合法 JSON；此时无法可靠提取任何字段，必须整体拒绝。
	// 错误文本刻意不拼接 decodeErr：它虽不含正文，但统一用固定文案可保证调用方按文本判断的行为稳定。
	if decodeErr := json.Unmarshal([]byte(content[start:end+1]), out); decodeErr != nil {
		return newResaleAIStageError(resaleAIErrorKindDecode, "文本模型正文不是合法的 JSON 对象")
	}
	return nil
}
