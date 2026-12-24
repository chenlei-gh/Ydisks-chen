package adapter

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	itemapp "xianyu-go/internal/application/items"
	libraryapp "xianyu-go/internal/application/library"
	resaleapp "xianyu-go/internal/application/resale"
)

// fakeResaleDraftImageSource 是内存版图片字节读取端口，用于在不触碰图片库的情况下驱动发布适配器。
// content 按图片主键返回元数据与字节，测试借此注入读取失败、空字节与正常图片三种情形。
type fakeResaleDraftImageSource struct {
	// mu 保护全部字段；发布适配器与测试主协程可能并发访问。
	mu sync.Mutex
	// calls 记录 ImageContent 被调用的总次数。
	calls int
	// gotUserIDs 按调用顺序保存收到的用户主键，用于验证按发起用户做归属校验。
	gotUserIDs []int64
	// gotImageIDs 按调用顺序保存收到的图片主键，用于验证逐张读取且顺序与入参一致。
	gotImageIDs []int64
	// content 按图片主键返回元数据与字节；返回错误即表示该图片读取失败。
	content func(id int64) (libraryapp.Image, []byte, error)
}

// ImageContent 按主键返回预设的图片元数据与字节，并记录收到的用户与主键。
func (f *fakeResaleDraftImageSource) ImageContent(_ context.Context, userID, id int64) (libraryapp.Image, []byte, error) {
	f.mu.Lock()
	f.calls++
	f.gotUserIDs = append(f.gotUserIDs, userID)
	f.gotImageIDs = append(f.gotImageIDs, id)
	f.mu.Unlock()
	return f.content(id)
}

// callCount 返回图片端口被调用的次数。
func (f *fakeResaleDraftImageSource) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// fakeResaleDraftPublishService 是内存版单品发布端口，用于在不触碰平台的情况下驱动发布适配器。
// 它只记录收到的发布入参并返回预设结果，因此测试可以断言适配器没有另建第二条发布路径。
type fakeResaleDraftPublishService struct {
	// mu 保护全部字段；发布适配器与测试主协程可能并发访问。
	mu sync.Mutex
	// calls 记录 PublishSingle 被调用的次数。
	calls int
	// inputs 按调用顺序保存收到的发布入参。
	inputs []itemapp.PublishInput
	// outcome 是预设的发布结果。
	outcome itemapp.PublishOutcome
	// err 非空时 PublishSingle 返回该错误，模拟远端失败或结果不确定。
	err error
}

// PublishSingle 记录收到的发布入参并返回预设结果与错误。
func (f *fakeResaleDraftPublishService) PublishSingle(_ context.Context, input itemapp.PublishInput) (itemapp.PublishOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.inputs = append(f.inputs, input)
	return f.outcome, f.err
}

// callCount 返回发布端口被调用的次数，用于断言前置校验失败时完全没有触碰平台。
func (f *fakeResaleDraftPublishService) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// lastInput 返回最近一次收到的发布入参；没有调用时返回零值入参。
func (f *fakeResaleDraftPublishService) lastInput() itemapp.PublishInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.inputs) == 0 {
		return itemapp.PublishInput{}
	}
	return f.inputs[len(f.inputs)-1]
}

// adapterSampleDraftPublishInput 返回一条字段齐全的草稿发布入参。
// 发货地八字段与类目三字段都由应用层强制齐全，这里给出合法样例以便专注验证适配器的翻译行为。
func adapterSampleDraftPublishInput() resaleapp.DraftPublishInput {
	return resaleapp.DraftPublishInput{
		UserID: 42, CookieID: "acc1", DraftID: 7,
		Title: "二手显示器 24 寸", Description: "自用一年，屏幕无划痕，附原装线。",
		PriceCents: 18000, OriginalPriceCents: 25000, Quantity: 1,
		PostageMode: "free", PostageCents: 0,
		Location: resaleapp.DraftLocation{
			Area: "余杭区", City: "杭州市", DivisionID: "330110",
			Longitude: 120.0087, Latitude: 30.2741,
			POIID: "B000A7BM4H", POIName: "未来科技城", Province: "浙江省",
		},
		CatID: "cat-1", CatName: "电脑整机", ChannelCatID: "ch-1", TBCatID: "tb-1",
		ImageIDs: []int64{5, 6},
	}
}

