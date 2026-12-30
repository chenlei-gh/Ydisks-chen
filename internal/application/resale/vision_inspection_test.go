package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeInspectionVisionParser 是内存版验货视觉预填端口，记录每次调用的用户与图片数量。
type fakeInspectionVisionParser struct {
	// calls 记录 PrefillInspection 被调用的次数。
	calls int
	// gotUserID 是最近一次调用收到的用户主键。
	gotUserID int64
	// gotImages 是最近一次调用收到的图片列表副本。
	gotImages []VisionImage
	// result 是成功时返回的预填建议。
	result InspectionVisionPrefill
	// err 是调用时要返回的失败原因。
	err error
}

// PrefillInspection 记录调用参数并返回预设结果或失败原因。
func (f *fakeInspectionVisionParser) PrefillInspection(_ context.Context, userID int64, images []VisionImage) (InspectionVisionPrefill, error) {
	f.calls++
	f.gotUserID = userID
	f.gotImages = append([]VisionImage(nil), images...)
	if f.err != nil {
		return InspectionVisionPrefill{}, f.err
	}
	return f.result, nil
}

// validVisionPNGData 是测试用的小体积 PNG 字节，只用于满足非空与 MIME 校验。
var validVisionPNGData = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}

// newTestInspectionVisionService 构造注入了测试采购单与图片源的验货视觉预填服务。
// parser 是调用方预设的视觉端口替身；返回的服务与采购单仓储供断言使用。
func newTestInspectionVisionService(t *testing.T, userID int64, parser *fakeInspectionVisionParser) (*InspectionVisionService, *fakePurchaseRepository) {
	t.Helper()
	// purchases 是含有一条归属该用户的采购单的内存仓储。
	purchases := newFakePurchaseRepository()
	purchases.purchases[11] = Purchase{ID: 11, UserID: userID, Title: "二手相机"}
	// images 是按图片主键返回固定 PNG 内容的图片源。
	images := &fakeVisionImageSource{content: func(int64, int64) (VisionImage, error) {
		return VisionImage{ContentType: visionImageMimePNG, Data: validVisionPNGData}, nil
	}}
	// service、err 保存构造结果与失败原因。
	service, err := NewInspectionVisionService(purchases, images, parser)
	if err != nil {
		t.Fatalf("NewInspectionVisionService: %v", err)
	}
	return service, purchases
}

// TestNewInspectionVisionServiceRejectsNilPort 验证任一必需端口缺失时构造失败。
func TestNewInspectionVisionServiceRejectsNilPort(t *testing.T) {
	// purchases 是内存版采购单仓储。
	purchases := newFakePurchaseRepository()
	// images 是空的图片源替身。
	images := &fakeVisionImageSource{}
	// parser 是空的视觉端口替身。
	parser := &fakeInspectionVisionParser{}
	// cases 是「名称、缺失端口组合」。
	cases := []struct {
		// name 是子测试名称。
		name string
		// purchases、images、parser 是传入构造器的三个端口。
		purchases PurchaseRepository
		images    VisionImageSource
		parser    InspectionVisionParser
	}{
		{name: "缺少采购单仓储", purchases: nil, images: images, parser: parser},
		{name: "缺少图片源", purchases: purchases, images: nil, parser: parser},
		{name: "缺少视觉端口", purchases: purchases, images: images, parser: nil},
	}
	// testCase 是当前遍历的缺失端口用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// service、err 保存构造结果与失败原因。
			service, err := NewInspectionVisionService(testCase.purchases, testCase.images, testCase.parser)
			if err == nil || service != nil || err.Error() != "验货视觉预填依赖端口不能为空" {
				t.Fatalf("期望端口缺失拒绝，got service=%v err=%v", service, err)
			}
		})
	}
}

