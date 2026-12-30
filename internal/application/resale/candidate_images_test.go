package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeVisionCandidateParser 是多模态选品解析端口的内存替身。
type fakeVisionCandidateParser struct {
	// parsed 是解析成功时返回的结构化结果。
	parsed ParsedCandidate
	// err 非空时 ParseCandidate 返回该错误，模拟视觉模型不可用。
	err error
	// calls 记录 ParseCandidate 被调用的次数。
	calls int
	// gotUserID 记录最近一次收到的发起用户主键。
	gotUserID int64
	// gotRawText 记录最近一次收到的原文。
	gotRawText string
	// gotImageCount 记录最近一次收到的图片张数。
	gotImageCount int
}

// ParseCandidate 记录调用参数并返回预设结果或预设错误。
func (f *fakeVisionCandidateParser) ParseCandidate(_ context.Context, userID int64, rawText string, images []VisionImage) (ParsedCandidate, error) {
	f.calls++
	f.gotUserID = userID
	f.gotRawText = rawText
	f.gotImageCount = len(images)
	if f.err != nil {
		return ParsedCandidate{}, f.err
	}
	return f.parsed, nil
}

// newCandidateVisionFixture 构造接入图片库与多模态端口的选品池夹具。
// images 为 nil 时表示未接入图片库；visionParser 为 nil 时表示未配置视觉模型。
func newCandidateVisionFixture(t *testing.T, parser CandidateParser, images VisionImageSource, visionParser VisionCandidateParser) candidateFixture {
	t.Helper()
	// repo 是本次测试独占的内存仓储。
	repo := newFakeCandidateRepository()
	// service、err 保存 NewCandidateServiceWithVision 的返回结果与失败原因。
	service, err := NewCandidateServiceWithVision(repo, parser, images, visionParser)
	if err != nil {
		t.Fatalf("NewCandidateServiceWithVision: %v", err)
	}
	// now 固定为 fixedNowUnix，让创建与更新时间可断言。
	service.now = func() int64 { return fixedNowUnix }
	return candidateFixture{service: service, repo: repo}
}

// pngVisionSource 返回一个对任意图片主键都给出合法 PNG 字节的图片读取端口。
func pngVisionSource() *fakeVisionImageSource {
	return &fakeVisionImageSource{content: func(int64, int64) (VisionImage, error) {
		return VisionImage{ContentType: visionImageMimePNG, Data: []byte{0x89, 'P', 'N', 'G'}}, nil
	}}
}

// TestNewCandidateServiceWithVisionRejectsNilRepository 验证必需端口缺失时构造失败。
func TestNewCandidateServiceWithVisionRejectsNilRepository(t *testing.T) {
	// service、err 保存构造结果与失败原因。
	service, err := NewCandidateServiceWithVision(nil, &fakeCandidateParser{}, pngVisionSource(), &fakeVisionCandidateParser{})
	if err == nil || service != nil {
		t.Fatalf("端口缺失必须失败，got service=%v err=%v", service, err)
	}
}

// TestAddCandidateWithImagesUsesVisionParser 验证附图录入把原文与图片一起交给多模态端口并回写解析结果。
func TestAddCandidateWithImagesUsesVisionParser(t *testing.T) {
	// visionParser 是返回样例解析结果的多模态替身。
	visionParser := &fakeVisionCandidateParser{parsed: parsedCandidateSample()}
	// textParser 是纯文本端口；本用例不应被调用。
	textParser := &fakeCandidateParser{parsed: ParsedCandidate{Category: "不应被使用"}}
	// f 是接入图片库与多模态端口的夹具。
	f := newCandidateVisionFixture(t, textParser, pngVisionSource(), visionParser)

	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidateWithImages(context.Background(), 1, "  卖家标题：某品牌 X1  ", []int64{3, 3, 5})
	if err != nil {
		t.Fatalf("AddCandidateWithImages: %v", err)
	}
	if visionParser.calls != 1 || visionParser.gotUserID != 1 {
		t.Fatalf("多模态端口必须按录入者身份被调用一次: calls=%d userID=%d", visionParser.calls, visionParser.gotUserID)
	}
	if visionParser.gotRawText != "卖家标题：某品牌 X1" {
		t.Fatalf("多模态端口必须收到去空白后的原文: got %q", visionParser.gotRawText)
	}
	if visionParser.gotImageCount != 2 {
		t.Fatalf("重复主键必须先去重再读图: got %d 张", visionParser.gotImageCount)
	}
	if textParser.calls != 0 {
		t.Fatal("视觉成功时不得调用纯文本端口")
	}
	if created.Candidate.Parsed.Category != "数码" || created.Candidate.ID == 0 {
		t.Fatalf("多模态解析结果必须回写: %+v", created.Candidate)
	}
	if created.DuplicateOf == nil {
		t.Fatal("无重复时必须返回非 nil 空切片，避免序列化成 null")
	}
}

