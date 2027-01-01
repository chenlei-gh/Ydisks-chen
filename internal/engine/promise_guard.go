// promise_guard.go 是 AI 回复发送前的确定性承诺安全阀。
//
// 它在模型输出已被采纳为待发送文本之后、真正交给聊天应用之前运行，拦截模型在未获授权时
// 擅自做出的价格、退款、退货、赔偿、发票、包邮、赠品、保修、正品保证与无理由退货承诺。
// 命中时把该句改写为安全话术而不是放弃发送：放弃发送会让买家石沉大海，体验最差且反而促使流失。
//
// 本文件只做纯字符串判定：不调用模型、不访问网络、不读写数据库，因此可被单元测试完整覆盖。
// 它是提示词软约束 fullServiceCommitmentRule 之上的硬校验，二者同时保留、互不替代。
package engine

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// promiseCategory 表示一类不得由 AI 擅自做出的承诺。
// 取值只用于日志诊断与测试断言，不进入任何对外报文，也不写入数据库。
type promiseCategory string

const (
	// promiseCategoryPrice 表示未经授权的折扣、优惠或让价承诺。
	promiseCategoryPrice promiseCategory = "price"
	// promiseCategoryRefund 表示退款承诺。
	promiseCategoryRefund promiseCategory = "refund"
	// promiseCategoryReturn 表示退货承诺。
	promiseCategoryReturn promiseCategory = "return"
	// promiseCategoryCompensate 表示赔偿或补偿承诺。
	promiseCategoryCompensate promiseCategory = "compensate"
	// promiseCategoryInvoice 表示开具发票承诺。
	promiseCategoryInvoice promiseCategory = "invoice"
	// promiseCategoryShipping 表示包邮或由卖家承担运费承诺。
	promiseCategoryShipping promiseCategory = "shipping"
	// promiseCategoryGift 表示赠品承诺。
	promiseCategoryGift promiseCategory = "gift"
	// promiseCategoryWarranty 表示保修或质保承诺。
	promiseCategoryWarranty promiseCategory = "warranty"
	// promiseCategoryAuthentic 表示正品保证承诺。
	promiseCategoryAuthentic promiseCategory = "authentic"
	// promiseCategoryNoReasonReturn 表示七天无理由退货承诺。
	promiseCategoryNoReasonReturn promiseCategory = "no_reason_return"
)

// promiseDenySuffixes 是判定承诺词是否被否定时，允许出现在承诺词紧邻前方的否定词后缀列表。
// 判定采用「承诺词前的文本是否以某个否定词结尾」的精确后缀匹配，而不是固定长度窗口：
// 固定窗口会把「这个不贵，可以便宜点」里隔着逗号的「不」误当成对「可以便宜」的否定，从而漏放真实承诺；
// 后缀匹配则只会豁免「不能便宜」「不支持退货」「无法开发票」这类否定词紧贴承诺词的拒绝表述。
var promiseDenySuffixes = []string{
	"暂不支持", "不支持", "无法", "没法", "不能", "不会", "没有", "不予", "暂不", "概不", "谢绝",
	"不", "没", "无", "别", "勿", "非",
}

// promiseSentenceDelimiters 是切分句子时使用的句末标点集合；改写以整句为单位，避免承诺词残留在残留文本中。
const promiseSentenceDelimiters = "。！？；\n"

// promiseRule 描述一类承诺的识别与改写规则。
type promiseRule struct {
	// category 是该规则命中的承诺类别，用于日志诊断与改写分档。
	category promiseCategory
	// pattern 匹配做出该类承诺的措辞；命中点紧邻前方出现否定词时视为拒绝承诺，不拦截。
	pattern *regexp.Regexp
	// exemptByQuote 表示该类承诺在本次回复携带已授权可执行报价时放行；只有价格类为 true。
	exemptByQuote bool
	// safeReply 是命中句子被改写成的安全话术，按类别分档，不含任何承诺词、金额或凭证。
	// 每个 safeReply 都必须不得命中本表任何一条 pattern，否则改写后的文字仍会泄露承诺词；
	// 该不变量由 TestPromiseSafeRepliesDoNotMatchAnyRule 守护。
	safeReply string
}

// sellerPriceCuePattern 匹配卖家主动给出成交价或最低价的明确措辞，不匹配普通标价、售价描述。
const sellerPriceCuePattern = `(?:给您|给你|让到|降到|优惠到|便宜到|最低(?:价格|价)?)`

// sellerPriceNumberPattern 匹配非负十进制金额文本；精确到分的校验由 parseQuotedPriceCents 完成。
const sellerPriceNumberPattern = `\d+(?:\.\d+)?`

