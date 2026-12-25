package resale

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// maxDraftTitleRunes 是草稿标题长度上限，与数据库列宽一致。
	maxDraftTitleRunes = 255
	// maxDraftDescriptionRunes 是草稿描述长度上限，防止超大文本撑爆详情接口与平台请求体。
	maxDraftDescriptionRunes = 5000
	// maxDraftIDRunes 是类目与上架账号标识的长度上限，与数据库列宽一致。
	maxDraftIDRunes = 128
	// maxDraftQuantity 是单件实物转卖允许的最大库存数量；转卖是单件生意，超过 1 的库存没有业务含义。
	maxDraftQuantity = 1
	// draftStatusDraft 是可编辑的草稿状态。
	draftStatusDraft = "draft"
	// draftStatusPublished 是已上架状态；该状态下草稿锁定，不允许再编辑或删除。
	draftStatusPublished = "published"
	// draftStatusUncertain 是远端结果不确定状态；该状态永久禁止自动重放，只能由人工核对后处理。
	draftStatusUncertain = "uncertain"
	// maxDraftDegradedReasonRunes 是写稿降级原因的长度上限；降级原因来自外部错误，必须收敛后才能入库与回显。
	maxDraftDegradedReasonRunes = 200
	// degradedReasonUnconfiguredAI 是未配置 AI 时的降级原因。
	degradedReasonUnconfiguredAI = "未配置 AI，标题与描述来自确定性模板，需人工审核"
	// degradedReasonWriteFailedPrefix 是写稿失败降级原因的前缀，后面拼接的失败原因必须先脱敏再落库。
	degradedReasonWriteFailedPrefix = "AI 写稿失败，标题与描述来自确定性模板，需人工审核："
)

