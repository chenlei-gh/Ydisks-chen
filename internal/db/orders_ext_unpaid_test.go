package db

import (
	"context"
	"testing"
)

// unpaidOrderFixture 描述一笔待写入的订单夹具事实，字段与 OrderUpsertOpts 中本组测试用到的部分一一对应。
type unpaidOrderFixture struct {
	// orderID 是订单平台标识，测试库内唯一。
	orderID string
	// buyerID 是买家标识；允许带 @goofish 后缀，用于验证裸值与带后缀值的双值匹配。
	buyerID string
	// itemID 是商品标识，用于验证同一买家跨商品不串单。
	itemID string
	// status 是写入订单表的原始状态取值；只有未付款集合内的取值才应被候选查询命中。
	status string
	// createdAt 是订单创建时间文本，用于验证候选按时间倒序返回。
	createdAt string
}

// insertUnpaidOrderFixture 按夹具写入一笔订单；写入失败时后续断言没有意义，直接终止测试。
// s 是已完成全量迁移的临时库；cookieID 是订单归属账号，必须已存在于 cookies 表。
func insertUnpaidOrderFixture(t *testing.T, s *Store, cookieID string, fixture unpaidOrderFixture) {
	t.Helper()
	// upsertErr 是订单写入错误；夹具写不进去时测试无法证明目标分支。
	upsertErr := s.Orders.Upsert(context.Background(), fixture.orderID, OrderUpsertOpts{
		CookieID:    cookieID,
		BuyerID:     fixture.buyerID,
		ItemID:      fixture.itemID,
		OrderStatus: fixture.status,
		CreatedAt:   fixture.createdAt,
		Quantity:    "1",
	})
	if upsertErr != nil {
		t.Fatalf("写入订单夹具 %s 失败: %v", fixture.orderID, upsertErr)
	}
}

// unpaidOrderIDs 把候选列表折叠成订单号集合，便于在不依赖返回顺序时断言「全部返回」。
// rows 是候选查询结果；返回值是订单号到存在标记的映射。
func unpaidOrderIDs(rows []OrderRow) map[string]bool {
	// ids 保存候选订单号；用集合而非切片比较，避免把实现细节的排序稳定性当成契约。
	ids := make(map[string]bool, len(rows))
	// row 是当前遍历到的一条候选订单。
	for _, row := range rows {
		ids[row.OrderID] = true
	}
	return ids
}

// TestFindUnpaidByBuyerAndItemMatchesBareAndSuffixedBuyerID 验证买家标识同时按裸值与带 @goofish 后缀两种存量写法匹配。
// 库内两种写法并存，候选查询漏掉任何一种都会让反向改价找不到已拍下的订单。
func TestFindUnpaidByBuyerAndItemMatchesBareAndSuffixedBuyerID(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是候选查询共用的上下文。
	ctx := context.Background()
	// _, cookieID 是账号夹具；账号必须先存在，订单外键才允许写入。
	_, cookieID := seedAccount(t, s)
	insertUnpaidOrderFixture(t, s, cookieID, unpaidOrderFixture{orderID: "bare-order", buyerID: "buyer-1", itemID: "item-1", status: "processing", createdAt: "2026-01-01 10:00:00"})
	insertUnpaidOrderFixture(t, s, cookieID, unpaidOrderFixture{orderID: "suffixed-order", buyerID: "buyer-1@goofish", itemID: "item-1", status: "processing", createdAt: "2026-01-01 11:00:00"})

	// cases 覆盖用裸值查询、用带后缀值查询两种入参写法；两者都必须命中全部两笔订单。
	cases := []struct {
		// name 是用例名称。
		name string
		// buyerID 是传入候选查询的买家标识。
		buyerID string
	}{
		{"裸值入参", "buyer-1"},
		{"带后缀入参", "buyer-1@goofish"},
		{"带空白入参", "  buyer-1  "},
	}
	// testCase 是当前待验证的买家标识写法。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// rows、queryErr 是候选查询结果与数据库错误。
			rows, queryErr := s.Orders.FindUnpaidByBuyerAndItem(ctx, cookieID, testCase.buyerID, "item-1")
			if queryErr != nil {
				t.Fatalf("候选查询失败: %v", queryErr)
			}
			if len(rows) != 2 {
				t.Fatalf("候选笔数=%d，期望 2（裸值与带后缀值都应命中）: %+v", len(rows), rows)
			}
			// ids 是候选订单号集合；两笔订单都必须出现在结果里。
			ids := unpaidOrderIDs(rows)
			if !ids["bare-order"] || !ids["suffixed-order"] {
				t.Fatalf("候选缺少订单: %+v", ids)
			}
		})
	}
}

