package resale

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"
)

// profitDetailHardLimit 是明细读取的硬上限，必须与 db 层销售单与退货列表的硬上限保持一致。
// db 层超出上限时静默截断，应用层按「条数达到上限」判定可能被截断，并在响应里显式标记 truncated。
const profitDetailHardLimit = 500

// unknownPurchaseTitle 是采购单明细读不到时使用的批次展示名。
// 采购单被删除后其成交仍然存在：不得丢弃这些成交，否则看板会少算收入。
const unknownPurchaseTitle = "未知批次"

// ProfitTotals 是一组成交与退货的毛利汇总；金额单位一律为分，允许为负（亏损必须如实呈现）。
type ProfitTotals struct {
	// SaleCount 是参与统计的未退货成交笔数。
	SaleCount int
	// GrossCents 是毛利合计。
	GrossCents int64
	// PlatformFeeCents 是平台服务费合计。
	PlatformFeeCents int64
	// ReturnLossCents 是按费率折算的退货损耗预期值合计，与 ActualLossCents 并列呈现、不得叠加。
	ReturnLossCents int64
	// EstimatedNetCents 是预估净利合计。
	EstimatedNetCents int64
	// ActualLossCents 是已发生的实际损失合计。
	ActualLossCents int64
	// ActualNetCents 是实际净利合计：毛利 − 平台服务费 − 实际损失。
	ActualNetCents int64
}

// ProfitCategoryRow 是按类目聚合的毛利行。
type ProfitCategoryRow struct {
	// Category 是采购单类目文本；采购单读不到时为空串。
	Category string
	// Totals 是该类目的毛利汇总。
	Totals ProfitTotals
}

// ProfitPurchaseRow 是按批次（采购单）聚合的毛利行。
type ProfitPurchaseRow struct {
	// PurchaseID 是采购单主键。
	PurchaseID int64
	// Title 是采购单标题；采购单读不到时为 unknownPurchaseTitle。
	Title string
	// Category 是采购单类目文本；采购单读不到时为空串。
	Category string
	// CostKnown 表示买入成本是否可读；为 false 时成本按 0 计入，毛利偏高，只用于提示。
	CostKnown bool
	// Totals 是该批次的毛利汇总。
	Totals ProfitTotals
}

// ProfitMonthRow 是按成交月份聚合的毛利行。
// 时间维度只统计成交本身：退货损失归属采购单，按类目与批次呈现，不按成交月份分摊。
type ProfitMonthRow struct {
	// Month 是成交月份，格式为 YYYY-MM（UTC）。
	Month string
	// SaleCount 是该月的未退货成交笔数。
	SaleCount int
	// GrossCents 是该月的毛利合计。
	GrossCents int64
	// PlatformFeeCents 是该月的平台服务费合计。
	PlatformFeeCents int64
	// ReturnLossCents 是该月的退货损耗预期值合计。
	ReturnLossCents int64
	// EstimatedNetCents 是该月的预估净利合计。
	EstimatedNetCents int64
}

// ProfitSummary 是毛利看板的完整结论；金额单位一律为分。
type ProfitSummary struct {
	// Totals 是全部成交与退货的汇总。
	Totals ProfitTotals
	// ByCategory 是按类目聚合的行，按实际净利降序。
	ByCategory []ProfitCategoryRow
	// ByPurchase 是按批次聚合的行，按实际净利降序。
	ByPurchase []ProfitPurchaseRow
	// ByMonth 是按成交月份聚合的行，按月份倒序。
	ByMonth []ProfitMonthRow
	// Truncated 表示明细读取可能已被硬上限截断；为 true 时看板不得被当作完整数据。
	Truncated bool
	// Warnings 是可直接展示的中文警示。
	Warnings []string
}

// PurchasePressure 是单条采购单的压货提醒；系统只提示，不调用任何改价接口。
type PurchasePressure struct {
	// PurchaseID 是采购单主键。
	PurchaseID int64
	// Title 是采购单标题。
	Title string
	// Category 是采购单类目文本。
	Category string
	// ListedCookieID 是上架账号标识。
	ListedCookieID string
	// ListedItemID 是上架后的平台商品标识。
	ListedItemID string
	// ListedAtUnix 是上架时间（Unix 秒），恒为正。
	ListedAtUnix int64
	// Advice 是压货天数与降价建议。
	Advice PressureAdvice
}

