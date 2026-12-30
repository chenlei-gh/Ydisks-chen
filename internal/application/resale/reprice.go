package resale

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// 改价审计状态：状态决定这次尝试能否被再次自动重放，因此四个取值必须互斥且含义稳定。
const (
	// RepriceStatusApplied 表示平台已确认改价生效；审计记录平台实际生效价。
	RepriceStatusApplied = "applied"
	// RepriceStatusRejected 表示平台明确拒绝或可证明平台未收到请求，价格未变，使用者修正条件后可以再次尝试。
	RepriceStatusRejected = "rejected"
	// RepriceStatusUncertain 表示无法证明平台是否已执行；该状态永久禁止自动重放，只能由人工核对。
	RepriceStatusUncertain = "uncertain"
	// RepriceStatusSkipped 表示被本地闸门拦下，本次调用零平台请求。
	RepriceStatusSkipped = "skipped"
)

// 频率与熔断阈值：这两个值决定平台请求的密度，取保守初值，实测阈值验证后由维护者单独调整。
const (
	// RepriceMinIntervalSeconds 是同一账号两次平台改价的最小间隔（秒）。实测未验证阈值，取保守初值。
	RepriceMinIntervalSeconds = 120
	// RepriceDailyCap 是单账号单日平台改价次数硬上限。实测未验证阈值，取保守初值。
	RepriceDailyCap = 10
)

// repriceCircuitScanLimit 是熔断闸门反查该账号最近一次平台结果时扫描的用户审计事件条数上限。
// 熔断只能从用户名下的审计列表反查（端口没有按账号查最近事件的窄方法）；
// 取 200 条是因为单账号单日上限为 10 次，200 条足以覆盖一个账号数周内的全部尝试。
// 窗口饱和（返回条数达到上限）且仍找不到该账号的联系事件时按熔断处理：
// 无法证明安全就拒绝，绝不因为「没查到」而放开。
const repriceCircuitScanLimit = 200

// RepriceEvent 是一次改价尝试的审计事实；金额单位一律为分。
// 该模型由本包定义，持久层实现对应端口。
type RepriceEvent struct {
	// ID 是审计事件主键，追加前为 0。
	ID int64
	// UserID 是发起改价的用户；审计列表按该字段隔离，不同用户互相看不到对方的改价历史。
	UserID int64
	// PurchaseID 是草稿对应的采购单主键；草稿尚未确认时为 0，不得写入猜测值。
	PurchaseID int64
	// DraftID 是被改价草稿的主键，仅用于审计定位。
	DraftID int64
	// CookieID 是执行改价的账号标识；草稿尚未确认时为空串。
	CookieID string
	// ItemID 是平台商品标识；草稿尚未确认时为空串。
	ItemID string
	// BeforePriceCents 是改价前平台实际售价，单位为分；没有可信平台快照时为 0。
	BeforePriceCents int64
	// AfterPriceCents 是改价后平台实际生效售价，单位为分；价格未生效时为 0。
	AfterPriceCents int64
	// FloorPriceCents 是当时生效的冻结底价，单位为分；底价未确认时为 0。
	FloorPriceCents int64
	// Status 是本次尝试的状态，取值为 RepriceStatusApplied 等四个常量。
	Status string
	// PlatformContacted 表示本次尝试是否真正联系过平台；本地闸门拦下时为 false。
	PlatformContacted bool
	// Reason 是中文原因摘要，禁止含 Cookie、Token、签名或商品标题正文。
	Reason string
	// CreatedAtUnix 是事件时间（Unix 秒），由本服务按注入时钟写入，持久层不得改写。
	CreatedAtUnix int64
	// Source 是改价来源（RepriceSourceManual 手动或 RepriceSourceManaged 托管）；空串在持久化与读取时归一为 RepriceSourceManual。
	Source string
}

// RepriceRepository 是改价审计与频率统计端口，由本包（消费者）定义。
type RepriceRepository interface {
	// AppendRepriceEvent 追加一条审计事件并返回带主键的副本。
	AppendRepriceEvent(ctx context.Context, event RepriceEvent) (RepriceEvent, error)
	// CountPlatformContactsSince 统计该账号自 sinceUnix 起真正联系过平台的改价次数。
	CountPlatformContactsSince(ctx context.Context, cookieID string, sinceUnix int64) (int, error)
	// LastPlatformContactAt 返回该账号最近一次真正联系平台的时间（Unix 秒）；从未联系过返回 0。
	LastPlatformContactAt(ctx context.Context, cookieID string) (int64, error)
	// ListRepriceEvents 按时间倒序返回用户名下的改价事件。
	ListRepriceEvents(ctx context.Context, userID int64, limit int) ([]RepriceEvent, error)
}

