package resale

import (
	"context"
	"errors"
	"strings"
)

// 老商品接入的错误哨兵：接入只写一张采购单，但它会立刻改变发货门禁对该商品全部订单的判定，
// 因此每一个哨兵都必须落在「写库之前」，一旦返回就保证本次调用零写入。
var (
	// ErrListedItemNotFound 表示本地在售商品事实不存在或已软删；接入只能以本地 item_info 为唯一数据源。
	ErrListedItemNotFound = errors.New("本地在售商品不存在或已下架")
	// ErrListedItemAlreadyAdopted 表示该用户名下该商品已有仍可能成交的采购单；重复接入会产生第二张已上架采购单。
	ErrListedItemAlreadyAdopted = errors.New("该商品已接入转卖工作台")
	// ErrListedItemMultiSpec 表示该商品是多规格商品；多规格在售改价未实测，平台层已在本地拒绝，接入一律不建立采购单。
	ErrListedItemMultiSpec = errors.New("多规格商品不支持接入")
	// ErrPhysicalShipmentUnconfirmed 表示使用者未确认发货门禁行为变更；接入后该商品的全部订单（含已在途订单）
	// 都会被发货单号门禁判定为实物订单，未登记快递单号的订单不再被自动确认发货，因此缺失确认一律拒绝。
	ErrPhysicalShipmentUnconfirmed = errors.New("未确认发货单号门禁行为变更")
	// ErrListedItemPortMissing 表示组合根没有把接入必需的窄端口装配到采购台账仓储上。
	// 本用例 fail-closed：端口缺失时绝不降级为「跳过查重或跳过商品事实」，那等于让重复接入与多规格商品静默通过。
	ErrListedItemPortMissing = errors.New("老商品接入依赖端口未接入")
)

// ListedItemFact 是本地在售商品事实；只带接入真正需要的三项，不含价格、描述与任何凭证。
// 该结构刻意比数据库行窄：商品价格、详情与描述都不越过端口边界，接入因此不可能把平台原始快照带进台账。
type ListedItemFact struct {
	// Title 是本地商品标题，仅在请求未给标题时用于预填采购单标题。
	Title string
	// Category 是本地商品类目字段原文，仅在请求未给类目时用于预填采购单类目。
	// 该字段来自 item_info.item_category，本系统写入的是平台类目标识而不是类目名称，因此它只作为人工可核对的文本。
	Category string
	// IsMultiSpec 表示该商品是否为多规格商品；为真时接入必须拒绝。
	IsMultiSpec bool
}

// ListedItemCatalog 是按账号与平台商品标识读取本地在售商品事实的窄端口，由本包（消费者）定义。
// 实现方必须只返回未软删的商品：软删即下架，接入一件已下架商品会让采购单永久停在已上架状态。
type ListedItemCatalog interface {
	// GetListedItemFact 读取账号下指定商品的本地在售事实；不存在或已软删时返回 ErrListedItemNotFound。
	GetListedItemFact(ctx context.Context, cookieID, itemID string) (ListedItemFact, error)
}

// AdoptListedItemInput 是一次老商品接入的入参；金额单位一律为分。
type AdoptListedItemInput struct {
	// UserID 是发起接入的用户；采购单按用户归属。
	UserID int64
	// CookieID 是商品归属的账号标识。
	CookieID string
	// ItemID 是平台商品标识。
	ItemID string
	// Title 是采购单标题；空串时用本地商品标题预填。
	Title string
	// Category 是类目文本；空串时用本地商品类目预填。
	Category string
	// ConditionNote 是成色备注；老商品通常未知，允许为空。
	ConditionNote string
	// Accessories 是配件清单；老商品通常未知，允许为空。
	Accessories string
	// BuyPriceCents 是买入价，单位分。
	BuyPriceCents int64
	// BuyShippingCents 是买入运费，单位分。
	BuyShippingCents int64
	// SellShippingCents 是卖出运费，单位分；0 表示沿用成本参数默认值。
	SellShippingCents int64
	// TargetProfitCents 是目标毛利，单位分；0 表示沿用成本参数默认值。
	TargetProfitCents int64
	// FloorPriceCents 是人工显式指定的冻结底价，单位分；0 表示按成本公式推导。
	FloorPriceCents int64
	// BoughtAtUnix 是买入时间（Unix 秒），0 表示未知。
	BoughtAtUnix int64
	// ConfirmPhysicalShipment 表示使用者已确认发货门禁行为变更；为假一律拒绝。
	ConfirmPhysicalShipment bool
}

