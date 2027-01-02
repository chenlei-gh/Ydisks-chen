package settings

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// sourcing1688RepoFake 是 1688 配置测试专用的内存仓储替身，准确模拟脱敏状态投影与三态原子更新。
type sourcing1688RepoFake struct {
	// settingsRepositoryFake 复用非 1688 方法的默认实现。
	*settingsRepositoryFake
	// values 模拟非敏感系统设置表。
	values map[string]string
	// secrets 模拟已加密保存的敏感凭据明文。
	secrets map[string]string
	// secretCalls 记录每次 ApplySystemChanges 收到的敏感变更命令。
	secretCalls []map[string]SecretChange
	// valueCalls 记录每次 ApplySystemChanges 收到的普通设置变更。
	valueCalls []map[string]string
	// audits 保存全部非敏感审计记录。
	audits []AuditRecord
	// auditErr 模拟审计存储不可用。
	auditErr error
}

// newSourcing1688RepoFake 创建空的内存仓储替身。
func newSourcing1688RepoFake() *sourcing1688RepoFake {
	return &sourcing1688RepoFake{
		settingsRepositoryFake: &settingsRepositoryFake{},
		values:                 map[string]string{},
		secrets:                map[string]string{},
	}
}

// IsSensitiveSettingKey 判断键名是否属于 1688 敏感设置键。
func (r *sourcing1688RepoFake) IsSensitiveSettingKey(key string) bool {
	return key == Alibaba1688AppKeySetting || key == Alibaba1688AppSecretSetting || key == Alibaba1688AccessTokenSetting || key == Alibaba1688RefreshTokenSetting
}

// SensitiveSettingKeys 返回测试仓储识别的敏感键列表。
func (r *sourcing1688RepoFake) SensitiveSettingKeys() []string {
	return sourcing1688SensitiveKeys()
}

// PublicSystem 返回公开非敏感设置快照。
func (r *sourcing1688RepoFake) PublicSystem(context.Context) (map[string]string, error) {
	return map[string]string{}, nil
}

// RedactedSystem 按当前内存状态生成脱敏配置快照，绝不返回敏感明文。
func (r *sourcing1688RepoFake) RedactedSystem(context.Context) (map[string]string, error) {
	// out 保存脱敏输出副本。
	out := map[string]string{}
	// k 为当前普通设置键名，v 为其对应设置值。
	for k, v := range r.values {
		out[k] = v
	}
	// key 为当前检查配置状态的敏感设置键名。
	for _, key := range sourcing1688SensitiveKeys() {
		if r.secrets[key] != "" {
			out[key+"_configured"] = "true"
		}
	}
	return out, nil
}

// GetSystem 读取单项非敏感设置。
func (r *sourcing1688RepoFake) GetSystem(_ context.Context, key string) (string, error) {
	return r.values[key], nil
}

// ReadSensitiveSystem 模拟 fail-closed 审计读取敏感凭据。
func (r *sourcing1688RepoFake) ReadSensitiveSystem(_ context.Context, userID int64, key, action, resource string) (string, error) {
	if r.auditErr != nil {
		return "", r.auditErr
	}
	r.audits = append(r.audits, AuditRecord{UserID: userID, Action: action, Resource: resource, Keys: []string{key}})
	return r.secrets[key], nil
}

// ApplySystemChanges 模拟原子写入普通值与敏感凭据三态命令。
func (r *sourcing1688RepoFake) ApplySystemChanges(_ context.Context, values map[string]string, secrets map[string]SecretChange) error {
	// valCopy 保存本次普通设置写入快照供断言使用。
	valCopy := map[string]string{}
	// k 为普通设置键名，v 为写入的设置值。
	for k, v := range values {
		r.values[k] = v
		valCopy[k] = v
	}
	// secCopy 保存本次敏感设置三态变更快照供断言使用。
	secCopy := map[string]SecretChange{}
	// k 为敏感设置键名，change 为对应的三态变更命令。
	for k, change := range secrets {
		secCopy[k] = change
		switch change.Action {
		case "replace":
			r.secrets[k] = change.Value
		case "clear":
			delete(r.secrets, k)
		}
	}
	r.valueCalls = append(r.valueCalls, valCopy)
	r.secretCalls = append(r.secretCalls, secCopy)
	return nil
}

// SetSystem 写入单项非敏感设置。
func (r *sourcing1688RepoFake) SetSystem(_ context.Context, key, value string) error {
	r.values[key] = value
	return nil
}

// AddAudit 记录非敏感审计事件。
func (r *sourcing1688RepoFake) AddAudit(_ context.Context, record AuditRecord) error {
	if r.auditErr != nil {
		return r.auditErr
	}
	r.audits = append(r.audits, record)
	return nil
}

