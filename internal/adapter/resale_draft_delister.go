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

// errResaleDraftDelistUnsupported 表示当前注入的平台客户端不具备单件下架能力。
// 平台客户端接口本身不含该能力，因此按需类型断言；断言失败必须给出明确错误而不是静默成功，
// 否则使用者会以为商品已下架，实际商品仍在架上继续占压货。
var errResaleDraftDelistUnsupported = errors.New("当前平台客户端不支持单件商品下架")

// ResaleDraftDelister 把应用层草稿下架端口适配到账号凭证与平台单件下架。
//
// 频率约束（不可放宽）：一次 DelistDraft 调用最多对应一次平台请求，适配器内不循环、不并发、不批量。
// 下架是使用者显式二次确认后的单件动作，因此不标记后台批量节流：
// 一次用户操作只发一次请求，额外放慢它不会降低风控风险，只会让使用者多等。
//
// 凭证边界：Cookie 明文只在适配器内短暂流转，只用于平台请求与写回数据库；
// 任何日志、错误信息、返回值都不包含凭证值。账号归属校验不在本适配器内（端口签名没有用户标识），
// 由传输层按当前登录用户拦截越权账号。
//
// 错误翻译边界：本适配器是唯一知道平台下架错误分类的地方，应用层只识别自己的哨兵。
// 分类顺序不可调整：零请求与平台明确拒绝必须先于不确定判定，
// 因为零请求错误的错误链里可能同时带着令牌过期分类，先判不确定会把缺令牌账号永久锁死。
type ResaleDraftDelister struct {
	// store 提供账号凭证读取与写回；凭证不出适配器。
	store *db.Store
	// clientProvider 返回当前可用的平台客户端。
	// 生产装配必须传入平台客户端工厂，禁止注入自带 HTTP 客户端绕开账号级节流。
	clientProvider func() MTOPClient
}

// resaleDraftDelistCredentialSnapshot 是本次平台请求使用的凭证快照与请求上下文。
type resaleDraftDelistCredentialSnapshot struct {
	// initial 是请求前读取的凭证视图，只用于平台调用结束后的指纹复核。
	initial db.CookiePlatformRuntimeData
	// requestContext 携带完整 Cookie Jar 或平面 Cookie 会话，只服务本次请求。
	requestContext context.Context
	// session 吸收平台响应 Set-Cookie 后的会话状态，变化部分由适配器写回。
	session *mtop.CookieSession
}

