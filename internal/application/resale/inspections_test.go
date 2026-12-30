package resale

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

// fakeInspectionRepository 是内存版验货仓储，刻意不提供更新与删除方法，与真实端口保持同一约束。
type fakeInspectionRepository struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// inspections 按主键保存验货记录。
	inspections map[int64]Inspection
	// nextID 是下一个自增主键。
	nextID int64
	// listErr、latestErr、createErr 分别模拟列表、最新一条与写入故障。
	listErr, latestErr, createErr error
	// createCalls 记录 Create 被调用的次数，用于确认校验失败时不会落库。
	createCalls int
}

// newFakeInspectionRepository 创建空验货仓储。
func newFakeInspectionRepository() *fakeInspectionRepository {
	return &fakeInspectionRepository{inspections: map[int64]Inspection{}, nextID: 1}
}

// List 按主键升序返回该采购单名下的全部验货记录，最新的排在最后。
func (f *fakeInspectionRepository) List(_ context.Context, userID, purchaseID int64) ([]Inspection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	// out 保存命中归属条件的验货记录。
	out := make([]Inspection, 0, len(f.inspections))
	// inspection 是遍历 f.inspections 时的当前元素。
	for _, inspection := range f.inspections {
		if inspection.UserID == userID && inspection.PurchaseID == purchaseID {
			out = append(out, inspection)
		}
	}
	// 按主键升序，与数据库 ORDER BY id ASC 保持一致。
	sort.Slice(out, func(left, right int) bool { return out[left].ID < out[right].ID })
	return out, nil
}

// Latest 返回该采购单主键最大的一条验货记录；没有任何记录时返回 ErrInspectionNotFound。
func (f *fakeInspectionRepository) Latest(_ context.Context, userID, purchaseID int64) (Inspection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.latestErr != nil {
		return Inspection{}, f.latestErr
	}
	// latest 保存目前主键最大的命中记录；zero 表示尚未命中任何记录。
	var latest Inspection
	// found 表示是否命中过至少一条记录。
	found := false
	// inspection 是遍历 f.inspections 时的当前元素。
	for _, inspection := range f.inspections {
		if inspection.UserID != userID || inspection.PurchaseID != purchaseID {
			continue
		}
		if !found || inspection.ID > latest.ID {
			latest = inspection
			found = true
		}
	}
	if !found {
		return Inspection{}, ErrInspectionNotFound
	}
	return latest, nil
}

// Create 追加一条验货记录并返回主键。
func (f *fakeInspectionRepository) Create(_ context.Context, inspection Inspection) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createCalls++
	if f.createErr != nil {
		return 0, f.createErr
	}
	inspection.ID = f.nextID
	f.nextID++
	f.inspections[inspection.ID] = inspection
	return inspection.ID, nil
}

// fakeDraftRepository 是内存版上架草稿仓储。
type fakeDraftRepository struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// drafts 按主键保存草稿。
	drafts map[int64]Draft
	// nextID 是下一个自增主键。
	nextID int64
	// listErr、getErr、createErr、updateErr、deleteErr 分别模拟各方法故障。
	listErr, getErr, createErr, updateErr, deleteErr error
	// createCalls 记录 Create 被调用的次数，用于确认门禁或校验失败时不会落库。
	createCalls int
	// updateCalls 记录 Update 被调用的次数，用于确认门禁或校验失败时不会写库。
	updateCalls int
}

// newFakeDraftRepository 创建空草稿仓储。
func newFakeDraftRepository() *fakeDraftRepository {
	return &fakeDraftRepository{drafts: map[int64]Draft{}, nextID: 1}
}

// List 按创建时间倒序、主键倒序返回用户名下的草稿，与数据库排序保持一致。
func (f *fakeDraftRepository) List(_ context.Context, userID int64) ([]Draft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	// out 保存命中归属条件的草稿。
	out := make([]Draft, 0, len(f.drafts))
	// draft 是遍历 f.drafts 时的当前元素。
	for _, draft := range f.drafts {
		if draft.UserID == userID {
			out = append(out, draft)
		}
	}
	sort.Slice(out, func(left, right int) bool {
		if out[left].CreatedAtUnix != out[right].CreatedAtUnix {
			return out[left].CreatedAtUnix > out[right].CreatedAtUnix
		}
		return out[left].ID > out[right].ID
	})
	return out, nil
}

// Get 读取用户名下的单条草稿；不存在或不属于该用户时返回 ErrDraftNotFound。
func (f *fakeDraftRepository) Get(_ context.Context, userID, id int64) (Draft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return Draft{}, f.getErr
	}
	// draft、ok 保存查询结果及其是否存在。
	draft, ok := f.drafts[id]
	if !ok || draft.UserID != userID {
		return Draft{}, ErrDraftNotFound
	}
	return draft, nil
}

// Create 写入新草稿并返回主键。
func (f *fakeDraftRepository) Create(_ context.Context, draft Draft) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createCalls++
	if f.createErr != nil {
		return 0, f.createErr
	}
	draft.ID = f.nextID
	f.nextID++
	f.drafts[draft.ID] = draft
	return draft.ID, nil
}

// Update 覆盖用户名下的草稿；不存在或不属于该用户时返回 ErrDraftNotFound。
func (f *fakeDraftRepository) Update(_ context.Context, draft Draft) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updateCalls++
	if f.updateErr != nil {
		return f.updateErr
	}
	// existing、ok 保存原记录及其是否存在。
	existing, ok := f.drafts[draft.ID]
	if !ok || existing.UserID != draft.UserID {
		return ErrDraftNotFound
	}
	f.drafts[draft.ID] = draft
	return nil
}

// Delete 删除用户名下的草稿；不存在或不属于该用户时返回 ErrDraftNotFound。
func (f *fakeDraftRepository) Delete(_ context.Context, userID, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteErr != nil {
		return f.deleteErr
	}
	// existing、ok 保存原记录及其是否存在。
	existing, ok := f.drafts[id]
	if !ok || existing.UserID != userID {
		return ErrDraftNotFound
	}
	delete(f.drafts, id)
	return nil
}

// fakeDraftWriter 是可编程的写稿端口，用于验证写稿结果套用与降级行为。
type fakeDraftWriter struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// result 是写稿成功时返回的结果。
	result DraftWriteResult
	// err 非空时写稿返回该错误，用于验证降级为模板。
	err error
	// calls 记录写稿被调用的次数。
	calls int
	// gotUserID 记录最近一次收到的用户标识，用于确认敏感配置按用户身份受控读取。
	gotUserID int64
	// gotInput 记录最近一次收到的写稿输入，用于确认只摘录原文。
	gotInput DraftWriteInput
}

// WriteDraft 按预设返回写稿结果或错误，并记录收到的用户标识与输入。
func (f *fakeDraftWriter) WriteDraft(_ context.Context, userID int64, input DraftWriteInput) (DraftWriteResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.gotUserID = userID
	f.gotInput = input
	if f.err != nil {
		return DraftWriteResult{}, f.err
	}
	return f.result, nil
}

// fakeDraftPublisher 是可编程的发布端口，用于验证发布编排与结果不确定时的收口。
type fakeDraftPublisher struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// result 是发布成功时返回的结果。
	result DraftPublishResult
	// err 非空时发布返回该错误；包装 ErrDraftPublishUncertain 时表示远端结果不确定。
	err error
	// calls 记录发布被调用的次数。
	calls int
	// gotInput 记录最近一次收到的发布入参，用于确认门禁校验后的字段被原样传下去。
	gotInput DraftPublishInput
}

// PublishDraft 按预设返回发布结果或错误，并记录收到的入参。
func (f *fakeDraftPublisher) PublishDraft(_ context.Context, input DraftPublishInput) (DraftPublishResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.gotInput = input
	if f.err != nil {
		return DraftPublishResult{}, f.err
	}
	return f.result, nil
}

