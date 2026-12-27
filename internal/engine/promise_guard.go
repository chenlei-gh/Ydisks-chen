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
	"无法", "没法", "不能", "不会", "没有", "不予", "暂不", "概不", "谢绝",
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

// promiseRules 是承诺安全阀的完整规则表；顺序即优先级，一句内命中多条时取第一条未豁免规则的安全话术。
// 价格类只匹配明确的让价动词短语，因此「已经是最便宜的了」这类维持价格的表述不会被误判为让价承诺。
var promiseRules = []promiseRule{
	{
		category:      promiseCategoryPrice,
		pattern:       regexp.MustCompile(`可以便宜|能便宜|给你便宜|便宜点|便宜些|可以优惠|能优惠|给你优惠|优惠点|少点|少一些|减点|减一些|降价|打折|让价|抹零|少算|算便宜`),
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