// degradedReasonSecretPatterns 是降级原因中必须擦除的凭证形态，按下标与 degradedReasonRedactions 一一对应。
// 应用层不能信任写稿端口的错误文本：端口契约无法约束实现方，而降级原因会持久化并通过 API 回显，
// 因此必须在这里做确定性脱敏，而不是依赖「当前适配器恰好不返回凭证」。
// 匹配顺序不可调整：地址内嵌身份与 Cookie 头必须先整体擦除，否则其中的 user:pass 或分号分隔的
// 多个键值会被后续窄规则切碎后残留；Bearer/Basic 必须先于键值规则，否则「Authorization: Bearer」
// 会把授权方案当键值擦掉而留下后面的令牌本体。
var degradedReasonSecretPatterns = []*regexp.Regexp{
	// urlUserinfoPattern 匹配「协议://用户:密码@」形式的地址内嵌身份。
	regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.\-]*://)[^/\s?#@]*@`),
	// cookieHeaderPattern 匹配 Cookie 头的整段值（含分号分隔的多个键值），直到空白或引号为止。
	regexp.MustCompile(`(?i)\bcookie\s*[:=]\s*[^\s"',;]+(?:\s*;\s*[^\s"',;]+)*`),
	// authSchemePattern 匹配 Bearer 与 Basic 授权方案后面的令牌本体。
	regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=\-]+`),
	// secretKeyValuePattern 匹配「敏感键名 + 分隔符 + 值」形式；键名允许带前后缀，
	// 否则 _tb_token_ 这类平台内部键会被漏掉而把值留在降级原因里。
	regexp.MustCompile(`(?i)(api[_-]?key|token|secret|password|passwd|authorization)[\w\-]*\s*[:=]\s*["']?[^\s"',;&]+`),
	// vendorKeyPattern 匹配 sk- 前缀的厂商密钥，覆盖没有键名的裸密钥形态。
	regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{8,}`),
}

// degradedReasonRedactions 与 degradedReasonSecretPatterns 按下标对应，给出擦除后的占位文本。
// 占位文本保留键名或协议前缀，让使用者仍能看出「这里原本是一个凭证」，而不是把整条原因抹成空白。
var degradedReasonRedactions = []string{"${1}***@", "Cookie=***", "${1} ***", "${1}=***", "sk-***"}

// draftPostageModes 是草稿邮费模式允许的全部取值，与平台发布接口支持的模式保持一致。
var draftPostageModes = map[string]struct{}{
	"free":  {},
	"fixed": {},
}

// ErrDraftNotFound 表示草稿不存在或不属于当前用户。
var ErrDraftNotFound = errors.New("上架草稿不存在")

// ErrDraftLocked 表示草稿已上架或远端结果不确定，不允许再编辑或删除。
var ErrDraftLocked = errors.New("草稿已锁定，不能修改或删除")

// ErrDraftPublishUncertain 表示远端发布结果不确定；草稿被标记为不确定后永久禁止自动重放。
var ErrDraftPublishUncertain = errors.New("上架发布结果不确定，需人工核对")

// DraftLocation 是实物发布必需的八字段发货地。
// 平台要求合法发货地才能发布实物商品，因此这八个字段必须由使用者在前端定位选择后写入；
// 本包不做自动定位，因为城市文本无法构造合法发货地。
type DraftLocation struct {
	// Area 是发货地的区县名称。
	Area string `json:"area"`
	// City 是发货地的城市名称。
	City string `json:"city"`
	// DivisionID 是平台行政区划标识，非空才能通过平台校验。
	DivisionID string `json:"division_id"`
	// Longitude 是发货地经度，合法范围为 [-180, 180]。
	Longitude float64 `json:"longitude"`
	// Latitude 是发货地纬度，合法范围为 [-90, 90]。
	Latitude float64 `json:"latitude"`
	// POIID 是地图服务返回的兴趣点标识，可为空串。
	POIID string `json:"poi_id"`
	// POIName 是地图服务返回的兴趣点名称，可为空串。
	POIName string `json:"poi_name"`
	// Province 是发货地的省份名称，非空才能通过平台校验。
	Province string `json:"province"`
}

// Draft 是待上架实物商品的应用模型；金额单位一律为分。
// 草稿本身不触发任何平台请求；发布复用既有单品发布能力，因此本模型不保存图片字节。
type Draft struct {
	// ID 是草稿主键，新建前为 0。
	ID int64
	// UserID 是草稿所属用户；上架是人工行为，因此按用户归属而不是按账号归属。
	UserID int64
	// PurchaseID 是草稿对应的采购单主键。
	PurchaseID int64
	// ListedCookieID 是执行上架的账号标识；发布前必须由使用者选定。
	ListedCookieID string
	// Title 是商品标题。
	Title string
	// Description 是商品描述。
	Description string
	// PriceCents 是售价，单位为分。
	PriceCents int64
	// OriginalPriceCents 是原价，单位为分；0 表示不展示原价。
	OriginalPriceCents int64
	// Quantity 是库存数量；转卖是单件生意，本批固定为 1。
	Quantity int
	// PostageMode 是邮费模式，取值为 free 或 fixed。
	PostageMode string
	// PostageCents 是邮费金额，单位为分；包邮时为 0。
	PostageCents int64
	// Location 是实物发布必需的发货地；nil 表示尚未填写，发布时会被拒绝。
	Location *DraftLocation
	// CatID 是闲鱼类目主键。
	CatID string
	// CatName 是闲鱼类目名称。
	CatName string
	// ChannelCatID 是闲鱼频道类目主键。
	ChannelCatID string
	// TBCatID 是可选的淘宝类目主键。
	TBCatID string
	// ImageIDs 是实拍图的图片库主键集合；只接受图片库主键，不接受外链 URL，也不保存图片字节。
	ImageIDs []int64
	// Status 是草稿状态，取值为 draft（可编辑）、published（已上架，锁定）或 uncertain（远端结果不确定，永久禁止自动重放）。
	Status string
	// PublishedItemID 是发布成功后平台返回的商品标识；未发布时为空串。
	PublishedItemID string
	// PublishedItemURL 是发布成功后平台返回的商品详情地址；未发布时为空串。
	PublishedItemURL string
	// WriteDegradedReason 是写稿降级原因；空串表示未降级（AI 正常写稿）。
	// 非空时表示标题与描述来自确定性模板而不是 AI 生成，使用者必须人工审核后才发布。
	// 该列不接受请求传入：只能由写稿流程写入，编辑草稿时必须从已存在记录继承，
	// 否则一次普通编辑就会静默抹掉降级事实，让使用者误以为文案是 AI 写的。
	WriteDegradedReason string
	// CreatedAtUnix 是记录创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// DraftWriteInput 是 AI 写稿端口的输入，只包含允许被摘录的采购事实。
// 该结构刻意不含任何真伪或真实成色结论字段：写稿端口不得判断真伪，也不得判断真实成色。
type DraftWriteInput struct {
	// PurchaseTitle 是采购台账记录的买入标题。
	PurchaseTitle string
	// Category 是采购台账记录的类目文本。
	Category string
	// ConditionNote 是采购台账记录的成色备注原文；写稿端口只能摘录，不得改写或升级为断言。
	ConditionNote string
	// Accessories 是采购台账记录的配件清单原文。
	Accessories string
	// SerialNo 是验货记录中的序列号文本。
	SerialNo string
	// FlawNote 是验货记录中的瑕疵说明原文；写稿端口必须如实摘录，不得淡化。
	FlawNote string
	// Unboxed 表示到货时是否已拆封。
	Unboxed bool
}

// DraftWriteResult 是 AI 写稿端口的输出，携带可直接入库的标题、描述与降级原因。
// 降级原因与标题、描述一起交给调用方：草稿表已有 write_degraded_reason 列，
// 使用者必须能从页面上看到「这份文案不是 AI 写的」，而不是只能从文案风格里猜。
type DraftWriteResult struct {
	// Title 是生成的上架标题。
	Title string
	// Description 是生成的上架描述。
	Description string
	// DegradedReason 是写稿降级原因；空串表示 AI 正常写稿。
	// 内容可能来自外部错误；应用层落库前统一做脱敏与长度收敛（见 redactDraftDegradedReason），
	// 写稿端口实现方不需要自己擦除凭证，但也不得依赖本包兜底而主动写入任何凭证。
	DegradedReason string
}

// DraftWriter 是上架文案生成端口，由本包（消费者）定义。
// 实现方只能摘录输入里的原文，不得生成主观断言（正品、成色良好、无瑕疵等），不得判断真伪或真实成色。
type DraftWriter interface {
	// WriteDraft 为一次上架生成标题与描述。
	// userID 是发起写稿的用户，必须原样传给实现方：AI API Key 属于敏感设置，
	// 实现方只能通过带访问审计的受控读取按该用户身份取用，不得绕过审计直接读明文。
	WriteDraft(ctx context.Context, userID int64, input DraftWriteInput) (DraftWriteResult, error)
}

// DraftPublishInput 是草稿发布端口的入参，携带已通过门禁校验的草稿内容与实拍图主键集合。
// 该结构使用本包自己的形状，不引入平台发布用例的类型，从而让本包不依赖具体发布实现。
type DraftPublishInput struct {
	// UserID 是发起发布的用户标识。
	UserID int64
	// CookieID 是执行发布的账号标识。
	CookieID string
	// DraftID 是被发布的草稿主键，用于构造稳定的发布操作标识。
	DraftID int64
	// Title 是商品标题。
	Title string
	// Description 是商品描述。
	Description string
	// PriceCents 是售价，单位为分。
	PriceCents int64
	// OriginalPriceCents 是原价，单位为分。
	OriginalPriceCents int64
	// Quantity 是库存数量。
	Quantity int
	// PostageMode 是邮费模式。
	PostageMode string
	// PostageCents 是邮费金额，单位为分。
	PostageCents int64
	// Location 是发货地八字段；发布前必须已通过本包校验。
	Location DraftLocation
	// CatID 是闲鱼类目主键。
	CatID string
	// CatName 是闲鱼类目名称。
	CatName string
	// ChannelCatID 是闲鱼频道类目主键。
	ChannelCatID string
	// TBCatID 是可选的淘宝类目主键。
	TBCatID string
	// ImageIDs 是实拍图的图片库主键集合；实现方负责按主键从图片库读出字节。
	ImageIDs []int64
}

// DraftPublishResult 是草稿发布端口的出参。
type DraftPublishResult struct {
	// ItemID 是平台商品标识。
	ItemID string
	// ItemURL 是平台商品详情地址。
	ItemURL string
}

// DraftPublisher 是草稿发布端口，由本包（消费者）定义。
// 实现方必须复用既有单品发布能力（走操作账本），不得另建第二条平台发布路径，
// 也不得走批量发布（批量发布会自动追加确认发货动作，误建卡密自动化规则）。
type DraftPublisher interface {
	// PublishDraft 发布一件实物商品。
	// 结果不确定（远端可能已执行）时必须返回包装 ErrDraftPublishUncertain 的错误，
	// 调用方据此把草稿标记为不确定并永久禁止自动重放。
	PublishDraft(ctx context.Context, input DraftPublishInput) (DraftPublishResult, error)
}

// DraftRepository 是上架草稿持久化端口。
type DraftRepository interface {
	// List 按创建时间倒序返回用户名下的草稿。
	List(ctx context.Context, userID int64) ([]Draft, error)
	// Get 读取用户名下的单条草稿；不存在或不属于该用户时返回 ErrDraftNotFound。
	Get(ctx context.Context, userID, id int64) (Draft, error)
	// Create 写入新草稿并返回主键。
	Create(ctx context.Context, draft Draft) (int64, error)
	// Update 覆盖用户名下的草稿；不存在或不属于该用户时返回 ErrDraftNotFound。
	Update(ctx context.Context, draft Draft) error
	// Delete 删除用户名下的草稿；不存在或不属于该用户时返回 ErrDraftNotFound。
	Delete(ctx context.Context, userID, id int64) error
}

// DraftService 负责草稿生成、编辑、状态机与发布编排。
// 草稿生成与发布都以「最新验货结论必须为通过」为前置门禁；发布本身由注入的 DraftPublisher 完成。
type DraftService struct {
	// drafts 保存上架草稿。
	drafts DraftRepository
	// purchases 读取采购单事实，用于生成草稿与回写上架结果。
	purchases PurchaseRepository
	// inspections 提供上架门禁的唯一判断口径。
	inspections *InspectionService
	// writer 生成标题与描述；nil 表示未配置 AI，生成走确定性模板降级。
	writer DraftWriter
	// publisher 执行平台发布；nil 表示本服务不具备发布能力，调用发布时返回明确错误。
	publisher DraftPublisher
	// now 返回当前 Unix 秒，用于写入创建与更新时间。
	now clock
}

// NewDraftService 构造草稿服务并校验必需端口。
// writer 与 publisher 为 nil 都是合法状态：前者表示未配置 AI 时走模板降级，
// 后者表示组合根没有接入发布能力，此时只有发布调用会失败，草稿生成与编辑照常可用。
func NewDraftService(drafts DraftRepository, purchases PurchaseRepository, inspections *InspectionService, writer DraftWriter, publisher DraftPublisher) (*DraftService, error) {
	if drafts == nil || purchases == nil || inspections == nil {
		return nil, errors.New("上架草稿服务依赖端口不能为空")
	}
	// now 默认取系统时钟；秒级足够满足草稿时间粒度。
	return &DraftService{
		drafts: drafts, purchases: purchases, inspections: inspections,
		writer: writer, publisher: publisher,
		now: func() int64 { return time.Now().Unix() },
	}, nil
}

// ListDrafts 返回用户名下的全部草稿，按创建时间倒序排列。
func (s *DraftService) ListDrafts(ctx context.Context, userID int64) ([]Draft, error) {
	return s.drafts.List(ctx, userID)
}

// GetDraft 返回用户名下的单条草稿；不存在时返回 ErrDraftNotFound。
func (s *DraftService) GetDraft(ctx context.Context, userID, id int64) (Draft, error) {
	return s.drafts.Get(ctx, userID, id)
}

// CreateDraft 为一条已通过验货的采购单生成上架草稿。
// 未验货或最新结论非通过时返回 ErrInspectionNotFound 或 ErrInspectionNotPassed，且不写入任何数据。
// 调用方留空标题或描述时由 AI 写稿端口填充；未配置 AI 或写稿失败时降级为确定性模板，不阻断草稿生成。
// 调用方显式传入的标题与描述优先，不会被写稿结果覆盖。
func (s *DraftService) CreateDraft(ctx context.Context, userID, purchaseID int64, input Draft) (Draft, error) {
	// purchase、purchaseErr 保存采购单事实与读取失败原因；读不到采购单就不允许为它生成草稿。
	purchase, purchaseErr := s.purchases.Get(ctx, userID, purchaseID)
	if purchaseErr != nil {
		return Draft{}, purchaseErr
	}
	// inspection、gateErr 保存最新验货记录与门禁失败原因；门禁不通过时不得生成草稿。
	inspection, gateErr := s.inspections.requirePassedInspection(ctx, userID, purchaseID)
	if gateErr != nil {
		return Draft{}, gateErr
	}
	// written 保存写稿结果；写稿失败只降级不阻断。
	written := s.writeDraftContent(ctx, userID, purchase, inspection)
	// draft、validationErr 保存归一化并校验通过的草稿与校验失败原因。
	draft, validationErr := normalizeDraft(userID, purchaseID, input, written)
	if validationErr != nil {
		return Draft{}, validationErr
	}
	// now 是本次写入使用的 Unix 秒，创建与更新共用同一时间戳。
	now := s.now()
	draft.Status = draftStatusDraft
	draft.CreatedAtUnix = now
	draft.UpdatedAtUnix = now
	// id、createErr 保存新草稿主键与写入失败原因。
	id, createErr := s.drafts.Create(ctx, draft)
	if createErr != nil {
		return Draft{}, fmt.Errorf("写入上架草稿失败: %w", createErr)
	}
	draft.ID = id
	return draft, nil
}

// UpdateDraft 覆盖一条可编辑草稿的内容。
// 草稿处于已上架或不确定状态时返回 ErrDraftLocked；未通过验货时返回验货门禁错误。
func (s *DraftService) UpdateDraft(ctx context.Context, userID, id int64, input Draft) (Draft, error) {
	// existing、getErr 保存更新前的草稿与读取失败原因。
	existing, getErr := s.drafts.Get(ctx, userID, id)
	if getErr != nil {
		return Draft{}, getErr
	}
	if existing.Status != draftStatusDraft {
		return Draft{}, ErrDraftLocked
	}
	// _, gateErr 保存重新校验验货门禁的失败原因；编辑草稿同样不得绕过门禁。
	if _, gateErr := s.inspections.requirePassedInspection(ctx, userID, existing.PurchaseID); gateErr != nil {
		return Draft{}, gateErr
	}
	// draft、validationErr 保存归一化并校验通过的草稿与校验失败原因；采购单与归属不可被改写。
	draft, validationErr := normalizeDraft(userID, existing.PurchaseID, input, DraftWriteResult{})
	if validationErr != nil {
		return Draft{}, validationErr
	}
	// 状态、创建时间与发布结果都是既有事实，编辑不得改动它们。
	draft.ID = existing.ID
	draft.Status = existing.Status
	draft.CreatedAtUnix = existing.CreatedAtUnix
	draft.PublishedItemID = existing.PublishedItemID
	draft.PublishedItemURL = existing.PublishedItemURL
	// 写稿降级原因同样是既有事实：编辑不重新写稿，因此必须继承，
	// 否则一次普通编辑就会静默抹掉「文案来自模板而非 AI」的提示。
	draft.WriteDegradedReason = existing.WriteDegradedReason
	draft.UpdatedAtUnix = s.now()
	// updateErr 保存覆盖写入的失败原因。
	if updateErr := s.drafts.Update(ctx, draft); updateErr != nil {
		return Draft{}, updateErr
	}
	return draft, nil
}

// DeleteDraft 删除一条可编辑草稿；已上架或不确定状态下返回 ErrDraftLocked。
func (s *DraftService) DeleteDraft(ctx context.Context, userID, id int64) error {
	// existing、getErr 保存待删除的草稿与读取失败原因。
	existing, getErr := s.drafts.Get(ctx, userID, id)
	if getErr != nil {
		return getErr
	}
	if existing.Status != draftStatusDraft {
		return ErrDraftLocked
	}
	return s.drafts.Delete(ctx, userID, id)
}

// PublishDraft 发布一条草稿并把结果回写到草稿与采购单。
//
// 门禁顺序不可调整：先确认草稿处于可发布状态，再确认最新验货结论为通过，最后才调用平台发布。
// 发布成功后草稿进入已上架状态并锁定；结果不确定时草稿进入不确定状态并永久禁止自动重放。
// 平台发布本身走操作账本，因此本地收口失败可以安全重试，不需要与发布同事务。
func (s *DraftService) PublishDraft(ctx context.Context, userID, id int64) (Draft, error) {
	// existing、getErr 保存待发布的草稿与读取失败原因。
	existing, getErr := s.drafts.Get(ctx, userID, id)
	if getErr != nil {
		return Draft{}, getErr
	}
	if existing.Status == draftStatusUncertain {
		return Draft{}, ErrDraftPublishUncertain
	}
	if existing.Status != draftStatusDraft {
		return Draft{}, ErrDraftLocked
	}
	// _, gateErr 保存验货门禁的失败原因；未通过验货的草稿不得发布。
	if _, gateErr := s.inspections.requirePassedInspection(ctx, userID, existing.PurchaseID); gateErr != nil {
		return Draft{}, gateErr
	}
	// publishInput、validationErr 保存发布前校验的失败原因；发布前必须再校验一次类目、发货地与实拍图。
	publishInput, validationErr := buildDraftPublishInput(userID, existing)
	if validationErr != nil {
		return Draft{}, validationErr
	}
	if s.publisher == nil {
		return Draft{}, errors.New("上架发布能力未接入")
	}
	// result、publishErr 保存平台发布结果与失败原因。
	result, publishErr := s.publisher.PublishDraft(ctx, publishInput)
	if publishErr != nil {
		if errors.Is(publishErr, ErrDraftPublishUncertain) {
			// uncertain 保存标记为不确定的草稿副本；不确定状态下永久禁止自动重放，只能人工核对。
			uncertain := existing
			uncertain.Status = draftStatusUncertain
			uncertain.UpdatedAtUnix = s.now()
			// markErr 保存标记不确定的失败原因；标记失败时仍然必须把不确定错误回传给调用方，
			// 否则调用方会以为可以安全重试并重复发布。
			if markErr := s.drafts.Update(ctx, uncertain); markErr != nil {
				return Draft{}, fmt.Errorf("%w（同时标记草稿状态失败: %v）", ErrDraftPublishUncertain, markErr)
			}
			return Draft{}, ErrDraftPublishUncertain
		}
		return Draft{}, publishErr
	}
	// published 保存写入发布结果的草稿副本。
	published := existing
	published.Status = draftStatusPublished
	published.PublishedItemID = result.ItemID
	published.PublishedItemURL = result.ItemURL
	published.UpdatedAtUnix = s.now()
	// updateErr 保存草稿状态回写的失败原因；发布已经成功，返回可重试错误让调用方重放收口。
	if updateErr := s.drafts.Update(ctx, published); updateErr != nil {
		return Draft{}, fmt.Errorf("上架已成功但保存草稿状态失败，可安全重试: %w", updateErr)
	}
	// purchase、purchaseGetErr 保存草稿对应的采购单与读取失败原因。
	purchase, purchaseGetErr := s.purchases.Get(ctx, userID, existing.PurchaseID)
	if purchaseGetErr != nil {
		return Draft{}, fmt.Errorf("上架已成功但读取采购单失败，可安全重试: %w", purchaseGetErr)
	}
	purchase.Status = "listed"
	purchase.ListedCookieID = existing.ListedCookieID
	purchase.ListedItemID = result.ItemID
	// 上架时间是压货天数的唯一权威起点，必须与已上架状态在同一秒写入：
	// 漏写会让压货提醒永久失效（零值一律不计入压货），且不得按创建时间顶替。
	purchase.ListedAtUnix = s.now()
	purchase.UpdatedAtUnix = s.now()
	// purchaseUpdateErr 保存采购单回写的失败原因；同样返回可重试错误。
	if purchaseUpdateErr := s.purchases.Update(ctx, purchase); purchaseUpdateErr != nil {
		return Draft{}, fmt.Errorf("上架已成功但保存采购单状态失败，可安全重试: %w", purchaseUpdateErr)
	}
	return published, nil
}

// writeDraftContent 调用写稿端口生成标题与描述；未配置 AI 或写稿失败时降级为确定性模板。
// 降级不构成错误：草稿仍然生成，调用方必须人工审核后才发布。
// 降级原因随结果一起返回并落库：使用者必须能直接看到「这份文案不是 AI 写的」，
// 而不是只能从文案风格里猜；失败原因来自外部，脱敏与长度收敛由 normalizeDraft 统一完成。
func (s *DraftService) writeDraftContent(ctx context.Context, userID int64, purchase Purchase, inspection Inspection) DraftWriteResult {
	if s.writer == nil {
		// template 是确定性模板文案，附带未配置 AI 的降级原因。
		template := buildDraftTemplate(purchase, inspection)
		template.DegradedReason = degradedReasonUnconfiguredAI
		return template
	}
	// written、writeErr 保存写稿结果与失败原因。
	written, writeErr := s.writer.WriteDraft(ctx, userID, DraftWriteInput{
		PurchaseTitle: purchase.Title,
		Category:      purchase.Category,
		ConditionNote: purchase.ConditionNote,
		Accessories:   purchase.Accessories,
		SerialNo:      inspection.SerialNo,
		FlawNote:      inspection.FlawNote,
		Unboxed:       inspection.Unboxed,
	})
	if writeErr != nil {
		// template 是确定性模板文案，附带写稿失败原因；脱敏与长度收敛统一在 normalizeDraft 完成，
		// 这里不能先裁剪：裁剪会把凭证切断成不完整形态，导致脱敏规则失配而残留。
		template := buildDraftTemplate(purchase, inspection)
		template.DegradedReason = degradedReasonWriteFailedPrefix + writeErr.Error()
		return template
	}
	return written
}

// redactDraftDegradedReason 擦除写稿降级原因中可能出现的凭证形态，返回去除首尾空白后的文本。
// 降级原因会持久化并通过 API 回显，而写稿端口的错误文本不受本包控制，
// 因此必须在落库前做确定性脱敏，而不是依赖「当前适配器恰好不返回凭证」。
// 规则按下标顺序依次套用：地址内嵌身份与 Cookie 头先整体擦除，避免后续窄规则切碎后残留；
// Bearer/Basic 先于键值规则，避免把授权方案当键名擦掉而留下后面的令牌本体。
// reason 是待脱敏的原始原因；脱敏只做替换不改写其余文本，因此非凭证内容保持原样。
func redactDraftDegradedReason(reason string) string {
	// redacted 保存逐步擦除后的文本，初始为去除首尾空白的原始原因。
	redacted := strings.TrimSpace(reason)
	// index 是当前套用的规则下标，与占位文本下标一一对应。
	for index, pattern := range degradedReasonSecretPatterns {
		redacted = pattern.ReplaceAllString(redacted, degradedReasonRedactions[index])
	}
	return redacted
}

// buildDraftTemplate 生成不依赖 AI 的确定性标题与描述。
// 模板只摘录采购台账与验货记录里的原文，不生成任何主观断言，不判断真伪，也不判断真实成色。
func buildDraftTemplate(purchase Purchase, inspection Inspection) DraftWriteResult {
	// title 是确定性模板标题：优先使用采购标题，缺失时退化为类目。
	title := strings.TrimSpace(purchase.Title)
	if title == "" {
		title = strings.TrimSpace(purchase.Category)
	}
	if title == "" {
		title = "闲置实物"
	}
	// lines 保存描述的各个段落，按固定顺序拼接。
	lines := make([]string, 0, 4)
	// condition 是采购台账记录的成色备注原文；模板只摘录，不得改写为断言。
	condition := strings.TrimSpace(purchase.ConditionNote)
	if condition != "" {
		lines = append(lines, "成色："+condition)
	}
	// accessories 是验货时实际到货的配件清单原文；验货事实优先于采购台账记录。
	accessories := strings.TrimSpace(inspection.Accessories)
	if accessories == "" {
		accessories = strings.TrimSpace(purchase.Accessories)
	}
	if accessories != "" {
		lines = append(lines, "配件："+accessories)
	}
	// flaw 是验货时记录的瑕疵说明原文；模板必须如实摘录，不得淡化或省略。
	flaw := strings.TrimSpace(inspection.FlawNote)
	if flaw != "" {
		lines = append(lines, "瑕疵："+flaw)
	}
	// serial 是验货时记录的实物序列号；供买家核对与后续售后使用。
	serial := strings.TrimSpace(inspection.SerialNo)
	if serial != "" {
		lines = append(lines, "序列号："+serial)
	}
	return DraftWriteResult{Title: title, Description: strings.Join(lines, "\n")}
}

// normalizeDraft 清理文本、套用写稿结果并校验草稿字段，返回可入库的草稿。
// 调用方显式传入的非空标题与描述优先；写稿结果只用于填充调用方留空的字段。
// 这样才能保证调用方提供的文案不会被 AI 静默覆盖，长度校验也不会被绕过。
func normalizeDraft(userID, purchaseID int64, input Draft, written DraftWriteResult) (Draft, error) {
	// draft 是归一化后的草稿副本。
	draft := Draft{
		UserID:             userID,
		PurchaseID:         purchaseID,
		ListedCookieID:     strings.TrimSpace(input.ListedCookieID),
		Title:              strings.TrimSpace(input.Title),
		Description:        strings.TrimSpace(input.Description),
		PriceCents:         input.PriceCents,
		OriginalPriceCents: input.OriginalPriceCents,
		Quantity:           input.Quantity,
		PostageMode:        strings.TrimSpace(input.PostageMode),
		PostageCents:       input.PostageCents,
		Location:           input.Location,
		CatID:              strings.TrimSpace(input.CatID),
		CatName:            strings.TrimSpace(input.CatName),
		ChannelCatID:       strings.TrimSpace(input.ChannelCatID),
		TBCatID:            strings.TrimSpace(input.TBCatID),
		// 降级原因只能来自写稿结果：调用方无法通过请求伪造「文案非 AI 生成」的事实，
		// UpdateDraft 传入空结果后再从已存在记录继承。
		// 脱敏必须在裁剪之前：先裁剪会把凭证切断成不完整形态，导致脱敏规则失配而残留。
		WriteDegradedReason: clipCandidateRunes(redactDraftDegradedReason(written.DegradedReason), maxDraftDegradedReasonRunes),
	}
	if draft.Title == "" {
		draft.Title = strings.TrimSpace(written.Title)
	}
	if draft.Description == "" {
		draft.Description = strings.TrimSpace(written.Description)
	}
	if draft.Quantity == 0 {
		draft.Quantity = 1
	}
	if draft.PostageMode == "" {
		draft.PostageMode = "free"
	}
	// validationErr 保存草稿字段校验的失败原因。
	if validationErr := validateDraftFields(draft); validationErr != nil {
		return Draft{}, validationErr
	}
	// imageIDs、imageErr 保存去重后的实拍图主键集合与校验失败原因。
	imageIDs, imageErr := normalizeImageIDs(input.ImageIDs, "实拍图")
	if imageErr != nil {
		return Draft{}, imageErr
	}
	draft.ImageIDs = imageIDs
	return draft, nil
}

// validateDraftFields 校验草稿的文本长度、金额、库存、邮费模式与类目。
// 类目三字段在生成与编辑阶段就强制齐全：平台在类目未识别时会静默回落到「电子资料」，
// 对实物商品那是错误类目，而且使用者不会收到任何提示。
func validateDraftFields(draft Draft) error {
	if draft.Title == "" {
		return invalid("草稿标题必填")
	}
	if utf8.RuneCountInString(draft.Title) > maxDraftTitleRunes {
		return invalid(fmt.Sprintf("草稿标题不超过 %d 个字符", maxDraftTitleRunes))
	}
	if utf8.RuneCountInString(draft.Description) > maxDraftDescriptionRunes {
		return invalid(fmt.Sprintf("草稿描述不超过 %d 个字符", maxDraftDescriptionRunes))
	}
	if draft.PriceCents <= 0 {
		return invalid("售价必须大于零")
	}
	if draft.OriginalPriceCents < 0 || draft.PostageCents < 0 {
		return invalid("金额不能为负数")
	}
	if draft.Quantity < 1 || draft.Quantity > maxDraftQuantity {
		return invalid(fmt.Sprintf("转卖草稿库存固定为 %d", maxDraftQuantity))
	}
	// _, postageModeAllowed 表示该邮费模式是否在允许集合内；只有 free 与 fixed 可以提交给平台。
	_, postageModeAllowed := draftPostageModes[draft.PostageMode]
	if !postageModeAllowed {
		return invalid("邮费模式无效")
	}
	if draft.PostageMode == "free" && draft.PostageCents != 0 {
		return invalid("包邮时邮费金额必须为零")
	}
	if draft.PostageMode == "fixed" && draft.PostageCents <= 0 {
		return invalid("固定邮费时邮费金额必须大于零")
	}
	if draft.ListedCookieID == "" {
		return invalid("上架账号必填")
	}
	if utf8.RuneCountInString(draft.ListedCookieID) > maxDraftIDRunes {
		return invalid(fmt.Sprintf("上架账号标识不超过 %d 个字符", maxDraftIDRunes))
	}
	if draft.CatID == "" || draft.CatName == "" || draft.ChannelCatID == "" {
		return invalid("类目三项（类目主键、类目名称、频道类目主键）必须齐全")
	}
	if utf8.RuneCountInString(draft.CatID) > maxDraftIDRunes ||
		utf8.RuneCountInString(draft.CatName) > maxDraftIDRunes ||
		utf8.RuneCountInString(draft.ChannelCatID) > maxDraftIDRunes ||
		utf8.RuneCountInString(draft.TBCatID) > maxDraftIDRunes {
		return invalid(fmt.Sprintf("类目标识不超过 %d 个字符", maxDraftIDRunes))
	}
	return nil
}

// buildDraftPublishInput 校验发布所需的全部前置条件并组装发布入参。
// 类目三字段、发货地八字段与实拍图缺一即拒绝，不交给平台兜底。
func buildDraftPublishInput(userID int64, draft Draft) (DraftPublishInput, error) {
	if draft.CatID == "" || draft.CatName == "" || draft.ChannelCatID == "" {
		return DraftPublishInput{}, invalid("类目三项（类目主键、类目名称、频道类目主键）必须齐全")
	}
	if draft.Location == nil {
		return DraftPublishInput{}, invalid("发布实物商品前必须选择发货地")
	}
	// locationErr 保存发货地八字段的校验失败原因。
	if locationErr := validateDraftLocation(*draft.Location); locationErr != nil {
		return DraftPublishInput{}, locationErr
	}
	if len(draft.ImageIDs) == 0 {
		return DraftPublishInput{}, invalid("必须上传自己的实拍图才能上架")
	}
	return DraftPublishInput{
		UserID:             userID,
		CookieID:           draft.ListedCookieID,
		DraftID:            draft.ID,
		Title:              draft.Title,
		Description:        draft.Description,
		PriceCents:         draft.PriceCents,
		OriginalPriceCents: draft.OriginalPriceCents,
		Quantity:           draft.Quantity,
		PostageMode:        draft.PostageMode,
		PostageCents:       draft.PostageCents,
		Location:           *draft.Location,
		CatID:              draft.CatID,
		CatName:            draft.CatName,
		ChannelCatID:       draft.ChannelCatID,
		TBCatID:            draft.TBCatID,
		ImageIDs:           draft.ImageIDs,
	}, nil
}

// validateDraftLocation 校验发货地八字段：行政区划、省、市必须非空，经纬度必须合法且不能同时为零。
// 该校验与平台侧的发货地校验保持同一口径，避免草稿通过本地校验却在平台侧被拒。
func validateDraftLocation(location DraftLocation) error {
	if strings.TrimSpace(location.DivisionID) == "" || strings.TrimSpace(location.Province) == "" ||
		strings.TrimSpace(location.City) == "" {
		return invalid("发货地信息不完整，请重新定位并选择")
	}
	if location.Longitude < -180 || location.Longitude > 180 || location.Latitude < -90 || location.Latitude > 90 ||
		(location.Longitude == 0 && location.Latitude == 0) {
		return invalid("发货地经纬度无效，请重新定位并选择")
	}
	return nil
}