// sourcing1688TesterFake 是应用层单元测试使用的内存 1688 探测桩。
type sourcing1688TesterFake struct {
	// snapshot 是测试预设的成功商品快照。
	snapshot Sourcing1688ProductSnapshot
	// err 是测试预设的上游失败错误。
	err error
	// calls 记录调用次数。
	calls int
	// lastCreds 记录最后一次收到的凭据，供断言覆盖与回退语义。
	lastCreds Sourcing1688Credentials
	// lastProductID 记录最后一次探测的商品 ID。
	lastProductID string
}

// TestProductDetail 记录调用参数并返回预设快照或错误。
func (f *sourcing1688TesterFake) TestProductDetail(_ context.Context, creds Sourcing1688Credentials, productID string) (Sourcing1688ProductSnapshot, error) {
	f.calls++
	f.lastCreds = creds
	f.lastProductID = productID
	if f.err != nil {
		return Sourcing1688ProductSnapshot{}, f.err
	}
	return f.snapshot, nil
}

// TestSourcing1688ServiceGetStatusAndAudit 验证 GetStatus 先写审计、绝不返回明文秘密并遵守 fail-closed。
func TestSourcing1688ServiceGetStatusAndAudit(t *testing.T) {
	// repo 预置完整凭据和历史成功状态。
	repo := newSourcing1688RepoFake()
	repo.secrets[Alibaba1688AppKeySetting] = "secret-k"
	repo.secrets[Alibaba1688AppSecretSetting] = "secret-s"
	repo.secrets[Alibaba1688AccessTokenSetting] = "secret-t"
	repo.values[Alibaba1688GatewayURLSetting] = "https://gw.example.test"
	repo.values[Alibaba1688LastTestStatusSetting] = "ok"
	repo.values[Alibaba1688LastTestMessageSetting] = "只读查询成功"
	repo.values[Alibaba1688LastTestedAtSetting] = "2027-01-02T00:00:00Z"

	// svc 是被测应用服务。
	svc := NewSourcing1688Service(repo, &sourcing1688TesterFake{})
	// status、err 保存读取结果与错误。
	status, err := svc.GetStatus(context.Background(), 42)
	if err != nil {
		t.Fatalf("GetStatus 返回意外错误: %v", err)
	}
	if !status.Configured || !status.AppKeyConfigured || !status.AppSecretConfigured || !status.AccessTokenConfigured {
		t.Fatalf("期望三项凭据均标记已配置，实际: %+v", status)
	}
	if status.GatewayURL != "https://gw.example.test" || status.LastTestStatus != "ok" {
		t.Fatalf("脱敏状态字段不匹配: %+v", status)
	}
	if len(repo.audits) != 1 || repo.audits[0].Action != "settings.read" || repo.audits[0].Resource != "sourcing_1688" {
		t.Fatalf("期望写入 settings.read 审计记录，实际: %+v", repo.audits)
	}

	// auditErr 场景下必须拒绝返回状态。
	repo.auditErr = errors.New("audit down")
	// err 保存审计失败场景下 GetStatus 返回的拒绝错误。
	if _, err := svc.GetStatus(context.Background(), 42); err == nil {
		t.Fatal("审计失败时 GetStatus 必须返回错误（fail-closed）")
	}
}

