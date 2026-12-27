// engine_floor_reader.go 把转卖采购台账适配器接到 engine 侧的冻结底价只读端口。
//
// engine 只认自己的 ErrNoFloor 哨兵（消费者定义接口，不依赖应用层包），
// 而台账适配器返回的是应用层 resaleapp.ErrNoFloor；本文件只做这两个哨兵之间的映射，
// 不含任何价格算术、提示词拼装或业务判断。
package adapter

import (
	"context"
	"errors"

	"xianyu-go/internal/engine"

	resaleapp "xianyu-go/internal/application/resale"
)

// engineFloorReader 把应用层底价端口适配为 engine 侧底价端口。
type engineFloorReader struct {
	// repository 是已装配的转卖采购台账适配器。
	repository *ResaleRepository
}

// NewEngineFloorReader 创建 engine 侧冻结底价读取端口；repository 为空时返回 nil 接口，
// 调用方据此保持议价下界只由账号折扣上限决定。
func NewEngineFloorReader(repository *ResaleRepository) engine.FloorReader {
	if repository == nil {
		return nil
	}
	return &engineFloorReader{repository: repository}
}

// FloorByListedItem 返回该上架商品关联采购单冻结的底价（整数分）。
// ctx 是调用方的取消边界；cookieID、itemID 分别是上架账号与平台商品标识。
// 没有关联采购单时映射为 engine.ErrNoFloor，使 engine 能识别存量商品的常态而不再告警。
func (r *engineFloorReader) FloorByListedItem(ctx context.Context, cookieID, itemID string) (int64, error) {
	// floorCents、err 保存台账适配器的查询结果与失败原因。
	floorCents, err := r.repository.FloorByListedItem(ctx, cookieID, itemID)
	if errors.Is(err, resaleapp.ErrNoFloor) {
		return 0, engine.ErrNoFloor
	}
	if err != nil {
		return 0, err
	}
	return floorCents, nil
}

// 编译期确认本适配器满足 engine 侧底价端口。
var _ engine.FloorReader = (*engineFloorReader)(nil)
