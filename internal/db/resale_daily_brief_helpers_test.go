package db

import (
	"context"
	"fmt"
	"testing"
)

// TestResaleBriefHelperUserChannelsForUser 验证按本地用户聚合启用渠道、解密配置、过滤禁用绑定且不跨用户泄露。
func TestResaleBriefHelperUserChannelsForUser(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试读写上下文。
	ctx := context.Background()
	// ownerID 是渠道归属本地用户主键。
	ownerID := seedResaleUser(t, s, "brief-channel-owner")
	// otherID 是另一本地用户主键，用于验证跨用户隔离。
	otherID := seedResaleUser(t, s, "brief-channel-other")
	// cookieA、cookieB 属于 ownerID；cookieOther 属于 otherID。
	for _, item := range [][2]string{{"brief-cookie-a", "a"}, {"brief-cookie-b", "b"}} {
		// item 是待插入账号的 ID 与占位值。
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO cookies (id,value,user_id) VALUES (?,?,?)`, item[0], "placeholder", ownerID); err != nil {
			t.Fatalf("插入测试账号 %s: %v", item[0], err)
		}
	}
	// 他人账号插入错误直接终止测试。
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO cookies (id,value,user_id) VALUES ('brief-cookie-other','placeholder',?)`, otherID); err != nil {
		t.Fatalf("插入他人账号: %v", err)
	}

	// createChannel 通过正式仓储创建带加密配置的通知渠道并返回自增 ID。
	createChannel := func(name string, enabled bool, userID int64) int64 {
		// chID、chErr 是新建渠道主键及错误。
		chID, chErr := s.Notifications.CreateChannel(ctx, &NotificationChannelRow{
			Name: name, Type: "webhook", Config: fmt.Sprintf(`{"url":"https://example.test/%s","token":"secret-%s"}`, name, name),
			EventTypes: "account_offline", Enabled: enabled, UserID: userID,
		})
		if chErr != nil {
			t.Fatalf("创建渠道 %s: %v", name, chErr)
		}
		return chID
	}
	// chOne 是绑定到两个账号的启用渠道。
	chOne := createChannel("ch-one", true, ownerID)
	// chTwo 是绑定被禁用的启用渠道。
	chTwo := createChannel("ch-two", true, ownerID)
	// chDisabled 是自身禁用的渠道，绑定启用也不应返回。
	chDisabled := createChannel("ch-disabled", false, ownerID)
	_ = createChannel("ch-other-user", true, otherID)

	// bind 为指定账号与渠道写入一条绑定关系；eventTypes 非空时覆盖渠道默认事件类型。
	bind := func(cookieID string, channelID int64, enabled bool, eventTypes string) {
		// 空 eventTypes 写入空字符串触发 COALESCE(NULLIF(...)) 回退到渠道默认事件类型。
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO message_notifications (cookie_id,channel_id,enabled,event_types) VALUES (?,?,?,?)`, cookieID, channelID, boolToInt(enabled), eventTypes); err != nil {
			t.Fatalf("绑定渠道 %d 到 %s: %v", channelID, cookieID, err)
		}
	}
	// chOne 绑定到两个账号（同一渠道返回两行供上层去重），chTwo 绑定禁用，chDisabled 绑定启用，形成多重过滤交叉验证。
	bind("brief-cookie-a", chOne, true, "resale_daily_brief")
	bind("brief-cookie-b", chOne, true, "resale_daily_brief")
	bind("brief-cookie-a", chTwo, false, "")
	bind("brief-cookie-a", chDisabled, true, "")

	// channels、err 是 ownerID 名下聚合出的启用渠道行。
	channels, err := s.Notifications.UserChannelsForUser(ctx, ownerID)
	if err != nil {
		t.Fatalf("UserChannelsForUser: %v", err)
	}
	// 期望 2 行（chOne 被两个启用账号绑定各返回一次，chTwo 绑定禁用、chDisabled 渠道禁用均被排除）。
	if len(channels) != 2 || channels[0].ID != chOne || channels[1].ID != chOne {
		t.Fatalf("启用渠道聚合结果不符: %+v", channels)
	}
	// row 是当前待核对解密结果与归属的渠道行。
	for _, row := range channels {
		if row.UserID != ownerID || row.EventTypes != "resale_daily_brief" {
			t.Fatalf("渠道归属或事件类型不符: %+v", row)
		}
		if row.Config != `{"url":"https://example.test/ch-one","token":"secret-ch-one"}` {
			t.Fatalf("渠道配置未正确解密: %q", row.Config)
		}
	}

	// otherChannels 是他人账号视角，不应看到 ownerID 的渠道；otherID 自己未绑定任何渠道时返回非 nil 空切片。
	otherChannels, err := s.Notifications.UserChannelsForUser(ctx, otherID)
	if err != nil {
		t.Fatalf("查询他人渠道: %v", err)
	}
	if otherChannels == nil || len(otherChannels) != 0 {
		t.Fatalf("无绑定渠道用户应返回非 nil 空切片: %#v", otherChannels)
	}
}

// TestResaleBriefHelperListEnabledDailyBriefUserIDs 验证只按 user_settings 中开启键筛选并受 50 上限截断。
func TestResaleBriefHelperListEnabledDailyBriefUserIDs(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试读写上下文。
	ctx := context.Background()

	// u1、u2 是显式开启简报的用户；u3 值为 false、u4 值非法、u5 未设置，均不应返回。
	u1 := seedResaleUser(t, s, "brief-enabled-1")
	// u2 是第二个显式开启简报的用户。
	u2 := seedResaleUser(t, s, "brief-enabled-2")
	// u3 是设置值为 false 的用户。
	u3 := seedResaleUser(t, s, "brief-enabled-3")
	// u4 是设置值为大写 TRUE（非精确 "true"）的用户。
	u4 := seedResaleUser(t, s, "brief-enabled-4")
	_ = seedResaleUser(t, s, "brief-enabled-5")
	// settings 是待写入各测试用户的设置键值三元组。
	settings := [][3]any{
		{u1, "resale_daily_brief_enabled", "true"},
		{u2, "resale_daily_brief_enabled", "true"},
		{u3, "resale_daily_brief_enabled", "false"},
		{u4, "resale_daily_brief_enabled", "TRUE"},
		{u1, "other_key", "true"},
	}
	// item 是当前待写入的 (userID, key, value) 三元组。
	for _, item := range settings {
		// 写入设置失败视为测试环境错误。
		if err := s.UserSettings.SetForUser(ctx, item[0].(int64), item[1].(string), item[2].(string)); err != nil {
			t.Fatalf("写入用户设置: %v", err)
		}
	}

	// ids、err 是开启简报的用户列表。
	ids, err := s.UserSettings.ListEnabledDailyBriefUserIDs(ctx, 50)
	if err != nil {
		t.Fatalf("ListEnabledDailyBriefUserIDs: %v", err)
	}
	if len(ids) != 2 || ids[0] != u1 || ids[1] != u2 {
		t.Fatalf("开启简报用户筛选不符: %v", ids)
	}
	// limited 验证 limit=1 时只返回升序第一个用户。
	limited, err := s.UserSettings.ListEnabledDailyBriefUserIDs(ctx, 1)
	if err != nil || len(limited) != 1 || limited[0] != u1 {
		t.Fatalf("limit 截断不符: %v err=%v", limited, err)
	}

	// 批量补足 60 个开启简报的用户，验证 limit<=0 与 limit>50 都硬截到 50。
	for i := 0; i < 60; i++ {
		// uid 是新建测试用户主键。
		uid := seedResaleUser(t, s, fmt.Sprintf("brief-bulk-%02d", i))
		// 批量开启设置写入失败视为测试环境错误。
		if err := s.UserSettings.SetForUser(ctx, uid, "resale_daily_brief_enabled", "true"); err != nil {
			t.Fatalf("批量写入开启设置: %v", err)
		}
	}
	// defaultLimited 对应 limit<=0 的默认上限。
	defaultLimited, err := s.UserSettings.ListEnabledDailyBriefUserIDs(ctx, 0)
	if err != nil || len(defaultLimited) != 50 {
		t.Fatalf("limit<=0 应截为 50: len=%d err=%v", len(defaultLimited), err)
	}
	// overLimited 对应 limit>50 的硬上限。
	overLimited, err := s.UserSettings.ListEnabledDailyBriefUserIDs(ctx, 999)
	if err != nil || len(overLimited) != 50 {
		t.Fatalf("limit>50 应截为 50: len=%d err=%v", len(overLimited), err)
	}
}