// ProfitService 负责毛利看板聚合、压货提醒与类目流动性。
//
// 聚合与算术全部在本包完成：毛利口径必须只有一处，db 层只提供明细，避免 SQL 与 Go 出现两套算术。
// 全程只读本地事实，不发起任何平台请求。
type ProfitService struct {
	// purchases 读取采购单明细，提供买入成本与类目。
	purchases PurchaseRepository
	// sales 读取销售单明细。
	sales SaleRepository
	// returns 读取退货明细，提供实际损失。
	returns ReturnRepository
	// costs 读取成本参数，提供费率与压货阈值。
	costs CostSettingsRepository
	// liquidity 读取已售耗时明细，供类目流动性统计。
	liquidity LiquidityReader
	// now 返回当前 Unix 秒，用于计算压货天数。
	now clock
}

// NewProfitService 构造毛利服务并校验必需端口；任一端口为 nil 都返回错误，避免半构造对象被使用。
func NewProfitService(purchases PurchaseRepository, sales SaleRepository, returns ReturnRepository, costs CostSettingsRepository, liquidity LiquidityReader) (*ProfitService, error) {
	if purchases == nil || sales == nil || returns == nil || costs == nil || liquidity == nil {
		return nil, errors.New("毛利服务依赖端口不能为空")
	}
	// now 默认取系统时钟；秒级足够满足压货天数粒度。
	return &ProfitService{
		purchases: purchases,
		sales:     sales,
		returns:   returns,
		costs:     costs,
		liquidity: liquidity,
		now:       func() int64 { return time.Now().Unix() },
	}, nil
}

// ProfitService 必须满足筛选服务依赖的类目流动性端口；编译期断言防止签名漂移。
var _ LiquidityStatsReader = (*ProfitService)(nil)

// LiquiditySurvivalByCategory 按类目返回含右删失的 Kaplan-Meier 流动性估计。
// nowUnix 由服务注入时钟提供并传给读取端口，由端口物化统计截止时的右删失观测；读取失败原样上抛。
func (s *ProfitService) LiquiditySurvivalByCategory(ctx context.Context, userID int64, category string) (LiquiditySurvivalStats, error) {
	// rows、rowsErr 保存截至当前时刻的售出与右删失观测及读取失败原因。
	rows, rowsErr := s.liquidity.ListLiquidityObservations(ctx, userID, s.now())
	if rowsErr != nil {
		return LiquiditySurvivalStats{}, rowsErr
	}
	return liquiditySurvivalByCategory(rows, category), nil
}

// LiquidityStatsByCategory 按类目返回筛选所需的流动性参照。
// 右删失不计入成交笔数；只有 Kaplan-Meier 生存率达到中位数时才返回中位天数，否则保持 0 表示未知。
// 读取失败必须报错而不是静默降级为「流动性未知」：静默降级会让使用者以为没有历史成交。
func (s *ProfitService) LiquidityStatsByCategory(ctx context.Context, userID int64, category string) (LiquidityStats, error) {
	// survival、err 保存含右删失的流动性估计与读取失败原因。
	survival, err := s.LiquiditySurvivalByCategory(ctx, userID, category)
	if err != nil {
		return LiquidityStats{}, err
	}
	// medianDays 仅在生存率达到中位数时保留，未达到时不能用 0 天伪装成当天成交。
	medianDays := 0
	if survival.MedianReached {
		medianDays = survival.MedianDaysToSell
	}
	return LiquidityStats{SoldCount: survival.SoldCount, MedianDaysToSell: medianDays}, nil
}

