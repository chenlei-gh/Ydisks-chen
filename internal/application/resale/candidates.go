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
	// noteVisionDegradedPrefix 是多模态解析降级提示的前缀；视觉不可用时仍按纯文本录入，
	// 使用者必须知道这次解析没有看图，否则会把「没看到图片」误读成「图片里没问题」。
	noteVisionDegradedPrefix = "图片解析未生效，已按纯文本解析："
	// notePureImageNoVision 是纯图录入且未配置视觉模型时的降级提示：
	// 原文为空时纯文本解析没有任何内容可读，必须明确告知而不是假装解析成功。
	notePureImageNoVision = "未配置视觉模型，纯图片录入无法自动解析，需人工填写字段"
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
	// RiskFlags 是卖家原文命中的红旗信号；无红旗时为空切片（不得为 nil，否则会序列化成 null）。
	// 由 ExtractCandidateRiskFlags 从原文确定性算出，**独立于 AI 解析成败**，且只在创建时写入后不再变。
	RiskFlags []CandidateRiskFlag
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
// 服务本身不发起任何网络请求：解析能力由构造时注入的 CandidateParser 与 VisionCandidateParser 提供。
type CandidateService struct {
	// repo 保存选品池候选。
	repo CandidateRepository
	// parser 把粘贴文本解析为结构化字段；nil 表示未配置 AI，录入走降级路径。
	parser CandidateParser
	// images 按用户归属读取图片库字节；nil 表示未接入图片库，附图录入会在校验阶段被拒绝。
	images VisionImageSource
	// visionParser 把原文与实拍图交给多模态模型；nil 表示未配置视觉模型，附图录入降级为纯文本解析。
	visionParser VisionCandidateParser
	// now 返回当前 Unix 秒，用于写入创建与更新时间。
	now clock
}

// NewCandidateService 构造选品池服务并校验必需端口。
// parser 为 nil 是合法状态，表示未配置 AI：录入的候选 Parsed 保持零值并在 Notes 里标注需人工填写。
// 本构造器不接入图片库：附图录入会被明确拒绝，调用方需要附图能力时必须改用 NewCandidateServiceWithVision。
func NewCandidateService(repo CandidateRepository, parser CandidateParser) (*CandidateService, error) {
	return NewCandidateServiceWithVision(repo, parser, nil, nil)
}

// NewCandidateServiceWithVision 构造接入图片库与多模态解析的选品池服务。
// repo 为 nil 时返回错误；parser、images 与 visionParser 允许为 nil，分别表示未配置文本模型、
// 未接入图片库与未配置视觉模型——三者都是降级状态而不是错误，由录入方法在运行时明确标注。
func NewCandidateServiceWithVision(repo CandidateRepository, parser CandidateParser, images VisionImageSource, visionParser VisionCandidateParser) (*CandidateService, error) {
	if repo == nil {
		return nil, errors.New("选品池依赖端口不能为空")
	}
	// now 默认取系统时钟；秒级足够满足选品池时间粒度。
	return &CandidateService{
		repo: repo, parser: parser, images: images, visionParser: visionParser,
		now: func() int64 { return time.Now().Unix() },
	}, nil
}

// AddCandidate 录入一条纯文本候选：先落原文，再调用 AI 解析，最后把解析结果回写。
// AI 解析失败是降级而不是错误：原文必须保留，Notes 追加解析失败提示，返回 err 为 nil。
// 只有持久化失败才返回错误，此时原文可能已经入库，调用方应提示刷新而不是直接重试以免产生重复候选。
//
// 红旗由原文确定性算出并在首段落库时就写入，**不依赖解析结果**：未配置 AI 或解析失败时，
// 使用者仍然必须能看到避坑提醒，否则「AI 不可用」会同时带走解析与避坑两项能力。
func (s *CandidateService) AddCandidate(ctx context.Context, userID int64, rawText string) (Candidate, error) {
	// normalized、validationErr 保存去除首尾空白并通过长度校验的原文与校验失败原因。
	normalized, validationErr := normalizeCandidateRawText(rawText)
	if validationErr != nil {
		return Candidate{}, validationErr
	}
	// candidate、createErr 保存先落库的原文记录与写入失败原因；
	// 落库必须先于解析：原文是候选的唯一事实来源，解析失败不能反过来让原文进不了库。
	candidate, createErr := s.createCandidateRow(ctx, userID, normalized)
	if createErr != nil {
		return Candidate{}, createErr
	}
	return s.applyParsedCandidate(ctx, candidate, s.parseCandidate(ctx, userID, normalized))
}

