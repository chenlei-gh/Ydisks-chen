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

// errResaleMarketSearchUnsupported 表示当前注入的平台客户端不具备全站行情搜索能力。
// 平台客户端接口本身不含该能力，因此按需类型断言；断言失败必须给出明确错误而不是静默返回空页，
// 否则使用者会把「平台不支持」误读成「这个关键词没有在售商品」。
var errResaleMarketSearchUnsupported = errors.New("当前平台客户端不支持全站行情搜索")

// ResaleMarketSearcher 把应用层行情搜索端口适配到账号凭证与平台全站搜索。
//
// 频率约束（不可放宽）：一次 SearchMarketItems 调用最多对应一次平台请求，适配器内不循环、不并发、不翻页。
// 风控、登录会话失效与签名令牌重试耗尽都由协议层分类后原样返回，适配器不重试、不定时重放。
//
// 凭证边界：Cookie 明文只在适配器内短暂流转，只用于平台请求与写回数据库；
// 任何日志、错误信息、返回值都不包含凭证值。账号归属校验不在本适配器内（端口签名没有用户标识），
// 由传输层按当前登录用户拦截越权账号。
type ResaleMarketSearcher struct {
	// store 提供账号凭证读取与写回；凭证不出适配器。
	store *db.Store
	// clientProvider 返回当前可用的平台客户端。
	// 生产装配必须传入平台客户端工厂，禁止注入自带 HTTP 客户端绕开账号级节流。
	clientProvider func() MTOPClient
}

// resaleMarketCredentialSnapshot 是本次平台请求使用的凭证快照与请求上下文。
type resaleMarketCredentialSnapshot struct {
	// initial 是请求前读取的凭证视图，只用于平台调用结束后的指纹复核。
	initial db.CookiePlatformRuntimeData
	// requestContext 携带完整 Cookie Jar 或平面 Cookie 会话，只服务本次请求。
	requestContext context.Context
	// session 吸收平台响应 Set-Cookie 后的会话状态，变化部分由适配器写回。
	session *mtop.CookieSession
}

