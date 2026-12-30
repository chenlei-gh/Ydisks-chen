package resale

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	// managedGlobalSettingKey 是 user_settings 中控制托管全局开关的键名；值严格等于 "true" 才开启，默认关闭。
	managedGlobalSettingKey = "resale_managed_reprice_enabled"
	// ManagedMaxCandidatesPerRun 是单轮托管最多读取并本地预筛的已启用策略硬上限；进入平台链路的候选每轮最多 1 个。
	ManagedMaxCandidatesPerRun = 20
)

// ManagedRepriceService 是白名单受护栏托管降价服务：默认全局关闭、显式同步单轮触发、无后台定时器。
// 并发模型：实例可被并发调用，但 RunManagedOnce 通过 sync/atomic 的 running 标志保证同一实例同时最多一轮在飞；
// 绝不使用 sync.Mutex 跨网络或数据库 I/O。localTrips 是 DB 熔断落库失败时的进程内 fail-closed 兜底，进程重启后由 DB 持久熔断继续拦截。
type ManagedRepriceService struct {
	// store 提供策略、全局开关、持久熔断与账号归属的本地读写端口。
	store ManagedRepriceStore
	// facts 提供采购单、实时底价、参考价与最近平台联系时间的本地只读端口。
	facts StaleAdviceFactsReader
	// samples 提供本地行情样本查询；托管计算阶梯只走纯函数与规则去噪，不调用任何 AI 端口。
	samples MarketSampleStore
	// repricer 是受控平台改价端口；单轮进入平台链路时恰好调用一次。
	repricer DraftRepricer
	// events 提供改价审计追加与账号 120 秒/日 10 次共享配额查询端口（与手动改价共用同一审计表配额）。
	events RepriceRepository
	// notifier 是可选通知端口；nil 时跳过通知但不影响审计与熔断落库。
	notifier ManagedRepriceNotifier
	// now 是注入时钟（Unix 秒），所有间隔判定与时间戳共用它。
	now func() int64
	// running 是单轮在飞原子标志（0 空闲 / 1 执行中），只允许 sync/atomic CAS 修改。
	running int32
	// localTrips 保存 DB 熔断写库失败时的进程内熔断兜底，键为 "userID|cookieID"，值为熔断触发 Unix 秒；只在内存内读写、不跨 I/O。
	localTrips sync.Map
}

// NewManagedRepriceService 构造托管降价服务并校验必需依赖。
// store、facts、samples、repricer、events 任一 nil 返回构造错误；notifier 允许为 nil；now 为 nil 时回退 time.Now().Unix。
// 返回值是完成构造的服务指针与构造错误；构造过程不启动任何 goroutine 或后台定时器。
func NewManagedRepriceService(store ManagedRepriceStore, facts StaleAdviceFactsReader, samples MarketSampleStore, repricer DraftRepricer, events RepriceRepository, notifier ManagedRepriceNotifier, now func() int64) (*ManagedRepriceService, error) {
	if store == nil || facts == nil || samples == nil || repricer == nil || events == nil {
		return nil, errors.New("托管降价服务必需依赖端口不能为空")
	}
	// clockFn 是归一后的时钟函数；未注入时取系统 Unix 秒。
	clockFn := now
	if clockFn == nil {
		clockFn = func() int64 { return time.Now().Unix() }
	}
	return &ManagedRepriceService{
		store: store, facts: facts, samples: samples, repricer: repricer,
		events: events, notifier: notifier, now: clockFn,
	}, nil
}

// GetManagedSettings 读取当前用户的全局托管开关与熔断记录列表（纯本地 SQL，0 MTOP）。
// ctx 是调用上下文；userID 是归属用户。返回值是设置视图与查询错误。
func (s *ManagedRepriceService) GetManagedSettings(ctx context.Context, userID int64) (ManagedSettings, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// value 是用户级全局开关原始文本，只有严格等于 "true" 才开启。
	value, err := s.store.GetManagedSetting(ctx, userID, managedGlobalSettingKey)
	if err != nil {
		return ManagedSettings{}, err
	}
	// circuits 是该用户含已复位历史在内的账号熔断列表，输出契约要求非 nil。
	circuits, err := s.store.ListManagedCircuits(ctx, userID)
	if err != nil {
		return ManagedSettings{}, err
	}
	if circuits == nil {
		circuits = []ManagedCircuit{}
	}
	return ManagedSettings{Enabled: value == "true", Circuits: circuits}, nil
}