// newFakeResaleDraftImageSource 构造一个对任意主键都返回固定图片的内存图片端口。
// data 是返回的图片字节；为 nil 时表示返回空字节，用于验证「空字节必须整体失败」。
func newFakeResaleDraftImageSource(data []byte) *fakeResaleDraftImageSource {
	return &fakeResaleDraftImageSource{
		content: func(id int64) (libraryapp.Image, []byte, error) {
			return libraryapp.Image{ID: id, Filename: "shot.jpg", ContentType: "image/jpeg"}, data, nil
		},
	}
}

// adapterSamplePublishOutcome 返回一个平台已确认商品标识的发布结果。
func adapterSamplePublishOutcome() itemapp.PublishOutcome {
	return itemapp.PublishOutcome{Result: &itemapp.PublishResult{ItemID: "item-9", ItemURL: "https://example.test/item/9"}}
}

// TestNewResaleDraftPublisherRejectsMissingPorts 验证任一端口缺失时构造失败，避免半构造的发布器在上架链路上产生无法回滚的中间态。
func TestNewResaleDraftPublisherRejectsMissingPorts(t *testing.T) {
	// images、publisher 是两个可用的内存端口。
	images, publisher := newFakeResaleDraftImageSource([]byte("img")), &fakeResaleDraftPublishService{}
	// cases 是「名称、图片端口、发布端口」组合，覆盖三种缺失情形。
	cases := []struct {
		// name 是子测试名称。
		name string
		// images 是待注入的图片端口。
		images resaleDraftImageSource
		// publisher 是待注入的发布端口。
		publisher resaleDraftPublishService
	}{
		{name: "两个端口都缺", images: nil, publisher: nil},
		{name: "缺图片端口", images: nil, publisher: publisher},
		{name: "缺发布端口", images: images, publisher: nil},
	}
	// testCase 是当前遍历的端口缺失组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// built、buildErr 保存构造结果与失败原因。
			built, buildErr := NewResaleDraftPublisher(testCase.images, testCase.publisher)
			if buildErr == nil || built != nil {
				t.Fatalf("端口缺失必须构造失败，got built=%v err=%v", built, buildErr)
			}
		})
	}
}

// TestResaleDraftPublisherRejectsUninitialized 验证空指针与零值发布器在调用时拒绝，不触碰任何端口。
func TestResaleDraftPublisherRejectsUninitialized(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// nilPublisher 是未构造的适配器，方法必须在空指针上安全拒绝。
	var nilPublisher *ResaleDraftPublisher
	// cases 是「名称、发布器实例」组合，覆盖空指针与零值两种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// publisher 是待测适配器实例。
		publisher *ResaleDraftPublisher
	}{
		{name: "空指针发布器", publisher: nilPublisher},
		{name: "零值发布器", publisher: &ResaleDraftPublisher{}},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// result、publishErr 保存发布结果与失败原因。
			result, publishErr := testCase.publisher.PublishDraft(ctx, adapterSampleDraftPublishInput())
			if publishErr == nil || result.ItemID != "" {
				t.Fatalf("未装配必须拒绝，got result=%+v err=%v", result, publishErr)
			}
		})
	}
}

// TestResaleDraftPublisherRejectsMissingCookieID 验证缺少账号标识时直接拒绝，不读图也不触碰平台。
func TestResaleDraftPublisherRejectsMissingCookieID(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// images、publisher 是用于统计调用次数的内存端口。
	images, publisher := newFakeResaleDraftImageSource([]byte("img")), &fakeResaleDraftPublishService{outcome: adapterSamplePublishOutcome()}
	// adapter、buildErr 保存构造结果与失败原因。
	adapter, buildErr := NewResaleDraftPublisher(images, publisher)
	if buildErr != nil {
		t.Fatalf("NewResaleDraftPublisher: %v", buildErr)
	}
	// input 是缺少账号标识的发布入参。
	input := adapterSampleDraftPublishInput()
	input.CookieID = "   "

	// result、publishErr 保存发布结果与失败原因。
	result, publishErr := adapter.PublishDraft(ctx, input)
	if publishErr == nil || !strings.Contains(publishErr.Error(), "缺少账号标识") || result.ItemID != "" {
		t.Fatalf("缺少账号标识必须拒绝，got result=%+v err=%v", result, publishErr)
	}
	if images.callCount() != 0 || publisher.callCount() != 0 {
		t.Fatalf("前置校验失败时不得读图或触碰平台: images=%d publisher=%d", images.callCount(), publisher.callCount())
	}
}

