package adapter

import (
	"context"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// testResaleAIConfigSecret 是测试专用的占位密钥，不对应任何真实服务凭证；只用于确认密钥能按原值交给解析器构造请求头。
const testResaleAIConfigSecret = "resale-ai-config-secret"

// testResaleAIConfigCiphertext 是测试专用的伪造密文，用来触发「已加密但缺少数据密钥」的密钥读取失败。
const testResaleAIConfigCiphertext = "enc:v1:not-a-real-ciphertext"

// seedResaleAISettingsShape 把系统设置表重建为允许空值的形状并写入指定行。
// values 的键是设置键名；值为 nil 时写入空值，使该键的读取在扫描阶段确定性失败，非空指针写入对应文本。
func seedResaleAISettingsShape(t *testing.T, store *db.Store, values map[string]*string) {
	t.Helper()
	// ctx 是测试上下文。
	ctx := context.Background()
	// dropErr 保存删除原设置表的失败原因。
	if _, dropErr := store.DB.ExecContext(ctx, `DROP TABLE system_settings`); dropErr != nil {
		t.Fatalf("删除原系统设置表失败: %v", dropErr)
	}
	// createErr 保存重建设置表的失败原因；重建时去掉非空约束，才能写入用于触发读取失败的空值。
	if _, createErr := store.DB.ExecContext(ctx, `CREATE TABLE system_settings (key TEXT PRIMARY KEY, value TEXT, description TEXT, updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP)`); createErr != nil {
		t.Fatalf("重建系统设置表失败: %v", createErr)
	}
	// key、value 是当前待写入的设置键名及其文本；value 为 nil 表示写入空值。
	for key, value := range values {
		// insertErr 保存写入该设置行的失败原因。
		if _, insertErr := store.DB.ExecContext(ctx, `INSERT INTO system_settings (key, value) VALUES (?, ?)`, key, value); insertErr != nil {
			t.Fatalf("写入设置 %s 失败: %v", key, insertErr)
		}
	}
}

// resaleAISettingText 返回指向给定文本的指针，便于在表形状夹具中表达「有值」的设置行。
// text 是该设置行要保存的文本。
func resaleAISettingText(text string) *string {
	return &text
}

// TestResaleAIConfigReaderReturnsConfiguredValues 验证配置齐全时返回管理员设置的三项连接参数，并且密钥读取按用途留下不含秘密值的审计。
func TestResaleAIConfigReaderReturnsConfiguredValues(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起选品解析的用户主键，密钥必须按该身份留审计。
	userID := seedResaleAdapterUser(t, store, "resale-ai-config")
	// repository 是写入管理员设置用的设置适配器。
	repository := NewSettingsRepository(store)
	// urlErr 保存写入端点地址的失败原因；地址故意带首尾空白，验证适配器裁剪后再交给解析器。
	if urlErr := repository.SetSystem(ctx, "ai_api_url", "  https://ai.example.test/v1  "); urlErr != nil {
		t.Fatalf("写入 AI API 地址失败: %v", urlErr)
	}
	// modelErr 保存写入模型名称的失败原因；模型名同样带首尾空白。
	if modelErr := repository.SetSystem(ctx, "ai_model", "  qwen-test  "); modelErr != nil {
		t.Fatalf("写入 AI 模型名称失败: %v", modelErr)
	}
	// keyErr 保存写入密钥的失败原因；密钥按敏感设置加密存储，只有受控读取能拿到明文。
	if keyErr := repository.SetSystem(ctx, "ai_api_key", testResaleAIConfigSecret); keyErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
	}
	// reader 是待测适配器。
	reader := NewResaleAIConfigReader(repository)

	// baseURL、apiKey、model、readErr 保存连接配置与失败原因。
	baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
	if readErr != nil {
		t.Fatalf("AIConfig: %v", readErr)
	}
	if baseURL != "https://ai.example.test/v1" || model != "qwen-test" {
		t.Fatalf("地址与模型名必须裁剪首尾空白: baseURL=%q model=%q", baseURL, model)
	}
	if apiKey != testResaleAIConfigSecret {
		t.Fatalf("密钥必须按原值交给解析器构造请求头")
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
	if audit.Action != "settings.use" || audit.Resource != "resale_candidate_parse" || len(audit.Keys) != 1 || audit.Keys[0] != "ai_api_key" {
		t.Fatalf("审计上下文必须标识选品解析用途: %+v", audit)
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

// TestResaleAIConfigReaderReturnsEmptyForUnconfigured 验证未配置时三项参数都返回空串，由解析器据此提示使用者；密钥读取仍要留审计。
func TestResaleAIConfigReaderReturnsEmptyForUnconfigured(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起选品解析的用户主键。
	userID := seedResaleAdapterUser(t, store, "resale-ai-unconfigured")
	// deleteErr 保存清除默认 AI 设置行的失败原因；清空后三项配置都必须表现为「未配置」。
	if _, deleteErr := store.DB.ExecContext(ctx, `DELETE FROM system_settings WHERE key IN ('ai_api_url','ai_model','ai_api_key')`); deleteErr != nil {
		t.Fatalf("清除默认 AI 设置失败: %v", deleteErr)
	}
	// reader 是待测适配器。
	reader := NewResaleAIConfigReader(NewSettingsRepository(store))

	// baseURL、apiKey、model、readErr 保存连接配置与失败原因。
	baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
	if readErr != nil {
		t.Fatalf("未配置不应报错，由解析器给出提示: %v", readErr)
	}
	if baseURL != "" || apiKey != "" || model != "" {
		t.Fatalf("未配置时三项参数都必须为空串: baseURL=%q apiKey=%q model=%q", baseURL, apiKey, model)
	}
	// records、listErr 保存该用户的敏感访问审计记录与查询错误。
	records, listErr := store.SecurityAudit.ListByUser(ctx, userID, 10)
	if listErr != nil {
		t.Fatalf("读取访问审计失败: %v", listErr)
	}
	if len(records) != 1 || records[0].Resource != "resale_candidate_parse" {
		t.Fatalf("读取密钥无论是否配置都必须留用途审计: %+v", records)
	}
}

// TestResaleAIConfigReaderRejectsInvalidUser 验证无效用户身份一律拒绝，既不回退其他用户配置也不留审计。
func TestResaleAIConfigReaderRejectsInvalidUser(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// reader 是待测适配器。
	reader := NewResaleAIConfigReader(NewSettingsRepository(store))
	// userIDs 是必须被拒绝的非法用户身份，覆盖零值与负数。
	userIDs := []int64{0, -1}

	// userID 是当前待验证的非法用户身份。
	for _, userID := range userIDs {
		// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
		baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
		if readErr == nil {
			t.Fatalf("非法用户身份必须拒绝: userID=%d got baseURL=%q model=%q keyPresent=%t", userID, baseURL, model, apiKey != "")
		}
		if baseURL != "" || apiKey != "" || model != "" {
			t.Fatalf("拒绝时不得返回任何配置: userID=%d", userID)
		}
	}
	// auditCount 保存审计表中的记录总数，用来确认非法身份没有留下任何秘密访问痕迹。
	var auditCount int
	// countErr 保存统计审计记录数的失败原因。
	if countErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_audit_logs`).Scan(&auditCount); countErr != nil {
		t.Fatalf("统计审计记录失败: %v", countErr)
	}
	if auditCount != 0 {
		t.Fatalf("非法身份不得留下审计记录，got %d", auditCount)
	}
}

// TestResaleAIConfigReaderRejectsUninitialized 验证空指针、缺失设置仓储与未装配数据库都拒绝，不触碰数据库。
func TestResaleAIConfigReaderRejectsUninitialized(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// nilReader 是未构造的适配器，方法必须在空指针上安全拒绝。
	var nilReader *ResaleAIConfigReader
	// cases 是「名称、适配器实例」组合，覆盖四种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// reader 是待测适配器实例。
		reader *ResaleAIConfigReader
	}{
		{name: "空指针适配器", reader: nilReader},
		{name: "缺少设置仓储", reader: NewResaleAIConfigReader(nil)},
		{name: "缺少数据库入口", reader: NewResaleAIConfigReader(NewSettingsRepository(nil))},
		{name: "数据库入口未装配", reader: NewResaleAIConfigReader(NewSettingsRepository(&db.Store{}))},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
			baseURL, apiKey, model, readErr := testCase.reader.AIConfig(ctx, 1)
			if readErr == nil {
				t.Fatalf("未装配必须拒绝，got baseURL=%q model=%q keyPresent=%t", baseURL, model, apiKey != "")
			}
			if baseURL != "" || apiKey != "" || model != "" {
				t.Fatalf("拒绝时不得返回任何配置")
			}
		})
	}
}

// TestResaleAIConfigReaderPropagatesAddressFailure 验证端点地址读取失败时立即返回错误，且不读取密钥、不留审计。
func TestResaleAIConfigReaderPropagatesAddressFailure(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起选品解析的用户主键。
	userID := seedResaleAdapterUser(t, store, "resale-ai-address-failure")
	// 把地址行写成空值，使第一次普通设置读取在扫描阶段确定性失败；模型行保持可读。
	seedResaleAISettingsShape(t, store, map[string]*string{
		"ai_api_url": nil,
		"ai_model":   resaleAISettingText("qwen-test"),
	})
	// reader 是待测适配器。
	reader := NewResaleAIConfigReader(NewSettingsRepository(store))

	// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
	baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
	if readErr == nil || !strings.Contains(readErr.Error(), "读取 AI API 地址失败") {
		t.Fatalf("地址读取失败必须明确返回，got err=%v", readErr)
	}
	if baseURL != "" || apiKey != "" || model != "" {
		t.Fatalf("失败时不得返回任何配置")
	}
	// auditCount 保存审计表中的记录总数；地址读取失败时不得触碰密钥，也就不该留下秘密访问痕迹。
	var auditCount int
	// countErr 保存统计审计记录数的失败原因。
	if countErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_audit_logs`).Scan(&auditCount); countErr != nil {
		t.Fatalf("统计审计记录失败: %v", countErr)
	}
	if auditCount != 0 {
		t.Fatalf("地址读取失败时不得读取密钥，got 审计 %d 条", auditCount)
	}
}

// TestResaleAIConfigReaderPropagatesModelFailure 验证模型名称读取失败时立即返回错误，且不读取密钥、不留审计。
func TestResaleAIConfigReaderPropagatesModelFailure(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起选品解析的用户主键。
	userID := seedResaleAdapterUser(t, store, "resale-ai-model-failure")
	// 地址行保持可读，模型行写成空值，使第二次普通设置读取在扫描阶段确定性失败。
	seedResaleAISettingsShape(t, store, map[string]*string{
		"ai_api_url": resaleAISettingText("https://ai.example.test/v1"),
		"ai_model":   nil,
	})
	// reader 是待测适配器。
	reader := NewResaleAIConfigReader(NewSettingsRepository(store))

	// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
	baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
	if readErr == nil || !strings.Contains(readErr.Error(), "读取 AI 模型名称失败") {
		t.Fatalf("模型名称读取失败必须明确返回，got err=%v", readErr)
	}
	if baseURL != "" || apiKey != "" || model != "" {
		t.Fatalf("失败时不得返回任何配置")
	}
	// auditCount 保存审计表中的记录总数；模型读取失败时不得触碰密钥。
	var auditCount int
	// countErr 保存统计审计记录数的失败原因。
	if countErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_audit_logs`).Scan(&auditCount); countErr != nil {
		t.Fatalf("统计审计记录失败: %v", countErr)
	}
	if auditCount != 0 {
		t.Fatalf("模型读取失败时不得读取密钥，got 审计 %d 条", auditCount)
	}
}

// TestResaleAIConfigReaderPropagatesSecretFailureWithoutLeaking 验证密钥读取失败时错误已包装但不含任何密文片段，且失败前审计已经写入。
func TestResaleAIConfigReaderPropagatesSecretFailureWithoutLeaking(t *testing.T) {
	// 清空数据密钥，使伪造密文在解密阶段确定性失败。
	t.Setenv("XIANYU_DATA_KEY", "")
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起选品解析的用户主键。
	userID := seedResaleAdapterUser(t, store, "resale-ai-secret-failure")
	// ciphertextErr 保存把密钥行改成伪造密文的失败原因。
	if _, ciphertextErr := store.DB.ExecContext(ctx, `UPDATE system_settings SET value=? WHERE key='ai_api_key'`, testResaleAIConfigCiphertext); ciphertextErr != nil {
		t.Fatalf("写入伪造密文失败: %v", ciphertextErr)
	}
	// reader 是待测适配器。
	reader := NewResaleAIConfigReader(NewSettingsRepository(store))

	// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
	baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
	if readErr == nil || !strings.Contains(readErr.Error(), "读取 AI API 密钥失败") {
		t.Fatalf("密钥读取失败必须明确返回，got err=%v", readErr)
	}
	if strings.Contains(readErr.Error(), testResaleAIConfigCiphertext) || strings.Contains(readErr.Error(), "enc:v1:") {
		t.Fatalf("错误信息不得包含密钥密文: %v", readErr)
	}
	if baseURL != "" || apiKey != "" || model != "" {
		t.Fatalf("失败时不得返回任何配置")
	}
	// records、listErr 保存该用户的敏感访问审计记录与查询错误；读取失败前审计必须已经落盘。
	records, listErr := store.SecurityAudit.ListByUser(ctx, userID, 10)
	if listErr != nil {
		t.Fatalf("读取访问审计失败: %v", listErr)
	}
	if len(records) != 1 || records[0].Resource != "resale_candidate_parse" {
		t.Fatalf("密钥读取失败前必须已经留下用途审计: %+v", records)
	}
}

// TestResaleAIConfigReaderRejectsMissingAudit 验证审计存储不可用时拒绝读取密钥，避免出现未留痕的秘密访问。
func TestResaleAIConfigReaderRejectsMissingAudit(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起选品解析的用户主键。
	userID := seedResaleAdapterUser(t, store, "resale-ai-audit-missing")
	// keyErr 保存写入密钥的失败原因；密钥存在才能证明拒绝原因来自审计缺失而不是未配置。
	if keyErr := NewSettingsRepository(store).SetSystem(ctx, "ai_api_key", testResaleAIConfigSecret); keyErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
	}
	// 把审计存储换成没有数据库连接的实例，模拟审计写入失败。
	store.SecurityAudit = &db.SecurityAuditLogs{}
	// reader 是待测适配器。
	reader := NewResaleAIConfigReader(NewSettingsRepository(store))

	// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
	baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
	if readErr == nil || !strings.Contains(readErr.Error(), "读取 AI API 密钥失败") {
		t.Fatalf("审计不可用时必须拒绝读取密钥，got err=%v", readErr)
	}
	if baseURL != "" || apiKey != "" || model != "" {
		t.Fatalf("拒绝时不得返回任何配置")
	}
	if strings.Contains(readErr.Error(), testResaleAIConfigSecret) {
		t.Fatalf("错误信息不得包含密钥值: %v", readErr)
	}
}
