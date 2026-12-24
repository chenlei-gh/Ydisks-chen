package resale

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// returnKinds 是退货类型允许的全部取值；卖出退货与买入退款都落到同一件货上。
var returnKinds = map[string]struct{}{
	"sell_return": {},
	"buy_refund":  {},
}

// returnResponsibilities 是责任方允许的全部取值；取值合法性只在本包校验，迁移不写 CHECK。
var returnResponsibilities = map[string]struct{}{
	"seller":   {},
	"buyer":    {},
	"carrier":  {},
	"platform": {},
}

// Return 是一条退货对账记录（应用模型）；金额单位一律为分。
//
// 记录是追加式事实：没有更新与删除语义，覆盖会让毛利核算读到被改写的历史。
type Return struct {
	// ID 是退货记录主键，新建前为 0。
	ID int64
	// UserID 是退货记录所属用户；退货对账是人工行为，因此按用户归属而不是按账号归属。
	UserID int64
	// PurchaseID 是退货对应的采购单主键，也是本模型唯一的归属键。
	PurchaseID int64
	// SaleID 是卖出退货指向的销售单主键；买入退款没有销售单，恒为 0。
	SaleID int64
	// Kind 是退货类型，取值为 sell_return 或 buy_refund。
	Kind string
	// Responsibility 是责任方，取值为 seller / buyer / carrier / platform。
	Responsibility string
	// RefundCents 是退款金额，单位为分；0 表示未填写或全额不退。
	RefundCents int64
	// ActualLossCents 是使用者填写的实际损失，单位为分；系统只原样接受，不重算也不覆盖。
	ActualLossCents int64
	// Note 是退货说明文本；为空串表示未填写。
	Note string
	// OccurredAtUnix 是退货实际发生时间（Unix 秒），0 表示由服务按当前时间写入。
	OccurredAtUnix int64
	// CreatedAtUnix 是记录写入时间（Unix 秒）。
	CreatedAtUnix int64
}

// ReturnRepository 是退货对账持久化端口（消费者定义，最小）。
//
// 该端口刻意不提供更新与删除方法：退货是事实记录，覆盖或删除会让实际净利读到被改写的历史。
type ReturnRepository interface {
	// ListByPurchase 按发生时间倒序返回该采购单名下的全部退货记录。
	ListByPurchase(ctx context.Context, userID, purchaseID int64) ([]Return, error)
	// ListByUser 按发生时间倒序返回该用户名下的全部退货记录，供毛利看板聚合实际损失。
	ListByUser(ctx context.Context, userID int64) ([]Return, error)
	// Get 读取用户名下的单条退货记录；不存在或不属于该用户时返回 ErrReturnNotFound。
	Get(ctx context.Context, userID, id int64) (Return, error)
}

// ReturnService 负责退货对账录入与读取。
//
// 全程只读本地事实与使用者录入，不发起任何平台请求。
type ReturnService struct {
	// repo 保存退货记录。
	repo ReturnRepository
	// purchases 校验采购单归属与买入退款要求的状态。
	purchases PurchaseRepository
	// sales 校验卖出退货指向的销售单归属与是否已退货。
	sales SaleRepository
	// writes 提供跨仓储原子写入；退货记录、销售单标记与采购单状态必须同事务提交。
	writes ResaleUnitOfWork
	// now 返回当前 Unix 秒，用于写入创建时间与缺省发生时间。
	now clock
}

// NewReturnService 构造退货对账服务并校验必需端口；任一端口为 nil 都返回错误，避免半构造对象被使用。
func NewReturnService(repo ReturnRepository, purchases PurchaseRepository, sales SaleRepository, writes ResaleUnitOfWork) (*ReturnService, error) {
	if repo == nil || purchases == nil || sales == nil || writes == nil {
		return nil, errors.New("退货对账服务依赖端口不能为空")
	}
	// now 默认取系统时钟；秒级足够满足退货时间粒度。
	return &ReturnService{repo: repo, purchases: purchases, sales: sales, writes: writes, now: func() int64 { return time.Now().Unix() }}, nil
}

// ListReturns 返回该采购单名下的全部退货记录，按发生时间倒序。
// 采购单不存在或不属于该用户时返回 ErrPurchaseNotFound。
func (s *ReturnService) ListReturns(ctx context.Context, userID, purchaseID int64) ([]Return, error) {
	// _, getErr 保存采购单归属校验的失败原因；读不到采购单就不允许列出它的退货记录。
	if _, getErr := s.purchases.Get(ctx, userID, purchaseID); getErr != nil {
		return nil, getErr
	}
	return s.repo.ListByPurchase(ctx, userID, purchaseID)
}

