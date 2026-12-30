package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeShippingLabelOCRParser 是内存版面单 OCR 端口，记录每次调用的用户与图片数量。
type fakeShippingLabelOCRParser struct {
	// calls 记录 RecognizeShippingLabel 被调用的次数。
	calls int
	// gotUserID 是最近一次调用收到的用户主键。
	gotUserID int64
	// gotImages 是最近一次调用收到的图片列表副本。
	gotImages []VisionImage
	// result 是成功时返回的识别建议。
	result ShippingLabelOCR
	// err 是调用时要返回的失败原因。
	err error
}

// RecognizeShippingLabel 记录调用参数并返回预设结果或失败原因。
func (f *fakeShippingLabelOCRParser) RecognizeShippingLabel(_ context.Context, userID int64, images []VisionImage) (ShippingLabelOCR, error) {
	f.calls++
	f.gotUserID = userID
	f.gotImages = append([]VisionImage(nil), images...)
	if f.err != nil {
		return ShippingLabelOCR{}, f.err
	}
	return f.result, nil
}

// newTestShippingLabelOCRService 构造注入预设图片源的快递面单 OCR 服务。
// parser 是调用方预设的 OCR 端口替身；返回服务与图片源替身供断言使用。
func newTestShippingLabelOCRService(t *testing.T, parser *fakeShippingLabelOCRParser) (*ShippingLabelOCRService, *fakeVisionImageSource) {
	t.Helper()
	// images 是按图片主键返回固定 PNG 内容的图片源。
	images := &fakeVisionImageSource{content: func(int64, int64) (VisionImage, error) {
		return VisionImage{ContentType: visionImageMimePNG, Data: validVisionPNGData}, nil
	}}
	// service、err 保存构造结果与失败原因。
	service, err := NewShippingLabelOCRService(images, parser)
	if err != nil {
		t.Fatalf("NewShippingLabelOCRService: %v", err)
	}
	return service, images
}

// TestNewShippingLabelOCRServiceRejectsNilPort 验证任一必需端口缺失时构造失败。
func TestNewShippingLabelOCRServiceRejectsNilPort(t *testing.T) {
	// images 是空的图片源替身。
	images := &fakeVisionImageSource{}
	// parser 是空的 OCR 端口替身。
	parser := &fakeShippingLabelOCRParser{}
	// cases 是「名称、图片源、OCR 端口」。
	cases := []struct {
		// name 是子测试名称。
		name string
		// images、parser 是传入构造器的两个端口。
		images VisionImageSource
		parser ShippingLabelOCRParser
	}{
		{name: "缺少图片源", images: nil, parser: parser},
		{name: "缺少 OCR 端口", images: images, parser: nil},
	}
	// testCase 是当前遍历的缺失端口用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// service、err 保存构造结果与失败原因。
			service, err := NewShippingLabelOCRService(testCase.images, testCase.parser)
			if err == nil || service != nil || err.Error() != "面单 OCR 依赖端口不能为空" {
				t.Fatalf("期望端口缺失拒绝，got service=%v err=%v", service, err)
			}
		})
	}
}

// TestRecognizeShippingLabelRejectsUninitializedService 验证零值与空指针接收者都在入口拒绝。
func TestRecognizeShippingLabelRejectsUninitializedService(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// zeroService 是未装配任何端口的零值服务。
	zeroService := &ShippingLabelOCRService{}
	// nilService 是空指针接收者。
	var nilService *ShippingLabelOCRService
	// cases 是「名称、接收者」。
	cases := []struct {
		// name 是子测试名称。
		name string
		// receiver 是待调用的服务接收者。
		receiver *ShippingLabelOCRService
	}{
		{name: "零值服务", receiver: zeroService},
		{name: "空指针接收者", receiver: nilService},
	}
	// testCase 是当前遍历的未初始化用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// _, err 保存调用失败原因。
			_, err := testCase.receiver.RecognizeShippingLabel(ctx, 1, []int64{1})
			if err == nil || err.Error() != "面单 OCR 服务未初始化" {
				t.Fatalf("未初始化必须拒绝，got err=%v", err)
			}
		})
	}
}

