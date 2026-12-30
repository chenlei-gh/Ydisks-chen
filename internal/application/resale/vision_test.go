package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeVisionImageSource 是内存版视觉图片读取端口，记录每次调用的用户与图片主键。
type fakeVisionImageSource struct {
	// calls 记录 ImageContent 被调用的次数。
	calls int
	// gotUserIDs 按调用顺序记录收到的用户主键。
	gotUserIDs []int64
	// gotImageIDs 按调用顺序记录收到的图片主键。
	gotImageIDs []int64
	// content 按图片主键返回图片内容与失败原因；未预设时返回 ErrImageNotFound。
	content func(userID, imageID int64) (VisionImage, error)
}

// ImageContent 记录调用参数并返回预设内容；未预设内容函数时按图片不存在拒绝。
func (f *fakeVisionImageSource) ImageContent(_ context.Context, userID, imageID int64) (VisionImage, error) {
	f.calls++
	f.gotUserIDs = append(f.gotUserIDs, userID)
	f.gotImageIDs = append(f.gotImageIDs, imageID)
	if f.content == nil {
		return VisionImage{}, ErrImageNotFound
	}
	return f.content(userID, imageID)
}

// assertVisionValidationError 断言错误是应用层输入校验错误且消息精确匹配。
// err 是待检查错误；wantMessage 是期望的完整中文消息。
func assertVisionValidationError(t *testing.T, err error, wantMessage string) {
	t.Helper()
	// validationErr 是类型断言后的校验错误。
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("期望 ValidationError，got %T: %v", err, err)
	}
	if validationErr.Message != wantMessage {
		t.Fatalf("校验消息不符: got %q want %q", validationErr.Message, wantMessage)
	}
}

// TestNormalizeVisionImageIDs 验证图片主键去重保序、数量上限与非法主键的拒绝文案。
func TestNormalizeVisionImageIDs(t *testing.T) {
	// dedupIDs、dedupErr 保存去重保序后的主键与失败原因。
	dedupIDs, dedupErr := normalizeVisionImageIDs([]int64{3, 1, 3, 2, 1}, "验货图片")
	if dedupErr != nil {
		t.Fatalf("正常去重不应失败: %v", dedupErr)
	}
	// wantIDs 是去重保序后的期望主键序列。
	wantIDs := []int64{3, 1, 2}
	if len(dedupIDs) != len(wantIDs) || dedupIDs[0] != wantIDs[0] || dedupIDs[1] != wantIDs[1] || dedupIDs[2] != wantIDs[2] {
		t.Fatalf("去重保序结果不符: got %v want %v", dedupIDs, wantIDs)
	}

	// maxCountIDs 是恰好达到数量上限的图片主键序列。
	maxCountIDs := make([]int64, maxInspectionImages)
	// index 是填充主键时的当前下标。
	for index := range maxCountIDs {
		maxCountIDs[index] = int64(index + 1)
	}
	// atLimitIDs、atLimitErr 保存恰好 20 张图的归一化结果与失败原因。
	atLimitIDs, atLimitErr := normalizeVisionImageIDs(maxCountIDs, "面单图片")
	if atLimitErr != nil || len(atLimitIDs) != maxInspectionImages {
		t.Fatalf("恰好 %d 张应通过: len=%d err=%v", maxInspectionImages, len(atLimitIDs), atLimitErr)
	}

	// cases 是「名称、输入、类别标签、期望错误」组合，覆盖空列表、超限与非法主键。
	cases := []struct {
		// name 是子测试名称。
		name string
		// input 是待归一化的图片主键列表。
		input []int64
		// label 是面向用户的图片类别名称。
		label string
		// wantMessage 是期望的完整校验消息。
		wantMessage string
	}{
		{name: "空列表-验货", input: nil, label: "验货图片", wantMessage: "验货图片至少提供一张图片"},
		{name: "空列表-面单", input: []int64{}, label: "面单图片", wantMessage: "面单图片至少提供一张图片"},
		{name: "超过数量上限", input: append(append([]int64{}, maxCountIDs...), 21), label: "验货图片", wantMessage: "验货图片不超过 20 张"},
		{name: "零主键", input: []int64{0}, label: "验货图片", wantMessage: "验货图片必须是图片库中的有效图片"},
		{name: "负主键", input: []int64{-1}, label: "面单图片", wantMessage: "面单图片必须是图片库中的有效图片"},
		{name: "超过主键上限", input: []int64{maxImageIDValue + 1}, label: "面单图片", wantMessage: "面单图片必须是图片库中的有效图片"},
	}
	// testCase 是当前遍历的校验用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// gotIDs、gotErr 保存归一化结果与失败原因。
			gotIDs, gotErr := normalizeVisionImageIDs(testCase.input, testCase.label)
			if gotIDs != nil {
				t.Fatalf("校验失败不得返回主键: got %v", gotIDs)
			}
			assertVisionValidationError(t, gotErr, testCase.wantMessage)
		})
	}
}