// TestResaleDraftPublisherRejectsInvalidImages 验证实拍图不合法时整体失败，且完全不触碰平台：
// 没有图、超过数量上限、任一张读取失败、任一张字节为空都必须拒绝，因为少一张图就会发布出与实拍证据不符的商品。
func TestResaleDraftPublisherRejectsInvalidImages(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// oversizedIDs 是超过图片库单次上传上限的主键集合。
	oversizedIDs := make([]int64, libraryapp.MaxUploadFiles+1)
	// index 是当前填充的下标。
	for index := range oversizedIDs {
		oversizedIDs[index] = int64(index + 1)
	}
	// readFailureSource 是第二张图片读取失败的图片端口。
	readFailureSource := &fakeResaleDraftImageSource{
		content: func(id int64) (libraryapp.Image, []byte, error) {
			if id == 6 {
				return libraryapp.Image{}, nil, errors.New("图片不存在")
			}
			return libraryapp.Image{ID: id, Filename: "shot.jpg", ContentType: "image/jpeg"}, []byte("img"), nil
		},
	}
	// cases 是「名称、图片端口、图片主键集合、期望错误片段」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// images 是待注入的图片端口。
		images resaleDraftImageSource
		// imageIDs 是入参里的图片主键集合。
		imageIDs []int64
		// wantErr 是期望错误中出现的片段。
		wantErr string
	}{
		{name: "没有实拍图", images: newFakeResaleDraftImageSource([]byte("img")), imageIDs: nil, wantErr: "没有实拍图"},
		{name: "超过数量上限", images: newFakeResaleDraftImageSource([]byte("img")), imageIDs: oversizedIDs, wantErr: "不超过"},
		{name: "任一张读取失败", images: readFailureSource, imageIDs: []int64{5, 6, 7}, wantErr: "读取上架实拍图失败"},
		{name: "任一张字节为空", images: newFakeResaleDraftImageSource(nil), imageIDs: []int64{5, 6}, wantErr: "内容为空"},
	}
	// testCase 是当前遍历的图片异常组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// publisher 是用于统计调用次数的内存发布端口。
			publisher := &fakeResaleDraftPublishService{outcome: adapterSamplePublishOutcome()}
			// adapter、buildErr 保存构造结果与失败原因。
			adapter, buildErr := NewResaleDraftPublisher(testCase.images, publisher)
			if buildErr != nil {
				t.Fatalf("NewResaleDraftPublisher: %v", buildErr)
			}
			// input 是按用例替换图片主键后的发布入参。
			input := adapterSampleDraftPublishInput()
			input.ImageIDs = testCase.imageIDs

			// result、publishErr 保存发布结果与失败原因。
			result, publishErr := adapter.PublishDraft(ctx, input)
			if publishErr == nil || !strings.Contains(publishErr.Error(), testCase.wantErr) || result.ItemID != "" {
				t.Fatalf("必须返回含 %q 的错误，got result=%+v err=%v", testCase.wantErr, result, publishErr)
			}
			if publisher.callCount() != 0 {
				t.Fatalf("图片不合法时不得触碰平台，got %d", publisher.callCount())
			}
		})
	}
}

