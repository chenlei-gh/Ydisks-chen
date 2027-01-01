package chat

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// buyerAssistantRepo 是采购助手用例的内存仓储替身，同时提供会话查找、回复模式与人工暂停能力并记录调用参数。
type buyerAssistantRepo struct {
	// fakeRepository 提供账号归属与基础会话仓储能力。
	*fakeRepository
	// session 是精确会话查询返回的会话。
	session Session
	// findErr 是精确会话查询需要返回的错误。
	findErr error
	// cfg 是采购助手配置读取返回值。
	cfg BuyerAssistantConfig
	// getErr 是采购助手配置读取需要返回的错误。
	getErr error
	// saveErr 是采购助手配置写入需要返回的错误。
	saveErr error
	// saved 保存最近一次写入仓储的配置。
	saved BuyerAssistantConfig
	// savedUserID 保存最近一次写入配置的发起用户。
	savedUserID int64
	// savedReset 保存最近一次写入是否要求重置进度。
	savedReset bool
	// savedTTLHours 保存最近一次写入的有效期小时数。
	savedTTLHours int
	// saveCalls 记录采购助手配置写入次数。
	saveCalls int
	// pausedReasons 按调用顺序保存非人工暂停原因。
	pausedReasons []string
	// pauseResult 是非人工暂停的命中结果。
	pauseResult bool
	// pauseErr 是非人工暂停需要返回的错误。
	pauseErr error
	// resumeResult 是恢复暂停的命中结果。
	resumeResult bool
	// resumeErr 是恢复暂停需要返回的错误。
	resumeErr error
	// resumedTTLHours 保存最近一次恢复传入的有效期小时数。
	resumedTTLHours int
	// manualPauseCalls 记录人工接管暂停调用次数。
	manualPauseCalls int
	// manualPauseErr 是人工接管暂停需要返回的错误。
	manualPauseErr error
	// modeCalls 按调用顺序保存回复模式切换请求。
	modeCalls []string
	// modeErr 是回复模式切换需要返回的错误。
	modeErr error
}

// FindSession 返回预设会话；归属或会话标识不匹配时返回会话不存在。
func (r *buyerAssistantRepo) FindSession(_ context.Context, userID int64, accountID, chatID string) (Session, error) {
	if r.findErr != nil {
		return Session{}, r.findErr
	}
	if userID <= 0 || accountID != r.session.AccountID || chatID != r.session.ChatID {
		return Session{}, ErrChatSessionNotFound
	}
	return r.session, nil
}

// GetBuyerAssistant 返回预设配置或错误。
func (r *buyerAssistantRepo) GetBuyerAssistant(_ context.Context, _, _ string) (BuyerAssistantConfig, error) {
	return r.cfg, r.getErr
}

// SaveBuyerAssistantActive 记录入参并返回预设结果或错误。
func (r *buyerAssistantRepo) SaveBuyerAssistantActive(_ context.Context, userID int64, cfg BuyerAssistantConfig, resetProgress bool, ttlHours int) (BuyerAssistantConfig, error) {
	r.saveCalls++
	r.savedUserID, r.saved, r.savedReset, r.savedTTLHours = userID, cfg, resetProgress, ttlHours
	if r.saveErr != nil {
		return BuyerAssistantConfig{}, r.saveErr
	}
	return cfg, nil
}

// SetBuyerAssistantPaused 记录暂停原因并返回预设结果或错误。
func (r *buyerAssistantRepo) SetBuyerAssistantPaused(_ context.Context, _, _, reason string) (bool, error) {
	r.pausedReasons = append(r.pausedReasons, reason)
	return r.pauseResult, r.pauseErr
}

// ResumeBuyerAssistantConfig 记录恢复有效期并返回预设结果或错误。
func (r *buyerAssistantRepo) ResumeBuyerAssistantConfig(_ context.Context, _, _ string, ttlHours int) (bool, error) {
	r.resumedTTLHours = ttlHours
	return r.resumeResult, r.resumeErr
}

// PauseBuyerAssistantManual 记录人工接管暂停调用并返回预设错误。
func (r *buyerAssistantRepo) PauseBuyerAssistantManual(context.Context, string, string) error {
	r.manualPauseCalls++
	return r.manualPauseErr
}

// SetAutoReplyMode 记录回复模式切换请求并返回预设错误。
func (r *buyerAssistantRepo) SetAutoReplyMode(_ context.Context, _ int64, _, _, mode string) error {
	r.modeCalls = append(r.modeCalls, mode)
	return r.modeErr
}

// newBuyerAssistantRepo 构造归属用户 7、账号 acc-1、会话 chat-1、角色由入参指定的采购助手仓储替身。
func newBuyerAssistantRepo(role string) *buyerAssistantRepo {
	// repo 是预置归属与会话的采购助手仓储替身。
	repo := &buyerAssistantRepo{fakeRepository: &fakeRepository{owned: true}}
	repo.session = Session{AccountID: "acc-1", ChatID: "chat-1", PeerUserID: "seller-9", ItemID: "item-1", AccountRole: role}
	return repo
}

