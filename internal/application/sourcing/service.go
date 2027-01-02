package sourcing

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Offer 表示应用层对外暴露的货源商品视图。
type Offer struct {
	// ID 是货源主键。
	ID int64
	// UserID 是所属用户主键。
	UserID int64
	// Platform 是货源平台枚举。
	Platform string
	// SourceItemID 是上游平台商品标识。
	SourceItemID string
	// Title 是货源商品标题。
	Title string
	// SourceURL 是上游商品链接。
	SourceURL string
	// CostCents 是进货单价（分）。
	CostCents int64
	// ShippingCents 是默认运费（分）。
	ShippingCents int64
	// MOQ 是最小起批量。
	MOQ int64
	// SKUs 是规格列表。
	SKUs []string
	// ImageIDs 是本地图片库标识列表，非空。
	ImageIDs []string
	// ImportMode 是录入模式（manual 或 semi_auto）。
	ImportMode string
	// RiskFlags 是风险词检测标记列表。
	RiskFlags []string
	// Status 是货源状态（active 或 archived）。
	Status string
	// Notes 是人工备注。
	Notes string
	// CreatedAtUnix 是创建时间戳（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是更新时间戳（Unix 秒）。
	UpdatedAtUnix int64
}

// DropshipListing 表示应用层对外暴露的闲鱼直发商品映射视图。
type DropshipListing struct {
	// ID 是直发映射主键。
	ID int64
	// UserID 是所属用户主键。
	UserID int64
	// OfferID 是关联货源主键。
	OfferID int64
	// CookieID 是闲鱼账号标识。
	CookieID string
	// ItemID 是闲鱼商品标识。
	ItemID string
	// SKULabel 是绑定的上游规格标签。
	SKULabel string
	// SalePriceCents 是闲鱼售价快照（分）。
	SalePriceCents int64
	// CostCents 是进价快照（分）。
	CostCents int64
	// ShippingCents 是运费快照（分）。
	ShippingCents int64
	// Enabled 表示映射是否启用。
	Enabled bool
	// CreatedAtUnix 是创建时间戳（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是更新时间戳（Unix 秒）。
	UpdatedAtUnix int64
}

// CreateOfferInput 是手动/半自动导入货源商品的入参。
type CreateOfferInput struct {
	// Platform 是货源平台枚举。
	Platform string
	// SourceItemID 是上游商品标识；为空时拒绝录入以保证幂等去重。
	SourceItemID string
	// Title 是商品标题。
	Title string
	// SourceURL 是上游商品链接（仅允许 http/https）。
	SourceURL string
	// CostCents 是进货单价（分，必须 >= 0）。
	CostCents int64
	// ShippingCents 是默认运费（分，必须 >= 0）。
	ShippingCents int64
	// MOQ 是最小起批量（默认 1，必须 >= 1）。
	MOQ int64
	// SKUs 是规格标签列表。
	SKUs []string
	// ImageIDs 是本地图片库图片 ID 列表（必填且至少 1 张）。
	ImageIDs []string
	// ImportMode 是录入模式（manual 或 semi_auto，默认 manual）。
	ImportMode string
	// Notes 是人工备注。
	Notes string
}

// UpdateOfferInput 是局部更新货源商品的入参；nil 指针表示保持原值。
type UpdateOfferInput struct {
	// Title 为新商品标题。
	Title *string
	// SourceURL 为新上游商品链接。
	SourceURL *string
	// CostCents 为新进货单价（分）。
	CostCents *int64
	// ShippingCents 为新默认运费（分）。
	ShippingCents *int64
	// MOQ 为新最小起批量。
	MOQ *int64
	// SKUs 为新规格列表；为 nil 时保持原值。
	SKUs []string
	// SKUsProvided 标识是否显式覆盖 SKUs。
	SKUsProvided bool
	// ImageIDs 为新图片 ID 列表；显式提供时仍禁止清空。
	ImageIDs []string
	// ImageIDsProvided 标识是否显式覆盖 ImageIDs。
	ImageIDsProvided bool
	// Status 为新状态（active 或 archived）。
	Status *string
	// Notes 为新备注。
	Notes *string
}