// DraftRepriceInput 是一次改价请求的入参。
type DraftRepriceInput struct {
	// UserID 是发起改价的用户标识。
	UserID int64
	// CookieID 是执行改价的账号标识；必须是已上架商品的归属账号，不得由调用方改成其他账号。
	CookieID string
	// DraftID 是草稿主键，仅用于审计定位。
	DraftID int64
	// ItemID 是平台商品标识；空串必须被拒绝，不得降级为「按标题猜商品」。
	ItemID string
	// Source 是改价来源（RepriceSourceManual 或 RepriceSourceManaged）；空串由适配器与审计按手动来源处理。
	Source string
	// BackgroundPacing 为 true 时要求适配器在会话建立前以 mtop.WithBackgroundPacing 标记上下文，走后台 ≥5 秒节流间隔；手动路径为 false。
	BackgroundPacing bool
	// MaxSingleDropBps 是单次最大降幅硬上限（万分比）；>0 时适配器在写请求前额外做一次平台快照预检拦截超降幅与非降价，0 保持手动路径零新增请求。
	MaxSingleDropBps int64
}

// DraftRepriceResult 是一次改价的结果。
type DraftRepriceResult struct {
	// BeforePriceCents 是改价前平台实际售价，单位为分；没有可信平台快照时为 0。
	BeforePriceCents int64
	// AppliedPriceCents 是改价后平台实际生效售价，单位为分；价格未生效时为 0。
	AppliedPriceCents int64
	// FloorPriceCents 是当时生效的冻结底价，单位为分；由本地闸门确认，端口返回值不得覆盖它。
	FloorPriceCents int64
	// Skipped 表示是否被本地闸门拦下（零平台请求）。
	Skipped bool
	// Reason 是中文原因摘要，禁止含凭证。
	Reason string
}

// DraftRepricer 是平台改价端口，由本包（消费者）定义。
// 实现方对一次调用必须恰好发起「读快照 → 写编辑 → 回读确认」三次平台请求，
// 无循环、无并发、无批量、无定时重放。
//
// 只降不涨是本端口的硬约束：实现方必须在写请求发出之前，用平台快照里的实际售价判定
// newPriceCents 是否严格低于它，不成立就本地拒绝且零写请求。
// 这条约束不能只靠本服务的前置闸门：本地记录的售价可能已漂移，
// 而「写成功之后才发现方向错误」意味着涨价已经真实发生，本服务不做自动回滚。
type DraftRepricer interface {
	// RepriceDraft 把一件在售商品降价到 newPriceCents（单位分）。
	// 返回 nil 表示平台已确认新价格生效，且 BeforePriceCents 必须是写请求发出前平台快照里的实际售价。
	// 平台明确拒绝或可证明平台未收到请求时必须返回普通错误，不得包装不确定哨兵。
	RepriceDraft(ctx context.Context, input DraftRepriceInput, newPriceCents int64) (DraftRepriceResult, error)
}

// 改价来源编码：区分使用者手动触发改价与白名单托管改价，审计列表据此展示来源徽标并共用同一套频率配额。
const (
	// RepriceSourceManual 表示由使用者显式确认触发的手动改价。
	RepriceSourceManual = "manual"
	// RepriceSourceManaged 表示由白名单托管降价单轮触发且通过全部托管护栏的自动改价。
	RepriceSourceManaged = "managed"
)

// 改价错误哨兵：分类一旦确定就不能被后续步骤改写，尤其是不确定必须与普通拒绝严格区分。
var (
	// ErrRepriceUncertain 表示改价结果不确定，需人工核对；置不确定后永久禁止自动重放。
	ErrRepriceUncertain = errors.New("改价结果不确定，需人工核对")
	// ErrRepriceFloorBreach 表示改价目标跌破冻结底价；底价是硬下限，任何情况下都不得被突破。
	ErrRepriceFloorBreach = errors.New("改价目标跌破冻结底价")
	// ErrRepriceNotDecrease 表示改价目标不低于平台当前售价，本批只做降价。
	// 端口契约要求平台层在写请求发出前就拦下这种情况（零写请求），因此本服务正常流程不会进入该分支；
	// 仍然保留判定是为了防御端口实现违约：它一旦成立，意味着平台已被联系且可能已按错误方向改价。
	ErrRepriceNotDecrease = errors.New("改价目标不低于平台当前售价，本批只做降价")
	// ErrRepriceBeforePriceMissing 表示端口没给出写前平台快照售价，无法核对本次是否为降价。
	// 端口契约把它列为必填：缺少它就无法区分「降价成功」与「平台售价已被改高」，
	// 按不确定处理并永久禁止自动重放，而不是默认相信「没看到涨价就是降价」。
	ErrRepriceBeforePriceMissing = errors.New("平台未给出改价前售价，无法核对是否降价")
	// ErrRepriceRateLimited 表示改价频率受限；调用方必须等待间隔或等待次日窗口，不能靠重试绕过。
	ErrRepriceRateLimited = errors.New("改价频率受限")
	// ErrRepriceCircuitOpen 表示改价已熔断，需人工核对后恢复；本批不提供自动恢复路径。
	ErrRepriceCircuitOpen = errors.New("改价已熔断，需人工核对后恢复")
)