// TestAddCandidateWithImagesPureImagePath 验证纯图录入（原文为空）走多模态端口且不触达纯文本端口。
func TestAddCandidateWithImagesPureImagePath(t *testing.T) {
	// visionParser 是返回样例解析结果的多模态替身。
	visionParser := &fakeVisionCandidateParser{parsed: parsedCandidateSample()}
	// textParser 是纯文本端口；纯图路径下没有任何文本可解析，不应被调用。
	textParser := &fakeCandidateParser{}
	// f 是接入图片库与多模态端口的夹具。
	f := newCandidateVisionFixture(t, textParser, pngVisionSource(), visionParser)

	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidateWithImages(context.Background(), 1, "   ", []int64{7})
	if err != nil {
		t.Fatalf("纯图录入: %v", err)
	}
	if visionParser.calls != 1 || visionParser.gotRawText != "" || visionParser.gotImageCount != 1 {
		t.Fatalf("纯图路径必须把空原文与图片交给多模态端口: %+v", visionParser)
	}
	if textParser.calls != 0 {
		t.Fatal("纯图路径不得调用纯文本端口")
	}
	if created.Candidate.RawText != "" {
		t.Fatalf("纯图录入的原文必须为空串: got %q", created.Candidate.RawText)
	}
}

// TestAddCandidateWithImagesRejectsEmptyTextAndImages 验证原文与图片同时为空时被拒绝且不落库。
func TestAddCandidateWithImagesRejectsEmptyTextAndImages(t *testing.T) {
	// f 是接入图片库与多模态端口的夹具。
	f := newCandidateVisionFixture(t, &fakeCandidateParser{}, pngVisionSource(), &fakeVisionCandidateParser{})
	// _, err 保存录入失败原因。
	_, err := f.service.AddCandidateWithImages(context.Background(), 1, "   ", nil)
	if err == nil {
		t.Fatal("原文与图片同时为空必须被拒绝")
	}
	// validationErr 是类型断言后的校验错误。
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("必须返回输入校验错误: %v", err)
	}
	if f.repo.createCalls != 0 {
		t.Fatal("校验失败时不得落库")
	}
}