// buyerAssistantInput 返回采购助手 save 动作的合法输入。
func buyerAssistantInput(action string) BuyerAssistantSaveInput {
	return BuyerAssistantSaveInput{UserID: 7, AccountID: "acc-1", ChatID: "chat-1", Action: action, GoalPrompt: "确认成色", BudgetCents: 150000}
}

// TestBuyerAssistantGetRejectsInvalidAndForbidden 验证参数非法、非属主与会话不存在时拒绝读取采购助手配置。
func TestBuyerAssistantGetRejectsInvalidAndForbidden(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// repo 是买家角色的采购助手仓储替身。
	repo := newBuyerAssistantRepo("buyer")
	// service 是仅装配仓储的聊天应用服务。
	service := New(repo)
	// cases 列出应被拒绝的读取请求及其预期错误。
	cases := []struct {
		// name 是当前用例名称。
		name string
		// userID 是发起用户标识。
		userID int64
		// accountID 是账号标识入参。
		accountID string
		// chatID 是会话标识入参。
		chatID string
		// want 是预期返回的应用错误。
		want error
	}{{"用户非正数", 0, "acc-1", "chat-1", ErrInvalidInput}, {"账号为空", 7, "", "chat-1", ErrInvalidInput}, {"会话为空", 7, "acc-1", " ", ErrInvalidInput}}
	// c 是当前待验证的读取请求。
	for _, c := range cases {
		// _, err 保存读取结果与错误；此处只关心错误分支。
		if _, err := service.GetBuyerAssistant(ctx, c.userID, c.accountID, c.chatID); !errors.Is(err, c.want) {
			t.Fatalf("%s 应返回 %v，实际 %v", c.name, c.want, err)
		}
	}
	repo.owned = false
	// forbiddenErr 保存非属主读取采购助手配置时的错误。
	if _, forbiddenErr := service.GetBuyerAssistant(ctx, 7, "acc-1", "chat-1"); !errors.Is(forbiddenErr, ErrSessionForbidden) {
		t.Fatalf("非属主应返回 ErrSessionForbidden，实际 %v", forbiddenErr)
	}
	repo.owned = true
	repo.findErr = ErrChatSessionNotFound
	// missingErr 保存会话不存在时读取采购助手配置的错误。
	if _, missingErr := service.GetBuyerAssistant(ctx, 7, "acc-1", "chat-1"); !errors.Is(missingErr, ErrChatSessionNotFound) {
		t.Fatalf("会话不存在应返回 ErrChatSessionNotFound，实际 %v", missingErr)
	}
}

// TestBuyerAssistantGetReturnsDefaultTemplateWhenNotConfigured 验证未配置时返回默认未开启模板且 Configured 为假。
func TestBuyerAssistantGetReturnsDefaultTemplateWhenNotConfigured(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// repo 是尚未配置采购助手的仓储替身。
	repo := newBuyerAssistantRepo("buyer")
	repo.getErr = ErrBuyerAssistantNotConfigured
	// view、err 保存读取结果。
	view, err := New(repo).GetBuyerAssistant(ctx, 7, "acc-1", "chat-1")
	if err != nil {
		t.Fatalf("未配置不应报错: %v", err)
	}
	if view.Configured {
		t.Fatal("未配置时 Configured 应为 false")
	}
	// a 是默认模板，校验保守默认值。
	a := view.Assistant
	if a.Status != "paused" || a.GoalPrompt == "" || a.MaxRounds != 8 || a.MinIntervalMS != 10000 || !a.AllowInquiry || a.ConfirmedFacts == nil {
		t.Fatalf("默认模板不符合预期: %+v", a)
	}
	if a.AccountID != "acc-1" || a.ChatID != "chat-1" || a.ItemID != "item-1" || a.PeerUserID != "seller-9" {
		t.Fatalf("默认模板应绑定当前会话: %+v", a)
	}
}

// TestBuyerAssistantGetNormalizesConfiguredFacts 验证已配置时 Configured 为真且 ConfirmedFacts 为非 nil 切片。
func TestBuyerAssistantGetNormalizesConfiguredFacts(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// repo 是返回 nil 事实切片的已配置仓储替身。
	repo := newBuyerAssistantRepo("buyer")
	repo.cfg = BuyerAssistantConfig{Status: "active", ConfirmedFacts: nil}
	// view、err 保存读取结果。
	view, err := New(repo).GetBuyerAssistant(ctx, 7, "acc-1", "chat-1")
	if err != nil {
		t.Fatalf("已配置读取不应报错: %v", err)
	}
	if !view.Configured || view.Assistant.ConfirmedFacts == nil || view.Assistant.Status != "active" {
		t.Fatalf("已配置视图不符合预期: %+v", view)
	}
	// customErr 是仓储返回的未知错误，应原样透传。
	customErr := errors.New("database unavailable")
	repo.getErr = customErr
	// _, gotErr 保存仓储错误透传结果。
	if _, gotErr := New(repo).GetBuyerAssistant(ctx, 7, "acc-1", "chat-1"); !errors.Is(gotErr, customErr) {
		t.Fatalf("仓储错误应原样返回，实际 %v", gotErr)
	}
}

