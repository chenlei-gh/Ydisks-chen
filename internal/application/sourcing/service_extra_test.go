package sourcing

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// extraSourcingRepo 在现有内存货源仓储上叠加可注入错误，未注入错误的方法仍委托给真实内存实现。
type extraSourcingRepo struct {
	// SourcingRepository 保存未覆盖方法及成功路径委托的目标仓储。
	SourcingRepository
	// createOfferErr 非空时模拟新增货源的持久化失败。
	createOfferErr error
	// getOfferErr 非空时模拟按用户读取货源的持久化失败。
	getOfferErr error
	// listOffersErr 非空时模拟货源列表查询失败。
	listOffersErr error
	// updateOfferErr 非空时模拟货源更新落库失败。
	updateOfferErr error
	// upsertListingErr 非空时模拟直发映射写入失败。
	upsertListingErr error
	// listListingsErr 非空时模拟直发映射列表查询失败。
	listListingsErr error
}

// CreateOffer 在注入错误时拦截新增请求，否则交给内层仓储完成写入。
func (r *extraSourcingRepo) CreateOffer(ctx context.Context, offer Offer) (Offer, error) {
	if r.createOfferErr != nil {
		return Offer{}, r.createOfferErr
	}
	return r.SourcingRepository.CreateOffer(ctx, offer)
}

// GetOffer 在注入错误时拦截读取请求，否则按用户归属从内层仓储查询。
func (r *extraSourcingRepo) GetOffer(ctx context.Context, userID, offerID int64) (Offer, error) {
	if r.getOfferErr != nil {
		return Offer{}, r.getOfferErr
	}
	return r.SourcingRepository.GetOffer(ctx, userID, offerID)
}

// ListOffers 在注入错误时拦截列表请求，否则按归一化过滤条件查询内层仓储。
func (r *extraSourcingRepo) ListOffers(ctx context.Context, userID int64, platform, status string, limit int) ([]Offer, error) {
	if r.listOffersErr != nil {
		return nil, r.listOffersErr
	}
	return r.SourcingRepository.ListOffers(ctx, userID, platform, status, limit)
}

// UpdateOffer 在注入错误时拦截更新请求，否则将完整货源快照写入内层仓储。
func (r *extraSourcingRepo) UpdateOffer(ctx context.Context, offer Offer) (Offer, error) {
	if r.updateOfferErr != nil {
		return Offer{}, r.updateOfferErr
	}
	return r.SourcingRepository.UpdateOffer(ctx, offer)
}

// UpsertDropshipListing 在注入错误时拦截绑定请求，否则幂等写入直发映射。
func (r *extraSourcingRepo) UpsertDropshipListing(ctx context.Context, listing DropshipListing) (DropshipListing, error) {
	if r.upsertListingErr != nil {
		return DropshipListing{}, r.upsertListingErr
	}
	return r.SourcingRepository.UpsertDropshipListing(ctx, listing)
}

// ListDropshipListings 在注入错误时拦截映射列表请求，否则从内层仓储按用户和货源筛选。
func (r *extraSourcingRepo) ListDropshipListings(ctx context.Context, userID, offerID int64, limit int) ([]DropshipListing, error) {
	if r.listListingsErr != nil {
		return nil, r.listListingsErr
	}
	return r.SourcingRepository.ListDropshipListings(ctx, userID, offerID, limit)
}

// extraOwnerChecker 提供可指定归属结果和查询错误的账号所有权测试替身。
type extraOwnerChecker struct {
	// owned 决定账号是否归属请求用户。
	owned bool
	// err 非空时模拟所有权查询依赖失败。
	err error
}

// OwnsAccount 返回预设归属结果，不读取或构造任何真实账号凭据。
func (c extraOwnerChecker) OwnsAccount(_ context.Context, _ int64, _ string) (bool, error) {
	return c.owned, c.err
}

// extraStringPtr 为局部更新用例构造字符串指针，非空指针表示对应字段需要覆盖。
func extraStringPtr(value string) *string {
	return &value
}

// extraInt64Ptr 为价格、运费和起批量用例构造整数指针，单位由调用字段决定。
func extraInt64Ptr(value int64) *int64 {
	return &value
}

// extraBoolPtr 为直发映射用例构造启用状态指针，以区分显式禁用与默认值。
func extraBoolPtr(value bool) *bool {
	return &value
}

// extraRequireError 断言调用错误可通过 errors.Is 追溯到目标哨兵，避免依赖具体文案。
func extraRequireError(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("期望错误链包含 %v，实际为 %v", target, err)
	}
}