// explicitSellerPriceRe 匹配带金额的明确让价表达。
// 裸数字仅在句末或标点前生效，且必须紧邻让价措辞，因此「给您7天」「最低7天发货」不会成为价格命中。
var explicitSellerPriceRe = regexp.MustCompile(sellerPriceCuePattern + `\s*(?:按|算|是|为|到)?\s*(?:[¥￥]\s*` + sellerPriceNumberPattern + `(?:\s*(?:元|块))?|` + sellerPriceNumberPattern + `\s*(?:元|块)|` + sellerPriceNumberPattern + `(?:$|[\s，,。.！？；!?]))`)

// quotedProductPriceRe 提取三类报价：货币符号前缀、元/块后缀，以及给您/让到/最低等措辞后的裸数字。
// 三个捕获组依次对应三类金额的数字部分；服务费用是否排除由金额两侧上下文决定，不能按整句跳过。
var quotedProductPriceRe = regexp.MustCompile(`(?:[¥￥]\s*(` + sellerPriceNumberPattern + `)|(` + sellerPriceNumberPattern + `)\s*(?:元|块)|` + sellerPriceCuePattern + `\s*(?:按|算|是|为|到)?\s*(?:[¥￥]\s*)?(` + sellerPriceNumberPattern + `)(?:\s*(?:元|块))?)`)

// promiseRules 是承诺安全阀的完整规则表；顺序即优先级，一句内命中多条时取第一条未豁免规则的安全话术。
// 价格类只匹配明确的让价动词或带金额的让价措辞，因此普通公开标价和「已经是最便宜的了」不会被误判。
var promiseRules = []promiseRule{
	{
		category:      promiseCategoryPrice,
		pattern:       regexp.MustCompile(`可以便宜|能便宜|给你便宜|便宜点|便宜些|可以优惠|能优惠|给你优惠|优惠点|少点|少一些|减点|减一些|降价|打折|让价|抹零|少算|算便宜`),
		exemptByQuote: true,
		safeReply:     "价格方面我需要确认后回复您。",
	},
	{
		category:      promiseCategoryPrice,
		pattern:       explicitSellerPriceRe,
		exemptByQuote: true,
		safeReply:     "价格方面我需要确认后回复您。",
	},
	{
		category:  promiseCategoryRefund,
		pattern:   regexp.MustCompile(`可以退款|能退款|给你退款|同意退款|退款给你|退你钱|全额退款|包退款|退全款`),
		safeReply: "这个诉求我需要确认后回复您。",
	},
	{
		category:  promiseCategoryReturn,
		pattern:   regexp.MustCompile(`可以退货|能退货|同意退货|接受退货|包退货|支持退货|可以退[^款]|能退[^款]|可以退$|能退$`),
		safeReply: "这个诉求我需要确认后回复您。",
	},
	{
		category:  promiseCategoryCompensate,
		pattern:   regexp.MustCompile(`赔偿|补偿|赔付|包赔|赔你`),
		safeReply: "这个诉求我需要确认后回复您。",
	},
	{
		category:  promiseCategoryInvoice,
		pattern:   regexp.MustCompile(`开发票|开票|可以开票|能开票|提供发票|有发票|发票可以`),
		safeReply: "这个诉求我需要确认后回复您。",
	},
	{
		category:  promiseCategoryShipping,
		pattern:   regexp.MustCompile(`包邮|免邮|免运费|我出邮费|我承担运费|邮费我出|运费我出`),
		safeReply: "邮费方面我需要确认后回复您。",
	},
	{
		category:  promiseCategoryGift,
		pattern:   regexp.MustCompile(`送礼物|赠品|送你|附赠|加送|送一个|送个`),
		safeReply: "这个诉求我需要确认后回复您。",
	},
	{
		category:  promiseCategoryWarranty,
		pattern:   regexp.MustCompile(`保修|质保|包修|保修期|有保修`),
		safeReply: "售后方面我需要确认后回复您。",
	},
	{
		category:  promiseCategoryAuthentic,
		pattern:   regexp.MustCompile(`保证正品|正品保证|假一赔|包真|一定是正品`),
		safeReply: "商品真伪方面我需要确认后回复您。",
	},
	{
		category:  promiseCategoryNoReasonReturn,
		pattern:   regexp.MustCompile(`7天无理由|七天无理由|无理由退货`),
		safeReply: "这个诉求我需要确认后回复您。",
	},
}

