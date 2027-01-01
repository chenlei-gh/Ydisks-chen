package chat

import (
	"context"
	"errors"
	"log/slog"
	"strings"
)

// 采购助手动作与默认参数常量；配置值仅在拥有者本人请求与本地安全阀中使用。
const (
	// BuyerAssistantActionSave 表示显式开启或更新采购目标并进入 active 状态。
	BuyerAssistantActionSave = "save"
	// BuyerAssistantActionPause 表示用户主动暂停自动跟进。
	BuyerAssistantActionPause = "pause"
	// BuyerAssistantActionResume 表示用户从暂停状态恢复自动跟进。
	BuyerAssistantActionResume = "resume"
	// BuyerAssistantActionHandoff 表示立即人工接管并关闭会话自动回复模式。
	BuyerAssistantActionHandoff = "handoff"
	// defaultBuyerAssistantGoal 是用户未填写目标时采用的保守采购目标文案。
	defaultBuyerAssistantGoal = "了解商品真实情况、成色与到手价格，确认是否符合购买预期"
	// defaultBuyerAssistantMaxRounds 是默认最大自动文字轮次。
	defaultBuyerAssistantMaxRounds = 8
	// defaultBuyerAssistantMinIntervalMS 是默认两次 AI 回复之间的最小间隔毫秒数。
	defaultBuyerAssistantMinIntervalMS = 10000
	// defaultBuyerAssistantTTLHours 是默认跟进有效期小时数。
	defaultBuyerAssistantTTLHours = 24
)

// ErrBuyerAssistantNotConfigured 表示目标会话尚未创建过采购助手配置。
var ErrBuyerAssistantNotConfigured = errors.New("采购助手尚未配置")

// ErrBuyerAssistantRoleInvalid 表示当前会话角色不是买家侧会话，禁止开启采购助手。
var ErrBuyerAssistantRoleInvalid = errors.New("仅买家角色的会话允许开启采购助手")

// ErrBuyerAssistantActionInvalid 表示请求了不支持的采购助手操作类型。
var ErrBuyerAssistantActionInvalid = errors.New("不支持的采购助手操作")