// TestBuyerAssistantSaveRejectsNonBuyerRole 验证 seller 或 unknown 角色会话不能开启采购助手。
func TestBuyerAssistantSaveRejectsNonBuyerRole(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// roles 列出不允许开启采购助手的会话角色。
	for _, role := range []string{"seller", "unknown", ""} {
		// repo 是当前角色的仓储替身。
		repo := newBuyerAssistantRepo(role)
		// _, err 保存 save 结果。
		if _, err := New(repo).UpdateBuyerAssistant(ctx, buyerAssistantInput(BuyerAssistantActionSave)); !errors.Is(err, ErrBuyerAssistantRoleInvalid) || repo.saveCalls != 0 {
			t.Fatalf("角色 %q 应返回 ErrBuyerAssistantRoleInvalid 且不写入，实际 err=%v saveCalls=%d", role, err, repo.saveCalls)
		}
	}
}

// TestBuyerAssistantSaveRejectsOutOfRange 验证配置范围错误逐个返回 ErrInvalidInput 且不写入仓储。
func TestBuyerAssistantSaveRejectsOutOfRange(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// cases 列出每个越界字段及取值。
	cases := []struct {
		// name 是当前用例名称。
		name string
		// mutate 按用例修改输入。
		mutate func(*BuyerAssistantSaveInput)
	}{
		{"负预算", func(in *BuyerAssistantSaveInput) { in.BudgetCents = -1 }},
		{"负轮次", func(in *BuyerAssistantSaveInput) { in.MaxRounds = -1 }},
		{"轮次超上限", func(in *BuyerAssistantSaveInput) { in.MaxRounds = 51 }},
		{"负间隔", func(in *BuyerAssistantSaveInput) { in.MinIntervalMS = -1 }},
		{"间隔超上限", func(in *BuyerAssistantSaveInput) { in.MinIntervalMS = 300001 }},
		{"负有效期", func(in *BuyerAssistantSaveInput) { in.TTLHours = -1 }},
		{"有效期超上限", func(in *BuyerAssistantSaveInput) { in.TTLHours = 721 }},
		{"目标超长", func(in *BuyerAssistantSaveInput) { in.GoalPrompt = strings.Repeat("a", 1001) }},
		{"关注点超长", func(in *BuyerAssistantSaveInput) { in.FocusPoints = strings.Repeat("b", 1001) }},
		{"中文目标超长", func(in *BuyerAssistantSaveInput) { in.GoalPrompt = strings.Repeat("验", 1001) }},
	}
	// c 是当前待验证的越界字段。
	for _, c := range cases {
		// repo 是买家角色的仓储替身。
		repo := newBuyerAssistantRepo("buyer")
		// input 是经当前用例修改后的输入。
		input := buyerAssistantInput(BuyerAssistantActionSave)
		c.mutate(&input)
		// _, err 保存 save 结果。
		if _, err := New(repo).UpdateBuyerAssistant(ctx, input); !errors.Is(err, ErrInvalidInput) || repo.saveCalls != 0 {
			t.Fatalf("%s 应返回 ErrInvalidInput 且不写入，实际 err=%v saveCalls=%d", c.name, err, repo.saveCalls)
		}
	}
	// repo 是边界值合法的仓储替身。
	repo := newBuyerAssistantRepo("buyer")
	// boundary 是 1000 个汉字目标与 1000 字符关注点的边界输入。
	boundary := buyerAssistantInput(BuyerAssistantActionSave)
	boundary.GoalPrompt, boundary.FocusPoints, boundary.MaxRounds, boundary.MinIntervalMS, boundary.TTLHours = strings.Repeat("验", 1000), strings.Repeat("c", 1000), 50, 300000, 720
	// _, err 保存边界值合法输入的 save 结果；边界值必须允许写入一次。
	if _, err := New(repo).UpdateBuyerAssistant(ctx, boundary); err != nil || repo.saveCalls != 1 {
		t.Fatalf("边界值应允许写入，实际 err=%v saveCalls=%d", err, repo.saveCalls)
	}
}