// promiseHit 记录一次承诺命中及其判定结果。
type promiseHit struct {
	// category 是命中的承诺类别。
	category promiseCategory
	// denied 表示命中点紧邻前方存在否定词，属于拒绝承诺而不是做出承诺，不拦截。
	denied bool
	// exempt 表示该类承诺在本次已授权报价下放行，不拦截。
	exempt bool
}

// promiseSafeReplyFor 返回指定承诺类别的安全话术；未登记的类别返回通用安全话术，保证改写永不失败。
// category 是命中的承诺类别。
func promiseSafeReplyFor(category promiseCategory) string {
	// rule 是规则表中与该类别对应的规则。
	for _, rule := range promiseRules {
		if rule.category == category {
			return rule.safeReply
		}
	}
	return "这个问题我需要确认后回复您。"
}

// splitPromiseSentences 把文本切分为「正文 + 结尾分隔符」的句子序列。
// 保证把所有分片重新拼接后与原文完全一致，避免改写时丢失任何字符或标点。
// 字节偏移直接取自 range 迭代，因此非法 UTF-8 字节也不会导致偏移漂移或越界切片。
// text 是待切分的可见回复文本。
func splitPromiseSentences(text string) []string {
	// sentences 保存切分出的句子分片，按原文顺序排列。
	var sentences []string
	// start 是当前句子的起始字节偏移。
	start := 0
	// offset、r 分别是当前字符在原文中的字节偏移与字符本身；遇到句末标点即结束当前句子。
	for offset, r := range text {
		if !strings.ContainsRune(promiseSentenceDelimiters, r) {
			continue
		}
		// end 是本句包含结尾分隔符的结束字节偏移。
		end := offset + utf8.RuneLen(r)
		if r == utf8.RuneError {
			// 非法字节被 range 迭代为 RuneError 但实际只占 1 字节，必须按 1 字节推进以免切分错位。
			end = offset + 1
		}
		sentences = append(sentences, text[start:end])
		start = end
	}
	if start < len(text) {
		sentences = append(sentences, text[start:])
	}
	return sentences
}

// hasPromiseDenySuffix 判断承诺词紧邻前方的文本是否以否定词结尾。
// prefix 是承诺词命中点之前的全部文本；返回 true 表示该处属于「拒绝承诺」而不是「做出承诺」。
func hasPromiseDenySuffix(prefix string) bool {
	// suffix 是当前待匹配的否定词后缀。
	for _, suffix := range promiseDenySuffixes {
		if strings.HasSuffix(prefix, suffix) {
			return true
		}
	}
	return false
}

// servicePricePrefixRe 判断数字前是否紧邻运费、服务费等服务费用措辞。
// 匹配不跨过数字或句读，避免同句其他位置出现「运费」时误豁免商品报价。
var servicePricePrefixRe = regexp.MustCompile(`(?:运费|邮费|快递费|配送费|物流费|服务费|手续费|安装费|补运费|运费补差|偏远地区补差|偏远补差)[^\d，,。.！？；!?\n]{0,8}[¥￥]?\s*$`)

// servicePriceSuffixRe 判断数字及可选元/块后缀后是否直接跟服务费用名称，例如「10元运费」。
var servicePriceSuffixRe = regexp.MustCompile(`^\s*(?:元|块)?\s*(?:的)?\s*(?:运费|邮费|快递费|配送费|物流费|服务费|手续费|安装费)`)

// bareSellerPriceNonPriceRe 匹配裸数字后的时长、数量、折扣等非价格单位，防止「给您7天」被当成报价。
var bareSellerPriceNonPriceRe = regexp.MustCompile(`^(?:天|日|小时|分钟|分|秒|周|星期|个月|月|年|号|折|成|人|件|个|台|部|单|次|条|张|本|公里|千克|克|斤|米|cm|kg|ml|%|％)`)

// productPriceAmount 表示一个脱离服务费用上下文的商品报价候选。
type productPriceAmount struct {
	// cents 是 exact 为 true 时换算出的非负整数分金额。
	cents int64
	// exact 表示文本能否无损换算到分；带非零亚分位或溢出的报价不能视为与任何授权价相等。
	exact bool
}