// TestPrefillInspectionRejectsUninitializedService 验证零值与空指针接收者都在入口拒绝。
func TestPrefillInspectionRejectsUninitializedService(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// zeroService 是未装配任何端口的零值服务。
	zeroService := &InspectionVisionService{}
	// okService 是仅用于取得方法集的非空服务，再通过 nil 变量调用。
	okService, _ := newTestInspectionVisionService(t, 1, &fakeInspectionVisionParser{})
	// nilService 是空指针接收者。
	var nilService *InspectionVisionService
	// cases 是「名称、接收者」。
	cases := []struct {
		// name 是子测试名称。
		name string
		// receiver 是待调用的服务接收者。
		receiver *InspectionVisionService
	}{
		{name: "零值服务", receiver: zeroService},
		{name: "空指针接收者", receiver: nilService},
	}
	// testCase 是当前遍历的未初始化用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// _, err 保存调用失败原因。
			_, err := testCase.receiver.PrefillInspection(ctx, 1, 11, []int64{1})
			if err == nil || err.Error() != "验货视觉预填服务未初始化" {
				t.Fatalf("未初始化必须拒绝，got err=%v", err)
			}
		})
	}
	// _, okErr 确认非空接收者的基础方法集正常：图片主键为空将触发参数校验而不是未初始化。
	_, okErr := okService.PrefillInspection(ctx, 1, 11, nil)
	assertVisionValidationError(t, okErr, "验货图片至少提供一张图片")
}

// TestPrefillInspectionChecksPurchaseOwnershipBeforeImages 验证采购单不存在或不属于该用户时先失败且不读取图片。
func TestPrefillInspectionChecksPurchaseOwnershipBeforeImages(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// parser 是记录调用的视觉端口替身。
	parser := &fakeInspectionVisionParser{}
	// service、purchases 保存服务与采购单仓储。
	service, purchases := newTestInspectionVisionService(t, 7, parser)
	// images 是计数用图片源替身，必须保持零调用。
	images := service.images.(*fakeVisionImageSource)

	// _, notOwnedErr 保存采购单属于其他用户时的失败原因。
	_, notOwnedErr := service.PrefillInspection(ctx, 8, 11, []int64{1})
	if !errors.Is(notOwnedErr, ErrPurchaseNotFound) {
		t.Fatalf("跨用户采购单必须返回不存在哨兵，got err=%v", notOwnedErr)
	}
	// _, missingErr 保存采购单不存在时的失败原因。
	_, missingErr := service.PrefillInspection(ctx, 7, 404, nil)
	if !errors.Is(missingErr, ErrPurchaseNotFound) {
		t.Fatalf("采购单不存在必须返回不存在哨兵，got err=%v", missingErr)
	}
	if images.calls != 0 || parser.calls != 0 {
		t.Fatalf("归属失败不得读取图片或调用模型: images=%d parser=%d", images.calls, parser.calls)
	}

	// _, emptyIDsErr 保存采购单存在但图片为空时的失败原因。
	_, emptyIDsErr := service.PrefillInspection(ctx, 7, 11, nil)
	assertVisionValidationError(t, emptyIDsErr, "验货图片至少提供一张图片")
	if parser.calls != 0 {
		t.Fatalf("空图片列表不得调用模型: parser=%d", parser.calls)
	}
	if len(purchases.purchases) != 1 || purchases.updateCalls != 0 || purchases.createCalls != 0 {
		t.Fatalf("预填不得改动采购单: update=%d create=%d", purchases.updateCalls, purchases.createCalls)
	}
}

