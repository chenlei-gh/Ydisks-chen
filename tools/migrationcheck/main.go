// migrationcheck 校验三方言迁移脚本的结构一致性，拦截只在单一方言上暴露、
// 本地 SQLite 回归无法发现的回滚缺陷。
//
// 起因：mysql/00067 的 Down 段对表定义内 KEY 声明的索引执行了独立的 DROP INDEX，
// 该索引是 fk_resale_candidates_user 的唯一支撑索引，MySQL 以 Error 1553 拒绝，
// 使该迁移在 MySQL 上无法回滚；此缺陷连续四次 CI 未被发现（SQLite 与 PostgreSQL 均正常）。
// 本工具用纯文本结构分析在提交前拦住同类问题，不连接任何数据库。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// migrationsRoot 是三方言迁移目录相对仓库根目录的位置。
const migrationsRoot = "internal/db/migrations"

// dialects 是必须保持编号与基名完全对齐的三种方言目录名。
// 顺序固定，保证违规输出稳定。
var dialects = []string{"sqlite", "mysql", "postgres"}

// gooseUpPattern 匹配 Up 段起始标记；其后直到 Down 标记或文件结尾为 Up 段。
var gooseUpPattern = regexp.MustCompile(`(?i)--\s*\+goose\s+Up\b`)

// gooseDownPattern 匹配 Down 段起始标记；其后直到文件结尾为 Down 段。
var gooseDownPattern = regexp.MustCompile(`(?i)--\s*\+goose\s+Down\b`)

// createTablePattern 匹配 CREATE TABLE 及其括号内表定义体。
// 捕获组 1 是表名，2 是表定义体；表定义体以 ") ENGINE" 或 ");" 收尾，
// 与本仓库 MySQL（ENGINE=InnoDB 收尾）和 SQLite/PostgreSQL（分号收尾）两种写法都兼容。
// 匹配在规范化（折叠空白、去注释）后的单行文本上执行。
var createTablePattern = regexp.MustCompile("(?i)CREATE\\s+TABLE\\s+(?:IF\\s+NOT\\s+EXISTS\\s+)?[`\"]?(\\w+)[`\"]?\\s*\\((.*?)\\)\\s*(?:ENGINE|;|ADD\\b)")

// inlineKeyPattern 匹配表定义体内以 KEY 或 UNIQUE KEY 声明的表内索引。
// 捕获组 1 是索引名。前缀要求行首或逗号，避免把 FOREIGN KEY 的 KEY 误判为索引声明。
var inlineKeyPattern = regexp.MustCompile("(?i)(?:^|,)\\s*(?:UNIQUE\\s+)?KEY\\s+[`\"]?(\\w+)[`\"]?\\s*\\(")

// standaloneDropIndexPattern 匹配独立的 DROP INDEX 语句。
// 捕获组 1 是索引名，2 是 ON 后面的表名（MySQL 语法必须带，缺失时为空串）。
var standaloneDropIndexPattern = regexp.MustCompile("(?i)\\bDROP\\s+INDEX\\s+(?:IF\\s+EXISTS\\s+)?[`\"]?(\\w+)[`\"]?(?:\\s+ON\\s+[`\"]?(\\w+)[`\"]?)?")

// alterDropIndexPattern 匹配 ALTER TABLE ... DROP INDEX 形式。
// 捕获组 1 是表名，2 是索引名；该形式不带 ON 子句，属合法 MySQL 语法。
var alterDropIndexPattern = regexp.MustCompile("(?i)ALTER\\s+TABLE\\s+[`\"]?(\\w+)[`\"]?\\s+DROP\\s+INDEX\\s+[`\"]?(\\w+)[`\"]?")

// migration 描述一份迁移脚本的解析结果。
type migration struct {
	// dialect 是所属方言目录名（sqlite/mysql/postgres）。
	dialect string
	// name 是迁移文件名，例如 00067_resale_candidates.sql。
	name string
	// path 是相对仓库根目录的完整路径，用于违规信息。
	path string
	// up 是规范化后的 Up 段文本（去纯注释行、折叠空白为单空格）。
	up string
	// down 是规范化后的 Down 段文本；缺失 Down 段时为空串。
	down string
	// hasUp 表示文件是否声明了 +goose Up 标记。
	hasUp bool
	// hasDown 表示文件是否声明了 +goose Down 标记。
	hasDown bool
}

