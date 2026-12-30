package resale

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// maxSerialNoRunes 是验货序列号长度上限，与数据库列宽一致。
	maxSerialNoRunes = 128
	// maxInspectionImages 是单次验货允许引用的实拍图数量上限，与图片库单次上传上限保持一致。
	maxInspectionImages = 20
	// maxImageIDValue 是图片库主键允许的最大值，防止前端传入溢出后被 JSON 编码成负数。
	maxImageIDValue = int64(1) << 53
)

// inspectionResultPass 是验货通过的唯一取值；只有该取值才允许生成或发布上架草稿。
const inspectionResultPass = "pass"

// inspectionResults 是验货结论允许的全部取值；任何其它取值都会被拒绝，不做「未知即通过」的兜底。
var inspectionResults = map[string]struct{}{
	inspectionResultPass: {},
	"fail":               {},
}

// ErrInspectionNotFound 表示该采购单名下没有任何验货记录；未验货等同于未通过。
var ErrInspectionNotFound = errors.New("该采购单尚无验货记录")

// ErrInspectionNotPassed 表示最新一条验货结论不是通过；草稿生成与草稿发布都必须据此拒绝。
var ErrInspectionNotPassed = errors.New("最新验货结论未通过，不能上架")

// Inspection 是一次实物验货的事实记录；金额字段不参与本模型。
// 验货是追加式记录：重复验货只会新增一行，覆盖或删除会毁掉证据，因此本模型没有更新语义。
type Inspection struct {
	// ID 是验货记录主键，新建前为 0。
	ID int64
	// UserID 是验货记录所属用户；验货是人工行为，因此按用户归属而不是按账号归属。
	UserID int64
	// PurchaseID 是被验货的采购单主键。
	PurchaseID int64
	// Result 是验货结论，取值为 pass 或 fail；只有 pass 允许上架。
	Result string
	// Unboxed 表示到货时是否已拆封；false 表示原封未拆。
	Unboxed bool
	// Accessories 是实际到货的配件清单文本，用于与采购台账记录比对。
	Accessories string
	// SerialNo 是实物序列号文本，供后续售后与退货核对。
	SerialNo string
	// FlawNote 是瑕疵说明文本；未发现瑕疵时为空串。
	FlawNote string
	// ImageIDs 是验货实拍图的图片库主键集合；只接受图片库主键，不接受外链 URL，也不保存图片字节。
	ImageIDs []int64
	// InspectedAtUnix 是实际验货时间（Unix 秒），0 表示由服务按当前时间写入。
	InspectedAtUnix int64
	// CreatedAtUnix 是记录写入时间（Unix 秒）。
	CreatedAtUnix int64
}

// InspectionRepository 是验货记录持久化端口。
// 该端口刻意不提供更新与删除方法：验货是事实记录，覆盖会让门禁读到被伪造的结论。
type InspectionRepository interface {
	// List 按写入顺序返回该采购单名下的全部验货记录，最新的排在最后。
	List(ctx context.Context, userID, purchaseID int64) ([]Inspection, error)
	// Latest 读取该采购单最新一条验货记录；没有任何记录时返回 ErrInspectionNotFound。
	Latest(ctx context.Context, userID, purchaseID int64) (Inspection, error)
	// Create 追加一条验货记录并返回主键。
	Create(ctx context.Context, inspection Inspection) (int64, error)
}

// InspectionImageOwnership 是验货图片归属判定端口，由本包（消费者）定义。
// 验货记录只保存图片库主键，因此写入前必须确认这些主键真实存在且属于当前用户：
// 否则使用者可以填入他人的图片主键，把别人的实拍图挂到自己的验货记录上当作验货证据。
type InspectionImageOwnership interface {
	// OwnsImages 判定该用户名下的图片主键集合是否全部存在且属于该用户。
	// imageIDs 已由调用方去重，但实现方仍须按主键集合判定缺失，不能拿返回行数与入参长度比较：
	// 底层仓储对重复主键会返回重复行，长度比较会把「有重复且有缺失」误判成全部归属。
	// 全部归属该用户时返回 nil；任一主键不存在或不属于该用户时返回 ErrImageNotFound。
	OwnsImages(ctx context.Context, userID int64, imageIDs []int64) error
}

