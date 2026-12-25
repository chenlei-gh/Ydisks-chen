package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

// errDraftWriterCredentialLeak 是模拟写稿端口把凭证带进错误文本的短版固定错误。
// 该错误刻意包含地址内嵌身份、Cookie 头、授权方案令牌、带键名的密钥与裸厂商密钥五种形态，
// 总长度控制在降级原因上限以内，用于验证应用层脱敏真实生效而不是依赖「适配器恰好不返回凭证」。
var errDraftWriterCredentialLeak = errors.New(
	`https://alice:s3cr3t-pass@example.test/v1 Cookie: cna=cookieSecretOne Bearer bearerTokenSecret ` +
		`api_key=keySecretValue password=pwdSecretValue sk-vendorSecretKey123`)

// leakedSecretValues 是短版凭证错误中全部必须被擦除的凭证值。
// 断言用「值不残留」而不是「字样不出现」：脱敏刻意保留键名与协议前缀，
// 让使用者仍能看出「这里原本是一个凭证」，因此断言字样会让测试恒真而失去价值。
var leakedSecretValues = []string{
	"s3cr3t-pass", "cookieSecretOne", "bearerTokenSecret", "keySecretValue", "pwdSecretValue", "vendorSecretKey123",
}

// TestCreateDraftRecordsDegradedReason 验证三种写稿形态下落库与读回的降级原因。
func TestCreateDraftRecordsDegradedReason(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()

	// t.Run 以「未配置 AI 记固定原因」为子测试名。
	t.Run("未配置AI记固定原因", func(t *testing.T) {
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, drafts, _, _, purchaseID := newDraftFixture(t, nil, nil)
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		if created.WriteDegradedReason != degradedReasonUnconfiguredAI {
			t.Fatalf("未配置 AI 必须记固定降级原因: %q", created.WriteDegradedReason)
		}
		// stored、getErr 保存从仓储读回的草稿与读取失败原因；降级原因必须真的落库而不是只在返回值里。
		stored, getErr := drafts.Get(ctx, 1, created.ID)
		if getErr != nil {
			t.Fatalf("读回草稿: %v", getErr)
		}
		if stored.WriteDegradedReason != degradedReasonUnconfiguredAI {
			t.Fatalf("降级原因必须落库: %q", stored.WriteDegradedReason)
		}
	})

	// t.Run 以「写稿失败记前缀加失败原因」为子测试名。
	t.Run("写稿失败记前缀加失败原因", func(t *testing.T) {
		// writer 是固定失败的写稿端口，失败原因不含任何凭证。
		writer := &fakeDraftWriter{err: errors.New("模型服务不可用")}
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, drafts, _, _, purchaseID := newDraftFixture(t, writer, nil)
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		if !strings.HasPrefix(created.WriteDegradedReason, degradedReasonWriteFailedPrefix) {
			t.Fatalf("写稿失败原因必须带固定前缀: %q", created.WriteDegradedReason)
		}
		if !strings.Contains(created.WriteDegradedReason, "模型服务不可用") {
			t.Fatalf("写稿失败原因必须保留可诊断的失败文本: %q", created.WriteDegradedReason)
		}
		// stored、getErr 保存从仓储读回的草稿与读取失败原因。
		stored, getErr := drafts.Get(ctx, 1, created.ID)
		if getErr != nil {
			t.Fatalf("读回草稿: %v", getErr)
		}
		if stored.WriteDegradedReason != created.WriteDegradedReason {
			t.Fatalf("降级原因必须逐字落库:\n got=%q\nwant=%q", stored.WriteDegradedReason, created.WriteDegradedReason)
		}
	})

	// t.Run 以「AI 正常写稿不记原因」为子测试名。
	t.Run("AI正常写稿不记原因", func(t *testing.T) {
		// writer 是返回固定结果的写稿端口，结果不带降级原因。
		writer := &fakeDraftWriter{result: DraftWriteResult{Title: "AI 标题", Description: "AI 描述"}}
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, _, _, _, purchaseID := newDraftFixture(t, writer, nil)
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		if created.WriteDegradedReason != "" {
			t.Fatalf("AI 正常写稿不得记降级原因: %q", created.WriteDegradedReason)
		}
	})

	// t.Run 以「调用方不能伪造降级原因」为子测试名。
	t.Run("调用方不能伪造降级原因", func(t *testing.T) {
		// writer 是返回固定结果的写稿端口，表示 AI 正常写稿。
		writer := &fakeDraftWriter{result: DraftWriteResult{Title: "AI 标题", Description: "AI 描述"}}
		// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
		service, _, _, _, purchaseID := newDraftFixture(t, writer, nil)
		// input 是伪造了降级原因的草稿输入；降级原因是服务端事实，请求不得指定。
		input := validDraftInput()
		input.WriteDegradedReason = "伪造的降级原因"
		// created、createErr 保存草稿生成结果与失败原因。
		created, createErr := service.CreateDraft(ctx, 1, purchaseID, input)
		if createErr != nil {
			t.Fatalf("CreateDraft: %v", createErr)
		}
		if created.WriteDegradedReason != "" {
			t.Fatalf("调用方伪造的降级原因必须被丢弃: %q", created.WriteDegradedReason)
		}
	})
}

