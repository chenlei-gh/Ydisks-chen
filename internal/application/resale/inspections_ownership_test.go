package resale

import (
	"context"
	"errors"
	"testing"
)

// 本文件覆盖验货录入的附图归属判定。
//
// 硬约束：验货记录只保存图片库主键，写入前必须确认这些主键真实存在且属于当前用户，
// 否则使用者可以填入他人的图片主键，把别人的实拍图挂到自己的验货记录上当作验货证据。

// errOwnershipReadFailed 是模拟归属判定底层读库失败的哨兵错误。
var errOwnershipReadFailed = errors.New("模拟图片归属判定读库失败")

// newInspectionOwnershipFixture 构造验货服务及其内存依赖，并返回服务、验货仓储、归属端口与采购单主键。
func newInspectionOwnershipFixture(t *testing.T, ownership *fakeInspectionImageOwnership) (*InspectionService, *fakeInspectionRepository, int64) {
	t.Helper()
	// purchases、repo 是内存版采购台账与验货仓储。
	purchases, repo := newFakePurchaseRepository(), newFakeInspectionRepository()
	// purchaseID、createErr 保存夹具采购单主键与写入失败原因。
	purchaseID, createErr := purchases.Create(context.Background(), Purchase{UserID: 1, Title: "显示器", Status: "pending_inspect"})
	if createErr != nil {
		t.Fatalf("创建夹具采购单: %v", createErr)
	}
	// service、serviceErr 是验货服务及其构造错误。
	service, serviceErr := NewInspectionService(repo, purchases, ownership)
	if serviceErr != nil {
		t.Fatalf("NewInspectionService: %v", serviceErr)
	}
	return service, repo, purchaseID
}

// TestAddInspectionSkipsOwnershipWithoutImages 验证无附图时不产生任何归属查询。
func TestAddInspectionSkipsOwnershipWithoutImages(t *testing.T) {
	// ownership 是记录调用次数的归属判定端口。
	ownership := newFakeInspectionImageOwnership()
	// service、repo、purchaseID 是验货服务、验货仓储与采购单主键。
	service, repo, purchaseID := newInspectionOwnershipFixture(t, ownership)

	// created、err 保存录入结果与失败原因。
	created, err := service.AddInspection(context.Background(), 1, purchaseID, Inspection{Result: inspectionResultPass})
	if err != nil {
		t.Fatalf("AddInspection: %v", err)
	}
	if ownership.calls != 0 {
		t.Fatalf("无附图时不得产生归属查询: calls=%d", ownership.calls)
	}
	if created.ID == 0 || repo.createCalls != 1 {
		t.Fatalf("无附图录入必须正常落库: %+v", created)
	}
}

// TestAddInspectionVerifiesImageOwnership 验证附图录入时按去重后的主键集合做归属判定。
func TestAddInspectionVerifiesImageOwnership(t *testing.T) {
	// ownership 是认定 3 与 5 归属该用户的判定端口。
	ownership := newFakeInspectionImageOwnershipWith(3, 5)
	// service、repo、purchaseID 是验货服务、验货仓储与采购单主键。
	service, repo, purchaseID := newInspectionOwnershipFixture(t, ownership)

	// created、err 保存录入结果与失败原因。
	created, err := service.AddInspection(context.Background(), 1, purchaseID, Inspection{
		Result: inspectionResultPass, ImageIDs: []int64{3, 3, 5},
	})
	if err != nil {
		t.Fatalf("AddInspection: %v", err)
	}
	if ownership.calls != 1 {
		t.Fatalf("附图录入必须恰好做一次归属判定: calls=%d", ownership.calls)
	}
	if len(ownership.gotImageIDs) != 2 || ownership.gotImageIDs[0] != 3 || ownership.gotImageIDs[1] != 5 {
		t.Fatalf("归属判定必须收到去重后的主键集合: %+v", ownership.gotImageIDs)
	}
	if len(created.ImageIDs) != 2 || repo.createCalls != 1 {
		t.Fatalf("归属通过后必须正常落库: %+v", created)
	}
}

// TestAddInspectionRejectsForeignImage 验证附图不属于该用户时返回 ErrImageNotFound 且不落库。
func TestAddInspectionRejectsForeignImage(t *testing.T) {
	// ownership 是只认定 3 归属该用户的判定端口；5 不在其中。
	ownership := newFakeInspectionImageOwnershipWith(3)
	// service、repo、purchaseID 是验货服务、验货仓储与采购单主键。
	service, repo, purchaseID := newInspectionOwnershipFixture(t, ownership)

	// _, err 保存录入失败原因。
	_, err := service.AddInspection(context.Background(), 1, purchaseID, Inspection{
		Result: inspectionResultPass, ImageIDs: []int64{3, 5},
	})
	if !errors.Is(err, ErrImageNotFound) {
		t.Fatalf("附图不属于该用户必须返回 ErrImageNotFound: %v", err)
	}
	if repo.createCalls != 0 {
		t.Fatal("归属判定失败时不得落库")
	}
}