// TestLoadVisionImagesRejectsInvalidSourceAndContent 验证端口缺失、空字节、超限与非法 MIME 都被拒绝。
func TestLoadVisionImagesRejectsInvalidSourceAndContent(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// _, nilSourceErr 保存端口缺失时的失败原因。
	_, nilSourceErr := loadVisionImages(ctx, nil, 1, []int64{1})
	if nilSourceErr == nil || nilSourceErr.Error() != "视觉图片读取端口未初始化" {
		t.Fatalf("端口缺失必须拒绝，got err=%v", nilSourceErr)
	}

	// oversized 是超过单张上限一个字节的图片数据。
	oversized := make([]byte, visionImageMaxBytes+1)
	// cases 是「名称、图片内容、期望校验消息」组合，覆盖每一种内容非法分支。
	cases := []struct {
		// name 是子测试名称。
		name string
		// image 是图片源返回的内容。
		image VisionImage
		// wantMessage 是期望的完整校验消息。
		wantMessage string
	}{
		{name: "空字节", image: VisionImage{ContentType: visionImageMimePNG}, wantMessage: "图片内容为空"},
		{name: "超过 10 MiB", image: VisionImage{ContentType: visionImageMimePNG, Data: oversized}, wantMessage: "单张图片不能超过 10 MiB"},
		{name: "非法 MIME", image: VisionImage{ContentType: "image/bmp", Data: []byte{1}}, wantMessage: "图片类型不受支持，仅支持 PNG、JPEG、GIF 或 WebP"},
		{name: "带空白大写 MIME 不归一", image: VisionImage{ContentType: " IMAGE/PNG ", Data: []byte{1}}, wantMessage: "图片类型不受支持，仅支持 PNG、JPEG、GIF 或 WebP"},
	}
	// testCase 是当前遍历的内容非法用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// source 是按用例返回固定内容的图片源。
			source := &fakeVisionImageSource{content: func(int64, int64) (VisionImage, error) {
				return testCase.image, nil
			}}
			// _, loadErr 保存读取失败原因。
			_, loadErr := loadVisionImages(ctx, source, 7, []int64{5})
			assertVisionValidationError(t, loadErr, testCase.wantMessage)
			if source.calls != 1 || source.gotUserIDs[0] != 7 || source.gotImageIDs[0] != 5 {
				t.Fatalf("读取参数必须原样透传: calls=%d users=%v images=%v", source.calls, source.gotUserIDs, source.gotImageIDs)
			}
		})
	}
}

// TestLoadVisionImagesKeepsOrderAndPropagatesErrors 验证按主键顺序读取、透传底层错误并保留哨兵。
func TestLoadVisionImagesKeepsOrderAndPropagatesErrors(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// contents 按图片主键保存预设内容，验证返回顺序与入参一致。
	contents := map[int64]VisionImage{
		2: {ContentType: visionImageMimeJPEG, Data: []byte("jpeg-2")},
		5: {ContentType: visionImageMimeWebP, Data: []byte("webp-5")},
		9: {ContentType: visionImageMimeGIF, Data: []byte("gif-9")},
	}
	// source 是按主键返回预设内容的图片源。
	source := &fakeVisionImageSource{content: func(_ int64, imageID int64) (VisionImage, error) {
		// image、ok 保存预设内容及其是否存在。
		image, ok := contents[imageID]
		if !ok {
			return VisionImage{}, ErrImageNotFound
		}
		return image, nil
	}}
	// loaded、loadErr 保存按序读取的图片与失败原因。
	loaded, loadErr := loadVisionImages(ctx, source, 42, []int64{9, 2, 5})
	if loadErr != nil {
		t.Fatalf("正常读取不应失败: %v", loadErr)
	}
	if len(loaded) != 3 || string(loaded[0].Data) != "gif-9" || string(loaded[1].Data) != "jpeg-2" || string(loaded[2].Data) != "webp-5" {
		t.Fatalf("返回顺序必须与入参一致: %+v", loaded)
	}
	if source.gotUserIDs[0] != 42 || source.gotUserIDs[2] != 42 {
		t.Fatalf("用户主键必须逐张透传: %v", source.gotUserIDs)
	}

	// _, notFoundErr 保存中间某张图片不存在时的失败原因。
	_, notFoundErr := loadVisionImages(ctx, source, 42, []int64{9, 404, 5})
	if !errors.Is(notFoundErr, ErrImageNotFound) {
		t.Fatalf("必须保留图片不存在哨兵，got err=%v", notFoundErr)
	}

	// failure 是底层图片源返回的无关故障。
	failure := errors.New("图片存储读取失败")
	// failingSource 是始终返回该故障的图片源。
	failingSource := &fakeVisionImageSource{content: func(int64, int64) (VisionImage, error) {
		return VisionImage{}, failure
	}}
	// _, failureErr 保存透传后的失败原因。
	_, failureErr := loadVisionImages(ctx, failingSource, 42, []int64{1})
	if !errors.Is(failureErr, failure) {
		t.Fatalf("底层错误必须原样透传，got err=%v", failureErr)
	}
	if failingSource.calls != 1 {
		t.Fatalf("首张失败后不得继续读取其余图片: calls=%d", failingSource.calls)
	}
}