// TestCreateDraftRedactsCredentialsInDegradedReason 验证写稿端口把凭证带进错误文本时应用层会擦除凭证值。
// 该测试是本包对「降级原因绝不含 API Key / Token / Cookie」的唯一真实证据：
// 用含凭证的错误作为输入，断言凭证值不残留，而不是用干净错误做恒真断言。
func TestCreateDraftRedactsCredentialsInDegradedReason(t *testing.T) {
	// writer 是把凭证带进错误文本的写稿端口，模拟端口实现方违约。
	writer := &fakeDraftWriter{err: errDraftWriterCredentialLeak}
	// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
	service, _, _, _, purchaseID := newDraftFixture(t, writer, nil)
	// created、createErr 保存草稿生成结果与失败原因。
	created, createErr := service.CreateDraft(context.Background(), 1, purchaseID, validDraftInput())
	if createErr != nil {
		t.Fatalf("CreateDraft: %v", createErr)
	}
	// secret 是当前断言必须被擦除的凭证值。
	for _, secret := range leakedSecretValues {
		if strings.Contains(created.WriteDegradedReason, secret) {
			t.Fatalf("降级原因残留凭证值 %q: %q", secret, created.WriteDegradedReason)
		}
	}
	// 地址内嵌用户名与密码一起擦除，因此用户名也不得残留。
	if strings.Contains(created.WriteDegradedReason, "alice") {
		t.Fatalf("地址内嵌身份必须整体擦除: %q", created.WriteDegradedReason)
	}
	if !strings.Contains(created.WriteDegradedReason, "***") {
		t.Fatalf("擦除必须留下可辨识的占位符: %q", created.WriteDegradedReason)
	}
	// 非凭证内容必须保留，否则脱敏会把诊断信息整段吞掉。
	if !strings.Contains(created.WriteDegradedReason, degradedReasonWriteFailedPrefix) {
		t.Fatalf("脱敏不得吞掉固定前缀: %q", created.WriteDegradedReason)
	}
}

// TestCreateDraftRedactsBeforeClippingDegradedReason 验证脱敏先于长度收敛执行。
// 若顺序颠倒，跨越裁剪边界的裸厂商密钥会被切断成不足 8 位的残段，导致脱敏规则失配而残留。
func TestCreateDraftRedactsBeforeClippingDegradedReason(t *testing.T) {
	// prefixPadding 是让裸厂商密钥正好跨越裁剪边界的填充文本，长度按「前缀加填充恰好到达边界」取值。
	prefixPadding := strings.Repeat("x", maxDraftDegradedReasonRunes-utf8.RuneCountInString(degradedReasonWriteFailedPrefix)-len(" sk-"))
	// leakErr 是裸厂商密钥跨越裁剪边界的失败原因；密钥本体足够长，跨越边界后只剩前两位。
	leakErr := errors.New(prefixPadding + " sk-" + strings.Repeat("a", 50) + " 尾部")
	// writer 是把该错误原样返回的写稿端口。
	writer := &fakeDraftWriter{err: leakErr}
	// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
	service, _, _, _, purchaseID := newDraftFixture(t, writer, nil)
	// created、createErr 保存草稿生成结果与失败原因。
	created, createErr := service.CreateDraft(context.Background(), 1, purchaseID, validDraftInput())
	if createErr != nil {
		t.Fatalf("CreateDraft: %v", createErr)
	}
	if utf8.RuneCountInString(created.WriteDegradedReason) != maxDraftDegradedReasonRunes {
		t.Fatalf("超长原因必须收敛到 %d 字符: %d", maxDraftDegradedReasonRunes, utf8.RuneCountInString(created.WriteDegradedReason))
	}
	if strings.Contains(created.WriteDegradedReason, "sk-a") {
		t.Fatalf("跨越裁剪边界的裸密钥残段必须先被脱敏: %q", created.WriteDegradedReason)
	}
}