// AddCandidateWithImages 录入一条可以带实拍图的候选：原文允许为空，但原文与图片不得同时为空。
//
// 写入顺序固定为：校验 → （附图时）读取并校验图片内容 → 原文先落库 → 解析 → 回写解析结果。
// 原文落库**必须先于解析**：原文是候选的唯一事实来源，解析降级或解析失败都不能反过来让原文进不了库；
// 附图路径的读图必须先于落库，因为图片不存在或不归属时不得写入任何数据
// （拒绝写入而不是录一条引用他人图片的候选）。
// 视觉降级**不构成录入错误**：原文必须保留，Notes 追加降级原因，使用者据此知道这次解析没有看图。
// 图片不存在或不属于该用户时返回 ErrImageNotFound 且不写入任何数据。
//
// 本方法是录入端点的唯一入口（纯文本录入也走这里）：两条路径都必须回传重复提示，
// 否则「同一件商品重复粘贴」只在附图时才提醒，使用者会得到不一致的录入口径。
// 无附图时本方法与 AddCandidate 逐字同序（先落库再解析），因此旧请求的行为不变。
// 红旗由原文确定性算出，与解析成败无关；重复提示在落库后由 findDuplicateOf 计算，不写库、不阻断录入。
func (s *CandidateService) AddCandidateWithImages(ctx context.Context, userID int64, rawText string, imageIDs []int64) (CandidateWithDuplicates, error) {
	// normalizedIDs、idsErr 保存归一化后的图片主键与校验失败原因。
	normalizedIDs, idsErr := normalizeImageIDs(imageIDs, "候选图片")
	if idsErr != nil {
		return CandidateWithDuplicates{}, idsErr
	}
	// normalizedText、textErr 保存去除首尾空白并通过长度校验的原文与校验失败原因。
	// 附图时原文允许为空（纯图路径）；无附图时必须非空，否则没有任何内容可以录入。
	normalizedText, textErr := normalizeOptionalCandidateRawText(rawText)
	if textErr != nil {
		return CandidateWithDuplicates{}, textErr
	}
	if len(normalizedIDs) == 0 && normalizedText == "" {
		return CandidateWithDuplicates{}, invalid("候选文本不能为空")
	}

	// 预算会话标识在本入口生成一次并沿 ctx 传递，使视觉解析失败回退纯文本解析时共享同一份会话预算。
	ctx = WithAIBudgetSession(ctx)
	// loadedImages 保存按主键顺序读取并已校验的图片；无附图时保持 nil。
	// 读图必须先于落库：任何一张读取失败都整体失败且不写入任何数据，不丢图降级后假装成功。
	var loadedImages []VisionImage
	if len(normalizedIDs) > 0 {
		if s.images == nil {
			return CandidateWithDuplicates{}, errors.New("候选图片读取端口未初始化")
		}
		// images、loadErr 保存读取结果与读取失败原因。
		images, loadErr := loadVisionImages(ctx, s.images, userID, normalizedIDs)
		if loadErr != nil {
			return CandidateWithDuplicates{}, loadErr
		}
		loadedImages = images
	}

	// candidate、createErr 保存先落库的原文记录与写入失败原因；落库先于解析，原文不因解析降级而丢失。
	candidate, createErr := s.createCandidateRow(ctx, userID, normalizedText)
	if createErr != nil {
		return CandidateWithDuplicates{}, createErr
	}
	// parsed 是本次录入使用的解析结果；纯文本路径与附图路径在这里分叉，两者都发生在原文已落库之后。
	// parsed 声明在落库之后，因此持久化失败时不会白耗一次模型调用。
	var parsed ParsedCandidate
	if len(normalizedIDs) > 0 {
		parsed = s.parseCandidateWithVision(ctx, userID, normalizedText, loadedImages)
	} else {
		parsed = s.parseCandidate(ctx, userID, normalizedText)
	}
	// stored、updateErr 保存回写解析结果后的候选与失败原因。
	stored, updateErr := s.applyParsedCandidate(ctx, candidate, parsed)
	if updateErr != nil {
		return CandidateWithDuplicates{}, updateErr
	}
	// duplicates、duplicateErr 保存重复候选主键与比对失败原因；
	// 比对失败不上抛：候选已经落库，把比对失败当成录入失败会让使用者以为没录进去而重复录入。
	duplicates, duplicateErr := findDuplicateOf(ctx, s.repo, userID, stored)
	if duplicateErr != nil {
		duplicates = []int64{}
	}
	return CandidateWithDuplicates{Candidate: stored, DuplicateOf: duplicates}, nil
}

