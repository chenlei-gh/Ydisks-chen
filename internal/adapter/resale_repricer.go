package adapter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
)

// errResaleRepriceUnsupported 表示当前注入的平台客户端不具备在售商品改价能力。
// 平台客户端接口本身不含该能力，因此按需类型断言；断言失败必须给出明确错误而不是静默成功，
// 否则使用者会以为价格已经降下来，实际商品仍按原价在售。
var errResaleRepriceUnsupported = errors.New("当前平台客户端不支持在售商品改价")

// errResaleRepriceMissingResult 表示平台调用既没有报错也没有给出结果对象。
// 这种情况下既无法证明价格是否已生效，也取不到写前平台快照售价，
// 只能按不确定处理交人工核对，绝不能当成成功或当成「价格未变」。
var errResaleRepriceMissingResult = errors.New("平台未给出在售改价结果，无法核对是否生效")

// errResaleRepricePrecheckUnsupported 表示托管预检需要的只读详情能力在当前平台客户端上不可用。
// 这属于部署能力缺陷而不是商品条件不成立：必须按零请求错误上报并让托管链路熔断，绝不能包装成本地闸门，
// 否则应用层会把它误判成「商品不满足条件」并停用单品，而真正的问题是客户端缺能力。
var errResaleRepricePrecheckUnsupported = errors.New("当前平台客户端不支持读取在售商品详情，无法完成托管改价预检")

// errResaleRepricePrecheckNoPrice 表示托管预检没有从平台快照拿到有效现价。
// 没有可信现价就无法确认降价方向与幅度，只能按零请求拒绝；它同样不是本地闸门，应用层据此熔断而不是停用单品。
var errResaleRepricePrecheckNoPrice = errors.New("托管改价预检未获取到有效平台现价")

// ResaleRepricer 把应用层受控在售改价端口适配到账号凭证与平台改价端点。
//
// 频率约束（不可放宽）：一次 RepriceDraft 调用最多对应一次平台改价调用，适配器内不循环、不并发、不批量、不重试。
// 平台改价方法内部已包含「读快照 → 写编辑 → 回读确认」三次请求。手动路径（MaxSingleDropBps == 0）不额外读取，
// 固定 3 次 MTOP；托管路径（MaxSingleDropBps > 0）在写请求前至多增加 1 次只读 EditItemDetail 快照预检，
// 合计至多 4 次 MTOP。预检只读取一次、不重试、不循环，并且必须先于写请求，用来在平台现价上复核
// 「只降不涨」与「单次最大降幅」两条应用层无法在本地确认的事实。
// 频率、日上限、底价与熔断全部由应用层负责：适配器一旦自行判定就会与应用层闸门出现两套口径，
// 端口返回值覆盖底价会击穿成本下限。
//
// 凭证边界：Cookie 明文只在适配器内短暂流转，只用于平台请求与写回数据库；
// 任何日志、错误信息、返回值都不包含凭证值。账号归属校验不在本适配器内，
// 由应用层与传输层按当前登录用户拦截越权账号。
//
// 错误翻译边界：本适配器是唯一知道平台改价错误分类的地方，应用层只识别自己的哨兵。
// 分类顺序不可调整：零请求与平台明确拒绝必须先于不确定判定，
// 因为零请求错误的错误链里可能同时带着令牌过期分类，先判不确定会把缺令牌账号永久锁死。
type ResaleRepricer struct {
	// store 提供账号凭证读取与写回；凭证不出适配器。
	store *db.Store
	// clientProvider 返回当前可用的平台客户端。
	// 生产装配必须传入平台客户端工厂，禁止注入自带 HTTP 客户端绕开账号级节流。
	clientProvider func() MTOPClient
}

