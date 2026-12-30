package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// errFakeDraftStorage 是模拟草稿仓储故障的固定错误。
var errFakeDraftStorage = errors.New("模拟草稿仓储故障")

// errFakePurchaseStorage 是模拟采购台账仓储故障的固定错误。
var errFakePurchaseStorage = errors.New("模拟采购台账仓储故障")

// TestCreateDraftPropagatesStorageErrors 验证草稿写入故障与写稿输入读取故障如实向上传播。
func TestCreateDraftPropagatesStorageErrors(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()

	// t.Run 以「草稿写入失败」为子测试名。
	t.Run("草稿写入失败", func(t *testing.T) {
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, drafts, _, _, purchaseID := newDraftFixture(t, nil, nil)
		drafts.createErr = errFakeDraftStorage
		// _, err 保存草稿生成的失败原因；必须包装仓储错误而不是吞掉。
		_, err := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if !errors.Is(err, errFakeDraftStorage) {
			t.Fatalf("草稿写入故障必须如实传播: %v", err)
		}
	})

	// t.Run 以「采购单读取失败」为子测试名。
	t.Run("采购单读取失败", func(t *testing.T) {
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, _, purchases, _, purchaseID := newDraftFixture(t, nil, nil)
		purchases.getErr = errFakePurchaseStorage
		// _, err 保存草稿生成的失败原因。
		_, err := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if !errors.Is(err, errFakePurchaseStorage) {
			t.Fatalf("采购单读取故障必须如实传播: %v", err)
		}
	})

	// t.Run 以「验货记录读取失败」为子测试名。
	t.Run("验货记录读取失败", func(t *testing.T) {
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, drafts, _, inspections, purchaseID := newDraftFixture(t, nil, nil)
		inspections.latestErr = errFakePurchaseStorage
		// beforeCalls 记录本次提交前的草稿写入次数。
		beforeCalls := drafts.createCalls
		// _, err 保存草稿生成的失败原因；门禁读取失败不得放行。
		_, err := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if !errors.Is(err, errFakePurchaseStorage) {
			t.Fatalf("验货读取故障必须如实传播: %v", err)
		}
		if drafts.createCalls != beforeCalls {
			t.Fatal("门禁读取失败时不得落库")
		}
	})
}