// TestAddCandidateWithImagesRejectsInvalidImageIDs 验证非法图片主键与超限数量被拒绝且不读图不落库。
func TestAddCandidateWithImagesRejectsInvalidImageIDs(t *testing.T) {
	// cases 保存每个用例的图片主键集合与期望校验消息。
	cases := []struct {
		// name 是用例名称。
		name string
		// imageIDs 是本次提交的图片主键集合。
		imageIDs []int64
		// wantMessage 是期望的完整中文校验消息。
		wantMessage string
	}{
		{name: "零图片主键", imageIDs: []int64{0}, wantMessage: "候选图片必须是图片库中的有效图片"},
		{name: "负图片主键", imageIDs: []int64{-1}, wantMessage: "候选图片必须是图片库中的有效图片"},
		{name: "超大图片主键", imageIDs: []int64{maxImageIDValue + 1}, wantMessage: "候选图片必须是图片库中的有效图片"},
		{name: "图片数量超限", imageIDs: make([]int64, maxInspectionImages+1), wantMessage: "候选图片不超过 20 张"},
	}
	// testCase 是当前遍历到的用例。
	for _, testCase := range cases {
		// t.Run 以用例名称为子测试名。
		t.Run(testCase.name, func(t *testing.T) {
			// images 是记录调用次数的图片读取端口。
			images := pngVisionSource()
			// f 是接入该端口的夹具。
			f := newCandidateVisionFixture(t, &fakeCandidateParser{}, images, &fakeVisionCandidateParser{})
			// _, err 保存录入失败原因。
			_, err := f.service.AddCandidateWithImages(context.Background(), 1, "一段原文", testCase.imageIDs)
			// validationErr 是类型断言后的校验错误。
			var validationErr *ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("必须返回输入校验错误: %v", err)
			}
			if validationErr.Message != testCase.wantMessage {
				t.Fatalf("校验消息不符: got %q want %q", validationErr.Message, testCase.wantMessage)
			}
			if images.calls != 0 {
				t.Fatal("主键校验失败时不得读取图片")
			}
			if f.repo.createCalls != 0 {
				t.Fatal("主键校验失败时不得落库")
			}
		})
	}
}

// TestAddCandidateWithImagesRejectsOverlongRawText 验证超长原文被拒绝且不读图不落库。
func TestAddCandidateWithImagesRejectsOverlongRawText(t *testing.T) {
	// images 是记录调用次数的图片读取端口。
	images := pngVisionSource()
	// f 是接入该端口的夹具。
	f := newCandidateVisionFixture(t, &fakeCandidateParser{}, images, &fakeVisionCandidateParser{})
	// _, err 保存录入失败原因。
	_, err := f.service.AddCandidateWithImages(context.Background(), 1, strings.Repeat("文", maxCandidateRawTextRunes+1), []int64{1})
	// validationErr 是类型断言后的校验错误。
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("必须返回输入校验错误: %v", err)
	}
	if images.calls != 0 || f.repo.createCalls != 0 {
		t.Fatal("原文超长时不得读图也不得落库")
	}
}

// TestAddCandidateWithImagesRejectsMissingImage 验证图片不存在或不属于该用户时返回 ErrImageNotFound 且不落库。
func TestAddCandidateWithImagesRejectsMissingImage(t *testing.T) {
	// images 是默认拒绝的图片读取端口（未预设内容函数时返回 ErrImageNotFound）。
	images := &fakeVisionImageSource{}
	// visionParser 是多模态替身；图片读取失败时不应被调用。
	visionParser := &fakeVisionCandidateParser{parsed: parsedCandidateSample()}
	// f 是接入该端口的夹具。
	f := newCandidateVisionFixture(t, &fakeCandidateParser{}, images, visionParser)

	// _, err 保存录入失败原因。
	_, err := f.service.AddCandidateWithImages(context.Background(), 1, "一段原文", []int64{9})
	if !errors.Is(err, ErrImageNotFound) {
		t.Fatalf("图片不存在必须返回 ErrImageNotFound: %v", err)
	}
	if visionParser.calls != 0 {
		t.Fatal("图片读取失败时不得调用多模态端口")
	}
	if f.repo.createCalls != 0 {
		t.Fatal("图片读取失败时不得落库")
	}
}

// TestAddCandidateWithImagesRejectsUnwiredImageSource 验证未接入图片库时附图录入被明确拒绝而不是静默丢图。
func TestAddCandidateWithImagesRejectsUnwiredImageSource(t *testing.T) {
	// f 是未接入图片库的夹具（images 传 nil）。
	f := newCandidateVisionFixture(t, &fakeCandidateParser{}, nil, &fakeVisionCandidateParser{})
	// _, err 保存录入失败原因。
	_, err := f.service.AddCandidateWithImages(context.Background(), 1, "一段原文", []int64{1})
	if err == nil || !strings.Contains(err.Error(), "图片读取端口未初始化") {
		t.Fatalf("未接入图片库时必须明确拒绝: %v", err)
	}
	if f.repo.createCalls != 0 {
		t.Fatal("端口未初始化时不得落库")
	}
}

