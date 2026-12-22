package resale

import (
	"context"
	"errors"
	"testing"
)

// TestNewFloorLookupServiceRejectsNilPort 验证必需端口缺失时构造失败。
func TestNewFloorLookupServiceRejectsNilPort(t *testing.T) {
	// service、err 保存 NewFloorLookupService 的返回结果与失败原因。
	service, err := NewFloorLookupService(nil)
	if err == nil || service != nil {
		t.Fatalf("端口缺失必须失败，got service=%v err=%v", service, err)
	}
}

// TestFloorForItemReturnsFrozenFloor 验证命中关联采购单时返回冻结底价。
func TestFloorForItemReturnsFrozenFloor(t *testing.T) {
	// floors、service 保存内存读取端口与待测服务。
	floors := newFakeFloorReader()
	// service、err 保存 NewFloorLookupService 的返回结果与失败原因。
	service, err := NewFloorLookupService(floors)
	if err != nil {
		t.Fatalf("NewFloorLookupService: %v", err)
	}
	floors.floors[floorKey("acc1", "item-1")] = 14457
	// floorCents、ok 保存查询结果与是否生效。
	floorCents, ok := service.FloorForItem(context.Background(), "acc1", "item-1")
	if !ok || floorCents != 14457 {
		t.Fatalf("底价查询异常: floor=%d ok=%v", floorCents, ok)
	}
}

// TestFloorForItemSkipsEmptyIdentifiers 验证上架账号或商品标识为空时不触达仓储。
func TestFloorForItemSkipsEmptyIdentifiers(t *testing.T) {
	// floors、service 保存内存读取端口与待测服务。
	floors := newFakeFloorReader()
	// service、err 保存 NewFloorLookupService 的返回结果与失败原因。
	service, err := NewFloorLookupService(floors)
	if err != nil {
		t.Fatalf("NewFloorLookupService: %v", err)
	}
	// cases 是「上架账号、商品标识」两种空值组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// cookieID 是上架账号标识。
		cookieID string
		// itemID 是平台商品标识。
		itemID string
	}{
		{name: "账号为空", cookieID: "", itemID: "item-1"},
		{name: "商品为空", cookieID: "acc1", itemID: ""},
		{name: "两者都为空", cookieID: "", itemID: ""},
	}
	// testCase 是当前遍历的空值组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// floorCents、ok 保存查询结果与是否生效。
			floorCents, ok := service.FloorForItem(context.Background(), testCase.cookieID, testCase.itemID)
			if ok || floorCents != 0 {
				t.Fatalf("空标识不应生效: floor=%d ok=%v", floorCents, ok)
			}
			if floors.calls != 0 {
				t.Fatalf("空标识不应触达仓储，calls=%d", floors.calls)
			}
		})
	}
}

// TestFloorForItemKeepsDiscountBehaviourWhenUnlinked 验证无关联采购单、读取失败与非正底价都不收紧边界。
func TestFloorForItemKeepsDiscountBehaviourWhenUnlinked(t *testing.T) {
	// floors、service 保存内存读取端口与待测服务。
	floors := newFakeFloorReader()
	// service、err 保存 NewFloorLookupService 的返回结果与失败原因。
	service, err := NewFloorLookupService(floors)
	if err != nil {
		t.Fatalf("NewFloorLookupService: %v", err)
	}
	// ctx 是测试上下文。
	ctx := context.Background()
	// 未命中：没有关联采购单。
	// floorCents、ok 保存查询结果与是否生效。
	if floorCents, ok := service.FloorForItem(ctx, "acc1", "missing"); ok || floorCents != 0 {
		t.Fatalf("未命中不应生效: floor=%d ok=%v", floorCents, ok)
	}
	// 读取失败：仓储故障时不得凭零底价放行。
	floors.err = errors.New("模拟底价读取失败")
	// floorCents、ok 保存查询结果与是否生效。
	if floorCents, ok := service.FloorForItem(ctx, "acc1", "item-1"); ok || floorCents != 0 {
		t.Fatalf("读取失败不应生效: floor=%d ok=%v", floorCents, ok)
	}
	// 非正底价：历史数据里的 0 底价不得被当成有效下限。
	floors.err = nil
	floors.floors[floorKey("acc1", "item-zero")] = 0
	// floorCents、ok 保存查询结果与是否生效。
	if floorCents, ok := service.FloorForItem(ctx, "acc1", "item-zero"); ok || floorCents != 0 {
		t.Fatalf("零底价不应生效: floor=%d ok=%v", floorCents, ok)
	}
}

// TestNewServiceSetCombinesBothServices 验证组合入口同时暴露台账与底价查询方法。
func TestNewServiceSetCombinesBothServices(t *testing.T) {
	// f 保存台账夹具。
	f := newLedgerFixture(t)
	// floors、lookupErr 保存底价读取端口与构造结果。
	floors, lookupErr := NewFloorLookupService(newFakeFloorReader())
	if lookupErr != nil {
		t.Fatalf("NewFloorLookupService: %v", lookupErr)
	}
	// set 是组合后的单一入口。
	set := NewServiceSet(f.service, floors)
	// ctx 是测试上下文。
	ctx := context.Background()
	// created、err 保存通过组合入口创建采购单的结果与失败原因。
	created, err := set.CreatePurchase(ctx, validPurchase())
	if err != nil || created.FloorPriceCents != 14457 {
		t.Fatalf("组合入口台账方法异常: %+v err=%v", created, err)
	}
	// floorCents、ok 保存通过组合入口查询底价的结果与是否生效。
	if floorCents, ok := set.FloorForItem(ctx, "acc1", "item-1"); ok || floorCents != 0 {
		t.Fatalf("组合入口底价方法异常: floor=%d ok=%v", floorCents, ok)
	}
}