// SummarizeProfits 读取明细并按类目、批次与成交月份聚合毛利。
//
// 只统计未退货的成交：退货成交不代表正常毛利。退货实际损失按采购单归属并全部计入，
// 买入退款的损失同样是损失。采购单读不到时该成交归入空类目与「未知批次」，不得丢弃。
func (s *ProfitService) SummarizeProfits(ctx context.Context, userID int64) (ProfitSummary, error) {
	// settings、settingsErr 保存成本参数与读取失败原因。
	settings, settingsErr := s.costSettings(ctx, userID)
	if settingsErr != nil {
		return ProfitSummary{}, settingsErr
	}
	// purchaseList、purchaseErr 保存采购单明细与读取失败原因。
	purchaseList, purchaseErr := s.purchases.List(ctx, userID, "")
	if purchaseErr != nil {
		return ProfitSummary{}, purchaseErr
	}
	// saleList、saleErr 保存销售单明细与读取失败原因。
	saleList, saleErr := s.sales.List(ctx, userID)
	if saleErr != nil {
		return ProfitSummary{}, saleErr
	}
	// returnList、returnErr 保存退货明细与读取失败原因。
	returnList, returnErr := s.returns.ListByUser(ctx, userID)
	if returnErr != nil {
		return ProfitSummary{}, returnErr
	}
	// purchaseByID 按主键索引采购单，供成交与退货归属时查询成本与类目。
	purchaseByID := make(map[int64]Purchase, len(purchaseList))
	// purchase 是当前遍历的采购单。
	for _, purchase := range purchaseList {
		purchaseByID[purchase.ID] = purchase
	}
	// categoryAccs 按类目文本聚合毛利；类目为空串的成交归入空串键，不会被丢弃。
	categoryAccs := make(map[string]*profitAccumulator)
	// purchaseAccs 按采购单主键聚合毛利；一个批次可能对应多笔成交与多笔退货。
	purchaseAccs := make(map[int64]*profitAccumulator)
	// monthAccs 按成交月份（UTC）聚合毛利；时间维度只统计成交，不含实际损失。
	monthAccs := make(map[string]*profitAccumulator)
	// totalAcc 是全量汇总累加器。
	totalAcc := &profitAccumulator{}
	// unknownCostSales 记录成本不可读的成交笔数，用于生成警示。
	unknownCostSales := 0
	// sale 是当前遍历的销售单；已退货的成交不代表正常毛利，刻意排除。
	for _, sale := range saleList {
		if sale.Returned {
			continue
		}
		// purchase、purchaseFound 保存该成交对应的采购单与是否读得到。
		purchase, purchaseFound := purchaseByID[sale.PurchaseID]
		if !purchaseFound {
			unknownCostSales++
		}
		// result 是按本包唯一毛利口径算出的单笔结果；采购单读不到时成本按 0 计入并另行警示。
		result := CalculateProfit(profitInputFor(sale, purchase, settings))
		totalAcc.addSale(result)
		// categoryKey 是该成交归属的类目；采购单读不到时为空串。
		categoryKey := purchase.Category
		accumulatorFor(categoryAccs, categoryKey).addSale(result)
		accumulatorFor(purchaseAccs, sale.PurchaseID).addSale(result)
		// monthKey 是成交月份（UTC），格式为 YYYY-MM。
		monthKey := time.Unix(sale.SoldAtUnix, 0).UTC().Format("2006-01")
		accumulatorFor(monthAccs, monthKey).addSale(result)
	}
	// record 是当前遍历的退货记录；全部退货记录都计入实际损失，买入退款的损失同样是损失。
	for _, record := range returnList {
		totalAcc.addLoss(record.ActualLossCents)
		// purchase、purchaseFound 保存该退货对应的采购单与是否读得到。
		purchase, purchaseFound := purchaseByID[record.PurchaseID]
		// categoryKey 是该退货归属的类目；采购单读不到时为空串。
		categoryKey := ""
		if purchaseFound {
			categoryKey = purchase.Category
		}
		accumulatorFor(categoryAccs, categoryKey).addLoss(record.ActualLossCents)
		accumulatorFor(purchaseAccs, record.PurchaseID).addLoss(record.ActualLossCents)
	}
	// summary 是本次聚合的结论；三个维度初始化为空切片，让「没有数据」序列化为空数组而不是 null。
	summary := ProfitSummary{
		Totals:     totalAcc.totals(),
		ByCategory: make([]ProfitCategoryRow, 0, len(categoryAccs)),
		ByPurchase: make([]ProfitPurchaseRow, 0, len(purchaseAccs)),
		ByMonth:    make([]ProfitMonthRow, 0, len(monthAccs)),
		Truncated:  len(saleList) >= profitDetailHardLimit || len(returnList) >= profitDetailHardLimit,
		Warnings:   make([]string, 0, 2),
	}
	// category、acc 是当前遍历的类目聚合项。
	for category, acc := range categoryAccs {
		summary.ByCategory = append(summary.ByCategory, ProfitCategoryRow{Category: category, Totals: acc.totals()})
	}
	// purchaseID、acc 是当前遍历的批次聚合项。
	for purchaseID, acc := range purchaseAccs {
		// purchase、purchaseFound 保存该批次对应的采购单与是否读得到。
		purchase, purchaseFound := purchaseByID[purchaseID]
		// title、category 是该批次的展示文本；采购单读不到时用占位名与空类目。
		title, category := unknownPurchaseTitle, ""
		if purchaseFound {
			title, category = purchase.Title, purchase.Category
		}
		summary.ByPurchase = append(summary.ByPurchase, ProfitPurchaseRow{
			PurchaseID: purchaseID, Title: title, Category: category, CostKnown: purchaseFound, Totals: acc.totals(),
		})
	}
	// month、acc 是当前遍历的月份聚合项。
	for month, acc := range monthAccs {
		// totals 是该月的毛利汇总；时间维度不含实际损失，退货损失按类目与批次呈现。
		totals := acc.totals()
		summary.ByMonth = append(summary.ByMonth, ProfitMonthRow{
			Month: month, SaleCount: totals.SaleCount, GrossCents: totals.GrossCents,
			PlatformFeeCents: totals.PlatformFeeCents, ReturnLossCents: totals.ReturnLossCents,
			EstimatedNetCents: totals.EstimatedNetCents,
		})
	}
	sortProfitRows(summary)
	if summary.Truncated {
		summary.Warnings = append(summary.Warnings, fmt.Sprintf("明细读取已达上限 %d 条，看板可能不完整", profitDetailHardLimit))
	}
	if unknownCostSales > 0 {
		summary.Warnings = append(summary.Warnings, fmt.Sprintf("有 %d 笔成交的采购单已不存在，成本按 0 计入，毛利偏高", unknownCostSales))
	}
	return summary, nil
}

