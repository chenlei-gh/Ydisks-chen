package browser

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"xianyu-go/internal/xianyu/protocol"
)

const (
	// maxProactiveLWPPaths 限制单次诊断日志保留的唯一 LWP 路径数量，防止异常页面无限增长内存。
	maxProactiveLWPPaths = 24
	// maxProactivePendingMids 限制关联请求与回包所缓存的未完成 mid 上限。
	maxProactivePendingMids = 128
	// maxProactiveWSDecodeDepth 限制 JSON 与嵌套载荷递归解码深度，避免恶意深层结构消耗栈资源。
	maxProactiveWSDecodeDepth = 10
	// proactiveLWPCreatePrefix 标识闲鱼创建单聊会话的 LWP 接口前缀。
	proactiveLWPCreatePrefix = "/r/singlechatconversation/create"
)

var (
	// proactiveSafeLWPPathRe 仅允许安全的静态 LWP 路径字符，避免动态参数或敏感内容混入日志。
	proactiveSafeLWPPathRe = regexp.MustCompile(`^/[A-Za-z0-9/_-]{1,63}$`)
	// proactiveNumericSegmentRe 用于把路径中的纯数字段替换为占位符，防止携带用户或会话 ID。
	proactiveNumericSegmentRe = regexp.MustCompile(`^[0-9]+$`)
	// proactiveItemIDKeys 是闲鱼聊天/同步帧中常见的商品标识字段名。
	proactiveItemIDKeys = []string{"itemId", "item_id", "itemID"}
	// proactiveSellerIDKeys 是闲鱼聊天/同步帧中常见的卖家/对端用户标识字段名。
	proactiveSellerIDKeys = []string{"sellerId", "seller_id", "sellerID", "targetUserId", "target_user_id", "peerUserId", "peer_user_id", "toUserId", "to_user_id", "oppositeUserId", "userId", "user_id"}
)

// proactiveWSFrameInfo 保存单帧解析后的脱敏元数据与解码树，不包含用于日志输出的原始载荷。
type proactiveWSFrameInfo struct {
	// lwp 是帧自身携带的原始 LWP 路径（已去除首尾空白并转为小写用于匹配）。
	lwp string
	// mid 是请求与响应配对用的消息编号，仅用于内存关联，不写入日志。
	mid string
	// code 是回包状态码；ok 为 false 表示帧中未提供 code 字段。
	code int64
	// hasCode 标识帧是否携带顶层 code 字段。
	hasCode bool
	// root 是解码后的顶层 JSON 对象。
	root map[string]any
}

// proactiveConversationMatch 保存一次递归扫描中命中的最优候选会话标识。
type proactiveConversationMatch struct {
	// chatID 是归一化并去掉 @goofish 后缀后的会话 ID。
	chatID string
	// score 表示匹配置信度：3=同时匹配商品与卖家，2=匹配商品，1=匹配卖家。
	score int
}

// ExtractProactiveChatIDFromWSFrame 解析单条 WebSocket 帧并按目标商品/卖家提取归一化 chat_id。
// isSent 为 true 时仅接受明确匹配目标商品或卖家的候选会话，避免将无关后台同步帧误认作当前会话。
func ExtractProactiveChatIDFromWSFrame(raw []byte, effectiveLWP, targetItemID, targetSellerID string, isSent bool) string {
	// info、ok 解析顶层 JSON；非 JSON 或超长帧直接忽略。
	info, ok := parseProactiveWSFrame(raw)
	if !ok {
		return ""
	}
	return extractProactiveChatIDFromFrameInfo(info, effectiveLWP, targetItemID, targetSellerID, isSent)
}