// ErrRepriceDraftUncertain 表示草稿自身的远端状态不确定，既不能证明商品在售也不能证明已不在售，
// 因此本批拒绝改价。它与 ErrRepriceUncertain 严格区分：后者表示「本次改价可能已被平台执行」，
// 而本哨兵表示「本次调用零平台请求，只是前置事实不成立」，混用会让调用方误判平台是否已被联系。
var ErrRepriceDraftUncertain = errors.New("草稿远端状态不确定，不能改价，需人工核对")

// errRepriceMissingItemID 表示草稿缺少平台商品标识，无法定位要改价的在售商品。
// 不导出是因为它属于本地事实缺失而不是可修正的入参错误：传输层只需把它当作普通失败回显，
// 使用者只能通过重新上架或人工核对解决，不需要按输入校验（400）区分。
var errRepriceMissingItemID = errors.New("草稿缺少平台商品标识，不能改价")

// errRepriceInvalidFloor 表示反查到的冻结底价非正，无法当作有效成本下限。
// 零或负底价意味着命中的行没有成本事实，把它当成「没有下限」会让降价直接击穿成本。
var errRepriceInvalidFloor = errors.New("冻结底价无效，不能改价")

// errRepriceNotWired 表示组合根没有接入平台改价能力；本批不提供任何降级改价路径。
var errRepriceNotWired = errors.New("改价能力未接入")

// repriceFacts 汇总一次改价在本地阶段已经确认的事实，供审计事件与平台入参复用。
// 闸门提前失败时字段只填到失败那一刻为止：审计只记录已确认的事实，未确认的一律留零值，
// 绝不把猜测写进审计（例如草稿不存在时不得写入任何账号或商品标识）。
type repriceFacts struct {
	// userID 是发起改价的用户；审计按它隔离，闸门全程不需要重新读取。
	userID int64
	// draftID 是被改价草稿的主键；草稿读取失败时仍然已知，用于审计定位。
	draftID int64
	// nowUnix 是本次调用使用的注入时钟读数（Unix 秒）；审计时间戳与频率闸门共用同一个值。
	nowUnix int64
	// draft 是通过归属与状态门禁的草稿；闸门提前失败时为零值。
	draft Draft
	// purchase 是草稿对应的采购单；闸门提前失败时为零值。
	purchase Purchase
	// floorPriceCents 是当时生效的冻结底价，单位为分；底价未确认时为 0。
	floorPriceCents int64
}

// RepriceService 编排受控在售改价：本地闸门全部成立后才允许发起恰好一次平台改价请求，
// 每次调用（含被拦下）都写一条审计事件，平台结果不确定时永久禁止自动重放。
type RepriceService struct {
	// drafts 读取草稿事实，提供归属与已上架状态。
	drafts DraftRepository
	// purchases 读取采购单事实，确认它仍对应一件在售商品。
	purchases PurchaseRepository
	// floors 按上架账号与平台商品标识读取冻结底价，是成本下限的唯一权威来源。
	floors FloorReader
	// events 追加审计事件并提供频率与熔断统计。
	events RepriceRepository
	// repricer 执行平台改价；nil 表示组合根未接入改价能力，调用改价时返回明确错误。
	repricer DraftRepricer
	// now 返回当前 Unix 秒；必须由组合根注入，本服务不读取系统时钟。
	now clock
}

// NewRepriceService 构造受控改价服务并校验必需端口；任一必需依赖为 nil 都返回错误，绝不半构造。
// repricer 允许为 nil：它表示组合根没有接入平台改价能力，此时只有改价调用会失败，
// 审计列表照常可用。now 必须显式注入：频率闸门与审计时间戳都依赖它，
// 静默回退到系统时钟会让测试与生产出现两套时间基准。
func NewRepriceService(drafts DraftRepository, purchases PurchaseRepository, floors FloorReader, events RepriceRepository, repricer DraftRepricer, now clock) (*RepriceService, error) {
	if drafts == nil || purchases == nil || floors == nil || events == nil || now == nil {
		return nil, errors.New("受控改价服务依赖端口不能为空")
	}
	return &RepriceService{
		drafts: drafts, purchases: purchases, floors: floors,
		events: events, repricer: repricer, now: now,
	}, nil
}