// AdoptListedItemResult 是一次老商品接入的结果。
type AdoptListedItemResult struct {
	// Purchase 是新建的采购单。
	Purchase Purchase
	// KnowledgeSyncAvailable 表示知识同步是否可用；老商品没有上架草稿，恒为 false。
	KnowledgeSyncAvailable bool
	// SaleRegistrationAvailable 表示销售登记是否可用；恒为 true。
	SaleRegistrationAvailable bool
	// ShipmentGateChanged 表示发货单号门禁行为是否已变更；恒为 true。
	ShipmentGateChanged bool
	// Notices 是必须展示给使用者的中文声明。
	Notices []string
}

// AdoptListedItem 把一件已在售的老商品接入转卖工作台，为它建立一张 status=listed 的采购单。
//
// 接入零平台请求：全程只读写本地 item_info 与采购台账，不参与账号级节流。
// 门禁顺序不可调整：先确认发货门禁变更，再查重，再读商品事实，最后才允许写库。
// 任何一步失败都保证零写入——接入一旦落库就会立刻改变发货门禁对该商品全部订单的判定，
// 因此不存在「已写入但本次调用返回失败」的可接受中间态。
//
// 本用例刻意不走 Service.normalize：normalize 会无条件把上架时间清零并按成本公式覆盖冻结底价，
// 而接入必须显式写入接入时刻作为上架时间（压货提醒的唯一权威起点），也必须允许人工显式指定底价。
func (s *Service) AdoptListedItem(ctx context.Context, input AdoptListedItemInput) (AdoptListedItemResult, error) {
	// 服务未装配时直接拒绝：本用例依赖服务持有的端口，缺服务就等于缺全部授权与事实来源。
	if s == nil {
		return AdoptListedItemResult{}, ErrListedItemPortMissing
	}
	// 二次确认必须最先校验：接入会改变该商品全部订单的发货门禁行为，未确认时连查重与读商品都不该发生。
	if !input.ConfirmPhysicalShipment {
		return AdoptListedItemResult{}, ErrPhysicalShipmentUnconfirmed
	}
	// trimmedCookieID、trimmedItemID 是去除首尾空白后的账号与商品标识；空白不算有效定位条件。
	trimmedCookieID, trimmedItemID := strings.TrimSpace(input.CookieID), strings.TrimSpace(input.ItemID)
	if input.UserID <= 0 || trimmedCookieID == "" || trimmedItemID == "" {
		return AdoptListedItemResult{}, invalid("账号与商品标识不能为空")
	}
	// finder、catalog、portErr 分别是查重端口、商品事实端口与端口断言结果。
	finder, catalog, portErr := resolveAdoptPorts(s.purchases)
	if portErr != nil {
		return AdoptListedItemResult{}, portErr
	}
	// fact、factErr 是通过查重与准入校验的本地在售商品事实与失败原因。
	fact, factErr := loadAdoptItemFact(ctx, finder, catalog, input.UserID, trimmedCookieID, trimmedItemID)
	if factErr != nil {
		return AdoptListedItemResult{}, factErr
	}
	// nowUnix 是本次接入使用的时钟读数（Unix 秒）；上架时间与创建、更新时间共用它，避免同一行出现两个时间基准。
	nowUnix := s.now()
	// purchase、buildErr 是通过字段校验与底价冻结的待写采购单与失败原因。
	purchase, buildErr := s.buildAdoptPurchase(ctx, input, fact, trimmedCookieID, trimmedItemID, nowUnix)
	if buildErr != nil {
		return AdoptListedItemResult{}, buildErr
	}
	purchase.CreatedAtUnix, purchase.UpdatedAtUnix = nowUnix, nowUnix
	// id、createErr 保存新采购单主键与写入失败原因。
	id, createErr := s.purchases.Create(ctx, purchase)
	if createErr != nil {
		return AdoptListedItemResult{}, createErr
	}
	// created、getErr 是回读后的采购单与回读失败原因；回读保证响应里的每一列都是落库事实而不是构造值。
	created, getErr := s.purchases.Get(ctx, input.UserID, id)
	if getErr != nil {
		return AdoptListedItemResult{}, getErr
	}
	return AdoptListedItemResult{
		Purchase:                  created,
		KnowledgeSyncAvailable:    false,
		SaleRegistrationAvailable: true,
		ShipmentGateChanged:       true,
		Notices:                   adoptNotices(),
	}, nil
}

