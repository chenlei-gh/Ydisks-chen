package adapter

import (
	"context"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
)

// TestResaleBriefFactoriesNilDependencies 验证空指针依赖入口的四个简报工厂方法都返回 nil 而非 panic。
func TestResaleBriefFactoriesNilDependencies(t *testing.T) {
	// nilDeps 是空指针依赖入口。
	var nilDeps *ResaleDependencies
	// reader 是空指针依赖入口返回的配置读取器，必须为 nil。
	if reader := nilDeps.NewResaleBriefAIConfigReader(); reader != nil {
		t.Fatalf("空指针依赖必须返回 nil 配置读取器")
	}
	// ai 是空指针依赖入口返回的文本模型，必须为 nil。
	if ai := nilDeps.NewResaleBriefTextAI(); ai != nil {
		t.Fatalf("空指针依赖必须返回 nil 文本模型")
	}
	// repo 是空指针依赖入口返回的仓储，必须为 nil。
	if repo := nilDeps.NewResaleBriefRepository(); repo != nil {
		t.Fatalf("空指针依赖必须返回 nil 仓储")
	}
	// writer 是空指针依赖入口返回的去噪写入器，必须为 nil。
	if writer := nilDeps.NewResaleDenoiseSnapshotWriter(); writer != nil {
		t.Fatalf("空指针依赖必须返回 nil 去噪写入器")
	}
}

// TestResaleBriefFactoriesZeroDependencies 验证未绑定 Store 的依赖入口：配置读取器、仓储、去噪写入器返回 nil；
// 文本模型仍返回非 nil（仅 d==nil 才返回 nil），但调用入口因配置端口缺失而拒绝。
func TestResaleBriefFactoriesZeroDependencies(t *testing.T) {
	// zeroDeps 是未绑定 Store 的依赖入口。
	zeroDeps := &ResaleDependencies{}
	// reader 是缺少 Store 时返回的配置读取器，必须为 nil。
	if reader := zeroDeps.NewResaleBriefAIConfigReader(); reader != nil {
		t.Fatalf("缺少 Store 必须返回 nil 配置读取器")
	}
	// repo 是缺少 Store 时返回的仓储，必须为 nil。
	if repo := zeroDeps.NewResaleBriefRepository(); repo != nil {
		t.Fatalf("缺少 Store 必须返回 nil 仓储")
	}
	// writer 是缺少 Store 时返回的去噪写入器，必须为 nil。
	if writer := zeroDeps.NewResaleDenoiseSnapshotWriter(); writer != nil {
		t.Fatalf("缺少 Store 必须返回 nil 去噪写入器")
	}
	// ai 是缺少 Store 时构造的文本模型；必须非 nil 以避免组合根 typed-nil。
	ai := zeroDeps.NewResaleBriefTextAI()
	if ai == nil || ai.inner == nil {
		t.Fatalf("缺少 Store 时文本模型仍须返回非 nil 适配器")
	}
	if ai.inner.recorder != nil {
		t.Fatalf("账本缺失时不得传入 typed-nil 记账端口")
	}
	// text、generateErr 是未装配配置端口时的点评与失败原因。
	text, generateErr := ai.GenerateBriefCommentary(context.Background(), 1, briefCommentaryFixture())
	if generateErr == nil || text != "" {
		t.Fatalf("配置端口缺失必须拒绝: text=%q err=%v", text, generateErr)
	}
}

// TestResaleBriefFactoriesRealStore 验证绑定真实 Store 时四个工厂都构造成功，且文本模型自带真实账本记账端口。
func TestResaleBriefFactoriesRealStore(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// deps、depsErr 是绑定真实 Store 的转卖依赖入口与构造失败原因。
	deps, depsErr := NewResaleDependencies(store)
	if depsErr != nil {
		t.Fatalf("NewResaleDependencies: %v", depsErr)
	}
	// reader 是工厂构造的配置读取器，必须带设置仓储。
	reader := deps.NewResaleBriefAIConfigReader()
	if reader == nil || reader.settings == nil {
		t.Fatalf("真实 Store 下必须构造带设置仓储的配置读取器")
	}
	// repo 是工厂构造的简报仓储，必须带数据库入口。
	repo := deps.NewResaleBriefRepository()
	if repo == nil || repo.store != store {
		t.Fatalf("真实 Store 下必须构造绑定同一 Store 的仓储")
	}
	// writer 是工厂构造的去噪写入器，必须带批次仓储。
	writer := deps.NewResaleDenoiseSnapshotWriter()
	if writer == nil || writer.batches != store.ResaleDenoiseBatches {
		t.Fatalf("真实 Store 下必须构造绑定批次仓储的去噪写入器")
	}
	// ai 是工厂构造的文本模型，必须自带真实账本记账端口。
	ai := deps.NewResaleBriefTextAI()
	if ai == nil || ai.inner == nil {
		t.Fatalf("真实 Store 下必须构造非 nil 文本模型")
	}
	if ai.inner.recorder == nil {
		t.Fatalf("工厂装配的文本模型必须自带账本记账端口")
	}
	// 编译期接口契约断言确认工厂产物满足应用层端口。
	var _ AIConfigReader = reader
	var _ resaleapp.DailyBriefStore = repo
	var _ resaleapp.AdvancedModelsStore = repo
	var _ resaleapp.MarketDenoiseSnapshotSink = writer
	var _ resaleapp.DailyBriefTextAI = ai
}
