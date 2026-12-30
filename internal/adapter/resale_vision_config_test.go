package adapter

import (
	"context"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// seedResaleVisionConfiguredSettings 写入视觉类用途齐全的系统设置：地址与模型名带首尾空白，密钥按敏感设置加密存储。
// 同测试内只能调用一次成功路径夹具，且不能再与 seedResaleAISettingsShape 混用于同一张表。
func seedResaleVisionConfiguredSettings(t *testing.T, store *db.Store, visionModel, lightModel string) {
	t.Helper()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是写入管理员设置用的设置适配器。
	repository := NewSettingsRepository(store)
	// urlErr 保存写入端点地址的失败原因；地址故意带首尾空白，验证适配器裁剪后再交给解析器。
	if urlErr := repository.SetSystem(ctx, "ai_api_url", "  https://vision.example.test/v1  "); urlErr != nil {
		t.Fatalf("写入 AI API 地址失败: %v", urlErr)
	}
	// visionErr 保存写入视觉模型名称的失败原因；模型名同样带首尾空白。
	if visionErr := repository.SetSystem(ctx, "ai_vision_model", "  "+visionModel+"  "); visionErr != nil {
		t.Fatalf("写入 AI 视觉模型名称失败: %v", visionErr)
	}
	// modelErr 保存写入文本模型名称的失败原因；用于证明视觉链路不会回退到文本模型。
	if modelErr := repository.SetSystem(ctx, "ai_model", "  text-model  "); modelErr != nil {
		t.Fatalf("写入 AI 模型名称失败: %v", modelErr)
	}
	// lightErr 保存写入轻量模型名称的失败原因；同样用于证明视觉链路不会回退。
	if lightErr := repository.SetSystem(ctx, "ai_light_model", "  "+lightModel+"  "); lightErr != nil {
		t.Fatalf("写入 AI 轻量模型名称失败: %v", lightErr)
	}
	// keyErr 保存写入密钥的失败原因；密钥按敏感设置加密存储，只有受控读取能拿到明文。
	if keyErr := repository.SetSystem(ctx, "ai_api_key", testResaleAIConfigSecret); keyErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
	}
}