// resolveAdoptPorts 从采购台账仓储上取出接入必需的两个窄端口。
// purchases 是采购台账持久化端口；返回值依次是查重端口、商品事实端口与端口缺失错误。
// 组合根把同一个数据库适配器同时交给采购台账与这两个窄端口，因此正常装配下断言必然成立；
// 断言失败时返回 ErrListedItemPortMissing 而不是静默降级：本用例的查重是唯一的重复接入防线。
func resolveAdoptPorts(purchases PurchaseRepository) (ListedPurchaseFinder, ListedItemCatalog, error) {
	// finder、finderOK 分别是带 user 过滤的采购单反查端口及其断言结果。
	finder, finderOK := purchases.(ListedPurchaseFinder)
	// catalog、catalogOK 分别是本地在售商品事实读取端口及其断言结果。
	catalog, catalogOK := purchases.(ListedItemCatalog)
	if !finderOK || !catalogOK {
		return nil, nil, ErrListedItemPortMissing
	}
	return finder, catalog, nil
}

// loadAdoptItemFact 依次执行查重与商品准入校验，零平台请求、零写入。
// ctx 是调用方上下文；finder 是带 user 过滤的查重端口；catalog 是本地在售商品事实端口；
// userID、cookieID、itemID 定位本次接入的目标。返回值是商品事实与拒绝原因。
//
// 查重必须走带 user 过滤的端口：按账号与商品标识判断存在性会向其他用户泄露「某商品是否已被别人接入」。
// 命中任意候选即拒绝：候选集合只含仍可能成交的采购单，命中意味着该商品已经有一张有效采购单。
func loadAdoptItemFact(ctx context.Context, finder ListedPurchaseFinder, catalog ListedItemCatalog, userID int64, cookieID, itemID string) (ListedItemFact, error) {
	// candidates、findErr 保存用户名下的采购单候选与反查失败原因；反查失败必须原样上抛，不能伪装成「没有接入过」。
	candidates, findErr := finder.FindByListedItem(ctx, userID, cookieID, itemID)
	if findErr != nil {
		return ListedItemFact{}, findErr
	}
	if len(candidates) > 0 {
		return ListedItemFact{}, ErrListedItemAlreadyAdopted
	}
	// fact、factErr 保存本地在售商品事实与读取失败原因。
	fact, factErr := catalog.GetListedItemFact(ctx, cookieID, itemID)
	if factErr != nil {
		// 商品不存在与已软删在业务上是同一件事：都不能接入，因此统一收敛到同一个哨兵，调用方不需要区分。
		if errors.Is(factErr, ErrListedItemNotFound) {
			return ListedItemFact{}, ErrListedItemNotFound
		}
		return ListedItemFact{}, factErr
	}
	if fact.IsMultiSpec {
		return ListedItemFact{}, ErrListedItemMultiSpec
	}
	return fact, nil
}

// buildAdoptPurchase 构造待写的采购单：预填缺省文本、执行字段校验并冻结底价。
// ctx 是调用方上下文；input 是接入入参；fact 是本地在售商品事实；cookieID、itemID 是去空白后的定位标识；
// nowUnix 是本次接入使用的时钟读数（Unix 秒），同时写入上架时间。
// 返回值是通过校验与底价冻结的采购单与失败原因；本函数不写库。
//
// 状态直接写已上架、上架时间直接写接入时刻：老商品已经在平台上在售，这两列是事实而不是待办状态。
// 上架时间不得留零——压货提醒以它为唯一权威起点，留零会让该采购单永远不出现在压货提醒里。
// 来源候选与原商品标识一律留零值与空串：接入没有筛选来源，也没有「买入的上家商品」这一事实。
func (s *Service) buildAdoptPurchase(ctx context.Context, input AdoptListedItemInput, fact ListedItemFact, cookieID, itemID string, nowUnix int64) (Purchase, error) {
	// purchase 是待写的采购单；金额与标识全部来自入参，缺省文本在下面按本地商品事实预填。
	purchase := Purchase{
		UserID:           input.UserID,
		Title:            strings.TrimSpace(input.Title),
		Category:         strings.TrimSpace(input.Category),
		ConditionNote:    strings.TrimSpace(input.ConditionNote),
		Accessories:      strings.TrimSpace(input.Accessories),
		BuyPriceCents:    input.BuyPriceCents,
		BuyShippingCents: input.BuyShippingCents,
		// 卖出运费与目标毛利保持入参原值：为 0 时由底价计算沿用成本参数默认值，响应里也据此表示「沿用默认」。
		SellShippingCents: input.SellShippingCents,
		TargetProfitCents: input.TargetProfitCents,
		Status:            "listed",
		ListedCookieID:    cookieID,
		ListedItemID:      itemID,
		BoughtAtUnix:      input.BoughtAtUnix,
		ListedAtUnix:      nowUnix,
	}
	if purchase.Title == "" {
		purchase.Title = strings.TrimSpace(fact.Title)
	}
	if purchase.Category == "" {
		purchase.Category = strings.TrimSpace(fact.Category)
	}
	// fieldErr 保存字段长度、金额非负与状态合法性校验的失败原因。
	if fieldErr := validatePurchaseFields(purchase); fieldErr != nil {
		return Purchase{}, fieldErr
	}
	// floorCents、floorErr 保存冻结底价与底价冻结失败原因。
	floorCents, floorErr := s.resolveAdoptFloor(ctx, input, purchase)
	if floorErr != nil {
		return Purchase{}, floorErr
	}
	purchase.FloorPriceCents = floorCents
	return purchase, nil
}

