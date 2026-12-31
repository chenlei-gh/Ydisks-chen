package db

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// TestMultiDB_ResaleDailyBriefClaimConcurrency 验证 00080 日报运行认领在三方言下的并发唯一性与防重语义：
// 同用户同日期同 runKey 的并发认领恰好一次成功，succeeded 后永久不可再认领，failed 后按 600 秒间隔与每日 3 次上限重试。
func TestMultiDB_ResaleDailyBriefClaimConcurrency(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本，避免循环变量复用。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本测试顺序读写使用的上下文。
			ctx := context.Background()
			// userID 是参与日报认领竞争的真实临时用户，满足运行表用户外键。
			userID := seedTargetUser(t, target.store, target.name+"_brief_claim")
			// now 是构造认领、完成、失败与重试时间线的基准 Unix 秒。
			now := int64(1700000000)
			// runKey、runDate 是首个竞争运行键及其对应日期。
			runKey, runDate := "daily:2026-01-01", "2026-01-01"
			// barrier 是同时释放 12 个认领 goroutine 的同步屏障。
			barrier := make(chan struct{})
			// wg 等待全部并发认领 goroutine 结束，避免泄漏。
			var wg sync.WaitGroup
			// runs、claimedFlags、claimErrs 按槽位收集每个并发认领的运行快照、是否认领成功及错误。
			var (
				runs         [12]ResaleDailyBriefRun
				claimedFlags [12]bool
				claimErrs    [12]error
			)
			// claimCtx 限定并发认领总时长，防止数据库锁等待导致测试挂死。
			claimCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			// slot 是当前并发认领 goroutine 的结果槽下标。
			for slot := 0; slot < 12; slot++ {
				wg.Add(1)
				go func(idx int) { // 该 goroutine 模拟一次同用户同日期同 runKey 的并发日报认领。
					defer wg.Done()
					<-barrier
					runs[idx], claimedFlags[idx], claimErrs[idx] = target.store.ResaleDailyBrief.ClaimScheduledBriefRun(claimCtx, userID, runKey, runDate, now)
				}(slot)
			}
			close(barrier)
			wg.Wait()
			// successCount 统计成功认领的 goroutine 数量，契约要求恰好为 1。
			successCount := 0
			// winner 保存唯一成功认领返回的运行快照，用于后续字段与防重断言。
			var winner ResaleDailyBriefRun
			// idx 是当前核对并发认领结果的槽位下标。
			for idx := 0; idx < 12; idx++ {
				if claimErrs[idx] != nil {
					t.Fatalf("并发认领返回错误 slot=%d: %v", idx, claimErrs[idx])
				}
				if claimedFlags[idx] {
					successCount++
					winner = runs[idx]
				}
			}
			if successCount != 1 {
				t.Fatalf("同用户同日期同 runKey 并发认领应恰好 1 次成功，实际 %d", successCount)
			}
			if winner.ID <= 0 {
				t.Fatalf("成功认领必须返回正运行 ID，got %d", winner.ID)
			}
			// idx 是当前核对落败者是否拿到同一既有运行 ID 的槽位下标。
			for idx := 0; idx < 12; idx++ {
				if runs[idx].ID != winner.ID {
					t.Fatalf("落败者应回读同一既有运行，slot=%d id=%d winner=%d", idx, runs[idx].ID, winner.ID)
				}
			}
			if winner.Status != BriefRunStatusRunning || winner.AttemptCount != 1 || winner.TriggerSource != "scheduled" ||
				winner.TextSource != "rule" || winner.MetricsJSON != "{}" || winner.StartedAtUnix != now || winner.FinishedAtUnix != 0 {
				t.Fatalf("首次认领运行字段不符合契约: %+v", winner)
			}
			// rowCount 是数据库中该用户该 runKey 的实际运行行数，并发不得产生重复行。
			var rowCount int
			if // countErr 是统计日报运行行数的数据库错误。
			countErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_daily_brief_runs WHERE user_id=? AND run_key=?`, userID, runKey).Scan(&rowCount); countErr != nil {
				t.Fatal(countErr)
			}
			if rowCount != 1 {
				t.Fatalf("并发认领后运行行数=%d，期望 1", rowCount)
			}
			if // completeErr 是完成日报运行（写入标题正文与窗口）的数据库错误。
			completeErr := target.store.ResaleDailyBrief.CompleteBriefRun(ctx, winner.ID, "日报标题", "日报正文", "rule", "", "{}", now-3600, now, now-7*86400, now, now+10); completeErr != nil {
				t.Fatal(completeErr)
			}
			// afterRun、afterClaimed、afterErr 保存成功后同日再次认领的返回，验证 succeeded 永久防重。
			afterRun, afterClaimed, afterErr := target.store.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, userID, runKey, runDate, now+3600)
			if afterErr != nil {
				t.Fatal(afterErr)
			}
			if afterClaimed || afterRun.Status != BriefRunStatusSucceeded || afterRun.AttemptCount != 1 {
				t.Fatalf("succeeded 后同日不可再认领且尝试次数不变: claimed=%v run=%+v", afterClaimed, afterRun)
			}
			// nextDayRun、nextDayClaimed、nextDayErr 保存成功后次日再次认领的返回，succeeded 防重不随日期解除。
			_, nextDayClaimed, nextDayErr := target.store.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, userID, runKey, runDate, now+86400)
			if nextDayErr != nil {
				t.Fatal(nextDayErr)
			}
			if nextDayClaimed {
				t.Fatalf("succeeded 运行即使跨日也不可再认领")
			}
			// runKey2、runDate2 是第二个运行键，用于验证 failed 后的间隔重试与每日次数上限。
			runKey2, runDate2 := "daily:2026-01-02", "2026-01-02"
			// run2、claimed2、claim2Err 保存第二个运行键的首次认领结果。
			run2, claimed2, claim2Err := target.store.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, userID, runKey2, runDate2, now)
			if claim2Err != nil {
				t.Fatal(claim2Err)
			}
			if !claimed2 || run2.AttemptCount != 1 || run2.Status != BriefRunStatusRunning {
				t.Fatalf("第二运行键首次认领应成功且 attempt=1: claimed=%v run=%+v", claimed2, run2)
			}
			if // failErr 是首次失败日报运行的数据库错误。
			failErr := target.store.ResaleDailyBrief.FailBriefRun(ctx, run2.ID, "metrics_read", now+5); failErr != nil {
				t.Fatal(failErr)
			}
			// earlyRun、earlyClaimed、earlyErr 保存失败后不足 600 秒的重试返回，应被间隔闸门拒绝。
			earlyRun, earlyClaimed, earlyErr := target.store.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, userID, runKey2, runDate2, now+599)
			if earlyErr != nil {
				t.Fatal(earlyErr)
			}
			if earlyClaimed || earlyRun.Status != BriefRunStatusFailed || earlyRun.AttemptCount != 1 {
				t.Fatalf("失败后 599 秒内不可重试: claimed=%v run=%+v", earlyClaimed, earlyRun)
			}
			// retry2、retry2Claimed、retry2Err 保存满 600 秒后的第二次认领，应成功且尝试次数加一、错误清空。
			retry2, retry2Claimed, retry2Err := target.store.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, userID, runKey2, runDate2, now+600)
			if retry2Err != nil {
				t.Fatal(retry2Err)
			}
			if !retry2Claimed || retry2.AttemptCount != 2 || retry2.ErrorKind != "" || retry2.StartedAtUnix != now+600 || retry2.FinishedAtUnix != 0 || retry2.Status != BriefRunStatusRunning {
				t.Fatalf("满间隔第二次认领应重置错误并加尝试次数: claimed=%v run=%+v", retry2Claimed, retry2)
			}
			if // fail2Err 是第二次失败日报运行的数据库错误。
			fail2Err := target.store.ResaleDailyBrief.FailBriefRun(ctx, run2.ID, "metrics_read", now+605); fail2Err != nil {
				t.Fatal(fail2Err)
			}
			// retry3、retry3Claimed、retry3Err 保存第三次认领，应成功且尝试次数达到每日上限 3。
			retry3, retry3Claimed, retry3Err := target.store.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, userID, runKey2, runDate2, now+1200)
			if retry3Err != nil {
				t.Fatal(retry3Err)
			}
			if !retry3Claimed || retry3.AttemptCount != 3 {
				t.Fatalf("第三次认领应成功且 attempt=3: claimed=%v run=%+v", retry3Claimed, retry3)
			}
			if // fail3Err 是第三次失败日报运行的数据库错误。
			fail3Err := target.store.ResaleDailyBrief.FailBriefRun(ctx, run2.ID, "metrics_read", now+1205); fail3Err != nil {
				t.Fatal(fail3Err)
			}
			// cappedRun、cappedClaimed、cappedErr 保存达到每日上限后的再次认领，应被次数闸门永久拒绝。
			cappedRun, cappedClaimed, cappedErr := target.store.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, userID, runKey2, runDate2, now+1800)
			if cappedErr != nil {
				t.Fatal(cappedErr)
			}
			if cappedClaimed || cappedRun.AttemptCount != 3 || cappedRun.Status != BriefRunStatusFailed {
				t.Fatalf("达到每日 3 次上限后不可再认领: claimed=%v run=%+v", cappedClaimed, cappedRun)
			}
			// allRuns 是该用户全部日报运行列表，两个运行键应各产生一行。
			allRuns, listErr := target.store.ResaleDailyBrief.ListBriefRuns(ctx, userID, 0)
			if listErr != nil {
				t.Fatal(listErr)
			}
			if len(allRuns) != 2 {
				t.Fatalf("两个运行键应产生 2 行运行记录，实际 %d", len(allRuns))
			}
			// crossDateRun、crossDateClaimed、crossDateErr 保存同 runKey 不同 runDate 的认领，唯一键只认 runKey，应回读原日期运行。
			crossDateRun, crossDateClaimed, crossDateErr := target.store.ResaleDailyBrief.ClaimScheduledBriefRun(ctx, userID, runKey2, "2026-01-03", now+99999)
			if crossDateErr != nil {
				t.Fatal(crossDateErr)
			}
			if crossDateClaimed || crossDateRun.RunDate != runDate2 {
				t.Fatalf("同 runKey 不同 runDate 不得新建运行且应回读原日期: claimed=%v run=%+v", crossDateClaimed, crossDateRun)
			}
			// key2Rows 是第二运行键的实际行数，跨日期认领不得使其增长。
			var key2Rows int
			if // key2CountErr 是统计第二运行键行数的数据库错误。
			key2CountErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_daily_brief_runs WHERE user_id=? AND run_key=?`, userID, runKey2).Scan(&key2Rows); key2CountErr != nil {
				t.Fatal(key2CountErr)
			}
			if key2Rows != 1 {
				t.Fatalf("第二运行键行数=%d，期望 1", key2Rows)
			}
		})
	}
}