// TestBuyerAssistantSaveFillsDefaultsAndUsesSessionIdentity 验证零值字段回退默认、ResetProgress 透传且商品与对端取自会话。
func TestBuyerAssistantSaveFillsDefaultsAndUsesSessionIdentity(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// repo 是买家角色的仓储替身。
	repo := newBuyerAssistantRepo("buyer")
	// input 是零值默认与伪造商品/对端的输入。
	input := buyerAssistantInput(BuyerAssistantActionSave)
	input.GoalPrompt, input.MaxRounds, input.MinIntervalMS, input.TTLHours, input.ResetProgress = "", 0, 0, 0, true
	// view、err 保存 save 结果。
	view, err := New(repo).UpdateBuyerAssistant(ctx, input)
	if err != nil {
		t.Fatalf("save 不应报错: %v", err)
	}
	if !view.Configured || view.Assistant.ConfirmedFacts == nil {
		t.Fatalf("save 后应返回已配置视图: %+v", view)
	}
	if repo.savedUserID != 7 || !repo.savedReset || repo.savedTTLHours != 24 {
		t.Fatalf("用户/重置/有效期透传错误: userID=%d reset=%v ttl=%d", repo.savedUserID, repo.savedReset, repo.savedTTLHours)
	}
	if repo.saved.MaxRounds != 8 || repo.saved.MinIntervalMS != 10000 || repo.saved.GoalPrompt != defaultBuyerAssistantGoal {
		t.Fatalf("零值应回退默认: rounds=%d interval=%d goal=%q", repo.saved.MaxRounds, repo.saved.MinIntervalMS, repo.saved.GoalPrompt)
	}
	if repo.saved.ItemID != "item-1" || repo.saved.PeerUserID != "seller-9" || repo.saved.AccountID != "acc-1" || repo.saved.ChatID != "chat-1" {
		t.Fatalf("商品与对端应取自会话: %+v", repo.saved)
	}
	// explicit 是全部显式合法值的输入。
	explicit := buyerAssistantInput(BuyerAssistantActionSave)
	explicit.GoalPrompt, explicit.FocusPoints, explicit.MaxRounds, explicit.MinIntervalMS, explicit.TTLHours = "  自定义目标  ", "  关注点  ", 12, 30000, 48
	// _, explicitErr 保存显式合法值 save 结果。
	if _, explicitErr := New(repo).UpdateBuyerAssistant(ctx, explicit); explicitErr != nil {
		t.Fatalf("显式合法值不应报错: %v", explicitErr)
	}
	if repo.saved.MaxRounds != 12 || repo.saved.MinIntervalMS != 30000 || repo.savedTTLHours != 48 || repo.saved.GoalPrompt != "自定义目标" || repo.saved.FocusPoints != "关注点" {
		t.Fatalf("显式合法值不应被默认覆盖: %+v ttl=%d", repo.saved, repo.savedTTLHours)
	}
	if repo.saved.BudgetCents != 150000 {
		t.Fatalf("预算应透传: %d", repo.saved.BudgetCents)
	}
}

// TestBuyerAssistantSavePropagatesRepositoryError 验证仓储写入失败时原样返回错误。
func TestBuyerAssistantSavePropagatesRepositoryError(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// repo 是写入失败的仓储替身。
	repo := newBuyerAssistantRepo("buyer")
	// customErr 是仓储写入失败原因。
	customErr := errors.New("write failed")
	repo.saveErr = customErr
	// _, err 保存 save 结果。
	if _, err := New(repo).UpdateBuyerAssistant(ctx, buyerAssistantInput(BuyerAssistantActionSave)); !errors.Is(err, customErr) {
		t.Fatalf("仓储错误应原样返回，实际 %v", err)
	}
}

// TestBuyerAssistantPauseWithoutConfigSucceeds 验证未配置时暂停幂等返回视图；仓储报错时透传。
func TestBuyerAssistantPauseWithoutConfigSucceeds(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// repo 是未配置且暂停未命中的仓储替身。
	repo := newBuyerAssistantRepo("buyer")
	repo.getErr = ErrBuyerAssistantNotConfigured
	// view、err 保存暂停结果。
	view, err := New(repo).UpdateBuyerAssistant(ctx, buyerAssistantInput(BuyerAssistantActionPause))
	if err != nil || view.Configured || len(repo.pausedReasons) != 1 || repo.pausedReasons[0] != "user_pause" {
		t.Fatalf("未配置暂停应成功且记录 user_pause: err=%v reasons=%v", err, repo.pausedReasons)
	}
	// pauseErr 是仓储暂停失败原因。
	pauseErr := errors.New("pause failed")
	repo.pauseErr = pauseErr
	// _, gotErr 保存暂停错误透传结果。
	if _, gotErr := New(repo).UpdateBuyerAssistant(ctx, buyerAssistantInput(BuyerAssistantActionPause)); !errors.Is(gotErr, pauseErr) {
		t.Fatalf("暂停错误应透传，实际 %v", gotErr)
	}
}