// assertResaleVisionSingleAudit 断言该用户恰好留下一条指定资源名的密钥访问审计，且审计里不含密钥值。
// store 是测试数据库；userID 是发起调用的使用者；resource 是期望的审计资源名。
func assertResaleVisionSingleAudit(t *testing.T, store *db.Store, userID int64, resource string) {
	t.Helper()
	// ctx 是测试上下文。
	ctx := context.Background()
	// records、listErr 保存该用户的敏感访问审计记录与查询错误。
	records, listErr := store.SecurityAudit.ListByUser(ctx, userID, 10)
	if listErr != nil {
		t.Fatalf("读取访问审计失败: %v", listErr)
	}
	if len(records) != 1 {
		t.Fatalf("一次受控读取必须只留一条审计，got %d: %+v", len(records), records)
	}
	// audit 是本次密钥读取留下的审计记录。
	audit := records[0]
	if audit.Action != "settings.use" || audit.Resource != resource || len(audit.Keys) != 1 || audit.Keys[0] != "ai_api_key" {
		t.Fatalf("审计上下文必须标识用途 %s: %+v", resource, audit)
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

// assertResaleVisionNoAudit 断言审计表中没有任何记录，用于确认读取失败发生在读密钥之前。
// store 是测试数据库。
func assertResaleVisionNoAudit(t *testing.T, store *db.Store) {
	t.Helper()
	// auditCount 保存审计表中的记录总数。
	var auditCount int
	// countErr 保存统计审计记录数的失败原因。
	if countErr := store.DB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM security_audit_logs`).Scan(&auditCount); countErr != nil {
		t.Fatalf("统计审计记录失败: %v", countErr)
	}
	if auditCount != 0 {
		t.Fatalf("该失败路径不得读取密钥，got 审计 %d 条", auditCount)
	}
}

// TestResaleVisionConfigReadersReturnConfiguredValues 验证视觉链路与面单 OCR 配置读取器只取 ai_vision_model 并按各自用途留审计。
func TestResaleVisionConfigReadersReturnConfiguredValues(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起调用的用户主键，密钥必须按该身份留审计。
	userID := seedResaleAdapterUser(t, store, "resale-vision-config")
	seedResaleVisionConfiguredSettings(t, store, "vision-model", "light-model")
	// cases 是「名称、读取器、期望审计资源」组合，覆盖视觉链路与面单 OCR 两种用途。
	cases := []struct {
		// name 是子测试名称。
		name string
		// reader 是待测配置读取器。
		reader AIConfigReader
		// resource 是期望写入的审计资源名。
		resource string
	}{
		{name: "视觉链路", reader: NewResaleAIVisionConfigReader(NewSettingsRepository(store)), resource: "resale_vision"},
		{name: "面单 OCR", reader: NewResaleAIOcrConfigReader(NewSettingsRepository(store)), resource: "resale_ocr"},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// baseURL、apiKey、model、readErr 保存连接配置与失败原因。
			baseURL, apiKey, model, readErr := testCase.reader.AIConfig(ctx, userID)
			if readErr != nil {
				t.Fatalf("AIConfig: %v", readErr)
			}
			if baseURL != "https://vision.example.test/v1" || model != "vision-model" {
				t.Fatalf("地址与视觉模型名必须裁剪首尾空白且只取 ai_vision_model: baseURL=%q model=%q", baseURL, model)
			}
			if apiKey != testResaleAIConfigSecret {
				t.Fatalf("密钥必须按原值交给解析器构造请求头")
			}
		})
	}
	// 两次读取分别留下各自用途的审计；列表按主键倒序返回，因此按最新在前校验。
	// records、listErr 保存该用户的敏感访问审计记录与查询错误。
	records, listErr := store.SecurityAudit.ListByUser(ctx, userID, 10)
	if listErr != nil {
		t.Fatalf("读取访问审计失败: %v", listErr)
	}
	if len(records) != 2 {
		t.Fatalf("两次受控读取必须各留一条审计，got %d", len(records))
	}
	if records[0].Resource != "resale_ocr" || records[1].Resource != "resale_vision" {
		t.Fatalf("审计资源名必须区分用途: %+v", records)
	}
}

// TestResaleVisionConfigReadersRejectMissingVisionModel 验证未配置 ai_vision_model 时明确报错、不回退文本模型且零审计。
func TestResaleVisionConfigReadersRejectMissingVisionModel(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起调用的用户主键。
	userID := seedResaleAdapterUser(t, store, "resale-vision-no-model")
	// repository 是写入管理员设置用的设置适配器。
	repository := NewSettingsRepository(store)
	// urlErr 保存写入端点地址的失败原因。
	if urlErr := repository.SetSystem(ctx, "ai_api_url", "https://vision.example.test/v1"); urlErr != nil {
		t.Fatalf("写入 AI API 地址失败: %v", urlErr)
	}
	// visionErr 保存写入空白视觉模型名的失败原因；空白等价于未配置。
	if visionErr := repository.SetSystem(ctx, "ai_vision_model", "   "); visionErr != nil {
		t.Fatalf("写入空白视觉模型名失败: %v", visionErr)
	}
	// modelErr 保存写入文本模型名的失败原因；即使文本模型已配置也不得回退。
	if modelErr := repository.SetSystem(ctx, "ai_model", "text-model"); modelErr != nil {
		t.Fatalf("写入 AI 模型名称失败: %v", modelErr)
	}
	// lightErr 保存写入轻量模型名的失败原因；同样不得回退。
	if lightErr := repository.SetSystem(ctx, "ai_light_model", "light-model"); lightErr != nil {
		t.Fatalf("写入 AI 轻量模型名称失败: %v", lightErr)
	}
	// readers 是两种视觉类用途的配置读取器。
	readers := []AIConfigReader{
		NewResaleAIVisionConfigReader(repository),
		NewResaleAIOcrConfigReader(repository),
	}
	// reader 是当前待测配置读取器。
	for _, reader := range readers {
		// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
		baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
		if readErr == nil || !strings.Contains(readErr.Error(), "未配置 AI 视觉模型（ai_vision_model），不回退到文本模型") {
			t.Fatalf("视觉模型未配置必须明确报错，got err=%v", readErr)
		}
		if baseURL != "" || apiKey != "" || model != "" {
			t.Fatalf("失败时不得返回任何配置")
		}
	}
	assertResaleVisionNoAudit(t, store)
}

// TestResaleVisionConfigReadersPropagateScanFailures 验证地址、视觉模型与轻量模型读取失败时在读取密钥前停止且零审计。
func TestResaleVisionConfigReadersPropagateScanFailures(t *testing.T) {
	// cases 是「名称、表形状、期望错误片段、是否使用视觉读取器」组合，覆盖三种扫描失败点。
	cases := []struct {
		// name 是子测试名称。
		name string
		// values 是重建后的表形状与预置行。
		values map[string]*string
		// wantMessage 是期望错误文本必须包含的片段。
		wantMessage string
		// useVision 表示使用视觉链路读取器而非去噪读取器。
		useVision bool
	}{
		{
			name:        "视觉地址读取失败",
			values:      map[string]*string{"ai_api_url": nil, "ai_vision_model": resaleAISettingText("vision-model")},
			wantMessage: "读取 AI API 地址失败",
			useVision:   true,
		},
		{
			name:        "视觉模型读取失败",
			values:      map[string]*string{"ai_api_url": resaleAISettingText("https://vision.example.test/v1"), "ai_vision_model": nil},
			wantMessage: "读取 AI 视觉模型名称失败",
			useVision:   true,
		},
		{
			name:        "去噪地址读取失败",
			values:      map[string]*string{"ai_api_url": nil, "ai_model": resaleAISettingText("text-model"), "ai_light_model": resaleAISettingText("light-model")},
			wantMessage: "读取 AI API 地址失败",
			useVision:   false,
		},
		{
			name:        "去噪模型读取失败",
			values:      map[string]*string{"ai_api_url": resaleAISettingText("https://vision.example.test/v1"), "ai_model": nil, "ai_light_model": resaleAISettingText("light-model")},
			wantMessage: "读取 AI 模型名称失败",
			useVision:   false,
		},
		{
			name:        "去噪轻量模型读取失败",
			values:      map[string]*string{"ai_api_url": resaleAISettingText("https://vision.example.test/v1"), "ai_model": resaleAISettingText("text-model"), "ai_light_model": nil},
			wantMessage: "读取 AI 轻量模型名称失败",
			useVision:   false,
		},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// store、cleanup 是子测试独占的测试数据库及其关闭函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// userID 是发起调用的用户主键。
			userID := seedResaleAdapterUser(t, store, "resale-vision-scan")
			seedResaleAISettingsShape(t, store, testCase.values)
			// reader 是当前用例对应的配置读取器。
			var reader AIConfigReader
			if testCase.useVision {
				reader = NewResaleAIVisionConfigReader(NewSettingsRepository(store))
			} else {
				reader = NewResaleAIDenoiseConfigReader(NewSettingsRepository(store))
			}
			// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
			baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
			if readErr == nil || !strings.Contains(readErr.Error(), testCase.wantMessage) {
				t.Fatalf("期望错误包含 %q，got err=%v", testCase.wantMessage, readErr)
			}
			if baseURL != "" || apiKey != "" || model != "" {
				t.Fatalf("失败时不得返回任何配置")
			}
			assertResaleVisionNoAudit(t, store)
		})
	}
}

// TestResaleVisionConfigReadersRejectInvalidUser 验证无效用户身份一律拒绝且不留审计。
func TestResaleVisionConfigReadersRejectInvalidUser(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// readers 是三种用途的配置读取器。
	readers := []AIConfigReader{
		NewResaleAIVisionConfigReader(NewSettingsRepository(store)),
		NewResaleAIOcrConfigReader(NewSettingsRepository(store)),
		NewResaleAIDenoiseConfigReader(NewSettingsRepository(store)),
	}
	// userIDs 是必须被拒绝的非法用户身份，覆盖零值与负数。
	userIDs := []int64{0, -1}
	// reader 是当前待测配置读取器。
	for _, reader := range readers {
		// userID 是当前待验证的非法用户身份。
		for _, userID := range userIDs {
			// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
			baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
			if readErr == nil || !strings.Contains(readErr.Error(), "读取 AI 配置需要有效的用户身份") {
				t.Fatalf("非法用户身份必须拒绝: userID=%d got err=%v", userID, readErr)
			}
			if baseURL != "" || apiKey != "" || model != "" {
				t.Fatalf("拒绝时不得返回任何配置: userID=%d", userID)
			}
		}
	}
	assertResaleVisionNoAudit(t, store)
}

// TestResaleVisionConfigReadersRejectUninitialized 验证空指针、缺少设置仓储与未装配数据库的拒绝行为。
func TestResaleVisionConfigReadersRejectUninitialized(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// nilVision 是未构造的视觉配置读取器，方法必须在空指针上安全拒绝。
	var nilVision *ResaleAIVisionConfigReader
	// nilOcr 是未构造的面单 OCR 配置读取器，方法必须在空指针上安全拒绝。
	var nilOcr *ResaleAIOcrConfigReader
	// nilDenoise 是未构造的行情去噪配置读取器，方法必须在空指针上安全拒绝。
	var nilDenoise *ResaleAIDenoiseConfigReader
	// cases 是「名称、读取器、期望错误片段」组合，覆盖三类读取器的未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// reader 是待测配置读取器。
		reader AIConfigReader
		// wantMessage 是期望错误文本必须包含的片段。
		wantMessage string
	}{
		{name: "视觉空指针", reader: nilVision, wantMessage: "视觉链路 AI 配置读取适配器未初始化"},
		{name: "视觉缺少设置仓储", reader: NewResaleAIVisionConfigReader(nil), wantMessage: "视觉链路 AI 配置读取适配器未初始化"},
		{name: "视觉缺少数据库入口", reader: NewResaleAIVisionConfigReader(NewSettingsRepository(nil)), wantMessage: "读取 AI API 地址失败"},
		{name: "视觉数据库入口未装配", reader: NewResaleAIVisionConfigReader(NewSettingsRepository(&db.Store{})), wantMessage: "读取 AI API 地址失败"},
		{name: "OCR 空指针", reader: nilOcr, wantMessage: "面单 OCR AI 配置读取适配器未初始化"},
		{name: "OCR 缺少设置仓储", reader: NewResaleAIOcrConfigReader(nil), wantMessage: "面单 OCR AI 配置读取适配器未初始化"},
		{name: "OCR 缺少数据库入口", reader: NewResaleAIOcrConfigReader(NewSettingsRepository(nil)), wantMessage: "读取 AI API 地址失败"},
		{name: "OCR 数据库入口未装配", reader: NewResaleAIOcrConfigReader(NewSettingsRepository(&db.Store{})), wantMessage: "读取 AI API 地址失败"},
		{name: "去噪空指针", reader: nilDenoise, wantMessage: "行情去噪 AI 配置读取适配器未初始化"},
		{name: "去噪缺少设置仓储", reader: NewResaleAIDenoiseConfigReader(nil), wantMessage: "行情去噪 AI 配置读取适配器未初始化"},
		{name: "去噪缺少数据库入口", reader: NewResaleAIDenoiseConfigReader(NewSettingsRepository(nil)), wantMessage: "读取 AI API 地址失败"},
		{name: "去噪数据库入口未装配", reader: NewResaleAIDenoiseConfigReader(NewSettingsRepository(&db.Store{})), wantMessage: "读取 AI API 地址失败"},
	}
	// testCase 是当前遍历的未装配用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
			baseURL, apiKey, model, readErr := testCase.reader.AIConfig(ctx, 1)
			if readErr == nil || !strings.Contains(readErr.Error(), testCase.wantMessage) {
				t.Fatalf("期望错误包含 %q，got err=%v", testCase.wantMessage, readErr)
			}
			if baseURL != "" || apiKey != "" || model != "" {
				t.Fatalf("拒绝时不得返回任何配置")
			}
		})
	}
}

// TestResaleVisionConfigReadersPropagateSecretFailure 验证密钥读取失败时错误不含密文且失败前已写用途审计。
func TestResaleVisionConfigReadersPropagateSecretFailure(t *testing.T) {
	// cases 是「名称、审计资源、是否视觉读取器」组合，覆盖视觉链路与去噪两条密钥读取路径。
	cases := []struct {
		// name 是子测试名称。
		name string
		// resource 是期望写入的审计资源名。
		resource string
		// useVision 表示使用视觉链路读取器而非去噪读取器。
		useVision bool
	}{
		{name: "视觉链路密钥失败", resource: "resale_vision", useVision: true},
		{name: "面单 OCR 密钥失败", resource: "resale_ocr", useVision: true},
		{name: "行情去噪密钥失败", resource: "resale_market_denoise", useVision: false},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// 清空数据密钥，使伪造密文在解密阶段确定性失败。
			t.Setenv("XIANYU_DATA_KEY", "")
			// store、cleanup 是子测试独占的测试数据库及其关闭函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// userID 是发起调用的用户主键。
			userID := seedResaleAdapterUser(t, store, "resale-vision-secret")
			// repository 是写入管理员设置用的设置适配器。
			repository := NewSettingsRepository(store)
			// urlErr 保存写入端点地址的失败原因。
			if urlErr := repository.SetSystem(ctx, "ai_api_url", "https://vision.example.test/v1"); urlErr != nil {
				t.Fatalf("写入 AI API 地址失败: %v", urlErr)
			}
			// visionErr 保存写入视觉模型名的失败原因；必须先配置才能走到读密钥步骤。
			if visionErr := repository.SetSystem(ctx, "ai_vision_model", "vision-model"); visionErr != nil {
				t.Fatalf("写入 AI 视觉模型名称失败: %v", visionErr)
			}
			// ciphertextErr 保存把密钥行改成伪造密文的失败原因。
			if _, ciphertextErr := store.DB.ExecContext(ctx, `UPDATE system_settings SET value=? WHERE key='ai_api_key'`, testResaleAIConfigCiphertext); ciphertextErr != nil {
				t.Fatalf("写入伪造密文失败: %v", ciphertextErr)
			}
			// reader 是当前用例对应的配置读取器。
			var reader AIConfigReader
			if testCase.useVision {
				if testCase.resource == "resale_ocr" {
					reader = NewResaleAIOcrConfigReader(repository)
				} else {
					reader = NewResaleAIVisionConfigReader(repository)
				}
			} else {
				reader = NewResaleAIDenoiseConfigReader(repository)
			}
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
			assertResaleVisionSingleAudit(t, store, userID, testCase.resource)
		})
	}
}

// TestResaleVisionConfigReadersRejectMissingAudit 验证审计存储不可用时拒绝读取密钥且错误不含密钥。
func TestResaleVisionConfigReadersRejectMissingAudit(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起调用的用户主键。
	userID := seedResaleAdapterUser(t, store, "resale-vision-audit")
	// repository 是写入管理员设置用的设置适配器。
	repository := NewSettingsRepository(store)
	// urlErr 保存写入端点地址的失败原因。
	if urlErr := repository.SetSystem(ctx, "ai_api_url", "https://vision.example.test/v1"); urlErr != nil {
		t.Fatalf("写入 AI API 地址失败: %v", urlErr)
	}
	// visionErr 保存写入视觉模型名的失败原因；先配置齐全才能证明拒绝来自审计缺失。
	if visionErr := repository.SetSystem(ctx, "ai_vision_model", "vision-model"); visionErr != nil {
		t.Fatalf("写入 AI 视觉模型名称失败: %v", visionErr)
	}
	// keyErr 保存写入密钥的失败原因。
	if keyErr := repository.SetSystem(ctx, "ai_api_key", testResaleAIConfigSecret); keyErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
	}
	// 把审计存储换成没有数据库连接的实例，模拟审计写入失败。
	store.SecurityAudit = &db.SecurityAuditLogs{}
	// readers 是三种用途的配置读取器。
	readers := []AIConfigReader{
		NewResaleAIVisionConfigReader(repository),
		NewResaleAIOcrConfigReader(repository),
		NewResaleAIDenoiseConfigReader(repository),
	}
	// reader 是当前待测配置读取器。
	for _, reader := range readers {
		// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
		baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
		if readErr == nil || !strings.Contains(readErr.Error(), "读取 AI API 密钥失败") {
			t.Fatalf("审计不可用时必须拒绝读取密钥，got err=%v", readErr)
		}
		if strings.Contains(readErr.Error(), testResaleAIConfigSecret) {
			t.Fatalf("错误信息不得包含密钥值: %v", readErr)
		}
		if baseURL != "" || apiKey != "" || model != "" {
			t.Fatalf("拒绝时不得返回任何配置")
		}
	}
}

// TestResaleDenoiseConfigReaderModelFallback 验证去噪模型名优先取 ai_light_model，轻量层读空时回退 ai_model。
func TestResaleDenoiseConfigReaderModelFallback(t *testing.T) {
	// cases 是「名称、轻量模型值、期望生效模型」组合，覆盖轻量覆盖与回退重型两种路径。
	cases := []struct {
		// name 是子测试名称。
		name string
		// lightModel 是要写入 ai_light_model 的模型名。
		lightModel string
		// wantModel 是期望返回的生效模型名。
		wantModel string
	}{
		{name: "轻量层覆盖重型层", lightModel: "light-model", wantModel: "light-model"},
		{name: "轻量层空白回退重型层", lightModel: "   ", wantModel: "text-model"},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// store、cleanup 是子测试独占的测试数据库及其关闭函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// userID 是发起调用的用户主键。
			userID := seedResaleAdapterUser(t, store, "resale-denoise-fallback")
			seedResaleVisionConfiguredSettings(t, store, "vision-model", testCase.lightModel)
			// reader 是待测去噪配置读取器。
			reader := NewResaleAIDenoiseConfigReader(NewSettingsRepository(store))

			// baseURL、apiKey、model、readErr 保存连接配置与失败原因。
			baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
			if readErr != nil {
				t.Fatalf("AIConfig: %v", readErr)
			}
			if baseURL != "https://vision.example.test/v1" || model != testCase.wantModel || apiKey != testResaleAIConfigSecret {
				t.Fatalf("去噪模型选择不符: baseURL=%q model=%q keyMatched=%t", baseURL, model, apiKey == testResaleAIConfigSecret)
			}
			assertResaleVisionSingleAudit(t, store, userID, "resale_market_denoise")
		})
	}
}

// TestResaleDenoiseConfigReaderEmptyModelsStillReadsSecret 验证两处模型都为空时仍读取密钥并留审计，返回空模型与 nil 错误。
func TestResaleDenoiseConfigReaderEmptyModelsStillReadsSecret(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起调用的用户主键。
	userID := seedResaleAdapterUser(t, store, "resale-denoise-empty-model")
	// repository 是写入管理员设置用的设置适配器。
	repository := NewSettingsRepository(store)
	// deleteErr 保存清除默认模型设置的失败原因；迁移默认写入了 ai_model=qwen-plus，必须先清空才能验证两处模型都为空。
	if _, deleteErr := store.DB.ExecContext(ctx, `DELETE FROM system_settings WHERE key IN ('ai_model','ai_light_model')`); deleteErr != nil {
		t.Fatalf("清除默认模型设置失败: %v", deleteErr)
	}
	// urlErr 保存写入端点地址的失败原因；地址带首尾空白，验证返回值被裁剪。
	if urlErr := repository.SetSystem(ctx, "ai_api_url", "  https://denoise.example.test/v1  "); urlErr != nil {
		t.Fatalf("写入 AI API 地址失败: %v", urlErr)
	}
	// keyErr 保存写入密钥的失败原因；密钥存在才能证明读取确实发生。
	if keyErr := repository.SetSystem(ctx, "ai_api_key", testResaleAIConfigSecret); keyErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
	}
	// reader 是待测去噪配置读取器。
	reader := NewResaleAIDenoiseConfigReader(repository)

	// baseURL、apiKey、model、readErr 保存连接配置与失败原因。
	baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
	if readErr != nil {
		t.Fatalf("两处模型为空不应报错，由去噪适配器决定降级: %v", readErr)
	}
	if baseURL != "https://denoise.example.test/v1" || model != "" {
		t.Fatalf("两处模型为空时必须返回空模型并裁剪地址: baseURL=%q model=%q", baseURL, model)
	}
	if apiKey != testResaleAIConfigSecret {
		t.Fatalf("即使模型为空也必须完成密钥受控读取")
	}
	assertResaleVisionSingleAudit(t, store, userID, "resale_market_denoise")
}
