package db

import (
	"context"
	"database/sql"
	"errors"
)

// ResaleCandidate 对应 resale_candidates；parsed_json 以原始 JSON 文本保存，由 adapter 负责与应用模型互转。
// 本层不做任何 JSON 编解码，也不解释字段含义，只原样读写：解析结果的结构属于应用层，
// db 包不得 import 应用层模型，否则会把持久化格式与用例编排耦合在一起。
type ResaleCandidate struct {
	// ID 是候选主键，新建前为 0。
	ID int64
	// UserID 是候选所属用户；选品是人工行为，因此按用户归属而不是按账号归属。
	UserID int64
	// RawText 是使用者粘贴的整段原文，是候选的唯一事实来源；可能很长，列表接口由调用方决定是否截断展示。
	RawText string
	// ParsedJSON 是 AI 解析结果的 JSON 文本；为空串表示尚未解析或解析失败。
	// 该文本只包含商品字段（类目、品牌、型号、成色、配件、要价等），绝不写入任何账号凭证。
	ParsedJSON string
	// Decision 是最新筛选结论，取值为 buy、watch、pass；未筛选时为空串。
	// 取值合法性由应用层校验，本层不解释也不拒绝陌生取值。
	Decision string
	// ResaleFloorCents 是使用者人工录入的回收底价，单位为分；0 表示未录入，不等于零元。
	// 系统不做任何估算或抓取，该值只能由 UpdateResaleFloor 写入。
	ResaleFloorCents int64
	// ResaleFloorSource 是回收底价的来源说明（线下询价、经验值等），空串表示未录入。
	// 内容来自使用者自由输入，长度上限由应用层裁剪到 64 字符，绝不含任何账号凭证。
	ResaleFloorSource string
	// RiskFlagsJSON 是卖家原文红旗信号的 JSON 文本，数组元素形状由 adapter 负责与应用模型互转。
	// 本层不解释也不改写该文本；空串表示「尚未计算」（迁移前写入的历史行），与零条红旗的 '[]' 在适配器层归一为同一个空切片。
	// 红旗只包含规则元数据与原文摘录，绝不含账号凭证、提示词或模型生成内容。
	RiskFlagsJSON string
	// CreatedAtUnix 是记录创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// ResaleCandidates 是选品池候选的数据库访问入口。
type ResaleCandidates struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言，用于获取自增主键（PostgreSQL 走 RETURNING id）。
	Dialect Dialect
}

// resaleCandidateColumns 是读取选品池候选时统一使用的列清单。
// 新增列必须同时改本常量、scanResaleCandidate 的 Scan 顺序与 Create 的 INSERT 列/占位符/绑定参数。
// **刻意不改 Update 的 SET 子句**：Update 是整结构覆盖写回，若把新列加进 SET，
// 任何一处 Get/Update 配对漏字段都会让该列被静默清零；新列只允许经 UpdateResaleFloor 窄更新写入。
// risk_flags_json 同样只由 Create 写入：红旗由原文确定性计算且不可变，不存在需要改写的场景。
const resaleCandidateColumns = `id,user_id,raw_text,parsed_json,decision,resale_floor_cents,resale_floor_source,risk_flags_json,created_at_unix,updated_at_unix`

// resaleCandidateMaxLimit 是单次列表查询允许返回的硬上限，防止一次拉取过多候选撑爆内存。
// 取值与行情样本的硬上限同量级但更小：候选原文可达两万字符，远长于行情样本行。
// 超出时直接截断为该上限而不是报错：选品池列表只用于人工浏览，最新的若干条足以支撑决策，
// 报错会让用户连已有候选都看不到；被截断的部分仍可通过单条 Get 按 id 读取。
const resaleCandidateMaxLimit = 500

// scanResaleCandidate 把一行查询结果读入选品池候选模型。
// scanner 同时兼容 *sql.Row 与 *sql.Rows，便于单条读取与列表遍历复用同一份列顺序。
func scanResaleCandidate(scanner interface{ Scan(...any) error }) (ResaleCandidate, error) {
	// candidate 保存当前扫描出的候选记录。
	var candidate ResaleCandidate
	// err 保存扫描该行时遇到的列类型或空值错误。
	// 参数顺序必须与 resaleCandidateColumns 逐位一致，否则会把后一列的值读进前一列且不会报错。
	err := scanner.Scan(&candidate.ID, &candidate.UserID, &candidate.RawText, &candidate.ParsedJSON,
		&candidate.Decision, &candidate.ResaleFloorCents, &candidate.ResaleFloorSource, &candidate.RiskFlagsJSON,
		&candidate.CreatedAtUnix, &candidate.UpdatedAtUnix)
	return candidate, err
}