// resaleRepriceCredentialSnapshot 是本次平台改价使用的凭证快照与请求上下文。
type resaleRepriceCredentialSnapshot struct {
	// initial 是请求前读取的凭证视图，只用于平台调用结束后的指纹复核。
	initial db.CookiePlatformRuntimeData
	// requestContext 携带完整 Cookie Jar 或平面 Cookie 会话，只服务本次请求。
	requestContext context.Context
	// session 吸收平台响应 Set-Cookie 后的会话状态，变化部分由适配器写回。
	session *mtop.CookieSession
}

// NewResaleRepricer 创建受控在售改价平台适配器。
// store 与 clientProvider 缺失时仍会构造成功，由各方法在入口处拒绝，避免半构造对象被误用。
func NewResaleRepricer(store *db.Store, clientProvider func() MTOPClient) *ResaleRepricer {
	return &ResaleRepricer{store: store, clientProvider: clientProvider}
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库或平台。
// 返回值是装配校验的失败原因，装配完整时为 nil。
func (r *ResaleRepricer) validate() error {
	if r == nil || r.store == nil || r.store.Cookies == nil || r.clientProvider == nil {
		return errors.New("在售改价适配器未初始化")
	}
	return nil
}

// RepriceDraft 用账号凭证对一件在售商品执行一次受控降价。
//
// ctx 是调用方上下文，取消时平台调用随之取消；input 携带执行账号与平台商品标识；
// newPriceCents 是改价目标价，单位为分，由应用层闸门确认后传入。手动路径下本适配器不做任何价格判定；
// 托管路径（input.MaxSingleDropBps > 0）下额外用平台快照现价复核只降不涨与单次最大降幅，仍不做底价判定。
// input.BackgroundPacing 为 true 时，上下文在读取凭证前即标记为后台批量访问，本次全部 MTOP 请求走 ≥5 秒节流间隔。
// 返回值是改价结果与错误：成功时 BeforePriceCents 与 AppliedPriceCents 必须原样取自平台结果，
// FloorPriceCents 一律留 0 —— 底价由应用层本地闸门确认，端口返回值覆盖它会破坏成本下限。
//
// 账号标识或商品标识为空时直接返回普通错误且不发出任何平台请求：这两种都是本地输入问题，
// 平台什么都没收到，因此不得包装不确定哨兵，使用者修正后必须还能再次尝试。
func (r *ResaleRepricer) RepriceDraft(ctx context.Context, input resaleapp.DraftRepriceInput, newPriceCents int64) (resaleapp.DraftRepriceResult, error) {
	// validateErr 保存装配校验的失败原因。
	if validateErr := r.validate(); validateErr != nil {
		return resaleapp.DraftRepriceResult{}, validateErr
	}
	// normalizedCookieID 是去除首尾空白后的账号标识。
	normalizedCookieID := strings.TrimSpace(input.CookieID)
	if normalizedCookieID == "" {
		return resaleapp.DraftRepriceResult{}, errors.New("在售改价缺少账号标识")
	}
	if strings.TrimSpace(input.ItemID) == "" {
		return resaleapp.DraftRepriceResult{}, errors.New("在售改价缺少平台商品标识")
	}
	// ctx 为 nil 时兜底为 Background：下游 Cookie 会话派生与平台调用都依赖非空上下文，nil 会在凭证读取处 panic。
	if ctx == nil {
		ctx = context.Background()
	}
	// 后台节流标记必须在 r.begin 之前打到上下文上：begin 派生的 requestContext 会继承它，
	// 本次预检与改价的全部 MTOP 请求才都能按后台 ≥5 秒间隔排队。手动路径不打标记，保持交互式间隔。
	if input.BackgroundPacing {
		ctx = mtop.WithBackgroundPacing(ctx)
	}
	// client 是当前注入的平台客户端实例。
	client := r.clientProvider()
	if client == nil {
		return resaleapp.DraftRepriceResult{}, errors.New("在售改价平台客户端未装配")
	}
	// pricer、supported 表示该客户端是否具备在售改价能力。
	// 能力断言放在读取凭证之前：平台不支持时不得解密任何账号 Cookie。
	pricer, supported := client.(mtop.ItemEditPricer)
	if !supported {
		return resaleapp.DraftRepriceResult{}, errResaleRepriceUnsupported
	}
	// snapshot、beginErr 保存本次请求的凭证快照与会话；读取失败时不得发起平台请求。
	snapshot, beginErr := r.begin(ctx, normalizedCookieID)
	if beginErr != nil {
		return resaleapp.DraftRepriceResult{}, beginErr
	}
	// 托管路径（MaxSingleDropBps > 0）先做一次只读快照预检：平台现价可能已相对本地记录漂移，
	// 只有读到平台此刻的售价才能确认目标价确实严格低于它、且降幅不超过单次上限。
	// 预检未通过时写请求绝不发出；返回的错误按本地闸门（四道闸门）或零请求（其它）分类，绝不包装成成功。
	if input.MaxSingleDropBps > 0 {
		// precheckErr 保存托管预检的失败原因；非 nil 时写请求绝不发出。
		if precheckErr := r.precheckManagedReprice(snapshot.requestContext, client, snapshot.initial.Value, input.ItemID, newPriceCents, input.MaxSingleDropBps); precheckErr != nil {
			// persistErr 保存预检阶段的凭证写回结果；预检请求同样可能引起 Set-Cookie 轮换，写回失败与预检错误一并返回。
			// 与写路径一致：写回失败只通过 errors.Join 附加，不得翻转预检错误的分类。
			if persistErr := r.persist(ctx, snapshot.initial, snapshot.session, ""); persistErr != nil {
				return resaleapp.DraftRepriceResult{}, errors.Join(precheckErr, persistErr)
			}
			return resaleapp.DraftRepriceResult{}, precheckErr
		}
	}
	// result、repriceErr 保存唯一一次平台调用的结果与错误；本方法不因任何错误再调用第二次。
	result, repriceErr := pricer.EditItemPrice(snapshot.requestContext, snapshot.initial.Value, input.ItemID, newPriceCents)
	// updatedCookies 是平台客户端可能单独返回的扁平 Cookie，只用于持久化，禁止写入日志、错误或返回值。
	updatedCookies := ""
	if result != nil {
		updatedCookies = result.UpdatedCookies
	}
	// persistErr 保存凭证写回结果；写回失败必须与平台错误一并返回，不能静默丢弃凭证轮换。
	// 写回失败只通过 errors.Join 附加，不得翻转改价错误的分类：
	// 平台是否已执行改价由平台调用结果唯一决定，本地写库结果不能改变这个事实。
	persistErr := r.persist(ctx, snapshot.initial, snapshot.session, updatedCookies)
	if repriceErr != nil {
		// mapped 是把平台错误翻译成应用层语义后的错误；它决定本次改价是否进入不确定状态，必须先于写回错误返回。
		mapped := mapResaleRepriceError(repriceErr)
		if persistErr != nil {
			return resaleapp.DraftRepriceResult{}, errors.Join(mapped, persistErr)
		}
		return resaleapp.DraftRepriceResult{}, mapped
	}
	if result == nil {
		// 平台既没报错也没给结果：无法证明价格是否生效，也无法核对方向，只能按不确定处理。
		return resaleapp.DraftRepriceResult{}, errors.Join(resaleapp.ErrRepriceUncertain, errResaleRepriceMissingResult)
	}
	// 平台已确认改价成功：凭证没写回不构成改价失败，把它降级成失败会让使用者
	// 误以为价格没改而再点一次，从而对同一件商品发出第二次真实降价。
	// 底价字段刻意留零值：它是应用层本地闸门的事实，端口返回值不得覆盖。
	return resaleapp.DraftRepriceResult{
		BeforePriceCents:  result.BeforePriceCents,
		AppliedPriceCents: result.AppliedPriceCents,
	}, nil
}

// mapResaleRepriceError 把平台改价错误翻译成应用层语义。
//
// err 是平台改价方法返回的失败原因；返回值是应用层可识别的错误，平台原始错误始终保留在错误链里。
//
// 判定顺序不可调整：
//  1. 可证明平台未收到任何写请求 → 普通错误，价格未变，允许再次尝试；
//     其中四道快照闸门（虚拟类目、多规格、非在售、只降不涨）额外翻译成应用层本地闸门哨兵，
//     因为它们意味着「平台快照已读到但平台层自行拒绝」而不是「端口未被调用」。
//  2. 平台明确拒绝（商品价格未变）→ 普通错误，允许再次尝试；
//  3. 其余全部（风控、会话失效、平台系统错误、响应无法解析、HTTP 状态异常、传输失败、
//     签名令牌重试耗尽、回读售价与目标不符）→ 包装不确定哨兵，应用层据此永久禁止自动重放。
//
// 第 1 条必须先于第 3 条：零请求错误的错误链里同时带着令牌过期分类，
// 先判不确定会让缺少签名令牌的账号被永久锁死，而平台侧其实什么都没发生。
//
// 四道快照闸门必须收窄到各自哨兵而不是整个零请求标记：
// 零请求标记同时覆盖参数无效、签名令牌始终缺失与载荷构造失败，
// 把它们当成「平台侧闸门拦下」会把凭证不可用与服务端缺陷误报成商品条件不成立。
// 平台错误文本不回显给使用者：其中可能含平台内部返回码与响应片段，由传输层改用固定文案。
func mapResaleRepriceError(err error) error {
	// gateErr 保存四道快照闸门的应用层翻译结果；非 nil 时必须最先返回，
	// 否则零请求标记会把凭证不可用与服务端缺陷误报成商品条件不成立。
	if gateErr := mapResaleRepriceGateError(err); gateErr != nil {
		return gateErr
	}
	if errors.Is(err, mtop.ErrItemEditNotSent) {
		return err
	}
	if errors.Is(err, mtop.ErrItemEditRejected) {
		return err
	}
	return errors.Join(resaleapp.ErrRepriceUncertain, err)
}

// mapResaleRepriceGateError 把平台四道快照闸门错误翻译成应用层本地闸门错误。
//
// err 是平台改价方法返回的失败原因；返回值是应用层本地闸门错误（含哨兵与平台原始错误链），
// 不属于四道闸门时返回 nil，由调用方继续走零请求、平台拒绝与不确定三条分支。
//
// 翻译必须同时完成两件事：
//  1. 把「平台层闸门已读到平台快照售价」这条事实带到应用层，供审计如实记录改前价；
//  2. 把使用者可见的原因收敛成应用层闭集类型与平台层固定安全文本，绝不把平台字段原值带上去。
//
// 平台错误可能不是类型化闸门错误（既有测试与历史调用方只注入哨兵 join 的普通错误），
// 此时提取不到平台快照售价，改前价留 0 表示未取得，不得因此改变错误分类或引入 panic。
func mapResaleRepriceGateError(err error) error {
	// kind 是本次命中的闸门类型；按平台层判定顺序取第一个成立的哨兵，保持与平台层闸门顺序一致。
	kind, matched := resaleRepriceGateKind(err)
	if !matched {
		return nil
	}
	// gateErr 保存平台层类型化闸门错误；提取失败时保持 nil，改前价留 0。
	// gate 是平台层带上来的闸门事实；其 Reason 禁止对外传播，只取快照售价与安全补充说明。
	var gate *mtop.ItemEditGateError
	// beforePriceCents 是写请求发出前平台快照里的实际售价，单位为分；平台未给出时为 0。
	beforePriceCents := int64(0)
	// safeDetail 是可安全对外展示的补充说明，只取平台层固定常量文本。
	safeDetail := ""
	if errors.As(err, &gate) {
		beforePriceCents = gate.BeforePriceCents
		safeDetail = gate.SafeDetail
	}
	// localGate 是应用层本地闸门事实；平台原始错误必须留在错误链上，供人工核对时定位原因。
	localGate := &resaleapp.RepriceLocalGateError{Kind: kind, BeforePriceCents: beforePriceCents, Detail: safeDetail}
	return errors.Join(resaleapp.ErrRepriceLocalGate, localGate, err)
}

// resaleRepriceGateKind 按平台层闸门顺序判定平台错误属于哪一道快照闸门。
// err 是平台改价方法返回的失败原因；返回值依次是命中的闸门类型与是否命中。
// 判定顺序必须与平台层 EditItemPrice 的闸门顺序一致：同一件商品同时命中多道闸门时，
// 报告的类型就是平台层实际拒绝的那一道，顺序不一致会让使用者看到与平台层不同的拒绝原因。
func resaleRepriceGateKind(err error) (resaleapp.RepriceLocalGateKind, bool) {
	switch {
	case errors.Is(err, mtop.ErrItemEditVirtualCategory):
		return resaleapp.RepriceGateVirtualCategory, true
	case errors.Is(err, mtop.ErrItemEditMultiSKU):
		return resaleapp.RepriceGateMultiSKU, true
	case errors.Is(err, mtop.ErrItemEditNotOnSale):
		return resaleapp.RepriceGateNotOnSale, true
	case errors.Is(err, mtop.ErrItemEditNotDecrease):
		return resaleapp.RepriceGateNotDecrease, true
	default:
		return "", false
	}
}

// begin 在账号凭证锁内读取平台凭证视图并创建本次请求的 Cookie 会话。
// ctx 是调用方上下文；accountID 是执行改价的账号标识。
// 返回值是本次请求的凭证快照与失败原因；锁内只做数据库读取与上下文构造，平台 I/O 开始前必须已经释放锁。
func (r *ResaleRepricer) begin(ctx context.Context, accountID string) (resaleRepriceCredentialSnapshot, error) {
	// unlock 保护凭证快照读取；平台请求在锁外执行。
	unlock := r.store.LockAccountCredentials(accountID)
	// latest、loadErr 保存平台凭证视图及读取错误。
	latest, loadErr := r.store.Cookies.GetCookiePlatformRuntimeData(ctx, accountID)
	if loadErr != nil {
		unlock()
		if errors.Is(loadErr, db.ErrNotFound) {
			return resaleRepriceCredentialSnapshot{}, errors.New("在售改价账号不存在")
		}
		return resaleRepriceCredentialSnapshot{}, fmt.Errorf("读取在售改价账号凭证失败: %w", loadErr)
	}
	if !hasStoredCredential(latest) {
		unlock()
		return resaleRepriceCredentialSnapshot{}, errors.New("账号凭证不可用")
	}
	// requestContext、session 保存本次请求的 Cookie 会话上下文与会话对象。
	requestContext, session := withCookieSnapshot(ctx, latest)
	// 平台调用不得持锁进行，这里立即释放账号凭证锁。
	unlock()
	return resaleRepriceCredentialSnapshot{initial: latest, requestContext: requestContext, session: session}, nil
}

// persist 在平台调用结束后重新加锁复核凭证指纹，只提交基于同一快照产生的 Cookie 变化。
// ctx 是调用方上下文；initial 是请求前的凭证视图；session 是本次请求的 Cookie 会话；
// updatedCookies 是平台客户端可能单独返回的扁平 Cookie，仅在没有权威会话时兜底使用。
// 返回值是凭证写回失败的原因；指纹变化表示并发流程已写入更新凭证，本次旧响应不得覆盖新状态。
func (r *ResaleRepricer) persist(ctx context.Context, initial db.CookiePlatformRuntimeData, session *mtop.CookieSession, updatedCookies string) error {
	// unlock 保护最新凭证复核和条件写回；锁内只做数据库读写，不执行平台 I/O。
	unlock := r.store.LockAccountCredentials(initial.ID)
	defer unlock()
	// latest、loadErr 保存平台调用结束后的当前凭证视图。
	latest, loadErr := r.store.Cookies.GetCookiePlatformRuntimeData(ctx, initial.ID)
	if loadErr != nil {
		return fmt.Errorf("复核在售改价账号凭证失败: %w", loadErr)
	}
	if latest.UserID != initial.UserID || latest.Value != initial.Value || latest.MetadataJSON != initial.MetadataJSON {
		return errChatCredentialChanged
	}
	if session != nil {
		// value、snapshot、changed 是会话吸收全部 Set-Cookie 后的状态；value 与 snapshot 禁止写入日志或错误。
		value, snapshot, changed := session.State()
		if changed {
			// metadata 保留原有非 Cookie 元数据，并仅在权威会话存在时写回完整快照。
			metadata := cookierefresh.MetadataWithoutSnapshot(latest.MetadataJSON)
			if snapshot != nil {
				metadata = cookierefresh.MetadataWithSnapshot(latest.MetadataJSON, snapshot)
			}
			// writeErr 保存完整 Cookie 会话变化的条件持久化结果。
			if writeErr := r.store.Cookies.UpdateRenewalCookie(ctx, latest.ID, value, metadata, time.Now().Unix()); writeErr != nil {
				return fmt.Errorf("保存在售改价响应 Cookie: %w", writeErr)
			}
			return nil
		}
		if snapshot != nil {
			return nil
		}
	}
	if strings.TrimSpace(updatedCookies) != "" && updatedCookies != latest.Value {
		// metadata 去除可能损坏或不完整的历史快照；平面兼容响应不能冒充完整 Cookie Jar。
		metadata := cookierefresh.MetadataWithoutSnapshot(latest.MetadataJSON)
		// writeErr 保存兼容平面 Cookie 响应的持久化结果。
		if writeErr := r.store.Cookies.UpdateRenewalCookie(ctx, latest.ID, updatedCookies, metadata, time.Now().Unix()); writeErr != nil {
			return fmt.Errorf("保存在售改价响应 Cookie: %w", writeErr)
		}
	}
	return nil
}

// 编译期确认适配器满足应用层端口。
var _ resaleapp.DraftRepricer = (*ResaleRepricer)(nil)

// resaleRepriceOnSaleStatus 是平台 editDetail 快照里的在售状态取值；与平台层写路径的判定常量保持同一字面值。
// 平台层常量未导出，这里只能以字面值复刻，任何一方改动都必须同步核对另一方。
const resaleRepriceOnSaleStatus = "0"

// precheckManagedReprice 是托管路径（MaxSingleDropBps > 0）的写前只读快照预检。
//
// ctx 是已携带 Cookie 会话与后台节流标记的请求上下文；client 是当前平台客户端，只从中断言读取能力；
// cookiesStr 是本次请求的扁平凭证，只交给平台调用；itemID 是平台商品标识；
// newPriceCents 是目标价（分）；maxSingleDropBps 是单次最大降幅（万分比）。
//
// 本函数恰好发起至多一次只读 EditItemDetail，不重试、不循环；未通过时写请求绝不发出。
// 错误分类与写路径 EditItemPrice 内部四道闸门完全一致，复用同一套翻译函数，让应用层对
// 「平台零写请求的商品条件拒绝」与「其它一切异常」保持同一判定口径：
//  1. 客户端不具备读取能力、平台未返回快照、快照无有效现价 → 普通零请求错误（ErrItemEditNotSent），不是本地闸门；
//  2. 读取快照本身失败 → 按写路径同一映射函数翻译（零请求 / 平台拒绝 / 不确定），不是本地闸门；
//  3. 四道闸门（虚拟类目、多规格、非在售、非严格降价或超降幅）→ 本地闸门哨兵，附平台快照现价。
//
// 四道闸门的判定条件必须与 mtop.EditItemPrice 内部逐字一致，否则同一条商品会在预检与写路径得到不同结论。
func (r *ResaleRepricer) precheckManagedReprice(ctx context.Context, client MTOPClient, cookiesStr, itemID string, newPriceCents, maxSingleDropBps int64) error {
	// detailer、detailable 表示该客户端是否具备读取可编辑详情的能力；不具备时无法预检，只能按零请求拒绝。
	detailer, detailable := client.(mtop.ItemEditDetailer)
	if !detailable {
		return errors.Join(mtop.ErrItemEditNotSent, errResaleRepricePrecheckUnsupported)
	}
	// detail、detailErr 保存唯一一次只读快照及其失败原因。
	detail, detailErr := detailer.EditItemDetail(ctx, cookiesStr, strings.TrimSpace(itemID))
	if detailErr != nil {
		// 读取失败按写路径同一映射函数翻译：读取路径不会产生四道闸门错误，因此结果必然不是本地闸门。
		return mapResaleRepriceError(detailErr)
	}
	// detail 为 nil 或快照现价非正都意味着拿不到可信的平台现价，无法确认降价方向与幅度，只能按零请求拒绝。
	if detail == nil || detail.PriceCents <= 0 {
		return errors.Join(mtop.ErrItemEditNotSent, errResaleRepricePrecheckNoPrice)
	}
	// gateErr 保存命中的闸门翻译结果；nil 表示四道闸门全部通过，可以进入写请求。
	if gateErr := resaleRepricePrecheckGate(detail, newPriceCents, maxSingleDropBps); gateErr != nil {
		return gateErr
	}
	return nil
}

// resaleRepricePrecheckGate 按平台层写路径的闸门顺序判定托管预检是否被四道闸门之一拦下。
// detail 是只读快照；newPriceCents 是目标价（分）；maxSingleDropBps 是单次最大降幅（万分比）。
// 返回值是应用层本地闸门错误（含哨兵、闸门事实与零请求标记）；全部通过时返回 nil。
// 判定顺序固定为虚拟类目 → 多规格 → 非在售 → 非严格降价或超降幅，与 mtop.EditItemPrice 一致，
// 同一商品同时命中多道时报告的必须是平台层实际会拒绝的那一道。
func resaleRepricePrecheckGate(detail *mtop.ItemEditDetail, newPriceCents, maxSingleDropBps int64) error {
	// kind 保存本次命中的闸门类型；零值表示尚未命中。
	var kind resaleapp.RepriceLocalGateKind
	switch {
	case detail.IsVirtual:
		kind = resaleapp.RepriceGateVirtualCategory
	case detail.HasSKU:
		kind = resaleapp.RepriceGateMultiSKU
	case detail.ItemStatus != resaleRepriceOnSaleStatus:
		kind = resaleapp.RepriceGateNotOnSale
	case newPriceCents >= detail.PriceCents:
		kind = resaleapp.RepriceGateNotDecrease
	case newPriceCents < detail.PriceCents-(detail.PriceCents*maxSingleDropBps)/10000:
		// 超出单次最大降幅同样归入「只降不涨」闸门：两者都是价格方向/幅度类拦截，且 Kind 是四值闭集不可扩展。
		// Detail 只写固定中文说明，不拼任何平台字段原值。
		return errors.Join(
			resaleapp.ErrRepriceLocalGate,
			&resaleapp.RepriceLocalGateError{Kind: resaleapp.RepriceGateNotDecrease, BeforePriceCents: detail.PriceCents, Detail: "目标价超出单次最大降幅"},
			mtop.ErrItemEditNotSent,
		)
	default:
		return nil
	}
	return errors.Join(
		resaleapp.ErrRepriceLocalGate,
		&resaleapp.RepriceLocalGateError{Kind: kind, BeforePriceCents: detail.PriceCents},
		mtop.ErrItemEditNotSent,
	)
}
