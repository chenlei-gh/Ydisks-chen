package adapter

import (
	"context"
	"errors"
	"testing"

	settingsapp "xianyu-go/internal/application/settings"
	"xianyu-go/internal/db"
)

// TestSettingsRepositoryDeterministicPaths 覆盖设置适配器的系统、用户、AI 和归属查询路径。
func TestSettingsRepositoryDeterministicPaths(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "settings-adapter-test-key")
	// nilRepository 验证空适配器的敏感键查询安全返回。
	var nilRepository *SettingsRepository
	if nilRepository.IsSensitiveSettingKey("smtp_password") || nilRepository.SensitiveSettingKeys() != nil {
		t.Fatal("nil settings repository should be safe")
	}
	// store、cleanup 提供真实 SQLite 设置存储。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// repository 保存绑定当前数据库的设置适配器。
	repository := NewSettingsRepository(store)
	// ctx 是本测试共用的数据库上下文。
	ctx := context.Background()
	// admin、adminErr 保存测试用户身份。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatal(adminErr)
	}
	// secretSetErr 保存测试敏感系统设置写入结果，供受控读取端口验证审计闭环。
	if secretSetErr := repository.SetSystem(ctx, "ai_api_key", "adapter-secret"); secretSetErr != nil {
		t.Fatal(secretSetErr)
	}
	// secretValue、secretReadErr 保存敏感系统设置的受控读取结果。
	secretValue, secretReadErr := repository.ReadSensitiveSystem(ctx, admin.ID, "ai_api_key", "settings.use", "adapter")
	if secretReadErr != nil || secretValue != "adapter-secret" {
		t.Fatalf("敏感设置读取异常 value=%q err=%v", secretValue, secretReadErr)
	}
	if !repository.IsSensitiveSettingKey("SMTP_PASSWORD") || len(repository.SensitiveSettingKeys()) == 0 {
		t.Fatal("sensitive key metadata missing")
	}
	// err 表示普通系统设置写入错误。
	if err := repository.SetSystem(ctx, "ui.theme", "dark"); err != nil {
		t.Fatal(err)
	}
	// value、valueErr 保存普通系统设置读取结果。
	value, valueErr := repository.GetSystem(ctx, "ui.theme")
	if valueErr != nil || value != "dark" {
		t.Fatalf("value=%q err=%v", value, valueErr)
	}
	// public、publicErr 保存公开系统设置。
	public, publicErr := repository.PublicSystem(ctx)
	if publicErr != nil || public == nil {
		t.Fatalf("public=%v err=%v", public, publicErr)
	}
	// redacted、redactedErr 保存脱敏系统设置。
	redacted, redactedErr := repository.RedactedSystem(ctx)
	if redactedErr != nil || redacted == nil {
		t.Fatalf("redacted=%v err=%v", redacted, redactedErr)
	}
	// err 表示普通设置和清除敏感设置的原子变更结果。
	if err := repository.ApplySystemChanges(ctx, map[string]string{"ui.locale": "zh-CN"}, map[string]settingsapp.SecretChange{"smtp_password": {Action: "clear"}}); err != nil {
		t.Fatal(err)
	}
	// err 表示非敏感审计记录写入错误。
	if err := repository.AddAudit(ctx, settingsapp.AuditRecord{UserID: admin.ID, Action: "read", Resource: "settings", Keys: []string{"ui.theme"}, Outcome: "accepted"}); err != nil {
		t.Fatal(err)
	}
	// err 表示用户设置写入错误。
	if err := repository.SetUser(ctx, admin.ID, "density", "compact"); err != nil {
		t.Fatal(err)
	}
	// userSettings、userSettingsErr 保存用户设置列表。
	userSettings, userSettingsErr := repository.ListUser(ctx, admin.ID)
	if userSettingsErr != nil || userSettings["density"] != "compact" {
		t.Fatalf("user settings=%v err=%v", userSettings, userSettingsErr)
	}
	// userValue、userValueErr 保存用户单项设置。
	userValue, userValueErr := repository.GetUser(ctx, admin.ID, "density")
	if userValueErr != nil || userValue != "compact" {
		t.Fatalf("user value=%q err=%v", userValue, userValueErr)
	}
	// ownerID、ownerErr 保存账号归属查询结果。
	ownerID, ownerErr := repository.CheckOwnership(ctx, admin.ID, " cid ")
	if ownerErr != nil || ownerID != admin.ID {
		t.Fatalf("owner=%d err=%v", ownerID, ownerErr)
	}
	// missingOwner、missingOwnerErr 验证不存在账号的统一错误。
	missingOwner, missingOwnerErr := repository.CheckOwnership(ctx, admin.ID, "missing")
	if missingOwner != 0 || !errors.Is(missingOwnerErr, settingsapp.ErrAccountNotFound) {
		t.Fatalf("missing owner=%d err=%v", missingOwner, missingOwnerErr)
	}
	// aiSettings、aiSettingsErr 保存用户范围内的 AI 配置摘要。
	if err := repository.UpsertAIReply(ctx, "cid", settingsapp.AIReplySettings{AIEnabled: true, MaxBargainRounds: 2, AIMode: "bargain_only", ReversePriceEnabled: true}); err != nil {
		t.Fatal(err)
	}
	// aiSettings、aiSettingsErr 保存用户范围内的 AI 配置摘要及读取错误。
	aiSettings, aiSettingsErr := repository.ListAIReply(ctx, admin.ID)
	if aiSettingsErr != nil || len(aiSettings) != 1 || aiSettings[0].CookieID != "cid" {
		t.Fatalf("ai settings=%+v err=%v", aiSettings, aiSettingsErr)
	}
	// aiSetting、aiSettingErr 保存单账号 AI 配置摘要。
	aiSetting, aiSettingErr := repository.GetAIReply(ctx, admin.ID, "cid")
	if aiSettingErr != nil || !aiSetting.AIEnabled {
		t.Fatalf("ai setting=%+v err=%v", aiSetting, aiSettingErr)
	}
	// 反向改价开关必须经列表与单项两条读取路径原样还原：HTTP 层「省略保留旧值」依赖它拿到已保存值。
	if !aiSettings[0].ReversePriceEnabled || !aiSetting.ReversePriceEnabled {
		t.Fatalf("反向改价开关未随读取还原: list=%+v single=%+v", aiSettings[0], aiSetting)
	}
	// err 保存显式关闭反向改价的写入错误。
	if err := repository.UpsertAIReply(ctx, "cid", settingsapp.AIReplySettings{AIEnabled: true, MaxBargainRounds: 2, AIMode: "bargain_only", ReversePriceEnabled: false}); err != nil {
		t.Fatal(err)
	}
	// cleared 保存显式关闭后重新读取的单账号 AI 配置摘要。
	cleared, clearedErr := repository.GetAIReply(ctx, admin.ID, "cid")
	if clearedErr != nil || cleared.ReversePriceEnabled {
		t.Fatalf("显式关闭后反向改价必须为关闭: %+v err=%v", cleared, clearedErr)
	}
	// missingAI、missingAIErr 验证用户范围内不存在 AI 配置的错误。
	missingAI, missingAIErr := repository.GetAIReply(ctx, admin.ID, "other")
	if missingAI.CookieID != "" || !errors.Is(missingAIErr, settingsapp.ErrConfigNotFound) {
		t.Fatalf("missing AI=%+v err=%v", missingAI, missingAIErr)
	}
	// hasRule、hasRuleErr 保存自动化改价规则存在性查询结果。
	hasRule, hasRuleErr := repository.HasEnabledAdjustPriceRule(ctx, "cid")
	if hasRuleErr != nil || hasRule {
		t.Fatalf("has rule=%v err=%v", hasRule, hasRuleErr)
	}
}

