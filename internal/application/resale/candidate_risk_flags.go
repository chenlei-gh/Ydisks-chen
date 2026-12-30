package resale

import (
	"regexp"
	"strings"
)

// 卖家原文红旗信号的固定取值。
// 红旗是「需要人工复核的提醒」，不是真伪结论也不是验货替代品：命中只说明原文出现该类措辞，
// 卖家完全可能是在如实描述，因此文案一律用「请复核」而不是「有风险」「是骗子」。
const (
	// maxCandidateRiskFlags 是单条候选允许输出的红旗条数上限。
	// **结构性不变量**：实现是「每条规则最多输出一条」，因此实际条数恒等于命中规则数，
	// 而规则表长度由 TestRiskFlagRuleTableFitsFlagCap 锁定在上限以内，所以运行时不会触发截断。
	// 刻意不写运行时截断分支：7 条规则的表配 20 条上限，截断分支不可达，
	// 写出来只会变成永远无法覆盖的死代码；将来若要把「每规则多条摘录」放开，必须同时把截断改成真逻辑并补测试。
	maxCandidateRiskFlags = 20
	// maxCandidateRiskExcerptRunes 是单条红旗原文摘录的字符上限（按 Unicode 字符计）。
	// 摘录必须原样来自 RawText，只做长度裁剪，不改写、不拼接、不由模型生成。
	maxCandidateRiskExcerptRunes = 120
)

// CandidateRiskFlag 是卖家原文中命中的单条红旗信号。
// 本结构只携带规则元数据与原文摘录，不含任何真伪判断、成色结论或模型生成内容。
type CandidateRiskFlag struct {
	// RuleID 是命中规则的稳定标识，取值为 riskFlagRules 里的 ID；前端可据此做稳定文案与去重。
	RuleID string
	// Name 是红旗类别的中文名称，例如「高运费陷阱」。
	Name string
	// Excerpt 是命中的原文摘录，**必须是 RawText 的连续子串**（只允许长度裁剪与首尾空白裁剪），
	// 不得改写、拼接或由模型生成；调用方可据此用 strings.Contains 反查原文做一致性核对。
	Excerpt string
}

// 红旗规则 ID 常量；取值是稳定的外部契约，前端与审计日志都按 ID 归类，
// 因此增删规则时不得复用已废弃的 ID。
const (
	// riskFlagIDShippingTrap 表示运费显著高于商品本身的异常报价。
	riskFlagIDShippingTrap = "shipping_trap"
	// riskFlagIDNoReturn 表示卖家声明不退不换。
	riskFlagIDNoReturn = "no_return"
	// riskFlagIDOffPlatform 表示引导到站外或第三方社交平台交易。
	riskFlagIDOffPlatform = "off_platform"
	// riskFlagIDNoBoxInvoice 表示无包装盒、无发票、无保修等影响后续转售的缺失。
	riskFlagIDNoBoxInvoice = "no_box_invoice"
	// riskFlagIDLocked 表示设备仍带账号锁、ID 锁或监管锁且未退。
	riskFlagIDLocked = "locked"
	// riskFlagIDRepairHint 表示拆修、进水、暗病等卖家自述或暗示的硬件问题。
	riskFlagIDRepairHint = "repair_hint"
	// riskFlagIDHardLuckStory 表示用急用钱、搬家等悲情说辞催促成交。
	riskFlagIDHardLuckStory = "hard_luck_story"
)

// candidateRiskPattern 是单条命中表达式及其否定语义。
// 否定语义必须逐表达式声明而不是按规则统一处理：同一条规则里，
// 「拆修/进水/有锁」这类属性描述的含义会被前置否定词翻转（无拆无修 = 没有问题），
// 而「不退不换/ID 未退/无法开机」这类表达式本身就以否定词构成风险，否定词是证据而不是反转。
type candidateRiskPattern struct {
	// expression 是命中即算红旗的表达式。
	expression *regexp.Regexp
	// negatable 表示该表达式的含义可被紧邻的前置否定词翻转；
	// 为 true 时，命中位置前紧邻否定词的匹配不算红旗（卖家是在声明「没有这个问题」）。
	negatable bool
}

// candidateRiskRule 是单条确定性红旗规则。
// 规则刻意用「正则命中原文」而不是任何模型判断：红旗必须独立于 AI 成败产生，
// 否则未配置模型时使用者会同时失去解析与避坑提醒两项能力。
type candidateRiskRule struct {
	// id 是规则稳定标识，写入 CandidateRiskFlag.RuleID。
	id string
	// name 是面向使用者的中文类别名。
	name string
	// patterns 是命中即算红旗的表达式；同一规则内任一命中即算命中，摘录取第一条未被否定的命中位置。
	patterns []candidateRiskPattern
}

