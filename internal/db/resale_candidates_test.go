package db

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/pressly/goose/v3"
)

// sampleResaleCandidate 返回一条字段齐全的选品池候选，便于逐字段核对读写一致性。
// userID、createdAtUnix 与 parsedJSON 由调用方指定，其余字段使用固定占位值；原文故意带中文与标点，
// 用于确认长文本按 UTF-8 原样往返而不是被截断或转义。
func sampleResaleCandidate(userID, createdAtUnix int64, parsedJSON string) ResaleCandidate {
	return ResaleCandidate{
		UserID:        userID,
		RawText:       "卖家原话：索尼 WH-1000XM4，九九新，箱说全，300 包邮",
		ParsedJSON:    parsedJSON,
		Decision:      "",
		CreatedAtUnix: createdAtUnix,
		UpdatedAtUnix: createdAtUnix,
	}
}

// resaleCandidateIndexExists 判断 SQLite 库中是否存在指定名称的索引；供迁移升级与回滚两个方向断言。
func resaleCandidateIndexExists(t *testing.T, db *sql.DB, indexName string) bool {
	t.Helper()
	// name 保存查询到的索引名；查询无行时表示索引不存在。
	var name string
	// err 保存索引查询错误；查不到索引不是测试失败，由调用方断言。
	err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name=?`, indexName).Scan(&name)
	if err != nil {
		return false
	}
	return name == indexName
}

// resaleCandidateMigrationVersion 是选品池候选迁移（00067）的编号；回滚与重升级都围绕该编号精确操作。
const resaleCandidateMigrationVersion = 67

// TestResaleCandidateMigrationUpDown 验证选品池候选迁移可执行、可干净回滚并能重新升级到最新版本。
func TestResaleCandidateMigrationUpDown(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// version、versionErr 保存当前迁移版本及读取错误；本测试只关心 00067 已应用，
	// 因此断言下限而不钉死等于，否则后续任何新增迁移都会让这条断言误报失败。
	version, versionErr := goose.GetDBVersion(s.DB)
	if versionErr != nil || version < resaleCandidateMigrationVersion {
		t.Fatalf("迁移版本应不低于 %d: version=%d err=%v", resaleCandidateMigrationVersion, version, versionErr)
	}

	// columns 是选品池候选表必须落地的全部列名。
	columns := []string{"id", "user_id", "raw_text", "parsed_json", "decision", "created_at_unix", "updated_at_unix"}
	// column 是当前待核对的列名。
	for _, column := range columns {
		if !columnExists(t, s.DB, "resale_candidates", column) {
			t.Fatalf("列缺失: resale_candidates.%s", column)
		}
	}
	// indexName 是本迁移创建的唯一索引名。
	indexName := "idx_resale_candidates_user_created"
	if !resaleCandidateIndexExists(t, s.DB, indexName) {
		t.Fatalf("索引缺失: %s", indexName)
	}

	// dialectErr 保存 Goose 方言设置错误；回滚与重新升级都通过 Goose 直接操作迁移目录。
	if dialectErr := goose.SetDialect("sqlite3"); dialectErr != nil {
		t.Fatalf("set goose dialect: %v", dialectErr)
	}
	goose.SetBaseFS(migrationsFS)
	// downErr 保存回滚到 00067 之前一个版本的错误。
	if downErr := goose.DownTo(s.DB, "migrations/sqlite", resaleCandidateMigrationVersion-1); downErr != nil {
		t.Fatalf("down 00067: %v", downErr)
	}
	if tableExists(t, s.DB, "resale_candidates") {
		t.Fatal("回滚后选品池候选表应被删除")
	}
	if resaleCandidateIndexExists(t, s.DB, indexName) {
		t.Fatalf("回滚后索引应被删除: %s", indexName)
	}

	// upErr 保存重新升级到 00067 的错误。
	if upErr := goose.UpTo(s.DB, "migrations/sqlite", resaleCandidateMigrationVersion); upErr != nil {
		t.Fatalf("up 00067: %v", upErr)
	}
	if !tableExists(t, s.DB, "resale_candidates") {
		t.Fatal("重新升级后选品池候选表应存在")
	}
	// column 是重新升级后待核对的列名。
	for _, column := range columns {
		if !columnExists(t, s.DB, "resale_candidates", column) {
			t.Fatalf("重新升级后列缺失: resale_candidates.%s", column)
		}
	}
	if !resaleCandidateIndexExists(t, s.DB, indexName) {
		t.Fatalf("重新升级后索引缺失: %s", indexName)
	}
}

// TestResaleCandidateCRUDRoundTrip 验证候选写入、读取、更新与删除的逐字段一致性。
func TestResaleCandidateCRUDRoundTrip(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是候选归属用户。
	userID := seedResaleUser(t, s, "candidate-crud")
	// parsedJSON 是含中文与转义字符的解析结果文本，用于确认本层不做任何编解码改写。
	parsedJSON := `{"category":"数码","brand":"索尼","ask_price_cents":30000,"notes":["成色待核对"]}`
	// want 是本次写入的候选。
	want := sampleResaleCandidate(userID, 1700000100, parsedJSON)

	// id、createErr 保存新候选主键与写入失败原因。
	id, createErr := s.ResaleCandidates.Create(ctx, want)
	if createErr != nil || id <= 0 {
		t.Fatalf("Create: id=%d err=%v", id, createErr)
	}

	// got、getErr 保存读回的候选与失败原因。
	got, getErr := s.ResaleCandidates.Get(ctx, userID, id)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if got.ID != id || got.UserID != userID || got.RawText != want.RawText || got.ParsedJSON != parsedJSON ||
		got.Decision != want.Decision || got.CreatedAtUnix != want.CreatedAtUnix || got.UpdatedAtUnix != want.UpdatedAtUnix {
		t.Fatalf("读回值与写入值不一致:\n got=%+v\nwant=%+v", *got, want)
	}

	// updated 是覆盖正文、解析结果与结论后的候选；创建时间必须保持不变。
	updated := *got
	updated.RawText = "卖家补充：可小刀，280 包邮"
	updated.ParsedJSON = `{"category":"数码","ask_price_cents":28000}`
	updated.Decision = "watch"
	updated.UpdatedAtUnix = 1700000200
	// updateErr 保存覆盖写入的失败原因。
	if updateErr := s.ResaleCandidates.Update(ctx, updated); updateErr != nil {
		t.Fatalf("Update: %v", updateErr)
	}
	// afterUpdate、afterUpdateErr 保存更新后读回的候选与失败原因。
	afterUpdate, afterUpdateErr := s.ResaleCandidates.Get(ctx, userID, id)
	if afterUpdateErr != nil {
		t.Fatalf("更新后 Get: %v", afterUpdateErr)
	}
	if afterUpdate.RawText != updated.RawText || afterUpdate.ParsedJSON != updated.ParsedJSON ||
		afterUpdate.Decision != "watch" || afterUpdate.UpdatedAtUnix != 1700000200 {
		t.Fatalf("更新未生效: %+v", *afterUpdate)
	}
	if afterUpdate.CreatedAtUnix != want.CreatedAtUnix {
		t.Fatalf("创建时间不得被覆盖: got=%d want=%d", afterUpdate.CreatedAtUnix, want.CreatedAtUnix)
	}

	// deleteErr 保存删除失败原因。
	if deleteErr := s.ResaleCandidates.Delete(ctx, userID, id); deleteErr != nil {
		t.Fatalf("Delete: %v", deleteErr)
	}
	// _, goneErr 保存删除后的读取失败原因；必须命中 ErrNotFound。
	_, goneErr := s.ResaleCandidates.Get(ctx, userID, id)
	if !errors.Is(goneErr, ErrNotFound) {
		t.Fatalf("删除后必须不可读: %v", goneErr)
	}
}

// TestResaleCandidateParsedJSONRoundTrip 验证解析结果文本按原样往返：空串、纯文本与含转义的 JSON 都不被改写。
// 空串是「尚未解析或解析失败」的合法状态，绝不能被读成 "null" 或 "{}"。
func TestResaleCandidateParsedJSONRoundTrip(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是候选归属用户。
	userID := seedResaleUser(t, s, "candidate-parsed")

	// payloads 是本用例覆盖的解析结果文本形态：未解析空串、空对象、含中文与转义引号的完整 JSON、非 JSON 的降级文本。
	payloads := []string{"", "{}", `{"brand":"索尼","note":"他说\"九九新\""}`, "AI 解析失败：模型不可用"}
	// payload 是当前待核对的解析结果文本。
	for _, payload := range payloads {
		// id、createErr 保存新候选主键与写入失败原因。
		id, createErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(userID, 100, payload))
		if createErr != nil {
			t.Fatalf("Create(payload=%q): %v", payload, createErr)
		}
		// got、getErr 保存读回的候选与失败原因。
		got, getErr := s.ResaleCandidates.Get(ctx, userID, id)
		if getErr != nil {
			t.Fatalf("Get(payload=%q): %v", payload, getErr)
		}
		if got.ParsedJSON != payload {
			t.Fatalf("解析结果文本必须原样往返: got=%q want=%q", got.ParsedJSON, payload)
		}
	}
}

// TestResaleCandidateIsolatesUsers 验证候选按用户隔离：A 读不到、改不了、删不掉 B 的候选。
func TestResaleCandidateIsolatesUsers(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、otherID 是两条互不相干的归属用户。
	ownerID, otherID := seedResaleUser(t, s, "candidate-owner"), seedResaleUser(t, s, "candidate-other")
	// ownerCandidateID、ownerErr 保存归属用户的候选主键与写入失败原因。
	ownerCandidateID, ownerErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(ownerID, 100, "{}"))
	// otherCandidateID、otherErr 保存另一用户的候选主键与写入失败原因。
	otherCandidateID, otherErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(otherID, 200, "{}"))
	if ownerErr != nil || otherErr != nil {
		t.Fatalf("写入候选: owner=%v other=%v", ownerErr, otherErr)
	}

	// ownerList、ownerListErr 保存归属用户的列表与失败原因。
	ownerList, ownerListErr := s.ResaleCandidates.List(ctx, ownerID)
	// otherList、otherListErr 保存另一用户的列表与失败原因。
	otherList, otherListErr := s.ResaleCandidates.List(ctx, otherID)
	if ownerListErr != nil || otherListErr != nil {
		t.Fatalf("读取列表: owner=%v other=%v", ownerListErr, otherListErr)
	}
	if len(ownerList) != 1 || ownerList[0].ID != ownerCandidateID || ownerList[0].UserID != ownerID {
		t.Fatalf("归属用户列表异常: %+v", ownerList)
	}
	if len(otherList) != 1 || otherList[0].ID != otherCandidateID || otherList[0].UserID != otherID {
		t.Fatalf("另一用户列表异常: %+v", otherList)
	}

	// _, foreignGetErr 保存跨用户读取的失败原因；必须命中 ErrNotFound。
	_, foreignGetErr := s.ResaleCandidates.Get(ctx, otherID, ownerCandidateID)
	if !errors.Is(foreignGetErr, ErrNotFound) {
		t.Fatalf("跨用户读取必须返回 ErrNotFound: %v", foreignGetErr)
	}

	// hijack 是把归属用户改成他人的越权写入；Update 以 id AND user_id 为条件，必须拒绝。
	hijack := sampleResaleCandidate(otherID, 100, "{}")
	hijack.ID = ownerCandidateID
	hijack.Decision = "buy"
	// hijackErr 保存越权更新的失败原因；必须命中 ErrNotFound。
	hijackErr := s.ResaleCandidates.Update(ctx, hijack)
	if !errors.Is(hijackErr, ErrNotFound) {
		t.Fatalf("跨用户更新必须返回 ErrNotFound: %v", hijackErr)
	}
	// stillOwned、stillOwnedErr 保存越权尝试之后归属用户的候选，用于确认原文未被改写。
	stillOwned, stillOwnedErr := s.ResaleCandidates.Get(ctx, ownerID, ownerCandidateID)
	if stillOwnedErr != nil || stillOwned.Decision != "" || stillOwned.UserID != ownerID {
		t.Fatalf("越权更新不得改动他人候选: %+v err=%v", stillOwned, stillOwnedErr)
	}

	// foreignDeleteErr 保存跨用户删除的失败原因；必须命中 ErrNotFound。
	foreignDeleteErr := s.ResaleCandidates.Delete(ctx, otherID, ownerCandidateID)
	if !errors.Is(foreignDeleteErr, ErrNotFound) {
		t.Fatalf("跨用户删除必须返回 ErrNotFound: %v", foreignDeleteErr)
	}
	// _, surviveErr 保存删除尝试之后的读取失败原因；归属用户的候选必须仍在。
	if _, surviveErr := s.ResaleCandidates.Get(ctx, ownerID, ownerCandidateID); surviveErr != nil {
		t.Fatalf("跨用户删除不得删掉他人候选: %v", surviveErr)
	}
}

// TestResaleCandidateUpdateAndDeleteNotFound 验证对不存在或不属于该用户的候选，Update 与 Delete 都返回 ErrNotFound。
func TestResaleCandidateUpdateAndDeleteNotFound(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是候选归属用户。
	userID := seedResaleUser(t, s, "candidate-notfound")
	// existingID、existingErr 保存一条真实存在的候选主键与写入失败原因。
	existingID, existingErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(userID, 100, "{}"))
	if existingErr != nil {
		t.Fatalf("写入候选: %v", existingErr)
	}

	// missing 是不存在的候选；updateMissingErr、deleteMissingErr 分别保存更新与删除的失败原因。
	missing := sampleResaleCandidate(userID, 100, "{}")
	missing.ID = 999999
	// updateMissingErr 保存更新不存在候选的失败原因。
	updateMissingErr := s.ResaleCandidates.Update(ctx, missing)
	// deleteMissingErr 保存删除不存在候选的失败原因。
	deleteMissingErr := s.ResaleCandidates.Delete(ctx, userID, 999999)
	// wrongOwner 是主键存在但归属用户写错的更新；Update 以 id AND user_id 为条件，必须按不存在处理。
	wrongOwner := sampleResaleCandidate(userID+1000, 100, "{}")
	wrongOwner.ID = existingID
	// wrongOwnerErr 保存错归属更新的失败原因。
	wrongOwnerErr := s.ResaleCandidates.Update(ctx, wrongOwner)
	if !errors.Is(updateMissingErr, ErrNotFound) || !errors.Is(deleteMissingErr, ErrNotFound) || !errors.Is(wrongOwnerErr, ErrNotFound) {
		t.Fatalf("不存在或错归属必须返回 ErrNotFound: update=%v delete=%v wrongOwner=%v", updateMissingErr, deleteMissingErr, wrongOwnerErr)
	}
	// _, surviveErr 保存失败操作之后的读取失败原因；真实候选必须未被删除。
	if _, surviveErr := s.ResaleCandidates.Get(ctx, userID, existingID); surviveErr != nil {
		t.Fatalf("失败的删除不得影响已存在候选: %v", surviveErr)
	}
}

// TestResaleCandidateListOrdersAndTruncates 验证列表按创建时间倒序、同秒按主键倒序，并在超过硬上限时截断。
func TestResaleCandidateListOrdersAndTruncates(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是候选归属用户。
	userID := seedResaleUser(t, s, "candidate-order")

	// 以下三条候选创建时间完全相同、写入顺序即主键顺序，用于验证同秒时按主键倒序的稳定次序。
	// olderID、olderErr 保存最早写入的那条候选主键与写入失败原因。
	olderID, olderErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(userID, 100, "{}"))
	// middleID、middleErr 保存第二条候选主键与写入失败原因。
	middleID, middleErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(userID, 100, "{}"))
	// newerID、newerErr 保存第三条候选主键与写入失败原因。
	newerID, newerErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(userID, 100, "{}"))
	if olderErr != nil || middleErr != nil || newerErr != nil {
		t.Fatalf("写入同秒候选: %v %v %v", olderErr, middleErr, newerErr)
	}
	// latestID、latestErr 保存创建时间更晚的一条候选主键与写入失败原因。
	latestID, latestErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(userID, 200, "{}"))
	if latestErr != nil {
		t.Fatalf("写入最新候选: %v", latestErr)
	}

	// ordered、orderedErr 保存排序后的列表与失败原因。
	ordered, orderedErr := s.ResaleCandidates.List(ctx, userID)
	if orderedErr != nil || len(ordered) != 4 {
		t.Fatalf("列表应含 4 条候选: %+v err=%v", ordered, orderedErr)
	}
	// wantOrder 是按「创建时间倒序、主键倒序」排列的期望主键序列。
	wantOrder := []int64{latestID, newerID, middleID, olderID}
	// index 是当前核对的下标。
	for index := range wantOrder {
		if ordered[index].ID != wantOrder[index] {
			t.Fatalf("列表顺序不符: got=%v want=%v", candidateIDs(ordered), wantOrder)
		}
	}

	// total 是为验证硬上限而追加写入的候选总数，使库中总数恰好比硬上限多 1。
	total := resaleCandidateMaxLimit + 1
	// index 是当前写入的候选序号；创建时间随序号递增，保证最新的排在最前。
	for index := 0; index < total; index++ {
		// _, createErr 保存单条候选的写入失败原因。
		if _, createErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(userID, int64(1000+index), "{}")); createErr != nil {
			t.Fatalf("批量写入候选 #%d: %v", index, createErr)
		}
	}
	// truncated、truncatedErr 保存超过硬上限后的列表与失败原因。
	truncated, truncatedErr := s.ResaleCandidates.List(ctx, userID)
	if truncatedErr != nil {
		t.Fatalf("List: %v", truncatedErr)
	}
	if len(truncated) != resaleCandidateMaxLimit {
		t.Fatalf("列表必须截断到硬上限 %d，got %d", resaleCandidateMaxLimit, len(truncated))
	}
	// newest 是本批最后写入的候选；倒序返回时必须排在首位，证明截断丢掉的是最旧的记录。
	newest := sampleResaleCandidate(userID, int64(1000+total-1), "{}")
	if truncated[0].CreatedAtUnix != newest.CreatedAtUnix {
		t.Fatalf("截断必须保留最新记录，首条创建时间应为 %d，got %d", newest.CreatedAtUnix, truncated[0].CreatedAtUnix)
	}
}

// candidateIDs 提取候选列表的主键序列，用于在断言失败时输出可读的顺序差异。
// candidates 是待提取的候选切片；返回值是与入参同序的主键切片。
func candidateIDs(candidates []ResaleCandidate) []int64 {
	// ids 保存按入参顺序排列的主键。
	ids := make([]int64, 0, len(candidates))
	// candidate 是当前遍历的候选。
	for _, candidate := range candidates {
		ids = append(ids, candidate.ID)
	}
	return ids
}

// TestResaleCandidateForeignKeyAndCascade 验证外键拒绝指向不存在用户的候选，并在删除用户时级联清理候选。
func TestResaleCandidateForeignKeyAndCascade(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是候选归属用户。
	userID := seedResaleUser(t, s, "candidate-fk")
	// _, foreignErr 保存指向不存在用户的写入失败原因；外键必须拒绝。
	if _, foreignErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(999999, 100, "{}")); foreignErr == nil {
		t.Fatal("外键应拒绝不存在的用户")
	}
	// _, seedErr 保存合法用户的写入失败原因。
	if _, seedErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(userID, 100, "{}")); seedErr != nil {
		t.Fatalf("写入合法候选: %v", seedErr)
	}

	// deleteErr 保存直接删除用户行的数据库错误，用于触发外键级联。
	if _, deleteErr := s.DB.ExecContext(ctx, `DELETE FROM users WHERE id=?`, userID); deleteErr != nil {
		t.Fatalf("删除用户: %v", deleteErr)
	}
	// remaining 保存级联后的残留候选行数。
	var remaining int
	// countErr 保存残留行数的查询错误。
	if countErr := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_candidates WHERE user_id=?`, userID).Scan(&remaining); countErr != nil {
		t.Fatalf("统计残留行数: %v", countErr)
	}
	if remaining != 0 {
		t.Fatalf("删除用户后应级联清理候选，残留 %d 行", remaining)
	}
}