// TestAddCandidateWithImagesDegradesWithoutVisionParser 验证未配置视觉模型时降级为纯文本解析并标注降级原因。
func TestAddCandidateWithImagesDegradesWithoutVisionParser(t *testing.T) {
	// textParser 是返回样例解析结果的纯文本替身。
	textParser := &fakeCandidateParser{parsed: parsedCandidateSample()}
	// f 是接入图片库但未配置视觉模型的夹具。
	f := newCandidateVisionFixture(t, textParser, pngVisionSource(), nil)

	// created、err 保存录入结果与失败原因；视觉降级不构成录入错误。
	created, err := f.service.AddCandidateWithImages(context.Background(), 1, "一段原文", []int64{1})
	if err != nil {
		t.Fatalf("视觉降级不得让录入失败: %v", err)
	}
	if textParser.calls != 1 {
		t.Fatalf("视觉降级时必须回落到纯文本解析: calls=%d", textParser.calls)
	}
	if created.Candidate.Parsed.Category != "数码" {
		t.Fatalf("纯文本解析结果必须被保留: %+v", created.Candidate.Parsed)
	}
	if len(created.Candidate.Parsed.Notes) == 0 || !strings.HasPrefix(created.Candidate.Parsed.Notes[0], noteVisionDegradedPrefix) {
		t.Fatalf("必须在提示首位标注视觉降级原因: %+v", created.Candidate.Parsed.Notes)
	}
}

// TestAddCandidateWithImagesDegradesWhenVisionParserFails 验证多模态调用失败时降级为纯文本解析并标注失败原因。
func TestAddCandidateWithImagesDegradesWhenVisionParserFails(t *testing.T) {
	// visionParser 是预设失败的多模态替身。
	visionParser := &fakeVisionCandidateParser{err: errors.New("视觉模型调用失败")}
	// textParser 是返回样例解析结果的纯文本替身。
	textParser := &fakeCandidateParser{parsed: parsedCandidateSample()}
	// f 是接入图片库与多模态端口的夹具。
	f := newCandidateVisionFixture(t, textParser, pngVisionSource(), visionParser)

	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidateWithImages(context.Background(), 1, "一段原文", []int64{1})
	if err != nil {
		t.Fatalf("视觉失败不得让录入失败: %v", err)
	}
	if visionParser.calls != 1 {
		t.Fatalf("多模态端口最多调用一次，不重试: calls=%d", visionParser.calls)
	}
	if textParser.calls != 1 {
		t.Fatalf("视觉失败后必须回落到纯文本解析: calls=%d", textParser.calls)
	}
	if len(created.Candidate.Parsed.Notes) == 0 || !strings.HasPrefix(created.Candidate.Parsed.Notes[0], noteVisionDegradedPrefix) {
		t.Fatalf("必须在提示首位标注视觉失败原因: %+v", created.Candidate.Parsed.Notes)
	}
}