// extractProactiveChatIDFromFrameInfo 复用已解码的顶层帧结构 info 提取归一化 chat_id，避免重复解析 JSON。
func extractProactiveChatIDFromFrameInfo(info proactiveWSFrameInfo, effectiveLWP, targetItemID, targetSellerID string, isSent bool) string {
	// lwp 优先使用帧自身路径，其次回退到按 mid 关联出的请求路径（仅比较时转小写）。
	lwp := info.lwp
	if lwp == "" {
		lwp = strings.TrimSpace(effectiveLWP)
	}
	// itemTarget 是去除首尾空白的目标商品标识。
	itemTarget := strings.TrimSpace(targetItemID)
	// sellerTarget 是去除 @goofish 后缀的目标卖家标识。
	sellerTarget := NormalizeGoofishID(targetSellerID)
	// createResp 表示该帧为创建单聊会话的成功回包。
	createResp := !isSent && strings.HasPrefix(strings.ToLower(lwp), proactiveLWPCreatePrefix) && (!info.hasCode || info.code == 200)
	if createResp {
		// bodyNode 是回包核心业务体，优先在 body 内直接查找会话 ID。
		bodyNode := info.root["body"]
		if bodyNode == nil {
			bodyNode = info.root
		}
		// matched 保存创建单聊回包内直接提取到的会话 ID。
		if matched := findFirstChatIDWithDecode(bodyNode, 0); matched != "" {
			return matched
		}
	}
	// 无任何目标过滤条件时，除创建单聊回包外不盲目选取列表首个会话，防止发错人。
	if itemTarget == "" && sellerTarget == "" {
		return ""
	}
	// bodyRoot 优先缩小匹配范围到业务体，避免顶层元数据干扰。
	bodyRoot := any(info.root)
	// body、exists 提取帧的业务体节点以缩小匹配范围。
	if body, exists := info.root["body"]; exists && body != nil {
		bodyRoot = body
	}
	// best 记录整个帧内匹配度最高的会话 ID。
	var best proactiveConversationMatch
	findBestConversationMatch(bodyRoot, itemTarget, sellerTarget, 0, &best)
	return best.chatID
}

// parseProactiveWSFrame 将 raw 解码为保留大整数精度的顶层 JSON 对象。
func parseProactiveWSFrame(raw []byte) (proactiveWSFrameInfo, bool) {
	if len(raw) == 0 || len(raw) > maxProactivePayloadBytes {
		return proactiveWSFrameInfo{}, false
	}
	// trimmed 去除首尾空白以快速过滤非 JSON 文本帧。
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return proactiveWSFrameInfo{}, false
	}
	// root 保存保留 json.Number 精度的顶层字段映射。
	var root map[string]any
	// err 表示顶层 JSON 解码失败原因。
	if err := decodeJSONWithNumber(trimmed, &root); err != nil || len(root) == 0 {
		return proactiveWSFrameInfo{}, false
	}
	// info 封装帧级配对字段与解码结果。
	info := proactiveWSFrameInfo{
		root: root,
	}
	// rawLWP、ok 提取顶层 LWP 路径字符串。
	if rawLWP, ok := root["lwp"].(string); ok {
		info.lwp = strings.TrimSpace(rawLWP)
	}
	// headers、ok 读取帧头映射以获取请求配对 mid。
	if headers, ok := root["headers"].(map[string]any); ok {
		// midVal、exists 读取消息配对编号。
		if midVal, exists := headers["mid"]; exists {
			info.mid = stringifyScalarID(midVal)
		}
	}
	// codeVal、exists 读取回包顶层状态码。
	if codeVal, exists := root["code"]; exists {
		// parsedCode、ok 确认状态码为合法整数。
		if parsedCode, ok := parseInt64Scalar(codeVal); ok {
			info.code = parsedCode
			info.hasCode = true
		}
	}
	return info, true
}

// decodeJSONWithNumber 使用 UseNumber 解析 JSON，避免超过 2^53 的会话或用户数字 ID 丢精度。
func decodeJSONWithNumber(raw []byte, dst any) error {
	// dec 是启用数值字面量保留的 JSON 解码器。
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(dst)
}