// TestUpdateDraftKeepsDegradedReason 验证编辑草稿不会静默抹掉降级原因。
// 编辑不重新写稿，因此降级原因只能从已存在记录继承；否则一次普通编辑就会让使用者误以为文案是 AI 写的。
func TestUpdateDraftKeepsDegradedReason(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// writer 是固定失败的写稿端口，使新建草稿带上降级原因。
	writer := &fakeDraftWriter{err: errors.New("模型服务不可用")}
	// service、drafts、purchases、inspections、purchaseID 是草稿服务及其依赖与采购单主键。
	service, drafts, _, _, purchaseID := newDraftFixture(t, writer, nil)
	// created、createErr 保存草稿生成结果与失败原因。
	created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
	if createErr != nil {
		t.Fatalf("CreateDraft: %v", createErr)
	}
	// input 是普通编辑输入；即使调用方显式清空降级原因，也不得覆盖既有事实。
	input := validDraftInput()
	input.Title = "编辑后的标题"
	input.WriteDegradedReason = ""
	// updated、updateErr 保存编辑结果与失败原因。
	updated, updateErr := service.UpdateDraft(ctx, 1, created.ID, input)
	if updateErr != nil {
		t.Fatalf("UpdateDraft: %v", updateErr)
	}
	if updated.WriteDegradedReason != created.WriteDegradedReason {
		t.Fatalf("编辑不得改写降级原因:\n got=%q\nwant=%q", updated.WriteDegradedReason, created.WriteDegradedReason)
	}
	// stored、getErr 保存从仓储读回的草稿与读取失败原因。
	stored, getErr := drafts.Get(ctx, 1, created.ID)
	if getErr != nil {
		t.Fatalf("读回草稿: %v", getErr)
	}
	if stored.WriteDegradedReason != created.WriteDegradedReason {
		t.Fatalf("编辑后降级原因必须仍然落库:\n got=%q\nwant=%q", stored.WriteDegradedReason, created.WriteDegradedReason)
	}
}

// TestRedactDraftDegradedReasonKeepsNonSecretText 验证脱敏只擦凭证，不改写其余文本。
func TestRedactDraftDegradedReasonKeepsNonSecretText(t *testing.T) {
	// cases 是「原始原因、必须被擦除的片段、必须保留的片段」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// reason 是待脱敏的原始原因。
		reason string
		// mustNotContain 是脱敏后不得残留的凭证值。
		mustNotContain string
		// mustContain 是脱敏后必须保留的非凭证文本。
		mustContain string
	}{
		{name: "地址内嵌身份", reason: `https://alice:s3cr3t-pass@example.test/v1`, mustNotContain: "s3cr3t-pass", mustContain: "example.test"},
		{name: "带端口地址内嵌身份", reason: `https://alice:s3cr3t-pass@example.test:8080/v1`, mustNotContain: "s3cr3t-pass", mustContain: ":8080"},
		{name: "Cookie 头多个键值", reason: `Cookie: cna=one; _tb_token_=two`, mustNotContain: "two", mustContain: "***"},
		{name: "授权方案令牌", reason: `Authorization: Bearer abcDEF123.token`, mustNotContain: "abcDEF123", mustContain: "***"},
		{name: "带键名密钥", reason: `api_key=keySecretValue`, mustNotContain: "keySecretValue", mustContain: "api_key"},
		{name: "带前后缀的平台内部键", reason: `_tb_token_=deadbeefValue`, mustNotContain: "deadbeefValue", mustContain: "***"},
		{name: "裸厂商密钥", reason: `重试失败 sk-vendorSecretKey123`, mustNotContain: "vendorSecretKey123", mustContain: "重试失败"},
		{name: "无凭证文本保持原样", reason: `模型服务不可用`, mustNotContain: "***", mustContain: "模型服务不可用"},
	}
	// testCase 是当前遍历的脱敏用例。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// redacted 保存脱敏结果。
			redacted := redactDraftDegradedReason(testCase.reason)
			if strings.Contains(redacted, testCase.mustNotContain) {
				t.Fatalf("必须擦除 %q: %q", testCase.mustNotContain, redacted)
			}
			if !strings.Contains(redacted, testCase.mustContain) {
				t.Fatalf("必须保留 %q: %q", testCase.mustContain, redacted)
			}
		})
	}
}