// TestBuyerAssistantResumeBranches 验证恢复动作在未配置、命中与幂等三种状态下的行为及有效期透传。
func TestBuyerAssistantResumeBranches(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// repo 是恢复未命中且从未配置的仓储替身。
	repo := newBuyerAssistantRepo("buyer")
	repo.getErr = ErrBuyerAssistantNotConfigured
	// resumeInput 是有效期 36 小时的恢复输入。
	resumeInput := buyerAssistantInput(BuyerAssistantActionResume)
	resumeInput.TTLHours = 36
	// _, err 保存恢复结果。
	if _, err := New(repo).UpdateBuyerAssistant(ctx, resumeInput); !errors.Is(err, ErrBuyerAssistantNotConfigured) || repo.resumedTTLHours != 36 {
		t.Fatalf("从未配置恢复应返回 ErrBuyerAssistantNotConfigured，实际 err=%v ttl=%d", err, repo.resumedTTLHours)
	}

	repo.resumeResult = true
	repo.getErr = nil
	repo.cfg = BuyerAssistantConfig{Status: "active"}
	// resumedView、resumedErr 保存命中恢复的结果。
	resumedView, resumedErr := New(repo).UpdateBuyerAssistant(ctx, resumeInput)
	if resumedErr != nil || !resumedView.Configured || resumedView.Assistant.Status != "active" {
		t.Fatalf("命中恢复应成功: err=%v view=%+v", resumedErr, resumedView)
	}

	repo.resumeResult = false
	// idempotentView、idempotentErr 保存配置已存在但未命中恢复的结果。
	idempotentView, idempotentErr := New(repo).UpdateBuyerAssistant(ctx, resumeInput)
	if idempotentErr != nil || !idempotentView.Configured {
		t.Fatalf("配置存在时未命中恢复应幂等成功: err=%v view=%+v", idempotentErr, idempotentView)
	}
	// resumeErr 是仓储恢复失败原因。
	resumeErr := errors.New("resume failed")
	repo.resumeErr = resumeErr
	// _, gotErr 保存恢复错误透传结果。
	if _, gotErr := New(repo).UpdateBuyerAssistant(ctx, resumeInput); !errors.Is(gotErr, resumeErr) {
		t.Fatalf("恢复错误应透传，实际 %v", gotErr)
	}
}

// TestBuyerAssistantHandoffPausesThenSwitchesMode 验证人工接管先写 manual_takeover 暂停再切换会话模式，暂停失败时不切模式。
func TestBuyerAssistantHandoffPausesThenSwitchesMode(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// repo 是已配置的仓储替身。
	repo := newBuyerAssistantRepo("buyer")
	repo.cfg = BuyerAssistantConfig{Status: "active"}
	// view、err 保存人工接管结果。
	view, err := New(repo).UpdateBuyerAssistant(ctx, buyerAssistantInput(BuyerAssistantActionHandoff))
	if err != nil || !view.Configured {
		t.Fatalf("人工接管应成功: err=%v view=%+v", err, view)
	}
	if len(repo.pausedReasons) != 1 || repo.pausedReasons[0] != "manual_takeover" {
		t.Fatalf("应先写 manual_takeover 暂停: %v", repo.pausedReasons)
	}
	if len(repo.modeCalls) != 1 || repo.modeCalls[0] != "manual" {
		t.Fatalf("应切换会话模式为 manual: %v", repo.modeCalls)
	}
	// pauseErr 是暂停失败原因。
	pauseErr := errors.New("pause failed")
	repo.pauseErr = pauseErr
	repo.modeCalls = nil
	// _, gotErr 保存暂停失败时的人工接管结果。
	if _, gotErr := New(repo).UpdateBuyerAssistant(ctx, buyerAssistantInput(BuyerAssistantActionHandoff)); !errors.Is(gotErr, pauseErr) || len(repo.modeCalls) != 0 {
		t.Fatalf("暂停失败不应切换模式: err=%v modeCalls=%v", gotErr, repo.modeCalls)
	}
}

// TestBuyerAssistantRejectsUnknownAction 验证未知或空动作返回 ErrBuyerAssistantActionInvalid。
func TestBuyerAssistantRejectsUnknownAction(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// repo 是买家角色的仓储替身。
	repo := newBuyerAssistantRepo("buyer")
	// service 是仅装配仓储的聊天应用服务。
	service := New(repo)
	// actions 列出应被拒绝的动作。
	for _, action := range []string{"delete", "", "  "} {
		// _, err 保存未知动作的更新结果。
		if _, err := service.UpdateBuyerAssistant(ctx, buyerAssistantInput(action)); !errors.Is(err, ErrBuyerAssistantActionInvalid) {
			t.Fatalf("动作 %q 应返回 ErrBuyerAssistantActionInvalid，实际 %v", action, err)
		}
	}
	if repo.saveCalls != 0 || len(repo.pausedReasons) != 0 || len(repo.modeCalls) != 0 {
		t.Fatal("非法动作不应触发任何仓储写入")
	}
}

// buyerAssistantSendingService 构造装配仓储、外发与发送器的服务，供人工入口暂停计数测试使用。
func buyerAssistantSendingService(repo *buyerAssistantRepo, outgoing OutgoingRepository, sender Sender) *Service {
	return NewWithSendingAndDownloader(repo, outgoing, sendProvider{sender: sender}, sendUploader{result: ImageUpload{URL: "https://img.example.test/1.png"}},
		func(context.Context, string) ([]byte, string, string, error) {
			return []byte("png"), "image/png", "1.png", nil
		})
}

