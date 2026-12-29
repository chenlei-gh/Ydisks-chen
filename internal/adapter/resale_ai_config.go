package adapter

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// 转卖选品解析使用的系统设置键名。
// 地址与模型名是普通设置；密钥属于数据库维护的敏感白名单，只能走带访问审计的受控读取。
const (
	// resaleAIURLSettingKey 是 OpenAI 兼容端点地址的系统设置键。
	resaleAIURLSettingKey = "ai_api_url"
	// resaleAIModelSettingKey 是模型名称的系统设置键。
	resaleAIModelSettingKey = "ai_model"
	// resaleAIKeySettingKey 是 AI API 密钥的系统设置键，属于敏感设置。
	resaleAIKeySettingKey = "ai_api_key"
	// resaleAIAuditAction 是读取密钥时写入审计的动作类型，与既有 AI 用例保持同一语义。
	resaleAIAuditAction = "settings.use"
	// resaleAIAuditResource 是读取密钥时写入审计的资源名，用于区分「选品解析」与其他 AI 用例。
	resaleAIAuditResource = "resale_candidate_parse"
	// resaleAILightModelSettingKey 是轻量层模型名称的系统设置键；选品解析属于只做结构化提取的轻量用例。
	resaleAILightModelSettingKey = "ai_light_model"
)

// ResaleAIConfigReader 把系统设置适配为选品解析所需的 AI 连接配置端口。
//
// 敏感边界：密钥只通过带访问审计的受控读取取得，只用于构造请求头；
// 任何日志、错误信息与返回值之外的输出都不包含密钥值。userID 无效时必须拒绝，
// 不得回退到其他用户的配置。
type ResaleAIConfigReader struct {
	// settings 提供普通设置读取与敏感设置受控读取能力。
	settings *SettingsRepository
}

// NewResaleAIConfigReader 创建 AI 配置读取适配器。
// settings 缺失时仍会构造成功，由 AIConfig 在入口处拒绝，避免半构造对象被误用。
func NewResaleAIConfigReader(settings *SettingsRepository) *ResaleAIConfigReader {
	return &ResaleAIConfigReader{settings: settings}
}

// AIConfig 返回该用户当前生效的 API 地址、密钥与模型名。
//
// 返回值依次为端点地址、API 密钥、模型名与失败原因；密钥禁止写入日志、错误信息或任何对外输出。
// userID 必须为正数：密钥读取要按该用户身份留审计，非法身份一律拒绝而不是回退到默认配置。
// 模型名按轻量层口径返回：已配置 ai_light_model 时返回它，未配置（读空）时回退 ai_model；
// 两者都为空时返回空串，由解析器判断「未配置」并给出面向用户的提示。
// 读取轻量层设置本身失败时直接返回错误，不得静默改用重型模型。
func (r *ResaleAIConfigReader) AIConfig(ctx context.Context, userID int64) (string, string, string, error) {
	// validateErr 保存装配校验的失败原因。
	if validateErr := r.validate(); validateErr != nil {
		return "", "", "", validateErr
	}
	if userID <= 0 {
		return "", "", "", errors.New("读取 AI 配置需要有效的用户身份")
	}
	// baseURL、urlErr 保存端点地址与读取失败原因。
	baseURL, urlErr := r.settings.GetSystem(ctx, resaleAIURLSettingKey)
	if urlErr != nil {
		return "", "", "", fmt.Errorf("读取 AI API 地址失败: %w", urlErr)
	}
	// model、modelErr 保存重型层模型名称与读取失败原因。
	model, modelErr := r.settings.GetSystem(ctx, resaleAIModelSettingKey)
	if modelErr != nil {
		return "", "", "", fmt.Errorf("读取 AI 模型名称失败: %w", modelErr)
	}
	// lightModel、lightErr 保存轻量层模型名称与读取失败原因；缺键时仓储返回空串而不是错误。
	lightModel, lightErr := r.settings.GetSystem(ctx, resaleAILightModelSettingKey)
	if lightErr != nil {
		return "", "", "", fmt.Errorf("读取 AI 轻量模型名称失败: %w", lightErr)
	}
	// effectiveModel 是本次解析实际生效的模型名；轻量层读空即回退重型层，不引入任何默认值。
	effectiveModel := strings.TrimSpace(model)
	// trimmedLight 是裁剪首尾空白后的轻量层模型名；非空才覆盖重型层，空串说明未配置轻量层。
	if trimmedLight := strings.TrimSpace(lightModel); trimmedLight != "" {
		effectiveModel = trimmedLight
	}
	// apiKey、keyErr 保存受控读取到的密钥与失败原因。
	// 数据库的受控读取只返回审计、白名单与解密错误，这些错误不含密钥值，因此可以原样包装传播。
	apiKey, keyErr := r.settings.ReadSensitiveSystem(ctx, userID, resaleAIKeySettingKey, resaleAIAuditAction, resaleAIAuditResource)
	if keyErr != nil {
		return "", "", "", fmt.Errorf("读取 AI API 密钥失败: %w", keyErr)
	}
	return strings.TrimSpace(baseURL), apiKey, effectiveModel, nil
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
func (r *ResaleAIConfigReader) validate() error {
	if r == nil || r.settings == nil {
		return errors.New("AI 配置读取适配器未初始化")
	}
	return nil
}

// 编译期确认适配器满足解析器定义的配置读取端口。
var _ AIConfigReader = (*ResaleAIConfigReader)(nil)
