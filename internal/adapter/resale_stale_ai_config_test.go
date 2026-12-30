package adapter

import (
	"context"
	"strings"
	"testing"
)

// TestResaleStaleAIConfigReaderReturnsConfiguredValues 验证配置齐全时返回管理员设置的三项连接参数，
// 并且密钥读取按「滞销参谋」用途留下不含秘密值的审计——审计资源名必须与选品解析、上架写稿区分开。
func TestResaleStaleAIConfigReaderReturnsConfiguredValues(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起滞销参谋请求的用户主键，密钥必须按该身份留审计。
	userID := seedResaleAdapterUser(t, store, "resale-stale-ai-config")
	// repository 是写入管理员设置用的设置适配器。
	repository := NewSettingsRepository(store)
	// urlErr 保存写入端点地址的失败原因；地址故意带首尾空白，验证适配器裁剪后再交给文本模型。
	if urlErr := repository.SetSystem(ctx, "ai_api_url", "  https://ai.example.test/v1  "); urlErr != nil {
		t.Fatalf("写入 AI API 地址失败: %v", urlErr)
	}
	// modelErr 保存写入重型层模型名称的失败原因。
	if modelErr := repository.SetSystem(ctx, "ai_model", "qwen-heavy"); modelErr != nil {
		t.Fatalf("写入 AI 模型名称失败: %v", modelErr)
	}
	// lightErr 保存写入轻量层模型名称的失败原因；轻量层已配置时必须优先于重型层。
	if lightErr := repository.SetSystem(ctx, "ai_light_model", "  qwen-light  "); lightErr != nil {
		t.Fatalf("写入 AI 轻量模型名称失败: %v", lightErr)
	}
	// keyErr 保存写入密钥的失败原因；密钥按敏感设置加密存储，只有受控读取能拿到明文。
	if keyErr := repository.SetSystem(ctx, "ai_api_key", testResaleAIConfigSecret); keyErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
	}
	// reader 是待测适配器；构造器返回的是应用层端口类型，可直接交给文本模型适配器。
	reader := NewResaleStaleAIConfigReader(repository)

	// baseURL、apiKey、model、readErr 保存连接配置与失败原因。
	baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
	if readErr != nil {
		t.Fatalf("AIConfig: %v", readErr)
	}
	if baseURL != "https://ai.example.test/v1" || model != "qwen-light" {
		t.Fatalf("地址必须裁剪空白且轻量层模型优先: baseURL=%q model=%q", baseURL, model)
	}
	if apiKey != testResaleAIConfigSecret {
		t.Fatalf("密钥必须按原值交给文本模型适配器构造请求头")
	}
	// records、listErr 保存该用户的敏感访问审计记录与查询错误。
	records, listErr := store.SecurityAudit.ListByUser(ctx, userID, 10)
	if listErr != nil {
		t.Fatalf("读取访问审计失败: %v", listErr)
	}
	if len(records) != 1 {
		t.Fatalf("一次受控读取必须只留一条审计，got %d", len(records))
	}
	// audit 是本次密钥读取留下的审计记录。
	audit := records[0]
	if audit.Action != "settings.use" || audit.Resource != resaleStaleAIAuditResource || len(audit.Keys) != 1 || audit.Keys[0] != "ai_api_key" {
		t.Fatalf("审计上下文必须标识滞销参谋用途: %+v", audit)
	}
	if audit.Resource == resaleAIAuditResource || audit.Resource == resaleAIDraftAuditResource {
		t.Fatalf("滞销参谋不得复用其它 AI 用例的审计资源名: %q", audit.Resource)
	}
	// rawKeys 是审计表中保存的键名原始 JSON，用来确认密钥值没有落进审计存储。
	var rawKeys string
	// scanErr 保存读取审计键名 JSON 的失败原因。
	if scanErr := store.DB.QueryRowContext(ctx, `SELECT keys_json FROM security_audit_logs WHERE id=?`, audit.ID).Scan(&rawKeys); scanErr != nil {
		t.Fatalf("读取审计键名失败: %v", scanErr)
	}
	if strings.Contains(rawKeys, testResaleAIConfigSecret) {
		t.Fatalf("审计记录不得包含密钥值")
	}
}

