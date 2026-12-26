package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// resaleDraftLocationPayload 是发货地八字段在 location_json 列里的持久化形状。
// 键名与单位完全对齐应用模型（经纬度为十进制度），因此持久化与还原都不需要任何换算。
// 用独立结构而不是直接序列化应用模型：持久化格式一旦被应用模型的字段变动带着走，
// 历史草稿就会在下次读取时静默变形，两层之间必须有一道显式的格式边界。
// 该结构只保存发货地信息，绝不写入任何账号凭证。
type resaleDraftLocationPayload struct {
	// Area 是发货地的区县名称。
	Area string `json:"area"`
	// City 是发货地的城市名称。
	City string `json:"city"`
	// DivisionID 是平台行政区划标识。
	DivisionID string `json:"division_id"`
	// Longitude 是发货地经度。
	Longitude float64 `json:"longitude"`
	// Latitude 是发货地纬度。
	Latitude float64 `json:"latitude"`
	// POIID 是地图服务返回的兴趣点标识。
	POIID string `json:"poi_id"`
	// POIName 是地图服务返回的兴趣点名称。
	POIName string `json:"poi_name"`
	// Province 是发货地的省份名称。
	Province string `json:"province"`
}

// ResaleDraftRepository 把上架草稿数据库仓储适配为应用层 DraftRepository 端口。
// 本适配器是 location_json 与 image_ids_json 两列与应用模型之间唯一的编解码点：
// db 包只原样读写文本，不理解也不依赖应用模型。
type ResaleDraftRepository struct {
	// store 提供上架草稿表访问。
	store *db.Store
}

// NewResaleDraftRepository 创建上架草稿适配器。
// store 缺失时仍会构造成功，由 validate 在每个方法入口拒绝，避免半构造对象被误用。
func NewResaleDraftRepository(store *db.Store) *ResaleDraftRepository {
	return &ResaleDraftRepository{store: store}
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
func (r *ResaleDraftRepository) validate() error {
	if r == nil || r.store == nil || r.store.ResaleDrafts == nil {
		return errors.New("上架草稿数据库适配器未初始化")
	}
	return nil
}

// encodeResaleDraftLocation 把应用发货地编码为持久化 JSON 文本。
// nil 发货地编码为空串：草稿允许在填写发货地之前保存，发布时才由应用层强制要求发货地齐全，
// 空串能让「尚未填写发货地」在库里保持可辨识的最小形状。
// location 是待编码的应用发货地；返回值是可入库的 JSON 文本与编码失败原因。
func encodeResaleDraftLocation(location *resaleapp.DraftLocation) (string, error) {
	if location == nil {
		return "", nil
	}
	// payload 是与持久化格式对齐的中间结构。
	payload := resaleDraftLocationPayload{
		Area: location.Area, City: location.City, DivisionID: location.DivisionID,
		Longitude: location.Longitude, Latitude: location.Latitude,
		POIID: location.POIID, POIName: location.POIName, Province: location.Province,
	}
	// encoded、marshalErr 保存编码结果与编码失败原因。
	encoded, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		return "", fmt.Errorf("编码发货地失败: %w", marshalErr)
	}
	return string(encoded), nil
}

// decodeResaleDraftLocation 把持久化 JSON 文本还原为应用发货地。
// 空串表示尚未填写发货地，直接返回 nil，与应用层「nil 表示尚未填写」的口径一致。
// 文本损坏时必须返回错误而不是回退 nil：回退 nil 会让一条本来已经填好发货地的草稿
// 在发布时才报「必须选择发货地」，使用者会以为是自己漏填，实际是数据已损坏。错误信息不包含 JSON 正文。
// raw 是库里的 JSON 文本；返回值是还原后的应用发货地与解码失败原因。
func decodeResaleDraftLocation(raw string) (*resaleapp.DraftLocation, error) {
	if raw == "" {
		return nil, nil
	}
	// payload 保存解码出的持久化形状。
	var payload resaleDraftLocationPayload
	// unmarshalErr 保存解码失败原因。
	if unmarshalErr := json.Unmarshal([]byte(raw), &payload); unmarshalErr != nil {
		return nil, fmt.Errorf("发货地数据已损坏，需重新定位并保存: %w", unmarshalErr)
	}
	return &resaleapp.DraftLocation{
		Area: payload.Area, City: payload.City, DivisionID: payload.DivisionID,
		Longitude: payload.Longitude, Latitude: payload.Latitude,
		POIID: payload.POIID, POIName: payload.POIName, Province: payload.Province,
	}, nil
}

