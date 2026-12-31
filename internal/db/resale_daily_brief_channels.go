package db

import (
	"context"
	"strconv"
)

// UserChannelsForUser 查询某本地用户名下所有启用绑定中的启用通知渠道（同一渠道多条绑定会返回多行，调用方按 ID 去重）。
// 结果已按所有者解密 config；没有匹配渠道时返回非 nil 空切片。
func (n *Notifications) UserChannelsForUser(ctx context.Context, userID int64) ([]NotificationChannel, error) {
	// rows 是启用绑定与启用渠道的连接查询游标。
	rows, err := n.DB.QueryContext(ctx,
		`SELECT nc.id, nc.name, nc.type, nc.config, COALESCE(nc.user_id,1),
		        COALESCE(NULLIF(mn.event_types,''), nc.event_types, '')
		 FROM message_notifications mn
		 JOIN cookies c ON c.id=mn.cookie_id
		 JOIN notification_channels nc ON mn.channel_id = nc.id AND nc.user_id=c.user_id
		 WHERE c.user_id=? AND mn.enabled=1 AND nc.enabled=1
		 ORDER BY nc.id, mn.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// out 是待返回的渠道列表，初始化为空切片保证非 nil。
	out := make([]NotificationChannel, 0)
	for rows.Next() {
		// c 是当前扫描出的渠道行（含密文 config）。
		var c NotificationChannel
		// scanErr 保存当前渠道行扫描错误。
		if scanErr := rows.Scan(&c.ID, &c.Name, &c.Type, &c.Config, &c.UserID, &c.EventTypes); scanErr != nil {
			return nil, scanErr
		}
		c.UserID = userID
		// plainConfig、decryptErr 是解密后的渠道配置 JSON 与解密错误。
		plainConfig, decryptErr := n.codec.decrypt("notification-config", strconv.FormatInt(userID, 10), c.Config)
		if decryptErr != nil {
			return nil, decryptErr
		}
		c.Config = plainConfig
		out = append(out, c)
	}
	// rowsErr 保存游标遍历期间的延迟错误。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return out, nil
}