// newBuyerAssistantOutgoing 构造记录创建次数的外发仓储替身。
func newBuyerAssistantOutgoing() *sendRepository {
	return &sendRepository{}
}

// TestBuyerAssistantManualEntryPointsTriggerPause 验证 Web 人工发送入口均触发一次采购助手人工接管暂停。
func TestBuyerAssistantManualEntryPointsTriggerPause(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// session 是人工发送的目标会话。
	session := Session{AccountID: "acc-1", ChatID: "chat-1", PeerUserID: "seller-9", ItemID: "item-1", AccountRole: "buyer"}

	// repo、outgoing 是 SendText 用例的仓储与外发替身。
	repo, outgoing := newBuyerAssistantRepo("buyer"), newBuyerAssistantOutgoing()
	// _, err 保存人工文字发送结果。
	if _, err := buyerAssistantSendingService(repo, outgoing, &sendSender{}).SendText(ctx, OutgoingInput{Session: session, Text: "人工文字"}); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	if repo.manualPauseCalls != 1 {
		t.Fatalf("SendText 应触发 1 次人工暂停，实际 %d", repo.manualPauseCalls)
	}

	repo, outgoing = newBuyerAssistantRepo("buyer"), newBuyerAssistantOutgoing()
	// _, imgErr 保存人工图片发送结果。
	if _, imgErr := buyerAssistantSendingService(repo, outgoing, &sendSender{}).SendImage(ctx, ImageInput{Session: session, Filename: "a.png", ContentType: "image/png", Data: []byte("png")}); imgErr != nil {
		t.Fatalf("SendImage: %v", imgErr)
	}
	if repo.manualPauseCalls != 1 {
		t.Fatalf("SendImage 应触发 1 次人工暂停，实际 %d", repo.manualPauseCalls)
	}

	repo, outgoing = newBuyerAssistantRepo("buyer"), newBuyerAssistantOutgoing()
	// _, urlErr 保存 URL 图片发送结果。
	if _, urlErr := buyerAssistantSendingService(repo, outgoing, &sendSender{}).SendImageURL(ctx, ImageURLInput{Session: session, ImageURL: "https://img.example.test/1.png"}); urlErr != nil {
		t.Fatalf("SendImageURL: %v", urlErr)
	}
	if repo.manualPauseCalls != 1 {
		t.Fatalf("SendImageURL 应触发 1 次人工暂停，实际 %d", repo.manualPauseCalls)
	}

	repo, outgoing = newBuyerAssistantRepo("buyer"), newBuyerAssistantOutgoing()
	// service 是带图片库读取能力的聊天应用服务。
	service := WithLibraryImages(buyerAssistantSendingService(repo, outgoing, &sendSender{}), func(context.Context, string, int64) ([]byte, string, string, error) {
		return []byte("png"), "image/png", "lib.png", nil
	})
	// _, libErr 保存图片库图片发送结果。
	if _, libErr := service.SendLibraryImage(ctx, LibraryImageInput{Session: session, ImageID: 5}); libErr != nil {
		t.Fatalf("SendLibraryImage: %v", libErr)
	}
	if repo.manualPauseCalls != 1 {
		t.Fatalf("SendLibraryImage 应触发 1 次人工暂停，实际 %d", repo.manualPauseCalls)
	}

	repo, outgoing = newBuyerAssistantRepo("buyer"), newBuyerAssistantOutgoing()
	// _, cardErr 保存商品卡片发送结果；仓储会话与入参一致以通过精确查找。
	if _, cardErr := buyerAssistantSendingService(repo, outgoing, &sendSender{}).SendItemCard(ctx, ItemCardInput{UserID: 7, AccountID: "acc-1", ChatID: "chat-1", Item: ChatItem{ItemID: "item-1", Title: "商品", ImageURL: "https://img.example.test/1.png", Price: "100"}}); cardErr != nil {
		t.Fatalf("SendItemCard: %v", cardErr)
	}
	if repo.manualPauseCalls != 1 {
		t.Fatalf("SendItemCard 应触发 1 次人工暂停，实际 %d", repo.manualPauseCalls)
	}
}

