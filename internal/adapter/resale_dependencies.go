package adapter

import (
	"errors"
	"log/slog"

	"xianyu-go/internal/db"
)

// ResaleDependencies 封装转卖工作台各用例所需的窄适配器构造能力。
// 它只在 adapter 内部持有 Store，避免转卖装配依赖通用设施容器。
type ResaleDependencies struct {
	// store 是转卖适配器共享的数据库入口，不向 Server 或应用层暴露。
	store *db.Store
}

// NewResaleDependencies 构造转卖专用依赖，并在缺少数据库入口时立即返回错误。
func NewResaleDependencies(store *db.Store) (*ResaleDependencies, error) {
	if store == nil {
		return nil, errors.New("转卖依赖 Store 不能为空")
	}
	return &ResaleDependencies{store: store}, nil
}

// NewResaleAIBudgetGate 创建转卖 AI 用户级预算闸门；nil 接收者返回 nil，调用方按不受限处理。
func (d *ResaleDependencies) NewResaleAIBudgetGate() *ResaleAIBudgetGate {
	if d == nil {
		return nil
	}
	return NewResaleAIBudgetGate(d.store, slog.Default())
}

// NewResaleRepository 创建采购台账与成本参数仓储适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleRepository() *ResaleRepository {
	if d == nil {
		return nil
	}
	return NewResaleRepository(d.store)
}

// NewResaleMarketRepository 创建行情样本仓储适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleMarketRepository() *ResaleMarketRepository {
	if d == nil {
		return nil
	}
	return NewResaleMarketRepository(d.store)
}

// NewResaleCandidateRepository 创建选品池仓储适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleCandidateRepository() *ResaleCandidateRepository {
	if d == nil {
		return nil
	}
	return NewResaleCandidateRepository(d.store)
}

// NewResaleMarketSearcher 创建行情搜索平台适配器；nil 接收者返回 nil 以便组合根统一判空。
// clientProvider 由组合根传入平台客户端工厂：适配器内部不得自行构造平台客户端，也不得注入自带 HTTP 客户端，
// 否则会绕开账号级节流器。
func (d *ResaleDependencies) NewResaleMarketSearcher(clientProvider func() MTOPClient) *ResaleMarketSearcher {
	if d == nil {
		return nil
	}
	return NewResaleMarketSearcher(d.store, clientProvider)
}

// NewResaleAIConfigReader 创建选品解析的 AI 配置读取适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleAIConfigReader() *ResaleAIConfigReader {
	if d == nil {
		return nil
	}
	return NewResaleAIConfigReader(NewSettingsRepository(d.store))
}

// NewResaleInspectionRepository 创建验货记录仓储适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleInspectionRepository() *ResaleInspectionRepository {
	if d == nil {
		return nil
	}
	return NewResaleInspectionRepository(d.store)
}

// NewResaleSaleRepository 创建销售单仓储适配器；nil 接收者返回 nil 以便组合根统一判空。
// 该适配器同时满足销售单读取端口与流动性明细读取端口，金额换算与订单状态归一都在其中完成。
func (d *ResaleDependencies) NewResaleSaleRepository() *ResaleSaleRepository {
	if d == nil {
		return nil
	}
	return NewResaleSaleRepository(d.store)
}

// NewResaleReturnRepository 创建退货对账仓储适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleReturnRepository() *ResaleReturnRepository {
	if d == nil {
		return nil
	}
	return NewResaleReturnRepository(d.store)
}

// NewResaleWriteUnitOfWork 创建转卖跨仓储写入事务适配器；nil 接收者返回 nil 以便组合根统一判空。
// 登记销售单与登记退货都是跨仓储写入，必须走该事务边界，不得由调用方直接开启数据库事务。
func (d *ResaleDependencies) NewResaleWriteUnitOfWork() *ResaleWriteUnitOfWork {
	if d == nil {
		return nil
	}
	return NewResaleWriteUnitOfWork(d.store)
}