// BindListingInput 是把货源绑定到闲鱼商品直发映射的入参。
type BindListingInput struct {
	// CookieID 是闲鱼账号标识。
	CookieID string
	// ItemID 是闲鱼商品标识。
	ItemID string
	// SKULabel 是绑定的上游规格标签。
	SKULabel string
	// SalePriceCents 是闲鱼售价快照（分，必须 >= 0）。
	SalePriceCents int64
	// CostCents 是进价快照（分，必须 >= 0；为空指针时继承货源当前值）。
	CostCents *int64
	// ShippingCents 是运费快照（分，必须 >= 0；为空指针时继承货源当前值）。
	ShippingCents *int64
	// Enabled 是是否启用该直发映射；为空指针时默认启用。
	Enabled *bool
}

// SourcingRepository 是货源服务依赖的最小持久化窄接口。
type SourcingRepository interface {
	// CreateOffer 新增一条货源记录。
	CreateOffer(ctx context.Context, offer Offer) (Offer, error)
	// GetOffer 按用户隔离查询单条货源记录。
	GetOffer(ctx context.Context, userID, offerID int64) (Offer, error)
	// ListOffers 按用户查询货源列表。
	ListOffers(ctx context.Context, userID int64, platform, status string, limit int) ([]Offer, error)
	// UpdateOffer 按用户隔离更新货源记录。
	UpdateOffer(ctx context.Context, offer Offer) (Offer, error)
	// UpsertDropshipListing 幂等绑定或更新闲鱼商品直发映射。
	UpsertDropshipListing(ctx context.Context, listing DropshipListing) (DropshipListing, error)
	// ListDropshipListings 按用户查询直发映射列表。
	ListDropshipListings(ctx context.Context, userID, offerID int64, limit int) ([]DropshipListing, error)
}

// AccountOwnerChecker 用于校验目标 cookie_id 是否确实归属于当前登录用户（只读非敏感身份）。
type AccountOwnerChecker interface {
	// OwnsAccount 判断 userID 是否拥有 cookieID 对应账号。
	OwnsAccount(ctx context.Context, userID int64, cookieID string) (bool, error)
}

// SourcingService 封装多货源商品导入、风险词标记与直发映射绑定用例。
type SourcingService struct {
	// repo 是货源持久化窄端口。
	repo SourcingRepository
	// owners 是可选的账号归属校验器；非空时绑定映射前强制校验。
	owners AccountOwnerChecker
	// now 返回当前 Unix 秒，便于单元测试注入固定时钟。
	now func() int64
}

// NewSourcingService 构造货源应用服务；repo 为必需依赖。
func NewSourcingService(repo SourcingRepository, owners AccountOwnerChecker, now func() int64) *SourcingService {
	if now == nil {
		now = func() int64 { return time.Now().Unix() }
	}
	return &SourcingService{
		repo:   repo,
		owners: owners,
		now:    now,
	}
}

// ListProviders 返回系统预留的货源平台清单。
func (s *SourcingService) ListProviders() []ProviderDescriptor {
	return DefaultProviders()
}