// TestValidVisionImageMimeType 验证 MIME 白名单大小写敏感且不接受空白包裹。
func TestValidVisionImageMimeType(t *testing.T) {
	// cases 是「MIME 文本、是否允许」组合。
	cases := []struct {
		// mimeType 是待判断的 MIME 类型。
		mimeType string
		// want 是期望的允许结果。
		want bool
	}{
		{mimeType: visionImageMimePNG, want: true},
		{mimeType: visionImageMimeJPEG, want: true},
		{mimeType: visionImageMimeGIF, want: true},
		{mimeType: visionImageMimeWebP, want: true},
		{mimeType: " IMAGE/PNG ", want: false},
		{mimeType: "image/png; charset=binary", want: false},
		{mimeType: "image/bmp", want: false},
		{mimeType: "", want: false},
	}
	// testCase 是当前遍历的 MIME 用例。
	for _, testCase := range cases {
		// got 是当前 MIME 的允许判断结果。
		if got := validVisionImageMimeType(testCase.mimeType); got != testCase.want {
			t.Fatalf("MIME %q 判断不符: got %v want %v", testCase.mimeType, got, testCase.want)
		}
	}
}

// TestClipVisionRunesAndAppendNote 验证按字符截断、非正上限不截断与提示条数上限。
func TestClipVisionRunesAndAppendNote(t *testing.T) {
	// clipped 是恰好按字符上限截断后的文本。
	clipped := clipVisionRunes("一二三四五", 3)
	if clipped != "一二三" {
		t.Fatalf("必须按 Unicode 字符截断: got %q", clipped)
	}
	if clipVisionRunes("一二三", 3) != "一二三" {
		t.Fatalf("恰好等于上限不得截断")
	}
	if clipVisionRunes("一二三", 0) != "一二三" || clipVisionRunes("一二三", -1) != "一二三" {
		t.Fatalf("非正上限必须原样返回")
	}

	// fullNotes 是恰好达到条数上限的提示列表。
	fullNotes := make([]string, 0, maxVisionNotes)
	// index 是填充提示列表时的当前下标。
	for index := 0; index < maxVisionNotes; index++ {
		fullNotes = append(fullNotes, "已有提示")
	}
	// appendedFull 是在已满列表上追加以确认原样返回。
	appendedFull := appendVisionNote(fullNotes, "追加提示")
	if len(appendedFull) != maxVisionNotes || appendedFull[maxVisionNotes-1] != "已有提示" {
		t.Fatalf("已满时不得追加: len=%d last=%q", len(appendedFull), appendedFull[maxVisionNotes-1])
	}
	// longNote 是超过单条上限 201 个字符的提示。
	longNote := strings.Repeat("长", maxVisionNoteRunes+1)
	// appendedClipped 是在一条提示基础上追加以确认单条裁剪。
	appendedClipped := appendVisionNote([]string{"旧提示"}, longNote)
	if len(appendedClipped) != 2 || len([]rune(appendedClipped[1])) != maxVisionNoteRunes {
		t.Fatalf("追加提示必须裁剪到上限: len=%d runes=%d", len(appendedClipped), len([]rune(appendedClipped[1])))
	}
}

// TestVisionNoteHasAssertion 验证主观断言命中中文关键词表，普通画面描述不命中。
func TestVisionNoteHasAssertion(t *testing.T) {
	// cases 是「提示文本、是否命中断言」组合。
	cases := []struct {
		// note 是待检查的提示文本。
		note string
		// want 是期望的命中结果。
		want bool
	}{
		{note: "正品保证", want: true},
		{note: "外观成色良好", want: true},
		{note: "无暗病", want: true},
		{note: "边角有一处轻微划痕，请核对", want: false},
		{note: "", want: false},
	}
	// testCase 是当前遍历的断言用例。
	for _, testCase := range cases {
		// got 是当前提示的断言命中结果。
		if got := visionNoteHasAssertion(testCase.note); got != testCase.want {
			t.Fatalf("断言判断不符: note=%q got %v want %v", testCase.note, got, testCase.want)
		}
	}
}