// TestBuyerAssistantAutoReplyAndSendReplyDoNotTriggerManualPause 验证自动回复链路不触发人工暂停，切换 manual 模式触发一次。
func TestBuyerAssistantAutoReplyAndSendReplyDoNotTriggerManualPause(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// session 是自动回复的目标会话。
	session := Session{AccountID: "acc-1", ChatID: "chat-1", PeerUserID: "seller-9", ItemID: "item-1"}
	// replies 列出纯文字、URL 图片与图片加文字三种自动回复；图片库图片需与文字或 URL 同时出现才会通过归一化校验。
	replies := []ReplyInput{
		{Session: session, Text: "自动文字"},
		{Session: session, ImageURL: "https://img.example.test/1.png"},
		{Session: session, Text: "图库图片附带说明", LibraryImageID: 5},
		{Session: session, ImageURL: "https://img.example.test/2.png", Text: "图片说明"},
	}
	// reply 是当前待发送的自动回复。
	for _, reply := range replies {
		// repo、outgoing 是当前自动回复的仓储与外发替身。
		repo, outgoing := newBuyerAssistantRepo("buyer"), newBuyerAssistantOutgoing()
		// service 是带图片库读取能力的聊天应用服务。
		service := WithLibraryImages(buyerAssistantSendingService(repo, outgoing, &sendSender{}), func(context.Context, string, int64) ([]byte, string, string, error) {
			return []byte("png"), "image/png", "lib.png", nil
		})
		// _, err 保存自动回复发送结果。
		if _, err := service.SendReply(ctx, reply); err != nil {
			t.Fatalf("SendReply(%+v): %v", reply, err)
		}
		if repo.manualPauseCalls != 0 {
			t.Fatalf("SendReply 不应触发人工暂停，实际 %d", repo.manualPauseCalls)
		}
	}

	// repo 是切换回复模式用例的仓储替身。
	repo := newBuyerAssistantRepo("buyer")
	// service 是仅装配仓储的聊天应用服务。
	service := New(repo)
	// autoErr 保存切换到自动模式的结果。
	autoErr := service.SetAutoReplyMode(ctx, 7, "acc-1", "chat-1", "auto")
	if autoErr != nil || repo.manualPauseCalls != 0 {
		t.Fatalf("切换 auto 不应触发人工暂停: err=%v calls=%d", autoErr, repo.manualPauseCalls)
	}
	// manualErr 保存切换到人工模式的结果。
	manualErr := service.SetAutoReplyMode(ctx, 7, "acc-1", "chat-1", "manual")
	if manualErr != nil || repo.manualPauseCalls != 1 || len(repo.modeCalls) != 2 {
		t.Fatalf("切换 manual 应触发 1 次人工暂停: err=%v calls=%d modeCalls=%v", manualErr, repo.manualPauseCalls, repo.modeCalls)
	}

	repo = newBuyerAssistantRepo("buyer")
	repo.modeErr = ErrChatSessionNotFound
	// missingErr 保存会话不存在时切换模式的结果；切换失败时不得触发人工暂停。
	missingErr := New(repo).SetAutoReplyMode(ctx, 7, "acc-1", "chat-1", "manual")
	if !errors.Is(missingErr, ErrChatSessionNotFound) || repo.manualPauseCalls != 0 {
		t.Fatalf("会话不存在不应触发人工暂停: err=%v calls=%d", missingErr, repo.manualPauseCalls)
	}
}

// TestSendVerifiedBuyerTextVerifyFailureHasNoSideEffects 验证 verify 失败时不发送、不建消息、不暂停、不记录人工上下文。
func TestSendVerifiedBuyerTextVerifyFailureHasNoSideEffects(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// repo、outgoing、sender 是发送用例的仓储、外发与平台发送替身。
	repo, outgoing, sender := newBuyerAssistantRepo("buyer"), newBuyerAssistantOutgoing(), &sendSender{}
	// service 是采购助手发送使用的聊天应用服务。
	service := buyerAssistantSendingService(repo, outgoing, sender)
	// verifyErr 是采购助手状态复核失败原因。
	verifyErr := errors.New("assistant no longer active")
	// _, err 保存 verify 失败时的发送结果。
	_, err := service.SendVerifiedBuyerText(ctx, OutgoingInput{Session: repo.session, Text: "AI 跟进"}, func(context.Context) error { return verifyErr })
	if !errors.Is(err, verifyErr) {
		t.Fatalf("应返回 verify 错误，实际 %v", err)
	}
	if len(sender.calls) != 0 || outgoing.message.MessageKey != "" || repo.manualPauseCalls != 0 || len(outgoing.manualRecords) != 0 {
		t.Fatalf("verify 失败不应产生副作用: sender=%v outgoing=%+v pause=%d manual=%v", sender.calls, outgoing.message, repo.manualPauseCalls, outgoing.manualRecords)
	}
}