// TestMultiDB_ResaleDenoiseBatchIdempotent 验证 00080 去噪批次表在三方言下的幂等插入与列表查询：
// 同 (user_id,keyword,latest_sampled_at_unix) 重复插入不产生重复行也不修改既有行，不同时间戳/关键词/用户各自独立成行。
func TestMultiDB_ResaleDenoiseBatchIdempotent(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本，避免循环变量复用。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本测试读写使用的上下文。
			ctx := context.Background()
			// userID、otherUserID 是两个真实临时用户，用于验证幂等键的用户隔离。
			userID := seedTargetUser(t, target.store, target.name+"_denoise_a")
			// otherUserID 是另一真实临时用户，用于验证同幂等键跨用户不互相覆盖。
			otherUserID := seedTargetUser(t, target.store, target.name+"_denoise_b")
			// firstBatch 是首次写入的去噪批次，作为幂等比对的既有行基准。
			firstBatch := ResaleDenoiseBatch{UserID: userID, Keyword: "iphone", SampleCount: 10, KeptCount: 8, MedianCents: 12345, LatestSampledAtUnix: 1700000000, Degraded: false}
			// created 标记首次插入是否真正新建了一行。
			created, appendErr := target.store.ResaleDenoiseBatches.AppendBatch(ctx, firstBatch)
			if appendErr != nil {
				t.Fatal(appendErr)
			}
			if !created {
				t.Fatalf("首次插入去噪批次应新建一行")
			}
			// dupBatch 与既有行同幂等键但统计值不同，重复插入必须被忽略且不改既有行。
			dupBatch := ResaleDenoiseBatch{UserID: userID, Keyword: "iphone", SampleCount: 99, KeptCount: 99, MedianCents: 999, LatestSampledAtUnix: 1700000000, Degraded: true}
			// dupCreated 标记同键重复插入是否新建行，契约要求 false。
			dupCreated, dupErr := target.store.ResaleDenoiseBatches.AppendBatch(ctx, dupBatch)
			if dupErr != nil {
				t.Fatal(dupErr)
			}
			if dupCreated {
				t.Fatalf("同幂等键重复插入不得新建行")
			}
			// afterDup 是重复插入后的批次列表，既有行统计值必须保持首次写入的原值。
			afterDup, afterDupErr := target.store.ResaleDenoiseBatches.ListRecentBatches(ctx, userID, "iphone", 10)
			if afterDupErr != nil {
				t.Fatal(afterDupErr)
			}
			if len(afterDup) != 1 || afterDup[0].SampleCount != 10 || afterDup[0].KeptCount != 8 || afterDup[0].MedianCents != 12345 || afterDup[0].Degraded {
				t.Fatalf("重复插入不得修改既有行: %+v", afterDup)
			}
			// newTsBatch 同关键词但采样时间更新，应独立成新行。
			newTsBatch := ResaleDenoiseBatch{UserID: userID, Keyword: "iphone", SampleCount: 20, KeptCount: 15, MedianCents: 22222, LatestSampledAtUnix: 1700000600, Degraded: true}
			// newTsCreated 标记新时间戳批次是否新建行。
			newTsCreated, newTsErr := target.store.ResaleDenoiseBatches.AppendBatch(ctx, newTsBatch)
			if newTsErr != nil {
				t.Fatal(newTsErr)
			}
			if !newTsCreated {
				t.Fatalf("新采样时间戳应新建批次行")
			}
			// otherKeywordBatch 同用户同时间戳但关键词不同，应独立成新行。
			otherKeywordBatch := ResaleDenoiseBatch{UserID: userID, Keyword: "ipad", SampleCount: 5, KeptCount: 4, MedianCents: 33333, LatestSampledAtUnix: 1700000000}
			// otherKeywordCreated 标记不同关键词批次是否新建行。
			otherKeywordCreated, otherKeywordErr := target.store.ResaleDenoiseBatches.AppendBatch(ctx, otherKeywordBatch)
			if otherKeywordErr != nil {
				t.Fatal(otherKeywordErr)
			}
			if !otherKeywordCreated {
				t.Fatalf("不同关键词应新建批次行")
			}
			// otherUserBatch 与首行同关键词同时间戳但属于另一用户，幂等键含 user_id，应独立成新行。
			otherUserBatch := ResaleDenoiseBatch{UserID: otherUserID, Keyword: "iphone", SampleCount: 7, KeptCount: 6, MedianCents: 44444, LatestSampledAtUnix: 1700000000}
			// otherUserCreated 标记另一用户同键批次是否新建行。
			otherUserCreated, otherUserErr := target.store.ResaleDenoiseBatches.AppendBatch(ctx, otherUserBatch)
			if otherUserErr != nil {
				t.Fatal(otherUserErr)
			}
			if !otherUserCreated {
				t.Fatalf("另一用户同关键词同时间戳应新建批次行")
			}
			// iphoneCount、ipadCount、otherUserCount 分别核对各幂等键维度的实际行数。
			iphoneCount, iphoneCountErr := target.store.ResaleDenoiseBatches.CountBatches(ctx, userID, "iphone")
			if iphoneCountErr != nil {
				t.Fatal(iphoneCountErr)
			}
			// ipadCount、ipadCountErr 保存该用户 ipad 关键词的批次行数与查询错误。
			ipadCount, ipadCountErr := target.store.ResaleDenoiseBatches.CountBatches(ctx, userID, "ipad")
			if ipadCountErr != nil {
				t.Fatal(ipadCountErr)
			}
			// otherUserCount、otherUserCountErr 保存另一用户 iphone 关键词的批次行数与查询错误。
			otherUserCount, otherUserCountErr := target.store.ResaleDenoiseBatches.CountBatches(ctx, otherUserID, "iphone")
			if otherUserCountErr != nil {
				t.Fatal(otherUserCountErr)
			}
			if iphoneCount != 2 || ipadCount != 1 || otherUserCount != 1 {
				t.Fatalf("批次计数不符: iphone=%d ipad=%d otherUser=%d", iphoneCount, ipadCount, otherUserCount)
			}
			// recent 是该用户 iphone 关键词的批次列表，应按 id 降序且Degraded 真假两行都在。
			recent, recentErr := target.store.ResaleDenoiseBatches.ListRecentBatches(ctx, userID, "iphone", 10)
			if recentErr != nil {
				t.Fatal(recentErr)
			}
			if len(recent) != 2 || recent[0].LatestSampledAtUnix != 1700000600 || !recent[0].Degraded || recent[1].LatestSampledAtUnix != 1700000000 || recent[1].Degraded {
				t.Fatalf("批次列表应按 id 降序且保留各自行Degraded: %+v", recent)
			}
			// limited 是 limit=1 的列表，只返回最新一行。
			limited, limitedErr := target.store.ResaleDenoiseBatches.ListRecentBatches(ctx, userID, "iphone", 1)
			if limitedErr != nil {
				t.Fatal(limitedErr)
			}
			if len(limited) != 1 || limited[0].LatestSampledAtUnix != 1700000600 {
				t.Fatalf("limit=1 应只返回最新批次: %+v", limited)
			}
			// zeroLimit、negLimit 验证非正 limit 返回非 nil 空切片而不是默认列表。
			zeroLimit, zeroErr := target.store.ResaleDenoiseBatches.ListRecentBatches(ctx, userID, "iphone", 0)
			if zeroErr != nil {
				t.Fatal(zeroErr)
			}
			// negLimit、negErr 保存 limit=-1 的批次列表与查询错误，应返回非 nil 空切片。
			negLimit, negErr := target.store.ResaleDenoiseBatches.ListRecentBatches(ctx, userID, "iphone", -1)
			if negErr != nil {
				t.Fatal(negErr)
			}
			if zeroLimit == nil || len(zeroLimit) != 0 || negLimit == nil || len(negLimit) != 0 {
				t.Fatalf("非正 limit 应返回非 nil 空切片: zero=%v neg=%v", zeroLimit, negLimit)
			}
			// crossUser、crossKeyword 验证跨用户与不存在关键词的列表均为非 nil 空切片。
			crossUser, crossUserErr := target.store.ResaleDenoiseBatches.ListRecentBatches(ctx, otherUserID, "ipad", 10)
			if crossUserErr != nil {
				t.Fatal(crossUserErr)
			}
			// crossKeyword、crossKeywordErr 保存不存在关键词的批次列表与查询错误，应为非 nil 空切片。
			crossKeyword, crossKeywordErr := target.store.ResaleDenoiseBatches.ListRecentBatches(ctx, userID, "nope", 10)
			if crossKeywordErr != nil {
				t.Fatal(crossKeywordErr)
			}
			if crossUser == nil || len(crossUser) != 0 || crossKeyword == nil || len(crossKeyword) != 0 {
				t.Fatalf("跨用户/不存在关键词应返回非 nil 空切片: crossUser=%v crossKeyword=%v", crossUser, crossKeyword)
			}
		})
	}
}