// inlineIndex 描述一个在表定义体内用 KEY/UNIQUE KEY 声明的表内索引。
type inlineIndex struct {
	// table 是索引所属表名（已小写）。
	table string
	// declaredIn 是声明该索引的迁移文件名，用于违规信息定位。
	declaredIn string
}

// main 解析可选的仓库根目录参数，执行全部检查并在发现违规或执行失败时以非零状态退出。
func main() {
	// root 是待检查仓库根目录，默认使用当前工作目录。
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	// violations、err 分别是全部违规和执行失败原因。
	violations, err := check(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "migration-check: %v\n", err)
		os.Exit(1)
	}
	for _, violation := range violations { // violation 是待输出的单条迁移结构违规。
		fmt.Fprintln(os.Stderr, violation)
	}
	if len(violations) > 0 {
		fmt.Fprintf(os.Stderr, "migration-check: 发现 %d 处三方言迁移结构违规\n", len(violations))
		os.Exit(1)
	}
	fmt.Println("migration-check: 通过")
}

// check 加载三方言全部迁移并依次执行文件集合对齐、段标记完整性、
// MySQL 独立 DROP INDEX 形态与表内索引回滚四项检查。
// root 是仓库根目录；返回已排序的全部违规或执行失败原因。
func check(root string) ([]string, error) {
	// migrations 按方言顺序装载的解析结果。
	migrations, err := loadMigrations(root)
	if err != nil {
		return nil, err
	}
	// violations 汇总全部检查产生的违规。
	var violations []string
	violations = append(violations, checkDialectFileSetsAligned(migrations)...)
	violations = append(violations, checkSectionMarkers(migrations)...)
	violations = append(violations, checkMySQLDropIndexForm(migrations)...)
	violations = append(violations, checkMySQLInlineIndexRollback(migrations)...)
	sort.Strings(violations)
	return violations, nil
}

// loadMigrations 读取三方言目录下的全部 .sql 迁移并解析 Up/Down 段。
// root 是仓库根目录；返回按方言与文件名排序的结果，目录缺失视为执行失败。
func loadMigrations(root string) ([]migration, error) {
	// migrations 保存全部解析结果。
	var migrations []migration
	for _, dialect := range dialects { // dialect 是当前装载的方言目录名。
		// dir 是该方言迁移目录的绝对路径。
		dir := filepath.Join(root, migrationsRoot, dialect)
		// entries 是目录下的全部条目；目录不存在属于配置错误，必须立即暴露。
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, fmt.Errorf("读取迁移目录 %s 失败: %w", dir, err)
		}
		// names 收集排序后的 .sql 文件名，保证输出稳定。
		var names []string
		for _, entry := range entries { // entry 是目录中的一个条目。
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
				continue
			}
			names = append(names, entry.Name())
		}
		sort.Strings(names)
		for _, name := range names { // name 是一个迁移文件名。
			// path 是该迁移相对仓库根目录的路径。
			path := filepath.Join(migrationsRoot, dialect, name)
			// raw、readErr 分别是迁移文件字节和读取失败原因。
			raw, readErr := os.ReadFile(filepath.Join(root, path))
			if readErr != nil {
				return nil, fmt.Errorf("读取迁移 %s 失败: %w", path, readErr)
			}
			// text 是迁移文件全文。
			text := string(raw)
			// up、down 是规范化后的 Up 段与 Down 段文本。
			up, down := splitSections(text)
			migrations = append(migrations, migration{
				dialect: dialect,
				name:    name,
				path:    path,
				up:      up,
				down:    down,
				hasUp:   gooseUpPattern.MatchString(text),
				hasDown: gooseDownPattern.MatchString(text),
			})
		}
	}
	return migrations, nil
}

