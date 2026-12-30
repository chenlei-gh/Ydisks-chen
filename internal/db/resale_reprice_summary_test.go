package db

import (
	"context"
	"testing"
)

// b13SeedDraft 写入一条上架草稿并返回其主键，供生效价汇总用例精确控制售价与归属。
// userID、priceCents 与 createdAtUnix 由调用方指定，其余字段使用固定占位值。
func b13SeedDraft(t *testing.T, store *Store, userID, priceCents, createdAtUnix int64) int64 {
	t.Helper()
	// ctx 是本辅助函数使用的非取消上下文。
	ctx := context.Background()
	// purchaseID 是草稿关联的采购单主键；草稿表对该列有外键，必须先有采购单。
	purchaseID, purchaseErr := store.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单失败: %v", purchaseErr)
	}
	// draft 是本条草稿的写入内容；售价由调用方指定，用于与改价结果对照。
	draft := sampleResaleDraft(userID, purchaseID, createdAtUnix)
	draft.PriceCents = priceCents
	// id、createErr 保存新建草稿主键与写入错误。
	id, createErr := store.ResaleDrafts.Create(ctx, draft)
	if createErr != nil {
		t.Fatalf("写入草稿失败: %v", createErr)
	}
	return id
}

// b13SeedRepriceEvent 写入一条改价审计事件；draftID 为 0 表示没有关联草稿。
func b13SeedRepriceEvent(t *testing.T, store *Store, userID, draftID, createdAtUnix int64, status string) {
	t.Helper()
	// ctx 是本辅助函数使用的非取消上下文。
	ctx := context.Background()
	// event 是本条审计事件的写入内容；草稿关联与状态决定它是否进入结果集合。
	event := sampleResaleRepriceEvent(userID, "acc1", createdAtUnix, status, status != "skipped")
	event.DraftID = draftID
	// _, appendErr 保存追加审计事件的结果与错误。
	if _, appendErr := store.ResaleReprice.Append(ctx, event); appendErr != nil {
		t.Fatalf("追加改价审计事件失败: %v", appendErr)
	}
}

// TestB13ListDraftPriceBaselinesIsolatesUsers 验证草稿生效价按用户隔离且返回非 nil 切片。
func TestB13ListDraftPriceBaselinesIsolatesUsers(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// userID 是草稿售价查询的归属用户主键。
	userID := seedResaleUser(t, store, "b13-baseline-owner")
	// otherID 是无关用户主键，其草稿售价必须对归属用户不可见。
	otherID := seedResaleUser(t, store, "b13-baseline-other")

	// empty、emptyErr 保存没有任何草稿时的结果；必须是非 nil 空切片。
	empty, emptyErr := store.ResaleReprice.ListDraftPriceBaselines(ctx, userID)
	if emptyErr != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("空结果必须是非 nil 空切片: baselines=%#v err=%v", empty, emptyErr)
	}

	// ownDraftID 是归属用户的一条草稿，售价 18000 分。
	ownDraftID := b13SeedDraft(t, store, userID, 18000, 1700000100)
	// 下面这条是另一用户的草稿（售价 9900 分），必须对归属用户不可见。
	b13SeedDraft(t, store, otherID, 9900, 1700000100)

	// baselines、baselinesErr 保存归属用户的草稿售价。
	baselines, baselinesErr := store.ResaleReprice.ListDraftPriceBaselines(ctx, userID)
	if baselinesErr != nil {
		t.Fatalf("读取草稿生效价失败: %v", baselinesErr)
	}
	if len(baselines) != 1 || baselines[0].DraftID != ownDraftID || baselines[0].PriceCents != 18000 {
		t.Fatalf("应只返回归属用户的草稿售价: %+v", baselines)
	}
}

