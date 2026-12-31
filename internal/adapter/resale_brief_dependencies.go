package adapter

// NewResaleBriefAIConfigReader 创建绑定当前转卖依赖存储的每日简报 AI 配置读取适配器；
// nil 接收者或缺失 Store 时返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleBriefAIConfigReader() *ResaleBriefAIConfigReader {
	if d == nil || d.store == nil {
		return nil
	}
	return NewResaleBriefAIConfigReader(NewSettingsRepository(d.store))
}

// NewResaleBriefTextAI 创建自带用量账本的每日简报点评文本模型适配器；nil 接收者返回 nil。
// 配置读取端口与账本都从当前依赖构造：账本缺失时不传记账端口（而不是传 typed-nil），
// 保持「未接入记账也照常可用」的既有降级语义；Store 缺失时配置端口为 nil，由调用入口拒绝并保证零 HTTP。
func (d *ResaleDependencies) NewResaleBriefTextAI() *ResaleBriefTextAI {
	if d == nil {
		return nil
	}
	// reader 是简报专用 AI 配置读取端口；Store 缺失时为 nil，由 GenerateBriefCommentary 入口拒绝。
	reader := d.NewResaleBriefAIConfigReader()
	// usage 是转卖 AI 用量账本；缺失时走不带记账的构造分支，避免 typed-nil 进入记账 helper。
	usage := d.NewResaleAIUsage()
	if usage == nil {
		return NewResaleBriefTextAI(reader)
	}
	return NewResaleBriefTextAI(reader, usage)
}

// NewResaleBriefRepository 创建每日简报与进阶模型共用的仓储适配器；nil 接收者或缺失 Store 时返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleBriefRepository() *ResaleBriefRepository {
	if d == nil || d.store == nil {
		return nil
	}
	return NewResaleBriefRepository(d.store)
}

// NewResaleDenoiseSnapshotWriter 创建行情去噪批次摘要写入适配器；nil 接收者或缺失 Store 时返回 nil 以便组合根统一判空。
func (d *ResaleDependencies) NewResaleDenoiseSnapshotWriter() *ResaleDenoiseSnapshotWriter {
	if d == nil || d.store == nil {
		return nil
	}
	return NewResaleDenoiseSnapshotWriter(d.store)
}
