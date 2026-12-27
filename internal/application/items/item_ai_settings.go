package items

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	// ItemAIOverrideInherit 表示商品沿用账号级 AI 启停状态。
	ItemAIOverrideInherit = "inherit"
	// ItemAIOverrideEnabled 表示商品强制启用 AI 回复。
	ItemAIOverrideEnabled = "enabled"
	// ItemAIOverrideDisabled 表示商品强制停用 AI 回复。
	ItemAIOverrideDisabled = "disabled"
	// ItemAIContextMaxRunes 是商品专属资料允许保存的最大 Unicode 字符数。
	// 人工区与系统区共用同一上限：两区都会被注入同一条 AI 提示词，放宽任一区都会让提示词体积失控。
	// 该值必须与 internal/db 的同名常量保持一致，改动时两处同步。
	ItemAIContextMaxRunes = 12000
)

var (
	// ErrItemAISettingsForbidden 表示当前用户无权访问指定账号。
	ErrItemAISettingsForbidden = errors.New("无权限操作该账号")
	// ErrItemAISettingsItemNotFound 表示账号下不存在当前可用商品。
	ErrItemAISettingsItemNotFound = errors.New("商品不存在")
	// ErrItemAISettingsInvalidOverride 表示覆盖值不属于三态契约。
	ErrItemAISettingsInvalidOverride = errors.New("商品 AI 覆盖值无效")
	// ErrItemAISettingsContextTooLong 表示商品资料超过 12000 个 Unicode 字符。
	ErrItemAISettingsContextTooLong = errors.New("商品 AI 资料过长")
	// ErrItemAISettingsInvalidContext 表示商品资料不是有效 Unicode 文本。
	ErrItemAISettingsInvalidContext = errors.New("商品 AI 资料必须是有效 Unicode 文本")
)

// ItemAISettings 是应用层使用的商品级 AI 配置模型。
// 人工区与系统区在同一个模型里并存但归属不同写入方：人工保存只写 Context，
// 上架同步只写 SyncedContext，任何一侧都不得覆盖另一侧。
type ItemAISettings struct {
	// CookieID 是商品所属账号标识。
	CookieID string
	// ItemID 是账号范围内的平台商品标识。
	ItemID string
	// Override 是 inherit、enabled 或 disabled 三态覆盖值。
	Override string
	// Context 是人工区：使用者在商品页维护的商品专属资料。
	Context string
	// SyncedContext 是系统区：上架成功后由同步流程写入的公开商品事实。
	// 它只允许包含可对买家披露的事实，绝不允许包含成本、底价或毛利等经营数值。
	SyncedContext string
	// ContextManualLocked 表示人工区当前是否由人工持有（非空人工资料即为真）。
	// 它只表达「人工区归人工」，不改变 Override 三态，也不阻止系统区继续同步。
	ContextManualLocked bool
	// SyncedAtUnix 是系统区最近一次同步时间（Unix 秒）；0 表示从未同步，不等于 1970 年。
	SyncedAtUnix int64
}

// ItemAISettingsRepository 定义商品级 AI 配置用例所需的最小归属与持久化能力。
type ItemAISettingsRepository interface {
	// AccountOwned 判断账号是否属于指定用户，不读取账号凭证。
	AccountOwned(context.Context, int64, string) (bool, error)
	// ItemExists 判断账号下当前未删除商品是否存在。
	ItemExists(context.Context, string, string) (bool, error)
	// Get 读取独立配置；无记录时返回默认继承配置。
	Get(context.Context, string, string) (ItemAISettings, error)
	// Upsert 创建或更新独立配置的人工区与三态覆盖。
	// 实现方必须忽略入参里的 SyncedContext 与 SyncedAtUnix：人工保存永远不得覆盖系统区。
	Upsert(context.Context, ItemAISettings) error
	// UpsertSyncedFacts 只写系统区与同步时间，参数依次为上下文、账号标识、商品标识、
	// 系统区正文与同步时间（Unix 秒）；返回值是写入错误。
	// 实现方绝不触碰人工区与三态覆盖：记录不存在时按「继承 + 空人工区 + 未接管」插入最小事实。
	UpsertSyncedFacts(context.Context, string, string, string, int64) error
	// Delete 删除独立配置并恢复继承语义。
	Delete(context.Context, string, string) error
}

// ItemAISettingsService 编排商品级 AI 配置的授权、校验和持久化。
type ItemAISettingsService struct {
	// repository 保存商品归属和 AI 配置持久化端口。
	repository ItemAISettingsRepository
}

// NewItemAISettingsService 创建商品级 AI 配置服务并校验必需端口。
func NewItemAISettingsService(repository ItemAISettingsRepository) (*ItemAISettingsService, error) {
	if repository == nil {
		return nil, errors.New("商品 AI 配置仓储端口不能为空")
	}
	return &ItemAISettingsService{repository: repository}, nil
}