// TestSettingsRepositoryAIReplyModeAndPricingConflict 验证账号 AI 设置在真实 SQLite 上的需求：
// 工作模式随设置保存并能从列表与单项读取中原样取回；账号已有启用的固定改价规则时，启用 AI 议价必须以冲突拒绝且不写入；
// 未启用 AI 议价时不受固定规则影响。
func TestSettingsRepositoryAIReplyModeAndPricingConflict(t *testing.T) {
	// store、cleanup 是带管理员账号 cid 的测试存储。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// repository 是被测的设置适配器。
	repository := NewSettingsRepository(store)
	// ctx 是本测试共用的上下文。
	ctx := context.Background()
	// owner 是账号 cid 的所有者。
	owner, ownerErr := store.Users.GetByUsername(ctx, "admin")
	if ownerErr != nil {
		t.Fatal(ownerErr)
	}
	// 保存全场景模式的设置并读回。
	saved := settingsapp.AIReplySettings{AIEnabled: true, MaxDiscountPercent: 10, MaxDiscountAmount: 50, MaxBargainRounds: 3, CustomPrompts: "当天发货", AIMode: "full_service"}
	// err 保存 UpsertAIReply 调用返回的错误，随后断言它是否符合该场景的预期。
	if err := repository.UpsertAIReply(ctx, "cid", saved); err != nil {
		t.Fatal(err)
	}
	// single、singleErr 保存 GetAIReply 调用的返回值及其错误，随后断言是否符合该场景的预期。
	single, singleErr := repository.GetAIReply(ctx, owner.ID, "cid")
	if singleErr != nil || single.AIMode != "full_service" || single.CustomPrompts != "当天发货" || !single.AIEnabled {
		t.Fatalf("单项读取不一致: %+v err=%v", single, singleErr)
	}
	// list、listErr 保存 ListAIReply 调用的返回值及其错误，随后断言是否符合该场景的预期。
	list, listErr := repository.ListAIReply(ctx, owner.ID)
	if listErr != nil || len(list) != 1 || list[0].AIMode != "full_service" {
		t.Fatalf("列表读取不一致: %+v err=%v", list, listErr)
	}
	// 未配置的账号返回“未配置”，而不是零值设置。
	if _, err := repository.GetAIReply(ctx, owner.ID, "no-such-account"); !errors.Is(err, settingsapp.ErrConfigNotFound) {
		t.Fatalf("未配置账号应返回 ErrConfigNotFound，got %v", err)
	}

	// 账号存在启用的固定改价规则时，再次启用 AI 议价必须冲突，且已保存的设置不被覆盖。
	if _, err := store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: owner.ID, CookieID: "cid", ItemID: "item-adjust", Name: "固定改价", TriggerType: "price_change", Enabled: true, Priority: 1,
		Actions: []db.AutomationActionInput{{ActionType: "adjust_price", Enabled: true, SortOrder: 1}},
	}); err != nil {
		t.Fatal(err)
	}
	// err、has 保存 HasEnabledAdjustPriceRule 调用的返回值及其错误，随后断言是否符合该场景的预期。
	if has, err := repository.HasEnabledAdjustPriceRule(ctx, " cid "); err != nil || !has {
		t.Fatalf("应检测到固定改价规则（含空白账号标识）: has=%v err=%v", has, err)
	}
	// conflicting 是在已保存设置基础上改为仅砍价模式的草稿，用于触发固定改价规则冲突。
	conflicting := saved
	conflicting.AIMode = "bargain_only"
	// err 保存 UpsertAIReply 调用返回的错误，随后断言它是否符合该场景的预期。
	if err := repository.UpsertAIReply(ctx, "cid", conflicting); !errors.Is(err, settingsapp.ErrPricingModeConflict) {
		t.Fatalf("启用 AI 议价与固定改价规则应冲突，got %v", err)
	}
	// after、err 保存 GetAIReply 调用的返回值及其错误，随后断言是否符合该场景的预期。
	if after, err := repository.GetAIReply(ctx, owner.ID, "cid"); err != nil || after.AIMode != "full_service" {
		t.Fatalf("冲突失败不得覆盖已保存设置: %+v err=%v", after, err)
	}
	// 关闭 AI 议价时不受固定规则影响，可保存其他模式。
	disabled := conflicting
	disabled.AIEnabled = false
	// err 保存 UpsertAIReply 调用返回的错误，随后断言它是否符合该场景的预期。
	if err := repository.UpsertAIReply(ctx, "cid", disabled); err != nil {
		t.Fatalf("关闭 AI 议价应不受固定改价规则影响: %v", err)
	}

	// reverseOnly 是在已存在启用固定改价规则的账号上，仅开启反向改价的草稿：它不得进入互斥体系。
	reverseOnly := settingsapp.AIReplySettings{ReversePriceEnabled: true, MaxDiscountPercent: 10, MaxDiscountAmount: 50, MaxBargainRounds: 3, AIMode: "bargain_only"}
	// err 保存仅开启反向改价时 UpsertAIReply 调用返回的错误；固定规则存在且 AI 议价关闭时不得被互斥拒绝。
	if err := repository.UpsertAIReply(ctx, "cid", reverseOnly); err != nil {
		t.Fatalf("反向改价不得被固定改价规则互斥阻止: %v", err)
	}
	// reverseSaved 保存仅开启反向改价后读取的单账号配置摘要。
	reverseSaved, reverseSavedErr := repository.GetAIReply(ctx, owner.ID, "cid")
	if reverseSavedErr != nil || !reverseSaved.ReversePriceEnabled || reverseSaved.AIEnabled {
		t.Fatalf("反向改价应独立落库且不改动 AI 议价: %+v err=%v", reverseSaved, reverseSavedErr)
	}
	// reverseConflict 是在同一账号上同时开启 AI 议价与反向改价的草稿；既有互斥必须仍然生效。
	reverseConflict := reverseOnly
	reverseConflict.AIEnabled = true
	// err 保存同时开启 AI 议价时 UpsertAIReply 调用返回的错误。
	if err := repository.UpsertAIReply(ctx, "cid", reverseConflict); !errors.Is(err, settingsapp.ErrPricingModeConflict) {
		t.Fatalf("反向改价不得放宽既有 AI 议价互斥，got %v", err)
	}
	// afterReverseConflict 保存互斥拒绝后重新读取的配置，用于验证拒绝写入不改动已保存的反向改价。
	afterReverseConflict, afterReverseConflictErr := repository.GetAIReply(ctx, owner.ID, "cid")
	if afterReverseConflictErr != nil || !afterReverseConflict.ReversePriceEnabled || afterReverseConflict.AIEnabled {
		t.Fatalf("互斥拒绝不得改写已保存的反向改价: %+v err=%v", afterReverseConflict, afterReverseConflictErr)
	}
}