// TestPrefillInspectionNormalizesAndForcesSuggestion 验证字段裁剪、置信收敛、断言提示丢弃与强制建议标记。
func TestPrefillInspectionNormalizesAndForcesSuggestion(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// longSerial 是超过序列号上限的模型返回值。
	longSerial := strings.Repeat("S", maxVisionSerialNoRunes+5)
	// longAppearance 是超过外观上限的模型返回值。
	longAppearance := strings.Repeat("外", maxVisionAppearanceRunes+5)
	// parser 是返回含断言提示与非规范置信标记的视觉端口替身。
	parser := &fakeInspectionVisionParser{result: InspectionVisionPrefill{
		Appearance:          "  " + longAppearance + "  ",
		SuspectedDefects:    "  边框轻微划痕  ",
		Accessories:         "  数据线  ",
		SerialNo:            "  " + longSerial + "  ",
		Confidence:          map[string]string{"appearance": "HIGH", "serialNo": "weird", "": "low"},
		Notes:               []string{"正品保证", " 待人工核对序列号 "},
		IsPrefillSuggestion: false,
	}}
	// service 是注入了该视觉端口的服务。
	service, _ := newTestInspectionVisionService(t, 7, parser)
	// prefill、err 保存归一化后的预填建议与失败原因。
	prefill, err := service.PrefillInspection(ctx, 7, 11, []int64{3, 3, 5})
	if err != nil {
		t.Fatalf("PrefillInspection: %v", err)
	}
	if !prefill.IsPrefillSuggestion {
		t.Fatalf("必须强制标记为预填建议")
	}
	if len([]rune(prefill.SerialNo)) != maxVisionSerialNoRunes || prefill.SerialNo != strings.Repeat("S", maxVisionSerialNoRunes) {
		t.Fatalf("序列号必须裁剪到 %d 字符: runes=%d", maxVisionSerialNoRunes, len([]rune(prefill.SerialNo)))
	}
	if len([]rune(prefill.Appearance)) != maxVisionAppearanceRunes || prefill.SuspectedDefects != "边框轻微划痕" || prefill.Accessories != "数据线" {
		t.Fatalf("外观必须裁剪且其余字段去空白: appearanceRunes=%d defects=%q accessories=%q", len([]rune(prefill.Appearance)), prefill.SuspectedDefects, prefill.Accessories)
	}
	if prefill.Confidence["appearance"] != visionConfidenceHigh || prefill.Confidence["serialNo"] != visionConfidenceLow || len(prefill.Confidence) != 2 {
		t.Fatalf("置信标记收敛不符: %+v", prefill.Confidence)
	}
	// wantNotes 是期望的提示序列：保留有效提示、追加中性断言提示与服务层确认提示。
	wantNotes := []string{"待人工核对序列号", "模型提示含主观判断，已忽略，待人工核对", visionPrefillConfirmationNote}
	if len(prefill.Notes) != len(wantNotes) {
		t.Fatalf("提示条数不符: got %+v want %+v", prefill.Notes, wantNotes)
	}
	// index、wantNote 是遍历期望提示时的当前下标与期望文本。
	for index, wantNote := range wantNotes {
		if prefill.Notes[index] != wantNote {
			t.Fatalf("第 %d 条提示不符: got %q want %q", index, prefill.Notes[index], wantNote)
		}
	}
	if parser.calls != 1 || parser.gotUserID != 7 || len(parser.gotImages) != 2 {
		t.Fatalf("模型调用参数不符: calls=%d user=%d images=%d", parser.calls, parser.gotUserID, len(parser.gotImages))
	}
	if parser.gotImages[0].ContentType != visionImageMimePNG || string(parser.gotImages[1].Data) != string(validVisionPNGData) {
		t.Fatalf("传给模型的图片必须已校验且保序")
	}
}

// TestPrefillInspectionSkipsConfirmationNoteWhenNotesFull 验证模型返回恰好 20 条有效提示时确认提示不再追加。
func TestPrefillInspectionSkipsConfirmationNoteWhenNotesFull(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// fullNotes 是恰好 20 条不含断言的模型提示。
	fullNotes := make([]string, 0, maxVisionNotes)
	// index 是填充提示列表时的当前下标。
	for index := 0; index < maxVisionNotes; index++ {
		fullNotes = append(fullNotes, "待核对项")
	}
	// parser 是返回满额提示的视觉端口替身。
	parser := &fakeInspectionVisionParser{result: InspectionVisionPrefill{Notes: fullNotes, IsPrefillSuggestion: true}}
	// service 是注入了该视觉端口的服务。
	service, _ := newTestInspectionVisionService(t, 7, parser)
	// prefill、err 保存归一化结果与失败原因。
	prefill, err := service.PrefillInspection(ctx, 7, 11, []int64{1})
	if err != nil {
		t.Fatalf("PrefillInspection: %v", err)
	}
	if len(prefill.Notes) != maxVisionNotes || prefill.Notes[maxVisionNotes-1] != "待核对项" {
		t.Fatalf("满额后不得追加确认提示: len=%d last=%q", len(prefill.Notes), prefill.Notes[maxVisionNotes-1])
	}
	if !prefill.IsPrefillSuggestion {
		t.Fatalf("必须强制标记为预填建议")
	}
}