// NewResaleDraftDelister 创建草稿下架平台适配器。
// store 与 clientProvider 缺失时仍会构造成功，由各方法在入口处拒绝，避免半构造对象被误用。
func NewResaleDraftDelister(store *db.Store, clientProvider func() MTOPClient) *ResaleDraftDelister {
	return &ResaleDraftDelister{store: store, clientProvider: clientProvider}
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库或平台。
func (r *ResaleDraftDelister) validate() error {
	if r == nil || r.store == nil || r.store.Cookies == nil || r.clientProvider == nil {
		return errors.New("上架草稿下架适配器未初始化")
	}
	return nil
}

// DelistDraft 用账号凭证对一件已上架商品执行一次受控下架。
//
// 账号标识或商品标识为空时直接返回普通错误且不发出任何平台请求：这两种都是本地输入问题，
// 平台什么都没收到，因此不得包装不确定哨兵，使用者修正后必须还能再次点击。
// 平台下架本身是幂等的，因此本方法不走操作账本，也不在失败后自行重放。
func (r *ResaleDraftDelister) DelistDraft(ctx context.Context, input resaleapp.DraftDelistInput) error {
	// validateErr 保存装配校验的失败原因。
	if validateErr := r.validate(); validateErr != nil {
		return validateErr
	}
	// normalizedCookieID 是去除首尾空白后的账号标识。
	normalizedCookieID := strings.TrimSpace(input.CookieID)
	if normalizedCookieID == "" {
		return errors.New("上架草稿下架缺少账号标识")
	}
	if strings.TrimSpace(input.ItemID) == "" {
		return errors.New("上架草稿下架缺少平台商品标识")
	}
	// client 是当前注入的平台客户端实例。
	client := r.clientProvider()
	if client == nil {
		return errors.New("上架草稿下架平台客户端未装配")
	}
	// shelver、supported 表示该客户端是否具备单件下架能力。
	// 能力断言放在读取凭证之前：平台不支持时不得解密任何账号 Cookie。
	shelver, supported := client.(mtop.ItemDownShelfer)
	if !supported {
		return errResaleDraftDelistUnsupported
	}
	// snapshot、beginErr 保存本次请求的凭证快照与会话；读取失败时不得发起平台请求。
	snapshot, beginErr := r.begin(ctx, normalizedCookieID)
	if beginErr != nil {
		return beginErr
	}
	// result、delistErr 保存唯一一次平台调用的结果与错误；本方法不因任何错误再调用第二次。
	result, delistErr := shelver.DownShelfItem(snapshot.requestContext, snapshot.initial.Value, input.ItemID)
	// updatedCookies 是平台客户端可能单独返回的扁平 Cookie，只用于持久化，禁止写入日志、错误或返回值。
	updatedCookies := ""
	if result != nil {
		updatedCookies = result.UpdatedCookies
	}
	// persistErr 保存凭证写回结果；写回失败必须与平台错误一并返回，不能静默丢弃凭证轮换。
	// 写回失败只通过 errors.Join 附加，不得翻转下架错误的分类：
	// 平台是否已执行下架由平台调用结果唯一决定，本地写库结果不能改变这个事实。
	persistErr := r.persist(ctx, snapshot.initial, snapshot.session, updatedCookies)
	if delistErr != nil {
		// mapped 是把平台错误翻译成应用层语义后的错误；它决定草稿是否进入不确定状态，必须先于写回错误返回。
		mapped := mapResaleDraftDelistError(delistErr)
		if persistErr != nil {
			return errors.Join(mapped, persistErr)
		}
		return mapped
	}
	// 平台已确认下架成功：凭证没写回不构成下架失败，把它降级成失败会让使用者
	// 误以为商品还在架上并再次点击；凭证问题由账号侧恢复链路处理。
	return nil
}

// mapResaleDraftDelistError 把平台下架错误翻译成应用层语义。
//
// 判定顺序不可调整：
//  1. 可证明平台未收到任何请求 → 普通错误，草稿保持已上架，允许再次点击；
//  2. 平台明确拒绝（商品仍在售）→ 普通错误，草稿保持已上架，允许再次点击；
//  3. 其余全部（风控、会话失效、平台系统错误、响应无法解析、HTTP 状态异常、传输失败、
//     签名令牌重试耗尽）→ 包装不确定哨兵，应用层据此永久禁止自动重放。
//
// 第 1 条必须先于第 3 条：零请求错误的错误链里同时带着令牌过期分类，
// 先判不确定会让缺少签名令牌的账号被永久锁死，而平台侧其实什么都没发生。
// 平台错误文本不回显给使用者：其中可能含平台内部返回码与响应片段，由传输层改用固定文案。
func mapResaleDraftDelistError(err error) error {
	if errors.Is(err, mtop.ErrItemDownShelfNotSent) {
		return err
	}
	if errors.Is(err, mtop.ErrItemDownShelfRejected) {
		return err
	}
	return errors.Join(resaleapp.ErrDraftDelistUncertain, err)
}

// begin 在账号凭证锁内读取平台凭证视图并创建本次请求的 Cookie 会话。
// 锁内只做数据库读取与上下文构造，平台 I/O 开始前必须已经释放锁。
func (r *ResaleDraftDelister) begin(ctx context.Context, accountID string) (resaleDraftDelistCredentialSnapshot, error) {
	// unlock 保护凭证快照读取；平台请求在锁外执行。
	unlock := r.store.LockAccountCredentials(accountID)
	// latest、loadErr 保存平台凭证视图及读取错误。
	latest, loadErr := r.store.Cookies.GetCookiePlatformRuntimeData(ctx, accountID)
	if loadErr != nil {
		unlock()
		if errors.Is(loadErr, db.ErrNotFound) {
			return resaleDraftDelistCredentialSnapshot{}, errors.New("上架草稿下架账号不存在")
		}
		return resaleDraftDelistCredentialSnapshot{}, fmt.Errorf("读取上架草稿下架账号凭证失败: %w", loadErr)
	}
	if !hasStoredCredential(latest) {
		unlock()
		return resaleDraftDelistCredentialSnapshot{}, errors.New("账号凭证不可用")
	}
	// requestContext、session 保存本次请求的 Cookie 会话上下文与会话对象。
	requestContext, session := withCookieSnapshot(ctx, latest)
	// 平台调用不得持锁进行，这里立即释放账号凭证锁。
	unlock()
	return resaleDraftDelistCredentialSnapshot{initial: latest, requestContext: requestContext, session: session}, nil
}

// persist 在平台调用结束后重新加锁复核凭证指纹，只提交基于同一快照产生的 Cookie 变化。
// initial 是请求前的凭证视图；session 是本次请求的 Cookie 会话；
// updatedCookies 是平台客户端可能单独返回的扁平 Cookie，仅在没有权威会话时兜底使用。
// 指纹变化表示并发流程已写入更新凭证，本次旧响应不得覆盖新状态。
func (r *ResaleDraftDelister) persist(ctx context.Context, initial db.CookiePlatformRuntimeData, session *mtop.CookieSession, updatedCookies string) error {
	// unlock 保护最新凭证复核和条件写回；锁内只做数据库读写，不执行平台 I/O。
	unlock := r.store.LockAccountCredentials(initial.ID)
	defer unlock()
	// latest、loadErr 保存平台调用结束后的当前凭证视图。
	latest, loadErr := r.store.Cookies.GetCookiePlatformRuntimeData(ctx, initial.ID)
	if loadErr != nil {
		return fmt.Errorf("复核上架草稿下架账号凭证失败: %w", loadErr)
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
				return fmt.Errorf("保存上架草稿下架响应 Cookie: %w", writeErr)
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
			return fmt.Errorf("保存上架草稿下架响应 Cookie: %w", writeErr)
		}
	}
	return nil
}

// 编译期确认适配器满足应用层端口。
var _ resaleapp.DraftDelister = (*ResaleDraftDelister)(nil)
