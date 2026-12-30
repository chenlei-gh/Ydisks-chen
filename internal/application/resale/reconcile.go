package resale

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"time"
)

// maxReconcileReasonRunes 是对账原因摘要的 Unicode 字符上限，与持久层列宽保持一致。
const maxReconcileReasonRunes = 255

// reconcileCaseListLimit 是单次查询人工对账待办的硬上限，防止一次请求读取无界历史记录。
const reconcileCaseListLimit = 200

// ReconcileOrderReader 提供对账所需的本地订单与销售单事实，不接触任何平台会话。
type ReconcileOrderReader interface {
	// GetCandidateOrder 按用户与订单标识读取候选订单；读取失败时不允许自动登记成交。
	GetCandidateOrder(ctx context.Context, userID int64, orderID string) (SaleCandidate, error)
	// GetByOrderID 按用户与订单标识读取已登记销售单；未登记时返回 ErrSaleNotFound。
	GetByOrderID(ctx context.Context, userID int64, orderID string) (Sale, error)
}

// ReconcileListedLookup 提供同账号同商品的在售采购单候选，用于唯一匹配自动成交。
type ReconcileListedLookup interface {
	// ListListedPurchaseIDs 返回匹配采购单主键；limit 由调用方固定为 2，以识别零条、唯一与歧义三种情况。
	ListListedPurchaseIDs(ctx context.Context, userID int64, cookieID, itemID string, limit int) ([]int64, error)
}

// ReconcileCaseStore 是人工对账待办的持久化端口；所有方法都按用户隔离。
type ReconcileCaseStore interface {
	// GetReconcileCase 读取单条待办；不存在或不属于该用户时返回 ErrReconcileCaseNotFound。
	GetReconcileCase(ctx context.Context, userID, id int64) (ReconcileCase, error)
	// GetPendingByActiveKey 按未结案去重键读取待办；没有未结案记录时返回 ErrReconcileCaseNotFound。
	GetPendingByActiveKey(ctx context.Context, userID int64, activeKey string) (ReconcileCase, error)
	// CreateReconcileCase 新建待办并返回保存结果与是否实际创建；并发冲突由实现方以唯一约束兜底。
	CreateReconcileCase(ctx context.Context, c ReconcileCase) (ReconcileCase, bool, error)
	// ListReconcileCases 按状态过滤列出待办；limit 是本次查询的最大条数。
	ListReconcileCases(ctx context.Context, userID int64, status string, limit int) ([]ReconcileCase, error)
	// UpdateReconcileCaseStatus 把待办更新为指定终态，并以 nowUnix 写入最近更新时间。
	UpdateReconcileCaseStatus(ctx context.Context, userID, id int64, status string, nowUnix int64) (ReconcileCase, error)
}

// ReconcileSettingsStore 提供用户级自动对账开关的读写能力。
type ReconcileSettingsStore interface {
	// GetReconcileSetting 读取指定设置键的原始值；只有值严格等于 "true" 才表示开启。
	GetReconcileSetting(ctx context.Context, userID int64, key string) (string, error)
	// SetReconcileSetting 保存指定设置键的原始值，不回溯修改任何历史待办。
	SetReconcileSetting(ctx context.Context, userID int64, key, value string) error
}

// ReconcileSaleRegistrar 复用既有销售单登记用例，保留其全部业务校验与事务语义。
type ReconcileSaleRegistrar interface {
	// RegisterSale 把唯一匹配订单登记到采购单；input 只需携带订单标识与可选成交时间。
	RegisterSale(ctx context.Context, userID, purchaseID int64, input Sale) (Sale, error)
}

// ReconcileNotifier 在首次创建人工待办后发送去重通知；通知失败不改变待办事实。
type ReconcileNotifier interface {
	// NotifyReconcileCase 发送一条人工核对提醒，幂等键由待办主键派生。
	NotifyReconcileCase(ctx context.Context, n ReconcileNotification) error
}

// ReconcileService 编排自动成交与退款退货对账；依赖在构造后不变，方法可并发调用。
type ReconcileService struct {
	// cases 持久化并查询人工对账待办。
	cases ReconcileCaseStore
	// orders 读取本地订单与已登记销售单事实。
	orders ReconcileOrderReader
	// listed 查找仍在售且可能匹配订单的采购单。
	listed ReconcileListedLookup
	// settings 读写用户级自动对账开关。
	settings ReconcileSettingsStore
	// sales 复用既有成交登记业务校验。
	sales ReconcileSaleRegistrar
	// notifier 是可选通知端口；为空时只落待办而不发送提醒。
	notifier ReconcileNotifier
	// now 返回当前 Unix 秒，供新建与更新待办写入确定的时间戳。
	now func() int64
	// logger 记录被跳过的读取故障与通知故障，不记录任何凭证。
	logger *slog.Logger
}

