package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// resaleInspectionImageIDsPayload 是验货实拍图主键集合在 image_ids_json 列里的持久化形状。
// 持久化的是一个 JSON 数组而不是对象：列语义就是「一组图片库主键」，用裸数组能让库里的值自解释，
// 也让空集合与「列还没写」两种状态在读取时天然同义（都表示没有附图）。
// 该结构只保存图片库主键，绝不写入外链地址、账号凭证或图片字节。
type resaleInspectionImageIDsPayload []int64

// ResaleInspectionRepository 把验货记录数据库仓储适配为应用层 InspectionRepository 端口。
// 本适配器是 image_ids_json 与应用模型之间唯一的编解码点：db 包只原样读写文本，
// 不理解也不依赖应用模型；本适配器也不提供更新与删除方法，与应用层「验货是追加式事实记录」的约束一致。
type ResaleInspectionRepository struct {
	// store 提供验货记录表访问。
	store *db.Store
}

// NewResaleInspectionRepository 创建验货记录适配器。
// store 缺失时仍会构造成功，由 validate 在每个方法入口拒绝，避免半构造对象被误用。
func NewResaleInspectionRepository(store *db.Store) *ResaleInspectionRepository {
	return &ResaleInspectionRepository{store: store}
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
func (r *ResaleInspectionRepository) validate() error {
	if r == nil || r.store == nil || r.store.ResaleInspections == nil {
		return errors.New("验货记录数据库适配器未初始化")
	}
	return nil
}

// encodeResaleImageIDs 把图片库主键集合编码为持久化 JSON 文本。
// 空集合编码为空串而不是 "[]"：应用层保证空集合就是「没有附图」，两种写法在读取时等价，
// 写空串能让历史行与新行在库里的形状保持最小，不引入无意义的空数组噪声。
// imageIDs 是待编码的图片库主键集合；返回值是可入库的 JSON 文本与编码失败原因。
func encodeResaleImageIDs(imageIDs []int64) (string, error) {
	if len(imageIDs) == 0 {
		return "", nil
	}
	// payload 是与持久化格式对齐的中间形状，用它承载而不是直接序列化切片，
	// 这样持久化格式后续要加字段时不需要改应用模型。
	payload := resaleInspectionImageIDsPayload(imageIDs)
	// encoded、marshalErr 保存编码结果与编码失败原因。
	encoded, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		return "", fmt.Errorf("编码图片主键集合失败: %w", marshalErr)
	}
	return string(encoded), nil
}

// decodeResaleImageIDs 把持久化 JSON 文本还原为图片库主键集合。
// 空串表示未附图，直接返回空集合。
// 文本损坏时必须返回错误而不是回退空集合：空集合会让「验货时确实附了实拍证据」被静默降级成「没有证据」，
// 而验货记录是上架门禁的唯一依据，静默降级等于把门禁的前提抹掉。错误信息不包含 JSON 正文。
// raw 是库里的 JSON 文本；返回值是还原后的图片库主键集合与解码失败原因。
func decodeResaleImageIDs(raw string) ([]int64, error) {
	if raw == "" {
		return []int64{}, nil
	}
	// payload 保存解码出的持久化形状。
	var payload resaleInspectionImageIDsPayload
	// unmarshalErr 保存解码失败原因。
	if unmarshalErr := json.Unmarshal([]byte(raw), &payload); unmarshalErr != nil {
		return nil, fmt.Errorf("图片主键集合已损坏，需重新录入验货记录: %w", unmarshalErr)
	}
	if payload == nil {
		return []int64{}, nil
	}
	return []int64(payload), nil
}

// mapResaleInspectionError 把数据库不存在错误转换为应用层错误；其余错误原样返回。
// 数据库连接等基础设施错误不能被误映射成「没有验货记录」，否则门禁会把故障当成正常状态放行。
func mapResaleInspectionError(err error) error {
	if errors.Is(err, db.ErrNotFound) {
		return resaleapp.ErrInspectionNotFound
	}
	return err
}