// ListRepriceEvents 返回用户名下的改价审计事件，按时间倒序。
// limit 原样传给持久层：收敛上限由传输层与持久层负责，本用例不做二次截断，避免两处上限不一致。
func (s *RepriceService) ListRepriceEvents(ctx context.Context, userID int64, limit int) ([]RepriceEvent, error) {
	return s.events.ListRepriceEvents(ctx, userID, limit)
}

// RepriceDraft 对一件已上架商品执行一次受控降价。
//
// 门禁顺序不可调整（先本地事实、后平台请求）：草稿必须存在且属于该用户，草稿必须处于已上架且
// 非不确定状态，采购单必须仍处于已上架状态，商品标识必须非空，改价目标必须为正，冻结底价必须存在
// 且不被跌破，频率与熔断闸门必须放行，最后才允许发起恰好一次平台改价请求。
// 顺序一旦调换，就会出现「已经向平台发出请求但本地前置事实不成立」的不可收口状态：
// 底价未知时改价等于放弃成本下限，频率闸门后置等于把风控暴露在已经发出去的请求上。
//
// 平台阶段只调用一次改价端口，绝不重试：平台是否已执行只由这次调用的返回值唯一决定，
// 审计写入失败不得改变分类（见 finish）。
func (s *RepriceService) RepriceDraft(ctx context.Context, userID, draftID int64, newPriceCents int64) (DraftRepriceResult, error) {
	// nowUnix 是本次调用使用的注入时钟读数（Unix 秒）；审计时间戳与频率闸门共用它，
	// 避免同一次调用里出现两个不同的时间基准。
	nowUnix := s.now()
	// facts、reason、gateErr 分别是本地闸门确认的事实、审计原因摘要与拒绝错误。
	facts, reason, gateErr := s.checkLocalGates(ctx, userID, draftID, newPriceCents, nowUnix)
	if gateErr != nil {
		// skipped 保存被本地闸门拦下的结果；平台零请求，因此 Skipped 为 true。
		skipped := DraftRepriceResult{Skipped: true, FloorPriceCents: facts.floorPriceCents, Reason: reason}
		// event 是本次被拦下尝试的审计事件；它没有联系平台，因此 PlatformContacted 为 false。
		event := newRepriceEvent(facts, RepriceStatusSkipped, false, 0, 0, reason)
		return s.finish(ctx, event, skipped, gateErr)
	}
	return s.repriceOnPlatform(ctx, facts, newPriceCents)
}