// NewReconcileService 构造自动对账服务；前五个端口为必需依赖，notifier 可为空。
// now 与 logger 为空时分别使用系统 Unix 秒时钟和默认日志器；必需依赖缺失时返回中文构造错误。
func NewReconcileService(cases ReconcileCaseStore, orders ReconcileOrderReader, listed ReconcileListedLookup, settings ReconcileSettingsStore, sales ReconcileSaleRegistrar, notifier ReconcileNotifier, now func() int64, logger *slog.Logger) (*ReconcileService, error) {
	if cases == nil || orders == nil || listed == nil || settings == nil || sales == nil {
		return nil, errors.New("自动成交对账服务必需依赖端口不能为空")
	}
	if now == nil {
		// now 使用系统当前时间，秒级精度足够满足人工待办生命周期。
		now = func() int64 { return time.Now().Unix() }
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &ReconcileService{
		cases: cases, orders: orders, listed: listed, settings: settings, sales: sales,
		notifier: notifier, now: now, logger: logger,
	}, nil
}

// GetReconcileEnabled 读取用户自动对账开关；读取失败原样返回错误，绝不把故障当成开启。
func (s *ReconcileService) GetReconcileEnabled(ctx context.Context, userID int64) (bool, error) {
	// value、err 保存设置原始值与读取失败原因。
	value, err := s.settings.GetReconcileSetting(ctx, userID, reconcileSettingsKey)
	if err != nil {
		return false, err
	}
	return value == "true", nil
}

// SetReconcileEnabled 保存用户自动对账开关；enabled 为真写入 "true"，否则写入 "false"。
func (s *ReconcileService) SetReconcileEnabled(ctx context.Context, userID int64, enabled bool) error {
	// value 是持久层保存的布尔文本；关闭状态也显式落库，避免旧值残留。
	value := "false"
	if enabled {
		value = "true"
	}
	return s.settings.SetReconcileSetting(ctx, userID, reconcileSettingsKey, value)
}

// ListReconcileCases 按白名单状态列出待办；空过滤等价于 pending，未知过滤返回输入校验错误。
func (s *ReconcileService) ListReconcileCases(ctx context.Context, userID int64, statusFilter string) ([]ReconcileCase, error) {
	// status 是最终传给持久层的状态过滤；all 表示不区分状态。
	status := statusFilter
	if status == "" {
		status = ReconcileCaseStatusPending
	}
	switch status {
	case ReconcileCaseStatusPending, ReconcileCaseStatusResolved, ReconcileCaseStatusDismissed, "all":
	default:
		return nil, invalid("非法的对账状态过滤")
	}
	// rows、err 保存查询结果与读取失败原因；查询上限固定，调用方不能放大。
	rows, err := s.cases.ListReconcileCases(ctx, userID, status, reconcileCaseListLimit)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		return []ReconcileCase{}, nil
	}
	return rows, nil
}

// SetReconcileCaseStatus 把人工待办收口为 resolved 或 dismissed；重复设置同一状态严格幂等。
func (s *ReconcileService) SetReconcileCaseStatus(ctx context.Context, userID, caseID int64, target string) (ReconcileCase, error) {
	if caseID <= 0 {
		return ReconcileCase{}, invalid("对账待办 ID 必须为正整数")
	}
	if target != ReconcileCaseStatusResolved && target != ReconcileCaseStatusDismissed {
		return ReconcileCase{}, invalid("对账待办目标状态仅支持 resolved 或 dismissed")
	}
	// existing、err 保存当前待办与读取失败原因；未找到哨兵必须保持可由 errors.Is 识别。
	existing, err := s.cases.GetReconcileCase(ctx, userID, caseID)
	if err != nil {
		return ReconcileCase{}, err
	}
	if existing.Status == target {
		return existing, nil
	}
	return s.cases.UpdateReconcileCaseStatus(ctx, userID, caseID, target, s.now())
}