// validDraftLocation 返回一个能通过发货地校验的固定发货地。
func validDraftLocation() *DraftLocation {
	return &DraftLocation{
		Area: "西湖区", City: "杭州市", DivisionID: "330106", Longitude: 120.1551, Latitude: 30.2741,
		POIID: "poi-1", POIName: "某大厦", Province: "浙江省",
	}
}

// validDraftInput 返回一条字段齐全、可通过校验的草稿输入。
func validDraftInput() Draft {
	return Draft{
		ListedCookieID: "acc1",
		Title:          "二手显示器 27 寸",
		Description:    "屏幕无划痕",
		PriceCents:     18000,
		Quantity:       1,
		PostageMode:    "free",
		Location:       validDraftLocation(),
		CatID:          "cat-1",
		CatName:        "显示器",
		ChannelCatID:   "channel-1",
		TBCatID:        "tb-1",
		ImageIDs:       []int64{11, 12},
	}
}

// newDraftFixture 构造草稿服务及其依赖，并返回服务、草稿仓储、采购台账仓储、验货仓储与采购单主键。
// 夹具默认已经为该采购单写入一条通过结论的验货记录，因此门禁默认放行。
func newDraftFixture(t *testing.T, writer DraftWriter, publisher DraftPublisher) (*DraftService, *fakeDraftRepository, *fakePurchaseRepository, *fakeInspectionRepository, int64) {
	t.Helper()
	// purchases、inspections、drafts 分别是内存版采购台账、验货与草稿仓储。
	purchases, inspections, drafts := newFakePurchaseRepository(), newFakeInspectionRepository(), newFakeDraftRepository()
	// ledger、ledgerErr 是采购台账服务及其构造错误。
	ledger, ledgerErr := NewService(purchases, newFakeCostSettingsRepository())
	if ledgerErr != nil {
		t.Fatalf("NewService: %v", ledgerErr)
	}
	// purchaseID、createErr 保存夹具采购单主键与写入失败原因。
	purchaseID, createErr := purchases.Create(context.Background(), Purchase{
		UserID: 1, Title: "二手显示器", Category: "数码", ConditionNote: "屏幕无划痕", Accessories: "原装线",
		BuyPriceCents: 10000, Status: "pending_inspect",
	})
	if createErr != nil {
		t.Fatalf("创建夹具采购单: %v", createErr)
	}
	// inspectionService、inspectionErr 是验货服务及其构造错误。
	inspectionService, inspectionErr := NewInspectionService(inspections, purchases, newFakeInspectionImageOwnershipWith(1))
	if inspectionErr != nil {
		t.Fatalf("NewInspectionService: %v", inspectionErr)
	}
	// _, passErr 保存写入通过结论验货记录的失败原因。
	if _, passErr := inspections.Create(context.Background(), Inspection{
		UserID: 1, PurchaseID: purchaseID, Result: inspectionResultPass, Unboxed: true,
		Accessories: "原装充电器", SerialNo: "SN-1", FlawNote: "边框一处磕碰", ImageIDs: []int64{1},
	}); passErr != nil {
		t.Fatalf("写入夹具验货记录: %v", passErr)
	}
	// service、serviceErr 是草稿服务及其构造错误；knowledgeSyncer 传 nil 表示本用例不装配知识库同步端口。
	service, serviceErr := NewDraftService(drafts, purchases, inspectionService, writer, publisher, nil, nil)
	if serviceErr != nil {
		t.Fatalf("NewDraftService: %v", serviceErr)
	}
	_ = ledger
	return service, drafts, purchases, inspections, purchaseID
}

// TestAddInspectionNormalizesAndAppends 验证验货记录归一化、默认时间补齐与追加式写入。
func TestAddInspectionNormalizesAndAppends(t *testing.T) {
	// purchases、repo 是内存版采购台账与验货仓储。
	purchases, repo := newFakePurchaseRepository(), newFakeInspectionRepository()
	// purchaseID、createErr 保存夹具采购单主键与写入失败原因。
	purchaseID, createErr := purchases.Create(context.Background(), Purchase{UserID: 1, Title: "显示器", Status: "pending_inspect"})
	if createErr != nil {
		t.Fatalf("创建采购单: %v", createErr)
	}
	// service、serviceErr 是验货服务及其构造错误。
	service, serviceErr := NewInspectionService(repo, purchases, newFakeInspectionImageOwnershipWith(3, 5))
	if serviceErr != nil {
		t.Fatalf("NewInspectionService: %v", serviceErr)
	}
	// ctx 是测试上下文。
	ctx := context.Background()

	// first、firstErr 保存第一条记录的写入结果与失败原因。
	first, firstErr := service.AddInspection(ctx, 1, purchaseID, Inspection{
		Result: "  fail  ", Unboxed: true, Accessories: "  原装线  ", SerialNo: "  SN-1  ",
		FlawNote: "  边框磕碰  ", ImageIDs: []int64{3, 3, 5},
	})
	if firstErr != nil {
		t.Fatalf("写入第一条验货记录: %v", firstErr)
	}
	if first.Result != "fail" || first.Accessories != "原装线" || first.SerialNo != "SN-1" || first.FlawNote != "边框磕碰" {
		t.Fatalf("文本必须去除首尾空白: %+v", first)
	}
	if len(first.ImageIDs) != 2 || first.ImageIDs[0] != 3 || first.ImageIDs[1] != 5 {
		t.Fatalf("图片主键必须去重并保持首次出现顺序: %+v", first.ImageIDs)
	}
	if first.InspectedAtUnix == 0 || first.CreatedAtUnix == 0 || first.ID == 0 {
		t.Fatalf("缺省时间与主键必须被补齐: %+v", first)
	}

	// second、secondErr 保存第二条记录的写入结果与失败原因；追加式写入不得覆盖第一条。
	second, secondErr := service.AddInspection(ctx, 1, purchaseID, Inspection{Result: "pass", InspectedAtUnix: 1700000000})
	if secondErr != nil || second.ID <= first.ID {
		t.Fatalf("追加写入必须得到更大的主键: %+v err=%v", second, secondErr)
	}
	// list、listErr 保存按写入顺序返回的全部记录与失败原因。
	list, listErr := service.ListInspections(ctx, 1, purchaseID)
	if listErr != nil || len(list) != 2 || list[0].ID != first.ID || list[1].ID != second.ID {
		t.Fatalf("追加式记录必须两条都在且按写入顺序返回: %+v err=%v", list, listErr)
	}
	// latest、latestErr 保存最新一条记录与失败原因。
	latest, latestErr := service.LatestInspection(ctx, 1, purchaseID)
	if latestErr != nil || latest.ID != second.ID || latest.Result != inspectionResultPass {
		t.Fatalf("最新一条必须是后写入的通过记录: %+v err=%v", latest, latestErr)
	}
}