// NewResaleMarketSearcher 创建行情搜索平台适配器。
// store 与 clientProvider 缺失时仍会构造成功，由各方法在入口处拒绝，避免半构造对象被误用。
func NewResaleMarketSearcher(store *db.Store, clientProvider func() MTOPClient) *ResaleMarketSearcher {
	return &ResaleMarketSearcher{store: store, clientProvider: clientProvider}
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库或平台。
func (r *ResaleMarketSearcher) validate() error {
	if r == nil || r.store == nil || r.store.Cookies == nil || r.clientProvider == nil {
		return errors.New("行情搜索适配器未初始化")
	}
	return nil
}

// SearchMarketItems 用账号凭证执行一次全站行情搜索，返回应用层单页结果。
//
// accountID 是账号标识而不是凭证；keyword 与 page 原样交给平台客户端，
// 关键词长度与页码归一化由协议层负责，适配器不重复校验以免两处规则漂移。
// 参数无效、账号不存在或凭证不可用时返回错误且不发出任何平台请求。
// 平台错误原样返回（风控、会话失效、令牌耗尽），调用方不得据此自动重试。
func (r *ResaleMarketSearcher) SearchMarketItems(ctx context.Context, accountID, keyword string, page int) (resaleapp.MarketSearchPage, error) {
	// validateErr 保存装配校验的失败原因。
	if validateErr := r.validate(); validateErr != nil {
		return resaleapp.MarketSearchPage{}, validateErr
	}
	// normalizedAccountID 是去除首尾空白后的账号标识。
	normalizedAccountID := strings.TrimSpace(accountID)
	if normalizedAccountID == "" {
		return resaleapp.MarketSearchPage{}, errors.New("行情搜索账号标识不能为空")
	}
	// client 是当前注入的平台客户端实例。
	client := r.clientProvider()
	if client == nil {
		return resaleapp.MarketSearchPage{}, errors.New("行情搜索平台客户端未装配")
	}
	// searcher、supported 表示该客户端是否具备全站行情搜索能力。
	// 能力断言放在读取凭证之前：平台不支持时不得解密任何账号 Cookie。
	searcher, supported := client.(mtop.MarketSearcher)
	if !supported {
		return resaleapp.MarketSearchPage{}, errResaleMarketSearchUnsupported
	}
	// snapshot、beginErr 保存本次请求的凭证快照与会话；读取失败时不得发起平台请求。
	snapshot, beginErr := r.begin(ctx, normalizedAccountID)
	if beginErr != nil {
		return resaleapp.MarketSearchPage{}, beginErr
	}
	// pacedContext 把本次请求标记为后台批量节流：同账号后续 MTOP 请求至少间隔 5 秒，
	// 防止使用者在界面上连点搜索把一次手动操作放大成高频访问。
	pacedContext := mtop.WithBackgroundPacing(snapshot.requestContext)
	// result、searchErr 保存唯一一次平台调用的结果与错误；本方法不因任何错误再调用第二次。
	result, searchErr := searcher.SearchMarketItems(pacedContext, snapshot.initial.Value, keyword, page)
	// updatedCookies 是平台客户端可能单独返回的扁平 Cookie，只用于持久化，禁止写入日志、错误或返回值。
	updatedCookies := ""
	if result != nil {
		updatedCookies = result.UpdatedCookies
	}
	// persistErr 保存凭证写回结果；写回失败必须与平台错误一并返回，不能静默丢弃凭证轮换。
	persistErr := r.persist(ctx, snapshot.initial, snapshot.session, updatedCookies)
	if persistErr != nil {
		if searchErr != nil {
			return resaleapp.MarketSearchPage{}, errors.Join(searchErr, persistErr)
		}
		return resaleapp.MarketSearchPage{}, persistErr
	}
	if searchErr != nil {
		return resaleapp.MarketSearchPage{}, searchErr
	}
	if result == nil {
		return resaleapp.MarketSearchPage{}, errors.New("行情搜索接口未返回结果")
	}
	return resaleMarketSearchPage(*result), nil
}

// begin 在账号凭证锁内读取平台凭证视图并创建本次请求的 Cookie 会话。
// 锁内只做数据库读取与上下文构造，平台 I/O 开始前必须已经释放锁。
func (r *ResaleMarketSearcher) begin(ctx context.Context, accountID string) (resaleMarketCredentialSnapshot, error) {
	// unlock 保护凭证快照读取；平台请求在锁外执行。
	unlock := r.store.LockAccountCredentials(accountID)
	// latest、loadErr 保存平台凭证视图及读取错误。
	latest, loadErr := r.store.Cookies.GetCookiePlatformRuntimeData(ctx, accountID)
	if loadErr != nil {
		unlock()
		if errors.Is(loadErr, db.ErrNotFound) {
			return resaleMarketCredentialSnapshot{}, errors.New("行情搜索账号不存在")
		}
		return resaleMarketCredentialSnapshot{}, fmt.Errorf("读取行情搜索账号凭证失败: %w", loadErr)
	}
	if !hasStoredCredential(latest) {
		unlock()
		return resaleMarketCredentialSnapshot{}, errors.New("账号凭证不可用")
	}
	// requestContext、session 保存本次请求的 Cookie 会话上下文与会话对象。
	requestContext, session := withCookieSnapshot(ctx, latest)
	// 平台调用不得持锁进行，这里立即释放账号凭证锁。
	unlock()
	return resaleMarketCredentialSnapshot{initial: latest, requestContext: requestContext, session: session}, nil
}

// persist 在平台调用结束后重新加锁复核凭证指纹，只提交基于同一快照产生的 Cookie 变化。
// initial 是请求前的凭证视图；session 是本次请求的 Cookie 会话；
// updatedCookies 是平台客户端可能单独返回的扁平 Cookie，仅在没有权威会话时兜底使用。
// 指纹变化表示并发流程已写入更新凭证，本次旧响应不得覆盖新状态。
func (r *ResaleMarketSearcher) persist(ctx context.Context, initial db.CookiePlatformRuntimeData, session *mtop.CookieSession, updatedCookies string) error {
	// unlock 保护最新凭证复核和条件写回；锁内只做数据库读写，不执行平台 I/O。
	unlock := r.store.LockAccountCredentials(initial.ID)
	defer unlock()
	// latest、loadErr 保存平台调用结束后的当前凭证视图。
	latest, loadErr := r.store.Cookies.GetCookiePlatformRuntimeData(ctx, initial.ID)
	if loadErr != nil {
		return fmt.Errorf("复核行情搜索账号凭证失败: %w", loadErr)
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
				return fmt.Errorf("保存行情搜索响应 Cookie: %w", writeErr)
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
			return fmt.Errorf("保存行情搜索响应 Cookie: %w", writeErr)
		}
	}
	return nil
}

// resaleMarketSearchPage 把平台单页搜索结果转换为应用模型。
// 归属用户、关键词与采样时间一律留零值，由应用层按发起者身份统一补全，平台结果不得自带归属。
// 金额单位在两层都是分，转换过程不做任何算术；平台运费原文在应用模型中没有对应字段，直接丢弃。
func resaleMarketSearchPage(page mtop.MarketSearchPage) resaleapp.MarketSearchPage {
	// samples 预分配本页容量，只保存选品需要的非敏感字段。
	samples := make([]resaleapp.MarketSample, 0, len(page.Items))
	// item 是当前待转换的平台行情条目。
	for _, item := range page.Items {
		samples = append(samples, resaleapp.MarketSample{
			Category: item.Category, ItemID: item.ItemID, Title: item.Title,
			PriceCents: item.PriceCents, ShippingCents: item.ShippingCents, FreeShipping: item.FreeShipping,
			WantCount: item.WantCount, SoldCount: item.SoldCount, ConditionText: item.ConditionText,
			SellerID: item.SellerID, DetailURL: item.DetailURL, ImageURL: item.ImageURL,
		})
	}
	return resaleapp.MarketSearchPage{
		Samples: samples, Page: page.Page, HasMore: page.HasMore,
		TotalCount: page.TotalCount, TotalCountProvided: page.TotalCountProvided,
	}
}

// 编译期确认适配器满足应用层端口。
var _ resaleapp.MarketSearcher = (*ResaleMarketSearcher)(nil)