// checkLocalGates 依次执行全部本地闸门，零平台请求。
// ctx 是调用方上下文；userID、draftID 定位草稿；newPriceCents 是改价目标，单位为分；
// nowUnix 是注入时钟读数（Unix 秒）。
// 返回值依次是已确认的事实、审计用的中文原因摘要与拒绝错误；闸门全部通过时错误为 nil。
//
// 顺序不可调整：越靠前的闸门越便宜、越不可能产生副作用，越靠后的闸门越接近平台请求。
// 底价闸门必须在频率闸门之前：底价未知时连「该不该联系平台」都不该讨论。
// 频率闸门必须在熔断闸门之前：熔断是永久状态，频率是瞬时状态，先判瞬时状态可以避免
// 每次超限都去扫描审计列表。
func (s *RepriceService) checkLocalGates(ctx context.Context, userID, draftID, newPriceCents, nowUnix int64) (repriceFacts, string, error) {
	// facts 保存已确认的事实，闸门提前失败时只填到失败那一刻为止。
	facts := repriceFacts{userID: userID, draftID: draftID, nowUnix: nowUnix}
	// draft、draftErr 保存草稿读取结果与失败原因；归属由仓储在读取时一并判定。
	draft, draftErr := s.drafts.Get(ctx, userID, draftID)
	if draftErr != nil {
		return facts, "草稿不存在或读取失败，未发起平台改价", draftErr
	}
	facts.draft = draft
	// 不确定状态下连改价都不允许：那时既不能证明商品在售，也不能证明商品已不在售，
	// 再发一次请求只会把「不确定」变成「更不确定」。
	if draft.Status == draftStatusUncertain {
		return facts, "草稿远端状态不确定，无法证明商品仍在售，未发起平台改价", ErrRepriceDraftUncertain
	}
	if draft.Status != draftStatusPublished {
		return facts, "草稿不是已上架状态，未发起平台改价", ErrDraftLocked
	}
	// purchase、purchaseErr 保存草稿对应的采购单与读取失败原因。
	purchase, purchaseErr := s.purchases.Get(ctx, userID, draft.PurchaseID)
	if purchaseErr != nil {
		return facts, "采购单读取失败，未发起平台改价", purchaseErr
	}
	facts.purchase = purchase
	// 采购单必须仍处于已上架状态：已售出、已退货或已放弃的采购单不再对应一个可改价的在售商品，
	// 此时强行改价会把已经成交的事实改成「还在卖」。
	if purchase.Status != "listed" {
		return facts, "采购单已不在已上架状态，不再对应可改价的在售商品，未发起平台改价", ErrDraftLocked
	}
	// 商品标识是定位平台商品的唯一依据；缺失时绝不降级为「按标题猜商品」，
	// 猜错商品等于给别人的在售商品改价。
	if strings.TrimSpace(draft.PublishedItemID) == "" {
		return facts, "草稿缺少平台商品标识，拒绝按标题猜测商品，未发起平台改价", errRepriceMissingItemID
	}
	// 改价目标必须是正金额，单位为分；非正金额没有业务含义，传到平台只会变成异常请求。
	if newPriceCents <= 0 {
		return facts, "改价目标金额必须为正，单位为分，未发起平台改价", invalid("改价目标金额必须为正，单位为分")
	}
	// floorCents、floorErr 保存按上架账号与商品标识反查到的冻结底价与失败原因。
	floorCents, floorErr := s.floors.FloorByListedItem(ctx, draft.ListedCookieID, draft.PublishedItemID)
	if floorErr != nil {
		// 底价未知时一律拒绝改价：没有成本下限就降价，等于用未知成本做亏损决策。
		if errors.Is(floorErr, ErrNoFloor) {
			return facts, "无关联采购单，无法确认成本下限", fmt.Errorf("%w，无法确认成本下限", ErrNoFloor)
		}
		return facts, "冻结底价读取失败，无法确认成本下限", floorErr
	}
	// 底价非正同样视为未知：零底价意味着反查命中了一条没有成本事实的行，不能当作「没有下限」。
	if floorCents <= 0 {
		return facts, "冻结底价无效，无法确认成本下限", errRepriceInvalidFloor
	}
	facts.floorPriceCents = floorCents
	// 底价是下限而不是禁区：等于底价不算跌破，低于底价必须拒绝。
	if newPriceCents < floorCents {
		return facts, "改价目标低于冻结底价，未发起平台改价", ErrRepriceFloorBreach
	}
	// lastContactAt、lastContactErr 保存该账号最近一次真正联系平台的时间与读取失败原因；
	// 该值同时供熔断闸门复用，避免同一次调用重复查询。
	lastContactAt, lastContactErr := s.events.LastPlatformContactAt(ctx, draft.ListedCookieID)
	if lastContactErr != nil {
		// 读不到最近联系时间就无法证明间隔足够，只能拒绝：少发一次请求永远比多发一次安全。
		return facts, "读取该账号最近一次平台联系时间失败，无法确认频率间隔，未发起平台改价", lastContactErr
	}
	if lastContactAt > 0 && nowUnix-lastContactAt < RepriceMinIntervalSeconds {
		return facts, "距上次平台改价不足最小间隔，未发起平台改价", ErrRepriceRateLimited
	}
	// contactsToday、countErr 保存该账号近一天真正联系过平台的次数与统计失败原因。
	contactsToday, countErr := s.events.CountPlatformContactsSince(ctx, draft.ListedCookieID, nowUnix-secondsPerDay)
	if countErr != nil {
		return facts, "统计该账号单日平台改价次数失败，无法确认是否超限，未发起平台改价", countErr
	}
	if contactsToday >= RepriceDailyCap {
		return facts, "单账号单日平台改价次数已达上限，未发起平台改价", ErrRepriceRateLimited
	}
	// circuitOpen、circuitReason 表示该账号是否处于熔断状态以及熔断原因。
	circuitOpen, circuitReason := s.repriceCircuitOpen(ctx, userID, draft.ListedCookieID)
	if circuitOpen {
		return facts, circuitReason, ErrRepriceCircuitOpen
	}
	if s.repricer == nil {
		return facts, "改价能力未接入，未发起平台改价", errRepriceNotWired
	}
	return facts, "", nil
}