// TestAddCandidateWithImagesPureImageDegraded 验证纯图录入在视觉不可用时给出固定的需人工填写提示。
func TestAddCandidateWithImagesPureImageDegraded(t *testing.T) {
	// t.Run 以「未配置视觉模型」为子测试名。
	t.Run("未配置视觉模型", func(t *testing.T) {
		// f 是接入图片库但未配置视觉模型的夹具。
		f := newCandidateVisionFixture(t, &fakeCandidateParser{}, pngVisionSource(), nil)
		// created、err 保存录入结果与失败原因。
		created, err := f.service.AddCandidateWithImages(context.Background(), 1, "", []int64{1})
		if err != nil {
			t.Fatalf("纯图降级不得让录入失败: %v", err)
		}
		if len(created.Candidate.Parsed.Notes) != 1 || created.Candidate.Parsed.Notes[0] != notePureImageNoVision {
			t.Fatalf("纯图降级必须给出固定提示: %+v", created.Candidate.Parsed.Notes)
		}
	})
	// t.Run 以「视觉调用失败」为子测试名。
	t.Run("视觉调用失败", func(t *testing.T) {
		// visionParser 是预设失败的多模态替身。
		visionParser := &fakeVisionCandidateParser{err: errors.New("视觉模型调用失败")}
		// textParser 是纯文本替身；纯图路径下没有任何文本可解析，不应被调用。
		textParser := &fakeCandidateParser{}
		// f 是接入图片库与多模态端口的夹具。
		f := newCandidateVisionFixture(t, textParser, pngVisionSource(), visionParser)
		// created、err 保存录入结果与失败原因。
		created, err := f.service.AddCandidateWithImages(context.Background(), 1, "", []int64{1})
		if err != nil {
			t.Fatalf("纯图降级不得让录入失败: %v", err)
		}
		if textParser.calls != 0 {
			t.Fatal("纯图路径不得回落到纯文本解析：没有任何文本可读")
		}
		if len(created.Candidate.Parsed.Notes) != 1 || !strings.HasPrefix(created.Candidate.Parsed.Notes[0], noteVisionDegradedPrefix) {
			t.Fatalf("纯图失败必须标注降级原因: %+v", created.Candidate.Parsed.Notes)
		}
	})
}

// TestAddCandidateWithImagesTextOnlyPathKeepsBehavior 验证无附图时走纯文本路径，行为与 AddCandidate 一致。
func TestAddCandidateWithImagesTextOnlyPathKeepsBehavior(t *testing.T) {
	// textParser 是返回样例解析结果的纯文本替身。
	textParser := &fakeCandidateParser{parsed: parsedCandidateSample()}
	// visionParser 是多模态替身；无附图时不应被调用。
	visionParser := &fakeVisionCandidateParser{}
	// images 是图片读取端口；无附图时不应被调用。
	images := pngVisionSource()
	// f 是接入图片库与多模态端口的夹具。
	f := newCandidateVisionFixture(t, textParser, images, visionParser)

	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidateWithImages(context.Background(), 1, "  一段原文  ", nil)
	if err != nil {
		t.Fatalf("纯文本路径: %v", err)
	}
	if visionParser.calls != 0 || images.calls != 0 {
		t.Fatal("无附图时不得读图也不得调用多模态端口")
	}
	if textParser.calls != 1 || textParser.gotRawText != "一段原文" {
		t.Fatalf("纯文本端口必须收到去空白后的原文: calls=%d raw=%q", textParser.calls, textParser.gotRawText)
	}
	if created.DuplicateOf == nil {
		t.Fatal("纯文本路径同样必须返回非 nil 空切片")
	}
}

// TestAddCandidateWithImagesReportsDuplicates 验证附图录入回传重复候选主键。
func TestAddCandidateWithImagesReportsDuplicates(t *testing.T) {
	// rawText 是三条候选共用的原文。
	rawText := "https://example.test/item?id=1234567890 " + strings.Repeat("苹果手机十五代", 4)
	// visionParser 是返回样例解析结果的多模态替身。
	visionParser := &fakeVisionCandidateParser{parsed: parsedCandidateSample()}
	// f 是接入图片库与多模态端口的夹具。
	f := newCandidateVisionFixture(t, &fakeCandidateParser{}, pngVisionSource(), visionParser)
	// ctx 是测试上下文。
	ctx := context.Background()
	// existingID、createErr 保存既有候选主键与写入失败原因。
	existingID, createErr := f.repo.Create(ctx, Candidate{UserID: 1, RawText: rawText})
	if createErr != nil {
		t.Fatalf("写入既有候选: %v", createErr)
	}

	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidateWithImages(ctx, 1, rawText, []int64{1})
	if err != nil {
		t.Fatalf("AddCandidateWithImages: %v", err)
	}
	if len(created.DuplicateOf) != 1 || created.DuplicateOf[0] != existingID {
		t.Fatalf("必须回传既有重复候选主键: %+v", created.DuplicateOf)
	}
	if created.Candidate.ID == existingID {
		t.Fatal("新候选必须有独立主键")
	}
}