// AddReturn 登记一条退货对账记录，并按「货是否还在我手上」同步标记销售单或采购单状态。
//
// 卖出退货只标记销售单、不改采购单状态（货回到我手上，可重新上架）；
// 买入退款把采购单改为已退货，这是本包唯一新增的显式状态边。
// 三件事在同一个事务内完成，任一失败整体回滚，不留半条记录。
// 实际损失由使用者填写：图片与文本判断不出货损，系统只原样接受，不重算也不覆盖。
func (s *ReturnService) AddReturn(ctx context.Context, userID, purchaseID int64, input Return) (Return, error) {
	// purchase、getErr 保存采购单与读取失败原因；退货必须挂在已存在的采购单上。
	purchase, getErr := s.purchases.Get(ctx, userID, purchaseID)
	if getErr != nil {
		return Return{}, getErr
	}
	// normalized、validationErr 保存归一化后的记录与校验失败原因。
	normalized, validationErr := normalizeReturn(userID, purchaseID, input)
	if validationErr != nil {
		return Return{}, validationErr
	}
	// now 是本次写入使用的 Unix 秒，创建时间与缺省发生时间共用同一时间戳。
	now := s.now()
	normalized.CreatedAtUnix = now
	if normalized.OccurredAtUnix == 0 {
		normalized.OccurredAtUnix = now
	}
	// saleMarkErr 保存销售单前置校验的失败原因；校验必须发生在写事务之前，避免写入后才发现不可标记。
	if saleMarkErr := s.validateReturnTarget(ctx, userID, purchase, normalized); saleMarkErr != nil {
		return Return{}, saleMarkErr
	}
	// returnID 保存事务内新退货记录主键。
	var returnID int64
	// writeErr 保存跨仓储写入的失败原因；事务回滚后不留退货记录，也不改任何状态。
	writeErr := s.writes.WithTransaction(ctx, func(writer ResaleWriter) error {
		// id、createErr 保存新退货记录主键与写入失败原因。
		id, createErr := writer.CreateReturn(ctx, normalized)
		if createErr != nil {
			return createErr
		}
		returnID = id
		// markErr 保存状态同步的失败原因；失败时整笔事务回滚。
		if markErr := applyReturnState(ctx, writer, userID, purchaseID, normalized, now); markErr != nil {
			return markErr
		}
		return nil
	})
	if writeErr != nil {
		return Return{}, writeErr
	}
	normalized.ID = returnID
	return normalized, nil
}

// validateReturnTarget 校验退货指向的销售单归属、是否已退货，以及买入退款要求的采购单状态。
//
// 同一销售单只能登记一次卖出退货：重复登记会让同一笔损失在实际净利里被扣两次。
// 买入退款要求采购单当前为已售，这是「已售 → 已退货」这条唯一状态边的起点。
func (s *ReturnService) validateReturnTarget(ctx context.Context, userID int64, purchase Purchase, record Return) error {
	if record.Kind == "buy_refund" {
		if purchase.Status != "sold" {
			return invalid("只有已售出的采购单才能登记买入退款")
		}
		return nil
	}
	// sale、saleErr 保存销售单与读取失败原因；销售单不存在或不属于该用户时原样返回 ErrSaleNotFound。
	sale, saleErr := s.sales.Get(ctx, userID, record.SaleID)
	if saleErr != nil {
		return saleErr
	}
	if sale.PurchaseID != purchase.ID {
		return invalid("销售单不属于该采购单")
	}
	if sale.Returned {
		return invalid("该销售单已登记过退货，不能重复登记")
	}
	return nil
}

// applyReturnState 在事务内同步退货对应的状态：卖出退货只标记销售单，买入退款只改采购单状态。
// 该函数不校验输入，校验由 validateReturnTarget 在进入事务前完成。
func applyReturnState(ctx context.Context, writer ResaleWriter, userID, purchaseID int64, record Return, nowUnix int64) error {
	if record.Kind == "buy_refund" {
		return writer.UpdatePurchaseStatus(ctx, userID, purchaseID, "returned", nowUnix)
	}
	return writer.MarkSaleReturned(ctx, userID, purchaseID, record.SaleID, nowUnix)
}

// normalizeReturn 清理文本并校验退货记录的取值、金额非负与销售单主键一致性，返回可直接入库的记录。
func normalizeReturn(userID, purchaseID int64, input Return) (Return, error) {
	// normalized 是去除首尾空白后的记录副本。
	normalized := Return{
		UserID:          userID,
		PurchaseID:      purchaseID,
		SaleID:          input.SaleID,
		Kind:            strings.TrimSpace(input.Kind),
		Responsibility:  strings.TrimSpace(input.Responsibility),
		RefundCents:     input.RefundCents,
		ActualLossCents: input.ActualLossCents,
		Note:            strings.TrimSpace(input.Note),
		OccurredAtUnix:  input.OccurredAtUnix,
	}
	// _, kindAllowed 表示退货类型是否在允许集合内；不做「未知即通过」的兜底。
	if _, kindAllowed := returnKinds[normalized.Kind]; !kindAllowed {
		return Return{}, invalid("退货类型无效，只能是卖出退货或买入退款")
	}
	// _, responsibilityAllowed 表示责任方是否在允许集合内。
	if _, responsibilityAllowed := returnResponsibilities[normalized.Responsibility]; !responsibilityAllowed {
		return Return{}, invalid("责任方无效")
	}
	if normalized.RefundCents < 0 || normalized.ActualLossCents < 0 {
		return Return{}, invalid("退款金额与实际损失不能为负数")
	}
	if normalized.OccurredAtUnix < 0 {
		return Return{}, invalid("退货时间不能为负数")
	}
	if utf8.RuneCountInString(normalized.Note) > maxNoteRunes {
		return Return{}, invalid(fmt.Sprintf("退货说明不超过 %d 个字符", maxNoteRunes))
	}
	// 卖出退货必须指向具体销售单；买入退款没有销售单，主键必须是 0（列类型为整数，刻意不加外键）。
	if normalized.Kind == "sell_return" {
		if normalized.SaleID <= 0 {
			return Return{}, invalid("卖出退货必须指定销售单")
		}
	} else if normalized.SaleID != 0 {
		return Return{}, invalid("买入退款不能指定销售单")
	}
	return normalized, nil
}
