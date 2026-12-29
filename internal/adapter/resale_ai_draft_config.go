package adapter

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// resaleAIDraftAuditResource 是上架写稿读取密钥时写入审计的资源名。
// 必须与选品解析的 resale_candidate_parse 区分开：两者共用同一把密钥但用途不同，
// 审计上必须能分辨「谁在什么时候为哪个用途取用了密钥」，否则事后无法定位泄露面。
const resaleAIDraftAuditResource = "resale_draft_write"

// resaleAIDraftLightModelSettingKey 是轻量层模型名称的系统设置键；上架写稿属于只做短文本生成的轻量用例。
const resaleAIDraftLightModelSettingKey = "ai_light_model"

// ResaleAIDraftConfigReader 把系统设置适配为上架写稿所需的 AI 连接配置端口。
//
// 与选品解析的 ResaleAIConfigReader 刻意分成两个类型：连接参数（地址、模型、密钥）完全共用同一组系统设置，
// 但审计资源名不同；共用一个类型会让「用途」在类型层面不可区分，后续维护时容易把两个用途的审计混成一条。
//
// 敏感边界：密钥只通过带访问审计的受控读取取得，只用于构造请求头；
// 任何日志、错误信息与返回值之外的输出都不包含密钥值。userID 无效时必须拒绝，
// 不得回退到其他用户的配置。
type ResaleAIDraftConfigReader struct {
	// settings 提供普通设置读取与敏感设置受控读取能力。
	settings *SettingsRepository
}

// NewResaleAIDraftConfigReader 创建上架写稿的 AI 配置读取适配器。
// settings 缺失时仍会构造成功，由 AIConfig 在入口处拒绝，避免半构造对象被误用。
func NewResaleAIDraftConfigReader(settings *SettingsRepository) *ResaleAIDraftConfigReader {
	return &ResaleAIDraftConfigReader{settings: settings}
}

// AIConfig 返回该用户当前生效的 API 地址、密钥与模型名。
//
// 返回值依次为端点地址、API 密钥、模型名与失败原因；密钥禁止写入日志、错误信息或任何对外输出。
// userID 必须为正数：密钥读取要按该用户身份留审计，非法身份一律拒绝而不是回退到默认配置。
// 模型名按轻量层口径返回：已配置 ai_light_model 时返回它，未配置（读空）时回退 ai_model；
// 两者都为空时返回空串，由写稿器判断「未配置」并交给应用层降级为确定性模板。
// 读取轻量层设置本身失败时直接返回错误，不得静默改用重型模型。
func (r *ResaleAIDraftConfigReader) AIConfig(ctx context.Context, userID int64) (string, string, string, error) {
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
	// effectiveModel 是本次写稿实际生效的模型名；轻量层读空即回退重型层，不引入任何默认值。
	effectiveModel := strings.TrimSpace(model)
	// trimmedLight 是裁剪首尾空白后的轻量层模型名；非空才覆盖重型层，空串说明未配置轻量层。
	if trimmedLight := strings.TrimSpace(lightModel); trimmedLight != "" {
		effectiveModel = trimmedLight
	}
	// apiKey、keyErr 保存受控读取到的密钥与失败原因；受控读取只返回审计、白名单与解密错误，不含密钥值。
	apiKey, keyErr := r.settings.ReadSensitiveSystem(ctx, userID, resaleAIKeySettingKey, resaleAIAuditAction, resaleAIDraftAuditResource)
	if keyErr != nil {
		return "", "", "", fmt.Errorf("读取 AI API 密钥失败: %w", keyErr)
	}
	return strings.TrimSpace(baseURL), apiKey, effectiveModel, nil
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
func (r *ResaleAIDraftConfigReader) validate() error {
	if r == nil || r.settings == nil {
		return errors.New("上架写稿 AI 配置读取适配器未初始化")
	}
	return nil
}

// 编译期确认适配器满足写稿器定义的配置读取端口。
var _ AIConfigReader = (*ResaleAIDraftConfigReader)(nil)