// splitSections 把迁移文本切分为规范化后的 Up 段与 Down 段。
// 规范化会去掉整行注释并把连续空白折叠为单个空格，使结构分析不受排版与注释影响。
// text 是迁移全文；返回 Up 段与 Down 段文本，缺任一段时对应结果为空串。
func splitSections(text string) (string, string) {
	// upStart、downStart 分别是两个段标记的字节偏移；-1 表示未找到。
	upStart, downStart := -1, -1
	if loc := gooseUpPattern.FindStringIndex(text); loc != nil { // loc 是 Up 标记的字节区间，loc[1] 是标记结束位置。
		upStart = loc[1]
	}
	if loc := gooseDownPattern.FindStringIndex(text); loc != nil { // loc 是 Down 标记的字节区间，loc[1] 是标记结束位置。
		downStart = loc[1]
	}
	// upRaw、downRaw 是未规范化的段原始文本。
	var upRaw, downRaw string
	switch {
	case upStart >= 0 && downStart >= 0 && downStart > upStart:
		upRaw = text[upStart : downStart-len(gooseDownPattern.FindString(text))]
		downRaw = text[downStart:]
	case upStart >= 0:
		upRaw = text[upStart:]
	case downStart >= 0:
		downRaw = text[downStart:]
	}
	return normalizeSQL(upRaw), normalizeSQL(downRaw)
}

// normalizeSQL 去掉整行注释行并把连续空白折叠为单个空格。
// 整行注释不参与结构分析；折叠空白让多行 SQL 变成可整体匹配的单行文本。
// raw 是段原始文本；返回规范化后的单行文本。
func normalizeSQL(raw string) string {
	// kept 保存非注释行。
	var kept []string
	for _, line := range strings.Split(raw, "\n") { // line 是段内的一行原始文本。
		// trimmed 是去掉首尾空白后的行，用于判断是否为整行注释。
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "--") {
			continue
		}
		kept = append(kept, trimmed)
	}
	// joined 是用换行连接的存活行；最后统一折叠空白。
	joined := strings.Join(kept, "\n")
	return strings.Join(strings.Fields(joined), " ")
}

// checkDialectFileSetsAligned 校验三方言迁移文件名集合完全一致：
// 每条迁移必须同时存在于三个方言目录，且编号与基名相同，
// 防止只给一个方言补迁移导致另外两个方言缺表或缺列。
func checkDialectFileSetsAligned(migrations []migration) []string {
	// present 记录每个文件名出现在哪些方言目录中。
	present := make(map[string]map[string]bool)
	for _, item := range migrations { // item 是一份已解析的迁移。
		if present[item.name] == nil {
			present[item.name] = make(map[string]bool)
		}
		present[item.name][item.dialect] = true
	}
	// names 是排序后的全部迁移文件名，保证输出稳定。
	names := make([]string, 0, len(present))
	for name := range present { // name 是一个迁移文件名。
		names = append(names, name)
	}
	sort.Strings(names)
	// violations 保存缺失的方言目录。
	var violations []string
	for _, name := range names { // name 是待核对的迁移文件名。
		// missing 收集缺少该文件的方言目录。
		var missing []string
		for _, dialect := range dialects { // dialect 是一个必须存在的方言目录名。
			if !present[name][dialect] {
				missing = append(missing, dialect)
			}
		}
		if len(missing) > 0 {
			violations = append(violations, fmt.Sprintf(
				"[方言文件对齐] %s 缺少于 %s：每条迁移必须同时存在于 sqlite/mysql/postgres",
				name, strings.Join(missing, "、")))
		}
	}
	return violations
}

// checkSectionMarkers 校验每份迁移都同时声明 +goose Up 与 +goose Down 段。
// 缺 Down 段会让回滚测试失败并使迁移无法降级；缺 Up 段意味着脚本不会被应用。
func checkSectionMarkers(migrations []migration) []string {
	// violations 保存缺段标记的迁移。
	var violations []string
	for _, item := range migrations { // item 是一份已解析的迁移。
		switch {
		case !item.hasUp && !item.hasDown:
			violations = append(violations, fmt.Sprintf("[段标记] %s 缺少 +goose Up 与 +goose Down", item.path))
		case !item.hasUp:
			violations = append(violations, fmt.Sprintf("[段标记] %s 缺少 +goose Up", item.path))
		case !item.hasDown:
			violations = append(violations, fmt.Sprintf("[段标记] %s 缺少 +goose Down：迁移必须可回滚", item.path))
		}
	}
	return violations
}

