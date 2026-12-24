package resale

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// maxOrderIDRunes 是订单标识长度上限，与订单表主键列宽保持一致。
const maxOrderIDRunes = 128

// saleOrderStatuses 是允许登记为成交的订单状态（归一后），覆盖已付款及以后。
var saleOrderStatuses = map[string]struct{}{
	"pending_ship": {},
	"shipped":      {},
	"completed":    {},
	"refunding":    {},
}

// saleRejectedStatuses 是明确表示「不能登记成交」的订单状态（归一后），登记时返回 ErrOrderNotPaid。
// 未付款与已取消都是业务事实冲突：登记它们会让毛利成为假账。
var saleRejectedStatuses = map[string]struct{}{
	"processing": {},
	"cancelled":  {},
}

// Sale 是一条已登记的成交记录（应用模型）；金额单位一律为分。
type Sale struct {
	// ID 是销售单主键，新建前为 0。
	ID int64
	// UserID 是销售单所属用户；登记是人工行为，因此按用户归属而不是按账号归属。
	UserID int64
	// PurchaseID 是成交对应的采购单主键。
	PurchaseID int64
	// OrderID 是本地订单表中的订单标识；同一订单只能登记一条销售单。
	OrderID string
	// CookieID 是成交账号标识，取自订单的账号列。
	CookieID string
	// ItemID 是成交商品标识，取自订单的商品列。
	ItemID string
	// AmountCents 是整单成交金额，单位为分；金额不可解析时不得登记。
	AmountCents int64
	// Quantity 是订单数量原文，只作展示，不参与任何算术。
	Quantity string
	// OrderStatus 是登记时的订单状态原文，取值合法性由本包校验。
	OrderStatus string
	// Returned 表示该销售单是否已发生卖出退货。
	Returned bool
	// SoldAtUnix 是成交时间（Unix 秒），由调用方显式传入，缺省取服务当前时间。
	SoldAtUnix int64
	// CreatedAtUnix 是记录创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// SaleCandidate 是可登记为销售单的候选订单；金额解析在适配器完成，本包只消费解析结果。
type SaleCandidate struct {
	// OrderID 是候选订单标识。
	OrderID string
	// CookieID 是订单所属账号标识。
	CookieID string
	// ItemID 是订单商品标识。
	ItemID string
	// Amount 是订单金额原文，可能带货币符号与千位分隔符，也可能为空串。
	Amount string
	// AmountCents 是解析后的成交金额，单位为分；AmountValid 为 false 时恒为 0。
	AmountCents int64
	// AmountValid 表示金额是否解析成功；false 时该候选禁止登记。
	AmountValid bool
	// Quantity 是订单数量原文。
	Quantity string
	// OrderStatus 是订单状态原文。
	OrderStatus string
	// BuyerID 是买家标识，只作人工核对。
	BuyerID string
	// CreatedAt 是订单创建时间原文，只作展示。
	CreatedAt string
	// PaidAt 是订单付款时间原文，只作展示。
	PaidAt string
	// AlreadyRegistered 表示该订单是否已登记过销售单；前端据此禁用而不是隐藏。
	AlreadyRegistered bool
}

// SaleRepository 是销售单持久化端口（消费者定义，最小）。
type SaleRepository interface {
	// ListCandidates 按上架账号与上架商品读取该采购单可登记的候选订单。
	// 归属必须在实现方内限制到 userID；候选金额解析失败时 AmountValid 为 false 且不报错。
	ListCandidates(ctx context.Context, userID int64, cookieID, itemID string) ([]SaleCandidate, error)
	// GetCandidateOrder 读取单条订单事实；不存在、已逻辑删除或不属于该用户时返回 ErrOrderNotFound。
	GetCandidateOrder(ctx context.Context, userID int64, orderID string) (SaleCandidate, error)
	// List 按成交时间倒序返回该用户的销售单。
	List(ctx context.Context, userID int64) ([]Sale, error)
	// ListByPurchase 按成交时间倒序返回该采购单名下的销售单。
	ListByPurchase(ctx context.Context, userID, purchaseID int64) ([]Sale, error)
	// Get 读取用户名下的单条销售单；不存在或不属于该用户时返回 ErrSaleNotFound。
	Get(ctx context.Context, userID, id int64) (Sale, error)
	// GetByOrderID 按订单标识读取销售单；该用户尚未登记该订单时返回 ErrSaleNotFound。
	GetByOrderID(ctx context.Context, userID int64, orderID string) (Sale, error)
}

// ResaleWriter 是转卖写入事务内的窄写入能力；实现方不得向上层暴露数据库事务类型。
//
// 刻意只提供本批需要的四个方法：状态更新走条件写入而不是全字段覆盖，
// 全字段覆盖会重算并覆盖冻结底价，也容易丢上架时间。
type ResaleWriter interface {
	// CreateSale 写入一条销售单并返回主键；同一订单重复登记返回 ErrSaleAlreadyExists。
	CreateSale(ctx context.Context, sale Sale) (int64, error)
	// MarkSaleReturned 把指定销售单标记为已发生卖出退货；记录不存在或不属于该用户时返回 ErrSaleNotFound。
	MarkSaleReturned(ctx context.Context, userID, purchaseID, saleID int64, updatedAtUnix int64) error
	// CreateReturn 写入一条退货记录并返回主键。
	CreateReturn(ctx context.Context, record Return) (int64, error)
	// UpdatePurchaseStatus 只更新采购单状态与更新时间；记录不存在或不属于该用户时返回 ErrPurchaseNotFound。
	UpdatePurchaseStatus(ctx context.Context, userID, purchaseID int64, status string, updatedAtUnix int64) error
}

// ResaleUnitOfWork 是转卖跨仓储写入的事务边界，由基础设施适配器实现。
type ResaleUnitOfWork interface {
	// WithTransaction 在单个事务中执行 work，并负责提交或回滚；work 返回错误时全部写入原子回滚。
	WithTransaction(ctx context.Context, work func(ResaleWriter) error) error
}

// SaleService 负责候选订单读取、销售单登记与销售单列表。
//
// 全程只读本地订单事实与使用者录入，不发起任何平台请求，也不读取或解密任何账号凭证。
type SaleService struct {
	// sales 保存销售单与候选订单读取。
	sales SaleRepository
	// purchases 校验采购单归属与上架连接键。
	purchases PurchaseRepository
	// writes 提供跨仓储原子写入；登记销售单必须同时改采购单状态。
	writes ResaleUnitOfWork
	// now 返回当前 Unix 秒，用于写入创建、更新与缺省成交时间。
	now clock
}

// NewSaleService 构造销售单服务并校验必需端口；任一端口为 nil 都返回错误，避免半构造对象被使用。
func NewSaleService(sales SaleRepository, purchases PurchaseRepository, writes ResaleUnitOfWork) (*SaleService, error) {
	if sales == nil || purchases == nil || writes == nil {
		return nil, errors.New("销售单服务依赖端口不能为空")
	}
	// now 默认取系统时钟；秒级足够满足成交时间粒度。
	return &SaleService{sales: sales, purchases: purchases, writes: writes, now: func() int64 { return time.Now().Unix() }}, nil
}

// ListSaleCandidates 返回该采购单可登记的候选订单。
//
// 候选按上架账号与上架商品反查订单，因此采购单必须带齐上架连接键：
// 未上架的采购单没有连接键，此时返回 ValidationError 而不是空列表——空列表会让使用者以为订单丢了。
// 刻意不校验采购单状态：已售采购单仍要列出候选并标记已登记，供前端禁用而不是隐藏，
// 「能否登记成交」由 RegisterSale 按状态严格判定，本方法只负责如实呈现订单事实。
func (s *SaleService) ListSaleCandidates(ctx context.Context, userID, purchaseID int64) ([]SaleCandidate, error) {
	// purchase、getErr 保存采购单与读取失败原因。
	purchase, getErr := s.purchases.Get(ctx, userID, purchaseID)
	if getErr != nil {
		return nil, getErr
	}
	// cookieID、itemID 是该采购单的上架连接键；任一为空都无法反查订单。
	cookieID, itemID := strings.TrimSpace(purchase.ListedCookieID), strings.TrimSpace(purchase.ListedItemID)
	if cookieID == "" || itemID == "" {
		return nil, invalid("采购单尚未上架，没有可登记的成交订单")
	}
	return s.sales.ListCandidates(ctx, userID, cookieID, itemID)
}

// RegisterSale 登记一条成交：核对订单事实与连接键后，在单个事务内写销售单并把采购单改为已售。
//
// 核对顺序不可调整：订单必须存在且属于该用户、连接键必须与采购单上架信息完全相等、
// 订单状态必须在白名单内、金额必须可解析——任一不满足都不写入任何数据。
// 重复登记由订单唯一索引拦截并转成 ErrSaleAlreadyExists，本方法不做先查后插（那会留下竞态窗口）。
// soldAtUnix 为 0 时取服务当前时间；成交时间不从订单时间文本自动解析（平台时间格式未实测）。
func (s *SaleService) RegisterSale(ctx context.Context, userID, purchaseID int64, input Sale) (Sale, error) {
	// purchase、getErr 保存采购单与读取失败原因。
	purchase, getErr := s.purchases.Get(ctx, userID, purchaseID)
	if getErr != nil {
		return Sale{}, getErr
	}
	if purchase.Status != "listed" {
		return Sale{}, invalid("只有已上架的采购单才能登记成交")
	}
	// orderID 是去除首尾空白后的订单标识。
	orderID := strings.TrimSpace(input.OrderID)
	if orderID == "" {
		return Sale{}, invalid("订单标识必填")
	}
	if utf8.RuneCountInString(orderID) > maxOrderIDRunes {
		return Sale{}, invalid(fmt.Sprintf("订单标识不超过 %d 个字符", maxOrderIDRunes))
	}
	// candidate、candidateErr 保存订单事实与读取失败原因；订单不存在时返回 ErrOrderNotFound。
	candidate, candidateErr := s.sales.GetCandidateOrder(ctx, userID, orderID)
	if candidateErr != nil {
		return Sale{}, candidateErr
	}
	// 连接键必须与采购单上架信息完全相等：销售单靠它与采购单关联，不等就是登记到别的账号或商品上。
	if candidate.CookieID != purchase.ListedCookieID || candidate.ItemID != purchase.ListedItemID {
		return Sale{}, invalid("订单不属于该采购单的上架账号与商品")
	}
	// orderStatusErr 保存订单状态校验的失败原因。
	if orderStatusErr := validateSaleOrderStatus(candidate.OrderStatus); orderStatusErr != nil {
		return Sale{}, orderStatusErr
	}
	if !candidate.AmountValid {
		return Sale{}, invalid("订单金额无法解析，不能登记成交")
	}
	// now 是本次写入使用的 Unix 秒；创建、更新时间与缺省成交时间共用同一时间戳。
	now := s.now()
	// soldAtUnix 是成交时间；调用方显式传入优先，负数视为未填写。
	soldAtUnix := input.SoldAtUnix
	if soldAtUnix < 0 {
		return Sale{}, invalid("成交时间不能为负数")
	}
	if soldAtUnix == 0 {
		soldAtUnix = now
	}
	// sale 是补全归属与订单事实后的销售单；数量与状态一律取订单原文，不接受调用方覆盖。
	sale := Sale{
		UserID:        userID,
		PurchaseID:    purchaseID,
		OrderID:       orderID,
		CookieID:      candidate.CookieID,
		ItemID:        candidate.ItemID,
		AmountCents:   candidate.AmountCents,
		Quantity:      candidate.Quantity,
		OrderStatus:   candidate.OrderStatus,
		SoldAtUnix:    soldAtUnix,
		CreatedAtUnix: now,
		UpdatedAtUnix: now,
	}
	// saleID 保存事务内新销售单主键。
	var saleID int64
	// writeErr 保存跨仓储写入的失败原因；事务回滚后不留销售单，也不改采购单状态。
	writeErr := s.writes.WithTransaction(ctx, func(writer ResaleWriter) error {
		// id、createErr 保存新销售单主键与写入失败原因。
		id, createErr := writer.CreateSale(ctx, sale)
		if createErr != nil {
			return createErr
		}
		saleID = id
		// statusErr 保存采购单状态改写的失败原因；失败时整笔事务回滚。
		if statusErr := writer.UpdatePurchaseStatus(ctx, userID, purchaseID, "sold", now); statusErr != nil {
			return statusErr
		}
		return nil
	})
	if writeErr != nil {
		return Sale{}, writeErr
	}
	sale.ID = saleID
	return sale, nil
}

// ListSales 按成交时间倒序返回该用户的销售单。
func (s *SaleService) ListSales(ctx context.Context, userID int64) ([]Sale, error) {
	return s.sales.List(ctx, userID)
}

// ListSalesByPurchase 按成交时间倒序返回该采购单名下的销售单。
// 采购单不存在或不属于该用户时返回 ErrPurchaseNotFound，不暴露别人的成交金额。
func (s *SaleService) ListSalesByPurchase(ctx context.Context, userID, purchaseID int64) ([]Sale, error) {
	// _, getErr 保存采购单归属校验的失败原因。
	if _, getErr := s.purchases.Get(ctx, userID, purchaseID); getErr != nil {
		return nil, getErr
	}
	return s.sales.ListByPurchase(ctx, userID, purchaseID)
}

// validateSaleOrderStatus 校验订单状态是否允许登记成交。
// normalized 是调用方按平台状态映射归一后的状态文本；本包只比较归一结果，不解释平台状态码。
// 未付款与已取消返回 ErrOrderNotPaid（409），无法识别或不在白名单内的取值返回 ValidationError（400）。
func validateSaleOrderStatus(normalized string) error {
	// allowed 表示该状态在白名单内：已付款及以后的订单都可以登记成交。
	if _, allowed := saleOrderStatuses[normalized]; allowed {
		return nil
	}
	// rejected 表示该状态是明确的业务事实冲突（未付款或已取消），必须与无法识别的取值分开处理。
	if _, rejected := saleRejectedStatuses[normalized]; rejected {
		return ErrOrderNotPaid
	}
	return invalid("订单状态无法识别，不能登记成交")
}
