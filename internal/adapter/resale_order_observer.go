package adapter

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"time"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
	"xianyu-go/internal/notify"
)

// 编译期断言：通知适配器必须满足应用层对账提醒端口，方法签名漂移在编译期暴露。
var _ resaleapp.ReconcileNotifier = (*ResaleReconcileNotifier)(nil)

// resaleReconcileObserverTimeout 是单次提交后对账回调的总预算。
// 外层订单提交通知可能携带即将到期的 Context，这里用 WithoutCancel 脱离其取消后再叠加独立超时，
// 保证归属查询与观察者调用有确定的时间上限，又不会无限占用提交后的同步路径。
const resaleReconcileObserverTimeout = 5 * time.Second

// ResaleReconcileNotifier 把应用层对账提醒适配为既有人工处理通知入口。
// 它不新增通知类别：对账待办提醒复用「需要人工处理」独立类别，并保留原自动化类别的兼容订阅。
type ResaleReconcileNotifier struct {
	// notifier 是可选的既有通知器；为 nil 时提醒静默降级，不影响待办创建。
	notifier *notify.Notifier
}

// NewResaleReconcileNotifier 创建对账提醒通知适配器。
// n 是组合根交付的既有通知器；允许为 nil，表示当前部署未接入通知能力。
func NewResaleReconcileNotifier(n *notify.Notifier) *ResaleReconcileNotifier {
	return &ResaleReconcileNotifier{notifier: n}
}

// NotifyReconcileCase 发送一条人工核对提醒。
// ctx 控制通知入队取消；n 是应用层提醒事实，幂等键由待办主键派生，防止重复推送。
// 通知器未接入时直接返回 nil：提醒是可降级旁路，绝不能阻断待办创建。
// 触发类别固定为 order_paid，使只订阅原「付款后自动化」类别的渠道仍能兼容收到提醒。
func (r *ResaleReconcileNotifier) NotifyReconcileCase(ctx context.Context, n resaleapp.ReconcileNotification) error {
	if r == nil || r.notifier == nil {
		return nil
	}
	r.notifier.NotifyManualIntervention(ctx, "order_paid", n.CookieID, n.OrderID, n.ItemID, "", n.Action, n.Reason, "", n.IdempotencyKey)
	return nil
}

// cookieOwnerResolver 是按账号标识解析归属用户的窄端口；*db.Cookies 天然满足。
// 定义成接口是为了让提交后分派逻辑可以用替身测试归属不存在、查询失败与缓存行为。
type cookieOwnerResolver interface {
	// GetOwnerID 返回账号归属用户主键；账号不存在时返回 db.ErrNotFound。
	GetOwnerID(ctx context.Context, cookieID string) (int64, error)
}

// InstallOrderStatusObserver 把订单提交后观测回调安装到共享订单仓储的 AfterCommit 钩子。
// observer 由组合根传入应用层对账服务方法；nil 接收者、数据库入口缺失、订单仓储缺失或 observer 为 nil
// 时直接返回，不安装任何钩子。账号仓储缺失时同样不安装：无法解析归属的回调只会产生跨用户风险。
// 钩子只在启动期安装一次；安装后每次订单事务提交都会同步触发，回调内部自行保证并发安全与 panic 隔离。
func (d *ResaleDependencies) InstallOrderStatusObserver(observer func(ctx context.Context, userID int64, changes []resaleapp.OrderStatusObservation)) {
	if d == nil || d.store == nil || d.store.Orders == nil || d.store.Cookies == nil || observer == nil {
		return
	}
	// store 捕获当前数据库入口，供闭包在每次提交后读取账号归属；启动期赋值后只读。
	store := d.store
	d.store.Orders.AfterCommit = func(ctx context.Context, changes []db.OrderStatusChange) {
		dispatchCommittedOrderChanges(ctx, store.Cookies, slog.Default(), observer, changes)
	}
}

