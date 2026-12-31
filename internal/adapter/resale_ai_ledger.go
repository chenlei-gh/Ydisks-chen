package adapter

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"xianyu-go/internal/db"
)

// 转卖 AI 用量记账的状态取值；账本只接受这两个值，任何其它取值都会被账本直接拒收。
const (
	// resaleAIUsageStatusSuccess 表示本次模型调用拿到了可用结果。
	resaleAIUsageStatusSuccess = "success"
	// resaleAIUsageStatusFailed 表示本次模型调用失败；失败时三项 token 一律按 0 记账。
	resaleAIUsageStatusFailed = "failed"
)

// 转卖 AI 用量记账的受控失败分类标签；账本只落这些短标签，绝不落原始错误文本、上游正文或凭证。
// 新增标签前必须确认迁移列宽足够（error_kind 为 64 字符），并同步更新本文件登记的清单。
const (
	// resaleAIErrorKindConfig 是配置类失败：读取 AI 配置失败，或地址、密钥、模型未配置；这类失败不会发出任何请求。
	resaleAIErrorKindConfig = "config"
	// resaleAIErrorKindCancelled 是调用方主动取消了本次调用。
	resaleAIErrorKindCancelled = "cancelled"
	// resaleAIErrorKindTimeout 是调用方上下文超时或传输层超时。
	resaleAIErrorKindTimeout = "timeout"
	// resaleAIErrorKindHTTPStatus 是上游返回了非 2xx 状态码；上游正文一律不落库。
	resaleAIErrorKindHTTPStatus = "http_status"
	// resaleAIErrorKindRequestError 是请求没能完成：出站客户端构造失败、请求构造失败、连接失败或响应读取失败。
	resaleAIErrorKindRequestError = "request_error"
	// resaleAIErrorKindDecode 是响应正文不是合法 JSON，或模型正文无法解析为结构化字段。
	resaleAIErrorKindDecode = "decode"
	// resaleAIErrorKindEmptyContent 是响应没有候选，或候选里没有可解析的正文。
	resaleAIErrorKindEmptyContent = "empty_content"
	// resaleAIErrorKindInvalidContent 是解码成功但未通过本地落地校验，例如写稿缺标题、超长或含未落地断言。
	resaleAIErrorKindInvalidContent = "invalid_content"
	// resaleAIErrorKindUnknown 是无法归入以上任何标签的失败兜底。
	resaleAIErrorKindUnknown = "unknown"
)

// resaleAIUsageRecordTimeout 是单次用量记账的独立超时；记账是旁路，不能因为账本慢而拖住调用方。
const resaleAIUsageRecordTimeout = 2 * time.Second

// ResaleAIUsageRecorder 是转卖 AI 用量记账的窄端口，由本适配器（消费者）定义并保持最小。
// 它只声明记账真正需要的那一个方法；实现方按使用者归属落库，不保存提示词、响应正文与任何凭证。
type ResaleAIUsageRecorder interface {
	// Record 追加一条转卖 AI 用量摘要；record 的 UserID 必须为正数，TaskType 必须是已登记的转卖任务类型。
	Record(ctx context.Context, record db.ResaleAIUsageRecord) error
}

// resaleAIStageError 给既有失败错误附加受控阶段标签，只用于用量记账归类。
// Error() 返回的文本与引入本类型之前逐字一致，因此调用方按文本判断的行为完全不变；
// cause 保留原始错误链，errors.Is 与 errors.As 仍能穿透到真实原因（例如传输层超时）。
type resaleAIStageError struct {
	// stage 是本次失败发生的受控阶段标签，取值来自本文件登记的标签常量。
	stage string
	// message 是对外暴露的错误文本，与引入本类型之前逐字一致，且不含凭证、提示词与上游正文。
	message string
	// cause 是被包装的原始错误；nil 表示该失败点没有需要保留的底层原因。
	cause error
}

// Error 返回对外暴露的错误文本；文本与引入本类型之前逐字一致。
func (e *resaleAIStageError) Error() string {
	return e.message
}

// Unwrap 返回被包装的原始错误链；nil 表示没有底层原因。
func (e *resaleAIStageError) Unwrap() error {
	return e.cause
}

// newResaleAIStageError 构造带受控阶段标签的错误。
// stage 必须是本文件登记的受控标签；message 是对外暴露的错误文本，不得包含凭证、提示词或上游正文。
func newResaleAIStageError(stage, message string) error {
	return &resaleAIStageError{stage: stage, message: message}
}

// wrapResaleAIStageError 给已有错误附加受控阶段标签并保留原始错误链；err 为 nil 时返回 nil，避免把成功路径包装成失败。
// 包装后 Error() 文本与原错误逐字一致，调用方按文本判断的行为不变。
func wrapResaleAIStageError(stage string, err error) error {
	if err == nil {
		return nil
	}
	return &resaleAIStageError{stage: stage, message: err.Error(), cause: err}
}