// Get 校验 userID 对 cookieID 和 itemID 的访问权后返回商品级 AI 配置。
func (service *ItemAISettingsService) Get(ctx context.Context, userID int64, cookieID, itemID string) (ItemAISettings, error) {
	// normalizedCookieID 和 normalizedItemID 是去除边界空白后的稳定业务标识。
	normalizedCookieID, normalizedItemID := strings.TrimSpace(cookieID), strings.TrimSpace(itemID)
	if service == nil || service.repository == nil {
		return ItemAISettings{}, errors.New("商品 AI 配置服务未初始化")
	}
	if userID <= 0 || normalizedCookieID == "" {
		return ItemAISettings{}, ErrItemAISettingsForbidden
	}
	if normalizedItemID == "" {
		return ItemAISettings{}, ErrItemAISettingsItemNotFound
	}
	// accessErr 保存账号和商品归属校验结果。
	if accessErr := service.authorize(ctx, userID, normalizedCookieID, normalizedItemID); accessErr != nil {
		return ItemAISettings{}, accessErr
	}
	return service.repository.Get(ctx, normalizedCookieID, normalizedItemID)
}

// Save 校验授权和输入后保存人工区配置；仅当继承账号且两区都为空时才删除独立记录。
//
// 校验顺序不可调换：身份 → 三态 → 人工区编码 → 人工区长度 → 授权 → 读取现有记录 → 删除判定。
// 读取现有记录必须排在授权之后、删除判定之前：系统区内容决定这条记录还能不能被物理删除，
// 而授权之前的任何读取都会让越权请求读到商品知识库的存在性。
//
// 人工保存永不写系统区：入参里的 SyncedContext 与 SyncedAtUnix 被刻意丢弃，
// 系统区只能由上架同步通过 UpsertSyncedFacts 写入。
func (service *ItemAISettingsService) Save(ctx context.Context, userID int64, settings ItemAISettings) error {
	if service == nil || service.repository == nil {
		return errors.New("商品 AI 配置服务未初始化")
	}
	// normalized 保存规范化业务标识后的配置，资料正文保持用户输入不变。
	normalized := settings
	normalized.CookieID = strings.TrimSpace(settings.CookieID)
	normalized.ItemID = strings.TrimSpace(settings.ItemID)
	normalized.Override = strings.TrimSpace(settings.Override)
	if userID <= 0 || normalized.CookieID == "" {
		return ErrItemAISettingsForbidden
	}
	if normalized.ItemID == "" {
		return ErrItemAISettingsItemNotFound
	}
	if !validItemAISettingsOverride(normalized.Override) {
		return ErrItemAISettingsInvalidOverride
	}
	if !utf8.ValidString(normalized.Context) {
		return ErrItemAISettingsInvalidContext
	}
	if utf8.RuneCountInString(normalized.Context) > ItemAIContextMaxRunes {
		return ErrItemAISettingsContextTooLong
	}
	// accessErr 保存账号和商品归属校验结果。
	if accessErr := service.authorize(ctx, userID, normalized.CookieID, normalized.ItemID); accessErr != nil {
		return accessErr
	}
	// existing、existingErr 保存当前已落库的记录与读取失败原因；无记录时仓储返回继承语义与空系统区。
	existing, existingErr := service.repository.Get(ctx, normalized.CookieID, normalized.ItemID)
	if existingErr != nil {
		return existingErr
	}
	// 只有「两区都空」才允许物理删除：系统区非空时删除会连带抹掉上架同步写入的公开事实，
	// 而那些事实没有第二条恢复路径。
	if normalized.Override == ItemAIOverrideInherit && normalized.Context == "" && existing.SyncedContext == "" {
		return service.repository.Delete(ctx, normalized.CookieID, normalized.ItemID)
	}
	// 系统区与同步时间不属于人工保存的写入范围，丢弃调用方可能传入的任何值。
	normalized.SyncedContext = ""
	normalized.SyncedAtUnix = 0
	// 接管标记只升不降：人工一旦保存过非空资料即永久视为人工接管，直到整行被物理删除。
	// 单向置位是必须的——系统同步可能先于任何人工保存建行，若标记可被后续空资料保存写回假，
	// 「人工区归人工」这条事实就会在一次清空资料的保存后被静默抹掉。
	normalized.ContextManualLocked = existing.ContextManualLocked || normalized.Context != ""
	return service.repository.Upsert(ctx, normalized)
}

// authorize 依次校验账号归属和当前商品存在性，基础设施错误保持原样返回。
func (service *ItemAISettingsService) authorize(ctx context.Context, userID int64, cookieID, itemID string) error {
	// accountOwned 和 accountErr 保存不读取凭证的账号归属检查结果。
	accountOwned, accountErr := service.repository.AccountOwned(ctx, userID, cookieID)
	if accountErr != nil {
		return accountErr
	}
	if !accountOwned {
		return ErrItemAISettingsForbidden
	}
	// itemExists 和 itemErr 保存当前未删除商品的存在性检查结果。
	itemExists, itemErr := service.repository.ItemExists(ctx, cookieID, itemID)
	if itemErr != nil {
		return itemErr
	}
	if !itemExists {
		return ErrItemAISettingsItemNotFound
	}
	return nil
}

// validItemAISettingsOverride 判断覆盖值是否属于应用契约允许的三态集合。
func validItemAISettingsOverride(override string) bool {
	return override == ItemAIOverrideInherit || override == ItemAIOverrideEnabled || override == ItemAIOverrideDisabled
}
