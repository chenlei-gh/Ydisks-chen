package resale

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// maxCandidateRawTextRunes 是候选原文长度上限（按 Unicode 字符计）；整段聊天记录可以粘贴，但不得撑爆存储与模型费用。
	maxCandidateRawTextRunes = 20000
	// maxCandidateNoteRunes 是单条待人工核对提示的字符上限；解析失败原因来自外部文本，必须收敛后才能入库。
	maxCandidateNoteRunes = 200
	// maxCandidateResaleFloorSourceRunes 是回收底价来源说明的字符上限；与 mysql 迁移的 VARCHAR(64) 保持一致，
	// 超长只截断不报错：来源说明是自由文本，拒绝会让使用者连正常的详细说明都写不进去。
	maxCandidateResaleFloorSourceRunes = 64
	// noteUnconfiguredAI 是未配置 AI 时的降级提示：候选仍然入库，结构化字段改由人工补齐。
	noteUnconfiguredAI = "未配置 AI，需人工填写字段"
	// noteParseFailedPrefix 是解析失败降级提示的前缀，后面拼接不含任何凭证的失败原因。
	noteParseFailedPrefix = "AI 解析失败："
)

// candidateDecisions 是筛选结论允许的全部取值；空串表示尚未筛选，结论由后续筛选用例写入。
var candidateDecisions = map[string]struct{}{
	"buy":   {},
	"watch": {},
	"pass":  {},
}

// ParsedCandidate 是 AI 从整段粘贴文本中拆出的结构化字段。
// 每个字段都带置信标记，低置信必须人工核对；本结构不包含任何真伪或真实成色结论。
type ParsedCandidate struct {
	// Category 是类目文本，来自模型对原文的归类，不保证与平台类目一致。
	Category string
	// Brand 是品牌文本；原文未提及时为空串。
	Brand string
	// Model 是型号文本；原文未提及时为空串。
	Model string
	// Condition 是成色原文摘录，只保留卖家措辞，不做真实成色判断。
	Condition string
	// Accessories 是配件清单原文摘录。
	Accessories string
	// FreeShipping 表示卖家是否包邮；无法识别时为 false，必须人工核对。
	FreeShipping bool
	// AskPriceCents 是卖家要价，单位为分；无法识别时为 0，0 不代表免费。
	AskPriceCents int64
	// AskShippingCents 是卖家收取的运费，单位为分；包邮或无法识别时为 0。
	AskShippingCents int64
	// SourceItemID 是文本中出现的商品 ID；无法识别时为空串。
	SourceItemID string
	// SourceURL 是文本中出现的商品链接，仅作人工核对依据；无法识别时为空串。
	SourceURL string
	// Confidence 是字段名到置信度的映射，取值只能是 high、medium、low；缺省视为 low。
	Confidence map[string]string
	// Notes 是待人工核对提示，例如图文一致性、字段缺失、价格存疑。
	Notes []string
}

// CandidateParser 是候选文本结构化解析端口，由本包（消费者）定义。
// 实现方只负责调用模型服务并把结果归一化为 ParsedCandidate，不得判断真伪或真实成色。
type CandidateParser interface {
	// Parse 把整段粘贴文本解析为结构化候选；rawText 去除首尾空白后为空时返回 ValidationError。
	// userID 是发起解析的用户，必须原样传给实现方：AI API Key 属于敏感设置，
	// 实现方只能通过带访问审计的受控读取按该用户身份取用，不得绕过审计直接读明文。
	Parse(ctx context.Context, userID int64, rawText string) (ParsedCandidate, error)
}