// TestPrefillInspectionPropagatesImageAndParserFailures 验证图片读取失败与模型失败原样透传。
func TestPrefillInspectionPropagatesImageAndParserFailures(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// imageFailure 是图片源返回的失败原因。
	imageFailure := errors.New("图片存储不可用")
	// purchases 是含归属采购单的内存仓储。
	purchases := newFakePurchaseRepository()
	purchases.purchases[11] = Purchase{ID: 11, UserID: 7}
	// images 是始终返回该故障的图片源。
	images := &fakeVisionImageSource{content: func(int64, int64) (VisionImage, error) {
		return VisionImage{}, imageFailure
	}}
	// parser 是不应被调用的视觉端口替身。
	parser := &fakeInspectionVisionParser{}
	// service、serviceErr 保存构造结果与失败原因。
	service, serviceErr := NewInspectionVisionService(purchases, images, parser)
	if serviceErr != nil {
		t.Fatalf("NewInspectionVisionService: %v", serviceErr)
	}
	// _, imageErr 保存预填读取图片时的失败原因。
	_, imageErr := service.PrefillInspection(ctx, 7, 11, []int64{1})
	if !errors.Is(imageErr, imageFailure) {
		t.Fatalf("图片读取失败必须原样透传，got err=%v", imageErr)
	}
	if parser.calls != 0 {
		t.Fatalf("图片失败不得调用模型: parser=%d", parser.calls)
	}

	// parserFailure 是视觉端口返回的失败原因。
	parserFailure := errors.New("模型调用失败")
	// workingImages 是始终返回合法 PNG 的图片源。
	workingImages := &fakeVisionImageSource{content: func(int64, int64) (VisionImage, error) {
		return VisionImage{ContentType: visionImageMimePNG, Data: validVisionPNGData}, nil
	}}
	// failingParser 是始终返回该故障的视觉端口替身。
	failingParser := &fakeInspectionVisionParser{err: parserFailure}
	// secondService、secondErr 保存构造结果与失败原因。
	secondService, secondErr := NewInspectionVisionService(purchases, workingImages, failingParser)
	if secondErr != nil {
		t.Fatalf("NewInspectionVisionService: %v", secondErr)
	}
	// _, parseErr 保存预填调用模型时的失败原因。
	_, parseErr := secondService.PrefillInspection(ctx, 7, 11, []int64{1})
	if !errors.Is(parseErr, parserFailure) {
		t.Fatalf("模型失败必须原样透传，got err=%v", parseErr)
	}
}

// TestNormalizeInspectionVisionPrefillUsesLocalConfidenceForDefaults 验证原始建议未带置信映射时返回非空空映射。
func TestNormalizeInspectionVisionPrefillUsesLocalConfidenceForDefaults(t *testing.T) {
	// normalized 是空建议的归一化结果。
	normalized := normalizeInspectionVisionPrefill(InspectionVisionPrefill{})
	if normalized.Confidence == nil || len(normalized.Confidence) != 0 {
		t.Fatalf("空置信映射必须归一为非 nil 空 map: %+v", normalized.Confidence)
	}
	if len(normalized.Notes) != 1 || normalized.Notes[0] != visionPrefillConfirmationNote {
		t.Fatalf("即使模型没有提示也必须追加确认提示: %+v", normalized.Notes)
	}
	if !normalized.IsPrefillSuggestion {
		t.Fatalf("必须强制标记为预填建议")
	}
}
