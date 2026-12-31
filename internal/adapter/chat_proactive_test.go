package adapter

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// fakeMTOPNoDetail 实现 mtop.Client 但刻意不实现 ItemDetailReader。
type fakeMTOPNoDetail struct {
	mtop.Client
}

// fakeMTOPWithDetail 实现 mtop.Client 与 mtop.ItemDetailReader 用于测试适配器接线。
type fakeMTOPWithDetail struct {
	mtop.Client
	result *mtop.ItemDetailResult
	err    error
	calls  int
}

// FetchItemDetail 记录调用并返回预设结果或错误。
func (f *fakeMTOPWithDetail) FetchItemDetail(context.Context, string, string) (*mtop.ItemDetailResult, error) {
	f.calls++
	return f.result, f.err
}

// TestChatItemSellerReaderSuccessAndRiskMapping 验证成功提取卖家 ID、写回 Cookie、风控映射及能力缺失不读凭证。
func TestChatItemSellerReaderSuccessAndRiskMapping(t *testing.T) {
	// ctx 是本次测试上下文。
	ctx := context.Background()
	// database、dialect、openErr 是打开并迁移后的临时 SQLite 连接与方言。
	database, dialect, openErr := db.Open(ctx, filepath.Join(t.TempDir(), "adapter_proactive.db"))
	if openErr != nil {
		t.Fatalf("打开测试数据库失败: %v", openErr)
	}
	defer database.Close()
	// store 是绑定临时 SQLite 数据库的仓储入口。
	store := db.NewStore(database, dialect)
	// userErr 先创建账号所属用户，满足 cookies.user_id 外键约束。
	if _, userErr := store.DB.ExecContext(ctx, `INSERT INTO users (id, username, email, password_hash) VALUES (?, ?, ?, ?)`, int64(1), "adapter-proactive-owner", "adapter-proactive@example.invalid", "hash"); userErr != nil {
		t.Fatalf("插入测试用户失败: %v", userErr)
	}
	// execErr 保存插入测试账号时的数据库错误。
	if _, execErr := store.DB.ExecContext(ctx, `INSERT INTO cookies (id, user_id, value) VALUES (?, ?, ?)`, "acc-1", int64(1), "old_cookie=1"); execErr != nil {
		t.Fatalf("插入测试账号失败: %v", execErr)
	}

	// unsupportedReader 验证未实现 ItemDetailReader 的客户端会立即报错。
	unsupportedReader := NewChatItemSellerReader(store, func() mtop.Client { return fakeMTOPNoDetail{} })
	// err 保存不支持详情能力时的预期错误。
	if _, err := unsupportedReader.FetchSellerID(ctx, "acc-1", "item-1"); err == nil {
		t.Fatalf("期望不支持 ItemDetailReader 时返回错误")
	}

	// okClient 模拟成功返回卖家 ID 与新 Cookie。
	okClient := &fakeMTOPWithDetail{
		result: &mtop.ItemDetailResult{ItemID: "item-1", SellerID: "seller-42", UpdatedCookies: "old_cookie=2"},
	}
	// reader 是被测卖家 ID 读取适配器。
	reader := NewChatItemSellerReader(store, func() mtop.Client { return okClient })
	// sellerID、err 是首次读取返回值。
	sellerID, err := reader.FetchSellerID(ctx, "acc-1", "item-1")
	if err != nil || sellerID != "seller-42" || okClient.calls != 1 {
		t.Fatalf("期望成功读取卖家 ID: sellerID=%q err=%v calls=%d", sellerID, err, okClient.calls)
	}
	// latest、loadErr 复核更新后的 Cookie 已持久化。
	latest, loadErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, "acc-1")
	if loadErr != nil || latest.Value != "old_cookie=2" {
		t.Fatalf("期望 Cookie 已乐观写回: value=%q err=%v", latest.Value, loadErr)
	}

	// riskClient 模拟风控验证错误。
	riskClient := &fakeMTOPWithDetail{
		err: &mtop.RiskVerificationError{API: "mtop.taobao.idle.pc.detail", Ret: []string{"RGV587_ERROR::SM::风控拦截"}},
	}
	// riskReader 验证风控错误被映射为 chatapp.ErrProactiveRiskBlocked 且不泄露 Cookie。
	riskReader := NewChatItemSellerReader(store, func() mtop.Client { return riskClient })
	// riskErr 保存风控验证拦截经适配器映射后的错误。
	if _, riskErr := riskReader.FetchSellerID(ctx, "acc-1", "item-2"); !errors.Is(riskErr, chatapp.ErrProactiveRiskBlocked) || strings.Contains(riskErr.Error(), "old_cookie") {
		t.Fatalf("期望风控映射且无凭证泄露: err=%v", riskErr)
	}
}
