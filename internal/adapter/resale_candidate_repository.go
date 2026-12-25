package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// resaleParsedCandidatePayload 是解析结果在 parsed_json 列里的持久化形状。
// 键名与单位完全对齐应用模型（金额为分），因此持久化与还原都不需要任何换算；
// 该结构只保存商品字段，绝不写入任何账号凭证。
// 用独立结构而不是直接序列化应用模型：持久化格式一旦被应用模型的字段变动带着走，
// 历史记录就会在下次读取时静默变形，两层之间必须有一道显式的格式边界。
type resaleParsedCandidatePayload struct {
	// Category 是类目文本。
	Category string `json:"category"`
	// Brand 是品牌文本。
	Brand string `json:"brand"`
	// Model 是型号文本。
	Model string `json:"model"`
	// Condition 是成色原文摘录。
	Condition string `json:"condition"`
	// Accessories 是配件清单原文摘录。
	Accessories string `json:"accessories"`
	// FreeShipping 表示卖家是否标注包邮。
	FreeShipping bool `json:"free_shipping"`
	// AskPriceCents 是卖家要价，单位为分；0 表示要价未知，0 不代表免费。
	AskPriceCents int64 `json:"ask_price_cents"`
	// AskShippingCents 是卖家收取的运费，单位为分；包邮或未知时为 0。
	AskShippingCents int64 `json:"ask_shipping_cents"`
	// SourceItemID 是文本中出现的商品标识。
	SourceItemID string `json:"source_item_id"`
	// SourceURL 是文本中出现的商品链接，仅作人工核对依据。
	SourceURL string `json:"source_url"`
	// Confidence 是字段名到置信标记的映射。
	Confidence map[string]string `json:"confidence"`
	// Notes 是待人工核对提示。
	Notes []string `json:"notes"`
}

// ResaleCandidateRepository 把选品池数据库仓储适配为应用层 CandidateRepository 端口。
// 本适配器是 parsed_json 与应用解析模型之间唯一的编解码点：db 包只原样读写文本，不理解也不依赖应用模型。
type ResaleCandidateRepository struct {
	// store 提供选品池候选表访问。
	store *db.Store
}

// NewResaleCandidateRepository 创建选品池适配器。
func NewResaleCandidateRepository(store *db.Store) *ResaleCandidateRepository {
	return &ResaleCandidateRepository{store: store}
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
func (r *ResaleCandidateRepository) validate() error {
	if r == nil || r.store == nil || r.store.ResaleCandidates == nil {
		return errors.New("选品池数据库适配器未初始化")
	}
	return nil
}

// encodeResaleParsedCandidate 把应用解析模型编码为持久化 JSON 文本。
// 完全零值的解析结果编码为空串：应用层先落原文再回写解析结果，中间态没有解析内容，
// 写一段无意义的空对象会让「尚未解析」与「解析过但字段全空」在库里无法区分。
// parsed 是候选的解析结果；返回值是可入库的 JSON 文本与编码失败原因。
func encodeResaleParsedCandidate(parsed resaleapp.ParsedCandidate) (string, error) {
	// zero 是解析模型的零值，用它判定「是否完全没有解析内容」。
	var zero resaleapp.ParsedCandidate
	// payload 是与持久化格式对齐的中间结构。
	payload := resaleParsedCandidatePayload{
		Category: parsed.Category, Brand: parsed.Brand, Model: parsed.Model, Condition: parsed.Condition,
		Accessories: parsed.Accessories, FreeShipping: parsed.FreeShipping,
		AskPriceCents: parsed.AskPriceCents, AskShippingCents: parsed.AskShippingCents,
		SourceItemID: parsed.SourceItemID, SourceURL: parsed.SourceURL,
		Confidence: parsed.Confidence, Notes: parsed.Notes,
	}
	if reflect.DeepEqual(parsed, zero) {
		return "", nil
	}
	// encoded、marshalErr 保存编码结果与失败原因。
	encoded, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		return "", fmt.Errorf("编码候选解析结果失败: %w", marshalErr)
	}
	return string(encoded), nil
}