// riskFlagNegationWords 是能翻转「属性描述」含义的前置否定词。
// 二手交易里「无拆无修无进水」「不是翻新机」「未过保」这类否定表述极其常见且多为如实描述，
// 不做否定判定会把它们全部误报成风险，红旗信号会因噪声过大而失去意义。
var riskFlagNegationWords = map[rune]struct{}{
	'无': {}, '没': {}, '未': {}, '不': {}, '非': {},
}

// riskFlagNegationLookbackRunes 是向前查找否定词的最大字符数。
// 取 2 是为了覆盖「没有进水」「并非翻新」这两种最常见写法；刻意不取更大值：
// 更远的否定词与命中片段之间已经隔了别的语义（例如「无盒无票，拆修过」里的拆修并不被否定），
// 取值越大越容易把真实的风险描述误判成否定表述。
const riskFlagNegationLookbackRunes = 2

// riskFlagRules 是红旗规则表，顺序即输出顺序。
// 顺序刻意把「交易安全类」排在「成色描述类」之前：前者决定要不要继续看这条候选，后者只影响出价。
//
// 关键词选取口径：只收「明确指向该类风险」的措辞，宁可漏报也不误报。
// 二手交易里「急出」「过保」这类词极其常见且多为如实描述，因此本表只收明确带风险含义的写法，
// 例如不收「过保」（只影响残值）而收「无保修」（卖家主动声明无保修）。
var riskFlagRules = []candidateRiskRule{
	{
		id:   riskFlagIDShippingTrap,
		name: "高运费陷阱",
		patterns: []candidateRiskPattern{
			// 运费写到三位数以上（元）而商品本身通常远低于此，是典型「低价吸睛 + 高运费」结构。
			// 两位数运费（10–99 元）在二手交易里属正常区间，刻意不收，否则几乎每条包邮外的候选都会被标红。
			// 运费数字是事实描述，不受否定词影响（「不包邮」不构成对运费金额的否定）。
			{expression: regexp.MustCompile(`(?:运费|邮费)\s*[:：]?\s*\d{3,}\s*(?:元|块|rmb|RMB)?`)},
			{expression: regexp.MustCompile(`(?:运费|邮费)\s*[:：]?\s*(?:到付|自付|另付|另计)`)},
			{expression: regexp.MustCompile(`(?:到付|运费到付|邮费到付|顺丰到付)`)},
		},
	},
	{
		id:   riskFlagIDNoReturn,
		name: "不退不换",
		patterns: []candidateRiskPattern{
			// 本规则的表达式本身就以否定词构成风险，否定词是证据而不是反转，因此一律不标 negatable。
			{expression: regexp.MustCompile(`(?:不退不换|不退不修|概不退换|概不退)`)},
			{expression: regexp.MustCompile(`(?:一律不退|拒绝退货|不支持退货|售出不退|出门不退|离柜不退)`)},
			{expression: regexp.MustCompile(`(?:非质量问题(?:不|概不))`)},
		},
	},
	{
		id:   riskFlagIDOffPlatform,
		name: "引导站外交易",
		patterns: []candidateRiskPattern{
			// 只收「渠道名 + 冒号 + 号码」或「引导动词 + 渠道名 + 号码」的写法，
			// 不收单独出现的平台名，避免把「微信支付可用」这类正常描述误报成站外交易。
			{expression: regexp.MustCompile(`(?:微信|VX|vx|v信|威信|微信号|QQ|qq)\s*(?:号|ID|id)?\s*[:：]\s*[A-Za-z0-9_\-]{5,}`)},
			{expression: regexp.MustCompile(`(?:加|联系|私聊|详询|咨询)\s*(?:我|一下)?\s*(?:微信|VX|vx|v信|威信|微信号|QQ|qq)\s*[:：]?\s*[A-Za-z0-9_\-]{4,}`)},
			{expression: regexp.MustCompile(`(?:走|用|通过|改走)\s*(?:微信|支付宝|QQ|qq|闲鱼外|站外|私下|线下)\s*(?:交易|付款|转账|结算)`)},
			{expression: regexp.MustCompile(`(?:闲鱼外|站外|平台外)\s*(?:交易|付款|转账)`)},
		},
	},
	{
		id:   riskFlagIDNoBoxInvoice,
		name: "无盒无票",
		patterns: []candidateRiskPattern{
			// 表达式本身以「无/没」开头，否定词就是证据，因此不标 negatable。
			{expression: regexp.MustCompile(`(?:无盒|没盒|没有盒|无包装|没有包装|裸机无盒|盒子丢|盒子没)`)},
			{expression: regexp.MustCompile(`(?:无票|没票|没有票|无发票|没发票|没有发票|发票丢|发票没)`)},
			// 刻意不收「过保/已过保/保修已过」：那是二手常态且多为如实描述，标红只会制造噪声；
			// 只收卖家主动声明「无保修/没保修」这种明确削弱买家保障的措辞。
			{expression: regexp.MustCompile(`(?:无保修|没保修|没有保修|不保修|保修不了)`)},
		},
	},
	{
		id:   riskFlagIDLocked,
		name: "有锁或 ID 未退",
		patterns: []candidateRiskPattern{
			// 「有锁/带锁/ID 锁」是属性描述，会被「无 ID 锁」「不带锁」否定，因此标 negatable。
			{expression: regexp.MustCompile(`(?:有锁机|带锁|ID\s*锁|id\s*锁|账号锁|监管锁|网络锁|卡贴机|卡贴)`), negatable: true},
			// 「ID 未退」里的「未」就是风险本身，不可被否定。
			{expression: regexp.MustCompile(`(?:ID\s*未退|id\s*未退|ID\s*没退|id\s*没退|未退\s*ID|未退\s*id|无法退\s*ID|退不了\s*ID|无法退\s*id|退不了\s*id)`)},
			{expression: regexp.MustCompile(`(?:解不开锁|解不了锁|锁未解|无法解锁)`)},
		},
	},
	{
		id:   riskFlagIDRepairHint,
		name: "拆修暗病暗示",
		patterns: []candidateRiskPattern{
			// 拆修与进水都是属性描述，「无拆无修无进水」「不是翻新机」必须被否定掉，否则正常候选全被标红。
			{expression: regexp.MustCompile(`(?:拆修|拆过机?|开过机|换过屏|换过电池|换屏|换电池|修过|维修过|大修|翻新机?)`), negatable: true},
			{expression: regexp.MustCompile(`(?:进水|泡水|受潮|主板(?:有)?(?:问题|故障|修过|换过)|暗病|隐患)`), negatable: true},
			// 单独出现的「偶发/偶尔」语义太宽（"偶尔用一下"），必须与具体故障词绑定才收。
			{expression: regexp.MustCompile(`偶发\s*(?:故障|问题|黑屏|重启|死机|闪退)`), negatable: true},
			// 「不能开机/充不进电」里的否定词就是故障本身，不可被否定。
			{expression: regexp.MustCompile(`(?:不(?:能|可以)?开机|开不了机|无法开机|充不进电|充不了电|电池不耐用|续航差)`)},
		},
	},
	{
		id:   riskFlagIDHardLuckStory,
		name: "悲情人设套话",
		patterns: []candidateRiskPattern{
			// 「不急用钱」「不亏本」「不随便给」都是卖家在否认套话，必须被否定掉。
			{expression: regexp.MustCompile(`(?:急用钱|急等钱|急等用钱|周转不开|资金紧张|手头紧)`), negatable: true},
			{expression: regexp.MustCompile(`(?:亏本|血亏|含泪|忍痛|割爱|挥泪|吐血)`), negatable: true},
			{expression: regexp.MustCompile(`(?:给钱就卖|随便给|看着给|白菜价)`), negatable: true},
		},
	},
}

