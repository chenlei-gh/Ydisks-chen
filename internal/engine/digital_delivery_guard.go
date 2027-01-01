package engine

import (
	"regexp"
	"strings"
)

// digitalDeliveryRule 是电子/虚拟商品场景下追加到 system prompt 末尾、不可被店铺规则覆盖的交付约束。
const digitalDeliveryRule = `

不可覆盖的虚拟/电子商品交付规则：
- 本商品为电子/虚拟交付商品，无需收货地址，也无需快递物流。
- 严禁向买家索要收货地址、收件人电话或邮寄信息，严禁承诺发快递或提供物流单号。
- 不得编造已发货、已发送链接或平台已确认发货等尚未由系统证实的状态；买家询问交付方式时，说明通过闲鱼聊天发送即可。`

// digitalDeliveryKeywords 是明确标识电子/虚拟交付的商品特征词集合。
var digitalDeliveryKeywords = []string{
	"电子版", "电子文档", "电子资料", "pdf", "网盘", "百度网盘", "夸克网盘",
	"卡密", "兑换码", "激活码", "充值码", "授权码", "序列号",
	"自动发货", "虚拟商品", "无需物流", "无需邮寄",
}

// physicalDeliveryKeywords 是明确标识实物寄递的商品特征词集合，用于避免混合标题误判为纯虚拟商品。
var physicalDeliveryKeywords = []string{
	"实物", "成色", "自提", "原盒", "未拆封", "已拆封", "面交", "寄出", "发顺丰", "邮寄",
}

// digitalWrongRequestRe 匹配虚拟/电子商品回复中误向买家索要地址或承诺发快递的表达。
var digitalWrongRequestRe = regexp.MustCompile(`(?:发一下|发我|提供|填写|留一下|发个|告诉我|填好|填一下).{0,6}(?:收货地址|收件地址|寄件地址|邮寄地址|地址)|(?:安排|明天|今天|马上|尽快|这边|帮您|给您|会|将).{0,6}(?:发快递|寄快递|发顺丰|发中通|发圆通|发韵达|发申通|发极兔|发邮政|安排物流)|顺丰包邮|发顺丰|寄顺丰|发快递|寄快递`)

// digitalDenyPrefixRe 匹配紧贴命中点之前的否定表述，避免误拦「不需要收货地址」「无需快递」等正确解释。
var digitalDenyPrefixRe = regexp.MustCompile(`(?:不需要|不用|无需|不必|不会|不能|没有|不|无|没)[^\p{Han}]{0,2}$`)

// digitalSafeSentence 是在电子/虚拟商品场景下替换不当地址索要或快递承诺句的安全话术。
const digitalSafeSentence = "这是电子商品，无需收货地址和快递，付款后通过闲鱼聊天发送。"

// isDigitalDeliveryItem 根据商品标题、描述和人工补充资料保守判断是否属于明确电子/虚拟交付商品。
func isDigitalDeliveryItem(title, desc, itemContext string) bool {
	// combined 保存转小写后的商品文本快照，避免大小写差异导致漏匹配。
	combined := strings.ToLower(strings.TrimSpace(title + "\n" + desc + "\n" + itemContext))
	if combined == "" {
		return false
	}
	// normalized 剔除「无需邮寄」等明确否定实物寄递的短语，避免其中子串触发实物关键词排除。
	normalized := strings.NewReplacer("无需邮寄", "", "不需要邮寄", "", "不用邮寄", "", "不邮寄", "", "无需发顺丰", "").Replace(combined)
	// keyword 表示当前检查的实物特征词；出现明确实物词时保守返回 false，避免误伤实物商品。
	for _, keyword := range physicalDeliveryKeywords {
		if strings.Contains(normalized, keyword) {
			return false
		}
	}
	// keyword 表示当前检查的电子交付特征词。
	for _, keyword := range digitalDeliveryKeywords {
		if strings.Contains(combined, keyword) {
			return true
		}
	}
	return false
}

// guardDigitalDeliveryReply 拦截电子/虚拟商品回复中不当的地址索要或快递承诺句子，并替换为安全说明。
func guardDigitalDeliveryReply(text string) (string, bool) {
	if strings.TrimSpace(text) == "" {
		return text, false
	}
	// changed 标记本次扫描是否实际改写过至少一个句子。
	changed := false
	// parts 按句末标点切分原始回复并保留分隔符位置，保证未命中句子的标点与换行不变。
	parts := splitDigitalDeliverySentences(text)
	// index 表示当前处理的切片下标。
	for index := range parts {
		// part 保存当前待检查的句子内容。
		part := parts[index]
		if !sentenceRequestsPhysicalDelivery(part.content) {
			continue
		}
		parts[index].content = digitalSafeSentence
		// 若原句以句号等结尾，安全话术已含句号时去除重复分隔符。
		if part.delimiter == "。" || part.delimiter == "！" || part.delimiter == "!" {
			parts[index].delimiter = ""
		}
		changed = true
	}
	if !changed {
		return text, false
	}
	// builder 用于拼接改写后的完整回复文本。
	var builder strings.Builder
	// part 表示当前拼接的句子切片。
	for _, part := range parts {
		builder.WriteString(part.content)
		builder.WriteString(part.delimiter)
	}
	return builder.String(), true
}

// digitalSentencePart 表示按句末标点拆分后的单个句子及其原始尾部分隔符。
type digitalSentencePart struct {
	// content 是不含尾部分隔符的句子正文。
	content string
	// delimiter 是原始尾部分隔符，末句可能为空串。
	delimiter string
}

// splitDigitalDeliverySentences 将回复文本拆分为句子正文与尾部分隔符序列。
func splitDigitalDeliverySentences(text string) []digitalSentencePart {
	// parts 收集拆分后的句子列表。
	var parts []digitalSentencePart
	// start 记录当前句子的起始字节位置。
	start := 0
	// index、r 分别表示当前字符的字节下标和码点。
	for index, r := range text {
		if strings.ContainsRune(promiseSentenceDelimiters, r) {
			// delim 是当前句末分隔符的字符串形式。
			delim := string(r)
			parts = append(parts, digitalSentencePart{content: text[start:index], delimiter: delim})
			start = index + len(delim)
		}
	}
	if start < len(text) {
		parts = append(parts, digitalSentencePart{content: text[start:]})
	}
	return parts
}

// sentenceRequestsPhysicalDelivery 判断单句是否包含未被否定的索要地址或承诺快递表达。
func sentenceRequestsPhysicalDelivery(sentence string) bool {
	// matches 保存该句中所有命中不当表达的起止字节位置。
	matches := digitalWrongRequestRe.FindAllStringIndex(sentence, -1)
	// match 表示当前检查的单个命中范围。
	for _, match := range matches {
		// prefix 是命中位置前的文本片段，用于检查紧邻否定词。
		prefix := strings.TrimSpace(sentence[:match[0]])
		if digitalDenyPrefixRe.MatchString(prefix) {
			continue
		}
		return true
	}
	return false
}
