package resale

import "strings"

// hasForbiddenCopyWord 检查自由文案是否命中违禁词闭集。
// value 是模型标题或自由描述正文；空串返回 false，命中任一淡化瑕疵或站外引流字面量返回 true。
func hasForbiddenCopyWord(value string) bool {
	return containsCopyWord(value, forbiddenCopyWords)
}

// hasOffsiteCopyWord 检查规则成色行是否含站外引流词。
// value 是采购单成色备注；返回值决定是否用固定安全文案替换整行。
func hasOffsiteCopyWord(value string) bool {
	return containsCopyWord(value, offsiteCopyWords)
}

// containsCopyWord 按大小写不敏感的子串语义匹配闭集词。
// value 是待检查文本；words 是闭集字面量；空文本返回 false，任何一项命中即返回 true。
func containsCopyWord(value string, words []string) bool {
	if value == "" {
		return false
	}
	// normalized 是统一转小写后的待检查文本，保证 VX、QQ、HTTPS 等大写形式同样命中。
	normalized := strings.ToLower(value)
	// word 是当前闭集词，字面量本身预先保持小写。
	for _, word := range words {
		if strings.Contains(normalized, word) {
			return true
		}
	}
	return false
}

// buildRuleCopyText 生成不依赖模型的换题标题与描述。
// purchase 是采购单真实事实；accessories 是采购或验货配件文本；flawBlock 是永不截断的固定瑕疵区块。
// 返回值依次为规则标题与描述；空基础描述时去掉瑕疵区块前导换行，始终完整保留瑕疵原文。
func buildRuleCopyText(purchase Purchase, accessories, flawBlock string) (title, description string) {
	// title 依次回退采购标题、类目与固定实物商品名称，每级都遵守 255 字符上限。
	title = clipVisionRunes(strings.TrimSpace(purchase.Title), maxDraftTitleRunes)
	if title == "" {
		title = clipVisionRunes(strings.TrimSpace(purchase.Category), maxDraftTitleRunes)
	}
	if title == "" {
		title = "闲置实物商品"
	}
	// lines 保存描述的非空事实行，最终按换行连接。
	lines := make([]string, 0, 2)
	// conditionLine 是采购成色备注；站外引流内容整行替换为固定验货引导。
	conditionLine := strings.TrimSpace(purchase.ConditionNote)
	if hasOffsiteCopyWord(conditionLine) {
		conditionLine = "成色详见实物验货说明"
	}
	if conditionLine != "" {
		lines = append(lines, conditionLine)
	}
	// accessoryLine 是带固定前缀的配件事实，仅配件文本非空时追加。
	accessoryLine := strings.TrimSpace(accessories)
	if accessoryLine != "" {
		lines = append(lines, "配件："+accessoryLine)
	}
	// base 是不含瑕疵区块的基础描述。
	base := strings.Join(lines, "\n")
	if flawBlock == "" {
		return title, base
	}
	if base == "" {
		return title, strings.TrimPrefix(flawBlock, "\n")
	}
	return title, strings.TrimRight(base, "\n") + flawBlock
}