// resaleInspectionModel 把数据库验货记录转换为应用模型。
// row 是数据库验货记录行；返回值是应用验货模型与图片主键解码失败原因。
func resaleInspectionModel(row db.ResaleInspection) (resaleapp.Inspection, error) {
	// imageIDs、decodeErr 保存还原后的图片主键集合与解码失败原因。
	imageIDs, decodeErr := decodeResaleImageIDs(row.ImageIDsJSON)
	if decodeErr != nil {
		return resaleapp.Inspection{}, decodeErr
	}
	return resaleapp.Inspection{
		ID: row.ID, UserID: row.UserID, PurchaseID: row.PurchaseID, Result: row.Result,
		Unboxed: row.Unboxed, Accessories: row.Accessories, SerialNo: row.SerialNo, FlawNote: row.FlawNote,
		ImageIDs: imageIDs, InspectedAtUnix: row.InspectedAtUnix, CreatedAtUnix: row.CreatedAtUnix,
	}, nil
}

// List 按写入顺序返回该采购单名下的全部验货记录，最新的排在最后。
func (r *ResaleInspectionRepository) List(ctx context.Context, userID, purchaseID int64) ([]resaleapp.Inspection, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、queryErr 保存数据库查询结果与失败原因。
	rows, queryErr := r.store.ResaleInspections.List(ctx, userID, purchaseID)
	if queryErr != nil {
		return nil, queryErr
	}
	// inspections 保存转换后的应用模型；初始化为空切片，让「没有验货记录」序列化为空数组而不是 null。
	inspections := make([]resaleapp.Inspection, 0, len(rows))
	// row 是当前待转换的数据库验货记录。
	for _, row := range rows {
		// inspection、convertErr 保存当前行转换结果与失败原因；任一行损坏都必须报错，不能只跳过这一行。
		inspection, convertErr := resaleInspectionModel(row)
		if convertErr != nil {
			return nil, convertErr
		}
		inspections = append(inspections, inspection)
	}
	return inspections, nil
}

// Latest 读取该采购单最新一条验货记录；没有任何记录时返回应用层 ErrInspectionNotFound。
// 这是上架门禁的唯一数据来源，因此「不存在」必须与「读取失败」严格区分。
func (r *ResaleInspectionRepository) Latest(ctx context.Context, userID, purchaseID int64) (resaleapp.Inspection, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.Inspection{}, err
	}
	// row、queryErr 保存数据库查询结果与失败原因。
	row, queryErr := r.store.ResaleInspections.Latest(ctx, userID, purchaseID)
	if queryErr != nil {
		return resaleapp.Inspection{}, mapResaleInspectionError(queryErr)
	}
	// inspection、convertErr 保存转换结果与图片主键解码失败原因。
	inspection, convertErr := resaleInspectionModel(*row)
	if convertErr != nil {
		return resaleapp.Inspection{}, convertErr
	}
	return inspection, nil
}

// Create 追加一条验货记录并返回主键；图片主键集合在此处编码后入库。
func (r *ResaleInspectionRepository) Create(ctx context.Context, inspection resaleapp.Inspection) (int64, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return 0, err
	}
	// imageIDsJSON、encodeErr 保存编码后的图片主键集合与编码失败原因。
	imageIDsJSON, encodeErr := encodeResaleImageIDs(inspection.ImageIDs)
	if encodeErr != nil {
		return 0, encodeErr
	}
	return r.store.ResaleInspections.Create(ctx, db.ResaleInspection{
		UserID: inspection.UserID, PurchaseID: inspection.PurchaseID, Result: inspection.Result,
		Unboxed: inspection.Unboxed, Accessories: inspection.Accessories, SerialNo: inspection.SerialNo,
		FlawNote: inspection.FlawNote, ImageIDsJSON: imageIDsJSON,
		InspectedAtUnix: inspection.InspectedAtUnix, CreatedAtUnix: inspection.CreatedAtUnix,
	})
}

// 编译期确认适配器满足应用层端口。
var _ resaleapp.InspectionRepository = (*ResaleInspectionRepository)(nil)