// decodeNestedPayload 将可能是 JSON 字符串或 base64/MessagePack 载荷的字符串解码为结构化对象。
func decodeNestedPayload(raw string) (any, bool) {
	// trimmed 去除外层空白以判断编码形态。
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 2 || len(trimmed) > maxProactivePayloadBytes {
		return nil, false
	}
	// 优先尝试直接 JSON 对象或数组解析。
	if trimmed[0] == '{' || trimmed[0] == '[' {
		// nested 保存嵌套 JSON 字符串解码结果。
		var nested any
		// err 表示嵌套 JSON 解析是否成功。
		if err := decodeJSONWithNumber([]byte(trimmed), &nested); err == nil {
			return nested, true
		}
		return nil, false
	}
	if len(trimmed) < 8 || strings.ContainsAny(trimmed, " \t\r\n") {
		return nil, false
	}
	// 优先尝试普通 base64 编码的 JSON 文本（避免 '{' 被 msgpack 误解为负整数 -5）。
	if decoded, err := decodeBase64Flexible(trimmed); err == nil {
		// decTrimmed 去除解码后可能存在的前后空白。
		decTrimmed := bytes.TrimSpace(decoded)
		if len(decTrimmed) >= 2 && (decTrimmed[0] == '{' || decTrimmed[0] == '[') {
			// nested 保存 base64 解码后的 JSON 结构。
			var nested any
			// jsonErr 表示 base64 内容是否为合法 JSON。
			if jsonErr := decodeJSONWithNumber(decTrimmed, &nested); jsonErr == nil {
				return nested, true
			}
		}
	}
	// 复用仓库既有 protocol.Decrypt 处理闲鱼同步包的 base64+MessagePack 编码，仅接受对象或数组。
	if decrypted, err := protocol.Decrypt(trimmed); err == nil {
		// decTrimmed 确保 msgpack 解码结果为结构化对象或数组，排除随机标量。
		decTrimmed := strings.TrimSpace(decrypted)
		if len(decTrimmed) >= 2 && (decTrimmed[0] == '{' || decTrimmed[0] == '[') {
			// nested 保存 MessagePack 解密后的结构化对象或数组。
			var nested any
			// jsonErr 表示解密后归一化 JSON 的解析结果。
			if jsonErr := decodeJSONWithNumber([]byte(decTrimmed), &nested); jsonErr == nil {
				return nested, true
			}
		}
	}
	return nil, false
}

// decodeBase64Flexible 兼容标准带填充与无填充的 base64 字符串解码。
func decodeBase64Flexible(data string) ([]byte, error) {
	// decoded、err 保存标准带填充 base64 解码结果。
	if decoded, err := base64.StdEncoding.DecodeString(data); err == nil {
		return decoded, nil
	}
	return base64.RawStdEncoding.DecodeString(strings.TrimRight(data, "="))
}

// findFirstChatIDWithDecode 在单聊创建回包等目标唯一的结构内递归查找首个有效会话 ID。
func findFirstChatIDWithDecode(node any, depth int) string {
	if depth > maxProactiveWSDecodeDepth || node == nil {
		return ""
	}
	// typed 是当前节点按 JSON 对象、数组或嵌套编码字符串分类后的值。
	switch typed := node.(type) {
	case string:
		// nested、ok 尝试将嵌套编码字符串展开为对象或数组。
		if nested, ok := decodeNestedPayload(typed); ok {
			return findFirstChatIDWithDecode(nested, depth+1)
		}
	case map[string]any:
		// direct 保存当前对象直接携带的合法会话 ID。
		if direct := directChatIDFromMap(typed); direct != "" {
			return direct
		}
		// child 是当前映射的子节点值。
		for _, child := range typed {
			// found 保存子节点递归命中的会话 ID。
			if found := findFirstChatIDWithDecode(child, depth+1); found != "" {
				return found
			}
		}
	case []any:
		// item 是当前数组元素。
		for _, item := range typed {
			// found 保存数组元素递归命中的会话 ID。
			if found := findFirstChatIDWithDecode(item, depth+1); found != "" {
				return found
			}
		}
	}
	return ""
}

