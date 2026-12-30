package adapter

import (
	"context"
	"errors"
	"math"
	"strings"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// ResaleSaleRepository 把销售单数据库仓储适配为应用层 SaleRepository 与 LiquidityReader 两个端口。
//
// 本适配器是订单金额「元 → 分」换算与订单状态归一的唯一落点：db 层只原样读写文本与整数，
// 应用层只消费已换算的金额与已归一的状态，因此解析口径在全仓库只存在这一处。
// 本适配器不含任何毛利、费率或天数算术，也不读取或解密任何账号凭证。
type ResaleSaleRepository struct {
	// store 提供销售单表与本地订单事实访问，不向应用层或传输层暴露。
	store *db.Store
}

// NewResaleSaleRepository 创建销售单适配器。
// store 缺失时仍会构造成功，由 validate 在每个方法入口拒绝，避免半构造对象被误用。
func NewResaleSaleRepository(store *db.Store) *ResaleSaleRepository {
	return &ResaleSaleRepository{store: store}
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
func (r *ResaleSaleRepository) validate() error {
	if r == nil || r.store == nil || r.store.ResaleSales == nil {
		return errors.New("销售单数据库适配器未初始化")
	}
	return nil
}

// resaleAmountCentsFromYuan 把归一后的十进制「元」文本换算为整数「分」。
//
// 归一由 db.NormalizeOrderAmount 完成（去货币符号与千位分隔符），本函数只做单位换算：
// 全程整数运算，不使用浮点——浮点会把 0.1 这类十进制值变成不可控的二进制近似，
// 成交金额一旦被静默改动，毛利就会成为假账。
// 小数位超过两位时拒绝换算：精度超出「分」说明订单金额文本异常，截断或舍入都会改动成交金额，
// 必须交由上层按「金额不可解析」处理，而不是悄悄改成另一个金额。
// 空串不是可解析金额：db.NormalizeOrderAmount 对空金额返回空串与 true，本函数必须把它判为不可换算，
// 否则空金额会被当成 0 元成交，算出虚高毛利。
// normalized 是归一后的「元」文本；返回值是「分」金额与换算是否成功，失败时金额恒为 0。
func resaleAmountCentsFromYuan(normalized string) (int64, bool) {
	if normalized == "" {
		return 0, false
	}
	// integerText、fractionText、hasFraction 分别是整数位文本、小数位文本与是否带小数点。
	integerText, fractionText, hasFraction := strings.Cut(normalized, ".")
	if !hasFraction {
		fractionText = ""
	}
	if integerText == "" || len(fractionText) > 2 {
		return 0, false
	}
	// yuan 是整数位逐位累加出的「元」数量；逐位累加以便在溢出时立即拒绝而不是回绕成负金额。
	var yuan int64
	// character 是整数位当前遍历到的字符。
	for _, character := range integerText {
		// digitValue 是当前字符对应的十进制数字；非数字字符说明文本已损坏。
		digitValue := int64(character - '0')
		if digitValue < 0 || digitValue > 9 {
			return 0, false
		}
		// yuanLimit 是本位累加前允许的最大「元」数量；超过它时乘 10 加本位必然溢出。
		yuanLimit := (math.MaxInt64 - digitValue) / 10
		if yuan > yuanLimit {
			return 0, false
		}
		yuan = yuan*10 + digitValue
	}
	// fractionCents 是小数位换算出的「分」数量；不足两位按位补零（一位小数表示角，即 50 分）。
	var fractionCents int64
	// position 是小数位当前读取的位置，从最高位开始。
	for position := 0; position < 2; position++ {
		// digitValue 是该位置上的十进制数字；补零位恒为 0。
		var digitValue int64
		if position < len(fractionText) {
			// character 是小数位该位置上的原始字节。
			character := fractionText[position]
			if character < '0' || character > '9' {
				return 0, false
			}
			digitValue = int64(character - '0')
		}
		fractionCents = fractionCents*10 + digitValue
	}
	// centsLimit 是加上小数位之前允许的最大「元」数量；超过它时乘 100 必然溢出 int64。
	centsLimit := (math.MaxInt64 - fractionCents) / 100
	if yuan > centsLimit {
		return 0, false
	}
	// cents 是换算后的成交金额，单位为分。
	cents := yuan*100 + fractionCents
	return cents, true
}

// resaleSaleCandidateModel 把数据库候选订单转换为应用候选模型。
//
// 本函数是候选路径上金额换算与订单状态归一的唯一实现：候选列表与单条订单事实共用同一份转换，
// 保证同一订单在「列表展示」与「登记核对」两条路径上看到完全相同的金额与状态。
// 金额解析失败不返回错误：候选列表必须保持可用，一条脏订单不得让整张列表不可用；
// 失败时 AmountValid 为 false 且 AmountCents 恒为 0，绝不出现「有效但为 0」的候选——
// 那会让登记路径把不可信金额写成 0 元成交。登记路径由应用层按 AmountValid 转成输入校验失败。
// row 是数据库候选订单行；返回值是应用候选模型。
func resaleSaleCandidateModel(row db.ResaleSaleCandidate) resaleapp.SaleCandidate {
	// normalizedYuan、amountNormalized 保存归一后的「元」文本与归一是否通过。
	normalizedYuan, amountNormalized := db.NormalizeOrderAmount(row.Amount)
	// amountCents、amountConverted 保存换算后的「分」金额与换算是否通过；换算失败时金额为 0。
	amountCents, amountConverted := resaleAmountCentsFromYuan(normalizedYuan)
	// orderStatus 是归一后的订单状态文本；空串归一为 unknown 而不是空串，应用层只比较归一结果。
	orderStatus := db.NormalizeOrderStatus(row.OrderStatus)
	return resaleapp.SaleCandidate{
		OrderID:           row.OrderID,
		CookieID:          row.CookieID,
		ItemID:            row.ItemID,
		Amount:            row.Amount,
		AmountCents:       amountCents,
		AmountValid:       amountNormalized && amountConverted,
		Quantity:          row.Quantity,
		OrderStatus:       orderStatus,
		BuyerID:           row.BuyerID,
		CreatedAt:         row.CreatedAt,
		PaidAt:            row.PaidAt,
		AlreadyRegistered: row.AlreadyRegistered,
	}
}

// resaleSaleModel 把数据库销售单转换为应用销售单模型；金额单位保持为分，不做任何换算。
// row 是数据库销售单行；返回值是应用销售单模型。
func resaleSaleModel(row db.ResaleSale) resaleapp.Sale {
	return resaleapp.Sale{
		ID:            row.ID,
		UserID:        row.UserID,
		PurchaseID:    row.PurchaseID,
		OrderID:       row.OrderID,
		CookieID:      row.CookieID,
		ItemID:        row.ItemID,
		AmountCents:   row.AmountCents,
		Quantity:      row.Quantity,
		OrderStatus:   row.OrderStatus,
		Returned:      row.Returned,
		SoldAtUnix:    row.SoldAtUnix,
		CreatedAtUnix: row.CreatedAtUnix,
		UpdatedAtUnix: row.UpdatedAtUnix,
	}
}

// resaleSaleRow 把应用销售单转换为数据库行；订单状态由应用层从已归一的候选带入，此处原样透传。
// sale 是应用销售单；返回值是可直接入库的数据库销售单行。
func resaleSaleRow(sale resaleapp.Sale) db.ResaleSale {
	return db.ResaleSale{
		ID:            sale.ID,
		UserID:        sale.UserID,
		PurchaseID:    sale.PurchaseID,
		OrderID:       sale.OrderID,
		CookieID:      sale.CookieID,
		ItemID:        sale.ItemID,
		AmountCents:   sale.AmountCents,
		Quantity:      sale.Quantity,
		OrderStatus:   sale.OrderStatus,
		Returned:      sale.Returned,
		SoldAtUnix:    sale.SoldAtUnix,
		CreatedAtUnix: sale.CreatedAtUnix,
		UpdatedAtUnix: sale.UpdatedAtUnix,
	}
}

// mapResaleSaleError 把销售单读取的数据库不存在错误转换为应用层销售单不存在；其余错误原样返回。
// 连接失败等基础设施错误不能被误映射成「销售单不存在」，否则上层会按不存在去重新登记。
func mapResaleSaleError(err error) error {
	if errors.Is(err, db.ErrNotFound) {
		return resaleapp.ErrSaleNotFound
	}
	return err
}

// mapResaleOrderError 把候选订单读取的数据库不存在错误转换为应用层订单不存在；其余错误原样返回。
// 订单不存在、已逻辑删除与不属于该用户在 db 层同为 ErrNotFound，三者对上层都是「订单不可用」。
func mapResaleOrderError(err error) error {
	if errors.Is(err, db.ErrNotFound) {
		return resaleapp.ErrOrderNotFound
	}
	return err
}

// ListCandidates 按上架账号与上架商品读取该采购单可登记的候选订单。
// 归属由 db 层在 SQL 内限制到 userID；金额解析失败只把该行标记为不可登记，不影响整张列表。
func (r *ResaleSaleRepository) ListCandidates(ctx context.Context, userID int64, cookieID, itemID string) ([]resaleapp.SaleCandidate, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、queryErr 保存数据库候选订单查询结果与失败原因。
	rows, queryErr := r.store.ResaleSales.ListCandidates(ctx, userID, cookieID, itemID)
	if queryErr != nil {
		return nil, queryErr
	}
	// candidates 保存转换后的应用候选；初始化为空切片，让「没有候选」序列化为空数组而不是 null。
	candidates := make([]resaleapp.SaleCandidate, 0, len(rows))
	// row 是当前待转换的数据库候选订单。
	for _, row := range rows {
		candidates = append(candidates, resaleSaleCandidateModel(row))
	}
	return candidates, nil
}

// GetCandidateOrder 读取单条订单事实；订单不存在、已逻辑删除或不属于该用户时返回应用层订单不存在。
// 金额与状态在本方法内完成换算与归一，登记路径据此核对连接键、状态与金额可信度。
func (r *ResaleSaleRepository) GetCandidateOrder(ctx context.Context, userID int64, orderID string) (resaleapp.SaleCandidate, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.SaleCandidate{}, err
	}
	// row、queryErr 保存数据库订单事实与读取失败原因。
	row, queryErr := r.store.ResaleSales.GetCandidateOrder(ctx, userID, orderID)
	if queryErr != nil {
		return resaleapp.SaleCandidate{}, mapResaleOrderError(queryErr)
	}
	return resaleSaleCandidateModel(*row), nil
}

// List 按成交时间倒序返回该用户的销售单；条数上限由 db 层收敛。
func (r *ResaleSaleRepository) List(ctx context.Context, userID int64) ([]resaleapp.Sale, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、queryErr 保存数据库销售单查询结果与失败原因。
	rows, queryErr := r.store.ResaleSales.List(ctx, userID)
	if queryErr != nil {
		return nil, queryErr
	}
	// sales 保存转换后的应用销售单；初始化为空切片，让「没有销售单」序列化为空数组而不是 null。
	sales := make([]resaleapp.Sale, 0, len(rows))
	// row 是当前待转换的数据库销售单。
	for _, row := range rows {
		sales = append(sales, resaleSaleModel(row))
	}
	return sales, nil
}

// ListByPurchase 按成交时间倒序返回该采购单名下的销售单；归属由 db 层按用户与采购单双重限制。
func (r *ResaleSaleRepository) ListByPurchase(ctx context.Context, userID, purchaseID int64) ([]resaleapp.Sale, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、queryErr 保存数据库销售单查询结果与失败原因。
	rows, queryErr := r.store.ResaleSales.ListByPurchase(ctx, userID, purchaseID)
	if queryErr != nil {
		return nil, queryErr
	}
	// sales 保存转换后的应用销售单；初始化为空切片，让「没有销售单」序列化为空数组而不是 null。
	sales := make([]resaleapp.Sale, 0, len(rows))
	// row 是当前待转换的数据库销售单。
	for _, row := range rows {
		sales = append(sales, resaleSaleModel(row))
	}
	return sales, nil
}

// Get 读取用户名下的单条销售单；不存在或不属于该用户时返回应用层销售单不存在。
func (r *ResaleSaleRepository) Get(ctx context.Context, userID, id int64) (resaleapp.Sale, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.Sale{}, err
	}
	// row、queryErr 保存数据库销售单与读取失败原因。
	row, queryErr := r.store.ResaleSales.Get(ctx, userID, id)
	if queryErr != nil {
		return resaleapp.Sale{}, mapResaleSaleError(queryErr)
	}
	return resaleSaleModel(*row), nil
}