// dispatchCommittedOrderChanges 把一批已提交的订单状态变化按归属用户分组后逐用户交给观察者。
// ctx 是提交通知上下文，允许为 nil；resolver 解析账号归属；logger 记录可降级故障；
// observer 是应用层观测入口；changes 是数据库层去重截断后的状态变化事实。
//
// 护栏：整体 panic 隔离，绝不把异常抛回已经成功的订单写入方；归属不存在（db.ErrNotFound）静默跳过该单，
// 绝不跨用户匹配；其他归属查询失败记 Warn 后跳过该单，运行上下文已出错时立即终止本批；
// 同批次内按账号缓存归属，同一账号只查询一次；用户按主键升序调用，保证确定性顺序。
func dispatchCommittedOrderChanges(ctx context.Context, resolver cookieOwnerResolver, logger *slog.Logger, observer func(ctx context.Context, userID int64, changes []resaleapp.OrderStatusObservation), changes []db.OrderStatusChange) {
	defer func() {
		// recovered 保存整体 panic 的值；只记录告警，不外抛，保护已提交的订单写入方。
		if recovered := recover(); recovered != nil {
			slog.Warn("订单状态提交后对账分派异常已隔离", "panic", recovered)
		}
	}()
	if resolver == nil || observer == nil || len(changes) == 0 {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	// baseCtx 是提交通知上下文；缺失时退化为 Background，保证后续派生有合法父级。
	baseCtx := ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	// runCtx、cancel 保存脱离父级取消但保留值的运行上下文及其释放函数；
	// 叠加独立超时，即使外层上下文即将到期，本批分派也有确定的时间预算。
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(baseCtx), resaleReconcileObserverTimeout)
	defer cancel()
	// ownerCache 缓存本批次内账号标识到归属用户的解析结果；0 表示已确认无归属，后续同账号直接跳过。
	ownerCache := make(map[string]int64)
	// grouped 保存按归属用户分组的状态观察。
	grouped := make(map[int64][]resaleapp.OrderStatusObservation)
	// userIDs 记录分组出现顺序，最终排序后逐用户调用以保证确定性。
	userIDs := make([]int64, 0)
	// change 是当前遍历到的已提交订单状态变化。
	for _, change := range changes {
		if change.CookieID == "" {
			continue
		}
		// userID、cached 保存该账号的归属用户与缓存命中情况。
		userID, cached := ownerCache[change.CookieID]
		if !cached {
			// ownerID、ownerErr 保存归属解析结果与失败原因。
			ownerID, ownerErr := resolver.GetOwnerID(runCtx, change.CookieID)
			if ownerErr != nil {
				if errors.Is(ownerErr, db.ErrNotFound) {
					ownerCache[change.CookieID] = 0
					continue
				}
				logger.Warn("订单状态对账归属查询失败，跳过该单", "order_id", change.OrderID, "err", ownerErr)
				if runCtx.Err() != nil {
					break
				}
				continue
			}
			if ownerID <= 0 {
				ownerCache[change.CookieID] = 0
				continue
			}
			userID = ownerID
			ownerCache[change.CookieID] = userID
		}
		if userID <= 0 {
			continue
		}
		// exists 表示该用户是否已有分组；首次出现时登记顺序，保证后续排序输入稳定。
		if _, exists := grouped[userID]; !exists {
			userIDs = append(userIDs, userID)
		}
		grouped[userID] = append(grouped[userID], resaleapp.OrderStatusObservation{
			OrderID:    change.OrderID,
			FromStatus: change.FromStatus,
			ToStatus:   change.ToStatus,
		})
	}
	sort.Slice(userIDs, func(left, right int) bool {
		// left、right 是待比较的用户主键下标；升序保证同一批输入得到确定性的调用顺序。
		return userIDs[left] < userIDs[right]
	})
	// userID 是当前待调用观察者的归属用户。
	for _, userID := range userIDs {
		invokeOrderStatusObserver(runCtx, logger, observer, userID, grouped[userID])
	}
}

// invokeOrderStatusObserver 带 panic 隔离地调用单个用户的观察者。
// ctx 是本批分派的运行上下文；logger 记录隔离告警；observer 是应用层观测入口；
// userID 是归属用户；observations 是该用户本批全部状态观察。
// 单个用户的观察者 panic 只记 Warn，不影响其余用户，也不外抛到订单写入方。
func invokeOrderStatusObserver(ctx context.Context, logger *slog.Logger, observer func(ctx context.Context, userID int64, changes []resaleapp.OrderStatusObservation), userID int64, observations []resaleapp.OrderStatusObservation) {
	defer func() {
		// recovered 保存该用户观察者 panic 的值；只记录告警，保证其余用户继续处理。
		if recovered := recover(); recovered != nil {
			logger.Warn("订单状态对账观察者异常已隔离", "user_id", userID, "panic", recovered)
		}
	}()
	observer(ctx, userID, observations)
}