// ExtractCandidateRiskFlags 从卖家原文中提取红旗信号。
//
// 边界（不可放宽）：
//  1. 纯 Go 确定性规则，不调用任何模型、不发起任何网络请求，因此独立于 AI 解析成败；
//  2. 摘录是 rawText 的**连续子串**（只允许长度裁剪与首尾空白裁剪），绝不改写、拼接或生成；
//  3. 只输出「原文出现该类措辞」这一事实，不判断真伪、不替代验货、不给成交建议。
//
// 返回值按 riskFlagRules 顺序排列，同一规则只输出第一条命中，因此条数恒不超过规则表长度
// （该长度由测试锁定在 maxCandidateRiskFlags 以内）。
// rawText 为空或未命中任何规则时返回空切片（调用方负责保证序列化为 [] 而不是 null）。
func ExtractCandidateRiskFlags(rawText string) []CandidateRiskFlag {
	// flags 保存命中的红旗，初始化为空切片让「无红旗」序列化为空数组而不是 null。
	flags := make([]CandidateRiskFlag, 0, len(riskFlagRules))
	// scanned 是参与扫描的原文：去除首尾空白并裁剪到候选原文长度上限。
	// 裁剪是纯防御：生产路径传入的原文已由 normalizeCandidateRawText 限制在同一上限内，
	// 但本函数是对外的纯函数，必须对未归一化的入参也能在可预期时间内返回。
	scanned := clipCandidateRunes(strings.TrimSpace(rawText), maxCandidateRawTextRunes)
	if scanned == "" {
		return flags
	}
	// rule 是当前比对的红旗规则。
	for _, rule := range riskFlagRules {
		// excerpt 是该规则第一条命中的原文摘录；未命中时为空串。
		excerpt := firstRiskExcerpt(scanned, rule.patterns)
		if excerpt == "" {
			continue
		}
		flags = append(flags, CandidateRiskFlag{RuleID: rule.id, Name: rule.name, Excerpt: excerpt})
	}
	return flags
}