// repriceCircuitOpen 判断该账号是否处于熔断状态。
// ctx 是调用方上下文；userID 用于读取用户名下的审计列表；cookieID 是被判断的账号标识。
// 返回值依次是是否熔断与熔断原因的中文摘要；未熔断时原因为空串。
//
// 判定只看「该账号最近一条真正联系过平台的事件」：skipped 事件不联系平台，绝不能用于复位熔断。
// 这一点决定了熔断是否真的永久：频率与底价闸门排在熔断闸门之前，
// 熔断后每一次调用都会先被它们拦下并写入 skipped 事件，
// 若把 skipped 计入「最近一次事件」，一次被拦下的尝试就会把永久熔断悄悄解除。
//
// 读不到审计、窗口饱和却找不到该账号的联系事件时一律按熔断处理（fail-closed）：
// 无法证明安全就拒绝，宁可多要一次人工核对，也不放行一个可能已被平台执行过未知写入的账号。
func (s *RepriceService) repriceCircuitOpen(ctx context.Context, userID int64, cookieID string) (bool, string) {
	// events、listErr 保存用户名下的审计事件与读取失败原因。
	events, listErr := s.events.ListRepriceEvents(ctx, userID, repriceCircuitScanLimit)
	if listErr != nil {
		return true, "读取改价审计失败，无法确认该账号最近一次改价结果，需人工核对"
	}
	// event 是按时间倒序遍历时的当前事件；审计按时间倒序返回，首个命中即该账号最近一次联系。
	for _, event := range events {
		if event.CookieID != cookieID || !event.PlatformContacted {
			continue
		}
		if event.Status == RepriceStatusUncertain {
			return true, "该账号最近一次改价结果不确定，已熔断，需人工核对后恢复"
		}
		return false, ""
	}
	// saturated 表示审计窗口是否饱和；饱和时更早的历史可能包含该账号的不确定结果。
	saturated := len(events) >= repriceCircuitScanLimit
	if saturated {
		return true, "审计窗口内找不到该账号的联系记录，无法确认最近一次改价结果，需人工核对"
	}
	// 窗口未饱和且完全找不到联系事件：该账号从未联系过平台，不存在需要熔断的不确定结果。
	return false, ""
}