// findBestConversationMatch 递归遍历解码树，优先匹配同时包含目标商品和卖家的会话对象。
func findBestConversationMatch(node any, targetItemID, targetSellerID string, depth int, best *proactiveConversationMatch) {
	if depth > maxProactiveWSDecodeDepth || node == nil || best.score == 3 {
		return
	}
	// typed 是当前节点按结构或嵌套编码字符串断言后的值。
	switch typed := node.(type) {
	case string:
		// nested、ok 展开嵌套 JSON 或 base64/MessagePack 载荷。
		if nested, ok := decodeNestedPayload(typed); ok {
			findBestConversationMatch(nested, targetItemID, targetSellerID, depth+1, best)
		}
	case map[string]any:
		// chatID 是当前对象自身携带的候选会话 ID。
		if chatID := directChatIDFromMap(typed); chatID != "" {
			// score 计算当前对象子树对目标商品与目标卖家的匹配程度。
			score := matchTargetScore(typed, targetItemID, targetSellerID, 0)
			if score > best.score {
				best.chatID = chatID
				best.score = score
				if score == 3 {
					return
				}
			}
		}
		// child 是当前对象的子属性，继续向下搜索更具体的会话项。
		for _, child := range typed {
			findBestConversationMatch(child, targetItemID, targetSellerID, depth+1, best)
			if best.score == 3 {
				return
			}
		}
	case []any:
		// item 是当前数组元素，可能为独立会话条目或同步消息包。
		for _, item := range typed {
			findBestConversationMatch(item, targetItemID, targetSellerID, depth+1, best)
			if best.score == 3 {
				return
			}
		}
	}
}

// matchTargetScore 判断对象子树是否包含目标商品 ID 与卖家 ID，返回 0/1/2/3 分值。
// 遇到包含自身另一条会话标识的嵌套子对象时停止下探，防止把相邻会话的商品/卖家误算到父级 cid 上。
func matchTargetScore(node map[string]any, targetItemID, targetSellerID string, depth int) int {
	// matchedItem 与 matchedSeller 标记两类目标是否在当前对象树中命中。
	matchedItem, matchedSeller := false, false
	// scan 在当前对象及其非独立会话子对象内递归查找目标标识。
	var scan func(cur any, d int, isRoot bool)
	scan = func(cur any, d int, isRoot bool) {
		if d > 6 || cur == nil || (matchedItem && matchedSeller) {
			return
		}
		// typed 是当前被扫描节点。
		switch typed := cur.(type) {
		case string:
			if targetItemID != "" && strings.TrimSpace(typed) == targetItemID {
				matchedItem = true
				return
			}
			if targetSellerID != "" && NormalizeGoofishID(typed) == targetSellerID {
				matchedSeller = true
				return
			}
			if d < 5 {
				// nested、ok 展开嵌套在字符串中的载荷继续检查目标字段。
				if nested, ok := decodeNestedPayload(typed); ok {
					scan(nested, d+1, false)
				}
			}
		case map[string]any:
			if !isRoot && directChatIDFromMap(typed) != "" {
				return
			}
			// key、val 检查当前层级的商品与卖家字段。
			for key, val := range typed {
				if targetItemID != "" && !matchedItem && isKeyInList(key, proactiveItemIDKeys) && strings.TrimSpace(stringifyScalarID(val)) == targetItemID {
					matchedItem = true
				}
				if targetSellerID != "" && !matchedSeller && isKeyInList(key, proactiveSellerIDKeys) && NormalizeGoofishID(stringifyScalarID(val)) == targetSellerID {
					matchedSeller = true
				}
				// isMap 判断子值是否为需要继续递归检查的 JSON 对象。
				if _, isMap := val.(map[string]any); isMap {
					scan(val, d+1, false)
					continue
				}
				// isSlice 判断子值是否为需要继续递归检查的 JSON 数组。
				if _, isSlice := val.([]any); isSlice {
					scan(val, d+1, false)
					continue
				}
				// strVal 与 isStr 提取可能内嵌 JSON 或 base64/MessagePack 载荷的字符串子字段。
				if strVal, isStr := val.(string); isStr && len(strVal) >= 2 && (strings.HasPrefix(strings.TrimSpace(strVal), "{") || strings.HasPrefix(strings.TrimSpace(strVal), "[") || len(strVal) >= 16) {
					// nested、ok 展开子字段内嵌的 JSON 或 base64/MessagePack 载荷。
					if nested, ok := decodeNestedPayload(strVal); ok {
						scan(nested, d+1, false)
					}
				}
			}
		case []any:
			// elem 是当前数组元素；若元素本身带 cid，则不借用其目标标识给父对象。
			for _, elem := range typed {
				// elemMap、ok 判断元素是否为独立会话对象。
				if elemMap, ok := elem.(map[string]any); ok && directChatIDFromMap(elemMap) != "" {
					continue
				}
				scan(elem, d+1, false)
			}
		}
	}
	scan(node, depth, true)
	if targetItemID != "" && targetSellerID != "" && matchedItem && matchedSeller {
		return 3
	}
	if targetItemID != "" && matchedItem {
		return 2
	}
	if targetSellerID != "" && matchedSeller {
		return 1
	}
	return 0
}