// GetByOrderID 按订单标识读取销售单；该用户尚未登记该订单时返回应用层销售单不存在。
func (r *ResaleSaleRepository) GetByOrderID(ctx context.Context, userID int64, orderID string) (resaleapp.Sale, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.Sale{}, err
	}
	// row、queryErr 保存数据库销售单与读取失败原因。
	row, queryErr := r.store.ResaleSales.GetByOrderID(ctx, userID, orderID)
	if queryErr != nil {
		return resaleapp.Sale{}, mapResaleSaleError(queryErr)
	}
	return resaleSaleModel(*row), nil
}

// ListLiquidityElapsedSeconds 返回该用户已售采购单的「上架到售出」耗时明细，单位是秒。
// 本适配器不做秒到天的换算，也不做任何统计：中位数与取整口径只在应用层存在一处。
func (r *ResaleSaleRepository) ListLiquidityElapsedSeconds(ctx context.Context, userID int64) ([]resaleapp.LiquidityRow, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、queryErr 保存数据库耗时明细与读取失败原因。
	rows, queryErr := r.store.ResaleSales.ListLiquidityElapsedSeconds(ctx, userID)
	if queryErr != nil {
		return nil, queryErr
	}
	// liquidityRows 保存转换后的应用明细；初始化为空切片，让「没有已售数据」序列化为空数组而不是 null。
	liquidityRows := make([]resaleapp.LiquidityRow, 0, len(rows))
	// row 是当前待转换的数据库耗时明细。
	for _, row := range rows {
		liquidityRows = append(liquidityRows, resaleapp.LiquidityRow{
			Category:       row.Category,
			ElapsedSeconds: row.ElapsedSeconds,
		})
	}
	return liquidityRows, nil
}