// extraValidCreateOfferInput 返回一条可通过全部校验的虚构货源录入数据。
func extraValidCreateOfferInput() CreateOfferInput {
	return CreateOfferInput{
		Platform:      Platform1688,
		SourceItemID:  "source-1",
		Title:         "普通水杯",
		SourceURL:     "https://example.com/source-1",
		CostCents:     500,
		ShippingCents: 100,
		ImageIDs:      []string{"image-1"},
	}
}

// extraActiveOffer 返回用于查询、更新和绑定用例的启用货源快照，金额单位为分。
func extraActiveOffer() Offer {
	return Offer{
		ID:            1,
		UserID:        1,
		Platform:      Platform1688,
		SourceItemID:  "source-1",
		Title:         "普通水杯",
		SourceURL:     "https://example.com/source-1",
		CostCents:     1000,
		ShippingCents: 200,
		MOQ:           1,
		SKUs:          []string{"白色"},
		ImageIDs:      []string{"image-1"},
		ImportMode:    ImportModeManual,
		Status:        OfferStatusActive,
		CreatedAtUnix: 1600000000,
		UpdatedAtUnix: 1600000000,
	}
}

// TestSourcingConstructorsAndProvidersExtra 验证默认时钟、平台描述清单以及平台标识归一化。
func TestSourcingConstructorsAndProvidersExtra(t *testing.T) {
	// svc 使用 nil 时钟构造，用于执行生产默认 time.Now 分支。
	svc := NewSourcingService(newFakeSourcingRepo(), nil, nil)
	if svc.now == nil || svc.now() <= 0 {
		t.Fatalf("默认时钟应返回有效 Unix 秒")
	}
	// providers 保存服务暴露的内置货源平台能力清单。
	providers := svc.ListProviders()
	if len(providers) != 3 {
		t.Fatalf("内置平台应有 3 项，实际 %d", len(providers))
	}
	// expectedPlatforms 按产品声明顺序保存三个稳定平台标识。
	expectedPlatforms := []string{Platform1688, PlatformPDDWholesale, PlatformYiwugo}
	// index 是清单位置；provider 是当前待验证的平台能力描述。
	for index, provider := range providers {
		if provider.Platform != expectedPlatforms[index] || !provider.ManualEnabled || provider.APIEnabled {
			t.Errorf("平台能力不符合仅手工接入约束: %+v", provider)
		}
	}

	// platformTests 保存大小写、首尾空白和非法枚举的判定用例。
	platformTests := []struct {
		// name 标识当前判定场景。
		name string
		// platform 是待归一化并检查的平台输入。
		platform string
		// want 是平台是否受支持的预期结果。
		want bool
	}{
		{name: "数字平台", platform: Platform1688, want: true},
		{name: "大写与空白", platform: "  PDD_WHOLESALE  ", want: true},
		{name: "换行空白", platform: "\tyiwugo\n", want: true},
		{name: "空平台", platform: " ", want: false},
		{name: "未知平台", platform: "unknown", want: false},
	}
	// testCase 保存当前平台判定输入与预期。
	for _, testCase := range platformTests {
		// got 保存平台枚举校验的实际结果。
		got := IsSupportedPlatform(testCase.platform)
		if got != testCase.want {
			t.Errorf("%s: IsSupportedPlatform(%q)=%v，期望 %v", testCase.name, testCase.platform, got, testCase.want)
		}
	}
}

