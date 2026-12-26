package resale

import (
	"context"
	"regexp"
	"strings"
)

const (
	// maxDraftDegradedReasonRunes 是写稿降级原因的长度上限；降级原因来自外部错误，必须收敛后才能入库与回显。
	maxDraftDegradedReasonRunes = 200
	// degradedReasonUnconfiguredAI 是未配置 AI 时的降级原因。
	degradedReasonUnconfiguredAI = "未配置 AI，标题与描述来自确定性模板，需人工审核"
	// degradedReasonWriteFailedPrefix 是写稿失败降级原因的前缀，后面拼接的失败原因必须先脱敏再落库。
	degradedReasonWriteFailedPrefix = "AI 写稿失败，标题与描述来自确定性模板，需人工审核："
)

// degradedReasonSecretPatterns 是降级原因中必须擦除的凭证形态，按下标与 degradedReasonRedactions 一一对应。
// 应用层不能信任写稿端口的错误文本：端口契约无法约束实现方，而降级原因会持久化并通过 API 回显，
// 因此必须在这里做确定性脱敏，而不是依赖「当前适配器恰好不返回凭证」。
// 匹配顺序不可调整：地址内嵌身份与 Cookie 头必须先整体擦除，否则其中的 user:pass 或分号分隔的
// 多个键值会被后续窄规则切碎后残留；Bearer/Basic 必须先于键值规则，否则「Authorization: Bearer」
// 会把授权方案当键值擦掉而留下后面的令牌本体。
var degradedReasonSecretPatterns = []*regexp.Regexp{
	// urlUserinfoPattern 匹配「协议://用户:密码@」形式的地址内嵌身份。
	regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.\-]*://)[^/\s?#@]*@`),
	// cookieHeaderPattern 匹配 Cookie 头的整段值（含分号分隔的多个键值），直到空白或引号为止。
	regexp.MustCompile(`(?i)\bcookie\s*[:=]\s*[^\s"',;]+(?:\s*;\s*[^\s"',;]+)*`),
	// authSchemePattern 匹配 Bearer 与 Basic 授权方案后面的令牌本体。
	regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=\-]+`),
	// secretKeyValuePattern 匹配「敏感键名 + 分隔符 + 值」形式；键名允许带前后缀，
	// 否则 _tb_token_ 这类平台内部键会被漏掉而把值留在降级原因里。
	regexp.MustCompile(`(?i)(api[_-]?key|token|secret|password|passwd|authorization)[\w\-]*\s*[:=]\s*["']?[^\s"',;&]+`),
	// vendorKeyPattern 匹配 sk- 前缀的厂商密钥，覆盖没有键名的裸密钥形态。
	regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{8,}`),
}

// degradedReasonRedactions 与 degradedReasonSecretPatterns 按下标对应，给出擦除后的占位文本。
// 占位文本保留键名或协议前缀，让使用者仍能看出「这里原本是一个凭证」，而不是把整条原因抹成空白。
var degradedReasonRedactions = []string{"${1}***@", "Cookie=***", "${1} ***", "${1}=***", "sk-***"}

// writeDraftContent 调用写稿端口生成标题与描述；未配置 AI 或写稿失败时降级为确定性模板。
// 降级不构成错误：草稿仍然生成，调用方必须人工审核后才发布。
// 降级原因随结果一起返回并落库：使用者必须能直接看到「这份文案不是 AI 写的」，
// 而不是只能从文案风格里猜；失败原因来自外部，脱敏与长度收敛由 normalizeDraft 统一完成。
func (s *DraftService) writeDraftContent(ctx context.Context, userID int64, purchase Purchase, inspection Inspection) DraftWriteResult {
	if s.writer == nil {
		// template 是确定性模板文案，附带未配置 AI 的降级原因。
		template := buildDraftTemplate(purchase, inspection)
		template.DegradedReason = degradedReasonUnconfiguredAI
		return template
	}
	// written、writeErr 保存写稿结果与失败原因。
	written, writeErr := s.writer.WriteDraft(ctx, userID, DraftWriteInput{
		PurchaseTitle: purchase.Title,
		Category:      purchase.Category,
		ConditionNote: purchase.ConditionNote,
		Accessories:   purchase.Accessories,
		SerialNo:      inspection.SerialNo,
		FlawNote:      inspection.FlawNote,
		Unboxed:       inspection.Unboxed,
	})
	if writeErr != nil {
		// template 是确定性模板文案，附带写稿失败原因；脱敏与长度收敛统一在 normalizeDraft 完成，
		// 这里不能先裁剪：裁剪会把凭证切断成不完整形态，导致脱敏规则失配而残留。
		template := buildDraftTemplate(purchase, inspection)
		template.DegradedReason = degradedReasonWriteFailedPrefix + writeErr.Error()
		return template
	}
	return written
}

// redactDraftDegradedReason 擦除写稿降级原因中可能出现的凭证形态，返回去除首尾空白后的文本。
// 降级原因会持久化并通过 API 回显，而写稿端口的错误文本不受本包控制，
// 因此必须在落库前做确定性脱敏，而不是依赖「当前适配器恰好不返回凭证」。
// 规则按下标顺序依次套用：地址内嵌身份与 Cookie 头先整体擦除，避免后续窄规则切碎后残留；
// Bearer/Basic 先于键值规则，避免把授权方案当键名擦掉而留下后面的令牌本体。
// reason 是待脱敏的原始原因；脱敏只做替换不改写其余文本，因此非凭证内容保持原样。
func redactDraftDegradedReason(reason string) string {
	// redacted 保存逐步擦除后的文本，初始为去除首尾空白的原始原因。
	redacted := strings.TrimSpace(reason)
	// index 是当前套用的规则下标，与占位文本下标一一对应。
	for index, pattern := range degradedReasonSecretPatterns {
		redacted = pattern.ReplaceAllString(redacted, degradedReasonRedactions[index])
	}
	return redacted
}

// buildDraftTemplate 生成不依赖 AI 的确定性标题与描述。
// 模板只摘录采购台账与验货记录里的原文，不生成任何主观断言，不判断真伪，也不判断真实成色。
func buildDraftTemplate(purchase Purchase, inspection Inspection) DraftWriteResult {
	// title 是确定性模板标题：优先使用采购标题，缺失时退化为类目。
	title := strings.TrimSpace(purchase.Title)
	if title == "" {
		title = strings.TrimSpace(purchase.Category)
	}
	if title == "" {
		title = "闲置实物"
	}
	// lines 保存描述的各个段落，按固定顺序拼接。
	lines := make([]string, 0, 4)
	// condition 是采购台账记录的成色备注原文；模板只摘录，不得改写为断言。
	condition := strings.TrimSpace(purchase.ConditionNote)
	if condition != "" {
		lines = append(lines, "成色："+condition)
	}
	// accessories 是验货时实际到货的配件清单原文；验货事实优先于采购台账记录。
	accessories := strings.TrimSpace(inspection.Accessories)
	if accessories == "" {
		accessories = strings.TrimSpace(purchase.Accessories)
	}
	if accessories != "" {
		lines = append(lines, "配件："+accessories)
	}
	// flaw 是验货时记录的瑕疵说明原文；模板必须如实摘录，不得淡化或省略。
	flaw := strings.TrimSpace(inspection.FlawNote)
	if flaw != "" {
		lines = append(lines, "瑕疵："+flaw)
	}
	// serial 是验货时记录的实物序列号；供买家核对与后续售后使用。
	serial := strings.TrimSpace(inspection.SerialNo)
	if serial != "" {
		lines = append(lines, "序列号："+serial)
	}
	return DraftWriteResult{Title: title, Description: strings.Join(lines, "\n")}
}
