package adapter

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// 视觉链路与面单 OCR 使用的系统设置键名与审计资源名。
// 视觉模型名与通用模型名刻意分开：管理员可以为多模态单独指定模型，
// 未配置时必须明确报错，绝不回退 ai_model 或 ai_light_model 把纯文本模型当成视觉模型发图。
const (
	// resaleAIVisionModelSettingKey 是视觉链路模型名称的系统设置键；由管理员单独配置，缺省即视为未配置。
	resaleAIVisionModelSettingKey = "ai_vision_model"
	// resaleVisionAuditResource 是视觉链路读取密钥时写入审计的资源名，覆盖多模态选品与验货视觉预填。
	resaleVisionAuditResource = "resale_vision"
	// resaleOcrAuditResource 是面单 OCR 读取密钥时写入审计的资源名；与视觉预填共用密钥但用途不同，必须能分辨。
	resaleOcrAuditResource = "resale_ocr"
	// resaleDenoiseAuditResource 是行情样本去噪读取密钥时写入审计的资源名；与选品解析、写稿互相独立。
	resaleDenoiseAuditResource = "resale_market_denoise"
)

// ResaleAIVisionConfigReader 把系统设置适配为视觉链路所需的 AI 连接配置端口。
//
// 与选品解析的 ResaleAIConfigReader 刻意分成两个类型：视觉链路只读 ai_vision_model，不回退 ai_model/ai_light_model，
// 审计资源也不相同；共用一个类型会让「用途」与「模型来源」在类型层面不可区分。
//
// 敏感边界：密钥只通过带访问审计的受控读取取得，只用于构造请求头；
// 任何日志、错误信息与返回值之外的输出都不包含密钥值。userID 无效时必须拒绝，不得回退到其他用户的配置。
type ResaleAIVisionConfigReader struct {
	// settings 提供普通设置读取与敏感设置受控读取能力。
	settings *SettingsRepository
}

// NewResaleAIVisionConfigReader 创建视觉链路的 AI 配置读取适配器。
// settings 缺失时仍会构造成功，由 AIConfig 在入口处拒绝，避免半构造对象被误用。
func NewResaleAIVisionConfigReader(settings *SettingsRepository) *ResaleAIVisionConfigReader {
	return &ResaleAIVisionConfigReader{settings: settings}
}