// TestCreateOfferValidationExtra 覆盖录入前置校验、默认值、半自动模式及仓储错误透传。
func TestCreateOfferValidationExtra(t *testing.T) {
	// ctx 为所有离线服务调用提供根上下文。
	ctx := context.Background()
	// nilSvc 是故意缺失实例的接收者，用于验证未初始化保护。
	var nilSvc *SourcingService
	// err 保存当前校验或仓储调用的错误。
	_, err := nilSvc.CreateOffer(ctx, 1, extraValidCreateOfferInput())
	extraRequireError(t, err, ErrValidation)

	// svc 先使用 nil 仓储构造，验证必需依赖缺失时不会进入后续校验。
	svc := NewSourcingService(nil, nil, nil)
	_, err = svc.CreateOffer(ctx, 1, extraValidCreateOfferInput())
	extraRequireError(t, err, ErrValidation)

	// fixedNow 为成功写入提供固定 Unix 秒，避免时间断言波动。
	fixedNow := func() int64 { return 1700000000 }
	// repo 保存本组录入用例产生的内存货源。
	repo := newFakeSourcingRepo()
	svc = NewSourcingService(repo, nil, fixedNow)
	// input 是每个校验场景重置后使用的货源录入快照。
	input := extraValidCreateOfferInput()
	_, err = svc.CreateOffer(ctx, 0, input)
	extraRequireError(t, err, ErrValidation)

	input.Platform = " unsupported "
	_, err = svc.CreateOffer(ctx, 1, input)
	extraRequireError(t, err, ErrValidation)

	input = extraValidCreateOfferInput()
	input.SourceItemID = " \t "
	_, err = svc.CreateOffer(ctx, 1, input)
	extraRequireError(t, err, ErrValidation)

	input = extraValidCreateOfferInput()
	input.Title = "  "
	_, err = svc.CreateOffer(ctx, 1, input)
	extraRequireError(t, err, ErrValidation)

	input = extraValidCreateOfferInput()
	input.SourceURL = ""
	_, err = svc.CreateOffer(ctx, 1, input)
	extraRequireError(t, err, ErrValidation)

	input = extraValidCreateOfferInput()
	input.SourceURL = "http://[::1"
	_, err = svc.CreateOffer(ctx, 1, input)
	extraRequireError(t, err, ErrValidation)

	input = extraValidCreateOfferInput()
	input.CostCents = -1
	_, err = svc.CreateOffer(ctx, 1, input)
	extraRequireError(t, err, ErrValidation)

	input = extraValidCreateOfferInput()
	input.ShippingCents = -1
	_, err = svc.CreateOffer(ctx, 1, input)
	extraRequireError(t, err, ErrValidation)

	input = extraValidCreateOfferInput()
	input.MOQ = -1
	_, err = svc.CreateOffer(ctx, 1, input)
	extraRequireError(t, err, ErrValidation)

	input = extraValidCreateOfferInput()
	input.ImageIDs = []string{" ", "\t"}
	_, err = svc.CreateOffer(ctx, 1, input)
	extraRequireError(t, err, ErrValidation)

	input = extraValidCreateOfferInput()
	input.ImportMode = "automatic"
	_, err = svc.CreateOffer(ctx, 1, input)
	extraRequireError(t, err, ErrValidation)

	input = extraValidCreateOfferInput()
	input.Platform = " PDD_WHOLESALE "
	input.SourceItemID = " source-default "
	input.Title = " 默认模式商品 "
	input.SourceURL = " http://example.com/default "
	input.SKUs = []string{" 红色 ", "", "红色", " 蓝色 "}
	input.ImageIDs = []string{" image-1 ", " ", "image-1"}
	input.Notes = " 普通备注 "
	// created 保存默认录入模式成功落库后的完整货源；createErr 保存新增结果错误。
	created, createErr := svc.CreateOffer(ctx, 1, input)
	if createErr != nil {
		t.Fatalf("默认模式录入失败: %v", createErr)
	}
	if created.Platform != PlatformPDDWholesale || created.SourceItemID != "source-default" || created.Title != "默认模式商品" {
		t.Fatalf("录入字段归一化异常: %+v", created)
	}
	if created.SourceURL != "http://example.com/default" || created.MOQ != 1 || created.ImportMode != ImportModeManual {
		t.Fatalf("链接或默认值异常: %+v", created)
	}
	if !reflect.DeepEqual(created.SKUs, []string{"红色", "蓝色"}) || !reflect.DeepEqual(created.ImageIDs, []string{"image-1"}) {
		t.Fatalf("规格或图片去空去重异常: skus=%v images=%v", created.SKUs, created.ImageIDs)
	}
	if created.Status != OfferStatusActive || created.Notes != "普通备注" || created.CreatedAtUnix != 1700000000 || created.UpdatedAtUnix != 1700000000 {
		t.Fatalf("状态、备注或时间戳异常: %+v", created)
	}

	input = extraValidCreateOfferInput()
	input.SourceItemID = "source-semi"
	input.MOQ = 2
	input.ImportMode = " Semi_Auto "
	created, createErr = svc.CreateOffer(ctx, 1, input)
	if createErr != nil || created.ImportMode != ImportModeSemiAuto || created.MOQ != 2 {
		t.Fatalf("半自动模式应合法保留: offer=%+v err=%v", created, createErr)
	}

	// createSentinel 标识新增货源时由仓储层返回的可识别失败。
	createSentinel := errors.New("create offer repository failure")
	// failingRepo 只拦截新增方法，其余方法仍由内层内存仓储提供。
	failingRepo := &extraSourcingRepo{SourcingRepository: newFakeSourcingRepo(), createOfferErr: createSentinel}
	svc = NewSourcingService(failingRepo, nil, fixedNow)
	_, err = svc.CreateOffer(ctx, 1, extraValidCreateOfferInput())
	extraRequireError(t, err, createSentinel)
}