// checkMySQLDropIndexForm 校验 MySQL Down 段里独立的 DROP INDEX 语句必须带 ON <表名>。
// MySQL 的 DROP INDEX 必须指定表名（与 PostgreSQL 相反），照抄 PG 写法会在 MySQL 上语法报错；
// ALTER TABLE ... DROP INDEX 形式不带 ON，属合法语法，不在检查范围内。
func checkMySQLDropIndexForm(migrations []migration) []string {
	// violations 保存缺少 ON 子句的独立 DROP INDEX 语句。
	var violations []string
	for _, item := range migrations { // item 是一份已解析的迁移。
		if item.dialect != "mysql" || item.down == "" {
			continue
		}
		// spans 记录本段全部 ALTER TABLE ... DROP INDEX 占用的字节区间，避免把其中的 DROP INDEX 当作独立语句。
		spans := alterDropIndexSpans(item.down)
		for _, match := range standaloneDropIndexPattern.FindAllStringSubmatchIndex(item.down, -1) { // match 是一次独立 DROP INDEX 匹配。
			if insideAnySpan(match[0], spans) {
				continue
			}
			// onStart、onEnd 是 ON 子句捕获组的区间；onStart < 0 表示该语句缺 ON。
			onStart, onEnd := match[4], match[5]
			if onStart >= 0 && onEnd > onStart {
				continue
			}
			// indexName 是被删除的索引名。
			indexName := item.down[match[2]:match[3]]
			violations = append(violations, fmt.Sprintf(
				"[MySQL DROP INDEX 形态] %s 的 `DROP INDEX %s` 缺少 ON <表名>：MySQL 语法要求指定表名",
				item.path, indexName))
		}
	}
	return violations
}

// checkMySQLInlineIndexRollback 校验 MySQL Down 段不得对表定义内 KEY/UNIQUE KEY 声明的索引执行 DROP INDEX。
//
// MySQL 的表内索引随 DROP TABLE 自动消失，单独 DROP 必然多余；更危险的是当该索引是某个
// 外键的唯一支撑索引时，MySQL 以 Error 1553（needed in a foreign key constraint）拒绝删除，
// 使迁移在 MySQL 上完全无法回滚。本规则不设「同段已 DROP TABLE」豁免：
// 表都要删了，单独删索引没有任何意义，删了反而可能触发 1553。
func checkMySQLInlineIndexRollback(migrations []migration) []string {
	// inlineIndexes 记录 MySQL 全部表内 KEY/UNIQUE KEY 索引，键为小写索引名。
	inlineIndexes := collectMySQLInlineIndexes(migrations)
	// violations 保存违规删除的表内索引。
	var violations []string
	for _, item := range migrations { // item 是一份已解析的迁移。
		if item.dialect != "mysql" || item.down == "" {
			continue
		}
		// dropped 收集本段出现的全部 DROP INDEX 目标，元素为（索引名、表名、语句形态）。
		dropped := collectMySQLDroppedIndexes(item.down)
		for _, target := range dropped { // target 是一次 DROP INDEX 的目标。
			// declared 是该索引在表内 KEY 中的声明记录；不存在说明它是表外 CREATE INDEX 创建的索引。
			declared, ok := inlineIndexes[strings.ToLower(target.index)]
			if !ok || declared.table != strings.ToLower(target.table) {
				continue
			}
			violations = append(violations, fmt.Sprintf(
				"[MySQL 表内索引回滚] %s 的 `%s` 删除了表内 KEY 索引 %s（表 %s，声明于 %s）："+
					"表内索引随 DROP TABLE 自动消失，单独删除属多余；"+
					"若它是外键支撑索引，MySQL 会以 Error 1553 拒绝，使迁移无法回滚",
				item.path, target.form, target.index, target.table, declared.declaredIn))
		}
	}
	return violations
}

// droppedIndex 描述 Down 段里一次 DROP INDEX 的目标。
type droppedIndex struct {
	// index 是被删除的索引名。
	index string
	// table 是索引所属表名。
	table string
	// form 是违规信息里展示的语句形态。
	form string
}

