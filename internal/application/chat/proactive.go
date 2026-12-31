package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	// ErrProactiveUnavailable 表示主动开聊底座所需仓储或发送端口尚未装配。
	ErrProactiveUnavailable = errors.New("主动开聊服务未启用")
	// ErrProactiveInvalid 表示主动开聊请求参数不符合约束。
	ErrProactiveInvalid = errors.New("主动开聊参数无效")
	// ErrProactiveForbidden 表示当前管理用户不拥有指定执行账号。
	ErrProactiveForbidden = errors.New("无权操作该执行账号")
	// ErrSessionCreatorUnavailable 表示未命中本地已有会话且新建会话端口尚未接入真实协议。
	ErrSessionCreatorUnavailable = errors.New("新建闲鱼会话能力尚未接入")
	// ErrProactiveDuplicate 表示同账号对同一商品与卖家已发起过主动开聊。
	ErrProactiveDuplicate = errors.New("同一商品与卖家已发起过主动开聊")
	// ErrProactiveRateLimited 表示主动开聊命中冷却间隔、每小时或每日上限。
	ErrProactiveRateLimited = errors.New("主动开聊超过频控限制")
	// ErrProactiveRiskBlocked 表示平台返回风控、会话失效或 4xx，账号已触发主动开聊熔断。
	ErrProactiveRiskBlocked = errors.New("账号主动开聊触发风控或会话失效熔断")
	// ErrProactiveSellerNotFound 表示商品详情接口未返回有效的卖家标识。
	ErrProactiveSellerNotFound = errors.New("未获取到商品卖家标识")
	// ErrProactiveSellerLookup 表示按需读取商品卖家标识失败。
	ErrProactiveSellerLookup = errors.New("读取商品卖家标识失败")
	// ErrProactiveSessionCreate 表示新建闲鱼聊天会话失败。
	ErrProactiveSessionCreate = errors.New("创建闲鱼聊天会话失败")
	// ErrProactiveRecordNotFound 表示幂等查询未找到对应主动开聊记录。
	ErrProactiveRecordNotFound = errors.New("主动开聊记录不存在")
)

const (
	// ProactiveStatusReserved 表示已占用配额但尚未确认发信结果。
	ProactiveStatusReserved = "reserved"
	// ProactiveStatusSent 表示已通过新建会话成功发送首条消息。
	ProactiveStatusSent = "sent"
	// ProactiveStatusReused 表示命中本地已有会话并成功发送首条消息。
	ProactiveStatusReused = "reused"
	// ProactiveStatusBlockedRisk 表示因风控、会话失效或 4xx 熔断。
	ProactiveStatusBlockedRisk = "blocked_risk"
	// ProactiveStatusFailed 表示发送或建会明确失败。
	ProactiveStatusFailed = "failed"
	// ProactiveStatusUncertain 表示请求可能已到达平台但结果不确定。
	ProactiveStatusUncertain = "uncertain"
)

// SellerItemDetailReader 是主动开聊按需读取商品卖家 ID 的最小平台端口。
// 实现方必须走账号级 MTOP 节流，不得泄露凭证到日志或错误。
type SellerItemDetailReader interface {
	// FetchSellerID 按账号和商品标识单次读取卖家平台标识。
	FetchSellerID(ctx context.Context, accountID, itemID string) (string, error)
}

// ExistingSessionFinder 定义主动开聊复用本地已有会话的最小查询端口。
type ExistingSessionFinder interface {
	// FindExistingSessionByPeerAndItem 查询当前用户账号下与目标卖家和商品匹配的已有会话；未命中返回 ErrProactiveRecordNotFound。
	FindExistingSessionByPeerAndItem(ctx context.Context, userID int64, accountID, peerUserID, itemID string) (Session, bool, error)
}

// SessionCreator 定义向闲鱼平台新建主动聊天会话的可选端口。
// 生产环境在核实网页版「聊一聊/我想要」抓包协议前保持 nil，绝不编造未核实接口。
type SessionCreator interface {
	// CreateSession 为指定账号、商品和目标卖家创建新的闲鱼聊天会话并返回会话标识。
	CreateSession(ctx context.Context, accountID, itemID, sellerID string) (string, error)
}