// TestAddCandidateWithImagesSwallowsDuplicateListError 验证重复比对失败不阻断录入，候选仍然落库。
func TestAddCandidateWithImagesSwallowsDuplicateListError(t *testing.T) {
	// visionParser 是返回样例解析结果的多模态替身。
	visionParser := &fakeVisionCandidateParser{parsed: parsedCandidateSample()}
	// f 是接入图片库与多模态端口的夹具。
	f := newCandidateVisionFixture(t, &fakeCandidateParser{}, pngVisionSource(), visionParser)
	// f.repo.listErr 模拟重复比对读列表失败；候选已经落库，比对失败不得让录入整体失败。
	f.repo.listErr = errDuplicateListFailed

	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidateWithImages(context.Background(), 1, "一段原文", []int64{1})
	if err != nil {
		t.Fatalf("重复比对失败不得让录入失败: %v", err)
	}
	if created.Candidate.ID == 0 {
		t.Fatal("候选必须已经落库")
	}
	if created.DuplicateOf == nil || len(created.DuplicateOf) != 0 {
		t.Fatalf("比对失败时必须回传非 nil 空切片: %+v", created.DuplicateOf)
	}
}

// TestAddCandidateWithImagesPropagatesPersistenceError 验证持久化失败如实上抛。
func TestAddCandidateWithImagesPropagatesPersistenceError(t *testing.T) {
	// visionParser 是多模态替身。
	visionParser := &fakeVisionCandidateParser{parsed: parsedCandidateSample()}
	// f 是接入图片库与多模态端口的夹具。
	f := newCandidateVisionFixture(t, &fakeCandidateParser{}, pngVisionSource(), visionParser)
	// f.repo.createErr 模拟原文落库失败。
	f.repo.createErr = errDuplicateListFailed

	// _, err 保存录入失败原因。
	_, err := f.service.AddCandidateWithImages(context.Background(), 1, "一段原文", []int64{1})
	if !errors.Is(err, errDuplicateListFailed) {
		t.Fatalf("原文落库失败必须如实上抛: %v", err)
	}
}

// TestAddCandidateWithImagesPersistsBeforeParsing 验证两条路径的写入顺序都是「先落库再解析」。
//
// 顺序是本批不可放宽的事实：原文是候选的唯一事实来源，解析降级或解析失败都不能反过来让原文进不了库。
// 附图路径仍然必须先读图后落库（图片不归属时不得写入任何数据），因此读图与解析是两个独立阶段。
// 落库失败时不得白耗一次模型调用：持久化已经失败，解析没有任何机会回写。
func TestAddCandidateWithImagesPersistsBeforeParsing(t *testing.T) {
	// t.Run 以「附图路径落库先于解析」为子测试名。
	t.Run("附图路径落库先于解析", func(t *testing.T) {
		// visionParser 是记录调用次数的多模态替身。
		visionParser := &fakeVisionCandidateParser{parsed: parsedCandidateSample()}
		// f 是接入图片库与多模态端口的夹具。
		f := newCandidateVisionFixture(t, &fakeCandidateParser{}, pngVisionSource(), visionParser)
		// f.repo.createErr 模拟原文落库失败；落库失败后不得再调用解析端口。
		f.repo.createErr = errDuplicateListFailed

		// _, err 保存录入失败原因。
		_, err := f.service.AddCandidateWithImages(context.Background(), 1, "一段原文", []int64{1})
		if !errors.Is(err, errDuplicateListFailed) {
			t.Fatalf("原文落库失败必须如实上抛: %v", err)
		}
		if visionParser.calls != 0 {
			t.Fatalf("落库失败后不得再调用多模态端口: calls=%d", visionParser.calls)
		}
	})
	// t.Run 以「纯文本路径落库先于解析」为子测试名。
	t.Run("纯文本路径落库先于解析", func(t *testing.T) {
		// textParser 是记录调用次数的纯文本替身。
		textParser := &fakeCandidateParser{parsed: parsedCandidateSample()}
		// f 是接入图片库与多模态端口的夹具；本用例不传图片。
		f := newCandidateVisionFixture(t, textParser, pngVisionSource(), nil)
		// f.repo.createErr 模拟原文落库失败；落库失败后不得再调用解析端口。
		f.repo.createErr = errDuplicateListFailed

		// _, err 保存录入失败原因。
		_, err := f.service.AddCandidateWithImages(context.Background(), 1, "一段原文", nil)
		if !errors.Is(err, errDuplicateListFailed) {
			t.Fatalf("原文落库失败必须如实上抛: %v", err)
		}
		if textParser.calls != 0 {
			t.Fatalf("落库失败后不得再调用纯文本端口: calls=%d", textParser.calls)
		}
	})
	// t.Run 以「解析降级后原文已落库」为子测试名。
	t.Run("解析降级后原文已落库", func(t *testing.T) {
		// visionParser 是预设失败的多模态替身。
		visionParser := &fakeVisionCandidateParser{err: errors.New("视觉模型调用失败")}
		// f 是接入图片库与多模态端口的夹具。
		f := newCandidateVisionFixture(t, &fakeCandidateParser{}, pngVisionSource(), visionParser)

		// created、err 保存录入结果与失败原因。
		created, err := f.service.AddCandidateWithImages(context.Background(), 1, "一段原文", []int64{1})
		if err != nil {
			t.Fatalf("解析降级不得让录入失败: %v", err)
		}
		if created.Candidate.ID == 0 || f.repo.createCalls != 1 {
			t.Fatalf("解析降级时原文必须已经落库: id=%d createCalls=%d", created.Candidate.ID, f.repo.createCalls)
		}
		if created.Candidate.RawText != "一段原文" {
			t.Fatalf("落库原文必须去除首尾空白后保留: %q", created.Candidate.RawText)
		}
	})
}

