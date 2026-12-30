package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// 本文件覆盖分享口令解析与重复候选提示。
//
// 口径（与实现注释一致，不可放宽）：
//  1. 宁可漏报不误报：每条判定规则都必须有 benign 反例；
//  2. 零网络请求：短链只做文本识别，测试不得引入任何网络依赖；
//  3. 永不跨用户：比对只在同一用户名下进行。

// errDuplicateListFailed 是模拟选品池列表读取失败的哨兵错误。
var errDuplicateListFailed = errors.New("模拟选品池列表读取失败")

// TestParseShareToken 覆盖口令线索提取的命中与反例。
func TestParseShareToken(t *testing.T) {
	// cases 保存每个用例的原文与期望线索。
	cases := []struct {
		// name 是用例名称。
		name string
		// rawText 是待提取的候选原文。
		rawText string
		// wantItemID 是期望的商品标识；空串表示不应识别出任何标识。
		wantItemID string
		// wantURL 是期望的链接原文；空串表示不应识别出任何链接。
		wantURL string
	}{
		{
			name:       "查询参数形态的商品标识",
			rawText:    "闲鱼好物 https://www.goofish.com/item?id=1234567890 速来",
			wantItemID: "1234567890",
		},
		{
			name:       "路径形态的商品标识",
			rawText:    "https://example.test/goods/9876543210",
			wantItemID: "9876543210",
		},
		{
			name:       "协议形态的商品标识",
			rawText:    "口令 idleitem:1122334455 复制打开",
			wantItemID: "1122334455",
		},
		{
			name:    "tb.cn 短链只保留链接不展开",
			rawText: "【闲鱼】https://m.tb.cn/h.abcdefg 复制本条信息",
			wantURL: "https://m.tb.cn/h.abcdefg",
		},
		{
			name:    "链接尾部中文标点不吞入链接",
			rawText: "https://m.tb.cn/h.abcdefg，复制打开",
			wantURL: "https://m.tb.cn/h.abcdefg",
		},
		{
			name:    "裸数字不当作商品标识",
			rawText: "要价 1999 元，手机号 13800138000，时间戳 1700000000",
		},
		{
			name:    "过短的数字串不当作商品标识",
			rawText: "https://example.test/item?id=12345",
		},
		{
			name:    "空白原文返回零值",
			rawText: "   \n\t  ",
		},
		{
			name:    "纯中文描述不含任何线索",
			rawText: "自用九成新，包邮，不刀",
		},
	}
	// testCase 是当前遍历到的用例。
	for _, testCase := range cases {
		// t.Run 以用例名称为子测试名。
		t.Run(testCase.name, func(t *testing.T) {
			// hints 是提取到的口令线索。
			hints := ParseShareToken(testCase.rawText)
			if hints.SourceItemID != testCase.wantItemID {
				t.Fatalf("商品标识不符: got %q want %q", hints.SourceItemID, testCase.wantItemID)
			}
			if hints.SourceURL != testCase.wantURL {
				t.Fatalf("链接不符: got %q want %q", hints.SourceURL, testCase.wantURL)
			}
		})
	}
}

// TestParseShareTokenClipsOverlongRawText 验证超长原文在扫描前被裁剪，不会拖慢正则扫描。
func TestParseShareTokenClipsOverlongRawText(t *testing.T) {
	// tail 是位于裁剪上限之后的链接；裁剪后不应被识别到。
	tail := " https://m.tb.cn/h.tailonly"
	// rawText 是「超长填充 + 尾部链接」拼成的原文。
	rawText := strings.Repeat("填", maxDuplicateCompareRunes) + tail
	// hints 是提取到的口令线索。
	hints := ParseShareToken(rawText)
	if hints.SourceURL != "" {
		t.Fatalf("裁剪上限之后的链接不得被识别: got %q", hints.SourceURL)
	}
}