// TestResaleDraftPublisherTranslatesInput 验证草稿入参被完整翻译成单品发布入参：
// 实物标记显式为 false、发货地与类目八字段与三字段齐全、操作标识含用户与草稿主键且稳定、指纹与冻结的规范化指纹一致。
func TestResaleDraftPublisherTranslatesInput(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// images、publisher 是内存端口。
	images, publisher := newFakeResaleDraftImageSource([]byte("img")), &fakeResaleDraftPublishService{outcome: adapterSamplePublishOutcome()}
	// adapter、buildErr 保存构造结果与失败原因。
	adapter, buildErr := NewResaleDraftPublisher(images, publisher)
	if buildErr != nil {
		t.Fatalf("NewResaleDraftPublisher: %v", buildErr)
	}
	// input 是待发布的草稿入参。
	input := adapterSampleDraftPublishInput()

	// result、publishErr 保存发布结果与失败原因。
	result, publishErr := adapter.PublishDraft(ctx, input)
	if publishErr != nil {
		t.Fatalf("PublishDraft: %v", publishErr)
	}
	if result.ItemID != "item-9" || result.ItemURL != "https://example.test/item/9" {
		t.Fatalf("必须原样透传平台商品标识与详情地址: %+v", result)
	}
	// captured 是发布端口收到的入参。
	captured := publisher.lastInput()
	if captured.Virtual {
		t.Fatal("草稿发布的必须是实物商品，Virtual 必须显式为 false")
	}
	if captured.UserID != input.UserID || captured.CookieID != input.CookieID {
		t.Fatalf("用户与账号标识必须原样透传: %+v", captured)
	}
	if captured.Title != input.Title || captured.Description != input.Description ||
		captured.PriceCents != input.PriceCents || captured.OriginalPriceCents != input.OriginalPriceCents ||
		captured.Quantity != input.Quantity || captured.PostageMode != input.PostageMode ||
		captured.PostageCents != input.PostageCents {
		t.Fatalf("商品字段必须原样透传: %+v", captured)
	}
	// wantLocation 是期望翻译出的发货地八字段。
	wantLocation := &itemapp.Location{
		Area: input.Location.Area, City: input.Location.City, DivisionID: input.Location.DivisionID,
		Longitude: input.Location.Longitude, Latitude: input.Location.Latitude,
		POIID: input.Location.POIID, POIName: input.Location.POIName, Province: input.Location.Province,
	}
	// wantCategory 是期望翻译出的类目三字段。
	wantCategory := &itemapp.PublishCategory{
		CatID: input.CatID, CatName: input.CatName,
		ChannelCatID: input.ChannelCatID, TBCatID: input.TBCatID,
	}
	if captured.Location == nil || *captured.Location != *wantLocation {
		t.Fatalf("发货地八字段必须完整翻译: got=%+v want=%+v", captured.Location, wantLocation)
	}
	if captured.Category == nil || *captured.Category != *wantCategory {
		t.Fatalf("类目三字段必须完整翻译: got=%+v want=%+v", captured.Category, wantCategory)
	}
	if len(captured.Images) != len(input.ImageIDs) {
		t.Fatalf("实拍图数量必须与入参一致: got=%d want=%d", len(captured.Images), len(input.ImageIDs))
	}
	if len(captured.Specs) != 0 || len(captured.SKUs) != 0 || len(captured.SpecImages) != 0 {
		t.Fatalf("转卖是单件无规格生意，规格相关字段必须为空: %+v", captured)
	}

	// wantOperationID 是期望的稳定操作标识；同一草稿重试必须得到同一个标识，账本才能识别为同一逻辑操作。
	wantOperationID := resaleDraftOperationID(input.UserID, input.DraftID)
	if captured.OperationID != wantOperationID {
		t.Fatalf("操作标识必须稳定且含用户与草稿主键: got=%q want=%q", captured.OperationID, wantOperationID)
	}
	if !strings.Contains(captured.OperationID, "42") || !strings.Contains(captured.OperationID, "7") {
		t.Fatalf("操作标识必须同时包含用户主键与草稿主键: %q", captured.OperationID)
	}
	if resaleDraftOperationID(input.UserID+1, input.DraftID) == wantOperationID {
		t.Fatal("不同用户的同号草稿不得得到相同操作标识，否则会在全局主键上冲突")
	}

	// wantFingerprint、fingerprintErr 保存按冻结规范化结构独立计算的指纹与计算失败原因。
	wantFingerprint, fingerprintErr := itemapp.FingerprintPublishRequest(itemapp.PublishInput{
		CookieID: input.CookieID, Title: input.Title, Description: input.Description,
		PriceCents: input.PriceCents, OriginalPriceCents: input.OriginalPriceCents,
		Quantity: input.Quantity, PostageMode: input.PostageMode, PostageCents: input.PostageCents,
		Location: wantLocation, Category: wantCategory, Images: captured.Images,
	})
	if fingerprintErr != nil {
		t.Fatalf("计算期望指纹失败: %v", fingerprintErr)
	}
	if captured.RequestFingerprint != wantFingerprint {
		t.Fatalf("请求指纹必须与冻结的规范化指纹一致: got=%q want=%q", captured.RequestFingerprint, wantFingerprint)
	}
	// virtualInput 是把实物标记翻成虚拟后的同一份入参，用来确认指纹不依赖该标记。
	virtualInput := captured
	virtualInput.Virtual = true
	// virtualFingerprint、virtualErr 保存翻转实物标记后的指纹与计算失败原因。
	virtualFingerprint, virtualErr := itemapp.FingerprintPublishRequest(virtualInput)
	if virtualErr != nil {
		t.Fatalf("计算对照指纹失败: %v", virtualErr)
	}
	if virtualFingerprint != captured.RequestFingerprint {
		t.Fatal("指纹规范化结构不得包含 Virtual 字段，否则在飞操作重试会与已持久化指纹不一致")
	}
}

