package db

import (
	"context"
	"database/sql"
	"errors"
)

// ResaleInspection 对应 resale_inspections，记录一次实物验货的结论与证据。
// 验货是事实记录：重复验货只能新增行，本层不提供任何覆盖或删除方法，覆盖会毁掉证据。
// image_ids_json 以原始 JSON 文本保存图片库主键集合，由 adapter 负责与应用模型互转；
// 本层不做任何 JSON 编解码，也不解释字段含义。
type ResaleInspection struct {
	// ID 是验货记录主键，新建前为 0。
	ID int64
	// UserID 是验货记录所属用户；验货是人工行为，因此按用户归属而不是按账号归属。
	UserID int64
	// PurchaseID 是被验货的采购单主键。
	PurchaseID int64
	// Result 是验货结论，取值为 pass 或 fail；取值合法性由应用层校验，本层不解释也不拒绝陌生取值。
	Result string
	// Unboxed 表示到货时是否已拆封；false 表示原封未拆。
	Unboxed bool
	// Accessories 是实际到货的配件清单文本。
	Accessories string
	// SerialNo 是实物序列号文本，供后续售后核对。
	SerialNo string
	// FlawNote 是瑕疵说明文本；未发现瑕疵时为空串。
	FlawNote string
	// ImageIDsJSON 是验货实拍图的图片库主键集合的 JSON 文本；为空串表示未附图。
	// 只接受图片库主键，不接受外链 URL，也不保存图片字节。
	ImageIDsJSON string
	// InspectedAtUnix 是实际验货时间（Unix 秒），0 表示未填写。
	InspectedAtUnix int64
	// CreatedAtUnix 是记录写入时间（Unix 秒）。
	CreatedAtUnix int64
}

// ResaleInspections 是验货记录的数据库访问入口。
type ResaleInspections struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言，用于获取自增主键（PostgreSQL 走 RETURNING id）。
	Dialect Dialect
}

// resaleInspectionColumns 是读取验货记录时统一使用的列清单。
const resaleInspectionColumns = `id,user_id,purchase_id,result,unboxed,accessories,serial_no,flaw_note,` +
	`image_ids_json,inspected_at_unix,created_at_unix`

// scanResaleInspection 把一行查询结果读入验货记录模型。
// scanner 同时兼容 *sql.Row 与 *sql.Rows，便于单条读取与列表遍历复用同一份列顺序。
func scanResaleInspection(scanner interface{ Scan(...any) error }) (ResaleInspection, error) {
	// inspection 保存当前扫描出的验货记录。
	var inspection ResaleInspection
	// unboxed 保存数据库里的 0/1 整型拆封标记，读出后转成布尔。
	var unboxed int
	// err 保存扫描该行时遇到的列类型或空值错误。
	err := scanner.Scan(&inspection.ID, &inspection.UserID, &inspection.PurchaseID, &inspection.Result,
		&unboxed, &inspection.Accessories, &inspection.SerialNo, &inspection.FlawNote,
		&inspection.ImageIDsJSON, &inspection.InspectedAtUnix, &inspection.CreatedAtUnix)
	inspection.Unboxed = unboxed != 0
	return inspection, err
}

// List 按写入顺序返回该采购单名下的全部验货记录，最新的排在最后。
// 追加式记录不做分页：同一采购单的验货次数是人工行为，条数天然受限。
func (r *ResaleInspections) List(ctx context.Context, userID, purchaseID int64) ([]ResaleInspection, error) {
	// rows、err 保存按主键升序的验货记录查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT `+resaleInspectionColumns+` FROM resale_inspections
		 WHERE user_id=? AND purchase_id=? ORDER BY id ASC`, userID, purchaseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// inspections 保存读取到的验货记录；初始化为空切片，让「没有记录」序列化为空数组而不是 null。
	inspections := []ResaleInspection{}
	for rows.Next() {
		// inspection、scanErr 保存当前行及其扫描错误。
		inspection, scanErr := scanResaleInspection(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		inspections = append(inspections, inspection)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return inspections, nil
}

// Latest 读取该采购单最新一条验货记录；没有任何记录时返回 ErrNotFound。
// 门禁与草稿生成都以最新一条的结论为准：追加式记录不能覆盖，因此「最新」就是当前有效结论。
func (r *ResaleInspections) Latest(ctx context.Context, userID, purchaseID int64) (*ResaleInspection, error) {
	// inspection、err 保存查询结果。
	inspection, err := scanResaleInspection(r.DB.QueryRowContext(ctx,
		`SELECT `+resaleInspectionColumns+` FROM resale_inspections
		 WHERE user_id=? AND purchase_id=? ORDER BY id DESC LIMIT 1`, userID, purchaseID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &inspection, nil
}

// Create 追加一条验货记录并返回主键；字段校验由调用方在写入前完成。
// 本层不提供 Update 与 Delete：验货是事实记录，覆盖或删除会让后续门禁读到被伪造的结论。
func (r *ResaleInspections) Create(ctx context.Context, inspection ResaleInspection) (int64, error) {
	// id、err 保存新记录主键及写入错误。
	id, err := insertReturningID(ctx, r.DB, r.Dialect,
		`INSERT INTO resale_inspections
		 (user_id, purchase_id, result, unboxed, accessories, serial_no, flaw_note, image_ids_json, inspected_at_unix, created_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?,?)`,
		inspection.UserID, inspection.PurchaseID, inspection.Result, boolToInt(inspection.Unboxed),
		inspection.Accessories, inspection.SerialNo, inspection.FlawNote, inspection.ImageIDsJSON,
		inspection.InspectedAtUnix, inspection.CreatedAtUnix)
	if err != nil {
		return 0, err
	}
	return id, nil
}