// AIConfig 返回该用户当前生效的 API 地址、密钥与视觉模型名。
//
// 返回值依次为端点地址、API 密钥、模型名与失败原因；密钥禁止写入日志、错误信息或任何对外输出。
// 模型名只取 ai_vision_model：读取失败或为空都明确返回错误，绝不回退 ai_model/ai_light_model。
// 模型名与地址校验发生在读取密钥之前，失败时不会留下任何秘密访问审计。
func (r *ResaleAIVisionConfigReader) AIConfig(ctx context.Context, userID int64) (string, string, string, error) {
	// validateErr 保存装配校验的失败原因。
	if validateErr := r.validate(); validateErr != nil {
		return "", "", "", validateErr
	}
	return readResaleVisionModelConfig(ctx, r.settings, userID, resaleVisionAuditResource)
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
func (r *ResaleAIVisionConfigReader) validate() error {
	if r == nil || r.settings == nil {
		return errors.New("视觉链路 AI 配置读取适配器未初始化")
	}
	return nil
}

// 编译期确认适配器满足视觉链路定义的配置读取端口。
var _ AIConfigReader = (*ResaleAIVisionConfigReader)(nil)

// ResaleAIOcrConfigReader 把系统设置适配为面单 OCR 所需的 AI 连接配置端口。
//
// 与视觉链路的 ResaleAIVisionConfigReader 读取同一组设置键（ai_api_url、ai_vision_model、ai_api_key），
// 但审计资源名区分成 resale_ocr：OCR 与视觉预填共用同一把 Key 与同一个视觉模型，审计上仍必须可分辨用途。
//
// 敏感边界：密钥只通过带访问审计的受控读取取得，只用于构造请求头；
// 任何日志、错误信息与返回值之外的输出都不包含密钥值。userID 无效时必须拒绝，不得回退到其他用户的配置。
type ResaleAIOcrConfigReader struct {
	// settings 提供普通设置读取与敏感设置受控读取能力。
	settings *SettingsRepository
}

// NewResaleAIOcrConfigReader 创建面单 OCR 的 AI 配置读取适配器。
// settings 缺失时仍会构造成功，由 AIConfig 在入口处拒绝，避免半构造对象被误用。
func NewResaleAIOcrConfigReader(settings *SettingsRepository) *ResaleAIOcrConfigReader {
	return &ResaleAIOcrConfigReader{settings: settings}
}

// AIConfig 返回该用户当前生效的 API 地址、密钥与视觉模型名。
//
// 返回值依次为端点地址、API 密钥、模型名与失败原因；密钥禁止写入日志、错误信息或任何对外输出。
// 模型名只取 ai_vision_model：读取失败或为空都明确返回错误，绝不回退 ai_model/ai_light_model。
// 模型名与地址校验发生在读取密钥之前，失败时不会留下任何秘密访问审计。
func (r *ResaleAIOcrConfigReader) AIConfig(ctx context.Context, userID int64) (string, string, string, error) {
	// validateErr 保存装配校验的失败原因。
	if validateErr := r.validate(); validateErr != nil {
		return "", "", "", validateErr
	}
	return readResaleVisionModelConfig(ctx, r.settings, userID, resaleOcrAuditResource)
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
func (r *ResaleAIOcrConfigReader) validate() error {
	if r == nil || r.settings == nil {
		return errors.New("面单 OCR AI 配置读取适配器未初始化")
	}
	return nil
}

// 编译期确认适配器满足面单 OCR 定义的配置读取端口。
var _ AIConfigReader = (*ResaleAIOcrConfigReader)(nil)

// readResaleVisionModelConfig 读取视觉类用途（视觉链路与面单 OCR）共享的连接配置。
// settings 必须非 nil（由调用方 validate 保证）；userID 是读取密钥时留审计的使用者身份，必须为正数；
// auditResource 是本次密钥读取写入审计的资源名，由调用方按用途区分。
// 返回端点地址、API 密钥、视觉模型名与失败原因；模型名读取失败或为空都在读取密钥之前直接失败。
func readResaleVisionModelConfig(ctx context.Context, settings *SettingsRepository, userID int64, auditResource string) (string, string, string, error) {
	if userID <= 0 {
		return "", "", "", errors.New("读取 AI 配置需要有效的用户身份")
	}
	// baseURL、urlErr 保存端点地址与读取失败原因。
	baseURL, urlErr := settings.GetSystem(ctx, resaleAIURLSettingKey)
	if urlErr != nil {
		return "", "", "", fmt.Errorf("读取 AI API 地址失败: %w", urlErr)
	}
	// visionModel、modelErr 保存视觉模型名称与读取失败原因；缺键时仓储返回空串而不是错误。
	visionModel, modelErr := settings.GetSystem(ctx, resaleAIVisionModelSettingKey)
	if modelErr != nil {
		return "", "", "", fmt.Errorf("读取 AI 视觉模型名称失败: %w", modelErr)
	}
	// trimmedVision 是裁剪首尾空白后的视觉模型名；空串说明未配置，必须明确拒绝而不是回退到纯文本模型。
	trimmedVision := strings.TrimSpace(visionModel)
	if trimmedVision == "" {
		return "", "", "", errors.New("未配置 AI 视觉模型（ai_vision_model），不回退到文本模型")
	}
	// apiKey、keyErr 保存受控读取到的密钥与失败原因。
	// 数据库的受控读取只返回审计、白名单与解密错误，这些错误不含密钥值，因此可以原样包装传播。
	apiKey, keyErr := settings.ReadSensitiveSystem(ctx, userID, resaleAIKeySettingKey, resaleAIAuditAction, auditResource)
	if keyErr != nil {
		return "", "", "", fmt.Errorf("读取 AI API 密钥失败: %w", keyErr)
	}
	return strings.TrimSpace(baseURL), apiKey, trimmedVision, nil
}

// ResaleAIDenoiseConfigReader 把系统设置适配为行情样本去噪所需的 AI 连接配置端口。
//
// 与选品解析、视觉链路的配置读取器刻意分成不同用途的类型：连接参数同源，但审计资源名为 resale_market_denoise，
// 去噪失败时由应用层走确定性规则降级，因此读取失败必须作为错误返回而不是静默改用其他模型。
//
// 敏感边界：密钥只通过带访问审计的受控读取取得，只用于构造请求头；
// 任何日志、错误信息与返回值之外的输出都不包含密钥值。userID 无效时必须拒绝，不得回退到其他用户的配置。
type ResaleAIDenoiseConfigReader struct {
	// settings 提供普通设置读取与敏感设置受控读取能力。
	settings *SettingsRepository
}

// NewResaleAIDenoiseConfigReader 创建行情样本去噪的 AI 配置读取适配器。
// settings 缺失时仍会构造成功，由 AIConfig 在入口处拒绝，避免半构造对象被误用。
func NewResaleAIDenoiseConfigReader(settings *SettingsRepository) *ResaleAIDenoiseConfigReader {
	return &ResaleAIDenoiseConfigReader{settings: settings}
}

// AIConfig 返回该用户当前生效的 API 地址、密钥与模型名。
//
// 返回值依次为端点地址、API 密钥、模型名与失败原因；密钥禁止写入日志、错误信息或任何对外输出。
// 模型名按轻量层口径返回：已配置 ai_light_model 时返回它，未配置（读空）时回退 ai_model；
// 两者都为空时返回空串，由去噪适配器判断「未配置」并交给应用层走确定性规则降级。
// 读取轻量层设置本身失败时直接返回错误，不得静默改用重型模型。
func (r *ResaleAIDenoiseConfigReader) AIConfig(ctx context.Context, userID int64) (string, string, string, error) {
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
	// effectiveModel 是本次去噪实际生效的模型名；轻量层读空即回退重型层，不引入任何默认值。
	effectiveModel := strings.TrimSpace(model)
	// trimmedLight 是裁剪首尾空白后的轻量层模型名；非空才覆盖重型层，空串说明未配置轻量层。
	if trimmedLight := strings.TrimSpace(lightModel); trimmedLight != "" {
		effectiveModel = trimmedLight
	}
	// apiKey、keyErr 保存受控读取到的密钥与失败原因；受控读取只返回审计、白名单与解密错误，不含密钥值。
	apiKey, keyErr := r.settings.ReadSensitiveSystem(ctx, userID, resaleAIKeySettingKey, resaleAIAuditAction, resaleDenoiseAuditResource)
	if keyErr != nil {
		return "", "", "", fmt.Errorf("读取 AI API 密钥失败: %w", keyErr)
	}
	return strings.TrimSpace(baseURL), apiKey, effectiveModel, nil
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
func (r *ResaleAIDenoiseConfigReader) validate() error {
	if r == nil || r.settings == nil {
		return errors.New("行情去噪 AI 配置读取适配器未初始化")
	}
	return nil
}

// 编译期确认适配器满足去噪定义的配置读取端口。
var _ AIConfigReader = (*ResaleAIDenoiseConfigReader)(nil)