// TestResaleDraftPublisherLoadsImagesByOwner 验证实拍图按发起用户逐张读取，且顺序与入参一致。
func TestResaleDraftPublisherLoadsImagesByOwner(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// images、publisher 是内存端口。
	images, publisher := newFakeResaleDraftImageSource([]byte("img")), &fakeResaleDraftPublishService{outcome: adapterSamplePublishOutcome()}
	// adapter、buildErr 保存构造结果与失败原因。
	adapter, buildErr := NewResaleDraftPublisher(images, publisher)
	if buildErr != nil {
		t.Fatalf("NewResaleDraftPublisher: %v", buildErr)
	}
	// input 是带三张实拍图的发布入参。
	input := adapterSampleDraftPublishInput()
	input.ImageIDs = []int64{9, 3, 7}

	// _, publishErr 保存发布失败原因。
	if _, publishErr := adapter.PublishDraft(ctx, input); publishErr != nil {
		t.Fatalf("PublishDraft: %v", publishErr)
	}
	images.mu.Lock()
	defer images.mu.Unlock()
	if images.calls != 3 || len(images.gotImageIDs) != 3 {
		t.Fatalf("必须逐张读取三张实拍图: calls=%d ids=%v", images.calls, images.gotImageIDs)
	}
	// index、wantID 保存当前下标与期望主键。
	for index, wantID := range input.ImageIDs {
		if images.gotImageIDs[index] != wantID {
			t.Fatalf("读取顺序必须与入参一致: index=%d got=%d want=%d", index, images.gotImageIDs[index], wantID)
		}
		if images.gotUserIDs[index] != input.UserID {
			t.Fatalf("必须按发起用户做归属校验: index=%d got=%d want=%d", index, images.gotUserIDs[index], input.UserID)
		}
	}
}

// TestResaleDraftPublisherMapsUncertainErrors 验证「远端可能已执行」被映射为草稿发布的不确定错误，
// 调用方据此把草稿标记为不确定并永久禁止自动重放；其余错误必须原样返回。
func TestResaleDraftPublisherMapsUncertainErrors(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// plainErr 是普通远端失败，不得被映射成不确定。
	plainErr := errors.New("平台返回参数错误")
	// mismatchErr 是同一操作标识被不同内容复用，同样属于普通失败。
	mismatchErr := itemapp.ErrPublishOperationFingerprintMismatch
	// cases 是「名称、端口错误、端口结果、是否期望不确定」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// publishErr 是发布端口返回的错误。
		publishErr error
		// outcome 是发布端口返回的结果。
		outcome itemapp.PublishOutcome
		// wantUncertain 表示是否期望映射为不确定错误。
		wantUncertain bool
		// wantErrIs 是期望 errors.Is 命中的哨兵；为空表示不检查。
		wantErrIs error
	}{
		{name: "账本隔离", publishErr: itemapp.ErrPublishOperationUncertain, wantUncertain: true},
		{name: "远端缺少商品标识", publishErr: itemapp.ErrPublishResultMissingItemID, wantUncertain: true},
		{name: "普通远端失败", publishErr: plainErr, wantUncertain: false, wantErrIs: plainErr},
		{name: "指纹不一致", publishErr: mismatchErr, wantUncertain: false, wantErrIs: mismatchErr},
		{name: "成功但没有结果对象", outcome: itemapp.PublishOutcome{}, wantUncertain: true},
		{name: "成功但商品标识为空", outcome: itemapp.PublishOutcome{Result: &itemapp.PublishResult{ItemID: "  "}}, wantUncertain: true},
	}
	// testCase 是当前遍历的结果映射组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// images 是内存图片端口。
			images := newFakeResaleDraftImageSource([]byte("img"))
			// publisher 是按用例预设结果与错误的内存发布端口。
			publisher := &fakeResaleDraftPublishService{outcome: testCase.outcome, err: testCase.publishErr}
			// adapter、buildErr 保存构造结果与失败原因。
			adapter, buildErr := NewResaleDraftPublisher(images, publisher)
			if buildErr != nil {
				t.Fatalf("NewResaleDraftPublisher: %v", buildErr)
			}

			// result、publishErr 保存发布结果与失败原因。
			result, publishErr := adapter.PublishDraft(ctx, adapterSampleDraftPublishInput())
			if publishErr == nil || result.ItemID != "" {
				t.Fatalf("必须返回错误，got result=%+v err=%v", result, publishErr)
			}
			if errors.Is(publishErr, resaleapp.ErrDraftPublishUncertain) != testCase.wantUncertain {
				t.Fatalf("不确定映射口径不符: wantUncertain=%t err=%v", testCase.wantUncertain, publishErr)
			}
			if testCase.wantErrIs != nil && !errors.Is(publishErr, testCase.wantErrIs) {
				t.Fatalf("普通失败必须原样返回: want=%v got=%v", testCase.wantErrIs, publishErr)
			}
		})
	}
}

