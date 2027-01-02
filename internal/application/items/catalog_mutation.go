package items

import (
	"context"
	"errors"
	"strings"
)

// ErrInvalidPostageMode 表示提交的商品邮费模式不在支持枚举内。
var ErrInvalidPostageMode = errors.New("邮费模式必须是空值、none、free、fixed 或 distance")

// normalizeCatalogPostageMode 归一化并校验商品邮费模式，允许空串表示未标记。
func normalizeCatalogPostageMode(raw string) (string, error) {
	// value 保存去除空白并转为小写后的邮费模式文本。
	value := strings.ToLower(strings.TrimSpace(raw))
	switch value {
	case "", "none", "free", "fixed", "distance":
		return value, nil
	default:
		return "", ErrInvalidPostageMode
	}
}

// CatalogWriteInput 是创建或完整保存本地商品所需的应用层输入。
type CatalogWriteInput struct {
	// ItemID 是平台商品标识，也是账号范围内的业务唯一键。
	ItemID string
	// ItemTitle 是商品标题。
	ItemTitle string
	// ItemDescription 是商品描述。
	ItemDescription string
	// ItemCategory 是平台商品类目标识。
	ItemCategory string
	// ItemPrice 是商品价格文本。
	ItemPrice string
	// ItemDetail 是商品扩展详情 JSON。
	ItemDetail string
	// IsMultiSpec 表示商品是否启用多规格交付。
	IsMultiSpec bool
	// MultiQuantityDelivery 表示商品是否启用多数量交付。
	MultiQuantityDelivery bool
	// PostageMode 是商品邮费模式（''=未标记/未知、none=无需邮寄、free=包邮、fixed=固定邮费、distance=按距离计费）。
	PostageMode string
}

// CatalogPatchInput 是更新本地商品时的可选字段集合；nil 表示保留旧值。
type CatalogPatchInput struct {
	// ItemTitle 是待更新的商品标题；nil 表示保留原值。
	ItemTitle *string
	// ItemDescription 是待更新的商品描述；nil 表示保留原值。
	ItemDescription *string
	// ItemCategory 是待更新的商品类目标识；nil 表示保留原值。
	ItemCategory *string
	// ItemPrice 是待更新的商品价格文本；nil 表示保留原值。
	ItemPrice *string
	// ItemDetail 是待更新的商品扩展详情；nil 表示保留原值。
	ItemDetail *string
	// IsMultiSpec 是待更新的多规格开关；nil 表示保留原值。
	IsMultiSpec *bool
	// MultiQuantityDelivery 是待更新的多数量交付开关；nil 表示保留原值。
	MultiQuantityDelivery *bool
	// PostageMode 是待更新的商品邮费模式；nil 表示保留原值，空串显式清空为未标记。
	PostageMode *string
}

// CatalogMutationRepository 定义本地商品写入和开关变更所需的最小持久化能力。
type CatalogMutationRepository interface {
	// Get 确认更新目标存在；返回快照不得用于覆盖未提交字段。
	Get(context.Context, string, string) (CatalogItem, error)
	// Upsert 创建或完整保存本地商品记录。
	Upsert(context.Context, string, CatalogWriteInput) error
	// Patch 按账号和商品标识原子更新显式字段；缺失或已删除时返回 ErrCatalogNotFound。
	Patch(context.Context, string, string, CatalogPatchInput) error
	// Delete 逻辑删除商品及其商品级自动化规则。
	Delete(context.Context, string, string) error
	// SetMultiSpec 设置商品多规格开关。
	SetMultiSpec(context.Context, string, string, bool) error
	// SetMultiQuantity 设置商品多数量交付开关。
	SetMultiQuantity(context.Context, string, string, bool) error
}

// CatalogMutationService 编排本地商品创建、更新、删除和交付开关变更。
type CatalogMutationService struct {
	// repository 保存商品写入适配器。
	repository CatalogMutationRepository
}

// NewCatalogMutationService 创建商品写应用服务并校验必需端口。
func NewCatalogMutationService(repository CatalogMutationRepository) (*CatalogMutationService, error) {
	if repository == nil {
		return nil, errors.New("商品写入仓储端口不能为空")
	}
	return &CatalogMutationService{repository: repository}, nil
}

// Create 创建或恢复指定账号下的本地商品记录。
func (service *CatalogMutationService) Create(ctx context.Context, cookieID string, input CatalogWriteInput) error {
	if service == nil || service.repository == nil {
		return errors.New("商品写入服务未初始化")
	}
	// normalized、normErr 保存邮费模式归一化结果与校验错误。
	normalized, normErr := normalizeCatalogPostageMode(input.PostageMode)
	if normErr != nil {
		return normErr
	}
	input.PostageMode = normalized
	return service.repository.Upsert(ctx, cookieID, input)
}

// Update 在 ctx 约束内确认 cookieID/itemID 存在，再原子应用 patch；省略字段保留数据库当前值，删除或仓储错误向上传递。
func (service *CatalogMutationService) Update(ctx context.Context, cookieID, itemID string, patch CatalogPatchInput) error {
	if service == nil || service.repository == nil {
		return errors.New("商品写入服务未初始化")
	}
	if patch.PostageMode != nil {
		// normalized、normErr 保存局部更新邮费模式的归一化结果与校验错误。
		normalized, normErr := normalizeCatalogPostageMode(*patch.PostageMode)
		if normErr != nil {
			return normErr
		}
		patch.PostageMode = &normalized
	}
	// err 保存存在性查询错误；此处的商品快照不参与写入，避免覆盖并发编辑。
	if _, err := service.repository.Get(ctx, cookieID, itemID); err != nil {
		return err
	}
	return service.repository.Patch(ctx, cookieID, itemID, patch)
}

// Delete 逻辑删除指定账号下的本地商品。
func (service *CatalogMutationService) Delete(ctx context.Context, cookieID, itemID string) error {
	if service == nil || service.repository == nil {
		return errors.New("商品写入服务未初始化")
	}
	return service.repository.Delete(ctx, cookieID, itemID)
}

// SetMultiSpec 更新指定商品的多规格交付开关。
func (service *CatalogMutationService) SetMultiSpec(ctx context.Context, cookieID, itemID string, enabled bool) error {
	if service == nil || service.repository == nil {
		return errors.New("商品写入服务未初始化")
	}
	return service.repository.SetMultiSpec(ctx, cookieID, itemID, enabled)
}

// SetMultiQuantity 更新指定商品的多数量交付开关。
func (service *CatalogMutationService) SetMultiQuantity(ctx context.Context, cookieID, itemID string, enabled bool) error {
	if service == nil || service.repository == nil {
		return errors.New("商品写入服务未初始化")
	}
	return service.repository.SetMultiQuantity(ctx, cookieID, itemID, enabled)
}