// NewResaleDraftRepository 创建上架草稿仓储适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleDraftRepository() *ResaleDraftRepository {
	if d == nil {
		return nil
	}
	return NewResaleDraftRepository(d.store)
}

// NewResaleDraftDelister 创建上架草稿下架平台适配器；nil 接收者返回 nil 以便组合根统一判空。
// clientProvider 由组合根传入平台客户端工厂：适配器内部不得自行构造平台客户端，也不得注入自带 HTTP 客户端，
// 否则会绕开账号级节流器。
func (d *ResaleDependencies) NewResaleDraftDelister(clientProvider func() MTOPClient) *ResaleDraftDelister {
	if d == nil {
		return nil
	}
	return NewResaleDraftDelister(d.store, clientProvider)
}

// NewResaleRepriceRepository 创建改价审计与频率统计仓储适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleRepriceRepository() *ResaleRepriceRepository {
	if d == nil {
		return nil
	}
	return NewResaleRepriceRepository(d.store)
}

// NewResaleRepricer 创建受控在售改价平台适配器；nil 接收者返回 nil 以便组合根统一判空。
// clientProvider 由组合根传入平台客户端工厂：适配器内部不得自行构造平台客户端，也不得注入自带 HTTP 客户端，
// 否则会绕开账号级节流器。
func (d *ResaleDependencies) NewResaleRepricer(clientProvider func() MTOPClient) *ResaleRepricer {
	if d == nil {
		return nil
	}
	return NewResaleRepricer(d.store, clientProvider)
}

// NewResaleAIUsage 创建转卖 AI 用量账本；nil 接收者返回 nil 以便组合根统一判空。
// 返回值满足本包消费者定义的 ResaleAIUsageRecorder 窄端口：组合根把它交给带记账的解析器与写稿器构造函数。
// 账本缺失时组合根必须回落旧构造函数（不带记账），以保持「未接入记账也照常可用」的既有降级语义。
func (d *ResaleDependencies) NewResaleAIUsage() *db.ResaleAIUsage {
	if d == nil || d.store == nil || d.store.ResaleAIUsage == nil {
		return nil
	}
	return d.store.ResaleAIUsage
}

// NewResaleAIDraftConfigReader 创建上架写稿的 AI 配置读取适配器；nil 接收者返回 nil 以便组合根统一判空。
// 与选品解析的配置读取器共用同一组系统设置，但审计资源名不同，因此必须分开构造。
func (d *ResaleDependencies) NewResaleAIDraftConfigReader() *ResaleAIDraftConfigReader {
	if d == nil {
		return nil
	}
	return NewResaleAIDraftConfigReader(NewSettingsRepository(d.store))
}

// NewResaleAIDraftWriter 创建上架写稿适配器；nil 接收者或配置端口缺失时返回错误。
// 写稿是可降级能力：组合根拿到错误后必须传 nil 给应用层而不是阻断启动。
func (d *ResaleDependencies) NewResaleAIDraftWriter(config AIConfigReader) (*ResaleAIDraftWriter, error) {
	if d == nil {
		return nil, errors.New("转卖依赖未初始化")
	}
	return NewResaleAIDraftWriter(config)
}

// NewResaleDraftPublisher 创建上架草稿发布适配器；nil 接收者或任一端口缺失时返回错误。
// images 与 publisher 均由组合根传入：适配器内部不得自行构造图片库或平台发布服务，
// 否则会绕过单品发布操作账本，产生第二条无法幂等恢复的发布路径。
func (d *ResaleDependencies) NewResaleDraftPublisher(images resaleDraftImageSource, publisher resaleDraftPublishService) (*ResaleDraftPublisher, error) {
	if d == nil {
		return nil, errors.New("转卖依赖未初始化")
	}
	return NewResaleDraftPublisher(images, publisher)
}

// NewResaleAIVisionConfigReader 创建视觉链路的 AI 配置读取适配器；nil 接收者返回 nil 以便组合根统一判空。
// 视觉链路只读 ai_vision_model，审计资源名为 resale_vision，与选品解析的配置读取器分开构造。
func (d *ResaleDependencies) NewResaleAIVisionConfigReader() *ResaleAIVisionConfigReader {
	if d == nil {
		return nil
	}
	return NewResaleAIVisionConfigReader(NewSettingsRepository(d.store))
}

