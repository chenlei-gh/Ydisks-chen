package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeMigration 在临时仓库根 root 下写入一份迁移脚本。
// dialect 是方言目录名，name 是迁移文件名，content 是脚本全文；失败直接终止测试。
func writeMigration(t *testing.T, root, dialect, name, content string) {
	t.Helper()
	// full 是迁移文件的绝对路径。
	full := filepath.Join(root, migrationsRoot, dialect, name)
	// err 在本函数内依次承接建目录与写文件的失败原因。
	var err error
	if err = os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// seedThreeDialects 在三个方言目录各写入一份内容不同的同名迁移，作为可加载的最小仓库。
// root 是临时仓库根，name 是迁移文件名，mysqlDown 是 MySQL 版 Down 段，其余方言 Down 段固定为 DROP TABLE。
func seedThreeDialects(t *testing.T, root, name, mysqlDown string) {
	t.Helper()
	writeMigration(t, root, "sqlite", name,
		"-- +goose Up\nCREATE TABLE t (id INTEGER PRIMARY KEY);\n-- +goose Down\nDROP TABLE t;\n")
	writeMigration(t, root, "postgres", name,
		"-- +goose Up\nCREATE TABLE t (id BIGSERIAL PRIMARY KEY);\n-- +goose Down\nDROP TABLE t;\n")
	writeMigration(t, root, "mysql", name,
		"-- +goose Up\nCREATE TABLE t (id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY) ENGINE=InnoDB;\n"+
			"-- +goose Down\n"+mysqlDown+"\n")
}

// TestSplitSections 覆盖段切分：Up/Down 双段、仅 Up、仅 Down、注释与多行折叠。
func TestSplitSections(t *testing.T) {
	// cases 描述输入脚本与期望的规范化段文本。
	cases := []struct {
		// name 是子用例说明。
		name string
		// text 是输入脚本全文。
		text string
		// wantUp、wantDown 是期望的规范化段文本。
		wantUp, wantDown string
	}{
		{
			name:     "双段完整",
			text:     "-- +goose Up\nCREATE TABLE a (id INT);\n-- +goose Down\nDROP TABLE a;\n",
			wantUp:   "CREATE TABLE a (id INT);",
			wantDown: "DROP TABLE a;",
		},
		{
			name:   "仅 Up 段",
			text:   "-- +goose Up\nCREATE TABLE a (id INT);\n",
			wantUp: "CREATE TABLE a (id INT);",
		},
		{
			name:     "仅 Down 段",
			text:     "-- +goose Down\nDROP TABLE a;\n",
			wantDown: "DROP TABLE a;",
		},
		{
			name:     "整行注释与多行折叠",
			text:     "-- +goose Up\n-- 这是注释\nCREATE TABLE a (\n    id INT,\n    KEY k (id)\n) ENGINE=InnoDB;\n-- +goose Down\n-- 注释\nDROP TABLE a;\n",
			wantUp:   "CREATE TABLE a ( id INT, KEY k (id) ) ENGINE=InnoDB;",
			wantDown: "DROP TABLE a;",
		},
		{
			name: "空脚本",
			text: "",
		},
	}
	for _, tc := range cases { // tc 是当前段切分子用例。
		t.Run(tc.name, func(t *testing.T) {
			// gotUp、gotDown 是实际切分结果。
			gotUp, gotDown := splitSections(tc.text)
			if gotUp != tc.wantUp {
				t.Errorf("Up 段 = %q，期望 %q", gotUp, tc.wantUp)
			}
			if gotDown != tc.wantDown {
				t.Errorf("Down 段 = %q，期望 %q", gotDown, tc.wantDown)
			}
		})
	}
}

// TestNormalizeSQL 覆盖规范化：整行注释剔除、连续空白折叠、行内注释保留。
func TestNormalizeSQL(t *testing.T) {
	// cases 描述输入与期望输出。
	cases := map[string]string{
		"-- 整行注释\nSELECT 1;": "SELECT 1;",
		"SELECT\n  1,\n  2;": "SELECT 1, 2;",
		"  \n\n  ":           "",
		"SELECT 1; -- 行尾注释不属于整行注释": "SELECT 1; -- 行尾注释不属于整行注释",
	}
	for raw, want := range cases { // raw 是输入文本，want 是期望输出。
		if got := normalizeSQL(raw); got != want {
			t.Errorf("normalizeSQL(%q) = %q，期望 %q", raw, got, want)
		}
	}
}

// TestCheckDialectFileSetsAligned 覆盖方言文件集合对齐：齐全通过、单方言缺失报告、多方言缺失报告。
func TestCheckDialectFileSetsAligned(t *testing.T) {
	// root 是临时仓库根。
	root := t.TempDir()
	seedThreeDialects(t, root, "00001_init.sql", "DROP TABLE t;")
	if got := checkDialectFileSetsAligned(mustLoad(t, root)); len(got) != 0 { // got 是三方言齐全时的违规集合，预期为空。
		t.Fatalf("三方言齐全时不应报告: %v", got)
	}

	// 追加一条只有 sqlite 与 postgres 的迁移，模拟漏写 MySQL 版。
	writeMigration(t, root, "sqlite", "00002_extra.sql",
		"-- +goose Up\nCREATE TABLE x (id INTEGER PRIMARY KEY);\n-- +goose Down\nDROP TABLE x;\n")
	writeMigration(t, root, "postgres", "00002_extra.sql",
		"-- +goose Up\nCREATE TABLE x (id BIGSERIAL PRIMARY KEY);\n-- +goose Down\nDROP TABLE x;\n")
	// got 是追加缺失方言后的违规。
	got := checkDialectFileSetsAligned(mustLoad(t, root))
	if len(got) != 1 || !strings.Contains(got[0], "00002_extra.sql") || !strings.Contains(got[0], "mysql") {
		t.Fatalf("应报告 00002_extra.sql 缺少 mysql: %v", got)
	}

	// 再追加一条只存在于 sqlite 的迁移，模拟两个方言都漏写。
	writeMigration(t, root, "sqlite", "00003_only_sqlite.sql",
		"-- +goose Up\nCREATE TABLE y (id INTEGER PRIMARY KEY);\n-- +goose Down\nDROP TABLE y;\n")
	// got2 是追加后的违规。
	got2 := checkDialectFileSetsAligned(mustLoad(t, root))
	if len(got2) != 2 {
		t.Fatalf("应同时报告两条缺失: %v", got2)
	}
	for _, violation := range got2 { // violation 是待核对的一条违规。
		if !strings.Contains(violation, "00003_only_sqlite.sql") {
			continue
		}
		if !strings.Contains(violation, "mysql") || !strings.Contains(violation, "postgres") {
			t.Fatalf("00003 应同时列出 mysql 与 postgres: %s", violation)
		}
	}
}

// TestCheckSectionMarkers 覆盖段标记完整性：齐全通过、缺 Down、缺 Up、两者都缺。
func TestCheckSectionMarkers(t *testing.T) {
	// root 是临时仓库根。
	root := t.TempDir()
	seedThreeDialects(t, root, "00001_ok.sql", "DROP TABLE t;")
	if got := checkSectionMarkers(mustLoad(t, root)); len(got) != 0 { // got 是段标记齐全时的违规集合，预期为空。
		t.Fatalf("段标记齐全时不应报告: %v", got)
	}

	// noDown 是缺少 Down 段的迁移。
	writeMigration(t, root, "mysql", "00002_no_down.sql", "-- +goose Up\nCREATE TABLE b (id BIGINT);\n")
	// noUp 是缺少 Up 段的迁移。
	writeMigration(t, root, "mysql", "00003_no_up.sql", "-- +goose Down\nDROP TABLE c;\n")
	// neither 是两个标记都缺的迁移。
	writeMigration(t, root, "mysql", "00004_neither.sql", "SELECT 1;\n")
	// got 是缺失标记的违规集合。
	got := checkSectionMarkers(mustLoad(t, root))
	if len(got) != 3 {
		t.Fatalf("应报告三条段标记违规: %v", got)
	}
	// joined 是全部违规拼接后的文本，用于核对每条迁移都被覆盖。
	joined := strings.Join(got, "\n")
	for _, want := range []string{"00002_no_down.sql", "00003_no_up.sql", "00004_neither.sql"} { // want 是必须出现的迁移文件名。
		if !strings.Contains(joined, want) {
			t.Errorf("违规应包含 %s: %s", want, joined)
		}
	}
	if !strings.Contains(joined, "迁移必须可回滚") {
		t.Errorf("缺 Down 段的提示应说明可回滚要求: %s", joined)
	}
}

// TestCheckMySQLDropIndexForm 覆盖 MySQL 独立 DROP INDEX 形态：
// 带 ON 通过、缺 ON 报告、ALTER TABLE 形式放行、表外索引带 ON 通过。
func TestCheckMySQLDropIndexForm(t *testing.T) {
	// cases 描述 Down 段内容与期望违规数。
	cases := []struct {
		// name 是子用例说明。
		name string
		// down 是 MySQL Down 段文本。
		down string
		// want 是期望违规数。
		want int
	}{
		{"带 ON 的独立语句", "DROP INDEX idx_x ON t;", 0},
		{"缺 ON 的独立语句", "DROP INDEX idx_x;", 1},
		{"带 IF EXISTS 与 ON", "DROP INDEX IF EXISTS idx_x ON t;", 0},
		{"缺 ON 且带 IF EXISTS", "DROP INDEX IF EXISTS idx_x;", 1},
		{"ALTER TABLE 形式放行", "ALTER TABLE t DROP INDEX idx_x;", 0},
		{"多语句只有一条缺 ON", "DROP INDEX a ON t; DROP INDEX b;", 1},
		{"反引号标识符", "DROP INDEX `idx_x` ON `t`;", 0},
		{"无 DROP INDEX", "DROP TABLE t;", 0},
	}
	for _, tc := range cases { // tc 是当前形态子用例。
		t.Run(tc.name, func(t *testing.T) {
			// root 是临时仓库根。
			root := t.TempDir()
			seedThreeDialects(t, root, "00001_case.sql", tc.down)
			// got 是形态检查的违规。
			got := checkMySQLDropIndexForm(mustLoad(t, root))
			if len(got) != tc.want {
				t.Fatalf("违规数 = %d，期望 %d: %v", len(got), tc.want, got)
			}
			if tc.want > 0 && !strings.Contains(got[0], "缺少 ON <表名>") {
				t.Fatalf("违规应说明缺少 ON: %v", got)
			}
		})
	}
}

// TestCheckMySQLInlineIndexRollback 覆盖表内索引回滚规则：
// 表内 KEY 索引被 DROP 必须报告（无论表是否同段删除）、表外 CREATE INDEX 索引放行、
// 非 MySQL 方言不检查、跨迁移声明的表内索引同样捕获。
func TestCheckMySQLInlineIndexRollback(t *testing.T) {
	// cases 描述 MySQL 迁移内容与期望违规数。
	cases := []struct {
		// name 是子用例说明。
		name string
		// up 是 MySQL Up 段文本。
		up string
		// down 是 MySQL Down 段文本。
		down string
		// want 是期望违规数。
		want int
	}{
		{
			name: "表内 KEY 索引被单独删除（表未删）",
			up:   "CREATE TABLE c (id BIGINT, user_id BIGINT, KEY idx_c_user (user_id)) ENGINE=InnoDB;",
			down: "DROP INDEX idx_c_user ON c; DROP TABLE c;",
			want: 1,
		},
		{
			name: "表内 KEY 索引被单独删除（表已删，仍属多余）",
			up:   "CREATE TABLE c (id BIGINT, user_id BIGINT, KEY idx_c_user (user_id)) ENGINE=InnoDB;",
			down: "DROP INDEX idx_c_user ON c; DROP TABLE c;",
			want: 1,
		},
		{
			name: "表内 UNIQUE KEY 索引被删除",
			up:   "CREATE TABLE c (id BIGINT, code VARCHAR(32), UNIQUE KEY uk_c_code (code)) ENGINE=InnoDB;",
			down: "DROP INDEX uk_c_code ON c;",
			want: 1,
		},
		{
			name: "ALTER TABLE 形式删除表内索引",
			up:   "CREATE TABLE c (id BIGINT, user_id BIGINT, KEY idx_c_user (user_id)) ENGINE=InnoDB;",
			down: "ALTER TABLE c DROP INDEX idx_c_user;",
			want: 1,
		},
		{
			name: "表外 CREATE INDEX 创建的索引放行",
			up:   "CREATE TABLE c (id BIGINT, user_id BIGINT) ENGINE=InnoDB; CREATE INDEX idx_c_user ON c(user_id);",
			down: "DROP INDEX idx_c_user ON c; DROP TABLE c;",
			want: 0,
		},
		{
			name: "Down 段只删表不删索引",
			up:   "CREATE TABLE c (id BIGINT, user_id BIGINT, KEY idx_c_user (user_id)) ENGINE=InnoDB;",
			down: "DROP TABLE c;",
			want: 0,
		},
		{
			name: "索引名相同但表名不同放行",
			up:   "CREATE TABLE c (id BIGINT, user_id BIGINT, KEY idx_shared (user_id)) ENGINE=InnoDB;",
			down: "DROP INDEX idx_shared ON other_table;",
			want: 0,
		},
		{
			name: "FOREIGN KEY 不被误判为表内索引",
			up: "CREATE TABLE c (id BIGINT, user_id BIGINT, " +
				"CONSTRAINT fk_c_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE) ENGINE=InnoDB;",
			down: "DROP TABLE c;",
			want: 0,
		},
	}
	for _, tc := range cases { // tc 是当前表内索引子用例。
		t.Run(tc.name, func(t *testing.T) {
			// root 是临时仓库根。
			root := t.TempDir()
			seedThreeDialects(t, root, "00001_case.sql", tc.down)
			// 用给定 Up 段重写 MySQL 迁移，覆盖 seedThreeDialects 的默认 Up 段。
			writeMigration(t, root, "mysql", "00001_case.sql",
				"-- +goose Up\n"+tc.up+"\n-- +goose Down\n"+tc.down+"\n")
			// got 是表内索引回滚检查的违规。
			got := checkMySQLInlineIndexRollback(mustLoad(t, root))
			if len(got) != tc.want {
				t.Fatalf("违规数 = %d，期望 %d: %v", len(got), tc.want, got)
			}
			if tc.want > 0 && !strings.Contains(got[0], "Error 1553") {
				t.Fatalf("违规应说明 Error 1553 风险: %v", got)
			}
		})
	}
}

// TestCheckMySQLInlineIndexRollbackCrossFile 覆盖跨迁移声明：
// 索引在早期迁移的 CREATE TABLE 中声明，在后续迁移的 Down 段被删除，同样必须捕获。
func TestCheckMySQLInlineIndexRollbackCrossFile(t *testing.T) {
	// root 是临时仓库根。
	root := t.TempDir()
	// sqlite 与 postgres 的同名迁移只提供可加载的占位内容，规则只检查 MySQL。
	writeMigration(t, root, "sqlite", "00001_create.sql",
		"-- +goose Up\nCREATE TABLE c (id INTEGER PRIMARY KEY);\n-- +goose Down\nDROP TABLE c;\n")
	writeMigration(t, root, "postgres", "00001_create.sql",
		"-- +goose Up\nCREATE TABLE c (id BIGSERIAL PRIMARY KEY);\n-- +goose Down\nDROP TABLE c;\n")
	writeMigration(t, root, "sqlite", "00002_drop.sql",
		"-- +goose Up\nSELECT 1;\n-- +goose Down\nSELECT 1;\n")
	writeMigration(t, root, "postgres", "00002_drop.sql",
		"-- +goose Up\nSELECT 1;\n-- +goose Down\nSELECT 1;\n")
	// 00001 声明带表内 KEY 索引的表。
	writeMigration(t, root, "mysql", "00001_create.sql",
		"-- +goose Up\nCREATE TABLE c (id BIGINT, user_id BIGINT, KEY idx_c_user (user_id)) ENGINE=InnoDB;\n"+
			"-- +goose Down\nDROP TABLE c;\n")
	// 00002 在 Down 段删除 00001 声明的表内索引。
	writeMigration(t, root, "mysql", "00002_drop.sql",
		"-- +goose Up\nSELECT 1;\n-- +goose Down\nDROP INDEX idx_c_user ON c;\n")
	// got 是跨文件检查的违规。
	got := checkMySQLInlineIndexRollback(mustLoad(t, root))
	if len(got) != 1 {
		t.Fatalf("跨迁移声明的表内索引被删除必须捕获: %v", got)
	}
	if !strings.Contains(got[0], "00001_create.sql") {
		t.Fatalf("违规应指出索引声明位置: %v", got)
	}
}

// TestCheckMySQLInlineIndexRollbackIgnoresOtherDialects 验证只有 MySQL 方言参与表内索引检查：
// SQLite 与 PostgreSQL 的 DROP INDEX 不带 ON，天然不在规则范围内，不得误报。
func TestCheckMySQLInlineIndexRollbackIgnoresOtherDialects(t *testing.T) {
	// root 是临时仓库根。
	root := t.TempDir()
	// sqlite 与 postgres 的 Down 段使用各自方言的 DROP INDEX 语法。
	writeMigration(t, root, "sqlite", "00001_case.sql",
		"-- +goose Up\nCREATE TABLE c (id INTEGER, user_id INTEGER);\nCREATE INDEX idx_c_user ON c(user_id);\n"+
			"-- +goose Down\nDROP INDEX idx_c_user;\nDROP TABLE c;\n")
	writeMigration(t, root, "postgres", "00001_case.sql",
		"-- +goose Up\nCREATE TABLE c (id BIGSERIAL, user_id BIGINT);\nCREATE INDEX idx_c_user ON c(user_id);\n"+
			"-- +goose Down\nDROP INDEX idx_c_user;\nDROP TABLE c;\n")
	writeMigration(t, root, "mysql", "00001_case.sql",
		"-- +goose Up\nCREATE TABLE c (id BIGINT, user_id BIGINT, KEY idx_c_user (user_id)) ENGINE=InnoDB;\n"+
			"-- +goose Down\nDROP TABLE c;\n")
	// got 是表内索引回滚检查的违规；MySQL 版未删索引，其他方言不应被检查。
	got := checkMySQLInlineIndexRollback(mustLoad(t, root))
	if len(got) != 0 {
		t.Fatalf("非 MySQL 方言不得被表内索引规则检查: %v", got)
	}
}

// TestCheckReportsRealRepositoryDefect 验证规则确实能捕获真实缺陷形态：
// 把 mysql/00067 修复前的 Down 段写进临时仓库，必须精确报告一条违规。
func TestCheckReportsRealRepositoryDefect(t *testing.T) {
	// root 是临时仓库根。
	root := t.TempDir()
	// 复现修复前的 Down 段：先 DROP INDEX 再 DROP TABLE。
	seedThreeDialects(t, root, "00001_resale_candidates.sql",
		"DROP INDEX idx_resale_candidates_user_created ON resale_candidates;\nDROP TABLE resale_candidates;")
	writeMigration(t, root, "mysql", "00001_resale_candidates.sql",
		"-- +goose Up\n"+
			"CREATE TABLE resale_candidates (\n"+
			"    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,\n"+
			"    user_id BIGINT NOT NULL,\n"+
			"    KEY idx_resale_candidates_user_created (user_id, created_at_unix),\n"+
			"    CONSTRAINT fk_resale_candidates_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE\n"+
			") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;\n"+
			"-- +goose Down\n"+
			"DROP INDEX idx_resale_candidates_user_created ON resale_candidates;\n"+
			"DROP TABLE resale_candidates;\n")
	// got 是完整检查的违规。
	got := checkMySQLInlineIndexRollback(mustLoad(t, root))
	if len(got) != 1 {
		t.Fatalf("修复前的 00067 形态必须精确报告一条违规: %v", got)
	}
	if !strings.Contains(got[0], "idx_resale_candidates_user_created") ||
		!strings.Contains(got[0], "resale_candidates") {
		t.Fatalf("违规应包含索引名与表名: %v", got)
	}
}

// TestLoadMigrationsMissingDirectory 验证方言目录缺失属于执行失败而非静默通过。
func TestLoadMigrationsMissingDirectory(t *testing.T) {
	// root 是空临时目录，没有任何方言迁移目录。
	root := t.TempDir()
	// _ 丢弃加载结果，只关心是否报错；err 是 loadMigrations 的失败原因，预期非空。
	if _, err := loadMigrations(root); err == nil {
		t.Fatal("方言目录缺失必须返回错误")
	}
}

// TestCheckRepository 对真实仓库运行完整检查，保证规则与当前三方言迁移同步。
func TestCheckRepository(t *testing.T) {
	// violations、err 是完整检查结果。
	violations, err := check("../..")
	if err != nil {
		t.Fatalf("检查真实仓库失败: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("真实仓库不应有违规: %v", violations)
	}
}

// mustLoad 加载临时仓库的迁移，失败直接终止测试。
// root 是临时仓库根；返回解析结果。
func mustLoad(t *testing.T, root string) []migration {
	t.Helper()
	// migrations、err 是加载结果与失败原因。
	migrations, err := loadMigrations(root)
	if err != nil {
		t.Fatal(err)
	}
	return migrations
}