// resaleAIProviderHost 只提取模型服务地址的主机名，不含端口、路径、查询串与凭证。
// baseURL 是管理员配置的端点地址；解析失败或地址里没有主机时返回空串，绝不回退为完整地址。
func resaleAIProviderHost(baseURL string) string {
	// parsed、parseErr 分别是端点地址的解析结果与解析失败原因。
	parsed, parseErr := url.Parse(strings.TrimSpace(baseURL))
	if parseErr != nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

// resaleAIFailureKind 把一次模型调用失败归类为受控标签，绝不返回原始错误文本。
// 判定顺序刻意固定：先看调用方上下文（取消与超时优先于任何阶段标签），再看传输层是否超时，
// 然后才取调用点已知的阶段标签，最后才回落到错误链上携带的阶段标签；无法归类时落到 unknown。
// ctx 是本次调用使用的上下文；err 是失败原因；stage 是调用点已知的阶段标签，没有时传空串。
// 返回值是本文件登记的受控标签；err 为 nil 时返回空串。
func resaleAIFailureKind(ctx context.Context, err error, stage string) string {
	if err == nil {
		return ""
	}
	// ctxErr 是调用方上下文的终止原因；nil 表示上下文仍然有效。
	if ctxErr := ctx.Err(); ctxErr != nil {
		if errors.Is(ctxErr, context.Canceled) {
			return resaleAIErrorKindCancelled
		}
		if errors.Is(ctxErr, context.DeadlineExceeded) {
			return resaleAIErrorKindTimeout
		}
	}
	// timeoutErr 是错误链中第一个声明 Timeout 的传输层错误；命中即归为超时。
	var timeoutErr interface{ Timeout() bool }
	if errors.As(err, &timeoutErr) && timeoutErr.Timeout() {
		return resaleAIErrorKindTimeout
	}
	if stage != "" {
		return stage
	}
	// stageErr 是错误链中第一个带受控阶段标签的错误。
	var stageErr *resaleAIStageError
	if errors.As(err, &stageErr) && stageErr.stage != "" {
		return stageErr.stage
	}
	return resaleAIErrorKindUnknown
}

// nonNegativeResaleAIInt 把整数钳制到非负；账本拒绝负数，上游异常值不得让整条记账被账本拒收。
func nonNegativeResaleAIInt(value int) int {
	if value < 0 {
		return 0
	}
	return value
}

// nonNegativeResaleAIInt64 把 64 位整数钳制到非负；实测耗时可能因时钟回拨为负，必须钳制而不是让整条记账被账本拒收。
func nonNegativeResaleAIInt64(value int64) int64 {
	if value < 0 {
		return 0
	}
	return value
}

// recordResaleAIUsageFor 组装并追加一条转卖 AI 用量摘要；记账是纯旁路，任何失败都不得改变主流程结果。
// 只写入使用者主键、模型服务主机名、实际发出的模型名、任务类型、token 用量、实测耗时与受控分类，
// 绝不写入提示词、粘贴原文、响应正文、凭证、完整地址与原始错误文本。
// recorder 为 nil 时直接返回，对应未接入记账的装配形态。
// ctx 只用于派生记账上下文：记账上下文与调用方取消信号脱钩并带独立超时，
// 确保已经发生的失败调用仍有机会留下用量记录，同时不会让记账挂住调用方。
// userID 是发起调用的使用者主键；baseURL 只用于提取主机名；model 是实际发出的模型名；
// taskType 是转卖任务类型；usage 是上游返回的 token 用量，上游缺失时为零值；
// durationMS 是本次请求的实测耗时（毫秒）；errorKind 是失败时的受控标签，成功时必须传空串。
func recordResaleAIUsageFor(
	ctx context.Context,
	recorder ResaleAIUsageRecorder,
	userID int64,
	baseURL, model, taskType string,
	usage resaleAIChatUsage,
	durationMS int64,
	errorKind string,
) {
	// 未装配 recorder 或模型名为空时跳过：零请求配置失败按偏离 19 不写账本，空白模型也不得触发仓储拒收。
	if recorder == nil || strings.TrimSpace(model) == "" {
		return
	}
	// status 是本次调用的结果：errorKind 为空即成功，否则为失败；账本只接受这两个取值。
	status := resaleAIUsageStatusSuccess
	if errorKind != "" {
		status = resaleAIUsageStatusFailed
	}
	// record 是待落库的用量摘要；token 与耗时在此统一钳制到非负，避免上游异常值让整条记录被账本拒收。
	record := db.ResaleAIUsageRecord{
		UserID:           userID,
		Provider:         resaleAIProviderHost(baseURL),
		Model:            strings.TrimSpace(model),
		TaskType:         taskType,
		PromptTokens:     nonNegativeResaleAIInt(usage.PromptTokens),
		CompletionTokens: nonNegativeResaleAIInt(usage.CompletionTokens),
		TotalTokens:      nonNegativeResaleAIInt(usage.TotalTokens),
		DurationMS:       nonNegativeResaleAIInt64(durationMS),
		Status:           status,
		ErrorKind:        errorKind,
	}
	// recordCtx、cancel 分别是独立的记账上下文及其取消函数；脱钩调用方取消信号是为了让已发生的调用仍能记账。
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), resaleAIUsageRecordTimeout)
	defer cancel()
	// 记账写入失败只丢弃该错误，绝不回传给主流程，也绝不写入日志：旁路失败不是使用者可见的故障，
	// 而把错误文本写进日志会新增凭证泄露面。
	_ = recorder.Record(recordCtx, record)
}

