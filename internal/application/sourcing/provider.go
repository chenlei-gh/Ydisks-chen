package sourcing

import (
	"context"
	"errors"
	"strings"
)

const (
	// Platform1688 表示 1688 批发货源平台。
	Platform1688 = "1688"
	// PlatformPDDWholesale 表示拼多多批发（预留枚举）。
	PlatformPDDWholesale = "pdd_wholesale"
	// PlatformYiwugo 表示义乌购（预留枚举）。
	PlatformYiwugo = "yiwugo"
)

const (
	// ImportModeManual 表示用户完全手工填写货源字段。
	ImportModeManual = "manual"
	// ImportModeSemiAuto 表示用户粘贴链接或摘要后由系统辅助结构化校验。
	ImportModeSemiAuto = "semi_auto"
)

const (
	// OfferStatusActive 表示货源可用于绑定闲鱼直发商品。
	OfferStatusActive = "active"
	// OfferStatusArchived 表示货源已归档，不再参与新建绑定。
	OfferStatusArchived = "archived"
)

// ErrValidation 表示货源导入、绑定或直发状态流转入参不合法。
var ErrValidation = errors.New("货源或直发参数不合法")

// ErrNotFound 表示目标货源、映射或直发任务不存在或不属于当前用户。
var ErrNotFound = errors.New("货源或直发记录不存在")

// ErrConflict 表示唯一键冲突、跨用户归属冲突或状态机并发冲突。
var ErrConflict = errors.New("货源或直发记录冲突")

// ProviderDescriptor 描述一个受支持的货源平台枚举及其当前接入能力。
type ProviderDescriptor struct {
	// Platform 是稳定的平台标识，对应枚举常量。
	Platform string
	// DisplayName 是面向界面展示的中文平台名称。
	DisplayName string
	// ManualEnabled 表示当前是否允许手动/半自动导入。
	ManualEnabled bool
	// APIEnabled 表示当前是否已接入官方只读 API；未经授权确认前恒为 false。
	APIEnabled bool
	// StatusNote 是给用户的能力说明（不涉及任何凭证）。
	StatusNote string
}

// ProviderOffer 是只读 SourcingProvider 返回的标准货源摘要（预留给未来官方 API 适配器）。
type ProviderOffer struct {
	// Platform 是货源平台标识。
	Platform string
	// SourceItemID 是上游平台商品 ID。
	SourceItemID string
	// Title 是商品标题。
	Title string
	// SourceURL 是商品详情链接。
	SourceURL string
	// CostCents 是进货单价（单位：分）。
	CostCents int64
	// ShippingCents 是默认运费（单位：分）。
	ShippingCents int64
	// MOQ 是最小起批量。
	MOQ int64
	// SKUs 是上游规格列表。
	SKUs []string
}

// SourcingProvider 是多货源平台只读抽象接口；严格禁止写入、爬页或自动下单能力。
type SourcingProvider interface {
	// Platform 返回该适配器对应的平台枚举。
	Platform() string
	// FetchOffer 按授权范围只读拉取指定上游商品摘要。
	FetchOffer(ctx context.Context, userID int64, sourceItemID string) (ProviderOffer, error)
}

// DefaultProviders 返回内置预留的货源平台清单。
// 当前阶段仅开放手动/半自动导入，官方 API 均未启用。
func DefaultProviders() []ProviderDescriptor {
	return []ProviderDescriptor{
		{
			Platform:      Platform1688,
			DisplayName:   "1688 批发",
			ManualEnabled: true,
			APIEnabled:    false,
			StatusNote:    "支持手动/半自动导入；官方分销 API 待授权确认后接入",
		},
		{
			Platform:      PlatformPDDWholesale,
			DisplayName:   "拼多多批发",
			ManualEnabled: true,
			APIEnabled:    false,
			StatusNote:    "预留平台枚举，当前仅支持手动/半自动导入",
		},
		{
			Platform:      PlatformYiwugo,
			DisplayName:   "义乌购",
			ManualEnabled: true,
			APIEnabled:    false,
			StatusNote:    "预留平台枚举，当前仅支持手动/半自动导入",
		},
	}
}

// IsSupportedPlatform 判断平台标识是否属于受支持的枚举集合。
func IsSupportedPlatform(platform string) bool {
	// trimmed 保存归一化后的平台标识。
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case Platform1688, PlatformPDDWholesale, PlatformYiwugo:
		return true
	default:
		return false
	}
}

// riskRule 定义一条货源标题/备注的风险词检测规则。
type riskRule struct {
	// code 是稳定的机器可读风险标记。
	code string
	// keywords 是触发该标记的关键词列表。
	keywords []string
}

// defaultRiskRules 保存面向无货源直发场景的基础品牌、合规与履约风险词。
var defaultRiskRules = []riskRule{
	{code: "brand_ip_review", keywords: []string{"同款", "平替", "复刻", "高仿", "原单", "尾单", "1:1", "联名"}},
	{code: "counterfeit_risk", keywords: []string{"a货", "精仿", "假一", "仿品", "无授权"}},
	{code: "medical_or_food", keywords: []string{"保健品", "药品", "处方", "减肥药", "电子烟", "烟弹"}},
	{code: "presale_delay", keywords: []string{"预售", "定制", "7天发货", "15天发货", "工期"}},
	{code: "virtual_mismatch", keywords: []string{"网盘", "激活码", "卡密", "兑换码", "虚拟商品"}},
}

// DetectOfferRiskFlags 对货源标题、规格和备注进行确定性风险词扫描。
// 返回去重且按规则顺序排列的风险标记切片（无命中时返回空非 nil 切片）。
func DetectOfferRiskFlags(title string, skus []string, notes string) []string {
	// combined 保存统一小写后的待检测文本。
	combined := strings.ToLower(strings.Join(append([]string{title, notes}, skus...), " "))
	// flags 保存命中的风险标记。
	flags := make([]string, 0)
	// rule 是风险词扫描规则，包含机器可读标记与触发关键词。
	for _, rule := range defaultRiskRules {
		// kw 是规则内的候选触发关键词（已统一按小写比较）。
		for _, kw := range rule.keywords {
			if strings.Contains(combined, kw) {
				flags = append(flags, rule.code)
				break
			}
		}
	}
	return flags
}