// TestGetAndListOffersExtra 验证单条读取、列表过滤归一化及两类仓储错误透传。
func TestGetAndListOffersExtra(t *testing.T) {
	// ctx 为查询用例提供离线根上下文。
	ctx := context.Background()
	// repo 保存不同用户、平台和状态的内存货源，用于验证过滤条件。
	repo := newFakeSourcingRepo()
	repo.offers[1] = extraActiveOffer()
	// archivedOffer 是同一用户的归档货源，平台与启用货源不同。
	archivedOffer := extraActiveOffer()
	archivedOffer.ID = 2
	archivedOffer.Platform = PlatformYiwugo
	archivedOffer.Status = OfferStatusArchived
	repo.offers[2] = archivedOffer
	// otherUserOffer 用于确认列表不会跨用户泄露记录。
	otherUserOffer := extraActiveOffer()
	otherUserOffer.ID = 3
	otherUserOffer.UserID = 2
	repo.offers[3] = otherUserOffer
	// svc 使用默认时钟即可执行只读查询。
	svc := NewSourcingService(repo, nil, nil)

	// err 保存当前查询失败。
	_, err := svc.GetOffer(ctx, 0, 1)
	extraRequireError(t, err, ErrValidation)
	_, err = svc.GetOffer(ctx, 1, 0)
	extraRequireError(t, err, ErrValidation)
	// offer 保存归属校验通过后的单条货源；err 复用查询错误变量。
	offer, err := svc.GetOffer(ctx, 1, 1)
	if err != nil || offer.ID != 1 {
		t.Fatalf("GetOffer 正常路径异常: offer=%+v err=%v", offer, err)
	}

	_, err = svc.ListOffers(ctx, 0, "", "", 10)
	extraRequireError(t, err, ErrValidation)
	_, err = svc.ListOffers(ctx, 1, "unknown", "", 10)
	extraRequireError(t, err, ErrValidation)
	_, err = svc.ListOffers(ctx, 1, "", "unknown", 10)
	extraRequireError(t, err, ErrValidation)
	// offers 保存归一化平台和状态过滤后的结果；listErr 保存列表查询错误。
	offers, listErr := svc.ListOffers(ctx, 1, " 1688 ", " ACTIVE ", 10)
	if listErr != nil || len(offers) != 1 || offers[0].ID != 1 {
		t.Fatalf("货源过滤结果异常: offers=%+v err=%v", offers, listErr)
	}
	offers, listErr = svc.ListOffers(ctx, 1, "", "", 10)
	if listErr != nil || len(offers) != 2 {
		t.Fatalf("空过滤条件应仅返回本人两项货源: offers=%+v err=%v", offers, listErr)
	}
	offers, listErr = svc.ListOffers(ctx, 1, " YIWUGO ", "archived", 10)
	if listErr != nil || len(offers) != 1 || offers[0].ID != 2 {
		t.Fatalf("归档货源过滤结果异常: offers=%+v err=%v", offers, listErr)
	}

	// getSentinel 标识单条货源仓储故障。
	getSentinel := errors.New("get offer repository failure")
	// listSentinel 标识货源列表仓储故障。
	listSentinel := errors.New("list offers repository failure")
	// failingRepo 同时注入单条和列表读取错误，两个入口应原样透传各自错误。
	failingRepo := &extraSourcingRepo{SourcingRepository: repo, getOfferErr: getSentinel, listOffersErr: listSentinel}
	svc = NewSourcingService(failingRepo, nil, nil)
	_, err = svc.GetOffer(ctx, 1, 1)
	extraRequireError(t, err, getSentinel)
	_, err = svc.ListOffers(ctx, 1, "", "", 10)
	extraRequireError(t, err, listSentinel)
}

