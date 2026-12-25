package db

import (
	"context"
	"errors"
	"testing"

	"github.com/pressly/goose/v3"
)

// resaleCandidateFloorMigrationVersion 是回收底价迁移（00071）的编号。
const resaleCandidateFloorMigrationVersion = 71

// TestResaleCandidateFloorMigrationAddsColumns 验证回收底价两列落地，且未录入时为零值而不是 NULL。
func TestResaleCandidateFloorMigrationAddsColumns(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// version、versionErr 保存当前迁移版本及读取错误；本测试只关心 00071 已应用，
	// 因此断言下限而不钉死等于，否则后续任何新增迁移都会让这条断言误报失败。
	version, versionErr := goose.GetDBVersion(s.DB)
	if versionErr != nil || version < resaleCandidateFloorMigrationVersion {
		t.Fatalf("迁移版本应不低于 %d: version=%d err=%v", resaleCandidateFloorMigrationVersion, version, versionErr)
	}
	// columns 是回收底价两列的列名；两列都必须落地，否则应用层无处置。
	columns := []string{"resale_floor_cents", "resale_floor_source"}
	// column 是当前待核对的列名。
	for _, column := range columns {
		if !columnExists(t, s.DB, "resale_candidates", column) {
			t.Fatalf("列缺失: resale_candidates.%s", column)
		}
	}
	// userID 是候选归属用户。
	userID := seedResaleUser(t, s, "candidate-floor-columns")
	// id、createErr 保存新候选主键与写入失败原因。
	id, createErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(userID, 100, ""))
	if createErr != nil {
		t.Fatalf("Create: %v", createErr)
	}
	// got、getErr 保存读回的候选与失败原因。
	got, getErr := s.ResaleCandidates.Get(ctx, userID, id)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	// 未录入必须读成零值而不是报错：两列都是 NOT NULL DEFAULT，历史行与新行语义必须一致。
	if got.ResaleFloorCents != 0 || got.ResaleFloorSource != "" {
		t.Fatalf("未录入回收底价必须为零值: %+v", *got)
	}
}

// TestResaleCandidateUpdateResaleFloorRoundTrip 验证窄更新写入回收底价并可原样读回。
func TestResaleCandidateUpdateResaleFloorRoundTrip(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是候选归属用户。
	userID := seedResaleUser(t, s, "candidate-floor-roundtrip")
	// id、createErr 保存新候选主键与写入失败原因。
	id, createErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(userID, 100, ""))
	if createErr != nil {
		t.Fatalf("Create: %v", createErr)
	}
	// floorErr 保存窄更新的失败原因。
	if floorErr := s.ResaleCandidates.UpdateResaleFloor(ctx, userID, id, 12345, "转转询价", 200); floorErr != nil {
		t.Fatalf("UpdateResaleFloor: %v", floorErr)
	}
	// got、getErr 保存读回的候选与失败原因。
	got, getErr := s.ResaleCandidates.Get(ctx, userID, id)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if got.ResaleFloorCents != 12345 || got.ResaleFloorSource != "转转询价" || got.UpdatedAtUnix != 200 {
		t.Fatalf("回收底价未原样落库: %+v", *got)
	}
	// 清空底价：两列必须一起归零，库里不允许留下「没有底价却有来源说明」的记录。
	if floorErr := s.ResaleCandidates.UpdateResaleFloor(ctx, userID, id, 0, "", 300); floorErr != nil {
		t.Fatalf("清空回收底价: %v", floorErr)
	}
	// cleared、clearedErr 保存清空后读回的候选与失败原因。
	cleared, clearedErr := s.ResaleCandidates.Get(ctx, userID, id)
	if clearedErr != nil {
		t.Fatalf("清空后 Get: %v", clearedErr)
	}
	if cleared.ResaleFloorCents != 0 || cleared.ResaleFloorSource != "" {
		t.Fatalf("清空后两列必须归零: %+v", *cleared)
	}
}