// TestMultiDB_ResaleDailyBriefChannelsAndEnabledUsers 验证 00080 日报通知渠道解析与启用用户筛选在三方言下的正确性：
// UserChannelsForUser 只返回启用且绑定的渠道并正确解密配置与回退事件类型，ListEnabledDailyBriefUserIDs 精确匹配 key/value 且按用户升序限量。
func TestMultiDB_ResaleDailyBriefChannelsAndEnabledUsers(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本，避免循环变量复用。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本测试读写使用的上下文。
			ctx := context.Background()
			// userA、userB 是两个真实临时用户，A 绑定渠道并启用日报，B 用于跨用户与筛选对照。
			userA := seedTargetUser(t, target.store, target.name+"_brief_ch_a")
			// userB 是对照用户，用于跨用户绑定拒绝与启用日报筛选对照。
			userB := seedTargetUser(t, target.store, target.name+"_brief_ch_b")
			// cookieA 是用户 A 的测试账号，通知绑定以账号为粒度。
			cookieA := target.name + "-cookie-a"
			if // saveErr 是创建测试账号 Cookie 记录的数据库错误。
			saveErr := target.store.Cookies.Save(ctx, cookieA, "cookie-value", userA); saveErr != nil {
				t.Fatal(saveErr)
			}
			// enabledChannelID 是启用状态的 webhook 通知渠道 ID；createErr 是创建渠道的数据库错误。
			enabledChannelID, createErr := target.store.Notifications.CreateChannel(ctx, &NotificationChannelRow{
				Name: "brief-hook", Type: "webhook", Config: `{"url":"https://example.invalid/hook"}`, EventTypes: `["resale_daily_brief"]`, Enabled: true, UserID: userA,
			})
			if createErr != nil {
				t.Fatal(createErr)
			}
			// disabledChannelID 是停用状态的渠道 ID，绑定后也不应出现在可用渠道列表。
			disabledChannelID, disabledErr := target.store.Notifications.CreateChannel(ctx, &NotificationChannelRow{
				Name: "disabled-hook", Type: "webhook", Config: `{"url":"https://example.invalid/off"}`, Enabled: false, UserID: userA,
			})
			if disabledErr != nil {
				t.Fatal(disabledErr)
			}
			if // bindErr 是把两个渠道绑定到账号 A 的数据库错误。
			bindErr := target.store.Notifications.SetBindings(ctx, cookieA, []int64{enabledChannelID, disabledChannelID}); bindErr != nil {
				t.Fatal(bindErr)
			}
			// channels 是用户 A 当前可用于日报推送的渠道列表，停用渠道应被过滤。
			channels, chanErr := target.store.Notifications.UserChannelsForUser(ctx, userA)
			if chanErr != nil {
				t.Fatal(chanErr)
			}
			if len(channels) != 1 {
				t.Fatalf("只应返回 1 个启用且绑定的渠道，实际 %d: %+v", len(channels), channels)
			}
			// ch 是唯一可用渠道快照，用于核对解密配置、事件类型回退与归属用户。
			ch := channels[0]
			if ch.ID != enabledChannelID || ch.UserID != userA || ch.Type != "webhook" {
				t.Fatalf("渠道身份不符: %+v", ch)
			}
			if ch.Config != `{"url":"https://example.invalid/hook"}` {
				t.Fatalf("渠道配置应解密为明文 JSON，got %q", ch.Config)
			}
			if ch.EventTypes != `["resale_daily_brief"]` {
				t.Fatalf("绑定事件类型为空时应回退渠道自身事件类型，got %q", ch.EventTypes)
			}
			// emptyChannels 是未绑定任何渠道的用户 B 的列表，应为非 nil 空切片。
			emptyChannels, emptyErr := target.store.Notifications.UserChannelsForUser(ctx, userB)
			if emptyErr != nil {
				t.Fatal(emptyErr)
			}
			if emptyChannels == nil || len(emptyChannels) != 0 {
				t.Fatalf("无绑定用户应返回非 nil 空切片: %v", emptyChannels)
			}
			if // disableErr 是停用账号消息通知绑定的数据库错误（三方言 enabled 均为整型，置 0 安全）。
			_, disableErr := target.store.DB.ExecContext(ctx, `UPDATE message_notifications SET enabled=0 WHERE cookie_id=?`, cookieA); disableErr != nil {
				t.Fatal(disableErr)
			}
			// disabledChannels 是绑定被停用后的渠道列表，应为空。
			disabledChannels, disabledChanErr := target.store.Notifications.UserChannelsForUser(ctx, userA)
			if disabledChanErr != nil {
				t.Fatal(disabledChanErr)
			}
			if len(disabledChannels) != 0 {
				t.Fatalf("绑定停用后不应返回渠道: %+v", disabledChannels)
			}
			if // rebindErr 是重新绑定渠道（覆盖式 DELETE+INSERT 恢复 enabled=1）的数据库错误。
			rebindErr := target.store.Notifications.SetBindings(ctx, cookieA, []int64{enabledChannelID}); rebindErr != nil {
				t.Fatal(rebindErr)
			}
			// reboundChannels 是重新绑定后的渠道列表，应恢复 1 个。
			reboundChannels, reboundErr := target.store.Notifications.UserChannelsForUser(ctx, userA)
			if reboundErr != nil {
				t.Fatal(reboundErr)
			}
			if len(reboundChannels) != 1 {
				t.Fatalf("重新绑定后应恢复 1 个渠道，实际 %d", len(reboundChannels))
			}
			if // overrideErr 是覆盖绑定级事件类型的数据库错误，用于验证绑定级优先于渠道级。
			_, overrideErr := target.store.DB.ExecContext(ctx, `UPDATE message_notifications SET event_types=? WHERE cookie_id=? AND channel_id=?`, `["custom_event"]`, cookieA, enabledChannelID); overrideErr != nil {
				t.Fatal(overrideErr)
			}
			// overriddenChannels 是绑定级事件类型覆盖后的渠道列表。
			overriddenChannels, overriddenErr := target.store.Notifications.UserChannelsForUser(ctx, userA)
			if overriddenErr != nil {
				t.Fatal(overriddenErr)
			}
			if len(overriddenChannels) != 1 || overriddenChannels[0].EventTypes != `["custom_event"]` {
				t.Fatalf("绑定级事件类型应覆盖渠道级: %+v", overriddenChannels)
			}
			// foreignChannelID 是用户 B 拥有的渠道 ID；foreignErr 是创建该渠道的数据库错误。
			foreignChannelID, foreignErr := target.store.Notifications.CreateChannel(ctx, &NotificationChannelRow{
				Name: "foreign", Type: "webhook", Config: `{"url":"x"}`, Enabled: true, UserID: userB,
			})
			if foreignErr != nil {
				t.Fatal(foreignErr)
			}
			// bindForeignErr 是把 B 的渠道绑定到 A 账号的错误，契约要求 ErrForbidden 拒绝跨用户绑定。
			bindForeignErr := target.store.Notifications.SetBindings(ctx, cookieA, []int64{foreignChannelID})
			if !errors.Is(bindForeignErr, ErrForbidden) {
				t.Fatalf("跨用户绑定应返回 ErrForbidden，got %v", bindForeignErr)
			}
			// assertEnabledUsers 查询启用日报的用户列表并与期望的升序 ID 序列逐一比对。
			assertEnabledUsers := func(limit int, want ...int64) {
				// got 是当前查询返回的启用日报用户 ID 列表。
				got, queryErr := target.store.UserSettings.ListEnabledDailyBriefUserIDs(ctx, limit)
				if queryErr != nil {
					t.Fatalf("查询启用日报用户失败: %v", queryErr)
				}
				if len(got) != len(want) {
					t.Fatalf("启用日报用户数=%d 期望=%d got=%v", len(got), len(want), got)
				}
				// i 是当前比对的用户序号。
				for i := 0; i < len(want); i++ {
					if got[i] != want[i] {
						t.Fatalf("启用日报用户[%d]=%d 期望=%d", i, got[i], want[i])
					}
				}
			}
			if // setAErr 是写入用户 A 日报启用设置的数据库错误。
			setAErr := target.store.UserSettings.SetForUser(ctx, userA, "resale_daily_brief_enabled", "true"); setAErr != nil {
				t.Fatal(setAErr)
			}
			if // setBErr 是写入用户 B 日报停用设置的数据库错误。
			setBErr := target.store.UserSettings.SetForUser(ctx, userB, "resale_daily_brief_enabled", "false"); setBErr != nil {
				t.Fatal(setBErr)
			}
			assertEnabledUsers(50, userA)
			if // setBTrueErr 是把用户 B 改为启用日报的数据库错误。
			setBTrueErr := target.store.UserSettings.SetForUser(ctx, userB, "resale_daily_brief_enabled", "true"); setBTrueErr != nil {
				t.Fatal(setBTrueErr)
			}
			assertEnabledUsers(50, userA, userB)
			assertEnabledUsers(1, userA)
			assertEnabledUsers(999, userA, userB)
			if // setBFalseErr 是把用户 B 改回停用日报的数据库错误。
			setBFalseErr := target.store.UserSettings.SetForUser(ctx, userB, "resale_daily_brief_enabled", "false"); setBFalseErr != nil {
				t.Fatal(setBFalseErr)
			}
			assertEnabledUsers(50, userA)
			if // setBOtherValErr 是把用户 B 日报设置写成非 "true" 值的数据库错误，验证精确匹配。
			setBOtherValErr := target.store.UserSettings.SetForUser(ctx, userB, "resale_daily_brief_enabled", "1"); setBOtherValErr != nil {
				t.Fatal(setBOtherValErr)
			}
			assertEnabledUsers(50, userA)
			if // setBOtherKeyErr 是给用户 B 写入无关设置键的数据库错误，验证 key 过滤与方言引号正确。
			setBOtherKeyErr := target.store.UserSettings.SetForUser(ctx, userB, "unrelated_key", "true"); setBOtherKeyErr != nil {
				t.Fatal(setBOtherKeyErr)
			}
			assertEnabledUsers(50, userA)
		})
	}
}