// TestSourcing1688ServiceSaveAndTestAfterSave 验证保存三态更新、测试后落库状态及清空重置逻辑。
func TestSourcing1688ServiceSaveAndTestAfterSave(t *testing.T) {
	// fixedTime 是确定性测试时钟。
	fixedTime := time.Date(2027, 1, 2, 10, 20, 30, 0, time.UTC)
	// repo 模拟底层存储。
	repo := newSourcing1688RepoFake()
	// tester 模拟上游只读查询成功。
	tester := &sourcing1688TesterFake{
		snapshot: Sourcing1688ProductSnapshot{
			ProductID:  "1234567890",
			Title:      "测试样品",
			PriceCents: 1990,
			SKUCount:   3,
			MOQ:        2,
			FetchedAt:  fixedTime,
		},
	}
	// svc 是被测服务并固定时钟。
	svc := NewSourcing1688Service(repo, tester)
	svc.now = func() time.Time { return fixedTime }

	// result、err 保存「保存并测试」结果。
	result, err := svc.Save(context.Background(), 7, Sourcing1688UpdateInput{
		AppKey:        "demo-key",
		AppSecret:     "demo-secret",
		AccessToken:   "demo-token",
		GatewayURL:    "https://gw.open.1688.com/",
		TestProductID: "1234567890",
		TestAfterSave: true,
	})
	if err != nil {
		t.Fatalf("Save 返回意外错误: %v", err)
	}
	if len(repo.secretCalls) < 1 || repo.secretCalls[0][Alibaba1688AppKeySetting].Action != "replace" {
		t.Fatalf("期望首次写入包含三项 replace，实际: %+v", repo.secretCalls)
	}
	if repo.values[Alibaba1688GatewayURLSetting] != "https://gw.open.1688.com" {
		t.Fatalf("期望规范化网关地址去除尾斜杠，实际: %q", repo.values[Alibaba1688GatewayURLSetting])
	}
	if result.TestResult == nil || !result.TestResult.Success || result.TestResult.PriceCents != 1990 {
		t.Fatalf("期望即时测试成功并返回商品摘要，实际: %+v", result.TestResult)
	}
	if result.Status.LastTestStatus != "ok" || !result.Status.Configured {
		t.Fatalf("期望返回状态已配置且最近测试为 ok，实际: %+v", result.Status)
	}
	if repo.values[Alibaba1688LastTestStatusSetting] != "ok" || repo.values[Alibaba1688LastTestedAtSetting] != "2027-01-02T10:20:30Z" {
		t.Fatalf("期望落库最近测试成功状态，实际: %+v", repo.values)
	}

	// 验证 clear=true 原子清空全部凭据和测试摘要。
	cleared, err := svc.Save(context.Background(), 7, Sourcing1688UpdateInput{Clear: true})
	if err != nil {
		t.Fatalf("clearAll 返回意外错误: %v", err)
	}
	// lastSecrets 为清空调用传入的敏感变更集合。
	lastSecrets := repo.secretCalls[len(repo.secretCalls)-1]
	if lastSecrets[Alibaba1688AppKeySetting].Action != "clear" || lastSecrets[Alibaba1688AccessTokenSetting].Action != "clear" {
		t.Fatalf("期望清空三项敏感凭据，实际: %+v", lastSecrets)
	}
	if cleared.Status.Configured || repo.values[Alibaba1688LastTestStatusSetting] != "" || repo.values[Alibaba1688GatewayURLSetting] != "" {
		t.Fatalf("期望清空网关和测试摘要，实际 status=%+v values=%+v", cleared.Status, repo.values)
	}
}

// TestSourcing1688ServiceValidationAndFailureMapping 验证入参校验、上游脱敏错误映射及无明文泄漏。
func TestSourcing1688ServiceValidationAndFailureMapping(t *testing.T) {
	// repo 是内存设置桩。
	repo := newSourcing1688RepoFake()
	// tester 模拟上游返回结构化鉴权错误。
	tester := &sourcing1688TesterFake{
		err: &Sourcing1688TestError{
			Kind:        "token_invalid",
			Code:        "gw.invalid_token",
			Message:     "授权令牌无效或已过期",
			ShouldAbort: true,
		},
	}
	// svc 是被测服务。
	svc := NewSourcing1688Service(repo, tester)

	// 空更新必须拒绝。
	if _, err := svc.Save(context.Background(), 1, Sourcing1688UpdateInput{}); !errors.Is(err, ErrInvalidSourcing1688Config) {
		t.Fatalf("期望空保存返回 ErrInvalidSourcing1688Config，实际: %v", err)
	}
	// 非 https/http 网关必须拒绝。
	if _, err := svc.Save(context.Background(), 1, Sourcing1688UpdateInput{GatewayURL: "ftp://bad.example"}); !errors.Is(err, ErrInvalidSourcing1688Config) {
		t.Fatalf("期望非法网关返回 ErrInvalidSourcing1688Config，实际: %v", err)
	}
	// 非纯数字商品 ID 必须拒绝。
	if _, err := svc.TestConnection(context.Background(), 1, Sourcing1688TestInput{ProductID: "abc123"}); !errors.Is(err, ErrInvalidSourcing1688Config) {
		t.Fatalf("期望非纯数字商品 ID 返回 ErrInvalidSourcing1688Config，实际: %v", err)
	}

	// 使用请求临时凭据触发上游失败，验证错误分类与落库状态。
	res, err := svc.TestConnection(context.Background(), 1, Sourcing1688TestInput{
		ProductID:   "99887766",
		AppKey:      "temp-key",
		AppSecret:   "temp-secret",
		AccessToken: "temp-token",
	})
	if err != nil {
		t.Fatalf("上游业务失败应通过结果 DTO 返回，不应直接返回 error: %v", err)
	}
	if res.Success || res.ErrorKind != "token_invalid" || res.ErrorCode != "gw.invalid_token" || !res.ShouldAbort {
		t.Fatalf("失败映射字段不符合预期: %+v", res)
	}
	if strings.Contains(res.ErrorMessage, "temp-secret") || strings.Contains(res.ErrorMessage, "temp-token") {
		t.Fatalf("错误说明不应泄露临时凭据: %q", res.ErrorMessage)
	}
	if repo.values[Alibaba1688LastTestStatusSetting] != "failed" || repo.values[Alibaba1688LastTestErrorKindSetting] != "token_invalid" {
		t.Fatalf("期望落库最近失败分类，实际: %+v", repo.values)
	}
}