// decodeResaleParsedCandidate 把持久化 JSON 文本还原为应用解析模型。
// 空串表示尚未解析，直接返回零值模型。
// 文本损坏时必须返回错误而不是回退零值：零值解析结果会让四层筛选在空字段上算出看似正常的结论，
// 而候选原文才是唯一事实来源，静默降级会让使用者误以为结论可信。错误信息不包含 JSON 正文，避免把卖家原文带进日志。
// raw 是库里的 JSON 文本；返回值是还原后的解析模型与解码失败原因。
func decodeResaleParsedCandidate(raw string) (resaleapp.ParsedCandidate, error) {
	if raw == "" {
		return resaleapp.ParsedCandidate{}, nil
	}
	// payload 保存解码出的持久化形状。
	var payload resaleParsedCandidatePayload
	// unmarshalErr 保存解码失败原因。
	if unmarshalErr := json.Unmarshal([]byte(raw), &payload); unmarshalErr != nil {
		return resaleapp.ParsedCandidate{}, fmt.Errorf("候选解析结果已损坏，需重新解析: %w", unmarshalErr)
	}
	return resaleapp.ParsedCandidate{
		Category: payload.Category, Brand: payload.Brand, Model: payload.Model, Condition: payload.Condition,
		Accessories: payload.Accessories, FreeShipping: payload.FreeShipping,
		AskPriceCents: payload.AskPriceCents, AskShippingCents: payload.AskShippingCents,
		SourceItemID: payload.SourceItemID, SourceURL: payload.SourceURL,
		Confidence: payload.Confidence, Notes: payload.Notes,
	}, nil
}

// resaleCandidateModel 把数据库候选转换为应用模型。
// row 是数据库候选行；返回值是应用候选模型与解析结果解码失败原因。
func resaleCandidateModel(row db.ResaleCandidate) (resaleapp.Candidate, error) {
	// parsed、decodeErr 保存还原后的解析模型与解码失败原因。
	parsed, decodeErr := decodeResaleParsedCandidate(row.ParsedJSON)
	if decodeErr != nil {
		return resaleapp.Candidate{}, decodeErr
	}
	return resaleapp.Candidate{
		ID: row.ID, UserID: row.UserID, RawText: row.RawText, Parsed: parsed,
		Decision:          row.Decision,
		ResaleFloorCents:  row.ResaleFloorCents,
		ResaleFloorSource: row.ResaleFloorSource,
		CreatedAtUnix:     row.CreatedAtUnix, UpdatedAtUnix: row.UpdatedAtUnix,
	}, nil
}

// mapResaleCandidateError 把数据库不存在错误转换为应用层错误；其余错误原样返回。
func mapResaleCandidateError(err error) error {
	if errors.Is(err, db.ErrNotFound) {
		return resaleapp.ErrCandidateNotFound
	}
	return err
}

// List 返回用户名下的全部候选，按创建时间倒序；条数上限由 db 层收敛。
func (r *ResaleCandidateRepository) List(ctx context.Context, userID int64) ([]resaleapp.Candidate, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、queryErr 保存数据库查询结果与失败原因。
	rows, queryErr := r.store.ResaleCandidates.List(ctx, userID)
	if queryErr != nil {
		return nil, queryErr
	}
	// candidates 保存转换后的应用模型；初始化为空切片，让「没有候选」序列化为空数组而不是 null。
	candidates := make([]resaleapp.Candidate, 0, len(rows))
	// row 是当前待转换的数据库候选。
	for _, row := range rows {
		// candidate、convertErr 保存当前行转换结果与失败原因；任一行损坏都必须报错，不能只跳过这一行。
		candidate, convertErr := resaleCandidateModel(row)
		if convertErr != nil {
			return nil, convertErr
		}
		candidates = append(candidates, candidate)
	}
	return candidates, nil
}