// TestAddInspectionRejectsDuplicateAndMissingImage 验证「有重复且有缺失」不会被长度比较误判为全部归属。
func TestAddInspectionRejectsDuplicateAndMissingImage(t *testing.T) {
	// ownership 是只认定 3 归属该用户的判定端口；入参 3、3、7 中 7 缺失。
	ownership := newFakeInspectionImageOwnershipWith(3)
	// service、repo、purchaseID 是验货服务、验货仓储与采购单主键。
	service, repo, purchaseID := newInspectionOwnershipFixture(t, ownership)

	// _, err 保存录入失败原因。
	_, err := service.AddInspection(context.Background(), 1, purchaseID, Inspection{
		Result: inspectionResultPass, ImageIDs: []int64{3, 3, 7},
	})
	if !errors.Is(err, ErrImageNotFound) {
		t.Fatalf("去重后仍有缺失主键必须返回 ErrImageNotFound: %v", err)
	}
	if repo.createCalls != 0 {
		t.Fatal("归属判定失败时不得落库")
	}
}

// TestAddInspectionPropagatesOwnershipError 验证归属判定的底层故障如实上抛且不落库。
func TestAddInspectionPropagatesOwnershipError(t *testing.T) {
	// ownership 是预设读库故障的判定端口。
	ownership := newFakeInspectionImageOwnershipWith(1)
	ownership.err = errOwnershipReadFailed
	// service、repo、purchaseID 是验货服务、验货仓储与采购单主键。
	service, repo, purchaseID := newInspectionOwnershipFixture(t, ownership)

	// _, err 保存录入失败原因。
	_, err := service.AddInspection(context.Background(), 1, purchaseID, Inspection{
		Result: inspectionResultPass, ImageIDs: []int64{1},
	})
	if !errors.Is(err, errOwnershipReadFailed) {
		t.Fatalf("归属判定底层故障必须如实上抛: %v", err)
	}
	if repo.createCalls != 0 {
		t.Fatal("归属判定故障时不得落库")
	}
}

// TestAddInspectionChecksPurchaseBeforeOwnership 验证采购单归属校验先于图片归属判定。
func TestAddInspectionChecksPurchaseBeforeOwnership(t *testing.T) {
	// ownership 是记录调用次数的判定端口。
	ownership := newFakeInspectionImageOwnershipWith(1)
	// service、repo、purchaseID 是验货服务、验货仓储与采购单主键。
	service, repo, purchaseID := newInspectionOwnershipFixture(t, ownership)

	// _, err 保存越权录入的失败原因。
	_, err := service.AddInspection(context.Background(), 2, purchaseID, Inspection{
		Result: inspectionResultPass, ImageIDs: []int64{1},
	})
	if !errors.Is(err, ErrPurchaseNotFound) {
		t.Fatalf("越权采购单必须返回 ErrPurchaseNotFound: %v", err)
	}
	if ownership.calls != 0 {
		t.Fatal("采购单不存在时不得产生归属查询")
	}
	if repo.createCalls != 0 {
		t.Fatal("采购单不存在时不得落库")
	}
}

// TestAddInspectionChecksInputBeforeOwnership 验证输入校验先于图片归属判定。
func TestAddInspectionChecksInputBeforeOwnership(t *testing.T) {
	// ownership 是记录调用次数的判定端口。
	ownership := newFakeInspectionImageOwnershipWith(1)
	// service、repo、purchaseID 是验货服务、验货仓储与采购单主键。
	service, repo, purchaseID := newInspectionOwnershipFixture(t, ownership)

	// _, err 保存非法结论录入的失败原因。
	_, err := service.AddInspection(context.Background(), 1, purchaseID, Inspection{
		Result: "maybe", ImageIDs: []int64{1},
	})
	// validationErr 是类型断言后的校验错误。
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("非法结论必须返回输入校验错误: %v", err)
	}
	if ownership.calls != 0 {
		t.Fatal("输入校验失败时不得产生归属查询")
	}
	if repo.createCalls != 0 {
		t.Fatal("输入校验失败时不得落库")
	}
}

// TestFakeInspectionImageOwnershipDetectsMissingKey 验证测试替身按主键集合判定缺失而不是按长度。
func TestFakeInspectionImageOwnershipDetectsMissingKey(t *testing.T) {
	// ownership 是只认定 3 与 5 归属该用户的判定端口。
	ownership := newFakeInspectionImageOwnershipWith(3, 5)
	// ctx 是测试上下文。
	ctx := context.Background()

	// 全部归属时必须通过。
	if err := ownership.OwnsImages(ctx, 1, []int64{3, 5}); err != nil {
		t.Fatalf("全部归属时必须通过: %v", err)
	}
	// 有缺失时必须拒绝。
	if err := ownership.OwnsImages(ctx, 1, []int64{3, 7}); !errors.Is(err, ErrImageNotFound) {
		t.Fatalf("有缺失主键时必须返回 ErrImageNotFound: %v", err)
	}
	// 有重复且有缺失时必须拒绝：入参两个主键、底层对重复主键会返回重复行，长度比较会误判为全部归属。
	// err 保存本次归属判定的失败原因。
	err := ownership.OwnsImages(ctx, 1, []int64{3, 3, 7})
	if !errors.Is(err, ErrImageNotFound) {
		t.Fatalf("有重复且有缺失时必须返回 ErrImageNotFound: %v", err)
	}
	// 空集合必须通过。
	if err := ownership.OwnsImages(ctx, 1, nil); err != nil {
		t.Fatalf("空集合必须通过: %v", err)
	}
	// 底层故障必须如实上抛。
	ownership.err = errOwnershipReadFailed
	// err 保存预设底层故障后归属判定的失败原因。
	if err := ownership.OwnsImages(ctx, 1, []int64{3}); !errors.Is(err, errOwnershipReadFailed) {
		t.Fatalf("底层故障必须如实上抛: %v", err)
	}
}