// TestAddInspectionRejectsInvalidInput 验证非法结论、非法图片主键、负时间与越权采购单都被拒绝且不落库。
func TestAddInspectionRejectsInvalidInput(t *testing.T) {
	// purchases、repo 是内存版采购台账与验货仓储。
	purchases, repo := newFakePurchaseRepository(), newFakeInspectionRepository()
	// purchaseID、createErr 保存夹具采购单主键与写入失败原因。
	purchaseID, createErr := purchases.Create(context.Background(), Purchase{UserID: 1, Title: "显示器", Status: "pending_inspect"})
	if createErr != nil {
		t.Fatalf("创建采购单: %v", createErr)
	}
	// service、serviceErr 是验货服务及其构造错误。
	service, serviceErr := NewInspectionService(repo, purchases, newFakeInspectionImageOwnership())
	if serviceErr != nil {
		t.Fatalf("NewInspectionService: %v", serviceErr)
	}
	// ctx 是测试上下文。
	ctx := context.Background()

	// cases 保存每个用例的输入与期望错误。
	cases := []struct {
		// name 是用例名称。
		name string
		// input 是本次提交的验货输入。
		input Inspection
		// userID 是本次提交使用的用户标识。
		userID int64
		// purchaseID 是本次提交使用的采购单主键。
		purchaseID int64
		// wantValidation 表示是否期望输入校验失败。
		wantValidation bool
		// wantPurchaseNotFound 表示是否期望采购单不存在。
		wantPurchaseNotFound bool
	}{
		{name: "空结论", input: Inspection{Result: ""}, userID: 1, purchaseID: purchaseID, wantValidation: true},
		{name: "未知结论", input: Inspection{Result: "maybe"}, userID: 1, purchaseID: purchaseID, wantValidation: true},
		{name: "零图片主键", input: Inspection{Result: "pass", ImageIDs: []int64{0}}, userID: 1, purchaseID: purchaseID, wantValidation: true},
		{name: "负图片主键", input: Inspection{Result: "pass", ImageIDs: []int64{-1}}, userID: 1, purchaseID: purchaseID, wantValidation: true},
		{name: "超大图片主键", input: Inspection{Result: "pass", ImageIDs: []int64{maxImageIDValue + 1}}, userID: 1, purchaseID: purchaseID, wantValidation: true},
		{name: "图片数量超限", input: Inspection{Result: "pass", ImageIDs: make([]int64, maxInspectionImages+1)}, userID: 1, purchaseID: purchaseID, wantValidation: true},
		{name: "负验货时间", input: Inspection{Result: "pass", InspectedAtUnix: -1}, userID: 1, purchaseID: purchaseID, wantValidation: true},
		{name: "序列号超长", input: Inspection{Result: "pass", SerialNo: strings.Repeat("序", maxSerialNoRunes+1)}, userID: 1, purchaseID: purchaseID, wantValidation: true},
		{name: "配件超长", input: Inspection{Result: "pass", Accessories: strings.Repeat("配", maxNoteRunes+1)}, userID: 1, purchaseID: purchaseID, wantValidation: true},
		{name: "瑕疵超长", input: Inspection{Result: "pass", FlawNote: strings.Repeat("瑕", maxNoteRunes+1)}, userID: 1, purchaseID: purchaseID, wantValidation: true},
		{name: "越权采购单", input: Inspection{Result: "pass"}, userID: 2, purchaseID: purchaseID, wantPurchaseNotFound: true},
		{name: "不存在采购单", input: Inspection{Result: "pass"}, userID: 1, purchaseID: purchaseID + 999, wantPurchaseNotFound: true},
	}
	// testCase 是当前遍历到的用例。
	for _, testCase := range cases {
		// t.Run 以用例名称为子测试名。
		t.Run(testCase.name, func(t *testing.T) {
			// beforeCalls 记录本次提交前的写入次数，用于确认失败时不落库。
			beforeCalls := repo.createCalls
			// _, err 保存本次提交的失败原因。
			_, err := service.AddInspection(ctx, testCase.userID, testCase.purchaseID, testCase.input)
			if err == nil {
				t.Fatal("非法输入必须被拒绝")
			}
			if testCase.wantValidation {
				// validationErr 保存按输入校验错误断言的结果。
				var validationErr *ValidationError
				if !errors.As(err, &validationErr) {
					t.Fatalf("必须返回输入校验错误: %v", err)
				}
			}
			if testCase.wantPurchaseNotFound && !errors.Is(err, ErrPurchaseNotFound) {
				t.Fatalf("必须返回采购单不存在: %v", err)
			}
			if repo.createCalls != beforeCalls {
				t.Fatalf("失败时不得落库: before=%d after=%d", beforeCalls, repo.createCalls)
			}
		})
	}
}

// TestLatestInspectionWithoutRecord 验证没有验货记录时读取最新一条返回 ErrInspectionNotFound。
func TestLatestInspectionWithoutRecord(t *testing.T) {
	// purchases、repo 是内存版采购台账与验货仓储。
	purchases, repo := newFakePurchaseRepository(), newFakeInspectionRepository()
	// purchaseID、createErr 保存夹具采购单主键与写入失败原因。
	purchaseID, createErr := purchases.Create(context.Background(), Purchase{UserID: 1, Title: "显示器", Status: "pending_inspect"})
	if createErr != nil {
		t.Fatalf("创建采购单: %v", createErr)
	}
	// service、serviceErr 是验货服务及其构造错误。
	service, serviceErr := NewInspectionService(repo, purchases, newFakeInspectionImageOwnership())
	if serviceErr != nil {
		t.Fatalf("NewInspectionService: %v", serviceErr)
	}
	// _, latestErr 保存读取最新一条的失败原因；没有任何记录时必须命中 ErrInspectionNotFound。
	if _, latestErr := service.LatestInspection(context.Background(), 1, purchaseID); !errors.Is(latestErr, ErrInspectionNotFound) {
		t.Fatalf("没有记录时必须返回 ErrInspectionNotFound: %v", latestErr)
	}
}