// TestUpdateOfferAllFieldsExtra 覆盖所有局部更新字段、保留原值语义、校验失败和仓储失败。
func TestUpdateOfferAllFieldsExtra(t *testing.T) {
	// ctx 为更新用例提供根上下文。
	ctx := context.Background()
	// repo 保存一份可直接修改的启用货源快照。
	repo := newFakeSourcingRepo()
	repo.offers[1] = extraActiveOffer()
	// fixedNow 为更新后的 Unix 秒提供确定值。
	fixedNow := func() int64 { return 1700000200 }
	// svc 是连接内存仓储的货源更新服务。
	svc := NewSourcingService(repo, nil, fixedNow)

	// err 保存当前参数或查询校验错误。
	_, err := svc.UpdateOffer(ctx, 0, 1, UpdateOfferInput{})
	extraRequireError(t, err, ErrValidation)
	_, err = svc.UpdateOffer(ctx, 1, 0, UpdateOfferInput{})
	extraRequireError(t, err, ErrValidation)

	// updated 保存所有字段同时覆盖后的货源快照；err 保存更新结果错误。
	updated, err := svc.UpdateOffer(ctx, 1, 1, UpdateOfferInput{
		Title:            extraStringPtr(" 新标题 同款 "),
		SourceURL:        extraStringPtr(" https://example.com/new "),
		CostCents:        extraInt64Ptr(2000),
		ShippingCents:    extraInt64Ptr(300),
		MOQ:              extraInt64Ptr(3),
		SKUs:             []string{" 红色 ", "红色", " 蓝色 "},
		SKUsProvided:     true,
		ImageIDs:         []string{" new-image ", "new-image"},
		ImageIDsProvided: true,
		Status:           extraStringPtr(" ARCHIVED "),
		Notes:            extraStringPtr(" 预售 "),
	})
	if err != nil {
		t.Fatalf("全字段更新失败: %v", err)
	}
	if updated.Title != "新标题 同款" || updated.SourceURL != "https://example.com/new" || updated.CostCents != 2000 || updated.ShippingCents != 300 || updated.MOQ != 3 {
		t.Fatalf("文本或金额字段更新异常: %+v", updated)
	}
	if !reflect.DeepEqual(updated.SKUs, []string{"红色", "蓝色"}) || !reflect.DeepEqual(updated.ImageIDs, []string{"new-image"}) {
		t.Fatalf("更新后的规格或图片异常: skus=%v images=%v", updated.SKUs, updated.ImageIDs)
	}
	if updated.Status != OfferStatusArchived || updated.Notes != "预售" || updated.UpdatedAtUnix != 1700000200 || updated.CreatedAtUnix != 1600000000 {
		t.Fatalf("状态、备注或时间字段更新异常: %+v", updated)
	}
	// expectedRisks 按规则声明顺序保存标题和备注触发的两类风险。
	expectedRisks := []string{"brand_ip_review", "presale_delay"}
	if !reflect.DeepEqual(updated.RiskFlags, expectedRisks) {
		t.Fatalf("更新后风险标记未重算: got=%v want=%v", updated.RiskFlags, expectedRisks)
	}

	// unchanged 使用空更新输入验证 nil 指针和未声明切片均保留原值。
	unchanged, err := svc.UpdateOffer(ctx, 1, 1, UpdateOfferInput{})
	if err != nil || !reflect.DeepEqual(unchanged.SKUs, updated.SKUs) || !reflect.DeepEqual(unchanged.ImageIDs, updated.ImageIDs) || unchanged.Title != updated.Title {
		t.Fatalf("空更新不应清除既有字段: before=%+v after=%+v err=%v", updated, unchanged, err)
	}

	// invalidTests 逐项触发局部更新中的字段校验拒绝分支。
	invalidTests := []struct {
		// name 标识当前非法字段场景。
		name string
		// input 是只包含一个非法覆盖字段的更新输入。
		input UpdateOfferInput
	}{
		{name: "空标题", input: UpdateOfferInput{Title: extraStringPtr(" ")}},
		{name: "非法链接", input: UpdateOfferInput{SourceURL: extraStringPtr("http://[::1")}},
		{name: "负进价", input: UpdateOfferInput{CostCents: extraInt64Ptr(-1)}},
		{name: "负运费", input: UpdateOfferInput{ShippingCents: extraInt64Ptr(-1)}},
		{name: "零起批量", input: UpdateOfferInput{MOQ: extraInt64Ptr(0)}},
		{name: "清空图片", input: UpdateOfferInput{ImageIDs: []string{" "}, ImageIDsProvided: true}},
		{name: "非法状态", input: UpdateOfferInput{Status: extraStringPtr("deleted")}},
	}
	// testCase 保存当前待执行的非法更新输入。
	for _, testCase := range invalidTests {
		// updateErr 保存当前非法字段触发的校验错误。
		_, updateErr := svc.UpdateOffer(ctx, 1, 1, testCase.input)
		if !errors.Is(updateErr, ErrValidation) {
			t.Errorf("%s: 期望 ErrValidation，实际 %v", testCase.name, updateErr)
		}
	}

	// getSentinel 标识更新前读取货源失败。
	getSentinel := errors.New("update get offer failure")
	// getRepo 只让更新前读取失败，确保不会继续写库。
	getRepo := &extraSourcingRepo{SourcingRepository: repo, getOfferErr: getSentinel}
	svc = NewSourcingService(getRepo, nil, fixedNow)
	_, err = svc.UpdateOffer(ctx, 1, 1, UpdateOfferInput{})
	extraRequireError(t, err, getSentinel)

	// updateSentinel 标识全部校验通过后由最终写入步骤返回的失败。
	updateSentinel := errors.New("update offer repository failure")
	// updateRepo 允许读取原记录，但拦截最终更新。
	updateRepo := &extraSourcingRepo{SourcingRepository: repo, updateOfferErr: updateSentinel}
	svc = NewSourcingService(updateRepo, nil, fixedNow)
	_, err = svc.UpdateOffer(ctx, 1, 1, UpdateOfferInput{})
	extraRequireError(t, err, updateSentinel)
}