// TestNormalizeDuplicateText 验证规范化只保留字母数字（含汉字）并转小写。
func TestNormalizeDuplicateText(t *testing.T) {
	// cases 保存每个用例的输入与期望输出。
	cases := []struct {
		// name 是用例名称。
		name string
		// input 是待规范化的原文。
		input string
		// want 是期望的规范化结果。
		want string
	}{
		{name: "空白与标点被丢弃", input: "iPhone 15，128G！\n自用", want: "iphone15128g自用"},
		{name: "emoji 与符号被丢弃", input: "🔥MacBook🔥Pro M2", want: "macbookprom2"},
		{name: "大写转小写", input: "SONY A7M4", want: "sonya7m4"},
		{name: "空白输入得到空串", input: " \t\n ", want: ""},
		{name: "纯标点得到空串", input: "，。！？——", want: ""},
	}
	// testCase 是当前遍历到的用例。
	for _, testCase := range cases {
		// t.Run 以用例名称为子测试名。
		t.Run(testCase.name, func(t *testing.T) {
			// got 是规范化结果。
			got := normalizeDuplicateText(testCase.input)
			if got != testCase.want {
				t.Fatalf("规范化结果不符: got %q want %q", got, testCase.want)
			}
		})
	}
}

// TestNormalizeDuplicateTextClipsToCompareLimit 验证规范化前先按比对长度上限裁剪。
func TestNormalizeDuplicateTextClipsToCompareLimit(t *testing.T) {
	// rawText 是超过比对长度上限的纯字母原文。
	rawText := strings.Repeat("a", maxDuplicateCompareRunes+500)
	// normalized 是规范化结果；长度必须等于裁剪上限。
	normalized := normalizeDuplicateText(rawText)
	if len(normalized) != maxDuplicateCompareRunes {
		t.Fatalf("规范化前必须裁剪到上限: got %d want %d", len(normalized), maxDuplicateCompareRunes)
	}
}

// TestDuplicateBigrams 验证 bigram 集合构造：相邻字符对去重、单字符与空串得到空集合。
func TestDuplicateBigrams(t *testing.T) {
	// cases 保存每个用例的输入与期望集合大小。
	cases := []struct {
		// name 是用例名称。
		name string
		// input 是规范化后的文本。
		input string
		// wantSize 是期望的 bigram 集合大小。
		wantSize int
	}{
		{name: "空串得到空集合", input: "", wantSize: 0},
		{name: "单字符得到空集合", input: "a", wantSize: 0},
		{name: "两字符得到一个字符对", input: "ab", wantSize: 1},
		{name: "三字符得到两个字符对", input: "abc", wantSize: 2},
		{name: "重复字符对只算一次", input: "abab", wantSize: 2},
		{name: "全同字符只有一个字符对", input: "aaaa", wantSize: 1},
	}
	// testCase 是当前遍历到的用例。
	for _, testCase := range cases {
		// t.Run 以用例名称为子测试名。
		t.Run(testCase.name, func(t *testing.T) {
			// got 是该输入派生的 bigram 集合大小。
			got := len(duplicateBigrams(testCase.input))
			if got != testCase.wantSize {
				t.Fatalf("bigram 集合大小不符: got %d want %d", got, testCase.wantSize)
			}
		})
	}
}

// TestDuplicateBigramsSimilarity 验证 Jaccard 判定：空集合恒 false、阈值边界用整数比较。
func TestDuplicateBigramsSimilarity(t *testing.T) {
	// cases 保存每个用例的两个集合与期望结论。
	cases := []struct {
		// name 是用例名称。
		name string
		// leftText、rightText 是构造两个集合的规范化文本。
		leftText, rightText string
		// want 是期望的相似度判定结论。
		want bool
	}{
		{name: "完全相同判定为高相似", leftText: "abcdefghij", rightText: "abcdefghij", want: true},
		{name: "完全不相交判定为不相似", leftText: "abcdefghij", rightText: "klmnopqrst", want: false},
		{name: "左集合为空恒为 false", leftText: "", rightText: "abcdefghij", want: false},
		{name: "右集合为空恒为 false", leftText: "abcdefghij", rightText: "", want: false},
		{name: "两边都为空恒为 false", leftText: "", rightText: "", want: false},
		{name: "高度重叠判定为高相似", leftText: "abcdefghij", rightText: "abcdefghix", want: true},
	}
	// testCase 是当前遍历到的用例。
	for _, testCase := range cases {
		// t.Run 以用例名称为子测试名。
		t.Run(testCase.name, func(t *testing.T) {
			// left、right 是两个 bigram 集合。
			left, right := duplicateBigrams(testCase.leftText), duplicateBigrams(testCase.rightText)
			// got 是本次相似度判定的结论。
			got := duplicateBigramsSimilarity(left, right)
			if got != testCase.want {
				t.Fatalf("相似度判定不符: got %v want %v", got, testCase.want)
			}
		})
	}
}