// NewResaleAIOcrConfigReader 创建面单 OCR 的 AI 配置读取适配器；nil 接收者返回 nil 以便组合根统一判空。
// 面单识别与视觉预填共用同一视觉模型，但审计资源名为 resale_ocr，必须能分辨用途。
func (d *ResaleDependencies) NewResaleAIOcrConfigReader() *ResaleAIOcrConfigReader {
	if d == nil {
		return nil
	}
	return NewResaleAIOcrConfigReader(NewSettingsRepository(d.store))
}

// NewResaleAIDenoiseConfigReader 创建行情样本去噪的 AI 配置读取适配器；nil 接收者返回 nil 以便组合根统一判空。
// 去噪按轻量层口径读模型名，审计资源名为 resale_market_denoise，与选品解析、视觉链路互相独立。
func (d *ResaleDependencies) NewResaleAIDenoiseConfigReader() *ResaleAIDenoiseConfigReader {
	if d == nil {
		return nil
	}
	return NewResaleAIDenoiseConfigReader(NewSettingsRepository(d.store))
}

// NewResaleAIVisionParser 创建视觉链路解析适配器；nil 接收者或配置端口缺失时返回错误。
// 视觉链路是可降级能力：组合根拿到错误后必须传 nil 给应用层而不是阻断启动。
func (d *ResaleDependencies) NewResaleAIVisionParser(config AIConfigReader) (*ResaleAIVisionParser, error) {
	if d == nil {
		return nil, errors.New("转卖依赖未初始化")
	}
	return NewResaleAIVisionParser(config)
}

// NewResaleAIOcrParser 创建面单识别适配器；nil 接收者或配置端口缺失时返回错误。
// 面单识别是可降级能力：组合根拿到错误后必须传 nil 给应用层而不是阻断启动。
func (d *ResaleDependencies) NewResaleAIOcrParser(config AIConfigReader) (*ResaleAIOcrParser, error) {
	if d == nil {
		return nil, errors.New("转卖依赖未初始化")
	}
	return NewResaleAIOcrParser(config)
}

// NewResaleAIDenoiseParser 创建行情去噪适配器；nil 接收者或配置端口缺失时返回错误。
// 行情去噪是可降级能力：模型不可用时应用层走确定性规则降级，组合根不得因此阻断启动。
func (d *ResaleDependencies) NewResaleAIDenoiseParser(config AIConfigReader) (*ResaleAIDenoiseParser, error) {
	if d == nil {
		return nil, errors.New("转卖依赖未初始化")
	}
	return NewResaleAIDenoiseParser(config)
}

// NewResaleVisionImageSource 创建视觉链路图片读取适配器；nil 接收者或图片库端口缺失时返回错误。
// library 由组合根传入图片库服务：适配器内部不得自行构造图片库，也不得绕过用户归属校验。
func (d *ResaleDependencies) NewResaleVisionImageSource(library resaleVisionLibraryImageSource) (*ResaleVisionImageSource, error) {
	if d == nil {
		return nil, errors.New("转卖依赖未初始化")
	}
	return NewResaleVisionImageSource(library)
}

// NewResaleInspectionImageOwnership 创建验货图片归属判定适配器；nil 接收者或图片库端口缺失时返回错误。
// images 由组合根传入图片元数据仓储：适配器内部不得自行构造图片库，也不得绕过用户归属校验。
// 归属判定是验货写入的安全前置，构造失败必须阻断装配而不是降级为「不校验」。
func (d *ResaleDependencies) NewResaleInspectionImageOwnership(images resaleInspectionLibraryImageReader) (*ResaleInspectionImageOwnership, error) {
	if d == nil {
		return nil, errors.New("转卖依赖未初始化")
	}
	return NewResaleInspectionImageOwnership(images)
}