// CreateOffer 校验手动/半自动导入的货源字段、强制有图并计算风险标记后落库。
func (s *SourcingService) CreateOffer(ctx context.Context, userID int64, in CreateOfferInput) (Offer, error) {
	if s == nil || s.repo == nil {
		return Offer{}, fmt.Errorf("%w: 货源服务未初始化", ErrValidation)
	}
	if userID <= 0 {
		return Offer{}, fmt.Errorf("%w: 用户身份无效", ErrValidation)
	}
	// platform 保存归一化后的平台枚举。
	platform := strings.ToLower(strings.TrimSpace(in.Platform))
	if !IsSupportedPlatform(platform) {
		return Offer{}, fmt.Errorf("%w: 不支持的货源平台 %q", ErrValidation, in.Platform)
	}
	// sourceItemID 保存去除空白后的上游商品标识。
	sourceItemID := strings.TrimSpace(in.SourceItemID)
	if sourceItemID == "" {
		return Offer{}, fmt.Errorf("%w: 上游商品ID不能为空", ErrValidation)
	}
	// title 保存去除空白后的商品标题。
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return Offer{}, fmt.Errorf("%w: 商品标题不能为空", ErrValidation)
	}
	// sourceURL、urlErr 保存校验后的上游商品链接。
	sourceURL, urlErr := validateSourceURL(in.SourceURL)
	if urlErr != nil {
		return Offer{}, urlErr
	}
	if in.CostCents < 0 || in.ShippingCents < 0 {
		return Offer{}, fmt.Errorf("%w: 进价和运费不能为负数", ErrValidation)
	}
	// moq 为最小起批量，未指定时默认 1。
	moq := in.MOQ
	if moq == 0 {
		moq = 1
	}
	if moq < 0 {
		return Offer{}, fmt.Errorf("%w: 最小起批量必须大于等于 1", ErrValidation)
	}
	// imageIDs 保存去空去重后的本地图片库 ID。
	imageIDs := compactNonEmpty(in.ImageIDs)
	if len(imageIDs) == 0 {
		return Offer{}, fmt.Errorf("%w: 必须至少关联一张本地商品图片", ErrValidation)
	}
	// skus 保存去空去重后的规格列表。
	skus := compactNonEmpty(in.SKUs)
	// importMode 保存归一化后的导入模式。
	importMode := strings.ToLower(strings.TrimSpace(in.ImportMode))
	if importMode == "" {
		importMode = ImportModeManual
	}
	if importMode != ImportModeManual && importMode != ImportModeSemiAuto {
		return Offer{}, fmt.Errorf("%w: 导入模式仅支持 manual 或 semi_auto", ErrValidation)
	}
	// notes 保存去空白后的备注文本。
	notes := strings.TrimSpace(in.Notes)
	// nowUnix 为本次写入时间戳。
	nowUnix := s.now()
	return s.repo.CreateOffer(ctx, Offer{
		UserID:        userID,
		Platform:      platform,
		SourceItemID:  sourceItemID,
		Title:         title,
		SourceURL:     sourceURL,
		CostCents:     in.CostCents,
		ShippingCents: in.ShippingCents,
		MOQ:           moq,
		SKUs:          skus,
		ImageIDs:      imageIDs,
		ImportMode:    importMode,
		RiskFlags:     DetectOfferRiskFlags(title, skus, notes),
		Status:        OfferStatusActive,
		Notes:         notes,
		CreatedAtUnix: nowUnix,
		UpdatedAtUnix: nowUnix,
	})
}

// GetOffer 按用户隔离获取单条货源商品。
func (s *SourcingService) GetOffer(ctx context.Context, userID, offerID int64) (Offer, error) {
	if userID <= 0 || offerID <= 0 {
		return Offer{}, fmt.Errorf("%w: 参数无效", ErrValidation)
	}
	return s.repo.GetOffer(ctx, userID, offerID)
}

// ListOffers 按用户获取货源列表，校验可选平台与状态过滤值。
func (s *SourcingService) ListOffers(ctx context.Context, userID int64, platform, status string, limit int) ([]Offer, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: 用户身份无效", ErrValidation)
	}
	// cleanPlatform 保存归一化平台过滤值。
	cleanPlatform := strings.ToLower(strings.TrimSpace(platform))
	if cleanPlatform != "" && !IsSupportedPlatform(cleanPlatform) {
		return nil, fmt.Errorf("%w: 不支持的货源平台 %q", ErrValidation, platform)
	}
	// cleanStatus 保存归一化状态过滤值。
	cleanStatus := strings.ToLower(strings.TrimSpace(status))
	if cleanStatus != "" && cleanStatus != OfferStatusActive && cleanStatus != OfferStatusArchived {
		return nil, fmt.Errorf("%w: 状态仅支持 active 或 archived", ErrValidation)
	}
	return s.repo.ListOffers(ctx, userID, cleanPlatform, cleanStatus, limit)
}

