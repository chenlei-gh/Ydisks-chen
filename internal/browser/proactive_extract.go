package browser

import (
	"net/url"
	"strings"
)

// ExtractChatIDFromURL 从聊天页 URL 查询参数、路径或 hash 路由提取并归一化 chat_id（去除 @goofish）。
func ExtractChatIDFromURL(rawURL string) string {
	// parsed、err 保存 URL 解析结果。
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	// query 是普通查询参数映射。
	query := parsed.Query()
	// key 是待匹配的常见会话参数名。
	for _, key := range proactiveChatIDKeys {
		// val 是当前参数对应的候选会话标识。
		if val := NormalizeGoofishID(query.Get(key)); isValidExtractedChatID(val) {
			return val
		}
	}
	// pathMatch 保存路径正则匹配结果。
	if pathMatch := proactiveChatIDPathRe.FindStringSubmatch(parsed.Path); len(pathMatch) >= 2 {
		// candidate 是从路径中提取并归一化后的会话 ID。
		if candidate := NormalizeGoofishID(pathMatch[1]); isValidExtractedChatID(candidate) {
			return candidate
		}
	}
	if parsed.Fragment != "" {
		// fragmentChatID 兼容 hash 路由（例如 #/chat?sessionId=xxx 或 #/im/chat/xxx）。
		if fragmentChatID := extractChatIDFromFragment(parsed.Fragment); fragmentChatID != "" {
			return fragmentChatID
		}
	}
	return ""
}

// extractChatIDFromFragment 从 URL fragment/hash 路由中提取 chat_id。
func extractChatIDFromFragment(fragment string) string {
	// fragPath、fragQuery 保存 hash 路由拆分后的路径和查询参数部分。
	fragPath, fragQuery, hasQuery := strings.Cut(fragment, "?")
	if hasQuery {
		// values、err 保存 hash 查询参数解析结果。
		if values, err := url.ParseQuery(fragQuery); err == nil {
			// key 是待匹配的常见会话参数名。
			for _, key := range proactiveChatIDKeys {
				// val 是从 hash 查询参数中提取并归一化后的会话 ID。
				if val := NormalizeGoofishID(values.Get(key)); isValidExtractedChatID(val) {
					return val
				}
			}
		}
	}
	// match 保存 hash 路径正则匹配结果。
	if match := proactiveChatIDPathRe.FindStringSubmatch(fragPath); len(match) >= 2 {
		// candidate 是从 hash 路径提取并归一化后的会话 ID。
		if candidate := NormalizeGoofishID(match[1]); isValidExtractedChatID(candidate) {
			return candidate
		}
	}
	return ""
}

// ExtractChatIDFromPayload 从聊天接口 JSON 响应中递归提取首个有效 chat_id，统一去掉 @goofish 后缀。
func ExtractChatIDFromPayload(raw []byte) string {
	if len(raw) == 0 || len(raw) > maxProactivePayloadBytes {
		return ""
	}
	// root 保存泛型 JSON 解码后的对象或数组（保留数字字面量精度）。
	var root any
	// err 保存 JSON 解码结果；非 JSON 响应直接忽略。
	if err := decodeJSONWithNumber(raw, &root); err != nil {
		return ""
	}
	return findChatIDInJSON(root, 0)
}

// ExtractProactiveChatIDFromHTTPPayload 从聊天接口 JSON 响应中提取匹配目标商品或目标卖家的 chat_id。
// 当 targetItemID 与 targetSellerID 均非空或任一非空时，仅采纳 score>0 的匹配会话，严禁在列表响应中取首个无关 cid；
// 两者均为空时退化为 ExtractChatIDFromPayload 以兼容无目标上下文的调用。
func ExtractProactiveChatIDFromHTTPPayload(raw []byte, targetItemID, targetSellerID string) string {
	// itemTarget 是去除首尾空白后的目标商品标识。
	itemTarget := strings.TrimSpace(targetItemID)
	// sellerTarget 是去除 @goofish 后缀后的目标卖家标识。
	sellerTarget := NormalizeGoofishID(targetSellerID)
	if itemTarget == "" && sellerTarget == "" {
		return ExtractChatIDFromPayload(raw)
	}
	if len(raw) == 0 || len(raw) > maxProactivePayloadBytes {
		return ""
	}
	// root 保存保留大整数精度的泛型 JSON 解码结果。
	var root any
	// err 保存 JSON 解码结果；非 JSON 响应直接忽略。
	if err := decodeJSONWithNumber(raw, &root); err != nil {
		return ""
	}
	// best 保存递归匹配得到的最高分会话候选。
	best := proactiveConversationMatch{}
	findBestConversationMatch(root, itemTarget, sellerTarget, 0, &best)
	if best.score == 0 {
		return ""
	}
	return best.chatID
}

// findChatIDInJSON 在受限深度内递归查找常见会话 ID 字段。
func findChatIDInJSON(node any, depth int) string {
	if depth > maxProactiveJSONDepth || node == nil {
		return ""
	}
	// typed 是当前 JSON 节点按对象或数组断言后的具体类型。
	switch typed := node.(type) {
	case map[string]any:
		// direct 保存当前对象直接命中的归一化会话 ID。
		if direct := directChatIDFromMap(typed); direct != "" {
			return direct
		}
		// child 是当前 JSON 对象的子值。
		for _, child := range typed {
			// found 是子树中命中的会话 ID。
			if found := findChatIDInJSON(child, depth+1); found != "" {
				return found
			}
		}
	case []any:
		// item 是当前 JSON 数组元素。
		for _, item := range typed {
			// found 是数组元素中命中的会话 ID。
			if found := findChatIDInJSON(item, depth+1); found != "" {
				return found
			}
		}
	}
	return ""
}

// NormalizeGoofishID 去除平台会话或用户标识末尾的 @goofish 后缀（大小写不敏感）。
func NormalizeGoofishID(raw string) string {
	// trimmed 是去除首尾空白后的原始标识。
	trimmed := strings.TrimSpace(raw)
	// lower 是用于大小写不敏感后缀比较的小写副本。
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, "@goofish") {
		return strings.TrimSpace(trimmed[:len(trimmed)-len("@goofish")])
	}
	return trimmed
}

// isValidExtractedChatID 排除空值、过短占位字符串和明显非 ID 的路径片段。
func isValidExtractedChatID(value string) bool {
	if len(value) < 4 || len(value) > 128 {
		return false
	}
	// lower 用于拦截常见静态路由关键词。
	lower := strings.ToLower(value)
	if lower == "index" || lower == "detail" || lower == "login" || lower == "null" || lower == "undefined" {
		return false
	}
	return !strings.ContainsAny(value, " /?#")
}
