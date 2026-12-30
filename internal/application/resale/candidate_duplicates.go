package resale

import (
	"context"
	"regexp"
	"strings"
	"unicode"
)

// 本文件实现闲鱼分享口令解析与重复候选提示。
//
// 边界（不可放宽）：
//  1. 全部是纯 Go 确定性计算，**零网络请求**：短链只做文本识别，绝不联网展开；
//  2. 口令解析结果只作**比对提示**，不写回 Parsed、不覆盖原文、不改写任何已落库字段；
//  3. 重复提示**不阻断录入、不返回 409、不跨用户**：它只是强提醒，录不录入仍由使用者决定。
//
// 取值口径与红旗一致：**宁可漏报不误报**。误报重复会让使用者以为选品池已有同款而跳过真正的新货源，
// 漏报只是少一次提醒，因此相似度阈值刻意偏严、极短原文不参与相似度判定。

const (
	// maxDuplicateCompareSamples 是参与重复比对的既有候选条数上限。
	// 写死上限是为了把单次录入的比对成本压在可预期范围内：比对是 O(样本数 × 原文长度)，
	// 不设上限时选品池增长会让每次录入都做一次全池扫描。
	// 超出时只比对最新的若干条（仓储 List 已按创建时间倒序），更早的候选即使重复也不提示；
	// 这是刻意接受的漏报，代价是提醒可能不完整，而不是每次录入都变慢。
	maxDuplicateCompareSamples = 200
	// maxDuplicateCompareRunes 是参与相似度计算的原文长度上限（按 Unicode 字符计）。
	// 候选原文可达两万字符，但重复判定只需要开头一段：同一商品的口令与标题必然在开头就重合。
	// 截断把单次录入的最坏计算量从「样本数 × 20000」压到「样本数 × 2000」。
	maxDuplicateCompareRunes = 2000
	// minDuplicateSimilarityRunes 是参与相似度判定的最短规范化原文长度（按 Unicode 字符计）。
	// 极短原文（「包邮」「自用」「九成新」）在两条完全不同的商品描述里也会出现，
	// 它们的 bigram 集合很小，Jaccard 极易虚高到 1.0；把这类原文排除在相似度判定之外，
	// 只保留 source_item_id / source_url 精确匹配，避免把不同商品误报成重复。
	minDuplicateSimilarityRunes = 20
	// duplicateSimilarityBps 是判定「高相似重复」的 bigram Jaccard 阈值，单位为万分比。
	// 6000 即 0.6：低于它的两条原文差异已经大到更像「同款不同批次」而不是「同一件商品」。
	// 取值偏严是为了宁可漏报不误报；改动必须同步测试与文档。
	duplicateSimilarityBps = 6000
)

// duplicateIDPatterns 是从链接文本里提取商品标识的表达式。
// 全部要求「链接形态的上下文」，**刻意不做裸数字提取**：闲鱼商品 ID 是纯数字串，
// 而原文里的价格、手机号、时间戳同样是纯数字串，无上下文提取会把要价误当成商品 ID。
var duplicateIDPatterns = []*regexp.Regexp{
	// 形如 ?id=1234567890 的查询参数形态。
	regexp.MustCompile(`[?&]id=(\d{6,20})`),
	// 形如 /item/1234567890 或 /goods/1234567890 的路径形态。
	regexp.MustCompile(`/(?:item|goods)/(\d{6,20})`),
	// 形如 idleitem:1234567890 的协议形态。
	regexp.MustCompile(`idleitem:(\d{6,20})`),
}