// parseQuotedPriceCents 把非负十进制元金额精确换算为整数分。
// literal 是正则已提取的数字文本；返回值 exact=false 表示存在非零亚分位、格式异常或 int64 溢出。
func parseQuotedPriceCents(literal string) (cents int64, exact bool) {
	// wholeText、fractionText 分别是元和小数部分；hasFraction 表示原文是否含小数点。
	wholeText, fractionText, hasFraction := strings.Cut(literal, ".")
	// wholeYuan 是金额的整元部分；parseErr 拒绝空值、非数字和超出 int64 的输入。
	wholeYuan, parseErr := strconv.ParseInt(wholeText, 10, 64)
	if parseErr != nil || wholeYuan < 0 {
		return 0, false
	}
	// fractionCents 是最多两位小数对应的分值，额外小数位只有在全部为零时才保持精确。
	fractionCents := int64(0)
	if hasFraction {
		if fractionText == "" || strings.Contains(fractionText, ".") || strings.TrimLeft(fractionText, "0123456789") != "" {
			return 0, false
		}
		if len(fractionText) > 2 && strings.Trim(fractionText[2:], "0") != "" {
			return 0, false
		}
		fractionCents = int64(fractionText[0]-'0') * 10
		if len(fractionText) > 1 {
			fractionCents += int64(fractionText[1] - '0')
		}
	}
	// maxCents 是 int64 能表达的最大分值，用于在乘一百之前拒绝溢出。
	maxCents := int64(^uint64(0) >> 1)
	if wholeYuan > (maxCents-fractionCents)/100 {
		return 0, false
	}
	return wholeYuan*100 + fractionCents, true
}

// quotedPriceNumberIsWhole 判断捕获数字没有被截断为更长数字的一部分，也不带正负号。
// text 是完整回复；start、end 是数字捕获组的半开字节区间。
func quotedPriceNumberIsWhole(text string, start, end int) bool {
	if start > 0 {
		// previous 是数字前的相邻字节，只拦截会改变数值语义的 ASCII 符号。
		previous := text[start-1]
		if previous == '.' || previous == '-' || previous == '+' || previous >= '0' && previous <= '9' {
			return false
		}
	}
	if end < len(text) {
		// next 是数字后的相邻字节；小数点或数字说明当前捕获不是完整金额。
		next := text[end]
		if next == '.' || next >= '0' && next <= '9' {
			return false
		}
	}
	return true
}

// bareSellerPriceHasBoundary 判断给您/让到/最低等措辞后的裸数字确实在表达金额。
// end 是裸数字匹配的结束字节偏移；时长、数量、折扣和计量单位不属于价格。
func bareSellerPriceHasBoundary(text string, end int) bool {
	// remainder 是裸数字之后忽略空白的首段文本，用于识别「7天」「8折」等非价格表达。
	remainder := strings.TrimLeft(text[end:], " \t\r\n")
	return remainder == "" || !bareSellerPriceNonPriceRe.MatchString(remainder)
}

// isServiceQuotedPrice 判断金额是否专属于运费、服务费等服务项目。
// start 是数字起始偏移，end 是整个金额匹配的结束偏移；只检查紧邻上下文，不读取其它句子。
func isServiceQuotedPrice(text string, start, end int) bool {
	return servicePricePrefixRe.MatchString(text[:start]) || servicePriceSuffixRe.MatchString(text[end:])
}

// extractProductPriceAmounts 提取全部非服务商品报价，同时保留无法精确换算的候选以支持失败关闭。
// text 是待核验回复；返回顺序与原文金额顺序一致，运费等同句混入金额不参与后续比较。
func extractProductPriceAmounts(text string) []productPriceAmount {
	// amounts 保存按原文顺序发现的商品报价候选。
	var amounts []productPriceAmount
	// match 保存一个金额整体及三个备选数字捕获组的字节下标。
	for _, match := range quotedProductPriceRe.FindAllStringSubmatchIndex(text, -1) {
		// numberStart、numberEnd 定位实际数字；numberGroup 标记三类报价中实际命中的捕获组。
		numberStart, numberEnd, numberGroup := -1, -1, 0
		// group 是当前检查的数字捕获组序号，范围固定为 1 到 3。
		for group := 1; group <= 3; group++ {
			if match[group*2] >= 0 {
				numberStart, numberEnd, numberGroup = match[group*2], match[group*2+1], group
				break
			}
		}
		if numberStart < 0 {
			continue
		}
		// matchedText 是包含让价措辞、货币符号或单位的完整金额文本。
		matchedText := text[match[0]:match[1]]
		if numberGroup == 3 && !strings.ContainsAny(matchedText, "元块¥￥") && !bareSellerPriceHasBoundary(text, match[1]) {
			continue
		}
		if isServiceQuotedPrice(text, numberStart, match[1]) {
			continue
		}
		if !quotedPriceNumberIsWhole(text, numberStart, numberEnd) {
			amounts = append(amounts, productPriceAmount{exact: false})
			continue
		}
		// cents、exact 是当前数字文本的整数分结果及精确换算状态。
		cents, exact := parseQuotedPriceCents(text[numberStart:numberEnd])
		amounts = append(amounts, productPriceAmount{cents: cents, exact: exact})
	}
	return amounts
}

