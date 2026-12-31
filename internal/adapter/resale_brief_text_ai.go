package adapter

import (
	"context"
	"errors"
	"fmt"
	"strings"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// resaleBriefAIAuditResource 是每日简报经营点评读取密钥时写入审计的资源名。
// 必须与选品解析（resale_candidate_parse）、上架写稿（resale_draft_write）、滞销参谋（resale_stale_advice）区分：
// 四者共用同一把系统密钥但用途不同，审计上必须能分辨「谁在什么时候为哪个用途取用了密钥」。
const resaleBriefAIAuditResource = "resale_daily_brief"

// resaleBriefCommentarySystemPrompt 是每日简报经营点评的系统提示词。
// 它只允许引用用户消息给出的聚合摘要数字，要求固定 JSON 形状输出便于后置解析，
// 并明确禁止商品标题、订单号、买家信息、链接与站外联系方式（应用层合规校验会拒收 vx/qq 等词）。
const resaleBriefCommentarySystemPrompt = "你是闲鱼转卖经营分析助手。只根据用户消息给出的聚合摘要数据，" +
	"用简体中文写 1-3 句客观的经营点评与关注建议，全文不超过 400 字；只能引用用户消息中给出的数字，不得编造数字，" +
	"不得提及商品标题、订单号、采购单或买家信息，不得输出任何链接或站外联系方式（如微信、vx、QQ、手机号）。" +
	"只输出一个 JSON 对象，形状为 {\"commentary\":\"点评文本\"}，不要输出其它文字。"

// resaleBriefCommentaryPayload 是简报点评模型被要求输出的 JSON 形状。
type resaleBriefCommentaryPayload struct {
	// Commentary 是面向卖家的经营点评文本；应用层还会做字数与合规校验。
	Commentary string `json:"commentary"`
}

// ResaleBriefAIConfigReader 把系统设置适配为每日简报点评模型所需的 AI 连接配置端口。
//
// 连接参数（地址、模型、密钥）与既有 AI 用例共用同一组系统设置键，只有审计资源名不同；
// 刻意不与 ResaleStaleAIConfigReader 共用类型，是为了让「用途」在类型层面可区分。
//
// 敏感边界：密钥只通过带访问审计的受控读取取得，只用于构造请求头；
// 任何日志、错误信息与返回值之外的输出都不包含密钥值。userID 无效时必须拒绝，不得回退到其他用户的配置。
type ResaleBriefAIConfigReader struct {
	// settings 提供普通设置读取与敏感设置受控读取能力。
	settings *SettingsRepository
}

// NewResaleBriefAIConfigReader 创建每日简报点评模型的 AI 配置读取适配器。
// settings 是组合根用 NewSettingsRepository(store) 构造的设置仓储；缺失时仍会构造成功，由 AIConfig 在入口处拒绝。
// 返回值是具体适配器指针，可直接传给 NewResaleBriefTextAI，也满足 AIConfigReader 端口。
func NewResaleBriefAIConfigReader(settings *SettingsRepository) *ResaleBriefAIConfigReader {
	return &ResaleBriefAIConfigReader{settings: settings}
}

// AIConfig 返回该用户当前生效的 API 地址、密钥与模型名。
//
// 返回值依次为端点地址、API 密钥、模型名与失败原因；密钥禁止写入日志、错误信息或任何对外输出。
// userID 必须为正数：密钥读取要按该用户身份留审计，非法身份一律拒绝而不是回退到默认配置。
// 模型名按轻量层口径返回：已配置 ai_light_model 时返回它，未配置（读空）时回退 ai_model；
// 两者都为空时返回空串，由文本模型适配器判断「未配置」并在发请求前返回错误，交应用层降级为规则文案。
// 读取轻量层设置本身失败时直接返回错误，不得静默改用重型模型。
func (r *ResaleBriefAIConfigReader) AIConfig(ctx context.Context, userID int64) (string, string, string, error) {
	// validateErr 保存装配校验的失败原因。
	if validateErr := r.validate(); validateErr != nil {
		return "", "", "", validateErr
	}
	if userID <= 0 {
		return "", "", "", errors.New("读取简报 AI 配置需要有效的用户身份")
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
	apiKey, keyErr := r.settings.ReadSensitiveSystem(ctx, userID, resaleAIKeySettingKey, resaleAIAuditAction, resaleBriefAIAuditResource)
	if keyErr != nil {
		return "", "", "", fmt.Errorf("读取 AI API 密钥失败: %w", keyErr)
	}
	return strings.TrimSpace(baseURL), apiKey, effectiveModel, nil
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
// 返回值是装配校验的失败原因，装配完整时为 nil。
func (r *ResaleBriefAIConfigReader) validate() error {
	if r == nil || r.settings == nil {
		return errors.New("每日简报 AI 配置读取适配器未初始化")
	}
	return nil
}

// 编译期确认适配器满足文本模型适配器定义的配置读取端口。
var _ AIConfigReader = (*ResaleBriefAIConfigReader)(nil)

// ResaleBriefTextAI 把应用层每日简报点评文本端口适配到 OpenAI 兼容的 chat completion 端点。
//
// 实现复用滞销参谋文本模型的单次调用与记账基础设施（inner），只替换提示词、生成上限与任务类型；
// 频率约束与 inner 一致：每次生成恰好发起至多一次 HTTP 请求，不循环、不重试、不并发，失败交应用层降级为规则文案。
//
// 敏感边界：用户消息只由应用层传入的统计日与聚合摘要行拼装，绝不包含商品标题、订单号、采购单 ID、买家 ID 或任何凭证；
// API Key 只写入请求头；错误文本只含固定文案与 HTTP 状态码，不含密钥、提示词与上游正文。
//
// 记账边界：inner.call 不记账，本适配器对每次实际模型调用（无论成败）恰好记一次账，任务类型固定为 resale_brief；
// 零请求配置失败与预算请求前拒绝不记账。
type ResaleBriefTextAI struct {
	// inner 是复用的文本模型调用基础设施，负责配置读取、单次 HTTP 请求与用量记账 helper。
	inner *ResaleStaleTextAI
}

// NewResaleBriefTextAI 创建每日简报点评文本模型适配器。
// reader 是简报专用 AI 配置读取端口，允许为 nil：未装配时由调用入口拒绝并保证零 HTTP 请求；
// recorders 是可选用量记账端口，取第一个生效，未提供或为 nil 时跳过记账。
// 返回值恒为非 nil 指针，避免组合根出现 typed-nil 端口。
func NewResaleBriefTextAI(reader *ResaleBriefAIConfigReader, recorders ...ResaleAIUsageRecorder) *ResaleBriefTextAI {
	// recorder 是最终生效的记账端口；调用方未提供时为 nil，表示不记账。
	var recorder ResaleAIUsageRecorder
	if len(recorders) > 0 {
		recorder = recorders[0]
	}
	// config 是传给 inner 的配置读取端口；reader 为 nil 时显式传 nil 接口，避免 typed-nil 进入 inner。
	var config AIConfigReader
	if reader != nil {
		config = reader
	}
	return &ResaleBriefTextAI{inner: NewResaleStaleTextAI(config, recorder)}
}

// newResaleBriefTextAIWithClientFactory 创建可注入出站客户端工厂的简报点评适配器。
// reader 与 recorder 语义同 NewResaleBriefTextAI；factory 按基础地址返回出站客户端，nil 时由 inner 回退生产默认工厂。
// 该构造器仅供测试把请求导向本地 httptest 替身服务器；生产装配应使用 NewResaleBriefTextAI。
func newResaleBriefTextAIWithClientFactory(reader *ResaleBriefAIConfigReader, recorder ResaleAIUsageRecorder, factory ResaleTextHTTPClientFactory) *ResaleBriefTextAI {
	// config 是传给 inner 的配置读取端口；reader 为 nil 时显式传 nil 接口，保证未装配时零 HTTP。
	var config AIConfigReader
	if reader != nil {
		config = reader
	}
	return &ResaleBriefTextAI{inner: NewResaleStaleTextAIWithClientFactory(config, recorder, factory)}
}

// GenerateBriefCommentary 根据聚合摘要生成简短中文经营点评。
// ctx 携带外层超时与取消信号；userID 必须为正数，非法身份在发请求前拒绝（零 HTTP、零记账）；
// prompt 只含统计日与脱敏摘要行。返回值是裁剪首尾空白后的点评文本与失败原因；
// 实际模型调用的失败路径按滞销参谋同一口径对同一次失败恰好记一次账（任务类型 resale_brief），
// 零请求配置失败与预算请求前拒绝不记账；错误文本不含上游正文与密钥。
func (a *ResaleBriefTextAI) GenerateBriefCommentary(ctx context.Context, userID int64, prompt resaleapp.BriefCommentaryPrompt) (string, error) {
	if a == nil || a.inner == nil {
		return "", newResaleAIStageError(resaleAIErrorKindConfig, "简报点评文本模型适配器未初始化")
	}
	if userID <= 0 {
		return "", errors.New("生成简报点评需要有效的用户身份")
	}
	// payload 是模型应输出的 JSON 形状。
	payload := &resaleBriefCommentaryPayload{}
	// call 是一次调用的统一结果；请求阶段失败时 err 非 nil，inner.call 本身不记账。
	call := a.inner.call(ctx, userID, buildResaleBriefCommentaryPrompt(prompt), resaleBriefCommentarySystemPrompt, resaleapp.DailyBriefTextAIMaxTokens)
	if call.err != nil {
		a.inner.record(ctx, userID, call, db.ResaleAIUsageTaskBrief, resaleAIFailureKind(ctx, call.err, ""))
		return "", call.err
	}
	// decodeErr 保存模型正文无法解析为点评对象的失败原因；按解码失败归类后交应用层回退。
	if decodeErr := decodeResaleTextJSONObject(call.content, payload); decodeErr != nil {
		a.inner.record(ctx, userID, call, db.ResaleAIUsageTaskBrief, resaleAIErrorKindDecode)
		return "", decodeErr
	}
	// commentary 是裁剪后的点评文本；为空视为模型未给出可用内容。
	commentary := strings.TrimSpace(payload.Commentary)
	if commentary == "" {
		a.inner.record(ctx, userID, call, db.ResaleAIUsageTaskBrief, resaleAIErrorKindEmptyContent)
		return "", newResaleAIStageError(resaleAIErrorKindEmptyContent, "简报点评模型未返回点评文本")
	}
	a.inner.record(ctx, userID, call, db.ResaleAIUsageTaskBrief, "")
	return commentary, nil
}

// buildResaleBriefCommentaryPrompt 把统计日与聚合摘要行拼成简报点评的用户消息。
// prompt 只含应用层脱敏后的 StatDate 与 SummaryLines；逐行裁剪首尾空白、跳过空行，
// 单条超过 DailyBriefPromptSummaryMaxRunes 个 rune 时按 rune 截断，避免切断多字节字符。
// 返回值是可直接交给模型的文本；其中不会出现任何标题、订单号、采购单 ID、买家 ID 或凭证。
func buildResaleBriefCommentaryPrompt(prompt resaleapp.BriefCommentaryPrompt) string {
	// builder 累积用户消息文本；首行固定为统计日，其后每行一条摘要。
	var builder strings.Builder
	builder.WriteString("统计日: ")
	builder.WriteString(strings.TrimSpace(prompt.StatDate))
	// line 是当前待拼入的原始摘要行；裁剪后为空则跳过，不产生空行噪声。
	for _, line := range prompt.SummaryLines {
		// trimmed 是裁剪首尾空白后的摘要行内容。
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		// runes 是摘要行的 rune 序列；超长按 rune 数截断，保证多字节字符完整。
		runes := []rune(trimmed)
		if len(runes) > resaleapp.DailyBriefPromptSummaryMaxRunes {
			runes = runes[:resaleapp.DailyBriefPromptSummaryMaxRunes]
		}
		builder.WriteString("\n")
		builder.WriteString(string(runes))
	}
	return builder.String()
}

// 编译期确认适配器满足应用层每日简报点评文本端口。
var _ resaleapp.DailyBriefTextAI = (*ResaleBriefTextAI)(nil)