// collectMySQLDroppedIndexes 从 MySQL Down 段提取全部 DROP INDEX 目标，
// 同时覆盖独立 DROP INDEX ... ON <表名> 与 ALTER TABLE <表名> DROP INDEX 两种形态。
// down 是规范化后的 Down 段文本；返回按出现顺序排列的目标列表。
func collectMySQLDroppedIndexes(down string) []droppedIndex {
	// targets 保存全部删除目标。
	var targets []droppedIndex
	// spans 记录 ALTER 形式占用的区间，避免与独立形式重复计数。
	spans := alterDropIndexSpans(down)
	for _, match := range standaloneDropIndexPattern.FindAllStringSubmatchIndex(down, -1) { // match 是一次独立 DROP INDEX 匹配。
		if insideAnySpan(match[0], spans) {
			continue
		}
		// onStart、onEnd 是 ON 子句捕获组区间；缺 ON 的独立语句由形态检查单独报告，此处跳过。
		onStart, onEnd := match[4], match[5]
		if onStart < 0 || onEnd <= onStart {
			continue
		}
		targets = append(targets, droppedIndex{
			index: down[match[2]:match[3]],
			table: down[onStart:onEnd],
			form:  fmt.Sprintf("DROP INDEX %s ON %s", down[match[2]:match[3]], down[onStart:onEnd]),
		})
	}
	for _, match := range alterDropIndexPattern.FindAllStringSubmatchIndex(down, -1) { // match 是一次 ALTER TABLE ... DROP INDEX 匹配。
		targets = append(targets, droppedIndex{
			index: down[match[4]:match[5]],
			table: down[match[2]:match[3]],
			form:  fmt.Sprintf("ALTER TABLE %s DROP INDEX %s", down[match[2]:match[3]], down[match[4]:match[5]]),
		})
	}
	return targets
}

// collectMySQLInlineIndexes 跨全部 MySQL 迁移收集表定义内 KEY/UNIQUE KEY 声明的索引。
// 跨文件收集是必要的：索引可能在早期迁移的 CREATE TABLE 里声明，而在后续迁移的 Down 段被删除。
// migrations 是全部解析结果；返回以小写索引名为键的声明记录。
func collectMySQLInlineIndexes(migrations []migration) map[string]inlineIndex {
	// inlineIndexes 保存表内索引声明，键为小写索引名。
	inlineIndexes := make(map[string]inlineIndex)
	for _, item := range migrations { // item 是一份已解析的迁移。
		if item.dialect != "mysql" || item.up == "" {
			continue
		}
		for _, table := range createTablePattern.FindAllStringSubmatch(item.up, -1) { // table 是一次 CREATE TABLE 匹配。
			// tableName 是小写化的表名。
			tableName := strings.ToLower(table[1])
			// body 是表定义体文本。
			body := table[2]
			for _, key := range inlineKeyPattern.FindAllStringSubmatch(body, -1) { // key 是表定义体内的一次 KEY 声明。
				// name 是小写化的索引名；同名索引只保留首次声明，与 MySQL 表内唯一命名一致。
				name := strings.ToLower(key[1])
				// exists 表示该索引名已被更早的迁移声明过；表内索引名在同表内唯一，重复声明保留首次出现的位置。
				if _, exists := inlineIndexes[name]; exists {
					continue
				}
				inlineIndexes[name] = inlineIndex{table: tableName, declaredIn: item.name}
			}
		}
	}
	return inlineIndexes
}

// alterDropIndexSpans 返回 Down 段里全部 ALTER TABLE ... DROP INDEX 匹配的字节区间。
// down 是规范化后的 Down 段文本；返回 [起始, 结束) 区间列表。
func alterDropIndexSpans(down string) [][2]int {
	// spans 保存全部区间。
	var spans [][2]int
	for _, loc := range alterDropIndexPattern.FindAllStringIndex(down, -1) { // loc 是一次 ALTER 形式匹配。
		spans = append(spans, [2]int{loc[0], loc[1]})
	}
	return spans
}

// insideAnySpan 判断偏移量 offset 是否落在任一区间内，用于排除已被 ALTER 形式覆盖的 DROP INDEX。
// offset 是待判断的字节偏移，spans 是区间列表；返回是否命中。
func insideAnySpan(offset int, spans [][2]int) bool {
	for _, span := range spans { // span 是一个 [起始, 结束) 区间。
		if offset >= span[0] && offset < span[1] {
			return true
		}
	}
	return false
}