// ObserveCommittedOrders 消费已提交订单状态变化；任何单项失败都只记录并跳过，绝不向提交方抛错。
func (s *ReconcileService) ObserveCommittedOrders(ctx context.Context, userID int64, changes []OrderStatusObservation) {
	if userID <= 0 || len(changes) == 0 {
		return
	}
	// settingValue、settingErr 保存本批唯一一次开关读取的结果；读取故障按关闭处理。
	settingValue, settingErr := s.settings.GetReconcileSetting(ctx, userID, reconcileSettingsKey)
	if settingErr != nil {
		s.logger.Warn("自动对账开关读取失败，本批订单状态变化已跳过", "user_id", userID, "error", settingErr)
		return
	}
	if settingValue != "true" {
		return
	}
	// observations 是按订单升序合并并截断后的事实；truncated 表示本批超过硬上限。
	observations, truncated := mergeReconcileObservations(changes)
	if truncated {
		s.logger.Warn("自动对账单批订单数超过硬上限，超出部分已跳过", "user_id", userID, "limit", MaxReconcileOrdersPerBatch)
	}
	// observation 是当前待处理的单订单净状态变化。
	for _, observation := range observations {
		// orderID、from、to 分别是当前订单标识、合并后的原状态与最新状态。
		orderID, from, to := observation.OrderID, observation.FromStatus, observation.ToStatus
		// refundTransition 表示进入退款中，或从已付款及退款阶段进入已关闭。
		refundTransition := (to == "refunding" && from != "refunding") ||
			(to == "cancelled" && (from == "pending_ship" || from == "shipped" || from == "completed" || from == "refunding"))
		if refundTransition {
			s.observeReturn(ctx, userID, orderID, to)
			continue
		}
		if to == "cancelled" || !reconcileAutoSaleStatus(to) {
			continue
		}
		s.observeAutoSale(ctx, userID, orderID, to)
	}
}

// mergeReconcileObservations 按订单合并同批状态变化并升序输出；返回值标记是否发生 200 条硬截断。
func mergeReconcileObservations(changes []OrderStatusObservation) ([]OrderStatusObservation, bool) {
	// mergedByOrder 以订单标识保存合并事实，首条非空原状态与最后一条新状态共同构成净变化。
	mergedByOrder := make(map[string]OrderStatusObservation, len(changes))
	// change 是当前待合并的订单状态变化。
	for _, change := range changes {
		if change.OrderID == "" {
			continue
		}
		// existing、ok 保存该订单已有合并事实及其是否存在。
		existing, ok := mergedByOrder[change.OrderID]
		if !ok {
			mergedByOrder[change.OrderID] = change
			continue
		}
		if existing.FromStatus == "" && change.FromStatus != "" {
			existing.FromStatus = change.FromStatus
		}
		existing.ToStatus = change.ToStatus
		mergedByOrder[change.OrderID] = existing
	}
	// orderIDs 保存有净变化且待处理的订单标识，排序保证仓储访问顺序确定。
	orderIDs := make([]string, 0, len(mergedByOrder))
	// orderID、merged 是当前遍历的订单标识与合并事实。
	for orderID, merged := range mergedByOrder {
		if merged.FromStatus != "" && merged.FromStatus == merged.ToStatus {
			continue
		}
		orderIDs = append(orderIDs, orderID)
	}
	sort.Strings(orderIDs)
	// truncated 表示排序后的订单数超过单批硬上限，只能保留前 200 条。
	truncated := len(orderIDs) > MaxReconcileOrdersPerBatch
	if truncated {
		orderIDs = orderIDs[:MaxReconcileOrdersPerBatch]
	}
	// observations 是确定性顺序的最终输出，空结果也保持非 nil。
	observations := make([]OrderStatusObservation, 0, len(orderIDs))
	// orderID 是当前按升序取出的订单标识。
	for _, orderID := range orderIDs {
		observations = append(observations, mergedByOrder[orderID])
	}
	return observations, truncated
}

// observeReturn 为进入退款或关闭流程的已登记销售单创建人工退货待办，绝不直接登记退货。
func (s *ReconcileService) observeReturn(ctx context.Context, userID int64, orderID, toStatus string) {
	// sale、err 保存该订单已登记销售单与读取失败原因。
	sale, err := s.orders.GetByOrderID(ctx, userID, orderID)
	if err != nil {
		if !errors.Is(err, ErrSaleNotFound) {
			s.logger.Warn("退款对账读取销售单失败，已跳过", "order_id", orderID, "error", err)
		}
		return
	}
	if sale.Returned {
		return
	}
	s.ensurePendingCase(ctx, ReconcileCase{
		UserID: userID, CaseType: ReconcileCaseTypeReturn, OrderID: orderID,
		CookieID: sale.CookieID, ItemID: sale.ItemID, PurchaseID: sale.PurchaseID, SaleID: sale.ID,
		OrderStatus: toStatus, AmountCents: sale.AmountCents, Reason: "订单进入退款/关闭流程，请核对并登记退货",
	}, "核对退款退货")
}