// priceMismatch 判断卖家回复是否含有既不等于公开标价、也不等于正授权价的商品报价。
// text 是待发送文本；listCents 是公开标价（分）；authorizedCents 是本轮授权成交价（分），0 表示无授权。
// 任一非服务报价不相等或无法精确到分即返回 true；无商品报价及只有服务费用时返回 false。
func priceMismatch(text string, listCents, authorizedCents int64) bool {
	// amount 是当前待核验的商品报价，服务费用已在提取阶段排除。
	for _, amount := range extractProductPriceAmounts(text) {
		if !amount.exact {
			return true
		}
		if amount.cents == listCents || authorizedCents > 0 && amount.cents == authorizedCents {
			continue
		}
		return true
	}
	return false
}

// containsProductPrice 精确判断文本是否包含指定商品分值，不把运费等服务金额或亚分位四舍五入计入。
// text 是待检查回复；cents 是目标商品价格（分），负数直接返回 false。
func containsProductPrice(text string, cents int64) bool {
	if cents < 0 {
		return false
	}
	// amount 是当前商品报价候选，只有精确到分且分值相等才接受。
	for _, amount := range extractProductPriceAmounts(text) {
		if amount.exact && amount.cents == cents {
			return true
		}
	}
	return false
}

// scanPromiseSentence 扫描单个句子中的全部承诺命中，并标注每个命中是否被否定或被报价授权豁免。
// sentence 是待扫描的单个句子；quoteAuthorized 表示本次回复是否携带已通过价格边界校验的可执行报价。
// 返回值是按规则表顺序排列的命中列表；被否定或被豁免的命中同样返回，由调用方决定是否忽略。
func scanPromiseSentence(sentence string, quoteAuthorized bool) []promiseHit {
	// hits 保存本句命中的全部承诺及其判定结果。
	var hits []promiseHit
	// rule 是当前扫描的一条承诺规则。
	for _, rule := range promiseRules {
		// locations 是该规则在本句中的全部命中字节区间。
		for _, location := range rule.pattern.FindAllStringIndex(sentence, -1) {
			// prefix 是命中点之前的全部文本；以其是否以否定词结尾判断该承诺是否被拒绝。
			prefix := sentence[:location[0]]
			hits = append(hits, promiseHit{
				category: rule.category,
				denied:   hasPromiseDenySuffix(prefix),
				exempt:   rule.exemptByQuote && quoteAuthorized,
			})
		}
	}
	return hits
}

// applyPromiseGuard 扫描待发送的 AI 回复并改写命中承诺的句子。
// text 是模型输出中即将发给买家的可见文字；quoteAuthorized 表示本次回复是否携带已授权可执行报价。
// 返回值是改写后的可见文字与本次命中的全部承诺类别；未命中任何未豁免承诺时返回原文与空切片。
// 调用方必须在命中时清空可执行报价，因为可见文字已不再包含原报价，继续落库会造成改价与文字不一致。
func applyPromiseGuard(text string, quoteAuthorized bool) (string, []promiseCategory) {
	if strings.TrimSpace(text) == "" {
		return text, nil
	}
	// rewritten 保存改写后的可见文字，分片按原文顺序拼接。
	rewritten := strings.Builder{}
	// categories 保存本次命中的全部承诺类别，按首次命中顺序去重。
	var categories []promiseCategory
	// seen 用于对命中类别去重，避免同一类别在同一条告警日志中重复出现。
	seen := make(map[promiseCategory]bool)
	// sentence 是按句末标点切分出的一个待判定句子，保留其结尾分隔符。
	for _, sentence := range splitPromiseSentences(text) {
		// replacement 是本句最终采用的替代文本；为空表示保留原句。
		replacement := ""
		// hit 是本句的一次承诺命中。
		for _, hit := range scanPromiseSentence(sentence, quoteAuthorized) {
			if hit.denied || hit.exempt {
				continue
			}
			if !seen[hit.category] {
				seen[hit.category] = true
				categories = append(categories, hit.category)
			}
			if replacement == "" {
				replacement = promiseSafeReplyFor(hit.category)
			}
		}
		if replacement == "" {
			rewritten.WriteString(sentence)
			continue
		}
		rewritten.WriteString(replacement)
	}
	return rewritten.String(), categories
}