// TestCreateDraftRequiresPassedInspection 验证未验货与最新结论非通过时草稿生成被拒且不落库。
func TestCreateDraftRequiresPassedInspection(t *testing.T) {
	// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
	service, drafts, purchases, inspections, purchaseID := newDraftFixture(t, nil, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// purchaseRepo 保存采购台账仓储，便于在子测试里重置验货状态。
	purchaseRepo := purchases

	// t.Run 以「没有任何验货记录」为子测试名。
	t.Run("没有验货记录", func(t *testing.T) {
		// emptyInspections 是没有任何记录的验货仓储。
		emptyInspections := newFakeInspectionRepository()
		// emptyService、emptyErr 是只装配空验货仓储的草稿服务及其构造错误；knowledgeSyncer 传 nil 表示不装配知识库同步端口。
		emptyService, emptyErr := NewDraftService(drafts, purchaseRepo, mustInspectionService(t, emptyInspections, purchaseRepo), nil, nil, nil, nil)
		if emptyErr != nil {
			t.Fatalf("NewDraftService: %v", emptyErr)
		}
		// beforeCalls 记录本次提交前的草稿写入次数。
		beforeCalls := drafts.createCalls
		// _, err 保存草稿生成的失败原因。
		_, err := emptyService.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if !errors.Is(err, ErrInspectionNotFound) {
			t.Fatalf("未验货必须返回 ErrInspectionNotFound: %v", err)
		}
		if drafts.createCalls != beforeCalls {
			t.Fatal("未验货时不得落库")
		}
	})

	// t.Run 以「最新结论为不通过」为子测试名。
	t.Run("最新结论不通过", func(t *testing.T) {
		// _, failErr 保存追加不通过结论的失败原因；追加式写入使最新结论变为不通过。
		if _, failErr := inspections.Create(ctx, Inspection{UserID: 1, PurchaseID: purchaseID, Result: "fail"}); failErr != nil {
			t.Fatalf("追加不通过结论: %v", failErr)
		}
		// beforeCalls 记录本次提交前的草稿写入次数。
		beforeCalls := drafts.createCalls
		// _, err 保存草稿生成的失败原因。
		_, err := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if !errors.Is(err, ErrInspectionNotPassed) {
			t.Fatalf("最新结论不通过必须返回 ErrInspectionNotPassed: %v", err)
		}
		if drafts.createCalls != beforeCalls {
			t.Fatal("未通过验货时不得落库")
		}
	})

	// t.Run 以「越权采购单」为子测试名。
	t.Run("越权采购单", func(t *testing.T) {
		// _, err 保存草稿生成的失败原因。
		_, err := service.CreateDraft(ctx, 2, purchaseID, validDraftInput())
		if !errors.Is(err, ErrPurchaseNotFound) {
			t.Fatalf("越权采购单必须返回 ErrPurchaseNotFound: %v", err)
		}
	})
}

// mustInspectionService 构造验货服务并在失败时终止测试，用于夹具里装配不同验货仓储。
func mustInspectionService(t *testing.T, repo InspectionRepository, purchases PurchaseRepository) *InspectionService {
	t.Helper()
	// service、err 保存验货服务及其构造错误；归属端口默认放行，本夹具不关心附图归属。
	service, err := NewInspectionService(repo, purchases, newFakeInspectionImageOwnership())
	if err != nil {
		t.Fatalf("NewInspectionService: %v", err)
	}
	return service
}

// TestCreateDraftAppliesWriterAndTemplateFallback 验证写稿结果被套用、写稿失败降级为模板、未配置 AI 降级为模板。
func TestCreateDraftAppliesWriterAndTemplateFallback(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()

	// t.Run 以「写稿结果被套用」为子测试名。
	t.Run("写稿结果被套用", func(t *testing.T) {
		// writer 是返回固定结果的写稿端口。
		writer := &fakeDraftWriter{result: DraftWriteResult{Title: "AI 标题", Description: "AI 描述"}}
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, _, _, _, purchaseID := newDraftFixture(t, writer, nil)
		// input 是把标题与描述留空的草稿输入，标题与描述应由写稿结果填充。
		input := validDraftInput()
		input.Title = ""
		input.Description = ""
		// created、err 保存草稿生成结果与失败原因。
		created, err := service.CreateDraft(ctx, 1, purchaseID, input)
		if err != nil {
			t.Fatalf("CreateDraft: %v", err)
		}
		if created.Title != "AI 标题" || created.Description != "AI 描述" {
			t.Fatalf("写稿结果必须被套用: %+v", created)
		}
		if writer.calls != 1 || writer.gotUserID != 1 {
			t.Fatalf("写稿端口必须按用户身份被调用一次: calls=%d userID=%d", writer.calls, writer.gotUserID)
		}
		if writer.gotInput.PurchaseTitle != "二手显示器" || writer.gotInput.ConditionNote != "屏幕无划痕" ||
			writer.gotInput.Accessories != "原装线" || writer.gotInput.SerialNo != "SN-1" ||
			writer.gotInput.FlawNote != "边框一处磕碰" || !writer.gotInput.Unboxed {
			t.Fatalf("写稿输入必须摘录采购与验货原文: %+v", writer.gotInput)
		}
		if created.Status != draftStatusDraft || created.ID == 0 {
			t.Fatalf("新建草稿必须是可编辑状态且有主键: %+v", created)
		}
	})

	// t.Run 以「写稿失败降级为模板」为子测试名。
	t.Run("写稿失败降级为模板", func(t *testing.T) {
		// writer 是固定失败的写稿端口。
		writer := &fakeDraftWriter{err: errors.New("模型服务不可用")}
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, _, _, _, purchaseID := newDraftFixture(t, writer, nil)
		// input 是把标题与描述留空的草稿输入。
		input := validDraftInput()
		input.Title = ""
		input.Description = ""
		// created、err 保存草稿生成结果与失败原因；写稿失败不得阻断草稿生成。
		created, err := service.CreateDraft(ctx, 1, purchaseID, input)
		if err != nil {
			t.Fatalf("写稿失败必须降级而不是报错: %v", err)
		}
		if created.Title != "二手显示器" {
			t.Fatalf("降级标题必须来自确定性模板: %q", created.Title)
		}
		if !strings.Contains(created.Description, "屏幕无划痕") || !strings.Contains(created.Description, "边框一处磕碰") ||
			!strings.Contains(created.Description, "SN-1") {
			t.Fatalf("降级描述必须如实摘录原文: %q", created.Description)
		}
	})

	// t.Run 以「未配置 AI 降级为模板」为子测试名。
	t.Run("未配置AI降级为模板", func(t *testing.T) {
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键；writer 传 nil 表示未配置 AI。
		service, _, _, _, purchaseID := newDraftFixture(t, nil, nil)
		// input 是把标题与描述留空的草稿输入。
		input := validDraftInput()
		input.Title = ""
		input.Description = ""
		// created、err 保存草稿生成结果与失败原因。
		created, err := service.CreateDraft(ctx, 1, purchaseID, input)
		if err != nil {
			t.Fatalf("未配置 AI 必须降级而不是报错: %v", err)
		}
		if created.Title != "二手显示器" || !strings.Contains(created.Description, "原装充电器") {
			t.Fatalf("模板降级必须摘录验货配件原文: %+v", created)
		}
	})
}

// TestCreateDraftRejectsInvalidFields 验证草稿字段校验：类目三字段、金额、库存、邮费模式与图片主键。
func TestCreateDraftRejectsInvalidFields(t *testing.T) {
	// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
	service, drafts, _, _, purchaseID := newDraftFixture(t, nil, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// cases 保存每个用例的输入构造与期望错误片段。
	cases := []struct {
		// name 是用例名称。
		name string
		// mutate 按用例改写草稿输入。
		mutate func(*Draft)
		// wantMessage 是期望的错误消息片段。
		wantMessage string
	}{
		{name: "缺类目主键", mutate: func(d *Draft) { d.CatID = "" }, wantMessage: "类目三项"},
		{name: "缺类目名称", mutate: func(d *Draft) { d.CatName = "" }, wantMessage: "类目三项"},
		{name: "缺频道类目主键", mutate: func(d *Draft) { d.ChannelCatID = "" }, wantMessage: "类目三项"},
		{name: "售价为零", mutate: func(d *Draft) { d.PriceCents = 0 }, wantMessage: "售价必须大于零"},
		{name: "售价为负", mutate: func(d *Draft) { d.PriceCents = -1 }, wantMessage: "售价必须大于零"},
		{name: "原价为负", mutate: func(d *Draft) { d.OriginalPriceCents = -1 }, wantMessage: "金额不能为负数"},
		{name: "库存超限", mutate: func(d *Draft) { d.Quantity = 2 }, wantMessage: "库存固定为"},
		{name: "库存为零", mutate: func(d *Draft) { d.Quantity = 0 }, wantMessage: ""},
		{name: "邮费模式非法", mutate: func(d *Draft) { d.PostageMode = "distance" }, wantMessage: "邮费模式无效"},
		{name: "包邮却收运费", mutate: func(d *Draft) { d.PostageMode = "free"; d.PostageCents = 100 }, wantMessage: "包邮时邮费金额必须为零"},
		{name: "固定邮费为零", mutate: func(d *Draft) { d.PostageMode = "fixed"; d.PostageCents = 0 }, wantMessage: "固定邮费时邮费金额必须大于零"},
		{name: "缺上架账号", mutate: func(d *Draft) { d.ListedCookieID = "  " }, wantMessage: "上架账号必填"},
		{name: "图片主键非法", mutate: func(d *Draft) { d.ImageIDs = []int64{0} }, wantMessage: "实拍图必须是图片库中的有效图片"},
		{name: "图片数量超限", mutate: func(d *Draft) { d.ImageIDs = make([]int64, maxInspectionImages+1) }, wantMessage: "实拍图不超过"},
		{name: "标题超长", mutate: func(d *Draft) { d.Title = strings.Repeat("标", maxDraftTitleRunes+1) }, wantMessage: "草稿标题不超过"},
		{name: "描述超长", mutate: func(d *Draft) { d.Description = strings.Repeat("述", maxDraftDescriptionRunes+1) }, wantMessage: "草稿描述不超过"},
		{name: "类目标识超长", mutate: func(d *Draft) { d.CatID = strings.Repeat("c", maxDraftIDRunes+1) }, wantMessage: "类目标识不超过"},
	}
	// testCase 是当前遍历到的用例。
	for _, testCase := range cases {
		// t.Run 以用例名称为子测试名。
		t.Run(testCase.name, func(t *testing.T) {
			// input 是按用例改写后的草稿输入；标题与描述由模板填充，因此先把它们置空。
			input := validDraftInput()
			input.Title = ""
			input.Description = ""
			testCase.mutate(&input)
			// beforeCalls 记录本次提交前的草稿写入次数。
			beforeCalls := drafts.createCalls
			// _, err 保存草稿生成的失败原因。
			_, err := service.CreateDraft(ctx, 1, purchaseID, input)
			if err == nil {
				// 库存为零是合法缺省：服务会把零值补成 1，因此单独放行。
				if testCase.wantMessage == "" {
					return
				}
				t.Fatal("非法草稿必须被拒绝")
			}
			if testCase.wantMessage != "" && !strings.Contains(err.Error(), testCase.wantMessage) {
				t.Fatalf("错误消息必须包含 %q: %v", testCase.wantMessage, err)
			}
			if testCase.wantMessage != "" && drafts.createCalls != beforeCalls {
				t.Fatal("校验失败时不得落库")
			}
		})
	}
}

// TestUpdateAndDeleteDraftStateMachine 验证草稿状态机：可编辑态可改可删，已上架与不确定态锁定。
func TestUpdateAndDeleteDraftStateMachine(t *testing.T) {
	// publisher 是返回固定结果的发布端口。
	publisher := &fakeDraftPublisher{result: DraftPublishResult{ItemID: "item-9", ItemURL: "https://example.test/item/9"}}
	// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
	service, drafts, purchases, _, purchaseID := newDraftFixture(t, nil, publisher)
	// ctx 是测试上下文。
	ctx := context.Background()

	// editable、createErr 保存可编辑草稿的生成结果与失败原因。
	editable, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
	if createErr != nil {
		t.Fatalf("CreateDraft: %v", createErr)
	}
	// updatedInput 是改价后的草稿输入。
	updatedInput := editable
	updatedInput.PriceCents = 17500
	// updated、updateErr 保存编辑结果与失败原因。
	updated, updateErr := service.UpdateDraft(ctx, 1, editable.ID, updatedInput)
	if updateErr != nil || updated.PriceCents != 17500 || updated.ID != editable.ID ||
		updated.CreatedAtUnix != editable.CreatedAtUnix || updated.Status != draftStatusDraft {
		t.Fatalf("可编辑草稿必须允许改价且保留创建时间与状态: %+v err=%v", updated, updateErr)
	}
	// deleteErr 保存删除可编辑草稿的失败原因。
	if deleteErr := service.DeleteDraft(ctx, 1, editable.ID); deleteErr != nil {
		t.Fatalf("可编辑草稿必须可删除: %v", deleteErr)
	}
	// _, goneErr 保存删除后的读取失败原因；必须命中 ErrDraftNotFound。
	if _, goneErr := service.GetDraft(ctx, 1, editable.ID); !errors.Is(goneErr, ErrDraftNotFound) {
		t.Fatalf("删除后必须不可读: %v", goneErr)
	}

	// locked、lockedCreateErr 保存第二条草稿的生成结果与失败原因。
	locked, lockedCreateErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
	if lockedCreateErr != nil {
		t.Fatalf("CreateDraft: %v", lockedCreateErr)
	}
	// published、publishErr 保存发布结果与失败原因。
	published, publishErr := service.PublishDraft(ctx, 1, locked.ID)
	if publishErr != nil {
		t.Fatalf("PublishDraft: %v", publishErr)
	}
	if published.Status != draftStatusPublished || published.PublishedItemID != "item-9" ||
		published.PublishedItemURL != "https://example.test/item/9" {
		t.Fatalf("发布成功后草稿必须进入已上架状态: %+v", published)
	}
	// purchase、purchaseErr 保存回写后的采购单与读取失败原因。
	purchase, purchaseErr := purchases.Get(ctx, 1, purchaseID)
	if purchaseErr != nil {
		t.Fatalf("读取采购单: %v", purchaseErr)
	}
	if purchase.Status != "listed" || purchase.ListedCookieID != "acc1" || purchase.ListedItemID != "item-9" {
		t.Fatalf("发布成功后采购单必须回写上架信息: %+v", purchase)
	}
	// _, lockedUpdateErr 保存编辑已上架草稿的失败原因；必须命中 ErrDraftLocked。
	if _, lockedUpdateErr := service.UpdateDraft(ctx, 1, locked.ID, updatedInput); !errors.Is(lockedUpdateErr, ErrDraftLocked) {
		t.Fatalf("已上架草稿必须锁定编辑: %v", lockedUpdateErr)
	}
	// lockedDeleteErr 保存删除已上架草稿的失败原因；必须命中 ErrDraftLocked。
	if lockedDeleteErr := service.DeleteDraft(ctx, 1, locked.ID); !errors.Is(lockedDeleteErr, ErrDraftLocked) {
		t.Fatalf("已上架草稿必须锁定删除: %v", lockedDeleteErr)
	}
	// beforeCalls 记录发布端口此前的调用次数。
	beforeCalls := publisher.calls
	// _, republishErr 保存重复发布的失败原因；已上架草稿不得再次发布。
	if _, republishErr := service.PublishDraft(ctx, 1, locked.ID); !errors.Is(republishErr, ErrDraftLocked) {
		t.Fatalf("已上架草稿不得重复发布: %v", republishErr)
	}
	if publisher.calls != beforeCalls {
		t.Fatal("锁定草稿不得触达平台发布端口")
	}
	_ = drafts
}

// TestPublishDraftMarksUncertainAndBlocksReplay 验证远端结果不确定时草稿被标记为不确定且永久禁止自动重放。
func TestPublishDraftMarksUncertainAndBlocksReplay(t *testing.T) {
	// publisher 是固定返回不确定错误的发布端口。
	publisher := &fakeDraftPublisher{err: fmt.Errorf("远端超时: %w", ErrDraftPublishUncertain)}
	// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
	service, drafts, purchases, _, purchaseID := newDraftFixture(t, nil, publisher)
	// ctx 是测试上下文。
	ctx := context.Background()
	// created、createErr 保存草稿生成结果与失败原因。
	created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
	if createErr != nil {
		t.Fatalf("CreateDraft: %v", createErr)
	}

	// _, publishErr 保存发布失败原因；必须命中 ErrDraftPublishUncertain。
	if _, publishErr := service.PublishDraft(ctx, 1, created.ID); !errors.Is(publishErr, ErrDraftPublishUncertain) {
		t.Fatalf("必须回传不确定错误: %v", publishErr)
	}
	// marked、markedErr 保存标记后的草稿与读取失败原因。
	marked, markedErr := service.GetDraft(ctx, 1, created.ID)
	if markedErr != nil {
		t.Fatalf("读取草稿: %v", markedErr)
	}
	if marked.Status != draftStatusUncertain || marked.PublishedItemID != "" {
		t.Fatalf("不确定状态不得写入任何发布结果: %+v", marked)
	}
	// purchase、purchaseErr 保存采购单与读取失败原因；不确定时不得回写上架信息。
	purchase, purchaseErr := purchases.Get(ctx, 1, purchaseID)
	if purchaseErr != nil {
		t.Fatalf("读取采购单: %v", purchaseErr)
	}
	if purchase.Status == "listed" || purchase.ListedItemID != "" {
		t.Fatalf("不确定时不得回写采购单上架信息: %+v", purchase)
	}

	// beforeCalls 记录发布端口此前的调用次数。
	beforeCalls := publisher.calls
	// _, replayErr 保存重放发布的失败原因；不确定状态必须永久禁止自动重放。
	if _, replayErr := service.PublishDraft(ctx, 1, created.ID); !errors.Is(replayErr, ErrDraftPublishUncertain) {
		t.Fatalf("不确定草稿必须禁止自动重放: %v", replayErr)
	}
	if publisher.calls != beforeCalls {
		t.Fatal("不确定草稿不得再次触达平台发布端口")
	}
	// _, lockedUpdateErr 保存编辑不确定草稿的失败原因；必须锁定。
	if _, lockedUpdateErr := service.UpdateDraft(ctx, 1, created.ID, created); !errors.Is(lockedUpdateErr, ErrDraftLocked) {
		t.Fatalf("不确定草稿必须锁定编辑: %v", lockedUpdateErr)
	}
	_ = drafts
}

// TestPublishDraftRequiresGateAndLocation 验证发布前置门禁：验货结论、发货地八字段、实拍图与类目。
func TestPublishDraftRequiresGateAndLocation(t *testing.T) {
	// publisher 是返回固定结果的发布端口。
	publisher := &fakeDraftPublisher{result: DraftPublishResult{ItemID: "item-1"}}
	// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
	service, drafts, _, inspections, purchaseID := newDraftFixture(t, nil, publisher)
	// ctx 是测试上下文。
	ctx := context.Background()

	// cases 保存每个用例的草稿改写与期望错误片段。
	cases := []struct {
		// name 是用例名称。
		name string
		// mutate 按用例改写草稿输入。
		mutate func(*Draft)
		// wantMessage 是期望的错误消息片段。
		wantMessage string
	}{
		{name: "缺发货地", mutate: func(d *Draft) { d.Location = nil }, wantMessage: "必须选择发货地"},
		{name: "缺行政区划", mutate: func(d *Draft) { d.Location.DivisionID = "" }, wantMessage: "发货地信息不完整"},
		{name: "缺省份", mutate: func(d *Draft) { d.Location.Province = " " }, wantMessage: "发货地信息不完整"},
		{name: "缺城市", mutate: func(d *Draft) { d.Location.City = "" }, wantMessage: "发货地信息不完整"},
		{name: "经纬度为零", mutate: func(d *Draft) { d.Location.Longitude = 0; d.Location.Latitude = 0 }, wantMessage: "经纬度无效"},
		{name: "经度越界", mutate: func(d *Draft) { d.Location.Longitude = 181 }, wantMessage: "经纬度无效"},
		{name: "纬度越界", mutate: func(d *Draft) { d.Location.Latitude = -91 }, wantMessage: "经纬度无效"},
		{name: "缺实拍图", mutate: func(d *Draft) { d.ImageIDs = nil }, wantMessage: "必须上传自己的实拍图"},
	}
	// testCase 是当前遍历到的用例。
	for _, testCase := range cases {
		// t.Run 以用例名称为子测试名。
		t.Run(testCase.name, func(t *testing.T) {
			// input 是按用例改写后的草稿输入。
			input := validDraftInput()
			testCase.mutate(&input)
			// created、createErr 保存草稿生成结果与失败原因；生成阶段只校验类目与图片，不校验发货地。
			created, createErr := service.CreateDraft(ctx, 1, purchaseID, input)
			if createErr != nil {
				t.Fatalf("CreateDraft: %v", createErr)
			}
			// beforeCalls 记录发布端口此前的调用次数。
			beforeCalls := publisher.calls
			// _, publishErr 保存发布失败原因。
			_, publishErr := service.PublishDraft(ctx, 1, created.ID)
			if publishErr == nil || !strings.Contains(publishErr.Error(), testCase.wantMessage) {
				t.Fatalf("错误消息必须包含 %q: %v", testCase.wantMessage, publishErr)
			}
			if publisher.calls != beforeCalls {
				t.Fatal("门禁失败时不得触达平台发布端口")
			}
			// after、afterErr 保存失败后的草稿与读取失败原因；失败不得改动草稿状态。
			after, afterErr := service.GetDraft(ctx, 1, created.ID)
			if afterErr != nil || after.Status != draftStatusDraft {
				t.Fatalf("门禁失败不得改动草稿状态: %+v err=%v", after, afterErr)
			}
		})
	}

	// t.Run 以「发布时最新验货结论变为不通过」为子测试名。
	t.Run("发布时最新验货结论变为不通过", func(t *testing.T) {
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		// _, failErr 保存追加不通过结论的失败原因；生成之后结论反转，发布必须重新过门禁。
		if _, failErr := inspections.Create(ctx, Inspection{UserID: 1, PurchaseID: purchaseID, Result: "fail"}); failErr != nil {
			t.Fatalf("追加不通过结论: %v", failErr)
		}
		// beforeCalls 记录发布端口此前的调用次数。
		beforeCalls := publisher.calls
		// _, publishErr 保存发布失败原因；必须命中 ErrInspectionNotPassed。
		if _, publishErr := service.PublishDraft(ctx, 1, created.ID); !errors.Is(publishErr, ErrInspectionNotPassed) {
			t.Fatalf("发布时必须重新过验货门禁: %v", publishErr)
		}
		if publisher.calls != beforeCalls {
			t.Fatal("门禁失败时不得触达平台发布端口")
		}
	})
	_ = drafts
}

// TestPublishDraftForwardsValidatedInput 验证发布入参按草稿内容原样传下去，并显式携带实拍图主键集合。
func TestPublishDraftForwardsValidatedInput(t *testing.T) {
	// publisher 是返回固定结果的发布端口。
	publisher := &fakeDraftPublisher{result: DraftPublishResult{ItemID: "item-7", ItemURL: "https://example.test/item/7"}}
	// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
	service, _, _, _, purchaseID := newDraftFixture(t, nil, publisher)
	// ctx 是测试上下文。
	ctx := context.Background()
	// input 是字段齐全的草稿输入。
	input := validDraftInput()
	input.PostageMode = "fixed"
	input.PostageCents = 800
	// created、createErr 保存草稿生成结果与失败原因。
	created, createErr := service.CreateDraft(ctx, 1, purchaseID, input)
	if createErr != nil {
		t.Fatalf("CreateDraft: %v", createErr)
	}
	// _, publishErr 保存发布失败原因。
	if _, publishErr := service.PublishDraft(ctx, 1, created.ID); publishErr != nil {
		t.Fatalf("PublishDraft: %v", publishErr)
	}
	// got 是发布端口收到的入参。
	got := publisher.gotInput
	if got.UserID != 1 || got.CookieID != "acc1" || got.DraftID != created.ID {
		t.Fatalf("发布入参的归属与草稿标识异常: %+v", got)
	}
	if got.Title != created.Title || got.Description != created.Description ||
		got.PriceCents != 18000 || got.OriginalPriceCents != 0 || got.Quantity != 1 ||
		got.PostageMode != "fixed" || got.PostageCents != 800 {
		t.Fatalf("发布入参必须与草稿内容一致: %+v", got)
	}
	if got.CatID != "cat-1" || got.CatName != "显示器" || got.ChannelCatID != "channel-1" || got.TBCatID != "tb-1" {
		t.Fatalf("发布入参必须携带完整类目: %+v", got)
	}
	if got.Location.DivisionID != "330106" || got.Location.Province != "浙江省" || got.Location.City != "杭州市" ||
		got.Location.Area != "西湖区" || got.Location.POIID != "poi-1" || got.Location.POIName != "某大厦" ||
		got.Location.Longitude != 120.1551 || got.Location.Latitude != 30.2741 {
		t.Fatalf("发布入参必须携带完整发货地八字段: %+v", got.Location)
	}
	if len(got.ImageIDs) != 2 || got.ImageIDs[0] != 11 || got.ImageIDs[1] != 12 {
		t.Fatalf("发布入参必须携带实拍图主键集合: %+v", got.ImageIDs)
	}
}

// TestPublishDraftLocalWriteFailureIsRetryable 验证发布成功后本地收口失败返回可重试错误，且草稿不得被标记为不确定。
func TestPublishDraftLocalWriteFailureIsRetryable(t *testing.T) {
	// publisher 是返回固定结果的发布端口。
	publisher := &fakeDraftPublisher{result: DraftPublishResult{ItemID: "item-3"}}
	// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
	service, drafts, _, _, purchaseID := newDraftFixture(t, nil, publisher)
	// ctx 是测试上下文。
	ctx := context.Background()
	// created、createErr 保存草稿生成结果与失败原因。
	created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
	if createErr != nil {
		t.Fatalf("CreateDraft: %v", createErr)
	}
	// drafts.updateErr 让本地草稿回写失败；平台发布本身已成功。
	drafts.updateErr = errors.New("模拟本地写入失败")
	// _, publishErr 保存发布失败原因；本地收口失败必须是可重试错误而不是不确定。
	_, publishErr := service.PublishDraft(ctx, 1, created.ID)
	if publishErr == nil || !strings.Contains(publishErr.Error(), "可安全重试") {
		t.Fatalf("本地收口失败必须返回可安全重试错误: %v", publishErr)
	}
	if errors.Is(publishErr, ErrDraftPublishUncertain) {
		t.Fatalf("本地收口失败不得被标记为不确定: %v", publishErr)
	}
	// after、afterErr 保存失败后的草稿与读取失败原因；草稿必须保持可编辑状态以便重放收口。
	after, afterErr := service.GetDraft(ctx, 1, created.ID)
	if afterErr != nil || after.Status != draftStatusDraft {
		t.Fatalf("本地收口失败不得锁定草稿: %+v err=%v", after, afterErr)
	}
}

// TestPublishDraftWithoutPublisher 验证未接入发布能力时发布返回明确错误且不改动草稿。
func TestPublishDraftWithoutPublisher(t *testing.T) {
	// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键；publisher 传 nil 表示未接入。
	service, _, _, _, purchaseID := newDraftFixture(t, nil, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// created、createErr 保存草稿生成结果与失败原因。
	created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
	if createErr != nil {
		t.Fatalf("CreateDraft: %v", createErr)
	}
	// _, publishErr 保存发布失败原因。
	_, publishErr := service.PublishDraft(ctx, 1, created.ID)
	if publishErr == nil || !strings.Contains(publishErr.Error(), "上架发布能力未接入") {
		t.Fatalf("未接入发布能力必须返回明确错误: %v", publishErr)
	}
	// after、afterErr 保存失败后的草稿与读取失败原因；草稿必须保持可编辑状态。
	after, afterErr := service.GetDraft(ctx, 1, created.ID)
	if afterErr != nil || after.Status != draftStatusDraft {
		t.Fatalf("未接入发布能力不得锁定草稿: %+v err=%v", after, afterErr)
	}
}

// TestDraftServiceValidatesPorts 验证构造器拒绝空端口。
func TestDraftServiceValidatesPorts(t *testing.T) {
	// purchases、repo 是内存版采购台账与验货仓储。
	purchases, repo := newFakePurchaseRepository(), newFakeInspectionRepository()
	// inspectionService 是可用的验货服务。
	inspectionService := mustInspectionService(t, repo, purchases)
	// cases 保存每个用例的构造入参。
	cases := []struct {
		// name 是用例名称。
		name string
		// drafts、purchases、inspections 是本次构造使用的端口。
		drafts    DraftRepository
		purchases PurchaseRepository
		inspect   *InspectionService
	}{
		{name: "草稿仓储为空", drafts: nil, purchases: purchases, inspect: inspectionService},
		{name: "采购台账仓储为空", drafts: newFakeDraftRepository(), purchases: nil, inspect: inspectionService},
		{name: "验货服务为空", drafts: newFakeDraftRepository(), purchases: purchases, inspect: nil},
	}
	// testCase 是当前遍历到的用例。
	for _, testCase := range cases {
		// t.Run 以用例名称为子测试名。
		t.Run(testCase.name, func(t *testing.T) {
			// _, err 保存构造失败原因；knowledgeSyncer 传 nil 表示该用例只验证必需端口缺失时的拒绝。
			if _, err := NewDraftService(testCase.drafts, testCase.purchases, testCase.inspect, nil, nil, nil, nil); err == nil {
				t.Fatal("空端口必须被拒绝")
			}
		})
	}
	// t.Run 以「验货服务构造器拒绝空端口」为子测试名。
	t.Run("验货服务构造器拒绝空端口", func(t *testing.T) {
		// _, err 保存构造失败原因。
		if _, err := NewInspectionService(nil, purchases, newFakeInspectionImageOwnership()); err == nil {
			t.Fatal("空验货仓储必须被拒绝")
		}
		// _, err2 保存另一组空端口的构造失败原因。
		if _, err2 := NewInspectionService(repo, nil, newFakeInspectionImageOwnership()); err2 == nil {
			t.Fatal("空采购台账仓储必须被拒绝")
		}
		// _, err3 保存归属端口为空时的构造失败原因；归属端口缺失会让验货记录接受他人的图片主键。
		if _, err3 := NewInspectionService(repo, purchases, nil); err3 == nil {
			t.Fatal("空图片归属端口必须被拒绝")
		}
	})
}

// TestListDraftsAndLatestInspectionPropagateErrors 验证仓储故障如实向上传播，不被吞掉。
func TestListDraftsAndLatestInspectionPropagateErrors(t *testing.T) {
	// errList、errLatest、errDraftList 是模拟的仓储故障。
	errList, errLatest, errDraftList := errors.New("模拟列表失败"), errors.New("模拟最新一条失败"), errors.New("模拟草稿列表失败")
	// purchases、repo、drafts 是内存版采购台账、验货与草稿仓储。
	purchases, repo, drafts := newFakePurchaseRepository(), newFakeInspectionRepository(), newFakeDraftRepository()
	// purchaseID、createErr 保存夹具采购单主键与写入失败原因。
	purchaseID, createErr := purchases.Create(context.Background(), Purchase{UserID: 1, Title: "显示器", Status: "pending_inspect"})
	if createErr != nil {
		t.Fatalf("创建采购单: %v", createErr)
	}
	// inspectionService 是验货服务。
	inspectionService := mustInspectionService(t, repo, purchases)
	// draftService、draftServiceErr 是草稿服务及其构造错误；knowledgeSyncer 传 nil 表示本用例不装配知识库同步端口。
	draftService, draftServiceErr := NewDraftService(drafts, purchases, inspectionService, nil, nil, nil, nil)
	if draftServiceErr != nil {
		t.Fatalf("NewDraftService: %v", draftServiceErr)
	}
	// ctx 是测试上下文。
	ctx := context.Background()

	repo.listErr = errList
	// _, listErr 保存验货列表的失败原因。
	if _, listErr := inspectionService.ListInspections(ctx, 1, purchaseID); !errors.Is(listErr, errList) {
		t.Fatalf("验货列表故障必须如实传播: %v", listErr)
	}
	repo.listErr = nil
	repo.latestErr = errLatest
	// _, latestErr 保存读取最新一条的失败原因。
	if _, latestErr := inspectionService.LatestInspection(ctx, 1, purchaseID); !errors.Is(latestErr, errLatest) {
		t.Fatalf("最新一条故障必须如实传播: %v", latestErr)
	}
	drafts.listErr = errDraftList
	// _, draftListErr 保存草稿列表的失败原因。
	if _, draftListErr := draftService.ListDrafts(ctx, 1); !errors.Is(draftListErr, errDraftList) {
		t.Fatalf("草稿列表故障必须如实传播: %v", draftListErr)
	}
}

// TestNormalizeImageIDsBoundaries 验证图片主键归一化的边界：空集合合法、恰好上限合法、超上限拒绝。
func TestNormalizeImageIDsBoundaries(t *testing.T) {
	// empty、emptyErr 保存空集合的归一化结果与失败原因；空集合是合法状态。
	empty, emptyErr := normalizeImageIDs(nil, "实拍图")
	if emptyErr != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("空集合必须合法且返回空切片: %+v err=%v", empty, emptyErr)
	}
	// exactly 是恰好等于上限的图片主键集合。
	exactly := make([]int64, maxInspectionImages)
	// index 是当前写入的下标。
	for index := range exactly {
		exactly[index] = int64(index + 1)
	}
	// full、fullErr 保存恰好上限的归一化结果与失败原因。
	full, fullErr := normalizeImageIDs(exactly, "实拍图")
	if fullErr != nil || len(full) != maxInspectionImages {
		t.Fatalf("恰好上限必须合法: len=%d err=%v", len(full), fullErr)
	}
	// tooMany 是超过上限的图片主键集合。
	tooMany := make([]int64, maxInspectionImages+1)
	// index 是当前写入的下标。
	for index := range tooMany {
		tooMany[index] = int64(index + 1)
	}
	// _, overErr 保存超上限的失败原因。
	if _, overErr := normalizeImageIDs(tooMany, "实拍图"); overErr == nil {
		t.Fatal("超过上限必须被拒绝")
	}
	// maxValid、maxValidErr 保存最大合法主键的归一化结果与失败原因。
	maxValid, maxValidErr := normalizeImageIDs([]int64{maxImageIDValue}, "实拍图")
	if maxValidErr != nil || len(maxValid) != 1 || maxValid[0] != maxImageIDValue {
		t.Fatalf("最大合法主键必须被接受: %+v err=%v", maxValid, maxValidErr)
	}
}

// TestValidateDraftLocationBoundaries 验证发货地经纬度边界值：端点合法、越界与零坐标被拒。
func TestValidateDraftLocationBoundaries(t *testing.T) {
	// cases 保存每个用例的发货地与是否期望通过。
	cases := []struct {
		// name 是用例名称。
		name string
		// location 是本次校验的发货地。
		location DraftLocation
		// wantOK 表示是否期望通过校验。
		wantOK bool
	}{
		{name: "完整发货地", location: *validDraftLocation(), wantOK: true},
		{name: "经度下边界", location: DraftLocation{DivisionID: "1", Province: "p", City: "c", Longitude: -180, Latitude: 90}, wantOK: true},
		{name: "经度上边界", location: DraftLocation{DivisionID: "1", Province: "p", City: "c", Longitude: 180, Latitude: -90}, wantOK: true},
		{name: "经度略越界", location: DraftLocation{DivisionID: "1", Province: "p", City: "c", Longitude: -180.0001, Latitude: 1}, wantOK: false},
		{name: "纬度略越界", location: DraftLocation{DivisionID: "1", Province: "p", City: "c", Longitude: 1, Latitude: 90.0001}, wantOK: false},
		{name: "零坐标", location: DraftLocation{DivisionID: "1", Province: "p", City: "c", Longitude: 0, Latitude: 0}, wantOK: false},
		{name: "经度为零纬度非零", location: DraftLocation{DivisionID: "1", Province: "p", City: "c", Longitude: 0, Latitude: 1}, wantOK: true},
		{name: "空白行政区划", location: DraftLocation{DivisionID: "  ", Province: "p", City: "c", Longitude: 1, Latitude: 1}, wantOK: false},
	}
	// testCase 是当前遍历到的用例。
	for _, testCase := range cases {
		// t.Run 以用例名称为子测试名。
		t.Run(testCase.name, func(t *testing.T) {
			// err 保存本次校验的失败原因。
			err := validateDraftLocation(testCase.location)
			if testCase.wantOK && err != nil {
				t.Fatalf("合法发货地必须通过: %v", err)
			}
			if !testCase.wantOK && err == nil {
				t.Fatal("非法发货地必须被拒绝")
			}
		})
	}
}

// TestBuildDraftTemplateNeverAsserts 验证确定性模板只摘录原文，不生成任何主观断言。
func TestBuildDraftTemplateNeverAsserts(t *testing.T) {
	// purchase 是采购台账事实。
	purchase := Purchase{Title: "二手显示器", Category: "数码", ConditionNote: "屏幕有划痕", Accessories: "原装线"}
	// inspection 是验货事实。
	inspection := Inspection{Accessories: "原装充电器", SerialNo: "SN-9", FlawNote: "边框磕碰", Unboxed: true}
	// written 保存模板产出。
	written := buildDraftTemplate(purchase, inspection)
	if written.Title != "二手显示器" {
		t.Fatalf("模板标题异常: %q", written.Title)
	}
	// keyword 是禁止出现的主观断言片段。
	for _, keyword := range []string{"正品", "假的", "高仿", "假货", "保证真", "支持鉴定", "成色良好", "成色极佳", "九九新", "九五新", "全新未拆", "无瑕疵", "无暗病"} {
		if strings.Contains(written.Title, keyword) || strings.Contains(written.Description, keyword) {
			t.Fatalf("模板不得生成主观断言 %q: %s / %s", keyword, written.Title, written.Description)
		}
	}
	if !strings.Contains(written.Description, "屏幕有划痕") || !strings.Contains(written.Description, "边框磕碰") {
		t.Fatalf("模板必须如实摘录瑕疵与成色原文: %q", written.Description)
	}
	// empty 保存台账与验货都为空时的模板产出。
	empty := buildDraftTemplate(Purchase{}, Inspection{})
	if empty.Title != "闲置实物" || empty.Description != "" {
		t.Fatalf("空事实时模板必须退化为中性标题与空描述: %+v", empty)
	}
}

// TestCreateDraftKeepsCallerTitleAndDescription 验证调用方显式传入的标题与描述不被写稿结果覆盖。
func TestCreateDraftKeepsCallerTitleAndDescription(t *testing.T) {
	// writer 是返回固定结果的写稿端口。
	writer := &fakeDraftWriter{result: DraftWriteResult{Title: "AI 标题", Description: "AI 描述"}}
	// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
	service, _, _, _, purchaseID := newDraftFixture(t, writer, nil)
	// input 是显式带入标题与描述的草稿输入。
	input := validDraftInput()
	input.Title = "调用方标题"
	input.Description = "调用方描述"
	// created、err 保存草稿生成结果与失败原因。
	created, err := service.CreateDraft(context.Background(), 1, purchaseID, input)
	if err != nil {
		t.Fatalf("CreateDraft: %v", err)
	}
	if created.Title != "调用方标题" || created.Description != "调用方描述" {
		t.Fatalf("调用方文案不得被写稿结果覆盖: %+v", created)
	}
}

// TestCreateDraftPartialCallerContent 验证调用方只传标题时描述由写稿结果填充，反之亦然。
func TestCreateDraftPartialCallerContent(t *testing.T) {
	// writer 是返回固定结果的写稿端口。
	writer := &fakeDraftWriter{result: DraftWriteResult{Title: "AI 标题", Description: "AI 描述"}}
	// ctx 是测试上下文。
	ctx := context.Background()

	// t.Run 以「只传标题」为子测试名。
	t.Run("只传标题", func(t *testing.T) {
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, _, _, _, purchaseID := newDraftFixture(t, writer, nil)
		// input 是只带标题的草稿输入。
		input := validDraftInput()
		input.Title = "调用方标题"
		input.Description = "   "
		// created、err 保存草稿生成结果与失败原因。
		created, err := service.CreateDraft(ctx, 1, purchaseID, input)
		if err != nil {
			t.Fatalf("CreateDraft: %v", err)
		}
		if created.Title != "调用方标题" || created.Description != "AI 描述" {
			t.Fatalf("空白描述必须由写稿结果填充: %+v", created)
		}
	})

	// t.Run 以「只传描述」为子测试名。
	t.Run("只传描述", func(t *testing.T) {
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, _, _, _, purchaseID := newDraftFixture(t, writer, nil)
		// input 是只带描述的草稿输入。
		input := validDraftInput()
		input.Title = ""
		input.Description = "调用方描述"
		// created、err 保存草稿生成结果与失败原因。
		created, err := service.CreateDraft(ctx, 1, purchaseID, input)
		if err != nil {
			t.Fatalf("CreateDraft: %v", err)
		}
		if created.Title != "AI 标题" || created.Description != "调用方描述" {
			t.Fatalf("空白标题必须由写稿结果填充: %+v", created)
		}
	})
}

// TestDraftTitleRuneBoundary 验证草稿标题按 Unicode 字符计长度，多字节字符不被提前拒绝。
func TestDraftTitleRuneBoundary(t *testing.T) {
	// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
	service, _, _, _, purchaseID := newDraftFixture(t, nil, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// input 是标题恰好达到上限的草稿输入。
	input := validDraftInput()
	input.Title = strings.Repeat("标", maxDraftTitleRunes)
	// created、createErr 保存草稿生成结果与失败原因。
	created, createErr := service.CreateDraft(ctx, 1, purchaseID, input)
	if createErr != nil {
		t.Fatalf("恰好上限的标题必须合法: %v", createErr)
	}
	if utf8.RuneCountInString(created.Title) != maxDraftTitleRunes {
		t.Fatalf("标题长度异常: %d", utf8.RuneCountInString(created.Title))
	}
}