// repriceOnPlatform 发起恰好一次平台改价并按结果分类写审计。
// ctx 是调用方上下文；facts 是本地闸门已确认的事实；newPriceCents 是改价目标，单位为分。
// 返回值是改价结果与分类后的错误；平台成功但三项核对任一不成立时按不确定处理。
//
// 分类顺序不可调整：先看平台是否报错，再看端口是否给出写前售价，再看平台是否真的降价，最后看生效价是否等于目标价。
// 任何一步不成立都不能记为 applied：applied 意味着「平台已确认按要求降价并生效」，
// 记错会让后续的频率统计与熔断判断建立在虚假事实上。
func (s *RepriceService) repriceOnPlatform(ctx context.Context, facts repriceFacts, newPriceCents int64) (DraftRepriceResult, error) {
	// input 是平台改价端口入参：账号与商品标识只能来自已上架事实，不得由调用方改写。
	input := DraftRepriceInput{
		UserID:   facts.userID,
		CookieID: facts.draft.ListedCookieID,
		DraftID:  facts.draft.ID,
		ItemID:   facts.draft.PublishedItemID,
	}
	// platformResult、platformErr 分别是平台改价结果与失败原因；
	// 一次调用只发起一次平台请求，这里绝不重试，重试会把一次改价变成多次平台写入。
	platformResult, platformErr := s.repricer.RepriceDraft(ctx, input, newPriceCents)
	if platformErr != nil {
		// 调用方上下文已取消或超时时不采信端口的「零请求」声明：取消可能发生在请求发出之后，
		// 此时只有人工核对才能证明平台状态，因此一律按不确定处理。
		if errors.Is(platformErr, ErrRepriceUncertain) || ctx.Err() != nil {
			// uncertainErr 是包装后的不确定错误；一旦置不确定就永久禁止自动重放。
			uncertainErr := fmt.Errorf("%w：%w", ErrRepriceUncertain, platformErr)
			// uncertain 保存不确定结果：平台价格快照不可信，因此两个价格一律留 0。
			uncertain := DraftRepriceResult{FloorPriceCents: facts.floorPriceCents, Reason: "平台改价结果不确定，永久禁止自动重放，需人工核对"}
			// event 是本次不确定尝试的审计事件；平台可能已收到请求，因此 PlatformContacted 为 true。
			event := newRepriceEvent(facts, RepriceStatusUncertain, true, 0, 0, uncertain.Reason)
			return s.finish(ctx, event, uncertain, uncertainErr)
		}
		// 平台明确拒绝或可证明平台未收到请求：价格未变，不置不确定，使用者修正条件后可以再次尝试。
		// 该分支仍然记为联系过平台：宁可多计一次联系次数，也不能少计而突破频率上限。
		// 平台侧本地闸门（虚拟类目、多规格、非在售、只降不涨）已经把写前平台快照售价带在错误链上，
		// 必须如实记入审计：平台层零写请求，这个价格就是本次尝试之前平台上的实际售价，
		// 把它记成 0 会让审计里唯一的价格事实丢失，使用者无法核对平台实际售价是多少。
		// 普通平台拒绝与端口未给出快照时两个价格都留 0：那时没有任何可信的平台快照价格。
		// gateErr 是平台侧本地闸门事实；不属于四道闸门时 errors.As 落空，改前价留 0。
		var gateErr *RepriceLocalGateError
		// beforePriceCents 是写请求发出前平台快照里的实际售价，单位为分；未取得时为 0。
		beforePriceCents := int64(0)
		// rejectedReason 是本次被拒绝尝试的中文原因摘要；平台侧本地闸门优先使用其安全原因。
		rejectedReason := "平台明确拒绝改价或未收到请求，价格未变，可修正后再次尝试"
		if errors.As(platformErr, &gateErr) {
			beforePriceCents = gateErr.BeforePriceCents
			rejectedReason = gateErr.Error()
		}
		// rejected 保存被拒绝结果；生效价一律留 0：写请求未发出，价格确实没有生效。
		rejected := DraftRepriceResult{
			BeforePriceCents: beforePriceCents, FloorPriceCents: facts.floorPriceCents, Reason: rejectedReason,
		}
		// event 是本次被拒绝尝试的审计事件；它已经进入平台阶段，因此 PlatformContacted 为 true。
		event := newRepriceEvent(facts, RepriceStatusRejected, true, rejected.BeforePriceCents, 0, rejected.Reason)
		return s.finish(ctx, event, rejected, platformErr)
	}
	// 端口没给出写前平台快照售价时无法核对方向：既不能证明本次是降价，也不能证明平台没被改高。
	// 按不确定处理而不是默认相信结果，否则一个违约的端口就能让任意涨价被记成 applied。
	if platformResult.BeforePriceCents <= 0 {
		// missingErr 同时命中不确定与缺少写前售价两个哨兵：调用方既能按不确定禁止重放，也能看出具体原因。
		missingErr := fmt.Errorf("%w：%w", ErrRepriceUncertain, ErrRepriceBeforePriceMissing)
		// missing 保存缺少写前售价的结果；平台已确认执行，因此生效价如实记录，写前价留 0 表示未取得。
		missing := DraftRepriceResult{
			AppliedPriceCents: platformResult.AppliedPriceCents,
			FloorPriceCents:   facts.floorPriceCents, Reason: "平台未给出改价前售价，无法核对是否降价，需人工核对",
		}
		// event 是缺少写前售价的审计事件；平台已确认执行，因此 PlatformContacted 为 true。
		event := newRepriceEvent(facts, RepriceStatusUncertain, true, 0, missing.AppliedPriceCents, missing.Reason)
		return s.finish(ctx, event, missing, missingErr)
	}
	// 端口违约：平台层本应在写请求发出前拦下目标价不低于快照售价的情况（零写请求），
	// 走到这里说明写请求已经发出，平台可能已把价格改高。本批不做自动回滚改价，只能标记不确定交人工核对。
	if newPriceCents >= platformResult.BeforePriceCents {
		// notDecreaseErr 同时命中不确定与未降价两个哨兵：调用方既能按不确定禁止重放，也能看出具体原因。
		notDecreaseErr := fmt.Errorf("%w：%w", ErrRepriceUncertain, ErrRepriceNotDecrease)
		// drifted 保存价格漂移结果：平台快照是真实事实，如实记入结果与审计供人工核对。
		drifted := DraftRepriceResult{
			BeforePriceCents: platformResult.BeforePriceCents, AppliedPriceCents: platformResult.AppliedPriceCents,
			FloorPriceCents: facts.floorPriceCents, Reason: "平台当前售价已不高于改价目标，本批只做降价，需人工核对",
		}
		// event 是价格漂移的审计事件；平台已确认执行，因此两个价格都如实记录。
		event := newRepriceEvent(facts, RepriceStatusUncertain, true, drifted.BeforePriceCents, drifted.AppliedPriceCents, drifted.Reason)
		return s.finish(ctx, event, drifted, notDecreaseErr)
	}
	// 平台确认成功但生效价不等于目标价：无法证明平台按要求改价，同样只能人工核对。
	// 生效价非正意味着端口没给出回读确认值，同样属于无法核对，不能当作降价成功。
	if platformResult.AppliedPriceCents != newPriceCents {
		// mismatchErr 是包装后的不确定错误；生效价与目标价不一致意味着平台行为不可解释。
		mismatchErr := fmt.Errorf("%w：平台生效价 %s 元与改价目标 %s 元不一致", ErrRepriceUncertain,
			FormatCents(platformResult.AppliedPriceCents), FormatCents(newPriceCents))
		// mismatched 保存生效价不一致的结果：平台快照是真实事实，如实记入结果与审计。
		mismatched := DraftRepriceResult{
			BeforePriceCents: platformResult.BeforePriceCents, AppliedPriceCents: platformResult.AppliedPriceCents,
			FloorPriceCents: facts.floorPriceCents, Reason: "平台生效价与改价目标不一致，需人工核对",
		}
		// event 是生效价不一致的审计事件；平台已确认执行，因此两个价格都如实记录。
		event := newRepriceEvent(facts, RepriceStatusUncertain, true, mismatched.BeforePriceCents, mismatched.AppliedPriceCents, mismatched.Reason)
		return s.finish(ctx, event, mismatched, mismatchErr)
	}
	// applied 保存改价生效结果；底价以本地闸门确认的值为准，端口返回值不得覆盖它。
	applied := DraftRepriceResult{
		BeforePriceCents: platformResult.BeforePriceCents, AppliedPriceCents: platformResult.AppliedPriceCents,
		FloorPriceCents: facts.floorPriceCents, Reason: "平台已确认改价生效",
	}
	// event 是改价生效的审计事件；平台已确认执行，因此 PlatformContacted 为 true。
	event := newRepriceEvent(facts, RepriceStatusApplied, true, applied.BeforePriceCents, applied.AppliedPriceCents, applied.Reason)
	return s.finish(ctx, event, applied, nil)
}