// CandidateWithDuplicates 是一条候选与其重复提示的组合。
// 重复提示**不是候选的持久化字段**：它只在录入响应里出现，不落库、不进列表、不改任何既有候选行，
// 因此模型层保持 Candidate 不变，避免重复提示被误当成已确认的事实写进选品池。
type CandidateWithDuplicates struct {
	// Candidate 是落库后的完整候选。
	Candidate Candidate
	// DuplicateOf 是用户名下与该候选构成重复的既有候选主键；无重复时为空切片（不得为 nil）。
	DuplicateOf []int64
}

// createCandidateRow 先把原文与红旗落库并返回带主键的候选；解析结果此时仍为零值。
// 红旗在首段就写入，后续 Update 不碰该列：红旗由原文确定性算出，不依赖解析成败。
// rawText 必须已经通过校验；本方法不调用任何解析端口。
func (s *CandidateService) createCandidateRow(ctx context.Context, userID int64, rawText string) (Candidate, error) {
	// now 是本次录入使用的 Unix 秒，创建与更新共用同一时间戳。
	now := s.now()
	// candidate 是先落库的原文记录，解析结果此时仍为零值。
	candidate := Candidate{
		UserID: userID, RawText: rawText, RiskFlags: ExtractCandidateRiskFlags(rawText),
		CreatedAtUnix: now, UpdatedAtUnix: now,
	}
	// id、createErr 保存新候选主键与写入失败原因。
	id, createErr := s.repo.Create(ctx, candidate)
	if createErr != nil {
		return Candidate{}, createErr
	}
	candidate.ID = id
	return candidate, nil
}

// applyParsedCandidate 把解析结果回写到已落库的候选并返回完整候选。
// candidate 必须已经由 createCandidateRow 落库；parsed 由调用方按路径算好。
// 回写失败时原文已在库中，返回错误但不丢原文；调用方应提示刷新而不是直接重试以免产生重复候选。
func (s *CandidateService) applyParsedCandidate(ctx context.Context, candidate Candidate, parsed ParsedCandidate) (Candidate, error) {
	candidate.Parsed = parsed
	// updateErr 保存解析结果回写失败原因。
	if updateErr := s.repo.Update(ctx, candidate); updateErr != nil {
		return Candidate{}, fmt.Errorf("保存候选解析结果失败: %w", updateErr)
	}
	return candidate, nil
}