// resolveAdoptFloor 决定本次接入写入的冻结底价。
// ctx 是调用方上下文；input 是接入入参；purchase 是已通过字段校验的采购单。返回值是底价（单位分）与失败原因。
//
// 人工显式底价是允许的例外：老商品的成本事实往往不完整，使用者需要自己给出成本下限。
// 底价必须为正：零或负底价会让议价护栏静默失效、改价一律被拒，等于把护栏形同虚设。
func (s *Service) resolveAdoptFloor(ctx context.Context, input AdoptListedItemInput, purchase Purchase) (int64, error) {
	// 显式底价为负没有业务含义；为 0 表示未指定，按成本公式推导。
	if input.FloorPriceCents < 0 {
		return 0, invalid("冻结底价不能为负数")
	}
	if input.FloorPriceCents > 0 {
		return input.FloorPriceCents, nil
	}
	// settings、settingsErr 保存用户成本参数与读取失败原因；读取失败时不能按零费率放行，否则会算出偏低底价。
	settings, settingsErr := s.GetCostSettings(ctx, input.UserID)
	if settingsErr != nil {
		return 0, settingsErr
	}
	// sellShipping 是本单生效的卖出运费；单条为 0 时沿用成本参数默认值。
	sellShipping := purchase.SellShippingCents
	if sellShipping == 0 {
		sellShipping = settings.DefaultSellShippingCents
	}
	// targetProfit 是本单生效的目标毛利；单条为 0 时沿用成本参数默认值。
	targetProfit := purchase.TargetProfitCents
	if targetProfit == 0 {
		targetProfit = settings.DefaultTargetProfitCents
	}
	// floorCents、floorErr 保存按底价公式解出的最低售价（单位分）与公式无解原因。
	floorCents, floorErr := FloorPriceCents(CostBreakdown{
		BuyPriceCents:     purchase.BuyPriceCents,
		BuyShippingCents:  purchase.BuyShippingCents,
		SellShippingCents: sellShipping,
		TargetProfitCents: targetProfit,
		PlatformFeeBps:    settings.PlatformFeeBps,
		ReturnLossBps:     settings.ReturnLossBps,
	})
	if floorErr != nil {
		return 0, invalid("成本参数无效：平台服务费率与退货损耗率之和必须小于 100%")
	}
	if floorCents <= 0 {
		return 0, invalid("按成本公式推导的冻结底价必须为正，请补充成本或显式指定底价")
	}
	return floorCents, nil
}

// adoptNotices 返回必须展示给使用者的中文声明。
// 每次调用都返回新切片：声明是给调用方展示的，共享同一个底层数组会让一个调用方的改写污染另一个调用方。
//
// 声明必须包含下架后状态不自动变更这一事实：商品下架只软删 item_info 并禁用自动化规则，
// 不会改动采购单状态，因此采购单会永久停在已上架，使用者必须自己在台账里置为已放弃。
// 声明也必须如实说明知识同步不可用与未做虚拟类目预检：老商品没有上架草稿，
// 而本地类目字段只有平台类目标识、没有类目名称，无法按平台层口径做虚拟类目预检。
func adoptNotices() []string {
	return []string{
		"接入后该商品的所有订单（含已在途订单）都会被发货单号门禁判定为实物订单，未登记快递单号的订单不会再被自动确认发货。",
		"商品下架后采购单不会自动变更状态，请在台账手动置为已放弃。",
		"老商品没有上架草稿，知识库同步不可用；销售登记可正常使用。",
		"接入未做虚拟类目预检：本地只有平台类目标识而没有类目名称，疑似虚拟商品请勿接入，改价时平台会拦下。",
	}
}