// Get 读取用户名下的单条候选；不存在或不属于该用户时返回应用层 ErrCandidateNotFound。
func (r *ResaleCandidateRepository) Get(ctx context.Context, userID, id int64) (resaleapp.Candidate, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.Candidate{}, err
	}
	// row、queryErr 保存数据库查询结果与失败原因。
	row, queryErr := r.store.ResaleCandidates.Get(ctx, userID, id)
	if queryErr != nil {
		return resaleapp.Candidate{}, mapResaleCandidateError(queryErr)
	}
	// candidate、convertErr 保存转换结果与解析结果解码失败原因。
	candidate, convertErr := resaleCandidateModel(*row)
	if convertErr != nil {
		return resaleapp.Candidate{}, convertErr
	}
	return candidate, nil
}

// Create 写入新候选并返回主键；解析结果在此处编码后入库。
func (r *ResaleCandidateRepository) Create(ctx context.Context, candidate resaleapp.Candidate) (int64, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return 0, err
	}
	// parsedJSON、encodeErr 保存编码后的解析结果与编码失败原因。
	parsedJSON, encodeErr := encodeResaleParsedCandidate(candidate.Parsed)
	if encodeErr != nil {
		return 0, encodeErr
	}
	return r.store.ResaleCandidates.Create(ctx, db.ResaleCandidate{
		UserID: candidate.UserID, RawText: candidate.RawText, ParsedJSON: parsedJSON, Decision: candidate.Decision,
		ResaleFloorCents: candidate.ResaleFloorCents, ResaleFloorSource: candidate.ResaleFloorSource,
		CreatedAtUnix: candidate.CreatedAtUnix, UpdatedAtUnix: candidate.UpdatedAtUnix,
	})
}

// Update 覆盖用户名下的候选；不存在或不属于该用户时返回应用层 ErrCandidateNotFound。
// 创建时间与归属用户由 db 层排除在可写字段之外，因此这里不需要也不允许重写它们。
// 回收底价两列同样不在 db 层 Update 的可写字段内：应用层三条整结构覆盖写回路径因此不会清空底价。
func (r *ResaleCandidateRepository) Update(ctx context.Context, candidate resaleapp.Candidate) error {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return err
	}
	// parsedJSON、encodeErr 保存编码后的解析结果与编码失败原因。
	parsedJSON, encodeErr := encodeResaleParsedCandidate(candidate.Parsed)
	if encodeErr != nil {
		return encodeErr
	}
	return mapResaleCandidateError(r.store.ResaleCandidates.Update(ctx, db.ResaleCandidate{
		ID: candidate.ID, UserID: candidate.UserID, RawText: candidate.RawText, ParsedJSON: parsedJSON,
		Decision: candidate.Decision, UpdatedAtUnix: candidate.UpdatedAtUnix,
	}))
}

// UpdateResaleFloor 只更新用户名下候选的回收底价两列与更新时间；不存在或不属于该用户时返回应用层 ErrCandidateNotFound。
// 本方法是回收底价的唯一写入路径，与 Update 分开正是为了让三条整结构覆盖写回路径无法清空底价。
func (r *ResaleCandidateRepository) UpdateResaleFloor(ctx context.Context, userID, id, floorCents int64, floorSource string, updatedAtUnix int64) error {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return err
	}
	return mapResaleCandidateError(r.store.ResaleCandidates.UpdateResaleFloor(ctx, userID, id, floorCents, floorSource, updatedAtUnix))
}

// Delete 删除用户名下的候选；不存在或不属于该用户时返回应用层 ErrCandidateNotFound。
func (r *ResaleCandidateRepository) Delete(ctx context.Context, userID, id int64) error {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return err
	}
	return mapResaleCandidateError(r.store.ResaleCandidates.Delete(ctx, userID, id))
}

// 编译期确认适配器满足应用层端口。
var _ resaleapp.CandidateRepository = (*ResaleCandidateRepository)(nil)