// TestResaleDraftPublisherKeepsLocalSaveFailureRetryable 验证平台已创建但本地商品落库失败时返回「可安全重试」错误，
// 且不得标记为不确定：此时账本停在远端已确认状态，重试同一操作标识只会重跑本地写入，不会重复创建远端商品。
func TestResaleDraftPublisherKeepsLocalSaveFailureRetryable(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// localSaveErr 是本地商品落库失败的原因。
	localSaveErr := errors.New("写入商品表失败")
	// images 是内存图片端口。
	images := newFakeResaleDraftImageSource([]byte("img"))
	// publisher 是平台已确认商品标识但本地落库失败的内存发布端口。
	publisher := &fakeResaleDraftPublishService{
		outcome: itemapp.PublishOutcome{Result: &itemapp.PublishResult{ItemID: "item-9"}, LocalSaveErr: localSaveErr},
	}
	// adapter、buildErr 保存构造结果与失败原因。
	adapter, buildErr := NewResaleDraftPublisher(images, publisher)
	if buildErr != nil {
		t.Fatalf("NewResaleDraftPublisher: %v", buildErr)
	}

	// result、publishErr 保存发布结果与失败原因。
	result, publishErr := adapter.PublishDraft(ctx, adapterSampleDraftPublishInput())
	if publishErr == nil || result.ItemID != "" {
		t.Fatalf("本地落库失败必须返回错误，got result=%+v err=%v", result, publishErr)
	}
	if !strings.Contains(publishErr.Error(), "可安全重试") || !errors.Is(publishErr, localSaveErr) {
		t.Fatalf("必须返回可安全重试且保留原始原因: %v", publishErr)
	}
	if errors.Is(publishErr, resaleapp.ErrDraftPublishUncertain) {
		t.Fatalf("本地落库失败不是远端不确定，不得禁止自动重放: %v", publishErr)
	}
}

// TestResaleDraftPublisherIgnoresResponseCookieFailure 验证平台响应 Cookie 未能持久化不算发布失败：
// 商品确实已在平台创建且本地已落库，把已成功的上架降级成失败会让使用者误以为没有上架。
func TestResaleDraftPublisherIgnoresResponseCookieFailure(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// images 是内存图片端口。
	images := newFakeResaleDraftImageSource([]byte("img"))
	// publisher 是平台已确认商品标识但响应 Cookie 持久化失败的内存发布端口。
	publisher := &fakeResaleDraftPublishService{
		outcome: itemapp.PublishOutcome{
			Result:            &itemapp.PublishResult{ItemID: "item-9", ItemURL: "https://example.test/item/9"},
			ResponseCookieErr: errors.New("响应 Cookie 写入失败"),
		},
	}
	// adapter、buildErr 保存构造结果与失败原因。
	adapter, buildErr := NewResaleDraftPublisher(images, publisher)
	if buildErr != nil {
		t.Fatalf("NewResaleDraftPublisher: %v", buildErr)
	}

	// result、publishErr 保存发布结果与失败原因。
	result, publishErr := adapter.PublishDraft(ctx, adapterSampleDraftPublishInput())
	if publishErr != nil {
		t.Fatalf("响应 Cookie 持久化失败不算发布失败: %v", publishErr)
	}
	if result.ItemID != "item-9" || result.ItemURL != "https://example.test/item/9" {
		t.Fatalf("必须原样透传平台商品标识与详情地址: %+v", result)
	}
}