// TestResaleCandidateUpdatePreservesResaleFloor 是本批最关键的回归：
// 应用层有三条「Get 完整候选 → 只改几个字段 → 整结构 Update」路径，
// 一旦回收底价两列进入 Update 的 SET 子句，任何一处漏读漏写都会让已录入的底价静默清零且不报错。
// 本测试用真实 SQLite 断言 Update 的 SQL 在结构上就写不到这两列。
func TestResaleCandidateUpdatePreservesResaleFloor(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是候选归属用户。
	userID := seedResaleUser(t, s, "candidate-floor-preserve")
	// id、createErr 保存新候选主键与写入失败原因。
	id, createErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(userID, 100, `{"brand":"索尼"}`))
	if createErr != nil {
		t.Fatalf("Create: %v", createErr)
	}
	// floorErr 保存录入底价的失败原因。
	if floorErr := s.ResaleCandidates.UpdateResaleFloor(ctx, userID, id, 8800, "爱回收参考价", 150); floorErr != nil {
		t.Fatalf("UpdateResaleFloor: %v", floorErr)
	}
	// stale 是模拟「读到底价之后、覆盖写回之前底价已被别处改掉」的整结构写回：
	// 它带着旧的底价值调用 Update，正是筛选写回结论与记录结论两条路径的真实形态。
	stale := ResaleCandidate{
		ID: id, UserID: userID,
		RawText:    "卖家补充：可小刀，280 包邮",
		ParsedJSON: `{"brand":"索尼","ask_price_cents":28000}`,
		Decision:   "watch",
		// 故意传入与库内不一致的底价：Update 必须完全忽略这两列。
		ResaleFloorCents:  1,
		ResaleFloorSource: "不应被写入",
		UpdatedAtUnix:     200,
	}
	// updateErr 保存整结构覆盖写回的失败原因。
	if updateErr := s.ResaleCandidates.Update(ctx, stale); updateErr != nil {
		t.Fatalf("Update: %v", updateErr)
	}
	// got、getErr 保存覆盖写回后读回的候选与失败原因。
	got, getErr := s.ResaleCandidates.Get(ctx, userID, id)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if got.ResaleFloorCents != 8800 || got.ResaleFloorSource != "爱回收参考价" {
		t.Fatalf("整结构覆盖写回不得清空或改写回收底价: %+v", *got)
	}
	// 同时确认 Update 自身该写的字段确实生效，避免测试因为 Update 完全失效而假通过。
	if got.RawText != stale.RawText || got.ParsedJSON != stale.ParsedJSON || got.Decision != "watch" || got.UpdatedAtUnix != 200 {
		t.Fatalf("Update 自身写入未生效: %+v", *got)
	}
}

// TestResaleCandidateUpdateResaleFloorNotFound 验证窄更新对不存在或跨用户的候选一律返回 ErrNotFound。
func TestResaleCandidateUpdateResaleFloorNotFound(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID 是候选归属用户。
	ownerID := seedResaleUser(t, s, "candidate-floor-owner")
	// otherID 是另一个用户，用于验证跨用户更新与读取一律返回 ErrNotFound 且不泄漏候选是否存在。
	otherID := seedResaleUser(t, s, "candidate-floor-other")
	// id、createErr 保存新候选主键与写入失败原因。
	id, createErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(ownerID, 100, ""))
	if createErr != nil {
		t.Fatalf("Create: %v", createErr)
	}
	// cases 是「不存在」与「存在但属于他人」两种必须同为 ErrNotFound 的情形；
	// 两者不区分，避免泄漏他人候选是否存在。
	cases := []struct {
		// name 是子测试名称。
		name string
		// userID 是发起更新的用户。
		userID int64
		// id 是目标候选主键。
		id int64
	}{
		{name: "候选不存在", userID: ownerID, id: 999999},
		{name: "候选属于他人", userID: otherID, id: id},
	}
	// testCase 是当前遍历的情形。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// err 保存窄更新的失败原因。
			err := s.ResaleCandidates.UpdateResaleFloor(ctx, testCase.userID, testCase.id, 500, "来源", 200)
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("必须返回 ErrNotFound: %v", err)
			}
		})
	}
	// 跨用户更新失败后，原候选的底价必须保持未录入，不能被半途改写。
	got, getErr := s.ResaleCandidates.Get(ctx, ownerID, id)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if got.ResaleFloorCents != 0 || got.ResaleFloorSource != "" {
		t.Fatalf("失败的窄更新不得改写底价: %+v", *got)
	}
}
