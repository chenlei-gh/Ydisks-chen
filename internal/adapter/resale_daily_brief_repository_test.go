package adapter

import (
	"context"
	"testing"
	"time"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// createBriefPurchase 落库一条采购单并返回主键；造数全部走既有仓储导出方法，不裸写 SQL。
func createBriefPurchase(t *testing.T, store *db.Store, purchase db.ResalePurchase) int64 {
	t.Helper()
	// id、createErr 是新采购单主键与写入失败原因。
	id, createErr := store.ResalePurchases.Create(context.Background(), purchase)
	if createErr != nil {
		t.Fatalf("创建采购单失败: %v", createErr)
	}
	return id
}

// createBriefSale 落库一条销售单并返回主键。
func createBriefSale(t *testing.T, store *db.Store, sale db.ResaleSale) int64 {
	t.Helper()
	// id、createErr 是新销售单主键与写入失败原因。
	id, createErr := store.ResaleSales.Create(context.Background(), sale)
	if createErr != nil {
		t.Fatalf("创建销售单失败: %v", createErr)
	}
	return id
}

// createBriefReturn 落库一条退货对账记录并返回主键。
func createBriefReturn(t *testing.T, store *db.Store, record db.ResaleReturn) int64 {
	t.Helper()
	// id、createErr 是新退货记录主键与写入失败原因。
	id, createErr := store.ResaleReturns.Create(context.Background(), record)
	if createErr != nil {
		t.Fatalf("创建退货记录失败: %v", createErr)
	}
	return id
}

// TestResaleBriefRepositorySettingsIsolationAndIdempotentSave 验证用户 A/B 设置互不影响、连续保存覆盖同一用户两键、
// 空时间兜底默认值、时间裁剪首尾空白。
func TestResaleBriefRepositorySettingsIsolationAndIdempotentSave(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userA 是设置隔离测试的第一个用户主键。
	userA := seedResaleAdapterUser(t, store, "brief-settings-a")
	// userB 是设置隔离测试的第二个用户主键，两用户设置互不影响。
	userB := seedResaleAdapterUser(t, store, "brief-settings-b")
	// repo 是待测简报仓储。
	repo := NewResaleBriefRepository(store)

	// saveAErr 保存给用户 A 写入开启与自定义时间的失败原因。
	if saveAErr := repo.SaveDailyBriefSettings(ctx, userA, resaleapp.DailyBriefSettings{Enabled: true, Time: "08:30"}); saveAErr != nil {
		t.Fatalf("保存用户 A 设置失败: %v", saveAErr)
	}
	// saveBErr 保存给用户 B 写入默认关闭设置的失败原因。
	if saveBErr := repo.SaveDailyBriefSettings(ctx, userB, resaleapp.DailyBriefSettings{Enabled: false, Time: "09:00"}); saveBErr != nil {
		t.Fatalf("保存用户 B 设置失败: %v", saveBErr)
	}
	// gotA、getAErr 保存用户 A 的设置与读取失败原因。
	gotA, getAErr := repo.GetDailyBriefSettings(ctx, userA)
	if getAErr != nil {
		t.Fatalf("读取用户 A 设置失败: %v", getAErr)
	}
	if !gotA.Enabled || gotA.Time != "08:30" {
		t.Fatalf("用户 A 设置不符: %+v", gotA)
	}
	// gotB、getBErr 保存用户 B 的设置与读取失败原因；必须不受用户 A 影响。
	gotB, getBErr := repo.GetDailyBriefSettings(ctx, userB)
	if getBErr != nil {
		t.Fatalf("读取用户 B 设置失败: %v", getBErr)
	}
	if gotB.Enabled || gotB.Time != "09:00" {
		t.Fatalf("用户 B 设置必须保持默认: %+v", gotB)
	}
	// overwriteErr 保存连续第二次覆盖用户 A 两键的失败原因。
	if overwriteErr := repo.SaveDailyBriefSettings(ctx, userA, resaleapp.DailyBriefSettings{Enabled: false, Time: "21:15"}); overwriteErr != nil {
		t.Fatalf("覆盖用户 A 设置失败: %v", overwriteErr)
	}
	// overwritten、overwrittenErr 保存覆盖后的用户 A 设置与读取失败原因；只有最新值生效。
	overwritten, overwrittenErr := repo.GetDailyBriefSettings(ctx, userA)
	if overwrittenErr != nil {
		t.Fatalf("读取覆盖后设置失败: %v", overwrittenErr)
	}
	if overwritten.Enabled || overwritten.Time != "21:15" {
		t.Fatalf("覆盖后必须只剩最新值: %+v", overwritten)
	}
	// emptyTimeErr 保存写入空时间的失败原因；空串兜底默认时间。
	if emptyTimeErr := repo.SaveDailyBriefSettings(ctx, userA, resaleapp.DailyBriefSettings{Enabled: true, Time: ""}); emptyTimeErr != nil {
		t.Fatalf("写入空时间失败: %v", emptyTimeErr)
	}
	// emptyTime、emptyTimeErr 保存空时间兜底后的设置与读取失败原因。
	emptyTime, emptyTimeErr := repo.GetDailyBriefSettings(ctx, userA)
	if emptyTimeErr != nil {
		t.Fatalf("读取空时间兜底设置失败: %v", emptyTimeErr)
	}
	if !emptyTime.Enabled || emptyTime.Time != resaleapp.DailyBriefDefaultTime {
		t.Fatalf("空时间必须兜底 09:00: %+v", emptyTime)
	}
	// trimErr 保存写入带空白时间的失败原因。
	if trimErr := repo.SaveDailyBriefSettings(ctx, userA, resaleapp.DailyBriefSettings{Enabled: true, Time: " 07:45 "}); trimErr != nil {
		t.Fatalf("写入带空白时间失败: %v", trimErr)
	}
	// trimmed、trimmedErr 保存裁剪后的设置与读取失败原因。
	trimmed, trimmedErr := repo.GetDailyBriefSettings(ctx, userA)
	if trimmedErr != nil {
		t.Fatalf("读取裁剪时间设置失败: %v", trimmedErr)
	}
	if trimmed.Time != "07:45" {
		t.Fatalf("时间必须裁剪首尾空白: %+v", trimmed)
	}
}

// TestResaleBriefRepositoryDirtySettingsFallback 验证开关只认字面 "true"、脏时间一律回退默认时间。
func TestResaleBriefRepositoryDirtySettingsFallback(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是待测用户主键。
	userID := seedResaleAdapterUser(t, store, "brief-dirty-settings")
	// repo 是待测简报仓储。
	repo := NewResaleBriefRepository(store)
	// settings 是直接写原始设置值的用户设置仓储，用于构造脏值。
	settings := store.UserSettings

	// enabledCases 枚举开关原始值与期望的布尔结果；只有精确 "true" 才开启。
	enabledCases := []struct {
		// raw 是写入的开关原始值。
		raw string
		// want 是期望的开启状态。
		want bool
	}{
		{raw: "true", want: true},
		{raw: "TRUE", want: false},
		{raw: "1", want: false},
		{raw: "false", want: false},
		{raw: "", want: false},
	}
	// ec 是当前待验证的开关取值。
	for _, ec := range enabledCases {
		// setErr 保存写入开关原始值的失败原因。
		if setErr := settings.SetForUser(ctx, userID, resaleapp.UserSettingDailyBriefEnabled, ec.raw); setErr != nil {
			t.Fatalf("写入开关 %q 失败: %v", ec.raw, setErr)
		}
		// got、getErr 保存读取的设置与失败原因。
		got, getErr := repo.GetDailyBriefSettings(ctx, userID)
		if getErr != nil {
			t.Fatalf("读取设置失败: %v", getErr)
		}
		if got.Enabled != ec.want {
			t.Fatalf("开关 %q 期望 %v，got %+v", ec.raw, ec.want, got)
		}
	}
	// timeCases 枚举时间原始值与期望的生效时间；只有完整匹配 HH:MM 正则才采用。
	timeCases := []struct {
		// raw 是写入的时间原始值。
		raw string
		// want 是期望的生效时间。
		want string
	}{
		{raw: "9:00", want: "09:00"},
		{raw: "25:00", want: "09:00"},
		{raw: "", want: "09:00"},
		{raw: "08:60", want: "09:00"},
		{raw: "08:30", want: "08:30"},
		{raw: "23:59", want: "23:59"},
	}
	// tc 是当前待验证的时间取值。
	for _, tc := range timeCases {
		// setErr 保存写入时间原始值的失败原因。
		if setErr := settings.SetForUser(ctx, userID, resaleapp.UserSettingDailyBriefTime, tc.raw); setErr != nil {
			t.Fatalf("写入时间 %q 失败: %v", tc.raw, setErr)
		}
		// got、getErr 保存读取的设置与失败原因。
		got, getErr := repo.GetDailyBriefSettings(ctx, userID)
		if getErr != nil {
			t.Fatalf("读取设置失败: %v", getErr)
		}
		if got.Time != tc.want {
			t.Fatalf("时间 %q 期望 %q，got %+v", tc.raw, tc.want, got)
		}
	}
}

// TestResaleBriefRepositoryInvalidIdentityAndUninitialized 验证非法身份与未装配仓储时入口拒绝。
func TestResaleBriefRepositoryInvalidIdentityAndUninitialized(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repo 是待测简报仓储。
	repo := NewResaleBriefRepository(store)
	// getErr 是非法身份读取设置的失败原因。
	_, getErr := repo.GetDailyBriefSettings(ctx, 0)
	if getErr == nil {
		t.Fatalf("非法身份读取设置必须被拒绝")
	}
	// saveErr 是非法身份保存设置的失败原因。
	saveErr := repo.SaveDailyBriefSettings(ctx, 0, resaleapp.DailyBriefSettings{Enabled: true, Time: "08:30"})
	if saveErr == nil {
		t.Fatalf("非法身份保存设置必须被拒绝")
	}
	// nilRepo 是未绑定数据库的仓储。
	nilRepo := NewResaleBriefRepository(nil)
	// nilGetErr 是未装配仓储读取设置的失败原因。
	_, nilGetErr := nilRepo.GetDailyBriefSettings(ctx, 1)
	if nilGetErr == nil {
		t.Fatalf("未装配仓储必须拒绝读取")
	}
	// nilReceiver 是空指针仓储。
	var nilReceiver *ResaleBriefRepository
	// nilRecvErr 是空指针接收者读取设置的失败原因。
	_, nilRecvErr := nilReceiver.GetDailyBriefSettings(ctx, 1)
	if nilRecvErr == nil {
		t.Fatalf("空指针接收者必须拒绝读取")
	}
}

// TestResaleBriefRepositoryListEnabledUserIDs 验证只返回精确开启的用户且切片非 nil。
func TestResaleBriefRepositoryListEnabledUserIDs(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userOn 是开关值恰为 true 的用户，应入选启用列表。
	userOn := seedResaleAdapterUser(t, store, "brief-enabled-on")
	// userOff 是开关值为 false 的用户，不得入选。
	userOff := seedResaleAdapterUser(t, store, "brief-enabled-off")
	// userUpper 是开关值为大写 TRUE 的用户；只认精确 true，视为关闭。
	userUpper := seedResaleAdapterUser(t, store, "brief-enabled-upper")
	// repo 是待测简报仓储。
	repo := NewResaleBriefRepository(store)
	// settings 是直接写原始开关值的用户设置仓储。
	settings := store.UserSettings
	// onErr 保存写入精确开启值的失败原因。
	if onErr := settings.SetForUser(ctx, userOn, resaleapp.UserSettingDailyBriefEnabled, "true"); onErr != nil {
		t.Fatalf("写入开启值失败: %v", onErr)
	}
	// offErr 保存写入关闭值的失败原因。
	if offErr := settings.SetForUser(ctx, userOff, resaleapp.UserSettingDailyBriefEnabled, "false"); offErr != nil {
		t.Fatalf("写入关闭值失败: %v", offErr)
	}
	// upperErr 保存写入大写 TRUE 的失败原因；只认精确小写 true。
	if upperErr := settings.SetForUser(ctx, userUpper, resaleapp.UserSettingDailyBriefEnabled, "TRUE"); upperErr != nil {
		t.Fatalf("写入大写 TRUE 失败: %v", upperErr)
	}
	// ids、listErr 保存开启用户列表与查询失败原因。
	ids, listErr := repo.ListDailyBriefEnabledUserIDs(ctx, 50)
	if listErr != nil {
		t.Fatalf("查询开启用户失败: %v", listErr)
	}
	if ids == nil {
		t.Fatalf("开启用户列表必须非 nil")
	}
	if len(ids) != 1 || ids[0] != userOn {
		t.Fatalf("只应返回精确开启用户 %d，got %v", userOn, ids)
	}
}

// TestResaleBriefRepositoryBriefRunLifecycle 验证手动运行创建、列表用户隔离、完成、通知回写、失败与定时认领防重。
func TestResaleBriefRepositoryBriefRunLifecycle(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userA 是运行生命周期测试的主用户。
	userA := seedResaleAdapterUser(t, store, "brief-run-a")
	// userB 是运行隔离对照用户。
	userB := seedResaleAdapterUser(t, store, "brief-run-b")
	// repo 是待测简报仓储。
	repo := NewResaleBriefRepository(store)
	// now 是本轮运行的时间基准（Unix 秒）。
	now := time.Now().Unix()

	// created、createErr 是手动运行落库结果与失败原因；空触发来源与点评来源由 DB 兜底。
	created, createErr := repo.CreateManualBriefRun(ctx, resaleapp.DailyBriefRun{
		UserID: userA, RunKey: "manual-1", RunDate: "2026-12-31",
		WindowStartUnix: now - 86400, WindowEndUnix: now,
	})
	if createErr != nil {
		t.Fatalf("创建手动运行失败: %v", createErr)
	}
	if created.ID <= 0 || created.Status != "running" || created.AttemptCount != 1 || created.TriggerSource != "manual" || created.TextSource != "rule" || created.MetricsJSON != "{}" {
		t.Fatalf("手动运行兜底口径不符: %+v", created)
	}
	// runsA、listAErr 是用户 A 的运行列表与查询失败原因。
	runsA, listAErr := repo.ListBriefRuns(ctx, userA, 10)
	if listAErr != nil {
		t.Fatalf("查询用户 A 运行失败: %v", listAErr)
	}
	if runsA == nil || len(runsA) != 1 || runsA[0].ID != created.ID {
		t.Fatalf("用户 A 运行列表不符: %+v", runsA)
	}
	// runsB、listBErr 是用户 B 的运行列表；必须为空且非 nil，验证用户隔离。
	runsB, listBErr := repo.ListBriefRuns(ctx, userB, 10)
	if listBErr != nil {
		t.Fatalf("查询用户 B 运行失败: %v", listBErr)
	}
	if runsB == nil || len(runsB) != 0 {
		t.Fatalf("用户 B 运行列表必须为空且非 nil: %+v", runsB)
	}
	// completeErr 是把运行置为 succeeded 并回填正文与窗口的失败原因。
	if completeErr := repo.CompleteBriefRun(ctx, created.ID, "标题", "正文", "ai", "降级说明", `{"k":1}`, now-86400, now, now-7*86400, now, now); completeErr != nil {
		t.Fatalf("完成运行失败: %v", completeErr)
	}
	// notifyErr 是回写通知渠道数与已通知标记的失败原因。
	if notifyErr := repo.UpdateBriefRunNotification(ctx, created.ID, 2, true, now); notifyErr != nil {
		t.Fatalf("回写通知失败: %v", notifyErr)
	}
	// afterComplete、afterCompleteErr 是完成并回写通知后的运行列表与查询失败原因。
	afterComplete, afterCompleteErr := repo.ListBriefRuns(ctx, userA, 10)
	if afterCompleteErr != nil {
		t.Fatalf("查询完成后运行失败: %v", afterCompleteErr)
	}
	// done 是完成后的运行记录。
	done := afterComplete[0]
	if done.Status != "succeeded" || done.Title != "标题" || done.Body != "正文" || done.TextSource != "ai" || done.AINote != "降级说明" || done.MetricsJSON != `{"k":1}` || done.ChannelCount != 2 || !done.Notified {
		t.Fatalf("完成后运行字段不符: %+v", done)
	}
	// reCompleteErr 是对已成功运行再次完成的失败原因；必须拒绝覆盖。
	reCompleteErr := repo.CompleteBriefRun(ctx, created.ID, "再标题", "再正文", "rule", "", "{}", now-86400, now, now-7*86400, now, now)
	if reCompleteErr == nil {
		t.Fatalf("已成功运行不得再次完成")
	}
	// failRun、failRunErr 是第二条手动运行与创建失败原因，用于验证失败路径。
	failRun, failRunErr := repo.CreateManualBriefRun(ctx, resaleapp.DailyBriefRun{UserID: userA, RunKey: "manual-2", RunDate: "2026-12-31"})
	if failRunErr != nil {
		t.Fatalf("创建第二条运行失败: %v", failRunErr)
	}
	// failErr 是把第二条运行置为 failed 的失败原因。
	if failErr := repo.FailBriefRun(ctx, failRun.ID, "decode", now); failErr != nil {
		t.Fatalf("失败运行落库失败: %v", failErr)
	}
	// failedRuns、failedRunsErr 是失败后的运行列表与查询失败原因。
	failedRuns, failedRunsErr := repo.ListBriefRuns(ctx, userA, 10)
	if failedRunsErr != nil {
		t.Fatalf("查询失败后运行失败: %v", failedRunsErr)
	}
	// failed 是按主键倒序的最新运行（第二条）。
	failed := failedRuns[0]
	if failed.ID != failRun.ID || failed.Status != "failed" || failed.ErrorKind != "decode" {
		t.Fatalf("失败运行字段不符: %+v", failed)
	}
	// claimed、claimOK、claimErr 是定时认领新运行键的结果、是否认领成功与失败原因。
	claimed, claimOK, claimErr := repo.ClaimScheduledBriefRun(ctx, userA, "scheduled-1", "2026-12-31", now)
	if claimErr != nil || !claimOK {
		t.Fatalf("首次定时认领必须成功: ok=%v err=%v", claimOK, claimErr)
	}
	if claimed.Status != "running" || claimed.TriggerSource != "scheduled" || claimed.AttemptCount != 1 || claimed.TextSource != "rule" {
		t.Fatalf("定时认领初始化口径不符: %+v", claimed)
	}
	// reClaimed、reClaimOK、reClaimErr 是租约内重复认领的结果；必须拒绝且返回既有行。
	reClaimed, reClaimOK, reClaimErr := repo.ClaimScheduledBriefRun(ctx, userA, "scheduled-1", "2026-12-31", now+1)
	if reClaimErr != nil || reClaimOK {
		t.Fatalf("租约内重复认领必须被拒绝: ok=%v err=%v", reClaimOK, reClaimErr)
	}
	if reClaimed.ID != claimed.ID {
		t.Fatalf("重复认领必须返回既有行: %+v", reClaimed)
	}
}

// TestResaleBriefRepositoryWindowAggregates 验证窗口毛利、扣费、退货聚合与未退货计数的字段映射和用户隔离。
func TestResaleBriefRepositoryWindowAggregates(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userA 是有成交数据的聚合主用户。
	userA := seedResaleAdapterUser(t, store, "brief-agg-a")
	// userB 是空数据隔离对照用户，另持有一条被用户 A 销售单引用的采购单。
	userB := seedResaleAdapterUser(t, store, "brief-agg-b")
	// repo 是待测简报仓储。
	repo := NewResaleBriefRepository(store)
	// purchaseID 是关联采购单主键；买入 100 元、买入运费 5 元、卖出运费 8 元。
	purchaseID := createBriefPurchase(t, store, db.ResalePurchase{
		UserID: userA, Title: "二手显示器", Category: "数码",
		BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 800,
		ExpectedPriceCents: 18000, FloorPriceCents: 14000, Status: "sold",
		BoughtAtUnix: 900, ListedAtUnix: 1000, CreatedAtUnix: 900, UpdatedAtUnix: 2000,
	})
	// sale1ID 是关联采购单的未退货成交；成交 180 元、成交时间 2000。
	sale1ID := createBriefSale(t, store, db.ResaleSale{
		UserID: userA, PurchaseID: purchaseID, OrderID: "ord-1", CookieID: "cid", ItemID: "item-1",
		AmountCents: 18000, Quantity: "1", OrderStatus: "已完成", SoldAtUnix: 2000, CreatedAtUnix: 2000, UpdatedAtUnix: 2000,
	})
	// foreignPurchaseID 是归属用户 B 的采购单；purchase_id 带外键约束不能用 0 构造缺失关联，
	// 引用他人采购单外键合法，但聚合 JOIN 按同用户匹配失败，用户 A 视角成本未知。
	foreignPurchaseID := createBriefPurchase(t, store, db.ResalePurchase{
		UserID: userB, Title: "他人采购", Category: "数码", Status: "sold",
		BoughtAtUnix: 900, CreatedAtUnix: 900, UpdatedAtUnix: 2000,
	})
	// sale2ID 是本用户视角成本未知的未退货成交；成交 90 元、成交时间 2500，卖出运费走默认值。
	sale2ID := createBriefSale(t, store, db.ResaleSale{
		UserID: userA, PurchaseID: foreignPurchaseID, OrderID: "ord-2", CookieID: "cid", ItemID: "item-2",
		AmountCents: 9000, Quantity: "1", OrderStatus: "已完成", SoldAtUnix: 2500, CreatedAtUnix: 2500, UpdatedAtUnix: 2500,
	})
	// sale3ID 是已退货成交；不计入毛利聚合，但计入窗口退货成交数。
	sale3ID := createBriefSale(t, store, db.ResaleSale{
		UserID: userA, PurchaseID: purchaseID, OrderID: "ord-3", CookieID: "cid", ItemID: "item-3",
		AmountCents: 5000, Quantity: "1", OrderStatus: "已退货", Returned: true, SoldAtUnix: 2600, CreatedAtUnix: 2600, UpdatedAtUnix: 2700,
	})
	// returnID 是窗口内退货记录；实际损失 12 元、发生时间 2700。
	returnID := createBriefReturn(t, store, db.ResaleReturn{
		UserID: userA, PurchaseID: purchaseID, SaleID: sale3ID, Kind: "sell_return", Responsibility: "buyer",
		RefundCents: 5000, ActualLossCents: 1200, OccurredAtUnix: 2700, CreatedAtUnix: 2700,
	})
	if sale1ID <= 0 || sale2ID <= 0 || returnID <= 0 {
		t.Fatalf("造数主键必须为正: sale1=%d sale2=%d return=%d", sale1ID, sale2ID, returnID)
	}

	// agg、aggErr 是用户 A 窗口 [1500,3000) 的毛利聚合与查询失败原因；默认卖出运费 600、平台费 1%、预估退货损耗 2%。
	agg, aggErr := repo.GetWindowSalesAggregate(ctx, userA, 1500, 3000, 600, 100, 200)
	if aggErr != nil {
		t.Fatalf("查询毛利聚合失败: %v", aggErr)
	}
	if agg.SaleCount != 2 || agg.GrossCents != 15100 || agg.PlatformFeeCents != 270 || agg.ExpectedReturnLossCents != 540 || agg.UnknownCostSales != 1 {
		t.Fatalf("毛利聚合字段不符: %+v", agg)
	}
	// loss、lossRows、returnedSales、retErr 是窗口退货聚合与查询失败原因。
	loss, lossRows, returnedSales, retErr := repo.GetWindowReturnAggregate(ctx, userA, 1500, 3000)
	if retErr != nil {
		t.Fatalf("查询退货聚合失败: %v", retErr)
	}
	if loss != 1200 || lossRows != 1 || returnedSales != 1 {
		t.Fatalf("退货聚合不符: loss=%d rows=%d returnedSales=%d", loss, lossRows, returnedSales)
	}
	// unreturnedA、unreturnedAErr 是用户 A 未退货成交计数与查询失败原因。
	unreturnedA, unreturnedAErr := repo.CountUnreturnedSales(ctx, userA)
	if unreturnedAErr != nil {
		t.Fatalf("查询未退货计数失败: %v", unreturnedAErr)
	}
	if unreturnedA != 2 {
		t.Fatalf("用户 A 未退货成交应为 2，got %d", unreturnedA)
	}
	// unreturnedB、unreturnedBErr 是用户 B 未退货计数；必须为 0，验证用户隔离。
	unreturnedB, unreturnedBErr := repo.CountUnreturnedSales(ctx, userB)
	if unreturnedBErr != nil {
		t.Fatalf("查询用户 B 未退货计数失败: %v", unreturnedBErr)
	}
	if unreturnedB != 0 {
		t.Fatalf("用户 B 未退货成交应为 0，got %d", unreturnedB)
	}
	// aggB、aggBErr 是用户 B 的空窗口聚合；必须全零，验证用户隔离。
	aggB, aggBErr := repo.GetWindowSalesAggregate(ctx, userB, 1500, 3000, 600, 100, 200)
	if aggBErr != nil {
		t.Fatalf("查询用户 B 聚合失败: %v", aggBErr)
	}
	if aggB.SaleCount != 0 || aggB.GrossCents != 0 {
		t.Fatalf("用户 B 聚合必须全零: %+v", aggB)
	}
}

// TestResaleBriefRepositoryPressureAndReconcile 验证压货候选阈值过滤、字段映射与对账摘要用户隔离。
func TestResaleBriefRepositoryPressureAndReconcile(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userA 是压货与对账测试的主用户。
	userA := seedResaleAdapterUser(t, store, "brief-pressure-a")
	// userB 是对账隔离对照用户。
	userB := seedResaleAdapterUser(t, store, "brief-pressure-b")
	// repo 是待测简报仓储。
	repo := NewResaleBriefRepository(store)
	// now 是压货判定的观测时点（Unix 秒）。
	now := int64(1700000000)
	// staleID 是上架 20 天的在售单；超过 7 天阈值（需 >=8 天）应入选。
	staleID := createBriefPurchase(t, store, db.ResalePurchase{
		UserID: userA, Title: "压货商品", Category: "数码", Status: "listed",
		ExpectedPriceCents: 18000, FloorPriceCents: 14000, ListedAtUnix: now - 20*86400, CreatedAtUnix: now - 20*86400, UpdatedAtUnix: now - 20*86400,
	})
	// freshID 是上架 2 天的在售单；未达阈值不应入选。
	freshID := createBriefPurchase(t, store, db.ResalePurchase{
		UserID: userA, Title: "新上架", Category: "数码", Status: "listed",
		ListedAtUnix: now - 2*86400, CreatedAtUnix: now - 2*86400, UpdatedAtUnix: now - 2*86400,
	})
	// soldID 是已售单；不属于在售压货候选。
	soldID := createBriefPurchase(t, store, db.ResalePurchase{
		UserID: userA, Title: "已售", Category: "数码", Status: "sold",
		ListedAtUnix: now - 30*86400, CreatedAtUnix: now - 30*86400, UpdatedAtUnix: now - 30*86400,
	})
	if freshID <= 0 || soldID <= 0 {
		t.Fatalf("造数主键必须为正: fresh=%d sold=%d", freshID, soldID)
	}
	// total、candidates、listErr 是压货候选精确总数、前 limit 条候选与查询失败原因。
	total, candidates, listErr := repo.ListPressurePurchaseCandidates(ctx, userA, now, 7, 10)
	if listErr != nil {
		t.Fatalf("查询压货候选失败: %v", listErr)
	}
	if candidates == nil {
		t.Fatalf("压货候选切片必须非 nil")
	}
	if total != 1 || len(candidates) != 1 {
		t.Fatalf("压货候选总数与条数不符: total=%d len=%d", total, len(candidates))
	}
	// candidate 是唯一入选的压货候选。
	candidate := candidates[0]
	if candidate.PurchaseID != staleID || candidate.Title != "压货商品" || candidate.ListedAtUnix != now-20*86400 || candidate.ExpectedPriceCents != 18000 || candidate.FloorPriceCents != 14000 {
		t.Fatalf("压货候选字段映射不符: %+v", candidate)
	}
	// caseA、createdA、caseAErr 是用户 A 的对账待办、是否新建与失败原因。
	caseA, createdA, caseAErr := store.ResaleReconcileCases.Create(ctx, db.ResaleReconcileCase{
		UserID: userA, CaseType: "amount_mismatch", OrderID: "ord-1", AmountCents: 5000, Reason: "金额不符", Status: "pending",
	})
	if caseAErr != nil || !createdA {
		t.Fatalf("创建对账待办失败: created=%v err=%v", createdA, caseAErr)
	}
	// reconcileTotal、items、reconcileErr 是用户 A 对账摘要总数、明细与查询失败原因。
	reconcileTotal, items, reconcileErr := repo.GetReconcileSummary(ctx, userA, 10)
	if reconcileErr != nil {
		t.Fatalf("查询对账摘要失败: %v", reconcileErr)
	}
	if items == nil || reconcileTotal != 1 || len(items) != 1 {
		t.Fatalf("对账摘要总数与条数不符: total=%d len=%d", reconcileTotal, len(items))
	}
	// item 是唯一对账明细。
	item := items[0]
	if item.ID != caseA.ID || item.CaseType != "amount_mismatch" || item.OrderID != "ord-1" || item.AmountCents != 5000 || item.Reason != "金额不符" || item.UpdatedAtUnix <= 0 {
		t.Fatalf("对账明细字段映射不符: %+v", item)
	}
	// totalB、itemsB、reconcileBErr 是用户 B 的对账摘要；必须为空且非 nil，验证用户隔离。
	totalB, itemsB, reconcileBErr := repo.GetReconcileSummary(ctx, userB, 10)
	if reconcileBErr != nil {
		t.Fatalf("查询用户 B 对账摘要失败: %v", reconcileBErr)
	}
	if itemsB == nil || totalB != 0 || len(itemsB) != 0 {
		t.Fatalf("用户 B 对账摘要必须为空且非 nil: total=%d items=%+v", totalB, itemsB)
	}
}

// TestResaleBriefRepositoryReadOnlyEmptyPaths 验证无数据时所有只读方法返回零值且切片非 nil。
func TestResaleBriefRepositoryReadOnlyEmptyPaths(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是没有业务数据的用户主键。
	userID := seedResaleAdapterUser(t, store, "brief-empty-paths")
	// repo 是待测简报仓储。
	repo := NewResaleBriefRepository(store)
	// now 是窗口与观测时点基准。
	now := time.Now().Unix()

	// settings、settingsErr 是无记录用户的默认设置与读取失败原因。
	settings, settingsErr := repo.GetDailyBriefSettings(ctx, userID)
	if settingsErr != nil {
		t.Fatalf("读取默认设置失败: %v", settingsErr)
	}
	if settings.Enabled || settings.Time != "09:00" {
		t.Fatalf("无记录必须返回默认设置: %+v", settings)
	}
	// runs、runsErr 是空运行列表与查询失败原因。
	runs, runsErr := repo.ListBriefRuns(ctx, userID, 10)
	if runsErr != nil || runs == nil || len(runs) != 0 {
		t.Fatalf("空运行列表必须非 nil 且为空: %+v err=%v", runs, runsErr)
	}
	// enabled、enabledErr 是空开启用户列表与查询失败原因。
	enabled, enabledErr := repo.ListDailyBriefEnabledUserIDs(ctx, 50)
	if enabledErr != nil || enabled == nil || len(enabled) != 0 {
		t.Fatalf("空开启用户列表必须非 nil 且为空: %+v err=%v", enabled, enabledErr)
	}
	// agg、aggErr 是空窗口毛利聚合与查询失败原因。
	agg, aggErr := repo.GetWindowSalesAggregate(ctx, userID, now-86400, now, 600, 100, 200)
	if aggErr != nil || agg.SaleCount != 0 || agg.GrossCents != 0 {
		t.Fatalf("空毛利聚合必须全零: %+v err=%v", agg, aggErr)
	}
	// loss、lossRows、returnedSales、retErr 是空窗口退货聚合与查询失败原因。
	loss, lossRows, returnedSales, retErr := repo.GetWindowReturnAggregate(ctx, userID, now-86400, now)
	if retErr != nil || loss != 0 || lossRows != 0 || returnedSales != 0 {
		t.Fatalf("空退货聚合必须全零: loss=%d rows=%d returned=%d err=%v", loss, lossRows, returnedSales, retErr)
	}
	// pressureTotal、pressure、pressureErr 是空压货候选与查询失败原因。
	pressureTotal, pressure, pressureErr := repo.ListPressurePurchaseCandidates(ctx, userID, now, 7, 10)
	if pressureErr != nil || pressure == nil || pressureTotal != 0 || len(pressure) != 0 {
		t.Fatalf("空压货候选必须非 nil 且为空: total=%d %+v err=%v", pressureTotal, pressure, pressureErr)
	}
	// reconcileTotal、reconcile、reconcileErr 是空对账摘要与查询失败原因。
	reconcileTotal, reconcile, reconcileErr := repo.GetReconcileSummary(ctx, userID, 10)
	if reconcileErr != nil || reconcile == nil || reconcileTotal != 0 || len(reconcile) != 0 {
		t.Fatalf("空对账摘要必须非 nil 且为空: total=%d %+v err=%v", reconcileTotal, reconcile, reconcileErr)
	}
	// needsReview、deadLetter、automationErr 是空自动化问题计数与查询失败原因。
	needsReview, deadLetter, automationErr := repo.CountAutomationIssues(ctx, userID)
	if automationErr != nil || needsReview != 0 || deadLetter != 0 {
		t.Fatalf("空自动化问题计数必须全零: review=%d dead=%d err=%v", needsReview, deadLetter, automationErr)
	}
	// usage、usageErr 是空 AI 用量聚合与查询失败原因。
	usage, usageErr := repo.GetAIUsageSummary(ctx, userID, now-86400, now, now-7*86400)
	if usageErr != nil || usage.ResaleCalls != 0 || usage.AccountCalls != 0 || usage.DenoiseDegradedBatches != 0 {
		t.Fatalf("空 AI 用量聚合必须全零: %+v err=%v", usage, usageErr)
	}
	// tagged、taggedErr 是空标记会话计数与查询失败原因。
	tagged, taggedErr := repo.CountTaggedConversations(ctx, userID, now-86400, now)
	if taggedErr != nil || tagged != 0 {
		t.Fatalf("空标记会话计数必须为 0: %d err=%v", tagged, taggedErr)
	}
	// total、enabledCount、disabledCount、ids、healthErr 是空账号健康基础与查询失败原因。
	total, enabledCount, disabledCount, ids, healthErr := repo.GetAccountHealthBase(ctx, userID)
	if healthErr != nil || total != 0 || enabledCount != 0 || disabledCount != 0 || ids == nil || len(ids) != 0 {
		t.Fatalf("空账号健康必须全零且列表非 nil: total=%d ids=%+v err=%v", total, ids, healthErr)
	}
	// unreturned、unreturnedErr 是空未退货计数与查询失败原因。
	unreturned, unreturnedErr := repo.CountUnreturnedSales(ctx, userID)
	if unreturnedErr != nil || unreturned != 0 {
		t.Fatalf("空未退货计数必须为 0: %d err=%v", unreturned, unreturnedErr)
	}
}

// TestResaleBriefRepositoryAIUsageConversationsHealth 验证 AI 用量三段聚合、标记会话去重计数与账号健康基础的有数路径。
func TestResaleBriefRepositoryAIUsageConversationsHealth(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是待测用户主键。
	userID := seedResaleAdapterUser(t, store, "brief-usage-health")
	// repo 是待测简报仓储。
	repo := NewResaleBriefRepository(store)
	// now 是用量与会话的时间基准（Unix 秒）；账本 created_at 取当前时间，窗口必须覆盖它。
	now := time.Now().Unix()
	// cookieID 是属于该用户的账号标识，供账号级用量与会话归属。
	const cookieID = "brief-usage-acc"
	// ownedErr 是创建归属账号的失败原因。
	if ownedErr := store.Cookies.CreateOwned(ctx, cookieID, "unb=1", userID); ownedErr != nil {
		t.Fatalf("创建归属账号失败: %v", ownedErr)
	}
	// successErr 是写入一条成功转卖用量的失败原因。
	if successErr := store.ResaleAIUsage.Record(ctx, db.ResaleAIUsageRecord{
		UserID: userID, Model: "m", TaskType: db.ResaleAIUsageTaskBrief, Status: "success",
		PromptTokens: 60, CompletionTokens: 40, TotalTokens: 100,
	}); successErr != nil {
		t.Fatalf("写入成功转卖用量失败: %v", successErr)
	}
	// failedErr 是写入一条失败转卖用量的失败原因。
	if failedErr := store.ResaleAIUsage.Record(ctx, db.ResaleAIUsageRecord{
		UserID: userID, Model: "m", TaskType: db.ResaleAIUsageTaskBrief, Status: "failed", ErrorKind: "decode",
	}); failedErr != nil {
		t.Fatalf("写入失败转卖用量失败: %v", failedErr)
	}
	// accountErr 是写入一条账号级用量的失败原因。
	if accountErr := store.AIUsage.Record(ctx, db.AIUsageRecord{
		CookieID: cookieID, Model: "m", TaskType: "text", Status: "success",
		PromptTokens: 30, CompletionTokens: 20, TotalTokens: 50,
	}); accountErr != nil {
		t.Fatalf("写入账号级用量失败: %v", accountErr)
	}
	// degradedOK、degradedErr 是写入一条降级去噪批次的结果与失败原因。
	degradedOK, degradedErr := store.ResaleDenoiseBatches.AppendBatch(ctx, db.ResaleDenoiseBatch{
		UserID: userID, Keyword: "k", SampleCount: 5, KeptCount: 4, MedianCents: 100,
		LatestSampledAtUnix: now, Degraded: true, CreatedAtUnix: now,
	})
	if degradedErr != nil || !degradedOK {
		t.Fatalf("写入降级批次失败: ok=%v err=%v", degradedOK, degradedErr)
	}
	// usage、usageErr 是窗口 AI 用量聚合与查询失败原因。
	usage, usageErr := repo.GetAIUsageSummary(ctx, userID, now-3600, now+3600, now-7*86400)
	if usageErr != nil {
		t.Fatalf("查询 AI 用量聚合失败: %v", usageErr)
	}
	if usage.ResaleCalls != 2 || usage.ResaleFailedCalls != 1 || usage.ResaleTotalTokens != 100 ||
		usage.AccountCalls != 1 || usage.AccountFailedCalls != 0 || usage.AccountTotalTokens != 50 || usage.DenoiseDegradedBatches != 1 {
		t.Fatalf("AI 用量聚合字段不符: %+v", usage)
	}
	// conv1Err 是写入会话 chat-1 首条带意图消息的失败原因。
	if conv1Err := store.AIReply.AddConversation(ctx, cookieID, "chat-1", "buyer-1", "item-1", db.AIConversationMessage{Role: "user", Content: "你好", Intent: "price"}); conv1Err != nil {
		t.Fatalf("写入会话消息失败: %v", conv1Err)
	}
	// conv1DupErr 是写入同一会话第二条消息的失败原因；同会话去重后仍只计 1。
	if conv1DupErr := store.AIReply.AddConversation(ctx, cookieID, "chat-1", "buyer-1", "item-1", db.AIConversationMessage{Role: "assistant", Content: "在的", Intent: "price"}); conv1DupErr != nil {
		t.Fatalf("写入同会话第二条消息失败: %v", conv1DupErr)
	}
	// conv2Err 是写入无意图会话的失败原因；空意图不计入。
	if conv2Err := store.AIReply.AddConversation(ctx, cookieID, "chat-2", "buyer-2", "item-2", db.AIConversationMessage{Role: "user", Content: "随便看看", Intent: ""}); conv2Err != nil {
		t.Fatalf("写入无意图会话失败: %v", conv2Err)
	}
	// conv3Err 是写入另一个带意图会话的失败原因。
	if conv3Err := store.AIReply.AddConversation(ctx, cookieID, "chat-3", "buyer-3", "item-3", db.AIConversationMessage{Role: "user", Content: "能刀吗", Intent: "bargain"}); conv3Err != nil {
		t.Fatalf("写入第三个会话失败: %v", conv3Err)
	}
	// tagged、taggedErr 是窗口内去重标记会话计数与查询失败原因。
	tagged, taggedErr := repo.CountTaggedConversations(ctx, userID, now-3600, now+3600)
	if taggedErr != nil {
		t.Fatalf("查询标记会话计数失败: %v", taggedErr)
	}
	if tagged != 2 {
		t.Fatalf("标记会话去重计数应为 2，got %d", tagged)
	}
	// total、enabledCount、disabledCount、ids、healthErr 是账号健康基础与查询失败原因。
	total, enabledCount, disabledCount, ids, healthErr := repo.GetAccountHealthBase(ctx, userID)
	if healthErr != nil {
		t.Fatalf("查询账号健康失败: %v", healthErr)
	}
	if total != 1 || enabledCount != 1 || disabledCount != 0 || ids == nil || len(ids) != 1 || ids[0] != cookieID {
		t.Fatalf("账号健康基础不符: total=%d enabled=%d disabled=%d ids=%+v", total, enabledCount, disabledCount, ids)
	}
}
