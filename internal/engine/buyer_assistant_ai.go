package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/sashabaranov/go-openai"

	"xianyu-go/internal/db"
	"xianyu-go/internal/netguard"
)

// 采购助手模型调用的单次超时与重试常量。
const (
	// buyerAssistantAIAttemptTimeout 是单次模型 HTTP 尝试的总超时时间。
	buyerAssistantAIAttemptTimeout = 30 * time.Second
	// buyerAssistantAIMaxAttempts 是单次入站决策允许的最大模型尝试次数（含首次）。
	buyerAssistantAIMaxAttempts = 2
)

var (
	// newBuyerAssistantAIHTTPClient 构造带 netguard 地址约束与单次禁止重试传输层的模型客户端；测试可替换。
	newBuyerAssistantAIHTTPClient = func(baseURL string) (*http.Client, error) {
		// client 和 err 是 netguard 校验地址后构造的受限 HTTP 客户端。
		client, err := netguard.ConfiguredEndpointHTTPClient(baseURL, buyerAssistantAIAttemptTimeout)
		if err != nil {
			return nil, err
		}
		// base 是底层传输层；为空时回退默认传输层。
		base := client.Transport
		if base == nil {
			base = http.DefaultTransport
		}
		client.Transport = &aiRetryTransport{base: base}
		return client, nil
	}
	// buyerAssistantAIRetryDelay 是首次模型调用失败后进行第二次尝试前的等待间隔，测试可缩短。
	buyerAssistantAIRetryDelay = 300 * time.Millisecond
)