// duplicateURLPatterns 是识别商品链接与短链的表达式。
// 短链（tb.cn 等）无法在零网络请求的前提下展开成商品 ID，因此只保留链接本身用于精确匹配，
// 同一短链被重复粘贴时仍能判定重复；跨短链的重复则交给相似度判定。
var duplicateURLPatterns = []*regexp.Regexp{
	// tb.cn 短链：只收协议头到空白之前的部分，避免把后续中文标点吞进链接。
	regexp.MustCompile(`https?://(?:[A-Za-z0-9-]+\.)*tb\.cn/[A-Za-z0-9._~:/?#\[\]@!$&'()*+,;=%-]+`),
	// 闲鱼商品详情链接。
	regexp.MustCompile(`https?://[A-Za-z0-9.-]*(?:goofish|2\.taobao|taobao)\.com/[A-Za-z0-9._~:/?#\[\]@!$&'()*+,;=%-]*idleitem[A-Za-z0-9._~:/?#\[\]@!$&'()*+,;=%-]*`),
}

// ShareTokenHints 是从候选原文里确定性提取的分享口令线索。
// 它是**提示而非结论**：不覆盖原文、不写回解析结果、不联网展开短链，只用于重复比对时补齐
// AI 解析可能漏掉的 source_item_id / source_url。
type ShareTokenHints struct {
	// SourceItemID 是链接文本里出现的商品标识；无法识别时为空串。
	SourceItemID string
	// SourceURL 是识别到的商品链接或短链原文；无法识别时为空串。
	SourceURL string
}

// ParseShareToken 从候选原文里提取分享口令线索。
// rawText 是候选原文；返回值是提取到的商品标识与链接，识别不到时两者都是空串。
// 本函数是纯文本处理，零网络请求：短链不会被展开，链接也不会被访问。
func ParseShareToken(rawText string) ShareTokenHints {
	// hints 保存提取到的线索；识别不到时保持零值。
	hints := ShareTokenHints{}
	// scanned 是参与扫描的原文：去除首尾空白并裁剪到比对长度上限，避免超长原文拖慢正则扫描。
	scanned := clipCandidateRunes(strings.TrimSpace(rawText), maxDuplicateCompareRunes)
	if scanned == "" {
		return hints
	}
	// pattern 是当前比对的链接表达式。
	for _, pattern := range duplicateURLPatterns {
		// found 是该表达式命中的链接原文。
		if found := pattern.FindString(scanned); found != "" {
			hints.SourceURL = strings.TrimRight(found, "。，、；：）】」』”\"'")
			break
		}
	}
	// pattern 是当前比对的商品标识表达式。
	for _, pattern := range duplicateIDPatterns {
		// match 是该表达式的捕获组结果；至少要有一个捕获组才会被取用。
		if match := pattern.FindStringSubmatch(scanned); len(match) > 1 && match[1] != "" {
			hints.SourceItemID = match[1]
			break
		}
	}
	return hints
}

// normalizeDuplicateText 把原文规范化成只含字母数字与小写字符的连续串，用于相似度计算。
// 去掉空白、标点与符号是因为卖家粘贴同一段文案时换行、空格与标点位置会随机变化，
// 不去掉会让「同一段话」算出很低的相似度。
// text 是待规范化的原文；返回值是规范化后的文本。
func normalizeDuplicateText(text string) string {
	// clipped 是裁剪到比对长度上限的原文。
	clipped := clipCandidateRunes(text, maxDuplicateCompareRunes)
	// builder 保存规范化结果，预留与裁剪后等长的容量。
	builder := strings.Builder{}
	builder.Grow(len(clipped))
	// character 是当前遍历的字符。
	for _, character := range clipped {
		// 只保留字母与数字（含汉字）；其余字符（空白、标点、符号、emoji）一律丢弃。
		if unicode.IsLetter(character) || unicode.IsDigit(character) {
			builder.WriteRune(unicode.ToLower(character))
		}
	}
	return builder.String()
}