// TestFindUnpaidByBuyerAndItemReturnsAllCandidates 验证候选查询不做任何截断，多笔未付款订单必须全部返回。
// 由仓储替调用方猜单会把改价打到错误订单上，因此截断必须在应用层判歧义而不是在数据层丢弃。
func TestFindUnpaidByBuyerAndItemReturnsAllCandidates(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是候选查询共用的上下文。
	ctx := context.Background()
	// _, cookieID 是账号夹具。
	_, cookieID := seedAccount(t, s)
	// fixtures 是三笔同买家同商品的未付款订单；数量刻意超过一笔，证明查询没有 LIMIT 1。
	fixtures := []unpaidOrderFixture{
		{orderID: "multi-1", buyerID: "buyer-2", itemID: "item-2", status: "processing", createdAt: "2026-01-02 09:00:00"},
		{orderID: "multi-2", buyerID: "buyer-2", itemID: "item-2", status: "1", createdAt: "2026-01-02 10:00:00"},
		{orderID: "multi-3", buyerID: "buyer-2@goofish", itemID: "item-2", status: "processing", createdAt: "2026-01-02 11:00:00"},
	}
	// fixture 是当前待写入的一笔订单夹具。
	for _, fixture := range fixtures {
		insertUnpaidOrderFixture(t, s, cookieID, fixture)
	}

	// rows、queryErr 是候选查询结果与数据库错误。
	rows, queryErr := s.Orders.FindUnpaidByBuyerAndItem(ctx, cookieID, "buyer-2", "item-2")
	if queryErr != nil {
		t.Fatalf("候选查询失败: %v", queryErr)
	}
	if len(rows) != len(fixtures) {
		t.Fatalf("候选笔数=%d，期望 %d（不得截断候选）: %+v", len(rows), len(fixtures), rows)
	}
	// ids 是候选订单号集合；三笔订单都必须出现。
	ids := unpaidOrderIDs(rows)
	// fixture 是当前待核对的订单夹具。
	for _, fixture := range fixtures {
		if !ids[fixture.orderID] {
			t.Fatalf("候选缺少订单 %s: %+v", fixture.orderID, ids)
		}
	}
}

// TestFindUnpaidByBuyerAndItemOnlyMatchesUnpaidStatuses 验证候选查询只命中未付款存量取值，已付款及之后阶段一律排除。
// 反向改价只对平台尚未收款的订单有意义，命中已付款订单等于把改价请求打到平台不会接受的阶段。
func TestFindUnpaidByBuyerAndItemOnlyMatchesUnpaidStatuses(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是候选查询共用的上下文。
	ctx := context.Background()
	// _, cookieID 是账号夹具。
	_, cookieID := seedAccount(t, s)
	// statuses 是本用例覆盖的全部订单状态原值；前两个属于未付款集合，其余都必须被排除。
	statuses := []string{"processing", "1", "pending_ship", "paid", "2", "pending_delivery", "shipped", "completed", "cancelled", "unknown"}
	// status 是当前待写入的订单状态原值。
	for _, status := range statuses {
		insertUnpaidOrderFixture(t, s, cookieID, unpaidOrderFixture{
			orderID:   "status-" + status,
			buyerID:   "buyer-3",
			itemID:    "item-3",
			status:    status,
			createdAt: "2026-01-03 10:00:00",
		})
	}

	// rows、queryErr 是候选查询结果与数据库错误。
	rows, queryErr := s.Orders.FindUnpaidByBuyerAndItem(ctx, cookieID, "buyer-3", "item-3")
	if queryErr != nil {
		t.Fatalf("候选查询失败: %v", queryErr)
	}
	// ids 是候选订单号集合；只有两个未付款取值对应的订单应该出现。
	ids := unpaidOrderIDs(rows)
	if len(ids) != 2 || !ids["status-processing"] || !ids["status-1"] {
		t.Fatalf("未付款状态集合匹配异常: %+v", ids)
	}
}