// TestRecognizeShippingLabelRejectsEmptyImagesBeforeReading 验证空图片列表在读取图片和调用模型之前被拒绝。
func TestRecognizeShippingLabelRejectsEmptyImagesBeforeReading(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// parser 是记录调用的 OCR 端口替身。
	parser := &fakeShippingLabelOCRParser{}
	// service、images 保存服务与图片源替身。
	service, images := newTestShippingLabelOCRService(t, parser)
	// _, emptyErr 保存空图片列表的失败原因。
	_, emptyErr := service.RecognizeShippingLabel(ctx, 9, nil)
	assertVisionValidationError(t, emptyErr, "面单图片至少提供一张图片")
	if images.calls != 0 || parser.calls != 0 {
		t.Fatalf("空图片列表不得读取图片或调用模型: images=%d parser=%d", images.calls, parser.calls)
	}
	// overLimitIDs 是超过数量上限一个元素的图片主键列表。
	overLimitIDs := make([]int64, 0, maxInspectionImages+1)
	// index 是填充主键列表时的当前下标。
	for index := 0; index <= maxInspectionImages; index++ {
		overLimitIDs = append(overLimitIDs, int64(index+1))
	}
	// _, overLimitErr 保存超过 20 张图片的失败原因。
	_, overLimitErr := service.RecognizeShippingLabel(ctx, 9, overLimitIDs)
	assertVisionValidationError(t, overLimitErr, "面单图片不超过 20 张")
	if images.calls != 0 || parser.calls != 0 {
		t.Fatalf("超限图片列表不得读取图片或调用模型: images=%d parser=%d", images.calls, parser.calls)
	}
}

// TestRecognizeShippingLabelNormalizesAndForcesSuggestion 验证单号与承运商裁剪、置信收敛、断言提示丢弃与强制建议标记。
func TestRecognizeShippingLabelNormalizesAndForcesSuggestion(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// longTrackingNo 是超过单号上限的模型返回值。
	longTrackingNo := strings.Repeat("T", maxVisionTrackingNoRunes+6)
	// longCarrier 是超过承运商上限的模型返回值。
	longCarrier := strings.Repeat("承", maxVisionCarrierRunes+6)
	// parser 是返回超长字段、非规范置信与断言提示的 OCR 端口替身。
	parser := &fakeShippingLabelOCRParser{result: ShippingLabelOCR{
		TrackingNo:   "  " + longTrackingNo + "  ",
		Carrier:      "  " + longCarrier + "  ",
		Confidence:   map[string]string{"trackingNo": "HIGH", "carrier": "weird", "": "low"},
		Notes:        []string{"正品", " 请核对 "},
		IsSuggestion: false,
	}}
	// service 是注入了该 OCR 端口的服务。
	service, _ := newTestShippingLabelOCRService(t, parser)
	// result、err 保存归一化后的识别建议与失败原因。
	result, err := service.RecognizeShippingLabel(ctx, 9, []int64{4, 4, 6})
	if err != nil {
		t.Fatalf("RecognizeShippingLabel: %v", err)
	}
	if !result.IsSuggestion {
		t.Fatalf("必须强制标记为表单建议")
	}
	if len([]rune(result.TrackingNo)) != maxVisionTrackingNoRunes || result.TrackingNo != strings.Repeat("T", maxVisionTrackingNoRunes) {
		t.Fatalf("单号必须裁剪到 %d 字符: runes=%d", maxVisionTrackingNoRunes, len([]rune(result.TrackingNo)))
	}
	if len([]rune(result.Carrier)) != maxVisionCarrierRunes || result.Carrier != strings.Repeat("承", maxVisionCarrierRunes) {
		t.Fatalf("承运商必须裁剪到 %d 字符: runes=%d", maxVisionCarrierRunes, len([]rune(result.Carrier)))
	}
	if result.Confidence["trackingNo"] != visionConfidenceHigh || result.Confidence["carrier"] != visionConfidenceLow || len(result.Confidence) != 2 {
		t.Fatalf("置信标记收敛不符: %+v", result.Confidence)
	}
	// wantNotes 是期望的提示序列：保留有效提示、追加中性断言提示与服务层核对提示。
	wantNotes := []string{"请核对", "模型提示含主观判断，已忽略，待人工核对", ocrConfirmationNote}
	if len(result.Notes) != len(wantNotes) {
		t.Fatalf("提示条数不符: got %+v want %+v", result.Notes, wantNotes)
	}
	// index、wantNote 是遍历期望提示时的当前下标与期望文本。
	for index, wantNote := range wantNotes {
		if result.Notes[index] != wantNote {
			t.Fatalf("第 %d 条提示不符: got %q want %q", index, result.Notes[index], wantNote)
		}
	}
	if parser.calls != 1 || parser.gotUserID != 9 || len(parser.gotImages) != 2 {
		t.Fatalf("模型调用参数不符: calls=%d user=%d images=%d", parser.calls, parser.gotUserID, len(parser.gotImages))
	}
}

