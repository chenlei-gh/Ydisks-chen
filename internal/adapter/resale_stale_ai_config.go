package adapter

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// resaleStaleAIAuditResource 是滞销参谋（调价说明与换题文案）读取密钥时写入审计的资源名。
// 必须与选品解析（resale_candidate_parse）、上架写稿（resale_draft_write）区分：
// 三者共用同一把系统密钥但用途不同，审计上必须能分辨「谁在什么时候为哪个用途取用了密钥」。
const resaleStaleAIAuditResource = "resale_stale_advice"

// ResaleStaleAIConfigReader 把系统设置适配为滞销参谋文本模型所需的 AI 连接配置端口。
//
// 连接参数（地址、模型、密钥）与既有 AI 用例共用同一组系统设置键，只有审计资源名不同；
// 刻意不与 ResaleAIDraftConfigReader 共用类型，是为了让「用途」在类型层面可区分。
//
// 敏感边界：密钥只通过带访问审计的受控读取取得，只用于构造请求头；
// 任何日志、错误信息与返回值之外的输出都不包含密钥值。userID 无效时必须拒绝，不得回退到其他用户的配置。
type ResaleStaleAIConfigReader struct {
	// settings 提供普通设置读取与敏感设置受控读取能力。
	settings *SettingsRepository
}

// NewResaleStaleAIConfigReader 创建滞销参谋文本模型的 AI 配置读取适配器。
// settings 是组合根用 NewSettingsRepository(store) 构造的设置仓储；缺失时仍会构造成功，由 AIConfig 在入口处拒绝。
// 返回值是应用层端口可直接消费的 AIConfigReader，可直接传给 NewResaleStaleTextAI。
func NewResaleStaleAIConfigReader(settings *SettingsRepository) AIConfigReader {
	return &ResaleStaleAIConfigReader{settings: settings}
}

// NewResaleStaleAIConfigReader 创建绑定当前转卖依赖存储的滞销参谋 AI 配置读取适配器；nil 接收者或缺失 Store 时返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleStaleAIConfigReader() *ResaleStaleAIConfigReader {
	if d == nil || d.store == nil {
		return nil
	}
	return &ResaleStaleAIConfigReader{settings: NewSettingsRepository(d.store)}
}

// AIConfig 返回该用户当前生效的 API 地址、密钥与模型名。
//
// 返回值依次为端点地址、API 密钥、模型名与失败原因；密钥禁止写入日志、错误信息或任何对外输出。
// userID 必须为正数：密钥读取要按该用户身份留审计，非法身份一律拒绝而不是回退到默认配置。
// 模型名按轻量层口径返回：已配置 ai_light_model 时返回它，未配置（读空）时回退 ai_model；
// 两者都为空时返回空串，由文本模型适配器判断「未配置」并在发请求前返回错误，交应用层降级为规则文案。
// 读取轻量层设置本身失败时直接返回错误，不得静默改用重型模型。
func (r *ResaleStaleAIConfigReader) AIConfig(ctx context.Context, userID int64) (string, string, string, error) {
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
	lightModel, lightErr := r.settings.GetSystem(ctx, resaleAIDraftLightModelSettingKey)
	if lightErr != nil {
		return "", "", "", fmt.Errorf("读取 AI 轻量模型名称失败: %w", lightErr)
	}
	// effectiveModel 是本次调用实际生效的模型名；轻量层读空即回退重型层，不引入任何默认值。
	effectiveModel := strings.TrimSpace(model)
	// trimmedLight 是裁剪首尾空白后的轻量层模型名；非空才覆盖重型层，空串说明未配置轻量层。
	if trimmedLight := strings.TrimSpace(lightModel); trimmedLight != "" {
		effectiveModel = trimmedLight
	}
	// apiKey、keyErr 保存受控读取到的密钥与失败原因；受控读取只返回审计、白名单与解密错误，不含密钥值。
	apiKey, keyErr := r.settings.ReadSensitiveSystem(ctx, userID, resaleAIKeySettingKey, resaleAIAuditAction, resaleStaleAIAuditResource)
	if keyErr != nil {
		return "", "", "", fmt.Errorf("读取 AI API 密钥失败: %w", keyErr)
	}
	return strings.TrimSpace(baseURL), apiKey, effectiveModel, nil
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
// 返回值是装配校验的失败原因，装配完整时为 nil。
func (r *ResaleStaleAIConfigReader) validate() error {
	if r == nil || r.settings == nil {
		return errors.New("滞销参谋 AI 配置读取适配器未初始化")
	}
	return nil
}

// 编译期确认适配器满足文本模型适配器定义的配置读取端口。
var _ AIConfigReader = (*ResaleStaleAIConfigReader)(nil)