// TestFindUnpaidByBuyerAndItemExcludesSoftDeleted 验证软删除订单不进入候选。
// 软删除表示订单已从平台完整同步中消失，把它当候选会把改价请求打到平台已不存在的订单上。
func TestFindUnpaidByBuyerAndItemExcludesSoftDeleted(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是候选查询与软删除共用的上下文。
	ctx := context.Background()
	// _, cookieID 是账号夹具。
	_, cookieID := seedAccount(t, s)
	insertUnpaidOrderFixture(t, s, cookieID, unpaidOrderFixture{orderID: "alive-order", buyerID: "buyer-4", itemID: "item-4", status: "processing", createdAt: "2026-01-04 10:00:00"})
	insertUnpaidOrderFixture(t, s, cookieID, unpaidOrderFixture{orderID: "deleted-order", buyerID: "buyer-4", itemID: "item-4", status: "processing", createdAt: "2026-01-04 11:00:00"})
	// deleted、deleteErr 是软删除结果与数据库错误；未被软删除说明夹具没有生效。
	deleted, deleteErr := s.Orders.SoftDelete(ctx, "deleted-order")
	if deleteErr != nil || !deleted {
		t.Fatalf("软删除夹具未生效: deleted=%v err=%v", deleted, deleteErr)
	}

	// rows、queryErr 是候选查询结果与数据库错误。
	rows, queryErr := s.Orders.FindUnpaidByBuyerAndItem(ctx, cookieID, "buyer-4", "item-4")
	if queryErr != nil {
		t.Fatalf("候选查询失败: %v", queryErr)
	}
	if len(rows) != 1 || rows[0].OrderID != "alive-order" {
		t.Fatalf("软删除订单不应进入候选: %+v", rows)
	}
}

// TestFindUnpaidByBuyerAndItemScopesByAccountAndItem 验证候选按账号与商品双重隔离，同一买家在不同账号或不同商品下的订单互不串单。
func TestFindUnpaidByBuyerAndItemScopesByAccountAndItem(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是账号创建与候选查询共用的上下文。
	ctx := context.Background()
	// adminID、cookieID 是账号夹具。
	adminID, cookieID := seedAccount(t, s)
	// otherCookieErr 是第二个账号的写入错误；它必须存在，否则跨账号隔离断言没有对照物。
	otherCookieErr := s.Cookies.Save(ctx, "acc2", "cv=other", adminID)
	if otherCookieErr != nil {
		t.Fatalf("写入第二个账号失败: %v", otherCookieErr)
	}
	insertUnpaidOrderFixture(t, s, cookieID, unpaidOrderFixture{orderID: "target-order", buyerID: "buyer-5", itemID: "item-5", status: "processing", createdAt: "2026-01-05 10:00:00"})
	insertUnpaidOrderFixture(t, s, cookieID, unpaidOrderFixture{orderID: "other-item-order", buyerID: "buyer-5", itemID: "item-6", status: "processing", createdAt: "2026-01-05 11:00:00"})
	insertUnpaidOrderFixture(t, s, "acc2", unpaidOrderFixture{orderID: "other-account-order", buyerID: "buyer-5", itemID: "item-5", status: "processing", createdAt: "2026-01-05 12:00:00"})

	// rows、queryErr 是候选查询结果与数据库错误。
	rows, queryErr := s.Orders.FindUnpaidByBuyerAndItem(ctx, cookieID, "buyer-5", "item-5")
	if queryErr != nil {
		t.Fatalf("候选查询失败: %v", queryErr)
	}
	if len(rows) != 1 || rows[0].OrderID != "target-order" {
		t.Fatalf("账号或商品隔离失效: %+v", rows)
	}
}

// TestFindUnpaidByBuyerAndItemReturnsEmptySliceWithoutCandidates 验证没有候选与入参为空白时都返回空切片而不是 nil。
// 调用方需要区分「无候选」与「查询失败」，nil 会让这层区分在序列化或长度判断时丢失。
func TestFindUnpaidByBuyerAndItemReturnsEmptySliceWithoutCandidates(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是候选查询共用的上下文。
	ctx := context.Background()
	// _, cookieID 是账号夹具。
	_, cookieID := seedAccount(t, s)
	insertUnpaidOrderFixture(t, s, cookieID, unpaidOrderFixture{orderID: "only-order", buyerID: "buyer-6", itemID: "item-6", status: "processing", createdAt: "2026-01-06 10:00:00"})

	// cases 覆盖「有数据但条件不匹配」与「三个入参分别为空白」两类空结果来源。
	cases := []struct {
		// name 是用例名称。
		name string
		// cookieID、buyerID、itemID 是传入候选查询的三个条件。
		cookieID, buyerID, itemID string
	}{
		{"买家不匹配", cookieID, "unknown-buyer", "item-6"},
		{"商品不匹配", cookieID, "buyer-6", "unknown-item"},
		{"账号为空白", "  ", "buyer-6", "item-6"},
		{"买家为空白", cookieID, "  ", "item-6"},
		{"商品为空白", cookieID, "buyer-6", "  "},
		{"买家只有后缀", cookieID, "@goofish", "item-6"},
	}
	// testCase 是当前待验证的空结果来源。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// rows、queryErr 是候选查询结果与数据库错误。
			rows, queryErr := s.Orders.FindUnpaidByBuyerAndItem(ctx, testCase.cookieID, testCase.buyerID, testCase.itemID)
			if queryErr != nil {
				t.Fatalf("空候选不应报错: %v", queryErr)
			}
			if rows == nil {
				t.Fatal("空候选应返回空切片而不是 nil")
			}
			if len(rows) != 0 {
				t.Fatalf("空候选不应返回任何订单: %+v", rows)
			}
		})
	}
}