// TestBindListingValidationAndDefaultsExtra 覆盖归属、归档、价格覆盖、启停默认值和写入错误。
func TestBindListingValidationAndDefaultsExtra(t *testing.T) {
	// ctx 为绑定用例提供根上下文。
	ctx := context.Background()
	// repo 保存启用与归档两份货源，用于不同阶段校验。
	repo := newFakeSourcingRepo()
	repo.offers[1] = extraActiveOffer()
	// archivedOffer 保存不可再绑定直发商品的归档货源。
	archivedOffer := extraActiveOffer()
	archivedOffer.ID = 2
	archivedOffer.SourceItemID = "source-archived"
	archivedOffer.Status = OfferStatusArchived
	repo.offers[2] = archivedOffer
	// fixedNow 为直发映射创建和更新时间提供固定值。
	fixedNow := func() int64 { return 1700000300 }
	// svc 默认不配置归属校验器，以覆盖可选项为 nil 的绑定路径。
	svc := NewSourcingService(repo, nil, fixedNow)
	// validInput 保存可通过业务校验的虚构绑定参数。
	validInput := BindListingInput{CookieID: "acc-1", ItemID: "item-1", SalePriceCents: 5000}

	// err 保存当前绑定校验或仓储错误。
	_, err := svc.BindListing(ctx, 0, 1, validInput)
	extraRequireError(t, err, ErrValidation)
	_, err = svc.BindListing(ctx, 1, 0, validInput)
	extraRequireError(t, err, ErrValidation)
	_, err = svc.BindListing(ctx, 1, 2, validInput)
	extraRequireError(t, err, ErrValidation)

	validInput.CookieID = " "
	_, err = svc.BindListing(ctx, 1, 1, validInput)
	extraRequireError(t, err, ErrValidation)
	validInput = BindListingInput{CookieID: "acc-1", ItemID: " ", SalePriceCents: 5000}
	_, err = svc.BindListing(ctx, 1, 1, validInput)
	extraRequireError(t, err, ErrValidation)

	validInput = BindListingInput{CookieID: "acc-1", ItemID: "item-1", SalePriceCents: -1}
	_, err = svc.BindListing(ctx, 1, 1, validInput)
	extraRequireError(t, err, ErrValidation)
	validInput = BindListingInput{CookieID: "acc-1", ItemID: "item-1", SalePriceCents: 5000, CostCents: extraInt64Ptr(-1)}
	_, err = svc.BindListing(ctx, 1, 1, validInput)
	extraRequireError(t, err, ErrValidation)
	validInput = BindListingInput{CookieID: "acc-1", ItemID: "item-1", SalePriceCents: 5000, ShippingCents: extraInt64Ptr(-1)}
	_, err = svc.BindListing(ctx, 1, 1, validInput)
	extraRequireError(t, err, ErrValidation)

	// ownerSentinel 标识账号归属查询依赖失败。
	ownerSentinel := errors.New("owner checker failure")
	svc = NewSourcingService(repo, extraOwnerChecker{err: ownerSentinel}, fixedNow)
	_, err = svc.BindListing(ctx, 1, 1, BindListingInput{CookieID: "acc-1", ItemID: "item-1"})
	extraRequireError(t, err, ownerSentinel)
	svc = NewSourcingService(repo, extraOwnerChecker{owned: false}, fixedNow)
	_, err = svc.BindListing(ctx, 1, 1, BindListingInput{CookieID: "acc-1", ItemID: "item-1"})
	extraRequireError(t, err, ErrNotFound)

	// getSentinel 标识绑定前读取货源失败。
	getSentinel := errors.New("bind get offer failure")
	// getRepo 在货源读取阶段注入失败。
	getRepo := &extraSourcingRepo{SourcingRepository: repo, getOfferErr: getSentinel}
	svc = NewSourcingService(getRepo, nil, fixedNow)
	_, err = svc.BindListing(ctx, 1, 1, BindListingInput{CookieID: "acc-1", ItemID: "item-1"})
	extraRequireError(t, err, getSentinel)

	// upsertSentinel 标识所有校验通过后直发映射写入失败。
	upsertSentinel := errors.New("upsert listing failure")
	// upsertRepo 只拦截最终映射写入。
	upsertRepo := &extraSourcingRepo{SourcingRepository: repo, upsertListingErr: upsertSentinel}
	svc = NewSourcingService(upsertRepo, nil, fixedNow)
	_, err = svc.BindListing(ctx, 1, 1, BindListingInput{CookieID: "acc-1", ItemID: "item-1"})
	extraRequireError(t, err, upsertSentinel)

	svc = NewSourcingService(repo, nil, fixedNow)
	// inherited 保存未提供价格覆盖时继承货源成本、运费并默认启用的映射。
	inherited, err := svc.BindListing(ctx, 1, 1, BindListingInput{
		CookieID:       " acc-1 ",
		ItemID:         " item-default ",
		SKULabel:       " 白色 ",
		SalePriceCents: 5000,
	})
	if err != nil {
		t.Fatalf("默认绑定失败: %v", err)
	}
	if inherited.CostCents != 1000 || inherited.ShippingCents != 200 || !inherited.Enabled {
		t.Fatalf("绑定默认继承值异常: %+v", inherited)
	}
	if inherited.CookieID != "acc-1" || inherited.ItemID != "item-default" || inherited.SKULabel != "白色" || inherited.CreatedAtUnix != 1700000300 || inherited.UpdatedAtUnix != 1700000300 {
		t.Fatalf("绑定字段归一化或时间戳异常: %+v", inherited)
	}

	svc = NewSourcingService(repo, extraOwnerChecker{owned: true}, fixedNow)
	// overridden 保存显式零成本、零运费和禁用状态，验证非 nil 指针不会走默认继承。
	overridden, err := svc.BindListing(ctx, 1, 1, BindListingInput{
		CookieID:       "acc-1",
		ItemID:         "item-disabled",
		SalePriceCents: 4000,
		CostCents:      extraInt64Ptr(0),
		ShippingCents:  extraInt64Ptr(0),
		Enabled:        extraBoolPtr(false),
	})
	if err != nil || overridden.CostCents != 0 || overridden.ShippingCents != 0 || overridden.Enabled {
		t.Fatalf("显式覆盖或禁用未生效: listing=%+v err=%v", overridden, err)
	}
}