// BuyerAssistantConfig 是采购助手对应用层与拥有者视图暴露的配置及跟进状态。
// BudgetCents 只允许出现在通过账号归属校验的本人响应中，绝不进入模型 Prompt、日志或通知。
type BuyerAssistantConfig struct {
	// AccountID 是执行采购跟进的闲鱼账号标识。
	AccountID string
	// ChatID 是目标会话标识。
	ChatID string
	// ItemID 是绑定的目标商品标识。
	ItemID string
	// PeerUserID 是会话对端平台用户标识。
	PeerUserID string
	// Status 是生命周期状态：active、paused、completed 或 stopped。
	Status string
	// PauseReason 是暂停、收口或停止的原因代码。
	PauseReason string
	// GoalPrompt 是采购跟进目标说明。
	GoalPrompt string
	// FocusPoints 是重点关注问题或交易条件。
	FocusPoints string
	// BudgetCents 是心理预算上限（分），0 表示不设预算。
	BudgetCents int64
	// AllowInquiry 表示是否允许主动询问商品细节。
	AllowInquiry bool
	// AllowOffer 表示是否允许在预算内主动出价。
	AllowOffer bool
	// MaxRounds 是最大自动文字回复轮次。
	MaxRounds int
	// UsedRounds 是已经成功发送到平台的 AI 文字轮次。
	UsedRounds int
	// MinIntervalMS 是两次 AI 回复之间的最小间隔毫秒数。
	MinIntervalMS int
	// ExpiresAtUnix 是当前有效期的 Unix 秒截止时间。
	ExpiresAtUnix int64
	// QuotedPriceCents 是最近识别到的卖家报价（分）。
	QuotedPriceCents int64
	// ConfirmedFacts 是程序侧合并去重后的已确认事实列表，保证非 nil。
	ConfirmedFacts []string
	// Summary 是最近一次模型给出的阶段摘要。
	Summary string
	// LastReplyAtMS 是最近一次 AI 成功发送的 Unix 毫秒时间。
	LastReplyAtMS int64
	// Generation 是配置代数，用于作废在途旧决策。
	Generation int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// BuyerAssistantView 是查询或更新后返回给拥有者的配置视图；Configured 区分从未配置与已配置暂停。
type BuyerAssistantView struct {
	// Configured 表示数据库中是否已经存在该会话的采购助手配置。
	Configured bool
	// Assistant 保存当前配置或默认未开启模板。
	Assistant BuyerAssistantConfig
}

// BuyerAssistantSaveInput 是采购助手配置变更用例输入。
type BuyerAssistantSaveInput struct {
	// UserID 是发起操作的本地登录用户标识。
	UserID int64
	// AccountID 是目标闲鱼账号标识。
	AccountID string
	// ChatID 是目标会话标识。
	ChatID string
	// Action 是操作类型：save、pause、resume 或 handoff。
	Action string
	// GoalPrompt 是采购目标文案。
	GoalPrompt string
	// FocusPoints 是重点关注事项文案。
	FocusPoints string
	// BudgetCents 是心理预算上限（分）。
	BudgetCents int64
	// AllowInquiry 表示是否允许询问细节。
	AllowInquiry bool
	// AllowOffer 表示是否允许预算内出价。
	AllowOffer bool
	// MaxRounds 是最大自动文字轮次。
	MaxRounds int
	// MinIntervalMS 是最小回复间隔毫秒数。
	MinIntervalMS int
	// TTLHours 是有效期小时数。
	TTLHours int
	// ResetProgress 为真时在 save 时清空历史轮次、报价与已确认事实。
	ResetProgress bool
}

// BuyerAssistantRepository 定义采购助手用例所需的最小持久化能力，由聊天仓储适配器实现。
type BuyerAssistantRepository interface {
	// GetBuyerAssistant 读取指定会话的采购助手配置；未配置时返回 ErrBuyerAssistantNotConfigured。
	GetBuyerAssistant(ctx context.Context, accountID, chatID string) (BuyerAssistantConfig, error)
	// SaveBuyerAssistantActive 显式开启或更新配置并写入 active 状态，返回持久化后的最新配置。
	SaveBuyerAssistantActive(ctx context.Context, userID int64, cfg BuyerAssistantConfig, resetProgress bool, ttlHours int) (BuyerAssistantConfig, error)
	// SetBuyerAssistantPaused 按指定非人工原因暂停非终态配置；无配置行时返回 false 且不报错。
	SetBuyerAssistantPaused(ctx context.Context, accountID, chatID, reason string) (bool, error)
	// ResumeBuyerAssistantConfig 恢复处于 paused 状态的配置；未命中可恢复行时返回 false。
	ResumeBuyerAssistantConfig(ctx context.Context, accountID, chatID string, ttlHours int) (bool, error)
}

// BuyerAssistantManualPausePort 定义 Web 人工发送或人工模式切换时暂停采购助手的窄端口。
type BuyerAssistantManualPausePort interface {
	// PauseBuyerAssistantManual 在非终态且未处于 manual_takeover 暂停时写入暂停并递增 generation。
	PauseBuyerAssistantManual(ctx context.Context, accountID, chatID string) error
}

// buyerAssistantOwnedSession 校验参数、账号归属、会话存在性与采购助手仓储能力。
func (s *Service) buyerAssistantOwnedSession(ctx context.Context, userID int64, accountID, chatID string) (Session, BuyerAssistantRepository, error) {
	// normalizedAccountID 和 normalizedChatID 是去除首尾空白后的定位标识。
	normalizedAccountID, normalizedChatID := strings.TrimSpace(accountID), strings.TrimSpace(chatID)
	if s == nil || s.repository == nil || userID <= 0 || normalizedAccountID == "" || normalizedChatID == "" {
		return Session{}, nil, ErrInvalidInput
	}
	// owned 和 ownershipErr 保存账号归属判断结果。
	owned, ownershipErr := s.OwnsAccount(ctx, userID, normalizedAccountID)
	if ownershipErr != nil {
		return Session{}, nil, ownershipErr
	}
	if !owned {
		return Session{}, nil, ErrSessionForbidden
	}
	// session 和 lookupErr 保存当前用户可见的精确会话。
	session, lookupErr := s.lookupOwnedSession(ctx, userID, normalizedAccountID, normalizedChatID)
	if lookupErr != nil {
		return Session{}, nil, lookupErr
	}
	// repository 和 supported 保存实现采购助手端口的存储适配器。
	repository, supported := s.repository.(BuyerAssistantRepository)
	if !supported {
		return Session{}, nil, ErrSessionUnavailable
	}
	return session, repository, nil
}

// GetBuyerAssistant 返回当前用户拥有会话的采购助手配置；未配置时返回默认未开启模板。
func (s *Service) GetBuyerAssistant(ctx context.Context, userID int64, accountID, chatID string) (BuyerAssistantView, error) {
	// session、repository 和 lookupErr 保存已通过归属校验的会话与采购助手仓储。
	session, repository, lookupErr := s.buyerAssistantOwnedSession(ctx, userID, accountID, chatID)
	if lookupErr != nil {
		return BuyerAssistantView{}, lookupErr
	}
	// cfg 和 err 保存持久化配置或 ErrBuyerAssistantNotConfigured。
	cfg, err := repository.GetBuyerAssistant(ctx, strings.TrimSpace(accountID), strings.TrimSpace(chatID))
	if errors.Is(err, ErrBuyerAssistantNotConfigured) {
		return BuyerAssistantView{Configured: false, Assistant: defaultBuyerAssistantConfig(session)}, nil
	}
	if err != nil {
		return BuyerAssistantView{}, err
	}
	return BuyerAssistantView{Configured: true, Assistant: normalizeBuyerAssistantFacts(cfg)}, nil
}

// UpdateBuyerAssistant 按 action 执行开启保存、暂停、恢复或人工接管。
func (s *Service) UpdateBuyerAssistant(ctx context.Context, input BuyerAssistantSaveInput) (BuyerAssistantView, error) {
	// session、repository 和 lookupErr 保存已通过归属校验的会话与采购助手仓储。
	session, repository, lookupErr := s.buyerAssistantOwnedSession(ctx, input.UserID, input.AccountID, input.ChatID)
	if lookupErr != nil {
		return BuyerAssistantView{}, lookupErr
	}
	// accountID、chatID 和 action 是规范化后的定位字段与动作。
	accountID, chatID, action := strings.TrimSpace(input.AccountID), strings.TrimSpace(input.ChatID), strings.TrimSpace(input.Action)
	switch action {
	case BuyerAssistantActionSave:
		return saveBuyerAssistantConfig(ctx, repository, session, input)
	case BuyerAssistantActionPause:
		// pauseErr 保存用户主动暂停写入结果；未配置行时底层幂等返回 false。
		if _, pauseErr := repository.SetBuyerAssistantPaused(ctx, accountID, chatID, "user_pause"); pauseErr != nil {
			return BuyerAssistantView{}, pauseErr
		}
	case BuyerAssistantActionResume:
		// resumed 表示是否命中 paused 行；false 时继续区分从未配置与已处于其他状态。
		resumed, resumeErr := repository.ResumeBuyerAssistantConfig(ctx, accountID, chatID, input.TTLHours)
		if resumeErr != nil {
			return BuyerAssistantView{}, resumeErr
		}
		if !resumed {
			// _, currentErr 用于确认是否确实从未配置；非 ErrBuyerAssistantNotConfigured 时不拦截幂等读取。
			_, currentErr := repository.GetBuyerAssistant(ctx, accountID, chatID)
			if errors.Is(currentErr, ErrBuyerAssistantNotConfigured) {
				return BuyerAssistantView{}, ErrBuyerAssistantNotConfigured
			}
			if currentErr != nil {
				return BuyerAssistantView{}, currentErr
			}
		}
	case BuyerAssistantActionHandoff:
		// handoffErr 保存暂停与切换人工模式的失败原因。
		if _, pauseErr := repository.SetBuyerAssistantPaused(ctx, accountID, chatID, "manual_takeover"); pauseErr != nil {
			return BuyerAssistantView{}, pauseErr
		}
		// modeErr 将原会话自动回复模式同步切到 manual，保证卖家侧自动回复也不会抢话。
		if modeErr := s.SetAutoReplyMode(ctx, input.UserID, accountID, chatID, "manual"); modeErr != nil && !errors.Is(modeErr, ErrChatSessionNotFound) {
			return BuyerAssistantView{}, modeErr
		}
	default:
		return BuyerAssistantView{}, ErrBuyerAssistantActionInvalid
	}
	return s.GetBuyerAssistant(ctx, input.UserID, accountID, chatID)
}

// saveBuyerAssistantConfig 校验 buyer 角色与配置范围后持久化开启状态。
func saveBuyerAssistantConfig(ctx context.Context, repository BuyerAssistantRepository, session Session, input BuyerAssistantSaveInput) (BuyerAssistantView, error) {
	if session.AccountRole != "buyer" {
		return BuyerAssistantView{}, ErrBuyerAssistantRoleInvalid
	}
	if len([]rune(input.GoalPrompt)) > 1000 || len([]rune(input.FocusPoints)) > 1000 || input.BudgetCents < 0 ||
		input.MaxRounds < 0 || input.MaxRounds > 50 || input.MinIntervalMS < 0 || input.MinIntervalMS > 300000 ||
		input.TTLHours < 0 || input.TTLHours > 720 {
		return BuyerAssistantView{}, ErrInvalidInput
	}
	// goalPrompt 为空时采用保守默认目标。
	goalPrompt := strings.TrimSpace(input.GoalPrompt)
	if goalPrompt == "" {
		goalPrompt = defaultBuyerAssistantGoal
	}
	// maxRounds、minIntervalMS、ttlHours 在允许为零的字段上使用产品默认值。
	maxRounds := input.MaxRounds
	if maxRounds == 0 {
		maxRounds = defaultBuyerAssistantMaxRounds
	}
	// minIntervalMS 为两次 AI 自动回复之间的最小间隔毫秒数；零值回退默认间隔。
	minIntervalMS := input.MinIntervalMS
	if minIntervalMS == 0 {
		minIntervalMS = defaultBuyerAssistantMinIntervalMS
	}
	// ttlHours 为本次开启的有效期小时数；零值回退默认有效期。
	ttlHours := input.TTLHours
	if ttlHours == 0 {
		ttlHours = defaultBuyerAssistantTTLHours
	}
	// itemID 优先使用会话当前绑定商品。
	itemID := strings.TrimSpace(session.ItemID)
	// cfg 是待写入仓储的规范化配置。
	cfg := BuyerAssistantConfig{
		AccountID: session.AccountID, ChatID: session.ChatID, ItemID: itemID,
		PeerUserID: session.PeerUserID, GoalPrompt: goalPrompt, FocusPoints: strings.TrimSpace(input.FocusPoints),
		BudgetCents: input.BudgetCents, AllowInquiry: input.AllowInquiry, AllowOffer: input.AllowOffer,
		MaxRounds: maxRounds, MinIntervalMS: minIntervalMS,
	}
	// saved、saveErr 保存仓储写入后的完整配置（含有效期、代数与已保留记忆）。
	saved, saveErr := repository.SaveBuyerAssistantActive(ctx, input.UserID, cfg, input.ResetProgress, ttlHours)
	if saveErr != nil {
		return BuyerAssistantView{}, saveErr
	}
	return BuyerAssistantView{Configured: true, Assistant: normalizeBuyerAssistantFacts(saved)}, nil
}

// defaultBuyerAssistantConfig 为尚未配置的会话构造保守的未开启默认模板。
func defaultBuyerAssistantConfig(session Session) BuyerAssistantConfig {
	return BuyerAssistantConfig{
		AccountID: session.AccountID, ChatID: session.ChatID, ItemID: session.ItemID, PeerUserID: session.PeerUserID,
		Status: "paused", GoalPrompt: defaultBuyerAssistantGoal, AllowInquiry: true,
		MaxRounds: defaultBuyerAssistantMaxRounds, MinIntervalMS: defaultBuyerAssistantMinIntervalMS,
		ConfirmedFacts: []string{},
	}
}

// normalizeBuyerAssistantFacts 保证 ConfirmedFacts 切片非 nil，便于 HTTP 序列化为 JSON 数组而非 null。
func normalizeBuyerAssistantFacts(cfg BuyerAssistantConfig) BuyerAssistantConfig {
	if cfg.ConfirmedFacts == nil {
		cfg.ConfirmedFacts = []string{}
	}
	return cfg
}

// pauseBuyerAssistantForManual 在人工发送或切换人工模式时暂停采购助手；失败仅记录脱敏告警，不阻断人工操作。
func (s *Service) pauseBuyerAssistantForManual(ctx context.Context, accountID, chatID string) {
	if s == nil || s.repository == nil {
		return
	}
	// port 和 supported 保存支持人工接管暂停的仓储能力。
	port, supported := s.repository.(BuyerAssistantManualPausePort)
	if !supported {
		return
	}
	// err 保存人工接管暂停写入失败原因；失败只记录脱敏告警，绝不记录配置内容。
	if err := port.PauseBuyerAssistantManual(ctx, accountID, chatID); err != nil {
		slog.Default().Warn("采购助手人工接管状态保存失败", "account", accountID, "chat_id", chatID)
	}
}

// SendVerifiedBuyerText 供买家采购助手在会话操作锁内先执行 verify 再发送纯文字。
// 与人工 SendText 不同，它不触发人工接管暂停，也不把 AI 消息登记为人工回复上下文。
func (s *Service) SendVerifiedBuyerText(ctx context.Context, input OutgoingInput, verify func(context.Context) error) (*Message, error) {
	return s.sendTextWithVerify(ctx, input, false, verify)
}