// newRepriceEvent 用已确认的事实构造审计事件；未确认的字段一律留零值。
// facts 是本地闸门确认的事实；status 是审计状态；platformContacted 表示是否真正联系过平台；
// beforeCents、afterCents 是平台实际售价，单位为分，未取得可信快照时传 0；
// reason 是中文原因摘要，禁止含凭证与商品标题正文；返回值是待追加的审计事件。
func newRepriceEvent(facts repriceFacts, status string, platformContacted bool, beforeCents, afterCents int64, reason string) RepriceEvent {
	return RepriceEvent{
		UserID:            facts.userID,
		PurchaseID:        facts.draft.PurchaseID,
		DraftID:           facts.draftID,
		CookieID:          facts.draft.ListedCookieID,
		ItemID:            facts.draft.PublishedItemID,
		BeforePriceCents:  beforeCents,
		AfterPriceCents:   afterCents,
		FloorPriceCents:   facts.floorPriceCents,
		Status:            status,
		PlatformContacted: platformContacted,
		Reason:            reason,
		CreatedAtUnix:     facts.nowUnix,
	}
}

// finish 写审计并把审计失败附加到已确定的改价结果上。
// ctx 是调用方上下文；event 是待追加的审计事件；result 是已确定的改价结果；
// outcome 是本地闸门或平台阶段已经确定的错误，nil 表示改价已生效。
// 返回值是改价结果与最终错误。
//
// 审计是旁路记录：平台是否已执行只由平台调用结果唯一决定。
// 因此审计失败时成功仍然是成功（错误里只带审计失败信息），普通错误也不会被翻转成不确定。
func (s *RepriceService) finish(ctx context.Context, event RepriceEvent, result DraftRepriceResult, outcome error) (DraftRepriceResult, error) {
	// auditErr 保存审计追加的失败原因；主键副本由持久层生成，本用例不关心。
	_, auditErr := s.events.AppendRepriceEvent(ctx, event)
	if auditErr == nil {
		return result, outcome
	}
	// auditFailure 是包装后的审计失败错误；它只作为附加信息挂在错误链上，不参与分类。
	auditFailure := fmt.Errorf("写审计失败: %w", auditErr)
	if outcome == nil {
		// 改价已生效：结果仍然是成功结果，错误只用于让调用方知道审计缺失，需要补记。
		return result, fmt.Errorf("改价已生效但写审计失败: %w", auditErr)
	}
	// 分类已经确定：errors.Join 同时保留两个错误，调用方对两个哨兵的 errors.Is 都能命中，
	// 而不会把普通拒绝翻转成不确定，也不会把不确定降级成普通失败。
	return result, errors.Join(outcome, auditFailure)
}