// TestAppendVisionDegradedNote 验证降级提示插入首位且总条数不超上限。
func TestAppendVisionDegradedNote(t *testing.T) {
	// t.Run 以「插入首位」为子测试名。
	t.Run("插入首位", func(t *testing.T) {
		// notes 是已有提示列表。
		notes := []string{"原有提示一", "原有提示二"}
		// merged 是插入降级说明后的提示列表。
		merged := appendVisionDegradedNote(notes, "未配置视觉模型")
		if len(merged) != 3 || !strings.HasPrefix(merged[0], noteVisionDegradedPrefix) {
			t.Fatalf("降级说明必须插入首位: %+v", merged)
		}
		if merged[1] != "原有提示一" || merged[2] != "原有提示二" {
			t.Fatalf("原有提示顺序必须保持: %+v", merged)
		}
	})
	// t.Run 以「已满时保留降级说明并截断末尾」为子测试名。
	t.Run("已满时保留降级说明并截断末尾", func(t *testing.T) {
		// notes 是已达条数上限的提示列表。
		notes := make([]string, maxCandidateNotes)
		// index 是当前填充的提示序号。
		for index := range notes {
			notes[index] = strings.Repeat("提", 3)
		}
		// merged 是插入降级说明后的提示列表。
		merged := appendVisionDegradedNote(notes, "未配置视觉模型")
		if len(merged) != maxCandidateNotes {
			t.Fatalf("总条数不得超上限: got %d want %d", len(merged), maxCandidateNotes)
		}
		if !strings.HasPrefix(merged[0], noteVisionDegradedPrefix) {
			t.Fatalf("降级说明必须保留在首位: %+v", merged[0])
		}
	})
	// t.Run 以「空列表」为子测试名。
	t.Run("空列表", func(t *testing.T) {
		// merged 是插入降级说明后的提示列表。
		merged := appendVisionDegradedNote(nil, "原因")
		if len(merged) != 1 || !strings.HasPrefix(merged[0], noteVisionDegradedPrefix) {
			t.Fatalf("空列表必须只含一条降级说明: %+v", merged)
		}
	})
}