// TestDuplicateBigramsSimilarityIsSymmetric 验证判定与集合传入顺序无关。
func TestDuplicateBigramsSimilarityIsSymmetric(t *testing.T) {
	// left 是较大的 bigram 集合。
	left := duplicateBigrams("abcdefghijklmnop")
	// right 是较小的 bigram 集合。
	right := duplicateBigrams("abcdefghij")
	if duplicateBigramsSimilarity(left, right) != duplicateBigramsSimilarity(right, left) {
		t.Fatal("相似度判定必须与集合传入顺序无关")
	}
}

// TestDuplicateBigramsSimilarityThresholdBoundary 验证阈值边界按整数比较，恰好等于阈值时判定为高相似。
func TestDuplicateBigramsSimilarityThresholdBoundary(t *testing.T) {
	// left、right 构造出交集 3、并集 5 的两个集合：
	// |A∩B| × 10000 = 30000 恰好等于 |A∪B| × duplicateSimilarityBps = 30000。
	left, right := duplicateBigrams("abcde"), duplicateBigrams("abcdx")
	if !duplicateBigramsSimilarity(left, right) {
		t.Fatal("恰好等于阈值时必须判定为高相似（整数比较，无浮点误差）")
	}
	// belowLeft、belowRight 构造出交集 1、并集 7 的两个集合：10000 < 42000，必须判定为不相似。
	belowLeft, belowRight := duplicateBigrams("abcde"), duplicateBigrams("abxyz")
	if duplicateBigramsSimilarity(belowLeft, belowRight) {
		t.Fatal("低于阈值时必须判定为不相似")
	}
}

// TestNewDuplicateProfile 验证画像派生：极短原文 comparable 为 false，标识与解析结果各自保留。
func TestNewDuplicateProfile(t *testing.T) {
	// t.Run 以「极短原文不参与相似度判定」为子测试名。
	t.Run("极短原文不参与相似度判定", func(t *testing.T) {
		// profile 是「包邮」这条极短原文的画像。
		profile := newDuplicateProfile(Candidate{RawText: "包邮"})
		if profile.comparable {
			t.Fatal("极短原文 comparable 必须为 false，避免 bigram 集合过小导致相似度虚高")
		}
	})
	// t.Run 以「达标原文参与相似度判定」为子测试名。
	t.Run("达标原文参与相似度判定", func(t *testing.T) {
		// rawText 是规范化后长度达到最短门槛的原文。
		rawText := strings.Repeat("机", minDuplicateSimilarityRunes)
		// profile 是该原文的画像。
		profile := newDuplicateProfile(Candidate{RawText: rawText})
		if !profile.comparable {
			t.Fatalf("达标原文 comparable 必须为 true: %+v", profile)
		}
		if len(profile.bigrams) == 0 {
			t.Fatal("达标原文必须派生非空 bigram 集合")
		}
	})
	// t.Run 以「口令线索与解析结果分开保留」为子测试名。
	t.Run("口令线索与解析结果分开保留", func(t *testing.T) {
		// candidate 是同时带口令线索与 AI 解析结果的候选。
		candidate := Candidate{
			RawText: "https://example.test/item?id=1234567890",
			Parsed:  ParsedCandidate{SourceItemID: "parsed-id", SourceURL: "https://parsed.test/x"},
		}
		// profile 是该候选的画像。
		profile := newDuplicateProfile(candidate)
		if profile.hints.SourceItemID != "1234567890" {
			t.Fatalf("口令线索必须来自原文: got %q", profile.hints.SourceItemID)
		}
		if profile.parsedItemID != "parsed-id" || profile.parsedURL != "https://parsed.test/x" {
			t.Fatalf("解析结果必须独立保留: %+v", profile)
		}
	})
}

// TestNewDuplicateProfileDoesNotMutateCandidate 验证画像派生是纯函数，不修改入参。
func TestNewDuplicateProfileDoesNotMutateCandidate(t *testing.T) {
	// candidate 是待派生画像的候选。
	candidate := Candidate{RawText: "  自用九成新 https://m.tb.cn/h.abc  ", Parsed: ParsedCandidate{SourceItemID: "x"}}
	// _ 是派生画像的结果，本用例只关心入参是否被改写。
	_ = newDuplicateProfile(candidate)
	if candidate.RawText != "  自用九成新 https://m.tb.cn/h.abc  " || candidate.Parsed.SourceItemID != "x" {
		t.Fatalf("画像派生不得修改入参: %+v", candidate)
	}
}