// ProactiveOutreachRecord 是主动开聊应用层返回的非敏感持久化摘要。
type ProactiveOutreachRecord struct {
	// ID 是数据库记录主键。
	ID int64
	// UserID 是发起请求的管理用户标识。
	UserID int64
	// AccountID 是执行主动开聊的账号标识。
	AccountID string
	// ItemID 是目标商品标识。
	ItemID string
	// SellerID 是目标卖家平台标识。
	SellerID string
	// ChatID 是复用或新建的会话标识。
	ChatID string
	// RequestKey 是调用方提供的幂等键。
	RequestKey string
	// Status 是当前记录状态。
	Status string
	// MessageKey 是本地外发消息幂等键。
	MessageKey string
	// ErrorKind 是非敏感错误分类标识。
	ErrorKind string
	// CreatedAtUnix 是记录创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是记录最后更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// ProactiveOutreachReserveInput 是应用层向持久化层发起原子预留的输入。
type ProactiveOutreachReserveInput struct {
	// UserID 是管理用户标识。
	UserID int64
	// AccountID 是执行账号标识。
	AccountID string
	// ItemID 是目标商品标识。
	ItemID string
	// SellerID 是目标卖家标识。
	SellerID string
	// RequestKey 是调用方幂等键。
	RequestKey string
	// NowUnix 是当前时间戳（Unix 秒）。
	NowUnix int64
}

// ProactiveOutreachStore 定义主动开聊幂等预留、频控熔断与状态更新的最小持久化端口。
type ProactiveOutreachStore interface {
	// GetByRequestKey 按用户归属和幂等键读取既有记录；不存在时返回 ErrProactiveRecordNotFound。
	GetByRequestKey(ctx context.Context, userID int64, requestKey string) (ProactiveOutreachRecord, error)
	// Reserve 原子检查幂等、熔断、防重和频控后写入 reserved 占位；Existing=true 表示幂等命中。
	Reserve(ctx context.Context, input ProactiveOutreachReserveInput) (record ProactiveOutreachRecord, existing bool, err error)
	// UpdateStatus 更新主动开聊记录的终态、会话标识、外发消息幂等键和错误分类。
	UpdateStatus(ctx context.Context, id int64, status, chatID, messageKey, errorKind string, nowUnix int64) error
}

// ProactiveChatConfig 聚合主动开聊所需的可选扩展端口与时钟。
type ProactiveChatConfig struct {
	// Store 是主动开聊幂等预留与频控仓储。
	Store ProactiveOutreachStore
	// SellerReader 是按需读取商品卖家 ID 的端口。
	SellerReader SellerItemDetailReader
	// ExistingSessions 是本地已有会话查重端口。
	ExistingSessions ExistingSessionFinder
	// SessionCreator 是新建闲鱼会话的可选端口；未核实抓包前允许为 nil。
	SessionCreator SessionCreator
	// Now 返回当前时间；为 nil 时使用 time.Now。
	Now func() time.Time
}

// StartProactiveChatInput 是发起一次主动开聊的应用层输入。
type StartProactiveChatInput struct {
	// UserID 是当前登录管理用户标识。
	UserID int64
	// AccountID 是执行开聊的本地账号标识。
	AccountID string
	// ItemID 是目标闲鱼商品标识。
	ItemID string
	// SellerID 是可选的目标卖家平台标识；为空时按需调用 ItemDetailReader 获取。
	SellerID string
	// RequestKey 是调用方提供的幂等键，用于防止重复发送。
	RequestKey string
	// Text 是首条问候或询价文本。
	Text string
}

// StartProactiveChatResult 是主动开聊用例的非敏感返回结果。
type StartProactiveChatResult struct {
	// Record 是对应的主动开聊审计记录。
	Record ProactiveOutreachRecord
	// Message 是已创建的本地外发消息；幂等重放或发信前失败时可能为空。
	Message *Message
	// Reused 表示是否复用了本地已有会话。
	Reused bool
	// IdempotentReplay 表示是否命中既有 request_key 幂等记录且未再次发信。
	IdempotentReplay bool
}

// WithProactiveChat 在聊天应用服务上挂载主动开聊扩展端口。
func WithProactiveChat(service *Service, cfg ProactiveChatConfig) *Service {
	if service == nil {
		return nil
	}
	// config 保存归一化后的主动开聊依赖快照。
	config := cfg
	if config.Now == nil {
		config.Now = time.Now
	}
	service.proactive = &config
	return service
}

// ProactiveChatAvailable 报告主动开聊底座（仓储与发送链）是否已就绪。
// SessionCreator 允许为 nil，此时仅可复用本地已有会话。
func (s *Service) ProactiveChatAvailable() bool {
	return s != nil && s.proactive != nil && s.proactive.Store != nil && s.SendingAvailable()
}

// StartProactiveChat 执行一次受频控、幂等与熔断保护的主动开聊。
// 流程：校验参数与归属 → 幂等键查重 → 缺 sellerID 时单次读详情 → 查本地已有会话 →
// 若未命中且无 SessionCreator 则直接返回 503 且不占配额 → 原子预留配额 → 复用或建会 → 复用 sendText 发信 → 回写终态。
func (s *Service) StartProactiveChat(ctx context.Context, input StartProactiveChatInput) (StartProactiveChatResult, error) {
	// accountID 是去除首尾空白后的执行账号标识。
	accountID := strings.TrimSpace(input.AccountID)
	// itemID 是去除首尾空白后的目标商品标识。
	itemID := strings.TrimSpace(input.ItemID)
	// sellerID 是去除首尾空白后的可选卖家标识。
	sellerID := strings.TrimSpace(input.SellerID)
	// requestKey 是去除首尾空白后的请求幂等键。
	requestKey := strings.TrimSpace(input.RequestKey)
	// text 是去除首尾空白后的首条问候或询价文本。
	text := strings.TrimSpace(input.Text)
	if input.UserID <= 0 || accountID == "" || itemID == "" || requestKey == "" || text == "" {
		return StartProactiveChatResult{}, ErrProactiveInvalid
	}
	if len([]rune(accountID)) > 128 || len([]rune(itemID)) > 128 || len([]rune(sellerID)) > 128 ||
		len([]rune(requestKey)) > 128 || len([]rune(text)) > 2000 ||
		containsControl(accountID+itemID+sellerID+requestKey) {
		return StartProactiveChatResult{}, ErrProactiveInvalid
	}
	if !s.ProactiveChatAvailable() {
		return StartProactiveChatResult{}, ErrProactiveUnavailable
	}
	// owned、ownershipErr 验证当前用户是否拥有指定执行账号。
	owned, ownershipErr := s.OwnsAccount(ctx, input.UserID, accountID)
	if ownershipErr != nil {
		return StartProactiveChatResult{}, ownershipErr
	}
	if !owned {
		return StartProactiveChatResult{}, ErrProactiveForbidden
	}
	// cfg 是已挂载的主动开聊依赖配置。
	cfg := s.proactive
	// existingRecord、getErr 先行检查 request_key 幂等，避免重复读取平台商品详情。
	existingRecord, getErr := cfg.Store.GetByRequestKey(ctx, input.UserID, requestKey)
	if getErr == nil {
		return StartProactiveChatResult{
			Record:           existingRecord,
			Reused:           existingRecord.Status == ProactiveStatusReused,
			IdempotentReplay: true,
		}, nil
	}
	if !errors.Is(getErr, ErrProactiveRecordNotFound) {
		return StartProactiveChatResult{}, getErr
	}
	if sellerID == "" {
		if cfg.SellerReader == nil {
			return StartProactiveChatResult{}, ErrProactiveSellerLookup
		}
		// fetchedSellerID、fetchErr 是按需单次调用 ItemDetailReader 的结果。
		fetchedSellerID, fetchErr := cfg.SellerReader.FetchSellerID(ctx, accountID, itemID)
		if fetchErr != nil {
			if errors.Is(fetchErr, ErrProactiveRiskBlocked) {
				return StartProactiveChatResult{}, fmt.Errorf("%w: %v", ErrProactiveRiskBlocked, fetchErr)
			}
			return StartProactiveChatResult{}, fmt.Errorf("%w: %v", ErrProactiveSellerLookup, fetchErr)
		}
		sellerID = strings.TrimSpace(fetchedSellerID)
		if sellerID == "" {
			return StartProactiveChatResult{}, ErrProactiveSellerNotFound
		}
	}
	// existingSession 保存本地命中的已有会话摘要。
	var existingSession Session
	// foundExisting 表示本地是否命中可复用的已有会话。
	var foundExisting bool
	if cfg.ExistingSessions != nil {
		// findErr 是查询本地已有会话的错误。
		var findErr error
		existingSession, foundExisting, findErr = cfg.ExistingSessions.FindExistingSessionByPeerAndItem(ctx, input.UserID, accountID, sellerID, itemID)
		if findErr != nil && !errors.Is(findErr, ErrProactiveRecordNotFound) {
			return StartProactiveChatResult{}, findErr
		}
	}
	// 未命中已有会话且没有真实 SessionCreator 时立即返回不可用，绝不占用频控配额。
	if !foundExisting && cfg.SessionCreator == nil {
		return StartProactiveChatResult{}, ErrSessionCreatorUnavailable
	}
	// nowUnix 是本次预留与状态写入共用的 Unix 秒时间戳。
	nowUnix := cfg.Now().UTC().Unix()
	// reserved、replay、reserveErr 在单个事务内校验熔断、防重、冷却及小时/日上限并写入 reserved 占位。
	reserved, replay, reserveErr := cfg.Store.Reserve(ctx, ProactiveOutreachReserveInput{
		UserID: input.UserID, AccountID: accountID, ItemID: itemID, SellerID: sellerID,
		RequestKey: requestKey, NowUnix: nowUnix,
	})
	if reserveErr != nil {
		return StartProactiveChatResult{}, reserveErr
	}
	if replay {
		return StartProactiveChatResult{
			Record:           reserved,
			Reused:           reserved.Status == ProactiveStatusReused,
			IdempotentReplay: true,
		}, nil
	}
	// targetSession 是待发送首条消息的目标会话摘要。
	var targetSession Session
	if foundExisting {
		targetSession = existingSession
		targetSession.AccountID = accountID
		if strings.TrimSpace(targetSession.PeerUserID) == "" {
			targetSession.PeerUserID = sellerID
		}
		if strings.TrimSpace(targetSession.ItemID) == "" {
			targetSession.ItemID = itemID
		}
	} else {
		// chatID、createErr 调用可选 SessionCreator 创建新会话。
		chatID, createErr := cfg.SessionCreator.CreateSession(ctx, accountID, itemID, sellerID)
		if createErr != nil {
			// failureStatus 与 errorKind 按是否风控/会话失效分类落库。
			failureStatus, errorKind := classifyProactiveFailure(createErr, "session_create_failed")
			s.updateProactiveStatus(ctx, reserved.ID, failureStatus, "", "", errorKind)
			if failureStatus == ProactiveStatusBlockedRisk {
				return StartProactiveChatResult{Record: withProactiveStatus(reserved, failureStatus, "", "", errorKind)},
					fmt.Errorf("%w: %v", ErrProactiveRiskBlocked, createErr)
			}
			return StartProactiveChatResult{Record: withProactiveStatus(reserved, failureStatus, "", "", errorKind)},
				fmt.Errorf("%w: %v", ErrProactiveSessionCreate, createErr)
		}
		chatID = strings.TrimSpace(chatID)
		if chatID == "" {
			s.updateProactiveStatus(ctx, reserved.ID, ProactiveStatusFailed, "", "", "session_create_empty")
			return StartProactiveChatResult{Record: withProactiveStatus(reserved, ProactiveStatusFailed, "", "", "session_create_empty")},
				ErrProactiveSessionCreate
		}
		targetSession = Session{
			AccountID: accountID, ChatID: chatID, PeerUserID: sellerID, ItemID: itemID,
		}
	}
	// successStatus 区分复用已有会话与新建会话成功。
	successStatus := ProactiveStatusSent
	if foundExisting {
		successStatus = ProactiveStatusReused
	}
	// sentMsg、sendErr 复用现有 sendText 链路（不写入买家自动回复 AI 上下文）。
	sentMsg, sendErr := s.sendText(ctx, OutgoingInput{Session: targetSession, Text: text}, false)
	// msgKey 提取已创建的本地外发消息幂等键。
	msgKey := ""
	if sentMsg != nil {
		msgKey = sentMsg.MessageKey
	}
	if sendErr != nil {
		if errors.Is(sendErr, ErrStatusSave) {
			// 远端平台已确认投递成功，本地状态收口失败仍记为 sent/reused 防止重复发信。
			s.updateProactiveStatus(ctx, reserved.ID, successStatus, targetSession.ChatID, msgKey, "status_save_failed")
			return StartProactiveChatResult{
				Record:  withProactiveStatus(reserved, successStatus, targetSession.ChatID, msgKey, "status_save_failed"),
				Message: sentMsg, Reused: foundExisting,
			}, sendErr
		}
		if errors.Is(sendErr, ErrSendUncertain) {
			s.updateProactiveStatus(ctx, reserved.ID, ProactiveStatusUncertain, targetSession.ChatID, msgKey, "send_uncertain")
			return StartProactiveChatResult{
				Record:  withProactiveStatus(reserved, ProactiveStatusUncertain, targetSession.ChatID, msgKey, "send_uncertain"),
				Message: sentMsg, Reused: foundExisting,
			}, sendErr
		}
		// failureStatus 与 errorKind 决定是否触发账号级熔断。
		failureStatus, errorKind := classifyProactiveFailure(sendErr, "send_failed")
		s.updateProactiveStatus(ctx, reserved.ID, failureStatus, targetSession.ChatID, msgKey, errorKind)
		return StartProactiveChatResult{
			Record:  withProactiveStatus(reserved, failureStatus, targetSession.ChatID, msgKey, errorKind),
			Message: sentMsg, Reused: foundExisting,
		}, sendErr
	}
	s.updateProactiveStatus(ctx, reserved.ID, successStatus, targetSession.ChatID, msgKey, "")
	return StartProactiveChatResult{
		Record:  withProactiveStatus(reserved, successStatus, targetSession.ChatID, msgKey, ""),
		Message: sentMsg, Reused: foundExisting,
	}, nil
}

// updateProactiveStatus 在有界上下文内回写主动开聊记录状态，避免请求取消后卡死在 reserved。
func (s *Service) updateProactiveStatus(ctx context.Context, id int64, status, chatID, messageKey, errorKind string) {
	if s == nil || s.proactive == nil || s.proactive.Store == nil {
		return
	}
	// statusCtx、cancel 为状态落库提供独立五秒窗口。
	statusCtx, cancel := outgoingStatusContext(ctx)
	defer cancel()
	_ = s.proactive.Store.UpdateStatus(statusCtx, id, status, chatID, messageKey, errorKind, s.proactive.Now().UTC().Unix())
}

// classifyProactiveFailure 将风控/会话失效错误归类为 blocked_risk，其余归类为普通 failed。
func classifyProactiveFailure(err error, defaultKind string) (string, string) {
	if errors.Is(err, ErrProactiveRiskBlocked) {
		return ProactiveStatusBlockedRisk, "risk_blocked"
	}
	if errors.Is(err, ErrOffline) {
		return ProactiveStatusFailed, "account_offline"
	}
	return ProactiveStatusFailed, defaultKind
}

// withProactiveStatus 返回更新状态字段后的记录副本，供应用层直接向传输层返回。
func withProactiveStatus(record ProactiveOutreachRecord, status, chatID, messageKey, errorKind string) ProactiveOutreachRecord {
	record.Status = status
	if chatID != "" {
		record.ChatID = chatID
	}
	if messageKey != "" {
		record.MessageKey = messageKey
	}
	record.ErrorKind = errorKind
	return record
}