// TestListDropshipListingsExtra 验证映射列表的用户校验、货源过滤和仓储错误透传。
func TestListDropshipListingsExtra(t *testing.T) {
	// ctx 为映射列表查询提供根上下文。
	ctx := context.Background()
	// repo 保存不同用户和货源的直发映射。
	repo := newFakeSourcingRepo()
	repo.listings["acc-1:item-1"] = DropshipListing{ID: 1, UserID: 1, OfferID: 7, CookieID: "acc-1", ItemID: "item-1"}
	repo.listings["acc-1:item-2"] = DropshipListing{ID: 2, UserID: 1, OfferID: 8, CookieID: "acc-1", ItemID: "item-2"}
	repo.listings["acc-2:item-3"] = DropshipListing{ID: 3, UserID: 2, OfferID: 7, CookieID: "acc-2", ItemID: "item-3"}
	// svc 是只读映射查询服务。
	svc := NewSourcingService(repo, nil, nil)
	// err 保存用户校验错误。
	_, err := svc.ListDropshipListings(ctx, 0, 0, 10)
	extraRequireError(t, err, ErrValidation)
	// listings 保存本人且属于指定货源的映射；err 保存查询结果错误。
	listings, err := svc.ListDropshipListings(ctx, 1, 7, 10)
	if err != nil || len(listings) != 1 || listings[0].ID != 1 {
		t.Fatalf("直发映射过滤异常: listings=%+v err=%v", listings, err)
	}
	listings, err = svc.ListDropshipListings(ctx, 1, 0, 10)
	if err != nil || len(listings) != 2 {
		t.Fatalf("不过滤货源时应返回本人两项映射: listings=%+v err=%v", listings, err)
	}

	// listSentinel 标识映射列表仓储故障。
	listSentinel := errors.New("list dropship listings failure")
	// failingRepo 只注入映射列表查询错误。
	failingRepo := &extraSourcingRepo{SourcingRepository: repo, listListingsErr: listSentinel}
	svc = NewSourcingService(failingRepo, nil, nil)
	_, err = svc.ListDropshipListings(ctx, 1, 0, 10)
	extraRequireError(t, err, listSentinel)
}