// mapResaleDraftError 把数据库不存在错误转换为应用层错误；其余错误原样返回。
// 数据库连接等基础设施错误不能被误映射成「草稿不存在」，否则调用方会按「草稿不存在」去重新创建。
func mapResaleDraftError(err error) error {
	if errors.Is(err, db.ErrNotFound) {
		return resaleapp.ErrDraftNotFound
	}
	return err
}

// resaleDraftModel 把数据库草稿转换为应用模型。
// row 是数据库草稿行；返回值是应用草稿模型与 JSON 列解码失败原因。
func resaleDraftModel(row db.ResaleDraft) (resaleapp.Draft, error) {
	// location、locationErr 保存还原后的发货地与解码失败原因。
	location, locationErr := decodeResaleDraftLocation(row.LocationJSON)
	if locationErr != nil {
		return resaleapp.Draft{}, locationErr
	}
	// imageIDs、imageErr 保存还原后的实拍图主键集合与解码失败原因。
	imageIDs, imageErr := decodeResaleImageIDs(row.ImageIDsJSON)
	if imageErr != nil {
		return resaleapp.Draft{}, imageErr
	}
	return resaleapp.Draft{
		ID: row.ID, UserID: row.UserID, PurchaseID: row.PurchaseID, ListedCookieID: row.ListedCookieID,
		Title: row.Title, Description: row.Description, PriceCents: row.PriceCents,
		OriginalPriceCents: row.OriginalPriceCents, Quantity: row.Quantity,
		PostageMode: row.PostageMode, PostageCents: row.PostageCents, Location: location,
		CatID: row.CatID, CatName: row.CatName, ChannelCatID: row.ChannelCatID, TBCatID: row.TBCatID,
		ImageIDs: imageIDs, Status: row.Status,
		PublishedItemID: row.PublishedItemID, PublishedItemURL: row.PublishedItemURL,
		WriteDegradedReason: row.WriteDegradedReason,
		CreatedAtUnix:       row.CreatedAtUnix, UpdatedAtUnix: row.UpdatedAtUnix,
		DelistedAtUnix: row.DelistedAtUnix,
	}, nil
}

// resaleDraftRow 把应用草稿转换为数据库行；两列 JSON 在此处编码。
// draft 是待转换的应用草稿；返回值是数据库草稿行与 JSON 编码失败原因。
func resaleDraftRow(draft resaleapp.Draft) (db.ResaleDraft, error) {
	// locationJSON、locationErr 保存编码后的发货地与编码失败原因。
	locationJSON, locationErr := encodeResaleDraftLocation(draft.Location)
	if locationErr != nil {
		return db.ResaleDraft{}, locationErr
	}
	// imageIDsJSON、imageErr 保存编码后的实拍图主键集合与编码失败原因。
	imageIDsJSON, imageErr := encodeResaleImageIDs(draft.ImageIDs)
	if imageErr != nil {
		return db.ResaleDraft{}, imageErr
	}
	return db.ResaleDraft{
		ID: draft.ID, UserID: draft.UserID, PurchaseID: draft.PurchaseID, ListedCookieID: draft.ListedCookieID,
		Title: draft.Title, Description: draft.Description, PriceCents: draft.PriceCents,
		OriginalPriceCents: draft.OriginalPriceCents, Quantity: draft.Quantity,
		PostageMode: draft.PostageMode, PostageCents: draft.PostageCents, LocationJSON: locationJSON,
		CatID: draft.CatID, CatName: draft.CatName, ChannelCatID: draft.ChannelCatID, TBCatID: draft.TBCatID,
		ImageIDsJSON: imageIDsJSON, Status: draft.Status,
		PublishedItemID: draft.PublishedItemID, PublishedItemURL: draft.PublishedItemURL,
		WriteDegradedReason: draft.WriteDegradedReason,
		CreatedAtUnix:       draft.CreatedAtUnix, UpdatedAtUnix: draft.UpdatedAtUnix,
		DelistedAtUnix: draft.DelistedAtUnix,
	}, nil
}

