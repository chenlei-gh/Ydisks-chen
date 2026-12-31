package adapter

import (
	"context"
	"testing"
)

// TestResaleBriefAIConfigReaderReturnsConfiguredValues 验证配置齐全时返回裁剪后的地址、原值密钥与轻量层模型，
// 并且密钥受控读取按「每日简报」用途留下独立审计——资源名必须与选品解析、上架写稿、滞销参谋区分开。
func TestResaleBriefAIConfigReaderReturnsConfiguredValues(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起简报点评请求的用户主键，密钥必须按该身份留审计。
	userID := seedResaleAdapterUser(t, store, "resale-brief-ai-config")
	// repository 是写入管理员设置用的设置适配器。
	repository := NewSettingsRepository(store)
	// urlErr 保存写入端点地址的失败原因；地址故意带首尾空白，验证适配器裁剪后再交给文本模型。
	if urlErr := repository.SetSystem(ctx, "ai_api_url", "  https://ai.example.test/v1  "); urlErr != nil {
		t.Fatalf("写入 AI API 地址失败: %v", urlErr)
	}
	// modelErr 保存写入重型层模型名称的失败原因。
	if modelErr := repository.SetSystem(ctx, "ai_model", "heavy-m"); modelErr != nil {
		t.Fatalf("写入 AI 模型名称失败: %v", modelErr)
	}
	// lightErr 保存写入轻量层模型名称的失败原因；轻量层已配置时必须优先于重型层。
	if lightErr := repository.SetSystem(ctx, "ai_light_model", "  light-m  "); lightErr != nil {
		t.Fatalf("写入 AI 轻量模型名称失败: %v", lightErr)
	}
	// keyErr 保存写入密钥的失败原因；密钥按敏感设置加密存储，只有受控读取能拿到明文。
	if keyErr := repository.SetSystem(ctx, "ai_api_key", testResaleAIConfigSecret); keyErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
	}
	// reader 是待测适配器；构造器返回具体指针，可直接交给 NewResaleBriefTextAI。
	reader := NewResaleBriefAIConfigReader(repository)

	// baseURL、apiKey、model、readErr 保存连接配置与失败原因。
	baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
	if readErr != nil {
		t.Fatalf("AIConfig: %v", readErr)
	}
	if baseURL != "https://ai.example.test/v1" || model != "light-m" {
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
	if audit.Action != "settings.use" || audit.Resource != resaleBriefAIAuditResource || len(audit.Keys) != 1 || audit.Keys[0] != "ai_api_key" {
		t.Fatalf("审计上下文必须标识每日简报用途: %+v", audit)
	}
	if audit.Resource != "resale_daily_brief" {
		t.Fatalf("简报审计资源名必须是 resale_daily_brief，got %q", audit.Resource)
	}
	if audit.Resource == resaleAIAuditResource || audit.Resource == resaleAIDraftAuditResource || audit.Resource == resaleStaleAIAuditResource {
		t.Fatalf("每日简报不得复用其它 AI 用例的审计资源名: %q", audit.Resource)
	}
	// key 是审计记录里保存的键名；键名只能是设置键，绝不能是密钥值本身。
	for _, key := range audit.Keys {
		if key == testResaleAIConfigSecret {
			t.Fatalf("审计记录不得包含密钥值")
		}
	}
}