// TestStringListAndSourceURLHelpersExtra 覆盖链接解析、切片去空去重及 JSON 编解码回退。
func TestStringListAndSourceURLHelpersExtra(t *testing.T) {
	// urlTests 保存空输入、解析失败、协议与主机校验及合法链接用例。
	urlTests := []struct {
		// name 标识当前链接校验场景。
		name string
		// raw 是待清洗和解析的原始链接。
		raw string
		// want 是合法链接去空白后的预期文本。
		want string
		// wantErr 指示该输入是否必须返回参数校验错误。
		wantErr bool
	}{
		{name: "空串", raw: "  ", wantErr: true},
		{name: "解析失败", raw: "http://[::1", wantErr: true},
		{name: "非法协议", raw: "javascript:alert(1)", wantErr: true},
		{name: "缺少主机", raw: "https:///path", wantErr: true},
		{name: "HTTPS 合法", raw: " https://example.com/a ", want: "https://example.com/a"},
		{name: "HTTP 合法", raw: "http://example.com/a", want: "http://example.com/a"},
	}
	// testCase 保存当前 URL 校验输入与预期。
	for _, testCase := range urlTests {
		// got 保存归一化链接；err 保存解析或协议校验错误。
		got, err := validateSourceURL(testCase.raw)
		if testCase.wantErr {
			if !errors.Is(err, ErrValidation) {
				t.Errorf("%s: 期望 ErrValidation，实际 %v", testCase.name, err)
			}
			continue
		}
		if err != nil || got != testCase.want {
			t.Errorf("%s: got=%q err=%v，期望 %q", testCase.name, got, err, testCase.want)
		}
	}

	// compacted 保存保留首次出现顺序的去空去重结果。
	compacted := compactNonEmpty([]string{" a ", "", "b", "a", " b "})
	if !reflect.DeepEqual(compacted, []string{"a", "b"}) {
		t.Fatalf("compactNonEmpty 结果异常: %v", compacted)
	}
	// emptyCompacted 验证 nil 输入也返回可安全序列化的非 nil 空切片。
	emptyCompacted := compactNonEmpty(nil)
	if emptyCompacted == nil || len(emptyCompacted) != 0 {
		t.Fatalf("nil 输入应返回非 nil 空切片: %#v", emptyCompacted)
	}

	// encoded 保存字符串列表的稳定 JSON 数组文本。
	encoded := EncodeStringListJSON([]string{" a ", "a", "b", " "})
	if encoded != `["a","b"]` {
		t.Fatalf("EncodeStringListJSON 结果异常: %s", encoded)
	}
	// got 保存 nil 字符串列表编码后的 JSON 文本。
	if got := EncodeStringListJSON(nil); got != "[]" {
		t.Fatalf("nil 列表应编码为 []，实际 %s", got)
	}

	// decodeTests 保存空串、null、非法 JSON 和正常清洗的解码用例。
	decodeTests := []struct {
		// name 标识当前 JSON 解码场景。
		name string
		// raw 是持久化字段中可能出现的 JSON 文本。
		raw string
		// want 是解码并去空去重后的预期字符串列表。
		want []string
	}{
		{name: "空串", raw: " ", want: []string{}},
		{name: "null", raw: "null", want: []string{}},
		{name: "非法 JSON", raw: "not-json", want: []string{}},
		{name: "类型错误", raw: `{}`, want: []string{}},
		{name: "正常清洗", raw: `[" a ","","a","b"]`, want: []string{"a", "b"}},
	}
	// testCase 保存当前字符串列表解码输入与预期。
	for _, testCase := range decodeTests {
		// got 保存解码结果，所有回退路径也必须返回非 nil 空切片。
		got := DecodeStringListJSON(testCase.raw)
		if got == nil || !reflect.DeepEqual(got, testCase.want) {
			t.Errorf("%s: got=%#v want=%#v", testCase.name, got, testCase.want)
		}
	}
}

// TestDetectOfferRiskFlagsAllRulesExtra 验证全部风险规则、规则内去重及无命中空列表。
func TestDetectOfferRiskFlagsAllRulesExtra(t *testing.T) {
	// flags 同时从标题、规格和备注命中五类规则，同款与平替只能生成一个品牌标记。
	flags := DetectOfferRiskFlags("同款 平替 A货", []string{"保健品", "预售"}, "网盘")
	// expected 按生产规则声明顺序列出全部风险标记。
	expected := []string{"brand_ip_review", "counterfeit_risk", "medical_or_food", "presale_delay", "virtual_mismatch"}
	if !reflect.DeepEqual(flags, expected) {
		t.Fatalf("风险规则覆盖或去重异常: got=%v want=%v", flags, expected)
	}
	// noFlags 验证普通文本返回非 nil 空切片，便于 JSON 稳定编码。
	noFlags := DetectOfferRiskFlags("普通水杯", []string{"白色"}, "现货")
	if noFlags == nil || len(noFlags) != 0 {
		t.Fatalf("无风险文本应返回非 nil 空切片: %#v", noFlags)
	}
}
