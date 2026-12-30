package adapter

import (
	"context"
	"errors"
	"fmt"

	libraryapp "xianyu-go/internal/application/library"
	resaleapp "xianyu-go/internal/application/resale"
)

// resaleInspectionLibraryImageReader 是验货图片归属判定用到的图片库窄端口，由本适配器（消费者）定义并保持最小。
// 只声明 GetMany：归属判定只需要「这批主键里哪些属于该用户」，不需要字节、删除、引用检查或摘要查找。
// 依赖更多方法会把无关失败面带进验货写入路径，也会让组合根多接一个不必要的端口。
type resaleInspectionLibraryImageReader interface {
	// GetMany 返回该用户名下属于 ids 的图片；不存在或不属于该用户的主键被静默忽略，不返回错误。
	// 底层按入参逐个查询，因此入参含重复主键时返回行也会重复，调用方不得用行数判断是否全部归属。
	GetMany(ctx context.Context, userID int64, ids []int64) ([]libraryapp.Image, error)
}

// ResaleInspectionImageOwnership 把图片库元数据适配为验货写入前的图片归属判定端口。
//
// 安全边界：验货记录只保存图片库主键，不保存字节也不保存外链。写入前必须确认这些主键真实存在且属于当前用户，
// 否则使用者可以填入他人的图片主键，把别人的实拍图挂到自己的验货记录上当作验货证据。
// 用户隔离由底层查询保证（`library_images` 按 `WHERE id=? AND user_id=?` 读取），本适配器不重复校验行内 UserID。
//
// 判定口径：按主键集合差集判定缺失，而不是比较返回行数与入参长度。
// 底层对重复主键会返回重复行，长度比较会把「有重复且有缺失」误判成全部归属——那正是越权引用能落库的情形。
type ResaleInspectionImageOwnership struct {
	// images 提供按用户归属批量读取图片元数据的能力。
	images resaleInspectionLibraryImageReader
}

// NewResaleInspectionImageOwnership 构造验货图片归属判定适配器；images 为 nil 时立即返回错误，避免半构造对象被使用。
// 归属判定是验货写入的安全前置：端口缺失必须让构造失败，而不是让验货记录接受任意图片主键。
func NewResaleInspectionImageOwnership(images resaleInspectionLibraryImageReader) (*ResaleInspectionImageOwnership, error) {
	if images == nil {
		return nil, errors.New("验货图片归属判定依赖图片库端口不能为空")
	}
	return &ResaleInspectionImageOwnership{images: images}, nil
}

// OwnsImages 判定 imageIDs 中的每个主键是否都存在且属于 userID。
// 全部归属时返回 nil；任一主键不存在或不属于该用户时返回 resaleapp.ErrImageNotFound（传输层据此返回 404）。
// 空入参不产生任何查询：普通无附图验货不应为图片库付一次查询成本。
// 底层读库失败按原样包装上抛，不映射成「图片不存在」——把故障伪装成 404 会让使用者去核对一个并不存在的图片。
func (o *ResaleInspectionImageOwnership) OwnsImages(ctx context.Context, userID int64, imageIDs []int64) error {
	if o == nil || o.images == nil {
		return errors.New("验货图片归属判定适配器未初始化")
	}
	if len(imageIDs) == 0 {
		return nil
	}
	// missing 保存待判定主键集合，初始为去重后的全部入参，命中已归属图片即从集合中删除。
	missing := make(map[int64]struct{}, len(imageIDs))
	// id 是当前遍历的待判定图片主键。
	for _, id := range imageIDs {
		missing[id] = struct{}{}
	}
	// owned、readErr 保存实际归属该用户的图片与读取失败原因。
	owned, readErr := o.images.GetMany(ctx, userID, imageIDs)
	if readErr != nil {
		return fmt.Errorf("读取验货图片归属失败: %w", readErr)
	}
	// image 是当前遍历的已归属图片；只按主键抵消，不看行数。
	for _, image := range owned {
		delete(missing, image.ID)
	}
	if len(missing) > 0 {
		return resaleapp.ErrImageNotFound
	}
	return nil
}

// 编译期确认适配器满足应用层定义的验货图片归属判定端口。
var _ resaleapp.InspectionImageOwnership = (*ResaleInspectionImageOwnership)(nil)