// TestFindUnpaidByBuyerAndItemOrdersByCreatedAtDesc 验证候选按创建时间倒序返回，同秒时按订单号倒序保证稳定次序。
// 应用层只取唯一候选，但稳定次序让日志与人工核对时的候选展示可复现。
func TestFindUnpaidByBuyerAndItemOrdersByCreatedAtDesc(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是候选查询共用的上下文。
	ctx := context.Background()
	// _, cookieID 是账号夹具。
	_, cookieID := seedAccount(t, s)
	insertUnpaidOrderFixture(t, s, cookieID, unpaidOrderFixture{orderID: "order-a", buyerID: "buyer-7", itemID: "item-7", status: "processing", createdAt: "2026-01-07 09:00:00"})
	insertUnpaidOrderFixture(t, s, cookieID, unpaidOrderFixture{orderID: "order-b", buyerID: "buyer-7", itemID: "item-7", status: "processing", createdAt: "2026-01-07 11:00:00"})
	insertUnpaidOrderFixture(t, s, cookieID, unpaidOrderFixture{orderID: "order-c", buyerID: "buyer-7", itemID: "item-7", status: "processing", createdAt: "2026-01-07 11:00:00"})

	// rows、queryErr 是候选查询结果与数据库错误。
	rows, queryErr := s.Orders.FindUnpaidByBuyerAndItem(ctx, cookieID, "buyer-7", "item-7")
	if queryErr != nil {
		t.Fatalf("候选查询失败: %v", queryErr)
	}
	if len(rows) != 3 {
		t.Fatalf("候选笔数=%d，期望 3: %+v", len(rows), rows)
	}
	// wantOrderIDs 是期望的稳定次序：先按创建时间倒序，同秒按订单号倒序。
	wantOrderIDs := []string{"order-c", "order-b", "order-a"}
	// index 是当前核对到的候选序号。
	for index, wantOrderID := range wantOrderIDs {
		if rows[index].OrderID != wantOrderID {
			t.Fatalf("候选次序异常：第 %d 笔=%s，期望 %s", index, rows[index].OrderID, wantOrderID)
		}
	}
}

// TestUnpaidOrderStatusSQLListMatchesConstant 验证未付款 SQL 字面量列表与常量定义同源，不含任何用户输入。
func TestUnpaidOrderStatusSQLListMatchesConstant(t *testing.T) {
	// got 是展开后的 SQL 字面量列表。
	got := unpaidOrderStatusSQLList()
	if got != "('processing','1')" {
		t.Fatalf("未付款状态列表=%q，期望 ('processing','1')", got)
	}
	// status 是未付款常量中的一个取值；列表必须完整覆盖常量，避免常量新增取值后查询漏掉。
	for _, status := range unpaidOrderStatuses {
		if !containsSQLLiteral(got, status) {
			t.Fatalf("未付款状态列表缺少取值 %q: %q", status, got)
		}
	}
}

// containsSQLLiteral 判断 SQL 字面量列表中是否包含指定取值；list 是带括号的列表，value 是待查找的取值。
func containsSQLLiteral(list, value string) bool {
	// quoted 是加单引号后的取值，与列表生成方式保持一致。
	quoted := "'" + value + "'"
	// index 是取值在列表中的位置；小于零表示不存在。
	index := -1
	// offset 是当前查找起点。
	for offset := 0; offset+len(quoted) <= len(list); offset++ {
		if list[offset:offset+len(quoted)] == quoted {
			index = offset
			break
		}
	}
	return index >= 0
}