// isKeyInList 判断字段名 key 是否存在于允许列表 keys 中。
func isKeyInList(key string, keys []string) bool {
	// candidate 是待比对的字段名。
	for _, candidate := range keys {
		if key == candidate {
			return true
		}
	}
	return false
}

// directChatIDFromMap 从当前对象直接读取首个合法会话标识，兼容字符串与数字形式。
func directChatIDFromMap(obj map[string]any) string {
	// key 是待匹配的常见会话 ID 字段名。
	for _, key := range proactiveChatIDKeys {
		// rawVal、ok 检查当前对象是否直接包含目标字段。
		if rawVal, ok := obj[key]; ok {
			// candidate 是统一转换为字符串并去掉 @goofish 后缀后的标识。
			candidate := NormalizeGoofishID(stringifyScalarID(rawVal))
			if isValidExtractedChatID(candidate) {
				return candidate
			}
		}
	}
	return ""
}

// stringifyScalarID 将字符串或整数标量安全转为文本，拒绝布尔、浮点小数及复合结构。
func stringifyScalarID(val any) string {
	// typed 是标量值的实际解码类型。
	switch typed := val.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		// raw 是保留原精度的数字文本，仅接受整数形态。
		raw := strings.TrimSpace(typed.String())
		// err 校验有符号 64 位整数格式。
		if _, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return raw
		}
		// err 校验无符号 64 位整数格式。
		if _, err := strconv.ParseUint(raw, 10, 64); err == nil {
			return raw
		}
		return ""
	case float64:
		// intVal 是无小数部分时的整型表示。
		intVal := int64(typed)
		if float64(intVal) == typed && typed >= 0 {
			return strconv.FormatInt(intVal, 10)
		}
		return ""
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case uint64:
		return strconv.FormatUint(typed, 10)
	default:
		return ""
	}
}

// parseInt64Scalar 将 code 等状态字段安全解析为 int64。
func parseInt64Scalar(val any) (int64, bool) {
	// typed 是待解析字段类型。
	switch typed := val.(type) {
	case json.Number:
		// parsed、err 是精确整数解析结果。
		parsed, err := typed.Int64()
		return parsed, err == nil
	case float64:
		// intVal 是整数截断值。
		intVal := int64(typed)
		return intVal, float64(intVal) == typed
	case int64:
		return typed, true
	case int:
		return int64(typed), true
	case string:
		// parsed、err 解析字符串形态的状态码。
		parsed, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		return parsed, err == nil
	default:
		return 0, false
	}
}

// sanitizeProactiveLWPPath 对诊断用 LWP 路径做严格字符与纯数字段脱敏，防止动态标识泄露到日志。
func sanitizeProactiveLWPPath(raw string) string {
	// trimmed 是去除首尾空白后的原始路径。
	trimmed := strings.TrimSpace(raw)
	if !proactiveSafeLWPPathRe.MatchString(trimmed) {
		return ""
	}
	// parts 是按斜杠拆分后的路径片段。
	parts := strings.Split(trimmed, "/")
	// i、seg 遍历路径片段，把纯数字段替换为占位符。
	for i, seg := range parts {
		if seg != "" && proactiveNumericSegmentRe.MatchString(seg) {
			parts[i] = "{id}"
		}
	}
	return strings.Join(parts, "/")
}