// TestSendVerifiedBuyerTextSucceedsWithoutManualPause 验证 verify 为 nil 或通过时正常发送且不触发人工暂停。
func TestSendVerifiedBuyerTextSucceedsWithoutManualPause(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// repo、outgoing、sender 是发送用例的仓储、外发与平台发送替身。
	repo, outgoing, sender := newBuyerAssistantRepo("buyer"), newBuyerAssistantOutgoing(), &sendSender{}
	// service 是采购助手发送使用的聊天应用服务。
	service := buyerAssistantSendingService(repo, outgoing, sender)
	// message、err 保存无 verify 时的发送结果。
	message, err := service.SendVerifiedBuyerText(ctx, OutgoingInput{Session: repo.session, Text: "AI 跟进"}, nil)
	if err != nil || message == nil || message.Status != "sent" {
		t.Fatalf("nil verify 应正常发送: message=%+v err=%v", message, err)
	}
	// verifiedMessage、verifiedErr 保存 verify 通过时的发送结果。
	verifiedMessage, verifiedErr := service.SendVerifiedBuyerText(ctx, OutgoingInput{Session: repo.session, Text: "AI 再次跟进"}, func(context.Context) error { return nil })
	if verifiedErr != nil || verifiedMessage == nil || verifiedMessage.Status != "sent" {
		t.Fatalf("verify 通过应正常发送: message=%+v err=%v", verifiedMessage, verifiedErr)
	}
	if len(sender.calls) != 2 || repo.manualPauseCalls != 0 || len(outgoing.manualRecords) != 0 {
		t.Fatalf("采购助手发送不应触发人工暂停或记录人工上下文: sender=%v pause=%d manual=%v", sender.calls, repo.manualPauseCalls, outgoing.manualRecords)
	}
}

// TestSendVerifiedBuyerTextHoldsSessionLockDuringVerify 验证 verify 阻塞期间同会话的 manual 模式切换被会话操作锁串行化且无死锁。
func TestSendVerifiedBuyerTextHoldsSessionLockDuringVerify(t *testing.T) {
	// ctx 控制本用例所有仓储调用。
	ctx := context.Background()
	// baseRepo 是发送用例的仓储替身，并发场景下由互斥包装保护计数。
	baseRepo := newBuyerAssistantRepo("buyer")
	// repo 是带并发保护人工暂停计数的仓储替身。
	repo := &buyerAssistantConcurrentRepo{buyerAssistantRepo: baseRepo}
	// outgoing、sender 是外发与平台发送替身。
	outgoing, sender := newBuyerAssistantOutgoing(), &sendSender{}
	// service 是采购助手发送使用的聊天应用服务。
	service := NewWithSendingAndDownloader(repo, outgoing, sendProvider{sender: sender}, sendUploader{result: ImageUpload{URL: "https://img.example.test/1.png"}}, nil)
	// verifyStarted 在 verify 回调进入时关闭，供主线程确认锁已被持有。
	verifyStarted := make(chan struct{})
	// releaseVerify 由主线程关闭以放行 verify 回调。
	releaseVerify := make(chan struct{})
	// sendDone 在采购助手发送返回时关闭。
	sendDone := make(chan error, 1)
	go func() {
		// _, err 保存采购助手发送结果。
		_, err := service.SendVerifiedBuyerText(ctx, OutgoingInput{Session: baseRepo.session, Text: "AI 跟进"}, func(context.Context) error {
			close(verifyStarted)
			<-releaseVerify
			return nil
		})
		sendDone <- err
	}()
	select {
	case <-verifyStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("verify 未开始")
	}
	// modeDone 在模式切换返回时关闭。
	modeDone := make(chan error, 1)
	go func() { modeDone <- service.SetAutoReplyMode(ctx, 7, "acc-1", "chat-1", "manual") }()
	select {
	// err 是模式切换在超时前意外完成时返回的错误；verify 阻塞期间它不应到达。
	case err := <-modeDone:
		t.Fatalf("verify 阻塞期间模式切换不应完成，实际 err=%v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(releaseVerify)
	// modeErr 保存放行后模式切换的结果。
	modeErr := <-modeDone
	// sendErr 保存放行后采购助手发送的结果。
	sendErr := <-sendDone
	if sendErr != nil || modeErr != nil {
		t.Fatalf("放行后两者都应成功: send=%v mode=%v", sendErr, modeErr)
	}
	if len(sender.calls) != 1 || repo.manualPauseCalls != 1 {
		t.Fatalf("应发送一次并因 manual 切换暂停一次: sender=%v pause=%d", sender.calls, repo.manualPauseCalls)
	}
	// modeCalls 必须在模式切换 goroutine 完成后读取，此时不存在并发写入。
	if len(baseRepo.modeCalls) != 1 || baseRepo.modeCalls[0] != "manual" {
		t.Fatalf("放行后模式切换应完成: %v", baseRepo.modeCalls)
	}
}

// buyerAssistantConcurrentRepo 为并发用例提供互斥保护的人工暂停计数仓储。
type buyerAssistantConcurrentRepo struct {
	// buyerAssistantRepo 提供采购助手仓储能力。
	*buyerAssistantRepo
	// mu 只保护 manualPauseCalls 的并发递增。
	mu sync.Mutex
}

// PauseBuyerAssistantManual 以互斥锁保护计数递增，避免并发用例下的数据竞争。
func (r *buyerAssistantConcurrentRepo) PauseBuyerAssistantManual(ctx context.Context, accountID, chatID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buyerAssistantRepo.PauseBuyerAssistantManual(ctx, accountID, chatID)
}