// Candidate 是选品池中的一条候选记录（应用模型）；金额单位一律为分。
type Candidate struct {
	// ID 是候选主键，新建前为 0。
	ID int64
	// UserID 是候选所属用户；选品是人工行为，因此按用户归属而不是按账号归属。
	UserID int64
	// RawText 是使用者粘贴的整段原文，是候选的唯一事实来源。
	RawText string
	// Parsed 是 AI 解析结果；解析降级时只保留提示，字段保持零值。
	Parsed ParsedCandidate
	// Decision 是最新筛选结论，取值为 buy、watch、pass；未筛选时为空串。
	Decision string
	// ResaleFloorCents 是使用者人工录入的回收底价，单位为分；0 表示未录入，不等于零元。
	// 只用于与行情中位价并列展示，不参与任何定价或筛选判定。
	ResaleFloorCents int64
	// ResaleFloorSource 是回收底价的来源说明（线下询价、经验值等），空串表示未录入。
	ResaleFloorSource string
	// CreatedAtUnix 是记录创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// CandidateRepository 是选品池持久化端口。
type CandidateRepository interface {
	// List 返回用户名下的全部候选。
	List(ctx context.Context, userID int64) ([]Candidate, error)
	// Get 读取用户名下的单条候选；不存在或不属于该用户时返回 ErrCandidateNotFound。
	Get(ctx context.Context, userID, id int64) (Candidate, error)
	// Create 写入新候选并返回主键。
	Create(ctx context.Context, candidate Candidate) (int64, error)
	// Update 覆盖已有候选；不存在或不属于该用户时返回 ErrCandidateNotFound。
	// 该方法**不写回收底价两列**：底价只能经 UpdateResaleFloor 写入。
	Update(ctx context.Context, candidate Candidate) error
	// UpdateResaleFloor 只更新用户名下候选的回收底价两列与更新时间；不存在或不属于该用户时返回 ErrCandidateNotFound。
	// floorCents 是回收底价（分），floorSource 是来源说明，updatedAtUnix 是本次更新的 Unix 秒。
	UpdateResaleFloor(ctx context.Context, userID, id, floorCents int64, floorSource string, updatedAtUnix int64) error
	// Delete 删除用户名下的候选；不存在或不属于该用户时返回 ErrCandidateNotFound。
	Delete(ctx context.Context, userID, id int64) error
}

// ErrCandidateNotFound 表示候选不存在或不属于当前用户。
var ErrCandidateNotFound = errors.New("候选商品不存在")

// CandidateService 负责候选录入、AI 解析编排与选品池增删改查。
// 服务本身不发起任何网络请求：解析能力由构造时注入的 CandidateParser 提供。
type CandidateService struct {
	// repo 保存选品池候选。
	repo CandidateRepository
	// parser 把粘贴文本解析为结构化字段；nil 表示未配置 AI，录入走降级路径。
	parser CandidateParser
	// now 返回当前 Unix 秒，用于写入创建与更新时间。
	now clock
}

// NewCandidateService 构造选品池服务并校验必需端口。
// parser 为 nil 是合法状态，表示未配置 AI：录入的候选 Parsed 保持零值并在 Notes 里标注需人工填写。
func NewCandidateService(repo CandidateRepository, parser CandidateParser) (*CandidateService, error) {
	if repo == nil {
		return nil, errors.New("选品池依赖端口不能为空")
	}
	// now 默认取系统时钟；秒级足够满足选品池时间粒度。
	return &CandidateService{repo: repo, parser: parser, now: func() int64 { return time.Now().Unix() }}, nil
}

// AddCandidate 录入一条候选：先落原文，再调用 AI 解析，最后把解析结果回写。
// AI 解析失败是降级而不是错误：原文必须保留，Notes 追加解析失败提示，返回 err 为 nil。
// 只有持久化失败才返回错误，此时原文可能已经入库，调用方应提示刷新而不是直接重试以免产生重复候选。
func (s *CandidateService) AddCandidate(ctx context.Context, userID int64, rawText string) (Candidate, error) {
	// normalized、validationErr 保存去除首尾空白并通过长度校验的原文与校验失败原因。
	normalized, validationErr := normalizeCandidateRawText(rawText)
	if validationErr != nil {
		return Candidate{}, validationErr
	}
	// now 是本次录入使用的 Unix 秒，创建与更新共用同一时间戳。
	now := s.now()
	// candidate 是先落库的原文记录，解析结果此时仍为零值。
	candidate := Candidate{UserID: userID, RawText: normalized, CreatedAtUnix: now, UpdatedAtUnix: now}
	// id、createErr 保存新候选主键与写入失败原因。
	id, createErr := s.repo.Create(ctx, candidate)
	if createErr != nil {
		return Candidate{}, createErr
	}
	candidate.ID = id
	candidate.Parsed = s.parseCandidate(ctx, userID, normalized)
	// updateErr 保存解析结果回写失败原因；原文已在库中，不会因为解析降级而丢失。
	if updateErr := s.repo.Update(ctx, candidate); updateErr != nil {
		return Candidate{}, fmt.Errorf("保存候选解析结果失败: %w", updateErr)
	}
	return candidate, nil
}

// UpdateCandidateResaleFloor 记录使用者人工录入的回收底价并返回读回的完整候选；floorCents 为 0 表示清空底价。
// 底价与行情中位价并列展示，不参与任何定价或筛选判定（本批 screening.go 零改动）。
// floorCents 为负时返回 ValidationError 且不触碰持久化；来源说明去除首尾空白后超长时截断而不是拒绝。
// floorCents 为 0 时来源说明一并归零：库里不允许出现「没有底价却有来源说明」的自相矛盾记录。
// 候选不存在或不属于该用户时返回 ErrCandidateNotFound。
// 返回值是窄更新后重新读回的权威行（而不是本地拼装）：调用方需要拿到裁剪后的来源说明与新的更新时间，
// 拿本地拼装的值会让响应与库内事实存在偏差。
func (s *CandidateService) UpdateCandidateResaleFloor(ctx context.Context, userID, id, floorCents int64, floorSource string) (Candidate, error) {
	if floorCents < 0 {
		return Candidate{}, invalid("回收底价不能为负")
	}
	// normalizedSource 是去除首尾空白并裁剪到上限后的来源说明；清空底价时强制为空串，保持两列语义一致。
	normalizedSource := clipCandidateRunes(strings.TrimSpace(floorSource), maxCandidateResaleFloorSourceRunes)
	if floorCents == 0 {
		normalizedSource = ""
	}
	// updateErr 保存窄更新的失败原因；底价是唯一写入路径，写入失败必须报错而不是静默成功。
	if updateErr := s.repo.UpdateResaleFloor(ctx, userID, id, floorCents, normalizedSource, s.now()); updateErr != nil {
		return Candidate{}, updateErr
	}
	return s.repo.Get(ctx, userID, id)
}

// ListCandidates 返回用户名下的全部候选。
func (s *CandidateService) ListCandidates(ctx context.Context, userID int64) ([]Candidate, error) {
	return s.repo.List(ctx, userID)
}

// GetCandidate 返回用户名下的单条候选；不存在时返回 ErrCandidateNotFound。
func (s *CandidateService) GetCandidate(ctx context.Context, userID, id int64) (Candidate, error) {
	return s.repo.Get(ctx, userID, id)
}

// DeleteCandidate 删除用户名下的候选；不存在时返回 ErrCandidateNotFound。
func (s *CandidateService) DeleteCandidate(ctx context.Context, userID, id int64) error {
	return s.repo.Delete(ctx, userID, id)
}

// UpdateCandidateDecision 记录最新筛选结论；decision 只能是 buy、watch、pass 或空串（清空结论）。
// 结论非法时返回 ValidationError 且不触碰持久化；候选不存在时返回 ErrCandidateNotFound。
func (s *CandidateService) UpdateCandidateDecision(ctx context.Context, userID, id int64, decision string) error {
	// normalized 是去除首尾空白后的结论值。
	normalized := strings.TrimSpace(decision)
	// allowed 表示该结论是否在允许集合内；空串表示清空结论。
	_, allowed := candidateDecisions[normalized]
	if !allowed && normalized != "" {
		return invalid("筛选结论无效")
	}
	// existing、getErr 保存更新前的候选，用于保留原文与解析结果。
	existing, getErr := s.repo.Get(ctx, userID, id)
	if getErr != nil {
		return getErr
	}
	existing.Decision = normalized
	existing.UpdatedAtUnix = s.now()
	return s.repo.Update(ctx, existing)
}

// parseCandidate 调用解析端口并把失败降级为待人工核对提示；解析失败不构成录入错误。
// userID 原样传给解析端口，供其按该用户身份受控读取敏感 AI 配置并留下访问审计。
// 解析失败原因由适配器保证不含凭证，这里只做长度收敛，避免外部文本撑爆提示字段。
func (s *CandidateService) parseCandidate(ctx context.Context, userID int64, rawText string) ParsedCandidate {
	if s.parser == nil {
		return ParsedCandidate{Notes: []string{noteUnconfiguredAI}}
	}
	// parsed、parseErr 保存解析结果与失败原因；失败时丢弃解析值，只保留提示。
	parsed, parseErr := s.parser.Parse(ctx, userID, rawText)
	if parseErr != nil {
		// reason 是收敛到提示长度上限的失败原因。
		reason := clipCandidateRunes(parseErr.Error(), maxCandidateNoteRunes)
		return ParsedCandidate{Notes: []string{noteParseFailedPrefix + reason}}
	}
	return parsed
}

// normalizeCandidateRawText 去除首尾空白并校验候选原文；返回可直接入库的文本。
func normalizeCandidateRawText(rawText string) (string, error) {
	// normalized 是去除首尾空白后的原文。
	normalized := strings.TrimSpace(rawText)
	if normalized == "" {
		return "", invalid("候选文本不能为空")
	}
	if utf8.RuneCountInString(normalized) > maxCandidateRawTextRunes {
		return "", invalid(fmt.Sprintf("候选文本不超过 %d 个字符", maxCandidateRawTextRunes))
	}
	return normalized, nil
}

// clipCandidateRunes 按 Unicode 字符截断文本，防止外部文本切出半个多字节字符后入库。
func clipCandidateRunes(value string, limit int) string {
	// runes 是按字符边界切分的文本序列。
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