// TestSettingsRepositoryAIReplyRejectsUninitializedStore 验证设置适配器缺少依赖时，AI 设置相关入口都返回错误而不是 panic 或伪装成功。
func TestSettingsRepositoryAIReplyRejectsUninitializedStore(t *testing.T) {
	// repository 是没有任何存储的设置适配器。
	repository := &SettingsRepository{}
	// ctx 是本测试共用的上下文。
	ctx := context.Background()
	// err 保存 ListAIReply 调用返回的错误，随后断言它是否符合该场景的预期。
	if _, err := repository.ListAIReply(ctx, 1); err == nil {
		t.Error("ListAIReply 未初始化必须返回错误")
	}
	// err 保存 GetAIReply 调用返回的错误，随后断言它是否符合该场景的预期。
	if _, err := repository.GetAIReply(ctx, 1, "cid"); err == nil {
		t.Error("GetAIReply 未初始化必须返回错误")
	}
	// err 保存 UpsertAIReply 调用返回的错误，随后断言它是否符合该场景的预期。
	if err := repository.UpsertAIReply(ctx, "cid", settingsapp.AIReplySettings{}); err == nil {
		t.Error("UpsertAIReply 未初始化必须返回错误")
	}
	// err 保存 HasEnabledAdjustPriceRule 调用返回的错误，随后断言它是否符合该场景的预期。
	if _, err := repository.HasEnabledAdjustPriceRule(ctx, "cid"); err == nil {
		t.Error("HasEnabledAdjustPriceRule 未初始化必须返回错误")
	}
}