// TestResaleBriefAIConfigReaderFallsBackToHeavyModel 验证未配置或只配置空白轻量层模型时回退重型层模型名，不引入任何默认值。
func TestResaleBriefAIConfigReaderFallsBackToHeavyModel(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起请求的用户主键。
	userID := seedResaleAdapterUser(t, store, "resale-brief-ai-config-fallback")
	// repository 是写入管理员设置用的设置适配器。
	repository := NewSettingsRepository(store)
	// urlErr 保存写入端点地址的失败原因。
	if urlErr := repository.SetSystem(ctx, "ai_api_url", "https://ai.example.test/v1"); urlErr != nil {
		t.Fatalf("写入 AI API 地址失败: %v", urlErr)
	}
	// heavyErr 保存写入重型层模型名称的失败原因；轻量层刻意不写。
	if heavyErr := repository.SetSystem(ctx, "ai_model", "heavy-m"); heavyErr != nil {
		t.Fatalf("写入 AI 模型名称失败: %v", heavyErr)
	}
	// secretErr 保存写入密钥的失败原因。
	if secretErr := repository.SetSystem(ctx, "ai_api_key", testResaleAIConfigSecret); secretErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", secretErr)
	}
	// reader 是待测适配器。
	reader := NewResaleBriefAIConfigReader(repository)

	// baseURL、apiKey、model、readErr 保存缺省轻量层时的连接配置与失败原因。
	baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
	if readErr != nil {
		t.Fatalf("AIConfig: %v", readErr)
	}
	if baseURL != "https://ai.example.test/v1" || apiKey != testResaleAIConfigSecret || model != "heavy-m" {
		t.Fatalf("未配置轻量层时必须回退重型层: baseURL=%q model=%q", baseURL, model)
	}
	// blankErr 保存写入空白轻量层模型名称的失败原因；空白值裁剪后为空，仍须回退重型层。
	if blankErr := repository.SetSystem(ctx, "ai_light_model", "   "); blankErr != nil {
		t.Fatalf("写入空白轻量模型失败: %v", blankErr)
	}
	// blankBase、blankKey、blankModel、blankReadErr 保存空白轻量层下的连接配置与失败原因。
	blankBase, blankKey, blankModel, blankReadErr := reader.AIConfig(ctx, userID)
	if blankReadErr != nil {
		t.Fatalf("空白轻量层 AIConfig: %v", blankReadErr)
	}
	if blankBase != "https://ai.example.test/v1" || blankKey != testResaleAIConfigSecret || blankModel != "heavy-m" {
		t.Fatalf("空白轻量层必须回退重型层: model=%q", blankModel)
	}
}

// TestResaleBriefAIConfigReaderRejectsInvalidIdentity 验证非法身份在读取任何设置之前被拒绝，且不留下审计记录。
func TestResaleBriefAIConfigReaderRejectsInvalidIdentity(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是合法用户主键，用于确认非法身份调用没有给任何用户留下审计。
	userID := seedResaleAdapterUser(t, store, "resale-brief-ai-config-identity")
	// repository 是写入管理员设置用的设置适配器。
	repository := NewSettingsRepository(store)
	// keyErr 保存写入密钥的失败原因。
	if keyErr := repository.SetSystem(ctx, "ai_api_key", testResaleAIConfigSecret); keyErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
	}
	// reader 是待测适配器。
	reader := NewResaleBriefAIConfigReader(repository)

	// zeroErr 是 userID 为 0 时的读取失败原因，必须非 nil。
	_, _, _, zeroErr := reader.AIConfig(ctx, 0)
	if zeroErr == nil {
		t.Fatalf("userID 为 0 必须被拒绝")
	}
	// negativeErr 是 userID 为负数时的读取失败原因，必须非 nil。
	_, _, _, negativeErr := reader.AIConfig(ctx, -3)
	if negativeErr == nil {
		t.Fatalf("负数 userID 必须被拒绝")
	}
	// records、listErr 保存合法用户的审计记录与查询错误；非法身份调用不得产生任何审计。
	records, listErr := store.SecurityAudit.ListByUser(ctx, userID, 10)
	if listErr != nil {
		t.Fatalf("读取访问审计失败: %v", listErr)
	}
	if len(records) != 0 {
		t.Fatalf("非法身份不得留下审计记录，got %d", len(records))
	}
}

// TestResaleBriefAIConfigReaderDegradesWhenUninitialized 验证未装配设置仓储或空指针接收者时入口拒绝而不是触碰数据库。
func TestResaleBriefAIConfigReaderDegradesWhenUninitialized(t *testing.T) {
	// reader 是未注入设置仓储的适配器。
	reader := NewResaleBriefAIConfigReader(nil)
	// readErr 是未装配时的读取失败原因，必须非 nil。
	_, _, _, readErr := reader.AIConfig(context.Background(), 1)
	if readErr == nil {
		t.Fatalf("未装配时必须拒绝读取")
	}
	// nilReader 是空指针适配器，调用必须返回错误而不是 panic。
	var nilReader *ResaleBriefAIConfigReader
	// nilErr 是空指针适配器的读取失败原因，必须非 nil。
	_, _, _, nilErr := nilReader.AIConfig(context.Background(), 1)
	if nilErr == nil {
		t.Fatalf("空指针适配器必须拒绝读取")
	}
}