// SetManagedEnabled 写入当前用户的全局托管开关（存为 "true"/"false"）并返回最新设置视图。
// ctx 是调用上下文；userID 是归属用户；enabled 是目标开关状态。关闭全局开关不影响已存在的持久熔断记录（绝不隐式复位熔断）。
func (s *ManagedRepriceService) SetManagedEnabled(ctx context.Context, userID int64, enabled bool) (ManagedSettings, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// value 是持久化用的严格开关文本，不使用其它可真值或数字编码。
	value := "false"
	if enabled {
		value = "true"
	}
	// setErr 是全局开关写入失败原因，写入失败不得继续读取并伪装成设置成功。
	setErr := s.store.SetManagedSetting(ctx, userID, managedGlobalSettingKey, value)
	if setErr != nil {
		return ManagedSettings{}, setErr
	}
	return s.GetManagedSettings(ctx, userID)
}

// ListManagedPolicies 返回当前用户全部白名单策略视图并补齐熔断与擦亮只读状态（本地 SQL，0 MTOP）。
// ctx 是调用上下文；userID 是归属用户。返回值是非 nil 视图切片与查询错误。
func (s *ManagedRepriceService) ListManagedPolicies(ctx context.Context, userID int64) ([]ManagedPolicyView, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// views 是按策略 ID 升序返回的联表视图，列表接口最多读取 200 条且不翻页。
	views, err := s.store.ListManagedPoliciesWithPurchase(ctx, userID, false, 200)
	if err != nil {
		return nil, err
	}
	if views == nil {
		views = []ManagedPolicyView{}
	}
	// index 是当前需要补齐账号熔断与擦亮状态的视图下标，原地更新保持原排序。
	for index := range views {
		// enriched 是补齐后的单条视图，任一非容忍错误都中止整次列表以避免展示误导状态。
		enriched, enrichErr := s.enrichManagedPolicyView(ctx, userID, views[index])
		if enrichErr != nil {
			return nil, enrichErr
		}
		views[index] = enriched
	}
	return views, nil
}

// UpsertManagedPolicy 校验并保存某条白名单策略；重存策略不会绕过该账号已打开的持久熔断。
// ctx 是调用上下文；userID 是归属用户；input 是策略参数（金额分）。
// 参数越界或 minPrice < floor 返回 *ValidationError（映射 400）；采购单不存在返回 ErrPurchaseNotFound（404）；
// 非 listed、缺上架账号或缺有效底价返回 ErrListedPurchaseNotListed / ErrListedItemIDMissing / ErrListedRepriceInvalidFloor（409）。
func (s *ManagedRepriceService) UpsertManagedPolicy(ctx context.Context, userID int64, input ManagedPolicyUpsertInput) (ManagedPolicyView, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if input.PurchaseID <= 0 {
		return ManagedPolicyView{}, invalid("采购单主键必须为正整数")
	}
	if input.MinPriceCents <= 0 {
		return ManagedPolicyView{}, invalid("单品最低托管价必须大于 0")
	}
	if input.MaxSingleDropBps < 1 || input.MaxSingleDropBps > 500 {
		return ManagedPolicyView{}, invalid("单次最大降幅必须在 1 到 500 之间")
	}
	if input.MinIntervalDays < 1 || input.MinIntervalDays > 30 {
		return ManagedPolicyView{}, invalid("最小改价间隔天数必须在 1 到 30 之间")
	}
	// purchase 是策略绑定的采购单，上架账号与商品只能从这份已归属事实继承。
	purchase, err := s.facts.GetPurchase(ctx, userID, input.PurchaseID)
	if err != nil {
		return ManagedPolicyView{}, err
	}
	if purchase.Status != "listed" || strings.TrimSpace(purchase.ListedCookieID) == "" {
		return ManagedPolicyView{}, ErrListedPurchaseNotListed
	}
	if strings.TrimSpace(purchase.ListedItemID) == "" {
		return ManagedPolicyView{}, ErrListedItemIDMissing
	}
	// floorCents 是保存时实时反查的冻结成本底价（分），用户最低托管价不得低于它。
	floorCents, err := s.facts.FloorByListedItem(ctx, purchase.ListedCookieID, purchase.ListedItemID)
	if err != nil {
		return ManagedPolicyView{}, err
	}
	if floorCents <= 0 {
		return ManagedPolicyView{}, ErrListedRepriceInvalidFloor
	}
	if input.MinPriceCents < floorCents {
		return ManagedPolicyView{}, invalid("单品最低托管价不能低于冻结成本底价")
	}
	// policy 是待幂等写入的白名单策略，身份字段不接受调用方任意指定。
	policy := ManagedPolicy{
		UserID: userID, PurchaseID: input.PurchaseID, CookieID: purchase.ListedCookieID,
		ItemID: purchase.ListedItemID, MinPriceCents: input.MinPriceCents,
		MaxSingleDropBps: input.MaxSingleDropBps, MinIntervalDays: input.MinIntervalDays, Enabled: input.Enabled,
	}
	// saved 是数据库返回的真实策略行，包含保留的创建时间与真实主键。
	saved, err := s.store.UpsertManagedPolicyRow(ctx, policy, s.now())
	if err != nil {
		return ManagedPolicyView{}, err
	}
	// view 是写后重新读取的最新联表视图，保证参考价口径与列表一致。
	view, err := s.store.GetManagedPolicyWithPurchase(ctx, userID, saved.PurchaseID)
	if err != nil {
		return ManagedPolicyView{}, err
	}
	return s.enrichManagedPolicyView(ctx, userID, view)
}