// TestUpdateDraftRejectsAndPropagates 验证编辑草稿的读取失败、门禁失败、校验失败与写入失败。
func TestUpdateDraftRejectsAndPropagates(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()

	// t.Run 以「草稿读取失败」为子测试名。
	t.Run("草稿读取失败", func(t *testing.T) {
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, drafts, _, _, purchaseID := newDraftFixture(t, nil, nil)
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		drafts.getErr = errFakeDraftStorage
		// _, err 保存编辑的失败原因。
		if _, err := service.UpdateDraft(ctx, 1, created.ID, validDraftInput()); !errors.Is(err, errFakeDraftStorage) {
			t.Fatalf("草稿读取故障必须如实传播: %v", err)
		}
	})

	// t.Run 以「草稿不存在」为子测试名。
	t.Run("草稿不存在", func(t *testing.T) {
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, _, _, _, _ := newDraftFixture(t, nil, nil)
		// _, err 保存编辑的失败原因；必须命中 ErrDraftNotFound。
		if _, err := service.UpdateDraft(ctx, 1, 9999, validDraftInput()); !errors.Is(err, ErrDraftNotFound) {
			t.Fatalf("不存在的草稿必须返回 ErrDraftNotFound: %v", err)
		}
	})

	// t.Run 以「验货门禁失败」为子测试名。
	t.Run("验货门禁失败", func(t *testing.T) {
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, _, _, inspections, purchaseID := newDraftFixture(t, nil, nil)
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		// _, failErr 保存追加不通过结论的失败原因；编辑时结论反转必须被拒。
		if _, failErr := inspections.Create(ctx, Inspection{UserID: 1, PurchaseID: purchaseID, Result: "fail"}); failErr != nil {
			t.Fatalf("追加不通过结论: %v", failErr)
		}
		// _, err 保存编辑的失败原因；必须命中 ErrInspectionNotPassed。
		if _, err := service.UpdateDraft(ctx, 1, created.ID, validDraftInput()); !errors.Is(err, ErrInspectionNotPassed) {
			t.Fatalf("编辑必须重新过验货门禁: %v", err)
		}
	})

	// t.Run 以「字段校验失败」为子测试名。
	t.Run("字段校验失败", func(t *testing.T) {
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, drafts, _, _, purchaseID := newDraftFixture(t, nil, nil)
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		// invalidInput 是缺类目的编辑输入。
		invalidInput := validDraftInput()
		invalidInput.CatID = ""
		// beforeCalls 记录本次提交前的草稿写入次数。
		beforeCalls := drafts.updateCalls
		// _, err 保存编辑的失败原因；必须返回输入校验错误且不写库。
		_, err := service.UpdateDraft(ctx, 1, created.ID, invalidInput)
		// validationErr 保存按输入校验错误断言的结果。
		var validationErr *ValidationError
		if !errors.As(err, &validationErr) {
			t.Fatalf("必须返回输入校验错误: %v", err)
		}
		if drafts.updateCalls != beforeCalls {
			t.Fatal("校验失败时不得写库")
		}
	})

	// t.Run 以「写入失败」为子测试名。
	t.Run("写入失败", func(t *testing.T) {
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, drafts, _, _, purchaseID := newDraftFixture(t, nil, nil)
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		drafts.updateErr = errFakeDraftStorage
		// _, err 保存编辑的失败原因。
		if _, err := service.UpdateDraft(ctx, 1, created.ID, validDraftInput()); !errors.Is(err, errFakeDraftStorage) {
			t.Fatalf("草稿写入故障必须如实传播: %v", err)
		}
	})
}

// TestDeleteDraftRejectsAndPropagates 验证删除草稿的读取失败、不存在与写入失败。
func TestDeleteDraftRejectsAndPropagates(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()

	// t.Run 以「草稿读取失败」为子测试名。
	t.Run("草稿读取失败", func(t *testing.T) {
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, drafts, _, _, purchaseID := newDraftFixture(t, nil, nil)
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		drafts.getErr = errFakeDraftStorage
		// err 保存删除的失败原因。
		if err := service.DeleteDraft(ctx, 1, created.ID); !errors.Is(err, errFakeDraftStorage) {
			t.Fatalf("草稿读取故障必须如实传播: %v", err)
		}
	})

	// t.Run 以「草稿不存在」为子测试名。
	t.Run("草稿不存在", func(t *testing.T) {
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, _, _, _, _ := newDraftFixture(t, nil, nil)
		// err 保存删除的失败原因；必须命中 ErrDraftNotFound。
		if err := service.DeleteDraft(ctx, 1, 9999); !errors.Is(err, ErrDraftNotFound) {
			t.Fatalf("不存在的草稿必须返回 ErrDraftNotFound: %v", err)
		}
	})

	// t.Run 以「删除写入失败」为子测试名。
	t.Run("删除写入失败", func(t *testing.T) {
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, drafts, _, _, purchaseID := newDraftFixture(t, nil, nil)
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		drafts.deleteErr = errFakeDraftStorage
		// err 保存删除的失败原因。
		if err := service.DeleteDraft(ctx, 1, created.ID); !errors.Is(err, errFakeDraftStorage) {
			t.Fatalf("删除故障必须如实传播: %v", err)
		}
	})
}