// ListPressures 返回已上架未售且超过压货阈值的采购单，按压货天数降序。
//
// 只列状态为已上架且上架时间非 0 的采购单：已售、未上架与迁移前上架的行一律不提醒。
// 阈值为 0 表示使用者关闭提醒，此时返回空列表而不是错误。
func (s *ProfitService) ListPressures(ctx context.Context, userID int64) ([]PurchasePressure, error) {
	// settings、settingsErr 保存成本参数与读取失败原因。
	settings, settingsErr := s.costSettings(ctx, userID)
	if settingsErr != nil {
		return nil, settingsErr
	}
	// purchaseList、purchaseErr 保存采购单明细与读取失败原因。
	purchaseList, purchaseErr := s.purchases.List(ctx, userID, "")
	if purchaseErr != nil {
		return nil, purchaseErr
	}
	// now 是本次计算压货天数使用的 Unix 秒。
	now := s.now()
	// pressures 保存需要提醒的采购单；初始化为空切片，让「没有提醒」序列化为空数组而不是 null。
	pressures := make([]PurchasePressure, 0, len(purchaseList))
	// purchase 是当前遍历的采购单。
	for _, purchase := range purchaseList {
		if purchase.Status != "listed" || purchase.ListedAtUnix <= 0 {
			continue
		}
		// advice、needed 保存压货建议与是否需要提醒。
		advice, needed := BuildPressureAdvice(now, purchase.ListedAtUnix, purchase.ExpectedPriceCents,
			purchase.FloorPriceCents, settings.PressureDays)
		if !needed {
			continue
		}
		pressures = append(pressures, PurchasePressure{
			PurchaseID: purchase.ID, Title: purchase.Title, Category: purchase.Category,
			ListedCookieID: purchase.ListedCookieID, ListedItemID: purchase.ListedItemID,
			ListedAtUnix: purchase.ListedAtUnix, Advice: advice,
		})
	}
	// 按压货天数降序排列：压得最久的排在最前，同天数按主键倒序保证稳定次序。
	sort.SliceStable(pressures, func(left, right int) bool {
		if pressures[left].Advice.PressureDays != pressures[right].Advice.PressureDays {
			return pressures[left].Advice.PressureDays > pressures[right].Advice.PressureDays
		}
		return pressures[left].PurchaseID > pressures[right].PurchaseID
	})
	return pressures, nil
}

// costSettings 读取成本参数；用户从未保存过时回落到零值默认，不视为错误。
func (s *ProfitService) costSettings(ctx context.Context, userID int64) (CostSettings, error) {
	// settings、err 保存仓储读取结果与失败原因。
	settings, err := s.costs.GetCostSettings(ctx, userID)
	if errors.Is(err, ErrCostSettingsNotFound) {
		return CostSettings{UserID: userID}, nil
	}
	return settings, err
}

