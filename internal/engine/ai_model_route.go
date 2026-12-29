// ai_model_route.go 是 AI 轻/重/视觉三层模型路由的层选择与调用封装。
//
// 分层口径：重型层（ai_model）承担主回复话术生成；轻量层（ai_light_model）承担意图提取、
// 选品解析、上架写稿与店铺话术草拟这类只做结构化提取或短文本生成的高频低价值调用；
// 视觉层（ai_vision_model）沿用既有买家图片理解链路，本文件不新增任何视觉路由逻辑。
//
// 两条硬约束：
//  1. 不得修改 requestAICompletion 的 10 参数签名（既有 2 处调用点）。层覆盖只能在本文件构造
//     配置副本后转调，因此预算钩子、用量记账、禁止重试标记与全部错误语义仍由 requestAICompletion
//     原样负责，不存在旁路记账。
//  2. 轻量层「读空即回退」只适用于「未配置」。读取设置失败或轻量模型调用失败时一律不得静默改用
//     重型模型：模型名配错属于配置问题，静默回退会让使用者以为轻量层在生效而实际一直按贵模型计费。
package engine

import (
	"context"
	"errors"
	"strings"

	"github.com/sashabaranov/go-openai"

	"xianyu-go/internal/db"
)

// lightModelSettingKey 是轻量层模型名称的系统设置键。
// 模型名不属于数据库敏感白名单（白名单只含密钥类），因此按普通设置读取，不触发解密与访问审计。
const lightModelSettingKey = "ai_light_model"

// aiModelRoute 描述一次模型调用实际生效的文本层与视觉层模型名。
type aiModelRoute struct {
	// textModel 是本次调用的文本层模型名；必须非空，空值由 resolveLightModelRoute 回退成重型层。
	textModel string
	// visionModel 是本次调用的视觉层模型名；空串表示本次调用不启用买家图片理解。
	visionModel string
}

// lightModelOverride 读取本次调用应覆盖的轻量层模型名。
// 返回空串表示未配置轻量层，调用方必须沿用重型层模型名（读空即回退）；
// 返回错误表示读取设置失败，调用方必须走确定性回退而不是静默改用重型模型。
// ctx 是本次调用的取消边界；返回值是去除首尾空白后的轻量层模型名或读取失败原因。
func (a *AIReplierImpl) lightModelOverride(ctx context.Context) (string, error) {
	// lightModel 是数据库中保存的轻量层模型名；缺键时仓储返回空串而不是错误。
	lightModel, err := a.store.Settings.Get(ctx, lightModelSettingKey)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(lightModel), nil
}

// resolveLightModelRoute 按「读空即回退」把轻量层模型名与重型层配置合成一次调用的路由。
// aiCfg 是已含重型层模型名的连接配置；lightModel 是 lightModelOverride 的返回值，空串表示未配置。
// 返回值的文本层在轻量层未配置时逐字等于 aiCfg.Model，视觉层始终沿用 aiCfg.VisionModel。
func resolveLightModelRoute(aiCfg *globalAIConfig, lightModel string) aiModelRoute {
	// textModel 是本次调用实际生效的文本层模型名；轻量层未配置时回退重型层。
	textModel := aiCfg.Model
	if lightModel != "" {
		textModel = lightModel
	}
	return aiModelRoute{textModel: textModel, visionModel: aiCfg.VisionModel}
}

// requestAICompletionRouted 按给定路由执行一次模型调用。
// 它只在转调前构造一份覆盖了文本层与视觉层模型名的配置副本，预算钩子、用量记账、禁止重试标记
// 与全部错误语义仍由 requestAICompletion 原样负责，因此不会产生旁路记账。
// ctx 是本次调用的取消边界；m 是本轮买家消息；aiCfg 是模型连接配置；route 是本次生效的层选择；
// history 是历史对话；systemPrompt 是系统提示词；maxCompletionTokens 是补全上限（0 表示不限制）；
// budgetConfig 提供预算上限配置；taskType 是记入用量账本的任务类型；noRetry 为真时禁止传输层重试。
// 返回值与 requestAICompletion 完全一致：预算耗尽时返回 nil 响应且不产生错误。
func (a *AIReplierImpl) requestAICompletionRouted(ctx context.Context, m ChatMessage, aiCfg *globalAIConfig, route aiModelRoute, history []db.AIConversationMessage, systemPrompt string, maxCompletionTokens int, budgetConfig *db.AIReplySettings, taskType string, noRetry bool) (*openai.ChatCompletionResponse, error) {
	if aiCfg == nil {
		return nil, errors.New("AI 连接配置缺失，无法按路由发起模型调用")
	}
	// routedCfg 是按路由覆盖模型名后的连接配置副本；复制值而不是改原指针，避免污染调用方持有的配置。
	routedCfg := *aiCfg
	routedCfg.Model = route.textModel
	routedCfg.VisionModel = route.visionModel
	return a.requestAICompletion(ctx, m, &routedCfg, history, systemPrompt, maxCompletionTokens, budgetConfig, taskType, noRetry)
}
