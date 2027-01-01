package orders

import (
	"context"
	"testing"
)

// firstPageTestRuntime 包装 refreshRuntimeFake 以实现 RefreshFirstPageRuntime 并记录联系人刷新调用。
type firstPageTestRuntime struct {
	*refreshRuntimeFake
	// firstPageCalls 统计单页恢复抓取调用次数。
	firstPageCalls int
	// firstPageResult 保存脚本化返回的单页结果。
	firstPageResult RefreshSoldFetchResult
	// firstPageErr 保存脚本化返回的单页错误。
	firstPageErr error
	// chatRefreshCalls 统计联系人缓存刷新调用次数（单页恢复必须为 0）。
	chatRefreshCalls int
}

// FetchSoldOrdersFirstPage 记录调用次数并返回预设结果。
func (r *firstPageTestRuntime) FetchSoldOrdersFirstPage(context.Context, *PlatformRuntimeData) (RefreshSoldFetchResult, error) {
	r.firstPageCalls++
	return r.firstPageResult, r.firstPageErr
}

// RefreshChatConversations 记录联系人缓存刷新次数。
func (r *firstPageTestRuntime) RefreshChatConversations(context.Context, string) error {
	r.chatRefreshCalls++
	return nil
}

// TestRefreshRuntimeAccountFirstPageNeverSoftDeletesOrRefreshesChats 验证单页恢复不会软删除历史订单也不会刷新全量联系人。
func TestRefreshRuntimeAccountFirstPageNeverSoftDeletesOrRefreshesChats(t *testing.T) {
	// repo 使用 pagedRepository 观察 SoftDeleteMissingOrders 调用次数。
	repo := &pagedRepository{
		refreshRepositoryFake: &refreshRepositoryFake{
			ownerID: 7,
			detail: &PlatformRuntimeData{
				UserID: 7,
				Value:  "unb=101",
			},
			orders: make(map[string]*Order),
		},
	}
	// rt 实现单页恢复接口并返回 PartialSnapshot=true。
	rt := &firstPageTestRuntime{
		refreshRuntimeFake: &refreshRuntimeFake{soldAvailable: true},
		firstPageResult: RefreshSoldFetchResult{
			SellerID:        "101",
			PartialSnapshot: true,
			Orders: []RefreshSoldOrder{
				{OrderID: "order-new-1", ItemID: "item-1", BuyerID: "buyer-1", OrderStatus: "pending_ship"},
			},
		},
	}
	// svc 构造待测订单刷新服务。
	svc := NewRefreshService(repo, rt, 10)
	// result、err 保存单页增量恢复结果。
	result, err := svc.RefreshRuntimeAccountFirstPage(context.Background(), "acc-1")
	if err != nil {
		t.Fatalf("单页恢复失败: %v", err)
	}
	if rt.firstPageCalls != 1 {
		t.Fatalf("期望调用 1 次 FetchSoldOrdersFirstPage，实际 %d 次", rt.firstPageCalls)
	}
	if repo.deleteCalls != 0 {
		t.Fatalf("单页恢复严禁调用 SoftDeleteMissingOrders，实际调用 %d 次", repo.deleteCalls)
	}
	if rt.chatRefreshCalls != 0 {
		t.Fatalf("单页恢复严禁触发 RefreshChatConversations，实际调用 %d 次", rt.chatRefreshCalls)
	}
	if result.Summary.Discovered != 1 {
		t.Fatalf("期望新增 1 条订单，实际 %d", result.Summary.Discovered)
	}
}

// TestRefreshRuntimeAccountFirstPageRejectsUnsupportedRuntime 验证运行时未实现单页接口时返回错误而非回退全量分页。
func TestRefreshRuntimeAccountFirstPageRejectsUnsupportedRuntime(t *testing.T) {
	// repo 保存基础仓储桩。
	repo := &refreshRepositoryFake{ownerID: 7}
	// rt 未实现 RefreshFirstPageRuntime。
	rt := &refreshRuntimeFake{soldAvailable: true}
	// svc 构造刷新服务。
	svc := NewRefreshService(repo, rt, 10)
	// err 验证单页刷新遇到风控/失败错误时必须原样返回。
	if _, err := svc.RefreshRuntimeAccountFirstPage(context.Background(), "acc-1"); err == nil {
		t.Fatal("不支持单页恢复的运行时必须返回错误")
	}
}
