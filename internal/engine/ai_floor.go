// ai_floor.go 是 AI 议价读取上架商品冻结成本底价的唯一通道。
//
// 底价端口由消费者（engine）定义、由组合根在构造期注入，engine 不再直连采购台账仓储，
// 避免形成 engine → application → db 的反向业务依赖。底价单位统一为整数分，
// 读取语义统一为「（分值, 是否生效）」，与应用层 FloorLookupService.FloorForItem 保持一致。
//
// 底价数值只经本通道进入议价下界计算，永远不写入任何提示词区域：
// 商品标题、描述与商品专属资料都会被注入提示词并声明为不可信数据区，买家可通过对话套出成本。
package engine

import (
	"context"
	"errors"
)

// ErrNoFloor 表示该上架商品没有关联采购单，调用方必须保持原有折扣边界行为不变。
// 它由组合根的适配器从应用层同名错误映射而来，engine 因此不需要依赖 application 包。
var ErrNoFloor = errors.New("该商品没有关联采购单")

// FloorReader 按上架账号与平台商品标识读取冻结成本底价。
// 该接口由消费者定义并保持最小：只有一个只读方法，不暴露任何写能力、凭证或台账明细。
type FloorReader interface {
	// FloorByListedItem 返回该上架商品关联采购单冻结的底价，单位为整数分；
	// 没有关联采购单时返回 ErrNoFloor，其他失败原样返回，由调用方决定是否告警。
	FloorByListedItem(ctx context.Context, cookieID, itemID string) (int64, error)
}

// costFloorCents 读取当前上架商品关联采购单冻结的成本底价。
// 底价只在存在关联采购单且取值大于零时生效；端口未注入、标识为空、查不到、读取失败或底价为零时
// 返回生效=false，调用方据此保持接入底价前的折扣边界行为不变。
// 该读取只访问本地采购台账，不发起任何平台请求，也不写任何业务数据。
// ctx 是本次议价的取消边界；itemID 是平台商品标识。
func (a *AIReplierImpl) costFloorCents(ctx context.Context, itemID string) (int64, bool) {
	if a.floors == nil || a.cookieID == "" || itemID == "" {
		return 0, false
	}
	// floorCents、err 保存端口返回的冻结底价（单位为分）与读取失败原因。
	floorCents, err := a.floors.FloorByListedItem(ctx, a.cookieID, itemID)
	if err != nil {
		// 没有关联采购单是存量商品的常态，不记录告警；其他读取失败需要留痕以便排查。
		if !errors.Is(err, ErrNoFloor) {
			a.logger.Warn("读取转卖成本底价失败，本次议价不收紧下界", "item", itemID, "reason", err)
		}
		return 0, false
	}
	if floorCents <= 0 {
		return 0, false
	}
	return floorCents, true
}