// TestResaleCandidatePropagatesErrorsAfterClose 验证数据库关闭后各方法原样返回错误，不静默成功。
func TestResaleCandidatePropagatesErrorsAfterClose(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是候选归属用户。
	userID := seedResaleUser(t, s, "candidate-closed")
	// seededID、seedErr 保存关闭前写入的候选主键与失败原因。
	seededID, seedErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(userID, 100, "{}"))
	if seedErr != nil || seededID <= 0 {
		t.Fatalf("写入候选: id=%d err=%v", seededID, seedErr)
	}
	// 提前关闭数据库，使后续调用全部命中连接错误。
	cleanup()

	// _, listErr 保存关闭后列表的失败原因。
	if _, listErr := s.ResaleCandidates.List(ctx, userID); listErr == nil {
		t.Fatal("关闭后列表应报错")
	}
	// _, getErr 保存关闭后单条读取的失败原因。
	if _, getErr := s.ResaleCandidates.Get(ctx, userID, seededID); getErr == nil {
		t.Fatal("关闭后读取应报错")
	}
	// _, createErr 保存关闭后写入的失败原因。
	if _, createErr := s.ResaleCandidates.Create(ctx, sampleResaleCandidate(userID, 200, "{}")); createErr == nil {
		t.Fatal("关闭后写入应报错")
	}
	// closedUpdate 是带上真实主键的更新，用于让关闭后的连接错误发生在受影响行数判断之前。
	closedUpdate := sampleResaleCandidate(userID, 200, "{}")
	closedUpdate.ID = seededID
	// updateErr 保存关闭后更新的失败原因。
	if updateErr := s.ResaleCandidates.Update(ctx, closedUpdate); updateErr == nil {
		t.Fatal("关闭后更新应报错")
	}
	// deleteErr 保存关闭后删除的失败原因。
	if deleteErr := s.ResaleCandidates.Delete(ctx, userID, seededID); deleteErr == nil {
		t.Fatal("关闭后删除应报错")
	}
}