// UpdateOffer 按用户隔离更新货源商品并重新计算风险词标记。
func (s *SourcingService) UpdateOffer(ctx context.Context, userID, offerID int64, in UpdateOfferInput) (Offer, error) {
	if userID <= 0 || offerID <= 0 {
		return Offer{}, fmt.Errorf("%w: 参数无效", ErrValidation)
	}
	// existing、err 保存待修改的原货源记录与查询错误。
	existing, err := s.repo.GetOffer(ctx, userID, offerID)
	if err != nil {
		return Offer{}, err
	}
	if in.Title != nil {
		// title 保存新标题。
		title := strings.TrimSpace(*in.Title)
		if title == "" {
			return Offer{}, fmt.Errorf("%w: 商品标题不能为空", ErrValidation)
		}
		existing.Title = title
	}
	if in.SourceURL != nil {
		// parsedURL、urlErr 保存校验后的新链接。
		parsedURL, urlErr := validateSourceURL(*in.SourceURL)
		if urlErr != nil {
			return Offer{}, urlErr
		}
		existing.SourceURL = parsedURL
	}
	if in.CostCents != nil {
		if *in.CostCents < 0 {
			return Offer{}, fmt.Errorf("%w: 进价不能为负数", ErrValidation)
		}
		existing.CostCents = *in.CostCents
	}
	if in.ShippingCents != nil {
		if *in.ShippingCents < 0 {
			return Offer{}, fmt.Errorf("%w: 运费不能为负数", ErrValidation)
		}
		existing.ShippingCents = *in.ShippingCents
	}
	if in.MOQ != nil {
		if *in.MOQ < 1 {
			return Offer{}, fmt.Errorf("%w: 最小起批量必须大于等于 1", ErrValidation)
		}
		existing.MOQ = *in.MOQ
	}
	if in.SKUsProvided {
		existing.SKUs = compactNonEmpty(in.SKUs)
	}
	if in.ImageIDsProvided {
		// nextImages 保存校验后的新图片 ID 列表。
		nextImages := compactNonEmpty(in.ImageIDs)
		if len(nextImages) == 0 {
			return Offer{}, fmt.Errorf("%w: 必须至少保留一张本地商品图片", ErrValidation)
		}
		existing.ImageIDs = nextImages
	}
	if in.Status != nil {
		// status 保存归一化后的新状态。
		status := strings.ToLower(strings.TrimSpace(*in.Status))
		if status != OfferStatusActive && status != OfferStatusArchived {
			return Offer{}, fmt.Errorf("%w: 状态仅支持 active 或 archived", ErrValidation)
		}
		existing.Status = status
	}
	if in.Notes != nil {
		existing.Notes = strings.TrimSpace(*in.Notes)
	}
	existing.RiskFlags = DetectOfferRiskFlags(existing.Title, existing.SKUs, existing.Notes)
	existing.UpdatedAtUnix = s.now()
	return s.repo.UpdateOffer(ctx, existing)
}