// List 按创建时间倒序返回用户名下的全部草稿；条数上限由 db 层收敛。
func (r *ResaleDraftRepository) List(ctx context.Context, userID int64) ([]resaleapp.Draft, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、queryErr 保存数据库查询结果与失败原因。
	rows, queryErr := r.store.ResaleDrafts.List(ctx, userID)
	if queryErr != nil {
		return nil, queryErr
	}
	// drafts 保存转换后的应用模型；初始化为空切片，让「没有草稿」序列化为空数组而不是 null。
	drafts := make([]resaleapp.Draft, 0, len(rows))
	// row 是当前待转换的数据库草稿。
	for _, row := range rows {
		// draft、convertErr 保存当前行转换结果与失败原因；任一行损坏都必须报错，不能只跳过这一行。
		draft, convertErr := resaleDraftModel(row)
		if convertErr != nil {
			return nil, convertErr
		}
		drafts = append(drafts, draft)
	}
	return drafts, nil
}

// Get 读取用户名下的单条草稿；不存在或不属于该用户时返回应用层 ErrDraftNotFound。
func (r *ResaleDraftRepository) Get(ctx context.Context, userID, id int64) (resaleapp.Draft, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.Draft{}, err
	}
	// row、queryErr 保存数据库查询结果与失败原因。
	row, queryErr := r.store.ResaleDrafts.Get(ctx, userID, id)
	if queryErr != nil {
		return resaleapp.Draft{}, mapResaleDraftError(queryErr)
	}
	// draft、convertErr 保存转换结果与 JSON 列解码失败原因。
	draft, convertErr := resaleDraftModel(*row)
	if convertErr != nil {
		return resaleapp.Draft{}, convertErr
	}
	return draft, nil
}

// Create 写入新草稿并返回主键；发货地与实拍图主键集合在此处编码后入库。
func (r *ResaleDraftRepository) Create(ctx context.Context, draft resaleapp.Draft) (int64, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return 0, err
	}
	// row、rowErr 保存编码后的数据库行与编码失败原因。
	row, rowErr := resaleDraftRow(draft)
	if rowErr != nil {
		return 0, rowErr
	}
	return r.store.ResaleDrafts.Create(ctx, row)
}

// Update 覆盖用户名下的草稿；不存在或不属于该用户时返回应用层 ErrDraftNotFound。
// 创建时间与归属用户由 db 层排除在可写字段之外，因此这里不需要也不允许重写它们。
func (r *ResaleDraftRepository) Update(ctx context.Context, draft resaleapp.Draft) error {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return err
	}
	// row、rowErr 保存编码后的数据库行与编码失败原因。
	row, rowErr := resaleDraftRow(draft)
	if rowErr != nil {
		return rowErr
	}
	return mapResaleDraftError(r.store.ResaleDrafts.Update(ctx, row))
}

// Delete 删除用户名下的草稿；不存在或不属于该用户时返回应用层 ErrDraftNotFound。
func (r *ResaleDraftRepository) Delete(ctx context.Context, userID, id int64) error {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return err
	}
	return mapResaleDraftError(r.store.ResaleDrafts.Delete(ctx, userID, id))
}

// 编译期确认适配器满足应用层端口。
var _ resaleapp.DraftRepository = (*ResaleDraftRepository)(nil)