// recordResaleAIParseUsage 记录一次选品解析的用量摘要；任务类型固定为选品解析，不接受调用方改写。
// 参数语义与 recordResaleAIUsageFor 完全一致：userID 是发起解析的使用者，baseURL 只用于提取主机名，
// model 是实际发出的模型名，usage 是上游 token 用量，durationMS 是实测耗时（毫秒），errorKind 是失败时的受控标签。
func recordResaleAIParseUsage(
	ctx context.Context,
	recorder ResaleAIUsageRecorder,
	userID int64,
	baseURL, model string,
	usage resaleAIChatUsage,
	durationMS int64,
	errorKind string,
) {
	recordResaleAIUsageFor(ctx, recorder, userID, baseURL, model, db.ResaleAIUsageTaskParse, usage, durationMS, errorKind)
}

// recordResaleAIDraftUsage 记录一次上架写稿的用量摘要；任务类型固定为上架写稿，不接受调用方改写。
// 参数语义与 recordResaleAIUsageFor 完全一致：userID 是发起写稿的使用者，baseURL 只用于提取主机名，
// model 是实际发出的模型名，usage 是上游 token 用量，durationMS 是实测耗时（毫秒），errorKind 是失败时的受控标签。
func recordResaleAIDraftUsage(
	ctx context.Context,
	recorder ResaleAIUsageRecorder,
	userID int64,
	baseURL, model string,
	usage resaleAIChatUsage,
	durationMS int64,
	errorKind string,
) {
	recordResaleAIUsageFor(ctx, recorder, userID, baseURL, model, db.ResaleAIUsageTaskDraft, usage, durationMS, errorKind)
}

// recordResaleAIVisionUsage 记录一次视觉链路调用的用量摘要；任务类型固定为视觉，不接受调用方改写。
// 视觉链路包含多模态选品解析与验货视觉预填，两者共用同一任务类型，便于集中观察多模态调用成本。
// 参数语义与 recordResaleAIUsageFor 完全一致：userID 是发起调用的使用者，baseURL 只用于提取主机名，
// model 是实际发出的模型名，usage 是上游 token 用量，durationMS 是实测耗时（毫秒），errorKind 是失败时的受控标签。
func recordResaleAIVisionUsage(
	ctx context.Context,
	recorder ResaleAIUsageRecorder,
	userID int64,
	baseURL, model string,
	usage resaleAIChatUsage,
	durationMS int64,
	errorKind string,
) {
	recordResaleAIUsageFor(ctx, recorder, userID, baseURL, model, db.ResaleAIUsageTaskVision, usage, durationMS, errorKind)
}

// recordResaleAIOcrUsage 记录一次快递面单 OCR 的用量摘要；任务类型固定为 OCR，不接受调用方改写。
// OCR 与视觉预填共用同一个视觉模型配置，但任务类型独立成组，便于单独核对面单识别成本。
// 参数语义与 recordResaleAIUsageFor 完全一致：userID 是发起识别的使用者，baseURL 只用于提取主机名，
// model 是实际发出的模型名，usage 是上游 token 用量，durationMS 是实测耗时（毫秒），errorKind 是失败时的受控标签。
func recordResaleAIOcrUsage(
	ctx context.Context,
	recorder ResaleAIUsageRecorder,
	userID int64,
	baseURL, model string,
	usage resaleAIChatUsage,
	durationMS int64,
	errorKind string,
) {
	recordResaleAIUsageFor(ctx, recorder, userID, baseURL, model, db.ResaleAIUsageTaskOcr, usage, durationMS, errorKind)
}

// recordResaleAIDenoiseUsage 记录一次行情样本去噪的用量摘要；任务类型固定为去噪，不接受调用方改写。
// 去噪使用文本模型而非视觉模型，因此任务类型与视觉/OCR 分开，便于对比两类调用的成本占比。
// 参数语义与 recordResaleAIUsageFor 完全一致：userID 是发起去噪的使用者，baseURL 只用于提取主机名，
// model 是实际发出的模型名，usage 是上游 token 用量，durationMS 是实测耗时（毫秒），errorKind 是失败时的受控标签。
func recordResaleAIDenoiseUsage(
	ctx context.Context,
	recorder ResaleAIUsageRecorder,
	userID int64,
	baseURL, model string,
	usage resaleAIChatUsage,
	durationMS int64,
	errorKind string,
) {
	recordResaleAIUsageFor(ctx, recorder, userID, baseURL, model, db.ResaleAIUsageTaskDenoise, usage, durationMS, errorKind)
}