// ListLiquidityObservations 返回该用户截至 nowUnix 的售出与右删失耗时明细，单位是秒。
// 本适配器只透传已物化的秒差与右删失标记，不在此处计算生存率或中位数。
func (r *ResaleSaleRepository) ListLiquidityObservations(ctx context.Context, userID int64, nowUnix int64) ([]resaleapp.LiquidityRow, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、queryErr 保存数据库层合并后的售出与右删失观测及其读取错误。
	rows, queryErr := r.store.ResaleSales.ListLiquidityObservations(ctx, userID, nowUnix)
	if queryErr != nil {
		return nil, queryErr
	}
	// observations 保存转换后的应用层耗时观测；初始化为空切片，保证无数据时返回空列表而非 nil。
	observations := make([]resaleapp.LiquidityRow, 0, len(rows))
	// row 是当前待转换的数据库观测行。
	for _, row := range rows {
		observations = append(observations, resaleapp.LiquidityRow{
			Category:       row.Category,
			ElapsedSeconds: row.ElapsedSeconds,
			Censored:       row.Censored,
		})
	}
	return observations, nil
}

// 编译期确认适配器同时满足销售单读取端口与流动性明细读取端口。
var (
	_ resaleapp.SaleRepository  = (*ResaleSaleRepository)(nil)
	_ resaleapp.LiquidityReader = (*ResaleSaleRepository)(nil)
)