// TestB13ListRecentDraftRepriceOutcomesFiltersAndOrders 验证只纳入 applied 与 uncertain，
// 排除 rejected / skipped 与 draft_id=0，并按事件时间倒序、同秒主键倒序返回。
func TestB13ListRecentDraftRepriceOutcomesFiltersAndOrders(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// userID 是改价事件查询的归属用户主键。
	userID := seedResaleUser(t, store, "b13-outcome-owner")
	// otherID 是无关用户主键，其事件必须对归属用户不可见。
	otherID := seedResaleUser(t, store, "b13-outcome-other")

	// empty、emptyErr 保存没有任何事件时的结果；必须是非 nil 空切片。
	empty, emptyErr := store.ResaleReprice.ListRecentDraftRepriceOutcomes(ctx, userID, 0)
	if emptyErr != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("空结果必须是非 nil 空切片: outcomes=%#v err=%v", empty, emptyErr)
	}

	// draftID 是本用例使用的草稿主键。
	draftID := b13SeedDraft(t, store, userID, 18000, 1700000100)
	// applied 是最早生效的改价；uncertain 与它同秒，靠主键倒序排在后面。
	b13SeedRepriceEvent(t, store, userID, draftID, 1700001000, "applied")
	b13SeedRepriceEvent(t, store, userID, draftID, 1700001000, "uncertain")
	// newest 是时间最晚的生效改价，必须排在最前。
	b13SeedRepriceEvent(t, store, userID, draftID, 1700002000, "applied")
	// rejected、skipped 没有改变任何草稿售价，必须排除。
	b13SeedRepriceEvent(t, store, userID, draftID, 1700003000, "rejected")
	b13SeedRepriceEvent(t, store, userID, draftID, 1700003000, "skipped")
	// noDraft 没有关联草稿，无法与任何草稿售价对照，必须排除。
	b13SeedRepriceEvent(t, store, userID, 0, 1700004000, "applied")
	// foreign 是另一用户的生效改价，不得混入。
	b13SeedRepriceEvent(t, store, otherID, draftID, 1700005000, "applied")

	// outcomes、outcomesErr 保存归属用户的改价结果。
	outcomes, outcomesErr := store.ResaleReprice.ListRecentDraftRepriceOutcomes(ctx, userID, 0)
	if outcomesErr != nil {
		t.Fatalf("读取改价结果失败: %v", outcomesErr)
	}
	if len(outcomes) != 3 {
		t.Fatalf("应只返回三条真正作用于草稿的改价结果，实际=%d 内容=%+v", len(outcomes), outcomes)
	}
	// 首条必须是最晚事件；同秒的两条按主键倒序，uncertain 写在 applied 之后。
	if outcomes[0].Status != "applied" || outcomes[1].Status != "uncertain" || outcomes[2].Status != "applied" {
		t.Fatalf("排序应按事件时间倒序、同秒主键倒序: %+v", outcomes)
	}
	// outcome 是当前校验的改价结果；全部必须关联本用例草稿。
	for _, outcome := range outcomes {
		if outcome.DraftID != draftID {
			t.Fatalf("结果必须关联本用例草稿: %+v", outcome)
		}
		if outcome.AfterPriceCents != 16200 {
			t.Fatalf("目标价应原样读回: %+v", outcome)
		}
	}

	// limited、limitedErr 保存 limit=1 的结果。
	limited, limitedErr := store.ResaleReprice.ListRecentDraftRepriceOutcomes(ctx, userID, 1)
	if limitedErr != nil || len(limited) != 1 || limited[0].Status != "applied" {
		t.Fatalf("limit=1 应只返回最晚一条: outcomes=%+v err=%v", limited, limitedErr)
	}
	// capped、cappedErr 保存超过硬上限的结果；必须截断而不报错。
	capped, cappedErr := store.ResaleReprice.ListRecentDraftRepriceOutcomes(ctx, userID, 100000)
	if cappedErr != nil || len(capped) != 3 {
		t.Fatalf("超出硬上限应截断而不报错: outcomes=%+v err=%v", capped, cappedErr)
	}
}