// profitInputFor 组装单笔成交的毛利输入；采购单读不到时买入成本按 0 计入，由调用方另行警示。
// 卖出运费为 0 时沿用成本参数默认值，与采购单入库时的口径保持一致。
func profitInputFor(sale Sale, purchase Purchase, settings CostSettings) ProfitInput {
	// sellShipping 是本单生效的卖出运费，单位为分。
	sellShipping := purchase.SellShippingCents
	if sellShipping == 0 {
		sellShipping = settings.DefaultSellShippingCents
	}
	return ProfitInput{
		SaleAmountCents:   sale.AmountCents,
		BuyPriceCents:     purchase.BuyPriceCents,
		BuyShippingCents:  purchase.BuyShippingCents,
		SellShippingCents: sellShipping,
		PlatformFeeBps:    settings.PlatformFeeBps,
		ReturnLossBps:     settings.ReturnLossBps,
	}
}

// profitAccumulator 聚合一个维度下的成交毛利与实际损失；金额单位一律为分。
type profitAccumulator struct {
	// saleCount 是参与统计的未退货成交笔数。
	saleCount int
	// grossCents、platformFeeCents、returnLossCents、estimatedNetCents 来自成交。
	grossCents, platformFeeCents, returnLossCents, estimatedNetCents int64
	// actualLossCents 是归属到该维度的实际损失合计。
	actualLossCents int64
}

// addSale 把一笔成交的毛利结果累加进当前维度。
func (a *profitAccumulator) addSale(result ProfitResult) {
	a.saleCount++
	a.grossCents += result.GrossCents
	a.platformFeeCents += result.PlatformFeeCents
	a.returnLossCents += result.ReturnLossCents
	a.estimatedNetCents += result.EstimatedNetCents
}

// addLoss 把一笔退货的实际损失累加进当前维度。
func (a *profitAccumulator) addLoss(actualLossCents int64) {
	a.actualLossCents += actualLossCents
}

// totals 输出当前维度的毛利汇总；实际净利按「毛利 − 平台服务费 − 实际损失」计算，与预估净利并列。
func (a *profitAccumulator) totals() ProfitTotals {
	return ProfitTotals{
		SaleCount:         a.saleCount,
		GrossCents:        a.grossCents,
		PlatformFeeCents:  a.platformFeeCents,
		ReturnLossCents:   a.returnLossCents,
		EstimatedNetCents: a.estimatedNetCents,
		ActualLossCents:   a.actualLossCents,
		ActualNetCents:    a.grossCents - a.platformFeeCents - a.actualLossCents,
	}
}

// accumulatorFor 取出指定键的累加器；首次出现时创建，保证聚合不会漏掉任何维度。
// accs 是维度键到累加器的映射；key 是维度键（类目文本、采购单主键或月份文本）；返回值是该键的累加器。
func accumulatorFor[K comparable](accs map[K]*profitAccumulator, key K) *profitAccumulator {
	// acc、exists 保存已存在的累加器与是否存在。
	acc, exists := accs[key]
	if !exists {
		acc = &profitAccumulator{}
		accs[key] = acc
	}
	return acc
}

// sortProfitRows 给看板的三个维度排序；排序只作用于已构建的行切片，不影响聚合结果。
// 类目与批次按实际净利降序（同值按名称或主键升序），月份按时间倒序。
func sortProfitRows(summary ProfitSummary) {
	sort.SliceStable(summary.ByCategory, func(left, right int) bool {
		// leftTotals、rightTotals 分别是左右两行的毛利汇总。
		leftTotals, rightTotals := summary.ByCategory[left].Totals, summary.ByCategory[right].Totals
		if leftTotals.ActualNetCents != rightTotals.ActualNetCents {
			return leftTotals.ActualNetCents > rightTotals.ActualNetCents
		}
		return summary.ByCategory[left].Category < summary.ByCategory[right].Category
	})
	sort.SliceStable(summary.ByPurchase, func(left, right int) bool {
		// leftTotals、rightTotals 分别是左右两行的毛利汇总。
		leftTotals, rightTotals := summary.ByPurchase[left].Totals, summary.ByPurchase[right].Totals
		if leftTotals.ActualNetCents != rightTotals.ActualNetCents {
			return leftTotals.ActualNetCents > rightTotals.ActualNetCents
		}
		return summary.ByPurchase[left].PurchaseID < summary.ByPurchase[right].PurchaseID
	})
	sort.SliceStable(summary.ByMonth, func(left, right int) bool {
		return summary.ByMonth[left].Month > summary.ByMonth[right].Month
	})
}