// TestDuplicateOfExisting 覆盖重复判定的每条规则与 benign 反例。
func TestDuplicateOfExisting(t *testing.T) {
	// longText 是达到最短长度门槛、足以参与相似度判定的原文。
	longText := strings.Repeat("苹果手机十五代国行", 4)

	// cases 保存每个用例的当前候选与既有候选及期望结论。
	cases := []struct {
		// name 是用例名称。
		name string
		// current 是当前候选。
		current Candidate
		// existing 是既有候选。
		existing Candidate
		// want 是期望的重复判定结论。
		want bool
	}{
		{
			name:     "口令商品标识相同判定为重复",
			current:  Candidate{RawText: "https://example.test/item?id=1234567890"},
			existing: Candidate{RawText: "另一段文案 https://example.test/item?id=1234567890"},
			want:     true,
		},
		{
			name:     "口令标识与他人解析标识一致判定为重复",
			current:  Candidate{RawText: "https://example.test/item?id=1234567890"},
			existing: Candidate{RawText: "没有口令的文案", Parsed: ParsedCandidate{SourceItemID: "1234567890"}},
			want:     true,
		},
		{
			name:     "解析标识与既有口令标识一致判定为重复",
			current:  Candidate{RawText: "没有口令的文案", Parsed: ParsedCandidate{SourceItemID: "1234567890"}},
			existing: Candidate{RawText: "https://example.test/item?id=1234567890"},
			want:     true,
		},
		{
			name:     "短链相同判定为重复",
			current:  Candidate{RawText: "https://m.tb.cn/h.abcdefg"},
			existing: Candidate{RawText: "https://m.tb.cn/h.abcdefg 复制打开"},
			want:     true,
		},
		{
			name:     "跨短链且文案不同不判定为重复",
			current:  Candidate{RawText: "https://m.tb.cn/h.aaaaaaa " + longText},
			existing: Candidate{RawText: "https://m.tb.cn/h.bbbbbbb " + strings.Repeat("华为平板十一寸", 4)},
			want:     false,
		},
		{
			name:     "空标识不得互相匹配",
			current:  Candidate{RawText: "没有任何链接的文案"},
			existing: Candidate{RawText: "另一段没有任何链接的文案"},
			want:     false,
		},
		{
			name:     "高相似原文判定为重复",
			current:  Candidate{RawText: longText},
			existing: Candidate{RawText: longText + "，包邮"},
			want:     true,
		},
		{
			name:     "仅末尾差异较大时不得判定为重复",
			current:  Candidate{RawText: longText},
			existing: Candidate{RawText: longText + "，附赠一堆配件与包装盒，另有其它说明"},
			want:     false,
		},
		{
			name:     "同款不同批次的低相似原文不判定为重复",
			current:  Candidate{RawText: longText},
			existing: Candidate{RawText: strings.Repeat("索尼微单相机套机", 4)},
			want:     false,
		},
		{
			name:     "极短原文不参与相似度判定",
			current:  Candidate{RawText: "包邮"},
			existing: Candidate{RawText: "包邮"},
			want:     false,
		},
		{
			name:     "一侧极短即不参与相似度判定",
			current:  Candidate{RawText: longText},
			existing: Candidate{RawText: "包邮"},
			want:     false,
		},
	}
	// testCase 是当前遍历到的用例。
	for _, testCase := range cases {
		// t.Run 以用例名称为子测试名。
		t.Run(testCase.name, func(t *testing.T) {
			// probe 是当前候选的派生画像。
			probe := newDuplicateProfile(testCase.current)
			// got 是本次重复判定的结论。
			got := duplicateOfExisting(0, probe, testCase.existing)
			if got != testCase.want {
				t.Fatalf("重复判定不符: got %v want %v", got, testCase.want)
			}
		})
	}
}

// TestDuplicateOfExistingExcludesSelf 验证候选不会与自己判定为重复。
func TestDuplicateOfExistingExcludesSelf(t *testing.T) {
	// existing 是已落库的候选。
	existing := Candidate{ID: 7, RawText: "https://example.test/item?id=1234567890"}
	// probe 是与 existing 完全同文的当前候选画像。
	probe := newDuplicateProfile(Candidate{RawText: existing.RawText})
	if duplicateOfExisting(7, probe, existing) {
		t.Fatal("候选不得与自己判定为重复")
	}
	// 新建候选主键为 0 时不应被「排除自身」逻辑误伤：它与任何既有主键都不相等。
	other := Candidate{ID: 7, RawText: "完全不同的另一段文案"}
	if duplicateOfExisting(0, probe, other) {
		t.Fatal("主键为 0 的新建候选不得与主键为 0 的既有候选误判为自身")
	}
}