// TestNormalizeVisionConfidence 验证只保留 high 与 medium，其余归为 low 并丢弃空字段名。
func TestNormalizeVisionConfidence(t *testing.T) {
	// raw 是模型返回的置信标记映射，覆盖大小写空白、未知取值与空字段名。
	raw := map[string]string{
		" appearance ": " HIGH ",
		"defects":      "Medium",
		"serialNo":     "weird",
		"accessories":  "",
		"   ":          "high",
	}
	// normalized 保存收敛后的置信标记。
	normalized := normalizeVisionConfidence(raw)
	if len(normalized) != 4 {
		t.Fatalf("空字段名必须丢弃，got %+v", normalized)
	}
	if normalized["appearance"] != visionConfidenceHigh || normalized["defects"] != visionConfidenceMedium {
		t.Fatalf("high 与 medium 必须保留: %+v", normalized)
	}
	if normalized["serialNo"] != visionConfidenceLow || normalized["accessories"] != visionConfidenceLow {
		t.Fatalf("其余取值必须归为 low: %+v", normalized)
	}
	// emptyNormalized 是空输入时的收敛结果。
	emptyNormalized := normalizeVisionConfidence(nil)
	if emptyNormalized == nil || len(emptyNormalized) != 0 {
		t.Fatalf("空输入必须返回非 nil 空 map: %+v", emptyNormalized)
	}
}

// TestNormalizeVisionNotes 验证断言丢弃、中性改写、单条裁剪与满额后不再扫描。
func TestNormalizeVisionNotes(t *testing.T) {
	// mixed 保存丢弃断言、跳过空提示并追加中性提示后的结果。
	mixed := normalizeVisionNotes([]string{"  ", "请核对序列号", "正品保证", "边角轻微磨损", "成色良好"})
	if len(mixed) != 3 || mixed[0] != "请核对序列号" || mixed[1] != "边角轻微磨损" {
		t.Fatalf("空提示与断言提示必须被处理: %+v", mixed)
	}
	if mixed[2] != "模型提示含主观判断，已忽略，待人工核对" {
		t.Fatalf("命中断言必须改写为中性提示: %+v", mixed)
	}

	// noAssertion 是没有任何断言告警时的收敛结果。
	noAssertion := normalizeVisionNotes([]string{"请核对序列号"})
	if len(noAssertion) != 1 || noAssertion[0] != "请核对序列号" {
		t.Fatalf("未命中断言不得改写: %+v", noAssertion)
	}

	// noDropped 是 19 条有效提示加 1 条断言提示的遍历结果。
	raw := make([]string, 0, 22)
	// index 是填充提示列表时的当前下标。
	for index := 0; index < maxVisionNotes-1; index++ {
		raw = append(raw, "待核对项")
	}
	raw = append(raw, "正品保证")
	// afterAssertion 是循环后追加的中性提示。
	afterAssertion := normalizeVisionNotes(raw)
	if len(afterAssertion) != maxVisionNotes {
		t.Fatalf("19 条加中性提示应凑满 20 条: len=%d", len(afterAssertion))
	}
	if afterAssertion[maxVisionNotes-1] != "模型提示含主观判断，已忽略，待人工核对" {
		t.Fatalf("中性提示必须位于末尾: %+v", afterAssertion[maxVisionNotes-1])
	}

	// full 是满 20 条后继续遇到断言提示的遍历结果。
	full := make([]string, 0, 22)
	// fillIndex 是填充满额提示列表时的当前下标。
	for fillIndex := 0; fillIndex < maxVisionNotes; fillIndex++ {
		full = append(full, "待核对项")
	}
	full = append(full, "正品保证", "后续提示")
	// fullNormalized 是满额后的收敛结果。
	fullNormalized := normalizeVisionNotes(full)
	if len(fullNormalized) != maxVisionNotes {
		t.Fatalf("满额后不得再多出中性提示: len=%d", len(fullNormalized))
	}
	if fullNormalized[maxVisionNotes-1] != "待核对项" {
		t.Fatalf("满额后必须保持原样不触发中性提示: got %q", fullNormalized[maxVisionNotes-1])
	}

	// longNormalized 是单条超过上限提示的收敛结果。
	longNormalized := normalizeVisionNotes([]string{strings.Repeat("长", maxVisionNoteRunes+10)})
	if len(longNormalized) != 1 || len([]rune(longNormalized[0])) != maxVisionNoteRunes {
		t.Fatalf("单条提示必须裁剪到上限: runes=%d", len([]rune(longNormalized[0])))
	}
}