// TestRecognizeShippingLabelPropagatesImageAndParserFailures 验证图片读取失败与模型失败原样透传。
func TestRecognizeShippingLabelPropagatesImageAndParserFailures(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// imageFailure 是图片源返回的失败原因。
	imageFailure := errors.New("图片库读取失败")
	// failingImages 是始终返回该故障的图片源。
	failingImages := &fakeVisionImageSource{content: func(int64, int64) (VisionImage, error) {
		return VisionImage{}, imageFailure
	}}
	// parser 是不应被调用的 OCR 端口替身。
	parser := &fakeShippingLabelOCRParser{}
	// service、serviceErr 保存构造结果与失败原因。
	service, serviceErr := NewShippingLabelOCRService(failingImages, parser)
	if serviceErr != nil {
		t.Fatalf("NewShippingLabelOCRService: %v", serviceErr)
	}
	// _, imageErr 保存图片读取失败原因。
	_, imageErr := service.RecognizeShippingLabel(ctx, 9, []int64{1})
	if !errors.Is(imageErr, imageFailure) {
		t.Fatalf("图片失败必须原样透传，got err=%v", imageErr)
	}
	if parser.calls != 0 {
		t.Fatalf("图片失败不得调用模型: parser=%d", parser.calls)
	}

	// workingImages 是始终返回合法 PNG 的图片源。
	workingImages := &fakeVisionImageSource{content: func(int64, int64) (VisionImage, error) {
		return VisionImage{ContentType: visionImageMimeJPEG, Data: validVisionPNGData}, nil
	}}
	// parserFailure 是 OCR 端口返回的失败原因。
	parserFailure := errors.New("面单识别上游失败")
	// failingParser 是始终返回该故障的 OCR 端口替身。
	failingParser := &fakeShippingLabelOCRParser{err: parserFailure}
	// secondService、secondErr 保存构造结果与失败原因。
	secondService, secondErr := NewShippingLabelOCRService(workingImages, failingParser)
	if secondErr != nil {
		t.Fatalf("NewShippingLabelOCRService: %v", secondErr)
	}
	// _, parseErr 保存模型调用失败原因。
	_, parseErr := secondService.RecognizeShippingLabel(ctx, 9, []int64{1})
	if !errors.Is(parseErr, parserFailure) {
		t.Fatalf("模型失败必须原样透传，got err=%v", parseErr)
	}
}

// TestNormalizeShippingLabelOCRDefaultsAndFullNotes 验证空建议的默认提示与满额提示不再追加核对提示。
func TestNormalizeShippingLabelOCRDefaultsAndFullNotes(t *testing.T) {
	// emptyNormalized 是空建议的归一化结果。
	emptyNormalized := normalizeShippingLabelOCR(ShippingLabelOCR{})
	if emptyNormalized.Confidence == nil || len(emptyNormalized.Confidence) != 0 {
		t.Fatalf("空置信映射必须归一为非 nil 空 map: %+v", emptyNormalized.Confidence)
	}
	if len(emptyNormalized.Notes) != 1 || emptyNormalized.Notes[0] != ocrConfirmationNote || !emptyNormalized.IsSuggestion {
		t.Fatalf("即使模型没有提示也必须追加核对提示并标记建议: %+v", emptyNormalized)
	}

	// fullNotes 是恰好 20 条模型提示的输入。
	fullNotes := make([]string, 0, maxVisionNotes)
	// index 是填充提示列表时的当前下标。
	for index := 0; index < maxVisionNotes; index++ {
		fullNotes = append(fullNotes, "待核对项")
	}
	// fullNormalized 是满额提示的归一化结果。
	fullNormalized := normalizeShippingLabelOCR(ShippingLabelOCR{Notes: fullNotes})
	if len(fullNormalized.Notes) != maxVisionNotes || fullNormalized.Notes[maxVisionNotes-1] != "待核对项" {
		t.Fatalf("满额后不得追加核对提示: len=%d last=%q", len(fullNormalized.Notes), fullNormalized.Notes[maxVisionNotes-1])
	}
}