// BindListing 将指定货源绑定到用户的闲鱼商品直发映射，用于订单入队与发货门禁。
func (s *SourcingService) BindListing(ctx context.Context, userID, offerID int64, in BindListingInput) (DropshipListing, error) {
	if userID <= 0 || offerID <= 0 {
		return DropshipListing{}, fmt.Errorf("%w: 参数无效", ErrValidation)
	}
	// offer、err 保存目标货源与读取错误，同时保证货源归属当前用户。
	offer, err := s.repo.GetOffer(ctx, userID, offerID)
	if err != nil {
		return DropshipListing{}, err
	}
	if offer.Status != OfferStatusActive {
		return DropshipListing{}, fmt.Errorf("%w: 已归档的货源不能新建或更新直发映射", ErrValidation)
	}
	// cookieID 与 itemID 保存归一化后的闲鱼账号与商品标识。
	cookieID := strings.TrimSpace(in.CookieID)
	// itemID 是归一化去空白后的闲鱼商品标识。
	itemID := strings.TrimSpace(in.ItemID)
	if cookieID == "" || itemID == "" {
		return DropshipListing{}, fmt.Errorf("%w: 闲鱼账号和商品ID不能为空", ErrValidation)
	}
	if s.owners != nil {
		// owned、ownErr 保存账号归属核验结果。
		owned, ownErr := s.owners.OwnsAccount(ctx, userID, cookieID)
		if ownErr != nil {
			return DropshipListing{}, ownErr
		}
		if !owned {
			return DropshipListing{}, ErrNotFound
		}
	}
	if in.SalePriceCents < 0 {
		return DropshipListing{}, fmt.Errorf("%w: 闲鱼售价不能为负数", ErrValidation)
	}
	// costCents 与 shippingCents 在未显式覆盖时继承货源当前价格。
	costCents := offer.CostCents
	if in.CostCents != nil {
		if *in.CostCents < 0 {
			return DropshipListing{}, fmt.Errorf("%w: 进价不能为负数", ErrValidation)
		}
		costCents = *in.CostCents
	}
	// shippingCents 是本次映射生效的运费快照（单位：分）。
	shippingCents := offer.ShippingCents
	if in.ShippingCents != nil {
		if *in.ShippingCents < 0 {
			return DropshipListing{}, fmt.Errorf("%w: 运费不能为负数", ErrValidation)
		}
		shippingCents = *in.ShippingCents
	}
	// enabled 表示是否启用映射，缺省默认启用。
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	// nowUnix 为写入时间戳。
	nowUnix := s.now()
	return s.repo.UpsertDropshipListing(ctx, DropshipListing{
		UserID:         userID,
		OfferID:        offer.ID,
		CookieID:       cookieID,
		ItemID:         itemID,
		SKULabel:       strings.TrimSpace(in.SKULabel),
		SalePriceCents: in.SalePriceCents,
		CostCents:      costCents,
		ShippingCents:  shippingCents,
		Enabled:        enabled,
		CreatedAtUnix:  nowUnix,
		UpdatedAtUnix:  nowUnix,
	})
}

// ListDropshipListings 按用户列出直发商品映射。
func (s *SourcingService) ListDropshipListings(ctx context.Context, userID, offerID int64, limit int) ([]DropshipListing, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: 用户身份无效", ErrValidation)
	}
	return s.repo.ListDropshipListings(ctx, userID, offerID, limit)
}

// validateSourceURL 校验上游商品链接必须为带主机名的 http/https 地址，防止 javascript:/file: 等非法协议。
func validateSourceURL(raw string) (string, error) {
	// trimmed 保存去空白后的原始链接。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%w: 上游商品链接不能为空", ErrValidation)
	}
	// parsed、err 保存 URL 解析结果。
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return "", fmt.Errorf("%w: 上游商品链接必须是有效的 http 或 https 地址", ErrValidation)
	}
	return trimmed, nil
}

// compactNonEmpty 去除空白并保留首次出现顺序的去重字符串切片（保证非 nil）。
func compactNonEmpty(values []string) []string {
	// seen 记录已经加入结果集的条目。
	seen := make(map[string]struct{}, len(values))
	// out 保存去重后的有效条目。
	out := make([]string, 0, len(values))
	// value 是列表中去重或清洗过程中的单个字符串元素。
	for _, value := range values {
		// trimmed 保存单个条目去空白后的文本。
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		// exists 表示该清洗后的字符串是否已存在于去重集合中。
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

// EncodeStringListJSON 将字符串切片安全序列化为 JSON 数组文本，空切片序列化为 "[]"。
func EncodeStringListJSON(values []string) string {
	// clean 保证输入为非 nil 去重切片。
	clean := compactNonEmpty(values)
	// data、err 保存 JSON 序列化结果。
	data, err := json.Marshal(clean)
	if err != nil {
		return "[]"
	}
	return string(data)
}

// DecodeStringListJSON 解析 JSON 字符串数组；异常或空串时回退为空非 nil 切片。
func DecodeStringListJSON(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return make([]string, 0)
	}
	// out 保存反序列化结果。
	var out []string
	// err 保存反序列化错误。
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return make([]string, 0)
	}
	return compactNonEmpty(out)
}