// List 按创建时间倒序返回该用户的候选记录，同秒写入时按主键倒序保证稳定次序。
// 返回条数受 resaleCandidateMaxLimit 硬上限约束，超出部分直接截断（不报错）。
// 该上限是防爆手段而不是分页：调用方拿到的永远是「最新的 N 条」，因此必须能容忍结果被截断。
func (r *ResaleCandidates) List(ctx context.Context, userID int64) ([]ResaleCandidate, error) {
	// rows、err 保存按创建时间倒序的候选查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT `+resaleCandidateColumns+` FROM resale_candidates
		 WHERE user_id=? ORDER BY created_at_unix DESC, id DESC LIMIT ?`,
		userID, resaleCandidateMaxLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// candidates 保存读取到的候选记录；初始化为空切片，让「没有候选」序列化为空数组而不是 null。
	candidates := []ResaleCandidate{}
	for rows.Next() {
		// candidate、scanErr 保存当前行及其扫描错误。
		candidate, scanErr := scanResaleCandidate(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		candidates = append(candidates, candidate)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return candidates, nil
}

// Get 按用户隔离读取单条候选；不存在或不属于该用户时返回 ErrNotFound。
func (r *ResaleCandidates) Get(ctx context.Context, userID, id int64) (*ResaleCandidate, error) {
	// candidate、err 保存查询结果。
	candidate, err := scanResaleCandidate(r.DB.QueryRowContext(ctx,
		`SELECT `+resaleCandidateColumns+` FROM resale_candidates WHERE id=? AND user_id=?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &candidate, nil
}

// Create 写入新候选并返回主键；字段校验与解析结果编码由调用方在写入前完成。
func (r *ResaleCandidates) Create(ctx context.Context, candidate ResaleCandidate) (int64, error) {
	// id、err 保存新记录主键及写入错误。
	// 回收底价两列与 risk_flags_json 在新建时一并落库（调用方通常传零值）：应用层先落原文再回写解析结果，
	// 若 Create 不写这些列，首段写入就会留下「列存在但为 NULL」的中间态，与 NOT NULL 约束冲突。
	id, err := insertReturningID(ctx, r.DB, r.Dialect,
		`INSERT INTO resale_candidates (user_id, raw_text, parsed_json, decision, resale_floor_cents, resale_floor_source, risk_flags_json, created_at_unix, updated_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?)`,
		candidate.UserID, candidate.RawText, candidate.ParsedJSON, candidate.Decision,
		candidate.ResaleFloorCents, candidate.ResaleFloorSource, candidate.RiskFlagsJSON,
		candidate.CreatedAtUnix, candidate.UpdatedAtUnix)
	if err != nil {
		return 0, err
	}
	return id, nil
}

// Update 覆盖用户名下的候选内容；记录不存在或不属于该用户时返回 ErrNotFound。
// 只覆盖 raw_text、parsed_json、decision 与 updated_at_unix：创建时间与归属用户是不可变事实，
// 允许改写它们会让历史记录可被伪造归属。
//
// **回收底价两列（resale_floor_cents / resale_floor_source）刻意不在 SET 子句内**：
// 应用层有三条「Get 完整候选 → 只改几个字段 → 整结构 Update」路径（筛选写回结论、记录结论、录入回写解析结果），
// 一旦把这两列加进 SET，底价是否被保留就退化成「每处 Get/Update 都不漏字段」的约定，
// 任何一处漏读漏写都会让已录入的底价静默清零且不报错。底价只能经 UpdateResaleFloor 写入。
func (r *ResaleCandidates) Update(ctx context.Context, candidate ResaleCandidate) error {
	// res、err 保存更新结果。
	res, err := r.DB.ExecContext(ctx,
		`UPDATE resale_candidates SET raw_text=?, parsed_json=?, decision=?, updated_at_unix=?
		 WHERE id=? AND user_id=?`,
		candidate.RawText, candidate.ParsedJSON, candidate.Decision, candidate.UpdatedAtUnix,
		candidate.ID, candidate.UserID)
	if err != nil {
		return err
	}
	// affected 保存受影响行数，用于识别不存在或不属于该用户的记录。
	if affected, _ := res.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateResaleFloor 只更新用户名下候选的回收底价两列与更新时间；记录不存在或不属于该用户时返回 ErrNotFound。
// 这是回收底价的**唯一**写入路径：它与 Update 分开，使三条整结构覆盖写回路径在 SQL 层面就不可能清空底价。
// 不区分「不存在」与「存在但不属于该用户」，统一返回 ErrNotFound，避免泄漏他人候选是否存在。
// floorCents 是回收底价（分），非负由应用层校验；floorSource 是来源说明，长度由应用层裁剪。
func (r *ResaleCandidates) UpdateResaleFloor(ctx context.Context, userID, id, floorCents int64, floorSource string, updatedAtUnix int64) error {
	// res、err 保存更新结果。
	res, err := r.DB.ExecContext(ctx,
		`UPDATE resale_candidates SET resale_floor_cents=?, resale_floor_source=?, updated_at_unix=?
		 WHERE id=? AND user_id=?`,
		floorCents, floorSource, updatedAtUnix, id, userID)
	if err != nil {
		return err
	}
	// affected 保存受影响行数，用于识别不存在或不属于该用户的记录。
	if affected, _ := res.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

// Delete 删除用户名下的候选；记录不存在或不属于该用户时返回 ErrNotFound。
func (r *ResaleCandidates) Delete(ctx context.Context, userID, id int64) error {
	// res、err 保存删除结果。
	res, err := r.DB.ExecContext(ctx, `DELETE FROM resale_candidates WHERE id=? AND user_id=?`, id, userID)
	if err != nil {
		return err
	}
	// affected 保存受影响行数，用于识别不存在或不属于该用户的记录。
	if affected, _ := res.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}