// duplicateBigrams 构造规范化文本的 bigram 集合。
// normalized 是规范化后的文本；返回值是全部相邻字符对构成的集合。
// 单字符文本没有相邻字符对，返回空集合，调用方据此排除极短原文。
func duplicateBigrams(normalized string) map[[2]rune]struct{} {
	// characters 是规范化文本按字符切分的序列。
	characters := []rune(normalized)
	// bigrams 保存已出现的相邻字符对；用定长数组做键避免每对都分配字符串。
	bigrams := make(map[[2]rune]struct{}, len(characters))
	// index 是当前字符对的前一个字符下标。
	for index := 0; index+1 < len(characters); index++ {
		bigrams[[2]rune{characters[index], characters[index+1]}] = struct{}{}
	}
	return bigrams
}

// duplicateBigramsSimilarity 判断两个 bigram 集合的 Jaccard 相似度是否达到阈值。
// left、right 是两条原文的 bigram 集合；返回值表示是否判定为高相似。
// 交集与并集都按整数比较（不做浮点除法）：|A∩B| × 10000 ≥ |A∪B| × 阈值万分比，
// 避免浮点误差让「恰好等于阈值」的边界在不同平台上得出不同结论。
// 长度门槛由调用方通过 duplicateProfile.comparable 判定，本函数只负责集合运算。
func duplicateBigramsSimilarity(left, right map[[2]rune]struct{}) bool {
	if len(left) == 0 || len(right) == 0 {
		return false
	}
	// smaller、larger 分别是较小与较大的集合，遍历较小者求交集以减少查找次数。
	smaller, larger := left, right
	if len(right) < len(left) {
		smaller, larger = right, left
	}
	// intersection 保存交集大小。
	intersection := 0
	// bigram 是当前核对的字符对。
	for bigram := range smaller {
		// shared 表示较大集合里是否也含有该字符对。
		if _, shared := larger[bigram]; shared {
			intersection++
		}
	}
	// union 是并集大小，恒为两者之和减去交集（集合已去重，不存在重复计数）。
	union := len(left) + len(right) - intersection
	if union <= 0 {
		return false
	}
	return intersection*10000 >= union*duplicateSimilarityBps
}

// duplicateProfile 是一条候选参与重复比对所需的派生画像。
// 派生成像只在比对前算一次：候选原文可达两千字符，样本上限两百条，
// 逐条重算当前候选的口令线索与 bigram 会把一次录入的比对成本放大两百倍。
type duplicateProfile struct {
	// hints 是从原文确定性提取的口令线索，用来补齐 AI 解析漏掉的商品标识与链接。
	hints ShareTokenHints
	// parsedItemID、parsedURL 是 AI 解析给出的商品标识与链接；解析降级时两者都是空串。
	parsedItemID string
	parsedURL    string
	// bigrams 是规范化原文的 bigram 集合；原文为空或只有一个字符时为空集合。
	bigrams map[[2]rune]struct{}
	// comparable 表示该候选是否具备参与相似度判定的资格：
	// 规范化原文达到最短长度且 bigram 集合非空。极短原文 comparable 恒为 false，只能靠精确匹配。
	comparable bool
}

// newDuplicateProfile 从候选算出参与重复比对的派生画像。
// candidate 是待比对的候选；返回值是该候选的画像，不修改入参、不发起任何请求。
func newDuplicateProfile(candidate Candidate) duplicateProfile {
	// hints 是从原文确定性提取的口令线索。
	hints := ParseShareToken(candidate.RawText)
	// normalized 是去掉空白标点并转小写后的原文。
	normalized := normalizeDuplicateText(candidate.RawText)
	// bigrams 是规范化原文的相邻字符对集合。
	bigrams := duplicateBigrams(normalized)
	return duplicateProfile{
		hints:        hints,
		parsedItemID: candidate.Parsed.SourceItemID,
		parsedURL:    candidate.Parsed.SourceURL,
		bigrams:      bigrams,
		comparable:   len([]rune(normalized)) >= minDuplicateSimilarityRunes && len(bigrams) > 0,
	}
}