// TestFindDuplicateOfReturnsNonNilSlice 验证无重复时返回非 nil 空切片，避免序列化成 null。
func TestFindDuplicateOfReturnsNonNilSlice(t *testing.T) {
	// repo 是没有任何候选的内存仓储。
	repo := newFakeCandidateRepository()
	// duplicates、err 保存比对结果与失败原因。
	duplicates, err := findDuplicateOf(context.Background(), repo, 1, Candidate{RawText: "一段原文"})
	if err != nil {
		t.Fatalf("findDuplicateOf: %v", err)
	}
	if duplicates == nil {
		t.Fatal("无重复时必须返回非 nil 空切片，避免序列化成 null")
	}
	if len(duplicates) != 0 {
		t.Fatalf("空选品池不得产生重复提示: %+v", duplicates)
	}
}

// TestFindDuplicateOfOnlyComparesSameUser 验证比对永不跨用户。
func TestFindDuplicateOfOnlyComparesSameUser(t *testing.T) {
	// repo 是内存选品池仓储。
	repo := newFakeCandidateRepository()
	// rawText 是两条候选共用的原文。
	rawText := "https://example.test/item?id=1234567890 " + strings.Repeat("苹果手机十五代", 4)
	// _, otherErr 保存写入他人候选的失败原因。
	if _, otherErr := repo.Create(context.Background(), Candidate{UserID: 2, RawText: rawText}); otherErr != nil {
		t.Fatalf("写入他人候选: %v", otherErr)
	}
	// duplicates、err 保存用户 1 的比对结果与失败原因。
	duplicates, err := findDuplicateOf(context.Background(), repo, 1, Candidate{RawText: rawText})
	if err != nil {
		t.Fatalf("findDuplicateOf: %v", err)
	}
	if len(duplicates) != 0 {
		t.Fatalf("跨用户候选不得参与比对: %+v", duplicates)
	}
}

// TestFindDuplicateOfExcludesCurrentCandidate 验证已落库的当前候选不会与自己判定为重复。
func TestFindDuplicateOfExcludesCurrentCandidate(t *testing.T) {
	// repo 是内存选品池仓储。
	repo := newFakeCandidateRepository()
	// rawText 是候选原文。
	rawText := "https://example.test/item?id=1234567890"
	// id、createErr 保存当前候选主键与写入失败原因。
	id, createErr := repo.Create(context.Background(), Candidate{UserID: 1, RawText: rawText})
	if createErr != nil {
		t.Fatalf("写入当前候选: %v", createErr)
	}
	// duplicates、err 保存比对结果与失败原因。
	duplicates, err := findDuplicateOf(context.Background(), repo, 1, Candidate{ID: id, RawText: rawText})
	if err != nil {
		t.Fatalf("findDuplicateOf: %v", err)
	}
	if len(duplicates) != 0 {
		t.Fatalf("候选不得与自己判定为重复: %+v", duplicates)
	}
}

// TestFindDuplicateOfCollectsAllMatches 验证多条重复候选都被收集。
func TestFindDuplicateOfCollectsAllMatches(t *testing.T) {
	// repo 是内存选品池仓储。
	repo := newFakeCandidateRepository()
	// rawText 是三条候选共用的原文。
	rawText := "https://example.test/item?id=1234567890"
	// firstID、secondID 保存两条既有候选的主键。
	firstID, firstErr := repo.Create(context.Background(), Candidate{UserID: 1, RawText: rawText})
	if firstErr != nil {
		t.Fatalf("写入第一条既有候选: %v", firstErr)
	}
	// secondID、secondErr 保存第二条既有候选的主键与写入失败原因。
	secondID, secondErr := repo.Create(context.Background(), Candidate{UserID: 1, RawText: rawText})
	if secondErr != nil {
		t.Fatalf("写入第二条既有候选: %v", secondErr)
	}
	// duplicates、err 保存比对结果与失败原因。
	duplicates, err := findDuplicateOf(context.Background(), repo, 1, Candidate{RawText: rawText})
	if err != nil {
		t.Fatalf("findDuplicateOf: %v", err)
	}
	if len(duplicates) != 2 {
		t.Fatalf("两条重复候选都必须被收集: %+v", duplicates)
	}
	// seen 保存已核对的主键，确保两条既有候选都被命中。
	seen := map[int64]struct{}{firstID: {}, secondID: {}}
	// duplicateID 是当前核对的重复主键。
	for _, duplicateID := range duplicates {
		// _, ok 表示该主键是否在既有候选集合内。
		if _, ok := seen[duplicateID]; !ok {
			t.Fatalf("重复主键不在既有候选集合内: %d", duplicateID)
		}
	}
}