// TestResaleStaleAIConfigReaderFallsBackToHeavyModel 验证未配置轻量层模型时回退重型层模型名，不引入任何默认值。
func TestResaleStaleAIConfigReaderFallsBackToHeavyModel(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起请求的用户主键。
	userID := seedResaleAdapterUser(t, store, "resale-stale-ai-config-fallback")
	// repository 是写入管理员设置用的设置适配器。
	repository := NewSettingsRepository(store)
	// setErr 保存逐项写入三项连接参数的失败原因；轻量层刻意不写。
	if setErr := repository.SetSystem(ctx, "ai_api_url", "https://ai.example.test/v1"); setErr != nil {
		t.Fatalf("写入 AI API 地址失败: %v", setErr)
	}
	// heavyErr 保存写入重型层模型名称的失败原因。
	if heavyErr := repository.SetSystem(ctx, "ai_model", "qwen-heavy"); heavyErr != nil {
		t.Fatalf("写入 AI 模型名称失败: %v", heavyErr)
	}
	// secretErr 保存写入密钥的失败原因。
	if secretErr := repository.SetSystem(ctx, "ai_api_key", testResaleAIConfigSecret); secretErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", secretErr)
	}
	// reader 是待测适配器。
	reader := NewResaleStaleAIConfigReader(repository)

	// baseURL、apiKey、model、readErr 保存连接配置与失败原因。
	baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
	if readErr != nil {
		t.Fatalf("AIConfig: %v", readErr)
	}
	if baseURL != "https://ai.example.test/v1" || apiKey != testResaleAIConfigSecret || model != "qwen-heavy" {
		t.Fatalf("未配置轻量层时必须回退重型层: baseURL=%q model=%q", baseURL, model)
	}
}

// TestResaleStaleAIConfigReaderRejectsInvalidIdentity 验证非法身份在读取任何设置之前被拒绝，且不留下审计记录。
// 密钥是敏感设置，非法身份不得触发受控读取。
func TestResaleStaleAIConfigReaderRejectsInvalidIdentity(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是写入管理员设置用的设置适配器。
	repository := NewSettingsRepository(store)
	// keyErr 保存写入密钥的失败原因。
	if keyErr := repository.SetSystem(ctx, "ai_api_key", testResaleAIConfigSecret); keyErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
	}
	// reader 是待测适配器。
	reader := NewResaleStaleAIConfigReader(repository)

	// readErr 是非法身份读取配置的失败原因，必须非 nil。
	_, _, _, readErr := reader.AIConfig(ctx, 0)
	if readErr == nil {
		t.Fatalf("非法身份必须被拒绝")
	}
	// auditCount 保存审计表中的记录总数，用来确认非法身份没有留下任何秘密访问痕迹。
	var auditCount int
	// countErr 保存审计计数查询失败原因。
	if countErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_audit_logs`).Scan(&auditCount); countErr != nil {
		t.Fatalf("读取审计计数失败: %v", countErr)
	}
	if auditCount != 0 {
		t.Fatalf("非法身份不得留下审计记录，got %d", auditCount)
	}
}

// TestResaleStaleAIConfigReaderDegradesWhenUninitialized 验证未装配时入口拒绝而不是触碰数据库。
func TestResaleStaleAIConfigReaderDegradesWhenUninitialized(t *testing.T) {
	// reader 是未注入设置仓储的适配器。
	reader := NewResaleStaleAIConfigReader(nil)
	// readErr 是未装配时的读取失败原因，必须非 nil。
	_, _, _, readErr := reader.AIConfig(context.Background(), 1)
	if readErr == nil {
		t.Fatalf("未装配时必须拒绝读取")
	}
	// nilReader 是空指针适配器，调用必须返回错误而不是 panic。
	var nilReader *ResaleStaleAIConfigReader
	// nilErr 是空指针适配器的读取失败原因，必须非 nil。
	_, _, _, nilErr := nilReader.AIConfig(context.Background(), 1)
	if nilErr == nil {
		t.Fatalf("空指针适配器必须拒绝读取")
	}
}

// TestResaleStaleAIConfigReaderFromDependencies 验证 ResaleDependencies 工厂方法的判空保护与正常构造行为。
func TestResaleStaleAIConfigReaderFromDependencies(t *testing.T) {
	// nilDeps 是空指针依赖入口，调用工厂方法必须返回 nil 而非 panic。
	var nilDeps *ResaleDependencies
	// nilReader 是空指针依赖入口构造出的读取器，必须为 nil。
	if nilReader := nilDeps.NewResaleStaleAIConfigReader(); nilReader != nil {
		t.Fatalf("空指针 ResaleDependencies 必须返回 nil")
	}
	// zeroDeps 是未绑定 Store 的依赖入口，同样必须返回 nil。
	if zeroReader := (&ResaleDependencies{}).NewResaleStaleAIConfigReader(); zeroReader != nil {
		t.Fatalf("缺少 Store 的 ResaleDependencies 必须返回 nil")
	}
	// store、cleanup 是真实临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// deps 是绑定真实 Store 的转卖依赖入口。
	deps, depsErr := NewResaleDependencies(store)
	if depsErr != nil {
		t.Fatalf("NewResaleDependencies: %v", depsErr)
	}
	// reader 是工厂方法返回的读取器，必须非 nil 且实现 AIConfigReader 端口。
	reader := deps.NewResaleStaleAIConfigReader()
	if reader == nil || reader.settings == nil {
		t.Fatalf("真实 Store 下必须构造带设置仓储的读取器")
	}
	// 编译期接口契约断言确认 *ResaleStaleAIConfigReader 实现 AIConfigReader 端口。
	var _ AIConfigReader = reader
}
