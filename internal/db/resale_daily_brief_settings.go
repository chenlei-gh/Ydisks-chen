package db

import "context"

// ListEnabledDailyBriefUserIDs 返回开启「每日简报」用户设置（值恰为 "true"）的用户主键，按 user_id 升序且最多 limit 个。
// limit 缺省或 <=0 时取 50，超过 50 时截断为 50；无匹配时返回非 nil 空切片。
func (s *UserSettings) ListEnabledDailyBriefUserIDs(ctx context.Context, limit int) ([]int64, error) {
	// cappedLimit 是钳制到 [1, 50] 的本次查询硬上限。
	cappedLimit := limit
	if cappedLimit <= 0 || cappedLimit > 50 {
		cappedLimit = 50
	}
	// keyColumn 是按方言安全引用的 user_settings.key 列名。
	keyColumn := dialectQuote(s.Dialect, "key")
	// rows 是满足开启条件的用户查询游标。
	rows, err := s.DB.QueryContext(ctx,
		`SELECT user_id FROM user_settings WHERE `+keyColumn+`=? AND value=? ORDER BY user_id ASC LIMIT ?`,
		"resale_daily_brief_enabled", "true", cappedLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// ids 是开启简报的用户主键集合，初始化为空切片保证非 nil。
	ids := make([]int64, 0)
	for rows.Next() {
		// userID 是当前行扫描出的用户主键。
		var userID int64
		// scanErr 保存当前用户主键扫描错误。
		if scanErr := rows.Scan(&userID); scanErr != nil {
			return nil, scanErr
		}
		ids = append(ids, userID)
	}
	// rowsErr 保存游标遍历期间的延迟错误。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return ids, nil
}