// InspectionService 负责验货记录录入与读取，并为上架草稿提供「是否已通过验货」的唯一判断口径。
// 门禁只读最新一条结论：追加式记录不能覆盖，因此「最新」就是当前有效结论。
type InspectionService struct {
	// repo 保存验货记录。
	repo InspectionRepository
	// purchases 校验采购单归属，防止为不存在的采购单写入验货记录。
	purchases PurchaseRepository
	// ownership 在写入前判定附图主键是否全部属于当前用户，防止引用他人图片。
	ownership InspectionImageOwnership
	// now 返回当前 Unix 秒，用于写入创建时间。
	now clock
}

// NewInspectionService 构造验货服务并校验必需端口。
// repo、purchases 与 ownership 任一为 nil 都返回错误：归属判定端口缺失会让验货记录接受他人的图片主键，
// 因此在构造期就拒绝，而不是容忍到写入时才暴露。
func NewInspectionService(repo InspectionRepository, purchases PurchaseRepository, ownership InspectionImageOwnership) (*InspectionService, error) {
	if repo == nil || purchases == nil || ownership == nil {
		return nil, errors.New("验货服务依赖端口不能为空")
	}
	// now 默认取系统时钟；秒级足够满足验货时间粒度。
	return &InspectionService{
		repo: repo, purchases: purchases, ownership: ownership,
		now: func() int64 { return time.Now().Unix() },
	}, nil
}

// ListInspections 返回该采购单名下的全部验货记录，按写入顺序排列。
// 采购单不存在或不属于该用户时返回 ErrPurchaseNotFound。
func (s *InspectionService) ListInspections(ctx context.Context, userID, purchaseID int64) ([]Inspection, error) {
	// _, getErr 保存采购单归属校验的失败原因；读不到采购单就不允许列出它的验货记录。
	if _, getErr := s.purchases.Get(ctx, userID, purchaseID); getErr != nil {
		return nil, getErr
	}
	return s.repo.List(ctx, userID, purchaseID)
}

// LatestInspection 返回该采购单最新一条验货记录；没有任何记录时返回 ErrInspectionNotFound。
func (s *InspectionService) LatestInspection(ctx context.Context, userID, purchaseID int64) (Inspection, error) {
	return s.repo.Latest(ctx, userID, purchaseID)
}

// AddInspection 追加一条验货记录并返回落库后的完整记录。
// 结论非法、图片主键非法、附图不属于该用户或采购单不属于该用户时返回
// ValidationError、ErrImageNotFound 或 ErrPurchaseNotFound，且不写入任何数据。
func (s *InspectionService) AddInspection(ctx context.Context, userID, purchaseID int64, input Inspection) (Inspection, error) {
	// _, getErr 保存采购单归属校验的失败原因；采购单必须先存在才能被验货。
	if _, getErr := s.purchases.Get(ctx, userID, purchaseID); getErr != nil {
		return Inspection{}, getErr
	}
	// normalized、validationErr 保存归一化后的记录与校验失败原因。
	normalized, validationErr := normalizeInspection(userID, purchaseID, input)
	if validationErr != nil {
		return Inspection{}, validationErr
	}
	// ownershipErr 保存附图归属判定的失败原因；没有附图时不产生任何归属查询，
	// 避免「不附图的普通验货」也要为图片库付一次查询成本。
	if len(normalized.ImageIDs) > 0 {
		// ownershipErr 保存本次归属判定的失败原因。
		ownershipErr := s.ownership.OwnsImages(ctx, userID, normalized.ImageIDs)
		if ownershipErr != nil {
			return Inspection{}, ownershipErr
		}
	}
	// now 是本次写入使用的 Unix 秒，创建时间与缺省的验货时间共用同一时间戳。
	now := s.now()
	normalized.CreatedAtUnix = now
	if normalized.InspectedAtUnix == 0 {
		normalized.InspectedAtUnix = now
	}
	// id、createErr 保存新记录主键与写入失败原因。
	id, createErr := s.repo.Create(ctx, normalized)
	if createErr != nil {
		return Inspection{}, fmt.Errorf("写入验货记录失败: %w", createErr)
	}
	normalized.ID = id
	return normalized, nil
}