// ResetManagedCircuit 人工确认复位指定账号的持久熔断；不修改全局开关与白名单策略本身。
// ctx 是调用上下文；userID 是归属用户；cookieID 是账号标识（非空且 TrimSpace 后 ≤128 rune）。
// cookieID 为空或超长返回 *ValidationError（400）；账号不存在或不属该用户返回 ErrManagedCookieNotFound（404）；
// 无熔断记录返回 ErrManagedCircuitNotFound（404）；已有记录重复复位幂等返回复位后的记录。
func (s *ManagedRepriceService) ResetManagedCircuit(ctx context.Context, userID int64, cookieID string) (ManagedCircuit, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// cid 是去空白后的账号标识，只用于本地归属与熔断行定位，不代表凭证内容。
	cid := strings.TrimSpace(cookieID)
	if cid == "" || utf8.RuneCountInString(cid) > 128 {
		return ManagedCircuit{}, invalid("账号标识不能为空且不超过 128 字符")
	}
	// owned 是账号存在且归属当前用户的非敏感判定，查询失败必须原样透传。
	owned, err := s.store.CookieOwnedByUser(ctx, userID, cid)
	if err != nil {
		return ManagedCircuit{}, err
	}
	if !owned {
		return ManagedCircuit{}, ErrManagedCookieNotFound
	}
	// circuit 是人工显式复位后的持久记录，ErrManagedCircuitNotFound 不得吞掉。
	circuit, err := s.store.ResetManagedCircuit(ctx, userID, cid, s.now())
	if err != nil {
		return ManagedCircuit{}, err
	}
	// 人工复位同时清除数据库失败时留下的进程内兜底标记，其它自动路径绝不调用这里。
	s.localTrips.Delete(strconv.FormatInt(userID, 10) + "|" + cid)
	return circuit, nil
}

// RunManagedOnce 同步执行一轮托管检查：纯本地预筛 → 平台前复核 → 最多一次平台改价 → 严格按结果分类收口。
// ctx 是调用上下文（内部派生 90 秒超时）；userID 是归属用户。
// 并发重入返回 ErrManagedRunInProgress（映射 409）；本地写审计灾难性失败返回错误（映射 500）；
// 改价被四闸门拒绝或结果不确定均收口为 nil error 的 ManagedRunResult（后者同时触发持久熔断与人工通知并立即终止本轮）。
func (s *ManagedRepriceService) RunManagedOnce(ctx context.Context, userID int64) (ManagedRunResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// runCtx 是本轮全部本地 I/O 与唯一平台调用共享的 90 秒上限上下文。
	runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	// startedAt 是本轮开始 Unix 秒，即使全局关闭也如实返回。
	startedAt := s.now()
	if !atomic.CompareAndSwapInt32(&s.running, 0, 1) {
		return ManagedRunResult{}, ErrManagedRunInProgress
	}
	defer atomic.StoreInt32(&s.running, 0)
	return s.runManagedOnce(runCtx, userID, startedAt)
}