// duplicateOfExisting 判断既有候选是否与当前候选构成重复。
// currentID 是当前候选主键（新建尚未落库时为 0），用于排除与自身的比对。
// probe 是当前候选的派生画像；existing 是既有候选；返回值表示是否判定为重复。
// 口令线索与 AI 解析结果**交叉比对**而不是只比同源：AI 可能漏掉原文口令里的标识，
// 只比同源会让「一方只有口令线索、另一方只有解析结果」这种真实重复被漏报。
func duplicateOfExisting(currentID int64, probe duplicateProfile, existing Candidate) bool {
	// 与自身不构成重复：新建候选尚未落库时主键为 0，不会与任何既有主键相等。
	if currentID > 0 && existing.ID == currentID {
		return false
	}
	// sample 是既有候选的派生画像；每条样本只算一次。
	sample := newDuplicateProfile(existing)
	// 精确匹配优先：商品标识或链接任一非空且相同即可判定重复，不需要相似度。
	// 两侧各取口令线索与解析结果两个来源，交叉命中即判重；空值不得互相匹配。
	if crossNonEmptyEqual(
		[]string{probe.hints.SourceItemID, probe.parsedItemID},
		[]string{sample.hints.SourceItemID, sample.parsedItemID},
	) {
		return true
	}
	if crossNonEmptyEqual(
		[]string{probe.hints.SourceURL, probe.parsedURL},
		[]string{sample.hints.SourceURL, sample.parsedURL},
	) {
		return true
	}
	// 标识都拿不到时退回相似度判定；任一侧原文过短都不参与，避免极短文案虚高相似度。
	if !probe.comparable || !sample.comparable {
		return false
	}
	return duplicateBigramsSimilarity(probe.bigrams, sample.bigrams)
}

// crossNonEmptyEqual 判断左侧是否存在某个非空值与右侧某个非空值相等。
// left 是当前候选一侧的标识值（口令线索与解析结果）；right 是既有候选一侧的标识值。
// 只做**跨侧**比较：同一侧的两个值相等不构成任何证据，空值也不得互相匹配。
func crossNonEmptyEqual(left, right []string) bool {
	// leftValue 是当前核对的左侧标识值。
	for _, leftValue := range left {
		if leftValue == "" {
			continue
		}
		// rightValue 是当前核对的右侧标识值。
		for _, rightValue := range right {
			if rightValue != "" && leftValue == rightValue {
				return true
			}
		}
	}
	return false
}

// findDuplicateOf 找出用户名下与当前候选构成重复的既有候选主键。
// ctx 是调用方上下文；repo 是选品池仓储；userID 是归属用户；current 是当前候选（其 ID 用于排除自身）。
// 返回值是重复候选主键列表（恒为非 nil 空切片或已命中列表）与查询失败原因。
// 比对只在同一用户名下进行：跨用户比对会泄漏他人选品信息，因此**永不跨用户**。
func findDuplicateOf(ctx context.Context, repo CandidateRepository, userID int64, current Candidate) ([]int64, error) {
	// duplicates 保存命中的既有候选主键；初始化为空切片，让「无重复」序列化为空数组而不是 null。
	duplicates := []int64{}
	// existing、listErr 保存用户名下的既有候选与查询失败原因。
	existing, listErr := repo.List(ctx, userID)
	if listErr != nil {
		return nil, listErr
	}
	// samples 是参与比对的样本：List 已按创建时间倒序，截断到写死上限以限制单次录入的计算量。
	samples := existing
	if len(samples) > maxDuplicateCompareSamples {
		samples = samples[:maxDuplicateCompareSamples]
	}
	// probe 是当前候选的派生画像，只算一次并在全部样本上复用。
	probe := newDuplicateProfile(current)
	// sample 是当前比对的既有候选。
	for _, sample := range samples {
		if duplicateOfExisting(current.ID, probe, sample) {
			duplicates = append(duplicates, sample.ID)
		}
	}
	return duplicates, nil
}