// requirePassedInspection 读取最新一条验货记录并要求其结论为通过；这是上架门禁的唯一判断口径。
// 没有任何验货记录时返回 ErrInspectionNotFound，最新结论非 pass 时返回 ErrInspectionNotPassed。
func (s *InspectionService) requirePassedInspection(ctx context.Context, userID, purchaseID int64) (Inspection, error) {
	// latest、latestErr 保存最新一条验货记录与读取失败原因。
	latest, latestErr := s.repo.Latest(ctx, userID, purchaseID)
	if latestErr != nil {
		return Inspection{}, latestErr
	}
	if latest.Result != inspectionResultPass {
		return Inspection{}, ErrInspectionNotPassed
	}
	return latest, nil
}

// normalizeInspection 清理文本、校验结论取值与图片主键合法性，返回可直接入库的记录。
func normalizeInspection(userID, purchaseID int64, input Inspection) (Inspection, error) {
	// normalized 是去除首尾空白后的记录副本。
	normalized := Inspection{
		UserID:      userID,
		PurchaseID:  purchaseID,
		Unboxed:     input.Unboxed,
		Accessories: strings.TrimSpace(input.Accessories),
		SerialNo:    strings.TrimSpace(input.SerialNo),
		FlawNote:    strings.TrimSpace(input.FlawNote),
		ImageIDs:    input.ImageIDs,
	}
	// result 是去除首尾空白后的验货结论。
	result := strings.TrimSpace(input.Result)
	// _, resultAllowed 表示该结论是否在允许集合内；不做「未知即通过」的兜底。
	_, resultAllowed := inspectionResults[result]
	if !resultAllowed {
		return Inspection{}, invalid("验货结论无效，只能是通过或不通过")
	}
	normalized.Result = result
	if utf8.RuneCountInString(normalized.SerialNo) > maxSerialNoRunes {
		return Inspection{}, invalid(fmt.Sprintf("序列号不超过 %d 个字符", maxSerialNoRunes))
	}
	if utf8.RuneCountInString(normalized.Accessories) > maxNoteRunes {
		return Inspection{}, invalid(fmt.Sprintf("配件清单不超过 %d 个字符", maxNoteRunes))
	}
	if utf8.RuneCountInString(normalized.FlawNote) > maxNoteRunes {
		return Inspection{}, invalid(fmt.Sprintf("瑕疵说明不超过 %d 个字符", maxNoteRunes))
	}
	if input.InspectedAtUnix < 0 {
		return Inspection{}, invalid("验货时间不能为负数")
	}
	normalized.InspectedAtUnix = input.InspectedAtUnix
	// imageIDs、imageErr 保存去重后的图片主键集合与校验失败原因。
	imageIDs, imageErr := normalizeImageIDs(input.ImageIDs, "验货图片")
	if imageErr != nil {
		return Inspection{}, imageErr
	}
	normalized.ImageIDs = imageIDs
	return normalized, nil
}

// normalizeImageIDs 校验图片库主键集合：必须为正整数、去重并保持首次出现顺序，且不超过数量上限。
// 空集合是合法状态，表示本次没有附图；本函数只校验主键取值本身，**不校验图片是否真实存在或属于当前用户**：
// 归属判定由调用方通过 InspectionImageOwnership 在写入前另行完成，视觉链路则由 VisionImageSource 读取时拦截。
func normalizeImageIDs(input []int64, label string) ([]int64, error) {
	if len(input) > maxInspectionImages {
		return nil, invalid(fmt.Sprintf("%s不超过 %d 张", label, maxInspectionImages))
	}
	// seen 记录已经出现过的图片主键，用于去重；重复引用同一张图不会让证据变多。
	seen := make(map[int64]struct{}, len(input))
	// out 保存去重后的图片主键，初始化为空切片让「没有图片」序列化为空数组而不是 null。
	out := make([]int64, 0, len(input))
	// imageID 是当前遍历到的图片库主键。
	for _, imageID := range input {
		if imageID <= 0 || imageID > maxImageIDValue {
			return nil, invalid(fmt.Sprintf("%s必须是图片库中的有效图片", label))
		}
		// _, duplicated 表示该主键是否已经出现过；重复引用同一张图不会让证据变多。
		if _, duplicated := seen[imageID]; duplicated {
			continue
		}
		seen[imageID] = struct{}{}
		out = append(out, imageID)
	}
	return out, nil
}