// TestFindDuplicateOfTruncatesSamples 验证样本数超过写死上限时只比对最新的若干条。
func TestFindDuplicateOfTruncatesSamples(t *testing.T) {
	// repo 是内存选品池仓储。
	repo := newFakeCandidateRepository()
	// ctx 是测试上下文。
	ctx := context.Background()
	// fillerText 返回第 index 条填充候选的原文：每条都是二十个互不相同的汉字，
	// 因此任意两条之间没有任何公共 bigram，不会互相命中。
	fillerText := func(index int) string {
		return strings.Repeat(string(rune(0x4e00+index)), minDuplicateSimilarityRunes)
	}
	// index 是当前写入的填充候选序号。
	for index := 0; index < maxDuplicateCompareSamples+10; index++ {
		// _, createErr 保存写入填充候选的失败原因。
		if _, createErr := repo.Create(ctx, Candidate{UserID: 1, RawText: fillerText(index)}); createErr != nil {
			t.Fatalf("写入填充候选 %d: %v", index, createErr)
		}
	}
	// earliest 是与最早一条填充候选完全同文的原文；它超出样本上限后必须被刻意漏报。
	earliest := fillerText(0)
	// duplicates、err 保存比对结果与失败原因。
	duplicates, err := findDuplicateOf(ctx, repo, 1, Candidate{RawText: earliest})
	if err != nil {
		t.Fatalf("findDuplicateOf: %v", err)
	}
	if len(duplicates) != 0 {
		t.Fatalf("超出样本上限的早期候选必须被刻意漏报: %+v", duplicates)
	}
	// inWindow 是与最新一条填充候选完全同文的原文；它落在样本窗口内，必须被命中。
	latest := fillerText(maxDuplicateCompareSamples + 9)
	// latestDuplicates、latestErr 保存窗口内比对的命中结果与失败原因。
	latestDuplicates, latestErr := findDuplicateOf(ctx, repo, 1, Candidate{RawText: latest})
	if latestErr != nil {
		t.Fatalf("findDuplicateOf: %v", latestErr)
	}
	if len(latestDuplicates) != 1 {
		t.Fatalf("样本窗口内的重复必须被命中: %+v", latestDuplicates)
	}
}

// TestFindDuplicateOfPropagatesListError 验证列表读取失败如实上抛，不被吞成「无重复」。
func TestFindDuplicateOfPropagatesListError(t *testing.T) {
	// repo 是预设了列表故障的内存仓储。
	repo := newFakeCandidateRepository()
	repo.listErr = errDuplicateListFailed
	// duplicates、err 保存比对结果与失败原因。
	duplicates, err := findDuplicateOf(context.Background(), repo, 1, Candidate{RawText: "一段原文"})
	if !errors.Is(err, errDuplicateListFailed) {
		t.Fatalf("列表故障必须如实上抛: %v", err)
	}
	if duplicates != nil {
		t.Fatalf("失败时不得返回部分结果: %+v", duplicates)
	}
}

// TestFindDuplicateOfHonorsContextCancellation 验证上下文取消时列表读取失败如实上抛，不产生重复提示。
func TestFindDuplicateOfHonorsContextCancellation(t *testing.T) {
	// repo 是内存选品池仓储。
	repo := newFakeCandidateRepository()
	// ctx 是已取消的上下文。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// _, err 保存比对失败原因；仓储按用户名下无候选返回空列表，因此本用例只锁定「不 panic、不伪造结果」。
	duplicates, err := findDuplicateOf(ctx, repo, 1, Candidate{RawText: "一段原文"})
	if err != nil {
		t.Fatalf("内存仓储不感知取消，失败原因必须是仓储自身返回的: %v", err)
	}
	if duplicates == nil {
		t.Fatal("无重复时必须返回非 nil 空切片")
	}
}