// TestPublishDraftErrorPaths 验证发布路径的读取失败、标记不确定失败、采购单读取与回写失败。
func TestPublishDraftErrorPaths(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()

	// t.Run 以「草稿读取失败」为子测试名。
	t.Run("草稿读取失败", func(t *testing.T) {
		// publisher 是返回固定结果的发布端口。
		publisher := &fakeDraftPublisher{result: DraftPublishResult{ItemID: "item-1"}}
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, drafts, _, _, purchaseID := newDraftFixture(t, nil, publisher)
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		drafts.getErr = errFakeDraftStorage
		// _, err 保存发布的失败原因。
		if _, err := service.PublishDraft(ctx, 1, created.ID); !errors.Is(err, errFakeDraftStorage) {
			t.Fatalf("草稿读取故障必须如实传播: %v", err)
		}
		if publisher.calls != 0 {
			t.Fatal("读取失败不得触达平台发布端口")
		}
	})

	// t.Run 以「平台返回普通错误」为子测试名。
	t.Run("平台返回普通错误", func(t *testing.T) {
		// publishErr 是平台返回的普通失败原因；不属于不确定结果。
		publishErr := errors.New("平台拒绝了发布请求")
		// publisher 是固定返回普通错误的发布端口。
		publisher := &fakeDraftPublisher{err: publishErr}
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, _, _, _, purchaseID := newDraftFixture(t, nil, publisher)
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		// _, err 保存发布的失败原因；普通失败必须原样传播。
		if _, err := service.PublishDraft(ctx, 1, created.ID); !errors.Is(err, publishErr) {
			t.Fatalf("平台普通失败必须原样传播: %v", err)
		}
		// after、afterErr 保存失败后的草稿与读取失败原因；普通失败不得锁定草稿。
		after, afterErr := service.GetDraft(ctx, 1, created.ID)
		if afterErr != nil || after.Status != draftStatusDraft {
			t.Fatalf("平台普通失败不得锁定草稿: %+v err=%v", after, afterErr)
		}
	})

	// t.Run 以「标记不确定失败」为子测试名。
	t.Run("标记不确定失败", func(t *testing.T) {
		// publisher 是固定返回不确定错误的发布端口。
		publisher := &fakeDraftPublisher{err: ErrDraftPublishUncertain}
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, drafts, _, _, purchaseID := newDraftFixture(t, nil, publisher)
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		drafts.updateErr = errFakeDraftStorage
		// _, err 保存发布的失败原因；标记失败时仍然必须回传不确定错误，禁止调用方重试。
		_, err := service.PublishDraft(ctx, 1, created.ID)
		if !errors.Is(err, ErrDraftPublishUncertain) {
			t.Fatalf("标记失败时必须仍然回传不确定错误: %v", err)
		}
		if !strings.Contains(err.Error(), "标记草稿状态失败") {
			t.Fatalf("错误消息必须说明标记失败: %v", err)
		}
	})

	// t.Run 以「采购单读取失败」为子测试名。
	t.Run("采购单读取失败", func(t *testing.T) {
		// publisher 是返回固定结果的发布端口。
		publisher := &fakeDraftPublisher{result: DraftPublishResult{ItemID: "item-1"}}
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, _, purchases, _, purchaseID := newDraftFixture(t, nil, publisher)
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		purchases.getErr = errFakePurchaseStorage
		// _, err 保存发布的失败原因；平台已成功，必须返回可安全重试错误。
		_, err := service.PublishDraft(ctx, 1, created.ID)
		if !errors.Is(err, errFakePurchaseStorage) || !strings.Contains(err.Error(), "可安全重试") {
			t.Fatalf("采购单读取失败必须返回可安全重试错误: %v", err)
		}
		if errors.Is(err, ErrDraftPublishUncertain) {
			t.Fatalf("本地收口失败不得被标记为不确定: %v", err)
		}
	})

	// t.Run 以「采购单回写失败」为子测试名。
	t.Run("采购单回写失败", func(t *testing.T) {
		// publisher 是返回固定结果的发布端口。
		publisher := &fakeDraftPublisher{result: DraftPublishResult{ItemID: "item-1"}}
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, _, purchases, _, purchaseID := newDraftFixture(t, nil, publisher)
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		purchases.updateErr = errFakePurchaseStorage
		// _, err 保存发布的失败原因；平台已成功，必须返回可安全重试错误。
		_, err := service.PublishDraft(ctx, 1, created.ID)
		if !errors.Is(err, errFakePurchaseStorage) || !strings.Contains(err.Error(), "可安全重试") {
			t.Fatalf("采购单回写失败必须返回可安全重试错误: %v", err)
		}
		if errors.Is(err, ErrDraftPublishUncertain) {
			t.Fatalf("本地收口失败不得被标记为不确定: %v", err)
		}
	})
}

