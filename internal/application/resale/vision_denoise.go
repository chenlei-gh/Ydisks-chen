package resale

import "context"

// MaxMarketDenoiseSamples 是单次行情去噪允许的最大样本条数，与手动单页搜索最多 30 条样本保持一致。
// 超过上限时由应用层与适配器直接拒绝，绝不循环或二次抓取补样本：去噪只消费已落库的本地样本。
const MaxMarketDenoiseSamples = 30

// MarketSampleVerdict 是 AI 去噪端口对单条行情样本给出的保留或剔除判定。
// Reason 必须是中文理由；Keep 为 false 时用于展示剔除原因，Keep 为 true 时可为空或补充说明。
type MarketSampleVerdict struct {
	// SampleID 是被判定的行情样本主键，必须与入参样本逐条对应。
	SampleID int64
	// Keep 表示该样本是否保留为有效行情样本；false 表示作为噪声剔除。
	Keep bool
	// Reason 是中文判定理由，例如「配件」「壳膜」「坏机」「锁机」「求购贴」「不匹配配置」「缺价」。
	Reason string
}

// MarketDenoiseParser 是行情样本 AI 去噪端口，由本包（消费者）定义。
// 实现方只把已落库样本交给管理员配置的模型并归一化为逐条保留/剔除判定，
// 不得发起任何平台请求、不得改写样本、不得落库；模型失败时由应用层走确定性规则降级。
type MarketDenoiseParser interface {
	// DenoiseSamples 返回与入参样本主键对应的判定列表；samples 为空时返回 ValidationError。
	// userID 用于按该用户身份受控读取敏感 AI 配置并留下访问审计。
	DenoiseSamples(ctx context.Context, userID int64, samples []MarketSample) ([]MarketSampleVerdict, error)
}
