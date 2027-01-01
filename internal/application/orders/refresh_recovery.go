package orders

import (
	"context"
	"errors"
	"strings"
)

// RefreshFirstPageRuntime 是供断线重连恢复使用的可选单页订单抓取接口。
// 实现方必须强制只请求第 1 页并标记 PartialSnapshot=true，遇风控或会话失效立即中止。
type RefreshFirstPageRuntime interface {
	// FetchSoldOrdersFirstPage 拉取指定账号最新一页已售订单（通常 pageSize=30）。
	FetchSoldOrdersFirstPage(ctx context.Context, detail *PlatformRuntimeData) (RefreshSoldFetchResult, error)
}

// RefreshRuntimeAccountFirstPage 对指定账号执行单页增量订单同步（仅第 1 页）。
// 该入口用于断线重连/休眠唤醒恢复：
// - 只复用单页 upsert 与 Cookie 持久化；
// - 预设 chatsRefreshed=true，避免触发全量联系人刷新；
// - 绝不调用 SoftDeleteMissingOrders，避免局部快照误删历史订单。
func (s *RefreshService) RefreshRuntimeAccountFirstPage(ctx context.Context, cookieID string) (RefreshResult, error) {
	if s == nil || s.repository == nil || s.runtime == nil {
		return RefreshResult{}, errors.New("订单刷新依赖未初始化")
	}
	// firstPageRuntime、supported 确认运行时支持单页增量发现，不支持时绝不回退全量分页。
	firstPageRuntime, supported := s.runtime.(RefreshFirstPageRuntime)
	if !supported {
		return RefreshResult{}, errors.New("订单运行时不支持单页增量恢复同步")
	}
	// normalizedCookieID 去除账号标识首尾空白。
	normalizedCookieID := strings.TrimSpace(cookieID)
	if normalizedCookieID == "" {
		return RefreshResult{}, errors.New("账号标识不能为空")
	}
	// ownerID、ownerErr 通过非敏感归属查询取得所属用户标识。
	ownerID, ownerErr := s.repository.GetOwnerID(ctx, normalizedCookieID)
	if ownerErr != nil {
		return RefreshResult{}, ownerErr
	}
	if ctx.Err() != nil {
		return RefreshResult{}, ctx.Err()
	}
	// generation 登记本次发现代次并在结束时清理。
	generation := s.beginDiscovery(ctx, normalizedCookieID)
	defer s.finishDiscovery(normalizedCookieID, generation)
	// unlock 释放账号凭证锁。
	unlock := s.repository.LockCredentials(normalizedCookieID)
	if ctx.Err() != nil {
		unlock()
		return RefreshResult{}, ctx.Err()
	}
	// latest、loadErr 读取当前凭证视图。
	latest, loadErr := s.repository.LoadCookiePlatformDetail(ctx, normalizedCookieID)
	if loadErr != nil || latest == nil || latest.UserID != ownerID || !s.runtime.CredentialAvailable(latest) {
		unlock()
		if loadErr == nil {
			loadErr = errors.New("账号凭证已变化")
		}
		return RefreshResult{}, loadErr
	}
	unlock()

	// fetchResult、fetchErr 在凭证锁外只拉取第 1 页已售订单。
	fetchResult, fetchErr := firstPageRuntime.FetchSoldOrdersFirstPage(ctx, latest)
	// state 预设 chatsRefreshed=true 以禁止 commitSoldPage 触发全量会话刷新。
	state := &soldDiscoveryState{
		baseline:       latest,
		chatsRefreshed: true,
		result:         refreshDiscoveryResult{NewOrderIDs: make(map[string]struct{})},
		activeIDs:      make(map[string]struct{}),
	}
	if fetchErr == nil {
		// page 仅承载第 1 页订单、身份和 Cookie 更新。
		page := RefreshSoldPage{
			SellerID:     fetchResult.SellerID,
			Orders:       fetchResult.Orders,
			CookieUpdate: fetchResult.CookieUpdate,
		}
		// commitErr 保存单页提交错误。
		commitErr := s.commitSoldPage(ctx, ownerID, normalizedCookieID, generation, state, page)
		if commitErr != nil {
			fetchErr = commitErr
		} else {
			s.notifyRunningCookie(ctx, normalizedCookieID, state, fetchResult.CookieUpdate)
		}
	}

	// persistUnlock 在锁内复核凭证状态并落盘最后观察到的 Cookie 更新。
	persistUnlock := s.repository.LockCredentials(normalizedCookieID)
	if ctx.Err() != nil {
		persistUnlock()
		return buildFirstPageResult(state), ctx.Err()
	}
	if !s.discoveryCurrent(normalizedCookieID, generation) {
		persistUnlock()
		return buildFirstPageResult(state), errors.New("该账号已有更新的订单同步，本次单页结果未写入")
	}
	// latestAfter、reloadErr 复核凭证未发生外部变更。
	latestAfter, reloadErr := s.repository.LoadCookiePlatformDetail(ctx, normalizedCookieID)
	if !state.credentialUnchanged(latestAfter, ownerID, reloadErr) {
		persistUnlock()
		return buildFirstPageResult(state), ErrRefreshCredentialChanged
	}
	// persistErr 保存响应 Cookie 会话持久化错误。
	if persistErr := s.persistDiscoveryCookie(ctx, normalizedCookieID, state, fetchResult.CookieUpdate); persistErr != nil {
		fetchErr = errors.Join(fetchErr, persistErr)
	}
	persistUnlock()

	if fetchErr != nil {
		if s.runtime.IsSessionExpired(fetchErr) {
			s.runtime.RecoverExpiredSession(ctx, normalizedCookieID, fetchErr)
		}
		return buildFirstPageResult(state), fetchErr
	}
	s.notifyRunningCookie(ctx, normalizedCookieID, state, fetchResult.CookieUpdate)
	return buildFirstPageResult(state), state.blockedErr
}

// buildFirstPageResult 将单页增量发现状态转换为标准 RefreshResult 摘要。
func buildFirstPageResult(state *soldDiscoveryState) RefreshResult {
	if state == nil {
		return RefreshResult{}
	}
	return RefreshResult{
		Message: "单页增量订单同步完成",
		Summary: RefreshSummary{
			Discovered:  state.discovered,
			ListUpdated: state.updated,
		},
		Results: state.result.Results,
	}
}
