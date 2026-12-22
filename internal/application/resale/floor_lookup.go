package resale

import (
	"context"
	"errors"
)

// FloorReader 是按上架账号与平台商品标识读取冻结底价的端口。
type FloorReader interface {
	// FloorByListedItem 返回冻结底价，单位为分；未找到关联采购单时返回 ErrNoFloor。
	FloorByListedItem(context.Context, string, string) (int64, error)
}

// ErrNoFloor 表示该上架商品没有关联采购单，调用方必须保持原有折扣边界行为不变。
var ErrNoFloor = errors.New("该商品没有关联采购单")

// FloorLookupService 供 AI 议价按上架商品读取成本底价。
// 它是只读用例：不写任何业务数据，也不发起任何平台请求。
type FloorLookupService struct {
	// floors 按上架账号与商品标识读取冻结底价。
	floors FloorReader
}

// NewFloorLookupService 创建底价查询服务并校验必需端口。
func NewFloorLookupService(floors FloorReader) (*FloorLookupService, error) {
	if floors == nil {
		return nil, errors.New("底价查询依赖端口不能为空")
	}
	return &FloorLookupService{floors: floors}, nil
}

// FloorForItem 返回指定上架商品的冻结底价，单位为分。
// 没有关联采购单或读取失败时返回 found=false，调用方据此不得收紧折扣边界。
func (s *FloorLookupService) FloorForItem(ctx context.Context, cookieID, itemID string) (int64, bool) {
	if cookieID == "" || itemID == "" {
		return 0, false
	}
	// floorCents、err 保存查询结果。
	floorCents, err := s.floors.FloorByListedItem(ctx, cookieID, itemID)
	if err != nil || floorCents <= 0 {
		return 0, false
	}
	return floorCents, true
}