// observeAutoSale 尝试把已付款订单唯一匹配到在售采购单并自动登记，歧义与业务冲突转人工核对。
func (s *ReconcileService) observeAutoSale(ctx context.Context, userID int64, orderID, toStatus string) {
	// saleErr 保存既有销售单查询失败原因；已登记或非未找到故障都不得继续登记。
	_, saleErr := s.orders.GetByOrderID(ctx, userID, orderID)
	if saleErr == nil {
		return
	}
	if !errors.Is(saleErr, ErrSaleNotFound) {
		s.logger.Warn("自动成交读取既有销售单失败，已跳过", "order_id", orderID, "error", saleErr)
		return
	}
	// candidate、candidateErr 保存订单候选事实与读取失败原因。
	candidate, candidateErr := s.orders.GetCandidateOrder(ctx, userID, orderID)
	if candidateErr != nil {
		s.logger.Warn("自动成交读取候选订单失败，已跳过", "order_id", orderID, "error", candidateErr)
		return
	}
	if candidate.CookieID == "" || candidate.ItemID == "" {
		s.logger.Warn("自动成交候选订单缺少账号或商品标识，已跳过", "order_id", orderID)
		return
	}
	// purchaseIDs、listedErr 保存在售采购单候选与读取失败原因；上限 2 足以识别歧义。
	purchaseIDs, listedErr := s.listed.ListListedPurchaseIDs(ctx, userID, candidate.CookieID, candidate.ItemID, 2)
	if listedErr != nil {
		s.logger.Warn("自动成交读取在售采购单失败，已跳过", "order_id", orderID, "error", listedErr)
		return
	}
	if len(purchaseIDs) == 0 {
		return
	}
	// amountCents 是供人工待办参考的订单金额；金额不可解析时固定为 0。
	amountCents := int64(0)
	if candidate.AmountValid {
		amountCents = candidate.AmountCents
	}
	if len(purchaseIDs) >= 2 {
		s.ensurePendingCase(ctx, ReconcileCase{
			UserID: userID, CaseType: ReconcileCaseTypeAutoSale, OrderID: orderID,
			CookieID: candidate.CookieID, ItemID: candidate.ItemID, PurchaseID: purchaseIDs[0],
			OrderStatus: toStatus, AmountCents: amountCents, Reason: "同账号同商品存在多条在售采购单，无法唯一匹配",
		}, "核对自动成交结果")
		return
	}
	if strings.TrimSpace(candidate.Quantity) != "1" {
		s.ensurePendingCase(ctx, ReconcileCase{
			UserID: userID, CaseType: ReconcileCaseTypeAutoSale, OrderID: orderID,
			CookieID: candidate.CookieID, ItemID: candidate.ItemID, PurchaseID: purchaseIDs[0],
			OrderStatus: toStatus, AmountCents: amountCents, Reason: "订单数量非单件，需人工核对后登记",
		}, "核对自动成交结果")
		return
	}
	if !candidate.AmountValid || candidate.AmountCents <= 0 {
		s.ensurePendingCase(ctx, ReconcileCase{
			UserID: userID, CaseType: ReconcileCaseTypeAutoSale, OrderID: orderID,
			CookieID: candidate.CookieID, ItemID: candidate.ItemID, PurchaseID: purchaseIDs[0],
			OrderStatus: toStatus, AmountCents: amountCents, Reason: "订单金额无法解析或不大于零，需人工核对",
		}, "核对自动成交结果")
		return
	}
	// registerErr 保存复用既有成交登记用例的失败原因；成功时不产生任何人工待办。
	_, registerErr := s.sales.RegisterSale(ctx, userID, purchaseIDs[0], Sale{OrderID: orderID, SoldAtUnix: 0})
	if registerErr == nil || errors.Is(registerErr, ErrSaleAlreadyExists) {
		return
	}
	// validationErr 用于识别既有登记用例的输入校验错误，其余两类哨兵表示业务事实冲突。
	var validationErr *ValidationError
	if errors.As(registerErr, &validationErr) || errors.Is(registerErr, ErrOrderNotPaid) || errors.Is(registerErr, ErrPurchaseNotFound) {
		s.ensurePendingCase(ctx, ReconcileCase{
			UserID: userID, CaseType: ReconcileCaseTypeAutoSale, OrderID: orderID,
			CookieID: candidate.CookieID, ItemID: candidate.ItemID, PurchaseID: purchaseIDs[0],
			OrderStatus: toStatus, AmountCents: amountCents, Reason: "自动登记未通过业务校验，需人工核对",
		}, "核对自动成交结果")
		return
	}
	s.logger.Warn("自动登记成交发生瞬时故障，已跳过且未创建人工待办", "order_id", orderID, "error", registerErr)
}

// reconcileAutoSaleStatus 判断最新订单状态是否允许进入自动成交；只有已付款及以后三个阶段满足条件。
func reconcileAutoSaleStatus(status string) bool {
	switch status {
	case "pending_ship", "shipped", "completed":
		return true
	default:
		return false
	}
}