// parseCandidateWithVision 调用多模态端口并在失败时降级为纯文本解析。
// 降级原因写入 Notes：使用者必须知道这次解析没有看图，否则会把「没看到图片」误读成「图片里没问题」。
// 纯图录入（原文为空）且未配置视觉模型时没有任何内容可读，返回固定的需人工填写提示。
func (s *CandidateService) parseCandidateWithVision(ctx context.Context, userID int64, rawText string, images []VisionImage) ParsedCandidate {
	if s.visionParser == nil {
		if rawText == "" {
			return ParsedCandidate{Notes: []string{notePureImageNoVision}}
		}
		// parsed 是纯文本解析结果；追加降级说明后一并返回。
		parsed := s.parseCandidate(ctx, userID, rawText)
		parsed.Notes = appendVisionDegradedNote(parsed.Notes, "未配置视觉模型")
		return parsed
	}
	// parsed、parseErr 保存多模态解析结果与失败原因。
	parsed, parseErr := s.visionParser.ParseCandidate(ctx, userID, rawText, images)
	if parseErr == nil {
		return normalizeParsedCandidateNotes(parsed)
	}
	if rawText == "" {
		return ParsedCandidate{Notes: []string{noteVisionDegradedPrefix + clipCandidateRunes(parseErr.Error(), maxCandidateNoteRunes)}}
	}
	// reason 是收敛到提示长度上限的降级原因；失败原因由适配器保证不含凭证。
	reason := clipCandidateRunes(parseErr.Error(), maxCandidateNoteRunes)
	// fallback 是纯文本解析结果；视觉失败后仍然必须给使用者一份可核对的结构化字段。
	fallback := s.parseCandidate(ctx, userID, rawText)
	fallback.Notes = appendVisionDegradedNote(fallback.Notes, reason)
	return fallback
}

// appendVisionDegradedNote 在提示列表头部插入一条视觉降级说明，并保证总条数不超上限。
// notes 是已有提示列表；reason 是不含凭证的降级原因；返回值是插入后的提示列表。
func appendVisionDegradedNote(notes []string, reason string) []string {
	// degraded 是完整的降级提示文本。
	degraded := clipCandidateRunes(noteVisionDegradedPrefix+reason, maxCandidateNoteRunes)
	if len(notes) >= maxCandidateNotes {
		// 已满时替换最后一条而不是丢弃降级说明：降级说明比模型给的末尾提示更重要。
		merged := make([]string, 0, maxCandidateNotes)
		merged = append(merged, degraded)
		merged = append(merged, notes[:maxCandidateNotes-1]...)
		return merged
	}
	// merged 是插入降级说明后的提示列表，容量按上限预留。
	merged := make([]string, 0, maxCandidateNotes)
	merged = append(merged, degraded)
	merged = append(merged, notes...)
	return merged
}

// normalizeParsedCandidateNotes 收敛多模态解析返回的提示：丢弃空提示、裁剪单条长度并限制总条数。
// parsed 是多模态端口返回的解析结果；返回值是提示已收敛的解析结果。
func normalizeParsedCandidateNotes(parsed ParsedCandidate) ParsedCandidate {
	// notes 保存收敛后的提示，容量按上限预留。
	notes := make([]string, 0, maxCandidateNotes)
	// note 是当前遍历的模型提示原文。
	for _, note := range parsed.Notes {
		if len(notes) >= maxCandidateNotes {
			break
		}
		// trimmed 是去除首尾空白后的提示。
		trimmed := strings.TrimSpace(note)
		if trimmed == "" {
			continue
		}
		notes = append(notes, clipCandidateRunes(trimmed, maxCandidateNoteRunes))
	}
	parsed.Notes = notes
	return parsed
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

// maxCandidateNotes 是单条候选保留的待人工核对提示条数上限，避免模型把提示当成正文倾倒。
const maxCandidateNotes = 20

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

// normalizeOptionalCandidateRawText 校验允许为空的候选原文；返回可直接入库的文本。
// 附图录入时原文允许为空（纯图路径），因此只做长度校验；空串由调用方结合图片数量判断是否拒绝。
func normalizeOptionalCandidateRawText(rawText string) (string, error) {
	// normalized 是去除首尾空白后的原文。
	normalized := strings.TrimSpace(rawText)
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