// TestListInspectionsPropagatesPurchaseNotFound 验证列出验货记录时采购单不存在返回 ErrPurchaseNotFound。
func TestListInspectionsPropagatesPurchaseNotFound(t *testing.T) {
	// purchases、repo 是内存版采购台账与验货仓储。
	purchases, repo := newFakePurchaseRepository(), newFakeInspectionRepository()
	// service、serviceErr 是验货服务及其构造错误。
	service, serviceErr := NewInspectionService(repo, purchases, newFakeInspectionImageOwnership())
	if serviceErr != nil {
		t.Fatalf("NewInspectionService: %v", serviceErr)
	}
	// _, err 保存列出验货记录的失败原因；采购单不存在时必须命中 ErrPurchaseNotFound。
	if _, err := service.ListInspections(context.Background(), 1, 9999); !errors.Is(err, ErrPurchaseNotFound) {
		t.Fatalf("采购单不存在必须返回 ErrPurchaseNotFound: %v", err)
	}
	// _, addErr 保存追加验货记录的失败原因；采购单不存在时同样必须命中 ErrPurchaseNotFound。
	if _, addErr := service.AddInspection(context.Background(), 1, 9999, Inspection{Result: inspectionResultPass}); !errors.Is(addErr, ErrPurchaseNotFound) {
		t.Fatalf("采购单不存在必须返回 ErrPurchaseNotFound: %v", addErr)
	}
	if repo.createCalls != 0 {
		t.Fatal("采购单不存在时不得落库")
	}
}

// TestAddInspectionPropagatesStorageError 验证验货写入故障如实向上传播。
func TestAddInspectionPropagatesStorageError(t *testing.T) {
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
	repo.createErr = errFakeDraftStorage
	// _, err 保存追加验货记录的失败原因。
	if _, err := service.AddInspection(context.Background(), 1, purchaseID, Inspection{Result: inspectionResultPass}); !errors.Is(err, errFakeDraftStorage) {
		t.Fatalf("验货写入故障必须如实传播: %v", err)
	}
}

// TestBuildDraftPublishInputRejectsIncompleteCategory 验证发布入参组装阶段类目三字段缺一即拒绝。
func TestBuildDraftPublishInputRejectsIncompleteCategory(t *testing.T) {
	// draft 是类目齐全、发货地与实拍图都齐备的草稿；每个用例只改写类目字段。
	draft := validDraftInput()
	draft.ID = 1
	draft.Status = draftStatusDraft
	// cases 保存每个用例要清空的类目字段。
	cases := []struct {
		// name 是用例名称。
		name string
		// mutate 按用例清空一个类目字段。
		mutate func(*Draft)
	}{
		{name: "缺类目主键", mutate: func(d *Draft) { d.CatID = "" }},
		{name: "缺类目名称", mutate: func(d *Draft) { d.CatName = "" }},
		{name: "缺频道类目主键", mutate: func(d *Draft) { d.ChannelCatID = "" }},
	}
	// testCase 是当前遍历到的用例。
	for _, testCase := range cases {
		// t.Run 以用例名称为子测试名。
		t.Run(testCase.name, func(t *testing.T) {
			// candidate 是按用例改写后的草稿副本。
			candidate := draft
			testCase.mutate(&candidate)
			// _, err 保存组装发布入参的失败原因；类目缺一即拒绝，不交给平台兜底。
			_, err := buildDraftPublishInput(1, candidate)
			if err == nil || !strings.Contains(err.Error(), "类目三项") {
				t.Fatalf("类目缺一必须被拒绝: %v", err)
			}
		})
	}
	// _, okErr 保存类目齐全时的组装结果；必须成功。
	if _, okErr := buildDraftPublishInput(1, draft); okErr != nil {
		t.Fatalf("类目齐全时必须组装成功: %v", okErr)
	}
}
