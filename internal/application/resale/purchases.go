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
	// maxTitleRunes 是采购单标题长度上限，与数据库列宽一致。
	maxTitleRunes = 255
	// maxCategoryRunes 是类目文本长度上限，与数据库列宽一致。
	maxCategoryRunes = 128
	// maxSourceItemIDRunes 是原卖家商品标识长度上限，与数据库列宽一致。
	maxSourceItemIDRunes = 128
	// maxSourceURLRunes 是原商品链接长度上限，与数据库列宽一致。
	maxSourceURLRunes = 1024
	// maxNoteRunes 是成色备注与配件清单的长度上限，防止超大文本撑爆列表接口。
	maxNoteRunes = 2000
	// maxListedIDRunes 是上架账号与平台商品标识长度上限，与数据库列宽一致。
	maxListedIDRunes = 128
	// maxScreeningKeywordRunes 是单条筛选关键词的长度上限，防止单个关键词被当成整段文本写入配置。
	maxScreeningKeywordRunes = 64
	// maxScreeningKeywordCount 是单张筛选关键词表允许的条目上限，防止配置体积失控。
	maxScreeningKeywordCount = 200
)

// purchaseStatuses 是采购单允许的全部状态；第一批只做记录，第三批才接入验货门禁。
var purchaseStatuses = map[string]struct{}{
	"pending_inspect": {},
	"inspected":       {},
	"listed":          {},
	"sold":            {},
	"returned":        {},
	"abandoned":       {},
}