// requestBuyerAssistantCompletion 读取全局模型配置，使用独立采购 Prompt 与消息历史调用模型，最多尝试 2 次。
// ctx 为账号生命周期上下文；m 为当前入站消息，cfg 与 sc 为采购配置和会话身份事实。
func (b *BuyerAssistant) requestBuyerAssistantCompletion(ctx context.Context, m ChatMessage, cfg db.BuyerAssistantSession, sc db.BuyerAssistantSessionContext) (buyerAssistantDecision, error) {
	// replier 复用既有全局模型配置读取与用量账本写入能力，但不使用其卖家回复 Prompt 或会话记忆。
	replier := NewAIReplier(b.cookieID, b.store, b.logger)
	// aiCfg 和 cfgErr 保存全局模型连接配置。
	aiCfg, cfgErr := replier.globalAIConfig(ctx)
	if cfgErr != nil {
		return buyerAssistantDecision{}, fmt.Errorf("读取全局模型配置失败: %w", cfgErr)
	}
	if aiCfg == nil || aiCfg.APIKey == "" {
		return buyerAssistantDecision{}, errBuyerAssistantAIConfigMissing
	}
	// messages 和 msgErr 构建独立买家侧对话上下文。
	messages, msgErr := b.buildBuyerAssistantMessages(ctx, m, cfg, sc)
	if msgErr != nil {
		return buyerAssistantDecision{}, fmt.Errorf("读取采购助手上下文失败: %w", msgErr)
	}
	// budgetSettings 读取账号 AI 预算上限配置；从未配置过 AIReply 时视为无预算限制。
	budgetSettings, settingsErr := b.store.AIReply.Get(ctx, b.cookieID)
	if settingsErr != nil && !errors.Is(settingsErr, db.ErrNotFound) {
		return buyerAssistantDecision{}, settingsErr
	}
	if errors.Is(settingsErr, db.ErrNotFound) {
		budgetSettings = nil
	}
	// budgetMsg 固定使用本轮入站幂等键作为预算消息作用域，防止两次尝试重复计数或重投绕过 MaxCallsPerMessage。
	budgetMsg := m
	budgetMsg.MessageID = buyerAssistantInboundKey(normalizeBuyerID(m.ChatID), m)
	// budgetHook 在每次真实 HTTP 尝试前预留预算并在结束时结算。
	budgetHook := newAIBudgetHook(b.store, b.logger, b.cookieID, budgetSettings, budgetMsg)

	// lastErr 保存最近一次尝试失败原因，供两次均失败后返回分类处理。
	var lastErr error
	// attempt 是当前模型尝试序号，从 0 起最多尝试 buyerAssistantAIMaxAttempts 次。
	for attempt := 0; attempt < buyerAssistantAIMaxAttempts; attempt++ {
		if ctx.Err() != nil {
			return buyerAssistantDecision{}, ctx.Err()
		}
		// decision 和 attemptErr 是单次尝试结果；errAIBudgetExceeded 与 ctx 取消绝不重试。
		decision, attemptErr := b.runBuyerAssistantAttempt(ctx, replier, aiCfg, messages, budgetHook)
		if attemptErr == nil {
			return decision, nil
		}
		lastErr = attemptErr
		if errors.Is(attemptErr, errAIBudgetExceeded) || ctx.Err() != nil {
			return buyerAssistantDecision{}, attemptErr
		}
		if attempt+1 < buyerAssistantAIMaxAttempts {
			// timer 在重试间隔内响应取消信号，并及时释放定时器资源。
			timer := time.NewTimer(buyerAssistantAIRetryDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return buyerAssistantDecision{}, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return buyerAssistantDecision{}, lastErr
}

// runBuyerAssistantAttempt 执行一次禁止传输层重试的模型补全请求并记录 Token 用量账本。
func (b *BuyerAssistant) runBuyerAssistantAttempt(ctx context.Context, replier *AIReplierImpl, aiCfg *globalAIConfig, messages []openai.ChatCompletionMessage, budgetHook aiBudgetAttemptHook) (buyerAssistantDecision, error) {
	// httpClient 和 clientErr 是带地址约束的 HTTP 客户端。
	httpClient, clientErr := newBuyerAssistantAIHTTPClient(aiCfg.BaseURL)
	if clientErr != nil {
		return buyerAssistantDecision{}, clientErr
	}
	// clientCfg 配置 OpenAI 兼容接入参数。
	clientCfg := openai.DefaultConfig(aiCfg.APIKey)
	if aiCfg.BaseURL != "" {
		clientCfg.BaseURL = aiCfg.BaseURL
	}
	clientCfg.HTTPClient = httpClient
	// client 是使用受限 HTTP 客户端构造的 OpenAI 兼容模型客户端。
	client := openai.NewClientWithConfig(clientCfg)

	// aiCtx 和 cancel 限定单次模型请求最长 30 秒，并挂载禁止传输层重试与预算钩子。
	aiCtx, cancel := context.WithTimeout(ctx, buyerAssistantAIAttemptTimeout)
	defer cancel()
	aiCtx = withAINoRetry(aiCtx)
	if budgetHook != nil {
		aiCtx = withAIBudgetHook(aiCtx, budgetHook)
	}
	// startedAt 记录本次真实 HTTP 尝试起点，用于用量账本耗时统计。
	startedAt := time.Now()
	// resp 和 err 保存模型响应或请求错误。
	resp, err := client.CreateChatCompletion(aiCtx, openai.ChatCompletionRequest{
		Model:       aiCfg.Model,
		Messages:    messages,
		Temperature: 0.7,
	})
	// 预算预留阶段即被拒绝的请求没有发出网络调用，不写入已调用账本。
	if !errors.Is(err, errAIBudgetExceeded) {
		// usageRecord 只保存非内容用量元数据，TaskType 固定为账本白名单内的 text。
		usageRecord := db.AIUsageRecord{
			CookieID:   b.cookieID,
			Provider:   aiProviderName(aiCfg.BaseURL),
			Model:      aiCfg.Model,
			TaskType:   "text",
			DurationMS: time.Since(startedAt).Milliseconds(),
		}
		if err != nil {
			usageRecord.Status = "failed"
			usageRecord.ErrorKind = aiUsageErrorKind(aiCtx, err)
		} else {
			usageRecord.Status = "success"
			usageRecord.PromptTokens = resp.Usage.PromptTokens
			usageRecord.CompletionTokens = resp.Usage.CompletionTokens
			usageRecord.TotalTokens = resp.Usage.TotalTokens
		}
		replier.recordAIUsage(context.WithoutCancel(ctx), usageRecord)
	}
	if err != nil {
		return buyerAssistantDecision{}, err
	}
	if len(resp.Choices) == 0 {
		return buyerAssistantDecision{}, errors.New("模型未返回候选决策")
	}
	return parseBuyerAssistantDecision(resp.Choices[0].Message.Content)
}
