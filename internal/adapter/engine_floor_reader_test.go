package adapter

import (
	"context"
	"errors"
	"testing"

	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"

	resaleapp "xianyu-go/internal/application/resale"
)

// TestNewEngineFloorReaderNilRepository 验证未装配台账时返回 nil 接口，调用方据此保持议价下界不变。
func TestNewEngineFloorReaderNilRepository(t *testing.T) {
	// got 是未装配台账时返回的端口；必须为 nil，调用方据此保持议价下界不变而不误收紧。
	if got := NewEngineFloorReader(nil); got != nil {
		t.Fatalf("空台账必须返回 nil 端口，got %T", got)
	}
}

// TestEngineFloorReaderMapsNoFloorSentinel 验证应用层「没有关联采购单」被映射为 engine 侧同名哨兵，
// 使 engine 能识别存量商品常态而不误告警。
func TestEngineFloorReaderMapsNoFloorSentinel(t *testing.T) {
	// store、cleanup 是隔离数据库及其释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// reader 是由已装配台账适配出的 engine 侧底价端口。
	reader := NewEngineFloorReader(NewResaleRepository(store))
	// ctx 是底价读取使用的上下文。
	ctx := context.Background()

	// cents、err 是未登记任何采购单时的读取结果；必须映射为 engine.ErrNoFloor。
	cents, err := reader.FloorByListedItem(ctx, "cid", "item-missing")
	if cents != 0 || !errors.Is(err, engine.ErrNoFloor) {
		t.Fatalf("未命中必须映射为 engine.ErrNoFloor: cents=%d err=%v", cents, err)
	}
}

// TestEngineFloorReaderReturnsFloorCents 验证已登记采购单时原样透传整数分底价，不做任何算术或换算。
func TestEngineFloorReaderReturnsFloorCents(t *testing.T) {
	// store、cleanup 是隔离数据库及其释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是底价读取与采购单写入共用的上下文。
	ctx := context.Background()
	// ownerID、ownerErr 保存上架账号所属用户主键与查询错误。
	ownerID, ownerErr := store.Cookies.GetOwnerID(ctx, "cid")
	if ownerErr != nil {
		t.Fatalf("读取账号所有者失败: %v", ownerErr)
	}
	// err 保存写入测试采购单时的数据库错误。
	if _, err := store.ResalePurchases.Create(ctx, db.ResalePurchase{
		UserID: ownerID, Title: "二手显示器", Status: "listed",
		BuyPriceCents: 8000, FloorPriceCents: 14433,
		ListedCookieID: "cid", ListedItemID: "item-ok",
	}); err != nil {
		t.Fatalf("写入采购单失败: %v", err)
	}
	// reader 是由已装配台账适配出的 engine 侧底价端口。
	reader := NewEngineFloorReader(NewResaleRepository(store))

	// cents、err 是已登记采购单时的读取结果；必须原样返回 14433 分。
	cents, err := reader.FloorByListedItem(ctx, "cid", "item-ok")
	if err != nil || cents != 14433 {
		t.Fatalf("底价必须原样透传 14433 分: cents=%d err=%v", cents, err)
	}
}

// TestEngineFloorReaderPropagatesDependencyError 验证台账未装配时返回真实错误而不是伪装成「没有采购单」，
// 否则会掩盖装配缺陷并让告警静默消失。
func TestEngineFloorReaderPropagatesDependencyError(t *testing.T) {
	// reader 是由未装配数据库的台账适配出的端口。
	reader := NewEngineFloorReader(NewResaleRepository(nil))
	// cents、err 是依赖缺失时的读取结果。
	cents, err := reader.FloorByListedItem(context.Background(), "cid", "item-ok")
	if cents != 0 || err == nil {
		t.Fatalf("依赖缺失必须返回错误: cents=%d err=%v", cents, err)
	}
	if errors.Is(err, engine.ErrNoFloor) || errors.Is(err, resaleapp.ErrNoFloor) {
		t.Fatalf("依赖缺失不得伪装成没有关联采购单: %v", err)
	}
}