// Purchase 是采购台账的应用模型；金额单位一律为分。
type Purchase struct {
	// ID 是采购单主键，新建前为 0。
	ID int64
	// UserID 是采购单所属用户；买入是人工行为，因此按用户归属而不是按账号归属。
	UserID int64
	// SourceItemID 是原卖家商品标识，可为空串。
	SourceItemID string
	// SourceURL 是原商品链接，仅作为人工核对依据。
	SourceURL string
	// Title 是买入时记录的商品标题。
	Title string
	// Category 是类目文本。
	Category string
	// ConditionNote 是成色备注。
	ConditionNote string
	// Accessories 是配件清单。
	Accessories string
	// BuyPriceCents 是买入价，不含运费。
	BuyPriceCents int64
	// BuyShippingCents 是买入运费。
	BuyShippingCents int64
	// SellShippingCents 是卖出运费；0 表示沿用成本参数默认值。
	SellShippingCents int64
	// TargetProfitCents 是目标毛利；0 表示沿用成本参数默认值。
	TargetProfitCents int64
	// ExpectedPriceCents 是预期售价；0 表示尚未校准。
	ExpectedPriceCents int64
	// FloorPriceCents 是冻结的最低售价，由服务按底价公式写入，不接受调用方直接指定。
	FloorPriceCents int64
	// Status 是采购单状态，取值见 purchaseStatuses。
	Status string
	// ListedCookieID 是上架账号标识，未上架时为空串。
	ListedCookieID string
	// ListedItemID 是上架后的平台商品标识，AI 议价靠它反查底价。
	ListedItemID string
	// BoughtAtUnix 是买入时间（Unix 秒），0 表示未填写。
	BoughtAtUnix int64
	// ListedAtUnix 是实际成功上架的时间（Unix 秒），0 表示未上架或迁移前上架的历史行。
	// 压货天数必须从上架算起而不是从创建时间算起，本列是唯一权威起点。
	// 该列不接受请求传入：只能由上架草稿发布成功时回写，编辑采购单时必须从已存在记录继承。
	ListedAtUnix int64
	// CandidateID 是来源候选主键；0 表示无关联（手工建立或迁移前的历史行）。
	// 该列不接受请求传入：只能由「候选 → 采购」闭环写入，编辑采购单时必须从已存在记录继承，
	// 否则一次普通编辑就会静默丢掉筛选来源，筛选命中率与周转的复盘口径会失真。
	CandidateID int64
	// CreatedAtUnix 是记录创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// CostSettings 是成本参数的应用模型；费率单位为万分比，金额单位为分。
type CostSettings struct {
	// UserID 是参数所属用户。
	UserID int64
	// PlatformFeeBps 是平台服务费率，单位为万分比（100 表示 1%）。
	PlatformFeeBps int
	// ReturnLossBps 是退货损耗率，单位为万分比。
	ReturnLossBps int
	// DefaultSellShippingCents 是默认卖出运费。
	DefaultSellShippingCents int64
	// DefaultTargetProfitCents 是默认目标毛利。
	DefaultTargetProfitCents int64
	// PressureDays 是压货天数阈值，超过则给出降价建议；0 表示不提醒。
	// 该阈值只用于提示，本包没有任何自动改价能力，也不调用任何改价接口。
	PressureDays int
	// AllowedCategories 是类目白名单；空表示不限制。匹配语义为精确相等。
	AllowedCategories []string
	// BannedBrandKeywords 是品牌黑名单关键词；空表示不限制。匹配语义为子串包含。
	BannedBrandKeywords []string
	// RequireQualified 是需资质类目关键词；空表示不限制。命中即不买。
	RequireQualified []string
	// VirtualKeywords 是虚拟与服务类关键词；空表示不限制。命中即不买。
	VirtualKeywords []string
	// MaxBuyPriceCents 是单件买入金额上限；0 表示不限制。
	MaxBuyPriceCents int64
	// MinProfitCents 是最低可接受毛利；0 表示只用默认目标毛利，非 0 时与默认目标毛利取较大者。
	MinProfitCents int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// PurchaseRepository 是采购台账持久化端口。
type PurchaseRepository interface {
	// List 返回用户名下的采购单；status 非空时只返回该状态。
	List(context.Context, int64, string) ([]Purchase, error)
	// Get 读取用户名下的单条采购单；不存在时返回 ErrPurchaseNotFound。
	Get(context.Context, int64, int64) (Purchase, error)
	// Create 写入新采购单并返回主键。
	Create(context.Context, Purchase) (int64, error)
	// Update 覆盖采购单；不存在时返回 ErrPurchaseNotFound。
	Update(context.Context, Purchase) error
	// Delete 删除采购单；不存在时返回 ErrPurchaseNotFound。
	Delete(context.Context, int64, int64) error
}

// CostSettingsRepository 是成本参数持久化端口。
// 方法名显式带 CostSettings，避免与 PurchaseRepository 的 Get 在同一适配器上发生签名冲突。
type CostSettingsRepository interface {
	// GetCostSettings 读取用户成本参数；从未保存过时返回 ErrCostSettingsNotFound。
	GetCostSettings(context.Context, int64) (CostSettings, error)
	// UpsertCostSettings 按用户写入或覆盖成本参数。
	UpsertCostSettings(context.Context, CostSettings) error
}

// ErrCostSettingsNotFound 表示用户尚未保存过成本参数，应用层据此回落到零值默认。
var ErrCostSettingsNotFound = errors.New("成本参数尚未设置")

// clock 返回当前 Unix 秒；测试可替换以获得确定性时间。
type clock func() int64

// Service 负责采购台账增删改查、成本参数维护与底价冻结。
type Service struct {
	// purchases 保存采购单。
	purchases PurchaseRepository
	// costs 保存成本参数。
	costs CostSettingsRepository
	// now 返回当前 Unix 秒，用于写入创建与更新时间。
	now clock
}

// NewService 创建转卖台账服务并校验必需端口。
func NewService(purchases PurchaseRepository, costs CostSettingsRepository) (*Service, error) {
	if purchases == nil || costs == nil {
		return nil, errors.New("转卖台账依赖端口不能为空")
	}
	// now 默认取系统时钟；秒级足够满足台账时间粒度。
	return &Service{purchases: purchases, costs: costs, now: func() int64 { return time.Now().Unix() }}, nil
}

// ListPurchases 返回用户名下的采购单；status 非空时只返回该状态。
func (s *Service) ListPurchases(ctx context.Context, userID int64, status string) ([]Purchase, error) {
	// normalized 是去除首尾空白后的状态过滤值。
	normalized := strings.TrimSpace(status)
	if normalized != "" {
		// err 保存状态校验的失败原因。
		if err := validateStatus(normalized); err != nil {
			return nil, err
		}
	}
	return s.purchases.List(ctx, userID, normalized)
}

// GetPurchase 返回用户名下的单条采购单。
func (s *Service) GetPurchase(ctx context.Context, userID, id int64) (Purchase, error) {
	return s.purchases.Get(ctx, userID, id)
}

// CreatePurchase 校验输入、按当前成本参数冻结底价并写入采购单。
func (s *Service) CreatePurchase(ctx context.Context, input Purchase) (Purchase, error) {
	// normalized、err 保存规范化并通过校验的采购单。
	normalized, err := s.normalize(ctx, input)
	if err != nil {
		return Purchase{}, err
	}
	// now 是本次写入使用的 Unix 秒。
	now := s.now()
	normalized.CreatedAtUnix, normalized.UpdatedAtUnix = now, now
	// id、createErr 保存新采购单主键。
	id, createErr := s.purchases.Create(ctx, normalized)
	if createErr != nil {
		return Purchase{}, createErr
	}
	return s.purchases.Get(ctx, normalized.UserID, id)
}

// UpdatePurchase 校验输入、重算底价并覆盖已有采购单。
func (s *Service) UpdatePurchase(ctx context.Context, input Purchase) (Purchase, error) {
	// existing、getErr 保存更新前的采购单，用于保留创建时间。
	existing, getErr := s.purchases.Get(ctx, input.UserID, input.ID)
	if getErr != nil {
		return Purchase{}, getErr
	}
	// normalized、err 保存规范化并通过校验的采购单。
	normalized, err := s.normalize(ctx, input)
	if err != nil {
		return Purchase{}, err
	}
	normalized.CreatedAtUnix = existing.CreatedAtUnix
	// 上架时间不从请求读取：它是上架草稿发布成功时写入的事实，编辑采购单必须继承，
	// 否则一次普通编辑就会静默把压货起点清零。
	normalized.ListedAtUnix = existing.ListedAtUnix
	// 来源候选同样不从请求读取：它是「候选 → 采购」闭环写入的事实，编辑采购单必须继承，
	// 否则一次普通编辑就会静默丢掉筛选来源，复盘筛选命中率时会把它误算成手工建单。
	normalized.CandidateID = existing.CandidateID
	normalized.UpdatedAtUnix = s.now()
	// updateErr 保存覆盖写入的失败原因。
	if updateErr := s.purchases.Update(ctx, normalized); updateErr != nil {
		return Purchase{}, updateErr
	}
	return s.purchases.Get(ctx, normalized.UserID, normalized.ID)
}

// DeletePurchase 删除用户名下的采购单。
func (s *Service) DeletePurchase(ctx context.Context, userID, id int64) error {
	return s.purchases.Delete(ctx, userID, id)
}

// GetCostSettings 返回用户成本参数；从未保存过时返回零值默认，不视为错误。
func (s *Service) GetCostSettings(ctx context.Context, userID int64) (CostSettings, error) {
	// settings、err 保存仓储读取结果。
	settings, err := s.costs.GetCostSettings(ctx, userID)
	if errors.Is(err, ErrCostSettingsNotFound) {
		return CostSettings{UserID: userID}, nil
	}
	return settings, err
}

// SaveCostSettings 校验并保存用户成本参数。
func (s *Service) SaveCostSettings(ctx context.Context, input CostSettings) (CostSettings, error) {
	// normalized 是补全归属与更新时间后的成本参数。
	normalized := input
	normalized.UserID = input.UserID
	// err 保存费率与金额校验的失败原因。
	if err := validateCostSettings(normalized); err != nil {
		return CostSettings{}, err
	}
	normalized.UpdatedAtUnix = s.now()
	// saveErr 保存写入失败原因。
	if saveErr := s.costs.UpsertCostSettings(ctx, normalized); saveErr != nil {
		return CostSettings{}, saveErr
	}
	return s.GetCostSettings(ctx, normalized.UserID)
}

// normalize 清理文本、执行输入校验并按当前成本参数冻结底价。
func (s *Service) normalize(ctx context.Context, input Purchase) (Purchase, error) {
	// normalized 是去除首尾空白后的采购单副本。
	normalized := input
	normalized.SourceItemID = strings.TrimSpace(input.SourceItemID)
	normalized.SourceURL = strings.TrimSpace(input.SourceURL)
	normalized.Title = strings.TrimSpace(input.Title)
	normalized.Category = strings.TrimSpace(input.Category)
	normalized.ConditionNote = strings.TrimSpace(input.ConditionNote)
	normalized.Accessories = strings.TrimSpace(input.Accessories)
	normalized.ListedCookieID = strings.TrimSpace(input.ListedCookieID)
	normalized.ListedItemID = strings.TrimSpace(input.ListedItemID)
	// 上架时间不属于可编辑输入：清零后由 UpdatePurchase 从已存在记录继承，
	// 新建时保持为 0（新建的采购单不可能已经上架）。
	normalized.ListedAtUnix = 0
	// 来源候选不像上架时间那样清零：闭环建单靠调用方传入 CandidateID 记录筛选来源，
	// 而 UpdatePurchase 会在 normalize 之后用已存在记录覆盖它，编辑不会丢、也不会被伪造。
	if normalized.Status == "" {
		normalized.Status = "pending_inspect"
	}
	// err 保存字段校验的失败原因。
	if err := validatePurchaseFields(normalized); err != nil {
		return Purchase{}, err
	}
	// settings、settingsErr 保存当前成本参数；读取失败时不能按零费率放行，否则会算出偏低底价。
	settings, settingsErr := s.GetCostSettings(ctx, normalized.UserID)
	if settingsErr != nil {
		return Purchase{}, settingsErr
	}
	// sellShipping 是本单生效的卖出运费；单条为 0 时沿用默认值。
	sellShipping := normalized.SellShippingCents
	if sellShipping == 0 {
		sellShipping = settings.DefaultSellShippingCents
	}
	// targetProfit 是本单生效的目标毛利；单条为 0 时沿用默认值。
	targetProfit := normalized.TargetProfitCents
	if targetProfit == 0 {
		targetProfit = settings.DefaultTargetProfitCents
	}
	// floorCents 是按当前成本参数算出的最低售价，单位为分。
	floorCents, floorErr := FloorPriceCents(CostBreakdown{
		BuyPriceCents:     normalized.BuyPriceCents,
		BuyShippingCents:  normalized.BuyShippingCents,
		SellShippingCents: sellShipping,
		TargetProfitCents: targetProfit,
		PlatformFeeBps:    settings.PlatformFeeBps,
		ReturnLossBps:     settings.ReturnLossBps,
	})
	if floorErr != nil {
		return Purchase{}, invalid("成本参数无效：平台服务费率与退货损耗率之和必须小于 100%")
	}
	normalized.FloorPriceCents = floorCents
	return normalized, nil
}

// validatePurchaseFields 校验采购单字段长度、金额非负与状态合法性。
func validatePurchaseFields(purchase Purchase) error {
	if purchase.Title == "" {
		return invalid("商品标题必填")
	}
	if utf8.RuneCountInString(purchase.Title) > maxTitleRunes {
		return invalid(fmt.Sprintf("商品标题不超过 %d 个字符", maxTitleRunes))
	}
	if utf8.RuneCountInString(purchase.Category) > maxCategoryRunes {
		return invalid(fmt.Sprintf("类目不超过 %d 个字符", maxCategoryRunes))
	}
	if utf8.RuneCountInString(purchase.SourceItemID) > maxSourceItemIDRunes {
		return invalid(fmt.Sprintf("原商品标识不超过 %d 个字符", maxSourceItemIDRunes))
	}
	if utf8.RuneCountInString(purchase.SourceURL) > maxSourceURLRunes {
		return invalid(fmt.Sprintf("原商品链接不超过 %d 个字符", maxSourceURLRunes))
	}
	if utf8.RuneCountInString(purchase.ConditionNote) > maxNoteRunes {
		return invalid(fmt.Sprintf("成色备注不超过 %d 个字符", maxNoteRunes))
	}
	if utf8.RuneCountInString(purchase.Accessories) > maxNoteRunes {
		return invalid(fmt.Sprintf("配件清单不超过 %d 个字符", maxNoteRunes))
	}
	if utf8.RuneCountInString(purchase.ListedCookieID) > maxListedIDRunes {
		return invalid(fmt.Sprintf("上架账号标识不超过 %d 个字符", maxListedIDRunes))
	}
	if utf8.RuneCountInString(purchase.ListedItemID) > maxListedIDRunes {
		return invalid(fmt.Sprintf("上架商品标识不超过 %d 个字符", maxListedIDRunes))
	}
	if purchase.BuyPriceCents < 0 || purchase.BuyShippingCents < 0 || purchase.SellShippingCents < 0 ||
		purchase.TargetProfitCents < 0 || purchase.ExpectedPriceCents < 0 {
		return invalid("金额不能为负数")
	}
	if purchase.BoughtAtUnix < 0 {
		return invalid("买入时间不能为负数")
	}
	if purchase.CandidateID < 0 {
		return invalid("来源候选标识不能为负数")
	}
	return validateStatus(purchase.Status)
}

// validateStatus 校验采购单状态是否在允许集合内。
func validateStatus(status string) error {
	// ok 表示该状态是否被允许。
	if _, ok := purchaseStatuses[status]; !ok {
		return invalid("采购单状态无效")
	}
	return nil
}

// validateCostSettings 校验费率范围与金额非负；费率之和达到 100% 时底价无解，直接拒绝。
// 四张筛选关键词表在这里做长度与条目数上限：它们直接参与子串匹配，
// 单条过长或条目过多会把配置变成「全量命中」，等于把护栏静默关掉。
func validateCostSettings(settings CostSettings) error {
	if settings.PlatformFeeBps < 0 || settings.ReturnLossBps < 0 {
		return invalid("费率不能为负数")
	}
	if settings.PlatformFeeBps+settings.ReturnLossBps >= basisPointsPerUnit {
		return invalid("平台服务费率与退货损耗率之和必须小于 100%")
	}
	if settings.DefaultSellShippingCents < 0 || settings.DefaultTargetProfitCents < 0 {
		return invalid("默认运费与目标毛利不能为负数")
	}
	if settings.PressureDays < 0 {
		return invalid("压货天数不能为负数")
	}
	if settings.MaxBuyPriceCents < 0 || settings.MinProfitCents < 0 {
		return invalid("买入上限与最低毛利不能为负数")
	}
	// keywordTables 按展示顺序列出四张需要校验的表，标签用于拼出可定位的失败原因。
	keywordTables := []struct {
		// label 是面向用户的表名。
		label string
		// values 是该表的原始关键词集合。
		values []string
	}{
		{label: "类目白名单", values: settings.AllowedCategories},
		{label: "品牌黑名单", values: settings.BannedBrandKeywords},
		{label: "需资质关键词", values: settings.RequireQualified},
		{label: "虚拟商品关键词", values: settings.VirtualKeywords},
	}
	// table 是当前待校验的关键词表。
	for _, table := range keywordTables {
		if len(table.values) > maxScreeningKeywordCount {
			return invalid(fmt.Sprintf("%s最多 %d 条", table.label, maxScreeningKeywordCount))
		}
		// keyword 是当前待校验的单条关键词。
		for _, keyword := range table.values {
			if utf8.RuneCountInString(keyword) > maxScreeningKeywordRunes {
				return invalid(fmt.Sprintf("%s单项不超过 %d 个字符", table.label, maxScreeningKeywordRunes))
			}
		}
	}
	return nil
}