// TestAppendVisionDegradedNoteClipsReason 验证降级原因被裁剪到单条提示长度上限。
func TestAppendVisionDegradedNoteClipsReason(t *testing.T) {
	// merged 是插入超长降级原因后的提示列表。
	merged := appendVisionDegradedNote(nil, strings.Repeat("因", maxCandidateNoteRunes*2))
	if len([]rune(merged[0])) != maxCandidateNoteRunes {
		t.Fatalf("降级说明必须裁剪到上限: got %d want %d", len([]rune(merged[0])), maxCandidateNoteRunes)
	}
}

// TestNormalizeParsedCandidateNotes 验证多模态提示收敛：丢弃空提示、裁剪单条并限制总条数。
func TestNormalizeParsedCandidateNotes(t *testing.T) {
	// notes 是含空提示与超长提示的模型提示列表。
	notes := make([]string, 0, maxCandidateNotes+5)
	notes = append(notes, "  ", "有效提示", strings.Repeat("长", maxCandidateNoteRunes+10))
	// index 是当前填充的提示序号。
	for index := 0; index < maxCandidateNotes+5; index++ {
		notes = append(notes, "填充提示")
	}
	// normalized 是收敛后的解析结果。
	normalized := normalizeParsedCandidateNotes(ParsedCandidate{Notes: notes})
	if len(normalized.Notes) != maxCandidateNotes {
		t.Fatalf("总条数必须被限制在上限内: got %d want %d", len(normalized.Notes), maxCandidateNotes)
	}
	if normalized.Notes[0] != "有效提示" {
		t.Fatalf("空提示必须被丢弃: %+v", normalized.Notes[0])
	}
	if len([]rune(normalized.Notes[1])) != maxCandidateNoteRunes {
		t.Fatalf("单条提示必须被裁剪到上限: got %d", len([]rune(normalized.Notes[1])))
	}
}

// TestNormalizeParsedCandidateNotesEmptyInput 验证空输入得到非 nil 空切片。
func TestNormalizeParsedCandidateNotesEmptyInput(t *testing.T) {
	// normalized 是收敛后的解析结果。
	normalized := normalizeParsedCandidateNotes(ParsedCandidate{})
	if normalized.Notes == nil || len(normalized.Notes) != 0 {
		t.Fatalf("空输入必须得到非 nil 空切片: %+v", normalized.Notes)
	}
}

// TestNormalizeOptionalCandidateRawText 验证允许为空的原文只做长度校验。
func TestNormalizeOptionalCandidateRawText(t *testing.T) {
	// cases 保存每个用例的输入与期望输出或期望错误。
	cases := []struct {
		// name 是用例名称。
		name string
		// input 是待校验的原文。
		input string
		// want 是期望的归一化结果；wantErr 为 true 时忽略。
		want string
		// wantErr 表示是否期望长度校验失败。
		wantErr bool
	}{
		{name: "空串合法", input: "", want: ""},
		{name: "纯空白归为空串", input: "  \n\t ", want: ""},
		{name: "去除首尾空白", input: "  一段原文  ", want: "一段原文"},
		{name: "恰好达到上限合法", input: strings.Repeat("文", maxCandidateRawTextRunes), want: strings.Repeat("文", maxCandidateRawTextRunes)},
		{name: "超长被拒绝", input: strings.Repeat("文", maxCandidateRawTextRunes+1), wantErr: true},
	}
	// testCase 是当前遍历到的用例。
	for _, testCase := range cases {
		// t.Run 以用例名称为子测试名。
		t.Run(testCase.name, func(t *testing.T) {
			// got、err 保存归一化结果与失败原因。
			got, err := normalizeOptionalCandidateRawText(testCase.input)
			if testCase.wantErr {
				// validationErr 是类型断言后的校验错误。
				var validationErr *ValidationError
				if !errors.As(err, &validationErr) {
					t.Fatalf("必须返回输入校验错误: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("不应报错: %v", err)
			}
			if got != testCase.want {
				t.Fatalf("归一化结果不符: got %q want %q", got, testCase.want)
			}
		})
	}
}