// firstRiskExcerpt 返回 patterns 中第一条**未被否定**的命中摘录。
// 摘录取命中位置前后的一小段上下文并原样裁剪到长度上限；所有表达式都未命中（或命中全被否定）时返回空串。
//
// 必须遍历同一表达式的全部命中而不是只看第一处：「无进水，但之前泡水过」这类原文里，
// 第一处命中被否定而后面的命中是真风险，只看第一处会漏报。
func firstRiskExcerpt(text string, patterns []candidateRiskPattern) string {
	// pattern 是当前比对的表达式及其否定语义。
	for _, pattern := range patterns {
		// locations 是该表达式在原文中的全部命中位置（字节下标，成对出现）。
		locations := pattern.expression.FindAllStringIndex(text, -1)
		// location 是当前核对的命中位置。
		for _, location := range locations {
			if pattern.negatable && isRiskMatchNegated(text, location[0]) {
				continue
			}
			return excerptAround(text, location[0], location[1])
		}
	}
	return ""
}

// isRiskMatchNegated 判断命中片段是否被紧邻的前置否定词翻转含义。
// start 是命中片段在 text 中的字节起始下标。
// 只向前看 riskFlagNegationLookbackRunes 个字符：更远的否定词与命中片段之间已经隔了别的语义，
// 继续向前找会把「无盒无票，拆修过」里的真实拆修误判成否定表述。
func isRiskMatchNegated(text string, start int) bool {
	// before 是命中片段之前的全部内容，按字符切分以便在字符边界上向前回溯。
	before := []rune(text[:start])
	// index 是向前回溯的字符下标，从最后一个字符开始最多回溯 riskFlagNegationLookbackRunes 个。
	for index := len(before) - 1; index >= 0 && index >= len(before)-riskFlagNegationLookbackRunes; index-- {
		// negated 表示该字符是否为否定词。
		if _, negated := riskFlagNegationWords[before[index]]; negated {
			return true
		}
	}
	return false
}

// excerptAround 从 text 中截取以命中片段为中心的一段原文并裁剪到摘录上限。
// start 与 end 是命中片段在 text 中的**字节**起止下标（end exclusive，正则表达式返回的口径）。
//
// 摘录始终是 text 的**连续子串**，因此必然原样来自原文；只允许三种加工且都不改变字符内容：
//  1. 窗口前后各扩一小段上下文（让使用者看到语境而不只是一个词）；
//  2. 裁剪首尾空白（窗口边界可能落在空白中间，裁掉后仍是连续子串）；
//  3. 超长时按字符裁剪到上限。
//
// 窗口全程在字符空间里计算，保证永远不会切在多字节字符中间。
func excerptAround(text string, start, end int) string {
	// runes 是整段原文按字符切分的序列；窗口只在字符下标上运算，避免字节/字符换算出错。
	runes := []rune(text)
	// hitStart 是命中片段起点的字符下标，由字节下标前缀换算得到。
	hitStart := len([]rune(text[:start]))
	// hitEnd 是命中片段终点的字符下标（不含）。
	hitEnd := len([]rune(text[:end]))
	// contextRunes 是命中片段前后各扩展的上下文字符数；总上限扣掉命中片段自身长度后左右均分。
	contextRunes := (maxCandidateRiskExcerptRunes - (hitEnd - hitStart)) / 2
	if contextRunes < 0 {
		contextRunes = 0
	}
	// from 是摘录起始字符下标；向前扩展上下文但不得越过原文开头。
	from := hitStart - contextRunes
	if from < 0 {
		from = 0
	}
	// to 是摘录结束字符下标（不含）；向后扩展上下文但不得越过原文结尾。
	to := hitEnd + contextRunes
	if to > len(runes) {
		to = len(runes)
	}
	// excerpt 是原文的连续子串；TrimSpace 只裁首尾空白，不改动任何非空白字符。
	return clipCandidateRunes(strings.TrimSpace(string(runes[from:to])), maxCandidateRiskExcerptRunes)
}
